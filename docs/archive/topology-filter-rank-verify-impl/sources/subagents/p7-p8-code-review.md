<!-- 子代理 p7-code-review（code-review 类型，agent d88b389d）的报告，由协调者从它的回复逐字抄入（它的角色不允许写文件）。评审对象：tag review/015-p7a（170b5e2e1）、review/015-p7b（ca0e75496）、review/015-p8（55dd8f42c），基于 review/015-p4-old（f26ba02e9），rebase 之前。 -->

**P7a: 0 must-fix, 1 should-fix. P7b: 0 must-fix, 4 should-fix. P8: 0 must-fix, 2 should-fix.** One nit (P7b/P8).

**The report file was not written.** My configuration forbids writing results to files, so `issues/features/015-topology-filter-rank-verify-impl-IP/subagents/p7-p8-code-review.md` does not exist. The full report follows and can be saved verbatim from its first line.

Should-fix titles:
1. P7b: a job node filter that answers in another order is ignored, which turns a required rule off.
2. P7b: the usable region recomputes peer occupancy for every candidate HyperNode (allocate ×12 at 320 racks and 200 selected PodGroups).
3. P7b: trial nodes under queue filter plus job filter are untested; mutants that drop either filter survive.
4. P7b: `<cluster-top-hypernode>` is written to the PodGroup annotation for the "zones without a common HyperNode" scenarios.
5. P8: with the option on and fit bound off, the unschedulable job cache misses a wake-up.
6. P8: total-resource check, fit bound, ranked scores, nomination and placement record under the option are untested.
7. P7a: the partial-node score is tested only on unused nodes, and the live total-resource check has no direct test.

---

```markdown
<!-- 子代理 p7-code-review 的报告，逐字保存。 -->
# P7a / P7b / P8 code review: `f26ba02e9..55dd8f42c`

Reviewed at the tags `review/015-p4-old`, `-p7a` (`170b5e2e1`), `-p7b` (`ca0e75496`), `-p8` (`55dd8f42c`). File:line references are at the tag of the issue's phase. "(run)" means I executed it; "(static)" means read only.

## Verdict

| Phase | must-fix | should-fix |
|---|---|---|
| P7a | 0 | 1 (issue 7) |
| P7b | 0 | 4 (issues 1–4) |
| P8 | 0 | 2 (issues 5, 6) |

Off-behaviour: no difference from the base tag found (7,500 random sessions on four trees, plus each tip passing the previous tag's tests unchanged).

## Issues

### 1. A job node filter that answers in another order is ignored, which turns a required rule off
**Phase** P7b. **File** `pkg/scheduler/framework/session_plugins.go:995-999`. **Severity** should-fix (decide before the extension point is released).

**Problem** `JobNodeFilterFn` drops any answer that is not the input with nodes left out *in the same order*, logs an error, and continues with all nodes. The order of `ssn.RealNodesList[...]` comes from a set iteration and changes every session. A provider that builds its answer from a set or sorts it therefore breaks the contract in most sessions, and its rule is silently not applied. `group-topology-affinity` cannot trigger this: it returns a subsequence or nil.

**Evidence** (run, at `55dd8f42c`; the framework code is unchanged since `51ca0ddb7`) One rack of four 8-CPU nodes; only the node the job is kept off has room. A provider returns the right nodes, sorted by name.

| Provider answer | Task on the excluded node |
|---|---|
| input order | 0 of 30 sessions |
| sorted by name | 13 of 30 sessions |

```go
type zzSortedRule struct{ excluded sets.Set[string]; sorted bool }
func (r *zzSortedRule) Name() string { return "zz-sorted-rule" }
func (r *zzSortedRule) OnSessionOpen(ssn *framework.Session) {
	ssn.AddJobNodeFilterFn(r.Name(), func(job *api.JobInfo, nodes []*api.NodeInfo) ([]*api.NodeInfo, string) {
		usable := make([]*api.NodeInfo, 0, len(nodes))
		for _, node := range nodes {
			if !r.excluded.Has(node.Name) { usable = append(usable, node) }
		}
		if r.sorted { sort.Slice(usable, func(i, j int) bool { return usable[i].Name < usable[j].Name }) }
		return usable, "rule"
	})
}
func (r *zzSortedRule) OnSessionClose(*framework.Session) {}

// per session:
tree := newRackTree([]int{1}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
podGroup, pods := searchTestRackJob(1, api.BuildResourceList("4", "1Gi"))
pods = append(pods, searchTestOccupants(0, 0, []int{8, 8, 8, 0})...)
excluded := rackTreeNode(0, 0, 3)
tiers := searchTestTiers()
tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: "zz-sorted-rule", EnabledHyperNodeGradient: ptr.To(true)})
fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods, tiers: tiers,
	plugins: map[string]framework.PluginBuilder{"zz-sorted-rule": func(framework.Arguments) framework.Plugin {
		return &zzSortedRule{excluded: sets.New(excluded), sorted: sorted} }}}
ssn, closeSession := fixture.run(&searchCallbacks{})   // count placedNodes(job) == excluded
```

**Suggested fix** Do not fail open. Keep the input nodes that the provider returned, in input order (set intersection), and log the error. That never adds a node and never uses one the provider left out. Alternatively treat the answer as "no node usable" with the plugin named as the reason.

### 2. The usable region recomputes peer occupancy for every candidate HyperNode
**Phase** P7b. **File** `pkg/scheduler/plugins/group-topology-affinity/group_topology_affinity.go:357-361` (`usableNodes` → `constraintsFor`, `constraints.go:119-136`); asked per HyperNode from `pkg/scheduler/actions/allocate/node_view.go:98-112` and `:195-221`. **Severity** should-fix.

**Problem** `withoutExcludedHyperNodes` asks the filter once per candidate HyperNode. Each call rebuilds the constraints, which walks the placed tasks of every PodGroup the terms select. Cost per search is (candidate HyperNodes) × (tasks of selected PodGroups). Filtering by name computes the constraints once per gradient call, so with `hyperNodeRankVerifyEnable` the usable region gives back much of what the ranked search saves.

**Evidence** (run, at `55dd8f42c`, `hyperNodeQueueNodeFilterEnable` off) 4 zones × 80 racks × 4 nodes; 20 pending jobs of 8 tasks, hard tier 1, with the required zone term; N running PodGroups of 4 pods that the term selects, all in zone 0. Time of one `Execute`, best of 3, 160 tasks placed in every cell.

| Selected PodGroups | rank-verify, by name | rank-verify, usable region | try-all, by name | try-all, usable region |
|---|---|---|---|---|
| 0 | 85 ms | 85 ms | 8.66 s | 8.54 s |
| 50 | 102 ms | 390 ms | 8.94 s | 9.43 s |
| 200 | 94 ms | 1,141 ms | 10.98 s | 10.06 s |

```go
shape := searchBenchShape{zones: 4, racksPerZone: 80, nodesPerRack: 4}
fixture := newSearchBenchFixture(t, shape, searchBenchWorkload{jobs: 20, tasks: 8, antiAffinity: true, usableRegion: usableRegion})
for p := 0; p < peers; p++ {
	name := fmt.Sprintf("peer-%d", p)
	podGroup := util.BuildPodGroup(name, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
	podGroup.Labels = map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
	fixture.cache.AddPodGroupV1beta1(podGroup)
	for i := 0; i < 4; i++ {
		node := rackTreeNode(0, (p*4+i)%shape.racksPerZone, i)
		fixture.cache.AddPod(util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-%d", name, i), node, v1.PodRunning,
			api.BuildResourceList("100m", "100Mi"), name, nil, nil))
	}
}
ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(keys...)) // tie-break [+ rank-verify]
start := time.Now(); New().Execute(ssn); elapsed := time.Since(start)
```

**Suggested fix** Evaluate the rule once per search. The contract of `JobNodeFilterFn` already says a node's answer must not depend on the other nodes passed with it, so the view can ask each provider once for the nodes of the search root and narrow each HyperNode by membership. Alternatively the plugin can keep the constraints for the duration of a search.

### 3. Trial nodes under queue filter plus job filter are untested; other survivors and design-required cases
**Phase** P7b (same code path in P8). **File** `pkg/scheduler/actions/allocate/node_view.go:157-186` at P7b, `:141-176` at P8. **Severity** should-fix.

**Problem** No test has a queue node filter and a job node filter narrowing the same HyperNode. Two mutants on that branch survive the whole allocate suite; either would place pods where a required term forbids or where the queue may not go.

**Evidence** (run)

| Mutant | Change | Result |
|---|---|---|
| b11 (P7b) / c5 (P8) | `kept, _ := v.askJobNodeFilters(inQueue)` → `kept := inQueue` | survives |
| b12 (P7b) | `if len(inQueue) == len(nodes) {` → `if true {` (queue filter dropped once a job filter is enabled) | survives |

With c5 applied at `55dd8f42c`, my random probe finds pods in an occupied or domain-less location in 13 of 1,400 sessions; unmutated code gives 0 of 5,600.

Further non-equivalent survivors at P7b:

| Mutant | Change | What is unpinned |
|---|---|---|
| b20 | no `withoutExcludedHyperNodes` in `allocateForSubJob` (`allocate.go:775`) | "not tried" at SubJob level, where the HB scenarios need it |
| b24 | `delete(d.jobPlacements, job)` removed (`recorder.go:57`) | a stale narrower placement after a later decision |
| b28 | `finalByTier = stats.NodeFilter.FinalByTier` removed (`unschedule_info.go:237`) | the summary when every candidate is excluded |
| b30 | reasons not sorted (`unschedule_info.go:340`) | text stability with two reasons in one tier |
| b15 | stats built when no plugin offers gradients count nothing (`node_view.go:243-250`) | that summary |
| b9, g9 | filter answer not kept / filter registered without a job that has a term | "asked once in a search" |

Cases the design's §11.1 lists that have no repository test:
- Two mutually anti-affine pending jobs in both orders. My run: both jobs are placed in both orders with the argument on; without it the 4-task job is never placed.
- Empty usable region, or region disjoint from the container, reported with its reason. The two control rows assert only the count.

**Suggested fix** Add rows to `TestAllocateWithJobNodeFilter` with a queue node filter over the same rack, in both directions: the queue keeps a node the job is kept off, and the reverse. Add a row where every rack is excluded, asserting the summary. Add the two-jobs scenario.

### 4. `<cluster-top-hypernode>` is written to the PodGroup annotation
**Phase** P7b. **File** `pkg/scheduler/actions/allocate/allocate.go:660-664`, written out by `pkg/scheduler/framework/job_updater.go:107-133`. **Severity** should-fix (brief item 5 not delivered; needs a decision).

**Problem** A job placed across top-level zones is recorded at the lowest common ancestor of its tasks, which is the session's virtual root. With the usable region this is the normal result of two of the eight HB acceptance scenarios, not a corner case. Design §9 and the brief say the internal name must not reach the annotation.

**Evidence** (run, `antiAffinityScenario{tasks: 4, withoutRegion: true}`)

| usable region | placed | `job.AllocatedHyperNode` | annotation `volcano.sh/job-allocated-hypernode` after close |
|---|---|---|---|
| off | 0 | `""` | absent |
| on | 4 | `<cluster-top-hypernode>` | `<cluster-top-hypernode>` |

The base tag already records the virtual root for a job placed across top-level HyperNodes (seen in a random session with a soft-topology job on a node outside every HyperNode), so a fix in `syncAllocatedHyperNodeAnnotation` also changes argument-off output, as the implementer says.

**Suggested fix** Decide. The smallest change is to write no annotation when the placement is `framework.ClusterTopHyperNode`; the next session derives the placement from the tasks anyway.

### 5. With `hyperNodeQueueNodeFilterEnable` on and fit bound off, the unschedulable job cache misses a wake-up
**Phase** P8. **File** `pkg/scheduler/actions/allocate/fit_bound.go:121-123` (`noteLeftOutByMinResource` only records with `fitBound`), with `allocate.go:1600-1608`. **Severity** should-fix.

**Problem** Without the option, a rack whose free resources sit on nodes the queue cannot use passes the total-resource check, is tried, and leaves a resource-fit rejection keyed by the queue's nodes in it. With the option the check removes the rack and nothing is recorded. If another rack leaves a record, the job is cached under keys that miss the removed rack's nodes, and a release there does not wake it. The implementer's "no mark, matching today" holds for a HyperNode the queue cannot use at all, not for a partly usable one.

**Evidence** (run, real `unschedulable.JobCache`) Two racks of four 8-CPU nodes; the queue is limited by `nodegroup` to node 0 of rack 0 and all of rack 1. Rack 0 node 0 has 3 CPUs free, rack 1 has 3 free per node. Job: 2 × 4 CPUs, hard tier 1. After the session the pod on rack 0 node 0 is deleted, leaving room for both tasks there.

| Arguments | Hint keys recorded | Still cached after the delete | Tasks a search would place |
|---|---|---|---|
| none | rack-0 node 0 and rack-1 nodes | no (woken) | 2 |
| queueNodeFilter | rack-1 nodes only | **yes (skipped)** | 2 |
| queueNodeFilter + fitBound | none (coarse) | no (woken) | 2 |

The skip is bounded by `DefaultMaxSkipDuration` (5 minutes, read not run).

```go
build := func(rack0Node0Used int, jobCache *unschedulable.JobCache) (searchFixture, *v1.Pod) {
	tree := newRackTree([]int{2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
	for _, node := range tree.nodes { tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: "team"}, node.Name) }
	tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: "other"}, rackTreeNodes(0, 1, 2, 3)...)
	podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
	occupants := searchTestOccupants(0, 0, []int{rack0Node0Used, 0, 0, 0})
	pods = append(append(pods, occupants...), searchTestOccupants(0, 1, []int{5, 5, 5, 5})...)
	queue := util.BuildQueue(searchTestQueue, 1, nil)
	queue.Spec.Affinity = &schedulingv1beta1.Affinity{NodeGroupAffinity: &schedulingv1beta1.NodeGroupAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: []string{"team"}}}
	tiers := searchTestTiers()
	tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
	fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods, queue: queue,
		tiers: tiers, plugins: map[string]framework.PluginBuilder{nodegroup.PluginName: nodegroup.New}}
	if jobCache != nil { fixture.sessionOptions = []framework.SessionOption{framework.WithUnschedulableJobCache(jobCache)} }
	var occupant *v1.Pod
	if len(occupants) > 0 { occupant = occupants[0] }
	return fixture, occupant
}
// feature gate UnschedulableJobCache on; for each key set:
jobCache := unschedulable.NewJobCache(unschedulable.DefaultMaxSkipDuration)
fixture, occupant := build(5, jobCache)
ssn, closeSession := fixture.run(&searchCallbacks{}, keys...); job := ssn.Jobs[searchTestJobID()]; closeSession()
jobCache.OnEvent(k8sframework.ClusterEvent{Resource: k8sframework.Pod, ActionType: k8sframework.Delete}, occupant, nil)
stillCached := len(jobCache.CachedRejections(job)) > 0
after, _ := build(0, nil) // run with the same keys: places 2
```

**Suggested fix** When the option is on, record the key-less resource rejection for candidates the total-resource check removed even without `fitBound`, or mark the job uncacheable when the check removed a candidate whose rank nodes are fewer than its nodes. Add the three rows above as a test.

### 6. Most effects of `hyperNodeQueueNodeFilterEnable` are untested
**Phase** P8. **File** `pkg/scheduler/actions/allocate/queue_node_filter_test.go`. **Severity** should-fix.

**Problem** The tests pin "not tried", the summary, and the score in the try-all search. Each mutant below replaces `rankNodes(...)` by `usableOf(...).nodes` (the option is ignored at that place) or as noted, and survives the allocate suite.

| Mutant | Place | Documented effect left unpinned |
|---|---|---|
| c14 | `allocate.go:1606` | total-resource check counts only the queue's nodes |
| c13 | `fit_bound.go:89` | fit bound counts only the queue's nodes |
| c16, c17 | `rank_verify.go:113`, `:178` | ranked search scores by the queue's nodes |
| c12 | `allocate.go:1079` | nominated nodes must be nodes the queue can use |
| c18 | `node_view.go:219-222`, `partlyUsable` false without a job filter | placement recorded where the pods are |
| c5, c6 | `node_view.go:165-168` | both filters on one HyperNode; the reason `queueNodeFilter and <reason>` |

**Suggested fix** Rows in `TestAllocateQueueNodeFilterInRanking`: a rack whose free CPUs are on other-group nodes (attempts 0 with the option); the same with `fitBound`; the score row with `rankVerify`; a nominated HyperNode with a nominated node of the other group; a zone-level job whose pods land in one rack, asserting `AllocatedHyperNode`.

### 7. The partial-node score is tested only on unused nodes; the live total-resource check has no direct test
**Phase** P7a. **File** `pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go:423-434`, test row at `network_topology_aware_test.go:3098`; `pkg/scheduler/actions/allocate/allocate.go:1643-1655`, `placement_test.go:99`. **Severity** should-fix.

**Problem**
- The new `TestHyperNodeOrderFn` row and the two allocate score tests leave nodes that have nothing in use. All three mutants below survive the plugin's tests, and survive the allocate tests at `55dd8f42c` as well.
- `TestFilterGradientsByMinResourceTierStats` exercises `FilterGradientsByMinResource` / `hyperNodeSatisfiesMinResource`, which production no longer calls. The copy production uses, `nodesSatisfyMinResource`, is only covered end to end.

**Evidence** (run)

| Mutant | Change | Result |
|---|---|---|
| a15 / n2 | `status.used.Add(node.Used).Add(node.Pipelined)` → `status.used.Add(node.Pipelined)` | survives |
| a14 / n1 | … → `status.used.Add(node.Used)` | survives |
| a16 / n3 | `status.allocatable.Add(node.Allocatable)` → `node.Idle` | survives |
| a6 | `nodesSatisfyMinResource`: `len(nodes) == 0` returns false | survives; my differential catches it in 290 of 2,500 sessions |
| a8 | `nodesSatisfyMinResource`: idle term dropped | survives; my differential catches it in 6 of 2,500 sessions |

**Suggested fix** A `TestHyperNodeOrderFn` row whose remaining nodes carry running and pipelined tasks. A table test of `nodeView.filterGradientsByMinResource` covering a HyperNode without nodes, idle only, and releasing only; or point the existing test at it.

### 8. A HyperNode can be listed as "partly excluded" and under `minResource` in the same tier
**Phase** P7b / P8. **File** `pkg/scheduler/api/unschedule_info.go:338-347`; `docs/design/group-topology-affinity.md:605`, `docs/user-guide/how_to_configure_scheduler.md:248`. **Severity** nit.

**Problem** The docs say partly excluded HyperNodes "are available". When the total-resource check then removes one, it is counted twice in the list and is not available.

**Evidence** (run) `tier-4 0/1 (1 partly excluded by queueNodeFilter, 1 minResource)`; `tier-1 1/6 (2 excluded by queueNodeFilter and podGroupAntiAffinity, 2 partly excluded by queueNodeFilter, 3 minResource)`.

**Suggested fix** Count "partly excluded" among the survivors of the resource check, or say in both documents that such a HyperNode can also be listed under `minResource`.

## Answers to the checklist where no issue was raised

| # | Result |
|---|---|
| 1 Off-behaviour | (run) Identical traces on base, P7a, P7b (argument off), P8 (options off). (static) No metric or log statement is on an off path. One caveat: at P8 a trial reads the session's slice instead of the queue filter's returned slice when both have the same length; this is the same content for any filter that keeps its documented contract, as `nodegroup` does. |
| 2 Node view | (static) Every reader in the allocate package goes through the view; the only remaining direct read is the dead `hyperNodeSatisfiesMinResource`. A view is created at every pop, and `nodeViewFor` also replaces it when the job or session differs, so either mechanism alone suffices (mutants a4/b27/c19 and a3 are a redundant pair). (run) A job searched twice with a selected PodGroup placed in between gets fresh answers. Allocations per op are equal on base, P7a and P8 within 0.01% on the racks=64 rows. |
| 3 Usable region | (static) On a tree without overlapping membership, every by-name candidate keeps all its nodes and every added candidate has a tier above some term's tier, so it lies in a later layer. (run) `TestUsableRegionKeepsCandidatesByNameFirst` (6 rows, plugin only); in 1,541 random sessions with one pending job, the placements without the argument are a subset of those with it. The irregular-tree fallback is safe (by name); the tier check at `group_topology_affinity.go:342` is implied by the overlap check for every HyperNode that holds nodes (mutants g5/g6 survive for that reason). |
| 5 Nomination | (static) Nominated node checked against `verifyNodes`; fast path against `rankNodes` plus the by-name check. The 8 stricter cases are asserted exactly, a case where the fast path accepts and the gradients reject is fatal, and the off arm computes the old reference. (run) 0 placements in an excluded domain in random sessions with nominations. |
| 6 Cache, P7b | (static) The mark is sufficient; it is broader than necessary, since every job with a term and any excluded node is searched every session. (run) mutant b10 killed. |
| 9 P8 placement change | (run) With PodGroup `minResources` above what the pods request, a job placed without the option can be left unplaced with it (total over the queue's nodes < `minResources`): 42 of 1,874 random sessions with a queue filter; 5 once `minResources` is unset, all multi-job, the two inspected are a different rack chosen by score. The user guide says only that the chosen HyperNode can change. |
| 10 Interactions | (run) Ranked search against try-all with the tie-break, 1,200 sessions each: placements differ in 1 (plain), 1 (usable region), 0 (queue filter), 0 (both); the one is the same seed with and without the usable region. Forced-on at P8 with all four options: 57 packages pass; allocate fails 18 top-level tests, the implementer's count. |
| 11 Changed expectations | (run) Each tip passes the previous tag's test files unchanged in six packages, so no existing expectation had to change for off behaviour. `TestParseArgs` gained the key in the "every option" row. |
| 12 Docs and commit messages | (static) Consistent with the code apart from issue 8 and row 9. |

## What I ran

All in my own detached worktrees under `.015-p7-review-scratch/`, which is removed; `git worktree list` no longer shows it. Probe files, mutation lists and intermediate outputs existed only there.

**Random probe** (one file, same on all trees). Generator:
- Tree: 1–3 zones of 1–3 racks of 1–3 8-CPU nodes; optional region tier, rack with a non-existent member, nodes outside every HyperNode.
- Load: running and releasing occupants.
- Queues: 1–2, with an optional probe queue node filter by node or by rack.
- Jobs: 1–3 of 1–4 tasks; none, soft or hard topology; SubGroups per task or in pairs; required or preferred term at tier 1 or 2; optional `minResources`; running tasks; nominated nodes and HyperNodes.
- Options: random tie-break, rank-verify, fit bound, cache gate.
- A probe plugin gives distinct node and HyperNode scores.

Trace: `describeSearchResult`, job and SubJob placement records, task status/node/nomination, callback counts, every queue-filter call with its input, every HyperNode-order call with its node lists, cache records, PodGroup conditions after close.

Coverage of one 2,500-seed batch: group-topology-affinity 51%, queue filter 46%, cache 49%, tie-break 66%, rank-verify 49%, fit bound 50%, required term 35%, SubGroups 56%, nominated node 31%, nominated HyperNode 18%, releasing pod 46%, pipelined result 7%, nothing placed 11%.

| Run | Sessions | Result |
|---|---|---|
| Off differential, 4 trees (base twice on the first batch) | 7,500 seeds (2,500 with running selected PodGroups) | identical on all trees |
| Usable region off vs on, P7b | 4,200 | 0 placements in an excluded domain; checker at every Allocate event, validated by mutant c5 |
| Same, P8 with queueNodeFilter on in both arms | 1,400 | 0 |
| …sessions without a required term | 2,343 | identical except seed 1540 (tie-break off; differs between two runs on one tree) |
| …on places more / fewer | 204 / 4 | the 4 are multi-job; one inspected: the job placed with the argument occupies a rack another job needed |
| Queue filter off vs on, P8 | 4,200 (1,400 with usable region) | without a queue filter identical in 2,325 of 2,326 (seed 3623, tie-break off, differs in 1 of 6 reruns); with the option no task outside the queue's nodes; without it 2 sessions place nominated tasks there (base behaviour) |
| Rank-verify vs try-all, P8 | 4 × 1,200 | see row 10 |

**Mutants** (tool `mutation-check.py`, whole package per mutant unless noted).

| Phase | Valid | Killed | Marked equivalent | Survived |
|---|---|---|---|---|
| P7a | 19 | 11 | 0 | 8: a6, a8, a14, a15, a16 non-equivalent; a12 differs only for tasks evicted in the session; a4, a11 equivalent |
| P7b | 45 | 27 | 2 | 16: b9, b11, b12, b15, b20, b24, b28, b30, g9 non-equivalent; b18 unreachable; b21 same placement; b27, g5, g6, g10, g11 equivalent |
| P8 | 23 | 8 | 1 | 14: c5, c6, c12, c13, c14, c16, c17, c18, n1, n2, n3 non-equivalent; c8 calls only; c10 unreachable; c19 equivalent |

**Other**
- `-race -shuffle=on` once for allocate, framework and both plugins at each tip, plus `-shuffle=on -count=3` of the new tests at P8: pass.
- `gofmt -l` and `go vet` on the touched packages at each tip: clean.
- Benchmark rows racks=64, `-benchtime=3x`, one run, on base, P7a and P8.

## Unverified

- Kind, e2e, `make lint`.
- Irregular trees end to end (plugin unit tests and reading only).
- DRA, sharding, HyperNodes of more than 100 nodes (predicate sampling), overused queues, mixed task sizes within a job.
- `nodegroup` in the random probes (a probe filter stood in; `nodegroup` is used in issue 5).
- gangpreempt, gangreclaim, preempt, reclaim, backfill with the usable region (reading only).
- Metrics and logs (reading only).
- Tie-break off beyond what distinct probe scores make deterministic.
- The P6 rebase: the branch moved to `890e098e9` during the review; I reviewed the tags.
```

---

<!-- 第二遍（针对最终提交 review/015-p7a-final a1b7a5ac8、-p7b-final ba434833e、-p8-final f1fb72001），由协调者从子代理的回复逐字抄入。 -->

All eight issues are resolved; the recheck found two new should-fix items and no must-fix. Off-behaviour against `review/015-p6-final` is identical, and A4, A5 and A6 hold; the reply below is all there is to copy, since I did not update the report file.

| Issue | Status | Evidence |
|---|---|---|
| 1 fail-open filter | resolved | (run) Sorted, reversed, foreign node, duplicates, copies, nil entry: 0 of 40 sessions use the excluded or a foreign node, and the usable node is still used 20 of 20. Nil and empty answers both leave every node out. `Session.JobNodeFilterFn` returns `leftOut=[node-3:rule]`. |
| 2 cost per candidate | resolved | (run) 4×80×4, rank-verify, 0 / 50 / 200 selected PodGroups: by name 99 / 89 / 87 ms, usable region 93 / 84 / 84 ms (was 85 / 390 / 1,141). Correctness between searches: a view is created at every pop (static); 0 placements in an occupied domain in 5,600 random sessions with the usable region on; a job searched twice with a selected PodGroup placed in between stays out of that zone. |
| 3 P7b test gaps | resolved | (run) b9, b11, b12, b20, b24, b28, b30, g9 killed. The same sort for "partly excluded" reasons (`unschedule_info.go:344`) is still unpinned: nit. |
| 4 virtual root in annotation | accepted (B1) | (static) Documented in the design doc and the anti-affinity guide. |
| 5 missed wake-up | resolved | (run, real `JobCache`) All three argument sets: job woken after the delete, 2 tasks placed. With the option alone the record is now key-less. |
| 6 P8 test gaps | resolved | (run) c5, c6, c12, c13, c14, c16, c17, c17b, c18 killed. |
| 7 P7a test gaps | resolved | (run) a6, a8 killed by `TestFilterGradientsByMinResourceTierStats` (now on the production function); a14–a16 killed by `TestHyperNodeOrderFn`. n1, n2 still survive the allocate tests, n3 is killed there; accepted, since they are the same mutations as a14–a16. |
| 8 "partly excluded" + `minResource` | accepted (B5) | (static) Documented in both documents. |
| A4 nomination rule | holds | (static) `narrowed` is set only when a job filter left out a node or with the option, and for jobs that select a HyperNode it is fixed before the first trial, so P6's second trial sees the same value. (run) Fall-back state is clean: 2 of 2 placed, no nomination left, node accounting consistent. With nothing narrowed the baseline result is unchanged (0 placed, nomination kept). |
| A5 irregular-topology log | holds | (run) Three mutants (log every session, no reset after regular, no reset after argument off) killed by `TestUsableRegionIrregularTopologyLog`. |
| A6 V(3) line | holds | (static) With both arguments off it is two map lookups and a log call; the reason is a constant. (run) Off differential identical. |
| P6 rebase | no problem found | (run) Mutants on `rankHyperNodesForSubGroupJob` killed for both filters. `TestAllocateNominationTriedAgainWithJobNodeFilter` fails under four different mutants (rule never applied, view never narrowed, nominated nodes unchecked, filters asked repeatedly). |
| Off vs `review/015-p6-final` | identical | (run) 5,000 random seeds, traces equal on P7a, P7b, P8 final. |

**New should-fix**

**N1 (P8) — A3 changes the cache record for queues that have no node filter.**
- **File:** `pkg/scheduler/actions/allocate/fit_bound.go:185`.
- **Problem:** the condition is the option alone, so with the option and the cache gate on, any unplaced job whose candidates the total-resource check trimmed gets a record naming all pending tasks and no node. Commit message `c8aeb789d` says "with it nothing changes for jobs of queues that are not limited to nodes".
- **Evidence (run):** in 1,536 random sessions without a queue filter, option off vs on, 11 differ, all only in the `recorded` line. Example: `Tasks:[job-2-task-2]` with 18 hint keys becomes `Tasks:[task-0..task-3] HintKeys:[]`.
- **Fix:** note only when the view narrowed for the job (`alloc.options.queueNodeFilter && alloc.view != nil && alloc.view.narrowed`), which still covers issue 5. Otherwise correct the commit message and add the sentence to the guide.

**N2 (P7b/P8 tests) — two parts of the A4 fix are unpinned.**
- **File:** `pkg/scheduler/actions/allocate/allocate.go:1151-1155` (P8 final).
- **Problem (a):** removing `stmt.Discard()` at line 1154 survives every allocate test. The discarded task then stays on its nominated node: 3 tasks of the job on nodes for 2 placed, and allocate minus deallocate events is 3.
- **Problem (b):** dropping `&& …narrowed` (rule applied unconditionally) survives at P7b and P8 final, so the argument-off behaviour is not held by a test. My differential notices it in only 2 of 5,000 sessions.
- **Fix:** in the "given up" rows of `TestAllocateNominationWithJobNodeFilter` and `TestAllocateQueueNodeFilterNomination`, assert allocates − deallocates equals the placed count. Add a row without any narrowing that asserts today's result.

**Ran:**
- Off differential: 5,000 seeds on four trees.
- On/off probes: usable region and queue filter, 5,600 seeds, with a violation check at every allocate event.
- Targeted probes: filter answers, cost, cache wake-up, searched twice, nomination fall-back.
- Mutants: 44 on the three final tips. 37 killed; 7 survived, of which x3/y3 and x6 are N2, b30p is the nit, n1/n2 are accepted, and x2a is pinned by the framework test.
- Race + shuffle: allocate, framework and both plugins pass at each tip. `pkg/scheduler/api` fails under shuffle (`TestNodeInfo_*`) on the three tips and on `review/015-p6-final` alike.
- `gofmt` on the touched packages at the three tips and `go vet` at the P8 tip: clean.

**Cleanup:** my seven detached worktrees and `.015-p7-recheck-scratch/` are removed with `git worktree remove`; no prune was run, and no other worktree, branch or tag was touched.
