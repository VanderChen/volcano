package allocate

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

type oracleNode struct {
	name, rack, zone string
	free             int64
	pooled           bool
}

type oraclePod struct {
	cpu    int64
	pinned bool
	group  string // "" = no SubGroup
	tier   int    // SubGroup co-location tier
}

type oracleProblem struct {
	nodes   []oracleNode
	pods    []oraclePod
	jobTier int // 0 = no Job-level hard topology
}

func extractOracleProblem(tc *uthelper.TestCommonStruct) *oracleProblem {
	var target *schedulingv1.PodGroup
	labelled := map[string]bool{}
	for _, pg := range tc.PodGroups {
		if pg.Name == "job" {
			target = pg
		} else if pg.Labels[groupLabel] == groupValue {
			labelled[pg.Name] = true
		}
	}
	hasPAA := target.Spec.TopologyAffinity != nil && target.Spec.TopologyAffinity.PodGroupAntiAffinity != nil
	used := map[string]int64{}
	excluded := map[string]bool{}
	for _, pod := range tc.Pods {
		group := pod.Annotations[schedulingv1.KubeGroupNameAnnotationKey]
		if group == "job" || pod.Spec.NodeName == "" {
			continue
		}
		used[pod.Spec.NodeName] += pod.Spec.Containers[0].Resources.Requests.Cpu().MilliValue()
		if labelled[group] {
			excluded[zoneOfNode(pod.Spec.NodeName)] = true
		}
	}
	problem := &oracleProblem{}
	for _, node := range tc.Nodes {
		if hasPAA && excluded[zoneOfNode(node.Name)] {
			continue
		}
		problem.nodes = append(problem.nodes, oracleNode{
			name: node.Name, rack: rackOfNode(node.Name), zone: zoneOfNode(node.Name),
			free: node.Status.Allocatable.Cpu().MilliValue() - used[node.Name], pooled: node.Labels["pool"] == "x",
		})
	}
	sort.Slice(problem.nodes, func(i, j int) bool { return problem.nodes[i].name < problem.nodes[j].name })
	policyTier := map[string]int{}
	for _, policy := range target.Spec.SubGroupPolicy {
		policyTier[policy.Name] = *policy.NetworkTopology.HighestTierAllowed
	}
	for _, pod := range tc.Pods {
		if pod.Annotations[schedulingv1.KubeGroupNameAnnotationKey] != "job" {
			continue
		}
		p := oraclePod{cpu: pod.Spec.Containers[0].Resources.Requests.Cpu().MilliValue(), pinned: pod.Spec.NodeSelector["pool"] == "x"}
		if tier, found := policyTier[pod.Labels["role"]]; found {
			p.group, p.tier = pod.Labels["role"]+"/"+pod.Labels["idx"], tier
		}
		problem.pods = append(problem.pods, p)
	}
	sort.SliceStable(problem.pods, func(i, j int) bool {
		a, b := problem.pods[i], problem.pods[j]
		if a.group != b.group {
			return a.group > b.group
		}
		return a.cpu > b.cpu
	})
	if nt := target.Spec.NetworkTopology; nt != nil && nt.Mode == schedulingv1.HardNetworkTopologyMode {
		problem.jobTier = *nt.HighestTierAllowed
	}
	return problem
}

func domainOf(node oracleNode, tier int) string {
	switch tier {
	case 1:
		return node.rack
	case 2:
		return node.zone
	}
	return "dc"
}

// fits reports whether all pods can be placed on the given nodes.
func (p *oracleProblem) fits(nodes []oracleNode) bool {
	free := make([]int64, len(nodes))
	for i, node := range nodes {
		free[i] = node.free
	}
	groupDomain := map[string]string{}
	dead := map[string]bool{}
	var place func(i int) bool
	place = func(i int) bool {
		if i == len(p.pods) {
			return true
		}
		domains := make([]string, 0, len(groupDomain))
		for group, domain := range groupDomain {
			domains = append(domains, group+"="+domain)
		}
		sort.Strings(domains)
		key := fmt.Sprint(i, free, domains)
		if dead[key] {
			return false
		}
		pod := p.pods[i]
		tried := map[string]bool{}
		for n, node := range nodes {
			if free[n] < pod.cpu || (pod.pinned && !node.pooled) {
				continue
			}
			pinnedDomain, pinnedGroup := "", false
			if pod.group != "" {
				pinnedDomain, pinnedGroup = groupDomain[pod.group]
				if pinnedGroup && pinnedDomain != domainOf(node, pod.tier) {
					continue
				}
			}
			signature := fmt.Sprint(free[n], node.rack, node.pooled)
			if tried[signature] {
				continue
			}
			tried[signature] = true
			free[n] -= pod.cpu
			if pod.group != "" && !pinnedGroup {
				groupDomain[pod.group] = domainOf(node, pod.tier)
			}
			ok := place(i + 1)
			free[n] += pod.cpu
			if pod.group != "" && !pinnedGroup {
				delete(groupDomain, pod.group)
			}
			if ok {
				return true
			}
		}
		dead[key] = true
		return false
	}
	return place(0)
}

// minTier returns the lowest tier of a common ancestor in which a legal
// placement exists (1 rack, 2 zone, 3 whole cluster), or 0 when there is none.
func (p *oracleProblem) minTier() int {
	highest := 3
	if p.jobTier > 0 {
		highest = p.jobTier
	}
	for tier := 1; tier <= highest; tier++ {
		byDomain := map[string][]oracleNode{}
		for _, node := range p.nodes {
			byDomain[domainOf(node, tier)] = append(byDomain[domainOf(node, tier)], node)
		}
		names := make([]string, 0, len(byDomain))
		for name := range byDomain {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			if p.fits(byDomain[name]) {
				return tier
			}
		}
	}
	return 0
}

func placementTier(placement map[string]string) int {
	racks, zones := map[string]bool{}, map[string]bool{}
	for _, node := range placement {
		racks[rackOfNode(node)] = true
		zones[zoneOfNode(node)] = true
	}
	switch {
	case len(racks) <= 1:
		return 1
	case len(zones) <= 1:
		return 2
	}
	return 3
}

// mixSizes gives the tasks of a Job without SubGroups different sizes, so that
// the order of tasks inside one unit matters.
func mixSizes(scenario *singleJobScenario, seed int64) bool {
	rng := rand.New(rand.NewSource(seed * 7919))
	if rng.Intn(2) == 0 {
		return false
	}
	mixed := false
	for _, pod := range scenario.tc.Pods {
		if !strings.HasPrefix(pod.Name, "job-plain-") {
			continue
		}
		cpu := resource.MustParse(fmt.Sprint([]int{2, 4, 6, 8}[rng.Intn(4)]))
		pod.Spec.Containers[0].Resources.Requests[v1.ResourceCPU] = cpu
		mixed = true
	}
	return mixed
}

type sgPolicy struct {
	name   string
	cpu    int
	size   int
	groups int
	tier   int
	pinned bool
}

func subGroupPolicySpec(p sgPolicy) schedulingv1.SubGroupPolicySpec {
	size, groups, tier := int32(p.size), int32(p.groups), p.tier
	return schedulingv1.SubGroupPolicySpec{
		Name:           p.name,
		LabelSelector:  &metav1.LabelSelector{MatchLabels: map[string]string{"role": p.name}},
		MatchLabelKeys: []string{"idx"},
		SubGroupSize:   &size,
		MinSubGroups:   &groups,
		NetworkTopology: &schedulingv1.NetworkTopologySpec{
			Mode: schedulingv1.HardNetworkTopologyMode, HighestTierAllowed: &tier,
		},
	}
}

// subGroupPods builds the pods of the given policies. order supplies the
// match index of each SubGroup, which decides the order SubJobs are handled in.
func subGroupPods(job string, policies []sgPolicy, order func() int) []*v1.Pod {
	var pods []*v1.Pod
	for _, p := range policies {
		for g := 0; g < p.groups; g++ {
			idx := order()
			for i := 0; i < p.size; i++ {
				var selector map[string]string
				if p.pinned {
					selector = map[string]string{"pool": "x"}
				}
				pods = append(pods, util.BuildPod("c1", fmt.Sprintf("%s-%s-g%d-p%d", job, p.name, idx, i), "", v1.PodPending,
					api.BuildResourceList(fmt.Sprint(p.cpu), "1Gi"), job,
					map[string]string{"volcano.sh/task-spec": p.name, "role": p.name, "idx": fmt.Sprint(idx)}, selector))
			}
		}
	}
	return pods
}

type singleJobScenario struct {
	tc      *uthelper.TestCommonStruct
	summary string
	pods    int
}

func zoneOfNode(node string) string { return strings.SplitN(node, "-", 2)[0] }

func genSingleJobScenario(seed int64) *singleJobScenario {
	rng := rand.New(rand.NewSource(seed))
	zones, racks, perRack := 2+rng.Intn(2), 2+rng.Intn(2), 1+rng.Intn(2)
	topo := buildProbeTopo(zones, racks, perRack, "8", "64Gi", nil)
	pooled := map[string]bool{}
	for _, rack := range topo.racks {
		pooled[rack] = rng.Intn(5) < 2
	}
	for _, node := range topo.nodes {
		cpu := []int{8, 16}[rng.Intn(2)]
		alloc := api.BuildResourceList(fmt.Sprint(cpu), "64Gi", []api.ScalarResource{{Name: "pods", Value: "110"}}...)
		node.Status.Allocatable, node.Status.Capacity = alloc, alloc
		if pooled[rackOfNode(node.Name)] {
			node.Labels["pool"] = "x"
		}
	}

	pgs := []*schedulingv1.PodGroup{util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)}
	var pods []*v1.Pod
	for i, node := range topo.nodes {
		if rng.Intn(2) == 0 {
			continue
		}
		cpu := []int{2, 4, 6}[rng.Intn(3)]
		pods = append(pods, util.BuildPod("c1", fmt.Sprintf("filler-%03d", i), node.Name, v1.PodRunning, api.BuildResourceList(fmt.Sprint(cpu), "1Gi"),
			"filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil))
	}

	var summary []string
	hasAnchor := rng.Intn(2) == 0
	if hasAnchor {
		anchorZone := rng.Intn(zones)
		anchor := util.BuildPodGroup("anchor", "c1", "q1", 1, nil, schedulingv1.PodGroupRunning)
		anchor.Labels = map[string]string{groupLabel: groupValue}
		pgs = append(pgs, anchor)
		pods = append(pods, util.BuildPod("c1", "anchor-0", nodeName(anchorZone, rng.Intn(racks), 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"),
			"anchor", map[string]string{"volcano.sh/task-spec": "anchor"}, nil))
		summary = append(summary, fmt.Sprintf("anchor in z%d", anchorZone))
	}

	target := util.BuildPodGroup("job", "c1", "q1", 0, nil, schedulingv1.PodGroupInqueue)
	target.Labels = map[string]string{groupLabel: groupValue}
	if hasAnchor && rng.Intn(5) < 3 {
		tierTwo := int32(2)
		target.Spec.TopologyAffinity = &schedulingv1.TopologyAffinitySpec{PodGroupAntiAffinity: &schedulingv1.PodGroupAntiAffinity{
			Required: []schedulingv1.PodGroupAffinityTerm{{
				PodGroupSelector: &metav1.LabelSelector{MatchLabels: map[string]string{groupLabel: groupValue}},
				TopologyTier:     &tierTwo,
			}},
		}}
		summary = append(summary, "required PAA tier 2")
	}
	jobTier := []int{0, 0, 2, 3}[rng.Intn(4)]
	if jobTier > 0 {
		tier := jobTier
		target.Spec.NetworkTopology = &schedulingv1.NetworkTopologySpec{Mode: schedulingv1.HardNetworkTopologyMode, HighestTierAllowed: &tier}
		summary = append(summary, fmt.Sprintf("job hard tier %d", jobTier))
	}

	var jobPods []*v1.Pod
	if rng.Intn(4) < 3 {
		perm := rng.Perm(8)
		next := 0
		var policies []sgPolicy
		for i := 0; i < 2; i++ {
			p := sgPolicy{
				name: fmt.Sprintf("p%d", i), cpu: []int{2, 4, 6, 8}[rng.Intn(4)], size: 1 + rng.Intn(2), groups: 1 + rng.Intn(2),
				tier: []int{1, 1, 2}[rng.Intn(3)], pinned: rng.Intn(10) < 3,
			}
			policies = append(policies, p)
			target.Spec.SubGroupPolicy = append(target.Spec.SubGroupPolicy, subGroupPolicySpec(p))
			summary = append(summary, fmt.Sprintf("%s: %d groups x %d x %dcpu tier %d pinned=%t", p.name, p.groups, p.size, p.cpu, p.tier, p.pinned))
		}
		jobPods = subGroupPods("job", policies, func() int { next++; return perm[next-1] })
	} else {
		tasks, cpu := 2+rng.Intn(4), []int{2, 4, 8}[rng.Intn(3)]
		for i := 0; i < tasks; i++ {
			jobPods = append(jobPods, util.BuildPod("c1", fmt.Sprintf("job-plain-p%d", i), "", v1.PodPending, api.BuildResourceList(fmt.Sprint(cpu), "1Gi"),
				"job", map[string]string{"volcano.sh/task-spec": "worker"}, nil))
		}
		summary = append(summary, fmt.Sprintf("plain %d x %dcpu", tasks, cpu))
	}
	target.Spec.MinMember = int32(len(jobPods))
	pgs = append(pgs, target)
	pods = append(pods, jobPods...)

	tc := &uthelper.TestCommonStruct{Name: fmt.Sprintf("single-%d", seed), PodGroups: pgs, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return &singleJobScenario{tc: tc, pods: len(jobPods),
		summary: fmt.Sprintf("topo %dx%dx%d; %s", zones, racks, perRack, strings.Join(summary, "; "))}
}

// illegalPlacement checks a placement of PodGroup "job" against the declared
// constraints without using scheduler code. It returns "" when legal.
func illegalPlacement(tc *uthelper.TestCommonStruct, placed map[string]string) string {
	return illegalPlacementJobs(tc, placed, "job")
}

// illegalPlacementJobs checks the placement of the named pending PodGroups:
// node capacity jointly, every other constraint per PodGroup.
func illegalPlacementJobs(tc *uthelper.TestCommonStruct, placed map[string]string, jobs ...string) string {
	isTarget := map[string]bool{}
	for _, job := range jobs {
		isTarget[job] = true
	}
	nodes := map[string]*v1.Node{}
	free := map[string]int64{}
	for _, node := range tc.Nodes {
		nodes[node.Name] = node
		free[node.Name] = node.Status.Allocatable.Cpu().MilliValue()
	}
	targets := map[string]*schedulingv1.PodGroup{}
	labelled := map[string]bool{}
	for _, pg := range tc.PodGroups {
		if isTarget[pg.Name] {
			targets[pg.Name] = pg
		} else if pg.Labels[groupLabel] == groupValue {
			labelled[pg.Name] = true
		}
	}
	excludedZones := map[string]bool{}
	podsByName := map[string]*v1.Pod{}
	for _, pod := range tc.Pods {
		podsByName[pod.Name] = pod
		group := pod.Annotations[schedulingv1.KubeGroupNameAnnotationKey]
		// The scheduler writes the chosen node back into the pod object, so
		// the pods of the target Jobs are always taken from `placed`.
		if pod.Spec.NodeName == "" || isTarget[group] {
			continue
		}
		free[pod.Spec.NodeName] -= pod.Spec.Containers[0].Resources.Requests.Cpu().MilliValue()
		if labelled[group] {
			excludedZones[zoneOfNode(pod.Spec.NodeName)] = true
		}
	}
	domain := func(node string, tier int) string {
		switch tier {
		case 1:
			return rackOfNode(node)
		case 2:
			return zoneOfNode(node)
		}
		return "dc"
	}
	groupDomain := map[string]string{}
	jobDomain := map[string]string{}
	for podName, node := range placed {
		pod := podsByName[podName]
		if pod == nil {
			continue
		}
		job := pod.Annotations[schedulingv1.KubeGroupNameAnnotationKey]
		target := targets[job]
		if target == nil {
			continue
		}
		if nodes[node] == nil {
			return fmt.Sprintf("%s on unknown node %s", podName, node)
		}
		free[node] -= pod.Spec.Containers[0].Resources.Requests.Cpu().MilliValue()
		for key, value := range pod.Spec.NodeSelector {
			if nodes[node].Labels[key] != value {
				return fmt.Sprintf("%s on %s violates nodeSelector %s=%s", podName, node, key, value)
			}
		}
		hasPAA := target.Spec.TopologyAffinity != nil && target.Spec.TopologyAffinity.PodGroupAntiAffinity != nil
		if hasPAA && excludedZones[zoneOfNode(node)] {
			return fmt.Sprintf("%s on %s violates required PodGroup anti-affinity", podName, node)
		}
		for _, policy := range target.Spec.SubGroupPolicy {
			if policy.Name != pod.Labels["role"] {
				continue
			}
			tier := *policy.NetworkTopology.HighestTierAllowed
			key := job + "/" + pod.Labels["role"] + "/" + pod.Labels["idx"]
			if seen, ok := groupDomain[key]; ok && seen != domain(node, tier) {
				return fmt.Sprintf("SubGroup %s spans %s and %s at tier %d", key, seen, domain(node, tier), tier)
			}
			groupDomain[key] = domain(node, tier)
		}
		if nt := target.Spec.NetworkTopology; nt != nil && nt.Mode == schedulingv1.HardNetworkTopologyMode {
			d := domain(node, *nt.HighestTierAllowed)
			if seen, ok := jobDomain[job]; ok && seen != d {
				return fmt.Sprintf("job %s spans %s and %s at tier %d", job, seen, d, *nt.HighestTierAllowed)
			}
			jobDomain[job] = d
		}
	}
	for node, left := range free {
		if left < 0 {
			return fmt.Sprintf("node %s over-committed by %dm CPU", node, -left)
		}
	}
	return ""
}

func genContentionScenario(seed int64) *singleJobScenario {
	rng := rand.New(rand.NewSource(seed*104729 + 17))
	zones, racks, perRack := 2, 3+rng.Intn(3), 1+rng.Intn(2)
	topo := buildProbeTopo(zones, racks, perRack, "8", "64Gi", nil)
	pooled := map[string]bool{}
	for _, rack := range topo.racks {
		pooled[rack] = rng.Intn(5) < 2
	}
	pgs := []*schedulingv1.PodGroup{util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)}
	var pods []*v1.Pod
	for i, node := range topo.nodes {
		if pooled[rackOfNode(node.Name)] {
			node.Labels["pool"] = "x"
		}
		if rng.Intn(10) < 7 {
			cpu := []int{2, 4, 6}[rng.Intn(3)]
			pods = append(pods, util.BuildPod("c1", fmt.Sprintf("filler-%03d", i), node.Name, v1.PodRunning, api.BuildResourceList(fmt.Sprint(cpu), "1Gi"),
				"filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil))
		}
	}
	target := util.BuildPodGroup("job", "c1", "q1", 0, nil, schedulingv1.PodGroupInqueue)
	var summary []string
	if jobTier := []int{0, 0, 2, 3}[rng.Intn(4)]; jobTier > 0 {
		tier := jobTier
		target.Spec.NetworkTopology = &schedulingv1.NetworkTopologySpec{Mode: schedulingv1.HardNetworkTopologyMode, HighestTierAllowed: &tier}
		summary = append(summary, fmt.Sprintf("job hard tier %d", jobTier))
	}
	perm := rng.Perm(12)
	next := 0
	var policies []sgPolicy
	for i := 0; i < 3; i++ {
		p := sgPolicy{
			name: fmt.Sprintf("p%d", i), cpu: []int{2, 4, 6, 8}[rng.Intn(4)], size: 1 + rng.Intn(2), groups: 1 + rng.Intn(2),
			tier: []int{1, 1, 2}[rng.Intn(3)], pinned: rng.Intn(10) < 3,
		}
		policies = append(policies, p)
		target.Spec.SubGroupPolicy = append(target.Spec.SubGroupPolicy, subGroupPolicySpec(p))
		summary = append(summary, fmt.Sprintf("%s: %d groups x %d x %dcpu tier %d pinned=%t", p.name, p.groups, p.size, p.cpu, p.tier, p.pinned))
	}
	jobPods := subGroupPods("job", policies, func() int { next++; return perm[next-1] })
	target.Spec.MinMember = int32(len(jobPods))
	pgs = append(pgs, target)
	pods = append(pods, jobPods...)
	tc := &uthelper.TestCommonStruct{Name: fmt.Sprintf("contention-%d", seed), PodGroups: pgs, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return &singleJobScenario{tc: tc, pods: len(jobPods),
		summary: fmt.Sprintf("topo %dx%dx%d; %s", zones, racks, perRack, strings.Join(summary, "; "))}
}
