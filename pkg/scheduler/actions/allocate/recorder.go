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
	"maps"

	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
)

type Recorder struct {
	jobDecisions    map[api.JobID]string
	subJobDecisions map[api.JobID]map[string]map[api.SubJobID]string
	// jobPlacements holds, for a job that was placed on a part of the
	// HyperNode decided for it, the HyperNode that holds its tasks.
	jobPlacements map[api.JobID]string

	jobAllocatedHyperNodeSnapshot map[api.JobID]jobHyperNodeStatus
	subJobStatusSnapshot          map[api.JobID]map[api.SubJobID]*SubJobStatus
}

type jobHyperNodeStatus struct {
	allocatedHyperNode      string
	allocatedHyperNodeDirty bool
}

type SubJobStatus struct {
	AllocatedHyperNode string
}

func NewRecorder() *Recorder {
	return &Recorder{
		jobDecisions:                  make(map[api.JobID]string),
		subJobDecisions:               make(map[api.JobID]map[string]map[api.SubJobID]string),
		jobPlacements:                 make(map[api.JobID]string),
		jobAllocatedHyperNodeSnapshot: make(map[api.JobID]jobHyperNodeStatus),
		subJobStatusSnapshot:          make(map[api.JobID]map[api.SubJobID]*SubJobStatus),
	}
}

func (d *Recorder) SaveJobDecision(job api.JobID, hyperNodeForJob string) {
	d.jobDecisions[job] = hyperNodeForJob
	delete(d.jobPlacements, job)
}

// SaveJobPlacement notes, after the decision for the job was saved, that the
// tasks of the job are in placedIn, a HyperNode inside the one decided for the
// job. The job is then recorded as allocated to placedIn. Without it the job
// is recorded as allocated to the HyperNode decided for it.
func (d *Recorder) SaveJobPlacement(job api.JobID, placedIn string) {
	if placedIn == "" {
		return
	}
	if d.jobPlacements == nil {
		d.jobPlacements = make(map[api.JobID]string)
	}
	d.jobPlacements[job] = placedIn
}

func (d *Recorder) SaveSubJobDecision(job api.JobID, hyperNodeForJob string, subJob api.SubJobID, hyperNodeForSubJob string) {
	if d.subJobDecisions[job] == nil {
		d.subJobDecisions[job] = make(map[string]map[api.SubJobID]string)
	}
	if d.subJobDecisions[job][hyperNodeForJob] == nil {
		d.subJobDecisions[job][hyperNodeForJob] = make(map[api.SubJobID]string)
	}
	d.subJobDecisions[job][hyperNodeForJob][subJob] = hyperNodeForSubJob
}

// ClearSubJobDecisions drops what the trials of the job in hyperNodeForJob
// decided for its subJobs. A HyperNode that is tried again for a job must not
// keep the decision for a subJob that the new trial does not place.
func (d *Recorder) ClearSubJobDecisions(job api.JobID, hyperNodeForJob string) {
	delete(d.subJobDecisions[job], hyperNodeForJob)
}

// SnapshotSubJobDecisions returns a copy of what was decided for the subJobs of
// the job, by the HyperNode the job was tried in.
func (d *Recorder) SnapshotSubJobDecisions(job api.JobID) map[string]map[api.SubJobID]string {
	decisions := d.subJobDecisions[job]
	if decisions == nil {
		return nil
	}
	snapshot := make(map[string]map[api.SubJobID]string, len(decisions))
	for hyperNodeForJob, subJobs := range decisions {
		snapshot[hyperNodeForJob] = maps.Clone(subJobs)
	}
	return snapshot
}

// RestoreSubJobDecisions puts back what SnapshotSubJobDecisions returned.
func (d *Recorder) RestoreSubJobDecisions(job api.JobID, snapshot map[string]map[api.SubJobID]string) {
	if snapshot == nil {
		delete(d.subJobDecisions, job)
		return
	}
	d.subJobDecisions[job] = snapshot
}

func (d *Recorder) UpdateDecisionToJob(job *api.JobInfo, hyperNodes api.HyperNodeInfoMap) {
	hyperNodeForJob := d.jobDecisions[job.UID]
	if hyperNodeForJob == "" {
		return
	}

	placedIn := hyperNodeForJob
	if narrower := d.jobPlacements[job.UID]; narrower != "" {
		placedIn = narrower
	}
	jobAllocatedHyperNode := hyperNodes.GetLCAHyperNode(job.AllocatedHyperNode, placedIn)
	if job.AllocatedHyperNode != jobAllocatedHyperNode {
		klog.V(3).InfoS("update allocated hyperNode for job", "job", job.UID,
			"old", job.AllocatedHyperNode, "new", jobAllocatedHyperNode)
		job.AllocatedHyperNode = jobAllocatedHyperNode
		job.AllocatedHyperNodeDirty = true
	}

	for subJobID, hyperNode := range d.subJobDecisions[job.UID][hyperNodeForJob] {
		subJob, found := job.SubJobs[subJobID]
		if !found {
			klog.Errorf("subJob %s not found", subJobID)
			continue
		}
		allocatedHyperNode := hyperNodes.GetLCAHyperNode(subJob.AllocatedHyperNode, hyperNode)
		if subJob.AllocatedHyperNode != allocatedHyperNode {
			klog.V(3).InfoS("update allocated hyperNode for subJob", "subJob", subJob.UID,
				"old", subJob.AllocatedHyperNode, "new", allocatedHyperNode)
			subJob.AllocatedHyperNode = allocatedHyperNode
			job.AllocatedHyperNodeDirty = true
		}
		// The nomination's promise has been redeemed by this commit.
		// Clearing it prevents the per-subJob fast path from retrying on
		// stale state in a later session.
		if subJob.NominatedHyperNode != "" {
			klog.V(3).InfoS("clear nominated hyperNode for committed subJob",
				"subJob", subJob.UID, "old", subJob.NominatedHyperNode)
			subJob.NominatedHyperNode = ""
		}
	}
}

func (d *Recorder) SnapshotSubJobStatus(job *api.JobInfo, worksheet *JobWorksheet) {
	result := make(map[api.SubJobID]*SubJobStatus)
	for subJobID := range worksheet.subJobWorksheets {
		if subJob, found := job.SubJobs[subJobID]; found {
			result[subJobID] = &SubJobStatus{AllocatedHyperNode: subJob.AllocatedHyperNode}
		}
	}
	d.jobAllocatedHyperNodeSnapshot[job.UID] = jobHyperNodeStatus{
		allocatedHyperNode:      job.AllocatedHyperNode,
		allocatedHyperNodeDirty: job.AllocatedHyperNodeDirty,
	}
	d.subJobStatusSnapshot[job.UID] = result
}

func (d *Recorder) RecoverSubJobStatus(job *api.JobInfo) {
	if status, ok := d.jobAllocatedHyperNodeSnapshot[job.UID]; ok {
		job.AllocatedHyperNode = status.allocatedHyperNode
		job.AllocatedHyperNodeDirty = status.allocatedHyperNodeDirty
	}
	snapshot, ok := d.subJobStatusSnapshot[job.UID]
	if !ok {
		return
	}
	for subJobID, status := range snapshot {
		if subJob, found := job.SubJobs[subJobID]; found {
			subJob.AllocatedHyperNode = status.AllocatedHyperNode
		}
	}
}
