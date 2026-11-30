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
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/api"
)

// This file tells which subJobs of a job are of the same kind for the retry
// with other orders of the subJobs (order_retry.go).
//
// Two subJobs are of the same kind when they come from the same SubGroup
// policy, have as many tasks to place, and their tasks are the same to the
// scheduler, one for one in the order in which they are handled. The order
// counts: of two subJobs with a large and a small task, the one that places
// its small task first can give away the only node the large one fits. The
// retry takes subJobs of a kind to be
// interchangeable: it promotes them together and tries the orders that differ
// only in which of them comes where once.
//
// Taking two subJobs for the same kind when they are not skips a trial that
// was due, so a subJob is a kind of its own wherever that is in doubt: when
// one of its tasks depends on other pods or on objects of its own, when the
// subJob has tasks that are placed already, and for every subJob when a plugin
// that filters or scores has not declared what it reads of a pod.
//
// SubJobs of a kind are still not interchangeable in every case. Among nodes
// that score the same, a task chooses by its tie order, which is its own, so a
// trial can end differently with another subJob of the kind first. The retry
// then misses a placement that it would find with every subJob as a kind of
// its own (TestAllocateOrderRetryTriesInterchangeableOrdersOnce).

// podKeysRead are the label keys and the annotation keys of a pod that
// something reads to decide where a pod is placed. Two pods are compared by
// these keys only: the labels and annotations a controller writes for each pod,
// such as an index, would make every pod differ from every other.
type podKeysRead struct {
	labels      sets.Set[string]
	annotations sets.Set[string]
	// complete is false when a plugin that filters or scores has not
	// declared what it reads: every subJob is then a kind of its own.
	complete bool
}

// keysRead returns the keys of the session, which are collected once, for the
// first retry of the session:
//
//   - the keys the plugins declare (Session.PodMetadataKeysRead);
//   - the label keys that the label selectors of the pods read: the terms of
//     pod affinity and anti-affinity, required and preferred, with
//     matchLabelKeys and mismatchLabelKeys, and the topology spread
//     constraints with matchLabelKeys, of the tasks of the jobs and of the pods
//     on the nodes;
//   - the label keys of the selectors of the Services, ReplicationControllers,
//     ReplicaSets and StatefulSets: a pod without topology spread constraints
//     is spread by the default constraints, which count the pods these select.
func (alloc *Action) keysRead() *podKeysRead {
	if alloc.podKeys != nil {
		return alloc.podKeys
	}
	ssn := alloc.session
	keys := &podKeysRead{}
	keys.labels, keys.annotations, keys.complete = ssn.PodMetadataKeysRead()
	if !keys.complete {
		klog.V(4).InfoS("A plugin that filters or scores does not declare the pod labels and annotations it reads; every subJob is a kind of its own in the retry with other orders")
		alloc.podKeys = keys
		return keys
	}
	for _, job := range ssn.Jobs {
		for _, task := range job.Tasks {
			insertSelectorKeysOfPod(keys.labels, task.Pod)
		}
	}
	for _, node := range ssn.Nodes {
		for _, task := range node.Tasks {
			insertSelectorKeysOfPod(keys.labels, task.Pod)
		}
	}
	alloc.insertDefaultSpreadSelectorKeys(keys.labels)
	alloc.podKeys = keys
	return keys
}

func insertSelectorKeys(keys sets.Set[string], selector *metav1.LabelSelector) {
	if selector == nil {
		return
	}
	for key := range selector.MatchLabels {
		keys.Insert(key)
	}
	for _, expression := range selector.MatchExpressions {
		keys.Insert(expression.Key)
	}
}

func insertSelectorKeysOfPod(keys sets.Set[string], pod *v1.Pod) {
	if pod == nil {
		return
	}
	term := func(term *v1.PodAffinityTerm) {
		insertSelectorKeys(keys, term.LabelSelector)
		keys.Insert(term.MatchLabelKeys...)
		keys.Insert(term.MismatchLabelKeys...)
	}
	terms := func(required []v1.PodAffinityTerm, preferred []v1.WeightedPodAffinityTerm) {
		for i := range required {
			term(&required[i])
		}
		for i := range preferred {
			term(&preferred[i].PodAffinityTerm)
		}
	}
	if affinity := pod.Spec.Affinity; affinity != nil {
		if podAffinity := affinity.PodAffinity; podAffinity != nil {
			terms(podAffinity.RequiredDuringSchedulingIgnoredDuringExecution, podAffinity.PreferredDuringSchedulingIgnoredDuringExecution)
		}
		if podAntiAffinity := affinity.PodAntiAffinity; podAntiAffinity != nil {
			terms(podAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution, podAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution)
		}
	}
	for i := range pod.Spec.TopologySpreadConstraints {
		insertSelectorKeys(keys, pod.Spec.TopologySpreadConstraints[i].LabelSelector)
		keys.Insert(pod.Spec.TopologySpreadConstraints[i].MatchLabelKeys...)
	}
}

// insertDefaultSpreadSelectorKeys adds the label keys of the selectors that
// the default topology spread constraints read. The predicates and the
// nodeorder plugins run the PodTopologySpread plugin with the system defaults,
// which builds the selector for a pod from the Services,
// ReplicationControllers, ReplicaSets and StatefulSets that select it, read
// from the informers of the scheduler cache. They are read from the same
// informers here, so they hold what the plugin sees: an informer the cache
// does not run holds nothing for the plugin either.
func (alloc *Action) insertDefaultSpreadSelectorKeys(keys sets.Set[string]) {
	factory := alloc.session.InformerFactory()
	if factory == nil {
		return
	}
	everything := labels.Everything()
	if services, err := factory.Core().V1().Services().Lister().List(everything); err == nil {
		for _, service := range services {
			for key := range service.Spec.Selector {
				keys.Insert(key)
			}
		}
	}
	if controllers, err := factory.Core().V1().ReplicationControllers().Lister().List(everything); err == nil {
		for _, controller := range controllers {
			for key := range controller.Spec.Selector {
				keys.Insert(key)
			}
		}
	}
	if replicaSets, err := factory.Apps().V1().ReplicaSets().Lister().List(everything); err == nil {
		for _, replicaSet := range replicaSets {
			insertSelectorKeys(keys, replicaSet.Spec.Selector)
		}
	}
	if statefulSets, err := factory.Apps().V1().StatefulSets().Lister().List(everything); err == nil {
		for _, statefulSet := range statefulSets {
			insertSelectorKeys(keys, statefulSet.Spec.Selector)
		}
	}
}

// subJobKinds returns the kind of every subJob of the queue, as the number of
// the kind among the kinds of the queue: what tells a kind is long, and the
// kinds are compared for every candidate of the job.
func (alloc *Action) subJobKinds(queue []*api.SubJobInfo, jobWorksheet *JobWorksheet) map[api.SubJobID]string {
	keys := alloc.keysRead()
	kinds := make(map[api.SubJobID]string, len(queue))
	numbers := map[string]string{}
	for _, subJob := range queue {
		kind := subJobKind(subJob, jobWorksheet.subJobWorksheets[subJob.UID], keys)
		number, found := numbers[kind]
		if !found {
			number = strconv.Itoa(len(numbers))
			numbers[kind] = number
		}
		kinds[subJob.UID] = number
	}
	return kinds
}

// kindOfItsOwn is the kind of a subJob that is compared with no other.
func kindOfItsOwn(subJob *api.SubJobInfo) string {
	return "subJob/" + string(subJob.UID)
}

// subJobKind returns the kind of the subJob: its policy and what its tasks to
// place are to the scheduler, in the order in which the worksheet hands them
// out. The subJob is a kind of its own when what the plugins read is not
// known, when it is placed in part already, with tasks that run or are
// allocated or with a HyperNode it was nominated to, and when one of its tasks
// is compared with no other.
func subJobKind(subJob *api.SubJobInfo, worksheet *SubJobWorksheet, keys *podKeysRead) string {
	if !keys.complete || worksheet == nil || worksheet.tasks == nil {
		return kindOfItsOwn(subJob)
	}
	if subJob.AllocatedHyperNode != "" || subJob.NominatedHyperNode != "" || worksheet.tasks.Len() != len(subJob.Tasks) {
		return kindOfItsOwn(subJob)
	}
	tasks := worksheet.tasks.Clone()
	kindsOfTasks := make([]string, 0, tasks.Len())
	for !tasks.Empty() {
		kind, comparable := taskKind(tasks.Pop().(*api.TaskInfo), keys)
		if !comparable {
			return kindOfItsOwn(subJob)
		}
		kindsOfTasks = append(kindsOfTasks, kind)
	}
	return fmt.Sprintf("policy/%s/%s", subJob.GID, strings.Join(kindsOfTasks, "\n"))
}

// taskKind returns what the scheduler looks at when it places the task: two
// tasks with the same kind are filtered and scored alike. It follows the pod
// signature of the kube-scheduler (KEP-5598), with the priority and the role
// of the task, which Volcano orders and counts by, and with the labels and
// annotations that are read only (see podKeysRead).
//
// A task is not comparable when where it goes depends on other pods or on
// objects of its own: pod affinity or anti-affinity, topology spread
// constraints, a PersistentVolumeClaim, a ResourceClaim, or a node it was
// nominated to.
//
// Two things that a plugin can read of a pod are not in the kind. The
// requests are those of the pod in all: the resource scores of the
// kube-scheduler count a default for a container without requests, so two
// pods that divide the same requests among their containers differently can
// score differently. And the NodeDeclaredFeatures filter, which is off by
// default, derives what a node must support from fields of the pod spec that
// are not listed here.
func taskKind(task *api.TaskInfo, keys *podKeysRead) (kind string, comparable bool) {
	pod := task.Pod
	if pod == nil {
		return "", false
	}
	spec := &pod.Spec
	if pod.Status.NominatedNodeName != "" || len(spec.ResourceClaims) > 0 || len(spec.TopologySpreadConstraints) > 0 {
		return "", false
	}
	if spec.Affinity != nil && (spec.Affinity.PodAffinity != nil || spec.Affinity.PodAntiAffinity != nil) {
		return "", false
	}
	// The sources of the volumes, without their names: the name of a
	// projected volume differs from pod to pod.
	volumes := make([]v1.VolumeSource, 0, len(spec.Volumes))
	for _, volume := range spec.Volumes {
		if volume.PersistentVolumeClaim != nil || volume.Ephemeral != nil {
			return "", false
		}
		volumes = append(volumes, volume.VolumeSource)
	}
	var hostPorts, images []string
	for _, containers := range [][]v1.Container{spec.InitContainers, spec.Containers} {
		for _, container := range containers {
			images = append(images, container.Image)
			for _, port := range container.Ports {
				if port.HostPort != 0 {
					hostPorts = append(hostPorts, fmt.Sprintf("%s/%s/%d", port.HostIP, port.Protocol, port.HostPort))
				}
			}
		}
	}
	sort.Strings(hostPorts)
	sort.Strings(images)
	var nodeAffinity *v1.NodeAffinity
	if spec.Affinity != nil {
		nodeAffinity = spec.Affinity.NodeAffinity
	}
	read := func(all map[string]string, keys sets.Set[string]) map[string]string {
		values := map[string]string{}
		for key, value := range all {
			if keys.Has(key) {
				values[key] = value
			}
		}
		return values
	}
	// Not the node of the pod: a trial writes it, and a trial that is given
	// up leaves it. The requests are those of the task, which it is fitted
	// and accounted by; whether it is best-effort follows from them, and
	// whether it is gated from its scheduling gates.
	encoded, err := json.Marshal(struct {
		Request             string
		Role                string
		Priority            int32
		Preemptable         bool
		RevocableZone       string
		Numa                string
		QueueAllocationGate bool
		SchedulerName       string
		SchedulingGates     []v1.PodSchedulingGate
		NodeSelector        map[string]string
		NodeAffinity        *v1.NodeAffinity
		Tolerations         []v1.Toleration
		HostNetwork         bool
		HostPorts, Images   []string
		Volumes             []v1.VolumeSource
		Labels, Annotations map[string]string
	}{
		Request: task.InitResreq.String(),
		Role:    task.TaskRole, Priority: task.Priority,
		Preemptable: task.Preemptable, RevocableZone: task.RevocableZone, Numa: fmt.Sprintf("%+v", task.NumaInfo),
		QueueAllocationGate: api.HasQueueAllocationGateAnnotation(pod),
		SchedulerName:       spec.SchedulerName, SchedulingGates: spec.SchedulingGates,
		NodeSelector: spec.NodeSelector, NodeAffinity: nodeAffinity, Tolerations: spec.Tolerations,
		HostNetwork: spec.HostNetwork, HostPorts: hostPorts, Images: images, Volumes: volumes,
		Labels: read(pod.Labels, keys.labels), Annotations: read(pod.Annotations, keys.annotations),
	})
	if err != nil {
		return "", false
	}
	return string(encoded), true
}
