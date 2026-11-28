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
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/record"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	// tieTestGroupLabel tells the SubGroups of a job apart. SubGroups are
	// handled in the order of its values.
	tieTestGroupLabel = "group"
	// tieTestPinLabel marks the only node a pinned pod may use.
	tieTestPinLabel = "pinned"
)

// searchConfiguration returns the allocate arguments that turn on the search
// options with the given keys.
func searchConfiguration(keys ...string) []conf.Configuration {
	if len(keys) == 0 {
		return nil
	}
	arguments := map[string]interface{}{}
	for _, key := range keys {
		arguments[key] = true
	}
	return []conf.Configuration{{Name: "allocate", Arguments: arguments}}
}

// tieBreakConfiguration returns the allocate arguments that turn the
// deterministic tie-break on or off.
func tieBreakConfiguration(enabled bool) []conf.Configuration {
	if !enabled {
		return nil
	}
	return searchConfiguration(conf.EnableDeterministicTieBreakKey)
}

// describePlacement lists the placed tasks of a job with their nodes.
func describePlacement(job *api.JobInfo) string {
	placed := placedNodes(job)
	lines := make([]string, 0, len(placed))
	for task, node := range placed {
		lines = append(lines, task+"="+node)
	}
	sort.Strings(lines)
	return strings.Join(lines, ",")
}

func TestTieRounds(t *testing.T) {
	const jobID = api.JobID("ns/job")
	type attempt struct {
		session  types.UID
		podGroup types.UID
	}
	tests := []struct {
		name      string
		attempts  []attempt
		wantRound uint32
	}{
		{
			name:      "a job that was never tried is at round zero",
			wantRound: 0,
		},
		{
			name:      "the first cycle is round zero",
			attempts:  []attempt{{session: "s1", podGroup: "pg1"}},
			wantRound: 0,
		},
		{
			name:      "trying a job again in the same cycle keeps its round",
			attempts:  []attempt{{session: "s1", podGroup: "pg1"}, {session: "s1", podGroup: "pg1"}},
			wantRound: 0,
		},
		{
			name:      "every further cycle advances the round",
			attempts:  []attempt{{session: "s1", podGroup: "pg1"}, {session: "s2", podGroup: "pg1"}, {session: "s2", podGroup: "pg1"}, {session: "s3", podGroup: "pg1"}},
			wantRound: 2,
		},
		{
			name:      "a job created again under the same name starts over",
			attempts:  []attempt{{session: "s1", podGroup: "pg1"}, {session: "s2", podGroup: "pg1"}, {session: "s3", podGroup: "pg2"}},
			wantRound: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rounds := tieRounds{}
			for _, attempt := range tt.attempts {
				rounds.begin(attempt.session, &api.JobInfo{UID: jobID, PgUID: attempt.podGroup})
			}
			assert.Equal(t, tt.wantRound, rounds.of(jobID))
		})
	}
}

func TestTieRoundsPrune(t *testing.T) {
	rounds := tieRounds{}
	kept, gone := &api.JobInfo{UID: "ns/kept", PgUID: "pg1"}, &api.JobInfo{UID: "ns/gone", PgUID: "pg2"}
	for _, session := range []types.UID{"s1", "s2"} {
		rounds.begin(session, kept)
		rounds.begin(session, gone)
	}

	rounds.prune(map[api.JobID]*api.JobInfo{kept.UID: kept})

	assert.Len(t, rounds, 1)
	assert.Equal(t, uint32(1), rounds.of(kept.UID), "a job that still exists keeps its round")
	assert.Equal(t, uint32(0), rounds.of(gone.UID), "a job that is gone is forgotten")
}

// The tie order decides the same input the same way, lets different units
// prefer different candidates, and lets one unit prefer different candidates
// in different rounds.
func TestTieOrder(t *testing.T) {
	candidates := []string{"zone-0-rack-0", "zone-0-rack-1"}
	first := func(unit string, round uint32) string {
		if newTieOrder(unit, round).less(candidates[0], candidates[1]) {
			return candidates[0]
		}
		return candidates[1]
	}
	// If the keys were random, 16 units or rounds would all prefer the same
	// of two candidates by a chance of 1 in 32768.
	const samples = 16

	t.Run("the same input gives the same key", func(t *testing.T) {
		assert.Equal(t, newTieOrder("ns/job", 3).key(candidates[0]), newTieOrder("ns/job", 3).key(candidates[0]))
	})
	t.Run("the unit and the candidate are told apart", func(t *testing.T) {
		assert.NotEqual(t, newTieOrder("ab", 0).key("c"), newTieOrder("a", 0).key("bc"))
	})
	t.Run("the order of two candidates does not depend on how they are passed", func(t *testing.T) {
		order := newTieOrder("ns/job", 0)
		assert.NotEqual(t, order.less(candidates[0], candidates[1]), order.less(candidates[1], candidates[0]))
	})
	t.Run("units differ in the candidate they prefer", func(t *testing.T) {
		preferred := sets.New[string]()
		for i := 0; i < samples; i++ {
			preferred.Insert(first(fmt.Sprintf("ns/job-%d", i), 0))
		}
		assert.Len(t, preferred, len(candidates))
	})
	t.Run("a unit prefers another candidate in some later round", func(t *testing.T) {
		preferred := sets.New[string]()
		for round := uint32(0); round < samples; round++ {
			preferred.Insert(first("ns/job", round))
		}
		assert.Len(t, preferred, len(candidates))
	})
}

func TestSelectBestByTieKey(t *testing.T) {
	name := func(candidate string) string { return candidate }
	order := newTieOrder("ns/job", 0)
	tied := []string{"a", "b", "c", "d"}
	first := tied[0]
	for _, candidate := range tied[1:] {
		if order.less(candidate, first) {
			first = candidate
		}
	}

	tests := []struct {
		name      string
		scores    map[float64][]string
		want      string
		wantScore float64
		wantFound bool
	}{
		{
			name:   "no candidate",
			scores: map[float64][]string{},
		},
		{
			name:      "the highest score wins without a tie",
			scores:    map[float64][]string{1: {"low"}, 3: {"high"}, 2: {"middle"}},
			want:      "high",
			wantScore: 3,
			wantFound: true,
		},
		{
			name:      "the first candidate of the tie order wins among the highest scores",
			scores:    map[float64][]string{5: tied, 1: {"low"}},
			want:      first,
			wantScore: 5,
			wantFound: true,
		},
		{
			name:      "the result does not depend on the order of the candidates",
			scores:    map[float64][]string{5: {"d", "c", "b", "a"}},
			want:      first,
			wantScore: 5,
			wantFound: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, score, found := selectBestByTieKey(tt.scores, name, order)
			assert.Equal(t, tt.wantFound, found)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantScore, score)
		})
	}
}

// tieTestRacks are HyperNodes that tie in the tests of the selection functions.
var tieTestRacks = []string{"zone-0-rack-0", "zone-0-rack-1", "zone-0-rack-2", "zone-0-rack-3"}

// tieTestSamples is the number of units or rounds a test of a selection
// function compares. Choices that spread evenly over four tied candidates are
// all the same in 16 samples by a chance of 1 in a billion.
const tieTestSamples = 16

// tieTestChoices collects what choose returns for every sample. Every choice
// must be one of the allowed candidates.
func tieTestChoices(t *testing.T, allowed []string, choose func(sample int) (string, error)) sets.Set[string] {
	chosen := sets.New[string]()
	for sample := 0; sample < tieTestSamples; sample++ {
		got, err := choose(sample)
		require.NoError(t, err)
		assert.Contains(t, allowed, got, "sample %d", sample)
		chosen.Insert(got)
	}
	return chosen
}

// newTieTestAction returns an action with the deterministic tie-break on that
// tried the job in the given number of earlier sessions.
func newTieTestAction(ssn *framework.Session, job api.JobID, round uint32) *Action {
	action := New()
	action.session = ssn
	action.options.deterministicTieBreak = true
	action.tieRounds = tieRounds{job: &tieRound{round: round}}
	return action
}

func TestSelectBestHyperNodeForJob(t *testing.T) {
	const jobID = api.JobID("ns/job")
	tiedScores := map[string]float64{"zone-0-rack-low": 1}
	for _, hyperNode := range tieTestRacks {
		tiedScores[hyperNode] = 5
	}

	tests := []struct {
		name    string
		scores  map[string]float64
		want    []string
		wantErr bool
	}{
		{
			name:    "no candidate",
			scores:  map[string]float64{},
			wantErr: true,
		},
		{
			name:   "the highest score wins without a tie",
			scores: map[string]float64{"low": 1, "high": 3, "middle": 2},
			want:   []string{"high"},
		},
		{
			name:   "one of the candidates with the highest score wins",
			scores: tiedScores,
			want:   tieTestRacks,
		},
		{
			name:    "a candidate that scores negative infinity is not a solution",
			scores:  map[string]float64{"a": math.Inf(-1), "b": math.Inf(-1)},
			wantErr: true,
		},
	}
	sampleJob := func(sample int) api.JobID { return api.JobID(fmt.Sprintf("%s-%d", jobID, sample)) }
	for _, tt := range tests {
		t.Run(tt.name+"/deterministic=false", func(t *testing.T) {
			got, err := New().selectBestHyperNodeForJob(tt.scores, &api.JobInfo{UID: jobID})
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, tt.want, got)
		})
		// Every job orders the candidates in its own way, so a candidate that
		// must not win is checked against the order of several jobs.
		t.Run(tt.name+"/deterministic=true", func(t *testing.T) {
			for sample := 0; sample < tieTestSamples; sample++ {
				job := sampleJob(sample)
				got, err := newTieTestAction(nil, job, 0).selectBestHyperNodeForJob(tt.scores, &api.JobInfo{UID: job})
				if tt.wantErr {
					assert.Error(t, err, "job %s", job)
					continue
				}
				require.NoError(t, err, "job %s", job)
				assert.Contains(t, tt.want, got, "job %s", job)
			}
		})
	}

	choose := func(job api.JobID, round uint32) (string, error) {
		return newTieTestAction(nil, job, round).selectBestHyperNodeForJob(tiedScores, &api.JobInfo{UID: job})
	}
	t.Run("jobs differ in the tied candidate they get", func(t *testing.T) {
		chosen := tieTestChoices(t, tieTestRacks, func(sample int) (string, error) { return choose(sampleJob(sample), 0) })
		assert.Greater(t, chosen.Len(), 1)
	})
	t.Run("a job gets another tied candidate in some later round", func(t *testing.T) {
		chosen := tieTestChoices(t, tieTestRacks, func(sample int) (string, error) { return choose(jobID, uint32(sample)) })
		assert.Greater(t, chosen.Len(), 1)
	})
	t.Run("the same job and round get the same tied candidate", func(t *testing.T) {
		chosen := tieTestChoices(t, tieTestRacks, func(int) (string, error) { return choose(jobID, 3) })
		assert.Len(t, chosen, 1)
	})
}

func TestSelectBestHyperNodeForSubJob(t *testing.T) {
	const jobID = api.JobID("ns/job")
	// No plugin scores HyperNodes in this session, so all candidates tie.
	test := uthelper.TestCommonStruct{}
	ssn := test.RegisterSession(nil, nil)
	defer test.Close()
	tied := map[string]*framework.Statement{}
	for _, hyperNode := range tieTestRacks {
		tied[hyperNode] = nil
	}
	subJob := func(index int) *api.SubJobInfo {
		return &api.SubJobInfo{UID: api.SubJobID(fmt.Sprintf("%s/worker-%d", jobID, index)), Job: jobID}
	}

	tests := []struct {
		name       string
		candidates map[string]*framework.Statement
		want       []string
		wantErr    bool
	}{
		{
			name:    "no candidate",
			wantErr: true,
		},
		{
			name:       "one of the candidates with the highest score wins",
			candidates: tied,
			want:       tieTestRacks,
		},
	}
	for _, tt := range tests {
		for _, deterministic := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/deterministic=%t", tt.name, deterministic), func(t *testing.T) {
				action := New()
				action.session = ssn
				if deterministic {
					action = newTieTestAction(ssn, jobID, 0)
				}
				got, score, err := action.selectBestHyperNodeForSubJob(tt.candidates, subJob(0))
				if tt.wantErr {
					assert.Error(t, err)
					return
				}
				require.NoError(t, err)
				assert.Contains(t, tt.want, got)
				assert.Zero(t, score)
			})
		}
	}

	choose := func(index int, round uint32) (string, error) {
		got, _, err := newTieTestAction(ssn, jobID, round).selectBestHyperNodeForSubJob(tied, subJob(index))
		return got, err
	}
	t.Run("SubGroups of one job differ in the tied candidate they get", func(t *testing.T) {
		chosen := tieTestChoices(t, tieTestRacks, func(sample int) (string, error) { return choose(sample, 0) })
		assert.Greater(t, chosen.Len(), 1)
	})
	t.Run("a SubGroup gets another tied candidate in some later round of its job", func(t *testing.T) {
		chosen := tieTestChoices(t, tieTestRacks, func(sample int) (string, error) { return choose(0, uint32(sample)) })
		assert.Greater(t, chosen.Len(), 1)
	})
	t.Run("the same SubGroup and round get the same tied candidate", func(t *testing.T) {
		chosen := tieTestChoices(t, tieTestRacks, func(int) (string, error) { return choose(0, 3) })
		assert.Len(t, chosen, 1)
	})
}

// Equally scored HyperNodes and nodes are chosen at random, unless the
// deterministic tie-break is on: then the same job gets the same placement in
// every run.
func TestAllocateTieBreak(t *testing.T) {
	// Each run schedules the same job in a fresh cache. Random choices differ
	// between runs, so one outcome is not enough to tell the two modes apart.
	// With 4 tied candidates, 40 random runs that all agree are out of reach:
	// the most likely candidate would have to win every time.
	const (
		runs       = 40
		candidates = 4
	)
	nodeResources := api.BuildResourceList("4", "8Gi", api.ScalarResource{Name: "pods", Value: "10"})
	queue := []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)}

	scenarios := []struct {
		name  string
		build func() (*rackTree, *uthelper.TestCommonStruct)
	}{
		{
			// Every rack has room for the whole job on its only node.
			name: "racks tie as the HyperNode of a job",
			build: func() (*rackTree, *uthelper.TestCommonStruct) {
				tree := newRackTree([]int{candidates}, 1, nodeResources)
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("2", "1Gi"))
				return tree, &uthelper.TestCommonStruct{PodGroups: []*schedulingv1beta1.PodGroup{podGroup}, Pods: pods, Queues: queue}
			},
		},
		{
			// Each SubGroup fills a rack, so the job needs the zone and its
			// first SubGroup chooses among all racks.
			name: "racks tie as the HyperNode of a SubGroup",
			build: func() (*rackTree, *uthelper.TestCommonStruct) {
				tree := newRackTree([]int{candidates}, 1, nodeResources)
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				var pods []*v1.Pod
				for group := 0; group < 2; group++ {
					for i := 0; i < 2; i++ {
						pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-group-%d-task-%d", searchTestJob, group, i), "", v1.PodPending,
							api.BuildResourceList("2", "1Gi"), searchTestJob, map[string]string{tieTestGroupLabel: fmt.Sprintf("%d", group)}, nil))
					}
				}
				return tree, &uthelper.TestCommonStruct{PodGroups: []*schedulingv1beta1.PodGroup{podGroup}, Pods: pods, Queues: queue}
			},
		},
		{
			// A job without a network topology chooses among the nodes.
			name: "nodes tie for a task",
			build: func() (*rackTree, *uthelper.TestCommonStruct) {
				tree := newRackTree([]int{1}, candidates, nodeResources)
				podGroup := util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupInqueue)
				pod := util.BuildPod(searchTestNamespace, searchTestJob+"-task-0", "", v1.PodPending, api.BuildResourceList("1", "1Gi"), searchTestJob, nil, nil)
				return tree, &uthelper.TestCommonStruct{PodGroups: []*schedulingv1beta1.PodGroup{podGroup}, Pods: []*v1.Pod{pod}, Queues: queue}
			},
		},
	}
	// Ranking the HyperNodes before trying them orders equally scored ones the
	// same way: at random, or by the tie key.
	configurations := []struct {
		name          string
		keys          []string
		deterministic bool
	}{
		{name: "deterministic=false"},
		{name: "deterministic=true", keys: []string{conf.EnableDeterministicTieBreakKey}, deterministic: true},
		{name: "deterministic=false/rankVerify=true", keys: []string{conf.EnableHyperNodeRankVerifyKey}},
		{
			name:          "deterministic=true/rankVerify=true",
			keys:          []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey},
			deterministic: true,
		},
	}
	for _, scenario := range scenarios {
		for _, configuration := range configurations {
			deterministic := configuration.deterministic
			t.Run(scenario.name+"/"+configuration.name, func(t *testing.T) {
				outcomes := sets.New[string]()
				for run := 0; run < runs; run++ {
					tree, test := scenario.build()
					test.Plugins = searchPluginBuilders(&searchCallbacks{})
					tree.applyTo(test)
					ssn := test.RegisterSession(searchTestTiers(), searchConfiguration(configuration.keys...))
					test.Run([]framework.Action{New()})
					job := ssn.Jobs[searchTestJobID()]
					require.Len(t, placedNodes(job), len(test.Pods), "run %d must place the job", run)
					outcomes.Insert(describePlacement(job))
					test.Close()
				}
				if deterministic {
					assert.Len(t, outcomes, 1)
				} else {
					assert.Greater(t, outcomes.Len(), 1)
				}
			})
		}
	}
}

// The tie key of a node contains the task, so tasks that tie on the same nodes
// do not all prefer the same node, whether they belong to one job or to several.
func TestAllocateTieBreakSpreadsTasks(t *testing.T) {
	const (
		tasks = 16
		nodes = 8
		// Tasks that choose evenly among 8 nodes use fewer than half of them
		// about once in 100000 sets of 16 tasks. A key that leaves out the task
		// uses one node.
		wantUsed = nodes / 2
	)
	// Every node has room for all tasks, so the nodes stay tied.
	nodeResources := api.BuildResourceList("32", "64Gi", api.ScalarResource{Name: "pods", Value: "110"})
	request := api.BuildResourceList("1", "1Gi")

	scenarios := []struct {
		name  string
		build func() (*rackTree, []*schedulingv1beta1.PodGroup, []*v1.Pod)
	}{
		{
			name: "jobs of one task each choose among tied nodes",
			build: func() (*rackTree, []*schedulingv1beta1.PodGroup, []*v1.Pod) {
				var podGroups []*schedulingv1beta1.PodGroup
				var pods []*v1.Pod
				for i := 0; i < tasks; i++ {
					name := fmt.Sprintf("%s-%d", searchTestJob, i)
					podGroups = append(podGroups, util.BuildPodGroup(name, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupInqueue))
					pods = append(pods, util.BuildPod(searchTestNamespace, name, "", v1.PodPending, request, name, nil, nil))
				}
				return newRackTree([]int{1}, nodes, nodeResources), podGroups, pods
			},
		},
		{
			name: "tasks of one job choose among tied nodes",
			build: func() (*rackTree, []*schedulingv1beta1.PodGroup, []*v1.Pod) {
				podGroup := util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, tasks, nil, schedulingv1beta1.PodGroupInqueue)
				var pods []*v1.Pod
				for i := 0; i < tasks; i++ {
					pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-task-%d", searchTestJob, i), "", v1.PodPending, request, searchTestJob, nil, nil))
				}
				return newRackTree([]int{1}, nodes, nodeResources), []*schedulingv1beta1.PodGroup{podGroup}, pods
			},
		},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			tree, podGroups, pods := scenario.build()
			test := uthelper.TestCommonStruct{
				Plugins:   searchPluginBuilders(&searchCallbacks{}),
				PodGroups: podGroups,
				Pods:      pods,
				Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
			}
			tree.applyTo(&test)
			ssn := test.RegisterSession(searchTestTiers(), tieBreakConfiguration(true))
			defer test.Close()

			test.Run([]framework.Action{New()})

			used := sets.New[string]()
			placed := 0
			for _, job := range ssn.Jobs {
				for _, node := range placedNodes(job) {
					used.Insert(node)
					placed++
				}
			}
			require.Equal(t, tasks, placed, "every task must be placed")
			assert.GreaterOrEqual(t, used.Len(), wantUsed)
		})
	}
}

// newTieTestCache returns a scheduler cache that survives the sessions of a test.
func newTieTestCache(tb testing.TB, tree *rackTree, podGroups []*schedulingv1beta1.PodGroup, pods []*v1.Pod) *cache.SchedulerCache {
	tb.Helper()
	sc := cache.NewCustomMockSchedulerCache("volcano", nil, nil, &util.FakeStatusUpdater{}, nil, &record.FakeRecorder{})
	sc.BindFlowChannel = make(chan *cache.BindContext, len(pods))
	sc.AddQueueV1beta1(util.BuildQueue(searchTestQueue, 1, nil))
	for _, node := range tree.nodes {
		require.NoError(tb, sc.AddOrUpdateNode(node))
	}
	ready := &atomic.Bool{}
	ready.Store(true)
	sc.HyperNodesInfo = api.NewHyperNodesInfoWithCache(tree.hyperNodes, tree.byTier, tree.realNodes, ready)
	for _, podGroup := range podGroups {
		sc.AddPodGroupV1beta1(podGroup)
	}
	for _, pod := range pods {
		sc.AddPod(pod)
	}
	uthelper.RegisterPlugins(searchPluginBuilders(&searchCallbacks{}))
	return sc
}

// A job whose first choice among tied candidates leaves no room for the rest
// of the job stays pending in that cycle. The round in the tie key makes the
// following cycles try the tied candidates in another order, so the job is
// scheduled after a few cycles, as it is with random choices.
func TestAllocateTieBreakAdvancesRounds(t *testing.T) {
	const (
		// Each job name gets its own tie keys. With 16 names, some job prefers
		// the candidate that leads nowhere in its first cycle.
		jobs = 16
		// A job is scheduled in the first cycle whose tie key prefers the other
		// of two candidates. No job should need more than a dozen cycles.
		maxCycles = 12
	)
	nodeResources := api.BuildResourceList("4", "8Gi", api.ScalarResource{Name: "pods", Value: "10"})
	pinToFirstNode := func(tree *rackTree) map[string]string {
		selector := map[string]string{tieTestPinLabel: "true"}
		tree.nodes[0].Labels = selector
		return selector
	}

	scenarios := []struct {
		name  string
		build func(job string) (*rackTree, []*schedulingv1beta1.PodGroup, []*v1.Pod)
	}{
		{
			// Both racks have 2 CPUs left. The first SubGroup fits either rack;
			// the second one is pinned to the first rack and needs all of it.
			name: "the first SubGroup chooses between two racks",
			build: func(job string) (*rackTree, []*schedulingv1beta1.PodGroup, []*v1.Pod) {
				tree := newRackTree([]int{2}, 1, nodeResources)
				pinned := pinToFirstNode(tree)
				policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 1, 2)
				podGroup := util.BuildPodGroup(job, searchTestNamespace, searchTestQueue, 2, nil, schedulingv1beta1.PodGroupInqueue)
				podGroup.Spec.SubGroupPolicy = []schedulingv1beta1.SubGroupPolicySpec{policy}
				request := api.BuildResourceList("2", "1Gi")
				pods := []*v1.Pod{
					util.BuildPod(searchTestNamespace, job+"-free", "", v1.PodPending, request, job, map[string]string{tieTestGroupLabel: "0"}, nil),
					util.BuildPod(searchTestNamespace, job+"-pinned", "", v1.PodPending, request, job, map[string]string{tieTestGroupLabel: "1"}, pinned),
				}
				pods = append(pods, searchTestOccupants(0, 0, []int{2})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{2})...)
				return tree, []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()}, pods
			},
		},
		{
			// The small task fits either node; the large task is pinned to the
			// first node and needs all of it. The small task is handled first.
			name: "the first task chooses between two nodes",
			build: func(job string) (*rackTree, []*schedulingv1beta1.PodGroup, []*v1.Pod) {
				tree := newRackTree([]int{1}, 2, nodeResources)
				pinned := pinToFirstNode(tree)
				podGroup := util.BuildPodGroupWithNetWorkTopologies(job, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier)
				pods := []*v1.Pod{
					util.BuildPod(searchTestNamespace, job+"-a-small", "", v1.PodPending, api.BuildResourceList("2", "1Gi"), job,
						map[string]string{searchTestRoleLabel: "small"}, nil),
					util.BuildPod(searchTestNamespace, job+"-b-large", "", v1.PodPending, api.BuildResourceList("4", "1Gi"), job,
						map[string]string{searchTestRoleLabel: "large"}, pinned),
				}
				return tree, []*schedulingv1beta1.PodGroup{podGroup}, pods
			},
		},
	}
	for _, scenario := range scenarios {
		t.Run(scenario.name, func(t *testing.T) {
			slowest := 0
			for i := 0; i < jobs; i++ {
				job := fmt.Sprintf("%s-%d", searchTestJob, i)
				tree, podGroups, pods := scenario.build(job)
				sc := newTieTestCache(t, tree, podGroups, pods)
				// One action serves every cycle, as in the scheduler.
				action := New()
				scheduledIn := 0
				for cycle := 1; cycle <= maxCycles && scheduledIn == 0; cycle++ {
					ssn := framework.OpenSession(sc, searchTestTiers(), tieBreakConfiguration(true))
					action.Execute(ssn)
					switch placed := len(placedNodes(ssn.Jobs[api.JobID(searchTestNamespace+"/"+job)])); placed {
					case 2:
						scheduledIn = cycle
					case 0:
					default:
						t.Errorf("job %s: %d of 2 tasks placed in cycle %d", job, placed, cycle)
					}
					framework.CloseSession(ssn)
				}
				cache.ShutdownMockSchedulerCache(sc)
				assert.NotZero(t, scheduledIn, "job %s must be scheduled within %d cycles", job, maxCycles)
				slowest = max(slowest, scheduledIn)
			}
			assert.Greater(t, slowest, 1, "some job must depend on a later round, or the scenario does not exercise rounds")
		})
	}
}

// The tie rounds follow the jobs and the option: a job that is gone is
// forgotten, and turning the option off drops all rounds.
func TestAllocateTieRoundsLifecycle(t *testing.T) {
	const jobID = api.JobID(searchTestNamespace + "/" + searchTestJob)
	// The job requests more than the node offers, so it stays pending and is
	// tried in every cycle.
	tree := newRackTree([]int{1}, 1, api.BuildResourceList("4", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	podGroup := util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupInqueue)
	pod := util.BuildPod(searchTestNamespace, searchTestJob+"-task-0", "", v1.PodPending, api.BuildResourceList("8", "1Gi"), searchTestJob, nil, nil)
	sc := newTieTestCache(t, tree, []*schedulingv1beta1.PodGroup{podGroup}, []*v1.Pod{pod})
	t.Cleanup(func() { cache.ShutdownMockSchedulerCache(sc) })
	action := New()
	runCycle := func(deterministic bool) {
		ssn := framework.OpenSession(sc, searchTestTiers(), tieBreakConfiguration(deterministic))
		defer framework.CloseSession(ssn)
		action.Execute(ssn)
	}

	steps := []struct {
		name string
		// before changes the cluster before the cycle runs.
		before        func()
		deterministic bool
		wantTracked   bool
		wantRound     uint32
	}{
		{name: "the first cycle tries the job in round zero", deterministic: true, wantTracked: true, wantRound: 0},
		{name: "the next cycle advances the round", deterministic: true, wantTracked: true, wantRound: 1},
		{name: "turning the option off drops the rounds", deterministic: false, wantTracked: false},
		{name: "turning the option on again starts at round zero", deterministic: true, wantTracked: true, wantRound: 0},
		{
			name: "a job that is gone is forgotten",
			before: func() {
				sc.DeletePod(pod)
				sc.DeletePodGroupV1beta1(podGroup)
			},
			deterministic: true,
			wantTracked:   false,
		},
	}
	for _, step := range steps {
		// The steps build on each other, so a failed step ends the test.
		ok := t.Run(step.name, func(t *testing.T) {
			if step.before != nil {
				step.before()
			}
			runCycle(step.deterministic)
			_, tracked := action.tieRounds[jobID]
			require.Equal(t, step.wantTracked, tracked)
			assert.Equal(t, step.wantRound, action.tieRounds.of(jobID))
		})
		if !ok {
			break
		}
	}
}
