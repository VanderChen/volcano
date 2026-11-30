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
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	fwk "k8s.io/kube-scheduler/framework"
	"k8s.io/kubernetes/pkg/features"
	"k8s.io/utils/ptr"

	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/metrics"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// The retry with other orders of the SubGroups takes two SubGroups for the
// same kind when they come from one policy, have as many pods to place, and
// their pods are the same to the scheduler. What differs between pods without
// being read by anything, such as an index a controller writes, does not tell
// them apart.
//
// The job has two SubGroups of one policy, each with one pod. The rows change
// the pod of the second SubGroup, both pods, or what else is in the session,
// and tell how many kinds the SubGroups are then.
func TestAllocateOrderRetryKinds(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.DynamicResourceAllocation, true)
	const rank = "rank"
	// scenario is what a row can change: the pods of the two SubGroups, the
	// other pods of the session, what the plugin that counts the callbacks
	// declares to read, and the session before the kinds are told.
	type scenario struct {
		pods      [2]*v1.Pod
		others    []*v1.Pod
		callbacks *searchCallbacks
		prepare   func(ssn *framework.Session)
		// size is the number of pods a SubGroup is placed with.
		size int32
		// claims are the ResourceClaims of the session, and volumeClaims its
		// PersistentVolumeClaims. A pod whose claim is not known yet is
		// added to the scheduler cache again later.
		claims       []*resourcev1.ResourceClaim
		volumeClaims []*v1.PersistentVolumeClaim
		// otherPolicy puts the second SubGroup under a policy of its own.
		otherPolicy bool
	}
	annotate := func(pod *v1.Pod, key, value string) {
		if pod.Annotations == nil {
			pod.Annotations = map[string]string{}
		}
		pod.Annotations[key] = value
	}
	second := func(change func(pod *v1.Pod)) func(*scenario) {
		return func(s *scenario) { change(s.pods[1]) }
	}
	both := func(change func(pod *v1.Pod)) func(*scenario) {
		return func(s *scenario) {
			change(s.pods[0])
			change(s.pods[1])
		}
	}
	// ranked gives the pods of the SubGroups different values of a label.
	ranked := func(s *scenario) {
		s.pods[0].Labels[rank], s.pods[1].Labels[rank] = "0", "1"
	}
	// reads returns a term of pod affinity whose selector reads the label.
	reads := func(key string) v1.PodAffinityTerm {
		return v1.PodAffinityTerm{
			TopologyKey:   v1.LabelHostname,
			LabelSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{{Key: key, Operator: metav1.LabelSelectorOpExists}}},
		}
	}
	// withRunningPods has each SubGroup placed with two pods, of which one
	// runs.
	withRunningPods := func(s *scenario) {
		s.size = 2
		for group := range s.pods {
			pod := retryTestPod("running-"+string(rune('a'+group)), retryTestWorkers, group, "1", "")
			pod.Spec.NodeName, pod.Status.Phase = rackTreeNode(0, 1, 0), v1.PodRunning
			s.others = append(s.others, pod)
		}
	}
	// running returns a pod of another job that runs on the first node.
	running := func() *v1.Pod {
		return searchTestOccupant(rackTreeNode(0, 0, 0), api.BuildResourceList("1", "1Gi"))
	}
	tests := []struct {
		name      string
		change    func(s *scenario)
		wantKinds int
	}{
		{name: "pods that are the same", wantKinds: 1},
		{name: "a label that nothing reads", change: ranked, wantKinds: 1},
		{
			name: "the index that a controller writes to every pod",
			change: func(s *scenario) {
				for i, pod := range s.pods {
					index := string(rune('0' + i))
					pod.Labels[batch.TaskIndex] = index
					annotate(pod, batch.TaskIndex, index)
				}
			},
			wantKinds: 1,
		},
		{
			name: "another owner",
			change: second(func(pod *v1.Pod) {
				pod.OwnerReferences = []metav1.OwnerReference{{APIVersion: "apps/v1", Kind: "StatefulSet", Name: "other", UID: "other"}}
			}),
			wantKinds: 1,
		},
		{
			name: "other requests",
			change: second(func(pod *v1.Pod) {
				pod.Spec.Containers[0].Resources.Requests = api.BuildResourceList("2", "1Gi")
			}),
			wantKinds: 2,
		},
		{
			name:      "a node selector",
			change:    second(func(pod *v1.Pod) { pod.Spec.NodeSelector = map[string]string{retryTestPoolLabel: "a"} }),
			wantKinds: 2,
		},
		{
			name: "a node affinity",
			change: second(func(pod *v1.Pod) {
				pod.Spec.Affinity = &v1.Affinity{NodeAffinity: &v1.NodeAffinity{
					PreferredDuringSchedulingIgnoredDuringExecution: []v1.PreferredSchedulingTerm{{
						Weight: 1,
						Preference: v1.NodeSelectorTerm{MatchExpressions: []v1.NodeSelectorRequirement{
							{Key: retryTestPoolLabel, Operator: v1.NodeSelectorOpExists},
						}},
					}},
				}}
			}),
			wantKinds: 2,
		},
		{
			name: "a toleration",
			change: second(func(pod *v1.Pod) {
				pod.Spec.Tolerations = []v1.Toleration{{Key: "maintenance", Operator: v1.TolerationOpExists}}
			}),
			wantKinds: 2,
		},
		{
			name: "a host port",
			change: second(func(pod *v1.Pod) {
				pod.Spec.Containers[0].Ports = []v1.ContainerPort{{HostPort: 8080, ContainerPort: 8080}}
			}),
			wantKinds: 2,
		},
		{
			name:      "another image",
			change:    second(func(pod *v1.Pod) { pod.Spec.Containers[0].Image = "other" }),
			wantKinds: 2,
		},
		{
			name: "a volume from another source",
			change: second(func(pod *v1.Pod) {
				pod.Spec.Volumes = []v1.Volume{{Name: "data", VolumeSource: v1.VolumeSource{HostPath: &v1.HostPathVolumeSource{Path: "/data"}}}}
			}),
			wantKinds: 2,
		},
		{
			// The names of the volumes differ from pod to pod; their source
			// is the same.
			name: "volumes from one source under other names",
			change: func(s *scenario) {
				for i, pod := range s.pods {
					pod.Spec.Volumes = []v1.Volume{{
						Name:         "kube-api-access-" + string(rune('a'+i)),
						VolumeSource: v1.VolumeSource{EmptyDir: &v1.EmptyDirVolumeSource{}},
					}}
				}
			},
			wantKinds: 1,
		},
		{
			name: "an init container with another image",
			change: func(s *scenario) {
				for i, pod := range s.pods {
					pod.Spec.InitContainers = []v1.Container{{Name: "init", Image: "init:" + strconv.Itoa(i)}}
				}
			},
			wantKinds: 2,
		},
		{
			name:      "another priority",
			change:    second(func(pod *v1.Pod) { pod.Spec.Priority = ptr.To(int32(100)) }),
			wantKinds: 2,
		},
		{
			name:      "another role",
			change:    second(func(pod *v1.Pod) { annotate(pod, batch.TaskSpecKey, "other") }),
			wantKinds: 2,
		},
		{
			// Both pods are in the revocable zone, so that they differ in
			// nothing else.
			name: "a pod that cannot be preempted",
			change: func(s *scenario) {
				annotate(s.pods[0], schedulingv1beta1.RevocableZone, "*")
				annotate(s.pods[1], schedulingv1beta1.RevocableZone, "*")
				annotate(s.pods[1], schedulingv1beta1.PodPreemptable, "false")
			},
			wantKinds: 2,
		},
		{
			name:      "a pod of the revocable zone",
			change:    second(func(pod *v1.Pod) { annotate(pod, schedulingv1beta1.RevocableZone, "*") }),
			wantKinds: 2,
		},
		{
			name:      "another NUMA policy",
			change:    second(func(pod *v1.Pod) { annotate(pod, schedulingv1beta1.NumaPolicyKey, "single-numa-node") }),
			wantKinds: 2,
		},
		{
			name:      "the annotation that opens the queue allocation gate",
			change:    second(func(pod *v1.Pod) { annotate(pod, schedulingv1beta1.QueueAllocationGateKey, "true") }),
			wantKinds: 2,
		},
		{
			// A pod behind this gate alone is among the pods to place; a pod
			// behind another gate is not.
			name: "the scheduling gate of the queue allocation",
			change: second(func(pod *v1.Pod) {
				pod.Spec.SchedulingGates = []v1.PodSchedulingGate{{Name: schedulingv1beta1.QueueAllocationGateKey}}
			}),
			wantKinds: 2,
		},
		{
			name:      "another scheduler name",
			change:    second(func(pod *v1.Pod) { pod.Spec.SchedulerName = "other" }),
			wantKinds: 2,
		},
		{
			name:      "the host network",
			change:    second(func(pod *v1.Pod) { pod.Spec.HostNetwork = true }),
			wantKinds: 2,
		},
		{
			name: "a label that a plugin declares to read",
			change: func(s *scenario) {
				ranked(s)
				s.callbacks.labelsRead = []string{rank}
			},
			wantKinds: 2,
		},
		{
			name: "an annotation that a plugin declares to read",
			change: func(s *scenario) {
				annotate(s.pods[0], rank, "0")
				annotate(s.pods[1], rank, "1")
				s.callbacks.annotationsRead = []string{rank}
			},
			wantKinds: 2,
		},
		{
			name: "an annotation that nothing reads",
			change: func(s *scenario) {
				annotate(s.pods[0], rank, "0")
				annotate(s.pods[1], rank, "1")
			},
			wantKinds: 1,
		},
		{
			name: "a label that a term of pod anti-affinity of a pod that runs reads",
			change: func(s *scenario) {
				ranked(s)
				other := running()
				other.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
					PreferredDuringSchedulingIgnoredDuringExecution: []v1.WeightedPodAffinityTerm{{Weight: 1, PodAffinityTerm: reads(rank)}},
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			// The pod is in the session with its job only, on no node.
			name: "a label that a term of pod anti-affinity of a pod that is pending reads",
			change: func(s *scenario) {
				ranked(s)
				other := running()
				other.Spec.NodeName, other.Status.Phase = "", v1.PodPending
				other.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{reads(rank)},
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			// The pod is in the session with its node only: its PodGroup
			// is not known.
			name: "a label that a term of pod anti-affinity of a pod that runs without a job reads",
			change: func(s *scenario) {
				ranked(s)
				other := util.BuildPod(searchTestNamespace, "stray", rackTreeNode(0, 0, 0), v1.PodRunning, api.BuildResourceList("1", "1Gi"),
					"no-such-group", nil, nil)
				other.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{reads(rank)},
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			name: "a label that a term of pod affinity lists among its mismatchLabelKeys",
			change: func(s *scenario) {
				ranked(s)
				other := running()
				term := reads("app")
				term.MismatchLabelKeys = []string{rank}
				other.Spec.Affinity = &v1.Affinity{PodAffinity: &v1.PodAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{term},
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			name: "a label that a topology spread constraint lists among its matchLabelKeys",
			change: func(s *scenario) {
				ranked(s)
				other := running()
				other.Spec.TopologySpreadConstraints = []v1.TopologySpreadConstraint{{
					MaxSkew: 1, TopologyKey: v1.LabelHostname, WhenUnsatisfiable: v1.ScheduleAnyway,
					LabelSelector: reads("app").LabelSelector, MatchLabelKeys: []string{rank},
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			name: "a label that a term of pod affinity lists among its matchLabelKeys",
			change: func(s *scenario) {
				ranked(s)
				other := running()
				term := reads("app")
				term.MatchLabelKeys = []string{rank}
				other.Spec.Affinity = &v1.Affinity{PodAffinity: &v1.PodAffinity{
					RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{term},
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			name: "a label that a topology spread constraint of a pod that runs reads",
			change: func(s *scenario) {
				ranked(s)
				other := running()
				other.Spec.TopologySpreadConstraints = []v1.TopologySpreadConstraint{{
					MaxSkew: 1, TopologyKey: v1.LabelHostname, WhenUnsatisfiable: v1.ScheduleAnyway,
					LabelSelector: reads(rank).LabelSelector,
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			// The label that tells the SubGroups of the policy apart is like
			// any other: with a selector that reads it they cannot change
			// places.
			name: "the label of the SubGroups of the policy, which a term of a pod that runs reads",
			change: func(s *scenario) {
				other := running()
				other.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
					PreferredDuringSchedulingIgnoredDuringExecution: []v1.WeightedPodAffinityTerm{{Weight: 1, PodAffinityTerm: reads(tieTestGroupLabel)}},
				}}
				s.others = append(s.others, other)
			},
			wantKinds: 2,
		},
		{
			// The default topology spread constraints count the pods that
			// the Services select.
			name: "a label that the selector of a Service reads",
			change: func(s *scenario) {
				ranked(s)
				s.prepare = func(ssn *framework.Session) {
					service := &v1.Service{
						ObjectMeta: metav1.ObjectMeta{Namespace: searchTestNamespace, Name: "service"},
						Spec:       v1.ServiceSpec{Selector: map[string]string{rank: "0"}},
					}
					require.NoError(t, ssn.InformerFactory().Core().V1().Services().Informer().GetIndexer().Add(service))
				}
			},
			wantKinds: 2,
		},
		{
			name: "a label that the selector of a ReplicationController reads",
			change: func(s *scenario) {
				ranked(s)
				s.prepare = func(ssn *framework.Session) {
					controller := &v1.ReplicationController{
						ObjectMeta: metav1.ObjectMeta{Namespace: searchTestNamespace, Name: "controller"},
						Spec:       v1.ReplicationControllerSpec{Selector: map[string]string{rank: "0"}},
					}
					require.NoError(t, ssn.InformerFactory().Core().V1().ReplicationControllers().Informer().GetIndexer().Add(controller))
				}
			},
			wantKinds: 2,
		},
		{
			name: "a label that the selector of a ReplicaSet reads",
			change: func(s *scenario) {
				ranked(s)
				s.prepare = func(ssn *framework.Session) {
					replicaSet := &appsv1.ReplicaSet{
						ObjectMeta: metav1.ObjectMeta{Namespace: searchTestNamespace, Name: "replicaset"},
						Spec:       appsv1.ReplicaSetSpec{Selector: reads(rank).LabelSelector},
					}
					require.NoError(t, ssn.InformerFactory().Apps().V1().ReplicaSets().Informer().GetIndexer().Add(replicaSet))
				}
			},
			wantKinds: 2,
		},
		{
			name: "a label that the selector of a StatefulSet reads",
			change: func(s *scenario) {
				ranked(s)
				s.prepare = func(ssn *framework.Session) {
					statefulSet := &appsv1.StatefulSet{
						ObjectMeta: metav1.ObjectMeta{Namespace: searchTestNamespace, Name: "statefulset"},
						Spec:       appsv1.StatefulSetSpec{Selector: reads(rank).LabelSelector},
					}
					require.NoError(t, ssn.InformerFactory().Apps().V1().StatefulSets().Informer().GetIndexer().Add(statefulSet))
				}
			},
			wantKinds: 2,
		},
		{
			name: "pods with the same pod affinity",
			change: both(func(pod *v1.Pod) {
				pod.Spec.Affinity = &v1.Affinity{PodAffinity: &v1.PodAffinity{
					PreferredDuringSchedulingIgnoredDuringExecution: []v1.WeightedPodAffinityTerm{{Weight: 1, PodAffinityTerm: reads("app")}},
				}}
			}),
			wantKinds: 2,
		},
		{
			name: "pods with the same pod anti-affinity",
			change: both(func(pod *v1.Pod) {
				pod.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
					PreferredDuringSchedulingIgnoredDuringExecution: []v1.WeightedPodAffinityTerm{{Weight: 1, PodAffinityTerm: reads("app")}},
				}}
			}),
			wantKinds: 2,
		},
		{
			name: "pods with the same topology spread constraint",
			change: both(func(pod *v1.Pod) {
				pod.Spec.TopologySpreadConstraints = []v1.TopologySpreadConstraint{{
					MaxSkew: 1, TopologyKey: v1.LabelHostname, WhenUnsatisfiable: v1.ScheduleAnyway,
					LabelSelector: reads("app").LabelSelector,
				}}
			}),
			wantKinds: 2,
		},
		{
			name: "pods with a PersistentVolumeClaim",
			change: func(s *scenario) {
				for _, pod := range s.pods {
					pod.Spec.Volumes = []v1.Volume{{Name: "data", VolumeSource: v1.VolumeSource{
						PersistentVolumeClaim: &v1.PersistentVolumeClaimVolumeSource{ClaimName: "data"},
					}}}
				}
				s.volumeClaims = []*v1.PersistentVolumeClaim{{ObjectMeta: metav1.ObjectMeta{Namespace: searchTestNamespace, Name: "data"}}}
			},
			wantKinds: 2,
		},
		{
			// The claim of an ephemeral volume has the name of the pod and
			// of the volume, and the pod owns it.
			name: "pods with an ephemeral volume",
			change: func(s *scenario) {
				for _, pod := range s.pods {
					pod.Spec.Volumes = []v1.Volume{{Name: "scratch", VolumeSource: v1.VolumeSource{
						Ephemeral: &v1.EphemeralVolumeSource{VolumeClaimTemplate: &v1.PersistentVolumeClaimTemplate{}},
					}}}
					s.volumeClaims = append(s.volumeClaims, &v1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{
						Namespace: searchTestNamespace, Name: pod.Name + "-scratch",
						OwnerReferences: []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID, Controller: ptr.To(true)}},
					}})
				}
			},
			wantKinds: 2,
		},
		{
			name: "pods with a ResourceClaim",
			change: func(s *scenario) {
				for _, pod := range s.pods {
					pod.Spec.ResourceClaims = []v1.PodResourceClaim{{Name: "device", ResourceClaimName: ptr.To("device")}}
					pod.Spec.Containers[0].Resources.Claims = []v1.ResourceClaim{{Name: "device", Request: "device"}}
				}
				s.claims = []*resourcev1.ResourceClaim{util.BuildResourceClaim(searchTestNamespace, "device",
					[]resourcev1.DeviceRequest{util.BuildDeviceRequest("device", "device.example.com", nil, nil, nil)}, nil, nil)}
			},
			wantKinds: 2,
		},
		{
			name:      "pods that were nominated to a node",
			change:    both(func(pod *v1.Pod) { pod.Status.NominatedNodeName = rackTreeNode(0, 1, 0) }),
			wantKinds: 2,
		},
		{
			name: "SubGroups that were nominated to a HyperNode",
			change: func(s *scenario) {
				s.prepare = func(ssn *framework.Session) {
					for _, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
						subJob.NominatedHyperNode = rackTreeRack(0, 1)
					}
				}
			},
			wantKinds: 2,
		},
		{
			name: "SubGroups that are allocated to a HyperNode",
			change: func(s *scenario) {
				s.prepare = func(ssn *framework.Session) {
					for _, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
						subJob.AllocatedHyperNode = rackTreeRack(0, 1)
					}
				}
			},
			wantKinds: 2,
		},
		{
			// Each SubGroup is placed with two pods, of which one runs.
			name:      "SubGroups with a pod that runs already",
			change:    func(s *scenario) { withRunningPods(s) },
			wantKinds: 2,
		},
		{
			name: "SubGroups with a pod that runs already, in no HyperNode that is known",
			change: func(s *scenario) {
				withRunningPods(s)
				s.prepare = func(ssn *framework.Session) {
					for _, subJob := range ssn.Jobs[searchTestJobID()].SubJobs {
						subJob.AllocatedHyperNode = ""
					}
				}
			},
			wantKinds: 2,
		},
		{
			// The first SubGroup has a pod of 1 CPU before a pod of 2 CPUs,
			// the second has them the other way round: the pods are handled
			// by the number at the end of their names. The SubGroup that
			// places its small pod first can give away the only node the
			// other pod fits.
			name: "the same pods in another order",
			change: func(s *scenario) {
				s.size = 2
				s.pods = [2]*v1.Pod{retryTestPod("a-0", retryTestWorkers, 0, "1", ""), retryTestPod("b-0", retryTestWorkers, 1, "2", "")}
				s.others = append(s.others, retryTestPod("a-1", retryTestWorkers, 0, "2", ""), retryTestPod("b-1", retryTestWorkers, 1, "1", ""))
			},
			wantKinds: 2,
		},
		{
			name: "pods that differ from each other, in the same order",
			change: func(s *scenario) {
				s.size = 2
				s.pods = [2]*v1.Pod{retryTestPod("a-0", retryTestWorkers, 0, "1", ""), retryTestPod("b-0", retryTestWorkers, 1, "1", "")}
				s.others = append(s.others, retryTestPod("a-1", retryTestWorkers, 0, "2", ""), retryTestPod("b-1", retryTestWorkers, 1, "2", ""))
			},
			wantKinds: 1,
		},
		{
			// The names give no order, the pods were created together, and
			// the UIDs decide: the first SubGroup handles its pod of 1 CPU
			// first, the second its pod of 2 CPUs.
			name: "the same pods in another order by their UIDs",
			change: func(s *scenario) {
				s.size = 2
				pod := func(name string, group int, cpu, uid string) *v1.Pod {
					pod := retryTestPod(name, retryTestWorkers, group, cpu, "")
					pod.UID = types.UID(uid)
					return pod
				}
				s.pods = [2]*v1.Pod{pod("a-small-0", 0, "1", "1"), pod("b-small-0", 1, "1", "4")}
				s.others = append(s.others, pod("a-large-0", 0, "2", "2"), pod("b-large-0", 1, "2", "3"))
			},
			wantKinds: 2,
		},
		{
			name:      "the same pods under another policy",
			change:    func(s *scenario) { s.otherPolicy = true },
			wantKinds: 2,
		},
		{
			// What that plugin reads of a pod is not known.
			name:      "a plugin that filters and does not declare what it reads",
			change:    func(s *scenario) { s.callbacks.undeclared = true },
			wantKinds: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &scenario{
				pods:      [2]*v1.Pod{retryTestPod("a", retryTestWorkers, 0, "1", ""), retryTestPod("b", retryTestWorkers, 1, "1", "")},
				callbacks: &searchCallbacks{},
				size:      1,
			}
			if tt.change != nil {
				tt.change(s)
			}
			tree, _ := retryTestTree("4", []int{0, 0}, nil)
			policies := []schedulingv1beta1.SubGroupPolicySpec{retryTestPolicy(retryTestWorkers, searchTestRackTier, s.size, 2)}
			if s.otherPolicy {
				// The pods keep their role: only the policy differs.
				const other = "other"
				s.pods[1].Labels[retryTestPolicyLabel] = other
				policies = []schedulingv1beta1.SubGroupPolicySpec{
					retryTestPolicy(retryTestWorkers, searchTestRackTier, s.size, 1), retryTestPolicy(other, searchTestRackTier, s.size, 1),
				}
			}
			fixture := retryTestFixture(tree, retryTestJob(2*s.size, policies...), s.pods[:], s.others)
			test := uthelper.TestCommonStruct{
				Plugins:        searchPluginBuilders(s.callbacks),
				PodGroups:      append(fixture.podGroups, searchTestOccupantGroup()),
				Pods:           fixture.pods,
				Queues:         []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
				ResourceClaims: s.claims,
				PVCs:           s.volumeClaims,
			}
			fixture.tree.applyTo(&test)
			ssn := test.RegisterSession(searchTestTiers(), nil)
			t.Cleanup(test.Close)
			if s.prepare != nil {
				s.prepare(ssn)
			}
			action := newTieTestAction(ssn, searchTestJobID(), 0)
			worksheet := action.organizeJobWorksheet(ssn.Jobs[searchTestJobID()])
			queue := queueOrder(worksheet)
			require.Len(t, queue, 2, "the SubGroups with pods to place")

			kinds := action.subJobKinds(queue, worksheet)

			assert.Len(t, sets.New(kinds[queue[0].UID], kinds[queue[1].UID]), tt.wantKinds)
		})
	}
}

// What the kinds change in the retry. The job of growthFixture has four narrow
// SubGroups of one policy with the same pods: they are of one kind, and one,
// two and all four of them are promoted, in three retries. When something
// tells them apart, or when what a plugin reads of a pod is not known, each is
// a kind of its own: they are promoted one after the other, in four retries,
// as many as it takes without kinds.
func TestAllocateOrderRetryOfSubGroupsOfAKind(t *testing.T) {
	const narrow = 4
	zone := rackTreeZone(0)
	tests := []struct {
		name      string
		callbacks func() *searchCallbacks
		// change changes the pods of the fixture.
		change func(pods []*v1.Pod)
		// wantRetries are the retries in the zone, wantKinds the kinds of
		// the SubGroups, and wantSteps the steps the retry makes at most.
		wantRetries, wantKinds, wantSteps int
	}{
		{
			name:        "the narrow SubGroups are of one kind",
			wantRetries: 3,
			wantKinds:   2,
			wantSteps:   4,
		},
		{
			name:        "a plugin that filters does not declare what it reads of a pod",
			callbacks:   func() *searchCallbacks { return &searchCallbacks{undeclared: true} },
			wantRetries: narrow,
			wantKinds:   narrow + 1,
			wantSteps:   narrow + 1,
		},
		{
			name:        "a plugin declares to read the label that tells the SubGroups apart",
			callbacks:   func() *searchCallbacks { return &searchCallbacks{labelsRead: []string{tieTestGroupLabel}} },
			wantRetries: narrow,
			wantKinds:   narrow + 1,
			wantSteps:   narrow + 1,
		},
		{
			// The term scores nodes; it keeps no pod off a node.
			name: "a term of pod anti-affinity of a pod that runs reads the label that tells the SubGroups apart",
			change: func(pods []*v1.Pod) {
				for _, pod := range pods {
					if pod.Spec.NodeName == "" {
						continue
					}
					pod.Spec.Affinity = &v1.Affinity{PodAntiAffinity: &v1.PodAntiAffinity{
						PreferredDuringSchedulingIgnoredDuringExecution: []v1.WeightedPodAffinityTerm{{Weight: 1, PodAffinityTerm: v1.PodAffinityTerm{
							TopologyKey: v1.LabelHostname,
							LabelSelector: &metav1.LabelSelector{MatchExpressions: []metav1.LabelSelectorRequirement{
								{Key: tieTestGroupLabel, Operator: metav1.LabelSelectorOpExists},
							}},
						}}},
					}}
					return
				}
			},
			wantRetries: narrow,
			wantKinds:   narrow + 1,
			wantSteps:   narrow + 1,
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")
				callbacks := &searchCallbacks{}
				if tt.callbacks != nil {
					callbacks = tt.callbacks()
				}
				fixture := growthFixture(narrow)
				if tt.change != nil {
					tt.change(fixture.pods)
				}

				ssn := fixture.execute(t, callbacks, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				assert.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), 2*(narrow+1), "the job is placed")
				report := readOrderRetryReport(t, logs.take())
				assert.Equal(t, orderRetryEnd{retries: tt.wantRetries, end: metrics.SubJobOrderRetrySucceeded}, report.ends[zone])
				assert.Equal(t, []int{tt.wantKinds}, sets.List(report.kinds))
				assert.Equal(t, tt.wantSteps, report.maxSteps[zone])
			})
		}
	}
}

// twoNodesFixture returns a job whose SubGroups are of one kind and that is
// placed with one of them first and not with the other one first. One rack
// has two nodes, with 6 and 4 CPUs free. Each of the two SubGroups has a
// master of 3 CPUs and a worker of 2 CPUs and needs the rack. The job fits
// with the masters on the first node and the workers on the second, and in no
// other way.
//
// The nodes score the same, and which of them a pod takes is decided by its
// tie order, which is another one for every pod. The pods of the SubGroup
// numbered 1, handled first, take the nodes on which the job fits, and those
// of the other SubGroup have no choice then. The pods of the SubGroup numbered
// 0, handled first, leave no node with 3 CPUs for the master of the other one.
// first is the number of the SubGroup that is handled first.
func twoNodesFixture(first int) searchFixture {
	tree := newRackTree([]int{1}, 2, api.BuildResourceList("6", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	var pods []*v1.Pod
	for group, number := range []int{first, 1 - first} {
		labels := map[string]string{retryTestPolicyLabel: retryTestWorkers, tieTestGroupLabel: strconv.Itoa(group)}
		pods = append(pods,
			searchTestTask(fmt.Sprintf("master-%d", number), "3", "master", labels, nil),
			searchTestTask(fmt.Sprintf("worker-%d", number), "2", "worker", labels, nil))
	}
	return retryTestFixture(tree, retryTestJob(4, retryTestPolicy(retryTestWorkers, searchTestRackTier, 2, 2)), pods,
		searchTestOccupants(0, 0, []int{0, 2}))
}

// Two orders that differ only in which SubGroup of a kind comes where are
// tried once: the retry takes the result of the first for the second. That
// is not always right. Pods that are the same to the scheduler still choose
// differently among nodes that score the same, so a job can fit with one
// SubGroup of a kind first and not with another. Such a job stays where the
// search left it; it would be placed if every SubGroup were a kind of its own.
func TestAllocateOrderRetryTriesInterchangeableOrdersOnce(t *testing.T) {
	rack := rackTreeRack(0, 0)
	onTheirNodes := map[string]string{
		searchTestJob + "-master-0": rackTreeNode(0, 0, 0), searchTestJob + "-master-1": rackTreeNode(0, 0, 0),
		searchTestJob + "-worker-0": rackTreeNode(0, 0, 1), searchTestJob + "-worker-1": rackTreeNode(0, 0, 1),
	}
	tests := []struct {
		name string
		// first is the number of the SubGroup that is handled first.
		first      int
		undeclared bool
		wantNodes  map[string]string
		// wantEnd is how the retry ended in the rack, if it got there.
		wantEnd   *orderRetryEnd
		wantKinds int
	}{
		{
			name:      "the order with the other SubGroup first is not tried",
			wantNodes: map[string]string{},
			wantEnd:   &orderRetryEnd{end: metrics.SubJobOrderRetryPromotedBlocked},
			wantKinds: 1,
		},
		{
			name:       "it is tried when every SubGroup is a kind of its own",
			undeclared: true,
			wantNodes:  onTheirNodes,
			wantEnd:    &orderRetryEnd{retries: 1, end: metrics.SubJobOrderRetrySucceeded},
			wantKinds:  2,
		},
		{
			name:      "the search places the job when it handles the other SubGroup first",
			first:     1,
			wantNodes: onTheirNodes,
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")

				ssn := twoNodesFixture(tt.first).execute(t, &searchCallbacks{undeclared: tt.undeclared},
					append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				assert.Equal(t, tt.wantNodes, placedNodes(ssn.Jobs[searchTestJobID()]))
				report := readOrderRetryReport(t, logs.take())
				if tt.wantEnd == nil {
					assert.Empty(t, report.ends)
					return
				}
				assert.Equal(t, *tt.wantEnd, report.ends[rack])
				assert.Equal(t, []int{tt.wantKinds}, sets.List(report.kinds))
			})
		}
	}
}

// skippedSizeFixture returns a job that is placed with three of its four
// SubGroups of one kind first, and with no other number of them first. One
// zone has four racks of two nodes with 8 CPUs, of which only the first rack
// has room: 8 CPUs on its first node and 6 on its second. The job has four
// SubGroups of one worker of 2 CPUs and, handled after them, two SubGroups of
// one parameter server of 3 CPUs; every SubGroup may use the zone. The job
// fills the rack, with the parameter servers on the second node, or with
// three workers there.
//
// The nodes score the same, and which of them a pod takes is decided by its
// tie order, which is another one for every pod. The order of the search, and
// those with the parameter servers, with them and one worker, and with them
// and two workers first, leave CPUs on both nodes that no pod left can use.
// With the last three workers first, then the parameter servers, then the
// first worker, the job is placed.
func skippedSizeFixture() searchFixture {
	tree := newRackTree([]int{4}, 2, api.BuildResourceList("8", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	occupants := []*v1.Pod{searchTestOccupant(rackTreeNode(0, 0, 1), api.BuildResourceList("2", "1Gi"))}
	for rack, used := range map[int][]int{1: {8, 8}, 2: {8, 7}, 3: {8, 8}} {
		occupants = append(occupants, searchTestOccupants(0, rack, used)...)
	}
	for _, rack := range []int{0, 1, 3} {
		tree.labelRack(0, rack, map[string]string{retryTestPoolLabel: "a"})
	}
	var pods []*v1.Pod
	for group := 0; group < 4; group++ {
		pods = append(pods, retryTestPod(fmt.Sprintf("worker-%d", group), retryTestWorkers, group, "2", "a"))
	}
	for i := 0; i < 2; i++ {
		pods = append(pods, retryTestPod(fmt.Sprintf("ps-%d", i), "ps", 4+i, "3", "a"))
	}
	return retryTestFixture(tree,
		retryTestJob(6, retryTestPolicy(retryTestWorkers, searchTestZoneTier, 1, 4), retryTestPolicy("ps", searchTestZoneTier, 1, 2)), pods, occupants)
}

// When another SubGroup of a kind has no room, the SubGroups of the kind at
// the front are made twice as many, and the numbers in between are not tried.
// A job that fits only with such a number of them first is not placed,
// although it is when every SubGroup is a kind of its own and they move to
// the front one by one.
//
// The retry moves the parameter servers of the job of skippedSizeFixture to
// the front, then the last worker, then the last two. With two workers first
// another one has no room, and all four go first: that is the order of the
// search, by kinds, so it is not tried, and the retry is at its last step.
// The order with three workers first, which places the job, is never made.
func TestAllocateOrderRetrySkipsSizesOfAKind(t *testing.T) {
	rack, zone := rackTreeRack(0, 0), rackTreeZone(0)
	tests := []struct {
		name       string
		undeclared bool
		wantPlaced int
		wantEnds   map[string]orderRetryEnd
		wantKinds  int
		wantSteps  int
	}{
		{
			name: "three of four SubGroups of a kind are not tried first",
			wantEnds: map[string]orderRetryEnd{
				rack: {retries: 4, end: metrics.SubJobOrderRetryStepBound}, zone: {retries: 4, end: metrics.SubJobOrderRetryStepBound},
				framework.ClusterTopHyperNode: {end: orderRetrySameNodes},
			},
			wantKinds: 2,
			wantSteps: 5,
		},
		{
			name:       "they are when every SubGroup is a kind of its own",
			undeclared: true,
			wantPlaced: 6,
			wantEnds:   map[string]orderRetryEnd{rack: {retries: 5, end: metrics.SubJobOrderRetrySucceeded}},
			wantKinds:  6,
			wantSteps:  6,
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")

				ssn := skippedSizeFixture().execute(t, &searchCallbacks{undeclared: tt.undeclared},
					append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				assert.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), tt.wantPlaced)
				report := readOrderRetryReport(t, logs.take())
				assert.Equal(t, tt.wantEnds, report.ends)
				assert.Equal(t, []int{tt.wantKinds}, sets.List(report.kinds))
				assert.Equal(t, tt.wantSteps, report.maxSteps[rack])
			})
		}
	}
}

// With the unschedulable job cache, a job whose SubGroups are all of one kind
// is cached as without the argument: no other order is tried for it, so
// nothing keeps it out of the cache, and it is searched again when the cache
// would search it again without the argument.
//
// One zone has three racks of one node with 8 CPUs: the first is empty, the
// second has 4 CPUs free, and the third is not of the pool the pods select.
// The job must fit the zone and has two SubGroups of one pod of 6 CPUs that
// needs a rack: the first takes the first rack and the second has no room.
// Then the pod that uses the second rack ends. With the fit bound the record
// names the resources and the job is searched again and placed. Without it
// the record of the search names the pod and no node, and the job is left
// out as before, with the argument and without it.
func TestAllocateOrderRetryOfOneKindWakesAsWithout(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	type observed struct {
		record  []unschedulable.Rejection
		leftOut bool
		placed  int
	}
	for _, search := range retryTestSearches {
		t.Run(search.name, func(t *testing.T) {
			logs := collectLogs(t, "4")
			t.Cleanup(framework.CleanupPluginBuilders)
			results := map[bool]observed{}
			for _, retry := range []bool{false, true} {
				tree, occupants := retryTestTree("8", []int{0, 4, 2}, map[int]string{0: "a", 1: "a"})
				fixture := retryTestFixture(tree, retryTestJob(2, retryTestPolicy(retryTestWorkers, searchTestRackTier, 1, 2)), []*v1.Pod{
					retryTestPod("p-0", retryTestWorkers, 0, "6", "a"), retryTestPod("p-1", retryTestWorkers, 1, "6", "a"),
				}, occupants).withMinResources(12, 2)
				fixture.podGroups[0].Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{
					Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(searchTestZoneTier),
				}
				schedulerCache := newTieTestCache(t, fixture.tree, append(fixture.podGroups, searchTestOccupantGroup()), fixture.pods)
				jobCache := unschedulable.NewJobCache(0)
				action := New()
				keys := search.keys
				if retry {
					keys = append([]string{conf.EnableSubJobOrderRetryKey}, keys...)
				}
				// session runs a session and returns whether the cache left
				// the job out of it, what the cache held of the job when the
				// session began, and the number of its pods that are placed.
				session := func() (bool, []unschedulable.Rejection, int) {
					ssn := framework.OpenSession(schedulerCache, searchTestTiers(), searchConfiguration(keys...), framework.WithUnschedulableJobCache(jobCache))
					defer framework.CloseSession(ssn)
					job := ssn.Jobs[searchTestJobID()]
					leftOut, record := job.Skip.Allocate, jobCache.CachedRejections(job)
					action.Execute(ssn)
					for candidate, end := range readOrderRetryReport(t, logs.take()).ends {
						assert.Zero(t, end.retries, "trials of the retry in %s", candidate)
					}
					return leftOut, record, len(placedNodes(job))
				}

				leftOut, _, placed := session()
				require.False(t, leftOut)
				require.Zero(t, placed, "retry=%t", retry)

				leftOut, record, placed := session()
				require.True(t, leftOut, "the job is cached, retry=%t", retry)
				require.NotEmpty(t, record)
				require.Zero(t, placed)

				for _, pod := range fixture.pods {
					if pod.Name == "occupant-"+rackTreeNode(0, 1, 0) {
						schedulerCache.DeletePod(pod)
						jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
					}
				}

				leftOut, _, placed = session()
				results[retry] = observed{record: record, leftOut: leftOut, placed: placed}
				cache.ShutdownMockSchedulerCache(schedulerCache)
			}
			assert.Equal(t, results[false], results[true], "with the argument as without it")
			if slices.Contains(search.keys, conf.EnableHyperNodeFitBoundKey) {
				assert.Equal(t, observed{record: results[true].record, placed: 2}, results[true], "the job is searched again and placed")
			}
		})
	}
}

// podOrderFixture returns a job of two SubGroups that have the same pods, a
// pod of 2 CPUs and a pod of 1 CPU, and need a rack each. The first rack has
// one node with 3 CPUs free; the second has nodes with 2, 1 and 1 CPUs free. A
// SubGroup that handles its pod of 2 CPUs first fits either rack. A SubGroup
// that handles its pod of 1 CPU first fits the second rack only when that pod
// leaves the node with 2 CPUs free, which the pod of b does not.
//
// The pods of a SubGroup are handled by the number at the end of their names:
// a has its pod of 2 CPUs first, and b its pod of 1 CPU when smallFirst is set.
func podOrderFixture(smallFirst bool) searchFixture {
	tree := newRackTree([]int{2}, 3, api.BuildResourceList("4", "64Gi", api.ScalarResource{Name: "pods", Value: "110"}))
	cpus := map[string][2]string{"a": {"2", "1"}, "b": {"2", "1"}}
	if smallFirst {
		cpus["b"] = [2]string{"1", "2"}
	}
	var pods []*v1.Pod
	for group, name := range []string{"a", "b"} {
		labels := map[string]string{retryTestPolicyLabel: retryTestWorkers, tieTestGroupLabel: strconv.Itoa(group)}
		for i, cpu := range cpus[name] {
			role := map[string]string{"2": "large", "1": "small"}[cpu]
			pods = append(pods, searchTestTask(fmt.Sprintf("%s-%d", name, i), cpu, role, labels, nil))
		}
	}
	return retryTestFixture(tree, retryTestJob(4, retryTestPolicy(retryTestWorkers, searchTestRackTier, 2, 2)), pods,
		searchTestOccupants(0, 0, []int{1, 4, 4}), searchTestOccupants(0, 1, []int{2, 3, 3}))
}

// Two SubGroups with the same pods are of one kind only when they handle the
// pods in the same order: the pods of a SubGroup are placed one after the
// other, and a small pod that is placed first can take the only node a large
// one fits. The first rack scores higher, so the SubGroup that is handled
// first takes it.
func TestAllocateOrderRetryOfPodsInAnotherOrder(t *testing.T) {
	zone := rackTreeZone(0)
	rackOf := func(node string) string { return node[:strings.LastIndex(node, "-node-")] }
	tests := []struct {
		name       string
		smallFirst bool
		// wantEnd is how the retry ended in the zone, if the search did not
		// place the job, and wantRacks are the racks of the SubGroups.
		wantEnd   *orderRetryEnd
		wantRacks map[string]string
	}{
		{
			// The search places a in the first rack, and b does not fit the
			// second. With b first, b takes the first rack and a the second.
			name:       "the second SubGroup handles its small pod first",
			smallFirst: true,
			wantEnd:    &orderRetryEnd{retries: 1, end: metrics.SubJobOrderRetrySucceeded},
			wantRacks:  map[string]string{"a": rackTreeRack(0, 1), "b": rackTreeRack(0, 0)},
		},
		{
			name:      "both SubGroups handle their large pod first",
			wantRacks: map[string]string{"a": rackTreeRack(0, 0), "b": rackTreeRack(0, 1)},
		},
	}
	for _, tt := range tests {
		for _, search := range retryTestSearches {
			t.Run(tt.name+"/"+search.name, func(t *testing.T) {
				logs := collectLogs(t, "4")
				callbacks := &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 0): 1000}}

				ssn := podOrderFixture(tt.smallFirst).execute(t, callbacks, append([]string{conf.EnableSubJobOrderRetryKey}, search.keys...)...)

				racks := map[string]string{}
				for pod, node := range placedNodes(ssn.Jobs[searchTestJobID()]) {
					subGroup := strings.TrimPrefix(pod, searchTestJob+"-")[:1]
					require.Contains(t, []string{"", rackOf(node)}, racks[subGroup], "the pods of a SubGroup are in one rack")
					racks[subGroup] = rackOf(node)
				}
				assert.Equal(t, tt.wantRacks, racks)
				assert.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), 4)
				report := readOrderRetryReport(t, logs.take())
				if tt.wantEnd == nil {
					assert.Empty(t, report.ends)
					return
				}
				assert.Equal(t, *tt.wantEnd, report.ends[zone])
				assert.Equal(t, []int{2}, sets.List(report.kinds))
			})
		}
	}
}
