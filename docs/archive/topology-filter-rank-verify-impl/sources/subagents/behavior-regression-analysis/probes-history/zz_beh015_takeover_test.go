/*
Probe of issue 015: what happens to a Job that the usable-region semantics (design step 6, phase P7)
placed across two tier-2 domains when a scheduler WITHOUT that semantics has to place more of its
pods: the old binary after a downgrade, or the new binary after the switch was turned off.

Needs the scenarios of issue 004 (probes/history). Runs on the unmodified start commit and on the
prototype; on the prototype the switches come from the VC_PROBE_* environment variables.

Topology (buildBCScenario): tier-2 domains A=z0, B=z1, C=z2 under dc, two tier-1 racks of one node
each. An anchor PodGroup runs in A; the target PodGroup pg-myq has required PodGroup anti-affinity
at tier 2 against it, so A is excluded. Every node holds one target pod (6 of 8 cards).
*/

package allocate

import (
	"sort"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"

	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
)

func beh015SetRunning(tc *uthelper.TestCommonStruct, pod, node string) {
	for _, p := range tc.Pods {
		if p.Name == pod {
			p.Spec.NodeName = node
			p.Status.Phase = v1.PodRunning
			return
		}
	}
	panic("pod not found: " + pod)
}

func TestBeh015TakeoverAfterCrossDomainPlacement(t *testing.T) {
	old := probeRequireWholeGang
	probeRequireWholeGang = false
	defer func() { probeRequireWholeGang = old }()

	b1, b2, c1, c2 := nodeName(1, 0, 0), nodeName(1, 1, 0), nodeName(2, 0, 0), nodeName(2, 1, 0)
	type running struct{ pod, node string }
	cases := []struct {
		name    string
		variant bcVariant
		running []running
	}{
		{"HB2 (PAA tier 2, no SubGroup policy): 3 of 4 run on B1,B2,C1; the 4th pod was deleted and recreated", bcVariants[1],
			[]running{{"myq-worker-0", b1}, {"myq-worker-1", b2}, {"myq-worker-2", c1}}},
		{"HB1 (PAA tier 2 + prefill/decode SubGroups hard tier 1): 3 of 4 run on B1,B2,C1; decode-3 recreated", bcVariants[0],
			[]running{{"myq-prefill-0", b1}, {"myq-prefill-1", b2}, {"myq-decode-2", c1}}},
		{"HB4 (job hard tier 3 + PAA tier 2, no SubGroup policy): 3 of 4 run on B1,B2,C1; the 4th recreated", bcVariants[3],
			[]running{{"myq-worker-0", b1}, {"myq-worker-1", b2}, {"myq-worker-2", c1}}},
		{"HB3 (job hard tier 3 + PAA tier 2 + SubGroups): 3 of 4 run on B1,B2,C1; decode-3 recreated", bcVariants[2],
			[]running{{"myq-prefill-0", b1}, {"myq-prefill-1", b2}, {"myq-decode-2", c1}}},
		{"HB2: 2 of 4 run on B1,C1; 2 pending (takeover in the middle of a scale-up)", bcVariants[1],
			[]running{{"myq-worker-0", b1}, {"myq-worker-1", c1}}},
		{"HB1: prefill-0 on B1, decode-2 on C1; 2 pending", bcVariants[0],
			[]running{{"myq-prefill-0", b1}, {"myq-decode-2", c1}}},
		{"control HB2: 3 of 4 run inside B and C is untouched... impossible (B has two nodes); 2 run on B1,B2; 2 pending", bcVariants[1],
			[]running{{"myq-worker-0", b1}, {"myq-worker-1", b2}}},
	}
	_ = c2
	t.Logf("switches: %s", beh015Switches())
	for _, c := range cases {
		tc := buildBCScenario(c.variant)
		for _, r := range c.running {
			beh015SetRunning(tc, r.pod, r.node)
		}
		tiers, extra := historyTiers()
		atOpen := ""
		res := runProbe(t, tc, tiers, extra, nil, func(ssn *framework.Session) {
			if job := ssn.Jobs["c1/pg-myq"]; job != nil {
				atOpen = job.AllocatedHyperNode
			}
		})
		var placed []string
		for pod, node := range res.placed {
			if strings.HasPrefix(pod, "myq-") {
				placed = append(placed, pod+"@"+node)
				if strings.HasPrefix(node, "z0-") {
					t.Errorf("%s: %s entered the excluded domain A", c.name, pod)
				}
			}
		}
		sort.Strings(placed)
		pending := len(tc.Pods) - 1 - len(c.running) // minus the anchor pod
		t.Logf("### %s", c.name)
		t.Logf("    AllocatedHyperNode at session open=%q; newly placed %d of %d pending: %v", atOpen, len(placed), pending, placed)
		t.Logf("    FitError: %s", res.fitError["c1/pg-myq"])
	}
}
