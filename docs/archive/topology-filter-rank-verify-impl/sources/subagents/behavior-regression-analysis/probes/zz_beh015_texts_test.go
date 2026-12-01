/*
Probe of issue 015 (customer behavior and regression analyst). Test-only, never part of the Volcano tree.
It is added to pkg/scheduler/actions/allocate of a throwaway worktree with `go test -overlay`
(see ../scripts/run_probe015.sh) together with the harness of issue 004
(probes/common/zz_probe_harness_test.go, zz_probe_baseline_test.go).

It prints, for a handful of scenarios, the texts a user sees when a hard-topology Job cannot be
scheduled: the PodScheduled condition written for every pod, the Unschedulable condition written to
the PodGroup, and the Events. The same file runs on the unmodified start commit and on the
prototype; on the prototype the switches come from the VC_PROBE_* environment variables.

The texts are captured where the scheduler hands them to the API: a StatusUpdater that records
UpdatePodStatus / UpdatePodGroup, and an event recorder. Nothing is recomputed by the probe.
*/

package allocate

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/record"

	nodeshardv1alpha1 "volcano.sh/apis/pkg/apis/shard/v1alpha1"
	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// beh015NewAction builds the allocate action and a function that dumps what the action recorded
// about its decisions. The prototype-only file replaces it to attach a DecisionTrace.
var beh015NewAction = func() (*Action, func() []string) {
	return New(), func() []string { return nil }
}

// beh015Capture records what the scheduler writes through the StatusUpdater.
type beh015Capture struct {
	mu        sync.Mutex
	podConds  map[string]v1.PodCondition // pod name -> PodScheduled condition as written
	podWrites map[string]int
	pgConds   map[string][]string // podgroup name -> "type|status|reason|message" as written
	pgWrites  map[string]int
}

func newBeh015Capture() *beh015Capture {
	return &beh015Capture{
		podConds: map[string]v1.PodCondition{}, podWrites: map[string]int{},
		pgConds: map[string][]string{}, pgWrites: map[string]int{},
	}
}

func (c *beh015Capture) UpdatePodStatus(pod *v1.Pod) (*v1.Pod, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.podWrites[pod.Name]++
	for _, cond := range pod.Status.Conditions {
		if cond.Type == v1.PodScheduled {
			c.podConds[pod.Name] = cond
		}
	}
	return pod, nil
}

func (c *beh015Capture) UpdatePodGroup(pg *api.PodGroup) (*api.PodGroup, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pgWrites[pg.Name]++
	var conds []string
	for _, cond := range pg.Status.Conditions {
		conds = append(conds, fmt.Sprintf("type=%s status=%s reason=%s message=%q", cond.Type, cond.Status, cond.Reason, cond.Message))
	}
	c.pgConds[pg.Name] = conds
	return pg, nil
}

func (c *beh015Capture) UpdateQueueStatus(*api.QueueInfo) error { return nil }

func (c *beh015Capture) UpdateNodeShardStatus(ns *nodeshardv1alpha1.NodeShard) (*nodeshardv1alpha1.NodeShard, error) {
	return ns, nil
}

type beh015Session struct {
	ssn      *framework.Session
	capture  *beh015Capture
	recorder *record.FakeRecorder
	binder   *util.FakeBinder
	stop     chan struct{}
	closed   bool
}

// beh015Open mirrors uthelper.TestCommonStruct.createSchedulerCache, with a recording
// StatusUpdater and an event recorder that is large enough not to block.
func beh015Open(tc *uthelper.TestCommonStruct, tiers []conf.Tier, plugins map[string]framework.PluginBuilder) *beh015Session {
	s := &beh015Session{capture: newBeh015Capture(), recorder: record.NewFakeRecorder(4096), binder: util.NewFakeBinder(256), stop: make(chan struct{})}
	sc := cache.NewCustomMockSchedulerCache("beh015", s.binder, util.NewFakeEvictor(256), s.capture, nil, s.recorder)
	sc.Run(s.stop)
	sc.WaitForCacheSync(s.stop)
	for _, node := range tc.Nodes {
		sc.AddOrUpdateNode(node)
	}
	for _, pod := range tc.Pods {
		sc.AddPod(pod)
	}
	for _, pg := range tc.PodGroups {
		sc.AddPodGroupV1beta1(pg)
	}
	for _, queue := range tc.Queues {
		sc.AddQueueV1beta1(queue)
	}
	ready := new(atomic.Bool)
	ready.Store(true)
	for _, hni := range tc.HyperNodesMap {
		if hni.HyperNode == nil {
			continue
		}
		for _, member := range hni.HyperNode.Spec.Members {
			if member.Type != topologyv1alpha1.MemberTypeHyperNode || member.Selector.ExactMatch == nil {
				continue
			}
			child := member.Selector.ExactMatch.Name
			hni.Children.Insert(child)
			if childInfo, found := tc.HyperNodesMap[child]; found {
				childInfo.Parent = hni.Name
			}
		}
	}
	sc.HyperNodesInfo = api.NewHyperNodesInfoWithCache(tc.HyperNodesMap, tc.HyperNodesSetByTier, tc.HyperNodes, ready)
	uthelper.RegisterPlugins(plugins)
	s.ssn = framework.OpenSession(sc, tiers, nil)
	return s
}

func (s *beh015Session) close() {
	if s.closed {
		return
	}
	s.closed = true
	framework.CloseSession(s.ssn)
	framework.CleanupPluginBuilders()
	close(s.stop)
}

func (s *beh015Session) events() []string {
	var out []string
	for {
		select {
		case e := <-s.recorder.Events:
			out = append(out, e)
		default:
			return out
		}
	}
}

type beh015Scenario struct {
	name  string
	about string
	build func() *uthelper.TestCommonStruct
}

// beh015Rack lists the CPU already used on each of the four 8-CPU nodes of a rack.
func beh015Fill(rack int, used [4]int) []*v1.Pod {
	var pods []*v1.Pod
	for n, cpu := range used {
		if cpu == 0 {
			continue
		}
		pods = append(pods, util.BuildPod("c1", fmt.Sprintf("filler-r%02d-n%d", rack, n), nodeName(0, rack, n), v1.PodRunning,
			api.BuildResourceList(fmt.Sprintf("%d", cpu), "1Gi"), "filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil))
	}
	return pods
}

// beh015Case: one zone, four racks of four 8-CPU nodes; a Job of two 4-CPU pods that must stay
// inside one rack (hard, highestTierAllowed 1). minResources is set as the Job controller does.
func beh015Case(name string, used [4][4]int, taintedRack int) *uthelper.TestCommonStruct {
	topo := buildProbeTopo(1, 4, 4, "8", "16Gi", func(_, rack, _ int, n *v1.Node) {
		if rack == taintedRack {
			n.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
		}
	})
	fillerPG := util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)
	pg, pods := hardJob("job", 2, "4", "1Gi", 1, nil)
	minResources := api.BuildResourceList("8", "2Gi")
	pg.Spec.MinResources = &minResources
	for rack := range used {
		pods = append(pods, beh015Fill(rack, used[rack])...)
	}
	tc := &uthelper.TestCommonStruct{Name: name, PodGroups: []*schedulingv1.PodGroup{pg, fillerPG}, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return tc
}

var beh015Scenarios = []beh015Scenario{
	{
		name:  "i-every-rack-fragmented",
		about: "every rack has 8 idle CPU in total (passes the minResources check) but only 2 idle CPU per node: no rack can host even one 4-CPU pod",
		build: func() *uthelper.TestCommonStruct {
			return beh015Case("i", [4][4]int{{6, 6, 6, 6}, {6, 6, 6, 6}, {6, 6, 6, 6}, {6, 6, 6, 6}}, -1)
		},
	},
	{
		name:  "iii-one-of-two-fits-in-every-rack",
		about: "every rack has idle 4+2+2+0 CPU: one 4-CPU pod fits, the second does not; today the first pod is dry-run and reported Schedulable",
		build: func() *uthelper.TestCommonStruct {
			return beh015Case("iii", [4][4]int{{4, 6, 6, 8}, {4, 6, 6, 8}, {4, 6, 6, 8}, {4, 6, 6, 8}}, -1)
		},
	},
	{
		name:  "ii-a-top-ranked-rack-tainted-job-fits-elsewhere",
		about: "r03 is the fullest rack that still fits the Job (best bin-packing score) and all its nodes are tainted; r02, r01, r00 are emptier and fit",
		build: func() *uthelper.TestCommonStruct {
			return beh015Case("ii-a", [4][4]int{{0, 0, 0, 0}, {8, 0, 0, 0}, {8, 8, 0, 0}, {8, 8, 8, 0}}, 3)
		},
	},
	{
		name:  "ii-b-top-ranked-rack-tainted-others-fragmented",
		about: "r03 (idle 8+0+0+0, score 100) is tainted; r00/r01/r02 have idle 4+3+3+3, 4+3+3+2, 4+3+2+2: one pod fits, the second does not",
		build: func() *uthelper.TestCommonStruct {
			return beh015Case("ii-b", [4][4]int{{4, 5, 5, 5}, {4, 5, 5, 6}, {4, 5, 6, 6}, {0, 8, 8, 8}}, 3)
		},
	},
}

func beh015Switches() string {
	var on []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "VC_PROBE_") {
			on = append(on, kv)
		}
	}
	sort.Strings(on)
	if len(on) == 0 {
		return "<none>"
	}
	return strings.Join(on, " ")
}

// TestBeh015UserVisibleTexts prints the texts; it asserts nothing about them.
func TestBeh015UserVisibleTexts(t *testing.T) {
	t.Logf("switches: %s", beh015Switches())
	for _, sc := range beh015Scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Logf("scenario: %s", sc.about)
			counters := &probeCounters{}
			s := beh015Open(sc.build(), probeTiers(), probePluginBuilders(counters, nil))
			defer s.close()
			conf.EnabledActionMap = map[string]bool{"allocate": true}
			action, dump := beh015NewAction()
			action.Initialize()
			metricsBefore := beh015MetricSnapshot()
			action.Execute(s.ssn)
			metricDelta := beh015MetricDelta(metricsBefore, beh015MetricSnapshot())
			action.UnInitialize()

			job := s.ssn.Jobs["c1/job"]
			if job == nil {
				t.Fatalf("job c1/job not in session")
			}
			tasks := make([]*api.TaskInfo, 0, len(job.Tasks))
			for _, task := range job.Tasks {
				tasks = append(tasks, task)
			}
			sort.Slice(tasks, func(i, j int) bool { return tasks[i].Name < tasks[j].Name })
			for _, task := range tasks {
				t.Logf("after allocate: task %s status=%s node=%q", task.Name, task.Status, task.NodeName)
			}
			t.Logf("after allocate: JobFitErrors = %q", job.JobFitErrors)
			t.Logf("after allocate: FitError()   = %q", job.FitError())
			for _, line := range dump() {
				t.Logf("decision record (in memory only): %s", line)
			}
			for _, task := range tasks {
				t.Logf("nodes that preempt/reclaim would still consider for %s (FilterOutUnschedulableAndUnresolvableNodesForTask): %d of %d", task.Name, len(s.ssn.FilterOutUnschedulableAndUnresolvableNodesForTask(task)), len(s.ssn.NodeList))
			}
			t.Logf("plugin callbacks: %s", counters)
			for _, line := range metricDelta {
				t.Logf("metric changed during allocate: %s", line)
			}

			s.close()

			for _, task := range tasks {
				cond, written := s.capture.podConds[task.Name]
				if !written {
					t.Logf("POD %s: no PodScheduled condition written (status updates: %d)", task.Name, s.capture.podWrites[task.Name])
					continue
				}
				t.Logf("POD %s PodScheduled: status=%s reason=%s message=%q", task.Name, cond.Status, cond.Reason, cond.Message)
			}
			for _, cond := range s.capture.pgConds["job"] {
				t.Logf("PODGROUP job condition: %s", cond)
			}
			if len(s.capture.pgConds["job"]) == 0 {
				t.Logf("PODGROUP job: no condition written (status updates: %d)", s.capture.pgWrites["job"])
			}
			for _, e := range s.events() {
				if strings.Contains(e, "filler") {
					continue
				}
				t.Logf("EVENT: %s", e)
			}
			t.Logf("binds: %v", s.binder.Binds())
		})
	}
}

// beh015SetRound sets the tie round of the prototype (a package variable there). On the unmodified
// tree there is no round and the hook does nothing: ties are random.
var beh015SetRound = func(int) {}

// beh015RunOnce runs allocate once on a fresh session and returns the Unschedulable condition
// message written to the PodGroup and the PodScheduled messages written to the pods.
func beh015RunOnce(t *testing.T, sc beh015Scenario) (pgMessage string, podMessages map[string]string) {
	t.Helper()
	s := beh015Open(sc.build(), probeTiers(), probePluginBuilders(&probeCounters{}, nil))
	conf.EnabledActionMap = map[string]bool{"allocate": true}
	action, _ := beh015NewAction()
	action.Initialize()
	action.Execute(s.ssn)
	action.UnInitialize()
	s.close()
	for _, cond := range s.capture.pgConds["job"] {
		if strings.HasPrefix(cond, "type=Unschedulable") {
			pgMessage = cond[strings.Index(cond, "message="):]
		}
	}
	podMessages = map[string]string{}
	for name, cond := range s.capture.podConds {
		if strings.HasPrefix(name, "job-") {
			podMessages[name] = cond.Reason + ": " + cond.Message
		}
	}
	return pgMessage, podMessages
}

// TestBeh015MessageAcrossCycles answers: when nothing in the cluster changes, does the text written
// to the PodGroup and the pods stay the same from one scheduling cycle to the next? A different text
// means one PodGroup status update, one pod status update per pod and new Events in that cycle.
// Eight fresh sessions over the same input; on the prototype the tie round is 0..7, which is what a
// per-Job round ("number of earlier attempts") would be for a Job that stays unschedulable.
func TestBeh015MessageAcrossCycles(t *testing.T) {
	t.Logf("switches: %s", beh015Switches())
	for _, sc := range beh015Scenarios {
		if strings.HasPrefix(sc.name, "ii-a") {
			continue // the Job is scheduled
		}
		t.Run(sc.name, func(t *testing.T) {
			pgSeen := map[string][]int{}
			podSeen := map[string]map[string]bool{}
			for round := 0; round < 8; round++ {
				beh015SetRound(round)
				pg, pods := beh015RunOnce(t, sc)
				pgSeen[pg] = append(pgSeen[pg], round)
				for name, msg := range pods {
					if podSeen[name] == nil {
						podSeen[name] = map[string]bool{}
					}
					podSeen[name][msg] = true
				}
			}
			beh015SetRound(0)
			t.Logf("distinct PodGroup condition messages in 8 cycles: %d", len(pgSeen))
			msgs := make([]string, 0, len(pgSeen))
			for msg := range pgSeen {
				msgs = append(msgs, msg)
			}
			sort.Slice(msgs, func(i, j int) bool { return pgSeen[msgs[i]][0] < pgSeen[msgs[j]][0] })
			for _, msg := range msgs {
				t.Logf("  cycles %v: %s", pgSeen[msg], msg)
			}
			names := make([]string, 0, len(podSeen))
			for name := range podSeen {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				t.Logf("distinct PodScheduled messages of %s in 8 cycles: %d", name, len(podSeen[name]))
			}
		})
	}
}

// TestBeh015SwitchKeyRemovedFromConfig shows what today's precedent for action arguments
// (predicateErrorCacheEnable) does when the key is deleted from the scheduler configuration while
// the scheduler keeps running: the allocate Action is one object for the life of the process
// (framework.RegisterAction(allocate.New())), and Arguments.GetBool leaves the field untouched when
// the key is absent.
func TestBeh015SwitchKeyRemovedFromConfig(t *testing.T) {
	action := New()
	t.Logf("default: enablePredicateErrorCache=%t", action.enablePredicateErrorCache)
	for _, step := range []struct {
		name string
		conf []conf.Configuration
	}{
		{name: "cycle 1: key set to false", conf: []conf.Configuration{{Name: "allocate", Arguments: map[string]interface{}{conf.EnablePredicateErrCacheKey: false}}}},
		{name: "cycle 2: key deleted from the configuration", conf: nil},
		{name: "cycle 3: allocate has other arguments, key still absent", conf: []conf.Configuration{{Name: "allocate", Arguments: map[string]interface{}{"somethingElse": true}}}},
	} {
		tc := uthelper.TestCommonStruct{Name: step.name}
		tc.RegisterSession(nil, step.conf)
		tc.Run([]framework.Action{action})
		tc.Close()
		t.Logf("%s -> enablePredicateErrorCache=%t", step.name, action.enablePredicateErrorCache)
	}
}
