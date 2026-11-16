/*
Round-6 analyst probe for issue 004 (upstream master + round-6 prototype):
the NominatedHyperNode fast path (allocateFromNomination) under the usable
region. The coordinator's probes NM1..NM6 only set status.nominatedNodeName;
none of them sets SubJobInfo.NominatedHyperNode, so allocateFromNomination
is never entered. allocateFromNomination does not call nodesInScope.

Needs probes/common, probes/history, probes/nomination, probes/prototype,
probes/prototype2 and the round-6 prototype patch.
*/

package allocate

import (
	"bytes"
	"flag"
	"fmt"
	"strings"
	"testing"

	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/framework"
)

type nhCase struct {
	name    string
	variant bcVariant
	// pinned: NominatedHyperNode written to every SubJob of the target Job.
	pinned string
	// node: NominatedNodeName of the i-th target pod.
	node func(i int) string
}

func nhCases() []nhCase {
	hb4 := bcVariant{name: "HB4", feasible: true, pods: 4, jobMode: "hard", jobTier: 3}
	hb2 := bcVariant{name: "HB2", feasible: true, pods: 4}
	hb1 := bcVariant{name: "HB1", feasible: true, pods: 4, subGroups: "prefill-decode"}
	two := bcVariant{name: "2 pods, PAA tier 2, no SubGroup policy", feasible: true, pods: 2}
	legal := []string{nodeName(1, 0, 0), nodeName(1, 1, 0), nodeName(2, 0, 0), nodeName(2, 1, 0)}
	return []nhCase{
		{"NH1 HB4, pinned = dc (partly excluded container), pod 0 nominated to the idle node of A, others to B/C", hb4, "dc",
			func(i int) string {
				if i == 0 {
					return nmFreeNodeInA()
				}
				return legal[i]
			}},
		{"NH2 HB4, pinned = dc (partly excluded container), every pod nominated to a usable node of B/C", hb4, "dc",
			func(i int) string { return legal[i] }},
		{"NH3 HB2, pinned = dc, pod 0 nominated to the idle node of A, others to B/C", hb2, "dc",
			func(i int) string {
				if i == 0 {
					return nmFreeNodeInA()
				}
				return legal[i]
			}},
		{"NH4 HB4, pinned = z0 (excluded tier-2 domain), every pod nominated to the idle node of A", hb4, "z0",
			func(int) string { return nmFreeNodeInA() }},
		{"NH5 HB4, pinned = z0-r01 (idle rack of the excluded domain), every pod nominated to its node", hb4, rackName(0, 1),
			func(int) string { return nmFreeNodeInA() }},
		{"NH6 HB1, every SubJob pinned = z0-r01, every pod nominated to its node", hb1, rackName(0, 1),
			func(int) string { return nmFreeNodeInA() }},
		{"NH7 2 pods, pinned = z1 (usable tier-2 domain), pods nominated to its two nodes", two, "z1",
			func(i int) string { return legal[i] }},
	}
}

func TestAnalystNHNominatedHyperNodeUnderUsableRegion(t *testing.T) {
	// The fast path only reports through klog at V(3): capture it.
	var logs bytes.Buffer
	fs := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(fs)
	_ = fs.Set("logtostderr", "false")
	_ = fs.Set("alsologtostderr", "false")
	_ = fs.Set("v", "3")
	klog.SetOutput(&logs)
	defer func() {
		_ = fs.Set("v", "0")
		_ = fs.Set("logtostderr", "true")
		klog.Flush()
	}()
	t.Logf("| case | configuration | pods placed | nodes | pods in excluded domain A | fast path: accepted / refused by the domain check / refused later |")
	t.Logf("|---|---|---|---|---|---|")
	for _, c := range nhCases() {
		for _, scope := range []bool{false, true} {
			for _, mode := range []protoMode{modeExhaustiveDet, modeRankedFit} {
				tc := buildBCScenario(c.variant)
				nmNominate(tc, "myq-", c.node)
				var session *framework.Session
				pinnedSubJobs := 0
				klog.Flush()
				logs.Reset()
				// the harness reports a partly placed strict gang itself
				res, _ := runRound2(t, tc, mode, round2{scope: scope}, nil, func(ssn *framework.Session) {
					session = ssn
					for _, job := range ssn.Jobs {
						if job.Name != "pg-myq" {
							continue
						}
						for _, subJob := range job.SubJobs {
							subJob.NominatedHyperNode = c.pinned
							pinnedSubJobs++
						}
					}
				})
				placed := nmPlacement(res, "myq-")
				leaked := 0
				for _, node := range placed {
					if strings.HasPrefix(node, "z0-") {
						leaked++
					}
				}
				klog.Flush()
				out := logs.String()
				accepted := strings.Count(out, "Allocate subJob from nomination success")
				refusedDomain := strings.Count(out, "NominatedHyperNode no longer satisfies required topology constraints")
				refusedLater := strings.Count(out, "falling back to normal allocation process") - refusedDomain
				kept := fmt.Sprintf("%d / %d / %d", accepted, refusedDomain, refusedLater)
				_ = session
				cfg := mode.name
				if scope {
					cfg += " + usable region"
				}
				t.Logf("| %s | %s | %d/%d | %s | %d | %s (subJobs pinned: %d) |", c.name, cfg, len(placed), c.variant.pods, nmNodes(placed), leaked, kept, pinnedSubJobs)
				if leaked > 0 {
					t.Errorf("%s / %s: %d pods in the excluded domain", c.name, cfg, leaked)
				}
				if pinnedSubJobs == 0 {
					t.Errorf("%s / %s: no SubJob was pinned, the probe did not exercise the fast path", c.name, cfg)
				}
				if scope && len(placed) != c.variant.pods {
					t.Errorf("%s / %s: placed %d of %d pods although a legal placement exists: %s", c.name, cfg, len(placed), c.variant.pods,
						fmt.Sprint(res.fitError["c1/pg-myq"]))
				}
			}
		}
	}
}
