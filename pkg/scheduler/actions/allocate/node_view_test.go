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
	"testing"

	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// nodeNames returns the names of the nodes in their order.
func nodeNames(nodes []*api.NodeInfo) []string {
	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, node.Name)
	}
	return names
}

// sameNodeSlice tells whether the two slices are the same nodes in the same
// memory, so that neither is a copy of the other.
func sameNodeSlice(l, r []*api.NodeInfo) bool {
	return len(l) == len(r) && (len(l) == 0 || &l[0] == &r[0])
}

// The view of a search returns the nodes of a HyperNode as the session holds
// them, and narrows them for a trial by the node filter of the queue, which it
// asks once for a queue and a HyperNode. With the queueNodeFilter option the
// nodes that rank a HyperNode are narrowed as well.
func TestNodeView(t *testing.T) {
	const nodesPerRack = 2
	var (
		rack      = rackTreeRack(0, 0)
		zone      = rackTreeZone(0)
		firstNode = rackTreeNode(0, 0, 0)
		rackNodes = []string{firstNode, rackTreeNode(0, 0, 1)}
		zoneNodes = append(append([]string{}, rackNodes...), rackTreeNode(0, 1, 0), rackTreeNode(0, 1, 1))
	)

	tests := []struct {
		name string
		// usable lists the nodes the node filter of the queue keeps. Without
		// it the queue has no node filter.
		usable    []string
		hyperNode string
		// queueNodeFilter is the option of the action that ranks HyperNodes by
		// the nodes the queue can use.
		queueNodeFilter bool
		wantRank        []string
		// wantVerify are the nodes of a trial, and wantNarrowed tells whether
		// they are fewer than the nodes of the HyperNode.
		wantVerify      []string
		wantNarrowed    bool
		wantFilterCalls int
	}{
		{
			name:       "a queue without node filter uses the nodes of a rack as they are",
			hyperNode:  rack,
			wantRank:   rackNodes,
			wantVerify: rackNodes,
		},
		{
			name:            "the node filter of the queue narrows the nodes of a trial only",
			usable:          []string{firstNode},
			hyperNode:       rack,
			wantRank:        rackNodes,
			wantVerify:      []string{firstNode},
			wantNarrowed:    true,
			wantFilterCalls: 1,
		},
		{
			name:            "a zone is narrowed to the nodes the queue can use in its racks",
			usable:          []string{firstNode},
			hyperNode:       zone,
			wantRank:        zoneNodes,
			wantVerify:      []string{firstNode},
			wantNarrowed:    true,
			wantFilterCalls: 1,
		},
		{
			name:            "a node filter that keeps every node returns the nodes as they are",
			usable:          zoneNodes,
			hyperNode:       rack,
			wantRank:        rackNodes,
			wantVerify:      rackNodes,
			wantFilterCalls: 1,
		},
		{
			name:            "a rack the queue cannot use has no nodes for a trial",
			usable:          []string{},
			hyperNode:       rack,
			wantRank:        rackNodes,
			wantVerify:      []string{},
			wantNarrowed:    true,
			wantFilterCalls: 1,
		},
		{
			name:            "with the option the nodes that rank a rack are those of a trial",
			usable:          []string{firstNode},
			hyperNode:       rack,
			queueNodeFilter: true,
			wantRank:        []string{firstNode},
			wantVerify:      []string{firstNode},
			wantNarrowed:    true,
			wantFilterCalls: 1,
		},
		{
			name:            "with the option a rack the queue cannot use has no nodes that rank it",
			usable:          []string{},
			hyperNode:       rack,
			queueNodeFilter: true,
			wantRank:        []string{},
			wantVerify:      []string{},
			wantNarrowed:    true,
			wantFilterCalls: 1,
		},
		{
			name:            "with the option a queue without node filter still uses the nodes as they are",
			hyperNode:       rack,
			queueNodeFilter: true,
			wantRank:        rackNodes,
			wantVerify:      rackNodes,
		},
		{
			name:       "a HyperNode that is not in the session is not shown to the node filter",
			usable:     []string{firstNode},
			hyperNode:  "missing",
			wantRank:   []string{},
			wantVerify: []string{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{2}, nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			common := uthelper.TestCommonStruct{
				Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				PodGroups: []*schedulingv1beta1.PodGroup{util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupInqueue)},
				Pods:      []*v1.Pod{searchTestTask("task-0", "1", "worker", nil, nil)},
			}
			tree.applyTo(&common)
			filterCalls := 0
			var filter api.QueueNodeFilterFn
			if tt.usable != nil {
				usable := sets.New(tt.usable...)
				filter = func(_ *api.QueueInfo, nodes []*api.NodeInfo) []*api.NodeInfo {
					filterCalls++
					kept := make([]*api.NodeInfo, 0, len(nodes))
					for _, node := range nodes {
						if usable.Has(node.Name) {
							kept = append(kept, node)
						}
					}
					if len(kept) == len(nodes) {
						return nodes
					}
					return kept
				}
			}
			ssn, action := newQueueCandidateAllocation(t, common, filter, nil)
			action.options.queueNodeFilter = tt.queueNodeFilter
			inSession := ssn.RealNodesList[tt.hyperNode]

			// Two searches for the job ask for the nodes of the HyperNode.
			for search := 0; search < 2; search++ {
				view := action.newNodeView(searchTestJobID())

				rank := view.rankNodes(tt.hyperNode)
				assert.ElementsMatch(t, tt.wantRank, nodeNames(rank))
				assert.Equal(t, len(tt.wantRank) == len(inSession), sameNodeSlice(inSession, rank), "the nodes that rank a HyperNode are copied only when they are narrowed")

				verify := view.verifyNodes(tt.hyperNode)
				assert.ElementsMatch(t, tt.wantVerify, nodeNames(verify))
				assert.Equal(t, !tt.wantNarrowed, sameNodeSlice(inSession, verify), "the nodes of a trial are copied only when they are narrowed")
			}
			assert.Equal(t, tt.wantFilterCalls, filterCalls, "the node filter is asked once for a queue and a HyperNode")
		})
	}
}

// The view asks the plugins once in a search which nodes the job can use, about
// all nodes of the session, and narrows every HyperNode by what they answered.
// The reasons of a HyperNode do not depend on the order of its nodes.
func TestNodeViewJobNodeFilters(t *testing.T) {
	const jobID = api.JobID("ns/job")
	n1, n2, n3, n4 := &api.NodeInfo{Name: "n1"}, &api.NodeInfo{Name: "n2"}, &api.NodeInfo{Name: "n3"}, &api.NodeInfo{Name: "n4"}
	// The first plugin keeps the job off n2, the second one off n1.
	asked := map[string]int{}
	without := func(plugin, name, reason string) api.JobNodeFilterFn {
		return func(_ *api.JobInfo, nodes []*api.NodeInfo) ([]*api.NodeInfo, string) {
			asked[plugin]++
			var usable []*api.NodeInfo
			for _, node := range nodes {
				if node.Name != name {
					usable = append(usable, node)
				}
			}
			return usable, reason
		}
	}
	ssn := &framework.Session{
		Tiers: []conf.Tier{{Plugins: []conf.PluginOption{
			{Name: "first", EnabledHyperNodeGradient: ptr.To(true)},
			{Name: "second", EnabledHyperNodeGradient: ptr.To(true)},
		}}},
		Jobs:     map[api.JobID]*api.JobInfo{jobID: {UID: jobID}},
		NodeList: []*api.NodeInfo{n1, n2, n3, n4},
		RealNodesList: map[string][]*api.NodeInfo{
			"both": {n1, n2, n3}, "reversed": {n3, n2, n1}, "one": {n2, n4}, "free": {n3, n4}, "none": {n2, n1},
		},
	}
	ssn.AddJobNodeFilterFn("first", without("first", "n2", "rule of the first"))
	ssn.AddJobNodeFilterFn("second", without("second", "n1", "a rule of the second"))
	view := (&Action{session: ssn}).newNodeView(jobID)

	tests := []struct {
		hyperNode    string
		want         []string
		wantReason   string
		wantExcluded bool
	}{
		{hyperNode: "free", want: []string{"n3", "n4"}},
		{hyperNode: "one", want: []string{"n4"}, wantReason: "rule of the first"},
		{hyperNode: "both", want: []string{"n3"}, wantReason: "a rule of the second and rule of the first"},
		{hyperNode: "reversed", want: []string{"n3"}, wantReason: "a rule of the second and rule of the first"},
		{hyperNode: "none", want: []string{}, wantReason: "a rule of the second and rule of the first", wantExcluded: true},
	}
	for _, tt := range tests {
		t.Run(tt.hyperNode, func(t *testing.T) {
			if tt.hyperNode == "free" {
				assert.False(t, view.narrowed, "no HyperNode that was asked about is narrowed yet")
			}

			nodes := view.rankNodes(tt.hyperNode)
			reason, excluded, leftOut := view.leftOutOf(tt.hyperNode)

			assert.Equal(t, tt.want, nodeNames(nodes), "the nodes the job can use, in their order")
			assert.Equal(t, tt.want, nodeNames(view.verifyNodes(tt.hyperNode)))
			assert.Equal(t, tt.wantReason, reason)
			assert.Equal(t, tt.wantReason != "", leftOut)
			assert.Equal(t, tt.wantExcluded, excluded)
			assert.Equal(t, tt.wantReason == "", sameNodeSlice(ssn.RealNodesList[tt.hyperNode], nodes), "nodes are copied only when they are narrowed")
			assert.Equal(t, tt.wantReason != "", view.narrowed)
		})
	}
	assert.Equal(t, map[string]int{"first": 1, "second": 1}, asked, "times the plugins are asked in the search")
}
