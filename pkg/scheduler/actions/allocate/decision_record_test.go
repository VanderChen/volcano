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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"

	"volcano.sh/volcano/pkg/scheduler/api"
)

// searchSummaryFormat is the form of the summary of a search: that no
// placement was found or exists, and then, tier by tier, counts of candidates
// by verdict, after the number of the wider tiers that are left out. It has
// no place for a HyperNode, a rank, a score or a round.
var searchSummaryFormat = regexp.MustCompile(`^no placement (found|exists), ` +
	`(no hyperNode is available|` +
	`(\d+ wider tiers? not listed; )?` +
	`[a-z0-9-]+: \d+ (failed verification|skipped by resources|not selected|not evaluated)` +
	`((, \d+ (failed verification|skipped by resources|not selected|not evaluated))|(; [a-z0-9-]+: \d+ (failed verification|skipped by resources|not selected|not evaluated)))*)$`)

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
			assert.Equal(t, tt.wantWaited, search.winnerWaited)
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
