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
	"math"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/gang"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	searchTestNamespace = "ns"
	searchTestQueue     = "q"
	searchTestJob       = "job"
	searchTestRackTier  = 1
	searchTestZoneTier  = 2
	// The role label doubles as the SubGroup key.
	searchTestRoleLabel     = "volcano.sh/task-spec"
	searchTestCounterPlugin = "search-callback-counter"
	// Pods that occupy nodes before the search belong to this running PodGroup.
	searchTestOccupantJob = "occupant"
)

// rackTree is a HyperNode tree of zones (tier 2) holding racks (tier 1) holding nodes.
type rackTree struct {
	nodes      []*v1.Node
	hyperNodes map[string]*api.HyperNodeInfo
	byTier     map[int]sets.Set[string]
	realNodes  map[string]sets.Set[string]
	rackOfNode map[string]string
}

func rackTreeZone(zone int) string { return fmt.Sprintf("zone-%d", zone) }

func rackTreeRack(zone, rack int) string { return fmt.Sprintf("%s-rack-%d", rackTreeZone(zone), rack) }

func rackTreeNode(zone, rack, node int) string {
	return fmt.Sprintf("%s-node-%d", rackTreeRack(zone, rack), node)
}

// newRackTree builds one zone per entry of racksInZone. Every rack has
// nodesPerRack nodes with the given allocatable resources.
func newRackTree(racksInZone []int, nodesPerRack int, allocatable v1.ResourceList) *rackTree {
	tree := &rackTree{
		hyperNodes: map[string]*api.HyperNodeInfo{},
		byTier:     map[int]sets.Set[string]{searchTestRackTier: sets.New[string](), searchTestZoneTier: sets.New[string]()},
		realNodes:  map[string]sets.Set[string]{},
		rackOfNode: map[string]string{},
	}
	member := func(name string, memberType topologyv1alpha1.MemberType) api.MemberConfig {
		return api.MemberConfig{Name: name, Type: memberType, Selector: "exact"}
	}
	for z, racks := range racksInZone {
		zone := rackTreeZone(z)
		zoneNodes := sets.New[string]()
		zoneRacks := make([]string, 0, racks)
		zoneMembers := make([]api.MemberConfig, 0, racks)
		for r := 0; r < racks; r++ {
			rack := rackTreeRack(z, r)
			rackNodes := sets.New[string]()
			rackMembers := make([]api.MemberConfig, 0, nodesPerRack)
			for n := 0; n < nodesPerRack; n++ {
				node := rackTreeNode(z, r, n)
				tree.nodes = append(tree.nodes, util.BuildNode(node, allocatable, nil))
				tree.rackOfNode[node] = rack
				rackNodes.Insert(node)
				rackMembers = append(rackMembers, member(node, topologyv1alpha1.MemberTypeNode))
			}
			tree.hyperNodes[rack] = api.NewHyperNodeInfo(api.BuildHyperNode(rack, searchTestRackTier, rackMembers), api.ParentOpt(zone))
			tree.byTier[searchTestRackTier].Insert(rack)
			tree.realNodes[rack] = rackNodes
			zoneRacks = append(zoneRacks, rack)
			zoneMembers = append(zoneMembers, member(rack, topologyv1alpha1.MemberTypeHyperNode))
			zoneNodes = zoneNodes.Union(rackNodes)
		}
		zoneInfo := api.NewHyperNodeInfo(api.BuildHyperNode(zone, searchTestZoneTier, zoneMembers))
		zoneInfo.Children.Insert(zoneRacks...)
		tree.hyperNodes[zone] = zoneInfo
		tree.byTier[searchTestZoneTier].Insert(zone)
		tree.realNodes[zone] = zoneNodes
	}
	return tree
}

func (tree *rackTree) applyTo(test *uthelper.TestCommonStruct) {
	test.Nodes = tree.nodes
	test.HyperNodesMap = tree.hyperNodes
	test.HyperNodesSetByTier = tree.byTier
	test.HyperNodes = tree.realNodes
}

// labelRack adds the labels to the nodes of a rack.
func (tree *rackTree) labelRack(zone, rack int, labels map[string]string) {
	name := rackTreeRack(zone, rack)
	for _, node := range tree.nodes {
		if tree.rackOfNode[node.Name] != name {
			continue
		}
		if node.Labels == nil {
			node.Labels = map[string]string{}
		}
		for key, value := range labels {
			node.Labels[key] = value
		}
	}
}

// taintNodes makes every node repel pods without a matching toleration.
func (tree *rackTree) taintNodes() {
	for _, node := range tree.nodes {
		node.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
	}
}

// zoneOfNode returns the zone of a node built by newRackTree.
func (tree *rackTree) zoneOfNode(node string) string {
	rack := tree.rackOfNode[node]
	return rack[:strings.Index(rack, "-rack-")]
}

// searchCallbacks counts framework callbacks of one allocate execution.
type searchCallbacks struct {
	// taskAttempts counts PrePredicate calls: one per task per tried HyperNode.
	taskAttempts atomic.Int64
	predicates   atomic.Int64
	allocates    atomic.Int64
	deallocates  atomic.Int64
	// hyperNodeOrders counts calls that score a group of HyperNodes.
	hyperNodeOrders atomic.Int64
	// unscorable lists HyperNodes that cannot be scored: scoring a group that
	// holds one of them fails.
	unscorable sets.Set[string]
	// scores are the scores the counting plugin gives HyperNodes, and
	// scoresAlone those it gives a HyperNode it is asked about on its own.
	scores      map[string]float64
	scoresAlone map[string]float64
	// labelsRead and annotationsRead are the keys of a pod the counting
	// plugin declares to read. With undeclared it declares nothing, like a
	// plugin that does not know of the declaration.
	labelsRead      []string
	annotationsRead []string
	undeclared      bool
}

type searchCallbackCounts struct {
	taskAttempts    int64
	predicates      int64
	allocates       int64
	deallocates     int64
	hyperNodeOrders int64
}

func (c *searchCallbacks) counts() searchCallbackCounts {
	return searchCallbackCounts{
		taskAttempts:    c.taskAttempts.Load(),
		predicates:      c.predicates.Load(),
		allocates:       c.allocates.Load(),
		deallocates:     c.deallocates.Load(),
		hyperNodeOrders: c.hyperNodeOrders.Load(),
	}
}

type searchCallbackCounter struct {
	callbacks *searchCallbacks
}

func (p *searchCallbackCounter) Name() string { return searchTestCounterPlugin }

func (p *searchCallbackCounter) OnSessionOpen(ssn *framework.Session) {
	if !p.callbacks.undeclared {
		ssn.AddPodMetadataKeysFn(p.Name(), func() ([]string, []string) {
			return p.callbacks.labelsRead, p.callbacks.annotationsRead
		})
	}
	ssn.AddPrePredicateFn(p.Name(), func(*api.TaskInfo) error {
		p.callbacks.taskAttempts.Add(1)
		return nil
	})
	ssn.AddPredicateFn(p.Name(), func(*api.TaskInfo, *api.NodeInfo) error {
		p.callbacks.predicates.Add(1)
		return nil
	})
	ssn.AddHyperNodeOrderFn(p.Name(), func(_ *api.SubJobInfo, hyperNodes map[string][]*api.NodeInfo) (map[string]float64, error) {
		p.callbacks.hyperNodeOrders.Add(1)
		scores := map[string]float64{}
		for name := range hyperNodes {
			if p.callbacks.unscorable.Has(name) {
				return nil, fmt.Errorf("cannot score %s", name)
			}
			if score, found := p.callbacks.scores[name]; found {
				scores[name] = score
			}
			if score, found := p.callbacks.scoresAlone[name]; found && len(hyperNodes) == 1 {
				scores[name] = score
			}
		}
		return scores, nil
	})
	ssn.AddEventHandler(&framework.EventHandler{
		AllocateFunc:   func(*framework.Event) { p.callbacks.allocates.Add(1) },
		DeallocateFunc: func(*framework.Event) { p.callbacks.deallocates.Add(1) },
	})
}

func (p *searchCallbackCounter) OnSessionClose(*framework.Session) {}

func (c *searchCallbacks) pluginBuilder() framework.PluginBuilder {
	return func(framework.Arguments) framework.Plugin { return &searchCallbackCounter{callbacks: c} }
}

// The counter comes first, so that it also sees the calls a later plugin rejects.
func searchCounterOption() conf.PluginOption {
	return conf.PluginOption{Name: searchTestCounterPlugin, EnabledPredicate: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true)}
}

func searchGangOption() conf.PluginOption {
	return conf.PluginOption{
		Name:            gang.PluginName,
		EnabledJobOrder: ptr.To(true), EnabledJobReady: ptr.To(true), EnabledJobPipelined: ptr.To(true), EnabledJobStarving: ptr.To(true),
		EnabledSubJobOrder: ptr.To(true), EnabledSubJobReady: ptr.To(true), EnabledSubJobPipelined: ptr.To(true),
	}
}

func searchTopologyOptions() []conf.PluginOption {
	return []conf.PluginOption{
		{Name: predicates.PluginName, EnabledPredicate: ptr.To(true)},
		{
			Name:             networktopologyaware.PluginName,
			EnabledNodeOrder: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true), EnabledHyperNodeGradient: ptr.To(true),
		},
	}
}

func searchPluginBuilders(callbacks *searchCallbacks) map[string]framework.PluginBuilder {
	return map[string]framework.PluginBuilder{
		gang.PluginName:                 gang.New,
		predicates.PluginName:           predicates.New,
		networktopologyaware.PluginName: networktopologyaware.New,
		searchTestCounterPlugin:         callbacks.pluginBuilder(),
	}
}

// searchTestTiers enables gang, predicates and network-topology-aware.
func searchTestTiers() []conf.Tier {
	return []conf.Tier{
		{Plugins: []conf.PluginOption{searchGangOption()}},
		{Plugins: append([]conf.PluginOption{searchCounterOption()}, searchTopologyOptions()...)},
	}
}

// searchTestRackJob builds a PodGroup whose tasks must share one rack.
func searchTestRackJob(tasks int, request v1.ResourceList) (*schedulingv1beta1.PodGroup, []*v1.Pod) {
	podGroup := util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, int32(tasks), nil,
		schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier)
	pods := make([]*v1.Pod, 0, tasks)
	for i := 0; i < tasks; i++ {
		pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-task-%d", searchTestJob, i), "", v1.PodPending, request, searchTestJob,
			map[string]string{searchTestRoleLabel: "worker"}, nil))
	}
	return podGroup, pods
}

// searchTestSubGroupJob builds a PodGroup that must fit into one zone and
// whose SubGroups must fit into one rack each, with the pending pods of the
// SubGroups. The pods are named <job>-group-<g>-task-<i>.
func searchTestSubGroupJob(subGroups, tasksPerSubGroup int, request v1.ResourceList) (*schedulingv1beta1.PodGroup, []*v1.Pod) {
	policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, int32(tasksPerSubGroup))
	podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, int32(subGroups*tasksPerSubGroup), nil,
		schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
	pods := make([]*v1.Pod, 0, subGroups*tasksPerSubGroup)
	for g := 0; g < subGroups; g++ {
		for i := 0; i < tasksPerSubGroup; i++ {
			pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d-task-%d", searchTestJob, g, i), "", v1.PodPending,
				request, searchTestJob, map[string]string{searchTestRoleLabel: fmt.Sprintf("worker-%d", g)}, nil))
		}
	}
	return podGroup, pods
}

// searchTestOccupant returns a running pod that uses resources of a node.
func searchTestOccupant(node string, used v1.ResourceList) *v1.Pod {
	return util.BuildPod(searchTestNamespace, "occupant-"+node, node, v1.PodRunning, used, searchTestOccupantJob, nil, nil)
}

// searchTestOccupants returns running pods that use the given CPUs on the
// nodes of one rack, one entry per node, and as many Gi of memory as CPUs.
func searchTestOccupants(zone, rack int, usedCPU []int) []*v1.Pod {
	var pods []*v1.Pod
	for node, cpu := range usedCPU {
		if cpu == 0 {
			continue
		}
		pods = append(pods, searchTestOccupant(rackTreeNode(zone, rack, node), api.BuildResourceList(fmt.Sprintf("%d", cpu), fmt.Sprintf("%dGi", cpu))))
	}
	return pods
}

func searchTestOccupantGroup() *schedulingv1beta1.PodGroup {
	return util.BuildPodGroup(searchTestOccupantJob, searchTestNamespace, searchTestQueue, 0, nil, schedulingv1beta1.PodGroupRunning)
}

func searchTestJobID() api.JobID {
	return api.JobID(searchTestNamespace + "/" + searchTestJob)
}

// searchFixture is the input of one session of the search tests.
type searchFixture struct {
	tree *rackTree
	// podGroups are the PodGroups under test; the one of the occupants is added.
	podGroups []*schedulingv1beta1.PodGroup
	pods      []*v1.Pod
	// prepare, when set, changes the session before the action runs.
	prepare func(ssn *framework.Session)
	// tiers, when set, replace the tiers of searchTestTiers, and plugins are
	// available to them besides the plugins of searchPluginBuilders.
	tiers   []conf.Tier
	plugins map[string]framework.PluginBuilder
	// sessionOptions are passed when the session is opened.
	sessionOptions []framework.SessionOption
	// queue, when set, is the queue of the jobs instead of a plain one.
	queue *schedulingv1beta1.Queue
}

// execute runs the allocate action once, with the given arguments of the
// action switched on, and returns the session. The session is closed when the
// test ends.
func (f searchFixture) execute(t *testing.T, callbacks *searchCallbacks, keys ...string) *framework.Session {
	t.Helper()
	ssn, closeSession := f.run(callbacks, keys...)
	t.Cleanup(closeSession)
	return ssn
}

// run runs the allocate action once, like execute, and returns the session
// with the function that closes it.
func (f searchFixture) run(callbacks *searchCallbacks, keys ...string) (*framework.Session, func()) {
	ssn, test := f.open(callbacks, keys...)
	test.Run([]framework.Action{New()})
	return ssn, test.Close
}

// open opens the session the action runs in, without running it, and returns
// it with the test that holds it.
func (f searchFixture) open(callbacks *searchCallbacks, keys ...string) (*framework.Session, *uthelper.TestCommonStruct) {
	plugins := searchPluginBuilders(callbacks)
	for name, builder := range f.plugins {
		plugins[name] = builder
	}
	tiers := f.tiers
	if tiers == nil {
		tiers = searchTestTiers()
	}
	queue := f.queue
	if queue == nil {
		queue = util.BuildQueue(searchTestQueue, 1, nil)
	}
	test := uthelper.TestCommonStruct{
		Plugins:   plugins,
		PodGroups: append(f.podGroups, searchTestOccupantGroup()),
		Pods:      f.pods,
		Queues:    []*schedulingv1beta1.Queue{queue},
	}
	f.tree.applyTo(&test)
	ssn := test.RegisterSession(tiers, searchConfiguration(keys...), f.sessionOptions...)
	if f.prepare != nil {
		f.prepare(ssn)
	}
	return ssn, &test
}

// placedNodes returns the nodes of the tasks the action placed, by task name.
func placedNodes(job *api.JobInfo) map[string]string {
	placed := map[string]string{}
	for _, status := range []api.TaskStatus{api.Allocated, api.Binding} {
		for _, task := range job.TaskStatusIndex[status] {
			placed[task.Name] = task.NodeName
		}
	}
	return placed
}

// A job that must fit into one rack is tried in every rack before the best one
// is committed. Plugins observe the trials through predicates and through
// allocate and deallocate events.
func TestAllocateForJobCallbacks(t *testing.T) {
	const (
		tasks        = 4
		nodesPerRack = 4
		taskCPU      = "4"
	)
	// A node hosting one task rejects the next one before any plugin predicate
	// runs, so the tasks of one trial call the plugins on 4, 3, 2 and 1 nodes.
	const predicatesPerTrial = 4 + 3 + 2 + 1

	tests := []struct {
		name  string
		racks int
		// tainted makes every node reject the tasks in the predicates.
		tainted bool
		// fragmented gives every node 6 CPUs, of which 3 are in use on two
		// nodes of every rack: a rack keeps 18 CPUs, more than the 16 the job
		// requests, and has room for two of the four tasks.
		fragmented bool
		// rankVerify ranks the racks and keeps the first trial that works.
		rankVerify bool
		// fitBound leaves out the racks whose resources cannot hold the job.
		fitBound bool
		want     searchCallbackCounts
		placed   int
	}{
		{
			name:  "the only rack is tried once",
			racks: 1,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerTrial,
				// The trial is discarded and replayed at the SubJob level and
				// again at the Job level.
				allocates: 2*tasks + tasks, deallocates: 2 * tasks, hyperNodeOrders: 1,
			},
			placed: tasks,
		},
		{
			name:  "every rack that fits is tried",
			racks: 4,
			want: searchCallbackCounts{
				taskAttempts: 4 * tasks, predicates: 4 * predicatesPerTrial,
				allocates: 4*2*tasks + tasks, deallocates: 4 * 2 * tasks, hyperNodeOrders: 4,
			},
			placed: tasks,
		},
		{
			name:  "the trials grow with the number of racks",
			racks: 16,
			want: searchCallbackCounts{
				taskAttempts: 16 * tasks, predicates: 16 * predicatesPerTrial,
				allocates: 16*2*tasks + tasks, deallocates: 16 * 2 * tasks, hyperNodeOrders: 16,
			},
			placed: tasks,
		},
		{
			name:    "racks that fit no task are not scored",
			racks:   4,
			tainted: true,
			// The first task fails on the four nodes of every rack and ends the trial.
			want: searchCallbackCounts{taskAttempts: 4, predicates: 4 * nodesPerRack},
		},
		{
			name:       "rank and verify: the trial in the only rack is kept",
			racks:      1,
			rankVerify: true,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerTrial,
				// Nothing is discarded or replayed. The rack is scored once,
				// for the job: its only SubJob has no other rack to choose from.
				allocates: tasks, hyperNodeOrders: 1,
			},
			placed: tasks,
		},
		{
			name:       "rank and verify: the first rack that fits is the only one tried",
			racks:      4,
			rankVerify: true,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerTrial,
				// Every rack is scored once.
				allocates: tasks, hyperNodeOrders: 4,
			},
			placed: tasks,
		},
		{
			name:       "rank and verify: the trials do not grow with the number of racks",
			racks:      16,
			rankVerify: true,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerTrial,
				allocates: tasks, hyperNodeOrders: 16,
			},
			placed: tasks,
		},
		{
			name:       "rank and verify: racks that fit no task are scored and tried",
			racks:      4,
			tainted:    true,
			rankVerify: true,
			// As without rank and verify, but every rack is scored before it is tried.
			want: searchCallbackCounts{taskAttempts: 4, predicates: 4 * nodesPerRack, hyperNodeOrders: 4},
		},
		{
			name:       "racks with room for two of the four tasks are tried in vain",
			racks:      4,
			fragmented: true,
			// Two tasks are placed, on the 2 and 1 nodes with room for them,
			// and discarded when the third one finds no node with room.
			want: searchCallbackCounts{taskAttempts: 4 * 3, predicates: 4 * (2 + 1), allocates: 4 * 2, deallocates: 4 * 2},
		},
		{
			name:       "fit bound: racks with room for two of the four tasks are not tried",
			racks:      4,
			fragmented: true,
			fitBound:   true,
		},
		{
			name:       "fit bound, rank and verify: such racks are scored and not tried",
			racks:      4,
			fragmented: true,
			rankVerify: true,
			fitBound:   true,
			want:       searchCallbackCounts{hyperNodeOrders: 4},
		},
		{
			name:     "fit bound: racks that fit are tried as without it",
			racks:    4,
			fitBound: true,
			want: searchCallbackCounts{
				taskAttempts: 4 * tasks, predicates: 4 * predicatesPerTrial,
				allocates: 4*2*tasks + tasks, deallocates: 4 * 2 * tasks, hyperNodeOrders: 4,
			},
			placed: tasks,
		},
		{
			// The fit bound does not see taints.
			name:     "fit bound: racks whose nodes reject the tasks are tried",
			racks:    4,
			tainted:  true,
			fitBound: true,
			want:     searchCallbackCounts{taskAttempts: 4, predicates: 4 * nodesPerRack},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A node has room for exactly one task.
			nodeCPU := taskCPU
			if tt.fragmented {
				nodeCPU = "6"
			}
			tree := newRackTree([]int{tt.racks}, nodesPerRack, api.BuildResourceList(nodeCPU, "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			if tt.tainted {
				tree.taintNodes()
			}
			podGroup, pods := searchTestRackJob(tasks, api.BuildResourceList(taskCPU, "1Gi"))
			for rack := 0; tt.fragmented && rack < tt.racks; rack++ {
				pods = append(pods, searchTestOccupants(0, rack, []int{3, 3})...)
			}
			callbacks := &searchCallbacks{}
			test := uthelper.TestCommonStruct{
				Name:      tt.name,
				Plugins:   searchPluginBuilders(callbacks),
				PodGroups: []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()},
				Pods:      pods,
				Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
			}
			tree.applyTo(&test)
			var keys []string
			if tt.rankVerify {
				keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
			}
			if tt.fitBound {
				keys = append(keys, conf.EnableHyperNodeFitBoundKey)
			}
			ssn := test.RegisterSession(searchTestTiers(), searchConfiguration(keys...))
			defer test.Close()

			test.Run([]framework.Action{New()})

			assert.Equal(t, tt.want, callbacks.counts())
			placed := placedNodes(ssn.Jobs[searchTestJobID()])
			require.Len(t, placed, tt.placed)
			racks := sets.New[string]()
			for _, node := range placed {
				racks.Insert(tree.rackOfNode[node])
			}
			assert.LessOrEqual(t, racks.Len(), 1, "the tasks must share one rack")
		})
	}
}

// searchTestReport is what is reported for a job that was not placed.
type searchTestReport struct {
	fitError string
	// reasons and messages are those of the tasks, by task name.
	reasons  map[string]string
	messages map[string]string
}

// The node-level reasons reported for a job that fits no rack are those of the
// last rack by name. A task that was placed in the trial of an earlier rack
// keeps the Schedulable reason and the node of that trial. The search that
// tries every rack tries the last rack by name last; the search that ranks the
// racks restores what that order leaves, whatever order it tried them in.
//
// With the fit bound, a rack whose resources cannot hold both tasks is not
// tried. It reports how many tasks its resources hold and which resources are
// short, with the first task, and no task is placed in it, so no task is
// Schedulable on its account.
//
// With the decision record, the job reports the summary of its search as
// well, between what it reports of the HyperNodes and of the nodes: how many
// racks failed verification and how many were skipped by resources. It says
// that no placement exists only when no rack was tried. The tasks report what
// they report without the record, and so does the job when the racks are not
// ranked: the record is then off.
func TestAllocateForJobFitErrors(t *testing.T) {
	const (
		racks        = 4
		nodesPerRack = 4
		lastRack     = racks - 1
		taskA        = searchTestJob + "-task-0"
		taskB        = searchTestJob + "-task-1"
		// selectedLabel is on the nodes of the racks a task can select.
		selectedLabel = "selected"
	)
	// The job and its SubJob are limited to tier 1, so the zone and the
	// cluster are excluded by the network topology and the four racks remain.
	const hyperNodeSummary = "HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4"
	lastRackName := rackTreeRack(0, lastRack)
	schedulable := func(task string, rack int) string {
		return "Pod " + searchTestNamespace + "/" + task + " can possibly be assigned to " + rackTreeNode(0, rack, 0) +
			", once minAvailable is satisfied; " + hyperNodeSummary
	}
	const (
		oneSchedulable = "pod group is not ready, 2 Pending, 2 minAvailable; Pending: 1 Schedulable, 1 Unschedulable. " + hyperNodeSummary
		noSchedulable  = "pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. " + hyperNodeSummary
	)
	inLastRack := "In hyperNode " + lastRackName + ": "
	bothUnschedulable := map[string]string{taskA: api.PodReasonUnschedulable, taskB: api.PodReasonUnschedulable}
	firstSchedulable := map[string]string{taskA: api.PodReasonSchedulable, taskB: api.PodReasonUnschedulable}
	// leftOut is what a job reports when the fit bound leaves the last rack
	// out for the reason.
	leftOut := func(reason string) searchTestReport {
		return searchTestReport{
			fitError: noSchedulable + "; Node: " + taskA + ": " + inLastRack + reason,
			reasons:  bothUnschedulable,
			messages: map[string]string{taskA: hyperNodeSummary + "; Node: " + inLastRack + reason, taskB: hyperNodeSummary},
		}
	}

	tests := []struct {
		name string
		// usedCPU lists the CPUs in use on the four 8-CPU nodes of every rack.
		// A node has as many Gi of memory in use as CPUs.
		usedCPU [racks][nodesPerRack]int
		// nodesWithoutMemory is, per rack, the number of nodes that are left
		// with less memory than a task requests. They are the last nodes of
		// the rack.
		nodesWithoutMemory [racks]int
		// withoutMinResources leaves minResources out of the PodGroup, so that
		// a rack is tried for the job whatever it has left.
		withoutMinResources bool
		// selecting lists the tasks that select the nodes of selectedRacks.
		selecting     []string
		selectedRacks []int
		want          searchTestReport
		// wantWithFitBound is what the job reports with the fit bound.
		wantWithFitBound searchTestReport
		// wantSearch is the summary of the search that the job reports with
		// the decision record, and wantSearchWithFitBound the one it reports
		// with the fit bound as well.
		wantSearch             string
		wantSearchWithFitBound string
	}{
		{
			name:    "no node of any rack has room for a task",
			usedCPU: [racks][nodesPerRack]int{{6, 6, 6, 6}, {6, 6, 6, 6}, {6, 6, 6, 6}, {6, 6, 6, 6}},
			want: searchTestReport{
				fitError: noSchedulable + "; Node: " + taskA + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				reasons:  bothUnschedulable,
				messages: map[string]string{
					taskA: hyperNodeSummary + "; Node: " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
					taskB: hyperNodeSummary,
				},
			},
			wantWithFitBound:       leftOut("resources fit at most 0 of 2 required pods: Insufficient cpu."),
			wantSearch:             "no placement found, tier-1: 4 failed verification",
			wantSearchWithFitBound: "no placement exists, tier-1: 4 skipped by resources",
		},
		{
			name:    "every rack has room for one of the two tasks",
			usedCPU: [racks][nodesPerRack]int{{4, 6, 6, 8}, {4, 6, 6, 8}, {4, 6, 6, 8}, {4, 6, 6, 8}},
			want: searchTestReport{
				fitError: oneSchedulable + "; Node: " + taskB + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				reasons:  firstSchedulable,
				messages: map[string]string{
					taskA: schedulable(taskA, lastRack),
					taskB: hyperNodeSummary + "; Node: " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				},
			},
			wantWithFitBound:       leftOut("resources fit at most 1 of 2 required pods: Insufficient cpu."),
			wantSearch:             "no placement found, tier-1: 4 failed verification",
			wantSearchWithFitBound: "no placement exists, tier-1: 4 skipped by resources",
		},
		{
			// The first task is placed in every rack but the last one, where it
			// is the task that fails.
			name:               "the last rack fails for another reason than the racks before it",
			usedCPU:            [racks][nodesPerRack]int{{4, 6, 6, 8}, {4, 6, 6, 8}, {4, 6, 6, 8}, {0, 0, 0, 0}},
			nodesWithoutMemory: [racks]int{0, 0, 0, nodesPerRack},
			want: searchTestReport{
				fitError: oneSchedulable + "; Node: " + taskA + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient memory.",
				reasons:  firstSchedulable,
				messages: map[string]string{
					taskA: schedulable(taskA, lastRack-1),
					taskB: hyperNodeSummary,
				},
			},
			wantWithFitBound:       leftOut("resources fit at most 0 of 2 required pods: Insufficient memory."),
			wantSearch:             "no placement found, tier-1: 4 failed verification",
			wantSearchWithFitBound: "no placement exists, tier-1: 4 skipped by resources",
		},
		{
			// Every rack has room for the first task on its first node. The
			// racks are the fuller the later their name, so ranking them tries
			// them in the reverse order of their names, and the reasons differ
			// from rack to rack: the first rack lacks memory on three nodes.
			name:               "the racks score in the reverse order of their names",
			usedCPU:            [racks][nodesPerRack]int{{4, 0, 0, 0}, {4, 6, 0, 0}, {4, 6, 6, 0}, {4, 6, 6, 6}},
			nodesWithoutMemory: [racks]int{3, 2, 1, 0},
			want: searchTestReport{
				fitError: oneSchedulable + "; Node: " + taskB + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				reasons:  firstSchedulable,
				messages: map[string]string{
					taskA: schedulable(taskA, lastRack),
					taskB: hyperNodeSummary + "; Node: " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				},
			},
			wantWithFitBound:       leftOut("resources fit at most 1 of 2 required pods: Insufficient cpu."),
			wantSearch:             "no placement found, tier-1: 4 failed verification",
			wantSearchWithFitBound: "no placement exists, tier-1: 4 skipped by resources",
		},
		{
			// The first two racks place the first task; the first one is
			// fuller. The last two racks lack the memory for it and score
			// between the two, so ranking tries a rack that leaves the task
			// alone between two racks that place it. The task reports the node
			// of the second rack, the last one by name that placed it.
			name:               "racks that fail the first task score between racks that place it",
			usedCPU:            [racks][nodesPerRack]int{{4, 6, 6, 8}, {4, 5, 5, 5}, {0, 0, 0, 0}, {0, 0, 0, 0}},
			nodesWithoutMemory: [racks]int{0, 0, nodesPerRack, nodesPerRack},
			want: searchTestReport{
				fitError: oneSchedulable + "; Node: " + taskA + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient memory.",
				reasons:  firstSchedulable,
				messages: map[string]string{
					taskA: schedulable(taskA, 1),
					taskB: hyperNodeSummary,
				},
			},
			wantWithFitBound:       leftOut("resources fit at most 0 of 2 required pods: Insufficient memory."),
			wantSearch:             "no placement found, tier-1: 4 failed verification",
			wantSearchWithFitBound: "no placement exists, tier-1: 4 skipped by resources",
		},
		{
			// The first rack has 4 CPUs left in total, fewer than the tasks
			// ask for, so in it the SubJob has no HyperNode to be tried in,
			// which adds to the HyperNode summary of the job. Adding the tasks
			// to what it uses exceeds what it has, so it scores lowest and is
			// ranked last; the summary reported is that of the last rack by
			// name. The first rack counts as skipped by resources without the
			// fit bound as well: no HyperNode in it was tried for the SubJob,
			// which the check of the total resources left none.
			name:                "the first rack is left out for the SubJob",
			usedCPU:             [racks][nodesPerRack]int{{7, 7, 7, 7}, {6, 6, 6, 6}, {6, 6, 6, 6}, {6, 6, 6, 6}},
			withoutMinResources: true,
			want: searchTestReport{
				fitError: noSchedulable + "; Node: " + taskA + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				reasons:  bothUnschedulable,
				messages: map[string]string{
					taskA: hyperNodeSummary + "; Node: " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
					taskB: hyperNodeSummary,
				},
			},
			wantWithFitBound:       leftOut("resources fit at most 0 of 2 required pods: Insufficient cpu."),
			wantSearch:             "no placement found, tier-1: 3 failed verification, 1 skipped by resources",
			wantSearchWithFitBound: "no placement exists, tier-1: 4 skipped by resources",
		},
		{
			// The first three racks have room for one task. The last rack has
			// room for both, but its nodes are not those the tasks select: it
			// is tried, and the reason is that of its trial. Without the fit
			// bound the first task was placed in the racks before it.
			name:          "the last rack is tried after racks whose resources are short",
			usedCPU:       [racks][nodesPerRack]int{{4, 6, 6, 8}, {4, 6, 6, 8}, {4, 6, 6, 8}, {0, 0, 0, 0}},
			selecting:     []string{taskA, taskB},
			selectedRacks: []int{0, 1, 2},
			want: searchTestReport{
				fitError: oneSchedulable + "; Node: " + taskA + ": " + inLastRack +
					"0/4 nodes are unavailable: 4 node(s) didn't match Pod's node affinity/selector.",
				reasons: firstSchedulable,
				messages: map[string]string{
					taskA: schedulable(taskA, lastRack-1),
					taskB: hyperNodeSummary,
				},
			},
			wantWithFitBound:       leftOut("0/4 nodes are unavailable: 4 node(s) didn't match Pod's node affinity/selector."),
			wantSearch:             "no placement found, tier-1: 4 failed verification",
			wantSearchWithFitBound: "no placement found, tier-1: 1 failed verification, 3 skipped by resources",
		},
		{
			// The first three racks have room for both tasks on their first
			// node, but the second task selects the nodes of the last rack:
			// they are tried and place the first task. The last rack has room
			// for one task and is left out, so the first task keeps the node
			// of the rack before it.
			name:          "a rack whose resources are short comes after racks that are tried",
			usedCPU:       [racks][nodesPerRack]int{{0, 8, 8, 8}, {0, 8, 8, 8}, {0, 8, 8, 8}, {4, 6, 6, 8}},
			selecting:     []string{taskB},
			selectedRacks: []int{lastRack},
			want: searchTestReport{
				fitError: oneSchedulable + "; Node: " + taskB + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				reasons:  firstSchedulable,
				messages: map[string]string{
					taskA: schedulable(taskA, lastRack),
					taskB: hyperNodeSummary + "; Node: " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				},
			},
			wantWithFitBound: searchTestReport{
				fitError: oneSchedulable + "; Node: " + taskA + ": " + inLastRack +
					"resources fit at most 1 of 2 required pods: Insufficient cpu.",
				reasons: firstSchedulable,
				messages: map[string]string{
					taskA: schedulable(taskA, lastRack-1),
					taskB: hyperNodeSummary,
				},
			},
			wantSearch:             "no placement found, tier-1: 4 failed verification",
			wantSearchWithFitBound: "no placement found, tier-1: 3 failed verification, 1 skipped by resources",
		},
	}
	for _, tt := range tests {
		for _, rankVerify := range []bool{false, true} {
			for _, fitBound := range []bool{false, true} {
				for _, decisionRecord := range []bool{false, true} {
					name := fmt.Sprintf("%s/rankVerify=%t/fitBound=%t", tt.name, rankVerify, fitBound)
					if decisionRecord {
						name += "/decisionRecord"
					}
					t.Run(name, func(t *testing.T) {
						tree := newRackTree([]int{racks}, nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
						for _, rack := range tt.selectedRacks {
							tree.labelRack(0, rack, map[string]string{selectedLabel: "true"})
						}
						podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
						for _, pod := range pods {
							if slices.Contains(tt.selecting, pod.Name) {
								pod.Spec.NodeSelector = map[string]string{selectedLabel: "true"}
							}
						}
						if !tt.withoutMinResources {
							// The Job controller sets minResources to the sum of the requests.
							minResources := api.BuildResourceList("8", "2Gi")
							podGroup.Spec.MinResources = &minResources
						}
						for rack := range tt.usedCPU {
							pods = append(pods, searchTestOccupants(0, rack, tt.usedCPU[rack][:])...)
							// Such a node keeps half a Gi, so that a rack of them still
							// has the 2Gi minResources asks for. It has no CPU in use.
							for node := nodesPerRack - tt.nodesWithoutMemory[rack]; node < nodesPerRack; node++ {
								require.Zero(t, tt.usedCPU[rack][node], "a node without memory has one occupant")
								pods = append(pods, searchTestOccupant(rackTreeNode(0, rack, node), api.BuildResourceList("0", "15872Mi")))
							}
						}
						test := uthelper.TestCommonStruct{
							Name:      tt.name,
							Plugins:   searchPluginBuilders(&searchCallbacks{}),
							PodGroups: []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()},
							Pods:      pods,
							Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
						}
						tree.applyTo(&test)
						var keys []string
						if rankVerify {
							keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
						}
						want, wantSearch := tt.want, tt.wantSearch
						if fitBound {
							keys = append(keys, conf.EnableHyperNodeFitBoundKey)
							want, wantSearch = tt.wantWithFitBound, tt.wantSearchWithFitBound
						}
						wantFitError := want.fitError
						if decisionRecord {
							keys = append(keys, conf.EnableHyperNodeDecisionRecordKey)
							if rankVerify {
								wantFitError = strings.Replace(wantFitError, hyperNodeSummary, hyperNodeSummary+"; Search: "+wantSearch, 1)
							}
						}
						ssn := test.RegisterSession(searchTestTiers(), searchConfiguration(keys...))
						defer test.Close()

						test.Run([]framework.Action{New()})

						job := ssn.Jobs[searchTestJobID()]
						require.Empty(t, placedNodes(job))
						assert.Equal(t, wantFitError, job.FitError())
						for _, task := range job.Tasks {
							reason, message, _ := job.TaskSchedulingReason(task.UID)
							assert.Equal(t, want.reasons[task.Name], reason, "reason of %s", task.Name)
							assert.Equal(t, want.messages[task.Name], message, "message of %s", task.Name)
						}
					})
				}
			}
		}
	}
}

// A job with SubGroups is placed in the zone where its SubGroups reach the
// highest scores in the racks they select, not in the zone that would be the
// fullest as a whole. When the zones are ranked for the job, it is placed in
// the zone that scores highest as a whole, which is the fullest one. Zones that
// cannot be ranked are all tried, as without the rank.
func TestAllocateForJobSubGroupScores(t *testing.T) {
	const (
		subGroups        = 2
		tasksPerSubGroup = 2
		nodesPerRack     = 2
	)
	// Racks have 16 CPUs and a SubGroup requests 4. No rack has 8 CPUs left, so
	// the job needs a zone.
	//  - The tight zone has two racks with 6 CPUs left each: a SubGroup fills a
	//    rack to 14/16 and the job fills the zone to 28/32. A SubGroup alone
	//    fills the zone to 24/32.
	//  - The loose zone has two racks with 4 CPUs left, which a SubGroup fills
	//    to 16/16, and two racks with 7 CPUs left: the job fills the zone to
	//    50/64. A SubGroup alone fills the zone to 46/64.
	tightZone := [][]int{{5, 5}, {5, 5}}
	looseZone := [][]int{{6, 6}, {6, 6}, {5, 4}, {5, 4}}

	tests := []struct {
		name  string
		zones [][][]int
		// unscorable lists zones that the plugins fail to score, and
		// scoresAlone are scores a plugin adds for a zone it is asked about
		// on its own. The racks are scored as without them.
		unscorable  []string
		scoresAlone map[string]float64
		// wantZone is the zone of the job, and wantZoneRanked its zone when
		// the zones are ranked for the job.
		wantZone       string
		wantZoneRanked string
	}{
		{
			name:           "the loose zone is listed last",
			zones:          [][][]int{tightZone, looseZone},
			wantZone:       rackTreeZone(1),
			wantZoneRanked: rackTreeZone(0),
		},
		{
			name:           "the loose zone is listed first",
			zones:          [][][]int{looseZone, tightZone},
			wantZone:       rackTreeZone(0),
			wantZoneRanked: rackTreeZone(1),
		},
		{
			name:           "the tight zone cannot be scored",
			zones:          [][][]int{tightZone, looseZone},
			unscorable:     []string{rackTreeZone(0)},
			wantZone:       rackTreeZone(1),
			wantZoneRanked: rackTreeZone(1),
		},
		{
			name:           "the tight zone scores negative infinity",
			zones:          [][][]int{tightZone, looseZone},
			scoresAlone:    map[string]float64{rackTreeZone(0): math.Inf(-1)},
			wantZone:       rackTreeZone(1),
			wantZoneRanked: rackTreeZone(1),
		},
	}
	// Ranking the racks of the SubGroups alone does not change the zone.
	searches := []struct {
		name          string
		keys          []string
		jobZoneRanked bool
	}{
		{name: "trying all"},
		{name: "ranking for the SubGroups", keys: []string{conf.EnableHyperNodeRankVerifyKey}},
		{
			name:          "ranking for the job",
			keys:          []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey},
			jobZoneRanked: true,
		},
	}
	for _, tt := range tests {
		for _, search := range searches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				racksInZone := make([]int, 0, len(tt.zones))
				var occupants []*v1.Pod
				for zone, racks := range tt.zones {
					racksInZone = append(racksInZone, len(racks))
					for rack, usedCPU := range racks {
						occupants = append(occupants, searchTestOccupants(zone, rack, usedCPU)...)
					}
				}
				tree := newRackTree(racksInZone, nodesPerRack, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				podGroup, pods := searchTestSubGroupJob(subGroups, tasksPerSubGroup, api.BuildResourceList("2", "2Gi"))
				fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: append(pods, occupants...)}
				callbacks := &searchCallbacks{unscorable: sets.New(tt.unscorable...), scoresAlone: tt.scoresAlone}

				ssn := fixture.execute(t, callbacks, search.keys...)

				wantZone := tt.wantZone
				if search.jobZoneRanked {
					wantZone = tt.wantZoneRanked
				}
				placed := placedNodes(ssn.Jobs[searchTestJobID()])
				require.Len(t, placed, subGroups*tasksPerSubGroup)
				for task, node := range placed {
					assert.Equal(t, wantZone, tree.zoneOfNode(node), "zone of %s", task)
				}
			})
		}
	}
}

// Whether a partly placed job is committed is decided by the plugins that
// judge job readiness. Without such a plugin every placed task is committed.
func TestAllocateForJobWithoutJobReadyPlugin(t *testing.T) {
	const (
		tasks        = 4
		nodesPerRack = 6
	)
	// The rack has 16 CPUs left, as many as the job requests, but only two of
	// its nodes have room for a 4-CPU task.
	usedCPU := []int{0, 0, 2, 2, 2, 2}

	tests := []struct {
		name       string
		tiers      []conf.Tier
		wantPlaced int
	}{
		{
			name:       "gang commits nothing below minAvailable",
			tiers:      searchTestTiers(),
			wantPlaced: 0,
		},
		{
			name:       "the tasks that fit are committed",
			tiers:      []conf.Tier{{Plugins: append([]conf.PluginOption{searchCounterOption()}, searchTopologyOptions()...)}},
			wantPlaced: 2,
		},
	}
	for _, tt := range tests {
		// The fit bound leaves the rack out only for a job that needs more
		// tasks placed than the rack holds: all four with gang, one without.
		for _, fitBound := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fitBound=%t", tt.name, fitBound), func(t *testing.T) {
				tree := newRackTree([]int{1}, nodesPerRack, api.BuildResourceList("4", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				podGroup, pods := searchTestRackJob(tasks, api.BuildResourceList("4", "1Gi"))
				pods = append(pods, searchTestOccupants(0, 0, usedCPU)...)
				test := uthelper.TestCommonStruct{
					Name:      tt.name,
					Plugins:   searchPluginBuilders(&searchCallbacks{}),
					PodGroups: []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()},
					Pods:      pods,
					Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				}
				tree.applyTo(&test)
				var configurations []conf.Configuration
				if fitBound {
					configurations = searchConfiguration(conf.EnableHyperNodeFitBoundKey)
				}
				ssn := test.RegisterSession(tt.tiers, configurations)
				defer test.Close()

				test.Run([]framework.Action{New()})

				assert.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), tt.wantPlaced)
			})
		}
	}
}
