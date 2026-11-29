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
	"slices"
	"strings"

	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
)

// queueNodeFilterReason names the node filter of the queue where the nodes it
// leaves out are reported.
const queueNodeFilterReason = "queueNodeFilter"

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
// Both leave out the nodes that the job node filters of the plugins remove for
// the job. They differ by the node filter of the queue, which narrows the nodes
// of a trial and is not looked at before.
//
// A view returns the slices it reads as they are whenever nothing is removed
// from them. They belong to the session and must not be modified.
type nodeView struct {
	alloc *Action
	ssn   *framework.Session
	job   api.JobID
	// jobInfo and queue are the job and its queue. They are nil when the job
	// is not in the session: no filter then narrows the nodes.
	jobInfo *api.JobInfo
	queue   *api.QueueInfo
	// filtered tells whether a plugin narrows the nodes of jobs.
	filtered bool
	// asked tells that the job node filters were asked, and leftOut holds the
	// nodes they left out for the job, by name, each with the reason. The
	// filters are asked once in a search, about all nodes of the session:
	// what they answer about a node must not change while the job is tried in
	// one HyperNode after the other, and working it out can be costly.
	asked   bool
	leftOut map[string]string
	// narrowed tells that the search asked about a HyperNode of which the job
	// cannot use every node.
	narrowed bool
	// usable keeps, by HyperNode, the nodes of it that the job can use, and
	// usableInQueue those of them that the queue can use.
	usable        map[string]usableNodes
	usableInQueue map[string][]*api.NodeInfo
}

// usableNodes are the nodes of a HyperNode a job can use, with the reasons of
// the job node filters that left nodes out.
type usableNodes struct {
	nodes   []*api.NodeInfo
	reasons []string
}

func (alloc *Action) newNodeView(job api.JobID) *nodeView {
	view := &nodeView{alloc: alloc, ssn: alloc.session, job: job}
	if jobInfo, found := view.ssn.Jobs[job]; found && jobInfo != nil {
		view.jobInfo = jobInfo
		view.queue = view.ssn.Queues[jobInfo.Queue]
		view.filtered = view.ssn.JobNodeFilterEnabled()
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

// usableOf returns the nodes of the HyperNode that the job can use and the
// reasons of the job node filters that left nodes out.
func (v *nodeView) usableOf(hyperNode string) usableNodes {
	nodes := v.allNodes(hyperNode)
	if !v.filtered || len(nodes) == 0 {
		return usableNodes{nodes: nodes}
	}
	if kept, found := v.usable[hyperNode]; found {
		return kept
	}
	kept := v.withoutLeftOut(nodes)
	if v.usable == nil {
		v.usable = make(map[string]usableNodes)
	}
	v.usable[hyperNode] = kept
	return kept
}

// jobLeftOut returns the nodes that the job node filters leave out for the
// job, by name, each with the reason of the filter that left it out. The
// filters are asked when the search first needs their answer, about the nodes
// of the session, which hold the nodes of every HyperNode.
func (v *nodeView) jobLeftOut() map[string]string {
	if !v.asked {
		v.asked = true
		_, v.leftOut = v.ssn.JobNodeFilterFn(v.jobInfo, v.ssn.NodeList)
	}
	return v.leftOut
}

// withoutLeftOut returns, of the nodes, those that the job can use, and the
// reasons for which the job node filters left others out. The nodes are
// returned as they were given when none of them is left out.
//
// A job that is kept off nodes is kept out of the unschedulable job cache. The
// rejections that a search records name the nodes that were tried, and nothing
// in them tells that the job could be placed once the rule that keeps it off
// the other nodes no longer applies to them.
func (v *nodeView) withoutLeftOut(nodes []*api.NodeInfo) usableNodes {
	leftOut := v.jobLeftOut()
	if len(leftOut) == 0 {
		return usableNodes{nodes: nodes}
	}
	// kept holds the nodes that are kept, from the first node that is left out
	// on. Until then the nodes are kept as they were given.
	var kept []*api.NodeInfo
	var reasons []string
	for i, node := range nodes {
		reason, out := leftOut[node.Name]
		switch {
		case !out && reasons != nil:
			kept = append(kept, node)
		case out && reasons == nil:
			kept = append(make([]*api.NodeInfo, 0, len(nodes)-1), nodes[:i]...)
			reasons = []string{reason}
		case out && !slices.Contains(reasons, reason):
			reasons = append(reasons, reason)
		}
	}
	if reasons == nil {
		return usableNodes{nodes: nodes}
	}
	// The order of the nodes changes from session to session, and the reasons
	// are reported.
	slices.Sort(reasons)
	v.narrowed = true
	v.ssn.MarkJobUncacheable(v.job)
	return usableNodes{nodes: kept, reasons: reasons}
}

// whyNotUsed returns the reason for which a trial in a HyperNode does not use
// one of its nodes: the job node filter that left the node out, or the node
// filter of the queue.
func (v *nodeView) whyNotUsed(node string) string {
	if v.filtered {
		if reason, out := v.jobLeftOut()[node]; out {
			return reason
		}
	}
	return queueNodeFilterReason
}

// rankNodes returns the nodes of the HyperNode that count when it is compared
// with other HyperNodes before a trial.
func (v *nodeView) rankNodes(hyperNode string) []*api.NodeInfo {
	return v.usableOf(hyperNode).nodes
}

// leftOutOf tells whether the job can use fewer nodes than the HyperNode has,
// and for which reasons. excluded tells whether it can use none of them.
func (v *nodeView) leftOutOf(hyperNode string) (reason string, excluded, leftOut bool) {
	usable := v.usableOf(hyperNode)
	if len(usable.reasons) == 0 {
		return "", false, false
	}
	return strings.Join(usable.reasons, " and "), len(usable.nodes) == 0, true
}

// partlyUsable tells whether the job can use some, and not all, of the nodes
// of the HyperNode.
func (v *nodeView) partlyUsable(hyperNode string) bool {
	_, excluded, leftOut := v.leftOutOf(hyperNode)
	return leftOut && !excluded
}

// verifyNodes returns the nodes of the HyperNode that a trial places tasks on.
//
// The node filter of a queue is the same for a whole session, so what it leaves
// of a HyperNode is kept for the jobs of the queue that come later, also when
// it leaves nothing. A HyperNode without nodes is not shown to the filter.
func (v *nodeView) verifyNodes(hyperNode string) []*api.NodeInfo {
	nodes := v.allNodes(hyperNode)
	if len(nodes) == 0 || v.queue == nil {
		return v.rankNodes(hyperNode)
	}
	key := queueNodeCacheKey{queueID: v.queue.UID, hyperNode: hyperNode}
	inQueue, found := v.alloc.queueNodes[key]
	if !found {
		inQueue = v.ssn.QueueNodeFilterFn(v.queue, nodes)
		v.alloc.queueNodes[key] = inQueue
	}
	if !v.filtered || len(inQueue) == 0 {
		return inQueue
	}
	if len(inQueue) == len(nodes) {
		// The queue can use every node, so the nodes of a trial are the nodes
		// the job can use.
		return v.rankNodes(hyperNode)
	}
	if kept, found := v.usableInQueue[hyperNode]; found {
		return kept
	}
	kept := v.withoutLeftOut(inQueue).nodes
	if v.usableInQueue == nil {
		v.usableInQueue = make(map[string][]*api.NodeInfo)
	}
	v.usableInQueue[hyperNode] = kept
	return kept
}

// withoutExcludedHyperNodes removes from the gradients of a unit of the job the
// HyperNodes in which the job can use no node, and notes them, and those in
// which it can use some of the nodes, in the stats of the gradients, which it
// returns. A HyperNode without usable nodes is not tried: a trial would find no
// node in it and report nothing about why.
//
// Nothing is removed, and the gradients and stats are returned as they are,
// when no plugin narrows the nodes of jobs.
func (v *nodeView) withoutExcludedHyperNodes(
	gradients [][]*api.HyperNodeInfo,
	stats *api.HyperNodeGradientStats,
) ([][]*api.HyperNodeInfo, *api.HyperNodeGradientStats) {
	if !v.filtered {
		return gradients, stats
	}
	var nodeFilter *api.HyperNodeNodeFilterStats
	for _, layer := range gradients {
		for _, hyperNode := range layer {
			reason, excluded, leftOut := v.leftOutOf(hyperNode.Name)
			if !leftOut {
				continue
			}
			if nodeFilter == nil {
				nodeFilter = api.NewHyperNodeNodeFilterStats()
			}
			if excluded {
				nodeFilter.Exclude(hyperNode.Name, hyperNode.Tier(), reason)
			} else {
				nodeFilter.ExcludePartly(hyperNode.Tier(), reason)
			}
		}
	}
	if nodeFilter == nil {
		return gradients, stats
	}

	filtered := make([][]*api.HyperNodeInfo, 0, len(gradients))
	for _, layer := range gradients {
		survivors := make([]*api.HyperNodeInfo, 0, len(layer))
		for _, hyperNode := range layer {
			if _, excluded := nodeFilter.ExcludedByReason[hyperNode.Name]; excluded {
				continue
			}
			nodeFilter.FinalByTier[hyperNode.Tier()]++
			survivors = append(survivors, hyperNode)
		}
		if len(survivors) > 0 {
			filtered = append(filtered, survivors)
		}
	}
	if len(nodeFilter.ExcludedByReason) > 0 {
		klog.V(4).InfoS("Leave out hyperNodes in which the job can use no node", "job", v.job, "excluded", nodeFilter.ExcludedByReason)
	}

	// Without stats no plugin offered gradients. The HyperNodes of the unit are
	// then reported for the sake of those the job cannot use as a whole.
	if stats == nil {
		stats = &api.HyperNodeGradientStats{PluginEligibleByTier: map[string]map[int]int{}, IntersectedByTier: map[int]int{}}
		for _, layer := range gradients {
			for _, hyperNode := range layer {
				stats.IntersectedByTier[hyperNode.Tier()]++
			}
		}
	}
	stats.NodeFilter = nodeFilter
	return filtered, stats
}
