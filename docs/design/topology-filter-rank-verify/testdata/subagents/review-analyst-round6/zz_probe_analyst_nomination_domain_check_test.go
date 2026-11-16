/*
Round-6 analyst probe for issue 004 (upstream master + round-6 prototype):
nominationSatisfiesHyperNodeConstraints called directly with root = dc, so
that the answer does not depend on which Job-level candidate is tried first.
Needs probes/common, probes/history, probes/nomination, probes/prototype,
probes/prototype2.
*/

package allocate

import (
	"testing"

	"volcano.sh/volcano/pkg/scheduler/framework"
)

func TestAnalystNDDomainCheckOfTheFastPath(t *testing.T) {
	variants := []bcVariant{
		{name: "HB4 job hard tier 3 + PAA tier 2, no SubGroup policy", feasible: true, pods: 4, jobMode: "hard", jobTier: 3},
		{name: "HB2 PAA tier 2, no SubGroup policy", feasible: true, pods: 4},
	}
	pinned := []struct{ name, what string }{
		{"dc", "partly excluded container (contains A)"},
		{"z0", "excluded tier-2 domain A"},
		{rackName(0, 1), "idle rack inside A"},
		{"z1", "usable tier-2 domain B"},
		{rackName(1, 0), "usable rack inside B"},
	}
	t.Logf("| job | pinned HyperNode | what it is | root | accepted, name intersection (today) | accepted, usable region on |")
	t.Logf("|---|---|---|---|---|---|")
	for _, v := range variants {
		for _, p := range pinned {
			for _, root := range []string{"dc", "z1"} {
				var got [2]bool
				for i, scope := range []bool{false, true} {
					tc := buildBCScenario(v)
					runRound2(t, tc, modeExhaustiveDet, round2{scope: scope}, nil, func(ssn *framework.Session) {
						action := New()
						action.session = ssn
						for _, job := range ssn.Jobs {
							if job.Name != "pg-myq" {
								continue
							}
							for _, subJob := range job.SubJobs {
								got[i] = action.nominationSatisfiesHyperNodeConstraints(job, subJob, ssn.HyperNodes[root], p.name)
							}
						}
					})
				}
				t.Logf("| %s | %s | %s | %s | %t | %t |", v.name, p.name, p.what, root, got[0], got[1])
				if got[1] && (p.name == "dc" || p.name == "z0" || p.name == rackName(0, 1)) {
					t.Errorf("%s: pinned %s (%s) accepted with the usable region on", v.name, p.name, p.what)
				}
			}
		}
	}
}
