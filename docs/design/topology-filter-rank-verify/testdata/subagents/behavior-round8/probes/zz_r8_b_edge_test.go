/*
Round-8 behaviour analysis for issue 004, probes B-D: edge cases of the
ladder retry, what the retry contributes to the unschedulable-job cache, and
how many Jobs that fail after the ladder had an early stop.

Needs probes/common, history, prototype, prototype2, prototype2-ext,
prototype3, termination and the round-8 prototype patch.
*/

package allocate

import (
	"fmt"
	"os"
	"reflect"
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
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

type r8Mode struct {
	name   string
	budget int
	order  string
	rule   string
}

var (
	r8ModeNone   = r8Mode{name: "no retry"}
	r8ModeBudget = r8Mode{name: "budget 4", budget: 4, order: "reserve"}
	r8ModeLadder = r8Mode{name: "ladder", rule: "ladder"}
	r8ModeClass  = r8Mode{name: "class", rule: "class"}
	r8ModeSorted = r8Mode{name: "sorted", rule: "sorted"}
)

func (m r8Mode) action() *Action {
	a := modeRankedFit.action()
	a.repairBudget, a.repairOrder, a.repairRule = m.budget, m.order, m.rule
	return a
}

// r8Run is runProbe with session options and hooks before and after allocate.
func r8Run(tb testing.TB, tc *uthelper.TestCommonStruct, action *Action, opts []framework.SessionOption,
	before, after func(ssn *framework.Session)) *probeResult {
	tb.Helper()
	res := &probeResult{
		counters:       &probeCounters{},
		placed:         map[string]string{},
		jobFitErrors:   map[api.JobID]string{},
		fitError:       map[api.JobID]string{},
		nodesFitErrors: map[api.JobID]map[string]string{},
	}
	tc.Plugins = probePluginBuilders(res.counters, nil)
	ssn := tc.RegisterSession(probeTiers(), nil, opts...)
	if before != nil {
		before(ssn)
	}
	tc.Run([]framework.Action{action})
	for jobID, job := range ssn.Jobs {
		for _, task := range job.Tasks {
			if task.Pod == nil || task.Pod.Status.Phase != v1.PodPending || task.Status == api.Pending || task.NodeName == "" {
				continue
			}
			res.placed[task.Name] = fmt.Sprintf("%s(%s)", task.NodeName, task.Status)
		}
		res.jobFitErrors[jobID] = job.JobFitErrors
		res.fitError[jobID] = job.FitError()
		perTask := map[string]string{}
		for taskID, fitErrors := range job.NodesFitErrors {
			if fitErrors == nil {
				continue
			}
			name := string(taskID)
			if task := job.Tasks[taskID]; task != nil {
				name = task.Name
			}
			perTask[name] = fitErrors.Error()
		}
		res.nodesFitErrors[jobID] = perTask
	}
	if after != nil {
		after(ssn)
	}
	tc.Close()
	return res
}

func r8LogRepairs(t *testing.T, action *Action) {
	for _, repair := range action.trace.Repairs {
		t.Logf("        %s (task attempts %d)", repair, repair.TaskTrials)
	}
}

// r8CheckRepairs asserts what must hold for every rule that ends by itself.
func r8CheckRepairs(t *testing.T, label string, action *Action, subJobs int) {
	perContainer := map[string]int{}
	for _, repair := range action.trace.Repairs {
		perContainer[repair.Container]++
		seen := map[string]bool{}
		for _, id := range repair.Blocked {
			if seen[id] {
				t.Errorf("%s: %s listed twice as blocked in one retry", label, id)
			}
			seen[id] = true
		}
		seen = map[string]bool{}
		for _, id := range repair.First {
			if seen[id] {
				t.Errorf("%s: %s listed twice in the promoted set", label, id)
			}
			seen[id] = true
		}
	}
	if action.repairRule == "ladder" {
		for container, n := range perContainer {
			if n > subJobs {
				t.Errorf("%s: %d retries in %s, more than the %d SubJobs", label, n, container, subJobs)
			}
		}
		if len(action.trace.RepairBudgetExhausted) > 0 {
			t.Errorf("%s: ladder reported an unfinished search", label)
		}
	}
}

// B1: RT2 with the ladder. A Job that stays unschedulable shows the failure
// report of the normal search, whatever the retry rule.
func TestR8B1FailureReportAfterLadder(t *testing.T) {
	var baseFitError string
	var baseTasks map[string]string
	for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder, r8ModeClass, r8ModeSorted} {
		action := mode.action()
		res := rtRun(t, rtInfeasible(), action, nil)
		fitError, tasks := shortFitError(res.fitError["c1/job"]), res.nodesFitErrors["c1/job"]
		t.Logf("%s: placed %d/3; retries=%d; flagged search-incomplete=%v", mode.name, res.count("job-"), len(action.trace.Repairs), action.trace.RepairBudgetExhausted)
		t.Logf("    fitError: %s", fitError)
		names := make([]string, 0, len(tasks))
		for name := range tasks {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			t.Logf("    task fit error: %s: %s", name, tasks[name])
		}
		r8LogRepairs(t, action)
		r8CheckRepairs(t, mode.name, action, 3)
		seen := map[string]bool{}
		for _, repair := range action.trace.Repairs {
			key := repair.Container + ":" + strings.Join(repair.First, ",")
			if seen[key] {
				t.Errorf("%s: order [%s] was retried twice", mode.name, key)
			}
			seen[key] = true
		}
		if mode == r8ModeNone {
			baseFitError, baseTasks = fitError, tasks
			continue
		}
		if fitError != baseFitError || !reflect.DeepEqual(tasks, baseTasks) {
			t.Errorf("%s: failure report differs from the report without retries", mode.name)
		}
	}
}

// B2: RT3 with the ladder. Elastic Job (2 of 3 SubGroups): after a retry
// succeeds no SubJob keeps a placement recorded by a failed dry-run, and the
// second visit of the Job in the same cycle starts no retry.
func TestR8B2ElasticNoStaleDecision(t *testing.T) {
	for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder} {
		action := mode.action()
		var state []string
		res := rtRun(t, rtElastic(), action, func(ssn *framework.Session) {
			job := ssn.Jobs["c1/job"]
			ids := make([]string, 0, len(job.SubJobs))
			for id := range job.SubJobs {
				ids = append(ids, string(id))
			}
			sort.Strings(ids)
			for _, id := range ids {
				subJob := job.SubJobs[api.SubJobID(id)]
				placed := 0
				for _, task := range subJob.Tasks {
					if task.NodeName != "" {
						placed++
					}
				}
				state = append(state, fmt.Sprintf("%s AllocatedHyperNode=%q placed=%d", id, subJob.AllocatedHyperNode, placed))
				if placed == 0 && subJob.AllocatedHyperNode != "" {
					t.Errorf("%s: %s has no pod but AllocatedHyperNode=%q", mode.name, id, subJob.AllocatedHyperNode)
				}
			}
		})
		t.Logf("%s: placed %d/3 %v; retries=%d", mode.name, res.count("job-"), res.placed, len(action.trace.Repairs))
		r8LogRepairs(t, action)
		r8CheckRepairs(t, mode.name, action, 3)
		for _, line := range state {
			t.Logf("    %s", line)
		}
		if mode != r8ModeNone && res.count("job-") != 3 {
			t.Errorf("%s: placed %d/3; the optional pod fits rack b", mode.name, res.count("job-"))
		}
	}
}

// B3: RT1 with the ladder: the round in the tie key and the retry together.
func TestR8B3TieRoundWithLadder(t *testing.T) {
	const names, cycles = 16, 12
	defer func() { tieRound = 0 }()
	scenarios := []struct {
		name string
		gen  func(job string) *uthelper.TestCommonStruct
	}{
		{"SubJob-level tie", rtSubJobTie},
		{"node-level tie inside one unit", rtNodeTie},
	}
	for _, s := range scenarios {
		t.Logf("%s: %d job names, %d scheduling cycles each", s.name, names, cycles)
		t.Logf("| configuration | scheduled in the first cycle | scheduled within %d cycles | never scheduled | cycles until scheduled (mean / max) | retries started, all cycles |", cycles)
		t.Logf("|---|---|---|---|---|---|")
		for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder} {
			first, within, never, sum, worst, retries := 0, 0, 0, 0, 0, 0
			for j := 0; j < names; j++ {
				job := fmt.Sprintf("job%02d", j)
				scheduledAt := 0
				for cycle := 1; cycle <= cycles && scheduledAt == 0; cycle++ {
					tieRound = cycle - 1
					action := mode.action()
					res := rtRun(t, s.gen(job), action, nil)
					retries += len(action.trace.Repairs)
					switch got := res.count(job + "-"); got {
					case 2:
						scheduledAt = cycle
					case 0:
					default:
						t.Errorf("%s %s: partial gang placed (%d/2)", mode.name, job, got)
					}
				}
				if scheduledAt == 0 {
					never++
					continue
				}
				within++
				sum += scheduledAt
				worst = max(worst, scheduledAt)
				if scheduledAt == 1 {
					first++
				}
			}
			mean := "-"
			if within > 0 {
				mean = fmt.Sprintf("%.1f / %d", float64(sum)/float64(within), worst)
			}
			t.Logf("| ranked, tie key with round, %s | %d | %d | %d | %s | %d |", mode.name, first, within, never, mean, retries)
			if never > 0 {
				t.Errorf("%s / %s: %d jobs never scheduled", s.name, mode.name, never)
			}
		}
	}
}

// B4: a Job that needs every SubGroup because of MinSubGroups although
// minMember is below the number of tasks. The prototype tells a strict gang
// by minMember alone.
func TestR8B4StrictByMinSubGroups(t *testing.T) {
	for _, minMember := range []int32{3, 2} {
		for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder} {
			tc := rtInfeasible()
			for _, pg := range tc.PodGroups {
				if pg.Name == "job" {
					pg.Spec.MinMember = minMember
				}
			}
			action := mode.action()
			res := rtRun(t, tc, action, nil)
			t.Logf("minMember %d of 3 tasks, MinSubGroups 3, %s: placed %d/3; retries=%d; task attempts=%d", minMember, mode.name,
				res.count("job-"), len(action.trace.Repairs), res.counters.prePredicate.Load())
			r8LogRepairs(t, action)
			r8CheckRepairs(t, mode.name, action, 3)
			if res.count("job-") != 0 {
				t.Errorf("minMember %d, %s: placed %d pods of a Job without a legal placement", minMember, mode.name, res.count("job-"))
			}
		}
	}
}

// r8Surplus: SubGroup 0 has two pods although SubGroupSize is 1, so it comes
// back into the queue after its first pod. f1 (2 CPU) fits both racks, f2
// (2 CPU) only rack b; both must share one rack. The pinned SubGroup 1 needs
// 3 of the 4 CPU that are free in rack a. Rack a is half used and ranks first.
// Legal placement: pinned in rack a, f1 and f2 in rack b.
func r8Surplus(minMember int32) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 2, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack == 0 {
			n.Labels["only"] = "a"
			alloc := api.BuildResourceList("8", "16Gi", []api.ScalarResource{{Name: "pods", Value: "110"}}...)
			n.Status.Allocatable, n.Status.Capacity = alloc, alloc
		} else {
			n.Labels["only"] = "b"
		}
	})
	fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 0)}, "4", "1Gi")
	pg := util.BuildPodGroup("job", "c1", "q1", minMember, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(2)}
	f1 := util.BuildPod("c1", "job-f1", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "flexible", "idx": "0"}, nil)
	f2 := util.BuildPod("c1", "job-f2", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "flexible", "idx": "0"}, map[string]string{"only": "b"})
	pinned := util.BuildPod("c1", "job-pinned", "", v1.PodPending, api.BuildResourceList("3", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "pinned", "idx": "1"}, map[string]string{"only": "a"})
	tc := &uthelper.TestCommonStruct{Name: "surplus", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append([]*v1.Pod{f1, f2, pinned}, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// B5: a SubGroup that re-enters the queue with remaining tasks.
func TestR8B5SurplusSubGroupReenters(t *testing.T) {
	defer func() { tieRound = 0 }()
	for _, minMember := range []int32{3, 2} {
		for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder, r8ModeClass} {
			action := mode.action()
			res := rtRun(t, r8Surplus(minMember), action, nil)
			t.Logf("minMember %d of 3, %s: placed %d/3 %v; retries=%d", minMember, mode.name, res.count("job-"), res.placed, len(action.trace.Repairs))
			r8LogRepairs(t, action)
			r8CheckRepairs(t, mode.name, action, 2)
		}
	}
}

// r8Running: SubGroup 0 of the Job is already running in rack c. The pending
// SubGroups are the contention example: the flexible one is handled first and
// takes the only place of the pinned one. extraPinned adds a second pinned
// SubGroup, which makes the Job infeasible.
func r8Running(extraPinned bool) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 3, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack == 0 {
			n.Labels["only"] = "a"
		}
	})
	fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 0)}, "3", "1Gi")
	groups := int32(3)
	if extraPinned {
		groups = 4
	}
	pg := util.BuildPodGroup("job", "c1", "q1", groups, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(groups)}
	pods := []*v1.Pod{
		util.BuildPod("c1", "job-running", nodeName(0, 2, 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": "running", "idx": "0"}, nil),
		util.BuildPod("c1", "job-flexible", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": "flexible", "idx": "1"}, nil),
		util.BuildPod("c1", "job-pinned", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": "pinned", "idx": "2"}, map[string]string{"only": "a"}),
	}
	if extraPinned {
		pods = append(pods, util.BuildPod("c1", "job-pinned2", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": "pinned", "idx": "3"}, map[string]string{"only": "a"}))
	}
	tc := &uthelper.TestCommonStruct{Name: "running", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append(pods, fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

func r8HyperNodeState(ssn *framework.Session) string {
	job := ssn.Jobs["c1/job"]
	ids := make([]string, 0, len(job.SubJobs))
	for id := range job.SubJobs {
		ids = append(ids, string(id))
	}
	sort.Strings(ids)
	parts := []string{fmt.Sprintf("job=%q", job.AllocatedHyperNode)}
	for _, id := range ids {
		parts = append(parts, fmt.Sprintf("%s=%q", strings.TrimPrefix(id, "c1/job/"), job.SubJobs[api.SubJobID(id)].AllocatedHyperNode))
	}
	return strings.Join(parts, " ")
}

// B6: a Job with running pods (AllocatedHyperNode set before the cycle).
func TestR8B6JobWithRunningPods(t *testing.T) {
	for _, extraPinned := range []bool{false, true} {
		pending := 2
		if extraPinned {
			pending = 3
		}
		for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder} {
			action := mode.action()
			var before, after string
			res := r8Run(t, r8Running(extraPinned), action, nil,
				func(ssn *framework.Session) { before = r8HyperNodeState(ssn) },
				func(ssn *framework.Session) { after = r8HyperNodeState(ssn) })
			placed := res.count("job-")
			t.Logf("infeasible=%t, %s: placed %d/%d pending pods %v; retries=%d", extraPinned, mode.name, placed, pending, res.placed, len(action.trace.Repairs))
			t.Logf("    AllocatedHyperNode before: %s", before)
			t.Logf("    AllocatedHyperNode after:  %s", after)
			r8LogRepairs(t, action)
			r8CheckRepairs(t, mode.name, action, pending)
			if extraPinned {
				if placed != 0 {
					t.Errorf("%s: placed %d pods of a Job without a legal placement", mode.name, placed)
				}
				if before != after {
					t.Errorf("%s: a failed search changed AllocatedHyperNode", mode.name)
				}
			} else if mode != r8ModeNone && placed != pending {
				t.Errorf("%s: placed %d/%d", mode.name, placed, pending)
			}
		}
	}
}

// r8Releasing: neither rack has idle CPU; 1 CPU is being released in each.
// Both SubGroups can only wait for it (Pipeline). The pinned SubGroup must
// wait in rack a; the flexible one is handled first and the racks tie.
func r8Releasing() *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 2, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack == 0 {
			n.Labels["only"] = "a"
		}
	})
	fillerPG, fillers := fillerPods([]string{nodeName(0, 0, 0), nodeName(0, 1, 0)}, "3", "1Gi")
	var leaving []*v1.Pod
	for rack := 0; rack < 2; rack++ {
		pod := util.BuildPod("c1", fmt.Sprintf("filler-leaving-%d", rack), nodeName(0, rack, 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"), "filler",
			map[string]string{"volcano.sh/task-spec": "filler"}, nil)
		pod.DeletionTimestamp = &metav1.Time{Time: time.Now()}
		leaving = append(leaving, pod)
	}
	pg := util.BuildPodGroup("job", "c1", "q1", 2, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(2)}
	flexible := util.BuildPod("c1", "job-flexible", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "flexible", "idx": "0"}, nil)
	pinned := util.BuildPod("c1", "job-pinned", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), "job",
		map[string]string{"volcano.sh/task-spec": "pinned", "idx": "1"}, map[string]string{"only": "a"})
	tc := &uthelper.TestCommonStruct{Name: "releasing", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG},
		Pods: append(append([]*v1.Pod{flexible, pinned}, leaving...), fillers...), Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

// B7: the retry ends with a Pipeline-only result. The tie round decides
// which rack the flexible SubGroup takes in the normal search.
func TestR8B7PipelineOnly(t *testing.T) {
	defer func() { tieRound = 0 }()
	for round := 0; round < 6; round++ {
		for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder} {
			tieRound = round
			action := mode.action()
			var status []string
			var binds int
			res := r8Run(t, r8Releasing(), action, nil, nil, func(ssn *framework.Session) {
				job := ssn.Jobs["c1/job"]
				status = append(status, fmt.Sprintf("JobReady=%t JobPipelined=%t", ssn.JobReady(job), ssn.JobPipelined(job)))
				for _, task := range job.Tasks {
					if task.Status == api.Binding || task.Status == api.Bound {
						binds++
					}
				}
			})
			t.Logf("tie round %d, %s: %v; %v; bound=%d; retries=%d", round, mode.name, res.placed, status, binds, len(action.trace.Repairs))
			r8LogRepairs(t, action)
			r8CheckRepairs(t, mode.name, action, 2)
			if binds != 0 {
				t.Errorf("tie round %d, %s: %d pods bound although nothing is idle", round, mode.name, binds)
			}
		}
	}
}

// r8CacheScenario: X (3 CPU) may run on the pool nodes a0 and b0, Y (2 CPU)
// only on a0. a0 has 4 CPU free, b0 has `b0Free` (2: no legal placement; 3: X
// fits b0 once Y holds a0). X is handled first, rack a ranks first for it, it
// takes a0 and Y is blocked. With Y first, X finds 2 CPU on a0 and b0Free on
// b0. minResources of the PodGroup (5 CPU) is more than either rack has idle,
// so the zone is the only container of the whole Job.
func r8CacheScenario(b0Free int) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 2, 2, "4", "16Gi", func(_, rack, node int, n *v1.Node) {
		if node == 0 {
			n.Labels["pool"] = "p"
		}
		if rack == 0 && node == 0 {
			n.Labels["only"] = "a0"
		}
	})
	fillerPG := util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)
	var pods []*v1.Pod
	for node, used := range map[string]string{nodeName(0, 0, 1): "4", nodeName(0, 1, 0): fmt.Sprint(4 - b0Free), nodeName(0, 1, 1): "1500m"} {
		pods = append(pods, util.BuildPod("c1", "filler-"+node, node, v1.PodRunning, api.BuildResourceList(used, "1Gi"), "filler",
			map[string]string{"volcano.sh/task-spec": "filler"}, nil))
	}
	pg := util.BuildPodGroup("job", "c1", "q1", 2, nil, schedulingv1.PodGroupInqueue)
	pg.Spec.SubGroupPolicy = []schedulingv1.SubGroupPolicySpec{rtWorkerPolicy(2)}
	minResources := api.BuildResourceList("5", "2Gi")
	pg.Spec.MinResources = &minResources
	pods = append(pods,
		util.BuildPod("c1", "job-x", "", v1.PodPending, api.BuildResourceList("3", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": "x", "idx": "0"}, map[string]string{"pool": "p"}),
		util.BuildPod("c1", "job-y", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": "y", "idx": "1"}, map[string]string{"only": "a0"}))
	tc := &uthelper.TestCommonStruct{Name: "cache", PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

func r8Rejections(rejections []unschedulable.Rejection) []string {
	var lines []string
	for _, r := range rejections {
		tasks := make([]string, 0, len(r.Tasks))
		for _, id := range r.Tasks {
			tasks = append(tasks, string(id))
		}
		keys := make([]string, 0, len(r.HintKeys))
		for _, key := range r.HintKeys {
			keys = append(keys, string(key))
		}
		hint := "no keys (every event of this plugin wakes the Job)"
		if len(keys) > 0 {
			hint = strings.Join(keys, " ")
		}
		lines = append(lines, fmt.Sprintf("%s/%s tasks=[%s] keys: %s", r.Plugin, r.Source, strings.Join(tasks, " "), hint))
	}
	return lines
}

// C1: what the retries add to the record of the unschedulable-job cache.
// Run with and without the resource necessary condition (fit bound): with it
// the retry learns "X does not fit rack b" without a dry-run.
func TestR8C1CacheRecordAfterLadder(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	b0 := "pod-release/" + nodeName(0, 1, 0) + "/cpu"
	for _, fit := range []bool{false, true} {
		var baseFitError string
		var baseTasks map[string]string
		keysOf := map[string]map[string]bool{}
		for _, mode := range []r8Mode{r8ModeNone, r8ModeBudget, r8ModeLadder} {
			action := mode.action()
			action.fitBound = fit
			fakeCache := &fakeUnschedulableCacheForAllocate{}
			res := r8Run(t, r8CacheScenario(2), action, []framework.SessionOption{framework.WithUnschedulableJobCache(fakeCache)}, nil, nil)
			recorded := fakeCache.recorded["c1/job"]
			label := fmt.Sprintf("fit bound %t, %s", fit, mode.name)
			t.Logf("%s: placed %d/2; retries=%d; cache record: %d rejection(s)", label, res.count("job-"), len(action.trace.Repairs), len(recorded))
			r8LogRepairs(t, action)
			for _, line := range r8Rejections(recorded) {
				t.Logf("    %s", line)
			}
			t.Logf("    fitError: %s", shortFitError(res.fitError["c1/job"]))
			keys := map[string]bool{}
			for _, r := range recorded {
				for _, key := range r.HintKeys {
					keys[string(key)] = true
				}
				for _, id := range r.Tasks {
					keys["task:"+string(id)] = true
				}
			}
			keysOf[mode.name] = keys
			fitError, tasks := shortFitError(res.fitError["c1/job"]), res.nodesFitErrors["c1/job"]
			if mode == r8ModeNone {
				baseFitError, baseTasks = fitError, tasks
			} else if fitError != baseFitError || !reflect.DeepEqual(tasks, baseTasks) {
				t.Errorf("%s: failure report differs from the report without retries", label)
			}
			if res.count("job-") != 0 {
				t.Errorf("%s: placed %d pods of a Job without a legal placement", label, res.count("job-"))
			}
		}
		if keysOf[r8ModeNone.name][b0] {
			t.Errorf("fit bound %t: the run without retry already has %s; the scenario shows nothing", fit, b0)
		}
		for _, mode := range []r8Mode{r8ModeBudget, r8ModeLadder} {
			var added []string
			for key := range keysOf[mode.name] {
				if !keysOf[r8ModeNone.name][key] {
					added = append(added, key)
				}
			}
			sort.Strings(added)
			t.Logf("fit bound %t, %s adds to the record of the run without retry: %v", fit, mode.name, added)
			for key := range keysOf[r8ModeNone.name] {
				if !keysOf[mode.name][key] {
					t.Errorf("fit bound %t, %s: record lost %s", fit, mode.name, key)
				}
			}
			switch {
			case keysOf[mode.name][b0]:
			case fit:
				t.Logf("fit bound %t, %s: GAP: no key %s although freeing CPU there makes the retry succeed (C2); the retry skipped the domain by the resource necessary condition and the prototype writes no record for that", fit, mode.name, b0)
			default:
				t.Errorf("fit bound %t, %s: no key %s; freeing CPU there makes the retry succeed (C2)", fit, mode.name, b0)
			}
		}
	}
}

// C2: the same scenario after 1 CPU was freed on b0: the retry now succeeds,
// the normal search still fails. The key added in C1 is a real wake-up
// condition.
func TestR8C2ReleaseMakesRetrySucceed(t *testing.T) {
	for _, fit := range []bool{false, true} {
		for _, mode := range []r8Mode{r8ModeNone, r8ModeLadder} {
			action := mode.action()
			action.fitBound = fit
			res := r8Run(t, r8CacheScenario(3), action, nil, nil, nil)
			t.Logf("fit bound %t, %s after 1 CPU was freed on %s: placed %d/2 %v; retries=%d", fit, mode.name, nodeName(0, 1, 0), res.count("job-"), res.placed, len(action.trace.Repairs))
			r8LogRepairs(t, action)
			want := 0
			if mode == r8ModeLadder {
				want = 2
			}
			if res.count("job-") != want {
				t.Errorf("fit bound %t, %s: placed %d, want %d", fit, mode.name, res.count("job-"), want)
			}
		}
	}
}

// D1: of the Jobs that stay pending after the ladder, how many had a SubJob
// decision that stopped at the first candidate that verified while other
// candidates were left unevaluated. Under the rule of the design (4.4) such a
// Job gets the "not cacheable" mark whatever the retry did.
func TestR8D1EarlyStopAmongLadderFailures(t *testing.T) {
	family, found := r8Families()[os.Getenv("VC_R8_FAMILY")]
	if !found {
		t.Skip("set VC_R8_FAMILY")
	}
	for _, rule := range []r8Rule{r8None, r8Budget4, r8Ladder} {
		pending, pendingRetried, earlyStop, earlyStopRetried, exhausted := 0, 0, 0, 0, 0
		for _, seed := range family.seeds {
			scenario := family.gen(seed)
			res, action := runRound2(t, scenario.tc, modeRankedFit, round2{scope: family.scope, budget: rule.budget}, func(a *Action) {
				a.repairOrder, a.repairRule = rule.order, rule.rule
			}, nil)
			if len(jobPlacement(res)) == scenario.pods {
				continue
			}
			pending++
			stopped := false
			for _, record := range action.trace.Records {
				counts := record.Count()
				if counts[VerdictSelected] > 0 && counts[VerdictNotEvaluated] > 0 {
					stopped = true
					break
				}
			}
			if stopped {
				earlyStop++
			}
			if len(action.trace.Repairs) > 0 {
				pendingRetried++
				if stopped {
					earlyStopRetried++
				}
			}
			exhausted += len(action.trace.RepairBudgetExhausted)
		}
		t.Logf("%s, %s: pending Jobs %d, of them with an early stop %d; pending Jobs that retried %d, of them with an early stop %d; stopped by the budget %d",
			family.name, rule.name, pending, earlyStop, pendingRetried, earlyStopRetried, exhausted)
	}
}

// D2: Jobs that stay pending after the ladder in tie round 0, run again with
// nothing changed but the tie round. A Job that schedules in a later round
// needs no cluster event; keeping it in the unschedulable-job cache until an
// event or the watchdog delays it.
func TestR8D2LaterTieRounds(t *testing.T) {
	family, found := r8Families()[os.Getenv("VC_R8_FAMILY")]
	if !found {
		t.Skip("set VC_R8_FAMILY")
	}
	defer func() { tieRound = 0 }()
	const rounds = 4
	for _, rule := range []r8Rule{r8None, r8Budget4, r8Ladder} {
		pending, later, retriedPending, retriedLater := 0, 0, 0, 0
		var examples []string
		for _, seed := range family.seeds {
			tieRound = 0
			first := r8RunRule(t, family.gen(seed), family.scope, rule)
			if first.placed {
				continue
			}
			pending++
			if len(first.repairs) > 0 {
				retriedPending++
			}
			for round := 1; round < rounds; round++ {
				tieRound = round
				if o := r8RunRule(t, family.gen(seed), family.scope, rule); o.placed {
					later++
					if len(first.repairs) > 0 {
						retriedLater++
					}
					if len(examples) < 5 {
						examples = append(examples, fmt.Sprintf("seed %d in round %d", seed, round))
					}
					break
				}
			}
		}
		t.Logf("%s, %s: pending in round 0: %d, of them scheduled in rounds 1-%d with no other change: %d %v; pending after a retry in round 0: %d, of them scheduled later: %d",
			family.name, rule.name, pending, rounds-1, later, examples, retriedPending, retriedLater)
	}
}
