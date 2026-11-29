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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	fwk "k8s.io/kube-scheduler/framework"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/nodegroup"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// labelNodes adds the labels to the named nodes.
func (tree *rackTree) labelNodes(labels map[string]string, names ...string) {
	for _, node := range tree.nodes {
		if !slices.Contains(names, node.Name) {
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

// The queue of a job can be limited to the nodes of a node group. A trial
// places the tasks on those nodes only. Without the queueNodeFilter option the
// racks are compared by all their nodes before that, so a rack the queue cannot
// use is tried in vain, and resources the queue cannot use count for the score
// of a rack. With the option the racks are compared by the nodes the queue can
// use.
//
// The job has two tasks of 4 CPUs that must share a rack of four 8-CPU nodes.
func TestAllocateQueueNodeFilterInRanking(t *testing.T) {
	const (
		nodesPerRack = 4
		queueGroup   = "team"
		otherGroup   = "other"
		// The job and its only SubJob are limited to tier 1.
		excludedByTopology = "tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); "
	)
	tests := []struct {
		name string
		// usedCPU lists, per rack, the CPUs in use on its nodes.
		usedCPU [][nodesPerRack]int
		// otherNodes lists, per rack, the nodes of the group the queue cannot
		// use. The other nodes are of the group of the queue.
		otherNodes [][]int
		// keys are further arguments of the action that are on.
		keys []string
		// wantRack is the rack the job is placed in and wantTaskAttempts counts
		// the tasks that are tried, by whether the option is on.
		wantRack         map[bool]int
		wantTaskAttempts map[bool]int64
		// wantSummary is what the job reports about its HyperNodes with the
		// option.
		wantSummary string
	}{
		{
			// The first rack is the fuller one and scores higher. The trial in
			// it ends with the first task, which finds no node.
			name:             "the best-scored rack is one the queue cannot use",
			usedCPU:          [][nodesPerRack]int{{4, 0, 0, 0}, {0, 0, 0, 0}},
			otherNodes:       [][]int{{0, 1, 2, 3}},
			wantRack:         map[bool]int{false: 1, true: 1},
			wantTaskAttempts: map[bool]int64{false: 3, true: 2},
			wantSummary:      "1/4 hyperNodes available: " + excludedByTopology + "tier-1 1/2 (1 excluded by queueNodeFilter)",
		},
		{
			// Both racks have two free nodes the queue can use. The first rack
			// is the fuller one as a whole, with 16 of 32 CPUs in use against
			// 10, and is chosen. What is in use in it is on nodes the queue
			// cannot use: counting the nodes the queue can use, the second rack
			// is the fuller one. The option changes where the job is placed.
			name:             "a rack that is fuller as a whole and emptier where the queue can use it",
			usedCPU:          [][nodesPerRack]int{{0, 0, 8, 8}, {5, 5, 0, 0}},
			otherNodes:       [][]int{{2, 3}},
			wantRack:         map[bool]int{false: 0, true: 1},
			wantTaskAttempts: map[bool]int64{false: 4, true: 4},
			wantSummary:      "2/4 hyperNodes available: " + excludedByTopology + "tier-1 2/2 (1 partly excluded by queueNodeFilter)",
		},
		{
			// As above, with the racks ranked before they are tried: the job
			// stays in the first rack of the rank.
			name:             "the rank of the racks counts the nodes the queue can use",
			usedCPU:          [][nodesPerRack]int{{0, 0, 8, 8}, {5, 5, 0, 0}},
			otherNodes:       [][]int{{2, 3}},
			keys:             []string{conf.EnableHyperNodeRankVerifyKey},
			wantRack:         map[bool]int{false: 0, true: 1},
			wantTaskAttempts: map[bool]int64{false: 2, true: 2},
			wantSummary:      "2/4 hyperNodes available: " + excludedByTopology + "tier-1 2/2 (1 partly excluded by queueNodeFilter)",
		},
		{
			// The first rack has 16 CPUs free, all of them on nodes the queue
			// cannot use. Without the option it is tried, and the first task
			// finds no node.
			name:             "resources on nodes the queue cannot use do not count for the total of a rack",
			usedCPU:          [][nodesPerRack]int{{8, 8, 0, 0}, {0, 0, 0, 0}},
			otherNodes:       [][]int{{2, 3}},
			wantRack:         map[bool]int{false: 1, true: 1},
			wantTaskAttempts: map[bool]int64{false: 3, true: 2},
			wantSummary:      "2/4 hyperNodes available: " + excludedByTopology + "tier-1 2/2 (1 partly excluded by queueNodeFilter)",
		},
		{
			// The nodes of the first rack that the queue can use have 9 CPUs
			// free, enough in total, of which no node has the 4 CPUs of a
			// task. The node the queue cannot use has room for both tasks, so
			// that without the option the rack is tried.
			name:             "the fit bound counts the nodes the queue can use",
			usedCPU:          [][nodesPerRack]int{{5, 5, 5, 0}, {0, 0, 0, 0}},
			otherNodes:       [][]int{{3}},
			keys:             []string{conf.EnableHyperNodeFitBoundKey},
			wantRack:         map[bool]int{false: 1, true: 1},
			wantTaskAttempts: map[bool]int64{false: 3, true: 2},
			wantSummary:      "2/4 hyperNodes available: " + excludedByTopology + "tier-1 2/2 (1 partly excluded by queueNodeFilter)",
		},
	}
	for _, tt := range tests {
		for _, queueNodeFilter := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/queueNodeFilter=%t", tt.name, queueNodeFilter), func(t *testing.T) {
				tree := newRackTree([]int{len(tt.usedCPU)}, nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				for _, node := range tree.nodes {
					tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: queueGroup}, node.Name)
				}
				for rack, nodes := range tt.otherNodes {
					tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: otherGroup}, rackTreeNodes(rack, nodes...)...)
				}
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				for rack, usedCPU := range tt.usedCPU {
					pods = append(pods, searchTestOccupants(0, rack, usedCPU[:])...)
				}
				queue := util.BuildQueue(searchTestQueue, 1, nil)
				queue.Spec.Affinity = &schedulingv1beta1.Affinity{
					NodeGroupAffinity: &schedulingv1beta1.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{queueGroup}},
				}
				tiers := searchTestTiers()
				tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
				fixture := searchFixture{
					tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods, queue: queue,
					tiers: tiers, plugins: map[string]framework.PluginBuilder{nodegroup.PluginName: nodegroup.New},
				}
				keys := slices.Clone(tt.keys)
				if queueNodeFilter {
					keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
				}
				callbacks := &searchCallbacks{}

				ssn := fixture.execute(t, callbacks, keys...)

				job := ssn.Jobs[searchTestJobID()]
				placed := placedNodes(job)
				require.Len(t, placed, 2, job.FitError())
				for task, node := range placed {
					assert.Equal(t, rackTreeRack(0, tt.wantRack[queueNodeFilter]), tree.rackOfNode[node], "rack of %s", task)
					assert.Equal(t, queueGroup, ssn.Nodes[node].Node.Labels[schedulingv1beta1.NodeGroupNameKey], "node group of %s", task)
				}
				assert.Equal(t, tt.wantTaskAttempts[queueNodeFilter], callbacks.counts().taskAttempts)
				if queueNodeFilter {
					assert.Equal(t, tt.wantSummary, job.JobFitErrors)
				}
			})
		}
	}
}

// The zones of a job with SubGroups are ranked for the job, when the
// configuration asks for that, like the HyperNodes of other jobs: by all their
// nodes, or with the queueNodeFilter option by the nodes the queue can use.
//
// The job has two SubGroups that fill a rack each and must fit one zone. Both
// zones have two empty racks the queue can use.
//   - The first zone has a third rack, which the queue cannot use and which is
//     full: 8 of the 24 CPUs of the zone are in use. With a SubGroup in it, the
//     zone is filled to 16/24. Of the two racks the queue can use, a SubGroup
//     fills 8/16.
//   - The second zone has four racks the queue can use, with 12 of 32 CPUs in
//     use. With a SubGroup in it, it is filled to 20/32: less than the first
//     zone as a whole, and more than what the queue can use of the first zone.
func TestAllocateQueueNodeFilterRanksZonesOfSubGroupJob(t *testing.T) {
	const (
		queueGroup = "team"
		otherGroup = "other"
	)
	wantZone := map[bool]string{false: rackTreeZone(0), true: rackTreeZone(1)}
	for _, queueNodeFilter := range []bool{false, true} {
		t.Run(fmt.Sprintf("queueNodeFilter=%t", queueNodeFilter), func(t *testing.T) {
			tree := newRackTree([]int{3, 4}, 1, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			for _, node := range tree.nodes {
				tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: queueGroup}, node.Name)
			}
			tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: otherGroup}, rackTreeNode(0, 0, 0))
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("8", "8Gi"))
			pods = append(pods, searchTestOccupants(0, 0, []int{8})...)
			pods = append(pods, searchTestOccupants(1, 0, []int{8})...)
			pods = append(pods, searchTestOccupants(1, 1, []int{4})...)
			queue := util.BuildQueue(searchTestQueue, 1, nil)
			queue.Spec.Affinity = &schedulingv1beta1.Affinity{
				NodeGroupAffinity: &schedulingv1beta1.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{queueGroup}},
			}
			tiers := searchTestTiers()
			tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
			fixture := searchFixture{
				tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods, queue: queue,
				tiers: tiers, plugins: map[string]framework.PluginBuilder{nodegroup.PluginName: nodegroup.New},
			}
			keys := []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}
			if queueNodeFilter {
				keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
			}

			ssn := fixture.execute(t, &searchCallbacks{}, keys...)

			job := ssn.Jobs[searchTestJobID()]
			placed := placedNodes(job)
			require.Len(t, placed, 2, job.FitError())
			for task, node := range placed {
				assert.Equal(t, wantZone[queueNodeFilter], tree.zoneOfNode(node), "zone of %s", task)
				assert.Equal(t, queueGroup, ssn.Nodes[node].Node.Labels[schedulingv1beta1.NodeGroupNameKey], "node group of %s", task)
			}
		})
	}
}

// queueNodeGroupFixture returns the fixture with the queue of the jobs limited
// to the nodes of a node group, by the nodegroup plugin. The nodes are of that
// group, except those named, which are of another one.
func (f searchFixture) withQueueNodeGroup(otherNodes ...string) searchFixture {
	const queueGroup, otherGroup = "team", "other"
	for _, node := range f.tree.nodes {
		f.tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: queueGroup}, node.Name)
	}
	f.tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: otherGroup}, otherNodes...)
	f.queue = util.BuildQueue(searchTestQueue, 1, nil)
	f.queue.Spec.Affinity = &schedulingv1beta1.Affinity{
		NodeGroupAffinity: &schedulingv1beta1.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{queueGroup}},
	}
	f.tiers = searchTestTiers()
	f.tiers[1].Plugins = append(f.tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
	f.plugins = map[string]framework.PluginBuilder{nodegroup.PluginName: nodegroup.New}
	return f
}

// A job that is recorded in the unschedulable job cache must be looked at again
// when resources are released on nodes its queue can use, also in a rack that
// the check of the total resources removed from the search.
//
// The job has two tasks of 6 CPUs that must share one of two racks of four
// 8-CPU nodes. In the first rack the two nodes the queue can use are full and
// the two others are free. In the second rack every node has 3 CPUs free, so a
// trial in it fails and is recorded. Without the queueNodeFilter option the
// first rack passes the check of the total resources, is tried and is recorded
// with the nodes the queue can use. With the option the check removes it. Then
// the pods on the nodes of the first rack that the queue can use end.
func TestAllocateQueueNodeFilterUnschedulableJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	tests := []struct {
		name string
		keys []string
	}{
		{name: "without the option"},
		{name: "with the option", keys: []string{conf.EnableHyperNodeQueueNodeFilterKey}},
		{name: "with the option and the fit bound", keys: []string{conf.EnableHyperNodeQueueNodeFilterKey, conf.EnableHyperNodeFitBoundKey}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
			full := searchTestOccupants(0, 0, []int{8, 8, 0, 0})
			pods = append(pods, full...)
			pods = append(pods, searchTestOccupants(0, 1, []int{5, 5, 5, 5})...)
			fixture := searchFixture{tree: tree}.withQueueNodeGroup(rackTreeNodes(0, 2, 3)...)
			schedulerCache := newTieTestCache(t, tree, []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()}, pods)
			limited := fixture.queue
			limited.ResourceVersion = "2"
			schedulerCache.UpdateQueueV1beta1(util.BuildQueue(searchTestQueue, 1, nil), limited)
			uthelper.RegisterPlugins(fixture.plugins)
			t.Cleanup(framework.CleanupPluginBuilders)
			jobCache := unschedulable.NewJobCache(0)
			action := New()

			ssn := framework.OpenSession(schedulerCache, fixture.tiers, searchConfiguration(tt.keys...), framework.WithUnschedulableJobCache(jobCache))
			action.Execute(ssn)
			require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]), "the job fits no rack")
			framework.CloseSession(ssn)

			for _, pod := range full {
				schedulerCache.DeletePod(pod)
				jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
			}

			ssn = framework.OpenSession(schedulerCache, fixture.tiers, searchConfiguration(tt.keys...), framework.WithUnschedulableJobCache(jobCache))
			defer framework.CloseSession(ssn)
			job := ssn.Jobs[searchTestJobID()]
			assert.False(t, job.Skip.Allocate || len(job.Skip.Tasks) > 0, "the job is looked at again")
			action.Execute(ssn)
			placed := placedNodes(ssn.Jobs[searchTestJobID()])
			assert.Len(t, placed, 2)
			for task, node := range placed {
				assert.Equal(t, rackTreeRack(0, 0), tree.rackOfNode[node], "rack of %s", task)
			}
		})
	}
}

// The racks of a SubGroup are ranked, when the configuration asks for that,
// like the HyperNodes of a job: by all their nodes, or with the queueNodeFilter
// option by the nodes the queue can use.
//
// The job has two SubGroups of one task that fills a node, and must fit the
// zone. Every rack has one empty node the queue can use, so the job needs two
// racks, and each SubGroup takes the best-ranked rack that holds it.
//   - The first rack is the fullest as a whole, 26 of 32 CPUs with the task in
//     it. Half of that is on the two nodes the queue cannot use: of the nodes
//     it can use, the task fills 10 of 16.
//   - The queue can use every node of the two other racks, which the task fills
//     to 24 and to 22 of 32.
func TestAllocateQueueNodeFilterRanksRacksOfSubGroups(t *testing.T) {
	wantRacks := map[bool][]string{
		false: {rackTreeRack(0, 0), rackTreeRack(0, 1)},
		true:  {rackTreeRack(0, 1), rackTreeRack(0, 2)},
	}
	for _, queueNodeFilter := range []bool{false, true} {
		t.Run(fmt.Sprintf("queueNodeFilter=%t", queueNodeFilter), func(t *testing.T) {
			tree := newRackTree([]int{3}, 4, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("8", "8Gi"))
			pods = append(pods, searchTestOccupants(0, 0, []int{0, 2, 8, 8})...)
			pods = append(pods, searchTestOccupants(0, 1, []int{0, 6, 6, 4})...)
			pods = append(pods, searchTestOccupants(0, 2, []int{0, 6, 4, 4})...)
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withQueueNodeGroup(rackTreeNodes(0, 2, 3)...)
			keys := []string{conf.EnableHyperNodeRankVerifyKey}
			if queueNodeFilter {
				keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
			}

			ssn := fixture.execute(t, &searchCallbacks{}, keys...)

			job := ssn.Jobs[searchTestJobID()]
			placed := placedNodes(job)
			require.Len(t, placed, 2, job.FitError())
			racks := sets.New[string]()
			for _, node := range placed {
				racks.Insert(tree.rackOfNode[node])
			}
			assert.Equal(t, wantRacks[queueNodeFilter], sets.List(racks))
		})
	}
}

// The queueNodeFilter option changes nothing for a job whose queue can use
// every node, also in what the unschedulable job cache is told about it.
//
// The job has two tasks of 6 CPUs that must share one of two racks of four
// 8-CPU nodes. The first rack has 6 CPUs free, so the check of the total
// resources removes it. Every node of the second rack has 3 CPUs free, so the
// trial in it fails and is recorded.
func TestAllocateQueueNodeFilterRecordOfQueueWithoutNodeFilter(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	recorded := map[bool][]unschedulable.Rejection{}
	for _, queueNodeFilter := range []bool{false, true} {
		tree := newRackTree([]int{2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
		podGroup, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
		pods = append(pods, searchTestOccupants(0, 0, []int{8, 8, 5, 5})...)
		pods = append(pods, searchTestOccupants(0, 1, []int{5, 5, 5, 5})...)
		unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
		fixture := searchFixture{
			tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods,
			sessionOptions: []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulableJobs)},
		}
		var keys []string
		if queueNodeFilter {
			keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
		}
		callbacks := &searchCallbacks{}

		ssn, closeSession := fixture.run(callbacks, keys...)
		placed := placedNodes(ssn.Jobs[searchTestJobID()])
		closeSession()

		require.Empty(t, placed, "queueNodeFilter=%t", queueNodeFilter)
		require.Equal(t, int64(1), callbacks.counts().taskAttempts, "only the second rack is tried, queueNodeFilter=%t", queueNodeFilter)
		recorded[queueNodeFilter] = unschedulableJobs.recorded[searchTestJobID()]
	}
	require.NotEmpty(t, recorded[false], "the job is recorded for the rack that was tried")
	assert.Equal(t, recorded[false], recorded[true])
}

// With the queueNodeFilter option the nodes nominated with a HyperNode place
// the tasks only when the queue of the job can use them, and a nomination that
// places some of the tasks only is given up when the queue cannot use every
// HyperNode.
func TestAllocateQueueNodeFilterNomination(t *testing.T) {
	const (
		taskA = searchTestJob + "-task-0"
		taskB = searchTestJob + "-task-1"
	)
	tests := []struct {
		name  string
		build func() searchFixture
		// nominated lists the nodes the tasks are nominated to, with the rack
		// they are in.
		nominated     map[string]string
		nominatedRack string
		// unusable is a node the queue cannot use, and wantLogged tells whether
		// it is logged as a nominated node that is not used.
		unusable   string
		wantLogged map[bool]bool
	}{
		{
			// Both tasks are nominated to a node of the second rack that has
			// room for one of them. The queue cannot use the first rack.
			// Without the option that rack is tried first, where the
			// nomination is given up; with it the nomination meets its rack.
			name: "a nomination that places one of the tasks is given up, and the rack is searched",
			build: func() searchFixture {
				tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withQueueNodeGroup(rackTreeNodes(0, 0, 1)...)
			},
			nominated:     map[string]string{taskA: rackTreeNode(0, 1, 1), taskB: rackTreeNode(0, 1, 1)},
			nominatedRack: rackTreeRack(0, 1),
			unusable:      rackTreeNode(0, 0, 0),
		},
		{
			// A plugin keeps the queue off a node without rejecting the node
			// for the tasks, so that only the option keeps the task off it.
			name: "a nominated node the queue cannot use is not used",
			build: func() searchFixture {
				tree := newRackTree([]int{1}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withNodeRules(
					&searchNodeRule{queueExcluded: sets.New(rackTreeNode(0, 0, 3))})
			},
			nominated:     map[string]string{taskA: rackTreeNode(0, 0, 3), taskB: rackTreeNode(0, 0, 0)},
			nominatedRack: rackTreeRack(0, 0),
			unusable:      rackTreeNode(0, 0, 3),
			wantLogged:    map[bool]bool{true: true},
		},
	}
	for _, tt := range tests {
		for _, queueNodeFilter := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/queueNodeFilter=%t", tt.name, queueNodeFilter), func(t *testing.T) {
				fixture := tt.build()
				for _, pod := range fixture.pods {
					pod.Status.NominatedNodeName = tt.nominated[pod.Name]
				}
				fixture.prepare = func(ssn *framework.Session) {
					job := ssn.Jobs[searchTestJobID()]
					job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode = tt.nominatedRack
				}
				var keys []string
				if queueNodeFilter {
					keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
				}
				logs := collectLogs(t, "3")
				callbacks := &searchCallbacks{}

				ssn := fixture.execute(t, callbacks, keys...)

				job := ssn.Jobs[searchTestJobID()]
				placed := placedNodes(job)
				require.Len(t, placed, 2, job.FitError())
				assertOnlyPlacedTasksAllocated(t, ssn, job, callbacks.counts())
				if queueNodeFilter {
					for task, node := range placed {
						assert.NotEqual(t, tt.unusable, node, "%s is on a node the queue cannot use", task)
					}
				}
				logged := strings.Contains(logs.take(), fmt.Sprintf("Nominated node is not among the nodes the job can use, falling back to normal allocation process\" pod=%q node=%q nominatedHyperNode=%q reason=%q",
					searchTestNamespace+"/"+taskA, tt.unusable, tt.nominatedRack, queueNodeFilterReason))
				assert.Equal(t, tt.wantLogged[queueNodeFilter], logged, "the nominated node is logged as not used")
			})
		}
	}
}

// A job that is placed in a HyperNode of which its queue can use some of the
// nodes is recorded, with the queueNodeFilter option, in the HyperNode that
// holds its tasks.
//
// The job must fit the zone, of which the queue cannot use the first of the
// three racks. The PodGroup asks for more resources than a rack has, so the job
// is placed in the zone, and its two tasks fit one node. Without the option the
// job is recorded in the zone, and with it in the rack of that node. Its only
// SubJob is recorded in the rack either way.
func TestAllocateQueueNodeFilterPlacementRecord(t *testing.T) {
	for _, queueNodeFilter := range []bool{false, true} {
		t.Run(fmt.Sprintf("queueNodeFilter=%t", queueNodeFilter), func(t *testing.T) {
			tree := newRackTree([]int{3}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup := util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier)
			moreThanARack := api.BuildResourceList("20", "2Gi")
			podGroup.Spec.MinResources = &moreThanARack
			pods := []*v1.Pod{searchTestTask("task-0", "4", "worker", nil, nil), searchTestTask("task-1", "4", "worker", nil, nil)}
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withQueueNodeGroup(rackTreeNodes(0, 0, 1)...)
			var keys []string
			if queueNodeFilter {
				keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
			}

			ssn := fixture.execute(t, &searchCallbacks{}, keys...)

			job := ssn.Jobs[searchTestJobID()]
			placed := placedNodes(job)
			require.Len(t, placed, 2, job.FitError())
			rack := tree.rackOfNode[placed[searchTestJob+"-task-0"]]
			require.Equal(t, rack, tree.rackOfNode[placed[searchTestJob+"-task-1"]], "the tasks are in one rack")
			assert.NotEqual(t, rackTreeRack(0, 0), rack, "the tasks are in a rack the queue cannot use")
			want := rackTreeZone(0)
			if queueNodeFilter {
				want = rack
			}
			assert.Equal(t, want, job.AllocatedHyperNode)
			assert.Equal(t, rack, job.SubJobs[job.DefaultSubJobID()].AllocatedHyperNode)
		})
	}
}

// A HyperNode can lose nodes to the node filter of the queue and to a plugin
// that keeps the job off nodes. A trial uses the nodes that are left by both.
// With the queueNodeFilter option the HyperNodes are compared by those nodes as
// well, and are reported with both reasons.
//
// The job must fit one of two racks of four nodes. In the first rack the job is
// kept off two nodes and the queue off the two others. In the second rack each
// is kept off one node.
func TestAllocateQueueNodeFilterWithJobNodeFilter(t *testing.T) {
	const (
		excludedByTopology = "tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); "
		// The reasons of a HyperNode are reported in their order.
		reason = "rackRule"
	)
	wantSummary := map[bool]string{
		false: "2/4 hyperNodes available: " + excludedByTopology + "tier-1 2/2 (2 partly excluded by rackRule)",
		true: "1/4 hyperNodes available: " + excludedByTopology +
			"tier-1 1/2 (1 excluded by queueNodeFilter and rackRule, 1 partly excluded by queueNodeFilter and rackRule)",
	}
	wantTaskAttempts := map[bool]int64{false: 3, true: 2}
	for _, queueNodeFilter := range []bool{false, true} {
		t.Run(fmt.Sprintf("queueNodeFilter=%t", queueNodeFilter), func(t *testing.T) {
			tree := newRackTree([]int{2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
			node := func(rack, node int) string { return rackTreeNode(0, rack, node) }
			excluded := sets.New(node(0, 0), node(0, 1), node(1, 0))
			queueExcluded := sets.New(node(0, 2), node(0, 3), node(1, 1))
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withNodeRules(
				&searchNodeRule{reason: reason, excluded: excluded, queueExcluded: queueExcluded})
			var keys []string
			if queueNodeFilter {
				keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
			}
			callbacks := &searchCallbacks{}

			ssn := fixture.execute(t, callbacks, keys...)

			job := ssn.Jobs[searchTestJobID()]
			placed := placedNodes(job)
			require.Len(t, placed, 2, job.FitError())
			for task, placedOn := range placed {
				assert.Contains(t, []string{node(1, 2), node(1, 3)}, placedOn, "node of %s", task)
			}
			assert.Equal(t, wantSummary[queueNodeFilter], job.JobFitErrors)
			assert.Equal(t, wantTaskAttempts[queueNodeFilter], callbacks.counts().taskAttempts)
		})
	}
}

// The node filter of a queue is asked once in a session for a queue and a
// HyperNode, however many jobs of the queue are searched for. Without the
// queueNodeFilter option it is asked for the HyperNodes jobs are tried in, and
// with it for every candidate HyperNode.
//
// Three jobs must each fit one of three racks. The first rack is full, so that
// the check of the total resources removes it for every job.
func TestAllocateQueueNodeFilterCallCounts(t *testing.T) {
	const jobs = 3
	for _, queueNodeFilter := range []bool{false, true} {
		t.Run(fmt.Sprintf("queueNodeFilter=%t", queueNodeFilter), func(t *testing.T) {
			tree := newRackTree([]int{3}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			var podGroups []*schedulingv1beta1.PodGroup
			pods := searchTestOccupants(0, 0, []int{8, 8})
			for j := 0; j < jobs; j++ {
				name := fmt.Sprintf("%s-%d", searchTestJob, j)
				podGroups = append(podGroups, util.BuildPodGroupWithNetWorkTopologies(name, searchTestNamespace, "", searchTestQueue, 1, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier))
				pods = append(pods, util.BuildPod(searchTestNamespace, name+"-task-0", "", v1.PodPending, api.BuildResourceList("4", "1Gi"), name,
					map[string]string{searchTestRoleLabel: "worker"}, nil))
			}
			rule := &searchNodeRule{queueExcluded: sets.New(rackTreeNode(0, 2, 1))}
			fixture := searchFixture{tree: tree, podGroups: podGroups, pods: pods}.withNodeRules(rule)
			var keys []string
			if queueNodeFilter {
				keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
			}

			ssn := fixture.execute(t, &searchCallbacks{}, keys...)

			for j := 0; j < jobs; j++ {
				job := ssn.Jobs[api.JobID(fmt.Sprintf("%s/%s-%d", searchTestNamespace, searchTestJob, j))]
				require.Len(t, placedNodes(job), 1, job.FitError())
			}
			racks := 2
			if queueNodeFilter {
				racks = 3
			}
			assert.Len(t, rule.queueAsked, racks, "HyperNodes the node filter of the queue is asked about")
			for nodes, asked := range rule.queueAsked {
				assert.Equal(t, 1, asked, "times the node filter of the queue is asked about %s", nodes)
			}
		})
	}
}
