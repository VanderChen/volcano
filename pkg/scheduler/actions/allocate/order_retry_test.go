/*
Copyright 2026 The Volcano Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package allocate

import (
	"fmt"
	"math"
	"math/bits"
	"math/rand"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/client-go/tools/record"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	fwk "k8s.io/kube-scheduler/framework"
	"k8s.io/kubernetes/pkg/features"
	"k8s.io/utils/ptr"

	"volcano.sh/apis/pkg/apis/scheduling"
	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/metrics"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/plugins/priority"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	// retryTestPolicyLabel tells which SubGroup policy a pod belongs to.
	retryTestPolicyLabel = "policy"
	// retryTestPoolLabel marks the nodes that the pods of a pool select.
	retryTestPoolLabel = "pool"
	// retryTestWorkers is the policy of the jobs that have a single one.
	retryTestWorkers = "worker"
)

// retryTestPolicy returns a SubGroup policy of the job of the retry tests. Its
// SubGroups hold the pods that carry its name as their policy label, one
// SubGroup for each value of the group label. A SubGroup has room in one
// HyperNode of the tier and is placed with size of its pods; the job needs
// minSubGroups of them.
func retryTestPolicy(name string, tier int, size, minSubGroups int32) schedulingv1beta1.SubGroupPolicySpec {
	policy := util.BuildSubGroupPolicyWithMinSubGroups(name, []string{tieTestGroupLabel}, "hard", tier, size, minSubGroups)
	policy.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{retryTestPolicyLabel: name}}
	return policy
}

// retryTestJob returns the PodGroup of the job of the retry tests, which has
// no network topology of its own: every rack, every zone and the cluster are
// its candidates.
func retryTestJob(minMember int32, policies ...schedulingv1beta1.SubGroupPolicySpec) *schedulingv1beta1.PodGroup {
	return util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, minMember, nil,
		schedulingv1beta1.PodGroupInqueue, "", 0, policies)
}

// retryTestPod returns a pending pod of the job of the retry tests, in the
// SubGroup of the policy with the given number. SubGroups are handled in the
// order of their numbers. With a pool, the pod selects the nodes of that pool.
func retryTestPod(name, policy string, group int, cpu, pool string) *v1.Pod {
	var selector map[string]string
	if pool != "" {
		selector = map[string]string{retryTestPoolLabel: pool}
	}
	return searchTestTask(name, cpu, policy,
		map[string]string{retryTestPolicyLabel: policy, tieTestGroupLabel: strconv.Itoa(group)}, selector)
}

// retryTestTree returns one zone of racks with one node of the given CPUs
// each. used are the CPUs in use on the node of each rack, and pools the pools
// of the nodes, by rack. The pods that use the CPUs are returned.
func retryTestTree(cpus string, used []int, pools map[int]string) (*rackTree, []*v1.Pod) {
	tree := newRackTree([]int{len(used)}, 1, api.BuildResourceList(cpus, "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	var occupants []*v1.Pod
	for rack, cpu := range used {
		occupants = append(occupants, searchTestOccupants(0, rack, []int{cpu})...)
		if pool, found := pools[rack]; found {
			tree.labelRack(0, rack, map[string]string{retryTestPoolLabel: pool})
		}
	}
	return tree, occupants
}

// retryTestFixture returns the fixture of a job of the retry tests.
func retryTestFixture(tree *rackTree, podGroup *schedulingv1beta1.PodGroup, pods ...[]*v1.Pod) searchFixture {
	fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}}
	for _, some := range pods {
		fixture.pods = append(fixture.pods, some...)
	}
	return fixture
}

// orderRetryEnd is how the retry of a job in one candidate HyperNode ended,
// after how many trials.
type orderRetryEnd struct {
	retries int
	end     string
}

// orderRetryReport is what the action logged about the retries of a session.
type orderRetryReport struct {
	// ends holds how the retry ended, by candidate, and maxSteps how many
	// steps it could make there at most.
	ends     map[string]orderRetryEnd
	maxSteps map[string]int
	// kinds are the numbers of kinds of subJobs that were reported.
	kinds sets.Set[int]
	// trials counts, by HyperNode, the trials of a job that were started
	// until the last retry ended.
	trials map[string]int
}

var (
	orderRetryEndLine = regexp.MustCompile(`"Retry of job in hyperNode with other orders of its subJobs ended" job="[^"]*" hyperNode="([^"]*)" ` +
		`retries=(\d+) endReason="([^"]*)" promoted=\S+ kinds=(\d+) maxSteps=(\d+)`)
	// jobTrialLine is the line every trial of a job begins with, of the
	// search and of the retry alike. The tests count the trials by it, apart
	// from what the retry reports, so they rely on the text of that line.
	jobTrialLine = regexp.MustCompile(`"Try to allocate resource for job in hyperNode" job="[^"]*" hyperNode="([^"]*)"`)
)

// readOrderRetryReport reads what the action logged at verbosity 4, at which
// every candidate is reported, also one in which no trial was made. The
// trials are counted where every trial of a job begins, apart from the retry.
func readOrderRetryReport(t *testing.T, logs string) orderRetryReport {
	t.Helper()
	report := orderRetryReport{ends: map[string]orderRetryEnd{}, maxSteps: map[string]int{}, kinds: sets.New[int](), trials: map[string]int{}}
	ended := 0
	for _, match := range orderRetryEndLine.FindAllStringSubmatchIndex(logs, -1) {
		candidate := logs[match[2]:match[3]]
		retries, err := strconv.Atoi(logs[match[4]:match[5]])
		require.NoError(t, err)
		kinds, err := strconv.Atoi(logs[match[8]:match[9]])
		require.NoError(t, err)
		maxSteps, err := strconv.Atoi(logs[match[10]:match[11]])
		require.NoError(t, err)
		require.NotContains(t, report.ends, candidate, "a candidate ends once")
		report.ends[candidate] = orderRetryEnd{retries: retries, end: logs[match[6]:match[7]]}
		report.maxSteps[candidate] = maxSteps
		report.kinds.Insert(kinds)
		ended = match[1]
	}
	for _, match := range jobTrialLine.FindAllStringSubmatch(logs[:ended], -1) {
		report.trials[match[1]]++
	}
	return report
}

// orderRetryCounts returns the counter of the candidates of the retry, by how
// the retry ended in them, and the counter of the trials the retry made.
func orderRetryCounts(t *testing.T) (candidates map[string]float64, trials float64) {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	candidates = map[string]float64{}
	for _, family := range families {
		switch family.GetName() {
		case metrics.VolcanoSubSystemName + "_subjob_order_retry_candidates_total":
			for _, metric := range family.GetMetric() {
				for _, label := range metric.GetLabel() {
					candidates[label.GetValue()] = metric.GetCounter().GetValue()
				}
			}
		case metrics.VolcanoSubSystemName + "_subjob_order_retry_trials_total":
			for _, metric := range family.GetMetric() {
				trials = metric.GetCounter().GetValue()
			}
		}
	}
	return candidates, trials
}

// describeSearchState lists what a search leaves behind besides what
// describeSearchResult reports: the state of the tasks and of their pods, the
// HyperNodes of the jobs and their subJobs, and the resources of the nodes.
func describeSearchState(ssn *framework.Session) string {
	var lines []string
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		lines = append(lines, fmt.Sprintf("job %s: allocated to %q, dirty %t", id, job.AllocatedHyperNode, job.AllocatedHyperNodeDirty))
		for _, subJobID := range sets.List(sets.KeySet(job.SubJobs)) {
			subJob := job.SubJobs[subJobID]
			lines = append(lines, fmt.Sprintf("  subJob %s: allocated to %q, nominated to %q", subJobID, subJob.AllocatedHyperNode, subJob.NominatedHyperNode))
		}
		var tasks []string
		for _, task := range job.Tasks {
			tasks = append(tasks, fmt.Sprintf("  task %s: %s on %q, pod on %q, nominated to %q, in %q", task.Name, task.Status, task.NodeName,
				task.Pod.Spec.NodeName, task.Pod.Status.NominatedNodeName, task.JobAllocatedHyperNode))
		}
		sort.Strings(tasks)
		lines = append(lines, tasks...)
	}
	for _, name := range sets.List(sets.KeySet(ssn.Nodes)) {
		node := ssn.Nodes[name]
		lines = append(lines, fmt.Sprintf("node %s: %d tasks, idle %s, used %s, pipelined %s", name, len(node.Tasks),
			describeResource(node.Idle), describeResource(node.Used), describeResource(node.Pipelined)))
	}
	return strings.Join(lines, "\n")
}

// describeResource lists what a resource holds. A scalar resource of which it
// holds nothing is left out: a task that waited on a node in a trial that was
// given up leaves such an entry behind.
func describeResource(resource *api.Resource) string {
	parts := []string{fmt.Sprintf("cpu %.0f", resource.MilliCPU), fmt.Sprintf("memory %.0f", resource.Memory)}
	for _, name := range sets.List(sets.KeySet(resource.ScalarResources)) {
		if value := resource.ScalarResources[name]; value != 0 {
			parts = append(parts, fmt.Sprintf("%s %.0f", name, value))
		}
	}
	return strings.Join(parts, ", ")
}

// The searches the retry follows: the one that tries all HyperNodes, the one
// that ranks them, and the latter with every other argument of the search as
// well: the fit bound, the rank for jobs with SubGroups and the node filter of
// the queue.
const (
	retryTestTryingAll     = "trying all"
	retryTestRanked        = "rankVerify"
	retryTestEveryArgument = "every other argument"
)

// retryTestSearches are those searches. The deterministic tie-break makes the
// sessions with and without the retry comparable.
var retryTestSearches = []struct {
	name string
	keys []string
}{
	{name: retryTestTryingAll, keys: []string{conf.EnableDeterministicTieBreakKey}},
	{name: retryTestRanked, keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}},
	{
		name: retryTestEveryArgument,
		keys: []string{
			conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey,
			conf.EnableSubGroupJobRankVerifyKey, conf.EnableHyperNodeQueueNodeFilterKey,
		},
	},
}

// contentionFixture returns the job whose SubGroups stand in each other's way.
// One zone has two racks of one node with 4 CPUs each. The node of the first
// rack is the only one of pool a and has 1 CPU free; the second rack is empty.
// The job has two SubGroups of one pod of 1 CPU that needs a rack: x may use
// any node, y those of pool a. x is handled first and takes the first rack,
// which is the fuller one, so y has no room. With y first, y takes the first
// rack and x the second.
//
// The job needs both pods. It says so by needing every SubGroup of its policy,
// or, with minSubGroups 0, by its minMember alone.
func contentionFixture(minSubGroups int32) searchFixture {
	tree, occupants := retryTestTree("4", []int{3, 0}, map[int]string{0: "a"})
	return retryTestFixture(tree, retryTestJob(2, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, minSubGroups)),
		[]*v1.Pod{retryTestPod("x", retryTestWorkers, 0, "1", ""), retryTestPod("y", retryTestWorkers, 1, "1", "a")}, occupants)
}

// secondRackInUseFixture returns the job of contentionFixture with the second
// rack of the zone in use: y selects the first rack, which x takes in the
// search, and with y first, x is left the second rack. terminating tells that
// the pod which uses the second rack is terminating, so that x can wait for
// it, and freeZone that a second zone has a free rack.
func secondRackInUseFixture(terminating, freeZone bool) searchFixture {
	racksInZone := []int{2}
	if freeZone {
		racksInZone = append(racksInZone, 1)
	}
	tree := newRackTree(racksInZone, 1, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	tree.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
	occupants := searchTestOccupants(0, 0, []int{3})
	if terminating {
		occupants = append(occupants, searchTestTerminating(rackTreeNode(0, 1, 0), 4))
	} else {
		occupants = append(occupants, searchTestOccupants(0, 1, []int{4})...)
	}
	return retryTestFixture(tree, retryTestJob(2, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)),
		[]*v1.Pod{retryTestPod("x", retryTestWorkers, 0, "1", ""), retryTestPod("y", retryTestWorkers, 1, "1", "a")}, occupants)
}

// poolMoveFixture returns a job of three SubGroups of one pod of 2 CPUs each,
// w, x and y, handled in that order. One zone has three racks of one node,
// each with room for one of the pods; a pod that may choose takes the first
// rack, then the second. w may use every rack, x the first two, y the first.
// tiers are the highest tiers allowed of w, x and y: a rack, or the zone,
// which is the same for a SubGroup of one pod.
//
//	the search  [w x y]  w rack 0, x rack 1, y is blocked
//	retry 1     [y w x]  y rack 0, w rack 1, x is blocked
//	retry 2     [x y w]  x rack 0, y is blocked again and moves before x
//	retry 3     [y x w]  y rack 0, x rack 1, w rack 2
func poolMoveFixture(tiers [3]int) searchFixture {
	tree := newRackTree([]int{3}, 1, nil)
	var occupants []*v1.Pod
	// The CPUs of the nodes and those in use: with a pod of the job the first
	// node is full, the second one at 90% and the third one at 83%.
	for rack, cpus := range [][2]int{{8, 6}, {10, 7}, {6, 3}} {
		resources := api.BuildResourceList(strconv.Itoa(cpus[0]), "64Gi", api.ScalarResource{Name: "pods", Value: "110"})
		tree.nodes[rack].Status.Allocatable, tree.nodes[rack].Status.Capacity = resources, resources
		occupants = append(occupants, searchTestOccupants(0, rack, []int{cpus[1]})...)
	}
	tree.labelRack(0, 0, map[string]string{"pool-x": "true", "pool-y": "true"})
	tree.labelRack(0, 1, map[string]string{"pool-x": "true"})
	var policies []schedulingv1beta1.SubGroupPolicySpec
	var pods []*v1.Pod
	for i, name := range []string{"w", "x", "y"} {
		policies = append(policies, retryTestPolicy(name, tiers[i], 1, 1))
		pod := retryTestPod(name, name, i, "2", "")
		if name != "w" {
			pod.Spec.NodeSelector = map[string]string{"pool-" + name: "true"}
		}
		pods = append(pods, pod)
	}
	return retryTestFixture(tree, retryTestJob(3, policies...), pods, occupants)
}

// nowhereFixture returns a job that fits nowhere, in any order: three
// SubGroups of one pod of 2 CPUs that needs a rack, of which two select the
// first rack, which has 2 CPUs free. The second rack is empty. The job needs
// all three.
func nowhereFixture() searchFixture {
	tree, occupants := retryTestTree("4", []int{2, 0}, map[int]string{0: "a"})
	return retryTestFixture(tree, retryTestJob(3, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 3)), []*v1.Pod{
		retryTestPod("flexible", retryTestWorkers, 0, "2", ""),
		retryTestPod("pinned1", retryTestWorkers, 1, "2", "a"), retryTestPod("pinned2", retryTestWorkers, 2, "2", "a"),
	}, occupants)
}

// withMinResources returns the fixture with the given CPUs and Gi of memory as
// the minResources of the PodGroup of the job, as the pods of the job request
// them: the search does not try the HyperNodes that have less, so that a job
// that needs a zone is not tried in the racks.
func (f searchFixture) withMinResources(cpus, memoryGi int) searchFixture {
	minResources := api.BuildResourceList(strconv.Itoa(cpus), fmt.Sprintf("%dGi", memoryGi))
	f.podGroups[0].Spec.MinResources = &minResources
	return f
}

// nominatedPoolMoveFixture returns a job like that of poolMoveFixture, of
// three SubGroups that need a rack and request 2 CPUs each: w and y with one
// pod, x with two pods that preemption nominated to the node of the second
// rack. Each of the three racks has room for one SubGroup, the second one for
// no pod more; a SubGroup that may choose takes the first rack, then the
// second. w may use every rack, x the first two, y the first. The minResources
// of the job keep it out of the racks.
func nominatedPoolMoveFixture() searchFixture {
	nominatedNode := rackTreeNode(0, 1, 0)
	tree := newRackTree([]int{3}, 1, nil)
	var occupants []*v1.Pod
	// The CPUs of the nodes, those in use and the memory: with a SubGroup of
	// the job the first two nodes have no CPU left, of which the first has
	// less memory left, and the third one is at 83% of its CPUs.
	for rack, node := range [][3]int{{8, 6, 64}, {10, 8, 640}, {6, 3, 64}} {
		resources := api.BuildResourceList(strconv.Itoa(node[0]), fmt.Sprintf("%dGi", node[2]), api.ScalarResource{Name: "pods", Value: "110"})
		tree.nodes[rack].Status.Allocatable, tree.nodes[rack].Status.Capacity = resources, resources
		occupants = append(occupants, searchTestOccupants(0, rack, []int{node[1]})...)
	}
	tree.labelRack(0, 0, map[string]string{"pool-x": "true", "pool-y": "true"})
	tree.labelRack(0, 1, map[string]string{"pool-x": "true"})
	pods := []*v1.Pod{retryTestPod("w", "w", 0, "2", "")}
	for i := 0; i < 2; i++ {
		x := retryTestPod(fmt.Sprintf("x-%d", i), "x", 1, "1", "")
		x.Spec.NodeSelector = map[string]string{"pool-x": "true"}
		x.Status.NominatedNodeName = nominatedNode
		pods = append(pods, x)
	}
	y := retryTestPod("y", "y", 2, "2", "")
	y.Spec.NodeSelector = map[string]string{"pool-y": "true"}
	podGroup := retryTestJob(4, retryTestPolicy("w", searchTestRackTier, 1, 1), retryTestPolicy("x", searchTestRackTier, 2, 1),
		retryTestPolicy("y", searchTestRackTier, 1, 1))
	fixture := retryTestFixture(tree, podGroup, append(pods, y), occupants).withMinResources(6, 4)
	fixture.prepare = func(ssn *framework.Session) {
		for id, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
			if strings.Contains(string(id), "/x-") {
				subJob.NominatedHyperNode = rackTreeRack(0, 1)
			}
		}
	}
	return fixture
}

// nominatedOutsideFixture returns a job without network topology of which a
// SubGroup is nominated to a rack. One zone has two racks of two nodes with 4
// CPUs: in the first rack each node has 1 CPU free, and the first is the only
// node of pool a; in the second rack one node has 2 CPUs free. n has two pods
// of 1 CPU and is nominated to the second rack, x has one pod that may use any
// node, y one pod that selects pool a. They are handled in that order, and the
// job needs all four pods.
//
// A SubGroup that is nominated is placed on the nodes its pods were nominated
// to, also when they are outside the candidate, as neither the job nor the
// SubGroup must fit a HyperNode. In the first rack the search places n in the
// second rack and x on the node of pool a, and y has no room. With y first,
// y takes that node, n the second rack, and x the other node of the first.
func nominatedOutsideFixture() searchFixture {
	tree := newRackTree([]int{2}, 2, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	for _, node := range tree.nodes {
		if node.Name == rackTreeNode(0, 0, 0) {
			node.Labels = map[string]string{retryTestPoolLabel: "a"}
		}
	}
	policy := func(name string, size int32) schedulingv1beta1.SubGroupPolicySpec {
		policy := util.BuildSubGroupPolicyWithMinSubGroups(name, []string{tieTestGroupLabel}, "", 0, size, 1)
		policy.LabelSelector = &metav1.LabelSelector{MatchLabels: map[string]string{retryTestPolicyLabel: name}}
		return policy
	}
	var pods []*v1.Pod
	for i := 0; i < 2; i++ {
		n := retryTestPod(fmt.Sprintf("n-%d", i), "n", 0, "1", "")
		n.Status.NominatedNodeName = rackTreeNode(0, 1, 0)
		pods = append(pods, n)
	}
	pods = append(pods, retryTestPod("x", "x", 1, "1", ""), retryTestPod("y", "y", 2, "1", "a"))
	fixture := retryTestFixture(tree, retryTestJob(4, policy("n", 2), policy("x", 1), policy("y", 1)), pods,
		searchTestOccupants(0, 0, []int{3, 3}), searchTestOccupants(0, 1, []int{2, 4}))
	fixture.prepare = func(ssn *framework.Session) {
		for id, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
			if strings.Contains(string(id), "/n-") {
				subJob.NominatedHyperNode = rackTreeRack(0, 1)
			}
		}
	}
	return fixture
}

// fewerPodsFixture returns a job whose SubGroups are placed with fewer pods
// than they have. One zone has three racks of one node with 8 CPUs and 2
// devices. The first rack has 6 CPUs and a device in use, the others 2 CPUs.
// The job has two SubGroups of two pods of 1 CPU and a device, needs all four
// pods, and a SubGroup is placed with one pod. The second and the third rack
// hold a SubGroup each.
func fewerPodsFixture() searchFixture {
	const device = "example.com/device"
	tree := newRackTree([]int{3}, 1,
		api.BuildResourceList("8", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}, api.ScalarResource{Name: device, Value: "2"}))
	occupants := []*v1.Pod{
		searchTestOccupant(rackTreeNode(0, 0, 0), api.BuildResourceList("6", "6Gi", api.ScalarResource{Name: device, Value: "1"})),
		searchTestOccupant(rackTreeNode(0, 1, 0), api.BuildResourceList("2", "2Gi")),
		searchTestOccupant(rackTreeNode(0, 2, 0), api.BuildResourceList("2", "2Gi")),
	}
	var pods []*v1.Pod
	for group := 0; group < 2; group++ {
		for i := 0; i < 2; i++ {
			pod := retryTestPod(fmt.Sprintf("p-%d-%d", group, i), retryTestWorkers, group, "1", "")
			pod.Spec.Containers[0].Resources.Requests = api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: device, Value: "1"})
			pods = append(pods, pod)
		}
	}
	return retryTestFixture(tree, retryTestJob(4, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)), pods, occupants)
}

// growthFixture returns a job of one SubGroup of two pods that may use the
// zone, which is handled first, and narrow SubGroups of two pods that need a
// rack each. One zone has two racks more than that, of one node with room for
// two pods; the last two racks have room for one pod only. The first SubGroup
// takes a rack to itself, and the last of the others has none. The job fits
// with the first SubGroup in the last two racks: every retry blocks one more
// of the others, until all of them are handled before it.
func growthFixture(narrow int) searchFixture {
	used := make([]int, narrow+2)
	used[narrow], used[narrow+1] = 1, 1
	tree, occupants := retryTestTree("2", used, nil)
	pods := []*v1.Pod{retryTestPod("wide-0", "wide", 0, "1", ""), retryTestPod("wide-1", "wide", 0, "1", "")}
	for group := 1; group <= narrow; group++ {
		for i := 0; i < 2; i++ {
			pods = append(pods, retryTestPod(fmt.Sprintf("narrow-%d-%d", group, i), "narrow", group, "1", ""))
		}
	}
	podGroup := retryTestJob(int32(len(pods)),
		retryTestPolicy("wide", searchTestZoneTier, 2, 1), retryTestPolicy("narrow", searchTestRackTier, 2, int32(narrow)))
	return retryTestFixture(tree, podGroup, pods, occupants)
}

// oneRackShortFixture returns a job of SubGroups of one pod that fills a rack
// each, in a zone with as many racks, of which the last one is not of the pool
// the pods select: the job fits nowhere, whatever the order.
func oneRackShortFixture(subGroups int) searchFixture {
	pools := map[int]string{}
	for rack := 0; rack < subGroups-1; rack++ {
		pools[rack] = "a"
	}
	tree, _ := retryTestTree("2", make([]int, subGroups), pools)
	var pods []*v1.Pod
	for group := 0; group < subGroups; group++ {
		pods = append(pods, retryTestPod(fmt.Sprintf("p-%d", group), retryTestWorkers, group, "2", "a"))
	}
	return retryTestFixture(tree, retryTestJob(int32(subGroups), retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, int32(subGroups))), pods)
}

// A job with SubGroups is placed SubGroup by SubGroup, in one order. A
// SubGroup that is handled early can take the only place a later one can use,
// and the job is then placed nowhere, although it fits with the later one
// first. With the retry, the candidates in which a SubGroup had no room after
// another one was placed are tried again with other orders, from the racks to
// the cluster, until a trial works.
//
// Every row is a job the search places nowhere. The rows tell where the retry
// places its pods, if anywhere, and for every candidate that was tried again,
// how many trials were made in it and how the retry ended there. The jobs have
// no network topology of their own, so each rack, the zone and the cluster are
// candidates.
func TestAllocateOrderRetry(t *testing.T) {
	const (
		succeeded       = metrics.SubJobOrderRetrySucceeded
		frontUnplaced   = metrics.SubJobOrderRetryFrontUnplaced
		nothingBlocked  = metrics.SubJobOrderRetryNothingBlocked
		promotedBlocked = metrics.SubJobOrderRetryPromotedBlocked
		stepBound       = metrics.SubJobOrderRetryStepBound
		sameNodes       = metrics.SubJobOrderRetrySameNodes
		capacityShort   = metrics.SubJobOrderRetryCapacity
		cluster         = framework.ClusterTopHyperNode
	)
	rack := func(i int) string { return rackTreeRack(0, i) }
	node := func(i int) string { return rackTreeNode(0, i, 0) }
	zone := rackTreeZone(0)
	workers := func(minSubGroups int32) schedulingv1beta1.SubGroupPolicySpec {
		return retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, minSubGroups)
	}
	// inEveryRack returns the same end for the first racks of the zone.
	inEveryRack := func(racks int, end orderRetryEnd, others map[string]orderRetryEnd) map[string]orderRetryEnd {
		for i := 0; i < racks; i++ {
			others[rack(i)] = end
		}
		return others
	}

	tests := []struct {
		name    string
		fixture func() searchFixture
		// wantNodes are the nodes of the pods with the retry, by the name of
		// the pod without the name of the job, and wantTasks is their number
		// where the nodes are not told. Without either the job is not placed.
		wantNodes map[string]string
		wantTasks int
		// wantEnds tells how the retry ended in every candidate it tried
		// again, and wantSteps how many steps it makes there at most.
		// wantKinds is the number of kinds of the SubGroups where some are
		// of the same kind; otherwise each is a kind of its own, and the
		// retry makes a step for each at most.
		wantEnds  map[string]orderRetryEnd
		wantSteps int
		wantKinds int
	}{
		{
			// The first rack has not the room for both pods. The second
			// rack has no node for y.
			name:      "a SubGroup that is handled first takes the only rack of the other",
			fixture:   func() searchFixture { return contentionFixture(2) },
			wantNodes: map[string]string{"x": node(1), "y": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {1, frontUnplaced}, zone: {1, succeeded}},
			wantSteps: 2,
		},
		{
			name:      "the same job when only its minMember tells that it needs every pod",
			fixture:   func() searchFixture { return contentionFixture(0) },
			wantNodes: map[string]string{"x": node(1), "y": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {1, frontUnplaced}, zone: {1, succeeded}},
			wantSteps: 2,
		},
		{
			// The pod that keeps y out of the second rack runs there with a
			// required anti-affinity to the pods of y's tenant.
			name: "a SubGroup that a running pod keeps out of the other rack",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{3, 0}, nil)
				for _, node := range tree.nodes {
					node.Labels = map[string]string{v1.LabelHostname: node.Name}
				}
				guard := util.BuildPod(searchTestNamespace, "guard", node(1), v1.PodRunning, api.BuildResourceList("1", "1Gi"), searchTestOccupantJob, nil, nil)
				guard.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{{
						LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"tenant": "y"}},
						TopologyKey:   v1.LabelHostname,
					}},
				}}
				y := retryTestPod("y", retryTestWorkers, 1, "1", "")
				y.Labels["tenant"] = "y"
				fixture := retryTestFixture(tree, retryTestJob(2, workers(2)), []*v1.Pod{retryTestPod("x", retryTestWorkers, 0, "1", ""), y, guard}, occupants)
				fixture.tiers = searchTestTiers()
				for i := range fixture.tiers[1].Plugins {
					if fixture.tiers[1].Plugins[i].Name == predicates.PluginName {
						fixture.tiers[1].Plugins[i].Arguments = framework.Arguments{predicates.PodAffinityEnable: true}
					}
				}
				return fixture
			},
			wantNodes: map[string]string{"x": node(1), "y": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {1, frontUnplaced}, zone: {1, succeeded}},
			wantSteps: 2,
		},
		{
			// Two racks have 4 CPUs free each; the first one is the fuller.
			// The first SubGroup has two pods of 2 CPUs that must share a
			// rack, is placed with one of them, and its second pod selects the
			// second rack. The second SubGroup has one pod of 3 CPUs that
			// selects the first rack. The first pod takes the first rack: the
			// second SubGroup has no room, and neither has the second pod of
			// the first. Both are blocked; the one that was blocked first goes
			// first.
			name: "two SubGroups that are blocked in one trial",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("8", []int{4, 4}, map[int]string{0: "a", 1: "b"})
				return retryTestFixture(tree, retryTestJob(3, workers(2)), []*v1.Pod{
					retryTestPod("f1", retryTestWorkers, 0, "2", ""), retryTestPod("f2", retryTestWorkers, 0, "2", "b"),
					retryTestPod("pinned", retryTestWorkers, 1, "3", "a"),
				}, occupants)
			},
			wantNodes: map[string]string{"f1": node(1), "f2": node(1), "pinned": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {1, succeeded}},
			wantSteps: 2,
		},
		{
			// The job is ready with the second SubGroup and one pod of the
			// first, and is searched once more for the pod that is left.
			name: "the same job when it needs two of its three pods",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("8", []int{4, 4}, map[int]string{0: "a", 1: "b"})
				return retryTestFixture(tree, retryTestJob(2, workers(2)), []*v1.Pod{
					retryTestPod("f1", retryTestWorkers, 0, "2", ""), retryTestPod("f2", retryTestWorkers, 0, "2", "b"),
					retryTestPod("pinned", retryTestWorkers, 1, "3", "a"),
				}, occupants)
			},
			wantNodes: map[string]string{"f1": node(1), "f2": node(1), "pinned": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {1, succeeded}},
			wantSteps: 2,
		},
		{
			name: "a SubGroup that is blocked again moves before the others",
			fixture: func() searchFixture {
				return poolMoveFixture([3]int{searchTestRackTier, searchTestRackTier, searchTestRackTier})
			},
			wantNodes: map[string]string{"w": node(2), "x": node(1), "y": node(0)},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, rack(2): {0, capacityShort}, zone: {3, succeeded},
			},
			wantSteps: 3,
		},
		{
			// x needs a rack, w and y may use the zone. In the second retry x
			// goes before y for its narrower limit; y, blocked again, moves
			// before x.
			name: "also before one with a narrower tier limit",
			fixture: func() searchFixture {
				return poolMoveFixture([3]int{searchTestZoneTier, searchTestRackTier, searchTestZoneTier})
			},
			wantNodes: map[string]string{"w": node(2), "x": node(1), "y": node(0)},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, rack(2): {0, capacityShort}, zone: {3, succeeded},
			},
			wantSteps: 3,
		},
		{
			// A region of two zones; the nodes have room for two pods in the
			// first rack of the first zone and for one pod in its second rack
			// and in the three racks of the second zone. The SubGroups have
			// two pods and need the region, a zone and a rack. They are
			// handled in that order: the first takes the rack with room for
			// two, the second the second zone, and the third is blocked. With
			// the third first, the first takes the second zone and the second
			// is blocked. Then the third, with the narrower limit, stays
			// before the second, which was blocked last: it takes its rack,
			// the second the second zone, and the first the two nodes that
			// are left, one in each zone.
			name: "a SubGroup that needs a rack goes before one that needs a zone and was blocked after it",
			fixture: func() searchFixture {
				tree := newRackTree([]int{2, 3}, 1, api.BuildResourceList("2", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
				tree.addRegion()
				occupants := searchTestOccupants(0, 1, []int{1})
				for rack := 0; rack < 3; rack++ {
					occupants = append(occupants, searchTestOccupants(1, rack, []int{1})...)
				}
				var policies []schedulingv1beta1.SubGroupPolicySpec
				var pods []*v1.Pod
				for group, tier := range []int{searchTestRegionTier, searchTestZoneTier, searchTestRackTier} {
					policy := fmt.Sprintf("tier-%d", tier)
					policies = append(policies, retryTestPolicy(policy, tier, 2, 1))
					pods = append(pods, retryTestPod(policy+"-0", policy, group, "1", ""), retryTestPod(policy+"-1", policy, group, "1", ""))
				}
				return retryTestFixture(tree, retryTestJob(6, policies...), pods, occupants)
			},
			wantTasks: 6,
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, zone: {0, capacityShort}, rackTreeZone(1): {0, capacityShort}, searchTestRegion: {2, succeeded},
			},
			wantSteps: 3,
		},
		{
			// A rack has not the room for the job. In the zone, every retry
			// has one more of the narrow SubGroups blocked. They are of one
			// kind: one of them is promoted, then two, then all four.
			name:      "four SubGroups of a kind are promoted in three steps",
			fixture:   func() searchFixture { return growthFixture(4) },
			wantTasks: 10,
			wantEnds:  inEveryRack(4, orderRetryEnd{0, capacityShort}, map[string]orderRetryEnd{zone: {3, succeeded}}),
			wantSteps: 4,
			wantKinds: 2,
		},
		{
			// One, two, four and eight of them are promoted.
			name:      "eight SubGroups of a kind are promoted in four steps",
			fixture:   func() searchFixture { return growthFixture(8) },
			wantTasks: 18,
			wantEnds:  inEveryRack(8, orderRetryEnd{0, capacityShort}, map[string]orderRetryEnd{zone: {4, succeeded}}),
			wantSteps: 5,
			wantKinds: 2,
		},
		{
			// The first rack has 2 of 8 CPUs free and is of pool a, the
			// second one 3 of 4 and is of pool b. The first SubGroup has two
			// pods of 1 CPU and is placed with one; b and c request 2 CPUs
			// and select the pools b and a. The first SubGroup takes the first
			// rack, which is the fuller one with both its pods, and c has no
			// room. With c first, the first SubGroup is placed with one pod in
			// the second rack, where b follows it: its second pod is handled
			// after b, and is left without room.
			name: "a SubGroup with a pod more than it is placed with",
			fixture: func() searchFixture {
				tree := newRackTree([]int{2}, 1, nil)
				var occupants []*v1.Pod
				for rack, cpus := range [][2]int{{8, 6}, {4, 1}} {
					resources := api.BuildResourceList(strconv.Itoa(cpus[0]), "64Gi", api.ScalarResource{Name: "pods", Value: "110"})
					tree.nodes[rack].Status.Allocatable, tree.nodes[rack].Status.Capacity = resources, resources
					occupants = append(occupants, searchTestOccupants(0, rack, []int{cpus[1]})...)
				}
				tree.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
				tree.labelRack(0, 1, map[string]string{retryTestPoolLabel: "b"})
				return retryTestFixture(tree, retryTestJob(3, workers(3)), []*v1.Pod{
					retryTestPod("a1", retryTestWorkers, 0, "1", ""), retryTestPod("a2", retryTestWorkers, 0, "1", ""),
					retryTestPod("b", retryTestWorkers, 1, "2", "b"), retryTestPod("c", retryTestWorkers, 2, "2", "a"),
				}, occupants)
			},
			wantNodes: map[string]string{"a1": node(1), "b": node(1), "c": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {1, succeeded}},
			wantSteps: 3,
		},
		{
			// The first SubGroup has pods of 1 and of 3 CPUs and is placed
			// with one of them; the pod of the second one, of 1 CPU, selects
			// the first rack, which has 1 CPU free and is the fuller one. The
			// second rack has 2 CPUs free. The zone has not the 5 CPUs of all
			// pods. It has the 2 CPUs of the pods the job needs: the smaller
			// pod of the first SubGroup and the pod of the second.
			name: "a zone with room for the pods the job needs and not for all its pods",
			fixture: func() searchFixture {
				tree := newRackTree([]int{2}, 1, nil)
				var occupants []*v1.Pod
				for rack, cpus := range [][2]int{{8, 7}, {4, 2}} {
					resources := api.BuildResourceList(strconv.Itoa(cpus[0]), "64Gi", api.ScalarResource{Name: "pods", Value: "110"})
					tree.nodes[rack].Status.Allocatable, tree.nodes[rack].Status.Capacity = resources, resources
					occupants = append(occupants, searchTestOccupants(0, rack, []int{cpus[1]})...)
				}
				tree.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
				return retryTestFixture(tree, retryTestJob(2, workers(2)), []*v1.Pod{
					retryTestPod("a1", retryTestWorkers, 0, "1", ""), retryTestPod("a2", retryTestWorkers, 0, "3", ""),
					retryTestPod("b", retryTestWorkers, 1, "1", "a"),
				}, occupants)
			},
			wantNodes: map[string]string{"a1": node(1), "b": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {1, frontUnplaced}, zone: {1, succeeded}},
			wantSteps: 2,
		},
		{
			// The first rack has 2 CPUs free and is the only one of pool a.
			// The job needs two of its three SubGroups and both are placed in
			// the first rack; the pod that may use any node is placed when the
			// job is searched again.
			name: "a job that needs two of its three SubGroups",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{2, 0}, map[int]string{0: "a"})
				return retryTestFixture(tree, retryTestJob(2, workers(2)), []*v1.Pod{
					retryTestPod("flexible", retryTestWorkers, 0, "2", ""),
					retryTestPod("pinned1", retryTestWorkers, 1, "1", "a"), retryTestPod("pinned2", retryTestWorkers, 2, "1", "a"),
				}, occupants)
			},
			wantNodes: map[string]string{"flexible": node(1), "pinned1": node(0), "pinned2": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {1, succeeded}},
			wantSteps: 3,
			wantKinds: 2,
		},
		{
			// Two SubGroups need 2 CPUs each in the first rack, which has 2.
			// They are of one kind. With both first, the second of them is
			// blocked again behind the first: putting it before the other
			// leads to the same, and the retry ends.
			name:    "a job that fits nowhere",
			fixture: nowhereFixture,
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {1, promotedBlocked}, cluster: {0, sameNodes},
			},
			wantSteps: 3,
			wantKinds: 2,
		},
		{
			// The pod that may use any node runs already. The two SubGroups
			// that are left are of one kind: every order of them is the order
			// of the search, and no trial is made.
			name: "a job that fits nowhere and runs in part",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{2, 0}, map[int]string{0: "a"})
				running := retryTestPod("flexible", retryTestWorkers, 0, "2", "")
				running.Spec.NodeName, running.Status.Phase = node(1), v1.PodRunning
				return retryTestFixture(tree, retryTestJob(3, workers(3)), []*v1.Pod{
					running, retryTestPod("pinned1", retryTestWorkers, 1, "2", "a"), retryTestPod("pinned2", retryTestWorkers, 2, "2", "a"),
				}, occupants)
			},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, zone: {0, promotedBlocked}, cluster: {0, sameNodes}},
			wantSteps: 2,
			wantKinds: 1,
		},
		{
			// The first SubGroup runs with the one pod it is placed with, in
			// a fourth rack that is full, and has a pod left. The job does not
			// need that pod, so the SubGroups it still needs are handled
			// first: b, which may use any rack, takes the first one; c, which
			// selects it, is blocked; d takes the second rack, which it
			// selects; the pod that is left is blocked. With c first, the pod
			// that is left is blocked again, b takes the second rack and d is
			// blocked. The SubGroup with the pod that is left then moves to
			// the front, where it has no room although nothing else is placed.
			// The trial goes on, as the job is ready without that pod, and d,
			// c and b take a rack each.
			name: "a SubGroup that runs has a pod left without room, in a job that needs every SubGroup",
			fixture: func() searchFixture {
				tree := newRackTree([]int{4}, 1, nil)
				var occupants []*v1.Pod
				for rack, cpus := range [][2]int{{8, 6}, {10, 7}, {6, 3}, {4, 2}} {
					resources := api.BuildResourceList(strconv.Itoa(cpus[0]), "64Gi", api.ScalarResource{Name: "pods", Value: "110"})
					tree.nodes[rack].Status.Allocatable, tree.nodes[rack].Status.Capacity = resources, resources
					occupants = append(occupants, searchTestOccupants(0, rack, []int{cpus[1]})...)
				}
				tree.labelRack(0, 0, map[string]string{"pool-c": "true"})
				tree.labelRack(0, 1, map[string]string{"pool-d": "true"})
				running := retryTestPod("a1", retryTestWorkers, 0, "2", "")
				running.Spec.NodeName, running.Status.Phase = node(3), v1.PodRunning
				c, d := retryTestPod("c", retryTestWorkers, 2, "2", ""), retryTestPod("d", retryTestWorkers, 3, "2", "")
				c.Spec.NodeSelector, d.Spec.NodeSelector = map[string]string{"pool-c": "true"}, map[string]string{"pool-d": "true"}
				return retryTestFixture(tree, retryTestJob(4, workers(4)), []*v1.Pod{
					running, retryTestPod("a2", retryTestWorkers, 0, "2", ""), retryTestPod("b", retryTestWorkers, 1, "2", ""), c, d,
				}, occupants)
			},
			wantNodes: map[string]string{"b": node(2), "c": node(0), "d": node(1)},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {2, stepBound}, rack(1): {2, stepBound}, rack(2): {1, nothingBlocked}, zone: {2, succeeded},
			},
			wantSteps: 4,
		},
		{
			// x needs 3 CPUs in the first rack, which has 2. The job is ready
			// with two of its three pods, and needs every SubGroup of its
			// policy: it is not tried further once x, handled first, has no
			// room.
			name: "a SubGroup that fits nowhere, in a job that needs every SubGroup",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{2, 0}, map[int]string{0: "a", 1: "b"})
				return retryTestFixture(tree, retryTestJob(2, workers(3)), []*v1.Pod{
					retryTestPod("y", retryTestWorkers, 0, "1", ""), retryTestPod("z", retryTestWorkers, 1, "1", ""),
					retryTestPod("x", retryTestWorkers, 2, "3", "a"),
				}, occupants)
			},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {1, frontUnplaced}, cluster: {0, sameNodes},
			},
			wantSteps: 3,
			wantKinds: 2,
		},
		{
			// The job needs x and two of the three SubGroups of the other
			// policy. x needs 3 CPUs in the first rack, which has 2; u needs 1
			// CPU there. x is handled first and has no room, y and z take the
			// first rack and u is blocked. With u and x first, x is left out,
			// the others are placed, and the job is still not ready: no
			// SubGroup was blocked.
			name: "a SubGroup that fits nowhere, in a job that does not need every SubGroup",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{2, 0}, map[int]string{0: "a", 1: "b"})
				podGroup := retryTestJob(3, retryTestPolicy("needed", searchTestRackTier, 1, 1), workers(2))
				return retryTestFixture(tree, podGroup, []*v1.Pod{
					retryTestPod("x", "needed", 0, "3", "a"), retryTestPod("y", retryTestWorkers, 1, "1", ""),
					retryTestPod("z", retryTestWorkers, 2, "1", ""), retryTestPod("u", retryTestWorkers, 3, "1", "a"),
				}, occupants)
			},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {4, stepBound}, rack(1): {1, nothingBlocked}, zone: {2, nothingBlocked}, cluster: {2, nothingBlocked},
			},
			wantSteps: 4,
			wantKinds: 3,
		},
		{
			// A pod of the first SubGroup selects a pool without nodes. The
			// SubGroup is placed with its other pod and blocked with this one.
			// It is the first of the order already.
			name: "a SubGroup that is blocked for its second pod and is handled first",
			fixture: func() searchFixture {
				tree, _ := retryTestTree("4", []int{0}, nil)
				return retryTestFixture(tree, retryTestJob(3, workers(2)), []*v1.Pod{
					retryTestPod("a1", retryTestWorkers, 0, "1", ""), retryTestPod("a2", retryTestWorkers, 0, "1", "none"),
					retryTestPod("b", retryTestWorkers, 1, "1", ""),
				})
			},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, promotedBlocked}, zone: {0, sameNodes}, cluster: {0, sameNodes}},
			wantSteps: 2,
		},
		{
			name: "a SubGroup that is blocked for its second pod, and again when it is handled first",
			fixture: func() searchFixture {
				tree, _ := retryTestTree("4", []int{0}, nil)
				return retryTestFixture(tree, retryTestJob(3, workers(2)), []*v1.Pod{
					retryTestPod("b", retryTestWorkers, 0, "1", ""),
					retryTestPod("a1", retryTestWorkers, 1, "1", ""), retryTestPod("a2", retryTestWorkers, 1, "1", "none"),
				})
			},
			wantEnds:  map[string]orderRetryEnd{rack(0): {1, promotedBlocked}, zone: {0, sameNodes}, cluster: {0, sameNodes}},
			wantSteps: 2,
		},
		{
			// The SubGroups are of one kind, so every order of them is the
			// order of the search: no trial is made, and the plugins see
			// what they see without the retry. One, two and all three of
			// them are promoted before the one that is blocked is blocked
			// again.
			name:      "three SubGroups of a kind in a zone with room for two",
			fixture:   func() searchFixture { return oneRackShortFixture(3) },
			wantEnds:  inEveryRack(2, orderRetryEnd{0, capacityShort}, map[string]orderRetryEnd{zone: {0, promotedBlocked}, cluster: {0, sameNodes}}),
			wantSteps: 3,
			wantKinds: 1,
		},
		{
			// One, two, four, eight and all twelve are promoted.
			name:      "twelve SubGroups of a kind in a zone with room for eleven",
			fixture:   func() searchFixture { return oneRackShortFixture(12) },
			wantEnds:  inEveryRack(11, orderRetryEnd{0, capacityShort}, map[string]orderRetryEnd{zone: {0, promotedBlocked}, cluster: {0, sameNodes}}),
			wantSteps: 5,
			wantKinds: 1,
		},
		{
			// One rack of one node with 2 CPUs free. The job needs two pods
			// and a SubGroup of each policy. high has three pods of 1 CPU and
			// is placed with one; its pods have the higher priority, so the
			// search handles it again for its second pod before low: it
			// places two pods of high, and neither the third nor low has
			// room. That is not how a trial in the order with high first
			// handles them, which leaves the other pods of high for the end:
			// that order is tried, and low is placed after the first pod of
			// high.
			name: "a SubGroup whose other pods the search places before the next SubGroup",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{2}, nil)
				var pods []*v1.Pod
				for i := 0; i < 3; i++ {
					pod := retryTestPod(fmt.Sprintf("high-%d", i), "high", 0, "1", "")
					pod.Spec.Priority = ptr.To(int32(100))
					pods = append(pods, pod)
				}
				pods = append(pods, retryTestPod("low", "low", 1, "1", ""))
				fixture := retryTestFixture(tree, retryTestJob(2,
					retryTestPolicy("high", searchTestRackTier, 1, 1), retryTestPolicy("low", searchTestRackTier, 1, 1)), pods, occupants)
				fixture.tiers = searchTestTiers()
				fixture.tiers[0].Plugins = append([]conf.PluginOption{{Name: priority.PluginName, EnabledSubJobOrder: ptr.To(true)}},
					fixture.tiers[0].Plugins...)
				fixture.plugins = map[string]framework.PluginBuilder{priority.PluginName: priority.New}
				return fixture
			},
			wantNodes: map[string]string{"high-0": node(0), "low": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {1, succeeded}},
			wantSteps: 2,
		},
		{
			// The job must fit a zone. The first zone has the rack y selects,
			// with 1 CPU free, and a rack that is full; the second zone has an
			// empty rack. The pods fit only across the zones, which the job
			// may not use: it is tried again in the rack of the second zone,
			// and not in the cluster. The first rack and the first zone have
			// not the room for both pods, and the second zone has the nodes
			// of its rack.
			name: "a job that must fit a zone and fits only across two",
			fixture: func() searchFixture {
				tree := newRackTree([]int{2, 1}, 1, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
				tree.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
				podGroup := retryTestJob(2, workers(2))
				podGroup.Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{
					Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(searchTestZoneTier),
				}
				return retryTestFixture(tree, podGroup,
					[]*v1.Pod{retryTestPod("x", retryTestWorkers, 0, "1", ""), retryTestPod("y", retryTestWorkers, 1, "1", "a")},
					searchTestOccupants(0, 0, []int{3}), searchTestOccupants(0, 1, []int{4}))
			},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rackTreeRack(1, 0): {1, frontUnplaced}, zone: {0, capacityShort}, rackTreeZone(1): {0, sameNodes},
			},
			wantSteps: 2,
		},
		{
			// The first pod of the first SubGroup takes the first rack, which
			// is the fullest by its CPUs, and its second pod has no device
			// there. No order changes which rack the first pod of a SubGroup
			// takes: the job is placed nowhere, although it fits. No rack has
			// the devices for the four pods.
			name:    "SubGroups that are placed with fewer pods than they have, in racks that hold them",
			fixture: fewerPodsFixture,
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, rack(2): {0, capacityShort}, zone: {0, promotedBlocked}, cluster: {0, sameNodes},
			},
			wantSteps: 2,
			wantKinds: 1,
		},
		{
			// The search places w in the first rack and x where it was
			// nominated, and y is blocked. With y first, w takes the second
			// rack: x cannot use its nomination, which a trial drops, and is
			// blocked. The next order starts from the nomination again: x is
			// placed where it was nominated, y in the first rack and w in the
			// third. Without the nomination x would take the first rack, and
			// the job would need another order.
			name:      "a SubGroup whose nominated node another SubGroup takes in an order that is given up",
			fixture:   nominatedPoolMoveFixture,
			wantNodes: map[string]string{"w": node(2), "x-0": node(1), "x-1": node(1), "y": node(0)},
			wantEnds:  map[string]orderRetryEnd{zone: {2, succeeded}},
			wantSteps: 3,
		},
		{
			// Three racks with room for one pod of 2 CPUs each; a pod that
			// may choose takes the first, then the third, then the second.
			// The job needs the three SubGroups of one policy: n1 and n3 may
			// use any rack, n2 selects the first. It does not need the
			// SubGroup of the other policy, o, which selects the third rack.
			// The search places n1 in the first rack and n3 in the third: n2
			// and o are blocked. The order does not tell which SubGroups the
			// job needs: o goes first with n2 and takes the third rack, so n3
			// is blocked, and then n2 again, before the job is placed without
			// o.
			name: "a SubGroup the job does not need goes first with one it needs",
			fixture: func() searchFixture {
				tree := newRackTree([]int{3}, 1, nil)
				var occupants []*v1.Pod
				for rack, cpus := range [][2]int{{8, 6}, {6, 3}, {10, 7}} {
					resources := api.BuildResourceList(strconv.Itoa(cpus[0]), "64Gi", api.ScalarResource{Name: "pods", Value: "110"})
					tree.nodes[rack].Status.Allocatable, tree.nodes[rack].Status.Capacity = resources, resources
					occupants = append(occupants, searchTestOccupants(0, rack, []int{cpus[1]})...)
				}
				tree.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
				tree.labelRack(0, 2, map[string]string{retryTestPoolLabel: "c"})
				podGroup := retryTestJob(3, retryTestPolicy("needed", searchTestRackTier, 1, 3), retryTestPolicy("optional", searchTestRackTier, 1, 0))
				return retryTestFixture(tree, podGroup, []*v1.Pod{
					retryTestPod("n1", "needed", 0, "2", ""), retryTestPod("n2", "needed", 1, "2", "a"), retryTestPod("n3", "needed", 2, "2", ""),
					retryTestPod("o", "optional", 3, "2", "c"),
				}, occupants).withMinResources(6, 3)
			},
			wantNodes: map[string]string{"n1": node(1), "n2": node(0), "n3": node(2)},
			wantEnds:  map[string]orderRetryEnd{zone: {3, succeeded}},
			wantSteps: 4,
			wantKinds: 3,
		},
		{
			// The job of contentionFixture with a pod outside its policy,
			// which is handled after the SubGroups, and needs its three pods,
			// for which the first rack has not the room.
			name: "a pod outside the SubGroup policy, in a job that needs every pod",
			fixture: func() searchFixture {
				fixture := contentionFixture(2)
				fixture.podGroups[0].Spec.MinMember = 3
				fixture.pods = append(fixture.pods, searchTestTask("loose", "1", "loose", nil, nil))
				return fixture
			},
			wantNodes: map[string]string{"x": node(1), "y": node(0), "loose": node(1)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, rack(1): {1, frontUnplaced}, zone: {1, succeeded}},
			wantSteps: 3,
		},
		{
			// The job is ready without that pod: where y, handled first,
			// has no node, the trial goes on, and the job is placed with x
			// and y and searched once more for the pod that is left.
			name: "a pod outside the SubGroup policy, in a job that needs its SubGroups only",
			fixture: func() searchFixture {
				fixture := contentionFixture(2)
				fixture.pods = append(fixture.pods, searchTestTask("loose", "1", "loose", nil, nil))
				return fixture
			},
			wantNodes: map[string]string{"x": node(1), "y": node(0), "loose": node(1)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {2, stepBound}, rack(1): {1, nothingBlocked}, zone: {1, succeeded}},
			wantSteps: 3,
		},
		{
			// The second rack is the only one with room for x, and a plugin
			// keeps the job off its node.
			name:      "a job that is kept off the node it would need",
			fixture:   func() searchFixture { return contentionFixture(2).withNodeRule(node(1)) },
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, zone: {0, sameNodes}, cluster: {0, sameNodes}},
			wantSteps: 2,
		},
		{
			name:      "a job whose queue cannot use the node it would need",
			fixture:   func() searchFixture { return contentionFixture(2).withQueueNodeGroup(node(1)) },
			wantEnds:  map[string]orderRetryEnd{rack(0): {0, capacityShort}, zone: {0, sameNodes}, cluster: {0, sameNodes}},
			wantSteps: 2,
		},
		{
			// The first rack has 2 CPUs free for the four pods of the job,
			// of which two are placed in the second rack: the free resources
			// of the rack do not tell that the job does not fit.
			name:    "a SubGroup that is nominated to another rack, in a job without network topology",
			fixture: nominatedOutsideFixture,
			wantNodes: map[string]string{
				"n-0": rackTreeNode(0, 1, 0), "n-1": rackTreeNode(0, 1, 0), "x": rackTreeNode(0, 0, 1), "y": rackTreeNode(0, 0, 0),
			},
			wantEnds:  map[string]orderRetryEnd{rack(0): {1, succeeded}},
			wantSteps: 3,
		},
		{
			// One node with 4 CPUs free. The job needs two pods of each of
			// its two tasks. SubGroup a has four pods, SubGroup b two, and
			// each is placed with one. Once both are placed, the worksheet
			// hands a out again and again, as it is the first of the two:
			// the search places three pods of a and one of b. A trial in the
			// order with a first hands them out in turn, and places two of
			// each. The trial of the search does not count as that trial.
			name: "a SubGroup whose other pods the search places before the other pods of the next SubGroup",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{0}, nil)
				var pods []*v1.Pod
				for i := 0; i < 4; i++ {
					pods = append(pods, retryTestPod(fmt.Sprintf("a-%d", i), "a", 0, "1", ""))
				}
				pods = append(pods, retryTestPod("b-0", "b", 1, "1", ""), retryTestPod("b-1", "b", 1, "1", ""))
				podGroup := retryTestJob(4, retryTestPolicy("a", searchTestRackTier, 1, 1), retryTestPolicy("b", searchTestRackTier, 1, 1))
				podGroup.Spec.MinTaskMember = map[string]int32{"a": 2, "b": 2}
				return retryTestFixture(tree, podGroup, pods, occupants)
			},
			wantNodes: map[string]string{"a-0": node(0), "a-1": node(0), "b-0": node(0), "b-1": node(0)},
			wantEnds:  map[string]orderRetryEnd{rack(0): {1, succeeded}},
			wantSteps: 2,
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")
				without := &searchCallbacks{}
				ssn, closeSession := tt.fixture().run(without, search.keys...)
				require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]), "the search places the job nowhere")
				resultWithout, stateWithout := describeSearchResult(ssn), describeSearchState(ssn)
				closeSession()
				trialsWithout := map[string]int{}
				for _, match := range jobTrialLine.FindAllStringSubmatch(logs.take(), -1) {
					trialsWithout[match[1]]++
				}

				countsBefore, trialsBefore := orderRetryCounts(t)
				callbacks := &searchCallbacks{}
				ssn = tt.fixture().execute(t, callbacks, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)
				report := readOrderRetryReport(t, logs.take())
				job := ssn.Jobs[searchTestJobID()]

				wantNodes := map[string]string{}
				for name, node := range tt.wantNodes {
					wantNodes[searchTestJob+"-"+name] = node
				}
				placed := placedNodes(job)
				switch {
				case tt.wantTasks > 0:
					assert.Len(t, placed, tt.wantTasks)
				default:
					assert.Equal(t, wantNodes, placed)
				}
				assert.Equal(t, len(placed) > 0, ssn.JobReady(job))
				assert.Len(t, job.TaskStatusIndex[api.Binding], len(placed), "the pods that are placed are bound")
				// The trial that is kept is not discarded and replayed.
				assert.Equal(t, int64(len(placed)), callbacks.counts().allocates-callbacks.counts().deallocates)
				if len(placed) == 0 {
					// The job reports what it reports without the retry, and
					// the trials of the retry left nothing behind.
					assert.Equal(t, resultWithout, describeSearchResult(ssn))
					assert.Equal(t, stateWithout, describeSearchState(ssn))
				}
				if len(placed) > 0 {
					// A pod that is left over does not report the node of a
					// trial that was given up.
					for _, task := range job.TaskStatusIndex[api.Pending] {
						reason, message, _ := job.TaskSchedulingReason(task.UID)
						assert.Equal(t, api.PodReasonUnschedulable, reason, "%s: %s", task.Name, message)
					}
				}
				// A SubGroup without a pod on a node is not recorded in a
				// HyperNode by a trial that was given up.
				for _, subJob := range job.SubJobs {
					if len(subJob.TaskStatusIndex[api.Binding])+len(subJob.TaskStatusIndex[api.Running]) == 0 {
						assert.Empty(t, subJob.AllocatedHyperNode, "HyperNode of %s", subJob.UID)
					}
				}

				assert.Equal(t, tt.wantEnds, report.ends)
				wantCounts, wantTrials := countsBefore, map[string]int{}
				wantRetries := trialsBefore
				for candidate, end := range tt.wantEnds {
					wantCounts[end.end]++
					wantRetries += float64(end.retries)
					assert.Equal(t, tt.wantSteps, report.maxSteps[candidate], "steps in %s", candidate)
					assert.LessOrEqual(t, end.retries, tt.wantSteps, "retries in %s", candidate)
				}
				wantKinds := tt.wantSteps
				if tt.wantKinds > 0 {
					wantKinds = tt.wantKinds
				}
				assert.Equal(t, []int{wantKinds}, sets.List(report.kinds))
				if wantRetries == trialsBefore {
					// Without a trial of the retry the plugins see what they
					// see without it.
					assert.Equal(t, without.counts(), callbacks.counts())
				}
				counts, retries := orderRetryCounts(t)
				assert.Equal(t, wantCounts, counts)
				assert.Equal(t, wantRetries, retries, "trials that the retry made")
				// As many trials of the job began in a HyperNode as the search
				// makes there and the retry reports.
				for candidate, trials := range trialsWithout {
					wantTrials[candidate] = trials + tt.wantEnds[candidate].retries
				}
				assert.Equal(t, wantTrials, report.trials)
			})
		}
	}
}

// The order of the next trial in a candidate follows from the subJobs that the
// trials before it blocked. The rows give, for a zone as the candidate unless
// they name a rack, the subJobs in the order of the worksheet, each needing a
// rack, needing a zone or free to use the candidate, and the subJobs that one
// trial after the other blocks, beginning with the trial of the search: after
// each, the subJobs that go first in the next trial, or how the retry ends.
//
// SubJobs of one kind are taken to change places without changing what an
// order leads to. The rows that name kinds show what follows: the promoted subJobs of a
// kind double when another one of the kind is blocked; an order that differs
// from one that was tried only in which subJobs of a kind come first is not
// tried, and the step is made with the subJobs in the places of those that
// trial blocked; a promoted subJob that is blocked again ends the retry when
// only subJobs of its kind go before it; and the retry makes as many steps at
// most as it takes to promote every subJob, 1 + ceil(log2(m)) for a kind of m.
func TestAllocateOrderRetryNextOrder(t *testing.T) {
	const (
		promotedBlocked = metrics.SubJobOrderRetryPromotedBlocked
		nothingBlocked  = metrics.SubJobOrderRetryNothingBlocked
		stepBound       = metrics.SubJobOrderRetryStepBound
	)
	type subJobs = []api.SubJobID
	type trial struct {
		blocked   subJobs
		wantFirst subJobs
		wantEnd   string
	}
	tests := []struct {
		name string
		// queue are the subJobs in the order of the worksheet, inRack those
		// of them that need a rack and inZone those that need a zone.
		// rackCandidate tells that the candidate is a rack. kinds are the
		// kinds of the subJobs that are not a kind of their own.
		queue         subJobs
		inRack        subJobs
		inZone        subJobs
		rackCandidate bool
		kinds         map[api.SubJobID]string
		trials        []trial
		// wantKinds and wantSteps are the number of kinds and the steps the
		// retry makes at most, where the row names kinds.
		wantKinds int
		wantSteps int
	}{
		{
			name:   "the subJobs that were blocked go first, in the order they were blocked",
			queue:  subJobs{"a", "b", "c", "d"},
			inRack: subJobs{"a", "b", "c", "d"},
			trials: []trial{{blocked: subJobs{"d", "b"}, wantFirst: subJobs{"d", "b"}}},
		},
		{
			name:   "then those with the narrower tier limit, and of two with the same limit the one that was blocked last",
			queue:  subJobs{"a", "b", "c", "d"},
			inRack: subJobs{"b", "d"},
			trials: []trial{
				{blocked: subJobs{"c"}, wantFirst: subJobs{"c"}},
				{blocked: subJobs{"a"}, wantFirst: subJobs{"a", "c"}},
				{blocked: subJobs{"b"}, wantFirst: subJobs{"b", "a", "c"}},
				{blocked: subJobs{"d"}, wantFirst: subJobs{"d", "b", "a", "c"}},
				// Four steps were made for four subJobs.
				{blocked: subJobs{"a"}, wantEnd: stepBound},
			},
		},
		{
			// In a rack, a needs the rack as b does: a, blocked last, goes
			// first.
			name:          "a subJob that needs a zone has the tier of a rack that is the candidate as its limit",
			queue:         subJobs{"c", "a", "b"},
			inRack:        subJobs{"b", "c"},
			inZone:        subJobs{"a"},
			rackCandidate: true,
			trials: []trial{
				{blocked: subJobs{"b"}, wantFirst: subJobs{"b"}},
				{blocked: subJobs{"a"}, wantFirst: subJobs{"a", "b"}},
			},
		},
		{
			name:   "a promoted subJob that is blocked again moves before one with a narrower tier limit",
			queue:  subJobs{"w", "x", "y"},
			inRack: subJobs{"x"},
			trials: []trial{
				{blocked: subJobs{"y"}, wantFirst: subJobs{"y"}},
				{blocked: subJobs{"x"}, wantFirst: subJobs{"x", "y"}},
				{blocked: subJobs{"y"}, wantFirst: subJobs{"y", "x"}},
			},
		},
		{
			name:   "a subJob that is blocked for the first time beside one that moves stays behind one with a narrower tier limit",
			queue:  subJobs{"n", "p", "m", "q"},
			inRack: subJobs{"p", "q"},
			trials: []trial{
				{blocked: subJobs{"m"}, wantFirst: subJobs{"m"}},
				{blocked: subJobs{"p"}, wantFirst: subJobs{"p", "m"}},
				{blocked: subJobs{"m", "n"}, wantFirst: subJobs{"m", "p", "n"}},
			},
		},
		{
			name:   "a promoted subJob that is blocked again and goes first already ends the retry",
			queue:  subJobs{"a", "b", "c"},
			inRack: subJobs{"a", "b", "c"},
			trials: []trial{
				{blocked: subJobs{"b"}, wantFirst: subJobs{"b"}},
				{blocked: subJobs{"b"}, wantEnd: promotedBlocked},
			},
		},
		{
			name:   "also when another subJob is blocked for the first time in that trial",
			queue:  subJobs{"a", "b", "c"},
			inRack: subJobs{"a", "b", "c"},
			trials: []trial{
				{blocked: subJobs{"b"}, wantFirst: subJobs{"b"}},
				{blocked: subJobs{"b", "c"}, wantEnd: promotedBlocked},
			},
		},
		{
			// b goes first already, c can move before it: both move, which
			// leaves the order as it is. The steps are made with what the
			// trial in that order blocked, until as many were made as the job
			// has subJobs.
			name:   "of two promoted subJobs that are blocked again one can move, into an order that was tried",
			queue:  subJobs{"a", "b", "c"},
			inRack: subJobs{"a", "b", "c"},
			trials: []trial{
				{blocked: subJobs{"b", "c"}, wantFirst: subJobs{"b", "c"}},
				{blocked: subJobs{"b", "c"}, wantEnd: stepBound},
			},
		},
		{
			// With a first, the order is that of the worksheet, which the
			// search tried: it blocked b, which then moves before a, into the
			// order of the last trial.
			name:   "the order of the search is not tried again",
			queue:  subJobs{"a", "b"},
			inRack: subJobs{"a", "b"},
			trials: []trial{
				{blocked: subJobs{"b"}, wantFirst: subJobs{"b"}},
				{blocked: subJobs{"a"}, wantEnd: stepBound},
			},
		},
		{
			name:   "a trial that blocked no subJob ends the retry",
			queue:  subJobs{"a", "b", "c"},
			inRack: subJobs{"a", "b", "c"},
			trials: []trial{
				{blocked: subJobs{"c"}, wantFirst: subJobs{"c"}},
				{wantEnd: nothingBlocked},
			},
		},
		{
			// One, two, four and eight of the eight subJobs of the kind are
			// promoted. Those that join with their kind come from the back of
			// the queue and follow the one that was blocked, in the order of
			// the queue. The fifth step, for w, leads to the order of the
			// fourth trial, and w cannot move further.
			name:   "the promoted subJobs of a kind double when another one of the kind is blocked",
			queue:  subJobs{"w", "n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8"},
			inRack: subJobs{"n1", "n2", "n3", "n4", "n5", "n6", "n7", "n8"},
			kinds: map[api.SubJobID]string{
				"n1": "n", "n2": "n", "n3": "n", "n4": "n", "n5": "n", "n6": "n", "n7": "n", "n8": "n",
			},
			trials: []trial{
				{blocked: subJobs{"n8"}, wantFirst: subJobs{"n8"}},
				{blocked: subJobs{"n7"}, wantFirst: subJobs{"n7", "n8"}},
				{blocked: subJobs{"n6"}, wantFirst: subJobs{"n6", "n5", "n7", "n8"}},
				{blocked: subJobs{"n4"}, wantFirst: subJobs{"n4", "n1", "n2", "n3", "n6", "n5", "n7", "n8"}},
				{blocked: subJobs{"w"}, wantEnd: stepBound},
			},
			wantKinds: 2,
			wantSteps: 5,
		},
		{
			// b4 is the only promoted subJob of its kind and stays so while
			// those of the other kind become two.
			name:   "a kind of which no other subJob is blocked does not double",
			queue:  subJobs{"a1", "a2", "a3", "a4", "b1", "b2", "b3", "b4"},
			inRack: subJobs{"a1", "a2", "a3", "a4", "b1", "b2", "b3", "b4"},
			kinds: map[api.SubJobID]string{
				"a1": "a", "a2": "a", "a3": "a", "a4": "a", "b1": "b", "b2": "b", "b3": "b", "b4": "b",
			},
			trials: []trial{
				{blocked: subJobs{"b4"}, wantFirst: subJobs{"b4"}},
				{blocked: subJobs{"a4"}, wantFirst: subJobs{"a4", "b4"}},
				{blocked: subJobs{"a3"}, wantFirst: subJobs{"a3", "a4", "b4"}},
			},
			wantKinds: 2,
			wantSteps: 6,
		},
		{
			// With a2 first the order is, by its kinds, that of the search,
			// which blocked the second subJob: a1 now. With a1 first as well
			// it is that order again, and a2, which only a1 goes before, is
			// blocked again.
			name:   "an order that differs from the order of the search only within a kind is not tried",
			queue:  subJobs{"a1", "a2", "b"},
			inRack: subJobs{"a1", "a2", "b"},
			kinds:  map[api.SubJobID]string{"a1": "a", "a2": "a"},
			trials: []trial{
				{blocked: subJobs{"a2"}, wantEnd: promotedBlocked},
			},
			wantKinds: 2,
			wantSteps: 3,
		},
		{
			name:   "no order is tried for subJobs that are all of one kind",
			queue:  subJobs{"a1", "a2", "a3", "a4", "a5"},
			inRack: subJobs{"a1", "a2", "a3", "a4", "a5"},
			kinds:  map[api.SubJobID]string{"a1": "a", "a2": "a", "a3": "a", "a4": "a", "a5": "a"},
			trials: []trial{
				{blocked: subJobs{"a5"}, wantEnd: promotedBlocked},
			},
			wantKinds: 1,
			wantSteps: 4,
		},
		{
			// a2 is blocked again behind a1 only, which is of its kind:
			// moving it before a1 changes nothing.
			name:   "a promoted subJob that is blocked again behind subJobs of its kind only ends the retry",
			queue:  subJobs{"a1", "a2", "b", "c"},
			inRack: subJobs{"a1", "a2", "b", "c"},
			kinds:  map[api.SubJobID]string{"a1": "a", "a2": "a"},
			trials: []trial{
				{blocked: subJobs{"c"}, wantFirst: subJobs{"c"}},
				{blocked: subJobs{"a2"}, wantFirst: subJobs{"a2", "c"}},
				{blocked: subJobs{"a1"}, wantFirst: subJobs{"a1", "a2", "c"}},
				{blocked: subJobs{"a2"}, wantEnd: promotedBlocked},
			},
			wantKinds: 3,
			wantSteps: 4,
		},
		{
			// c is blocked again behind a1 and a2, which are of another
			// kind, and moves before them: by its kinds that is the order of
			// the first retry, which blocked the third subJob, now a2. a2
			// could move before c, and the four steps are made.
			name:   "a promoted subJob that is blocked again behind a subJob of another kind moves",
			queue:  subJobs{"a1", "a2", "b", "c"},
			inRack: subJobs{"a1", "a2", "b", "c"},
			kinds:  map[api.SubJobID]string{"a1": "a", "a2": "a"},
			trials: []trial{
				{blocked: subJobs{"c"}, wantFirst: subJobs{"c"}},
				{blocked: subJobs{"a2"}, wantFirst: subJobs{"a2", "c"}},
				{blocked: subJobs{"a1"}, wantFirst: subJobs{"a1", "a2", "c"}},
				{blocked: subJobs{"c"}, wantEnd: stepBound},
			},
			wantKinds: 3,
			wantSteps: 4,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := make([]*api.SubJobInfo, 0, len(tt.queue))
			kinds := map[api.SubJobID]string{}
			for _, id := range tt.queue {
				kinds[id] = "subJob/" + string(id)
				if kind, found := tt.kinds[id]; found {
					kinds[id] = kind
				}
				subJob := &api.SubJobInfo{UID: id}
				for tier, needing := range map[int]subJobs{searchTestRackTier: tt.inRack, searchTestZoneTier: tt.inZone} {
					if slices.Contains(needing, id) {
						subJob.NetworkTopology = &scheduling.NetworkTopologySpec{
							Mode: scheduling.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(tier),
						}
					}
				}
				queue = append(queue, subJob)
			}
			candidate := topologyv1alpha1.HyperNodeSpec{Tier: searchTestZoneTier}
			if tt.rackCandidate {
				candidate.Tier = searchTestRackTier
			}
			promoted := newPromotedSubJobs(queue, kinds, api.NewHyperNodeInfo(&topologyv1alpha1.HyperNode{Spec: candidate}))
			if tt.kinds != nil {
				assert.Equal(t, tt.wantKinds, promoted.kinds(), "kinds")
				assert.Equal(t, tt.wantSteps, promoted.maxSteps, "steps at most")
			}

			// The trial of the search is made in the order of the worksheet.
			var first subJobs
			for i, trial := range tt.trials {
				promoted.remember(first, trial.blocked)
				var end string
				first, end = promoted.next(trial.blocked)

				assert.Equal(t, trial.wantFirst, first, "the subJobs that go first after trial %d", i)
				assert.Equal(t, trial.wantEnd, end, "the end after trial %d", i)
			}
		})
	}
}

// equalSubGroupsScenario is a job of the kind the retry is sure to place when
// it fits a candidate: every pod requests the same, every SubGroup has as many
// pods, the job needs all of them, and the SubGroups differ only in the tier
// they must fit: a rack, a zone, or none. The nodes have room for the pods as
// one placement that keeps to these tiers puts them, and for little else.
type equalSubGroupsScenario struct {
	racksInZone  []int
	nodesPerRack int
	// free is the number of pods a node has room for, by node.
	free map[string]int
	// tiers are the tiers of the SubGroups, in the order they are handled: a
	// tier above that of the zones stands for no tier at all.
	tiers []int
	// size is the number of pods of a SubGroup.
	size int
}

const equalSubGroupsNoTier = searchTestZoneTier + 1

// newEqualSubGroupsScenario draws a scenario of up to twelve nodes and six
// SubGroups.
func newEqualSubGroupsScenario(random *rand.Rand) equalSubGroupsScenario {
	scenario := equalSubGroupsScenario{nodesPerRack: 1 + random.Intn(2), size: 1 + random.Intn(2), free: map[string]int{}}
	for zone := 0; zone < 1+random.Intn(2); zone++ {
		scenario.racksInZone = append(scenario.racksInZone, 2+random.Intn(2))
	}
	nodesOf := func(zone, rack int) []string {
		nodes := make([]string, 0, scenario.nodesPerRack)
		for node := 0; node < scenario.nodesPerRack; node++ {
			nodes = append(nodes, rackTreeNode(zone, rack, node))
		}
		return nodes
	}
	for subGroup := 0; subGroup < 2+random.Intn(5); subGroup++ {
		tier := searchTestRackTier + random.Intn(3)
		scenario.tiers = append(scenario.tiers, tier)
		// The pods of the SubGroup are put on nodes of one rack, of one zone
		// or of the cluster, as its tier asks.
		zone := random.Intn(len(scenario.racksInZone))
		rack := random.Intn(scenario.racksInZone[zone])
		for pod := 0; pod < scenario.size; pod++ {
			switch tier {
			case searchTestZoneTier:
				rack = random.Intn(scenario.racksInZone[zone])
			case equalSubGroupsNoTier:
				zone = random.Intn(len(scenario.racksInZone))
				rack = random.Intn(scenario.racksInZone[zone])
			}
			nodes := nodesOf(zone, rack)
			scenario.free[nodes[random.Intn(len(nodes))]]++
		}
	}
	// Now and then a node has room for one pod more.
	for zone, racks := range scenario.racksInZone {
		for rack := 0; rack < racks; rack++ {
			for _, node := range nodesOf(zone, rack) {
				if random.Intn(6) == 0 {
					scenario.free[node]++
				}
			}
		}
	}
	return scenario
}

// equalSubGroupsNodeCPUs is the number of CPUs of the nodes of a scenario. A
// pod requests one, and no node has room for more pods than that.
const equalSubGroupsNodeCPUs = 16

// fixture returns the session of the scenario. With widestFirst, the SubGroups
// that may use more are handled before those that must fit a narrower tier,
// which is the order that leaves the latter without room most often.
// steps returns how many steps the retry makes at most in a candidate. The
// SubGroups of a tier are of one kind, and a kind of m SubGroups is promoted
// in 1 + ceil(log2(m)) steps.
func (s equalSubGroupsScenario) steps() int {
	ofTier := map[int]int{}
	for _, tier := range s.tiers {
		ofTier[tier]++
	}
	steps := 0
	for _, subGroups := range ofTier {
		steps += 1 + bits.Len(uint(subGroups-1))
	}
	return steps
}

func (s equalSubGroupsScenario) fixture(widestFirst bool) searchFixture {
	tree := newRackTree(s.racksInZone, s.nodesPerRack, api.BuildResourceList(strconv.Itoa(equalSubGroupsNodeCPUs), "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	var pods []*v1.Pod
	for _, node := range tree.nodes {
		if used := equalSubGroupsNodeCPUs - s.free[node.Name]; used > 0 {
			pods = append(pods, searchTestOccupant(node.Name, api.BuildResourceList(strconv.Itoa(used), "1Gi")))
		}
	}
	names := map[int]string{searchTestRackTier: "rack", searchTestZoneTier: "zone", equalSubGroupsNoTier: "any"}
	subGroups := map[int]int32{}
	for position, tier := range s.tiers {
		group := position
		if widestFirst {
			group += (equalSubGroupsNoTier - tier) * len(s.tiers)
		}
		subGroups[tier]++
		for pod := 0; pod < s.size; pod++ {
			pods = append(pods, retryTestPod(fmt.Sprintf("%d-%d", position, pod), names[tier], group, "1", ""))
		}
	}
	var policies []schedulingv1beta1.SubGroupPolicySpec
	for _, tier := range []int{searchTestRackTier, searchTestZoneTier, equalSubGroupsNoTier} {
		if subGroups[tier] == 0 {
			continue
		}
		policy := retryTestPolicy(names[tier], tier, int32(s.size), subGroups[tier])
		if tier == equalSubGroupsNoTier {
			policy.NetworkTopology = nil
		}
		policies = append(policies, policy)
	}
	return retryTestFixture(tree, retryTestJob(int32(len(s.tiers)*s.size), policies...), pods)
}

// A job whose pods request the same, whose SubGroups have as many pods and
// which needs all of them is placed by the retry whenever it fits a candidate,
// whatever the order of its SubGroups, and the retry in a candidate takes no
// more trials than the job has SubGroups.
//
// That holds for every such job, so the jobs are drawn rather than listed: 100
// scenarios with a placement that the nodes have just the room for, each with
// its SubGroups in the order they were drawn and with the widest first. The
// scenarios are small, and enough for the search to leave some of the jobs to
// the retry; the test tells how many.
func TestAllocateOrderRetryOfEqualSubGroups(t *testing.T) {
	const (
		scenarios = 100
		// wantRetried is the number of sessions, of two for every scenario,
		// in which the retry placed the job.
		wantRetried = 15
	)
	for _, search := range retryTestSearches {
		t.Run(search.name, func(t *testing.T) {
			logs := collectLogs(t, "4")
			random := rand.New(rand.NewSource(1))
			retried := 0
			for i := 0; i < scenarios; i++ {
				scenario := newEqualSubGroupsScenario(random)
				for _, widestFirst := range []bool{false, true} {
					fixture := scenario.fixture(widestFirst)
					ssn, closeSession := fixture.run(&searchCallbacks{}, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)
					job := ssn.Jobs[searchTestJobID()]
					placed := placedNodes(job)
					report := readOrderRetryReport(t, logs.take())
					closeSession()

					require.Len(t, placed, len(scenario.tiers)*scenario.size, "scenario %d, widestFirst=%t: %+v", i, widestFirst, scenario)
					// Every SubGroup keeps to its tier, and no node holds more
					// pods than it has room for.
					onNode := map[string]int{}
					racks, zones := map[api.SubJobID]sets.Set[string]{}, map[api.SubJobID]sets.Set[string]{}
					for _, task := range job.Tasks {
						subJob := job.TaskToSubJob[task.UID]
						if racks[subJob] == nil {
							racks[subJob], zones[subJob] = sets.New[string](), sets.New[string]()
						}
						onNode[task.NodeName]++
						racks[subJob].Insert(fixture.tree.rackOfNode[task.NodeName])
						zones[subJob].Insert(fixture.tree.zoneOfNode(task.NodeName))
					}
					for node, tasks := range onNode {
						assert.LessOrEqual(t, tasks, scenario.free[node], "scenario %d, widestFirst=%t: pods on %s", i, widestFirst, node)
					}
					for subJob, used := range racks {
						if hard, tier := job.SubJobs[subJob].IsHardTopologyMode(); hard && tier == searchTestRackTier {
							assert.Len(t, used, 1, "scenario %d, widestFirst=%t: racks of %s", i, widestFirst, subJob)
						} else if hard && tier == searchTestZoneTier {
							assert.Len(t, zones[subJob], 1, "scenario %d, widestFirst=%t: zones of %s", i, widestFirst, subJob)
						}
					}
					for candidate, end := range report.ends {
						assert.LessOrEqual(t, end.retries, scenario.steps(), "scenario %d, widestFirst=%t: retries in %s", i, widestFirst, candidate)
						assert.Equal(t, scenario.steps(), report.maxSteps[candidate], "scenario %d, widestFirst=%t: steps in %s", i, widestFirst, candidate)
						if end.end == metrics.SubJobOrderRetrySucceeded {
							retried++
						}
					}
				}
			}
			assert.Equal(t, wantRetried, retried)
		})
	}
}

// A job that the search places is placed the same with the retry, which is
// not entered for it: the same tasks on the same nodes, the same reports, the
// same state of the session and as many callbacks. A job that fits nowhere and
// had no SubGroup blocked reports the same as well, and so does a job without
// SubGroups.
func TestAllocateOrderRetryPlacesTheSame(t *testing.T) {
	type run func(t *testing.T, keys ...string) (*framework.Session, *searchCallbacks)
	benchmark := func(shape searchBenchShape, workload searchBenchWorkload) run {
		return func(t *testing.T, keys ...string) (*framework.Session, *searchCallbacks) {
			fixture := newSearchBenchFixture(t, shape, workload)
			ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(keys...))
			t.Cleanup(func() {
				framework.CloseSession(ssn)
				cache.ShutdownMockSchedulerCache(fixture.cache)
			})
			New().Execute(ssn)
			require.Equal(t, workload.placeableTasks(), countPlacedTasks(fixture.placedNodes(ssn)))
			return ssn, fixture.callbacks
		}
	}
	search := func(fixture func() searchFixture) run {
		return func(t *testing.T, keys ...string) (*framework.Session, *searchCallbacks) {
			callbacks := &searchCallbacks{}
			return fixture().execute(t, callbacks, keys...), callbacks
		}
	}
	type test struct {
		name string
		run  run
		// wantBound and wantWaiting are the numbers of tasks of the job of
		// the search tests that are bound, and that wait for resources.
		wantBound   int
		wantWaiting int
	}
	var tests []test
	for _, tt := range searchBenchTestCases() {
		tests = append(tests, test{name: tt.name, run: benchmark(tt.shape, tt.workload)})
	}
	tests = append(tests,
		// The job of growthFixture, in a zone whose racks are all empty: the
		// first SubGroup takes a rack to itself and leaves one to each other.
		test{name: "a job that fits when the SubGroup that may use the zone is handled first", wantBound: 10, run: search(func() searchFixture {
			fixture := growthFixture(4)
			fixture.pods = slices.DeleteFunc(fixture.pods, func(pod *v1.Pod) bool { return pod.Spec.NodeName != "" })
			return fixture
		})},
		// The job waits for the pods that are terminating in its only zone.
		test{name: "a job that can only wait", wantWaiting: 2, run: search(func() searchFixture { return waitTestFixture(1, zoneReleasing) })},
		// Two pods of 3 CPUs that must share a rack, in racks of one node
		// with 4 CPUs: every trial places one pod and has no room for the
		// other. The job has no SubGroups to order.
		test{name: "a job without SubGroups that fits no rack", run: search(func() searchFixture {
			podGroup, pods := searchTestRackJob(2, api.BuildResourceList("3", "1Gi"))
			return retryTestFixture(newRackTree([]int{2}, 1, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"})),
				podGroup, pods)
		})},
	)
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				ssn, callbacks := tt.run(t, search.keys...)
				result, state, counts := describeSearchResult(ssn), describeSearchState(ssn), callbacks.counts()

				countsBefore, trialsBefore := orderRetryCounts(t)
				ssn, callbacks = tt.run(t, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				assert.Equal(t, result, describeSearchResult(ssn))
				assert.Equal(t, state, describeSearchState(ssn))
				assert.Equal(t, counts, callbacks.counts())
				candidates, trials := orderRetryCounts(t)
				assert.Equal(t, countsBefore, candidates, "the retry is not entered")
				assert.Equal(t, trialsBefore, trials, "no trial of the retry is made")
				if job, found := ssn.Jobs[searchTestJobID()]; found {
					assert.Len(t, job.TaskStatusIndex[api.Binding], tt.wantBound)
					assert.Len(t, job.TaskStatusIndex[api.Pipelined], tt.wantWaiting)
				}
			})
		}
	}
}

// The trials of the retry are trials like those of the search: plugins see
// their tasks allocated, and deallocated when a trial is given up. The trial
// that places the job is kept as it is, so its tasks are allocated once.
//
// The job is that of contentionFixture. The search tries it in the two racks,
// the zone and the cluster, and places x in each of them. The retry is not
// made in the first rack, which has not the room for both pods. It places
// nothing in the second one, and y and x in the zone, which are the only tasks
// that stay allocated. Where the racks of a SubGroup are not ranked, a
// SubGroup is tried in every rack and its trial in the best one is replayed,
// in the search and in the retry alike.
func TestAllocateOrderRetryCallbacks(t *testing.T) {
	tests := []struct {
		name string
		keys []string
		want searchCallbackCounts
	}{
		{
			// The search allocates x 2+2+3+3 times, the retry y and x twice
			// each in the zone.
			name: retryTestSearches[0].name,
			keys: retryTestSearches[0].keys,
			want: searchCallbackCounts{taskAttempts: 13, predicates: 13, allocates: 14, deallocates: 12, hyperNodeOrders: 6},
		},
		{
			// The search allocates x four times, the retry y and x once each
			// in the zone.
			name: retryTestSearches[1].name,
			keys: retryTestSearches[1].keys,
			want: searchCallbackCounts{taskAttempts: 10, predicates: 10, allocates: 6, deallocates: 4, hyperNodeOrders: 10},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			callbacks := &searchCallbacks{}

			ssn := contentionFixture(2).execute(t, callbacks, append([]string{conf.EnableSubJobOrderRetryKey}, tt.keys...)...)

			require.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), 2)
			assert.Equal(t, tt.want, callbacks.counts())
		})
	}
}

// The trial of the retry that places the job is kept, so a pod with a
// ResourceClaim is bound with the device that trial allocated. The trials
// before it that were given up allocated the device as well and gave it back.
//
// The job is that of contentionFixture, and y has the claim: every node has
// one device. The racks of a SubGroup are ranked, as a trial of a pod with a
// claim cannot be replayed.
func TestAllocateOrderRetryWithResourceClaim(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.DynamicResourceAllocation, true)
	const (
		driver = "gpu.example.com"
		claim  = "claim"
	)
	tiers := searchTestTiers()
	for i := range tiers[1].Plugins {
		if tiers[1].Plugins[i].Name == predicates.PluginName {
			tiers[1].Plugins[i].Arguments = framework.Arguments{predicates.DynamicResourceAllocationEnable: true}
		}
	}
	for _, search := range retryTestSearches[1:] {
		t.Run(search.name, func(t *testing.T) {
			fixture := contentionFixture(2)
			for i, pod := range fixture.pods {
				if pod.Name != searchTestJob+"-y" {
					continue
				}
				fixture.pods[i] = util.BuildPodWithResourceClaim(pod.Namespace, pod.Name, "", v1.PodPending, api.BuildResourceList("1", "1Gi"),
					searchTestJob, pod.Labels, pod.Spec.NodeSelector,
					[]v1.ResourceClaim{{Name: "gpu", Request: "gpu"}}, []v1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To(claim)}})
			}
			test := uthelper.TestCommonStruct{
				Plugins:   searchPluginBuilders(&searchCallbacks{}),
				PodGroups: append(fixture.podGroups, searchTestOccupantGroup()),
				Pods:      fixture.pods,
				Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				ResourceClaims: []*resourcev1.ResourceClaim{util.BuildResourceClaim(searchTestNamespace, claim,
					[]resourcev1.DeviceRequest{util.BuildDeviceRequest("gpu", driver, nil, nil, nil)}, nil, nil)},
				DeviceClasses: []*resourcev1.DeviceClass{util.BuildDeviceClass(driver,
					[]resourcev1.DeviceSelector{{CEL: &resourcev1.CELDeviceSelector{Expression: fmt.Sprintf("device.driver == '%s'", driver)}}}, nil)},
				ExpectBindsNum: 2,
				ExpectBindMap: map[string]string{
					searchTestNamespace + "/" + searchTestJob + "-x": rackTreeNode(0, 1, 0),
					searchTestNamespace + "/" + searchTestJob + "-y": rackTreeNode(0, 0, 0),
				},
			}
			fixture.tree.applyTo(&test)
			for _, node := range test.Nodes {
				test.ResourceSlices = append(test.ResourceSlices, util.BuildResourceSlice("slice-"+node.Name, driver, node.Name,
					resourcev1.ResourcePool{Name: "pool-" + node.Name, Generation: 1, ResourceSliceCount: 1},
					[]resourcev1.Device{util.BuildDevice("gpu-1", nil, nil)}))
			}
			test.RegisterSession(tiers, searchConfiguration(append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...))
			defer test.Close()

			test.Run([]framework.Action{New()})

			require.NoError(t, test.CheckBind(0))
		})
	}
}

// What the unschedulable job cache records of a job that the search places
// nowhere, with the retry.
//
// A job that was tried again and is still placed nowhere is kept out of the
// cache: the retry does not try every order, so the rejections of its trials
// do not tell which events can make the job schedulable. A job for which the
// retry had no other order to try is recorded as without it.
//
// A job that the retry places is recorded like one the search places: with
// the rejections of the trial that is kept and of the other candidates of its
// layer that the job can still use, and not with those of the trials that
// failed. A HyperNode that the fit bound left out keeps it out of the cache.
func TestAllocateOrderRetryUnschedulableJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	workers := func(minSubGroups int32) schedulingv1beta1.SubGroupPolicySpec {
		return retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, minSubGroups)
	}
	// optionalFixture returns the job of contentionFixture with two more
	// SubGroups, of which it needs none: z requests 3 CPUs, and z2 selects a
	// pool without nodes. The racks have two nodes. The first rack has 1 CPU
	// free, on a node of pool a; the second one has 2 CPUs free on each node,
	// which is enough for z in total and on no node, so the fit bound leaves
	// the rack out for z. With y first, y and x are placed and the job is
	// ready.
	optionalFixture := func() searchFixture {
		tree := newRackTree([]int{2}, 2, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
		tree.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
		occupants := append(searchTestOccupants(0, 0, []int{3, 4}), searchTestOccupants(0, 1, []int{2, 2})...)
		return retryTestFixture(tree, retryTestJob(2, workers(2)), []*v1.Pod{
			retryTestPod("x", retryTestWorkers, 0, "1", ""), retryTestPod("y", retryTestWorkers, 1, "1", "a"),
			retryTestPod("z", retryTestWorkers, 2, "3", ""), retryTestPod("z2", retryTestWorkers, 3, "1", "none"),
		}, occupants)
	}
	const (
		tryingAll = retryTestTryingAll
		ranked    = retryTestRanked
		fitBound  = retryTestEveryArgument
	)
	everySearch := func(recorded bool) map[string]bool {
		return map[string]bool{tryingAll: recorded, ranked: recorded, fitBound: recorded}
	}

	tests := []struct {
		name    string
		fixture func() searchFixture
		// wantPlaced is the number of pods the retry places.
		wantPlaced int
		// wantRecorded tells, by the search, whether the job is recorded with
		// the retry, and wantTasks which pods the record names then. Without
		// the retry the job is recorded.
		wantRecorded map[string]bool
		wantTasks    []string
		// wantSame tells that the record is the one without the retry.
		wantSame bool
	}{
		{
			// Two SubGroups need 2 CPUs each in the first rack, which has 2.
			name:         "a job that was tried again and fits nowhere",
			fixture:      nowhereFixture,
			wantRecorded: everySearch(false),
		},
		{
			// The SubGroup that is blocked for its second pod, which selects
			// a pool without nodes, is handled first already.
			name: "a job for which there is no other order to try",
			fixture: func() searchFixture {
				tree, _ := retryTestTree("4", []int{0}, nil)
				return retryTestFixture(tree, retryTestJob(3, workers(2)), []*v1.Pod{
					retryTestPod("a1", retryTestWorkers, 0, "1", ""), retryTestPod("a2", retryTestWorkers, 0, "1", "none"),
					retryTestPod("b", retryTestWorkers, 1, "1", ""),
				})
			},
			wantRecorded: everySearch(true),
			wantTasks:    []string{"a2"},
			wantSame:     true,
		},
		{
			// Every order of the SubGroups is the order of the search: no
			// trial is made, and the job is cached. The racks are left out
			// for their resources, so the record names every pod.
			name:         "a job whose SubGroups are of one kind and that fits nowhere",
			fixture:      func() searchFixture { return oneRackShortFixture(3) },
			wantRecorded: everySearch(true),
			wantTasks:    []string{"p-0", "p-1", "p-2"},
		},
		{
			// The trial of the search in the zone rejected y, which the trial
			// that is kept places.
			name:         "a job that is placed in full",
			fixture:      func() searchFixture { return contentionFixture(2) },
			wantPlaced:   2,
			wantRecorded: everySearch(false),
		},
		{
			name:         "a job that is placed without the SubGroups it does not need",
			fixture:      optionalFixture,
			wantPlaced:   2,
			wantRecorded: map[string]bool{tryingAll: true, ranked: true, fitBound: false},
			wantTasks:    []string{"z", "z2"},
		},
		{
			// The job must fit the region, which holds a second zone of one
			// rack that is not of pool a: the trial of the search there
			// placed x and rejected y. The job can still use that zone, so its
			// rejections are recorded with those of the trial that is kept.
			name: "a job that is placed in one of the zones it may use",
			fixture: func() searchFixture {
				fixture := optionalFixture()
				// The zone the job is placed in has a third rack, whose nodes
				// are tainted: the trial of the search in that rack rejected
				// every pod, and is of another layer than the zones.
				other := newRackTree([]int{3, 1}, 2, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
				other.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
				other.addRegion()
				for _, node := range other.nodes {
					if other.rackOfNode[node.Name] == rackTreeRack(0, 2) {
						node.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
					}
				}
				fixture.tree = other
				fixture.podGroups[0].Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{
					Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(searchTestRegionTier),
				}
				fixture.pods = append(fixture.pods, searchTestOccupants(1, 0, []int{3, 3})...)
				return fixture
			},
			wantPlaced:   2,
			wantRecorded: map[string]bool{tryingAll: true, ranked: true, fitBound: false},
			wantTasks:    []string{"y", "z", "z2"},
		},
		{
			// The nodes of the second zone are tainted: the trial of the
			// search there placed nothing and rejected every pod.
			name: "a job that is placed in one of the zones it may use, and rejected as a whole in the other",
			fixture: func() searchFixture {
				fixture := optionalFixture()
				other := newRackTree([]int{2, 1}, 2, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
				other.labelRack(0, 0, map[string]string{retryTestPoolLabel: "a"})
				other.addRegion()
				for _, node := range other.nodes {
					if other.zoneOfNode(node.Name) == rackTreeZone(1) {
						node.Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
					}
				}
				fixture.tree = other
				fixture.podGroups[0].Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{
					Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(searchTestRegionTier),
				}
				return fixture
			},
			wantPlaced:   2,
			wantRecorded: map[string]bool{tryingAll: true, ranked: true, fitBound: false},
			wantTasks:    []string{"x", "y", "z", "z2"},
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				// record runs the action and returns what the cache records
				// of the job, with the number of its pods that are placed.
				record := func(keys ...string) ([]unschedulable.Rejection, bool, int) {
					unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
					fixture := tt.fixture()
					fixture.sessionOptions = []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulableJobs)}
					ssn, closeSession := fixture.run(&searchCallbacks{}, keys...)
					placed := len(placedNodes(ssn.Jobs[searchTestJobID()]))
					closeSession()
					rejections, recorded := unschedulableJobs.recorded[searchTestJobID()]
					return rejections, recorded, placed
				}
				without, recorded, placed := record(search.keys...)
				require.Zero(t, placed, "the search places the job nowhere")
				require.True(t, recorded, "the job is recorded without the retry")

				rejections, recorded, placed := record(append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				require.Equal(t, tt.wantPlaced, placed)
				require.Equal(t, tt.wantRecorded[search.name], recorded)
				if !recorded {
					return
				}
				tasks := sets.New[string]()
				for _, rejection := range rejections {
					for _, task := range rejection.Tasks {
						tasks.Insert(strings.TrimPrefix(string(task), searchTestNamespace+"-"+searchTestJob+"-"))
					}
				}
				assert.Equal(t, tt.wantTasks, sets.List(tasks))
				if tt.wantSame {
					assert.Equal(t, without, rejections)
				}
			})
		}
	}
}

// nominatedNowhereFixture returns a job that fits in no order, with a SubGroup
// that preemption nominated. One rack has three nodes of 4 CPUs, of which the
// first two are of the pool the pods select. The first SubGroup, two pods of 2
// CPUs, is nominated to the first node; the second one, two pods of 3 CPUs,
// needs a node for each pod. The search places the first SubGroup where it was
// nominated, and the second has one node left. With the second SubGroup first,
// the nominated node is taken, the nomination of the first is dropped, and
// that SubGroup has no room either.
func nominatedNowhereFixture() searchFixture {
	const (
		nominatedPolicy = "nominated"
		otherPolicy     = "other"
	)
	nominatedNode := rackTreeNode(0, 0, 0)
	tree := newRackTree([]int{1}, 3, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	tree.labelNodes(map[string]string{retryTestPoolLabel: "a"}, nominatedNode, rackTreeNode(0, 0, 1))
	var pods []*v1.Pod
	for i := 0; i < 2; i++ {
		nominated := retryTestPod(fmt.Sprintf("%s-%d", nominatedPolicy, i), nominatedPolicy, 0, "2", "a")
		nominated.Status.NominatedNodeName = nominatedNode
		pods = append(pods, nominated, retryTestPod(fmt.Sprintf("%s-%d", otherPolicy, i), otherPolicy, 1, "3", "a"))
	}
	fixture := retryTestFixture(tree, retryTestJob(4,
		retryTestPolicy(nominatedPolicy, searchTestRackTier, 2, 1), retryTestPolicy(otherPolicy, searchTestRackTier, 2, 1)), pods)
	fixture.prepare = func(ssn *framework.Session) {
		job := ssn.Jobs[searchTestJobID()]
		for _, subJob := range job.SubJobs {
			if strings.Contains(string(subJob.UID), nominatedPolicy) {
				subJob.NominatedHyperNode = rackTreeRack(0, 0)
			}
		}
	}
	return fixture
}

// A trial of a SubGroup that cannot use the nodes preemption nominated it to
// drops the nomination. A retry that places the job nowhere leaves the job its
// nominations, as the search left them: the next session starts from them.
// The job is that of nominatedNowhereFixture.
// nominatedNoRoomFixture returns a job of which a trial in another order
// cannot place all pods of the SubGroup that is nominated. One rack has a node
// with 4 CPUs free, which the two pods of 1 CPU of n are nominated to, and a
// node with 2 CPUs free. x has a pod of 3 CPUs, y a pod that selects a pool
// without nodes; they are handled in the order n, x, y, and the job needs all
// four pods. The search places n by its nomination, and x and y are blocked.
// With x first, x takes the nominated node, which has room for one pod of n
// then: the other one is left as it is, with the HyperNode it was to be placed
// in written into it.
func nominatedNoRoomFixture() searchFixture {
	nominatedNode := rackTreeNode(0, 0, 0)
	tree := newRackTree([]int{1}, 2, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	var pods []*v1.Pod
	for i := 0; i < 2; i++ {
		nominated := retryTestPod(fmt.Sprintf("n-%d", i), "n", 0, "1", "")
		nominated.Status.NominatedNodeName = nominatedNode
		pods = append(pods, nominated)
	}
	pods = append(pods, retryTestPod("x", "x", 1, "3", ""), retryTestPod("y", "y", 2, "1", "none"))
	fixture := retryTestFixture(tree, retryTestJob(4,
		retryTestPolicy("n", searchTestRackTier, 2, 1), retryTestPolicy("x", searchTestRackTier, 1, 1), retryTestPolicy("y", searchTestRackTier, 1, 1)),
		pods, searchTestOccupants(0, 0, []int{0, 2}))
	fixture.prepare = func(ssn *framework.Session) {
		for id, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
			if strings.Contains(string(id), "/n-") {
				subJob.NominatedHyperNode = rackTreeRack(0, 0)
			}
		}
	}
	return fixture
}

func TestAllocateOrderRetryKeepsNominations(t *testing.T) {
	fixtures := []struct {
		name    string
		fixture func() searchFixture
	}{
		{name: "the nominated node has room for the SubGroup in every trial", fixture: nominatedNowhereFixture},
		{name: "another SubGroup takes the room of the nominated node first", fixture: nominatedNoRoomFixture},
	}
	for _, tt := range fixtures {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")
				ssn := tt.fixture().execute(t, &searchCallbacks{}, search.keys...)
				require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]))
				without := describeSearchState(ssn)
				require.Contains(t, without, fmt.Sprintf("nominated to %q", rackTreeRack(0, 0)), "the search leaves the nomination")
				logs.take()

				ssn = tt.fixture().execute(t, &searchCallbacks{}, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				retried := 0
				for _, end := range readOrderRetryReport(t, logs.take()).ends {
					retried += end.retries
				}
				require.Positive(t, retried, "the job is tried again")
				assert.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]))
				assert.Equal(t, without, describeSearchState(ssn))
			})
		}
	}
}

// The retry tries the job on the nodes the search tries it on. A job that a
// required PodGroup anti-affinity keeps out of a zone is, with the usable
// region, tried in the region on the nodes of the other zones; the retry
// places it there and not in the zone it has to stay out of. Without the
// usable region the region is no candidate, and the retry has nothing to try
// again.
//
// The job is the one of antiAffinityScenario with four SubGroups of one pod
// that needs a node: the nodes of the zones B and C. The last two SubGroups
// select the nodes of zone B, which are the fuller ones, so the first two take
// them and leave the last two without room.
func TestAllocateOrderRetryInUsableRegion(t *testing.T) {
	const pool = "b"
	zoneB, zoneC := rackTreeZone(1), rackTreeZone(2)
	fixture := func(usableRegion bool) searchFixture {
		fixture := antiAffinityScenario{tasks: 4, subGroups: rackSubGroups}.fixture(usableRegion)
		for rack := 0; rack < 2; rack++ {
			fixture.tree.labelRack(1, rack, map[string]string{retryTestPoolLabel: pool})
			fixture.pods = append(fixture.pods, searchTestOccupant(rackTreeNode(1, rack, 0), api.BuildResourceList("1", "1Gi")))
		}
		for _, pod := range fixture.pods {
			if strings.HasPrefix(pod.Name, searchTestJob+"-decode-") {
				pod.Spec.NodeSelector = map[string]string{retryTestPoolLabel: pool}
			}
		}
		return fixture
	}
	tests := []struct {
		name         string
		usableRegion bool
		retry        bool
		// wantZones are the zones of the pods of the two policies.
		wantZones map[string]string
	}{
		{name: "neither"},
		{name: "the usable region", usableRegion: true},
		{name: "the retry", retry: true},
		{name: "both", usableRegion: true, retry: true, wantZones: map[string]string{"prefill": zoneC, "decode": zoneB}},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				keys := search.keys
				if tt.retry {
					keys = append([]string{conf.EnableSubJobOrderRetryKey}, keys...)
				}
				fixture := fixture(tt.usableRegion)

				ssn := fixture.execute(t, &searchCallbacks{}, keys...)

				zones := map[string]string{}
				for task, node := range placedNodes(ssn.Jobs[searchTestJobID()]) {
					policy := strings.Split(task, "-")[1]
					zones[policy] += fixture.tree.zoneOfNode(node)
				}
				want := map[string]string{}
				for policy, zone := range tt.wantZones {
					// Two pods of every policy.
					want[policy] = zone + zone
				}
				assert.Equal(t, want, zones)
			})
		}
	}
}

// The workloads of the benchmark in which every zone is one rack short for a
// job, on a small tree: the job has four SubGroups and is placed nowhere. The
// retry leaves the job with the reports of the search. How many orders it
// tries in a zone follows from the kinds of the SubGroups: the SubGroups of a
// policy are of one kind unless each has a role of its own.
func TestAllocateOrderRetryOfBenchmarkWorkloads(t *testing.T) {
	tests := []struct {
		name     string
		shape    searchBenchShape
		workload searchBenchWorkload
		// want is how the retry ends in each zone, and wantKinds and
		// wantSteps are the kinds of the SubGroups and the steps the retry
		// makes at most.
		want                 orderRetryEnd
		wantKinds, wantSteps int
	}{
		{
			// The racks have the room; the free resources do not tell that
			// the pods select other nodes. The last SubGroup of the second
			// policy is blocked, then the other one, then the two of the first
			// policy, one after the other: with all of them promoted, the
			// order is that of the search by its kinds.
			name:     "a rack is not of the pool the pods select",
			shape:    searchBenchShape{zones: 2, racksPerZone: 4, nodesPerRack: 1},
			workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 2, tasks: 8, shortOfRack: shortOfRackByPool},
			want:     orderRetryEnd{retries: 3, end: metrics.SubJobOrderRetryStepBound}, wantKinds: 2, wantSteps: 4,
		},
		{
			// Every order is that of the search by its kinds: no trial is
			// made.
			name:     "a rack is not of the pool the pods select, and the SubGroups are of one policy",
			shape:    searchBenchShape{zones: 2, racksPerZone: 4, nodesPerRack: 1},
			workload: searchBenchWorkload{jobs: 1, policies: 1, subGroups: 4, tasks: 8, shortOfRack: shortOfRackByPool},
			want:     orderRetryEnd{end: metrics.SubJobOrderRetryPromotedBlocked}, wantKinds: 1, wantSteps: 3,
		},
		{
			// Each retry blocks one more SubGroup.
			name:     "a rack is not of the pool the pods select, and every SubGroup has a role of its own",
			shape:    searchBenchShape{zones: 2, racksPerZone: 4, nodesPerRack: 1},
			workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 2, tasks: 8, shortOfRack: shortOfRackByPool, distinctRoles: true},
			want:     orderRetryEnd{retries: 3, end: metrics.SubJobOrderRetryStepBound}, wantKinds: 4, wantSteps: 4,
		},
		{
			// Three racks have room for a SubGroup, and the job has four.
			name:     "two racks have room for all tasks of a SubGroup but one",
			shape:    searchBenchShape{zones: 2, racksPerZone: 5, nodesPerRack: 1},
			workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 2, tasks: 8, shortOfRack: shortOfRackByRoom},
			want:     orderRetryEnd{end: metrics.SubJobOrderRetryCount}, wantKinds: 2, wantSteps: 4,
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				// run runs the action and returns what the jobs report.
				run := func(keys ...string) string {
					fixture := newSearchBenchFixture(t, tt.shape, tt.workload)
					defer cache.ShutdownMockSchedulerCache(fixture.cache)
					ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(keys...))
					defer framework.CloseSession(ssn)
					New().Execute(ssn)
					require.Zero(t, countPlacedTasks(fixture.placedNodes(ssn)))
					return describeSearchResult(ssn)
				}
				logs := collectLogs(t, "4")
				without := run(search.keys...)
				logs.take()

				with := run(append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				assert.Equal(t, without, with)
				report := readOrderRetryReport(t, logs.take())
				assert.Equal(t, map[string]orderRetryEnd{rackTreeZone(0): tt.want, rackTreeZone(1): tt.want}, report.ends)
				assert.Equal(t, []int{tt.wantKinds}, sets.List(report.kinds))
				assert.Equal(t, map[string]int{rackTreeZone(0): tt.wantSteps, rackTreeZone(1): tt.wantSteps}, report.maxSteps)
			})
		}
	}
}

// A trial works when it leaves the job ready, or waiting for resources that
// are being released, and the retry keeps the first trial that works: the
// candidates after it are not tried again.
//
// The job is that of contentionFixture: y selects the first rack, which x
// takes in the search. With y first, x is left the second rack of the zone.
// When a pod that is terminating uses that rack, x waits for it, and the job
// is not bound. It waits there as well when a second zone has a free rack for
// x: the trial in the first zone is kept, and the cluster, in which the job is
// bound when x cannot wait in the first zone, is not tried again.
//
// The same holds among the candidates of one tier. A job like it that must
// fit one rack has two racks of two nodes to choose from: y selects the first
// node of a rack, which x takes in the search, and with y first, x is left the
// second node. When a pod that is terminating uses that node in the first
// rack, the job waits in the first rack, although it would be bound in the
// second one, also with the search that prefers a HyperNode in which a job
// with SubGroups is bound. The racks are tried again in the order in which
// the search tried them: when a plugin scores the second rack higher, the
// search that ranks the HyperNodes of a job with SubGroups tries it first, and
// the job is bound there; the other searches try the racks by name.
func TestAllocateOrderRetryKeepsWaitingTrial(t *testing.T) {
	const (
		terminating = "a pod that is terminating"
		running     = "a pod that runs"
	)
	first, second, other := rackTreeNode(0, 0, 0), rackTreeNode(0, 1, 0), rackTreeNode(1, 0, 0)
	pods := func() []*v1.Pod {
		return []*v1.Pod{retryTestPod("x", retryTestWorkers, 0, "1", ""), retryTestPod("y", retryTestWorkers, 1, "1", "a")}
	}
	nodeResources := api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"})
	// acrossTiers returns the job of contentionFixture. inSecondRack tells
	// what uses the second rack of the first zone, and freeZone that a second
	// zone has a free rack.
	acrossTiers := func(inSecondRack string, freeZone bool) func() searchFixture {
		return func() searchFixture { return secondRackInUseFixture(inSecondRack == terminating, freeZone) }
	}
	// withinTier returns the job that must fit one rack. inFirstRack tells
	// what uses the second node of the first rack; the one of the second rack
	// is free.
	firstRackSecondNode, secondRackSecondNode := rackTreeNode(0, 0, 1), rackTreeNode(0, 1, 1)
	withinTier := func(inFirstRack string) func() searchFixture {
		return func() searchFixture {
			tree := newRackTree([]int{2}, 2, nodeResources)
			tree.labelNodes(map[string]string{retryTestPoolLabel: "a"}, first, second)
			occupants := append(searchTestOccupants(0, 0, []int{3}), searchTestOccupants(0, 1, []int{3})...)
			if inFirstRack == terminating {
				occupants = append(occupants, searchTestTerminating(firstRackSecondNode, 4))
			} else {
				occupants = append(occupants, searchTestOccupant(firstRackSecondNode, api.BuildResourceList("4", "4Gi")))
			}
			podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier,
				[]schedulingv1beta1.SubGroupPolicySpec{retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)})
			return retryTestFixture(tree, podGroup, pods(), occupants)
		}
	}
	on := func(status api.TaskStatus, node string) string { return fmt.Sprintf("%s on %s", status, node) }
	waiting := map[string]string{"x": on(api.Pipelined, firstRackSecondNode), "y": on(api.Allocated, first)}
	bound := map[string]string{"x": on(api.Binding, secondRackSecondNode), "y": on(api.Binding, second)}
	tests := []struct {
		name    string
		fixture func() searchFixture
		// scores are the scores a plugin gives HyperNodes.
		scores map[string]float64
		// want are the states of the pods and their nodes, and wantReady
		// tells whether the job is bound. wantRanked are the states with the
		// search that ranks the HyperNodes of a job with SubGroups, when
		// they differ: the job is bound then.
		want       map[string]string
		wantReady  bool
		wantRanked map[string]string
	}{
		{
			name:    "the second rack is being released",
			fixture: acrossTiers(terminating, false),
			want:    map[string]string{"x": on(api.Pipelined, second), "y": on(api.Allocated, first)},
		},
		{
			name:    "the second rack is being released, and a second zone has a free rack",
			fixture: acrossTiers(terminating, true),
			want:    map[string]string{"x": on(api.Pipelined, second), "y": on(api.Allocated, first)},
		},
		{
			name:      "the second rack is in use, and a second zone has a free rack",
			fixture:   acrossTiers(running, true),
			want:      map[string]string{"x": on(api.Binding, other), "y": on(api.Binding, first)},
			wantReady: true,
		},
		{
			name:    "a job that must fit a rack: the first rack is being released, and the second rack is free",
			fixture: withinTier(terminating),
			want:    waiting,
		},
		{
			name:       "a job that must fit a rack: the first rack is being released, and the second rack is free and scored higher",
			fixture:    withinTier(terminating),
			scores:     map[string]float64{rackTreeRack(0, 1): 100},
			want:       waiting,
			wantRanked: bound,
		},
		{
			name:      "a job that must fit a rack: the first rack is in use, and the second rack is free",
			fixture:   withinTier(running),
			want:      bound,
			wantReady: true,
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				want, wantReady := tt.want, tt.wantReady
				if search.name == retryTestEveryArgument && tt.wantRanked != nil {
					want, wantReady = tt.wantRanked, true
				}
				ssn, closeSession := tt.fixture().run(&searchCallbacks{scores: tt.scores}, search.keys...)
				without := map[api.TaskStatus]int{}
				for _, task := range ssn.Jobs[searchTestJobID()].Tasks {
					without[task.Status]++
				}
				closeSession()
				require.Equal(t, map[api.TaskStatus]int{api.Pending: 2}, without, "the search places the job nowhere")

				ssn = tt.fixture().execute(t, &searchCallbacks{scores: tt.scores}, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				job := ssn.Jobs[searchTestJobID()]
				placed := map[string]string{}
				for _, task := range job.Tasks {
					placed[strings.TrimPrefix(task.Name, searchTestJob+"-")] = on(task.Status, task.NodeName)
					if wantReady {
						continue
					}
					// A task reports the node of the trial that is kept, not
					// one of a trial that was given up.
					_, message, _ := job.TaskSchedulingReason(task.UID)
					assert.Contains(t, message, "can possibly be assigned to "+task.NodeName+",", "message of %s", task.Name)
				}
				assert.Equal(t, want, placed)
				assert.Equal(t, wantReady, ssn.JobReady(job))
			})
		}
	}
}

// What the retry logs. At verbosity 3 every candidate in which a trial of the
// retry was made is logged once, with the number of retries and how the retry
// ended there. At verbosity 4 the candidates in which the retry ended without
// a trial are logged as well, and every retry, with the SubGroups that are
// handled first.
//
// In both racks and in the zone, the search places x of the job of
// contentionFixture and has no room for y. The first rack has not the room
// for both pods, so the job is not tried again there; in the second rack and
// in the zone the retry handles y first. The job of fewerPodsFixture is tried
// again nowhere: no rack has the devices for its pods, the zone ends without
// a trial, and the cluster has the nodes of the zone.
func TestAllocateOrderRetryLogs(t *testing.T) {
	retryLine := regexp.MustCompile(`"Try job in hyperNode again with another order of its subJobs" job="[^"]*" hyperNode="([^"]*)" retry=(\d+) first=\[([^\]]*)\]`)
	racks, zone := []string{rackTreeRack(0, 0), rackTreeRack(0, 1), rackTreeRack(0, 2)}, rackTreeZone(0)
	tests := []struct {
		name      string
		fixture   func() searchFixture
		verbosity string
		// wantEnded are the candidates whose end is logged, and wantRetried
		// those whose retry is logged, which has the SubGroups of the pods
		// first.
		wantEnded   []string
		wantRetried []string
		first       []string
	}{
		{
			name:      "the candidates that were tried again",
			fixture:   func() searchFixture { return contentionFixture(2) },
			verbosity: "3",
			wantEnded: []string{racks[1], zone},
		},
		{
			name:        "every retry as well, and the candidate that was not tried again",
			fixture:     func() searchFixture { return contentionFixture(2) },
			verbosity:   "4",
			wantEnded:   []string{racks[0], racks[1], zone},
			wantRetried: []string{racks[1], zone},
			first:       []string{"y"},
		},
		{
			name:      "no candidate of a job that is tried again nowhere",
			fixture:   fewerPodsFixture,
			verbosity: "3",
		},
		{
			name:      "the candidates in which no trial was made",
			fixture:   fewerPodsFixture,
			verbosity: "4",
			wantEnded: []string{racks[0], racks[1], racks[2], zone, framework.ClusterTopHyperNode},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := collectLogs(t, tt.verbosity)

			ssn := tt.fixture().execute(t, &searchCallbacks{}, conf.EnableSubJobOrderRetryKey, conf.EnableDeterministicTieBreakKey)

			job := ssn.Jobs[searchTestJobID()]
			var first []string
			for _, pod := range tt.first {
				for _, task := range job.Tasks {
					if task.Name == searchTestJob+"-"+pod {
						first = append(first, strconv.Quote(string(job.TaskToSubJob[task.UID])))
					}
				}
			}
			logged := logs.take()
			assert.ElementsMatch(t, tt.wantEnded, sets.List(sets.KeySet(readOrderRetryReport(t, logged).ends)))
			var retries, wantRetries []string
			for _, match := range retryLine.FindAllStringSubmatch(logged, -1) {
				retries = append(retries, fmt.Sprintf("%s: retry %s with %s first", match[1], match[2], match[3]))
			}
			for _, candidate := range tt.wantRetried {
				wantRetries = append(wantRetries, fmt.Sprintf("%s: retry 1 with %s first", candidate, strings.Join(first, ",")))
			}
			assert.Equal(t, wantRetries, retries)
		})
	}
}

// The retry needs no other argument of the action. With it alone, the job of
// contentionFixture, in which no HyperNode and no node is chosen among equals,
// is placed as it is with the deterministic tie-break.
func TestAllocateOrderRetryAlone(t *testing.T) {
	ssn, closeSession := contentionFixture(2).run(&searchCallbacks{})
	without := placedNodes(ssn.Jobs[searchTestJobID()])
	closeSession()
	require.Empty(t, without, "the search places the job nowhere")

	ssn = contentionFixture(2).execute(t, &searchCallbacks{}, conf.EnableSubJobOrderRetryKey)

	assert.Equal(t, map[string]string{searchTestJob + "-x": rackTreeNode(0, 1, 0), searchTestJob + "-y": rackTreeNode(0, 0, 0)},
		placedNodes(ssn.Jobs[searchTestJobID()]))
}

// The pods of a session are those of the scheduler cache: what a trial writes
// to a pod, its node and where it was nominated, the next session reads. A
// job that the retry does not place is left to the next session as the search
// alone leaves it. Two sessions run on one cache, with one action; the second
// one, which does not try the job again, starts from the same state and ends
// the same whether the first one tried the job again or not.
func TestAllocateOrderRetryBeforeNextSession(t *testing.T) {
	tests := []struct {
		name    string
		fixture func() searchFixture
	}{
		{name: "a job that fits nowhere", fixture: nowhereFixture},
		{name: "a job that fits nowhere, with a SubGroup that was nominated", fixture: nominatedNowhereFixture},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")
				t.Cleanup(framework.CleanupPluginBuilders)
				type session struct{ start, end string }
				second := map[bool]session{}
				for _, retry := range []bool{false, true} {
					fixture := tt.fixture()
					schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
					// One action serves both sessions, as in the scheduler.
					action := New()
					open := func(keys ...string) *framework.Session {
						ssn := framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...))
						if fixture.prepare != nil {
							fixture.prepare(ssn)
						}
						return ssn
					}
					keys := search.keys
					if retry {
						keys = append([]string{conf.EnableSubJobOrderRetryKey}, keys...)
					}

					ssn := open(keys...)
					action.Execute(ssn)
					require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]), "retry=%t", retry)
					retries := 0
					for _, end := range readOrderRetryReport(t, logs.take()).ends {
						retries += end.retries
					}
					require.Equal(t, retry, retries > 0, "trials of the retry in the first session: %d", retries)
					framework.CloseSession(ssn)

					ssn = open(search.keys...)
					start := describeSearchState(ssn)
					action.Execute(ssn)
					second[retry] = session{start: start, end: describeSearchResult(ssn) + "\n" + describeSearchState(ssn)}
					framework.CloseSession(ssn)
					cache.ShutdownMockSchedulerCache(schedulerCache)
				}
				assert.Equal(t, second[false].start, second[true].start, "what the second session starts from")
				assert.Equal(t, second[false].end, second[true].end, "how the second session ends")
			})
		}
	}
}

// recordingStatusUpdater records what the scheduler writes to pods and to
// PodGroups. It also does what the API server and the informers do between
// two sessions: a condition that is written to a pod is put on the pod the
// cache holds, and settle puts the status that was written to a PodGroup into
// the cache, so that a session starts from what the one before it wrote.
type recordingStatusUpdater struct {
	util.FakeStatusUpdater
	mu sync.Mutex
	// pods are the pods the cache holds, by name.
	pods map[string]*v1.Pod
	// podWrites and podGroupWrites are what was written since settle was
	// called last, and statuses the last status written of each PodGroup.
	podWrites, podGroupWrites []string
	statuses                  map[api.JobID]scheduling.PodGroupStatus
}

func newRecordingStatusUpdater(pods []*v1.Pod) *recordingStatusUpdater {
	updater := &recordingStatusUpdater{pods: map[string]*v1.Pod{}, statuses: map[api.JobID]scheduling.PodGroupStatus{}}
	for _, pod := range pods {
		updater.pods[pod.Name] = pod
	}
	return updater
}

func (u *recordingStatusUpdater) UpdatePodStatus(pod *v1.Pod) (*v1.Pod, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	write := fmt.Sprintf("%s: nominated to %q", pod.Name, pod.Status.NominatedNodeName)
	for _, condition := range pod.Status.Conditions {
		if condition.Type == v1.PodScheduled {
			write += fmt.Sprintf(", %s: %s", condition.Reason, condition.Message)
		}
	}
	u.podWrites = append(u.podWrites, write)
	if held := u.pods[pod.Name]; held != nil && held.Status.NominatedNodeName == pod.Status.NominatedNodeName {
		held.Status.Conditions = pod.Status.Conditions
	} else {
		// The cache takes the pod it is given back when the node the pod is
		// nominated to changes.
		u.pods[pod.Name] = pod
	}
	return pod, nil
}

func (u *recordingStatusUpdater) UpdatePodGroup(podGroup *api.PodGroup) (*api.PodGroup, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	write := fmt.Sprintf("%s: %s", podGroup.Name, podGroup.Status.Phase)
	for _, condition := range podGroup.Status.Conditions {
		write += fmt.Sprintf("; %s=%s, %s: %s", condition.Type, condition.Status, condition.Reason, condition.Message)
	}
	u.podGroupWrites = append(u.podGroupWrites, write)
	u.statuses[api.JobID(podGroup.Namespace+"/"+podGroup.Name)] = *podGroup.Status.DeepCopy()
	return podGroup, nil
}

// settle puts the statuses that were written to PodGroups into the cache, and
// returns what was written to pods and to PodGroups since it was called last.
func (u *recordingStatusUpdater) settle(schedulerCache *cache.SchedulerCache) string {
	u.mu.Lock()
	defer u.mu.Unlock()
	schedulerCache.Mutex.Lock()
	for id, status := range u.statuses {
		if job := schedulerCache.Jobs[id]; job != nil && job.PodGroup != nil {
			job.PodGroup.Status = status
		}
	}
	schedulerCache.Mutex.Unlock()
	u.statuses = map[api.JobID]scheduling.PodGroupStatus{}
	sort.Strings(u.podWrites)
	sort.Strings(u.podGroupWrites)
	written := "pods:\n" + strings.Join(u.podWrites, "\n") + "\nPodGroups:\n" + strings.Join(u.podGroupWrites, "\n")
	u.podWrites, u.podGroupWrites = nil, nil
	return written
}

// takeEvents returns the events that were recorded since it was called last.
func takeEvents(recorder *record.FakeRecorder) string {
	var events []string
	for {
		select {
		case event := <-recorder.Events:
			events = append(events, event)
		default:
			sort.Strings(events)
			return strings.Join(events, "\n")
		}
	}
}

// A job that the retry does not place writes what it writes without the
// argument, session after session: the conditions of its pods, the status of
// its PodGroup and the events.
//
// With the unschedulable job cache that holds for the first session, in which
// the job is searched. Without the argument the job is cached then: while the
// cache leaves it out, it is not searched, and its pods report that the pod
// group is not ready, without the reasons of the search. With the argument
// the job was tried again, so it is not cached: it is searched in every
// session and writes what it writes without the cache.
func TestAllocateOrderRetryWritesTheSame(t *testing.T) {
	const sessions = 3
	type session struct {
		written, events string
		leftOut         bool
		retries         int
	}
	tests := []struct {
		name    string
		fixture func() searchFixture
	}{
		{name: "a job that fits nowhere", fixture: nowhereFixture},
		{name: "a job that fits nowhere, with a SubGroup that was nominated", fixture: nominatedNowhereFixture},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")
				t.Cleanup(framework.CleanupPluginBuilders)
				// observe runs the sessions on one scheduler cache.
				observe := func(t *testing.T, jobCache, retry bool) []session {
					fixture := tt.fixture()
					updater := newRecordingStatusUpdater(fixture.pods)
					recorder := &record.FakeRecorder{Events: make(chan string, 1024)}
					schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
					defer cache.ShutdownMockSchedulerCache(schedulerCache)
					schedulerCache.StatusUpdater, schedulerCache.Recorder = updater, recorder
					var options []framework.SessionOption
					if jobCache {
						options = append(options, framework.WithUnschedulableJobCache(unschedulable.NewJobCache(0)))
					}
					keys := search.keys
					if retry {
						keys = append([]string{conf.EnableSubJobOrderRetryKey}, keys...)
					}
					// One action serves the sessions, as in the scheduler.
					action := New()
					var observed []session
					for i := 0; i < sessions; i++ {
						ssn := framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...), options...)
						if fixture.prepare != nil {
							fixture.prepare(ssn)
						}
						job := ssn.Jobs[searchTestJobID()]
						leftOut := job.Skip.Allocate
						action.Execute(ssn)
						placed := placedNodes(job)
						retries := 0
						for _, end := range readOrderRetryReport(t, logs.take()).ends {
							retries += end.retries
						}
						framework.CloseSession(ssn)
						require.Empty(t, placed, "session %d, retry=%t", i, retry)
						observed = append(observed, session{written: updater.settle(schedulerCache), events: takeEvents(recorder), leftOut: leftOut, retries: retries})
					}
					return observed
				}
				withRetry := map[bool][]session{}
				for _, jobCache := range []bool{false, true} {
					t.Run(fmt.Sprintf("unschedulable job cache=%t", jobCache), func(t *testing.T) {
						featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, jobCache)
						without, with := observe(t, jobCache, false), observe(t, jobCache, true)
						withRetry[jobCache] = with

						assert.Contains(t, without[0].written, "hyperNodes available", "the pods report the reasons of the search")
						for i := 0; i < sessions; i++ {
							assert.False(t, with[i].leftOut, "session %d with the argument", i)
							assert.Positive(t, with[i].retries, "trials of the retry in session %d", i)
							assert.Zero(t, without[i].retries, "trials of the retry in session %d without the argument", i)
							searched := !jobCache || i == 0
							assert.Equal(t, !searched, without[i].leftOut, "session %d without the argument", i)
							if searched {
								assert.Equal(t, without[i].written, with[i].written, "what session %d writes", i)
								assert.Equal(t, without[i].events, with[i].events, "the events of session %d", i)
							}
						}
						if jobCache {
							assert.Contains(t, without[1].written, "pod group is not ready")
							assert.NotContains(t, without[1].written, "hyperNodes available")
						}
					})
				}
				require.Len(t, withRetry[false], sessions)
				require.Len(t, withRetry[true], sessions)
				for i := 0; i < sessions; i++ {
					assert.Equal(t, withRetry[false][i].written, withRetry[true][i].written, "what session %d writes with the argument, with and without the cache", i)
					assert.Equal(t, withRetry[false][i].events, withRetry[true][i].events, "the events of session %d with the argument, with and without the cache", i)
				}
			})
		}
	}
}

// podLeftFixture returns a job that the retry places with a pod left. One
// zone has three racks of one node with 8 CPUs: the first has 2 CPUs free and
// is the only one of pool a, the second is empty, and the third has 5 CPUs
// free. The job has two SubGroups that need a rack: one pod of 2 CPUs that
// may use any node, x, and two pods of 2 CPUs that select pool a, y1 and y2,
// of which the SubGroup is placed with one. The job needs two pods. x is
// handled first and takes the first rack, which is the fullest one, so the
// other SubGroup has no room. With that SubGroup first, y1 takes the first
// rack and x another one: the job is ready, and y2 has no room in the rack of
// its SubGroup.
func podLeftFixture() searchFixture {
	tree, occupants := retryTestTree("8", []int{6, 0, 3}, map[int]string{0: "a"})
	return retryTestFixture(tree, retryTestJob(2, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)), []*v1.Pod{
		retryTestPod("x", retryTestWorkers, 0, "2", ""),
		retryTestPod("y1", retryTestWorkers, 1, "2", "a"), retryTestPod("y2", retryTestWorkers, 1, "2", "a"),
	}, occupants)
}

// The argument can be switched off while a job that the retry placed has a
// pod left: the pod is searched, and reports, as with the argument.
//
// The retry places the job of podLeftFixture without y2. The next session
// finds no room for y2, with the argument and without it, and makes no trial
// of the retry: the SubGroup of y2 is the only one with a pod to place.
func TestAllocateOrderRetrySwitchedOff(t *testing.T) {
	for _, search := range retryTestSearches {
		t.Run(search.name, func(t *testing.T) {
			logs := collectLogs(t, "4")
			t.Cleanup(framework.CleanupPluginBuilders)
			withRetry := append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)
			second := map[bool]string{}
			for _, retry := range []bool{false, true} {
				fixture := podLeftFixture()
				updater := newRecordingStatusUpdater(fixture.pods)
				schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
				schedulerCache.StatusUpdater = updater
				action := New()

				ssn := framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(withRetry...))
				action.Execute(ssn)
				placed := placedNodes(ssn.Jobs[searchTestJobID()])
				framework.CloseSession(ssn)
				require.Len(t, placed, 2, "the retry places the job with a pod left")
				require.NotContains(t, placed, searchTestJob+"-y2")
				updater.settle(schedulerCache)
				logs.take()

				keys := search.keys
				if retry {
					keys = withRetry
				}
				ssn = framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...))
				action.Execute(ssn)
				for candidate, end := range readOrderRetryReport(t, logs.take()).ends {
					assert.Zero(t, end.retries, "trials of the retry in %s, retry=%t", candidate, retry)
				}
				result := describeSearchResult(ssn) + "\n" + describeSearchState(ssn)
				framework.CloseSession(ssn)
				second[retry] = result + "\n" + updater.settle(schedulerCache)
				cache.ShutdownMockSchedulerCache(schedulerCache)
			}
			assert.Contains(t, second[true], "task "+searchTestJob+"-y2: ")
			assert.Equal(t, second[true], second[false], "the session after the retry, with the argument and without it")
		})
	}
}

// With the unschedulable job cache, a pod that is left of a job the retry
// placed is recorded as a pod that the search leaves: with the nodes of the
// trial that is kept. The cache leaves the pod out until one of these nodes
// changes.
//
// The retry places the job of podLeftFixture without y2, which has no room on
// the node of the first rack. When the pod that uses that node ends, y2 is
// searched and placed there; when a pod of another rack ends, y2 is left out
// as before. With the fit bound the record does not name the node: the job is
// kept out of the cache, or recorded with a rejection that names no node. y2
// is then searched more often, and is placed all the same when the node has
// room.
func TestAllocateOrderRetryWakesPodLeft(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	y2 := searchTestJob + "-y2"
	tests := []struct {
		name string
		// ends is the rack of the pod that ends.
		ends     int
		wantWake bool
	}{
		{name: "the pod on the node that was recorded ends", ends: 0, wantWake: true},
		{name: "a pod of another rack ends", ends: 2},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				t.Cleanup(framework.CleanupPluginBuilders)
				fixture := podLeftFixture()
				schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
				defer cache.ShutdownMockSchedulerCache(schedulerCache)
				jobCache := unschedulable.NewJobCache(0)
				action := New()
				// session runs a session and returns whether the cache left
				// y2 out of it, and the nodes of the pods of the job.
				session := func() (bool, map[string]string) {
					ssn := framework.OpenSession(schedulerCache, searchTestTiers(),
						searchConfiguration(append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...), framework.WithUnschedulableJobCache(jobCache))
					defer framework.CloseSession(ssn)
					job := ssn.Jobs[searchTestJobID()]
					leftOut := false
					for id := range job.Skip.Tasks {
						if task := job.Tasks[id]; task != nil && task.Name == y2 {
							leftOut = true
						}
					}
					action.Execute(ssn)
					return leftOut || job.Skip.Allocate, placedNodes(job)
				}

				leftOut, placed := session()
				require.False(t, leftOut)
				require.Len(t, placed, 2, "the retry places the job with a pod left")
				require.Equal(t, rackTreeNode(0, 0, 0), placed[searchTestJob+"-y1"])

				named := !slices.Contains(search.keys, conf.EnableHyperNodeFitBoundKey)
				leftOut, placed = session()
				if named {
					require.True(t, leftOut, "the pod left is recorded")
				}
				require.Len(t, placed, 2)

				for _, pod := range fixture.pods {
					if pod.Name == "occupant-"+rackTreeNode(0, tt.ends, 0) {
						schedulerCache.DeletePod(pod)
						jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
					}
				}

				leftOut, placed = session()
				if tt.wantWake {
					assert.False(t, leftOut)
					assert.Equal(t, rackTreeNode(0, 0, 0), placed[y2])
				} else {
					assert.Equal(t, named, leftOut)
					assert.NotContains(t, placed, y2)
				}
			})
		}
	}
}

// describeOutcome tells what a session did for a job: it is bound, with the
// number of its pods that are, it waits, with the numbers of its pods that
// are allocated and of those that wait for resources being released, or
// nothing of it is placed.
func describeOutcome(job *api.JobInfo) string {
	bound, allocated, pipelined := len(job.TaskStatusIndex[api.Binding]), len(job.TaskStatusIndex[api.Allocated]), len(job.TaskStatusIndex[api.Pipelined])
	switch {
	case bound+allocated+pipelined == 0:
		return "nothing"
	case allocated+pipelined == 0:
		return fmt.Sprintf("bound: %d", bound)
	case bound == 0:
		return fmt.Sprintf("waiting: %d allocated, %d pipelined", allocated, pipelined)
	}
	return fmt.Sprintf("%d bound, %d allocated, %d pipelined", bound, allocated, pipelined)
}

// What a job that was tried again leaves to a job that is handled after it in
// the session.
//
// A job that the retry places uses nodes the later job would have used: the
// job of contentionFixture is handled first, and x takes the second rack with
// the retry, which the pod of the later job needs as a whole. That is also so
// when the retry only leaves the job waiting: in the job of
// secondRackInUseFixture, y is allocated in the first rack and x waits for the
// second one, which a pod that is terminating uses. The later job has one pod
// for the room that y takes: without the argument it is bound, with it
// neither job is. A job that the retry does not place leaves what the search
// alone leaves: after the job of nowhereFixture, the later job is placed on
// the same node as without the retry, both jobs and their pods report the
// same, and the nodes and the plugins hold the pod of the later job only.
func TestAllocateOrderRetryBeforeLaterJob(t *testing.T) {
	const (
		later   = "later"
		nothing = "nothing"
	)
	tests := []struct {
		name    string
		fixture func() searchFixture
		// laterCPU are the CPUs the pod of the later job requests, and
		// laterPool the pool it selects.
		laterCPU, laterPool string
		// want is what the session does for the job and for the later job,
		// without the retry and with it.
		want map[bool]map[string]string
		// wantSame tells that the session ends the same with the retry as
		// without it.
		wantSame bool
	}{
		{
			name:     "a job that the retry places",
			fixture:  func() searchFixture { return contentionFixture(2) },
			laterCPU: "4",
			want: map[bool]map[string]string{
				false: {searchTestJob: nothing, later: "bound: 1"},
				true:  {searchTestJob: "bound: 2", later: nothing},
			},
		},
		{
			name:      "a job that the retry leaves waiting",
			fixture:   func() searchFixture { return secondRackInUseFixture(true, false) },
			laterCPU:  "1",
			laterPool: "a",
			want: map[bool]map[string]string{
				false: {searchTestJob: nothing, later: "bound: 1"},
				true:  {searchTestJob: "waiting: 1 allocated, 1 pipelined", later: nothing},
			},
		},
		{
			name:     "a job that the retry does not place",
			fixture:  nowhereFixture,
			laterCPU: "4",
			want: map[bool]map[string]string{
				false: {searchTestJob: nothing, later: "bound: 1"},
				true:  {searchTestJob: nothing, later: "bound: 1"},
			},
			wantSame: true,
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")
				results, states := map[bool]string{}, map[bool]string{}
				for _, retry := range []bool{false, true} {
					fixture := tt.fixture()
					fixture.podGroups = append(fixture.podGroups, util.BuildPodGroupWithNetWorkTopologies(later, searchTestNamespace, "", searchTestQueue, 1, nil,
						schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier))
					var selector map[string]string
					if tt.laterPool != "" {
						selector = map[string]string{retryTestPoolLabel: tt.laterPool}
					}
					fixture.pods = append(fixture.pods,
						util.BuildPod(searchTestNamespace, later, "", v1.PodPending, api.BuildResourceList(tt.laterCPU, "1Gi"), later, nil, selector))
					keys := search.keys
					if retry {
						keys = append([]string{conf.EnableSubJobOrderRetryKey}, keys...)
					}
					callbacks := &searchCallbacks{}

					ssn := fixture.execute(t, callbacks, keys...)

					outcomes, held := map[string]string{}, 0
					for _, job := range ssn.Jobs {
						if job.Name == searchTestOccupantJob {
							continue
						}
						outcomes[job.Name] = describeOutcome(job)
						for _, status := range []api.TaskStatus{api.Binding, api.Allocated, api.Pipelined} {
							held += len(job.TaskStatusIndex[status])
						}
					}
					assert.Equal(t, tt.want[retry], outcomes, "retry=%t", retry)
					counts := callbacks.counts()
					assert.EqualValues(t, held, counts.allocates-counts.deallocates, "pods that the plugins saw allocated and not deallocated, retry=%t", retry)
					retries := 0
					for _, end := range readOrderRetryReport(t, logs.take()).ends {
						retries += end.retries
					}
					assert.Equal(t, retry, retries > 0, "trials of the retry: %d", retries)
					results[retry], states[retry] = describeSearchResult(ssn), describeSearchState(ssn)
				}
				if tt.wantSame {
					assert.Equal(t, results[false], results[true])
					assert.Equal(t, states[false], states[true])
				}
			})
		}
	}
}

// A SubGroup is not placed in a rack that a plugin scores negative infinity,
// in a trial of the retry as little as in the search. The retry places the job
// of contentionFixture with x in the second rack, the only one with room for x
// once y is in the first. The job stays unplaced when that rack has such a
// score.
func TestAllocateOrderRetryWithUnusableScore(t *testing.T) {
	tests := []struct {
		name string
		// scores are the scores of the plugin, by HyperNode.
		scores map[string]float64
		want   map[string]string
	}{
		{
			name:   "the second rack has a score that can be used",
			scores: map[string]float64{rackTreeRack(0, 1): -1},
			want:   map[string]string{searchTestJob + "-x": rackTreeNode(0, 1, 0), searchTestJob + "-y": rackTreeNode(0, 0, 0)},
		},
		{
			name:   "the second rack is scored negative infinity",
			scores: map[string]float64{rackTreeRack(0, 1): math.Inf(-1)},
			want:   map[string]string{},
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				callbacks := &searchCallbacks{scores: tt.scores}

				ssn := contentionFixture(2).execute(t, callbacks, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				assert.Equal(t, tt.want, placedNodes(ssn.Jobs[searchTestJobID()]))
			})
		}
	}
}
