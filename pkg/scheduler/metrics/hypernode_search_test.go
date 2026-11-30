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

package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
)

// histogramSample is the number of observations of a histogram and their sum.
type histogramSample struct {
	count uint64
	sum   float64
}

// sampleOf reads the histogram of the unit from the registry the metrics are
// exported from.
func sampleOf(t *testing.T, name, unit string) histogramSample {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatalf("cannot gather metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() != VolcanoSubSystemName+"_"+name {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "unit" && label.GetValue() == unit {
					return histogramSample{count: metric.GetHistogram().GetSampleCount(), sum: metric.GetHistogram().GetSampleSum()}
				}
			}
		}
	}
	return histogramSample{}
}

func TestRegisterHyperNodeSearchDecision(t *testing.T) {
	decisions := func(unit, result string) float64 {
		return testutil.ToFloat64(hyperNodeSearchDecisions.WithLabelValues(unit, result))
	}
	tests := []struct {
		name     string
		decision HyperNodeSearchDecision
		// read returns the value of the metric the case is about, and want is
		// by how much the decision raises it.
		read func(t *testing.T) float64
		want float64
	}{
		{
			name:     "a decision is counted by unit and result",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitJob, Result: HyperNodeSearchNotFound, Candidates: 4, Trials: 1, LeftOut: 3},
			read:     func(*testing.T) float64 { return decisions(HyperNodeSearchUnitJob, HyperNodeSearchNotFound) },
			want:     1,
		},
		{
			name:     "a search that selected a candidate is counted",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitJob, Result: HyperNodeSearchPlaced, Candidates: 4, Trials: 1, WinnerRank: 1},
			read:     func(*testing.T) float64 { return decisions(HyperNodeSearchUnitJob, HyperNodeSearchPlaced) },
			want:     1,
		},
		{
			name:     "a search that tried nothing is counted apart",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitSubJob, Result: HyperNodeSearchNoPlacement, Candidates: 4, LeftOut: 4},
			read:     func(*testing.T) float64 { return decisions(HyperNodeSearchUnitSubJob, HyperNodeSearchNoPlacement) },
			want:     1,
		},
		{
			name:     "the candidates of the decision are observed",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitJob, Result: HyperNodeSearchPlaced, Candidates: 6, Trials: 2, LeftOut: 1, WinnerRank: 3},
			read: func(t *testing.T) float64 {
				return sampleOf(t, "hypernode_search_candidates", HyperNodeSearchUnitJob).sum
			},
			want: 6,
		},
		{
			name:     "the trials of the decision are observed",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitJob, Result: HyperNodeSearchPlaced, Candidates: 6, Trials: 2, LeftOut: 1, WinnerRank: 3},
			read:     func(t *testing.T) float64 { return sampleOf(t, "hypernode_search_trials", HyperNodeSearchUnitJob).sum },
			want:     2,
		},
		{
			name:     "the candidates that were left out are observed",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitSubJob, Result: HyperNodeSearchPlaced, Candidates: 6, Trials: 2, LeftOut: 5, WinnerRank: 6},
			read: func(t *testing.T) float64 {
				return sampleOf(t, "hypernode_search_candidates_left_out", HyperNodeSearchUnitSubJob).sum
			},
			want: 5,
		},
		{
			name:     "the rank of the winner is observed",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitSubJob, Result: HyperNodeSearchPlaced, Candidates: 6, Trials: 2, LeftOut: 1, WinnerRank: 3},
			read: func(t *testing.T) float64 {
				return sampleOf(t, "hypernode_search_winner_rank", HyperNodeSearchUnitSubJob).sum
			},
			want: 3,
		},
		{
			name:     "a search without a ranked winner observes no rank",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitJob, Result: HyperNodeSearchNotFound, Candidates: 6, Trials: 6},
			read: func(t *testing.T) float64 {
				return float64(sampleOf(t, "hypernode_search_winner_rank", HyperNodeSearchUnitJob).count)
			},
			want: 0,
		},
		{
			name:     "every decision observes its candidates once",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitJob, Result: HyperNodeSearchNoPlacement},
			read: func(t *testing.T) float64 {
				return float64(sampleOf(t, "hypernode_search_candidates", HyperNodeSearchUnitJob).count)
			},
			want: 1,
		},
		{
			// The searches of the unit, however they ended, and what the
			// unit observed.
			name:     "a search with an unknown result is not counted",
			decision: HyperNodeSearchDecision{Unit: HyperNodeSearchUnitJob, Result: "unsupported-result", Candidates: 4, Trials: 1},
			read: func(t *testing.T) float64 {
				searches := decisions(HyperNodeSearchUnitJob, HyperNodeSearchPlaced) + decisions(HyperNodeSearchUnitJob, HyperNodeSearchNotFound) +
					decisions(HyperNodeSearchUnitJob, HyperNodeSearchNoPlacement)
				return searches + float64(sampleOf(t, "hypernode_search_candidates", HyperNodeSearchUnitJob).count)
			},
			want: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := tt.read(t)

			RegisterHyperNodeSearchDecision(tt.decision)

			if got := tt.read(t); got != before+tt.want {
				t.Fatalf("metric = %v, want %v", got, before+tt.want)
			}
		})
	}

	for _, unknown := range []HyperNodeSearchDecision{
		{Unit: "unsupported-unit", Result: HyperNodeSearchPlaced},
		{Unit: HyperNodeSearchUnitJob, Result: "unsupported-result"},
	} {
		before := testutil.CollectAndCount(hyperNodeSearchDecisions) + testutil.CollectAndCount(hyperNodeSearchCandidates)
		RegisterHyperNodeSearchDecision(unknown)
		if got := testutil.CollectAndCount(hyperNodeSearchDecisions) + testutil.CollectAndCount(hyperNodeSearchCandidates); got != before {
			t.Fatalf("series after decision %+v = %d, want %d", unknown, got, before)
		}
	}
}
