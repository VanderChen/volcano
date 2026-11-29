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
	"maps"
	"math"
	"slices"
	"strings"

	v1 "k8s.io/api/core/v1"

	"volcano.sh/volcano/pkg/scheduler/api"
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
