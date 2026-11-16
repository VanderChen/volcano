/*
Independent review, round 8 (issue 004): two spot checks on the upstream
prototype. Needs probes/common, history, prototype, prototype2,
prototype2-ext, prototype3, termination and the round-8 prototype patch.

IR8A: the hand-made scenario of README 4.5.4 / K34 as the text describes it
("SubGroup 0: two pods that must share a rack, one pinned to rack b; SubGroup
1: one pod pinned to rack a"). The probe T6 builds it with SubGroupSize=1, so
SubGroup 0 counts as placed after its first pod and comes back with the
second. Here SubGroup 0 needs both pods (SubGroupSize=2, own policy).

IR8B: failure-path cost per Job that stays pending under both rules (the
measure of behavior analysis C5), for the final design against "move to
front, budget 4", on the scale families of T2/T3.
*/

package allocate

import (
	"testing"

	v1 "k8s.io/api/core/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func ir8KeyBlind(strictSubGroup bool) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 2, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack == 0 {
			n.Labels["only"] = "a"
			alloc := api.BuildResourceList("8", "16Gi", []api.ScalarResource{{Name: "pods", Value: "110"}}...)
			n.Status.Allocatable, n.Status.Capacity = alloc, alloc
		} else {
			n.Labels["only"] = "b"
		}
	})
	fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 0)}, "4", "1Gi")
	pg := util.BuildPodGroup("job", "c1", "q1", 3, nil, schedulingv1.PodGroupInqueue)
	flexSize := 1
	if strictSubGroup {
		flexSize = 2
	}
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{
		subGroupPolicySpec(sgPolicy{name: "flex", size: flexSize, groups: 1, tier: 1}),
		subGroupPolicySpec(sgPolicy{name: "pin", size: 1, groups: 1, tier: 1}),
	}
	f1 := util.BuildPod("c1", "job-f1", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "flex", "role": "flex", "idx": "0"}, nil)
	f2 := util.BuildPod("c1", "job-f2", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "flex", "role": "flex", "idx": "0"}, map[string]string{"only": "b"})
	pinned := util.BuildPod("c1", "job-pinned", "", v1.PodPending, api.BuildResourceList("3", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "pin", "role": "pin", "idx": "1"}, map[string]string{"only": "a"})
	tc := &uthelper.TestCommonStruct{Name: "ir8-key-blind", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append([]*v1.Pod{f1, f2, pinned}, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

func TestIR8AKeyBlindAsDescribed(t *testing.T) {
	t.Logf("| SubGroup 0 needs | rule | pods placed of 3 | retries started |")
	t.Logf("|---|---|---|---|")
	for _, strict := range []bool{false, true} {
		for _, design := range []bool{false, true} {
			on := map[bool]string{true: "1"}[design]
			t.Setenv("VC_PROBE_REPAIR_DEDUP", on)
			t.Setenv("VC_PROBE_REPAIR_STOP", on)
			t.Setenv("VC_PROBE_REPAIR_PRECHECK", map[bool]string{true: "nodes"}[design])
			action := modeRankedFit.action()
			name := "no retry"
			if design {
				action.repairRule, action.repairKey = "double", "limit-recent"
				name = "the design"
			}
			res := rtRun(t, ir8KeyBlind(strict), action, nil)
			needs := map[bool]string{false: "1 of its 2 pods (SubGroupSize=1, as in T6)", true: "both pods (SubGroupSize=2, as the text reads)"}[strict]
			t.Logf("| %s | %s | %d | %d |", needs, name, res.count("job-"), len(action.trace.Repairs))
			for _, record := range action.trace.Repairs {
				t.Logf("    %s", record)
			}
		}
	}
}

func TestIR8BPendingCost(t *testing.T) {
	type cfg struct {
		name      string
		budget    int
		order     string
		rule, key string
	}
	cfgs := []cfg{
		{name: "no retry"},
		{name: "move to front, budget 4", budget: 4, order: "reserve"},
		{name: "the design", rule: "double", key: "limit-recent"},
	}
	t.Logf("| family | SubJobs | Jobs pending under both rules | task attempts: no retry | budget 4 | the design | design / budget 4 | design / no retry | worst Job, design / budget 4 | worst Job, design / no retry |")
	t.Logf("|---|---|---|---|---|---|---|---|---|---|")
	for _, perturb := range []bool{false, true} {
		for _, groups := range []int{2, 4, 8, 12} {
			var seeds []int64
			for seed := int64(1); len(seeds) < 120 && seed < 6000; seed++ {
				if genScaleScenario(seed, groups, perturb) != nil {
					seeds = append(seeds, seed)
				}
			}
			attempts := make([]map[int64]int64, len(cfgs))
			placed := make([]map[int64]bool, len(cfgs))
			for i, c := range cfgs {
				attempts[i], placed[i] = map[int64]int64{}, map[int64]bool{}
				for _, seed := range seeds {
					scenario := genScaleScenario(seed, groups, perturb)
					termConfig{rule: c.rule}.setenv(t)
					res, _ := runRound2(t, scenario.tc, modeRankedFit, round2{budget: c.budget}, func(a *Action) {
						a.repairOrder, a.repairRule, a.repairKey = c.order, c.rule, c.key
					}, nil)
					attempts[i][seed] = res.counters.prePredicate.Load()
					placed[i][seed] = len(jobPlacement(res)) == scenario.pods
				}
			}
			var n int
			var sum [3]int64
			worst4, worst0 := 0.0, 0.0
			for _, seed := range seeds {
				if placed[1][seed] || placed[2][seed] {
					continue
				}
				n++
				for i := range cfgs {
					sum[i] += attempts[i][seed]
				}
				if attempts[1][seed] > 0 {
					worst4 = max(worst4, float64(attempts[2][seed])/float64(attempts[1][seed]))
				}
				if attempts[0][seed] > 0 {
					worst0 = max(worst0, float64(attempts[2][seed])/float64(attempts[0][seed]))
				}
			}
			family := map[bool]string{false: "planted placement", true: "planted placement removed"}[perturb]
			t.Logf("| %s | %d | %d | %d | %d | %d | %.2f | %.2f | %.2f | %.2f |", family, 3*groups, n, sum[0], sum[1], sum[2],
				float64(sum[2])/float64(max(sum[1], 1)), float64(sum[2])/float64(max(sum[0], 1)), worst4, worst0)
		}
	}
}

// IR8C: an elastic Job (minMember < pods) whose retry fails without blocking
// any SubJob: the SubJob moved to the front finds no place in the empty
// container, the others are placed, the Job is still not ready (the policy
// needs all three SubGroups). README 4.5.1 lists three ways a container ends
// (success; a promoted SubJob is blocked again; the front SubJob does not fit
// - strict gangs only). None of them applies here.
func TestIR8CElasticRetryEndsWithNothingBlocked(t *testing.T) {
	topo := buildProbeTopo(1, 2, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		n.Labels["only"] = map[int]string{0: "a", 1: "b"}[rack]
	})
	fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 0)}, "2", "1Gi")
	pg := util.BuildPodGroup("job", "c1", "q1", 2, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(3)}
	pod := func(name, idx, cpu string, selector map[string]string) *v1.Pod {
		return util.BuildPod("c1", name, "", v1.PodPending, api.BuildResourceList(cpu, "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": "w", "idx": idx}, selector)
	}
	pods := []*v1.Pod{pod("job-y", "0", "1", nil), pod("job-z", "1", "1", nil), pod("job-x", "2", "3", map[string]string{"only": "a"})}
	tc := &uthelper.TestCommonStruct{Name: "ir8-elastic", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append(pods, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	t.Setenv("VC_PROBE_REPAIR_DEDUP", "1")
	t.Setenv("VC_PROBE_REPAIR_STOP", "1")
	t.Setenv("VC_PROBE_REPAIR_PRECHECK", "nodes")
	action := modeRankedFit.action()
	action.repairRule, action.repairKey = "double", "limit-recent"
	res := rtRun(t, tc, action, nil)
	t.Logf("pods placed: %d of 3; retries started: %d", res.count("job-"), len(action.trace.Repairs))
	for _, record := range action.trace.Repairs {
		t.Logf("    %s (blocked in this retry: %d)", record, len(record.Blocked))
	}
}

// IR8D: the example of README 2.3 / 4.5.1 / K4 (SubGroup X fits both racks,
// SubGroup Y only rack a; X goes first and takes a) with the final retry.
// probes/history builds it with ONE SubGroup policy: X and Y differ only in
// the node selector of their pod. The prototype's class of interchangeable
// SubJobs is "same policy, same number of pending tasks".
func TestIR8DContentionExampleWithTheDesign(t *testing.T) {
	type cfg struct {
		name                      string
		budget                    int
		order, rule, key          string
		dedup, stop, precheck     bool
	}
	cfgs := []cfg{
		{name: "no retry"},
		{name: "move to front, budget 4", budget: 4, order: "reserve"},
		{name: "the design (double, limit-recent, dedup, stop, counting)", rule: "double", key: "limit-recent", dedup: true, stop: true, precheck: true},
		{name: "the design, every order tried (no dedup)", rule: "double", key: "limit-recent", stop: true, precheck: true},
		{name: "the design without the counting condition", rule: "double", key: "limit-recent", dedup: true, stop: true},
	}
	t.Logf("| rule | pods placed of 2 | retries started | containers the counting condition rules out |")
	t.Logf("|---|---|---|---|")
	for _, c := range cfgs {
		t.Setenv("VC_PROBE_REPAIR_DEDUP", map[bool]string{true: "1"}[c.dedup])
		t.Setenv("VC_PROBE_REPAIR_STOP", map[bool]string{true: "1"}[c.stop])
		t.Setenv("VC_PROBE_REPAIR_PRECHECK", map[bool]string{true: "nodes"}[c.precheck])
		res, action := runRound2(t, contentionScenario(true), modeRankedFit, round2{budget: c.budget}, func(a *Action) {
			a.repairOrder, a.repairRule, a.repairKey = c.order, c.rule, c.key
		}, nil)
		t.Logf("| %s | %d | %d | %d |", c.name, res.count("job-"), len(action.trace.Repairs), len(action.trace.RepairSkips))
		for _, record := range action.trace.Repairs {
			t.Logf("    %s", record)
		}
		for _, skip := range action.trace.RepairSkips {
			t.Logf("    skipped: %s", skip)
		}
	}
}
