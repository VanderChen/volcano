package allocate

// Scratch harness of the P5 regression analyst (task 015), third part: the
// hand-made cases (family "cases") and the constructions for the cost (family
// "cost"). Never committed. See zz_p5regr_test.go.

import (
	"fmt"
	"math/rand"
	"os"
	"testing"

	"volcano.sh/volcano/pkg/scheduler/framework"
)

// regrFill returns the CPUs in use on the nodes of the racks, given as
// {zone, rack}: one entry per node.
func regrFill(racks map[[2]int][]int) map[string]int {
	used := map[string]int{}
	for rack, cpus := range racks {
		for node, cpu := range cpus {
			if cpu > 0 {
				used[rackTreeNode(rack[0], rack[1], node)] = cpu
			}
		}
	}
	return used
}

func regrCase(name, family string, racksInZone []int, nodesPerRack int, used map[[2]int][]int, jobs ...regrJob) regrScenario {
	return regrScenario{Name: name, Family: family, RacksInZone: racksInZone, NodesPerRack: nodesPerRack, Used: regrFill(used),
		Terminating: map[string]int{}, Pool: map[string]bool{}, Tainted: map[string]bool{}, Other: map[string]bool{}, AnchorZone: -1, Jobs: jobs}
}

// regrCases are the hand-made cases of the review: one job each (named job0)
// unless said otherwise. Nodes have 8 CPUs.
func regrCases() []regrScenario {
	rackJob := func(pods, cpu int) regrJob {
		return regrJob{Name: "job0", Loose: pods, LooseCPU: cpu, LooseTier: searchTestRackTier}
	}
	var cases []regrScenario

	// c00: hard topology without SubGroups; no node of any of four racks has
	// room for a pod of 4 CPUs.
	cases = append(cases, regrCase("c00-rack-job-no-room", "sub", []int{4}, 2,
		map[[2]int][]int{{0, 0}: {5, 5}, {0, 1}: {5, 5}, {0, 2}: {5, 5}, {0, 3}: {5, 5}}, rackJob(2, 4)))

	// c01: the racks fail for different reasons: no room, room for one pod,
	// nodes the pods do not select, a taint.
	c := regrCase("c01-rack-job-mixed-reasons", "sub", []int{4}, 2,
		map[[2]int][]int{{0, 0}: {5, 5}, {0, 1}: {4, 5}}, regrJob{Name: "job0", Loose: 2, LooseCPU: 4, LooseTier: searchTestRackTier, LoosePool: true})
	c.Pool = map[string]bool{rackTreeRack(0, 0): true, rackTreeRack(0, 1): true, rackTreeRack(0, 3): true}
	c.Tainted = map[string]bool{rackTreeRack(0, 3): true}
	cases = append(cases, c)

	// c02: a job with two SubGroups of two pods of 3 CPUs, hard in a zone,
	// each SubGroup hard in a rack. Zone 0 holds one SubGroup, zone 1 none.
	cases = append(cases, regrCase("c02-subgroup-job", "sub", []int{2, 2}, 2,
		map[[2]int][]int{{0, 0}: {6, 6}, {0, 1}: {4, 4}, {1, 0}: {6, 6}, {1, 1}: {6, 6}},
		regrJob{Name: "job0", Mode: "hard", Policies: []regrPolicy{{Tier: 1, Size: 2, MinGroups: 2, Groups: []regrGroup{
			{Cpus: []int{3, 3}, Roles: []string{"p0", "p0"}}, {Cpus: []int{3, 3}, Roles: []string{"p0", "p0"}}}}}}))

	// c03: usable region. The job must stay out of the zone of another
	// PodGroup (zone 0) and is hard in the region; zone 1 has no room.
	c = regrCase("c03-usable-region", "anti", []int{2, 2}, 2,
		map[[2]int][]int{{1, 0}: {6, 6}, {1, 1}: {6, 6}}, regrJob{Name: "job0", Loose: 2, LooseCPU: 4, LooseTier: 3, Anti: true})
	c.AnchorZone = 0
	cases = append(cases, c)

	// c04: queue node filter. The queue cannot use rack 0, nor node 0 of
	// rack 1, which is the node of rack 1 that has room.
	c = regrCase("c04-queue-filter-and-excluded-node", "queue", []int{3}, 2,
		map[[2]int][]int{{0, 1}: {0, 5}, {0, 2}: {5, 5}}, rackJob(2, 4))
	c.Other = map[string]bool{rackTreeNode(0, 0, 0): true, rackTreeNode(0, 0, 1): true, rackTreeNode(0, 1, 0): true}
	cases = append(cases, c)

	// c05: the retry with other orders finds nothing either: two SubGroups
	// of one pod of 4 CPUs, the second one selects the pool; only the rack
	// of the pool has room, for one pod.
	c = regrCase("c05-retry-finds-nothing", "sub", []int{2}, 1,
		map[[2]int][]int{{0, 0}: {4}, {0, 1}: {8}},
		regrJob{Name: "job0", Mode: "hard", Policies: []regrPolicy{{Tier: 1, Size: 1, MinGroups: 2, Groups: []regrGroup{
			{Cpus: []int{4}, Roles: []string{"p0"}}, {Cpus: []int{4}, Roles: []string{"p0"}, Pool: true}}}}})
	c.Pool = map[string]bool{rackTreeRack(0, 0): true}
	cases = append(cases, c)

	// c06: an elastic job: three pods, two are enough; the rack holds two.
	// The job is ready with a pod left and is searched a second time.
	elastic := rackJob(3, 4)
	elastic.MinMember = 2
	cases = append(cases, regrCase("c06-elastic-ready-with-pod-left", "sub", []int{1}, 2, map[[2]int][]int{{0, 0}: {4, 4}}, elastic))

	// c07a: resources that are being released are enough: the job waits.
	c = regrCase("c07a-releasing-enough", "sub", []int{2}, 2, map[[2]int][]int{{0, 0}: {4, 4}, {0, 1}: {8, 8}}, rackJob(2, 4))
	c.Terminating = map[string]int{rackTreeNode(0, 0, 0): 4}
	cases = append(cases, c)

	// c07b: what is being released is not enough.
	c = regrCase("c07b-releasing-short", "sub", []int{2}, 2, map[[2]int][]int{{0, 0}: {6, 4}, {0, 1}: {8, 8}}, rackJob(2, 4))
	c.Terminating = map[string]int{rackTreeNode(0, 0, 0): 2}
	cases = append(cases, c)

	// c09a: no rack holds the three pods, the zone does: the job is placed
	// in the wider tier.
	zoneJob := regrJob{Name: "job0", Loose: 3, LooseCPU: 4, LooseTier: searchTestZoneTier}
	cases = append(cases, regrCase("c09a-wider-tier-fits", "sub", []int{2}, 2, map[[2]int][]int{{0, 0}: {4, 8}, {0, 1}: {4, 4}}, zoneJob))

	// c09b: neither a rack nor the zone holds the three pods.
	cases = append(cases, regrCase("c09b-wider-tier-short", "sub", []int{2}, 2, map[[2]int][]int{{0, 0}: {4, 8}, {0, 1}: {4, 8}}, zoneJob))

	// c10: minResources asks for more than the pods request and than a rack
	// has free: no rack is a candidate, although the pods would fit.
	over := rackJob(2, 2)
	over.MinResCPU = 20
	cases = append(cases, regrCase("c10-minresources-above-requests", "sub", []int{2}, 2, map[[2]int][]int{}, over))

	// c11: a job with soft network topology and no SubGroups is not placed
	// by HyperNode: nothing of the record.
	cases = append(cases, regrCase("c11-soft-topology-only", "sub", []int{2}, 2,
		map[[2]int][]int{{0, 0}: {5, 5}, {0, 1}: {5, 5}}, regrJob{Name: "job0", Mode: "soft", Loose: 2, LooseCPU: 4}))

	// c12: two jobs: the first takes the room the second needs.
	second := rackJob(2, 4)
	second.Name = "job1"
	cases = append(cases, regrCase("c12-second-job-finds-the-room-taken", "sub", []int{2}, 2,
		map[[2]int][]int{{0, 0}: {4, 4}, {0, 1}: {8, 8}}, rackJob(2, 4), second))

	// c13: a job whose SubGroups are optional (minSubGroups 1 of 2): the rack
	// holds one SubGroup, so the job is ready with a SubGroup left.
	cases = append(cases, regrCase("c13-optional-subgroup-left", "sub", []int{1}, 2, map[[2]int][]int{{0, 0}: {4, 4}},
		regrJob{Name: "job0", Mode: "hard", MinMember: 2, Policies: []regrPolicy{{Tier: 1, Size: 2, MinGroups: 1, Groups: []regrGroup{
			{Cpus: []int{4, 4}, Roles: []string{"p0", "p0"}}, {Cpus: []int{4, 4}, Roles: []string{"p0", "p0"}}}}}}))

	// c14: a job behind a job that can only wait. Both racks are full; in
	// rack 0 a pod of 4 CPUs terminates, in rack 1 a pod of 8 CPUs. job0 (one
	// pod of 4 CPUs) can only wait, in either rack: the racks score the same
	// for it, so where it waits follows its tie round or chance. job1 (two
	// pods of 2 CPUs that select nodes no rack has) is searched after it and
	// is never placed. With job0 in rack 0, rack 0 has nothing left for job1;
	// with job0 in rack 1, both racks hold job1 by their resources.
	first := rackJob(1, 4)
	behind := regrJob{Name: "job1", Loose: 2, LooseCPU: 2, LooseTier: searchTestRackTier, LoosePool: true}
	c = regrCase("c14-behind-a-job-that-waits", "sub", []int{2}, 2, map[[2]int][]int{{0, 0}: {4, 8}, {0, 1}: {0, 8}}, first, behind)
	c.Terminating = map[string]int{rackTreeNode(0, 0, 0): 4, rackTreeNode(0, 1, 0): 8}
	cases = append(cases, c)
	return cases
}

// regrCostScenario builds the construction for the cost: REGR_COST_ZONES
// zones of REGR_COST_RACKS racks of REGR_COST_NODES nodes and REGR_COST_JOBS
// pending jobs that must share a rack, of REGR_COST_PODS pods of 4 CPUs.
// REGR_COST_KIND: "verify": every rack has the resources and nodes the pods
// do not select (each rack is tried and fails verification); "skip": every
// rack has room for one pod less than the job needs (skipped by resources
// with the fit bound, tried without it); "place": the last rack by name has
// room, the others have nodes the pods do not select; "flip": every rack
// lacks the room for one pod and the pods select nodes no rack has, so that a
// pod that goes (REGR_CHURN) moves its rack from "skipped by resources" to
// "failed verification".
func regrCostScenario() regrScenario {
	zones, racks, nodes := regrEnv("REGR_COST_ZONES", 2), regrEnv("REGR_COST_RACKS", 8), regrEnv("REGR_COST_NODES", 4)
	jobs, pods := regrEnv("REGR_COST_JOBS", 1), regrEnv("REGR_COST_PODS", 4)
	kind := os.Getenv("REGR_COST_KIND")
	s := regrScenario{Name: fmt.Sprintf("cost-%s-%dx%dx%d-%djobs", kind, zones, racks, nodes, jobs), Family: "sub", NodesPerRack: nodes,
		Used: map[string]int{}, Terminating: map[string]int{}, Pool: map[string]bool{}, Tainted: map[string]bool{}, Other: map[string]bool{}, AnchorZone: -1}
	for zone := 0; zone < zones; zone++ {
		s.RacksInZone = append(s.RacksInZone, racks)
		for rack := 0; rack < racks; rack++ {
			switch kind {
			case "skip":
				// Two pods of 4 CPUs fit a node: leave room for pods-1.
				room := pods - 1
				for node := 0; node < nodes; node++ {
					fit := min(room, 2)
					room -= fit
					s.Used[rackTreeNode(zone, rack, node)] = regrNodeCPU - 4*fit
				}
			case "place":
				s.Pool[rackTreeRack(zone, rack)] = zone == zones-1 && rack == racks-1
			case "flip":
				// Every rack is one freed pod away from holding the job by
				// its resources: the nodes have 4 CPUs free, the last none.
				// The pods select nodes that no rack has, so a rack that
				// holds the job by its resources is tried and fails.
				for node := 0; node < nodes; node++ {
					s.Used[rackTreeNode(zone, rack, node)] = 4
				}
				s.Used[rackTreeNode(zone, rack, nodes-1)] = regrNodeCPU
			}
		}
	}
	for j := 0; j < jobs; j++ {
		s.Jobs = append(s.Jobs, regrJob{Name: fmt.Sprintf("job%d", j), Loose: pods, LooseCPU: 4, LooseTier: searchTestRackTier, LoosePool: kind != "skip"})
	}
	return s
}

// regrScenarioOf returns scenario i of the family: a hand-made case, the
// construction for the cost, or the next draw of the generator.
func regrScenarioOf(random *rand.Rand, family string, i int) regrScenario {
	switch family {
	case "cases":
		cases := regrCases()
		return cases[i%len(cases)]
	case "cost":
		return regrCostScenario()
	}
	return regrGenerate(random, family)
}

// TestP5RegrMetricSeries writes the series of the decision record and of the
// retry that the registry exports: in a process that has run nothing, after a
// session without the argument, and after one with it.
func TestP5RegrMetricSeries(t *testing.T) {
	out := regrOut(t)
	t.Cleanup(framework.CleanupPluginBuilders)
	write := func(when string) {
		if err := out.Encode(map[string]any{"when": when, "series": regrSearchMetrics()}); err != nil {
			t.Fatal(err)
		}
	}
	write("process start")
	scenario := regrCases()[1]
	for _, step := range []struct {
		when string
		keys []string
	}{
		{"after a session without the argument (tie+rank+fit)", regrMaskKeys(regrTie|regrRank|regrFit, false)},
		{"after a session with the argument and without rankVerify (ignored)", regrMaskKeys(regrTie|regrFit, true)},
		{"after a session with the argument (tie+rank+fit)", regrMaskKeys(regrTie|regrRank|regrFit, true)},
		{"after a further session without the argument", regrMaskKeys(regrTie|regrRank|regrFit, false)},
	} {
		built := scenario.build(false)
		_, closeSession := built.fixture.run(&searchCallbacks{}, step.keys...)
		closeSession()
		write(step.when)
	}
}
