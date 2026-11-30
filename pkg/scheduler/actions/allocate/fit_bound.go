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
	"math"
	"slices"
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/util/resourcefit"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
)

// This file holds the fit bound: an upper bound of the number of pending tasks
// that the resources of a set of nodes can hold. A unit that needs more tasks
// placed than the bound of a HyperNode cannot be placed in it, which is known
// without trying.
//
// The bound counts, node by node, how many tasks of one size the resource
// check of the predicate lets onto the node, and adds the counts up. For tasks
// of one size it is the number that check allows. Beyond that it is not exact:
// every size is counted as if it had the nodes to itself, no other predicate is
// looked at, and a resource a node has too much of to count is not counted on
// that node. All of these make the bound larger, never smaller.

const (
	// fitMargin is by how much a request may exceed what a node has free of a
	// resource and still count as fitting. The resource check of the predicate
	// allows 0.1. Requests and free resources are whole numbers of
	// milli-units or bytes, for which every margin below one decides the
	// same.
	fitMargin = 0.5
	// maxCountable is the amount of a resource from which on a float does not
	// hold every whole number. The check of the predicate then works with
	// rounded amounts, and how many tasks it lets onto a node cannot be told
	// by counting. Scalar resources are held in thousandths, so a resource
	// that is counted in bytes gets there at about 8Ti.
	maxCountable = 1 << 53
	// maxTaskSizes is how many sizes of tasks a fitDemand tells apart.
	maxTaskSizes = 16
)

// fitDemand returns what the tasks of the worksheet ask of nodes.
func (w *SubJobWorksheet) fitDemand() *fitDemand {
	if w.demand == nil || w.demand.tasks != w.tasks.Len() {
		demand := &fitDemand{}
		for item := range w.tasks.All() {
			demand.add(item.(*api.TaskInfo))
		}
		w.demand = demand
	}
	return w.demand
}

// ruledOutByResources tells whether the resources of the nodes of the HyperNode
// cannot hold the tasks that have to be placed for the subJob to become ready
// or pipelined, so that trying to place the subJob there cannot work. For such
// a HyperNode it leaves the reason why the subJob does not fit, with the task
// a trial handles first, and notes the tasks for the unschedulable job cache.
//
// It tells so only of a HyperNode of the network topology, not of the cluster
// as a whole. It also leaves to the trial:
//   - a HyperNode without nodes;
//   - tasks that have no fit bound;
//   - nodes that hold every pending task while more tasks are needed: the
//     resources are not what the subJob lacks.
func (alloc *Action) ruledOutByResources(job *api.JobInfo, subJob *api.SubJobInfo, worksheet *SubJobWorksheet, hyperNode *api.HyperNodeInfo) bool {
	ssn := alloc.session
	if hyperNode.Name == framework.ClusterTopHyperNode {
		return false
	}
	nodes := alloc.nodeViewFor(job.UID).rankNodes(hyperNode.Name)
	demand := worksheet.fitDemand()
	if len(nodes) == 0 || demand.noBound {
		return false
	}

	needed := ssn.SubJobPlacementLowerBound(job, subJob)
	placeable, short := demand.fit(nodes, needed)
	if len(short) == 0 {
		return false
	}

	first := worksheet.tasks.Clone().Pop().(*api.TaskInfo)
	fitErrors := api.NewFitErrors()
	message := fitBoundMessage(hyperNode.Name, placeable, needed, short)
	fitErrors.SetError(message)
	job.NodesFitErrors[first.UID] = fitErrors
	alloc.decisions.noteLeftOut(job.UID, message)

	if ssn.RejectionTrackingEnabled() {
		alloc.leftOut.byFitBound = noteTasks(alloc.leftOut.byFitBound, worksheet.taskIDs())
	}

	klog.V(3).InfoS("Leave out hyperNode whose resources cannot hold the tasks the subJob needs", "job", job.UID,
		"subJob", subJob.UID, "hyperNode", hyperNode.Name, "placeable", placeable, "needed", needed, "shortResources", short)
	return true
}

// leftOutTasks are, while a job is searched, the tasks of the units for which
// a candidate HyperNode was left out without a trial. A HyperNode that is left
// out records no rejection for the unschedulable job cache at once: it was
// left out for the number of tasks the unit needed at that moment, and once
// the job is placed in another HyperNode the tasks that remain need fewer, so
// a rejection that names them would keep them from being looked at. The tasks
// become a rejection when the search ends without placing the job; a job that
// is placed is not recorded.
type leftOutTasks struct {
	// byFitBound are the tasks of the units the fit bound left a HyperNode
	// out for.
	byFitBound sets.Set[api.TaskID]
	// byMinResource are the tasks of the units for which the check of the
	// total resources removed a HyperNode from the search. They are noted only
	// with the fit bound, or with the queueNodeFilter option for a job whose
	// HyperNodes it narrowed. The tasks of a job are among them as well when
	// the free resources of a HyperNode kept it out of the retry with other
	// orders of the subJobs (see noteLeftOutOfRetry).
	byMinResource sets.Set[api.TaskID]
	// unexplained tells that a trial placed no task and left no rejection:
	// something the unschedulable job cache is not told keeps the job from
	// being placed.
	unexplained bool
}

// noteTrial notes a trial that placed no task of the subJob and left no
// rejection. A HyperNode that was left out was not tried.
func (alloc *Action) noteTrial(trial subJobTrial) {
	tried := trial.worksheet != nil
	if tried && len(trial.rejections) == 0 && (trial.statement == nil || len(trial.statement.Operations()) == 0) {
		alloc.leftOut.unexplained = true
	}
}

// placedWithLeftOut keeps a job that is placed out of the unschedulable job
// cache for this session when a HyperNode was left out for it. What the trials
// recorded for the tasks that remain names the nodes that were tried, so a
// release in the HyperNode that was left out would not wake the job, and a
// rejection that names the tasks and no node would be about the number of
// tasks the job needed before it was placed.
func (alloc *Action) placedWithLeftOut(job *api.JobInfo) {
	if alloc.leftOut.byFitBound.Len() > 0 {
		alloc.session.MarkJobUncacheable(job.UID)
	}
}

// noteTasks adds the tasks to the set, which need not exist yet, and returns it.
func noteTasks(noted sets.Set[api.TaskID], tasks []api.TaskID) sets.Set[api.TaskID] {
	if noted == nil {
		noted = sets.New[api.TaskID]()
	}
	return noted.Insert(tasks...)
}

// noteLeftOutByMinResource notes, for the unschedulable job cache, the tasks of
// a unit when the check of the total resources removed candidate HyperNodes
// from its search.
//
// It notes them with the fit bound, and with the queueNodeFilter option for a
// job of which fewer nodes of a HyperNode count than the HyperNode has. With
// that option the check counts the nodes the queue can use, so it removes a
// HyperNode whose free resources are on other nodes. Without the option such
// a HyperNode is tried, and the trial records the nodes of it that the queue
// can use; the job would no longer be looked at again when resources are
// released on them.
//
// Otherwise it notes nothing, and the check leaves no trace in the cache, as
// before: the option changes nothing for a job whose queue can use every node.
func (alloc *Action) noteLeftOutByMinResource(stats *api.HyperNodeMinResourceFilterStats, tasks func() []api.TaskID) {
	narrowed := alloc.options.queueNodeFilter && alloc.view != nil && alloc.view.narrowed
	if !alloc.options.fitBound && !narrowed {
		return
	}
	if !alloc.session.RejectionTrackingEnabled() || stats == nil || len(stats.ExcludedByReason) == 0 {
		return
	}
	alloc.leftOut.byMinResource = noteTasks(alloc.leftOut.byMinResource, tasks())
}

// withLeftOut completes the rejections of a job that was not placed with the
// HyperNodes that were left out without a trial: a rejection by the resources
// that names the tasks and no node, because a release of the resources on any
// node can make the tasks fit.
//
// The HyperNodes the fit bound left out make a record of their own, unless a
// trial placed no task and left no rejection: the job then waits for something
// the cache is not told, and is not recorded, as without the fit bound. The
// HyperNodes the check of the total resources removed only complete a record:
// without one the job is not recorded, as before. That rejection would be the
// only reason to look at the job again, while other HyperNodes may have been
// removed for reasons the cache does not know.
func (alloc *Action) withLeftOut(rejections []unschedulable.Rejection) []unschedulable.Rejection {
	left := alloc.leftOut
	if len(rejections) == 0 && (left.byFitBound.Len() == 0 || left.unexplained) {
		return rejections
	}
	tasks := left.byFitBound.Union(left.byMinResource)
	if tasks.Len() == 0 {
		return rejections
	}
	return append(rejections, unschedulable.Rejection{
		Plugin: resourcefit.ProviderName, Source: unschedulable.RejectionPredicate, Tasks: sets.List(tasks),
	})
}

// taskIDs returns the tasks of the worksheet.
func (w *SubJobWorksheet) taskIDs() []api.TaskID {
	tasks := make([]api.TaskID, 0, w.tasks.Len())
	for item := range w.tasks.All() {
		tasks = append(tasks, item.(*api.TaskInfo).UID)
	}
	return tasks
}

// fitBoundMessage is the reason why a subJob is not tried in a HyperNode whose
// resources hold at most placeable of the needed tasks.
func fitBoundMessage(hyperNode string, placeable, needed int, short []string) string {
	reasons := make([]string, 0, len(short))
	for _, resource := range short {
		reasons = append(reasons, api.WrapInsufficientResourceReason([]string{resource}))
	}
	return fmt.Sprintf("In hyperNode %s: resources fit at most %d of %d required pods: %s.",
		hyperNode, placeable, needed, strings.Join(reasons, ", "))
}

// sizeResource is a resource the predicate checks for a task.
type sizeResource struct {
	name v1.ResourceName
	// first is what a node must have free of the resource to take the task:
	// the request of the task including its init containers.
	first float64
	// step is what the task takes from what the node has free of the
	// resource once it is placed.
	step float64
}

// taskSize is a number of pending tasks that ask a node for the same.
type taskSize struct {
	// admitted and occupied are the requests the resources are taken from.
	admitted, occupied *api.Resource
	// resources are CPU, memory and the scalar resources the tasks request,
	// the latter by name.
	resources []sizeResource
	tasks     int
}

// fitDemand is what pending tasks ask of nodes, by size.
type fitDemand struct {
	sizes []taskSize
	// tasks is the number of tasks that were counted.
	tasks int
	// noBound tells that the tasks have no fit bound: one of them is behind a
	// scheduling gate, which a trial may ask to be released, or they come in
	// more sizes than maxTaskSizes.
	noBound bool
}

// add counts a task.
func (d *fitDemand) add(task *api.TaskInfo) {
	d.tasks++
	if d.noBound {
		return
	}
	if task.SchGated {
		d.noBound = true
		return
	}
	for i := range d.sizes {
		size := &d.sizes[i]
		if sameResources(size.admitted, task.InitResreq) && sameResources(size.occupied, task.Resreq) {
			size.tasks++
			return
		}
	}
	if len(d.sizes) == maxTaskSizes {
		d.noBound = true
		return
	}

	size := taskSize{admitted: task.InitResreq, occupied: task.Resreq, tasks: 1}
	size.resources = append(size.resources,
		sizeResource{name: v1.ResourceCPU, first: task.InitResreq.MilliCPU, step: task.Resreq.MilliCPU},
		sizeResource{name: v1.ResourceMemory, first: task.InitResreq.Memory, step: task.Resreq.Memory})
	for _, name := range slices.Sorted(maps.Keys(task.InitResreq.ScalarResources)) {
		size.resources = append(size.resources,
			sizeResource{name: name, first: task.InitResreq.ScalarResources[name], step: task.Resreq.ScalarResources[name]})
	}
	d.sizes = append(d.sizes, size)
}

func sameResources(l, r *api.Resource) bool {
	return l == r || l.MilliCPU == r.MilliCPU && l.Memory == r.Memory && maps.Equal(l.ScalarResources, r.ScalarResources)
}

// fit returns an upper bound of the number of tasks of the demand that the
// nodes can hold by their resources and, when that is neither the needed number
// nor all tasks, the resources that keep the nodes from holding more. Counting
// stops when the needed number is reached, so the bound is exact only below it.
//
// The resources are named CPU and memory first and the others by name. They
// are the resources that are short on their own: counting only one of them,
// the nodes hold fewer tasks than needed. When no resource is short on its
// own, the tasks do not fit because the resources are free on different nodes,
// and the resources are named that limit a node for a size of which the nodes
// do not hold every task.
func (d *fitDemand) fit(nodes []*api.NodeInfo, needed int) (placeable int, short []string) {
	// counts follow the resources of the sizes, size after size.
	type count struct {
		// onNode is how many tasks the node at hand takes, alone how many the
		// nodes so far hold, when the resource is the only one that counts.
		onNode, alone int
		// limiting tells that the resource is what kept a node from taking
		// more tasks of the size.
		limiting bool
	}
	resources := 0
	for i := range d.sizes {
		resources += len(d.sizes[i].resources)
	}
	counts := make([]count, resources)
	held := make([]int, len(d.sizes))

	for _, node := range nodes {
		free := node.FutureIdle()
		offset := 0
		for i := range d.sizes {
			size := &d.sizes[i]
			ofSize := counts[offset : offset+len(size.resources)]
			offset += len(size.resources)

			copies := size.tasks
			for r, resource := range size.resources {
				// The amounts the check works with stay below what the node
				// has idle and being released.
				ofSize[r].onNode = size.tasks
				if node.Idle.Get(resource.name)+node.Releasing.Get(resource.name) < maxCountable {
					ofSize[r].onNode = copiesByResource(resource.first, resource.step, free.Get(resource.name), size.tasks)
				}
				copies = min(copies, ofSize[r].onNode)
			}
			for r := range ofSize {
				ofSize[r].alone = min(ofSize[r].alone+ofSize[r].onNode, size.tasks)
				if ofSize[r].onNode == copies {
					ofSize[r].limiting = true
				}
			}
			copies = min(copies, size.tasks-held[i])
			held[i] += copies
			placeable += copies
		}
		if placeable >= needed {
			return placeable, nil
		}
	}
	// More tasks than the demand has cannot be asked of the resources.
	needed = min(needed, d.tasks)
	if placeable >= needed {
		return placeable, nil
	}

	var alone, limiting []string
	offset := 0
	for i := range d.sizes {
		for r, resource := range d.sizes[i].resources {
			name := string(resource.name)
			if counts[offset+r].limiting && held[i] < d.sizes[i].tasks && !slices.Contains(limiting, name) {
				limiting = append(limiting, name)
			}
			if slices.Contains(alone, name) {
				continue
			}
			// The sizes that do not request the resource fit as far as it goes.
			byResource := 0
			other := 0
			for j := range d.sizes {
				at := slices.IndexFunc(d.sizes[j].resources, func(r sizeResource) bool { return r.name == resource.name })
				if at < 0 {
					byResource += d.sizes[j].tasks
				} else {
					byResource += counts[other+at].alone
				}
				other += len(d.sizes[j].resources)
			}
			if byResource < needed {
				alone = append(alone, name)
			}
		}
		offset += len(d.sizes[i].resources)
	}
	short = alone
	if len(short) == 0 {
		short = limiting
	}
	slices.SortFunc(short, func(l, r string) int {
		return strings.Compare(resourceOrder(l), resourceOrder(r))
	})
	return placeable, short
}

// resourceOrder returns a key that sorts CPU first, memory second and the
// other resources by name.
func resourceOrder(name string) string {
	switch v1.ResourceName(name) {
	case v1.ResourceCPU:
		return "0"
	case v1.ResourceMemory:
		return "1"
	}
	return "2" + name
}

// copiesByResource returns how many tasks a node takes one after the other as
// far as one resource goes, at most limit. The node takes a task while first
// fits what it has available of the resource, and has step less of it
// available afterwards. The count is exact for whole numbers below
// maxCountable.
func copiesByResource(first, step, available float64, limit int) int {
	if first-available >= fitMargin {
		return 0
	}
	if step <= 0 {
		return limit
	}
	// The task after n placed ones fits while first <= available-n*step.
	copies := math.Floor(max(available-first, 0)/step) + 1
	if copies >= float64(limit) {
		return limit
	}
	return int(copies)
}
