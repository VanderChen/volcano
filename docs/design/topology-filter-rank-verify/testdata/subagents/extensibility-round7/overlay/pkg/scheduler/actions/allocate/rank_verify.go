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

// PROTOTYPE (issue 004): Filter -> Rank -> Verify for HyperNode candidates.
// Candidates of a tier layer are ranked once, before any dry-run, and then
// verified with the unchanged per-task pipeline in rank order. The first
// candidate that verifies wins and its live statement is kept.

import (
	"fmt"
	"hash/fnv"
	"math"
	"os"
	"sort"
	"strings"

	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// nodePreferenceTermName labels the aggregated node-order term in a ranking.
const nodePreferenceTermName = "node-preference"

// Verdict is the outcome of one candidate in one decision.
type Verdict string

const (
	VerdictSelected     Verdict = "selected"
	VerdictFailedVerify Verdict = "failedVerify"
	VerdictPruned       Verdict = "prunedByFitBound"
	VerdictNotEvaluated Verdict = "notEvaluated"
)

// CandidateRecord is one row of a decision: where the candidate ranked, why,
// and what happened to it.
type CandidateRecord struct {
	HyperNode string
	Tier      int
	Rank      int
	Score     float64
	Terms     map[string]float64
	Verdict   Verdict
	Reason    string
}

// DecisionRecord is one ranked search over the candidates of a tier layer.
type DecisionRecord struct {
	Scope      string
	Within     string
	Layer      int
	Candidates []CandidateRecord
}

func (d DecisionRecord) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s within %s layer %d:", d.Scope, d.Within, d.Layer)
	for _, c := range d.Candidates {
		fmt.Fprintf(&b, " #%d %s(tier %d) score=%.2f %s", c.Rank, c.HyperNode, c.Tier, c.Score, c.Verdict)
		if c.Reason != "" {
			fmt.Fprintf(&b, "[%s]", c.Reason)
		}
		b.WriteString(";")
	}
	return b.String()
}

// Count returns how many candidates ended with each verdict.
func (d DecisionRecord) Count() map[Verdict]int {
	counts := map[Verdict]int{}
	for _, c := range d.Candidates {
		counts[c.Verdict]++
	}
	return counts
}

// rankedOutcome tells the caller what to do with the tier layer.
type rankedOutcome int

const (
	// rankedLayerFailed: no candidate of the layer verified; try the next layer.
	rankedLayerFailed rankedOutcome = iota
	// rankedDone: return the statement (nil on an unrecoverable error).
	rankedDone
	// rankedNeedsAllCandidates: the winner left rejected tasks behind while
	// rejection tracking is on. The unschedulable-job cache indexes wake-up
	// hints by the rejections of every reachable candidate, so the caller must
	// run the exhaustive loop for this layer.
	rankedNeedsAllCandidates
)

// mustCollectAllRejections reports whether stopping at the winner would hide
// rejections that the unschedulable-job cache needs.
func (alloc *Action) mustCollectAllRejections(winnerRejections []unschedulable.Rejection, evaluated, total int) bool {
	return alloc.session.RejectionTrackingEnabled() && len(winnerRejections) > 0 && evaluated < total
}

// DecisionTrace collects the decisions of one allocate execution.
type DecisionTrace struct {
	Records []DecisionRecord
	Scopes  []ScopeRecord
	Repairs []RepairRecord
	// RepairBudgetExhausted lists Jobs whose repair stopped at the budget:
	// for them "no solution found" does not mean "no solution exists".
	RepairBudgetExhausted []string
}

// probeRepairBudget reads the repair budget for runs of the unmodified suites.
func probeRepairBudget() int {
	budget := 0
	fmt.Sscanf(os.Getenv("VC_PROBE_REPAIR_BUDGET"), "%d", &budget)
	return budget
}

func (t *DecisionTrace) add(record DecisionRecord) {
	if t != nil {
		t.Records = append(t.Records, record)
	}
}

func (alloc *Action) deterministic() bool {
	return alloc.deterministicTies || alloc.rankThenVerify
}

// tieKey orders equally scored candidates. It is a pure function of the
// deciding scope (Job, SubJob or task UID) and the candidate name: the same
// input always resolves the same way, while different scopes spread over the
// tied candidates instead of all favouring the lowest name.
func tieKey(scope, name string) uint64 {
	h := fnv.New64a()
	h.Write([]byte(scope))
	h.Write([]byte{0})
	h.Write([]byte(name))
	key := h.Sum64()
	if tieRound != 0 {
		// The round must reshuffle the order of the candidates. Appending it
		// to the FNV input does not: two names keep their relative order in
		// almost every round. Mix it in with a full 64-bit finalizer.
		key = mix64(key + uint64(tieRound)*0x9e3779b97f4a7c15)
	}
	return key
}

// mix64 is the splitmix64 finalizer.
func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// tieRound changes the order of equally scored candidates. A product
// implementation would use, per Job, the number of scheduling cycles in which
// the Job stayed unschedulable: the first attempt is a pure function of
// (Job, candidate), and every further failed cycle tries the ties in another
// order, as today's random tie-break does implicitly. The prototype uses one
// value for the whole session; probes set it.
var tieRound int

// tieLess reports whether candidate a precedes candidate b among equals.
func tieLess(scope, a, b string) bool {
	ka, kb := tieKey(scope, a), tieKey(scope, b)
	if ka != kb {
		return ka < kb
	}
	return a < b
}

// sortRanked orders records by (score desc, tie key asc) and numbers them.
func sortRanked(scope string, records []CandidateRecord) {
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Score != records[j].Score {
			return records[i].Score > records[j].Score
		}
		return tieLess(scope, records[i].HyperNode, records[j].HyperNode)
	})
	for i := range records {
		records[i].Rank = i + 1
	}
}

// rankHyperNodes scores candidates with the registered HyperNodeOrder plugins
// and orders them by (score desc, tie key asc). With singleton set, every
// candidate is scored alone, which reproduces the job-level score of the
// exhaustive path for a Job without SubGroup policy.
func (alloc *Action) rankHyperNodes(scope string, subJob *api.SubJobInfo, candidates []*api.HyperNodeInfo, singleton bool, pending *util.PriorityQueue) ([]CandidateRecord, error) {
	ssn := alloc.session
	records := make([]CandidateRecord, 0, len(candidates))
	var viewJob *api.JobInfo
	if subJob != nil {
		viewJob = ssn.Jobs[subJob.Job]
	}
	nodePreference := alloc.nodePreferenceTerm(pending, candidates)
	addTerms := func(rec *CandidateRecord, perPlugin map[string]map[string]float64) {
		plugins := make([]string, 0, len(perPlugin))
		for plugin := range perPlugin {
			plugins = append(plugins, plugin)
		}
		sort.Strings(plugins)
		for _, plugin := range plugins {
			score, found := perPlugin[plugin][rec.HyperNode]
			if !found {
				continue
			}
			if rec.Terms == nil {
				rec.Terms = map[string]float64{}
			}
			rec.Terms[plugin] = score
			rec.Score += score
		}
	}

	if singleton {
		for _, hn := range candidates {
			perPlugin, err := ssn.HyperNodeOrderMapFn(subJob, map[string][]*api.NodeInfo{hn.Name: alloc.viewNodes(viewJob, hn.Name)})
			if err != nil {
				return nil, err
			}
			rec := CandidateRecord{HyperNode: hn.Name, Tier: hn.Tier(), Verdict: VerdictNotEvaluated}
			addTerms(&rec, perPlugin)
			records = append(records, rec)
		}
	} else {
		groups := make(map[string][]*api.NodeInfo, len(candidates))
		for _, hn := range candidates {
			groups[hn.Name] = alloc.viewNodes(viewJob, hn.Name)
		}
		perPlugin, err := ssn.HyperNodeOrderMapFn(subJob, groups)
		if err != nil {
			return nil, err
		}
		for _, hn := range candidates {
			rec := CandidateRecord{HyperNode: hn.Name, Tier: hn.Tier(), Verdict: VerdictNotEvaluated}
			addTerms(&rec, perPlugin)
			records = append(records, rec)
		}
	}

	for i := range records {
		if term, found := nodePreference[records[i].HyperNode]; found {
			if records[i].Terms == nil {
				records[i].Terms = map[string]float64{}
			}
			records[i].Terms[nodePreferenceTermName] = term
			records[i].Score += term
		}
	}

	sortRanked(scope, records)
	alloc.applyRankPolicy(scope, records)
	return records, nil
}

// applyRankPolicy is test only, see Action.rankPolicy.
func (alloc *Action) applyRankPolicy(scope string, records []CandidateRecord) {
	switch {
	case alloc.rankPolicy == "":
		return
	case alloc.rankPolicy == "loosest":
		sort.SliceStable(records, func(i, j int) bool {
			a, b := records[i], records[j]
			if (a.Score > 0) != (b.Score > 0) {
				return a.Score > 0
			}
			if a.Score != b.Score {
				return a.Score < b.Score
			}
			return tieLess(scope, a.HyperNode, b.HyperNode)
		})
	case alloc.rankPolicy == "name":
		sort.SliceStable(records, func(i, j int) bool { return records[i].HyperNode < records[j].HyperNode })
	case strings.HasPrefix(alloc.rankPolicy, "hash:"):
		salted := scope + "/" + alloc.rankPolicy
		sort.SliceStable(records, func(i, j int) bool { return tieLess(salted, records[i].HyperNode, records[j].HyperNode) })
	}
	for i := range records {
		records[i].Rank = i + 1
	}
}

// nodePreferenceTerm lets node-order plugins (preferred node affinity,
// least/most allocated, taint preference, binpack ...) take part in choosing
// the domain. One representative pending task is scored once on every node of
// every candidate, so all candidates share one normalisation cohort; a
// candidate's term is the mean of its best k node scores, k being the number
// of pending tasks. Disabled unless nodePreferenceWeight > 0.
func (alloc *Action) nodePreferenceTerm(pending *util.PriorityQueue, candidates []*api.HyperNodeInfo) map[string]float64 {
	if alloc.nodePreferenceWeight <= 0 || pending == nil || pending.Empty() {
		return nil
	}
	ssn := alloc.session
	queue := pending.Clone()
	task := queue.Pop().(*api.TaskInfo)
	want := 1 + queue.Len()
	if err := ssn.PrePredicateFn(task); err != nil {
		return nil
	}

	seen := sets.New[string]()
	var nodes []*api.NodeInfo
	for _, hn := range candidates {
		for _, node := range ssn.RealNodesList[hn.Name] {
			if seen.Has(node.Name) || !task.InitResreq.LessEqual(node.FutureIdle(), api.Zero) {
				continue
			}
			seen.Insert(node.Name)
			nodes = append(nodes, node)
		}
	}
	if len(nodes) == 0 {
		return nil
	}
	scoreByNode := make(map[string]float64, len(nodes))
	for score, scored := range util.PrioritizeNodes(task, nodes, ssn.BatchNodeOrderFn, ssn.NodeOrderMapFn, ssn.NodeOrderReduceFn) {
		for _, node := range scored {
			scoreByNode[node.Name] = score
		}
	}

	terms := make(map[string]float64, len(candidates))
	for _, hn := range candidates {
		var scores []float64
		for _, node := range ssn.RealNodesList[hn.Name] {
			if score, found := scoreByNode[node.Name]; found {
				scores = append(scores, score)
			}
		}
		if len(scores) == 0 {
			continue
		}
		sort.Sort(sort.Reverse(sort.Float64Slice(scores)))
		k := min(want, len(scores))
		sum := 0.0
		for _, score := range scores[:k] {
			sum += score
		}
		terms[hn.Name] = alloc.nodePreferenceWeight * sum / float64(k)
	}
	return terms
}

// candidateNodes is the node list of one candidate for one queue: the nodes of
// the HyperNode that pass the session-stable queue node filter and lie in the
// usable region of the Job being allocated. Verification always uses it; with
// unifiedView the filter and rank stages use it too.
func (alloc *Action) candidateNodes(queue *api.QueueInfo, hyperNode string) []*api.NodeInfo {
	ssn := alloc.session
	nodes := ssn.RealNodesList[hyperNode]
	if queue != nil {
		cacheKey := queueNodeCacheKey{queueID: queue.UID, hyperNode: hyperNode}
		if cached, found := alloc.queueNodes[cacheKey]; found {
			nodes = cached
		} else {
			nodes = ssn.QueueNodeFilterFn(queue, nodes)
			alloc.queueNodes[cacheKey] = nodes
		}
	}
	return alloc.nodesInScope(nodes)
}

// NecessaryCondition returns "" when the candidate may still host the pending
// tasks of the unit, and the reason when it provably cannot. It must only
// exclude: it sees the unit, the candidate and the node list verification
// would use, and must not depend on other candidates or on a dry-run.
type NecessaryCondition func(job *api.JobInfo, subJob *api.SubJobInfo, pending *util.PriorityQueue, hyperNode string, nodes []*api.NodeInfo) string

// viewNodes returns the node list the filter and rank stages use.
func (alloc *Action) viewNodes(job *api.JobInfo, hyperNode string) []*api.NodeInfo {
	if !alloc.unifiedView || job == nil {
		return alloc.session.RealNodesList[hyperNode]
	}
	return alloc.candidateNodes(alloc.session.Queues[job.Queue], hyperNode)
}

// viewShortfall is the aggregate necessary condition on the unified node
// view. It returns a reason when the usable nodes of the candidate cannot hold
// minResource, and "" otherwise (or when the view is not unified).
func (alloc *Action) viewShortfall(job *api.JobInfo, hyperNode string, minResource *api.Resource, allocatedHyperNode string) string {
	if !alloc.unifiedView || job == nil {
		return ""
	}
	all := alloc.session.RealNodesList[hyperNode]
	if len(all) == 0 {
		return ""
	}
	usable := alloc.candidateNodes(alloc.session.Queues[job.Queue], hyperNode)
	if len(usable) == 0 {
		return fmt.Sprintf("0 of %d nodes usable (queue %s node filter / usable region)", len(all), job.Queue)
	}
	if allocatedHyperNode != "" || minResource == nil {
		return ""
	}
	idle, futureIdle := api.EmptyResource(), api.EmptyResource()
	for _, node := range usable {
		idle.Add(node.Idle)
		futureIdle.Add(node.FutureIdle())
	}
	if minResource.LessEqual(idle, api.Zero) || minResource.LessEqual(futureIdle, api.Zero) {
		return ""
	}
	return fmt.Sprintf("minResource (%s) exceeds idle (%s) of the %d of %d nodes usable (queue %s node filter / usable region)",
		minResource.String(), futureIdle.String(), len(usable), len(all), job.Queue)
}

// fitUpperBound returns an upper bound on how many pending tasks of the
// worksheet can be placed in the HyperNode by resources alone, and how many
// must be placed for the SubJob to become ready or pipelined. placeable <
// needed proves the candidate infeasible; the converse proves nothing.
func (alloc *Action) fitUpperBound(job *api.JobInfo, subJob *api.SubJobInfo, worksheet *SubJobWorksheet, hyperNode string) (placeable, needed int) {
	ssn := alloc.session
	if job.ContainsSubJobPolicy() {
		needed = int(subJob.MinAvailable - subJob.ReadyTaskNum() - subJob.WaitingTaskNum() - subJob.PendingBestEffortTaskNum())
	} else {
		needed = int(job.MinAvailable - job.ReadyTaskNum() - job.WaitingTaskNum() - job.PendingBestEffortTaskNum())
	}
	if needed < 1 {
		needed = 1
	}

	type group struct {
		initReq, req *api.Resource
		count        int
	}
	groups := map[string]*group{}
	var order []string
	pending := worksheet.tasks.Clone()
	for !pending.Empty() {
		task := pending.Pop().(*api.TaskInfo)
		key := string(task.TaskRole) + "|" + task.InitResreq.String() + "|" + task.Resreq.String()
		g, found := groups[key]
		if !found {
			g = &group{initReq: task.InitResreq, req: task.Resreq}
			groups[key] = g
			order = append(order, key)
		}
		g.count++
	}

	nodes := alloc.nodesInScope(ssn.RealNodesList[hyperNode])
	if alloc.unifiedView {
		nodes = alloc.candidateNodes(ssn.Queues[job.Queue], hyperNode)
	}
	for _, key := range order {
		g := groups[key]
		fit := 0
		for _, node := range nodes {
			fit += copiesThatFit(g.initReq, g.req, node.FutureIdle())
			if fit >= g.count {
				fit = g.count
				break
			}
		}
		placeable += fit
	}
	return placeable, needed
}

// copiesThatFit returns how many identical tasks fit on a node with the given
// available resources, rounding in favour of fitting so the result never
// underestimates. A task is admitted when its InitResreq fits, but the node is
// only charged its Resreq, so the i-th copy fits when
// initReq <= available - (i-1)*req in every dimension.
func copiesThatFit(initReq, req, available *api.Resource) int {
	const tolerance = 0.1
	copies := math.MaxInt32
	for _, name := range initReq.ResourceNames() {
		first := initReq.Get(name)
		if first <= tolerance {
			continue
		}
		free := available.Get(name)
		if free+tolerance < first {
			return 0
		}
		step := req.Get(name)
		if step <= tolerance {
			continue // once the first copy fits, this dimension never runs out
		}
		if n := int(math.Floor((free-first+tolerance)/step)) + 1; n < copies {
			copies = n
		}
	}
	return copies
}

// verifyFailureReason summarises why the last dry-run of the SubJob failed.
func verifyFailureReason(job *api.JobInfo, subJob *api.SubJobInfo) string {
	names := make([]string, 0, len(subJob.Tasks))
	byName := map[string]api.TaskID{}
	for id, task := range subJob.Tasks {
		names = append(names, task.Name)
		byName[task.Name] = id
	}
	sort.Strings(names)
	for _, name := range names {
		if fitErrors := job.NodesFitErrors[byName[name]]; fitErrors != nil {
			return fmt.Sprintf("%s: %s", name, fitErrors.Error())
		}
	}
	return "gang minimum not reached"
}

// verifyRankedForSubJob is the ranked replacement for the per-layer loop of
// allocateForSubJob.
func (alloc *Action) verifyRankedForSubJob(
	subJob *api.SubJobInfo,
	subJobWorksheet *SubJobWorksheet,
	hyperNodeForJob *api.HyperNodeInfo,
	layer int,
	hyperNodes []*api.HyperNodeInfo,
	failedCandidateRejections *[]unschedulable.Rejection,
) (stmt *framework.Statement, score float64, outcome rankedOutcome) {
	ssn := alloc.session
	job := ssn.Jobs[subJob.Job]
	rejectionsBefore := len(*failedCandidateRejections)

	records, err := alloc.rankHyperNodes(string(subJob.UID), subJob, hyperNodes, false, subJobWorksheet.tasks)
	if err != nil {
		klog.ErrorS(err, "Cannot rank hyperNodes for subJob", "subJob", subJob.UID, "gradient", layer)
		return nil, 0, rankedDone
	}
	byName := make(map[string]*api.HyperNodeInfo, len(hyperNodes))
	for _, hn := range hyperNodes {
		byName[hn.Name] = hn
	}
	decision := DecisionRecord{Scope: "subJob " + string(subJob.UID), Within: hyperNodeForJob.Name, Layer: layer}
	defer func() {
		decision.Candidates = records
		alloc.trace.add(decision)
	}()

	var candidateRejectionsByHyperNode map[string][]unschedulable.Rejection
	for i := range records {
		rec := &records[i]
		hyperNode := byName[rec.HyperNode]
		if reason := alloc.viewShortfall(job, hyperNode.Name, subJob.GetMinResources(), subJob.AllocatedHyperNode); reason != "" {
			rec.Verdict = VerdictPruned
			rec.Reason = reason
			if !subJobWorksheet.tasks.Empty() {
				first := subJobWorksheet.tasks.Clone().Pop().(*api.TaskInfo)
				fitErrors := api.NewFitErrors()
				fitErrors.SetError(rec.Reason)
				fitErrors.SetHyperNode(hyperNode.Name)
				job.ResetSubJobFitErr(subJob.UID)
				job.NodesFitErrors[first.UID] = fitErrors
			}
			continue
		}
		skipped := false
		for _, condition := range alloc.necessaryConditions {
			if reason := condition(job, subJob, subJobWorksheet.tasks, hyperNode.Name, alloc.viewNodes(job, hyperNode.Name)); reason != "" {
				rec.Verdict = VerdictPruned
				rec.Reason = reason
				if !subJobWorksheet.tasks.Empty() {
					first := subJobWorksheet.tasks.Clone().Pop().(*api.TaskInfo)
					fitErrors := api.NewFitErrors()
					fitErrors.SetError(rec.Reason)
					fitErrors.SetHyperNode(hyperNode.Name)
					job.ResetSubJobFitErr(subJob.UID)
					job.NodesFitErrors[first.UID] = fitErrors
				}
				skipped = true
				break
			}
		}
		if skipped {
			continue
		}
		if alloc.fitBound {
			if placeable, needed := alloc.fitUpperBound(job, subJob, subJobWorksheet, hyperNode.Name); placeable < needed {
				rec.Verdict = VerdictPruned
				rec.Reason = fmt.Sprintf("resources fit at most %d of %d required pods", placeable, needed)
				if alloc.unifiedView {
					rec.Reason += fmt.Sprintf(" on the %d of %d nodes usable (queue %s node filter / usable region)",
						len(alloc.candidateNodes(ssn.Queues[job.Queue], hyperNode.Name)), len(ssn.RealNodesList[hyperNode.Name]), job.Queue)
				}
				// Keep the reason visible in the Job's fit errors: a pruned
				// candidate runs no predicate and would otherwise leave none.
				if !subJobWorksheet.tasks.Empty() {
					first := subJobWorksheet.tasks.Clone().Pop().(*api.TaskInfo)
					fitErrors := api.NewFitErrors()
					fitErrors.SetError(rec.Reason)
					fitErrors.SetHyperNode(hyperNode.Name)
					job.ResetSubJobFitErr(subJob.UID)
					job.NodesFitErrors[first.UID] = fitErrors
				}
				continue
			}
		}

		var candidateStmt *framework.Statement
		var worksheetCopy *SubJobWorksheet
		placementBeforeTry := captureHyperNodePlacement(job, subJob)
		candidateRejections := ssn.CollectJobRejections(job.UID, func() {
			job.ResetSubJobFitErr(subJob.UID)
			worksheetCopy = subJobWorksheet.Clone()
			candidateStmt = alloc.allocateResourcesForTasks(subJob, worksheetCopy.tasks, hyperNode.Name)
		})
		if len(candidateRejections) > 0 {
			if candidateRejectionsByHyperNode == nil {
				candidateRejectionsByHyperNode = make(map[string][]unschedulable.Rejection)
			}
			candidateRejectionsByHyperNode[hyperNode.Name] = candidateRejections
		}
		restoreHyperNodePlacement(job, subJob, placementBeforeTry)

		if candidateStmt == nil || len(candidateStmt.Operations()) == 0 {
			*failedCandidateRejections = append(*failedCandidateRejections, candidateRejections...)
			rec.Verdict = VerdictFailedVerify
			rec.Reason = verifyFailureReason(job, subJob)
			continue
		}

		if alloc.mustCollectAllRejections(candidateRejections, i+1, len(records)) {
			candidateStmt.Discard()
			*failedCandidateRejections = (*failedCandidateRejections)[:rejectionsBefore]
			rec.Reason = "winner has rejected tasks; all candidates evaluated for the unschedulable-job cache"
			return nil, 0, rankedNeedsAllCandidates
		}

		// The first candidate that verifies in rank order is the winner. Its
		// statement stays live: no Discard and no RecoverOperations.
		newAllocatedHyperNode := ssn.HyperNodes.GetLCAHyperNode(subJob.AllocatedHyperNode, hyperNode.Name)
		subJob.AllocatedHyperNode = newAllocatedHyperNode
		updateJobAllocatedHyperNodeFromSubJob(ssn, job, subJob, newAllocatedHyperNode)
		subJobWorksheet.ShallowCopyFrom(worksheetCopy)
		if len(candidateRejectionsByHyperNode) > 0 {
			hardMode, highestAllowedTier := subJob.IsHardTopologyMode()
			recordAllowedCandidateRejections(ssn, job.UID, hyperNode.Name, hardMode, highestAllowedTier, candidateRejectionsByHyperNode)
		}
		alloc.recorder.SaveSubJobDecision(subJob.Job, hyperNodeForJob.Name, subJob.UID, newAllocatedHyperNode)
		rec.Verdict = VerdictSelected
		return candidateStmt, rec.Score, rankedDone
	}
	return nil, 0, rankedLayerFailed
}

// verifyRankedForJob is the ranked replacement for the per-layer loop of
// allocateForJob. It applies to Jobs without SubGroup policy, where the
// job-level score of a candidate equals the HyperNode score of the default
// SubJob and is therefore known before any dry-run.
func (alloc *Action) verifyRankedForJob(
	job *api.JobInfo,
	jobWorksheet *JobWorksheet,
	layer int,
	hyperNodes []*api.HyperNodeInfo,
	jobHyperNodeFitErrorBaseline string,
	failedCandidateRejections *[]unschedulable.Rejection,
) (stmt *framework.Statement, outcome rankedOutcome) {
	ssn := alloc.session
	subJob := job.SubJobs[job.DefaultSubJobID()]
	rejectionsBefore := len(*failedCandidateRejections)

	var pending *util.PriorityQueue
	if worksheet := jobWorksheet.subJobWorksheets[subJob.UID]; worksheet != nil {
		pending = worksheet.tasks
	}
	records, err := alloc.rankHyperNodes(string(job.UID), subJob, hyperNodes, true, pending)
	if err != nil {
		klog.ErrorS(err, "Cannot rank hyperNodes for job", "job", job.UID, "gradient", layer)
		return nil, rankedDone
	}
	byName := make(map[string]*api.HyperNodeInfo, len(hyperNodes))
	for _, hn := range hyperNodes {
		byName[hn.Name] = hn
	}
	decision := DecisionRecord{Scope: "job " + string(job.UID), Within: "", Layer: layer}
	defer func() {
		decision.Candidates = records
		alloc.trace.add(decision)
	}()

	var candidateRejectionsByHyperNode map[string][]unschedulable.Rejection
	for i := range records {
		rec := &records[i]
		hyperNode := byName[rec.HyperNode]
		if reason := alloc.viewShortfall(job, hyperNode.Name, job.GetMinResources(), job.AllocatedHyperNode); reason != "" {
			rec.Verdict = VerdictPruned
			rec.Reason = reason
			if pending != nil && !pending.Empty() {
				first := pending.Clone().Pop().(*api.TaskInfo)
				fitErrors := api.NewFitErrors()
				fitErrors.SetError(rec.Reason)
				fitErrors.SetHyperNode(hyperNode.Name)
				job.NodesFitErrors[first.UID] = fitErrors
			}
			continue
		}
		var stmtList []*framework.Statement
		var jobWorksheetCopy *JobWorksheet
		operations := 0

		candidateRejections := ssn.CollectJobRejections(job.UID, func() {
			job.JobFitErrors = jobHyperNodeFitErrorBaseline
			job.ResetFitErr()
			jobWorksheetCopy = jobWorksheet.Clone()
			for !jobWorksheetCopy.subJobs.Empty() {
				sj := jobWorksheetCopy.subJobs.Pop().(*api.SubJobInfo)
				subJobWorksheet := jobWorksheetCopy.subJobWorksheets[sj.UID]
				subJobStmt, _ := alloc.allocateForSubJob(sj, subJobWorksheet, hyperNode, jobHyperNodeFitErrorBaseline)
				if subJobStmt != nil && len(subJobStmt.Operations()) > 0 {
					stmtList = append(stmtList, subJobStmt)
					operations += len(subJobStmt.Operations())
					if !subJobWorksheet.Empty() {
						jobWorksheetCopy.subJobs.Push(sj)
					}
					if ssn.JobReady(job) {
						break
					}
				}
			}
			alloc.recorder.RecoverSubJobStatus(job)
		})
		if len(candidateRejections) > 0 {
			if candidateRejectionsByHyperNode == nil {
				candidateRejectionsByHyperNode = make(map[string][]unschedulable.Rejection)
			}
			candidateRejectionsByHyperNode[hyperNode.Name] = candidateRejections
		}

		if operations > 0 && (ssn.JobReady(job) || ssn.JobPipelined(job)) {
			if alloc.mustCollectAllRejections(candidateRejections, i+1, len(records)) {
				for _, s := range stmtList {
					s.Discard()
				}
				*failedCandidateRejections = (*failedCandidateRejections)[:rejectionsBefore]
				rec.Reason = "winner has rejected tasks; all candidates evaluated for the unschedulable-job cache"
				return nil, rankedNeedsAllCandidates
			}
			finalStmt := framework.NewStatement(ssn)
			finalStmt.Merge(stmtList...)
			jobWorksheet.ShallowCopyFrom(jobWorksheetCopy)
			if len(candidateRejectionsByHyperNode) > 0 {
				hardMode, highestAllowedTier := job.IsHardTopologyMode()
				recordAllowedCandidateRejections(ssn, job.UID, hyperNode.Name, hardMode, highestAllowedTier, candidateRejectionsByHyperNode)
			}
			alloc.recorder.SaveJobDecision(job.UID, hyperNode.Name)
			rec.Verdict = VerdictSelected
			return finalStmt, rankedDone
		}

		*failedCandidateRejections = append(*failedCandidateRejections, candidateRejections...)
		rec.Verdict = VerdictFailedVerify
		if operations == 0 {
			rec.Reason = verifyFailureReason(job, subJob)
		} else {
			rec.Reason = "job neither ready nor pipelined"
		}
		for _, s := range stmtList {
			s.Discard()
		}
	}
	return nil, rankedLayerFailed
}

// preRankForSubGroupJob orders the job-level candidates of a SubGroup Job by
// an estimate that is available before any dry-run: the sum, over the pending
// SubJobs, of each SubJob's HyperNode score for the candidate itself. The
// exact job-level score (sum of the scores of the domains the SubJobs end up
// in) is only known after the dry-run and is still what selects the winner
// among the verified candidates.
func (alloc *Action) preRankForSubGroupJob(job *api.JobInfo, jobWorksheet *JobWorksheet, layer int, hyperNodes []*api.HyperNodeInfo) []*api.HyperNodeInfo {
	var subJobs []*api.SubJobInfo
	for queue := jobWorksheet.subJobs.Clone(); !queue.Empty(); {
		subJobs = append(subJobs, queue.Pop().(*api.SubJobInfo))
	}
	records := make([]CandidateRecord, 0, len(hyperNodes))
	for _, hn := range hyperNodes {
		rec := CandidateRecord{HyperNode: hn.Name, Tier: hn.Tier(), Verdict: VerdictNotEvaluated, Terms: map[string]float64{}}
		for _, subJob := range subJobs {
			one, err := alloc.rankHyperNodes(string(job.UID), subJob, []*api.HyperNodeInfo{hn}, true, nil)
			if err != nil {
				klog.ErrorS(err, "Cannot pre-rank hyperNodes for job", "job", job.UID, "gradient", layer)
				return hyperNodes
			}
			rec.Score += one[0].Score
			for plugin, score := range one[0].Terms {
				rec.Terms[plugin] += score
			}
		}
		records = append(records, rec)
	}
	sortRanked(string(job.UID), records)
	byName := make(map[string]*api.HyperNodeInfo, len(hyperNodes))
	for _, hn := range hyperNodes {
		byName[hn.Name] = hn
	}
	ordered := make([]*api.HyperNodeInfo, 0, len(hyperNodes))
	for i := range records {
		ordered = append(ordered, byName[records[i].HyperNode])
	}
	alloc.trace.add(DecisionRecord{Scope: "job(estimate) " + string(job.UID), Layer: layer, Candidates: records})
	return ordered
}

// selectBestNodeDeterministic picks the highest score and breaks ties with
// the task-scoped tie key.
func selectBestNodeDeterministic(task *api.TaskInfo, nodeScores map[float64][]*api.NodeInfo) (*api.NodeInfo, float64) {
	scope := string(task.UID)
	maxScore := math.Inf(-1)
	var best *api.NodeInfo
	for score, nodes := range nodeScores {
		if len(nodes) == 0 || score < maxScore {
			continue
		}
		for _, node := range nodes {
			if score > maxScore || best == nil || tieLess(scope, node.Name, best.Name) {
				best, maxScore = node, score
			}
		}
	}
	if best == nil {
		return nil, 0
	}
	return best, maxScore
}
