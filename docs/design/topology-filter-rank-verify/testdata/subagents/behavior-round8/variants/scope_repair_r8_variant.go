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

// PROTOTYPE (issue 004): usable region of a Job and failure-path repair.
//
// ROUND-8 BEHAVIOUR ANALYSIS VARIANT (test overlay only, not part of the
// prototype patch). Adds: repairRule "recent" (the blocked SubJobs move to the
// front as in round 6, the container is finished when a retry blocks no SubJob
// that was not promoted before); repairKey "dominant" (larger request =
// larger dominant share of the container's allocatable resources);
// RepairRecord.Repeat (the retry used an order that was already tried in this
// container).
//
// Region: when an exclusion constraint (required PodGroup anti-affinity)
// narrows the nodes a Job may use, tasks are only offered nodes inside it,
// whatever container is being tried.
//
// Repair: SubJobs are placed one after another. When the normal search ends
// without a solution, containers in which a SubJob failed after another SubJob
// had been placed are tried again with the blocked SubJobs first. Nothing is
// repaired while the normal search succeeds, so a Job that is schedulable
// without repair keeps exactly the placement it has today.

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/util/sets"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
)

// setScope derives the usable nodes of the Job from the gradient statistics.
func (alloc *Action) setScope(job *api.JobInfo, stats *api.HyperNodeGradientStats) {
	alloc.scopeNodes = nil
	if stats == nil || stats.ScopeHyperNodes == nil {
		return
	}
	ssn := alloc.session
	alloc.scopeNodes = sets.New[string]()
	for name := range stats.ScopeHyperNodes {
		for node := range ssn.RealNodesSet[name] {
			alloc.scopeNodes.Insert(node)
		}
	}
	if alloc.trace != nil {
		// report the top-most usable HyperNodes only
		var roots []string
		for name := range stats.ScopeHyperNodes {
			inner := false
			for _, ancestor := range ssn.HyperNodes.GetAncestors(name) {
				if ancestor != name && stats.ScopeHyperNodes.Has(ancestor) {
					inner = true
					break
				}
			}
			if !inner {
				roots = append(roots, name)
			}
		}
		alloc.trace.Scopes = append(alloc.trace.Scopes, ScopeRecord{Job: string(job.UID), Roots: sets.List(sets.New(roots...))})
	}
}

// nodesInScope drops nodes outside the usable region of the current Job.
func (alloc *Action) nodesInScope(nodes []*api.NodeInfo) []*api.NodeInfo {
	if alloc.scopeNodes == nil {
		return nodes
	}
	kept := make([]*api.NodeInfo, 0, len(nodes))
	for _, node := range nodes {
		if node != nil && alloc.scopeNodes.Has(node.Name) {
			kept = append(kept, node)
		}
	}
	return kept
}

// ScopeRecord explains which region a Job was allowed to use.
type ScopeRecord struct {
	Job   string
	Roots []string
}

// RepairRecord explains one repair attempt.
type RepairRecord struct {
	Job       string
	Container string
	Attempt   int
	// First lists the SubJobs moved to the front for this attempt.
	First   []string
	Blocked []string
	Success bool
	// NotCharged marks an attempt that did not count against the budget.
	NotCharged bool
	// TaskTrials is the number of task-level dry-runs the attempt started.
	TaskTrials int
	// Repeat: the order of this attempt equals the order of the normal
	// search or of an earlier attempt in the same container.
	Repeat bool
}

// queueOrder lists the SubJobs of the worksheet in queue order.
func queueOrder(jobWorksheet *JobWorksheet) []api.SubJobID {
	var order []api.SubJobID
	for queue := jobWorksheet.subJobs.Clone(); !queue.Empty(); {
		order = append(order, queue.Pop().(*api.SubJobInfo).UID)
	}
	return order
}

// fullOrder is the order placeSubJobsInOrder uses for the given front.
func fullOrder(queue, first []api.SubJobID) string {
	inQueue := sets.New(queue...)
	moved := sets.New[api.SubJobID]()
	var names []string
	for _, id := range first {
		if inQueue.Has(id) && !moved.Has(id) {
			moved.Insert(id)
			names = append(names, string(id))
		}
	}
	for _, id := range queue {
		if !moved.Has(id) {
			names = append(names, string(id))
		}
	}
	return strings.Join(names, ",")
}

func (r RepairRecord) String() string {
	outcome := "failed"
	if r.Success {
		outcome = "succeeded"
	}
	msg := fmt.Sprintf("job %s in %s: retry %d with [%s] first %s", r.Job, r.Container, r.Attempt, strings.Join(r.First, ", "), outcome)
	if len(r.Blocked) > 0 {
		msg += fmt.Sprintf("; still blocked: [%s]", strings.Join(r.Blocked, ", "))
	}
	return msg
}

// repairCandidate is a container in which the normal search placed some
// SubJobs and then found others blocked.
type repairCandidate struct {
	layer     int
	hyperNode *api.HyperNodeInfo
	blocked   []api.SubJobID
}

func subJobNames(ids []api.SubJobID) []string {
	names := make([]string, 0, len(ids))
	for _, id := range ids {
		names = append(names, string(id))
	}
	return names
}

// blockedFirst puts the SubJobs blocked in the last attempt first, followed
// by the SubJobs that were first before.
func blockedFirst(previous, blocked []api.SubJobID) []api.SubJobID {
	seen := sets.New[api.SubJobID]()
	order := make([]api.SubJobID, 0, len(previous)+len(blocked))
	for _, id := range append(append([]api.SubJobID{}, blocked...), previous...) {
		if !seen.Has(id) {
			seen.Insert(id)
			order = append(order, id)
		}
	}
	return order
}

// placeSubJobsInOrder dry-runs the Job in one container. SubJobs listed in
// first are handled before the others; the others keep their queue order.
// blocked lists SubJobs that found no place after another SubJob was placed.
func (alloc *Action) placeSubJobsInOrder(
	job *api.JobInfo,
	jobWorksheet *JobWorksheet,
	hyperNode *api.HyperNodeInfo,
	baseline string,
	first []api.SubJobID,
) (stmtList []*framework.Statement, worksheet *JobWorksheet, blocked []api.SubJobID, hopeless bool) {
	ssn := alloc.session
	// Decisions recorded by an earlier dry-run in this container must not
	// survive into the committed state.
	alloc.recorder.ClearSubJobDecisions(job.UID, hyperNode.Name)
	worksheet = jobWorksheet.Clone()
	byID := map[api.SubJobID]*api.SubJobInfo{}
	var queueOrder []*api.SubJobInfo
	for !worksheet.subJobs.Empty() {
		subJob := worksheet.subJobs.Pop().(*api.SubJobInfo)
		byID[subJob.UID] = subJob
		queueOrder = append(queueOrder, subJob)
	}
	var order []*api.SubJobInfo
	moved := sets.New[api.SubJobID]()
	for _, id := range first {
		if subJob, found := byID[id]; found && !moved.Has(id) {
			moved.Insert(id)
			order = append(order, subJob)
		}
	}
	for _, subJob := range queueOrder {
		if !moved.Has(subJob.UID) {
			order = append(order, subJob)
		}
	}

	for len(order) > 0 {
		subJob := order[0]
		order = order[1:]
		subJobWorksheet := worksheet.subJobWorksheets[subJob.UID]
		stmt, _ := alloc.allocateForSubJob(subJob, subJobWorksheet, hyperNode, baseline)
		if stmt == nil || len(stmt.Operations()) == 0 {
			if len(stmtList) > 0 {
				blocked = append(blocked, subJob.UID)
				continue
			}
			// Nothing has been placed yet, so this container cannot host the
			// SubJob at all. A Job that needs every task cannot fit here.
			if int(job.MinAvailable) >= len(job.Tasks) {
				order = append(order, subJob)
				hopeless = true
				break
			}
			continue
		}
		stmtList = append(stmtList, stmt)
		if !subJobWorksheet.Empty() {
			order = append(order, subJob)
		}
		if ssn.JobReady(job) {
			break
		}
	}
	// SubJobs that were not reached stay in the worksheet, as in the normal loop.
	for _, subJob := range order {
		worksheet.subJobs.Push(subJob)
	}
	alloc.recorder.RecoverSubJobStatus(job)
	return stmtList, worksheet, blocked, hopeless
}

// repairJob runs after the normal search found no solution.
func (alloc *Action) repairJob(
	job *api.JobInfo,
	jobWorksheet *JobWorksheet,
	candidates []repairCandidate,
	baseline string,
	failedCandidateRejections *[]unschedulable.Rejection,
	reserveForLast bool,
) *framework.Statement {
	if alloc.repairBudget <= 0 && alloc.repairRule == "" {
		return nil
	}
	ssn := alloc.session
	// One candidate per distinct set of usable nodes: a container with the
	// same usable nodes as an earlier, narrower one would repeat its search.
	var eligible []repairCandidate
	seen := sets.New[string]()
	for _, candidate := range candidates {
		key := alloc.usableNodeKey(candidate.hyperNode)
		if seen.Has(key) {
			continue
		}
		seen.Insert(key)
		if alloc.containerMayHostJob(job, jobWorksheet, candidate.hyperNode) {
			eligible = append(eligible, candidate)
		}
	}
	if len(eligible) == 0 {
		return nil
	}
	// What the normal search reported stays what the user sees unless a retry
	// succeeds: fit errors, and which tasks a dry-run managed to place.
	normalJobFitErrors, normalNodesFitErrors := job.JobFitErrors, job.NodesFitErrors
	normalLastTransaction := make(map[api.TaskID]*api.TransactionContext, len(job.Tasks))
	for id, task := range job.Tasks {
		normalLastTransaction[id] = task.LastTransaction
	}

	if alloc.repairUsed == nil {
		alloc.repairUsed = make(map[api.JobID]int)
	}
	attempts := alloc.repairUsed[job.UID]
	defer func() { alloc.repairUsed[job.UID] = attempts }()
	incomplete := false
	for i, candidate := range eligible {
		limit := alloc.repairBudget
		if reserveForLast && i < len(eligible)-1 {
			limit-- // keep one attempt for the widest container
		}
		var ladder *repairLadder
		if alloc.repairRule != "" {
			// The retry ends by itself: no budget.
			limit = math.MaxInt
			ladder = alloc.newRepairLadder(job, jobWorksheet, candidate.hyperNode)
		}
		if attempts >= limit {
			incomplete = true
			continue
		}
		first := candidate.blocked
		if ladder != nil {
			first = ladder.promote(candidate.blocked)
		}
		tried := sets.New[string](strings.Join(subJobNames(first), ","))
		queue := queueOrder(jobWorksheet)
		orders := sets.New[string](fullOrder(queue, nil))
		for attempts < limit {
			attempts++
			orderKey := fullOrder(queue, first)
			repeat := orders.Has(orderKey)
			orders.Insert(orderKey)
			trialsBefore := alloc.taskTrials
			var stmtList []*framework.Statement
			var worksheet *JobWorksheet
			var blocked []api.SubJobID
			var hopeless bool
			rejections := ssn.CollectJobRejections(job.UID, func() {
				job.JobFitErrors = baseline
				job.ResetFitErr()
				stmtList, worksheet, blocked, hopeless = alloc.placeSubJobsInOrder(job, jobWorksheet, candidate.hyperNode, baseline, first)
			})
			operations := 0
			for _, stmt := range stmtList {
				operations += len(stmt.Operations())
			}
			success := operations > 0 && (ssn.JobReady(job) || ssn.JobPipelined(job))
			taskTrials := alloc.taskTrials - trialsBefore
			charged := alloc.repairCharged(hopeless && !success, taskTrials)
			if alloc.trace != nil {
				alloc.trace.Repairs = append(alloc.trace.Repairs, RepairRecord{
					Job: string(job.UID), Container: candidate.hyperNode.Name, Attempt: attempts,
					First: subJobNames(first), Blocked: subJobNames(blocked), Success: success, NotCharged: !charged, TaskTrials: taskTrials,
					Repeat: repeat,
				})
			}
			if success {
				finalStmt := framework.NewStatement(ssn)
				finalStmt.Merge(stmtList...)
				jobWorksheet.ShallowCopyFrom(worksheet)
				alloc.recorder.SaveJobDecision(job.UID, candidate.hyperNode.Name)
				return finalStmt
			}
			*failedCandidateRejections = append(*failedCandidateRejections, rejections...)
			for _, stmt := range stmtList {
				stmt.Discard()
			}
			alloc.recorder.ClearSubJobDecisions(job.UID, candidate.hyperNode.Name)
			if !charged {
				attempts--
			}
			if hopeless {
				// The SubJob moved to the front does not fit into the empty
				// container. Whether this attempt is charged: repairCharged.
				break
			}
			if len(blocked) == 0 {
				break
			}
			if ladder != nil {
				if first = ladder.promote(blocked); first == nil {
					// Nothing new was blocked: this container is finished.
					break
				}
				continue
			}
			first = blockedFirst(first, blocked)
			key := strings.Join(subJobNames(first), ",")
			if tried.Has(key) {
				break
			}
			tried.Insert(key)
			if attempts >= limit {
				incomplete = true
			}
		}
	}
	job.JobFitErrors, job.NodesFitErrors = normalJobFitErrors, normalNodesFitErrors
	for id, task := range job.Tasks {
		task.LastTransaction = normalLastTransaction[id]
	}
	if alloc.trace != nil && incomplete {
		alloc.trace.RepairBudgetExhausted = append(alloc.trace.RepairBudgetExhausted, string(job.UID))
	}
	return nil
}

// repairCharged decides whether a retry counts against the budget.
// endedAtFirstSubJob: the SubJob moved to the front found no place in the
// container although nothing else of the Job was placed there.
func (alloc *Action) repairCharged(endedAtFirstSubJob bool, taskTrials int) bool {
	switch alloc.repairCharge {
	case "refund":
		return !endedAtFirstSubJob
	case "trials":
		// Free only when resources alone ruled out every candidate of the
		// first SubJob, so that no task was dry-run.
		return taskTrials > 0
	default:
		return true
	}
}

// filterGradientsByUsableResource repeats the aggregate resource check on the
// usable nodes of every candidate. Without it a partly excluded container
// passes with resources the Job may not use and is dry-run for nothing.
func (alloc *Action) filterGradientsByUsableResource(
	gradients [][]*api.HyperNodeInfo,
	stats *api.HyperNodeMinResourceFilterStats,
	minResource *api.Resource,
	allocatedHyperNode string,
) ([][]*api.HyperNodeInfo, *api.HyperNodeMinResourceFilterStats) {
	if alloc.scopeNodes == nil || allocatedHyperNode != "" || minResource == nil || len(gradients) == 0 {
		return gradients, stats
	}
	if stats == nil {
		stats = &api.HyperNodeMinResourceFilterStats{
			FinalByTier: make(map[int]int), ExcludedByTier: make(map[int]int), ExcludedByReason: make(map[string]string),
		}
	}
	filtered := make([][]*api.HyperNodeInfo, 0, len(gradients))
	for _, layer := range gradients {
		survivors := make([]*api.HyperNodeInfo, 0, len(layer))
		for _, hyperNode := range layer {
			all := alloc.session.RealNodesList[hyperNode.Name]
			idle, futureIdle := api.EmptyResource(), api.EmptyResource()
			for _, node := range alloc.nodesInScope(all) {
				idle.Add(node.Idle)
				futureIdle.Add(node.FutureIdle())
			}
			if len(all) == 0 || minResource.LessEqual(idle, api.Zero) || minResource.LessEqual(futureIdle, api.Zero) {
				survivors = append(survivors, hyperNode)
				continue
			}
			stats.FinalByTier[hyperNode.Tier()]--
			stats.ExcludedByTier[hyperNode.Tier()]++
			stats.ExcludedByReason[hyperNode.Name] = fmt.Sprintf("minResource (%s) on usable nodes", minResource.String())
		}
		if len(survivors) > 0 {
			filtered = append(filtered, survivors)
		}
	}
	if len(filtered) == 0 {
		return nil, stats
	}
	return filtered, stats
}

// usableNodeKey identifies the usable nodes of a container.
func (alloc *Action) usableNodeKey(hyperNode *api.HyperNodeInfo) string {
	nodes := alloc.nodesInScope(alloc.session.RealNodesList[hyperNode.Name])
	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, node.Name)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

// containerMayHostJob is a necessary condition that keeps the repair budget
// for containers worth retrying: for a strict gang, the usable nodes of the
// container must offer at least the summed requests of the pending tasks.
// Fragmentation is ignored, so true proves nothing.
func (alloc *Action) containerMayHostJob(job *api.JobInfo, jobWorksheet *JobWorksheet, hyperNode *api.HyperNodeInfo) bool {
	if int(job.MinAvailable) < len(job.Tasks) {
		return true
	}
	need := api.EmptyResource()
	for _, worksheet := range jobWorksheet.subJobWorksheets {
		pending := worksheet.tasks.Clone()
		for !pending.Empty() {
			need.Add(pending.Pop().(*api.TaskInfo).Resreq)
		}
	}
	have := api.EmptyResource()
	for _, node := range alloc.nodesInScope(alloc.session.RealNodesList[hyperNode.Name]) {
		idle := node.FutureIdle()
		// A node that is over-committed offers nothing; it does not take
		// capacity away from the other nodes.
		idle.MilliCPU = max(idle.MilliCPU, 0)
		idle.Memory = max(idle.Memory, 0)
		for name, quantity := range idle.ScalarResources {
			idle.ScalarResources[name] = max(quantity, 0)
		}
		have.Add(idle)
	}
	return need.LessEqual(have, api.Zero)
}

// repairLadder orders the retries in one container (round 8).
type repairLadder struct {
	rule     string
	queue    []api.SubJobID // SubJobs in queue order
	position map[api.SubJobID]int
	key      map[api.SubJobID][3]float64
	class    map[api.SubJobID]string
	promoted sets.Set[api.SubJobID]
	recent   []api.SubJobID // rule "recent": promoted SubJobs, last blocked first
}

func (alloc *Action) newRepairLadder(job *api.JobInfo, jobWorksheet *JobWorksheet, container *api.HyperNodeInfo) *repairLadder {
	ssn := alloc.session
	ladder := &repairLadder{
		rule:     alloc.repairRule,
		position: map[api.SubJobID]int{},
		key:      map[api.SubJobID][3]float64{},
		class:    map[api.SubJobID]string{},
		promoted: sets.New[api.SubJobID](),
	}
	var total *api.Resource
	if alloc.repairKey == "dominant" {
		total = api.EmptyResource()
		for _, node := range alloc.nodesInScope(ssn.RealNodesList[container.Name]) {
			total.Add(node.Allocatable)
		}
	}
	worksheet := jobWorksheet.Clone()
	for !worksheet.subJobs.Empty() {
		subJob := worksheet.subJobs.Pop().(*api.SubJobInfo)
		ladder.position[subJob.UID] = len(ladder.queue)
		ladder.queue = append(ladder.queue, subJob.UID)

		limit := container.Tier()
		if hard, tier := subJob.IsHardTopologyMode(); hard && tier < limit {
			limit = tier
		}
		hosts := 0
		if alloc.repairKey == "hosts" {
			gradients, _ := ssn.HyperNodeGradientForSubJobFn(subJob, container, api.PurposeAllocate)
			minResource := subJob.GetMinResources()
			gradients, stats := FilterGradientsByMinResource(ssn, gradients, minResource, subJob.AllocatedHyperNode)
			gradients, _ = alloc.filterGradientsByUsableResource(gradients, stats, minResource, subJob.AllocatedHyperNode)
			if len(gradients) > 0 {
				hosts = len(gradients[len(gradients)-1])
			}
		}
		pending, request := 0, 0.0
		sum := api.EmptyResource()
		if tasks := worksheet.subJobWorksheets[subJob.UID]; tasks != nil && tasks.tasks != nil {
			queue := tasks.tasks.Clone()
			for !queue.Empty() {
				pending++
				task := queue.Pop().(*api.TaskInfo)
				request += task.Resreq.MilliCPU
				sum.Add(task.Resreq)
			}
		}
		if total != nil {
			request = 0
			if total.MilliCPU > 0 {
				request = max(request, sum.MilliCPU/total.MilliCPU)
			}
			if total.Memory > 0 {
				request = max(request, sum.Memory/total.Memory)
			}
			for name, quantity := range sum.ScalarResources {
				if have := total.ScalarResources[name]; have > 0 {
					request = max(request, quantity/have)
				}
			}
		}
		ladder.key[subJob.UID] = [3]float64{float64(limit), float64(hosts), -request}
		ladder.class[subJob.UID] = fmt.Sprintf("%s/%d/%v", subJob.GID, pending, ladder.key[subJob.UID])
	}
	return ladder
}

// promote adds the blocked SubJobs to the promoted set and returns the
// SubJobs that go first in the next retry. nil: nothing new, stop.
func (l *repairLadder) promote(blocked []api.SubJobID) []api.SubJobID {
	before := l.promoted.Len()
	switch l.rule {
	case "recent":
		grew := false
		for _, id := range blocked {
			if !l.promoted.Has(id) {
				grew = true
			}
		}
		if !grew {
			return nil
		}
		l.promoted.Insert(blocked...)
		l.recent = blockedFirst(l.recent, blocked)
		return append([]api.SubJobID{}, l.recent...)
	case "sorted":
		if before > 0 {
			return nil
		}
		l.promoted.Insert(l.queue...)
	case "class":
		classes := sets.New[string]()
		for _, id := range blocked {
			classes.Insert(l.class[id])
		}
		for _, id := range l.queue {
			if classes.Has(l.class[id]) {
				l.promoted.Insert(id)
			}
		}
	default:
		l.promoted.Insert(blocked...)
	}
	if l.promoted.Len() == before {
		return nil
	}
	first := l.promoted.UnsortedList()
	sort.Slice(first, func(i, j int) bool {
		a, b := l.key[first[i]], l.key[first[j]]
		for n := range a {
			if a[n] != b[n] {
				return a[n] < b[n]
			}
		}
		return l.position[first[i]] < l.position[first[j]]
	})
	return first
}
