/*
Round-6 behavior probes (customer behavior and regression analyst), UPSTREAM
master d423e427c + round-6 prototype patch. Needs probes/common, history,
nomination, prototype, prototype2.

Scenario (probes/history buildBCScenario): tier-2 domains A=z0, B=z1, C=z2
under the tier-3 root "dc", two single-node racks each. A is occupied by a
matching PodGroup. The target Job has a required PodGroup anti-affinity at
tier 2; one pod fits per node.

BR6-U1: the positive side of the nomination precondition. With the usable
region on, "dc" is a partly excluded container. A pod nominated to a usable
node of that container must still land on it.
BR6-U2: one pod nominated into the excluded domain, the others to usable
nodes.
BR6-U3: the SubJob NominatedHyperNode fast path, usable region off and on.
The test sets SubJobInfo.NominatedHyperNode in the session before allocate
runs; on a cluster gangpreempt / gangreclaim write it.

The default placement of the four pods is worker-0=z2-r01-n0,
worker-1=z2-r00-n0, worker-2=z1-r01-n0, worker-3=z1-r00-n0, so the
nominations below use the opposite mapping; "pods on their nominated node"
then tells whether a nomination was honoured.
*/

package allocate

import (
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func br6Variant(name string) bcVariant {
	for _, v := range bcVariants {
		if strings.HasPrefix(v.name, name) {
			return v
		}
	}
	panic("no variant " + name)
}

func br6OnNominated(placed, nominated map[string]string) int {
	n := 0
	for pod, node := range nominated {
		if placed[pod] == node {
			n++
		}
	}
	return n
}

func br6InA(placed map[string]string) int {
	n := 0
	for _, node := range placed {
		if strings.HasPrefix(node, "z0-") {
			n++
		}
	}
	return n
}

func br6Nominate(tc *uthelper.TestCommonStruct, nominated map[string]string) {
	for _, pod := range tc.Pods {
		if node, found := nominated[pod.Name]; found {
			pod.Status.NominatedNodeName = node
		}
	}
}

// br6FillB occupies both nodes of B with an unrelated, unlabelled PodGroup.
func br6FillB(tc *uthelper.TestCommonStruct) {
	tc.PodGroups = append(tc.PodGroups, util.BuildPodGroup("br6-filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning))
	for i, node := range []string{"z1-r00-n0", "z1-r01-n0"} {
		tc.Pods = append(tc.Pods, ascendPod("br6-filler", "br6-filler-"+string(rune('0'+i)), node, v1.PodRunning, "6",
			map[string]string{"volcano.sh/task-spec": "filler"}))
	}
}

var (
	br6Opposite = map[string]string{"myq-worker-0": "z1-r00-n0", "myq-worker-1": "z1-r01-n0", "myq-worker-2": "z2-r00-n0", "myq-worker-3": "z2-r01-n0"}
	br6Mixed    = map[string]string{"myq-worker-0": "z0-r01-n0", "myq-worker-1": "z1-r01-n0", "myq-worker-2": "z2-r00-n0", "myq-worker-3": "z2-r01-n0"}
)

func TestBehaviorR6U1U2NominatedNodeInUsablePartOfContainer(t *testing.T) {
	t.Logf("| variant | mode | nominations | pods placed | nodes | pods on their nominated node | pods in excluded A |")
	t.Logf("|---|---|---|---|---|---|---|")
	for _, name := range []string{"HB2", "HB4"} {
		v := br6Variant(name)
		for _, mode := range []protoMode{modeExhaustiveDet, modeRankedFit} {
			for _, c := range []struct {
				label     string
				nominated map[string]string
				wantOn    int // -1: not asserted
			}{
				{"none", nil, -1},
				{"U1 all four to usable nodes of B and C, opposite to the default", br6Opposite, 4},
				{"U2 worker-0 to the idle node of A, the rest as in U1", br6Mixed, -1},
			} {
				tc := buildBCScenario(v)
				br6Nominate(tc, c.nominated)
				res, _ := runRound2(t, tc, mode, round2{scope: true}, nil, nil)
				placed := nmPlacement(res, "myq-")
				on, inA := br6OnNominated(placed, c.nominated), br6InA(placed)
				t.Logf("| %s | %s | %s | %d/%d | %s | %d | %d |", name, mode.name, c.label, len(placed), v.pods, nmNodes(placed), on, inA)
				if len(placed) != v.pods {
					t.Errorf("%s/%s/%s: placed %d of %d", name, mode.name, c.label, len(placed), v.pods)
				}
				if inA > 0 {
					t.Errorf("%s/%s/%s: %d pods in the excluded domain", name, mode.name, c.label, inA)
				}
				if c.wantOn >= 0 && on != c.wantOn {
					t.Errorf("%s/%s/%s: %d pods on their nominated node, want %d", name, mode.name, c.label, on, c.wantOn)
				}
			}
		}
	}
}

// br6MinResources sets spec.minResources of the target PodGroup, as the Job
// controller does for a vcjob. Without it FilterGradientsByMinResource keeps
// every Job-level candidate, however small.
func br6MinResources(tc *uthelper.TestCommonStruct, cards string) {
	for _, pg := range tc.PodGroups {
		if pg.Name == "pg-myq" {
			pg.Spec.MinResources = &v1.ResourceList{ascend: resource.MustParse(cards)}
		}
	}
}

func TestBehaviorR6U3NominatedHyperNodeFastPath(t *testing.T) {
	t.Logf("| job | B full | minResources | NominatedHyperNode | nominations | usable region | pods placed | nodes | pods on their nominated node | pods in excluded A | note |")
	t.Logf("|---|---|---|---|---|---|---|---|---|---|---|")
	two := bcVariant{name: "br6-two", feasible: true, pods: 2}
	four := br6Variant("HB2")
	inC1 := map[string]string{"myq-worker-0": "z2-r00-n0", "myq-worker-1": "z2-r01-n0"}
	// both nodes of A have room for one pod (the anchor uses 1 of 8 cards), so
	// only the anti-affinity speaks against this plan
	inA2 := map[string]string{"myq-worker-0": "z0-r00-n0", "myq-worker-1": "z0-r01-n0"}
	inA4 := map[string]string{"myq-worker-0": "z0-r01-n0", "myq-worker-1": "z0-r01-n0", "myq-worker-2": "z0-r01-n0", "myq-worker-3": "z0-r01-n0"}
	cases := []struct {
		label     string
		v         bcVariant
		fillB     bool
		minRes    string
		pinned    string
		nominated map[string]string
		wantOn    int // -1: observation only
		note      string
	}{
		{"2 pods", two, true, "", "", nil, -1, "default with B full"},
		{"2 pods", two, true, "", "z2", inC1, 0, "legal nomination; the racks of B and C are Job-level candidates and are tried before C: the first one that does not cover C drops the nomination"},
		{"2 pods", two, true, "12", "", nil, -1, "default with B full and minResources"},
		{"2 pods", two, true, "12", "z2", inC1, 2, "legal nomination; C is the first Job-level candidate left by the resource filter: honoured"},
		{"2 pods", two, true, "12", "z0", inA2, 0, "nomination into the occupied domain: rejected"},
		{"2 pods", two, true, "12", "z0-r01", inA2, 0, "same, pinned to the rack"},
		{"4 pods (HB2)", four, false, "24", "", nil, -1, "default; with the usable region dc is the only Job-level candidate"},
		{"4 pods (HB2)", four, false, "24", "dc", br6Opposite, 0, "legal under the new reading (all nodes usable); the fast path keeps today's reading and rejects it"},
		{"4 pods (HB2)", four, false, "24", "z0-r01", inA4, 0, "root dc, nomination into the excluded part: rejected"},
		{"4 pods (HB2)", four, false, "24", "z0", inA4, 0, "same, pinned to A"},
	}
	for _, c := range cases {
		for _, scope := range []bool{false, true} {
			tc := buildBCScenario(c.v)
			if c.fillB {
				br6FillB(tc)
			}
			if c.minRes != "" {
				br6MinResources(tc, c.minRes)
			}
			br6Nominate(tc, c.nominated)
			res, _ := runRound2(t, tc, modeExhaustiveDet, round2{scope: scope}, nil, func(ssn *framework.Session) {
				if c.pinned == "" {
					return
				}
				for _, job := range ssn.Jobs {
					if string(job.UID) != "c1/pg-myq" {
						continue
					}
					if subJob := job.SubJobs[job.DefaultSubJobID()]; subJob != nil {
						subJob.NominatedHyperNode = c.pinned
					} else {
						t.Errorf("no default SubJob")
					}
				}
			})
			placed := nmPlacement(res, "myq-")
			on, inA := br6OnNominated(placed, c.nominated), br6InA(placed)
			nominations := "none"
			if c.nominated != nil {
				nominations = nmNodes(c.nominated)
			}
			t.Logf("| %s | %t | %q | %q | %s | %t | %d/%d | %s | %d | %d | %s |", c.label, c.fillB, c.minRes, c.pinned, nominations, scope, len(placed), c.v.pods, nmNodes(placed), on, inA, c.note)
			if inA > 0 {
				t.Errorf("%s pinned=%s scope=%t: %d pods in the excluded domain", c.label, c.pinned, scope, inA)
			}
			if c.wantOn >= 0 && len(placed) > 0 && on != c.wantOn {
				t.Errorf("%s pinned=%s scope=%t: %d pods on their nominated node, predicted %d", c.label, c.pinned, scope, on, c.wantOn)
			}
		}
	}
}

// BR6-U4: what the constraint check of the fast path answers for a
// nomination to C (not occupied, every node usable) under three Job-level
// candidates. The 4-pod Job of HB2 fits only under "dc".
func TestBehaviorR6U4NominationCheckUnderPartlyExcludedParent(t *testing.T) {
	t.Logf("| usable region | Job-level candidate (root) | NominatedHyperNode | Job-level check | SubJob-level check | fast path may be taken |")
	t.Logf("|---|---|---|---|---|---|")
	for _, scope := range []bool{false, true} {
		tc := buildBCScenario(br6Variant("HB2"))
		runRound2(t, tc, modeExhaustiveDet, round2{scope: scope}, nil, func(ssn *framework.Session) {
			job := ssn.Jobs["c1/pg-myq"]
			subJob := job.SubJobs[job.DefaultSubJobID()]
			for _, root := range []string{"z2", "dc", framework.ClusterTopHyperNode} {
				jobLevel := ssn.HyperNodeContainsNomination(job, nil, ssn.HyperNodes[root], "z2")
				subJobLevel := ssn.HyperNodeContainsNomination(job, subJob, ssn.HyperNodes[root], "z2")
				t.Logf("| %t | %s | z2 | %t | %t | %t |", scope, root, jobLevel, subJobLevel, jobLevel && subJobLevel)
				if root != "z2" && jobLevel && subJobLevel {
					t.Errorf("scope=%t root=%s: the analysis predicted a rejection", scope, root)
				}
			}
		})
	}
}
