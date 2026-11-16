/*
Round-8 probe for issue 004 (upstream prototype only): hand-made scenarios in
which the retry of round 8 and the retry of round 6 (blocked SubJobs move to
the front, budget 4) differ. Needs probes/common, probes/history,
probes/prototype, probes/prototype2, probes/prototype2-ext, probes/prototype3,
probes/termination-common and the round-8 prototype patch.

T6:  a SubGroup whose only place is decided by a node selector. The design
     must schedule the Job; an order built from request sizes does not.
T9:  the example of the design document (two SubGroups of one policy, one of
     them pinned by a node selector). SubGroups of one policy whose pods
     differ are not interchangeable.
T10: an elastic Job whose retry fails without blocking any SubGroup.
T11: the promoted set grows several times before the retry succeeds.
T12: a retry that fails leaves the failure report of the normal search.
T13: SubGroups with node pools of their own: a promoted SubGroup is blocked
     again, moves to the front, and the next retry succeeds.
T14: a SubGroup confined by a pod label (anti-affinity of a running pod).
     SubGroups of one policy whose pods differ in a label that a selector
     reads are not interchangeable.
T15: a promoted SubGroup that is blocked again has to move in front of a
     promoted SubGroup with a narrower tier limit.
T16: pods labelled by the Job controller (an index per pod): labels nobody
     selects on are not compared, so the SubGroups of a policy stay
     interchangeable.

The pods of all scenarios carry the labels of the Job controller
(probes/termination-common).
*/

package allocate

import (
	"fmt"
	"reflect"
	"sort"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// keyBlindScenario is scenario B5 of subagents/behavior-regression-analysis-round8.md.
// Two racks of one node; 4 CPU are free in each, rack a is half used and
// ranks first. SubGroup 0 has two pods of 2 CPU that must share one rack; one
// of them is pinned to rack b by a node selector. SubGroup 1 has one pod of
// 3 CPU pinned to rack a. Legal placement: SubGroup 1 in rack a, SubGroup 0
// in rack b. SubGroup 0 is larger, but SubGroup 1 is the one with a single
// place: the node selector is invisible to a key built from requests. An
// order that puts the larger request first repeats the order that failed.
func keyBlindScenario(minMember int32) *uthelper.TestCommonStruct {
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
	pg := util.BuildPodGroup("job", "c1", "q1", minMember, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(2)}
	f1 := util.BuildPod("c1", "job-f1", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "flexible", "idx": "0"}, nil)
	f2 := util.BuildPod("c1", "job-f2", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "flexible", "idx": "0"}, map[string]string{"only": "b"})
	pinned := util.BuildPod("c1", "job-pinned", "", v1.PodPending, api.BuildResourceList("3", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "pinned", "idx": "1"}, map[string]string{"only": "a"})
	tc := &uthelper.TestCommonStruct{Name: "key-blind", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append([]*v1.Pod{f1, f2, pinned}, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

func TestProto8T6KeyBlindScenario(t *testing.T) {
	rules := []struct {
		name          string
		budget        int
		rule, key     string
		order         string
		designSwitchs bool
	}{
		{name: "no retry"},
		{name: "round 6: move to front, budget 4", budget: 4, order: "reserve"},
		{name: "the design", rule: "double", key: "limit-recent", designSwitchs: true},
		{name: "the design, larger request first inside the promoted set", rule: "double", designSwitchs: true},
		{name: "the design, blocked last goes first whatever the tier limit", rule: "double", key: "recent", designSwitchs: true},
	}
	t.Logf("| Job needs | rule | pods placed of 3 | retries started |")
	t.Logf("|---|---|---|---|")
	for _, minMember := range []int32{3, 2} {
		for _, r := range rules {
			on := map[bool]string{true: "1"}[r.designSwitchs]
			t.Setenv("VC_PROBE_REPAIR_DEDUP", on)
			t.Setenv("VC_PROBE_REPAIR_STOP", on)
			t.Setenv("VC_PROBE_REPAIR_PRECHECK", map[bool]string{true: "nodes"}[r.designSwitchs])
			action := modeRankedFit.action()
			action.repairBudget, action.repairOrder, action.repairRule, action.repairKey = r.budget, r.order, r.rule, r.key
			res := rtRun(t, keyBlindScenario(minMember), action, nil)
			t.Logf("| %d of 3 pods | %s | %d | %d |", minMember, r.name, res.count("job-"), len(action.trace.Repairs))
			if r.name == "the design" && res.count("job-") != 3 {
				t.Errorf("the design placed %d of 3 pods", res.count("job-"))
			}
			for _, record := range action.trace.Repairs {
				t.Logf("    %s", record)
			}
		}
	}
}

type caseRule struct {
	name   string
	action func() *Action
}

func caseRules() []caseRule {
	return []caseRule{
		{"no retry", func() *Action { return modeRankedFit.action() }},
		{"round 6: move to front, budget 4", func() *Action {
			action := modeRankedFit.action()
			action.repairBudget, action.repairOrder = 4, "reserve"
			return action
		}},
		{"the design", func() *Action { return designAction(nil) }},
		{"ladder, one SubJob at a time", func() *Action { return designAction(func(a *Action) { a.repairRule = "ladder" }) }},
		{"the design, a container ends as soon as a promoted SubJob is blocked again", func() *Action {
			return designAction(func(a *Action) { a.repairReblock = "end" })
		}},
		{"the design, a promoted SubJob blocked again moves only inside its tier limit", func() *Action {
			return designAction(func(a *Action) { a.repairReblock = "limit" })
		}},
	}
}

func logRetries(t *testing.T, action *Action) {
	for _, record := range action.trace.Repairs {
		t.Logf("    %s", record)
	}
	for _, end := range action.trace.RepairEnds {
		t.Logf("    ended: %s in %s after %d retries: %s; promoted %v", end.Job, end.Container, end.Retries, end.Reason, end.Promoted)
	}
	if msg := checkRepairEnds(action.trace); msg != "" && action.repairRule != "" {
		t.Errorf("%s", msg)
	}
}

// sameRoleContention is the contention example of probes/history
// (contentionScenario) with one difference: both pods carry the same task
// role, so that the node selector is the only thing that tells them apart.
func sameRoleContention() *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 2, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack == 0 {
			n.Labels["only"] = "a"
		}
	})
	fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 0)}, "3", "1Gi")
	pg := util.BuildPodGroup("job", "c1", "q1", 2, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(2)}
	flexible := util.BuildPod("c1", "job-flexible", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "w", "idx": "0"}, nil)
	pinned := util.BuildPod("c1", "job-pinned", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "w", "idx": "1"}, map[string]string{"only": "a"})
	tc := &uthelper.TestCommonStruct{Name: "contention-same-role", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append([]*v1.Pod{flexible, pinned}, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// T9: SubGroup X fits both racks, SubGroup Y only rack a; X is handled first
// and takes rack a. X and Y belong to one policy and have one pod each with
// the same request and the same task role; Y's pod carries a node selector.
// They are not interchangeable: the order [Y, X] is a different order and
// must be tried. The last rule shows what happens when they are taken for
// interchangeable: [Y, X] counts as tried and the Job stays pending.
func TestProto8T9ContentionExample(t *testing.T) {
	rules := append(caseRules(), caseRule{"the design, but interchangeable = same policy and same number of pending tasks", func() *Action {
		return designAction(func(a *Action) { a.repairClass = "count" })
	}})
	t.Logf("| rule | pods placed of 2 | retries started |")
	t.Logf("|---|---|---|")
	for _, rule := range rules {
		action := rule.action()
		res := rtRun(t, sameRoleContention(), action, nil)
		t.Logf("| %s | %d | %d |", rule.name, res.count("job-"), len(action.trace.Repairs))
		logRetries(t, action)
		if rule.name == "the design" {
			// One retry in rack b, where Y does not fit, one in the zone.
			if res.count("job-") != 2 || len(action.trace.Repairs) != 2 {
				t.Errorf("the design placed %d of 2 pods with %d retries, want 2 with 2", res.count("job-"), len(action.trace.Repairs))
			}
			if n := len(action.trace.RepairEnds); n == 0 || action.trace.RepairEnds[n-1].Reason != endSucceeded {
				t.Errorf("the design: the last container did not end with %q", endSucceeded)
			}
		}
	}
}

// elasticNothingBlocked is scenario IR8-2 of the independent review of round
// 8. minMember 2 of 3 pods, but the policy needs all three SubGroups. Rack a
// has 2 CPU free, rack b 4. SubGroup x needs 3 CPU in rack a and fits
// nowhere. When x goes first it is skipped (nothing was placed before it, so
// it does not count as blocked), y and z are placed, and the Job is still
// not ready: the retry fails and no SubGroup was blocked.
func elasticNothingBlocked() *uthelper.TestCommonStruct {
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
	tc := &uthelper.TestCommonStruct{Name: "elastic-nothing-blocked", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append(pods, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// T10: the fourth way a container ends.
func TestProto8T10ElasticEndsWhenNothingIsBlocked(t *testing.T) {
	action := designAction(nil)
	res := rtRun(t, elasticNothingBlocked(), action, nil)
	t.Logf("the design: pods placed %d of 3; retries started %d", res.count("job-"), len(action.trace.Repairs))
	logRetries(t, action)
	if res.count("job-") != 0 {
		t.Errorf("placed %d pods; SubGroup x fits nowhere and the policy needs three SubGroups", res.count("job-"))
	}
	nothingNew := 0
	for _, end := range action.trace.RepairEnds {
		if end.Reason == endNothingNew {
			nothingNew++
		}
	}
	if nothingNew == 0 {
		t.Errorf("no container ended with %q", endNothingNew)
	}
}

// growthScenario: one zone, narrow+2 racks of one node with room for two
// pods; the last two racks have room for one pod only. Policy "wide": one
// SubGroup of two pods that may span the zone. Policy "narrow": `narrow`
// SubGroups of two pods, each limited to a rack. The wide SubGroup is handled
// first and takes a whole rack, because the search tries the narrowest
// domains first. Legal placement: the narrow SubGroups take the racks with
// room for two, the wide SubGroup takes the two half-used racks. Every retry
// blocks one more narrow SubGroup (scenario A3 of the proposal analysis).
func growthScenario(narrow int) *uthelper.TestCommonStruct {
	racks := narrow + 2
	topo := buildProbeTopo(1, racks, 1, "2", "16Gi", nil)
	fillerPG, fillers := fillerPods([]string{nodeName(0, racks-2, 0), nodeName(0, racks-1, 0)}, "1", "1Gi")
	policies := []sgPolicy{{name: "wide", cpu: 1, size: 2, groups: 1, tier: 2}, {name: "narrow", cpu: 1, size: 2, groups: narrow, tier: 1}}
	pg := util.BuildPodGroup("job", "c1", "q1", int32(2*(narrow+1)), nil, schedulingv1.PodGroupInqueue)
	for _, policy := range policies {
		pg.Spec.SubGroupPolicy = append(pg.Spec.SubGroupPolicy, subGroupPolicySpec(policy))
	}
	next := -1
	pods := subGroupPods("job", policies, func() int { next++; return next })
	tc := &uthelper.TestCommonStruct{Name: fmt.Sprintf("growth-%d", narrow), PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append(pods, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// T11: the retries the design needs are 1 + ceil(log2(narrow)): the promoted
// members of the policy double. One SubJob at a time needs `narrow` retries;
// a budget of 4 is enough for 4 narrow SubGroups and not for 8.
func TestProto8T11GrowthBeforeSuccess(t *testing.T) {
	t.Logf("| narrow SubGroups | SubJobs | rule | pods placed | retries started | promoted SubJobs at each retry |")
	t.Logf("|---|---|---|---|---|---|")
	for _, narrow := range []int{4, 8} {
		for _, rule := range caseRules() {
			action := rule.action()
			res := rtRun(t, growthScenario(narrow), action, nil)
			pods := 2 * (narrow + 1)
			var sizes []int
			for _, record := range action.trace.Repairs {
				sizes = append(sizes, len(record.First))
			}
			t.Logf("| %d | %d | %s | %d of %d | %d | %v |", narrow, narrow+1, rule.name, res.count("job-"), pods, len(action.trace.Repairs), sizes)
			if rule.name != "the design" {
				continue
			}
			logRetries(t, action)
			want := map[int][]int{4: {1, 2, 4}, 8: {1, 2, 4, 8}}[narrow]
			if res.count("job-") != pods || !reflect.DeepEqual(sizes, want) {
				t.Errorf("%d narrow SubGroups: the design placed %d of %d pods, promoted %v; want all pods, promoted %v", narrow, res.count("job-"), pods, sizes, want)
			}
		}
	}
}

// T12: a Job that stays unschedulable shows the failure report of the normal
// search, whatever the retry did (the scenario of RT2), and a retry that
// succeeds leaves no placement of a failed dry-run on a SubJob without pods
// (the scenario of RT3).
func TestProto8T12RetryLeavesNoTrace(t *testing.T) {
	report := func(action *Action) (string, map[string]string, int) {
		res := rtRun(t, rtInfeasible(), action, nil)
		return shortFitError(res.fitError["c1/job"]), res.nodesFitErrors["c1/job"], res.count("job-")
	}
	baseError, baseTasks, _ := report(modeRankedFit.action())
	action := designAction(nil)
	fitError, tasks, placed := report(action)
	t.Logf("unschedulable Job, the design: placed %d/3; retries started %d", placed, len(action.trace.Repairs))
	logRetries(t, action)
	t.Logf("    fitError: %s", fitError)
	names := make([]string, 0, len(tasks))
	for name := range tasks {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		t.Logf("    task fit error: %s: %s", name, tasks[name])
	}
	if fitError != baseError || !reflect.DeepEqual(tasks, baseTasks) {
		t.Errorf("the failure report differs from the report without retry: %q vs %q", fitError, baseError)
	}

	action = designAction(nil)
	res := rtRun(t, rtElastic(), action, func(ssn *framework.Session) {
		for id, subJob := range ssn.Jobs["c1/job"].SubJobs {
			placed := 0
			for _, task := range subJob.Tasks {
				if task.NodeName != "" {
					placed++
				}
			}
			if placed == 0 && subJob.AllocatedHyperNode != "" {
				t.Errorf("%s has no pod but AllocatedHyperNode=%q", id, subJob.AllocatedHyperNode)
			}
		}
	})
	t.Logf("elastic Job, the design: placed %d/3 %v; retries started %d", res.count("job-"), res.placed, len(action.trace.Repairs))
	logRetries(t, action)
	if res.count("job-") != 3 {
		t.Errorf("elastic Job: placed %d/3; the optional pod fits rack b", res.count("job-"))
	}
}

// poolMoveScenario: one zone, three racks of one node; every rack has room
// for one pod of the Job (2 CPU). Rack 0 has 2 of 8 CPU free, rack 1 3 of
// 10, rack 2 3 of 6: with a pod of the Job, rack 0 is full, rack 1 at 90%,
// rack 2 at 83%, so a pod that may choose takes rack 0 first, then rack 1.
// Three policies with one
// SubGroup of one pod each, all limited to a rack: W may use every rack, X
// racks 0 and 1, Y only rack 0. Queue order W, X, Y.
//
//	normal search  [W X Y]  W r0, X r1, Y blocked
//	retry 1        [Y W X]  Y r0, W r1, X blocked
//	retry 2        [X Y W]  X r0, Y blocked again -> Y moves in front of X
//	retry 3        [Y X W]  Y r0, X r1, W r2
func poolMoveScenario() *uthelper.TestCommonStruct { return poolMoveScenarioWithTiers([3]int{1, 1, 1}) }

// poolMoveScenarioWithTiers: the tier limits of W, X, Y.
func poolMoveScenarioWithTiers(tiers [3]int) *uthelper.TestCommonStruct {
	free := []string{"8", "10", "6"}
	topo := buildProbeTopo(1, 3, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		alloc := api.BuildResourceList(free[rack], "16Gi", []api.ScalarResource{{Name: "pods", Value: "110"}}...)
		n.Status.Allocatable, n.Status.Capacity = alloc, alloc
		if rack <= 1 {
			n.Labels["pool-x"] = "y"
		}
		if rack == 0 {
			n.Labels["pool-y"] = "y"
		}
	})
	fillerPG := util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)
	var pods []*v1.Pod
	for rack, cpu := range []string{"6", "7", "3"} {
		pods = append(pods, util.BuildPod("c1", fmt.Sprintf("filler-%03d", rack), nodeName(0, rack, 0), v1.PodRunning, api.BuildResourceList(cpu, "1Gi"),
			"filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil))
	}
	pg := util.BuildPodGroup("job", "c1", "q1", 3, nil, schedulingv1.PodGroupInqueue)
	for i, spec := range []struct {
		name     string
		selector map[string]string
	}{{"w", nil}, {"x", map[string]string{"pool-x": "y"}}, {"y", map[string]string{"pool-y": "y"}}} {
		pg.Spec.SubGroupPolicy = append(pg.Spec.SubGroupPolicy, subGroupPolicySpec(sgPolicy{name: spec.name, size: 1, groups: 1, tier: tiers[i]}))
		pods = append(pods, util.BuildPod("c1", "job-"+spec.name, "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": spec.name, "role": spec.name, "idx": fmt.Sprint(i)}, spec.selector))
	}
	tc := &uthelper.TestCommonStruct{Name: "pool-move", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// T13: the scenario of K37.
func TestProto8T13NodePoolsMoveAfterBlockedAgain(t *testing.T) {
	t.Logf("| rule | pods placed of 3 | retries started |")
	t.Logf("|---|---|---|")
	for _, rule := range caseRules() {
		action := rule.action()
		res := rtRun(t, poolMoveScenario(), action, nil)
		t.Logf("| %s | %d | %d |", rule.name, res.count("job-"), len(action.trace.Repairs))
		logRetries(t, action)
		switch rule.name {
		case "the design":
			if res.count("job-") != 3 || len(action.trace.Repairs) != 3 {
				t.Errorf("the design placed %d of 3 pods with %d retries, want 3 with 3", res.count("job-"), len(action.trace.Repairs))
			}
		case "the design, a container ends as soon as a promoted SubJob is blocked again":
			if res.count("job-") != 0 {
				t.Errorf("without the move the Job is placed (%d pods): the scenario does not show the move", res.count("job-"))
			}
		}
	}
}

// labelScenario is scenario IR8E of the independent review of round 8. The
// contention example once more, but Y is confined to rack a by a label: a
// pod that already runs in rack b has a required anti-affinity against it.
// X and Y come from one policy; their pods have the same request and role,
// no node selector and no affinity of their own.
func labelScenario() *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 2, 1, "4", "16Gi", func(z, rack, n int, node *v1.Node) {
		node.Labels["kubernetes.io/hostname"] = nodeName(z, rack, n)
	})
	fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 0)}, "3", "1Gi")
	guard := util.BuildPod("c1", "filler-guard", nodeName(0, 1, 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"), "filler",
		map[string]string{"volcano.sh/task-spec": "filler"}, nil)
	guard.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{{
			LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "y"}},
			TopologyKey:   "kubernetes.io/hostname",
		}},
	}}
	pg := util.BuildPodGroup("job", "c1", "q1", 2, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(2)}
	x := util.BuildPod("c1", "job-x", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "w", "idx": "0"}, nil)
	y := util.BuildPod("c1", "job-y", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "w", "idx": "1", "tenant": "y"}, nil)
	tc := &uthelper.TestCommonStruct{Name: "label-decides", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append([]*v1.Pod{x, y, guard}, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// T14: a label that a selector of a pod in the session reads is part of what
// is compared.
func TestProto8T14LabelDecides(t *testing.T) {
	rules := append(caseRules()[:3], caseRule{"the design, but interchangeable = same policy and same number of pending tasks", func() *Action {
		return designAction(func(a *Action) { a.repairClass = "count" })
	}})
	t.Logf("| rule | pods placed of 2 | retries started |")
	t.Logf("|---|---|---|")
	for _, rule := range rules {
		action := rule.action()
		res := rtRun(t, labelScenario(), action, nil)
		t.Logf("| %s | %d | %d |", rule.name, res.count("job-"), len(action.trace.Repairs))
		logRetries(t, action)
		if rule.name == "the design" && res.count("job-") != 2 {
			t.Errorf("the design placed %d of 2 pods", res.count("job-"))
		}
	}
}

// T15: the scenario of T13 with different tier limits: X is limited to a
// rack, W and Y may span the zone (every SubGroup has one pod, so the limits
// change the order of the retry and nothing else).
//
//	normal search  [W X Y]  W r0, X r1, Y blocked
//	retry 1        [Y W X]  Y r0, W r1, X blocked
//	retry 2        [X Y W]  X (narrower limit) r0, Y blocked again
//	retry 3        [Y X W]  Y moved in front of X: Y r0, X r1, W r2
//
// A move that stays inside the tier limit of Y finds nobody to pass and ends.
func TestProto8T15MoveAcrossTierLimits(t *testing.T) {
	t.Logf("| rule | pods placed of 3 | retries started |")
	t.Logf("|---|---|---|")
	for _, rule := range caseRules() {
		action := rule.action()
		res := rtRun(t, poolMoveScenarioWithTiers([3]int{2, 1, 2}), action, nil)
		t.Logf("| %s | %d | %d |", rule.name, res.count("job-"), len(action.trace.Repairs))
		logRetries(t, action)
		switch rule.name {
		case "the design":
			if res.count("job-") != 3 || len(action.trace.Repairs) != 3 {
				t.Errorf("the design placed %d of 3 pods with %d retries, want 3 with 3", res.count("job-"), len(action.trace.Repairs))
			}
		case "the design, a promoted SubJob blocked again moves only inside its tier limit",
			"the design, a container ends as soon as a promoted SubJob is blocked again":
			if res.count("job-") != 0 {
				t.Errorf("%s: the Job is placed (%d pods): the scenario does not show the move across tier limits", rule.name, res.count("job-"))
			}
		}
	}
}

// singlePolicyScenario is scenario IR8G of the independent review of round 8:
// one policy, k SubGroups of one pod (2 CPU), each limited to a rack; k racks
// of one node with 2 CPU; every pod has the same node selector, and the node
// of the last rack does not match it. No legal placement exists; the capacity
// gate and the counting condition look at resources only and do not see
// that. All SubGroups are the same, so every order is the same order.
func singlePolicyScenario(k int) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, k, 1, "2", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack < k-1 {
			n.Labels["pool"] = "x"
		}
	})
	policy := sgPolicy{name: "p", cpu: 2, size: 1, groups: k, tier: 1, pinned: true}
	pg := util.BuildPodGroup("job", "c1", "q1", int32(k), nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = append(pg.Spec.SubGroupPolicy, subGroupPolicySpec(policy))
	next := -1
	pods := subGroupPods("job", []sgPolicy{policy}, func() int { next++; return next })
	tc := &uthelper.TestCommonStruct{Name: fmt.Sprintf("single-policy-%d", k), PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// T16: the Job controller writes an index label on every pod. The design
// compares the labels a selector of some pod in the session reads, so the
// SubGroups of a policy stay interchangeable: the promoted members double
// (the scenario of T11) and a Job with one class of SubGroups starts no retry.
// Comparing all labels except the keys of matchLabelKeys, as the pod
// signature of kube-scheduler would, puts every SubGroup in a class of its
// own.
func TestProto8T16ControllerLabels(t *testing.T) {
	type variant struct {
		name      string
		labelled  bool
		allLabels bool
	}
	variants := []variant{
		{"the design", true, false},
		{"the design, but all labels compared (without the keys of matchLabelKeys)", true, true},
		{"all labels compared, pods without the labels of the Job controller", false, true},
	}
	run := func(v variant, tc func() *uthelper.TestCommonStruct) (*probeResult, *Action) {
		saved := probePodHook
		defer func() { probePodHook = saved }()
		if !v.labelled {
			probePodHook = nil
		}
		action := designAction(func(a *Action) {
			if v.allLabels {
				a.repairLabels = "all"
			}
		})
		res := rtRun(t, tc(), action, nil)
		if msg := checkRepairEnds(action.trace); msg != "" {
			t.Errorf("%s: %s", v.name, msg)
		}
		return res, action
	}
	limit := func(action *Action) int {
		most := 0
		for _, end := range action.trace.RepairEnds {
			most = max(most, end.MaxSteps)
		}
		return most
	}

	t.Logf("| narrow SubGroups (scenario of T11) | rule | pods placed | retries started | promoted SubJobs at each retry | limit on the steps (D) |")
	t.Logf("|---|---|---|---|---|---|")
	for _, narrow := range []int{4, 8} {
		for _, v := range variants {
			res, action := run(v, func() *uthelper.TestCommonStruct { return growthScenario(narrow) })
			var sizes []int
			for _, record := range action.trace.Repairs {
				sizes = append(sizes, len(record.First))
			}
			t.Logf("| %d | %s | %d of %d | %d | %v | %d |", narrow, v.name, res.count("job-"), 2*(narrow+1), len(action.trace.Repairs), sizes, limit(action))
			doubling := map[int][]int{4: {1, 2, 4}, 8: {1, 2, 4, 8}}[narrow]
			switch {
			case v.labelled && !v.allLabels && !reflect.DeepEqual(sizes, doubling):
				t.Errorf("%d narrow SubGroups, %s: promoted %v, want %v", narrow, v.name, sizes, doubling)
			case v.labelled && v.allLabels && len(sizes) != narrow:
				t.Errorf("%d narrow SubGroups, %s: %d retries; with every SubGroup in a class of its own the promoted set grows by one, %d retries", narrow, v.name, len(sizes), narrow)
			case !v.labelled && !reflect.DeepEqual(sizes, doubling):
				t.Errorf("%d narrow SubGroups, %s: promoted %v, want %v", narrow, v.name, sizes, doubling)
			}
		}
	}

	t.Logf("| SubGroups (one policy, identical pods, no legal placement) | rule | pods placed | retries started | task attempts | limit on the steps (D) |")
	t.Logf("|---|---|---|---|---|---|")
	for _, k := range []int{3, 12, 36} {
		for _, v := range variants {
			res, action := run(v, func() *uthelper.TestCommonStruct { return singlePolicyScenario(k) })
			retries := len(action.trace.Repairs)
			t.Logf("| %d | %s | %d of %d | %d | %d | %d |", k, v.name, res.count("job-"), k, retries, res.counters.prePredicate.Load(), limit(action))
			if res.count("job-") != 0 {
				t.Errorf("%d SubGroups, %s: %d pods placed, the scenario has no legal placement", k, v.name, res.count("job-"))
			}
			switch {
			case v.labelled && v.allLabels && retries != k-1:
				t.Errorf("%d SubGroups, %s: %d retries, want %d", k, v.name, retries, k-1)
			case !(v.labelled && v.allLabels) && retries != 0:
				t.Errorf("%d SubGroups, %s: %d retries; all SubGroups are interchangeable, no order is new", k, v.name, retries)
			}
		}
	}

	// The keys that are compared. The pod that already runs in the scenario
	// of T14 gets more selectors; none of them matches a pod of the Job.
	tc := labelScenario()
	for _, pod := range tc.Pods {
		if pod.Name != "filler-guard" {
			continue
		}
		pod.Spec.Affinity.PodAffinity = &v1.PodAffinity{PreferredDuringSchedulingIgnoredDuringExecution: []v1.WeightedPodAffinityTerm{{
			Weight: 1,
			PodAffinityTerm: v1.PodAffinityTerm{
				LabelSelector:     &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: "app", Operator: metav1.LabelSelectorOpIn, Values: []string{"none"}}}},
				MatchLabelKeys:    []string{"rev"},
				MismatchLabelKeys: []string{"gen"},
				TopologyKey:       "kubernetes.io/hostname",
			},
		}}}
		pod.Spec.TopologySpreadConstraints = []v1.TopologySpreadConstraint{{
			MaxSkew: 1, TopologyKey: "kubernetes.io/hostname", WhenUnsatisfiable: v1.ScheduleAnyway,
			LabelSelector:  &metav1.LabelSelector{MatchLabels: map[string]string{"shard": "none"}},
			MatchLabelKeys: []string{"zone-rev"},
		}}
	}
	rtRun(t, tc, designAction(nil), func(ssn *framework.Session) {
		probe := &Action{session: ssn}
		keys := sets.List(probe.selectorLabelKeys())
		want := []string{"app", "gen", "rev", "shard", "tenant", "zone-rev"}
		t.Logf("label keys read by selectors in the session: %v", keys)
		if !reflect.DeepEqual(keys, want) {
			t.Errorf("label keys read by selectors: %v, want %v", keys, want)
		}
		shapes := map[string]map[string]string{}
		for _, job := range ssn.Jobs {
			for _, task := range job.Tasks {
				if task.Name != "job-x" && task.Name != "job-y" {
					continue
				}
				read, _ := taskShape(task, nil, probe.selectorLabelKeys(), false)
				none, _ := taskShape(task, nil, sets.New[string](), false)
				all, _ := taskShape(task, sets.New("idx"), nil, true)
				shapes[task.Name] = map[string]string{"read": read, "none": none, "all": all}
			}
		}
		x, y := shapes["job-x"], shapes["job-y"]
		if x == nil || y == nil {
			t.Fatalf("pods job-x and job-y not found")
		}
		if x["read"] == y["read"] {
			t.Errorf("X and Y differ in the label a running pod selects on; they compare equal")
		}
		if x["none"] != y["none"] {
			t.Errorf("X and Y differ only in labels; without any label compared they must be equal")
		}
		if x["all"] == y["all"] {
			t.Errorf("with all labels compared X and Y must differ")
		}
	})
}
