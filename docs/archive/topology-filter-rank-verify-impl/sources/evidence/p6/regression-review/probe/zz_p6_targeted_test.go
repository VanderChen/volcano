package allocate

// Targeted probes and minimal reproductions of the P6 behaviour and
// regression review. They run on P6 only: the reproductions use the helpers of
// the repository at that commit. Set P6_TARGETED=1.

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func p6Targeted(t *testing.T) {
	t.Helper()
	if os.Getenv("P6_TARGETED") == "" {
		t.Skip("set P6_TARGETED=1")
	}
}

// The values of the new argument, alone and with the argument it needs, on one
// action over consecutive sessions, as the scheduler runs it.
func TestP6Options(t *testing.T) {
	p6Targeted(t)
	const ignored = conf.EnableSubGroupJobRankVerifyKey + " of action allocate is ignored"
	rank, subGroup := conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey
	sequences := []struct {
		name  string
		steps []map[string]interface{}
		// wantOn and wantWarned are, per step, whether the option is on and
		// whether the action warned.
		wantOn     []bool
		wantWarned []bool
	}{
		{
			name:       "boolean values",
			steps:      []map[string]interface{}{{rank: true, subGroup: true}, {rank: true, subGroup: false}, {rank: true}, {}},
			wantOn:     []bool{true, false, false, false},
			wantWarned: []bool{false, false, false, false},
		},
		{
			name:       "strings that parse as booleans",
			steps:      []map[string]interface{}{{rank: "true", subGroup: "true"}, {rank: true, subGroup: "false"}},
			wantOn:     []bool{true, false},
			wantWarned: []bool{false, false},
		},
		{
			name:       "values that are not booleans are off",
			steps:      []map[string]interface{}{{rank: true, subGroup: "yes"}, {rank: true, subGroup: 1}, {rank: true, subGroup: nil}},
			wantOn:     []bool{false, false, false},
			wantWarned: []bool{false, false, false},
		},
		{
			name:       "alone it is ignored and reported in the first of consecutive sessions",
			steps:      []map[string]interface{}{{subGroup: true}, {subGroup: true}, {subGroup: true}},
			wantOn:     []bool{false, false, false},
			wantWarned: []bool{true, false, false},
		},
		{
			name:       "it is reported again after the combination went away",
			steps:      []map[string]interface{}{{subGroup: true}, {rank: true, subGroup: true}, {subGroup: true}, {}, {subGroup: true}},
			wantOn:     []bool{false, true, false, false, false},
			wantWarned: []bool{true, false, true, false, true},
		},
		{
			name:       "a value of the other argument that is not a boolean counts as off",
			steps:      []map[string]interface{}{{rank: "yes", subGroup: true}, {rank: false, subGroup: true}},
			wantOn:     []bool{false, false},
			wantWarned: []bool{true, false},
		},
		{
			name:       "the other search options do not stand in for the rank of HyperNodes",
			steps:      []map[string]interface{}{{conf.EnableHyperNodeFitBoundKey: true, conf.EnableDeterministicTieBreakKey: true, subGroup: true}},
			wantOn:     []bool{false},
			wantWarned: []bool{true},
		},
	}
	logs := &collectedLogs{}
	klog.LogToStderr(false)
	klog.SetOutput(logs)
	defer func() {
		klog.LogToStderr(true)
		klog.SetOutput(nil)
	}()
	for _, sequence := range sequences {
		t.Run(sequence.name, func(t *testing.T) {
			action := New()
			var on, warned []bool
			for _, arguments := range sequence.steps {
				test := uthelper.TestCommonStruct{Name: sequence.name}
				test.RegisterSession(nil, []conf.Configuration{{Name: action.Name(), Arguments: arguments}})
				logs.take()
				test.Run([]framework.Action{action})
				on = append(on, action.options.subGroupJobRank)
				warned = append(warned, strings.Contains(logs.take(), ignored))
				test.Close()
			}
			assert.Equal(t, sequence.wantOn, on)
			assert.Equal(t, sequence.wantWarned, warned)
		})
	}
}

// p6ReproTerminating returns a pod that uses the CPUs of the node until it has gone.
func p6ReproTerminating(node string, cpu int) *v1.Pod {
	pod := util.BuildPod(searchTestNamespace, "terminating", node, v1.PodRunning,
		api.BuildResourceList(fmt.Sprintf("%d", cpu), fmt.Sprintf("%dGi", cpu)), searchTestOccupantJob, nil, nil)
	pod.DeletionTimestamp = ptr.To(metav1.Now())
	return pod
}

// p6ReproBound counts the tasks of the job that are bound, and those that are
// held or wait for resources that are being released.
func p6ReproBound(job *api.JobInfo) (bound, waiting int) {
	return len(job.TaskStatusIndex[api.Binding]), len(job.TaskStatusIndex[api.Allocated]) + len(job.TaskStatusIndex[api.Pipelined])
}

// S1: a job that is bound at once without the argument waits for a pod that
// is terminating with it.
//
// One zone of two racks of two nodes with 8 CPUs. The job has two SubGroups of
// one pod of 4 CPUs and fits a rack, so the racks are its candidates.
//   - rack 0: 4 CPUs are in use on node 0, and a terminating pod holds all of
//     node 1. One SubGroup fits now, the other one only once that pod is gone.
//   - rack 1: 4 CPUs are in use on node 0. Both SubGroups fit now.
//
// Trying all: in rack 0 the second SubGroup would bring the rack above its
// capacity, counting the terminating pod, and scores 0; the job scores 100 +
// 0 there and 50 + 75 in rack 1, so it is bound in rack 1. Ranking: each
// SubGroup alone brings rack 0 to 16/16 and rack 1 to 8/16, so rack 0 ranks
// first, the job can wait there, and that trial is kept.
func TestP6ReproWaitsWhereItWasBound(t *testing.T) {
	p6Targeted(t)
	tests := []struct {
		name        string
		keys        []string
		wantBound   int
		wantWaiting int
		wantRack    string
	}{
		{name: "no argument", wantBound: 2, wantRack: rackTreeRack(0, 1)},
		{name: "ranking for the SubGroups", keys: []string{conf.EnableHyperNodeRankVerifyKey}, wantBound: 2, wantRack: rackTreeRack(0, 1)},
		{
			name:        "ranking for the job",
			keys:        []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey},
			wantWaiting: 2,
			wantRack:    rackTreeRack(0, 0),
		},
		{
			name:        "ranking for the job, with the fit bound and the tie-break",
			keys:        []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey, conf.EnableHyperNodeFitBoundKey, conf.EnableDeterministicTieBreakKey},
			wantWaiting: 2,
			wantRack:    rackTreeRack(0, 0),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("4", "4Gi"))
			pods = append(pods, searchTestOccupants(0, 0, []int{4})...)
			pods = append(pods, p6ReproTerminating(rackTreeNode(0, 0, 1), 8))
			pods = append(pods, searchTestOccupants(0, 1, []int{4})...)
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}

			ssn := fixture.execute(t, &searchCallbacks{}, tt.keys...)

			job := ssn.Jobs[searchTestJobID()]
			bound, waiting := p6ReproBound(job)
			assert.Equal(t, tt.wantBound, bound, "tasks bound")
			assert.Equal(t, tt.wantWaiting, waiting, "tasks held or waiting")
			for _, task := range job.Tasks {
				assert.Equal(t, tt.wantRack, tree.rackOfNode[task.NodeName], "rack of %s", task.Name)
			}
			t.Logf("ready=%t pipelined=%t: %s", ssn.JobReady(job), ssn.JobPipelined(job), job.FitError())
		})
	}
}

// S2 (caveat 1 of the implementer): a job that needs two of its four SubGroups
// runs with all four without the argument and with two with it. The zones are
// those of TestAllocateForJobSubGroupScores: the tight zone has room for two
// SubGroups, the loose zone for four.
func TestP6ReproSurplusSubGroups(t *testing.T) {
	p6Targeted(t)
	tightZone := [][]int{{5, 5}, {5, 5}}
	looseZone := [][]int{{6, 6}, {6, 6}, {5, 4}, {5, 4}}
	tests := []struct {
		name      string
		keys      []string
		wantBound int
		wantZone  string
	}{
		{name: "no argument", wantBound: 8, wantZone: rackTreeZone(1)},
		{name: "ranking for the SubGroups", keys: []string{conf.EnableHyperNodeRankVerifyKey}, wantBound: 8, wantZone: rackTreeZone(1)},
		{
			name:      "ranking for the job",
			keys:      []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey},
			wantBound: 4,
			wantZone:  rackTreeZone(0),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var occupants []*v1.Pod
			for zone, racks := range [][][]int{tightZone, looseZone} {
				for rack, usedCPU := range racks {
					occupants = append(occupants, searchTestOccupants(zone, rack, usedCPU)...)
				}
			}
			tree := newRackTree([]int{2, 4}, 2, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, 2, 2)
			podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
			_, pods := searchTestSubGroupJob(4, 2, api.BuildResourceList("2", "2Gi"))
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: append(pods, occupants...)}

			ssn := fixture.execute(t, &searchCallbacks{}, tt.keys...)

			placed := placedNodes(ssn.Jobs[searchTestJobID()])
			assert.Len(t, placed, tt.wantBound)
			for task, node := range placed {
				assert.Equal(t, tt.wantZone, tree.zoneOfNode(node), "zone of %s", task)
			}
		})
	}
}

// S3: the job that is searched next loses its place. The zones are those of
// TestAllocateForJobSubGroupScores, except that the emptier racks of the loose
// zone have 2 and 5 CPUs left on their nodes instead of 3 and 4. The first job
// (two SubGroups of two pods of 2 CPUs) is placed in the loose zone when all
// zones are tried and in the tight zone when the zones are ranked. The second
// job, a gang of two pods of 3 CPUs that must share a rack, fits the racks of
// the tight zone only, and only while the first job is not there.
func TestP6ReproLaterJob(t *testing.T) {
	p6Targeted(t)
	const second = "second"
	tightZone := [][]int{{5, 5}, {5, 5}}
	looseZone := [][]int{{6, 6}, {6, 6}, {6, 3}, {6, 3}}
	tests := []struct {
		name            string
		keys            []string
		wantFirstZone   string
		wantSecondBound int
	}{
		{name: "ranking for the SubGroups", keys: []string{conf.EnableHyperNodeRankVerifyKey}, wantFirstZone: rackTreeZone(1), wantSecondBound: 2},
		{
			name:            "ranking for the job",
			keys:            []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey},
			wantFirstZone:   rackTreeZone(0),
			wantSecondBound: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var occupants []*v1.Pod
			for zone, racks := range [][][]int{tightZone, looseZone} {
				for rack, usedCPU := range racks {
					occupants = append(occupants, searchTestOccupants(zone, rack, usedCPU)...)
				}
			}
			tree := newRackTree([]int{2, 4}, 2, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestSubGroupJob(2, 2, api.BuildResourceList("2", "2Gi"))
			secondGroup := util.BuildPodGroupWithNetWorkTopologies(second, searchTestNamespace, "", searchTestQueue, 2, nil,
				schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier)
			for i := 0; i < 2; i++ {
				pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-task-%d", second, i), "", v1.PodPending,
					api.BuildResourceList("3", "3Gi"), second, map[string]string{searchTestRoleLabel: "worker"}, nil))
			}
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup, secondGroup}, pods: append(pods, occupants...)}

			ssn := fixture.execute(t, &searchCallbacks{}, tt.keys...)

			first := placedNodes(ssn.Jobs[searchTestJobID()])
			require.Len(t, first, 4)
			for task, node := range first {
				assert.Equal(t, tt.wantFirstZone, tree.zoneOfNode(node), "zone of %s", task)
			}
			assert.Len(t, placedNodes(ssn.Jobs[api.JobID(searchTestNamespace+"/"+second)]), tt.wantSecondBound)
		})
	}
}

// What a plugin that scores HyperNodes sees: the calls that score, and the
// allocations and releases between them, for a job of three SubGroups of two
// pods with two feasible zones (the scenario "zones" of the Kind verification).
func TestP6ScoreCalls(t *testing.T) {
	p6Targeted(t)
	scenario := p6KindScenarios()[0]
	for _, keys := range [][]string{nil, {p6KeyRank}, {p6KeyRank, p6KeySGJob}} {
		t.Run(fmt.Sprintf("%v", keys), func(t *testing.T) {
			calls := &p6Calls{}
			session := scenario.fixture(calls).run(p6Keys(keys...))
			defer session.close()
			beforeFirstAllocation, single, several := 0, 0, 0
			allocated := false
			var sequence []string
			for _, line := range calls.orderLog {
				switch {
				case strings.HasPrefix(line, "score "):
					if !allocated {
						beforeFirstAllocation++
					}
					if strings.Contains(line, " zone-0-rack") && strings.Count(line, "zone-") == 1 || strings.HasSuffix(line, "[zone-0]") || strings.HasSuffix(line, "[zone-1]") {
						single++
					} else {
						several++
					}
					sequence = append(sequence, strings.TrimPrefix(strings.ReplaceAll(line, "ns/job/worker-", ""), "score "))
				case strings.HasPrefix(line, "allocate "):
					allocated = true
					if len(sequence) == 0 || sequence[len(sequence)-1] != "+" {
						sequence = append(sequence, "+")
					}
				default:
					if len(sequence) == 0 || sequence[len(sequence)-1] != "-" {
						sequence = append(sequence, "-")
					}
				}
			}
			t.Logf("%s; scoring calls before the first allocation: %d; calls about one HyperNode: %d, about several: %d",
				calls.summary(), beforeFirstAllocation, single, several)
			t.Logf("sequence (+ allocations, - releases): %s", strings.Join(sequence, " | "))
		})
	}
}

// A tier that cannot be ranked for the job is searched by trying all: the
// scenario "differs" of the Kind verification, with a plugin that fails to
// score the tight zone, or scores it negative infinity or not a number.
func TestP6UnrankableTier(t *testing.T) {
	p6Targeted(t)
	var differs p6KindScenario
	for _, scenario := range p6KindScenarios() {
		if scenario.name == "differs" {
			differs = scenario
		}
	}
	tests := []struct {
		name     string
		calls    func() *p6Calls
		wantZone map[bool]string
	}{
		{name: "every zone can be scored", calls: func() *p6Calls { return &p6Calls{} }, wantZone: map[bool]string{false: p6Zone(1), true: p6Zone(0)}},
		{
			name:     "a plugin fails to score the tight zone",
			calls:    func() *p6Calls { return &p6Calls{failing: sets.New(p6Zone(0))} },
			wantZone: map[bool]string{false: p6Zone(1), true: p6Zone(1)},
		},
		{
			name:     "a plugin scores the tight zone negative infinity",
			calls:    func() *p6Calls { return &p6Calls{scores: map[string]float64{p6Zone(0): math.Inf(-1)}} },
			wantZone: map[bool]string{false: p6Zone(1), true: p6Zone(1)},
		},
		{
			name:     "a plugin scores the tight zone not a number",
			calls:    func() *p6Calls { return &p6Calls{scores: map[string]float64{p6Zone(0): math.NaN()}} },
			wantZone: map[bool]string{false: p6Zone(1), true: p6Zone(1)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summaries := map[bool]string{}
			for _, ranked := range []bool{false, true} {
				keys := []string{p6KeyRank}
				if ranked {
					keys = append(keys, p6KeySGJob)
				}
				calls := tt.calls()
				fixture := differs.fixture(calls)
				session := fixture.run(p6Keys(keys...))
				zones, _, placed, _ := p6Domains(fixture.tree, session.jobs[p6JobID(p6Job)])
				session.close()
				assert.Equal(t, 4, placed, "ranked=%t", ranked)
				assert.Equal(t, []string{tt.wantZone[ranked]}, zones, "ranked=%t", ranked)
				summaries[ranked] = calls.summary()
			}
			t.Logf("without the argument: %s; with it: %s", summaries[false], summaries[true])
		})
	}
}
