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
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	// The units that are searched a HyperNode for (label unit of the
	// hypernode_search metrics).
	HyperNodeSearchUnitJob    = "job"
	HyperNodeSearchUnitSubJob = "subjob"

	// How the search of a unit for a HyperNode ends (label result of
	// hyperNodeSearchDecisions).
	//
	// HyperNodeSearchPlaced: a candidate was selected.
	HyperNodeSearchPlaced = "placed"
	// HyperNodeSearchNotFound: no candidate was selected, and the unit was
	// tried in one at least, or fits one that was not chosen.
	HyperNodeSearchNotFound = "not_found"
	// HyperNodeSearchNoPlacement: no candidate was selected and none was
	// tried: every one was removed before the search or left out for its
	// resources.
	HyperNodeSearchNoPlacement = "no_placement"
)

// hyperNodeSearchBuckets count HyperNodes: 0, 1, 2, 4 ... 1024.
var hyperNodeSearchBuckets = append([]float64{0}, prometheus.ExponentialBuckets(1, 2, 11)...)

var (
	hyperNodeSearchDecisions = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Subsystem: VolcanoSubSystemName,
			Name:      "hypernode_search_decisions_total",
			Help:      "Number of searches of a job or a SubGroup for a HyperNode that the decision record of the allocate action recorded, by unit and by how the search ended",
		},
		[]string{"unit", "result"},
	)

	hyperNodeSearchCandidates = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Subsystem: VolcanoSubSystemName,
			Name:      "hypernode_search_candidates",
			Help:      "Number of candidate HyperNodes of one search of a job or a SubGroup for a HyperNode, after the HyperNodes that were removed before the search",
			Buckets:   hyperNodeSearchBuckets,
		},
		[]string{"unit"},
	)

	hyperNodeSearchTrials = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Subsystem: VolcanoSubSystemName,
			Name:      "hypernode_search_trials",
			Help:      "Number of trials in candidate HyperNodes that one search of a job or a SubGroup for a HyperNode made",
			Buckets:   hyperNodeSearchBuckets,
		},
		[]string{"unit"},
	)

	hyperNodeSearchCandidatesLeftOut = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Subsystem: VolcanoSubSystemName,
			Name:      "hypernode_search_candidates_left_out",
			Help:      "Number of candidate HyperNodes that one search of a job or a SubGroup for a HyperNode left out without a trial because their resources cannot hold the unit",
			Buckets:   hyperNodeSearchBuckets,
		},
		[]string{"unit"},
	)

	hyperNodeSearchWinnerRank = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Subsystem: VolcanoSubSystemName,
			Name:      "hypernode_search_winner_rank",
			Help:      "Rank of the HyperNode that a search of a job or a SubGroup selected among its candidates, 1 being the first one that was tried; observed for searches that ranked the candidates before trying them",
			Buckets:   hyperNodeSearchBuckets,
		},
		[]string{"unit"},
	)
)

// HyperNodeSearchDecision is what the decision record of the allocate action
// counted for one search of a unit for a HyperNode.
type HyperNodeSearchDecision struct {
	// Unit is HyperNodeSearchUnitJob or HyperNodeSearchUnitSubJob.
	Unit string
	// Result is one of the HyperNodeSearch results.
	Result string
	// Candidates is the number of candidate HyperNodes of the search.
	Candidates int
	// Trials is the number of trials in candidates that the search made.
	Trials int
	// LeftOut is the number of candidates that were left out without a trial
	// for their resources.
	LeftOut int
	// WinnerRank is the rank of the selected candidate, or 0 when none was
	// selected or the candidates were not ranked.
	WinnerRank int
}

// hyperNodeSearchSeries are the series of one unit. A SubGroup is searched in
// every trial of its job, so the series are looked up once, when the first
// search of the unit is recorded, and not for every search. Nothing of a unit
// is exported before.
type hyperNodeSearchSeries struct {
	placed, notFound, noPlacement           prometheus.Counter
	candidates, trials, leftOut, winnerRank prometheus.Observer
}

func (s *hyperNodeSearchSeries) lookUp(unit string) {
	s.placed = hyperNodeSearchDecisions.WithLabelValues(unit, HyperNodeSearchPlaced)
	s.notFound = hyperNodeSearchDecisions.WithLabelValues(unit, HyperNodeSearchNotFound)
	s.noPlacement = hyperNodeSearchDecisions.WithLabelValues(unit, HyperNodeSearchNoPlacement)
	s.candidates = hyperNodeSearchCandidates.WithLabelValues(unit)
	s.trials = hyperNodeSearchTrials.WithLabelValues(unit)
	s.leftOut = hyperNodeSearchCandidatesLeftOut.WithLabelValues(unit)
	s.winnerRank = hyperNodeSearchWinnerRank.WithLabelValues(unit)
}

var (
	hyperNodeSearchJobSeries, hyperNodeSearchSubJobSeries         hyperNodeSearchSeries
	hyperNodeSearchJobSeriesOnce, hyperNodeSearchSubJobSeriesOnce sync.Once
)

func lookUpHyperNodeSearchJobSeries() { hyperNodeSearchJobSeries.lookUp(HyperNodeSearchUnitJob) }

func lookUpHyperNodeSearchSubJobSeries() {
	hyperNodeSearchSubJobSeries.lookUp(HyperNodeSearchUnitSubJob)
}

// RegisterHyperNodeSearchDecision records one search of a unit for a
// HyperNode. Unknown units and results are ignored to keep the cardinality of
// the labels bounded.
func RegisterHyperNodeSearchDecision(decision HyperNodeSearchDecision) {
	switch decision.Result {
	case HyperNodeSearchPlaced, HyperNodeSearchNotFound, HyperNodeSearchNoPlacement:
	default:
		return
	}
	var series *hyperNodeSearchSeries
	switch decision.Unit {
	case HyperNodeSearchUnitJob:
		hyperNodeSearchJobSeriesOnce.Do(lookUpHyperNodeSearchJobSeries)
		series = &hyperNodeSearchJobSeries
	case HyperNodeSearchUnitSubJob:
		hyperNodeSearchSubJobSeriesOnce.Do(lookUpHyperNodeSearchSubJobSeries)
		series = &hyperNodeSearchSubJobSeries
	default:
		return
	}
	switch decision.Result {
	case HyperNodeSearchPlaced:
		series.placed.Inc()
	case HyperNodeSearchNotFound:
		series.notFound.Inc()
	default:
		series.noPlacement.Inc()
	}
	series.candidates.Observe(float64(decision.Candidates))
	series.trials.Observe(float64(decision.Trials))
	series.leftOut.Observe(float64(decision.LeftOut))
	if decision.WinnerRank > 0 {
		series.winnerRank.Observe(float64(decision.WinnerRank))
	}
}
