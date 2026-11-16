/*
Round-8 probe for issue 004 (upstream prototype only): Theorem 5' of
THEORY.md on the real scheduler. On the homogeneous class (one task shape, one
SubGroup size, SubGroups with different tier limits) the retry of round 8 must
schedule every Job that has a legal placement, from any SubGroup order, and a
container is retried at most once per SubGroup. The counting condition, "a
promoted SubJob blocked again ends the container" and "interchangeable orders
tried once" are on: on this class none of them may cost a placement.
Needs probes/common, probes/history, probes/prototype, probes/prototype2,
probes/prototype2-ext, probes/theory, probes/termination-common and the
round-8 prototype patch.
*/

package allocate

import (
	"testing"
)

func TestProto8T5HomogeneousClass(t *testing.T)     { terminationExactness(t, 2000, false) }
func TestProto8T5HomogeneousClassHard(t *testing.T) { terminationExactness(t, 2000, true) }

func terminationExactness(t *testing.T, scenarios int64, hard bool) {
	type config struct {
		name   string
		r      round2
		rule   string
		order  string
		exact  bool // assert: scheduled iff the oracle finds a placement
		budget bool // the retry has a configured budget
	}
	var configs []config
	for _, order := range []string{"wide", "random"} {
		configs = append(configs,
			config{name: order + " order, no retry", r: round2{scope: true}, order: order},
			config{name: order + " order, round 6: move to front, budget 4", r: round2{scope: true, budget: 4}, order: order, budget: true},
			config{name: order + " order, the design (Thm 5')", r: round2{scope: true}, rule: "double", order: order, exact: true},
			config{name: order + " order, ladder, one SubJob at a time (Thm 5')", r: round2{scope: true}, rule: "ladder", order: order, exact: true},
			config{name: order + " order, ladder, whole policy at once (Thm 5')", r: round2{scope: true}, rule: "class", order: order, exact: true},
		)
	}
	// needed: Jobs with a legal placement that were scheduled by a retry.
	type tally struct{ scheduled, missed, retries, mostJob, mostContainer, needed int }
	tallies := make([]tally, len(configs))
	feasible := 0
	for seed := int64(1); seed <= scenarios; seed++ {
		best := extractOracleProblem(genHomogeneousScenario(seed, "narrow", hard).tc).minTier()
		if best > 0 {
			feasible++
		}
		for i, cfg := range configs {
			scenario := genHomogeneousScenario(seed, cfg.order, hard)
			// The three other rules of the design are on for every ladder.
			on := cfg.rule != ""
			t.Setenv("VC_PROBE_REPAIR_DEDUP", map[bool]string{true: "1"}[on])
			t.Setenv("VC_PROBE_REPAIR_STOP", map[bool]string{true: "1"}[on])
			t.Setenv("VC_PROBE_REPAIR_PRECHECK", map[bool]string{true: "nodes"}[on])
			res, action := runRound2(t, scenario.tc, modeRankedFit, cfg.r, func(a *Action) {
				a.repairRule = cfg.rule
				if on {
					// Order inside the promoted set, as in the design: narrower
					// tier limit first, then the SubJobs blocked last.
					a.repairKey = "limit-recent"
				}
				if cfg.budget {
					a.repairOrder = "reserve"
				}
			}, nil)
			placement := jobPlacement(res)
			if msg := illegalPlacement(scenario.tc, placement); msg != "" {
				t.Errorf("seed %d %s: illegal placement: %s (%s)", seed, cfg.name, msg, scenario.summary)
			}
			subJobs, doubling := 0, 0
			for _, pg := range scenario.tc.PodGroups {
				if pg.Name == "job" {
					for _, policy := range pg.Spec.SubGroupPolicy {
						groups := int(*policy.MinSubGroups)
						subJobs += groups
						doubling++
						for n := 1; n < groups; n *= 2 {
							doubling++
						}
					}
				}
			}
			// On this class the SubJobs with one tier limit do not differ, so
			// a promoted SubJob never moves and the doubling bound holds.
			if cfg.rule == "double" {
				subJobs = min(subJobs, doubling)
			}
			tl := &tallies[i]
			tl.retries += len(action.trace.Repairs)
			tl.mostJob = max(tl.mostJob, len(action.trace.Repairs))
			perContainer := map[string]int{}
			for _, record := range action.trace.Repairs {
				perContainer[record.Container]++
				tl.mostContainer = max(tl.mostContainer, perContainer[record.Container])
			}
			if cfg.rule != "" {
				for container, n := range perContainer {
					if n > subJobs {
						t.Errorf("seed %d %s: %d retries in %s, the bound is %d", seed, cfg.name, n, container, subJobs)
					}
				}
				if msg := checkRepairEnds(action.trace); msg != "" {
					t.Errorf("seed %d %s: %s", seed, cfg.name, msg)
				}
				// Jobs with a legal placement that needed the retry.
				if best > 0 && len(placement) > 0 {
					for _, end := range action.trace.RepairEnds {
						if end.Reason == endSucceeded {
							tl.needed++
						}
					}
				}
			}
			switch {
			case len(placement) > 0 && best == 0:
				t.Errorf("seed %d %s: scheduled although the oracle finds no legal placement (%s)", seed, cfg.name, scenario.summary)
			case len(placement) > 0:
				tl.scheduled++
			case best > 0:
				tl.missed++
				if cfg.exact {
					t.Errorf("seed %d %s: a legal placement exists but the Job is not scheduled (%s): %s", seed, cfg.name, scenario.summary,
						shortFitError(res.fitError["c1/job"]))
				}
			}
		}
	}
	t.Logf("%d scenarios of the homogeneous class (hard family: %t); oracle: %d have a legal placement", scenarios, hard, feasible)
	t.Logf("| configuration | scheduled | missed | retries started | most by one Job | most by one Job in one container | Jobs scheduled by a retry |")
	t.Logf("|---|---|---|---|---|---|---|")
	for i, cfg := range configs {
		tl := tallies[i]
		t.Logf("| %s | %d | %d | %d | %d | %d | %d |", cfg.name, tl.scheduled, tl.missed, tl.retries, tl.mostJob, tl.mostContainer, tl.needed)
	}
}
