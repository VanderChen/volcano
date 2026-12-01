package allocate

import (
	"fmt"
	"testing"

	v1 "k8s.io/api/core/v1"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func scratchSubGroupJob(subGroups, tasks int, request v1.ResourceList) (*schedulingv1beta1.PodGroup, []*v1.Pod) {
	policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, int32(tasks))
	podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, int32(subGroups*tasks), nil,
		schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
	var pods []*v1.Pod
	for g := 0; g < subGroups; g++ {
		for i := 0; i < tasks; i++ {
			pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d-task-%d", searchTestJob, g, i), "", v1.PodPending,
				request, searchTestJob, map[string]string{searchTestRoleLabel: fmt.Sprintf("worker-%d", g)}, nil))
		}
	}
	return podGroup, pods
}

func TestScratchCallbacks(t *testing.T) {
	for _, zones := range []int{1, 2, 4, 8} {
		for _, minRes := range []bool{true} {
			for _, keys := range [][]string{
				{conf.EnableDeterministicTieBreakKey},
				{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey},
				{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey},
			} {
				racks := make([]int, zones)
				for z := range racks {
					racks[z] = 2
				}
				tree := newRackTree(racks, 2, api.BuildResourceList("4", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				if zones == 4 {
					tree.taintNodes()
				}
				podGroup, pods := scratchSubGroupJob(2, 2, api.BuildResourceList("4", "1Gi"))
				if minRes {
					m := api.BuildResourceList("16", "4Gi")
					podGroup.Spec.MinResources = &m
				}
				callbacks := &searchCallbacks{}
				ssn := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.execute(t, callbacks, keys...)
				t.Logf("zones=%d minRes=%t keys=%d: %+v placed=%s", zones, minRes, len(keys), callbacks.counts(), describePlacement(ssn.Jobs[searchTestJobID()]))
			}
		}
	}
}

type scratchScenario struct {
	racksInZone  []int
	nodesPerRack int
	used         map[string]int // node -> used cpu
	tainted      map[string]bool
	subGroups    int
	tasks        int
	taskCPU      []int // per subgroup
	jobTier      int   // 0 none
	groupTier    int
	minMember    int
	minSubGroups int
	extra        int // tasks outside subgroups
	minRes       bool
	terminating  string
	// releasing lists, by node, the CPUs of a pod that is terminating there.
	releasing map[string]int
	// plain builds the job without SubGroup policy: its tasks must share one
	// HyperNode of the tier of the job, or of the tier of the SubGroups when
	// the job has none.
	plain bool
}

func (s scratchScenario) String() string {
	return fmt.Sprintf("racks=%v npr=%d used=%v tainted=%v sg=%d tasks=%d cpu=%v jobTier=%d groupTier=%d minMember=%d minSG=%d extra=%d minRes=%t term=%s releasing=%v plain=%t",
		s.racksInZone, s.nodesPerRack, s.used, s.tainted, s.subGroups, s.tasks, s.taskCPU, s.jobTier, s.groupTier, s.minMember, s.minSubGroups, s.extra, s.minRes, s.terminating, s.releasing, s.plain)
}

func (s scratchScenario) build() searchFixture {
	tree := newRackTree(s.racksInZone, s.nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	for _, node := range tree.nodes {
		if s.tainted[tree.rackOfNode[node.Name]] {
			node.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
		}
	}
	groupMode := "hard"
	if s.groupTier == 0 {
		groupMode = ""
	}
	policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{searchTestRoleLabel}, groupMode, s.groupTier, int32(s.tasks), int32(s.minSubGroups))
	jobMode := "hard"
	if s.jobTier == 0 {
		jobMode = ""
	}
	podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, int32(s.minMember), nil,
		schedulingv1beta1.PodGroupInqueue, jobMode, s.jobTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
	if s.plain {
		tier := s.jobTier
		if tier == 0 {
			tier = max(s.groupTier, 1)
		}
		podGroup = util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, int32(s.minMember), nil,
			schedulingv1beta1.PodGroupInqueue, "hard", tier)
	}
	var pods []*v1.Pod
	total := 0
	for g := 0; g < s.subGroups; g++ {
		for i := 0; i < s.tasks; i++ {
			total += s.taskCPU[g]
			pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d-task-%d", searchTestJob, g, i), "", v1.PodPending,
				api.BuildResourceList(fmt.Sprintf("%d", s.taskCPU[g]), "1Gi"), searchTestJob, map[string]string{searchTestRoleLabel: fmt.Sprintf("worker-%d", g)}, nil))
		}
	}
	for i := 0; i < s.extra; i++ {
		total++
		pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-extra-%d", searchTestJob, i), "", v1.PodPending,
			api.BuildResourceList("1", "1Gi"), searchTestJob, map[string]string{"other": "x"}, nil))
	}
	if s.minRes {
		m := api.BuildResourceList(fmt.Sprintf("%d", total), "1Gi")
		podGroup.Spec.MinResources = &m
	}
	for node, cpu := range s.used {
		if cpu > 0 {
			pods = append(pods, searchTestOccupant(node, api.BuildResourceList(fmt.Sprintf("%d", cpu), "1Gi")))
		}
	}
	for node, cpu := range s.releasing {
		pod := util.BuildPod(searchTestNamespace, "releasing-"+node, node, v1.PodRunning, api.BuildResourceList(fmt.Sprintf("%d", cpu), "1Gi"), searchTestOccupantJob, nil, nil)
		now := metav1Now()
		pod.DeletionTimestamp = &now
		pods = append(pods, pod)
	}
	if s.terminating != "" {
		pod := util.BuildPod(searchTestNamespace, "terminating", s.terminating, v1.PodRunning, api.BuildResourceList("4", "1Gi"), searchTestOccupantJob, nil, nil)
		now := metav1Now()
		pod.DeletionTimestamp = &now
		pods = append(pods, pod)
	}
	return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
}
