/*
Round-8 behaviour analysis for issue 004, probe A: per-seed comparison of the
retry rules. The termination probe (probes/termination) prints totals only;
this one lists the seeds on which two rules disagree.

Needs probes/common, history, prototype, prototype2, prototype2-ext,
termination and the round-8 prototype patch. Select the family with
VC_R8_FAMILY (one family per process: the harness keeps memory per session).
*/

package allocate

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type r8Rule struct {
	name      string
	budget    int
	order     string
	rule, key string
}

var (
	r8None    = r8Rule{name: "none"}
	r8Budget4 = r8Rule{name: "budget4", budget: 4, order: "reserve"}
	r8Budget8 = r8Rule{name: "budget8", budget: 8, order: "reserve"}
	r8Ladder  = r8Rule{name: "ladder", rule: "ladder"}
	r8Class   = r8Rule{name: "class", rule: "class"}
	r8MTF     = r8Rule{name: "mtf256", budget: 256}
)

type r8Outcome struct {
	placed    bool
	placement map[string]string
	repairs   []RepairRecord
	attempts  int64
	exhausted bool
}

func r8RunRule(t *testing.T, scenario *singleJobScenario, scope bool, rule r8Rule) r8Outcome {
	res, action := runRound2(t, scenario.tc, modeRankedFit, round2{scope: scope, budget: rule.budget}, func(a *Action) {
		a.repairOrder, a.repairRule, a.repairKey = rule.order, rule.rule, rule.key
	}, nil)
	placement := jobPlacement(res)
	if msg := illegalPlacement(scenario.tc, placement); msg != "" {
		t.Errorf("%s, %s: illegal placement: %s", scenario.tc.Name, rule.name, msg)
	}
	return r8Outcome{
		placed: len(placement) == scenario.pods, placement: placement, repairs: action.trace.Repairs,
		attempts: res.counters.prePredicate.Load(), exhausted: len(action.trace.RepairBudgetExhausted) > 0,
	}
}

func r8TierOf(hyperNode string) int {
	switch {
	case hyperNode == "dc":
		return 3
	case strings.Contains(hyperNode, "-r"):
		return 1
	}
	return 2
}

// r8Winner returns the container of the retry that succeeded.
func r8Winner(o r8Outcome) (container string, attempt int) {
	for _, record := range o.repairs {
		if record.Success {
			return record.Container, record.Attempt
		}
	}
	return "", 0
}

func r8Describe(o r8Outcome) string {
	perContainer := map[string]int{}
	var order []string
	for _, record := range o.repairs {
		if perContainer[record.Container] == 0 {
			order = append(order, record.Container)
		}
		perContainer[record.Container]++
	}
	parts := make([]string, 0, len(order))
	for _, container := range order {
		parts = append(parts, fmt.Sprintf("%s x%d", container, perContainer[container]))
	}
	state := "pending"
	if o.placed {
		container, attempt := r8Winner(o)
		state = fmt.Sprintf("scheduled in %s (tier %d) at retry %d", container, r8TierOf(container), attempt)
	}
	extra := ""
	if o.exhausted {
		extra = "; budget used up"
	}
	return fmt.Sprintf("%s; %d retries [%s]; %d task attempts%s", state, len(o.repairs), strings.Join(parts, ", "), o.attempts, extra)
}

type r8Family struct {
	name     string
	seeds    []int64
	scope    bool
	gen      func(seed int64) *singleJobScenario
	feasible func(seed int64) string // "yes", "no", "unknown"
}

func r8Families() map[string]r8Family {
	families := map[string]r8Family{}
	oracle := func(gen func(int64) *singleJobScenario) func(int64) string {
		return func(seed int64) string {
			if extractOracleProblem(gen(seed).tc).minTier() > 0 {
				return "yes"
			}
			return "no"
		}
	}
	mixed := func(seed int64) *singleJobScenario {
		scenario := genSingleJobScenario(seed)
		mixSizes(scenario, seed)
		return scenario
	}
	families["mixed"] = r8Family{name: "mixed (R4), usable region on", seeds: seedRange(1200), scope: true, gen: mixed, feasible: oracle(mixed)}
	families["contention"] = r8Family{name: "SubGroup contention (R5)", seeds: seedRange(1000), gen: genContentionScenario, feasible: oracle(genContentionScenario)}
	scenarios := 120
	if v, err := strconv.Atoi(os.Getenv("VC_R8_SCENARIOS")); err == nil {
		scenarios = v
	}
	for _, perturb := range []bool{false, true} {
		for _, groups := range []int{2, 4, 8, 12} {
			groups, perturb := groups, perturb
			var seeds []int64
			for seed := int64(1); len(seeds) < scenarios && seed < int64(scenarios)*50; seed++ {
				scenario := genScaleScenario(seed, groups, perturb)
				// The fake event recorder of the test harness holds 100
				// events and is never drained: a session that leaves more
				// than 100 pods unschedulable blocks for ever in
				// CloseSession. Only Jobs of 36 SubJobs get that large.
				if scenario != nil && scenario.pods <= 96 {
					seeds = append(seeds, seed)
				}
			}
			kind, known := "planted", "yes"
			if perturb {
				kind, known = "perturbed", "unknown"
			}
			families[fmt.Sprintf("%s%d", kind, 3*groups)] = r8Family{
				name:     fmt.Sprintf("%d SubJobs (3 policies x %d), %s", 3*groups, groups, kind),
				seeds:    seeds,
				gen:      func(seed int64) *singleJobScenario { return genScaleScenario(seed, groups, perturb) },
				feasible: func(int64) string { return known },
			}
		}
	}
	return families
}

// A1: budget 4 (round 6/7 design) against the ladder, seed by seed.
func TestR8A1PerSeed(t *testing.T) {
	family, found := r8Families()[os.Getenv("VC_R8_FAMILY")]
	if !found {
		t.Skip("set VC_R8_FAMILY")
	}
	var (
		retried, bothScheduled, bothPending    int
		onlyBudget, onlyLadder                 []int64
		samePlacement, sameContainer, sameTier int
		ladderNarrower, ladderWider            int
		budgetStopped, budgetStoppedFeasible   int
		retriesBudget, retriesLadder           int
		attemptsBudget, attemptsLadder         int64
		ladderMoreRetries, ladderFewerRetries  int
		maxLadderJob, maxLadderContainer       int
		pendingAttemptsBudget                  int64
		pendingAttemptsLadder                  int64
		pendingAttemptsNone                    int64
		pendingMaxRatio                        float64
		pendingMaxRatioSeed                    int64
	)
	for _, seed := range family.seeds {
		none := r8RunRule(t, family.gen(seed), family.scope, r8None)
		if none.placed {
			continue
		}
		budget := r8RunRule(t, family.gen(seed), family.scope, r8Budget4)
		ladder := r8RunRule(t, family.gen(seed), family.scope, r8Ladder)
		if len(budget.repairs) == 0 && len(ladder.repairs) == 0 {
			continue
		}
		retried++
		retriesBudget += len(budget.repairs)
		retriesLadder += len(ladder.repairs)
		attemptsBudget += budget.attempts
		attemptsLadder += ladder.attempts
		switch {
		case len(ladder.repairs) > len(budget.repairs):
			ladderMoreRetries++
		case len(ladder.repairs) < len(budget.repairs):
			ladderFewerRetries++
		}
		perContainer := map[string]int{}
		for _, record := range ladder.repairs {
			perContainer[record.Container]++
			maxLadderContainer = max(maxLadderContainer, perContainer[record.Container])
		}
		maxLadderJob = max(maxLadderJob, len(ladder.repairs))
		if budget.exhausted {
			budgetStopped++
			if !budget.placed && ladder.placed {
				budgetStoppedFeasible++
			}
		}
		detail := func(kind string) {
			feasible := family.feasible(seed)
			scenario := family.gen(seed)
			t.Logf("%s: seed %d (legal placement exists: %s): %s", kind, seed, feasible, scenario.summary)
			t.Logf("    budget 4: %s", r8Describe(budget))
			t.Logf("    ladder:   %s", r8Describe(ladder))
			for _, extra := range []r8Rule{r8Budget8, r8MTF, r8Class} {
				t.Logf("    %-9s %s", extra.name+":", r8Describe(r8RunRule(t, family.gen(seed), family.scope, extra)))
			}
			for _, pair := range []struct {
				name string
				o    r8Outcome
			}{{"budget 4", budget}, {"ladder", ladder}} {
				for _, record := range pair.o.repairs {
					t.Logf("        %s: %s", pair.name, record)
				}
			}
		}
		switch {
		case budget.placed && !ladder.placed:
			onlyBudget = append(onlyBudget, seed)
			detail("REGRESSION scheduled with budget 4, not by the ladder")
		case !budget.placed && ladder.placed:
			onlyLadder = append(onlyLadder, seed)
			if len(onlyLadder) <= 3 {
				detail("gain: scheduled by the ladder, not with budget 4")
			}
		case budget.placed && ladder.placed:
			bothScheduled++
			budgetContainer, _ := r8Winner(budget)
			ladderContainer, _ := r8Winner(ladder)
			if reflect.DeepEqual(budget.placement, ladder.placement) {
				samePlacement++
			}
			if budgetContainer == ladderContainer {
				sameContainer++
			}
			switch bt, lt := r8TierOf(budgetContainer), r8TierOf(ladderContainer); {
			case bt == lt:
				sameTier++
			case lt < bt:
				ladderNarrower++
				detail("both scheduled, ladder in a narrower container")
			default:
				ladderWider++
				detail("both scheduled, ladder in a WIDER container")
			}
			if budgetContainer == ladderContainer && !reflect.DeepEqual(budget.placement, ladder.placement) {
				var moved []string
				for pod, node := range budget.placement {
					if ladder.placement[pod] != node {
						moved = append(moved, fmt.Sprintf("%s: %s -> %s", pod, node, ladder.placement[pod]))
					}
				}
				sort.Strings(moved)
				t.Logf("both scheduled in %s, pods placed differently: seed %d: %s", budgetContainer, seed, strings.Join(moved, "; "))
				t.Logf("    budget 4: %s", r8Describe(budget))
				t.Logf("    ladder:   %s", r8Describe(ladder))
			}
		default:
			bothPending++
			pendingAttemptsBudget += budget.attempts
			pendingAttemptsLadder += ladder.attempts
			pendingAttemptsNone += none.attempts
			if none.attempts > 0 {
				if ratio := float64(ladder.attempts) / float64(none.attempts); ratio > pendingMaxRatio {
					pendingMaxRatio, pendingMaxRatioSeed = ratio, seed
				}
			}
		}
	}
	t.Logf("family: %s; %d scenarios", family.name, len(family.seeds))
	t.Logf("| measure | value |")
	t.Logf("|---|---|")
	t.Logf("| Jobs that entered the retry | %d |", retried)
	t.Logf("| scheduled by both rules | %d |", bothScheduled)
	t.Logf("| pending under both rules | %d |", bothPending)
	t.Logf("| scheduled with budget 4 only (regression) | %d %v |", len(onlyBudget), onlyBudget)
	t.Logf("| scheduled by the ladder only (gain) | %d %v |", len(onlyLadder), onlyLadder)
	t.Logf("| both scheduled: same pod-to-node placement | %d |", samePlacement)
	t.Logf("| both scheduled: same container | %d |", sameContainer)
	t.Logf("| both scheduled: container of the same tier | %d |", sameTier)
	t.Logf("| both scheduled: ladder narrower / wider | %d / %d |", ladderNarrower, ladderWider)
	t.Logf("| Jobs stopped by budget 4 | %d (of them scheduled by the ladder: %d) |", budgetStopped, budgetStoppedFeasible)
	t.Logf("| retries started: budget 4 / ladder | %d / %d |", retriesBudget, retriesLadder)
	t.Logf("| Jobs with more / fewer retries under the ladder | %d / %d |", ladderMoreRetries, ladderFewerRetries)
	t.Logf("| most retries under the ladder: one Job / one container | %d / %d |", maxLadderJob, maxLadderContainer)
	t.Logf("| task attempts of the retried Jobs: budget 4 / ladder | %d / %d |", attemptsBudget, attemptsLadder)
	t.Logf("| task attempts of Jobs pending under both: no retry / budget 4 / ladder | %d / %d / %d |", pendingAttemptsNone, pendingAttemptsBudget, pendingAttemptsLadder)
	t.Logf("| largest ladder / no-retry ratio of task attempts for one pending Job | %.2f (seed %d) |", pendingMaxRatio, pendingMaxRatioSeed)
}
