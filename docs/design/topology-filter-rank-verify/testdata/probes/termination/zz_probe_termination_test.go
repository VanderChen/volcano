/*
Round-8 probes for issue 004 (upstream prototype only): how the retry that
reorders SubJobs should end. Needs probes/common, probes/history,
probes/prototype, probes/prototype2, probes/prototype2-ext,
probes/termination-common and the round-8 prototype patch.

Rules compared (Action.repairRule and the switches below):

	no retry
	round 6    the blocked SubJobs move to the front; ends at a repeated order
	           or when the configured budget (4) is used up
	budget 256 the same with a budget that stands in for "no budget": without
	           any budget one Job of 36 SubJobs did not finish in minutes
	ladder     the set of promoted SubJobs only grows; it goes first, sorted
	           most-constrained first; the others keep their queue order.
	           How the set grows when SubJobs are blocked:
	             one at a time   the blocked SubJobs join
	             doubling        the blocked SubJobs join; when a class of
	                             interchangeable SubJobs that already has
	                             promoted members is blocked again, the
	                             number of its promoted members doubles
	                                                            (the design)
	             two steps       ...the whole policy joins
	             whole policy    a blocked SubJob takes its policy along
	sorted     one retry with every SubJob sorted most-constrained first

A promoted SubJob that is blocked again (Action.repairReblock): its tier limit
understated how constrained it is. In the design it sorts from then on with
the narrowest tier limit of the promoted set (blocked last first), provided a
promoted SubJob ahead of it is not interchangeable with it; otherwise the
container ends. The row "moves only inside its tier limit" keeps it behind
the promoted SubJobs with a narrower limit. The row "a container ends as soon
as a promoted SubJob is blocked again" is the cheapest rule, without any move.

Steps (Action.repairSteps): in the design a container ends after as many
steps as the promoted set needs at most to take in every SubJob: the sum over
the classes of interchangeable SubJobs of 1 + ceil(log2(members)), never more
than the number of SubJobs. The move does not raise this limit. The row "as
many steps as the Job has SubJobs" raises it to the number of SubJobs.

The design also has three rules that the rows "the design ..." switch off one
at a time:

	counting condition (Action.repairPrecheck)  a container is not retried
	    when resources alone prove that it holds no placement: per tier limit,
	    more SubJobs need a domain of that tier than the domains have room for
	promoted and blocked again (Action.repairStop)  a container is finished
	    when a promoted SubJob is blocked again and cannot move; without it,
	    only when a retry blocks nothing new and nothing moves
	interchangeable orders tried once (Action.repairDedup)  two orders that
	    differ only in which of several interchangeable SubJobs comes first
	    are dry-run once. Interchangeable: same policy, and the pending tasks
	    look the same to the scheduler (requests, node selector, node
	    affinity, tolerations, host ports, priority, task role); a SubJob
	    with running tasks, a nomination, volume or resource claims,
	    inter-pod affinity or topology spread is interchangeable with none.

Every container the retry looks at ends for exactly one reason
(DecisionTrace.RepairEnds); the probes assert it and count the reasons.

Order inside the promoted set (Action.repairKey). The design: narrower tier
limit first; among SubJobs with the same limit, the ones blocked last go
first. "larger request first": narrower tier limit, then larger request, then
queue order. "blocked last goes first whatever the tier limit": as in round 6.
*/

package allocate

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"

	schedulingv1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

type termConfig struct {
	name      string
	budget    int
	order     string
	rule, key string
	// every: an order is dry-run even when it differs from a tried one only
	// in which of several interchangeable SubJobs comes first.
	every bool
	// goOn: a container is not finished when a promoted SubJob is blocked
	// again, only when a retry blocks nothing new.
	goOn bool
	// noCount: the counting condition is not checked before a container is
	// retried.
	noCount bool
	// reblock "end": a container ends as soon as a promoted SubJob is blocked
	// again. "limit": it moves in front of the promoted SubJobs with its own
	// tier limit. The design (""): it moves to the front of the promoted
	// set, whatever the tier limits.
	reblock string
	// steps "subjobs": a container ends after as many steps as the Job has
	// SubJobs. The design (""): after as many steps as the promoted set
	// needs at most to take in every SubJob (per class of interchangeable
	// SubJobs 1 + ceil(log2(members))).
	steps string
}

func (c termConfig) setenv(t *testing.T) {
	// Read by New(); environment switches so that the probe also builds
	// against a prototype without the fields.
	on := c.rule != ""
	t.Setenv("VC_PROBE_REPAIR_DEDUP", map[bool]string{true: "1"}[on && !c.every])
	t.Setenv("VC_PROBE_REPAIR_STOP", map[bool]string{true: "1"}[on && !c.goOn])
	t.Setenv("VC_PROBE_REPAIR_PRECHECK", map[bool]string{true: "nodes"}[on && !c.noCount])
}

// designKey is the order inside the promoted set that the design uses.
const designKey = "limit-recent"

func termConfigs() []termConfig {
	return []termConfig{
		{name: "no retry"},
		{name: "round 6: move to front, budget 4", budget: 4, order: "reserve"},
		{name: "move to front, budget 256", budget: 256},
		{name: "the design", rule: "double", key: designKey},
		{name: "the design without the counting condition", rule: "double", key: designKey, noCount: true},
		{name: "the design, a promoted SubJob that is blocked again and cannot move does not end the container", rule: "double", key: designKey, goOn: true},
		{name: "the design, every order tried", rule: "double", key: designKey, every: true},
		{name: "ladder, one SubJob at a time", rule: "ladder", key: designKey},
		{name: "ladder, two steps per policy", rule: "twostep", key: designKey},
		{name: "ladder, whole policy at once", rule: "class", key: designKey},
		{name: "one sorted retry", rule: "sorted"},
		{name: "the design, larger request first inside the promoted set", rule: "double"},
		{name: "the design, blocked last goes first whatever the tier limit", rule: "double", key: "recent"},
		{name: "the design, a container ends as soon as a promoted SubJob is blocked again", rule: "double", key: designKey, reblock: "end"},
		{name: "the design, a promoted SubJob blocked again moves only inside its tier limit", rule: "double", key: designKey, reblock: "limit"},
		{name: "the design, a container ends after as many steps as the Job has SubJobs", rule: "double", key: designKey, steps: "subjobs"},
	}
}

type termTally struct {
	scheduled, missed    int
	retried, pending     int // Jobs that entered the retry; of them still pending
	retries              int
	maxJob, maxContainer int // most retries by one Job; by one Job in one container
	worst                string
	attempts             int64 // task-level dry-runs, all scenarios
	attemptsPending      int64 // of the Jobs that retried and stayed pending
	nodeChecks           int64 // predicate calls, all scenarios
	moved                int   // scheduled without retry, placed differently now
	stopped              int   // Jobs whose retry was stopped by the budget
	skipped              int   // containers not retried: the counting condition fails
	maxSteps             int   // largest limit on the steps in one container
	elapsed              time.Duration
}

func (tl *termTally) add(seed int64, records []RepairRecord, placed, feasible bool, attempts, nodeChecks int64) {
	switch {
	case placed:
		tl.scheduled++
	case feasible:
		tl.missed++
	}
	tl.attempts += attempts
	tl.nodeChecks += nodeChecks
	if len(records) == 0 {
		return
	}
	tl.retried++
	tl.retries += len(records)
	if !placed {
		tl.pending++
		tl.attemptsPending += attempts
	}
	perContainer := map[string]int{}
	for _, record := range records {
		perContainer[record.Container]++
		tl.maxContainer = max(tl.maxContainer, perContainer[record.Container])
	}
	if len(records) > tl.maxJob {
		tl.maxJob, tl.worst = len(records), fmt.Sprintf("seed %d", seed)
	}
}

const termHeader = "| rule | scheduled | missed | Jobs that retried | of them still pending | retries started | most by one Job | most by one Job in one container | Jobs stopped by the budget | containers the counting condition rules out | task attempts, all scenarios | task attempts of the Jobs that retried and stayed pending | node predicate calls | placed differently from the run without retry | seconds |"

func (tl termTally) row(name string) string {
	return fmt.Sprintf("| %s | %d | %d | %d | %d | %d | %d (%s) | %d | %d | %d | %d | %d | %d | %d | %.1f |", name, tl.scheduled, tl.missed, tl.retried, tl.pending,
		tl.retries, tl.maxJob, tl.worst, tl.maxContainer, tl.stopped, tl.skipped, tl.attempts, tl.attemptsPending, tl.nodeChecks, tl.moved, tl.elapsed.Seconds())
}

// runTermFamily runs every rule on the scenarios of one family.
// feasible: seed -> a legal placement is known to exist. subJobs: seed ->
// number of SubJobs of the Job, classes: number of SubGroup policies.
func runTermFamily(t *testing.T, name string, seeds []int64, scope bool, gen func(seed int64) *singleJobScenario, feasible map[int64]bool, knowInfeasible bool) {
	// In the scale families and the node-pool family the SubGroups of a
	// policy have the same pods, so a class is a policy and the limit on the
	// steps of the design is known from the scenario.
	sameSpecPerPolicy := strings.Contains(name, "3 policies x") || strings.Contains(name, "node pools")
	configs := termConfigs()
	tallies := make([]termTally, len(configs))
	baseline := map[int64]map[string]string{}
	// Seeds each rule schedules, to compare rules scenario by scenario.
	scheduledBy := make([]map[int64]bool, len(configs))
	for i := range scheduledBy {
		scheduledBy[i] = map[int64]bool{}
	}
	// Task attempts per scenario, and why the containers ended.
	attemptsBy := make([]map[int64]int64, len(configs))
	ends := make([]map[string]int, len(configs))
	for i := range attemptsBy {
		attemptsBy[i], ends[i] = map[int64]int64{}, map[string]int{}
	}
	for i, cfg := range configs {
		started := time.Now()
		for _, seed := range seeds {
			scenario := gen(seed)
			cfg.setenv(t)
			res, action := runRound2(t, scenario.tc, modeRankedFit, round2{scope: scope, budget: cfg.budget}, func(a *Action) {
				a.repairOrder, a.repairRule, a.repairKey, a.repairReblock, a.repairSteps = cfg.order, cfg.rule, cfg.key, cfg.reblock, cfg.steps
			}, nil)
			placement := jobPlacement(res)
			if msg := illegalPlacement(scenario.tc, placement); msg != "" {
				t.Errorf("%s seed %d, %s: illegal placement: %s", name, seed, cfg.name, msg)
			}
			if n := len(placement); n != 0 && n != scenario.pods {
				t.Errorf("%s seed %d, %s: partial result for a strict gang: %d of %d pods", name, seed, cfg.name, n, scenario.pods)
			}
			placed := len(placement) == scenario.pods
			scheduledBy[i][seed] = placed
			if placed && knowInfeasible && !feasible[seed] {
				t.Errorf("%s seed %d, %s: scheduled although the oracle finds no legal placement", name, seed, cfg.name)
			}
			if i == 0 {
				baseline[seed] = placement
			} else if len(baseline[seed]) > 0 && fmt.Sprint(baseline[seed]) != fmt.Sprint(placement) {
				tallies[i].moved++
				t.Errorf("%s seed %d, %s: scheduled without retry, placed differently now", name, seed, cfg.name)
			}
			tallies[i].add(seed, action.trace.Repairs, placed, feasible[seed], res.counters.prePredicate.Load(), res.counters.predicate.Load())
			tallies[i].stopped += len(action.trace.RepairBudgetExhausted)
			tallies[i].skipped += len(action.trace.RepairSkips)
			attemptsBy[i][seed] = res.counters.prePredicate.Load()
			if cfg.rule != "" {
				if msg := checkRepairEnds(action.trace); msg != "" {
					t.Errorf("%s seed %d, %s: %s", name, seed, cfg.name, msg)
				}
				for _, end := range action.trace.RepairEnds {
					ends[i][end.Reason]++
					tallies[i].maxSteps = max(tallies[i].maxSteps, end.MaxSteps)
				}
			}

			// Structural bounds of the rules that end by themselves.
			subJobs, policies, doubling := 0, 0, 0
			for _, pg := range scenario.tc.PodGroups {
				if pg.Name == "job" {
					policies = len(pg.Spec.SubGroupPolicy)
					for _, policy := range pg.Spec.SubGroupPolicy {
						groups := int(*policy.MinSubGroups)
						subJobs += groups
						// One step for the first members, then the promoted
						// members of the policy at least double.
						doubling++
						for n := 1; n < groups; n *= 2 {
							doubling++
						}
					}
				}
			}
			perContainer := map[string]int{}
			for _, record := range action.trace.Repairs {
				perContainer[record.Container]++
			}
			for container, n := range perContainer {
				bound := -1
				switch cfg.rule {
				case "ladder", "double", "twostep", "class":
					// Never more retries in a container than SubJobs. The
					// limit of the rule itself, which depends on the classes
					// of interchangeable SubJobs, is checked by
					// checkRepairEnds.
					bound = subJobs
				case "sorted":
					bound = 1
				}
				if sameSpecPerPolicy && (cfg.rule == "double" && cfg.steps == "") {
					// The SubGroups of a policy are interchangeable here.
					bound = min(doubling, subJobs)
				}
				_ = policies
				if bound >= 0 && n > bound {
					t.Errorf("%s seed %d, %s: %d retries in %s, bound %d", name, seed, cfg.name, n, container, bound)
				}
			}
			if cfg.rule != "" && len(action.trace.RepairBudgetExhausted) > 0 {
				t.Errorf("%s seed %d, %s: reported an unfinished search", name, seed, cfg.name)
			}
		}
		tallies[i].elapsed = time.Since(started)
	}
	known := 0
	for _, seed := range seeds {
		if feasible[seed] {
			known++
		}
	}
	t.Logf("%s: %d scenarios, %d with a known legal placement", name, len(seeds), known)
	t.Log(termHeader)
	t.Log("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
	for i, cfg := range configs {
		t.Log(tallies[i].row(cfg.name))
	}
	// Scenario by scenario against the design: what each other rule
	// schedules that the design does not, and the other way round.
	design := -1
	for i, cfg := range configs {
		if cfg.name == "the design" {
			design = i
		}
	}
	for i, cfg := range configs {
		if i == design || design < 0 || cfg.name == "no retry" {
			continue
		}
		var only, gained []int64
		for _, seed := range seeds {
			switch {
			case scheduledBy[i][seed] && !scheduledBy[design][seed]:
				only = append(only, seed)
			case !scheduledBy[i][seed] && scheduledBy[design][seed]:
				gained = append(gained, seed)
			}
		}
		if len(gained) > 12 {
			t.Logf("%s: schedules %d Jobs the design does not %v; the design schedules %d Jobs it does not", cfg.name, len(only), only, len(gained))
		} else {
			t.Logf("%s: schedules %d Jobs the design does not %v; the design schedules %d Jobs it does not %v", cfg.name, len(only), only, len(gained), gained)
		}
	}
	// Why the containers ended.
	t.Logf("%s: how the retry ended, containers", name)
	t.Log("| rule | " + strings.Join(endReasons, " | ") + " | largest limit on the steps in one container |")
	t.Log("|---|---|---|---|---|---|---|---|---|---|")
	for i, cfg := range configs {
		if cfg.rule == "" {
			continue
		}
		row := "| " + cfg.name
		for _, reason := range endReasons {
			row += fmt.Sprintf(" | %d", ends[i][reason])
		}
		t.Log(row + fmt.Sprintf(" | %d |", tallies[i].maxSteps))
	}
	// What a Job that stays pending costs: the Jobs that neither the design
	// nor "move to front, budget 4" schedules pay this in every cycle.
	if design < 0 {
		return
	}
	const noRetry, budget4 = 0, 1
	var both int
	var sum [3]int64
	worst4, worst0 := 0.0, 0.0
	for _, seed := range seeds {
		if scheduledBy[budget4][seed] || scheduledBy[design][seed] {
			continue
		}
		both++
		for n, i := range []int{noRetry, budget4, design} {
			sum[n] += attemptsBy[i][seed]
		}
		if attemptsBy[budget4][seed] > 0 {
			worst4 = max(worst4, float64(attemptsBy[design][seed])/float64(attemptsBy[budget4][seed]))
		}
		if attemptsBy[noRetry][seed] > 0 {
			worst0 = max(worst0, float64(attemptsBy[design][seed])/float64(attemptsBy[noRetry][seed]))
		}
	}
	t.Logf("%s: Jobs pending under both the design and budget 4: %d; their task attempts: no retry %d, budget 4 %d, the design %d; the design / budget 4 = %.2f, the design / no retry = %.2f; worst Job: %.2f and %.2f",
		name, both, sum[0], sum[1], sum[2], float64(sum[2])/float64(max(sum[1], 1)), float64(sum[2])/float64(max(sum[0], 1)), worst4, worst0)
}

func seedRange(n int64) []int64 {
	seeds := make([]int64, 0, n)
	for seed := int64(1); seed <= n; seed++ {
		seeds = append(seeds, seed)
	}
	return seeds
}

// T1: the two oracle families of rounds 2-6 (at most 6 SubJobs). The test
// harness keeps about 1 MB per session, and the two families together are
// 35200 sessions: run them in separate processes (T1Mixed, T1Contention).
func TestProto8T1OracleFamilies(t *testing.T) { termOracleFamilies(t, -1) }
func TestProto8T1Mixed(t *testing.T)          { termOracleFamilies(t, 0) }
func TestProto8T1Contention(t *testing.T)     { termOracleFamilies(t, 1) }

func termOracleFamilies(t *testing.T, only int) {
	families := []struct {
		name  string
		n     int64
		scope bool
		gen   func(seed int64) *singleJobScenario
	}{
		{"mixed (R4), usable region on", 1200, true, func(seed int64) *singleJobScenario {
			scenario := genSingleJobScenario(seed)
			mixSizes(scenario, seed)
			return scenario
		}},
		{"SubGroup contention (R5)", 1000, false, genContentionScenario},
	}
	for i, family := range families {
		if only >= 0 && i != only {
			continue
		}
		feasible := map[int64]bool{}
		for seed := int64(1); seed <= family.n; seed++ {
			feasible[seed] = extractOracleProblem(family.gen(seed).tc).minTier() > 0
		}
		runTermFamily(t, family.name, seedRange(family.n), family.scope, family.gen, feasible, true)
	}
}

// ---- larger Jobs -----------------------------------------------------------

// genScaleScenario builds one Job with three SubGroup policies of `groups`
// SubGroups each on 4 zones. A legal placement is planted first and the rest
// of the cluster is filled around it, so capacity is tight and a legal
// placement is known to exist. perturb then takes 2 CPU away on some planted
// nodes and gives the same amount back elsewhere: the planted placement is
// gone, total capacity is unchanged, and whether another legal placement
// exists is not known. Returns nil when planting fails for this seed.
func genScaleScenario(seed int64, groups int, perturb bool) *singleJobScenario {
	rng := rand.New(rand.NewSource(seed*15485863 + int64(groups)))
	const nodeCPU = 16
	zones, racks, perRack := 4, 4, 2
	if groups >= 8 {
		racks = 8
	}
	topo := buildProbeTopo(zones, racks, perRack, fmt.Sprint(nodeCPU), "64Gi", nil)
	pooled := map[string]bool{}
	for _, rack := range topo.racks {
		pooled[rack] = rng.Intn(5) < 2
	}
	byRack, byZone := map[string][]string{}, map[string][]string{}
	for _, node := range topo.nodes {
		rack := rackOfNode(node.Name)
		if pooled[rack] {
			node.Labels["pool"] = "x"
		}
		byRack[rack] = append(byRack[rack], node.Name)
		byZone[zoneOfNode(node.Name)] = append(byZone[zoneOfNode(node.Name)], node.Name)
	}
	zoneNames := make([]string, 0, zones)
	for z := 0; z < zones; z++ {
		zoneNames = append(zoneNames, fmt.Sprintf("z%d", z))
	}

	target := util.BuildPodGroup("job", "c1", "q1", 0, nil, schedulingv1.PodGroupInqueue)
	var policies []sgPolicy
	var summary []string
	// The test harness records events through a recorder with room for 100:
	// a Job of more than 100 pods that stays pending blocks the session.
	maxSize := 3
	if groups > 8 {
		maxSize = 2
	}
	for i := 0; i < 3; i++ {
		p := sgPolicy{
			name: fmt.Sprintf("p%d", i), cpu: []int{2, 4, 6, 8}[rng.Intn(4)], size: 1 + rng.Intn(maxSize), groups: groups,
			tier: []int{1, 1, 2}[rng.Intn(3)], pinned: rng.Intn(10) < 3,
		}
		policies = append(policies, p)
		target.Spec.SubGroupPolicy = append(target.Spec.SubGroupPolicy, subGroupPolicySpec(p))
		summary = append(summary, fmt.Sprintf("%s: %d groups x %d x %dcpu tier %d pinned=%t", p.name, p.groups, p.size, p.cpu, p.tier, p.pinned))
	}

	planted := map[string]int{}
	plant := func(p sgPolicy) bool {
		for try := 0; try < 60; try++ {
			var nodes []string
			if p.tier == 1 {
				nodes = byRack[topo.racks[rng.Intn(len(topo.racks))]]
			} else {
				nodes = byZone[zoneNames[rng.Intn(zones)]]
			}
			extra := map[string]int{}
			ok := true
			for i := 0; i < p.size && ok; i++ {
				var fits []string
				for _, node := range nodes {
					if p.pinned && !pooled[rackOfNode(node)] {
						continue
					}
					if nodeCPU-planted[node]-extra[node] >= p.cpu {
						fits = append(fits, node)
					}
				}
				if len(fits) == 0 {
					ok = false
					break
				}
				extra[fits[rng.Intn(len(fits))]] += p.cpu
			}
			if ok {
				for node, cpu := range extra {
					planted[node] += cpu
				}
				return true
			}
		}
		return false
	}
	// Plant in random order so that no policy gets the cluster to itself.
	var todo []sgPolicy
	for _, p := range policies {
		for g := 0; g < p.groups; g++ {
			todo = append(todo, p)
		}
	}
	rng.Shuffle(len(todo), func(i, j int) { todo[i], todo[j] = todo[j], todo[i] })
	for _, p := range todo {
		if !plant(p) {
			return nil
		}
	}

	slack := map[string]int{}
	for _, node := range topo.nodes {
		left := nodeCPU - planted[node.Name]
		slack[node.Name] = min([]int{0, 0, 0, 2, 4}[rng.Intn(5)], left)
	}
	if perturb {
		var tight, loose []string
		for _, node := range topo.nodes {
			if planted[node.Name] > 0 && slack[node.Name] == 0 {
				tight = append(tight, node.Name)
			} else if nodeCPU-planted[node.Name]-slack[node.Name] >= 2 {
				loose = append(loose, node.Name)
			}
		}
		rng.Shuffle(len(tight), func(i, j int) { tight[i], tight[j] = tight[j], tight[i] })
		rng.Shuffle(len(loose), func(i, j int) { loose[i], loose[j] = loose[j], loose[i] })
		n := min(1+rng.Intn(3), len(tight), len(loose))
		if n == 0 {
			return nil
		}
		for i := 0; i < n; i++ {
			slack[tight[i]] -= 2 // the filler eats into the planted share
			slack[loose[i]] += 2
		}
	}

	pgs := []*schedulingv1.PodGroup{util.BuildPodGroup("filler", "c1", "q1", 0, nil, schedulingv1.PodGroupRunning)}
	var pods []*v1.Pod
	for i, node := range topo.nodes {
		if fill := nodeCPU - planted[node.Name] - slack[node.Name]; fill > 0 {
			pods = append(pods, util.BuildPod("c1", fmt.Sprintf("filler-%03d", i), node.Name, v1.PodRunning, api.BuildResourceList(fmt.Sprint(fill), "1Gi"),
				"filler", map[string]string{"volcano.sh/task-spec": "filler"}, nil))
		}
	}
	perm := rng.Perm(3 * groups)
	next := 0
	jobPods := subGroupPods("job", policies, func() int { next++; return perm[next-1] })
	target.Spec.MinMember = int32(len(jobPods))
	pgs = append(pgs, target)
	pods = append(pods, jobPods...)
	tc := &uthelper.TestCommonStruct{Name: fmt.Sprintf("scale-%d-%d", groups, seed), PodGroups: pgs, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return &singleJobScenario{tc: tc, pods: len(jobPods),
		summary: fmt.Sprintf("topo %dx%dx%d; %s", zones, racks, perRack, joinStrings(summary))}
}

func joinStrings(parts []string) string {
	out := ""
	for i, part := range parts {
		if i > 0 {
			out += "; "
		}
		out += part
	}
	return out
}

func termScale(t *testing.T, perturb bool) {
	scenarios := 120
	if v, err := strconv.Atoi(os.Getenv("VC_PROBE_T2_SCENARIOS")); err == nil {
		scenarios = v
	}
	for _, groups := range []int{2, 4, 8, 12} {
		var seeds []int64
		feasible := map[int64]bool{}
		for seed := int64(1); len(seeds) < scenarios && seed < int64(scenarios)*50; seed++ {
			if genScaleScenario(seed, groups, perturb) == nil {
				continue
			}
			seeds = append(seeds, seed)
			feasible[seed] = !perturb
		}
		kind := "planted legal placement"
		if perturb {
			kind = "planted placement removed, total capacity unchanged"
		}
		runTermFamily(t, fmt.Sprintf("%d SubJobs (3 policies x %d), %s", 3*groups, groups, kind), seeds, false,
			func(seed int64) *singleJobScenario { return genScaleScenario(seed, groups, perturb) }, feasible, false)
	}
}

// T2: larger Jobs with a planted legal placement.
func TestProto8T2ScalePlanted(t *testing.T) { termScale(t, false) }

// T3: the same Jobs after the planted placement was removed.
func TestProto8T3ScalePerturbed(t *testing.T) { termScale(t, true) }

// ---- SubGroups with node pools of their own ---------------------------------

// genPoolScenario: one zone, racks of one node, and a rack has room for
// exactly one SubGroup. Every policy has one SubGroup of one pod that is
// limited to a rack and carries a node selector of its own, which admits one
// to three racks. A legal placement is a matching of SubGroups to racks, so
// the generator decides exactly whether one exists. The tier limits are all
// the same: nothing in the order "narrower tier limit first" tells the
// SubGroups apart.
func genPoolScenario(seed int64) (*singleJobScenario, bool) {
	rng := rand.New(rand.NewSource(seed*7919 + 17))
	k := 4 + rng.Intn(5)
	racks := k + rng.Intn(3)
	usable := make([][]int, k)
	for i := range usable {
		usable[i] = rng.Perm(racks)[:1+rng.Intn(3)]
	}
	topo := buildProbeTopo(1, racks, 1, "4", "16Gi", func(_, rack, _ int, n *v1.Node) {
		for i, set := range usable {
			for _, r := range set {
				if r == rack {
					n.Labels[fmt.Sprintf("pool-%d", i)] = "y"
				}
			}
		}
	})
	target := util.BuildPodGroup("job", "c1", "q1", int32(k), nil, schedulingv1.PodGroupInqueue)
	perm := rng.Perm(k)
	var pods []*v1.Pod
	for i := 0; i < k; i++ {
		name := fmt.Sprintf("p%d", i)
		target.Spec.SubGroupPolicy = append(target.Spec.SubGroupPolicy, subGroupPolicySpec(sgPolicy{name: name, size: 1, groups: 1, tier: 1}))
		pods = append(pods, util.BuildPod("c1", fmt.Sprintf("job-%s-g%d-p0", name, perm[i]), "", v1.PodPending, api.BuildResourceList("4", "1Gi"), "job",
			map[string]string{"volcano.sh/task-spec": name, "role": name, "idx": fmt.Sprint(perm[i])}, map[string]string{fmt.Sprintf("pool-%d", i): "y"}))
	}
	// Maximum matching (augmenting paths).
	rackOf := make([]int, racks)
	for r := range rackOf {
		rackOf[r] = -1
	}
	var augment func(i int, visited []bool) bool
	augment = func(i int, visited []bool) bool {
		for _, r := range usable[i] {
			if visited[r] {
				continue
			}
			visited[r] = true
			if rackOf[r] < 0 || augment(rackOf[r], visited) {
				rackOf[r] = i
				return true
			}
		}
		return false
	}
	matched := 0
	for i := 0; i < k; i++ {
		if augment(i, make([]bool, racks)) {
			matched++
		}
	}
	tc := &uthelper.TestCommonStruct{Name: fmt.Sprintf("pools-%d", seed), PodGroups: []*schedulingv1.PodGroup{target}, Pods: pods, Queues: probeQueue()}
	topo.apply(tc)
	return &singleJobScenario{tc: tc, pods: k, summary: fmt.Sprintf("%d SubGroups, %d racks, usable %v", k, racks, usable)}, matched == k
}

// T8: every SubGroup has a node pool of its own (the class of Theorem 6).
// Here "move the blocked SubGroup to the front" without a bound always finds
// a legal placement. The design moves a promoted SubGroup that is blocked
// again to the front as well, but stops after as many steps as there are
// SubGroups, and may miss a placement.
func TestProto8T8NodePools(t *testing.T) {
	const scenarios = 1000
	feasible := map[int64]bool{}
	for seed := int64(1); seed <= scenarios; seed++ {
		_, feasible[seed] = genPoolScenario(seed)
	}
	runTermFamily(t, "SubGroups with node pools of their own (4 to 8 SubGroups, one policy each)", seedRange(scenarios), false,
		func(seed int64) *singleJobScenario { scenario, _ := genPoolScenario(seed); return scenario }, feasible, true)
}

// T4: the optional step "retry a layer before the search moves to a wider
// one", with the ladder. Same scenarios and columns as R4.
func TestProto8T4PerLayer(t *testing.T) {
	const scenarios = 1200
	configs := []struct {
		name     string
		mode     protoMode
		r        round2
		rule     string
		key      string
		order    string
		perLayer bool
	}{
		{name: "current search", mode: modeExhaustiveDet},
		{name: "ranked + region", mode: modeRankedFit, r: round2{scope: true}},
		{name: "+ retry after the last layer (the design)", mode: modeRankedFit, r: round2{scope: true}, rule: "double", key: designKey},
		{name: "+ retry before moving to a wider layer", mode: modeRankedFit, r: round2{scope: true}, rule: "double", key: designKey, perLayer: true},
		{name: "round 6: + move to front, budget 4, after the last layer", mode: modeRankedFit, r: round2{scope: true, budget: 4}, order: "reserve"},
		{name: "round 6: + move to front, budget 8, before moving to a wider layer", mode: modeRankedFit, r: round2{scope: true, budget: 8}, perLayer: true},
	}
	type tally struct {
		scheduled, missed, wider, lost, moved, retries int
		attemptsOK, attemptsFail                       int64
	}
	tallies := make([]tally, len(configs))
	feasible, hardFeasible := 0, 0
	for seed := int64(1); seed <= scenarios; seed++ {
		reference := genSingleJobScenario(seed)
		mixSizes(reference, seed)
		problem := extractOracleProblem(reference.tc)
		best := problem.minTier()
		if best > 0 {
			feasible++
			if problem.jobTier > 0 {
				hardFeasible++
			}
		}
		var current map[string]string
		for i, cfg := range configs {
			scenario := genSingleJobScenario(seed)
			mixSizes(scenario, seed)
			termConfig{rule: cfg.rule}.setenv(t)
			res, action := runRound2(t, scenario.tc, cfg.mode, cfg.r, func(a *Action) {
				a.repairPerLayer, a.repairOrder, a.repairRule, a.repairKey = cfg.perLayer, cfg.order, cfg.rule, cfg.key
			}, nil)
			placement := jobPlacement(res)
			if msg := illegalPlacement(scenario.tc, placement); msg != "" {
				t.Errorf("seed %d %s: illegal placement: %s", seed, cfg.name, msg)
			}
			if i == 0 {
				current = placement
			}
			tl := &tallies[i]
			tl.retries += len(action.trace.Repairs)
			if len(current) > 0 {
				tl.attemptsOK += res.counters.prePredicate.Load()
			} else {
				tl.attemptsFail += res.counters.prePredicate.Load()
			}
			switch {
			case len(placement) > 0 && best == 0:
				t.Errorf("seed %d %s: scheduled although the oracle finds no legal placement", seed, cfg.name)
			case len(placement) > 0:
				tl.scheduled++
				if problem.jobTier > 0 && placementTier(placement) > best {
					tl.wider++
				}
			case best > 0:
				tl.missed++
			}
			if len(current) > 0 && len(placement) == 0 {
				tl.lost++
			}
			if len(current) > 0 && len(placement) > 0 && fmt.Sprint(current) != fmt.Sprint(placement) {
				tl.moved++
			}
		}
	}
	t.Logf("%d single-job scenarios; oracle: %d have a legal placement (%d of them with Job-level hard topology)", scenarios, feasible, hardFeasible)
	t.Logf("| configuration | scheduled | missed | wider tier than needed | lost vs current | placed differently vs current | retries started | task attempts, current schedules | task attempts, current fails |")
	t.Logf("|---|---|---|---|---|---|---|---|---|")
	for i, cfg := range configs {
		tl := tallies[i]
		t.Logf("| %s | %d | %d | %d | %d | %d | %d | %d | %d |", cfg.name, tl.scheduled, tl.missed, tl.wider, tl.lost, tl.moved, tl.retries, tl.attemptsOK, tl.attemptsFail)
	}
}

// T7: sessions with several pending Jobs (the scenarios of R6). A Job that
// becomes schedulable takes resources, so a Job handled later in the same
// session may lose its place.
func TestProto8T7MultiJobSession(t *testing.T) {
	const scenarios = 600
	configs := []struct {
		name  string
		mode  protoMode
		r     round2
		rule  string
		order string
	}{
		{name: "current search", mode: modeExhaustiveDet},
		{name: "ranked + region", mode: modeRankedFit, r: round2{scope: true}},
		{name: "+ round 6: move to front, budget 4", mode: modeRankedFit, r: round2{scope: true, budget: 4}, order: "reserve"},
		{name: "+ the retry of the design", mode: modeRankedFit, r: round2{scope: true}, rule: "double"},
	}
	type tally struct{ jobs, pods, sessionsMore, sessionsFewer, sessionsSwapped, jobsDisplaced, jobsGained, retries int }
	tallies := make([]tally, len(configs))
	totalJobs := 0
	for seed := int64(1); seed <= scenarios; seed++ {
		var current map[string]bool
		for i, cfg := range configs {
			scenario, names := genMultiJobScenario(seed)
			if i == 0 {
				totalJobs += len(names)
			}
			termConfig{rule: cfg.rule}.setenv(t)
			res, action := runRound2(t, scenario.tc, cfg.mode, cfg.r, func(a *Action) {
				a.repairOrder, a.repairRule = cfg.order, cfg.rule
				if cfg.rule != "" {
					a.repairKey = designKey
				}
			}, nil)
			if msg := illegalPlacementJobs(scenario.tc, res.placed, names...); msg != "" {
				t.Errorf("seed %d %s: illegal placement: %s (%s)", seed, cfg.name, msg, scenario.summary)
			}
			tallies[i].retries += len(action.trace.Repairs)
			scheduled := map[string]bool{}
			for pod := range res.placed {
				for _, name := range names {
					if len(pod) > len(name) && pod[:len(name)+1] == name+"-" {
						scheduled[name] = true
						tallies[i].pods++
					}
				}
			}
			tallies[i].jobs += len(scheduled)
			if i == 0 {
				current = scheduled
				continue
			}
			displaced, gained := 0, 0
			for _, name := range names {
				switch {
				case current[name] && !scheduled[name]:
					displaced++
				case !current[name] && scheduled[name]:
					gained++
				}
			}
			tallies[i].jobsDisplaced += displaced
			tallies[i].jobsGained += gained
			switch {
			case gained > displaced:
				tallies[i].sessionsMore++
			case gained < displaced:
				tallies[i].sessionsFewer++
			case displaced > 0:
				tallies[i].sessionsSwapped++
			}
		}
	}
	t.Logf("%d sessions with %d pending Jobs in total", scenarios, totalJobs)
	t.Logf("| configuration | Jobs scheduled | pods scheduled | Jobs gained vs current | Jobs displaced vs current | sessions with more Jobs | sessions with fewer Jobs | sessions with a swap | retries started |")
	t.Logf("|---|---|---|---|---|---|---|---|---|")
	for i, cfg := range configs {
		tl := tallies[i]
		t.Logf("| %s | %d | %d | %d | %d | %d | %d | %d | %d |", cfg.name, tl.jobs, tl.pods, tl.jobsGained, tl.jobsDisplaced, tl.sessionsMore, tl.sessionsFewer, tl.sessionsSwapped, tl.retries)
	}
}
