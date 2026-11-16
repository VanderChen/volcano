/*
Round-6 analyst probe for issue 004, UNMODIFIED upstream master: what the
NominatedHyperNode fast path (allocateFromNomination) does for a Job whose
Job-level gradient has more than one candidate. Needs probes/common,
probes/history and probes/nomination only.
*/

package allocate

import (
	"bytes"
	"flag"
	"strings"
	"testing"

	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/framework"
)

func TestAnalystNHBaselineNominatedHyperNode(t *testing.T) {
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
	legal := []string{nodeName(1, 0, 0), nodeName(1, 1, 0), nodeName(2, 0, 0), nodeName(2, 1, 0)}
	cases := []struct {
		name    string
		variant bcVariant
		pinned  string
		node    func(i int) string
	}{
		{"NB1 2 pods, PAA tier 2, no SubGroup policy; pinned = z1 (unoccupied tier-2 domain), pods nominated to its two nodes",
			bcVariant{name: "nb1", feasible: true, pods: 2}, "z1", func(i int) string { return legal[i] }},
		{"NB2 2 pods, PAA tier 2, no SubGroup policy; pinned = z2 (unoccupied tier-2 domain), pods nominated to its two nodes",
			bcVariant{name: "nb2", feasible: true, pods: 2}, "z2", func(i int) string { return legal[2+i] }},
		{"NB3 1 pod, PAA tier 2, no SubGroup policy; pinned = z2-r01 (last tier-1 candidate), pod nominated to its node",
			bcVariant{name: "nb3", feasible: true, pods: 1}, rackName(2, 1), func(int) string { return legal[3] }},
		{"NB4 2 pods, no PAA, no SubGroup policy, job hard tier 2; pinned = z2, pods nominated to its two nodes",
			bcVariant{name: "nb4", feasible: true, pods: 2, noPAA: true, jobMode: "hard", jobTier: 2}, "z2", func(i int) string { return legal[2+i] }},
		{"NB5 2 pods, PAA tier 2, prefill/decode SubGroups hard tier 1; SubJobs pinned = z2-r00 and z2-r01 by pod index",
			bcVariant{name: "nb5", feasible: true, pods: 2, subGroups: "prefill-decode"}, "per-pod", func(i int) string { return legal[2+i] }},
	}
	t.Logf("| case | sessions | whole Job placed | on the nominated nodes | pods in excluded domain A | fast path over all sessions: accepted / refused by the domain check / refused later |")
	t.Logf("|---|---|---|---|---|---|")
	const sessions = 20
	for _, c := range cases {
		whole, onNominated, leaked := 0, 0, 0
		accepted, refusedDomain, refusedLater := 0, 0, 0
		for s := 0; s < sessions; s++ {
			tc := buildBCScenario(c.variant)
			want := map[string]string{}
			i := 0
			for _, pod := range tc.Pods {
				if strings.HasPrefix(pod.Name, "myq-") {
					pod.Status.NominatedNodeName = c.node(i)
					want[pod.Name] = c.node(i)
					i++
				}
			}
			klog.Flush()
			logs.Reset()
			tiers, extra := historyTiers()
			res := runProbe(t, tc, tiers, extra, nil, func(ssn *framework.Session) {
				for _, job := range ssn.Jobs {
					if job.Name != "pg-myq" {
						continue
					}
					for _, subJob := range job.SubJobs {
						pinned := c.pinned
						if pinned == "per-pod" {
							for _, task := range subJob.Tasks {
								pinned = rackOfNode(want[task.Name])
							}
						}
						subJob.NominatedHyperNode = pinned
					}
				}
			})
			placed := nmPlacement(res, "myq-")
			if len(placed) == c.variant.pods {
				whole++
				same := true
				for pod, node := range placed {
					if want[pod] != node {
						same = false
					}
				}
				if same {
					onNominated++
				}
			}
			for _, node := range placed {
				if !c.variant.noPAA && strings.HasPrefix(node, "z0-") {
					leaked++
				}
			}
			klog.Flush()
			out := logs.String()
			a := strings.Count(out, "Allocate subJob from nomination success")
			d := strings.Count(out, "NominatedHyperNode no longer satisfies required topology constraints")
			accepted += a
			refusedDomain += d
			refusedLater += strings.Count(out, "falling back to normal allocation process") - d
		}
		t.Logf("| %s | %d | %d | %d | %d | %d / %d / %d |", c.name, sessions, whole, onNominated, leaked, accepted, refusedDomain, refusedLater)
		if leaked > 0 {
			t.Errorf("%s: %d pods in the excluded domain", c.name, leaked)
		}
	}
}
