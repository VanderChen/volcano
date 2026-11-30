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
	"sort"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/metrics"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// This file holds the retry with other orders of the subJobs.
//
// A job with SubGroup policy is placed subJob by subJob, in the order of its
// worksheet. A subJob that is handled early can take the only place a later
// one can use: the search then finds no HyperNode for the job, although the
// job fits with the later subJob first. The search never tries another order.
//
// The retry runs only after the search found no HyperNode for the job, so a
// job the search places is placed as without it. It goes through the candidates
// in which a trial of the search placed subJobs and then could not place
// others, which are blocked, from the first layer to the last, each to its end.
// In a candidate it keeps a set of promoted subJobs that only grows:
//
//   - The blocked subJobs of the last trial join the set. The next order has
//     the promoted subJobs first and the others after them in the order of the
//     worksheet. Among the promoted subJobs, one with a narrower tier limit in
//     the candidate comes first, and of two with the same limit the one that
//     was blocked last.
//   - A kind of subJobs that has promoted members and has another member
//     blocked needs more of its members first than these: its promoted
//     members are made twice as many as they were, with members from the back
//     of the worksheet (see order_retry_kinds.go for the kinds).
//   - A promoted subJob that is blocked again was not as free as its tier
//     limit told. Unless every promoted subJob before it is of its kind, the
//     promoted subJobs that were blocked in that trial move to the front: from
//     then on they are ordered as if they had the narrowest limit of the set.
//   - The job is tried in that order. The first trial that works is kept.
//
// A candidate can be kept out of the retry by what its nodes have free, or
// because a candidate before it has the same usable nodes (see
// order_retry_prechecks.go). The retry in a candidate that is tried again ends
// in one of five ways, of which the first one that applies is reported: a
// trial works; the first subJob of an order cannot be placed although the
// trial placed nothing before it, for a job that needs every subJob; a trial
// fails without a blocked subJob; a promoted subJob is blocked again and
// cannot move further to the front; as many steps were made as it takes at
// most until every subJob is promoted. Every new order is a step.
// An order that differs from one that was tried in the candidate only in
// which subJobs of a kind come first is not tried: the step is made with what
// that trial found, for the subJobs in the same places, which is not in every
// case what a trial would find (see order_retry_kinds.go). The trial of the
// search counts as the trial in the order of the worksheet when it handled the
// subJobs as a trial in that order does (see trialSubJobs.push). The retry in a
// candidate can so end without a trial, and it makes none for a job whose
// subJobs are all of one kind.
//
// A retry that places the job nowhere leaves the job as the search left it.

const (
	// orderRetrySucceeded: a trial in another order placed the job.
	orderRetrySucceeded = metrics.SubJobOrderRetrySucceeded
	// orderRetryFrontUnplaced: the first subJob of an order could not be placed
	// in the candidate, in which the trial had placed nothing, and the job
	// needs every subJob.
	orderRetryFrontUnplaced = metrics.SubJobOrderRetryFrontUnplaced
	// orderRetryNothingBlocked: a trial failed and no subJob was blocked in it.
	orderRetryNothingBlocked = metrics.SubJobOrderRetryNothingBlocked
	// orderRetryPromotedBlocked: a promoted subJob was blocked again and
	// cannot move further to the front.
	orderRetryPromotedBlocked = metrics.SubJobOrderRetryPromotedBlocked
	// orderRetryStepBound: as many steps were made as the retry in a
	// candidate makes at most.
	orderRetryStepBound = metrics.SubJobOrderRetryStepBound
)

// subJobOrder is an order in which a trial handles the subJobs of a job, other
// than the order of the worksheet.
type subJobOrder struct {
	// first are the subJobs that are handled before the others, in this
	// order. The others follow in the order of the worksheet.
	first []api.SubJobID
	// needsEverySubJob tells that the job cannot become ready without each of
	// its subJobs. The trial then ends at the first subJob of the order when
	// it cannot be placed: nothing of the job was placed before it, so no
	// order places it in the HyperNode by making room for it. That leaves
	// out a subJob whose tasks need tasks of another subJob of the job to be
	// placed first, as with a required pod affinity among them: the order is
	// given up although placing the other subJob first could help.
	needsEverySubJob bool
}

// endsAtUnplacedFront tells whether a trial in this order ends when a subJob
// cannot be placed before any other was. The order of the worksheet does not.
func (o *subJobOrder) endsAtUnplacedFront() bool {
	return o != nil && o.needsEverySubJob
}

// trialSubJobs hands out the subJobs of a trial of a job one after the other.
type trialSubJobs struct {
	// queue is the queue of the worksheet of the trial. Without an order the
	// subJobs are taken from it and go back to it.
	queue *util.PriorityQueue
	// ordered tells that the subJobs are handed out from sequence.
	ordered  bool
	sequence []*api.SubJobInfo
	// noted tells that the trial notes whether the queue hands the subJobs
	// out as a trial in the order of the worksheet does, for the retry with
	// other orders of the subJobs: expected are the subJobs that such a
	// trial hands out from here on, in its sequence, and diverged tells that
	// the queue handed out another one than the first of them (see push).
	noted    bool
	expected []api.SubJobID
	diverged bool
}

// subJobsOf returns the subJobs of the worksheet of a trial in the order the
// trial handles them. Without an order that is the order of the worksheet,
// and with noted the trial notes how the queue hands the subJobs out. With an
// order, the queue of the worksheet is emptied, and leaveIn fills it again.
func (o *subJobOrder) subJobsOf(worksheet *JobWorksheet, noted bool) trialSubJobs {
	subJobs := trialSubJobs{queue: worksheet.subJobs}
	if o == nil {
		subJobs.noted = noted
		if noted {
			for _, subJob := range queueOrder(worksheet) {
				subJobs.expected = append(subJobs.expected, subJob.UID)
			}
		}
		return subJobs
	}
	subJobs.ordered = true
	subJobs.sequence = make([]*api.SubJobInfo, 0, worksheet.subJobs.Len())
	for !worksheet.subJobs.Empty() {
		subJobs.sequence = append(subJobs.sequence, worksheet.subJobs.Pop().(*api.SubJobInfo))
	}
	place := make(map[api.SubJobID]int, len(o.first))
	for i, id := range o.first {
		place[id] = i
	}
	sort.SliceStable(subJobs.sequence, func(i, j int) bool {
		l, lFirst := place[subJobs.sequence[i].UID]
		r, rFirst := place[subJobs.sequence[j].UID]
		if lFirst != rFirst {
			return lFirst
		}
		return lFirst && l < r
	})
	return subJobs
}

func (s *trialSubJobs) empty() bool {
	if s.ordered {
		return len(s.sequence) == 0
	}
	return s.queue.Empty()
}

func (s *trialSubJobs) pop() *api.SubJobInfo {
	if s.ordered {
		subJob := s.sequence[0]
		s.sequence = s.sequence[1:]
		return subJob
	}
	subJob := s.queue.Pop().(*api.SubJobInfo)
	if s.noted && !s.diverged {
		if len(s.expected) == 0 || s.expected[0] != subJob.UID {
			s.diverged = true
		} else {
			s.expected = s.expected[1:]
		}
	}
	return subJob
}

// push takes back a subJob that was placed and has tasks left. An order has
// it at its end: the tasks that are left are placed after every other subJob
// was handled, and the subJobs with tasks left take turns. The queue of the
// worksheet hands it out again where its order puts a subJob that is ready.
// That can be before a subJob that was not handed out yet: a plugin can order
// the subJobs by something else first, as the priority plugin does by the
// priority of their tasks. And it can be before a subJob that was taken back
// earlier: of two subJobs that are ready the queue hands out the first by its
// order again and again.
func (s *trialSubJobs) push(subJob *api.SubJobInfo) {
	if s.ordered {
		s.sequence = append(s.sequence, subJob)
		return
	}
	if s.noted {
		s.expected = append(s.expected, subJob.UID)
	}
	s.queue.Push(subJob)
}

// leaveIn leaves the subJobs that were not handed out in the queue of the
// worksheet of the trial, where a trial without an order has them already.
func (s *trialSubJobs) leaveIn(worksheet *JobWorksheet) {
	for _, subJob := range s.sequence {
		worksheet.subJobs.Push(subJob)
	}
	s.sequence = nil
}

// queueOrder returns the subJobs of the worksheet in the order its queue hands
// them out.
func queueOrder(worksheet *JobWorksheet) []*api.SubJobInfo {
	queue := worksheet.subJobs.Clone()
	order := make([]*api.SubJobInfo, 0, queue.Len())
	for !queue.Empty() {
		order = append(order, queue.Pop().(*api.SubJobInfo))
	}
	return order
}

// blockedCandidate is a candidate HyperNode of a job in which a trial placed
// subJobs of the job and then could not place others.
type blockedCandidate struct {
	hyperNode *api.HyperNodeInfo
	// layer is the index of the gradient the candidate is in.
	layer int
	// blocked are the subJobs the trial could not place (see jobTrial).
	blocked []api.SubJobID
	// asOrdered tells that the trial handed the subJobs out as a trial in
	// the order of the worksheet does (see jobTrial.otherSequence).
	asOrdered bool
}

// orderRetryNotes is what the search for a job notes about its trials that
// failed, for the retry with other orders of the subJobs. A nil value notes
// nothing: the methods do nothing on a nil receiver.
type orderRetryNotes struct {
	// layer is the index of the gradient whose candidates are being tried.
	layer int
	// candidates are the candidates with blocked subJobs, in the order they
	// were tried: from the first layer to the last.
	candidates []blockedCandidate
	// rejections holds, by layer and candidate, the rejections of the trials
	// that failed. They are kept only while rejections are tracked.
	rejections map[int]map[string][]unschedulable.Rejection
}

// beginLayer tells that the candidates of the gradient with the given index
// are tried from now on.
func (n *orderRetryNotes) beginLayer(layer int) {
	if n != nil {
		n.layer = layer
	}
}

// failedTrial notes the trial of the job in the candidate that did not work.
// The search has at most one for a candidate: where it tries a candidate a
// second time, the first trial worked.
func (n *orderRetryNotes) failedTrial(hyperNode *api.HyperNodeInfo, trial jobTrial) {
	if n == nil {
		return
	}
	if len(trial.rejections) > 0 {
		if n.rejections == nil {
			n.rejections = make(map[int]map[string][]unschedulable.Rejection)
		}
		if n.rejections[n.layer] == nil {
			n.rejections[n.layer] = make(map[string][]unschedulable.Rejection)
		}
		n.rejections[n.layer][hyperNode.Name] = trial.rejections
	}
	if len(trial.blocked) > 0 {
		n.candidates = append(n.candidates, blockedCandidate{
			hyperNode: hyperNode, layer: n.layer, blocked: trial.blocked, asOrdered: !trial.otherSequence,
		})
	}
}

// promotedSubJobs is the state of the retry of a job in one candidate: the set
// of promoted subJobs and what decides the next order.
type promotedSubJobs struct {
	// queue are the subJobs of the job in the order of the worksheet.
	queue []api.SubJobID
	// kind is, by subJob, the number of its kind among the kinds of the job,
	// and kindCount is how many kinds there are (see order_retry_kinds.go).
	kind      map[api.SubJobID]int
	kindCount int
	// limit is, by subJob, its tier limit in the candidate (see tierLimit).
	limit map[api.SubJobID]int
	// promoted are the promoted subJobs, and order has them in the order of
	// the last step.
	promoted sets.Set[api.SubJobID]
	order    []api.SubJobID
	// blockedAt tells, by promoted subJob, when it was blocked last: the step
	// and its place among the subJobs that were blocked in the same trial. A
	// subJob that was promoted with its kind has the step it was promoted in
	// and a place after the subJobs that were blocked.
	blockedAt map[api.SubJobID][2]int
	// moved are the promoted subJobs that were blocked again and moved to the
	// front. They are ordered with the narrowest limit of the promoted set.
	moved sets.Set[api.SubJobID]
	// tried holds, by the kinds of the subJobs of an order, the places in
	// the order of the subJobs that were blocked in the trial in that order,
	// as they were blocked. Orders that differ only in which subJobs of a
	// kind come first have the same kinds.
	tried map[string][]int
	// steps counts the orders that were made, and maxSteps is how many are
	// made at most: as many as it takes at most until every subJob is
	// promoted. A kind of m subJobs is promoted in 1 + ceil(log2(m)) steps at
	// most, since its promoted members double with every step after the
	// first, and the kinds add up.
	steps    int
	maxSteps int
}

// newPromotedSubJobs returns the state of the retry in the candidate for the
// subJobs of the queue, which have the given kinds.
func newPromotedSubJobs(queue []*api.SubJobInfo, kinds map[api.SubJobID]string, candidate *api.HyperNodeInfo) *promotedSubJobs {
	p := &promotedSubJobs{
		queue:     make([]api.SubJobID, 0, len(queue)),
		kind:      make(map[api.SubJobID]int, len(queue)),
		limit:     make(map[api.SubJobID]int, len(queue)),
		promoted:  sets.New[api.SubJobID](),
		blockedAt: make(map[api.SubJobID][2]int),
		moved:     sets.New[api.SubJobID](),
		tried:     make(map[string][]int),
	}
	numbers := map[string]int{}
	var members []int
	for _, subJob := range queue {
		number, found := numbers[kinds[subJob.UID]]
		if !found {
			number = len(members)
			numbers[kinds[subJob.UID]] = number
			members = append(members, 0)
		}
		members[number]++
		p.queue = append(p.queue, subJob.UID)
		p.kind[subJob.UID] = number
		p.limit[subJob.UID] = tierLimit(subJob, candidate)
	}
	p.kindCount = len(members)
	for _, count := range members {
		p.maxSteps++
		for promoted := 1; promoted < count; promoted *= 2 {
			p.maxSteps++
		}
	}
	return p
}

// tierLimit returns the tier of the HyperNode that the subJob must fit as a
// whole in the candidate: its own highest tier allowed, or the tier of the
// candidate when that is narrower or the subJob has none.
func tierLimit(subJob *api.SubJobInfo, candidate *api.HyperNodeInfo) int {
	limit := candidate.Tier()
	if hard, tier := subJob.IsHardTopologyMode(); hard && tier < limit {
		limit = tier
	}
	return limit
}

// kinds returns how many kinds of subJobs the job has.
func (p *promotedSubJobs) kinds() int {
	return p.kindCount
}

// orderOf returns the order of all subJobs that has the given subJobs first.
func (p *promotedSubJobs) orderOf(first []api.SubJobID) []api.SubJobID {
	isFirst := sets.New(first...)
	order := make([]api.SubJobID, 0, len(p.queue))
	order = append(order, first...)
	for _, id := range p.queue {
		if !isFirst.Has(id) {
			order = append(order, id)
		}
	}
	return order
}

// orderKey identifies an order of all subJobs by the kinds of its subJobs:
// two orders that differ only in which subJobs of a kind come first have the
// same key.
func (p *promotedSubJobs) orderKey(order []api.SubJobID) string {
	var key strings.Builder
	for _, id := range order {
		key.WriteString(strconv.Itoa(p.kind[id]))
		key.WriteByte(',')
	}
	return key.String()
}

// remember keeps which subJobs were blocked in the trial in the order that
// has the given subJobs first, by their places in that order. Without any,
// that is the order of the worksheet.
func (p *promotedSubJobs) remember(first, blocked []api.SubJobID) {
	order := p.orderOf(first)
	place := make(map[api.SubJobID]int, len(order))
	for i, id := range order {
		place[id] = i
	}
	places := make([]int, 0, len(blocked))
	for _, id := range blocked {
		places = append(places, place[id])
	}
	p.tried[p.orderKey(order)] = places
}

// next promotes the subJobs that were blocked in the last trial and returns
// the subJobs that go first in the next one, or how the retry in the candidate
// ends. An order that was tried before, or that differs from one that was only
// in which subJobs of a kind come first, is not returned: the step is made,
// and the next one follows from the subJobs in the places of those that were
// blocked in that trial.
func (p *promotedSubJobs) next(blocked []api.SubJobID) (first []api.SubJobID, end string) {
	for {
		if len(blocked) == 0 {
			return nil, orderRetryNothingBlocked
		}
		again := false
		for _, id := range blocked {
			again = again || p.promoted.Has(id)
		}
		move := again && p.canMoveForward(blocked)
		if again && !move {
			return nil, orderRetryPromotedBlocked
		}
		if p.steps >= p.maxSteps {
			return nil, orderRetryStepBound
		}
		p.steps++
		p.promote(blocked, move)
		order := p.orderOf(p.order)
		places, tried := p.tried[p.orderKey(order)]
		if !tried {
			return p.order, ""
		}
		blocked = make([]api.SubJobID, 0, len(places))
		for _, place := range places {
			blocked = append(blocked, order[place])
		}
	}
}

// canMoveForward tells whether one of the promoted subJobs that were blocked
// again has a promoted subJob of another kind before it. Moving it before
// subJobs of its own kind changes nothing for any subJob.
func (p *promotedSubJobs) canMoveForward(blocked []api.SubJobID) bool {
	for _, id := range blocked {
		if !p.promoted.Has(id) {
			continue
		}
		for _, ahead := range p.order {
			if ahead == id {
				break
			}
			if p.kind[ahead] != p.kind[id] {
				return true
			}
		}
	}
	return false
}

// promote adds the blocked subJobs to the promoted set and orders the set
// anew. With move, the promoted subJobs among them move to the front. A kind
// that had promoted members and has another member blocked has its promoted
// members doubled, with members from the back of the queue.
func (p *promotedSubJobs) promote(blocked []api.SubJobID, move bool) {
	had := map[int]int{}
	for id := range p.promoted {
		had[p.kind[id]]++
	}
	doubled := sets.New[int]()
	for place, id := range blocked {
		if p.promoted.Has(id) {
			if move {
				p.moved.Insert(id)
			}
		} else if had[p.kind[id]] > 0 {
			doubled.Insert(p.kind[id])
		}
		p.promoted.Insert(id)
		p.blockedAt[id] = [2]int{p.steps, place}
	}
	if doubled.Len() > 0 {
		have := map[int]int{}
		for id := range p.promoted {
			have[p.kind[id]]++
		}
		joined := sets.New[api.SubJobID]()
		for i := len(p.queue) - 1; i >= 0; i-- {
			id := p.queue[i]
			if kind := p.kind[id]; doubled.Has(kind) && !p.promoted.Has(id) && have[kind] < 2*had[kind] {
				p.promoted.Insert(id)
				joined.Insert(id)
				have[kind]++
			}
		}
		// They follow the subJobs that were blocked, in the order of the
		// queue.
		place := len(blocked)
		for _, id := range p.queue {
			if joined.Has(id) {
				p.blockedAt[id] = [2]int{p.steps, place}
				place++
			}
		}
	}

	narrowest := math.MaxInt
	for id := range p.promoted {
		narrowest = min(narrowest, p.limit[id])
	}
	limit := func(id api.SubJobID) int {
		if p.moved.Has(id) {
			return narrowest
		}
		return p.limit[id]
	}
	p.order = p.order[:0:0]
	for _, id := range p.queue {
		if p.promoted.Has(id) {
			p.order = append(p.order, id)
		}
	}
	sort.SliceStable(p.order, func(i, j int) bool {
		l, r := p.order[i], p.order[j]
		if limit(l) != limit(r) {
			return limit(l) < limit(r)
		}
		if p.blockedAt[l][0] != p.blockedAt[r][0] {
			return p.blockedAt[l][0] > p.blockedAt[r][0]
		}
		return p.blockedAt[l][1] < p.blockedAt[r][1]
	})
}

// needsEverySubJob tells whether the job cannot become ready unless tasks of
// each of the subJobs of the worksheet are placed: it needs every one of its
// tasks, or every SubGroup of the policies these subJobs belong to while none
// of them is ready yet. A subJob that is ready already, with the tasks that
// run, is in the worksheet for the tasks it has left, which the job can do
// without.
//
// That is what minAvailable and minSubGroups mean to the gang plugin. Where
// another plugin lets a job count as ready or pipelined with less, a trial in
// an order can end at its first subJob although the job could do without it:
// the candidate is then given up early, and nothing is placed that the
// plugins do not accept.
func needsEverySubJob(ssn *framework.Session, job *api.JobInfo, queue []*api.SubJobInfo) bool {
	if int(job.MinAvailable) >= len(job.Tasks) {
		return true
	}
	subJobsOfPolicy := make(map[api.SubJobGID]int32, len(job.MinSubJobs))
	for _, subJob := range job.SubJobs {
		subJobsOfPolicy[subJob.GID]++
	}
	for _, subJob := range queue {
		if job.MinSubJobs[subJob.GID] < subJobsOfPolicy[subJob.GID] || ssn.SubJobReady(job, subJob) {
			return false
		}
	}
	return true
}

// searchLeft is what the search for a job left of it when it found no
// HyperNode: what is reported about the job and its tasks, and what later
// sessions start from.
type searchLeft struct {
	job              *api.JobInfo
	jobFitErrors     string
	nodesFitErrors   map[api.TaskID]*api.FitErrors
	lastTransactions map[api.TaskID]*api.TransactionContext
	// podNodes are the nodes that the trials wrote into the pods of the
	// tasks, and placements the HyperNodes they wrote into the tasks: a trial
	// that places a subJob by its nomination writes the HyperNode into every
	// task of it, also into one for which the nominated node has no room.
	podNodes    map[api.TaskID]string
	placements  map[api.TaskID]string
	nominations nominations
	decisions   map[string]map[api.SubJobID]string
}

// captureSearchLeft keeps what the search left of the job.
func (alloc *Action) captureSearchLeft(job *api.JobInfo, jobWorksheet *JobWorksheet) *searchLeft {
	left := &searchLeft{
		job:              job,
		jobFitErrors:     job.JobFitErrors,
		nodesFitErrors:   maps.Clone(job.NodesFitErrors),
		lastTransactions: make(map[api.TaskID]*api.TransactionContext, len(job.Tasks)),
		podNodes:         make(map[api.TaskID]string, len(job.Tasks)),
		placements:       make(map[api.TaskID]string, len(job.Tasks)),
		nominations:      captureNominations(jobWorksheet),
		decisions:        alloc.recorder.SnapshotSubJobDecisions(job.UID),
	}
	for id, task := range job.Tasks {
		left.lastTransactions[id] = task.LastTransaction
		left.placements[id] = task.JobAllocatedHyperNode
		if task.Pod != nil {
			left.podNodes[id] = task.Pod.Spec.NodeName
		}
	}
	return left
}

// restore leaves the job as the search left it, after trials that were
// discarded.
func (left *searchLeft) restore(alloc *Action) {
	job := left.job
	job.JobFitErrors = left.jobFitErrors
	job.NodesFitErrors = left.nodesFitErrors
	for id, task := range job.Tasks {
		task.LastTransaction = left.lastTransactions[id]
		if hyperNode, found := left.placements[id]; found {
			task.JobAllocatedHyperNode = hyperNode
		}
		if node, found := left.podNodes[id]; found && task.Pod != nil {
			task.Pod.Spec.NodeName = node
		}
	}
	left.nominations.restore()
	alloc.recorder.RestoreSubJobDecisions(job.UID, left.decisions)
}

// retryWithOtherOrders tries the job again in the candidates in which the
// search placed subJobs and then found others blocked, with other orders of
// the subJobs, and keeps the first trial that works: the tasks it placed stay
// allocated in the returned statement. It returns nil when no trial works, and
// then leaves the job as the search left it.
//
// Every trial starts from the nominations the search left: a trial that
// cannot use the nomination of a subJob drops it, and the next order must not
// find it gone.
//
// The rejections of the trials that failed are added to failed. A job that was
// tried again and is not placed is kept out of the unschedulable job cache:
// the retry does not try every order, so what it recorded does not tell that
// only the events it names can make the job schedulable. A job that the retry
// places is recorded like one the search places, also when it has tasks left:
// a job that is ready is not tried again in another order when it is searched
// for them, so what is recorded for them is read as for any job that is
// placed, and a job that waits is not kept in the cache.
func (alloc *Action) retryWithOtherOrders(
	job *api.JobInfo,
	jobWorksheet *JobWorksheet,
	notes *orderRetryNotes,
	jobHyperNodeFitErrorBaseline string,
	failed *[]unschedulable.Rejection,
) *framework.Statement {
	if notes == nil || len(notes.candidates) == 0 {
		return nil
	}
	ssn := alloc.session
	queue := queueOrder(jobWorksheet)
	needsEvery := needsEverySubJob(ssn, job, queue)
	// The checks that keep a candidate out of the retry tell that no order
	// places every subJob in it. A job that is ready without some of its
	// subJobs is tried in every candidate.
	var checks *retryPrechecks
	if needsEvery {
		checks = alloc.newRetryPrechecks(job, jobWorksheet, queue)
	}
	kinds := alloc.subJobKinds(queue, jobWorksheet)
	// left is what the search left of the job, kept before the first trial.
	var left *searchLeft
	for _, candidate := range notes.candidates {
		hyperNode := candidate.hyperNode
		promoted := newPromotedSubJobs(queue, kinds, hyperNode)
		if reason := checks.skip(hyperNode); reason != "" {
			alloc.endOrderRetry(job, hyperNode, promoted, 0, reason)
			if reason != orderRetrySameNodes {
				alloc.noteLeftOutOfRetry(jobWorksheet)
			}
			continue
		}
		// The trial of the search stands for the trial in the order of the
		// worksheet when it handed the subJobs out in the same sequence. It
		// did not when it handed a subJob out again, for the tasks it had
		// left, before a subJob that such a trial hands out first.
		if candidate.asOrdered {
			promoted.remember(nil, candidate.blocked)
		}
		blocked := candidate.blocked
		retries := 0
		for {
			first, end := promoted.next(blocked)
			if end != "" {
				alloc.endOrderRetry(job, hyperNode, promoted, retries, end)
				break
			}
			retries++
			metrics.RegisterSubJobOrderRetryTrial()
			if left == nil {
				left = alloc.captureSearchLeft(job, jobWorksheet)
			}
			left.nominations.restore()
			// What an earlier trial in the candidate decided for the subJobs
			// must not be taken for a decision of this one.
			alloc.recorder.ClearSubJobDecisions(job.UID, hyperNode.Name)
			klog.V(4).InfoS("Try job in hyperNode again with another order of its subJobs", "job", job.UID,
				"hyperNode", hyperNode.Name, "retry", retries, "first", first)
			// The subJobs are scored as in the search that tries all: no rank
			// tells anything about the HyperNodes they select.
			trial := alloc.tryJobInHyperNode(job, jobWorksheet, hyperNode, jobHyperNodeFitErrorBaseline, true,
				&subJobOrder{first: first, needsEverySubJob: needsEvery})
			if alloc.jobTrialSucceeded(job, trial) {
				alloc.endOrderRetry(job, hyperNode, promoted, retries, orderRetrySucceeded)
				keepJobWinner(job)
				finalStmt := framework.NewStatement(ssn)
				finalStmt.Merge(trial.statements...)
				jobWorksheet.ShallowCopyFrom(trial.worksheet)
				alloc.adoptJobWinner(job, hyperNode.Name, notes.rejectionsWithWinner(candidate, trial))
				return finalStmt
			}
			for _, stmt := range trial.statements {
				stmt.Discard()
			}
			*failed = append(*failed, trial.rejections...)
			klog.V(4).InfoS("Job does not fit hyperNode with another order of its subJobs", "job", job.UID,
				"hyperNode", hyperNode.Name, "retry", retries, "blocked", trial.blocked, "frontUnplaced", trial.frontUnplaced)
			if trial.frontUnplaced {
				alloc.endOrderRetry(job, hyperNode, promoted, retries, orderRetryFrontUnplaced)
				break
			}
			blocked = trial.blocked
			promoted.remember(first, blocked)
		}
	}
	if left != nil {
		left.restore(alloc)
		ssn.MarkJobUncacheable(job.UID)
	}
	return nil
}

// noteLeftOutOfRetry notes, for the unschedulable job cache, the tasks of a job
// of which a candidate was kept out of the retry because its nodes have not
// the free resources for the job. The record of the job, if it is not placed,
// is completed with a rejection by the resources that names the tasks and no
// node: a release of the resources on any node can let the candidate pass,
// and another order place the job, where the trials of the search recorded
// the nodes they found full.
func (alloc *Action) noteLeftOutOfRetry(jobWorksheet *JobWorksheet) {
	if !alloc.session.RejectionTrackingEnabled() {
		return
	}
	for _, subJobWorksheet := range jobWorksheet.subJobWorksheets {
		alloc.leftOut.byMinResource = noteTasks(alloc.leftOut.byMinResource, subJobWorksheet.taskIDs())
	}
}

// rejectionsWithWinner returns the rejections of the trials in the layer of
// the candidate, by candidate, with those of the trial that is kept for the
// candidate itself: what the search has when a trial of the layer works.
func (n *orderRetryNotes) rejectionsWithWinner(candidate blockedCandidate, trial jobTrial) map[string][]unschedulable.Rejection {
	rejections := maps.Clone(n.rejections[candidate.layer])
	delete(rejections, candidate.hyperNode.Name)
	if len(trial.rejections) > 0 {
		if rejections == nil {
			rejections = make(map[string][]unschedulable.Rejection)
		}
		rejections[candidate.hyperNode.Name] = trial.rejections
	}
	return rejections
}

// endOrderRetry reports how the retry of the job in the candidate ended. A
// candidate in which no trial was made is counted like the others and logged
// at a higher verbosity: a job that stays pending has one in every session,
// for every candidate in which a subJob was blocked.
func (alloc *Action) endOrderRetry(job *api.JobInfo, hyperNode *api.HyperNodeInfo, promoted *promotedSubJobs, retries int, end string) {
	metrics.RegisterSubJobOrderRetryCandidate(end)
	alloc.decisions.retryEnded(job.UID, hyperNode, retries, end)
	verbosity := klog.Level(4)
	if retries > 0 {
		verbosity = 3
	}
	klog.V(verbosity).InfoS("Retry of job in hyperNode with other orders of its subJobs ended", "job", job.UID, "hyperNode", hyperNode.Name,
		"retries", retries, "endReason", end, "promoted", promoted.order, "kinds", promoted.kinds(), "maxSteps", promoted.maxSteps)
}
