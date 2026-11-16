/*
Round-6 probes for issue 004, both baselines, UNMODIFIED code: a pending Pod
that carries status.nominatedNodeName. Needs probes/common and probes/history.

The topology constraints of a Job (hard network topology, required PodGroup
anti-affinity) are enforced by the node list of the candidate domain, not by
a per-node predicate. A nominated node that is taken from the session instead
of that node list is never checked against them.
*/

package allocate

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
)

// nmCase is one scenario. build returns it with or without nominations;
// violation inspects the placement of the target Job by the definition of
// the constraint and returns "" when it is legal.
type nmCase struct {
	name      string
	prefix    string
	pods      int
	build     func(nominate bool) *uthelper.TestCommonStruct
	violation func(placed map[string]string) string
}

func nmNominate(tc *uthelper.TestCommonStruct, prefix string, node func(i int) string) {
	i := 0
	for _, pod := range tc.Pods {
		if strings.HasPrefix(pod.Name, prefix) {
			pod.Status.NominatedNodeName = node(i)
			i++
		}
	}
}

// nmNoPodInA: PodGroup pg-myq-2 runs in tier-2 domain A (z0).
func nmNoPodInA(placed map[string]string) string {
	for pod, node := range placed {
		if strings.HasPrefix(node, "z0-") {
			return fmt.Sprintf("%s is on %s, inside the tier-2 domain the required PodGroup anti-affinity excludes", pod, node)
		}
	}
	return ""
}

// nmFreeNodeInA: pg-myq-2 occupies z0-r00-n0; z0-r01-n0 is idle.
func nmFreeNodeInA() string { return nodeName(0, 1, 0) }

func nmCases() []nmCase {
	bc := func(v bcVariant) func(bool) *uthelper.TestCommonStruct {
		return func(nominate bool) *uthelper.TestCommonStruct {
			tc := buildBCScenario(v)
			if nominate {
				nmNominate(tc, "myq-", func(int) string { return nmFreeNodeInA() })
			}
			return tc
		}
	}
	return []nmCase{
		{
			name: "NM1 hard topology tier 1, two 4-CPU pods, two racks of one 8-CPU node; pod i nominated to rack i", prefix: "job-", pods: 2,
			build: func(nominate bool) *uthelper.TestCommonStruct {
				topo := buildProbeTopo(1, 2, 1, "8", "16Gi", nil)
				pg, pods := hardJob("job", 2, "4", "1Gi", 1, func(i int, pod *v1.Pod) {
					if nominate {
						pod.Status.NominatedNodeName = nodeName(0, i, 0)
					}
				})
				tc := &uthelper.TestCommonStruct{Name: "nm1", PodGroups: []*schedulingv1.PodGroup{pg}, Pods: pods, Queues: probeQueue()}
				topo.apply(tc)
				return tc
			},
			violation: func(placed map[string]string) string {
				racks := map[string]bool{}
				for _, node := range placed {
					racks[rackOfNode(node)] = true
				}
				if len(racks) > 1 {
					return fmt.Sprintf("the Job is limited to one tier-1 domain and uses %d", len(racks))
				}
				return ""
			},
		},
		{
			name: "NM2 required PodGroup anti-affinity tier 2, prefill/decode SubGroups, 2 pods; both nominated to the idle node of the excluded domain", prefix: "myq-", pods: 2,
			build:     bc(bcVariant{name: "nm2", feasible: true, pods: 2, subGroups: "prefill-decode"}),
			violation: nmNoPodInA,
		},
		{
			name: "NM3 required PodGroup anti-affinity tier 2, no SubGroup policy, 2 pods; both nominated to the idle node of the excluded domain", prefix: "myq-", pods: 2,
			build:     bc(bcVariant{name: "nm3", feasible: true, pods: 2}),
			violation: nmNoPodInA,
		},
	}
}

// nmViolation: the constraint of the scenario, then node capacity on every
// requested resource.
func nmViolation(c nmCase, tc *uthelper.TestCommonStruct, placed map[string]string) string {
	if msg := c.violation(placed); msg != "" {
		return msg
	}
	return bcOverCommitted(tc, placed)
}

func nmPlacement(res *probeResult, prefix string) map[string]string {
	placed := map[string]string{}
	for pod, node := range res.placed {
		if strings.HasPrefix(pod, prefix) {
			placed[pod] = node
		}
	}
	return placed
}

func nmNodes(placed map[string]string) string {
	pods := make([]string, 0, len(placed))
	for pod := range placed {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	parts := make([]string, 0, len(pods))
	for _, pod := range pods {
		parts = append(parts, pod+"="+placed[pod])
	}
	return strings.Join(parts, " ")
}

// NM: the stock action. Ties are random, so every scenario runs 20 sessions.
// The test fails when a placement violates a required constraint.
func TestProbeNMNominatedNodeUnmodified(t *testing.T) {
	const sessions = 20
	t.Logf("| scenario | nominated | sessions that scheduled the Job (of %d) | sessions with a constraint violation | example |", sessions)
	t.Logf("|---|---|---|---|---|")
	for _, c := range nmCases() {
		for _, nominate := range []bool{false, true} {
			scheduled, violations := 0, 0
			example := ""
			for i := 0; i < sessions; i++ {
				tiers, extra := historyTiers()
				tc := c.build(nominate)
				placed := nmPlacement(runProbe(t, tc, tiers, extra, New(), nil), c.prefix)
				if len(placed) == c.pods {
					scheduled++
				}
				if msg := nmViolation(c, tc, placed); msg != "" {
					violations++
					if example == "" || !strings.Contains(example, ": ") {
						example = nmNodes(placed) + ": " + msg
					}
				} else if example == "" && len(placed) > 0 {
					example = nmNodes(placed)
				}
			}
			t.Logf("| %s | %t | %d | %d | %s |", c.name, nominate, scheduled, violations, example)
			if violations > 0 {
				t.Errorf("%s, nominated=%t: %d of %d sessions violate a required constraint", c.name, nominate, violations, sessions)
			}
		}
	}
}
