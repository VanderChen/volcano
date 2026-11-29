/*
Copyright 2025 The Volcano Authors.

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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/sets"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestCaptureRestoreHyperNodePlacement(t *testing.T) {
	job := &api.JobInfo{
		UID:                "job-1",
		AllocatedHyperNode: "",
		SubJobs: map[api.SubJobID]*api.SubJobInfo{
			"sub-1": {
				UID:                "sub-1",
				AllocatedHyperNode: "",
			},
		},
	}
	subJob := job.SubJobs["sub-1"]
	placement := captureHyperNodePlacement(job, subJob)

	job.AllocatedHyperNode = "sn-a"
	job.AllocatedHyperNodeDirty = true
	subJob.AllocatedHyperNode = "sn-a"
	restoreHyperNodePlacement(job, subJob, placement)

	if job.AllocatedHyperNode != "" {
		t.Fatalf("job AllocatedHyperNode = %q, want empty", job.AllocatedHyperNode)
	}
	if subJob.AllocatedHyperNode != "" {
		t.Fatalf("subJob AllocatedHyperNode = %q, want empty", subJob.AllocatedHyperNode)
	}
	if job.AllocatedHyperNodeDirty {
		t.Fatal("restoring a dry-run must also restore placement validity")
	}

	job.AllocatedHyperNodeDirty = true
	placement = captureHyperNodePlacement(job, subJob)
	job.AllocatedHyperNodeDirty = false
	restoreHyperNodePlacement(job, subJob, placement)
	if !job.AllocatedHyperNodeDirty {
		t.Fatal("restoring a dry-run must not clear an earlier invalidation")
	}
}

func TestUpdateJobAllocatedHyperNodeFromSubJob(t *testing.T) {
	hn := api.HyperNodeInfoMap{
		"root": newPlacementTestHyperNode("root", 3, ""),
		"sn-a": newPlacementTestHyperNode("sn-a", 2, "root"),
		"sn-b": newPlacementTestHyperNode("sn-b", 2, "root"),
	}
	ssn := &framework.Session{
		HyperNodes:                hn,
		HyperNodesReadyToSchedule: true,
		DirtyJobs:                 sets.New[api.JobID](),
	}
	job := &api.JobInfo{UID: "job-1", AllocatedHyperNode: "sn-a"}
	subJob := &api.SubJobInfo{UID: "sub-1", Job: job.UID}
	ssn.EnablePodGroupPlacement(job)

	updateJobAllocatedHyperNodeFromSubJob(ssn, job, subJob, "sn-b")
	if job.AllocatedHyperNode != "root" {
		t.Fatalf("job AllocatedHyperNode = %q, want root", job.AllocatedHyperNode)
	}
	if !job.AllocatedHyperNodeDirty || !ssn.DirtyJobs.Has(job.UID) {
		t.Fatal("session placement must be invalidated and written back")
	}

	// A SubJob may move even when the Job's LCA remains the root.
	job.AllocatedHyperNodeDirty = false
	ssn.DirtyJobs.Delete(job.UID)
	updateJobAllocatedHyperNodeFromSubJob(ssn, job, subJob, "sn-a")
	if !job.AllocatedHyperNodeDirty || !ssn.DirtyJobs.Has(job.UID) {
		t.Fatal("an unchanged Job LCA must not hide changed SubJob placement")
	}
}

// The check of the total resources removes the HyperNodes whose nodes cannot
// hold the minimum resources of a unit, neither with what they have idle nor
// with what they will have idle. The nodes are those the search of the job
// reads through its node view.
func TestFilterGradientsByMinResourceTierStats(t *testing.T) {
	const tier = 2
	gigabyte := float64(1024 * 1024 * 1024)
	// node returns a node of 4 CPUs and 8Gi with the given CPUs in use, being
	// released and promised to tasks that wait for them.
	node := func(name string, used, releasing, pipelined float64) *api.NodeInfo {
		nodeInfo := api.NewNodeInfo(util.BuildNode(name,
			api.BuildResourceList("4", "8Gi", []api.ScalarResource{{Name: "pods", Value: "110"}}...), nil))
		nodeInfo.Idle.MilliCPU -= used * 1000
		nodeInfo.Used.MilliCPU += used * 1000
		nodeInfo.Releasing.MilliCPU += releasing * 1000
		nodeInfo.Pipelined.MilliCPU += pipelined * 1000
		return nodeInfo
	}
	tests := []struct {
		name string
		// nodes are the nodes of the HyperNodes sn-a and sn-b.
		nodes       map[string][]*api.NodeInfo
		minResource *api.Resource
		allocatedIn string
		// wantFinal lists the HyperNodes that are left, and wantStats tells
		// whether the check reports what it did.
		wantFinal []string
		wantStats bool
	}{
		{
			name:        "HyperNodes whose nodes cannot hold the minimum are removed",
			nodes:       map[string][]*api.NodeInfo{"sn-a": {node("node-a", 0, 0, 0)}, "sn-b": {node("node-a", 0, 0, 0)}},
			minResource: &api.Resource{MilliCPU: 20000, Memory: 40 * gigabyte},
			wantStats:   true,
		},
		{
			name:        "the idle resources of the nodes are added up",
			nodes:       map[string][]*api.NodeInfo{"sn-a": {node("node-a", 0, 0, 0), node("node-b", 0, 0, 0)}, "sn-b": {node("node-c", 0, 0, 0)}},
			minResource: &api.Resource{MilliCPU: 8000, Memory: 16 * gigabyte},
			wantFinal:   []string{"sn-a"},
			wantStats:   true,
		},
		{
			// What sn-a will have idle is less than what it has idle now.
			name:        "idle resources count although they are promised to waiting tasks",
			nodes:       map[string][]*api.NodeInfo{"sn-a": {node("node-a", 0, 0, 2)}, "sn-b": {node("node-b", 2, 0, 0)}},
			minResource: &api.Resource{MilliCPU: 4000},
			wantFinal:   []string{"sn-a"},
			wantStats:   true,
		},
		{
			name:        "resources that are being released count",
			nodes:       map[string][]*api.NodeInfo{"sn-a": {node("node-a", 4, 4, 0)}, "sn-b": {node("node-b", 4, 2, 0)}},
			minResource: &api.Resource{MilliCPU: 4000},
			wantFinal:   []string{"sn-a"},
			wantStats:   true,
		},
		{
			name:        "a HyperNode without nodes is left to the trial",
			nodes:       map[string][]*api.NodeInfo{"sn-b": {node("node-b", 4, 0, 0)}},
			minResource: &api.Resource{MilliCPU: 4000},
			wantFinal:   []string{"sn-a"},
			wantStats:   true,
		},
		{
			name:        "a unit that is placed already is not checked",
			nodes:       map[string][]*api.NodeInfo{"sn-a": {node("node-a", 4, 0, 0)}, "sn-b": {node("node-b", 4, 0, 0)}},
			minResource: &api.Resource{MilliCPU: 4000},
			allocatedIn: "sn-a",
			wantFinal:   []string{"sn-a", "sn-b"},
		},
		{
			name:      "a unit without minimum resources is not checked",
			nodes:     map[string][]*api.NodeInfo{"sn-a": {node("node-a", 4, 0, 0)}, "sn-b": {node("node-b", 4, 0, 0)}},
			wantFinal: []string{"sn-a", "sn-b"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ssn := &framework.Session{
				RealNodesList: tt.nodes,
				HyperNodes: api.HyperNodeInfoMap{
					"sn-a": newPlacementTestHyperNode("sn-a", tier, "root"),
					"sn-b": newPlacementTestHyperNode("sn-b", tier, "root"),
				},
				HyperNodeTierNameMap: api.HyperNodeTierNameMap{"supernode": tier},
			}
			gradients := [][]*api.HyperNodeInfo{{ssn.HyperNodes["sn-a"], ssn.HyperNodes["sn-b"]}}
			action := &Action{session: ssn}

			filtered, stats := action.nodeViewFor("job").filterGradientsByMinResource(gradients, tt.minResource, tt.allocatedIn)

			var final []string
			for _, layer := range filtered {
				for _, hyperNode := range layer {
					final = append(final, hyperNode.Name)
				}
			}
			assert.Equal(t, tt.wantFinal, final)
			if len(tt.wantFinal) == 0 {
				assert.Empty(t, filtered, "no layer is left")
			}
			if !tt.wantStats {
				assert.Nil(t, stats)
				return
			}
			require.NotNil(t, stats, "resource filter stats")
			excluded := len(gradients[0]) - len(tt.wantFinal)
			assert.Equal(t, excluded, stats.ExcludedByTier[tier], "resource exclusions at the supernode tier")
			assert.Equal(t, len(tt.wantFinal), stats.FinalByTier[tier], "final hyperNodes")
			assert.Len(t, stats.ExcludedByReason, excluded)
			for _, reason := range stats.ExcludedByReason {
				assert.Equal(t, fmt.Sprintf("minResource (%s)", tt.minResource.String()), reason)
			}
		})
	}
}

func newPlacementTestHyperNode(name string, tier int, parent string) *api.HyperNodeInfo {
	hn := &topologyv1alpha1.HyperNode{}
	hn.Name = name
	hn.Spec.Tier = tier
	hni := api.NewHyperNodeInfo(hn)
	hni.Parent = parent
	return hni
}
