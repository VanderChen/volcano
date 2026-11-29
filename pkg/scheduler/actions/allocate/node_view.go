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
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
)

// nodeView is what the search for one job reads the nodes of HyperNodes
// through. The steps of a search ask the same question, which nodes of this
// HyperNode the job can use, at different times and for different purposes.
// Reading the nodes through one view keeps their answers together:
//
//   - rankNodes are the nodes that count before a trial, when HyperNodes are
//     compared: for the check of the total resources, for the fit bound and
//     for the scores of the HyperNodes;
//   - verifyNodes are the nodes a trial places tasks on, which are also the
//     nodes a nominated node must be among.
//
// The two differ by the node filter of the queue, which narrows the nodes of a
// trial and is not looked at before.
//
// A view returns the slices it reads as they are whenever nothing is removed
// from them. They belong to the session and must not be modified.
type nodeView struct {
	alloc *Action
	ssn   *framework.Session
	job   api.JobID
	// queue is the queue of the job. It is nil when the job is not in the
	// session, and nodes are then not narrowed for a trial.
	queue *api.QueueInfo
}

func (alloc *Action) newNodeView(job api.JobID) *nodeView {
	view := &nodeView{alloc: alloc, ssn: alloc.session, job: job}
	if jobInfo, found := view.ssn.Jobs[job]; found && jobInfo != nil {
		view.queue = view.ssn.Queues[jobInfo.Queue]
	}
	return view
}

// nodeViewFor returns the node view of the search for the job. The search that
// allocateResourcesForQueues starts for a job has one. A caller outside such a
// search gets a view of its own, which lasts until another job is asked for.
func (alloc *Action) nodeViewFor(job api.JobID) *nodeView {
	if alloc.view == nil || alloc.view.job != job || alloc.view.ssn != alloc.session {
		alloc.view = alloc.newNodeView(job)
	}
	return alloc.view
}

// allNodes returns the nodes of the HyperNode before anything narrows them.
// How many nodes a task samples follows from their number.
func (v *nodeView) allNodes(hyperNode string) []*api.NodeInfo {
	return v.ssn.RealNodesList[hyperNode]
}

// rankNodes returns the nodes of the HyperNode that count when it is compared
// with other HyperNodes before a trial.
func (v *nodeView) rankNodes(hyperNode string) []*api.NodeInfo {
	return v.allNodes(hyperNode)
}

// verifyNodes returns the nodes of the HyperNode that a trial places tasks on.
//
// The node filter of a queue is the same for a whole session, so what it leaves
// of a HyperNode is kept for the jobs of the queue that come later, also when
// it leaves nothing. A HyperNode without nodes is not shown to the filter.
func (v *nodeView) verifyNodes(hyperNode string) []*api.NodeInfo {
	nodes := v.allNodes(hyperNode)
	if len(nodes) == 0 || v.queue == nil {
		return nodes
	}
	key := queueNodeCacheKey{queueID: v.queue.UID, hyperNode: hyperNode}
	if cached, found := v.alloc.queueNodes[key]; found {
		return cached
	}
	nodes = v.ssn.QueueNodeFilterFn(v.queue, nodes)
	v.alloc.queueNodes[key] = nodes
	return nodes
}
