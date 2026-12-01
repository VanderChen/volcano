# P5 implementer progress

Worktree `<workspace>/volcano-015-p5`, branch
`feat/015-topology-filter-rank-verify-impl-p5-decision-record`, start `35370f0ce` (work-in-progress tip of P9b).

## Log

- 2026-11-30 12:14 UTC — started. Reading briefs and code. No code written yet. Current commit: `35370f0ce`.
- 12:16 — baseline confirmed at `35370f0ce`: `go build ./pkg/scheduler/... ./cmd/scheduler/...` ok; `go test -count=1
  ./pkg/scheduler/actions/allocate/` ok (47.7 s). Scratch dir `<workspace>/.015-p5-scratch/`
  (TMPDIR for my runs: `.015-p5-scratch/tmp`).
- 12:26 — briefs, design §4.6/§5.4/§12.1, proposal analysis §4d, behaviour analysis §1.5/§4.5, PROPOSAL_COMMIT §6.4–6.5 and
  the code (allocate.go, rank_verify.go, fit_bound.go, order_retry*.go, node_view.go, api/job_info.go, api/unschedule_info.go,
  gang.go, cache.go RecordJobStatusEvent, metrics) read. No code yet. Design fixed (below). Next: metrics commit, api commit
  (field + dimension), `decision_record.go` + unit tests, option + wiring, tests, docs.

## Design (decisions taken; details go to the report)

- Switch `hyperNodeDecisionRecordEnable` → `searchOptions.decisionRecord`; without `hyperNodeRankVerifyEnable` it counts as off
  with one warning when the combination appears (same handling as `subGroupJobRankVerifyEnable`).
- New file `pkg/scheduler/actions/allocate/decision_record.go`: `decisionRecords` (per session, rebuilt at every Execute, nil
  when off: every hook is a method on a nil receiver), `jobDecision` (per job search: counts per verdict per tier, counts of
  HyperNodes removed before ranking by stage, winner, ≤16 rows of candidates before the winner + "and n more", aggregate of the
  SubJob-level searches, ends of the retry), `layerRecord` (transient, one verdict per candidate index of a layer).
- Verdicts: selected, failedVerify, skippedByResources, notEvaluated, passedOver (fits, another one chosen: only in layers that
  are tried all, for candidates in which a SubGroup job could only wait, and on error paths).
- Job-level verdict of a failed trial: skippedByResources when the trial verified nothing (no SubJob trial ran, no nomination
  placed tasks) and at least one unit inside was left out by resources (fit bound, or total-resource check at the SubJob
  level); else failedVerify (conservative for "no placement exists").
- Message: new field `JobInfo.SearchSummary`, third dimension `Search:` between `HyperNode:` and `Node:` in `JobInfo.FitError()`
  only (PodGroup condition and event). Pods: `TaskSchedulingReason` unchanged; the fallback of the cache for a task without a
  message of its own uses the text without the dimension. Job-level counts only (SubJob-level searches go to log and metrics).
  No mention of the retry in the message (whether a retry happens can depend on tie choices inside a trial).
- Metrics `volcano_hypernode_search_*` (decisions_total{unit,result}; histograms candidates, trials, left_out_candidates,
  winner_rank {unit}).
- Log: V(3) one line per placed job (winner, rank, score, candidates before it with reasons); V(4) table per layer and unit,
  and the summary of an unplaced job.
- 12:50 — wip commits on the branch (`git log 35370f0ce..HEAD`): metrics (`pkg/scheduler/metrics/hypernode_search.go` + test), api
  (`JobInfo.SearchSummary`, `FormatJobSchedulingDimensions`, `FitErrorForTasks`, cache fallback, tests), `decision_record.go`,
  option + wiring (allocate.go, rank_verify.go, fit_bound.go 2 lines, order_retry.go 1 line), golden messages added to
  `TestAllocateForJobFitErrors` and `TestAllocateRankVerifySubGroupJobFitErrors`, `TestParseArgs` rows. Package tests pass with
  the switch off. Forced-on spot check (`deterministicTieBreak, rankVerify[, decisionRecord]`, allocate package): the record adds
  failures only in tests that pin the text of the job (`TestAllocateForJobFitErrors`, `TestAllocateRankVerifySubGroupJobFitErrors`,
  one row of `TestAllocateFitBoundLeavesToTrial`, `TestParseArgs/every_search_option_is_read`); no "inconsistent" record logged.
  Next: `decision_record_test.go` (record unit tests, summary format, decisions of scenarios, stability over 20 sessions with a
  recording status updater, length bound 64×4, invariants over benchmark cases and random scenarios, three sessions, metrics,
  logs), then docs, differential harness, mutation list, gates.
- 13:10 — `decision_record_test.go` written and passing (wip commit `git log -1`): `TestLayerVerdicts`, `TestSearchSummary`,
  `TestAllocateDecisionRecord` (11 scenarios: verdicts by tier, removed by step, winner/rank, SubJob searches, retry winner),
  `TestAllocateDecisionRecordAcrossSessions` (5 scenarios × 6 argument sets × 20 sessions on one cache with a status recorder that
  gives written PodGroups back to the cache: summary identical in every session, condition and event = those without the record
  plus the dimension, 1 status write of the PodGroup with and without), `TestAllocateDecisionRecordOfManyCandidates` (85 candidates
  in 4 tiers), `TestAllocateDecisionRecordMatchesSearch` (benchmark cases + 40 drawn jobs × 2 argument sets: results and callback
  counts equal without/with the record, invariants of every record), `TestAllocateDecisionRecordOfEverySession`,
  `TestAllocateDecisionRecordMetrics`, `TestAllocateDecisionRecordLogs`. allocate/api/metrics/cache packages pass.
  Next: docs (user guide, scheduling-reason.md, metrics.md), then the off-path differential against `35370f0ce`, the mutation list,
  forced-on suites, gates, commit split, report.
- 13:35 — docs written (user guide row + notes, `docs/design/scheduling-reason.md`, `docs/design/metrics.md`); wip commit `a1fa4cb40`.
  Differential harness in `evidence/p5/harness/` (adapted from the P9 harness: `zz_p5_gen_test.go` = P9 generator + a run on a
  scheduler cache with recording status updater/event recorder + hash of the V(5) logs of the action; `zz_p5_diff_test.go` = tip
  only, without/with the record; `run-chunks.sh`, `off-dump.sh`, `diff-all.sh`). Scratch worktrees `.015-p5-scratch/base`
  (`35370f0ce`) and `.015-p5-scratch/tip` (`a1fa4cb40`), binaries in `.015-p5-scratch/bin`.
  First campaign on `a1fa4cb40` (to be repeated on the final tree):
  - off path, base vs tip: 14 400 sessions per tree without the argument (6 argument sets × 1 600 scenarios; and the same with the
    retry for 1 120 scenarios) + 2 880 sessions with the argument and without `hyperNodeRankVerifyEnable`: every dump identical
    (states, records, status writes, events, callback counts, sorted V(5) logs of the action without 5 line types that differ
    between two runs of the starting commit itself), after one more unstable line type (`priority.go] Priority SubJobOrderFn`)
    was left out for the priority families.
  - tip without/with the record (`TestP5Differential`, argument sets that rank): 3 600 scenarios × 4 sets, all pass after a fix of
    the harness (the summary of one job can be the beginning of the summary of another; taken out line by line now).
  Next: small code cleanups, more test rows (later tier not evaluated, unusable score, retry ends, cache fallback for a pod
  without a message, SubGroup reasons in the table), mutation list, forced-on suites, gates, commit split, report.
- 13:45 — wip tip `20e630c1f` (branch `feat/015-topology-filter-rank-verify-impl-p5-decision-record`): cleanups of
  `decision_record.go`, more rows in `TestAllocateDecisionRecord` (later tier not evaluated, unusable score at job and SubJob
  level, retry that selects none, nomination, no gradient plugin), SubGroup reasons in `TestAllocateDecisionRecordLogs`, a pod
  that reports what the job reports in `TestAllocateDecisionRecordAcrossSessions`. Lint of the touched packages: 0 issues.
  P9b tip seen at `e39182339` (no "FINAL TIPS" block yet); its difference to `35370f0ce` is docs and tests only.
  Mutation list: `evidence/p5/gen_p5.py` → `evidence/p5/mutations-p5.json` (198 mutations, 21 marked not covered with the
  case in which they would show).
  **RUNNING (async shell `mutation`)**: `tools/mutation-check.py .015-p5-scratch/mut mutations-p5.json '<pattern>'` on a scratch
  worktree at `20e630c1f`, log `.015-p5-scratch/out/mutation-check-p5.log` (≈ 80–100 min). Nothing else heavy meanwhile.
  Next, one after the other: survivors → tests; tag `wip/015-p5-1`, rebuild the commits (metrics; api message dimension; record
  type + unit tests; option + wiring + tests; docs); gates (`tools/gates.sh`); forced-on suites; final differential on the final
  tree; rebase onto the final P9b tip when it exists; report.
- 14:30 UTC — state for a successor:
  - Mutation first run (on `20e630c1f`, log `evidence/p5/mutation-check-p5-first-run.log`): 177 of 198 processed, then the tool
    stopped at D128 because a test printed a wrongly cut UTF-8 string; survivors A32, D8, D36, D37, D46, D61, D84, D91 →
    new test rows (A32, D8), a dead consistency check removed from `unitSearch.finish()` (D36–D38 dropped), D46/D61/D91 marked
    `equivalent`, D84 `uncovered`; `TestSearchSummary` no longer prints a wrongly cut summary. The list has 195 mutations now;
    `mutations-p5.json` must be regenerated (`gen_p5.py`) and the run repeated on the final tree.
  - Tag `wip/015-p5-1` = `67f114ba0` (last wip tip). History rebuilt into 5 commits with
    `.015-p5-scratch/commits/build-commits.sh`: tip **`dc79da3bc`** (same tree as the tag):
    `0991fdbfe` metrics, `3a7754844` api, `f88c8481c` record type + unit tests, `098da1c49` option + wiring + tests,
    `dc79da3bc` docs.
  - Gates `tools/gates.sh .015-p5-scratch/gates 35370f0ce dc79da3bc`: **all ok** (`evidence/p5/gates-p5.log`); extra per-commit
    gates (metrics/cache/conf tests, gofmt, `go build ./pkg/... ./cmd/...`): ok (`evidence/p5/gates-p5-extra.log`).
  - Forced-on suites on `dc79da3bc` (`evidence/p5/suite-forced-p5-{1,1-without-record,2,2-without-record}.log`): 57 packages
    ok in each, only `actions/allocate` fails. Set 1 (`deterministicTieBreak, rankVerify, decisionRecord`): 173 failing
    tests+subtests against 86 without `decisionRecord`; set 2 (every option): 410 against 348. The additional ones are the
    tests that pin the job text without the `Search:` dimension (`TestAllocateForJobFitErrors`,
    `TestAllocateRankVerifySubGroupJobFitErrors`, one row of `TestAllocateFitBoundLeavesToTrial`) and the tests of P5 that
    compare a run without the argument with a run with it (`TestAllocateDecisionRecordAcrossSessions`, `…MatchesSearch`,
    `…OfEverySession`, `…Logs/nothing without the argument`) — the forced option turns their "without" side on.
  - P9b tip still `e39182339`, no "FINAL TIPS" block at 14:30 → not rebased yet.
  - NEXT, one after the other: (1) final differential on `dc79da3bc` (`.015-p5-scratch/scripts/off-dump.sh final`, then
    `diff-all.sh final`), summaries to `evidence/p5/differential/`; (2) final mutation run (regenerate the JSON, scratch
    worktree `mut` at `dc79da3bc`) → `evidence/p5/mutation-check-p5.log`; (3) rebase when the final P9b tip exists;
    (4) fill the placeholders of `subagents/p5-implementer-report.md`; (5) remove `.015-p5-scratch/`.
- 14:45 UTC — final differential on `dc79da3bc` done (harness binary rebuilt from the final tree):
  - off path (`evidence/p5/differential/off-path-base-vs-p5.txt`): 17 processes × 960 sessions = 16 320 sessions per tree without
    the argument (10 without, 7 with the retry) + 3 × 960 sessions with the argument and without
    `hyperNodeRankVerifyEnable`: all 20 dumps byte-identical to the starting commit.
  - without/with the argument on the tip (`evidence/p5/differential/on-off-p5.txt`): 3 360 scenarios × 4 argument sets,
    28 processes, all pass, 0 problems; 16 884 records, 91 664 candidates = sum of the verdicts, 6 728 summaries.
  - `mutations-p5.json` regenerated (195 mutations, 21 not covered, 3 equivalent).
  **RUNNING next (async shell `mutation2`)**: `tools/mutation-check.py .015-p5-scratch/mut mutations-p5.json '<pattern>'` on
  `dc79da3bc`, log `.015-p5-scratch/out/mutation-check-p5.log` → copy to `evidence/p5/mutation-check-p5.log` (≈ 65 min).
- 15:17 UTC — **REBASED onto the final P9b tip `e39182339`** (coordinator's message; block "FINAL TIPS" in `evidence/p9b/progress.md`).
  - Before the rebase: the mutation run on `dc79da3bc` finished: 195 mutations, no survivor among those that compile; 8
    mutations (D48, D49, D53, D54, D55, D79, D85, D108) did not compile (an unused variable or import in the mutated code) — the
    generator `gen_p5.py` is fixed (and D49b added: 196 mutations), they run in the final list.
  - A test and a doc sentence were added before the rebase: `TestAllocateDecisionRecordOfJobSearchedAgain` (a job that is
    ready and has a pod left is searched twice in a session; the `Unschedulable` event of its PodGroup of that session
    carries the summary of the second search, no condition, the pod reports its own reason) — squashed into commit 4; the
    user guide says it — squashed into commit 5.
  - Tags: `wip/015-p5-1` = `67f114ba0` (last wip tip), `wip/015-p5-2` = `dc79da3bc` (the tip the evidence in
    `evidence/p5/before-rebase/` names: gates, forced-on suites, differential, mutation runs), `wip/015-p5-3` = `33ab12088`
    (that tip plus the test and the sentence, still on `35370f0ce`).
  - `git rebase --onto e39182339 35370f0ce`: one conflict, `docs/design/metrics.md` (P9 reworded the row above the five
    new rows; both kept). **Tip now `9b972fccd`** (`34a48ce79` metrics, `5c99ff8b7` api, `28a59f5a5` record type,
    `90ab40895` option + wiring, `9b972fccd` docs). `git diff 35370f0ce e39182339 -- '*.go' ':!*_test.go'` and
    `git diff wip/015-p5-3 9b972fccd -- '*.go' ':!*_test.go'` are empty: the production code is that of before the rebase.
  - NEXT, one after the other, all on `e39182339..9b972fccd` (the "off" baseline is `e39182339` now): gates
    (`evidence/p5/gates-p5.log`), extra gates, forced-on suites ×4, off-path differential + on/off differential (scratch
    worktrees `base` → `e39182339`, `tip` → `9b972fccd`, binaries rebuilt), mutation list (196) → then the report.
- 15:19 UTC — sanity on `9b972fccd`: `go test -count=1` of allocate, api, metrics, cache: ok.
  **RUNNING (async shell `gates2`)**: `tools/gates.sh .015-p5-scratch/gates e39182339 9b972fccd evidence/p5/gates-p5.log`.
  After it (prepared, not started): `.015-p5-scratch/scripts/post-rebase.sh` = extra gates (`harness/extra-gates.sh`) →
  forced-on ×4 → harness binaries on `e39182339` / `9b972fccd` → `off-dump.sh rebased` → `diff-all.sh rebased` → mutation
  list (196) into `evidence/p5/mutation-check-p5.log`. The evidence of before the rebase is in `evidence/p5/before-rebase/`.
- 15:33 UTC — **gates on `e39182339..9b972fccd`: all ok** (`evidence/p5/gates-p5.log`: 5 commits × 8 packages, race suite 58 ok /
  0 FAIL, race+shuffle ok × 3, lint SUCCESS, verify up to date, clean). Two more mutations of the list did not compile
  before the rebase (D85, D108; 8 in all) — corrected; the 9 corrected rows (with D49b) run alone on `9b972fccd`: all
  noticed (`evidence/p5/mutation-check-p5-corrected-rows.log`).
  **RUNNING (async shell `postrebase`)**: `.015-p5-scratch/scripts/post-rebase.sh` (log `.015-p5-scratch/out/post-rebase.log`):
  extra gates → forced-on ×4 → harness binaries → off-dump → diff-all → mutation list (196). ≈ 70 min.
- 15:55 UTC — on `9b972fccd` (base `e39182339`), all done by `post-rebase.sh` so far:
  - extra gates ok (`evidence/p5/gates-p5-extra.log`);
  - forced-on suites (`evidence/p5/suite-forced-p5-*.log`, `suite-forced-summary.txt`): 57 packages ok, only
    `actions/allocate` fails; set 1: 174 failing tests+subtests (86 without `decisionRecord`), set 2: 436 (374);
  - off-path differential (`evidence/p5/differential/off-path-base-vs-p5.txt`): 20 processes, 19 200 sessions per tree, all
    dumps identical — and with the same hashes as before the rebase;
  - without/with the argument (`evidence/p5/differential/on-off-p5.txt`): 3 360 scenarios, 28 processes pass, 0 problems,
    the same sums as before the rebase.
  **RUNNING (same shell `postrebase`)**: the mutation list (196) on `9b972fccd` → `evidence/p5/mutation-check-p5.log`
  (started 15:52, ≈ 35 min). After it: report §8, cleanup of `.015-p5-scratch/` (worktrees base, tip, mut, gates), final message.
  The report `subagents/p5-implementer-report.md` is complete except §8.
- 16:30 UTC — **DONE.** Tip **`9b972fccd`** on `e39182339` (branch `feat/015-topology-filter-rank-verify-impl-p5-decision-record`,
  worktree `volcano-015-p5`, clean).
  - Mutation list on `9b972fccd` (`evidence/p5/mutation-check-p5.log`, exit 0): 196 mutations, 173 noticed, 20 not covered and
    3 equivalent as marked, 0 survivors, 0 not compiling. For the 187 rows that compiled before the rebase the outcome and
    the failing tests are those of the run before the rebase (the added test apart) — checked because the root disk was
    full at about 16:00 UTC during this run; no command of mine failed for it.
  - Everything rerun after the rebase is in `evidence/p5/` (gates, extra gates, forced-on ×4 + summary, `differential/`,
    mutation logs, `post-rebase.log`); what ran before it is in `evidence/p5/before-rebase/`. Harness and scripts with a
    README: `evidence/p5/harness/`.
  - Report: `subagents/p5-implementer-report.md` (complete).
  - Cleanup: the scratch worktrees `.015-p5-scratch/{base,tip,mut,gates}` removed with `git worktree remove`, the scratch
    directory (dumps, harness binaries, private TMPDIR) deleted; no background shell left; tags `wip/015-p5-1` (`67f114ba0`),
    `wip/015-p5-2` (`dc79da3bc`), `wip/015-p5-3` (`33ab12088`) kept: they hold the trees the evidence names.
  - Not done by me: Kind, benchmarks, e2e (see the report §11).

## Second round: the code review (`subagents/p5-code-review.md`, dispositions `subagents/p5-review-dispositions.md`)

- 17:23 UTC — **waiting for the coordinator's "go"; nothing heavy was run** (no build, test, vet, lint; only `git`, `grep`,
  `gofmt -l`, edits). The changes below are written in the worktree `volcano-015-p5` on top of `9b972fccd`,
  **uncommitted and not compiled** (state for a successor: `git status` shows 10 modified files and the new
  `pkg/scheduler/actions/allocate/decision_record_sessions_test.go`; `gofmt -l` is clean).
  - **M1** `api/job_info.go`: `FitError()` reports the summary through `reportedSearchSummary()`, which is empty when the
    job has Pipelined or Allocated tasks. Tests: two rows in `TestJobInfoFitError` (field `placed`);
    `TestAllocateDecisionRecordOfJobThatPreempts` (E1: `allocate` then `preempt` in one session, with and without the
    record; the condition of the job, which ends with 2 Pipelined, has no `Search:` and is the one without the record).
    `preempt` skips jobs with network topology, so the job of E1 has a SubGroup policy and no network topology.
  - **N2** `cache/cache.go`: the text for a task without a message is built by a `sync.Once` when the first such task
    needs it.
  - **S3** `metrics/hypernode_search.go`: the seven series of a unit are looked up once (`sync.Once` per unit, at the first
    search of the unit), not by five `WithLabelValues` per search. Visible change: after the first search of a unit all
    its series exist (the three results at 0, `winner_rank` without an observation).
  - **S2** `decision_record.go`: `candidateReason` (a text, or the task with its `*api.FitErrors`, or a subJob) is made a
    text only by `table()` and `describeRows()`; a layer keeps reasons for its first 17 candidates at V(3) and 256 at
    V(4); `finishJobDecision` drops `rows`/`moreRows` (deferred). `described` is gone. `TestAllocateDecisionRecordLogs`
    reads the candidates from the logged line (`wantBefore`) and asserts that the record keeps no row.
  - **N3**: `table()` lists 256 candidates of a layer and `and n more`; `TestLayerVerdictsTable`.
  - **N1**: the comment is at `candidateReason.String()`.
  - **S4**: `searchSummary` names the tiers widest first (the record keeps them narrowest first); golden strings changed
    in `rank_verify_test.go` (3) and `decision_record_test.go` (`TestSearchSummary`, 4 rows of
    `TestAllocateDecisionRecord`, `…OfManyCandidates`).
  - **S6** new file `decision_record_sessions_test.go`: helper `recordedSessions` (used by
    `TestAllocateDecisionRecordAcrossSessions` now), E1, **E2** `TestAllocateDecisionRecordFollowsJobThatWaitsAhead`
    (the reviewer's fixture, 20 sessions, ties at random and by round, writes of the PodGroup of the job behind with and
    without the record; asserts the relation between the node the job ahead waits on, the summary and the writes — the
    exact numbers for "ties by round" are to be pinned after the first run), **E3**
    `TestAllocateDecisionRecordWithUnschedulableJobCache` (gate on, real `unschedulable.JobCache`, 2 scenarios × 2
    searches × 20 sessions: sessions left out, cache records and writes equal with and without the record), **E5**
    `TestAllocateDecisionRecordSwitchedOffAndOn` (on ×3, off ×2, on: 3 writes). **E6**: two rows in
    `TestAllocateDecisionRecord` — "the zones in which the job could only wait fail when they are tried again" (R9, R10;
    test plugin `zonesTakenOnce`) and "a zone in which no SubGroup has a rack the job can use fails verification" (D60,
    D64; a zone with two nodes besides its racks and a job node rule). Their expected counts of SubJob searches are
    derived, not observed.
  - **S5 / N8 / N10** docs: user guide (stability, what "exists" is relative to, M1, tier order, `not selected`, D5, the
    cap of the V(4) line, when reasons are made, a waiting job counts as `placed`), `scheduling-reason.md` (the same and
    the `FitError()` sentence), `metrics.md` (row of `decisions_total`).
- **After "go"**, in this order, one heavy command at a time (`GOFLAGS=-p=4 GOMAXPROCS=8`, 16G cap, `df -h /` ≥ 15 % free):
  1. tag `review/015-p5` = `9b972fccd`; scratch `.015-p5-scratch/` (worktrees `base` = `e39182339`, `reviewed` =
     `9b972fccd`, `gates`, `mut`); the build scripts of the first round were deleted with the scratch directory — the split
     of `decision_record.go` / its test between commits 3 and 4 is: commit 3 = the file without `newDecisionRecords`,
     `beginJobDecision`, `finishJobDecision` and without the imports `cmp`, `slices`; its test = `searchSummaryFormat`,
     `rackCandidates`, `TestLayerVerdicts`, `TestLayerVerdictsTable`, `TestSearchSummary`.
  2. **E1 and E2 unchanged**: copy `decision_record_sessions_test.go` into the `reviewed` worktree (it needs no changed
     production code, only `withoutSearchSummary`/`recordedSessions` of its own) and run E1, E2, E3, E5 there → what the
     reviewed code does (M1 confirmed if E1 fails with `2 Pipelined` and `Search: no placement exists`).
  3. compile and run the package tests of the worktree (allocate, api, metrics, cache); fix what does not compile; pin E2
     and the two E6 rows from what is observed.
  4. E4: `-bench BenchmarkAllocateWithHyperNodeSearch -benchtime=1x -benchmem -run '^$'`, single runs: base and tip with
     `rankVerify, fitBound` (allocs/op equal?), tip with and without `decisionRecord` at V(0) and at V(3) (a scratch
     `init()` that sets the klog verbosity from the environment and discards the output).
  5. rebuild the five commits (wip commit first, tag `wip/015-p5-4`), gates `tools/gates.sh <scratch> e39182339 <tip>
     evidence/p5/gates-p5.log` (the logs of the reviewed tip move to `evidence/p5/reviewed-9b972fccd/`), extra gates,
     forced-on ×4, off-path differential (harness against the new tip), on/off differential, mutation rows of the changed
     lines (and R9, R10, D60, D64 without their "not covered" mark), report section "Review findings and what was done",
     cleanup, final message.
- 17:26 UTC — tag `review/015-p5` = `9b972fccd` set (a tag only). The uncompiled changes are saved as the wip commit
  `d6aae3c78` on the branch (`wip: review round of the decision record, not compiled yet`), so that they survive the
  session: **the branch tip is not a reviewed or gated commit until the commits are rebuilt after "go"**.
- 18:26 UTC — after "go" (one heavy command at a time; host load 1–3, memory 121 GB available, disk 36–37 %):
  - **E1–E3, E5 on the unchanged `9b972fccd`** (scratch worktree `reviewed`; `evidence/p5/review/e1-e5-on-reviewed-9b972fccd.txt`):
    E1 fails = **M1 confirmed** (`… 2 Pipelined, 2 minAvailable. HyperNode: …; Search: no placement exists, tier-1: 2 skipped by
    resources; tier-2: 1 …; tier-3: 1 …`); the job of E1 needs every node full (with 2 CPUs free the cluster as a whole is
    tried and the summary says "found"). E2: with the reviewer's fixture as written the job ahead waits on the same node in
    all 20 sessions (the racks do not score the same) — **with two equally full racks S1 is confirmed**: 10 moves in 20
    sessions with ties by round (sequence of racks 1 1 0 0 1 0 1 1 1 1 1 1 1 0 1 0 1 1 0 1), 11 writes of the PodGroup of the
    job behind with the record against 1 without; at random 10 moves in the run that was logged. E3, E5 pass on the reviewed
    code (E3: session 0 searched, 1–19 left out by the cache, 2 writes with and without; E5: 3 writes).
  - The worktree compiles; `go test` of allocate, api, metrics, cache passes (wip `2e8b7b8a7`), E2 pinned (10 moves for ties
    by round), the two E6 rows pass with the derived counts.
  - **E4** (`evidence/p5/review/e4/`, single `-benchtime=1x -benchmem` runs, options forced with
    `tools/go-test-with-options.sh`): off path base against tip — allocs/op differ by at most 0.13 % between a run of the
    base and a run of the tip, and by 0.07 % between two runs of the base. The first runs of the tip with the record on showed
    **one allocation more per SubJob search than the reviewed tip**: the two `layer` methods had grown over the inlining
    budget (cost 91 and 85 > 80), so `layerVerdicts` no longer stayed on the stack. Fixed (wip `ad433b380`: the number of
    reasons a layer keeps is worked out once per session; costs 65 and 66; the compiler reports `&layerVerdicts{...} does not
    escape` again). After it: V(0) as the reviewed tip (e.g. +1 520 allocs for 1 280 searches); V(3), 20 jobs that fail in 64
    racks: +4 929 → +1 576 allocs/op (S2).
  - The coordinator's second message (behaviour/regression review, H1–H8 in `subagents/p5-review-dispositions.md`) arrived
    during E4: to be folded into this round — next step: read `subagents/p5-regression-review.md`.
- 18:40 UTC — **H1–H8 folded in** (wip `e8dad4bbf`, `a4bd8aaf2`, `981e19bcf`, `c65415a65`; the tip of the branch is still a wip tip):
  - Tests added: the analyst's case c14 as the second scenario of `TestAllocateDecisionRecordFollowsJobThatWaitsAhead`, with
    rows for the `UnschedulableJobCache` gate (c14: 13 writes with the record against 1; with the gate 2 and 2 — the job behind
    is cached; the job behind of the first scenario has a job node rule, is **not** cacheable and keeps alternating with the
    gate: 11 against 1); `TestAllocateDecisionRecordFollowsFreedResources` (T5/W1: one node freed, `exists … 4 skipped` →
    `found … 1 failed verification, 3 skipped`, 2 writes against 1, pod messages equal); rows T7 (`minResources` above the
    requests) and T10 (soft topology) in `TestAllocateDecisionRecord`; a second session after the pods run in
    `…OfJobSearchedAgain` (T8); the ignored argument in `…OfEverySession` (T11); a restart in `…SwitchedOffAndOn`; a log row
    for a candidate that is skipped without the fit bound (reason "no hyperNode has the resources free that it asks for in all").
  - Documentation D0–D8: user guide (stability bullets with the measured numbers, who should not set the argument, the
    `PodGroupPending` event of a Volcano Job, the cache gate, the cluster as the widest tier, switch-off and rollback,
    `FitError()` for plugin authors, the second search of a ready job with the M1 exception), `scheduling-reason.md`,
    `metrics.md` (series appear at the first search of a unit, stay until restart).
  - Mutation generator `gen_p5.py`: 22 rows rewritten for the changed lines, 16 rows V1–V16 for the new lines, R9, R10, D60,
    D64 without their "not covered" mark: 212 rows, each old text occurs once in the tree.
  - The evidence of the reviewed tip moved to `evidence/p5/reviewed-9b972fccd/` (gates, forced-on, differential, mutation
    list and logs).
  - Next: full tests + vet of the packages, tag `wip/015-p5-4`, rebuild the five commits, gates, extra gates, forced-on ×4,
    differentials, mutation run, report, cleanup.
- 19:20 UTC — **the five commits are rebuilt; new tip `a1fcebe69`** (`ddcd6ceea`, `568544289`, `cbd9fd4e7`, `f0496e771`,
  `a1fcebe69` on `e39182339`; the same tree as tag `wip/015-p5-4` = `c65415a65`; branch
  `feat/015-topology-filter-rank-verify-impl-p5-decision-record` points to it). Done on it:
  - `tools/gates.sh` 18:40–18:52 UTC, exit 0: 40 × ok per commit, race 58 packages ok, shuffle ok × 3, lint SUCCESS, verify up
    to date (`gates-p5.log`).
  - pipeline `harness/review-round.sh a1fcebe69` (log `review-round.log`), started 18:52 UTC, one step after the other:
    extra gates ok (`gates-p5-extra.log`); forced-on ×4 (`suite-forced-p5-*.log`, `suite-forced-summary.txt`: 188/87 and
    450/375 failing tests and subtests with/without the record, no test fails only without it; +14 = the new tests that
    compare with and without the argument); off-path differential: **20 dumps identical, the same sha256 per chunk as at
    the reviewed tip** (`differential/off-path-base-vs-p5.txt`); on/off differential: 3 360 scenarios, 28 processes, 0
    problems, sums as at the reviewed tip except 6 712 summaries reported + 16 not reported (M1: a ready job with a task
    that waits, searched a second time) (`differential/on-off-p5.txt`).
  - **running now**: the mutation list (212 rows, `mutation-check-p5.log`, private build cache in the scratch directory),
    started 19:13 UTC.
  - Correction to the entry of 18:26 UTC: recomputed over the four off-path E4 runs, a base run and a tip run differ by at
    most 0.09 % in allocs/op in a row (not 0.13 %); two runs of one tree by up to 0.07 %.
  - The report `subagents/p5-implementer-report.md` is being rewritten for the round (the report of the reviewed tip is
    kept as `reviewed-9b972fccd/p5-implementer-report-at-9b972fccd.md`): §0–§7, §9–§12 done; §8 waits for the mutation run.
  - Next: §8 from the mutation log (survivors, if any: add tests, rebuild the commits, rerun the gates); cleanup of
    `.015-p5-scratch`; final message.
  - If the session is lost: the scratch worktrees `base`, `tip`, `gates`, `mut` under `.015-p5-scratch/` are to be removed
    (`git -C volcano worktree remove --force …`), `mut` must be clean (`git -C .015-p5-scratch/mut status`) — the mutation
    tool restores the file it mutates when it is terminated.
- 19:53 UTC — the mutation list ended on `a1fcebe69` (19:13–19:51 UTC): 212 rows, 190 noticed, 16 not covered and 3 equivalent
  as marked, **3 survivors**: D71 (the rows of a decision kept without a log: since S2 drops the rows at the end of the
  search this changes the work only → marked equivalent in `gen_p5.py`), **M2** (an unknown result is counted — since S3 it
  would be counted as `no_placement`, and the test counted series only) and **M3** (the searches that select a candidate
  are not counted — no row of the metrics test read `placed`). Two rows added to `TestRegisterHyperNodeSearchDecision`, and
  the comment of `JobInfo.SearchSummary` made exact. wip `b864eda49`, tag `wip/015-p5-5`; **commits rebuilt: new tip
  `8f3f6bd99`** (`4bf098494`, `99b81afd9`, `6c1936eb9`, `2a096fa62`, `8f3f6bd99`). `git diff a1fcebe69 8f3f6bd99`: the
  metrics test (+18 lines) and one comment in `api/job_info.go`.
  - The evidence of the run on `a1fcebe69` is in `evidence/p5/review/first-run-a1fcebe69/` (gates, extra gates, forced-on,
    both differentials, the full mutation log).
  - **Running now** on `8f3f6bd99`, one after the other: `tools/gates.sh` → `gates-p5.log`; then
    `harness/review-round.sh 8f3f6bd99` with `P5_MUTATION_LIST=mutations-p5-final-rows.json` (26 rows: all of metrics, api,
    cache, and D71) → `gates-p5-extra.log`, `suite-forced-p5-*.log`, `differential/`, `mutation-check-p5-final-rows.log`,
    `review-round.log`.
  - Next: summaries (`harness/summarize-forced.py`, `harness/summarize-diff.py`, the off-path summary), report §0, §2, §6,
    §8, §9 with the new hashes and numbers, cleanup, final message.
- 20:30 UTC — **done; final tip `8f3f6bd99`** (five commits `4bf098494`, `99b81afd9`, `6c1936eb9`, `2a096fa62`, `8f3f6bd99` on
  `e39182339`; tag `wip/015-p5-5` = `b864eda49` has the same tree). On it, 19:53–20:26 UTC, one command after the other:
  - `tools/gates.sh`: exit 0 (40 × ok per commit, race 58 ok, shuffle 3 ok, lint SUCCESS, verify up to date) — `gates-p5.log`;
  - extra gates: ok — `gates-p5-extra.log`;
  - forced-on ×4: 188/87 and 450/375, the same failing tests as on `a1fcebe69`, none only without the record —
    `suite-forced-p5-*.log`, `suite-forced-summary.txt`;
  - off-path differential against `e39182339`: 20 dumps identical (19 200 sessions per tree), the sha256 of every chunk as at
    the reviewed tip — `differential/off-path-base-vs-p5.txt`;
  - on/off differential: 3 360 scenarios, 0 problems, 6 712 summaries reported + 16 not reported (M1) —
    `differential/on-off-p5.txt`;
  - mutation rows rerun (26: metrics, api, cache, D71): 24 noticed (M2 and M3 among them), D71 equivalent as marked, J4 not
    covered as marked, exit 0 — `mutation-check-p5-final-rows.log`. With the full run on `a1fcebe69`
    (`review/first-run-a1fcebe69/mutation-check-p5.log`): 212 rows, 192 noticed, 16 not covered, 4 equivalent, 0 survivors.
  - Report rewritten for the round: `subagents/p5-implementer-report.md` (§12 "Review findings and what was done").
  - Cleanup: `.015-p5-scratch/` removed with its four worktrees (`git worktree remove --force`); the worktree
    `volcano-015-p5` is clean on the branch; tags kept: `review/015-p5`, `wip/015-p5-1` … `wip/015-p5-5`. No shell of mine
    is left running. Not touched: `.015-p5-kind-scratch/`, `.015-p5-regr-scratch/`, the other worktrees.
- 20:51 UTC — **second pass of the code review** (`subagents/p5-code-review.md`, "# Second pass", on `8f3f6bd99`): no must-fix,
  S7 and N11–N13, all **fix** (coordinator's message of 20:41 UTC). Tag `review/015-p5-2` = `8f3f6bd99` set. **Nothing heavy
  was run** (both heavy slots are taken until the coordinator's "go"): the changes are written in the worktree
  `volcano-015-p5` and saved as the wip commit named at the end of this entry, **not compiled** (`gofmt -e -l` parses them;
  8 files). **Until the commits are rebuilt after "go", the branch tip is a wip commit, not a gated one; the last gated tip
  is `8f3f6bd99` (tag `review/015-p5-2`).**
  - **S7** `api/job_info.go`: `reportedSearchSummary` returns at once without a summary, and keeps the summary back only for
    a `Pipelined` or `Allocated` task with `HasSchedulingResourceRequests()` (the test allocate and backfill split the
    tasks by). M1 itself: preempt lets tasks with requests wait → still kept back. A job whose only placed tasks have no
    requests → reports the summary. Tests: three rows of `TestJobInfoFitError` (an allocated / a waiting task without
    requests; one with requests beside one without); `TestAllocateDecisionRecordOfJobThatPreempts` became the table
    `TestAllocateDecisionRecordAfterLaterAction` with the row "backfill places a pod without resource requests" (third pod
    without requests, `minMember` 3, `backfill.New()` after `allocate`; wants `1 Allocated, 2 Pending` and the summary).
  - **N11** `decision_record.go` `searchSummary`: with more than 8 tiers of candidates the 8 narrowest are named (still widest
    first) and the wider ones are counted in front: `no placement found, 3 wider tiers not listed; tier-8: …; tier-1: …`
    (`1 wider tier not listed; `). A summary longer than 512 bytes leaves out further tiers from the widest on (the count is
    part of the length); only a single tier that is too long alone is cut with `...`. `TestSearchSummary`: golden rows for 11
    and 9 tiers, a tier without candidates, names of 201 and 216 bytes, one and three tiers with names of 601 bytes; the
    grammar `searchSummaryFormat` has the optional count in front and no `and n more tiers`.
  - **N12** `cache/cache.go`: `baseErrorMessage` is as at `e39182339` again; the text without the summary comes from
    `lazyFitErrorForTasks(job)` — nil without a summary, `sync.OnceValue(job.FitErrorForTasks)` with one — a variable that is
    initialized once and so captured by value. To check after "go": `go build -gcflags=-m ./pkg/scheduler/cache/` at
    `e39182339` and at the tip, the lines of `RecordJobStatusEvent` ("moved to heap", "func literal escapes").
  - **N13** docs: the sentence for plugin authors with the exception, in the guide and in `scheduling-reason.md`; S7 in the
    guide's "no eviction" bullet (what `Allocated` and `Pipelined` mean, a pod without requests does not count, the launcher
    example) and in `scheduling-reason.md`; N11 in both.
  - Also prepared: `commits/msg2.txt`, `msg3.txt`; `commits/split.py` (the split test imports `slices`); `gen_p5.py` section
    "the second pass": 12 rows rewritten (D100–D106, V2, V10–V12, C1), 15 rows added (W1–W15), 227 rows, each old text occurs
    once in the worktree; `harness/zz_p5_diff_test.go` follows S7 (`p5PlacedTaskWithRequests`).
  - **Plan after "go"** (one heavy command at a time): scratch `.015-p5-scratch/` with worktrees `base` (`e39182339`), `tip`,
    `gates`, `mut`; build + vet + tests of allocate, api, cache, metrics and fix what does not compile or pass; the N12 check;
    wip commit and tag `wip/015-p5-6`; rebuild the five commits (`commits/build-commits.sh`); `tools/gates.sh <scratch>
    e39182339 <tip> evidence/p5/gates-p5.log`; `harness/review-round.sh <tip>` with `P5_MUTATION_LIST` = the rows of
    `api/`, `cache/` and of the summary (D49, D49b, D99–D107, V2, W1–W10): extra gates, forced-on ×4, off-path and on/off
    differential, mutation rows; the evidence of `8f3f6bd99` moves to `evidence/p5/review/second-pass-reviewed-8f3f6bd99/`
    first; report §12 "Second pass" and the sections the changes touch (§3.1 grammar and forms, §3.2, §8, §9, §6); cleanup;
    final message with the new tip.
  - Saved: wip commit `3231c2278` on the branch (`8f3f6bd99` + 1, "not compiled yet"). Waiting for the coordinator's "go".
- 20:58 UTC — after "go" (20:53 UTC): the second-pass changes compiled and passed at the first run (`go build`, `go vet`, the
  tests of allocate, api, cache, metrics). **S7 confirmed by running**: with `api/job_info.go` as at `8f3f6bd99` the new
  backfill row fails (the condition `… 1 Allocated, 2 Pending, 3 minAvailable …` has no `Search:`), with the fix it reads
  `…; Search: no placement exists, tier-3: 1 skipped by resources; tier-2: 1 skipped by resources; tier-1: 2 skipped by
  resources` (`review/second-pass/s7-on-reviewed-8f3f6bd99.txt`). **N12 checked** (`review/second-pass/n12-escape-analysis.txt`):
  `-gcflags=-m` — the base already moves `baseErrorMessage` to the heap (it is assigned twice before the closure); the
  reviewed tip added one object (`moved to heap: withoutSearchSummary`), not two; the new code adds nothing on the path
  without a summary (the `sync.OnceValue` state is made only for a job with a summary); measured with
  `testing.AllocsPerRun` in a scratch test: 9 allocations at `e39182339`, 10 at `8f3f6bd99`, 9 now.
  - The guide and `scheduling-reason.md` say that both limits of the summary (8 tiers, 512 bytes) leave out tiers from the
    widest on.
  - wip `6e6e5701d`, tag `wip/015-p5-6`; **commits rebuilt: new tip `a3f12ac8e`** (`7f3143871`, `ef59ccab1`, `13876c40b`,
    `37972af8d`, `a3f12ac8e` on `e39182339`). The evidence of `8f3f6bd99` moved to
    `evidence/p5/review/second-pass-reviewed-8f3f6bd99/`.
  - **Running now**, one after the other: `tools/gates.sh` on `e39182339..a3f12ac8e` → `gates-p5.log`; then
    `harness/review-round.sh a3f12ac8e` with `P5_MUTATION_LIST=mutations-p5-second-pass-rows.json` (38 rows: api, cache, the
    summary) → `gates-p5-extra.log`, `suite-forced-p5-*.log`, `differential/`, `mutation-check-p5-second-pass-rows.log`,
    `review-round.log`.
  - Next: summaries, report (§12.4 "Second pass" and the sections the changes touch), cleanup of `.015-p5-scratch`
    (worktrees `base`, `tip`, `gates`, `mut`), final message.
- 21:42 UTC — **second pass done; final tip `a3f12ac8e`** (five commits `7f3143871`, `ef59ccab1`, `13876c40b`, `37972af8d`,
  `a3f12ac8e` on `e39182339`; tag `wip/015-p5-6` = `6e6e5701d` has the same tree; reviewed tips: `review/015-p5` =
  `9b972fccd`, `review/015-p5-2` = `8f3f6bd99`). On it, 20:58–21:40 UTC, one command after the other:
  - `tools/gates.sh`: exit 0 (40 × ok per commit, race 58 ok, shuffle 3 ok, lint SUCCESS, verify up to date) — `gates-p5.log`;
    extra gates ok — `gates-p5-extra.log`;
  - forced-on ×4: 190/87 and 452/375; against `8f3f6bd99` two lines more (the backfill row and its test, which compare with
    and without the argument); none fails only without the record — `suite-forced-p5-*.log`, `suite-forced-summary.txt`;
  - off-path differential against `e39182339`: 20 dumps identical, the sha256 of every chunk as in every run before —
    `differential/off-path-base-vs-p5.txt`; on/off differential: 3 360 scenarios, 0 problems, the summary of `8f3f6bd99` line
    for line — `differential/on-off-p5.txt`;
  - mutation rows of the changed lines (38: api, cache, the summary): 31 noticed, J4 not covered and W13, W15 equivalent as
    marked, **4 rows of my list did not compile** (W1, W2, W11, W12: a variable left unused) — corrected and rerun: all four
    noticed (`mutation-check-p5-second-pass-rows.log`, `…-second-pass-corrected-rows.log`). The list has 227 rows; every row
    from its last run: 205 noticed, 16 not covered, 6 equivalent, 0 survivors.
  - Not rerun on `a3f12ac8e`: E4 (the second pass changed `reportedSearchSummary`, `searchSummary` and
    `RecordJobStatusEvent`, none in the search loop), the 189 other mutation rows.
  - Report: `subagents/p5-implementer-report.md` §12.4 "Second pass" and §0, §2, §3.1, §3.2, §6, §8, §9, §10, §11; the report
    as it was at `8f3f6bd99` is in `review/second-pass-reviewed-8f3f6bd99/`.
  - Cleanup: `.015-p5-scratch/` removed with its four worktrees; the worktree `volcano-015-p5` is clean on the branch at
    `a3f12ac8e`; no shell of mine is left. Not touched: `.015-p5-kind-scratch/`, `.015-p5-regr-scratch/`, other worktrees.
