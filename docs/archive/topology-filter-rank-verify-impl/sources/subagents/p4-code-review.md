<!-- Report of the subagent p4-code-review (code-review type; it did not author the code and changed no file), pass 1, on c17f6bf96..f26ba02e9. Saved verbatim by the coordinator. Dispositions are in PROPOSAL_COMMIT.md §6.5. -->

# P4 code review: `c17f6bf96..f26ba02e9` (hyperNodeFitBoundEnable)

**Summary**
- **Option off:** identical to `c17f6bf96` by reading; every new path is behind `options.fitBound` or a nil `demand`/`leftOutTasks`. The four packages pass at the tip.
- **Bound safety:** not safe in one case. `copiesByResource` loses its 0.5 margin to float rounding for byte-valued scalar resources above about 4.1 TiB, and a gang that fits is left out (Issue 1, reproduced end to end).
- **Needed count:** `SubJobPlacementLowerBound` is consistent with `JobReady`/`JobPipelined`/`SubJobReady`/`SubJobPipelined` and with gang, sla, tdm and extender. I found no configuration that accepts a trial with fewer than `needed` tasks.
- **Main other risk:** with the unschedulable job cache, a left-out candidate that loses to a winner flags the surplus tasks of an elastic job as skipped for the next session (Issue 2).
- **Tests:** stable over 3 runs and race-clean, but 12 of my 16 extra mutants are non-equivalent survivors (Issue 3).

## Issue 1: the bound undercounts large byte-valued resources and rules out a HyperNode the gang fits
**File** `pkg/scheduler/actions/allocate/fit_bound.go:48-54, 355-368`
**Severity** must-fix

**Problem** `math.Ceil((available - first + fitMargin) / step)` relies on the `+0.5` surviving. Scalar resources are stored in milli-units, so once `available - first >= 2^52` (4.5e15 milli, about 4.1 TiB) the 0.5 is rounded away. When the remainder is an exact multiple of the request, the result is one copy too few. This affects `ephemeral-storage`, `hugepages-*` and extended resources expressed in bytes. The `fitMargin` comment ("the wider margin keeps rounding … from counting a task less") is wrong for these values, which refutes decision (b). The trigger is narrow, but it breaks the "never smaller" contract.

**Evidence** (run)

| Node free / per-task request | Bound | Resource check places |
|---|---|---|
| ephemeral-storage 8Ti / 1Ti | 7 | 8 |
| ephemeral-storage 10T / 500G | 19 | 20 |
| hugepages-1Gi 6144Gi / 512Gi | 11 | 12 |
| example.com/bytes 16Ti / 4Ti | 3 | 4 |
| ephemeral-storage 6Ti/2Ti, 5Ti/1Ti, 4Ti/1Ti | equal | equal |

End to end: one rack with one node (64 CPU, 256Gi, 8Ti ephemeral-storage), `searchTestRackJob(8, …)` with 1 CPU / 1Gi / 1Ti per task. With the option off, 8 of 8 are placed. With it on, 0 of 8 are placed and the job reports `In hyperNode zone-0-rack-0: resources fit at most 7 of 8 required pods: Insufficient ephemeral-storage.`

```go
allocatable := api.BuildResourceList("64", "256Gi", api.ScalarResource{Name: "pods", Value: "110"},
    api.ScalarResource{Name: "ephemeral-storage", Value: "8Ti"})
pending := fitTestTasks("task", 8, api.BuildResourceList("1", "1Gi",
    api.ScalarResource{Name: "ephemeral-storage", Value: "1Ti"}))
bound, short := fitTestDemand(pending).fit([]*api.NodeInfo{fitTestNode(t, "a", allocatable)}, 8)
// bound == 7, short == [ephemeral-storage]; the placedByCheck helper places 8
```

**Suggested fix** Correct the closed form with the check itself, then fix the comment and add the rows above to `TestFitDemandMatchesResourceCheck`. I applied this in my scratch tree and the probes plus all `FitDemand|FitBound` tests passed:

```go
n := int(copies)
for n < limit && first-(available-float64(n)*step) < fitMargin { n++ }
return n
```

## Issue 2: a left-out candidate that loses to a winner flags surplus tasks of an elastic job for skipping
**File** `pkg/scheduler/actions/allocate/fit_bound.go:109`; carried to the session by `recordAllowedCandidateRejections` (called from `adoptJobWinner`/`adoptSubJobWinner` in `allocate.go`)
**Severity** should-fix (follows from the approved "names all pending tasks"; needs a decision)

**Problem** The rejection names every task in the worksheet, but the verdict was computed for the gang count. Once another candidate wins, the rejection is still recorded if the left-out candidate stays reachable. `ComputeSkip` then skips the named surplus tasks next session, although each needs only one pod placed and the left-out HyperNode has room for one. They stay skipped until a resource-fit event wakes the record.

It only matters when the surplus is not searched again in the same session, for example when the queue is overused right after the minimum is committed. The ranked search is not affected.

**Evidence** (run) One zone with two racks of four 8-CPU nodes. Rack-0 has 4, 4, 8, 8 CPUs in use; rack-1 has 4, 6, 6, 8. The job has `minAvailable` 2 of four 4-CPU tasks, hard topology at the zone tier. A test plugin reports the queue overused once two tasks are ready. `UnschedulableJobCache` is on and the search tries all candidates.

| | Recorded `predicates-resource-fit` rejection | Pending tasks `ComputeSkip` skips |
|---|---|---|
| Option off | tasks `[task-1]`, 9 hint keys | 0 of 2 |
| Option on | tasks `[task-0 … task-3]`, no keys | 2 of 2 |

With `hyperNodeRankVerifyEnable`, nothing is recorded in either mode.

**Suggested fix** When a winner is adopted, do not carry the fit-bound rejections of the other candidates, or mark the job uncacheable in that case. Add the scenario to `TestAllocateFitBoundUnschedulableJobCache`.

## Issue 3: non-equivalent mutants that survive the tests
**File** `fit_bound_test.go`, `framework/session_plugins_test.go`
**Severity** should-fix

**Evidence** (run) None of these are in the author's 54. Each survived the full allocate package, or `TestSubJobPlacementLowerBound` for the framework ones.

| Mutant | Why it is not equivalent |
|---|---|
| Bound check moved before `job.ResetSubJobFitErr` (`allocate.go:907-910`) | A left-out HyperNode keeps the fit errors of a sibling tried before it. Not visible for rack-level jobs because `tryJobInHyperNode` resets everything. |
| No de-duplication of `alone` (`fit_bound.go:308`) | Two task sizes short on CPU give `Insufficient cpu, Insufficient cpu`. |
| No de-duplication of `limiting` (`:305`) | Same duplication on the fallback list. |
| `alone` not capped at the tasks of the size (`:281`) | Names `[cpu, memory]` where `[cpu]` is right. |
| `", "` → `"; "` in `fitBoundMessage` (`:167`) | The message is never asserted with two resources. |
| `ready = declared(...)` / `pipelined = declared(...)` instead of `max` (`session_plugins.go:538, 543`) | No test has two declaring plugins. |
| Line 533 removed: SubGroup jobs use the job-level enabled flags | Safety-relevant: with `enabledSubJobReady: false` the real `SubJobReady` accepts any trial. The test helper always sets both flags alike. |
| Message uses `min(needed, tasks)` | No action-level case with more tasks needed than pending. |
| Memory or scalar `first`/`step` taken from the wrong field (`:227, :230`) | Only CPU is varied between `InitResreq` and `Resreq`. |

Removing `w.demand = another.demand` from `ShallowCopyFrom` and widening the first-copy comparison also survived; I judge both equivalent.

I wrote three tests that pass on the real code and kill the first five mutants:
- **Sibling reset:** a SubGroup of size 2 limited to a rack inside a job limited to a zone; tasks of 6 and 4 CPU; rack-0 in use 2, 6, 6, 8 (tried), rack-1 in use 4, 6, 6, 6 (left out). Assert task-1's message does not mention `zone-0-rack-0` and `job.FitError()` contains exactly one `In hyperNode`.
- **Shared resource named once:** `fit` and `fitBoundMessage` with 2×4-CPU plus 2×3-CPU tasks on one 4-CPU node expect `[cpu]`; with 2×(4 CPU, 4Gi) plus 2×(3 CPU, 3Gi) on a node with 15Gi in use and a node with 7 CPU in use expect `Insufficient cpu, Insufficient memory.`
- **Cap:** 2×(1 CPU, 1Gi) plus 2×(8 CPU, 8Gi) on nodes with 4 CPU/16Gi, 4 CPU/16Gi and 8 CPU/4Gi expect placeable 2 and `[cpu]`.

**Suggested fix** Add those cases, a two-declarer row, and a row with differing job and SubJob flags.

## Issue 4: statements the code does not do
**Severity** nit

- `docs/user-guide/how_to_configure_scheduler.md:209` says a job without network topology and without SubGroups is not affected. A job with `topologyAffinity.podGroupAntiAffinity` also goes through `allocateForJob` and gets real HyperNodes as candidates from group-topology-affinity, so the bound applies. (read) No fit-bound test covers such a job.
- `:202` says pods are placed on the same nodes. Each skipped trial also skips `PredicateNodes` calls that advance the package-level `lastProcessedNodeIndex` (`pkg/scheduler/util/predicate_helper.go:82,151`). Where a candidate has more than 100 nodes and sampling is active, later trials sample from a different start. (read) Placement there is not deterministic without the option either, so this is a wording caveat.
- The message of commit `3766b01b4` says "a plugin in that tier that declares nothing makes the bound 0". The code and the test row "another plugin votes in the same tier" use the declaration of the other plugin in that tier; the bound is 0 only if no plugin in the tier declares. (read)

## Issue 5: test code that only an out-of-tree tool reaches, and a fabricated task state
**Severity** nit

- `hypernode_search_benchmark_test.go:117-120, 349, 416`: `failedTaskAttempts(shape, action.options.fitBound)` is always called with `false` in-tree, because both callers open the session with nil configuration. The `fitBound` branch runs only under `go-test-with-options.sh`, so the benchmark cannot measure the option in-tree. (read)
- `fit_bound_test.go:58-64`: `fitTestTasksKeeping` sets `Resreq` different from `InitResreq`. Production never does: `NewTaskInfo` shares the object and nothing changes one alone. The standards say not to fabricate internal states, and this is why the memory/scalar mutants above survive. (read)

## Checked and found correct
- **Resource model** (read; for one size, the author's `TestFitDemandMatchesResourceCheck`): the bound uses `FutureIdle()` as the predicate does, a missing scalar counts as 0, negative idle gives 0 copies, and the `pods` scalar is counted. Queue node filter, node sampling, shard filter and nominated node only shrink the trial's node set. DRA-only tasks and ignored devices are over-counted, which is the safe direction.
- **Needed count** (read): gang's `IsReady`/`IsPipelined` at job and SubJob level need at least the declared number; sla or tdm in gang's tier cannot override gang's rejection, and in an earlier tier the bound falls to 1.
- **Demand cache** (read): tasks are pushed only in `organizeJobWorksheet`; a worksheet's demand always describes a superset of its tasks, so the length check suffices.
- **Ranked search** (read): no dereference of the nil statement or worksheet; "last by name" is preserved.
- **`leftOutTasks`** (read; cache cases by the author's tests): reset per `allocateForJob` and at the end of `Execute`; a job with no rejection is never given one at any exit.
- **Messages:** the failures under forced `fitBound: true` in the author's logs are the accepted message changes; I re-ran `TestAllocateRankVerifyLeftoverTasks` that way to confirm.

## Run record
- Created a scratch worktree with `git -C /tmp/vc015-gates worktree add --detach /tmp/vc015-review-code f26ba02e9` and removed it with `worktree remove --force`. I also ran `git worktree prune` on the shared repository; all other worktrees are still listed, and `/tmp/vc015-gates` is clean at `f26ba02e9`.
- `go test -count=1` on the four packages: ok (allocate 37s).
- `-count=3` on the new and extended tests, `-race -count=2` on `FitBound|FitDemand`, and `go vet` on the four packages: clean.
- Three probe test files and one mutant script (run through `uv run --no-project python`), all inside the scratch worktree and deleted with it. 16 mutants, each restored after its run.
- Not done: I did not re-measure performance (my one benchmark attempt matched no benchmark name) and did not run all of `./pkg/scheduler/...`.

---

<!-- 第二遍（针对 f26ba02e9..86158d72f），由协调者从子代理的回复逐字抄入（评审子代理的角色不允许它写文件）。 -->

# P4 recheck: `f26ba02e9..86158d72f`

Issues 1, 3 and 4 are resolved. Issue 2 is resolved as reported, but the fix opens a new gap: a placed job can now get a record that lacks the HyperNodes that were left out (Issue 6, should-fix). M79 is not equivalent; the scenario below kills it. I found no new must-fix, and the option-off behaviour is unchanged.

## Status of the first-pass issues

| Issue | Status | Evidence |
|---|---|---|
| 1. Undercount of large byte-valued scalars | Resolved | Run and static, see below. |
| 2. Left-out rejection carried to a placed elastic job | Resolved as reported | Static: `ruledOutByResources` only notes tasks, and only the "job not placed" exit records them. Run: `TestAllocateFitBoundElasticJobCache` passes. See Issue 6 for the side effect. |
| 3. Surviving mutants | Resolved | Static: your log shows M63–M75 killed. Run: I re-ran M63, M70 and M75 on the new tip, all killed. |
| 4. Docs and commit statements | Resolved | Static: anti-affinity jobs, the node-sampling caveat and the tier sentence in commit 1 are now correct. One sentence is too broad (Issue 8). |
| 5. Benchmark option only via overlay | Deferred to P10 | Not rechecked. |

**Issue 1 in detail**
- **Reasoning (static).** The guard uses the same float sum `FutureIdle()` starts from, so a sum below 2^53 is an exact whole number. Every later amount in the predicate path stays at or below it: idle only shrinks, and what is promised to waiting tasks cannot exceed it while a task still fits. A request of 2^53 or more gives 0 copies on both sides. The quotient cannot round across a whole number while the amounts are below 2^53.
- **Random probe (run).** 60,000 whole-number samples on one node with running, releasing and waiting holders, built with the real `NodeInfo`/`TaskInfo`. In the 50,321 counted samples the bound equalled the sequential check every time; in the 9,679 uncounted ones it was never below.
- **End to end (run).** 8Ti node with 8×1Ti, 16Ti with 8×2Ti, and 10T with 20×500G all place every pod with the option on.
- **Boundary.** `<=` instead of `<` in the guard survives your tests; I judge it equivalent, because counting is still exact at exactly 2^53.

## Issue 6: a placed job's record lacks the HyperNodes that were left out
**File** `pkg/scheduler/actions/allocate/allocate.go:568, 630-632` (winner exits); `fit_bound.go:112`
**Severity** should-fix (new, introduced by the fix for Issue 2)

**Problem** A placed job can still get a record: from the winner's own trial, or from a tried candidate that stays reachable. The left-out candidates now add nothing to it. The record is keyed to the tried nodes only, so a release in a left-out HyperNode that the remaining task could use does not wake the job. Without the option that HyperNode was tried and its node keys are in the record. This is the hazard `markUncacheableForUntried` exists for; a left-out candidate is an untried one.

**Evidence** (run for the records, static for the dispatch) One zone, two racks of four 8-CPU nodes. The job has hard topology at the zone tier, `minAvailable` 2, and three tasks in two roles: task-0 and task-2 at 4 CPU, task-1 at 8 CPU. Rack-0 has 0, 8, 8, 7 CPUs in use; rack-1 has 4, 6, 6, 8. The job is placed in rack-0 with task-0 and task-2, and task-1 stays pending. No overuse plugin is needed.

| Search | Option | Recorded tasks | Hint keys | Keys on rack-1 nodes |
|---|---|---|---|---|
| tries all | off | task-1, task-2 | 18 | 8 |
| tries all | on | task-1 | 9 | 0 |
| ranked, rack-1 first | off | task-1, task-2 | 18 | 8 |
| ranked, rack-1 first | on | task-1 | 9 | 0 |

`ComputeSkip` skips task-1 in all four. With the option on, a pod deleted in rack-1 produces a `pod-release/<node>/cpu` key the record does not hold (`resourcefit.PodReleaseJobKeys` / `PodReleaseEventKeys`), so task-1 stays skipped although the job may span the zone. For the ranked rows I forced rack-1 first through the counting plugin's `scores`; when rack-0 ranks first the job is already uncacheable.

**Suggested fix** Treat a left-out candidate like an untried one when a winner is adopted.
- **Minimal variant, tried in my scratch tree:** `if alloc.leftOut.byFitBound.Len() > 0 { ssn.MarkJobUncacheable(job.UID) }` at both winner exits of `allocateForJob`. Nothing is then recorded in the scenario and the allocate suite passes.
- **Finer variant:** mark only when a left-out candidate passes `candidateStaysReachable`. The minimal variant also stops caching for rack-tier jobs, whose other racks are unreachable anyway.
- Add the scenario as a row, and adjust the guide and commit 3 sentence "A job that is placed gets no record for the HyperNodes that were left out".

## Issue 7: two branches of the deferred recording are not covered
**File** `fit_bound.go:143-148, 183`; `fit_bound_test.go`
**Severity** should-fix (tests)

**M79 is not equivalent.** A scenario that kills it (run: fails under M79, while your suite passes under M79):
- **Job:** hard at the zone tier, `minAvailable` 4, `minResources` 12 CPU / 26Gi. Both racks have 10 CPUs free, so they are removed for the job and only the zone is tried.
- **SubGroups:** policy size 2, hard at the rack tier. SubGroup 0 has task-0 (6 CPU) and task-1 (4 CPU) in different roles; tasks of one role share the predicate error cache. SubGroup 1 has task-2 and task-3 at 1 CPU / 12Gi.
- **In use per node (CPU/memory):** rack-0: 2/2Gi, 6/6Gi, 6/6Gi, 8/8Gi. Rack-1: 2/2Gi, 4/6Gi, 8/8Gi, 8/8Gi.
- **What happens:** SubGroup 0 fails in rack-0 with a rejection for task-1 and is placed in rack-1. `adoptSubJobWinner` drops that rejection because rack-0 is not reachable for a rack-tier SubGroup. SubGroup 1 is left out in rack-0 (memory fits 1 of 2) and has no trial in rack-1. The job is not placed and no trial rejection survives.
- **Result:** the real code records one key-less rejection naming the four tasks. M79 records nothing. Without the option there is a record for task-3 with 11 keys. Assert `require.Len(recorded, 1)` with the option on.

**Second uncovered branch.** The mutant `if left.unexplained || len(rejections) == 0 && left.byFitBound.Len() == 0` survives `TestAllocateFitBound*`. It would leave the record incomplete when a rejection exists and another trial was unexplained. Killing scenario (run):
- Three racks, job limited to a rack, tasks of 6 and 4 CPU in two roles.
- Rack-0 has 2, 6, 6, 8 in use (tried, leaves a rejection); rack-1 has 4, 6, 6, 6 (left out); rack-2 has no nodes.
- Expect one key-less record naming both tasks.

**Suggested fix** Add both rows to `TestAllocateFitBoundUnschedulableJobCache`.

## Issue 8: one sentence is broader than the code
**File** `docs/user-guide/how_to_configure_scheduler.md:245-247`; message of `fe2850827`
**Severity** nit

"Neither does a job of which a trial placed no pod without the scheduler learning why … it is looked at again in the next session" holds only when no trial left a rejection (`fit_bound.go:183`). In the second scenario of Issue 7 the job is recorded, with the left-out rack included, with and without the argument. Suggest adding "and no trial left a rejection".

## Also checked
- Nil sets are safe: `Len` and `Union` on nil work in apimachinery v0.34.1. (static)
- `alloc.leftOut` is reset at the start of `allocateForJob` and after `Execute`. (static; removing the per-job reset is killed)
- `noteTrial` runs with the option off but only sets a flag that `withLeftOut` ignores when nothing was noted. (static)
- The other rewritten guide notes and the five commit messages match the code. (static)

## Run record
- Scratch worktree `/tmp/vc015-review-code2` at `86158d72f`, removed with `git worktree remove --force`. Four probe test files and one mutant script lived inside it and were deleted with it.
- `go test -count=1` on the four packages: ok (allocate 37.5s).
- Seven mutants run with filtered tests (M63, M70, M75 and four of my own), plus M79 and the candidate fix against the full allocate package; each change was reverted.
- `/tmp/vc015-kind` and `/tmp/vc015-rb` were listed at the start and are gone now. I did not touch them.

---

<!-- 第三遍（针对 86158d72f..6cbb5f4c3），由协调者从子代理的回复逐字抄入。 -->

# P4 third pass: `86158d72f..6cbb5f4c3`

Issues 6, 7 and 8 are resolved, and I found no new must-fix or should-fix in this diff. The two exits are enough.

| Issue | Status | Evidence |
|---|---|---|
| 6. Placed job's record lacks left-out HyperNodes | Resolved | Run: with the mark removed at the try-all exit (M81) or the ranked exit (M82), `TestAllocateFitBoundPlacedJobCache/a_task_remains_that_no_rack_holds` fails for the matching search. |
| 7. Two uncovered branches | Resolved | Run: M79 is killed by the dropped-SubGroup-rejection row, M84 by the rack-without-nodes row. |
| 8. Sentence broader than the code | Resolved | Static: the guide sentence and the message of `eacc9073f` now carry "and no trial left a rejection" and match `withLeftOut`. |

**Are the two exits enough?** Yes (static). `allocateForJob` returns a statement only at those two places; every other exit returns nil.
- **`allocateFromNomination`:** for a HyperNode job it runs inside `allocateForSubJob`, so the job still leaves through one of the two exits. For other jobs the fit bound never runs and nothing reads `alloc.leftOut`.
- **A later `allocateForJob` call in the same session:** a job is pushed back only after a placed and committed call. If that call had left-outs, the mark stays for the session. If it had none, the later call either fails and records its own left-outs for the count it then needs, or places and is marked.
- **A SubGroup winner inside a job-level trial that fails:** if the job ends unplaced, the final exit turns the left-outs into the key-less rejection. If another job-level candidate wins, the mark applies, because `byFitBound` covers the whole search of the job.
- **Error exits** (`selectBestHyperNodeForJob`, `RecoverOperations`): they return nil before any rejection is recorded.
- **Option off or cache off:** `byFitBound` is never filled, so nothing is marked.

## Issue 9: the choice that only `byFitBound` marks a placed job is not pinned by a test
**File** `pkg/scheduler/actions/allocate/fit_bound.go:153-157`
**Severity** nit

**Evidence** (run) Widening the condition to `byFitBound.Len() > 0 || byMinResource.Len() > 0` survives `TestAllocateFitBound*`. I agree with the choice itself: HyperNodes removed by the total-resource check leave no keys without the option either.

**Suggested fix** Add a row where a placed job has candidates removed only by the total-resource check and is still recorded with the option on.

## Run record
- Scratch worktree `/tmp/vc015-review-code3` at `6cbb5f4c3`, removed afterwards; one mutant script inside it, deleted.
- `go test -count=1` on the four packages: ok (allocate 38.1s).
- Five mutants against `TestAllocateFitBound*`, each reverted: M79, M81, M82 and M84 killed, the widened condition survived.
