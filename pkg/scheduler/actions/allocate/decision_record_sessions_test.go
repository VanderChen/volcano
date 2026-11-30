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
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/actions/backfill"
	"volcano.sh/volcano/pkg/scheduler/actions/preempt"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/conformance"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// recordedSessions runs sessions of the allocate action on one scheduler
// cache, with one action, as the scheduler does, and records what is written
// of the status of the PodGroups and of the pods.
type recordedSessions struct {
	cache   *cache.SchedulerCache
	status  *statusRecorder
	events  *eventRecorder
	tiers   []conf.Tier
	options []framework.SessionOption
	action  *Action
}

// newRecordedSessions returns the sessions of a scheduler cache that holds the
// fixture. The cache is shut down when the test ends.
func newRecordedSessions(t *testing.T, fixture searchFixture, callbacks *searchCallbacks, options ...framework.SessionOption) *recordedSessions {
	t.Helper()
	schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
	t.Cleanup(func() { cache.ShutdownMockSchedulerCache(schedulerCache) })
	sessions := &recordedSessions{
		cache: schedulerCache, status: &statusRecorder{cache: schedulerCache}, events: &eventRecorder{},
		tiers: fixture.tiers, options: options, action: New(),
	}
	schedulerCache.StatusUpdater, schedulerCache.Recorder = sessions.status, sessions.events
	if fixture.queue != nil {
		limited := fixture.queue
		limited.ResourceVersion = "2"
		schedulerCache.UpdateQueueV1beta1(util.BuildQueue(searchTestQueue, 1, nil), limited)
	}
	uthelper.RegisterPlugins(searchPluginBuilders(callbacks))
	uthelper.RegisterPlugins(fixture.plugins)
	if sessions.tiers == nil {
		sessions.tiers = searchTestTiers()
	}
	return sessions
}

// run runs one session with the given arguments of the action and returns its
// jobs after it is closed. inspect, when set, sees the session after the
// action and before it is closed.
func (s *recordedSessions) run(keys []string, inspect func(ssn *framework.Session)) map[api.JobID]*api.JobInfo {
	ssn := framework.OpenSession(s.cache, s.tiers, searchConfiguration(keys...), s.options...)
	jobs := ssn.Jobs
	s.action.Execute(ssn)
	if inspect != nil {
		inspect(ssn)
	}
	framework.CloseSession(ssn)
	return jobs
}

// withoutSearchSummary returns what a job reports without the summary of its
// search, which is followed by what it reports of the nodes, or is the last
// part.
func withoutSearchSummary(message, summary string) string {
	part := api.SearchSummaryPrefix + ": " + summary
	if strings.Contains(message, part+"; ") {
		return strings.Replace(message, part+"; ", "", 1)
	}
	return strings.Replace(message, "; "+part, "", 1)
}

// tiedRacksFixture returns the job of rackJobFixture in four racks that have
// room for one of its two tasks each, and so score the same.
func tiedRacksFixture() searchFixture {
	return rackJobFixture([]int{4, 6, 6, 8}, []int{4, 6, 6, 8}, []int{4, 6, 6, 8}, []int{4, 6, 6, 8})
}

// A job for which the search finds no HyperNode can still be placed in the
// session: preempt, which runs after allocate, evicts pods and lets the job
// wait for what they use. What the search found then no longer tells what the
// session did for the job. The job reports what it reports without the
// record: its PodGroup does not tell that no placement exists while its pods
// wait on nodes.
//
// A pod without resource requests is none that the search places: allocate
// leaves it to backfill, which gives it a node in every session while the job
// waits for the others. Such a pod does not keep the summary back.
func TestAllocateDecisionRecordAfterLaterAction(t *testing.T) {
	tests := []struct {
		name string
		// launcher gives the job a third pod, which requests no resources.
		launcher bool
		action   func() framework.Action
		// wantTasks is what the job reports of its tasks after the action,
		// and wantSummary tells that it reports the summary of its search.
		wantTasks   string
		wantSummary bool
	}{
		{
			name:      "a job that preempt lets wait reports no summary",
			action:    func() framework.Action { return preempt.New() },
			wantTasks: "2 Pipelined",
		},
		{
			name:        "a job of which backfill places a pod without resource requests reports its summary",
			launcher:    true,
			action:      func() framework.Action { return backfill.New() },
			wantTasks:   "1 Allocated, 2 Pending",
			wantSummary: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conditions := map[bool]string{}
			for _, record := range []bool{false, true} {
				// A pod that may be preempted uses the 8 CPUs of each of
				// the four nodes of two racks: no rack, no zone and not the
				// cluster have the 8 CPUs free that the two tasks of the job
				// request, so the job is tried nowhere. The job has one
				// SubGroup and no network topology: preempt leaves jobs with
				// network topology alone.
				tree := newRackTree([]int{2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{searchTestRoleLabel}, "", 0, 2)
				pods := []*v1.Pod{searchTestTask("task-0", "4", "worker", nil, nil), searchTestTask("task-1", "4", "worker", nil, nil)}
				if tt.launcher {
					pods = append(pods, util.BuildPod(searchTestNamespace, searchTestJob+"-launcher", "", v1.PodPending, v1.ResourceList{}, searchTestJob, nil, nil))
				}
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, int32(len(pods)), nil,
					schedulingv1beta1.PodGroupInqueue, "", 0, []schedulingv1beta1.SubGroupPolicySpec{policy})
				for _, node := range tree.nodes {
					pods = append(pods, util.BuildPod(searchTestNamespace, "preemptable-"+node.Name, node.Name, v1.PodRunning,
						api.BuildResourceList("8", "8Gi"), searchTestOccupantJob, map[string]string{schedulingv1beta1.PodPreemptable: "true"}, nil))
				}
				plugins := searchPluginBuilders(&searchCallbacks{})
				plugins[conformance.PluginName] = conformance.New
				tiers := searchTestTiers()
				tiers[0].Plugins[0].EnabledPreemptable = ptr.To(true)
				tiers[0].Plugins = append([]conf.PluginOption{{Name: conformance.PluginName, EnabledPreemptable: ptr.To(true)}}, tiers[0].Plugins...)
				test := uthelper.TestCommonStruct{
					Plugins:   plugins,
					PodGroups: []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()},
					Pods:      pods,
					Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				}
				tree.applyTo(&test)
				keys := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey}
				if record {
					keys = append(keys, conf.EnableHyperNodeDecisionRecordKey)
				}
				ssn := test.RegisterSession(tiers, searchConfiguration(keys...))
				job := ssn.Jobs[searchTestJobID()]

				New().Execute(ssn)
				require.Empty(t, placedNodes(job), "record %t: allocate places nothing", record)
				require.Empty(t, job.TaskStatusIndex[api.Pipelined], "record %t: allocate lets no task wait", record)
				if record {
					require.True(t, strings.HasPrefix(job.SearchSummary, "no placement exists, "), job.SearchSummary)
					require.Contains(t, job.FitError(), api.SearchSummaryPrefix+": "+job.SearchSummary)
				}

				tt.action().Execute(ssn)
				test.Close()
				conditions[record] = unschedulableMessage(job)
				require.Contains(t, conditions[record], tt.wantTasks, "record %t: what the action leaves of the tasks", record)
			}

			summary := searchSummaryOf(conditions[true])
			if tt.wantSummary {
				assert.True(t, strings.HasPrefix(summary, "no placement exists, "), conditions[true])
				assert.Regexp(t, searchSummaryFormat, summary)
			} else {
				assert.NotContains(t, conditions[true], api.SearchSummaryPrefix+": ")
			}
			assert.Equal(t, conditions[false], withoutSearchSummary(conditions[true], summary))
		})
	}
}

// The summary of a job counts its candidates from the state of the session
// when the job is searched, and that state holds the places in which the jobs
// searched before it wait for resources that are being released. A job that
// waits is placed anew in every session: where racks or nodes score the same
// for it, in one of them by its tie round, or at random. What it waits for is
// not free for the job behind it, so a rack that the job behind is tried in
// without it is skipped by resources with it.
//
// The summary of the job behind therefore follows the place of the job ahead,
// and the status of its PodGroup is written whenever the summary changes, in
// a cluster whose pods and nodes do not change. Without the record the job
// reports the same in every session: what it reports of the HyperNodes and of
// the nodes does not depend on that place here.
//
// With the cache of unschedulable jobs, a job behind that the cache holds is
// left out of the sessions after the one that tried it, and so reports no
// summary that could change: its PodGroup is written as often as without the
// record. A job that the cache does not hold, such as one that a plugin keeps
// off nodes, is searched in every session, with the cache as without it.
func TestAllocateDecisionRecordFollowsJobThatWaitsAhead(t *testing.T) {
	const (
		sessions = 20
		ahead    = "ahead"
		pool     = "pool"
	)
	aheadID := api.JobID(searchTestNamespace + "/" + ahead)
	scenarios := map[string]struct {
		fixture func() searchFixture
		// summaries is what the job behind reports of its search, by the
		// rack the job ahead waits in.
		summaries map[string]string
	}{
		// The job ahead has no network topology and one pod of 8 CPUs, which
		// selects the first node of the first two racks. Either holds a pod
		// of 8 CPUs that is terminating, and the two racks are as full as
		// each other, so the nodes score the same for it. The job behind
		// has two pods of 8 CPUs that select no node. The first rack has
		// room for both unless the job ahead waits in it, a plugin keeps the
		// job behind off the second rack, and the last one has no node with
		// room for a pod.
		"a rack is tried or skipped": {
			fixture: func() searchFixture {
				tree := newRackTree([]int{3}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				waitsOn := []string{rackTreeNode(0, 0, 0), rackTreeNode(0, 1, 0)}
				tree.labelNodes(map[string]string{pool: "x"}, waitsOn...)
				aheadGroup := util.BuildPodGroup(ahead, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupInqueue)
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("8", "1Gi"))
				minResources := api.BuildResourceList("16", "2Gi")
				podGroup.Spec.MinResources = &minResources
				for _, pod := range pods {
					pod.Spec.NodeSelector = map[string]string{pool: "y"}
				}
				pods = append(pods, util.BuildPod(searchTestNamespace, ahead+"-task", "", v1.PodPending, api.BuildResourceList("8", "1Gi"), ahead,
					nil, map[string]string{pool: "x"}))
				for _, node := range waitsOn {
					pods = append(pods, searchTestTerminating(node, 8))
				}
				pods = append(pods, searchTestOccupants(0, 0, []int{0, 0, 4, 4})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{0, 0, 4, 4})...)
				pods = append(pods, searchTestOccupants(0, 2, []int{4, 4, 4, 4})...)
				fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{aheadGroup, podGroup}, pods: pods}
				return fixture.withNodeRule(rackTreeNodes(1, 0, 1, 2, 3)...)
			},
			summaries: map[string]string{
				rackTreeRack(0, 0): "no placement exists, tier-1: 2 skipped by resources",
				rackTreeRack(0, 1): "no placement found, tier-1: 1 failed verification, 1 skipped by resources",
			},
		},
		// Two racks of two 8-CPU nodes that are in use. In the first rack a
		// pod of 4 CPUs is terminating, in the second one a pod of 8 CPUs.
		// The job ahead, one pod of 4 CPUs that needs a rack, can wait in
		// either. The job behind has two pods of 2 CPUs that select no node
		// and need a rack: the first rack has nothing left for them when the
		// job ahead waits in it.
		"a rack is tried or left without resources": {
			fixture: func() searchFixture {
				tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
				aheadGroup := util.BuildPodGroupWithNetWorkTopologies(ahead, searchTestNamespace, "", searchTestQueue, 1, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier)
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("2", "1Gi"))
				for _, pod := range pods {
					pod.Spec.NodeSelector = map[string]string{pool: "y"}
				}
				pods = append(pods, util.BuildPod(searchTestNamespace, ahead+"-task", "", v1.PodPending, api.BuildResourceList("4", "1Gi"), ahead,
					map[string]string{searchTestRoleLabel: "worker"}, nil))
				pods = append(pods, searchTestTerminating(rackTreeNode(0, 0, 0), 4), searchTestTerminating(rackTreeNode(0, 1, 0), 8))
				pods = append(pods, searchTestOccupants(0, 0, []int{4, 8})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{0, 8})...)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{aheadGroup, podGroup}, pods: pods}
			},
			summaries: map[string]string{
				rackTreeRack(0, 0): "no placement found, tier-1: 1 failed verification, 1 skipped by resources",
				rackTreeRack(0, 1): "no placement found, tier-1: 2 failed verification",
			},
		},
	}
	type outcome struct {
		// waits is the rack the job ahead waits in, session by session, and
		// conditions what the PodGroup of the job behind reports.
		waits, conditions []string
		podGroupWrites    int
	}
	run := func(t *testing.T, fixture searchFixture, keys []string, options ...framework.SessionOption) outcome {
		recorded := newRecordedSessions(t, fixture, &searchCallbacks{}, options...)
		var result outcome
		for session := 0; session < sessions; session++ {
			jobs := recorded.run(keys, func(ssn *framework.Session) {
				require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]), "session %d", session)
				waiting := ssn.Jobs[aheadID].TaskStatusIndex[api.Pipelined]
				require.Len(t, waiting, 1, "session %d: the job ahead waits", session)
				for _, task := range waiting {
					result.waits = append(result.waits, fixture.tree.rackOfNode[task.NodeName])
				}
			})
			result.conditions = append(result.conditions, unschedulableMessage(jobs[searchTestJobID()]))
		}
		result.podGroupWrites = recorded.status.podGroupWrites[searchTestJob]
		return result
	}
	tests := []struct {
		name     string
		scenario string
		keys     []string
		// jobCache gives the sessions the cache of unschedulable jobs, and
		// wantCached tells that the cache holds the job behind.
		jobCache, wantCached bool
		// wantMoves is how often the job ahead waits in another rack than
		// in the session before, where its tie round decides that.
		wantMoves int
	}{
		{name: "ties at random", scenario: "a rack is tried or skipped"},
		{name: "ties by round", scenario: "a rack is tried or skipped", keys: []string{conf.EnableDeterministicTieBreakKey}, wantMoves: 10},
		{
			name: "ties by round, with the cache of unschedulable jobs", scenario: "a rack is tried or skipped",
			keys: []string{conf.EnableDeterministicTieBreakKey}, jobCache: true, wantMoves: 10,
		},
		{name: "ties at random", scenario: "a rack is tried or left without resources"},
		{name: "ties by round", scenario: "a rack is tried or left without resources", keys: []string{conf.EnableDeterministicTieBreakKey}, wantMoves: 12},
		{
			name: "ties by round, with the cache of unschedulable jobs", scenario: "a rack is tried or left without resources",
			keys: []string{conf.EnableDeterministicTieBreakKey}, jobCache: true, wantCached: true, wantMoves: 12,
		},
	}
	for _, tt := range tests {
		t.Run(tt.scenario+"/"+tt.name, func(t *testing.T) {
			t.Cleanup(framework.CleanupPluginBuilders)
			scenario := scenarios[tt.scenario]
			keys := append([]string{conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey}, tt.keys...)
			options := func() []framework.SessionOption {
				if !tt.jobCache {
					return nil
				}
				return []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulable.NewJobCache(0))}
			}
			if tt.jobCache {
				featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
			}
			without := run(t, scenario.fixture(), keys, options()...)
			with := run(t, scenario.fixture(), append(slices.Clone(keys), conf.EnableHyperNodeDecisionRecordKey), options()...)

			moves := 0
			for session := 1; session < sessions; session++ {
				if with.waits[session] != with.waits[session-1] {
					moves++
				}
			}
			if tt.wantMoves > 0 {
				assert.Equal(t, tt.wantMoves, moves, "sessions in which the job ahead waits elsewhere")
			}
			for session, condition := range with.conditions {
				assert.Equal(t, without.conditions[session], withoutSearchSummary(condition, searchSummaryOf(condition)), "session %d", session)
			}
			if tt.wantCached {
				// The first session tries the job behind, and the others
				// leave it out.
				assert.Equal(t, 2, without.podGroupWrites, "writes of the status of the PodGroup without the record")
				assert.Equal(t, without.podGroupWrites, with.podGroupWrites, "writes of the status of the PodGroup")
				return
			}
			for session, condition := range without.conditions {
				assert.Equal(t, without.conditions[0], condition, "session %d without the record", session)
			}
			assert.Equal(t, 1, without.podGroupWrites, "writes of the status of the PodGroup without the record")
			for session, condition := range with.conditions {
				assert.Equal(t, scenario.summaries[with.waits[session]], searchSummaryOf(condition),
					"session %d: the job ahead waits in %s", session, with.waits[session])
			}
			assert.Equal(t, 1+moves, with.podGroupWrites, "the status of the PodGroup is written when the job ahead waits elsewhere")
		})
	}
}

// In a cluster that changes, a count of the summary changes when a candidate
// goes from one verdict to another, also where nothing else of what the job
// reports does. Every rack has room for one of the two tasks of the job, which
// select no node of any rack. When a pod of the first rack ends, that rack has
// room for both and is tried instead of skipped by resources. What the job
// reports of the HyperNodes and of the nodes is the same, so the status of
// its PodGroup is written for the summary alone. The pods report what they
// report without the record.
func TestAllocateDecisionRecordFollowsFreedResources(t *testing.T) {
	const (
		before = "no placement exists, tier-1: 4 skipped by resources"
		after  = "no placement found, tier-1: 1 failed verification, 3 skipped by resources"
	)
	ends := "occupant-" + rackTreeNode(0, 0, 1)
	type outcome struct {
		conditions     []string
		podGroupWrites int
		podMessages    []string
	}
	run := func(record bool) outcome {
		fixture := tiedRacksFixture()
		for _, pod := range fixture.pods {
			if pod.Status.Phase == v1.PodPending {
				pod.Spec.NodeSelector = map[string]string{"pool": "none"}
			}
		}
		recorded := newRecordedSessions(t, fixture, &searchCallbacks{})
		keys := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey}
		if record {
			keys = append(keys, conf.EnableHyperNodeDecisionRecordKey)
		}
		var result outcome
		for session := 0; session < 2; session++ {
			job := recorded.run(keys, nil)[searchTestJobID()]
			require.Empty(t, placedNodes(job), "session %d", session)
			result.conditions = append(result.conditions, unschedulableMessage(job))
			if session > 0 {
				continue
			}
			for _, pod := range fixture.pods {
				if pod.Name == ends {
					recorded.cache.DeletePod(pod)
				}
			}
		}
		result.podGroupWrites, result.podMessages = recorded.status.podGroupWrites[searchTestJob], recorded.status.podMessages
		return result
	}
	t.Cleanup(framework.CleanupPluginBuilders)
	without, with := run(false), run(true)

	assert.Equal(t, without.conditions[0], without.conditions[1], "what the job reports without the record")
	assert.Equal(t, 1, without.podGroupWrites, "writes of the status of the PodGroup without the record")
	assert.Equal(t, before, searchSummaryOf(with.conditions[0]))
	assert.Equal(t, after, searchSummaryOf(with.conditions[1]))
	assert.Equal(t, without.conditions[0], withoutSearchSummary(with.conditions[0], before))
	assert.Equal(t, without.conditions[1], withoutSearchSummary(with.conditions[1], after))
	assert.Equal(t, 2, with.podGroupWrites, "writes of the status of the PodGroup")
	assert.ElementsMatch(t, without.podMessages, with.podMessages, "what the pods report")
}

// describeRejections lists what the cache of unschedulable jobs holds of a
// job, in one order.
func describeRejections(rejections []unschedulable.Rejection) string {
	lines := make([]string, 0, len(rejections))
	for _, rejection := range rejections {
		tasks := make([]string, 0, len(rejection.Tasks))
		for _, task := range rejection.Tasks {
			tasks = append(tasks, string(task))
		}
		sort.Strings(tasks)
		keys := make([]string, 0, len(rejection.HintKeys))
		for _, key := range rejection.HintKeys {
			keys = append(keys, fmt.Sprint(key))
		}
		sort.Strings(keys)
		lines = append(lines, fmt.Sprintf("%s/%v tasks=%v keys=%v", rejection.Plugin, rejection.Source, tasks, keys))
	}
	sort.Strings(lines)
	return strings.Join(lines, " | ")
}

// With the cache of unschedulable jobs, a job that stays pending is searched
// in the sessions the cache does not leave it out of, and reports the summary
// of its search in those. In the other sessions it reports nothing of the
// HyperNodes, of the search or of the nodes, with or without the record. The
// record changes neither which sessions those are nor what the cache holds of
// the job, so the status of the PodGroup is written as often as without it.
func TestAllocateDecisionRecordWithUnschedulableJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	const sessions = 20
	scenarios := []struct {
		name    string
		fixture func() searchFixture
	}{
		{name: "a job that fits none of four tied racks", fixture: tiedRacksFixture},
		{
			// Two racks repel the tasks and two have room for one of them.
			name: "a job that fits none of four racks for two reasons",
			fixture: func() searchFixture {
				fixture := rackJobFixture([]int{4, 6, 6, 8}, []int{4, 4, 8, 8}, []int{4, 6, 6, 8}, []int{4, 4, 8, 8})
				fixture.tree.taintRack(1)
				fixture.tree.taintRack(3)
				return fixture
			},
		},
	}
	searches := []struct {
		name string
		keys []string
	}{
		{name: "ties by round", keys: []string{conf.EnableDeterministicTieBreakKey}},
		{name: "ties by round, with the fit bound", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey}},
	}
	type outcome struct {
		// leftOut tells, session by session, whether the cache left the job
		// out, cached what the cache holds of the job after the session, and
		// conditions what the PodGroup reports.
		leftOut            []bool
		cached, conditions []string
		podGroupWrites     int
	}
	for _, scenario := range scenarios {
		for _, search := range searches {
			t.Run(scenario.name+"/"+search.name, func(t *testing.T) {
				t.Cleanup(framework.CleanupPluginBuilders)
				run := func(record bool) outcome {
					jobCache := unschedulable.NewJobCache(0)
					recorded := newRecordedSessions(t, scenario.fixture(), &searchCallbacks{}, framework.WithUnschedulableJobCache(jobCache))
					keys := append([]string{conf.EnableHyperNodeRankVerifyKey}, search.keys...)
					if record {
						keys = append(keys, conf.EnableHyperNodeDecisionRecordKey)
					}
					var result outcome
					for session := 0; session < sessions; session++ {
						jobs := recorded.run(keys, func(ssn *framework.Session) {
							job := ssn.Jobs[searchTestJobID()]
							require.Empty(t, placedNodes(job), "session %d", session)
							result.leftOut = append(result.leftOut, job.Skip.Allocate)
						})
						job := jobs[searchTestJobID()]
						result.conditions = append(result.conditions, unschedulableMessage(job))
						result.cached = append(result.cached, describeRejections(jobCache.CachedRejections(job)))
					}
					result.podGroupWrites = recorded.status.podGroupWrites[searchTestJob]
					return result
				}
				without, with := run(false), run(true)

				require.Contains(t, without.leftOut, true, "the cache leaves the job out of a session")
				assert.Equal(t, without.leftOut, with.leftOut, "sessions the cache leaves the job out of")
				assert.Equal(t, without.cached, with.cached, "what the cache holds of the job")
				assert.Equal(t, without.podGroupWrites, with.podGroupWrites, "writes of the status of the PodGroup")
				for session, condition := range with.conditions {
					summary := searchSummaryOf(condition)
					if with.leftOut[session] {
						for _, part := range []string{api.HyperNodeFitSummaryPrefix, api.SearchSummaryPrefix, api.NodeFitSummaryPrefix} {
							assert.NotContains(t, condition, part+": ", "session %d", session)
						}
					} else {
						assert.Regexp(t, searchSummaryFormat, summary, "session %d", session)
					}
					assert.Equal(t, without.conditions[session], withoutSearchSummary(condition, summary), "session %d", session)
				}
			})
		}
	}
}

// The argument can be set, unset and set again while a job stays pending. A
// session without it leaves no record and no summary, and the job reports what
// it reports without the record; with it again, what it reported before. The
// status of the PodGroup is written when what it reports changes. A scheduler
// that starts anew, with an action that has searched nothing yet, reports the
// same summary and writes nothing.
func TestAllocateDecisionRecordSwitchedOffAndOn(t *testing.T) {
	const summary = "no placement exists, tier-1: 4 skipped by resources"
	t.Cleanup(framework.CleanupPluginBuilders)
	recorded := newRecordedSessions(t, tiedRacksFixture(), &searchCallbacks{})
	keys := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey}
	var conditions []string
	for session, record := range []bool{true, true, true, false, false, true} {
		sessionKeys := keys
		if record {
			sessionKeys = append(slices.Clone(keys), conf.EnableHyperNodeDecisionRecordKey)
		}
		job := recorded.run(sessionKeys, nil)[searchTestJobID()]
		assert.Equal(t, record, recorded.action.decisions != nil, "session %d: the record of the session", session)
		assert.Equal(t, record, job.SearchSummary != "", "session %d: the summary of the search", session)
		conditions = append(conditions, unschedulableMessage(job))
	}

	with, without := conditions[0], conditions[3]
	assert.Equal(t, summary, searchSummaryOf(with))
	assert.Equal(t, without, withoutSearchSummary(with, summary))
	assert.Equal(t, []string{with, with, with, without, without, with}, conditions)
	assert.Equal(t, 3, recorded.status.podGroupWrites[searchTestJob], "writes of the status of the PodGroup")

	recorded.action = New()
	restarted := recorded.run(append(slices.Clone(keys), conf.EnableHyperNodeDecisionRecordKey), nil)[searchTestJobID()]
	assert.Equal(t, with, unschedulableMessage(restarted), "after a restart")
	assert.Equal(t, 3, recorded.status.podGroupWrites[searchTestJob], "writes of the status of the PodGroup after a restart")
}
