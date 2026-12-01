package allocate

// Fixtures of the P6 behaviour and regression probes (task 015). Not part of
// any commit. The file uses nothing that exists only in the trees of task 015,
// so the same file runs on the unmodified base, on P4 and on P6.

import (
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/gang"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const (
	p6Namespace   = "ns"
	p6Queue       = "q"
	p6Job         = "job"
	p6GroupLabel  = "volcano.sh/task-spec"
	p6Counter     = "p6-probe"
	p6OccupantJob = "occupant"
	p6RackTier    = 1
	p6ZoneTier    = 2
	p6RegionTier  = 3
	p6Region      = "region-0"
)

// The argument keys are spelled out: the base and P4 do not have all constants.
const (
	p6KeyTie   = "deterministicTieBreakEnable"
	p6KeyRank  = "hyperNodeRankVerifyEnable"
	p6KeyFit   = "hyperNodeFitBoundEnable"
	p6KeySGJob = "subGroupJobRankVerifyEnable"
)

func p6Zone(zone int) string       { return fmt.Sprintf("zone-%d", zone) }
func p6Rack(zone, rack int) string { return fmt.Sprintf("%s-rack-%d", p6Zone(zone), rack) }
func p6Node(zone, rack, node int) string {
	return fmt.Sprintf("%s-node-%d", p6Rack(zone, rack), node)
}

// p6Resources returns as many CPUs as Gi of memory, so that a scenario counts
// in one unit, and a pod limit.
func p6Resources(units int) v1.ResourceList {
	return api.BuildResourceList(fmt.Sprintf("%d", units), fmt.Sprintf("%dGi", units), api.ScalarResource{Name: "pods", Value: "20"})
}

func p6Request(units int) v1.ResourceList {
	return api.BuildResourceList(fmt.Sprintf("%d", units), fmt.Sprintf("%dGi", units))
}

// p6Tree is a HyperNode tree of zones (tier 2) of racks (tier 1) of nodes,
// with a region (tier 3) above the zones when asked for.
type p6Tree struct {
	nodes      []*v1.Node
	hyperNodes map[string]*api.HyperNodeInfo
	byTier     map[int]sets.Set[string]
	realNodes  map[string]sets.Set[string]
	rackOf     map[string]string
	zoneOf     map[string]string
}

// newP6Tree builds one zone per entry of nodesInRack, with one rack per entry
// of the zone holding that many nodes. unitsOfZone are the units of a node of
// the zone.
func newP6Tree(nodesInRack [][]int, unitsOfZone []int, region bool) *p6Tree {
	tree := &p6Tree{
		hyperNodes: map[string]*api.HyperNodeInfo{},
		byTier:     map[int]sets.Set[string]{p6RackTier: sets.New[string](), p6ZoneTier: sets.New[string]()},
		realNodes:  map[string]sets.Set[string]{},
		rackOf:     map[string]string{},
		zoneOf:     map[string]string{},
	}
	member := func(name string, memberType topologyv1alpha1.MemberType) api.MemberConfig {
		return api.MemberConfig{Name: name, Type: memberType, Selector: "exact"}
	}
	all := sets.New[string]()
	var regionMembers []api.MemberConfig
	for z, racks := range nodesInRack {
		zone := p6Zone(z)
		zoneNodes := sets.New[string]()
		var zoneMembers []api.MemberConfig
		for r, count := range racks {
			rack := p6Rack(z, r)
			rackNodes := sets.New[string]()
			var rackMembers []api.MemberConfig
			for n := 0; n < count; n++ {
				node := p6Node(z, r, n)
				tree.nodes = append(tree.nodes, util.BuildNode(node, p6Resources(unitsOfZone[z]), nil))
				tree.rackOf[node] = rack
				tree.zoneOf[node] = zone
				rackNodes.Insert(node)
				rackMembers = append(rackMembers, member(node, topologyv1alpha1.MemberTypeNode))
			}
			tree.hyperNodes[rack] = api.NewHyperNodeInfo(api.BuildHyperNode(rack, p6RackTier, rackMembers))
			tree.byTier[p6RackTier].Insert(rack)
			tree.realNodes[rack] = rackNodes
			zoneMembers = append(zoneMembers, member(rack, topologyv1alpha1.MemberTypeHyperNode))
			zoneNodes = zoneNodes.Union(rackNodes)
		}
		tree.hyperNodes[zone] = api.NewHyperNodeInfo(api.BuildHyperNode(zone, p6ZoneTier, zoneMembers))
		tree.byTier[p6ZoneTier].Insert(zone)
		tree.realNodes[zone] = zoneNodes
		regionMembers = append(regionMembers, member(zone, topologyv1alpha1.MemberTypeHyperNode))
		all = all.Union(zoneNodes)
	}
	if region {
		tree.hyperNodes[p6Region] = api.NewHyperNodeInfo(api.BuildHyperNode(p6Region, p6RegionTier, regionMembers))
		tree.byTier[p6RegionTier] = sets.New(p6Region)
		tree.realNodes[p6Region] = all
	}
	return tree
}

func (tree *p6Tree) node(name string) *v1.Node {
	for _, node := range tree.nodes {
		if node.Name == name {
			return node
		}
	}
	return nil
}

func (tree *p6Tree) taint(name string) {
	tree.node(name).Spec.Taints = []v1.Taint{{Key: "maintenance", Value: "true", Effect: v1.TaintEffectNoSchedule}}
}

func (tree *p6Tree) label(name string, labels map[string]string) {
	node := tree.node(name)
	if node.Labels == nil {
		node.Labels = map[string]string{}
	}
	for key, value := range labels {
		node.Labels[key] = value
	}
}

// p6Occupant returns a running pod that uses units of a node.
func p6Occupant(node string, units int) *v1.Pod {
	return util.BuildPod(p6Namespace, "occupant-"+node, node, v1.PodRunning, p6Request(units), p6OccupantJob, nil, nil)
}

func p6OccupantGroup() *schedulingv1beta1.PodGroup {
	return util.BuildPodGroup(p6OccupantJob, p6Namespace, p6Queue, 0, nil, schedulingv1beta1.PodGroupRunning)
}

// p6JobSpec describes a job under test.
type p6JobSpec struct {
	name string
	// jobMode and jobTier are the network topology of the job: "", "hard" or "soft".
	jobMode string
	jobTier int
	// subGroups pods form that many SubGroups of size pods each; unitsOfGroup
	// are the units a pod of each SubGroup requests. Without SubGroups the
	// job has no SubGroup policy and extra pods only.
	subGroups    int
	size         int
	unitsOfGroup []int
	groupMode    string
	groupTier    int
	// minSubGroups, when not zero, makes the job ready with that many SubGroups.
	minSubGroups int
	// extra pods belong to no SubGroup and request extraUnits each.
	extra      int
	extraUnits int
	// minMember overrides the number of pods the job needs; zero means all it
	// needs by its SubGroups plus the extra pods.
	minMember int
	// minResources: 0 none, 1 the sum of the requests, 2 twice that.
	minResources int
	selector     map[string]string
}

func (s p6JobSpec) podName(group, index int) string {
	return fmt.Sprintf("%s-group-%d-task-%d", s.name, group, index)
}

func (s p6JobSpec) build() (*schedulingv1beta1.PodGroup, []*v1.Pod) {
	var pods []*v1.Pod
	total := 0
	for g := 0; g < s.subGroups; g++ {
		for i := 0; i < s.size; i++ {
			total += s.unitsOfGroup[g]
			pods = append(pods, util.BuildPod(p6Namespace, s.podName(g, i), "", v1.PodPending, p6Request(s.unitsOfGroup[g]), s.name,
				map[string]string{p6GroupLabel: fmt.Sprintf("worker-%d", g)}, s.selector))
		}
	}
	for i := 0; i < s.extra; i++ {
		total += s.extraUnits
		pods = append(pods, util.BuildPod(p6Namespace, fmt.Sprintf("%s-extra-%d", s.name, i), "", v1.PodPending, p6Request(s.extraUnits), s.name,
			map[string]string{"other": "x"}, s.selector))
	}
	minMember := s.minMember
	if minMember == 0 {
		groups := s.subGroups
		if s.minSubGroups != 0 {
			groups = s.minSubGroups
		}
		minMember = groups*s.size + s.extra
	}
	var podGroup *schedulingv1beta1.PodGroup
	if s.subGroups > 0 {
		policy := util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{p6GroupLabel}, s.groupMode, s.groupTier, int32(s.size), int32(s.minSubGroups))
		if s.minSubGroups == 0 {
			policy = util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{p6GroupLabel}, s.groupMode, s.groupTier, int32(s.size))
		}
		podGroup = util.BuildPodGroupWithSubGroupPolicy(s.name, p6Namespace, "", p6Queue, int32(minMember), nil,
			schedulingv1beta1.PodGroupInqueue, s.jobMode, s.jobTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
	} else {
		podGroup = util.BuildPodGroupWithNetWorkTopologies(s.name, p6Namespace, "", p6Queue, int32(minMember), nil,
			schedulingv1beta1.PodGroupInqueue, s.jobMode, s.jobTier)
	}
	if s.jobMode == "" {
		podGroup.Spec.NetworkTopology = nil
	}
	podGroup.Annotations = nil
	if s.minResources > 0 {
		minResources := p6Request(total * s.minResources)
		podGroup.Spec.MinResources = &minResources
	}
	return podGroup, pods
}

// p6Calls counts the framework callbacks of one allocate execution and
// records the calls that score HyperNodes.
type p6Calls struct {
	taskAttempts atomic.Int64
	predicates   atomic.Int64
	allocates    atomic.Int64
	deallocates  atomic.Int64
	orders       atomic.Int64

	mutex sync.Mutex
	// orderLog lists the calls that score HyperNodes, in order, with the
	// events between them: "score <subJob> [<hyperNodes>]", "allocate", "deallocate".
	orderLog []string
	// searched lists the jobs in the order in which their first task was tried.
	searched []string
	// distinct gives every HyperNode and every node a small score of its own,
	// so that no two candidates tie.
	distinct bool
	// scores are added for the named HyperNodes; failing makes scoring a group
	// that holds one of them fail.
	scores  map[string]float64
	failing sets.Set[string]
}

func p6Fraction(name string) float64 {
	hash := fnv.New32a()
	hash.Write([]byte(name))
	return float64(hash.Sum32()%9973) / 9973
}

func (c *p6Calls) note(line string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	c.orderLog = append(c.orderLog, line)
}

func (c *p6Calls) sawJob(job string) {
	c.mutex.Lock()
	defer c.mutex.Unlock()
	for _, seen := range c.searched {
		if seen == job {
			return
		}
	}
	c.searched = append(c.searched, job)
}

func (c *p6Calls) summary() string {
	return fmt.Sprintf("attempts=%d predicates=%d allocates=%d deallocates=%d orders=%d",
		c.taskAttempts.Load(), c.predicates.Load(), c.allocates.Load(), c.deallocates.Load(), c.orders.Load())
}

type p6CounterPlugin struct{ calls *p6Calls }

func (p *p6CounterPlugin) Name() string { return p6Counter }

func (p *p6CounterPlugin) OnSessionOpen(ssn *framework.Session) {
	ssn.AddPrePredicateFn(p.Name(), func(task *api.TaskInfo) error {
		p.calls.taskAttempts.Add(1)
		p.calls.sawJob(string(task.Job))
		return nil
	})
	ssn.AddPredicateFn(p.Name(), func(*api.TaskInfo, *api.NodeInfo) error {
		p.calls.predicates.Add(1)
		return nil
	})
	ssn.AddHyperNodeOrderFn(p.Name(), func(subJob *api.SubJobInfo, hyperNodes map[string][]*api.NodeInfo) (map[string]float64, error) {
		p.calls.orders.Add(1)
		names := make([]string, 0, len(hyperNodes))
		for name := range hyperNodes {
			names = append(names, name)
		}
		sort.Strings(names)
		p.calls.note(fmt.Sprintf("score %s %v", subJob.UID, names))
		scores := map[string]float64{}
		for _, name := range names {
			if p.calls.failing.Has(name) {
				return nil, fmt.Errorf("cannot score %s", name)
			}
			if p.calls.distinct {
				scores[name] = p6Fraction(name) / 1000
			}
			if score, found := p.calls.scores[name]; found {
				scores[name] += score
			}
		}
		return scores, nil
	})
	if p.calls.distinct {
		ssn.AddNodeOrderFn(p.Name(), func(_ *api.TaskInfo, node *api.NodeInfo) (float64, error) {
			return p6Fraction(node.Name), nil
		})
	}
	ssn.AddEventHandler(&framework.EventHandler{
		AllocateFunc: func(event *framework.Event) {
			p.calls.allocates.Add(1)
			p.calls.note("allocate " + event.Task.Name + "@" + event.Task.NodeName)
		},
		DeallocateFunc: func(event *framework.Event) {
			p.calls.deallocates.Add(1)
			p.calls.note("deallocate " + event.Task.Name)
		},
	})
}

func (p *p6CounterPlugin) OnSessionClose(*framework.Session) {}

func p6Tiers() []conf.Tier {
	return []conf.Tier{
		{Plugins: []conf.PluginOption{{
			Name:            gang.PluginName,
			EnabledJobOrder: ptr.To(true), EnabledJobReady: ptr.To(true), EnabledJobPipelined: ptr.To(true), EnabledJobStarving: ptr.To(true),
			EnabledSubJobOrder: ptr.To(true), EnabledSubJobReady: ptr.To(true), EnabledSubJobPipelined: ptr.To(true),
		}}},
		{Plugins: []conf.PluginOption{
			{Name: p6Counter, EnabledPredicate: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true), EnabledNodeOrder: ptr.To(true)},
			{Name: predicates.PluginName, EnabledPredicate: ptr.To(true)},
			{
				Name:             networktopologyaware.PluginName,
				EnabledNodeOrder: ptr.To(true), EnabledHyperNodeOrder: ptr.To(true), EnabledHyperNodeGradient: ptr.To(true),
			},
		}},
	}
}

func p6Plugins(calls *p6Calls) map[string]framework.PluginBuilder {
	return map[string]framework.PluginBuilder{
		gang.PluginName:                 gang.New,
		predicates.PluginName:           predicates.New,
		networktopologyaware.PluginName: networktopologyaware.New,
		p6Counter:                       func(framework.Arguments) framework.Plugin { return &p6CounterPlugin{calls: calls} },
	}
}

// p6Arguments returns the configuration of the allocate action with the given
// arguments, or none.
func p6Arguments(arguments map[string]interface{}) []conf.Configuration {
	if len(arguments) == 0 {
		return nil
	}
	return []conf.Configuration{{Name: "allocate", Arguments: arguments}}
}

func p6Keys(keys ...string) map[string]interface{} {
	arguments := map[string]interface{}{}
	for _, key := range keys {
		arguments[key] = true
	}
	return arguments
}

// p6RecordingCache keeps what a session records for the unschedulable job cache.
type p6RecordingCache struct {
	recorded map[api.JobID][]unschedulable.Rejection
}

func (f *p6RecordingCache) BeginSession()                                      {}
func (f *p6RecordingCache) AddHintProvider(string, unschedulable.HintProvider) {}
func (f *p6RecordingCache) Record(job *api.JobInfo, rejections []unschedulable.Rejection) {
	if f.recorded == nil {
		f.recorded = map[api.JobID][]unschedulable.Rejection{}
	}
	f.recorded[job.UID] = rejections
}
func (f *p6RecordingCache) CachedRejections(*api.JobInfo) []unschedulable.Rejection { return nil }
func (f *p6RecordingCache) Forget(api.JobID)                                        {}

// describe lists what was recorded for a job, in a fixed order.
func (f *p6RecordingCache) describe(job api.JobID) []string {
	rejections, found := f.recorded[job]
	if !found {
		return []string{"not recorded"}
	}
	var lines []string
	for _, rejection := range rejections {
		tasks := make([]string, 0, len(rejection.Tasks))
		for _, task := range rejection.Tasks {
			tasks = append(tasks, string(task))
		}
		sort.Strings(tasks)
		keys := make([]string, 0, len(rejection.HintKeys))
		for _, key := range rejection.HintKeys {
			keys = append(keys, fmt.Sprintf("%v", key))
		}
		sort.Strings(keys)
		hint := "keys=" + strings.Join(keys, ",")
		if rejection.HintKeys == nil {
			hint = "keys=<none>"
		}
		lines = append(lines, fmt.Sprintf("%s/%v %s tasks=%s", rejection.Plugin, rejection.Source, hint, strings.Join(tasks, ",")))
	}
	sort.Strings(lines)
	return lines
}

// p6Fixture is the input of one session.
type p6Fixture struct {
	tree      *p6Tree
	podGroups []*schedulingv1beta1.PodGroup
	pods      []*v1.Pod
	calls     *p6Calls
	prepare   func(ssn *framework.Session)
}

// p6SharedAction, when set, is the action every session runs, as the
// scheduler keeps one action over its sessions. Otherwise each session runs a
// new one.
var p6SharedAction framework.Action

// p6Session is an executed session: the allocate action ran once.
type p6Session struct {
	ssn   *framework.Session
	jobs  map[api.JobID]*api.JobInfo
	cache *p6RecordingCache
	close func()
}

// run opens a session, runs the allocate action once with the arguments and
// returns the session. The caller closes it.
func (f p6Fixture) run(arguments map[string]interface{}) *p6Session {
	calls := f.calls
	if calls == nil {
		calls = &p6Calls{}
	}
	test := uthelper.TestCommonStruct{
		Plugins:             p6Plugins(calls),
		PodGroups:           append(append([]*schedulingv1beta1.PodGroup{}, f.podGroups...), p6OccupantGroup()),
		Pods:                f.pods,
		Queues:              []*schedulingv1beta1.Queue{util.BuildQueue(p6Queue, 1, nil)},
		Nodes:               f.tree.nodes,
		HyperNodesMap:       f.tree.hyperNodes,
		HyperNodesSetByTier: f.tree.byTier,
		HyperNodes:          f.tree.realNodes,
	}
	recording := &p6RecordingCache{}
	ssn := test.RegisterSession(p6Tiers(), p6Arguments(arguments), framework.WithUnschedulableJobCache(recording))
	if f.prepare != nil {
		f.prepare(ssn)
	}
	jobs := map[api.JobID]*api.JobInfo{}
	for id, job := range ssn.Jobs {
		jobs[id] = job
	}
	action := p6SharedAction
	if action == nil {
		action = New()
	}
	test.Run([]framework.Action{action})
	return &p6Session{ssn: ssn, jobs: jobs, cache: recording, close: test.Close}
}

func p6JobID(name string) api.JobID { return api.JobID(p6Namespace + "/" + name) }

// p6Placement lists "<task>=<status>@<node>" of the tasks of a job that the
// action placed or made wait, by task name: bound (the statement was
// committed), held (allocated in a statement that is kept without being
// committed, as for a job that waits) or waits (for resources being released).
func p6Placement(job *api.JobInfo) []string {
	var lines []string
	for _, task := range job.Tasks {
		switch task.Status {
		case api.Binding:
			lines = append(lines, task.Name+"=bound@"+task.NodeName)
		case api.Allocated:
			lines = append(lines, task.Name+"=held@"+task.NodeName)
		case api.Pipelined:
			lines = append(lines, task.Name+"=waits@"+task.NodeName)
		}
	}
	sort.Strings(lines)
	return lines
}

// p6Domains returns the zones the bound, held and waiting tasks of the job
// use, the number of SubGroups split over racks, the number of tasks that are
// bound, and the number that are held or wait.
func p6Domains(tree *p6Tree, job *api.JobInfo) (zones []string, split int, placed, waiting int) {
	zoneSet := sets.New[string]()
	racks := map[api.SubJobID]sets.Set[string]{}
	for _, task := range job.Tasks {
		switch task.Status {
		case api.Binding:
			placed++
		case api.Allocated, api.Pipelined:
			waiting++
		default:
			continue
		}
		zoneSet.Insert(tree.zoneOf[task.NodeName])
		subJob := job.TaskToSubJob[task.UID]
		if racks[subJob] == nil {
			racks[subJob] = sets.New[string]()
		}
		racks[subJob].Insert(tree.rackOf[task.NodeName])
	}
	for subJob, used := range racks {
		if subJob != job.DefaultSubJobID() && used.Len() > 1 {
			split++
		}
	}
	return sets.List(zoneSet), split, placed, waiting
}

func p6Score(score float64) string {
	if math.IsInf(score, -1) {
		return "-Inf"
	}
	return fmt.Sprintf("%.6f", score)
}
