// Review-only probes. Use the production planner with a supplied victim set.
// Pass its pins manually to a fresh Session, without simulating the informer.
package allocate

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	sv "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/actions/utils"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestAllocatePlanAfterLimitChange(t *testing.T) {
	rack := rackTreeRack(0, 1)
	makeTree := func() *rackTree {
		tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
		for _, n := range tree.nodes {
			group := "other"
			if tree.rackOfNode[n.Name] == rack {
				group = "team"
			}
			n.Labels = map[string]string{sv.NodeGroupNameKey: group}
		}
		return tree
	}
	queue := func(limit int) *sv.Queue {
		q := util.BuildQueue(searchTestQueue, 1, nil)
		q.Spec.Affinity = &sv.Affinity{NodeGroupAffinity: &sv.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{"team"}}}
		q.Annotations = map[string]string{sv.NodeGroupResourceLimitsAnnotationKey: fmt.Sprintf(`{"team":{"cpu":"%d"}}`, limit)}
		return q
	}
	nominations := map[string]string{}
	pin := ""
	for _, limit := range []int{8, 12} {
		pass := t.Run(fmt.Sprintf("planLimit%d", limit), func(t *testing.T) {
			pg, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
			_, ssn := openComparison(t, makeTree(), []*sv.PodGroup{pg}, append(pods, searchTestOccupants(0, 1, []int{6, 6})...), queue(limit), nil)
			job := ssn.Jobs[searchTestJobID()]
			var victims []*api.TaskInfo
			for _, v := range ssn.Jobs[api.JobID(searchTestNamespace+"/"+searchTestOccupantJob)].Tasks {
				victims = append(victims, v)
			}
			require.Len(t, victims, 2)
			plan, pins, ok := utils.BuildNominationPlanInDomain(ssn, ssn.Queues[job.Queue], job, ssn.HyperNodes[rack], victims, utils.ReasonGangPreempt, false)
			t.Logf("limit=%d plannerOK=%v pins=%v", limit, ok, pins)
			if limit == 8 {
				return
			}
			require.True(t, ok)
			st := framework.NewStatement(ssn)
			require.NoError(t, st.RecoverOperations(plan))
			defer st.Discard()
			utils.ApplySubJobNominations(ssn, job, pins)
			pin = job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode
			require.Equal(t, rack, pin)
			for _, v := range job.TaskStatusIndex[api.Pipelined] {
				nominations[v.Name] = v.NodeName
			}
			require.Len(t, nominations, 2)
			t.Logf("pipeline=%v", nominations)
		})
		if !pass {
			return
		}
	}
	for _, keys := range [][]string{nil, {reviewQueue}, reviewAll} {
		if os.Getenv("REVIEW_BASE") == "1" && len(keys) > 0 {
			continue
		}
		t.Run(fmt.Sprintf("consume-%d", len(keys)), func(t *testing.T) {
			pg, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
			for _, p := range pods {
				p.Status.NominatedNodeName = nominations[p.Name]
				require.NotEmpty(t, p.Status.NominatedNodeName)
			}
			test, ssn := openComparison(t, makeTree(), []*sv.PodGroup{pg}, pods, queue(8), keys)
			job := ssn.Jobs[searchTestJobID()]
			job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode = pin
			test.Run([]framework.Action{New()})
			used := 0.0
			for _, n := range ssn.RealNodesList[rack] {
				used += n.Used.MilliCPU
			}
			t.Logf("limit reduced 12 to 8, used=%vm, assigned=%v", used, placedNodes(job))
			require.LessOrEqual(t, used, 8000.0)
		})
	}
}

// Inject a failure only when the second task is allocated a second time.
// Account for every provisional allocation, including the successful prefix.
func TestAllocateFailedReplayOccupancy(t *testing.T) {
	for _, keys := range [][]string{nil, {reviewRank}} {
		if os.Getenv("REVIEW_BASE") == "1" && len(keys) > 0 {
			continue
		}
		t.Run(fmt.Sprintf("rank=%v", len(keys) > 0), func(t *testing.T) {
			tree := newRackTree([]int{1}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			pg, pods := searchTestRackJob(2, api.BuildResourceList("2", "1Gi"))
			test, ssn := openComparison(t, tree, []*sv.PodGroup{pg}, pods, nil, keys)
			job := ssn.Jobs[searchTestJobID()]
			calls, rollback := 0, 0
			ssn.AddEventHandler(&framework.EventHandler{
				AllocateFunc: func(e *framework.Event) {
					calls++
					if calls == 4 {
						e.Err = errors.New("review: last replay callback failed")
					}
				},
				DeallocateFunc: func(e *framework.Event) { rollback++ },
			})
			test.Run([]framework.Action{New()})
			used := ssn.Nodes[rackTreeNode(0, 0, 0)].Used.MilliCPU
			t.Logf("allocate=%d deallocate=%d used=%vm allocated=%d binding=%d pending=%d", calls, rollback, used, len(job.TaskStatusIndex[api.Allocated]), len(job.TaskStatusIndex[api.Binding]), len(job.TaskStatusIndex[api.Pending]))
			if len(keys) > 0 {
				require.Equal(t, 2, calls)
				require.Len(t, placedNodes(job), 2)
				return
			}
			require.Equal(t, 4, calls)
			require.Zero(t, used, "an aborted statement must leave no provisional allocation")
		})
	}
}
