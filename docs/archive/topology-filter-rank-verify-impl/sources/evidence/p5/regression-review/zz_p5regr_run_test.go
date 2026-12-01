package allocate

// Scratch harness of the P5 regression analyst (task 015), second part: the
// argument sets, the dump of a session and the runs of consecutive sessions on
// one scheduler cache. Never committed. See zz_p5regr_test.go.

import (
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	k8sruntime "k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/client-go/tools/record"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/klog/v2"
	fwk "k8s.io/kube-scheduler/framework"

	"volcano.sh/apis/pkg/apis/scheduling"
	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// ---------------------------------------------------------------- argument sets

// An argument set is a mask of the other switches. The argument of the
// decision record is added by the arm of the run.
const (
	regrTie = 1 << iota
	regrRank
	regrFit
	regrSG
	regrQueue
	regrRetry
	// regrRegion is the plugin argument antiaffinity.usable-region.enable of
	// group-topology-affinity (family anti only; elsewhere it changes nothing).
	regrRegion
)

var regrMaskParts = []struct {
	bit  int
	name string
	key  string
}{
	{regrTie, "tie", conf.EnableDeterministicTieBreakKey},
	{regrRank, "rank", conf.EnableHyperNodeRankVerifyKey},
	{regrFit, "fit", conf.EnableHyperNodeFitBoundKey},
	{regrSG, "sg", conf.EnableSubGroupJobRankVerifyKey},
	{regrQueue, "queue", conf.EnableHyperNodeQueueNodeFilterKey},
	{regrRetry, "retry", regrRetryKey},
	{regrRegion, "region", ""},
}

func regrMaskName(mask int) string {
	var names []string
	for _, part := range regrMaskParts {
		if mask&part.bit != 0 {
			names = append(names, part.name)
		}
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, "+")
}

func regrMaskKeys(mask int, record bool) []string {
	var keys []string
	for _, part := range regrMaskParts {
		if mask&part.bit != 0 && part.key != "" {
			keys = append(keys, part.key)
		}
	}
	if record {
		keys = append(keys, regrRecordKey)
	}
	return keys
}

func regrEnv(name string, fallback int) int {
	if value, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return value
	}
	return fallback
}

// regrMasksOfEnv reads REGR_MASKS: all6 (the 64 sets of the six action
// arguments), all7 (with the plugin argument: 128), or a list of masks.
func regrMasksOfEnv() []int {
	chosen := os.Getenv("REGR_MASKS")
	var masks []int
	switch chosen {
	case "":
		return []int{regrTie | regrRank}
	case "all6":
		for mask := 0; mask < 64; mask++ {
			masks = append(masks, mask)
		}
	case "all7":
		for mask := 0; mask < 128; mask++ {
			masks = append(masks, mask)
		}
	default:
		for _, text := range strings.Split(chosen, ",") {
			mask, err := strconv.Atoi(text)
			if err != nil {
				panic(err)
			}
			masks = append(masks, mask)
		}
	}
	return masks
}

// ---------------------------------------------------------------- logs

// regrLogs keeps all log lines while on.
type regrLogs struct {
	mu    sync.Mutex
	on    atomic.Bool
	lines []string
}

func (l *regrLogs) Write(p []byte) (int, error) {
	if !l.on.Load() {
		return len(p), nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, strings.Split(strings.TrimRight(string(p), "\n"), "\n")...)
	return len(p), nil
}

func (l *regrLogs) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	lines := l.lines
	l.lines = nil
	return lines
}

func regrCollectLogs(t *testing.T, verbosity string) *regrLogs {
	t.Helper()
	flags := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(flags)
	if err := flags.Set("v", verbosity); err != nil {
		t.Fatal(err)
	}
	logs := &regrLogs{}
	klog.LogToStderr(false)
	klog.SetOutput(logs)
	t.Cleanup(func() {
		klog.LogToStderr(true)
		klog.SetOutput(nil)
		_ = flags.Set("v", "0")
	})
	return logs
}

var regrLogHeader = regexp.MustCompile(`^[IWEF]\d{4} [0-9:.]+ +\d+ [^\]]+\] `)

// regrRecordLines are the log lines that P5 adds, by what they hold. klog
// writes a warning to the outputs of the severities info and warning, and an
// error to three: with the one writer of the harness the warning counts twice
// and an error three times.
var regrRecordLines = map[string]string{
	"selected":     `"Selected hyperNode for job"`,
	"notFound":     `"No hyperNode found for job"`,
	"jobTable":     `"Verdicts of the candidate hyperNodes of job"`,
	"subJobTable":  `"Verdicts of the candidate hyperNodes of subJob"`,
	"inconsistent": `Decision record of`,
	"ignored":      `Argument hyperNodeDecisionRecordEnable of action`,
}

// regrLogSummary describes the lines a session logged: how many, how many of
// each kind P5 adds, and a checksum of the others, without their headers
// (time, process, source line) and sorted (the predicates run in parallel).
// The key P5 adds to the line of the search options is taken out.
func regrLogSummary(lines []string) (total int, kinds map[string]int, sum, sequence string, bytes int) {
	kinds = map[string]int{}
	var others, ordered []string
next:
	for _, line := range lines {
		bytes += len(line) + 1
		line = regrLogHeader.ReplaceAllString(line, "")
		for kind, text := range regrRecordLines {
			if strings.Contains(line, text) {
				kinds[kind]++
				continue next
			}
		}
		if strings.Contains(line, "Search options of the allocate action changed") {
			line = strings.Replace(line, " hyperNodeDecisionRecord=false", "", 1)
			line = strings.Replace(line, " hyperNodeDecisionRecord=true", "", 1)
		}
		others = append(others, line)
		// The trials in the order they were made: these lines are logged by
		// the goroutine of the action.
		for _, text := range regrTrialLines {
			if strings.Contains(line, text) {
				ordered = append(ordered, line)
				break
			}
		}
	}
	sequenceHash := sha256.Sum256([]byte(strings.Join(ordered, "\n")))
	sort.Strings(others)
	hash := sha256.Sum256([]byte(strings.Join(others, "\n")))
	return len(lines), kinds, fmt.Sprintf("%x", hash[:8]), fmt.Sprintf("%d:%x", len(ordered), sequenceHash[:8]), bytes
}

// regrTrialLines are the lines that tell, at verbosity 3, which job and
// subJob is tried in which HyperNode, which HyperNode is left out or chosen,
// and which task is bound or held on which node.
var regrTrialLines = []string{"Try to allocate resource", "to hyperNode success", "Leave out hyperNode", "with other orders of its subJobs",
	"Binding Task", "Pipelining Task", "from nomination success"}

// ---------------------------------------------------------------- metrics

// regrSearchMetrics reads the series of the decision record and of the retry
// from the default registry: counters by their labels, histograms as count
// and sum.
func regrSearchMetrics() map[string]float64 {
	values := map[string]float64{}
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		panic(err)
	}
	for _, family := range families {
		name := family.GetName()
		if !strings.HasPrefix(name, "volcano_hypernode_search_") && !strings.HasPrefix(name, "volcano_subjob_order_retry_") {
			continue
		}
		for _, metric := range family.GetMetric() {
			var labels []string
			for _, label := range metric.GetLabel() {
				labels = append(labels, label.GetName()+"="+label.GetValue())
			}
			series := name + "{" + strings.Join(labels, ",") + "}"
			switch {
			case metric.GetCounter() != nil:
				values[series] = metric.GetCounter().GetValue()
			case metric.GetHistogram() != nil:
				values[series+"_count"] = float64(metric.GetHistogram().GetSampleCount())
				values[series+"_sum"] = metric.GetHistogram().GetSampleSum()
			}
		}
	}
	return values
}

func regrMetricsDelta(before, after map[string]float64) map[string]float64 {
	delta := map[string]float64{}
	for series, value := range after {
		if value != before[series] {
			delta[series] = value - before[series]
		}
	}
	return delta
}

// ---------------------------------------------------------------- events, job cache

// regrRecorder records the events with the object they are about.
type regrRecorder struct {
	mu     sync.Mutex
	events []string
}

var _ record.EventRecorder = &regrRecorder{}

func (r *regrRecorder) add(object k8sruntime.Object, eventtype, reason, message string) {
	kind := "PodGroup"
	if _, isPod := object.(*v1.Pod); isPod {
		kind = "Pod"
	}
	name := "?"
	if accessor, err := meta.Accessor(object); err == nil {
		name = accessor.GetName()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, fmt.Sprintf("%s/%s %s %s: %s", kind, name, eventtype, reason, message))
}

func (r *regrRecorder) Event(object k8sruntime.Object, eventtype, reason, message string) {
	r.add(object, eventtype, reason, message)
}

func (r *regrRecorder) Eventf(object k8sruntime.Object, eventtype, reason, messageFmt string, args ...interface{}) {
	r.add(object, eventtype, reason, fmt.Sprintf(messageFmt, args...))
}

func (r *regrRecorder) AnnotatedEventf(object k8sruntime.Object, _ map[string]string, eventtype, reason, messageFmt string, args ...interface{}) {
	r.add(object, eventtype, reason, fmt.Sprintf(messageFmt, args...))
}

func (r *regrRecorder) take() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := r.events
	r.events = nil
	sort.Strings(events)
	return events
}

// regrJobCache is the unschedulable job cache of the scheduler, which also
// keeps what a session records.
type regrJobCache struct {
	*unschedulable.JobCache
	mu       sync.Mutex
	recorded map[api.JobID][]unschedulable.Rejection
}

func newRegrJobCache() *regrJobCache {
	return &regrJobCache{JobCache: unschedulable.NewJobCache(0), recorded: map[api.JobID][]unschedulable.Rejection{}}
}

func (c *regrJobCache) Record(job *api.JobInfo, rejections []unschedulable.Rejection) {
	c.mu.Lock()
	c.recorded[job.UID] = rejections
	c.mu.Unlock()
	c.JobCache.Record(job, rejections)
}

func (c *regrJobCache) take() map[api.JobID][]unschedulable.Rejection {
	c.mu.Lock()
	defer c.mu.Unlock()
	recorded := c.recorded
	c.recorded = map[api.JobID][]unschedulable.Rejection{}
	return recorded
}

// ---------------------------------------------------------------- dumps

type regrJobDump struct {
	Class   string `json:"class"`
	Placed  string `json:"placed"`
	Report  string `json:"report"`
	State   string `json:"state"`
	Record  string `json:"record"`
	Skip    string `json:"skip,omitempty"`
	SubJobs int    `json:"subJobs"`
}

type regrSessionDump struct {
	Scenario   int                    `json:"scenario"`
	Case       string                 `json:"case,omitempty"`
	Family     string                 `json:"family"`
	Mask       int                    `json:"mask"`
	KeySet     string                 `json:"keySet"`
	Arm        string                 `json:"arm"`
	Session    int                    `json:"session"`
	Start      string                 `json:"start,omitempty"`
	Jobs       map[string]regrJobDump `json:"jobs"`
	Nodes      string                 `json:"nodes"`
	Counts     string                 `json:"counts"`
	Ledger     string                 `json:"ledger"`
	Violations []string               `json:"violations"`
	Metrics    map[string]float64     `json:"metrics,omitempty"`
	PodWrites  []string               `json:"podWrites,omitempty"`
	PGWrites   []string               `json:"pgWrites,omitempty"`
	Events     []string               `json:"events,omitempty"`
	Deleted    string                 `json:"deleted,omitempty"`
	Ran        []string               `json:"ran,omitempty"`
	LogLines   int                    `json:"logLines,omitempty"`
	LogBytes   int                    `json:"logBytes,omitempty"`
	LogKinds   map[string]int         `json:"logKinds,omitempty"`
	LogSum     string                 `json:"logSum,omitempty"`
	LogSeq     string                 `json:"logSeq,omitempty"`
	Mallocs    uint64                 `json:"mallocs,omitempty"`
	Bytes      uint64                 `json:"bytes,omitempty"`
	// HeapKept is the heap in use after the session is closed and the
	// garbage collected, less the heap in use before the session was opened:
	// what the session leaves behind, the record of the action included.
	HeapKept int64 `json:"heapKept,omitempty"`
}

func regrResource(resource *api.Resource) string {
	parts := []string{fmt.Sprintf("cpu %.0f", resource.MilliCPU), fmt.Sprintf("memory %.0f", resource.Memory)}
	names := make([]string, 0, len(resource.ScalarResources))
	for name, value := range resource.ScalarResources {
		if value != 0 {
			names = append(names, string(name))
		}
	}
	sort.Strings(names)
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s %.0f", name, resource.ScalarResources[v1.ResourceName(name)]))
	}
	return strings.Join(parts, ", ")
}

func regrDescribeRejections(rejections []unschedulable.Rejection, recorded bool) string {
	if !recorded {
		return "not recorded"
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
			keys = append(keys, string(key))
		}
		lines = append(lines, fmt.Sprintf("%s/%v tasks=%v keys=%v", rejection.Plugin, rejection.Source, tasks, keys))
	}
	sort.Strings(lines)
	return strings.Join(lines, " | ")
}


// regrDescribe fills the dump with what the session left: per job its class
// (bound: ready and at least one task binding; waiting: tasks held and not
// bound; nothing), the placements, the report, and the state of its tasks and
// subJobs; the resources of the nodes; and the violations of what must hold
// whatever the search does.
func regrDescribe(ssn *framework.Session, s regrScenario, built regrBuilt, dump *regrSessionDump) {
	tree := built.fixture.tree
	dump.Jobs = map[string]regrJobDump{}
	heldCPU := map[string]float64{}
	boundTasks, boundCPU := map[api.TaskID]string{}, map[api.TaskID]float64{}
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		if job.Name == searchTestOccupantJob || job.Name == regrAnchor {
			continue
		}
		var spec regrJob
		for _, candidate := range s.Jobs {
			if candidate.Name == job.Name {
				spec = candidate
			}
		}
		var tasks, placed []string
		bound, held := 0, 0
		racks, zones := map[api.SubJobID]sets.Set[string]{}, map[api.SubJobID]sets.Set[string]{}
		jobZones, jobRacks := sets.New[string](), sets.New[string]()
		for _, task := range job.Tasks {
			reason, message, nominated := job.TaskSchedulingReason(task.UID)
			last := "none"
			if task.LastTransaction != nil {
				last = fmt.Sprintf("%+v", *task.LastTransaction)
			}
			tasks = append(tasks, fmt.Sprintf("    task %s: %s on %q pod %q nominated %q/%q in %q last %s: %s: %s", task.Name, task.Status, task.NodeName,
				task.Pod.Spec.NodeName, task.Pod.Status.NominatedNodeName, nominated, task.JobAllocatedHyperNode, last, reason, message))
			fresh := false
			switch task.Status {
			case api.Binding:
				bound++
				fresh = true
				placed = append(placed, task.Name+"="+task.NodeName)
				boundTasks[task.UID], boundCPU[task.UID] = task.NodeName, task.Resreq.MilliCPU
			case api.Allocated, api.Pipelined:
				held++
				fresh = true
				placed = append(placed, task.Name+"~"+task.NodeName)
			}
			if task.NodeName == "" {
				continue
			}
			subJob := job.TaskToSubJob[task.UID]
			if racks[subJob] == nil {
				racks[subJob], zones[subJob] = sets.New[string](), sets.New[string]()
			}
			racks[subJob].Insert(tree.rackOfNode[task.NodeName])
			zones[subJob].Insert(tree.zoneOfNode(task.NodeName))
			jobZones.Insert(tree.zoneOfNode(task.NodeName))
			jobRacks.Insert(tree.rackOfNode[task.NodeName])
			if !fresh {
				continue
			}
			heldCPU[task.NodeName] += task.Resreq.MilliCPU
			node := ssn.Nodes[task.NodeName]
			if node == nil {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on unknown node %q", task.Name, task.NodeName))
				continue
			}
			if len(node.Node.Spec.Taints) > 0 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on tainted node %s", task.Name, task.NodeName))
			}
			if task.Pod.Spec.NodeSelector["pool"] == "a" && node.Node.Labels["pool"] != "a" {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on %s outside its pool", task.Name, task.NodeName))
			}
			if s.Family == "queue" && node.Node.Labels[schedulingv1beta1.NodeGroupNameKey] != regrTeamGroup {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on %s, which its queue cannot use", task.Name, task.NodeName))
			}
			if spec.Anti && s.AnchorZone >= 0 && tree.zoneOfNode(task.NodeName) == rackTreeZone(s.AnchorZone) {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s is placed on %s in the zone of the other PodGroup", task.Name, task.NodeName))
			}
		}
		sort.Strings(tasks)
		sort.Strings(placed)
		class := "nothing"
		switch {
		case ssn.JobReady(job) && bound > 0:
			class = "bound"
		case bound+held > 0:
			class = "waiting"
		}
		for subJobID, used := range racks {
			subJob := job.SubJobs[subJobID]
			if subJob == nil {
				continue
			}
			hard, tier := subJob.IsHardTopologyMode()
			if !hard {
				continue
			}
			if tier == searchTestRackTier && used.Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses racks %v", subJobID, sets.List(used)))
			} else if tier == searchTestZoneTier && zones[subJobID].Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses zones %v", subJobID, sets.List(zones[subJobID])))
			}
		}
		if hard, tier := job.IsHardTopologyMode(); hard {
			if tier == searchTestRackTier && jobRacks.Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses racks %v", id, sets.List(jobRacks)))
			} else if tier == searchTestZoneTier && jobZones.Len() > 1 {
				dump.Violations = append(dump.Violations, fmt.Sprintf("%s uses zones %v", id, sets.List(jobZones)))
			}
		}
		var subJobs []string
		toPlace := 0
		for _, subJobID := range sets.List(sets.KeySet(job.SubJobs)) {
			subJob := job.SubJobs[subJobID]
			subJobs = append(subJobs, fmt.Sprintf("    subJob %s: allocated %q nominated %q", subJobID, subJob.AllocatedHyperNode, subJob.NominatedHyperNode))
			toPlace++
		}
		skip := ""
		if job.Skip.Skipped() {
			skip = fmt.Sprintf("allocate=%t tasks=%d", job.Skip.Allocate, len(job.Skip.Tasks))
		}
		dump.Jobs[job.Name] = regrJobDump{
			Class: class, Placed: strings.Join(placed, ","), Report: job.FitError(), Skip: skip, SubJobs: toPlace,
			State: fmt.Sprintf("allocated %q dirty %t\n%s\n%s", job.AllocatedHyperNode, job.AllocatedHyperNodeDirty, strings.Join(subJobs, "\n"), strings.Join(tasks, "\n")),
		}
	}
	var nodes []string
	for _, name := range sets.List(sets.KeySet(ssn.Nodes)) {
		node := ssn.Nodes[name]
		nodes = append(nodes, fmt.Sprintf("  node %s: %d tasks idle %s used %s pipelined %s releasing %s", name, len(node.Tasks),
			regrResource(node.Idle), regrResource(node.Used), regrResource(node.Pipelined), regrResource(node.Releasing)))
		if node.Idle.MilliCPU < 0 || node.Idle.Memory < 0 {
			dump.Violations = append(dump.Violations, "node "+name+" is overcommitted")
		}
		if node.Used.MilliCPU > node.Allocatable.MilliCPU {
			dump.Violations = append(dump.Violations, "node "+name+" uses more than it has")
		}
		if node.Pipelined.MilliCPU > node.Idle.MilliCPU+node.Releasing.MilliCPU {
			dump.Violations = append(dump.Violations, "node "+name+" has more waiting for it than it releases")
		}
	}
	dump.Nodes = strings.Join(nodes, "\n")
	// The plugins were told of exactly what is held, on the node it is held on.
	ledger := built.ledger
	ledger.mu.Lock()
	var lines []string
	for _, name := range sets.List(sets.KeySet(ssn.Nodes)) {
		if ledger.cpu[name] != heldCPU[name] {
			dump.Violations = append(dump.Violations, fmt.Sprintf("plugins were told of %.0f CPU allocated on %s, held are %.0f", ledger.cpu[name], name, heldCPU[name]))
		}
		if ledger.cpu[name] != 0 {
			lines = append(lines, fmt.Sprintf("%s=%.0f", name, ledger.cpu[name]))
		}
	}
	for _, violation := range ledger.violations {
		dump.Violations = append(dump.Violations, "event: "+violation)
	}
	ledger.violations = nil
	ledger.bound, ledger.boundCPU = boundTasks, boundCPU
	ledger.mu.Unlock()
	dump.Ledger = strings.Join(lines, ",")
	sort.Strings(dump.Violations)
}


func regrOut(t *testing.T) *json.Encoder {
	out, err := os.Create(os.Getenv("REGR_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { out.Close() })
	return json.NewEncoder(out)
}


// regrStatusUpdater records what the scheduler writes to pods and PodGroups,
// and takes the place of the API server and the informers: the conditions it
// is given are kept on the pod the cache holds, and the status of a PodGroup
// is put into the cache after the session, so that the next session finds
// what it would find in a cluster.
type regrStatusUpdater struct {
	util.FakeStatusUpdater
	mu        sync.Mutex
	pods      map[string]*v1.Pod
	podWrites []string
	pgWrites  []string
	pgStatus  map[api.JobID]scheduling.PodGroupStatus
}

func (u *regrStatusUpdater) UpdatePodStatus(pod *v1.Pod) (*v1.Pod, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	line := pod.Name + ":"
	for _, condition := range pod.Status.Conditions {
		if condition.Type == v1.PodScheduled {
			line += fmt.Sprintf(" %s/%s: %s", condition.Status, condition.Reason, condition.Message)
		}
	}
	u.podWrites = append(u.podWrites, line+fmt.Sprintf(" nominated=%q", pod.Status.NominatedNodeName))
	key := pod.Namespace + "/" + pod.Name
	if held := u.pods[key]; held != nil {
		if held.Status.NominatedNodeName != pod.Status.NominatedNodeName {
			// The cache takes the pod it is given back (syncTaskPodToCache).
			u.pods[key] = pod
		} else {
			held.Status.Conditions = pod.Status.Conditions
		}
	}
	return pod, nil
}

func (u *regrStatusUpdater) UpdatePodGroup(pg *api.PodGroup) (*api.PodGroup, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	var conditions []string
	for _, condition := range pg.Status.Conditions {
		conditions = append(conditions, fmt.Sprintf("%s=%s/%s: %s", condition.Type, condition.Status, condition.Reason, condition.Message))
	}
	u.pgWrites = append(u.pgWrites, fmt.Sprintf("%s: phase=%s running=%d annotation=%q conditions=%s", pg.Name, pg.Status.Phase, pg.Status.Running,
		pg.Annotations[api.JobAllocatedHyperNode], strings.Join(conditions, " ; ")))
	u.pgStatus[api.JobID(pg.Namespace+"/"+pg.Name)] = *pg.Status.DeepCopy()
	return pg, nil
}

// settle puts the PodGroup statuses that were written into the cache and
// returns what was written since the last call.
func (u *regrStatusUpdater) settle(sc *cache.SchedulerCache) (pods, podGroups []string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	sc.Mutex.Lock()
	for id, status := range u.pgStatus {
		if job := sc.Jobs[id]; job != nil && job.PodGroup != nil {
			job.PodGroup.Status = status
		}
	}
	sc.Mutex.Unlock()
	u.pgStatus = map[api.JobID]scheduling.PodGroupStatus{}
	pods, podGroups = u.podWrites, u.pgWrites
	u.podWrites, u.pgWrites = nil, nil
	sort.Strings(pods)
	sort.Strings(podGroups)
	return pods, podGroups
}

func regrNewCache(t *testing.T, built regrBuilt, updater *regrStatusUpdater, recorder record.EventRecorder) *cache.SchedulerCache {
	t.Helper()
	fixture := built.fixture
	// The evictor only notes the pods (REGR_PIPELINE); nothing else evicts.
	sc := cache.NewCustomMockSchedulerCache("volcano", nil, util.NewFakeEvictor(1<<16), updater, nil, recorder)
	sc.BindFlowChannel = make(chan *cache.BindContext, 4096)
	queue := fixture.queue
	if queue == nil {
		queue = util.BuildQueue(searchTestQueue, 1, nil)
	}
	sc.AddQueueV1beta1(queue)
	for _, node := range fixture.tree.nodes {
		if err := sc.AddOrUpdateNode(node); err != nil {
			t.Fatal(err)
		}
	}
	ready := &atomic.Bool{}
	ready.Store(true)
	sc.HyperNodesInfo = api.NewHyperNodesInfoWithCache(fixture.tree.hyperNodes, fixture.tree.byTier, fixture.tree.realNodes, ready)
	for _, podGroup := range append(fixture.podGroups, searchTestOccupantGroup()) {
		sc.AddPodGroupV1beta1(podGroup)
	}
	for _, pod := range fixture.pods {
		updater.pods[pod.Namespace+"/"+pod.Name] = pod
		sc.AddPod(pod)
	}
	return sc
}

// regrStart describes what a session starts from: the pods of the pending
// tasks as the cache hands them out, and what the unschedulable job cache
// decided to leave out.
func regrStart(ssn *framework.Session) string {
	var lines []string
	for _, id := range sets.List(sets.KeySet(ssn.Jobs)) {
		job := ssn.Jobs[id]
		if job.Name == searchTestOccupantJob || job.Name == regrAnchor {
			continue
		}
		lines = append(lines, fmt.Sprintf("job %s: allocated %q skip allocate=%t tasks=%d", job.Name, job.AllocatedHyperNode, job.Skip.Allocate, len(job.Skip.Tasks)))
		var tasks []string
		for _, task := range job.Tasks {
			condition := ""
			for _, c := range task.Pod.Status.Conditions {
				if c.Type == v1.PodScheduled {
					condition = c.Reason + ": " + c.Message
				}
			}
			tasks = append(tasks, fmt.Sprintf("  task %s: %s on %q pod %q nominated %q last %t condition %s", task.Name, task.Status, task.NodeName, task.Pod.Spec.NodeName,
				task.Pod.Status.NominatedNodeName, task.LastTransaction != nil, condition))
		}
		sort.Strings(tasks)
		lines = append(lines, tasks...)
		for _, subJobID := range sets.List(sets.KeySet(job.SubJobs)) {
			subJob := job.SubJobs[subJobID]
			lines = append(lines, fmt.Sprintf("  subJob %s: allocated %q nominated %q", subJobID, subJob.AllocatedHyperNode, subJob.NominatedHyperNode))
		}
	}
	return strings.Join(lines, "\n")
}


// regrSessionSeed is the seed of the random source of a session: the same
// for both arms, another one for every session.
func regrSessionSeed(seed, scenario, mask, session int) int64 {
	return int64(seed)*1_000_003 + int64(scenario)*10_007 + int64(mask)*101 + int64(session)
}

// TestP5RegrSessions runs REGR_SESSIONS consecutive sessions on one scheduler
// cache with one action, as the scheduler does, for every scenario and
// argument set, and writes a line per session with what the session started
// from, what it left, and what was written to the pods, the PodGroups and the
// events.
//
//	REGR_ARM      off: without the argument of the decision record; on: with it.
//	REGR_SWITCH   n > 0: the arm is the other one after session n.
//	REGR_CACHE    1: the feature gate UnschedulableJobCache and the scheduler's cache.
//	REGR_FORGET   n: the records of that cache are forgotten before every n-th
//	              session after the first, as when maxSkipDuration has passed.
//	REGR_RAND     1: math/rand is seeded before every session with a seed that
//	              does not depend on the arm (needs GODEBUG=randseednop=0).
//	              Tried and not used: two runs with the same seeds still
//	              differ without deterministicTieBreakEnable, because the
//	              tied candidates are listed in the order of a map.
//	REGR_RESTART  1: a new action and a new job cache before every session but
//	              the first; n > 1: only before session n.
//	REGR_DELETE   n: an occupant pod is deleted after session n.
//	REGR_CHURN    1: an occupant pod is deleted after every session (the cluster
//	              empties); 2: and the one deleted a session earlier comes back
//	              (the cluster changes before every session and stays full).
//	REGR_PIPELINE 1: after the allocate action, the pending tasks of every job it
//	              placed nothing of are pipelined on a node and committed, as
//	              the preempt, gangpreempt and reclaim actions leave a job they
//	              make room for (an emulation: no pod is evicted).
//	REGR_RUN      1: the pods a session binds are running before the next one
//	              (otherwise they stay in the state Binding, as in the window
//	              between the bind call and the update of the pod).
//	REGR_V        verbosity of klog; REGR_LOG=1 summarises the lines of a session.
//	REGR_ALLOCS   1: heap objects and bytes allocated while the action runs.
func TestP5RegrSessions(t *testing.T) {
	arm := os.Getenv("REGR_ARM")
	if arm != "off" && arm != "on" {
		t.Fatalf("REGR_ARM=%q", arm)
	}
	switchAfter := regrEnv("REGR_SWITCH", 0)
	realCache := regrEnv("REGR_CACHE", 0) == 1
	if realCache {
		featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	}
	seed := regrEnv("REGR_SEED", 1)
	random := rand.New(rand.NewSource(int64(seed)))
	family := os.Getenv("REGR_FAMILY")
	sessions := regrEnv("REGR_SESSIONS", 1)
	deleteAfter := regrEnv("REGR_DELETE", 0)
	restart := regrEnv("REGR_RESTART", 0)
	seeded := regrEnv("REGR_RAND", 0) == 1
	withLogs := regrEnv("REGR_LOG", 0) == 1
	withAllocs := regrEnv("REGR_ALLOCS", 0) == 1
	brief := regrEnv("REGR_BRIEF", 0) == 1
	runBound := regrEnv("REGR_RUN", 0) == 1
	forget := regrEnv("REGR_FORGET", 0)
	churn := regrEnv("REGR_CHURN", 0)
	pipelineAfter := regrEnv("REGR_PIPELINE", 0) == 1
	out := regrOut(t)
	logs := regrCollectLogs(t, strconv.Itoa(regrEnv("REGR_V", 0)))
	skip := regrEnv("REGR_SKIP", 0)
	masks := regrMasksOfEnv()
	t.Cleanup(framework.CleanupPluginBuilders)
	for i := 0; i < skip+regrEnv("REGR_N", 100); i++ {
		scenario := regrScenarioOf(random, family, i)
		// The pod to delete is drawn for every scenario, so that the
		// scenarios do not depend on the options.
		victim := random.Intn(1 << 20)
		if i < skip {
			continue
		}
		for _, mask := range masks {
			built := scenario.build(mask&regrRegion != 0)
			updater := &regrStatusUpdater{pods: map[string]*v1.Pod{}, pgStatus: map[api.JobID]scheduling.PodGroupStatus{}}
			recorder := &regrRecorder{}
			schedulerCache := regrNewCache(t, built, updater, recorder)
			callbacks := &searchCallbacks{}
			plugins := searchPluginBuilders(callbacks)
			for name, builder := range built.fixture.plugins {
				plugins[name] = builder
			}
			uthelper.RegisterPlugins(plugins)
			var options []framework.SessionOption
			var jobCache *regrJobCache
			if realCache {
				jobCache = newRegrJobCache()
				options = append(options, framework.WithUnschedulableJobCache(jobCache))
			}
			action := New()
			before := callbacks.counts()
			var churned *v1.Pod
			for session := 1; session <= sessions; session++ {
				record := (arm == "on") != (switchAfter > 0 && session > switchAfter)
				// A restart of the scheduler: the action and the unschedulable
				// job cache start anew, the scheduler cache keeps what the API
				// server would hold.
				if session > 1 && (restart == 1 || restart == session) {
					action = New()
					if realCache {
						jobCache = newRegrJobCache()
						options = []framework.SessionOption{framework.WithUnschedulableJobCache(jobCache)}
					}
				}
				// The records of the unschedulable job cache expire: the
				// watchdog of the scheduler forgets a record after
				// maxSkipDuration, and the job is searched again.
				if jobCache != nil && forget > 0 && session > 1 && (session-1)%forget == 0 {
					for _, job := range scenario.Jobs {
						jobCache.Forget(api.JobID(searchTestNamespace + "/" + job.Name))
					}
				}
				if seeded {
					rand.Seed(regrSessionSeed(seed, i, mask, session)) //nolint:staticcheck
				}
				dump := regrSessionDump{Scenario: i, Case: scenario.Name, Family: family, Mask: mask, KeySet: regrMaskName(mask), Session: session,
					Arm: map[bool]string{false: "off", true: "on"}[record]}
				metricsBefore := regrSearchMetrics()
				var heapBefore runtime.MemStats
				if withAllocs {
					runtime.GC()
					runtime.GC()
					runtime.ReadMemStats(&heapBefore)
				}
				ssn := framework.OpenSession(schedulerCache, built.fixture.tiers, searchConfiguration(regrMaskKeys(mask, record)...), options...)
				if !brief {
					dump.Start = regrStart(ssn)
				}
				var memBefore, memAfter runtime.MemStats
				if withAllocs {
					runtime.GC()
					runtime.ReadMemStats(&memBefore)
				}
				logs.on.Store(true)
				action.Execute(ssn)
				logs.on.Store(false)
				if withAllocs {
					runtime.ReadMemStats(&memAfter)
					dump.Mallocs, dump.Bytes = memAfter.Mallocs-memBefore.Mallocs, memAfter.TotalAlloc-memBefore.TotalAlloc
				}
				if pipelineAfter {
					regrPipelineUnplaced(ssn, scenario)
				}
				regrDescribe(ssn, scenario, built, &dump)
				counts := callbacks.counts()
				dump.Counts = fmt.Sprintf("%+v", searchCallbackCounts{taskAttempts: counts.taskAttempts - before.taskAttempts, predicates: counts.predicates - before.predicates,
					allocates: counts.allocates - before.allocates, deallocates: counts.deallocates - before.deallocates, hyperNodeOrders: counts.hyperNodeOrders - before.hyperNodeOrders})
				before = counts
				framework.CloseSession(ssn)
				if withAllocs {
					var heapAfter runtime.MemStats
					runtime.GC()
					runtime.GC()
					runtime.ReadMemStats(&heapAfter)
					dump.HeapKept = int64(heapAfter.HeapAlloc) - int64(heapBefore.HeapAlloc)
				}
				if runBound {
					// The pods the session bound run before the next one, as
					// in a cluster: the plugins are told of nothing that is
					// held any more.
					dump.Ran = regrRunBound(schedulerCache, updater, jobCache)
					built.ledger.mu.Lock()
					built.ledger.bound, built.ledger.boundCPU = nil, nil
					built.ledger.mu.Unlock()
				}
				// What a session holds without binding it is given back when
				// the session closes; the ledger starts the next one empty.
				built.ledger.carry()
				dump.PodWrites, dump.PGWrites = updater.settle(schedulerCache)
				dump.Events = recorder.take()
				dump.Metrics = regrMetricsDelta(metricsBefore, regrSearchMetrics())
				if jobCache != nil {
					recorded := jobCache.take()
					for name, job := range dump.Jobs {
						rejections, found := recorded[api.JobID(searchTestNamespace+"/"+name)]
						job.Record = regrDescribeRejections(rejections, found)
						dump.Jobs[name] = job
					}
				}
				lines := logs.take()
				if withLogs {
					dump.LogLines, dump.LogKinds, dump.LogSum, dump.LogSeq, dump.LogBytes = regrLogSummary(lines)
				}
				if brief {
					dump.Nodes = ""
					for name, job := range dump.Jobs {
						job.State = ""
						dump.Jobs[name] = job
					}
				}
				// Churn: after every session the next occupant pod, in a fixed
				// order, is deleted; with REGR_CHURN=2 the one deleted
				// after the session before comes back (a pod that is
				// replaced), so that the cluster changes before every
				// session and stays as full as it was.
				if churn > 0 && len(built.occupants) > 0 {
					if churn == 2 && churned != nil {
						schedulerCache.AddPod(churned)
						if jobCache != nil {
							jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Add}, nil, churned)
						}
						dump.Deleted = "+" + churned.Name + " "
						churned = nil
					}
					if churn == 2 || session <= len(built.occupants) {
						pod := built.occupants[(victim+session)%len(built.occupants)]
						schedulerCache.DeletePod(pod)
						if jobCache != nil {
							jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
						}
						dump.Deleted += "-" + pod.Name
						churned = pod
					}
				}
				if session == deleteAfter && len(built.occupants) > 0 {
					pod := built.occupants[victim%len(built.occupants)]
					schedulerCache.DeletePod(pod)
					if jobCache != nil {
						jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
					}
					dump.Deleted = pod.Name
				}
				if err := out.Encode(dump); err != nil {
					t.Fatal(err)
				}
			}
			cache.ShutdownMockSchedulerCache(schedulerCache)
		}
	}
}

// regrPipelineUnplaced leaves the jobs that the allocate action placed nothing
// of as an action that preempts for them does: for each pending task, in the
// order of their names, the running pods of other PodGroups on a node are
// evicted and the task is pipelined there, with the mark that pods were
// evicted for it; the statement is committed. The nodes are taken in the
// order of their names, one task each, and a node that cannot take the task
// is passed over.
func regrPipelineUnplaced(ssn *framework.Session, s regrScenario) {
	nodes := sets.List(sets.KeySet(ssn.Nodes))
	next := 0
	for _, spec := range s.Jobs {
		job := ssn.Jobs[api.JobID(searchTestNamespace+"/"+spec.Name)]
		if job == nil || len(job.TaskStatusIndex[api.Allocated])+len(job.TaskStatusIndex[api.Binding])+len(job.TaskStatusIndex[api.Pipelined]) > 0 {
			continue
		}
		stmt := framework.NewStatement(ssn)
		var pending []*api.TaskInfo
		for _, task := range job.TaskStatusIndex[api.Pending] {
			pending = append(pending, task)
		}
		sort.Slice(pending, func(i, j int) bool { return pending[i].Name < pending[j].Name })
		for _, task := range pending {
			// As the preempting actions do before they place a task: the
			// plugins keep what they need of the task for the events.
			if err := ssn.PrePredicateFn(task); err != nil {
				continue
			}
			for tried := 0; tried < len(nodes); tried++ {
				node := ssn.Nodes[nodes[next%len(nodes)]]
				next++
				var victims []*api.TaskInfo
				for _, running := range node.Tasks {
					if running.Job == job.UID || running.Status != api.Running {
						continue
					}
					// The statement evicts the task its job holds.
					if owner := ssn.Jobs[running.Job]; owner != nil && owner.Tasks[running.UID] != nil {
						victims = append(victims, owner.Tasks[running.UID])
					}
				}
				sort.Slice(victims, func(i, j int) bool { return victims[i].Name < victims[j].Name })
				for _, victim := range victims {
					stmt.Evict(victim, "regr")
				}
				if err := stmt.Pipeline(task, node.Name, true); err == nil {
					break
				}
			}
		}
		stmt.Commit()
	}
}

// regrRunBound makes the pods that the last session bound run on their nodes,
// as the kubelet and the pod informer do, and returns their names. With the
// unschedulable job cache it tells the cache what the scheduler cache tells it
// when a pod is assigned (handleUnschedulableJobCachePodUpdate).
func regrRunBound(sc *cache.SchedulerCache, updater *regrStatusUpdater, jobCache *regrJobCache) []string {
	var ran []string
	for {
		select {
		case bind := <-sc.BindFlowChannel:
			task := bind.TaskInfo
			key := task.Namespace + "/" + task.Name
			updater.mu.Lock()
			old := updater.pods[key]
			updater.mu.Unlock()
			// The session wrote the node into the pod it shares with the
			// cache; the phase tells whether the pod runs already.
			if old == nil || old.Status.Phase == v1.PodRunning {
				continue
			}
			pending := old.DeepCopy()
			pending.Spec.NodeName = ""
			old = pending
			running := old.DeepCopy()
			running.Spec.NodeName = task.NodeName
			running.Status.Phase = v1.PodRunning
			sc.UpdatePod(old, running)
			updater.mu.Lock()
			updater.pods[key] = running
			updater.mu.Unlock()
			if jobCache != nil {
				jobCache.Invalidate(task.Job)
				jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Add}, nil, running)
			}
			ran = append(ran, task.Name)
		default:
			sort.Strings(ran)
			return ran
		}
	}
}

// TestP5RegrScenarios writes the scenarios themselves, to look one up.
func TestP5RegrScenarios(t *testing.T) {
	random := rand.New(rand.NewSource(int64(regrEnv("REGR_SEED", 1))))
	family := os.Getenv("REGR_FAMILY")
	out := regrOut(t)
	for i := 0; i < regrEnv("REGR_SKIP", 0)+regrEnv("REGR_N", 100); i++ {
		scenario := regrScenarioOf(random, family, i)
		random.Intn(1 << 20)
		if err := out.Encode(map[string]any{"scenario": i, "spec": scenario}); err != nil {
			t.Fatal(err)
		}
	}
}

var _ = json.Marshal
var _ = sets.New[string]
var _ = schedulingv1beta1.NodeGroupNameKey
var _ = util.BuildQueue
