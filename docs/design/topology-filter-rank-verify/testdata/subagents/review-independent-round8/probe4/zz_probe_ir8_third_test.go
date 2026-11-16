/*
Independent review, round 8, third pass (rule F). Needs probes/common,
history, prototype, prototype2, prototype2-ext, prototype3,
termination-common, termination-cases and the final round-8 prototype.

IR8G: the Job controller of Volcano writes the label volcano.sh/task-index
on every pod of a vcjob (pkg/controllers/job/job_controller_util.go:149 at
d423e427c); the SubGroup policy it creates lists only volcano.sh/partition-id
in matchLabelKeys (job_controller_actions.go:1206). The design compares "all
labels except the keys of matchLabelKeys". This probe takes the scenario of
T11 / K36 and labels the pods the way the controller does.
*/

package allocate

import (
	"fmt"
	"strconv"
	"testing"

	v1 "k8s.io/api/core/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// ir8gControllerLabels adds what createJobPod adds besides the task role:
// the index of the pod inside its task.
func ir8gControllerLabels(tc *uthelper.TestCommonStruct) *uthelper.TestCommonStruct {
	next := map[string]int{}
	for _, pod := range tc.Pods {
		role := pod.Labels["role"]
		if role == "" {
			continue // fillers
		}
		pod.Labels["volcano.sh/task-index"] = strconv.Itoa(next[role])
		next[role]++
	}
	return tc
}

func TestIR8GTaskIndexLabel(t *testing.T) {
	t.Logf("| narrow SubGroups | SubJobs | pods labelled like a vcjob | pods placed | retries started | promoted SubJobs at each retry | limit on the steps (D) |")
	t.Logf("|---|---|---|---|---|---|---|")
	for _, narrow := range []int{4, 8} {
		for _, labelled := range []bool{false, true} {
			tc := growthScenario(narrow)
			if labelled {
				ir8gControllerLabels(tc)
			}
			action := designAction(nil)
			res := rtRun(t, tc, action, nil)
			var sizes []int
			for _, record := range action.trace.Repairs {
				sizes = append(sizes, len(record.First))
			}
			limit := 0
			for _, end := range action.trace.RepairEnds {
				limit = max(limit, end.MaxSteps)
			}
			t.Logf("| %d | %d | %t | %d of %d | %d | %v | %d |", narrow, narrow+1, labelled, res.count("job-"), 2*(narrow+1), len(action.trace.Repairs), sizes, limit)
			if msg := checkRepairEnds(action.trace); msg != "" {
				t.Errorf("%s", msg)
			}
		}
	}
}

// ir8gSinglePolicy: one policy, k SubGroups of one pod (2 CPU), each limited
// to a rack; k racks of one node with 2 CPU; every pod has the same node
// selector, and the node of the last rack does not match it. No legal
// placement exists, the capacity gate and the counting condition (resources
// only) do not see that. All SubGroups are the same, so every order is the
// same order.
func ir8gSinglePolicy(k int) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, k, 1, "2", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack < k-1 {
			n.Labels["pool"] = "x"
		}
	})
	policies := []sgPolicy{{name: "p", cpu: 2, size: 1, groups: k, tier: 1, pinned: true}}
	pg := util.BuildPodGroup("job", "c1", "q1", int32(k), nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = append(pg.Spec.SubGroupPolicy, subGroupPolicySpec(policies[0]))
	next := -1
	pods := subGroupPods("job", policies, func() int { next++; return next })
	tc := &uthelper.TestCommonStruct{Name: fmt.Sprintf("single-policy-%d", k), PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

func TestIR8GSinglePolicyJob(t *testing.T) {
	t.Logf("| SubJobs (one policy, identical pods) | pods labelled like a vcjob | pods placed | retries started (Job-level dry-runs) | task attempts | limit on the steps (D) | how the containers ended |")
	t.Logf("|---|---|---|---|---|---|---|")
	for _, k := range []int{3, 12, 36} {
		for _, labelled := range []bool{false, true} {
			tc := ir8gSinglePolicy(k)
			if labelled {
				ir8gControllerLabels(tc)
			}
			action := designAction(nil)
			res := rtRun(t, tc, action, nil)
			limit := 0
			reasons := map[string]int{}
			for _, end := range action.trace.RepairEnds {
				limit = max(limit, end.MaxSteps)
				reasons[end.Reason]++
			}
			t.Logf("| %d | %t | %d of %d | %d | %d | %d | %v |", k, labelled, res.count("job-"), k, len(action.trace.Repairs), res.counters.prePredicate.Load(), limit, reasons)
			if msg := checkRepairEnds(action.trace); msg != "" {
				t.Errorf("%s", msg)
			}
		}
	}
}
