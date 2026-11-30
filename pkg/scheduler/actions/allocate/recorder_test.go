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
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/util/sets"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
)

func TestNewRecorder(t *testing.T) {
	recorder := NewRecorder()
	if recorder == nil {
		t.Errorf("NewRecorder should not return nil")
		return
	}
	if recorder.jobDecisions == nil {
		t.Errorf("recorder.jobDecisions should be initialized")
	}
	if recorder.subJobDecisions == nil {
		t.Errorf("recorder.subJobDecisions should be initialized")
	}
}

func TestSaveJobDecision(t *testing.T) {
	recorder := NewRecorder()
	jobID := api.JobID("job1")
	hyperNode := "node1"
	recorder.SaveJobDecision(jobID, hyperNode)

	if recorder.jobDecisions[jobID] != hyperNode {
		t.Errorf("SaveJobDecision should save the correct hyperNode for the job")
	}
}

func TestSaveSubJobDecision(t *testing.T) {
	recorder := NewRecorder()
	jobID := api.JobID("job1")
	hyperNodeForJob := "node1"
	subJobID := api.SubJobID("subJob1")
	hyperNodeForSubJob := "node2"
	recorder.SaveSubJobDecision(jobID, hyperNodeForJob, subJobID, hyperNodeForSubJob)

	if recorder.subJobDecisions[jobID][hyperNodeForJob][subJobID] != hyperNodeForSubJob {
		t.Errorf("SaveSubJobDecision should save the correct hyperNode for the subJob")
	}
}

func TestUpdateDecisionToJob(t *testing.T) {
	jobID := api.JobID("job1")
	recorder := &Recorder{
		jobDecisions: map[api.JobID]string{
			jobID: "node2",
		},
	}

	job := &api.JobInfo{
		UID:                jobID,
		AllocatedHyperNode: "node1",
	}

	hyperNodes := map[string]*api.HyperNodeInfo{
		"node1": {
			Name:      "node1",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor1",
			Children:  sets.New[string](),
		},
		"node2": {
			Name:      "node2",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor2",
			Children:  sets.New[string](),
		},
		"ancestor1": {
			Name:      "ancestor1",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "",
			Children:  sets.New[string]("node1"),
		},
		"ancestor2": {
			Name:      "ancestor2",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor1",
			Children:  sets.New[string]("node2"),
		},
	}

	recorder.UpdateDecisionToJob(job, hyperNodes)

	if job.AllocatedHyperNode != "ancestor1" {
		t.Errorf("Job allocated hyperNode should be updated to ancestor1")
	}
	if !job.AllocatedHyperNodeDirty {
		t.Fatal("a recorded placement change must invalidate reconciled placement")
	}
}

// A job is recorded in the HyperNode that was decided for it or, when its
// tasks are noted to be in a HyperNode inside that one, there. What was noted
// for one decision does not outlast it.
func TestUpdateDecisionToJobWithPlacement(t *testing.T) {
	const jobID = api.JobID("job1")
	hyperNode := func(name, parent string, children ...string) *api.HyperNodeInfo {
		return &api.HyperNodeInfo{Name: name, HyperNode: &topologyv1alpha1.HyperNode{}, Parent: parent, Children: sets.New(children...)}
	}
	hyperNodes := api.HyperNodeInfoMap{
		"region":  hyperNode("region", "", "zone-a", "zone-b"),
		"zone-a":  hyperNode("zone-a", "region", "rack-a1", "rack-a2"),
		"zone-b":  hyperNode("zone-b", "region"),
		"rack-a1": hyperNode("rack-a1", "zone-a"),
		"rack-a2": hyperNode("rack-a2", "zone-a"),
	}
	tests := []struct {
		name string
		// save records what the search found for the job.
		save func(recorder *Recorder)
		want string
	}{
		{
			name: "the HyperNode decided for the job",
			save: func(recorder *Recorder) { recorder.SaveJobDecision(jobID, "zone-a") },
			want: "zone-a",
		},
		{
			name: "the HyperNode inside it that holds the tasks",
			save: func(recorder *Recorder) {
				recorder.SaveJobDecision(jobID, "zone-a")
				recorder.SaveJobPlacement(jobID, "rack-a1")
			},
			want: "rack-a1",
		},
		{
			name: "no HyperNode is noted for the tasks",
			save: func(recorder *Recorder) {
				recorder.SaveJobDecision(jobID, "zone-a")
				recorder.SaveJobPlacement(jobID, "")
			},
			want: "zone-a",
		},
		{
			name: "a later decision is not narrowed by what was noted for an earlier one",
			save: func(recorder *Recorder) {
				recorder.SaveJobDecision(jobID, "zone-a")
				recorder.SaveJobPlacement(jobID, "rack-a1")
				recorder.SaveJobDecision(jobID, "zone-b")
			},
			want: "zone-b",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := NewRecorder()
			job := &api.JobInfo{UID: jobID}

			tt.save(recorder)
			recorder.UpdateDecisionToJob(job, hyperNodes)

			if job.AllocatedHyperNode != tt.want {
				t.Errorf("job is recorded in %q, want %q", job.AllocatedHyperNode, tt.want)
			}
		})
	}
}

func TestUpdateDecisionToJobInvalidatesSubJobOnlyChange(t *testing.T) {
	job := &api.JobInfo{
		UID: "job", AllocatedHyperNode: "root",
		SubJobs: map[api.SubJobID]*api.SubJobInfo{"sub": {UID: "sub"}},
	}
	recorder := NewRecorder()
	recorder.SaveJobDecision(job.UID, "root")
	recorder.SaveSubJobDecision(job.UID, "root", "sub", "leaf")
	recorder.UpdateDecisionToJob(job, api.HyperNodeInfoMap{
		"root": newPlacementTestHyperNode("root", 2, ""),
		"leaf": newPlacementTestHyperNode("leaf", 1, "root"),
	})
	if job.AllocatedHyperNode != "root" || job.SubJobs["sub"].AllocatedHyperNode != "leaf" || !job.AllocatedHyperNodeDirty {
		t.Fatal("a SubJob-only change must invalidate placement even with an unchanged Job LCA")
	}
}

func TestUpdateDecisionToJob_SubJob(t *testing.T) {
	jobID := api.JobID("job1")
	hyperNodeForJob := "node2"
	subJobID := api.SubJobID("subJob1")
	hyperNodeForSubJob := "node2"
	recorder := &Recorder{
		jobDecisions: map[api.JobID]string{
			jobID: hyperNodeForJob,
		},
		subJobDecisions: map[api.JobID]map[string]map[api.SubJobID]string{
			jobID: {
				hyperNodeForJob: {
					subJobID: hyperNodeForSubJob,
				},
			},
		},
	}

	job := &api.JobInfo{
		UID:                jobID,
		AllocatedHyperNode: "node1",
		SubJobs: map[api.SubJobID]*api.SubJobInfo{
			subJobID: {
				UID:                subJobID,
				AllocatedHyperNode: "node1",
			},
		},
	}

	hyperNodes := map[string]*api.HyperNodeInfo{
		"node1": {
			Name:      "node1",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor1",
			Children:  sets.New[string](),
		},
		"node2": {
			Name:      "node2",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor2",
			Children:  sets.New[string](),
		},
		"ancestor1": {
			Name:      "ancestor1",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "",
			Children:  sets.New[string]("node1"),
		},
		"ancestor2": {
			Name:      "ancestor2",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor1",
			Children:  sets.New[string]("node2"),
		},
	}

	recorder.UpdateDecisionToJob(job, hyperNodes)

	if job.AllocatedHyperNode != "ancestor1" {
		t.Errorf("Job allocated hyperNode should be updated to ancestor1")
	}
	if job.SubJobs[subJobID].AllocatedHyperNode != "ancestor1" {
		t.Errorf("UpdateDecisionToJob should update the allocated hyperNode for the subJob")
	}
}

func TestUpdateDecisionToJob_SubJobNotFound(t *testing.T) {
	recorder := NewRecorder()
	jobID := api.JobID("job1")
	hyperNodeForJob := "node1"
	subJobID := api.SubJobID("subJob1")
	hyperNodeForSubJob := "node2"
	recorder.SaveSubJobDecision(jobID, hyperNodeForJob, subJobID, hyperNodeForSubJob)

	job := &api.JobInfo{
		UID:     jobID,
		SubJobs: map[api.SubJobID]*api.SubJobInfo{},
	}

	hyperNodes := api.HyperNodeInfoMap{
		"node1": &api.HyperNodeInfo{Name: "node1"},
		"node2": &api.HyperNodeInfo{Name: "node2"},
		"node3": &api.HyperNodeInfo{Name: "node3"},
	}

	recorder.UpdateDecisionToJob(job, hyperNodes)
	// Ensure no panic or error
}

func TestUpdateDecisionToJob_NoHyperNode(t *testing.T) {
	recorder := NewRecorder()
	jobID := api.JobID("job1")

	job := &api.JobInfo{
		UID:                jobID,
		AllocatedHyperNode: "node2",
	}

	hyperNodes := api.HyperNodeInfoMap{
		"node1": &api.HyperNodeInfo{Name: "node1"},
		"node2": &api.HyperNodeInfo{Name: "node2"},
		"node3": &api.HyperNodeInfo{Name: "node3"},
	}

	recorder.UpdateDecisionToJob(job, hyperNodes)

	if job.AllocatedHyperNode != "node2" {
		t.Errorf("UpdateDecisionToJob should not update the allocated hyperNode for the job without a recorder")
	}
}

func TestUpdateDecisionToJob_NoSubJob(t *testing.T) {
	recorder := NewRecorder()
	jobID := api.JobID("job1")
	hyperNodeForJob := "node1"
	recorder.SaveJobDecision(jobID, hyperNodeForJob)

	job := &api.JobInfo{
		UID: jobID,
		SubJobs: map[api.SubJobID]*api.SubJobInfo{
			api.SubJobID("subJob1"): {
				UID:                api.SubJobID("subJob1"),
				AllocatedHyperNode: "node2",
			},
		},
	}

	hyperNodes := map[string]*api.HyperNodeInfo{
		"node1": {
			Name:      "node1",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor1",
			Children:  sets.New[string](),
		},
		"node2": {
			Name:      "node2",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor2",
			Children:  sets.New[string](),
		},
		"ancestor1": {
			Name:      "ancestor1",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "",
			Children:  sets.New[string]("node1"),
		},
		"ancestor2": {
			Name:      "ancestor2",
			HyperNode: &topologyv1alpha1.HyperNode{},
			Parent:    "ancestor1",
			Children:  sets.New[string]("node2"),
		},
	}

	recorder.UpdateDecisionToJob(job, hyperNodes)

	if job.SubJobs["subJob1"].AllocatedHyperNode != "node2" {
		t.Errorf("UpdateDecisionToJob should not update the allocated hyperNode for the subJob without a recorder")
	}
}

func TestSubJobDecisionsOfATrial(t *testing.T) {
	const (
		job    = api.JobID("job1")
		zone   = "zone1"
		region = "region1"
	)
	tests := []struct {
		name string
		// decided are the decisions before the trial, by the HyperNode of the
		// job and the subJob.
		decided map[string]map[api.SubJobID]string
		// wantCleared are the decisions once those of the zone are cleared.
		wantCleared map[string]map[api.SubJobID]string
	}{
		{
			name: "a job without decisions",
		},
		{
			name:        "decisions in the HyperNode that is tried again",
			decided:     map[string]map[api.SubJobID]string{zone: {"subJob1": "rack1"}},
			wantCleared: map[string]map[api.SubJobID]string{},
		},
		{
			name:        "decisions in another HyperNode as well",
			decided:     map[string]map[api.SubJobID]string{zone: {"subJob1": "rack1"}, region: {"subJob1": "rack2", "subJob2": "rack3"}},
			wantCleared: map[string]map[api.SubJobID]string{region: {"subJob1": "rack2", "subJob2": "rack3"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := NewRecorder()
			for hyperNodeForJob, subJobs := range tt.decided {
				for subJob, hyperNode := range subJobs {
					recorder.SaveSubJobDecision(job, hyperNodeForJob, subJob, hyperNode)
				}
			}

			snapshot := recorder.SnapshotSubJobDecisions(job)
			recorder.ClearSubJobDecisions(job, zone)
			if got := recorder.subJobDecisions[job]; !reflect.DeepEqual(got, tt.wantCleared) {
				t.Errorf("decisions after clearing those of %s = %v, want %v", zone, got, tt.wantCleared)
			}
			// What a trial decides after the snapshot is not part of it.
			recorder.SaveSubJobDecision(job, zone, "subJob3", "rack4")
			recorder.SaveSubJobDecision(job, region, "subJob1", "rack5")
			recorder.RestoreSubJobDecisions(job, snapshot)

			if got := recorder.subJobDecisions[job]; !reflect.DeepEqual(got, tt.decided) {
				t.Errorf("decisions after restoring = %v, want %v", got, tt.decided)
			}
		})
	}
}
