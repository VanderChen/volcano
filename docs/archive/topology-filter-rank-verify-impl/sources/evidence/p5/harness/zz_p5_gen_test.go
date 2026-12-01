package allocate

// Scratch harness of the P5 implementer (task 015). Not part of the commits.
// It is the generator of the P9 harness (evidence/p9/harness/zz_p9_gen_test.go)
// with another way to run a scenario (p5Run): the session runs on a scheduler
// cache with a status updater and an event recorder that record, so that the
// dump holds what the scheduler writes (the conditions and events of the
// PodGroups, the conditions and events of the pods, the number of status
// writes), and what the action logs at verbosity 5 is hashed into the dump.
// It uses only fixtures that exist at the starting commit 35370f0ce, so that
// the same file dumps the same scenarios on both trees.

import (
	"crypto/sha256"
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/priority"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// p5Status records what the scheduler writes of the status of PodGroups and pods.
type p5Status struct {
	util.FakeStatusUpdater
	mutex     sync.Mutex
	podGroups []string
	pods      []string
}

func (r *p5Status) UpdatePodGroup(podGroup *api.PodGroup) (*api.PodGroup, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	var conditions []string
	for _, condition := range podGroup.Status.Conditions {
		conditions = append(conditions, fmt.Sprintf("%s=%s reason %q message %q", condition.Type, condition.Status, condition.Reason, condition.Message))
	}
	r.podGroups = append(r.podGroups, fmt.Sprintf("    podgroup write %s: phase %s annotations %v conditions %v", podGroup.Name, podGroup.Status.Phase, podGroup.Annotations, conditions))
	return podGroup, nil
}

func (r *p5Status) UpdatePodStatus(pod *v1.Pod) (*v1.Pod, error) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	var conditions []string
	for _, condition := range pod.Status.Conditions {
		conditions = append(conditions, fmt.Sprintf("%s=%s reason %q message %q", condition.Type, condition.Status, condition.Reason, condition.Message))
	}
	r.pods = append(r.pods, fmt.Sprintf("    pod write %s: nominated %q conditions %v", pod.Name, pod.Status.NominatedNodeName, conditions))
	return pod, nil
}

// p5Events records the events of PodGroups and pods.
type p5Events struct {
	mutex  sync.Mutex
	events []string
}

func (r *p5Events) Event(object runtime.Object, eventType, reason, message string) {
	r.mutex.Lock()
	defer r.mutex.Unlock()
	name := "?"
	switch typed := object.(type) {
	case *v1.Pod:
		name = "pod " + typed.Name
	case *schedulingv1beta1.PodGroup:
		name = "podgroup " + typed.Name
	}
	r.events = append(r.events, fmt.Sprintf("    event %s: %s %s %q", name, eventType, reason, message))
}

func (r *p5Events) Eventf(object runtime.Object, eventType, reason, format string, args ...interface{}) {
	r.Event(object, eventType, reason, fmt.Sprintf(format, args...))
}

func (r *p5Events) AnnotatedEventf(object runtime.Object, _ map[string]string, eventType, reason, format string, args ...interface{}) {
	r.Eventf(object, eventType, reason, format, args...)
}

// p5Inspect, when set, looks at the action after it ran in a session.
var p5Inspect func(t *testing.T, action *Action, ssn *framework.Session, scenario p5Scenario)

// p5LogHeader is what klog puts before a message: severity, time, process and
// the place in the source, whose line numbers differ between the trees.
var p5LogHeader = regexp.MustCompile(`(?m)^[IWE]\d{4} [0-9:.]+ +\d+ (\S+?):\d+\] `)

// p5OptionsLine is the line that tells the search options of the action. The
// tree with the decision record has one key more in it.
var p5OptionsLine = regexp.MustCompile(`("Search options of the allocate action changed".*?) hyperNodeDecisionRecord=(true|false)`)

// p5UnstableLines are lines whose number, or whose content, differs between
// two runs of one binary on one scenario (measured on the starting commit):
// the comparisons that order jobs and subJobs are made in an order that
// follows the iteration of maps, and they log their arguments, and what they
// ask the job.
var p5UnstableLines = []string{
	"gang.go] Gang SubJobOrderFn: ", "gang.go] Gang JobOrderFn: ", "priority.go] Priority SubJobOrderFn: ",
	"job_info.go] Job ", `network_topology_aware.go] "hyperNode binpacking score calculation"`,
}

// p5NormalizeLogs makes what the action logged comparable between the trees
// and between runs: the header of a line keeps its file only, the UID of the
// session is replaced, the lines of p5UnstableLines are left out, and the
// lines are sorted, because the workers that check nodes log in no order.
func p5NormalizeLogs(logs string, session string) string {
	logs = p5LogHeader.ReplaceAllString(logs, "$1] ")
	logs = strings.ReplaceAll(logs, session, "<session>")
	if os.Getenv("P5_KEEP_OPTIONS_LINE") == "" {
		logs = p5OptionsLine.ReplaceAllString(logs, "$1")
	}
	var kept []string
	// P5_DROP_LINE names a line that one of the compared runs logs by design.
	drop := os.Getenv("P5_DROP_LINE")
lines:
	for _, line := range strings.Split(strings.TrimSuffix(logs, "\n"), "\n") {
		for _, unstable := range p5UnstableLines {
			if strings.HasPrefix(line, unstable) {
				continue lines
			}
		}
		if drop != "" && strings.Contains(line, drop) {
			continue
		}
		kept = append(kept, line)
	}
	sort.Strings(kept)
	return strings.Join(kept, "\n") + "\n"
}

type p5Policy struct {
	tier      int // 0: no network topology
	size      int
	subGroups int
	minGroups int
	cpu       int
	pool      []bool // by SubGroup: selects pool a
	extra     []int  // by SubGroup: pods beyond size
	priority  []int  // by SubGroup: priority of its pods (with the priority plugin)
}

type p5Job struct {
	name      string
	jobTier   int // 0 none; hard
	soft      bool
	minMember int // 0: all pods
	policies  []p5Policy
	loose     int // pods outside policies
	minRes    bool
	running   bool // the first SubGroup runs already (on the first nodes that hold it)
	leftover  bool // of a running first SubGroup, the pods beyond its size are pending
}

type p5Scenario struct {
	racksInZone  []int
	nodesPerRack int
	used         map[string]int
	terminating  map[string]int
	pool         map[string]bool // rack -> pool a
	tainted      map[string]bool
	jobs         []p5Job
	priority     bool // the priority plugin orders the subJobs
}

func (s p5Scenario) String() string {
	return fmt.Sprintf("racks=%v npr=%d used=%v term=%v pool=%v taint=%v priority=%t jobs=%+v", s.racksInZone, s.nodesPerRack, s.used, s.terminating, s.pool, s.tainted, s.priority, s.jobs)
}

// p5Options shapes the scenarios.
type p5Options struct {
	jobs        int  // at most
	terminating bool // pods that are terminating on about 1/6 of the nodes
	strictOnly  bool // every job needs every pod
	// priority: the priority plugin orders the subJobs, the pods of a SubGroup
	// have a priority of 0, 100 or 200, and half of the SubGroups have a pod
	// more than they are placed with. The draws are made only with the
	// option, so the scenarios without it are those of the earlier runs.
	priority bool
}

func p5Generate(random *rand.Rand, options p5Options) p5Scenario {
	s := p5Scenario{nodesPerRack: 1 + random.Intn(2), used: map[string]int{}, terminating: map[string]int{}, pool: map[string]bool{}, tainted: map[string]bool{}, priority: options.priority}
	for zone := 0; zone < 1+random.Intn(3); zone++ {
		s.racksInZone = append(s.racksInZone, 1+random.Intn(3))
	}
	for zone, racks := range s.racksInZone {
		for rack := 0; rack < racks; rack++ {
			s.pool[rackTreeRack(zone, rack)] = random.Intn(2) == 0
			s.tainted[rackTreeRack(zone, rack)] = random.Intn(10) == 0
			for node := 0; node < s.nodesPerRack; node++ {
				name := rackTreeNode(zone, rack, node)
				if random.Intn(3) > 0 {
					s.used[name] = random.Intn(8)
				}
				if options.terminating && random.Intn(6) == 0 {
					s.terminating[name] = 1 + random.Intn(3)
				}
			}
		}
	}
	for j := 0; j < 1+random.Intn(options.jobs); j++ {
		job := p5Job{name: fmt.Sprintf("job%d", j)}
		switch random.Intn(6) {
		case 0:
			job.jobTier = searchTestZoneTier
		case 1:
			job.jobTier, job.soft = searchTestZoneTier, true
		}
		pods := 0
		if random.Intn(5) > 0 {
			for p := 0; p < 1+random.Intn(2); p++ {
				policy := p5Policy{tier: random.Intn(3), size: 1 + random.Intn(2), subGroups: 1 + random.Intn(4), cpu: 1 + random.Intn(4)}
				policy.minGroups = policy.subGroups
				if !options.strictOnly && random.Intn(3) == 0 {
					policy.minGroups = random.Intn(policy.subGroups + 1)
				}
				for g := 0; g < policy.subGroups; g++ {
					policy.pool = append(policy.pool, random.Intn(3) == 0)
					extra := 0
					if !options.strictOnly && random.Intn(6) == 0 {
						extra = 1
					}
					if options.priority {
						policy.priority = append(policy.priority, []int{0, 0, 100, 200}[random.Intn(4)])
						if !options.strictOnly && random.Intn(2) == 0 {
							extra = 1
						}
					}
					policy.extra = append(policy.extra, extra)
					pods += policy.size + extra
				}
				job.policies = append(job.policies, policy)
			}
			if random.Intn(6) == 0 {
				job.loose = 1 + random.Intn(2)
			}
			job.running = !options.strictOnly && random.Intn(8) == 0
			job.leftover = job.running && random.Intn(2) == 0
		} else {
			job.loose = 1 + random.Intn(4)
			if job.jobTier == 0 {
				job.jobTier = searchTestRackTier + random.Intn(2)
			}
		}
		pods += job.loose
		if !options.strictOnly && random.Intn(3) == 0 {
			job.minMember = 1 + random.Intn(pods)
		}
		job.minRes = random.Intn(4) == 0
		s.jobs = append(s.jobs, job)
	}
	return s
}

func (s p5Scenario) fixture() searchFixture {
	tree := newRackTree(s.racksInZone, s.nodesPerRack, api.BuildResourceList("8", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	var pods []*v1.Pod
	for _, node := range tree.nodes {
		rack := tree.rackOfNode[node.Name]
		if s.pool[rack] {
			node.Labels = map[string]string{"pool": "a"}
		}
		if s.tainted[rack] {
			node.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
		}
		if used := s.used[node.Name]; used > 0 {
			pods = append(pods, searchTestOccupant(node.Name, api.BuildResourceList(strconv.Itoa(used), "1Gi")))
		}
		if cpu := s.terminating[node.Name]; cpu > 0 && s.used[node.Name]+cpu <= 8 {
			pod := util.BuildPod(searchTestNamespace, "terminating-"+node.Name, node.Name, v1.PodRunning, api.BuildResourceList(strconv.Itoa(cpu), "1Gi"), searchTestOccupantJob, nil, nil)
			now := metav1.Now()
			pod.DeletionTimestamp = &now
			pods = append(pods, pod)
		}
	}
	var podGroups []*schedulingv1beta1.PodGroup
	// runningCPU are the CPUs that the running pods of the jobs use, by node.
	runningCPU := map[string]int{}
	for _, job := range s.jobs {
		var policies []schedulingv1beta1.SubGroupPolicySpec
		var jobPods []*v1.Pod
		total, cpus := 0, 0
		group := 0
		for p, policy := range job.policies {
			name := fmt.Sprintf("p%d", p)
			mode := "hard"
			if policy.tier == 0 {
				mode = ""
			}
			spec := util.BuildSubGroupPolicyWithMinSubGroups(name, []string{"group"}, mode, policy.tier, int32(policy.size), int32(policy.minGroups))
			spec.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{"policy": name}}
			policies = append(policies, spec)
			for g := 0; g < policy.subGroups; g++ {
				var selector map[string]string
				if policy.pool[g] {
					selector = map[string]string{"pool": "a"}
				}
				for i := 0; i < policy.size+policy.extra[g]; i++ {
					pod := util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-%s-g%d-%d", job.name, name, group, i), "", v1.PodPending,
						api.BuildResourceList(strconv.Itoa(policy.cpu), "1Gi"), job.name,
						map[string]string{searchTestRoleLabel: name, "policy": name, "group": strconv.Itoa(group)}, selector)
					if len(policy.priority) > 0 && policy.priority[g] > 0 {
						pod.Spec.Priority = ptr.To(int32(policy.priority[g]))
					}
					jobPods = append(jobPods, pod)
					total++
					cpus += policy.cpu
				}
				group++
			}
		}
		for i := 0; i < job.loose; i++ {
			jobPods = append(jobPods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-loose-%d", job.name, i), "", v1.PodPending,
				api.BuildResourceList("1", "1Gi"), job.name, map[string]string{searchTestRoleLabel: "loose"}, nil))
			total++
			cpus++
		}
		if job.running && len(job.policies) > 0 {
			// The pods of the first SubGroup run on the first node that has room for them.
			first := job.policies[0]
			need := (first.size + first.extra[0]) * first.cpu
			for _, node := range tree.nodes {
				if s.tainted[tree.rackOfNode[node.Name]] || (first.pool[0] && !s.pool[tree.rackOfNode[node.Name]]) {
					continue
				}
				if 8-s.used[node.Name]-s.terminating[node.Name]-runningCPU[node.Name] >= need {
					run := first.size + first.extra[0]
					if job.leftover {
						run = first.size
					}
					for i := 0; i < run; i++ {
						jobPods[i].Spec.NodeName, jobPods[i].Status.Phase = node.Name, v1.PodRunning
					}
					runningCPU[node.Name] += run * first.cpu
					break
				}
			}
		}
		minMember := total
		if job.minMember > 0 {
			minMember = min(job.minMember, total)
		}
		mode := ""
		if job.jobTier > 0 {
			mode = "hard"
			if job.soft {
				mode = "soft"
			}
		}
		podGroup := util.BuildPodGroupWithSubGroupPolicy(job.name, searchTestNamespace, "", searchTestQueue, int32(minMember), nil,
			schedulingv1beta1.PodGroupInqueue, mode, job.jobTier, policies)
		if job.minRes {
			minResources := api.BuildResourceList(strconv.Itoa(cpus), fmt.Sprintf("%dGi", total))
			podGroup.Spec.MinResources = &minResources
		}
		podGroups = append(podGroups, podGroup)
		pods = append(pods, jobPods...)
	}
	fixture := searchFixture{tree: tree, podGroups: podGroups, pods: pods}
	if s.priority {
		fixture.tiers = searchTestTiers()
		fixture.tiers[0].Plugins = append([]conf.PluginOption{{Name: priority.PluginName, EnabledSubJobOrder: ptr.To(true)}}, fixture.tiers[0].Plugins...)
		fixture.plugins = map[string]framework.PluginBuilder{priority.PluginName: priority.New}
	}
	return fixture
}

// p5JobOutcome is what a session left of a job.
type p5JobOutcome struct {
	class  string // bound, waiting, nothing
	placed string // tasks with nodes
	report string
	state  string
	record string
}

type p5Outcome struct {
	jobs   map[string]p5JobOutcome
	nodes  string
	counts searchCallbackCounts
	// written is what the scheduler wrote when the session was closed, and
	// logs the number of lines and the hash of what the action logged.
	written string
	logs    string
	// logged is what the action logged, normalized.
	logged string
	// violations of hard topologies and of node capacity
	violations []string
}

// p5Resource lists a resource without the scalar resources of which it holds
// nothing: a task that was pipelined on a node and discarded leaves such an
// entry behind, with the retry and without it.
func p5Resource(resource *api.Resource) string {
	parts := []string{fmt.Sprintf("cpu %.0f", resource.MilliCPU), fmt.Sprintf("memory %.0f", resource.Memory)}
	names := make([]string, 0, len(resource.ScalarResources))
	for name, value := range resource.ScalarResources {
		if value != 0 {
			names = append(names, string(name))
		}
	}
	sort.Strings(names)
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s %.0f", name, resource.ScalarResources[v1.ResourceName(name)]))
	}
	return strings.Join(parts, ", ")
}

func p5DescribeRejections(rejections []unschedulable.Rejection, recorded bool) string {
	if !recorded {
		return "not recorded"
	}
	var lines []string
	for _, rejection := range rejections {
		tasks := make([]string, 0, len(rejection.Tasks))
		for _, task := range rejection.Tasks {
			tasks = append(tasks, string(task))
		}
		keys := make([]string, 0, len(rejection.HintKeys))
		for _, key := range rejection.HintKeys {
			keys = append(keys, string(key))
		}
		lines = append(lines, fmt.Sprintf("%s/%v tasks=%v keys=%v", rejection.Plugin, rejection.Source, tasks, keys))
	}
	sort.Strings(lines)
	return strings.Join(lines, " | ")
}

func p5Run(t *testing.T, logs *collectedLogs, s p5Scenario, keys ...string) p5Outcome {
	fixture := s.fixture()
	fake := &fakeUnschedulableCacheForAllocate{}
	callbacks := &searchCallbacks{}
	schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
	status, events := &p5Status{}, &p5Events{}
	schedulerCache.StatusUpdater, schedulerCache.Recorder = status, events
	uthelper.RegisterPlugins(searchPluginBuilders(callbacks))
	uthelper.RegisterPlugins(fixture.plugins)
	tiers := fixture.tiers
	if tiers == nil {
		tiers = searchTestTiers()
	}
	ssn := framework.OpenSession(schedulerCache, tiers, searchConfiguration(keys...), framework.WithUnschedulableJobCache(fake))
	session := string(ssn.UID)
	logs.take()
	action := New()
	action.Execute(ssn)
	logged := p5NormalizeLogs(logs.take(), session)
	if p5Inspect != nil {
		p5Inspect(t, action, ssn, s)
	}
	closeSession := func() {
		framework.CloseSession(ssn)
		cache.ShutdownMockSchedulerCache(schedulerCache)
		framework.CleanupPluginBuilders()
	}
	outcome := p5Outcome{jobs: map[string]p5JobOutcome{}, counts: callbacks.counts(), logged: logged}
	outcome.logs = fmt.Sprintf("  logs: %d lines, sha256 %x", strings.Count(logged, "\n"), sha256.Sum256([]byte(logged)))
	if os.Getenv("P5_KEEP_LOGS") != "" {
		outcome.logs += "\n" + logged
	}
	type jobState struct {
		class, placed, report, state string
	}
	states := map[string]jobState{}
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		if job.Name == searchTestOccupantJob {
			continue
		}
		var tasks, placed []string
		bound, held := 0, 0
		racks, zones := map[api.SubJobID]sets.Set[string]{}, map[api.SubJobID]sets.Set[string]{}
		jobZones := sets.New[string]()
		for _, task := range job.Tasks {
			reason, message, _ := job.TaskSchedulingReason(task.UID)
			tasks = append(tasks, fmt.Sprintf("    task %s: %s on %q pod %q nominated %q in %q: %s: %s", task.Name, task.Status, task.NodeName,
				task.Pod.Spec.NodeName, task.Pod.Status.NominatedNodeName, task.JobAllocatedHyperNode, reason, message))
			switch task.Status {
			case api.Binding:
				bound++
				placed = append(placed, task.Name+"="+task.NodeName)
			case api.Allocated, api.Pipelined:
				held++
				placed = append(placed, task.Name+"~"+task.NodeName)
			}
			if task.NodeName != "" {
				subJob := job.TaskToSubJob[task.UID]
				if racks[subJob] == nil {
					racks[subJob], zones[subJob] = sets.New[string](), sets.New[string]()
				}
				racks[subJob].Insert(fixture.tree.rackOfNode[task.NodeName])
				zones[subJob].Insert(fixture.tree.zoneOfNode(task.NodeName))
				jobZones.Insert(fixture.tree.zoneOfNode(task.NodeName))
			}
		}
		sort.Strings(tasks)
		sort.Strings(placed)
		class := "nothing"
		switch {
		case ssn.JobReady(job) && bound > 0:
			class = "bound"
		case bound+held > 0:
			class = "waiting"
		}
		for subJobID, used := range racks {
			subJob := job.SubJobs[subJobID]
			if subJob == nil {
				continue
			}
			// A soft topology is turned into a hard one of the top tier.
			hard, tier := subJob.IsHardTopologyMode()
			if !hard {
				continue
			}
			if tier == searchTestRackTier && used.Len() > 1 {
				outcome.violations = append(outcome.violations, fmt.Sprintf("%s uses racks %v", subJobID, sets.List(used)))
			} else if tier == searchTestZoneTier && zones[subJobID].Len() > 1 {
				outcome.violations = append(outcome.violations, fmt.Sprintf("%s uses zones %v", subJobID, sets.List(zones[subJobID])))
			}
		}
		if hard, tier := job.IsHardTopologyMode(); hard && tier <= searchTestZoneTier && jobZones.Len() > 1 {
			outcome.violations = append(outcome.violations, fmt.Sprintf("%s uses zones %v", id, sets.List(jobZones)))
		}
		var subJobs []string
		for _, subJobID := range sets.List(sets.KeySet(job.SubJobs)) {
			subJob := job.SubJobs[subJobID]
			subJobs = append(subJobs, fmt.Sprintf("    subJob %s: allocated %q nominated %q", subJobID, subJob.AllocatedHyperNode, subJob.NominatedHyperNode))
		}
		states[job.Name] = jobState{
			class: class, placed: strings.Join(placed, ","), report: job.FitError(),
			state: fmt.Sprintf("allocated %q dirty %t\n%s\n%s", job.AllocatedHyperNode, job.AllocatedHyperNodeDirty, strings.Join(subJobs, "\n"), strings.Join(tasks, "\n")),
		}
	}
	var nodes []string
	for _, name := range sets.List(sets.KeySet(ssn.Nodes)) {
		node := ssn.Nodes[name]
		nodes = append(nodes, fmt.Sprintf("  node %s: %d tasks idle %s used %s pipelined %s releasing %s", name, len(node.Tasks),
			p5Resource(node.Idle), p5Resource(node.Used), p5Resource(node.Pipelined), p5Resource(node.Releasing)))
		if node.Idle.MilliCPU < 0 {
			outcome.violations = append(outcome.violations, "node "+name+" is overcommitted")
		}
	}
	outcome.nodes = strings.Join(nodes, "\n")
	closeSession()
	// What the scheduler wrote when the session was closed. The pods are
	// updated by several workers, in no order.
	sort.Strings(status.pods)
	sort.Strings(status.podGroups)
	sort.Strings(events.events)
	written := append(append(append([]string{}, status.podGroups...), status.pods...), events.events...)
	for i, line := range written {
		written[i] = strings.ReplaceAll(line, session, "<session>")
	}
	outcome.written = strings.Join(written, "\n")
	for name, state := range states {
		rejections, recorded := fake.recorded[api.JobID(searchTestNamespace+"/"+name)]
		outcome.jobs[name] = p5JobOutcome{class: state.class, placed: state.placed, report: state.report, state: state.state, record: p5DescribeRejections(rejections, recorded)}
	}
	return outcome
}

func (o p5Outcome) dump() string {
	var lines []string
	for _, name := range sets.List(sets.KeySet(o.jobs)) {
		job := o.jobs[name]
		lines = append(lines, fmt.Sprintf("  job %s: %s; placed %s; %s\n  %s\n  record: %s", name, job.class, job.placed, job.report, job.state, job.record))
	}
	lines = append(lines, o.nodes, fmt.Sprintf("  counts %+v", o.counts), o.written, o.logs)
	return strings.Join(lines, "\n")
}

// p5KeySets are the argument sets that exist at the starting commit.
var p5KeySets = []struct {
	name string
	keys []string
}{
	{"tie", []string{conf.EnableDeterministicTieBreakKey}},
	{"tie+rank", []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}},
	{"tie+fit", []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey}},
	{"tie+rank+fit", []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey}},
	{"tie+rank+fit+sg", []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey, conf.EnableSubGroupJobRankVerifyKey}},
	{"all", []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey, conf.EnableSubGroupJobRankVerifyKey,
		conf.EnableHyperNodeQueueNodeFilterKey}},
}

func p5Env(name string, fallback int) int {
	if value, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return value
	}
	return fallback
}

// p5KeySetsOfEnv returns the argument sets named in P5_KEYSETS (indices,
// comma separated), or all of them.
func p5KeySetsOfEnv() []struct {
	name string
	keys []string
} {
	chosen := os.Getenv("P5_KEYSETS")
	if chosen == "" {
		return p5KeySets
	}
	var sets []struct {
		name string
		keys []string
	}
	for _, index := range strings.Split(chosen, ",") {
		i, err := strconv.Atoi(index)
		if err != nil {
			panic(err)
		}
		sets = append(sets, p5KeySets[i])
	}
	return sets
}

func p5EnvOptions() p5Options {
	return p5Options{jobs: p5Env("P5_JOBS", 1), terminating: p5Env("P5_TERMINATING", 1) == 1, strictOnly: p5Env("P5_STRICT", 0) == 1,
		priority: p5Env("P5_PRIORITY", 0) == 1}
}

// p5ExtraKeys returns the arguments named in P5_EXTRA_KEYS, separated by
// commas or spaces.
func p5ExtraKeys() []string {
	return strings.FieldsFunc(os.Getenv("P5_EXTRA_KEYS"), func(r rune) bool { return r == ',' || r == ' ' })
}

// TestP5Dump writes what every scenario leaves, for the argument sets of the
// starting commit, to the file P5_OUT. The arguments named in P5_EXTRA_KEYS
// are set in every session as well.
func TestP5Dump(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	random := rand.New(rand.NewSource(int64(p5Env("P5_SEED", 1))))
	options := p5EnvOptions()
	out, err := os.Create(os.Getenv("P5_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	skip := p5Env("P5_SKIP", 0)
	logs := collectLogs(t, strconv.Itoa(p5Env("P5_V", 5)))
	sessions := 0
	for i := 0; i < skip+p5Env("P5_N", 100); i++ {
		scenario := p5Generate(random, options)
		if i < skip {
			continue
		}
		fmt.Fprintf(out, "### scenario %d: %s\n", i, scenario)
		for _, keySet := range p5KeySetsOfEnv() {
			keys := append(p5ExtraKeys(), keySet.keys...)
			fmt.Fprintf(out, "## %s\n%s\n", keySet.name, p5Run(t, logs, scenario, keys...).dump())
			sessions++
		}
	}
	fmt.Printf("sessions %d\n", sessions)
}
