/*
Round-7 scenario-coverage probes (main + round-6 prototype). Hand-built only.
Needs probes/common, history, prototype, prototype2.
*/

package allocate

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

type sc7Config struct {
	name string
	mode protoMode
	r    round2
}

func sc7Configs() []sc7Config {
	return []sc7Config{
		{"today (exhaustive, det ties)", modeExhaustiveDet, round2{}},
		{"ranked, no fit bound", modeRanked, round2{scope: true, budget: 4}},
		{"design (ranked + fit bound + usable region + retry 4)", modeRankedFit, round2{scope: true, budget: 4}},
	}
}

func sc7Placed(res *probeResult, prefix string) string {
	var out []string
	for pod, node := range res.placed {
		if strings.HasPrefix(pod, prefix) {
			out = append(out, pod+"@"+node)
		}
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// U1: releasing resources. A candidate whose room is only future-idle must
// not be skipped by the resource necessary condition.
func TestSC7U1ReleasingResources(t *testing.T) {
	type variant struct {
		name  string
		build func() *uthelper.TestCommonStruct
		want  int
	}
	gpu := "example.com/gpu"
	variants := []variant{
		{"U1a identical tasks, cpu only; rack r00 releasing, r01 full", func() *uthelper.TestCommonStruct {
			topo := buildProbeTopo(1, 2, 1, "4", "16Gi", nil)
			fillerPG := util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)
			leaving := util.BuildPod("c1", "filler-leaving", nodeName(0, 0, 0), v1.PodRunning, api.BuildResourceList("4", "1Gi"), "filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil)
			now := metav1.Now()
			leaving.DeletionTimestamp = &now
			staying := util.BuildPod("c1", "filler-staying", nodeName(0, 1, 0), v1.PodRunning, api.BuildResourceList("4", "1Gi"), "filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil)
			pg, pods := hardJob("job", 2, "2", "1Gi", 1, nil)
			tc := &uthelper.TestCommonStruct{Name: "U1a", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: append(pods, leaving, staying), Queues: probeQueue()}
			topo.apply(tc)
			return tc
		}, 2},
		{"U1b two task sizes + scalar resource; half idle, half releasing", func() *uthelper.TestCommonStruct {
			topo := buildProbeTopo(1, 2, 2, "8", "16Gi", func(_, _, _ int, n *v1.Node) {
				alloc := api.BuildResourceList("8", "16Gi", []api.ScalarResource{{Name: gpu, Value: "2"}, {Name: "pods", Value: "110"}}...)
				n.Status.Allocatable, n.Status.Capacity = alloc, alloc
			})
			fillerPG := util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)
			var extra []*v1.Pod
			// r00: n0 fully used by a leaving pod (8 cpu, 2 gpu); n1 keeps 2 cpu, 0 gpu idle.
			leaving := util.BuildPod("c1", "filler-leaving", nodeName(0, 0, 0), v1.PodRunning,
				api.BuildResourceList("8", "1Gi", []api.ScalarResource{{Name: gpu, Value: "2"}}...), "filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil)
			now := metav1.Now()
			leaving.DeletionTimestamp = &now
			extra = append(extra, leaving, util.BuildPod("c1", "filler-r00n1", nodeName(0, 0, 1), v1.PodRunning,
				api.BuildResourceList("6", "1Gi", []api.ScalarResource{{Name: gpu, Value: "2"}}...), "filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil))
			// r01: full.
			for n := 0; n < 2; n++ {
				extra = append(extra, util.BuildPod("c1", fmt.Sprintf("filler-r01n%d", n), nodeName(0, 1, n), v1.PodRunning,
					api.BuildResourceList("8", "1Gi", []api.ScalarResource{{Name: gpu, Value: "2"}}...), "filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil))
			}
			// job: one 6-cpu 2-gpu task and two 1-cpu tasks, hard tier 1.
			pg, pods := hardJob("job", 3, "1", "1Gi", 1, func(i int, pod *v1.Pod) {
				if i == 0 {
					pod.Spec.Containers[0].Resources.Requests = api.BuildResourceList("6", "1Gi", []api.ScalarResource{{Name: gpu, Value: "2"}}...)
					pod.Labels["volcano.sh/task-spec"] = "big"
				}
			})
			tc := &uthelper.TestCommonStruct{Name: "U1b", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: append(pods, extra...), Queues: probeQueue()}
			topo.apply(tc)
			return tc
		}, 3},
	}
	for _, v := range variants {
		for _, cfg := range sc7Configs() {
			res, action := runRound2(t, v.build(), cfg.mode, cfg.r, nil, nil)
			got := res.count("job-")
			t.Logf("%s | %s | placed-or-pipelined %d/%d | %s", v.name, cfg.name, got, v.want, sc7Placed(res, "job-"))
			if cfg.mode.rank {
				for _, record := range action.trace.Records {
					t.Logf("    %s", record)
				}
			}
			if got != v.want {
				t.Errorf("%s / %s: %d of %d; %s", v.name, cfg.name, got, v.want, res.fitError["c1/job"])
			}
		}
	}
}

// U2: a well-scored candidate whose nodes are mostly unusable for the Job
// (node selector). Correctness and number of wasted trials.
func TestSC7U2UnusableWellScoredDomains(t *testing.T) {
	for _, racks := range []int{4, 8, 16} {
		for _, cfg := range sc7Configs() {
			topo := buildProbeTopo(1, racks, 2, "8", "16Gi", func(_, rack, _ int, n *v1.Node) {
				if rack == racks-1 {
					n.Labels["pool"] = "x"
				}
			})
			var nodes []string
			for r := 0; r < racks-1; r++ {
				nodes = append(nodes, nodeName(0, r, 0)) // fuller racks score higher
			}
			fillerPG, fillers := fillerPods(nodes, "4", "1Gi")
			pg, pods := hardJob("job", 2, "4", "1Gi", 1, func(_ int, pod *v1.Pod) {
				pod.Spec.NodeSelector = map[string]string{"pool": "x"}
			})
			tc := &uthelper.TestCommonStruct{Name: "U2", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: append(pods, fillers...), Queues: probeQueue()}
			topo.apply(tc)
			res, action := runRound2(t, tc, cfg.mode, cfg.r, nil, nil)
			failed := 0
			if cfg.mode.rank {
				for _, record := range action.trace.Records {
					failed += record.Count()[VerdictFailedVerify]
				}
			}
			t.Logf("U2 racks=%d | %s | placed %d/2 %s | task attempts %d, predicate calls %d, candidates failed in verification %d",
				racks, cfg.name, res.count("job-"), sc7Placed(res, "job-"), res.counters.prePredicate.Load(), res.counters.predicate.Load(), failed)
			if res.count("job-") != 2 {
				t.Errorf("U2 racks=%d / %s: not placed: %s", racks, cfg.name, res.fitError["c1/job"])
			}
		}
	}
}

func sc7PAAJob(name string, pods int, cpu string, created int64) (*schedulingv1.PodGroup, []*v1.Pod) {
	pg := util.BuildPodGroup(name, "c1", "q1", int32(pods), nil, schedulingv1.PodGroupInqueue)
	pg.Labels = map[string]string{groupLabel: groupValue}
	pg.CreationTimestamp = metav1.Unix(created, 0)
	tierTwo := int32(2)
	pg.Spec.TopologyAffinity = &schedulingv1.TopologyAffinitySpec{
		PodGroupAntiAffinity: &schedulingv1.PodGroupAntiAffinity{
			Required: []schedulingv1.PodGroupAffinityTerm{{
				PodGroupSelector: &metav1.LabelSelector{MatchLabels: map[string]string{groupLabel: groupValue}},
				TopologyTier:     &tierTwo,
			}},
		},
	}
	var out []*v1.Pod
	for i := 0; i < pods; i++ {
		out = append(out, util.BuildPod("c1", fmt.Sprintf("%s-p%d", name, i), "", v1.PodPending, api.BuildResourceList(cpu, "1Gi"), name,
			map[string]string{"volcano.sh/task-spec": "worker"}, nil))
	}
	return pg, out
}

// U4: two pending Jobs, mutually anti-affine at tier 2. The small Job is
// handled first and is ranked into the zone the large Job needs.
func TestSC7U4MutualAntiAffinityTwoPendingJobs(t *testing.T) {
	build := func(smallFirst bool) *uthelper.TestCommonStruct {
		topo := buildProbeTopo(2, 2, 2, "8", "16Gi", nil)
		// z1: only rack r00 is free (16 cpu). z0: 28 cpu free, r00 is the fullest rack.
		fillerPG, fillers := fillerPods([]string{nodeName(1, 1, 0), nodeName(1, 1, 1)}, "8", "1Gi")
		_, more := fillerPods([]string{nodeName(0, 0, 0)}, "4", "1Gi")
		more[0].Name = "filler-z0"
		a, b := int64(100), int64(200)
		if !smallFirst {
			a, b = b, a
		}
		smallPG, smallPods := sc7PAAJob("jsmall", 2, "4", a)
		largePG, largePods := sc7PAAJob("jlarge", 3, "8", b)
		pods := append(append(append(smallPods, largePods...), fillers...), more...)
		tc := &uthelper.TestCommonStruct{Name: "U4", PodGroups: []*schedulingv1.PodGroup{smallPG, largePG, fillerPG}, Pods: pods, Queues: probeQueue()}
		topo.apply(tc)
		return tc
	}
	for _, smallFirst := range []bool{true, false} {
		for _, cfg := range sc7Configs() {
			res, action := runRound2(t, build(smallFirst), cfg.mode, cfg.r, nil, nil)
			t.Logf("U4 smallCreatedFirst=%t | %s | small %d/2 [%s] | large %d/3 [%s]", smallFirst, cfg.name,
				res.count("jsmall-"), sc7Placed(res, "jsmall-"), res.count("jlarge-"), sc7Placed(res, "jlarge-"))
			if cfg.mode.fit {
				for _, record := range action.trace.Records {
					t.Logf("    %s", record)
				}
				t.Logf("    large fit error: %s", shortFitError(res.fitError["c1/jlarge"]))
			}
			zones := map[string]map[string]bool{}
			for pod, node := range res.placed {
				if strings.HasPrefix(pod, "j") {
					job := strings.SplitN(pod, "-", 2)[0]
					if zones[zoneOfNode(node)] == nil {
						zones[zoneOfNode(node)] = map[string]bool{}
					}
					zones[zoneOfNode(node)][job] = true
				}
			}
			for zone, jobs := range zones {
				if len(jobs) > 1 {
					t.Errorf("U4 / %s: both jobs in %s: anti-affinity violated", cfg.name, zone)
				}
			}
		}
	}
}

// U5: a Job anti-affine to two running groups in two zones; hard tier 2.
func TestSC7U5AntiAffineToTwoRunningGroups(t *testing.T) {
	for _, cfg := range sc7Configs() {
		topo := buildProbeTopo(3, 2, 1, "8", "16Gi", nil)
		var pgs []*schedulingv1.PodGroup
		var pods []*v1.Pod
		for z := 0; z < 2; z++ {
			name := fmt.Sprintf("anchor%d", z)
			pg := util.BuildPodGroup(name, "c1", "q1", 1, nil, schedulingv1.PodGroupRunning)
			pg.Labels = map[string]string{groupLabel: groupValue}
			pgs = append(pgs, pg)
			pods = append(pods, util.BuildPod("c1", name+"-0", nodeName(z, 0, 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"), name,
				map[string]string{"volcano.sh/task-spec": "anchor"}, nil))
		}
		pg, jobPods := sc7PAAJob("jt", 2, "8", 300)
		pgs = append(pgs, pg)
		pods = append(pods, jobPods...)
		tc := &uthelper.TestCommonStruct{Name: "U5", PodGroups: pgs, Pods: pods, Queues: probeQueue()}
		topo.apply(tc)
		res, _ := runRound2(t, tc, cfg.mode, cfg.r, nil, nil)
		t.Logf("U5 | %s | placed %d/2 [%s]", cfg.name, res.count("jt-"), sc7Placed(res, "jt-"))
		for pod, node := range res.placed {
			if strings.HasPrefix(pod, "jt-") && zoneOfNode(node) != "z2" {
				t.Errorf("U5 / %s: %s on %s", cfg.name, pod, node)
			}
		}
	}
}

// U6: a Job with soft network topology only. One rack can hold the whole Job.
func TestSC7U6SoftOnlyJob(t *testing.T) {
	configs := append([]sc7Config{{"today (unmodified flow, random ties)", modeExhaustive, round2{}}}, sc7Configs()...)
	for _, cfg := range configs {
		spans := map[int]int{}
		const runs = 20
		for i := 0; i < runs; i++ {
			topo := buildProbeTopo(1, 3, 2, "8", "16Gi", nil)
			fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 1), nodeName(0, 1, 1)}, "8", "1Gi")
			_, half := fillerPods([]string{nodeName(0, 0, 0), nodeName(0, 1, 0)}, "4", "1Gi")
			for k, pod := range half {
				pod.Name = fmt.Sprintf("filler-half-%d", k)
			}
			pg := util.BuildPodGroupWithNetWorkTopologies("job", "c1", "", "q1", 4, nil, schedulingv1.PodGroupInqueue, "soft", 1)
			var pods []*v1.Pod
			for p := 0; p < 4; p++ {
				pods = append(pods, util.BuildPod("c1", fmt.Sprintf("job-p%02d", p), "", v1.PodPending, api.BuildResourceList("4", "1Gi"), "job",
					map[string]string{"volcano.sh/task-spec": "worker"}, nil))
			}
			tc := &uthelper.TestCommonStruct{Name: "U6", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: append(append(pods, fillers...), half...), Queues: probeQueue()}
			topo.apply(tc)
			res, action := runRound2(t, tc, cfg.mode, cfg.r, nil, nil)
			if res.count("job-") != 4 {
				t.Errorf("U6 / %s: placed %d of 4", cfg.name, res.count("job-"))
			}
			spans[len(res.racks("job-"))]++
			if i == 0 {
				t.Logf("    first run: %s; decision records: %d", sc7Placed(res, "job-"), len(action.trace.Records))
				for _, record := range action.trace.Records {
					t.Logf("        %s", record)
				}
			}
		}
		t.Logf("U6 soft tier 1, 4 pods, rack r02 holds all 4 | %s | racks used -> runs: %v", cfg.name, spans)
	}
}
