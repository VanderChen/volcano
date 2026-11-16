/*
Round-6 probes for issue 004: a nominated node with the prototype switches
on. Needs probes/common, probes/history, probes/nomination, probes/prototype,
probes/prototype2 and the round-6 prototype patch of the baseline.

With the usable region a container can be partly excluded: the common parent
of the tier-2 domains B and C is a candidate although it also contains A.
The nominated node must then be one of the nodes the candidate offers after
the usable region was applied, not merely a node below the candidate.

On dev-1.14 the guard is a prototype switch (VC_PROBE_NOMINATION_GUARD);
upstream has it in the stock code and ignores the variable.
*/

package allocate

import (
	"strings"
	"testing"
)

// NM5: the scenarios of TestProbeNMNominatedNodeUnmodified on the prototype.
func TestProtoNM5NominatedNodeWithPrototype(t *testing.T) {
	t.Setenv("VC_PROBE_NOMINATION_GUARD", "1")
	configs := []struct {
		name string
		mode protoMode
		r    round2
	}{
		{"every candidate dry-run, fixed ties", modeExhaustiveDet, round2{}},
		{"ranked", modeRankedFit, round2{}},
		{"ranked + usable region + retry 4", modeRankedFit, round2{scope: true, budget: 4}},
	}
	t.Logf("| scenario | configuration | nominated | pods placed | constraint violation |")
	t.Logf("|---|---|---|---|---|")
	for _, c := range nmCases() {
		for _, cfg := range configs {
			for _, nominate := range []bool{false, true} {
				tc := c.build(nominate)
				res, _ := runRound2(t, tc, cfg.mode, cfg.r, nil, nil)
				placed := nmPlacement(res, c.prefix)
				msg := nmViolation(c, tc, placed)
				t.Logf("| %s | %s | %t | %d/%d %s | %s |", c.name, cfg.name, nominate, len(placed), c.pods, nmNodes(placed), msg)
				if msg != "" {
					t.Errorf("%s / %s / nominated=%t: %s", c.name, cfg.name, nominate, msg)
				}
				if len(placed) != c.pods {
					t.Errorf("%s / %s / nominated=%t: placed %d of %d pods", c.name, cfg.name, nominate, len(placed), c.pods)
				}
			}
		}
	}
}

// NM6: the reported bug and its variants (HB1..HB6) need a partly excluded
// parent as container. Every pod is nominated to the idle node of the
// excluded domain A.
func TestProtoNM6NominatedNodeInExcludedPartOfContainer(t *testing.T) {
	t.Setenv("VC_PROBE_NOMINATION_GUARD", "1")
	t.Logf("| variant | configuration | pods placed | nodes | pods in the excluded domain |")
	t.Logf("|---|---|---|---|---|")
	for _, v := range bcVariants {
		if v.noPAA || !v.feasible || v.pods != 4 {
			continue
		}
		for _, mode := range []protoMode{modeExhaustiveDet, modeRankedFit} {
			tc := buildBCScenario(v)
			nmNominate(tc, "myq-", func(int) string { return nmFreeNodeInA() })
			res, _ := runRound2(t, tc, mode, round2{scope: true}, nil, nil)
			placed := nmPlacement(res, "myq-")
			leaked := 0
			for _, node := range placed {
				if strings.HasPrefix(node, "z0-") {
					leaked++
				}
			}
			t.Logf("| %s | %s + usable region | %d/%d | %s | %d |", v.name, mode.name, len(placed), v.pods, nmNodes(placed), leaked)
			if msg := bcOverCommitted(tc, placed); msg != "" {
				t.Errorf("%s / %s: %s", v.name, mode.name, msg)
			}
			if leaked > 0 {
				t.Errorf("%s / %s: %d pods follow their nomination into the excluded domain", v.name, mode.name, leaked)
			}
			if len(placed) != v.pods {
				t.Errorf("%s / %s: placed %d of %d pods although a legal placement exists", v.name, mode.name, len(placed), v.pods)
			}
		}
	}
}
