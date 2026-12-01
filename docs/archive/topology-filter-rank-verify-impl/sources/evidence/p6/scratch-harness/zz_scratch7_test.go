package allocate

import (
	"fmt"
	"math"
	"testing"

	v1 "k8s.io/api/core/v1"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestScratchLeftover(t *testing.T) {
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	type sc struct {
		name      string
		build     func() searchFixture
		callbacks func() *searchCallbacks
	}
	scenarios := []sc{
		{name: "L1: elastic: group-0 fails after placing a task, group-1 placed", build: func() searchFixture {
			tree := newRackTree([]int{2}, 2, nodeResources)
			policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, 2, 1)
			podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
			var pods []*v1.Pod
			for g, cpu := range []string{"6", "1"} {
				for i := 0; i < 2; i++ {
					pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d-task-%d", searchTestJob, g, i), "", v1.PodPending,
						api.BuildResourceList(cpu, "1Gi"), searchTestJob, map[string]string{searchTestRoleLabel: fmt.Sprintf("worker-%d", g)}, nil))
				}
			}
			// every rack: node 0 has 6 free, node 1 has 5 free: rack free 11 < 12 -> filtered. make 3 nodes? use: node0 free 8, node1 free 4 -> total 12 ok
			pods = append(pods, searchTestOccupants(0, 0, []int{0, 4})...)
			pods = append(pods, searchTestOccupants(0, 1, []int{1, 4})...)
			return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
		}},
		{name: "N1: the only rack scores -Inf", callbacks: func() *searchCallbacks {
			return &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 0): math.Inf(-1)}}
		}, build: func() searchFixture {
			tree := newRackTree([]int{1}, 2, nodeResources)
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("1", "1Gi"))
			return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
		}},
	}
	for _, s := range scenarios {
		for _, keys := range [][]string{{}, {conf.EnableHyperNodeRankVerifyKey}, {conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}} {
			callbacks := &searchCallbacks{}
			if s.callbacks != nil {
				callbacks = s.callbacks()
			}
			ssn := s.build().execute(t, callbacks, append([]string{conf.EnableDeterministicTieBreakKey}, keys...)...)
			t.Logf("%s keys=%d counts=%+v\n%s", s.name, len(keys), callbacks.counts(), describeSearchResult(ssn))
		}
	}
}
