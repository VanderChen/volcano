<!-- 子代理 p6-implementer 的报告，逐字保存。 -->
# Report: P6 (task 015) — `subGroupJobRankVerifyEnable`

P6 is implemented, tested, documented and gated on the final P4 tip `6cbb5f4c3`. Two things to know before the details:

- With the switch on, a job that needs fewer SubGroups than it has (`minSubGroups`) can get **fewer** of its surplus SubGroups placed than with it off (and more in other cases). The SubGroups it needs are placed either way. This is documented, but it is a user-visible loss in some scenarios.
- I found, while comparing unschedulable job cache records, a behaviour that **exists at `6cbb5f4c3` without my switch** and that I did not change: for a job without hard topology of its own, the cache record holds only the rejections of the chosen HyperNode, although later searches still use other HyperNodes. Details in section 6.

Branch `feat/015-topology-filter-rank-verify-impl-p6-subgroup-job-rank` in `<workspace>/volcano-015`, `git status --short` empty, nothing pushed. No Kind, no e2e, no docker build.

## 1. Commits

`git log --oneline 6cbb5f4c3..HEAD`:

| Commit | Subject | What it does |
|---|---|---|
| `69d7ba958` | feat(allocate): score the HyperNodes of a job with SubGroups beforehand | Adds `rankHyperNodesForSubGroupJob` (`rank_verify.go`) with `TestRankHyperNodesForSubGroupJob`; nothing calls it yet. Test fixture: `searchFixture.open`, `searchTestSubGroupJob`. |
| `bfc788f3f` | feat(allocate): rank the HyperNodes of a job with SubGroups | The argument (`conf.EnableSubGroupJobRankVerifyKey`, `searchOptions.subGroupJobRank`), its dependency on `hyperNodeRankVerifyEnable` with one warning, the ranked search in `allocateForJob`, the changes in `verifyRankedForJob`, all behaviour tests, one benchmark row. |
| `0edb15aad` | docs: describe subGroupJobRankVerifyEnable | Table row and "Notes on `subGroupJobRankVerifyEnable`" in `docs/user-guide/how_to_configure_scheduler.md`. |

Every commit builds, vets and passes the tests of `pkg/scheduler/actions/allocate` and `pkg/scheduler/conf` (`evidence/p6/per-commit-build-and-test.log`). All carry the `Co-authored-by: Copilot` trailer and a sign-off.

Tests for the items of the phase brief, all in `pkg/scheduler/actions/allocate`:

| Brief item | Test |
|---|---|
| the key and the downgrade | `TestParseArgs` (the key; four steps for ignored, warned once, warned again) |
| the score | `TestRankHyperNodesForSubGroupJob` |
| choice | `TestAllocateForJobSubGroupScores` (one table, three searches; rows for a tier that cannot be ranked) |
| schedulability is kept | `TestAllocateRankVerifySubGroupJobPlacesTheSameJobs` (benchmark cases with SubGroups, best zone tainted, best zone with room in total and in no rack, a rack that scores negative infinity) |
| work | `TestAllocateRankVerifySubGroupJobCallbacks` |
| no replay with a ResourceClaim | `TestAllocateRankVerifyWithResourceClaim` (rows for a job with a SubGroup) |
| a job that fits no zone | `TestAllocateRankVerifySubGroupJobFitErrors` (× fit bound) |
| a job that waits | `TestAllocateRankVerifyPipelinedJob` (new row) |
| unschedulable job cache | `TestAllocateRankVerifyUnschedulableJobCache` (new row), `TestAllocateFitBoundPlacedJobCache` (new row) |
| also | `TestAllocateRankVerifyNomination`, `TestAllocateRankVerifyLeftoverTasks` (rows for jobs with SubGroups) |

Rebases, as instructed: `f26ba02e9` → `86158d72f` (no conflict) → `6cbb5f4c3` (one conflict in `allocateForJob`). Resolution: the ranked search of a job with SubGroups and that of a job without them share one block and one exit, which calls `alloc.placedWithLeftOut(job)` before `return stmt`. The exit where the job is not placed is unchanged and reaches the single `alloc.withLeftOut(...)` call. I added no other exit.

For the coordinator's request on `placedWithLeftOut`: `TestAllocateFitBoundPlacedJobCache` has a new row "a SubGroup remains that no rack holds", run also with `subGroupJobRank`. Removing the call from the ranked exit fails `…/a_SubGroup_remains_that_no_rack_holds/rankVerify=true/fitBound=true/subGroupJobRank` (and the existing no-SubGroup row); removing it after `adoptJobWinner` fails the try-all sub-rows (`evidence/p6/placedWithLeftOut-mutation.txt`).

## 2. What the switch changes for a user, and what it does not

**Off (default), or on without `hyperNodeRankVerifyEnable`:** nothing changes. Evidence: all existing tests pass unchanged, and a scratch dump of 1500 random scenarios × 4 argument sets that exist at `6cbb5f4c3` (task status and node, job and task messages, callback counts) is byte-identical between the tip and the files of `6cbb5f4c3` (`evidence/p6/off-path-equals-6cbb5f4c3.txt`). On without the other argument, the action logs one warning when the configuration starts asking for it alone, and again only after the combination went away and came back.

**On together with `hyperNodeRankVerifyEnable`:** only jobs with SubGroup policy are affected.

- **Placements.**
  - The chosen HyperNode of a tier can differ. The candidates are ranked by the sum of the scores the SubGroups give the candidate itself; with `network-topology-aware` that is the candidate that is fullest as a whole, where try-all chooses the one with the fullest HyperNodes for the SubGroups.
  - The tier is the same, and a job that is placed with the switch off is placed with it on. In 4000 random single-job scenarios × 2 (`hyperNodeFitBoundEnable` off/on) no job lost its placement; placements differed in 83 of 1462 and 106 of 1472 placed jobs (5.7 % and 7.2 %) (`evidence/p6/random-differential.txt`).
  - `minSubGroups` jobs: the number of placed tasks differed in 13 and 19 of those scenarios, in both directions. In an earlier run restricted to such jobs, 93 of 2386 differed: 61 got more tasks bound with the switch, 32 fewer. A job with hard topology that gets fewer stays confined to the chosen HyperNode, so the surplus SubGroups wait for resources there.
  - A candidate in which the job can only wait for releasing resources counts as one in which it fits, as before, so a job can wait in the best-ranked candidate where it would be bound in another one, and the reverse.
  - A nomination from preemption is tried in the best-ranked candidate, where it was tried in the first one by name.
  - A pod with a ResourceClaim in a job with SubGroups is bound; without the switch it fails to bind unless the chosen candidate was the last one tried (`TestAllocateRankVerifyWithResourceClaim`).
- **Messages on pods and the PodGroup.**
  - A job that fits no candidate reports exactly what it reports with the switch off, with and without the fit bound (`TestAllocateRankVerifySubGroupJobFitErrors`; the random scenarios compare `describeSearchResult` of every unplaced job).
  - A job that is placed or waits reports the reasons of the chosen HyperNode. A leftover pod is `Unschedulable` for those reasons, where it could be `Schedulable` on a node of a discarded trial, and the job summary has no entry of a candidate that was not chosen. This is what P3b does for jobs without SubGroups.
- **Events.** The allocate action emits none itself; they follow the messages above. This is from reading the code; no test looks at events.
- **Metrics.** None added or removed. From reading the code only: `UpdateE2eSchedulingDurationByJob` and `…LastTimeByJob` are set on every allocation, including those of trials that are discarded, so they are set fewer times for such a job; the per-task duration at bind is unchanged. Not measured.
- **Unschedulable job cache.**
  - A job that is not placed has the same record as with the switch off (1500 random scenarios × 2, no difference).
  - A job that is placed is marked uncacheable when the search stopped before candidates that later searches can still use (`markUncacheableForUntried`, row in `TestAllocateRankVerifyUnschedulableJobCache`), and when a HyperNode was left out by the fit bound (`placedWithLeftOut`).
  - Otherwise its record holds the rejections of the chosen HyperNode, which can be a different one. See section 6 for what I observed there.
- **Cost.** One scorer call per candidate and SubGroup with pods to place; a tier with one candidate is not scored. A job that fits the best-ranked candidate is tried only there. A job that fits no candidate is tried in all, as before, plus the scoring. Numbers in section 5.

## 3. Decisions

1. **Which SubJobs count in the score: all SubJobs of the worksheet with tasks left to place**, including the default SubJob (pods outside SubGroups) and those the job does not need to become ready. Rejected: only the SubJobs needed for readiness (the brief asked me to say if I saw a reason for it). It needs plumbing of what `organizeJobWorksheet` knows, it is not what the design and the prototype measured, and the chosen candidate is where the rest of the job goes later. In the elastic-only random run, counting all gave more surplus tasks in 61 cases and fewer in 32. The cost of the choice: on a later visit of a job that is already ready, the rank is by all remaining SubJobs although one visit places as many as the job needs; and with `network-topology-aware` a SubJob that would overfill a candidate scores 0 there, which can demote a candidate the required part fits.
2. **A tier with a single candidate is not scored, and its trial is kept.** Rejected: leaving such a tier to try-all, which would keep the discard and replay (and the ResourceClaim failure) in the most common case; and scoring it, which buys nothing.
3. **A tier that cannot be ranked is tried in full** (a scorer error, or a score of negative infinity or NaN for any candidate and SubJob), as in P3b. Rejected: ranking such a candidate last, because try-all never chooses it and gives up when only such candidates fit.
4. **The dependency is enforced once, in `parseArguments`:** the option is turned off there, and `Action.subGroupJobRankIgnored` remembers the state so that the warning is logged when the combination appears, not every session. Rejected: turning `hyperNodeRankVerifyEnable` on (the brief forbids it); warning every session; `sync.Once` (silent after the configuration was fixed and broken again). The search reads only `options.subGroupJobRank`.
5. **One block in `allocateForJob` for both ranked searches** (`switch` + `isRanked`), so the placed exit, `placedWithLeftOut` and the not-placed path exist once. `unfitLayers` is also appended for a job with SubGroups; only `rankHyperNodesForJob` reads it, so it has no effect there.
6. **The SubJobs are summed in UID order**, so the same scores give the same floating-point sum in every session. Rejected: the order of the priority queue, which is heap order.
7. **Benchmark row:** 128 nodes in 128 racks in 16 zones, 8 jobs × 4 SubGroups × 8 tasks, instead of the suggested 16 × 4 × 16 nodes. It has the 16 job-level candidates the suggestion was after with 128 nodes instead of 1024, so the row stays cheap; the existing 1024-node row already has 64 job-level candidates.

## 4. Deviations from the brief or the design

1. **`needScore` is `job.ContainsSubJobPolicy()` in `verifyRankedForJob`, not `false`** as the brief suggested. The rank of a job-level candidate says nothing about the HyperNodes the SubJobs select inside it. With `needScore=false`, a SubJob with a single inner candidate would use it unscored, including one that scores negative infinity, which try-all never uses. Row "the only rack scores negative infinity" in `TestAllocateRankVerifySubGroupJobPlacesTheSameJobs` fails without this. Jobs without SubGroups are unaffected.
2. **Commit split.** The brief asks for "tests that need both, and the documentation" as the third commit. I put the tests in the commit that adds the switch, so that commit is tested by itself, and left the documentation as its own commit, as P3b and P4 did.
3. **`verifyRankedForJob` now discards the statements of a failed trial.** Not asked for explicitly, but required: with several SubJobs a trial can place some and leave the job neither ready nor pipelined.
4. **A data race fix in a test helper of mine**, not in production code: capturing klog with `CaptureState().Restore()` in `TestParseArgs` raced with informer goroutines of other tests; the test now uses `klog.SetOutput` on a mutex-protected buffer.

## 5. Gates and benchmarks

All on the final tip `0edb15aad`; logs in `evidence/p6/`.

| Command | Last lines |
|---|---|
| `gofmt -l pkg/ cmd/` | no output |
| `go build ./...` | exit 1, only at `example/custom-plugin` ("function main is undeclared in the main package"). That package is a plugin (`package main` without `func main`, built with `-buildmode=plugin` per its README) and my commits do not touch `example/`. `go build ./pkg/... ./cmd/...` exits 0 |
| `go vet ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/conf/ ./pkg/scheduler/plugins/gang/` | exit 0 |
| `go test -count=1 ./pkg/scheduler/...` | 58 `ok`, 0 `FAIL`; last: `ok volcano.sh/volcano/pkg/scheduler/util 0.027s` |
| `go test -race -shuffle=on -count=1` allocate, framework, gang | `ok …/actions/allocate 51.363s`, `ok …/framework 1.252s`, `ok …/plugins/gang 1.154s` |
| `GOTOOLCHAIN=go1.26.11 make lint` | `0 issues.` `SUCCESS: golangci-lint verified.` |

**Existing tests with the switches forced on** (`go-test-with-options.sh`, 57 packages `ok`, only `actions/allocate` fails):

| Forced | Failing tests and subtests |
|---|---|
| `rankVerify` | 39 |
| `rankVerify, subGroupJobRank` | 54 |
| `deterministicTieBreak, rankVerify, fitBound` | 116 |
| all four | 129 |

What `subGroupJobRank` adds (`evidence/p6/forced-on-added-by-subGroupJobRank.txt`), each because the test asserts the behaviour with the switch off or compares the two:

- `TestAllocateForJobSubGroupScores` (both rows, "trying all" and "ranking for the SubGroups"): they pin the zone try-all chooses.
- `TestAllocateRankVerifySubGroupJobCallbacks` (3 rows without the switch): they pin the callback counts of try-all and replay.
- `TestAllocateRankVerifyNomination/…/a_job_with_a_SubGroup/{rankVerify,trying_all}`: the nomination is tried in another candidate.
- `TestAllocateRankVerifyUnschedulableJobCache/a_job_with_SubGroups…/{rankVerify,trying_all}`: the job is recorded without the switch and uncacheable with it.
- `TestAllocateRankVerifyLeftoverTasks/a_job_with_SubGroups_is_placed_without_the_SubGroup_of_the_task` (only against `rankVerify` alone): the leftover task is `Schedulable` without the switch.
- `TestParseArgs/one_search_option_does_not_turn_on_another`: asserts the option is off.

The other failing top-level tests fail the same way without `subGroupJobRank`; they assert the off behaviour of the P2–P4 switches. With all four forced: `TestAllocateFitBoundLeavesToTrial`, `…NeededTasks`, `…PlacedJobCache`, `…PlacesTheSame`, `…UnschedulableJobCache`, `TestAllocateForJobCallbacks`, `TestAllocateForJobFitErrors`, `TestAllocateForJobSubGroupScores`, `TestAllocateRankVerifyLayers`, `…LeftoverTasks`, `…MatchesTryingAllHyperNodes`, `…Nomination`, `…SubGroupJobCallbacks`, `…SubGroupJobFitErrors`, `…TiedRacks`, `…UnschedulableJobCache`, `TestAllocateTieBreak`, `TestAllocateTieRoundsLifecycle`, `TestAllocateTopologyRejectionsRespectHighestAllowedTier`, `TestParseArgs`. I found no failure outside this pattern.

**Mutation check** (`tools/mutation-check.py`, 26 mutations): 24 noticed by a test. Two are not, and I consider both equivalent: summing the SubJobs unsorted changes at most the last bit of the sum; and dropping `&& job.ContainsSubJobPolicy()` changes nothing because the `switch` handles jobs without SubGroups first.

**Benchmarks.** `BenchmarkAllocateWithHyperNodeSearch`, one allocate execution for 8 jobs of 4 SubGroups, ms/op. The host was loaded (load average 13–27), so read these as orders of magnitude.

Measured on the tip rebased onto `86158d72f`, `-benchtime=3x -count=2` (these are the numbers in the message of `bfc788f3f`):

| Row | no switch | `rankVerify` | `rankVerify` + `subGroupJobRank` |
|---|---|---|---|
| 1024 nodes, 64 racks, a job fits a rack | 2953–2987 | 2656–2797 | 63–66 |
| 64 nodes, 64 racks, 2 zones, a rack per SubGroup | 560–576 | 43–44 | 20–21 |
| 128 nodes, 128 racks, 16 zones, the same (new row) | 1360–1366 | 233–251 | 19–23 |
| 1024 nodes, 64 racks, no rack fits a SubGroup (failure) | 163–168 | 162–176 | 165–173 |

Re-measured on the final tip `0edb15aad` (`rankVerify` alone with `-count=1`; the column without any switch was not re-measured):

| Row | `rankVerify` | both | task attempts | allocate events | deallocate events |
|---|---|---|---|---|---|
| 1024 nodes, 64 racks | 2043 | 48–52 | 8192 → 128 | 8320 → 128 | 8192 → 0 |
| 64 nodes, 2 zones | 40 | 16–17 | 512 → 256 | 768 → 256 | 512 → 0 |
| 128 nodes, 16 zones | 205 | 17–18 | 4000 → 256 | 4256 → 256 | 4000 → 0 |
| failure, 1024 nodes | 145 | 130–133 | 2048 → 2048 | 0 → 0 | 0 → 0 |

## 6. Not done, not tested, uncertain

- **No Kind cluster, no e2e.** That the e2e expectations for SubGroup jobs still hold is argued from the unit tests only.
- **Unschedulable job cache, observed and not fully resolved** (`evidence/p6/cache-differential-seed73.txt`, `cache-case-1020-trace.txt`). Among 1107 placed jobs × 2, the job was recorded only without the switch in 90 and 67 scenarios, by both in 34 and 16, and only with the switch in 4 and 1. I looked at those five:
  - One (both fit-bound settings): a job with hard zone topology, fully placed in another zone. The record is a `TaintToleration` rejection its SubGroups collected in a tainted rack of the chosen zone before they were placed in another rack of it. Records of jobs with nothing left pending also occur without the switch (108 and 72 scenarios, against 25 and 10 with it).
  - Two: `minSubGroups` jobs with hard rack topology whose surplus SubGroups do not fit the chosen rack. The record names that rack's nodes, which is accurate because the job is confined to it.
  - One: a `minSubGroups` job **without** topology of its own. The surplus SubGroups that failed in the kept trial are recorded with hint keys of the chosen rack's nodes only, while later searches of that job do try other racks (the trace shows it). This comes from `candidateStaysReachable`, which treats only the chosen HyperNode as reachable for a job without hard topology. It is in the code at `6cbb5f4c3` and produces the same kind of record without my switch (2 and 1 scenarios, against 3 and 1 with it). I did not change it, as it is outside this phase. From reading `ComputeSkip`, the pods named in such a record are skipped in later sessions until the record is woken. I did not run the real cache, so I do not know what wakes it besides events on those nodes, or how long that takes. I recommend someone decides whether this needs its own fix.
- **Surplus SubGroups of `minSubGroups` jobs** can be fewer with the switch (section 2). I documented it and did not try to avoid it; decision 1 is the lever if this is not acceptable.
- **Nomination.** As with P3b, a nomination is tried only in the first candidate tried, which is now the best-ranked one. I tested one scenario per shape, not that this can never cost a placement that preemption prepared elsewhere.
- **Random scenarios** are single-job, at most 4 zones × 3 racks × 3 nodes, with one seed set; they are scratch tests, not in the commits (sources in `evidence/p6/scratch-harness/`). The committed differential is `TestAllocateRankVerifySubGroupJobPlacesTheSameJobs` over the benchmark cases and the named scenarios.
- **Benchmarks** were run under load with `-benchtime=3x`; the column without any switch was not re-measured on the final tip, and the commit message of `bfc788f3f` cites the numbers of the intermediate tip.
- **One flake seen once, not reproduced:** `TestAllocateRankVerifyWithResourceClaim/a_job_with_a_SubGroup/the_best_rack_is_zone-0-rack-1` failed in one mutation-check run at load ≈ 30 (`uthelper.CheckBind` waits 300 ms for the bind). 40 repetitions and two re-runs passed. The same wait exists in the P3b rows of that test.
- **Events and metrics** were only read in the code, not tested.
- **`go build ./...`** exits 1 at `example/custom-plugin` (section 5). I did not run it on `6cbb5f4c3` to confirm it fails there too; I infer it from the package being a plugin that my commits do not touch.

## Review fixes

All items of the coordinator's list are applied and gated. The must-fix is resolved: in 9,000 random scenarios, no job that is bound with the switch off waits with it on (486 before the fix). One thing is done differently from the instruction, and two branches of the new code are not covered by a test; both are named below.

Sections 1–6 above describe the state before the review. Where they say that a job can wait with the switch where it is bound without it, this section supersedes them.

### Commits

Same three commits, restacked on `6cbb5f4c3`; no "address review" commit. `git status --short` is empty and the branch is checked out.

| Was | Now | Subject | What changed |
|---|---|---|---|
| `69d7ba958` | `0f36d2b09` | feat(allocate): score the HyperNodes of a job with SubGroups beforehand | one test row (R21) |
| `bfc788f3f` | `e66a85dd5` | feat(allocate): rank the HyperNodes of a job with SubGroups | the fix of item 1, tests of items 1, 2 and 4, a benchmark row, the message |
| `0edb15aad` | `d8a41c4db` | docs: describe subGroupJobRankVerifyEnable | item 3, the message |

### Item 1 (must-fix): a job that would be bound no longer waits

**What.** In `verifyRankedForJob` (`rank_verify.go`, commit `e66a85dd5`), for a job with SubGroup policy in a tier of more than one candidate:

- A trial that leaves the job ready (`ssn.JobReady(job)`) is kept at once, as before.
- A trial that leaves it only waiting is discarded and remembered while the tier has other candidates.
- When no candidate of the tier made the job ready, the remembered candidates are tried again in rank order and the first trial that works is kept.
- The trial in the last candidate is kept at once when no earlier candidate waited.

Jobs without SubGroups go through the same function and are untouched: they keep their first trial that works, ready or not.

**Differential** (`evidence/p6/review-fixes/random-differential.txt`). One random job with SubGroup policy per scenario, classified as the reviewer did (bound = `JobReady` and at least one bound task; waiting = not ready with tasks Allocated or Pipelined). "Before" is the same tree with the preference switched off through `go test -overlay`. The numbers are the same with and without `hyperNodeFitBoundEnable`.

| Terminating pods | Scenarios | Bound off | Bound off → waiting on, before | after | Waiting off → bound on, before | after |
|---|---|---|---|---|---|---|
| on about 1/6 of the nodes (6 seeds) | 6,000 | 4,029 | 459 (11.4 %) | **0** | 2 | 109 of 397 waiting off |
| one pod in about 1/6 of the scenarios (3 seeds) | 3,000 | 2,176 | 27 (1.2 %) | **0** | 0 | 4 of 27 waiting off |

No job went from placed to unplaced or back, and no hard-topology violation, in any run. The "waiting off → bound on" cases are the intended effect of the preference: the search that tries all lets the scores decide between a candidate that binds and one that waits.

**Tests** (all in `rank_verify_test.go`, commit `e66a85dd5`, unless noted):

| Point of the instruction | Test |
|---|---|
| the reviewer's repro, bound in zone-1 in every mode | `TestAllocateRankVerifySubGroupJobPrefersReady/the_best-ranked_zone_waits_and_the_other_binds` × {no argument, trying all, rankVerify, subGroupJobRank, + fitBound} |
| every candidate only waits | `…PrefersReady/both_zones_wait`: the best-ranked zone, pipelined, after 3 trials and 2 discards |
| (i) the tier stops at the first ready candidate | `…PrefersReady/the_best-ranked_zone_binds_and_the_other_waits` and `…/the_best-ranked_zone_waits,_the_next_one_binds_and_the_last_one_is_not_tried` (callback counts); `TestAllocateRankVerifySubGroupJobCallbacks` passes unchanged |
| (ii) a trial that is tried again leaves what a first trial leaves | `TestAllocateRankVerifySubGroupJobTriedAgain`: the same fixture with the waiting zone ranked first (tried again) and ranked last (kept at once) gives the same statuses, nodes, messages, fit error, last transactions, allocated and nominated HyperNodes |
| (iii) a job that is ready already | `TestAllocateRankVerifySubGroupJobReadyAlready`: the second search keeps the first trial that places a task, 1 discard in total |
| (iv) `markUncacheableForUntried`, `placedWithLeftOut` | existing rows, still passing; mutants of both are noticed |
| (v) unrankable tiers | existing rows of `TestAllocateForJobSubGroupScores`, unchanged |
| discard and retry with a ResourceClaim | `TestAllocateRankVerifyWithResourceClaim`, two new rows: the job is bound in the other rack after its trial in the best rack allocated the device and was discarded; and it is placed in the best rack a second time when no other rack holds it |
| the path of jobs without SubGroups, pinned | `TestAllocateRankVerifyPipelinedJob/a_job_without_SubGroups,_in_the_best-scored_rack_although_another_rack_would_bind_it`: the job waits. I checked in a scratch run that it waits there without any argument too |

The benchmark fixture has a new small case, "a job whose SubGroups fill a rack each is bound beside a zone in which it can only wait", so every test that walks `searchBenchTestCases()` runs it as well.

**Done differently, and why.**

- **All waiting candidates are remembered, not only the first.** They are tried again in rank order until one works. When the second trial of the first one works, which is every case I could construct, this is exactly what was asked for. It differs only when that trial fails, which needs a trial that is not repeatable (random ties without `deterministicTieBreakEnable`); then the next waiting candidate is tried instead of giving up the tier, and the failed trial's rejections go to the record of an unplaced job.
- **Nominations are restored before a candidate is tried again.** This was not asked for by name, but point (ii) needs it: a trial in another candidate drops the nomination of a SubGroup for good, so the second trial would otherwise place the job differently from the first and the job would lose its nomination. `TestAllocateRankVerifySubGroupJobWaitsOnNomination` pins both outcomes: bound in the other zone with the nomination dropped, as the search that tries all does; or waiting on the nominated nodes with the nomination kept.

**Found on the way, not changed.**

- A pod with a ResourceClaim that is not allocated yet cannot wait at all: pipelining it fails in the DRA reserve step ("claim allocation not found for node") in every mode. The ResourceClaim rows therefore use a second task that waits.
- A SubGroup of one task loses its nominated HyperNode whenever the status of that task changes (`SubJobInfo.deleteTask` clears it when the last task leaves). One nomination row covers such SubGroups; only the nodes can be asserted there.

### Item 2 (should-fix): cache rows for R7 and R17

Commit `e66a85dd5`.

- `TestAllocateFitBoundUnschedulableJobCache`: the row with a SubGroup job ("a zone that the total resources remove for the job and a rack that is left out for a SubGroup") also runs with `subGroupJobRank`. The reviewer's R7, limited to jobs with SubGroups, fails exactly `…/rankVerify=true/fitBound=false/subGroupJobRank`.
- `TestAllocateRankVerifyUnschedulableJobCache`: new row "a job with SubGroups that is placed without one of them", recorded with every search. R17, limited to jobs with SubGroups, fails exactly its `subGroupJobRank` sub-row.

### Item 3 (should-fix): documentation and commit message

- **User guide** (`d8a41c4db`): the table row; a candidate in which the job can be bound is preferred within a tier to one in which it can only wait, and a job that is bound without the argument is bound with it; what a terminating pod uses counts as in use for the score; a waiting candidate is tried a second time; nominations of a job that can only wait; the scorers are asked per tier and per search of the job; the cache sentence now ends "…others that its hard topology still allows".
- **Message of `e66a85dd5`**: the same points, and the benchmark table re-measured on the final tree with the load stated.
- **`candidateStaysReachable`**: left out of the guide, as instructed. The rerun of my cache comparison agrees with the reviewer that the switch does not make it worse (jobs without topology of their own, pods pending, recorded: 3 and 1 with the switch against 2 and 1 without; 1 and 0 against 1 and 0 with terminating pods).

### Item 4 (nits)

- `evidence/p6/mutations.json`: the "unsorted sum" mutant is marked `uncovered` with the reason. The list that produced the old log is kept as `mutations-0edb15aad.json`.
- R24: `TestParseArgs` step "nor is it reported again when another argument changes" (`e66a85dd5`).
- R21: row "a zone scores positive infinity" in `TestRankHyperNodesForSubGroupJob` (`0f36d2b09`).
- R7, R17, R21 and R24 are in the list, with the mutants of the new code.
- Nit 6 (the upstream 300 ms bind wait) and nit 7 (`TestParseArgs` swaps the global klog output) are left as they are.

### Item 5: gates on `d8a41c4db`

Logs in `evidence/p6/review-fixes/`.

| Gate | Result |
|---|---|
| per commit (`0f36d2b09`, `e66a85dd5`): build, vet, tests of allocate and conf | `ok` both |
| `gofmt -l pkg/ cmd/` | no output |
| `go build ./...` | exit 1 only at `example/custom-plugin`, as before; `./pkg/... ./cmd/...` exit 0 |
| `go vet` allocate, framework, conf, gang | exit 0 |
| `go test -count=1 ./pkg/scheduler/...` | 58 `ok`, 0 `FAIL` |
| `go test -race -shuffle=on -count=1` allocate, framework, gang | `ok` 51.0 s, 1.2 s, 1.1 s |
| `GOTOOLCHAIN=go1.26.11 make lint` | `0 issues.` |
| off path against `6cbb5f4c3` | 4 dumps of 1,000 scenarios × 4 argument sets byte-identical: jobs with and without SubGroups, with terminating pods on 1/6 of the nodes and without |
| jobs without SubGroups, switch on against off | 2 × 1,000 scenarios × 2, no difference in statuses, nodes, messages or callback counts |
| cache record of unplaced jobs, switch on against off | 2 × 1,500 scenarios × 2, no difference |
| mutation list (`evidence/p6/mutations.json`, 45 mutations) | 41 noticed by a test, 3 recorded as not covered (the unsorted sum and the two branches named below), 1 equivalent; exit 0 |

**Forced-on suites** (57 packages `ok`, only `actions/allocate` fails):

| Forced | Failing tests and subtests | Before the review |
|---|---|---|
| `rankVerify` | 40 | 39 |
| `rankVerify, subGroupJobRank` | 57 | 54 |
| `deterministicTieBreak, rankVerify, fitBound` | 121 | 116 |
| all four | 136 | 129 |

What is new, each a test that asserts the behaviour with a switch off:

- `TestParseArgs/nor_is_it_reported_again_when_another_argument_changes` (every forced set): asserts the exact options.
- `TestAllocateRankVerifyPipelinedJob/a_job_with_a_SubGroup,_after_trials_in_the_racks_before_it_by_name` (with `subGroupJobRank`): pins where the search that tries all makes the job wait; with the switch it is now bound in the rack that binds it.
- `TestAllocateFitBoundUnschedulableJobCache/…/fitBound=false/subGroupJobRank` (with `fitBound`): expects the record without the fit bound.
- `TestAllocateRankVerifyUnschedulableJobCache/a_job_with_SubGroups_that_is_placed_without_one_of_them/*` (with `fitBound`): with the fit bound the rack is left out for the large SubGroup and the placed job is not recorded.

**Benchmarks** (`evidence/p6/review-fixes/benchmark.txt`). `-benchtime=3x`, load average 10–13, "before" and "after" alternating, 4 runs each; ms/op as min–max. "Before" is the same tree with `rank_verify.go` of `0edb15aad`.

| Row, both switches | Before | After |
|---|---|---|
| 1024 nodes, 64 racks, a job fits a rack | 50.4–59.4 | 48.3–55.9 |
| 64 nodes, 64 racks, 2 zones | 17.7–18.2 | 16.1–20.1 |
| 128 nodes, 128 racks, 16 zones | 17.5–17.9 | 17.0–17.9 |
| failure, 1024 nodes | 124–139 | 131–171 |
| new: 128 nodes, 16 zones, the jobs can only wait in the fullest zone | cannot run: the jobs wait | 23.4–31.7 |

The success rows are not slower, and their callback counts are identical. In the new row every second job has one waiting trial discarded (384 task attempts and 128 deallocate events, against 256 and 0 without the waiting zone). With `rankVerify` alone, one run each: 2253, 41, 210, 138 and, for the new row, 211 ms.

### Not done, not covered, uncertain

- **Two branches of the new code are not covered**, and are recorded as `uncovered` in the mutation list: a second trial that fails, and the rejections of a first trial being replaced by those of the second. Both show only when a trial is not repeatable, which I could not construct in a test.
- **A job that can only wait costs more than before the fix:** every candidate of the tier is tried in each session while it waits, plus one more trial. That is what the search that tries all costs; the benchmark has the row above.
- **The preference applies within a tier only.** A job that can wait in a narrower tier and be bound in a wider one waits, with and without the switch. This follows from the code; no test pins it.
- **"Ready" is `ssn.JobReady(job)`.** A `minSubGroups` job that is ready with the SubGroups it needs in the best-ranked candidate stays there even if another candidate would bind more of its SubGroups.
- **Only the documentation points of the coordinator's list were changed.** `subagents/p6-regression-review.md` (§5) names three more sentences of the guide as too wide (jobs searched after this one, the HyperNode recorded on the PodGroup, "in the first session" for the warning). I did not touch them.
- No Kind, no e2e. Multi-session behaviour of a waiting job is reasoned, not run. The benchmark column without any switch was not re-measured.

## Docs batch

The notes on `subGroupJobRankVerifyEnable` now state S1–S6 and correct items 2–5 of §5 of `subagents/p6-regression-review.md`. Only the user guide and two commit messages changed; the code outside `docs/` is byte-identical to `d8a41c4db`.

### Commits

| Was | Now | Subject | What changed |
|---|---|---|---|
| `0f36d2b09` | `0f36d2b09` | feat(allocate): score the HyperNodes of a job with SubGroups beforehand | nothing |
| `e66a85dd5` | `87fac723b` | feat(allocate): rank the HyperNodes of a job with SubGroups | the message only (the tree is that of `e66a85dd5`) |
| `d8a41c4db` | `c9478ca04` | docs: describe subGroupJobRankVerifyEnable | the notes, the message |

### What the notes say now, and what each statement rests on

| Point | Statement in the guide | Rests on |
|---|---|---|
| §5 item 2, S2 | A job that is placed without the argument is placed with it, given the same state of the cluster; placed means bound or waiting. It holds for one job: jobs searched after it in the session can be placed elsewhere, lose their place or gain one. | My differential: 0 of 9,000 single jobs go from placed to unplaced. The analyst: 0 of 13,145; of 230 later jobs 138 elsewhere, 2 lost, 1 gained. |
| after the fix | A job that is bound without the argument is bound with it; one that waits without it can be bound with it. | My differential: 0 of 6,205 bound → waiting; 113 of 424 waiting → bound. |
| §5 item 3, S3 | The tier of the candidates is the same. The HyperNode recorded on the PodGroup (`volcano.sh/job-allocated-hypernode`) can be of a wider or narrower tier for a job that already runs in part or needs fewer SubGroups than it has, unless a hard topology holds the later pods to the HyperNode of the others. | The analyst: candidate tier 0 of 4,708 differ; recorded HyperNode wider 3, narrower 6 of 540. I did not measure this myself. |
| §5 item 4 | The warning is logged when the scheduler starts with such a configuration and each time the configuration changes to it, not in every session. | `TestParseArgs`; the analyst's Kind runs for the start. |
| §5 item 5, S5 | The scorers are asked about each candidate alone, before anything is placed, in every ranked tier and every time the job is searched: every session while it is pending, and again for each SubGroup a job does not need. A plugin that scores only in relation to the other HyperNodes of a call gives every candidate the same score, so the order of equally scored candidates decides. `network-topology-aware`'s preference for the HyperNode in which the SubGroup already has pods does not apply to the candidates of the job. | `TestRankHyperNodesForSubGroupJob` (one candidate per call, the count); the analyst's `TestP6ScoreCalls` and Kind `nofit`; the last two sentences follow from the code (a call with one HyperNode has no tie to break) and no test pins them. |
| S1 | Unchanged wording for "more or fewer", plus: a job with a hard topology stays in the chosen HyperNode, so SubGroups it has no room for stay pending for as long as it has none. | The analyst: 13 jobs fewer, 11 more of 861; my earlier run: 32 fewer, 61 more of 2,386. |
| S4 | Already stated (the reasons of the chosen HyperNode; a leftover pod is `Unschedulable`). Not changed. | `TestAllocateRankVerifyLeftoverTasks`, `TestAllocateRankVerifyPipelinedJob`. |
| S6 | Far fewer placed jobs are cached than without the argument; the pods such a job has left over are tried again in every session. | The analyst: 593 instead of 2,937 of 13,145. My cache comparison: 39 instead of 124 of 1,107, and 18 instead of 83 with the fit bound. |
| ResourceClaim | The sentence also names a pod with a PersistentVolumeClaim that is bound once the pod is scheduled (`WaitForFirstConsumer`). | The analyst's Kind `pvc` run only. No unit test covers it. |

The guide carries no numbers, as the other notes do not. The message of `87fac723b` repeats the first three rows in the paragraph that used to say "The layer is the same, and a job that is placed without the argument is placed with it".

### Checks

Logs in `evidence/p6/docs-batch/`.

| Check | Result |
|---|---|
| per commit (`0f36d2b09`, `87fac723b`): build, vet, tests of allocate and conf | `ok` both |
| `GOTOOLCHAIN=go1.26.11 make lint` on `c9478ca04` | `0 issues.` |
| `git diff d8a41c4db c9478ca04` outside `docs/` | empty |

The other gates of "Review fixes" were not run again: no code changed.
