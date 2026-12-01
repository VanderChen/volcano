# P9 Kind verification — running notes of the Kind verifier

For whoever continues after an interruption. Newest entries last. Times are UTC (`date -u`).

## Rules that bind this work (restated)

- Never touch the worktree `<workspace>/volcano-015-p9` (the implementer works there).
- Do not edit `kind/common/`, `kind/p6/`, `kind/p7/`; everything of P9 lives in `kind/p9/`.
- One Kind cluster of mine at a time, named `vc-015-p9`, at most 9 nodes; it is created only when
  `docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l` prints 0, and deleted by the run that created it.
- Images only through `kind/common/build-scheduler-image.sh` (tags `dev-015-p9`, `dev-015-p9-p9c`), one at a time.
- Nothing under `/tmp`: scratch is `<workspace>/.015-p9-kind-scratch/` (`VC015_SCRATCH`).
  The detached worktrees to build from are there too: `wt-p9a` (`21618f104`), later `wt-p9c`.
  Remove them at the end with `git -C <workspace>/volcano worktree remove <path>`.
- No Go tests, benchmarks or linters. No `git push`. No commits in the volcano repository.

## After an interruption, first

1. `kind get clusters` — delete `vc-015-p9` if it is there (`PHASE=p9 VC015_KUBECONFIG_DIR=<scratch>/kube ../common/cluster.sh down`).
2. `docker images | grep dev-015-p9` — `docker rmi` what is left.
3. `ps -ef | grep -E 'kubectl.*logs -f|verify.sh|run.sh'` — stop leftovers of this verification only.
4. `git -C <workspace>/volcano worktree list | grep 015-p9-kind-scratch`.

## Log

- 04:00 — started. Host: load 10, 114 GB available. The coordinator's cluster `vc-015-p7` (9 nodes) is running, so no
  cluster of mine until it is gone. Read: AGENTS.md, p9 brief, implementer report (draft), progress.md, design §2.3,
  §4.5, §11.2, `order_retry.go`, `order_retry_test.go` (table), user guide, `kind/common`, `kind/p6`, `kind/p7`.
- 04:08 — detached worktree `.015-p9-kind-scratch/wt-p9a` at `21618f104` (for reading and, later, for the build).
- NEXT: write `kind-config.yaml`, `scheduler-conf.tmpl.yaml`, `lib.sh`, `run.sh`, `toggle.sh`, `compare.sh`,
  `verify.sh`; `bash -n` all of them; wait for the P7 cluster to go; development runs (`HOLD=1`); final run; report.
- 04:30 — written and `bash -n` clean: `kind-config.yaml`, `scheduler-conf.tmpl.yaml`, `lib.sh`, `run.sh`, `toggle.sh`,
  `compare.sh`, `verify.sh`. Dry-tested without a cluster (stubbed `kubectl`, in `.015-p9-kind-scratch/selftest/`): the
  manifests of `job`/`vcjob`/`topology` parse as YAML; `retry_log`, `ends_of`, `orders_of` on synthetic log lines.
  NOT yet run on a cluster. Design decisions of the scripts:
  - 16 slots per worker; occupants (`free 1=4 2=5`: 4 free on n1, 5 on n2, none elsewhere) shape the scenarios.
  - Topologies `main` (zone-1: rack-1..6, zone-2: rack-7,8, region-1; one node per rack), `pair` (K39), `hb` (usable region).
  - Expectations of the configuration `on` are the rows of `TestAllocateOrderRetry` for the same jobs (see compare.sh).
  - `verify.sh` has `VC015_HOLD=<seconds>`: cluster + images, then waits (or until `<scratch>/release` exists), then
    cleans up. Used to develop: `run.sh <label> <tag> '<args>' '<plugin args>'` with `SCENARIOS=... SCENARIOS_KEEP=1`.
  - P9c (`feat/015-…-p9c-retry-prechecks`) is `3ee696488 wip … NOT compiled` at 04:26: so far P9a only.
- NEXT: wait until `docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l` is 0 (P7 run of the coordinator, expected
  05:50–06:10), then `VC015_HOLD=3600 ./verify.sh <scratch>/wt-p9a`, run scenarios one by one, fix scripts, release, final run.
- 04:45 — `compare.sh` dry-tested on fabricated results (`.015-p9-kind-scratch/selftest/fake.sh`; the fabricated
  directory `results-selftest` was deleted again): 295 checks ok on the expected values; 7 planted errors found.
  `pvc` now runs twice per configuration (in `on` the SubGroup-level replay of the unranked search is still there —
  `order_retry_test.go` says so above `TestAllocateOrderRetryWithResourceClaim` — so the claim may not bind in `on`).
- Waiting for the P7 cluster (9 Kind nodes at 04:34, at configuration `base-key`).
- 05:52 — (the entry "04:45" above was written at 04:39.) Fixed before any cluster run: `free` kept its state in a
  variable and was called in pipelines (`free … | tee`), which run in a subshell: now it reads the occupants from the
  cluster. `LC_ALL=C` in lib.sh and compare.sh (order of the records).
- IMPORTANT, read at 05:50 in `evidence/p9/progress.md` and `subagents/p9-review-dispositions.md`: the code review of P9a
  (at `21618f104`) led to fixes that the implementer is building into the P9a commits now (wip on the P9a branch:
  `c53746dfb`, `5c4fb8f61`, `28aad81a7`, `27416a6dd`); P9c (`fad4d3d03`, `a1648a7c6`, `023b775db`) will be rebased.
  For this verification that means: the summary line becomes "Retry of job in hyperNode with other orders of its
  subJobs ended" (same fields; V(3) only when a trial was made, else V(4)), the counter becomes
  `volcano_subjob_order_retry_candidates_total{end_reason}`, and `volcano_subjob_order_retry_trials_total` is new.
  lib.sh, toggle.sh and compare.sh now read both variants, so the same scripts run on `21618f104` and on the final commits.
- Decision for my own final run: when I am ready, read `evidence/p9/progress.md` again. If it names final tips of P9a
  and P9c whose gates passed, run on those (and say so); otherwise on `21618f104` alone, as the brief says.
- Still waiting for the P7 cluster (05:52: at configuration p8-off).
- 06:10 — the P7 cluster is gone (0 Kind nodes). Started `VC015_HOLD=6000 ./verify.sh <scratch>/wt-p9a` (async shell
  `hold`): cluster `vc-015-p9` + image `dev-015-p9` for developing the scripts; it deletes both when the hold ends,
  when `<scratch>/release` is created, or when the shell is stopped. Results of this phase go to `results-p9/` and are
  moved aside by the final run.
- 06:57 — development on the hold cluster (image of `21618f104`), every scenario at least once in `off`, `on`, `on-all`,
  a subset in `base`, `base-key`, and `toggle.sh`: the scripts work and what was observed is what `compare.sh` expects
  (dev compare: 188 ok; the 3 "deviations" were artifacts of running `on` in pieces). Script fixes made on the way:
  policy names quoted in the YAML (`y` is a boolean), K32 layout (`free 1=7 2=16 3=16`: with minResources a candidate
  needs that many *free* slots), whole-session windows for K5/K32/K33/K39, `placed-in-session` as a number, no cache
  metrics (they are per job and only with `--unschedulable-job-cache-debug-metrics`).
- 06:50 — `evidence/p9/progress.md`: P9a was rebuilt with the review fixes: tip `d942869d7`, gates all ok (06:22).
  P9c was rebuilt on it: tip `079edaa8e`, gates running (`evidence/p9/gates-p9c.log`). `21618f104` is no longer the tip.
  Scratch worktrees: `<scratch>/wt-p9a-d942869d7`, `<scratch>/wt-p9c-079edaa8e` (next to `wt-p9a` = `21618f104`).
- 06:56 — rebuilt `dev-015-p9` from `d942869d7`, loaded into the hold cluster; running `on` (all scenarios) on it to
  check that the scripts read the new summary line and counters. NEXT: P9c image on the hold cluster (`p9c-on`), then
  release the hold (`touch <scratch>/release`), then the final run:
  `./verify.sh <scratch>/wt-p9a-d942869d7 <scratch>/wt-p9c-079edaa8e` if the gates of P9c passed, else P9a only.
- 07:16 — hold released; the cluster, both dev images, the kubeconfig and the temporary directory are gone (checked).
  The development results were renamed `results-p9-dev-20261130-not-evidence/` (README.txt inside says what they are).
  On the hold cluster the scripts were also run once against the rebuilt P9a (`d942869d7`: new summary line and
  counters are read; counters equal the log) and against P9c (`079edaa8e`, `p9c-on`): `compare.sh` got the checks of
  the prechecks (K4 as the design has it, a candidate left out by a precheck has no retry) and the K33 cache note.
- 07:17 — `evidence/p9/progress.md` ("TIPS FOR THE COORDINATOR (06:53) — code final, both gated"): P9a `d942869d7`,
  P9c `079edaa8e`. FINAL RUN STARTED (async shell `final`), no script change after this point:
  `./verify.sh <scratch>/wt-p9a-d942869d7 <scratch>/wt-p9c-079edaa8e > <scratch>/final-run.log 2>&1`
  Expected to take about 85 minutes. If it has to be repeated: same command; results of this run are moved aside.
- NEXT after the run: read `results-p9/compare.txt` (last line `RESULT: …`), `results-p9/cleanup.txt`; write
  `subagents/p9-kind-report.md`; remove the scratch worktrees (`git -C <workspace>/volcano worktree remove <scratch>/wt-…`)
  and `<scratch>/selftest`.
- 08:27 — FIRST COMPLETE RUN finished (07:17–08:27, 69 min, P9a `d942869d7` + P9c `079edaa8e`): 443 checks ok,
  1 deviation, a script bug: `toggle.sh` `wait_for` used `scheduler_logs … | grep -Eq …` under `pipefail` (SIGPIPE of
  the writer makes the pipeline fail, so the line is never "seen"): step 2 recorded `read-after=timeouts`. The cluster
  and images were removed by the run. Its results will be moved aside by the next run as
  `results-p9-superseded-d942869d7-<time>/` (README.txt inside explains).
- 08:28 — script changes after that run: `wait_for` counts with `grep -c`; `verify.sh` `cluster_exists`; one `grep -q`
  in a pipe in compare.sh; NEW scenario `k33c` in run.sh (cache on, `free 3=2`, x any node, y and z pool a; the job asks
  for 3 slots and 2 are free: P9c leaves every candidate out, P9a tries again and ends at y; then the occupant of n1 is
  deleted) in the configurations off, on, p9c-on. compare.sh still has to get its checks (after a look at what it does).
- NEXT: `VC015_HOLD=3000 ./verify.sh <scratch>/wt-p9a-d942869d7 <scratch>/wt-p9c-079edaa8e` (async shell `hold2`), run
  `SCENARIOS="k33 k33c" SCENARIOS_KEEP=1 ./run.sh` for off, on (dev-015-p9), p9c-on (dev-015-p9-p9c), and toggle.sh;
  write the checks of k33c; `touch <scratch>/release`; then the second complete run (the one that counts).
- 08:46 — second hold session done and released (cluster, images, kubeconfig gone; its records are
  `results-p9-dev2-20261130-not-evidence/`). `k33c` works and shows what it is for: without the argument the job is
  cached and runs 83 s / 103 s after the occupant is deleted (the cache's time limit); with P9a it is tried again,
  never cached, runs 1–2 s after; with P9c no candidate is tried again (4 x `capacity_short`), the job is cached, and it
  runs 1–2 s after the deletion (woken by the release). compare.sh has the checks of k33c; it was also run again on the
  results of the first complete run (443 ok and the same one toggle deviation). toggle.sh with the corrected wait:
  read after 40 s, 62 s, 20 s.
- 08:47 — SECOND COMPLETE RUN STARTED (async shell `final2`), tips confirmed unchanged (`d942869d7`, `079edaa8e`):
  `./verify.sh <scratch>/wt-p9a-d942869d7 <scratch>/wt-p9c-079edaa8e 2>&1 | tee <scratch>/final-run-2.log`
  No script change after this point. About 75 minutes.
- 09:55 — SECOND COMPLETE RUN DONE (08:46:55–09:55:12, 68 min), exit status 0: `results-p9/compare.txt` ends with
  `RESULT: everything is as expected` (456 checks ok, 0 deviations). `results-p9/cleanup.txt`: no Kind cluster, no
  `dev-015-p9*` image, kubeconfig and temporary directory removed. This is the result that counts; no script was
  changed after 08:46.
- NEXT: write `subagents/p9-kind-report.md`; remove the scratch worktrees and `<scratch>/selftest`.
- 10:10 — DONE. `subagents/p9-kind-report.md` is written (its numbers and quotes were checked against `results-p9/`
  and the two trees after writing).
  Cleanup: the three scratch worktrees (`wt-p9a` 21618f104, `wt-p9a-d942869d7`, `wt-p9c-079edaa8e`) removed with
  `git worktree remove`, the scratch directory `<workspace>/.015-p9-kind-scratch/` removed; no Kind cluster, no
  `dev-015-p9*` image, no background process of mine. The console output of the two complete runs is kept next to the
  results: `results-p9-run-20261130T084655Z.console.log` (the run that counts) and
  `results-p9-superseded-d942869d7-20261130T082750Z.console.log`.
- For a rerun (coordinator): create new detached worktrees and run `./verify.sh <wt-p9a> [<wt-p9c>]` (about 70 min, one
  9-node cluster; `VC015_SCRATCH=<dir>` for the kubeconfig and temporary files). `results-p9/` of this run is then moved
  to `results-p9-superseded-<commit>-<time>/`. The checks of `on` hold P9a's numbers (K36: 4 retries); review them before
  running on a P9b build. Nothing is left to do for the P9a/P9c verification.

## Follow-up: P9b (phase A = writing only, started 10:46 UTC; phase B = runs, after the coordinator's "go")

- 10:46 — coordinator's follow-up: add P9b (`feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds`, currently
  `2c3ac7a5c`; all three tips will change once more after the second review pass) to the scripts. Phase A: no cluster,
  no docker build, no Go. The scripts as they were for the run that counts (08:46) are kept in
  `selftest/before-p9b/` (with SHA256SUMS): `results-p9/` was produced by exactly those.
- 11:30 — PHASE A WRITTEN AND STATICALLY CHECKED (no cluster, no docker, no Go was used):
  - `verify.sh <wt-p9a> [<wt-p9c> [<wt-p9b>]]`: third image `dev-015-p9-p9b` (built with
    `../common/build-scheduler-image.sh`, one image at a time, removed in the same trap), configurations `p9b-off`,
    `p9b-on`, `p9b-on-all`. New scenario lists are in the header of `verify.sh`.
  - `lib.sh`: pool `r5` (n1..n5); `extra_plugin` → `__EXTRA_PLUGINS__` line of `scheduler-conf.tmpl.yaml` (rendered
    conf without it is byte-identical to the one of the accepted run); `reader` pod (preferred pod anti-affinity whose
    selector reads a label key); `retry_log` prints the tie round (`s<n> round <i>`); `summary_values`, `limit_stats`,
    `trials_counter`; every instance records how often the retry logged that a plugin does not declare what it reads.
  - `run.sh`: new scenarios `kind1` (+ `reader`, only together with kind1), `kind1c`, `fallback`
    (`FALLBACK_PLUGIN`, default `usage`), `limit` (`LIMIT_ATTEMPTS`, default 6); records of placed jobs now end with
    `kinds=` and `max-steps=`; k4 and pvc run twice only where the argument is on, k5 once (`REPEATS`, `REPEATS_K5`).
  - `compare.sh`: arrays `others`, `prechecked`, `kinds_of_p9b`; P9b expectations of K36, K5, K32 and of the jobs
    whose SubGroups are all different kinds; sections kind1, reader, kind1c, fallback, limit
    (`LIMIT_KINDS_P9B`, default 1); the check that no scheduler pod of P9b reports an undeclared plugin except the one
    of `fallback`.
  - `selftest/selftest.sh` (about 10 min, `SELFTEST_CHANGES=0` for the quick part): bash -n; lib.sh functions with a
    stub kubectl (it found one bug: `reader 8` instead of `reader n8`); compare.sh on `results-p9` (460 ok, 0
    deviations: the 456 of the accepted run + 4 new checks that apply to it); compare.sh on fabricated P9b records
    (741 ok); 28 single changes of records, each reported. Output of the last run: `selftest/last-run.txt`;
    `selftest/compare-fabricated.example.txt` shows what the new sections print. `selftest/before-p9b/` holds the
    scripts of the accepted run.
- Expectations of P9b that differ from P9c, derived from `order_retry.go` (`promotedSubJobs.next/promote`) at
  `2c3ac7a5c` and the rows of `TestAllocateOrderRetry` — to be confirmed on the hold cluster in phase B:
  - k36: `zone-1:3:succeeded`, kinds=2, maxSteps=4, first = `b-narrow-3` / `b-narrow-2,b-narrow-3` /
    `b-narrow-1,b-narrow-0,b-narrow-2,b-narrow-3` (P9c: 4 retries, kinds=5).
  - k5: zone-1, region-1, cluster `1:promoted_subgroup_blocked_again`; rack-1 `0:capacity_short`; rack-2
    `1:front_subgroup_unplaced`; kinds=2, maxSteps=3 (P9c: 2 retries, `step_bound`, kinds=3).
  - k32: three candidates `1:promoted_subgroup_blocked_again`, kinds=3, maxSteps=12 (P9c: 8 retries, kinds=24).
  - kind1 (new; 6 SubGroups of one task, one rack short): P9c `5:step_bound` in zone-1, region-1, cluster, kinds=6;
    P9b `0:promoted_subgroup_blocked_again`, kinds=1, maxSteps=4, no trial counted.
  - k4, k34, k37, k38, k35, k23, k24, regress, pvc, redo, k33, k33c, k39, region: as P9c.
- OPEN POINTS FOR PHASE B (read before the first run):
  1. Read the final `subagents/p9b-implementer-report.md` §3 (is `usage` still undeclared? otherwise set
     `FALLBACK_PLUGIN`), the second-pass answers (F3: is a SubGroup whose pods differ still one kind with the other
     SubGroup of the same pods? if not: `LIMIT_KINDS_P9B=2` and say so in the report; F4: do `gang`/`priority` now
     count and declare? the check "no scheduler pod of P9b reports an undeclared plugin" tells).
  2. `limit` is a statistic by design: the tie round changes with every session, so P9b loses a session (or, with
     the cache, up to the cache's skip time), not the job. The checks are strict only on what cannot vary (no trial
     and no placement by another order with one kind; every job placed with two kinds).
  3. `kind1` messages are compared with `base` in every configuration, `p9b-on-all` included; if the ranked search
     reports another text there, compare within the same arguments instead.
  4. Time: estimated 95–100 min for the complete run with three worktrees (accepted run: 68 min with two). If the
     hold runs show more: `LIMIT_ATTEMPTS=5`, k4 once.
- NEXT (phase B, only after the coordinator's "go" with the three final commits, and only when
  `docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l` prints 0): three detached scratch worktrees under
  `<workspace>/.015-p9-kind-scratch/`; `VC015_HOLD=3000 ./verify.sh <p9a> <p9c> <p9b>` (async) and run the new
  scenarios with `SCENARIOS=... SCENARIOS_KEEP=1 ./run.sh <label> <tag> '<args>' '<plugin args>'`; fix; release;
  one complete run; append the P9b sections to `subagents/p9-kind-report.md`.
- 11:40 — the accepted results are copied to `results-p9-accepted-d942869d7-079edaa8e/` (+ `.console.log`,
  `.sha256`; README inside): `verify.sh` moves `results-p9/` to `results-p9-superseded-…` at its next start, also for
  a hold run, so the copy is the stable path to cite. `selftest.sh` takes its source from `results-p9`, else from the
  accepted copy (changed after the last complete selftest run of 11:15–11:25, `selftest/last-run.txt`; the quick part
  was run again after the change: as expected). The report has an addendum (phase A; P9b "Not done" list).
- PHASE A IS COMPLETE. Waiting for the coordinator's "go" with the three final commits. Nothing is running: no
  cluster, no image, no background process, no scratch directory of mine.

## Phase B (runs for P9b), started 15:02 UTC

- 15:02 — "go" from the coordinator with the final commits: P9a `188a426f9`, P9c `c3bef561a`, P9b `e39182339`.
  Host: 0 Kind nodes, load 2.7, 121 GB available. Detached scratch worktrees created:
  `<workspace>/.015-p9-kind-scratch/wt-p9a-188a426f9`, `wt-p9c-c3bef561a`, `wt-p9b-e39182339` (remove them with
  `git -C <workspace>/volcano worktree remove <path>` at the end, also after an interruption).
- Read first: `subagents/p9b-implementer-report.md` §13–§15, `subagents/p9-implementer-report.md` §15–§16.
  F3: the kind keeps the order of the pods → the two SubGroups of `limit` (3 slots, then 2) stay one kind
  (`LIMIT_KINDS_P9B=1`). F4: `gang` and `sla` declare nothing; `usage` is still not declared (`FALLBACK_PLUGIN=usage`).
  New in the user guide: a second mechanism of the known limit, "doubling skips the sizes in between" (T5).
- 15:03–15:39 — development on a held cluster (three images; cluster up in 3 min 18 s). Every new scenario and the
  P9b expectations of K36, K5, K32 were as derived in phase A, at the first run: `kind1` (P9b: `kinds=1 maxSteps=4`,
  no trial, 63 task attempts per session as `off`; P9c: `5:step_bound` ×3, 378), `reader` (6 kinds with the pod, 1
  after), `kind1c` (P9c never cached; P9b and `off` cached), `fallback` with `usage` (6 kinds; k36f 4 retries), `limit`
  (P9b: 4 of 6 jobs pending after 20 s, cached, no trial; P9c: 6 of 6 placed, 4 by the other order).
  Changes made during the session:
  - NEW scenario `skip` (the second mechanism of the known limit in the final user guide, "doubling skips the sizes
    in between"), deterministic: free 1=6 2=7 3=8; three SubGroups of 2 slots, then five of 3. Found with a model of
    `promotedSubJobs` (was in `<scratch>/sim/`; the layout is in the header of run.sh). P9a/P9c: Running after 3
    retries in zone-1. **P9b: not placed**, 7 retries in zone-1, region-1 and the cluster in every session
    (`step_bound`), orders exactly as the model said. With the extra plugin (`skipf` in `fallback`) P9b places it.
  - NEW scenario `kind1x`: the control of kind1 without the retry for `p9b-on-all`, because with the other
    arguments the PodGroup message names another pod than with the unmodified scheduler (kind1-w-5, not kind1-w-0);
    `compare.sh` compares kind1 with base only where the configuration has no other argument.
  - records of placed jobs end with `tried-first=` and `its-orders=` (the first candidate with a retry, its orders).
  - the dev records are `results-p9-dev3-20261130-not-evidence/`; the directory that the hold run moved aside
    (`results-p9-superseded-d942869d7-20261130T150310Z`) was the accepted run again, checked against
    `results-p9-accepted-d942869d7-079edaa8e.sha256` (472 files identical) and removed.
- 15:41 — hold released: no cluster, no dev image. `verify.sh` has `skip` and `kind1x` in its lists.
- NEXT: full `selftest/selftest.sh` (10 min, no cluster); then THE COMPLETE RUN (async shell `final3`):
  `./verify.sh <scratch>/wt-p9a-188a426f9 <scratch>/wt-p9c-c3bef561a <scratch>/wt-p9b-e39182339 2>&1 | tee <scratch>/final-run-3.log`
  (about 100 min); no script change after it starts; then the report and the cleanup (worktrees, scratch).
- 15:41–15:53 — full `selftest/selftest.sh`: everything as expected (`selftest/last-run.txt`: compare.sh on the
  accepted results 460 ok; on fabricated P9b records 779 ok; every single change reported).
- 15:53–15:55 — a first start of the complete run was stopped by me (SIGTERM to `verify.sh`, 2 minutes in, while the
  cluster was being created; its trap deleted the cluster and the image; nothing had run): the coordinator wants
  kind1 for P9a beside P9c and P9b in the cost table, and `on` did not have kind1. Added `kind1` to the list of `on`
  in `verify.sh` (and to `selftest/fabricate.sh`; quick selftest again: as expected, 786 ok on the fabricated records).
- 15:57 — **THE COMPLETE RUN STARTED** (async shell `final4`), commits checked (worktrees clean at `188a426f9`,
  `c3bef561a`, `e39182339`; the branches still point there):
  `./verify.sh <scratch>/wt-p9a-188a426f9 <scratch>/wt-p9c-c3bef561a <scratch>/wt-p9b-e39182339 2>&1 | tee <scratch>/final-run-4.log`
  **No script change after this point** (last changes: compare.sh 15:28, run.sh 15:28, verify.sh 15:56). About 100
  minutes. If the session is interrupted: look at `<scratch>/final-run-4.log`; if the run died, delete the cluster
  `vc-015-p9` (`PHASE=p9 VC015_KUBECONFIG_DIR=<scratch>/kube ../common/cluster.sh down`), the images
  `volcanosh/vc-scheduler:dev-015-p9*`, and start the same command again.
- 15:56:49–15:58:52 — that start FAILED IN THE CLUSTER SETUP, before any configuration: `helm install` of the chart
  ended with "failed pre-install: job volcano-admission-init failed: BackoffLimitExceeded" (kept as
  `results-p9-failed-start-20261130T155649Z/`, README inside). verify.sh cleaned up (no cluster, no image). The
  setup is `../common/cluster.sh`, which I do not change; the same setup worked at 15:03.
- 16:00 — **THE COMPLETE RUN STARTED AGAIN** (async shell `final5`), same command, log `<scratch>/final-run-5.log`.
  No script was changed since 15:56.
- 16:00–16:02 — the second start failed in the same way. Cause found by running `../common/cluster.sh up` by hand
  (16:02–16:06, cluster deleted again): the pod of the chart's hook logs `mktemp: : No space left on device`.
  **THE ROOT FILE SYSTEM OF THE HOST IS FULL**: `df -h /` 504G, 482G used, 0 available while my 9 nodes existed (they
  take about 10.5 GB of Docker volumes), 5.6 GB available without them (about 16:08). `~/.cache/go-build` (the Go build
  cache of the host, shared by every agent) is **348 GB**; the Docker build cache is 51.9 GB; `<workspace-parent>` 31 GB.
  A `go test` of another agent (`.015-p5-scratch`) is running and the free space fell by 300 MB in 45 s at about 16:08.
- **BLOCKED: the complete run cannot be made (and would not be valid) until the host has room** — a 9-node cluster
  needs about 20 GB free for the whole run, and free space must not run out during its 100 minutes. This is not
  mine to fix: the Go build cache belongs to the host. See the next entry for what I did and what is left to do.
- 16:08–16:14 — what I did about it (the times of these entries are corrected: I had written them ahead of the clock), all of it my own leftovers: deleted the cluster and image of the manual setup;
  removed the six Docker build cache layers of my own image builds by ID (`docker buildx prune --filter id=…`, 2.43 GB
  each: three of the superseded commits `21618f104`, `d942869d7`, `079edaa8e`, created 06:10, 06:55, 07:00, and three of
  the final commits, created 15:03–15:05; the next run builds the three images again, a few minutes); removed my
  scratch directory and the three worktrees. `df`: 5.4 GB → **19.3 GB available (97 % used)** at 16:14. I did NOT
  touch the Go build cache, the Docker build cache of other runs (37 GB left: nine layers of 2.43 GB created
  29 Nov 21:27 – 30 Nov 03:55 by earlier Kind verifications, and smaller ones), or anything of another agent.
- What the dev session saved before that is kept: `results-p9-dev3-20261130-not-evidence/` (records and
  `logs/`), `selftest/model/` (the model that found the layout of `skip`), `selftest/report-table.sh` (renders the
  scenario × configuration table of the report from a results directory).
- **STATE: phase B is NOT finished. Scripts are final and self-tested; no complete run exists for the final commits.**
  Nothing of mine is on the host: no cluster, no `dev-015-p9*` image, no worktree, no scratch, no process.
- TO CONTINUE (after the host has room — at least 40 GB free, and nothing that fills the disk during the run):
  1. `docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l` → 0; `df -h /`; `uptime`; `free -g`.
  2. `S=<workspace>/.015-p9-kind-scratch; mkdir -p $S; for c in p9a:188a426f9 p9c:c3bef561a p9b:e39182339; do git -C <workspace>/volcano worktree add --detach $S/wt-${c%:*}-${c#*:} ${c#*:}; done`
     (check first that the three branches still point at these commits).
  3. `cd kind/p9 && ./verify.sh $S/wt-p9a-188a426f9 $S/wt-p9c-c3bef561a $S/wt-p9b-e39182339 2>&1 | tee $S/final-run.log`
     (about 100 min; do not change a script after it starts; `results-p9/` does not exist now, so nothing is moved).
  4. `selftest/report-table.sh results-p9` for the table; write Part 2 of `subagents/p9-kind-report.md` (replace the
     phase A addendum); remove the worktrees and `$S`; check `results-p9/cleanup.txt`.
- **16:15 — FOR THE COORDINATOR: HOST DISK FULL (`/` 504G; 0 B free at 15:58–16:08, 19 GB free now after I removed my own Docker build layers). `~/.cache/go-build` is 348 GB and a `go test` of `.015-p5-scratch` keeps writing. The P9 complete run did not start (chart hook: "No space left on device") and is BLOCKED until about 40 GB are free; see the entries above for the state and how to continue.**
- 16:16 — coordinator: the disk is freed (`/` 36 % used, 309 GB free; Go build cache trimmed; `tools/disk-guard.sh`
  is called by `../common/build-scheduler-image.sh`); **go again** on the same commits. Host at 16:16: 0 Kind nodes,
  load 2.1, 120 GB memory available, 309 GB free on `/`; the three branches still point at `188a426f9`, `c3bef561a`,
  `e39182339`.
- 16:18 — `verify.sh`: the preflight also waits for 40 GB free on `/` (`VC015_MIN_FREE_GB`) and prints what is free;
  `cleanup.txt` records the root file system at the end. LAST SCRIPT CHANGE. Next: full selftest, then the run.
- 16:17–16:29 — full `selftest/selftest.sh` after the last script change: everything as expected
  (`selftest/last-run.txt`: 460 ok on the accepted results, 786 ok on the fabricated P9b records, 33 single changes
  each reported). Three detached worktrees created again under `<workspace>/.015-p9-kind-scratch/`.
- 16:30 — **THE COMPLETE RUN STARTED** (async shell `final6`):
  `./verify.sh <scratch>/wt-p9a-188a426f9 <scratch>/wt-p9c-c3bef561a <scratch>/wt-p9b-e39182339 2>&1 | tee <scratch>/final-run.log`
  **No script change after this point** (last: verify.sh 16:17). About 100 minutes. If the session is interrupted:
  look at `<scratch>/final-run.log`; if the run died, delete the cluster `vc-015-p9`
  (`PHASE=p9 VC015_KUBECONFIG_DIR=<scratch>/kube ../common/cluster.sh down`) and the images
  `volcanosh/vc-scheduler:dev-015-p9*`, remove the Docker build cache layers of these builds, and start again.
- 17:25 — the run is at `p9c-on` (base, base-key, off, on, on-all, toggle, p9c-off done; no configuration failed).
  A read-only preview of `compare.sh` on the partial results (output in scratch, nothing written to `results-p9/`)
  shows ONE DEVIATION THAT IS A SCRIPT ARTEFACT: "base-key differs from base: k4" — since phase B k4 runs twice
  where the allocate arguments have the retry and once where they have not; `base-key` has the argument (which the
  unmodified scheduler ignores), `base` has not, so one has two records and the other one. The selftest did not
  see it because its source results have two runs everywhere. The run goes on to its end to show whether anything
  else is wrong; then: k4 twice in every configuration again (run.sh), selftest, AND ANOTHER COMPLETE RUN
  (this one cannot count: its compare.txt will end with a deviation that is not behaviour).
- 17:45 — COORDINATOR'S DECISION on the entry of 17:25: **no second cluster run for the k4 artefact.** The run
  finishes as it is; its `compare.txt` is kept as `results-p9/compare-as-run.txt`; then ONLY `compare.sh` is fixed
  (k4 of `base` and `base-key`: the first record of each, said in the output line), the full selftest is rerun, and
  `compare.sh` is rerun on the untouched records → `results-p9/compare.txt`. The report gives the sha256 of the
  scripts as they were during the run and of `compare.sh` before and after. A second complete run only for a
  defect of `run.sh`/`lib.sh` that makes records wrong or missing, and only after telling the coordinator.
  sha256 during the run (taken 17:44, files unchanged since 16:17): verify.sh `64097ccc…f80bed`, run.sh
  `502cf0e0…73aca`, lib.sh `214c080c…17ecc`, toggle.sh `efb5fc88…684c9`, compare.sh `b1984bcf…a2beb`.
- 18:02 — **THE COMPLETE RUN IS DONE** (16:29:40–18:01:50, 92 min; every configuration ran, none failed; cleanup by the
  trap: no cluster, no `dev-015-p9*` image, kubeconfig and tmp removed; `/` 304 GB free at the end). Its compare.txt:
  785 checks ok, **1 deviation: "base-key differs from base: k4"**, the artefact of 17:25, and nothing else. Kept
  exactly as `results-p9/compare-as-run.txt`. The scripts are unchanged since they were hashed during the run
  (`results-p9/scripts-during-the-run.sha256`). Console: `results-p9-run-20261130T162940Z.console.log`.
- NEXT (coordinator's decision): fix ONLY `compare.sh` (+ `selftest/fabricate.sh`, `selftest/selftest.sh`), full
  selftest, `PHASE=p9 ./compare.sh > results-p9/compare.txt`; then Part 2 of the report, cleanup of the worktrees,
  the scratch and my Docker build cache layers.
- 18:03–18:16 — fixed ONLY `compare.sh` (sha256 `b1984bcf…a2beb` → `8bf04e9f…6bdeca`): in "Without the argument" k4
  of `base` and of each configuration is compared by the first record of each, and the line says how many each has.
  `selftest/fabricate.sh` now has one k4 and pvc record where the arguments have no retry and one k5 record
  everywhere, as run.sh records them, and `selftest/selftest.sh` has a change for it. Full selftest: everything as
  expected (34 changes reported; 786 ok on the fabricated records). `run.sh`, `lib.sh`, `verify.sh`, `toggle.sh`
  are byte-identical to what they were during the run.
- 18:17 — `PHASE=p9 ./compare.sh > results-p9/compare.txt` on the untouched records (the other 718 files of
  `results-p9/` checked by sha256 before and after): **786 checks ok, 0 deviations,
  `RESULT: everything is as expected`**. `diff compare-as-run.txt compare.txt`: the four k4 lines of that section
  and the RESULT line.
- 18:20 — removed the Docker build cache entries of my own builds by ID: 15 of the builds of 15:03–15:06 (which the
  run of 16:29 reused: its three images were assembled from this cache, built from the same commits) and 15 of the
  builds of 06:10–07:01. None created by my builds is left; 36.6 GB of earlier runs remain, not mine.
- NEXT: Part 2 of `subagents/p9-kind-report.md`; remove the worktrees and the scratch directory; final reply.
- 18:20–18:32 — **Part 2 of `subagents/p9-kind-report.md` is written** (the phase A addendum and the interim note of
  16:15 are replaced by it; Part 1 keeps its text, its result paths now name
  `results-p9-accepted-d942869d7-079edaa8e/`; a note at the top says what the two parts are). Every number of Part 2
  was read from `results-p9/` (`selftest/report-facts.sh results-p9`, `selftest/report-table.sh results-p9`,
  `compare.txt`). Checked while writing: P9a/P9c at the final commits against the accepted run, field by field (same
  candidates, retries, orders, ends; nodes differ only where they are equal for the job: K36, K23 of p9c-on, K24, K39);
  the binaries of the run are those compiled in the dev session of 15:03–15:06 from the same commits (Docker cache;
  same sha256, said in the report); the bisection variant of the implementer's report would, by its patch, not place
  `skip` (said as a reading, not a run).
- 18:30 — `compare.sh` as it was during the run is rebuilt by undoing the one edit: sha256 `b1984bcf…a2beb` as hashed
  during the run; kept as `selftest/compare.sh.as-during-the-run-20261130T162940Z`. Copied to `kind/p9/` for one run
  on the records, it wrote `compare-as-run.txt` again byte for byte (copy removed; records unchanged).
  `selftest/fix-compare-after-the-run.pl` is the edit; `selftest/report-facts.sh` the helper for the numbers;
  `results-p9.records-before-the-compare-rerun.sha256` the hashes of the 718 records taken at 18:14 (verified again).
- 18:31 — cleanup: the three detached worktrees removed (`git worktree remove`, `prune`; all three clean, at
  `188a426f9`, `c3bef561a`, `e39182339`); `<workspace>/.015-p9-kind-scratch/` removed; two tool-output files of my
  own calls removed from `/tmp`. Host: no Kind cluster, 0 Kind containers, no `dev-015-p9*` image, no process of
  mine, base images and `busybox:1.36` intact, `/` 306 GB free (37 %), Docker build cache 35.95 GB (none of my
  builds).
- **STATE: DONE.** Evidence of the final commits: `results-p9/` (`compare.txt`: 786 ok, 0 deviations, after the
  correction of `compare.sh` only; `compare-as-run.txt`: 785 ok, 1 deviation that is the artefact). Evidence of
  `d942869d7`/`079edaa8e`: `results-p9-accepted-d942869d7-079edaa8e/`. Report: `subagents/p9-kind-report.md`
  (Part 1, Part 2). Scripts unchanged since the run except `compare.sh` (sha256 in the report). Nothing is running
  and nothing is left to do for this brief. A rerun needs new worktrees (report, "How to repeat").
