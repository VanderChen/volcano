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

package gang

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	v1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestShouldSkipUnschedulableForReleasing(t *testing.T) {
	newTask := func(uid string, status api.TaskStatus, nodeName string) *api.TaskInfo {
		return &api.TaskInfo{
			UID: api.TaskID(uid),
			TransactionContext: api.TransactionContext{
				Status:   status,
				NodeName: nodeName,
			},
			Resreq: api.EmptyResource(),
		}
	}

	tests := []struct {
		name     string
		min      int32
		tasks    []*api.TaskInfo
		expected bool
	}{
		{
			name: "partial termination",
			min:  2,
			tasks: []*api.TaskInfo{
				newTask("running", api.Running, "node-1"),
				newTask("releasing", api.Releasing, "node-2"),
			},
			expected: true,
		},
		{
			name: "pending replacement still needs condition",
			min:  2,
			tasks: []*api.TaskInfo{
				newTask("running", api.Running, "node-1"),
				newTask("releasing", api.Releasing, "node-2"),
				newTask("replacement", api.Pending, ""),
			},
		},
		{
			name: "pipelined replacement still needs condition",
			min:  2,
			tasks: []*api.TaskInfo{
				newTask("running", api.Running, "node-1"),
				newTask("releasing", api.Releasing, "node-2"),
				newTask("replacement", api.Pipelined, "node-3"),
			},
		},
		{
			name: "never scheduled releasing task is not counted",
			min:  1,
			tasks: []*api.TaskInfo{
				newTask("releasing", api.Releasing, ""),
			},
		},
		{
			name: "scheduled tasks below minAvailable",
			min:  3,
			tasks: []*api.TaskInfo{
				newTask("running", api.Running, "node-1"),
				newTask("releasing", api.Releasing, "node-2"),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			job := api.NewJobInfo("job-1", tc.tasks...)
			job.MinAvailable = tc.min
			if got := shouldSkipUnschedulableForReleasing(job); got != tc.expected {
				t.Fatalf("shouldSkipUnschedulableForReleasing() = %v, want %v", got, tc.expected)
			}
		})
	}
}

// gang declares how many more tasks have to be placed before it lets a job, or
// a SubGroup of a job with SubGroup policy, be ready or wait for resources:
// minAvailable less the tasks that run, that wait, and that are pending
// without requests. With gang as the only plugin that decides, this is the
// number of tasks the session asks to be placed, which is one at least.
func TestSubJobMinTasks(t *testing.T) {
	const (
		namespace = "ns"
		queue     = "q"
		jobName   = "job"
		role      = "volcano.sh/task-spec"
	)
	request := api.BuildResourceList("1", "1Gi")
	pod := func(name, node string, phase v1.PodPhase, request v1.ResourceList, group string) *v1.Pod {
		return util.BuildPod(namespace, name, node, phase, request, jobName, map[string]string{role: group}, nil)
	}

	tests := []struct {
		name     string
		podGroup *schedulingv1beta1.PodGroup
		pods     []*v1.Pod
		// waiting names the pending pods that wait for resources of a node.
		waiting []string
		// want is the number of tasks to place, by SubJob. A job without
		// SubGroup policy has one SubJob, named after the job.
		want map[api.SubJobID]int
	}{
		{
			name:     "a job that has not started",
			podGroup: util.BuildPodGroup(jobName, namespace, queue, 3, nil, schedulingv1beta1.PodGroupInqueue),
			pods: []*v1.Pod{
				pod("p0", "", v1.PodPending, request, "worker"), pod("p1", "", v1.PodPending, request, "worker"),
				pod("p2", "", v1.PodPending, request, "worker"), pod("p3", "", v1.PodPending, request, "worker"),
			},
			want: map[api.SubJobID]int{namespace + "/" + jobName: 3},
		},
		{
			name:     "running tasks and pending tasks without requests count",
			podGroup: util.BuildPodGroup(jobName, namespace, queue, 4, nil, schedulingv1beta1.PodGroupInqueue),
			pods: []*v1.Pod{
				pod("p0", "n0", v1.PodRunning, request, "worker"), pod("p1", "", v1.PodPending, nil, "worker"),
				pod("p2", "", v1.PodPending, request, "worker"), pod("p3", "", v1.PodPending, request, "worker"),
			},
			want: map[api.SubJobID]int{namespace + "/" + jobName: 2},
		},
		{
			name:     "tasks that wait for resources count",
			podGroup: util.BuildPodGroup(jobName, namespace, queue, 3, nil, schedulingv1beta1.PodGroupInqueue),
			pods: []*v1.Pod{
				pod("p0", "", v1.PodPending, request, "worker"), pod("p1", "", v1.PodPending, request, "worker"),
				pod("p2", "", v1.PodPending, request, "worker"),
			},
			waiting: []string{"p0"},
			want:    map[api.SubJobID]int{namespace + "/" + jobName: 2},
		},
		{
			name:     "a job that runs with more tasks than it needs",
			podGroup: util.BuildPodGroup(jobName, namespace, queue, 1, nil, schedulingv1beta1.PodGroupRunning),
			pods: []*v1.Pod{
				pod("p0", "n0", v1.PodRunning, request, "worker"), pod("p1", "n0", v1.PodRunning, request, "worker"),
				pod("p2", "", v1.PodPending, request, "worker"),
			},
			want: map[api.SubJobID]int{namespace + "/" + jobName: 1},
		},
		{
			// The job needs four tasks. Each SubGroup needs its two: one of
			// the first runs, none of the second.
			name: "the SubGroups of a job with SubGroup policy",
			podGroup: util.BuildPodGroupWithSubGroupPolicy(jobName, namespace, "", queue, 4, nil, schedulingv1beta1.PodGroupInqueue, "", 0,
				[]schedulingv1beta1.SubGroupPolicySpec{util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{role}, "", 0, 2)}),
			pods: []*v1.Pod{
				pod("p0", "n0", v1.PodRunning, request, "a"), pod("p1", "", v1.PodPending, request, "a"),
				pod("p2", "", v1.PodPending, request, "b"), pod("p3", "", v1.PodPending, request, "b"),
			},
			want: map[api.SubJobID]int{namespace + "/" + jobName + "/worker-a": 1, namespace + "/" + jobName + "/worker-b": 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			test := uthelper.TestCommonStruct{
				Plugins:   map[string]framework.PluginBuilder{PluginName: New},
				PodGroups: []*schedulingv1beta1.PodGroup{tt.podGroup},
				Pods:      tt.pods,
				Nodes:     []*v1.Node{util.BuildNode("n0", api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}), nil)},
				Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(queue, 1, nil)},
			}
			enabled := ptr.To(true)
			ssn := test.RegisterSession([]conf.Tier{{Plugins: []conf.PluginOption{{
				Name: PluginName, EnabledJobReady: enabled, EnabledJobPipelined: enabled, EnabledSubJobReady: enabled, EnabledSubJobPipelined: enabled,
			}}}}, nil)
			defer test.Close()

			job := ssn.Jobs[api.JobID(namespace+"/"+jobName)]
			for _, task := range job.Tasks {
				if slices.Contains(tt.waiting, task.Name) {
					job.UpdateTaskStatus(task, api.Pipelined)
				}
			}
			got := map[api.SubJobID]int{}
			for id, subJob := range job.SubJobs {
				got[id] = ssn.SubJobPlacementLowerBound(job, subJob)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}
