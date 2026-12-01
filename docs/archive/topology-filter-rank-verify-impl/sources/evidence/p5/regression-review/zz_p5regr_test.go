package allocate

// Scratch harness of the P5 regression analyst (task 015). Never committed.
// It is copied into pkg/scheduler/actions/allocate/ of a detached worktree and
// uses only fixtures that exist at the starting commit of P5 (e39182339), so
// that the same file runs the same scenarios on both trees (e39182339 and
// 9b972fccd). The argument of the decision record is passed by its literal
// key: the starting commit has no constant for it and ignores it.
//
// It starts from the harness of the P9 regression review
// (evidence/p9/regression-review/zz_p9regr_test.go): the generator of the
// scenarios, the ledger plugin, the legality checks and the status updater are
// taken over unchanged. What is new is listed in PROGRESS.md of this folder.

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strconv"
	"sync"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	grouptopologyaffinity "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	"volcano.sh/volcano/pkg/scheduler/plugins/nodegroup"
	"volcano.sh/volcano/pkg/scheduler/plugins/priority"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	regrRetryKey    = "subJobOrderRetryEnable"
	regrRecordKey   = "hyperNodeDecisionRecordEnable"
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
	LooseCPU  int  // request of the pods without policy; 0: one CPU
	LooseTier int  // hard tier of a job without policies
	LoosePool bool // the pods without policy select the nodes of pool a
	MinRes    bool // minResources = what all pods request
	MinResCPU int  // minResources with this many CPUs, whatever the pods request
	Running   int  // pods of the first SubGroup that run already
	Anti      bool // required PodGroup anti-affinity at the zone tier
}

type regrScenario struct {
	Name         string `json:",omitempty"` // of a hand-made case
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
	if family == "tight" {
		return regrGenerateTight(random)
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

// regrGenerateTight draws a scenario of the family tight, which the P5 review
// adds: fuller clusters with more racks, so that more jobs stay pending and
// their candidates fail for different reasons (short resources, nodes the
// pods do not select, taints), and half of the jobs are jobs without
// SubGroups that must share a rack or a zone, with pods of two to five CPUs.
// The draws are separate from those of the other families.
func regrGenerateTight(random *rand.Rand) regrScenario {
	s := regrScenario{Family: "tight", NodesPerRack: 2 + random.Intn(2), Used: map[string]int{}, Terminating: map[string]int{},
		Pool: map[string]bool{}, Tainted: map[string]bool{}, Other: map[string]bool{}, AnchorZone: -1}
	for zone := 0; zone < 2+random.Intn(2); zone++ {
		s.RacksInZone = append(s.RacksInZone, 2+random.Intn(3))
	}
	s.Priority = random.Intn(4) == 0
	for zone, racks := range s.RacksInZone {
		for rack := 0; rack < racks; rack++ {
			name := rackTreeRack(zone, rack)
			s.Pool[name] = random.Intn(2) == 0
			s.Tainted[name] = random.Intn(10) == 0
			for node := 0; node < s.NodesPerRack; node++ {
				nodeName := rackTreeNode(zone, rack, node)
				s.Used[nodeName] = 2 + random.Intn(regrNodeCPU-1)
				if random.Intn(6) == 0 {
					s.Terminating[nodeName] = 1 + random.Intn(2)
				}
			}
		}
	}
	jobs := 1 + random.Intn(3)
	for j := 0; j < jobs; j++ {
		job := regrJob{Name: fmt.Sprintf("job%d", j)}
		pods := 0
		if random.Intn(2) == 0 {
			job.Loose = 2 + random.Intn(3)
			job.LooseCPU = 2 + random.Intn(4)
			job.LooseTier = searchTestRackTier + random.Intn(2)
			job.LoosePool = random.Intn(3) == 0
			pods = job.Loose
		} else {
			if random.Intn(2) == 0 {
				job.Mode = "hard"
			} else if random.Intn(4) == 0 {
				job.Mode = "soft"
			}
			for p := 0; p < 1+random.Intn(2); p++ {
				policy := regrPolicy{Tier: random.Intn(3), Size: 1 + random.Intn(2)}
				groups := 1 + random.Intn(4)
				cpu := 1 + random.Intn(4)
				policy.MinGroups = groups
				if random.Intn(3) == 0 {
					policy.MinGroups = random.Intn(groups + 1)
				}
				for g := 0; g < groups; g++ {
					group := regrGroup{Pool: random.Intn(3) == 0}
					count := policy.Size
					if random.Intn(5) == 0 {
						count++
					}
					if s.Priority {
						group.Priority = []int{0, 0, 100, 200}[random.Intn(4)]
					}
					for i := 0; i < count; i++ {
						group.Cpus = append(group.Cpus, cpu)
						group.Roles = append(group.Roles, fmt.Sprintf("p%d", p))
					}
					pods += count
					policy.Groups = append(policy.Groups, group)
				}
				job.Policies = append(job.Policies, policy)
			}
		}
		if random.Intn(3) == 0 {
			job.MinMember = 1 + random.Intn(pods)
		}
		job.MinRes = random.Intn(4) == 0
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
		looseCPU := max(job.LooseCPU, 1)
		for i := 0; i < job.Loose; i++ {
			var selector map[string]string
			if job.LoosePool {
				selector = map[string]string{"pool": "a"}
			}
			jobPods = append(jobPods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-loose-%d", job.Name, i), "", v1.PodPending,
				api.BuildResourceList(strconv.Itoa(looseCPU), "1Gi"), job.Name, map[string]string{searchTestRoleLabel: "loose"}, selector))
			total++
			cpus += looseCPU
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
		if job.MinResCPU > 0 {
			minResources := api.BuildResourceList(strconv.Itoa(job.MinResCPU), fmt.Sprintf("%dGi", total))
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

