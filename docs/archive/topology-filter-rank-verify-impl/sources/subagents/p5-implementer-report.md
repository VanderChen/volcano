# P5 implementer report — the decision record and its output

Task 015, phase P5. Worktree `<workspace>/volcano-015-p5`, branch
`feat/015-topology-filter-rank-verify-impl-p5-decision-record`.

**Status: implemented, rebased on the final P9b tip, both reviews and the second pass of the code review answered
(§12), gates green on the new tip `a3f12ac8e`; not verified on Kind (not mine to do).** Everything below that is not
marked otherwise was run by me; §11 lists what was not. The numbers of §6 and §9 are those of the final tip
`a3f12ac8e`; §8 says which rows of the mutation list ran on it and which on the trees before it. Earlier states are
kept with the report as it was then: the reviewed tip `9b972fccd` in `evidence/p5/reviewed-9b972fccd/`, the tip of the
review round `8f3f6bd99`, which the second pass read, in `evidence/p5/review/second-pass-reviewed-8f3f6bd99/`.

## 0. Tips

| | commit | what |
| --- | --- | --- |
| base | **`e39182339`** | the final tip of P9b (block "FINAL TIPS FOR THE COORDINATOR" in `evidence/p9b/progress.md`) |
| **P5** | **`a3f12ac8e`** | five commits on `e39182339`, rebuilt after the second pass of the code review; the branch points here. §6, §9 and the gates ran on this tree; §8 says what of the mutation list did. The same tree as tag `wip/015-p5-6` = `6e6e5701d` |
| tip of the review round, read by the second pass | tag `review/015-p5-2` = `8f3f6bd99` | five commits on `e39182339`; evidence in `evidence/p5/review/second-pass-reviewed-8f3f6bd99/`. `git diff 8f3f6bd99 a3f12ac8e`: 8 files, +326 −119 — `api/job_info.go` (S7), `decision_record.go` (N11, the function `searchSummary`), `cache/cache.go` (N12), their tests, the two documents (§12.4) |
| first rebuild of the review round | `a1fcebe69` (the same tree as tag `wip/015-p5-4` = `c65415a65`, which is `9b972fccd` plus seven wip commits) | everything was run on it once (`evidence/p5/review/first-run-a1fcebe69/`); its mutation run found two gaps in the metrics test. **`git diff a1fcebe69 8f3f6bd99`: two rows more in `metrics/hypernode_search_test.go` (+18 lines) and one comment in `api/job_info.go`; no other difference** |
| last wip tip of the review round | tag `wip/015-p5-5` = `b864eda49` | `a1fcebe69` plus one wip commit (the two test rows and the comment); **the same tree as `8f3f6bd99`** (`git diff wip/015-p5-5 8f3f6bd99` is empty) |
| reviewed | tag `review/015-p5` = `9b972fccd` | the five commits the code review and the behaviour/regression review read; evidence in `evidence/p5/reviewed-9b972fccd/` |
| start | `35370f0ce` | the work-in-progress tip of P9b that the prompt named |
| before the rebase | tags `wip/015-p5-1` = `67f114ba0`, `wip/015-p5-2` = `dc79da3bc`, `wip/015-p5-3` = `33ab12088` | the first round on `35370f0ce`; evidence in `evidence/p5/before-rebase/` |

History of the branch: first round on `35370f0ce`; rebased once onto `e39182339` (`git rebase --onto e39182339 35370f0ce`,
one conflict in `docs/design/metrics.md`, production code of P5 byte for byte the same) → `9b972fccd`, reviewed; review
round → `a1fcebe69` → `8f3f6bd99`, read by the second pass of the code review → `a3f12ac8e`. The two bases have the same
production code
(`git diff 35370f0ce e39182339 -- '*.go' ':!*_test.go'` is empty).

What ran on which tree:

| | reviewed tip `9b972fccd` (`evidence/p5/reviewed-9b972fccd/`) | review round (`a1fcebe69`, then `8f3f6bd99`) | **second pass: final tip `a3f12ac8e`** |
| --- | --- | --- | --- |
| the reviewers' experiments E1, E2, E3, E5 | **run on the unchanged `9b972fccd` first** (`evidence/p5/review/e1-e5-on-reviewed-9b972fccd.txt`) | committed as tests | pass (gates); **S7 run against the rule of `8f3f6bd99` first** (`evidence/p5/review/second-pass/s7-on-reviewed-8f3f6bd99.txt`) |
| E4 (single `-benchtime=1x -benchmem` runs) | record on, V(0) and V(3) | base `e39182339`, wip tip `ad433b380` | **not rerun.** `git diff ad433b380 a3f12ac8e -- '*.go' ':!*_test.go'` is the second pass: `reportedSearchSummary`, `searchSummary` and `RecordJobStatusEvent`, none of them in the search loop (§12.4 for what each allocates) |
| gates (`tools/gates.sh`), extra gates | all ok | all ok, on both trees | **rerun on `e39182339..a3f12ac8e`** — §9 |
| forced-on suites | 4 runs | 4 runs, on both trees | **rerun on `a3f12ac8e`** — §9 |
| off-path differential against `e39182339` | 19 200 sessions per tree identical | identical, on both trees | **rerun on `a3f12ac8e`** — §6 |
| differential without/with the argument | 3 360 scenarios, 0 problems | 0 problems, on both trees | **rerun on `a3f12ac8e`** — §6 |
| mutation list | 196 rows | all 212 rows on `a1fcebe69`; 26 rows rerun on `8f3f6bd99` | **38 rows on `a3f12ac8e`: every row of the files in `api` and `cache`, and the rows of the summary** — §8 |

The root disk of the host was full at about 16:00 UTC (the coordinator's note), during the mutation run of the reviewed
tip; that run was checked row by row against the run before the rebase (report of the reviewed tip, §8). No command of
the review round failed with "no space left on device" or a missing cache file. The mutation runs of the review round
use a build cache of their own in my scratch directory (`VC015_GOCACHE_DIR`), deleted by the tool at the end.

## 1. Summary

The allocate action gets the argument `hyperNodeDecisionRecordEnable` (`conf.EnableHyperNodeDecisionRecordKey`, field
`decisionRecord` of `searchOptions`), off by default. It takes effect only together with `hyperNodeRankVerifyEnable`;
alone it is ignored, with one warning when the configuration begins to ask for it alone (the handling of
`subGroupJobRankVerifyEnable`).

With it, the search for a HyperNode records one verdict for every candidate of a job and of each of its SubJobs
(`pkg/scheduler/actions/allocate/decision_record.go`). The record is a by-product: no trial is added, removed or
reordered. It is read in three places:

1. A job for which no HyperNode is found reports a third part, `Search:`, between `HyperNode:` and `Node:` of what
   `JobInfo.FitError` returns, which is the message of the `Unschedulable` condition (gang plugin) and of the
   `Unschedulable` event (scheduler cache) of the PodGroup. It holds counts by tier and verdict only, the widest tier
   first. A job that has a task with resource requests that is allocated or waits on a node when the message is
   built does not report it (review, M1 and S7): a later action of the session placed it, or an earlier search of the
   session left tasks of it waiting (§3.2). A pod without requests, which `backfill` places, does not count.
2. Five metrics `volcano_hypernode_search_*` count every search of a job and of a SubJob.
3. A job that is placed logs one line at V(3); at V(4) every layer of every search logs the verdict of each candidate,
   and a job that is not placed logs its summary.

The pods report what they report without the argument.

## 2. Commits

`git log --oneline e39182339..a3f12ac8e` (the five commits, rebuilt from the tree of `wip/015-p5-6` with
`evidence/p5/commits/build-commits.sh`; the messages are `evidence/p5/commits/msg1..5.txt`):

| commit | what it does | changed by the review round | changed by the second pass |
| --- | --- | --- | --- |
| `7f3143871` feat(metrics): count the searches of the allocate action for a HyperNode | `pkg/scheduler/metrics/hypernode_search.go`: the five metrics and `RegisterHyperNodeSearchDecision`; its test. Nothing registers yet. | S3: the series of a unit are looked up once; two test rows (mutations M2, M3) | — (the same content as `4bf098494`) |
| `ef59ccab1` feat(api): let a job report a summary of its search for a HyperNode | `JobInfo.SearchSummary`; `FitError` reports it as the part `Search:`; `FitErrorForTasks` and the fallback of `RecordJobStatusEvent` keep it out of the pods; `FormatJobSchedulingDimensions`. Nothing sets the field yet. | M1: no summary for a job with a task that is allocated or waits; N2: the fallback text is built when a task needs it | **S7**: only a task with resource requests keeps the summary back; **N12**: `RecordJobStatusEvent` holds nothing more than at the base for a job without a summary |
| `13876c40b` feat(allocate): add the record of what a search decides about HyperNodes | `decision_record.go` without the three functions that read the action: verdicts, the verdicts of a layer, the counts of a search, the decision of a job, the summary; `TestLayerVerdicts`, `TestLayerVerdictsTable`, `TestSearchSummary`. Nothing uses the types yet. | S2 (reasons are kept as the search has them and made texts for a line), S4 (widest tier first), N1, N3 (256 rows in a line), N7 (message) | **N11**: the summary leaves out the widest tiers, by number and by length |
| `37972af8d` feat(allocate): add an option to record what the search decides about HyperNodes | The key, the option with the handling of the illegal combination, the hooks in `allocate.go`, `rank_verify.go`, `fit_bound.go` (2 lines) and `order_retry.go` (1 line), and the tests, among them the file `decision_record_sessions_test.go`. | S2 (the rows are released when the search of the job ends), the layer functions kept inlinable (E4), tests E1, E2, E3, E5, E6, T5, T7, T8, T10, T11 | the test of S7 (`TestAllocateDecisionRecordAfterLaterAction`, the former `…OfJobThatPreempts` with a row for backfill) |
| `a3f12ac8e` docs: describe hyperNodeDecisionRecordEnable | User guide (row and notes), `docs/design/scheduling-reason.md`, `docs/design/metrics.md`. | S5, N8, N10, D0–D8 | S7, N11, **N13** |

Every commit builds, passes `go vet` and the tests of the packages of `tools/gates.sh` (§9). Every message has the
`Co-authored-by: Copilot` trailer and is signed off. Production code: 10 files, +1 569 −17 lines, of which
`decision_record.go` is 1 207 and `metrics/hypernode_search.go` 183; tests: 7 files, +3 155 −91 lines (the removed lines
are the loop of `TestAllocateForJobFitErrors` and of `TestAllocateRankVerifySubGroupJobFitErrors`, which got one more
dimension; the rows without the argument are pinned as before); docs: 3 files, +208 lines.

What P5 adds to the files of the retry: one line in `order_retry.go` (`alloc.decisions.retryEnded(...)` in
`endOrderRetry`). Nothing in `order_retry_prechecks.go`, `order_retry_kinds.go` or `framework/session_plugins.go`.

## 3. What changes for a user

### 3.1 The message of a PodGroup that is not placed

The golden rows are those of `TestAllocateForJobFitErrors` (a job of two pods of 4 CPUs that must share one of four racks
of four 8-CPU nodes) and of `TestAllocateRankVerifySubGroupJobFitErrors` (a job of two SubGroups of two pods that must
share a zone, each SubGroup a rack; three zones of two racks). The rows without the argument are unchanged and still
pinned; with the argument and `hyperNodeRankVerifyEnable` the text is the old text with `; Search: <summary>` put in
after the HyperNode summary. `<HN>` stands for
`HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4`.

One row in full (the last rack is tried after racks whose resources are short; with `hyperNodeFitBoundEnable`):

```text
old  pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. <HN>; Node: job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: 4 node(s) didn't match Pod's node affinity/selector.
new  pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. <HN>; Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources; Node: job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: 4 node(s) didn't match Pod's node affinity/selector.
```

The gang plugin puts `2/2 tasks in gang unschedulable: ` before it in the condition, the cache in the event
(`TestAllocateDecisionRecordAcrossSessions` reads both where the scheduler writes them).

The part that is added, by row:

| Row of `TestAllocateForJobFitErrors` | with `hyperNodeRankVerifyEnable` | and with `hyperNodeFitBoundEnable` |
| --- | --- | --- |
| no node of any rack has room for a task | `no placement found, tier-1: 4 failed verification` | `no placement exists, tier-1: 4 skipped by resources` |
| every rack has room for one of the two tasks | `no placement found, tier-1: 4 failed verification` | `no placement exists, tier-1: 4 skipped by resources` |
| the last rack fails for another reason than the racks before it | `no placement found, tier-1: 4 failed verification` | `no placement exists, tier-1: 4 skipped by resources` |
| the racks score in the reverse order of their names | `no placement found, tier-1: 4 failed verification` | `no placement exists, tier-1: 4 skipped by resources` |
| racks that fail the first task score between racks that place it | `no placement found, tier-1: 4 failed verification` | `no placement exists, tier-1: 4 skipped by resources` |
| the first rack is left out for the SubJob (no `minResources`) | `no placement found, tier-1: 3 failed verification, 1 skipped by resources` | `no placement exists, tier-1: 4 skipped by resources` |
| the last rack is tried after racks whose resources are short | `no placement found, tier-1: 4 failed verification` | `no placement found, tier-1: 1 failed verification, 3 skipped by resources` |
| a rack whose resources are short comes after racks that are tried | `no placement found, tier-1: 4 failed verification` | `no placement found, tier-1: 3 failed verification, 1 skipped by resources` |

| Row of `TestAllocateRankVerifySubGroupJobFitErrors` (with or without `subGroupJobRankVerifyEnable`) | without the fit bound | with the fit bound |
| --- | --- | --- |
| the first zone by name is tried last, and the zones fail for different tasks | `no placement found, tier-2: 3 failed verification; tier-1: 6 failed verification` | `no placement found, tier-2: 1 failed verification, 2 skipped by resources; tier-1: 1 failed verification, 5 skipped by resources` |
| equally full zones fail for the same task | `no placement found, tier-2: 3 failed verification; tier-1: 6 failed verification` | `no placement exists, tier-2: 3 skipped by resources; tier-1: 6 skipped by resources` |

**Changed by the review (S4): the tiers are listed widest first**, as the part `HyperNode:` next to it lists them
(`tier-3 …; tier-2 …; tier-1 …`); at the reviewed tip the two rows read `tier-1: …; tier-2: …`. The record itself keeps
the tiers narrowest first, the order the search takes them in. The rows of `TestAllocateForJobFitErrors` have one tier
and read as before.

Other forms: `no placement exists, no hyperNode is available` (every HyperNode was removed before the search);
`n not selected` and `n not evaluated` as further counts of a tier (only on error paths of a search that places
nothing). **Changed by the second pass (N11)**: the summary names at most 8 tiers and is at most 512 bytes long, and
for both limits it leaves out tiers **from the widest on** and counts them in front of the others — the narrowest
tiers, in which the search begins and which hold the most candidates, are the ones it names:

```text
no placement found, 3 wider tiers not listed; tier-8: 1 failed verification; tier-7: 1 failed verification; …; tier-1: 1 failed verification
no placement found, 1 wider tier not listed; tier-8: …
```

(At `8f3f6bd99` the same job read `no placement found, tier-11: …; …; tier-4: 1 failed verification; and 3 more tiers`:
after S4 the cut had come to drop the narrowest tiers.) With long tier names more tiers are left out until the summary
fits, the count of those left out being part of the length; only a single tier that is too long alone is cut, at a
character boundary, with `...`.

The grammar (`searchSummaryFormat` in `decision_record_test.go`, asserted on every summary of the scenario tests, of the
20-session test and of the differential):

```text
no placement (found|exists), no hyperNode is available
no placement (found|exists), (<n> wider tier(s) not listed; )?<tier>: <n> <verdict>(, <n> <verdict>)*(; <tier>: <n> <verdict>(, <n> <verdict>)*)*
<verdict> = failed verification | skipped by resources | not selected | not evaluated
```

It has no place for a HyperNode name, a rank, a score, a round or anything of the retry.

**When the part is not reported (review, M1; second pass, S7).** `JobInfo.FitError` leaves the part out for a job
that has a task **with resource requests** in status `Pipelined` or `Allocated` when the message is built. The search
that leaves a summary places nothing, so within the allocate action such a job has neither; an action that runs after
it in the session (`preempt`, `gangpreempt`, `reclaim`) can still place the job by evicting pods. Before the fix of M1
(E1 on `9b972fccd`):

```text
2/2 tasks in gang unschedulable: pod group is not ready, 2 Pipelined, 2 minAvailable. HyperNode: 4/4 hyperNodes available: tier-3 1/1; tier-2 1/1; tier-1 2/2; subJob ns/job/worker-worker: …; Search: no placement exists, tier-1: 2 skipped by resources; tier-2: 1 skipped by resources; tier-3: 1 skipped by resources
```

After it the condition is the one without the argument (`TestAllocateDecisionRecordAfterLaterAction`, row "a job that
preempt lets wait reports no summary": allocate and preempt in one session, the texts with and without the argument
are equal and hold `2 Pipelined`). `JobInfo.SearchSummary` keeps the summary (the V(4) line and the metric of the search
are those of the allocate action).

A task without resource requests does not count (S7). The search does not place it — `allocate` leaves it to
`backfill` — and `backfill`, which is in the default action list, gives it a node in every session; while the job is
not ready the task stays `Allocated`. With the rule of `8f3f6bd99` a job with such a pod (a launcher beside workers
with a hard topology) reported no summary for as long as it was pending. Row "a job of which backfill places a pod
without resource requests reports its summary" of the same test — **run against the rule of `8f3f6bd99` first: it
fails there**, the condition has no `Search:`; with the fix:

```text
without  2/3 tasks in gang unschedulable: pod group is not ready, 1 Allocated, 2 Pending, 3 minAvailable; Pending: 2 Unschedulable. HyperNode: 4/4 hyperNodes available: tier-3 1/1; tier-2 1/1; tier-1 2/2; subJob ns/job/worker-worker: 0/4 hyperNodes available (minResource: cpu 8000.00, memory 2147483648.00, pods 2.00): tier-3 0/1 (1 minResource); tier-2 0/1 (1 networkTopology); tier-1 0/2 (2 networkTopology)
with     … the same …; Search: no placement exists, tier-3: 1 skipped by resources; tier-2: 1 skipped by resources; tier-1: 2 skipped by resources
```

### 3.2 What does not change

Placements, the trials and their order, the calls of the plugins, the conditions and events of the pods, the records of
the unschedulable job cache, the annotations of the PodGroup. With the argument off, and with it on without
`hyperNodeRankVerifyEnable`: everything, except that the V(3) line `Search options of the allocate action changed` has
the key `hyperNodeDecisionRecord` more, and that the warning is logged in the second case (§6).

A job that is placed, also one that waits for resources that are being released, and also one that the retry with other
orders places, reports no summary. Neither does a job of which a later action of the session lets a task with resource
requests wait, or allocates one (M1, S7).

What the scheduler writes is the condition and the event of the PodGroup. The job controller copies the message of the
condition into the `PodGroupPending` event of a Volcano Job (`pkg/controllers/job/job_controller_actions.go`, read, not
run), so `kubectl describe` of the Job shows the summary too (regression review, D1; the guide says so).

A job can be searched more than once in a session: a job that is ready and has pods left beyond `minAvailable` is put
back and searched again for them (`allocate.go`, "put the job back"). Every search is counted in the metrics and
logged; the record and `JobInfo.SearchSummary` are those of the last one. So a job whose first search placed it and
whose second search found nothing for the pods that are left holds the summary of the second search
(`TestAllocateDecisionRecordOfJobSearchedAgain`, added after I had first written here, from reading the code, that
nothing reports it — the test showed otherwise):

- the gang plugin writes no `Unschedulable` condition for a job that is ready, with or without the argument;
- the cache records the `Unschedulable` event of the PodGroup while its phase is `Pending` or `Inqueue`, which it
  still is in the session that makes the job ready (the placed pods are `Binding`, and the phase counts bound pods).
  That event exists without the argument; with it, it carries the summary of the second search:

  ```text
  old  1/3 tasks in gang unschedulable: pod group is ready, 1 Pending, 2 Binding, 2 minAvailable; Pending: 1 Unschedulable. HyperNode: 1/3 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 1/1; Node: job-task-2: In hyperNode zone-0-rack-0: 0/4 nodes are unavailable: 4 Insufficient cpu.
  new  1/3 tasks in gang unschedulable: pod group is ready, 1 Pending, 2 Binding, 2 minAvailable; Pending: 1 Unschedulable. HyperNode: 1/3 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 1/1; Search: no placement found, tier-1: 1 failed verification; Node: job-task-2: In hyperNode zone-0-rack-0: 0/4 nodes are unavailable: 4 Insufficient cpu.
  ```

  Once the pods are bound the PodGroup is `Running` and the event is no longer recorded: the test now runs a second
  session after the pods run (review, T8) — no condition, no event, no write of the PodGroup, with and without the
  argument;
- the pod that is left reports its own reason, without the summary;
- **side effect of M1**: when a search of such a job leaves a task with resource requests waiting on a node
  (`Pipelined`) and the second search finds nothing for another one, the event of that session carries no summary (the regression analyst counted 8 such jobs in
  4 800 sessions of its runs; my differential has 16 among 6 728 summaries, §6). With bound (`Binding`) tasks only, as in the test, the event carries it.

The differential (§6) has such sessions (12 590 lines `Selected hyperNode for job` for 10 156 records that end placed)
and compares their status writes and events.

### 3.3 Log lines

From the runs of `TestAllocateDecisionRecordLogs` (the header of klog left out):

```text
V(3), a job that is placed:
"Selected hyperNode for job" job="ns/job" hyperNode="zone-0-rack-2" tier="tier-1" rank=2 score="42.1875" candidates=4 verdicts="1 selected, 1 failed verification, 2 not evaluated" before="zone-0-rack-3 failed verification [job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: 4 node(s) had untolerated taint(s).]" trials=2 removedBeforeRanking="2 by container rules" subJobSearches="2 searches, 1 placed, 2 candidates: 1 selected, 1 failed verification, 2 trials"

with the fit bound, the candidate before the winner:
before="zone-0-rack-1 skipped by resources [In hyperNode zone-0-rack-1: resources fit at most 0 of 2 required pods: Insufficient cpu.]"

more than 16 candidates before the winner:
before="zone-0-rack-…  failed verification [...]; ...; and 2 more"

V(4), every layer of the search of a job and of a SubJob:
"Verdicts of the candidate hyperNodes of job" job="ns/job" ranked=true verdicts="#1 zone-0-rack-3 score=… failed verification [job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: 4 node(s) had untolerated taint(s).]; #2 zone-0-rack-2 score=… selected; #3 zone-0-rack-1 score=… not evaluated; #4 zone-0-rack-0 score=… not evaluated"
"Verdicts of the candidate hyperNodes of subJob" job="ns/job" subJob="ns/job" within="zone-0-rack-2" ranked=true verdicts="#1 zone-0-rack-2 selected"
"Verdicts of the candidate hyperNodes of job" job="ns/job" ranked=false verdicts="zone-0 failed verification [job-group-0-task-0: In hyperNode zone-0-rack-1: 0/1 nodes are unavailable: 1 node(s) didn't match Pod's node affinity/selector.]"

V(4), a job that is not placed:
"No hyperNode found for job" job="ns/job" search="no placement found, tier-1: 1 failed verification, 1 skipped by resources" candidates=2 trials=1 removedBeforeRanking="2 by container rules" subJobSearches="2 searches, 0 placed, 2 candidates: 1 failed verification, 1 skipped by resources, 1 trials"
```

Keys that appear only when they apply: `rank` (the layer of the winner was ranked), `score` (the candidates carried one;
not for a winner of the retry), `retry` (the retry considered a candidate:
`"3 candidates considered again: 1 placed the job, 1 failed, 1 skipped by resources, 0 with the nodes of another; 2 trials"`).
`ranked=false` marks a layer that was searched by trying all.

Changed by the review (S2, N3):

- A reason is kept as the search has it (the task that found no node and the object with what the nodes answered, the
  sentence of the fit bound, or the SubJob that no HyperNode has the resources for) and **made a text only when a line
  shows it**: at V<3 nothing is kept; at V(3) the first 17 candidates of a layer keep a reason, and a text is made for
  the at most 16 candidates of the line of a job that is **placed** — a job that ends unplaced builds none (at the
  reviewed tip up to 16 texts were built and kept for it); at V(4) the first 256 candidates of a layer.
- The rows of a decision are dropped when the search of the job ends (`finishJobDecision`); what stays until the next
  `Execute` is counts.
- The V(4) line with the verdicts of a layer lists the first 256 candidates and counts the others
  (`…; and 1744 more`): about 85 kB at most instead of 0.6 MB for a layer of 2 000 candidates.
- A candidate that is skipped without the fit bound has the reason
  `subJob ns/job: no hyperNode has the resources free that it asks for in all` (a row of
  `TestAllocateDecisionRecordLogs`).

One more line, at error level, that no test and no differential run produced:
`"Decision record of job is inconsistent"` / `"... of subJob is inconsistent"` (§4, D12).

### 3.4 Metrics

`pkg/scheduler/metrics/hypernode_search.go`; listed in `docs/design/metrics.md`. All have the subsystem prefix
`volcano_`. No label names a job.

| name | type | labels | what |
| --- | --- | --- | --- |
| `hypernode_search_decisions_total` | counter | `unit`=`job`\|`subjob`, `result`=`placed`\|`not_found`\|`no_placement` | searches, by how they ended. `no_placement`: no candidate was selected and none was tried (all removed before the search or skipped by resources) |
| `hypernode_search_candidates` | histogram | `unit` | candidates of one search, after filtering |
| `hypernode_search_trials` | histogram | `unit` | trials in candidates that one search made (for a job: those in which a SubJob was tried or placed by nomination; the second trial of a candidate in which the job waits and the trials of the retry included) |
| `hypernode_search_candidates_left_out` | histogram | `unit` | candidates of one search that were skipped by resources |
| `hypernode_search_winner_rank` | histogram | `unit` | rank of the selected candidate, from 1; not observed when its layer was not ranked or when the retry selected it |

Buckets of the histograms: 0, 1, 2, 4 … 1024. With the argument off the scheduler exports nothing new: a vector
exports no series before it is used. **Changed by the review (S3)**: the series of a unit are looked up once, when
its first search is registered (`sync.Once` for each unit), and not five times for every search; as a side effect all
series of the unit appear together at that moment, the results that did not occur yet with the value 0, and they stay
with their last values until the scheduler restarts, also after the argument is unset
(`TestRegisterHyperNodeSearchDecision` gathers them; `docs/design/metrics.md` says so). A SubJob is searched once in every trial of its job, so `unit="subjob"` counts
many more searches than there are jobs; a SubJob that is placed by its nomination is not searched and not counted.

### 3.5 Cost

Off: every hook is a call of a method on a nil pointer, `allocateForJob` and `allocateForSubJob` have one `defer`
more each, `verifyRankedForJob` and `verifyRankedForSubJob` take one and two parameters more, and a `waitingCandidate`
(a candidate in which a job with SubGroups can only wait) holds one `int` more.

On: for a search of a job one `jobDecision`; for a layer one byte for each candidate, on the stack of the search when
the compiler can keep it there; for a search of a SubJob one small struct; one counter and three or four histogram
updates for a search, on series that are looked up once. No string is built below V(3).

**Measured in the review round (E4)** — single runs, `go test -run '^$' -bench BenchmarkAllocateWithHyperNodeSearch
-benchtime=1x -benchmem` on the 27 rows of the benchmark, options forced with `tools/go-test-with-options.sh`
(`deterministicTieBreak, rankVerify, fitBound, subGroupJobRank, queueNodeFilter, orderRetry`, with and without
`decisionRecord`), under the memory cap, one run after the other on a host that also ran another agent's tests: **the
allocation counts are the result; the times of single runs differ by ±10 % between two runs of one binary and are not
one.** Raw outputs: `evidence/p5/review/e4/`; the table script is `evidence/p5/harness/bench-table.py`. The tip of
these runs is the wip commit `ad433b380`, whose production code is that of the final tip but for one comment (§0).

| | what was compared | allocs/op |
| --- | --- | --- |
| off path | base `e39182339` against the tip, argument off, two runs of each | **equal within what two runs of one binary differ by**: a base run and a tip run differ by at most 0.09 % in a row (209 of 236 693), two runs of the base by up to 0.07 %, two runs of the tip by up to 0.07 %. Of the 27 rows, 3 have both tip runs above both base runs (by 9, 24 and 20 allocations of 260 000, 889 000 and 1 577 000) and 5 have both below (by 9 to 192); the sums over the rows are 22 573 088 and 22 572 263 (base), 22 572 199 and 22 572 216 (tip). The benchmark does not allocate the same number twice (maps, worker goroutines), so two runs cannot show "equal to the allocation"; that no allocation is added with the argument off is read from the code (every hook returns on a nil receiver, the two `layer` functions return nil and are inlined) |
| on at V(0), jobs that are placed | tip on against tip off | +180 for 20 jobs in 64 racks (260 486 → 260 666); +2 085 for 8 jobs with 4 SubGroups in 64 racks of 16 nodes (7 031 333 → 7 033 418, **+0.03 %**). The reviewed tip with the argument on is within ±200 allocations of the tip in every row: the round changed nothing at V(0) |
| on at V(0), jobs that fail | tip on against tip off | `failure/fragmented/racks=64` +1 512 (346 555 → 348 067, **+0.44 %**); `…/racks=320` +6 668 (+0.39 %): one `jobDecision`, its tiers and the summary for each job, and one small struct for each of its SubJob searches |
| on at V(3) | tip on against tip off, both at V(3); the same for the reviewed tip | placed: +1 049 for 20 jobs in 64 racks (one line and at most 16 reasons a job; reviewed tip +1 113); `failure/unmatched-selector/racks=64` (20 jobs that fail verification in 64 racks): **+1 576, against +4 929 at the reviewed tip** (S2: no reason is built for a job that ends unplaced). Where the candidates are skipped by the fit bound the reason is a sentence the fit bound has already made, and nothing changes (`failure/fragmented/racks=64`: +1 575, reviewed tip +1 614) |

What the single runs found: after the first version of S2 the two functions that make the verdicts of a layer
(`decisionRecords.layer`, `subJobSearch.layer`) had grown over the inlining budget of the compiler (cost 91 and 85 > 80),
so the `layerVerdicts` of every SubJob search moved to the heap: one allocation more per SubJob search than at the
reviewed tip. Fixed in the round (the number of reasons a layer keeps is worked out once per session; costs 65 and 66;
`go build -gcflags=-m=2` reports `&layerVerdicts{...} does not escape` at the four call sites again), and the numbers
above are those after the fix. No test pins the inlining; the commit message says why the functions are small.

Not measured: ns/op with enough runs to compare (the campaign is the coordinator's, M1 `all-record`); bytes of the
record in a heap profile.

## 4. Decisions where the brief left a choice

| # | decision | rejected alternative, and why |
| --- | --- | --- |
| D1 | **The summary does not tell that other orders of the SubGroups were tried** (the brief: "may say"). The log line of a job and the metrics and log lines of P9 tell. | A clause "other orders of the SubGroups tried". Whether a candidate is considered again depends on which SubJobs a trial of the search found blocked, and that depends on which of equally scored racks or nodes an earlier SubJob took inside the trial: by the tie round, which advances every session for a pending job, or at random. The clause could come and go in a cluster that does not change, and every change is a status write. The counts of the summary do not have that dependency (§7). |
| D2 | **The message of a job counts the candidates of the job only**, not those of its SubJobs. The SubJob searches are in the metrics (`unit="subjob"`), in the V(4) lines and, as totals, in the log line and the record of the job (`subJobSearches`). | Counts of the SubJob searches in the message. A SubJob is searched again in every trial of its job and after every SubJob that is placed before it; how many searches there are, and what they find, depends on the order of the candidates and of the SubJobs, so the numbers would change with the tie round. A job-level candidate still tells what happened inside it through its verdict: skipped by resources when nothing could be tried in it. |
| D3 | **A fifth verdict, "not selected"** (`verdictPassedOver`): the unit fits the candidate and another one was chosen. It is given in a layer that is searched by trying all (to the candidates that fit and are not the best), to a candidate in which a job with SubGroups could only wait when another one was preferred, and when choosing among fitting candidates fails. | Four verdicts as the brief lists them. A candidate that was tried and fits is none of them; calling it "failed verification" would be false, "not evaluated" would break "everything before the winner is evaluated". In the message of a job it appears only when a search that fitted a candidate ends with an error. |
| D4 | **A layer that falls back to "try all"** (a score that cannot be used, a candidate of a job that holds a HyperNode the job was not tried in — `untriedHyperNodeInside`, as with `minResources` above the requests — a job with SubGroups without `subGroupJobRankVerifyEnable`, a scoring error) is recorded like a ranked one: one verdict for each candidate, in the order they are tried; the winner has no rank, and no rank is observed in the metric. `ranked=false` in the V(4) line. | Leaving such layers out of the record: the counts of a tier would not add up to its candidates. |
| D5 | **The verdict of a job-level candidate whose trial fails**: skipped by resources when the trial tried no SubJob in any HyperNode (and placed none by nomination) and left one out at least for the resources — by the fit bound, or because the check of the total resources left the SubJob no HyperNode inside the candidate; failed verification otherwise. This is the brief's invariant for a job without SubGroup policy, generalised to jobs with SubGroups. It follows that "skipped by resources" can appear without `hyperNodeFitBoundEnable` (row 6 of the golden table). The case "nothing tried, nothing left out for the resources" counts as failed verification, which never claims too much. | Computing the fit bound for the job itself at job level (proposal analysis §4d): it would remove trials, which P5 must not. |
| D6 | **"no placement exists"** when every candidate of the job was skipped by resources, or when no HyperNode is a candidate; **"no placement found"** as soon as one candidate failed verification, was not selected or was not evaluated. | — (as the brief decided). |
| D7 | **HyperNodes removed before ranking** are counted by the step that removed them — container rules (a plugin did not offer the HyperNode), no usable node (job node filters: the usable region), queue node filter, total resources — per tier and in all, from the stats the HyperNode summary is built from. They are in the record and the log lines, not in the summary: the part `HyperNode:` reports them already, with the plugin. | Repeating them in `Search:` (longer, and twice the same numbers); counting by plugin (a HyperNode that two plugins hold back would be counted twice, so the counts of a tier would not add up). |
| D8 | **`FitError` reports the summary, `FitErrorForTasks` does not.** The cache uses the second for a pod without a message of its own. Field name `SearchSummary`, label `Search`. | Keeping `FitError` as it was and adding a function for the PodGroup: both callers that make the PodGroup text would have to change, and every test that reads `FitError` would read the text of the pods. |
| D9 | **The record of a session is kept until the next `Execute`**, like the `Recorder`: `alloc.decisions` is rebuilt (or set to nil) at the start of every `Execute`. It holds the last search of each job and no pointer to a job, a node or a HyperNode. **After the review (S2) it holds counts only**: the rows with the reasons of the candidates are dropped when the search of the job ends. | Dropping it at the end of `Execute` with the other session state: the tests would need a hook to read it. |
| D10 | **Metrics**: five, as in §3.4; `unit` instead of two families; histograms of counts with buckets 0, 1, 2, 4 … 1024. | Counters only: "per decision" numbers (the rank of the winner, the candidates of one search) need a distribution. |
| D11 | **"The first task that found no node"** is the task with the least name among those the trial found no node for, as for the part `Node:` of the message (`schedulingDimensions`): the same trial names the same task. | The first in time: the order of the tasks of a trial is not kept after it. |
| D12 | **The record checks itself.** A layer whose verdicts are not those of a search that tries the candidates in order and stops at the winner (an untried candidate before the winner or in a layer without one, a tried one after it), and a search that ends otherwise than its record tells, mark the record inconsistent, which is logged at error level. | Trusting the hooks. The check is one pass over the bytes of a layer, and it is what makes the invariants testable for every search, also of SubJobs, in the differential (§6) without keeping every search. |
| D13 | **Bounds**: 16 candidates with reasons for a job (`maxDecisionRows`), 256 bytes for a reason, 8 tiers and 512 bytes for a summary; 256 candidates in the V(4) line of a layer (N3). Since the second pass the summary gives up its widest tiers for both of its bounds (N11). | — |
| D14 | **`allocateForJob` has a named result and a deferred call** that ends the record on every return path. | A call before each of its seven `return`s. |
| D15 | **Two warnings, each on its own flag**, when both arguments that need `hyperNodeRankVerifyEnable` are set without it. | One flag for both: the second warning would be lost when the arguments are added one after the other. |

## 5. Deviations from the brief or the design

1. **The retry is not in the message** (D1). The brief allowed leaving it out; the design (§4.6, table) does not ask for it.
2. **Five verdicts instead of four** (D3).
3. **Details of a verdict are text, and kept only when logged.** The brief lists, for `skippedByResources`, "HyperNode,
   short resources, placeable, needed" and, for `failedVerify`, the task and its reason. The record keeps the sentence
   that holds them (`In hyperNode X: resources fit at most 1 of 2 required pods: Insufficient cpu.`, `job-task-0: In
   hyperNode X: 0/4 nodes are unavailable: …`), cut at 256 bytes, and only for the candidates that a log line shows.
   At V<3 a verdict is a count.
4. **"One failure reason chosen by the stable rule"** is not copied into the record: it is the part `Node:` of the
   message, which P3b made stable and which is unchanged.
5. **The score items of the winner** (design §4.6: "各评分项") are not logged: `util.PrioritizeHyperNodes` returns the sum
   of the plugins. The log has the sum. **Not done** — listed in §11 as well, as the coordinator asks.
6. **Removed HyperNodes "with their provider or constraint"** are counted by step, not by plugin (D7).
7. **The per-candidate ends of the retry** are counted in the record of the job (`retry`: placed, failed, skipped by
   resources, with the nodes of another candidate; trials) from the names of the code, and logged with the job; `kinds`
   and `maxSteps` stay in the log line of P9 (`Retry of job in hyperNode with other orders of its subJobs ended`). A
   candidate that the prechecks left out counts as skipped by resources there, as the addendum asks; in the verdicts of
   the search it keeps "failed verification", which is what the search found before the retry looked at it.
8. **Random scenarios in the repository**: the brief asks for the invariants "over the benchmark test cases and the
   random scenarios the package already has". `TestAllocateDecisionRecordMatchesSearch` uses the 11 benchmark cases and
   40 scenarios of `newEqualSubGroupsScenario` (the generator of `TestAllocateOrderRetryOfEqualSubGroups`); the broad
   random families are in the harness outside the repository (§6), as in the earlier phases.

## 6. Differential

Harness: `evidence/p5/harness/` — `zz_p5_gen_test.go`, `zz_p5_diff_test.go`, `run-chunks.sh`, `off-dump.sh`,
`diff-all.sh`. It is the P9 harness (`evidence/p9/harness/`) with these changes:

- The generator of scenarios (`p9Generate`, `fixture`) is unchanged, renamed.
- A scenario runs on a scheduler cache of its own (`newTieTestCache`) with a status updater and an event recorder that
  record, instead of `searchFixture.run`. The dump of a session holds, besides what the P9 dump held (placements, what
  the job and every task report, the HyperNodes of the job and its SubJobs, nominations, the record of the unschedulable
  job cache, the resources of every node, the callback counts): every write of a PodGroup (phase, annotations,
  conditions with reason and message), every write of a pod status (nominated node, conditions), every event of a
  PodGroup and of a pod, and the number of lines and the SHA-256 of what the action logged at V(5).
- Logs are made comparable: the klog header keeps the file name only (line numbers differ between the trees), the
  session UID is replaced, the lines are sorted (the workers that check nodes log in no order), the key
  `hyperNodeDecisionRecord=…` is taken out of the line of the search options, and **five kinds of lines are left out
  because they differ between two runs of one binary of the base** (measured before the rebase: `35370f0ce` against itself): `gang.go] Gang
  SubJobOrderFn:`, `gang.go] Gang JobOrderFn:`, `priority.go] Priority SubJobOrderFn:`, `job_info.go] Job …` (what the
  comparisons ask the job) and `network_topology_aware.go] "hyperNode binpacking score calculation"`. Their number
  follows the iteration order of maps. No line of the allocate package is among them.
- `zz_p5_diff_test.go` (tip only) runs every scenario without and with the argument in one process, and checks the
  invariants of every record (`assertDecisionInvariants` of the repository test file).
- Review round: `zz_p5_diff_test.go` expects **no** summary in what a job reports when the job has a task that waits
  on a node or is allocated (M1), and counts those jobs; since the second pass, a task with resource requests (S7).
  Nothing else of the harness changed.

Sessions per process: at most 960; chunks one after the other, each under `MemoryMax=16G`.

Results **on the final tip**: base `e39182339` against tip `a3f12ac8e`, both harness binaries built from those trees
for this run (2026-11-30 21:17–21:30 UTC). Summaries: `evidence/p5/differential/`. The same campaign ran on
`8f3f6bd99` (`evidence/p5/review/second-pass-reviewed-8f3f6bd99/differential/`: the same summaries, line for line),
on `a1fcebe69` (`evidence/p5/review/first-run-a1fcebe69/differential/`), on the reviewed tip `9b972fccd`
(`evidence/p5/reviewed-9b972fccd/differential/`) and before the rebase (`evidence/p5/before-rebase/differential/`)
with the same result: **the 20 off-path dumps have the same SHA-256 in all five runs**, so with the argument off the
final tip dumps what the reviewed tips and the base dump; and the sums of the second differential are the same
number for number, except for the summaries that M1 no longer reports (below). The second pass changed none of
these numbers: the generator makes no pod without resource requests (S7) and no topology of more than three tiers
(N11).

**Off path** — `off-dump.sh`, `evidence/p5/differential/off-path-base-vs-p5.txt`. Every scenario is one session for each
of the six argument sets of the P9 harness, all with `deterministicTieBreakEnable`: alone; with
`hyperNodeRankVerifyEnable`; with `hyperNodeFitBoundEnable`; with both; with both and `subGroupJobRankVerifyEnable`;
with those and `hyperNodeQueueNodeFilterEnable`. It is dumped on the base and on the tip, and the dumps are
compared byte by byte.

| what | families (seed, scenarios) | processes | sessions per tree | result |
| --- | --- | --- | --- | --- |
| the argument absent | single (101, 480), multi (102, 480), no terminating pods (103, 320), priorities (104, 320) | 10 | 9 600 | 10 dumps identical |
| the argument absent, `subJobOrderRetryEnable` in every set | single (105, 480), multi (106, 320), priorities (107, 320) | 7 | 6 720 | 7 dumps identical |
| the argument set on the tip, without `hyperNodeRankVerifyEnable` (the two sets without it: tie-break alone, and with the fit bound; the third family with the retry), against the base without the argument | single (111, 480), multi (112, 480), with the retry (113, 480) | 3 | 2 880 | 3 dumps identical, after the warning that the argument is ignored is taken out of the logs of the tip |

19 200 sessions on each tree, 20 processes of 960 sessions, 5.5–10.7 MB a dump; no difference.

What "identical" covers: placements, what every job and task reports, the HyperNodes of jobs and SubJobs, nominations,
the unschedulable job cache, the resources of the nodes, the number of calls of every plugin callback, every status
write of a PodGroup and of a pod, every event, and the V(5) log lines of the action (sorted, without the five kinds of
lines above). What it does not cover: ties broken at random (`deterministicTieBreakEnable` off) — two runs of the same
binary differ there; and allocation counts (§3.5: single runs).

**Without and with the argument on the tip** — `diff-all.sh`, `evidence/p5/differential/on-off-p5.txt`. The four argument
sets with `hyperNodeRankVerifyEnable`; every scenario runs once without and once with the argument for each set, in one process.

| families (seed, scenarios) | processes | sessions with the record | records | summaries | problems |
| --- | --- | --- | --- | --- | --- |
| single (1, 480; 2, 480), multi (11, 480), strict only (21, 240), no terminating pods (31, 240), priorities (41, 240) | 18 | 8 640 | 10 824 | 4 296 | 0 |
| the same with `subJobOrderRetryEnable`: single (51, 480), multi (52, 240), strict only (53, 240), priorities (54, 240) | 10 | 4 800 | 6 060 | 2 416 | 0 |
| total: 3 360 scenarios | 28 | 13 440 (and as many without) | 16 884 | 6 712 reported, 16 not reported (M1) | 0 |

The 16 summaries that are not reported (0.24 % of 6 728; the reviewed tip reported all 6 728; 4 in the family
"single" with seed 2, 12 in the families with the retry) are of jobs that were searched twice in the session — only a
job that is ready after its search and has tasks left is searched again (`allocate.go`, "put the job back"): the first
search made the job ready and left further tasks waiting on nodes, the second found no HyperNode for the tasks that
were left. Such a job has `Pipelined` tasks when its message is built, and M1 keeps the summary of the second search
out of the event of that session (a ready job has no `Unschedulable` condition). The harness asserts for them that the
report holds no `Search:` and is otherwise the one without the argument. This is the side effect of M1 named in §3.2;
I read the mechanism from the code and the counts from the harness, and did not look at the 16 scenarios one by one.

Checked for every scenario and set: the same callback counts and node resources; every job the same (placement, reports
of the job and of every task, HyperNodes, nominations, cache record) once `Search: <summary>` is taken out of what the
job reports; every status write and event the same once the summary of the job is taken out of the lines of its
PodGroup; no summary written without the argument; no summary in a write or an event of a pod; the logs the same once
the four lines of the record are taken out, and none of them without the argument; the grammar of every summary; and
the invariants of every record (`assertDecisionInvariants` in `decision_record_test.go`): the record is not marked
inconsistent (D12); the verdicts of every tier add up to its candidates; the candidates and the HyperNodes removed
before ranking add up to the HyperNodes of the tier; the tiers add up to the job; a job that is placed has one selected
candidate and no summary, the candidates tried before the winner are as many as its rank minus one and those after it
are not evaluated; a job that is not placed has no selected and no "not evaluated" candidate, and says "no placement
exists" exactly when every candidate was skipped by resources; the verdicts of the SubJob searches add up to their
candidates, and their winners to the searches that placed.

Sums over the 13 440 sessions with the record: 91 664 candidates = 10 156 selected + 40 598 failed verification + 6 240
skipped by resources + 31 620 not evaluated + 3 050 not selected; 19 992 HyperNodes removed before ranking; 263 380
searches of SubJobs with 272 804 candidates; 7 266 candidates considered by the retry. Records by result: 6 480 placed
in a ranked layer, 3 452 placed in a layer that was tried as a whole, 116 placed where the job waits, 108 placed by the
retry; 5 524 "no placement found", 284 "no placement exists" (all skipped by resources), 920 "no placement exists, no
hyperNode is available". Log lines of the record: 12 590 `Selected hyperNode for job` (more than the records that end
placed: a job that is searched again in a session, §3.2), 6 728 `No hyperNode found for job`, 31 190 + 214 544
`Verdicts of the candidate hyperNodes of job` / `of subJob`. All of these numbers are those of the reviewed tip: the
review round changed no decision and no count of the record.

## 7. Stability of the message

**What holds, and what the first version of this section claimed too much.** The reviewed report, the user guide and
`scheduling-reason.md` said that a job that stays pending in a cluster that does not change reports the same summary in
every session. Both reviews showed that this is false for a job that is searched behind a job that can only wait (code
review S1, regression review R1). The statement is now: **for a job that is searched from the same state the counts
do not depend on the order of the trials, on ties, on the tie round or on the retry.** The state includes where the
jobs searched before it in the session wait, and the free resources of the cluster.

### 7.1 A job searched from the same state: the same summary in every session

`TestAllocateDecisionRecordAcrossSessions`: 6 scenarios × 6 argument sets × 2 (without and with the argument) × 20
sessions on one scheduler cache with one action. The status updater of the test gives a PodGroup that the scheduler
writes back to the cache, as the informer does, so that a session compares what it reports with what was written.

Scenarios: a job that fits none of four tied racks; four racks that fail for two reasons; a job that is kept off nodes
by a job node filter (the mechanism of the usable region) and whose queue is kept off a rack by `nodegroup`; a job with
SubGroups that fits none of three tied zones; a job whose SubGroups are tried again in other orders
(`nowhereFixture`); a job with a task that has no message of its own. Argument sets, each with
`hyperNodeRankVerifyEnable`: ties at random; ties by round; with the fit bound; with the fit bound, the SubGroup job
rank and the queue node filter; with the retry as well; with the retry and every SubGroup a kind of its own (a plugin
that does not declare what it reads).

Asserted, for every one of the 36 combinations: the summary is the same in all 20 sessions, in the condition and in the
event; the condition and the event are, session by session, those without the argument with `Search: <summary>; `
taken out; the summary matches the grammar; **the status of the PodGroup of the job is written once without the
argument and once with it**; the status updates of the pods carry the same messages with and without it.

Why the counts are stable there (static argument, D1/D2): a job-level trial is discarded before the next one, so every
candidate is tried from the same state; whether a candidate is skipped by resources is decided before anything is
placed in it; and a job that stays pending has no selected, not selected or not evaluated candidate. The order of the
candidates, which the tie round changes, does not enter. In these scenarios the job is the only pending job.

### 7.2 A job behind a job that waits: the summary alternates (S1 = R1 = H1; accepted and documented, not changed in code)

A job that can only wait for resources that are being released is given a place anew in every session, and among
equally scored HyperNodes or nodes another one from session to session (by its tie round with
`deterministicTieBreakEnable`, at random without). What it waits for is not free for the jobs searched after it. A
HyperNode is then `skipped by resources` for a job behind in one session and `failed verification` in the next.

`TestAllocateDecisionRecordFollowsJobThatWaitsAhead` pins it, 20 sessions on one cache, with
`hyperNodeRankVerifyEnable` and `hyperNodeFitBoundEnable`:

| scenario | ties | the job ahead waits elsewhere than in the session before | PodGroup writes of the job behind, without → with the argument | summaries of the job behind, by the rack the job ahead waits in |
| --- | --- | --- | --- | --- |
| "a rack is tried or skipped" (the reviewer's E2 with the two racks made equally full, and the job behind kept off the second rack by a job node rule) | by round | 10 times | **1 → 11** | `no placement exists, tier-1: 2 skipped by resources` / `no placement found, tier-1: 1 failed verification, 1 skipped by resources` |
| | at random | 10 in the run that was logged (not pinned) | 1 → 1 + moves | the same |
| | by round, `UnschedulableJobCache` gate on | 10 | **1 → 11**: the cache does not hold this job (a job node filter marks a job uncacheable, `node_view.go`, `MarkJobUncacheable`) | the same |
| "a rack is tried or left without resources" (the analyst's case c14) | by round | 12 times | **1 → 13** | `no placement found, tier-1: 1 failed verification, 1 skipped by resources` / `no placement found, tier-1: 2 failed verification` |
| | at random | not pinned | 1 → 1 + moves | the same |
| | by round, `UnschedulableJobCache` gate on | 12 | **2 → 2**: the cache holds the job behind after the first session | — |

The test asserts in every row that the condition with the argument is the one without it once the summary is taken
out, that the summary is the one of the rack the job ahead waits in, and that the PodGroup is written once more for
every move. Three things I found while running the reviewer's experiment:

- **E2 as the review wrote it does not alternate**: with the second rack full but for the terminating pod, the two
  nodes do not score the same for the job ahead, which waits on the same node in all 20 sessions (0 moves, 1 write with
  and without). It needs racks that are equally full.
- The analyst measured c14 as 1 → 11 writes (10 moves) with its own harness; in the fixtures of the package the same
  case moves 12 times, 1 → 13. The number of moves is a property of the tie rounds of the fixture.
- **The `UnschedulableJobCache` gate does not remove the effect for every job**: a job that the cache does not hold (a
  job node filter — the usable region —, or all candidates removed by the check of the total resources) is searched in
  every session. The guide says "unless the cache of unschedulable jobs holds them", not "with the gate".

How long it lasts: as long as the job ahead waits — the grace period of the pods it waits for, or without end for a pod
that hangs in termination — with up to one write per scheduling period for every pending job behind it.

**For the user to decide** (the coordinator lists it): the cause is outside P5 — a job that waits advances its tie
round and is placed anew every session. Alternatives the reviews name: (a) accept and document (done); (b) do not
advance the tie round of a job that only waits (a change of P1/P3 behaviour, removes the cause for the ties by round,
not for the random ones); (c) do not write a summary that differs from the last one only in the split between two
verdicts more often than every n seconds; (d) report one count for "failed verification or skipped by resources".

### 7.3 A cluster that changes (W1 = H3 = N10; accepted and documented)

A count changes when the free resources of a candidate cross what the job needs, also where the rest of the message
does not change. `TestAllocateDecisionRecordFollowsFreedResources` pins the constructed case in small (T5): four racks
that each have room for one of the two pods of a job whose pods select no node; after the first session a pod of the
first rack is deleted. With the argument the summary goes from `no placement exists, tier-1: 4 skipped by resources` to
`no placement found, tier-1: 1 failed verification, 3 skipped by resources` and the PodGroup is written a second time;
without it the message is the same and it is written once; the pods report the same with and without.

The numbers in the guide are the analyst's (`subagents/p5-regression-review.md` §4, not rerun by me): +0.4 % to +1.9 %
PodGroup updates in its random scenarios, pod updates unchanged; in a constructed case of 20 pending jobs and 64 racks
that cross the threshold one after the other, 140 instead of 20 updates in 20 sessions. The guide says who should not
set the argument.

### 7.4 The cache of unschedulable jobs (E3)

`TestAllocateDecisionRecordWithUnschedulableJobCache`: two scenarios × two argument sets, 20 sessions with the gate on
and a cache. Session 0 searches the job; sessions 1–19 leave it out, and its condition is then the short text without
`HyperNode:`, `Search:` and `Node:`; **2 writes of the PodGroup with and without the argument**, and the cache holds
the same record. Passed on the unchanged `9b972fccd` as well.

### 7.5 Switching the argument off and on (E5)

`TestAllocateDecisionRecordSwitchedOffAndOn`: sessions on, on, on, off, off, on on one cache and one action, then a new
action on the same cache (a restart of the scheduler). 3 writes: the text with the summary, the text without it when
the argument goes, the first text again; the session after the restart writes nothing and reports the same summary.
No stale summary. Passed on the unchanged `9b972fccd` as well (without the restart).

Not covered: see §11.

## 8. Mutation list

`evidence/p5/gen_p5.py` → `evidence/p5/mutations-p5.json`; `tools/mutation-check.py` on a scratch worktree with the
tests `TestParseArgs|TestAllocateForJobFitErrors|TestAllocateRankVerifySubGroupJobFitErrors|TestLayerVerdicts|TestSearchSummary|TestAllocateDecisionRecord`
(and `TestJobInfoFitError|TestTaskSchedulingReason` in the api package, `TestRegisterHyperNodeSearchDecision` in the
metrics package for the mutations there). The tool builds in a cache of its own, in my scratch directory.

**Second pass** — the rows of the changed lines on the final tip `a3f12ac8e`
(`evidence/p5/mutations-p5-second-pass-rows.json`, `evidence/p5/mutation-check-p5-second-pass-rows.log`, 21:30–21:37
UTC): **38 rows** — every row of the files in `api` and `cache`, and the rows of the summary (D49, D49b, D99–D107, V2,
W1–W10). 31 noticed; J4 not noticed, as marked not covered; W13 and W15 not noticed, as marked equivalent; **4 did not
compile** (W1, W2, W11, W12: the mutated code left a variable unused — the fault of my list that I had made once
before, and which the tool reports and I look for now). The four were rewritten so that they compile and run again
(`mutations-p5-second-pass-corrected-rows.json`, `mutation-check-p5-second-pass-corrected-rows.log`, exit 0): **all
four noticed**. No survivor. The 189 other rows were not rerun on `a3f12ac8e`: they mutate lines that the second pass
did not change, in files whose tests it did not change except for the test of S7 and `TestSearchSummary`.

The list after the second pass: **227 rows** — `decision_record.go` 147, `allocate.go` 38, `metrics/hypernode_search.go`
14, `rank_verify.go` 10, `api/job_info.go` 10, `api/unschedule_info.go` 3, `cache/cache.go` 3, `fit_bound.go` 1,
`order_retry.go` 1. Taking every row from its last run: **205 noticed, 16 not noticed and marked not covered, 6 not
noticed and marked equivalent, 0 survivors, 0 not compiling.** The two new equivalent rows are W13 (a job without a
summary looks at its tasks before it returns the empty summary) and W15 (the text for the tasks is built for a job
without a summary as well): both change the work only, W15 being the property N12 is about (§12.4).

**Review round** — two runs:

1. **All 212 rows on `a1fcebe69`** (19:13–19:51 UTC, `evidence/p5/review/first-run-a1fcebe69/mutation-check-p5.log`,
   exit 1 for the three survivors; the unmutated tests pass before and after; no row fails to compile).
2. **26 rows on the tip of the review round, `8f3f6bd99`** (`mutations-p5-final-rows.json` and
   `mutation-check-p5-final-rows.log` in `evidence/p5/review/second-pass-reviewed-8f3f6bd99/`): every row of the files in `metrics` and `api` — the packages in
   which a test or a comment changed after the first run —, the row of `cache/cache.go`, and D71. Exit 0: 24 noticed, among them M2 and M3; D71 not noticed, as marked equivalent; J4 not noticed, as
   marked not covered.

| | the 212 rows on `a1fcebe69` | after the corrections (the 26 rows rerun on `8f3f6bd99`) |
| --- | --- | --- |
| in the list | 212: `decision_record.go` 137, `allocate.go` 38, `metrics/hypernode_search.go` 14, `rank_verify.go` 10, `api/job_info.go` 7, `api/unschedule_info.go` 3, `fit_bound.go` 1, `order_retry.go` 1, `cache/cache.go` 1 | the same list; D71 marked equivalent |
| noticed by a test | 190 | **192** |
| not noticed, marked "not covered" in the list | 16 (of the 17 that are marked: D49 was noticed, see below) | 16 |
| not noticed, marked "equivalent" in the list | 3 | 4 |
| not noticed and not marked (survivors) | **3: D71, M2, M3** | **0** |
| not compiling | 0 | 0 |

The three survivors of the first run, all consequences of changes of the review round:

- **M2** (a search with an unknown result is counted). Before S3 such a search would have made a series with the
  unknown label, and the test counted the series. With the series looked up once it would be counted as
  `no_placement` and observed, and no series is added. Row added to `TestRegisterHyperNodeSearchDecision`: a search
  with an unknown result changes neither the searches of the unit nor the number of its observations.
- **M3** (the searches that select a candidate are not counted). Before S3 one line counted every result; now each
  result has its line, and no row of the metrics test read `placed` (the allocate package reads it, but the rows of
  the metrics file run the tests of the metrics package). Row added.
- **D71** (the candidates before the winner are kept without a log that reads them). At the reviewed tip a test read
  the rows of a decision after the session. Since S2 the rows are dropped when the search of the job ends, so keeping
  them at V<3 changes the work of the search only (at most 16 small rows a job, without reasons). Marked equivalent;
  the guard stays in the code, because the work is what S2 is about.

What the review round did to the list (`gen_p5.py`, section "the review round"): 22 rows rewritten for lines that
changed (D12, D17, D29, D61, D62, D65, D66, D67, D97, D109, D112, D113, D126, D127, J1, M1, M3–M7, M10); 16 rows added
for new lines (V1–V16: the rows are released after the search, the order of the tiers, the cap of the line of a
layer, how many reasons a layer keeps, the reason of a SubJob without a HyperNode, M1 in the api package and through
`preempt` in the allocate package, the three counters and the look-up of the series); **R9, R10, D60 and D64 lose their
mark "not covered" and are noticed** by the rows the code review asked for (E6).

History of the list before the review round (details in the report of the reviewed tip,
`evidence/p5/reviewed-9b972fccd/p5-implementer-report-at-9b972fccd.md` §8): a first run on a wip tip with eight
survivors (two got test rows, a check that no search could fail was removed with its three rows, three rows marked
equivalent, one marked not covered); a complete run before the rebase in which 8 rows did not compile, a fault of
the list that I had overlooked and corrected; the complete run on `9b972fccd`: 196 rows, 173 noticed, 20 not covered
and 3 equivalent as marked, no survivor.

Not covered (17 marked, 16 not noticed in the run); each row of the list names the case that would show it. None is
about a verdict or a count of the message any more; they are about error paths, the self-check and log lines:

| rows | what is not covered | why |
| --- | --- | --- |
| A20, A21, A34 | the layer is closed on three error paths (no best HyperNode among those that fit; the trial of the best one cannot be replayed, for a job and for a SubJob) | no test makes the choice or the replay fail |
| D20, D21, D84, D88 | parts of the self-check (D12): an untried candidate in a layer whose winner waited or that is tried as a whole; a search that ends otherwise than its record; the error line | no search of the tests is inconsistent; `TestLayerVerdicts` has rows for the other cases |
| D47 | the record of another job than the one being searched | the action searches one job at a time |
| A14, D15, D95, D96 | what the V(3)/V(4) lines hold in four cases: the score of a single candidate, the score of a winner of a layer that is tried as a whole, no score for a winner of the retry, no key `retry` without a retry | no test reads those keys in those cases |
| D66 | a layer keeps 17 reasons at V(3), one more than a line lists: the seventeenth is read when the winner is among the first 17 candidates of a layer that is tried as a whole, or of one in which the job waited | no test has such a layer with that many candidates |
| D109 | the reasons of a layer of a SubJob are kept at V(3), where no line reads them | only the work differs |
| D127 | a reason is cut at 256 bytes | no reason of the tests is that long; the function that cuts is the one `TestSearchSummary` covers |
| J4 | `Clone` copies the summary | no test copies a job after its search |
| D49 | the tiers of a job are not sorted | marked not covered and **noticed in this run**, as in the run on `9b972fccd`: whether a test notices it depends on the order in which a map of the removed HyperNodes is read. D49b (sorted widest first) is noticed always |

Equivalent (4 after the review round, 6 after the second pass): D46, D61, D91 — the mutations build values for a log
that is not written, or keep reasons that are never made texts; D71 — above; W13, W15 — at the head of this section.

## 9. Gates and forced-on suites

All on `e39182339..a3f12ac8e`, in a scratch worktree, one command after the other, `GOFLAGS=-p=4 GOMAXPROCS=8`, each
under a memory cap (`tools/gates.sh` its own 24G scope, everything else `MemoryMax=16G`); 2026-11-30 20:58–21:17 UTC.
(The same ran on the earlier tips with the same results apart from the counts of the forced-on suites:
`e39182339..8f3f6bd99` in `evidence/p5/review/second-pass-reviewed-8f3f6bd99/`, `e39182339..a1fcebe69` in
`evidence/p5/review/first-run-a1fcebe69/`, `e39182339..9b972fccd` in `evidence/p5/reviewed-9b972fccd/`, and before the
rebase in `evidence/p5/before-rebase/`.)

**`tools/gates.sh`** — `evidence/p5/gates-p5.log`, exit 0:

| gate | result |
| --- | --- |
| for each of the 5 commits: `go build ./pkg/scheduler/... ./cmd/scheduler/...`, `go vet` and `go test -count=1` of the 8 packages of the script (`actions/allocate`, `framework`, `plugins/gang`, `plugins/network-topology-aware`, `plugins/group-topology-affinity`, `util`, `api`, `unschedulable`) | 40 × ok |
| `go test -race -count=1 ./pkg/scheduler/...` at the tip | 58 packages ok, 0 FAIL (`actions/allocate` 107 s) |
| `go test -race -shuffle=on -count=1` of `actions/allocate`, `framework`, `plugins/gang` | ok × 3 |
| `make lint` (golangci-lint, `GOTOOLCHAIN=go1.26.11`) | `SUCCESS: golangci-lint verified.` |
| `make verify` (generated code, licenses) | `hack/../pkg up to date.`; the worktree is clean after the script's cleanup |

**Extra gates** — `evidence/p5/gates-p5-extra.log` (`evidence/p5/harness/extra-gates.sh`): for each of the 5 commits
`go build ./pkg/scheduler/... ./cmd/scheduler/...`, `go vet` of `metrics` and `conf`, `go test -count=1` of
`pkg/scheduler/metrics` and `pkg/scheduler/cache` (`conf` has no tests): ok; at the tip `gofmt -l pkg/ cmd/` empty and
`go build ./pkg/... ./cmd/...` ok. Not vetted: `pkg/scheduler/cache`, whose tests have unkeyed struct fields that
`go vet` reports at the base already.

**Forced-on suites** — `tools/go-test-with-options.sh <worktree> '<options>' -count=1 ./pkg/scheduler/...`, logs
`evidence/p5/suite-forced-p5-{1,1-without-record,2,2-without-record}.log`, summary `evidence/p5/suite-forced-summary.txt`
(made by `evidence/p5/harness/summarize-forced.py`).
The script forces the options on whatever the configuration of a test says (an option that a test sets is kept), so
the tests that assert the behaviour without an option fail by construction; what matters is which tests fail and that
nothing else does. Each set also ran without `decisionRecord`, to tell the failures P5 adds from those of the earlier
phases.

| set | packages ok | packages failed | failing tests and subtests | the same set without `decisionRecord` |
| --- | --- | --- | --- | --- |
| 1: `deterministicTieBreak, rankVerify, decisionRecord` | 57 | 1 (`actions/allocate`) | 190 (`8f3f6bd99`: 188; reviewed tip `9b972fccd`: 174) | 87 (87; 86) |
| 2: every option (`deterministicTieBreak, rankVerify, fitBound, subGroupJobRank, queueNodeFilter, orderRetry, decisionRecord`) | 57 | 1 (`actions/allocate`) | 452 (450; 436) | 375 (375; 374) |

No test fails only without `decisionRecord`. The tests that fail only with it (103 in set 1, 77 in set 2, subtests
and their parents counted):

| test | set 1 | set 2 | why it fails when the record is forced on |
| --- | --- | --- | --- |
| `TestAllocateForJobFitErrors` | 32 | 16 | the rows without the argument pin the text of the job without `Search:` (in set 2 those without the fit bound fail without the record already, because the fit bound is forced) |
| `TestAllocateRankVerifySubGroupJobFitErrors` | 9 | 4 | the same |
| `TestAllocateFitBoundLeavesToTrial` | 2 | — | one row pins the text of the job (in set 2 it fails without the record already) |
| `TestAllocateDecisionRecordAcrossSessions` | 37 | 37 | compares 20 sessions without the argument with 20 sessions with it: the side "without" reports the summary |
| `TestAllocateDecisionRecordMatchesSearch` | 4 | 3 | the same comparison, for one session |
| `TestAllocateDecisionRecordOfJobSearchedAgain` | 1 | — | compares the event without and with the argument (in set 2 it fails without the record already: the fit bound changes the verdict it pins) |
| `TestAllocateDecisionRecordLogs` | 2 | 1 | the row "nothing without the argument" |
| **new** `TestAllocateDecisionRecordFollowsJobThatWaitsAhead` | 7 | 7 | the side without the argument must report the same in 20 sessions and be written once; forced on, it alternates too (6 rows and the test) |
| **new** `TestAllocateDecisionRecordFollowsFreedResources` | 1 | 1 | the side without the argument must be written once |
| **new** `TestAllocateDecisionRecordWithUnschedulableJobCache` | 5 | 5 | compares the conditions without and with the argument |
| **new** `TestAllocateDecisionRecordSwitchedOffAndOn` | 1 | 1 | its sessions without the argument must report no summary |
| **second pass** `TestAllocateDecisionRecordAfterLaterAction`, row "… backfill places a pod without resource requests …" | 2 | 2 | compares the condition without the argument with the one with it: forced on, the side "without" reports the summary as well (the row and the test) |

The differences to the reviewed tip `9b972fccd` are the new tests of the table (+14 in both sets in the review round,
+2 in the second pass) and `TestAllocateDecisionRecordOfEverySession`, which now also runs a session with the argument
alone (T11) and so fails with `rankVerify` forced, with and without the record (+1 in the runs without the record; it
was one of the tests that fail only with the record). **Against `8f3f6bd99` the four runs differ by exactly the two
lines of the backfill row** (compared test by test). The row for `preempt` of the same test (E1) passes in all four
runs.

The tests of P5 that fail in set 2 with and without the record forced pin a result for arguments that the forcing
changes (6 rows of `TestAllocateDecisionRecord` — "without the fit bound…", the two rows on the node filters, the
three rows on layers that are tried as a whole or on a nomination —, one row of `TestAllocateDecisionRecordLogs`,
`TestAllocateDecisionRecordOfEverySession` and `TestAllocateDecisionRecordOfJobSearchedAgain`). The new rows T7 and T10
and the rows for R10 and D60/D64 pass in all four runs. **I classified the failures of this round by test name and by
the difference to the run without the record; I did not read the failure output of the new tests under forcing** (the
logs keep the `FAIL` lines only). At the reviewed tip I had read the output of the P5 tests under set 1: every one was
the comparison named above.

## 10. Bounds, stated and tested

- **Message**: the summary names one entry for a tier, at most 8 tiers, and is at most 512 bytes long. For both
  bounds it leaves out tiers from the widest on and counts them in front (`3 wider tiers not listed; `); a single tier
  that is too long alone is cut at a character boundary, with `...` (second pass, N11). Tested: `TestSearchSummary` —
  11 tiers (3 left out) and 9 tiers (`1 wider tier`); 9 tiers of which one has no candidate (8 named, none left out);
  11 tiers with names of 201 bytes (2 named, `9 wider tiers not listed`, 496 bytes) and of 216 bytes (two tiers
  would be 500 bytes, 526 with the count in front: 1 named, `10 wider tiers not listed`); three tiers and one tier with
  names of 601 bytes (the narrowest is kept and cut inside a two-byte character: 511 bytes, valid UTF-8) — and
  `TestAllocateDecisionRecordOfManyCandidates` (a tree of four tiers with 64 racks: 85 candidates, 4 entries, 144
  bytes).
- **Memory of the record of a job**: one `jobDecision` — fixed fields, one `tierVerdicts` (11 integers) for every tier of
  the cluster that has a candidate or a removed HyperNode, and the summary (≤ 512 bytes) when the job is not placed. It
  does not grow with the candidates. While the job is searched, and only at V≥3, it also holds at most 16 rows of a name
  and a reason; they are dropped when the search of the job ends (review, S2). Tested: 85 candidates leave 5 tier
  entries and no row at V(0) (`…OfManyCandidates`); 18 failed candidates before the winner are logged as 16 candidates
  and `and 2 more` at V(3), each reason ≤ 256 bytes, and the record holds no row after the search, at V(3) and at V(4)
  (`TestAllocateDecisionRecordLogs`).
- **A log line**: the line of a job lists at most 16 candidates; the V(4) line of a layer lists at most 256 and counts
  the others (`TestLayerVerdictsTable`: 258 candidates → 256 listed, `and 2 more`).
- **Memory of the record of a session**: one `jobDecision` for every job that the HyperNode search looked at in the
  session (the last search of the job), no pointer into the session, dropped when the next `Execute` begins. While a
  layer is searched: one byte for each of its candidates, and at V≥3 a reason (a struct of two strings and two
  pointers, no text) for the first 17 of them, at V(4) for the first 256. Tested:
  `TestAllocateDecisionRecordOfEverySession` (three sessions on one action: one decision after each, another record
  object each time, the same counts, the metrics one search more each time; a fourth session without the argument
  leaves no record).

The memory bounds are checked by the number of entries, not by measuring bytes.

## 11. Not done, not tested, uncertain

Not done:

1. **No Kind cluster, no e2e, no image** — not allowed to me in this phase; the coordinator's Kind verifier runs on the
   final tip. Nothing in this report is an observation on a cluster: the messages are those the unit tests read from
   the fake status updater and event recorder of the scheduler cache. In particular the real `preempt` /
   `gangpreempt` / `reclaim` actions on a cluster (M1, check K11 of the regression review), the `PodGroupPending`
   event of a Volcano Job (read in the job controller, not run) and the metrics endpoint are not observed by me.
2. **No benchmark campaign.** E4 is single `-benchtime=1x -benchmem` runs (§3.5): allocation counts, not times. The
   off path is "equal within what two runs of one binary differ by", not "equal to the allocation". I added no
   benchmark row.
3. **The score items of the winner are not logged** (deviation 5; design §4.6 "各评分项"): `util.PrioritizeHyperNodes`
   returns the sum of the plugins, and the line `Selected hyperNode for job` has the sum. Logging the items needs the
   scores by plugin from the framework, which is a change outside the record.
4. **S1 / R1 is not changed in code** (§7.2): documented and pinned. The alternatives are listed there for the user.
5. **Tests of the regression review's section 8 that I did not add** (H7):
   - T7 with `hyperNodeQueueNodeFilterEnable` (the analyst's family `queue`, seed 12, scenario 104). The row that is
     added is its case c10, the same without the queue filter (`minResources` above what `minMember` pods request →
     `no placement exists, no hyperNode is available`).
   - T5 in the size the analyst constructed (20 pending jobs, 64 racks that cross one after the other: 140 against 20
     updates). The committed test is the same mechanism with one job and four racks (2 writes against 1).
   - T11 "no series before the first search with the argument": the tests of a package share one registry and the
     `sync.Once` of a unit; pinning it would need a way to reset them from a test, that is a hook in production code.
     The test asserts that a session with the argument ignored and one without it count nothing; the analyst's harness
     and the Kind check K9 read the endpoint.
   - a cache record that expires (the job is searched again after the back-off of the unschedulable job cache), node
     sampling (`--percentage-nodes-to-find` below 100), and the error paths A20, A21, A34 (§8).
6. **The metrics were not scraped from a running scheduler**; `TestRegisterHyperNodeSearchDecision` and
   `TestAllocateDecisionRecordMetrics` read them from the default registry.

Not tested:

7. **Ties at random in the off-path differential** (§6): the base is not reproducible there. The stability tests have
   sets with ties at random, with the argument on.
8. **A cluster that changes, at scale**: the numbers in the guide (+0.4 % to +1.9 %; 140 against 20) are the
   regression analyst's, not rerun by me; E7 (status updates per minute under churn on KWOK) is the coordinator's.
9. **The memory bounds** are asserted as numbers of entries (tiers, rows, bytes of a reason and of the summary), not
   measured in bytes.
10. **Jobs with PodGroup anti-affinity** have no scenario of their own in `TestAllocateDecisionRecord` (soft topology
    has one now, T10); the benchmark workloads and the harness have them as far as the P9 generator makes them.
11. **Mutations marked not covered** (§8): each names the case in which it would show.
12. **The error line of D12** was never produced, so nothing shows how it reads in a log; `TestLayerVerdicts` asserts
    the flag that makes it. It is a tripwire for later changes of the search (N7; the commit message says so).
13. **HyperNodes of one tier with different tier names** (N5): the name in the summary is picked as the HyperNode
    summary picks it, a second time; not tested.
14. **The inlining of the two `layer` functions** (§3.5) is checked with `-gcflags=-m=2` by hand, not by a test.
14a. **Second pass.** S7 is tested with the real `backfill` action in one session of the unit fixtures, not on a
    cluster. N12 (what `RecordJobStatusEvent` allocates for a job without a summary) is measured once in a scratch
    test and read from `-gcflags=-m`; no committed test pins it, and the mutation that builds the text for every job
    changes no output (W15, marked equivalent). More than 8 tiers of candidates, and tier names long enough for the
    512 bytes, exist only in `TestSearchSummary`: no scenario test has a topology of more than four tiers. E4 was not
    rerun after the second pass (§0).

Uncertain, for the coordinator and the user to look at:

15. **S1 / R1** — whether accepting the alternation with documentation is enough, or one of (b)–(d) of §7.2 is wanted.
16. **W1** — the added PodGroup updates in a changing cluster (§7.3).
17. **M1's side effect** — a ready job whose second search leaves one task waiting and another without a node reports
    no summary in the event of that session (§3.2). The alternative (hide the summary only for a job that is not
    ready) would bring back M1 for a job that `preempt` makes ready in part.
18. **D1** — leaving the retry out of the message. It is the safe choice for stability; the price is that a user who
    reads only the PodGroup cannot tell that other orders were tried.
19. **D5** — "skipped by resources" for a job-level candidate without `hyperNodeFitBoundEnable`; the guide's table
    row of the argument says so now.
20. **A candidate whose score cannot be used counts as "failed verification"** (N6, accepted).
21. **D8** — `JobInfo.FitError` changes its result when the summary is set; the note for plugin authors is in the
    guide and in `scheduling-reason.md` (N8, D8 of the regression review).
22. **The V(3) line** `Selected hyperNode for job` is one line more for every job that is placed, at the verbosity many
    clusters run with; it is the line the design asks for.

## 12. Review findings and what was done

Two reviews of `9b972fccd`: the code review (`subagents/p5-code-review.md`: M1, S1–S6, N1–N10, by reading) and the
behaviour and regression review (`subagents/p5-regression-review.md`: R1, R2, W1, T1, documentation gaps D0–D9, tests
T1–T14, own differentials). The coordinator's dispositions are `subagents/p5-review-dispositions.md` (H1–H8 for the
second). Order of work: the reviewers' experiments on the unchanged `9b972fccd` first
(`evidence/p5/review/e1-e5-on-reviewed-9b972fccd.txt`), then the changes (wip commits on the branch, tag
`wip/015-p5-4`, `wip/015-p5-5`), then the five commits rebuilt (§2) and everything of §6, §8, §9 rerun (§0 says on which tree).

### 12.1 Code review

| # | finding | what was done | where it shows |
| --- | --- | --- | --- |
| **M1** | `Search: no placement exists` stays on a job that `preempt` / `gangpreempt` / `reclaim` lets wait later in the session | **E1 run unchanged on `9b972fccd`: fails, the finding is confirmed** (the text is in §3.1). **Fixed as option (a)**: `JobInfo.FitError` reports no summary for a job that has a `Pipelined` or `Allocated` task when the message is built (`reportedSearchSummary`). Finding while writing E1: `preempt` leaves jobs with network topology out, so the job of the test has a SubGroup policy without topology, and every node must be full, or the cluster as a whole is tried and the summary says "found". Side effect: §3.2 | `api/job_info.go`; `TestAllocateDecisionRecordOfJobThatPreempts` (allocate + preempt, one session; since the second pass the first row of `TestAllocateDecisionRecordAfterLaterAction`); two rows of `TestJobInfoFitError`; mutations V10–V12 noticed |
| **S1** | the counts follow where a job searched earlier in the session waits; the stability statements are false as written | **Not changed in code** (disposition). **E2 run**: as written it does not alternate; with equally full racks it does: 10 moves, 11 writes against 1 (§7.2). Committed as a test that pins it, with the analyst's c14 as a second scenario and rows for the cache gate. The three statements are corrected (guide, `scheduling-reason.md`, the test comment of `…AcrossSessions`), and the report's §7 | `TestAllocateDecisionRecordFollowsJobThatWaitsAhead`; guide, bullet "A job that waits ahead" |
| **S2** | at V(3) reasons are built and kept until the next `Execute` for jobs that end unplaced | **Fixed.** A reason is kept as the search has it (`candidateReason`: the task and the `FitErrors` object, or the sentence of the fit bound, or the SubJob) and made a text in `table()` / `describeRows()` only; a job that ends unplaced makes none below V(4); the rows of a decision are dropped when the search of the job ends. The counts stay (tests read them). Measured: +4 929 → +1 576 allocs/op at V(3) for 20 jobs that fail in 64 racks | `decision_record.go`; `TestAllocateDecisionRecordLogs` asserts no row after the search at V(3) and V(4); mutation V1 noticed |
| **S3** | no measurement; five `WithLabelValues` look-ups per search | **Fixed**: the series of a unit are looked up once (`sync.Once` per unit). Side effect accepted by the coordinator: all series of a unit appear at its first search (`metrics.md` says so). **E4 run** as single runs (§3.5); it found and removed one allocation per SubJob search that the first version of S2 had added | `metrics/hypernode_search.go`; `evidence/p5/review/e4/`; mutations M1–M10, V13–V16 |
| **S4** | the tiers of `Search:` run narrowest first, those of `HyperNode:` widest first | **Fixed**: `Search:` lists the widest tier first. Golden messages, guide and `scheduling-reason.md` follow; the record keeps its order | `searchSummary`; `TestSearchSummary`, the two rows of `TestAllocateRankVerifySubGroupJobFitErrors`; mutation V2 noticed |
| **S5** | documentation stronger than the code | **Fixed**, all eight items of the review's section 7: the stability sentence (1, 2); what "exists" is relative to — the free or releasing resources without what earlier jobs were given or wait for, no eviction, `minResources` as declared (3); "not selected" in the message of a job that is not placed (4); "skipped by resources" and "no placement exists" without `hyperNodeFitBoundEnable`, in the table row of the argument too (5); the order of the tiers (6); `result="placed"` counts a waiting job in every session (7); at which verbosity reasons are made texts (8). Also: a job with SubGroups in a cluster without HyperNodes | guide, `scheduling-reason.md`, `metrics.md` |
| **S6** | stability and truth tested for one job, one action, cache gate off | **Fixed**: E1 (another action), E2 (a second job), E3 (20 sessions with the `UnschedulableJobCache` gate: 2 writes with and without, the same cache record), E5 (on, on, on, off, off, on, restart: 3 writes, no stale summary), E6 (rows for R10 and D60/D64, and R9; those mutations are noticed now, §8) | `decision_record_sessions_test.go`; rows of `TestAllocateDecisionRecord` |
| N1 | `firstFitError` calls `FitErrors.Error()`, which caches its text in the shared object, at V ≥ 3 only | Comment where the text is made (`candidateReason.String`). With S2 the call happens only for a candidate that a line shows | `decision_record.go` |
| N2 | `RecordJobStatusEvent` builds the fallback text for every job with a summary | **Fixed**: built when the first task without a message of its own needs it (`sync.Once` in the function) | `cache/cache.go`; mutation C1 |
| N3 | the V(4) line of a layer has no cap | **Fixed**: 256 candidates, then `and n more` | `TestLayerVerdictsTable`; mutations V3, V4 |
| N4 | `maxSchedulingDimensions` 2 → 3 | Recorded. Not changed: it is the capacity of a slice outside the search loop |  |
| N5 | `NameForTier` with mixed tier names is drawn a second time | Recorded (§11.13) |  |
| N6 | an unusable score counts as "failed verification" without a `Node:` reason | Accepted; the guide has the sentence |  |
| N7 | the "inconsistent" line is a tripwire | The commit message of the record says so (`6c1936eb9`) |  |
| N8 | `FitError()` returns the summary to callers outside the repository | Note for plugin authors in the guide and in `scheduling-reason.md`; the commit message of `99b81afd9` |  |
| N9 | the cache gate | Recorded; E3 runs it, the guide describes it (D2 of the regression review) |  |
| N10 | counts that move with the fragmentation in a changing cluster | In the guide's bullet "A cluster that changes" with the analyst's numbers; test T5 (§7.3) |  |
| Dev. 5 | the score items of the winner are not logged | Listed under "not done" (§11.3) |  |
| D1–D15 | the implementer's decisions | Accepted by the reviewer; D9 changed as S2 says (the record keeps counts, the rows go) | §4 |
| E7 | status updates per minute under churn on KWOK | The coordinator's; not run by me |  |

The reviewer's uncovered paths R9, R10, D60, D64, which it found sound by reading, have rows now (E6): R10 — a
candidate in which a job with SubGroups waited fails when it is tried again (`trials 5`, SubJob searches
`10 searches, 4 placed, 18 candidates: 4 selected, 12 failed verification, 2 not evaluated, 16 trials`); D60/D64 — a
SubJob is left without a HyperNode inside a candidate by another rule than the check of the total resources, and the
candidate counts as failed verification, not as skipped.

### 12.2 Behaviour and regression review

| # | item | what was done |
| --- | --- | --- |
| **H1 = R1** (medium) | the summary of a job behind a job that can only wait alternates in an unchanged cluster | Same as S1: accepted and documented, not changed in code. The analyst's case c14 is the second scenario of `TestAllocateDecisionRecordFollowsJobThatWaitsAhead` (in the package fixtures 12 moves, 1 → 13 writes; the analyst measured 1 → 11) with the cache gate (2 → 2). The guide says who is affected, for how long, and that the cache removes it **for the jobs it holds** — my E2 scenario shows a job the cache does not hold (a job node filter), which keeps alternating with the gate on (§7.2). Alternatives for the user: §7.2 |
| **H2 = R2** (low) | the summary outlives the allocate action | Fixed by M1. The analyst's pass over the wip commit `d6aae3c78` found R2 gone under its emulation; the real actions on Kind are the verifier's (K11) |
| **H3 = W1** | in a changing cluster a count changes where the rest of the message does not | Documented with the analyst's numbers and the sentence who should not set the argument; test T5 `TestAllocateDecisionRecordFollowsFreedResources` (§7.3) |
| **H4 = T1** | "no placement exists" is said under `minResources` as declared, and about the allocate action only | Documented (guide: the three things the statement is relative to; `scheduling-reason.md`); row T7 of `TestAllocateDecisionRecord` pins `no placement exists, no hyperNode is available` for `minResources` above the requests |
| **H5** (sign-off S5–S7) | the Job's `PodGroupPending` event; a cached job shows its summary for one session; scheduled PodGroups keep the old condition after switch-off or rollback | Documented (D1, D2, D5 below). None changes how conditions live |
| **H6** | documentation gaps | all applied: **D0** the stability sentence with the cost and the advice; **D1** the `PodGroupPending` event of a Volcano Job; **D2** the cache gate, and that a job the cache does not hold keeps its summary; **D3** the other half, a cluster that changes; **D4** the widest tier is the cluster as a whole, one candidate, never skipped by the fit bound; **D5** switch-off and rollback; **D6** `metrics.md`: when the series appear, that they stay until restart; **D7** `minResources`, the allocate action only, and the table row of the argument; **D8** `FitError()` / `FitErrorForTasks()` for plugin authors; **D9** is about this report: §3.2 holds, the former §11.5 is tested now (§7.4) |
| **H7** | targeted tests of section 8 | **T4** added (c14, above). **T5** added in small. **T6** = E1. **T7** added as case c10; the variant with the queue filter is not (§11.5). **T8** the second session after the pods run: added to `…OfJobSearchedAgain`. **T10** soft topology: a row of `TestAllocateDecisionRecord` (`no placement found, tier-3: 1 failed verification; tier-2: 1 skipped by resources; tier-1: 2 skipped by resources`). **T11** the argument ignored counts nothing: added to `…OfEverySession`; "no series before the first search" is not (§11.5). **T13** = E5, with a restart. T1, T2, T3, T9, T12, T14 existed. Not added: §11.5 |
| **H8** | Kind checks K1–K15 | The Kind verifier's, on the final tip; not mine |

The analyst's unverified risks U1–U12 stay as it lists them, except U12 (the final commit exists now) and U5 in part
(E4 counts allocations; times are still not measured).

### 12.3 What else changed in the round, beyond the findings

- A row of `TestAllocateDecisionRecordLogs` for a candidate that is skipped without the fit bound (its reason was not
  covered: mutations V6, V7).
- The harness of the differential (`evidence/p5/harness/zz_p5_diff_test.go`) expects no summary in the report of a
  job that has a task that waits or is allocated, and counts those jobs (§6).
- `evidence/p5/gen_p5.py`: 22 rows rewritten for the changed lines, 16 rows added (V1–V16), 4 rows lose their mark.
- After the first complete run on `a1fcebe69` (§8): two rows of `TestRegisterHyperNodeSearchDecision` (a search that
  selects a candidate is counted; a search with an unknown result changes nothing of its unit), for the survivors M2
  and M3 that S3 had made; D71 marked equivalent, a consequence of S2; and the comment of `JobInfo.SearchSummary` says
  exactly when the summary is not reported. That is the whole difference between `a1fcebe69` and the tip of the
  review round, `8f3f6bd99`.

### 12.4 Second pass (code review of `8f3f6bd99`)

`subagents/p5-code-review.md`, "# Second pass": everything of the first pass resolved, no must-fix, one should-fix
(S7) and three notes (N11–N13); the coordinator's disposition for all four: fix. Reviewed tip: tag `review/015-p5-2` =
`8f3f6bd99`. Order of work: the changes written without running anything (both heavy slots were taken), wip commit
`3231c2278`; after "go" compiled and tested — everything passed at the first run —, S7 run against the rule of
`8f3f6bd99`, the N12 check, tag `wip/015-p5-6` = `6e6e5701d`, the five commits rebuilt (§2), and the gates, the extra
gates, the forced-on suites, both differentials and 38 mutation rows run on the new tip `a3f12ac8e` (§6, §8, §9).

| # | finding | what was done | where it shows |
| --- | --- | --- | --- |
| **S7** | with `backfill`, a pending pod without resource requests is `Allocated` in every session, so the rule of M1 hid `Search:` for the whole pending life of a job with such a pod | **Confirmed by running**: the new test row fails with `api/job_info.go` as at `8f3f6bd99` (`evidence/p5/review/second-pass/s7-on-reviewed-8f3f6bd99.txt`). **Fixed as the reviewer suggests**: `reportedSearchSummary` keeps the summary back only for a `Pipelined` or `Allocated` task with `HasSchedulingResourceRequests()` — the test by which `allocate` leaves a task to `backfill` (`allocate.go:450`, `backfill.go:167`). Checked for the three cases the coordinator names: **M1 itself** — `preempt` lets tasks with requests wait: still kept back (row "a job that preempt lets wait reports no summary"; the texts with and without the argument are equal). **A job whose only placed tasks have no requests** — reports the summary (the backfill row; two API rows, one `Allocated`, one `Pipelined`). **Both kinds at once** — a task with requests that waits keeps it back beside an allocated one without (API row). The function also returns at once for a job without a summary: the path without the argument does two map look-ups less than at `8f3f6bd99` | `api/job_info.go`; `TestAllocateDecisionRecordAfterLaterAction` (the former `…OfJobThatPreempts` as a table: preempt, backfill); three rows of `TestJobInfoFitError`; mutations V10–V12, W11, W12 |
| **N11** | with more than 8 tiers the cut dropped the narrowest tiers, which hold the most candidates | **Fixed**: the 8 narrowest tiers are named, still widest first, and the wider ones are counted in front (`3 wider tiers not listed; `, `1 wider tier not listed; `). **The same rule for the 512 bytes**, as the coordinator accepted: a summary that is too long leaves out further tiers from the widest on, the count in front being part of the length; only a single tier that is too long alone is cut with `...`. The grammar has no `and n more tiers` any more (§3.1). The common case — at most 8 tiers, at most 512 bytes — builds the summary in one pass as before; by reading it allocates what it allocated, not measured | `decision_record.go`, `searchSummary` and `widerTiers`; seven rows of `TestSearchSummary` (§10); mutations D100–D106, V2, W1–W10; the guide and `scheduling-reason.md` |
| **N12** | `RecordJobStatusEvent` captured two variables by reference: two small objects per job per session also without the argument | **Checked first** (`evidence/p5/review/second-pass/n12-escape-analysis.txt`): `go build -gcflags=-m ./pkg/scheduler/cache/` at `e39182339` reports `moved to heap: baseErrorMessage` already — the base assigns the variable twice before the closure —, so `8f3f6bd99` added **one** object (`moved to heap: withoutSearchSummary`, the `sync.Once`), not two. **Fixed**: `baseErrorMessage` is handled as at the base; what a task without a message of its own reports for a job with a summary comes from `lazyFitErrorForTasks(job)`, which is nil for a job without a summary and `sync.OnceValue(job.FitErrorForTasks)` for one with — a variable that is assigned once and captured by value. The compiler now reports the `sync.OnceValue` state and its two closures as escaping, at the call inside the branch for a job with a summary. **Measured** with `testing.AllocsPerRun(1000)` on `RecordJobStatusEvent` for a job without tasks and without a summary (scratch test `evidence/p5/harness/zz_p5_allocs_test.go`, not committed): **9 allocations at `e39182339`, 10 at `8f3f6bd99`, 9 now** | `cache/cache.go`; mutations C1, W14 noticed, W15 equivalent (it changes the work only) |
| **N13** | the sentence for authors of plugins left out the exception of M1 | **Fixed** in the guide and in `scheduling-reason.md`: "… unless a task of the job that requests resources was given a node since (it is `Allocated` or `Pipelined`)". The guide's bullet on eviction now says what the two statuses mean, that a pod without resource requests does not count and why (`backfill`), with the launcher as the example | `docs/user-guide/how_to_configure_scheduler.md`, `docs/design/scheduling-reason.md` |

What else changed with the second pass: the commit messages of `ef59ccab1` (S7) and `13876c40b` (N11);
`evidence/p5/commits/split.py` (the test file of the third commit imports `slices`); `evidence/p5/gen_p5.py`, section
"the second pass" (12 rows rewritten, 15 added: 227 rows); the harness of the differential expects no summary for a
job with a placed task **with requests** (`p5PlacedTaskWithRequests`; the generator makes no pod without requests).

Results on `a3f12ac8e` (20:58–21:40 UTC, one command after the other, under the limits):

| | result | evidence |
| --- | --- | --- |
| `tools/gates.sh` on `e39182339..a3f12ac8e` | exit 0: 40 × ok for the five commits, race 58 packages ok, shuffle ok × 3, lint SUCCESS, verify up to date | `evidence/p5/gates-p5.log` |
| extra gates | ok | `evidence/p5/gates-p5-extra.log` |
| forced-on suites × 4 | 190 / 87 and 452 / 375 failing tests and subtests with / without the record; no test fails only without it; against `8f3f6bd99` exactly two lines more, the backfill row and its test, which compare with and without the argument (§9) | `evidence/p5/suite-forced-p5-*.log`, `suite-forced-summary.txt` |
| off-path differential against `e39182339` | 20 dumps identical, 19 200 sessions per tree, the SHA-256 of every chunk as in every run before | `evidence/p5/differential/off-path-base-vs-p5.txt` |
| differential without / with the argument | 3 360 scenarios, 0 problems; the summary of the run is that of `8f3f6bd99` line for line | `evidence/p5/differential/on-off-p5.txt` |
| mutation rows of the changed lines | 38 rows: 35 noticed (4 of them after I had corrected rows of my list that did not compile), 1 not covered and 2 equivalent as marked, 0 survivors (§8) | `evidence/p5/mutation-check-p5-second-pass-rows.log`, `…-second-pass-corrected-rows.log` |

Not rerun on `a3f12ac8e`: E4 (§0), the 189 mutation rows of the lines the second pass did not change (§8), and
nothing on Kind.

