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

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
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
// asks once for a queue and a HyperNode.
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
		wantRank  []string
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
			inSession := ssn.RealNodesList[tt.hyperNode]

			// Two searches for the job ask for the nodes of the HyperNode.
			for search := 0; search < 2; search++ {
				view := action.newNodeView(searchTestJobID())

				rank := view.rankNodes(tt.hyperNode)
				assert.ElementsMatch(t, tt.wantRank, nodeNames(rank))
				assert.True(t, sameNodeSlice(inSession, rank), "the nodes that rank a HyperNode are those of the session, not a copy")

				verify := view.verifyNodes(tt.hyperNode)
				assert.ElementsMatch(t, tt.wantVerify, nodeNames(verify))
				assert.Equal(t, !tt.wantNarrowed, sameNodeSlice(inSession, verify), "the nodes of a trial are copied only when they are narrowed")
			}
			assert.Equal(t, tt.wantFilterCalls, filterCalls, "the node filter is asked once for a queue and a HyperNode")
		})
	}
}
