# Task 015, P10 fix round: report of the implementer

- Role: implementer of the fixes that answer `subagents/final-stack-review.md` (S1, S2, S3, S7, S8, E3).
- Worktree `<workspace>/volcano-015-p10`, branch
  `feat/015-topology-filter-rank-verify-impl-p10-fixes`, on top of the P5 tip `a3f12ac8e`. No branch of the stack was
  rewritten. Tip of this round: **`6b61abbcc`**.
- Evidence: `evidence/p10/fixes/` (progress file, E1, E8, mutation, forced-on, differential, gates).
- What I ran: unit tests, the scripts of `tools/`, scratch experiments. No Kind, no docker, no benchmark, no push.
  Everything heavy ran one at a time under `MemoryMax=16G`, `GOFLAGS=-p=4`, `GOMAXPROCS=8`, with `TMPDIR` inside
  `.015-p10-scratch/` (no command of this round wrote under `/tmp` or `/var/tmp`; see section 10 for what the CLI
  itself puts there).

## 1. Commits

`git log --oneline a3f12ac8e..6b61abbcc`:

| Commit | Subject | Finding | Fold into |
| --- | --- | --- | --- |
| `6e6377447` | `fix(allocate): keep a waiting job when its second trial fails` | S1 | `p6-subgroup-job-rank` (parts in `p5-decision-record`, see 1.1) |
| `e66a358b3` | `refactor(allocate): keep no decision record after a search` | S2 | `p5-decision-record` |
| `1d13c8b54` | `refactor(group-topology-affinity): pass the purpose via the wrappers` | S3 | `p7b-usable-region` |
| `a6a80b8cf` | `docs: correct the notes on the arguments of the allocate action` | S7, S8 | several, see 5.3 |
| `6b61abbcc` | `test(allocate): toggle every search option on one action` | E3 | `p5-decision-record` |

Subjects are 61, 58, 68, 63 and 56 characters; no body line is over 80 columns; each message has one `Signed-off-by` and
one `Co-authored-by: Copilot` line. Every commit builds and passes the packages it touches (section 7.1).

The forced-on suites, the differential and E1 ran on the tip `aeb09db84`, one step before the final one. The final tip
differs from it in one line of one test (`git diff aeb09db84 6b61abbcc`: `require.Contains` instead of
`assert.Contains` in `TestAllocateRankVerifySubGroupJobWaitsOnNomination`, see 7.3); no production line differs. The
gates and the mutation list were run again on the final hashes.

Local tags left in the worktree's repository, all on commits of this round only: `p10-wip-s1-20261130`,
`p10-before-fixup-1`, `p10-before-fixup-2`, `p10-before-fixup-3`, `p10-before-fixup-4` (= `aeb09db84`),
`p10-before-reword-1` (the tips before I rewrote my own commits). They can be deleted; they name the task like the `review/015-*` tags of S13.

### 1.1 What folding S1 into P6 needs

The fold was **not** executed or tested (the branches are final). What it takes, by file:

- `rank_verify.go`: everything belongs to P6 **except** the two lines that set the verdict of the replayed candidate
  (`verdicts.set(candidate.place, verdictWaiting, "")`, `verdicts.selected(candidate.place)`, with their comment), which
  are hooks of P5. The context around the change has hooks of P9a (`retryNotes`) and P5 (`alloc.decisions`, `verdicts`)
  that do not exist at the P6 tip, so the hunks will not apply mechanically.
- The fix calls `Recorder.ClearSubJobDecisions`, `SnapshotSubJobDecisions` and `RestoreSubJobDecisions`, which P9a adds
  (`recorder.go`). They are needed from P6 on; when P9a then adds the same text at the same place, a rebase takes the
  two additions as one.
- `rank_verify_test.go`: all P6. It uses only helpers that exist at the P6 tip (`searchFixture.open`, `fitTestVoter`,
  `waitTestFixture`, `describeWaitTestJob`, `fakeUnschedulableCacheForAllocate`). The plugin `zonesTakenOnce` moved
  here from `decision_record_test.go`, where P5 defined it: P5 must no longer define it.
- `decision_record_test.go` (P5): the row of `TestAllocateDecisionRecord` that pinned the old behaviour, the use of
  `withZonesTakenOnce`, and one new row of `TestAllocateDecisionRecordLogs` that pins the log line of the replay.

## 2. S1: the second trial of a waiting candidate

### 2.1 E1: confirmed before, three equal counts after

Scratch test `evidence/p10/fixes/e1/zz_e1_scratch_test.go` (the fixture of the review: two zones of two racks of one node,
every node held by a terminating pod, `x` without a pool handled first, `y` of pool `a` in the first rack of either zone,
hard topology at the rack tier for the SubGroups and at the zone tier for the job, `minResources` 8 CPUs; no tie key; a
new fixture and a new action per session; one configuration per test process). Sessions that end with both tasks
`Pipelined`:

| | no argument | `hyperNodeRankVerifyEnable` | + `subGroupJobRankVerifyEnable` | expected |
| --- | --- | --- | --- | --- |
| **before**, `a3f12ac8e`, 400 sessions | 295 | 307 | **241** | 300 / 300 / 225 |
| before, 960 sessions | 742 | 716 | **545** | 720 / 720 / 540 |
| **after**, `aeb09db84`, 400 sessions | 300 | 308 | **302** | 300 / 300 / 300 |
| after, 960 sessions, three runs each | 734, 701, 726 | 735, 720, 752 | 741, 713, 702 | 720 |
| after, the three runs together (2,880) | 0.750 | 0.766 | 0.749 | 0.750 ± 0.008 |

**S1 is confirmed** (3/4, 3/4, 9/16 before) and gone after the fix. Logs: `e1/e1-before-a3f12ac8e.log`,
`e1/e1-after-aeb09db84.log`. In every session of every run the test also asserted that Allocate events minus Deallocate
events equal the placed tasks and, for the sessions that end waiting, that the Recorder's decision of the job is the zone
of the tasks and that its SubGroup decisions for that zone name exactly the SubGroups that are placed (the "second,
smaller point"): no failure. On a work-in-progress state of the fix one of seven runs of 960 gave 680 for the third
configuration (the seven together: 5017 of 6720 = 0.747); I mention it because it is the largest deviation I saw.

Command (per configuration and count):
`E1_SESSIONS=<n> go test -count=1 -run 'TestE1WaitingJobTriedAgain/^<configuration>$' -v ./pkg/scheduler/actions/allocate/`
in a scratch worktree with the file copied in, under `systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0`.

### 2.2 The fix (review's option a)

`verifyRankedForJob` (`rank_verify.go`):

1. First pass as before. When a trial leaves a job with SubGroups waiting and is to be discarded, the **first** such
   trial of the layer is remembered before the discard (`rememberWaitingTrial` → `waitingTrial`).
2. Second pass as before: the waiting candidates are tried again in rank order, each after its nominations were
   restored **and now after `Recorder.ClearSubJobDecisions(job.UID, candidate)`**; the first second trial that works is
   kept. Nothing else changes on this path.
3. New: when no second trial works, `waitingTrial.replay` makes the placements of the remembered trial again and puts
   back what that trial left; the candidate (`waiting[0]`, the best-ranked one in which the job could wait) is kept
   through the same `keep` closure as any kept trial. Only when the replay itself fails (a plugin's event handler
   refuses a task) the layer fails as it did before the fix.

"A job that is placed without the argument is placed with it" now holds whenever a first trial in a candidate of the
layer works, whatever the second trials do.

### 2.3 What the replay restores, and how I know

`waitingTrial` is taken while the statements of the trial are still applied (before `discard`).

| What the first waiting trial left | How the replay restores it | Evidence |
| --- | --- | --- |
| Tasks: status, node, node resources, the plugins' view | `framework.SaveOperations` of the trial's statements, replayed with `Statement.RecoverOperations` in the trial's order (as `allocate.go` does for the winner of the search that tries all). Every plugin event handler gets one Allocate event per task; no predicate is asked. | `TestAllocateRankVerifySubGroupJobTriedAgain`: the description of the job after the replay equals that of the single trial that is kept at once (rows "the second trial places no task", "... of a job that waits with one SubGroup"); `allocates`/`deallocates` are pinned per row; E1 asserted `allocates − deallocates = placed tasks` in every session. |
| The worksheet (tasks left to place) | `jobWorksheet.ShallowCopyFrom` of the trial's worksheet, through `keep` | Not observable: a job that waits is not searched again in the session (mutation S1-08 is marked equivalent for that reason). |
| What the job and its unplaced tasks report (`JobFitErrors`, `NodesFitErrors`) | assigned back | Mutations S1-12, S1-13 are noticed (rows with `zoneOneRack`, `zoneReleasing`). |
| The node in the pod of each task (`Pod.Spec.NodeName`, which `Allocate` writes and a discard leaves) | written back **before** the operations are replayed, because an event handler reads the node of a task that waits from its pod (`predicates.runReservePlugins`) | Row "the other zone placed tasks in between": the pods of the tasks that wait name no node again; mutations S1-10, S1-19. |
| The HyperNode a trial wrote into each task (`JobAllocatedHyperNode`; `TaskInfo.Clone` does not copy it) | written back after the replay | Mutations S1-14, S1-20. |
| Nominations (`NominatedHyperNode` of the SubGroups, `nominatedNodeName` of their pods) as the trial left them: kept where it used them, dropped where it could not | `nominations.current()` taken after the trial for the SubGroups and tasks that had one before it, `restore()` after the replay | `TestAllocateRankVerifySubGroupJobWaitsOnNomination`, three new rows (kept, dropped by the trial, SubGroups of one task); mutations S1-15, S1-17, S1-21, S1-22. |
| The Recorder: what was decided for the SubGroups | `SnapshotSubJobDecisions` / `RestoreSubJobDecisions`; the job decision is saved by `adoptJobWinner` as for any kept trial | The test asserts in every row that the decision names the zone of the tasks and exactly the SubGroups that have tasks there; mutation S1-16. E1 asserted the same in every session. |
| HyperNode placement of the job and its SubGroups (`AllocatedHyperNode`, dirty flag) | nothing to do: every trial ends with `RecoverSubJobStatus`, and a waiting job is not committed | `describeWaitTestJob` in the equality above. |
| Last transactions of the tasks | cleared by `keepJobWinner`, as for any kept trial | same equality ("last transaction: false"). |

What the replay does **not** make equal to "the first trial kept at once": the `TaskInfo` objects of the placed tasks are
the clones of `SaveOperations` (as after every replay of the search that tries all), the job is marked uncacheable
(2.6), and the rejections recorded for the session are those of the later trials (not read, since the job is not
cached). Mutation list and results: section 7.3.

### 2.4 ResourceClaim and volumes

The replay is a replay of a job that **waits**: its statement is never committed (`allocateResourcesForQueues` commits
only when `JobReady`), so nothing is bound, no claim status and no PersistentVolume is written, in this case as for any
waiting job. In memory: the Allocate event of the replay runs the Reserve plugins again
(`predicates.onAllocate` → `runReservePlugins`), as the Deallocate event of the discard ran Unreserve. Reserve uses the
cycle state of the task's last predicate cycle, which is that of a later trial; that is the exposure the search that
tries all has for its replay.

- Tested: `TestAllocateRankVerifyWithResourceClaim`, new row "a job with a SubGroup that can only wait in the best
  rack, which takes no task again": the claimed task is `Allocated` and the other one `Pipelined` on the node of the
  first trial, nothing is bound, 4 Allocate and 2 Deallocate events. There the DRA filter of the second trial ran for
  the same node before the test plugin, which comes after `predicates` in the tier, rejected the pod, so the cycle
  state had the allocation. With the replay disabled (mutation S1-02) the row fails.
- Not tested, by reading only: when the last predicate cycle of a claimed task did not cover the node of the first
  trial, Reserve fails, the event handler reports the error, the replay is undone (the tasks placed again are taken
  off, row "a task cannot be placed again" with a test plugin) and the layer fails as before the fix. Volumes
  (`WaitForFirstConsumer`) take the same path through Reserve; I have no test with one.

### 2.5 Decision record (P5)

The replayed candidate gets the verdict **`selected`**, as a winner the job waited in (`layerVerdicts.waited`), with its
rank. The other candidates in which the job could wait and whose second trial failed keep `failed verification`. The
replay is not a trial: `trials` counts the two trials of the candidate as before. The record stays consistent
(`TestAllocateDecisionRecord`, row "the first zone in which the job could only wait is selected when none takes the
job again": winner `zone-1`, rank 2, `1 selected, 2 failed verification`, 5 trials; mutations S1-06, S1-07). The
metrics count the search as `placed`.

### 2.6 Unschedulable job cache, logs

- A job that is left by a replay is marked uncacheable for the session (`Session.MarkJobUncacheable`). A job with a
  `Pipelined` task is never cached anyway; the mark matters for a job that a plugin lets wait with `Allocated` tasks
  only (`TestAllocateRankVerifyUnschedulableJobCache`, new row; mutation S1-05).
- New log lines: verbosity 3, `Job waits as its first trial in hyperNode left it: no second trial placed it`
  (pinned in `TestAllocateDecisionRecordLogs`), and an error line when the replay fails (not pinned, mutation S1-24).
- A side effect I found in the differential: remembering the trial calls `framework.SaveOperations`, which logs
  `Save operations: ...` at **verbosity 4**, one line per SubGroup that the trial placed. A job with SubGroups that can
  only wait so logs these lines in every session with `subGroupJobRankVerifyEnable`. Nothing else differs (2.7).

### 2.7 Off path and unchanged behaviour

`evidence/p10/fixes/differential/` (`run-differential.sh`, summary `summary-a3f12ac8e-vs-aeb09db84.txt`), base
`a3f12ac8e` against tip `aeb09db84`, one test binary per tree, every set of arguments with the deterministic tie-break:

| What | Sessions per tree | Result |
| --- | --- | --- |
| Benchmark workloads: the 11 of `searchBenchTestCases()` and 6 rows of `BenchmarkAllocateWithHyperNodeSearch`, six argument sets (placements, messages, state of jobs and nodes, callback counts) | 102 | byte-identical (also the base against itself) |
| A seventh row of the benchmark, with racks of 128 nodes (a pod evaluates a sample of the nodes) | 6 | **not comparable**: two runs of the base differ from each other |
| Random scenarios of the P5 generator, **without** `subGroupJobRankVerifyEnable` (tie, tie+rank, tie+fit, tie+rank+fit; with the retry, with the decision record, one to three jobs, with and without terminating pods and priorities) | 8,320 | byte-identical in all 13 chunks, including the hash of the V(5) log |
| The same scenarios **with** `subGroupJobRankVerifyEnable` (tie+rank+fit+sg, and with the queue node filter) | 4,160 | byte-identical once the line `Save operations:` is left out of the hashed log; with it, the tip logs 1 to 5 more V(4) lines in the sessions in which a job waits (14 of the first 320 sessions) |

So with the argument off nothing changes, and with it on and the tie key (second trials repeat the first) nothing changes
but that log line. The replay itself is not reached by these runs; it is covered by the unit tests and by E1.

## 3. S2: no decision is kept after a search

- `decisionRecords.jobs` and its write are gone; so is `unitSearch.winnerWaited` (written by production, read by two
  tests), and the deferred reset of the rows in `finishJobDecision`, which only existed because the decision outlived
  the search. `layerVerdicts.waited` stays: `close()` reads it.
- The tests read what a user reads. A helper parses the line the action logs when a search ends
  (`Selected hyperNode for job` at V(3), `No hyperNode found for job` at V(4)) into `decisionLine`; with the summary of
  the job and the metrics that replaces the nine reads of the map. `TestAllocateDecisionRecord` keeps its table: the
  per-tier expectations of a row are summed and compared with the line (candidates, verdicts, removed HyperNodes by
  step, trials, searches of the SubGroups, retry), the verdicts by tier with the summary of a job that is not placed,
  and each row is still checked against the tiers of its fixture.
  `TestAllocateDecisionRecordMatchesSearch` checks the same invariants on the lines of every searched job.
- What is weaker than before: (1) for a job that is placed, verdicts and removed counts **by tier** are no longer
  compared, only their sums, because no output shows them by tier; (2) "candidates before the winner = rank − 1" is
  an equality for a job that is bound and an inequality for a job that waits (the tests cannot see `waited` any more);
  production's own consistency check still covers it and the tests assert that no `inconsistent` line is logged.
- Guard: 11 mutations of the record (`S2-01` … `S2-11`) are all noticed by the converted tests except one that is
  equivalent by construction (next point).
- **Left for the coordinator:** `tierVerdicts.removed` (the HyperNodes removed before ranking, by tier) is still
  written in `countRemoved` and now has no reader at all; only the totals (`jobDecision.removed`) are logged. Removing it
  also makes the "tier without candidates" branches of `searchSummary` unreachable from production and changes
  `TestSearchSummary`; I left it, it is one more change of P5's code than S2 asked for.
- Test time of `TestAllocateDecisionRecord*`: 2.6 s before, 3.2 s after (the tests now run at verbosity 4). The package:
  50.7 s → 51.1 s.
- User guide: the bullet on what is kept now reads "What a search keeps does not grow with the number of candidates:
  counts by tier, the HyperNode that was selected and, for the log, at most 16 candidates with their reasons. Nothing of
  it is kept after the search of the job." (the two sentences about what is kept after the search are gone).
- **Design draft, sentence to remove** (`docs-draft/hypernode-filter-rank-verify.md:316`): "The counts by tier and the
  selected HyperNode of the last search of each job, dropped when the next session begins." What remains true: nothing
  is kept after the search of a job; counts and candidates with reasons are kept only while it is searched.

## 4. S3: the two wrappers of `group-topology-affinity`

Chosen: the smaller diff against upstream. `hyperNodeGradientForJob` and `hyperNodeGradientForSubJob` take the purpose
and the registered callbacks call them again, as upstream's callbacks do. `TestUsableRegionGradient` now calls the
wrapper and also asks the session (`ssn.HyperNodeGradientForJobFn`, `...ForSubJobFn`) with the purpose of each row,
one of which is `PurposeEvict`: a callback or a wrapper that hard-codes the purpose fails it (mutations S3-01 … S3-04).

## 5. Documentation (S7, S8)

### 5.1 What changed

| Review | Where | Change |
| --- | --- | --- |
| S7 | guide, notes on `hyperNodeRankVerifyEnable` | New bullet: the three `e2e_job_scheduling_*` metrics get a sample (a value) for every pod that a trial places, also in a trial that is released; allocating again in the chosen HyperNode adds none; a job of two pods that fits each of four racks adds eight samples without the argument and two with it. |
| S7 | guide, notes on `subGroupJobRankVerifyEnable` | New bullet: fewer samples for a job with SubGroups that is bound; each second trial of a job that can only wait adds the samples of its pods once more. |
| S7 | `docs/design/metrics.md` | The rows of `e2e_job_scheduling_latency_milliseconds` and `e2e_job_scheduling_duration` say it; a row for `e2e_job_scheduling_last_time`, which the table did not have. |
| S1, 5.2 #6 | guide, notes on `subGroupJobRankVerifyEnable` | "placed ⇒ placed" now says that it holds for a job that can only wait as well; a new bullet describes the second trials and the replay, what the plugins see, that no pod is bound, the log line and the cache; the cost bullet says that the other waiting candidates are tried again when the first second trial fails. |
| 5.2 #1 | retry notes | The two checks of the free resources are not made for a job held to no HyperNode (no hard topology of the job or a SubGroup, no required PodGroup anti-affinity) of which a SubGroup is nominated to nodes outside the candidate; a candidate with the same usable nodes as one before it is still left to that one. |
| 5.2 #5 | retry notes | The list of what makes pods "the same": host network, scheduling gates, scheduler name, preemptable, revocable zone, NUMA policy, queue allocation gate added. |
| 5.2 #2 | retry notes | Order of pods: where the number is equal or absent, the creation time and then the UID. |
| 5.2 #3 | retry notes | The example of the skipped number says that the two nodes score the same and that the result holds for the nodes the pods choose. |
| 5.2 #4 | retry notes | A plugin that only orders makes no SubGroup a kind of its own by telling nothing; the order it gives the pods is part of the kind. |
| 5.2 #9 | retry notes | The guarantee for jobs of equal pods holds "also with kinds". |
| 5.2 #8 | guide | In the S2 commit (section 3). |
| 5.2 #10 | `docs/design/scheduling-reason.md` | One bullet names the four other arguments that change which tasks are `Schedulable`, and the labels `excluded by` / `partly excluded by`. |
| 5.2 #12 / N7 | `docs/design/unschedulable-job-cache.md` | A paragraph on `Session.MarkJobUncacheable` and the five cases in which `allocate` calls it. |
| N7 | `docs/design/Network Topology Aware Scheduling.md` | One paragraph after the Allocate Action section: arguments change the search described there. |
| 3.2 #6 | `docs/design/group-topology-affinity.md`, "HyperNode resource pre-filter" | The new signature of `allocate.FilterGradientsByMinResource` and what a caller outside the repository has to pass. The documentation has no list of changes for plugin authors; this is the paragraph that names the function. |

5.2 #7 is S7; 5.2 #11 is S7 in `metrics.md`. The number in the S7 sentence is measured (E8,
`evidence/p10/fixes/e8/`): **8 and 2**, not the 10 and 2 the review expected; the replay of the chosen trial adds no
sample. For a job with two SubGroups in two zones: 8 / 8 / 2 (no argument / rank / rank + SubGroup rank); when it can
only wait in either zone: 6 / 4 / 6.

Not done from the review's section 5: the proposals of 5.1 (names; S12 is out of this round) and the two HTML comments
of the draft.

### 5.2 Sentences of the design draft that are affected (I did not edit `docs-draft/`)

| Draft line | Now |
| --- | --- |
| `:201` "... the candidates in which it could wait are tried again in rank order and the first is kept. A job that is bound today is therefore bound." | The first **whose second trial works** is kept; when none works, the job is left as its first trial in the best-ranked of them placed it (its tasks are placed again without asking the plugins, as the search that tries all replays its winner). A job that is placed today is therefore placed, and one that is bound is bound. |
| `:279` the four cases in which a job is not cached | A fifth: a job that is left by such a replay. |
| `:316` "What is kept" | Section 3 above. |
| `:407` Observability, "Existing metrics" (fit bound only) | Also rank and verify, and the rank for jobs with SubGroups: fewer samples for a job that is placed (8 → 2 in E8); a job with SubGroups that can only wait adds the samples of its second trials. |
| Observability, log lines | Two more: V(3) `Job waits as its first trial in hyperNode left it: no second trial placed it`, and V(4) `Save operations:` for the first waiting trial of a layer. |
| `:343`, `:390` and the list of section 3.2 of the review | Unchanged by this round, except that the exported signature change now has a sentence in `docs/design/group-topology-affinity.md` the draft can point to. |

### 5.3 Where the hunks of the docs commit belong

| Hunk | Earliest branch in which every argument it names exists |
| --- | --- |
| guide: metrics bullet under `hyperNodeRankVerifyEnable` | `p3b-rank-verify` |
| guide: the four changes under `subGroupJobRankVerifyEnable` | `p6-subgroup-job-rank`, with the S1 fix |
| `metrics.md` (names three arguments) | `p6-subgroup-job-rank` |
| `group-topology-affinity.md`, signature note | `p7a-node-view`; its last clause on `hyperNodeQueueNodeFilterEnable` in `p8-queue-node-filter` |
| `scheduling-reason.md` bullet (four arguments) | `p8-queue-node-filter` |
| guide: retry note on the checks (5.2 #1) | `p9c-retry-prechecks` |
| guide: retry notes on kinds, the order of pods, the example, the plugin that orders, "also with kinds" | `p9b-subgroup-kinds` |
| `unschedulable-job-cache.md`, `Network Topology Aware Scheduling.md` | `p9a-order-retry` |

## 6. E3 as a committed test

`TestAllocateSwitchesToggledOnOneAction` (`allocate_test.go`): one action serves, on a new fixture each time, sessions
with every option → none → the two options alone that need `hyperNodeRankVerifyEnable` → every option → none; each is
compared with a new action on what `describeSearchResult` and `describeSearchState` report and on the records of the
unschedulable job cache; `view`, `podKeys`, `queueNodes` must be nil after every session, the decision record and the tie
rounds must follow the options. Three fixtures without tied candidates: a job that only the retry places
(`contentionFixture(2)`), a job that fits the emptier of two racks, a job that fits nowhere (`nowhereFixture`).

**It found no difference**: no state survives a change of the options in these fixtures. Its first run failed on one
point that was a mistake of the test, not of the action: I counted warning *lines*, and with `klog.SetOutput` a warning
is written once for every severity up to its own, so each warning appears twice. The test now checks which options
the action warns about (both at the third step, none elsewhere). Mutations E3-01 … E3-04 (the deferred reset of
`Execute`, options starting from those of the last session, tie rounds kept, decision record kept) all fail it.
Fixtures with tied candidates (a job that waits, `oneRackShortFixture`) are not in it: without the tie key their
sessions are not comparable.

## 7. Verification

### 7.1 Gates

`tools/gates.sh .015-p10-scratch/gates a3f12ac8e 6b61abbcc evidence/p10/fixes/gates.log` (`VC015_MEMORY_MAX=16G`), on
the final hashes, exit status 0, no `FAIL` line in the log:

| Step | Result |
| --- | --- |
| Per commit (`6e6377447`, `e66a358b3`, `1d13c8b54`, `a6a80b8cf`, `6b61abbcc`): `go build ./pkg/scheduler/... ./cmd/scheduler/...`, `go vet` and `go test -count=1` of the 8 packages (`actions/allocate`, `framework`, `plugins/gang`, `plugins/network-topology-aware`, `plugins/group-topology-affinity`, `util`, `api`, `unschedulable`) | all `ok`; `actions/allocate` 50.9 s, 51.9 s, 51.2 s, 51.1 s, 50.9 s (50.7 s at `a3f12ac8e`) |
| `go test -race -count=1 ./pkg/scheduler/...` at the tip | all `ok`; `actions/allocate` 108.1 s |
| `go test -race -shuffle=on -count=1` of `actions/allocate`, `framework`, `plugins/gang` | `ok` (108.2 s, 1.2 s, 1.1 s) |
| `GOTOOLCHAIN=go1.26.11 make lint` | `SUCCESS: golangci-lint verified.` |
| `GOTOOLCHAIN=go1.26.11 make verify` | `hack/../pkg up to date.`; the worktree is clean after the script's cleanup |

Per commit in addition (`evidence/p10/fixes/gates-extra.log`, final hashes): `gofmt -l pkg/ cmd/` prints nothing;
`go test -count=1 ./pkg/scheduler/metrics/... ./pkg/scheduler/conf/... ./pkg/scheduler/cache/...` is `ok` at each of the
five commits (`conf` has no test files). At the tip `go build ./pkg/... ./cmd/...` and `go vet` of `actions/allocate`
and `plugins/group-topology-affinity` pass. The script of these checks and the wrapper that every heavy command of
this round ran under (watermark check, memory cap, timeout) are kept as `evidence/p10/fixes/tools/extra.sh` and
`run.sh`.

Earlier runs, kept for the record: the same two scripts on the tip before the last fixup (`aeb09db84`, hashes
`862a61abb`, `1ed75cd9b`, `c98f11d21`, `c10def4fe`, `aeb09db84`) gave the same results (`gates-aeb09db84.log`,
`gates-extra-aeb09db84.log`). That extra log also shows that `go build ./...` fails at the tip and, identically, at
`a3f12ac8e` on `example/custom-plugin` (a package `main` without `main`, built as a plugin): not from this round. A
first run of `gates.sh` was stopped after three commits (all `ok`) because I reworded a commit message.

### 7.2 Forced-on suites

`tools/go-test-with-options.sh <worktree> '<fields>' -count=1 ./pkg/scheduler/...`; logs and `SUMMARY.txt` in
`evidence/p10/fixes/forced-on/`.

| Fields | Tree | Packages ok / failing | Failing top-level tests | Failing tests and subtests |
| --- | --- | --- | --- | --- |
| `rankVerify: true, subGroupJobRank: true` | base `a3f12ac8e` (my run; the coordinator's set has no such combination) | 57 / `actions/allocate` | 21 | 99 |
| the same | tip `aeb09db84` | 57 / `actions/allocate` | 21 | 103 |
| all seven | base, `switch-combinations/all.log` | 57 / `actions/allocate` | 54 | 452 |
| all seven | tip `aeb09db84` | 57 / `actions/allocate` | 55 | 458 |

Added on the tip, in both combinations, are only tests of this round: `TestAllocateSwitchesToggledOnOneAction` with its
three subtests (it asserts what the action keeps by the keys of the session) and the two subtests `.../rankVerify` and
`.../trying_all` of the new row of `TestAllocateRankVerifyUnschedulableJobCache` (they expect the job to be recorded
without the rank for jobs with SubGroups). With all seven options nothing else differs from the coordinator's list.

One line of the base list is missing on the tip with `rankVerify + subGroupJobRank`:
`TestAllocateQueueNodeFilterNomination/a_nomination_that_places_one_of_the_tasks_is_given_up,_and_the_rack_is_searched/queueNodeFilter=false`.
It is not an effect of this round: the job has no SubGroups, the two racks tie, the test sets no tie key, and with
`rankVerify` forced the outcome depends on which rack is ranked first. Run 40 times, it failed 21 times on the base and
19 times on the tip (`forced-on/queue-node-filter-nomination-is-random.txt`).

### 7.3 Mutation rows

`tools/mutation-check.py <scratch worktree> evidence/p10/fixes/mutation/mutations-p10.json 'TestAllocateRankVerify|TestAllocateDecisionRecord$'`
(private build cache under `.015-p10-scratch/tmp`, deleted by the tool): 43 rows.

Logs: `mutation/mutation-check-6b61abbcc.log` (the final tip); earlier runs on `9e3401f29`, `aeb09db84` (all rows) and
`d2b322855` (the S1 rows) and the first S1 run (`mutation-check-s1-wip.log`) are kept beside it.

| Rows | Lines | Noticed | Not noticed |
| --- | --- | --- | --- |
| S1-01 … S1-24 | `rank_verify.go`: every line the fix added | 21 | S1-08 and S1-18, marked **equivalent** (the worksheet of a job that waits is not read again in the session; every trial of a job begins with a new map of fit errors); S1-24, marked **not covered** (the error line of a failed replay) |
| S2-01 … S2-11 | `decision_record.go`: counts and verdicts that the tests used to read from the map and now read from the log line | 10 | S2-04, **equivalent**: the removed HyperNodes by tier have no reader (section 3) |
| S3-01 … S3-04 | `group_topology_affinity.go`: the purpose in the two callbacks and the two wrappers (package `plugins/group-topology-affinity`) | 4 | — |
| E3-01 … E3-04 | `allocate.go`: state that would survive a session or a change of the options, run against `TestAllocateSwitchesToggledOnOneAction` alone | 4 | — |

39 of 43 are noticed; none survived unexpectedly on the final tip. How the list got there:

- The first run of the 22 S1 rows left five survivors (worksheet, job fit errors, three on the nominations). I added
  rows (`zoneOneRack`, a nomination the first trial drops, SubGroups of one task) and marked the worksheet row
  equivalent.
- On `aeb09db84` the row S1-02 ("never remember a waiting trial", the behaviour before the fix) listed fewer failing
  tests than it should: a test of mine **panicked** when the job stayed unplaced (`zoneOfNode("")` in
  `TestAllocateRankVerifySubGroupJobWaitsOnNomination`), which ended the test binary before the tests after it ran.
  The status assertion in front of it is now a `require`; on the final tip S1-02 also fails the ResourceClaim row and the
  row of the unschedulable job cache, as it should. (The same pattern, an `assert` on the status followed by
  `zoneOfNode`, was in that test before this round.)

### 7.4 Differential and E1

Sections 2.7 and 2.1.

## 8. Decisions

| Decision | Alternative I rejected, and why |
| --- | --- |
| Only the **first** waiting trial of a layer is remembered. | Remembering every waiting trial (the brief's wording): only the first is replayed, and each remembered trial clones every task it placed. When the replay of the first fails, the layer fails, as the search that tries all gives up when `RecoverOperations` of its winner fails. |
| The second trials still run, and the replay is the fallback. | Replaying at once without second trials: cheaper, but it changes the path that was verified on Kind (the second trial is the allocation that is kept) for every waiting job, not only for the case that lost the placement. |
| A job left by a replay is marked **uncacheable**. | Recording the rejections of the first trial for the candidate ("exactly as kept at once"), or the union of both trials: the two trials of one candidate ended differently, so no set of rejections of this session can be trusted to name what wakes the job; P9a decides the same for its retries. It costs nothing for a job with a `Pipelined` task. |
| The nodes in the pods are written back **before** the operations are replayed. | After: the Reserve plugins read the node of a waiting task from its pod, and a later trial can have left another node there. |
| A failed replay is undone and the layer fails; the pods keep what the replay wrote into them. | Trying the next waiting candidate's first trial: would need every waiting trial remembered, for an error path. |
| The log line of the replay is at V(3) and names the candidate and how many were tried again. | No line: the guide tells operators that this case exists, and a session in which it happens is otherwise indistinguishable from one in which the second trial worked. |
| S2: the tests read the log line, the summary and the metrics. | An accessor to the finished decision: production has no reader of a finished decision, so any accessor would again exist for the tests. |
| S2: `winnerWaited` removed with the map. | Keeping it: it had no reader but tests. |
| S3: wrappers take the purpose (smaller diff against upstream). | Deleting them: larger diff against upstream in the plugin and its tests. |
| Guide bullet on what is kept: rewritten to one true statement instead of only deleting two sentences. | Deleting the two sentences alone leaves "what is kept" without saying until when. |
| E3: five steps, three fixtures, placed in `allocate_test.go`, warnings checked by option. | The seven steps of the review's sketch: the two extra steps repeat states the five already enter. Counting lines: see section 6. |
| Scratch files and build caches under `.015-p10-scratch/tmp` through `TMPDIR` and `VC015_GOCACHE_DIR`. | `mktemp` under `/tmp` or `/var/tmp` as the brief allows: my session forbids writing there. |

## 9. Not done, not tested, uncertain

- **The fold into the branches is not done and not tried** (section 1.1 lists what it needs). After folding, the gates
  and the Kind verification of P6 and of the branches above it are the coordinator's.
- **No Kind run** of the fix. Unit tests, E1, mutation, differential only.
- The replay with a ResourceClaim whose last predicate cycle did not cover the node, and with a `WaitForFirstConsumer`
  volume: by reading only (section 2.4).
- Node sampling in large HyperNodes as a cause of a second trial that differs: not reproduced. E1 uses random ties;
  the replay does not depend on why the second trial failed. The workload with sampled nodes is not comparable between
  two runs (section 2.7).
- `tierVerdicts.removed` has no reader left (section 3).
- The error line of a failed replay has no test (mutation S1-24, marked not covered).
- Not in this round, as instructed: M1, S4, S5, S6, S9, S10, S11, S12, S13 and the notes N1 … N11 except N7.
- Observations outside the scope:
  - Without any argument, the search that tries all does not choose evenly between two candidates of a job that score
    the same: in E1, of the sessions that end waiting 60 to 65 % are in `zone-0` (for example 193 against 107), with the
    rank for jobs with SubGroups about 50 % (152 against 150). `selectBestHyperNodeForJob` keeps the first of the tied
    entries in the iteration order of a map. The guide says "random as well, but not even" for a job without SubGroups;
    the job of E1 has SubGroups.
  - `klog.SetOutput` duplicates warnings and errors in the captured text (section 6); tests that count lines of a
    severity above info would count double.
- One deviation from my rules: I ran `python3` directly once, read-only, to count line lengths of the guide; everything
  else went through `uv run --no-project python`.

## 10. Leftovers

- The scratch directory `.015-p10-scratch/` is removed: its three worktrees (`base` at `a3f12ac8e`, `mut`, `gates`)
  with `git worktree remove --force` (no `git worktree prune`), then the directory with its private build caches,
  binaries and logs. What is worth keeping was copied to `evidence/p10/fixes/` before.
- The worktree `volcano-015-p10` is clean at `6b61abbcc`; the scratch tests of E1, E8 and the differential were never
  committed and are not in it (they are in `evidence/p10/fixes/e1/`, `e8/`, `differential/`).
- Local tags of this round (section 1) are left for the coordinator to delete.
- No command of mine wrote under `/tmp` or `/var/tmp`. The CLI saves tool outputs that are too long for it as
  `/tmp/<time>-copilot-tool-output-*.txt` by itself: one of mine (4.8 MB, a list of shell sessions) I deleted; the
  56 others there (4.8 MB together) come from the same CLI process as the other agents of the task, I cannot tell
  mine from theirs and left them.
- No background process of mine is running (`ps` shows none that names the scratch directory, the worktree or the
  scripts of `tools/`). The two defunct `zsh` processes on the host are children of the `tmux` server, not of this
  round. No Kind, no docker, no subagent was used; nothing was pushed.
