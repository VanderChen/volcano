/*
Round-7 probes for issue 004. They run on dev-1.14 only because that branch
is the only code with the SubGroup affinity and anti-affinity API; upstream
main is the base of the design and dev-1.14's own behaviour is not a
reference here. Needs probes/common, probes/history, probes/nomination,
probes/prototype, probes/prototype2, probes/relations-dev114 and the round-6
prototype patch.

RL9: required SubGroup terms handled in ONE search, judged against the
brute-force oracle only: how many Jobs with a legal placement are scheduled,
what each mechanism adds, what the retry budget bounds, what a search costs
where a legal placement exists and where none exists, and which Jobs are
still missed.
RL10: the relation mechanisms change nothing for Jobs without relation terms.
*/

package allocate

import (
	"fmt"
	"testing"
)

func TestRelRL9SingleSearchMixed(t *testing.T) {
	relSingleSearch(t, "mixed required terms", 1200, genRelScenario)
}

func TestRelRL9SingleSearchSpanning(t *testing.T) {
	relSingleSearch(t, "anti-affinity with a SubGroup that may span racks", 600, genSpanScenario)
}

func relSingleSearch(t *testing.T, family string, scenarios int64, gen func(int64) relSpec) {
	type run struct {
		name   string
		cfg    relConfig
		budget int
	}
	single := func(relations bool, reuse, budget int) relConfig {
		return relConfig{"", modeRankedFit, round2{budget: budget}, relations, reuse, false}
	}
	const (
		iPlain = iota
		iPlainRetry4
		iMechanisms
		iReuse
		iRetry2
		iRetry4
		iRetry8
		iRetry16
		iNoReuseRetry4
	)
	runs := []run{
		iPlain:         {"each SubGroup kept inside one domain of the term's tier, members of an affinity group choose one by one", single(false, 0, 0), 0},
		iPlainRetry4:   {"the same + retry 4", single(false, 0, 4), 4},
		iMechanisms:    {"peer exclusion set + affinity group as one unit", single(true, 0, 0), 0},
		iReuse:         {"+ reuse among ties", single(true, 1, 0), 0},
		iRetry2:        {"+ reuse among ties + retry 2", single(true, 1, 2), 2},
		iRetry4:        {"+ reuse among ties + retry 4 (the design)", single(true, 1, 4), 4},
		iRetry8:        {"+ reuse among ties + retry 8", single(true, 1, 8), 8},
		iRetry16:       {"+ reuse among ties + retry 16", single(true, 1, 16), 16},
		iNoReuseRetry4: {"peer exclusion set + affinity group as one unit + retry 4, no reuse key", single(true, 0, 4), 4},
	}
	type tally struct {
		scheduled, missed  int
		retried, recovered int // Jobs that started a retry; of them scheduled
		started            int // retries started
		maxStarted         int
		worst              string
		attemptsFeasible   int64 // task attempts in scenarios with a legal placement
		attemptsInfeasible int64 // task attempts in scenarios without one
	}
	tallies := make([]tally, len(runs))
	missed := make([]map[int64]bool, len(runs))
	for i := range missed {
		missed[i] = map[int64]bool{}
	}
	specs := map[int64]string{}
	feasible := 0
	for seed := int64(1); seed <= scenarios; seed++ {
		spec := gen(seed)
		ok := relOracle(spec, false)
		if ok {
			feasible++
		}
		for i, r := range runs {
			tc := buildRelScenario(spec)
			res, action, second := runRel6(t, tc, r.cfg, rel6Options{})
			placement := jobPlacement(res)
			scheduled := relCheck(t, fmt.Sprintf("seed %d %s", seed, r.name), spec, tc, placement)
			if len(placement) > 0 && !ok {
				t.Errorf("seed %d %s: placed pods although the oracle finds no legal placement %v", seed, r.name, placement)
			}
			if second != 0 {
				t.Errorf("seed %d %s: %d second searches in a single-search configuration", seed, r.name, second)
			}
			tl := &tallies[i]
			started := len(action.trace.Repairs)
			tl.started += started
			if started > 0 {
				tl.retried++
				if scheduled {
					tl.recovered++
				}
			}
			if started > tl.maxStarted {
				tl.maxStarted, tl.worst = started, fmt.Sprintf("seed %d", seed)
			}
			if started > r.budget {
				t.Errorf("seed %d %s: the Job started %d retries in one cycle, the budget is %d", seed, r.name, started, r.budget)
			}
			attempts := res.counters.prePredicate.Load()
			if ok {
				tl.attemptsFeasible += attempts
			} else {
				tl.attemptsInfeasible += attempts
			}
			switch {
			case scheduled:
				tl.scheduled++
			case ok:
				tl.missed++
				missed[i][seed] = true
				specs[seed] = fmt.Sprintf("topo %dx%dx%d fillers %v policies %+v affinity %v anti %v", spec.zones, spec.racks, spec.perRack,
					spec.fillers, spec.policies, termNames(spec.affinity), termNames(spec.anti))
			}
		}
	}
	t.Logf("%s: %d scenarios; oracle: %d have a legal placement, %d have none", family, scenarios, feasible, int(scenarios)-feasible)
	t.Logf("| configuration | retry budget | scheduled | missed | of the missed: scheduled with budget 16 | Jobs that started a retry | of them scheduled | retries started | most by one Job | task attempts, scenarios with a legal placement | task attempts, scenarios without |")
	t.Logf("|---|---|---|---|---|---|---|---|---|---|---|")
	for i, r := range runs {
		tl := tallies[i]
		budgetLimited := 0
		for seed := range missed[i] {
			if !missed[iRetry16][seed] {
				budgetLimited++
			}
		}
		t.Logf("| %s | %d | %d | %d | %d | %d | %d | %d | %d (%s) | %d | %d |", r.name, r.budget, tl.scheduled, tl.missed, budgetLimited,
			tl.retried, tl.recovered, tl.started, tl.maxStarted, tl.worst, tl.attemptsFeasible, tl.attemptsInfeasible)
	}
	listed := 0
	for seed := int64(1); seed <= scenarios && listed < 16; seed++ {
		if !missed[iRetry4][seed] {
			continue
		}
		listed++
		kind := "still missed with budget 16"
		if !missed[iRetry16][seed] {
			kind = "scheduled with budget 16"
		}
		t.Logf("missed by the design (budget 4), %s: seed %d: %s", kind, seed, specs[seed])
	}
}

// RL10: a Job without relation terms must not notice the relation mechanisms.
func TestRelRL10NoTermsNoChange(t *testing.T) {
	off := relConfig{"", modeRankedFit, round2{budget: 4}, false, 0, false}
	on := relConfig{"", modeRankedFit, round2{budget: 4}, true, 1, false}
	scheduled, differ := 0, 0
	const scenarios = 600
	for seed := int64(1); seed <= scenarios; seed++ {
		spec := genRelScenario(seed)
		if seed%2 == 0 {
			spec = genSpanScenario(seed)
		}
		spec.affinity, spec.anti = nil, nil
		tcOff := buildRelScenario(spec)
		resOff, _, _ := runRel6(t, tcOff, off, rel6Options{})
		tcOn := buildRelScenario(spec)
		resOn, _, _ := runRel6(t, tcOn, on, rel6Options{})
		a, b := jobPlacement(resOff), jobPlacement(resOn)
		// whole gang or nothing, and a legal placement, in both runs
		okOff := relCheck(t, fmt.Sprintf("seed %d, mechanisms off", seed), spec, tcOff, a)
		relCheck(t, fmt.Sprintf("seed %d, mechanisms on", seed), spec, tcOn, b)
		if okOff {
			scheduled++
		}
		if fmt.Sprint(a) != fmt.Sprint(b) {
			differ++
			t.Errorf("seed %d: no relation terms, placement differs with the relation mechanisms on: %v vs %v", seed, a, b)
		}
		if resOff.counters.prePredicate.Load() != resOn.counters.prePredicate.Load() {
			t.Errorf("seed %d: no relation terms, task attempts differ: %d vs %d", seed, resOff.counters.prePredicate.Load(), resOn.counters.prePredicate.Load())
		}
	}
	t.Logf("%d scenarios with their relation terms removed: %d scheduled; placement differs with the relation mechanisms on: %d", scenarios, scheduled, differ)
}
