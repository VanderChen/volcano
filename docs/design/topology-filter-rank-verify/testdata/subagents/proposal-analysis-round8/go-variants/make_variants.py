"""Round 8, proposal analyst: build a probe-only variant of the prototype's scope_repair.go.

Reads the round-8 prototype (read-only) and writes scope_repair.go next to this script plus an
overlay file for `go test -overlay`, so that nothing is written into the prototype worktree.

Variants (package variables, set by the probe):
  r8Rest="sorted"  SubJobs outside the promoted set are sorted by the key as well
  r8Dedupe         a retry whose order was already tried in this container is not started
  r8Pstop          the container ends when a promoted SubJob is blocked in a retry
  r8Precheck       containers that fail the counting condition are skipped without a retry
  r8PrecheckNodes  the counting condition also counts task slots node by node

Run:  uv run --no-project python make_variants.py <prototype worktree> <task folder>
"""
import json
import os
import sys

worktree, task = sys.argv[1], sys.argv[2]
here = os.path.dirname(os.path.abspath(__file__))
pkg = os.path.join(worktree, "pkg/scheduler/actions/allocate")
src = open(os.path.join(pkg, "scope_repair.go")).read()


def sub(old, new):
    global src
    assert src.count(old) == 1, old
    src = src.replace(old, new)


sub('''		if alloc.containerMayHostJob(job, jobWorksheet, candidate.hyperNode) {
			eligible = append(eligible, candidate)
		}''', '''		if alloc.containerMayHostJob(job, jobWorksheet, candidate.hyperNode) {
			if r8Precheck && !alloc.containerPassesCounting(job, jobWorksheet, candidate.hyperNode) {
				r8Stats.PrecheckSkipped++
				continue
			}
			eligible = append(eligible, candidate)
		}''')

sub('''		tried := sets.New[string](strings.Join(subJobNames(first), ","))
''', '''		tried := sets.New[string](strings.Join(subJobNames(first), ","))
		var r8Seen sets.Set[string]
		if ladder != nil && r8Dedupe {
			// The normal search tried the queue order.
			r8Seen = sets.New[string](strings.Join(subJobNames(ladder.queue), ","))
			key := strings.Join(subJobNames(ladder.effective(first)), ",")
			if r8Seen.Has(key) {
				r8Stats.DedupeStops++
				continue
			}
			r8Seen.Insert(key)
		}
''')

sub('''			if ladder != nil {
				if first = ladder.promote(blocked); first == nil {
					// Nothing new was blocked: this container is finished.
					break
				}
				continue
			}''', '''			if ladder != nil {
				if r8Pstop && ladder.anyPromoted(blocked) {
					r8Stats.PstopStops++
					break
				}
				if first = ladder.promote(blocked); first == nil {
					// Nothing new was blocked: this container is finished.
					break
				}
				if r8Seen != nil {
					key := strings.Join(subJobNames(ladder.effective(first)), ",")
					if r8Seen.Has(key) {
						r8Stats.DedupeStops++
						break
					}
					r8Seen.Insert(key)
				}
				continue
			}''')

sub('''	first := l.promoted.UnsortedList()
	sort.Slice(first, func(i, j int) bool {
		a, b := l.key[first[i]], l.key[first[j]]
		for n := range a {
			if a[n] != b[n] {
				return a[n] < b[n]
			}
		}
		return l.position[first[i]] < l.position[first[j]]
	})
	return first
}''', '''	less := func(x, y api.SubJobID) bool {
		a, b := l.key[x], l.key[y]
		for n := range a {
			if a[n] != b[n] {
				return a[n] < b[n]
			}
		}
		return l.position[x] < l.position[y]
	}
	first := l.promoted.UnsortedList()
	sort.Slice(first, func(i, j int) bool { return less(first[i], first[j]) })
	if r8Rest == "sorted" && l.rule != "sorted" {
		var rest []api.SubJobID
		for _, id := range l.queue {
			if !l.promoted.Has(id) {
				rest = append(rest, id)
			}
		}
		sort.Slice(rest, func(i, j int) bool { return less(rest[i], rest[j]) })
		first = append(first, rest...)
	}
	return first
}

// ---- round-8 analyst variants (probe only) ---------------------------------

var (
	r8Rest     string
	r8Dedupe   bool
	r8Pstop    bool
	r8Precheck bool
	// r8PrecheckNodes adds the per-node count to the pre-check.
	r8PrecheckNodes bool
	r8Stats         struct{ PrecheckSkipped, DedupeStops, PstopStops int }
)

// effective is the order a retry with `first` in front really uses.
func (l *repairLadder) effective(first []api.SubJobID) []api.SubJobID {
	return blockedFirst(l.queue, first)
}

func (l *repairLadder) anyPromoted(blocked []api.SubJobID) bool {
	for _, id := range blocked {
		if l.promoted.Has(id) {
			return true
		}
	}
	return false
}

// containerPassesCounting is a necessary condition for a strict gang, computed
// from resources only. false proves that the container holds no legal
// placement; true proves nothing.
//
// Domain totals: for every tier limit h used by the SubJobs, every resource
// and every threshold t, the SubJobs with limit <= h that request at least t
// number at most the sum over the top-most domains D of tier <= h inside the
// container of floor(usable idle of D / t).
//
// Per node (r8PrecheckNodes): the same count for the SubJobs whose tasks all
// have one request r, with the capacity of D measured in tasks of that
// request, node by node: sum over the usable nodes of D of floor(idle / r).
func (alloc *Action) containerPassesCounting(job *api.JobInfo, jobWorksheet *JobWorksheet, container *api.HyperNodeInfo) bool {
	if int(job.MinAvailable) < len(job.Tasks) {
		return true
	}
	ssn := alloc.session
	type unit struct {
		limit int
		need  *api.Resource
		task  *api.Resource // request of one task when all pending tasks of the SubJob are alike
		shape string
		size  int
	}
	var units []unit
	limits := sets.New[int]()
	worksheet := jobWorksheet.Clone()
	for !worksheet.subJobs.Empty() {
		subJob := worksheet.subJobs.Pop().(*api.SubJobInfo)
		u := unit{limit: container.Tier(), need: api.EmptyResource()}
		if hard, tier := subJob.IsHardTopologyMode(); hard && tier < u.limit {
			u.limit = tier
		}
		if tasks := worksheet.subJobWorksheets[subJob.UID]; tasks != nil && tasks.tasks != nil {
			queue := tasks.tasks.Clone()
			for !queue.Empty() {
				task := queue.Pop().(*api.TaskInfo)
				u.need.Add(task.Resreq)
				u.size++
				switch {
				case u.size == 1:
					u.task, u.shape = task.Resreq, task.Resreq.String()
				case u.shape != task.Resreq.String():
					u.task = nil
				}
			}
		}
		units = append(units, u)
		limits.Insert(u.limit)
	}
	value := func(r *api.Resource, name string) float64 {
		switch name {
		case "cpu":
			return r.MilliCPU
		case "memory":
			return r.Memory
		}
		return r.ScalarResources[v1.ResourceName(name)]
	}
	names := sets.New[string]("cpu", "memory")
	for _, u := range units {
		for name := range u.need.ScalarResources {
			names.Insert(string(name))
		}
	}
	free := func(node *api.NodeInfo) *api.Resource {
		idle := node.FutureIdle()
		idle.MilliCPU = max(idle.MilliCPU, 0)
		idle.Memory = max(idle.Memory, 0)
		for scalar, quantity := range idle.ScalarResources {
			idle.ScalarResources[scalar] = max(quantity, 0)
		}
		return idle
	}
	// top-most domains of tier <= h inside the container
	inside := ssn.RealNodesSet[container.Name]
	tops := map[int][]string{}
	top := func(h int) []string {
		if domains, found := tops[h]; found {
			return domains
		}
		var domains []string
		if h >= container.Tier() {
			domains = []string{container.Name}
		} else {
			var all []string
			for name, hn := range ssn.HyperNodes {
				nodes := ssn.RealNodesSet[name]
				if hn.Tier() <= h && nodes.Len() > 0 && inside.IsSuperset(nodes) {
					all = append(all, name)
				}
			}
			for _, a := range all {
				keep := true
				na := ssn.RealNodesSet[a]
				for _, b := range all {
					nb := ssn.RealNodesSet[b]
					if a == b || !nb.IsSuperset(na) {
						continue
					}
					if nb.Len() > na.Len() || b < a {
						keep = false
						break
					}
				}
				if keep {
					domains = append(domains, a)
				}
			}
		}
		tops[h] = domains
		return domains
	}
	for _, h := range sets.List(limits) {
		var idle []*api.Resource
		for _, name := range top(h) {
			have := api.EmptyResource()
			for _, node := range alloc.nodesInScope(ssn.RealNodesList[name]) {
				have.Add(free(node))
			}
			idle = append(idle, have)
		}
		for name := range names {
			thresholds := sets.New[float64]()
			for _, u := range units {
				if u.limit <= h && value(u.need, name) > 0 {
					thresholds.Insert(value(u.need, name))
				}
			}
			for t := range thresholds {
				need, room := 0, 0.0
				for _, u := range units {
					if u.limit <= h && value(u.need, name) >= t {
						need++
					}
				}
				for _, have := range idle {
					room += math.Floor(value(have, name)/t + 1e-9)
				}
				if float64(need) > room {
					return false
				}
			}
		}
	}
	if !r8PrecheckNodes {
		return true
	}
	shapes := map[string][]unit{}
	for _, u := range units {
		if u.task != nil && u.size > 0 {
			shapes[u.shape] = append(shapes[u.shape], u)
		}
	}
	for _, group := range shapes {
		one := group[0].task
		fits := func(node *api.NodeInfo) float64 {
			idle, n := free(node), math.Inf(1)
			for name := range names {
				if request := value(one, name); request > 0 {
					n = math.Min(n, math.Floor(value(idle, name)/request+1e-9))
				}
			}
			return n
		}
		groupLimits := sets.New[int]()
		for _, u := range group {
			groupLimits.Insert(u.limit)
		}
		for _, h := range sets.List(groupLimits) {
			var room []float64 // per top-most domain: tasks of this request it can still take
			unbounded := false
			for _, name := range top(h) {
				total := 0.0
				for _, node := range alloc.nodesInScope(ssn.RealNodesList[name]) {
					total += fits(node)
				}
				unbounded = unbounded || math.IsInf(total, 1)
				room = append(room, total)
			}
			if unbounded {
				continue // the tasks request nothing
			}
			sizes := sets.New[int]()
			for _, u := range group {
				if u.limit <= h {
					sizes.Insert(u.size)
				}
			}
			for t := range sizes {
				need, have := 0, 0.0
				for _, u := range group {
					if u.limit <= h && u.size >= t {
						need++
					}
				}
				for _, tasks := range room {
					have += math.Floor(tasks / float64(t))
				}
				if float64(need) > have {
					return false
				}
			}
		}
	}
	return true
}''')

sub('''	"k8s.io/apimachinery/pkg/util/sets"
''', '''	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
''')

out = os.path.join(here, "scope_repair.go")
open(out, "w").write(src)

replace = {os.path.join(pkg, "scope_repair.go"): out}
for name in ("common", "history", "prototype", "prototype2", "prototype2-ext", "termination"):
    folder = os.path.join(task, "probes", name)
    for f in sorted(os.listdir(folder)):
        if f.endswith("_test.go"):
            replace[os.path.join(pkg, f)] = os.path.join(folder, f)
replace[os.path.join(pkg, "zz_probe_r8_analyst_test.go")] = os.path.join(here, "zz_probe_r8_analyst_test.go")
json.dump({"Replace": replace}, open(os.path.join(here, "overlay.json"), "w"), indent=1)
print("wrote", out, "and overlay.json with", len(replace), "entries")
