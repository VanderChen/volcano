package allocate

// The differential probe of the P6 behaviour and regression review. It runs
// the real allocate action on random scenarios with several sets of arguments
// and writes what a user can observe to a trace file. The same file is run on
// P4 and on P6 (off-equivalence) and the variants of one tree are compared
// with each other (on/off).
//
//	P6_OUT       file the trace is appended to
//	P6_FIRST     first case (0)
//	P6_COUNT     number of cases (50)
//	P6_VARIANTS  comma-separated variant names (all variants of p6Variants)
//	P6_CACHE     0 turns the UnschedulableJobCache gate off (default on)

import (
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
)

// p6Variant is a set of arguments of the allocate action. distinct gives every
// HyperNode and node a score of its own, for the variants without the
// deterministic tie-break, whose choices among equal candidates are random.
type p6Variant struct {
	name     string
	keys     []string
	distinct bool
}

func p6Variants() []p6Variant {
	return []p6Variant{
		{name: "none-d", distinct: true},
		{name: "tie", keys: []string{p6KeyTie}},
		{name: "tie+rank", keys: []string{p6KeyTie, p6KeyRank}},
		{name: "tie+rank+fit", keys: []string{p6KeyTie, p6KeyRank, p6KeyFit}},
		{name: "tie+fit", keys: []string{p6KeyTie, p6KeyFit}},
		{name: "rank-d", keys: []string{p6KeyRank}, distinct: true},
		// The new key together with the argument it needs.
		{name: "tie+rank+sg", keys: []string{p6KeyTie, p6KeyRank, p6KeySGJob}},
		{name: "tie+rank+fit+sg", keys: []string{p6KeyTie, p6KeyRank, p6KeyFit, p6KeySGJob}},
		{name: "rank+sg-d", keys: []string{p6KeyRank, p6KeySGJob}, distinct: true},
		// The new key without the argument it needs: it must count as off.
		{name: "sg-d", keys: []string{p6KeySGJob}, distinct: true},
		{name: "tie+sg", keys: []string{p6KeyTie, p6KeySGJob}},
		{name: "tie+fit+sg", keys: []string{p6KeyTie, p6KeyFit, p6KeySGJob}},
	}
}

// p6Case is one random scenario.
type p6Case struct {
	nodesInRack [][]int
	unitsOfZone []int
	region      bool
	used        map[string]int
	tainted     []string
	// pool lists the racks whose nodes carry the label the pods of the first
	// job select, when the job selects nodes.
	pool        []string
	terminating string
	jobs        []p6JobSpec
	// runningGroups of the first job run already, each inside one rack.
	running map[int]string
}

func (c p6Case) String() string {
	var jobs []string
	for _, job := range c.jobs {
		jobs = append(jobs, fmt.Sprintf("{%s job=%s/%d groups=%dx%d units=%v group=%s/%d need=%d extra=%dx%d minMember=%d minRes=%d selector=%v}",
			job.name, job.jobMode, job.jobTier, job.subGroups, job.size, job.unitsOfGroup, job.groupMode, job.groupTier, job.minSubGroups,
			job.extra, job.extraUnits, job.minMember, job.minResources, job.selector != nil))
	}
	var used []string
	for node, units := range c.used {
		if units > 0 {
			used = append(used, fmt.Sprintf("%s:%d", strings.TrimSuffix(strings.ReplaceAll(node, "zone-", "z"), ""), units))
		}
	}
	sort.Strings(used)
	return fmt.Sprintf("racks=%v units=%v region=%t used=%v tainted=%v pool=%v terminating=%s running=%v jobs=%s",
		c.nodesInRack, c.unitsOfZone, c.region, used, c.tainted, c.pool, c.terminating, c.running, strings.Join(jobs, " "))
}

func p6Pick[T any](r *rand.Rand, weights []int, values []T) T {
	total := 0
	for _, weight := range weights {
		total += weight
	}
	n := r.Intn(total)
	for i, weight := range weights {
		if n < weight {
			return values[i]
		}
		n -= weight
	}
	return values[len(values)-1]
}

func p6RandomJob(r *rand.Rand, name string, small bool) p6JobSpec {
	job := p6JobSpec{name: name}
	topology := p6Pick(r, []int{15, 10, 10, 50, 15}, []string{"none", "soft", "hard1", "hard2", "hard3"})
	switch topology {
	case "soft":
		job.jobMode, job.jobTier = "soft", p6RackTier
	case "hard1":
		job.jobMode, job.jobTier = "hard", p6RackTier
	case "hard2":
		job.jobMode, job.jobTier = "hard", p6ZoneTier
	case "hard3":
		job.jobMode, job.jobTier = "hard", p6RegionTier
	}
	if r.Intn(100) < 72 {
		job.subGroups = 1 + r.Intn(4)
		if small {
			job.subGroups = 1 + r.Intn(2)
		}
		job.size = 1 + r.Intn(3)
		same := r.Intn(10) < 6
		units := []int{1, 2, 2, 4}[r.Intn(4)]
		for g := 0; g < job.subGroups; g++ {
			if !same {
				units = []int{1, 2, 2, 4}[r.Intn(4)]
			}
			job.unitsOfGroup = append(job.unitsOfGroup, units)
		}
		switch p6Pick(r, []int{65, 15, 20}, []string{"hard1", "hard2", "none"}) {
		case "hard1":
			job.groupMode, job.groupTier = "hard", p6RackTier
		case "hard2":
			job.groupMode, job.groupTier = "hard", p6ZoneTier
		}
		if r.Intn(4) == 0 {
			job.minSubGroups = 1 + r.Intn(job.subGroups)
		}
		job.extra = p6Pick(r, []int{60, 25, 15}, []int{0, 1, 2})
		job.extraUnits = 1
	} else {
		job.extra = 1 + r.Intn(6)
		if small {
			job.extra = 1 + r.Intn(3)
		}
		job.extraUnits = []int{1, 2, 4}[r.Intn(3)]
		if r.Intn(5) == 0 {
			// An elastic job without SubGroups.
			job.minMember = 1 + r.Intn(job.extra)
		}
	}
	job.minResources = p6Pick(r, []int{35, 55, 10}, []int{0, 1, 2})
	return job
}

func p6RandomCase(seed int64) p6Case {
	r := rand.New(rand.NewSource(seed))
	c := p6Case{used: map[string]int{}, running: map[int]string{}}
	zones := p6Pick(r, []int{15, 55, 30}, []int{1, 2, 3})
	for z := 0; z < zones; z++ {
		racks := 1 + r.Intn(3)
		nodes := make([]int, racks)
		perRack := 1 + r.Intn(3)
		for rack := range nodes {
			nodes[rack] = perRack
			if r.Intn(6) == 0 {
				nodes[rack] = 1 + r.Intn(3)
			}
		}
		c.nodesInRack = append(c.nodesInRack, nodes)
		c.unitsOfZone = append(c.unitsOfZone, p6Pick(r, []int{80, 20}, []int{8, 16}))
	}
	c.region = r.Intn(3) != 0
	fill := p6Pick(r, []int{25, 25, 15, 10, 25}, []int{0, 1, 2, 3, 4})
	for z, racks := range c.nodesInRack {
		for rack, nodes := range racks {
			rackTainted := r.Intn(8) == 0
			for n := 0; n < nodes; n++ {
				node := p6Node(z, rack, n)
				units := c.unitsOfZone[z]
				switch fill {
				case 0:
					c.used[node] = r.Intn(units + 1)
				case 1:
					c.used[node] = []int{0, 0, units / 4, units / 2, 3 * units / 4, units}[r.Intn(6)]
				case 2:
					c.used[node] = []int{0, units / 2}[r.Intn(2)]
				case 3:
					c.used[node] = []int{0, 0, 0, units / 4}[r.Intn(4)]
				default:
					c.used[node] = []int{units / 4, units / 2, units / 2, 3 * units / 4, units}[r.Intn(5)]
				}
				if rackTainted || r.Intn(16) == 0 {
					c.tainted = append(c.tainted, node)
				}
			}
			if r.Intn(2) == 0 {
				c.pool = append(c.pool, p6Rack(z, rack))
			}
		}
	}
	job := p6RandomJob(r, p6Job, false)
	if r.Intn(10) == 0 {
		job.selector = map[string]string{"pool": "a"}
	} else {
		c.pool = nil
	}
	c.jobs = append(c.jobs, job)
	if r.Intn(10) < 3 {
		c.jobs = append(c.jobs, p6RandomJob(r, "other", true))
	}
	if r.Intn(6) == 0 {
		z := r.Intn(zones)
		rack := r.Intn(len(c.nodesInRack[z]))
		c.terminating = p6Node(z, rack, r.Intn(c.nodesInRack[z][rack]))
	}
	// Some SubGroups of the first job run already, each on the first node of
	// a rack that has the room; the PodGroup then carries the HyperNode.
	if job.subGroups > 1 && r.Intn(6) == 0 {
		z := r.Intn(zones)
		rack := r.Intn(len(c.nodesInRack[z]))
		node := p6Node(z, rack, 0)
		need := job.size * job.unitsOfGroup[0]
		if c.used[node]+need <= c.unitsOfZone[z] {
			c.running[0] = node
		}
	}
	return c
}

func (c p6Case) fixture(distinct bool) p6Fixture {
	tree := newP6Tree(c.nodesInRack, c.unitsOfZone, c.region)
	for _, node := range c.tainted {
		tree.taint(node)
	}
	for _, rack := range c.pool {
		for _, node := range tree.nodes {
			if tree.rackOf[node.Name] == rack {
				tree.label(node.Name, map[string]string{"pool": "a"})
			}
		}
	}
	fixture := p6Fixture{tree: tree, calls: &p6Calls{distinct: distinct}}
	for index, job := range c.jobs {
		podGroup, pods := job.build()
		if index == 0 {
			for group, node := range c.running {
				for _, pod := range pods {
					if pod.Labels[p6GroupLabel] == fmt.Sprintf("worker-%d", group) {
						pod.Spec.NodeName = node
						pod.Status.Phase = v1.PodRunning
					}
				}
				podGroup.Status.Phase = schedulingv1beta1.PodGroupRunning
				podGroup.Annotations = map[string]string{api.JobAllocatedHyperNode: tree.rackOf[node]}
			}
		}
		fixture.podGroups = append(fixture.podGroups, podGroup)
		fixture.pods = append(fixture.pods, pods...)
	}
	for _, node := range tree.nodes {
		if units := c.used[node.Name]; units > 0 {
			fixture.pods = append(fixture.pods, p6Occupant(node.Name, units))
		}
	}
	if c.terminating != "" {
		pod := p6Occupant(c.terminating, 2)
		pod.Name = "terminating"
		now := metav1.Now()
		pod.DeletionTimestamp = &now
		fixture.pods = append(fixture.pods, pod)
	}
	return fixture
}

// p6Trace runs one case with one variant and returns what can be observed.
func p6Trace(c p6Case, variant p6Variant) []string {
	fixture := c.fixture(variant.distinct)
	session := fixture.run(p6Keys(variant.keys...))
	var lines []string
	names := make([]string, 0, len(c.jobs))
	for _, job := range c.jobs {
		names = append(names, job.name)
	}
	for _, name := range names {
		job := session.jobs[p6JobID(name)]
		if job == nil {
			lines = append(lines, fmt.Sprintf("job %s: missing", name))
			continue
		}
		zones, split, placed, waiting := p6Domains(fixture.tree, job)
		racks := map[string]bool{}
		for _, task := range job.Tasks {
			if task.Status == api.Allocated || task.Status == api.Binding || task.Status == api.Pipelined {
				racks[fixture.tree.rackOf[task.NodeName]] = true
			}
		}
		lines = append(lines, fmt.Sprintf("job %s: placed=%d waiting=%d pending=%d zones=%v racks=%d split=%d ready=%t allocated=%q",
			name, placed, waiting, len(job.TaskStatusIndex[api.Pending]), zones, len(racks), split, session.ssn.JobReady(job), job.AllocatedHyperNode))
		lines = append(lines, fmt.Sprintf("job %s: placement %s", name, strings.Join(p6Placement(job), " ")))
		lines = append(lines, fmt.Sprintf("job %s: fit %s", name, job.FitError()))
		tasks := make([]*api.TaskInfo, 0, len(job.Tasks))
		for _, task := range job.Tasks {
			tasks = append(tasks, task)
		}
		sort.Slice(tasks, func(i, j int) bool { return tasks[i].Name < tasks[j].Name })
		for _, task := range tasks {
			reason, message, nominated := job.TaskSchedulingReason(task.UID)
			lines = append(lines, fmt.Sprintf("job %s: task %s: %s | %s | %s", name, task.Name, reason, message, nominated))
		}
		subJobs := make([]string, 0, len(job.SubJobs))
		for id, subJob := range job.SubJobs {
			subJobs = append(subJobs, fmt.Sprintf("%s=%q", id, subJob.AllocatedHyperNode))
		}
		sort.Strings(subJobs)
		lines = append(lines, fmt.Sprintf("job %s: subjobs %s", name, strings.Join(subJobs, " ")))
	}
	lines = append(lines, "counts: "+fixture.calls.summary())
	lines = append(lines, "searched: "+strings.Join(fixture.calls.searched, " "))
	session.close()
	for _, name := range names {
		job := session.jobs[p6JobID(name)]
		if job == nil {
			continue
		}
		var conditions []string
		for _, condition := range job.PodGroup.Status.Conditions {
			conditions = append(conditions, fmt.Sprintf("%s/%s/%s/%s", condition.Type, condition.Status, condition.Reason, condition.Message))
		}
		lines = append(lines, fmt.Sprintf("job %s: closed phase=%s annotation=%q conditions=%s", name, job.PodGroup.Status.Phase,
			job.PodGroup.Annotations[api.JobAllocatedHyperNode], strings.Join(conditions, " ## ")))
		for _, line := range session.cache.describe(job.UID) {
			lines = append(lines, fmt.Sprintf("job %s: cache %s", name, line))
		}
	}
	return lines
}

func p6EnvInt(name string, fallback int) int {
	if value := os.Getenv(name); value != "" {
		if n, err := strconv.Atoi(value); err == nil {
			return n
		}
	}
	return fallback
}

func TestP6Trace(t *testing.T) {
	out := os.Getenv("P6_OUT")
	if out == "" {
		t.Skip("set P6_OUT")
	}
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, os.Getenv("P6_CACHE") != "0")
	variants := p6Variants()
	if wanted := os.Getenv("P6_VARIANTS"); wanted != "" {
		var selected []p6Variant
		for _, name := range strings.Split(wanted, ",") {
			for _, variant := range variants {
				if variant.name == name {
					selected = append(selected, variant)
				}
			}
		}
		variants = selected
	}
	require.NotEmpty(t, variants)
	file, err := os.OpenFile(out, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	require.NoError(t, err)
	defer file.Close()
	first, count := p6EnvInt("P6_FIRST", 0), p6EnvInt("P6_COUNT", 50)
	for index := first; index < first+count; index++ {
		c := p6RandomCase(int64(index))
		fmt.Fprintf(file, "## case %d scenario %s\n", index, c)
		for _, variant := range variants {
			fmt.Fprintf(file, "## case %d variant %s\n", index, variant.name)
			for _, line := range p6Trace(c, variant) {
				fmt.Fprintln(file, line)
			}
		}
	}
}

// One action over consecutive sessions whose arguments change, as when the
// configuration is reloaded: every session must do what a new action does with
// the same arguments. P6_RELOAD is the number of cases.
func TestP6Reload(t *testing.T) {
	count := p6EnvInt("P6_RELOAD", 0)
	if count == 0 {
		t.Skip("set P6_RELOAD")
	}
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	byName := map[string]p6Variant{}
	for _, variant := range p6Variants() {
		byName[variant.name] = variant
	}
	// Without the deterministic tie-break, which keeps rounds per job across
	// sessions on purpose.
	cycle := []string{"rank+sg-d", "rank-d", "sg-d", "rank+sg-d", "none-d", "sg-d", "sg-d", "rank-d"}
	shared := New()
	differ := 0
	for index := 0; index < count; index++ {
		c := p6RandomCase(int64(index))
		variant := byName[cycle[index%len(cycle)]]
		p6SharedAction = shared
		kept := p6Trace(c, variant)
		p6SharedAction = nil
		fresh := p6Trace(c, variant)
		if strings.Join(kept, "\n") != strings.Join(fresh, "\n") {
			differ++
			t.Errorf("case %d with %s: the action that ran other arguments before differs from a new one", index, variant.name)
		}
	}
	t.Logf("%d sessions on one action against %d on new actions: %d differ", count, count, differ)
}
