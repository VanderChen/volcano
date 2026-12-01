package allocate

import (
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// E6 of the second pass of the code review (finding S2-2): a SubGroup that is nominated to a HyperNode outside the
// candidate, in a job without network topology.
func zzE6Fixture(poolNode int) searchFixture {
	tree := newRackTree([]int{2}, 2, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	occupants := append(searchTestOccupants(0, 0, []int{3, 3}), searchTestOccupants(0, 1, []int{2, 4})...)
	for _, node := range tree.nodes {
		if node.Name == rackTreeNode(0, 0, poolNode) {
			if node.Labels == nil {
				node.Labels = map[string]string{}
			}
			node.Labels[retryTestPoolLabel] = "a"
		}
	}
	policy := func(name string, size int32) schedulingv1beta1.SubGroupPolicySpec {
		policy := util.BuildSubGroupPolicyWithMinSubGroups(name, []string{tieTestGroupLabel}, "", 0, size, 1)
		policy.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{retryTestPolicyLabel: name}}
		return policy
	}
	// A SubGroup of one pod loses its nomination when the pod is allocated in a trial (SubJobInfo clears it when
	// the tasks of the subJob go to zero while the status of the task is updated), so N has two pods.
	var pods []*v1.Pod
	for i := 0; i < 2; i++ {
		n := retryTestPod("n-"+string(rune('0'+i)), "n", 0, "1", "")
		n.Status.NominatedNodeName = rackTreeNode(0, 1, 0)
		pods = append(pods, n)
	}
	pods = append(pods, retryTestPod("x", "x", 1, "1", ""), retryTestPod("y", "y", 2, "1", "a"))
	fixture := retryTestFixture(tree, retryTestJob(4, policy("n", 2), policy("x", 1), policy("y", 1)), pods, occupants)
	fixture.prepare = func(ssn *framework.Session) {
		for id, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
			if strings.Contains(string(id), "/n-") {
				subJob.NominatedHyperNode = rackTreeRack(0, 1)
			}
		}
	}
	return fixture
}

func TestZZE6(t *testing.T) {
	for _, poolNode := range []int{0, 1} {
		for _, search := range retryTestSearches {
			for _, retry := range []bool{false, true} {
				logs := collectLogs(t, "4")
				keys := search.keys
				if retry {
					keys = append([]string{conf.EnableSubJobOrderRetryKey}, keys...)
				}
				ssn := zzE6Fixture(poolNode).execute(t, &searchCallbacks{}, keys...)
				report := readOrderRetryReport(t, logs.take())
				t.Logf("pool node %d, %s, retry %v: placed %v; ends %v", poolNode, search.name, retry, placedNodes(ssn.Jobs[searchTestJobID()]), report.ends)
			}
		}
	}
}

func TestZZE6Logs(t *testing.T) {
	logs := collectLogs(t, "4")
	zzE6Fixture(0).execute(t, &searchCallbacks{}, conf.EnableSubJobOrderRetryKey, conf.EnableDeterministicTieBreakKey)
	t.Log(logs.take())
}
