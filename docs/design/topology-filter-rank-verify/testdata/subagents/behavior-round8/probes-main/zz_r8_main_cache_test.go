/*
Round-8 behaviour analysis for issue 004, probe M: UNMODIFIED main. What the
unschedulable-job cache records for a Job when a candidate domain was removed
by the existing aggregate resource filter (FilterGradientsByMinResource)
instead of being dry-run. Needs probes/common only.
*/

package allocate

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// r8MainScenario: a Job of two pods (2 CPU each) that must share one rack.
// Rack a: a0 has 2 CPU free, a1 `a1Free`. Rack b: b0 3 CPU free, b1 1.
func r8MainScenario(a1Free int) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 2, 2, "4", "16Gi", nil)
	fillerPG := util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)
	used := map[string]int{nodeName(0, 0, 0): 2, nodeName(0, 0, 1): 4 - a1Free, nodeName(0, 1, 0): 1, nodeName(0, 1, 1): 3}
	var pods []*v1.Pod
	for node, cpu := range used {
		if cpu > 0 {
			pods = append(pods, util.BuildPod("c1", "filler-"+node, node, v1.PodRunning, api.BuildResourceList(fmt.Sprint(cpu), "1Gi"), "filler",
				map[string]string{"volcano.sh/task-spec": "filler"}, nil))
		}
	}
	pg, jobPods := hardJob("job", 2, "2", "1Gi", 1, nil)
	tc := &uthelper.TestCommonStruct{Name: "main-cache", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: append(jobPods, pods...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

func TestR8M1MainCacheRecordSkipsFilteredDomain(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	for _, a1Free := range []int{0, 2} {
		counters := &probeCounters{}
		tc := r8MainScenario(a1Free)
		tc.Plugins = probePluginBuilders(counters, nil)
		fakeCache := &fakeUnschedulableCacheForAllocate{}
		ssn := tc.RegisterSession(probeTiers(), nil, framework.WithUnschedulableJobCache(fakeCache))
		tc.Run([]framework.Action{New()})
		placed := map[string]string{}
		for _, task := range ssn.Jobs["c1/job"].Tasks {
			if task.NodeName != "" {
				placed[task.Name] = task.NodeName
			}
		}
		fitError := ssn.Jobs["c1/job"].JobFitErrors
		tc.Close()
		t.Logf("unmodified main, a1 has %d CPU free: placed %d/2 %v; task attempts=%d", a1Free, len(placed), placed, counters.prePredicate.Load())
		t.Logf("    job fit errors: %s", fitError)
		var keys []string
		for _, r := range fakeCache.recorded["c1/job"] {
			line := make([]string, 0, len(r.HintKeys))
			for _, key := range r.HintKeys {
				line = append(line, string(key))
				keys = append(keys, string(key))
			}
			t.Logf("    cache record: %s/%s tasks=%v keys: %s", r.Plugin, r.Source, r.Tasks, strings.Join(line, " "))
		}
		sort.Strings(keys)
		if a1Free > 0 {
			if len(placed) != 2 {
				t.Errorf("a1 has %d CPU free: placed %d/2; the Job fits rack a", a1Free, len(placed))
			}
			continue
		}
		if len(placed) != 0 {
			t.Errorf("placed %d/2 although no rack holds two pods", len(placed))
		}
		if len(keys) == 0 {
			t.Logf("    no record: the Job would not be cached")
			continue
		}
		rackA := false
		for _, key := range keys {
			if strings.Contains(key, "/"+nodeName(0, 0, 0)+"/") || strings.Contains(key, "/"+nodeName(0, 0, 1)+"/") {
				rackA = true
			}
		}
		if !rackA {
			t.Logf("    GAP on unmodified main: the Job is recorded with keys, none of them for rack a (%s, %s). Freeing 2 CPU on %s makes the Job schedulable (second run) but matches no key.",
				nodeName(0, 0, 0), nodeName(0, 0, 1), nodeName(0, 0, 1))
		}
	}
}
