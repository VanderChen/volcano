/*
Round-8 probes for issue 004 on the dev-1.14 test bed (the only code with the
SubGroup affinity and anti-affinity API). Needs probes/common, probes/history,
probes/nomination, probes/prototype, probes/prototype2,
probes/relations-dev114 and the round-8 prototype patch.

RL11: the single search of RL9 with the retry of round 8, which has no
configured budget. The rules and switches are those of
probes/termination/zz_probe_termination_test.go. The design: the promoted set
grows by doubling per policy and is ordered by tier limit, then by which
SubJobs were blocked last; a container is not retried when the counting
condition fails; it is finished when a promoted SubJob is blocked again;
interchangeable orders are dry-run once.
*/

package allocate

import (
	"fmt"
	"testing"
)

func TestRelRL11TerminationMixed(t *testing.T) {
	relTermination(t, "mixed required terms", 1200, genRelScenario)
}

func TestRelRL11TerminationSpanning(t *testing.T) {
	relTermination(t, "anti-affinity with a SubGroup that may span racks", 600, genSpanScenario)
}

func relTermination(t *testing.T, family string, scenarios int64, gen func(int64) relSpec) {
	// The pods carry the labels of the Job controller (an index per pod).
	probePodHook = probeLabelLikeJobController
	defer func() { probePodHook = nil }()
	type run struct {
		name string
		cfg  relConfig
		rule string
		// The three rules of the design that a row can switch off.
		every, goOn, noCount bool
		// bySize: inside the promoted set the larger request goes first
		// instead of the SubJobs blocked last.
		bySize bool
		// endOnReblock: a container ends as soon as a promoted SubJob is
		// blocked again (in the design it may move to the front of the
		// promoted SubJobs with its tier limit).
		endOnReblock bool
		// kSteps: a container ends after as many steps as the Job has
		// SubJobs (in the design: as many as the promoted set needs at most
		// to take in every SubJob).
		kSteps bool
		// insideLimit: a promoted SubJob that is blocked again moves only in
		// front of the promoted SubJobs with its own tier limit.
		insideLimit bool
	}
	single := func(relations bool, reuse, budget int) relConfig {
		return relConfig{"", modeRankedFit, round2{budget: budget}, relations, reuse, false}
	}
	const (
		iNoRetry = iota
		iBudget4
		iBudget16
		iLadder
	)
	runs := []run{
		iNoRetry:  {name: "peer exclusion set + affinity group as one unit + reuse among ties, no retry", cfg: single(true, 1, 0)},
		iBudget4:  {name: "+ move to front, budget 4 (round 7)", cfg: single(true, 1, 4)},
		iBudget16: {name: "+ move to front, budget 16", cfg: single(true, 1, 16)},
		iLadder:   {name: "+ the retry of round 8 (the design)", cfg: single(true, 1, 0), rule: "double"},
		{name: "the design without the counting condition", cfg: single(true, 1, 0), rule: "double", noCount: true},
		{name: "the design, a container ends as soon as a promoted SubJob is blocked again", cfg: single(true, 1, 0), rule: "double", endOnReblock: true},
		{name: "the design, a container ends after as many steps as the Job has SubJobs", cfg: single(true, 1, 0), rule: "double", kSteps: true},
		{name: "the design, a promoted SubJob blocked again moves only inside its tier limit", cfg: single(true, 1, 0), rule: "double", insideLimit: true},
		{name: "the design, a promoted SubJob that is blocked again and cannot move does not end the container", cfg: single(true, 1, 0), rule: "double", goOn: true},
		{name: "the design, every order tried", cfg: single(true, 1, 0), rule: "double", every: true},
		{name: "ladder, one SubJob at a time", cfg: single(true, 1, 0), rule: "ladder"},
		{name: "ladder, whole policy at once", cfg: single(true, 1, 0), rule: "class"},
		{name: "one sorted retry", cfg: single(true, 1, 0), rule: "sorted"},
		{name: "the design, larger request first inside the promoted set", cfg: single(true, 1, 0), rule: "double", bySize: true},
		{name: "the design without the reuse key", cfg: single(true, 0, 0), rule: "double"},
		{name: "each SubGroup kept inside one domain of the term's tier, one by one + the retry of round 8", cfg: single(false, 0, 0), rule: "double"},
	}
	type tally struct {
		scheduled, missed    int
		retried, recovered   int
		started, skipped     int
		maxJob, maxContainer int
		worst                string
		attemptsFeasible     int64
		attemptsInfeasible   int64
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
		subJobs, doubling := 0, 0
		for _, policy := range spec.policies {
			subJobs += policy.groups
			// One step for the first SubJobs of a policy, then its promoted
			// SubJobs at least double.
			doubling++
			for n := 1; n < policy.groups; n *= 2 {
				doubling++
			}
		}
		for i, r := range runs {
			on := r.rule != ""
			t.Setenv("VC_PROBE_REPAIR_RULE", r.rule)
			t.Setenv("VC_PROBE_REPAIR_KEY", map[bool]string{true: "limit-recent"}[on && !r.bySize])
			t.Setenv("VC_PROBE_REPAIR_DEDUP", map[bool]string{true: "1"}[on && !r.every])
			t.Setenv("VC_PROBE_REPAIR_STOP", map[bool]string{true: "1"}[on && !r.goOn])
			t.Setenv("VC_PROBE_REPAIR_PRECHECK", map[bool]string{true: "nodes"}[on && !r.noCount])
			reblock := map[bool]string{true: "end"}[r.endOnReblock]
			if r.insideLimit {
				reblock = "limit"
			}
			t.Setenv("VC_PROBE_REPAIR_REBLOCK", reblock)
			t.Setenv("VC_PROBE_REPAIR_STEPS", map[bool]string{true: "subjobs"}[r.kSteps])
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
			tl.skipped += len(action.trace.RepairSkips)
			if started > 0 {
				tl.retried++
				if scheduled {
					tl.recovered++
				}
			}
			if started > tl.maxJob {
				tl.maxJob, tl.worst = started, fmt.Sprintf("seed %d", seed)
			}
			perContainer := map[string]int{}
			for _, record := range action.trace.Repairs {
				perContainer[record.Container]++
			}
			ended := map[string]bool{}
			for _, end := range action.trace.RepairEnds {
				if ended[end.Container] {
					t.Errorf("seed %d %s: %s ended twice", seed, r.name, end.Container)
				}
				ended[end.Container] = true
				if end.MaxSteps > 0 && end.Retries > end.MaxSteps {
					t.Errorf("seed %d %s: %d retries in %s, the limit on the steps is %d", seed, r.name, end.Retries, end.Container, end.MaxSteps)
				}
				if end.Retries != perContainer[end.Container] {
					t.Errorf("seed %d %s: %s ended after %d retries, %d were started", seed, r.name, end.Container, end.Retries, perContainer[end.Container])
				}
			}
			for container, n := range perContainer {
				if r.rule != "" && !ended[container] {
					t.Errorf("seed %d %s: %s was retried but never ended", seed, r.name, container)
				}
				tl.maxContainer = max(tl.maxContainer, n)
				bound := -1
				switch r.rule {
				case "ladder", "double", "class":
					// At most as many steps in a container as SubJobs.
					bound = subJobs
				case "sorted":
					bound = 1
				}
				if r.rule == "double" && !r.kSteps {
					// The SubGroups of a policy are interchangeable here.
					bound = min(doubling, subJobs)
				}
				if bound >= 0 && n > bound {
					t.Errorf("seed %d %s: %d retries in %s, bound %d", seed, r.name, n, container, bound)
				}
			}
			if r.rule == "" && started > r.cfg.r.budget {
				t.Errorf("seed %d %s: the Job started %d retries in one cycle, the budget is %d", seed, r.name, started, r.cfg.r.budget)
			}
			if r.rule != "" && len(action.trace.RepairBudgetExhausted) > 0 {
				t.Errorf("seed %d %s: reported an unfinished search", seed, r.name)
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
	t.Logf("| configuration | scheduled | missed | of the missed: scheduled with budget 16 | Jobs that started a retry | of them scheduled | retries started | most by one Job | most by one Job in one container | containers the counting condition rules out | task attempts, scenarios with a legal placement | task attempts, scenarios without |")
	t.Logf("|---|---|---|---|---|---|---|---|---|---|---|---|")
	for i, r := range runs {
		tl := tallies[i]
		found16 := 0
		for seed := range missed[i] {
			if !missed[iBudget16][seed] {
				found16++
			}
		}
		t.Logf("| %s | %d | %d | %d | %d | %d | %d | %d (%s) | %d | %d | %d | %d |", r.name, tl.scheduled, tl.missed, found16,
			tl.retried, tl.recovered, tl.started, tl.maxJob, tl.worst, tl.maxContainer, tl.skipped, tl.attemptsFeasible, tl.attemptsInfeasible)
	}
	for seed := int64(1); seed <= scenarios; seed++ {
		switch {
		case missed[iLadder][seed] && !missed[iBudget4][seed]:
			t.Logf("missed by the design, scheduled with budget 4: seed %d: %s", seed, specs[seed])
		case !missed[iLadder][seed] && missed[iBudget4][seed]:
			t.Logf("scheduled by the design, missed with budget 4: seed %d: %s", seed, specs[seed])
		}
	}
	listed := 0
	for seed := int64(1); seed <= scenarios && listed < 16; seed++ {
		if missed[iLadder][seed] {
			listed++
			kind := "still missed with budget 16"
			if !missed[iBudget16][seed] {
				kind = "scheduled with budget 16"
			}
			t.Logf("missed by the design, %s: seed %d: %s", kind, seed, specs[seed])
		}
	}
}

// RL12: the hand-made scenarios of RL1 with the retry of round 8.
func TestRelRL12HandScenariosWithLadder(t *testing.T) {
	probePodHook = probeLabelLikeJobController
	defer func() { probePodHook = nil }()
	single := func(relations bool, reuse int) relConfig {
		return relConfig{"", modeRankedFit, round2{}, relations, reuse, false}
	}
	configs := []struct {
		name  string
		cfg   relConfig
		retry bool
	}{
		{"one by one", single(false, 0), false},
		{"one by one + retry", single(false, 0), true},
		{"peer exclusion set + affinity group as one unit", single(true, 0), false},
		{"+ reuse among ties + retry (the design)", single(true, 1), true},
	}
	header, rule := "| scenario | legal placement exists |", "|---|---|"
	for _, c := range configs {
		header += " " + c.name + " |"
		rule += "---|"
	}
	t.Log(header)
	t.Log(rule)
	for _, spec := range relScenarios() {
		row := fmt.Sprintf("| %s | %t |", spec.name, spec.feasible)
		for _, c := range configs {
			on := map[bool]string{true: "1"}[c.retry]
			t.Setenv("VC_PROBE_REPAIR_RULE", map[bool]string{true: "double"}[c.retry])
			t.Setenv("VC_PROBE_REPAIR_KEY", map[bool]string{true: "limit-recent"}[c.retry])
			t.Setenv("VC_PROBE_REPAIR_DEDUP", on)
			t.Setenv("VC_PROBE_REPAIR_STOP", on)
			t.Setenv("VC_PROBE_REPAIR_PRECHECK", map[bool]string{true: "nodes"}[c.retry])
			tc := buildRelScenario(spec)
			res, action, _ := runRel6(t, tc, c.cfg, rel6Options{})
			placement := jobPlacement(res)
			relCheck(t, spec.name+" / "+c.name, spec, tc, placement)
			if !spec.feasible && len(placement) > 0 {
				t.Errorf("%s / %s: placed %d pods although no legal placement exists", spec.name, c.name, len(placement))
			}
			if !c.retry && len(action.trace.Repairs) > 0 {
				t.Errorf("%s / %s: %d retries in a configuration without retry", spec.name, c.name, len(action.trace.Repairs))
			}
			row += fmt.Sprintf(" %d/%d |", len(placement), relPods(spec))
		}
		t.Log(row)
	}
}
