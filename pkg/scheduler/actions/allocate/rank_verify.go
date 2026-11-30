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
	"math/rand"
	"sort"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// This file holds the search that ranks the candidate HyperNodes of a layer
// before trying any of them, tries them in rank order and keeps the first
// trial that works. The search in allocate.go tries every candidate, discards
// every trial, scores the candidates in which the trial worked and replays the
// trial of the best one.
//
// Both searches choose the best-scored candidate in which the unit can be
// placed. They differ in the work they do: the ranked search stops at the
// first candidate that works, and the winner is not discarded and replayed.
//
// A job with SubGroup policy is the exception. The search that tries all
// scores it in a candidate by the HyperNodes its subJobs select there, which
// is known only after they were placed. It is ranked only when the
// configuration asks for that, by a score that is known before (see
// rankHyperNodesForSubGroupJob), and can then get another candidate of the
// layer than the search that tries all gives it. Among the candidates of a
// layer it then prefers one that leaves it ready to one in which it can only
// wait (see verifyRankedForJob).

// rankedHyperNode is a candidate HyperNode and the score that ranks it.
type rankedHyperNode struct {
	hyperNode *api.HyperNodeInfo
	score     float64
}

// sortRankedHyperNodes orders the candidates of one layer for a unit, higher
// scores first. Candidates with the same score follow the tie order of the unit
// when the deterministic tie-break is on. Otherwise their order is random, as
// the choice among the best candidates is random in the search that tries all.
func (alloc *Action) sortRankedHyperNodes(ranked []rankedHyperNode, unit string, job api.JobID) {
	if alloc.options.deterministicTieBreak {
		order := newTieOrder(unit, alloc.tieRounds.of(job))
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].score != ranked[j].score {
				return ranked[i].score > ranked[j].score
			}
			return order.less(ranked[i].hyperNode.Name, ranked[j].hyperNode.Name)
		})
		return
	}
	rand.Shuffle(len(ranked), func(i, j int) { ranked[i], ranked[j] = ranked[j], ranked[i] })
	sort.SliceStable(ranked, func(i, j int) bool { return ranked[i].score > ranked[j].score })
}

// describeRanked lists the candidates in rank order with their scores.
func describeRanked(ranked []rankedHyperNode) string {
	var description strings.Builder
	for i, candidate := range ranked {
		if i > 0 {
			description.WriteString(", ")
		}
		description.WriteString(candidate.hyperNode.Name)
		description.WriteString("=")
		description.WriteString(strconv.FormatFloat(candidate.score, 'g', -1, 64))
	}
	return description.String()
}

// rankHyperNodesForSubJob scores the candidates of one layer for the subJob and
// returns them in rank order. The candidates are scored together, as the search
// that tries all scores the candidates in which the subJob could be placed.
//
// A single candidate needs no rank. A caller that does not read the score
// (needScore is false) has ranked hyperNodeForJob: a single candidate is then
// either that HyperNode, which the caller scored on its own, or a HyperNode the
// job is known not to fit (see untriedHyperNodeInside). It is returned without
// being scored, and scored is false.
//
// ok is false when the candidates cannot be ranked: the plugins fail to score
// them, or a score is not usable (see rankable). The caller then searches the
// layer the way that tries all, which asks for the scores only once the subJob
// fits a candidate.
func (alloc *Action) rankHyperNodesForSubJob(
	subJob *api.SubJobInfo,
	hyperNodeForJob *api.HyperNodeInfo,
	hyperNodes []*api.HyperNodeInfo,
	needScore bool,
) (ranked []rankedHyperNode, scored, ok bool) {
	if !needScore && len(hyperNodes) == 1 {
		return []rankedHyperNode{{hyperNode: hyperNodes[0]}}, false, true
	}

	ssn := alloc.session
	view := alloc.nodeViewFor(subJob.Job)
	nodes := make(map[string][]*api.NodeInfo, len(hyperNodes))
	for _, hyperNode := range hyperNodes {
		nodes[hyperNode.Name] = view.rankNodes(hyperNode.Name)
	}
	hyperNodesByScore, err := util.PrioritizeHyperNodes(nodes, subJob, ssn.HyperNodeOrderMapFn)
	if err != nil {
		klog.ErrorS(err, "Cannot rank hyperNodes for subJob, trying all of them", "job", subJob.Job, "subJob", subJob.UID,
			"within", hyperNodeForJob.Name)
		return nil, false, false
	}
	scores := make(map[string]float64, len(hyperNodes))
	for score, names := range hyperNodesByScore {
		for _, name := range names {
			scores[name] = score
		}
	}
	ranked = make([]rankedHyperNode, 0, len(hyperNodes))
	for _, hyperNode := range hyperNodes {
		score := scores[hyperNode.Name]
		if !rankable(score) {
			klog.V(4).InfoS("Not ranking hyperNodes for subJob, trying all of them: a hyperNode has no usable score",
				"job", subJob.Job, "subJob", subJob.UID, "hyperNode", hyperNode.Name, "score", strconv.FormatFloat(score, 'g', -1, 64))
			return nil, false, false
		}
		ranked = append(ranked, rankedHyperNode{hyperNode: hyperNode, score: score})
	}
	alloc.sortRankedHyperNodes(ranked, string(subJob.UID), subJob.Job)
	if klog.V(4).Enabled() {
		klog.V(4).InfoS("Ranked hyperNodes for subJob", "job", subJob.Job, "subJob", subJob.UID,
			"within", hyperNodeForJob.Name, "ranked", describeRanked(ranked))
	}
	return ranked, true, true
}

// rankHyperNodesForJob scores the candidates of one layer for a job that has no
// SubGroup policy and returns them in rank order. unfitLayers are the layers
// that were ranked before this one: the job fits none of their candidates.
//
// The search that tries all scores such a job in a candidate by the score its
// only subJob gets for the HyperNode it is placed in inside the candidate. When
// that is the candidate itself, it is scored on its own there, so each
// candidate is scored on its own here.
//
// ok is false when this rank is not known to be the one of the search that
// tries all, and the caller then searches the layer that way:
//   - a candidate holds a smaller HyperNode that the subJob is tried in before
//     the candidate itself and that the job is not known not to fit. The score
//     of the job in the candidate would be the score of that HyperNode;
//   - the plugins fail to score a candidate, or its score is not usable (see
//     rankable). The search that tries all loses only such candidates, and
//     only when the job fits them.
func (alloc *Action) rankHyperNodesForJob(
	job *api.JobInfo,
	subJob *api.SubJobInfo,
	hyperNodes []*api.HyperNodeInfo,
	unfitLayers [][]*api.HyperNodeInfo,
) (ranked []rankedHyperNode, ok bool) {
	if candidate, inner, found := alloc.untriedHyperNodeInside(subJob, hyperNodes, unfitLayers); found {
		klog.V(4).InfoS("Not ranking hyperNodes for job, trying all of them: a candidate holds a hyperNode the job was not tried in",
			"job", job.UID, "candidate", candidate, "hyperNode", inner)
		return nil, false
	}

	ssn := alloc.session
	view := alloc.nodeViewFor(job.UID)
	ranked = make([]rankedHyperNode, 0, len(hyperNodes))
	for _, hyperNode := range hyperNodes {
		nodes := map[string][]*api.NodeInfo{hyperNode.Name: view.rankNodes(hyperNode.Name)}
		hyperNodesByScore, err := util.PrioritizeHyperNodes(nodes, subJob, ssn.HyperNodeOrderMapFn)
		if err != nil {
			klog.ErrorS(err, "Cannot rank hyperNodes for job, trying all of them", "job", job.UID, "hyperNode", hyperNode.Name)
			return nil, false
		}
		for score := range hyperNodesByScore {
			if !rankable(score) {
				klog.V(4).InfoS("Not ranking hyperNodes for job, trying all of them: a hyperNode has no usable score",
					"job", job.UID, "hyperNode", hyperNode.Name, "score", strconv.FormatFloat(score, 'g', -1, 64))
				return nil, false
			}
			ranked = append(ranked, rankedHyperNode{hyperNode: hyperNode, score: score})
		}
	}
	alloc.sortRankedHyperNodes(ranked, string(job.UID), job.UID)
	if klog.V(4).Enabled() {
		klog.V(4).InfoS("Ranked hyperNodes for job", "job", job.UID, "ranked", describeRanked(ranked))
	}
	return ranked, true
}

// untriedHyperNodeInside looks for a HyperNode that the search for the subJob
// inside one of the candidates tries before the candidate itself, other than
// the candidates of unfitLayers. The subJob is the only one of its job, so it
// fits none of those: the ranked search tried the job in each of them, which
// tried the subJob in it and in every HyperNode the subJob is searched in
// inside it. A layer that was searched by trying all is not among them: a
// candidate can also fail there because it could not be scored.
func (alloc *Action) untriedHyperNodeInside(
	subJob *api.SubJobInfo,
	hyperNodes []*api.HyperNodeInfo,
	unfitLayers [][]*api.HyperNodeInfo,
) (candidate, inner string, found bool) {
	ssn := alloc.session
	var minResource *api.Resource
	var unfit sets.Set[string]
	for _, hyperNode := range hyperNodes {
		if len(hyperNode.Children) == 0 {
			continue // nothing smaller inside
		}
		if minResource == nil {
			minResource = subJob.GetMinResources()
			unfit = sets.New[string]()
			for _, layer := range unfitLayers {
				for _, tried := range layer {
					unfit.Insert(tried.Name)
				}
			}
		}
		// The same candidates as allocateForSubJob finds inside the HyperNode.
		gradients, _ := ssn.HyperNodeGradientForSubJobFn(subJob, hyperNode, api.PurposeAllocate)
		view := alloc.nodeViewFor(subJob.Job)
		gradients, _ = view.withoutExcludedHyperNodes(gradients, nil)
		gradients, _ = view.filterGradientsByMinResource(gradients, minResource, subJob.AllocatedHyperNode)
		for _, layer := range gradients {
			for _, smaller := range layer {
				if smaller.Name != hyperNode.Name && !unfit.Has(smaller.Name) {
					return hyperNode.Name, smaller.Name, true
				}
			}
		}
	}
	return "", "", false
}

// rankHyperNodesForSubGroupJob scores the candidates of one layer for a job
// with SubGroup policy and returns them in rank order.
//
// The search that tries all scores such a job in a candidate by the HyperNodes
// its subJobs select inside the candidate, which is known only after they were
// placed. The rank is by what is known before: the sum of the scores that the
// subJobs of the worksheet, those with tasks left to place, give the candidate
// itself, each asked about it on its own. That scores the candidate as what
// holds the job as a whole, so the first candidate in rank order that the job
// fits need not be the one the search that tries all chooses.
//
// Every subJob of the worksheet counts, whether or not the job needs it to
// become ready: the candidate that is chosen is where the rest of the job is
// placed later.
//
// A single candidate needs no rank and is not scored.
//
// ok is false when the candidates cannot be ranked: the plugins fail to score
// a candidate for a subJob, or a score is not usable (see rankable). The
// caller then searches the layer the way that tries all.
func (alloc *Action) rankHyperNodesForSubGroupJob(
	job *api.JobInfo,
	jobWorksheet *JobWorksheet,
	hyperNodes []*api.HyperNodeInfo,
) (ranked []rankedHyperNode, ok bool) {
	if len(hyperNodes) == 1 {
		return []rankedHyperNode{{hyperNode: hyperNodes[0]}}, true
	}

	// The scores are added up in one order for all candidates and in every
	// session, so that the same scores give the same sum.
	subJobs := make([]*api.SubJobInfo, 0, jobWorksheet.subJobs.Len())
	for item := range jobWorksheet.subJobs.All() {
		subJobs = append(subJobs, item.(*api.SubJobInfo))
	}
	sort.Slice(subJobs, func(i, j int) bool { return subJobs[i].UID < subJobs[j].UID })

	ssn := alloc.session
	view := alloc.nodeViewFor(job.UID)
	ranked = make([]rankedHyperNode, 0, len(hyperNodes))
	for _, hyperNode := range hyperNodes {
		nodes := map[string][]*api.NodeInfo{hyperNode.Name: view.rankNodes(hyperNode.Name)}
		candidate := rankedHyperNode{hyperNode: hyperNode}
		for _, subJob := range subJobs {
			hyperNodesByScore, err := util.PrioritizeHyperNodes(nodes, subJob, ssn.HyperNodeOrderMapFn)
			if err != nil {
				klog.ErrorS(err, "Cannot rank hyperNodes for job, trying all of them", "job", job.UID, "subJob", subJob.UID,
					"hyperNode", hyperNode.Name)
				return nil, false
			}
			for score := range hyperNodesByScore {
				if !rankable(score) {
					klog.V(4).InfoS("Not ranking hyperNodes for job, trying all of them: a hyperNode has no usable score",
						"job", job.UID, "subJob", subJob.UID, "hyperNode", hyperNode.Name, "score", strconv.FormatFloat(score, 'g', -1, 64))
					return nil, false
				}
				candidate.score += score
			}
		}
		ranked = append(ranked, candidate)
	}
	alloc.sortRankedHyperNodes(ranked, string(job.UID), job.UID)
	if klog.V(4).Enabled() {
		klog.V(4).InfoS("Ranked hyperNodes for job", "job", job.UID, "ranked", describeRanked(ranked))
	}
	return ranked, true
}

// rankable tells whether a score can rank a candidate. The search that tries
// all never chooses a candidate that scores negative infinity or not a number,
// and gives up the unit when such candidates are the only ones it fits, so a
// layer that holds one is left to that search.
func rankable(score float64) bool {
	return score > math.Inf(-1)
}

// verifyRankedForSubJob tries to place the subJob in the ranked candidates of
// one layer in rank order and keeps the first trial that works:
// its statement stays applied to the session. It returns that statement and the
// score of its HyperNode, or a nil statement when the subJob fits none of the
// candidates. The rejections of the candidates that failed are added to failed.
// scored tells whether the candidates carry a score; without one the returned
// score is zero. The verdicts of the candidates are noted for the decision
// record of the search.
func (alloc *Action) verifyRankedForSubJob(
	job *api.JobInfo,
	subJob *api.SubJobInfo,
	subJobWorksheet *SubJobWorksheet,
	hyperNodeForJob *api.HyperNodeInfo,
	ranked []rankedHyperNode,
	scored bool,
	failed *[]unschedulable.Rejection,
	search *subJobSearch,
	verdicts *layerVerdicts,
) (*framework.Statement, float64) {
	diagnosis := newTrialDiagnosis(job, maps.Keys(subJob.Tasks), ranked)
	var rejectionsByHyperNode map[string][]unschedulable.Rejection
	for i, candidate := range ranked {
		trial := alloc.trySubJobInHyperNode(job, subJob, subJobWorksheet, candidate.hyperNode)
		if len(trial.rejections) > 0 {
			if rejectionsByHyperNode == nil {
				rejectionsByHyperNode = make(map[string][]unschedulable.Rejection)
			}
			rejectionsByHyperNode[candidate.hyperNode.Name] = trial.rejections
		}
		restoreHyperNodePlacement(job, subJob, trial.placementBefore)

		if trial.statement == nil || len(trial.statement.Operations()) == 0 {
			*failed = append(*failed, trial.rejections...)
			diagnosis.observeSubJob(candidate.hyperNode.Name, subJob.UID)
			search.failedTrial(job, verdicts, i, trial)
			continue
		}
		search.fits(verdicts, i, true)

		hardMode, highestAllowedTier := subJob.IsHardTopologyMode()
		alloc.markUncacheableForUntried(job.UID, candidate.hyperNode.Name, ranked[i+1:], hardMode, highestAllowedTier)
		keepSubJobWinner(job, subJob)
		subJobWorksheet.ShallowCopyFrom(trial.worksheet)
		newAllocatedHyperNode := alloc.adoptSubJobWinner(job, subJob, hyperNodeForJob, candidate.hyperNode.Name, rejectionsByHyperNode)
		if scored {
			klog.V(3).InfoS("Allocate subJob to hyperNode success", "subJob", subJob.UID,
				"hyperNode", candidate.hyperNode.Name, "score", candidate.score, "newAllocatedHyperNode", newAllocatedHyperNode)
		} else {
			klog.V(3).InfoS("Allocate subJob to hyperNode success", "subJob", subJob.UID,
				"hyperNode", candidate.hyperNode.Name, "newAllocatedHyperNode", newAllocatedHyperNode)
		}
		return trial.statement, candidate.score
	}
	diagnosis.restoreSubJob(subJob.UID)
	return nil, 0
}

// verifyRankedForJob tries to place the job in the ranked candidates of one
// layer in rank order and keeps the first trial that works: the tasks it
// placed stay allocated in the returned statement, which holds the statements
// of all subJobs the trial placed. It returns nil when the job fits none of
// the candidates. The rejections of the candidates that failed are added to
// failed.
//
// A trial works when it leaves the job ready, or pipelined: waiting for
// resources that are being released. A job without SubGroup policy is ranked
// by the score the search that tries all chooses by, so its first trial that
// works is the one that search chooses, ready or not. A job with SubGroup
// policy is ranked by another score (see rankHyperNodesForSubGroupJob), which
// can put a candidate in which the job can only wait before one in which it
// is ready, where the search that tries all chooses the latter. Such a job
// therefore keeps the first trial that leaves it ready. A trial that leaves
// it waiting is discarded while the layer has other candidates, and the
// candidates in which it could wait are tried again, in rank order, once no
// candidate of the layer made it ready.
//
// A second trial need not repeat the first one: the choice among HyperNodes
// or nodes that score the same can be random, and a task evaluates a sample
// of the nodes of a large HyperNode. When no second trial works, the job is
// left waiting where the first trial in the first of those candidates placed
// it (see waitingTrial), as the search that tries all replays the trial it
// chose. A layer in which a trial of the job works is so never given up.
//
// The verdicts of the candidates are noted for the decision record of the
// search.
func (alloc *Action) verifyRankedForJob(
	job *api.JobInfo,
	jobWorksheet *JobWorksheet,
	ranked []rankedHyperNode,
	jobHyperNodeFitErrorBaseline string,
	failed *[]unschedulable.Rejection,
	retryNotes *orderRetryNotes,
	verdicts *layerVerdicts,
) *framework.Statement {
	// The candidate has its rank, so the score of its trial is not read. The
	// only subJob of a job without SubGroup policy then needs no score where it
	// has a single candidate (see rankHyperNodesForSubJob). The subJobs of a
	// job with SubGroup policy are scored there as in the search that tries
	// all: the rank of the candidate says nothing about the HyperNodes they
	// select inside it, and one without a usable score must not be used.
	needScore := job.ContainsSubJobPolicy()
	preferReady := job.ContainsSubJobPolicy() && len(ranked) > 1
	diagnosis := newTrialDiagnosis(job, maps.Keys(job.Tasks), ranked)
	var rejectionsByHyperNode map[string][]unschedulable.Rejection

	// try runs the trial of the job in the candidate and tells whether it
	// works. The rejections of a candidate that is tried again replace those
	// of its first trial.
	try := func(candidate rankedHyperNode) (jobTrial, bool) {
		trial := alloc.tryJobInHyperNode(job, jobWorksheet, candidate.hyperNode, jobHyperNodeFitErrorBaseline, needScore, nil)
		delete(rejectionsByHyperNode, candidate.hyperNode.Name)
		if len(trial.rejections) > 0 {
			if rejectionsByHyperNode == nil {
				rejectionsByHyperNode = make(map[string][]unschedulable.Rejection)
			}
			rejectionsByHyperNode[candidate.hyperNode.Name] = trial.rejections
		}
		return trial, alloc.jobTrialSucceeded(job, trial)
	}
	// A job with SubGroup policy can have placed some of its subJobs and
	// still be neither ready nor pipelined. The only subJob of a job without
	// it is ready or pipelined exactly when the job is, so its failed trial
	// has nothing left to discard.
	discard := func(candidate rankedHyperNode, trial jobTrial) {
		for _, stmt := range trial.statements {
			stmt.Discard()
		}
		diagnosis.observeJob(candidate.hyperNode.Name)
	}
	// untried are the candidates of the layer that were not tried.
	keep := func(candidate rankedHyperNode, trial jobTrial, untried []rankedHyperNode) *framework.Statement {
		hardMode, highestAllowedTier := job.IsHardTopologyMode()
		alloc.markUncacheableForUntried(job.UID, candidate.hyperNode.Name, untried, hardMode, highestAllowedTier)
		keepJobWinner(job)
		finalStmt := framework.NewStatement(alloc.session)
		finalStmt.Merge(trial.statements...)
		jobWorksheet.ShallowCopyFrom(trial.worksheet)
		alloc.adoptJobWinner(job, candidate.hyperNode.Name, rejectionsByHyperNode)
		return finalStmt
	}

	// waiting are the candidates in which the job could only wait, with the
	// nominations their trials began with and their places in the rank.
	type waitingCandidate struct {
		rankedHyperNode
		nominations nominations
		place       int
	}
	var waiting []waitingCandidate
	// firstWaiting is what the trial in the first of them left.
	var firstWaiting *waitingTrial
	for i, candidate := range ranked {
		var before nominations
		if preferReady {
			before = captureNominations(jobWorksheet)
		}
		trial, works := try(candidate)
		if !works {
			*failed = append(*failed, trial.rejections...)
			retryNotes.failedTrial(candidate.hyperNode, trial)
			discard(candidate, trial)
			alloc.decisions.failedTrial(job, verdicts, i)
			continue
		}
		// The trial in the last candidate is kept when it is the only one in
		// which the job can wait: there is nothing left to prefer to it.
		if preferReady && !alloc.session.JobReady(job) && (i+1 < len(ranked) || len(waiting) > 0) {
			if len(waiting) == 0 {
				firstWaiting = alloc.rememberWaitingTrial(job, trial, before)
			}
			waiting = append(waiting, waitingCandidate{rankedHyperNode: candidate, nominations: before, place: i})
			discard(candidate, trial)
			verdicts.set(i, verdictWaiting, "")
			continue
		}
		verdicts.selected(i)
		return keep(candidate, trial, ranked[i+1:])
	}
	// The trials in between can have dropped a nomination the first trial of
	// the candidate placed tasks by. Trying the candidate again starts from
	// what that trial started from. What that trial decided for the subJobs
	// must not be taken for a decision of the second one.
	for _, candidate := range waiting {
		candidate.nominations.restore()
		alloc.recorder.ClearSubJobDecisions(job.UID, candidate.hyperNode.Name)
		trial, works := try(candidate.rankedHyperNode)
		if works {
			verdicts.selected(candidate.place)
			return keep(candidate.rankedHyperNode, trial, nil)
		}
		*failed = append(*failed, trial.rejections...)
		retryNotes.failedTrial(candidate.hyperNode, trial)
		discard(candidate.rankedHyperNode, trial)
		alloc.decisions.failedTrial(job, verdicts, candidate.place)
	}
	// No second trial placed the job. It waits where its first trial in the
	// best-ranked of those candidates left it.
	if firstWaiting != nil {
		candidate := waiting[0]
		stmt, err := firstWaiting.replay(alloc)
		if err == nil {
			klog.V(3).InfoS("Job waits as its first trial in hyperNode left it: no second trial placed it", "job", job.UID,
				"hyperNode", candidate.hyperNode.Name, "triedAgain", len(waiting))
			// The two trials of a candidate ended differently, so what the
			// session recorded does not tell what keeps the job from being
			// scheduled.
			alloc.session.MarkJobUncacheable(job.UID)
			// The candidate is selected as one in which the job waits.
			verdicts.set(candidate.place, verdictWaiting, "")
			verdicts.selected(candidate.place)
			return keep(candidate.rankedHyperNode, jobTrial{statements: []*framework.Statement{stmt}, worksheet: firstWaiting.worksheet}, nil)
		}
		klog.ErrorS(err, "Failed to place job again as its first trial in hyperNode did", "job", job.UID, "hyperNode", candidate.hyperNode.Name)
	}
	diagnosis.restoreJob()
	return nil
}

// waitingTrial is what a trial of a job left that made the job wait, kept
// before the trial is discarded: the tasks it placed and everything else it
// wrote that a trial after it can change. With it the job is left as that
// trial left it, whatever the trials after it did (see replay).
type waitingTrial struct {
	job *api.JobInfo
	// operations are the placements of the trial, in the order it made them.
	operations *framework.Statement
	// worksheet holds the subJobs and tasks that remain after the trial.
	worksheet *JobWorksheet
	// jobFitErrors and nodesFitErrors are what the trial reports about the
	// job and about the tasks it did not place.
	jobFitErrors   string
	nodesFitErrors map[api.TaskID]*api.FitErrors
	// podNodes are the nodes that the trials so far wrote into the pods of
	// the tasks, and placements the HyperNodes they wrote into the tasks.
	podNodes   map[api.TaskID]string
	placements map[api.TaskID]string
	// nominations are those the trial left of the ones it began with: a
	// trial drops the nominations it cannot use.
	nominations nominations
	// decisions is what the trials so far decided for the subJobs.
	decisions map[string]map[api.SubJobID]string
}

// rememberWaitingTrial keeps what the trial left. The statements of the trial
// must still be applied to the session. before are the nominations the trial
// began with.
func (alloc *Action) rememberWaitingTrial(job *api.JobInfo, trial jobTrial, before nominations) *waitingTrial {
	left := &waitingTrial{
		job:            job,
		operations:     framework.SaveOperations(trial.statements...),
		worksheet:      trial.worksheet,
		jobFitErrors:   job.JobFitErrors,
		nodesFitErrors: maps.Clone(job.NodesFitErrors),
		podNodes:       make(map[api.TaskID]string, len(job.Tasks)),
		placements:     make(map[api.TaskID]string, len(job.Tasks)),
		nominations:    before.current(),
		decisions:      alloc.recorder.SnapshotSubJobDecisions(job.UID),
	}
	for id, task := range job.Tasks {
		left.placements[id] = task.JobAllocatedHyperNode
		if task.Pod != nil {
			left.podNodes[id] = task.Pod.Spec.NodeName
		}
	}
	return left
}

// replay places the tasks again that the trial placed, on the same nodes, and
// leaves the job, its tasks, the nominations and the Recorder as the trial
// left them. The trials after it must have been discarded. The placed tasks
// stay allocated in the returned statement.
//
// Nothing is tried: the plugins are not asked whether a task fits its node,
// and their event handlers are told of every task that is placed, as when the
// search that tries all replays the trial it chose. When a handler refuses a
// task, the tasks that were placed again are taken off their nodes and an
// error is returned.
func (left *waitingTrial) replay(alloc *Action) (*framework.Statement, error) {
	job := left.job
	// A handler reads the node of a task that waits from its pod.
	for id, node := range left.podNodes {
		if task, found := job.Tasks[id]; found && task.Pod != nil {
			task.Pod.Spec.NodeName = node
		}
	}
	stmt := framework.NewStatement(alloc.session)
	if err := stmt.RecoverOperations(left.operations); err != nil {
		stmt.Discard()
		return nil, err
	}
	job.JobFitErrors = left.jobFitErrors
	job.NodesFitErrors = left.nodesFitErrors
	for id, task := range job.Tasks {
		task.JobAllocatedHyperNode = left.placements[id]
	}
	left.nominations.restore()
	alloc.recorder.RestoreSubJobDecisions(job.UID, left.decisions)
	return stmt, nil
}

// nominations holds what preemption nominated for the subJobs of a job that
// have tasks left to place: a HyperNode for a subJob and a node for each of its
// tasks. A trial of a subJob that cannot use its nomination drops it for good
// (see allocateFromNomination).
type nominations struct {
	hyperNodes map[*api.SubJobInfo]string
	nodes      map[*api.TaskInfo]string
}

// captureNominations returns the nominations of the subJobs of the worksheet.
func captureNominations(jobWorksheet *JobWorksheet) nominations {
	var captured nominations
	for item := range jobWorksheet.subJobs.All() {
		subJob := item.(*api.SubJobInfo)
		if subJob.NominatedHyperNode == "" {
			continue
		}
		if captured.hyperNodes == nil {
			captured.hyperNodes = make(map[*api.SubJobInfo]string)
			captured.nodes = make(map[*api.TaskInfo]string)
		}
		captured.hyperNodes[subJob] = subJob.NominatedHyperNode
		for item := range jobWorksheet.subJobWorksheets[subJob.UID].tasks.All() {
			if task := item.(*api.TaskInfo); task.Pod != nil && task.Pod.Status.NominatedNodeName != "" {
				captured.nodes[task] = task.Pod.Status.NominatedNodeName
			}
		}
	}
	return captured
}

// restore gives the subJobs and their tasks the nominations that were captured.
func (n nominations) restore() {
	for subJob, hyperNode := range n.hyperNodes {
		subJob.NominatedHyperNode = hyperNode
	}
	for task, node := range n.nodes {
		task.Pod.Status.NominatedNodeName = node
	}
}

// current returns what the subJobs and tasks of the captured nominations are
// nominated to at present: nothing, where the nomination was dropped.
func (n nominations) current() nominations {
	var current nominations
	if n.hyperNodes == nil {
		return current
	}
	current.hyperNodes = make(map[*api.SubJobInfo]string, len(n.hyperNodes))
	current.nodes = make(map[*api.TaskInfo]string, len(n.nodes))
	for subJob := range n.hyperNodes {
		current.hyperNodes[subJob] = subJob.NominatedHyperNode
	}
	for task := range n.nodes {
		current.nodes[task] = task.Pod.Status.NominatedNodeName
	}
	return current
}

// markUncacheableForUntried keeps the job out of the unschedulable job cache
// when the search stopped at bestHyperNode before trying candidates that later
// searches can still use. The search that tries all records the rejections of
// those candidates; without them a cached record could miss the event that
// makes the rest of the job schedulable.
func (alloc *Action) markUncacheableForUntried(job api.JobID, bestHyperNode string, untried []rankedHyperNode, hardTopology bool, highestAllowedTier int) {
	for _, candidate := range untried {
		if candidateStaysReachable(alloc.session, bestHyperNode, candidate.hyperNode.Name, hardTopology, highestAllowedTier) {
			alloc.session.MarkJobUncacheable(job)
			return
		}
	}
}

// trialDiagnosis keeps, while the candidates of one layer are tried in rank
// order, what trying them in the order of their names leaves behind when all of
// them fail. The search that tries all works in that order, and the messages
// about an unschedulable job are built from what the last trial left: the fit
// errors of the trial in the candidate with the greatest name and, for each
// task, the last transaction of the trial in the candidate with the greatest
// name that placed the task. Restoring this after a failed layer keeps those
// messages the same whichever order the candidates were tried in.
//
// A layer of one candidate has one order, so it needs no diagnosis: the methods
// do nothing on a nil receiver.
type trialDiagnosis struct {
	job *api.JobInfo
	// tasks are the tasks the trials of the layer can place.
	tasks []api.TaskID
	// greatest is the greatest name among the candidates of the layer.
	greatest string

	// fitErrors and jobFitErrors are what the trial in the greatest candidate
	// left. A layer that failed has tried it.
	fitErrors    map[api.TaskID]*api.FitErrors
	jobFitErrors string

	// seen holds, by the index of the task, its last transaction when the
	// trials were observed last.
	seen []*api.TransactionContext
	// left holds, by the index of the task, the last transaction left by the
	// trial in the candidate with the greatest name that discarded the task.
	left []namedTransaction
}

// namedTransaction is a last transaction and the candidate whose trial left it.
type namedTransaction struct {
	hyperNode   string
	transaction *api.TransactionContext
}

func newTrialDiagnosis(job *api.JobInfo, tasks func(yield func(api.TaskID) bool), ranked []rankedHyperNode) *trialDiagnosis {
	if len(ranked) < 2 {
		return nil
	}
	diagnosis := &trialDiagnosis{job: job}
	for id := range tasks {
		var seen *api.TransactionContext
		if task, found := job.Tasks[id]; found {
			seen = task.LastTransaction
		}
		diagnosis.tasks = append(diagnosis.tasks, id)
		diagnosis.seen = append(diagnosis.seen, seen)
	}
	for _, candidate := range ranked {
		diagnosis.greatest = max(diagnosis.greatest, candidate.hyperNode.Name)
	}
	return diagnosis
}

// observeTransactions notes which tasks the trial in the candidate discarded.
// A discard gives a task a new last transaction.
func (d *trialDiagnosis) observeTransactions(hyperNode string) {
	for i, id := range d.tasks {
		task, found := d.job.Tasks[id]
		if !found || task.LastTransaction == d.seen[i] {
			continue
		}
		d.seen[i] = task.LastTransaction
		if d.left == nil {
			d.left = make([]namedTransaction, len(d.tasks))
		}
		if d.left[i].hyperNode > hyperNode {
			continue
		}
		d.left[i] = namedTransaction{hyperNode: hyperNode, transaction: task.LastTransaction}
	}
}

// observeSubJob notes what the failed trial of a subJob in the candidate left.
func (d *trialDiagnosis) observeSubJob(hyperNode string, subJob api.SubJobID) {
	if d == nil {
		return
	}
	d.observeTransactions(hyperNode)
	if hyperNode != d.greatest {
		return
	}
	d.fitErrors = make(map[api.TaskID]*api.FitErrors)
	for id, fitErrors := range d.job.NodesFitErrors {
		if d.job.TaskToSubJob[id] == subJob {
			d.fitErrors[id] = fitErrors
		}
	}
}

// observeJob notes what the failed trial of the job in the candidate left.
func (d *trialDiagnosis) observeJob(hyperNode string) {
	if d == nil {
		return
	}
	d.observeTransactions(hyperNode)
	if hyperNode != d.greatest {
		return
	}
	d.fitErrors = maps.Clone(d.job.NodesFitErrors)
	d.jobFitErrors = d.job.JobFitErrors
}

// restoreTransactions gives every task the last transaction that trying the
// candidates in the order of their names would have left.
func (d *trialDiagnosis) restoreTransactions() {
	for i, left := range d.left {
		if left.hyperNode == "" {
			continue
		}
		if task, found := d.job.Tasks[d.tasks[i]]; found {
			task.LastTransaction = left.transaction
		}
	}
}

// restoreSubJob leaves the subJob as trying the candidates of the failed layer
// in the order of their names would have left it.
func (d *trialDiagnosis) restoreSubJob(subJob api.SubJobID) {
	if d == nil {
		return
	}
	d.restoreTransactions()
	d.job.ResetSubJobFitErr(subJob)
	maps.Copy(d.job.NodesFitErrors, d.fitErrors)
}

// restoreJob leaves the job as trying the candidates of the failed layer in the
// order of their names would have left it.
func (d *trialDiagnosis) restoreJob() {
	if d == nil {
		return
	}
	d.restoreTransactions()
	d.job.NodesFitErrors = d.fitErrors
	d.job.JobFitErrors = d.jobFitErrors
}

// keepSubJobWinner drops the last transactions of the tasks that the kept trial
// of the subJob placed. A placed task reports its placement unless it has a
// last transaction, which takes precedence; any it has was left by an earlier
// trial that was discarded and names a node the task is not placed on. A
// statement that is committed clears them too, but the statement of a job that
// waits for resources to be released is not committed.
//
// The tasks the trial did not place keep theirs: the search for the job goes
// on, and when it fails the messages are built from them.
func keepSubJobWinner(job *api.JobInfo, subJob *api.SubJobInfo) {
	for id := range subJob.Tasks {
		task, found := job.Tasks[id]
		if found && (task.Status == api.Allocated || task.Status == api.Pipelined) {
			task.ClearLastTxContext()
		}
	}
}

// keepJobWinner drops the last transactions of all tasks of the job. The kept
// trial ends the search for the job, and every last transaction was left by a
// trial that was discarded: a task the kept trial placed reports its placement,
// and a task it did not place reports why it does not fit the chosen HyperNode
// rather than a node of a HyperNode that was not chosen.
func keepJobWinner(job *api.JobInfo) {
	for _, task := range job.Tasks {
		task.ClearLastTxContext()
	}
}
