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
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	grouptopologyaffinity "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	searchTestRegionTier = 3
	searchTestRegion     = "region"
	// The PodGroups that must not share a zone carry this label.
	antiAffinityTestLabel = "app"
	antiAffinityTestApp   = "inference"
	// A node offers 8 cards and a task requests 6, so a node hosts one task.
	antiAffinityTestCard = "example.com/card"
)

// addRegion puts the zones of the tree under one HyperNode of tier 3.
func (tree *rackTree) addRegion() {
	nodes := sets.New[string]()
	var zones []string
	var members []api.MemberConfig
	for zone := range tree.byTier[searchTestZoneTier] {
		zones = append(zones, zone)
		members = append(members, api.MemberConfig{Name: zone, Type: topologyv1alpha1.MemberTypeHyperNode, Selector: "exact"})
		nodes = nodes.Union(tree.realNodes[zone])
		tree.hyperNodes[zone].Parent = searchTestRegion
	}
	region := api.NewHyperNodeInfo(api.BuildHyperNode(searchTestRegion, searchTestRegionTier, members))
	region.Children.Insert(zones...)
	tree.hyperNodes[searchTestRegion] = region
	tree.byTier[searchTestRegionTier] = sets.New(searchTestRegion)
	tree.realNodes[searchTestRegion] = nodes
}

// antiAffinityTestOption enables group-topology-affinity with or without the
// usable region.
func antiAffinityTestOption(usableRegion bool) conf.PluginOption {
	return conf.PluginOption{
		Name:                     grouptopologyaffinity.PluginName,
		EnabledHyperNodeGradient: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true),
		Arguments: map[string]interface{}{grouptopologyaffinity.UsableRegionEnable: usableRegion},
	}
}

// antiAffinityTestTiers enables gang, predicates, network-topology-aware and
// group-topology-affinity, the latter with or without the usable region.
func antiAffinityTestTiers(usableRegion bool) []conf.Tier {
	tiers := searchTestTiers()
	tiers[1].Plugins = append(tiers[1].Plugins, antiAffinityTestOption(usableRegion))
	return tiers
}

func antiAffinityTestPlugins() map[string]framework.PluginBuilder {
	return map[string]framework.PluginBuilder{grouptopologyaffinity.PluginName: grouptopologyaffinity.New}
}

// antiAffinityTestPod builds a pod that requests the given number of cards.
func antiAffinityTestPod(group, name, node string, phase v1.PodPhase, cards int, labels map[string]string) *v1.Pod {
	return util.BuildPod(searchTestNamespace, name, node, phase,
		api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: antiAffinityTestCard, Value: strconv.Itoa(cards)}), group, labels, nil)
}

// requiredZoneAntiAffinity keeps a PodGroup out of the zones that PodGroups of
// the test application occupy.
func requiredZoneAntiAffinity() *schedulingv1beta1.TopologyAffinitySpec {
	return &schedulingv1beta1.TopologyAffinitySpec{
		PodGroupAntiAffinity: &schedulingv1beta1.PodGroupAntiAffinity{
			Required: []schedulingv1beta1.PodGroupAffinityTerm{{
				PodGroupSelector: &metav1.LabelSelector{MatchLabels: map[string]string{antiAffinityTestLabel: antiAffinityTestApp}},
				TopologyTier:     ptr.To(int32(searchTestZoneTier)),
			}},
		},
	}
}

// The SubGroups of the job of an antiAffinityScenario.
const (
	// noSubGroups: the job has no SubGroup policy.
	noSubGroups = iota
	// rackSubGroups: every task is a SubGroup of its own that must fit a rack.
	// Half of them are of the role prefill, the others decode.
	rackSubGroups
	// zoneSubGroups: the tasks form SubGroups of two that must fit a zone.
	zoneSubGroups
)

// antiAffinityScenario is a job that has to stay out of the zone in which
// another PodGroup of its application runs.
//
// The cluster has the zones A, B and C of two racks of one node each, and a
// node hosts one task. The other PodGroup runs in zone A.
type antiAffinityScenario struct {
	tasks int
	// mode and tier are the network topology of the job, if any.
	mode      schedulingv1beta1.NetworkTopologyMode
	tier      int
	subGroups int
	// withoutAntiAffinity leaves the anti-affinity term out of the job.
	withoutAntiAffinity bool
	// withoutRegion leaves the zones without a common HyperNode.
	withoutRegion bool
	// runningOn lists the nodes on which the first tasks of the job run
	// already. The other tasks are pending.
	runningOn []string
}

const (
	antiAffinityOccupiedZone = 0
	antiAffinityOccupant     = "anchor"
	antiAffinityCardsPerNode = 8
	antiAffinityCardsPerTask = 6
)

// fixture returns the session of the scenario, with or without the usable
// region.
func (s antiAffinityScenario) fixture(usableRegion bool) searchFixture {
	tree := newRackTree([]int{2, 2, 2}, 1, api.BuildResourceList("32", "64Gi",
		api.ScalarResource{Name: antiAffinityTestCard, Value: strconv.Itoa(antiAffinityCardsPerNode)}, api.ScalarResource{Name: "pods", Value: "110"}))
	if !s.withoutRegion {
		tree.addRegion()
	}
	application := map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
	occupant := util.BuildPodGroup(antiAffinityOccupant, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
	occupant.Labels = application
	pods := []*v1.Pod{antiAffinityTestPod(antiAffinityOccupant, antiAffinityOccupant+"-0", rackTreeNode(antiAffinityOccupiedZone, 0, 0), v1.PodRunning, 1, nil)}

	podGroup := util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, int32(s.tasks), nil, schedulingv1beta1.PodGroupInqueue)
	podGroup.Labels = application
	if s.mode != "" {
		podGroup.Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{Mode: s.mode, HighestTierAllowed: ptr.To(s.tier)}
	}
	if !s.withoutAntiAffinity {
		podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
	}
	// subGroupPolicy builds a policy whose SubGroups, of the given size, must
	// each fit one HyperNode of the tier.
	subGroupPolicy := func(role string, size, minSubGroups int32, tier int) schedulingv1beta1.SubGroupPolicySpec {
		return schedulingv1beta1.SubGroupPolicySpec{
			Name:           role,
			LabelSelector:  &metav1.LabelSelector{MatchLabels: map[string]string{searchTestRoleLabel: role}},
			MatchLabelKeys: []string{"index"},
			SubGroupSize:   ptr.To(size),
			MinSubGroups:   ptr.To(minSubGroups),
			NetworkTopology: &schedulingv1beta1.NetworkTopologySpec{
				Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(tier),
			},
		}
	}
	half := int32(s.tasks / 2)
	switch s.subGroups {
	case rackSubGroups:
		podGroup.Spec.SubGroupPolicy = []schedulingv1beta1.SubGroupPolicySpec{
			subGroupPolicy("prefill", 1, half, searchTestRackTier),
			subGroupPolicy("decode", 1, int32(s.tasks)-half, searchTestRackTier),
		}
	case zoneSubGroups:
		podGroup.Spec.SubGroupPolicy = []schedulingv1beta1.SubGroupPolicySpec{subGroupPolicy("worker", 2, half, searchTestZoneTier)}
	}
	for i := 0; i < s.tasks; i++ {
		role, index := "worker", i
		switch {
		case s.subGroups == rackSubGroups && i < int(half):
			role = "prefill"
		case s.subGroups == rackSubGroups:
			role = "decode"
		case s.subGroups == zoneSubGroups:
			index = i / 2
		}
		node, phase := "", v1.PodPending
		if i < len(s.runningOn) {
			node, phase = s.runningOn[i], v1.PodRunning
		}
		pods = append(pods, antiAffinityTestPod(searchTestJob, fmt.Sprintf("%s-%s-%d", searchTestJob, role, i), node, phase, antiAffinityCardsPerTask,
			map[string]string{searchTestRoleLabel: role, "index": strconv.Itoa(index)}))
	}
	return searchFixture{
		tree:      tree,
		podGroups: []*schedulingv1beta1.PodGroup{occupant, podGroup},
		pods:      pods,
		tiers:     antiAffinityTestTiers(usableRegion),
		plugins:   antiAffinityTestPlugins(),
	}
}

// A required PodGroup anti-affinity term keeps a job out of the zones that a
// matching PodGroup occupies. It does not ask for the job to be in one zone.
//
// The four tasks of the job fit the four nodes of the zones B and C, and no
// single zone. Without the usable region the job is offered the zones B and C
// and their racks, each of which is too small, and not the region that holds
// them, so it is not placed. With the usable region the region stays a
// candidate, of which the job uses the nodes outside zone A.
func TestAllocateWithRequiredPodGroupAntiAffinity(t *testing.T) {
	const hardTopology, softTopology = schedulingv1beta1.HardNetworkTopologyMode, schedulingv1beta1.SoftNetworkTopologyMode
	tests := []struct {
		name     string
		scenario antiAffinityScenario
		// want and wantWithUsableRegion are the numbers of tasks placed
		// without and with the usable region.
		want                 int
		wantWithUsableRegion int
	}{
		{
			name:     "SubGroups that must each fit a rack",
			scenario: antiAffinityScenario{tasks: 4, subGroups: rackSubGroups},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "a job without SubGroups",
			scenario: antiAffinityScenario{tasks: 4},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "a job that must fit the region, with SubGroups that must each fit a rack",
			scenario: antiAffinityScenario{tasks: 4, mode: hardTopology, tier: searchTestRegionTier, subGroups: rackSubGroups},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "a job without SubGroups that must fit the region",
			scenario: antiAffinityScenario{tasks: 4, mode: hardTopology, tier: searchTestRegionTier},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "SubGroups of two tasks that must each fit a zone",
			scenario: antiAffinityScenario{tasks: 4, subGroups: zoneSubGroups},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "a job that prefers one zone, with SubGroups that must each fit a rack",
			scenario: antiAffinityScenario{tasks: 4, mode: softTopology, tier: searchTestZoneTier, subGroups: rackSubGroups},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "zones without a common HyperNode, SubGroups that must each fit a rack",
			scenario: antiAffinityScenario{tasks: 4, subGroups: rackSubGroups, withoutRegion: true},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "zones without a common HyperNode, a job without SubGroups",
			scenario: antiAffinityScenario{tasks: 4, withoutRegion: true},
			want:     0, wantWithUsableRegion: 4,
		},
		{
			name:     "a job of two tasks fits a free zone either way",
			scenario: antiAffinityScenario{tasks: 2, subGroups: rackSubGroups},
			want:     2, wantWithUsableRegion: 2,
		},
		{
			name:     "a job without the term is placed either way",
			scenario: antiAffinityScenario{tasks: 4, subGroups: rackSubGroups, withoutAntiAffinity: true},
			want:     4, wantWithUsableRegion: 4,
		},
		{
			name:     "a job that must fit one zone needs two and is not placed either way",
			scenario: antiAffinityScenario{tasks: 4, mode: hardTopology, tier: searchTestZoneTier, subGroups: rackSubGroups},
			want:     0, wantWithUsableRegion: 0,
		},
		{
			name:     "a job of five tasks finds four nodes outside the occupied zone and is not placed either way",
			scenario: antiAffinityScenario{tasks: 5},
			want:     0, wantWithUsableRegion: 0,
		},
	}
	for _, tt := range tests {
		for _, usableRegion := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/usableRegion=%t", tt.name, usableRegion), func(t *testing.T) {
				fixture := tt.scenario.fixture(usableRegion)

				ssn := fixture.execute(t, &searchCallbacks{})

				want := tt.want
				if usableRegion {
					want = tt.wantWithUsableRegion
				}
				placed := placedNodes(ssn.Jobs[searchTestJobID()])
				require.Len(t, placed, want, describeSearchResult(ssn))
				nodes := sets.New[string]()
				for task, node := range placed {
					if !tt.scenario.withoutAntiAffinity {
						assert.NotEqual(t, rackTreeZone(antiAffinityOccupiedZone), fixture.tree.zoneOfNode(node), "%s is in the zone the job has to stay out of", task)
					}
					nodes.Insert(node)
				}
				assert.Len(t, nodes, len(placed), "a node has room for one task")
			})
		}
	}
}

// A job that is placed without the usable region is placed on the same nodes
// with it: the HyperNodes it was offered before come first, with the same
// nodes. The deterministic tie-break makes the two sessions comparable.
func TestAllocateUsableRegionKeepsPlacements(t *testing.T) {
	const hardTopology = schedulingv1beta1.HardNetworkTopologyMode
	tests := []struct {
		name     string
		scenario antiAffinityScenario
	}{
		{name: "SubGroups that must each fit a rack", scenario: antiAffinityScenario{tasks: 2, subGroups: rackSubGroups}},
		{name: "a job without SubGroups", scenario: antiAffinityScenario{tasks: 2}},
		{name: "a job that must fit a zone", scenario: antiAffinityScenario{tasks: 2, mode: hardTopology, tier: searchTestZoneTier}},
		{name: "a job that must fit a rack", scenario: antiAffinityScenario{tasks: 1, mode: hardTopology, tier: searchTestRackTier}},
		{name: "SubGroups of two tasks that must each fit a zone", scenario: antiAffinityScenario{tasks: 2, subGroups: zoneSubGroups}},
		{name: "zones without a common HyperNode", scenario: antiAffinityScenario{tasks: 2, withoutRegion: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			placements := map[bool]string{}
			for _, usableRegion := range []bool{false, true} {
				ssn := tt.scenario.fixture(usableRegion).execute(t, &searchCallbacks{}, conf.EnableDeterministicTieBreakKey)
				job := ssn.Jobs[searchTestJobID()]
				require.Len(t, placedNodes(job), tt.scenario.tasks, describeSearchResult(ssn))
				placements[usableRegion] = describePlacement(job)
			}
			assert.Equal(t, placements[false], placements[true])
		})
	}
}

// A job that was placed across the free zones with the usable region can lose
// pods. Pods that come back are placed as the configuration at that time says:
// without the usable region, in one free zone. A single pod finds the zone that
// has room for it. Pods that are missing in both zones find no zone that holds
// them together.
func TestAllocateAfterPlacementAcrossZones(t *testing.T) {
	var (
		zoneB = []string{rackTreeNode(1, 0, 0), rackTreeNode(1, 1, 0)}
		zoneC = []string{rackTreeNode(2, 0, 0), rackTreeNode(2, 1, 0)}
	)
	tests := []struct {
		name      string
		runningOn []string
		// want and wantWithUsableRegion are the numbers of pending tasks
		// placed without and with the usable region.
		want                 int
		wantWithUsableRegion int
	}{
		{
			name:      "one task is missing",
			runningOn: []string{zoneB[0], zoneB[1], zoneC[0]},
			want:      1, wantWithUsableRegion: 1,
		},
		{
			name:      "a task is missing in each of the two zones",
			runningOn: []string{zoneB[0], zoneC[0]},
			want:      0, wantWithUsableRegion: 2,
		},
		{
			name:      "two tasks are missing in one zone",
			runningOn: []string{zoneB[0], zoneB[1]},
			want:      2, wantWithUsableRegion: 2,
		},
	}
	for _, tt := range tests {
		for _, usableRegion := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/usableRegion=%t", tt.name, usableRegion), func(t *testing.T) {
				fixture := antiAffinityScenario{tasks: 4, runningOn: tt.runningOn}.fixture(usableRegion)

				ssn := fixture.execute(t, &searchCallbacks{})

				want := tt.want
				if usableRegion {
					want = tt.wantWithUsableRegion
				}
				placed := placedNodes(ssn.Jobs[searchTestJobID()])
				require.Len(t, placed, want, describeSearchResult(ssn))
				for task, node := range placed {
					assert.NotEqual(t, rackTreeZone(antiAffinityOccupiedZone), fixture.tree.zoneOfNode(node), "%s is in the zone the job has to stay out of", task)
				}
			})
		}
	}
}

// antiAffinityTestJob builds another PodGroup of the given number of tasks, with
// its pending pods, that is turned to before or after the job of the scenario
// by the time it was created. With the term it has to stay out of the zones of
// the application, of which it is a part itself.
func antiAffinityTestJob(name string, tasks, minMember int, withTerm bool, created time.Time) (*schedulingv1beta1.PodGroup, []*v1.Pod) {
	podGroup := util.BuildPodGroup(name, searchTestNamespace, searchTestQueue, int32(minMember), nil, schedulingv1beta1.PodGroupInqueue)
	podGroup.CreationTimestamp = metav1.NewTime(created)
	if withTerm {
		podGroup.Labels = map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
		podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
	}
	pods := make([]*v1.Pod, 0, tasks)
	for i := 0; i < tasks; i++ {
		pods = append(pods, antiAffinityTestPod(name, fmt.Sprintf("%s-%d", name, i), "", v1.PodPending, antiAffinityCardsPerTask, nil))
	}
	return podGroup, pods
}

// createdAt sets when the job of the scenario was created.
func (f searchFixture) createdAt(created time.Time) {
	for _, podGroup := range f.podGroups {
		if podGroup.Name == searchTestJob {
			podGroup.CreationTimestamp = metav1.NewTime(created)
		}
	}
}

// A job that is placed across the free zones uses them. A job that comes after
// it in the session and has to stay out of the same zones finds no free zone
// left, where without the usable region the first job is not placed and the
// second one gets a zone. The order of the jobs decides.
//
// The job of four tasks needs the zones B and C. The other job has two tasks,
// fits either zone, and is of the same application: each keeps the other out
// of the zones it is placed in.
func TestAllocateUsableRegionJobOrder(t *testing.T) {
	const small = "small"
	start := time.Unix(1700000000, 0)
	tests := []struct {
		name string
		// smallFirst tells that the job of two tasks is turned to first.
		smallFirst bool
		// want and wantSmall are the numbers of tasks placed of the job of
		// four tasks and of the job of two, by whether the usable region is on.
		want      map[bool]int
		wantSmall map[bool]int
	}{
		{
			name:      "the job that needs two zones comes first",
			want:      map[bool]int{false: 0, true: 4},
			wantSmall: map[bool]int{false: 2, true: 0},
		},
		{
			name:       "the job that fits one zone comes first",
			smallFirst: true,
			want:       map[bool]int{false: 0, true: 0},
			wantSmall:  map[bool]int{false: 2, true: 2},
		},
	}
	for _, tt := range tests {
		for _, usableRegion := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/usableRegion=%t", tt.name, usableRegion), func(t *testing.T) {
				fixture := antiAffinityScenario{tasks: 4}.fixture(usableRegion)
				fixture.createdAt(start.Add(time.Minute))
				created := start.Add(2 * time.Minute)
				if tt.smallFirst {
					created = start
				}
				podGroup, pods := antiAffinityTestJob(small, 2, 2, true, created)
				fixture.podGroups = append(fixture.podGroups, podGroup)
				fixture.pods = append(fixture.pods, pods...)

				ssn := fixture.execute(t, &searchCallbacks{})

				assert.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), tt.want[usableRegion], "tasks of the job that needs two zones")
				placed := placedNodes(ssn.Jobs[api.JobID(searchTestNamespace+"/"+small)])
				assert.Len(t, placed, tt.wantSmall[usableRegion], "tasks of the job that fits one zone")
				for task, node := range placed {
					assert.NotEqual(t, rackTreeZone(antiAffinityOccupiedZone), fixture.tree.zoneOfNode(node), "%s is in the zone the job has to stay out of", task)
				}
			})
		}
	}
}

// The pods that a job has beyond its minimum are placed after the other jobs
// had their turn. When a job that needs the free zones is placed in between,
// they find the nodes taken, where without the usable region that job is not
// placed and leaves the nodes to them.
//
// The elastic job has five tasks, needs one of them and has no term. Its first
// task is placed on the node it was nominated to, in the occupied zone, which
// makes the job ready. The job of four tasks then gets the zones B and C, and
// one node is left for the other tasks of the elastic job.
func TestAllocateUsableRegionElasticLeftovers(t *testing.T) {
	const elastic = "elastic"
	start := time.Unix(1700000000, 0)
	want := map[bool]int{false: 0, true: 4}
	wantElastic := map[bool]int{false: 5, true: 2}
	for _, usableRegion := range []bool{false, true} {
		t.Run(fmt.Sprintf("usableRegion=%t", usableRegion), func(t *testing.T) {
			fixture := antiAffinityScenario{tasks: 4}.fixture(usableRegion)
			fixture.createdAt(start.Add(time.Minute))
			podGroup, pods := antiAffinityTestJob(elastic, 5, 1, false, start)
			for _, pod := range pods {
				pod.Status.NominatedNodeName = rackTreeNode(antiAffinityOccupiedZone, 1, 0)
			}
			fixture.podGroups = append(fixture.podGroups, podGroup)
			fixture.pods = append(fixture.pods, pods...)

			ssn := fixture.execute(t, &searchCallbacks{})

			assert.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), want[usableRegion], "tasks of the job that needs two zones")
			assert.Len(t, placedNodes(ssn.Jobs[api.JobID(searchTestNamespace+"/"+elastic)]), wantElastic[usableRegion], "tasks of the elastic job")
		})
	}
}

// A job that can use no node of the HyperNodes it may be placed in is tried in
// none of them, and reports what keeps it out.
func TestAllocateUsableRegionWithoutUsableNodes(t *testing.T) {
	tests := []struct {
		name        string
		scenario    antiAffinityScenario
		occupied    []int
		wantSummary string
	}{
		{
			name:     "every zone is occupied",
			scenario: antiAffinityScenario{tasks: 2},
			occupied: []int{1, 2},
			wantSummary: "0/11 hyperNodes available: tier-4 0/1 (1 excluded by podGroupAntiAffinity); tier-3 0/1 (1 excluded by podGroupAntiAffinity); " +
				"tier-2 0/3 (3 excluded by podGroupAntiAffinity); tier-1 0/6 (6 excluded by podGroupAntiAffinity)",
		},
		{
			// A task of the job runs on the free node of the occupied zone, and
			// the job must fit one zone: the HyperNodes it is limited to are that
			// zone and its racks, none of which it can use.
			name: "the zone the job is limited to is occupied",
			scenario: antiAffinityScenario{
				tasks: 2, mode: schedulingv1beta1.HardNetworkTopologyMode, tier: searchTestZoneTier,
				runningOn: []string{rackTreeNode(antiAffinityOccupiedZone, 1, 0)},
			},
			wantSummary: "0/11 hyperNodes available: tier-4 0/1 (1 networkTopology); tier-3 0/1 (1 networkTopology); " +
				"tier-2 0/3 (2 networkTopology, 1 excluded by podGroupAntiAffinity); tier-1 0/6 (4 networkTopology, 2 excluded by podGroupAntiAffinity)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := tt.scenario.fixture(true)
			for i, zone := range tt.occupied {
				fixture.pods = append(fixture.pods, antiAffinityTestPod(antiAffinityOccupant, fmt.Sprintf("%s-%d", antiAffinityOccupant, i+1),
					rackTreeNode(zone, 0, 0), v1.PodRunning, 1, nil))
			}
			callbacks := &searchCallbacks{}

			ssn := fixture.execute(t, callbacks)

			job := ssn.Jobs[searchTestJobID()]
			assert.Empty(t, placedNodes(job))
			assert.Equal(t, tt.wantSummary, job.JobFitErrors)
			assert.Zero(t, callbacks.counts().taskAttempts, "no task is tried")
		})
	}
}

// What a job reports about the HyperNodes it is kept out of counts the
// HyperNodes that no other plugin removed: a HyperNode that the network
// topology of the job rules out is reported for that alone. A HyperNode of
// which the job can use a part can lack the resources the job asks for, and is
// then listed for both.
func TestAllocateUsableRegionSummaryWithOtherPlugins(t *testing.T) {
	moreThanTheRegion := api.BuildResourceList("4", "4Gi", api.ScalarResource{Name: antiAffinityTestCard, Value: strconv.Itoa(5 * antiAffinityCardsPerNode)})
	tests := []struct {
		name         string
		scenario     antiAffinityScenario
		minResources *v1.ResourceList
		wantPlaced   int
		wantSummary  string
	}{
		{
			name:       "the cluster as a whole is ruled out by the network topology of the job",
			scenario:   antiAffinityScenario{tasks: 4, mode: schedulingv1beta1.HardNetworkTopologyMode, tier: searchTestRegionTier},
			wantPlaced: 4,
			wantSummary: "7/11 hyperNodes available: tier-4 0/1 (1 networkTopology); tier-3 1/1 (1 partly excluded by podGroupAntiAffinity); " +
				"tier-2 2/3 (1 excluded by podGroupAntiAffinity); tier-1 4/6 (2 excluded by podGroupAntiAffinity)",
		},
		{
			// The PodGroup asks for more cards than the four nodes outside the
			// occupied zone have.
			name:         "the nodes the job can use lack the resources it asks for",
			scenario:     antiAffinityScenario{tasks: 4},
			minResources: &moreThanTheRegion,
			wantSummary: "0/11 hyperNodes available (minResource: cpu 4000.00, memory 4294967296.00, example.com/card 40000.00): " +
				"tier-4 0/1 (1 partly excluded by podGroupAntiAffinity, 1 minResource); tier-3 0/1 (1 partly excluded by podGroupAntiAffinity, 1 minResource); " +
				"tier-2 0/3 (1 excluded by podGroupAntiAffinity, 2 minResource); tier-1 0/6 (2 excluded by podGroupAntiAffinity, 4 minResource)",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := tt.scenario.fixture(true)
			for _, podGroup := range fixture.podGroups {
				if podGroup.Name == searchTestJob {
					podGroup.Spec.MinResources = tt.minResources
				}
			}

			ssn := fixture.execute(t, &searchCallbacks{})

			job := ssn.Jobs[searchTestJobID()]
			assert.Len(t, placedNodes(job), tt.wantPlaced, describeSearchResult(ssn))
			assert.Equal(t, tt.wantSummary, job.JobFitErrors)
		})
	}
}

// The zones of a job with SubGroups are ranked for the job, when the
// configuration asks for that, by the nodes of a zone the job can use.
//
// The job has two SubGroups that fill a rack each and must fit one zone. Both
// zones have two empty racks for it.
//   - The first zone has a third rack, which another PodGroup fills: 8 of its 24
//     CPUs are in use. With a SubGroup in it, it is filled to 16/24.
//   - The second zone has four racks, with 12 of 32 CPUs in use. With a SubGroup
//     in it, it is filled to 20/32, less than the first one.
//
// When the job has to stay out of the rack of the other PodGroup, the first
// zone is for the job two empty racks, which a SubGroup fills to 8/16: the
// second zone is the fuller one.
func TestAllocateUsableRegionRanksZonesOfSubGroupJob(t *testing.T) {
	tests := []struct {
		name string
		// sameApplication tells whether the PodGroup that fills the rack is of
		// the application of the job, which then has to stay out of that rack.
		sameApplication bool
		wantZone        string
	}{
		{name: "a job that can use the whole zone is placed in the zone that is fuller as a whole", wantZone: rackTreeZone(0)},
		{name: "a job that is kept out of a rack is placed in the zone that is fuller where it can use it", sameApplication: true, wantZone: rackTreeZone(1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{3, 4}, 1, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			occupant := util.BuildPodGroup(antiAffinityOccupant, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
			if tt.sameApplication {
				occupant.Labels = map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
			}
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("8", "8Gi"))
			podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
			podGroup.Spec.TopologyAffinity.PodGroupAntiAffinity.Required[0].TopologyTier = ptr.To(int32(searchTestRackTier))
			pods = append(pods, util.BuildPod(searchTestNamespace, antiAffinityOccupant+"-0", rackTreeNode(0, 0, 0), v1.PodRunning,
				api.BuildResourceList("8", "8Gi"), antiAffinityOccupant, nil, nil))
			pods = append(pods, searchTestOccupants(1, 0, []int{8})...)
			pods = append(pods, searchTestOccupants(1, 1, []int{4})...)
			fixture := searchFixture{
				tree:      tree,
				podGroups: []*schedulingv1beta1.PodGroup{occupant, podGroup},
				pods:      pods,
				tiers:     antiAffinityTestTiers(true),
				plugins:   antiAffinityTestPlugins(),
			}

			ssn := fixture.execute(t, &searchCallbacks{}, conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey)

			placed := placedNodes(ssn.Jobs[searchTestJobID()])
			require.Len(t, placed, 2, describeSearchResult(ssn))
			for task, node := range placed {
				assert.Equal(t, tt.wantZone, tree.zoneOfNode(node), "zone of %s", task)
			}
		})
	}
}

// The usable region changes nothing for jobs without a required term: the jobs
// of the benchmark workloads get the same nodes and report the same, in a
// session in which another PodGroup has a required term. The jobs of the
// workloads that have a required term fit a rack of the free zone and are
// placed on the same nodes either way; what they report differs.
func TestAllocateUsableRegionPlacesTheSame(t *testing.T) {
	for _, tt := range searchBenchTestCases() {
		if tt.workload.usableRegion {
			continue // the case before it, run with the usable region below
		}
		t.Run(tt.name, func(t *testing.T) {
			reports := map[bool]string{}
			placed := map[bool]map[api.JobID][]string{}
			for _, usableRegion := range []bool{false, true} {
				workload := tt.workload
				workload.usableRegion = usableRegion
				fixture := newSearchBenchFixture(t, tt.shape, workload)
				if !workload.antiAffinity {
					fixture.addGroupTopologyAffinity(usableRegion)
				}
				ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(conf.EnableDeterministicTieBreakKey))
				New().Execute(ssn)
				reports[usableRegion] = describeSearchResult(ssn)
				placed[usableRegion] = fixture.placedNodes(ssn)
				for _, nodes := range placed[usableRegion] {
					slices.Sort(nodes)
				}
				framework.CloseSession(ssn)
				cache.ShutdownMockSchedulerCache(fixture.cache)
			}

			assert.Equal(t, placed[false], placed[true])
			if !tt.workload.antiAffinity {
				assert.Equal(t, reports[false], reports[true])
			}
		})
	}
}

// A job that is placed in a HyperNode of which it can use a part is recorded
// where its tasks are.
func TestAllocateUsableRegionPlacementRecord(t *testing.T) {
	tests := []struct {
		name  string
		build func() searchFixture
		// wantRecord returns the HyperNode the job must be recorded in.
		wantRecord func(tree *rackTree, placed map[string]string) string
	}{
		{
			// The job is placed in the region, of which it uses the zones B and C.
			name:       "tasks in two zones of a region are recorded in the region",
			build:      func() searchFixture { return antiAffinityScenario{tasks: 4}.fixture(true) },
			wantRecord: func(*rackTree, map[string]string) string { return searchTestRegion },
		},
		{
			// The job has to stay out of the rack in which another PodGroup of
			// its application runs. Its PodGroup asks for more resources than a
			// rack has, so the job is placed in the zone, of which it uses the
			// two other racks. Its two tasks fit one node: they are in one rack.
			name: "tasks in one rack of a zone are recorded in the rack",
			build: func() searchFixture {
				tree := newRackTree([]int{3}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				application := map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
				occupant := util.BuildPodGroup(antiAffinityOccupant, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
				occupant.Labels = application
				podGroup := util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, 2, nil, schedulingv1beta1.PodGroupInqueue)
				podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
				podGroup.Spec.TopologyAffinity.PodGroupAntiAffinity.Required[0].TopologyTier = ptr.To(int32(searchTestRackTier))
				moreThanARack := api.BuildResourceList("20", "2Gi")
				podGroup.Spec.MinResources = &moreThanARack
				return searchFixture{
					tree:      tree,
					podGroups: []*schedulingv1beta1.PodGroup{occupant, podGroup},
					pods: []*v1.Pod{
						util.BuildPod(searchTestNamespace, antiAffinityOccupant+"-0", rackTreeNode(0, 0, 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"), antiAffinityOccupant, nil, nil),
						searchTestTask("task-0", "4", "worker", nil, nil),
						searchTestTask("task-1", "4", "worker", nil, nil),
					},
					tiers:   antiAffinityTestTiers(true),
					plugins: antiAffinityTestPlugins(),
				}
			},
			wantRecord: func(tree *rackTree, placed map[string]string) string {
				return tree.rackOfNode[placed[searchTestJob+"-task-0"]]
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := tt.build()

			ssn := fixture.execute(t, &searchCallbacks{})

			job := ssn.Jobs[searchTestJobID()]
			placed := placedNodes(job)
			require.Len(t, placed, len(job.Tasks), describeSearchResult(ssn))
			assert.Equal(t, tt.wantRecord(fixture.tree, placed), job.AllocatedHyperNode)
			// The job has no SubGroups: its only SubJob holds the same tasks.
			assert.Equal(t, tt.wantRecord(fixture.tree, placed), job.SubJobs[job.DefaultSubJobID()].AllocatedHyperNode)
		})
	}
}

// Nodes that preemption nominated for the tasks of a job are used only when
// the job can use them. The job has four tasks and no SubGroups, and is placed
// in the region, of which it uses the zones B and C.
func TestAllocateUsableRegionNomination(t *testing.T) {
	freeNodeInOccupiedZone := rackTreeNode(antiAffinityOccupiedZone, 1, 0)
	usableNodes := []string{rackTreeNode(1, 0, 0), rackTreeNode(1, 1, 0), rackTreeNode(2, 0, 0), rackTreeNode(2, 1, 0)}
	tests := []struct {
		name string
		// nominated returns the node the task with the index is nominated to.
		nominated func(task int) string
		// nominatedHyperNode is the HyperNode nominated for the job, if any.
		nominatedHyperNode string
	}{
		{
			name:      "tasks nominated to a free node of the occupied zone are placed elsewhere",
			nominated: func(int) string { return freeNodeInOccupiedZone },
		},
		{
			// The check of a nominated HyperNode goes by the names of the
			// HyperNodes, so the region, which holds the occupied zone, is not
			// accepted, although the nominated nodes are nodes the job can use.
			name:               "a nominated region of which the job can use a part is searched as without the nomination",
			nominated:          func(task int) string { return usableNodes[task] },
			nominatedHyperNode: searchTestRegion,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := antiAffinityScenario{tasks: 4}.fixture(true)
			task := 0
			for _, pod := range fixture.pods {
				if pod.Status.Phase == v1.PodPending {
					pod.Status.NominatedNodeName = tt.nominated(task)
					task++
				}
			}
			if tt.nominatedHyperNode != "" {
				fixture.prepare = func(ssn *framework.Session) {
					job := ssn.Jobs[searchTestJobID()]
					job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode = tt.nominatedHyperNode
				}
			}

			ssn := fixture.execute(t, &searchCallbacks{})

			job := ssn.Jobs[searchTestJobID()]
			placed := placedNodes(job)
			require.Len(t, placed, 4, describeSearchResult(ssn))
			for task, node := range placed {
				assert.Contains(t, usableNodes, node, "node of %s", task)
			}
			if tt.nominatedHyperNode != "" {
				// A nomination that is not accepted is dropped with the nodes
				// nominated for the tasks.
				for _, task := range job.Tasks {
					assert.Empty(t, task.Pod.Status.NominatedNodeName, "nominated node of %s", task.Name)
				}
			}
		})
	}
}
