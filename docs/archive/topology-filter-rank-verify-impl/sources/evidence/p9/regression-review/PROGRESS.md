# P9 regression review — progress (customer behaviour and regression analyst)

Started 2026-11-30 10:07 UTC. Report: `subagents/p9-regression-review.md`.
Scratch: `<workspace>/.015-p9-regr-scratch/` (detached worktrees `base` 1a520955f, `p9a` d942869d7,
`p9c` 079edaa8e, `p9b` <tip>). Remove with `git -C volcano worktree remove --force <dir>` when done.

## Commits analysed
- base `1a520955f`, P9a `d942869d7`, P9c `079edaa8e`, P9b `2c3ac7a5c` (branch tip checked at 10:07 UTC).

## Log
- 10:07 read briefs, implementer reports (P9b report is a draft with @@ placeholders for off-path / on-off / gates), code review, dispositions, Kind report, recorder README.
- 10:19 harness written (`zz_p9regr_test.go`: own generator with families sub / queue / anti, single-session dump `TestP9RegrDump`,
  multi-session dump `TestP9RegrSessions`, log checksum `TestP9RegrOffLogs`); scripts `lib.sh`, `run-dump.sh`, `run-all-dump.sh`.
  Test binaries built for base, p9a, p9c, p9b into `<scratch>/bin/`. First result: base off == p9b off (sub, seed 1, 960 sessions,
  sha 26d0a327ef3c16eb).
- 10:23 running `run-all-dump.sh` (120 processes, ~10 s each) -> `<scratch>/out/dump-<tree>-<arm>-<family>-s<seed>.jsonl`, summary in `runs/all-dump.txt`.
- 10:44 `run-all-dump.sh` done: 120 processes x 960 sessions, 0 failed (`runs/all-dump.txt`). `analyse_dump.py` -> `runs/analysis-dump.txt`:
  off path identical in 14,400 sessions per tree (p9a, p9c, p9b against base; base with the key too); on/off: 0 problems in p9a, p9c, p9b;
  p9c vs p9a: no job lost/gained, 32 jobs with another in-memory `Pod.Spec.NodeName` residue; p9b vs p9c: 0 lost / 0 gained, 4 jobs with two SubGroups of a kind swapped.
- 10:55 added family `kinds` to the generator (separate draws) and the normalisation of the one disclosed log key in `TestP9RegrOffLogs`. Next: rebuild, kinds runs
  (p9c/p9b on+off, seeds 1-5), off-path log checksum (base vs p9b), multi-session runs, cache cases, cost constructions.
- 11:00 kinds family done (`runs/kinds-dump.txt`, `runs/analysis-kinds.txt`): 2,400 scenarios x 4 sets; off identical on p9a/p9c/p9b; on/off 0 problems;
  **p9b loses 36 job-sessions (9 scenarios) that p9c's retry places, gains 4 (1 scenario)**; retry placements 188 (p9c) -> 152 (p9b). To do: which of the lost jobs have pods of one size.
  `analyse_recorder.py` needs the tier limit from the specs (`run-specs.sh` wrote `out/specs-*.jsonl`); first version counted legitimate records.
- 11:01 binaries rebuilt with `zz_p9regr_cases_test.go` (cache cases, cost constructions). Running `run-all-sessions.sh p9b` -> `runs/sessions-p9b.txt`.
- 11:06 multi-session p9b done (`runs/sessions-p9b.txt`, `runs/analysis-sessions-p9b.txt`): without the job cache, on == off session by session in
  5,255 (no deletion) + 5,250 (deletion after session 2) sessions of the scenarios in which the retry places nothing (start state, jobs, nodes, plugin ledger,
  pod/PodGroup writes, events), 0 problems; onoff == off; onoff == on from session 2 incl. scenarios with a job the retry placed. With the job cache:
  arm off has 10 jobs that sleep although the run without the cache places them, arm on has 0.
- 11:12 p9c multi-session: same (0 problems; sleepers off 10 / on 0). p9a multi-session running. Kinds losses analysed (`runs/analysis-kinds-lost.txt`):
  9 scenarios lost by p9b, 8 with pods of different sizes in a SubGroup, **1 with one pod per SubGroup (kinds s8 scenario 79 job1: step_bound with kinds, placed by p9c)**.
  Next: replay that scenario with the per-retry log, cache cases (`TestP9RegrCacheCases`), cost (`TestP9RegrCost`), recorder count with tier limits, off-path log checksums.
- 11:20 p9a multi-session done (0 problems; sleepers off 10 / on 0). Cache cases (`run-cases.sh` -> `runs/cache-cases-*.txt`, `runs/cache-cases-summary.md`),
  cost constructions (`runs/cost-*.md`), extra (`run-extra.sh`: cache cases with all arguments, replay of kinds s8/79 -> `runs/kinds-s8-79-replay.txt`,
  off-path log checksums -> `runs/analysis-offlogs.txt`), restart arm (`run-restart.sh` -> `runs/analysis-sessions-p9b-restart.txt`), recorder counts
  (`runs/analysis-recorder.txt`, `runs/analysis-recorder-symptom.txt`), other jobs (`runs/analysis-other-jobs.txt`) all done.
- Findings so far: no regression against 1a520955f with the argument off or for jobs the search places; P9b loses placements against P9c also for jobs with one
  pod per SubGroup (doubling skips 3 of 4), guide wrong there; P9b one-kind job without a candidate left out is cached as off (sleeps like off; P9c never slept);
  retry-waiting job displaces jobs that run without the argument (26 + 18 in 24,000 sessions); Recorder defect pre-existing at 1.9 % of bound jobs, retry-bound 5.9 %.
- NEXT: write `subagents/p9-regression-review.md`, then remove the scratch worktrees and `.015-p9-regr-scratch/`.
- 11:26 **The branches moved while I worked** (rebuilt 11:08-11:13 UTC, a "second pass" after another review): P9a d942869d7 -> dbaa872e8,
  P9c 079edaa8e -> 4dd951947, P9b 2c3ac7a5c -> 8a9fab394 (three `wip(p9b)` commits on top; production code changed in order_retry.go,
  order_retry_kinds.go, order_retry_prechecks.go, framework/session_plugins.go, gang, sla). Everything above is about the OLD tips (worktrees p9a, p9c, p9b).
  Re-running dumps, kinds, sessions and cases on the NEW tips in worktrees p9a2, p9c2, p9b2 (`run-second.sh`); output names use p9a2 / p9c2 / p9b2.
- 12:05 second set done (`run-second.sh`, `run-second-rest.sh`): the tips of 11:26 UTC (dbaa872e8, 4dd951947, 8a9fab394) give byte-identical dumps to the
  first set in all 150 single-session files and all 48 multi-session files of P9b; cache cases, cost, off-path log checksums identical; on/off 0 problems;
  the doubling loss (kinds s8/79) reproduces at 8a9fab394. Analyses: `runs/analysis-dump-second.txt`, `runs/analysis-kinds-second.txt`,
  `runs/analysis-kinds-lost-second.txt`, `runs/analysis-sessions-p9b2.txt`.
- NEXT: write the report (`subagents/p9-regression-review.md` is a stub with @@VERDICT@@), then remove worktrees base, p9a, p9c, p9b, p9a2, p9c2, p9b2 and the scratch directory.
- 12:08 **DONE.** Report written: `subagents/p9-regression-review.md` (473 lines). Scratch worktrees (base, p9a, p9c, p9b, p9a2, p9c2, p9b2) removed with
  `git worktree remove --force`; `<workspace>/.015-p9-regr-scratch/` (binaries, 5 GB of dumps) removed. No background process of mine.
  Branch tips at 12:06 UTC: P9a dbaa872e8, P9c 4dd951947, P9b 8a9fab394 (wip). If P9b moves again: section 10 of the report says how to rerun (~35 min).

## Files here
- Harness (scratch tests, never committed): `zz_p9regr_test.go` (generator, single-session dump, sessions on one cache, log checksums),
  `zz_p9regr_cases_test.go` (cache cases, cost constructions).
- Runners: `lib.sh` (limits, build, run), `run-dump.sh`, `run-all-dump.sh`, `run-kinds.sh`, `run-specs.sh`, `run-sessions.sh`, `run-all-sessions.sh`,
  `run-restart.sh`, `run-cases.sh`, `run-extra.sh`, `build-second.sh`, `run-second.sh`, `run-second-rest.sh`, `run-cache-violations.sh`.
- Analyses: `analyse_dump.py` (off path, on/off, tree against tree), `analyse_kinds_lost.py`, `analyse_sessions.py`, `analyse_offlogs.py`,
  `analyse_recorder.py`, `analyse_recorder_symptom.py`, `summarise_cache_cases.py`.
- Results: `runs/` (run logs with checksums, analysis outputs, cache cases, cost tables, the replay of kinds seed 8 scenario 79).
  `runs/analysis-other-jobs.txt` was produced by an inline script (per tree: sessions in which the retry places a job, and what happens to the other jobs);
  the same counts per family are in `runs/analysis-dump*.txt` ("other job that ...").
- 12:14 one more run after the first cleanup: `run-cache-violations.sh` (P9b 8a9fab394, runs of five with the job cache, off and on, 10,800 sessions):
  0 violations (`runs/cache-violations-p9b2.txt`). Worktree and scratch directory removed again. Report updated. DONE.
