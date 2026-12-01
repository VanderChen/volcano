package allocate

// Scratch harness of the P9 implementer (task 015). Not part of the commits.
// It uses only fixtures that exist at the starting commit 1a520955f, so that
// the same file dumps the same scenarios on both trees.

import (
	"fmt"
	"hash/fnv"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/priority"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/util"
)

type p9Policy struct {
	tier      int // 0: no network topology
	size      int
	subGroups int
	minGroups int
	cpu       int
	pool      []bool // by SubGroup: selects pool a
	extra     []int  // by SubGroup: pods beyond size
	priority  []int  // by SubGroup: priority of its pods (with the priority plugin)
	mixed     bool   // the pods with an odd number have 1 CPU more and a role of their own
	// shuffled, with mixed: the names of the two pods of a SubGroup end with the same number, and their UIDs
	// are a hash of their names, so that the order in which a SubGroup handles its pods is not that of the names.
	shuffled bool
}

func (p p9Policy) podCPU(i int) int {
	if p.mixed && i%2 == 1 {
		return p.cpu + 1
	}
	return p.cpu
}

func (p p9Policy) podRole(name string, i int) string {
	if p.mixed && i%2 == 1 {
		return name + "-b"
	}
	return name
}

type p9Job struct {
	name      string
	jobTier   int // 0 none; hard
	soft      bool
	minMember int // 0: all pods
	policies  []p9Policy
	loose     int // pods outside policies
	minRes    bool
	running   bool // the first SubGroup runs already (on the first nodes that hold it)
	leftover  bool // of a running first SubGroup, the pods beyond its size are pending
	// nominated is the node that the pods of the first SubGroup are nominated to, when it has two pods or more
	// and does not run: the SubGroup is nominated to the rack of the node.
	nominated string
}

type p9Scenario struct {
	racksInZone  []int
	nodesPerRack int
	used         map[string]int
	terminating  map[string]int
	pool         map[string]bool // rack -> pool a
	tainted      map[string]bool
	jobs         []p9Job
	priority     bool // the priority plugin orders the subJobs
}

func (s p9Scenario) String() string {
	return fmt.Sprintf("racks=%v npr=%d used=%v term=%v pool=%v taint=%v priority=%t jobs=%+v", s.racksInZone, s.nodesPerRack, s.used, s.terminating, s.pool, s.tainted, s.priority, s.jobs)
}

// p9Options shapes the scenarios.
type p9Options struct {
	jobs        int  // at most
	terminating bool // pods that are terminating on about 1/6 of the nodes
	strictOnly  bool // every job needs every pod
	// priority: the priority plugin orders the subJobs, the pods of a SubGroup
	// have a priority of 0, 100 or 200, and half of the SubGroups have a pod
	// more than they are placed with. The draws are made only with the
	// option, so the scenarios without it are those of the earlier runs.
	priority bool
	// kinds: scenarios in which SubGroups of one kind and ties are common: the nodes have 0, 2, 4 or 6 CPUs in
	// use, every job has SubGroups, its first policy has 2 to 5 SubGroups with the same pods that select no pool,
	// and no SubGroup has a pod more than it is placed with. The draws differ from those without the option.
	kinds bool
	// mixed, with kinds: the SubGroups of the first policy of a job have two pods, the second with 1 CPU more
	// than the first and a role of its own, so that the nodes the pods of a SubGroup choose matter to the next.
	mixed bool
	// shuffled, with mixed: see p9Policy.shuffled. The scenarios are those of mixed.
	shuffled bool
	// nominated: about half of the jobs with SubGroups have their first SubGroup nominated to a node. The draws
	// are made only with the option.
	nominated bool
}

func p9Generate(random *rand.Rand, options p9Options) p9Scenario {
	s := p9Scenario{nodesPerRack: 1 + random.Intn(2), used: map[string]int{}, terminating: map[string]int{}, pool: map[string]bool{}, tainted: map[string]bool{}, priority: options.priority}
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
					if options.kinds {
						s.used[name] = 2 * (s.used[name] / 2)
					}
				}
				if options.terminating && random.Intn(6) == 0 {
					s.terminating[name] = 1 + random.Intn(3)
				}
			}
		}
	}
	for j := 0; j < 1+random.Intn(options.jobs); j++ {
		job := p9Job{name: fmt.Sprintf("job%d", j)}
		switch random.Intn(6) {
		case 0:
			job.jobTier = searchTestZoneTier
		case 1:
			job.jobTier, job.soft = searchTestZoneTier, true
		}
		pods := 0
		if random.Intn(5) > 0 || options.kinds {
			for p := 0; p < 1+random.Intn(2); p++ {
				policy := p9Policy{tier: random.Intn(3), size: 1 + random.Intn(2), subGroups: 1 + random.Intn(4), cpu: 1 + random.Intn(4)}
				if options.kinds && p == 0 {
					policy.subGroups = 2 + random.Intn(4)
					if options.mixed {
						policy.mixed, policy.size, policy.cpu = true, 2, 1+(policy.cpu-1)%3
						policy.shuffled = options.shuffled
					}
				}
				policy.minGroups = policy.subGroups
				if !options.strictOnly && random.Intn(3) == 0 {
					policy.minGroups = random.Intn(policy.subGroups + 1)
				}
				for g := 0; g < policy.subGroups; g++ {
					policy.pool = append(policy.pool, random.Intn(3) == 0 && !(options.kinds && p == 0))
					extra := 0
					if !options.strictOnly && random.Intn(6) == 0 && !options.kinds {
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
			if options.nominated && random.Intn(2) == 0 {
				zone := random.Intn(len(s.racksInZone))
				node := rackTreeNode(zone, random.Intn(s.racksInZone[zone]), random.Intn(s.nodesPerRack))
				if first := job.policies[0]; !job.running && first.size+first.extra[0] >= 2 {
					job.nominated = node
				}
			}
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

func (s p9Scenario) fixture() searchFixture {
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
					podName := fmt.Sprintf("%s-%s-g%d-%d", job.name, name, group, i)
					if policy.shuffled {
						podName = fmt.Sprintf("%s-%s-g%d%c-0", job.name, name, group, 'a'+i)
					}
					pod := util.BuildPod(searchTestNamespace, podName, "", v1.PodPending,
						api.BuildResourceList(strconv.Itoa(policy.podCPU(i)), "1Gi"), job.name,
						map[string]string{searchTestRoleLabel: policy.podRole(name, i), "policy": name, "group": strconv.Itoa(group)}, selector)
					if policy.shuffled {
						hash := fnv.New64a()
						hash.Write([]byte(podName))
						pod.UID = types.UID(fmt.Sprintf("%016x", hash.Sum64()))
					}
					if p == 0 && g == 0 && job.nominated != "" {
						pod.Status.NominatedNodeName = job.nominated
					}
					if len(policy.priority) > 0 && policy.priority[g] > 0 {
						pod.Spec.Priority = ptr.To(int32(policy.priority[g]))
					}
					jobPods = append(jobPods, pod)
					total++
					cpus += policy.podCPU(i)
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
			need := 0
			for i := 0; i < first.size+first.extra[0]; i++ {
				need += first.podCPU(i)
			}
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
						runningCPU[node.Name] += first.podCPU(i)
					}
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
	fixture.prepare = func(ssn *framework.Session) {
		for _, job := range ssn.Jobs {
			for _, subJob := range job.SubJobs {
				for _, task := range subJob.Tasks {
					if task.Pod != nil && task.Pod.Status.NominatedNodeName != "" && task.Pod.Spec.NodeName == "" {
						subJob.NominatedHyperNode = tree.rackOfNode[task.Pod.Status.NominatedNodeName]
					}
				}
			}
		}
	}
	if s.priority {
		fixture.tiers = searchTestTiers()
		fixture.tiers[0].Plugins = append([]conf.PluginOption{{Name: priority.PluginName, EnabledSubJobOrder: ptr.To(true)}}, fixture.tiers[0].Plugins...)
		fixture.plugins = map[string]framework.PluginBuilder{priority.PluginName: priority.New}
	}
	return fixture
}

// p9JobOutcome is what a session left of a job.
type p9JobOutcome struct {
	class  string // bound, waiting, nothing
	placed string // tasks with nodes
	report string
	state  string
	record string
}

type p9Outcome struct {
	jobs   map[string]p9JobOutcome
	nodes  string
	counts searchCallbackCounts
	// violations of hard topologies and of node capacity
	violations []string
}

// p9Resource lists a resource without the scalar resources of which it holds
// nothing: a task that was pipelined on a node and discarded leaves such an
// entry behind, with the retry and without it.
func p9Resource(resource *api.Resource) string {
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

func p9DescribeRejections(rejections []unschedulable.Rejection, recorded bool) string {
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

func p9Run(s p9Scenario, keys ...string) p9Outcome {
	fixture := s.fixture()
	fake := &fakeUnschedulableCacheForAllocate{}
	fixture.sessionOptions = []framework.SessionOption{framework.WithUnschedulableJobCache(fake)}
	callbacks := &searchCallbacks{}
	ssn, closeSession := fixture.run(callbacks, keys...)
	outcome := p9Outcome{jobs: map[string]p9JobOutcome{}, counts: callbacks.counts()}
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
			p9Resource(node.Idle), p9Resource(node.Used), p9Resource(node.Pipelined), p9Resource(node.Releasing)))
		if node.Idle.MilliCPU < 0 {
			outcome.violations = append(outcome.violations, "node "+name+" is overcommitted")
		}
	}
	outcome.nodes = strings.Join(nodes, "\n")
	closeSession()
	for name, state := range states {
		rejections, recorded := fake.recorded[api.JobID(searchTestNamespace+"/"+name)]
		outcome.jobs[name] = p9JobOutcome{class: state.class, placed: state.placed, report: state.report, state: state.state, record: p9DescribeRejections(rejections, recorded)}
	}
	return outcome
}

func (o p9Outcome) dump() string {
	var lines []string
	for _, name := range sets.List(sets.KeySet(o.jobs)) {
		job := o.jobs[name]
		lines = append(lines, fmt.Sprintf("  job %s: %s; placed %s; %s\n  %s\n  record: %s", name, job.class, job.placed, job.report, job.state, job.record))
	}
	lines = append(lines, o.nodes, fmt.Sprintf("  counts %+v", o.counts))
	return strings.Join(lines, "\n")
}

// p9KeySets are the argument sets that exist at the starting commit.
var p9KeySets = []struct {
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

func p9Env(name string, fallback int) int {
	if value, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return value
	}
	return fallback
}

// p9KeySetsOfEnv returns the argument sets named in P9_KEYSETS (indices,
// comma separated), or all of them.
func p9KeySetsOfEnv() []struct {
	name string
	keys []string
} {
	chosen := os.Getenv("P9_KEYSETS")
	if chosen == "" {
		return p9KeySets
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
		sets = append(sets, p9KeySets[i])
	}
	return sets
}

func p9EnvOptions() p9Options {
	return p9Options{jobs: p9Env("P9_JOBS", 1), terminating: p9Env("P9_TERMINATING", 1) == 1, strictOnly: p9Env("P9_STRICT", 0) == 1,
		priority: p9Env("P9_PRIORITY", 0) == 1, kinds: p9Env("P9_KINDS_FAMILY", 0) >= 1, mixed: p9Env("P9_KINDS_FAMILY", 0) >= 2, shuffled: p9Env("P9_KINDS_FAMILY", 0) == 3,
		nominated: p9Env("P9_NOMINATED", 0) == 1}
}

// TestP9Dump writes what every scenario leaves, for the argument sets of the
// starting commit, to the file P9_OUT. The arguments named in P9_EXTRA_KEYS
// are set in every session as well.
func TestP9Dump(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	random := rand.New(rand.NewSource(int64(p9Env("P9_SEED", 1))))
	options := p9EnvOptions()
	out, err := os.Create(os.Getenv("P9_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	skip := p9Env("P9_SKIP", 0)
	for i := 0; i < skip+p9Env("P9_N", 100); i++ {
		scenario := p9Generate(random, options)
		if i < skip {
			continue
		}
		fmt.Fprintf(out, "### scenario %d: %s\n", i, scenario)
		for _, keySet := range p9KeySetsOfEnv() {
			keys := append(strings.Fields(os.Getenv("P9_EXTRA_KEYS")), keySet.keys...)
			fmt.Fprintf(out, "## %s\n%s\n", keySet.name, p9Run(scenario, keys...).dump())
		}
	}
}
