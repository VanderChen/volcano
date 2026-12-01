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

// Experiment E1 of the final stack review (finding S1). A scratch file: it
// samples random ties and is not to be committed. It is copied into
// pkg/scheduler/actions/allocate of a scratch worktree and run with
//
//	E1_SESSIONS=400 go test -count=1 -run 'TestE1WaitingJobTriedAgain/<configuration>$' -v ./pkg/scheduler/actions/allocate/
//
// one configuration per test process.

import (
	"os"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// e1Fixture: two zones of two racks of one node with 4 CPUs; a pod that is
// terminating holds every node, so the job can only wait. The first rack of
// either zone is of pool a. The job must fit a zone and has two SubGroups of
// one pod of 4 CPUs that must each fit a rack: x may use any node and is
// handled first, y selects pool a. In a zone x draws one of two tied racks:
// with the second rack the job waits, with the first rack y is blocked.
func e1Fixture() searchFixture {
	tree := newRackTree([]int{2, 2}, 1, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	var pods []*v1.Pod
	for zone := 0; zone < 2; zone++ {
		tree.labelRack(zone, 0, map[string]string{retryTestPoolLabel: "a"})
		for rack := 0; rack < 2; rack++ {
			pods = append(pods, searchTestTerminating(rackTreeNode(zone, rack, 0), 4))
		}
	}
	podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
		schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier,
		[]schedulingv1beta1.SubGroupPolicySpec{retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)})
	pods = append(pods, retryTestPod("x", retryTestWorkers, 0, "4", ""), retryTestPod("y", retryTestWorkers, 1, "4", "a"))
	fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
	return fixture.withMinResources(8, 2)
}

func TestE1WaitingJobTriedAgain(t *testing.T) {
	sessions := 400
	if value := os.Getenv("E1_SESSIONS"); value != "" {
		parsed, err := strconv.Atoi(value)
		require.NoError(t, err)
		sessions = parsed
	}
	configurations := []struct {
		name string
		keys []string
	}{
		{name: "no-argument"},
		{name: "rankVerify", keys: []string{conf.EnableHyperNodeRankVerifyKey}},
		{name: "rankVerify+subGroupJobRank", keys: []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}},
	}
	for _, configuration := range configurations {
		t.Run(configuration.name, func(t *testing.T) {
			waiting, unplaced, other := 0, 0, 0
			byZone := map[string]int{}
			for session := 0; session < sessions; session++ {
				fixture := e1Fixture()
				callbacks := &searchCallbacks{}
				ssn, test := fixture.open(callbacks, configuration.keys...)
				action := New()
				test.Run([]framework.Action{action})

				job := ssn.Jobs[searchTestJobID()]
				require.Len(t, job.Tasks, 2)
				pipelined := job.TaskStatusIndex[api.Pipelined]
				counts := callbacks.counts()
				// Whatever the outcome: the events of the plugins add up to the tasks that are placed.
				assert.Equal(t, int64(len(pipelined)), counts.allocates-counts.deallocates, "session %d: allocates - deallocates", session)
				switch {
				case len(pipelined) == 2:
					waiting++
					zones := sets.New[string]()
					placed := sets.New[api.SubJobID]()
					for _, task := range pipelined {
						zones.Insert(fixture.tree.zoneOfNode(task.NodeName))
						placed.Insert(job.TaskToSubJob[task.UID])
					}
					require.Len(t, zones, 1, "session %d: the job waits inside one zone", session)
					zone := sets.List(zones)[0]
					byZone[zone]++
					// The second point of S1: what the Recorder holds for the selected zone
					// names exactly the SubGroups that are placed.
					assert.Equal(t, zone, action.recorder.jobDecisions[job.UID], "session %d: decision of the job", session)
					assert.Equal(t, placed, sets.KeySet(action.recorder.subJobDecisions[job.UID][zone]), "session %d: decisions of the subJobs", session)
				case len(pipelined) == 0 && len(job.TaskStatusIndex[api.Pending]) == 2:
					unplaced++
				default:
					other++
				}
				test.Close()
			}
			t.Logf("E1 %s: sessions=%d waiting=%d unplaced=%d other=%d byZone=%v", configuration.name, sessions, waiting, unplaced, other, byZone)
			assert.Zero(t, other)
		})
	}
}
