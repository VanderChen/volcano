package allocate

import (
	"fmt"
	"strconv"
	"testing"

	v1 "k8s.io/api/core/v1"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
)

// E7 of the second pass of the code review (finding S2-3): two SubGroups with the same pods, handled in another
// order. Rack 0 has one node with 3 CPUs free, rack 1 nodes with 2, 1 and 1 CPUs free. SubGroup a has its pod of 2
// CPUs before its pod of 1 CPU, SubGroup b the other way round (the index at the end of the pod name).
func zzE7Fixture(variant int) searchFixture {
	tree := newRackTree([]int{2}, 3, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	occupants := append(searchTestOccupants(0, 0, []int{1, 4, 4}), searchTestOccupants(0, 1, []int{2, 3, 3})...)
	var pods []*v1.Pod
	for group, cpus := range [][2]string{{"2", "1"}, {"1", "2"}} {
		for i, cpu := range cpus {
			role := map[string]string{"2": "big", "1": "small"}[cpu]
			labels := map[string]string{retryTestPolicyLabel: retryTestWorkers, tieTestGroupLabel: strconv.Itoa(group)}
			pods = append(pods, searchTestTask(fmt.Sprintf("v%d-%c-%d", variant, 'a'+group, i), cpu, role, labels, nil))
		}
	}
	return retryTestFixture(tree, retryTestJob(4, retryTestPolicy(retryTestWorkers, searchTestRackTier, 2, 2)), pods, occupants)
}

func TestZZE7(t *testing.T) {
	for variant := 0; variant < 12; variant++ {
		for _, search := range retryTestSearches[:2] {
			for _, retry := range []bool{false, true} {
				logs := collectLogs(t, "4")
				keys := search.keys
				if retry {
					keys = append([]string{conf.EnableSubJobOrderRetryKey}, keys...)
				}
				// The first rack scores higher for a SubGroup that fits both.
				callbacks := &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 0): 1000}}
				ssn := zzE7Fixture(variant).execute(t, callbacks, keys...)
				report := readOrderRetryReport(t, logs.take())
				t.Logf("variant %d, %s, retry %v: placed %v; ends %v kinds %v", variant, search.name, retry, placedNodes(ssn.Jobs[searchTestJobID()]), report.ends, report.kinds.UnsortedList())
			}
		}
	}
}
