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

// Experiment E8 of the final stack review (the number for finding S7). A
// scratch file, not to be committed: it prints how many samples
// volcano_e2e_job_scheduling_latency_milliseconds gets in one session.

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/metrics"
)

func e8LatencySamples(t *testing.T) uint64 {
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() == metrics.VolcanoSubSystemName+"_e2e_job_scheduling_latency_milliseconds" {
			return family.GetMetric()[0].GetHistogram().GetSampleCount()
		}
	}
	return 0
}

func TestE8LatencySamples(t *testing.T) {
	nodeResources := api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
	fixtures := map[string]func() searchFixture{
		// A job of two pods that must share one of four racks of equal score.
		"job without SubGroups, 4 racks": func() searchFixture {
			podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
			return searchFixture{tree: newRackTree([]int{4}, 2, nodeResources), podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
		},
		// A job of two SubGroups of one pod that must fit one of two zones of two racks.
		"job with 2 SubGroups, 2 zones": func() searchFixture {
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("4", "1Gi"))
			return searchFixture{tree: newRackTree([]int{2, 2}, 1, nodeResources), podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.withMinResources(8, 2)
		},
		// The same job where it can only wait in either zone.
		"job with 2 SubGroups that waits, 2 zones": func() searchFixture {
			fixture := waitTestFixture(1, zoneReleasing, zoneReleasing)
			return fixture
		},
	}
	configurations := []struct {
		name string
		keys []string
	}{
		{name: "no argument", keys: []string{conf.EnableDeterministicTieBreakKey}},
		{name: "rankVerify", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}},
		{name: "rankVerify+subGroupJobRank", keys: []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}},
	}
	for name, fixture := range fixtures {
		for _, configuration := range configurations {
			before := e8LatencySamples(t)
			callbacks := &searchCallbacks{}
			ssn := fixture().execute(t, callbacks, configuration.keys...)
			job := ssn.Jobs[searchTestJobID()]
			placed := len(job.TaskStatusIndex[api.Binding]) + len(job.TaskStatusIndex[api.Pipelined]) + len(job.TaskStatusIndex[api.Allocated])
			t.Logf("E8 %s / %s: samples=%d placedTasks=%d allocateEvents=%d", name, configuration.name, e8LatencySamples(t)-before, placed, callbacks.counts().allocates)
		}
	}
	_ = v1.PodPending
}
