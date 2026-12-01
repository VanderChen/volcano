# P9a / P9c — running log of p9-implementer-3

Worktree `<workspace>/volcano-015-p9`, branch `feat/015-topology-filter-rank-verify-impl-p9a-order-retry`,
base `1a520955f` (`review/015-p8-final2`). Scratch: `<workspace>/.015-p9-scratch/` (removed at the end).

Rules for whoever continues: `export GOFLAGS=-p=4 GOMAXPROCS=8`; every test under
`systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- …`; one heavy command at a time; check `uptime`, `free -g` first.

## Log (newest last)

- 2026-11-30 02:28 UTC — session started. Host: load 1.5, 119 GB available. Worktree clean at `b9c007410` (15 `wip:` commits on `1a520955f`).
  Read: common brief, p9 brief, design §2.3 §4.4 §4.5 §4.7.3 §11.1 §12.1, proposal analysis §3.5 §4e §4g, p6 code review,
  p6 review fixes, p7-p8 dispositions.
- NEXT: read the diff `1a520955f..HEAD`; build; run allocate tests once (capped); write `evidence/p9/assessment.md`.
- 02:50 — assessment written (`assessment.md`): WIP is sound enough to finish; build ok; allocate tests ok (45.7 s).
  One defect found by reading: `needsEverySubJob` (ready SubGroup with a pod left). Predecessor's mutation run stopped at 22/61.
- NEXT: (1) fix `needsEverySubJob` + table row, fix `push` comment, wip commit; (2) scratch worktrees
  `.015-p9-scratch/base` (detached `1a520955f`) and `.015-p9-scratch/tip` for dumps with the harness of
  `interrupted-20261130/harness/` (copy as `zz_p9_*_test.go` into `pkg/scheduler/actions/allocate/`, never commit);
  (3) on/off differential; (4) mutation run; (5) benchmarks; (6) commits; (7) gates; (8) report.
- 02:40 — tagged the WIP tip `wip/015-p9a-20261130` (= `b9c007410`). Fixed `needsEverySubJob` (commit `c8c4ab252`,
  wip) with the table row "a SubGroup that runs has a pod left without room, in a job that needs every SubGroup":
  fails without the fix (job not placed, `front_subgroup_unplaced` everywhere), passes with it (placed after 2 retries in the zone).
- 02:45 — scratch: `.015-p9-scratch/{base,tip}` detached worktrees (`1a520955f`, WIP tip), harness in
  `.015-p9-scratch/harness/zz_p9_{gen,diff}_test.go` (predecessor's generator + running SubGroup with a pod left,
  chunking by `P9_SKIP`, key sets by `P9_KEYSETS`; differential + log checks: one end per job and candidate,
  retries ≤ steps, kinds = steps, allocate − deallocate = tasks held, no callback change without a retry trial).
  Test binaries: `bin/allocate-{base,tip}.test` (`go test -c`). Chunks of 80 scenarios (960 sessions per process):
  `scripts/run-chunks.sh`, all variants `scripts/diff-all.sh <label>` → `out/<label>/`, sums `scripts/aggregate.py`.
- 02:50 — running `scripts/diff-all.sh wip1` (12 × 800 scenarios). First 800 (seed 1): no problem.
- NEXT: read results; off-path dump base vs tip; mutation run; benchmarks; commits; gates; report.
- 03:10 — results on WIP tip + fix (`c8c4ab252`), outputs in `.015-p9-scratch/out/wip1/` (to be redone on the final tip and copied to evidence):
  on/off differential 12 × 800 scenarios × 6 argument sets: **0 problems** (single 1–5, multi 11–13, strict 21–23, no terminating 31).
  First multi run flagged "bound job differs": harness assumption (jobs take turns; a job placed by the retry changes others) — harness corrected, not a defect.
  Off-path dump base vs tip: 1,280 scenarios × 6 sets, all 8 chunks byte-identical (`scripts/off-dump.sh wip1 base tip`).
- NEXT: measure two variants (retry keeps only ready trials; no retry when the search's own first subJob was unplaced), then mutation run, benchmarks, commits, gates, report.
- 03:25 — variants measured (outputs `.015-p9-scratch/out/variants/`):
  (a) "retry keeps only trials that make the job ready": multi seeds 11–13 (2,400 scenarios): the 10 jobs that the retry
  leaves waiting are not bound by going on (bound 18/20/18 both ways) → keep the design's rule (first trial that works).
  (b) "no retry in a candidate where the search's own trial could not place its first subJob, for a job that needs every
  subJob": same outcomes, retries −10..13 %, task attempts of the sessions with the argument −5..9 % → not done in P9a
  (not in the design); to be reported, candidate for P9c.
- 03:28 — mutation run started (async shell `mutation`): `tools/mutation-check.py .015-p9-scratch/tip
  .015-p9-scratch/mut/mutations-p9a.json 'TestAllocateOrderRetry|TestParseArgs|TestSubJobDecisionsOfATrial'`
  → `.015-p9-scratch/out/mutation-check-p9a.log` (68 mutations: predecessor's 61 + O24b, O45–O50; generator
  `.015-p9-scratch/mut/gen_p9a.py`). Takes ~45 min. NOTHING else heavy while it runs.
- Meanwhile (light): docs check sentence by sentence, commit plan, report draft.
- NOTE: the clock times in this log before this line are my estimates and are wrong (they run ahead by up to 20 min):
  the session started 02:28 UTC, the mutation run started 03:08 UTC. From here on times are from `date -u`.
- 03:13 — while the mutation run goes on (21/68, 1 equivalent as expected, 1 not covered as recorded, 0 survivors so far):
  uncommitted edits in `volcano-015-p9` (tests NOT yet run, wait for the mutation run):
  `order_retry_test.go`: `TestAllocateOrderRetryKeepsWaitingTrial` as a table (waits in the zone also when a second zone
  has a free rack; bound there when the rack is in use by a running pod), new `TestAllocateOrderRetryLogs` (V(3) summary,
  V(4) every retry with the SubGroups that go first — pins "y first"); user guide: 5 sentences tightened to what tests show.
- P9c plan (after P9a is gated and reported): new file `order_retry_prechecks.go`; applies to jobs for which
  `needsEverySubJob` holds; order same nodes → capacity → counting (domain totals only, design text); need of a subJob =
  all its pending tasks when the job needs every task, else the cheapest `SubJobPlacementLowerBound` tasks per resource;
  free = Σ max(FutureIdle, 0) over `verifyNodes`; skipped by capacity/counting → key-less resource rejection for all
  worksheet tasks, no uncacheable mark unless a trial was made; 3 new end reasons + metric label values.
- 03:16 — P9c production code drafted, NOT compiled: `.015-p9-scratch/p9c/order_retry_prechecks.go` (to be put on the
  p9c branch after P9a is gated). Mutation run at 33/68, ~14 s per mutation, 0 survivors so far.
- 03:23 — mutation run finished on `c8c4ab252`: 68 mutations, exit 0: 62 noticed, 4 equivalent as expected (A2, O29, O35, O45),
  2 not covered as recorded (R2, O17). Log `.015-p9-scratch/out/mutation-check-p9a.log` (to be redone on the final tip).
- 03:26 — commit `4237f471f` (wip): `TestAllocateOrderRetryNextOrder` (table test of the rule that orders the next trial;
  covers O17, now unmarked in `mut/gen_p9a.py`), waiting-trial table, logs test, docs. Allocate package `ok` 46 s.
- NEXT: benchmarks of the failure path (host must be quiet), then squash into reviewable commits, final differential +
  mutation run on the final tip, gates, forced-on suites, report.
- 03:31 — benchmarks of the failure path measured on `4237f471f` → `evidence/p9/benchmark-p9a.txt`. Worst case of P9a is
  ×k (k SubGroups): 32 SubGroups 504 → 16,105 task attempts, 46 ms → 1.32 s (ranked); 128 SubGroups 2,049 → 261,893,
  0.37 s → 43.2 s (ranked). The 128-SubGroup rows with the search that tries all were NOT run (≈18 min each).
- NEXT: squash into reviewable commits (plan: metrics; Recorder; the option + tests; benchmark workloads; docs), then
  final differential + mutation run, gates, forced-on suites, report.
- 03:46 — final on/off differential on `4237f471f` (`diff-all.sh final`): 12 runs, exit 0, 0 problems →
  `evidence/p9/differential/on-off-p9a.txt` (totals at the top). Off-path dump (base vs `c8c4ab252`, same production
  code) → `differential/off-path-base-vs-p9a.txt`. Variants → `differential/variants-not-adopted.txt`.
  Harness and scripts copied to `evidence/p9/harness/`.
- Tags in the repository: `wip/015-p9a-20261130` (`b9c007410`, predecessor's tip), `wip/015-p9a-20261130b` (`4237f471f`).
- NEXT: commit the docs cost sentence (uncommitted), tag, `git reset --soft 1a520955f`, 5 commits (messages in
  `.015-p9-scratch/msg/`), final mutation run, gates, forced-on suites, report.
- 03:47 — history rewritten: 5 commits on `1a520955f`, tip `21618f104`, tree identical to the last wip tip
  `22cf78256` (tag `wip/015-p9a-20261130c`):
  `08c43c019` metrics, `6347cd413` Recorder, `50b475b23` the option + tests, `d9bd85fc7` benchmark workloads, `21618f104` docs.
- NEXT (in this order, one at a time): gates (`tools/gates.sh .015-p9-scratch/gates 1a520955f 21618f104
  evidence/p9/gates-p9a.log`, needs a detached scratch worktree `.015-p9-scratch/gates`), final mutation run on the
  tip (`.015-p9-scratch/tip` checked out at the tip, harness files removed), forced-on suites, report.
- 03:48 — gates started (async shell `gates`): `VC015_MEMORY_MAX=16G tools/gates.sh .015-p9-scratch/gates 1a520955f
  21618f104 evidence/p9/gates-p9a.log`. Report draft written: `subagents/p9-implementer-report.md` (P9a; §7 mutation
  and §10 gates PENDING). Branch `feat/015-…-p9c-retry-prechecks` created at `21618f104` in `volcano-015-p9` (no change yet).
- While the gates run: only editing (P9c code), no builds or tests.
- 03:53 — P9c written on branch `feat/015-…-p9c-retry-prechecks` in `volcano-015-p9`, **uncommitted and not compiled**
  (the gates of P9a are still running): `order_retry_prechecks.go` (new), `order_retry.go` (call + `noteLeftOutOfRetry`),
  `fit_bound.go` (comment), `metrics.go` (3 label values), `order_retry_test.go` (expectations of the table, logs,
  benchmark workloads), `order_retry_prechecks_test.go` (new: prechecks table, cache). To do after the gates: compile,
  run, fix expectations by reasoning (callbacks test!), metrics test + `docs/design/metrics.md`, user guide, mutation
  list, differential P9c vs P9a (dump with the retry on, both trees, ignoring record and counts), benchmarks, gates.
- 03:58 — P9a gates done on `21618f104` (12 min): `evidence/p9/gates-p9a.log` (5 commits ok, race suite ok, race+shuffle ok,
  lint SUCCESS, verify up to date, status clean), `gates-p9a-extra.log` (metrics test at commit 1, gofmt, build, vet).
- 04:05 — forced-on suites: `evidence/p9/suite-forced-p9a-{1,2,3,4}.log` — only `actions/allocate` fails; with `orderRetry`
  alone 8 tests (121 lines): TestParseArgs, the TestAllocateOrderRetry* tests that compare with/without, and two explained
  ones (TestAllocateTieBreakAdvancesRounds: every job is placed in the first cycle; TestAllocateFitBoundUnschedulableJobCache:
  the job was tried again and is not cached).
- 04:06 — final P9a mutation run started (async shell `mutation4`) on `.015-p9-scratch/tip` @ `21618f104`:
  log `.015-p9-scratch/out/mutation-check-p9a-final.log` → copy to `evidence/p9/mutation-check-p9a.log` when done (~16 min).
  P9c (uncommitted, on its branch in `volcano-015-p9`) waits for it: compile and run only after this run.
- 04:08 — P9c work in progress committed on `feat/015-…-p9c-retry-prechecks` as `wip:` (NOT compiled, NOT run yet):
  code, tests with expected ends derived by reasoning (see the table in the commit), metrics labels, docs.
  Expectations still to be confirmed by running: `TestAllocateOrderRetryCallbacks` (counts change: rack 0 is not tried
  again), `TestAllocateOrderRetryOfEqualSubGroups` (`wantRetried` 15?), the cache test of the prechecks.
- 04:22 — final P9a mutation run done on `21618f104`: 68 mutations, exit 0 (63 noticed, 4 equivalent, 1 not covered: R2)
  → `evidence/p9/mutation-check-p9a.log`, `mutations-p9a.json`, `gen_p9a.py`. **P9a is complete and reported**
  (`subagents/p9-implementer-report.md`, sections 0–11).
- P9c next: compile the wip on `feat/015-…-p9c-retry-prechecks` (+ uncommitted rows added at 04:13), run tests, fix
  expectations, mutation list `.015-p9-scratch/mut/gen_p9c.py` (30 mutations, strings validated), differential P9c vs
  P9a, benchmarks, commits, gates, report §13.
- 04:27 — P9c compiles; all tests of allocate pass (`ok` 45.6 s) with the expectations derived by reasoning; fixed: the
  callbacks counts (rack 0 is not tried again) and the cache test (needs a job the search records: `shortZoneFixture`).
  wip commit `0c1918646` on the p9c branch.
- 04:32 — P9c against P9a, both with the argument (`scripts/retry-dump.sh p9c p9a prechecks`): 1,440 scenarios × 6 sets,
  placements / states / messages / node resources identical in 9 of 9 chunks; one scenario differs in the stale
  `Pod.Spec.NodeName` of two tasks that wait (left by trials that are no longer made); task attempts 300,395 → 210,221.
  → `evidence/p9/differential/p9c-against-p9a.txt`.
- 04:33 — on/off differential of P9c running (async shell `diff-p9c`): `P9_TREE=prechecks scripts/diff-all.sh p9c`
  → `.015-p9-scratch/out/p9c/`. The harness now accepts a record that is completed with a rejection that names no node.
- NEXT: mutation list of P9c (`mut/gen_p9c.py`, 30) and the P9a list again on the P9c tree; benchmarks; 3 commits
  (prechecks + tests + metric labels; docs); gates; forced-on; report §13.
- 04:43 — on/off differential of P9c done: 12 runs, exit 0, 0 problems; the retry places the same jobs as P9a (65 / 66 /
  78 / 15); retries 9,582 → 2,213 (one job), 12,442 → 3,129 (three jobs), 5,434 → 797 (strict)
  → `evidence/p9/differential/on-off-p9c.txt`.
- 04:45 — `tierLimit` shared by the rule and the checks; allocate tests `ok`; wip commit `172459a34` on the p9c branch.
- 04:46 — mutation run on the P9c tree started (async shell `mutation-p9c`): `.015-p9-scratch/mut/mutations-p9c.json`
  (96 = the 68 of P9a adapted + 28 of P9c; generator `mut/gen_p9c.py <out> mutations-p9a.json`), log
  `.015-p9-scratch/out/mutation-check-p9c.log`, ~23 min. Nothing else heavy meanwhile.
- NEXT after it: benchmarks of P9c (4 rows, off / on, ranked and tries all for 32 SubGroups), squash the 3 wip commits
  into 3 commits (messages `.015-p9-scratch/msg/c1.txt`, `c2.txt` (fill RESULTS), `c3.txt`), gates, forced-on, report §13.

## 05:02 — TWO ADDITIONS FROM THE COORDINATOR (a successor must read this first)

Order of work from now on: (1) finish and commit P9c as planned → (2) review fixes into P9a, rebase P9c, gates →
(3) write the P9a/P9c report sections and tell the coordinator the final tips of P9a and P9c as soon as they are fixed
(the regression review and the Kind run start on them) → (4) P9b.

**Addition 1 — review findings on P9a** (independent code review of `1a520955f..21618f104`, no must-fix).
- Review: `subagents/p9-code-review.md`. Task list = the coordinator's dispositions: `subagents/p9-review-dispositions.md`
  (A code fixes A1–A6, B behaviour decisions — D1 "waiting trial is kept" is accepted, C tests, D documentation, E harness).
- A1 = Finding 1: the order of the worksheet is remembered as "tried" although the search handed a SubGroup's leftover
  pods out before the next SubGroup (reachable with the `priority` plugin and SubGroups of different pod priority).
  FIRST run the reviewer's row unchanged (= experiment E1) and report the result, THEN fix.
- A2 restore the captured nominations before every trial of the retry.
- A3 rename the counter so that it says it counts candidates, and add a counter of the job trials the retry made.
- A4 the summary line at V(3) only for candidates in which a trial was made, the others at V(4).
- A5 a job without SubGroup policy pays nothing with the argument on.
- A6 a comment.
- Tests of section 5 of the review; documentation table of section 6.
- Apply to the P9a commits (rebuild the five commits so each stays reviewable), rebase P9c on top, rerun what the changes
  invalidate: `tools/gates.sh`, the forced-on suites, the mutation list for changed lines, the on/off differential in
  chunks ≤ 960 sessions.
- Answer every item in `subagents/p9-implementer-report.md` under a section "Review findings and what was done".
- BEFORE rewriting: tag the reviewed tip `review/015-p9a` at `21618f104`.

**Addition 2 — P9b is now part of the task.** Brief: `subagents/p9b-brief.md`. Kinds (design §4.5.1 同类, label keys
read by selectors, declaration of the pod metadata keys a plugin reads: `AddPodMetadataKeysFn` / `PodMetadataKeysRead`,
fallback "an enabled filtering/scoring plugin that does not declare → every SubGroup a kind of its own" = today's
behaviour), doubling, "orders that differ only within kinds are tried once" (a job of one kind starts no retry trial),
D = Σ(1 + ⌈log₂ m⌉), no new switch. Third branch `feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds` stacked
on P9c. Report `subagents/p9b-implementer-report.md`, progress `evidence/p9b/progress.md`.

Unchanged: host limits (one heavy command at a time, `GOFLAGS=-p=4`, `GOMAXPROCS=8`, cap 16G, watermark, ≤ 960 sessions
per test process, no Kind, no background polling loops), no push, sign-off + Copilot trailer, never touch other
worktrees. A Kind verifier reads the P9a tip from `.015-p9-kind-scratch/` (not mine — do not touch), and the code
reviewer may come back; neither touches `volcano-015-p9`.

State at 05:02: the P9c mutation rehearsal is still running (async shell `mutation-p9c`, ~47+/96); uncommitted in
`volcano-015-p9` (p9c branch): one more row of `TestAllocateOrderRetryNextOrder` (covers O6, which survived on the P9c
tree). P9c wip commits on the branch: `3ee696488`, `0c1918646`, `172459a34`.
- 05:06 — P9c mutation rehearsal (96) done: survivors O6 (tier limit in a narrower candidate: no row exercised it once
  racks are left out) and P8 (a job that needs every pod counted by fewer); both now have a row (`…NextOrder` row
  "a subJob that needs a zone has the tier of a rack…", prechecks row "a zone without the CPUs of all pods…").
  P9, P16, P20 did not compile (unused variables): fixed in `mut/gen_p9c.py`. Final run after the review fixes.
- 05:08 — P9c benchmarks → `evidence/p9/benchmark-p9c.txt`: short by room = cost of the argument off (the count leaves
  the zones out); short by pool unchanged (42.6 s at 128 SubGroups, ranked).
- 05:09 — **P9c committed (3 commits on `21618f104`, tip `023b775db`, NOT gated — gates run once after the review
  fixes are in P9a and P9c is rebased):** `fad4d3d03` metrics labels, `a1648a7c6` prechecks + tests, `023b775db` docs.
  Tags: `review/015-p9a` = `21618f104` (the reviewed P9a tip), `wip/015-p9c-20261130b` = `023b775db`.
- NEXT (addition 1): E1 and E4 at `21618f104` in `.015-p9-scratch/gates` (scratch, revert after), then A1–A6 + tests +
  docs on the P9a branch as wip commits, rebuild the five commits, rebase P9c, harness with `priority`, differentials,
  mutation lists, gates, forced-on, report section "Review findings and what was done", tell the coordinator the tips.
- 05:10 — E1 at `21618f104` (the reviewer's row, unchanged): **Finding 1 confirmed** — job unplaced, ends `{0, step_bound}`
  in rack, zone and cluster for all three searches → `evidence/p9/review/e1-before-fix.txt`.
- 05:14 — E4 at `21618f104` (before A4), 32 SubGroups one rack short, one session: V(3) lines ranked 3,326 → 106,218
  (×32), tries all 52,529 → 1,680,838 (×32, 230 MB) → `evidence/p9/review/e4-log-lines-before.txt`
  (scratch test `.015-p9-scratch/harness/zz_e4_test.go`).
- 05:20 — review fixes A1–A7 in the code, wip commit `c53746dfb` on the **P9a branch** (now checked out in
  `volcano-015-p9`; the P9c branch is at `023b775db`, to be rebased): A1 `trialSubJobs` notes whether the queue handed a
  subJob out again before another was handed out (`jobTrial.leftoversEarly`, `blockedCandidate.asOrdered`); A2
  `left.nominations.restore()` before every trial; A3 counters `subjob_order_retry_candidates_total{end_reason}` and
  `subjob_order_retry_trials_total`, log line "Retry of job in hyperNode with other orders of its subJobs ended";
  A4 that line at V(3) only when a trial was made, else V(4); A5 `notesForOrderRetry` (option on and SubGroup policy);
  A6/A7 comments. Existing retry tests pass (they now read the ends at V(4)).
- NEXT: tests of section 5 of the review (rows 1–10, 12; UnusableScore second row; logs test for V(3)/V(4)); docs D;
  then rebuild the five P9a commits, rebase P9c, harness with `priority`, differentials, mutation, gates, forced-on.
- 05:25 — review rows added to `TestAllocateOrderRetry` (wip `5c4fb8f61` on the P9a branch): Finding 1 (priority plugin)
  → `{1, succeeded}` in the rack; hard zone tier fitting only across zones; the miss example (E2: `subGroupSize` < pods);
  optional SubGroup promoted; pods outside the policy ×2; nomination row (A2/N2; fixture `nominatedPoolMoveFixture`: x
  with two pods nominated to rack 1, expected zone `{2, succeeded}`) — fails without the `restore()` before each trial
  (checked by removing it: 3 subtests fail).
- NEXT: rows 7 (waiting within a tier), 2 (job after a failed retry), 3/E3 (two sessions on one cache), 5 (argument
  alone), UnusableScore control row, logs test for A4, A5 row; then docs D; then rebuild commits.
- 05:36 — review tests done, wip `HEAD` of the P9a branch (see `git log`): row 7 (`…KeepsWaitingTrial`: job that must fit a rack
  waits in the first rack although the second would bind it + control), row 2 (`…BeforeLaterJob` table: after the job
  of `nowhereFixture` the later job is placed the same, same reports/state, allocates − deallocates = pods held), row 3
  (`TestAllocateOrderRetryBeforeNextSession`: two sessions on one cache, one action; fails when the restore of
  `Pod.Spec.NodeName` or of the nominations is removed — checked), row 5 (`TestAllocateOrderRetryAlone`),
  `…WithUnusableScore` second row, `…Logs` (V(3): only candidates with a trial; V(4): all, fixture `fewerPodsFixture`),
  A5 row in `…PlacesTheSame` (job without SubGroups). `wantRetried = 15` still exact after A1–A5 → kept.
  R2 stays uncovered (needs a second trial of a waiting candidate that fails: only with random ties).
- NEXT: docs D (review §6 table) → full allocate+metrics tests → rebuild the five P9a commits → rebase P9c → harness
  (priority plugin, V(4), renamed line) → differentials → mutation lists → gates → forced-on → report.
- 05:41 — docs D applied (user guide notes rewritten per review §6, `docs/design/metrics.md`, header comment); row "the second
  rack is free and scored higher" (order within a tier: by name, by rank with `subGroupJobRankVerifyEnable`); E4 after A4 →
  `evidence/p9/review/e4-log-lines-after.txt` (unchanged volume: ×32). wip `27416a6dd`, tag `wip/015-p9a-20261130d`.
- 05:45 — harness updated (`P9_PRIORITY=1`: priority plugin + pod priorities + more SubGroups with a pod beyond their size;
  end line renamed; logs read at V(4)); old copies in `evidence/p9/harness/before-review/`, old results in
  `evidence/p9/differential/before-review/`. Off path base vs new P9a: 1,600 scenarios × 6 argument sets identical
  (`differential/off-path-base-vs-p9a.txt`).
- 06:06 — on/off differential on the new P9a tree: 15 runs × 800 scenarios, **0 problems** (`differential/on-off-p9a.txt`):
  single 65/1,428 placed by the retry, strict 78/802, multi 66/1,891 (13 other jobs lose their place), no terminating
  15/295, priority 25/685, priority multi 28/664 (5 lose). Retries single 9,582 → 9,725 (A1 tries the worksheet order
  where the search handed leftovers out early).
- NEXT: benchmark re-check (attempt counts), rebuild the five P9a commits (messages in `.015-p9-scratch/msg/`), rebase P9c,
  P9c differentials, gates ×2, forced-on, mutation lists, report.
- 06:10 — **P9a rebuilt as five commits, tip `d942869d7` (NOT yet gated)**, tree identical to wip `27416a6dd`
  (tag `wip/015-p9a-20261130d`): `8ce2171c7` metrics, `44cd6e7a9` Recorder, `47059254f` option + tests, `772fb3812`
  benchmark workloads, `d942869d7` docs. Benchmark re-check: attempt counts unchanged (appended to `benchmark-p9a.txt`).
- NEXT: `git rebase --onto d942869d7 21618f104 feat/015-…-p9c-retry-prechecks` (old P9c tip `023b775db`, tag
  `wip/015-p9c-20261130b`), resolve, new review rows get P9c expectations, rebuild 3 commits (msg c1..c3), then
  differentials P9c, gates P9a (`1a520955f..d942869d7`), gates P9c, forced-on, mutation lists, report.
- 06:22 — **gates on the P9a tip `d942869d7`: all ok** (`evidence/p9/gates-p9a.log`: 5 commits build/vet/tests, race suite,
  race+shuffle, lint SUCCESS, verify up to date, clean). The gate logs of before the review are in
  `evidence/p9/before-review/`. Still to run for P9a: extra per-commit checks (metrics/conf), forced-on suites, mutation
  list (`.015-p9-scratch/mut/gen_p9a.py` updated: 81 mutations, all `old` strings unique at the tip).
- 06:22 — P9c rebased on `d942869d7`: wip tip `b28937b1a` (3 commits, old messages; retry tests pass; the review rows
  have P9c expectations: `capacity_short` / `same_usable_nodes` where the free resources tell). NEXT: full tests, P9c
  differentials, rebuild the 3 commits with `.015-p9-scratch/msg/c1..c3.txt`, gates P9c.
- 06:35 — **FOUND ON THE WAY (pre-existing, not fixed, needs the coordinator's decision):** the Recorder keeps the subJob
  decisions of trials that were given up and applies them at a later commit of the same job in the session (a job that
  is ready with pods left is searched again): a subJob is then recorded in a wider HyperNode than its tasks are in.
  Reproduced at `1a520955f` with no argument of the retry → `evidence/p9/recorder-stale-decision/` (README + scratch
  test). It showed as 3 scenarios (14 sessions, `priority` runs) in which P9c and P9a differ in the recorded HyperNode of
  one subJob after the second commit; placements, task states and node resources are identical in all 1,760 scenarios of
  `retry-dump.sh` (the kept trial and the first commit are the same in both trees).
- 06:35 — running: on/off differential on the P9c tree (`out/review-p9c`, async shell `diffp9c`). NEXT: totals →
  `differential/p9c-against-p9a.txt`, `on-off-p9c.txt`; rebuild the 3 P9c commits with msg c1..c3 (c2 needs the numbers);
  gates P9c; forced-on P9a/P9c; mutation lists; report.
- 06:42 — P9c differentials after the review fixes: on/off 15 runs × 800 scenarios, **0 problems**, same jobs placed as P9a
  (65 / 66 / 78 / 15 / 25 / 28), retries one-job 9,725 → 2,253 (`differential/on-off-p9c.txt`); P9c against P9a (retry on):
  1,760 scenarios, placements / task states / node resources identical, task attempts −31 %; 3 scenarios differ in the
  recorded HyperNode of a subJob after a second commit (the Recorder finding above) (`differential/p9c-against-p9a.txt`).
  Benchmark re-check: counts unchanged (`benchmark-p9c.txt`).
- 06:44 — **P9c rebuilt as three commits on `d942869d7`, tip `079edaa8e` (gates running → `evidence/p9/gates-p9c.log`)**:
  `81fa705f0` metrics labels, `11c434579` prechecks + tests, `079edaa8e` docs. Tree = wip `b28937b1a` (tag
  `wip/015-p9c-20261130c`).
- NEXT: gates P9c; extra per-commit checks + forced-on suites for P9a and P9c; tell the coordinator the tips; mutation
  lists (P9a 81 in `.015-p9-scratch/mut/mutations-p9a.json`, P9c via `gen_p9c.py`); report §7, §10, §12, §13; then P9b.
- 06:53 — **gates on the P9c tip `079edaa8e`: all ok** (`evidence/p9/gates-p9c.log`: 3 commits build/vet/tests, race suite,
  race+shuffle, lint SUCCESS, verify up to date, clean).

> ## TIPS FOR THE COORDINATOR (06:53 UTC) — code final, both gated
> - **P9a** `feat/015-topology-filter-rank-verify-impl-p9a-order-retry` = **`d942869d7`** (5 commits on `1a520955f`; the
>   reviewed state is the tag `review/015-p9a` = `21618f104`; `git diff review/015-p9a d942869d7` = the review fixes).
> - **P9c** `feat/015-topology-filter-rank-verify-impl-p9c-retry-prechecks` = **`079edaa8e`** (3 commits on `d942869d7`).
> - Still running after this note, test-only consequences possible (I will say so here if a tip changes): forced-on
>   suites, extra per-commit checks, mutation lists of both tips. Then the report sections, then P9b.
> - Open point that needs a decision: `evidence/p9/recorder-stale-decision/README.md` (pre-existing Recorder defect,
>   reproduced at `1a520955f` without the argument; not fixed).
- 07:06 — extra per-commit checks ok for both tips (`gates-p9a-extra.log`, `gates-p9c-extra.log`); forced-on suites done for
  both tips (`suite-forced-p9a-{1..4}.log`, `suite-forced-p9c-{1..4}.log`): only `actions/allocate` fails, only tests that
  assert the behaviour without the argument; report §10 and §12.4 filled.
- 07:07 — running: P9a mutation list (81) in `.015-p9-scratch/tip` @ `d942869d7` → `evidence/p9/mutation-check-p9a.log`
  (async shell `mutp9a`, ~25 min). After it: P9c list (109) in the same worktree @ `079edaa8e` →
  `evidence/p9/mutation-check-p9c.log`: `python3 tools/mutation-check.py <worktree> evidence/p9/mutations-p9c.json
  'TestAllocateOrderRetry|TestParseArgs|TestSubJobDecisionsOfATrial'`.
- 07:28 — **P9a mutation list done: 81 mutations, 75 noticed, 5 equivalent (A2, O29, O35, O45, N11), 1 not covered (R2),
  0 survived** (`evidence/p9/mutation-check-p9a.log`, exit 0). The P9a tip stays `d942869d7`.
- 07:31 — running: P9c mutation list (109) in `.015-p9-scratch/tip` @ `079edaa8e` → `evidence/p9/mutation-check-p9c.log`
  (async shell `mutp9c`, ~30 min). P9b is being written meanwhile on its branch (see `evidence/p9b/progress.md`).
- 07:56 — **P9c mutation list done: 109 mutations, 98 noticed, 7 equivalent, 4 not covered (R2, P11, P19, P20), 0 survived**
  (`evidence/p9/mutation-check-p9c.log`, exit 0). The P9c tip stays `079edaa8e`. Report §7, §10, §12.4, §13, §14 filled:
  **the P9a/P9c part of the task is complete** (tips unchanged since 06:53). What remains is P9b
  (`evidence/p9b/progress.md`) and, at the very end, the cleanup of the scratch worktrees.
