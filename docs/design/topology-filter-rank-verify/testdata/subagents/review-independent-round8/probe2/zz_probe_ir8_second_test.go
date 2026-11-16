/*
Independent review, round 8, second pass (after the rule was revised).
Needs probes/common, history, prototype, prototype2, prototype2-ext,
prototype3, termination-common and the final round-8 prototype patch.

IR8E: the example of README 2.3 (T9) once more, but SubGroup Y is confined to
rack a by something the list of compared fields does not contain: a pod that
already runs in rack b carries a required pod anti-affinity against Y's label.
X and Y come from one policy; their pods have the same request, no node
selector, no affinity of their own. kube-scheduler's pod signature contains
the pod labels for exactly this reason (InterPodAffinity.SignPod).
*/

package allocate

import (
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func ir8LabelScenario() *uthelper.TestCommonStruct {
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
	size, minGroups, tier := int32(1), int32(2), 1
	pg := util.BuildPodGroup("job", "c1", "q1", 2, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{{
		Name: "worker", MatchLabelKeys: []string{"idx"}, SubGroupSize: &size, MinSubGroups: &minGroups,
		NetworkTopology: &schedulingv1.NetworkTopologySpec{Mode: schedulingv1.HardNetworkTopologyMode, HighestTierAllowed: &tier},
	}}
	x := util.BuildPod("c1", "job-x", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "w", "idx": "0"}, nil)
	y := util.BuildPod("c1", "job-y", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "w", "idx": "1", "tenant": "y"}, nil)
	tc := &uthelper.TestCommonStruct{Name: "ir8-label", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append([]*v1.Pod{x, y, guard}, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

func TestIR8ELabelDecidesWhereASubGroupFits(t *testing.T) {
	rules := []struct {
		name   string
		action func() *Action
	}{
		{"no retry", func() *Action { return modeRankedFit.action() }},
		{"round 6: move to front, budget 4", func() *Action {
			action := modeRankedFit.action()
			action.repairBudget, action.repairOrder = 4, "reserve"
			return action
		}},
		{"the design", func() *Action { return designAction(nil) }},
		{"the design, every SubJob a class of its own", func() *Action { return designAction(func(a *Action) { a.repairClass = "uid" }) }},
		{"the design, every order tried (no 'tried once')", func() *Action { return designAction(func(a *Action) { a.repairDedup = false }) }},
	}
	t.Logf("| rule | pods placed of 2 | where | retries started |")
	t.Logf("|---|---|---|---|")
	for _, rule := range rules {
		action := rule.action()
		res := rtRun(t, ir8LabelScenario(), action, nil)
		t.Logf("| %s | %d | x:%s y:%s | %d |", rule.name, res.count("job-"), res.placed["job-x"], res.placed["job-y"], len(action.trace.Repairs))
		for _, record := range action.trace.Repairs {
			t.Logf("    %s", record)
		}
		for _, end := range action.trace.RepairEnds {
			t.Logf("    ended: %s in %s after %d retries: %s; promoted %v; limit on the steps %d", end.Job, end.Container, end.Retries, end.Reason, end.Promoted, end.MaxSteps)
		}
	}
}
