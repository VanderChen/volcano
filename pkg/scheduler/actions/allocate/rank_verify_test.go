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
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/kubernetes/pkg/features"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	grouptopologyaffinity "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestSortRankedHyperNodes(t *testing.T) {
	const jobID = api.JobID("ns/job")
	ranked := func(scores map[string]float64) []rankedHyperNode {
		candidates := make([]rankedHyperNode, 0, len(scores))
		for _, name := range sets.List(sets.KeySet(scores)) {
			candidates = append(candidates, rankedHyperNode{hyperNode: &api.HyperNodeInfo{Name: name}, score: scores[name]})
		}
		return candidates
	}
	names := func(candidates []rankedHyperNode) []string {
		result := make([]string, 0, len(candidates))
		for _, candidate := range candidates {
			result = append(result, candidate.hyperNode.Name)
		}
		return result
	}
	tied := map[string]float64{"zone-0-rack-0": 5, "zone-0-rack-1": 5, "zone-0-rack-2": 5, "zone-0-rack-3": 5}
	withBetterAndWorse := map[string]float64{"zone-0-rack-low": 1, "zone-0-rack-high": 9}
	for name, score := range tied {
		withBetterAndWorse[name] = score
	}

	tests := []struct {
		name   string
		scores map[string]float64
		// wantFirst and wantLast are the candidates every order must begin and end with.
		wantFirst string
		wantLast  string
	}{
		{
			name:      "higher scores come first",
			scores:    map[string]float64{"low": 1, "high": 3, "middle": 2},
			wantFirst: "high",
			wantLast:  "low",
		},
		{
			name:      "equally scored candidates stay between the better and the worse ones",
			scores:    withBetterAndWorse,
			wantFirst: "zone-0-rack-high",
			wantLast:  "zone-0-rack-low",
		},
	}
	for _, tt := range tests {
		for _, deterministic := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/deterministic=%t", tt.name, deterministic), func(t *testing.T) {
				action := New()
				if deterministic {
					action = newTieTestAction(nil, jobID, 0)
				}
				candidates := ranked(tt.scores)
				action.sortRankedHyperNodes(candidates, string(jobID), jobID)
				order := names(candidates)
				require.Len(t, order, len(tt.scores))
				assert.Equal(t, tt.wantFirst, order[0])
				assert.Equal(t, tt.wantLast, order[len(order)-1])
				assert.ElementsMatch(t, sets.List(sets.KeySet(tt.scores)), order)
			})
		}
	}

	order := func(action *Action, unit string) string {
		candidates := ranked(tied)
		action.sortRankedHyperNodes(candidates, unit, jobID)
		return strings.Join(names(candidates), ",")
	}
	t.Run("equally scored candidates follow the tie order of the unit", func(t *testing.T) {
		tieOrder := newTieOrder(string(jobID), 0)
		want := sets.List(sets.KeySet(tied))
		sort.Slice(want, func(i, j int) bool { return tieOrder.less(want[i], want[j]) })
		assert.Equal(t, strings.Join(want, ","), order(newTieTestAction(nil, jobID, 0), string(jobID)))
	})
	// orders collects the order of the tied candidates for every sample.
	orders := func(order func(sample int) string) sets.Set[string] {
		result := sets.New[string]()
		for sample := 0; sample < tieTestSamples; sample++ {
			result.Insert(order(sample))
		}
		return result
	}
	t.Run("units differ in the order of equally scored candidates", func(t *testing.T) {
		got := orders(func(sample int) string {
			return order(newTieTestAction(nil, jobID, 0), fmt.Sprintf("%s/worker-%d", jobID, sample))
		})
		assert.Greater(t, got.Len(), 1)
	})
	t.Run("a unit orders equally scored candidates differently in some later round", func(t *testing.T) {
		got := orders(func(sample int) string { return order(newTieTestAction(nil, jobID, uint32(sample)), string(jobID)) })
		assert.Greater(t, got.Len(), 1)
	})
	// Four candidates have 24 orders, so random orders agree in all samples
	// even less often than random choices among the four candidates do.
	t.Run("equally scored candidates are in random order without the tie-break", func(t *testing.T) {
		got := orders(func(int) string { return order(New(), string(jobID)) })
		assert.Greater(t, got.Len(), 1)
	})
}

// A job with SubGroups ranks a zone by the sum of the scores that its SubGroups
// with pods to place give the zone when they are asked about it on its own.
func TestRankHyperNodesForSubGroupJob(t *testing.T) {
	const (
		subGroups        = 2
		tasksPerSubGroup = 2
	)
	type scored struct {
		hyperNode string
		score     float64
	}
	// The plugin that scores gives a zone another score when it is asked about
	// several zones at once.
	scoresTogether := map[string]float64{rackTreeZone(0): 9, rackTreeZone(1): 0, rackTreeZone(2): 0}
	scoresAlone := map[string]float64{rackTreeZone(0): 1, rackTreeZone(1): 3, rackTreeZone(2): 2}

	tests := []struct {
		name  string
		zones int
		// scoresAlone are the scores a zone gets from every SubGroup.
		scoresAlone map[string]float64
		unscorable  []string
		// running lists the SubGroups whose pods run already.
		running []int
		// outside is the number of pending pods that belong to no SubGroup.
		outside int
		// want lists the zones in rank order with their scores. It is nil
		// when the zones cannot be ranked.
		want []scored
		// wantScorings is the number of times the plugins are asked for scores.
		wantScorings int64
	}{
		{
			name:         "every SubGroup scores every zone",
			zones:        3,
			scoresAlone:  scoresAlone,
			want:         []scored{{rackTreeZone(1), 6}, {rackTreeZone(2), 4}, {rackTreeZone(0), 2}},
			wantScorings: 3 * subGroups,
		},
		{
			name:         "a SubGroup without pods to place does not count",
			zones:        3,
			scoresAlone:  scoresAlone,
			running:      []int{1},
			want:         []scored{{rackTreeZone(1), 3}, {rackTreeZone(2), 2}, {rackTreeZone(0), 1}},
			wantScorings: 3,
		},
		{
			name:         "the pods outside the SubGroups count together",
			zones:        3,
			scoresAlone:  scoresAlone,
			outside:      2,
			want:         []scored{{rackTreeZone(1), 9}, {rackTreeZone(2), 6}, {rackTreeZone(0), 3}},
			wantScorings: 3 * (subGroups + 1),
		},
		{
			name:        "a single zone is not scored",
			zones:       1,
			scoresAlone: scoresAlone,
			want:        []scored{{rackTreeZone(0), 0}},
		},
		{
			// The zones are scored in the order of their names, up to the one
			// that fails.
			name:         "the plugins fail to score a zone",
			zones:        3,
			scoresAlone:  scoresAlone,
			unscorable:   []string{rackTreeZone(1)},
			wantScorings: subGroups + 1,
		},
		{
			name:         "a zone scores negative infinity",
			zones:        3,
			scoresAlone:  map[string]float64{rackTreeZone(0): 1, rackTreeZone(1): math.Inf(-1), rackTreeZone(2): 2},
			wantScorings: subGroups + 1,
		},
		{
			// Positive infinity is a score like any other.
			name:         "a zone scores positive infinity",
			zones:        3,
			scoresAlone:  map[string]float64{rackTreeZone(0): 1, rackTreeZone(1): math.Inf(1), rackTreeZone(2): 2},
			want:         []scored{{rackTreeZone(1), math.Inf(1)}, {rackTreeZone(2), 4}, {rackTreeZone(0), 2}},
			wantScorings: 3 * subGroups,
		},
	}
	// open returns the action and what it ranks for the job of the fixture.
	open := func(t *testing.T, fixture searchFixture, callbacks *searchCallbacks, zones int) (*Action, *api.JobInfo, *JobWorksheet, []*api.HyperNodeInfo) {
		// Only the plugin of the callbacks scores, so that the sums are known.
		fixture.tiers = []conf.Tier{
			{Plugins: []conf.PluginOption{searchGangOption()}},
			{Plugins: []conf.PluginOption{searchCounterOption()}},
		}
		ssn, test := fixture.open(callbacks)
		t.Cleanup(test.Close)
		action := newTieTestAction(ssn, searchTestJobID(), 0)
		job := ssn.Jobs[searchTestJobID()]
		candidates := make([]*api.HyperNodeInfo, 0, zones)
		for zone := 0; zone < zones; zone++ {
			candidates = append(candidates, ssn.HyperNodes[rackTreeZone(zone)])
		}
		return action, job, action.organizeJobWorksheet(job), candidates
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree(slices.Repeat([]int{1}, tt.zones), 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestSubGroupJob(subGroups, tasksPerSubGroup, api.BuildResourceList("1", "1Gi"))
			for _, pod := range pods {
				for _, group := range tt.running {
					if pod.Labels[searchTestRoleLabel] == fmt.Sprintf("worker-%d", group) {
						pod.Spec.NodeName, pod.Status.Phase = rackTreeNode(0, 0, 0), v1.PodRunning
					}
				}
			}
			for i := 0; i < tt.outside; i++ {
				pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-outside-%d", searchTestJob, i), "", v1.PodPending,
					api.BuildResourceList("1", "1Gi"), searchTestJob, nil, nil))
			}
			callbacks := &searchCallbacks{scores: scoresTogether, scoresAlone: tt.scoresAlone, unscorable: sets.New(tt.unscorable...)}
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			action, job, worksheet, candidates := open(t, fixture, callbacks, tt.zones)

			ranked, ok := action.rankHyperNodesForSubGroupJob(job, worksheet, candidates)

			var got []scored
			for _, candidate := range ranked {
				got = append(got, scored{candidate.hyperNode.Name, candidate.score})
			}
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.want != nil, ok)
			assert.Equal(t, tt.wantScorings, callbacks.counts().hyperNodeOrders)
		})
	}

	t.Run("equally scored zones follow the tie order of the job", func(t *testing.T) {
		const zones = 4
		tree := newRackTree(slices.Repeat([]int{1}, zones), 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
		podGroup, pods := searchTestSubGroupJob(subGroups, tasksPerSubGroup, api.BuildResourceList("1", "1Gi"))
		fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
		action, job, worksheet, candidates := open(t, fixture, &searchCallbacks{}, zones)
		tieOrder := newTieOrder(string(job.UID), 0)
		want := sets.List(tree.byTier[searchTestZoneTier])
		sort.Slice(want, func(i, j int) bool { return tieOrder.less(want[i], want[j]) })

		ranked, ok := action.rankHyperNodesForSubGroupJob(job, worksheet, candidates)

		require.True(t, ok)
		got := make([]string, 0, len(ranked))
		for _, candidate := range ranked {
			got = append(got, candidate.hyperNode.Name)
		}
		assert.Equal(t, want, got)
	})
}

// describeSearchResult lists, for every job of the session, where its tasks
// were placed and what is reported for the job and for each of its tasks.
func describeSearchResult(ssn *framework.Session) string {
	var lines []string
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		lines = append(lines, fmt.Sprintf("job %s: placed %s; %s", id, describePlacement(job), job.FitError()))
		tasks := make([]*api.TaskInfo, 0, len(job.Tasks))
		for _, task := range job.Tasks {
			tasks = append(tasks, task)
		}
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].Name < tasks[j].Name })
		for _, task := range tasks {
			reason, message, _ := job.TaskSchedulingReason(task.UID)
			lines = append(lines, fmt.Sprintf("  task %s: %s: %s", task.Name, reason, message))
		}
	}
	return strings.Join(lines, "\n")
}

// Ranking the HyperNodes and keeping the first trial that works leads to the
// same result as trying all of them and replaying the best one: the same tasks
// on the same nodes, and the same messages for what could not be placed. The
// deterministic tie-break makes the two searches comparable.
func TestAllocateRankVerifyMatchesTryingAllHyperNodes(t *testing.T) {
	for _, tt := range searchBenchTestCases() {
		t.Run(tt.name, func(t *testing.T) {
			results := map[bool]string{}
			counts := map[bool]searchCallbackCounts{}
			for _, rankVerify := range []bool{false, true} {
				keys := []string{conf.EnableDeterministicTieBreakKey}
				if rankVerify {
					keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
				}
				fixture := newSearchBenchFixture(t, tt.shape, tt.workload)
				ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(keys...))
				New().Execute(ssn)
				require.Equal(t, tt.workload.placeableTasks(), countPlacedTasks(fixture.placedNodes(ssn)), "rankVerify=%t", rankVerify)
				results[rankVerify] = describeSearchResult(ssn)
				counts[rankVerify] = fixture.callbacks.counts()
				framework.CloseSession(ssn)
				cache.ShutdownMockSchedulerCache(fixture.cache)
			}

			assert.Equal(t, results[false], results[true])
			if tt.workload.fails() {
				// Every HyperNode is tried once by either search.
				assert.Equal(t, counts[false].taskAttempts, counts[true].taskAttempts)
				return
			}
			if tt.workload.subGroups > 0 {
				// A job with SubGroups is still tried in every candidate; only
				// the candidates of its SubGroups are ranked.
				assert.LessOrEqual(t, counts[true].taskAttempts, counts[false].taskAttempts)
				return
			}
			assert.Less(t, counts[true].taskAttempts, counts[false].taskAttempts, "fewer HyperNodes are tried")
			// The trial that places a job is kept.
			assert.Equal(t, int64(tt.workload.placeableTasks()), counts[true].allocates)
			assert.Zero(t, counts[true].deallocates)
		})
	}
}

// searchTestTask builds a pending pod of the job of the search tests.
func searchTestTask(name, cpu, role string, labels, selector map[string]string) *v1.Pod {
	podLabels := map[string]string{searchTestRoleLabel: role}
	for key, value := range labels {
		podLabels[key] = value
	}
	return util.BuildPod(searchTestNamespace, searchTestJob+"-"+name, "", v1.PodPending, api.BuildResourceList(cpu, "1Gi"), searchTestJob,
		podLabels, selector)
}

// What is reported for a task that is left pending, with either search.
//
// When a job without SubGroups is placed, the kept trial ends its search, and
// the tasks that trial did not place report why they do not fit the chosen
// HyperNode. The search that tries all reports for them what the last trial by
// name left: the reasons of another HyperNode, or a node of another HyperNode
// the task was placed on in a trial that was discarded.
//
// When nothing is placed, both searches report the same.
func TestAllocateRankVerifyLeftoverTasks(t *testing.T) {
	const (
		racks = 3
		task0 = searchTestJob + "-task-0"
		task1 = searchTestJob + "-task-1"
		task2 = searchTestJob + "-task-2"
	)
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	rackJob := func(minMember int32, tier int) *schedulingv1beta1.PodGroup {
		return util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, minMember, nil,
			schedulingv1beta1.PodGroupInqueue, "hard", tier)
	}
	insufficientCPU := func(rack, nodes int) string {
		return fmt.Sprintf("Node: In hyperNode %s: 0/%d nodes are unavailable: %d Insufficient cpu.", rackTreeRack(0, rack), nodes, nodes)
	}
	placedOn := func(rack int) string {
		return "can possibly be assigned to " + rackTreeRack(0, rack) + "-node-"
	}
	type report struct{ reason, message string }

	tests := []struct {
		name         string
		nodesPerRack int
		// usedCPU lists the CPUs in use on the nodes of every rack.
		usedCPU [racks][]int
		// racksWithoutMemory lists racks whose nodes are left with less memory
		// than a task requests, and no CPU in use.
		racksWithoutMemory []int
		podGroup           *schedulingv1beta1.PodGroup
		pods               []*v1.Pod
		// wantPlaced maps the tasks that are placed to their rack, and
		// wantHyperNode is the HyperNode the job is allocated to.
		wantPlaced    map[string]string
		wantHyperNode string
		// leftover is the task whose report is checked. want holds its reason
		// and a part of its message, by whether the HyperNodes are ranked.
		leftover string
		want     map[bool]report
	}{
		{
			// The chosen rack is the fullest. No node of any rack has room
			// for the large task, which is tried first in every rack.
			name:          "the task fits no rack, and the chosen rack is not the last one by name",
			nodesPerRack:  2,
			usedCPU:       [racks][]int{{4, 4}, {3, 3}, {3, 3}},
			podGroup:      rackJob(1, searchTestRackTier),
			pods:          []*v1.Pod{searchTestTask("task-0", "6", "large", nil, nil), searchTestTask("task-1", "2", "small", nil, nil)},
			wantPlaced:    map[string]string{task1: rackTreeRack(0, 0)},
			wantHyperNode: rackTreeRack(0, 0),
			leftover:      task0,
			want: map[bool]report{
				false: {api.PodReasonUnschedulable, insufficientCPU(2, 2)},
				true:  {api.PodReasonUnschedulable, insufficientCPU(0, 2)},
			},
		},
		{
			// The second rack scores highest: its first node has room for
			// the large task, and then no node has room for a small one, so
			// the job is not ready there. The first rack has room for the two
			// small tasks only and is chosen. The last rack is empty.
			name:          "the task was placed by the trial of a better-scored rack that failed",
			nodesPerRack:  4,
			usedCPU:       [racks][]int{{4, 4, 6, 6}, {3, 6, 6, 6}, {}},
			podGroup:      rackJob(2, searchTestRackTier),
			pods:          []*v1.Pod{searchTestTask("task-0", "5", "large", nil, nil), searchTestTask("task-1", "3", "small", nil, nil), searchTestTask("task-2", "3", "small", nil, nil)},
			wantPlaced:    map[string]string{task1: rackTreeRack(0, 0), task2: rackTreeRack(0, 0)},
			wantHyperNode: rackTreeRack(0, 0),
			leftover:      task0,
			want: map[bool]report{
				false: {api.PodReasonSchedulable, placedOn(2)},
				true:  {api.PodReasonUnschedulable, insufficientCPU(0, 4)},
			},
		},
		{
			// The job is ready with the small task and is tried again for the
			// large one, which fits no rack of the zone and not the zone: the
			// trials place nothing, although the job is ready, and none of
			// them is kept.
			name:          "the task is tried after the job is placed, in a search that places nothing",
			nodesPerRack:  2,
			usedCPU:       [racks][]int{{4, 4}, {3, 3}, {3, 3}},
			podGroup:      rackJob(1, searchTestZoneTier),
			pods:          []*v1.Pod{searchTestTask("task-0", "2", "small", nil, nil), searchTestTask("task-1", "6", "large", nil, nil)},
			wantPlaced:    map[string]string{task0: rackTreeRack(0, 0)},
			wantHyperNode: rackTreeRack(0, 0),
			leftover:      task1,
			want: map[bool]report{
				false: {api.PodReasonUnschedulable, "Node: In hyperNode " + rackTreeZone(0) + ": 0/6 nodes are unavailable: 6 Insufficient cpu."},
				true:  {api.PodReasonUnschedulable, "Node: In hyperNode " + rackTreeZone(0) + ": 0/6 nodes are unavailable: 6 Insufficient cpu."},
			},
		},
		{
			// The first SubGroup is ready with two of its three tasks in the
			// second rack, after the first rack placed its large task and
			// failed. The second SubGroup fits nowhere, so the job fails, and
			// the large task still reports the node of the first rack.
			name:         "the SubGroup of the task is placed, and then the job fails",
			nodesPerRack: 2,
			usedCPU:      [racks][]int{{2, 7}, {4, 4}, {7, 7}},
			podGroup: util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{
					util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)}),
			pods: []*v1.Pod{
				searchTestTask("task-0", "6", "large", map[string]string{tieTestGroupLabel: "0"}, nil),
				searchTestTask("task-1", "2", "small", map[string]string{tieTestGroupLabel: "0"}, nil),
				searchTestTask("task-2", "2", "small", map[string]string{tieTestGroupLabel: "0"}, nil),
				searchTestTask("task-3", "8", "whole", map[string]string{tieTestGroupLabel: "1"}, nil),
				searchTestTask("task-4", "8", "whole", map[string]string{tieTestGroupLabel: "1"}, nil),
			},
			leftover: task0,
			want: map[bool]report{
				false: {api.PodReasonSchedulable, placedOn(0)},
				true:  {api.PodReasonSchedulable, placedOn(0)},
			},
		},
		{
			// The last rack is the fullest, so it is ranked first: it places
			// the first task and has no room for the second one. The other
			// racks lack the memory for the first task. What is reported is
			// what the last rack by name left, whenever it was tried.
			name:               "the SubGroup of the task fits no rack, and the racks fail for different tasks",
			nodesPerRack:       4,
			usedCPU:            [racks][]int{{}, {}, {4, 6, 6, 6}},
			racksWithoutMemory: []int{0, 1},
			podGroup: util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{
					util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)}),
			pods: []*v1.Pod{
				searchTestTask("task-0", "4", "worker", map[string]string{tieTestGroupLabel: "0"}, nil),
				searchTestTask("task-1", "4", "worker", map[string]string{tieTestGroupLabel: "0"}, nil),
			},
			leftover: task0,
			want: map[bool]report{
				false: {api.PodReasonSchedulable, placedOn(2)},
				true:  {api.PodReasonSchedulable, placedOn(2)},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := map[bool]string{}
			for _, rankVerify := range []bool{false, true} {
				tree := newRackTree([]int{racks}, tt.nodesPerRack, nodeResources)
				pods := make([]*v1.Pod, 0, len(tt.pods))
				for _, pod := range tt.pods {
					pods = append(pods, pod.DeepCopy())
				}
				for rack, used := range tt.usedCPU {
					pods = append(pods, searchTestOccupants(0, rack, used)...)
				}
				for _, rack := range tt.racksWithoutMemory {
					// Such a node keeps half a Gi, so that the rack has the
					// memory the tasks ask for in total.
					for node := 0; node < tt.nodesPerRack; node++ {
						pods = append(pods, searchTestOccupant(rackTreeNode(0, rack, node), api.BuildResourceList("0", "15872Mi")))
					}
				}
				keys := []string{conf.EnableDeterministicTieBreakKey}
				if rankVerify {
					keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
				}
				fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{tt.podGroup.DeepCopy()}, pods: pods}
				ssn := fixture.execute(t, &searchCallbacks{}, keys...)

				job := ssn.Jobs[searchTestJobID()]
				placed := map[string]string{}
				for task, node := range placedNodes(job) {
					placed[task] = tree.rackOfNode[node]
				}
				if len(tt.wantPlaced) == 0 {
					assert.Empty(t, placed, "rankVerify=%t", rankVerify)
				} else {
					assert.Equal(t, tt.wantPlaced, placed, "rankVerify=%t", rankVerify)
				}
				assert.Equal(t, tt.wantHyperNode, job.AllocatedHyperNode, "rankVerify=%t", rankVerify)
				reported := false
				for _, task := range job.Tasks {
					if task.Name != tt.leftover {
						continue
					}
					reported = true
					reason, message, _ := job.TaskSchedulingReason(task.UID)
					assert.Equal(t, tt.want[rankVerify].reason, reason, "rankVerify=%t", rankVerify)
					assert.Contains(t, message, tt.want[rankVerify].message, "rankVerify=%t", rankVerify)
				}
				require.True(t, reported, "the job has no task %s", tt.leftover)
				results[rankVerify] = describeSearchResult(ssn)
			}
			if tt.want[false] == tt.want[true] {
				assert.Equal(t, results[false], results[true], "the two searches report the same for every task")
			}
		})
	}
}

// Which of several HyperNodes a job or SubGroup gets where the preference of
// network-topology-aware for HyperNodes a unit already uses is involved, over
// job names that each have their own tie order.
//
// network-topology-aware prefers, among the candidates it scores together and
// that tie at the top, the one in which the unit already runs tasks.
//
// A job without SubGroups is scored in each candidate on its own by either
// search, so that preference never applies: two equally full racks tie although
// the job runs a task in one of them, and both searches choose the same one.
//
// A SubGroup is scored in its candidates together, so the preference applies,
// and its ties are ordered by the SubGroup, not by the job. The search that
// tries all scores the candidates the SubGroup fits; the ranked search scores
// all of them beforehand. Which candidates tie at the top therefore differs:
// when a candidate that the SubGroup does not fit scores highest, the
// preference applies in the first search only; when candidates that it does not
// fit tie with the one it fits, the preference applies in the ranked search
// only.
func TestAllocateRankVerifyTiedRacks(t *testing.T) {
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	request := api.BuildResourceList("1", "1Gi")

	tests := []struct {
		name string
		// build returns the session of a job with a pending task named
		// <job>-pending.
		build func(job string) searchFixture
		// wantTryingAll and wantRanked are the racks the pending task is
		// placed in over the job names, by either search; its zones when
		// zones is set.
		zones         bool
		wantTryingAll []string
		wantRanked    []string
		// wantSame tells that both searches choose the same rack for every job.
		wantSame bool
	}{
		{
			// One node per rack: the job uses 1 CPU in its rack, an occupant 1
			// in the other one.
			name: "a job without SubGroups",
			build: func(job string) searchFixture {
				tree := newRackTree([]int{2}, 1, nodeResources)
				podGroup := util.BuildPodGroupWithNetWorkTopologies(job, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier)
				labels := map[string]string{searchTestRoleLabel: "worker"}
				pods := []*v1.Pod{
					util.BuildPod(searchTestNamespace, job+"-running", rackTreeNode(0, 0, 0), v1.PodRunning, request, job, labels, nil),
					util.BuildPod(searchTestNamespace, job+"-pending", "", v1.PodPending, request, job, labels, nil),
				}
				pods = append(pods, searchTestOccupants(0, 1, []int{1})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			wantTryingAll: []string{rackTreeRack(0, 0), rackTreeRack(0, 1)},
			wantRanked:    []string{rackTreeRack(0, 0), rackTreeRack(0, 1)},
			wantSame:      true,
		},
		{
			// The first SubGroup runs a task in the third rack and may use the
			// second and third rack, which are equally full. The first rack is
			// fuller, so it scores highest, and its nodes do not match. The
			// second SubGroup fits the last rack only, so the job needs the
			// zone and the first SubGroup chooses among its racks.
			name: "a SubGroup that does not fit its best-scored rack",
			build: func(job string) searchFixture {
				tree := newRackTree([]int{4}, 2, nodeResources)
				tree.labelRack(0, 1, map[string]string{"pool": "a"})
				tree.labelRack(0, 2, map[string]string{"pool": "a"})
				tree.labelRack(0, 3, map[string]string{tieTestPinLabel: "true"})
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestZoneTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(job, searchTestNamespace, "", searchTestQueue, 4, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				first := map[string]string{tieTestGroupLabel: "0", searchTestRoleLabel: "first"}
				second := map[string]string{tieTestGroupLabel: "1", searchTestRoleLabel: "second"}
				pool := map[string]string{"pool": "a"}
				pinned := map[string]string{tieTestPinLabel: "true"}
				small := api.BuildResourceList("250m", "256Mi")
				pods := []*v1.Pod{
					util.BuildPod(searchTestNamespace, job+"-running", rackTreeNode(0, 2, 0), v1.PodRunning, request, job, first, pool),
					util.BuildPod(searchTestNamespace, job+"-pending", "", v1.PodPending, request, job, first, pool),
					util.BuildPod(searchTestNamespace, job+"-second-0", "", v1.PodPending, small, job, second, pinned),
					util.BuildPod(searchTestNamespace, job+"-second-1", "", v1.PodPending, small, job, second, pinned),
				}
				pods = append(pods, searchTestOccupants(0, 0, []int{4})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{1})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			wantTryingAll: []string{rackTreeRack(0, 2)},
			wantRanked:    []string{rackTreeRack(0, 1), rackTreeRack(0, 2)},
		},
		{
			// As above, but the first rack is empty: the two racks the first
			// SubGroup may use score highest, and it stays in the one it
			// already uses.
			name: "a SubGroup whose best-scored racks tie",
			build: func(job string) searchFixture {
				tree := newRackTree([]int{4}, 2, nodeResources)
				tree.labelRack(0, 1, map[string]string{"pool": "a"})
				tree.labelRack(0, 2, map[string]string{"pool": "a"})
				tree.labelRack(0, 3, map[string]string{tieTestPinLabel: "true"})
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestZoneTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(job, searchTestNamespace, "", searchTestQueue, 4, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				first := map[string]string{tieTestGroupLabel: "0", searchTestRoleLabel: "first"}
				second := map[string]string{tieTestGroupLabel: "1", searchTestRoleLabel: "second"}
				pool := map[string]string{"pool": "a"}
				pinned := map[string]string{tieTestPinLabel: "true"}
				small := api.BuildResourceList("250m", "256Mi")
				pods := []*v1.Pod{
					util.BuildPod(searchTestNamespace, job+"-running", rackTreeNode(0, 2, 0), v1.PodRunning, request, job, first, pool),
					util.BuildPod(searchTestNamespace, job+"-pending", "", v1.PodPending, request, job, first, pool),
					util.BuildPod(searchTestNamespace, job+"-second-0", "", v1.PodPending, small, job, second, pinned),
					util.BuildPod(searchTestNamespace, job+"-second-1", "", v1.PodPending, small, job, second, pinned),
				}
				pods = append(pods, searchTestOccupants(0, 1, []int{1})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			wantTryingAll: []string{rackTreeRack(0, 2)},
			wantRanked:    []string{rackTreeRack(0, 2)},
			wantSame:      true,
		},
		{
			// Every rack has room for one of the two SubGroups, so the job
			// needs the zone, and the first SubGroup chooses among three
			// equally full racks.
			name: "SubGroups that choose among equally full racks",
			build: func(job string) searchFixture {
				tree := newRackTree([]int{3}, 1, nodeResources)
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 1)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(job, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				half := api.BuildResourceList("4", "1Gi")
				pods := []*v1.Pod{
					util.BuildPod(searchTestNamespace, job+"-pending", "", v1.PodPending, half, job,
						map[string]string{tieTestGroupLabel: "0", searchTestRoleLabel: "first"}, nil),
					util.BuildPod(searchTestNamespace, job+"-other", "", v1.PodPending, half, job,
						map[string]string{tieTestGroupLabel: "1", searchTestRoleLabel: "second"}, nil),
				}
				for rack := 0; rack < 3; rack++ {
					pods = append(pods, searchTestOccupants(0, rack, []int{4})...)
				}
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			wantTryingAll: []string{rackTreeRack(0, 0), rackTreeRack(0, 1), rackTreeRack(0, 2)},
			wantRanked:    []string{rackTreeRack(0, 0), rackTreeRack(0, 1), rackTreeRack(0, 2)},
			wantSame:      true,
		},
		{
			// Two SubGroups of four tasks that need a rack each, and two
			// tasks outside them, in zones of three, two and three racks of
			// one node. A subJob is searched again in a zone after some of its
			// tasks were placed there. The search that tries all then scores
			// the one rack the rest fits on its own. The ranked search scores
			// it with the racks the rest does not fit; where those share its
			// resource score, the rack that holds tasks of the subJob gets the
			// preference. That raises the score of the subJob and, with it,
			// the sum that decides the zone of the job.
			name: "a job with SubGroups whose tasks are placed in several searches",
			build: func(job string) searchFixture {
				tree := newRackTree([]int{3, 2, 3}, 1, nodeResources)
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(job, searchTestNamespace, "", searchTestQueue, 6, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				quarter := api.BuildResourceList("2", "1Gi")
				var pods []*v1.Pod
				for group := 0; group < 2; group++ {
					for task := 0; task < 4; task++ {
						pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d-%d", job, group, task), "", v1.PodPending, quarter, job,
							map[string]string{tieTestGroupLabel: fmt.Sprintf("%d", group), searchTestRoleLabel: fmt.Sprintf("group-%d", group)}, nil))
					}
				}
				for _, name := range []string{"pending", "single"} {
					pods = append(pods, util.BuildPod(searchTestNamespace, job+"-"+name, "", v1.PodPending, quarter, job,
						map[string]string{searchTestRoleLabel: "single"}, nil))
				}
				pods = append(pods, searchTestOccupants(0, 0, []int{6})...)
				pods = append(pods, searchTestOccupants(1, 0, []int{3})...)
				pods = append(pods, searchTestOccupants(2, 0, []int{5})...)
				pods = append(pods, searchTestOccupants(2, 1, []int{5})...)
				pods = append(pods, searchTestOccupants(2, 2, []int{3})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			zones:         true,
			wantTryingAll: []string{rackTreeZone(0)},
			wantRanked:    []string{rackTreeZone(1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// place returns the rack the pending task of the job is placed in.
			place := func(job string, rankVerify bool) string {
				keys := []string{conf.EnableDeterministicTieBreakKey}
				if rankVerify {
					keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
				}
				fixture := tt.build(job)
				ssn := fixture.execute(t, &searchCallbacks{}, keys...)
				placed := placedNodes(ssn.Jobs[api.JobID(searchTestNamespace+"/"+job)])
				require.Contains(t, placed, job+"-pending")
				if tt.zones {
					return fixture.tree.zoneOfNode(placed[job+"-pending"])
				}
				return fixture.tree.rackOfNode[placed[job+"-pending"]]
			}

			// Each job name has its own tie order.
			tryingAll, ranked := sets.New[string](), sets.New[string]()
			for sample := 0; sample < tieTestSamples; sample++ {
				job := fmt.Sprintf("%s-%d", searchTestJob, sample)
				rackTryingAll, rackRanked := place(job, false), place(job, true)
				if tt.wantSame {
					assert.Equal(t, rackTryingAll, rackRanked, "job %s", job)
				}
				tryingAll.Insert(rackTryingAll)
				ranked.Insert(rackRanked)
			}
			assert.Equal(t, tt.wantTryingAll, sets.List(tryingAll))
			assert.Equal(t, tt.wantRanked, sets.List(ranked))
		})
	}
}

// A job with SubGroups is placed in the candidate where its SubGroups reach the
// highest scores, which the search learns by placing them. When all SubGroups
// fit one rack, each SubGroup has that rack as its only candidate inside it,
// and its score there still decides which rack the job gets.
func TestAllocateRankVerifySubGroupsInOneRack(t *testing.T) {
	const (
		racks      = 3
		fullerRack = 1
		subGroups  = 2
	)
	// place returns the racks the tasks of the job are placed in.
	place := func(t *testing.T, job string, rankVerify bool) []string {
		// The racks have two nodes of 8 CPUs; one rack has 4 CPUs in use.
		tree := newRackTree([]int{racks}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
		policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 1)
		podGroup := util.BuildPodGroupWithSubGroupPolicy(job, searchTestNamespace, "", searchTestQueue, subGroups, nil,
			schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
		var pods []*v1.Pod
		for group := 0; group < subGroups; group++ {
			pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d", job, group), "", v1.PodPending,
				api.BuildResourceList("1", "1Gi"), job, map[string]string{tieTestGroupLabel: fmt.Sprintf("%d", group)}, nil))
		}
		pods = append(pods, searchTestOccupants(0, fullerRack, []int{2, 2})...)
		test := uthelper.TestCommonStruct{
			Plugins:   searchPluginBuilders(&searchCallbacks{}),
			PodGroups: []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()},
			Pods:      pods,
			Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
		}
		tree.applyTo(&test)
		keys := []string{conf.EnableDeterministicTieBreakKey}
		if rankVerify {
			keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
		}
		ssn := test.RegisterSession(searchTestTiers(), searchConfiguration(keys...))
		defer test.Close()

		test.Run([]framework.Action{New()})

		placed := placedNodes(ssn.Jobs[api.JobID(searchTestNamespace+"/"+job)])
		require.Len(t, placed, subGroups)
		used := sets.New[string]()
		for _, node := range placed {
			used.Insert(tree.rackOfNode[node])
		}
		return sets.List(used)
	}

	// Each job name has its own tie order, so a search that lost the scores
	// would give some job another rack than the fuller one.
	for sample := 0; sample < tieTestSamples; sample++ {
		job := fmt.Sprintf("%s-%d", searchTestJob, sample)
		for _, rankVerify := range []bool{false, true} {
			assert.Equal(t, []string{rackTreeRack(0, fullerRack)}, place(t, job, rankVerify), "job %s, rankVerify=%t", job, rankVerify)
		}
	}
}

// A job that waits for resources to be released keeps the trial that placed it,
// and its tasks report the nodes of that trial: the task that is placed and the
// task that waits. The trials that were discarded before it leave no trace on
// them.
func TestAllocateRankVerifyPipelinedJob(t *testing.T) {
	const (
		placed  = searchTestJob + "-task-0"
		waiting = searchTestJob + "-task-1"
	)
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	// terminating returns a pod that uses 4 CPUs of the node until it has gone.
	terminating := func(node string) *v1.Pod {
		pod := util.BuildPod(searchTestNamespace, "terminating", node, v1.PodRunning, api.BuildResourceList("4", "4Gi"), searchTestOccupantJob, nil, nil)
		pod.DeletionTimestamp = ptr.To(metav1.Now())
		return pod
	}

	tests := []struct {
		name         string
		racks        int
		nodesPerRack int
		podGroup     *schedulingv1beta1.PodGroup
		// labels are the labels of the two tasks, which ask for 4 CPUs each.
		labels map[string]string
		// usedCPU lists the CPUs in use on the nodes of every rack.
		usedCPU [][]int
		// others are further pods that use resources.
		others []*v1.Pod
		// waitingRack is the rack the job waits for: its first node has room
		// for one task, its second node for the other one when the pod that is
		// terminating there has gone.
		waitingRack int
	}{
		{
			// The first rack has the 8 CPUs of the job left, but only its
			// first node has room for a task: it scores highest and the second
			// task fails in it. The other rack uses more than it can hold
			// together with the job, so it scores lowest.
			name:         "a job without SubGroups, after a better-scored rack failed",
			racks:        2,
			nodesPerRack: 3,
			podGroup: util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier),
			usedCPU:     [][]int{{4, 6, 6}, {4, 4, 8}},
			others:      []*v1.Pod{terminating(rackTreeNode(0, 1, 1))},
			waitingRack: 1,
		},
		{
			// A job with SubGroups is tried in every rack, in the order of
			// their names. The first rack is empty and holds both tasks. The
			// second rack has room for one task. The last rack scores highest
			// of the two racks the job can use, so the job waits for it.
			name:         "a job with a SubGroup, after trials in the racks before it by name",
			racks:        3,
			nodesPerRack: 4,
			podGroup: util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier, []schedulingv1beta1.SubGroupPolicySpec{
					util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)}),
			labels:      map[string]string{tieTestGroupLabel: "0"},
			usedCPU:     [][]int{{}, {4, 6, 6, 6}, {4, 4, 6, 6}},
			others:      []*v1.Pod{terminating(rackTreeNode(0, 2, 1))},
			waitingRack: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{tt.racks}, tt.nodesPerRack, nodeResources)
			pods := []*v1.Pod{
				searchTestTask("task-0", "4", "worker", tt.labels, nil),
				searchTestTask("task-1", "4", "worker", tt.labels, nil),
			}
			for rack, used := range tt.usedCPU {
				pods = append(pods, searchTestOccupants(0, rack, used)...)
			}
			pods = append(pods, tt.others...)
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{tt.podGroup}, pods: pods}
			ssn := fixture.execute(t, &searchCallbacks{}, conf.EnableHyperNodeRankVerifyKey)

			job := ssn.Jobs[searchTestJobID()]
			wantNodes := map[string]string{placed: rackTreeNode(0, tt.waitingRack, 0), waiting: rackTreeNode(0, tt.waitingRack, 1)}
			wantStatus := map[string]api.TaskStatus{placed: api.Allocated, waiting: api.Pipelined}
			wantMessages := map[string]string{
				placed:  "can possibly be assigned to " + wantNodes[placed] + ", once minAvailable is satisfied",
				waiting: "can possibly be assigned to " + wantNodes[waiting] + ", once resource is released and minAvailable is satisfied",
			}
			require.Len(t, job.Tasks, len(wantNodes))
			for _, task := range job.Tasks {
				assert.Equal(t, wantStatus[task.Name], task.Status, "status of %s", task.Name)
				assert.Equal(t, wantNodes[task.Name], task.NodeName, "node of %s", task.Name)
				_, message, _ := job.TaskSchedulingReason(task.UID)
				assert.Contains(t, message, wantMessages[task.Name], "message of %s", task.Name)
			}
		})
	}
}

// A layer of candidates is ranked only when its rank is the one the search that
// tries all gives it. A layer that is not is searched by trying all, so the
// job is placed where that search places it.
func TestAllocateRankVerifyLayers(t *testing.T) {
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	zoneJob := func(minMember int32) *schedulingv1beta1.PodGroup {
		return util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, minMember, nil,
			schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier)
	}
	workers := func(tasks int, cpu string, labels, selector map[string]string) []*v1.Pod {
		pods := make([]*v1.Pod, 0, tasks)
		for i := 0; i < tasks; i++ {
			pods = append(pods, searchTestTask(fmt.Sprintf("task-%d", i), cpu, "worker", labels, selector))
		}
		return pods
	}

	tests := []struct {
		name  string
		build func() searchFixture
		// unscorable lists racks that the plugins fail to score.
		unscorable []string
		// scores are scores a plugin adds to those of the other plugins, and
		// scoresAlone those it adds for a rack it is asked about on its own.
		scores      map[string]float64
		scoresAlone map[string]float64
		// wantRacks are the racks the tasks are placed in.
		wantRacks []string
		// wantFewerTrials tells that ranking saves trials, wantSameTrials that
		// every candidate is tried as without it.
		wantFewerTrials bool
		wantSameTrials  bool
	}{
		{
			// Every rack has room for one of the two tasks, and the 8 CPUs
			// the tasks ask for in total. The racks are tried first and fail,
			// so in a zone the job can only be placed in the zone itself, and
			// the zones are ranked: the second zone is the fuller one.
			name: "zones whose racks failed are ranked",
			build: func() searchFixture {
				tree := newRackTree([]int{2, 2}, 4, nodeResources)
				pods := workers(2, "4", nil, nil)
				for rack := 0; rack < 2; rack++ {
					pods = append(pods, searchTestOccupants(0, rack, []int{4, 6, 6, 5})...)
					pods = append(pods, searchTestOccupants(1, rack, []int{4, 6, 6, 6})...)
				}
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{zoneJob(2)}, pods: pods}
			},
			wantRacks:       []string{rackTreeRack(1, 0), rackTreeRack(1, 1)},
			wantFewerTrials: true,
		},
		{
			// minResources is what the tasks ask for, and more than a rack has
			// left, so the racks are tried neither for the job nor, in a zone,
			// for its tasks: the zones are ranked, and the second zone is the
			// fuller one.
			name: "zones whose racks are too small are ranked",
			build: func() searchFixture {
				tree := newRackTree([]int{2, 2}, 2, nodeResources)
				podGroup := zoneJob(4)
				minResources := api.BuildResourceList("16", "4Gi")
				podGroup.Spec.MinResources = &minResources
				pods := workers(4, "4", nil, nil)
				pods = append(pods, searchTestOccupants(0, 0, []int{4, 0})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{0, 4})...)
				pods = append(pods, searchTestOccupants(1, 0, []int{4, 4})...)
				pods = append(pods, searchTestOccupants(1, 1, []int{4, 4})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			wantRacks:       []string{rackTreeRack(1, 0), rackTreeRack(1, 1)},
			wantFewerTrials: true,
		},
		{
			// minResources asks for more than the tasks, and for more than a
			// rack has left, so the racks are not tried for the job. In a zone
			// the tasks are placed in a rack, and the job is scored there by
			// that rack: the first rack of the first zone is the fullest rack,
			// while the second zone is the fuller zone.
			name: "zones with racks that were not tried are tried all",
			build: func() searchFixture {
				tree := newRackTree([]int{2, 2}, 2, nodeResources)
				podGroup := zoneJob(2)
				minResources := api.BuildResourceList("13", "2Gi")
				podGroup.Spec.MinResources = &minResources
				pods := workers(2, "2", nil, nil)
				pods = append(pods, searchTestOccupants(0, 0, []int{6, 6})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{2, 2})...)
				pods = append(pods, searchTestOccupants(1, 0, []int{5, 4})...)
				pods = append(pods, searchTestOccupants(1, 1, []int{4, 5})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			wantRacks:       []string{rackTreeRack(0, 0)},
			wantFewerTrials: true,
		},
		{
			// The job fits every rack. The first rack is the fullest, but
			// cannot be scored, so the job cannot be placed in it; the second
			// rack is fuller than the last one.
			name: "racks of which one cannot be scored are tried all",
			build: func() searchFixture {
				tree := newRackTree([]int{3}, 2, nodeResources)
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				pods = append(pods, searchTestOccupants(0, 0, []int{4, 4})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{2, 2})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			unscorable:     []string{rackTreeRack(0, 0)},
			wantRacks:      []string{rackTreeRack(0, 1)},
			wantSameTrials: true,
		},
		{
			// One task belongs to a SubGroup and one to none. The score of the
			// job in a rack is the sum of the scores of both, which is known
			// only after they were placed there.
			name: "racks of a job with a SubGroup and a task outside it are tried all",
			build: func() searchFixture {
				tree := newRackTree([]int{3}, 2, nodeResources)
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 1)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				pods := []*v1.Pod{
					searchTestTask("task-0", "2", "grouped", map[string]string{tieTestGroupLabel: "0"}, nil),
					searchTestTask("task-1", "2", "single", nil, nil),
				}
				pods = append(pods, searchTestOccupants(0, 1, []int{4, 4})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			wantRacks:      []string{rackTreeRack(0, 1)},
			wantSameTrials: true,
		},
		{
			// Two SubGroups that need a rack each, in the second and the third
			// rack, whose nodes they select. The first rack cannot be scored.
			// The search that tries all never scores it, because no SubGroup
			// fits it.
			name: "racks of a SubGroup of which one cannot be scored are tried all",
			build: func() searchFixture {
				tree := newRackTree([]int{3}, 2, nodeResources)
				pool := map[string]string{"pool": "a"}
				tree.labelRack(0, 1, pool)
				tree.labelRack(0, 2, pool)
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				var pods []*v1.Pod
				for i := 0; i < 4; i++ {
					pods = append(pods, searchTestTask(fmt.Sprintf("task-%d", i), "4", "worker", map[string]string{tieTestGroupLabel: fmt.Sprintf("%d", i/2)}, pool))
				}
				pods = append(pods, searchTestOccupants(0, 1, []int{4, 4})...)
				pods = append(pods, searchTestOccupants(0, 2, []int{4, 4})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			unscorable: []string{rackTreeRack(0, 0)},
			wantRacks:  []string{rackTreeRack(0, 1), rackTreeRack(0, 2)},
		},
		{
			// The job fits the first rack, which scores negative infinity, and
			// the zone: the two other racks have room for one task each. The
			// search that tries all never chooses the first rack and, because
			// the job fits it, does not go on to the zone either.
			name: "racks of which one scores negative infinity are tried all",
			build: func() searchFixture {
				tree := newRackTree([]int{3}, 2, nodeResources)
				pods := workers(2, "4", nil, nil)
				pods = append(pods, searchTestOccupants(0, 1, []int{4, 8})...)
				pods = append(pods, searchTestOccupants(0, 2, []int{4, 8})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{zoneJob(2)}, pods: pods}
			},
			scores: map[string]float64{rackTreeRack(0, 0): math.Inf(-1)},
		},
		{
			// The job fits both racks of the first zone, but neither gets a
			// usable score on its own, so the job is not placed in a rack.
			// The racks of the second zone have room for one task each. In
			// the first zone the tasks are placed in its fuller rack, scored
			// together with the other one, and the job is scored there by that
			// rack, which is fuller than the second zone; the second zone is
			// the fuller zone.
			name: "zones are tried all after racks that were not ranked",
			build: func() searchFixture {
				tree := newRackTree([]int{2, 2}, 2, nodeResources)
				pods := workers(2, "4", nil, nil)
				pods = append(pods, searchTestOccupants(0, 0, []int{4, 4})...)
				pods = append(pods, searchTestOccupants(1, 0, []int{4, 6})...)
				pods = append(pods, searchTestOccupants(1, 1, []int{4, 6})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{zoneJob(2)}, pods: pods}
			},
			scoresAlone: map[string]float64{rackTreeRack(0, 0): math.Inf(-1), rackTreeRack(0, 1): math.Inf(-1)},
			wantRacks:   []string{rackTreeRack(0, 0)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := map[bool]string{}
			counts := map[bool]searchCallbackCounts{}
			for _, rankVerify := range []bool{false, true} {
				keys := []string{conf.EnableDeterministicTieBreakKey}
				if rankVerify {
					keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
				}
				fixture := tt.build()
				callbacks := &searchCallbacks{unscorable: sets.New(tt.unscorable...), scores: tt.scores, scoresAlone: tt.scoresAlone}
				ssn := fixture.execute(t, callbacks, keys...)

				racks := sets.New[string]()
				for _, node := range placedNodes(ssn.Jobs[searchTestJobID()]) {
					racks.Insert(fixture.tree.rackOfNode[node])
				}
				assert.ElementsMatch(t, tt.wantRacks, sets.List(racks), "rankVerify=%t", rankVerify)
				results[rankVerify] = describeSearchResult(ssn)
				counts[rankVerify] = callbacks.counts()
			}
			assert.Equal(t, results[false], results[true])
			if tt.wantFewerTrials {
				assert.Less(t, counts[true].taskAttempts, counts[false].taskAttempts)
			}
			if tt.wantSameTrials {
				assert.Equal(t, counts[false].taskAttempts, counts[true].taskAttempts)
			}
		})
	}
}

// A task with a resource claim is placed in the best-scored rack whether or not
// that rack is the last one by name: the trial that placed it is kept, so the
// device it allocated is the one that is bound.
func TestAllocateRankVerifyWithResourceClaim(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.DynamicResourceAllocation, true)

	const (
		racks       = 2
		driver      = "gpu.example.com"
		claim       = "claim"
		claimedTask = searchTestJob + "-task-0"
	)
	tiers := searchTestTiers()
	for i := range tiers {
		for j := range tiers[i].Plugins {
			if tiers[i].Plugins[j].Name == predicates.PluginName {
				tiers[i].Plugins[j].Arguments = framework.Arguments{predicates.DynamicResourceAllocationEnable: true}
			}
		}
	}

	for bestRack := 0; bestRack < racks; bestRack++ {
		t.Run(fmt.Sprintf("the best rack is %s", rackTreeRack(0, bestRack)), func(t *testing.T) {
			// Every rack has one node with one device. The best rack is the fuller one.
			tree := newRackTree([]int{racks}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup := util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 1, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier)
			pod := util.BuildPodWithResourceClaim(searchTestNamespace, claimedTask, "", v1.PodPending, api.BuildResourceList("4", "8Gi"),
				searchTestJob, map[string]string{searchTestRoleLabel: "worker"}, nil,
				[]v1.ResourceClaim{{Name: "gpu", Request: "gpu"}}, []v1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To(claim)}})
			bestNode := rackTreeNode(0, bestRack, 0)
			test := uthelper.TestCommonStruct{
				Plugins:   searchPluginBuilders(&searchCallbacks{}),
				PodGroups: []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()},
				Pods:      append([]*v1.Pod{pod}, searchTestOccupant(bestNode, api.BuildResourceList("2", "1Gi"))),
				Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				ResourceClaims: []*resourcev1.ResourceClaim{util.BuildResourceClaim(searchTestNamespace, claim,
					[]resourcev1.DeviceRequest{util.BuildDeviceRequest("gpu", driver, nil, nil, nil)}, nil, nil)},
				DeviceClasses: []*resourcev1.DeviceClass{util.BuildDeviceClass(driver,
					[]resourcev1.DeviceSelector{{CEL: &resourcev1.CELDeviceSelector{Expression: fmt.Sprintf("device.driver == '%s'", driver)}}}, nil)},
				ExpectBindsNum: 1,
				ExpectBindMap:  map[string]string{searchTestNamespace + "/" + claimedTask: bestNode},
			}
			tree.applyTo(&test)
			for _, node := range test.Nodes {
				test.ResourceSlices = append(test.ResourceSlices, util.BuildResourceSlice("slice-"+node.Name, driver, node.Name,
					resourcev1.ResourcePool{Name: "pool-" + node.Name, Generation: 1, ResourceSliceCount: 1},
					[]resourcev1.Device{util.BuildDevice("gpu-1", nil, nil)}))
			}
			test.RegisterSession(tiers, searchConfiguration(conf.EnableHyperNodeRankVerifyKey))
			defer test.Close()

			test.Run([]framework.Action{New()})

			require.NoError(t, test.CheckBind(0))
		})
	}
}

// The nodes a job was nominated to are tried only in the first HyperNode the
// job is tried in, and a job placed on them scores nothing there. The search
// that tries all tries the first rack by name first and prefers any other rack
// the job fits to it; the ranked search tries the best-scored rack first and
// keeps it.
func TestAllocateRankVerifyNomination(t *testing.T) {
	const task = searchTestJob + "-task-0"
	tests := []struct {
		name string
		// fullerRack is the rack that scores highest, and nominatedRack the
		// rack of the node the task is nominated to.
		fullerRack    int
		nominatedRack int
		// wantRack is the rack the task is placed in, by whether the racks are
		// ranked, and wantNominated tells whether the nomination places it:
		// it is then on the node it was nominated to.
		wantRack      map[bool]int
		wantNominated map[bool]bool
	}{
		{
			name:          "nominated to the best-scored rack, which is the first one by name",
			nominatedRack: 0,
			wantRack:      map[bool]int{false: 1, true: 0},
			wantNominated: map[bool]bool{false: false, true: true},
		},
		{
			name:          "nominated to the other rack",
			nominatedRack: 1,
			wantRack:      map[bool]int{false: 0, true: 0},
			wantNominated: map[bool]bool{false: false, true: false},
		},
		{
			name:          "nominated to the best-scored rack, which is the last one by name",
			fullerRack:    1,
			nominatedRack: 1,
			wantRack:      map[bool]int{false: 1, true: 1},
			wantNominated: map[bool]bool{false: false, true: true},
		},
	}
	for _, tt := range tests {
		for _, rankVerify := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/rankVerify=%t", tt.name, rankVerify), func(t *testing.T) {
				tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				podGroup, pods := searchTestRackJob(1, api.BuildResourceList("1", "1Gi"))
				nominatedNode := rackTreeNode(0, tt.nominatedRack, 1)
				pods[0].Status.NominatedNodeName = nominatedNode
				pods = append(pods, searchTestOccupants(0, tt.fullerRack, []int{4})...)
				fixture := searchFixture{
					tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods,
					prepare: func(ssn *framework.Session) {
						job := ssn.Jobs[searchTestJobID()]
						job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode = rackTreeRack(0, tt.nominatedRack)
					},
				}
				keys := []string{conf.EnableDeterministicTieBreakKey}
				if rankVerify {
					keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
				}
				ssn := fixture.execute(t, &searchCallbacks{}, keys...)

				placed := placedNodes(ssn.Jobs[searchTestJobID()])
				require.Contains(t, placed, task)
				assert.Equal(t, rackTreeRack(0, tt.wantRack[rankVerify]), tree.rackOfNode[placed[task]])
				if tt.wantNominated[rankVerify] {
					assert.Equal(t, nominatedNode, placed[task])
				}
			})
		}
	}
}

// Stopping at the first HyperNode that works leaves the HyperNodes after it
// untried. They have no rejection, so a record of the job in the unschedulable
// job cache could miss the event that lets the job use them: the job is kept
// out of the cache when it is held to HyperNodes that include them. The search
// that tries all has the rejections of every HyperNode and records the job.
func TestAllocateRankVerifyUnschedulableJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)

	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	tests := []struct {
		name  string
		build func() searchFixture
		// placed is a task that is placed; wantRack is its rack when the
		// scenario decides it.
		placed   string
		wantRack string
		// wantRecorded tells, by whether the HyperNodes are ranked, whether
		// the job is recorded.
		wantRecorded map[bool]bool
	}{
		{
			// The first SubGroup may use the second and the third rack. The
			// first rack is the fullest and its nodes do not match, which is
			// the rejection of the session; the second rack is fuller than the
			// third one. The second SubGroup fits the last rack only, so the
			// job needs the zone and the first SubGroup chooses among its racks.
			name: "a SubGroup that may use the racks of its zone",
			build: func() searchFixture {
				tree := newRackTree([]int{4}, 2, nodeResources)
				pool := map[string]string{"pool": "a"}
				pinned := map[string]string{tieTestPinLabel: "true"}
				tree.labelRack(0, 1, pool)
				tree.labelRack(0, 2, pool)
				tree.labelRack(0, 3, pinned)
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestZoneTier, 1)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				pods := []*v1.Pod{
					searchTestTask("first", "1", "first", map[string]string{tieTestGroupLabel: "0"}, pool),
					searchTestTask("second", "1", "second", map[string]string{tieTestGroupLabel: "1"}, pinned),
				}
				pods = append(pods, searchTestOccupants(0, 0, []int{4})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{2})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			placed:       searchTestJob + "-first",
			wantRack:     rackTreeRack(0, 1),
			wantRecorded: map[bool]bool{false: true, true: false},
		},
		{
			// The job prefers to stay away from another PodGroup. The rule
			// that decides which rejections are recorded counts another
			// candidate only under a hard topology; this job has none, so the
			// rack that was not tried does not count and the job is recorded,
			// as with the search that tries all. Its first task fits no node,
			// which is the rejection of the session.
			name: "a job that is not held to its rack",
			build: func() searchFixture {
				tree := newRackTree([]int{2}, 1, nodeResources)
				podGroup := util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupInqueue)
				podGroup.Spec.TopologyAffinity = &schedulingv1beta1.TopologyAffinitySpec{
					PodGroupAntiAffinity: &schedulingv1beta1.PodGroupAntiAffinity{Preferred: []schedulingv1beta1.PodGroupAffinityTerm{{
						Weight:           1,
						TopologyTier:     ptr.To(int32(searchTestRackTier)),
						PodGroupSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "elsewhere"}},
					}}},
				}
				pods := []*v1.Pod{
					searchTestTask("task-0", "16", "large", nil, nil),
					searchTestTask("task-1", "1", "small", nil, nil),
				}
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			placed:       searchTestJob + "-task-1",
			wantRecorded: map[bool]bool{false: true, true: true},
		},
	}
	for _, tt := range tests {
		for _, rankVerify := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/rankVerify=%t", tt.name, rankVerify), func(t *testing.T) {
				fixture := tt.build()
				plugins := searchPluginBuilders(&searchCallbacks{})
				plugins[grouptopologyaffinity.PluginName] = grouptopologyaffinity.New
				tiers := searchTestTiers()
				tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{
					Name: grouptopologyaffinity.PluginName, EnabledHyperNodeGradient: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true),
				})
				test := uthelper.TestCommonStruct{
					Plugins:   plugins,
					PodGroups: append(fixture.podGroups, searchTestOccupantGroup()),
					Pods:      fixture.pods,
					Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				}
				fixture.tree.applyTo(&test)
				keys := []string{conf.EnableDeterministicTieBreakKey}
				if rankVerify {
					keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
				}
				unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
				ssn := test.RegisterSession(tiers, searchConfiguration(keys...), framework.WithUnschedulableJobCache(unschedulableJobs))

				test.Run([]framework.Action{New()})

				placed := placedNodes(ssn.Jobs[searchTestJobID()])
				test.Close()
				require.Contains(t, placed, tt.placed)
				if tt.wantRack != "" {
					require.Equal(t, tt.wantRack, fixture.tree.rackOfNode[placed[tt.placed]])
				}
				_, recorded := unschedulableJobs.recorded[searchTestJobID()]
				assert.Equal(t, tt.wantRecorded[rankVerify], recorded)
			})
		}
	}
}
