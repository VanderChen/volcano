> **DRAFT — not published.** This text has not been filed, posted or sent anywhere. It is written to the fields of
> `.github/ISSUE_TEMPLATE/bug_report.yaml` of `volcano-sh/volcano` at `2006640ed`: Description, Steps to reproduce the
> issue, Evidence, Describe the results you received and expected, What version of Volcano are you using?, Any other
> relevant information.
>
> **Open points before it can be filed**
>
> 1. **No cluster reproduction.** The template says: "Before submitting, reproduce the bug on a real Kubernetes
>    cluster with Volcano deployed. Local kind or minikube clusters also count. Reports without cluster reproduction
>    steps and actual evidence will be closed. Unit tests, mocks, static analysis, and AI output cannot replace
>    cluster reproduction." Everything below was observed in unit tests of `pkg/scheduler/actions/allocate`; nothing
>    was run in a cluster. The places that need the cluster run are marked **[CLUSTER RUN MISSING]**.
> 2. The duplicate search (last section) was done on 2026-11-30 and has to be repeated.
> 3. `master` was at `2006640ed` on 2026-11-30; if it has moved, the test has to be run again and the permalinks
>    checked.
> 4. The runs with the suggested fix (the test 50 times, the package once) were made on a tree that has the non-test
>    files of `2006640ed` and two more test files in the package that are not in the repository. The failing runs
>    without the fix were also made on the exact tree of `2006640ed` plus the two test files of this report.
>
> **Outline of a cluster run for the same scenario (not run; a suggestion only)**
>
> - Two worker nodes A and B. HyperNodes `rack-a` (member: node A) and `rack-b` (member: node B) at tier 1, `zone`
>   (members: both racks) at tier 2. Scheduler configuration with `gang`, `predicates` and
>   `network-topology-aware`.
> - A running pod of another PodGroup on node A, sized so that A has room for one pod of the job and not for two.
>   Node B needs room for three pods of the job, and after two pods of the job it must be less full than node A, so
>   that `rack-a` gets the higher score for the third SubGroup. The requests of the system pods on the nodes count.
> - The PodGroup and the four pods of the unit test (pods with `schedulerName: volcano` and the annotation
>   `scheduling.k8s.io/group-name`). All of them must be known to the scheduler before the first session that
>   places the job, for example by creating them while the scheduler is scaled to 0.
> - The refused pod is placed one session later when the room is still there. To get a result that stays: one
>   more pending pod in the other PodGroup that fits node B only while the second pod of SubGroup 0 is not there.
> - To collect: `kubectl get pods -o wide`, the events and conditions of the PodGroup and of the pending pod, and
>   the scheduler log lines `update allocated hyperNode for subJob` (`-v=3`) and `build HyperNode gradient failed`
>   (error level).

---

**Title:** allocate: Recorder decisions of a HyperNode trial that was given up are applied at a later commit of the same job (SubGroup recorded above its `highestTierAllowed`, its next pod refused)

### Description

A job that uses `subGroupPolicy` (or a hard network topology) is placed by `allocateForJob`: the job is tried in
candidate HyperNodes, one candidate is selected and committed. When the job is ready and still has pending pods
(`minMember` lower than the number of pods, or SubGroups that are ready with fewer pods than they have), the allocate
action puts the job back and searches it again in the same session.

The `Recorder` of the allocate action keeps, per job and per candidate HyperNode in which the job was tried, the
HyperNode decided for each SubGroup placed in that trial. These entries are never removed during the session: not
when the trial is given up and not when the search of the job ends. After a commit, `UpdateDecisionToJob` applies
every entry stored under the committed candidate. When a later search of the job is committed in a candidate that
an earlier search of the job also tried, the entries of the earlier trial are applied to SubGroups that the later
search did not place there. The `AllocatedHyperNode` of such a SubGroup becomes the lowest common ancestor of the
HyperNode that holds its pods and the HyperNode of the earlier trial. It is wider than where the pods of the
SubGroup are, and it can be above the `highestTierAllowed` of the SubGroup.

The tests below use a job with `subGroupPolicy`. Other jobs that are placed by `allocateForJob` were not tried.

What was observed (in unit tests of the allocate action, see Evidence; **[CLUSTER RUN MISSING]**):

- A SubGroup with a hard `highestTierAllowed: 1` whose first pod is placed in `rack-b` (tier 1) is recorded in
  `zone` (tier 2). Its second pod, which the job reaches in a later search of the same session, is not placed although
  `rack-b` has room for it. The pod reports
  `subJob ns/job/worker-0: 0/4 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 0/2 (2 networkTopology)`
  and the scheduler logs
  `"build HyperNode gradient failed" err="... allocated hyperNode zone tier is greater than highest allowed tier 1"`.
- The wrong record lasts until the end of that session. The next session derives the record from the nodes of the
  pods again (`rack-b`) and places the pod when the room is still there. When a pod of a job that is ordered after
  this job is waiting, it gets the room in the session in which the pod of the SubGroup was refused, and the pod of
  the SubGroup is still pending in the next session, then with `Insufficient cpu`.
- With `highestTierAllowed: 2` on the SubGroups all pods are placed, and two SubGroups whose pods are all in one
  rack are recorded in `zone`. No further effect of the record was observed in this case.

Impact: pods of a job with SubGroups and a `minMember` below its number of pods can be refused for a scheduling
session with a message that names the network topology, although the HyperNode that holds their SubGroup has room;
in that session the room can go to a job that is ordered later.

### Steps to reproduce the issue

**[CLUSTER RUN MISSING]** Manifests, commands and output of a cluster run are not available. The scenario was run as
a unit test of the allocate action:

Topology and load

- One zone (`zone`, tier 2) with two racks (`rack-a`, `rack-b`, tier 1). Each rack has one node (`node-a`, `node-b`)
  with 8 CPUs and 8Gi.
- A running pod of another PodGroup uses 6 CPUs and 6Gi on `node-a`.

Job

- PodGroup `job`: `minMember: 2`, no `networkTopology` on the PodGroup, one `subGroupPolicy` named `worker` with
  `matchLabelKeys: [group]`, `subGroupSize: 1` and `networkTopology: {mode: hard, highestTierAllowed: 1}`.
- Four pending pods with 2 CPUs and 2Gi each: two with the label `group: "0"`, one with `group: "1"`, one with
  `group: "2"`. They form SubGroups 0, 1 and 2 (`ns/job/worker-0`, `-1`, `-2`).

Scheduler: plugins `gang`, `predicates` and `network-topology-aware` (node order, HyperNode order, HyperNode
gradient); one execution of the `allocate` action.

What the action does in that execution

1. First search of the job. Tried in `rack-a`: SubGroup 0 gets one pod on `node-a`, which leaves no room for
   SubGroup 1; the job is not ready and the trial is discarded. Tried in `rack-b`: SubGroups 0 and 1 get one pod
   each, the job is ready. `rack-b` is committed; SubGroups 0 and 1 are recorded in `rack-b`. The job has pods left
   and is put back.
2. Second search. SubGroup 2 is next (the gang plugin orders SubGroups that are not ready first). Its pod fits both
   racks; `rack-a` has the higher score (100 against 75) and is committed. At this commit SubGroup 0 changes from
   `rack-b` to `zone`. The job is put back.
3. Third search, for the second pod of SubGroup 0. In `rack-a`, `rack-b`, `zone` and the cluster the plugin returns
   no HyperNode for SubGroup 0. The pod stays pending; `node-b` has 4 CPUs free.

No step depends on a tie between HyperNodes or nodes of equal score: 50 runs gave the same result.

As a unit test: save the file below as `pkg/scheduler/actions/allocate/zz_recorder_stale_upstream_test.go` (any
`_test.go` name in that package works; the file uses only helpers that exist at `2006640ed`) and run

```
go test -count=1 -run 'TestAllocateSubGroupAllocatedHyperNode$' ./pkg/scheduler/actions/allocate/
```

The test asserts the expected result, so it fails at `2006640ed`. Its second case is the same scenario with
`highestTierAllowed: 2`.

<details>
<summary>zz_recorder_stale_upstream_test.go</summary>

```go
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
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/gang"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// A job that is ready while pods of it are left is searched again in the same
// session. Every search records, for each SubGroup it places, the HyperNode
// that holds the pods of the SubGroup (SubJobInfo.AllocatedHyperNode). What an
// earlier search decided in a HyperNode it gave up must not be recorded when a
// later search of the job is committed in that HyperNode.
func TestAllocateSubGroupAllocatedHyperNode(t *testing.T) {
	const (
		namespace    = "ns"
		queueName    = "q"
		jobName      = "job"
		otherJobName = "other"
		// Pods with the same value of this label form a SubGroup.
		groupLabel = "group"

		rackTier = 1
		zoneTier = 2
		zone     = "zone"
		rackA    = "rack-a"
		rackB    = "rack-b"
		nodeA    = "node-a"
		nodeB    = "node-b"
	)
	// The zone has two racks of one 8-CPU node. Another job uses 6 CPUs of
	// rack-a, which leaves room for one 2-CPU pod there and for four in rack-b.
	//
	// The job needs two pods. Its SubGroups are ready with one pod: SubGroup 0
	// has two pods, SubGroups 1 and 2 have one.
	//
	//  1. The first search tries the job in rack-a, where a pod of SubGroup 0
	//     fits and SubGroup 1 does not, and gives that trial up. In rack-b a
	//     pod of SubGroup 0 and the pod of SubGroup 1 make the job ready.
	//  2. The second search places SubGroup 2. It fits both racks, and rack-a,
	//     the fuller one, has the higher score.
	//  3. The third search places the second pod of SubGroup 0. Only rack-b has
	//     room for it, and it is where the first pod of the SubGroup is.
	//
	// No step depends on a tie between HyperNodes or nodes of equal score.
	wantNodes := map[string]string{
		"group-0-pod-0": nodeB,
		"group-0-pod-1": nodeB,
		"group-1-pod-0": nodeB,
		"group-2-pod-0": nodeA,
	}
	wantHyperNodes := map[string]string{"0": rackB, "1": rackB, "2": rackA}

	tests := []struct {
		name string
		// highestTierAllowed limits the HyperNode of every SubGroup.
		highestTierAllowed int
	}{
		{name: "SubGroups that must fit a rack", highestTierAllowed: rackTier},
		{name: "SubGroups that must fit a zone", highestTierAllowed: zoneTier},
	}

	plugins := map[string]framework.PluginBuilder{
		gang.PluginName:                 gang.New,
		predicates.PluginName:           predicates.New,
		networktopologyaware.PluginName: networktopologyaware.New,
	}
	tiers := []conf.Tier{{Plugins: []conf.PluginOption{
		{
			Name:            gang.PluginName,
			EnabledJobOrder: ptr.To(true), EnabledJobReady: ptr.To(true), EnabledJobPipelined: ptr.To(true), EnabledJobStarving: ptr.To(true),
			EnabledSubJobOrder: ptr.To(true), EnabledSubJobReady: ptr.To(true),
		},
		{Name: predicates.PluginName, EnabledPredicate: ptr.To(true)},
		{
			Name:             networktopologyaware.PluginName,
			EnabledNodeOrder: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true), EnabledHyperNodeGradient: ptr.To(true),
		},
	}}}

	node := func(name string) *v1.Node {
		return util.BuildNode(name, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}), nil)
	}
	pod := func(name, group string) *v1.Pod {
		return util.BuildPod(namespace, name, "", v1.PodPending, api.BuildResourceList("2", "2Gi"), jobName,
			map[string]string{groupLabel: group}, nil)
	}
	hyperNode := func(name string, tier int, memberType topologyv1alpha1.MemberType, members ...string) *api.HyperNodeInfo {
		configs := make([]api.MemberConfig, 0, len(members))
		for _, member := range members {
			configs = append(configs, api.MemberConfig{Name: member, Type: memberType, Selector: "exact"})
		}
		return api.NewHyperNodeInfo(api.BuildHyperNode(name, tier, configs))
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy := util.BuildSubGroupPolicy("worker", []string{groupLabel}, "hard", tt.highestTierAllowed)
			test := uthelper.TestCommonStruct{
				Name:    tt.name,
				Plugins: plugins,
				PodGroups: []*schedulingv1beta1.PodGroup{
					util.BuildPodGroupWithSubGroupPolicy(jobName, namespace, "", queueName, 2, nil, schedulingv1beta1.PodGroupInqueue, "", 0,
						[]schedulingv1beta1.SubGroupPolicySpec{policy}),
					util.BuildPodGroup(otherJobName, namespace, queueName, 0, nil, schedulingv1beta1.PodGroupRunning),
				},
				Pods: []*v1.Pod{
					pod("group-0-pod-0", "0"),
					pod("group-0-pod-1", "0"),
					pod("group-1-pod-0", "1"),
					pod("group-2-pod-0", "2"),
					util.BuildPod(namespace, "other-pod", nodeA, v1.PodRunning, api.BuildResourceList("6", "6Gi"), otherJobName, nil, nil),
				},
				Nodes:               []*v1.Node{node(nodeA), node(nodeB)},
				HyperNodesSetByTier: map[int]sets.Set[string]{rackTier: sets.New(rackA, rackB), zoneTier: sets.New(zone)},
				HyperNodesMap: map[string]*api.HyperNodeInfo{
					rackA: hyperNode(rackA, rackTier, topologyv1alpha1.MemberTypeNode, nodeA),
					rackB: hyperNode(rackB, rackTier, topologyv1alpha1.MemberTypeNode, nodeB),
					zone:  hyperNode(zone, zoneTier, topologyv1alpha1.MemberTypeHyperNode, rackA, rackB),
				},
				HyperNodes: map[string]sets.Set[string]{
					rackA: sets.New(nodeA),
					rackB: sets.New(nodeB),
					zone:  sets.New(nodeA, nodeB),
				},
				Queues: []*schedulingv1beta1.Queue{util.BuildQueue(queueName, 1, nil)},
			}
			ssn := test.RegisterSession(tiers, nil)
			defer test.Close()

			test.Run([]framework.Action{New()})

			job := ssn.Jobs[api.JobID(namespace+"/"+jobName)]
			require.NotNil(t, job)
			gotNodes := map[string]string{}
			gotHyperNodes := map[string]string{}
			var notPlaced []string
			for _, task := range job.Tasks {
				subJob := job.SubJobs[job.TaskToSubJob[task.UID]]
				require.NotNil(t, subJob, "SubGroup of %s", task.Name)
				gotHyperNodes[task.Pod.Labels[groupLabel]] = subJob.AllocatedHyperNode
				if task.Status == api.Allocated || task.Status == api.Binding {
					gotNodes[task.Name] = task.NodeName
					continue
				}
				reason, message, _ := job.TaskSchedulingReason(task.UID)
				notPlaced = append(notPlaced, fmt.Sprintf("%s is %s: %s", task.Name, reason, message))
			}
			sort.Strings(notPlaced)
			assert.Equal(t, wantHyperNodes, gotHyperNodes, "HyperNode recorded for each SubGroup; its pods are on %v", gotNodes)
			assert.Equal(t, wantNodes, gotNodes, "nodes of the placed pods; not placed: %v", notPlaced)
		})
	}
}
```

</details>

### Evidence

**[CLUSTER RUN MISSING]** Cluster evidence: none.

Unit test at `2006640ed` (the tree of that commit plus the two test files of this report; paths shortened to the
repository root):

<details>
<summary>go test -count=1 -run 'TestAllocateSubGroupAllocatedHyperNode$' ./pkg/scheduler/actions/allocate/</summary>

```
E1130 22:48:29.933770  211129 network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="rack-a" highestAllowedTier=1 allocatedHyperNode="zone"
E1130 22:48:29.933842  211129 network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="rack-b" highestAllowedTier=1 allocatedHyperNode="zone"
E1130 22:48:29.933861  211129 network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="zone" highestAllowedTier=1 allocatedHyperNode="zone"
E1130 22:48:29.933895  211129 network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="<cluster-top-hypernode>" highestAllowedTier=1 allocatedHyperNode="zone"
--- FAIL: TestAllocateSubGroupAllocatedHyperNode (0.01s)
    --- FAIL: TestAllocateSubGroupAllocatedHyperNode/SubGroups_that_must_fit_a_rack (0.01s)
        zz_recorder_stale_upstream_test.go:183: 
            	Error Trace:	pkg/scheduler/actions/allocate/zz_recorder_stale_upstream_test.go:183
            	Error:      	Not equal: 
            	            	expected: map[string]string{"0":"rack-b", "1":"rack-b", "2":"rack-a"}
            	            	actual  : map[string]string{"0":"zone", "1":"rack-b", "2":"rack-a"}
            	            	
            	            	Diff:
            	            	--- Expected
            	            	+++ Actual
            	            	@@ -1,3 +1,3 @@
            	            	 (map[string]string) (len=3) {
            	            	- (string) (len=1) "0": (string) (len=6) "rack-b",
            	            	+ (string) (len=1) "0": (string) (len=4) "zone",
            	            	  (string) (len=1) "1": (string) (len=6) "rack-b",
            	Test:       	TestAllocateSubGroupAllocatedHyperNode/SubGroups_that_must_fit_a_rack
            	Messages:   	HyperNode recorded for each SubGroup; its pods are on map[group-0-pod-0:node-b group-1-pod-0:node-b group-2-pod-0:node-a]
        zz_recorder_stale_upstream_test.go:184: 
            	Error Trace:	pkg/scheduler/actions/allocate/zz_recorder_stale_upstream_test.go:184
            	Error:      	Not equal: 
            	            	expected: map[string]string{"group-0-pod-0":"node-b", "group-0-pod-1":"node-b", "group-1-pod-0":"node-b", "group-2-pod-0":"node-a"}
            	            	actual  : map[string]string{"group-0-pod-0":"node-b", "group-1-pod-0":"node-b", "group-2-pod-0":"node-a"}
            	            	
            	            	Diff:
            	            	--- Expected
            	            	+++ Actual
            	            	@@ -1,4 +1,3 @@
            	            	-(map[string]string) (len=4) {
            	            	+(map[string]string) (len=3) {
            	            	  (string) (len=13) "group-0-pod-0": (string) (len=6) "node-b",
            	            	- (string) (len=13) "group-0-pod-1": (string) (len=6) "node-b",
            	            	  (string) (len=13) "group-1-pod-0": (string) (len=6) "node-b",
            	Test:       	TestAllocateSubGroupAllocatedHyperNode/SubGroups_that_must_fit_a_rack
            	Messages:   	nodes of the placed pods; not placed: [group-0-pod-1 is Unschedulable: HyperNode: 4/4 hyperNodes available: tier-3 1/1; tier-2 1/1; tier-1 2/2; subJob ns/job/worker-0: 0/4 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 0/2 (2 networkTopology)]
    --- FAIL: TestAllocateSubGroupAllocatedHyperNode/SubGroups_that_must_fit_a_zone (0.00s)
        zz_recorder_stale_upstream_test.go:183: 
            	Error Trace:	pkg/scheduler/actions/allocate/zz_recorder_stale_upstream_test.go:183
            	Error:      	Not equal: 
            	            	expected: map[string]string{"0":"rack-b", "1":"rack-b", "2":"rack-a"}
            	            	actual  : map[string]string{"0":"zone", "1":"rack-b", "2":"zone"}
            	            	
            	            	Diff:
            	            	--- Expected
            	            	+++ Actual
            	            	@@ -1,5 +1,5 @@
            	            	 (map[string]string) (len=3) {
            	            	- (string) (len=1) "0": (string) (len=6) "rack-b",
            	            	+ (string) (len=1) "0": (string) (len=4) "zone",
            	            	  (string) (len=1) "1": (string) (len=6) "rack-b",
            	            	- (string) (len=1) "2": (string) (len=6) "rack-a"
            	            	+ (string) (len=1) "2": (string) (len=4) "zone"
            	            	 }
            	Test:       	TestAllocateSubGroupAllocatedHyperNode/SubGroups_that_must_fit_a_zone
            	Messages:   	HyperNode recorded for each SubGroup; its pods are on map[group-0-pod-0:node-b group-0-pod-1:node-b group-1-pod-0:node-b group-2-pod-0:node-a]
FAIL
FAIL	volcano.sh/volcano/pkg/scheduler/actions/allocate	0.036s
FAIL
```

</details>

`go test -count=50` of the same test: 50 of 50 runs fail, with the same three differences in each run.

Log of the allocate action in the first case of the test (`-v=3`, selected lines, time and process ID removed;
`worker-0`, `worker-1`, `worker-2` are SubGroups 0, 1, 2). It was taken with the same test on a tree that has the
same non-test files as `2006640ed`:

```
I allocate.go:392] "Try to allocate resource for job contains hard topology or subjob policy" queue="q" job="ns/job" allocatedHyperNode="" subJobNum=3
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="rack-a"
I allocate.go:684] "Allocate subJob to hyperNode success" subJob="ns/job/worker-0" hyperNode="rack-a" score=0 newAllocatedHyperNode="rack-a"
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="rack-b"
I allocate.go:684] "Allocate subJob to hyperNode success" subJob="ns/job/worker-0" hyperNode="rack-b" score=50 newAllocatedHyperNode="rack-b"
I allocate.go:684] "Allocate subJob to hyperNode success" subJob="ns/job/worker-1" hyperNode="rack-b" score=50 newAllocatedHyperNode="rack-b"
I allocate.go:571] "Allocate job to hyperNode success" job="ns/job" hyperNode="rack-b"
I recorder.go:73] "update allocated hyperNode for job" job="ns/job" old="" new="rack-b"
I recorder.go:87] "update allocated hyperNode for subJob" subJob="ns/job/worker-0" old="" new="rack-b"
I recorder.go:87] "update allocated hyperNode for subJob" subJob="ns/job/worker-1" old="" new="rack-b"
I allocate.go:392] "Try to allocate resource for job contains hard topology or subjob policy" queue="q" job="ns/job" allocatedHyperNode="rack-b" subJobNum=2
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="rack-a"
I allocate.go:684] "Allocate subJob to hyperNode success" subJob="ns/job/worker-2" hyperNode="rack-a" score=100 newAllocatedHyperNode="rack-a"
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="rack-b"
I allocate.go:684] "Allocate subJob to hyperNode success" subJob="ns/job/worker-2" hyperNode="rack-b" score=75 newAllocatedHyperNode="rack-b"
I allocate.go:571] "Allocate job to hyperNode success" job="ns/job" hyperNode="rack-a"
I recorder.go:73] "update allocated hyperNode for job" job="ns/job" old="rack-b" new="zone"
I recorder.go:87] "update allocated hyperNode for subJob" subJob="ns/job/worker-0" old="rack-b" new="zone"
I recorder.go:87] "update allocated hyperNode for subJob" subJob="ns/job/worker-2" old="" new="rack-a"
I allocate.go:392] "Try to allocate resource for job contains hard topology or subjob policy" queue="q" job="ns/job" allocatedHyperNode="zone" subJobNum=1
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="rack-a"
E network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="rack-a" highestAllowedTier=1 allocatedHyperNode="zone"
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="rack-b"
E network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="rack-b" highestAllowedTier=1 allocatedHyperNode="zone"
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="zone"
E network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="zone" highestAllowedTier=1 allocatedHyperNode="zone"
I allocate.go:494] "Try to allocate resource for job in hyperNode" job="ns/job" hyperNode="<cluster-top-hypernode>"
E network_topology_aware.go:342] "build HyperNode gradient failed" err="getSearchRoot failed: get highest allowed hyperNode failed: allocated hyperNode zone tier is greater than highest allowed tier 1" subJob="ns/job/worker-0" hyperNode="<cluster-top-hypernode>" highestAllowedTier=1 allocatedHyperNode="zone"
```

The line `"update allocated hyperNode for subJob" subJob="ns/job/worker-0" old="rack-b" new="zone"` is the stale
decision: the second search did not try SubGroup 0, and its only placed pod is on `node-b`.

How long the record lasts, and what happens when another pod is waiting: a second test runs the first case on a
scheduler cache that is kept for a second session (built like the cache of `TestPlacementReconciledAcrossSessions`).
It describes the present behaviour, so it passes at `2006640ed`:

<details>
<summary>go test -count=1 -v -run 'TestAllocateSubGroupAllocatedHyperNodeInNextSession$' ./pkg/scheduler/actions/allocate/ (klog lines removed)</summary>

```
=== RUN   TestAllocateSubGroupAllocatedHyperNodeInNextSession
=== RUN   TestAllocateSubGroupAllocatedHyperNodeInNextSession/no_other_pod_is_waiting
    zz_recorder_stale_next_session_test.go:178: session 1 after allocate: SubGroup 0 recorded in "zone"; group-0-pod-1 is Pending: HyperNode: 4/4 hyperNodes available: tier-3 1/1; tier-2 1/1; tier-1 2/2; subJob ns/job/worker-0: 0/4 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 0/2 (2 networkTopology)
    zz_recorder_stale_next_session_test.go:190: cache after session 1: SubGroup 0 recorded in ""
    zz_recorder_stale_next_session_test.go:196: session 2 when opened: SubGroup 0 recorded in "rack-b"
    zz_recorder_stale_next_session_test.go:201: session 2 after allocate: SubGroup 0 recorded in "rack-b"; group-0-pod-1 is Binding on "node-b": HyperNode: 4/4 hyperNodes available: tier-3 1/1; tier-2 1/1; tier-1 2/2
=== RUN   TestAllocateSubGroupAllocatedHyperNodeInNextSession/a_pod_of_a_job_ordered_later_is_waiting
    zz_recorder_stale_next_session_test.go:178: session 1 after allocate: SubGroup 0 recorded in "zone"; group-0-pod-1 is Pending: HyperNode: 4/4 hyperNodes available: tier-3 1/1; tier-2 1/1; tier-1 2/2; subJob ns/job/worker-0: 0/4 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 0/2 (2 networkTopology)
    zz_recorder_stale_next_session_test.go:183: session 1 after allocate: other-pod-1 is Binding on "node-b"
    zz_recorder_stale_next_session_test.go:190: cache after session 1: SubGroup 0 recorded in ""
    zz_recorder_stale_next_session_test.go:196: session 2 when opened: SubGroup 0 recorded in "rack-b"
    zz_recorder_stale_next_session_test.go:201: session 2 after allocate: SubGroup 0 recorded in "rack-b"; group-0-pod-1 is Pending on "": HyperNode: 4/4 hyperNodes available: tier-3 1/1; tier-2 1/1; tier-1 2/2; Node: In hyperNode rack-b: 0/1 nodes are unavailable: 1 Insufficient cpu.
--- PASS: TestAllocateSubGroupAllocatedHyperNodeInNextSession (0.01s)
    --- PASS: TestAllocateSubGroupAllocatedHyperNodeInNextSession/no_other_pod_is_waiting (0.00s)
    --- PASS: TestAllocateSubGroupAllocatedHyperNodeInNextSession/a_pod_of_a_job_ordered_later_is_waiting (0.00s)
PASS
ok  	volcano.sh/volcano/pkg/scheduler/actions/allocate	0.035s
```

</details>

<details>
<summary>zz_recorder_stale_next_session_test.go</summary>

```go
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
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/client-go/tools/record"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/gang"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// This test describes what the code without the fix does, to show how long the
// wrong record of TestAllocateSubGroupAllocatedHyperNode lasts and what it
// costs. It runs the rack scenario of that test on a scheduler cache that is
// kept for a second session. It is not a regression test: the assertions on
// the first session fail once the wrong record is fixed.
func TestAllocateSubGroupAllocatedHyperNodeInNextSession(t *testing.T) {
	const (
		namespace    = "ns"
		queueName    = "q"
		jobName      = "job"
		otherJobName = "other"
		groupLabel   = "group"
		leftPod      = "group-0-pod-1"
		waitingPod   = "other-pod-1"

		rackTier = 1
		zoneTier = 2
		zone     = "zone"
		rackA    = "rack-a"
		rackB    = "rack-b"
		nodeA    = "node-a"
		nodeB    = "node-b"
	)
	jobID := api.JobID(namespace + "/" + jobName)
	otherJobID := api.JobID(namespace + "/" + otherJobName)

	tests := []struct {
		name string
		// waiting adds a pending 4-CPU pod to the other job, which is ordered
		// after the job. After the second search of the job only rack-b has
		// room for it, and the room is what the left pod of SubGroup 0 needs.
		waiting bool
		// wantLeftPodNode is the node of the left pod after the second session.
		wantLeftPodNode string
	}{
		{name: "no other pod is waiting", wantLeftPodNode: nodeB},
		{name: "a pod of a job ordered later is waiting", waiting: true},
	}

	pod := func(name, group string) *v1.Pod {
		return util.BuildPod(namespace, name, "", v1.PodPending, api.BuildResourceList("2", "2Gi"), jobName,
			map[string]string{groupLabel: group}, nil)
	}
	hyperNode := func(name string, tier int, parent string, memberType topologyv1alpha1.MemberType, members ...string) *api.HyperNodeInfo {
		configs := make([]api.MemberConfig, 0, len(members))
		for _, member := range members {
			configs = append(configs, api.MemberConfig{Name: member, Type: memberType, Selector: "exact"})
		}
		info := api.NewHyperNodeInfo(api.BuildHyperNode(name, tier, configs), api.ParentOpt(parent))
		if memberType == topologyv1alpha1.MemberTypeHyperNode {
			info.Children.Insert(members...)
		}
		return info
	}
	tiers := []conf.Tier{{Plugins: []conf.PluginOption{
		{
			Name:            gang.PluginName,
			EnabledJobOrder: ptr.To(true), EnabledJobReady: ptr.To(true), EnabledJobPipelined: ptr.To(true), EnabledJobStarving: ptr.To(true),
			EnabledSubJobOrder: ptr.To(true), EnabledSubJobReady: ptr.To(true),
		},
		{Name: predicates.PluginName, EnabledPredicate: ptr.To(true)},
		{
			Name:             networktopologyaware.PluginName,
			EnabledNodeOrder: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true), EnabledHyperNodeGradient: ptr.To(true),
		},
	}}}
	allocate := func(ssn *framework.Session) {
		action := New()
		action.Initialize()
		action.Execute(ssn)
		action.UnInitialize()
	}
	findTask := func(t *testing.T, job *api.JobInfo, name string) *api.TaskInfo {
		for _, task := range job.Tasks {
			if task.Name == name {
				return task
			}
		}
		require.FailNow(t, "pod not found", name)
		return nil
	}
	// The left pod and the HyperNode recorded for its SubGroup, in a session or in the cache.
	leftPodState := func(t *testing.T, job *api.JobInfo) (*api.TaskInfo, string) {
		task := findTask(t, job, leftPod)
		return task, job.SubJobs[job.TaskToSubJob[task.UID]].AllocatedHyperNode
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pods := []*v1.Pod{
				pod("group-0-pod-0", "0"),
				pod(leftPod, "0"),
				pod("group-1-pod-0", "1"),
				pod("group-2-pod-0", "2"),
				util.BuildPod(namespace, "other-pod-0", nodeA, v1.PodRunning, api.BuildResourceList("6", "6Gi"), otherJobName, nil, nil),
			}
			if tt.waiting {
				pods = append(pods, util.BuildPod(namespace, waitingPod, "", v1.PodPending, api.BuildResourceList("4", "4Gi"), otherJobName, nil, nil))
			}

			// The cache is built like the one of TestPlacementReconciledAcrossSessions.
			sc := cache.NewCustomMockSchedulerCache("volcano", nil, nil, &util.FakeStatusUpdater{}, nil, &record.FakeRecorder{})
			t.Cleanup(func() { cache.ShutdownMockSchedulerCache(sc) })
			sc.BindFlowChannel = make(chan *cache.BindContext, len(pods))
			sc.AddQueueV1beta1(util.BuildQueue(queueName, 1, nil))
			for _, name := range []string{nodeA, nodeB} {
				require.NoError(t, sc.AddOrUpdateNode(util.BuildNode(name, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}), nil)))
			}
			for _, p := range pods {
				sc.AddPod(p)
			}
			policy := util.BuildSubGroupPolicy("worker", []string{groupLabel}, "hard", rackTier)
			sc.AddPodGroupV1beta1(util.BuildPodGroupWithSubGroupPolicy(jobName, namespace, "", queueName, 2, nil, schedulingv1beta1.PodGroupInqueue, "", 0,
				[]schedulingv1beta1.SubGroupPolicySpec{policy}))
			sc.AddPodGroupV1beta1(util.BuildPodGroup(otherJobName, namespace, queueName, 0, nil, schedulingv1beta1.PodGroupRunning))
			ready := &atomic.Bool{}
			ready.Store(true)
			sc.HyperNodesInfo = api.NewHyperNodesInfoWithCache(api.HyperNodeInfoMap{
				rackA: hyperNode(rackA, rackTier, zone, topologyv1alpha1.MemberTypeNode, nodeA),
				rackB: hyperNode(rackB, rackTier, zone, topologyv1alpha1.MemberTypeNode, nodeB),
				zone:  hyperNode(zone, zoneTier, "", topologyv1alpha1.MemberTypeHyperNode, rackA, rackB),
			}, map[int]sets.Set[string]{rackTier: sets.New(rackA, rackB), zoneTier: sets.New(zone)}, map[string]sets.Set[string]{
				rackA: sets.New(nodeA),
				rackB: sets.New(nodeB),
				zone:  sets.New(nodeA, nodeB),
			}, ready)
			framework.RegisterPluginBuilder(gang.PluginName, gang.New)
			framework.RegisterPluginBuilder(predicates.PluginName, predicates.New)
			framework.RegisterPluginBuilder(networktopologyaware.PluginName, networktopologyaware.New)
			t.Cleanup(framework.CleanupPluginBuilders)
			conf.EnabledActionMap = map[string]bool{New().Name(): true}

			first := framework.OpenSession(sc, tiers, nil)
			allocate(first)
			task, recorded := leftPodState(t, first.Jobs[jobID])
			_, message, _ := first.Jobs[jobID].TaskSchedulingReason(task.UID)
			t.Logf("session 1 after allocate: SubGroup 0 recorded in %q; %s is %s: %s", recorded, leftPod, task.Status, message)
			assert.Equal(t, zone, recorded, "session 1 records SubGroup 0 above its rack")
			assert.Equal(t, api.Pending, task.Status, "session 1 leaves %s", leftPod)
			if tt.waiting {
				waiting := findTask(t, first.Jobs[otherJobID], waitingPod)
				t.Logf("session 1 after allocate: %s is %s on %q", waitingPod, waiting.Status, waiting.NodeName)
				assert.Equal(t, api.Binding, waiting.Status, "session 1 places %s", waitingPod)
				assert.Equal(t, nodeB, waiting.NodeName)
			}
			framework.CloseSession(first)

			_, recorded = leftPodState(t, sc.Jobs[jobID])
			t.Logf("cache after session 1: SubGroup 0 recorded in %q", recorded)
			assert.NotEqual(t, zone, recorded, "the record of session 1 is not written to the cache")

			second := framework.OpenSession(sc, tiers, nil)
			defer framework.CloseSession(second)
			_, recorded = leftPodState(t, second.Jobs[jobID])
			t.Logf("session 2 when opened: SubGroup 0 recorded in %q", recorded)
			assert.Equal(t, rackB, recorded, "session 2 derives the record from the nodes of the pods")
			allocate(second)
			task, recorded = leftPodState(t, second.Jobs[jobID])
			_, message, _ = second.Jobs[jobID].TaskSchedulingReason(task.UID)
			t.Logf("session 2 after allocate: SubGroup 0 recorded in %q; %s is %s on %q: %s", recorded, leftPod, task.Status, task.NodeName, message)
			assert.Equal(t, rackB, recorded)
			if tt.wantLeftPodNode == "" {
				assert.Equal(t, api.Pending, task.Status, "session 2 leaves %s", leftPod)
				return
			}
			assert.Equal(t, api.Binding, task.Status, "session 2 places %s", leftPod)
			assert.Equal(t, tt.wantLeftPodNode, task.NodeName)
		})
	}
}
```

</details>

Root cause and code location:

- `Recorder.SaveSubJobDecision` stores `subJobDecisions[job][hyperNodeForJob][subJob]`
  ([recorder.go#L55-L63](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/recorder.go#L55-L63)). It is called for every SubGroup that is placed in a trial of the job in
  the candidate `hyperNodeForJob`, before it is known whether that candidate is selected:
  [allocate.go#L683](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L683) (`allocateForSubJob`) and [allocate.go#L839](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L839)
  (`allocateFromNomination`).
- Nothing removes entries. The Recorder is created once per execution of the action
  ([allocate.go#L161](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L161)) and has no method that deletes. After a trial `RecoverSubJobStatus` puts back the
  `AllocatedHyperNode` of the SubJobs ([allocate.go#L516](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L516)); the saved decisions stay.
- After a commit the action calls `UpdateDecisionToJob` and pushes the job back when it has pods left
  ([allocate.go#L394-L405](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L394-L405)), so the job is searched again with the same Recorder.
- `UpdateDecisionToJob` applies all entries under the committed candidate, whichever search saved them:
  `for subJobID, hyperNode := range d.subJobDecisions[job.UID][hyperNodeForJob]` sets
  `subJob.AllocatedHyperNode` to the LCA of its value and the entry
  ([recorder.go#L79-L100](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/recorder.go#L79-L100)).
- With a recorded HyperNode above the tier limit, `getHighestAllowedHyperNode` returns
  `allocated hyperNode %s tier is greater than highest allowed tier %d`
  ([network_topology_aware.go#L733-L753](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L733-L753)) and the SubGroup gets no HyperNode
  ([network_topology_aware.go#L339-L347](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L339-L347)).
- Why the record does not last longer than the session in the tests: the pods bound at the commits change
  `TaskPlacementGeneration` of the cached job, so `updateJobInfo` does not copy `AllocatedHyperNode` to the cache
  ([cache.go#L1893-L1904](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/cache/cache.go#L1893-L1904)), and the next session reconciles the record from the nodes of the
  pods ([session.go#L382-L394](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/framework/session.go#L382-L394)).

### Describe the results you received and expected

Received (first case, `highestTierAllowed: 1`):

- SubGroup 0 is recorded in `zone` while its only placed pod is on `node-b` (`rack-b`); SubGroups 1 and 2 are
  recorded in `rack-b` and `rack-a`.
- `group-0-pod-1` is not placed in the session and is `Unschedulable` with
  `subJob ns/job/worker-0: 0/4 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 0/2 (2 networkTopology)`,
  while `node-b` has 4 CPUs free.

Received (second case, `highestTierAllowed: 2`): all four pods are placed (`group-0-pod-0`, `group-0-pod-1` and
`group-1-pod-0` on `node-b`, `group-2-pod-0` on `node-a`); SubGroups 0 and 2 are recorded in `zone`.

Expected (both cases): the four pods are placed in the session as in the second case, and every SubGroup is recorded
in the HyperNode that holds its pods: SubGroups 0 and 1 in `rack-b`, SubGroup 2 in `rack-a`.

### What version of Volcano are you using?

master@2006640ed881e632119eedb9d3fac82819402301

### Any other relevant information

- Kubernetes version and cluster setup: none, **[CLUSTER RUN MISSING]**. The tests are Go unit tests of the package
  `pkg/scheduler/actions/allocate` with the test helpers of the repository (`uthelper.TestCommonStruct` and a mock
  scheduler cache), run with go1.27.3 on linux/amd64.
- Suggested fix: drop the saved decisions of a job when a search of the job begins, so that a commit applies only
  what the committed trial of the current search decided.

  ```diff
  diff --git a/pkg/scheduler/actions/allocate/allocate.go b/pkg/scheduler/actions/allocate/allocate.go
  index 1719db946..745a39276 100644
  --- a/pkg/scheduler/actions/allocate/allocate.go
  +++ b/pkg/scheduler/actions/allocate/allocate.go
  @@ -461,6 +461,10 @@ func (alloc *Action) allocateForJob(job *api.JobInfo, jobWorksheet *JobWorksheet
   	}
   
   	alloc.recorder.SnapshotSubJobStatus(job, jobWorksheet)
  +	// A job that was committed with pods left is searched again in the same
  +	// session. What an earlier search decided must not be applied when this
  +	// search is committed.
  +	alloc.recorder.ClearDecisions(job.UID)
   
   	var failedCandidateRejections []unschedulable.Rejection
   	hyperNodeGradients, gradientStats := ssn.HyperNodeGradientForJobFn(job, hyperNodeToAllocate, api.PurposeAllocate)
  diff --git a/pkg/scheduler/actions/allocate/recorder.go b/pkg/scheduler/actions/allocate/recorder.go
  index 13d95bbe2..0bfd25537 100644
  --- a/pkg/scheduler/actions/allocate/recorder.go
  +++ b/pkg/scheduler/actions/allocate/recorder.go
  @@ -62,6 +62,13 @@ func (d *Recorder) SaveSubJobDecision(job api.JobID, hyperNodeForJob string, sub
   	d.subJobDecisions[job][hyperNodeForJob][subJob] = hyperNodeForSubJob
   }
   
  +// ClearDecisions drops the decisions saved for the job, so that a new search
  +// of the job starts without the decisions of an earlier one.
  +func (d *Recorder) ClearDecisions(job api.JobID) {
  +	delete(d.jobDecisions, job)
  +	delete(d.subJobDecisions, job)
  +}
  +
   func (d *Recorder) UpdateDecisionToJob(job *api.JobInfo, hyperNodes api.HyperNodeInfoMap) {
   	hyperNodeForJob := d.jobDecisions[job.UID]
   	if hyperNodeForJob == "" {
  ```

  With this change on a tree that has the non-test files of `2006640ed`, the test above passes (50 of 50 runs) and
  `go test -count=1 ./pkg/scheduler/actions/allocate/` passes. No other package and no cluster was run with it.
  The change alters the recorded HyperNode only where the present code applies a decision of a trial other than the
  committed one.

  A variant that removes the SubGroup decisions of the job at the end of `UpdateDecisionToJob` also makes the test
  pass (50 of 50 runs; the unit tests of the Recorder pass; the rest of the package was not run with it):

  ```diff
  diff --git a/pkg/scheduler/actions/allocate/recorder.go b/pkg/scheduler/actions/allocate/recorder.go
  index 13d95bbe2..0b9ae2c8d 100644
  --- a/pkg/scheduler/actions/allocate/recorder.go
  +++ b/pkg/scheduler/actions/allocate/recorder.go
  @@ -98,6 +98,9 @@ func (d *Recorder) UpdateDecisionToJob(job *api.JobInfo, hyperNodes api.HyperNod
   			subJob.NominatedHyperNode = ""
   		}
   	}
  +	// The decisions of this search are applied. A later search of the job in
  +	// the same session must not find them, nor those of the trials given up.
  +	delete(d.subJobDecisions, job.UID)
   }
   
   func (d *Recorder) SnapshotSubJobStatus(job *api.JobInfo, worksheet *JobWorksheet) {
  ```

- Search for duplicates on 2026-11-30 in issues and pull requests of `volcano-sh/volcano`: the queries
  `UpdateDecisionToJob`, `SaveSubJobDecision`, `subJobDecisions`, `Recorder stale decision subJob`,
  `recorder allocate subJob decision`, `AllocatedHyperNode`, `AllocatedHyperNode subJob wider`,
  `subJob allocatedHyperNode zone rack wrong`, `stale decision allocate hyperNode`,
  `allocated hyperNode greater than highest allowed tier` and
  `subGroup networkTopology hyperNodes available pending minMember elastic` returned no report of this behaviour.
  Related and different: #5514 and #5539 (the job-level HyperNode during a trial when the job and its SubGroups use
  soft topology), #5008 (the `AllocatedHyperNode` of SubJobs rebuilt at scheduler restart), #5440 and #5476
  (`NominatedHyperNode`).
