# P5 regression review — progress (customer behaviour and regression analyst)

Started 2026-11-30 16:28 UTC. Report: `subagents/p5-regression-review.md`.
Scratch: `<workspace>/.015-p5-regr-scratch/` (detached worktrees `base` e39182339, `p5` 9b972fccd;
later maybe `up` 2006640ed). Remove with `git -C volcano worktree remove --force <dir>` when done, then `rm -rf` the directory.

## Commits analysed
- before `e39182339` (P9b tip), after `9b972fccd` (P5 tip, 5 commits), upstream `2006640ed`.

## Log
- 16:28 read AGENTS.md, p5-brief, p5-implementer-report, implementer-common-brief, p9-regression-review (form). Worktrees `base`, `p5` created.
- NEXT: read the production diff, design 4.6/5.4, user guide; then write the harness (starting from evidence/p9/regression-review/zz_p9regr_test.go).
- 16:46 Read: production diff e39182339..9b972fccd (allocate.go hooks, decision_record.go, rank_verify.go, api/job_info.go, unschedule_info.go,
  cache.go, conf, metrics), docs diff (user guide notes, scheduling-reason.md, metrics.md), design 4.6 / 5.4, behaviour matrix 1.5 / 4.5.
- Harness written and built on both trees (`<scratch>/bin/base.test`, `p5.test`):
  - `zz_p5regr_test.go`: generator, ledger plugin and builder of the P9 regression harness (unchanged), plus family `tight`
    (fuller clusters, jobs without SubGroups that must share a rack or zone with pods of 2-5 CPUs; `LooseCPU`, `LoosePool`).
  - `zz_p5regr_run_test.go`: argument sets as a bit mask (1 tie, 2 rank, 4 fit, 8 sg, 16 queue, 32 retry, 64 usable-region plugin argument),
    arm off/on = without/with `hyperNodeDecisionRecordEnable`, `TestP5RegrSessions` (n consecutive sessions on one scheduler cache; status updater
    and event recorder that record and stand in for the API server; REGR_RUN=1 lets bound pods run before the next session; REGR_CACHE=1 the
    scheduler's unschedulable job cache with its records dumped; REGR_SWITCH, REGR_RESTART, REGR_DELETE; REGR_LOG=1 summary of the log lines:
    count, the kinds P5 adds, checksum of the rest, checksum of the ordered trial lines; metrics deltas of volcano_hypernode_search_*).
  - Seeding math/rand (GODEBUG=randseednop=0) does NOT make runs without deterministicTieBreakEnable reproducible (232 of 480 sessions differ
    between two runs with equal seeds; tied candidates are listed in map order). So sets without the tie-break are compared by counts, not byte by byte.
  - Timing: 960 single sessions with logs 9 s; 960 sessions of runs of 20: 3 s.
- NEXT: run-factorial.sh (off path base vs p5; on vs off; 64 argument sets), then traffic runs (20 sessions), then cases (truth, texts), cost, rollout.
- 17:01 Harness extended: `zz_p5regr_cases_test.go` (family `cases`: 15 hand-made cases c00..c13; family `cost`: REGR_COST_* construction),
  kind `ignored` = the warning of this argument only, REGR_ALLOCS also dumps the heap a session leaves (`heapKept`), REGR_FORGET=n (records of the
  unschedulable job cache expire every n sessions). Scripts: `run-sessions.sh`, `run-factorial.sh`, `run-traffic.sh <main|binding|delete|forget|base|switch>`,
  analyses `p5lib.py`, `analyse_factorial.py`, `analyse_traffic.py`, `show_cases.py`.
- 17:00 First factorial run (old kind `ignored`), preliminary: 9,600 tie-break sessions base == p5 without the argument (only the bytes of the one
  log line differ); 4,800 tie-break sessions with the argument and without rankVerify identical; 4,800 tie-break sessions with the argument and
  rankVerify identical once the summary is taken out; 6,058 summaries, counts = HyperNode summary in all; "no placement exists" never contradicted
  by a placement in another argument set. Rerunning with the final harness (`runs/factorial.txt`).
- Static findings so far (to verify / write up):
  - D8: `JobInfo.FitError` has two callers (gang.go:269 condition, cache.go:1799 event); `pkg/controllers/job/job_controller_actions.go:1055`
    copies the PodGroup condition message into a `PodGroupPending` event of the Volcano Job -> the summary also appears in `kubectl describe vcjob`
    (guide says "condition and event of the PodGroup only").
  - `SearchSummary` is not cleared by preempt / gangpreempt / reclaim / backfill: a job that allocate did not place and that a later action of the
    same session pipelines reports "Search: no placement found|exists" next to "n Pipelined" in that session (stale, like HyperNode:/Node: before).
  - "skipped by resources" and "no placement exists" appear WITHOUT hyperNodeFitBoundEnable (cases c00, c07b, c09b, c12): the total-resources check of
    the SubJob inside the candidate (decision D5). True in the cases.
  - a soft-topology job without SubGroups IS searched by HyperNode and gets a summary (case c11); its widest tier is the cluster as a whole
    ("tier-3: 1 failed verification"), which is no HyperNode object.
  - chart default verbosity is 3 (`installer/helm/chart/volcano/values.yaml:257`): rows/reasons are built for every searched job, also pending ones.
- NEXT after the factorial rerun: rebuild (heapKept, REGR_FORGET), cases with 15 scenarios and 20 sessions, `run-traffic.sh main`, then binding, delete,
  forget, base, switch; cost; metrics with the argument off; report.
- 17:14 Factorial rerun done with the final kind `ignored` (`runs/factorial.txt`, 96 processes, 0 failed; analyses `runs/analysis-factorial*.txt`):
  off path 20,160 tie-break sessions identical (base vs p5 without the argument; only `logBytes` of the options line differs);
  argument without rankVerify: 5,280 tie-break sessions identical, warning once; argument with rankVerify: 14,880 tie-break sessions identical
  once the summary is taken out; 13,413 summaries, all match the grammar, counts per tier = `HyperNode:` summary in all; no summary in a pod status or
  pod event; "no placement exists" contradicted by a placement in another set only in queue seed 12 scenario 104 (minResources 24 CPU for minMember 3 of
  6 pods of 4 CPU, sets with the queue filter: the check of the total resources counts the nodes the queue can use: 21 < 24).
- 17:37 `run-traffic.sh main` done (400 processes, 0 failed): 4,800 runs of 20 sessions per cache mode and arm. Analyses `runs/analysis-traffic-main-c{0,1}.txt`.
  Tie-break sets (54,000 sessions per arm): PodGroup status writes 10,051 -> 10,087 without the job cache (+36), 9,576 -> 9,593 with it (+17);
  pod status writes, PodGroup events, pod events equal. All extra writes are "summary-only" writes in session 2 (the session after other jobs were bound):
  one candidate moves from "failed verification" to "skipped by resources" while HyperNode: and Node: stay. None in the sessions that see an unchanged cluster.
  => FINDING W1: in a changing cluster the summary changes where the rest of the message does not; to quantify with `run-traffic.sh churn`.
- 17:45 Emulation of a later action that pipelines the job (`REGR_PIPELINE=1`, `runs/cases-later-action-pipelines.txt`): the PodGroup condition then reads
  "... 2 Pipelined, 2 minAvailable. HyperNode: ...; Search: no placement exists, tier-1: 4 skipped by resources" (6 cases) => FINDING T2 (stale summary).
- 17:46 running `run-rest.sh` (metric series, base with the key, the argument alone over 20 sessions, traffic churn / forget / delete / binding / base / switch, cost)
  -> `runs/rest.txt`, `runs/traffic-<variant>.txt`, `runs/cost.txt`. NEXT: analyses of these, then the report.
- (times above 17:45/17:46 were 17:40/17:41 UTC.)
- 18:04 `run-rest.sh` done, 0 failed: metric series (`runs/misc-checks.txt`: no series of the record before the first search with the argument, none
  with it ignored; they stay after it is switched off), `e39182339` with the key = without (960 sessions), the argument alone over 20 sessions (warning in
  session 1 only), traffic churn / forget / delete / binding / base / switch (`runs/analysis-traffic-*.txt`, `runs/analysis-switch.txt`,
  `runs/analysis-offpath-sessions.txt`, `runs/analysis-stale-conditions.txt`, `runs/analysis-per-session.txt`), cost (`runs/analysis-cost*.txt`).
- 18:05 `run-flip.sh`: constructed worst case of W1 (`runs/analysis-flip.txt`: 20 -> 140 PodGroup updates for 20 pending jobs in 20 sessions; 100 -> 700 for 100)
  and the noise of the sets with ties at random (`runs/analysis-noise.txt`).
- 18:06 **The P5 branch moved**: `d6aae3c78` "wip: review round of the decision record, not compiled yet" (17:23 UTC) on `9b972fccd`. Its user guide describes a
  case my random runs had not shown: a job behind a job that only waits. Built case c14 for it on `9b972fccd`:
  **FINDING R1 (regression, medium): unchanged cluster, 11 PodGroup updates of the job behind in 20 sessions instead of 1** (`runs/case-c14.txt`).
  The stale-summary finding is now R2.
- 18:12 One preliminary pass on `d6aae3c78` (worktree `wip`; it compiles): off path identical in 4,800 sessions, on = off without the summary, R2 gone under
  the emulation, R1 unchanged (1 -> 11), tier order of the summary reversed (`runs/analysis-wip-d6aae3c78.txt`).
- 18:16 **DONE.** Report: `subagents/p5-regression-review.md`. Worktrees `base`, `p5`, `wip` removed with `git worktree remove --force`;
  `<workspace>/.015-p5-regr-scratch/` (binaries, 2.8 GB of dumps) removed. No background process of mine. Branch tips at 18:16 UTC:
  P5 `d6aae3c78` (work in progress), P9b `e39182339`. If the P5 tip moves: section 10 of the report says how to rerun (about 75 min).

## Files here
- Harness (scratch tests, never committed; copy into `pkg/scheduler/actions/allocate/` of a detached worktree): `zz_p5regr_test.go` (generator, ledger, builder),
  `zz_p5regr_run_test.go` (argument sets, runner `TestP5RegrSessions`, dumps), `zz_p5regr_cases_test.go` (16 cases, cost constructions, `TestP5RegrMetricSeries`).
- Runners: `lib.sh` (limits, build, run), `run-sessions.sh`, `run-factorial.sh`, `run-traffic.sh <main|churn|forget|delete|binding|base|switch>`, `run-rest.sh`,
  `run-cost.sh`, `run-flip.sh`.
- Analyses: `p5lib.py`, `analyse_factorial.py`, `analyse_traffic.py`, `analyse_switch.py`, `analyse_cost.py`, `per_session.py`, `traffic_table.py`,
  `traffic_compact.py`, `show_cases.py`. Several small analyses were inline scripts; their outputs are in `runs/` (`misc-checks.txt`, `message-lengths.txt`,
  `analysis-noise.txt`, `analysis-flip.txt`, `analysis-stale-conditions.txt`, `analysis-offpath-sessions.txt`, `analysis-cost-record-size.txt`,
  `analysis-wip-d6aae3c78.txt`, `case-c14.txt`, `cases-later-action-pipelines.txt`, `cases-summaries-table.md`).
- Results: `runs/` (run logs with checksums, analysis outputs, tables). No dumps are kept.
