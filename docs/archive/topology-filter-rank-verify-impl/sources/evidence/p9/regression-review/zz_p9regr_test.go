package allocate

// Scratch harness of the P9 regression analyst (task 015). Never committed.
// It is copied into pkg/scheduler/actions/allocate/ of a detached worktree and
// uses only fixtures that exist at the starting commit 1a520955f, so that the
// same file runs the same scenarios on every tree (1a520955f, P9a, P9c, P9b).
// The argument of the retry is passed by its literal key: the starting commit
// has no constant for it and ignores it.

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/client-go/tools/record"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/klog/v2"
	fwk "k8s.io/kube-scheduler/framework"
	"k8s.io/utils/ptr"

	"volcano.sh/apis/pkg/apis/scheduling"
	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	grouptopologyaffinity "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	"volcano.sh/volcano/pkg/scheduler/plugins/nodegroup"
	"volcano.sh/volcano/pkg/scheduler/plugins/priority"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	regrRetryKey    = "subJobOrderRetryEnable"
	regrLedgerName  = "regr-ledger"
	regrTeamGroup   = "team"
	regrOtherGroup  = "other"
	regrAnchor      = "anchor"
	regrNodeCPU     = 8
	regrAnchorLabel = "app"
	regrAnchorApp   = "inference"
)

// ---------------------------------------------------------------- scenarios

type regrGroup struct {
	Cpus     []int    // request of every pod
	Roles    []string // role of every pod
	Pool     bool     // the pods select the nodes of pool a
	Priority int      // priority of the pods
}

type regrPolicy struct {
	Tier      int // 0: no network topology of its own, 1 rack, 2 zone
	Size      int
	MinGroups int
	Groups    []regrGroup
}

type regrJob struct {
	Name      string
	Mode      string // "", hard, soft (at the zone tier)
	MinMember int    // 0: all pods
	Policies  []regrPolicy
	Loose     int
	LooseTier int  // hard tier of a job without policies
	MinRes    bool // minResources = what all pods request
	Running   int  // pods of the first SubGroup that run already
	Anti      bool // required PodGroup anti-affinity at the zone tier
}

type regrScenario struct {
	Family       string
	RacksInZone  []int
	NodesPerRack int
	Used         map[string]int
	Terminating  map[string]int
	Pool         map[string]bool
	Tainted      map[string]bool
	Other        map[string]bool // nodes the queue cannot use
	AnchorZone   int             // -1: none
	Priority     bool            // the priority plugin is enabled
	Jobs         []regrJob
}

func (s regrScenario) String() string {
	encoded, _ := json.Marshal(s)
	return string(encoded)
}

// regrGenerate draws a scenario of a family: sub (SubGroup jobs), queue (the
// queue of the jobs can use a node group only) or anti (jobs that must stay
// out of the zone of another PodGroup, under a region).
func regrGenerate(random *rand.Rand, family string) regrScenario {
	if family == "kinds" {
		return regrGenerateKinds(random)
	}
	s := regrScenario{Family: family, NodesPerRack: 1 + random.Intn(2), Used: map[string]int{}, Terminating: map[string]int{},
		Pool: map[string]bool{}, Tainted: map[string]bool{}, Other: map[string]bool{}, AnchorZone: -1}
	if random.Intn(6) == 0 {
		s.NodesPerRack = 3
	}
	zones := 1 + random.Intn(3)
	if family == "anti" {
		zones = 2 + random.Intn(2)
	}
	for zone := 0; zone < zones; zone++ {
		s.RacksInZone = append(s.RacksInZone, 1+random.Intn(3))
	}
	if family == "anti" {
		s.AnchorZone = random.Intn(zones)
	}
	s.Priority = random.Intn(3) == 0
	for zone, racks := range s.RacksInZone {
		for rack := 0; rack < racks; rack++ {
			name := rackTreeRack(zone, rack)
			s.Pool[name] = random.Intn(2) == 0
			s.Tainted[name] = random.Intn(12) == 0
			for node := 0; node < s.NodesPerRack; node++ {
				nodeName := rackTreeNode(zone, rack, node)
				if random.Intn(3) > 0 {
					s.Used[nodeName] = random.Intn(regrNodeCPU)
				}
				if random.Intn(5) == 0 {
					s.Terminating[nodeName] = 1 + random.Intn(3)
				}
				if family == "queue" && random.Intn(4) == 0 {
					s.Other[nodeName] = true
				}
			}
		}
	}
	jobs := 1
	if random.Intn(2) == 0 {
		jobs = 2 + random.Intn(2)
	}
	for j := 0; j < jobs; j++ {
		job := regrJob{Name: fmt.Sprintf("job%d", j)}
		switch random.Intn(6) {
		case 0:
			job.Mode = "hard"
		case 1:
			job.Mode = "soft"
		}
		job.Anti = family == "anti" && random.Intn(3) > 0
		pods := 0
		if random.Intn(6) > 0 {
			for p := 0; p < 1+random.Intn(2); p++ {
				policy := regrPolicy{Tier: random.Intn(3), Size: 1 + random.Intn(2)}
				groups := 1 + random.Intn(4)
				cpu := 1 + random.Intn(4)
				mixed := policy.Size > 1 && random.Intn(4) == 0
				policy.MinGroups = groups
				if random.Intn(3) == 0 {
					policy.MinGroups = random.Intn(groups + 1)
				}
				for g := 0; g < groups; g++ {
					group := regrGroup{Pool: random.Intn(3) == 0}
					count := policy.Size
					if random.Intn(5) == 0 || (s.Priority && random.Intn(2) == 0) {
						count++
					}
					if s.Priority {
						group.Priority = []int{0, 0, 100, 200}[random.Intn(4)]
					}
					for i := 0; i < count; i++ {
						role, request := fmt.Sprintf("p%d", p), cpu
						if mixed && i == 1 {
							role, request = role+"-b", cpu+1
						}
						group.Cpus = append(group.Cpus, request)
						group.Roles = append(group.Roles, role)
					}
					pods += count
					policy.Groups = append(policy.Groups, group)
				}
				job.Policies = append(job.Policies, policy)
			}
			if random.Intn(6) == 0 {
				job.Loose = 1 + random.Intn(2)
			}
			if random.Intn(8) == 0 {
				first := job.Policies[0]
				job.Running = first.Size
				if random.Intn(2) == 0 {
					job.Running = len(first.Groups[0].Cpus)
				}
			}
		} else {
			job.Loose = 1 + random.Intn(4)
			job.LooseTier = searchTestRackTier + random.Intn(2)
		}
		pods += job.Loose
		if random.Intn(3) == 0 {
			job.MinMember = 1 + random.Intn(pods)
		}
		job.MinRes = random.Intn(4) == 0
		s.Jobs = append(s.Jobs, job)
	}
	return s
}

// regrGenerateKinds draws a scenario of the family kinds: the SubGroups of a
// policy have the same pods (same requests, roles and node selector), so that
// they are of one kind for the retry, on racks of two or three nodes that are
// filled unevenly. In half of the policies with two pods the pods differ in
// size, which is where an order that is tried once for a kind can miss a
// placement. The draws are separate from those of the other families.
func regrGenerateKinds(random *rand.Rand) regrScenario {
	s := regrScenario{Family: "kinds", NodesPerRack: 2 + random.Intn(2), Used: map[string]int{}, Terminating: map[string]int{},
		Pool: map[string]bool{}, Tainted: map[string]bool{}, Other: map[string]bool{}, AnchorZone: -1}
	for zone := 0; zone < 1+random.Intn(2); zone++ {
		s.RacksInZone = append(s.RacksInZone, 2+random.Intn(3))
	}
	for zone, racks := range s.RacksInZone {
		for rack := 0; rack < racks; rack++ {
			s.Pool[rackTreeRack(zone, rack)] = random.Intn(2) == 0
			for node := 0; node < s.NodesPerRack; node++ {
				name := rackTreeNode(zone, rack, node)
				if random.Intn(4) > 0 {
					s.Used[name] = random.Intn(regrNodeCPU)
				}
				if random.Intn(8) == 0 {
					s.Terminating[name] = 1 + random.Intn(2)
				}
			}
		}
	}
	jobs := 1
	if random.Intn(4) == 0 {
		jobs = 2
	}
	for j := 0; j < jobs; j++ {
		job := regrJob{Name: fmt.Sprintf("job%d", j)}
		if random.Intn(6) == 0 {
			job.Mode = "hard"
		}
		pods := 0
		for p := 0; p < 1+random.Intn(2); p++ {
			policy := regrPolicy{Size: 1 + random.Intn(2)}
			if random.Intn(4) > 0 {
				policy.Tier = 1 + random.Intn(2)
			}
			groups := 1 + random.Intn(3)
			if p == 0 {
				groups = 2 + random.Intn(4)
			}
			cpu := 1 + random.Intn(3)
			second := cpu
			if policy.Size == 2 && random.Intn(2) == 0 {
				second = cpu + 1 + random.Intn(2)
			}
			pool := random.Intn(3) == 0
			policy.MinGroups = groups
			if random.Intn(4) == 0 {
				policy.MinGroups = random.Intn(groups + 1)
			}
			for g := 0; g < groups; g++ {
				group := regrGroup{Pool: pool}
				for i := 0; i < policy.Size; i++ {
					role, request := fmt.Sprintf("p%d", p), cpu
					if i == 1 && second != cpu {
						role, request = role+"-b", second
					}
					group.Cpus = append(group.Cpus, request)
					group.Roles = append(group.Roles, role)
				}
				pods += policy.Size
				policy.Groups = append(policy.Groups, group)
			}
			job.Policies = append(job.Policies, policy)
		}
		if random.Intn(4) == 0 {
			job.MinMember = 1 + random.Intn(pods)
		}
		job.MinRes = random.Intn(5) == 0
		s.Jobs = append(s.Jobs, job)
	}
	return s
}

// regrLedger is a plugin that only listens to the allocate and deallocate
// events, as the network-topology-aware plugin does for the resources in use
// of the HyperNodes: it keeps, by node, the CPUs of the tasks the plugins were
// told are allocated there, and notes every event that does not pair.
type regrLedger struct {
	mu         sync.Mutex
	held       map[api.TaskID]string
	cpu        map[string]float64
	violations []string
	// bound are the tasks that the last session described left binding, with
	// their nodes and CPUs: what the plugins of the next session on the same
	// cache start from.
	bound    map[api.TaskID]string
	boundCPU map[api.TaskID]float64
}

// carry makes the ledger hold what the last session left binding, and nothing
// else: what a session holds without binding it is given back when it closes.
func (l *regrLedger) carry() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.held, l.cpu = map[api.TaskID]string{}, map[string]float64{}
	for id, node := range l.bound {
		l.held[id] = node
		l.cpu[node] += l.boundCPU[id]
	}
}

func (l *regrLedger) Name() string { return regrLedgerName }

func (l *regrLedger) OnSessionOpen(ssn *framework.Session) {
	ssn.AddEventHandler(&framework.EventHandler{
		AllocateFunc: func(event *framework.Event) {
			l.mu.Lock()
			defer l.mu.Unlock()
			task := event.Task
			if node, found := l.held[task.UID]; found {
				l.violations = append(l.violations, fmt.Sprintf("%s allocated on %s while held on %s", task.Name, task.NodeName, node))
			}
			l.held[task.UID] = task.NodeName
			l.cpu[task.NodeName] += task.Resreq.MilliCPU
		},
		DeallocateFunc: func(event *framework.Event) {
			l.mu.Lock()
			defer l.mu.Unlock()
			task := event.Task
			node, found := l.held[task.UID]
			if !found {
				l.violations = append(l.violations, fmt.Sprintf("%s deallocated on %s without being held", task.Name, task.NodeName))
				return
			}
			if node != task.NodeName {
				l.violations = append(l.violations, fmt.Sprintf("%s deallocated on %s, was allocated on %s", task.Name, task.NodeName, node))
			}
			delete(l.held, task.UID)
			l.cpu[task.NodeName] -= task.Resreq.MilliCPU
		},
	})
}

func (l *regrLedger) OnSessionClose(*framework.Session) {}

func newRegrLedger() *regrLedger {
	return &regrLedger{held: map[api.TaskID]string{}, cpu: map[string]float64{}}
}

// regrBuilt is a scenario turned into objects.
type regrBuilt struct {
	fixture searchFixture
	ledger  *regrLedger
	// occupants are the running pods that fill nodes, which a multi-session
	// run can delete.
	occupants []*v1.Pod
}

func (s regrScenario) build(usableRegion bool) regrBuilt {
	tree := newRackTree(s.RacksInZone, s.NodesPerRack, api.BuildResourceList(strconv.Itoa(regrNodeCPU), "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	if s.Family == "anti" {
		tree.addRegion()
	}
	built := regrBuilt{ledger: newRegrLedger()}
	var pods []*v1.Pod
	anchorNode := ""
	if s.AnchorZone >= 0 {
		anchorNode = rackTreeNode(s.AnchorZone, 0, 0)
	}
	free := map[string]int{}
	for _, node := range tree.nodes {
		rack := tree.rackOfNode[node.Name]
		node.Labels = map[string]string{}
		if s.Pool[rack] {
			node.Labels["pool"] = "a"
		}
		if s.Family == "queue" {
			node.Labels[schedulingv1beta1.NodeGroupNameKey] = regrTeamGroup
			if s.Other[node.Name] {
				node.Labels[schedulingv1beta1.NodeGroupNameKey] = regrOtherGroup
			}
		}
		if s.Tainted[rack] {
			node.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
		}
		used := s.Used[node.Name]
		if node.Name == anchorNode {
			used = min(used, regrNodeCPU-1)
		}
		if used > 0 {
			pod := searchTestOccupant(node.Name, api.BuildResourceList(strconv.Itoa(used), "1Gi"))
			pods = append(pods, pod)
			built.occupants = append(built.occupants, pod)
		}
		total := used
		if node.Name == anchorNode {
			total++
		}
		if cpu := s.Terminating[node.Name]; cpu > 0 && total+cpu <= regrNodeCPU {
			pod := util.BuildPod(searchTestNamespace, "terminating-"+node.Name, node.Name, v1.PodRunning, api.BuildResourceList(strconv.Itoa(cpu), "1Gi"), searchTestOccupantJob, nil, nil)
			now := metav1.Now()
			pod.DeletionTimestamp = &now
			pods = append(pods, pod)
			total += cpu
		}
		free[node.Name] = regrNodeCPU - total
	}
	var podGroups []*schedulingv1beta1.PodGroup
	if anchorNode != "" {
		anchor := util.BuildPodGroup(regrAnchor, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
		anchor.Labels = map[string]string{regrAnchorLabel: regrAnchorApp}
		podGroups = append(podGroups, anchor)
		pods = append(pods, util.BuildPod(searchTestNamespace, regrAnchor+"-0", anchorNode, v1.PodRunning, api.BuildResourceList("1", "1Gi"), regrAnchor, nil, nil))
	}
	for _, job := range s.Jobs {
		var policies []schedulingv1beta1.SubGroupPolicySpec
		var jobPods []*v1.Pod
		total, cpus, group := 0, 0, 0
		for p, policy := range job.Policies {
			name := fmt.Sprintf("p%d", p)
			spec := schedulingv1beta1.SubGroupPolicySpec{
				Name:           name,
				LabelSelector:  &metav1.LabelSelector{MatchLabels: map[string]string{"policy": name}},
				MatchLabelKeys: []string{"group"},
				SubGroupSize:   ptr.To(int32(policy.Size)),
				MinSubGroups:   ptr.To(int32(policy.MinGroups)),
			}
			if policy.Tier > 0 {
				spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(policy.Tier)}
			}
			policies = append(policies, spec)
			for _, g := range policy.Groups {
				var selector map[string]string
				if g.Pool {
					selector = map[string]string{"pool": "a"}
				}
				for i, cpu := range g.Cpus {
					pod := util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-%s-g%d-%d", job.Name, name, group, i), "", v1.PodPending,
						api.BuildResourceList(strconv.Itoa(cpu), "1Gi"), job.Name,
						map[string]string{searchTestRoleLabel: g.Roles[i], "policy": name, "group": strconv.Itoa(group)}, selector)
					if g.Priority > 0 {
						pod.Spec.Priority = ptr.To(int32(g.Priority))
					}
					jobPods = append(jobPods, pod)
					total++
					cpus += cpu
				}
				group++
			}
		}
		for i := 0; i < job.Loose; i++ {
			jobPods = append(jobPods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-loose-%d", job.Name, i), "", v1.PodPending,
				api.BuildResourceList("1", "1Gi"), job.Name, map[string]string{searchTestRoleLabel: "loose"}, nil))
			total++
			cpus++
		}
		if job.Running > 0 && len(job.Policies) > 0 {
			// The pods run on the first node that holds them and that the
			// job may use.
			first := job.Policies[0].Groups[0]
			need := 0
			for _, cpu := range first.Cpus[:job.Running] {
				need += cpu
			}
			for _, node := range tree.nodes {
				rack := tree.rackOfNode[node.Name]
				if s.Tainted[rack] || (first.Pool && !s.Pool[rack]) || s.Other[node.Name] || free[node.Name] < need {
					continue
				}
				if job.Anti && s.AnchorZone >= 0 && tree.zoneOfNode(node.Name) == rackTreeZone(s.AnchorZone) {
					continue
				}
				for i := 0; i < job.Running; i++ {
					jobPods[i].Spec.NodeName, jobPods[i].Status.Phase = node.Name, v1.PodRunning
				}
				free[node.Name] -= need
				break
			}
		}
		minMember := total
		if job.MinMember > 0 {
			minMember = min(job.MinMember, total)
		}
		podGroup := util.BuildPodGroup(job.Name, searchTestNamespace, searchTestQueue, int32(minMember), nil, schedulingv1beta1.PodGroupInqueue)
		podGroup.Spec.SubGroupPolicy = policies
		switch {
		case job.Mode != "":
			podGroup.Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{Mode: schedulingv1beta1.NetworkTopologyMode(job.Mode), HighestTierAllowed: ptr.To(searchTestZoneTier)}
		case job.LooseTier > 0:
			podGroup.Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(job.LooseTier)}
		}
		if job.MinRes {
			minResources := api.BuildResourceList(strconv.Itoa(cpus), fmt.Sprintf("%dGi", total))
			podGroup.Spec.MinResources = &minResources
		}
		if job.Anti {
			podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
		}
		podGroups = append(podGroups, podGroup)
		pods = append(pods, jobPods...)
	}
	tiers := searchTestTiers()
	plugins := map[string]framework.PluginBuilder{regrLedgerName: func(framework.Arguments) framework.Plugin { return built.ledger }}
	if s.Priority {
		tiers[0].Plugins = append([]conf.PluginOption{{Name: priority.PluginName, EnabledJobOrder: ptr.To(true), EnabledTaskOrder: ptr.To(true),
			EnabledSubJobOrder: ptr.To(true)}}, tiers[0].Plugins...)
		plugins[priority.PluginName] = priority.New
	}
	fixture := searchFixture{tree: tree, podGroups: podGroups, pods: pods}
	if s.Family == "queue" {
		fixture.queue = util.BuildQueue(searchTestQueue, 1, nil)
		fixture.queue.Spec.Affinity = &schedulingv1beta1.Affinity{
			NodeGroupAffinity: &schedulingv1beta1.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{regrTeamGroup}},
		}
		tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
		plugins[nodegroup.PluginName] = nodegroup.New
	}
	if s.Family == "anti" {
		tiers[1].Plugins = append(tiers[1].Plugins, antiAffinityTestOption(usableRegion))
		plugins[grouptopologyaffinity.PluginName] = grouptopologyaffinity.New
	}
	tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: regrLedgerName})
	fixture.tiers, fixture.plugins = tiers, plugins
	built.fixture = fixture
	return built
}

// ---------------------------------------------------------------- key sets

type regrKeySet struct {
	name         string
	keys         []string
	usableRegion bool
}

var regrKeySets = []regrKeySet{
	{name: "tie", keys: []string{conf.EnableDeterministicTieBreakKey}},
	{name: "tie+rank+fit", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey}},
	{name: "tie+rank+fit+sg", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey,
		conf.EnableSubGroupJobRankVerifyKey}},
	{name: "all", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey,
		conf.EnableSubGroupJobRankVerifyKey, conf.EnableHyperNodeQueueNodeFilterKey}, usableRegion: true},
}

func regrEnv(name string, fallback int) int {
	if value, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return value
	}
	return fallback
}

func regrKeySetsOfEnv() []regrKeySet {
	chosen := os.Getenv("REGR_KEYSETS")
	if chosen == "" {
		return regrKeySets
	}
	var keySets []regrKeySet
	for _, index := range strings.Split(chosen, ",") {
		i, err := strconv.Atoi(index)
		if err != nil {
			panic(err)
		}
		keySets = append(keySets, regrKeySets[i])
	}
	return keySets
}

// ---------------------------------------------------------------- logs

// regrLogs keeps the log lines that match keep, or all lines, while on.
type regrLogs struct {
	mu    sync.Mutex
	on    atomic.Bool
	all   bool
	lines []string
}

var regrRetryLine = regexp.MustCompile(`with other orders of its subJobs ended" job="([^"]+)" hyperNode="([^"]+)" retries=(\d+) endReason="([^"]+)".* kinds=(\d+) maxSteps=(\d+)`)

func (l *regrLogs) Write(p []byte) (int, error) {
	if !l.on.Load() {
		return len(p), nil
	}
	if !l.all && !bytes.Contains(p, []byte("with other orders of its subJobs ended")) {
		return len(p), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		l.lines = append(l.lines, line)
	}
	return len(p), nil
}

func (l *regrLogs) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := l.lines
	l.lines = nil
	return lines
}

func regrCollectLogs(t *testing.T, verbosity string, all bool) *regrLogs {
	t.Helper()
	flags := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(flags)
	if err := flags.Set("v", verbosity); err != nil {
		t.Fatal(err)
	}
	logs := &regrLogs{all: all}
	klog.LogToStderr(false)
	klog.SetOutput(logs)
	t.Cleanup(func() {
		klog.LogToStderr(true)
		klog.SetOutput(nil)
		_ = flags.Set("v", "0")
	})
	return logs
}

type regrEnd struct {
	Job       string `json:"job"`
	HyperNode string `json:"hyperNode"`
	Retries   int    `json:"retries"`
	End       string `json:"end"`
	Kinds     int    `json:"kinds"`
	MaxSteps  int    `json:"maxSteps"`
}

func regrEnds(lines []string) []regrEnd {
	var ends []regrEnd
	for _, line := range lines {
		match := regrRetryLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		retries, _ := strconv.Atoi(match[3])
		kinds, _ := strconv.Atoi(match[5])
		steps, _ := strconv.Atoi(match[6])
		ends = append(ends, regrEnd{Job: match[1], HyperNode: match[2], Retries: retries, End: match[4], Kinds: kinds, MaxSteps: steps})
	}
	return ends
}

// regrRetryCounters reads the two counters of the retry from the default
// registry. A tree without them reports zero.
func regrRetryCounters() (trials float64, candidates map[string]float64) {
	candidates = map[string]float64{}
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		panic(err)
	}
	for _, family := range families {
		switch family.GetName() {
		case "volcano_subjob_order_retry_trials_total":
			for _, metric := range family.GetMetric() {
				trials += metric.GetCounter().GetValue()
			}
		case "volcano_subjob_order_retry_candidates_total":
			for _, metric := range family.GetMetric() {
				for _, label := range metric.GetLabel() {
					if label.GetName() == "end_reason" {
						candidates[label.GetValue()] += metric.GetCounter().GetValue()
					}
				}
			}
		}
	}
	return trials, candidates
}

// ---------------------------------------------------------------- dumps

type regrJobDump struct {
	Class   string `json:"class"`
	Placed  string `json:"placed"`
	Report  string `json:"report"`
	State   string `json:"state"`
	Record  string `json:"record"`
	Skip    string `json:"skip,omitempty"`
	SubJobs int    `json:"subJobs"`
}

type regrSessionDump struct {
	Scenario   int                    `json:"scenario"`
	Family     string                 `json:"family"`
	KeySet     string                 `json:"keySet"`
	Arm        string                 `json:"arm"`
	Session    int                    `json:"session"`
	Start      string                 `json:"start,omitempty"`
	Jobs       map[string]regrJobDump `json:"jobs"`
	Nodes      string                 `json:"nodes"`
	Counts     string                 `json:"counts"`
	Ledger     string                 `json:"ledger"`
	Violations []string               `json:"violations"`
	Trials     float64                `json:"trials"`
	Candidates map[string]float64     `json:"candidates"`
	Ends       []regrEnd              `json:"ends"`
	PodWrites  []string               `json:"podWrites,omitempty"`
	PGWrites   []string               `json:"pgWrites,omitempty"`
	Events     []string               `json:"events,omitempty"`
	Deleted    string                 `json:"deleted,omitempty"`
}

func regrResource(resource *api.Resource) string {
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

func regrDescribeRejections(rejections []unschedulable.Rejection, recorded bool) string {
	if !recorded {
		return "not recorded"
	}
	var lines []string
	for _, rejection := range rejections {
		tasks := make([]string, 0, len(rejection.Tasks))
		for _, task := range rejection.Tasks {
			tasks = append(tasks, string(task))
		}
		sort.Strings(tasks)
		keys := make([]string, 0, len(rejection.HintKeys))
		for _, key := range rejection.HintKeys {
			keys = append(keys, string(key))
		}
		lines = append(lines, fmt.Sprintf("%s/%v tasks=%v keys=%v", rejection.Plugin, rejection.Source, tasks, keys))
	}
	sort.Strings(lines)
	return strings.Join(lines, " | ")
}

// regrDescribe fills the dump with what the session left: per job its class
// (bound: ready and at least one task binding; waiting: tasks held and not
// bound; nothing), the placements, the report, and the state of its tasks and
// subJobs; the resources of the nodes; and the violations of what must hold
// whatever the search does.
func regrDescribe(ssn *framework.Session, s regrScenario, built regrBuilt, dump *regrSessionDump) {
	tree := built.fixture.tree
	dump.Jobs = map[string]regrJobDump{}
	heldCPU := map[string]float64{}
	boundTasks, boundCPU := map[api.TaskID]string{}, map[api.TaskID]float64{}
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		if job.Name == searchTestOccupantJob || job.Name == regrAnchor {
			continue
		}
		var spec regrJob
		for _, candidate := range s.Jobs {
			if candidate.Name == job.Name {
				spec = candidate
			}
		}
		var tasks, placed []string
		bound, held := 0, 0
		racks, zones := map[api.SubJobID]sets.Set[string]{}, map[api.SubJobID]sets.Set[string]{}
		jobZones, jobRacks := sets.New[string](), sets.New[string]()
		for _, task := range job.Tasks {
			reason, message, nominated := job.TaskSchedulingReason(task.UID)
			last := "none"
			if task.LastTransaction != nil {
				last = fmt.Sprintf("%+v", *task.LastTransaction)
			}
			tasks = append(tasks, fmt.Sprintf("    task %s: %s on %q pod %q nominated %q/%q in %q last %s: %s: %s", task.Name, task.Status, task.NodeName,
				task.Pod.Spec.NodeName, task.Pod.Status.NominatedNodeName, nominated, task.JobAllocatedHyperNode, last, reason, message))
			fresh := false
			switch task.Status {
			case api.Binding:
				bound++
				fresh = true
				placed = append(placed, task.Name+"="+task.NodeName)
				boundTasks[task.UID], boundCPU[task.UID] = task.NodeName, task.Resreq.MilliCPU
			case api.Allocated, api.Pipelined:
				held++
				fresh = true
				placed = append(placed, task.Name+"~"+task.NodeName)
			}
			if task.NodeName == "" {
				continue
			}
			subJob := job.TaskToSubJob[task.UID]
			if racks[subJob] == nil {
				racks[subJob], zones[subJob] = sets.New[string](), sets.New[string]()
			}
			racks[subJob].Insert(tree.rackOfNode[task.NodeName])
			zones[subJob].Insert(tree.zoneOfNode(task.NodeName))
			jobZones.Insert(tree.zoneOfNode(task.NodeName))
			jobRacks.Insert(tree.rackOfNode[task.NodeName])
			if !fresh {
				continue
			}
			heldCPU[task.NodeName] += task.Resreq.MilliCPU
			node := ssn.Nodes[task.NodeName]
			if node == nil {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on unknown node %q", task.Name, task.NodeName))
				continue
			}
			if len(node.Node.Spec.Taints) > 0 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on tainted node %s", task.Name, task.NodeName))
			}
			if task.Pod.Spec.NodeSelector["pool"] == "a" && node.Node.Labels["pool"] != "a" {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on %s outside its pool", task.Name, task.NodeName))
			}
			if s.Family == "queue" && node.Node.Labels[schedulingv1beta1.NodeGroupNameKey] != regrTeamGroup {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on %s, which its queue cannot use", task.Name, task.NodeName))
			}
			if spec.Anti && s.AnchorZone >= 0 && tree.zoneOfNode(task.NodeName) == rackTreeZone(s.AnchorZone) {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on %s in the zone of the other PodGroup", task.Name, task.NodeName))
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
			hard, tier := subJob.IsHardTopologyMode()
			if !hard {
				continue
			}
			if tier == searchTestRackTier && used.Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses racks %v", subJobID, sets.List(used)))
			} else if tier == searchTestZoneTier && zones[subJobID].Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses zones %v", subJobID, sets.List(zones[subJobID])))
			}
		}
		if hard, tier := job.IsHardTopologyMode(); hard {
			if tier == searchTestRackTier && jobRacks.Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses racks %v", id, sets.List(jobRacks)))
			} else if tier == searchTestZoneTier && jobZones.Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses zones %v", id, sets.List(jobZones)))
			}
		}
		var subJobs []string
		toPlace := 0
		for _, subJobID := range sets.List(sets.KeySet(job.SubJobs)) {
			subJob := job.SubJobs[subJobID]
			subJobs = append(subJobs, fmt.Sprintf("    subJob %s: allocated %q nominated %q", subJobID, subJob.AllocatedHyperNode, subJob.NominatedHyperNode))
			toPlace++
		}
		skip := ""
		if job.Skip.Skipped() {
			skip = fmt.Sprintf("allocate=%t tasks=%d", job.Skip.Allocate, len(job.Skip.Tasks))
		}
		dump.Jobs[job.Name] = regrJobDump{
			Class: class, Placed: strings.Join(placed, ","), Report: job.FitError(), Skip: skip, SubJobs: toPlace,
			State: fmt.Sprintf("allocated %q dirty %t\n%s\n%s", job.AllocatedHyperNode, job.AllocatedHyperNodeDirty, strings.Join(subJobs, "\n"), strings.Join(tasks, "\n")),
		}
	}
	var nodes []string
	for _, name := range sets.List(sets.KeySet(ssn.Nodes)) {
		node := ssn.Nodes[name]
		nodes = append(nodes, fmt.Sprintf("  node %s: %d tasks idle %s used %s pipelined %s releasing %s", name, len(node.Tasks),
			regrResource(node.Idle), regrResource(node.Used), regrResource(node.Pipelined), regrResource(node.Releasing)))
		if node.Idle.MilliCPU < 0 || node.Idle.Memory < 0 {
			dump.Violations = append(dump.Violations, "node "+name+" is overcommitted")
		}
		if node.Used.MilliCPU > node.Allocatable.MilliCPU {
			dump.Violations = append(dump.Violations, "node "+name+" uses more than it has")
		}
		if node.Pipelined.MilliCPU > node.Idle.MilliCPU+node.Releasing.MilliCPU {
			dump.Violations = append(dump.Violations, "node "+name+" has more waiting for it than it releases")
		}
	}
	dump.Nodes = strings.Join(nodes, "\n")
	// The plugins were told of exactly what is held, on the node it is held on.
	ledger := built.ledger
	ledger.mu.Lock()
	var lines []string
	for _, name := range sets.List(sets.KeySet(ssn.Nodes)) {
		if ledger.cpu[name] != heldCPU[name] {
			dump.Violations = append(dump.Violations, fmt.Sprintf("plugins were told of %.0f CPU allocated on %s, held are %.0f", ledger.cpu[name], name, heldCPU[name]))
		}
		if ledger.cpu[name] != 0 {
			lines = append(lines, fmt.Sprintf("%s=%.0f", name, ledger.cpu[name]))
		}
	}
	for _, violation := range ledger.violations {
		dump.Violations = append(dump.Violations, "event: "+violation)
	}
	ledger.violations = nil
	ledger.bound, ledger.boundCPU = boundTasks, boundCPU
	ledger.mu.Unlock()
	dump.Ledger = strings.Join(lines, ",")
	sort.Strings(dump.Violations)
}

func regrOut(t *testing.T) *json.Encoder {
	out, err := os.Create(os.Getenv("REGR_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.Close() })
	return json.NewEncoder(out)
}

func regrKeys(keySet regrKeySet, retry bool) []string {
	keys := append([]string{}, keySet.keys...)
	if retry {
		keys = append(keys, regrRetryKey)
	}
	return keys
}

// TestP9RegrDump runs every scenario once per argument set, in a session of
// its own, with or without the argument of the retry (REGR_RETRY), and writes
// one line per session to REGR_OUT.
func TestP9RegrDump(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	random := rand.New(rand.NewSource(int64(regrEnv("REGR_SEED", 1))))
	family := os.Getenv("REGR_FAMILY")
	retry := regrEnv("REGR_RETRY", 0) == 1
	out := regrOut(t)
	logs := regrCollectLogs(t, "4", false)
	skip := regrEnv("REGR_SKIP", 0)
	for i := 0; i < skip+regrEnv("REGR_N", 100); i++ {
		scenario := regrGenerate(random, family)
		if i < skip {
			continue
		}
		for _, keySet := range regrKeySetsOfEnv() {
			built := scenario.build(keySet.usableRegion)
			fake := &fakeUnschedulableCacheForAllocate{}
			built.fixture.sessionOptions = []framework.SessionOption{framework.WithUnschedulableJobCache(fake)}
			callbacks := &searchCallbacks{}
			trialsBefore, candidatesBefore := regrRetryCounters()
			logs.on.Store(true)
			ssn, closeSession := built.fixture.run(callbacks, regrKeys(keySet, retry)...)
			logs.on.Store(false)
			dump := regrSessionDump{Scenario: i, Family: family, KeySet: keySet.name, Arm: map[bool]string{false: "off", true: "on"}[retry]}
			regrDescribe(ssn, scenario, built, &dump)
			dump.Counts = fmt.Sprintf("%+v", callbacks.counts())
			closeSession()
			trials, candidates := regrRetryCounters()
			dump.Trials = trials - trialsBefore
			dump.Candidates = map[string]float64{}
			for reason, count := range candidates {
				if count != candidatesBefore[reason] {
					dump.Candidates[reason] = count - candidatesBefore[reason]
				}
			}
			dump.Ends = regrEnds(logs.take())
			for name, job := range dump.Jobs {
				rejections, recorded := fake.recorded[api.JobID(searchTestNamespace+"/"+name)]
				job.Record = regrDescribeRejections(rejections, recorded)
				dump.Jobs[name] = job
			}
			if i == skip && keySet.name == regrKeySetsOfEnv()[0].name {
				t.Logf("first scenario: %s", scenario)
			}
			if err := out.Encode(dump); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestP9RegrScenarios writes the scenarios themselves, to look one up.
func TestP9RegrScenarios(t *testing.T) {
	random := rand.New(rand.NewSource(int64(regrEnv("REGR_SEED", 1))))
	family := os.Getenv("REGR_FAMILY")
	out := regrOut(t)
	for i := 0; i < regrEnv("REGR_SKIP", 0)+regrEnv("REGR_N", 100); i++ {
		scenario := regrGenerate(random, family)
		if err := out.Encode(map[string]any{"scenario": i, "spec": scenario}); err != nil {
			t.Fatal(err)
		}
	}
}

var regrLogHeader = regexp.MustCompile(`^[IWEF]\d{4} [0-9:.]+ +\d+ [^\]]+\] `)

// TestP9RegrOffLogs writes, per session without the argument of the retry,
// the number of lines the action logs at verbosity REGR_V and a checksum of
// them, without their headers (time, process, source line) and sorted: the
// predicates run in parallel.
func TestP9RegrOffLogs(t *testing.T) {
	random := rand.New(rand.NewSource(int64(regrEnv("REGR_SEED", 1))))
	family := os.Getenv("REGR_FAMILY")
	retry := regrEnv("REGR_RETRY", 0) == 1
	out := regrOut(t)
	logs := regrCollectLogs(t, strconv.Itoa(regrEnv("REGR_V", 4)), true)
	skip := regrEnv("REGR_SKIP", 0)
	keep := os.Getenv("REGR_KEEP_LINES") != ""
	for i := 0; i < skip+regrEnv("REGR_N", 100); i++ {
		scenario := regrGenerate(random, family)
		if i < skip {
			continue
		}
		for _, keySet := range regrKeySetsOfEnv() {
			built := scenario.build(keySet.usableRegion)
			ssn, test := built.fixture.open(&searchCallbacks{}, regrKeys(keySet, retry)...)
			_ = ssn
			logs.on.Store(true)
			test.Run([]framework.Action{New()})
			logs.on.Store(false)
			test.Close()
			lines := logs.take()
			// The one difference that is known and disclosed: the line that
			// reports the search options has a key more since P9a. It is
			// taken out and counted.
			optionKeys := 0
			for index, line := range lines {
				line = regrLogHeader.ReplaceAllString(line, "")
				if strings.Contains(line, "Search options of the allocate action changed") && strings.Contains(line, " subJobOrderRetry=false") {
					line = strings.Replace(line, " subJobOrderRetry=false", "", 1)
					optionKeys++
				}
				lines[index] = line
			}
			sort.Strings(lines)
			sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
			record := map[string]any{"scenario": i, "family": family, "keySet": keySet.name, "lines": len(lines), "sha": fmt.Sprintf("%x", sum[:8]), "optionKeys": optionKeys}
			if keep {
				record["text"] = lines
			}
			if err := out.Encode(record); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// ---------------------------------------------------------------- sessions on one cache

// regrStatusUpdater records what the scheduler writes to pods and PodGroups,
// and takes the place of the API server and the informers: the conditions it
// is given are kept on the pod the cache holds, and the status of a PodGroup
// is put into the cache after the session, so that the next session finds
// what it would find in a cluster.
type regrStatusUpdater struct {
	util.FakeStatusUpdater
	mu        sync.Mutex
	pods      map[string]*v1.Pod
	podWrites []string
	pgWrites  []string
	pgStatus  map[api.JobID]scheduling.PodGroupStatus
}

func (u *regrStatusUpdater) UpdatePodStatus(pod *v1.Pod) (*v1.Pod, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	line := pod.Name + ":"
	for _, condition := range pod.Status.Conditions {
		if condition.Type == v1.PodScheduled {
			line += fmt.Sprintf(" %s/%s: %s", condition.Status, condition.Reason, condition.Message)
		}
	}
	u.podWrites = append(u.podWrites, line+fmt.Sprintf(" nominated=%q", pod.Status.NominatedNodeName))
	key := pod.Namespace + "/" + pod.Name
	if held := u.pods[key]; held != nil {
		if held.Status.NominatedNodeName != pod.Status.NominatedNodeName {
			// The cache takes the pod it is given back (syncTaskPodToCache).
			u.pods[key] = pod
		} else {
			held.Status.Conditions = pod.Status.Conditions
		}
	}
	return pod, nil
}

func (u *regrStatusUpdater) UpdatePodGroup(pg *api.PodGroup) (*api.PodGroup, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var conditions []string
	for _, condition := range pg.Status.Conditions {
		conditions = append(conditions, fmt.Sprintf("%s=%s/%s: %s", condition.Type, condition.Status, condition.Reason, condition.Message))
	}
	u.pgWrites = append(u.pgWrites, fmt.Sprintf("%s: phase=%s running=%d annotation=%q conditions=%s", pg.Name, pg.Status.Phase, pg.Status.Running,
		pg.Annotations[api.JobAllocatedHyperNode], strings.Join(conditions, " ; ")))
	u.pgStatus[api.JobID(pg.Namespace+"/"+pg.Name)] = *pg.Status.DeepCopy()
	return pg, nil
}

// settle puts the PodGroup statuses that were written into the cache and
// returns what was written since the last call.
func (u *regrStatusUpdater) settle(sc *cache.SchedulerCache) (pods, podGroups []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	sc.Mutex.Lock()
	for id, status := range u.pgStatus {
		if job := sc.Jobs[id]; job != nil && job.PodGroup != nil {
			job.PodGroup.Status = status
		}
	}
	sc.Mutex.Unlock()
	u.pgStatus = map[api.JobID]scheduling.PodGroupStatus{}
	pods, podGroups = u.podWrites, u.pgWrites
	u.podWrites, u.pgWrites = nil, nil
	sort.Strings(pods)
	sort.Strings(podGroups)
	return pods, podGroups
}

func regrNewCache(t *testing.T, built regrBuilt, updater *regrStatusUpdater, recorder *record.FakeRecorder) *cache.SchedulerCache {
	t.Helper()
	fixture := built.fixture
	sc := cache.NewCustomMockSchedulerCache("volcano", nil, nil, updater, nil, recorder)
	sc.BindFlowChannel = make(chan *cache.BindContext, 4096)
	queue := fixture.queue
	if queue == nil {
		queue = util.BuildQueue(searchTestQueue, 1, nil)
	}
	sc.AddQueueV1beta1(queue)
	for _, node := range fixture.tree.nodes {
		if err := sc.AddOrUpdateNode(node); err != nil {
			t.Fatal(err)
		}
	}
	ready := &atomic.Bool{}
	ready.Store(true)
	sc.HyperNodesInfo = api.NewHyperNodesInfoWithCache(fixture.tree.hyperNodes, fixture.tree.byTier, fixture.tree.realNodes, ready)
	for _, podGroup := range append(fixture.podGroups, searchTestOccupantGroup()) {
		sc.AddPodGroupV1beta1(podGroup)
	}
	for _, pod := range fixture.pods {
		updater.pods[pod.Namespace+"/"+pod.Name] = pod
		sc.AddPod(pod)
	}
	return sc
}

// regrStart describes what a session starts from: the pods of the pending
// tasks as the cache hands them out, and what the unschedulable job cache
// decided to leave out.
func regrStart(ssn *framework.Session) string {
	var lines []string
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		if job.Name == searchTestOccupantJob || job.Name == regrAnchor {
			continue
		}
		lines = append(lines, fmt.Sprintf("job %s: allocated %q skip allocate=%t tasks=%d", job.Name, job.AllocatedHyperNode, job.Skip.Allocate, len(job.Skip.Tasks)))
		var tasks []string
		for _, task := range job.Tasks {
			condition := ""
			for _, c := range task.Pod.Status.Conditions {
				if c.Type == v1.PodScheduled {
					condition = c.Reason + ": " + c.Message
				}
			}
			tasks = append(tasks, fmt.Sprintf("  task %s: %s on %q pod %q nominated %q last %t condition %s", task.Name, task.Status, task.NodeName, task.Pod.Spec.NodeName,
				task.Pod.Status.NominatedNodeName, task.LastTransaction != nil, condition))
		}
		sort.Strings(tasks)
		lines = append(lines, tasks...)
		for _, subJobID := range sets.List(sets.KeySet(job.SubJobs)) {
			subJob := job.SubJobs[subJobID]
			lines = append(lines, fmt.Sprintf("  subJob %s: allocated %q nominated %q", subJobID, subJob.AllocatedHyperNode, subJob.NominatedHyperNode))
		}
	}
	return strings.Join(lines, "\n")
}

// TestP9RegrSessions runs REGR_SESSIONS consecutive sessions on one scheduler
// cache with one action, as the scheduler does, and writes a line per session
// with what the session started from, what it left, and what was written to
// the pods, the PodGroups and the events.
//
// REGR_ARM: off (never the argument), on (always), onoff (the first session
// with it, the others without). REGR_CACHE=1 runs with the unschedulable job
// cache of the scheduler. REGR_DELETE=n deletes an occupant pod after session
// n (the same pod in every arm; 0: none).
func TestP9RegrSessions(t *testing.T) {
	arm := os.Getenv("REGR_ARM")
	realCache := regrEnv("REGR_CACHE", 0) == 1
	if realCache {
		featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	}
	random := rand.New(rand.NewSource(int64(regrEnv("REGR_SEED", 1))))
	family := os.Getenv("REGR_FAMILY")
	sessions := regrEnv("REGR_SESSIONS", 5)
	deleteAfter := regrEnv("REGR_DELETE", 0)
	out := regrOut(t)
	logs := regrCollectLogs(t, "4", false)
	skip := regrEnv("REGR_SKIP", 0)
	t.Cleanup(framework.CleanupPluginBuilders)
	for i := 0; i < skip+regrEnv("REGR_N", 100); i++ {
		scenario := regrGenerate(random, family)
		// The pod to delete is drawn for every scenario, so that the
		// scenarios do not depend on the options.
		victim := random.Intn(1 << 20)
		if i < skip {
			continue
		}
		for _, keySet := range regrKeySetsOfEnv() {
			built := scenario.build(keySet.usableRegion)
			updater := &regrStatusUpdater{pods: map[string]*v1.Pod{}, pgStatus: map[api.JobID]scheduling.PodGroupStatus{}}
			recorder := &record.FakeRecorder{Events: make(chan string, 1<<16)}
			schedulerCache := regrNewCache(t, built, updater, recorder)
			callbacks := &searchCallbacks{}
			plugins := searchPluginBuilders(callbacks)
			for name, builder := range built.fixture.plugins {
				plugins[name] = builder
			}
			uthelper.RegisterPlugins(plugins)
			var options []framework.SessionOption
			var jobCache *unschedulable.JobCache
			if realCache {
				jobCache = unschedulable.NewJobCache(0)
				options = append(options, framework.WithUnschedulableJobCache(jobCache))
			}
			action := New()
			before := callbacks.counts()
			for session := 1; session <= sessions; session++ {
				retry := arm == "on" || (arm == "onoff" && session == 1)
				// REGR_RESTART=1: the scheduler is restarted before every
				// session but the first: the action and the unschedulable
				// job cache start anew, the scheduler cache keeps what the
				// API server would hold.
				if session > 1 && regrEnv("REGR_RESTART", 0) == 1 {
					action = New()
					if realCache {
						jobCache = unschedulable.NewJobCache(0)
						options = []framework.SessionOption{framework.WithUnschedulableJobCache(jobCache)}
					}
				}
				dump := regrSessionDump{Scenario: i, Family: family, KeySet: keySet.name, Arm: arm, Session: session}
				trialsBefore, candidatesBefore := regrRetryCounters()
				ssn := framework.OpenSession(schedulerCache, built.fixture.tiers, searchConfiguration(regrKeys(keySet, retry)...), options...)
				dump.Start = regrStart(ssn)
				logs.on.Store(true)
				action.Execute(ssn)
				logs.on.Store(false)
				regrDescribe(ssn, scenario, built, &dump)
				counts := callbacks.counts()
				dump.Counts = fmt.Sprintf("%+v", searchCallbackCounts{taskAttempts: counts.taskAttempts - before.taskAttempts, predicates: counts.predicates - before.predicates,
					allocates: counts.allocates - before.allocates, deallocates: counts.deallocates - before.deallocates, hyperNodeOrders: counts.hyperNodeOrders - before.hyperNodeOrders})
				before = counts
				framework.CloseSession(ssn)
				// What a session holds without binding it is given back when
				// the session closes; the ledger starts the next one empty.
				built.ledger.carry()
				dump.PodWrites, dump.PGWrites = updater.settle(schedulerCache)
			drain:
				for {
					select {
					case event := <-recorder.Events:
						dump.Events = append(dump.Events, event)
					default:
						break drain
					}
				}
				sort.Strings(dump.Events)
				trials, candidates := regrRetryCounters()
				dump.Trials = trials - trialsBefore
				dump.Candidates = map[string]float64{}
				for reason, count := range candidates {
					if count != candidatesBefore[reason] {
						dump.Candidates[reason] = count - candidatesBefore[reason]
					}
				}
				dump.Ends = regrEnds(logs.take())
				if session == deleteAfter && len(built.occupants) > 0 {
					pod := built.occupants[victim%len(built.occupants)]
					schedulerCache.DeletePod(pod)
					if jobCache != nil {
						jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
					}
					dump.Deleted = pod.Name
				}
				if err := out.Encode(dump); err != nil {
					t.Fatal(err)
				}
			}
			cache.ShutdownMockSchedulerCache(schedulerCache)
		}
	}
}
