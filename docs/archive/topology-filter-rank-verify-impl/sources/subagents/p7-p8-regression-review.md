<!-- 子代理 p7-regression-review 的报告，逐字保存。 -->

# P7a / P7b / P8 behaviour and regression analysis

Compared: `review/015-p4-old` (`f26ba02e9`, BEFORE) with `review/015-p7a` (`170b5e2e1`), `review/015-p7b` (`ca0e75496`) and `review/015-p8` (`55dd8f42c`). All runs are on my own detached worktrees at these tags. The P7/P8 branch was rebased onto P6 while I worked (`890e098e9`); I ran only the three reproductions of §4 there, and all three reproduce.

Evidence is labelled **(static)** for reading code, **(test)** for what I ran, **(Kind)** for what the coordinator should run. I ran no Kind.

## Summary

- **Arguments off:** P7a, P7b and P8 are identical to BEFORE in everything my probe observes, callback counts included (§1).
- **`antiaffinity.usable-region.enable`:** the defect is fixed, and no pod lands in an excluded domain in any run. A job that is alone in a session never loses or moves a pod. In sessions with several jobs, jobs that were placed can stay pending because an earlier job is now placed (§2).
- **`hyperNodeQueueNodeFilterEnable`:** nothing changes for sessions without a queue node filter except the number of filter calls. With one, 1.6% of the jobs are placed differently and task attempts fall by 42% (§3).
- **Regressions: 3**, all with an argument on (§4):
  - **R1** (P8, with the unschedulable job cache and without `hyperNodeFitBoundEnable`): a cached job is not woken when pods end on the queue's nodes of a rack that the total-resource check removed.
  - **R2** (P8): a job with a stale gang-preemption nomination is not placed, where it is placed without the argument.
  - **R3** (P7b): the cost of a search grows with the number of matching PodGroups times the number of candidate HyperNodes; 3.5 times the session time at 75 peers.
- **Sign-off items: 10** (§4).
- **Docs and commit messages:** eight statements are wrong or incomplete (§5).

## 1. Arguments off: BEFORE vs P7a, P7b, P8

**(static)** What is reachable with both arguments off:

- P7a: `nodeView` returns `ssn.RealNodesList[hyperNode]` for `rankNodes` and the cached queue-filter result for `verifyNodes`, as the code read before. network-topology-aware uses its kept status whenever it is given as many nodes as the HyperNode has; only allocate calls `HyperNodeOrderMapFn`, always with all nodes.
- P7b: without a registered job filter `nodeView.filtered` is false, `withoutExcludedHyperNodes` returns its input, and `partlyUsable` is false, so the recorder is unchanged.
- P8: one difference in `usableInQueueOf`. When the queue filter returns as many nodes as it was given, the view returns the session's slice, not the filter's. A filter that keeps to its contract (order preserved, no node added) returns the same nodes, so nothing changes. A third-party filter that permutes or replaces nodes was honoured before and is not now. Not tested.

**(test)** One probe file, identical in the four trees, draws random scenarios and writes a trace per session: placement (`task=status@node`, including Pipelined), nine callback counts with digests of the nodes given to `HyperNodeOrderFn` and `QueueNodeFilterFn`, the order in which the action turned to the jobs, the job and SubJob placement records, nominations after the action, `FitError()`, the HyperNode summary, each pod's reason and message, the PodGroup condition and annotation after close, and what the session handed to the unschedulable job cache.

The generator (7,000 scenarios, second version) draws:

| Feature | Scenarios |
|---|---|
| 1–3 zones of 1–3 racks of 1–2 nodes; a region above the zones | 3,274 with a region |
| group-topology-affinity enabled; a job with a required term; with two required terms; with a preferred term | 6,349; 5,965; 871; 2,116 |
| Running PodGroups of the selected application ("anchors"); two applications | 4,944 |
| Hard topology (tier 1–3); soft topology; SubGroups per rack; SubGroups of two per zone | 4,088; 2,408; 2,346; 2,344 |
| 1, 2 or 3 pending jobs; two queues | 2,764 / 2,109 / 2,127; 1,770 |
| nodegroup plugin; queue with a node-group affinity | 2,771; 2,122 |
| Elastic jobs (min < tasks); running tasks; `minResources` | 1,258; 1,366; 2,348 |
| Nominated nodes; a nominated HyperNode with nodes | 2,045; 989 |
| Terminating occupants (resources that are being released) | 1,231 |
| A tier-1 HyperNode that overlaps two racks (irregular topology) | 208 |

Each scenario runs in four variants: no option with scores from a probe plugin that do not tie ("none"), tie-break ("tie"), tie-break plus rank-verify ("rank"), and those plus the fit bound ("fit").

| Comparison (cache gate on) | Blocks | Result |
|---|---|---|
| tie, rank, fit on regular topologies; P7a 3 runs, P7b 3 runs, P8 2 runs against 4 BEFORE runs | 20,376 per run | every run byte-identical to BEFORE |
| "none" on regular topologies | 6,792 per run | 11 blocks have more than one BEFORE outcome (random ties); no P7a/P7b/P8 run has an outcome that BEFORE does not have |
| Irregular topologies | 832 per run | BEFORE differs from itself in 25% of the blocks; no conclusion |
| BEFORE and P7a with both new keys set; P7b with the P8 key set | 20,376 | identical: the keys are ignored |
| Cache gate off, one run per tree | 6,132 | identical in tie, rank, fit |
| First generator version: 4,900 scenarios, 9 runs | 14,700 | identical in tie, rank, fit |

The overlapping-HyperNode path is not deterministic in BEFORE, so off-equivalence on irregular topologies is argued statically only.

**Reload (test).** Sessions run with one `Action`, with the arguments changing from session to session (including `"yes"` and `1`, which are off), against the same session run by a new `Action`: 3,888 comparisons on P8 and P7b, 0 differ.

**Argument values (test).** For both arguments: `true`, `"true"`, `"True"`, `"1"` are on; `false`, `"false"`, `"yes"`, `"on"`, `""`, integer `1`, float `1.0` and a list are off, with a warning.

## 2. `antiaffinity.usable-region.enable` on vs off (P7b; P8 gives the same traces)

**(test)** Same seeds, same tree, argument on against off, variants tie, rank and fit, regular topologies. P8 with only this argument on is byte-identical to P7b in all 20,376 blocks.

**Safety.** An independent check in the probe compares every new pod with the rules of the scenario: required terms against peers that ran before the session and against peers that exclude the job in return, node groups, hard topology. On regular topologies it finds no violation in any run, with either argument on or both.

**A job alone in its session** (4,200 blocks, every job has a required term):

| Result | Jobs |
|---|---|
| Not placed without, placed with | 426 |
| Same pods on the same nodes | 3,774 |
| Fewer pods, or other nodes | 0 |

**Sessions with one to three jobs** (16,176 blocks):

| | Blocks or jobs |
|---|---|
| Sessions without a job with a required term | 4,434, all identical including callback counts |
| Jobs with a required term: gained / lost / moved / same | 1,154 / 197 / 111 / 19,049 |
| Jobs with only a preferred term: lost / moved / same | 48 / 21 / 2,046 |
| Jobs without a term: lost / moved / same | 60 / 45 / 4,059 |
| First job, in the order the action turns to them, whose result differs | gains in 1,118 sessions; loses or moves in 21, every one an elastic job whose leftover pods are handled after another job gained |

So the design's claim holds for the step in which a job is first placed. What it does not cover is the rest of the session:

| Scenario (zones A, B, C of two one-task nodes; A occupied) | Off | On |
|---|---|---|
| X (4 pods) before Y (2 pods), both exclude the application | X 0/4, **Y 2/2** | X 4/4, **Y 0/2** |
| Y before X | Y 2/2, X 0/4 | the same |
| X (3) before Y (3) | 0/3, 0/3 | X 3/3, Y 0/3 |
| X (2) before Y (2) | 2/2, 2/2 | the same |
| Elastic job (min 1 of 5) whose leftover pods come after a job that now gains (seed 880 of family multi) | 5 Binding | 2 Binding, 3 Pending |

**Other scenarios (test, 37 targeted cases; BEFORE and P7a give the same output, as do P7b and P8):**

| Scenario | Off | On |
|---|---|---|
| HB1, HB2, HB3, no common HyperNode | 0/4 | 4/4 in B and C |
| Hard tier 2 needs two zones; five pods for four nodes | 0 | 0 |
| Strict gang, one of four runs in B | 0/3 | 3/3 |
| Elastic (min 2), two run in B | 2/2 | 2/2 |
| Placed across zones, strict gang, one pod missing (plain, hard tier 3, no region) | 1/1 | 1/1 |
| …one pod missing in each zone (plain, rack SubGroups, hard tier 3, no region) | 0/2 | 2/2 |
| …one pod missing in each zone, **elastic (min 2 met)** | **2/2** | 2/2 |
| Restart with the record `region` or `<cluster-top-hypernode>` on the PodGroup | as above | as above |
| Scale-up by one, only a node of A free | 0/1 | 0/1 |
| Scale-up by two, zone D free (min met, or min raised) | 2/2 | 2/2 |
| Zone term for one application, rack term for another; 4 or 6 small pods | 0 | 4/4 in B; 6/6 in B and C, not in the rack of the second application |
| Preferred term only | identical | identical |
| All pods nominated to the free node of A | 0/4 | 4/4 in B and C |
| Pods nominated to the four usable nodes | 0/4 | each pod on its nominated node |
| Nominated region with usable nodes | 0/4 | 4/4 by the normal search |
| Nominated free zone B; nominated occupied zone A | 2/2; 1/1 elsewhere | the same |
| A peer with the stale record `region` and no placed pod | does not block | does not block |

**Reports for jobs with a required term (test).**

- The summary changes for every such job (24,711), also when nothing is excluded: tiers above the comparison tier count as available instead of `(1 podGroupAntiAffinity)`.
- In 7,765 jobs the summary no longer names the anti-affinity at all. A HyperNode that network-topology-aware also removes is counted under `networkTopology` only: `tier-4 0/1 (1 podGroupAntiAffinity, 1 networkTopology)` becomes `tier-4 0/1 (1 networkTopology)`.
- Among jobs with the same placement, 1,365 pods go `Unschedulable` → `Schedulable` and 160 the other way: the job is now tried in coarser HyperNodes where some pods fit.
- PodGroup condition text differs for 14,429 jobs with the same placement.

**Unschedulable job cache (test).** Of 1,935 jobs with a term that are recorded without the argument, 1,168 are not recorded with it (894 of them with the same placement): a job is marked uncacheable as soon as one HyperNode it asks about loses a node, for the whole session. 258 jobs are recorded only with it: none of them reports an exclusion, and the coarser HyperNodes they are now tried in leave rejections.

**Callbacks (test).** Over the 15,942 blocks that differ: task attempts +32%, predicates +21%, HyperNode scorings +17%, queue filter calls +12%.

**Condition churn (test).** Six sessions of one `Action` on an unchanged cluster, 90 single-job and 175 multi-job scenarios: the same jobs change their PodGroup condition between sessions with and without the argument (5 and 10).

**Irregular topology (test).** With the argument on, an overlapping HyperNode and a job with a required term, the plugin logs the error once per session (3 sessions, 3 lines) and no usable region is reported.

## 3. `hyperNodeQueueNodeFilterEnable` on vs off (P8)

**(test)** 20,376 blocks, variants tie, rank and fit.

| | Sessions without the nodegroup plugin | Sessions with it |
|---|---|---|
| Blocks | 12,363 | 8,013 |
| Identical | 2,490 | 842 |
| Identical but for the number of queue filter calls | 9,873 | 646 |
| Differ | 0 | 6,525 |

In my probe every session has a queue filter that keeps all nodes, so "without the nodegroup plugin" is a queue whose filter removes nothing.

In the sessions with the plugin, over 16,302 jobs:

| | |
|---|---|
| Jobs placed differently | 260 (1.6%) |
| Jobs that lose pods as the first job in order | 3 (one scenario, R2) |
| Pods `Schedulable` → `Unschedulable` | 1,025 |
| Pods `Unschedulable` → `Schedulable` | 16 |
| PodGroup "n/m tasks in gang unschedulable": n goes up / down | 583 / 7 |
| Recorded in the cache without / with | 2,196 / 1,097 |
| Recorded only without (same placement) | 1,126 (1,116) |
| Recorded both, with node keys lost | 82 |

Over all blocks: task attempts 162,181 → 94,134, HyperNode scorings 123,748 → 85,589, queue filter calls 49,738 → 106,519.

Two examples of the intended change:
- An elastic job (min 1 of 2) in a rack that is fuller as a whole and holds one pod for the queue gets 1 pod without the argument and 2 pods in another rack with it (seed 965).
- The pending pod of a SubGroup moves to another rack than its running sibling when the racks tie by the nodes the queue can use (seed 351).

The record of a job with the same placement was the same with and without the argument in all 20,376 blocks; I did not observe the "recorded inside the chosen HyperNode" case.

## 4. Classification

### Intended and documented

- HB scenarios are placed; nothing is placed in an excluded domain.
- Summary texts `<n> excluded by …` and `<n> partly excluded by …`.
- Nominated nodes outside the usable nodes are not used; the nominated-HyperNode check stays by name.
- Gang preemption and reclaim stay by name.
- P8: unusable HyperNodes are not tried; placement can change for queues with a node filter; the queue filter is asked for every candidate.

### Intended, needs sign-off

| # | Phase | Old | New |
|---|---|---|---|
| S1 | P7b | A job that fits one free domain is placed whatever comes before it | It stays pending when an earlier job with a term is now placed across the free domains (Y 2/2 → 0/2). 197 jobs with a term, 48 with a preferred term and 60 without a term lose pods in my runs, against 1,154 that gain |
| S2 | P7b | The leftover pods of an elastic job are placed later in the session | They can stay pending for the same reason (5 Binding → 2 Binding, 3 Pending) |
| S3 | P7b | A job with a term and rejections is cached | It is never cached once a node is excluded for it, and is searched in every session (1,168 of 1,935) |
| S4 | P7b | Pods of an unplaced job are `Unschedulable` | 1,365 of them are `Schedulable`, which a cluster autoscaler does not act on |
| S5 | P7b | `tier-4 0/1 (1 podGroupAntiAffinity, 1 networkTopology)` | `tier-4 0/1 (1 networkTopology)`; several reasons are joined with " and " |
| S6 | P7b | A job with a term is recorded inside one domain | A job across top-level zones is recorded as `<cluster-top-hypernode>`, also in the PodGroup annotation; the design says the annotation never names the virtual root |
| S7 | P7b | — | A job filter whose answer is not its input with nodes left out is ignored, so the job can use every node (fail open); unreadable terms exclude everything (fail closed) |
| S8 | P7b | — | On an irregular topology the fallback logs an error in every session |
| S9 | P8 | Pods of a HyperNode that is tried are `Schedulable` | 1,025 pods are `Unschedulable`; the PodGroup count goes up in 583 jobs |
| S10 | P8 | A job of a limited queue with rejections is cached | Half of them (1,126 of 2,196) leave no record, because the total-resource check removes the HyperNode before a trial; they are searched in every session |

### Regressions

#### R1 (P8) — a cached job is not woken by a release on the queue's nodes

**(test)** Without the argument, a rack whose free resources are on nodes the queue cannot use passes the total-resource check, is tried, and records the nodes of the rack that the queue can use. With the argument the check removes the rack and nothing is recorded for it. If another rack leaves a record, the job is cached with keys for that rack only. When the pods on the queue's nodes of the first rack end, the job fits there and is not woken.

It reproduces with no other argument and with tie-break plus rank-verify. It does not reproduce with `hyperNodeFitBoundEnable`, whose key-less record wakes the job on any release. In the random runs 82 of 2,196 recorded jobs lose node keys this way.

```go
func TestP8ReproReleaseOnNodesOfTheQueueDoesNotWake(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	const queueGroup, otherGroup = "team", "other"
	skippedInSecondSession := map[bool]bool{}
	placedInSecondSession := map[bool]int{}
	for _, queueNodeFilter := range []bool{false, true} {
		tree := newRackTree([]int{2}, 4, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
		for _, node := range tree.nodes {
			tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: queueGroup}, node.Name)
		}
		tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: otherGroup}, rackTreeNodes(0, 2, 3)...)
		podGroup, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
		// Rack 0: the two nodes the queue can use are full, the two others are
		// free. Rack 1: every node has 3 of 8 CPUs free.
		full := searchTestOccupants(0, 0, []int{8, 8, 0, 0})
		pods = append(pods, full...)
		pods = append(pods, searchTestOccupants(0, 1, []int{5, 5, 5, 5})...)
		schedulerCache := newTieTestCache(t, tree, []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()}, pods)
		limited := util.BuildQueue(searchTestQueue, 1, nil)
		limited.ResourceVersion = "2"
		limited.Spec.Affinity = &schedulingv1beta1.Affinity{
			NodeGroupAffinity: &schedulingv1beta1.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{queueGroup}},
		}
		schedulerCache.UpdateQueueV1beta1(util.BuildQueue(searchTestQueue, 1, nil), limited)
		uthelper.RegisterPlugins(map[string]framework.PluginBuilder{nodegroup.PluginName: nodegroup.New})
		tiers := searchTestTiers()
		tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
		var keys []string
		if queueNodeFilter {
			keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
		}
		jobCache := unschedulable.NewJobCache(0)
		conf.EnabledActionMap = map[string]bool{"allocate": true}
		action := New()

		ssn := framework.OpenSession(schedulerCache, tiers, searchConfiguration(keys...), framework.WithUnschedulableJobCache(jobCache))
		action.Execute(ssn)
		require.Empty(t, placedNodes(ssn.Jobs[searchTestJobID()]), "the job fits no rack")
		framework.CloseSession(ssn)

		// The pods on the nodes of rack 0 that the queue can use end.
		for _, pod := range full {
			schedulerCache.DeletePod(pod)
			jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
		}

		ssn = framework.OpenSession(schedulerCache, tiers, searchConfiguration(keys...), framework.WithUnschedulableJobCache(jobCache))
		job := ssn.Jobs[searchTestJobID()]
		skippedInSecondSession[queueNodeFilter] = job.Skip.Allocate || len(job.Skip.Tasks) > 0
		action.Execute(ssn)
		placedInSecondSession[queueNodeFilter] = len(placedNodes(ssn.Jobs[searchTestJobID()]))
		framework.CloseSession(ssn)
		framework.CleanupPluginBuilders()
	}
	assert.False(t, skippedInSecondSession[false], "without the option the job is woken")
	assert.Equal(t, 2, placedInSecondSession[false])
	assert.True(t, skippedInSecondSession[true]) // the regression
	assert.Equal(t, 0, placedInSecondSession[true])
}
```

(`fwk` is `k8s.io/kube-scheduler/framework`.)

Suggested fix: when the total-resource check removes a candidate and the job ends up recorded, add the key-less resource-fit rejection for the unit's pending pods that `hyperNodeFitBoundEnable` already adds (`noteLeftOutByMinResource`), at least while `queueNodeFilter` is on. The design asks for this record without condition (§9, unschedulable job cache row). Otherwise the guide has to say that the argument needs `hyperNodeFitBoundEnable` when the cache is on.

#### R2 (P8) — a job with a stale nomination is not placed

**(test)** Gang preemption nominated a rack and, for both pods, one node that now holds only one of them. `allocateFromNomination` validates each pod alone, `allocateResourcesForTask` returns nil without placing the second pod, the worksheet is drained and success is reported with one pod placed. The trial ends with one pod and the gang is not ready.

Without the argument the rack the queue cannot use is tried first; the nominated rack is not accepted there, the nomination is dropped, and the normal search then places the job in the nominated rack. With the argument that rack is not tried, the nomination meets its rack first, and the job is not placed. The SubJob still carries the nomination when the action ends.

**(static)** Jobs with a nomination are marked dirty, so the nomination is kept for the next session and the same happens again. Not run over two sessions.

The fault in `allocateFromNomination` is in BEFORE: with a single rack the job is not placed in any tree (test). The argument makes it reachable where an unusable HyperNode used to hide it.

```go
func TestP8ReproNominatedJobNotPlaced(t *testing.T) {
	const queueGroup, otherGroup = "team", "other"
	placed := map[bool]int{}
	nominationKept := map[bool]bool{}
	for _, queueNodeFilter := range []bool{false, true} {
		tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
		tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: otherGroup}, rackTreeNodes(0, 0, 1)...)
		tree.labelNodes(map[string]string{schedulingv1beta1.NodeGroupNameKey: queueGroup}, rackTreeNodes(1, 0, 1)...)
		podGroup, pods := searchTestRackJob(2, api.BuildResourceList("6", "1Gi"))
		for _, pod := range pods {
			pod.Status.NominatedNodeName = rackTreeNode(0, 1, 1)
		}
		queue := util.BuildQueue(searchTestQueue, 1, nil)
		queue.Spec.Affinity = &schedulingv1beta1.Affinity{
			NodeGroupAffinity: &schedulingv1beta1.NodeGroupAffinity{RequiredDuringSchedulingIgnoredDuringExecution: []string{queueGroup}},
		}
		tiers := searchTestTiers()
		tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{Name: nodegroup.PluginName, EnabledPredicate: ptr.To(true)})
		fixture := searchFixture{
			tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods, queue: queue,
			tiers: tiers, plugins: map[string]framework.PluginBuilder{nodegroup.PluginName: nodegroup.New},
			prepare: func(ssn *framework.Session) {
				job := ssn.Jobs[searchTestJobID()]
				job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode = rackTreeRack(0, 1)
			},
		}
		var keys []string
		if queueNodeFilter {
			keys = append(keys, conf.EnableHyperNodeQueueNodeFilterKey)
		}

		ssn := fixture.execute(t, &searchCallbacks{}, keys...)

		job := ssn.Jobs[searchTestJobID()]
		placed[queueNodeFilter] = len(placedNodes(job))
		nominationKept[queueNodeFilter] = job.SubJobs[job.DefaultSubJobID()].NominatedHyperNode != ""
	}
	assert.Equal(t, 2, placed[false], "without the option the job is placed")
	assert.Equal(t, 0, placed[true]) // the regression
	assert.True(t, nominationKept[true], "the nomination that was not redeemed is kept for the next session")
}
```

Suggested fix: in `allocateFromNomination`, treat a pod that was neither allocated nor pipelined as a miss: discard the statement, drop the nomination and fall back to the normal search. This also changes the single-rack case with the argument off (from not placed to placed), which needs sign-off; the alternative is to apply it only with the argument.

#### R3 (P7b) — the cost of a search grows with peers times candidates

**(test)** `usableNodes` calls `constraintsFor` for every HyperNode the action asks about, and that works out the occupied domains of every matching PodGroup again. Excluding by name does it once per gradient call. A job with a term therefore costs (candidate HyperNodes) × (matching PodGroups) passes per search, and such a job is searched in every session (S3).

Measured on 1,024 nodes in 256 racks and 16 zones (274 candidates), 20 jobs of two pods that fit a rack, tie-break plus rank-verify plus fit bound; the jobs get the same nodes either way:

| Matching PodGroups | Off | On |
|---|---|---|
| 1 | 60 ms | 57 ms |
| 25 | 50 ms | 115 ms |
| 75 | 56 ms | 252 ms |

(Minimum of five sessions, action only. BEFORE with the key set stays at 51–58 ms.) That is about 10 ms per job at 75 peers. 19 jobs without a term in the same session cost nothing measurable. With the search that tries every HyperNode the trials dominate and the difference is within noise. The mock cache of the tests holds 100 events, so I could not go beyond 75 peers or measure jobs that fit nowhere.

```go
// 16 zones of 16 racks of 4 nodes; 20 jobs of two pods that must share a rack
// and stay out of the zones of the application; peers PodGroups of the
// application run in the last zone.
func BenchmarkP7bReproUsableRegionPeers(b *testing.B) {
	for _, peers := range []int{1, 25, 75} {
		for _, usableRegion := range []bool{false, true} {
			b.Run(fmt.Sprintf("peers=%d/usableRegion=%t", peers, usableRegion), func(b *testing.B) {
				racksInZone := make([]int, 16)
				for i := range racksInZone {
					racksInZone[i] = 16
				}
				for i := 0; i < b.N; i++ {
					b.StopTimer()
					tree := newRackTree(racksInZone, 4, api.BuildResourceList("32", "64Gi",
						api.ScalarResource{Name: antiAffinityTestCard, Value: "8"}, api.ScalarResource{Name: "pods", Value: "110"}))
					tree.addRegion()
					var podGroups []*schedulingv1beta1.PodGroup
					var pods []*v1.Pod
					for p := 0; p < peers; p++ {
						name := fmt.Sprintf("peer-%d", p)
						peer := util.BuildPodGroup(name, searchTestNamespace, searchTestQueue, 1, nil, schedulingv1beta1.PodGroupRunning)
						peer.Labels = map[string]string{antiAffinityTestLabel: antiAffinityTestApp}
						podGroups = append(podGroups, peer)
						pods = append(pods, antiAffinityTestPod(name, name+"-0", rackTreeNode(15, (p/32)%16, (p/8)%4), v1.PodRunning, 1, nil))
					}
					for j := 0; j < 20; j++ {
						name := fmt.Sprintf("job-%d", j)
						podGroup := util.BuildPodGroup(name, searchTestNamespace, searchTestQueue, 2, nil, schedulingv1beta1.PodGroupInqueue)
						podGroup.Spec.NetworkTopology = &schedulingv1beta1.NetworkTopologySpec{
							Mode: schedulingv1beta1.HardNetworkTopologyMode, HighestTierAllowed: ptr.To(searchTestRackTier),
						}
						podGroup.Spec.TopologyAffinity = requiredZoneAntiAffinity()
						podGroups = append(podGroups, podGroup)
						for t := 0; t < 2; t++ {
							pods = append(pods, antiAffinityTestPod(name, fmt.Sprintf("%s-%d", name, t), "", v1.PodPending, antiAffinityCardsPerTask, nil))
						}
					}
					fixture := searchFixture{tree: tree, podGroups: podGroups, pods: pods, tiers: antiAffinityTestTiers(usableRegion), plugins: antiAffinityTestPlugins()}
					b.StartTimer()
					ssn, closeSession := fixture.run(&searchCallbacks{},
						conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey)
					b.StopTimer()
					placed := 0
					for _, job := range ssn.Jobs {
						placed += len(placedNodes(job))
					}
					if placed != 40 {
						b.Fatalf("placed %d of 40 tasks", placed)
					}
					closeSession()
				}
			})
		}
	}
}
```

With `-benchtime=3x` on `55dd8f42c` (session open included): 82 / 92 / 88 ms off and 105 / 168 / 309 ms on, for 1 / 25 / 75 peers. On the rebased tip `890e098e9`: 92 ms off and 743 ms on at 75 peers.

Suggested fix: work out the constraints of a job once per search. The contract of `JobNodeFilterFn` already says the answer must not change while an action searches, and no task is allocated while the candidates of a job are screened. The plugin can keep the constraints per job and drop them in its allocate and deallocate event handlers.

## 5. Docs and commit messages against observations

1. **`fd0042aa5` and the design doc, "Nothing changes … for jobs without a required term" / "It changes nothing for Jobs without a required term".** Wrong for sessions in which a job with a term gains: 60 jobs without a term and 48 with only a preferred term lose pods, 66 move.
2. **User guide, "A PodGroup that fits one free domain is placed as without the argument".** Holds for a job alone. In a session with an earlier job that now spans the free domains it is not placed (S1).
3. **Design doc and `eb80bcd7b`, "Pods that are missing in two domains at once stay Pending" after turning the argument off.** Holds for a gang below its minimum. A job whose running pods meet `minAvailable` gets both pods, one after the other (test: 2/2).
4. **P7b docs, irregular topology.** They do not say the error is logged in every session.
5. **P7b docs, diagnostics.** Missing: the three cases are counted only for HyperNodes that no other plugin removed (S5); pods of unplaced jobs change reason (S4); a job with an excluded node is never cached (S3). The user guide does not mention the unschedulable job cache at all.
6. **Design doc §6.6 and the design (004 §4.4).** A nominated node that is ignored leaves no log, message or metric; the pod keeps a `nominatedNodeName` that will not be used. The design asks for all three.
7. **P8 guide notes.** Missing: pods go `Schedulable` → `Unschedulable` and the PodGroup count goes up (S9); the effect on the unschedulable job cache (S10, R1). The P4 notes cover both for their argument.
8. **P8 guide, "is recorded in the HyperNode that holds its pods, which can be a HyperNode inside the chosen one".** Not wrong, but I could not observe a case: in 20,376 comparisons a job with the same pods has the same record.

The messages of `2ad511541`, `170b5e2e1`, `51ca0ddb7`, `05529ad29`, `129001e8d` and `19714a0af` match what I observed. "Without the argument nothing changes" in `19714a0af` has the gap of §1 for a queue filter that breaks its contract.

## 6. Regression coverage

**Pinned in-repo:**

| Behaviour | Test |
|---|---|
| The view returns the session's lists; queue filter in ranking | `TestNodeView` |
| Score from the nodes given | `TestHyperNodeOrderFn` (one row) |
| Framework contract of the job filter | `TestJobNodeFilterFn` |
| Total check, fit bound, score, exclusion, summary with a test filter | `TestAllocateWithJobNodeFilter` |
| Nomination with a test filter; cache marks | `TestAllocateNominationWithJobNodeFilter`, `TestAllocateJobNodeFilterUnschedulableJobCache` |
| Gradient by purpose, node judgement, order of candidates, fallback | `TestUsableRegionGradient`, `TestUsableRegionNodes`, `TestUsableRegionKeepsCandidatesByNameFirst` |
| HB scenarios and controls | `TestAllocateWithRequiredPodGroupAntiAffinity` |
| Same nodes for jobs placed today; benchmark workloads | `TestAllocateUsableRegionKeepsPlacements`, `TestAllocateUsableRegionPlacesTheSame` |
| After placement across zones (plain job, strict) | `TestAllocateAfterPlacementAcrossZones` |
| Record; nomination | `TestAllocateUsableRegionPlacementRecord`, `TestAllocateUsableRegionNomination` |
| Fast path against gradients | `TestNominationFastPathMatchesPluginGradients` |
| P8: arguments; two scenarios; node group rows | `TestParseArgs`, `TestAllocateQueueNodeFilterInRanking`, `TestAllocateNodeGroupCandidates` |

With `queueNodeFilter: true` forced, the action, framework and three plugin packages pass except `TestParseArgs` and `TestAllocateQueueNodeFilterInRanking`. With the usable region defaulted to on, they pass except `TestNew`. Both lists agree with the implementer's.

**Not pinned; proposed tests:**

1. `TestAllocateQueueNodeFilterUnschedulableJobCache` — R1 with a real `JobCache`.
2. `TestAllocateQueueNodeFilterNomination` — R2, and nominated nodes the queue cannot use.
3. `BenchmarkAllocateWithHyperNodeSearch` rows `anti-affinity/peers=64` and `peers=512` — R3.
4. `TestAllocateUsableRegionJobOrder` — two jobs that exclude each other in both orders; pins S1.
5. `TestAllocateUsableRegionElasticLeftovers` — S2.
6. `TestAllocateAfterPlacementAcrossZones` rows: elastic with the minimum met, rack SubGroups, hard tier 3, no region, with the record on the PodGroup.
7. `TestAllocateUsableRegionScaleUp` — the only free node is in the occupied zone; a free zone exists.
8. `TestAllocateUsableRegionTwoSources` — terms for two applications at two tiers, through the action.
9. `TestAllocateUsableRegionRandomPlacement` — seeded: a job alone gets the same nodes or more pods, and an independent check of every placement.
10. `TestAllocateUsableRegionSummaryWithOtherPlugins` and `…PodReasons` — S4, S5.
11. `TestAllocateUsableRegionReload` and `TestAllocateQueueNodeFilterReload` — one `Action` over sessions.
12. `TestUsableRegionIrregularTopologyLog` — once per change, if S8 is changed.
13. `TestAllocateQueueNodeFilterQueuesWithoutFilter` — differential over the benchmark cases: identical but for the filter calls.
14. `TestAllocateQueueNodeFilterCallCounts` — once per queue and HyperNode in a session, with several jobs.
15. `TestAllocateQueueNodeFilterPodReasons` and `…PlacementRecord`.
16. `TestHyperNodeOrderFn` row with pipelined tasks on the nodes given (the implementer's gap).

## 7. Before/after matrix

| Dimension | P7a | P7b, argument off | P7b, argument on | P8, argument off | P8, argument on |
|---|---|---|---|---|---|
| API and configuration (static) | none | `api.JobNodeFilterFn`, `Session.AddJobNodeFilterFn`, `JobNodeFilterFn`, `JobNodeFilterEnabled`, `HyperNodeGradientStats.NodeFilter`, `HyperNodeIndex.HasOverlappingNodes`, `Recorder.SaveJobPlacement`; plugin argument. No CRD or chart change | a job filter is asked only while the plugin's `enableHyperNodeGradient` is on | `conf.EnableHyperNodeQueueNodeFilterKey` | — |
| Defaulting, validation (test; the missing log is static) | — | off | read at session open; non-boolean is off with a warning; no log when it changes | off | read at every `Execute`; a change is logged at V(3) |
| Placement (test) | identical | identical | §2 | identical | §3 |
| Pod reasons, conditions, events (test) | identical | identical | S4, S5; event text follows | identical | S9 |
| Metrics (static) | identical | identical | no new metric; more e2e samples for jobs that gain; fewer cache skips | identical | no new metric; fewer samples from trials |
| Logs (static, test) | none | none | V(4) per job for excluded HyperNodes; error per session on irregular topology; error per call for a bad filter answer | "Search options … changed" gains a field | — |
| Cache records, wake-ups (test) | identical | identical | S3: no missed wake-up, no saving | identical | S10, R1 |
| Nomination (test) | identical | identical | nodes must be usable; HyperNode check by name as before | identical | nodes must be usable by the queue; R2 |
| preempt, reclaim, gang actions (static; their suites pass with either argument forced) | identical | identical | still by name: no room is made for a job across domains; per-pod preempt can still nominate into an excluded domain, which allocate now ignores | identical | gang actions do not ask the queue filter |
| Rollout (test) | — | — | Pending jobs are placed in the next session; Running pods untouched; no state kept between sessions | — | no state kept |
| Turning off, downgrade (test) | — | — | strict gang: one pod missing is placed, pods missing in two domains are not; elastic with minimum met: placed; scale-up into a free domain: placed; never into the excluded zone | — | nothing persists |
| Restart (test) | — | — | record is derived from the running pods; a stale coarse record without pods does not block peers | — | — |
| Performance (test) | counts identical | identical | R3; +32% task attempts where it differs | identical | −42% task attempts; filter calls ×2.1; faster in my rows (50 → 33 ms) |
| Older binary (test) | — | ignores the key | — | ignores the key | — |
| Third-party plugins (static, test) | a `HyperNodeOrderFn` caller that passes fewer nodes gets another score from network-topology-aware | a gradient callback that returns unconstrained is unaffected (my probe registers one) | gradients intersect as before | queue filter contract, §1 | a queue filter is called about 2× as often |

## 8. Kind plan

Cluster: 8 workers. Six carry `zone` A, B, C and `rack` labels (two racks of one node per zone), with HyperNodes for racks (tier 1), zones (tier 2) and a region (tier 3). Two spare workers form zone D for scale-up, or get node-group labels for P8. Every node advertises `example.com/card: 8`; job pods request 6, so a node holds one. Scheduler tiers: gang; predicates, network-topology-aware, group-topology-affinity (gradient and order enabled).

```yaml
# anchor: occupies zone A
kind: PodGroup
metadata: {name: anchor, labels: {app: inference}}
spec: {minMember: 1, queue: default}
---
# job: must stay out of the zones of the application
kind: PodGroup
metadata: {name: x, labels: {app: inference}}
spec:
  minMember: 4
  topologyAffinity:
    podGroupAntiAffinity:
      required:
      - podGroupSelector: {matchLabels: {app: inference}}
        topologyTier: 2
  # K1 adds four single-pod SubGroups with networkTopology {mode: hard, highestTierAllowed: 1}
```

| # | Scenario | Observe before (argument off) | Observe after (argument on) |
|---|---|---|---|
| K1 | HB1 as reported, then HB2 (no SubGroups), HB3 (`networkTopology` hard tier 3), no region | Pending, `2/4` or `4/4 tasks in gang unschedulable`, `(1 podGroupAntiAffinity)` | 4 Running on B and C, none on A; `partly excluded by podGroupAntiAffinity`; annotation `region`; without a region record what the annotation holds (S6) |
| K2 | Controls: hard tier 2; five pods | Pending | Pending, with the new texts |
| K3 | X (4 pods) and Y (2 pods), both with the term; create X first, then the reverse | X Pending, Y Running | X first: X Running, Y Pending with `0/11 … excluded`; Y first: as before (S1) |
| K4 | Switch by ConfigMap, no restart: X Pending and Z Running, turn on | — | X Running within a few cycles; Z untouched |
| K5 | After K4 turn off. Delete one pod of X; then one pod in B and one in C; repeat with `minAvailable: 2` | — | one pod: Running; two pods, strict: Pending as before the fix; two pods, minimum met: Running |
| K6 | Argument off, X across B and C, scale from 4 to 6 with zone D free; then with only a node of A free | — | pods on D; never on A |
| K7 | Restart the scheduler with the argument on, then recreate a pod; patch `status.nominatedNodeName` of gated pods to the free node of A | — | record kept; no pod on A; pods keep the nomination (item 6 of §5) |
| K8 | P8: queue with `affinity.nodeGroupAffinity` to group `team`; rack 1 is fuller and of group `other`, rack 2 of `team`; hard tier-1 job | job on rack 2 after a trial in rack 1 (`0/0 nodes are unavailable`) | job on rack 2; summary `(1 excluded by queueNodeFilter)`; no trial in rack 1 |
| K9 | P8, placement change: the second row of `TestAllocateQueueNodeFilterInRanking` | rack 0 | rack 1 |
| K10 | P8 with `UnschedulableJobCache`: the R1 layout; delete the two pods on the queue's nodes of rack 0 | Running in two cycles | Pending until the cache's maximum skip time; with `hyperNodeFitBoundEnable` Running in two cycles |

K1 (with K4 and K5), K3 and K10 matter most.

## 9. Unverified risks

- **No Kind.** Binding, API writes, event aggregation and the real cache across cycles are not observed.
- **R2 over sessions** is argued statically. A real gang preemption that nominates into a HyperNode was not staged.
- **R3 beyond 75 peers**, and for jobs that fit nowhere, is extrapolated.
- **Irregular topologies.** Off-equivalence and the fallback are static plus one log check; the path is not deterministic in BEFORE.
- **Node sampling.** No HyperNode has more than 4 nodes in the random runs or more than 1,024 in the cost runs; the sampling target is taken from all nodes as before (static).
- **network-topology-aware over fewer nodes.** Scores with pipelined or evicted tasks on the nodes given are not tested; they differ from the kept status by construction (static).
- **Deferred reconcile.** A peer whose pods cannot be mapped to the topology keeps its record, and a coarse record then marks every domain under it as occupied (static). I tested only the record without pods.
- **Other actions.** preempt, reclaim, gangpreempt and gangreclaim are covered by their own suites with the arguments forced, not by scenarios of mine.
- **A queue filter that breaks its contract** (§1) is not tested.
- **DRA, sharding, PVCs** are covered only by the in-repo suites.
- **Cluster autoscaler** reaction to S4 and S9 is not observed.
- **Callers outside the repository** of `HyperNodeOrderFn`, and tools that match the old summary text.

## Run record

- **Worktrees.** Four detached worktrees at the tags and one at `890e098e9`, under `<workspace>/.015-p7-regress-scratch/`, created with `git -C volcano worktree add --detach`. `TMPDIR` and `GOTMPDIR` pointed into that directory. All five and the directory are removed; `git worktree list` shows none of mine. No existing worktree, branch or task file was changed except this report.
- **Probe files**, in `pkg/scheduler/actions/allocate` of my worktrees only: `zz_p7_probe_test.go` (generator and trace, all trees), `zz_p7_targeted_test.go` (targeted cases, values, reload, churn, cost; all trees), `zz_p7_repro_test.go`, `zz_p7_r1variants_test.go`, `zz_p7_repro_cost_test.go` (P8 and the rebased tip). Copies, the analysis scripts and the result summaries are in the session folder, `files/015-p7-regress-evidence/`.
- **Commands.**
  - `go test -c` per tree, then `P7_OUT=… P7_FAMILY=mix|aa|multi|queue P7_FIRST=… P7_COUNT=700 [P7_CACHE=1] [P7_USABLE=1] [P7_QNF=1] allocate-<tree>.test -test.run 'TestZZP7Trace$'`, at most four processes at a time, 2,800 sessions per process.
  - `-test.run` of `TestZZP7Targeted`, `TestZZP7Values`, `TestZZP7Reload`, `TestZZP7Churn`, `TestZZP7Queue`, `TestZZP7NominationFallback`, `TestZZP7StaleRecord`, `TestZZP7Cost`.
  - `go test -run 'TestP8Repro' -v`; `P7_KEYS=… go test -run TestZZR1Variants`; `go test -run '^$' -bench BenchmarkP7bReproUsableRegionPeers -benchtime=3x`.
  - `tools/go-test-with-options.sh <worktree> 'queueNodeFilter: true' -p 2 -count=1 ./pkg/scheduler/actions/... ./pkg/scheduler/framework/ <three plugin packages>`; the same packages with a `-overlay` that defaults the usable region to on.
  - Analysis through `uv run --no-project python`.
- **Counts.**
  - First generator: 176,400 sessions for off-equivalence and 341,600 for a first pass of the other comparisons.
  - Second generator: 481,600 sessions (BEFORE ×3 plus one with the keys; P7a ×2 plus keys; P7b ×2, usable, P8 key; P8 ×2, usable, queue, both; cache off ×4 trees).
  - Targeted: 37 cases × 2 × 4 trees; reload 7,776 sessions; churn 5,400; cost about 400.
- **Problems.**
  - The mock cache blocks after 100 events, which hung three cost runs; I killed them by PID and cut the rows.
  - The first version of the placement check flagged legal placements (terms at different tiers, pipelined pods on releasing nodes, overlapping HyperNodes); the numbers in this report use the corrected check and exclude irregular topologies.
  - Timings within one process drift upward with the sessions it has run; BEFORE with the ignored key is the control.
- **Not done.** No Kind, docker, helm, push, issue or PR.
