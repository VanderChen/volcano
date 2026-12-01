<!-- 子代理 p6-code-review（code-review 类型，agent 5f8ab015）的报告，由协调者从它的回复逐字抄入（它的角色不允许写文件）。评审对象：tag review/015-p6（0edb15aad），基于 review/015-p4（6cbb5f4c3）。 -->

# Independent code review of P6 (`review/015-p6`, `0edb15aad`)

## Verdict

**1 must-fix, 2 should-fix, 4 nits.**

- **Off-behaviour is identical to `review/015-p4`.** (run + static)
- **No job lost its placement outright** in 15,300 single-job random scenarios × 2 fit-bound settings.
- **The must-fix:** a job that is **bound** with the switch off can end up only **waiting** (pipelined) with it on, almost always in that one direction. The docs call this symmetric, and the implementer's harness could not see it.

## Issues

### 1. must-fix: the rank prefers candidates with terminating pods, so a job that would be bound now waits instead

**Where**
- `pkg/scheduler/actions/allocate/rank_verify.go:267-312` (score summed at `:302`)
- `rank_verify.go:405` with `allocate.go:692` (a pipelined trial counts as success and is kept)
- `docs/user-guide/how_to_configure_scheduler.md:274-277` ("…and the reverse")

**Problem**
- `network-topology-aware` counts the resources of terminating pods as used.
- Try-all scores each SubGroup in the rack it lands in, after the earlier SubGroups were placed. A SubGroup that only fits on releasing capacity hits `used+request > allocatable` and scores 0, so the idle candidate wins.
- The new rank asks each SubGroup about the whole candidate, alone and before anything is placed. The candidate with terminating pods looks fullest and ranks first, and the pipelined trial is kept.
- The same choice repeats every session until the pods are gone. A pod stuck in Terminating therefore blocks a job that has idle room elsewhere.

**Evidence (run), minimal repro**
- Setup: two zones × two racks × one 8-CPU node. Each node of zone-0 hosts a terminating 4-CPU pod. The job is `searchTestSubGroupJob(2, 1, 6 CPU)`.
- Result:

| Keys | Outcome |
|---|---|
| none | both tasks `Binding` in zone-1 |
| tie + rankVerify | both tasks `Binding` in zone-1 |
| + subGroupJobRank (with or without fitBound) | both tasks `Pipelined` in zone-0, `JobReady=false` |

- Log at `-v=4` with the switch: `Ranked hyperNodes for job … ranked="zone-0=96.875, zone-1=40.625"`. Inside zone-0 both SubGroups log `cannot binpack the hyperNode … used=4000 request=6000 allocatable=8000` and score 0.

```go
tree := newRackTree([]int{2, 2}, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("6", "1Gi"))
for rack := 0; rack < 2; rack++ {
    pod := util.BuildPod(searchTestNamespace, fmt.Sprintf("terminating-%d", rack), rackTreeNode(0, rack, 0), v1.PodRunning,
        api.BuildResourceList("4", "1Gi"), searchTestOccupantJob, nil, nil)
    now := metav1.Now(); pod.DeletionTimestamp = &now
    pods = append(pods, pod)
}
ssn := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}.execute(t, &searchCallbacks{}, keys...)
// compare task.Status / ssn.JobReady(job) for keys = {tie, rankVerify} and {tie, rankVerify, subGroupJobRankVerifyEnable}
```

**Evidence (run), random differential**
- Classification: "ready" = `ssn.JobReady` and at least one bound task; "waiting" = not ready but tasks Allocated or Pipelined.

| Terminating pods in the scenario | Bound off → waiting on | Waiting off → bound on |
|---|---|---|
| on about 1/6 of nodes (6 seeds) | 294 of 3,209 jobs bound with it off (9.2 %) | 1 |
| one pod in ≤ 1/6 of scenarios (7 seeds) | 38 of 5,107 (0.7 %); 22 of 360 (6.1 %) where a terminating pod exists | 0 |
| none (3 seeds) | 0 | 0 |

**Why it was missed**
- The implementer's check in `evidence/p6/scratch-harness/zz_scratch2_test.go` is `(off.placed > 0) != (on.placed > 0)`. A waiting job has Allocated tasks, so the check never fires.
- No committed test has a candidate that binds next to one that only waits.

**Suggested fix (needs a decision)**
- (a) Prefer ready over waiting within a tier: when a trial leaves a SubGroup job pipelined but not ready and candidates remain, discard it and continue; keep the first candidate that makes the job ready; otherwise try the first waiting candidate again. Discard-then-retry works with ResourceClaims (run, see "What I ran").
- (b) Cheaper and approximate: rank candidates whose idle resources (without releasing) cannot hold the needed pods after the others.
- (c) Minimum: record a user decision, correct the docs and the message of `bfc788f3f` (direction, mechanism, rate), and add a test that pins the chosen behaviour.

### 2. should-fix: cache behaviour of SubGroup jobs under the switch is not pinned by committed tests

**Where:** `rank_verify.go:406` and `:424`.

**Evidence (run):** two non-equivalent mutants survive the whole allocate package.
- **R7:** rejections of a failed ranked trial of a SubGroup job are not added to `failed`. An unplaced job then loses its record.
- **R17:** rejections of the kept trial are dropped before `adoptJobWinner`. A placed job with leftover pods then loses its record.

Only uncommitted scratch runs (the implementer's and mine) cover these.

**Suggested fix:** add `subGroupJobRank` rows:
- an unplaced SubGroup job in `TestAllocateFitBoundUnschedulableJobCache`;
- a placed SubGroup job that is recorded in `TestAllocateRankVerifyUnschedulableJobCache` (the current SubGroup row only expects "not recorded").

### 3. should-fix: documentation and commit message

- **`how_to_configure_scheduler.md:301-302`** says a SubGroup job "is also not cached when the search … stopped at a HyperNode before trying others that the job can still use". That is false for a job without hard topology of its own. (run) Such a job, with `minSubGroups` 1, was placed in the first-ranked rack with rack 1 untried and usable, and was recorded with rack-0 node keys only. Suggested wording: "…others that its hard topology still allows".
- **`:274-277`**: see issue 1.
- **`:266-268`**: add that resources of terminating pods count as in use.
- **`:297`**: the scorers are asked per tier and per visit of the job in a session, not once. (run) An elastic job of 512 one-pod SubGroups made 2,126,336 scorer calls; time was on par with the switch off (5.0 s vs 5.4 s), so this is not a regression.
- **Commit `bfc788f3f`**: the benchmark table is from an intermediate tip (2656/63 ms; the implementer re-measured 2043/48–52 on the final tip). Replace the numbers, as was done for P3b.

### 4. nit: the "unsorted sum" mutant is uncovered, not equivalent

- `rank_verify.go:282`: without the sort, the last bit of a sum can differ between sessions, which can flip two candidates that tie mathematically.
- Mark it `uncovered`, or drop the sort and its comment.
- I agree the other mutant is equivalent: a job without SubGroup policy always takes the `rankJobCandidates` case first.

### 5. nit: minor surviving mutants (run)

- **R24:** the warning is logged again when other options change while the argument stays ignored. `TestParseArgs` has no such step.
- **R21:** a `+Inf` score sends the tier to try-all.
- **R4:** the scorer is given no nodes. Equivalent for the two in-tree scorers, which read only names.
- **R22:** reversed merge order. I judge it equivalent.

### 6. nit: `TestAllocateRankVerifyWithResourceClaim` flake

- (run) One of six `-race -count=40` runs failed (1,440 subtest executions, load average 8–12). I did not capture which row or message.
- It did not recur in four concurrent `-count=30` runs or a `GOMAXPROCS=1 -count=25` run.
- (static) The wait is upstream's `uthelper.CheckBind` (`helper.go:270`, 300 ms), shared with every `CheckAll` test and with `TestAllocateWithDRA`. P6 doubles this test's rows from 3 to 6.
- CI risk is low and of the upstream kind. Nothing P6-specific to change.

### 7. nit: `TestParseArgs` swaps global klog output

- `allocate_test.go:203-208` restores hard-coded `LogToStderr(true)` and `SetOutput(nil)`.
- Fine today (no parallel tests; race + shuffle pass), but fragile.

## Answers to the checklist

1. **Off path.**
   - (static) With the option off or downgraded, `rankSubGroupJobCandidates` is false and `needScore` is false for the only callers that existed at P4.
   - (run) 3,050 random scenarios × 6 key sets were byte-identical between p6 and p4 (details under "What I ran").
   - (static + run) The warning is per `Action`, logged on appearance only; the three warning mutants are killed.
2. **Schedulable stays schedulable.** (run) Across the differential:
   - 0 jobs went from ready or waiting to nothing.
   - 0 jobs were missing the required SubGroups or `minMember`.
   - 0 hard-topology violations.
   - 0 differences for unplaced jobs (report, cache record, AllocatedHyperNode state, attempt/allocate/deallocate counts).
   - Scorer errors, `-Inf` and `NaN` are included (2 seeds); the fallback matches try-all.
   - The exception is issue 1.
   - Placement differs in 181 of 3,645 jobs ready both ways (5.0 %).
   - Elastic surplus: 36 scenarios with more pods bound, 15 with fewer.
3. **Score.** Summing all SubJobs with pods left is reasonable; I found no reason to prefer "required only". The tie unit is the job UID with the job's tie round, the same as `selectBestHyperNodeForJob` (static). The non-cumulative, whole-candidate score is the cause of issue 1.
4. **Fit bound.** `placedWithLeftOut` at the ranked exit and `withLeftOut` at the single unplaced exit are correct (static); mutant R23 is killed (run).
5. **`candidateStaysReachable`.** Pre-existing and not made worse.
   - (static) Upstream `2006640ed` `allocate.go:714` has the same `if !hardTopology { continue }`.
   - (run) At `review/015-p4` with **no switches**, the non-hard scenario of issue 3 gives the same rack-0-only record, while the pending pods report `Schedulable … zone-0-rack-1`.
   - (run) Frequency of "not hard, ready, pods pending, recorded" over 4 seeds × 700: 14 without the switch, 8 with it.
6. **DRA.** Confirmed (run). With one SubGroup of a claimed pod and a plain pod:
   - without the switch, the pods stay Pending when the chosen rack is not the last tried;
   - with it, they bind, including after a higher-ranked rack reserved the claim and was discarded.
7. **Tests.** Implementer's list reproduced (24 killed, 2 marked equivalent). Mine are listed below. Race + shuffle on allocate passed 3 times.
8. **Docs.** See issues 1 and 3.

## What I ran

- **Off-path dump:** seeds 101–107, generator with 1–2 jobs (with and without SubGroups), taints, selectors, terminating pods, scorer anomalies. 18,300 sessions per tree, byte-identical to p4, with the cache gate on (5 seeds) and off (2 seeds). Key sets: `{tie}`, `{tie, rank}`, `{tie, fit}`, `{tie, rank, fit}`, `{tie, sg}`, `{tie, fit, sg}`.
- **Jobs without SubGroups:** `{rank(,fit),sg}` vs `{rank(,fit)}`, 1,200 pairs, 0 differences.
- **On/off differential, one SubGroup-policy job:** 20 seeds, 15,300 scenarios × 2 fit-bound settings (61,200 sessions). 13,900 used the plain generator; 1,400 added required or preferred PodGroup anti-affinity to a running PodGroup.
- **Multi-job invariants (2–3 jobs, switch on):** 2,400 scenarios, no node overcommitted, no hard-topology violation.
- **Targeted probes:** issue 1 repro with `-v=4`; non-hard record on p4 and p6; DRA after a failed trial; elastic cost (16 to 512 SubGroups).
- **Mutants:**
  - Implementer's 26, as recorded.
  - Mine, 17 against the whole package: 10 killed by named tests (R1, R2, R3, R6, R8, R9, R10, R16, R20, R23). R15 (worksheet not taken over) failed the run without naming a test; I did not look at why. Survivors: R4, R7, R17, R21, R22, R24.
- **Forced-on (`go-test-with-options.sh`, `./pkg/scheduler/...`):**

| Forced | Failing tests + subtests | Notes |
|---|---|---|
| `rankVerify` | 38 | all in allocate |
| `rankVerify, subGroupJobRank` | 53 | the 15 added names match the implementer's list (they reported 39/54) |
| `subGroupJobRank` alone | 20 | `TestParseArgs`, plus rows that turn `rankVerify` on themselves |

- **Race + shuffle:** allocate × 3; framework and gang × 1.

## Unverified

- No Kind or e2e run. I did not rerun lint, gofmt or the benchmarks.
- Random scenarios are small: at most 4 zones × 3 racks × 3 nodes, CPU-only requests, one queue, two HyperNode tiers plus the root.
- Nomination was checked by reading and the committed test only.
- Only the fake cache recorder was used, not the real `unschedulable` cache.
- Multi-session behaviour (the waiting job in later sessions, tie rounds) is reasoned, not run.
- A job of two SubGroups with one ResourceClaim each (4 racks, one device per node) stays Pending in every mode including no switches (`claim … is in the process of being allocated`). It is pre-existing; I did not analyse the cause.
- Four differential processes ran 5,600 sessions each, above the 3,000 guideline. They completed without failure.

## Cleanup

- My four detached worktrees and the scratch directory `<workspace>/.015-p6-codereview-scratch` are removed.
- `git worktree list` shows none of mine.
- I ran `git worktree prune`. Several `.015-p7-*` entries present at the start are gone from the list; their directories no longer exist on disk. I did not check whether my prune or their owners dropped the entries.
- No existing worktree, branch or the task folder was modified. `volcano-015` is at `0edb15aad` with a clean status.
