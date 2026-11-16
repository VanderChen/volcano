/*
Round-7 behaviour probes for issue 004 (customer behaviour and regression
analyst). Base = upstream main d423e427c. The file uses only New() and the
environment switches of the prototype, so the same file compiles on the
unmodified worktree ("before") and on the prototype worktree ("after").
Needs probes/common.
*/

package allocate

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/proportion"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

type r7Out struct {
	tasks    map[string]string // pending pod -> "Status@node"
	fit      map[string]string // job -> FitError()
	jobFit   map[string]string
	nodeFit  map[string][]string
	ready    map[string]bool
	counters string
	attempts int64
	rej      map[api.JobID][]unschedulable.Rejection
}

func r7Mode() string {
	return fmt.Sprintf("RANK=%q FIT=%q DET=%q SCOPE=%q BUDGET=%q",
		os.Getenv("VC_PROBE_RANK_THEN_VERIFY"), os.Getenv("VC_PROBE_FIT_BOUND"), os.Getenv("VC_PROBE_DETERMINISTIC"),
		os.Getenv("VC_PROBE_SCOPE_UNION"), os.Getenv("VC_PROBE_REPAIR_BUDGET"))
}

func r7Run(t *testing.T, tc *uthelper.TestCommonStruct, tiers []conf.Tier, extra map[string]framework.PluginBuilder, withCache bool) *r7Out {
	t.Helper()
	out := &r7Out{tasks: map[string]string{}, fit: map[string]string{}, jobFit: map[string]string{}, nodeFit: map[string][]string{}, ready: map[string]bool{}}
	counters := &probeCounters{}
	tc.Plugins = probePluginBuilders(counters, extra)
	var fake *fakeUnschedulableCacheForAllocate
	var ssn *framework.Session
	if withCache {
		fake = &fakeUnschedulableCacheForAllocate{}
		ssn = tc.RegisterSession(tiers, nil, framework.WithUnschedulableJobCache(fake))
	} else {
		ssn = tc.RegisterSession(tiers, nil)
	}
	tc.Run([]framework.Action{New()})
	for jobID, job := range ssn.Jobs {
		for _, task := range job.Tasks {
			if task.Pod == nil || task.Pod.Status.Phase != v1.PodPending {
				continue
			}
			out.tasks[task.Name] = fmt.Sprintf("%s@%s", task.Status, task.NodeName)
		}
		out.ready[string(jobID)] = ssn.JobReady(job)
		out.fit[string(jobID)] = job.FitError()
		out.jobFit[string(jobID)] = job.JobFitErrors
		for taskID, fitErrors := range job.NodesFitErrors {
			if fitErrors == nil {
				continue
			}
			name := string(taskID)
			if task := job.Tasks[taskID]; task != nil {
				name = task.Name
			}
			out.nodeFit[string(jobID)] = append(out.nodeFit[string(jobID)], name+": "+fitErrors.Error())
		}
		sort.Strings(out.nodeFit[string(jobID)])
	}
	out.counters = counters.String()
	out.attempts = counters.prePredicate.Load()
	tc.Close()
	if fake != nil {
		out.rej = fake.recorded
	}
	return out
}

func (o *r7Out) summary(prefix string) string {
	var names []string
	for name := range o.tasks {
		if strings.HasPrefix(name, prefix) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, name+"="+o.tasks[name])
	}
	return strings.Join(parts, " ")
}

// shape reduces a placement to "<status>@<rack>,..." without pod names.
func (o *r7Out) shape(prefix string) string {
	var parts []string
	for name, st := range o.tasks {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		at := strings.SplitN(st, "@", 2)
		rack := rackOfNode(at[1])
		parts = append(parts, at[0]+"@"+rack)
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

func r7Job(name string, tasks, minMember int, cpu string, mode string, tier int, mutate func(i int, pod *v1.Pod)) (*schedulingv1.PodGroup, []*v1.Pod) {
	var pg *schedulingv1.PodGroup
	if mode == "" {
		pg = util.BuildPodGroup(name, "c1", "q1", int32(minMember), nil, schedulingv1.PodGroupInqueue)
	} else {
		pg = util.BuildPodGroupWithNetWorkTopologies(name, "c1", "", "q1", int32(minMember), nil, schedulingv1.PodGroupInqueue, mode, tier)
	}
	pods := make([]*v1.Pod, 0, tasks)
	for i := 0; i < tasks; i++ {
		pod := util.BuildPod("c1", fmt.Sprintf("%s-p%02d", name, i), "", v1.PodPending, api.BuildResourceList(cpu, "1Gi"), name,
			map[string]string{"volcano.sh/task-spec": "worker"}, nil)
		if mutate != nil {
			mutate(i, pod)
		}
		pods = append(pods, pod)
	}
	return pg, pods
}

func r7Filler(name string, node string, cpu string, releasing bool) *v1.Pod {
	pod := util.BuildPod("c1", name, node, v1.PodRunning, api.BuildResourceList(cpu, "1Gi"), "filler",
		map[string]string{"volcano.sh/task-spec": "filler"}, nil)
	if releasing {
		now := metav1.NewTime(time.Now())
		pod.DeletionTimestamp = &now
	}
	return pod
}

func r7FillerPG() *schedulingv1.PodGroup {
	return util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)
}

func r7Tally(counts map[string]int) string {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%dx[%s]", counts[k], k))
	}
	return strings.Join(parts, " ")
}

// A: one rack can only pipeline the Job (its capacity is held by a pod that is
// terminating), the other rack can make it Ready.
func TestR7APipelinedVsReady(t *testing.T) {
	for _, variant := range []struct {
		name      string
		releasing string // cpu held by the terminating pod on r00
	}{
		{"A1 r00 fully releasing (2 pipelined) vs r01 idle (2 allocated)", "8"},
		{"A2 r00 half releasing (1 allocated + 1 pipelined) vs r01 idle", "4"},
	} {
		counts := map[string]int{}
		ready := 0
		var attempts int64
		const runs = 24
		for i := 0; i < runs; i++ {
			topo := buildProbeTopo(1, 2, 1, "8", "16Gi", nil)
			name := fmt.Sprintf("ja%02d", i)
			pg, pods := r7Job(name, 2, 2, "4", "hard", 1, nil)
			tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
				Pods: append(pods, r7Filler("rel-0", nodeName(0, 0, 0), variant.releasing, true)), Queues: probeQueue()}
			topo.apply(tc)
			out := r7Run(t, tc, probeTiers(), nil, false)
			counts[out.shape(name)]++
			if out.ready["c1/"+name] {
				ready++
			}
			attempts += out.attempts
		}
		t.Logf("[%s] %s: jobReady %d/%d, taskAttempts/run %.1f, placements: %s", r7Mode(), variant.name, ready, runs, float64(attempts)/runs, r7Tally(counts))
	}
}

// A3: the same Job (same UID) over several sessions while the terminating pod
// never goes away (stuck Terminating).
func TestR7APipelinedSameJobAcrossCycles(t *testing.T) {
	for _, name := range []string{"jsame0", "jsame1", "jsame2", "jsame3", "jsame4", "jsame5"} {
		var seq []string
		for cycle := 0; cycle < 8; cycle++ {
			topo := buildProbeTopo(1, 2, 1, "8", "16Gi", nil)
			pg, pods := r7Job(name, 2, 2, "4", "hard", 1, nil)
			tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
				Pods: append(pods, r7Filler("rel-0", nodeName(0, 0, 0), "8", true)), Queues: probeQueue()}
			topo.apply(tc)
			out := r7Run(t, tc, probeTiers(), nil, false)
			if out.ready["c1/"+name] {
				seq = append(seq, "R")
			} else {
				seq = append(seq, "p")
			}
		}
		t.Logf("[%s] job %s over 8 identical cycles (R=ready on r01, p=only pipelined on r00): %s", r7Mode(), name, strings.Join(seq, ""))
	}
}

// B: rejection records for the unschedulable-job cache, and the message.
// r00: n0 idle 8, n1 idle 4 -> one 6-CPU pod fits, the gang of two does not.
// r01: n0 idle 8, n1 idle 8 but tainted -> the bound passes, the trial fails.
func TestR7BRejectionRecords(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	topo := buildProbeTopo(1, 2, 2, "8", "16Gi", func(zone, rack, node int, n *v1.Node) {
		if rack == 1 && node == 1 {
			n.Spec.Taints = []v1.Taint{{Key: "probe", Value: "x", Effect: v1.TaintEffectNoSchedule}}
		}
	})
	pg, pods := r7Job("jb", 2, 2, "6", "hard", 1, nil)
	tc := &uthelper.TestCommonStruct{Name: "r7b", PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
		Pods: append(pods, r7Filler("fill-0", nodeName(0, 0, 1), "4", false)), Queues: probeQueue()}
	topo.apply(tc)
	out := r7Run(t, tc, probeTiers(), nil, true)
	t.Logf("[%s] placement: %q ready=%v %s", r7Mode(), out.summary("jb"), out.ready["c1/jb"], out.counters)
	for _, r := range out.rej["c1/jb"] {
		t.Logf("[%s] rejection plugin=%s source=%v tasks=%d hintKeys=%v", r7Mode(), r.Plugin, r.Source, len(r.Tasks), r.HintKeys)
	}
	if len(out.rej["c1/jb"]) == 0 {
		t.Logf("[%s] NO rejection recorded for c1/jb (job is not cached)", r7Mode())
	}
	t.Logf("[%s] FitError: %s", r7Mode(), out.fit["c1/jb"])
	t.Logf("[%s] JobFitErrors: %s", r7Mode(), out.jobFit["c1/jb"])
	for _, line := range out.nodeFit["c1/jb"] {
		t.Logf("[%s] NodesFitErrors: %s", r7Mode(), line)
	}
}

// B2: every candidate is skipped by the resource bound.
func TestR7BAllPruned(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	topo := buildProbeTopo(1, 2, 2, "8", "16Gi", nil)
	pg, pods := r7Job("jb", 2, 2, "6", "hard", 1, nil)
	tc := &uthelper.TestCommonStruct{Name: "r7b2", PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
		Pods: append(pods, r7Filler("fill-0", nodeName(0, 0, 1), "4", false), r7Filler("fill-1", nodeName(0, 1, 1), "4", false)), Queues: probeQueue()}
	topo.apply(tc)
	out := r7Run(t, tc, probeTiers(), nil, true)
	t.Logf("[%s] placement: %q ready=%v %s", r7Mode(), out.summary("jb"), out.ready["c1/jb"], out.counters)
	for _, r := range out.rej["c1/jb"] {
		t.Logf("[%s] rejection plugin=%s source=%v tasks=%d hintKeys=%v", r7Mode(), r.Plugin, r.Source, len(r.Tasks), r.HintKeys)
	}
	if len(out.rej["c1/jb"]) == 0 {
		t.Logf("[%s] NO rejection recorded for c1/jb (job is not cached)", r7Mode())
	}
	t.Logf("[%s] FitError: %s", r7Mode(), out.fit["c1/jb"])
	for _, line := range out.nodeFit["c1/jb"] {
		t.Logf("[%s] NodesFitErrors: %s", r7Mode(), line)
	}
}

// C: a Job without any topology constraint on identical nodes.
func TestR7CNoTopologyNodeTie(t *testing.T) {
	counts := map[string]int{}
	const runs = 24
	for i := 0; i < runs; i++ {
		topo := buildProbeTopo(1, 1, 6, "8", "16Gi", nil)
		pg, pods := r7Job("plain", 1, 1, "1", "", 0, nil)
		tc := &uthelper.TestCommonStruct{Name: "r7c", PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		counts[out.tasks["plain-p00"]]++
	}
	t.Logf("[%s] same single-pod Job without topology, %d sessions, 6 identical nodes: %d distinct nodes: %s", r7Mode(), runs, len(counts), r7Tally(counts))

	// soft mode Job
	counts = map[string]int{}
	for i := 0; i < runs; i++ {
		topo := buildProbeTopo(1, 3, 2, "8", "16Gi", nil)
		pg, pods := r7Job("soft", 2, 2, "4", "soft", 1, nil)
		tc := &uthelper.TestCommonStruct{Name: "r7c-soft", PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		counts[out.summary("soft")]++
	}
	t.Logf("[%s] same soft-mode Job (2x4CPU, 3 racks x 2 nodes), %d sessions: %d distinct placements: %s", r7Mode(), runs, len(counts), r7Tally(counts))
}

// D: the best-scored rack fails verification for a reason the score cannot see.
func TestR7DFirstRankedFailsVerification(t *testing.T) {
	counts := map[string]int{}
	var attempts int64
	const runs = 12
	for i := 0; i < runs; i++ {
		// r00: partly used, tainted. r01: partly used. r02: empty. r03: empty, tainted.
		topo := buildProbeTopo(1, 4, 2, "8", "16Gi", func(zone, rack, node int, n *v1.Node) {
			if rack == 0 || rack == 3 {
				n.Spec.Taints = []v1.Taint{{Key: "probe", Value: "x", Effect: v1.TaintEffectNoSchedule}}
			}
		})
		name := fmt.Sprintf("jd%02d", i)
		pg, pods := r7Job(name, 2, 2, "4", "hard", 1, nil)
		tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
			Pods: append(pods, r7Filler("fill-0", nodeName(0, 0, 0), "4", false), r7Filler("fill-1", nodeName(0, 1, 0), "4", false)), Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		counts[out.shape(name)]++
		attempts += out.attempts
	}
	t.Logf("[%s] taints on r00,r03; fillers on r00,r01: taskAttempts/run %.1f, placements: %s", r7Mode(), float64(attempts)/runs, r7Tally(counts))

	// node selector that only r02 satisfies
	counts = map[string]int{}
	attempts = 0
	for i := 0; i < runs; i++ {
		topo := buildProbeTopo(1, 4, 2, "8", "16Gi", func(zone, rack, node int, n *v1.Node) {
			if rack == 2 {
				n.Labels["probe/gpu"] = "a100"
			}
		})
		name := fmt.Sprintf("js%02d", i)
		pg, pods := r7Job(name, 2, 2, "4", "hard", 1, func(_ int, pod *v1.Pod) {
			pod.Spec.NodeSelector = map[string]string{"probe/gpu": "a100"}
		})
		tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
			Pods: append(pods, r7Filler("fill-0", nodeName(0, 0, 0), "4", false), r7Filler("fill-1", nodeName(0, 1, 0), "4", false)), Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		counts[out.shape(name)]++
		attempts += out.attempts
	}
	t.Logf("[%s] nodeSelector only r02: taskAttempts/run %.1f, placements: %s", r7Mode(), float64(attempts)/runs, r7Tally(counts))
}

// E: elastic gang and a partly running Job that scales up.
func TestR7EElasticAndScaleUp(t *testing.T) {
	// E1: minAvailable 2 of 4. r00 holds 2 more pods, r01 holds 1.
	{
		topo := buildProbeTopo(1, 2, 2, "8", "16Gi", nil)
		pg, pods := r7Job("je1", 4, 2, "4", "hard", 1, nil)
		tc := &uthelper.TestCommonStruct{Name: "e1", PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
			Pods: append(pods, r7Filler("f0", nodeName(0, 0, 1), "8", false), r7Filler("f1", nodeName(0, 1, 0), "4", false), r7Filler("f2", nodeName(0, 1, 1), "8", false)), Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		t.Logf("[%s] E1 elastic min 2 of 4, hard tier 1: ready=%v %q %s", r7Mode(), out.ready["c1/je1"], out.summary("je1"), out.counters)
	}
	// E1b: minAvailable 3 of 4, only 2 fit in any rack -> must stay pending.
	{
		topo := buildProbeTopo(1, 2, 2, "8", "16Gi", nil)
		pg, pods := r7Job("je1b", 4, 3, "4", "hard", 1, nil)
		tc := &uthelper.TestCommonStruct{Name: "e1b", PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
			Pods: append(pods, r7Filler("f0", nodeName(0, 0, 1), "8", false), r7Filler("f2", nodeName(0, 1, 1), "8", false)), Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		t.Logf("[%s] E1b elastic min 3 of 4, racks hold 2: ready=%v %q %s | FitError: %s", r7Mode(), out.ready["c1/je1b"], out.summary("je1b"), out.counters, out.fit["c1/je1b"])
	}
	// E2/E3: two pods of the Job run in r00 (rack now full); two new pods are pending.
	for _, tier := range []int{2, 1} {
		topo := buildProbeTopo(1, 2, 2, "8", "16Gi", nil)
		name := fmt.Sprintf("je2t%d", tier)
		pg, pods := r7Job(name, 2, 2, "4", "hard", tier, nil)
		pg.Status.Phase = schedulingv1.PodGroupRunning
		for i := 0; i < 2; i++ {
			pods = append(pods, util.BuildPod("c1", fmt.Sprintf("%s-run%d", name, i), nodeName(0, 0, 0), v1.PodRunning, api.BuildResourceList("4", "1Gi"), name,
				map[string]string{"volcano.sh/task-spec": "worker"}, nil))
		}
		tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
			Pods: append(pods, r7Filler("f0", nodeName(0, 0, 1), "8", false)), Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		t.Logf("[%s] E scale-up, 2 running in full r00, 2 pending, hard tier %d: %q %s | FitError: %s", r7Mode(), tier, out.summary(name+"-p"), out.counters, out.fit["c1/"+name])
	}
}

// F: the queue runs out of capability in the middle of a trial.
func TestR7FQueueCapability(t *testing.T) {
	enabled := true
	extra := map[string]framework.PluginBuilder{proportion.PluginName: proportion.New}
	opt := conf.PluginOption{Name: proportion.PluginName, EnabledQueueOrder: &enabled, EnabledAllocatable: &enabled}
	for _, c := range []struct {
		name          string
		tasks, minMem int
	}{{"strict 4 of 4 (needs 16 CPU, queue capability 8)", 4, 4}, {"elastic 2 of 4 (queue capability 8)", 4, 2}} {
		topo := buildProbeTopo(1, 3, 2, "8", "16Gi", nil)
		pg, pods := r7Job("jf", c.tasks, c.minMem, "4", "hard", 1, nil)
		queue := util.BuildQueue("q1", 1, api.BuildResourceList("8", "64Gi"))
		tc := &uthelper.TestCommonStruct{Name: "r7f", PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: []*schedulingv1.Queue{queue}}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(opt), extra, false)
		t.Logf("[%s] F %s: ready=%v %q %s | FitError: %s", r7Mode(), c.name, out.ready["c1/jf"], out.summary("jf"), out.counters, out.fit["c1/jf"])
	}
}

// G: two Jobs in one cycle want the same rack; only one rack can host the
// big one.
func TestR7GTwoJobsOneCycle(t *testing.T) {
	counts := map[string]int{}
	const runs = 16
	for i := 0; i < runs; i++ {
		// r00: 2 nodes x 8 (holds big: 4x4). r01: 1 node usable (other full) -> holds small only.
		topo := buildProbeTopo(1, 2, 2, "8", "16Gi", nil)
		small, smallPods := r7Job(fmt.Sprintf("a-small%02d", i), 2, 2, "4", "hard", 1, nil)
		big, bigPods := r7Job(fmt.Sprintf("b-big%02d", i), 4, 4, "4", "hard", 1, nil)
		tc := &uthelper.TestCommonStruct{Name: "r7g", PodGroups: []*schedulingv1.PodGroup{small, big, r7FillerPG()},
			Pods: append(append(smallPods, bigPods...), r7Filler("f0", nodeName(0, 1, 1), "8", false)), Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		counts[fmt.Sprintf("small:%s | big:%s", out.shape("a-small"), out.shape("b-big"))]++
	}
	t.Logf("[%s] G small(2x4) then big(4x4); r00 holds 4, r01 holds 2: %s", r7Mode(), r7Tally(counts))
}

// A4: the rack that can only pipeline the Job has the higher binpack score.
// r00: n0 runs 2 CPU and has a terminating 4-CPU pod (idle 2, future idle 6),
// n1 runs 2 CPU (idle 6). Aggregate used 8 + request 8 = 16 of 16 -> score max.
// r01 is empty -> lower score, but the Job would be Ready there.
func TestR7A4PipelinedRackScoresHigher(t *testing.T) {
	counts := map[string]int{}
	ready := 0
	var attempts int64
	const runs = 16
	for i := 0; i < runs; i++ {
		topo := buildProbeTopo(1, 2, 2, "8", "16Gi", nil)
		name := fmt.Sprintf("jp%02d", i)
		pg, pods := r7Job(name, 2, 2, "4", "hard", 1, nil)
		tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
			Pods: append(pods,
				r7Filler("run-0", nodeName(0, 0, 0), "2", false), r7Filler("rel-0", nodeName(0, 0, 0), "4", true),
				r7Filler("run-1", nodeName(0, 0, 1), "2", false)), Queues: probeQueue()}
		topo.apply(tc)
		out := r7Run(t, tc, probeTiers(), nil, false)
		counts[out.shape(name)]++
		if out.ready["c1/"+name] {
			ready++
		}
		attempts += out.attempts
	}
	t.Logf("[%s] A4 pipelining rack r00 has the higher score: jobReady %d/%d, taskAttempts/run %.1f, placements: %s", r7Mode(), ready, runs, float64(attempts)/runs, r7Tally(counts))
}

// H: scheduler configuration without the gang plugin (JobReady defaults to
// true): today a candidate that holds part of the Job is accepted.
func TestR7HNoGangPlugin(t *testing.T) {
	enabled := true
	tiers := []conf.Tier{{Plugins: []conf.PluginOption{
		{Name: "predicates", EnabledPredicate: &enabled},
		{Name: "network-topology-aware", EnabledNodeOrder: &enabled, EnabledHyperNodeOrder: &enabled, EnabledHyperNodeGradient: &enabled},
		{Name: probePluginName, EnabledPredicate: &enabled, EnabledNodeOrder: &enabled, EnabledHyperNodeOrder: &enabled},
	}}}
	topo := buildProbeTopo(1, 2, 2, "8", "16Gi", nil)
	pg, pods := r7Job("jh", 2, 2, "6", "hard", 1, nil)
	tc := &uthelper.TestCommonStruct{Name: "r7h", PodGroups: []*schedulingv1.PodGroup{pg, r7FillerPG()},
		Pods: append(pods, r7Filler("fill-0", nodeName(0, 0, 1), "4", false), r7Filler("fill-1", nodeName(0, 1, 1), "4", false)), Queues: probeQueue()}
	topo.apply(tc)
	out := r7Run(t, tc, tiers, nil, false)
	t.Logf("[%s] H no gang plugin, each rack holds 1 of 2 pods: %q %s | FitError: %s", r7Mode(), out.summary("jh"), out.counters, out.fit["c1/jh"])
}
