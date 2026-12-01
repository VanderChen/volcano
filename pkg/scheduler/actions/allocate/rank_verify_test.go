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
	"sync"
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
	return describeSearch(ssn, (*api.JobInfo).FitError)
}

// describeSearch describes the result of a session like describeSearchResult,
// with what fitError returns as what a job reports.
func describeSearch(ssn *framework.Session, fitError func(*api.JobInfo) string) string {
	var lines []string
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		lines = append(lines, fmt.Sprintf("job %s: placed %s; %s", id, describePlacement(job), fitError(job)))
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
		// wantRankedForJob is what it reports when the HyperNodes are ranked
		// for a job with SubGroups as well, where that is something else.
		wantRankedForJob *report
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
		{
			// The job needs one of its two SubGroups. In the first rack the
			// large SubGroup places its first task and has no room for the
			// second one, and the small SubGroup is placed. The other racks
			// are full. The task that was placed and discarded reports the
			// node of that trial unless the trial of the job is kept: then it
			// did not fit the chosen rack.
			name:         "a job with SubGroups is placed without the SubGroup of the task",
			nodesPerRack: 2,
			usedCPU:      [racks][]int{{0, 4}, {8, 8}, {8, 8}},
			podGroup: util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{
					util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2, 1)}),
			pods: []*v1.Pod{
				searchTestTask("task-0", "6", "large", map[string]string{tieTestGroupLabel: "0"}, nil),
				searchTestTask("task-1", "6", "large", map[string]string{tieTestGroupLabel: "0"}, nil),
				searchTestTask("task-2", "1", "small", map[string]string{tieTestGroupLabel: "1"}, nil),
				searchTestTask("task-3", "1", "small", map[string]string{tieTestGroupLabel: "1"}, nil),
			},
			wantPlaced:    map[string]string{searchTestJob + "-task-2": rackTreeRack(0, 0), searchTestJob + "-task-3": rackTreeRack(0, 0)},
			wantHyperNode: rackTreeRack(0, 0),
			leftover:      task0,
			want: map[bool]report{
				false: {api.PodReasonSchedulable, placedOn(0)},
				true:  {api.PodReasonSchedulable, placedOn(0)},
			},
			wantRankedForJob: &report{api.PodReasonUnschedulable, "HyperNode: 4/5 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 1/1; tier-1 3/3"},
		},
	}
	searches := []struct {
		name string
		// rankVerify ranks the HyperNodes, and subGroupJobRank ranks them for
		// a job with SubGroups as well.
		rankVerify      bool
		subGroupJobRank bool
	}{
		{name: "trying all"},
		{name: "rankVerify", rankVerify: true},
		{name: "subGroupJobRank", rankVerify: true, subGroupJobRank: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := map[bool]string{}
			for _, search := range searches {
				rankVerify := search.rankVerify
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
				want := tt.want[rankVerify]
				if search.subGroupJobRank {
					keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
					if tt.wantRankedForJob != nil {
						want = *tt.wantRankedForJob
					}
				}
				fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{tt.podGroup.DeepCopy()}, pods: pods}
				ssn := fixture.execute(t, &searchCallbacks{}, keys...)

				job := ssn.Jobs[searchTestJobID()]
				placed := map[string]string{}
				for task, node := range placedNodes(job) {
					placed[task] = tree.rackOfNode[node]
				}
				if len(tt.wantPlaced) == 0 {
					assert.Empty(t, placed, search.name)
				} else {
					assert.Equal(t, tt.wantPlaced, placed, search.name)
				}
				assert.Equal(t, tt.wantHyperNode, job.AllocatedHyperNode, search.name)
				reported := false
				for _, task := range job.Tasks {
					if task.Name != tt.leftover {
						continue
					}
					reported = true
					reason, message, _ := job.TaskSchedulingReason(task.UID)
					assert.Equal(t, want.reason, reason, search.name)
					assert.Contains(t, message, want.message, search.name)
				}
				require.True(t, reported, "the job has no task %s", tt.leftover)
				if !search.subGroupJobRank {
					results[rankVerify] = describeSearchResult(ssn)
				}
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

// A job with SubGroups that needs a zone is tried in every zone, and the trial
// in the best zone is discarded and replayed. When the zones are ranked for the
// job, the first zone that works is the only one tried, and its trial is kept.
func TestAllocateRankVerifySubGroupJobCallbacks(t *testing.T) {
	const (
		subGroups        = 2
		tasksPerSubGroup = 2
		tasks            = subGroups * tasksPerSubGroup
		racksPerZone     = 2
		nodesPerRack     = 2
		taskCPU          = "4"
	)
	// A node has room for one task, so a SubGroup fills a rack. A node hosting
	// a task rejects the next one before any plugin predicate runs, so the
	// tasks of a SubGroup call the plugins on 2 nodes and on 1.
	const predicatesPerZone = subGroups * (2 + 1)

	tests := []struct {
		name  string
		zones int
		// tainted makes every node reject the tasks in the predicates.
		tainted bool
		// subGroupJobRank ranks the zones for the job.
		subGroupJobRank bool
		want            searchCallbackCounts
		placed          int
	}{
		{
			name:  "the only zone is tried and replayed",
			zones: 1,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerZone,
				// The racks are scored once for every SubGroup.
				allocates: tasks + tasks, deallocates: tasks, hyperNodeOrders: subGroups,
			},
			placed: tasks,
		},
		{
			name:  "the trials grow with the number of zones",
			zones: 8,
			want: searchCallbackCounts{
				taskAttempts: 8 * tasks, predicates: 8 * predicatesPerZone,
				allocates: 8*tasks + tasks, deallocates: 8 * tasks, hyperNodeOrders: 8 * subGroups,
			},
			placed: tasks,
		},
		{
			name:    "zones that fit no task are tried",
			zones:   4,
			tainted: true,
			// The first task of a SubGroup fails on the two nodes of either
			// rack, which ends the trial of the SubGroup in the rack.
			want: searchCallbackCounts{
				taskAttempts: 4 * subGroups * racksPerZone, predicates: 4 * subGroups * racksPerZone * nodesPerRack,
				hyperNodeOrders: 4 * subGroups,
			},
		},
		{
			name:            "ranked for the job: the trial in the only zone is kept",
			zones:           1,
			subGroupJobRank: true,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerZone,
				// Nothing is discarded or replayed. A single zone is not scored
				// for the job.
				allocates: tasks, hyperNodeOrders: subGroups,
			},
			placed: tasks,
		},
		{
			name:            "ranked for the job: the first zone that fits is the only one tried",
			zones:           2,
			subGroupJobRank: true,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerZone,
				// Every zone is scored once for every SubGroup.
				allocates: tasks, hyperNodeOrders: 2*subGroups + subGroups,
			},
			placed: tasks,
		},
		{
			name:            "ranked for the job: the trials do not grow with the number of zones",
			zones:           8,
			subGroupJobRank: true,
			want: searchCallbackCounts{
				taskAttempts: tasks, predicates: predicatesPerZone,
				allocates: tasks, hyperNodeOrders: 8*subGroups + subGroups,
			},
			placed: tasks,
		},
		{
			name:            "ranked for the job: zones that fit no task are scored and tried",
			zones:           4,
			tainted:         true,
			subGroupJobRank: true,
			// As without the rank of the zones, which are scored in addition.
			want: searchCallbackCounts{
				taskAttempts: 4 * subGroups * racksPerZone, predicates: 4 * subGroups * racksPerZone * nodesPerRack,
				hyperNodeOrders: 4*subGroups + 4*subGroups,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree(slices.Repeat([]int{racksPerZone}, tt.zones), nodesPerRack,
				api.BuildResourceList(taskCPU, "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			if tt.tainted {
				tree.taintNodes()
			}
			podGroup, pods := searchTestSubGroupJob(subGroups, tasksPerSubGroup, api.BuildResourceList(taskCPU, "1Gi"))
			// The Job controller sets minResources to the sum of the requests,
			// which is more than a rack has, so the job is tried in zones only.
			minResources := api.BuildResourceList("16", "4Gi")
			podGroup.Spec.MinResources = &minResources
			keys := []string{conf.EnableHyperNodeRankVerifyKey}
			if tt.subGroupJobRank {
				keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
			}
			callbacks := &searchCallbacks{}
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}

			ssn := fixture.execute(t, callbacks, keys...)

			assert.Equal(t, tt.want, callbacks.counts())
			placed := placedNodes(ssn.Jobs[searchTestJobID()])
			require.Len(t, placed, tt.placed)
			zones := sets.New[string]()
			for _, node := range placed {
				zones.Insert(tree.zoneOfNode(node))
			}
			assert.LessOrEqual(t, zones.Len(), 1, "the tasks must share one zone")
		})
	}
}

// searchTestPlacement tells where the tasks of a job are bound.
type searchTestPlacement struct {
	// tasks is the number of tasks that are bound.
	tasks int
	zones sets.Set[string]
	// racks are the racks of the bound tasks of every subJob.
	racks map[api.SubJobID]sets.Set[string]
}

// describeSubGroupPlacement tells, for every job of the session with tasks
// that the action placed and handed over to be bound, where they are.
func describeSubGroupPlacement(ssn *framework.Session, tree *rackTree) map[api.JobID]searchTestPlacement {
	placements := map[api.JobID]searchTestPlacement{}
	for id, job := range ssn.Jobs {
		placement := searchTestPlacement{zones: sets.New[string](), racks: map[api.SubJobID]sets.Set[string]{}}
		for _, task := range job.TaskStatusIndex[api.Binding] {
			placement.tasks++
			placement.zones.Insert(tree.zoneOfNode(task.NodeName))
			subJob := job.TaskToSubJob[task.UID]
			if placement.racks[subJob] == nil {
				placement.racks[subJob] = sets.New[string]()
			}
			placement.racks[subJob].Insert(tree.rackOfNode[task.NodeName])
		}
		if placement.tasks > 0 {
			placements[id] = placement
		}
	}
	return placements
}

// Ranking the zones for a job with SubGroups can choose another zone than
// trying all of them, but it places the jobs that trying all places, and no
// others: as many tasks are bound, every SubGroup in one rack and every job in
// one zone.
// A zone that ranks first and in which the job turns out not to fit is left
// for the next one.
func TestAllocateRankVerifySubGroupJobPlacesTheSameJobs(t *testing.T) {
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	// run runs the action once and returns the session with its tree.
	type run func(t *testing.T, keys ...string) (*framework.Session, *rackTree)
	benchmark := func(shape searchBenchShape, workload searchBenchWorkload) run {
		return func(t *testing.T, keys ...string) (*framework.Session, *rackTree) {
			fixture := newSearchBenchFixture(t, shape, workload)
			ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(keys...))
			t.Cleanup(func() {
				framework.CloseSession(ssn)
				cache.ShutdownMockSchedulerCache(fixture.cache)
			})
			New().Execute(ssn)
			return ssn, fixture.tree
		}
	}
	// zoneJob returns a job of two SubGroups of two tasks that request 6 CPUs.
	// Racks have two nodes, so a SubGroup needs a rack to itself and the job
	// needs a zone.
	zoneJob := func(tree *rackTree, selector map[string]string, occupants []*v1.Pod) run {
		return func(t *testing.T, keys ...string) (*framework.Session, *rackTree) {
			podGroup, pods := searchTestSubGroupJob(2, 2, api.BuildResourceList("6", "1Gi"))
			for _, pod := range pods {
				pod.Spec.NodeSelector = selector
			}
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: append(pods, occupants...)}
			return fixture.execute(t, &searchCallbacks{}, keys...), tree
		}
	}

	type test struct {
		name string
		run  run
		// wantTasks is the number of tasks that are bound, and wantZone the
		// zone of the job when the scenario decides it.
		wantTasks int
		wantZone  string
	}
	var tests []test
	for _, tt := range searchBenchTestCases() {
		if tt.workload.subGroups > 0 {
			tests = append(tests, test{name: tt.name, run: benchmark(tt.shape, tt.workload), wantTasks: tt.workload.placeableTasks()})
		}
	}
	// The first zone is the fuller one, so it ranks first: 2 CPUs are in use
	// on each of its nodes, which leaves room for a task. The pods select the
	// nodes of the second zone.
	selected := newRackTree([]int{2, 2}, 2, nodeResources)
	pool := map[string]string{"pool": "a"}
	selected.labelRack(1, 0, pool)
	selected.labelRack(1, 1, pool)
	var selectedOccupants []*v1.Pod
	for rack := 0; rack < 2; rack++ {
		selectedOccupants = append(selectedOccupants, searchTestOccupants(0, rack, []int{2, 2})...)
	}
	tests = append(tests, test{
		name:      "the nodes of the best-ranked zone reject the pods",
		run:       zoneJob(selected, pool, selectedOccupants),
		wantTasks: 4,
		wantZone:  rackTreeZone(1),
	})
	// The first zone ranks first: 3 CPUs are in use on each node of its three
	// racks. It has 30 CPUs left, more than the 24 the job requests, but no
	// rack has the 12 CPUs of a SubGroup.
	fragmented := newRackTree([]int{3, 2}, 2, nodeResources)
	var fragmentedOccupants []*v1.Pod
	for rack := 0; rack < 3; rack++ {
		fragmentedOccupants = append(fragmentedOccupants, searchTestOccupants(0, rack, []int{3, 3})...)
	}
	tests = append(tests, test{
		name:      "the best-ranked zone has room in total and in no rack",
		run:       zoneJob(fragmented, nil, fragmentedOccupants),
		wantTasks: 4,
		wantZone:  rackTreeZone(1),
	})

	// Both SubGroups fit the only rack, which a plugin scores negative
	// infinity: a SubGroup is not placed in such a rack, whether or not the
	// rack is ranked for the job.
	tests = append(tests, test{
		name: "the only rack scores negative infinity",
		run: func(t *testing.T, keys ...string) (*framework.Session, *rackTree) {
			tree := newRackTree([]int{1}, 2, nodeResources)
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("1", "1Gi"))
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			callbacks := &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 0): math.Inf(-1)}}
			return fixture.execute(t, callbacks, keys...), tree
		},
	})

	for _, tt := range tests {
		for _, fitBound := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fitBound=%t", tt.name, fitBound), func(t *testing.T) {
				tasks := map[bool]map[api.JobID]int{}
				results := map[bool]string{}
				for _, subGroupJobRank := range []bool{false, true} {
					keys := fitTestOptions(fitBound, conf.EnableHyperNodeRankVerifyKey)
					if subGroupJobRank {
						keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
					}
					ssn, tree := tt.run(t, keys...)

					tasks[subGroupJobRank] = map[api.JobID]int{}
					placed := 0
					for id, placement := range describeSubGroupPlacement(ssn, tree) {
						tasks[subGroupJobRank][id] = placement.tasks
						placed += placement.tasks
						assert.Len(t, placement.zones, 1, "zones of job %s, subGroupJobRank=%t", id, subGroupJobRank)
						if tt.wantZone != "" {
							assert.Equal(t, []string{tt.wantZone}, sets.List(placement.zones), "subGroupJobRank=%t", subGroupJobRank)
						}
						for subJob, racks := range placement.racks {
							assert.Len(t, racks, 1, "racks of SubGroup %s, subGroupJobRank=%t", subJob, subGroupJobRank)
						}
					}
					require.Equal(t, tt.wantTasks, placed, "subGroupJobRank=%t", subGroupJobRank)
					results[subGroupJobRank] = describeSearchResult(ssn)
				}
				assert.Equal(t, tasks[false], tasks[true])
				if tt.wantTasks == 0 {
					// What is reported for jobs that are not placed is the same.
					assert.Equal(t, results[false], results[true])
				}
			})
		}
	}
}

// What a job with SubGroups that fits no zone reports does not depend on
// whether the zones are ranked for the job: it is what trying the zones in the
// order of their names leaves, whatever order they were tried in. That is the
// fit errors of the last zone by name and, for a task that was placed in the
// trial of a zone, the Schedulable reason and the node of the last such zone
// by name.
//
// With the decision record the job reports the summary of its own search as
// well: how the racks and the zones it was tried in were left. The searches of
// its SubGroups inside them are not reported, and the tasks report what they
// report without the record.
func TestAllocateRankVerifySubGroupJobFitErrors(t *testing.T) {
	const (
		nodesPerRack = 4
		group0Task0  = searchTestJob + "-group-0-task-0"
		group0Task1  = searchTestJob + "-group-0-task-1"
		group1Task0  = searchTestJob + "-group-1-task-0"
		group1Task1  = searchTestJob + "-group-1-task-1"
	)
	const hyperNodeSummary = "HyperNode: 9/10 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 3/3; tier-1 6/6"
	schedulable := func(task, node string) string {
		return "Pod " + searchTestNamespace + "/" + task + " can possibly be assigned to " + node + ", once minAvailable is satisfied; " + hyperNodeSummary
	}
	inLastRack := "In hyperNode " + rackTreeRack(2, 1) + ": "

	tests := []struct {
		name string
		// usedCPU lists the CPUs in use on the four 8-CPU nodes of the two
		// racks of every zone. A task requests 4 CPUs, a SubGroup has two
		// tasks and the job two SubGroups.
		usedCPU [3][2][nodesPerRack]int
		want    searchTestReport
		// wantWithFitBound is what the job reports with the fit bound.
		wantWithFitBound searchTestReport
		// wantSearch is the summary of the search that the job reports with
		// the decision record, and wantSearchWithFitBound the one it reports
		// with the fit bound as well.
		wantSearch             string
		wantSearchWithFitBound string
	}{
		{
			// The first zone is the least full, so ranking the zones tries it
			// last, after the two others in either order.
			//  - The first zone has a rack whose first node has room for a
			//    SubGroup and a rack without room for a task: the first
			//    SubGroup is placed.
			//  - The racks of the second zone have room for one task: the
			//    first task of either SubGroup is placed.
			//  - The racks of the last zone have no room for a task.
			name: "the first zone by name is tried last, and the zones fail for different tasks",
			usedCPU: [3][2][nodesPerRack]int{
				{{0, 8, 8, 8}, {5, 5, 5, 5}},
				{{4, 6, 6, 8}, {4, 6, 6, 8}},
				{{6, 6, 6, 6}, {6, 6, 6, 6}},
			},
			want: searchTestReport{
				fitError: "pod group is not ready, 4 Pending, 4 minAvailable; Pending: 1 Unschedulable, 3 Schedulable. " + hyperNodeSummary +
					"; Node: " + group0Task0 + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				reasons: map[string]string{
					group0Task0: api.PodReasonSchedulable, group0Task1: api.PodReasonSchedulable,
					group1Task0: api.PodReasonSchedulable, group1Task1: api.PodReasonUnschedulable,
				},
				messages: map[string]string{
					group0Task0: schedulable(group0Task0, rackTreeNode(1, 1, 0)),
					group0Task1: schedulable(group0Task1, rackTreeNode(0, 0, 0)),
					group1Task0: schedulable(group1Task0, rackTreeNode(1, 1, 0)),
					group1Task1: hyperNodeSummary,
				},
			},
			// The racks without room for a SubGroup are left out, so tasks
			// are placed in the first rack of the first zone only.
			wantWithFitBound: searchTestReport{
				fitError: "pod group is not ready, 4 Pending, 4 minAvailable; Pending: 2 Schedulable, 2 Unschedulable. " + hyperNodeSummary +
					"; Node: " + group0Task0 + ": " + inLastRack + "resources fit at most 0 of 2 required pods: Insufficient cpu.",
				reasons: map[string]string{
					group0Task0: api.PodReasonSchedulable, group0Task1: api.PodReasonSchedulable,
					group1Task0: api.PodReasonUnschedulable, group1Task1: api.PodReasonUnschedulable,
				},
				messages: map[string]string{
					group0Task0: schedulable(group0Task0, rackTreeNode(0, 0, 0)),
					group0Task1: schedulable(group0Task1, rackTreeNode(0, 0, 0)),
					group1Task0: hyperNodeSummary + "; Node: " + inLastRack + "resources fit at most 0 of 2 required pods: Insufficient cpu.",
					group1Task1: hyperNodeSummary,
				},
			},
			wantSearch: "no placement found, tier-2: 3 failed verification; tier-1: 6 failed verification",
			// Only the first rack of the first zone has room for a SubGroup:
			// it is tried as a rack and as a part of its zone.
			wantSearchWithFitBound: "no placement found, tier-2: 1 failed verification, 2 skipped by resources; " +
				"tier-1: 1 failed verification, 5 skipped by resources",
		},
		{
			// Every rack has room for the first task of a SubGroup, so the
			// zones score the same and are ranked in random order.
			name: "equally full zones fail for the same task",
			usedCPU: [3][2][nodesPerRack]int{
				{{4, 6, 6, 8}, {4, 6, 6, 8}},
				{{4, 6, 6, 8}, {4, 6, 6, 8}},
				{{4, 6, 6, 8}, {4, 6, 6, 8}},
			},
			want: searchTestReport{
				fitError: "pod group is not ready, 4 Pending, 4 minAvailable; Pending: 2 Schedulable, 2 Unschedulable. " + hyperNodeSummary +
					"; Node: " + group0Task1 + ": " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				reasons: map[string]string{
					group0Task0: api.PodReasonSchedulable, group0Task1: api.PodReasonUnschedulable,
					group1Task0: api.PodReasonSchedulable, group1Task1: api.PodReasonUnschedulable,
				},
				messages: map[string]string{
					group0Task0: schedulable(group0Task0, rackTreeNode(2, 1, 0)),
					group0Task1: hyperNodeSummary + "; Node: " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
					group1Task0: schedulable(group1Task0, rackTreeNode(2, 1, 0)),
					group1Task1: hyperNodeSummary + "; Node: " + inLastRack + "0/4 nodes are unavailable: 4 Insufficient cpu.",
				},
			},
			wantWithFitBound: searchTestReport{
				fitError: "pod group is not ready, 4 Pending, 4 minAvailable; Pending: 4 Unschedulable. " + hyperNodeSummary +
					"; Node: " + group0Task0 + ": " + inLastRack + "resources fit at most 1 of 2 required pods: Insufficient cpu.",
				reasons: map[string]string{
					group0Task0: api.PodReasonUnschedulable, group0Task1: api.PodReasonUnschedulable,
					group1Task0: api.PodReasonUnschedulable, group1Task1: api.PodReasonUnschedulable,
				},
				messages: map[string]string{
					group0Task0: hyperNodeSummary + "; Node: " + inLastRack + "resources fit at most 1 of 2 required pods: Insufficient cpu.",
					group0Task1: hyperNodeSummary,
					group1Task0: hyperNodeSummary + "; Node: " + inLastRack + "resources fit at most 1 of 2 required pods: Insufficient cpu.",
					group1Task1: hyperNodeSummary,
				},
			},
			wantSearch: "no placement found, tier-2: 3 failed verification; tier-1: 6 failed verification",
			// No rack has room for a SubGroup, so no SubGroup is tried
			// anywhere.
			wantSearchWithFitBound: "no placement exists, tier-2: 3 skipped by resources; tier-1: 6 skipped by resources",
		},
	}
	for _, tt := range tests {
		for _, subGroupJobRank := range []bool{false, true} {
			for _, fitBound := range []bool{false, true} {
				for _, decisionRecord := range []bool{false, true} {
					name := fmt.Sprintf("%s/subGroupJobRank=%t/fitBound=%t", tt.name, subGroupJobRank, fitBound)
					if decisionRecord {
						name += "/decisionRecord"
					}
					t.Run(name, func(t *testing.T) {
						tree := newRackTree([]int{2, 2, 2}, nodesPerRack, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
						podGroup, pods := searchTestSubGroupJob(2, 2, api.BuildResourceList("4", "1Gi"))
						for zone := range tt.usedCPU {
							for rack := range tt.usedCPU[zone] {
								pods = append(pods, searchTestOccupants(zone, rack, tt.usedCPU[zone][rack][:])...)
							}
						}
						keys := []string{conf.EnableHyperNodeRankVerifyKey}
						if subGroupJobRank {
							keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
						}
						want, wantSearch := tt.want, tt.wantSearch
						if fitBound {
							keys = append(keys, conf.EnableHyperNodeFitBoundKey)
							want, wantSearch = tt.wantWithFitBound, tt.wantSearchWithFitBound
						}
						wantFitError := want.fitError
						if decisionRecord {
							keys = append(keys, conf.EnableHyperNodeDecisionRecordKey)
							wantFitError = strings.Replace(wantFitError, hyperNodeSummary, hyperNodeSummary+"; Search: "+wantSearch, 1)
						}
						fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}

						ssn := fixture.execute(t, &searchCallbacks{}, keys...)

						job := ssn.Jobs[searchTestJobID()]
						require.Empty(t, placedNodes(job))
						assert.Equal(t, wantFitError, job.FitError())
						for _, task := range job.Tasks {
							reason, message, _ := job.TaskSchedulingReason(task.UID)
							assert.Equal(t, want.reasons[task.Name], reason, "reason of %s", task.Name)
							assert.Equal(t, want.messages[task.Name], message, "message of %s", task.Name)
						}
					})
				}
			}
		}
	}
}

// searchTestTerminating returns a pod that is terminating on the node. It uses
// the CPUs, and as many Gi of memory, until it has gone: no task can be bound
// to them, and a task can wait for them.
func searchTestTerminating(node string, cpu int) *v1.Pod {
	pod := util.BuildPod(searchTestNamespace, "terminating-"+node, node, v1.PodRunning,
		api.BuildResourceList(fmt.Sprintf("%d", cpu), fmt.Sprintf("%dGi", cpu)), searchTestOccupantJob, nil, nil)
	pod.DeletionTimestamp = ptr.To(metav1.Now())
	return pod
}

// zoneOffer is what a zone of two racks with one node of 8 CPUs each offers a
// job of two SubGroups, each of which requests 6 CPUs and needs a rack.
type zoneOffer int

const (
	// zoneFree: the nodes are empty, so the job can be bound.
	zoneFree zoneOffer = iota
	// zoneReleasing: a pod that is terminating uses 4 CPUs of either node, so
	// the job can only wait for them.
	zoneReleasing
	// zoneRejecting: the nodes do not match the node selector of the pods.
	zoneRejecting
	// zoneHalfFree: the nodes are empty, and only the node of the first rack
	// matches the node selector of the pods: one SubGroup can be bound, and
	// the node of the second rack rejects the other one.
	zoneHalfFree
	// zoneOneRack: the node of the first rack is empty, and a pod uses 4 CPUs
	// of the other one: one SubGroup can be bound, and no rack has the
	// resources of the other one.
	zoneOneRack
)

// waitTestFixture returns a job with SubGroups that must fit into one zone, in
// a tree that has a zone for every offer. The tasks of a SubGroup share its 6
// CPUs. The Job controller sets minResources to the sum of the requests, which
// is more than a rack has, so the job is tried in zones only.
func waitTestFixture(tasksPerSubGroup int, offers ...zoneOffer) searchFixture {
	tree := newRackTree(slices.Repeat([]int{2}, len(offers)), 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	podGroup, pods := searchTestSubGroupJob(2, tasksPerSubGroup, api.BuildResourceList(fmt.Sprintf("%d", 6/tasksPerSubGroup), "1Gi"))
	minResources := api.BuildResourceList("12", fmt.Sprintf("%dGi", 2*tasksPerSubGroup))
	podGroup.Spec.MinResources = &minResources
	pool := map[string]string{"pool": "a"}
	for _, pod := range pods {
		pod.Spec.NodeSelector = pool
	}
	for zone, offer := range offers {
		for rack := 0; rack < 2; rack++ {
			if offer != zoneRejecting && !(offer == zoneHalfFree && rack > 0) {
				tree.labelRack(zone, rack, pool)
			}
			if offer == zoneReleasing {
				pods = append(pods, searchTestTerminating(rackTreeNode(zone, rack, 0), 4))
			}
			if offer == zoneOneRack && rack > 0 {
				pods = append(pods, searchTestOccupant(rackTreeNode(zone, rack, 0), api.BuildResourceList("4", "1Gi")))
			}
		}
	}
	return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
}

// waitTestRank returns the scores by which the plugin of the callbacks makes
// the zones rank for a job in the given order, whatever the other plugins
// score them.
func waitTestRank(zones ...int) map[string]float64 {
	scores := map[string]float64{}
	for i, zone := range zones {
		scores[rackTreeZone(zone)] = float64(1000 * (len(zones) - i))
	}
	return scores
}

// The zones are ranked for a job with SubGroups by what the plugins make of a
// zone as a whole. network-topology-aware counts what a pod that is terminating
// uses as in use, so a zone in which the job can only wait for such resources
// can rank before a zone in which it can be bound now. The search that tries
// all scores a SubGroup in the rack it selects, where one that waits scores
// nothing, and binds the job.
//
// The job is therefore placed in the first zone, in rank order, that makes it
// ready. A zone in which it can only wait is given up while other zones
// remain, and tried again when none of them made the job ready.
func TestAllocateRankVerifySubGroupJobPrefersReady(t *testing.T) {
	// A SubGroup is one task.
	const tasks = 2
	searches := []struct {
		name string
		keys []string
		// rankedForJob tells that the zones are ranked for the job.
		rankedForJob bool
	}{
		{name: "no argument"},
		{name: "trying all", keys: []string{conf.EnableDeterministicTieBreakKey}},
		{name: "rankVerify", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}},
		{
			name:         "subGroupJobRank",
			keys:         []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey},
			rankedForJob: true,
		},
		{
			name: "subGroupJobRank and fitBound",
			keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey,
				conf.EnableHyperNodeFitBoundKey},
			rankedForJob: true,
		},
	}
	tests := []struct {
		name   string
		offers []zoneOffer
		// rank lists the zones in the order a plugin ranks them for the job.
		// Without it the rank is that of network-topology-aware.
		rank []int
		// wantZone is the zone of the job and wantStatus the status of its
		// tasks, with every search.
		wantZone   int
		wantStatus api.TaskStatus
		// tied tells that the search that tries all scores the zones the same,
		// so that it places the job in either.
		tied bool
		// want counts the callbacks when the zones are ranked for the job.
		want searchCallbackCounts
	}{
		{
			// The first zone is the fuller one and ranks first. Its trial is
			// discarded for the second zone.
			name:       "the best-ranked zone waits and the other binds",
			offers:     []zoneOffer{zoneReleasing, zoneFree},
			wantZone:   1,
			wantStatus: api.Binding,
			want:       searchCallbackCounts{taskAttempts: 2 * tasks, allocates: 2 * tasks, deallocates: tasks},
		},
		{
			// The trial that makes the job ready is kept at once.
			name:       "the best-ranked zone binds and the other waits",
			offers:     []zoneOffer{zoneFree, zoneReleasing},
			rank:       []int{0, 1},
			wantZone:   0,
			wantStatus: api.Binding,
			want:       searchCallbackCounts{taskAttempts: tasks, allocates: tasks},
		},
		{
			// A zone that ranks after one that binds the job is not tried.
			name:       "the best-ranked zone waits, the next one binds and the last one is not tried",
			offers:     []zoneOffer{zoneReleasing, zoneFree, zoneFree},
			rank:       []int{0, 1, 2},
			wantZone:   1,
			wantStatus: api.Binding,
			tied:       true,
			want:       searchCallbackCounts{taskAttempts: 2 * tasks, allocates: 2 * tasks, deallocates: tasks},
		},
		{
			// Both trials are discarded, and the job is tried again in the
			// zone that ranks first.
			name:       "both zones wait",
			offers:     []zoneOffer{zoneReleasing, zoneReleasing},
			rank:       []int{1, 0},
			wantZone:   1,
			wantStatus: api.Pipelined,
			tied:       true,
			want:       searchCallbackCounts{taskAttempts: 3 * tasks, allocates: 3 * tasks, deallocates: 2 * tasks},
		},
		{
			// A SubGroup is tried in either rack of the zone that rejects it.
			name:       "the best-ranked zone waits and the other fails",
			offers:     []zoneOffer{zoneReleasing, zoneRejecting},
			rank:       []int{0, 1},
			wantZone:   0,
			wantStatus: api.Pipelined,
			want:       searchCallbackCounts{taskAttempts: 2*tasks + 2*tasks, allocates: 2 * tasks, deallocates: tasks},
		},
		{
			// The trial in the last zone is kept at once: no zone is left that
			// could be preferred to it.
			name:       "the best-ranked zone fails and the other waits",
			offers:     []zoneOffer{zoneRejecting, zoneReleasing},
			rank:       []int{0, 1},
			wantZone:   1,
			wantStatus: api.Pipelined,
			want:       searchCallbackCounts{taskAttempts: 2*tasks + tasks, allocates: tasks},
		},
	}
	for _, tt := range tests {
		for _, search := range searches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				fixture := waitTestFixture(1, tt.offers...)
				callbacks := &searchCallbacks{scoresAlone: waitTestRank(tt.rank...)}

				ssn := fixture.execute(t, callbacks, search.keys...)

				job := ssn.Jobs[searchTestJobID()]
				require.Len(t, job.Tasks, tasks)
				zones := sets.New[string]()
				for _, task := range job.Tasks {
					assert.Equal(t, tt.wantStatus, task.Status, "status of %s", task.Name)
					zones.Insert(fixture.tree.zoneOfNode(task.NodeName))
				}
				assert.Equal(t, tt.wantStatus == api.Binding, ssn.JobReady(job))
				if search.rankedForJob || !tt.tied {
					assert.Equal(t, []string{rackTreeZone(tt.wantZone)}, sets.List(zones))
				} else {
					assert.Len(t, zones, 1)
				}
				if search.rankedForJob {
					counts := callbacks.counts()
					counts.predicates, counts.hyperNodeOrders = 0, 0
					assert.Equal(t, tt.want, counts)
				}
			})
		}
	}
}

// describeWaitTestJob lists what the search left on the job of the search
// tests besides what describeSearchResult tells: where the job and its
// SubGroups are allocated and nominated to, and for every task its status, its
// node, the node in its pod, the HyperNode a trial wrote into it, the node it
// is nominated to and whether a trial that was discarded left a transaction on
// it.
func describeWaitTestJob(ssn *framework.Session) string {
	job := ssn.Jobs[searchTestJobID()]
	lines := []string{fmt.Sprintf("job allocated to %q", job.AllocatedHyperNode)}
	for _, id := range sets.List(sets.KeySet(job.SubJobs)) {
		subJob := job.SubJobs[id]
		lines = append(lines, fmt.Sprintf("subJob %s allocated to %q, nominated to %q", id, subJob.AllocatedHyperNode, subJob.NominatedHyperNode))
	}
	var tasks []string
	for _, task := range job.Tasks {
		tasks = append(tasks, fmt.Sprintf("task %s is %s on %q, pod on %q, in %q, nominated to %q, last transaction: %t",
			task.Name, task.Status, task.NodeName, task.Pod.Spec.NodeName, task.JobAllocatedHyperNode, task.Pod.Status.NominatedNodeName,
			task.LastTransaction != nil))
	}
	sort.Strings(tasks)
	return strings.Join(append(lines, tasks...), "\n")
}

// zonesTakenOnce is a plugin whose nodes take the tasks of a job until a task
// is taken off a node of their zone again: a trial in a zone works once.
type zonesTakenOnce struct {
	tree  *rackTree
	mutex sync.Mutex
	given sets.Set[string]
	// rejected is a prefix of the names of the pods that the nodes of such
	// a zone take no more. Without it they take none.
	rejected string
	// refused is a pod that the plugin refuses when the pod is placed on a
	// node of such a zone, which no trial does.
	refused string
}

func (p *zonesTakenOnce) Name() string { return "zones-taken-once" }

func (p *zonesTakenOnce) OnSessionOpen(ssn *framework.Session) {
	ssn.AddPredicateFn(p.Name(), func(task *api.TaskInfo, node *api.NodeInfo) error {
		p.mutex.Lock()
		defer p.mutex.Unlock()
		if strings.HasPrefix(task.Name, p.rejected) && p.given.Has(p.tree.zoneOfNode(node.Name)) {
			return api.NewFitErrWithStatus(task, node, &api.Status{Code: api.Unschedulable, Reason: "the zone was given up"})
		}
		return nil
	})
	ssn.AddEventHandler(&framework.EventHandler{
		AllocateFunc: func(event *framework.Event) {
			p.mutex.Lock()
			defer p.mutex.Unlock()
			if event.Task.Name == p.refused && p.given.Has(p.tree.zoneOfNode(event.Task.NodeName)) {
				event.Err = fmt.Errorf("the zone of node %s was given up", event.Task.NodeName)
			}
		},
		DeallocateFunc: func(event *framework.Event) {
			p.mutex.Lock()
			defer p.mutex.Unlock()
			p.given.Insert(p.tree.zoneOfNode(event.Task.NodeName))
		},
	})
}

func (p *zonesTakenOnce) OnSessionClose(*framework.Session) {}

// withPlugin returns the fixture with the plugin as the last one of its
// tiers, or as a tier before them. The plugin has the given callbacks on.
func (f searchFixture) withPlugin(plugin framework.Plugin, option conf.PluginOption, tierBefore bool) searchFixture {
	tiers := f.tiers
	if tiers == nil {
		tiers = searchTestTiers()
	}
	option.Name = plugin.Name()
	if tierBefore {
		f.tiers = append([]conf.Tier{{Plugins: []conf.PluginOption{option}}}, tiers...)
	} else {
		f.tiers = slices.Clone(tiers)
		last := len(f.tiers) - 1
		f.tiers[last].Plugins = append(slices.Clone(f.tiers[last].Plugins), option)
	}
	plugins := map[string]framework.PluginBuilder{plugin.Name(): func(framework.Arguments) framework.Plugin { return plugin }}
	for name, builder := range f.plugins {
		plugins[name] = builder
	}
	f.plugins = plugins
	return f
}

// withZonesTakenOnce returns the fixture with a plugin by which a trial in a
// zone works once (see zonesTakenOnce).
func (f searchFixture) withZonesTakenOnce(rejected, refused string) searchFixture {
	once := &zonesTakenOnce{tree: f.tree, given: sets.New[string](), rejected: rejected, refused: refused}
	return f.withPlugin(once, conf.PluginOption{EnabledPredicate: ptr.To(true)}, false)
}

// A zone in which the job waits is tried again when no other zone made the job
// ready. The second trial need not place the job as the first one did. When
// it places no task, the tasks are placed again where the first trial placed
// them, and the plugins are told so without being asked whether the tasks fit.
//
// Either way, what is left is what a single trial in the zone leaves: the same
// tasks are on the same nodes and report the same, the same is decided for
// the job and its SubGroups, and nothing tells of the trials that were
// discarded. The single trial is that of the zone when it ranks last, which is
// kept at once.
func TestAllocateRankVerifySubGroupJobTriedAgain(t *testing.T) {
	const (
		subGroups = 2
		// The tasks of a SubGroup share its 6 CPUs. Where the job waits, a
		// node has 4 CPUs free for the first task of a SubGroup, and the
		// second task waits for the others.
		tasksPerSubGroup = 2
		tasks            = subGroups * tasksPerSubGroup
		secondSubGroup   = searchTestJob + "-group-1-"
		// lastTask is the task that is placed last.
		lastTask = secondSubGroup + "task-1"
	)
	tests := []struct {
		name string
		// best is what the zone offers that ranks first, in which the job
		// waits, and other what the zone offers that ranks after it.
		best, other zoneOffer
		// once tells that a zone takes tasks in one trial only: all tasks, or
		// those whose names begin with rejected. refused is a task that
		// cannot be placed in the zone again either.
		once     bool
		rejected string
		refused  string
		// waitsWithAnyTask lets the job wait with whatever it has placed.
		waitsWithAnyTask bool
		// wantSingleTrial tells that the job is left as by the single trial.
		// Otherwise wantBound and wantWaiting count its tasks.
		wantSingleTrial        bool
		wantBound, wantWaiting int
		// wantAllocates and wantDeallocates count the events of the tasks.
		wantAllocates, wantDeallocates int64
	}{
		{
			// The first trial is discarded and the second one is kept.
			name:            "the second trial places the job again",
			best:            zoneReleasing,
			other:           zoneRejecting,
			wantSingleTrial: true,
			wantAllocates:   2 * tasks, wantDeallocates: tasks,
		},
		{
			// The first trial is discarded, the second one places no task,
			// and the tasks of the first one are placed again.
			name:            "the second trial places no task",
			best:            zoneReleasing,
			other:           zoneRejecting,
			once:            true,
			wantSingleTrial: true,
			wantAllocates:   2 * tasks, wantDeallocates: tasks,
		},
		{
			// The first trial bound one SubGroup, with which the job waits.
			// The job reports that no rack has the resources of the other
			// SubGroup, as after the first trial: in the second one, which
			// placed no task, the rack of the first SubGroup had them.
			name:             "the second trial places no task of a job that waits with one SubGroup",
			best:             zoneOneRack,
			other:            zoneRejecting,
			once:             true,
			waitsWithAnyTask: true,
			wantSingleTrial:  true,
			wantAllocates:    2 * tasksPerSubGroup, wantDeallocates: tasksPerSubGroup,
		},
		{
			// The job is left in the zone that ranks first.
			name:        "no second trial places a task in either of two zones",
			best:        zoneReleasing,
			other:       zoneReleasing,
			once:        true,
			wantBound:   subGroups,
			wantWaiting: subGroups,
			// Two first trials, and the tasks of one are placed again.
			wantAllocates: 3 * tasks, wantDeallocates: 2 * tasks,
		},
		{
			// The trial in the other zone binds a SubGroup, which writes the
			// node into its pods, and is discarded. The pods of the tasks
			// that wait name no node again, as after the first trial.
			name:          "the other zone placed tasks in between",
			best:          zoneReleasing,
			other:         zoneHalfFree,
			once:          true,
			wantBound:     subGroups,
			wantWaiting:   subGroups,
			wantAllocates: 2*tasks + tasksPerSubGroup, wantDeallocates: tasks + tasksPerSubGroup,
		},
		{
			// The task that is refused is the last one to be placed again:
			// the three before it are taken off their nodes, and the job
			// has no zone.
			name:          "a task cannot be placed again",
			best:          zoneReleasing,
			other:         zoneRejecting,
			once:          true,
			refused:       lastTask,
			wantAllocates: 2 * tasks, wantDeallocates: 2 * tasks,
		},
		{
			// The second trial is kept with the first SubGroup alone. What
			// the first trial decided for the second SubGroup is dropped.
			name:             "the second trial places one SubGroup only",
			best:             zoneReleasing,
			other:            zoneRejecting,
			once:             true,
			rejected:         secondSubGroup,
			waitsWithAnyTask: true,
			wantBound:        1,
			wantWaiting:      1,
			wantAllocates:    tasks + tasksPerSubGroup, wantDeallocates: tasks,
		},
	}
	for _, tt := range tests {
		for _, fitBound := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fitBound=%t", tt.name, fitBound), func(t *testing.T) {
				keys := fitTestOptions(fitBound, conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey)
				// search runs the search with the zones ranked in the given
				// order. It returns the job, what the search left and the
				// events it caused.
				search := func(rank ...int) (*api.JobInfo, string, searchCallbackCounts) {
					fixture := waitTestFixture(tasksPerSubGroup, tt.best, tt.other)
					if tt.once {
						fixture = fixture.withZonesTakenOnce(tt.rejected, tt.refused)
					}
					if tt.waitsWithAnyTask {
						fixture = fixture.withPlugin(fitTestVoter{}, conf.PluginOption{EnabledJobPipelined: ptr.To(true)}, true)
					}
					callbacks := &searchCallbacks{scoresAlone: waitTestRank(rank...)}
					ssn, test := fixture.open(callbacks, keys...)
					t.Cleanup(test.Close)
					action := New()
					test.Run([]framework.Action{action})

					job := ssn.Jobs[searchTestJobID()]
					decided := action.recorder.jobDecisions[job.UID]
					left := strings.Join([]string{
						describeSearchResult(ssn), describeWaitTestJob(ssn),
						fmt.Sprintf("decided: job in %q, subJobs in %v", decided, action.recorder.subJobDecisions[job.UID][decided]),
					}, "\n")
					// Whatever the trials did: the tasks are in the zone that
					// was decided, which is the first one, the decision names
					// the SubGroups that have tasks there, and a pod names a
					// node only when its task is bound to it.
					placed := sets.New[api.SubJobID]()
					for _, task := range job.Tasks {
						subJob := job.SubJobs[job.TaskToSubJob[task.UID]]
						require.NotNil(t, subJob, "SubJob of %s", task.Name)
						assert.Same(t, task, subJob.Tasks[task.UID], "SubJob task %s", task.Name)
						assert.Same(t, task, subJob.TaskStatusIndex[task.Status][task.UID], "SubJob status of %s", task.Name)
						for status, indexed := range subJob.TaskStatusIndex {
							if status != task.Status {
								assert.NotContains(t, indexed, task.UID, "stale SubJob status %v of %s", status, task.Name)
							}
						}
						if task.Status != api.Allocated && task.Status != api.Pipelined {
							continue
						}
						placed.Insert(job.TaskToSubJob[task.UID])
						assert.Equal(t, rackTreeZone(0), fixture.tree.zoneOfNode(task.NodeName), "zone of %s", task.Name)
						assert.Equal(t, rackTreeZone(0), decided, "zone of the decision")
						if task.Status == api.Pipelined {
							assert.Empty(t, task.Pod.Spec.NodeName, "node in the pod of %s, which waits", task.Name)
						}
					}
					assert.Equal(t, placed, sets.KeySet(action.recorder.subJobDecisions[job.UID][decided]), "SubGroups of the decision")
					return job, left, callbacks.counts()
				}

				job, left, counts := search(0, 1)

				assert.Equal(t, tt.wantAllocates, counts.allocates)
				assert.Equal(t, tt.wantDeallocates, counts.deallocates)
				if !tt.wantSingleTrial {
					assert.Len(t, job.TaskStatusIndex[api.Allocated], tt.wantBound)
					assert.Len(t, job.TaskStatusIndex[api.Pipelined], tt.wantWaiting)
					return
				}
				// The single trial places tasks, and none is taken off its node.
				_, leftBySingle, countsOfSingle := search(1, 0)
				require.Positive(t, countsOfSingle.allocates)
				require.Zero(t, countsOfSingle.deallocates)
				assert.Equal(t, leftBySingle, left)
			})
		}
	}
}

// A job that waits where preemption nominated it finds its zone ranked first,
// as that zone is the fuller one. Its trial there, which uses the nomination,
// is discarded for the other zone, whose trial drops the nomination: the
// nominated HyperNodes are not in that zone. When the other zone binds the job,
// the job is placed there and the nomination stays dropped, as with the search
// that tries all. Otherwise the job is tried again with its nomination, waits
// on the nodes it was nominated to and keeps the nomination for the next
// session. It does so as well when the second trial cannot use the nomination
// and places no task: the job is left as its first trial left it.
func TestAllocateRankVerifySubGroupJobWaitsOnNomination(t *testing.T) {
	const subGroups = 2
	tests := []struct {
		name string
		// tasksPerSubGroup is the number of tasks that share the 6 CPUs of a
		// SubGroup. On their nominated node, which has 4 CPUs free, two tasks
		// are placed and wait, and a single one waits.
		tasksPerSubGroup int
		// other is what the zone offers that the job is not nominated to.
		other zoneOffer
		// once tells that the nominated nodes take the tasks in one trial
		// only (see zonesTakenOnce).
		once bool
		// partial leaves the last task of every SubGroup without a nominated
		// node, so that no trial can use the nomination.
		partial bool
		// wantNominated tells whether the job waits on the nodes it was
		// nominated to, with its nomination, and wantWaiting whether it waits
		// in the zone it was nominated to, without one. Otherwise it is bound
		// in the other zone, without one.
		wantNominated bool
		wantWaiting   bool
	}{
		{name: "the other zone binds the job", tasksPerSubGroup: 2, other: zoneFree},
		{name: "the other zone rejects the job", tasksPerSubGroup: 2, other: zoneRejecting, wantNominated: true},
		{
			// The second trial drops the nomination, which the first one
			// had kept.
			name:             "the other zone rejects the job and the second trial places no task",
			tasksPerSubGroup: 2,
			other:            zoneRejecting,
			once:             true,
			wantNominated:    true,
		},
		{
			// A SubGroup loses its nominated HyperNode when its last task
			// leaves it, which a change of the status of its only task does
			// for a moment. The first trial has it; the trials after it, and
			// the next session, do not.
			name:             "the other zone rejects the job, whose SubGroups have one task",
			tasksPerSubGroup: 1,
			other:            zoneRejecting,
			wantNominated:    true,
		},
		{
			// The first trial left the tasks nominated to their nodes, and
			// the second one drops that as well.
			name:             "the other zone rejects the job, whose SubGroups have one task, and the second trial places no task",
			tasksPerSubGroup: 1,
			other:            zoneRejecting,
			once:             true,
			wantNominated:    true,
		},
		{
			// The first trial drops the nomination and places the tasks
			// without it. The nomination stays dropped.
			name:             "the nomination cannot be used and the second trial places no task",
			tasksPerSubGroup: 2,
			other:            zoneRejecting,
			once:             true,
			partial:          true,
			wantWaiting:      true,
		},
	}
	// The search of a SubGroup without a nomination tries the racks in an
	// order of its own, so either way of nominating the two SubGroups to the
	// two racks is tried: one of them is not that order.
	for _, tt := range tests {
		for _, crossed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/crossed=%t", tt.name, crossed), func(t *testing.T) {
				fixture := waitTestFixture(tt.tasksPerSubGroup, zoneReleasing, tt.other)
				if tt.once {
					fixture = fixture.withZonesTakenOnce("", "")
				}
				nominated := map[string]string{}
				for _, pod := range fixture.pods {
					if pod.Spec.NodeName != "" {
						continue
					}
					rack := len(nominated) / tt.tasksPerSubGroup
					if crossed {
						rack = subGroups - 1 - rack
					}
					nominated[pod.Name] = rackTreeNode(0, rack, 0)
					if !tt.partial || len(nominated)%tt.tasksPerSubGroup != 0 {
						pod.Status.NominatedNodeName = nominated[pod.Name]
					}
				}
				require.Len(t, nominated, subGroups*tt.tasksPerSubGroup)
				fixture.prepare = func(ssn *framework.Session) {
					job := ssn.Jobs[searchTestJobID()]
					for _, task := range job.Tasks {
						job.SubJobs[job.TaskToSubJob[task.UID]].NominatedHyperNode = fixture.tree.rackOfNode[nominated[task.Name]]
					}
				}

				ssn := fixture.execute(t, &searchCallbacks{}, conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey,
					conf.EnableSubGroupJobRankVerifyKey)

				job := ssn.Jobs[searchTestJobID()]
				require.Len(t, job.Tasks, subGroups*tt.tasksPerSubGroup)
				assert.Equal(t, !tt.wantNominated && !tt.wantWaiting, ssn.JobReady(job))
				for _, task := range job.Tasks {
					subJob := job.SubJobs[job.TaskToSubJob[task.UID]]
					if !tt.wantNominated {
						wantStatus, wantZone := []api.TaskStatus{api.Binding}, rackTreeZone(1)
						if tt.wantWaiting {
							wantStatus, wantZone = []api.TaskStatus{api.Allocated, api.Pipelined}, rackTreeZone(0)
						}
						require.Contains(t, wantStatus, task.Status, "status of %s", task.Name)
						assert.Equal(t, wantZone, fixture.tree.zoneOfNode(task.NodeName), "zone of %s", task.Name)
						assert.Empty(t, task.Pod.Status.NominatedNodeName, "nominated node of %s", task.Name)
						assert.Empty(t, subJob.NominatedHyperNode, "nominated HyperNode of %s", subJob.UID)
						continue
					}
					assert.Contains(t, []api.TaskStatus{api.Allocated, api.Pipelined}, task.Status, "status of %s", task.Name)
					assert.Equal(t, nominated[task.Name], task.NodeName, "node of %s", task.Name)
					assert.Equal(t, nominated[task.Name], task.Pod.Status.NominatedNodeName, "nominated node of %s", task.Name)
					if tt.tasksPerSubGroup > 1 {
						assert.Equal(t, fixture.tree.rackOfNode[nominated[task.Name]], subJob.NominatedHyperNode, "nominated HyperNode of %s", subJob.UID)
					} else {
						assert.Empty(t, subJob.NominatedHyperNode, "nominated HyperNode of %s", subJob.UID)
					}
				}
			})
		}
	}
}

// A job that needs fewer SubGroups than it has is searched again in the same
// session for the others. It is ready then, so any trial that places a task
// leaves it ready and is kept: a SubGroup that can only wait in the best-ranked
// rack waits there, and no other rack is tried for it.
func TestAllocateRankVerifySubGroupJobReadyAlready(t *testing.T) {
	const (
		releasingRack = 0
		freeRack      = 1
	)
	// The job is not held to a HyperNode, so every search of it has both racks
	// to choose from. A SubGroup is one task of 6 CPUs that needs a rack, and
	// the job needs one of its two SubGroups.
	tree := newRackTree([]int{2}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, 1, 1)
	podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 1, nil,
		schedulingv1beta1.PodGroupInqueue, "", 0, []schedulingv1beta1.SubGroupPolicySpec{policy})
	pods := []*v1.Pod{
		searchTestTask("task-0", "6", "worker-0", nil, nil),
		searchTestTask("task-1", "6", "worker-1", nil, nil),
		searchTestTerminating(rackTreeNode(0, releasingRack, 0), 4),
	}
	fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
	callbacks := &searchCallbacks{scoresAlone: map[string]float64{rackTreeRack(0, releasingRack): 1000}}

	ssn := fixture.execute(t, callbacks, conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey)

	// The first search finds the job waiting in the rack that ranks first, with
	// one SubGroup: the rack has too little left for the other one, which is
	// not tried there. That trial is discarded for the other rack, which binds
	// a SubGroup. The second search places the SubGroup that is left in the
	// rack that ranks first, where it waits.
	job := ssn.Jobs[searchTestJobID()]
	status := map[string]api.TaskStatus{}
	for _, task := range job.Tasks {
		status[tree.rackOfNode[task.NodeName]] = task.Status
	}
	assert.Equal(t, map[string]api.TaskStatus{
		rackTreeRack(0, freeRack):      api.Binding,
		rackTreeRack(0, releasingRack): api.Pipelined,
	}, status)
	counts := callbacks.counts()
	counts.predicates, counts.hyperNodeOrders = 0, 0
	assert.Equal(t, searchCallbackCounts{taskAttempts: 1 + 1 + 1, allocates: 1 + 1 + 1, deallocates: 1}, counts)
}

// A job that waits for resources to be released keeps the trial that placed it,
// and its tasks report the nodes of that trial: the task that is placed and the
// task that waits. The trials that were discarded before it leave no trace on
// them, and the HyperNode summary in their messages is that of the job alone:
// no trial that was not kept adds to it.
func TestAllocateRankVerifyPipelinedJob(t *testing.T) {
	const (
		placed  = searchTestJob + "-task-0"
		waiting = searchTestJob + "-task-1"
	)
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	// terminating returns a pod that uses 4 CPUs of the node until it has gone.
	terminating := func(node string) *v1.Pod { return searchTestTerminating(node, 4) }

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
		// subGroupJobRank ranks the racks for the job with a SubGroup as well.
		subGroupJobRank bool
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
			// The first rack scores highest: it holds the 8 CPUs of the job
			// beside what is in use. Its first node has room for a task, and
			// its second node once the pod that is terminating there has gone.
			// The second rack is empty and could bind both tasks. The racks of
			// such a job are ranked by the score the search that tries all
			// chooses by, so the job waits in the first rack, as with that
			// search. A job with SubGroups whose HyperNodes are ranked for the
			// job is bound instead, see
			// TestAllocateRankVerifySubGroupJobPrefersReady.
			name:         "a job without SubGroups, in the best-scored rack although another rack would bind it",
			racks:        2,
			nodesPerRack: 3,
			podGroup: util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier),
			usedCPU:     [][]int{{4, 2, 6}, {}},
			others:      []*v1.Pod{terminating(rackTreeNode(0, 0, 1))},
			waitingRack: 0,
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
		{
			// The first rack scores highest: it has the 8 CPUs of the job
			// left, but only its first node has room for a task, so the second
			// task fails in it. The job can only wait in the second rack, so
			// that trial is discarded for the last rack, whose 2 CPUs are too
			// few for the SubGroup, and the job is tried again in the second
			// rack. What the trial in the last rack left on the job is gone
			// with that; the search that tries all leaves it there.
			name:         "a job with a SubGroup whose racks are ranked, after a better-scored rack failed",
			racks:        3,
			nodesPerRack: 4,
			podGroup: util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier, []schedulingv1beta1.SubGroupPolicySpec{
					util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)}),
			labels:          map[string]string{tieTestGroupLabel: "0"},
			usedCPU:         [][]int{{4, 6, 6, 8}, {4, 4, 6, 5}, {8, 8, 8, 6}},
			others:          []*v1.Pod{terminating(rackTreeNode(0, 1, 1))},
			subGroupJobRank: true,
			waitingRack:     1,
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
			keys := []string{conf.EnableHyperNodeRankVerifyKey}
			if tt.subGroupJobRank {
				keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
			}
			ssn := fixture.execute(t, &searchCallbacks{}, keys...)

			job := ssn.Jobs[searchTestJobID()]
			wantNodes := map[string]string{placed: rackTreeNode(0, tt.waitingRack, 0), waiting: rackTreeNode(0, tt.waitingRack, 1)}
			wantStatus := map[string]api.TaskStatus{placed: api.Allocated, waiting: api.Pipelined}
			// The job is limited to tier 1, so the zone and the cluster are
			// excluded by the network topology and the racks remain.
			hyperNodeSummary := fmt.Sprintf("HyperNode: %d/%d hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 %d/%d",
				tt.racks, tt.racks+2, tt.racks, tt.racks)
			wantMessages := map[string]string{
				placed: "Pod " + searchTestNamespace + "/" + placed + " can possibly be assigned to " + wantNodes[placed] +
					", once minAvailable is satisfied; " + hyperNodeSummary,
				waiting: "Pod " + searchTestNamespace + "/" + waiting + " can possibly be assigned to " + wantNodes[waiting] +
					", once resource is released and minAvailable is satisfied; " + hyperNodeSummary,
			}
			require.Len(t, job.Tasks, len(wantNodes))
			for _, task := range job.Tasks {
				assert.Equal(t, wantStatus[task.Name], task.Status, "status of %s", task.Name)
				assert.Equal(t, wantNodes[task.Name], task.NodeName, "node of %s", task.Name)
				_, message, _ := job.TaskSchedulingReason(task.UID)
				assert.Equal(t, wantMessages[task.Name], message, "message of %s", task.Name)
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
// device it allocated is the one that is bound. A job with SubGroups keeps the
// trial of its SubGroup in any case, and the trial of the job only when the
// racks are ranked for the job as well.
//
// A trial of such a job that is discarded, because the job can only wait in
// the rack, gives the device back: the task is bound in the rack that is tried
// after it, or is placed in the same rack once more when that is tried again.
// It is placed there as well when the second trial places no task, and the
// tasks of the first trial are placed again.
func TestAllocateRankVerifyWithResourceClaim(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.DynamicResourceAllocation, true)

	const (
		racks       = 2
		driver      = "gpu.example.com"
		claim       = "claim"
		claimedTask = searchTestJob + "-task-0"
		// A task without a claim joins the claimed one in the jobs that wait.
		// It is placed after it.
		waitingTask = searchTestJob + "-task-1"
	)
	tiers := searchTestTiers()
	for i := range tiers {
		for j := range tiers[i].Plugins {
			if tiers[i].Plugins[j].Name == predicates.PluginName {
				tiers[i].Plugins[j].Arguments = framework.Arguments{predicates.DynamicResourceAllocationEnable: true}
			}
		}
	}
	// subGroupJob returns a job of one SubGroup that needs a rack.
	subGroupJob := func(tasks int32) *schedulingv1beta1.PodGroup {
		return util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, tasks, nil,
			schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier, []schedulingv1beta1.SubGroupPolicySpec{
				util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, tasks)})
	}
	rankedForJob := []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}

	tests := []struct {
		name     string
		podGroup *schedulingv1beta1.PodGroup
		keys     []string
		// waits gives the job a second task, which can only wait in the best
		// rack: a pod that is terminating there uses the CPUs it needs. The
		// rack would then score lowest, so a plugin makes it rank first for
		// the job.
		waits bool
		// otherFull leaves the job no room in the other rack.
		otherFull bool
		// once tells that the racks take tasks in one trial only (see
		// zonesTakenOnce).
		once bool
		// wantOther tells that the job is bound in the other rack, and
		// wantWaiting that it waits in the best rack.
		wantOther   bool
		wantWaiting bool
	}{
		{
			name: "a job without SubGroups",
			podGroup: util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 1, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier),
			keys: []string{conf.EnableHyperNodeRankVerifyKey},
		},
		{
			name:     "a job with a SubGroup",
			podGroup: subGroupJob(1),
			keys:     rankedForJob,
		},
		{
			// The trial in the best rack allocated the device of that rack
			// and was discarded.
			name:      "a job with a SubGroup that can only wait in the best rack",
			podGroup:  subGroupJob(2),
			keys:      rankedForJob,
			waits:     true,
			wantOther: true,
		},
		{
			// The trial in the best rack is discarded for the other rack and
			// tried again: the device is allocated a second time.
			name:        "a job with a SubGroup that can only wait in the best rack and fits no other",
			podGroup:    subGroupJob(2),
			keys:        rankedForJob,
			waits:       true,
			otherFull:   true,
			wantWaiting: true,
		},
		{
			// The best rack takes no task when it is tried again. The tasks
			// are placed again as its first trial placed them, and the device
			// is allocated to the task once more.
			name:        "a job with a SubGroup that can only wait in the best rack, which takes no task again",
			podGroup:    subGroupJob(2),
			keys:        rankedForJob,
			waits:       true,
			otherFull:   true,
			once:        true,
			wantWaiting: true,
		},
	}
	for _, tt := range tests {
		for bestRack := 0; bestRack < racks; bestRack++ {
			t.Run(fmt.Sprintf("%s/the best rack is %s", tt.name, rackTreeRack(0, bestRack)), func(t *testing.T) {
				// Every rack has one node with one device. The best rack is the fuller one.
				tree := newRackTree([]int{racks}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				pod := util.BuildPodWithResourceClaim(searchTestNamespace, claimedTask, "", v1.PodPending, api.BuildResourceList("4", "8Gi"),
					searchTestJob, map[string]string{searchTestRoleLabel: "worker"}, nil,
					[]v1.ResourceClaim{{Name: "gpu", Request: "gpu"}}, []v1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To(claim)}})
				bestNode, otherNode := rackTreeNode(0, bestRack, 0), rackTreeNode(0, racks-1-bestRack, 0)
				pods := []*v1.Pod{pod, searchTestOccupant(bestNode, api.BuildResourceList("2", "1Gi"))}
				callbacks := &searchCallbacks{}
				wantBinds := map[string]string{searchTestNamespace + "/" + claimedTask: bestNode}
				if tt.waits {
					// The best rack has 4 CPUs free, which the claimed task
					// takes, and 2 more once the pod that is terminating has
					// gone.
					pods = append(pods, searchTestTask("task-1", "2", "worker", nil, nil), searchTestTerminating(bestNode, 2))
					callbacks.scoresAlone = map[string]float64{rackTreeRack(0, bestRack): 1000}
					wantBinds = map[string]string{}
				}
				if tt.otherFull {
					pods = append(pods, searchTestOccupant(otherNode, api.BuildResourceList("6", "1Gi")))
				}
				if tt.wantOther {
					wantBinds = map[string]string{
						searchTestNamespace + "/" + claimedTask: otherNode,
						searchTestNamespace + "/" + waitingTask: otherNode,
					}
				}
				fixture := searchFixture{tree: tree, tiers: tiers}
				if tt.once {
					fixture = fixture.withZonesTakenOnce("", "")
				}
				plugins := searchPluginBuilders(callbacks)
				for name, builder := range fixture.plugins {
					plugins[name] = builder
				}
				test := uthelper.TestCommonStruct{
					Plugins:   plugins,
					PodGroups: []*schedulingv1beta1.PodGroup{tt.podGroup, searchTestOccupantGroup()},
					Pods:      pods,
					Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
					ResourceClaims: []*resourcev1.ResourceClaim{util.BuildResourceClaim(searchTestNamespace, claim,
						[]resourcev1.DeviceRequest{util.BuildDeviceRequest("gpu", driver, nil, nil, nil)}, nil, nil)},
					DeviceClasses: []*resourcev1.DeviceClass{util.BuildDeviceClass(driver,
						[]resourcev1.DeviceSelector{{CEL: &resourcev1.CELDeviceSelector{Expression: fmt.Sprintf("device.driver == '%s'", driver)}}}, nil)},
					ExpectBindsNum: len(wantBinds),
					ExpectBindMap:  wantBinds,
				}
				tree.applyTo(&test)
				for _, node := range test.Nodes {
					test.ResourceSlices = append(test.ResourceSlices, util.BuildResourceSlice("slice-"+node.Name, driver, node.Name,
						resourcev1.ResourcePool{Name: "pool-" + node.Name, Generation: 1, ResourceSliceCount: 1},
						[]resourcev1.Device{util.BuildDevice("gpu-1", nil, nil)}))
				}
				ssn := test.RegisterSession(fixture.tiers, searchConfiguration(tt.keys...))
				defer test.Close()

				test.Run([]framework.Action{New()})

				require.NoError(t, test.CheckBind(0))
				if tt.once {
					// The second trial placed nothing: every task was placed
					// by the first trial, taken off, and placed again.
					assert.Equal(t, searchCallbackCounts{allocates: 4, deallocates: 2},
						searchCallbackCounts{allocates: callbacks.counts().allocates, deallocates: callbacks.counts().deallocates})
				}
				if tt.wantWaiting {
					status := map[string]api.TaskStatus{}
					for _, task := range ssn.Jobs[searchTestJobID()].Tasks {
						status[task.Name] = task.Status
						assert.Equal(t, bestNode, task.NodeName, "node of %s", task.Name)
					}
					assert.Equal(t, map[string]api.TaskStatus{claimedTask: api.Allocated, waitingTask: api.Pipelined}, status)
				}
			})
		}
	}
}

// The nodes a job was nominated to are tried only in the first HyperNode the
// job is tried in, and a job placed on them scores nothing there. The search
// that tries all tries the first rack by name first and prefers any other rack
// the job fits to it; the ranked search tries the best-scored rack first and
// keeps it. The racks of a job with SubGroups are ranked only when they are
// ranked for such jobs as well.
func TestAllocateRankVerifyNomination(t *testing.T) {
	tests := []struct {
		name string
		// fullerRack is the rack that scores highest, and nominatedRack the
		// rack of the node the task is nominated to.
		fullerRack    int
		nominatedRack int
		// wantRack is the rack the task is placed in, by whether the racks of
		// the job are ranked, and wantNominated tells whether the nomination
		// places it: it is then on the node it was nominated to.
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
	// The job has one task: in a rack, or in a SubGroup that needs a rack.
	jobs := []struct {
		name  string
		build func(request v1.ResourceList) (*schedulingv1beta1.PodGroup, []*v1.Pod)
		// ranked tells whether the search ranks the racks of the job.
		ranked func(rankVerify, subGroupJobRank bool) bool
	}{
		{
			name: "a job without SubGroups",
			build: func(request v1.ResourceList) (*schedulingv1beta1.PodGroup, []*v1.Pod) {
				return searchTestRackJob(1, request)
			},
			ranked: func(rankVerify, _ bool) bool { return rankVerify },
		},
		{
			name: "a job with a SubGroup",
			build: func(request v1.ResourceList) (*schedulingv1beta1.PodGroup, []*v1.Pod) {
				return searchTestSubGroupJob(1, 1, request)
			},
			ranked: func(rankVerify, subGroupJobRank bool) bool { return rankVerify && subGroupJobRank },
		},
	}
	searches := []struct {
		name            string
		rankVerify      bool
		subGroupJobRank bool
	}{
		{name: "trying all"},
		{name: "rankVerify", rankVerify: true},
		{name: "subGroupJobRank", rankVerify: true, subGroupJobRank: true},
	}
	for _, tt := range tests {
		for _, job := range jobs {
			for _, search := range searches {
				t.Run(tt.name+"/"+job.name+"/"+search.name, func(t *testing.T) {
					tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
					podGroup, pods := job.build(api.BuildResourceList("1", "1Gi"))
					task := pods[0].Name
					nominatedNode := rackTreeNode(0, tt.nominatedRack, 1)
					pods[0].Status.NominatedNodeName = nominatedNode
					pods = append(pods, searchTestOccupants(0, tt.fullerRack, []int{4})...)
					fixture := searchFixture{
						tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods,
						prepare: func(ssn *framework.Session) {
							for _, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
								subJob.NominatedHyperNode = rackTreeRack(0, tt.nominatedRack)
							}
						},
					}
					keys := []string{conf.EnableDeterministicTieBreakKey}
					if search.rankVerify {
						keys = append(keys, conf.EnableHyperNodeRankVerifyKey)
					}
					if search.subGroupJobRank {
						keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
					}
					ranked := job.ranked(search.rankVerify, search.subGroupJobRank)
					ssn := fixture.execute(t, &searchCallbacks{}, keys...)

					placed := placedNodes(ssn.Jobs[searchTestJobID()])
					require.Contains(t, placed, task)
					assert.Equal(t, rackTreeRack(0, tt.wantRack[ranked]), tree.rackOfNode[placed[task]])
					if tt.wantNominated[ranked] {
						assert.Equal(t, nominatedNode, placed[task])
					}
				})
			}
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

	// The searches try all HyperNodes, rank them, or rank them for a job with
	// SubGroups as well.
	const (
		tryingAll    = "trying all"
		ranked       = "rankVerify"
		rankedForJob = "subGroupJobRank"
	)
	searches := []struct {
		name string
		keys []string
	}{
		{name: tryingAll},
		{name: ranked, keys: []string{conf.EnableHyperNodeRankVerifyKey}},
		{name: rankedForJob, keys: []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}},
	}
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	tests := []struct {
		name  string
		build func() searchFixture
		// placed is a task that is placed; wantRack is its rack when the
		// scenario decides it.
		placed   string
		wantRack string
		// wantRecorded tells, by the search, whether the job is recorded.
		wantRecorded map[string]bool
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
			wantRecorded: map[string]bool{tryingAll: true, ranked: false, rankedForJob: false},
		},
		{
			// Both SubGroups fit one rack together, so the job chooses among
			// the racks of its zone. Its pods select the nodes of the second
			// and the third rack. The first rack is the fullest and its nodes
			// do not match, which is the rejection of the session; the second
			// rack is fuller than the third one.
			name: "a job with SubGroups that may use the racks of its zone",
			build: func() searchFixture {
				tree := newRackTree([]int{3}, 2, nodeResources)
				pool := map[string]string{"pool": "a"}
				tree.labelRack(0, 1, pool)
				tree.labelRack(0, 2, pool)
				podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("1", "1Gi"))
				for _, pod := range pods {
					pod.Spec.NodeSelector = pool
				}
				pods = append(pods, searchTestOccupants(0, 0, []int{4})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{2})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			placed:       searchTestJob + "-group-0-task-0",
			wantRack:     rackTreeRack(0, 1),
			wantRecorded: map[string]bool{tryingAll: true, ranked: true, rankedForJob: false},
		},
		{
			// The job needs one of its two SubGroups and has a single rack to
			// use. The task of the first SubGroup fits no node, which is the
			// rejection of the session; the second SubGroup is placed. No
			// HyperNode is left untried, so the job is recorded with every
			// search: the rejection is one of the trial that was kept.
			name: "a job with SubGroups that is placed without one of them",
			build: func() searchFixture {
				tree := newRackTree([]int{1}, 2, nodeResources)
				policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 1, 1)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 1, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				pods := []*v1.Pod{
					searchTestTask("large", "16", "large", map[string]string{tieTestGroupLabel: "0"}, nil),
					searchTestTask("small", "1", "small", map[string]string{tieTestGroupLabel: "1"}, nil),
				}
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
			placed:       searchTestJob + "-small",
			wantRecorded: map[string]bool{tryingAll: true, ranked: true, rankedForJob: true},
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
			wantRecorded: map[string]bool{tryingAll: true, ranked: true, rankedForJob: true},
		},
		{
			// The job waits with its first SubGroup bound in the first zone:
			// the second one has no rack there, which is the rejection of the
			// session, and a plugin lets the job wait with what it has. The
			// other zone takes no task. Ranked for the job, the first zone,
			// which is the fuller one, is given up for the other one and
			// takes no task when it is tried again, so the job is left as its
			// first trial left it. The two trials of the zone ended
			// differently: the job is not recorded.
			name: "a job with SubGroups that waits where a second trial places no task",
			build: func() searchFixture {
				fixture := waitTestFixture(1, zoneHalfFree, zoneRejecting).withZonesTakenOnce("", "")
				fixture.pods = append(fixture.pods, searchTestOccupant(rackTreeNode(0, 1, 0), api.BuildResourceList("2", "1Gi")))
				return fixture.withPlugin(fitTestVoter{}, conf.PluginOption{EnabledJobPipelined: ptr.To(true)}, true)
			},
			placed:       searchTestJob + "-group-0-task-0",
			wantRack:     rackTreeRack(0, 0),
			wantRecorded: map[string]bool{tryingAll: true, ranked: true, rankedForJob: false},
		},
	}
	for _, tt := range tests {
		for _, search := range searches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				fixture := tt.build()
				plugins := searchPluginBuilders(&searchCallbacks{})
				for name, builder := range fixture.plugins {
					plugins[name] = builder
				}
				plugins[grouptopologyaffinity.PluginName] = grouptopologyaffinity.New
				tiers := fixture.tiers
				if tiers == nil {
					tiers = searchTestTiers()
				}
				last := len(tiers) - 1
				tiers[last].Plugins = append(tiers[last].Plugins, conf.PluginOption{
					Name: grouptopologyaffinity.PluginName, EnabledHyperNodeGradient: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true),
				})
				test := uthelper.TestCommonStruct{
					Plugins:   plugins,
					PodGroups: append(fixture.podGroups, searchTestOccupantGroup()),
					Pods:      fixture.pods,
					Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				}
				fixture.tree.applyTo(&test)
				keys := append([]string{conf.EnableDeterministicTieBreakKey}, search.keys...)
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
				assert.Equal(t, tt.wantRecorded[search.name], recorded)
			})
		}
	}
}
