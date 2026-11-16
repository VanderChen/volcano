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

// PROBE (issue 004, round 6). dev-1.14 only, UNMODIFIED code. The
// counterexample of the design review: a nominated node and a required
// SubGroup anti-affinity term. Needs probes/common, probes/history and
// probes/nomination next to the other file of this directory.

import (
	"fmt"
	"testing"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
)

// rbNominationSpec: two racks with one 8-CPU node each; SubGroups a and b
// with one 4-CPU pod each, limited to a rack, and required to use different
// racks.
func rbNominationSpec() rbSpec {
	return rbSpec{name: "NM4 required SubGroup anti-affinity tier 1 for a,b; one 4-CPU pod each; two racks of one 8-CPU node",
		zones: 1, racks: 2, perRack: 1,
		policies: []rbPolicy{{name: "a", cpu: 4, size: 1, groups: 1, tier: 1}, {name: "b", cpu: 4, size: 1, groups: 1, tier: 1}},
		anti:     []schedulingv1.SubGroupAffinityTerm{rbTerm(1, "a", "b")}, feasible: true}
}

func rbNominationBuild(nominate bool) *uthelper.TestCommonStruct {
	tc := rbBuild(rbNominationSpec())
	if nominate {
		nmNominate(tc, "job-", func(int) string { return nodeName(0, 0, 0) })
	}
	return tc
}

// rbSharedRack reports two SubGroups of the target Job that share a rack.
func rbSharedRack(placed map[string]string) string {
	rackOf := map[string]string{}
	for pod, node := range placed {
		rack := rackOfNode(node)
		if other, taken := rackOf[rack]; taken {
			return fmt.Sprintf("%s and %s share %s although a and b must use different tier-1 domains", other, pod, rack)
		}
		rackOf[rack] = pod
	}
	return ""
}

// NM4: the stock action, 20 sessions with and without nominations.
func TestProbeNM4NominatedNodeAndSubGroupAntiAffinityUnmodified(t *testing.T) {
	const sessions = 20
	spec := rbNominationSpec()
	t.Logf("| scenario | nominated to z0-r00-n0 | sessions that scheduled the Job (of %d) | sessions with a constraint violation | example |", sessions)
	t.Logf("|---|---|---|---|---|")
	for _, nominate := range []bool{false, true} {
		scheduled, violations := 0, 0
		example := ""
		for i := 0; i < sessions; i++ {
			tiers, extra := historyTiers()
			placed := nmPlacement(runProbe(t, rbNominationBuild(nominate), tiers, extra, New(), nil), "job-")
			if len(placed) == 2 {
				scheduled++
			}
			if msg := rbSharedRack(placed); msg != "" {
				violations++
				example = nmNodes(placed) + ": " + msg
			} else if example == "" {
				example = nmNodes(placed)
			}
		}
		t.Logf("| %s | %t | %d | %d | %s |", spec.name, nominate, scheduled, violations, example)
		if violations > 0 {
			t.Errorf("nominated=%t: %d of %d sessions violate the required SubGroup anti-affinity", nominate, violations, sessions)
		}
	}
}
