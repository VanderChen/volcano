/*
Round-6 probes for issue 004, dev-1.14 only (reference for the SubGroup
affinity and anti-affinity that upstream main does not implement yet).
Needs probes/common, probes/history, probes/nomination, probes/prototype,
probes/prototype2, probes/relations-dev114 and the round-6 prototype patch.

RL7: a nominated node and required SubGroup anti-affinity, with and without
the nomination guard.
RL8: what the retry budget bounds when a Job is searched twice (today's
reading first, the relaxed reading on failure).
*/

package allocate

import (
	"fmt"
	"testing"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
)

// rel6Options are the round-6 switches of the prototype.
type rel6Options struct {
	guard        bool   // a nominated node must be offered by the candidate after all filters
	charge       string // Action.repairCharge
	firstRetry   bool   // the first search keeps the retry
	secondBudget int    // > 0: the second search has a budget of its own
}

// runRel6 runs one scenario and returns the result, the action with its
// trace, and the number of second searches.
func runRel6(t testing.TB, tc *uthelper.TestCommonStruct, cfg relConfig, o rel6Options) (*probeResult, *Action, int) {
	previous := framework.ProbeSubJobRelations
	framework.ProbeSubJobRelations = cfg.relations
	relationReuse, relationFallback, relationFallbackRetry, relationSecondBudget = cfg.reuse, cfg.fallback, o.firstRetry, o.secondBudget
	relationFallbacks = 0
	defer func() {
		framework.ProbeSubJobRelations = previous
		relationReuse, relationFallback, relationFallbackRetry, relationSecondBudget = 0, false, false, 0
	}()
	res, action := runRound2(t, tc, cfg.mode, cfg.r, func(a *Action) {
		a.repairOrder, a.repairCharge, a.nominationGuard = "reserve", o.charge, o.guard
	}, nil)
	return res, action, relationFallbacks
}

type relNomination struct {
	spec     relSpec
	nominate map[string]string // pod -> nominated node
	note     string
}

func relNominations() []relNomination {
	one := func(name string, cpu, size, tier int) sgPolicy {
		return sgPolicy{name: name, cpu: cpu, size: size, groups: 1, tier: tier}
	}
	return []relNomination{
		{
			spec: relSpec{name: "NM4 anti-affinity at tier 1 for a,b; one 4-CPU pod each; two racks of one 8-CPU node", zones: 1, racks: 2, perRack: 1,
				policies: []sgPolicy{one("a", 4, 1, 1), one("b", 4, 1, 1)}, anti: []schedulingv1.SubGroupAffinityTerm{sgTerm(1, "a", "b")}, feasible: true},
			nominate: map[string]string{"job-a-g0-p0": "z0-r00-n0", "job-b-g1-p0": "z0-r00-n0"},
			note:     "the counterexample of the design review: both pods nominated to the same node",
		},
		{
			spec: relSpec{name: "NM7 anti-affinity at tier 1 for a,b; a has two 6-CPU pods and may use the zone; b has one 2-CPU pod; three racks of one 8-CPU node", zones: 1, racks: 3, perRack: 1,
				policies: []sgPolicy{one("a", 6, 2, 2), one("b", 2, 1, 1)}, anti: []schedulingv1.SubGroupAffinityTerm{sgTerm(1, "a", "b")}, feasible: true},
			nominate: map[string]string{"job-a-g0-p0": "z0-r00-n0", "job-a-g0-p1": "z0-r01-n0", "job-b-g1-p0": "z0-r00-n0"},
			note:     "a must span two racks, so only the relaxed reading schedules the Job; b is nominated to a node of a rack a uses, which has room for it",
		},
	}
}

// RL7: the guard is asserted; without it the rows show what the baseline does.
// With the guard, a nomination must not cost a Job its placement: the nominated run
// places as many pods as the run of the same configuration without nominations.
func TestRelRL7NominatedNodeAndRequiredSubGroupTerms(t *testing.T) {
	configs := []relConfig{
		{"today", modeExhaustiveDet, round2{}, false, 0, false},
		{"ranked", modeRankedFit, round2{}, false, 0, false},
		{"ranked + relations + retry 4", modeRankedFit, round2{budget: 4}, true, 0, false},
		{"ranked, today's reading first, then relations + reuse among ties + retry 4", modeRankedFit, round2{budget: 4}, true, 1, true},
	}
	t.Logf("| scenario | nominated | nomination guard | configuration | pods placed | second searches | violation |")
	t.Logf("|---|---|---|---|---|---|---|")
	for _, c := range relNominations() {
		total := relPods(c.spec)
		withoutNomination := map[string]int{}
		for _, nominate := range []bool{false, true} {
			for _, guard := range []bool{false, true} {
				for _, cfg := range configs {
					tc := buildRelScenario(c.spec)
					if nominate {
						for _, pod := range tc.Pods {
							if node, found := c.nominate[pod.Name]; found {
								pod.Status.NominatedNodeName = node
							}
						}
					}
					res, _, second := runRel6(t, tc, cfg, rel6Options{guard: guard, firstRetry: true})
					placement := jobPlacement(res)
					violation := relationViolation(c.spec, placement, false)
					if violation == "" {
						violation = illegalPlacement(tc, placement)
					}
					t.Logf("| %s | %t | %t | %s | %d/%d %s | %d | %s |", c.spec.name, nominate, guard, cfg.name, len(placement), total, nmNodes(placement), second, violation)
					if guard || !nominate {
						relCheck(t, fmt.Sprintf("%s / nominated=%t guard=%t / %s", c.spec.name, nominate, guard, cfg.name), c.spec, tc, placement)
					}
					key := fmt.Sprintf("%t/%s", guard, cfg.name)
					if !nominate {
						withoutNomination[key] = len(placement)
					} else if guard && len(placement) != withoutNomination[key] {
						t.Errorf("%s / guard / %s: %d pods placed with nominations, %d without", c.spec.name, cfg.name, len(placement), withoutNomination[key])
					}
				}
			}
		}
		t.Logf("    (%s)", c.note)
	}
}

// RL8: retries started per Job and cycle when the Job is searched twice.
func TestRelRL8RetryBudgetAcrossSearchesMixed(t *testing.T) {
	relBudgetAcrossSearches(t, "mixed required terms", 1200, genRelScenario)
}

func TestRelRL8RetryBudgetAcrossSearchesSpanning(t *testing.T) {
	relBudgetAcrossSearches(t, "anti-affinity with a SubGroup that may span racks", 600, genSpanScenario)
}

func relBudgetAcrossSearches(t *testing.T, family string, scenarios int64, gen func(int64) relSpec) {
	type run struct {
		name string
		cfg  relConfig
		o    rel6Options
		cap  int // retries one Job may start per cycle; 0 = the configuration states no bound
		ref  int // run whose scheduled Jobs must keep their placement; -1 = none
	}
	twice := func(budget int) relConfig {
		return relConfig{"", modeRankedFit, round2{budget: budget}, true, 1, true}
	}
	once := func(budget int) relConfig {
		return relConfig{"", modeRankedFit, round2{budget: budget}, false, 0, false}
	}
	const (
		iToday = iota
		iRefund4
		iRound5
		iRetry4
		iSeparate
		iShared4
		iRetry8
		iShared8
	)
	runs := []run{
		iToday:    {"today (every candidate dry-run, no retry)", relConfig{"", modeExhaustiveDet, round2{}, false, 0, false}, rel6Options{}, 0, -1},
		iRefund4:  {"ranked + retry 4, round-3 charging (reference of the next row)", once(4), rel6Options{charge: "refund"}, 0, -1},
		iRound5:   {"round 5: two searches, 4 retries each, count reset in between, round-3 charging", twice(4), rel6Options{charge: "refund", firstRetry: true, secondBudget: 4}, 0, iRefund4},
		iRetry4:   {"ranked + retry 4, every started retry counts (the flow without step 9)", once(4), rel6Options{}, 4, -1},
		iSeparate: {"two searches, separate budgets 4 + 4, every started retry counts", twice(4), rel6Options{firstRetry: true, secondBudget: 4}, 8, iRetry4},
		iShared4:  {"two searches, one budget of 4, every started retry counts", twice(4), rel6Options{firstRetry: true}, 4, iRetry4},
		iRetry8:   {"ranked + retry 8, every started retry counts (the flow without step 9)", once(8), rel6Options{}, 8, -1},
		iShared8:  {"two searches, one budget of 8, every started retry counts", twice(8), rel6Options{firstRetry: true}, 8, iRetry8},
	}
	type tally struct {
		scheduled, missed         int
		secondSearches            int
		bothFailed                int // Jobs whose two searches both ran and failed
		bothFailedRetries         int // retries those Jobs started
		bothFailedMax             int // most retries one of them started
		maxStarted, overCap       int
		attemptsHit, attemptsMiss int64 // task attempts where today schedules / does not
		attemptsBothFailed        int64
		worst                     string
	}
	tallies := make([]tally, len(runs))
	placed := make([]map[int64]string, len(runs))
	for i := range placed {
		placed[i] = map[int64]string{}
	}
	feasible := 0
	for seed := int64(1); seed <= scenarios; seed++ {
		spec := gen(seed)
		ok := relOracle(spec, false)
		if ok {
			feasible++
		}
		todayScheduled := false
		for i, r := range runs {
			tc := buildRelScenario(spec)
			res, action, second := runRel6(t, tc, r.cfg, r.o)
			placement := jobPlacement(res)
			scheduled := relCheck(t, fmt.Sprintf("seed %d %s", seed, r.name), spec, tc, placement)
			if len(placement) > 0 && !ok {
				t.Errorf("seed %d %s: placed pods although the oracle finds no legal placement", seed, r.name)
			}
			if i == iToday {
				todayScheduled = scheduled
			}
			tl := &tallies[i]
			started := len(action.trace.Repairs)
			attempts := res.counters.prePredicate.Load()
			if todayScheduled {
				tl.attemptsHit += attempts
			} else {
				tl.attemptsMiss += attempts
			}
			tl.secondSearches += second
			switch {
			case scheduled:
				tl.scheduled++
				placed[i][seed] = fmt.Sprint(placement)
			case ok:
				tl.missed++
			}
			if second > 0 && !scheduled {
				tl.bothFailed++
				tl.bothFailedRetries += started
				tl.bothFailedMax = max(tl.bothFailedMax, started)
				tl.attemptsBothFailed += attempts
			}
			if started > tl.maxStarted {
				tl.maxStarted = started
				tl.worst = fmt.Sprintf("seed %d", seed)
			}
			if r.cap > 0 && started > r.cap {
				tl.overCap++
				t.Errorf("seed %d %s: the Job started %d retries in one cycle, the configuration allows %d", seed, r.name, started, r.cap)
			}
		}
	}
	t.Logf("%s: %d scenarios, %d with a legal placement", family, scenarios, feasible)
	t.Logf("| configuration | retries one Job may start per cycle | scheduled | missed | lost vs reference | placed differently vs reference | second searches | Jobs whose two searches both failed | retries they started | most by one of them | most retries started by any Job | task attempts where today schedules | task attempts where today does not | task attempts of the Jobs whose two searches both failed |")
	t.Logf("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for i, r := range runs {
		tl := tallies[i]
		bound, lost, moved := "not stated", "—", "—"
		if r.cap > 0 {
			bound = fmt.Sprint(r.cap)
		}
		if r.ref >= 0 {
			l, m := 0, 0
			for seed, want := range placed[r.ref] {
				switch have, found := placed[i][seed]; {
				case !found:
					l++
				case have != want:
					m++
				}
			}
			lost, moved = fmt.Sprint(l), fmt.Sprint(m)
			if l != 0 || m != 0 {
				t.Errorf("%s against %s: lost %d, placed differently %d", r.name, runs[r.ref].name, l, m)
			}
		}
		t.Logf("| %s | %s | %d | %d | %s | %s | %d | %d | %d | %d | %d (%s) | %d | %d | %d |", r.name, bound, tl.scheduled, tl.missed, lost, moved,
			tl.secondSearches, tl.bothFailed, tl.bothFailedRetries, tl.bothFailedMax, tl.maxStarted, tl.worst, tl.attemptsHit, tl.attemptsMiss, tl.attemptsBothFailed)
	}
}
