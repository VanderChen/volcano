<!-- 子代理 p4-regression-review（general-purpose 类型，agent 1a995e3c）的报告，逐字保存。评审对象：c17f6bf96（改前）对 f26ba02e9（改后，评审修正之前的 P4 分支头）。 -->

# P4 behaviour and regression analysis — `c17f6bf96` (BEFORE) vs `f26ba02e9` (AFTER)

## Summary

- **Option off:** identical to BEFORE (static and test).
- **Option on, placement:** the same tasks land on the same nodes in every scenario I ran. That is 18,000 on/off comparisons with 0 placement differences, plus 192,546 direct bound-versus-trial checks with 0 violations. My scenarios have at most 4 nodes per rack and 24 per cluster, so this says nothing about HyperNodes above the node-sampling threshold (see §8).
- **Regressions: 2**, both only with the option on and the `UnschedulableJobCache` gate:
  - **R1:** leftover pods of an elastic job are skipped by the cache without ever being tried on their own.
  - **R2 (low):** a job is recorded where it was not, when PrePredicate fails with a non-rejection error.
- **Docs and commit messages:** six statements are wrong or incomplete (§5). One contradicts the guide directly: a pod can go `Unschedulable` → `Schedulable`, and the PodGroup count can go down (`2/2` → `1/2`).
- **Author decisions:** all are conservative (they fall back to the trial). Mutating two of them (cluster-top bounded, no cap at the pending pods) changed neither placement nor soundness.
- **Worktree moved under me:** `/tmp/vc015-gates` was checked out to a rebuilt series from 18:45 UTC (tip `ea53c5d47`). All my tests ran on my own worktrees at the fixed commits, and I read the P4 code before the move. On `ea53c5d47`, R1 no longer reproduces; R2 and the flip still do. I ran only those three reproductions there, not the full probes.

## 1. Option off: BEFORE vs AFTER

**(static)** Everything new is behind `alloc.options.fitBound`, except:
- the `demand` field copied by worksheet clones (nil when off);
- `alloc.leftOutTasks = nil` assignments;
- `noteLeftOutByMinResource`, which returns at its first condition;
- `withLeftOutByMinResource`, which returns its input for an empty set;
- gang's extra `AddSubJobMinTasksFn` map entry and the session map;
- `PriorityQueue.All` (unused when off);
- the V(3) record "Search options of the allocate action changed", which gains `hyperNodeFitBound=false`.

**(test)** One probe file, identical in both trees, ran 3,000 random scenarios in three variants, each with the cache gate on and off. The variants were: no option (with distinct node and HyperNode scores from a probe plugin, so nothing ties), tie-break, and tie-break plus rank-verify. Each trace holds placement (`task=status@node`, including Pipelined), callback counts, recorded cache rejections, PodGroup conditions after close, `FitError()` and each task's reason and message.

| Comparison | Result |
|---|---|
| BEFORE vs AFTER, gate on (9,000 runs, 178,680 lines) | identical after normalisation; 19 blocks differ raw |
| BEFORE vs AFTER, gate off (9,000 runs) | identical after normalisation; 17 blocks differ raw |
| AFTER vs AFTER (stability) | 18 blocks differ raw, 0 after normalisation |
| BEFORE with the unknown key set (1,500 comparisons) | 0 differ after normalisation; the key appears nowhere in BEFORE |
| Reload: session with option X, then Y, same `Action`, against a reference (800 comparisons) | 0 differ |
| Argument values | `true`/`"true"` on; `false`/`"false"`/`"yes"`/`1`/`nil` off |

The raw differences are baseline nondeterminism: when a node lacks several scalar resources, `WrapInsufficientResourceReason` reports `resources[0]`, and the order comes from map iteration. The normalisation sums the non-CPU, non-memory "Insufficient" counts.

## 2. Option on vs off on AFTER

**(test)** 6,000 seeds with the tie-break on both sides, with and without rank-verify, gate on. Another 3,000 seeds ran without the tie-break option, using distinct scores.

The generator draws:
- 1–2 zones, 1–3 racks each, 2–4 nodes per rack;
- occupancy per node, memory-tight nodes, terminating pods (Releasing);
- an extended resource and a pod-count limit of 1–3;
- rack taints and labels, with selectors and tolerations on the pods;
- 1–6 tasks (up to 10 with SubGroups), two sizes, init containers larger than the containers;
- minAvailable below, at and above the task count; running tasks; minResources on or off;
- a gated task (external or Volcano gate) and a best-effort task;
- a second job (rack gang, or a job without topology);
- job kinds: hard tier 1, hard tier 2, SubGroups in racks of a zone, SubGroups without topology, SubGroups in racks with no job topology, soft topology;
- tier layouts: default, no gang, a permit voter before gang, a permit voter in gang's tier, an abstaining voter before gang, gang with pipelined disabled, proportion with a queue capability.

| | tie vs tie+fit | tie+rank vs all |
|---|---|---|
| Scenarios | 6,000 | 6,000 |
| Bound left a HyperNode out | 1,654 | 1,524 |
| **Placement differs** | **0** | **0** |
| Callback counts higher with on | never | never |
| taskAttempts (sum) | 40,188 → 33,831 | 29,916 → 24,111 |
| predicates (sum) | 82,581 → 79,508 | 59,813 → 56,948 |
| allocates (sum) | 68,458 → 66,577 | 25,627 → 23,880 |
| hyperNodeOrders | equal in all | equal in all |
| Pods `Schedulable` → `Unschedulable` | 403 | 403 |
| Pods `Unschedulable` (waits for release) → `Schedulable` | 5 | 2 |
| Pod message: node reasons → bound sentence | 598 | 601 |
| Pod message: summary only → bound sentence | 28 | 28 |
| Pod message: node reasons → summary only | 650 | 650 |
| Pod message: "waits for release" → summary only | 11 | 11 |
| Pod message: another node in "can possibly be assigned" | 18 | 14 |
| PodGroup condition differs | 397 | 388 |
| … same HyperNode named | 346 | 337 |
| … another HyperNode named | 0 | 0 |
| … HyperNode reason only with on | 20 | 20 |
| … more tasks counted unschedulable | 183 | 183 |
| … fewer tasks counted unschedulable | 2 | 2 |
| Cache: job recorded on one side only | 0 | 0 |
| Cache: recorded both, identical | 856 | 737 |
| Cache: recorded both, content differs | 1,474 | 1,293 |
| Cache: resource-fit loses its node keys | 1,314 | 1,133 |
| Cache: resource-fit names more tasks | 760 | 719 |
| Cache: another plugin's rejection only with off | 49 | 49 |

Without the tie-break option: 3,000 scenarios in each mode, the bound left a HyperNode out in 803 and 739, placement differs in 0.

**Direct soundness (test).** Over 10,000 seeds, before and after the action ran, for every (subJob, HyperNode) pair I called `ruledOutByResources` and then ran the trial with the option off.

| Pairs | Ruled out | Trial accepted | Failed, not ruled out | needed > 1 | Ruled out but accepted | Accepted below `SubJobPlacementLowerBound` |
|---|---|---|---|---|---|---|
| 192,546 | 38,750 | 112,320 | 41,476 | 73,624 | 0 | 0 |

**Probe sensitivity (test).** Mutants of AFTER, checked by the soundness test (1,500 seeds) and the placement differential (750 seeds per mode):

| Mutant | Soundness violations | Placement differs |
|---|---|---|
| `needed + 1` | 1,124 | 55 / 55 |
| `node.Idle` instead of `FutureIdle()` | 255 | 17 / 17 |
| gang's count ignores waiting tasks | 8 | 0 |
| pipelined bound taken over all tiers | 726 | 7 / 7 |
| one copy fewer per node | 8,791 | 393 / 395 |
| step = first | 0 | 0 (not killed by my probes) |
| cluster-top bounded | 0 | 0 |
| no cap at the number of pending tasks | 0 | 0 |
| gated tasks bounded | 0 | 0 (my probe does not observe gate-removal requests) |

**In-repo suite with the option forced on (test).** With `fitBound: true` forced for `./pkg/scheduler/actions/allocate/`, 56 (sub)tests fail, all of these kinds:
- `TestParseArgs` (defaults);
- tests that need an off side: `TestAllocateFitBound*`, the `fitBound=false` rows of `TestAllocateForJobFitErrors`, one row of `TestAllocateForJobCallbacks`;
- two subtests of `TestAllocateRankVerifyLeftoverTasks`, which fail on the approved text changes.

No older placement test fails (allocate tables, topology, nomination, DRA, shard). With rank-verify and tie-break also forced, the extra failures over forcing those two alone are the same set.

## 3. Before/after matrix

| Dimension | Off | On |
|---|---|---|
| API and config (static) | No change | New argument `hyperNodeFitBoundEnable`; new `api.SubJobMinTasksFn`, `Session.AddSubJobMinTasksFn`, `Session.SubJobPlacementLowerBound`, `PriorityQueue.All`, `conf.EnableHyperNodeFitBoundKey`. All additive; no CRD or chart change. |
| Defaulting, validation (test) | Off by default | A non-boolean value is off with a warning; the key is re-read every session. |
| Scheduling outcome (test) | Identical | Same placement in all runs. Soft-topology jobs are in scope: they are converted to hard at the cluster tier and searched HyperNode by HyperNode. |
| Pod reason and message (test) | Identical | See §2. Only the first pod of the unit carries the sentence; other pods of a left-out HyperNode fall back to the job summary. |
| PodGroup condition, events (test, static) | Identical | The `N/M` count goes up in 183 scenarios and down in 2. Event text follows the messages. |
| Metrics (static) | Identical | The three `e2e_job_scheduling_*` metrics get fewer or no samples. `unschedule_task_count` follows `N/M`. |
| Rollout, recovery (test) | — | Toggling between sessions leaves no residue. Records made with either setting stay valid after a switch; a restart drops the in-memory cache. |
| Availability, cache (test) | Identical | The set of recorded jobs is the same in 12,000 comparisons. Records are more conservative for wake-ups (key-less, more tasks named). Exceptions: R1, R2. |
| Cluster autoscaler (static) | — | Usually sees more `Unschedulable` pods of a job; in the release case it sees fewer (§5, first item). |
| Performance (test, small) | Map insert at session open | `fit()` costs about 0.3 µs and 3 allocations per node: 0.27–0.39 ms for 1,000 nodes, 1.4–2.0 ms for 5,000. It exits early once `needed` is reached. |
| Upgrade, downgrade (test, static) | Older binary ignores the key | A plugin that registers ready or pipelined without declaring can only raise the ready bound, and makes the pipelined bound 1 if it sits alone in an earlier tier. The extender registers only JobReady. sla or tdm in gang's tier leave gang's count in force. |
| Other actions (static) | Identical | preempt skips network-topology jobs. reclaim, gangpreempt and gangreclaim read `NodesFitErrors` only to drop unresolvable nodes; for a left-out last HyperNode they re-run predicates there. Same victims expected; not tested. |
| Elastic jobs, scale-up (test) | Identical | needed is 1; a HyperNode is left out only when no pending pod fits a node. Placement is the same (419 scenarios with running tasks). See R1. |
| SubGroups (test) | Identical | needed is per SubGroup; 2,487 scenarios, same placement. |
| Gates (test, static) | Identical | The Volcano gate disables the bound for the unit, so gate removal is still requested. Externally gated pods are not in the worksheet. |
| Extended resources, pod limit (test) | Identical | Both are counted; `pods` is a scalar and can be named ("Insufficient pods"). |
| DRA (test, forced suite only) | Identical | Claims are not counted (looser bound). In-repo DRA tests pass with the option forced. |
| Queue overuse (test) | Identical | A queue that is overused before the job is unchanged. A queue without room for a pod (proportion capability) now reports the resource sentence where no node reason was shown (20 scenarios). |

## 4. Classification of differences

**Intended, approved:**
- left-out HyperNodes are not tried;
- the bound sentence on the first pod;
- `Schedulable` → `Unschedulable`;
- "last by name" preserved (0 violations);
- other predicate reasons not reported;
- fewer e2e samples;
- key-less resource-fit rejection naming all pending pods;
- needed is 1 without gang, or with a voter in an earlier tier.

**Intended, author decision — needs sign-off:**
- the exemptions: cluster top, no nodes, gate, more than 16 sizes, nodes hold all pending pods;
- a job with no rejection stays unrecorded;
- the sentence is shown even when the queue would not admit the pod;
- the left-out record replaces taint, affinity and queue-quota rejections of that HyperNode (sound: the bound holds regardless of them);
- jobs with PodGroup anti-affinity are in scope;
- `unschedule_task_count` changes;
- reclaim and the gang actions lose the unresolvable-node pre-filter for a left-out last HyperNode.

**Regressions:** R1 and R2 below.

### R1 — leftover pods of an elastic job are skipped without being tried

**(test)** A left-out HyperNode names every pending pod of the unit. When the unit is then placed in another HyperNode and the left-out one stays reachable, that rejection is adopted through `recordAllowedCandidateRejections`. If the remaining pods are not retried in the same session (the queue is overused after the gang), the next session skips them through `Skip.Tasks`. They stay skipped until a pod release, a node event, or the watchdog (5 minutes by default). Without the option only the pod that failed in the trial is named, and it has been placed. With rank-verify the same happens when the left-out rack ranks before the winner (test, by forcing its score).

Reproduction, passes on `f26ba02e9` using only in-repo helpers and in-tree plugins:

```go
func TestP4ReproLeftoverPodsSuppressed(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	const third = searchTestJob + "-task-2"
	placedInSecondSession := map[bool]map[string]string{}
	skippedInSecondSession := map[bool]int{}
	for _, fitBound := range []bool{false, true} {
		tree := newRackTree([]int{2}, 3, fitTestNodeResources())
		podGroup := util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
			schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier)
		_, pods := searchTestRackJob(4, api.BuildResourceList("4", "1Gi"))
		pods = append(pods, searchTestOccupants(0, 0, []int{4, 4, 8})...) // room for two pods
		pods = append(pods, searchTestOccupants(0, 1, []int{4, 6, 6})...) // room for one pod
		schedulerCache := newTieTestCache(t, tree, []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()}, pods)
		queue := func(version, cpu, memory, pods string) *schedulingv1beta1.Queue {
			q := util.BuildQueue(searchTestQueue, 1, api.BuildResourceList(cpu, memory, api.ScalarResource{Name: "pods", Value: pods}))
			q.ResourceVersion = version
			return q
		}
		// The six running pods use 32 CPUs and 32Gi; the gang adds 8 CPUs and 2Gi.
		limited, raised := queue("2", "40", "34Gi", "8"), queue("3", "48", "40Gi", "10")
		schedulerCache.UpdateQueueV1beta1(util.BuildQueue(searchTestQueue, 1, nil), limited)
		uthelper.RegisterPlugins(map[string]framework.PluginBuilder{proportion.PluginName: proportion.New})
		tiers := searchTestTiers()
		enabled := ptr.To(true)
		tiers[1].Plugins = append(tiers[1].Plugins, conf.PluginOption{
			Name: proportion.PluginName, EnabledQueueOrder: enabled, EnabledAllocatable: enabled, EnabledOverused: enabled,
		})
		jobCache := unschedulable.NewJobCache(0)
		conf.EnabledActionMap = map[string]bool{"allocate": true}
		action := New()

		ssn := framework.OpenSession(schedulerCache, tiers, searchConfiguration(fitTestOptions(fitBound)...), framework.WithUnschedulableJobCache(jobCache))
		action.Execute(ssn)
		require.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), 2, "the gang is placed")
		require.True(t, ssn.Overused(ssn.Queues[api.QueueID(searchTestQueue)]), "the queue is overused after the gang")
		framework.CloseSession(ssn)

		// No pod or node changes. The resource rejection does not subscribe to queues.
		schedulerCache.UpdateQueueV1beta1(limited, raised)
		jobCache.OnEvent(fwk.ClusterEvent{Resource: unschedulable.QueueEvent, ActionType: fwk.Update}, limited, raised)

		ssn = framework.OpenSession(schedulerCache, tiers, searchConfiguration(fitTestOptions(fitBound)...), framework.WithUnschedulableJobCache(jobCache))
		skippedInSecondSession[fitBound] = len(ssn.Jobs[searchTestJobID()].Skip.Tasks)
		action.Execute(ssn)
		placedInSecondSession[fitBound] = placedNodes(ssn.Jobs[searchTestJobID()])
		framework.CloseSession(ssn)
		framework.CleanupPluginBuilders()
	}
	assert.Equal(t, rackTreeNode(0, 1, 0), placedInSecondSession[false][third], "without the fit bound the third pod is placed")
	assert.Equal(t, 1, skippedInSecondSession[false])
	assert.NotContains(t, placedInSecondSession[true], third) // the regression
	assert.Equal(t, 4, skippedInSecondSession[true])
}
```

Suggested fix: record the pods of left-out HyperNodes only when the search ends without placing the unit. A unit that is placed should adopt nothing from them; its remaining pods either leave their own rejections in the same session or stay unrecorded, as without the option. The rebuilt series does this.

### R2 (low) — job recorded where it was not

**(test)** When PrePredicate fails with an error that is not a `*api.PrePredicateError`, the trials leave no rejection and the job is not recorded. The predicates plugin returns such an error for a PreFilter status other than Unschedulable. With the option, a left-out rack adds a rejection, so the job is cached with resource-only wake-ups even though another rack has room once the error clears.

```go
type p4ReproBroken struct{}

func (p4ReproBroken) Name() string { return "p4-repro-broken" }
func (p4ReproBroken) OnSessionOpen(ssn *framework.Session) {
	ssn.AddPrePredicateFn("p4-repro-broken", func(*api.TaskInfo) error { return errors.New("internal error") })
}
func (p4ReproBroken) OnSessionClose(*framework.Session) {}

func TestP4ReproRecordedWhereItWasNot(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	recorded := map[bool]bool{}
	for _, fitBound := range []bool{false, true} {
		tree := newRackTree([]int{2}, 3, fitTestNodeResources())
		podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
		pods = append(pods, searchTestOccupants(0, 0, []int{4, 6, 6})...) // room for one pod; the other rack is empty
		tiers := searchTestTiers()
		tiers[1].Plugins = append([]conf.PluginOption{{Name: "p4-repro-broken", EnabledPredicate: ptr.To(true)}}, tiers[1].Plugins...)
		unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
		fixture := searchFixture{
			tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods, tiers: tiers,
			plugins:        map[string]framework.PluginBuilder{"p4-repro-broken": func(framework.Arguments) framework.Plugin { return p4ReproBroken{} }},
			sessionOptions: []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulableJobs)},
		}
		_, closeSession := fixture.run(&searchCallbacks{}, fitTestOptions(fitBound)...)
		closeSession()
		_, recorded[fitBound] = unschedulableJobs.recorded[searchTestJobID()]
	}
	assert.False(t, recorded[false])
	assert.True(t, recorded[true]) // the regression
}
```

Suggested fix: under the option, call `ssn.MarkJobUncacheable(job.UID)` in allocate when `PrePredicateFn` returns an error that is not a rejection. Doing it unconditionally in the framework would change option-off behaviour and needs sign-off.

## 5. Guide notes and commit messages against observations

1. **Guide, "No pod is placed and released…".** The claims "`2/2` instead of `1/2`" and "a cluster autoscaler … then sees every pod" do not always hold. A pod that waited for released resources in the trial of the left-out last rack was `Unschedulable`; it now keeps `Schedulable` from an earlier tried rack, and the PodGroup reports `1/2` where it reported `2/2`. This follows the approved "LastTransaction untouched" rule, but the note states the opposite direction only.
   - (test) `TestP4ReproUnschedulableBecomesSchedulable`: two racks; pod 1 selects the last rack; the first rack is empty; the last rack has room for one pod behind a terminating pod. It asserts reason `Unschedulable` → `Schedulable` and `2/2` → `1/2`.
   - Missing as well: pods that waited for release in a left-out HyperNode lose the "can possibly be assigned … once resource is released" message (11 pods).
2. **Guide, "A job without network topology and without SubGroups is not affected".** Wrong for jobs with PodGroup anti-affinity (test). With a required term the report changes from "1 Schedulable, 1 Unschedulable" to "2 Unschedulable … resources fit at most 1 of 2"; with a preferred term taskAttempts drop from 6 to 2 with the same placement. The brief's statement that such jobs do not reach `trySubJobInHyperNode` has the same gap.
3. **Guide, "The pods are placed on the same nodes".** Holds in my runs, but:
   - (static) a HyperNode with more nodes than the scheduler evaluates per pod uses a rotating start index (`lastProcessedNodeIndex`) that skipped trials no longer advance, so node choice inside it can differ;
   - with the cache, R1 changes when leftover pods are placed.
4. **Guide, cache note.** It does not say:
   - other rejections of a left-out HyperNode (taints, affinity, queue quota) are not recorded;
   - the job's resource rejection loses its node keys;
   - the consequences in R1 and R2.
5. **Guide, needed number.**
   - "less the pods that are placed already" omits waiting pods and pending pods without requests;
   - it does not say the number is 1 when gang's ready or pipelined function is disabled;
   - `unschedule_task_count` is not listed with the metrics;
   - the sentence can name `pods`;
   - the sentence is reported even when the queue has no room for the pod.
6. **Commit `3766b01b4`.** "a plugin in that tier that declares nothing makes the bound 0" contradicts the code and `TestSubJobPlacementLowerBound` ("another plugin votes in the same tier"). The bound is 0 only when no plugin of that tier declares.

The messages of `8d93bd7a7`, `a618a8ebd` and `2e9a82353` match what I observed. `a618a8ebd`'s "tasks that would have fit there alone are Unschedulable instead of Schedulable" shares the gap in item 1.

## 6. Regression coverage

**Pinned in-repo:**

| Behaviour | Test |
|---|---|
| Argument parsing | `TestParseArgs` |
| Tier logic of the lower bound | `TestSubJobPlacementLowerBound` |
| Gang's count | `TestSubJobMinTasks` |
| The bound itself, first/step, margins, naming of resources | `TestFitDemand`, `TestFitDemandMatchesResourceCheck` |
| No bound for gates and more than 16 sizes | `TestFitDemandWithoutBound` |
| Reasons, last-by-name, with and without rank-verify | `TestAllocateForJobFitErrors` |
| Trial counts | `TestAllocateForJobCallbacks` |
| Exemptions | `TestAllocateFitBoundLeavesToTrial` |
| needed for gang, elastic, running and SubGroup jobs | `TestAllocateFitBoundNeededTasks` |
| Placement on the benchmark workloads | `TestAllocateFitBoundPlacesTheSame` |
| Cache records, including the total-resource case | `TestAllocateFitBoundUnschedulableJobCache` |
| No gang | `TestAllocateForJobWithoutJobReadyPlugin` |

**Not pinned; proposed tests:**

1. `TestAllocateFitBoundLeftoverTasksAcrossSessions` — the R1 scenario with a real `JobCache`; assert the third pod is placed in the second session with and without the option.
2. `TestAllocateFitBoundPrePredicateError` — the R2 scenario; assert the job is not recorded.
3. `TestAllocateFitBoundWaitingTaskReasons` — the flip scenario; pin the reason and the `N/M` count, whichever is decided.
4. `TestAllocateFitBoundRandomPlacement` — a seeded property test over mixed sizes, init containers, extended resources, pod limit and releasing pods; assert equal placement with the tie-break, and "ruled out ⇒ trial fails" directly.
5. `TestAllocateFitBoundPipelinedJob` — a rack that holds the gang only through releasing resources is tried, and the job is pipelined on the same nodes.
6. `TestAllocateFitBoundPluginTiers` — end to end: a voter in gang's tier keeps gang's count; an abstaining voter in an earlier tier and gang with pipelined disabled give 1.
7. `TestAllocateFitBoundAntiAffinityAndSoftTopology` — both job kinds are searched by HyperNode and placed the same.
8. `TestAllocateFitBoundQueueWithoutRoom` — proportion capability; pin the reported reason and the recorded rejections.
9. `TestAllocateFitBoundReload` — the same `Action` over sessions with the option toggled.
10. A metrics assertion for `unschedule_task_count` and the e2e metrics.

## 7. Kind

The coordinator's observations in `compare.txt` agree with mine:
- `fits`: same racks.
- `short`: `1/2` → `2/2`, the sentence on `short-worker-0`, rack-c named on both sides, 33 trials → 0.
- `short-mixed`: rack-c is tried and its taint reason shown, while worker-0 loses `Schedulable` from rack-b.
- `no-gang`: "0 of 1".
- `cache-short`: woken in 1–2 s.
- `cache-total`: 107 s → 2 s with the option.

Missing scenarios:
- R1: an elastic job in a zone, queue at its capability after the gang, capability raised; measure seconds to the third pod.
- The flip: a terminating pod with a long grace period in the last rack.
- Option toggled by ConfigMap with Pending and Running jobs, and a scheduler restart with the option on.
- A SubGroup job.
- A running job that scales up.
- A pipelined job in a tried rack while others are left out.
- sla before gang, and gang with `enableJobPipelined: false`.
- reclaim or gangpreempt in the same session.
- CPU and memory shortages (the current scenarios use only an extended resource), and a pod-count limit.
- A PodGroup anti-affinity job.
- A scrape of `unschedule_task_count` and the e2e metrics.
- Event and status-patch counts over time on a cluster whose free resources fluctuate.

## 8. Unverified risks

- **Node sampling (static).** HyperNodes above the feasible-node sampling threshold were not tested; node choice inside them can differ (§5, item 3).
- **Large scalar amounts (static, from the rebuilt diff).** Scalar resources at or above 2^53 milli-units (about 8Ti for byte-counted scalars such as ephemeral-storage or huge pages) may round differently in the bound than in the predicate. Not tested by me; the rebuilt series stops counting such resources.
- **Other actions.** Equal victims for reclaim, gangpreempt and gangreclaim are argued statically only.
- **DRA and sharding.** Covered only by the in-repo tests with the option forced.
- **API churn.** The `n of m` in the sentence changes with free resources, so the first pod's condition and the PodGroup message may be patched more often. Not measured.
- **Cluster autoscaler.** Its reaction to the changed reasons was not observed.
- **Pre-existing, same with and without the option.** HyperNode membership changes and a pod turning Terminating do not wake cached jobs; the scalar reason reported for a node is random.
- **R1's practical frequency.** It depends on overuse clearing without pod deletions (queue edits, or pending jobs deleted in another queue); not measured.

## Run record

- **Worktrees.** Two detached worktrees (`f26ba02e9`, `c17f6bf96`) and later one at `ea53c5d47`, created with `git -C /tmp/vc015-gates worktree add --detach`. They were placed under the session folder (`~/.copilot/session-state/<id>/files/p4-reg*`), not `/tmp`, because my operating rules forbid writing under `/tmp`; nothing was created in the workspace. `TMPDIR` and `GOTMPDIR` pointed there for every `go test`. All three worktrees and all scratch files are removed; `git worktree list` shows none of mine.
- **Probe files.** Five `zz_p4_*_test.go` files in `pkg/scheduler/actions/allocate` of my worktrees only: probe (552 lines, both trees), soundness, targeted, reproductions, benchmark. No production file was changed except temporarily for the mutants, each restored with `git checkout`.
- **Commands.**
  - `P4_OUT=… P4_CACHE=0|1 P4_VARIANTS=… P4_FIRST=… P4_COUNT=… go test -p 2 -run 'TestP4Trace$' -count=1 ./pkg/scheduler/actions/allocate/`
  - `P4_SOUND=1 … -run 'TestP4BoundSound$'`
  - `P4_TARGETED=1 … -run 'TestP4…'`
  - `go test -run 'TestP4Repro'`
  - `GOMAXPROCS=2 go test -run '^$' -bench BenchmarkP4Fit -benchtime=200x`
  - `tools/go-test-with-options.sh <worktree> '<options>' -p 2 -count=1 ./pkg/scheduler/actions/allocate/` for three option sets
  - plain `go test` of allocate, framework, gang and util on AFTER (all pass)
  - analysis scripts through `uv run --no-project python`
- **Counts.**
  - Off-equivalence: 18,000 sessions per tree.
  - On/off: 24,000 sessions with the tie-break, 12,000 without.
  - Soundness: 20,000 sessions.
  - Reload: 3,200 sessions.
  - Mutants: 12 runs.
- **Memory.** Sessions leak about 1 MB each in a test process, so runs were chunked to at most 3,000 sessions after one 9,000-session process reached 8.7 GB. An initial `ulimit -v 16000000` made the Go runtime fail and was dropped.
- **Not done.** No Kind, docker, push, issue or PR. No writes to the read-only trees or the task folder.
