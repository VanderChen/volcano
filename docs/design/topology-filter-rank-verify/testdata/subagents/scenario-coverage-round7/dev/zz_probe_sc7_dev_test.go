/*
Round-7 scenario-coverage probes for SubGroup relations (dev-1.14 + round-6
prototype; API reference only). Hand-built scenarios, single search.
*/

package allocate

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
)

type sc7RelConfig struct {
	cfg relConfig
	o   rel6Options
}

func sc7RelConfigs() []sc7RelConfig {
	return []sc7RelConfig{
		{relConfig{"single search: ranked + relations + reuse among ties + retry 4", modeRankedFit, round2{budget: 4}, true, 1, false}, rel6Options{guard: true}},
		{relConfig{"single search, retry 16", modeRankedFit, round2{budget: 16}, true, 1, false}, rel6Options{guard: true}},
	}
}

func sc7Layout(placement map[string]string) string {
	byGroup := map[string][]string{}
	for pod, node := range placement {
		_, group := subGroupOf(pod)
		byGroup[group] = append(byGroup[group], node)
	}
	var out []string
	for group, nodes := range byGroup {
		sort.Strings(nodes)
		out = append(out, group+"="+strings.Join(nodes, ","))
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

func sc7RunRel(t *testing.T, spec relSpec, mutate func(pg *schedulingv1.PodGroup)) {
	sc7RunRelChecked(t, spec, mutate, true)
}

func sc7RunRelChecked(t *testing.T, spec relSpec, mutate func(pg *schedulingv1.PodGroup), check bool) {
	feasible := relOracle(spec, false)
	if msg := relAdmissionError(spec); msg != "" {
		t.Logf("%s | NOT ADMISSIBLE: %s", spec.name, msg)
	}
	for _, c := range sc7RelConfigs() {
		tc := buildRelScenario(spec)
		if mutate != nil {
			mutate(tc.PodGroups[len(tc.PodGroups)-1])
		}
		previous := probeRequireWholeGang
		res, action, _ := runRel6(t, tc, c.cfg, c.o)
		probeRequireWholeGang = previous
		placement := jobPlacement(res)
		whole := len(placement) == relPods(spec)
		if check {
			whole = relCheck(t, spec.name+" / "+c.cfg.name, spec, tc, placement)
		}
		verdict := "found"
		if !whole && feasible {
			verdict = "MISSED (a legal placement exists)"
		} else if !whole {
			verdict = "not placed (no legal placement)"
		}
		t.Logf("%s | oracle feasible=%t | %s | %d/%d %s | %s", spec.name, feasible, c.cfg.name, len(placement), relPods(spec), verdict, sc7Layout(placement))
		if c.cfg.r.budget == 4 && action.trace != nil {
			for _, repair := range action.trace.Repairs {
				t.Logf("    %s", repair)
			}
			if !whole {
				for _, record := range action.trace.Records {
					t.Logf("    %s", record)
				}
				t.Logf("    fit error: %s", shortFitError(res.fitError["c1/job"]))
			}
		}
	}
}

// freeLayout turns "free nodes per rack" (perRack = 2, one 6-cpu pod per
// node) into fillers.
func sc7Fillers(zone int, free []int) map[string]int {
	fillers := map[string]int{}
	for rack, n := range free {
		for node := n; node < 2; node++ {
			fillers[nodeName(zone, rack, node)] = 6
		}
	}
	return fillers
}

// D1: required anti-affinity at tier 1 among replicas (or two policies) whose
// own limit is tier 2: a replica may span racks, and every rack it touches is
// closed for its peers.
func TestSC7D1SpanningAntiAffinity(t *testing.T) {
	layouts := [][]int{{1, 2, 2, 1}, {2, 1, 1, 2}, {2, 2, 1, 1}, {1, 1, 2, 2}, {2, 1, 2, 1}, {1, 2, 1, 2}}
	for _, free := range layouts {
		sc7RunRel(t, relSpec{name: fmt.Sprintf("D1 replicas: 2 x 3 pods, own tier 2, anti tier 1 among replicas; free nodes per rack %v", free),
			zones: 1, racks: 4, perRack: 2, fillers: sc7Fillers(0, free),
			policies: []sgPolicy{{name: "w", cpu: 6, size: 3, groups: 2, tier: 2}},
			anti:     []schedulingv1.SubGroupAffinityTerm{sgTerm(1, "w")}}, nil)
	}
	for _, free := range layouts {
		sc7RunRel(t, relSpec{name: fmt.Sprintf("D1b two policies a,b: 3 pods each, own tier 2, anti tier 1; free nodes per rack %v", free),
			zones: 1, racks: 4, perRack: 2, fillers: sc7Fillers(0, free),
			policies: []sgPolicy{{name: "a", cpu: 6, size: 3, groups: 1, tier: 2}, {name: "b", cpu: 6, size: 3, groups: 1, tier: 2}},
			anti:     []schedulingv1.SubGroupAffinityTerm{sgTerm(1, "a", "b")}}, nil)
	}
}

// D2: an affinity group whose first member is attracted to a zone that holds
// only part of the group, although the zone passes the resource count.
func TestSC7D2AffinityGroupWrongZone(t *testing.T) {
	// 4-cpu pods, two per node. z0: r00 has one free node (2 slots), r01..r04
	// one slot each. z1: empty.
	z0 := map[string]int{}
	for rack := 0; rack < 5; rack++ {
		z0[nodeName(0, rack, 1)] = 8
		if rack > 0 {
			z0[nodeName(0, rack, 0)] = 4
		}
	}
	sc7RunRel(t, relSpec{name: "D2 affinity tier 2 for p (2 replicas) and q; each replica 2 pods in one rack; z0 offers 6 slots but one rack that fits a replica",
		zones: 2, racks: 5, perRack: 2, fillers: z0,
		policies: []sgPolicy{{name: "p", cpu: 4, size: 2, groups: 2, tier: 1}, {name: "q", cpu: 4, size: 2, groups: 1, tier: 1}},
		affinity: []schedulingv1.SubGroupAffinityTerm{sgTerm(2, "p", "q")}}, nil)

	// D3: chained terms p-q and q-r. z0 has two racks that fit a SubGroup, z1 three.
	z0 = map[string]int{}
	for rack := 0; rack < 5; rack++ {
		z0[nodeName(0, rack, 1)] = 8
		if rack > 1 {
			z0[nodeName(0, rack, 0)] = 4
		}
	}
	z1 := map[string]int{}
	for k, v := range z0 {
		z1[k] = v
	}
	for rack := 3; rack < 5; rack++ { // z1: racks r03, r04 full
		z1[nodeName(1, rack, 0)] = 8
		z1[nodeName(1, rack, 1)] = 8
	}
	sc7RunRel(t, relSpec{name: "D3 chained affinity tier 2: p-q and q-r; z0 fits two SubGroups (and is fuller), z1 fits three",
		zones: 2, racks: 5, perRack: 2, fillers: z1,
		policies: []sgPolicy{{name: "p", cpu: 4, size: 2, groups: 1, tier: 1}, {name: "q", cpu: 4, size: 2, groups: 1, tier: 1}, {name: "r", cpu: 4, size: 2, groups: 1, tier: 1}},
		affinity: []schedulingv1.SubGroupAffinityTerm{sgTerm(2, "p", "q"), sgTerm(2, "q", "r")}}, nil)

	// D3b: group is only part of the Job: s is free, small, and goes first.
	sc7RunRel(t, relSpec{name: "D3b affinity tier 2 for p,q; free SubGroup s first takes the only rack p can use (pinned)",
		zones: 2, racks: 2, perRack: 1, pooledRacks: []string{"z0-r00"}, fillers: map[string]int{"z0-r01-n0": 2},
		policies: []sgPolicy{{name: "s", cpu: 6, size: 1, groups: 1, tier: 1}, {name: "p", cpu: 6, size: 1, groups: 1, tier: 1, pinned: true}, {name: "q", cpu: 6, size: 1, groups: 1, tier: 1}},
		affinity: []schedulingv1.SubGroupAffinityTerm{sgTerm(2, "p", "q")}}, nil)
}

// D4: main's Example 3 (docs/design/group-topology-affinity.md): the Job is
// hard-limited to tier 2, SubGroups have no limit of their own, and rack
// spreading among replicas is a preference. The whole Job fits in one rack.
func TestSC7D4PreferredSpreadVersusNarrowTier(t *testing.T) {
	for _, withPreference := range []bool{false, true} {
		spec := relSpec{name: fmt.Sprintf("D4 job hard tier 2, 2 replicas x 1 pod, preferred anti-affinity tier 1 weight 100: %t", withPreference),
			zones: 1, racks: 2, perRack: 2,
			policies: []sgPolicy{{name: "w", cpu: 6, size: 1, groups: 2, tier: 1}}}
		sc7RunRelChecked(t, spec, func(pg *schedulingv1.PodGroup) {
			tier := 2
			pg.Spec.NetworkTopology = &schedulingv1.NetworkTopologySpec{Mode: schedulingv1.HardNetworkTopologyMode, HighestTierAllowed: &tier}
			for i := range pg.Spec.SubGroupPolicy {
				pg.Spec.SubGroupPolicy[i].NetworkTopology = nil
			}
			if withPreference {
				pg.Spec.TopologyAffinity = &schedulingv1.TopologyAffinitySpec{
					SubGroupAntiAffinity: &schedulingv1.SubGroupAntiAffinity{Preferred: []schedulingv1.SubGroupAffinityTerm{sgPreferred(1, 100, "w")}},
				}
			}
		}, false)
	}
}

// D5: three replicas, six racks, every replica needs one 1-node rack and one 2-node rack.
func TestSC7D5SpanningReplicasSixRacks(t *testing.T) {
	for _, free := range [][]int{{1, 2, 1, 2, 1, 2}, {2, 2, 2, 1, 1, 1}, {1, 1, 1, 2, 2, 2}, {2, 1, 1, 2, 2, 1}} {
		sc7RunRel(t, relSpec{name: fmt.Sprintf("D5 replicas: 3 x 3 pods, own tier 2, anti tier 1 among replicas; free nodes per rack %v", free),
			zones: 1, racks: 6, perRack: 2, fillers: sc7Fillers(0, free),
			policies: []sgPolicy{{name: "w", cpu: 6, size: 3, groups: 3, tier: 2}},
			anti:     []schedulingv1.SubGroupAffinityTerm{sgTerm(1, "w")}}, nil)
	}
}
