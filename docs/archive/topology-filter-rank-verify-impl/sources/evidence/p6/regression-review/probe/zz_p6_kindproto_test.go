package allocate

// Prototypes of the Kind scenarios of P6 on the unit-test fixtures: the same
// topologies, occupants and jobs, with CPUs in place of slots.

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type p6KindScenario struct {
	name string
	// nodesInRack and unitsOfZone describe the topology.
	nodesInRack [][]int
	unitsOfZone []int
	occupants   map[string]int
	// terminating are nodes held in full by a pod that is terminating.
	terminating []string
	tainted     []string
	jobs        []p6JobSpec
}

func p6KindEven() ([][]int, []int) { return [][]int{{2, 2}, {2, 2}}, []int{4, 4} }

func p6KindUneven() ([][]int, []int) { return [][]int{{2, 2}, {1, 1, 1, 1}}, []int{8, 16} }

func p6KindScenarios() []p6KindScenario {
	evenRacks, evenUnits := p6KindEven()
	unevenRacks, unevenUnits := p6KindUneven()
	threeGroups := func(jobMode string, jobTier int) p6JobSpec {
		return p6JobSpec{name: p6Job, jobMode: jobMode, jobTier: jobTier, subGroups: 3, size: 2, unitsOfGroup: []int{2, 2, 2}, groupMode: "hard", groupTier: p6RackTier}
	}
	fullerZoneZero := map[string]int{p6Node(0, 0, 0): 4, p6Node(1, 0, 0): 2}
	unevenOccupants := map[string]int{
		p6Node(0, 0, 0): 5, p6Node(0, 0, 1): 5, p6Node(0, 1, 0): 5, p6Node(0, 1, 1): 5,
		p6Node(1, 0, 0): 12, p6Node(1, 1, 0): 12, p6Node(1, 2, 0): 9, p6Node(1, 3, 0): 9,
	}
	return []p6KindScenario{
		{name: "zones/hard-zone", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, jobs: []p6JobSpec{threeGroups("hard", p6ZoneTier)}},
		{name: "zones/hard-region", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, jobs: []p6JobSpec{threeGroups("hard", p6RegionTier)}},
		{name: "zones/soft", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, jobs: []p6JobSpec{threeGroups("soft", p6RackTier)}},
		{name: "zones/no-job-topology", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, jobs: []p6JobSpec{threeGroups("", 0)}},
		{name: "differs", nodesInRack: unevenRacks, unitsOfZone: unevenUnits, occupants: unevenOccupants, jobs: []p6JobSpec{
			{name: p6Job, jobMode: "hard", jobTier: p6ZoneTier, subGroups: 2, size: 2, unitsOfGroup: []int{2, 2}, groupMode: "hard", groupTier: p6RackTier},
		}},
		{name: "best-fails", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, tainted: []string{p6Node(0, 0, 1)},
			jobs: []p6JobSpec{threeGroups("hard", p6ZoneTier)}},
		{name: "no-fit", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, tainted: []string{p6Node(0, 0, 1), p6Node(1, 0, 1)},
			jobs: []p6JobSpec{threeGroups("hard", p6ZoneTier)}},
		{name: "elastic", nodesInRack: unevenRacks, unitsOfZone: unevenUnits, occupants: unevenOccupants, jobs: []p6JobSpec{
			{name: p6Job, jobMode: "hard", jobTier: p6ZoneTier, subGroups: 4, size: 2, unitsOfGroup: []int{2, 2, 2, 2}, groupMode: "hard", groupTier: p6RackTier, minSubGroups: 2},
		}},
		// The scenario "waits": rack 0 of zone 0 has room for one SubGroup now
		// and for the other one once the terminating pod has gone; rack 1 of
		// zone 0 has room for both; the racks of zone 1 are full.
		{name: "waits", nodesInRack: evenRacks, unitsOfZone: evenUnits,
			occupants: map[string]int{
				p6Node(0, 0, 0): 2, p6Node(0, 1, 0): 2,
				p6Node(1, 0, 0): 4, p6Node(1, 0, 1): 4, p6Node(1, 1, 0): 4, p6Node(1, 1, 1): 4,
			},
			terminating: []string{p6Node(0, 0, 1)},
			jobs: []p6JobSpec{
				{name: p6Job, jobMode: "hard", jobTier: p6ZoneTier, subGroups: 2, size: 1, unitsOfGroup: []int{2, 2}, groupMode: "hard", groupTier: p6RackTier, minResources: 1},
			}},
		{name: "plain/hard-rack", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, jobs: []p6JobSpec{
			{name: p6Job, jobMode: "hard", jobTier: p6RackTier, extra: 2, extraUnits: 2},
		}},
		{name: "plain/hard-zone", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, jobs: []p6JobSpec{
			{name: p6Job, jobMode: "hard", jobTier: p6ZoneTier, extra: 5, extraUnits: 2},
		}},
		{name: "plain/soft", nodesInRack: evenRacks, unitsOfZone: evenUnits, occupants: fullerZoneZero, jobs: []p6JobSpec{
			{name: p6Job, jobMode: "soft", jobTier: p6RackTier, extra: 2, extraUnits: 2},
		}},
	}
}

func (s p6KindScenario) fixture(calls *p6Calls) p6Fixture {
	tree := newP6Tree(s.nodesInRack, s.unitsOfZone, true)
	for _, node := range s.tainted {
		tree.taint(node)
	}
	fixture := p6Fixture{tree: tree, calls: calls}
	for _, job := range s.jobs {
		podGroup, pods := job.build()
		fixture.podGroups = append(fixture.podGroups, podGroup)
		fixture.pods = append(fixture.pods, pods...)
	}
	for node, units := range s.occupants {
		fixture.pods = append(fixture.pods, p6Occupant(node, units))
	}
	for index, node := range s.terminating {
		pod := p6Occupant(node, s.unitsOfZone[0])
		pod.Name = fmt.Sprintf("terminating-%d", index)
		now := metav1.Now()
		pod.DeletionTimestamp = &now
		fixture.pods = append(fixture.pods, pod)
	}
	return fixture
}

func TestP6KindPrototype(t *testing.T) {
	if os.Getenv("P6_KINDPROTO") == "" {
		t.Skip("set P6_KINDPROTO=1")
	}
	configurations := []struct {
		name string
		keys []string
	}{
		{name: "off"},
		{name: "rank", keys: []string{p6KeyRank}},
		{name: "on", keys: []string{p6KeyRank, p6KeySGJob}},
		{name: "on-all", keys: []string{p6KeyRank, p6KeySGJob, p6KeyFit, p6KeyTie}},
		{name: "alone", keys: []string{p6KeySGJob}},
	}
	for _, scenario := range p6KindScenarios() {
		for _, configuration := range configurations {
			seen := map[string]int{}
			for run := 0; run < 6; run++ {
				calls := &p6Calls{}
				fixture := scenario.fixture(calls)
				session := fixture.run(p6Keys(configuration.keys...))
				job := session.jobs[p6JobID(p6Job)]
				zones, split, placed, waiting := p6Domains(fixture.tree, job)
				racks := map[string]bool{}
				for _, task := range job.Tasks {
					if task.NodeName != "" {
						racks[fixture.tree.rackOf[task.NodeName]] = true
					}
				}
				var rackNames []string
				for rack := range racks {
					rackNames = append(rackNames, strings.TrimPrefix(rack, "zone-"))
				}
				sort.Strings(rackNames)
				seen[fmt.Sprintf("zones=%v racks=%v split=%d bound=%d held-or-waiting=%d allocated=%q %s", zones, rackNames, split, placed, waiting,
					job.AllocatedHyperNode, calls.summary())]++
				session.close()
			}
			for result, count := range seen {
				t.Logf("%-22s %-7s x%d %s", scenario.name, configuration.name, count, result)
			}
		}
	}
}
