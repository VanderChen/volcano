/*
Round-6 probes for issue 004: what the retry budget bounds. Needs
probes/common, probes/history, probes/prototype, probes/prototype2,
probes/prototype2-ext and the round-6 prototype patch.

Every retry is recorded in the decision trace together with the number of
task-level dry-runs it started. The probe compares the configured budget
with what one Job really ran in one scheduling cycle, under three charging
rules (Action.repairCharge):

	"refund"  round 3: a retry that ends at its first SubJob is refunded,
	          although that SubJob was dry-run
	""        round 6: every retry that was started counts
	"trials"  a retry counts when it dry-ran at least one task
*/

package allocate

import (
	"fmt"
	"testing"
)

type budgetTally struct {
	scheduled, missed   int
	jobs, pending       int // Jobs that entered the retry step; of them still pending afterwards
	started, withTrials int // retries; retries that dry-ran at least one task
	charged             int
	maxStarted          int // most retries started by one Job
	maxWithTrials       int // most retries with task dry-runs by one Job
	overStarted         int // Jobs that started more retries than the budget
	overWithTrials      int // Jobs that ran more retries with task dry-runs than the budget
	taskAttemptsPending int64
	worst               string
}

func (b *budgetTally) add(seed int64, records []RepairRecord, placed, feasible bool, taskAttempts int64, budget int) {
	switch {
	case placed:
		b.scheduled++
	case feasible:
		b.missed++
	}
	if len(records) == 0 {
		return
	}
	b.jobs++
	withTrials := 0
	for _, record := range records {
		if !record.NotCharged {
			b.charged++
		}
		if record.TaskTrials > 0 {
			withTrials++
		}
	}
	b.started += len(records)
	b.withTrials += withTrials
	if !placed {
		b.pending++
		b.taskAttemptsPending += taskAttempts
	}
	if len(records) > budget {
		b.overStarted++
	}
	if withTrials > budget {
		b.overWithTrials++
	}
	b.maxStarted = max(b.maxStarted, len(records))
	if withTrials > b.maxWithTrials {
		b.maxWithTrials = withTrials
		b.worst = fmt.Sprintf("seed %d", seed)
	}
}

type budgetFamily struct {
	name      string
	scenarios int64
	scope     bool
	gen       func(seed int64) *singleJobScenario
}

// budgetFamilies are the two single-Job families of R4 and R5.
func budgetFamilies() []budgetFamily {
	return []budgetFamily{
		{"mixed (R4), usable region on", 1200, true, func(seed int64) *singleJobScenario {
			scenario := genSingleJobScenario(seed)
			mixSizes(scenario, seed)
			return scenario
		}},
		{"SubGroup contention (R5)", 1000, false, genContentionScenario},
	}
}

// B1: retries one Job really ran per cycle against the configured budget.
// Under the round-6 rule no Job may start more retries than the budget;
// under "trials" no Job may run more retries with task dry-runs than the
// budget. The round-3 rule is reported, not asserted: it is the finding.
func TestProto6B1RetriesPerJobAndCycle(t *testing.T) {
	t.Logf("| family | charging rule | budget | scheduled | missed | Jobs that retried | of them still pending | retries started | of them with task dry-runs | charged | most started by one Job | most with task dry-runs by one Job | Jobs over budget by retries started | Jobs over budget by retries with task dry-runs | task attempts of the Jobs that retried and stayed pending |")
	t.Logf("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for _, family := range budgetFamilies() {
		feasible := make(map[int64]bool, family.scenarios)
		for seed := int64(1); seed <= family.scenarios; seed++ {
			feasible[seed] = extractOracleProblem(family.gen(seed).tc).minTier() > 0
		}
		for _, charge := range []string{"refund", "", "trials"} {
			for _, budget := range []int{2, 4, 8} {
				var tally budgetTally
				for seed := int64(1); seed <= family.scenarios; seed++ {
					scenario := family.gen(seed)
					res, action := runRound2(t, scenario.tc, modeRankedFit, round2{scope: family.scope, budget: budget}, func(a *Action) {
						a.repairOrder, a.repairCharge = "reserve", charge
					}, nil)
					placement := jobPlacement(res)
					if msg := illegalPlacement(scenario.tc, placement); msg != "" {
						t.Errorf("%s seed %d, rule %q, budget %d: illegal placement: %s", family.name, seed, charge, budget, msg)
					}
					if n := len(placement); n != 0 && n != scenario.pods {
						t.Errorf("%s seed %d, rule %q, budget %d: partial result for a strict gang: %d of %d pods", family.name, seed, charge, budget, n, scenario.pods)
					}
					placed := len(placement) == scenario.pods
					if placed && !feasible[seed] {
						t.Errorf("%s seed %d: scheduled although the oracle finds no legal placement", family.name, seed)
					}
					tally.add(seed, action.trace.Repairs, placed, feasible[seed], res.counters.prePredicate.Load(), budget)
				}
				rule := map[string]string{"refund": "round 3: refund a retry that ends at its first SubJob", "": "round 6: every started retry counts", "trials": "count retries that dry-ran a task"}[charge]
				t.Logf("| %s | %s | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d (%s) | %d | %d | %d |", family.name, rule, budget, tally.scheduled, tally.missed,
					tally.jobs, tally.pending, tally.started, tally.withTrials, tally.charged, tally.maxStarted, tally.maxWithTrials, tally.worst,
					tally.overStarted, tally.overWithTrials, tally.taskAttemptsPending)
				if charge == "" && tally.overStarted > 0 {
					t.Errorf("%s, rule %q, budget %d: %d Jobs started more retries than the budget (most: %d)", family.name, charge, budget, tally.overStarted, tally.maxStarted)
				}
				if charge != "refund" && tally.overWithTrials > 0 {
					t.Errorf("%s, rule %q, budget %d: %d Jobs ran more retries with task dry-runs than the budget (most: %d)", family.name, charge, budget, tally.overWithTrials, tally.maxWithTrials)
				}
			}
		}
	}
}
