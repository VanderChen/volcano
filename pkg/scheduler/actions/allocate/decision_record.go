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
	"fmt"
	"slices"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/metrics"
)

// This file holds the decision record: what the search of a job for a
// HyperNode, and the searches of its subJobs inside the candidates of the job,
// decided about every candidate. The record is a by-product of the search. It
// changes nothing about which HyperNode is chosen, which trials are made or
// what the plugins are called with. It is not the Recorder of recorder.go,
// which keeps the HyperNodes that the trials decide for the subJobs of a job
// until they are written to the job.
//
// Every candidate of a search gets exactly one verdict:
//
//   - selected: the trial in the candidate works and is kept;
//   - failed verification: the unit was tried in the candidate and does not
//     fit it;
//   - skipped by resources: the candidate was not tried, because its
//     resources cannot hold the unit (see fit_bound.go). A candidate of a job
//     counts as skipped when its trial tried no subJob in any HyperNode and
//     left one out at least for the resources;
//   - not evaluated: the search ended before it came to the candidate, which
//     is ranked after the winner or is in a later layer;
//   - not selected: the unit fits the candidate, and another one was chosen.
//     That happens in a layer that is searched by trying all candidates, and
//     to a candidate in which a job with SubGroup policy could only wait when
//     another candidate of the layer made it ready or was tried before it.
//
// The HyperNodes that were removed before the candidates were ranked are
// counted apart, by the step that removed them.
//
// What is kept is bounded. The record of a session is built anew by every
// Execute and holds, for a job, the last search of the job: the counts of
// the verdicts by tier, which are always exact, the winner, and the counts of
// the searches of its subJobs. While a job is searched, at most
// maxDecisionRows candidates that were left before the winner are kept with
// their reasons, for the line that is logged when the job is placed; they are
// dropped when the search ends. A reason is made a text only for a line that
// shows it. A job is never pointed to: a record does not keep the session
// alive.
//
// The record is read in three places. A job that is not placed reports the
// counts of its own search, by tier, as the summary of the search (see
// api.JobInfo.SearchSummary). Every search is counted by the hypernode_search
// metrics. A job that is placed logs its decision at verbosity 3, and at
// verbosity 4 every layer of a search logs the verdict of each candidate.

const (
	// maxDecisionRows is how many of the candidates that were left before
	// the winner a decision keeps with their reasons, for the log.
	maxDecisionRows = 16
	// maxLayerTableRows is how many candidates of a layer the line with the
	// verdicts of the layer lists.
	maxLayerTableRows = 256
	// maxDecisionDetail is the length in bytes that the reason of a
	// candidate is cut to in the log.
	maxDecisionDetail = 256
	// maxSummaryTiers is how many tiers the summary of a search names: the
	// narrowest ones.
	maxSummaryTiers = 8
	// maxSummaryLength is the length in bytes that the summary of a search
	// is cut to: the names of the tiers are given by the cluster.
	maxSummaryLength = 512
)

// passedOverForAnother is the reason of a candidate of a layer that is
// searched by trying all, which the unit fits and which was not chosen.
const passedOverForAnother = "another candidate was selected"

// searchVerdict is how a search left a candidate HyperNode.
type searchVerdict uint8

const (
	// verdictUndecided is a candidate the search has not come to.
	verdictUndecided searchVerdict = iota
	verdictSelected
	verdictFailedVerify
	verdictSkippedByResources
	verdictNotEvaluated
	verdictPassedOver
	// verdictWaiting is, while its layer is searched, a candidate in which a
	// job could only wait and whose trial was discarded for the time being.
	verdictWaiting
)

// String names the verdict as the summary of a search and the logs do.
func (v searchVerdict) String() string {
	switch v {
	case verdictSelected:
		return "selected"
	case verdictFailedVerify:
		return "failed verification"
	case verdictSkippedByResources:
		return "skipped by resources"
	case verdictNotEvaluated:
		return "not evaluated"
	case verdictPassedOver:
		return "not selected"
	case verdictWaiting:
		return "waiting"
	}
	return "undecided"
}

// verdictCounts counts candidates by verdict.
type verdictCounts struct {
	selected, failedVerify, skippedByResources, notEvaluated, passedOver int
}

func (c *verdictCounts) add(verdict searchVerdict, candidates int) {
	switch verdict {
	case verdictSelected:
		c.selected += candidates
	case verdictFailedVerify:
		c.failedVerify += candidates
	case verdictSkippedByResources:
		c.skippedByResources += candidates
	case verdictNotEvaluated:
		c.notEvaluated += candidates
	case verdictPassedOver:
		c.passedOver += candidates
	}
}

func (c *verdictCounts) addAll(other verdictCounts) {
	c.selected += other.selected
	c.failedVerify += other.failedVerify
	c.skippedByResources += other.skippedByResources
	c.notEvaluated += other.notEvaluated
	c.passedOver += other.passedOver
}

func (c verdictCounts) total() int {
	return c.selected + c.failedVerify + c.skippedByResources + c.notEvaluated + c.passedOver
}

// String lists the verdicts that candidates have, in a fixed order.
func (c verdictCounts) String() string {
	var parts []string
	for _, count := range []struct {
		verdict    searchVerdict
		candidates int
	}{
		{verdictSelected, c.selected},
		{verdictFailedVerify, c.failedVerify},
		{verdictSkippedByResources, c.skippedByResources},
		{verdictPassedOver, c.passedOver},
		{verdictNotEvaluated, c.notEvaluated},
	} {
		if count.candidates > 0 {
			parts = append(parts, strconv.Itoa(count.candidates)+" "+count.verdict.String())
		}
	}
	return strings.Join(parts, ", ")
}

// removalStep is a step that removes HyperNodes before the candidates of a
// job are ranked.
type removalStep int

const (
	// removedByContainerRules: a plugin that offers the HyperNodes a job may
	// be placed in did not offer the HyperNode.
	removedByContainerRules removalStep = iota
	// removedWithoutUsableNode: the job can use no node of the HyperNode.
	removedWithoutUsableNode
	// removedByQueueNodeFilter: the queue of the job can use no node of the
	// HyperNode.
	removedByQueueNodeFilter
	// removedByTotalResources: the nodes of the HyperNode have less free in
	// all than the job asks for.
	removedByTotalResources
	removalSteps
)

var removalStepNames = [removalSteps]string{"container rules", "no usable node", "queue node filter", "total resources"}

// removedCounts counts the HyperNodes that were removed, by step.
type removedCounts [removalSteps]int

func (c removedCounts) total() int {
	total := 0
	for _, count := range c {
		total += count
	}
	return total
}

func (c removedCounts) String() string {
	var parts []string
	for step, count := range c {
		if count > 0 {
			parts = append(parts, strconv.Itoa(count)+" by "+removalStepNames[step])
		}
	}
	return strings.Join(parts, ", ")
}

// tierVerdicts are the candidates of one tier in the search of a job.
type tierVerdicts struct {
	tier int
	// candidates is how many HyperNodes of the tier the search has, and
	// verdicts how the search left them.
	candidates int
	verdicts   verdictCounts
	// removed are the HyperNodes of the tier that were removed before the
	// candidates were ranked.
	removed removedCounts
}

// unitSearch is what the search of one unit for a HyperNode counted.
type unitSearch struct {
	// candidates is the number of candidates in all layers, searched is the
	// number of those in the layers that were searched, and verdicts how the
	// search left the candidates.
	candidates int
	searched   int
	verdicts   verdictCounts
	// trials is the number of trials in candidates: for a subJob those in
	// which its tasks were tried on nodes, for a job those in which a trial
	// of a subJob was made.
	trials int
	// winner is the candidate that was selected, with its tier. winnerRank
	// is its place among the candidates in the order they were tried, from
	// one, or zero when its layer was not ranked or the retry with other
	// orders of the subJobs selected it. winnerWaited tells that the job can
	// only wait in it and that every candidate of its layer was tried.
	winner       string
	winnerTier   int
	winnerRank   int
	winnerScore  float64
	winnerScored bool
	winnerWaited bool
	// inconsistent tells that the verdicts are not those of a search: a
	// candidate before the winner was not tried, or one after it was.
	inconsistent bool
}

// placed tells whether the search selected a candidate.
func (s *unitSearch) placed() bool {
	return s.winner != ""
}

// result names how the search ended, as the metrics do.
func (s *unitSearch) result() string {
	switch {
	case s.placed():
		return metrics.HyperNodeSearchPlaced
	case s.verdicts.skippedByResources == s.candidates:
		return metrics.HyperNodeSearchNoPlacement
	}
	return metrics.HyperNodeSearchNotFound
}

// candidateReason is why a search left a candidate, for the log. It is kept
// as the search has it and made a text when a line that shows it is written:
// below verbosity 4 no line shows the reasons of a job that ends without a
// HyperNode.
type candidateReason struct {
	// text is a reason that the search has as a text.
	text string
	// task is a task that found no node, and fitErrors what the nodes
	// answered it.
	task      string
	fitErrors *api.FitErrors
	// subJob is a subJob that no HyperNode has the resources for.
	subJob api.SubJobID
}

// String returns the reason, cut to the length the log keeps.
func (r candidateReason) String() string {
	switch {
	case r.fitErrors != nil:
		// Error keeps its text in the FitErrors, which the message of the
		// task reads as well when the trial was the last one of the task.
		// Nothing adds the answer of a node to a FitErrors that a job
		// holds, so the text is the same whoever asks first. Were that to
		// change, a message would depend on the verbosity of the log.
		return cutDetail(r.task + ": " + r.fitErrors.Error())
	case r.subJob != "":
		return cutDetail(fmt.Sprintf("subJob %s: no hyperNode has the resources free that it asks for in all", r.subJob))
	}
	return cutDetail(r.text)
}

// layerVerdicts holds, while the candidates of one layer are tried for a
// unit, the verdict of each of them. A nil value records nothing: the methods
// do nothing on a nil receiver.
type layerVerdicts struct {
	// ranked are the candidates in rank order. A layer that is searched by
	// trying all has them unranked, in the order they are tried.
	ranked   []rankedHyperNode
	unranked []*api.HyperNodeInfo
	// scored tells that the ranked candidates carry their score.
	scored bool
	// verdicts are those of the candidates, by their place. details are the
	// reasons of the first candidates, as many as a line of the log can
	// show, and nil when no line shows them.
	verdicts []searchVerdict
	details  []candidateReason
	// winner is the place of the selected candidate, or -1.
	winner int
	// waited tells that the job can only wait in the winner, which was
	// tried a second time after every candidate of the layer.
	waited bool
	// score is the score of the winner of an unranked layer.
	score float64
}

// newLayerVerdicts returns the verdicts of a layer with the given candidates.
// reasons is how many candidates, from the first one, keep their reasons.
//
// The function and the two methods that call it for a search are kept small
// enough to be inlined into the search: the verdicts of a layer, which a
// search needs for every trial of a subJob, then stay on its stack.
func newLayerVerdicts(ranked []rankedHyperNode, unranked []*api.HyperNodeInfo, scored bool, reasons int) *layerVerdicts {
	layer := &layerVerdicts{ranked: ranked, unranked: unranked, scored: scored, winner: -1}
	size := layer.size()
	layer.verdicts = make([]searchVerdict, size)
	if reasons > 0 {
		layer.details = make([]candidateReason, min(reasons, size))
	}
	return layer
}

func (l *layerVerdicts) size() int {
	if l.unranked != nil {
		return len(l.unranked)
	}
	return len(l.ranked)
}

func (l *layerVerdicts) isRanked() bool {
	return l.unranked == nil
}

func (l *layerVerdicts) hyperNode(place int) *api.HyperNodeInfo {
	if l.unranked != nil {
		return l.unranked[place]
	}
	return l.ranked[place].hyperNode
}

// keepsReason tells whether the reason of the candidate at the place is kept.
func (l *layerVerdicts) keepsReason(place int) bool {
	return l != nil && place < len(l.details)
}

// reason returns the reason of the candidate at the place, when it is kept.
func (l *layerVerdicts) reason(place int) candidateReason {
	if !l.keepsReason(place) {
		return candidateReason{}
	}
	return l.details[place]
}

// set gives the candidate at the place its verdict, with a reason that is a
// text. A later verdict replaces an earlier one: a candidate in which a job
// waits is tried a second time.
func (l *layerVerdicts) set(place int, verdict searchVerdict, detail string) {
	l.setReason(place, verdict, candidateReason{text: detail})
}

// setReason gives the candidate at the place its verdict and its reason.
func (l *layerVerdicts) setReason(place int, verdict searchVerdict, reason candidateReason) {
	if l == nil {
		return
	}
	l.verdicts[place] = verdict
	if l.keepsReason(place) {
		l.details[place] = reason
	}
}

// selected makes the candidate at the place the winner of the layer.
func (l *layerVerdicts) selected(place int) {
	if l == nil {
		return
	}
	l.waited = l.verdicts[place] == verdictWaiting
	l.set(place, verdictSelected, "")
	l.winner = place
}

// selectedByName makes the candidate with the name, which was noted as one
// the unit fits, the winner of an unranked layer, with its score.
func (l *layerVerdicts) selectedByName(hyperNode string, score float64) {
	if l == nil {
		return
	}
	for place, candidate := range l.unranked {
		if candidate.Name == hyperNode {
			l.selected(place)
			l.score = score
			return
		}
	}
}

// close ends the layer and returns the verdicts by candidate: a candidate the
// search did not come to is not evaluated, and one in which the job waited is
// not selected. consistent is false when the verdicts are not those of a
// search that tries the candidates in order and stops at the winner.
func (l *layerVerdicts) close() (consistent bool) {
	consistent = true
	for place, verdict := range l.verdicts {
		switch verdict {
		case verdictUndecided:
			// Only a candidate after the winner of a ranked layer is left
			// alone, unless the winner was tried after all of them.
			if l.winner < 0 || !l.isRanked() || place < l.winner || l.waited {
				consistent = false
			}
			l.verdicts[place] = verdictNotEvaluated
		case verdictWaiting:
			if l.winner < 0 {
				consistent = false
			}
			l.verdicts[place] = verdictPassedOver
			if l.keepsReason(place) {
				l.details[place] = candidateReason{text: "the job can only wait in it"}
			}
		case verdictSelected:
		default:
			// A candidate that was tried is not after the winner of a
			// ranked layer, unless the winner was tried after all of them.
			if l.winner >= 0 && l.isRanked() && place > l.winner && !l.waited {
				consistent = false
			}
		}
	}
	return consistent
}

// table lists the candidates of a closed layer with their verdicts, in the
// order they were tried: the first maxLayerTableRows of them, and how many
// more there are.
func (l *layerVerdicts) table() string {
	var table strings.Builder
	for place, verdict := range l.verdicts {
		if place > 0 {
			table.WriteString("; ")
		}
		if place == maxLayerTableRows {
			table.WriteString("and ")
			table.WriteString(strconv.Itoa(len(l.verdicts) - place))
			table.WriteString(" more")
			break
		}
		if l.isRanked() {
			table.WriteString("#")
			table.WriteString(strconv.Itoa(place + 1))
			table.WriteString(" ")
		}
		table.WriteString(l.hyperNode(place).Name)
		if l.isRanked() && l.scored {
			table.WriteString(" score=")
			table.WriteString(strconv.FormatFloat(l.ranked[place].score, 'g', -1, 64))
		}
		table.WriteString(" ")
		table.WriteString(verdict.String())
		if detail := l.reason(place).String(); detail != "" {
			table.WriteString(" [")
			table.WriteString(detail)
			table.WriteString("]")
		}
	}
	return table.String()
}

// closeLayer ends a layer of the search and counts its verdicts.
func (s *unitSearch) closeLayer(layer *layerVerdicts) {
	if !layer.close() {
		s.inconsistent = true
	}
	for _, verdict := range layer.verdicts {
		s.verdicts.add(verdict, 1)
	}
	if layer.winner >= 0 {
		winner := layer.hyperNode(layer.winner)
		s.winner, s.winnerTier, s.winnerWaited = winner.Name, winner.Tier(), layer.waited
		if layer.isRanked() {
			s.winnerRank = s.searched + layer.winner + 1
			s.winnerScore, s.winnerScored = layer.ranked[layer.winner].score, layer.scored
		} else {
			s.winnerScore, s.winnerScored = layer.score, true
		}
	}
	s.searched += layer.size()
}

// finish ends the search: the candidates of the layers that were not searched
// are not evaluated. It returns how many they are.
func (s *unitSearch) finish() int {
	unsearched := s.candidates - s.searched
	s.verdicts.notEvaluated += unsearched
	return unsearched
}

// register counts the search in the metrics.
func (s *unitSearch) register(unit string) {
	metrics.RegisterHyperNodeSearchDecision(metrics.HyperNodeSearchDecision{
		Unit: unit, Result: s.result(), Candidates: s.candidates, Trials: s.trials,
		LeftOut: s.verdicts.skippedByResources, WinnerRank: s.winnerRank,
	})
}

// decisionRow is a candidate that a search left before its winner.
type decisionRow struct {
	hyperNode string
	verdict   searchVerdict
	reason    candidateReason
}

// trialMarks is what the trial of a job in one candidate did so far.
type trialMarks struct {
	// verified counts the trials of subJobs in HyperNodes that were made,
	// and the subJobs that were placed by their nomination.
	verified int
	// leftOut counts the subJobs that were left out of a HyperNode, or of
	// every HyperNode, for the resources. reason is that of the last one.
	leftOut int
	reason  candidateReason
}

// subJobSearches counts the searches of the subJobs of a job, in all trials
// of the job.
type subJobSearches struct {
	searches   int
	placed     int
	candidates int
	verdicts   verdictCounts
	trials     int
}

// retryEnds counts the candidates that the retry with other orders of the
// subJobs considered again, by how it ended in them, and its trials.
type retryEnds struct {
	// succeeded: a trial in another order placed the job. failed: the retry
	// ended in the candidate without placing the job. skippedByResources:
	// the candidate was not tried again, because its free resources cannot
	// hold the job. sameNodes: it was not tried again, because a candidate
	// before it has the same usable nodes.
	succeeded, failed, skippedByResources, sameNodes int
	trials                                           int
}

func (r retryEnds) candidates() int {
	return r.succeeded + r.failed + r.skippedByResources + r.sameNodes
}

// jobDecision is the record of one search of a job for a HyperNode.
type jobDecision struct {
	job api.JobID
	unitSearch
	// tiers are the tiers of the candidates and of the HyperNodes that were
	// removed, the narrowest first, as they are searched.
	tiers []tierVerdicts
	// removed are the HyperNodes that were removed before the candidates
	// were ranked, in all tiers.
	removed removedCounts
	// rows are the candidates that were left before the winner, in the
	// order they were tried, and moreRows counts those beyond maxDecisionRows.
	// They are kept while the job is searched, and only when the decision of
	// a job that is placed is logged.
	rows     []decisionRow
	moreRows int
	// subJobs counts the searches of the subJobs.
	subJobs subJobSearches
	// retry counts what the retry with other orders of the subJobs did.
	retry retryEnds
	// byRetry tells that the retry selected the winner.
	byRetry bool
	// trial is what the trial of the job that is running did.
	trial trialMarks
	// summary is what the job reports when it is not placed.
	summary string
}

// tierOf returns the counts of the tier, which are added when they are new.
func (d *jobDecision) tierOf(tier int) *tierVerdicts {
	for i := range d.tiers {
		if d.tiers[i].tier == tier {
			return &d.tiers[i]
		}
	}
	d.tiers = append(d.tiers, tierVerdicts{tier: tier})
	return &d.tiers[len(d.tiers)-1]
}

// decisionRecords are the decisions of the searches of one session. A nil
// value records nothing: the methods do nothing on a nil receiver.
type decisionRecords struct {
	// jobs holds, by job, the decision of the last search for it.
	jobs map[api.JobID]*jobDecision
	// current is the decision of the job that is being searched.
	current *jobDecision
	// rows and table tell whether the decisions of the jobs that are placed
	// and the verdicts of every layer are logged.
	rows, table bool
	// jobReasons and subJobReasons are how many candidates of a layer of
	// the search of a job, and of a subJob, keep their reasons: those that a
	// line of the log can show.
	jobReasons, subJobReasons int
}

// newDecisionRecords returns the record of a session, or nil when decisions
// are not recorded.
func (alloc *Action) newDecisionRecords() *decisionRecords {
	if !alloc.options.decisionRecord {
		return nil
	}
	records := &decisionRecords{jobs: make(map[api.JobID]*jobDecision), rows: bool(klog.V(3).Enabled()), table: bool(klog.V(4).Enabled())}
	switch {
	case records.table:
		records.jobReasons, records.subJobReasons = maxLayerTableRows, maxLayerTableRows
	case records.rows:
		// The rows of a decision are the first candidates that were tried
		// and left, of which the winner is none.
		records.jobReasons = maxDecisionRows + 1
	}
	return records
}

// of returns the decision of the job when it is the one being searched.
func (r *decisionRecords) of(job api.JobID) *jobDecision {
	if r == nil || r.current == nil || r.current.job != job {
		return nil
	}
	return r.current
}

// beginJobDecision begins the record of the search of the job, which has the
// given candidates left of the HyperNodes that the stats count.
func (alloc *Action) beginJobDecision(
	job *api.JobInfo,
	gradients [][]*api.HyperNodeInfo,
	gradientStats *api.HyperNodeGradientStats,
	resourceStats *api.HyperNodeMinResourceFilterStats,
) {
	records := alloc.decisions
	if records == nil {
		return
	}
	decision := &jobDecision{job: job.UID}
	for _, layer := range gradients {
		for _, hyperNode := range layer {
			decision.tierOf(hyperNode.Tier()).candidates++
			decision.candidates++
		}
	}
	decision.countRemoved(alloc.session.HyperNodesSetByTier, gradientStats, resourceStats)
	// The narrowest tier comes first, as in the search.
	slices.SortFunc(decision.tiers, func(l, r tierVerdicts) int { return cmp.Compare(l.tier, r.tier) })
	records.jobs[job.UID] = decision
	records.current = decision
}

// countRemoved counts the HyperNodes that were removed before the candidates
// were ranked, from the stats of the steps that removed them.
func (d *jobDecision) countRemoved(
	hyperNodesByTier map[int]sets.Set[string],
	gradientStats *api.HyperNodeGradientStats,
	resourceStats *api.HyperNodeMinResourceFilterStats,
) {
	remove := func(tier int, step removalStep, hyperNodes int) {
		if hyperNodes > 0 {
			d.tierOf(tier).removed[step] += hyperNodes
			d.removed[step] += hyperNodes
		}
	}
	if gradientStats != nil {
		// Without a plugin that offers HyperNodes, none was held back.
		if len(gradientStats.PluginEligibleByTier) > 0 {
			for tier, hyperNodes := range hyperNodesByTier {
				remove(tier, removedByContainerRules, hyperNodes.Len()-gradientStats.IntersectedByTier[tier])
			}
		}
		if nodeFilter := gradientStats.NodeFilter; nodeFilter != nil {
			for tier, byReason := range nodeFilter.ExcludedByTier {
				for reason, hyperNodes := range byReason {
					step := removedWithoutUsableNode
					if reason == queueNodeFilterReason {
						step = removedByQueueNodeFilter
					}
					remove(tier, step, hyperNodes)
				}
			}
		}
	}
	if resourceStats != nil {
		for tier, hyperNodes := range resourceStats.ExcludedByTier {
			remove(tier, removedByTotalResources, hyperNodes)
		}
	}
}

// beginTrial begins a trial of the job in a candidate.
func (r *decisionRecords) beginTrial(job api.JobID) {
	if decision := r.of(job); decision != nil {
		decision.endTrial()
	}
}

// endTrial counts the trial that ran, when it tried anything.
func (d *jobDecision) endTrial() {
	if d.trial.verified > 0 {
		d.trials++
	}
	d.trial = trialMarks{}
}

// noteVerified notes that the trial of the job that is running tried a subJob
// in a HyperNode, or placed one by its nomination.
func (r *decisionRecords) noteVerified(job api.JobID) {
	if decision := r.of(job); decision != nil {
		decision.trial.verified++
	}
}

// noteLeftOut notes that the trial of the job that is running left a subJob
// out of a HyperNode for the given reason, which is about the resources.
func (r *decisionRecords) noteLeftOut(job api.JobID, reason string) {
	if decision := r.of(job); decision != nil {
		decision.trial.leftOut++
		decision.trial.reason = candidateReason{text: reason}
	}
}

// noteWithoutCandidates notes that the trial of the job that is running found
// no HyperNode to try the subJob in. The subJob counts as left out for the
// resources when the check of the total resources removed a HyperNode.
func (r *decisionRecords) noteWithoutCandidates(subJob *api.SubJobInfo, resourceStats *api.HyperNodeMinResourceFilterStats) {
	decision := r.of(subJob.Job)
	if decision == nil || resourceStats == nil || len(resourceStats.ExcludedByReason) == 0 {
		return
	}
	decision.trial.leftOut++
	decision.trial.reason = candidateReason{subJob: subJob.UID}
}

// layer returns the verdicts of a layer of the search of the job, whose
// candidates are ranked or, with unranked ones, tried in the given order.
func (r *decisionRecords) layer(ranked []rankedHyperNode, unranked []*api.HyperNodeInfo, scored bool) *layerVerdicts {
	if r == nil {
		return nil
	}
	return newLayerVerdicts(ranked, unranked, scored, r.jobReasons)
}

// failedTrial gives the candidate at the place the verdict of the trial of
// the job that just failed in it: it was skipped by resources when the trial
// tried no subJob and left one out for the resources, and failed verification
// otherwise.
func (r *decisionRecords) failedTrial(job *api.JobInfo, layer *layerVerdicts, place int) {
	decision := r.of(job.UID)
	if decision == nil || layer == nil {
		return
	}
	if decision.trial.verified == 0 && decision.trial.leftOut > 0 {
		layer.setReason(place, verdictSkippedByResources, decision.trial.reason)
		return
	}
	// The reason is looked up for the candidates that a line can show.
	var reason candidateReason
	if layer.keepsReason(place) {
		reason = firstFitError(job, "")
	}
	layer.setReason(place, verdictFailedVerify, reason)
}

// closeJobLayer ends a layer of the search of the job.
func (r *decisionRecords) closeJobLayer(job api.JobID, layer *layerVerdicts) {
	decision := r.of(job)
	if decision == nil || layer == nil {
		return
	}
	decision.closeLayer(layer)
	for place, verdict := range layer.verdicts {
		decision.tierOf(layer.hyperNode(place).Tier()).verdicts.add(verdict, 1)
		// The rows are the candidates that were tried and left.
		if !r.rows || verdict == verdictSelected || verdict == verdictNotEvaluated {
			continue
		}
		if len(decision.rows) == maxDecisionRows {
			decision.moreRows++
			continue
		}
		decision.rows = append(decision.rows, decisionRow{hyperNode: layer.hyperNode(place).Name, verdict: verdict, reason: layer.reason(place)})
	}
	if r.table {
		klog.V(4).InfoS("Verdicts of the candidate hyperNodes of job", "job", job, "ranked", layer.isRanked(), "verdicts", layer.table())
	}
}

// retryEnded notes how the retry with other orders of the subJobs ended in a
// candidate of the job, after the given number of trials. A candidate in
// which it placed the job is the winner of the search, which had found that
// the job does not fit it in the order of the worksheet.
func (r *decisionRecords) retryEnded(job api.JobID, hyperNode *api.HyperNodeInfo, retries int, end string) {
	decision := r.of(job)
	if decision == nil {
		return
	}
	decision.retry.trials += retries
	switch end {
	case orderRetrySucceeded:
		decision.retry.succeeded++
		decision.winner, decision.winnerTier, decision.byRetry = hyperNode.Name, hyperNode.Tier(), true
		decision.verdicts.add(verdictFailedVerify, -1)
		decision.verdicts.add(verdictSelected, 1)
		tier := decision.tierOf(hyperNode.Tier())
		tier.verdicts.add(verdictFailedVerify, -1)
		tier.verdicts.add(verdictSelected, 1)
	case orderRetryCapacity, orderRetryCount:
		decision.retry.skippedByResources++
	case orderRetrySameNodes:
		decision.retry.sameNodes++
	default:
		decision.retry.failed++
	}
}

// finishJobDecision ends the record of the search of the job, which placed the
// job or found no HyperNode for it: it counts the search in the metrics, logs
// it, and leaves the summary of the search with a job that was not placed.
func (alloc *Action) finishJobDecision(job *api.JobInfo, placed bool) {
	records := alloc.decisions
	decision := records.of(job.UID)
	if decision == nil {
		return
	}
	records.current = nil
	decision.endTrial()
	if placed != decision.placed() {
		decision.inconsistent = true
	}
	if decision.finish() > 0 {
		// The layers the search did not come to.
		for i := range decision.tiers {
			tier := &decision.tiers[i]
			tier.verdicts.notEvaluated += tier.candidates - tier.verdicts.total()
		}
	}
	decision.register(metrics.HyperNodeSearchUnitJob)
	if decision.inconsistent {
		klog.ErrorS(nil, "Decision record of job is inconsistent", "job", job.UID, "candidates", decision.candidates,
			"verdicts", decision.verdicts.String(), "hyperNode", decision.winner)
	}

	ssn := alloc.session
	tierName := func(tier int) string { return ssn.HyperNodeTierNameMap.NameForTier(tier, ssn.HyperNodes) }
	if !placed {
		decision.summary = decision.searchSummary(tierName)
	}
	// A job that is placed reports no summary, nor that of an earlier search
	// for it in the session.
	job.SearchSummary = decision.summary

	// The rows are for the line of a job that is placed. They are not kept
	// after the search: they hold what the nodes answered the tasks.
	defer func() { decision.rows, decision.moreRows = nil, 0 }()
	var keysAndValues []interface{}
	switch {
	case !placed && records.table:
		keysAndValues = []interface{}{"job", job.UID, "search", decision.summary, "candidates", decision.candidates}
	case placed && records.rows:
		keysAndValues = []interface{}{"job", job.UID, "hyperNode", decision.winner, "tier", tierName(decision.winnerTier)}
		if decision.winnerRank > 0 {
			keysAndValues = append(keysAndValues, "rank", decision.winnerRank)
		}
		if decision.winnerScored && !decision.byRetry {
			keysAndValues = append(keysAndValues, "score", strconv.FormatFloat(decision.winnerScore, 'g', -1, 64))
		}
		keysAndValues = append(keysAndValues, "candidates", decision.candidates, "verdicts", decision.verdicts.String(),
			"before", decision.describeRows())
	default:
		return
	}
	keysAndValues = append(keysAndValues, "trials", decision.trials, "removedBeforeRanking", decision.removed.String(),
		"subJobSearches", decision.subJobs.String())
	if decision.retry.candidates() > 0 {
		keysAndValues = append(keysAndValues, "retry", decision.retry.String())
	}
	if placed {
		klog.V(3).InfoS("Selected hyperNode for job", keysAndValues...)
	} else {
		klog.V(4).InfoS("No hyperNode found for job", keysAndValues...)
	}
}

// describeRows lists the candidates that were left before the winner with
// their verdicts and reasons.
func (d *jobDecision) describeRows() string {
	var rows strings.Builder
	for i, row := range d.rows {
		if i > 0 {
			rows.WriteString("; ")
		}
		rows.WriteString(row.hyperNode)
		rows.WriteString(" ")
		rows.WriteString(row.verdict.String())
		if reason := row.reason.String(); reason != "" {
			rows.WriteString(" [")
			rows.WriteString(reason)
			rows.WriteString("]")
		}
	}
	if d.moreRows > 0 {
		if len(d.rows) > 0 {
			rows.WriteString("; ")
		}
		rows.WriteString("and ")
		rows.WriteString(strconv.Itoa(d.moreRows))
		rows.WriteString(" more")
	}
	return rows.String()
}

// searchSummary is what a job reports about a search that found no HyperNode
// for it: how many candidates of each tier were left in which way. The tiers
// come widest first, as in the summary of the HyperNodes that the job reports
// next to it, and not in the order they were searched in.
//
// The summary holds counts only. It names no HyperNode, and neither the rank
// nor the score of a candidate, the tie round, or what the retry with other
// orders of the subJobs did: these change from session to session for a job
// that stays pending, and every change of the summary updates the status of
// the PodGroup.
//
// It says that no placement was found. The search is not complete: a
// candidate that failed verification might hold the job when its tasks are
// placed otherwise. Only when every candidate was removed before the search
// or skipped by resources, which no placement of the tasks changes, it says
// that no placement exists.
//
// The summary is bounded in the tiers it names and in its length. What it
// leaves out are the widest tiers, which it counts before those it names:
// the search begins with the narrowest tiers, and they hold the most
// candidates.
func (d *jobDecision) searchSummary(tierName func(tier int) string) string {
	if d.candidates == 0 {
		return "no placement exists, no hyperNode is available"
	}
	head := "no placement found, "
	if d.verdicts.skippedByResources == d.candidates {
		head = "no placement exists, "
	}
	// widest is the place of the widest tier that is named, and wider counts
	// the tiers beyond it that have candidates.
	named, wider, widest := 0, 0, 0
	for i, tier := range d.tiers {
		switch {
		case tier.candidates == 0:
		case named < maxSummaryTiers:
			named++
			widest = i
		default:
			wider++
		}
	}
	var summary strings.Builder
	summary.WriteString(head)
	summary.WriteString(widerTiers(wider))
	// starts are the places in the summary at which the tiers begin.
	var starts [maxSummaryTiers]int
	tiers := 0
	for i := widest; i >= 0; i-- {
		tier := d.tiers[i]
		if tier.candidates == 0 {
			continue
		}
		if tiers > 0 {
			summary.WriteString("; ")
		}
		starts[tiers] = summary.Len()
		tiers++
		summary.WriteString(tierName(tier.tier))
		summary.WriteString(": ")
		summary.WriteString(tier.verdicts.String())
	}
	if summary.Len() <= maxSummaryLength {
		return summary.String()
	}
	// The names of the tiers are given by the cluster. A summary that is too
	// long leaves out further tiers from the widest on, and its last tier is
	// cut when it is too long alone.
	text := summary.String()
	first := 1
	for first < named-1 && len(head)+len(widerTiers(wider+first))+len(text)-starts[first] > maxSummaryLength {
		first++
	}
	if first == named {
		return cutText(text, maxSummaryLength)
	}
	return cutText(head+widerTiers(wider+first)+text[starts[first]:], maxSummaryLength)
}

// widerTiers tells, before the tiers that a summary names, how many wider
// tiers with candidates it leaves out.
func widerTiers(tiers int) string {
	switch tiers {
	case 0:
		return ""
	case 1:
		return "1 wider tier not listed; "
	}
	return strconv.Itoa(tiers) + " wider tiers not listed; "
}

func (s subJobSearches) String() string {
	if s.searches == 0 {
		return ""
	}
	return fmt.Sprintf("%d searches, %d placed, %d candidates: %s, %d trials", s.searches, s.placed, s.candidates, s.verdicts.String(), s.trials)
}

func (r retryEnds) String() string {
	if r.candidates() == 0 {
		return ""
	}
	return fmt.Sprintf("%d candidates considered again: %d placed the job, %d failed, %d skipped by resources, %d with the nodes of another; %d trials",
		r.candidates(), r.succeeded, r.failed, r.skippedByResources, r.sameNodes, r.trials)
}

// subJobSearch is the record of one search of a subJob for a HyperNode inside
// a candidate of its job. A nil value records nothing: the methods do nothing
// on a nil receiver.
type subJobSearch struct {
	unitSearch
	records *decisionRecords
	job     api.JobID
	subJob  api.SubJobID
	// within is the candidate of the job the subJob is searched in.
	within string
}

// beginSubJobSearch begins the record of a search of the subJob, which has
// the given candidates.
func (r *decisionRecords) beginSubJobSearch(subJob *api.SubJobInfo, within *api.HyperNodeInfo, gradients [][]*api.HyperNodeInfo) *subJobSearch {
	if r == nil {
		return nil
	}
	search := &subJobSearch{records: r, job: subJob.Job, subJob: subJob.UID, within: within.Name}
	for _, layer := range gradients {
		search.candidates += len(layer)
	}
	return search
}

// layer returns the verdicts of a layer of the search of the subJob.
func (s *subJobSearch) layer(ranked []rankedHyperNode, unranked []*api.HyperNodeInfo, scored bool) *layerVerdicts {
	if s == nil {
		return nil
	}
	return newLayerVerdicts(ranked, unranked, scored, s.records.subJobReasons)
}

// failedTrial gives the candidate at the place the verdict of the trial of
// the subJob that just failed in it: a candidate that the fit bound ruled out
// was skipped by resources.
func (s *subJobSearch) failedTrial(job *api.JobInfo, layer *layerVerdicts, place int, trial subJobTrial) {
	if s == nil {
		return
	}
	verdict := verdictFailedVerify
	if trial.worksheet == nil {
		verdict = verdictSkippedByResources
	} else {
		s.trials++
	}
	var reason candidateReason
	if layer.keepsReason(place) {
		reason = firstFitError(job, s.subJob)
	}
	layer.setReason(place, verdict, reason)
}

// fits notes that the trial of the subJob in the candidate at the place
// works. The candidate is the winner, or else another candidate of an
// unranked layer is.
func (s *subJobSearch) fits(layer *layerVerdicts, place int, winner bool) {
	if s == nil {
		return
	}
	s.trials++
	if winner {
		layer.selected(place)
		return
	}
	layer.set(place, verdictPassedOver, passedOverForAnother)
}

// closeSubJobLayer ends a layer of the search of the subJob.
func (s *subJobSearch) closeSubJobLayer(layer *layerVerdicts) {
	if s == nil {
		return
	}
	s.closeLayer(layer)
	if s.records.table {
		klog.V(4).InfoS("Verdicts of the candidate hyperNodes of subJob", "job", s.job, "subJob", s.subJob, "within", s.within,
			"ranked", layer.isRanked(), "verdicts", layer.table())
	}
}

// end ends the record of the search of the subJob: it is counted in the
// metrics and with the searches of the subJobs of its job.
func (s *subJobSearch) end() {
	if s == nil {
		return
	}
	s.finish()
	s.register(metrics.HyperNodeSearchUnitSubJob)
	if s.inconsistent {
		klog.ErrorS(nil, "Decision record of subJob is inconsistent", "job", s.job, "subJob", s.subJob, "within", s.within,
			"candidates", s.candidates, "verdicts", s.verdicts.String(), "hyperNode", s.winner)
	}
	decision := s.records.of(s.job)
	if decision == nil {
		return
	}
	decision.subJobs.searches++
	if s.placed() {
		decision.subJobs.placed++
	}
	decision.subJobs.candidates += s.candidates
	decision.subJobs.verdicts.addAll(s.verdicts)
	decision.subJobs.trials += s.trials
}

// firstFitError returns, of the tasks of the subJob that the last trial found
// no node for, the one with the least name, with what the nodes answered it.
// Without a subJob the tasks are those of the job. The name selects the task,
// as it does for the message of a job, so that the same trial reports the
// same task.
func firstFitError(job *api.JobInfo, subJob api.SubJobID) candidateReason {
	var selected *api.TaskInfo
	var selectedError *api.FitErrors
	for id, fitErrors := range job.NodesFitErrors {
		if fitErrors == nil || (subJob != "" && job.TaskToSubJob[id] != subJob) {
			continue
		}
		task := job.Tasks[id]
		if task == nil {
			continue
		}
		if selected == nil || task.Name < selected.Name {
			selected, selectedError = task, fitErrors
		}
	}
	if selected == nil {
		return candidateReason{}
	}
	return candidateReason{task: selected.Name, fitErrors: selectedError}
}

// cutDetail cuts the reason of a candidate to the length the log keeps.
func cutDetail(detail string) string {
	return cutText(detail, maxDecisionDetail)
}

// cutText cuts the text to at most the given number of bytes, at a character,
// and marks the cut.
func cutText(text string, length int) string {
	const mark = "..."
	if len(text) <= length {
		return text
	}
	cut := length - len(mark)
	for cut > 0 && !isCharacterStart(text[cut]) {
		cut--
	}
	return text[:cut] + mark
}

// isCharacterStart tells whether the byte begins a UTF-8 character.
func isCharacterStart(b byte) bool {
	return b&0xC0 != 0x80
}
