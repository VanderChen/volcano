// External white-box comparison. Overlay on the two original trees only.
// Baseline uses the P1 test helpers, which do not change scheduler code.
package allocate

import (
	"fmt"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
	sv "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	gta "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	"volcano.sh/volcano/pkg/scheduler/plugins/nodegroup"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	reviewRank   = "hyperNodeRankVerifyEnable"
	reviewTie    = "deterministicTieBreakEnable"
	reviewRecord = "hyperNodeDecisionRecordEnable"
	reviewQueue  = "hyperNodeQueueNodeFilterEnable"
	reviewRetry  = "subJobOrderRetryEnable"
)

var reviewAll = []string{reviewTie, reviewRank, reviewRecord, reviewQueue, reviewRetry, "subGroupJobRankVerifyEnable", "hyperNodeFitBoundEnable"}

func openComparison(t *testing.T, tree *rackTree, pg []*sv.PodGroup, pods []*v1.Pod, q *sv.Queue, keys []string) (*uthelper.TestCommonStruct, *framework.Session) {
	t.Helper()
	tiers := searchTestTiers()
	plugins := searchPluginBuilders(&searchCallbacks{})
	if q == nil {
		q = util.BuildQueue(searchTestQueue, 1, nil)
		plugins[gta.PluginName] = gta.New
		tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: gta.PluginName, EnabledHyperNodeGradient: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true), Arguments: map[string]interface{}{"antiaffinity.usable-region.enable": len(keys) == len(reviewAll)}})
	} else {
		plugins[nodegroup.PluginName] = nodegroup.New
		tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
	}
	test := &uthelper.TestCommonStruct{Plugins: plugins, PodGroups: append(pg, searchTestOccupantGroup()), Pods: pods, Queues: []*sv.Queue{q}}
	tree.applyTo(test)
	var config []conf.Configuration
	if len(keys) > 0 {
		args := map[string]interface{}{}
		for _, key := range keys {
			args[key] = true
		}
		config = []conf.Configuration{{Name: "allocate", Arguments: args}}
	}
	ssn := test.RegisterSession(tiers, config)
	t.Cleanup(test.Close)
	return test, ssn
}

// X has one running member on A and can use A or B. Only B can run Y.
// A peer on A gives just enough of a preferred anti-affinity penalty to
// make the first choice strict, independently of the tie-breaking mode.
func TestAllocateCandidateCompetition(t *testing.T) {
	configs := []struct {
		name string
		keys []string
	}{
		{"off", nil}, {"tie", []string{reviewTie}}, {"rank", []string{reviewRank}},
		{"tieRank", []string{reviewTie, reviewRank}}, {"rankRecord", []string{reviewRank, reviewRecord}},
		{"rankRetry", []string{reviewRank, reviewRetry, reviewRecord}}, {"all", reviewAll},
	}
	for _, testCase := range configs {
		if os.Getenv("REVIEW_BASE") == "1" && len(testCase.keys) > 0 {
			continue
		}
		for _, affinity := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/withDependency=%t", testCase.name, affinity), func(t *testing.T) {
				tree := newRackTree([]int{3}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "20"}))
				for i, n := range tree.nodes {
					n.Labels = map[string]string{"zone": "z"}
					if i != 2 {
						n.Labels["pool"] = "x"
					}
					if i == 0 {
						n.Labels["only"] = "y"
					}
				}
				const a, b, c = 1, 0, 2
				policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{"group"}, "hard", searchTestZoneTier, 2, 2)
				job := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil, sv.PodGroupInqueue, "hard", searchTestZoneTier, []sv.SubGroupPolicySpec{policy})
				peer := util.BuildPodGroup("anchor", searchTestNamespace, searchTestQueue, 1, nil, sv.PodGroupRunning)
				peer.Labels = map[string]string{"app": "peer"}
				job.Spec.TopologyAffinity = &sv.TopologyAffinitySpec{PodGroupAntiAffinity: &sv.PodGroupAntiAffinity{Preferred: []sv.PodGroupAffinityTerm{{
					Weight: 20, TopologyTier: ptr.To(int32(searchTestRackTier)), PodGroupSelector: &metav1.LabelSelector{MatchLabels: peer.Labels},
				}}}}
				one, two := api.BuildResourceList("1", "1Gi"), api.BuildResourceList("2", "2Gi")
				pods := []*v1.Pod{
					util.BuildPod(searchTestNamespace, "anchor-running", rackTreeNode(0, a, 0), v1.PodRunning, api.BuildResourceList("3", "3Gi"), "anchor", nil, nil),
					util.BuildPod(searchTestNamespace, "x-running", rackTreeNode(0, a, 0), v1.PodRunning, one, searchTestJob, map[string]string{"group": "0", searchTestRoleLabel: "x"}, map[string]string{"pool": "x"}),
					util.BuildPod(searchTestNamespace, "x-restored", "", v1.PodPending, one, searchTestJob, map[string]string{"group": "0", searchTestRoleLabel: "x", "component": "leader"}, map[string]string{"pool": "x"}),
				}
				for i := 0; i < 2; i++ {
					p := util.BuildPod(searchTestNamespace, fmt.Sprintf("y-%d", i), "", v1.PodPending, two, searchTestJob, map[string]string{"group": "1", searchTestRoleLabel: "y"}, map[string]string{"only": "y"})
					if affinity {
						p.Spec.Affinity = &v1.Affinity{PodAffinity: &v1.PodAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []v1.PodAffinityTerm{{
							LabelSelector: &metav1.LabelSelector{MatchLabels: map[string]string{"component": "leader"}}, TopologyKey: "zone",
						}}}}
					}
					pods = append(pods, p)
				}
				pods = append(pods, searchTestOccupants(0, b, []int{4})...)
				pods = append(pods, searchTestOccupants(0, c, []int{5})...)
				test, ssn := openComparison(t, tree, []*sv.PodGroup{job, peer}, pods, nil, testCase.keys)
				j := ssn.Jobs[searchTestJobID()]
				for _, sj := range j.SubJobs {
					if len(sj.Tasks) != 2 || sj.ReadyTaskNum() != 1 {
						continue
					}
					for _, indices := range [][]int{{a, b}, {a, b, c}} {
						candidates := map[string][]*api.NodeInfo{}
						for _, idx := range indices {
							r := rackTreeRack(0, idx)
							candidates[r] = ssn.RealNodesList[r]
						}
						score, err := ssn.HyperNodeOrderMapFn(sj, candidates)
						require.NoError(t, err)
						t.Logf("X input %v, by plugin %v", indices, score)
					}
				}
				test.Run([]framework.Action{New()})
				placed := placedNodes(j)
				t.Logf("keys=%v new=%d/3 ready=%t placed=%v fit=%s", testCase.keys, len(placed), ssn.JobReady(j), placed, j.FitError())
				// The placement using A for X and B for Y exists in both cases.
				require.Equal(t, map[string]string{"x-restored": rackTreeNode(0, a, 0), "y-0": rackTreeNode(0, b, 0), "y-1": rackTreeNode(0, b, 0)}, placed)
			})
		}
	}
}

// Same nomination entrypoint and lifecycle boundary as TestAllocateQueueNodeFilterNomination.
// Real nodegroup plugin and queue annotation. The limit is shared by two nodes.
func TestAllocateNominatedNodeGroupLimit(t *testing.T) {
	for _, tc := range []struct {
		name         string
		nominated    bool
		eligibleRack int
		keys         []string
	}{
		{"ordinary", false, 1, nil}, {"ordinaryFilter", false, 1, []string{reviewQueue}},
		{"second", true, 1, nil}, {"secondFilter", true, 1, []string{reviewQueue}},
		{"secondAll", true, 1, reviewAll}, {"first", true, 0, nil},
	} {
		if os.Getenv("REVIEW_BASE") == "1" && len(tc.keys) > 0 {
			continue
		}
		t.Run(tc.name, func(t *testing.T) {
			tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			for _, n := range tree.nodes {
				group := "other"
				if tree.rackOfNode[n.Name] == rackTreeRack(0, tc.eligibleRack) {
					group = "team"
				}
				n.Labels = map[string]string{sv.NodeGroupNameKey: group}
			}
			q := util.BuildQueue(searchTestQueue, 1, nil)
			q.Spec.Affinity = &sv.Affinity{NodeGroupAffinity: &sv.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{"team"}}}
			q.Annotations = map[string]string{sv.NodeGroupResourceLimitsAnnotationKey: `{"team":{"cpu":"8"}}`}
			pg, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
			if tc.nominated {
				for i, p := range pods {
					p.Status.NominatedNodeName = rackTreeNode(0, tc.eligibleRack, i)
				}
			}
			test, ssn := openComparison(t, tree, []*sv.PodGroup{pg}, pods, q, tc.keys)
			job := ssn.Jobs[searchTestJobID()]
			if tc.nominated {
				job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode = rackTreeRack(0, tc.eligibleRack)
			}
			test.Run([]framework.Action{New()})
			used := 0.0
			for _, n := range ssn.Nodes {
				if n.Node.Labels[sv.NodeGroupNameKey] == "team" {
					used += n.Used.MilliCPU
				}
			}
			t.Logf("keys=%v team_mCPU=%.0f/8000 ready=%t new=%v fit=%s", tc.keys, used, ssn.JobReady(job), placedNodes(job), job.FitError())
			require.LessOrEqual(t, used, 8000.0, "team CPU limit must hold after allocate")
			require.Empty(t, placedNodes(job), "gang of two cannot fit this queue's node group")
		})
	}
}
