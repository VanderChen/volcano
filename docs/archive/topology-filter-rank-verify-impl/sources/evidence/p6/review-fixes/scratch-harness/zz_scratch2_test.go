package allocate

import (
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
)

func metav1Now() metav1.Time { return metav1.Now() }

func scratchRandom(r *rand.Rand) scratchScenario {
	s := scratchScenario{used: map[string]int{}, tainted: map[string]bool{}}
	zones := 1 + r.Intn(4)
	for z := 0; z < zones; z++ {
		s.racksInZone = append(s.racksInZone, 1+r.Intn(3))
	}
	s.nodesPerRack = 1 + r.Intn(3)
	fill := r.Intn(3)
	for z, racks := range s.racksInZone {
		for rk := 0; rk < racks; rk++ {
			if r.Intn(8) == 0 {
				s.tainted[rackTreeRack(z, rk)] = true
			}
			for n := 0; n < s.nodesPerRack; n++ {
				switch fill {
				case 0:
					s.used[rackTreeNode(z, rk, n)] = r.Intn(9)
				case 1:
					s.used[rackTreeNode(z, rk, n)] = []int{0, 0, 2, 4, 6, 8}[r.Intn(6)]
				default:
					s.used[rackTreeNode(z, rk, n)] = []int{0, 4}[r.Intn(2)]
				}
			}
		}
	}
	// SCRATCH_TERM=sixth: about one node in six hosts a pod that is terminating,
	// which holds part of what is in use there or CPUs that were free.
	if os.Getenv("SCRATCH_TERM") == "sixth" {
		s.releasing = map[string]int{}
		for z, racks := range s.racksInZone {
			for rk := 0; rk < racks; rk++ {
				for n := 0; n < s.nodesPerRack; n++ {
					if r.Intn(6) != 0 {
						continue
					}
					node := rackTreeNode(z, rk, n)
					free := 8 - s.used[node]
					cpu := []int{2, 4, 6}[r.Intn(3)]
					if r.Intn(2) == 0 && s.used[node] >= cpu {
						// The pod that is terminating is one of those in use.
						s.used[node] -= cpu
					} else if cpu > free {
						cpu = free
					}
					if cpu > 0 {
						s.releasing[node] = cpu
					}
				}
			}
		}
	}
	s.subGroups = 1 + r.Intn(4)
	s.tasks = 1 + r.Intn(3)
	for g := 0; g < s.subGroups; g++ {
		s.taskCPU = append(s.taskCPU, []int{1, 2, 4}[r.Intn(3)])
	}
	s.jobTier = []int{0, 1, 2, 2, 2}[r.Intn(5)]
	s.groupTier = []int{0, 1, 1, 1, 2}[r.Intn(5)]
	s.extra = []int{0, 0, 0, 1, 2}[r.Intn(5)]
	total := s.subGroups*s.tasks + s.extra
	s.minMember = total
	if r.Intn(4) == 0 {
		// elastic
		need := 1 + r.Intn(s.subGroups)
		s.minSubGroups = need
		s.minMember = need * s.tasks
	}
	s.minRes = r.Intn(2) == 0
	if os.Getenv("SCRATCH_TERM") == "" && r.Intn(6) == 0 {
		z := r.Intn(zones)
		s.terminating = rackTreeNode(z, r.Intn(s.racksInZone[z]), r.Intn(s.nodesPerRack))
	}
	return s
}

type scratchResult struct {
	placed    int
	pipelined int
	describe  string
	zones     []string
	groupsOK  bool
	counts    searchCallbackCounts
	status    string
	// class is "bound": the job is ready and has a bound task; "waiting": it
	// is not ready and holds tasks that are allocated or pipelined; or
	// "unplaced".
	class string
	bound int
}

func scratchRun(t *testing.T, s scratchScenario, keys ...string) scratchResult {
	callbacks := &searchCallbacks{}
	fixture := s.build()
	ssn, closeFn := fixture.run(callbacks, keys...)
	defer closeFn()
	return scratchCollect(ssn, fixture.tree, callbacks)
}

func scratchCollect(ssn *framework.Session, tree *rackTree, callbacks *searchCallbacks) scratchResult {
	job := ssn.Jobs[searchTestJobID()]
	res := scratchResult{describe: describeSearchResult(ssn), counts: callbacks.counts(), groupsOK: true}
	zones := sets.New[string]()
	racksOfGroup := map[api.SubJobID]sets.Set[string]{}
	var st []string
	for _, task := range job.Tasks {
		st = append(st, task.Name+":"+task.Status.String()+"@"+task.NodeName)
		if task.Status == api.Pipelined {
			res.pipelined++
		}
		if task.Status != api.Allocated && task.Status != api.Binding && task.Status != api.Pipelined {
			continue
		}
		if task.Status != api.Pipelined {
			res.placed++
		}
		zones.Insert(tree.zoneOfNode(task.NodeName))
		sj := job.TaskToSubJob[task.UID]
		if racksOfGroup[sj] == nil {
			racksOfGroup[sj] = sets.New[string]()
		}
		racksOfGroup[sj].Insert(tree.rackOfNode[task.NodeName])
	}
	held := 0
	for _, task := range job.Tasks {
		switch task.Status {
		case api.Binding:
			res.bound++
		case api.Allocated, api.Pipelined:
			held++
		}
	}
	switch {
	case ssn.JobReady(job) && res.bound > 0:
		res.class = "bound"
	case !ssn.JobReady(job) && held > 0:
		res.class = "waiting"
	case res.bound == 0 && held == 0:
		res.class = "unplaced"
	default:
		res.class = fmt.Sprintf("other(ready=%t,bound=%d,held=%d)", ssn.JobReady(job), res.bound, held)
	}
	sort.Strings(st)
	res.status = strings.Join(st, " ")
	res.zones = sets.List(zones)
	for sj, racks := range racksOfGroup {
		if sj != job.DefaultSubJobID() && racks.Len() > 1 {
			res.groupsOK = false
		}
	}
	return res
}

func TestScratchRandom(t *testing.T) {
	n := 300
	if v := os.Getenv("SCRATCH_N"); v != "" {
		n, _ = strconv.Atoi(v)
	}
	seed := int64(1)
	if v := os.Getenv("SCRATCH_SEED"); v != "" {
		seed, _ = strconv.ParseInt(v, 10, 64)
	}
	r := rand.New(rand.NewSource(seed))
	stats := map[string]int{}
	for i := 0; i < n; i++ {
		s := scratchRandom(r)
		for _, fitBound := range []bool{false, true} {
			base := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}
			if fitBound {
				base = append(base, conf.EnableHyperNodeFitBoundKey)
			}
			off := scratchRun(t, s, base...)
			on := scratchRun(t, s, append(base, conf.EnableSubGroupJobRankVerifyKey)...)
			key := fmt.Sprintf("fitBound=%t", fitBound)
			stats[key+" total"]++
			stats[key+" class off -> on: "+off.class+" -> "+on.class]++
			if off.class != on.class {
				t.Logf("case %d %s: %s -> %s\n%s\noff: %s\non: %s", i, key, off.class, on.class, s, off.status, on.status)
			}
			if off.class == "bound" && on.class == "bound" && off.bound != on.bound {
				if on.bound > off.bound {
					stats[key+" both bound: more tasks bound with the rank"]++
				} else {
					stats[key+" both bound: fewer tasks bound with the rank"]++
				}
			}
			if len(s.releasing) > 0 || s.terminating != "" {
				stats[key+" scenarios with a terminating pod"]++
			}
			offPlaced, onPlaced := off.placed+off.pipelined, on.placed+on.pipelined
			switch {
			case offPlaced == 0 && onPlaced == 0:
				stats[key+" both-unplaced"]++
				if off.describe != on.describe {
					stats[key+" UNPLACED-REPORT-DIFF"]++
					t.Errorf("case %d %s: unplaced report differs\n%s\noff:\n%s\non:\n%s", i, key, s, off.describe, on.describe)
				}
			case offPlaced > 0 && onPlaced == 0:
				stats[key+" LOST"]++
				t.Errorf("case %d %s: LOST schedulability\n%s\noff: %s\non: %s", i, key, s, off.status, on.status)
			case offPlaced == 0 && onPlaced > 0:
				stats[key+" GAINED"]++
				t.Logf("case %d %s: gained\n%s\noff: %s\non: %s", i, key, s, off.status, on.status)
			default:
				stats[key+" both-placed"]++
				if off.status != on.status {
					stats[key+" placement-differs"]++
				}
				if offPlaced != onPlaced {
					stats[key+" placed-count-differs"]++
					t.Logf("case %d %s: placed count differs (elastic=%t)\n%s\noff: %s\non: %s", i, key, s.minSubGroups != 0, s, off.status, on.status)
					if s.minSubGroups == 0 {
						t.Errorf("case %d %s: strict job placed count differs\n%s\noff: %s\non: %s", i, key, s, off.status, on.status)
					}
				}
				if (off.placed > 0) != (on.placed > 0) {
					stats[key+" ready-vs-waiting-differs"]++
					t.Logf("case %d %s: ready vs waiting differs\n%s\noff: %s\non: %s", i, key, s, off.status, on.status)
				}
				if on.counts.taskAttempts > off.counts.taskAttempts {
					stats[key+" more-attempts"]++
				}
			}
			if (s.groupTier == 1 && !on.groupsOK) || (s.jobTier == 2 && len(on.zones) > 1) {
				t.Errorf("case %d %s: constraint violated\n%s\non: %s", i, key, s, on.status)
			}
		}
	}
	var keys []string
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%-70s %d", k, stats[k])
	}
}
