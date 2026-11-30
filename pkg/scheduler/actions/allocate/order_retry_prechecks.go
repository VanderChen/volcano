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
	"cmp"
	"math"
	"slices"
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/metrics"
)

// This file holds the checks that keep a candidate HyperNode out of the retry
// with other orders of the subJobs (see order_retry.go), because no trial in
// it can place the job, or because a trial in it would repeat one that was
// made already:
//
//   - A candidate with the same usable nodes as one before it, which is a
//     narrower one, is not tried again: its trials would place the subJobs on
//     the nodes that the trials in the narrower candidate had.
//   - The capacity: the usable nodes of the candidate have less of a resource
//     free than the tasks that must be placed request in all.
//   - The count: a subJob that must fit a HyperNode of a tier has to be placed
//     in one HyperNode of that tier as a whole. The HyperNodes of the tier
//     inside the candidate have room, by what they have free in all, for fewer
//     subJobs of a size than the job has subJobs of at least that size that
//     must fit the tier.
//
// The capacity and the count look at the free resources of the nodes only: no
// plugin is asked. That a candidate fails one of them tells that no order
// places the job in it. That it passes tells nothing.
//
// They are made only for a job that cannot become ready unless tasks of each
// of its subJobs are placed (see needsEverySubJob). A job that is ready with
// fewer may leave out the subJobs the candidate has no room for.

const (
	// orderRetrySameNodes: a candidate before this one has the same usable
	// nodes.
	orderRetrySameNodes = metrics.SubJobOrderRetrySameNodes
	// orderRetryCapacity: the usable nodes have less free than the tasks that
	// must be placed request.
	orderRetryCapacity = metrics.SubJobOrderRetryCapacity
	// orderRetryCount: the HyperNodes of a tier have room for fewer subJobs
	// than must fit one of them.
	orderRetryCount = metrics.SubJobOrderRetryCount
)

// retryUnit is a subJob as the checks see it.
type retryUnit struct {
	subJob *api.SubJobInfo
	// need is, by resource, a lower bound of what the tasks of the subJob
	// that must be placed take from the nodes.
	need map[v1.ResourceName]float64
}

// retryPrechecks are the checks for the candidates of one job.
type retryPrechecks struct {
	ssn  *framework.Session
	view *nodeView
	// units are the subJobs of the worksheet, and need is what they need in
	// all, by resource. noBound tells that no bound is known of what must be
	// placed, so only the usable nodes of the candidates are compared.
	units   []retryUnit
	need    map[v1.ResourceName]float64
	noBound bool
	// nominated are the HyperNodes that subJobs of the worksheet are
	// nominated to and are placed in wherever the candidate is: neither the
	// job nor the subJob must fit a HyperNode (see
	// nominationSatisfiesHyperNodeConstraints). Their tasks are placed on
	// the nodes they were nominated to, which can be outside the candidate.
	nominated []string
	// seen are the usable nodes of the candidates that were looked at.
	seen sets.Set[string]
}

// newRetryPrechecks returns the checks for a job that cannot become ready
// unless tasks of each subJob of the queue are placed. A job that needs each
// of its tasks needs every task of the worksheet placed. Otherwise a subJob
// needs as many tasks placed as make it ready or pipelined, which are taken
// to be those that request least of each resource.
func (alloc *Action) newRetryPrechecks(job *api.JobInfo, jobWorksheet *JobWorksheet, queue []*api.SubJobInfo) *retryPrechecks {
	needsEveryTask := int(job.MinAvailable) >= len(job.Tasks)
	checks := &retryPrechecks{
		ssn:  alloc.session,
		view: alloc.nodeViewFor(job.UID),
		need: make(map[v1.ResourceName]float64),
		seen: sets.New[string](),
	}
	fitsAHyperNode := job.ContainsHardTopology() || job.ContainsHardPodGroupAntiAffinity()
	for _, subJob := range queue {
		worksheet := jobWorksheet.subJobWorksheets[subJob.UID]
		if worksheet == nil {
			continue
		}
		if hard, _ := subJob.IsHardTopologyMode(); subJob.NominatedHyperNode != "" && !fitsAHyperNode && !hard {
			checks.nominated = append(checks.nominated, subJob.NominatedHyperNode)
		}
		requests := make(map[v1.ResourceName][]float64)
		tasks := 0
		for item := range worksheet.tasks.All() {
			task := item.(*api.TaskInfo)
			// A trial may ask for the gate of a task to be opened instead of
			// placing it: what it takes from the nodes is not known.
			if task.SchGated {
				checks.noBound = true
				return checks
			}
			tasks++
			for _, name := range task.Resreq.ResourceNames() {
				requests[name] = append(requests[name], task.Resreq.Get(name))
			}
		}
		needed := tasks
		if !needsEveryTask {
			needed = min(tasks, alloc.session.SubJobPlacementLowerBound(job, subJob))
		}
		unit := retryUnit{subJob: subJob, need: make(map[v1.ResourceName]float64, len(requests))}
		for name, values := range requests {
			// The tasks that do not request the resource come first.
			slices.Sort(values)
			without := tasks - len(values)
			for _, value := range values[:max(0, needed-without)] {
				unit.need[name] += value
			}
			checks.need[name] += unit.need[name]
		}
		checks.units = append(checks.units, unit)
	}
	return checks
}

// skip tells why the candidate is not tried again, or returns "" when the
// checks do not keep it out of the retry. Without checks no candidate is kept
// out.
func (c *retryPrechecks) skip(candidate *api.HyperNodeInfo) string {
	if c == nil {
		return ""
	}
	nodes := c.view.verifyNodes(candidate.Name)
	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, node.Name)
	}
	slices.Sort(names)
	key := strings.Join(names, ",")
	if c.seen.Has(key) {
		return orderRetrySameNodes
	}
	c.seen.Insert(key)
	if c.noBound {
		return ""
	}
	// What a subJob takes outside the candidate is not short in it: with a
	// subJob that can be placed, by its nomination, on a node that is not
	// among these, what must be placed on them is not known.
	usable := sets.New(names...)
	for _, hyperNode := range c.nominated {
		for _, node := range c.view.rankNodes(hyperNode) {
			if !usable.Has(node.Name) {
				return ""
			}
		}
	}

	free := freeResources(nodes)
	for name, need := range c.need {
		if need > 0 && free.holds(name, need) < 1 {
			return orderRetryCapacity
		}
	}
	if !c.holdsEverySubJob(candidate) {
		return orderRetryCount
	}
	return ""
}

// freeOfNodes is what nodes have free in all.
type freeOfNodes struct {
	// amounts holds the resources by name. A resource that is not among them
	// is not free on any of the nodes.
	amounts map[v1.ResourceName]float64
	// uncounted are the resources of which a node has too much to count (see
	// maxCountable): they are not known to be short.
	uncounted sets.Set[v1.ResourceName]
}

// freeResources returns what the nodes have free in all: idle or being
// released, and not waited for by a task. A node that holds more than it has
// room for has nothing free.
func freeResources(nodes []*api.NodeInfo) freeOfNodes {
	free := freeOfNodes{amounts: make(map[v1.ResourceName]float64), uncounted: sets.New[v1.ResourceName]()}
	for _, node := range nodes {
		futureIdle := node.FutureIdle()
		for _, name := range futureIdle.ResourceNames() {
			if node.Idle.Get(name)+node.Releasing.Get(name) >= maxCountable {
				free.uncounted.Insert(name)
				continue
			}
			free.amounts[name] += futureIdle.Get(name)
		}
	}
	for name, amount := range free.amounts {
		if amount >= maxCountable {
			free.uncounted.Insert(name)
		}
	}
	return free
}

// holds tells how often the amount of the resource goes into what is free of
// it. It is infinite for a resource that is not counted.
func (f freeOfNodes) holds(name v1.ResourceName, amount float64) float64 {
	if f.uncounted.Has(name) {
		return math.Inf(1)
	}
	return math.Floor((f.amounts[name] + fitMargin) / amount)
}

// holdsEverySubJob tells whether, for every tier limit of the subJobs, every
// resource and every amount of it, the HyperNodes of that tier inside the
// candidate have room for as many subJobs that need at least that amount as
// the job has with that limit or a narrower one. A subJob is placed in one of
// these HyperNodes as a whole, so a HyperNode has room for as many subJobs of
// an amount as the amount goes into what it has free.
func (c *retryPrechecks) holdsEverySubJob(candidate *api.HyperNodeInfo) bool {
	limits := sets.New[int]()
	for _, unit := range c.units {
		limits.Insert(tierLimit(unit.subJob, candidate))
	}
	for limit := range limits {
		var free []freeOfNodes
		for _, hyperNode := range c.hyperNodesOfTier(candidate, limit, nil) {
			free = append(free, freeResources(c.view.verifyNodes(hyperNode)))
		}
		for name := range c.need {
			// amounts are what the subJobs with this limit or a narrower one
			// need of the resource, from the largest amount down.
			var amounts []float64
			for _, unit := range c.units {
				if need := unit.need[name]; need > 0 && tierLimit(unit.subJob, candidate) <= limit {
					amounts = append(amounts, need)
				}
			}
			slices.SortFunc(amounts, func(l, r float64) int { return cmp.Compare(r, l) })
			for i, amount := range amounts {
				if i+1 < len(amounts) && amounts[i+1] == amount {
					continue
				}
				// i+1 subJobs need at least this amount.
				room := 0.0
				for _, hyperNode := range free {
					room += hyperNode.holds(name, amount)
				}
				if float64(i+1) > room {
					return false
				}
			}
		}
	}
	return true
}

// hyperNodesOfTier adds to hyperNodes the HyperNodes inside the given one that
// a subJob with the tier limit can be placed in as a whole and that are in no
// other such HyperNode: the HyperNode itself when its tier is within the
// limit, or else those of its children.
func (c *retryPrechecks) hyperNodesOfTier(hyperNode *api.HyperNodeInfo, limit int, hyperNodes []string) []string {
	if hyperNode.Tier() <= limit {
		return append(hyperNodes, hyperNode.Name)
	}
	for child := range hyperNode.Children {
		if info, found := c.ssn.HyperNodes[child]; found {
			hyperNodes = c.hyperNodesOfTier(info, limit, hyperNodes)
		}
	}
	return hyperNodes
}
