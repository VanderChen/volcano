package allocate

import (
	"fmt"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestScratchPipelined(t *testing.T) {
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	terminating := func(node string) *v1.Pod {
		pod := util.BuildPod(searchTestNamespace, "terminating", node, v1.PodRunning, api.BuildResourceList("4", "4Gi"), searchTestOccupantJob, nil, nil)
		pod.DeletionTimestamp = ptr.To(metav1Now())
		return pod
	}
	type sc struct {
		name    string
		racks   []int
		npr     int
		used    map[[2]int][]int
		term    string
		groups  int
		jobTier int
	}
	scenarios := []sc{
		{name: "D: failing fuller rack0, waiting rack1, too small rack2", racks: []int{3}, npr: 4,
			used: map[[2]int][]int{{0, 0}: {4, 6, 6, 8}, {0, 1}: {4, 4, 6, 5}, {0, 2}: {8, 8, 8, 6}}, term: rackTreeNode(0, 1, 1), groups: 1, jobTier: searchTestRackTier},
		{name: "A: waiting rack0, failing fuller rack1, empty rack2", racks: []int{3}, npr: 4,
			used: map[[2]int][]int{{0, 0}: {4, 4, 6, 6}, {0, 1}: {4, 6, 6, 8}, {0, 2}: {}}, term: rackTreeNode(0, 0, 1), groups: 1, jobTier: searchTestRackTier},
		{name: "B: waiting rack0, failing fuller rack1", racks: []int{2}, npr: 4,
			used: map[[2]int][]int{{0, 0}: {4, 4, 6, 6}, {0, 1}: {4, 6, 6, 8}}, term: rackTreeNode(0, 0, 1), groups: 1, jobTier: searchTestRackTier},
		{name: "C: zones, two groups; zone0 waits, zone1 fuller fails", racks: []int{2, 2}, npr: 2,
			used: map[[2]int][]int{{0, 0}: {4, 4}, {0, 1}: {4, 4}, {1, 0}: {4, 4}, {1, 1}: {4, 6}}, term: rackTreeNode(0, 1, 1), groups: 2, jobTier: searchTestZoneTier},
	}
	for _, s := range scenarios {
		for _, keys := range [][]string{{}, {conf.EnableHyperNodeRankVerifyKey}, {conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}} {
			tree := newRackTree(s.racks, s.npr, nodeResources)
			podGroup, pods := searchTestSubGroupJob(s.groups, 2, api.BuildResourceList("4", "1Gi"))
			podGroup.Spec.NetworkTopology.HighestTierAllowed = ptr.To(s.jobTier)
			for at, used := range s.used {
				pods = append(pods, searchTestOccupants(at[0], at[1], used)...)
			}
			pods = append(pods, terminating(s.term))
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			callbacks := &searchCallbacks{}
			ssn := fixture.execute(t, callbacks, append([]string{conf.EnableDeterministicTieBreakKey}, keys...)...)
			job := ssn.Jobs[searchTestJobID()]
			out := fmt.Sprintf("%s keys=%d counts=%+v\n", s.name, len(keys), callbacks.counts())
			for _, task := range job.Tasks {
				_, message, _ := job.TaskSchedulingReason(task.UID)
				out += fmt.Sprintf("   %s %s@%s: %s\n", task.Name, task.Status, task.NodeName, message)
			}
			t.Log(out)
		}
	}
}
