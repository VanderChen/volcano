/*
Copyright 2024 The Volcano Authors.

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

package framework

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"

	"volcano.sh/apis/pkg/apis/scheduling"
	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func newFitErr(taskName, nodeName string, sts ...*api.Status) *api.FitError {
	return api.NewFitErrWithStatus(&api.TaskInfo{Name: taskName}, &api.NodeInfo{Name: nodeName}, sts...)
}

func TestFilterOutPreemptMayNotHelpNodes(t *testing.T) {
	tests := []struct {
		Name      string
		PodGroups []*schedulingv1.PodGroup
		Pods      []*v1.Pod
		Nodes     []*v1.Node
		Queues    []*schedulingv1.Queue
		status    map[api.TaskID]*api.FitError
		want      map[api.TaskID][]string // task's nodes name list which is helpful for preemption
	}{
		{
			Name:      "all are helpful for preemption",
			PodGroups: []*schedulingv1.PodGroup{util.BuildPodGroup("pg1", "c1", "c1", 1, nil, schedulingv1.PodGroupInqueue)},
			Pods: []*v1.Pod{
				util.BuildPod("c1", "p1", "", v1.PodPending, api.BuildResourceList("2", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "master"}, nil),
				util.BuildPod("c1", "p2", "", v1.PodPending, api.BuildResourceList("2", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "worker"}, nil),
			},
			Nodes: []*v1.Node{
				util.BuildNode("n1", api.BuildResourceList("2", "4Gi", []api.ScalarResource{{Name: "pods", Value: "10"}}...), map[string]string{"nodeRole": "worker"}),
				util.BuildNode("n2", api.BuildResourceList("2", "4Gi", []api.ScalarResource{{Name: "pods", Value: "10"}}...), map[string]string{"nodeRole": "worker"}),
			},
			Queues: []*schedulingv1.Queue{util.BuildQueue("c1", 1, nil)},
			status: map[api.TaskID]*api.FitError{},
			want:   map[api.TaskID][]string{"c1-p2": {"n1", "n2"}, "c1-p1": {"n1", "n2"}},
		},
		{
			Name:      "master predicate failed: node selector does not match",
			PodGroups: []*schedulingv1.PodGroup{util.BuildPodGroup("pg1", "c1", "c1", 1, nil, schedulingv1.PodGroupInqueue)},
			Pods: []*v1.Pod{
				util.BuildPod("c1", "p1", "", v1.PodPending, api.BuildResourceList("2", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "master"}, map[string]string{"nodeRole": "master"}),
				util.BuildPod("c1", "p2", "", v1.PodPending, api.BuildResourceList("2", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "worker"}, map[string]string{"nodeRole": "worker"}),
			},
			Nodes:  []*v1.Node{util.BuildNode("n1", api.BuildResourceList("2", "4Gi", []api.ScalarResource{{Name: "pods", Value: "10"}}...), map[string]string{"nodeRole": "worker"})},
			Queues: []*schedulingv1.Queue{util.BuildQueue("c1", 1, nil)},
			status: map[api.TaskID]*api.FitError{"c1-p1": newFitErr("c1-p1", "n1", &api.Status{Reason: "node(s) didn't match Pod's node selector", Code: api.UnschedulableAndUnresolvable})},
			want:   map[api.TaskID][]string{"c1-p2": {"n1"}, "c1-p1": {}},
		},
		{
			Name:      "p1,p3 has node fit error",
			PodGroups: []*schedulingv1.PodGroup{util.BuildPodGroup("pg1", "c1", "c1", 2, map[string]int32{"master": 1, "worker": 1}, schedulingv1.PodGroupInqueue)},
			Pods: []*v1.Pod{
				util.BuildPod("c1", "p0", "", v1.PodPending, api.BuildResourceList("1", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "master"}, map[string]string{"nodeRole": "master"}),
				util.BuildPod("c1", "p1", "", v1.PodPending, api.BuildResourceList("1", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "master"}, map[string]string{"nodeRole": "master"}),
				util.BuildPod("c1", "p2", "", v1.PodPending, api.BuildResourceList("1", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "worker"}, map[string]string{"nodeRole": "worker"}),
				util.BuildPod("c1", "p3", "", v1.PodPending, api.BuildResourceList("1", "1G"), "pg1", map[string]string{"volcano.sh/task-spec": "worker"}, map[string]string{"nodeRole": "worker"}),
			},
			Nodes: []*v1.Node{
				util.BuildNode("n1", api.BuildResourceList("1", "2Gi", []api.ScalarResource{{Name: "pods", Value: "10"}}...), map[string]string{"nodeRole": "master"}),
				util.BuildNode("n2", api.BuildResourceList("1", "2Gi", []api.ScalarResource{{Name: "pods", Value: "10"}}...), map[string]string{"nodeRole": "worker"}),
			},
			Queues: []*schedulingv1.Queue{util.BuildQueue("c1", 1, nil)},
			status: map[api.TaskID]*api.FitError{
				"c1-p1": newFitErr("c1-p1", "n2", &api.Status{Reason: "node(s) didn't match Pod's node selector", Code: api.UnschedulableAndUnresolvable}),
				"c1-p3": newFitErr("c1-p3", "n1", &api.Status{Reason: "node(s) didn't match Pod's node selector", Code: api.UnschedulableAndUnresolvable}),
			},
			// notes that are useful for preempting
			want: map[api.TaskID][]string{
				"c1-p0": {"n1", "n2"},
				"c1-p1": {"n1"},
				"c1-p2": {"n1", "n2"},
				"c1-p3": {"n2"},
			},
		},
	}

	for i, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			scherCache := cache.NewDefaultMockSchedulerCache("test-scheduler")
			for _, node := range test.Nodes {
				scherCache.AddOrUpdateNode(node)
			}
			for _, pod := range test.Pods {
				scherCache.AddPod(pod)
			}
			for _, pg := range test.PodGroups {
				scherCache.AddPodGroupV1beta1(pg)
			}
			for _, queue := range test.Queues {
				scherCache.AddQueueV1beta1(queue)
			}
			ssn := OpenSession(scherCache, nil, nil)
			defer CloseSession(ssn)
			for _, job := range ssn.Jobs {
				for _, task := range job.TaskStatusIndex[api.Pending] {
					if fitErr, exist := test.status[task.UID]; exist {
						fe := api.NewFitErrors()
						fe.SetNodeError(fitErr.NodeName, fitErr)
						job.NodesFitErrors[task.UID] = fe
					}

					// check potential nodes
					potentialNodes := ssn.FilterOutUnschedulableAndUnresolvableNodesForTask(task)
					want := test.want[task.UID]
					got := make([]string, 0, len(potentialNodes))
					for _, node := range potentialNodes {
						got = append(got, node.Name)
					}
					assert.Equal(t, want, got, fmt.Sprintf("case %d: task %s", i, task.UID))
				}
			}
		})
	}
}

func TestUnifiedEvictable_TierWalkAndIntersection(t *testing.T) {
	taskA := &api.TaskInfo{UID: "a"}
	taskB := &api.TaskInfo{UID: "b"}
	taskC := &api.TaskInfo{UID: "c"}
	candidates := []*api.TaskInfo{taskA, taskB, taskC}
	ctx := &api.EvictionContext{Kind: api.EvictionKindGangPreempt}

	ssn := &Session{
		Tiers: []conf.Tier{
			{
				Plugins: []conf.PluginOption{
					{Name: "p1"},
					{Name: "p2"},
				},
			},
		},
		unifiedEvictableFns: map[string]api.UnifiedEvictableFn{},
	}

	ssn.AddUnifiedEvictableFn("p1", func(_ *api.EvictionContext, c []*api.TaskInfo) ([]*api.TaskInfo, int) {
		return []*api.TaskInfo{taskA, taskB}, 1
	})
	ssn.AddUnifiedEvictableFn("p2", func(_ *api.EvictionContext, c []*api.TaskInfo) ([]*api.TaskInfo, int) {
		return []*api.TaskInfo{taskB, taskC}, 1
	})

	result := ssn.UnifiedEvictable(ctx, candidates)
	assert.Len(t, result, 1)
	assert.Equal(t, api.TaskID("b"), result[0].UID)
}

func TestUnifiedEvictable_AbstainSkipped(t *testing.T) {
	taskA := &api.TaskInfo{UID: "a"}
	ctx := &api.EvictionContext{Kind: api.EvictionKindGangPreempt}

	ssn := &Session{
		Tiers: []conf.Tier{
			{
				Plugins: []conf.PluginOption{
					{Name: "abstainer"},
					{Name: "permitter"},
				},
			},
		},
		unifiedEvictableFns: map[string]api.UnifiedEvictableFn{},
	}

	ssn.AddUnifiedEvictableFn("abstainer", func(_ *api.EvictionContext, c []*api.TaskInfo) ([]*api.TaskInfo, int) {
		return nil, 0
	})
	ssn.AddUnifiedEvictableFn("permitter", func(_ *api.EvictionContext, c []*api.TaskInfo) ([]*api.TaskInfo, int) {
		return []*api.TaskInfo{taskA}, 1
	})

	result := ssn.UnifiedEvictable(ctx, []*api.TaskInfo{taskA})
	assert.Len(t, result, 1)
	assert.Equal(t, api.TaskID("a"), result[0].UID)
}

func TestUnifiedEvictable_EmptyCandidatesBlocksTier(t *testing.T) {
	taskA := &api.TaskInfo{UID: "a"}
	ctx := &api.EvictionContext{Kind: api.EvictionKindGangReclaim}

	ssn := &Session{
		Tiers: []conf.Tier{
			{
				Plugins: []conf.PluginOption{
					{Name: "blocker"},
					{Name: "permitter"},
				},
			},
			{
				Plugins: []conf.PluginOption{
					{Name: "fallback"},
				},
			},
		},
		unifiedEvictableFns: map[string]api.UnifiedEvictableFn{},
	}

	ssn.AddUnifiedEvictableFn("blocker", func(_ *api.EvictionContext, c []*api.TaskInfo) ([]*api.TaskInfo, int) {
		return []*api.TaskInfo{}, 1 // non-abstain + empty => block
	})
	ssn.AddUnifiedEvictableFn("permitter", func(_ *api.EvictionContext, c []*api.TaskInfo) ([]*api.TaskInfo, int) {
		return []*api.TaskInfo{taskA}, 1
	})
	ssn.AddUnifiedEvictableFn("fallback", func(_ *api.EvictionContext, c []*api.TaskInfo) ([]*api.TaskInfo, int) {
		return []*api.TaskInfo{taskA}, 1
	})

	result := ssn.UnifiedEvictable(ctx, []*api.TaskInfo{taskA})
	// blocker in tier 0 returns empty with Permit, which sets victims=nil and breaks.
	// victims is nil after the tier-0 loop so tier 1 is tried and fallback returns taskA.
	assert.Len(t, result, 1)
	assert.Equal(t, api.TaskID("a"), result[0].UID)
}

func TestUnifiedEvictable_NoPluginsReturnsNil(t *testing.T) {
	ctx := &api.EvictionContext{Kind: api.EvictionKindGangPreempt}
	ssn := &Session{
		Tiers: []conf.Tier{
			{Plugins: []conf.PluginOption{{Name: "noop"}}},
		},
		unifiedEvictableFns: map[string]api.UnifiedEvictableFn{},
	}

	result := ssn.UnifiedEvictable(ctx, []*api.TaskInfo{{UID: "a"}})
	assert.Nil(t, result)
}

func TestUnifiedEvictable_ContextPassedThrough(t *testing.T) {
	taskA := &api.TaskInfo{UID: "a"}
	job := &api.JobInfo{UID: "job1", Priority: 42}
	ctx := &api.EvictionContext{
		Kind:      api.EvictionKindGangReclaim,
		Job:       job,
		HyperNode: "hn1",
	}

	var receivedCtx *api.EvictionContext
	ssn := &Session{
		Tiers: []conf.Tier{
			{Plugins: []conf.PluginOption{{Name: "spy"}}},
		},
		unifiedEvictableFns: map[string]api.UnifiedEvictableFn{},
	}
	ssn.AddUnifiedEvictableFn("spy", func(c *api.EvictionContext, candidates []*api.TaskInfo) ([]*api.TaskInfo, int) {
		receivedCtx = c
		return candidates, 1
	})

	ssn.UnifiedEvictable(ctx, []*api.TaskInfo{taskA})
	assert.Equal(t, api.EvictionKindGangReclaim, receivedCtx.Kind)
	assert.Equal(t, api.JobID("job1"), receivedCtx.Job.UID)
	assert.Equal(t, "hn1", receivedCtx.HyperNode)
}

func TestHyperNodeGradientForJobFn_ForwardsPurposeAndIntersectsPlugins(t *testing.T) {
	enabled := true
	ssn := &Session{
		Tiers: []conf.Tier{
			{
				Plugins: []conf.PluginOption{
					{Name: "p1", EnabledHyperNodeGradient: &enabled},
					{Name: "p2", EnabledHyperNodeGradient: &enabled},
				},
			},
		},
		hyperNodeGradientForJobFns: map[string]api.HyperNodeGradientForJobFn{},
	}

	root := &api.HyperNodeInfo{Name: "root"}
	hn1 := &api.HyperNodeInfo{Name: "hn1"}
	hn2 := &api.HyperNodeInfo{Name: "hn2"}

	var gotPurpose api.SearchPurpose
	ssn.AddHyperNodeGradientForJobFn("p1", func(job *api.JobInfo, hyperNode *api.HyperNodeInfo, purpose api.SearchPurpose) api.HyperNodeGradientResult {
		gotPurpose = purpose
		return api.HyperNodeGradientResult{Gradients: [][]*api.HyperNodeInfo{{hn1}}}
	})
	ssn.AddHyperNodeGradientForJobFn("p2", func(job *api.JobInfo, hyperNode *api.HyperNodeInfo, purpose api.SearchPurpose) api.HyperNodeGradientResult {
		return api.HyperNodeGradientResult{Gradients: [][]*api.HyperNodeInfo{{hn2}}}
	})

	result, stats := ssn.HyperNodeGradientForJobFn(&api.JobInfo{}, root, api.PurposeEvict)
	assert.Equal(t, api.PurposeEvict, gotPurpose)
	assert.Empty(t, result)
	assert.NotNil(t, stats)
}

func TestHyperNodeGradientForJobFn_NoPluginKeepsCurrentFallback(t *testing.T) {
	ssn := &Session{
		hyperNodeGradientForJobFns: map[string]api.HyperNodeGradientForJobFn{},
	}
	root := &api.HyperNodeInfo{Name: "root"}
	result, _ := ssn.HyperNodeGradientForJobFn(&api.JobInfo{}, root, api.PurposeEvict)
	assert.Equal(t, [][]*api.HyperNodeInfo{{root}}, result)
}

func TestPrePredicateFnRecordsUnschedulablePlugin(t *testing.T) {
	enabled := true
	newSession := func(fn api.PrePredicateFn) *Session {
		ssn := &Session{
			Tiers:                        []conf.Tier{{Plugins: []conf.PluginOption{{Name: "predicates", EnabledPredicate: &enabled}}}},
			prePredicateFns:              make(map[string]api.PrePredicateFn),
			unschedulableJobCacheEnabled: true,
		}
		ssn.AddPrePredicateFn("predicates", fn)
		return ssn
	}
	task := &api.TaskInfo{UID: "task", Job: "job"}

	ssn := newSession(func(*api.TaskInfo) error {
		return &api.PrePredicateError{Plugin: "NodeAffinity", Reason: "no matching node"}
	})
	assert.EqualError(t, ssn.PrePredicateFn(task), "no matching node")
	assert.Equal(t, []unschedulable.Rejection{{
		Plugin: "NodeAffinity",
		Source: unschedulable.RejectionPredicate,
		Tasks:  []api.TaskID{"task"},
	}}, ssn.rejectionsForJob("job"))

	ssn = newSession(func(*api.TaskInfo) error { return fmt.Errorf("internal failure") })
	assert.EqualError(t, ssn.PrePredicateFn(task), "internal failure")
	assert.Empty(t, ssn.rejectionsForJob("job"))
}

type fakeUnschedulableCache struct {
	cached    map[api.JobID][]unschedulable.Rejection
	recorded  map[api.JobID][]unschedulable.Rejection
	forgotten sets.Set[api.JobID]
}

func (f *fakeUnschedulableCache) AddHintProvider(string, unschedulable.HintProvider) {}

func (f *fakeUnschedulableCache) BeginSession() {}

func (f *fakeUnschedulableCache) Record(job *api.JobInfo, rejections []unschedulable.Rejection) {
	f.recorded[job.UID] = rejections
}

func (f *fakeUnschedulableCache) CachedRejections(job *api.JobInfo) []unschedulable.Rejection {
	return f.cached[job.UID]
}

func (f *fakeUnschedulableCache) Forget(jobID api.JobID) {
	f.forgotten.Insert(jobID)
}

func TestApplyCachedSkips(t *testing.T) {
	tests := []struct {
		name       string
		minMembers int32
		tasks      int
		want       api.SkipDecision
	}{
		{
			name:       "skips rejected task when gang remains reachable",
			minMembers: 1,
			tasks:      2,
			want:       api.SkipDecision{Tasks: map[api.TaskID]struct{}{"task-0": {}}},
		},
		{
			name:       "skips allocation when gang becomes unreachable",
			minMembers: 2,
			tasks:      2,
			want:       api.SkipDecision{Allocate: true},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			pending := api.TasksMap{}
			for i := range test.tasks {
				id := api.TaskID(fmt.Sprintf("task-%d", i))
				pending[id] = &api.TaskInfo{UID: id}
			}
			job := &api.JobInfo{
				UID:              "job",
				MinAvailable:     test.minMembers,
				TaskStatusIndex:  map[api.TaskStatus]api.TasksMap{api.Pending: pending},
				TaskMinAvailable: map[string]int32{},
				SubJobs:          map[api.SubJobID]*api.SubJobInfo{},
				MinSubJobs:       map[api.SubJobGID]int32{},
			}
			fakeCache := &fakeUnschedulableCache{
				cached: map[api.JobID][]unschedulable.Rejection{
					job.UID: {{Plugin: "plugin", Source: unschedulable.RejectionPredicate, Tasks: []api.TaskID{"task-0"}}},
				},
			}
			ssn := &Session{
				Jobs:                         map[api.JobID]*api.JobInfo{job.UID: job},
				unschedulableJobCache:        fakeCache,
				unschedulableJobCacheEnabled: true,
			}

			ssn.applyCachedSkips()

			assert.Equal(t, test.want, job.Skip)
		})
	}
}

func TestReconcileUnschedulableCache(t *testing.T) {
	tests := []struct {
		name      string
		prepare   func(*Session, *api.JobInfo)
		wantState string
	}{
		{
			name: "forgets ready Job",
			prepare: func(_ *Session, job *api.JobInfo) {
				job.MinAvailable = 1
				job.TaskStatusIndex[api.Running] = api.TasksMap{"task": {UID: "task"}}
			},
			wantState: "forgotten",
		},
		{
			name: "records fresh rejection for ready elastic Job",
			prepare: func(ssn *Session, job *api.JobInfo) {
				job.MinAvailable = 1
				job.TaskStatusIndex[api.Running] = api.TasksMap{"running": {UID: "running"}}
				ssn.AddRejection(job.UID, "plugin", unschedulable.RejectionPredicate, "extra")
			},
			wantState: "recorded",
		},
		{
			name: "forgets pipelined Job",
			prepare: func(_ *Session, job *api.JobInfo) {
				job.TaskStatusIndex[api.Pipelined] = api.TasksMap{"task": {UID: "task"}}
			},
			wantState: "forgotten",
		},
		{
			name: "records fresh rejection",
			prepare: func(ssn *Session, job *api.JobInfo) {
				ssn.AddRejection(job.UID, "plugin", unschedulable.RejectionPredicate, "task")
			},
			wantState: "recorded",
		},
		{
			name: "forgets Job with fresh rejection that is marked uncacheable",
			prepare: func(ssn *Session, job *api.JobInfo) {
				ssn.AddRejection(job.UID, "plugin", unschedulable.RejectionPredicate, "task")
				ssn.MarkJobUncacheable(job.UID)
			},
			wantState: "forgotten",
		},
		{
			name: "records fresh rejection when another Job is marked uncacheable",
			prepare: func(ssn *Session, job *api.JobInfo) {
				ssn.AddRejection(job.UID, "plugin", unschedulable.RejectionPredicate, "task")
				ssn.MarkJobUncacheable("other")
			},
			wantState: "recorded",
		},
		{
			name: "keeps the mark of a candidate evaluation that is given up",
			prepare: func(ssn *Session, job *api.JobInfo) {
				ssn.AddRejection(job.UID, "plugin", unschedulable.RejectionPredicate, "task")
				ssn.CollectJobRejections(job.UID, func() { ssn.MarkJobUncacheable(job.UID) })
			},
			wantState: "forgotten",
		},
		{
			name: "keeps record for skipped Job",
			prepare: func(_ *Session, job *api.JobInfo) {
				job.Skip.Enqueue = true
			},
			wantState: "unchanged",
		},
		{
			name:      "forgets stale record",
			prepare:   func(*Session, *api.JobInfo) {},
			wantState: "forgotten",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			job := api.NewJobInfo("job")
			job.MinAvailable = 1
			fakeCache := &fakeUnschedulableCache{
				recorded:  map[api.JobID][]unschedulable.Rejection{},
				forgotten: sets.New[api.JobID](),
			}
			ssn := &Session{
				Jobs:                         map[api.JobID]*api.JobInfo{job.UID: job},
				Queues:                       map[api.QueueID]*api.QueueInfo{},
				unschedulableJobCache:        fakeCache,
				unschedulableJobCacheEnabled: true,
			}
			test.prepare(ssn, job)

			ssn.reconcileUnschedulableCache()

			gotState := "unchanged"
			if fakeCache.forgotten.Has(job.UID) {
				gotState = "forgotten"
			} else if len(fakeCache.recorded[job.UID]) > 0 {
				gotState = "recorded"
			}
			if gotState != test.wantState {
				t.Fatalf("cache state = %q, want %q", gotState, test.wantState)
			}
		})
	}
}

func TestQueueScope(t *testing.T) {
	queue := func(name, parent string) *api.QueueInfo {
		return api.NewQueueInfo(&scheduling.Queue{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Spec:       scheduling.QueueSpec{Parent: parent},
		})
	}
	tests := []struct {
		name   string
		queues map[api.QueueID]*api.QueueInfo
		want   []api.QueueID
	}{
		{
			name:   "returns Job queue",
			queues: map[api.QueueID]*api.QueueInfo{"child": queue("child", "")},
			want:   []api.QueueID{"child"},
		},
		{
			name: "includes ancestor queues",
			queues: map[api.QueueID]*api.QueueInfo{
				"child":  queue("child", "parent"),
				"parent": queue("parent", "root"),
				"root":   queue("root", ""),
			},
			want: []api.QueueID{"child", "parent", "root"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ssn := &Session{Queues: test.queues}
			assert.Equal(t, test.want, ssn.queueScope("child"))
		})
	}
}

func TestHyperNodeGradientForJobFn_NilCallbackFailsClosed(t *testing.T) {
	enabled := true
	ssn := &Session{
		Tiers:                      []conf.Tier{{Plugins: []conf.PluginOption{{Name: "nil-gradient", EnabledHyperNodeGradient: &enabled}}}},
		hyperNodeGradientForJobFns: map[string]api.HyperNodeGradientForJobFn{},
	}
	ssn.AddHyperNodeGradientForJobFn("nil-gradient", func(*api.JobInfo, *api.HyperNodeInfo, api.SearchPurpose) api.HyperNodeGradientResult {
		return api.HyperNodeGradientResult{}
	})
	result, stats := ssn.HyperNodeGradientForJobFn(&api.JobInfo{}, &api.HyperNodeInfo{Name: "root"}, api.PurposeAllocate)
	assert.NotNil(t, result)
	assert.Empty(t, result)
	assert.NotNil(t, stats)
}

// TestPredicateForPreemptAction covers Session.PredicateForPreemptAction in its
// entirety against a realistic tier layout. The tier mirrors production: the
// predicate plugins register predicate fns (resourcefit, predicates), while a
// plugin like nodeorder registers none and is skipped. A node stays a preemption
// candidate unless some plugin reports an UnschedulableAndUnresolvable (or
// Error/Skip/Wait) failure; a resolvable Unschedulable failure must not stop the
// tier walk and mask a later unresolvable one.
func TestPredicateForPreemptAction(t *testing.T) {
	task := &api.TaskInfo{Name: "preemptor"}
	node := &api.NodeInfo{Name: "n1"}

	resolvable := func(*api.TaskInfo, *api.NodeInfo) error {
		return api.NewFitErrWithStatus(task, node,
			&api.Status{Code: api.Unschedulable, Reason: "insufficient resources"})
	}
	unresolvable := func(*api.TaskInfo, *api.NodeInfo) error {
		return api.NewFitErrWithStatus(task, node,
			&api.Status{Code: api.UnschedulableAndUnresolvable, Reason: "node taint is not tolerated"})
	}

	newSession := func(predicateFns map[string]api.PredicateFn) *Session {
		enabled := true
		ssn := &Session{
			Tiers: []conf.Tier{{Plugins: []conf.PluginOption{
				{Name: "resourcefit", EnabledPredicate: &enabled},
				{Name: "predicates", EnabledPredicate: &enabled},
				// Non-predicate plugins (nodeorder, proportion, ...) appear in a
				// real tier without a registered predicate fn and must be skipped.
				{Name: "nodeorder", EnabledPredicate: &enabled},
			}}},
			predicateFns: map[string]api.PredicateFn{},
		}
		for name, fn := range predicateFns {
			if fn != nil {
				ssn.AddPredicateFn(name, fn)
			}
		}
		return ssn
	}

	tests := []struct {
		name          string
		resourcefitFn api.PredicateFn
		predicatesFn  api.PredicateFn
		wantErr       bool
	}{
		{
			name:          "all plugins pass, node stays a candidate",
			resourcefitFn: nil,
			predicatesFn:  nil,
		},
		{
			name:          "only resolvable failures, node stays a candidate",
			resourcefitFn: resolvable,
		},
		{
			// The core fix: a later unresolvable failure must not be masked by an
			// earlier resolvable one.
			name:          "later unresolvable is not masked by an earlier resolvable failure",
			resourcefitFn: resolvable,
			predicatesFn:  unresolvable,
			wantErr:       true,
		},
		{
			name:          "unresolvable first excludes the node identically",
			resourcefitFn: unresolvable,
			wantErr:       true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ssn := newSession(map[string]api.PredicateFn{
				"resourcefit": tc.resourcefitFn,
				"predicates":  tc.predicatesFn,
			})

			err := ssn.PredicateForPreemptAction(task, node)
			if !tc.wantErr {
				assert.NoError(t, err, "node should stay a preemption candidate")
				return
			}
			fe, ok := err.(*api.FitError)
			if !assert.True(t, ok, "want FitError, got: %v", err) {
				return
			}
			assert.True(t, fe.Status.ContainsUnschedulableAndUnresolvable(),
				"an unresolvable failure must exclude the node from preemption candidates, got statuses: %v", fe.Status)
		})
	}
}

func TestHyperNodeGradientThreeStates(t *testing.T) {
	root := api.NewHyperNodeInfo(api.BuildHyperNode("root", 3, nil))
	rack := api.NewHyperNodeInfo(api.BuildHyperNode("rack", 2, nil))
	a := api.NewHyperNodeInfo(api.BuildHyperNode("a", 1, nil))
	b := api.NewHyperNodeInfo(api.BuildHyperNode("b", 1, nil))
	outside := api.NewHyperNodeInfo(api.BuildHyperNode("outside", 1, nil))
	root.Children = sets.New(rack.Name, outside.Name)
	rack.Children = sets.New(b.Name, a.Name)
	hyperNodes := api.HyperNodeInfoMap{root.Name: root, rack.Name: rack, a.Name: a, b.Name: b, outside.Name: outside}
	unconstrained := api.HyperNodeGradientResult{Unconstrained: true}
	onlyA := api.HyperNodeGradientResult{Gradients: [][]*api.HyperNodeInfo{{a}}}
	onlyB := api.HyperNodeGradientResult{Gradients: [][]*api.HyperNodeInfo{{b}}}
	both := api.HyperNodeGradientResult{Gradients: [][]*api.HyperNodeInfo{{b, a}}}
	tests := []struct {
		name     string
		results  []api.HyperNodeGradientResult
		disabled bool
		want     [][]*api.HyperNodeInfo
	}{
		{name: "no callbacks", want: [][]*api.HyperNodeInfo{{rack}}},
		{name: "disabled callback", results: []api.HyperNodeGradientResult{unconstrained}, disabled: true, want: [][]*api.HyperNodeInfo{{rack}}},
		{name: "one unconstrained", results: []api.HyperNodeGradientResult{unconstrained}, want: [][]*api.HyperNodeInfo{{a, b}, {rack}}},
		{name: "all unconstrained", results: []api.HyperNodeGradientResult{unconstrained, unconstrained}, want: [][]*api.HyperNodeInfo{{a, b}, {rack}}},
		{name: "unconstrained then candidates", results: []api.HyperNodeGradientResult{unconstrained, onlyA}, want: [][]*api.HyperNodeInfo{{a}}},
		{name: "candidates then unconstrained", results: []api.HyperNodeGradientResult{onlyB, unconstrained}, want: [][]*api.HyperNodeInfo{{b}}},
		{name: "overlapping candidates", results: []api.HyperNodeGradientResult{both, onlyA}, want: [][]*api.HyperNodeInfo{{a}}},
		{name: "disjoint candidates", results: []api.HyperNodeGradientResult{onlyA, onlyB}, want: [][]*api.HyperNodeInfo{}},
		{name: "zero result rejects", results: []api.HyperNodeGradientResult{{}, unconstrained}, want: [][]*api.HyperNodeInfo{}},
		{name: "explicit empty rejects", results: []api.HyperNodeGradientResult{unconstrained, {Gradients: [][]*api.HyperNodeInfo{}}}, want: [][]*api.HyperNodeInfo{}},
		{name: "rejection overrides candidates", results: []api.HyperNodeGradientResult{both, {}}, want: [][]*api.HyperNodeInfo{}},
		{name: "invalid unconstrained result rejects", results: []api.HyperNodeGradientResult{{Unconstrained: true, Gradients: both.Gradients}}, want: [][]*api.HyperNodeInfo{}},
	}
	for _, tc := range tests {
		for _, purpose := range []api.SearchPurpose{api.PurposeAllocate, api.PurposeEvict} {
			for _, subJobCallback := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/purpose=%d/subJob=%t", tc.name, purpose, subJobCallback), func(t *testing.T) {
					ssn := &Session{
						HyperNodes:                    hyperNodes,
						hyperNodeGradientForJobFns:    map[string]api.HyperNodeGradientForJobFn{},
						hyperNodeGradientForSubJobFns: map[string]api.HyperNodeGradientForSubJobFn{},
					}
					enabled := !tc.disabled
					options := []conf.PluginOption{{Name: "unregistered", EnabledHyperNodeGradient: &enabled}}
					calls := 0
					for i, result := range tc.results {
						name := fmt.Sprintf("p%d", i)
						options = append(options, conf.PluginOption{Name: name, EnabledHyperNodeGradient: &enabled})
						callback := func(input *api.HyperNodeInfo, gotPurpose api.SearchPurpose) api.HyperNodeGradientResult {
							calls++
							assert.Same(t, rack, input)
							assert.Equal(t, purpose, gotPurpose)
							return result
						}
						ssn.AddHyperNodeGradientForJobFn(name, func(_ *api.JobInfo, input *api.HyperNodeInfo, p api.SearchPurpose) api.HyperNodeGradientResult {
							return callback(input, p)
						})
						ssn.AddHyperNodeGradientForSubJobFn(name, func(_ *api.SubJobInfo, input *api.HyperNodeInfo, p api.SearchPurpose) api.HyperNodeGradientResult {
							return callback(input, p)
						})
					}
					ssn.Tiers = []conf.Tier{{Plugins: options}}
					var got [][]*api.HyperNodeInfo
					var stats *api.HyperNodeGradientStats
					if subJobCallback {
						got, stats = ssn.HyperNodeGradientForSubJobFn(&api.SubJobInfo{}, rack, purpose)
					} else {
						got, stats = ssn.HyperNodeGradientForJobFn(&api.JobInfo{}, rack, purpose)
					}
					want := append([][]*api.HyperNodeInfo{}, tc.want...)
					if purpose == api.PurposeEvict {
						for i, j := 0, len(want)-1; i < j; i, j = i+1, j-1 {
							want[i], want[j] = want[j], want[i]
						}
					}
					assert.Equal(t, want, got)
					if tc.disabled || len(tc.results) == 0 {
						assert.Zero(t, calls)
						assert.Nil(t, stats)
						return
					}
					assert.Equal(t, len(tc.results), calls)
					if !assert.NotNil(t, stats) {
						return
					}
					assert.Equal(t, hyperNodeCountByTier(got), stats.IntersectedByTier)
					for i, result := range tc.results {
						if result.Unconstrained && len(result.Gradients) == 0 {
							assert.NotContains(t, stats.PluginEligibleByTier, fmt.Sprintf("p%d", i), "unconstrained plugins must not report exclusions")
						} else {
							assert.Contains(t, stats.PluginEligibleByTier, fmt.Sprintf("p%d", i))
						}
					}
				})
			}
		}
	}
}

func TestQueueNodeFilterFn(t *testing.T) {
	nodes := []*api.NodeInfo{{Name: "n1"}, {Name: "n2"}, {Name: "n3"}}
	enabled, disabled := true, false
	ssn := &Session{
		queueNodeFilterFns: make(map[string]api.QueueNodeFilterFn),
		Tiers: []conf.Tier{{Plugins: []conf.PluginOption{
			{Name: "disabled", EnabledPredicate: &disabled},
			{Name: "first", EnabledPredicate: &enabled},
			{Name: "second", EnabledPredicate: &enabled},
		}}},
	}
	queue := &api.QueueInfo{}
	assert.Equal(t, nodes, ssn.QueueNodeFilterFn(queue, nodes), "unregistered filters must not change nodes")
	ssn.AddQueueNodeFilterFn("disabled", func(*api.QueueInfo, []*api.NodeInfo) []*api.NodeInfo {
		t.Fatal("disabled predicate must not filter candidates")
		return nil
	})
	ssn.AddQueueNodeFilterFn("first", func(_ *api.QueueInfo, input []*api.NodeInfo) []*api.NodeInfo {
		return input[1:]
	})
	ssn.AddQueueNodeFilterFn("second", func(_ *api.QueueInfo, input []*api.NodeInfo) []*api.NodeInfo {
		assert.Equal(t, nodes[1:], input)
		return input[:1]
	})
	assert.Equal(t, nodes[1:2], ssn.QueueNodeFilterFn(queue, nodes))
	assert.Len(t, nodes, 3)
}

func TestQueueNodeFilterEnablement(t *testing.T) {
	for _, tc := range []struct {
		name      string
		predicate *bool
		filter    *bool
		wantCalls int
	}{
		{name: "unset flags"},
		{name: "inherits enabled predicate", predicate: ptr.To(true), wantCalls: 1},
		{name: "inherits disabled predicate", predicate: ptr.To(false)},
		{name: "explicitly disabled", predicate: ptr.To(true), filter: ptr.To(false)},
		{name: "explicitly enabled", predicate: ptr.To(false), filter: ptr.To(true), wantCalls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ssn := &Session{
				queueNodeFilterFns: make(map[string]api.QueueNodeFilterFn),
				Tiers: []conf.Tier{{Plugins: []conf.PluginOption{{
					Name: "filter", EnabledPredicate: tc.predicate, EnabledQueueNodeFilter: tc.filter,
				}}}},
			}
			calls := 0
			ssn.AddQueueNodeFilterFn("filter", func(_ *api.QueueInfo, nodes []*api.NodeInfo) []*api.NodeInfo {
				calls++
				return nodes
			})
			ssn.QueueNodeFilterFn(&api.QueueInfo{}, []*api.NodeInfo{{Name: "n1"}})
			assert.Equal(t, tc.wantCalls, calls)
		})
	}
}

// The job node filters of the plugins narrow nodes one after the other, in the
// order of the plugins. A filter may only leave nodes out.
// collectedLogs holds what is logged while a test runs. Other goroutines of
// the test binary can log at the same time.
type collectedLogs struct {
	mu   sync.Mutex
	logs bytes.Buffer
}

func (c *collectedLogs) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.logs.Write(p)
}

// take returns what was logged since the last call.
func (c *collectedLogs) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.logs.Reset()
	return c.logs.String()
}

func TestJobNodeFilterFn(t *testing.T) {
	n1, n2, n3 := &api.NodeInfo{Name: "n1"}, &api.NodeInfo{Name: "n2"}, &api.NodeInfo{Name: "n3"}
	nodes := []*api.NodeInfo{n1, n2, n3}
	// without returns a filter that leaves the named node out.
	without := func(name, reason string) api.JobNodeFilterFn {
		return func(_ *api.JobInfo, input []*api.NodeInfo) ([]*api.NodeInfo, string) {
			var usable []*api.NodeInfo
			for _, node := range input {
				if node.Name != name {
					usable = append(usable, node)
				}
			}
			return usable, reason
		}
	}
	// returning returns a filter that answers with the given nodes whatever
	// it is asked.
	returning := func(usable ...*api.NodeInfo) api.JobNodeFilterFn {
		return func(*api.JobInfo, []*api.NodeInfo) ([]*api.NodeInfo, string) { return usable, "rule" }
	}
	const first, second = "first", "second"

	tests := []struct {
		name string
		// filters are the filters of the plugins first and second.
		filters map[string]api.JobNodeFilterFn
		// gradientDisabled names a plugin whose HyperNode gradient is off.
		gradientDisabled string
		want             []*api.NodeInfo
		// wantLeftOut are the nodes that are left out, with the reason.
		wantLeftOut map[string]string
		// wantBreach tells that the answer of a filter is logged as an error.
		wantBreach  bool
		wantEnabled bool
	}{
		{
			name: "without filters the nodes are returned as they are",
			want: nodes,
		},
		{
			name:        "a filter leaves nodes out and gives the reason",
			filters:     map[string]api.JobNodeFilterFn{first: without("n2", "rule of the first")},
			want:        []*api.NodeInfo{n1, n3},
			wantLeftOut: map[string]string{"n2": "rule of the first"},
			wantEnabled: true,
		},
		{
			name: "a later filter narrows what the earlier one left, and a filter without reason is named",
			filters: map[string]api.JobNodeFilterFn{
				first:  without("n2", "rule of the first"),
				second: without("n3", ""),
			},
			want:        []*api.NodeInfo{n1},
			wantLeftOut: map[string]string{"n2": "rule of the first", "n3": second},
			wantEnabled: true,
		},
		{
			name: "a node is left out for the first filter that leaves it out",
			filters: map[string]api.JobNodeFilterFn{
				first:  without("n2", "rule of the first"),
				second: returning(n1),
			},
			want:        []*api.NodeInfo{n1},
			wantLeftOut: map[string]string{"n2": "rule of the first", "n3": "rule"},
			wantEnabled: true,
		},
		{
			name:        "a filter that leaves no node out gives no reason",
			filters:     map[string]api.JobNodeFilterFn{first: without("other", "rule of the first")},
			want:        nodes,
			wantEnabled: true,
		},
		{
			name:        "a filter may leave every node out",
			filters:     map[string]api.JobNodeFilterFn{first: returning()},
			want:        nil,
			wantLeftOut: map[string]string{"n1": "rule", "n2": "rule", "n3": "rule"},
			wantEnabled: true,
		},
		{
			name:             "the filter of a plugin whose HyperNode gradient is disabled is not asked",
			filters:          map[string]api.JobNodeFilterFn{first: without("n2", "rule of the first")},
			gradientDisabled: first,
			want:             nodes,
		},
		// A filter that does not return its input with nodes left out is in
		// error. The nodes it did not return are left out all the same.
		{
			name: "a node that a filter returns and was not given is not added",
			filters: map[string]api.JobNodeFilterFn{
				first:  returning(n1, &api.NodeInfo{Name: "n4"}),
				second: without("n3", "rule of the second"),
			},
			want:        []*api.NodeInfo{n1},
			wantLeftOut: map[string]string{"n2": "rule", "n3": "rule"},
			wantBreach:  true,
			wantEnabled: true,
		},
		{
			name:        "of a filter that changes the order the nodes it returns are kept, in the order they were given",
			filters:     map[string]api.JobNodeFilterFn{first: returning(n3, n1)},
			want:        []*api.NodeInfo{n1, n3},
			wantLeftOut: map[string]string{"n2": "rule"},
			wantBreach:  true,
			wantEnabled: true,
		},
		{
			name:        "of a filter that returns a node twice the nodes it returns are kept once",
			filters:     map[string]api.JobNodeFilterFn{first: returning(n1, n1)},
			want:        []*api.NodeInfo{n1},
			wantLeftOut: map[string]string{"n2": "rule", "n3": "rule"},
			wantBreach:  true,
			wantEnabled: true,
		},
		{
			name:        "a filter that returns more nodes than it was given leaves no node out",
			filters:     map[string]api.JobNodeFilterFn{first: returning(n1, n2, n3, n3)},
			want:        nodes,
			wantBreach:  true,
			wantEnabled: true,
		},
		{
			name:        "of a filter that returns copies of the nodes the nodes of these names are kept",
			filters:     map[string]api.JobNodeFilterFn{first: returning(&api.NodeInfo{Name: "n2"}, &api.NodeInfo{Name: "n3"})},
			want:        []*api.NodeInfo{n2, n3},
			wantLeftOut: map[string]string{"n1": "rule"},
			wantBreach:  true,
			wantEnabled: true,
		},
	}
	logs := &collectedLogs{}
	klog.LogToStderr(false)
	klog.SetOutput(logs)
	defer func() {
		klog.LogToStderr(true)
		klog.SetOutput(nil)
	}()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ssn := &Session{Tiers: []conf.Tier{{Plugins: []conf.PluginOption{
				{Name: first, EnabledHyperNodeGradient: ptr.To(tt.gradientDisabled != first)},
				{Name: second, EnabledHyperNodeGradient: ptr.To(tt.gradientDisabled != second)},
			}}}}
			for name, filter := range tt.filters {
				ssn.AddJobNodeFilterFn(name, filter)
			}

			logs.take()
			got, leftOut := ssn.JobNodeFilterFn(&api.JobInfo{UID: "ns/job"}, nodes)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantLeftOut, leftOut)
			assert.Equal(t, tt.wantBreach, strings.Contains(logs.take(), "Job node filter did not return its input with nodes left out"))
			if len(tt.want) == len(nodes) {
				assert.Same(t, &nodes[0], &got[0], "nodes of which none is left out are not copied")
			}
			assert.Equal(t, tt.wantEnabled, ssn.JobNodeFilterEnabled())
			assert.Equal(t, []*api.NodeInfo{n1, n2, n3}, nodes, "the nodes that were given are not modified")
		})
	}
}

// A trial of a SubJob is accepted when the SubJob is ready or pipelined. The
// lower bound is the number of tasks below which neither can be the case, as
// far as the plugins declare it.
func TestSubJobPlacementLowerBound(t *testing.T) {
	// gang and strict decide whether a job is ready and vote on whether it is
	// pipelined; voter only votes.
	const gang, strict, voter = "gang", "strict", "voter"
	const declared = 4
	option := func(name string, ready, pipelined bool) conf.PluginOption {
		return conf.PluginOption{
			Name:            name,
			EnabledJobReady: ptr.To(ready), EnabledJobPipelined: ptr.To(pipelined),
			EnabledSubJobReady: ptr.To(ready), EnabledSubJobPipelined: ptr.To(pipelined),
		}
	}
	onlyGang := map[string]int{gang: declared}

	tests := []struct {
		name  string
		tiers []conf.Tier
		// declares is what the plugins declare, by plugin.
		declares map[string]int
		want     int
		// wantWithPolicy is the bound for a SubJob of a job with SubGroup
		// policy when it differs from want.
		wantWithPolicy int
	}{
		{
			name:     "no plugin decides, so one task is enough",
			declares: onlyGang,
			want:     1,
		},
		{
			// Every job counts as ready, whatever the plugin declares.
			name:     "the plugin that declares has no ready function",
			tiers:    []conf.Tier{{Plugins: []conf.PluginOption{option(voter, true, true)}}},
			declares: map[string]int{voter: declared},
			want:     1,
		},
		{
			name:     "the plugin that decides both declares its count",
			tiers:    []conf.Tier{{Plugins: []conf.PluginOption{option(gang, true, true)}}},
			declares: onlyGang,
			want:     declared,
		},
		{
			// Every job counts as pipelined when no plugin votes.
			name:     "the pipelined function of the plugin is disabled",
			tiers:    []conf.Tier{{Plugins: []conf.PluginOption{option(gang, true, false)}}},
			declares: onlyGang,
			want:     1,
		},
		{
			// Every job counts as ready when no plugin objects.
			name:     "the ready function of the plugin is disabled",
			tiers:    []conf.Tier{{Plugins: []conf.PluginOption{option(gang, false, true)}}},
			declares: onlyGang,
			want:     1,
		},
		{
			// A SubJob of a job with SubGroup policy is decided by the
			// functions for SubJobs, and every such SubJob counts as ready.
			name: "the ready function for SubJobs is disabled",
			tiers: []conf.Tier{{Plugins: []conf.PluginOption{{
				Name:            gang,
				EnabledJobReady: ptr.To(true), EnabledJobPipelined: ptr.To(true),
				EnabledSubJobReady: ptr.To(false), EnabledSubJobPipelined: ptr.To(true),
			}}}},
			declares:       onlyGang,
			want:           declared,
			wantWithPolicy: 1,
		},
		{
			// Both must agree, so the larger count is needed.
			name:     "two plugins decide and declare different counts",
			tiers:    []conf.Tier{{Plugins: []conf.PluginOption{option(strict, true, true), option(gang, true, true)}}},
			declares: map[string]int{strict: declared + 2, gang: declared},
			want:     declared + 2,
		},
		{
			// The rejection of the declaring plugin decides in its tier.
			name:     "another plugin votes in the same tier",
			tiers:    []conf.Tier{{Plugins: []conf.PluginOption{option(voter, false, true), option(gang, true, true)}}},
			declares: onlyGang,
			want:     declared,
		},
		{
			// The earlier tier can vote for the job before the declaring
			// plugin is asked.
			name: "another plugin votes in an earlier tier",
			tiers: []conf.Tier{
				{Plugins: []conf.PluginOption{option(voter, false, true)}},
				{Plugins: []conf.PluginOption{option(gang, true, true)}},
			},
			declares: onlyGang,
			want:     1,
		},
		{
			name: "another plugin votes in a later tier",
			tiers: []conf.Tier{
				{Plugins: []conf.PluginOption{option(gang, true, true)}},
				{Plugins: []conf.PluginOption{option(voter, false, true)}},
			},
			declares: onlyGang,
			want:     declared,
		},
	}
	for _, tt := range tests {
		for _, withPolicy := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/SubGroup policy=%t", tt.name, withPolicy), func(t *testing.T) {
				ssn := &Session{
					Tiers:              tt.tiers,
					jobReadyFns:        map[string]api.ValidateFn{},
					jobPipelinedFns:    map[string]api.VoteFn{},
					subJobReadyFns:     map[string]api.ValidateFn{},
					subJobPipelinedFns: map[string]api.VoteFn{},
					subJobMinTasksFns:  map[string]api.SubJobMinTasksFn{},
				}
				ready := func(interface{}) bool { return false }
				vote := func(interface{}) int { return -1 }
				// A job without SubGroup policy is decided by the functions
				// for jobs, a SubJob of a job with one by those for SubJobs.
				for _, name := range []string{gang, strict} {
					if withPolicy {
						ssn.AddSubJobReadyFn(name, ready)
						ssn.AddSubJobPipelinedFn(name, vote)
					} else {
						ssn.AddJobReadyFn(name, ready)
						ssn.AddJobPipelinedFn(name, vote)
					}
				}
				if withPolicy {
					ssn.AddSubJobPipelinedFn(voter, vote)
				} else {
					ssn.AddJobPipelinedFn(voter, vote)
				}
				for name, count := range tt.declares {
					ssn.AddSubJobMinTasksFn(name, func(*api.JobInfo, *api.SubJobInfo) int { return count })
				}

				job := &api.JobInfo{PodGroup: &api.PodGroup{}}
				want := tt.want
				if withPolicy {
					job.PodGroup.Spec.SubGroupPolicy = []scheduling.SubGroupPolicySpec{{Name: "workers"}}
					if tt.wantWithPolicy != 0 {
						want = tt.wantWithPolicy
					}
				}
				assert.Equal(t, want, ssn.SubJobPlacementLowerBound(job, &api.SubJobInfo{}))
			})
		}
	}
}

// A plugin that filters or scores declares which label keys and annotation
// keys of a pod it reads. What the enabled plugins read is the union of what
// they declare, and it is known only when every plugin that filters or scores
// has declared. A plugin filters or scores when it registered one of the
// functions below and the tier has that function enabled for it.
func TestPodMetadataKeysRead(t *testing.T) {
	const filter, score, other = "filter", "score", "other"
	// registrations are the functions with which a plugin decides where a
	// pod is placed or whether its job counts as placed.
	registrations := map[string]func(ssn *Session, name string){
		"predicate":         func(ssn *Session, name string) { ssn.AddPredicateFn(name, nil) },
		"pre-predicate":     func(ssn *Session, name string) { ssn.AddPrePredicateFn(name, nil) },
		"best node":         func(ssn *Session, name string) { ssn.AddBestNodeFn(name, nil) },
		"node order":        func(ssn *Session, name string) { ssn.AddNodeOrderFn(name, nil) },
		"batch node order":  func(ssn *Session, name string) { ssn.AddBatchNodeOrderFn(name, nil) },
		"node map":          func(ssn *Session, name string) { ssn.AddNodeMapFn(name, nil) },
		"node reduce":       func(ssn *Session, name string) { ssn.AddNodeReduceFn(name, nil) },
		"HyperNode order":   func(ssn *Session, name string) { ssn.AddHyperNodeOrderFn(name, nil) },
		"queue node filter": func(ssn *Session, name string) { ssn.AddQueueNodeFilterFn(name, nil) },
		"job node filter":   func(ssn *Session, name string) { ssn.AddJobNodeFilterFn(name, nil) },
		"HyperNode gradient for jobs": func(ssn *Session, name string) {
			ssn.AddHyperNodeGradientForJobFn(name, nil)
		},
		"HyperNode gradient for SubJobs": func(ssn *Session, name string) {
			ssn.AddHyperNodeGradientForSubJobFn(name, nil)
		},
		"HyperNode candidate":  func(ssn *Session, name string) { ssn.AddHyperNodeCandidateFn(name, nil) },
		"allocatable":          func(ssn *Session, name string) { ssn.AddAllocatableFn(name, nil) },
		"job ready":            func(ssn *Session, name string) { ssn.AddJobReadyFn(name, nil) },
		"job pipelined":        func(ssn *Session, name string) { ssn.AddJobPipelinedFn(name, nil) },
		"SubJob ready":         func(ssn *Session, name string) { ssn.AddSubJobReadyFn(name, nil) },
		"SubJob pipelined":     func(ssn *Session, name string) { ssn.AddSubJobPipelinedFn(name, nil) },
		"SubJob minimum tasks": func(ssn *Session, name string) { ssn.AddSubJobMinTasksFn(name, nil) },
	}
	// enabled returns the option of a plugin for which the tier has the
	// function enabled, and disabled the one for which it has not.
	type options struct{ enabled, disabled conf.PluginOption }
	flags := map[string]options{
		"predicate":        {conf.PluginOption{EnabledPredicate: ptr.To(true)}, conf.PluginOption{EnabledPredicate: ptr.To(false)}},
		"pre-predicate":    {conf.PluginOption{EnabledPredicate: ptr.To(true)}, conf.PluginOption{EnabledPredicate: ptr.To(false)}},
		"best node":        {conf.PluginOption{EnabledBestNode: ptr.To(true)}, conf.PluginOption{EnabledBestNode: ptr.To(false)}},
		"node order":       {conf.PluginOption{EnabledNodeOrder: ptr.To(true)}, conf.PluginOption{EnabledNodeOrder: ptr.To(false)}},
		"batch node order": {conf.PluginOption{EnabledNodeOrder: ptr.To(true)}, conf.PluginOption{EnabledNodeOrder: ptr.To(false)}},
		"node map":         {conf.PluginOption{EnabledNodeOrder: ptr.To(true)}, conf.PluginOption{EnabledNodeOrder: ptr.To(false)}},
		"node reduce":      {conf.PluginOption{EnabledNodeOrder: ptr.To(true)}, conf.PluginOption{EnabledNodeOrder: ptr.To(false)}},
		"HyperNode order":  {conf.PluginOption{EnabledHyperNodeOrder: ptr.To(true)}, conf.PluginOption{EnabledHyperNodeOrder: ptr.To(false)}},
		// The node filter of queues follows the predicate setting unless it
		// is set itself.
		"queue node filter": {conf.PluginOption{EnabledPredicate: ptr.To(true)}, conf.PluginOption{EnabledPredicate: ptr.To(true), EnabledQueueNodeFilter: ptr.To(false)}},
		// The node filter of jobs is asked while the HyperNode gradient of
		// the plugin is enabled.
		"job node filter": {conf.PluginOption{EnabledHyperNodeGradient: ptr.To(true)}, conf.PluginOption{EnabledHyperNodeGradient: ptr.To(false)}},
		"HyperNode gradient for jobs": {
			conf.PluginOption{EnabledHyperNodeGradient: ptr.To(true)}, conf.PluginOption{EnabledHyperNodeGradient: ptr.To(false)},
		},
		"HyperNode gradient for SubJobs": {
			conf.PluginOption{EnabledHyperNodeGradient: ptr.To(true)}, conf.PluginOption{EnabledHyperNodeGradient: ptr.To(false)},
		},
		"HyperNode candidate": {conf.PluginOption{EnabledHyperNodeGradient: ptr.To(true)}, conf.PluginOption{EnabledHyperNodeGradient: ptr.To(false)}},
		"allocatable":         {conf.PluginOption{EnabledAllocatable: ptr.To(true)}, conf.PluginOption{EnabledAllocatable: ptr.To(false)}},
		"job ready":           {conf.PluginOption{EnabledJobReady: ptr.To(true)}, conf.PluginOption{EnabledJobReady: ptr.To(false)}},
		"job pipelined":       {conf.PluginOption{EnabledJobPipelined: ptr.To(true)}, conf.PluginOption{EnabledJobPipelined: ptr.To(false)}},
		"SubJob ready":        {conf.PluginOption{EnabledSubJobReady: ptr.To(true)}, conf.PluginOption{EnabledSubJobReady: ptr.To(false)}},
		"SubJob pipelined":    {conf.PluginOption{EnabledSubJobPipelined: ptr.To(true)}, conf.PluginOption{EnabledSubJobPipelined: ptr.To(false)}},
		// How many tasks a SubJob needs is asked with its ready function
		// and with its pipelined function.
		"SubJob minimum tasks": {
			conf.PluginOption{EnabledSubJobPipelined: ptr.To(true)},
			conf.PluginOption{EnabledSubJobReady: ptr.To(false), EnabledSubJobPipelined: ptr.To(false)},
		},
	}
	named := func(option conf.PluginOption, name string) conf.PluginOption {
		option.Name = name
		return option
	}
	type declaration struct{ labels, annotations []string }

	type test struct {
		name  string
		tiers []conf.Tier
		// registers are the functions the plugins registered, by plugin, and
		// declares what they declare.
		registers map[string][]string
		declares  map[string]declaration
		// wantLabels and wantAnnotations are the keys that are read, and
		// wantComplete tells whether they are all of them.
		wantLabels, wantAnnotations []string
		wantComplete                bool
	}
	tests := []test{
		{
			name:         "no plugin filters or scores",
			tiers:        []conf.Tier{{Plugins: []conf.PluginOption{{Name: other, EnabledJobOrder: ptr.To(true)}}}},
			wantComplete: true,
		},
		{
			// It is not asked: the order of the tasks is compared itself.
			name: "a plugin that only orders jobs, SubJobs and tasks does not declare",
			tiers: []conf.Tier{{Plugins: []conf.PluginOption{{
				Name: other, EnabledJobOrder: ptr.To(true), EnabledSubJobOrder: ptr.To(true), EnabledTaskOrder: ptr.To(true),
			}}}},
			registers:    map[string][]string{other: {"job order", "SubJob order", "task order"}},
			wantComplete: true,
		},
		{
			// What a plugin that is not asked declares is not read.
			name: "a plugin that only orders jobs, SubJobs and tasks declares",
			tiers: []conf.Tier{{Plugins: []conf.PluginOption{{
				Name: other, EnabledJobOrder: ptr.To(true), EnabledSubJobOrder: ptr.To(true), EnabledTaskOrder: ptr.To(true),
			}}}},
			registers:    map[string][]string{other: {"job order", "SubJob order", "task order"}},
			declares:     map[string]declaration{other: {labels: []string{"rank"}}},
			wantComplete: true,
		},
		{
			name: "the plugins of two tiers declare",
			tiers: []conf.Tier{
				{Plugins: []conf.PluginOption{named(flags["predicate"].enabled, filter)}},
				{Plugins: []conf.PluginOption{named(flags["node order"].enabled, score)}},
			},
			registers: map[string][]string{filter: {"predicate"}, score: {"node order"}},
			declares: map[string]declaration{
				filter: {labels: []string{"pool"}, annotations: []string{"policy"}},
				score:  {labels: []string{"pool", "rank"}},
			},
			wantLabels:      []string{"pool", "rank"},
			wantAnnotations: []string{"policy"},
			wantComplete:    true,
		},
		{
			name:         "a plugin declares that it reads nothing",
			tiers:        []conf.Tier{{Plugins: []conf.PluginOption{named(flags["predicate"].enabled, filter)}}},
			registers:    map[string][]string{filter: {"predicate"}},
			declares:     map[string]declaration{filter: {}},
			wantComplete: true,
		},
		{
			// What the plugin that scores reads is not known.
			name: "one of two plugins does not declare",
			tiers: []conf.Tier{{Plugins: []conf.PluginOption{
				named(flags["predicate"].enabled, filter), named(flags["node order"].enabled, score),
			}}},
			registers:  map[string][]string{filter: {"predicate"}, score: {"node order"}},
			declares:   map[string]declaration{filter: {labels: []string{"pool"}}},
			wantLabels: []string{"pool"},
		},
		{
			// The declaration of a plugin that is not asked is not read.
			name: "a plugin that declares has its function disabled",
			tiers: []conf.Tier{{Plugins: []conf.PluginOption{
				named(flags["predicate"].disabled, filter), named(flags["node order"].enabled, score),
			}}},
			registers:    map[string][]string{filter: {"predicate"}, score: {"node order"}},
			declares:     map[string]declaration{filter: {labels: []string{"pool"}}, score: {labels: []string{"rank"}}},
			wantLabels:   []string{"rank"},
			wantComplete: true,
		},
		{
			name:         "a plugin that is in no tier does not count",
			tiers:        []conf.Tier{{Plugins: []conf.PluginOption{named(flags["node order"].enabled, score)}}},
			registers:    map[string][]string{filter: {"predicate"}, score: {"node order"}},
			declares:     map[string]declaration{score: {}},
			wantComplete: true,
		},
	}
	// orders are the functions with which a plugin orders only.
	orders := map[string]func(ssn *Session, name string){
		"job order":    func(ssn *Session, name string) { ssn.AddJobOrderFn(name, nil) },
		"SubJob order": func(ssn *Session, name string) { ssn.AddSubJobOrderFn(name, nil) },
		"task order":   func(ssn *Session, name string) { ssn.AddTaskOrderFn(name, nil) },
	}
	// Every function with which a plugin decides makes it one that must
	// declare, while the tier has the function enabled.
	for function := range registrations {
		tests = append(tests,
			test{
				name:      "a plugin with a " + function + " function does not declare",
				tiers:     []conf.Tier{{Plugins: []conf.PluginOption{named(flags[function].enabled, filter)}}},
				registers: map[string][]string{filter: {function}},
			},
			test{
				name:         "a plugin with a " + function + " function that is disabled does not declare",
				tiers:        []conf.Tier{{Plugins: []conf.PluginOption{named(flags[function].disabled, filter)}}},
				registers:    map[string][]string{filter: {function}},
				wantComplete: true,
			},
		)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ssn := &Session{
				Tiers:              tt.tiers,
				predicateFns:       map[string]api.PredicateFn{},
				prePredicateFns:    map[string]api.PrePredicateFn{},
				bestNodeFns:        map[string]api.BestNodeFn{},
				nodeOrderFns:       map[string]api.NodeOrderFn{},
				batchNodeOrderFns:  map[string]api.BatchNodeOrderFn{},
				nodeMapFns:         map[string]api.NodeMapFn{},
				nodeReduceFns:      map[string]api.NodeReduceFn{},
				hyperNodeOrderFns:  map[string]api.HyperNodeOrderFn{},
				queueNodeFilterFns: map[string]api.QueueNodeFilterFn{},
				jobNodeFilterFns:   map[string]api.JobNodeFilterFn{},
				podMetadataKeysFns: map[string]api.PodMetadataKeysFn{},

				hyperNodeGradientForJobFns:    map[string]api.HyperNodeGradientForJobFn{},
				hyperNodeGradientForSubJobFns: map[string]api.HyperNodeGradientForSubJobFn{},
				hyperNodeCandidateFns:         map[string]api.HyperNodeCandidateFn{},
				allocatableFns:                map[string]api.AllocatableFn{},
				jobReadyFns:                   map[string]api.ValidateFn{},
				jobPipelinedFns:               map[string]api.VoteFn{},
				subJobReadyFns:                map[string]api.ValidateFn{},
				subJobPipelinedFns:            map[string]api.VoteFn{},
				subJobMinTasksFns:             map[string]api.SubJobMinTasksFn{},
				jobOrderFns:                   map[string]api.CompareFn{},
				subJobOrderFns:                map[string]api.CompareFn{},
				taskOrderFns:                  map[string]api.CompareFn{},
			}
			for name, functions := range tt.registers {
				for _, function := range functions {
					if register, found := registrations[function]; found {
						register(ssn, name)
						continue
					}
					orders[function](ssn, name)
				}
			}
			for name, declared := range tt.declares {
				ssn.AddPodMetadataKeysFn(name, func() ([]string, []string) { return declared.labels, declared.annotations })
			}

			labels, annotations, complete := ssn.PodMetadataKeysRead()

			assert.ElementsMatch(t, tt.wantLabels, sets.List(labels), "labels")
			assert.ElementsMatch(t, tt.wantAnnotations, sets.List(annotations), "annotations")
			assert.Equal(t, tt.wantComplete, complete)
		})
	}
}
