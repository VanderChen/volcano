/*
Copyright 2026 The Volcano Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package allocate

import (
	"fmt"
	"maps"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/drf"
	"volcano.sh/volcano/pkg/scheduler/plugins/gang"
	grouptopologyaffinity "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
	"volcano.sh/volcano/pkg/scheduler/plugins/nodeorder"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/plugins/proportion"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	// A node offers 32 CPUs and a task requests 4, so an empty node hosts 8 tasks.
	// Memory follows the CPUs: 4Gi per CPU on nodes, 2Gi per CPU in requests.
	searchBenchNodeCPU      = 32
	searchBenchNodeMemoryGi = 128
	searchBenchTaskCPU      = 4
	searchBenchTaskMemoryGi = 8
	// A fragmenting pod leaves 2 CPUs on its node: a rack keeps free capacity in
	// total while none of its nodes has room for a task.
	searchBenchFragmentCPU = 30
	// No node carries this label.
	searchBenchUnmatchedLabel = "benchmark.volcano.sh/unavailable"
	// The racks that are short for a job, in the way of shortOfRackByPool, do
	// not carry this label.
	searchBenchPoolLabel = "benchmark.volcano.sh/pool"
)

// The ways in which every zone is one rack short for a job whose SubGroups
// fill a rack each (see searchBenchWorkload.shortOfRack).
const (
	// shortOfRackByPool: the zone has a rack for every SubGroup, and one of
	// them is not of the pool the pods select.
	shortOfRackByPool = "pool"
	// shortOfRackByRoom: the zone has a rack more than the job has SubGroups,
	// and two of them have room for all tasks of a SubGroup but one.
	shortOfRackByRoom = "room"
)

// searchBenchShape is a regular tree of zones holding racks holding nodes.
type searchBenchShape struct {
	zones        int
	racksPerZone int
	nodesPerRack int
}

func (s searchBenchShape) racks() int { return s.zones * s.racksPerZone }

func (s searchBenchShape) nodes() int { return s.racks() * s.nodesPerRack }

// searchBenchWorkload describes pending jobs that must select a HyperNode. As
// the Job controller does, every PodGroup asks for the sum of the requests of
// its tasks as minResources, so HyperNodes too small for the whole job are not
// tried as the HyperNode of the job.
type searchBenchWorkload struct {
	jobs int
	// subGroups is the number of SubGroups of a job. Zero builds jobs without a
	// SubGroup policy whose tasks must share one rack. Otherwise every SubGroup
	// must fit into one rack and the job into one zone.
	subGroups int
	// tasks is the number of tasks of a job, or of each of its SubGroups.
	tasks int
	// fragmented occupies every node so that none has room for a task.
	fragmented bool
	// roomFor is the number of tasks the first node of every fragmented rack
	// keeps room for. It is smaller than the number of tasks of a job.
	roomFor int
	// unmatchedSelector makes every node fail the node affinity predicate.
	unmatchedSelector bool
	// releasingZones is the number of zones, the first ones, in which a pod
	// that is terminating uses the CPUs of one task on every node: a SubGroup
	// that fills a rack can only wait there. The other zones must have room
	// for the jobs.
	releasingZones int
	// antiAffinity gives every job a required PodGroup anti-affinity term that
	// keeps it out of the first zone, in which a PodGroup the term selects
	// runs. The jobs are not selected by the term themselves.
	antiAffinity bool
	// usableRegion turns on the usable region of group-topology-affinity for a
	// workload with antiAffinity.
	usableRegion bool
	// peers is the number of further PodGroups the term selects. Each of them
	// runs four pods in the first zone.
	peers int
	// policies is the number of SubGroup policies of a job with SubGroups,
	// each of which has subGroups SubGroups. Zero stands for one policy, in
	// which every SubGroup has a role of its own. With a number, the pods of
	// a policy have one role, so that its SubGroups are of one kind for the
	// retry with other orders of the SubGroups, unless distinctRoles is set.
	policies int
	// distinctRoles gives every SubGroup of a job with policies a role of its
	// own: no two SubGroups are then of one kind.
	distinctRoles bool
	// shortOfRack leaves every zone one rack short for a job whose SubGroups
	// fill a rack each, in one of the ways above. The zone passes the check
	// of the total resources, every SubGroup but the last one is placed in it,
	// and the last one has no room: the job is placed nowhere, in any order of
	// its SubGroups.
	shortOfRack string
}

// subGroupsPerJob is the number of SubGroups of a job.
func (w searchBenchWorkload) subGroupsPerJob() int {
	return max(w.policies, 1) * w.subGroups
}

func (w searchBenchWorkload) tasksPerJob() int {
	if w.subGroups > 0 {
		return w.subGroupsPerJob() * w.tasks
	}
	return w.tasks
}

func (w searchBenchWorkload) pendingTasks() int { return w.jobs * w.tasksPerJob() }

func (w searchBenchWorkload) fails() bool {
	return w.fragmented || w.unmatchedSelector || w.shortOfRack != ""
}

// placeableTasks is the number of pending tasks the allocate action must place.
func (w searchBenchWorkload) placeableTasks() int {
	if w.fails() {
		return 0
	}
	return w.pendingTasks()
}

// failedTaskAttempts is the number of task attempts of a workload that fails
// in every rack. A trial ends with the first task that finds no node, so it
// makes one attempt more than the rack has room for tasks. A job without
// SubGroups is tried in every rack. A job with SubGroups is tried in every
// zone, where each of its SubGroups is tried in every rack. With the fit bound
// a fragmented rack is not tried.
func (w searchBenchWorkload) failedTaskAttempts(shape searchBenchShape, fitBound bool) int64 {
	if w.fragmented && fitBound {
		return 0
	}
	trials := w.jobs * shape.racks()
	if w.subGroups > 0 {
		trials *= w.subGroups
	}
	return int64(trials * (w.roomFor + 1))
}

// searchBenchRequest returns the request of the given number of tasks.
func searchBenchRequest(tasks int) v1.ResourceList {
	return api.BuildResourceList(strconv.Itoa(tasks*searchBenchTaskCPU), fmt.Sprintf("%dGi", tasks*searchBenchTaskMemoryGi))
}

func (w searchBenchWorkload) String() string {
	room := ""
	if w.roomFor > 0 {
		room = fmt.Sprintf("/room=%d", w.roomFor)
	}
	if w.peers > 0 {
		room += fmt.Sprintf("/peers=%d", w.peers)
	}
	if w.antiAffinity {
		room += fmt.Sprintf("/usable-region=%t", w.usableRegion)
	}
	if w.subGroups == 0 {
		return fmt.Sprintf("jobs=%d/tasks=%d%s", w.jobs, w.tasks, room)
	}
	if w.releasingZones > 0 {
		room = fmt.Sprintf("/releasing-zones=%d", w.releasingZones)
	}
	if w.shortOfRack != "" {
		room = fmt.Sprintf("/short-of-rack=%s", w.shortOfRack)
	}
	if w.distinctRoles {
		room += "/roles=distinct"
	}
	if w.policies > 0 {
		return fmt.Sprintf("jobs=%d/policies=%d/subgroups=%d/tasks=%d%s", w.jobs, w.policies, w.subGroups, w.tasks, room)
	}
	return fmt.Sprintf("jobs=%d/subgroups=%d/tasks=%d%s", w.jobs, w.subGroups, w.tasks, room)
}

// searchBenchFixture is a scheduler cache holding one topology and one workload.
type searchBenchFixture struct {
	cache     *cache.SchedulerCache
	tiers     []conf.Tier
	callbacks *searchCallbacks
	tree      *rackTree
	jobs      []api.JobID
}

func newSearchBenchFixture(tb testing.TB, shape searchBenchShape, workload searchBenchWorkload) *searchBenchFixture {
	tb.Helper()
	racksInZone := make([]int, shape.zones)
	for zone := range racksInZone {
		racksInZone[zone] = shape.racksPerZone
	}
	fixture := &searchBenchFixture{
		cache:     cache.NewCustomMockSchedulerCache("volcano", nil, nil, &util.FakeStatusUpdater{}, nil, &record.FakeRecorder{}),
		callbacks: &searchCallbacks{},
		tree: newRackTree(racksInZone, shape.nodesPerRack,
			api.BuildResourceList(strconv.Itoa(searchBenchNodeCPU), fmt.Sprintf("%dGi", searchBenchNodeMemoryGi), api.ScalarResource{Name: "pods", Value: "110"})),
	}
	sc := fixture.cache
	sc.BindFlowChannel = make(chan *cache.BindContext, workload.pendingTasks())
	sc.AddQueueV1beta1(util.BuildQueue(searchTestQueue, 1, nil))
	for _, node := range fixture.tree.nodes {
		require.NoError(tb, sc.AddOrUpdateNode(node))
	}
	ready := &atomic.Bool{}
	ready.Store(true)
	sc.HyperNodesInfo = api.NewHyperNodesInfoWithCache(fixture.tree.hyperNodes, fixture.tree.byTier, fixture.tree.realNodes, ready)

	if workload.fragmented {
		// A rack whose free CPUs do not add up to the request of a job or
		// SubGroup is dropped before any trial.
		require.Less(tb, workload.roomFor, workload.tasks, "a fragmented rack must not have room for a job or SubGroup")
		occupied := make([]int, shape.nodesPerRack)
		for node := range occupied {
			occupied[node] = searchBenchFragmentCPU
		}
		if workload.roomFor > 0 {
			occupied[0] = searchBenchNodeCPU - workload.roomFor*searchBenchTaskCPU
		}
		rackFreeCPU := 0
		for _, cpu := range occupied {
			rackFreeCPU += searchBenchNodeCPU - cpu
		}
		require.GreaterOrEqual(tb, rackFreeCPU, workload.tasks*searchBenchTaskCPU, "a fragmented rack must keep enough CPUs in total to be tried")
		if workload.subGroups > 0 {
			require.Less(tb, rackFreeCPU, workload.tasksPerJob()*searchBenchTaskCPU, "a fragmented rack must be too small for a job with SubGroups")
		}
		sc.AddPodGroupV1beta1(searchTestOccupantGroup())
		for zone := 0; zone < shape.zones; zone++ {
			for rack := 0; rack < shape.racksPerZone; rack++ {
				for _, pod := range searchTestOccupants(zone, rack, occupied) {
					sc.AddPod(pod)
				}
			}
		}
	}

	if workload.releasingZones > 0 {
		require.False(tb, workload.fragmented, "a zone with terminating pods must have room for nothing else")
		sc.AddPodGroupV1beta1(searchTestOccupantGroup())
		for zone := 0; zone < workload.releasingZones; zone++ {
			for rack := 0; rack < shape.racksPerZone; rack++ {
				for node := 0; node < shape.nodesPerRack; node++ {
					sc.AddPod(searchTestTerminating(rackTreeNode(zone, rack, node), searchBenchTaskCPU))
				}
			}
		}
	}

	var selector map[string]string
	if workload.unmatchedSelector {
		selector = map[string]string{searchBenchUnmatchedLabel: "true"}
	}

	if workload.shortOfRack != "" {
		require.Equal(tb, 1, shape.nodesPerRack, "a SubGroup must fill a rack")
		require.Equal(tb, searchBenchNodeCPU, workload.tasks*searchBenchTaskCPU, "a SubGroup must fill a rack")
		short := workload.subGroupsPerJob() - 1
		switch workload.shortOfRack {
		case shortOfRackByPool:
			require.Equal(tb, short+1, shape.racksPerZone, "a zone must have a rack for every SubGroup")
			selector = map[string]string{searchBenchPoolLabel: "true"}
			for zone := 0; zone < shape.zones; zone++ {
				for rack := 0; rack < short; rack++ {
					fixture.tree.labelRack(zone, rack, selector)
				}
			}
			for _, node := range fixture.tree.nodes {
				require.NoError(tb, sc.AddOrUpdateNode(node))
			}
		case shortOfRackByRoom:
			require.Equal(tb, short+2, shape.racksPerZone, "a zone must have a rack more than the job has SubGroups")
			sc.AddPodGroupV1beta1(searchTestOccupantGroup())
			for zone := 0; zone < shape.zones; zone++ {
				for rack := short; rack < shape.racksPerZone; rack++ {
					for _, pod := range searchTestOccupants(zone, rack, []int{searchBenchTaskCPU}) {
						sc.AddPod(pod)
					}
				}
			}
		default:
			require.Fail(tb, "unknown way to be short of a rack", workload.shortOfRack)
		}
	}
	request := searchBenchRequest(1)
	minResources := searchBenchRequest(workload.tasksPerJob())
	for j := 0; j < workload.jobs; j++ {
		name := fmt.Sprintf("job-%d", j)
		minMember := int32(workload.tasksPerJob())
		var podGroup *schedulingv1beta1.PodGroup
		if workload.subGroups == 0 {
			podGroup = util.BuildPodGroupWithNetWorkTopologies(name, searchTestNamespace, "", searchTestQueue, minMember, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier)
			for t := 0; t < workload.tasks; t++ {
				sc.AddPod(util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-task-%d", name, t), "", v1.PodPending, request, name,
					map[string]string{searchTestRoleLabel: "worker"}, selector))
			}
		} else {
			policies := []schedulingv1beta1.SubGroupPolicySpec{
				util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, int32(workload.tasks)),
			}
			// With several policies, a pod belongs to the one it names.
			policyOf := func(group int) map[string]string { return nil }
			if workload.policies > 0 {
				policies = policies[:0]
				for p := 0; p < workload.policies; p++ {
					policies = append(policies, retryTestPolicy(fmt.Sprintf("worker-%d", p), searchTestRackTier, int32(workload.tasks), int32(workload.subGroups)))
				}
				policyOf = func(group int) map[string]string {
					return map[string]string{retryTestPolicyLabel: policies[group/workload.subGroups].Name, tieTestGroupLabel: strconv.Itoa(group)}
				}
			}
			podGroup = util.BuildPodGroupWithSubGroupPolicy(name, searchTestNamespace, "", searchTestQueue, minMember, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, policies)
			for g := 0; g < workload.subGroupsPerJob(); g++ {
				role := fmt.Sprintf("worker-%d", g)
				if workload.policies > 0 && !workload.distinctRoles {
					role = policies[g/workload.subGroups].Name
				}
				for t := 0; t < workload.tasks; t++ {
					labels := map[string]string{searchTestRoleLabel: role}
					maps.Copy(labels, policyOf(g))
					sc.AddPod(util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d-task-%d", name, g, t), "", v1.PodPending, request, name,
						labels, selector))
				}
			}
		}
		podGroup.Spec.MinResources = &minResources
		if workload.antiAffinity {
			podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
		}
		sc.AddPodGroupV1beta1(podGroup)
		fixture.jobs = append(fixture.jobs, api.JobID(searchTestNamespace+"/"+name))
	}

	framework.RegisterPluginBuilder(gang.PluginName, gang.New)
	framework.RegisterPluginBuilder(drf.PluginName, drf.New)
	framework.RegisterPluginBuilder(predicates.PluginName, predicates.New)
	framework.RegisterPluginBuilder(proportion.PluginName, proportion.New)
	framework.RegisterPluginBuilder(nodeorder.PluginName, nodeorder.New)
	framework.RegisterPluginBuilder(networktopologyaware.PluginName, networktopologyaware.New)
	framework.RegisterPluginBuilder(searchTestCounterPlugin, fixture.callbacks.pluginBuilder())
	fixture.tiers = []conf.Tier{
		{Plugins: []conf.PluginOption{searchGangOption()}},
		{Plugins: append([]conf.PluginOption{
			searchCounterOption(),
			{Name: drf.PluginName, EnabledJobOrder: ptr.To(true)},
			{Name: proportion.PluginName, EnabledQueueOrder: ptr.To(true), EnabledAllocatable: ptr.To(true), EnabledOverused: ptr.To(true)},
			{Name: nodeorder.PluginName, EnabledNodeOrder: ptr.To(true)},
		}, searchTopologyOptions()...)},
	}
	if workload.antiAffinity {
		fixture.addGroupTopologyAffinity(workload.usableRegion)
		fixture.addAntiAffinityPeers(shape, workload.peers)
	}
	return fixture
}

// addAntiAffinityPeers adds PodGroups that the term of requiredZoneAntiAffinity
// selects, each with four small pods that run on nodes of the first zone.
func (f *searchBenchFixture) addAntiAffinityPeers(shape searchBenchShape, peers int) {
	const podsPerPeer = 4
	for p := 0; p < peers; p++ {
		name := fmt.Sprintf("anti-affinity-peer-%d", p)
		podGroup := util.BuildPodGroup(name, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
		podGroup.Labels = map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
		f.cache.AddPodGroupV1beta1(podGroup)
		for i := 0; i < podsPerPeer; i++ {
			node := rackTreeNode(0, (p*podsPerPeer+i)%shape.racksPerZone, i%shape.nodesPerRack)
			f.cache.AddPod(util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-%d", name, i), node, v1.PodRunning,
				api.BuildResourceList("10m", "10Mi"), name, nil, nil))
		}
	}
}

// addGroupTopologyAffinity adds group-topology-affinity to the plugins of the
// fixture, with or without the usable region, and a PodGroup that runs in the
// first zone and that the term of requiredZoneAntiAffinity selects. That
// PodGroup has the term as well, so that the session holds a job with a
// required term whatever the workload is.
func (f *searchBenchFixture) addGroupTopologyAffinity(usableRegion bool) {
	const occupant = "anti-affinity-occupant"
	podGroup := util.BuildPodGroup(occupant, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
	podGroup.Labels = map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
	podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
	f.cache.AddPodGroupV1beta1(podGroup)
	f.cache.AddPod(util.BuildPod(searchTestNamespace, occupant+"-0", rackTreeNode(0, 0, 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"), occupant, nil, nil))

	framework.RegisterPluginBuilder(grouptopologyaffinity.PluginName, grouptopologyaffinity.New)
	last := len(f.tiers) - 1
	f.tiers[last].Plugins = append(f.tiers[last].Plugins, antiAffinityTestOption(usableRegion))
}

// placedNodes returns the nodes of the placed tasks of every workload job.
func (f *searchBenchFixture) placedNodes(ssn *framework.Session) map[api.JobID][]string {
	placed := make(map[api.JobID][]string, len(f.jobs))
	for _, id := range f.jobs {
		for _, node := range placedNodes(ssn.Jobs[id]) {
			placed[id] = append(placed[id], node)
		}
	}
	return placed
}

func countPlacedTasks(placed map[api.JobID][]string) int {
	count := 0
	for _, nodes := range placed {
		count += len(nodes)
	}
	return count
}

// searchBenchTestCase is a small workload of the benchmark fixture with what a
// search must achieve for it.
type searchBenchTestCase struct {
	name     string
	shape    searchBenchShape
	workload searchBenchWorkload
	// wantRacks is the number of racks a placed job uses.
	wantRacks int
}

func searchBenchTestCases() []searchBenchTestCase {
	// A rack of two nodes hosts 16 tasks, a rack of one node hosts 8.
	twoNodeRacks := searchBenchShape{zones: 2, racksPerZone: 2, nodesPerRack: 2}
	oneNodeRacks := searchBenchShape{zones: 2, racksPerZone: 2, nodesPerRack: 1}
	fourNodeRacks := searchBenchShape{zones: 2, racksPerZone: 2, nodesPerRack: 4}
	return []searchBenchTestCase{
		{
			name:      "jobs limited to one rack are placed",
			shape:     twoNodeRacks,
			workload:  searchBenchWorkload{jobs: 2, tasks: 8},
			wantRacks: 1,
		},
		{
			name:      "jobs whose SubGroups fit one rack together stay in it",
			shape:     twoNodeRacks,
			workload:  searchBenchWorkload{jobs: 2, subGroups: 2, tasks: 4},
			wantRacks: 1,
		},
		{
			name:      "jobs whose SubGroups fill a rack each use one zone",
			shape:     oneNodeRacks,
			workload:  searchBenchWorkload{jobs: 2, subGroups: 2, tasks: 8},
			wantRacks: 2,
		},
		{
			// The first zone is the fuller one. Its racks have room for a
			// SubGroup only once the pods that are terminating have gone.
			name:      "a job whose SubGroups fill a rack each is bound beside a zone in which it can only wait",
			shape:     oneNodeRacks,
			workload:  searchBenchWorkload{jobs: 1, subGroups: 2, tasks: 8, releasingZones: 1},
			wantRacks: 2,
		},
		{
			name:      "jobs that stay out of an occupied zone are placed in a rack of the other zone",
			shape:     twoNodeRacks,
			workload:  searchBenchWorkload{jobs: 2, tasks: 8, antiAffinity: true},
			wantRacks: 1,
		},
		{
			name:      "with the usable region as well",
			shape:     twoNodeRacks,
			workload:  searchBenchWorkload{jobs: 2, tasks: 8, antiAffinity: true, usableRegion: true},
			wantRacks: 1,
		},
		{
			name:      "and with more PodGroups in the occupied zone",
			shape:     twoNodeRacks,
			workload:  searchBenchWorkload{jobs: 2, tasks: 8, antiAffinity: true, usableRegion: true, peers: 3},
			wantRacks: 1,
		},
		{
			name:     "fragmented nodes fail every rack",
			shape:    twoNodeRacks,
			workload: searchBenchWorkload{jobs: 2, tasks: 1, fragmented: true},
		},
		{
			name:     "racks with room for all tasks but one fail",
			shape:    fourNodeRacks,
			workload: searchBenchWorkload{jobs: 2, tasks: 4, fragmented: true, roomFor: 3},
		},
		{
			name:     "fragmented nodes fail every SubGroup in every rack of every zone",
			shape:    twoNodeRacks,
			workload: searchBenchWorkload{jobs: 2, subGroups: 2, tasks: 1, fragmented: true},
		},
		{
			name:     "a selector no node matches fails every rack",
			shape:    twoNodeRacks,
			workload: searchBenchWorkload{jobs: 2, tasks: 8, unmatchedSelector: true},
		},
	}
}

// The cases run the benchmark workloads on a small tree, so that a change which
// breaks a benchmark fixture is caught by the regular unit tests.
func TestAllocateWithHyperNodeSearch(t *testing.T) {
	tests := searchBenchTestCases()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := newSearchBenchFixture(t, tt.shape, tt.workload)
			t.Cleanup(func() { cache.ShutdownMockSchedulerCache(fixture.cache) })
			ssn := framework.OpenSession(fixture.cache, fixture.tiers, nil)
			defer framework.CloseSession(ssn)

			action := New()
			action.Execute(ssn)

			placed := fixture.placedNodes(ssn)
			require.Equal(t, tt.workload.placeableTasks(), countPlacedTasks(placed))
			if tt.workload.fails() {
				assert.Equal(t, tt.workload.failedTaskAttempts(tt.shape, action.options.fitBound), fixture.callbacks.counts().taskAttempts)
			}
			for id, nodes := range placed {
				racks, zones := sets.New[string](), sets.New[string]()
				for _, node := range nodes {
					racks.Insert(fixture.tree.rackOfNode[node])
					zones.Insert(fixture.tree.zoneOfNode(node))
				}
				assert.Len(t, racks, tt.wantRacks, "racks of job %s", id)
				assert.Len(t, zones, 1, "zones of job %s", id)
			}
		})
	}
}

// BenchmarkAllocateWithHyperNodeSearch measures one allocate execution for jobs
// that must select a HyperNode, excluding fixture setup and Session creation.
// The success cases place every task. The failure cases place none: a trial
// in a candidate HyperNode ends with the first task that finds no node.
func BenchmarkAllocateWithHyperNodeSearch(b *testing.B) {
	rackJobs := searchBenchWorkload{jobs: 20, tasks: 8}
	benchmarks := []struct {
		name     string
		shape    searchBenchShape
		workload searchBenchWorkload
	}{
		{name: "success/rack-jobs", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: rackJobs},
		{name: "success/rack-jobs", shape: searchBenchShape{zones: 8, racksPerZone: 40, nodesPerRack: 16}, workload: rackJobs},
		// Racks above 100 nodes make the predicate helper sample nodes.
		{name: "success/rack-jobs", shape: searchBenchShape{zones: 2, racksPerZone: 4, nodesPerRack: 128}, workload: rackJobs},
		{name: "success/rack-jobs", shape: searchBenchShape{zones: 20, racksPerZone: 100, nodesPerRack: 2}, workload: searchBenchWorkload{jobs: 5, tasks: 2}},
		{name: "success/rack-jobs", shape: searchBenchShape{zones: 100, racksPerZone: 100, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 2, tasks: 2}},
		// The SubGroups of a job fit one rack together.
		{name: "success/subgroup-jobs", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 4}},
		// Every SubGroup fills a rack, so a job needs a zone. Both zones have
		// room for every job, which keeps the size of the search the same
		// whichever of them the earlier jobs took.
		{name: "success/subgroup-jobs", shape: searchBenchShape{zones: 2, racksPerZone: 32, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 8}},
		// As above, with sixteen zones that have room for two jobs each.
		{name: "success/subgroup-jobs", shape: searchBenchShape{zones: 16, racksPerZone: 8, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 8}},
		// As above, with a zone in which the jobs can only wait. It is the
		// fullest zone until another one holds a job.
		{name: "success/subgroup-jobs", shape: searchBenchShape{zones: 16, racksPerZone: 8, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 8, releasingZones: 1}},
		// The jobs stay out of the first of the four zones, by the names of the
		// HyperNodes or, with the usable region, by its nodes.
		{name: "success/anti-affinity", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, antiAffinity: true}},
		{name: "success/anti-affinity", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, antiAffinity: true, usableRegion: true}},
		// As above, with many PodGroups that the term selects: what the term
		// excludes is worked out from the pods of every one of them.
		{name: "success/anti-affinity", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, antiAffinity: true, peers: 64}},
		{name: "success/anti-affinity", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, antiAffinity: true, peers: 64, usableRegion: true}},
		{name: "success/anti-affinity", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, antiAffinity: true, peers: 512}},
		{name: "success/anti-affinity", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, antiAffinity: true, peers: 512, usableRegion: true}},
		{name: "failure/fragmented", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, fragmented: true}},
		{name: "failure/fragmented", shape: searchBenchShape{zones: 8, racksPerZone: 40, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, fragmented: true}},
		{name: "failure/fragmented", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 4, fragmented: true}},
		// Every rack has room for seven of the eight tasks of a job.
		{name: "failure/fragmented", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, fragmented: true, roomFor: 7}},
		{name: "failure/unmatched-selector", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8, unmatchedSelector: true}},
		// A gang of a thousand tasks, in racks that could hold it.
		{name: "failure/unmatched-selector", shape: searchBenchShape{zones: 2, racksPerZone: 16, nodesPerRack: 128}, workload: searchBenchWorkload{jobs: 2, tasks: 1000, unmatchedSelector: true}},
		// A job of two policies whose SubGroups fill a rack each, in zones
		// that are one rack short for it: every SubGroup but one is placed in
		// each zone before the job is given up, which is what the retry with
		// other orders of the SubGroups begins from. The SubGroups of a
		// policy are of one kind; in the rows that follow the first one, all
		// SubGroups are of one kind, and each is a kind of its own.
		{name: "failure/short-of-rack", shape: searchBenchShape{zones: 2, racksPerZone: 32, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 16, tasks: 8, shortOfRack: shortOfRackByPool}},
		{name: "failure/short-of-rack", shape: searchBenchShape{zones: 2, racksPerZone: 32, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 1, policies: 1, subGroups: 32, tasks: 8, shortOfRack: shortOfRackByPool}},
		{name: "failure/short-of-rack", shape: searchBenchShape{zones: 2, racksPerZone: 32, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 16, tasks: 8, shortOfRack: shortOfRackByPool, distinctRoles: true}},
		{name: "failure/short-of-rack", shape: searchBenchShape{zones: 2, racksPerZone: 33, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 16, tasks: 8, shortOfRack: shortOfRackByRoom}},
		{name: "failure/short-of-rack", shape: searchBenchShape{zones: 2, racksPerZone: 128, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 64, tasks: 8, shortOfRack: shortOfRackByPool}},
		{name: "failure/short-of-rack", shape: searchBenchShape{zones: 2, racksPerZone: 129, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 64, tasks: 8, shortOfRack: shortOfRackByRoom}},
	}
	for _, bm := range benchmarks {
		b.Run(fmt.Sprintf("%s/racks=%d/nodes=%d/%s", bm.name, bm.shape.racks(), bm.shape.nodes(), bm.workload), func(b *testing.B) {
			b.ReportAllocs()
			var total searchCallbackCounts
			for i := 0; i < b.N; i++ {
				// Release each iteration's cache immediately; b.Cleanup would
				// retain every cache until the benchmark ends.
				func() {
					b.StopTimer()
					fixture := newSearchBenchFixture(b, bm.shape, bm.workload)
					defer cache.ShutdownMockSchedulerCache(fixture.cache)
					ssn := framework.OpenSession(fixture.cache, fixture.tiers, nil)
					defer framework.CloseSession(ssn)
					action := New()
					b.StartTimer()
					action.Execute(ssn)
					b.StopTimer()
					counts := fixture.callbacks.counts()
					require.Equal(b, bm.workload.placeableTasks(), countPlacedTasks(fixture.placedNodes(ssn)))
					// A job that is short of a rack places SubGroups in its
					// trials: how many tasks they try depends on the search.
					if bm.workload.fails() && bm.workload.shortOfRack == "" {
						require.Equal(b, bm.workload.failedTaskAttempts(bm.shape, action.options.fitBound), counts.taskAttempts)
					}
					total.taskAttempts += counts.taskAttempts
					total.predicates += counts.predicates
					total.allocates += counts.allocates
					total.deallocates += counts.deallocates
				}()
			}
			b.ReportMetric(float64(total.taskAttempts)/float64(b.N), "task-attempts/op")
			b.ReportMetric(float64(total.predicates)/float64(b.N), "predicates/op")
			b.ReportMetric(float64(total.allocates)/float64(b.N), "allocate-events/op")
			b.ReportMetric(float64(total.deallocates)/float64(b.N), "deallocate-events/op")
		})
	}
}
