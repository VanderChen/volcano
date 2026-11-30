/*
Copyright 2025 The Volcano Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the License and the specific language governing permissions and
limitations under the License.
*/

package grouptopologyaffinity

import (
	"fmt"
	"sort"
	"strings"
	"sync/atomic"

	"k8s.io/apimachinery/pkg/util/sets"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/klog/v2"
	fwk "k8s.io/kube-scheduler/framework"
	"k8s.io/utils/set"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
)

const (
	PluginName    = "group-topology-affinity"
	PluginWeight  = "weight"
	DefaultWeight = 1
	FullScore     = 1.0
	ZeroScore     = 0.0
	// UsableRegionEnable is the argument that makes a required PodGroup
	// anti-affinity term exclude the nodes of the occupied domains instead of
	// every HyperNode that is not inside a free domain. See usableRegion.
	UsableRegionEnable = "antiaffinity.usable-region.enable"
	// antiAffinityReason names the required PodGroup anti-affinity where the
	// HyperNodes it excludes are reported.
	antiAffinityReason = "podGroupAntiAffinity"
)

// irregularTopologyReported tells that the last session that asked for the
// usable region found the HyperNodes not to be a regular tree and that this was
// logged. A plugin lives for one session, so what is kept from one session to
// the next is kept here.
var irregularTopologyReported atomic.Bool

type groupTopologyAffinityPlugin struct {
	pluginArguments   framework.Arguments
	weight            int
	constraintSession *framework.Session
	compiled          map[constraintKey]compiledTerms
	// usableRegion is the argument UsableRegionEnable.
	//
	// A required PodGroup anti-affinity term says which domains a job must stay
	// out of. It does not say that the job must be in one HyperNode. Without the
	// argument the plugin offers the allocate action only the HyperNodes that lie
	// inside a free domain, so a HyperNode that holds free and occupied domains
	// is no candidate, and a job that needs more than one free domain is not
	// placed. With the argument the HyperNodes stay candidates, and the plugin
	// tells the action which nodes the job can use: those outside the occupied
	// domains.
	usableRegion bool
	// usableRegionSession is the session in which the usable region applies.
	usableRegionSession *framework.Session
}

func New(arguments framework.Arguments) framework.Plugin {
	weight := DefaultWeight
	arguments.GetInt(&weight, PluginWeight)
	if weight < 0 {
		weight = DefaultWeight
	}
	usableRegion := false
	arguments.GetBool(&usableRegion, UsableRegionEnable)
	return &groupTopologyAffinityPlugin{
		pluginArguments: arguments,
		weight:          weight,
		usableRegion:    usableRegion,
	}
}

func (gta *groupTopologyAffinityPlugin) Name() string {
	return PluginName
}

func (gta *groupTopologyAffinityPlugin) OnSessionOpen(ssn *framework.Session) {
	gta.enablePlacementTracking(ssn)
	gta.enableUsableRegion(ssn)
	// The node filter and the score of this plugin read the labels of
	// PodGroups and of namespaces, and no label and no annotation of a pod.
	ssn.AddPodMetadataKeysFn(gta.Name(), func() (labels, annotations []string) { return nil, nil })
	ssn.AddHyperNodeCandidateFn(gta.Name(), func(job *api.JobInfo, subJob *api.SubJobInfo, root *api.HyperNodeInfo, candidates []*api.HyperNodeInfo) api.HyperNodeGradientResult {
		placement := job.AllocatedHyperNode
		if subJob != nil {
			placement = subJob.AllocatedHyperNode
		}
		searchRoot, err := getSearchRootForGradient(ssn.HyperNodes, root, maxHyperNodeTier(ssn.HyperNodesSetByTier), placement)
		if err != nil {
			return api.HyperNodeGradientResult{}
		}
		constraints, err := gta.constraintsFor(ssn, job, false)
		if err != nil {
			return api.HyperNodeGradientResult{}
		}
		if len(constraints) == 0 && searchRoot.Name == root.Name {
			return api.HyperNodeGradientResult{Unconstrained: true}
		}
		var eligible []*api.HyperNodeInfo
		for _, candidate := range candidates {
			if ssn.HyperNodes.GetLCAHyperNode(searchRoot.Name, candidate.Name) == searchRoot.Name &&
				satisfiesAntiAffinity(ssn.HyperNodeIndex(), candidate, constraints) {
				eligible = append(eligible, candidate)
			}
		}
		return api.HyperNodeGradientResult{Gradients: [][]*api.HyperNodeInfo{eligible}}
	})
	ssn.AddHyperNodeGradientForJobFn(gta.Name(), func(job *api.JobInfo, hyperNode *api.HyperNodeInfo, purpose api.SearchPurpose) api.HyperNodeGradientResult {
		return gta.hyperNodeGradientForJob(ssn, job, hyperNode, purpose)
	})

	ssn.AddHyperNodeGradientForSubJobFn(gta.Name(), func(subJob *api.SubJobInfo, hyperNode *api.HyperNodeInfo, purpose api.SearchPurpose) api.HyperNodeGradientResult {
		job, ok := ssn.Jobs[subJob.Job]
		if !ok {
			return api.HyperNodeGradientResult{}
		}
		return gta.hyperNodeGradientForSubJob(ssn, job, subJob, hyperNode, purpose)
	})

	ssn.AddHyperNodeOrderFn(gta.Name(), func(subJob *api.SubJobInfo, hyperNodes map[string][]*api.NodeInfo) (map[string]float64, error) {
		job, ok := ssn.Jobs[subJob.Job]
		if !ok {
			return nil, nil
		}
		return gta.hyperNodeOrderFn(ssn, job, hyperNodes)
	})
}

func (gta *groupTopologyAffinityPlugin) OnSessionClose(ssn *framework.Session) {
	gta.constraintSession = nil
	gta.compiled = nil
	gta.usableRegionSession = nil
}

// hyperNodeGradientForJob returns HyperNode candidates for podGroupAntiAffinity.
// Hard required terms filter candidates; jobs without hard rules return an
// unconstrained result unless their existing placement restricts the search root.
func (gta *groupTopologyAffinityPlugin) hyperNodeGradientForJob(
	ssn *framework.Session,
	job *api.JobInfo,
	root *api.HyperNodeInfo,
	purpose api.SearchPurpose,
) api.HyperNodeGradientResult {
	return gta.hyperNodeGradient(ssn, job, root, job.AllocatedHyperNode, purpose)
}

func (gta *groupTopologyAffinityPlugin) hyperNodeGradientForSubJob(
	ssn *framework.Session,
	job *api.JobInfo,
	subJob *api.SubJobInfo,
	root *api.HyperNodeInfo,
	purpose api.SearchPurpose,
) api.HyperNodeGradientResult {
	return gta.hyperNodeGradient(ssn, job, root, subJob.AllocatedHyperNode, purpose)
}

// hyperNodeGradient returns the HyperNodes under root that the job, or the
// subJob whose placement allocatedHyperNode is, may be placed in.
//
// The hard terms exclude HyperNodes by name, except from a search for a
// placement while the usable region applies: there they exclude nodes (see
// usableNodes), and the gradient only keeps the unit in the domain it is
// placed in already. A search for victims still gets the HyperNodes by name:
// evicting tasks in a HyperNode of which the job can use only a part does not
// tell that the part is what becomes free.
func (gta *groupTopologyAffinityPlugin) hyperNodeGradient(
	ssn *framework.Session,
	job *api.JobInfo,
	root *api.HyperNodeInfo,
	allocatedHyperNode string,
	purpose api.SearchPurpose,
) api.HyperNodeGradientResult {
	maxTier := maxHyperNodeTier(ssn.HyperNodesSetByTier)
	hardTerms := job.RequiredPodGroupAntiAffinityTerms()
	if len(hardTerms) > 0 && purpose == api.PurposeAllocate && gta.usableRegionSession == ssn {
		// Terms that cannot be read exclude everything, as they do by name.
		if err := gta.compiledTermsFor(ssn, job, false).err; err != nil {
			klog.Errorf("compile podGroup anti-affinity terms failed, job=%s, err=%v", job.UID, err)
			return api.HyperNodeGradientResult{}
		}
		hardTerms = nil
	}
	if len(hardTerms) > 0 {
		klog.V(5).Infof("podGroup anti-affinity: evaluate gradient, job=%s, rootHyperNode=%s, allocatedHyperNode=%s",
			klog.KRef(job.Namespace, job.Name), root.Name, allocatedHyperNode)
		result, err := gta.buildPodGroupAntiAffinityGradient(
			ssn, job, root, maxTier, allocatedHyperNode,
		)
		if err != nil {
			klog.Errorf("build podGroup anti-affinity gradient failed, job=%s, err=%v", job.UID, err)
			return api.HyperNodeGradientResult{}
		}
		return api.HyperNodeGradientResult{Gradients: result}
	}

	searchRoot, err := getSearchRootForGradient(
		ssn.HyperNodes, root, maxTier, allocatedHyperNode,
	)
	if err != nil {
		klog.ErrorS(err, "Resolve podGroup anti-affinity search root failed", "job", job.UID)
		return api.HyperNodeGradientResult{}
	}
	if searchRoot.Name == root.Name {
		return api.HyperNodeGradientResult{Unconstrained: true}
	}
	eligibleHyperNodes := gta.bfsEligibleHyperNodesUnderRoot(ssn, searchRoot, maxTier)
	return api.HyperNodeGradientResult{Gradients: groupHyperNodesByTierAsc(eligibleHyperNodes)}
}

func (gta *groupTopologyAffinityPlugin) bfsEligibleHyperNodesUnderRoot(
	ssn *framework.Session,
	searchRoot *api.HyperNodeInfo,
	highestAllowedTier int,
) map[int][]*api.HyperNodeInfo {
	enqueued := set.New[string]()
	processQueue := []*api.HyperNodeInfo{searchRoot}
	enqueued.Insert(searchRoot.Name)

	eligibleByTier := make(map[int][]*api.HyperNodeInfo)
	for len(processQueue) > 0 {
		current := processQueue[0]
		processQueue = processQueue[1:]

		if current.Tier() <= highestAllowedTier {
			eligibleByTier[current.Tier()] = append(eligibleByTier[current.Tier()], current)
		}

		for child := range current.Children {
			if enqueued.Has(child) {
				continue
			}
			childHN, ok := ssn.HyperNodes[child]
			if !ok {
				continue
			}
			processQueue = append(processQueue, childHN)
			enqueued.Insert(child)
		}
	}
	return eligibleByTier
}

// buildPodGroupAntiAffinityGradient builds topology-only HyperNode gradients for hard
// podGroupAntiAffinity: BFS from the search root, drop candidates whose ancestor HyperNode
// at any required term tier overlaps a matching PodGroup's allocation.
func (gta *groupTopologyAffinityPlugin) buildPodGroupAntiAffinityGradient(
	ssn *framework.Session,
	job *api.JobInfo,
	root *api.HyperNodeInfo,
	highestAllowedTier int,
	allocatedHyperNode string,
) ([][]*api.HyperNodeInfo, error) {
	constraints, err := gta.constraintsFor(ssn, job, false)
	if err != nil {
		return nil, err
	}
	searchRoot, err := getSearchRootForGradient(ssn.HyperNodes, root, highestAllowedTier, allocatedHyperNode)
	if err != nil {
		return nil, err
	}
	eligible := gta.bfsEligibleHyperNodesUnderRoot(ssn, searchRoot, highestAllowedTier)
	for tier, candidates := range eligible {
		filtered := candidates[:0]
		for _, candidate := range candidates {
			if satisfiesAntiAffinity(ssn.HyperNodeIndex(), candidate, constraints) {
				filtered = append(filtered, candidate)
			}
		}
		if len(filtered) == 0 {
			delete(eligible, tier)
		} else {
			eligible[tier] = filtered
		}
	}
	if klog.V(5).Enabled() {
		klog.InfoS("PodGroup anti-affinity gradient result", "job", job.UID,
			"searchRoot", searchRoot.Name, "eligibleHyperNodes", hyperNodeNamesByTier(eligible))
	}
	return groupHyperNodesByTierAsc(eligible), nil
}

// enableUsableRegion registers the nodes the jobs of the session can use, when
// the argument asks for the usable region and a job has a required term.
//
// Nodes instead of HyperNodes must not change where a job is placed that fits
// one of the HyperNodes that lie inside a free domain: that job must find the
// same HyperNodes with the same nodes first. This holds when
//   - the HyperNodes that hold a node are the finest one and its ancestors, so
//     that excluding the nodes of an occupied domain takes nothing from a
//     HyperNode in another domain, and
//   - a HyperNode has a lower tier than its parent, so that the HyperNodes that
//     are candidates only by their nodes, which hold more than one domain,
//     come after those inside one domain in a search from fine to coarse.
//
// A topology for which either does not hold is not regular. The usable region
// is then not applied in the session, and the terms exclude HyperNodes by name
// as without the argument.
func (gta *groupTopologyAffinityPlugin) enableUsableRegion(ssn *framework.Session) {
	gta.usableRegionSession = nil
	if !gta.usableRegion {
		irregularTopologyReported.Store(false)
		return
	}
	if !ssn.HyperNodesReadyToSchedule {
		return
	}
	required := false
	for _, job := range ssn.Jobs {
		if job != nil && job.ContainsHardPodGroupAntiAffinity() {
			required = true
			break
		}
	}
	if !required {
		return
	}
	if reason := irregularTopology(ssn); reason != "" {
		// The error is logged when the topology is first found not to be
		// regular, not in every session in which it still is not.
		if !irregularTopologyReported.Swap(true) {
			klog.ErrorS(nil, "The usable region of required podGroup anti-affinity is not applied: the HyperNodes are not a regular tree",
				"argument", UsableRegionEnable, "reason", reason)
		}
		return
	}
	irregularTopologyReported.Store(false)
	gta.usableRegionSession = ssn
	ssn.AddJobNodeFilterFn(gta.Name(), func(job *api.JobInfo, nodes []*api.NodeInfo) ([]*api.NodeInfo, string) {
		return gta.usableNodes(ssn, job, nodes)
	})
}

// irregularTopology returns why the HyperNodes of the session are not a tree in
// which tiers and membership agree, or nothing when they are.
func irregularTopology(ssn *framework.Session) string {
	index := ssn.HyperNodeIndex()
	if index.HasOverlappingNodes() {
		return "a node is a member of HyperNodes that are not ancestors of one another"
	}
	for name, hyperNode := range ssn.HyperNodes {
		ancestors := index.Ancestors(name)
		if len(ancestors) < 2 {
			continue
		}
		if parent := ssn.HyperNodes[ancestors[1]]; parent != nil && parent.Tier() <= hyperNode.Tier() {
			return fmt.Sprintf("the tier of HyperNode %s is not below the tier of its parent %s", name, parent.Name)
		}
	}
	return ""
}

// usableNodes returns the nodes the required PodGroup anti-affinity terms of
// the job let it use, and the name of the rule when they exclude nodes.
//
// A node is judged as its finest HyperNode is judged by name: it is excluded
// when, at the tier of a term, the domain of that HyperNode is occupied by a
// matching PodGroup or does not exist. In a regular tree the nodes of a
// HyperNode that lies inside one domain are thus all excluded or all usable,
// as the HyperNode is when it is judged by name.
func (gta *groupTopologyAffinityPlugin) usableNodes(ssn *framework.Session, job *api.JobInfo, nodes []*api.NodeInfo) ([]*api.NodeInfo, string) {
	if len(job.RequiredPodGroupAntiAffinityTerms()) == 0 {
		return nodes, ""
	}
	constraints, err := gta.constraintsFor(ssn, job, false)
	if err != nil {
		// Terms that cannot be read exclude everything, as they do by name.
		klog.Errorf("evaluate podGroup anti-affinity terms failed, job=%s, err=%v", job.UID, err)
		return nil, antiAffinityReason
	}
	index := ssn.HyperNodeIndex()
	// usableIn keeps the answer for the finest HyperNodes that were judged.
	usableIn := make(map[string]bool)
	// usable holds the nodes that are kept, from the first node that is left
	// out on. Until then the nodes are kept as they were given.
	var usable []*api.NodeInfo
	leftOut := false
	for i, node := range nodes {
		finest := index.NodeToHyperNode[node.Name]
		keep, judged := usableIn[finest]
		if !judged {
			hyperNode := ssn.HyperNodes[finest]
			keep = hyperNode != nil && satisfiesAntiAffinity(index, hyperNode, constraints)
			usableIn[finest] = keep
		}
		switch {
		case keep && leftOut:
			usable = append(usable, node)
		case !keep && !leftOut:
			leftOut = true
			usable = append(make([]*api.NodeInfo, 0, len(nodes)-1), nodes[:i]...)
		}
	}
	if !leftOut {
		return nodes, ""
	}
	return usable, antiAffinityReason
}

// groupHyperNodesByTierAsc groups HyperNodes by tier and returns tiers in ascending order.
func groupHyperNodesByTierAsc(eligibleHyperNodes map[int][]*api.HyperNodeInfo) [][]*api.HyperNodeInfo {
	var tiers []int
	for tier := range eligibleHyperNodes {
		tiers = append(tiers, tier)
	}
	sort.Ints(tiers)

	result := make([][]*api.HyperNodeInfo, 0, len(tiers))
	for _, tier := range tiers {
		result = append(result, eligibleHyperNodes[tier])
	}
	return result
}

// satisfiesAntiAffinity compares a candidate with live peer occupancy at each
// compiled term tier. A missing ancestor cannot satisfy a required term.
func satisfiesAntiAffinity(index *api.HyperNodeIndex, candidate *api.HyperNodeInfo, constraints []antiAffinityConstraint) bool {
	for termIndex, constraint := range constraints {
		ancestor := index.AncestorAtTier(candidate.Name, constraint.tier)
		if ancestor == "" || constraint.occupied.Has(ancestor) {
			klog.V(5).InfoS("PodGroup anti-affinity rejected HyperNode", "hyperNode", candidate.Name,
				"termIndex", termIndex, "comparisonTier", constraint.tier, "conflictHyperNode", ancestor)
			return false
		}
	}
	return true
}

func (gta *groupTopologyAffinityPlugin) hyperNodeOrderFn(
	ssn *framework.Session,
	job *api.JobInfo,
	hyperNodes map[string][]*api.NodeInfo,
) (map[string]float64, error) {
	if !job.HasPreferredPodGroupAntiAffinity() {
		return nil, nil
	}
	constraints, err := gta.constraintsFor(ssn, job, true)
	if err != nil {
		return nil, err
	}
	scores := make(map[string]float64, len(hyperNodes))
	for name := range hyperNodes {
		score := FullScore
		for _, constraint := range constraints {
			if constraint.weight < 1 || constraint.weight > 100 {
				continue
			}
			ancestor := ssn.HyperNodeIndex().AncestorAtTier(name, constraint.tier)
			if ancestor != "" && constraint.occupied.Has(ancestor) {
				score -= float64(constraint.weight) / 100.0
			}
		}
		scores[name] = float64(gta.weight) * max(ZeroScore, score) * float64(fwk.MaxNodeScore)
	}
	if klog.V(5).Enabled() {
		klog.InfoS("PodGroup anti-affinity preferred scores", "job", job.UID, "pluginWeight", gta.weight, "scores", scores)
	}
	return scores, nil
}

func maxHyperNodeTier(hyperNodesSetByTier map[int]sets.Set[string]) int {
	maxTier := 0
	for tier := range hyperNodesSetByTier {
		if tier > maxTier {
			maxTier = tier
		}
	}
	return maxTier
}

func getSearchRootForGradient(
	hyperNodes api.HyperNodeInfoMap,
	hyperNodeAvailable *api.HyperNodeInfo,
	highestAllowedTier int,
	allocatedHyperNode string,
) (*api.HyperNodeInfo, error) {
	if allocatedHyperNode == "" {
		return hyperNodeAvailable, nil
	}

	hyperNodeHighestAllowed, err := getHighestAllowedHyperNode(hyperNodes, highestAllowedTier, allocatedHyperNode)
	if err != nil {
		return nil, fmt.Errorf("get highest allowed hyperNode failed: %w", err)
	}

	lca := hyperNodes.GetLCAHyperNode(hyperNodeAvailable.Name, hyperNodeHighestAllowed)
	if lca == hyperNodeHighestAllowed {
		return hyperNodeAvailable, nil
	}
	if lca == hyperNodeAvailable.Name {
		hni, ok := hyperNodes[hyperNodeHighestAllowed]
		if !ok {
			return nil, fmt.Errorf("failed to get highest allowed HyperNode info for %s", hyperNodeHighestAllowed)
		}
		return hni, nil
	}

	return nil, fmt.Errorf("there is no intersection between hyperNodeAvailable %s and hyperNodeHighestAllowed %s",
		hyperNodeAvailable.Name, hyperNodeHighestAllowed)
}

func getHighestAllowedHyperNode(hyperNodes api.HyperNodeInfoMap, highestAllowedTier int, allocatedHyperNode string) (string, error) {
	var highestAllowedHyperNode string

	for _, ancestor := range hyperNodes.GetAncestors(allocatedHyperNode) {
		hni, ok := hyperNodes[ancestor]
		if !ok {
			return "", fmt.Errorf("allocated hyperNode %s ancestor %s not found", allocatedHyperNode, ancestor)
		}
		if hni.Tier() > highestAllowedTier {
			break
		}
		highestAllowedHyperNode = ancestor
	}

	if highestAllowedHyperNode == "" {
		return "", fmt.Errorf("allocated hyperNode %s tier is greater than highest allowed tier %d", allocatedHyperNode, highestAllowedTier)
	}

	return highestAllowedHyperNode, nil
}

func namespaceListerForSession(ssn *framework.Session) corelisters.NamespaceLister {
	if ssn == nil || ssn.InformerFactory() == nil {
		return nil
	}
	return ssn.InformerFactory().Core().V1().Namespaces().Lister()
}

func hyperNodeNamesByTier(hyperNodesByTier map[int][]*api.HyperNodeInfo) string {
	if len(hyperNodesByTier) == 0 {
		return "{}"
	}
	tiers := make([]int, 0, len(hyperNodesByTier))
	for tier := range hyperNodesByTier {
		tiers = append(tiers, tier)
	}
	sort.Ints(tiers)

	parts := make([]string, 0, len(tiers))
	for _, tier := range tiers {
		names := make([]string, 0, len(hyperNodesByTier[tier]))
		for _, hn := range hyperNodesByTier[tier] {
			names = append(names, hn.Name)
		}
		sort.Strings(names)
		parts = append(parts, fmt.Sprintf("tier-%d:[%s]", tier, strings.Join(names, ",")))
	}
	return "{" + strings.Join(parts, " ") + "}"
}
