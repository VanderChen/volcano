package allocate

// Scratch test of the P9 implementer (task 015). Not part of the commits.
// It shows, at the starting commit 1a520955f and without any argument of the
// retry, that the Recorder keeps what a trial that was given up decided for a
// subJob, and applies it when the job is searched a second time in the session
// and that search ends in the same candidate HyperNode: the subJob is then
// recorded in a wider HyperNode than its tasks are in.

import (
	"fmt"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestP9RecorderStaleDecision(t *testing.T) {
	// One zone, two racks of one node with 4 CPUs; the first has 2 CPUs in use.
	tree := newRackTree([]int{2}, 1, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	occupants := searchTestOccupants(0, 0, []int{2})
	// SubGroups that must fit a zone and are placed with one pod: a has one pod, b has two. The job needs two pods.
	policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{"group"}, "hard", searchTestZoneTier, 1, 2)
	policy.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"policy": "worker"}}
	podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
		schedulingv1beta1.PodGroupInqueue, "", 0, []schedulingv1beta1.SubGroupPolicySpec{policy})
	pod := func(name, group string) *v1.Pod {
		return searchTestTask(name, "1", "worker", map[string]string{"policy": "worker", "group": group}, nil)
	}
	pods := append([]*v1.Pod{pod("a1", "0"), pod("b1", "1"), pod("b2", "1")}, occupants...)
	for _, keys := range [][]string{{conf.EnableDeterministicTieBreakKey}, {conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}} {
		ssn := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.execute(t, &searchCallbacks{}, keys...)
		job := ssn.Jobs[searchTestJobID()]
		fmt.Printf("STALE keys=%v placed=%v\n", keys, placedNodes(job))
		for id, subJob := range job.SubJobs {
			nodes := []string{}
			for _, task := range subJob.Tasks {
				nodes = append(nodes, task.Name+"="+task.NodeName)
			}
			fmt.Printf("STALE   subJob %s allocated to %q, tasks %v\n", id, subJob.AllocatedHyperNode, nodes)
		}
	}
}
