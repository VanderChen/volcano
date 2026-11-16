/*
Round-8 behaviour analysis for issue 004, probe E. Needs the variant of
scope_repair.go in ../variants (test overlay), on top of everything probes A-D
need. It measures three things the round-8 prototype cannot show:

  - how often a ladder retry repeats an order that was already tried in the
    same container (RepairRecord.Repeat);
  - a rule that keeps the order of round 6 (last blocked first) and ends like
    the ladder (no SubJob outside the promoted set was blocked): "recent";
  - the sort key when CPU is not the contended resource ("dominant").
*/

package allocate

import (
	"fmt"
	"os"
	"testing"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
)

var (
	r8LadderDominant = r8Rule{name: "ladder, dominant-share key", rule: "ladder", key: "dominant"}
	r8Recent         = r8Rule{name: "recent: last blocked first, ends like the ladder", rule: "recent"}
)

type r8Tally struct {
	scheduled, missed         int
	retried, pending          int
	retries, repeats          int
	repeatAttempts            int
	maxJob, maxContainer      int
	attemptsPending           int64
	lostVsBudget, gainedVsBud []int64
}

const r8TallyHeader = "| rule | scheduled | missed (legal placement known) | Jobs that retried | of them still pending | retries started | of them with an order already tried in the container (task attempts) | most by one Job | most by one Job in one container | task attempts of the Jobs that retried and stayed pending | scheduled with budget 4, not by this rule | scheduled by this rule, not with budget 4 |"

func (tl r8Tally) row(name string) string {
	return fmt.Sprintf("| %s | %d | %d | %d | %d | %d | %d (%d) | %d | %d | %d | %d %v | %d %v |", name, tl.scheduled, tl.missed, tl.retried, tl.pending,
		tl.retries, tl.repeats, tl.repeatAttempts, tl.maxJob, tl.maxContainer, tl.attemptsPending, len(tl.lostVsBudget), tl.lostVsBudget, len(tl.gainedVsBud), tl.gainedVsBud)
}

func r8CompareRules(t *testing.T, name string, seeds []int64, scope bool, gen func(int64) *singleJobScenario,
	legal func(seed int64, placement map[string]string) string, feasible func(int64) string, rules []r8Rule) {
	tallies := make([]r8Tally, len(rules))
	for _, seed := range seeds {
		none := r8RunRule(t, gen(seed), scope, r8None)
		known := ""
		budgetPlaced := false
		for i, rule := range rules {
			tl := &tallies[i]
			o := none
			if !none.placed {
				o = r8RunRule(t, gen(seed), scope, rule)
			}
			if msg := legal(seed, o.placement); msg != "" {
				t.Errorf("%s seed %d, %s: illegal placement: %s", name, seed, rule.name, msg)
			}
			if i == 0 {
				budgetPlaced = o.placed
			}
			switch {
			case o.placed:
				tl.scheduled++
				if !budgetPlaced {
					tl.gainedVsBud = append(tl.gainedVsBud, seed)
				}
			default:
				if known == "" {
					known = feasible(seed)
				}
				if known == "yes" {
					tl.missed++
				}
				if budgetPlaced {
					tl.lostVsBudget = append(tl.lostVsBudget, seed)
				}
			}
			if o.placed && known == "" && !none.placed {
				if known = feasible(seed); known == "no" {
					t.Errorf("%s seed %d, %s: scheduled although the oracle finds no legal placement", name, seed, rule.name)
				}
			}
			if len(o.repairs) == 0 {
				continue
			}
			tl.retried++
			tl.retries += len(o.repairs)
			if !o.placed {
				tl.pending++
				tl.attemptsPending += o.attempts
			}
			perContainer := map[string]int{}
			for _, record := range o.repairs {
				perContainer[record.Container]++
				tl.maxContainer = max(tl.maxContainer, perContainer[record.Container])
				if record.Repeat {
					tl.repeats++
					tl.repeatAttempts += record.TaskTrials
				}
			}
			tl.maxJob = max(tl.maxJob, len(o.repairs))
		}
	}
	t.Logf("%s: %d scenarios", name, len(seeds))
	t.Log(r8TallyHeader)
	t.Log("|---|---|---|---|---|---|---|---|---|---|---|---|")
	for i, rule := range rules {
		t.Log(tallies[i].row(rule.name))
	}
}

// E1: the rules side by side, the first one (budget 4) is the reference.
func TestR8E1Rules(t *testing.T) {
	family, found := r8Families()[os.Getenv("VC_R8_FAMILY")]
	if !found {
		t.Skip("set VC_R8_FAMILY")
	}
	legal := func(seed int64, placement map[string]string) string {
		return illegalPlacement(family.gen(seed).tc, placement)
	}
	r8CompareRules(t, family.name, family.seeds, family.scope, family.gen, legal, family.feasible,
		[]r8Rule{r8Budget4, r8Ladder, r8Recent, r8Class, r8MTF})
}

// r8SwapToMemory turns a CPU-contended scenario into the same scenario with
// memory as the contended resource: a node with C CPU gets C Gi of memory and
// 64 CPU, a pod asking for c CPU asks for c Gi and 1 CPU.
func r8SwapToMemory(tc *uthelper.TestCommonStruct) {
	for _, node := range tc.Nodes {
		cpu := node.Status.Allocatable.Cpu().Value()
		alloc := api.BuildResourceList("64", fmt.Sprintf("%dGi", cpu), []api.ScalarResource{{Name: "pods", Value: "110"}}...)
		node.Status.Allocatable, node.Status.Capacity = alloc, alloc
	}
	for _, pod := range tc.Pods {
		cpu := pod.Spec.Containers[0].Resources.Requests.Cpu().Value()
		pod.Spec.Containers[0].Resources.Requests = api.BuildResourceList("1", fmt.Sprintf("%dGi", cpu))
	}
}

// E2: the same families with memory as the contended resource. The key of the
// round-8 prototype sums CPU only, so "larger request first" sees equal
// requests everywhere and falls back to the queue order.
func TestR8E2MemoryContended(t *testing.T) {
	family, found := r8Families()[os.Getenv("VC_R8_FAMILY")]
	if !found {
		t.Skip("set VC_R8_FAMILY")
	}
	gen := func(seed int64) *singleJobScenario {
		scenario := family.gen(seed)
		r8SwapToMemory(scenario.tc)
		return scenario
	}
	// Legality and feasibility are judged on the CPU form of the scenario:
	// same pods, same nodes, same numbers.
	legal := func(seed int64, placement map[string]string) string {
		return illegalPlacement(family.gen(seed).tc, placement)
	}
	r8CompareRules(t, family.name+", memory contended", family.seeds, family.scope, gen, legal, family.feasible,
		[]r8Rule{r8Budget4, r8Ladder, r8LadderDominant, r8Recent, r8MTF})
}
