/*
Independent review, round 8, second pass. Runs only with the overlay of
subagents/review-independent-round8/overlay (go test -overlay): with
IR8_CROSS=1 a promoted SubJob that is blocked again may also move in front
of promoted SubJobs with a narrower tier limit (it sorts with the narrowest
limit of the promoted set; inside one limit the order stays the design's). README 4.5.4 and THEORY 6.3 say such a move breaks Theorem 5'(b).
Needs probes/common, history, prototype, prototype2, prototype2-ext, theory,
termination-common, termination.
*/

package allocate

import (
	"fmt"
	"testing"
)

type ir8Rule struct {
	name   string
	budget int
	design bool
	cross  bool
}

var ir8Rules = []ir8Rule{
	{name: "move to front, budget 4", budget: 4},
	{name: "the design", design: true},
	{name: "the design + moves across tier limits", design: true, cross: true},
}

func (r ir8Rule) run(t *testing.T, scenario *singleJobScenario, scope bool) (map[string]string, *Action, int64) {
	rule := ""
	if r.design {
		rule = "double"
	}
	termConfig{rule: rule}.setenv(t)
	t.Setenv("IR8_CROSS", map[bool]string{true: "1"}[r.cross])
	res, action := runRound2(t, scenario.tc, modeRankedFit, round2{scope: scope, budget: r.budget}, func(a *Action) {
		if r.design {
			a.repairRule, a.repairKey = "double", designKey
		} else {
			a.repairOrder = "reserve"
		}
	}, nil)
	return jobPlacement(res), action, res.counters.prePredicate.Load()
}

func ir8Family(t *testing.T, name string, seeds []int64, scope bool, gen func(int64) *singleJobScenario, feasible map[int64]bool, knowInfeasible bool) {
	type tally struct {
		scheduled, retries, maxContainer, stepsEnds int
		attempts                                    int64
	}
	tallies := make([]tally, len(ir8Rules))
	placed := make([]map[int64]bool, len(ir8Rules))
	attempts := make([]map[int64]int64, len(ir8Rules))
	movesBefore := ir8CrossMoves
	for i, rule := range ir8Rules {
		placed[i], attempts[i] = map[int64]bool{}, map[int64]int64{}
		for _, seed := range seeds {
			scenario := gen(seed)
			placement, action, n := rule.run(t, scenario, scope)
			if msg := illegalPlacement(scenario.tc, placement); msg != "" {
				t.Errorf("%s seed %d, %s: illegal placement: %s", name, seed, rule.name, msg)
			}
			if len(placement) != 0 && len(placement) != scenario.pods {
				t.Errorf("%s seed %d, %s: partial result for a strict gang", name, seed, rule.name)
			}
			ok := len(placement) == scenario.pods
			if ok && knowInfeasible && !feasible[seed] {
				t.Errorf("%s seed %d, %s: scheduled although no legal placement exists", name, seed, rule.name)
			}
			placed[i][seed], attempts[i][seed] = ok, n
			tl := &tallies[i]
			tl.attempts += n
			tl.retries += len(action.trace.Repairs)
			if ok {
				tl.scheduled++
			}
			perContainer := map[string]int{}
			for _, record := range action.trace.Repairs {
				perContainer[record.Container]++
				tl.maxContainer = max(tl.maxContainer, perContainer[record.Container])
			}
			if rule.design {
				if msg := checkRepairEnds(action.trace); msg != "" {
					t.Errorf("%s seed %d, %s: %s", name, seed, rule.name, msg)
				}
				for _, end := range action.trace.RepairEnds {
					if end.Reason == endAsManyAsSubJobs {
						tl.stepsEnds++
					}
				}
			}
		}
	}
	var onlyCross, onlyDesign, onlyN4, crossNotN4 []int64
	var pendD, pendC int64
	pending := 0
	for _, seed := range seeds {
		switch {
		case placed[2][seed] && !placed[1][seed]:
			onlyCross = append(onlyCross, seed)
		case placed[1][seed] && !placed[2][seed]:
			onlyDesign = append(onlyDesign, seed)
		}
		switch {
		case placed[0][seed] && !placed[2][seed]:
			onlyN4 = append(onlyN4, seed)
		case placed[2][seed] && !placed[0][seed]:
			crossNotN4 = append(crossNotN4, seed)
		}
		if !placed[1][seed] && !placed[2][seed] {
			pending++
			pendD += attempts[1][seed]
			pendC += attempts[2][seed]
		}
	}
	for i, rule := range ir8Rules {
		tl := tallies[i]
		t.Logf("| %s | %s | %d | %d | %d | %d | %d |", name, rule.name, tl.scheduled, tl.retries, tl.attempts, tl.maxContainer, tl.stepsEnds)
	}
	ratio := 0.0
	if pendD > 0 {
		ratio = float64(pendC) / float64(pendD)
	}
	t.Logf("    %s: moves made by the variant (inside one tier limit or across limits): %d. Scheduled only with them %v, only without them %v. Budget 4 schedules %v that the variant does not; the variant schedules %d that budget 4 does not. Jobs pending under both: %d, task attempts variant / design = %.2f",
		name, ir8CrossMoves-movesBefore, onlyCross, onlyDesign, onlyN4, len(crossNotN4), pending, ratio)
}

const ir8Header = "| family | rule | scheduled | retries started | task attempts, all scenarios | most retries in one container | containers ended by the limit on the steps |"

func ir8Scale(t *testing.T, perturb bool) {
	t.Log(ir8Header)
	t.Log("|---|---|---|---|---|---|---|")
	for _, groups := range []int{2, 4, 8, 12} {
		var seeds []int64
		for seed := int64(1); len(seeds) < 120 && seed < 6000; seed++ {
			if genScaleScenario(seed, groups, perturb) != nil {
				seeds = append(seeds, seed)
			}
		}
		kind := map[bool]string{false: "planted", true: "planted removed"}[perturb]
		ir8Family(t, fmt.Sprintf("%d SubJobs, %s", 3*groups, kind), seeds, false,
			func(seed int64) *singleJobScenario { return genScaleScenario(seed, groups, perturb) }, nil, false)
	}
}

func TestIR8FCrossScalePlanted(t *testing.T)   { ir8Scale(t, false) }
func TestIR8FCrossScalePerturbed(t *testing.T) { ir8Scale(t, true) }

func TestIR8FCrossOracle(t *testing.T) {
	t.Log(ir8Header)
	t.Log("|---|---|---|---|---|---|---|")
	mixed := func(seed int64) *singleJobScenario {
		scenario := genSingleJobScenario(seed)
		mixSizes(scenario, seed)
		return scenario
	}
	for _, family := range []struct {
		name  string
		n     int64
		scope bool
		gen   func(int64) *singleJobScenario
	}{{"mixed (R4)", 1200, true, mixed}, {"SubGroup contention (R5)", 1000, false, genContentionScenario}} {
		feasible := map[int64]bool{}
		for seed := int64(1); seed <= family.n; seed++ {
			feasible[seed] = extractOracleProblem(family.gen(seed).tc).minTier() > 0
		}
		ir8Family(t, family.name, seedRange(family.n), family.scope, family.gen, feasible, true)
	}
}

func TestIR8FCrossPools(t *testing.T) {
	t.Log(ir8Header)
	t.Log("|---|---|---|---|---|---|---|")
	feasible := map[int64]bool{}
	for seed := int64(1); seed <= 1000; seed++ {
		_, feasible[seed] = genPoolScenario(seed)
	}
	ir8Family(t, "node pools (T8)", seedRange(1000), false, func(seed int64) *singleJobScenario { s, _ := genPoolScenario(seed); return s }, feasible, true)
}

// Class H on the real scheduler (the scenarios of T5): with moves across tier
// limits every Job with a legal placement must still be scheduled, and no
// promoted SubJob may have moved in a Job that was scheduled by a retry.
func TestIR8FCrossHomogeneous(t *testing.T)     { ir8Homogeneous(t, false) }
func TestIR8FCrossHomogeneousHard(t *testing.T) { ir8Homogeneous(t, true) }

func ir8Homogeneous(t *testing.T, hard bool) {
	cross := ir8Rules[2]
	for _, order := range []string{"wide", "random"} {
		feasibleJobs, scheduled, byRetry, retries := 0, 0, 0, 0
		movesBefore := ir8CrossMoves
		movesInFeasible := 0
		for seed := int64(1); seed <= 2000; seed++ {
			best := extractOracleProblem(genHomogeneousScenario(seed, "narrow", hard).tc).minTier()
			scenario := genHomogeneousScenario(seed, order, hard)
			before := ir8CrossMoves
			cross.run2(t, scenario, &scheduled, &byRetry, &retries, best, seed, order, hard)
			if best > 0 {
				feasibleJobs++
				movesInFeasible += ir8CrossMoves - before
			}
		}
		t.Logf("class H, hard=%t, %s order: %d Jobs with a legal placement, %d scheduled, %d of them by a retry, %d retries; moves made by the variant in all Jobs %d, in Jobs with a legal placement %d",
			hard, order, feasibleJobs, scheduled, byRetry, retries, ir8CrossMoves-movesBefore, movesInFeasible)
	}
}

func (r ir8Rule) run2(t *testing.T, scenario *singleJobScenario, scheduled, byRetry, retries *int, best int, seed int64, order string, hard bool) {
	placement, action, _ := r.run(t, scenario, true)
	if msg := illegalPlacement(scenario.tc, placement); msg != "" {
		t.Errorf("seed %d: illegal placement: %s", seed, msg)
	}
	*retries += len(action.trace.Repairs)
	switch {
	case len(placement) > 0 && best == 0:
		t.Errorf("seed %d: scheduled although the oracle finds no legal placement", seed)
	case len(placement) > 0:
		*scheduled++
		for _, end := range action.trace.RepairEnds {
			if end.Reason == endSucceeded {
				*byRetry++
			}
		}
	case best > 0:
		t.Errorf("class H hard=%t %s order seed %d: a legal placement exists but the Job is not scheduled with moves across tier limits", hard, order, seed)
	}
}
