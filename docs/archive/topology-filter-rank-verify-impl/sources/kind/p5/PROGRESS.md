# P5 Kind verification — running notes of the Kind verifier

For whoever continues after an interruption. Newest entries last. Times are UTC (`date -u`).
What the development runs show is **not evidence**; evidence is only what one complete run of `verify.sh` on the
final commit writes to `results-p5/` (phase C).

## Rules that bind this work (restated)

- Never touch the worktree `<workspace>/volcano-015-p5` (the implementer works there), nor
  `.015-p5-scratch/` and `.015-p9-kind-scratch/` at the root of the workspace (other agents').
- Do not edit `kind/common/`, `kind/p4/`, `kind/p6/`, `kind/p7/`, `kind/p9/`; everything of P5 lives in `kind/p5/`.
- One Kind cluster of mine at a time, named `vc-015-p5`, at most 9 nodes; it is created only when
  `docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l` prints 0, and deleted by the run that created it.
- Images only through `kind/common/build-scheduler-image.sh` (tags `dev-015-p5`, `dev-015-p5-before`), one at a time.
- Base images `volcanosh/vc-{scheduler,controller-manager,webhook-manager}:2006640ed881e632119eedb9d3fac82819402301`
  and `busybox:1.36` must stay.
- Nothing under `/tmp`: scratch is `<workspace>/.015-p5-kind-scratch/` (`VC015_SCRATCH`).
  The detached worktrees to build from are there too. Remove them at the end with
  `git -C <workspace>/volcano worktree remove <path>` (never `git worktree prune`).
- Before any heavy step: load average below 27, at least 15 % of the memory available, at least 40 GB free on `/`.
- No Go tests, benchmarks or linters. No `git push`. No commits in the volcano repository.

## After an interruption, first

1. `kind get clusters` — delete `vc-015-p5` if it is there
   (`PHASE=p5 VC015_KUBECONFIG_DIR=<scratch>/kube ../common/cluster.sh down`).
2. `docker images | grep dev-015-p5` — `docker rmi` what is left.
3. `ps -ef | grep -E 'kubectl.*(logs -f|--watch)|kind/p5/(verify|run|toggle)\.sh'` — stop leftovers of this
   verification only.
4. `git -C <workspace>/volcano worktree list | grep 015-p5-kind-scratch`.

## Log

- 18:20 — started (phase A/B). Host: load 1.0, 121 GB available, 307 GB free on `/`, 0 Kind nodes. Read: AGENTS.md,
  `subagents/p5-brief.md`, `p5-implementer-report.md`, `p5-code-review.md` (M1, S1), `p5-regression-review.md`
  (§2.1 cases, §3 R1/R2/W1, §5.3 K1–K15), `p5-review-dispositions.md`, `kind/common/*`, `kind/p9/*`.
- 18:27 — detached scratch worktrees: `<scratch>/wt-p5-9b972fccd` (`9b972fccd`, tag `review/015-p5`) and
  `<scratch>/wt-before-e39182339` (`e39182339`). The P5 branch is at `2e8b7b8a7` (wip) — not final.
- NEXT: read the P5 code and user guide at `9b972fccd` for the texts; read `kind/p4`, `kind/p7` (finalizers,
  cache gate); write `kind-config.yaml`, `scheduler-conf.tmpl.yaml`, `lib.sh`, `run.sh`, `toggle.sh`, `compare.sh`,
  `verify.sh`, `selftest/`; `bash -n`; hold cluster; scenario by scenario.
- 18:40 — written and `bash -n` clean: `kind-config.yaml`, `scheduler-conf.tmpl.yaml`, `expect.env`, `lib.sh`, `run.sh`,
  `verify.sh` (`toggle.sh`, `compare.sh` are placeholders). Design decisions of the scripts:
  - 8 slots per worker (the cases of the regression review have 8-CPU nodes); topologies `quad` (4 racks of 2 nodes,
    2 zones, 1 region) and `two` (2 racks of 2 nodes in one zone, n5..n8 in no HyperNode).
  - Scenario `pending`: seven unschedulable jobs pending *together* in one layout (c01, c00, cfit, csg, c10, k13, cvj);
    none waits, so none changes what another sees. K2/K3/K4/K5/K9/K10/K12/K13 + SubGroups + vcjob event are read there.
  - Scenario `wait`: c07a, c07b, c14 (K15) with terminating pods = finalizer + container that ignores SIGTERM +
    grace period 3600 (a finalizer alone would let the kubelet end the pod: phase Failed/Succeeded is not "Releasing").
  - Scenarios `elastic` (K6), `placed` (regression), `region` (c03), `queue` (c04, nodegroup plugin), `preempt` (K11:
    `gangpreempt` with a job hard in a rack; `preempt` with a SubGroup job without network topology, because the
    `preempt` action skips jobs with network topology).
  - Configurations and twins: see the header of `verify.sh`. `expect.env` holds the parameters for the final tip
    (`SEARCH_TIER_ORDER`, `SEARCH_WITH_PIPELINED`, `SEARCH_OF_READY_JOB`).
  - `verify.sh` removes the Docker build-cache records its two builds added (IDs that are new after each build).
- 18:41 — host: 0 Kind nodes, load 2.7, 119 GB available, 305 GB free. Started
  `VC015_HOLD=9000 ./verify.sh <scratch>/wt-p5-9b972fccd <scratch>/wt-before-e39182339` (async shell `hold`, console in
  `<scratch>/hold-1.log`): cluster `vc-015-p5` + images `dev-015-p5`, `dev-015-p5-before` for developing the scripts.
  It deletes them when the hold ends, when `<scratch>/release` is created, or when the shell is stopped.
  To use the cluster: `export PHASE=p5 VC015_KUBECONFIG_DIR=<scratch>/kube TMPDIR=<scratch>/tmp KUBECONFIG=<scratch>/kube/vc-015-p5.kubeconfig`.
- NEXT: write `toggle.sh` and `compare.sh` while the cluster comes up; then scenario by scenario with
  `SCENARIOS=... SCENARIOS_KEEP=1 ./run.sh <label> <tag> '<args>' '<plugin args>'`.
- 19:00 — the hold cluster came up at 18:43 (builds were cache hits: 3 min). `toggle.sh` and `compare.sh` are written
  (`bash -n` clean; compare.sh not yet run on results). Development runs on the hold cluster, `on-fit`
  (`dev-015-p5` = `9b972fccd`, tie+rank+fit+record), every scenario of run.sh once — **not evidence**:
  - `pending`: every predicted summary appears: c01 `no placement found, rack: 2 failed verification, 2 skipped by
    resources`; c00 `no placement exists, rack: 4 skipped by resources`; cfit (fit) the same as c00; csg `… rack: 2
    failed verification, 2 skipped by resources; zone: 1 failed verification, 1 skipped by resources`; cnt adds
    `; region: 1 failed verification; tier-4: 1 failed verification`; c10 `no placement exists, no hyperNode is
    available`; cvj `no placement found, rack: 2 failed verification` and the Job's `PodGroupPending` event carries it;
    k13 900 bytes (now lengthened with a long SubGroup policy name to pass 1 kB — to be re-run).
    Tier names on Kind are the `tierName`s (`rack`, `zone`, `region`), the cluster as a whole is `tier-4`.
    K3: 0 PodGroup and 0 pod writes in 21 sessions for all eight jobs. K4: c01 PodGroup +1, pods 0 (csg, cnt +1 too:
    their summary changes; cvj +1 PodGroup and +2 pods: its `HyperNode:` part changes, with or without the argument).
    K12: 0/0 after the restart.
  - `placed`: one `Selected hyperNode for job` for rhard, rsoft, rnone, rplain, rsoftp; none for rgang.
  - `region` c03 (fit): `no placement exists, rack: 2 skipped by resources; zone: 1 skipped by resources`.
  - `wait`: c07a waits, no summary; c07b `no placement exists, rack: 2 skipped by resources`.
    **K15 / c14 reproduced**: c14a waits in rack `101101001101001000011` (21 sessions), c14b's summary
    `BABBABAABBABAABAAAABB` (A = 1 failed + 1 skipped, B = 2 failed), its PodGroup written 13 times in 21 sessions
    (20 since creation), its pods 0 times.
  - `elastic` c06: one event `pod group is ready, 1 Pending, 2 Binding … Search: no placement exists, rack: 1 skipped
    by resources`, count 1, no Unschedulable condition.
  - `queue` c04 (no queue filter): `no placement found, rack: 2 failed verification, 2 skipped by resources`.
  Script bugs fixed on the way: `job_events` failed under `set -e` when no Volcano Job exists; the conf template
  named its placeholders in a comment (the multi-line nodegroup replacement broke the YAML); kubelet events of
  running pods are left out of the events that are compared (they name nodes).
- 19:01 — running `before`, `on-fit`, `off` complete (async shell `dev2`, driver `<scratch>/devall.sh <label>...`,
  which runs the `run` lines of verify.sh on the hold cluster). NEXT: `compare.sh` on these; then `before-rank`/`on`,
  `before-all`/`on-all`, `on-random`, the cache pair, `alone`, `base`, `base-key`, the v3 pair, `preempt*`, `toggle`.
- 19:35 — development runs so far (hold cluster, `9b972fccd` / `e39182339`; **not evidence**):
  - `before`, `off`, `on-fit` complete (about 8 min each); `compare.sh` on them: 0 deviations after two script fixes
    (duplicate event lines after the part is stripped; the PodGroup of the Volcano Job may have one more event/write
    from the time before its pods existed). With `Search:` removed every condition and event of `on-fit` is that of
    `before`, byte for byte; `off` = `before` also in metric families, kinds of log lines of the allocate action and
    log volume (568.7 against 567.6 lines per session). K15: `before`/`off` 0 writes of c14b's PodGroup in 21
    sessions, `on-fit` 13.
  - **K11 with the real actions** (`preempt` configuration, `9b972fccd`): both variants produce the defect M1.
    `gangpreempt` (k11g, hard in a rack): the first condition of the PodGroup reads `… 2 Pipelined, 2 minAvailable.
    HyperNode: …; subJob default/k11g: …; Search: no placement exists, rack: 4 skipped by resources`, and one
    `Unschedulable` event has that text; `preempt` (k11p, SubGroups, no network topology, minResources): `… 2
    Pipelined … Search: no placement exists, no hyperNode is available`. The job is preempted for in its first
    session, so no message with `Search:` and without Pipelined exists; the scheduler log has the summary line of
    that session (`No hyperNode found for job … search="no placement exists, …"`). The later sessions (the job waits
    for the victims, 12 s) report `2 Pipelined` without `Search:`. Both jobs run on rack-0 afterwards.
  - `toggle`: the scheduler read the ConfigMap after 30 s / 64 s / 55 s / 52 s; each switch rewrote the two pending
    PodGroups once and no pod; the running PodGroup `tsch` kept `Unschedulable=True … Search: …`; with `"maybe"` the
    scheduler logs `Could not parse argument: maybe for key hyperNodeDecisionRecordEnable to bool` in every session
    and the argument is off; rollback to `e39182339` and to the unmodified image: no warning/error naming the key
    (one info line: the scheduler prints its configuration at its start), the pending PodGroups rewritten once
    (e39182339) and not at all (unmodified: same text for these two jobs).
  Script changes after these: `toggle.sh` counts warnings from the moment the change was read; cache max-skip 5m
  (the default) so that no record expires within a scenario; K11 record has `log-summaries`.
- 19:36 — running the remaining configurations (async shell `dev3`, about 75 min):
  `devall.sh base base-key before-rank on before-all on-all on-random before-cache on-cache alone before-v3 on-v3
  preempt-before preempt toggle`. NEXT: `compare.sh` on all; fix; `selftest/` (model = these results); release the
  hold; one complete `verify.sh` run as a rehearsal (timing); reply to the coordinator.

## Checklist for phase C (after the coordinator's "go" with the final commit) — do these BEFORE the run starts

1. Host: 0 Kind nodes, load, memory, >= 40 GB free. Create a detached scratch worktree of the final commit:
   `git -C <workspace>/volcano worktree add --detach <scratch>/wt-p5-<short sha> <sha>` (and keep
   `<scratch>/wt-before-e39182339`; check that `e39182339` is still the commit before P5: `git merge-base`).
2. Set `expect.env` from the final user guide / `scheduling-reason.md` / implementer report:
   `SEARCH_TIER_ORDER=widest-first` (S4), `SEARCH_WITH_PIPELINED=no` (M1), `SEARCH_OF_READY_JOB` (K6: does a ready job
   with pods left still report the summary of its second search in its one event? The rule of M1 is "no part for a
   job with Pipelined or Allocated tasks"; on Kind the two placed pods are `Binding` in that message).
3. Grep the final tree for the texts the scripts read (lib.sh, top): `"Selected hyperNode for job"`,
   `"No hyperNode found for job"`, `"Verdicts of the candidate hyperNodes of job"` / `… of subJob`,
   `Decision record of … is inconsistent`, `Argument %s of action %s is ignored`, `Search options of the allocate
   action changed` with the key `hyperNodeDecisionRecord`, the metric names `volcano_hypernode_search_*` and the label
   values. If one changed: adapt `lib.sh` / `compare.sh` (families_of_the_record), rerun `selftest/selftest.sh`.
4. Read what the final report says about: the summary of a job that waits (c07a), the elastic job (c06), the
   message of the job behind a waiting job (c14, documented R1), anything about `-v=3` lines.
5. `selftest/selftest.sh` (quick part at least) must pass after any edit; then `./verify.sh <wt-p5> <wt-before>` in an
   async shell, console to `<scratch>/final-run.log`; NO script change after it starts. If a comparison rule is wrong:
   fix only `compare.sh`, rerun the selftest and `compare.sh` on the untouched results, keep the first output as
   `results-p5/compare-as-run.txt`, say so in the report.
6. Report: `subagents/p5-kind-report.md` (English, style of `p9-kind-report.md`). Then remove the scratch worktrees
   (`git worktree remove`), the scratch directory, and check `kind get clusters`, `docker images | grep dev-015-p5`.

## Log (continued)

- 19:45 — stopped `dev3` after `base`, `base-key` (complete) and part of `before-rank`: the remaining configurations
  use the code paths that already ran, so they are tried in a complete rehearsal instead. Observed in `base` /
  `base-key` (unmodified scheduler): the pods of `cfit` are written in every session (22 and 20 pod writes in 21
  sessions): without rank-verify the racks that have the resources are tried in a changing order and the pods report
  the reason of the last one. `compare.sh` reports that as a note and leaves the pods of cfit out of the comparisons
  of `base`, `base-key`, `alone`.
- 19:46 — hold released; `results-p5/cleanup.txt` of the hold: cluster deleted, both dev images removed, the 12
  build-cache records the two builds added removed (0 left), kubeconfig and tmp removed, 0 Kind nodes. (The build
  cache of the host went from 260 records before my builds to 257 after the cleanup: 3 records, 60 MB, that were not
  in my list are gone as well — pruned as parents of mine or by BuildKit's own collection; not images.)
  The development records are `results-p5-dev1-20261130-not-evidence/` (README inside).
- 19:46 — REHEARSAL STARTED (async shell `rehearsal`, console `<scratch>/rehearsal-1.log`): the complete
  `./verify.sh <scratch>/wt-p5-9b972fccd <scratch>/wt-before-e39182339`, to see that one command works end to end and
  how long it takes. Its results are development records too (`9b972fccd` is not the final tip). Expected ~105 min.
  If the session is restarted: `kind get clusters`; if `vc-015-p5` is there and no `verify.sh` runs, delete it
  (see "After an interruption").
- NEXT: when it ends: read `results-p5/compare.txt`; fix `compare.sh` rules for the configurations that had not run
  before (on, on-all, on-random, cache pair, alone, v3 pair, preempt-before); copy the results to `selftest/model`;
  run `selftest/selftest.sh`; rename the results `results-p5-rehearsal-9b972fccd-not-evidence`; reply to the
  coordinator and wait for "go".
- 20:33 — **"go" for phase C from the coordinator** (while the rehearsal runs; it is not to be interrupted): final P5
  commit **`8f3f6bd99`** (five commits on `e39182339`: `4bf098494`, `99b81afd9`, `6c1936eb9`, `2a096fa62`,
  `8f3f6bd99`; gated). No reply-and-wait after the rehearsal: go straight to phase C. Stated changes: M1 (no
  `Search:` for a job with Pipelined or Allocated tasks), S4 (tiers of `Search:` widest first), V(4) table capped at
  256 candidates, the metric series of a unit all appear at its first search (unused results at 0), R1/S1 (K15) and
  W1 (K4) documented (implementer pinned 11–13 PodGroup writes against 1; the cache gate removes it only for jobs the
  cache holds). Do not start a second complete run without telling the coordinator first.
- NEXT: (rehearsal still running, at `on`) read `git diff review/015-p5 8f3f6bd99`, implementer report §12 and §3,
  the three documents at `8f3f6bd99`; then the checklist for phase C above.
- 20:45 — read for phase C (rehearsal still running; no script it executes was touched): `git diff review/015-p5
  8f3f6bd99` (production code: `decision_record.go`, `api/job_info.go` `reportedSearchSummary`, `cache/cache.go`,
  `metrics/hypernode_search.go`; `allocate.go` and `conf` unchanged), implementer report §3, §7, §12, the user guide,
  `scheduling-reason.md`, `metrics.md` at `8f3f6bd99`. Result:
  - every text the scripts read is unchanged (`Selected hyperNode for job`, `No hyperNode found for job`, `Verdicts
    of the candidate hyperNodes of job|subJob`, `Decision record of … is inconsistent`, the warning, the options line,
    the five metric names): **no change of lib.sh / run.sh / toggle.sh needed**.
  - parameters for `expect.env` (set after the rehearsal's compare has run): `SEARCH_TIER_ORDER=widest-first`,
    `SEARCH_WITH_PIPELINED=no`, `SEARCH_OF_READY_JOB=yes` (guide: the event of a ready job carries the summary of the
    second search "unless a pod of the job waits on a node"; in c06 the placed pods are Binding).
  - metrics: all series of a unit appear at its first search → `decisions` has entries with 0, the five families are
    there from the first search; compare.sh's rules (union of families, differences of counters) hold for both.
  - K15 with the cache: the implementer found the cache holds the job behind in c14 (2 → 2) but not every job;
    compare.sh now judges the cache configuration by whether the cache left c14b out in every session observed
    (then 0 writes expected), else by the neighbourhood rule, and prints how many sessions the cache left it out.
- 20:47 — fresh detached worktrees: `<scratch>/wt-p5-8f3f6bd99` (`8f3f6bd99`, 5 commits on `e39182339`, clean) and
  `<scratch>/wt-before-e39182339-final` (`e39182339`). The two of the rehearsal stay until it ends.
- Observation in the rehearsal so far (`before-rank` and `on`, rank without the fit bound; also `base`): the pods of
  `cfit` are written in every session of an unchanged cluster (20–26 pod writes in 21 sessions), with and without the
  argument: the job is tried in the racks that have the resources in all, two of its three pods get a node in the
  trial, and the node a pod "can possibly be assigned to" changes with the tie round. Pre-existing, not P5;
  `compare.sh` reports it as a note and leaves the pods of cfit out of the comparisons where the fit bound is off.
- 20:47 — **HOLD from the coordinator: do NOT start the complete run on `8f3f6bd99`.** The second pass of the code
  review found one more should-fix; the P5 commit will change once more (expected in about an hour):
  (a) with `backfill` in the actions a pod without resource requests is given a node in every session and stays
  `Allocated`, which makes the M1 rule hide `Search:` for the whole job; the rule will count only Pipelined/Allocated
  tasks that have resource requests; (b) with more than 8 tiers the cut will keep the narrowest tiers.
  To do: finish the rehearsal (verify.sh deletes its cluster and images itself), record what it showed, then
  **reply and wait** for the "go" with the new final commit. Static work only once the cluster is gone:
  (1) add a scenario for (a): actions `enqueue, allocate, backfill`, a job with hard topology that stays pending and
  has one extra pod without resource requests (a launcher) besides its workers — with the fix the PodGroup condition
  must carry `Search:` although `backfill` gives the request-less pod a node; at `8f3f6bd99` it would not;
  (2) keep the note about `cfit` (pods rewritten every session by the tie round, with and without the argument) for
  the report, under observations: pre-existing behaviour.
  Phase C (`expect.env`, final run) is suspended until the new "go". The worktrees `<scratch>/wt-p5-8f3f6bd99` and
  `<scratch>/wt-before-e39182339-final` exist (created at 20:47); the first will be replaced by one of the new commit.
- 21:25 — **REHEARSAL DONE** (19:46:25–21:25:10 UTC, **99 minutes**, `9b972fccd` against `e39182339` and the unmodified
  scheduler; every configuration ran, none failed). The run's own `compare.txt`: 760 ok, 4 deviations, all four wrong
  rules of `compare.sh`: (1) `alone` against `base` in metric families — the P5 image exports
  `volcano_subjob_order_retry_trials_total` (P9) with or without arguments, the unmodified one does not; (2)(4) the
  node of rack-0 the preemptors of K11 land on is a tie (n1 or n2); (3) one victim can be enough for `k11p` (a victim
  holds a whole node, which has room for both pods). Corrected rules on the untouched results: **767 ok, 0
  deviations** (expectations of `9b972fccd`). Cleanup of the run: cluster deleted, both dev images removed, kubeconfig
  and tmp removed, 0 Kind nodes; 2 of the 12 build-cache records of its builds were left (`[builder 6/7] ADD .
  volcano`, 59 MB each: a record that others depend on is pruned only after them) — pruned by hand, and `verify.sh`
  now goes through its list three times.
  The results are `results-p5-rehearsal-9b972fccd-not-evidence/` (+ `.console.log`; README inside); a copy is
  `selftest/model/`.
- What the rehearsal showed at `9b972fccd` (development records, not evidence):
  - **K11** (`preempt`, real actions): the defect M1 with both actions. `gangpreempt` (k11g): the first condition of
    the PodGroup is `2/2 tasks in gang unschedulable: pod group is not ready, 2 Pipelined, 2 minAvailable. HyperNode:
    …; subJob default/k11g: …; Search: no placement exists, rack: 4 skipped by resources`, and one `Unschedulable`
    event has the text; `preempt` (k11p): `… 2 Pipelined … Search: no placement exists, no hyperNode is available`.
    2 of the 6 distinct messages of each PodGroup (2 conditions, 4 events) count Pipelined tasks and hold `Search:`;
    the later sessions (the job waits for the victims) report `2 Pipelined` without it. `preempt-before`: no
    `Search:` anywhere. Both preemptors run in rack-0 after 14–15 s.
  - **K15** (c14), PodGroup writes of the job behind (c14b) in 21 sessions of an unchanged cluster, without → with
    the argument: tie+rank+fit 0 → 13, tie+rank 0 → 13, all arguments 0 → 13 (c14a changed rack 12 times, the same
    sequence `101101001101001000011` in every configuration with the tie-break; summaries `BABBABAABBABAABAAAABB`),
    rank with ties at random 0 → 15 (14 changes), with the cache 0 → 0 (the cache left c14b out in all 21 sessions;
    2 → 2 writes since the creation). Since the creation: 1 → 20/21 (tie-break), 1 → 24 (random). Pods of c14b: 0
    writes in the sessions observed everywhere. c14a (the job that waits): pods written 13 times with and without.
  - K3: 0 PodGroup and 0 pod writes in 21 sessions for the eight pending jobs in every configuration with the fit
    bound, with and without the argument; without the fit bound the pods of `cfit` are written 20–26 times with and
    without the argument (pre-existing; observation for the report). K4: c01 +1 PodGroup write, 0 pod writes with
    the argument, 0/0 without. K12: same writes after the restart with and without (0/0 without the cache).
  - Texts: every expected summary (table in `compare.txt`), also c03 in `on` / `on-fit` / `on-all` and c04 in
    `on-fit` / `on-all` as the cases of the regression review; with `Search:` removed every condition and event
    equals the scheduler before P5 with the same arguments; no pod condition or pod event holds the part.
  - K13: the message of k13 is 1045 bytes and the event holds all of it. K6: one event, count 1, with the summary.
  - Toggle: ConfigMap read after 18 s / 75 s / 74 s / 58 s; each switch rewrites the two pending PodGroups once and
    no pod; rollback to `e39182339`: rewritten once; to the unmodified image: not rewritten (same text).
  - Cache: c01, cfit, csg, cnt, cvj, c14b are held by the cache (short text, no summary, 2 PodGroup writes since
    the creation with and without); c00, c10, k13 are not held and keep their summary.
- 21:40 — static work after the rehearsal (no cluster):
  - `compare.sh`: the four rules above corrected; `alone` is compared with `base` in what it lacks and with `before`
    in what it has more.
  - **Scenario `launcher`** (the coordinator's request, second pass of the code review): job `cbf` = the workers of
    c01 (2 pods × 4, pool p, hard in a rack) + one pod without resource requests that selects pool l (= n5), all three
    needed; layout of `pending` after K4. `run.sh` records whether the message of the PodGroup counts an Allocated
    task, how often `backfill` logged `Binding Task <default/cbf-l-0> to node`, the summary in the condition and in
    the scheduler log, writes. It runs in `before`, `off`, `on-fit`, `before-rank`, `on`, `before-all`, `on-all`,
    `on-random`, last of the scenarios with the usual actions, and inside a guard (`launcher_scenario || …`): **it
    has never run on a cluster**, so a failing command must not take the rest of a configuration with it.
    `lib.sh`: a pod of 0 slots has no resource requests. New expectation `SEARCH_WITH_REQUESTLESS_ALLOCATED` in
    `expect.env` (yes at `9b972fccd` and after the fix, no at `8f3f6bd99`). Expected summary of cbf:
    `no placement found, rack: 3 failed verification, 1 skipped by resources`.
  - `selftest/`: model = the rehearsal; `fabricate-launcher.sh` adds launcher records by hand; `final-tip.sh`
    rewrites a copy as the final tip is expected to report; `expect-9b972fccd.env`, `expect-8f3f6bd99.env`,
    `expect-final.env`. Quick part: all as expected (model 767 ok; with launcher records 834 ok; rewritten for the
    final tip 834 ok; wrong expectations give deviations). Full run with the planted changes: see below.
- 21:43 — **"go" for phase C: final P5 commit `a3f12ac8e`** (five commits on `e39182339`: `7f3143871`, `ef59ccab1`,
  `13876c40b`, `37972af8d`, `a3f12ac8e`; gated; `review/015-p5-2` tags the previous `8f3f6bd99`). Against
  `8f3f6bd99`: S7 — `Search:` is held back only for a job that has a Pipelined or Allocated task **with resource
  requests** (the launcher scenario must show `… 1 Allocated, 2 Pending …; Search: …`; K11 must show none for the job
  the preempting action pipelines); N11 — with more than 8 tiers the 8 narrowest are listed (widest first) and the
  others counted in front (`no placement found, 3 wider tiers not listed; tier-8: …`); nothing else a cluster shows.
  Plan: read the diff / report §12.4 / guide; fresh worktrees; `expect.env`; full self-test after the last script
  change; ONE complete `verify.sh <wt-a3f12ac8e> <wt-e39182339>`; report; cleanup. Tell the coordinator before any
  second complete run. (No rehearsal was made at `8f3f6bd99`: the hold came before it.)
- 21:56 — full self-test after the static work: 122 ok, 1 failure, a pattern of the self-test itself (the change
  "toggle: the PodGroup that runs loses its condition" was reported; its pattern named the old wording) — corrected.
  76 planted changes, each reported. Read for `a3f12ac8e`: `git diff review/015-p5-2 a3f12ac8e` (`api/job_info.go`
  `reportedSearchSummary` counts only Pipelined/Allocated tasks with `HasSchedulingResourceRequests()`;
  `decision_record.go` the cut; `cache.go` N12), report §12.4, the guide and `scheduling-reason.md`. Every text the
  scripts read is unchanged. `expect.env` set for `a3f12ac8e`: `SEARCH_TIER_ORDER=widest-first`,
  `SEARCH_WITH_PIPELINED=no`, `SEARCH_OF_READY_JOB=yes`, `SEARCH_WITH_REQUESTLESS_ALLOCATED=yes` (= 
  `selftest/expect-final.env`). `compare.sh`: the form of a summary accepts `<n> wider tiers not listed; ` in front
  (N11; no scenario has more than 5 tiers). Fresh worktrees: `<scratch>/wt-p5-a3f12ac8e`, `<scratch>/wt-before-e39182339`.
- 21:57 — the scenario `launcher` has never run on a cluster, and K11 has not run on a tip with M1 fixed. Before the
  one complete run: a SHORT HOLD (not a complete run; development, not evidence) on `a3f12ac8e` / `e39182339`:
  `VC015_HOLD=1800 ./verify.sh <scratch>/wt-p5-a3f12ac8e <scratch>/wt-before-e39182339` (async shell `hold2`), then
  `launcher` in `on-fit` and `before` and the configuration `preempt` with `<scratch>/devrun.sh` / `devall.sh`, then
  `touch <scratch>/release`. Then: fixes if needed, the full self-test, the complete run.
- 22:08 — SHORT HOLD on `a3f12ac8e` done and released (cluster up 21:53:50, released 22:06:40; cleanup: cluster
  deleted, both dev images removed, 12 build-cache records added and 0 left, kubeconfig and tmp removed, 0 Kind
  nodes). Records: `results-p5-dev2-a3f12ac8e-not-evidence/` (README inside). **Not evidence.** What it showed:
  - `launcher` ran at the first attempt, no script change needed. `on-fit` (`a3f12ac8e`): the condition of cbf is
    `2/3 tasks in gang unschedulable: pod group is not ready, 1 Allocated, 2 Pending, 3 minAvailable; Pending: 2
    Unschedulable. HyperNode: …; rack 4/4; Search: no placement found, rack: 3 failed verification, 1 skipped by
    resources; Node: cbf-p-0: In hyperNode rack-3: …`; `backfill` logged `Binding Task <default/cbf-l-0> to node`
    (n5) in each of the 11 sessions observed; 0 PodGroup and 0 pod writes in those sessions. `before`: the same
    message without `Search:`. (The case was not run on `8f3f6bd99` or `9b972fccd`: no cluster run was made at
    `8f3f6bd99`, and the scenario did not exist during the rehearsal at `9b972fccd`.)
  - `preempt` (K11) at `a3f12ac8e`: no message of k11g or k11p counts Pipelined tasks and holds `Search:` (0 of 4
    messages with Pipelined each; at `9b972fccd`: 2 of 4); the scheduler log still has the summary of the session in
    which the victims were evicted (`No hyperNode found for job … search="no placement exists, …"`).
  - `before` complete with `launcher` as its last scenario: 8.5 min.
  (Times in this file before this entry were written from memory and run up to 7 minutes ahead of `date -u`; the
  times of the runs themselves are those of their logs.)
- NEXT: full self-test (the last script changes were made before the hold: the self-test pattern, the form of a
  summary in compare.sh, expect.env; nothing was changed on or after the hold); then THE COMPLETE RUN.
- 22:19 — full self-test after the last script change: **123 ok, 0 failures** (76 planted changes, each reported;
  `selftest/last-run.txt`). sha256 of the scripts at this point: verify.sh 77a166a9…, run.sh 0424ec1a…, lib.sh
  d7249376…, toggle.sh e273730c…, compare.sh 83fc166b…, expect.env 1f592a3b… (the run writes them to
  `results-p5/scripts-during-the-run.sha256`). Host: 0 Kind nodes, load 11.6 and falling, 119 GB available, 280 GB free.
- 22:19 — **THE COMPLETE RUN STARTED** (async shell `final`, console `<scratch>/final-run.log`):
  `./verify.sh <scratch>/wt-p5-a3f12ac8e <scratch>/wt-before-e39182339`. **No script change after this point.** About
  105 minutes (rehearsal 99 min + the scenario launcher in 8 configurations). If the session is restarted while it
  runs: do NOT start another run; check `kind get clusters` and `ps -ef | grep kind/p5/verify.sh`; if verify.sh is
  gone and the cluster is there, delete it (see "After an interruption") and tell the coordinator before a second run.
- NEXT after the run: `results-p5/compare.txt` (last line), `results-p5/cleanup.txt`; if a rule of compare.sh is wrong:
  fix only compare.sh, keep the first output as `results-p5/compare-as-run.txt`, rerun the self-test and compare.sh on
  the untouched results; write `subagents/p5-kind-report.md`; remove the scratch worktrees and the scratch directory.
- 00:06 (2026-12-01) — **THE COMPLETE RUN IS DONE**: 22:19:06–00:05:46 UTC (106 min 40 s), `verify.sh` exit status 0,
  no configuration failed; `results-p5/compare.txt` ends with **`RESULT: everything is as expected`** (834 checks ok,
  0 deviations). `results-p5/cleanup.txt`: cluster deleted, both dev images removed, the unmodified images still
  there, 12 build-cache records added and 0 left, kubeconfig and tmp removed, 0 Kind nodes. No script was changed
  after the run started (checked against `results-p5/scripts-during-the-run.sha256`), and no rule of compare.sh had
  to be corrected: there is no `compare-as-run.txt`.
- NEXT: `subagents/p5-kind-report.md`; remove the scratch worktrees and the scratch directory; final checks.
- 00:12 (2026-12-01) — **FINISHED.** `subagents/p5-kind-report.md` written (603 lines; the tables are printed by
  `selftest/report-tables.sh` from `results-p5/`). Final cleanup done: the two detached worktrees removed with
  `git worktree remove` (no prune), `<workspace>/.015-p5-kind-scratch/` deleted (its two console logs are kept as
  `results-p5.console.log` and `results-p5-rehearsal-9b972fccd-not-evidence.console.log`, byte-identical copies), the
  report pieces deleted. Checked at 00:11 UTC: `kind get clusters` none, 0 Kind nodes on the host, 0 images
  `dev-015-p5*`, the unmodified images and `busybox:1.36` present, no worktree of mine in `git worktree list`, no
  kubectl follower, no process of mine; `sha256sum -c results-p5.sha256` (885 files) and
  `results-p5/scripts-during-the-run.sha256` both without a mismatch; `/` 274 GB free. (The two defunct `zsh` on the
  host belong to a tmux session, pid 35632, not to this work.)
- One finding made while writing the report (records only, no rerun): the error line `Failed to clone subJob
  default/vlow for job default/vlow` appears only while **both** pods of the preempted job terminate; `preempt`
  evicts one or two victims depending on a tie between n1 and n2, so the line count differs between `preempt-before`
  (0 in its second scheduler pod) and `preempt` (7) in this run and the other way round in the rehearsal. Not P5.
- Nothing is running. No second complete run was made; none without telling the coordinator first.
