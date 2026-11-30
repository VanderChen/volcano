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
	"flag"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
)

const (
	searchTestRulePlugin = "search-node-rule"
	// searchTestRuleReason is the reason the rule gives for the nodes it
	// leaves out.
	searchTestRuleReason = "nodeRule"
)

// searchNodeRule is a plugin that keeps the job of the search tests off nodes.
type searchNodeRule struct {
	// name and reason are the name of the plugin and the reason it gives for
	// the nodes it leaves out. They default to searchTestRulePlugin and
	// searchTestRuleReason.
	name     string
	reason   string
	excluded sets.Set[string]
	// queueExcluded are nodes the plugin keeps the queues off.
	queueExcluded sets.Set[string]
	// asked counts how often the plugin is asked for the nodes the job can
	// use, and queueAsked how often for the nodes a queue can use, by the
	// names of the nodes it is asked about.
	asked      int
	queueAsked map[string]int
}

func (r *searchNodeRule) Name() string {
	if r.name == "" {
		return searchTestRulePlugin
	}
	return r.name
}

func (r *searchNodeRule) OnSessionOpen(ssn *framework.Session) {
	reason := r.reason
	if reason == "" {
		reason = searchTestRuleReason
	}
	without := func(nodes []*api.NodeInfo, excluded sets.Set[string]) []*api.NodeInfo {
		usable := make([]*api.NodeInfo, 0, len(nodes))
		for _, node := range nodes {
			if !excluded.Has(node.Name) {
				usable = append(usable, node)
			}
		}
		return usable
	}
	// The rule reads no label and no annotation of a pod.
	ssn.AddPodMetadataKeysFn(r.Name(), func() ([]string, []string) { return nil, nil })
	// A plugin that keeps the job off no node is no plugin that narrows the
	// nodes of jobs.
	if r.excluded.Len() > 0 {
		ssn.AddJobNodeFilterFn(r.Name(), func(job *api.JobInfo, nodes []*api.NodeInfo) ([]*api.NodeInfo, string) {
			if job.UID != searchTestJobID() {
				return nodes, ""
			}
			r.asked++
			return without(nodes, r.excluded), reason
		})
	}
	if r.queueExcluded.Len() > 0 {
		ssn.AddQueueNodeFilterFn(r.Name(), func(queue *api.QueueInfo, nodes []*api.NodeInfo) []*api.NodeInfo {
			names := make([]string, 0, len(nodes))
			for _, node := range nodes {
				names = append(names, node.Name)
			}
			slices.Sort(names)
			if r.queueAsked == nil {
				r.queueAsked = map[string]int{}
			}
			r.queueAsked[string(queue.UID)+": "+strings.Join(names, ",")]++
			return without(nodes, r.queueExcluded)
		})
	}
}

func (r *searchNodeRule) OnSessionClose(*framework.Session) {}

// withNodeRule returns the fixture with a plugin that keeps the job off the
// given nodes.
func (f searchFixture) withNodeRule(excluded ...string) searchFixture {
	return f.withNodeRules(&searchNodeRule{excluded: sets.New(excluded...)})
}

// withNodeRules returns the fixture with the plugins, which keep the job off
// nodes.
func (f searchFixture) withNodeRules(rules ...*searchNodeRule) searchFixture {
	f.tiers = searchTestTiers()
	f.plugins = map[string]framework.PluginBuilder{}
	for _, rule := range rules {
		f.tiers[1].Plugins = append(f.tiers[1].Plugins, conf.PluginOption{
			Name: rule.Name(), EnabledHyperNodeGradient: ptr.To(true), EnabledQueueNodeFilter: ptr.To(true),
		})
		f.plugins[rule.Name()] = func(framework.Arguments) framework.Plugin { return rule }
	}
	return f
}

// collectLogs keeps what is logged during the test, at the given verbosity,
// and returns it.
func collectLogs(t *testing.T, verbosity string) *collectedLogs {
	t.Helper()
	flags := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(flags)
	require.NoError(t, flags.Set("v", verbosity))
	logs := &collectedLogs{}
	klog.LogToStderr(false)
	klog.SetOutput(logs)
	t.Cleanup(func() {
		klog.LogToStderr(true)
		klog.SetOutput(nil)
		_ = flags.Set("v", "0")
	})
	return logs
}

// assertOnlyPlacedTasksAllocated checks that nothing is left of the trials that
// were given up: the plugins saw as many tasks allocated and not deallocated
// again as the job has placed, and no node holds a task of the job that is not
// placed on it.
func assertOnlyPlacedTasksAllocated(t *testing.T, ssn *framework.Session, job *api.JobInfo, counts searchCallbackCounts) {
	t.Helper()
	placed := placedNodes(job)
	assert.Equal(t, int64(len(placed)), counts.allocates-counts.deallocates, "tasks that the plugins saw allocated and not deallocated")
	for _, node := range ssn.Nodes {
		for _, task := range node.Tasks {
			if task.Job == job.UID {
				assert.Equal(t, node.Name, placed[task.Name], "%s is held by a node it is not placed on", task.Name)
			}
		}
	}
}

// rackTreeNodes returns the names of the given nodes of a rack of zone 0.
func rackTreeNodes(rack int, nodes ...int) []string {
	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, rackTreeNode(0, rack, node))
	}
	return names
}

// A plugin can keep a job off nodes. A HyperNode stays a candidate for the job
// as long as the job can use nodes of it, and every step of the search counts
// only those nodes: the check of the total resources, the fit bound, the score
// of the HyperNode and the trial.
//
// The job has two tasks of 4 CPUs that must share a rack of four 8-CPU nodes.
func TestAllocateWithJobNodeFilter(t *testing.T) {
	const (
		nodesPerRack = 4
		notPlaced    = -1
		// The job and its only SubJob are limited to tier 1.
		excludedByTopology = "tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); "
	)
	tests := []struct {
		name string
		// usedCPU lists, per rack, the CPUs in use on its nodes.
		usedCPU [][nodesPerRack]int
		// excluded lists, per rack, the nodes the job is kept off, and
		// queueExcluded the nodes its queue is kept off.
		excluded      [][]int
		queueExcluded [][]int
		fitBound      bool
		// wantRack is the rack the job is placed in with the rule, and
		// wantRackWithoutRule the rack it is placed in without it.
		wantRack            int
		wantRackWithoutRule int
		// wantTaskAttempts counts the tasks that are tried with the rule.
		wantTaskAttempts int64
		// wantSummary is what the job reports about its HyperNodes with the
		// rule, and wantFitError what it reports when it is not placed.
		wantSummary  string
		wantFitError string
	}{
		{
			// Without the rule the job is tried in both racks. The first rack
			// is the fuller one and is chosen.
			name:                "a rack of which the job can use no node is not tried",
			usedCPU:             [][nodesPerRack]int{{4, 0, 0, 0}, {0, 0, 0, 0}},
			excluded:            [][]int{{0, 1, 2, 3}},
			wantRack:            1,
			wantRackWithoutRule: 0,
			wantTaskAttempts:    2,
			wantSummary:         "1/4 hyperNodes available: " + excludedByTopology + "tier-1 1/2 (1 excluded by nodeRule)",
		},
		{
			name:                "the tasks are placed on the nodes of a rack that the job can use",
			usedCPU:             [][nodesPerRack]int{{0, 0, 0, 0}},
			excluded:            [][]int{{0, 1}},
			wantRack:            0,
			wantRackWithoutRule: 0,
			wantTaskAttempts:    2,
			wantSummary:         "1/3 hyperNodes available: " + excludedByTopology + "tier-1 1/1 (1 partly excluded by nodeRule)",
		},
		{
			// The first rack has 16 CPUs free, all of them on the nodes the job
			// is kept off. Without the rule it is the fuller rack and is chosen.
			name:                "resources on nodes the job cannot use do not count for the total of a rack",
			usedCPU:             [][nodesPerRack]int{{8, 8, 0, 0}, {0, 0, 0, 0}},
			excluded:            [][]int{{2, 3}},
			wantRack:            1,
			wantRackWithoutRule: 0,
			wantTaskAttempts:    2,
			wantSummary:         "2/4 hyperNodes available: " + excludedByTopology + "tier-1 2/2 (1 partly excluded by nodeRule)",
		},
		{
			// The nodes the job can use have 9 CPUs free, enough in total, of
			// which no node has the 4 CPUs of a task. The node the job is kept
			// off has room for both tasks.
			name:                "the fit bound counts the nodes the job can use",
			usedCPU:             [][nodesPerRack]int{{5, 5, 5, 0}},
			excluded:            [][]int{{3}},
			fitBound:            true,
			wantRack:            notPlaced,
			wantRackWithoutRule: 0,
			wantSummary:         "1/3 hyperNodes available: " + excludedByTopology + "tier-1 1/1 (1 partly excluded by nodeRule)",
			wantFitError:        "In hyperNode " + rackTreeRack(0, 0) + ": resources fit at most 0 of 2 required pods: Insufficient cpu.",
		},
		{
			// Both racks have two free nodes for the job. The first rack is the
			// fuller one as a whole, with 16 of 32 CPUs in use against 10. What
			// is in use in it is on the nodes the job is kept off: the nodes
			// the job can use are empty, which makes the second rack the
			// fuller one for the job.
			name:                "the score of a rack counts the nodes the job can use",
			usedCPU:             [][nodesPerRack]int{{0, 0, 8, 8}, {5, 5, 0, 0}},
			excluded:            [][]int{{2, 3}},
			wantRack:            1,
			wantRackWithoutRule: 0,
			wantTaskAttempts:    4,
			wantSummary:         "2/4 hyperNodes available: " + excludedByTopology + "tier-1 2/2 (1 partly excluded by nodeRule)",
		},
		{
			// The two nodes with room are one the job is kept off and one its
			// queue is kept off.
			name:                "a trial uses the nodes that neither the job nor its queue is kept off",
			usedCPU:             [][nodesPerRack]int{{0, 0, 8, 8}},
			excluded:            [][]int{{0}},
			queueExcluded:       [][]int{{1}},
			wantRack:            notPlaced,
			wantRackWithoutRule: 0,
			wantTaskAttempts:    1,
			wantSummary:         "1/3 hyperNodes available: " + excludedByTopology + "tier-1 1/1 (1 partly excluded by nodeRule)",
			wantFitError:        "In hyperNode " + rackTreeRack(0, 0) + ": 0/2 nodes are unavailable: 2 Insufficient cpu.",
		},
		{
			// As above, with room for a task on each of the other nodes.
			name:                "the tasks are placed on the nodes that the job and its queue can use",
			usedCPU:             [][nodesPerRack]int{{0, 0, 4, 4}},
			excluded:            [][]int{{0}},
			queueExcluded:       [][]int{{1}},
			wantRack:            0,
			wantRackWithoutRule: 0,
			wantTaskAttempts:    2,
			wantSummary:         "1/3 hyperNodes available: " + excludedByTopology + "tier-1 1/1 (1 partly excluded by nodeRule)",
		},
		{
			name:                "a job that is kept off every rack is tried in none",
			usedCPU:             [][nodesPerRack]int{{4, 0, 0, 0}, {0, 0, 0, 0}},
			excluded:            [][]int{{0, 1, 2, 3}, {0, 1, 2, 3}},
			wantRack:            notPlaced,
			wantRackWithoutRule: 0,
			wantSummary:         "0/4 hyperNodes available: " + excludedByTopology + "tier-1 0/2 (2 excluded by nodeRule)",
			wantFitError:        "0/4 hyperNodes available",
		},
	}
	for _, tt := range tests {
		for _, rule := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/rule=%t", tt.name, rule), func(t *testing.T) {
				tree := newRackTree([]int{len(tt.usedCPU)}, nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				for rack, usedCPU := range tt.usedCPU {
					pods = append(pods, searchTestOccupants(0, rack, usedCPU[:])...)
				}
				fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
				excluded, queueExcluded := sets.New[string](), sets.New[string]()
				nodeRule := &searchNodeRule{excluded: excluded, queueExcluded: queueExcluded}
				if rule {
					for rack, nodes := range tt.excluded {
						excluded.Insert(rackTreeNodes(rack, nodes...)...)
					}
					for rack, nodes := range tt.queueExcluded {
						queueExcluded.Insert(rackTreeNodes(rack, nodes...)...)
					}
					fixture = fixture.withNodeRules(nodeRule)
				}
				var keys []string
				if tt.fitBound {
					keys = append(keys, conf.EnableHyperNodeFitBoundKey)
				}
				callbacks := &searchCallbacks{}

				ssn := fixture.execute(t, callbacks, keys...)

				job := ssn.Jobs[searchTestJobID()]
				placed := placedNodes(job)
				wantRack := tt.wantRackWithoutRule
				if rule {
					wantRack = tt.wantRack
				}
				if wantRack == notPlaced {
					require.Empty(t, placed)
					assert.Contains(t, job.FitError(), tt.wantFitError)
				} else {
					require.Len(t, placed, 2, job.FitError())
				}
				for task, node := range placed {
					assert.Equal(t, rackTreeRack(0, wantRack), tree.rackOfNode[node], "rack of %s", task)
					assert.NotContains(t, excluded, node, "%s is on a node the job is kept off", task)
					assert.NotContains(t, queueExcluded, node, "%s is on a node the queue is kept off", task)
				}
				if rule {
					assert.Equal(t, tt.wantTaskAttempts, callbacks.counts().taskAttempts)
					assert.Equal(t, tt.wantSummary, job.JobFitErrors)
					// The plugin is asked once in the search for the job,
					// whatever the number of HyperNodes the job is tried in.
					assert.Equal(t, 1, nodeRule.asked, "times the plugin is asked for the nodes the job can use")
				}
			})
		}
	}
}

// A HyperNode of which a job can use no node is not tried for its SubGroups
// either.
//
// The job has two SubGroups that fill a rack each and must fit the zone, which
// has three racks. It is kept off the first rack. The job fits no rack, so it
// is tried in the zone, where its SubGroups choose among the racks.
func TestAllocateSubJobWithJobNodeFilter(t *testing.T) {
	tree := newRackTree([]int{3}, 2, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	podGroup, pods := searchTestSubGroupJob(2, 2, api.BuildResourceList("8", "8Gi"))
	excluded := rackTreeNodes(0, 0, 1)
	fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withNodeRule(excluded...)
	callbacks := &searchCallbacks{}

	ssn := fixture.execute(t, callbacks)

	job := ssn.Jobs[searchTestJobID()]
	placed := placedNodes(job)
	require.Len(t, placed, 4, job.FitError())
	for task, node := range placed {
		assert.NotContains(t, excluded, node, "%s is on a node the job is kept off", task)
	}
	assert.Equal(t, "3/5 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 1/1 (1 partly excluded by nodeRule); tier-1 2/3 (1 excluded by nodeRule)",
		job.JobFitErrors)
	// In each of the two other racks the job places a SubGroup and fails for
	// the first task of the other one. In the zone its SubGroups are tried in
	// those two racks only: the first in both, the second in the one that is
	// left.
	assert.Equal(t, int64(10), callbacks.counts().taskAttempts)
}

// The HyperNodes a job is kept out of are reported also when no plugin offers
// HyperNodes for the job, which is then tried in the HyperNode it is limited
// to: here the cluster as a whole, of one rack of two nodes.
func TestAllocateJobNodeFilterWithoutGradients(t *testing.T) {
	tests := []struct {
		name        string
		excluded    []int
		wantPlaced  int
		wantSummary string
	}{
		{
			name:        "the job is kept off one node",
			excluded:    []int{0},
			wantPlaced:  1,
			wantSummary: "1/3 hyperNodes available: tier-3 1/1 (1 partly excluded by nodeRule); tier-2 0/1; tier-1 0/1",
		},
		{
			name:        "the job is kept off both nodes",
			excluded:    []int{0, 1},
			wantSummary: "0/3 hyperNodes available: tier-3 0/1 (1 excluded by nodeRule); tier-2 0/1; tier-1 0/1",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{1}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestRackJob(1, api.BuildResourceList("4", "1Gi"))
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withNodeRule(rackTreeNodes(0, tt.excluded...)...)
			for i := range fixture.tiers {
				for j, plugin := range fixture.tiers[i].Plugins {
					if plugin.Name == networktopologyaware.PluginName {
						fixture.tiers[i].Plugins[j].EnabledHyperNodeGradient = ptr.To(false)
					}
				}
			}
			callbacks := &searchCallbacks{}

			ssn := fixture.execute(t, callbacks)

			job := ssn.Jobs[searchTestJobID()]
			assert.Len(t, placedNodes(job), tt.wantPlaced, job.FitError())
			assert.Equal(t, tt.wantSummary, job.JobFitErrors)
			assert.Equal(t, int64(tt.wantPlaced), callbacks.counts().taskAttempts, "a HyperNode without usable nodes is not tried")
		})
	}
}

// The HyperNodes a job is kept out of are reported with the reasons of the
// plugins that keep it off their nodes, in the same words in every session:
// the reasons of one HyperNode in their order, and the groups of a tier in
// the order of their reasons.
//
// The job must fit one of six racks of two nodes. One plugin keeps it off the
// first rack, another off the second, each off one node of the third, the
// second one off a node of the fourth and the first one off a node of the
// fifth. The order in which a session holds nodes and reasons is not fixed, so
// several sessions are run.
func TestAllocateJobNodeFilterReasons(t *testing.T) {
	const (
		otherPlugin = "search-other-rule"
		otherReason = "otherRule"
		sessions    = 10
	)
	node := func(rack, node int) string { return rackTreeNode(0, rack, node) }
	for session := 0; session < sessions; session++ {
		tree := newRackTree([]int{6}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
		podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
		fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withNodeRules(
			&searchNodeRule{excluded: sets.New(node(0, 0), node(0, 1), node(2, 0), node(4, 0))},
			&searchNodeRule{name: otherPlugin, reason: otherReason, excluded: sets.New(node(1, 0), node(1, 1), node(2, 1), node(3, 0))},
		)

		ssn := fixture.execute(t, &searchCallbacks{})

		job := ssn.Jobs[searchTestJobID()]
		require.Len(t, placedNodes(job), 2, job.FitError())
		require.Equal(t, "3/8 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); "+
			"tier-1 3/6 (1 excluded by nodeRule, 1 excluded by nodeRule and otherRule, 1 excluded by otherRule, "+
			"1 partly excluded by nodeRule, 1 partly excluded by otherRule)",
			job.JobFitErrors, "session %d", session)
	}
}

// A node that preemption nominated for a task is tried first, and the nodes
// nominated with a HyperNode place the tasks without a search, only when the
// job can use them.
//
// The job has two tasks that must share the only rack, of four nodes, and is
// kept off the last node.
func TestAllocateNominationWithJobNodeFilter(t *testing.T) {
	const (
		nodesPerRack = 4
		excludedNode = nodesPerRack - 1
		taskA        = searchTestJob + "-task-0"
		taskB        = searchTestJob + "-task-1"
	)
	tests := []struct {
		name string
		// nominated lists the nodes the tasks are nominated to, by task.
		nominated map[string]int
		// withHyperNode nominates the rack for the job as well.
		withHyperNode bool
		// usedCPU lists the CPUs in use on the nodes of the rack.
		usedCPU []int
		// queueExcluded lists nodes the queue of the job is kept off.
		queueExcluded []int
		// withoutRule leaves out the plugin that keeps the job off a node, so
		// that the job can use every node.
		withoutRule bool
		// wantUnplaced tells that the job is not placed and keeps the rack it
		// was nominated to.
		wantUnplaced bool
		// wantIgnored is the nominated node that is logged as not used, and
		// wantReason the reason that is logged with it.
		wantIgnored *int
		wantReason  string
		// wantNodes lists the nodes the tasks must be on, by task, when the
		// nomination decides them.
		wantNodes map[string]int
	}{
		{
			name:        "a nominated node the job cannot use is not tried first",
			nominated:   map[string]int{taskA: excludedNode},
			wantIgnored: ptr.To(excludedNode),
			wantReason:  searchTestRuleReason,
		},
		{
			name:          "nor is a nominated node the queue of the job cannot use",
			nominated:     map[string]int{taskA: 1},
			queueExcluded: []int{1},
			wantIgnored:   ptr.To(1),
			wantReason:    queueNodeFilterReason,
		},
		{
			name:          "nodes the job can use, nominated with their rack, place the tasks",
			nominated:     map[string]int{taskA: 2, taskB: 0},
			withHyperNode: true,
			wantNodes:     map[string]int{taskA: 2, taskB: 0},
		},
		{
			name:          "a rack nominated with a node the job cannot use is searched as without the nomination",
			nominated:     map[string]int{taskA: excludedNode, taskB: 0},
			withHyperNode: true,
			wantIgnored:   ptr.To(excludedNode),
			wantReason:    searchTestRuleReason,
		},
		{
			// Both tasks are nominated to a node that has room for one of
			// them. The nomination places that one and leaves the other, with
			// which the job would not be ready.
			name:          "a nomination that places one of the tasks is given up, and the rack is searched",
			nominated:     map[string]int{taskA: 0, taskB: 0},
			withHyperNode: true,
			usedCPU:       []int{4},
		},
		{
			// A job that can use every node is not searched for: the
			// nomination counts as redeemed with the task it placed, which
			// does not make the job ready. That is how the action behaves
			// without a plugin that narrows the nodes of jobs, and it is left
			// as it is.
			name:          "without a node the job is kept off, such a nomination is kept and the job is not placed",
			nominated:     map[string]int{taskA: 0, taskB: 0},
			withHyperNode: true,
			usedCPU:       []int{4},
			withoutRule:   true,
			wantUnplaced:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{1}, nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
			for _, pod := range pods {
				if node, found := tt.nominated[pod.Name]; found {
					pod.Status.NominatedNodeName = rackTreeNode(0, 0, node)
				}
			}
			pods = append(pods, searchTestOccupants(0, 0, tt.usedCPU)...)
			queueExcluded := sets.New(rackTreeNodes(0, tt.queueExcluded...)...)
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			if !tt.withoutRule {
				fixture = fixture.withNodeRules(&searchNodeRule{excluded: sets.New(rackTreeNode(0, 0, excludedNode)), queueExcluded: queueExcluded})
			}
			if tt.withHyperNode {
				fixture.prepare = func(ssn *framework.Session) {
					job := ssn.Jobs[searchTestJobID()]
					job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode = rackTreeRack(0, 0)
				}
			}

			logs := collectLogs(t, "3")
			callbacks := &searchCallbacks{}

			ssn := fixture.execute(t, callbacks)

			job := ssn.Jobs[searchTestJobID()]
			placed := placedNodes(job)
			assertOnlyPlacedTasksAllocated(t, ssn, job, callbacks.counts())
			if tt.wantUnplaced {
				assert.Empty(t, placed)
				assert.Equal(t, rackTreeRack(0, 0), job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode, "the nomination is kept")
				return
			}
			require.Len(t, placed, 2)
			for task, node := range placed {
				assert.NotEqual(t, rackTreeNode(0, 0, excludedNode), node, "%s is on the node the job is kept off", task)
				assert.NotContains(t, queueExcluded, node, "%s is on a node the queue is kept off", task)
			}
			for task, node := range tt.wantNodes {
				assert.Equal(t, rackTreeNode(0, 0, node), placed[task], "node of %s", task)
			}
			// A nominated node that is not used is logged with the pod and
			// with what keeps the job off it.
			var ignored []string
			for _, line := range strings.Split(logs.take(), "\n") {
				if strings.Contains(line, "Nominated node is not among the nodes the job can use") {
					ignored = append(ignored, line)
				}
			}
			if tt.wantIgnored == nil {
				assert.Empty(t, ignored)
				return
			}
			require.NotEmpty(t, ignored)
			for _, line := range ignored {
				assert.Contains(t, line, fmt.Sprintf("pod=%q", searchTestNamespace+"/"+taskA))
				assert.Contains(t, line, fmt.Sprintf("node=%q", rackTreeNode(0, 0, *tt.wantIgnored)))
				assert.Contains(t, line, fmt.Sprintf("reason=%q", tt.wantReason))
			}
		})
	}
}

// A job with SubGroups that can only wait in a zone is tried in the other zones
// of the tier and then again in that zone, with the nominations its first
// trial began with (see verifyRankedForJob). Both trials read the nodes through
// the view of the search: the plugin is asked once, a nominated node the job is
// kept off is used in neither trial, and a nomination that places some of its
// tasks only is given up in both.
//
// The job has two SubGroups of two tasks of 3 CPUs and must fit one zone. The
// first zone has three racks of one 8-CPU node, on each of which a pod that is
// terminating uses 4 CPUs, so the job can only wait there. The nodes of the
// second zone do not match the node selector of the pods. The SubGroups are
// nominated to the first two racks of the first zone.
func TestAllocateNominationTriedAgainWithJobNodeFilter(t *testing.T) {
	const (
		subGroups        = 2
		tasksPerSubGroup = 2
	)
	firstNominated := rackTreeNode(0, 0, 0)
	tests := []struct {
		name string
		// excluded is the node the job is kept off.
		excluded string
		// usedCPU is in use on the node the first SubGroup is nominated to,
		// besides the pod that is terminating.
		usedCPU int
		// wantNominated tells whether the tasks wait on the nodes they were
		// nominated to.
		wantNominated bool
	}{
		{
			name:          "nominations that place every task are used in the second trial as in the first",
			excluded:      rackTreeNode(1, 0, 0),
			wantNominated: true,
		},
		{
			// The SubGroup that is nominated to the node is searched for in
			// the other racks, and the SubGroup nominated to one of them after
			// it.
			name:     "a nominated node the job is kept off is used in neither trial",
			excluded: firstNominated,
		},
		{
			// The node has room for one of the two tasks nominated to it.
			name:     "a nomination that places one of its tasks is given up in both trials",
			excluded: rackTreeNode(1, 0, 0),
			usedCPU:  3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{3, 2}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestSubGroupJob(subGroups, tasksPerSubGroup, api.BuildResourceList("3", "1Gi"))
			minResources := api.BuildResourceList("12", "4Gi")
			podGroup.Spec.MinResources = &minResources
			pool := map[string]string{"pool": "a"}
			nominated := map[string]string{}
			for _, pod := range pods {
				pod.Spec.NodeSelector = pool
				nominated[pod.Name] = rackTreeNode(0, len(nominated)/tasksPerSubGroup, 0)
				pod.Status.NominatedNodeName = nominated[pod.Name]
			}
			for rack := 0; rack < 3; rack++ {
				tree.labelRack(0, rack, pool)
				pods = append(pods, searchTestTerminating(rackTreeNode(0, rack, 0), 4))
			}
			pods = append(pods, searchTestOccupants(0, 0, []int{tt.usedCPU})...)
			rule := &searchNodeRule{excluded: sets.New(tt.excluded)}
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withNodeRules(rule)
			fixture.prepare = func(ssn *framework.Session) {
				job := ssn.Jobs[searchTestJobID()]
				for _, task := range job.Tasks {
					job.SubJobs[job.TaskToSubJob[task.UID]].NominatedHyperNode = tree.rackOfNode[nominated[task.Name]]
				}
			}

			ssn := fixture.execute(t, &searchCallbacks{}, conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey,
				conf.EnableSubGroupJobRankVerifyKey)

			job := ssn.Jobs[searchTestJobID()]
			require.Len(t, job.Tasks, subGroups*tasksPerSubGroup)
			assert.False(t, ssn.JobReady(job), "the job can only wait")
			racks := map[api.SubJobID]sets.Set[string]{}
			for _, task := range job.Tasks {
				assert.Contains(t, []api.TaskStatus{api.Allocated, api.Pipelined}, task.Status, "status of %s", task.Name)
				assert.Equal(t, rackTreeZone(0), tree.zoneOfNode(task.NodeName), "zone of %s", task.Name)
				assert.NotEqual(t, tt.excluded, task.NodeName, "%s is on the node the job is kept off", task.Name)
				if tt.wantNominated {
					assert.Equal(t, nominated[task.Name], task.NodeName, "node of %s", task.Name)
				}
				subJob := job.TaskToSubJob[task.UID]
				if racks[subJob] == nil {
					racks[subJob] = sets.New[string]()
				}
				racks[subJob].Insert(tree.rackOfNode[task.NodeName])
			}
			for subJob, used := range racks {
				assert.Len(t, used, 1, "racks of %s", subJob)
				if !tt.wantNominated {
					assert.NotContains(t, used, tree.rackOfNode[firstNominated], "rack of %s", subJob)
				}
			}
			assert.Equal(t, 1, rule.asked, "times the plugin is asked for the nodes the job can use")
		})
	}
}

// A job that is kept off nodes is not recorded in the unschedulable job cache.
// The rejections of a search name the nodes that were tried. A record of them
// would not wake the job when the rule that keeps it off other nodes no longer
// applies to them.
//
// The job has two tasks of 4 CPUs that must share one of two racks. A rack has
// 9 CPUs free, 3 on each of its nodes, so that a trial in it fails for the
// first task.
func TestAllocateJobNodeFilterUnschedulableJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	const nodesPerRack = 3

	tests := []struct {
		name string
		// excluded lists the nodes of the first rack the job is kept off.
		excluded     []int
		wantRecorded bool
	}{
		{
			name:         "a job that may use every node is recorded for the nodes that reject it",
			wantRecorded: true,
		},
		{
			name:     "a job that is kept off a rack is not recorded",
			excluded: []int{0, 1, 2},
		},
		{
			name:     "a job that is kept off a node of a rack is not recorded",
			excluded: []int{1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{2}, nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
			for rack := 0; rack < 2; rack++ {
				pods = append(pods, searchTestOccupants(0, rack, []int{5, 5, 5})...)
			}
			unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
			fixture := searchFixture{
				tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods,
				sessionOptions: []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulableJobs)},
			}
			if len(tt.excluded) > 0 {
				fixture = fixture.withNodeRule(rackTreeNodes(0, tt.excluded...)...)
			}

			ssn, closeSession := fixture.run(&searchCallbacks{})
			placed := placedNodes(ssn.Jobs[searchTestJobID()])
			closeSession()

			require.Empty(t, placed)
			_, recorded := unschedulableJobs.recorded[searchTestJobID()]
			assert.Equal(t, tt.wantRecorded, recorded)
		})
	}
}
