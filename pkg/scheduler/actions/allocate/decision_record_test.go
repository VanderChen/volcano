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
	"math"
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	"volcano.sh/apis/pkg/apis/scheduling"
	schedulingscheme "volcano.sh/apis/pkg/apis/scheduling/scheme"
	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/metrics"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// withDecisionRecord returns the arguments of the action that switch the
// decision record on, with the search it needs, besides the given ones.
func withDecisionRecord(keys ...string) []string {
	return append([]string{conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeDecisionRecordKey}, keys...)
}

// searchSummaryFormat is the form of the summary of a search: that no
// placement was found or exists, and then, tier by tier, counts of candidates
// by verdict, after the number of the wider tiers that are left out. It has
// no place for a HyperNode, a rank, a score or a round.
var searchSummaryFormat = regexp.MustCompile(`^no placement (found|exists), ` +
	`(no hyperNode is available|` +
	`(\d+ wider tiers? not listed; )?` +
	`[a-z0-9-]+: \d+ (failed verification|skipped by resources|not selected|not evaluated)` +
	`((, \d+ (failed verification|skipped by resources|not selected|not evaluated))|(; [a-z0-9-]+: \d+ (failed verification|skipped by resources|not selected|not evaluated)))*)$`)

// searchSummaryOf returns the summary of the search in what a job reports.
func searchSummaryOf(fitError string) string {
	_, rest, found := strings.Cut(fitError, api.SearchSummaryPrefix+": ")
	if !found {
		return ""
	}
	summary, _, _ := strings.Cut(rest, "; "+api.NodeFitSummaryPrefix+": ")
	return summary
}

// decisionLine is what the action logs about the search of a job for a
// HyperNode when the search ends: at verbosity 3 for a job that is placed, and
// at verbosity 4 for a job that is not. With the summary that a job reports
// and the metrics, it is what a user reads of the record of a search, and
// what the tests read of it.
type decisionLine struct {
	job    api.JobID
	placed bool
	// hyperNode is the HyperNode that was selected. rank is its rank, or zero
	// when the line has none, and scored tells that the line has its score.
	hyperNode string
	rank      int
	scored    bool
	// candidates and trials are the candidates of the search and the trials
	// of the job in them.
	candidates, trials int
	// verdicts counts the candidates by verdict: as the line lists them for
	// a job that is placed, and as the summary lists them, tier by tier, for
	// a job that is not.
	verdicts verdictCounts
	// removed, subJobs and retry are what the line tells of the HyperNodes
	// that were removed before the candidates were ranked, of the searches
	// of the subJobs and of the retry with other orders of the subJobs.
	removed, subJobs, retry string
	// summary is the summary of the search of a job that is not placed.
	summary string
}

var (
	decisionLinePattern = regexp.MustCompile(`"(Selected hyperNode for job|No hyperNode found for job)"((?: \w+=(?:"(?:[^"\\]|\\.)*"|\S+))+)`)
	logValuePattern     = regexp.MustCompile(` (\w+)=("(?:[^"\\]|\\.)*"|\S+)`)
)

// readDecisionLines returns the lines about the searches of jobs in what was
// logged, in the order they were logged.
func readDecisionLines(t *testing.T, logs string) []decisionLine {
	t.Helper()
	var lines []decisionLine
	for _, match := range decisionLinePattern.FindAllStringSubmatch(logs, -1) {
		values := map[string]string{}
		for _, pair := range logValuePattern.FindAllStringSubmatch(match[2], -1) {
			value := pair[2]
			if strings.HasPrefix(value, `"`) {
				unquoted, err := strconv.Unquote(value)
				require.NoError(t, err, value)
				value = unquoted
			}
			values[pair[1]] = value
		}
		number := func(key string) int {
			if values[key] == "" {
				return 0
			}
			value, err := strconv.Atoi(values[key])
			require.NoError(t, err, "%s of %s", key, match[0])
			return value
		}
		line := decisionLine{
			job: api.JobID(values["job"]), placed: strings.HasPrefix(match[1], "Selected"),
			hyperNode: values["hyperNode"], rank: number("rank"), candidates: number("candidates"), trials: number("trials"),
			removed: values["removedBeforeRanking"], subJobs: values["subJobSearches"], retry: values["retry"], summary: values["search"],
		}
		_, line.scored = values["score"]
		if line.placed {
			line.verdicts = readVerdictCounts(t, values["verdicts"])
		} else if _, tiers, found := strings.Cut(line.summary, ", "); found && !strings.HasPrefix(tiers, "no hyperNode") {
			require.NotContains(t, tiers, "not listed", "the summary lists every tier")
			for _, tier := range strings.Split(tiers, "; ") {
				_, counts, _ := strings.Cut(tier, ": ")
				line.verdicts.addAll(readVerdictCounts(t, counts))
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// readVerdictCounts reads counts of candidates by verdict as a line of the log
// or the summary of a search lists them.
func readVerdictCounts(t *testing.T, listed string) verdictCounts {
	t.Helper()
	var counts verdictCounts
	if listed == "" {
		return counts
	}
	for _, part := range strings.Split(listed, ", ") {
		number, name, _ := strings.Cut(part, " ")
		candidates, err := strconv.Atoi(number)
		require.NoError(t, err, listed)
		verdicts := []searchVerdict{verdictSelected, verdictFailedVerify, verdictSkippedByResources, verdictNotEvaluated, verdictPassedOver}
		index := slices.IndexFunc(verdicts, func(verdict searchVerdict) bool { return verdict.String() == name })
		require.GreaterOrEqual(t, index, 0, "verdict %q in %q", name, listed)
		counts.add(verdicts[index], candidates)
	}
	return counts
}

// decisionOf returns the line about the last search of the job.
func decisionOf(t *testing.T, lines []decisionLine, job api.JobID) decisionLine {
	t.Helper()
	index := -1
	for i, line := range lines {
		if line.job == job {
			index = i
		}
	}
	require.GreaterOrEqual(t, index, 0, "a line about the search of job %s", job)
	return lines[index]
}

// rackCandidates returns ranked candidates named after the racks of zone 0.
func rackCandidates(racks int) []rankedHyperNode {
	ranked := make([]rankedHyperNode, 0, racks)
	for rack := 0; rack < racks; rack++ {
		hyperNode := api.NewHyperNodeInfo(api.BuildHyperNode(rackTreeRack(0, rack), searchTestRackTier, nil))
		ranked = append(ranked, rankedHyperNode{hyperNode: hyperNode, score: float64(racks - rack)})
	}
	return ranked
}

// The verdicts of a layer are counted when it is closed: a candidate after the
// winner is not evaluated, one in which the job waited is not selected, and
// the rank of the winner is its place among the candidates that were tried.
// Verdicts that no search leaves make the record inconsistent.
func TestLayerVerdicts(t *testing.T) {
	const racks = 5
	type step struct {
		place   int
		verdict searchVerdict
	}
	tests := []struct {
		name string
		// unranked tells that the layer is searched by trying all.
		unranked bool
		// steps are the verdicts in the order they are given. selected makes
		// a candidate the winner; selectedByName does so in an unranked layer.
		steps          []step
		selectedByName string
		// earlier is the number of candidates of the layers searched before.
		earlier          int
		want             verdictCounts
		wantWinner       string
		wantRank         int
		wantWaited       bool
		wantInconsistent bool
	}{
		{
			name:       "the third candidate is selected after one that failed and one that was skipped",
			steps:      []step{{0, verdictFailedVerify}, {1, verdictSkippedByResources}, {2, verdictSelected}},
			want:       verdictCounts{selected: 1, failedVerify: 1, skippedByResources: 1, notEvaluated: 2},
			wantWinner: rackTreeRack(0, 2),
			wantRank:   3,
		},
		{
			name:       "the rank counts the candidates of the layers before",
			steps:      []step{{0, verdictSelected}},
			earlier:    4,
			want:       verdictCounts{selected: 1, notEvaluated: 4},
			wantWinner: rackTreeRack(0, 0),
			wantRank:   5,
		},
		{
			name:  "no candidate is selected",
			steps: []step{{0, verdictFailedVerify}, {1, verdictSkippedByResources}, {2, verdictFailedVerify}, {3, verdictFailedVerify}, {4, verdictSkippedByResources}},
			want:  verdictCounts{failedVerify: 3, skippedByResources: 2},
		},
		{
			name:       "a candidate in which the job waits is not selected when a later one makes it ready",
			steps:      []step{{0, verdictWaiting}, {1, verdictFailedVerify}, {2, verdictSelected}},
			want:       verdictCounts{selected: 1, failedVerify: 1, passedOver: 1, notEvaluated: 2},
			wantWinner: rackTreeRack(0, 2),
			wantRank:   3,
		},
		{
			name: "the first candidate in which the job waits is selected after all were tried",
			steps: []step{
				{0, verdictFailedVerify}, {1, verdictWaiting}, {2, verdictSkippedByResources}, {3, verdictWaiting}, {4, verdictFailedVerify},
				{1, verdictSelected},
			},
			want:       verdictCounts{selected: 1, failedVerify: 2, skippedByResources: 1, passedOver: 1},
			wantWinner: rackTreeRack(0, 1),
			wantRank:   2,
			wantWaited: true,
		},
		{
			name: "a candidate in which the job waited fails when it is tried again",
			steps: []step{
				{0, verdictWaiting}, {1, verdictFailedVerify}, {2, verdictWaiting}, {3, verdictFailedVerify}, {4, verdictFailedVerify},
				{0, verdictFailedVerify}, {2, verdictSelected},
			},
			want:       verdictCounts{selected: 1, failedVerify: 4},
			wantWinner: rackTreeRack(0, 2),
			wantRank:   3,
			wantWaited: true,
		},
		{
			name:     "a layer that is tried as a whole has a winner without a rank",
			unranked: true,
			steps: []step{
				{0, verdictPassedOver}, {1, verdictFailedVerify}, {2, verdictPassedOver}, {3, verdictSkippedByResources}, {4, verdictPassedOver},
			},
			selectedByName: rackTreeRack(0, 2),
			want:           verdictCounts{selected: 1, failedVerify: 1, skippedByResources: 1, passedOver: 2},
			wantWinner:     rackTreeRack(0, 2),
		},
		{
			name:             "a candidate before the winner that was not tried",
			steps:            []step{{0, verdictFailedVerify}, {2, verdictSelected}},
			want:             verdictCounts{selected: 1, failedVerify: 1, notEvaluated: 3},
			wantWinner:       rackTreeRack(0, 2),
			wantRank:         3,
			wantInconsistent: true,
		},
		{
			name:             "a candidate after the winner that was tried",
			steps:            []step{{3, verdictFailedVerify}, {0, verdictSelected}},
			want:             verdictCounts{selected: 1, failedVerify: 1, notEvaluated: 3},
			wantWinner:       rackTreeRack(0, 0),
			wantRank:         1,
			wantInconsistent: true,
		},
		{
			name:             "a candidate that was not tried although none was selected",
			steps:            []step{{0, verdictFailedVerify}, {1, verdictFailedVerify}, {2, verdictFailedVerify}, {3, verdictFailedVerify}},
			want:             verdictCounts{failedVerify: 4, notEvaluated: 1},
			wantInconsistent: true,
		},
		{
			name:             "a candidate in which the job waited although none was selected",
			steps:            []step{{0, verdictFailedVerify}, {1, verdictWaiting}, {2, verdictFailedVerify}, {3, verdictFailedVerify}, {4, verdictFailedVerify}},
			want:             verdictCounts{failedVerify: 4, passedOver: 1},
			wantInconsistent: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			candidates := rackCandidates(racks)
			var layer *layerVerdicts
			if tt.unranked {
				hyperNodes := make([]*api.HyperNodeInfo, 0, racks)
				for _, candidate := range candidates {
					hyperNodes = append(hyperNodes, candidate.hyperNode)
				}
				layer = newLayerVerdicts(nil, hyperNodes, false, 0)
			} else {
				layer = newLayerVerdicts(candidates, nil, true, 0)
			}
			search := unitSearch{candidates: tt.earlier + racks, searched: tt.earlier}
			search.verdicts.failedVerify = tt.earlier

			for _, step := range tt.steps {
				if step.verdict == verdictSelected {
					layer.selected(step.place)
				} else {
					layer.set(step.place, step.verdict, "")
				}
			}
			if tt.selectedByName != "" {
				layer.selectedByName(tt.selectedByName, 1)
			}
			search.closeLayer(layer)
			unsearched := search.finish()

			want := tt.want
			want.failedVerify += tt.earlier
			assert.Equal(t, want, search.verdicts)
			assert.Equal(t, search.candidates, search.verdicts.total(), "every candidate has one verdict")
			assert.Zero(t, unsearched)
			assert.Equal(t, tt.wantWinner, search.winner)
			assert.Equal(t, tt.wantWinner != "", search.placed())
			assert.Equal(t, tt.wantRank, search.winnerRank)
			assert.Equal(t, tt.wantWaited, layer.waited)
			assert.Equal(t, tt.wantInconsistent, search.inconsistent)
		})
	}
}

// The line with the verdicts of a layer lists the first candidates, as many
// as maxLayerTableRows, and counts the others, whose reasons are not kept.
func TestLayerVerdictsTable(t *testing.T) {
	const more = 2
	candidates := rackCandidates(maxLayerTableRows + more)
	layer := newLayerVerdicts(candidates, nil, false, maxLayerTableRows)
	for place := range candidates {
		layer.set(place, verdictFailedVerify, "no room")
	}
	layer.close()

	table := layer.table()

	assert.Equal(t, maxLayerTableRows, strings.Count(table, " failed verification [no room]"))
	assert.True(t, strings.HasPrefix(table, "#1 zone-0-rack-0 failed verification [no room]; #2 zone-0-rack-1 failed verification [no room]; "))
	assert.True(t, strings.HasSuffix(table, fmt.Sprintf("; #%d %s failed verification [no room]; and %d more",
		maxLayerTableRows, rackTreeRack(0, maxLayerTableRows-1), more)))
	assert.False(t, layer.keepsReason(maxLayerTableRows))
}

// The summary of a search that found no HyperNode names the tiers of the
// candidates with the counts of the verdicts, the widest tier first, as the
// summary of the HyperNodes next to it does: the record holds them in the
// order they are searched in, the narrowest first. It says that no placement
// exists only when no candidate was tried and none is left that the job fits.
// It is bounded in the tiers it names and in its length: what it leaves out
// are the widest tiers, which it counts, and the narrowest ones, in which the
// search begins and which hold the most candidates, are those it names.
func TestSearchSummary(t *testing.T) {
	tierName := func(tier int) string { return "tier-" + strconv.Itoa(tier) }
	// A long name is a hundred characters of two bytes and a number.
	longName := func(tier int) string { return strings.Repeat("é", 100) + strconv.Itoa(tier) }
	manyTiers := make([]tierVerdicts, 0, maxSummaryTiers+3)
	for tier := 1; tier <= maxSummaryTiers+3; tier++ {
		manyTiers = append(manyTiers, tierVerdicts{tier: tier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}})
	}
	// Nine tiers, of which the fifth has no candidate.
	gap := slices.Clone(manyTiers[:maxSummaryTiers+1])
	gap[4] = tierVerdicts{tier: 5, removed: removedCounts{removedByTotalResources: 1}}
	tests := []struct {
		name     string
		tiers    []tierVerdicts
		tierName func(tier int) string
		want     string
		// wantLength is the length of a summary that is cut, and wantPrefix
		// what it begins with.
		wantLength int
		wantPrefix string
	}{
		{
			name:  "a candidate that failed verification leaves the question open",
			tiers: []tierVerdicts{{tier: 1, candidates: 4, verdicts: verdictCounts{failedVerify: 1, skippedByResources: 3}}},
			want:  "no placement found, tier-1: 1 failed verification, 3 skipped by resources",
		},
		{
			name:  "no candidate was tried",
			tiers: []tierVerdicts{{tier: 1, candidates: 4, verdicts: verdictCounts{skippedByResources: 4}}},
			want:  "no placement exists, tier-1: 4 skipped by resources",
		},
		{
			name: "no candidate of any tier was tried",
			tiers: []tierVerdicts{
				{tier: 1, candidates: 4, verdicts: verdictCounts{skippedByResources: 4}},
				{tier: 2, candidates: 1, verdicts: verdictCounts{skippedByResources: 1}},
			},
			want: "no placement exists, tier-2: 1 skipped by resources; tier-1: 4 skipped by resources",
		},
		{
			name: "a tier without candidates is not named",
			tiers: []tierVerdicts{
				{tier: 1, candidates: 2, verdicts: verdictCounts{failedVerify: 2}},
				{tier: 2, removed: removedCounts{removedByContainerRules: 1}},
			},
			want: "no placement found, tier-1: 2 failed verification",
		},
		{
			name:  "every HyperNode was removed before the search",
			tiers: []tierVerdicts{{tier: 1, removed: removedCounts{removedByTotalResources: 4}}},
			want:  "no placement exists, no hyperNode is available",
		},
		{
			name:  "a candidate the job fits and that was not chosen leaves the question open",
			tiers: []tierVerdicts{{tier: 1, candidates: 3, verdicts: verdictCounts{skippedByResources: 2, passedOver: 1}}},
			want:  "no placement found, tier-1: 2 skipped by resources, 1 not selected",
		},
		{
			name:  "a search that an error ended did not come to every candidate",
			tiers: []tierVerdicts{{tier: 1, candidates: 3, verdicts: verdictCounts{skippedByResources: 2, notEvaluated: 1}}},
			want:  "no placement found, tier-1: 2 skipped by resources, 1 not evaluated",
		},
		{
			name:  "the verdicts of a tier come in one order",
			tiers: []tierVerdicts{{tier: 1, candidates: 10, verdicts: verdictCounts{failedVerify: 1, skippedByResources: 2, notEvaluated: 3, passedOver: 4}}},
			want:  "no placement found, tier-1: 1 failed verification, 2 skipped by resources, 4 not selected, 3 not evaluated",
		},
		{
			name:  "of more tiers than the summary names, the widest are counted",
			tiers: manyTiers,
			want: "no placement found, 3 wider tiers not listed; tier-8: 1 failed verification; tier-7: 1 failed verification; " +
				"tier-6: 1 failed verification; tier-5: 1 failed verification; tier-4: 1 failed verification; tier-3: 1 failed verification; " +
				"tier-2: 1 failed verification; tier-1: 1 failed verification",
		},
		{
			name:  "one tier more than the summary names",
			tiers: manyTiers[:maxSummaryTiers+1],
			want: "no placement found, 1 wider tier not listed; tier-8: 1 failed verification; tier-7: 1 failed verification; " +
				"tier-6: 1 failed verification; tier-5: 1 failed verification; tier-4: 1 failed verification; tier-3: 1 failed verification; " +
				"tier-2: 1 failed verification; tier-1: 1 failed verification",
		},
		{
			name:  "a tier without candidates is not one of those the summary names",
			tiers: gap,
			want: "no placement found, tier-9: 1 failed verification; tier-8: 1 failed verification; tier-7: 1 failed verification; " +
				"tier-6: 1 failed verification; tier-4: 1 failed verification; tier-3: 1 failed verification; tier-2: 1 failed verification; " +
				"tier-1: 1 failed verification",
		},
		{
			// A name is 201 bytes. Two tiers are the most that a summary
			// holds: the six wider ones of the eight that would be named are
			// left out with the three that are not.
			name:     "a summary that is too long leaves out the widest tiers",
			tiers:    manyTiers,
			tierName: func(tier int) string { return strings.Repeat("r", 200) + strconv.Itoa(tier) },
			want: "no placement found, 9 wider tiers not listed; " + strings.Repeat("r", 200) + "2: 1 failed verification; " +
				strings.Repeat("r", 200) + "1: 1 failed verification",
		},
		{
			// A name is 216 bytes. Two tiers are 500 bytes of a summary,
			// and 526 with the count of the tiers that are left out: one
			// tier is named.
			name:     "the count of the tiers that are left out is part of the length",
			tiers:    manyTiers,
			tierName: func(tier int) string { return strings.Repeat("r", 215) + strconv.Itoa(tier) },
			want:     "no placement found, 10 wider tiers not listed; " + strings.Repeat("r", 215) + "1: 1 failed verification",
		},
		{
			// Three names of 601 bytes: the narrowest tier is kept, and cut
			// in the middle of a character, which is left out as a whole.
			name:       "the narrowest tier is cut when it is too long alone",
			tiers:      manyTiers[:3],
			tierName:   func(tier int) string { return strings.Repeat("é", 200) + longName(tier) },
			wantLength: maxSummaryLength - 1,
			wantPrefix: "no placement found, 2 wider tiers not listed; é",
		},
		{
			name:       "the only tier is cut when it is too long",
			tiers:      manyTiers[:1],
			tierName:   func(tier int) string { return strings.Repeat("é", 200) + longName(tier) },
			wantLength: maxSummaryLength - 1,
			wantPrefix: "no placement found, é",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			decision := &jobDecision{tiers: tt.tiers}
			for _, tier := range tt.tiers {
				decision.candidates += tier.candidates
				decision.verdicts.addAll(tier.verdicts)
			}
			name := tierName
			if tt.tierName != nil {
				name = tt.tierName
			}

			summary := decision.searchSummary(name)

			if tt.wantLength > 0 {
				// A summary that is cut wrongly is not printed: it need not
				// be text.
				assert.Equal(t, tt.wantLength, len(summary))
				assert.True(t, utf8.ValidString(summary), "the summary is cut at a character")
				assert.True(t, strings.HasSuffix(summary, "é..."), "the cut is marked")
				assert.True(t, strings.HasPrefix(summary, tt.wantPrefix), "the summary begins with %q", tt.wantPrefix)
				return
			}
			assert.Equal(t, tt.want, summary)
			assert.Regexp(t, searchSummaryFormat, summary)
		})
	}
}

// wantJobDecision is what the record of the search of a job is expected to
// tell: in the line the action logs when the search ends, and in the summary
// of a job that is not placed.
type wantJobDecision struct {
	// winner is the HyperNode that was selected, with its rank, or empty.
	winner string
	rank   int
	// byRetry tells that the retry with other orders selected the winner.
	byRetry bool
	// tiers are the tiers with their candidates, their verdicts and the
	// HyperNodes that were removed before the search. The line tells them
	// for all tiers together, and the summary tells the verdicts by tier.
	tiers []tierVerdicts
	// trials is the number of trials of the job in candidates.
	trials int
	// subJobs counts the searches of the subJobs.
	subJobs subJobSearches
	// retry counts what the retry with other orders of the subJobs did.
	retry retryEnds
	// summary is what the job reports of its search.
	summary string
}

// withoutGradients returns the fixture with no plugin that offers HyperNodes
// for a job: the job is tried in the cluster as a whole.
func (f searchFixture) withoutGradients() searchFixture {
	if f.tiers == nil {
		f.tiers = searchTestTiers()
	}
	for i := range f.tiers {
		for j, plugin := range f.tiers[i].Plugins {
			if plugin.Name == networktopologyaware.PluginName {
				f.tiers[i].Plugins[j].EnabledHyperNodeGradient = ptr.To(false)
			}
		}
	}
	return f
}

// unusableScoreFixture returns a job of two SubGroups of one pod of 6 CPUs
// that needs a rack, in one zone of three racks of one node of 8 CPUs. The
// pods select the first racks, as many as given. minResources keeps the job
// out of the racks, so it is tried in the zone only.
func unusableScoreFixture(selectedRacks int) searchFixture {
	tree := newRackTree([]int{3}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("6", "1Gi"))
	minResources := api.BuildResourceList("12", "2Gi")
	podGroup.Spec.MinResources = &minResources
	pool := map[string]string{"pool": "a"}
	for _, pod := range pods {
		pod.Spec.NodeSelector = pool
	}
	for rack := 0; rack < selectedRacks; rack++ {
		tree.labelRack(0, rack, pool)
	}
	return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
}

// taintRack taints the nodes of a rack of the first zone.
func (tree *rackTree) taintRack(rack int) {
	for _, node := range tree.nodes {
		if tree.rackOfNode[node.Name] == rackTreeRack(0, rack) {
			node.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
		}
	}
}

// rackJobFixture returns the job of two tasks of 4 CPUs that must share a
// rack, in one zone of racks of four 8-CPU nodes. usedCPU lists the CPUs in
// use on the nodes of every rack. The fuller a rack is with the job in it, the
// higher it scores, unless it has fewer CPUs free in all than the job
// requests: it then scores lowest.
func rackJobFixture(usedCPU ...[]int) searchFixture {
	tree := newRackTree([]int{len(usedCPU)}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
	for rack, used := range usedCPU {
		pods = append(pods, searchTestOccupants(0, rack, used)...)
	}
	return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
}

// zoneJobFixture returns a job of two tasks of 6 CPUs that must share a zone
// and select the nodes of pool a, in two zones of two racks of four 8-CPU
// nodes. The nodes of the first zone are of pool a and have 4 CPUs in use: a
// rack has the CPUs of the job free in all, and no node has room for a task.
// The nodes of the second zone are free and of no pool.
func zoneJobFixture() searchFixture {
	tree := newRackTree([]int{2, 2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	pool := map[string]string{"pool": "a"}
	podGroup := util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
		schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier)
	var pods []*v1.Pod
	for i := 0; i < 2; i++ {
		pods = append(pods, searchTestTask(fmt.Sprintf("task-%d", i), "6", "worker", nil, pool))
	}
	for rack := 0; rack < 2; rack++ {
		tree.labelRack(0, rack, pool)
		pods = append(pods, searchTestOccupants(0, rack, []int{4, 4, 4, 4})...)
	}
	return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
}

// nominatedShortFixture returns a job of two SubGroups that need a rack, in
// one rack of two nodes of 4 CPUs: n, two pods of 1 CPU that preemption
// nominated to the first node, and x, a pod of 3 CPUs. The second node has 2
// CPUs free. With the pods of n on the first node, no node has room for x.
func nominatedShortFixture() searchFixture {
	nominatedNode := rackTreeNode(0, 0, 0)
	tree := newRackTree([]int{1}, 2, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	var pods []*v1.Pod
	for i := 0; i < 2; i++ {
		nominated := retryTestPod(fmt.Sprintf("n-%d", i), "n", 0, "1", "")
		nominated.Status.NominatedNodeName = nominatedNode
		pods = append(pods, nominated)
	}
	pods = append(pods, retryTestPod("x", "x", 1, "3", ""))
	fixture := retryTestFixture(tree, retryTestJob(3, retryTestPolicy("n", searchTestRackTier, 2, 1), retryTestPolicy("x", searchTestRackTier, 1, 1)),
		pods, searchTestOccupants(0, 0, []int{0, 2}))
	fixture.prepare = func(ssn *framework.Session) {
		for id, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
			if strings.Contains(string(id), "/n-") {
				subJob.NominatedHyperNode = rackTreeRack(0, 0)
			}
		}
	}
	return fixture
}

// What the record of the search of a job holds: one verdict for every
// candidate, by tier, the HyperNodes that were removed before the search by
// the step that removed them, the winner with its rank, and the searches of
// the subJobs. A job that is not placed reports the summary of its search.
func TestAllocateDecisionRecord(t *testing.T) {
	const (
		rackTier = searchTestRackTier
		zoneTier = searchTestZoneTier
		// The cluster as a whole is a tier of its own.
		clusterTier = searchTestZoneTier + 1
	)
	// A job that must fit a rack is not offered the zone and the cluster.
	rackJobRemoved := []tierVerdicts{
		{tier: zoneTier, removed: removedCounts{removedByContainerRules: 1}},
		{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
	}
	racksOf := func(racks tierVerdicts) []tierVerdicts {
		racks.tier = rackTier
		return append([]tierVerdicts{racks}, rackJobRemoved...)
	}
	tests := []struct {
		name    string
		fixture func() searchFixture
		// keys are the arguments of the action besides those of the record.
		keys      []string
		callbacks *searchCallbacks
		want      wantJobDecision
	}{
		{
			// The fullest rack is ranked first and repels the tasks. The
			// second one has room for both.
			name: "the first rack in rank order fails verification and the second one is selected",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{0, 0, 0, 0}, []int{4, 0, 0, 0}, []int{4, 4, 4, 0}, []int{4, 4, 8, 8})
				fixture.tree.taintRack(3)
				return fixture
			},
			want: wantJobDecision{
				winner: rackTreeRack(0, 2), rank: 2,
				tiers:   racksOf(tierVerdicts{candidates: 4, verdicts: verdictCounts{selected: 1, failedVerify: 1, notEvaluated: 2}}),
				trials:  2,
				subJobs: subJobSearches{searches: 2, placed: 1, candidates: 2, verdicts: verdictCounts{selected: 1, failedVerify: 1}, trials: 2},
			},
		},
		{
			// The fullest rack has the CPUs of the job free in all, and no
			// node with room for a task.
			name: "with the fit bound the first rack in rank order is skipped by resources",
			fixture: func() searchFixture {
				return rackJobFixture([]int{0, 0, 0, 0}, []int{4, 0, 0, 0}, []int{4, 4, 4, 0}, []int{6, 6, 6, 6})
			},
			keys: []string{conf.EnableHyperNodeFitBoundKey},
			want: wantJobDecision{
				winner: rackTreeRack(0, 2), rank: 2,
				tiers:   racksOf(tierVerdicts{candidates: 4, verdicts: verdictCounts{selected: 1, skippedByResources: 1, notEvaluated: 2}}),
				trials:  1,
				subJobs: subJobSearches{searches: 2, placed: 1, candidates: 2, verdicts: verdictCounts{selected: 1, skippedByResources: 1}, trials: 1},
			},
		},
		{
			// The job has one SubJob, which the fit bound leaves out of the
			// racks and the zone whose nodes have no room for a task. In the
			// other zone its tasks are tried and find no node they select.
			name:    "a HyperNode that the fit bound leaves the only SubJob out of is skipped for the job",
			fixture: zoneJobFixture,
			keys:    []string{conf.EnableHyperNodeFitBoundKey},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 4, verdicts: verdictCounts{failedVerify: 2, skippedByResources: 2}},
					{tier: zoneTier, candidates: 2, verdicts: verdictCounts{failedVerify: 1, skippedByResources: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials: 3,
				// The SubJob is searched in each rack, and in each zone in
				// its racks and in the zone.
				subJobs: subJobSearches{searches: 6, candidates: 10, verdicts: verdictCounts{failedVerify: 5, skippedByResources: 5}, trials: 5},
				summary: "no placement found, tier-2: 1 failed verification, 1 skipped by resources; tier-1: 2 failed verification, 2 skipped by resources",
			},
		},
		{
			name:    "without the fit bound the tasks are tried in every HyperNode",
			fixture: zoneJobFixture,
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 4, verdicts: verdictCounts{failedVerify: 4}},
					{tier: zoneTier, candidates: 2, verdicts: verdictCounts{failedVerify: 2}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials:  6,
				subJobs: subJobSearches{searches: 6, candidates: 10, verdicts: verdictCounts{failedVerify: 10}, trials: 10},
				summary: "no placement found, tier-2: 2 failed verification; tier-1: 4 failed verification",
			},
		},
		{
			// minResources is what the tasks request in all. No rack has as
			// much left.
			name: "every rack is removed by the check of the total resources",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{7, 7, 7, 7}, []int{8, 8, 8, 4})
				minResources := api.BuildResourceList("8", "2Gi")
				fixture.podGroups[0].Spec.MinResources = &minResources
				return fixture
			},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedByTotalResources: 2}},
					{tier: zoneTier, removed: removedCounts{removedByContainerRules: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				summary: "no placement exists, no hyperNode is available",
			},
		},
		{
			// minResources is twice what the two tasks request. The rack has
			// room for both on its first node, and less free in all than
			// minResources: the job is not tried in it, and no placement
			// exists by what the PodGroup declares.
			name: "a rack with room for the tasks and less free than minResources is removed",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{0, 4, 8, 8})
				minResources := api.BuildResourceList("16", "4Gi")
				fixture.podGroups[0].Spec.MinResources = &minResources
				return fixture
			},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedByTotalResources: 1}},
					{tier: zoneTier, removed: removedCounts{removedByContainerRules: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				summary: "no placement exists, no hyperNode is available",
			},
		},
		{
			// A job with soft network topology may use any HyperNode. No
			// node has room for a task: the racks and the zone are skipped
			// by resources, and the cluster as a whole, which the fit bound
			// never rules out, is tried.
			name: "the cluster as a whole is tried for a job with soft network topology",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{6, 6, 6, 6}, []int{6, 6, 6, 6})
				fixture.podGroups[0] = util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "soft", searchTestRackTier)
				return fixture
			},
			keys: []string{conf.EnableHyperNodeFitBoundKey},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 2, verdicts: verdictCounts{skippedByResources: 2}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{skippedByResources: 1}},
					{tier: clusterTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
				},
				trials: 1,
				// The only subJob is searched in each candidate of the job,
				// among the candidate and the HyperNodes inside it.
				subJobs: subJobSearches{searches: 4, candidates: 9, verdicts: verdictCounts{failedVerify: 1, skippedByResources: 8}, trials: 1},
				summary: "no placement found, tier-3: 1 failed verification; tier-2: 1 skipped by resources; tier-1: 2 skipped by resources",
			},
		},
		{
			// The job can use no node of the first rack, and the last rack
			// has no room for a task.
			name: "a rack without a node the job can use is removed",
			fixture: func() searchFixture {
				return rackJobFixture([]int{0, 0, 0, 0}, []int{6, 6, 6, 6}).withNodeRule(rackTreeNodes(0, 0, 1, 2, 3)...)
			},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}, removed: removedCounts{removedWithoutUsableNode: 1}},
					{tier: zoneTier, removed: removedCounts{removedByContainerRules: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials:  1,
				subJobs: subJobSearches{searches: 1, candidates: 1, verdicts: verdictCounts{failedVerify: 1}, trials: 1},
				summary: "no placement found, tier-1: 1 failed verification",
			},
		},
		{
			// The queue can use no node of the first rack.
			name: "a rack without a node the queue can use is removed when the racks are compared by those nodes",
			fixture: func() searchFixture {
				return rackJobFixture([]int{0, 0, 0, 0}, []int{6, 6, 6, 6}).withQueueNodeGroup(rackTreeNodes(0, 0, 1, 2, 3)...)
			},
			keys: []string{conf.EnableHyperNodeQueueNodeFilterKey},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}, removed: removedCounts{removedByQueueNodeFilter: 1}},
					{tier: zoneTier, removed: removedCounts{removedByContainerRules: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials:  1,
				subJobs: subJobSearches{searches: 1, candidates: 1, verdicts: verdictCounts{failedVerify: 1}, trials: 1},
				summary: "no placement found, tier-1: 1 failed verification",
			},
		},
		{
			// The first rack cannot be scored, so the racks are not ranked:
			// the job is tried in all of them and fits the two others, of
			// which the fuller one is chosen.
			name: "a layer that cannot be ranked is tried as a whole",
			fixture: func() searchFixture {
				return rackJobFixture([]int{0, 0, 0, 0}, []int{4, 0, 0, 0}, []int{4, 4, 4, 0})
			},
			callbacks: &searchCallbacks{unscorable: sets.New(rackTreeRack(0, 0))},
			want: wantJobDecision{
				winner:  rackTreeRack(0, 2),
				tiers:   racksOf(tierVerdicts{candidates: 3, verdicts: verdictCounts{selected: 1, failedVerify: 1, passedOver: 1}}),
				trials:  3,
				subJobs: subJobSearches{searches: 3, placed: 2, candidates: 3, verdicts: verdictCounts{selected: 2, passedOver: 1}, trials: 3},
			},
		},
		{
			// The zones are ranked 0, 1: the job can only wait in the first
			// one and is ready in the second.
			name: "a zone in which the job can only wait is not selected when another one makes it ready",
			fixture: func() searchFixture {
				return waitTestFixture(1, zoneReleasing, zoneFree)
			},
			keys:      []string{conf.EnableSubGroupJobRankVerifyKey},
			callbacks: &searchCallbacks{scores: waitTestRank(0, 1)},
			want: wantJobDecision{
				winner: rackTreeZone(1), rank: 2,
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedByTotalResources: 4}},
					{tier: zoneTier, candidates: 2, verdicts: verdictCounts{selected: 1, passedOver: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials: 2,
				// In either zone the first SubGroup is placed in the first
				// of two racks, which is then left with less than the second
				// SubGroup requests: that one has the other rack only.
				subJobs: subJobSearches{searches: 4, placed: 4, candidates: 6, verdicts: verdictCounts{selected: 4, notEvaluated: 2}, trials: 4},
			},
		},
		{
			// The zones are ranked 0, 1, 2: the job can only wait in the
			// first and the last one, and does not fit the second.
			name: "the first zone in which the job can only wait is selected when no zone makes it ready",
			fixture: func() searchFixture {
				return waitTestFixture(1, zoneReleasing, zoneRejecting, zoneReleasing)
			},
			keys:      []string{conf.EnableSubGroupJobRankVerifyKey},
			callbacks: &searchCallbacks{scores: waitTestRank(0, 1, 2)},
			want: wantJobDecision{
				winner: rackTreeZone(0), rank: 1,
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedByTotalResources: 6}},
					{tier: zoneTier, candidates: 3, verdicts: verdictCounts{selected: 1, failedVerify: 1, passedOver: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				// The first zone is tried a second time.
				trials: 4,
				// A trial in a zone in which the job waits searches the
				// SubGroups as above. In the zone whose nodes the pods do
				// not select, both SubGroups are tried in both racks.
				subJobs: subJobSearches{searches: 8, placed: 6, candidates: 13, verdicts: verdictCounts{selected: 6, failedVerify: 4, notEvaluated: 3}, trials: 10},
			},
		},
		{
			// The zones are ranked 0, 1, 2. The pods select no node of the
			// first one. The job can only wait in the two others, which are
			// given up for the time being, and whose nodes take no pod when
			// they are tried again. The job is left waiting in the first of
			// them, where its first trial placed it; the other one failed
			// verification when it was tried last.
			name: "the first zone in which the job could only wait is selected when none takes the job again",
			fixture: func() searchFixture {
				return waitTestFixture(1, zoneRejecting, zoneReleasing, zoneReleasing).withZonesTakenOnce("", "")
			},
			keys:      []string{conf.EnableSubGroupJobRankVerifyKey},
			callbacks: &searchCallbacks{scores: waitTestRank(0, 1, 2)},
			want: wantJobDecision{
				winner: rackTreeZone(1), rank: 2,
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedByTotalResources: 6}},
					{tier: zoneTier, candidates: 3, verdicts: verdictCounts{selected: 1, failedVerify: 2}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				// The two zones in which the job waited are tried twice.
				// Placing the tasks of a first trial again is no trial.
				trials: 5,
				// A trial in which the job waits searches the SubGroups as
				// above. In the first zone, and in the second trials of the
				// others, both SubGroups are tried in both racks.
				subJobs: subJobSearches{searches: 10, placed: 4, candidates: 18, verdicts: verdictCounts{selected: 4, failedVerify: 12, notEvaluated: 2}, trials: 16},
			},
		},
		{
			// The zone has two nodes besides those of its racks, and the job
			// can use those two only. A SubGroup needs a rack: none is left
			// for it in the zone, and none was removed for its resources. The
			// zone was tried, and nothing in it was skipped by resources.
			name: "a zone in which no SubGroup has a rack the job can use fails verification",
			fixture: func() searchFixture {
				fixture := waitTestFixture(1, zoneFree)
				for _, name := range []string{"zone-0-node-a", "zone-0-node-b"} {
					fixture.tree.nodes = append(fixture.tree.nodes, util.BuildNode(name,
						api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}), map[string]string{"pool": "a"}))
					fixture.tree.realNodes[rackTreeZone(0)].Insert(name)
				}
				return fixture.withNodeRule(rackTreeNode(0, 0, 0), rackTreeNode(0, 1, 0))
			},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedWithoutUsableNode: 2}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				subJobs: subJobSearches{searches: 2},
				summary: "no placement found, tier-2: 1 failed verification",
			},
		},
		{
			// The search finds the second SubGroup without room after the
			// first one in every candidate. The retry places the job with
			// the second SubGroup first.
			name:    "the retry with another order of the SubGroups selects a candidate that failed verification",
			fixture: func() searchFixture { return contentionFixture(2) },
			keys:    []string{conf.EnableSubJobOrderRetryKey},
			want: wantJobDecision{
				winner: rackTreeZone(0), byRetry: true,
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 2, verdicts: verdictCounts{failedVerify: 2}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{selected: 1}},
					{tier: clusterTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
				},
				retry: retryEnds{succeeded: 1, failed: 1, skippedByResources: 1, trials: 2},
				// The four trials of the search, and those of the retry in the
				// second rack and in the zone. The first rack has too little
				// free for the job and is not tried again.
				trials: 6,
				// The trials of the search place the first SubGroup and try
				// the second one where a rack is left with a CPU: in no
				// HyperNode of the first rack, in the second rack otherwise.
				// The retry tries the second SubGroup alone in the second
				// rack, and places both in the zone.
				subJobs: subJobSearches{searches: 11, placed: 6, candidates: 13, verdicts: verdictCounts{selected: 6, failedVerify: 4, notEvaluated: 3}, trials: 10},
			},
		},
		{
			// No order of the SubGroups places the job. The racks have less
			// free than the job requests and are not tried again, the zone
			// is, and the cluster has the nodes of the zone.
			name:    "the retry with other orders of the SubGroups selects no candidate",
			fixture: nowhereFixture,
			keys:    []string{conf.EnableSubJobOrderRetryKey},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 2, verdicts: verdictCounts{failedVerify: 2}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
					{tier: clusterTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
				},
				retry:  retryEnds{failed: 1, skippedByResources: 2, sameNodes: 1, trials: 1},
				trials: 5,
				// Every trial searches the three SubGroups. A trial of the
				// search places the first one, in the first of two racks
				// where it has two, and tries the others in the second rack,
				// whose node they do not select: the first rack is full. The
				// trial of the retry places one of them in the first rack
				// and the SubGroup that may use any node in the second.
				subJobs: subJobSearches{searches: 15, placed: 6, candidates: 16, verdicts: verdictCounts{selected: 6, failedVerify: 7, notEvaluated: 3}, trials: 13},
				summary: "no placement found, tier-3: 1 failed verification; tier-2: 1 failed verification; tier-1: 2 failed verification",
			},
		},
		{
			// The job may use the zone, and its racks come first.
			name: "the HyperNodes of the tiers after that of the winner are not evaluated",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{0, 0, 0, 0}, []int{4, 4, 4, 0})
				fixture.podGroups[0] = util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier)
				return fixture
			},
			want: wantJobDecision{
				winner: rackTreeRack(0, 1), rank: 1,
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 2, verdicts: verdictCounts{selected: 1, notEvaluated: 1}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{notEvaluated: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials:  1,
				subJobs: subJobSearches{searches: 1, placed: 1, candidates: 1, verdicts: verdictCounts{selected: 1}, trials: 1},
			},
		},
		{
			// The racks cannot be ranked, so the job is tried in both. Its
			// tasks fit either, where its SubJob is not placed for the score
			// of the rack.
			name: "a HyperNode without a usable score fails verification although the tasks fit it",
			fixture: func() searchFixture {
				return rackJobFixture([]int{0, 0, 0, 0}, []int{4, 0, 0, 0})
			},
			callbacks: &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 0): math.Inf(-1), rackTreeRack(0, 1): math.Inf(-1)}},
			want: wantJobDecision{
				tiers:   racksOf(tierVerdicts{candidates: 2, verdicts: verdictCounts{failedVerify: 2}}),
				trials:  2,
				subJobs: subJobSearches{searches: 2, candidates: 2, verdicts: verdictCounts{passedOver: 2}, trials: 2},
				summary: "no placement found, tier-1: 2 failed verification",
			},
		},
		{
			// The first rack has no usable score, so the racks of a SubGroup
			// are not ranked: the first SubGroup is tried in all three, fits
			// the first two and is placed in the second. The other one fits
			// the first rack only and is not placed for its score.
			name:      "the HyperNodes of a SubGroup that cannot be ranked are tried as a whole",
			fixture:   func() searchFixture { return unusableScoreFixture(2) },
			callbacks: &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 0): math.Inf(-1)}},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedByTotalResources: 3}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials:  1,
				subJobs: subJobSearches{searches: 2, placed: 1, candidates: 5, verdicts: verdictCounts{selected: 1, failedVerify: 2, passedOver: 2}, trials: 5},
				summary: "no placement found, tier-2: 1 failed verification",
			},
		},
		{
			// The last rack has no usable score, so the racks of a SubGroup
			// are not ranked. The pods select the first rack only: the first
			// SubGroup is tried in all three and placed in the first, and
			// the other one fits neither of the two that are left.
			name:      "a SubGroup fits none of the HyperNodes that are tried as a whole",
			fixture:   func() searchFixture { return unusableScoreFixture(1) },
			callbacks: &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 2): math.Inf(-1)}},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, removed: removedCounts{removedByTotalResources: 3}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
					{tier: clusterTier, removed: removedCounts{removedByContainerRules: 1}},
				},
				trials:  1,
				subJobs: subJobSearches{searches: 2, placed: 1, candidates: 5, verdicts: verdictCounts{selected: 1, failedVerify: 4}, trials: 5},
				summary: "no placement found, tier-2: 1 failed verification",
			},
		},
		{
			// The first SubGroup is placed by its nomination in every
			// candidate, and the fit bound leaves the other one out: the
			// job was tried, although no SubGroup was tried in a HyperNode.
			name:    "a HyperNode in which a SubGroup is placed by its nomination is not skipped",
			fixture: nominatedShortFixture,
			keys:    []string{conf.EnableHyperNodeFitBoundKey},
			want: wantJobDecision{
				tiers: []tierVerdicts{
					{tier: rackTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
					{tier: zoneTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
					{tier: clusterTier, candidates: 1, verdicts: verdictCounts{failedVerify: 1}},
				},
				trials:  3,
				subJobs: subJobSearches{searches: 3, candidates: 3, verdicts: verdictCounts{skippedByResources: 3}},
				summary: "no placement found, tier-3: 1 failed verification; tier-2: 1 failed verification; tier-1: 1 failed verification",
			},
		},
		{
			// Without a plugin that offers HyperNodes the job is tried in the
			// cluster as a whole, of whose nodes it can use none. No rack
			// and no zone was held back.
			name: "the cluster is removed when the job can use none of its nodes and no plugin offers HyperNodes",
			fixture: func() searchFixture {
				return rackJobFixture([]int{0, 0, 0, 0}).withNodeRule(rackTreeNodes(0, 0, 1, 2, 3)...).withoutGradients()
			},
			want: wantJobDecision{
				tiers:   []tierVerdicts{{tier: clusterTier, removed: removedCounts{removedWithoutUsableNode: 1}}},
				summary: "no placement exists, no hyperNode is available",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			callbacks := tt.callbacks
			if callbacks == nil {
				callbacks = &searchCallbacks{}
			}
			logs := collectLogs(t, "4")
			ssn, test := tt.fixture().open(callbacks, withDecisionRecord(append([]string{conf.EnableDeterministicTieBreakKey}, tt.keys...)...)...)
			defer test.Close()
			logs.take()

			test.Run([]framework.Action{New()})

			logged := logs.take()
			job := ssn.Jobs[searchTestJobID()]
			decision := decisionOf(t, readDecisionLines(t, logged), job.UID)
			assert.Equal(t, tt.want.winner, decision.hyperNode)
			assert.Equal(t, tt.want.winner != "", len(placedNodes(job))+len(job.TaskStatusIndex[api.Pipelined]) > 0, "tasks are placed when a HyperNode was selected")
			assert.Equal(t, tt.want.rank, decision.rank)
			// Only a HyperNode that the retry selected has neither a rank
			// nor a score.
			assert.Equal(t, tt.want.byRetry, decision.placed && decision.rank == 0 && !decision.scored)
			// Every HyperNode of the tiers is a candidate with one verdict,
			// or was removed before the search.
			candidates := 0
			var verdicts verdictCounts
			var removed removedCounts
			for _, tier := range tt.want.tiers {
				assert.Equal(t, ssn.HyperNodesSetByTier[tier.tier].Len(), tier.candidates+tier.removed.total(), "HyperNodes of tier %d", tier.tier)
				candidates += tier.candidates
				verdicts.addAll(tier.verdicts)
				for step, hyperNodes := range tier.removed {
					removed[step] += hyperNodes
				}
			}
			assert.Equal(t, candidates, decision.candidates)
			assert.Equal(t, verdicts, decision.verdicts)
			assert.Equal(t, removed.String(), decision.removed, "HyperNodes removed before the search")
			assert.Equal(t, tt.want.trials, decision.trials, "trials of the job")
			assert.Equal(t, tt.want.subJobs.String(), decision.subJobs, "searches of the subJobs")
			assert.Equal(t, tt.want.retry.String(), decision.retry, "what the retry did")
			assert.Equal(t, tt.want.summary, job.SearchSummary)
			assert.Equal(t, tt.want.summary, decision.summary)
			assert.NotContains(t, logged, "inconsistent")
		})
	}
}

// statusRecorder records what the scheduler writes of the status of PodGroups
// and of pods. A PodGroup that is written is given back to the cache, as the
// informer gives it back in a cluster: the next session compares what it
// reports with what was written.
type statusRecorder struct {
	util.FakeStatusUpdater
	cache *cache.SchedulerCache

	mutex sync.Mutex
	// podGroupWrites counts the writes of the status of a PodGroup, by its
	// name.
	podGroupWrites map[string]int
	podMessages    []string
	version        int
}

func (r *statusRecorder) UpdatePodGroup(podGroup *api.PodGroup) (*api.PodGroup, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.podGroupWrites == nil {
		r.podGroupWrites = map[string]int{}
	}
	r.podGroupWrites[podGroup.Name]++
	written := &schedulingv1beta1.PodGroup{}
	if err := schedulingscheme.Scheme.Convert(&podGroup.PodGroup, written, nil); err != nil {
		return nil, err
	}
	before := written.DeepCopy()
	r.version++
	written.ResourceVersion = strconv.Itoa(r.version)
	r.cache.UpdatePodGroupV1beta1(before, written)
	return podGroup, nil
}

func (r *statusRecorder) UpdatePodStatus(pod *v1.Pod) (*v1.Pod, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	for _, condition := range pod.Status.Conditions {
		if condition.Type == v1.PodScheduled {
			r.podMessages = append(r.podMessages, condition.Message)
		}
	}
	return pod, nil
}

// eventRecorder keeps the events that tell that a PodGroup is unschedulable,
// by the name of the PodGroup.
type eventRecorder struct {
	mutex         sync.Mutex
	unschedulable map[string][]string
}

func (r *eventRecorder) Event(object runtime.Object, _, reason, message string) {
	podGroup, isPodGroup := object.(*schedulingv1beta1.PodGroup)
	if !isPodGroup || reason != string(scheduling.PodGroupUnschedulableType) {
		return
	}
	r.mutex.Lock()
	defer r.mutex.Unlock()
	if r.unschedulable == nil {
		r.unschedulable = map[string][]string{}
	}
	r.unschedulable[podGroup.Name] = append(r.unschedulable[podGroup.Name], message)
}

func (r *eventRecorder) Eventf(object runtime.Object, eventType, reason, format string, args ...interface{}) {
	r.Event(object, eventType, reason, fmt.Sprintf(format, args...))
}

func (r *eventRecorder) AnnotatedEventf(object runtime.Object, _ map[string]string, eventType, reason, format string, args ...interface{}) {
	r.Eventf(object, eventType, reason, format, args...)
}

// unschedulableMessage returns the message of the condition that tells that
// the PodGroup of the job is unschedulable.
func unschedulableMessage(job *api.JobInfo) string {
	for _, condition := range job.PodGroup.Status.Conditions {
		if condition.Type == scheduling.PodGroupUnschedulableType {
			return condition.Message
		}
	}
	return ""
}

// A job that stays pending and is searched from the same state in every
// session reports the same summary in every session, whatever the other
// arguments of the action are: the summary holds counts of candidates by how
// they were left, which do not depend on the order the candidates were tried
// in, and that order changes with the tie round of the job, or at random.
// What the job reports besides the summary is what it reports without the
// record, session by session, so the status of the PodGroup is written as
// often as without it. The pods report nothing of the search.
//
// The job is the only one that is pending here, so every session searches it
// from the same state. TestAllocateDecisionRecordFollowsJobThatWaitsAhead has
// a job searched before it that waits in another place from session to
// session, TestAllocateDecisionRecordWithUnschedulableJobCache the cache of
// unschedulable jobs, and TestAllocateDecisionRecordAfterLaterAction another
// action after allocate.
//
// Twenty sessions run on one scheduler cache with one action, as in the
// scheduler: enough for the tie round to put each of the four tied candidates
// first.
func TestAllocateDecisionRecordAcrossSessions(t *testing.T) {
	const sessions = 20
	every := []string{
		conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey, conf.EnableSubGroupJobRankVerifyKey,
		conf.EnableHyperNodeQueueNodeFilterKey,
	}
	searches := []struct {
		name string
		keys []string
		// undeclared makes every SubGroup a kind of its own in the retry.
		undeclared bool
	}{
		{name: "ties at random"},
		{name: "ties by round", keys: []string{conf.EnableDeterministicTieBreakKey}},
		{name: "ties by round, with the fit bound", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey}},
		{name: "every argument but the retry", keys: every},
		{name: "every argument", keys: append([]string{conf.EnableSubJobOrderRetryKey}, every...)},
		{name: "every argument, without kinds of SubGroups", keys: append([]string{conf.EnableSubJobOrderRetryKey}, every...), undeclared: true},
	}
	scenarios := []struct {
		name    string
		fixture func() searchFixture
	}{
		{
			// Every rack has room for one of the two tasks, so the racks
			// score the same.
			name:    "a job that fits none of four tied racks",
			fixture: tiedRacksFixture,
		},
		{
			// Two racks repel the tasks and two have room for one of them.
			name: "a job that fits none of four racks for two reasons",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{4, 6, 6, 8}, []int{4, 4, 8, 8}, []int{4, 6, 6, 8}, []int{4, 4, 8, 8})
				fixture.tree.taintRack(1)
				fixture.tree.taintRack(3)
				return fixture
			},
		},
		{
			// The job can use two nodes of the first rack only, and its queue
			// none of the last rack.
			name: "a job that is kept off nodes and whose queue is kept off a rack",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{4, 6, 6, 8}, []int{4, 6, 6, 8}, []int{4, 6, 6, 8}, []int{0, 0, 0, 0})
				fixture = fixture.withQueueNodeGroup(rackTreeNodes(3, 0, 1, 2, 3)...)
				rule := &searchNodeRule{excluded: sets.New(rackTreeNodes(0, 0, 1)...)}
				fixture.tiers[1].Plugins = append(fixture.tiers[1].Plugins, conf.PluginOption{Name: rule.Name(), EnabledHyperNodeGradient: ptr.To(true)})
				fixture.plugins[rule.Name()] = func(framework.Arguments) framework.Plugin { return rule }
				return fixture
			},
		},
		{
			// Three zones of two racks, each rack with room for one task of
			// a SubGroup of two.
			name: "a job with SubGroups that fits none of three tied zones",
			fixture: func() searchFixture {
				tree := newRackTree([]int{2, 2, 2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				podGroup, pods := searchTestSubGroupJob(2, 2, api.BuildResourceList("4", "1Gi"))
				for zone := 0; zone < 3; zone++ {
					for rack := 0; rack < 2; rack++ {
						pods = append(pods, searchTestOccupants(zone, rack, []int{4, 6, 6, 8})...)
					}
				}
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
		},
		{
			// The SubGroups stand in each other's way in every order.
			name:    "a job whose SubGroups are tried again in other orders",
			fixture: nowhereFixture,
		},
		{
			// No plugin offers HyperNodes, so the job is tried in the cluster
			// and reports nothing of the HyperNodes. No node has room for the
			// first task, and the second one, which is not tried, has no
			// message of its own: it reports what the job reports, without
			// the summary of the search.
			name: "a job with a task that reports what the job reports",
			fixture: func() searchFixture {
				return rackJobFixture([]int{6, 6, 6, 6}, []int{6, 6, 6, 6}).withoutGradients()
			},
		},
	}
	for _, scenario := range scenarios {
		for _, search := range searches {
			t.Run(scenario.name+"/"+search.name, func(t *testing.T) {
				t.Cleanup(framework.CleanupPluginBuilders)
				type outcome struct {
					conditions, events []string
					podGroupWrites     int
					podMessages        []string
				}
				outcomes := map[bool]outcome{}
				for _, record := range []bool{false, true} {
					recorded := newRecordedSessions(t, scenario.fixture(), &searchCallbacks{undeclared: search.undeclared})
					keys := append([]string{conf.EnableHyperNodeRankVerifyKey}, search.keys...)
					if record {
						keys = append(keys, conf.EnableHyperNodeDecisionRecordKey)
					}
					var result outcome
					for session := 0; session < sessions; session++ {
						jobs := recorded.run(keys, func(ssn *framework.Session) {
							require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]), "session %d", session)
						})
						result.conditions = append(result.conditions, unschedulableMessage(jobs[searchTestJobID()]))
					}
					result.events, result.podGroupWrites = recorded.events.unschedulable[searchTestJob], recorded.status.podGroupWrites[searchTestJob]
					result.podMessages = recorded.status.podMessages
					outcomes[record] = result
				}

				without, with := outcomes[false], outcomes[true]
				require.Len(t, with.events, sessions, "every session reports the PodGroup unschedulable")
				summary := searchSummaryOf(with.conditions[0])
				require.NotEmpty(t, summary, with.conditions[0])
				assert.Regexp(t, searchSummaryFormat, summary)
				for session := 0; session < sessions; session++ {
					assert.Equal(t, summary, searchSummaryOf(with.conditions[session]), "summary of session %d", session)
					assert.Equal(t, summary, searchSummaryOf(with.events[session]), "summary in the event of session %d", session)
					assert.Equal(t, without.conditions[session], withoutSearchSummary(with.conditions[session], summary), "condition of session %d", session)
					assert.Equal(t, without.events[session], withoutSearchSummary(with.events[session], summary), "event of session %d", session)
					assert.Empty(t, searchSummaryOf(without.conditions[session]))
				}
				// The first session writes that the PodGroup is unschedulable,
				// and no session after it has anything else to write.
				assert.Equal(t, 1, without.podGroupWrites, "writes of the status of the PodGroup without the record")
				assert.Equal(t, without.podGroupWrites, with.podGroupWrites, "writes of the status of the PodGroup")
				assert.ElementsMatch(t, without.podMessages, with.podMessages, "what the pods report")
			})
		}
	}
}

// deepTree returns a tree of four tiers: racks of one node of 8 CPUs, four of
// them in a row, four rows in a hall and four halls in a site.
func deepTree() *rackTree {
	const fanOut = 4
	tree := &rackTree{hyperNodes: map[string]*api.HyperNodeInfo{}, byTier: map[int]sets.Set[string]{}, realNodes: map[string]sets.Set[string]{}, rackOfNode: map[string]string{}}
	member := func(name string, memberType topologyv1alpha1.MemberType) api.MemberConfig {
		return api.MemberConfig{Name: name, Type: memberType, Selector: "exact"}
	}
	var build func(name string, tier int) sets.Set[string]
	build = func(name string, tier int) sets.Set[string] {
		nodes := sets.New[string]()
		var members []api.MemberConfig
		var children []string
		if tier == searchTestRackTier {
			node := name + "-node"
			tree.nodes = append(tree.nodes, util.BuildNode(node, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}), nil))
			tree.rackOfNode[node] = name
			nodes.Insert(node)
			members = append(members, member(node, topologyv1alpha1.MemberTypeNode))
		} else {
			for i := 0; i < fanOut; i++ {
				child := fmt.Sprintf("%s-%d", name, i)
				nodes = nodes.Union(build(child, tier-1))
				tree.hyperNodes[child].Parent = name
				members = append(members, member(child, topologyv1alpha1.MemberTypeHyperNode))
				children = append(children, child)
			}
		}
		info := api.NewHyperNodeInfo(api.BuildHyperNode(name, tier, members))
		info.Children.Insert(children...)
		tree.hyperNodes[name] = info
		if tree.byTier[tier] == nil {
			tree.byTier[tier] = sets.New[string]()
		}
		tree.byTier[tier].Insert(name)
		tree.realNodes[name] = nodes
		return nodes
	}
	build("site", 4)
	return tree
}

// The summary of a search stays short whatever the number of candidates: it
// has one entry for a tier. A job that may use any HyperNode of a tree of four
// tiers with 64 racks, and fits none, reports four entries.
func TestAllocateDecisionRecordOfManyCandidates(t *testing.T) {
	const siteTier = 4
	tree := deepTree()
	podGroup := util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
		schedulingv1beta1.PodGroupInqueue, "hard", siteTier)
	// The tasks select nodes of a pool that has none.
	pool := map[string]string{"pool": "a"}
	pods := []*v1.Pod{searchTestTask("task-0", "4", "worker", nil, pool), searchTestTask("task-1", "4", "worker", nil, pool)}
	fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
	logs := collectLogs(t, "4")
	ssn, test := fixture.open(&searchCallbacks{}, withDecisionRecord(conf.EnableDeterministicTieBreakKey)...)
	defer test.Close()
	logs.take()

	test.Run([]framework.Action{New()})

	job := ssn.Jobs[searchTestJobID()]
	require.Empty(t, placedNodes(job))
	assert.Equal(t, 64+16+4+1, decisionOf(t, readDecisionLines(t, logs.take()), job.UID).candidates)
	assert.Equal(t, "no placement found, tier-4: 1 failed verification; tier-3: 4 failed verification; tier-2: 16 failed verification; "+
		"tier-1: 64 failed verification", job.SearchSummary)
	assert.LessOrEqual(t, len(job.SearchSummary), maxSummaryLength)
	assert.Contains(t, job.FitError(), "; Search: "+job.SearchSummary+"; Node: ")
}

// describeSearchResultWithoutSummary describes the result of a session like
// describeSearchResult, without the summary of the search of a job.
func describeSearchResultWithoutSummary(ssn *framework.Session) string {
	return describeSearch(ssn, (*api.JobInfo).FitErrorForTasks)
}

// assertDecisionInvariants checks what holds for what is logged about every
// search of a job: every candidate has one verdict, a search that selects a
// candidate selects one and, unless the job only waits in it, tried every
// candidate before it and none after it, and a search that selects none came
// to every candidate. The job reports a summary of the search exactly when it
// was not placed, and the summary says that no placement exists only when no
// candidate was tried.
func assertDecisionInvariants(t *testing.T, ssn *framework.Session, job *api.JobInfo, decision decisionLine, context string) {
	t.Helper()
	candidates, verdicts := decision.candidates, decision.verdicts
	assert.Equal(t, candidates, verdicts.total(), "%s: verdicts of the candidates", context)
	tried := verdicts.failedVerify + verdicts.skippedByResources + verdicts.passedOver
	if decision.placed {
		assert.Equal(t, 1, verdicts.selected, context)
		switch {
		case decision.rank == 0 && !decision.scored:
			assert.Zero(t, verdicts.notEvaluated, "%s: the retry follows a search that came to every candidate", context)
		case decision.rank > 0 && ssn.JobReady(job):
			assert.Equal(t, decision.rank-1, tried, "%s: candidates before the winner", context)
			assert.Equal(t, candidates-decision.rank, verdicts.notEvaluated, "%s: candidates after the winner", context)
		case decision.rank > 0:
			// A job that only waits can have been tried in the candidates
			// after the winner as well.
			assert.GreaterOrEqual(t, tried, decision.rank-1, "%s: candidates before the winner", context)
			assert.LessOrEqual(t, verdicts.notEvaluated, candidates-decision.rank, "%s: candidates after the winner", context)
		}
	} else {
		assert.Zero(t, verdicts.selected, context)
		assert.Zero(t, verdicts.notEvaluated, "%s: a search that selects no candidate comes to each", context)
		assert.Regexp(t, searchSummaryFormat, decision.summary, context)
		assert.Equal(t, verdicts.skippedByResources == candidates, strings.HasPrefix(decision.summary, "no placement exists"), "%s: %s", context, decision.summary)
	}
	if decision.subJobs == "" {
		return
	}
	// "<n> searches, <n> placed, <n> candidates: <verdicts>, <n> trials"
	searches, counts, _ := strings.Cut(decision.subJobs, " candidates: ")
	listed := strings.Split(counts, ", ")
	subJobVerdicts := readVerdictCounts(t, strings.Join(listed[:len(listed)-1], ", "))
	var subJobSearches, subJobsPlaced, subJobCandidates int
	_, err := fmt.Sscanf(searches, "%d searches, %d placed, %d", &subJobSearches, &subJobsPlaced, &subJobCandidates)
	require.NoError(t, err, "%s: %s", context, decision.subJobs)
	assert.Equal(t, subJobCandidates, subJobVerdicts.total(), "%s: verdicts of the candidates of the subJobs", context)
	assert.Equal(t, subJobsPlaced, subJobVerdicts.selected, "%s: winners of the searches of the subJobs", context)
}

// The record is a by-product of the search: with it, the jobs are placed on
// the same nodes, the tasks report the same, the plugins are called as often,
// and a job reports the same apart from the summary of its search. What is
// logged about every search holds what assertDecisionInvariants checks, and
// no record is reported as inconsistent.
//
// That holds for every search, so besides the benchmark workloads the jobs of
// equal SubGroups are drawn rather than listed, as for the retry with other
// orders, which some of them are left to: 40 scenarios of up to twelve nodes
// and six SubGroups.
func TestAllocateDecisionRecordMatchesSearch(t *testing.T) {
	const scenarios = 40
	searches := []struct {
		name string
		keys []string
	}{
		{name: "ranked", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}},
		{
			name: "every argument",
			keys: []string{
				conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey,
				conf.EnableSubGroupJobRankVerifyKey, conf.EnableHyperNodeQueueNodeFilterKey, conf.EnableSubJobOrderRetryKey,
			},
		},
	}
	// compare runs the session that open returns without the record and with
	// it, and returns how many jobs were searched with the record.
	compare := func(t *testing.T, logs *collectedLogs, context string, keys []string, open func(keys ...string) (ssn *framework.Session, callbacks *searchCallbacks, closeSession func())) int {
		t.Helper()
		ssn, callbacks, closeSession := open(keys...)
		New().Execute(ssn)
		without, countsWithout := describeSearchResult(ssn), callbacks.counts()
		closeSession()

		ssn, callbacks, closeSession = open(append([]string{conf.EnableHyperNodeDecisionRecordKey}, keys...)...)
		defer closeSession()
		logs.take()
		New().Execute(ssn)
		logged := logs.take()
		assert.Equal(t, without, describeSearchResultWithoutSummary(ssn), context)
		assert.Equal(t, countsWithout, callbacks.counts(), "%s: calls of the plugins", context)
		assert.NotContains(t, logged, "inconsistent", context)
		decisions := readDecisionLines(t, logged)
		searched := sets.New[api.JobID]()
		for _, decision := range decisions {
			assertDecisionInvariants(t, ssn, ssn.Jobs[decision.job], decision, fmt.Sprintf("%s, job %s", context, decision.job))
			searched.Insert(decision.job)
		}
		// A job reports the summary of its last search, which is empty when
		// that search placed it.
		for job := range searched {
			assert.Equal(t, decisionOf(t, decisions, job).summary, ssn.Jobs[job].SearchSummary, "%s, job %s", context, job)
		}
		return searched.Len()
	}

	for _, search := range searches {
		t.Run("benchmark workloads/"+search.name, func(t *testing.T) {
			logs := collectLogs(t, "4")
			for _, tt := range searchBenchTestCases() {
				searched := compare(t, logs, tt.name, search.keys, func(keys ...string) (*framework.Session, *searchCallbacks, func()) {
					fixture := newSearchBenchFixture(t, tt.shape, tt.workload)
					ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(keys...))
					return ssn, fixture.callbacks, func() {
						framework.CloseSession(ssn)
						cache.ShutdownMockSchedulerCache(fixture.cache)
					}
				})
				assert.Equal(t, tt.workload.jobs, searched, "%s: jobs with a record", tt.name)
			}
		})
		t.Run("jobs of equal SubGroups/"+search.name, func(t *testing.T) {
			logs := collectLogs(t, "4")
			random := rand.New(rand.NewSource(1))
			for i := 0; i < scenarios; i++ {
				scenario := newEqualSubGroupsScenario(random)
				searched := compare(t, logs, fmt.Sprintf("scenario %d: %+v", i, scenario), search.keys, func(keys ...string) (*framework.Session, *searchCallbacks, func()) {
					callbacks := &searchCallbacks{}
					ssn, test := scenario.fixture(true).open(callbacks, keys...)
					return ssn, callbacks, test.Close
				})
				assert.Equal(t, 1, searched, "scenario %d", i)
			}
		})
	}
}

// Every session records its searches anew: one action serves three sessions
// in which a job stays pending, and each of them logs the search of the job
// once, with the same counts, and the metrics count one search more. A
// session without the argument leaves the action without a record.
func TestAllocateDecisionRecordOfEverySession(t *testing.T) {
	const sessions = 3
	fixture := rackJobFixture([]int{4, 6, 6, 8}, []int{4, 4, 8, 8}, []int{4, 6, 6, 8}, []int{4, 6, 6, 8})
	fixture.tree.taintRack(1)
	schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
	t.Cleanup(func() { cache.ShutdownMockSchedulerCache(schedulerCache) })
	t.Cleanup(framework.CleanupPluginBuilders)
	action := New()
	keys := withDecisionRecord(conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey)
	notFound := decisionMetric{name: "hypernode_search_decisions_total", unit: metrics.HyperNodeSearchUnitJob, result: metrics.HyperNodeSearchNotFound}
	candidates := decisionMetric{name: "hypernode_search_candidates", unit: metrics.HyperNodeSearchUnitJob}
	logs := collectLogs(t, "4")

	for session := 0; session < sessions; session++ {
		searches, candidatesBefore := notFound.read(t), candidates.read(t)
		ssn := framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...))
		logs.take()
		action.Execute(ssn)
		job := ssn.Jobs[searchTestJobID()]
		require.Empty(t, placedNodes(job))
		framework.CloseSession(ssn)

		require.NotNil(t, action.decisions, "session %d", session)
		assert.Nil(t, action.decisions.of(job.UID), "session %d: no search is left open", session)
		decisions := readDecisionLines(t, logs.take())
		require.Len(t, decisions, 1, "session %d", session)
		assert.Equal(t, decisionLine{
			job: job.UID, candidates: 4, trials: 1, verdicts: verdictCounts{failedVerify: 1, skippedByResources: 3},
			removed: "2 by container rules",
			subJobs: "4 searches, 0 placed, 4 candidates: 1 failed verification, 3 skipped by resources, 1 trials",
			summary: "no placement found, tier-1: 1 failed verification, 3 skipped by resources",
		}, decisions[0], "session %d", session)
		assert.Equal(t, decisions[0].summary, job.SearchSummary, "session %d", session)
		assert.Equal(t, searches+1, notFound.read(t), "session %d: searches counted", session)
		assert.Equal(t, candidatesBefore+4, candidates.read(t), "session %d: candidates counted", session)
	}

	// Without the argument, and with the argument alone, which is ignored, a
	// session leaves no record and counts nothing.
	searches := notFound.read(t)
	for _, keys := range [][]string{
		{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey},
		{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeDecisionRecordKey},
	} {
		ssn := framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...))
		action.Execute(ssn)
		assert.Nil(t, action.decisions, "arguments %v", keys)
		assert.Empty(t, ssn.Jobs[searchTestJobID()].SearchSummary, "arguments %v", keys)
		assert.Equal(t, searches, notFound.read(t), "searches counted with the arguments %v", keys)
		framework.CloseSession(ssn)
	}
}

// A job that is ready and has a pod left is searched again in the session for
// that pod. Both searches are counted, and the summary is that of the second
// one. A job that is ready has no condition that tells it
// is unschedulable. Until its pods are bound, the PodGroup has the event that
// tells it for the pod that is left, and the summary is part of that event as
// of any other; the pod reports its own reason. Once the pods run, a session
// that finds nothing for the pod that is left reports nothing of its search.
func TestAllocateDecisionRecordOfJobSearchedAgain(t *testing.T) {
	const summary = "no placement found, tier-1: 1 failed verification"
	placed := decisionMetric{name: "hypernode_search_decisions_total", unit: metrics.HyperNodeSearchUnitJob, result: metrics.HyperNodeSearchPlaced}
	notFound := decisionMetric{name: "hypernode_search_decisions_total", unit: metrics.HyperNodeSearchUnitJob, result: metrics.HyperNodeSearchNotFound}
	events := map[bool][]string{}
	for _, record := range []bool{false, true} {
		// Two of the three tasks of 4 CPUs make the job ready. Two nodes of
		// the rack have room for a task, and the other two have 2 CPUs free.
		fixture := rackJobFixture([]int{4, 4, 6, 6})
		fixture.pods = append(fixture.pods, util.BuildPod(searchTestNamespace, searchTestJob+"-task-2", "", v1.PodPending,
			api.BuildResourceList("4", "1Gi"), searchTestJob, map[string]string{searchTestRoleLabel: "worker"}, nil))
		schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
		t.Cleanup(func() { cache.ShutdownMockSchedulerCache(schedulerCache) })
		t.Cleanup(framework.CleanupPluginBuilders)
		status, recorder := &statusRecorder{cache: schedulerCache}, &eventRecorder{}
		schedulerCache.StatusUpdater, schedulerCache.Recorder = status, recorder
		keys := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}
		if record {
			keys = append(keys, conf.EnableHyperNodeDecisionRecordKey)
		}
		placedBefore, notFoundBefore := placed.read(t), notFound.read(t)

		action := New()
		ssn := framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...))
		action.Execute(ssn)
		job := ssn.Jobs[searchTestJobID()]
		framework.CloseSession(ssn)

		placedOn := placedNodes(job)
		assert.Len(t, placedOn, 2, "record %t", record)
		assert.Empty(t, unschedulableMessage(job), "record %t", record)
		events[record] = slices.Clone(recorder.unschedulable[searchTestJob])
		require.NotEmpty(t, status.podMessages, "record %t", record)
		for _, message := range status.podMessages {
			assert.NotContains(t, message, api.SearchSummaryPrefix+":", "record %t", record)
		}
		if record {
			assert.Equal(t, placedBefore+1, placed.read(t), "the search that placed the job")
			assert.Equal(t, notFoundBefore+1, notFound.read(t), "the search for the pod that is left")
		}
		assert.Equal(t, record, job.SearchSummary == summary, "record %t: %s", record, job.SearchSummary)

		// The pods that were placed run. The next session searches the job
		// for the pod that is left and finds nothing again: the PodGroup is
		// running, and nothing tells of the search.
		for _, pod := range fixture.pods {
			if node, bound := placedOn[pod.Name]; bound {
				running := pod.DeepCopy()
				running.Spec.NodeName, running.Status.Phase = node, v1.PodRunning
				schedulerCache.UpdatePod(pod, running)
			}
		}
		podGroupWrites := status.podGroupWrites[searchTestJob]
		ssn = framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...))
		action.Execute(ssn)
		job = ssn.Jobs[searchTestJobID()]
		framework.CloseSession(ssn)
		assert.Len(t, job.TaskStatusIndex[api.Running], 2, "record %t: pods that run", record)
		assert.Equal(t, record, job.SearchSummary == summary, "record %t in the second session: %s", record, job.SearchSummary)
		assert.Empty(t, unschedulableMessage(job), "record %t in the second session", record)
		assert.Equal(t, events[record], recorder.unschedulable[searchTestJob], "record %t: events of the second session", record)
		assert.Equal(t, podGroupWrites+1, status.podGroupWrites[searchTestJob], "record %t: the PodGroup is written to be running", record)
	}

	require.Len(t, events[true], 1)
	assert.Contains(t, events[true][0], "pod group is ready, 1 Pending, 2 Binding, 2 minAvailable")
	assert.Equal(t, summary, searchSummaryOf(events[true][0]))
	require.Len(t, events[false], 1)
	assert.Equal(t, events[false][0], strings.Replace(events[true][0], api.SearchSummaryPrefix+": "+summary+"; ", "", 1))
}

// decisionMetric is a series of the metrics of the decision record: a counter,
// or the sum or the count of the observations of a histogram.
type decisionMetric struct {
	name         string
	unit, result string
	// observations reads the number of observations of a histogram
	// instead of their sum.
	observations bool
}

// read returns the value of the series in the registry the scheduler exports,
// or zero when the series does not exist yet.
func (m decisionMetric) read(t *testing.T) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != metrics.VolcanoSubSystemName+"_"+m.name {
			continue
		}
		for _, series := range family.GetMetric() {
			labels := map[string]string{}
			for _, label := range series.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if labels["unit"] != m.unit || labels["result"] != m.result {
				continue
			}
			switch {
			case series.GetCounter() != nil:
				return series.GetCounter().GetValue()
			case m.observations:
				return float64(series.GetHistogram().GetSampleCount())
			}
			return series.GetHistogram().GetSampleSum()
		}
	}
	return 0
}

// Every search of a job and of a subJob is counted by its result, and its
// candidates, its trials, the candidates that were left out for their
// resources and the rank of its winner are observed.
func TestAllocateDecisionRecordMetrics(t *testing.T) {
	const job, subJob = metrics.HyperNodeSearchUnitJob, metrics.HyperNodeSearchUnitSubJob
	// The fullest rack has no node with room for a task and is left out. The
	// job is placed in the second rack in rank order.
	placed := func() searchFixture {
		return rackJobFixture([]int{0, 0, 0, 0}, []int{4, 0, 0, 0}, []int{4, 4, 4, 0}, []int{6, 6, 6, 6})
	}
	// Three racks have room for one task, and the last one repels the tasks.
	notFound := func() searchFixture {
		fixture := rackJobFixture([]int{4, 6, 6, 8}, []int{4, 6, 6, 8}, []int{4, 6, 6, 8}, []int{0, 0, 0, 0})
		fixture.tree.taintRack(3)
		return fixture
	}
	// Every rack has room for one task.
	noPlacement := func() searchFixture {
		return rackJobFixture([]int{4, 6, 6, 8}, []int{4, 6, 6, 8})
	}
	tests := []struct {
		name    string
		fixture func() searchFixture
		metric  decisionMetric
		want    float64
	}{
		{
			name:    "a job that is placed",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_decisions_total", unit: job, result: metrics.HyperNodeSearchPlaced},
			want:    1,
		},
		{
			name:    "a job that was tried and not placed",
			fixture: notFound,
			metric:  decisionMetric{name: "hypernode_search_decisions_total", unit: job, result: metrics.HyperNodeSearchNotFound},
			want:    1,
		},
		{
			name:    "a job that was tried nowhere",
			fixture: noPlacement,
			metric:  decisionMetric{name: "hypernode_search_decisions_total", unit: job, result: metrics.HyperNodeSearchNoPlacement},
			want:    1,
		},
		{
			// The SubJob is searched once in every rack the job is tried or
			// left out in: placed in one, and left out of one.
			name:    "the searches of a SubJob that place it",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_decisions_total", unit: subJob, result: metrics.HyperNodeSearchPlaced},
			want:    1,
		},
		{
			name:    "the searches of a SubJob that try it nowhere",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_decisions_total", unit: subJob, result: metrics.HyperNodeSearchNoPlacement},
			want:    1,
		},
		{
			name:    "the searches of a SubJob that try it without placing it",
			fixture: notFound,
			metric:  decisionMetric{name: "hypernode_search_decisions_total", unit: subJob, result: metrics.HyperNodeSearchNotFound},
			want:    1,
		},
		{
			name:    "the candidates of a job",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_candidates", unit: job},
			want:    4,
		},
		{
			name:    "the candidates of a SubJob, one in each of its two searches",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_candidates", unit: subJob},
			want:    2,
		},
		{
			name:    "one observation of the candidates for every search of a SubJob",
			fixture: notFound,
			metric:  decisionMetric{name: "hypernode_search_candidates", unit: subJob, observations: true},
			want:    4,
		},
		{
			name:    "the trials of a job that is placed in the second rack after the first was left out",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_trials", unit: job},
			want:    1,
		},
		{
			name:    "the trials of a job in the one rack that was not left out",
			fixture: notFound,
			metric:  decisionMetric{name: "hypernode_search_trials", unit: job},
			want:    1,
		},
		{
			name:    "the trials of a SubJob",
			fixture: notFound,
			metric:  decisionMetric{name: "hypernode_search_trials", unit: subJob},
			want:    1,
		},
		{
			name:    "the racks a job was left out of",
			fixture: notFound,
			metric:  decisionMetric{name: "hypernode_search_candidates_left_out", unit: job},
			want:    3,
		},
		{
			name:    "the racks a SubJob was left out of",
			fixture: noPlacement,
			metric:  decisionMetric{name: "hypernode_search_candidates_left_out", unit: subJob},
			want:    2,
		},
		{
			name:    "the rank of the rack a job is placed in",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_winner_rank", unit: job},
			want:    2,
		},
		{
			name:    "the rank of the rack a SubJob is placed in, which is its only candidate",
			fixture: placed,
			metric:  decisionMetric{name: "hypernode_search_winner_rank", unit: subJob},
			want:    1,
		},
		{
			name:    "no rank for a job that is not placed",
			fixture: notFound,
			metric:  decisionMetric{name: "hypernode_search_winner_rank", unit: job, observations: true},
			want:    0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ssn, test := tt.fixture().open(&searchCallbacks{}, withDecisionRecord(conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey)...)
			defer test.Close()
			require.Contains(t, ssn.Jobs, searchTestJobID())
			before := tt.metric.read(t)

			test.Run([]framework.Action{New()})

			assert.Equal(t, before+tt.want, tt.metric.read(t))
		})
	}
}

// A job that is placed logs its decision at verbosity 3: the HyperNode, its
// tier, rank and score, and the candidates that were left before it with
// their reasons, at most maxDecisionRows of them. At verbosity 4 every layer of
// a search logs the verdict of each candidate, and a job that is not placed
// logs the summary of its search. Without the argument nothing of it is
// logged.
func TestAllocateDecisionRecordLogs(t *testing.T) {
	// before is what the line of a decision lists before the winner, and
	// listed a candidate of it with its reason.
	before := regexp.MustCompile(`"Selected hyperNode for job".* before="(.*)" trials=`)
	listed := regexp.MustCompile(`\S+ (?:failed verification|skipped by resources|not selected) \[([^\]]+)\]`)
	const (
		decisionLine = `"Selected hyperNode for job"`
		jobTable     = `"Verdicts of the candidate hyperNodes of job"`
		subJobTable  = `"Verdicts of the candidate hyperNodes of subJob"`
		notFoundLine = `"No hyperNode found for job"`
	)
	const selectorReason = "0/1 nodes are unavailable: 1 node(s) didn't match Pod's node affinity/selector."
	taintReason := func(rack int) string {
		return fmt.Sprintf("job-task-0: In hyperNode %s: 0/4 nodes are unavailable: 4 node(s) had untolerated taint(s).", rackTreeRack(0, rack))
	}
	// The fullest rack repels the tasks; the job is placed in the next one.
	placed := func() searchFixture {
		fixture := rackJobFixture([]int{0, 0, 0, 0}, []int{4, 0, 0, 0}, []int{4, 4, 4, 0}, []int{4, 4, 4, 4})
		fixture.tree.taintRack(3)
		return fixture
	}
	// Racks that repel the tasks, two more of them than a decision keeps,
	// are fuller than the rack the job is placed in.
	const repelling = maxDecisionRows + 2
	placedLate := func() searchFixture {
		usedCPU := [][]int{{4, 4, 4, 0}}
		for rack := 0; rack < repelling; rack++ {
			usedCPU = append(usedCPU, []int{4, 4, 4, 4})
		}
		fixture := rackJobFixture(usedCPU...)
		for rack := 1; rack <= repelling; rack++ {
			fixture.tree.taintRack(rack)
		}
		return fixture
	}
	notFound := func() searchFixture {
		fixture := rackJobFixture([]int{4, 6, 6, 8}, []int{4, 4, 8, 8})
		fixture.tree.taintRack(1)
		return fixture
	}
	tests := []struct {
		name      string
		fixture   func() searchFixture
		verbosity string
		keys      []string
		// want are parts of what is logged, and wantNot must not be logged.
		want    []string
		wantNot []string
		// wantBefore is how many candidates the line of the decision lists
		// before the winner, each with its reason.
		wantBefore int
	}{
		{
			name:      "the decision of a job that is placed",
			fixture:   placed,
			verbosity: "3",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey),
			want: []string{
				decisionLine + ` job="ns/job" hyperNode="zone-0-rack-2" tier="tier-1" rank=2 score="`,
				`candidates=4 verdicts="1 selected, 1 failed verification, 2 not evaluated" before="zone-0-rack-3 failed verification [` + taintReason(3) + `]"` +
					` trials=2 removedBeforeRanking="2 by container rules" subJobSearches="2 searches, 1 placed, 2 candidates: 1 selected, 1 failed verification, 2 trials"`,
			},
			wantNot:    []string{jobTable, subJobTable, notFoundLine},
			wantBefore: 1,
		},
		{
			// The fuller rack has no node with room for a task.
			name:      "a rack that was skipped before the winner tells what its resources hold",
			fixture:   func() searchFixture { return rackJobFixture([]int{4, 4, 4, 0}, []int{6, 6, 6, 6}) },
			verbosity: "3",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey),
			want: []string{
				`rank=2 score="`,
				`before="zone-0-rack-1 skipped by resources [In hyperNode zone-0-rack-1: resources fit at most 0 of 2 required pods: Insufficient cpu.]"`,
			},
			wantBefore: 1,
		},
		{
			name:      "more candidates before the winner than a decision keeps",
			fixture:   placedLate,
			verbosity: "3",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey),
			want: []string{
				fmt.Sprintf(`hyperNode="zone-0-rack-0" tier="tier-1" rank=%d score="`, repelling+1),
				fmt.Sprintf(`verdicts="1 selected, %d failed verification" before="zone-0-rack-`, repelling),
				`]; and 2 more" trials=`,
			},
			wantBefore: maxDecisionRows,
		},
		{
			name:      "nothing of a job that is not placed at verbosity 3",
			fixture:   notFound,
			verbosity: "3",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey),
			wantNot:   []string{decisionLine, jobTable, subJobTable, notFoundLine},
		},
		{
			name:      "the verdicts of every candidate at verbosity 4",
			fixture:   placed,
			verbosity: "4",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey),
			want: []string{
				decisionLine,
				jobTable + ` job="ns/job" ranked=true verdicts="#1 zone-0-rack-3 score=`,
				` failed verification [` + taintReason(3) + `]; #2 zone-0-rack-2 score=`,
				` selected; #3 zone-0-rack-1 score=`,
				` not evaluated; #4 zone-0-rack-0 score=`,
				subJobTable + ` job="ns/job" subJob="ns/job" within="zone-0-rack-3" ranked=true verdicts="#1 zone-0-rack-3 failed verification [` + taintReason(3) + `]"`,
				subJobTable + ` job="ns/job" subJob="ns/job" within="zone-0-rack-2" ranked=true verdicts="#1 zone-0-rack-2 selected"`,
			},
			wantNot:    []string{notFoundLine},
			wantBefore: 1,
		},
		{
			name:      "the summary of a job that is not placed at verbosity 4",
			fixture:   notFound,
			verbosity: "4",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey),
			want: []string{
				notFoundLine + ` job="ns/job" search="no placement found, tier-1: 1 failed verification, 1 skipped by resources" candidates=2 trials=1` +
					` removedBeforeRanking="2 by container rules" subJobSearches="2 searches, 0 placed, 2 candidates: 1 failed verification, 1 skipped by resources, 1 trials"`,
				` skipped by resources [In hyperNode zone-0-rack-0: resources fit at most 1 of 2 required pods: Insufficient cpu.]`,
			},
			wantNot: []string{decisionLine},
		},
		{
			// Both SubGroups are tried in both racks of the zone, whose
			// nodes their pods do not select. The zone reports the pod with
			// the first name, and every SubGroup a pod of its own.
			name:      "the reason of a candidate is that of the first pod by name of the unit",
			fixture:   func() searchFixture { return waitTestFixture(1, zoneRejecting) },
			verbosity: "4",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey),
			want: []string{
				jobTable + ` job="ns/job" ranked=false verdicts="zone-0 failed verification [job-group-0-task-0: In hyperNode zone-0-rack-1: ` + selectorReason + `]"`,
				subJobTable + ` job="ns/job" subJob="ns/job/worker-worker-0" within="zone-0" ranked=true verdicts="#1 zone-0-rack-`,
				` failed verification [job-group-0-task-0: In hyperNode zone-0-rack-0: ` + selectorReason + `]`,
				` failed verification [job-group-0-task-0: In hyperNode zone-0-rack-1: ` + selectorReason + `]`,
				subJobTable + ` job="ns/job" subJob="ns/job/worker-worker-1" within="zone-0" ranked=true verdicts="#1 zone-0-rack-`,
				` failed verification [job-group-1-task-0: In hyperNode zone-0-rack-0: ` + selectorReason + `]`,
				` failed verification [job-group-1-task-0: In hyperNode zone-0-rack-1: ` + selectorReason + `]`,
			},
			wantNot: []string{decisionLine},
		},
		{
			// The job can only wait in the first zone, whose trial is given
			// up for the other zone, which takes no pod. Tried again, the
			// first zone takes no pod either: the job is left as its first
			// trial there placed it, which the search logs, and the zone is
			// selected.
			name: "a job that is left as its first trial in a HyperNode placed it",
			fixture: func() searchFixture {
				return waitTestFixture(1, zoneReleasing, zoneRejecting).withZonesTakenOnce("", "")
			},
			verbosity: "3",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey, conf.EnableSubGroupJobRankVerifyKey),
			want: []string{
				`"Job waits as its first trial in hyperNode left it: no second trial placed it" job="ns/job" hyperNode="zone-0" triedAgain=1`,
				decisionLine + ` job="ns/job" hyperNode="zone-0" tier="tier-2" rank=1 score="`,
				`candidates=2 verdicts="1 selected, 1 failed verification" before="zone-1 failed verification [`,
			},
			wantNot:    []string{notFoundLine},
			wantBefore: 1,
		},
		{
			// The rack has less free in all than the two tasks request: the
			// only subJob has no HyperNode in it, and the job was not tried.
			name:      "a rack that was skipped without the fit bound tells what was left without a HyperNode",
			fixture:   func() searchFixture { return rackJobFixture([]int{8, 8, 8, 6}) },
			verbosity: "4",
			keys:      withDecisionRecord(conf.EnableDeterministicTieBreakKey),
			want: []string{
				notFoundLine + ` job="ns/job" search="no placement exists, tier-1: 1 skipped by resources"`,
				` skipped by resources [subJob ns/job: no hyperNode has the resources free that it asks for in all]`,
			},
			wantNot: []string{decisionLine},
		},
		{
			name:      "nothing without the argument",
			fixture:   placed,
			verbosity: "4",
			keys:      []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey},
			wantNot:   []string{decisionLine, jobTable, subJobTable, notFoundLine},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := collectLogs(t, tt.verbosity)
			ssn, test := tt.fixture().open(&searchCallbacks{}, tt.keys...)
			defer test.Close()
			require.Contains(t, ssn.Jobs, searchTestJobID())
			logs.take()

			test.Run([]framework.Action{New()})

			logged := logs.take()
			for _, want := range tt.want {
				assert.Contains(t, logged, want)
			}
			for _, wantNot := range tt.wantNot {
				assert.NotContains(t, logged, wantNot)
			}
			var candidates [][]string
			if line := before.FindStringSubmatch(logged); line != nil {
				candidates = listed.FindAllStringSubmatch(line[1], -1)
			}
			assert.Len(t, candidates, tt.wantBefore, "candidates before the winner with a reason")
			for _, candidate := range candidates {
				assert.LessOrEqual(t, len(candidate[1]), maxDecisionDetail, candidate[0])
			}
		})
	}
}
