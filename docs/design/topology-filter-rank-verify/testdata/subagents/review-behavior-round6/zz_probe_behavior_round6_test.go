/*
Round-6 behavior probe (customer behavior and regression analyst), dev-1.14
reference only. Needs probes/common, history, nomination, nomination-proto,
prototype, prototype2, relations-dev114 and the round-6 prototype patch.

BR6-1: a placement that is legal by the definition of the constraints and
that today's dev-1.14 reaches only because the nominated-node shortcut takes
a node outside the candidate domain. Today a SubGroup with a required
SubGroup anti-affinity term is implicitly confined to one domain of the
term's tier (DESIGN 4.7.3, first row). A nomination lets its pods leave that
domain. The nomination guard closes the shortcut; unless the relaxed reading
of step 9 is on as well, the Job is no longer scheduled.

Topology: one zone, three racks, two 8-CPU nodes per rack; node n1 of every
rack has 4 CPU in use. SubGroup a: two 6-CPU pods, limited to the zone.
SubGroup b: one 2-CPU pod, limited to a rack. a and b required anti-affinity
at tier 1. Every rack passes the aggregate check for a (12 CPU idle) but
holds only one 6-CPU pod, so a has to span two racks.
*/

package allocate

import (
	"testing"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
)

func TestBehaviorR6NominationEscapesImplicitContainer(t *testing.T) {
	spec := relSpec{
		name: "BR6-1", zones: 1, racks: 3, perRack: 2,
		fillers: map[string]int{"z0-r00-n1": 4, "z0-r01-n1": 4, "z0-r02-n1": 4},
		policies: []sgPolicy{
			{name: "a", cpu: 6, size: 2, groups: 1, tier: 2},
			{name: "b", cpu: 2, size: 1, groups: 1, tier: 1},
		},
		anti:     []schedulingv1.SubGroupAffinityTerm{sgTerm(1, "a", "b")},
		feasible: true,
	}
	nominate := map[string]string{"job-a-g0-p0": "z0-r00-n0", "job-a-g0-p1": "z0-r01-n0", "job-b-g1-p0": "z0-r02-n1"}
	total := relPods(spec)
	rows := []struct {
		name      string
		cfg       relConfig
		nominated bool
		guard     bool
		want      int // pods expected
	}{
		{"today, no nomination", relConfig{"", modeExhaustiveDet, round2{}, false, 0, false}, false, false, 0},
		{"today, nominated, no guard", relConfig{"", modeExhaustiveDet, round2{}, false, 0, false}, true, false, total},
		{"today, nominated, guard only", relConfig{"", modeExhaustiveDet, round2{}, false, 0, false}, true, true, 0},
		{"ranked + fit bound, nominated, no guard", relConfig{"", modeRankedFit, round2{}, false, 0, false}, true, false, 0},
		{"today's reading first, then relations + retry 4, nominated, guard", relConfig{"", modeRankedFit, round2{budget: 4}, true, 1, true}, true, true, total},
	}
	t.Logf("| configuration | pods placed | nodes | second searches | violation |")
	t.Logf("|---|---|---|---|---|")
	for _, row := range rows {
		tc := buildRelScenario(spec)
		if row.nominated {
			for _, pod := range tc.Pods {
				if node, found := nominate[pod.Name]; found {
					pod.Status.NominatedNodeName = node
				}
			}
		}
		res, _, second := runRel6(t, tc, row.cfg, rel6Options{guard: row.guard, firstRetry: true})
		placement := jobPlacement(res)
		violation := relationViolation(spec, placement, false)
		if violation == "" {
			violation = illegalPlacement(tc, placement)
		}
		t.Logf("| %s | %d/%d | %s | %d | %s |", row.name, len(placement), total, nmNodes(placement), second, violation)
		if violation != "" {
			t.Errorf("%s: illegal placement: %s", row.name, violation)
		}
		if len(placement) != row.want {
			t.Errorf("%s: placed %d pods, the analysis predicted %d", row.name, len(placement), row.want)
		}
	}
}
