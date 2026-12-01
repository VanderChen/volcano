package allocate

import (
	"testing"

	v1 "k8s.io/api/core/v1"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
)

func TestScratchFailing(t *testing.T) {
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	type sc struct {
		name  string
		build func() searchFixture
	}
	job := func(minRes bool) (*schedulingv1beta1.PodGroup, []*v1.Pod) {
		podGroup, pods := searchTestSubGroupJob(2, 2, api.BuildResourceList("6", "1Gi"))
		if minRes {
			m := api.BuildResourceList("24", "4Gi")
			podGroup.Spec.MinResources = &m
		}
		return podGroup, pods
	}
	_ = job
	scenarios := []sc{
		{name: "F1", build: func() searchFixture {
			tree := newRackTree([]int{2, 2, 2}, 4, nodeResources)
			podGroup, pods := searchTestSubGroupJob(2, 2, api.BuildResourceList("4", "1Gi"))
			pods = append(pods, searchTestOccupants(0, 0, []int{4, 4, 8, 8})...)
			pods = append(pods, searchTestOccupants(0, 1, []int{6, 6, 6, 6})...)
			pods = append(pods, searchTestOccupants(1, 0, []int{4, 6, 6, 6})...)
			pods = append(pods, searchTestOccupants(1, 1, []int{4, 6, 6, 6})...)
			pods = append(pods, searchTestOccupants(2, 0, []int{6, 6, 6, 6})...)
			pods = append(pods, searchTestOccupants(2, 1, []int{6, 6, 6, 6})...)
			return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
		}},
	}
	for _, s := range scenarios {
		for _, fitBound := range []bool{false, true} {
			for _, sg := range []bool{false, true} {
				keys := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}
				if fitBound {
					keys = append(keys, conf.EnableHyperNodeFitBoundKey)
				}
				if sg {
					keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
				}
				callbacks := &searchCallbacks{}
				ssn := s.build().execute(t, callbacks, keys...)
				t.Logf("%s fitBound=%t subGroupJobRank=%t counts=%+v\n%s", s.name, fitBound, sg, callbacks.counts(), describeSearchResult(ssn))
			}
		}
	}
}
