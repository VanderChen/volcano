/*
Round-8 proposal analyst probes (issue 004, upstream prototype only).

They need the probe-only variant of scope_repair.go built by make_variants.py
and are run with `go test -overlay`, so nothing is written into the prototype
worktree. See run_go.sh.

Questions:
  - do the cheap additions to the ladder (no repeated order, stop when a
    promoted SubJob is blocked, counting pre-check, sorting the SubJobs outside
    the promoted set) change which Jobs are scheduled, and what do they save?
  - is the counting pre-check sound on the real scheduler: it must never lose a
    Job that the ladder without it schedules.
*/

package allocate

import (
	"fmt"
	"os"
	"strconv"
	"testing"
	"time"
)

type r8Config struct {
	name                    string
	budget                  int
	order, rule, key, rest  string
	dedupe, pstop, precheck bool
	nodes                   bool // the pre-check also counts task slots node by node
}

func r8Configs() []r8Config {
	return []r8Config{
		{name: "round 6: move to front, budget 4", budget: 4, order: "reserve"},
		{name: "ladder (draft)", rule: "ladder"},
		{name: "ladder + no repeated order", rule: "ladder", dedupe: true},
		{name: "ladder + stop when a promoted SubJob is blocked", rule: "ladder", pstop: true},
		{name: "ladder + counting pre-check", rule: "ladder", precheck: true},
		{name: "ladder + counting pre-check, per node", rule: "ladder", precheck: true, nodes: true},
		{name: "ladder + pre-check + no repeat + stop", rule: "ladder", precheck: true, dedupe: true, pstop: true},
		{name: "ladder + pre-check per node + no repeat + stop", rule: "ladder", precheck: true, nodes: true, dedupe: true, pstop: true},
		{name: "ladder + rest sorted", rule: "ladder", rest: "sorted"},
		{name: "ladder + rest sorted + pre-check + no repeat + stop", rule: "ladder", rest: "sorted", precheck: true, dedupe: true, pstop: true},
		{name: "class ladder + pre-check", rule: "class", precheck: true},
	}
}

const r8Draft = 1 // index of the reference configuration

func runR8Family(t *testing.T, name string, seeds []int64, scope bool, gen func(seed int64) *singleJobScenario, feasible map[int64]bool, knowInfeasible bool) {
	defer func() { r8Rest, r8Dedupe, r8Pstop, r8Precheck, r8PrecheckNodes = "", false, false, false, false }()
	configs := r8Configs()
	tallies := make([]termTally, len(configs))
	type extra struct{ skipped, dedupeStops, pstopStops, lost, gained, moved, retriesPending int }
	extras := make([]extra, len(configs))
	draft := map[int64]map[string]string{}
	// These additions must not change which Jobs the draft ladder schedules, nor where.
	sound := map[string]bool{"ladder + counting pre-check": true, "ladder + counting pre-check, per node": true, "ladder + no repeated order": true}
	order := []int{r8Draft}
	for i := range configs {
		if i != r8Draft {
			order = append(order, i)
		}
	}
	for _, i := range order {
		cfg := configs[i]
		started := time.Now()
		for _, seed := range seeds {
			scenario := gen(seed)
			r8Rest, r8Dedupe, r8Pstop, r8Precheck, r8PrecheckNodes = cfg.rest, cfg.dedupe, cfg.pstop, cfg.precheck, cfg.nodes
			r8Stats = struct{ PrecheckSkipped, DedupeStops, PstopStops int }{}
			res, action := runRound2(t, scenario.tc, modeRankedFit, round2{scope: scope, budget: cfg.budget}, func(a *Action) {
				a.repairOrder, a.repairRule, a.repairKey = cfg.order, cfg.rule, cfg.key
			}, nil)
			placement := jobPlacement(res)
			if msg := illegalPlacement(scenario.tc, placement); msg != "" {
				t.Errorf("%s seed %d, %s: illegal placement: %s", name, seed, cfg.name, msg)
			}
			if n := len(placement); n != 0 && n != scenario.pods {
				t.Errorf("%s seed %d, %s: partial result for a strict gang: %d of %d pods", name, seed, cfg.name, n, scenario.pods)
			}
			placed := len(placement) == scenario.pods
			if placed && knowInfeasible && !feasible[seed] {
				t.Errorf("%s seed %d, %s: scheduled although the oracle finds no legal placement", name, seed, cfg.name)
			}
			tallies[i].add(seed, action.trace.Repairs, placed, feasible[seed], res.counters.prePredicate.Load(), res.counters.predicate.Load())
			extras[i].skipped += r8Stats.PrecheckSkipped
			extras[i].dedupeStops += r8Stats.DedupeStops
			extras[i].pstopStops += r8Stats.PstopStops
			if !placed {
				extras[i].retriesPending += len(action.trace.Repairs)
			}
			if i == r8Draft {
				draft[seed] = placement
			} else {
				was := len(draft[seed]) == scenario.pods
				switch {
				case was && !placed:
					extras[i].lost++
					if sound[cfg.name] {
						t.Errorf("%s seed %d, %s: the draft ladder schedules this Job, this configuration does not", name, seed, cfg.name)
					}
				case !was && placed:
					extras[i].gained++
				case was && placed && fmt.Sprint(draft[seed]) != fmt.Sprint(placement):
					extras[i].moved++
					if sound[cfg.name] {
						t.Errorf("%s seed %d, %s: placed differently from the draft ladder", name, seed, cfg.name)
					}
				}
			}
			if cfg.rule == "ladder" {
				subJobs := 0
				for _, pg := range scenario.tc.PodGroups {
					if pg.Name == "job" {
						for _, policy := range pg.Spec.SubGroupPolicy {
							subJobs += int(*policy.MinSubGroups)
						}
					}
				}
				perContainer := map[string]int{}
				for _, record := range action.trace.Repairs {
					perContainer[record.Container]++
				}
				for container, n := range perContainer {
					if n > subJobs {
						t.Errorf("%s seed %d, %s: %d retries in %s, %d SubJobs", name, seed, cfg.name, n, container, subJobs)
					}
				}
			}
		}
		tallies[i].elapsed = time.Since(started)
	}
	known := 0
	for _, seed := range seeds {
		if feasible[seed] {
			known++
		}
	}
	t.Logf("%s: %d scenarios, %d with a known legal placement", name, len(seeds), known)
	t.Log("| rule | scheduled | missed | Jobs that retried | retries started | most by one Job | most in one container | retries by Jobs that stayed pending | containers skipped by the pre-check | containers ended by the repeated-order check | containers ended by a blocked promoted SubJob | task attempts, all scenarios | task attempts of the Jobs that retried and stayed pending | vs draft ladder: lost | gained | placed differently | seconds |")
	t.Log("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for i, cfg := range configs {
		tl, ex := tallies[i], extras[i]
		t.Logf("| %s | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %d | %.1f |", cfg.name, tl.scheduled, tl.missed, tl.retried,
			tl.retries, tl.maxJob, tl.maxContainer, ex.retriesPending, ex.skipped, ex.dedupeStops, ex.pstopStops, tl.attempts, tl.attemptsPending,
			ex.lost, ex.gained, ex.moved, tl.elapsed.Seconds())
	}
}

func TestR8AnalystOracleMixed(t *testing.T) {
	gen := func(seed int64) *singleJobScenario {
		scenario := genSingleJobScenario(seed)
		mixSizes(scenario, seed)
		return scenario
	}
	feasible := map[int64]bool{}
	for seed := int64(1); seed <= 1200; seed++ {
		feasible[seed] = extractOracleProblem(gen(seed).tc).minTier() > 0
	}
	runR8Family(t, "mixed (R4), usable region on", seedRange(1200), true, gen, feasible, true)
}

func TestR8AnalystOracleContention(t *testing.T) {
	feasible := map[int64]bool{}
	for seed := int64(1); seed <= 1000; seed++ {
		feasible[seed] = extractOracleProblem(genContentionScenario(seed).tc).minTier() > 0
	}
	runR8Family(t, "SubGroup contention (R5)", seedRange(1000), false, genContentionScenario, feasible, true)
}

func r8Scale(t *testing.T, perturb bool) {
	scenarios := 120
	if v, err := strconv.Atoi(os.Getenv("VC_PROBE_T2_SCENARIOS")); err == nil {
		scenarios = v
	}
	for _, groups := range []int{2, 4, 8, 12} {
		var seeds []int64
		feasible := map[int64]bool{}
		for seed := int64(1); len(seeds) < scenarios && seed < int64(scenarios)*50; seed++ {
			if genScaleScenario(seed, groups, perturb) == nil {
				continue
			}
			seeds = append(seeds, seed)
			feasible[seed] = !perturb
		}
		kind := "planted legal placement"
		if perturb {
			kind = "planted placement removed, total capacity unchanged"
		}
		runR8Family(t, fmt.Sprintf("%d SubJobs (3 policies x %d), %s", 3*groups, groups, kind), seeds, false,
			func(seed int64) *singleJobScenario { return genScaleScenario(seed, groups, perturb) }, feasible, false)
	}
}

func TestR8AnalystScalePlanted(t *testing.T)   { r8Scale(t, false) }
func TestR8AnalystScalePerturbed(t *testing.T) { r8Scale(t, true) }
