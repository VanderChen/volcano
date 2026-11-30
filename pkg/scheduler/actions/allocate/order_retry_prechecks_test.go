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
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	fwk "k8s.io/kube-scheduler/framework"

	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/metrics"
	"volcano.sh/volcano/pkg/scheduler/plugins/util/resourcefit"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
)

// countFixture returns a job of three SubGroups of two pods of 2 CPUs that
// need a rack each, and needs all of them. One zone has racks of one node with
// 4 CPUs, of which the given numbers are in use: with two empty racks and two
// racks with 2 CPUs free, the zone has the 12 CPUs the job requests, and two
// racks with room for a SubGroup, so that the job fits in no order.
func countFixture(used ...int) searchFixture {
	tree, occupants := retryTestTree("4", used, nil)
	var pods []*v1.Pod
	for group := 0; group < 3; group++ {
		for i := 0; i < 2; i++ {
			pods = append(pods, retryTestPod(fmt.Sprintf("p-%d-%d", group, i), retryTestWorkers, group, "2", ""))
		}
	}
	return retryTestFixture(tree, retryTestJob(6, retryTestPolicy(retryTestWorkers, searchTestRackTier, 2, 3)), pods, occupants)
}

// retryTestDevice is a resource that no node of the retry tests has.
const retryTestDevice = "example.com/device"

// deviceFixture returns a job of two SubGroups of one pod of 1 CPU that needs
// a rack, in a zone of two empty racks. The pod of the second SubGroup requests
// a device as well, which no node has: the search places the first SubGroup and
// has the second one blocked, in both racks, the zone and the cluster.
func deviceFixture() searchFixture {
	tree, _ := retryTestTree("4", []int{0, 0}, nil)
	withDevice := retryTestPod("y", retryTestWorkers, 1, "1", "")
	withDevice.Spec.Containers[0].Resources.Requests = api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: retryTestDevice, Value: "1"})
	return retryTestFixture(tree, retryTestJob(2, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)),
		[]*v1.Pod{retryTestPod("x", retryTestWorkers, 0, "1", ""), withDevice})
}

// shortZoneFixture returns a job of three SubGroups of one pod that needs a
// rack, and needs all of them: y and z request 1 CPU, x requests 3 CPUs and
// selects the nodes of the first rack, which is full. The second rack has 4
// CPUs free. They are handled in the order y, x, z: the search places y and z
// in the second rack, and x, which the rack has room for when it is tried, is
// rejected by its node. The zone has not the 5 CPUs of the job.
func shortZoneFixture() searchFixture {
	tree, occupants := retryTestTree("4", []int{4, 0}, map[int]string{0: "a"})
	return retryTestFixture(tree, retryTestJob(3, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 3)), []*v1.Pod{
		retryTestPod("y", retryTestWorkers, 0, "1", ""), retryTestPod("x", retryTestWorkers, 1, "3", "a"),
		retryTestPod("z", retryTestWorkers, 2, "1", ""),
	}, occupants)
}

// A candidate HyperNode is not tried again when the free resources of its
// nodes tell that no order places the job in it, or when a candidate before it
// has the same usable nodes. The rows are jobs that need every pod and fit
// nowhere: they tell, for every candidate in which the search had a SubGroup
// blocked, why it is not tried again. The table of TestAllocateOrderRetry has
// the candidates that pass, and a job that is ready without one of its
// SubGroups, of which every candidate is tried.
func TestAllocateOrderRetryPrechecks(t *testing.T) {
	const (
		sameNodes     = metrics.SubJobOrderRetrySameNodes
		capacityShort = metrics.SubJobOrderRetryCapacity
		countShort    = metrics.SubJobOrderRetryCount
		cluster       = framework.ClusterTopHyperNode
	)
	rack := func(i int) string { return rackTreeRack(0, i) }
	zone := rackTreeZone(0)
	tests := []struct {
		name     string
		fixture  func() searchFixture
		wantEnds map[string]orderRetryEnd
	}{
		{
			// A rack with 4 CPUs free has not the 12 CPUs of the job. The
			// zone has them, and room for two SubGroups of the three. The
			// cluster has the nodes of the zone.
			name:    "a zone with the resources of the job and too few racks with room for a SubGroup",
			fixture: func() searchFixture { return countFixture(0, 0, 2, 2) },
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {0, countShort}, cluster: {0, sameNodes},
			},
		},
		{
			// A third rack is empty as well, and a plugin keeps the job off
			// its node: the nodes the job can use have the 12 CPUs, in two
			// racks with room for a SubGroup.
			name:    "the same zone with a third rack that has the room and that the job is kept off",
			fixture: func() searchFixture { return countFixture(0, 0, 0, 2, 2).withNodeRule(rackTreeNode(0, 2, 0)) },
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {0, countShort}, cluster: {0, sameNodes},
			},
		},
		{
			name:    "a zone without the CPUs of the job",
			fixture: shortZoneFixture,
			wantEnds: map[string]orderRetryEnd{
				rack(1): {0, capacityShort}, zone: {0, capacityShort}, cluster: {0, sameNodes},
			},
		},
		{
			// The job needs its three pods. The first SubGroup has two pods
			// of 2 CPUs and is placed with one, the second has one pod of 2
			// CPUs that selects the first rack. The racks have 3 and 2 CPUs
			// free: the zone has room for a pod of each SubGroup, and not for
			// the pods the job needs.
			name: "a zone without the CPUs of all pods, for a job that needs all of them and whose SubGroups are placed with fewer",
			fixture: func() searchFixture {
				tree, occupants := retryTestTree("4", []int{1, 2}, map[int]string{0: "a"})
				return retryTestFixture(tree, retryTestJob(3, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)), []*v1.Pod{
					retryTestPod("f1", retryTestWorkers, 0, "2", ""), retryTestPod("f2", retryTestWorkers, 0, "2", ""),
					retryTestPod("pinned", retryTestWorkers, 1, "2", "a"),
				}, occupants)
			},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {0, capacityShort}, cluster: {0, sameNodes},
			},
		},
		{
			name:    "a pod that requests a resource no node has",
			fixture: deviceFixture,
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {0, capacityShort}, cluster: {0, sameNodes},
			},
		},
		{
			// Two racks of one node with 4 CPUs and room for one pod. The
			// job has a SubGroup of one pod and a SubGroup of two pods of 1
			// CPU, and needs the three: the zone has the CPUs, and room for
			// two pods.
			name: "a zone with the CPUs of the job and room for fewer pods than the job has",
			fixture: func() searchFixture {
				tree := newRackTree([]int{2}, 1, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "1"}))
				return retryTestFixture(tree, retryTestJob(3, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)), []*v1.Pod{
					retryTestPod("x", retryTestWorkers, 0, "1", ""),
					retryTestPod("y-0", retryTestWorkers, 1, "1", ""), retryTestPod("y-1", retryTestWorkers, 1, "1", ""),
				})
			},
			wantEnds: map[string]orderRetryEnd{
				rack(0): {0, capacityShort}, rack(1): {0, capacityShort}, zone: {0, capacityShort}, cluster: {0, sameNodes},
			},
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				// A candidate that is kept out of the retry is logged at
				// verbosity 4, like every candidate without a trial.
				logs := collectLogs(t, "4")
				without := &searchCallbacks{}
				ssn, closeSession := tt.fixture().run(without, search.keys...)
				require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]), "the search places the job nowhere")
				resultWithout, stateWithout := describeSearchResult(ssn), describeSearchState(ssn)
				closeSession()
				logs.take()

				countsBefore, trialsBefore := orderRetryCounts(t)
				callbacks := &searchCallbacks{}
				ssn = tt.fixture().execute(t, callbacks, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				assert.Equal(t, tt.wantEnds, readOrderRetryReport(t, logs.take()).ends)
				wantCounts := countsBefore
				for _, end := range tt.wantEnds {
					wantCounts[end.end]++
				}
				counts, trials := orderRetryCounts(t)
				assert.Equal(t, wantCounts, counts)
				// No trial is made, and the job is left as the search left it.
				assert.Equal(t, trialsBefore, trials)
				assert.Equal(t, without.counts(), callbacks.counts())
				assert.Equal(t, resultWithout, describeSearchResult(ssn))
				assert.Equal(t, stateWithout, describeSearchState(ssn))
			})
		}
	}
}

// With the unschedulable job cache, a job of which a candidate was kept out of
// the retry by the free resources of its nodes, and that is not placed, is
// recorded with what the search recorded and a rejection by the resources
// that names every pod of the job and no node: a release of resources on any
// node can let the candidate pass. No trial of the retry was made, so the job
// is not kept out of the cache.
//
// The job is that of shortZoneFixture: the search records that the node of the
// second rack rejected x. With the fit bound it records such a rejection for
// the pods already, for the first rack, which the total resources remove for
// the job: the record is then the same with the retry.
func TestAllocateOrderRetryPrechecksUnschedulableJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	// withoutNode tells whether the rejection is one by the resources that
	// names no node.
	withoutNode := func(rejection unschedulable.Rejection) bool {
		return rejection.Plugin == resourcefit.ProviderName && len(rejection.HintKeys) == 0
	}
	for _, search := range retryTestSearches {
		t.Run(search.name, func(t *testing.T) {
			// record runs the action and returns what the cache records of
			// the job: the rejections that name nodes or come from another
			// plugin, and the pods of those by the resources that name none.
			record := func(keys ...string) (named []unschedulable.Rejection, unnamed []string, recorded bool) {
				unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
				fixture := shortZoneFixture()
				fixture.sessionOptions = []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulableJobs)}
				ssn, closeSession := fixture.run(&searchCallbacks{}, keys...)
				require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]))
				closeSession()
				rejections, recorded := unschedulableJobs.recorded[searchTestJobID()]
				pods := sets.New[string]()
				for _, rejection := range rejections {
					if !withoutNode(rejection) {
						named = append(named, rejection)
						continue
					}
					for _, task := range rejection.Tasks {
						pods.Insert(strings.TrimPrefix(string(task), searchTestNamespace+"-"+searchTestJob+"-"))
					}
				}
				return named, sets.List(pods), recorded
			}
			named, unnamed, recorded := record(search.keys...)
			require.True(t, recorded, "the job is recorded without the retry")
			allPods := []string{"x", "y", "z"}
			require.NotEmpty(t, named)
			if slices.Contains(search.keys, conf.EnableHyperNodeFitBoundKey) {
				require.Equal(t, allPods, unnamed)
			} else {
				require.Empty(t, unnamed, "the search records no rejection by the resources that names no node")
			}

			namedWith, unnamedWith, recorded := record(append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

			require.True(t, recorded)
			assert.Equal(t, named, namedWith)
			assert.Equal(t, allPods, unnamedWith)
		})
	}
}

// A job that is cached with the rejection by the resources that names no node
// is searched again when resources are released on any node, also on one for
// which the search recorded nothing.
//
// The job of shortZoneFixture is not tried again, is recorded with that
// rejection and is left out of the next session. Then the pod that fills the
// first rack ends, and the zone has the CPUs of the job: the cache does not
// leave the job out any more, and the search places it. Without the fit bound
// the search alone records the node of the second rack that rejected x, which
// has not changed.
func TestAllocateOrderRetryPrechecksWakeJob(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	for _, search := range retryTestSearches {
		t.Run(search.name, func(t *testing.T) {
			logs := collectLogs(t, "4")
			t.Cleanup(framework.CleanupPluginBuilders)
			fixture := shortZoneFixture()
			schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
			defer cache.ShutdownMockSchedulerCache(schedulerCache)
			jobCache := unschedulable.NewJobCache(0)
			action := New()
			// session runs a session and returns whether the cache left the
			// job out of it, the number of its pods that are placed, and the
			// trials the retry made.
			session := func() (leftOut bool, placed, retries int) {
				ssn := framework.OpenSession(schedulerCache, searchTestTiers(),
					searchConfiguration(append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...), framework.WithUnschedulableJobCache(jobCache))
				defer framework.CloseSession(ssn)
				job := ssn.Jobs[searchTestJobID()]
				leftOut = job.Skip.Allocate
				action.Execute(ssn)
				for _, end := range readOrderRetryReport(t, logs.take()).ends {
					retries += end.retries
				}
				return leftOut, len(placedNodes(job)), retries
			}

			leftOut, placed, retries := session()
			require.False(t, leftOut)
			require.Zero(t, placed)
			require.Zero(t, retries, "no trial of the retry is made")

			leftOut, placed, _ = session()
			require.True(t, leftOut, "the job is cached")
			require.Zero(t, placed)

			for _, pod := range fixture.pods {
				if pod.Name == "occupant-"+rackTreeNode(0, 0, 0) {
					schedulerCache.DeletePod(pod)
					jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
				}
			}

			leftOut, placed, _ = session()
			assert.False(t, leftOut, "the job is searched again")
			assert.Equal(t, 3, placed)
		})
	}
}

// What the nodes of a candidate have free, for the checks, is what a trial can
// place tasks on: what is idle or being released and not promised to a task
// that waits for it. A resource of which a node, or the nodes in all, have too
// much to count is not known to be short. The rows tell how often 1 CPU goes
// into what the nodes have free.
func TestFreeResources(t *testing.T) {
	// node returns a node with the CPUs that are idle, being released, and
	// promised to tasks that wait.
	node := func(idle, releasing, pipelined float64) *api.NodeInfo {
		return &api.NodeInfo{
			Idle:      &api.Resource{MilliCPU: 1000 * idle},
			Releasing: &api.Resource{MilliCPU: 1000 * releasing},
			Pipelined: &api.Resource{MilliCPU: 1000 * pipelined},
		}
	}
	// tooMany CPUs are more than can be counted in thousandths.
	const tooMany = maxCountable/1000 + 1
	tests := []struct {
		name  string
		nodes []*api.NodeInfo
		want  float64
	}{
		{name: "what is idle", nodes: []*api.NodeInfo{node(2, 0, 0), node(1, 0, 0)}, want: 3},
		{name: "what is being released", nodes: []*api.NodeInfo{node(1, 2, 0)}, want: 3},
		{name: "not what a task waits for", nodes: []*api.NodeInfo{node(2, 1, 2)}, want: 1},
		{
			name:  "a node that is promised more than it has takes nothing from another",
			nodes: []*api.NodeInfo{node(1, 0, 3), node(2, 0, 0)},
			want:  2,
		},
		{name: "no node", want: 0},
		{name: "a node with too much to count", nodes: []*api.NodeInfo{node(tooMany, 0, 0)}, want: math.Inf(1)},
		{
			name:  "a node with too much to count of which most is promised",
			nodes: []*api.NodeInfo{node(tooMany, 0, tooMany-1)},
			want:  math.Inf(1),
		},
		{
			name:  "nodes with too much to count in all",
			nodes: []*api.NodeInfo{node(tooMany/2+1, 0, 0), node(tooMany/2+1, 0, 0)},
			want:  math.Inf(1),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, freeResources(tt.nodes).holds(v1.ResourceCPU, 1000))
		})
	}
}
