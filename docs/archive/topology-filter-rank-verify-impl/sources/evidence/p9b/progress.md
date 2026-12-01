# P9b — running log (implementer p9-implementer-3)

Brief: `subagents/p9b-brief.md`. Report (to write): `subagents/p9b-implementer-report.md`. P9a/P9c log: `evidence/p9/progress.md`.

- Worktree `<workspace>/volcano-015-p9`, branch `feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds`,
  created 2026-11-30 07:15 UTC at the P9c tip `079edaa8e` (P9a tip `d942869d7`, base `1a520955f`).
- Scratch: `<workspace>/.015-p9-scratch/` (worktrees `base` @ `1a520955f`, `gates`, `tip`; harness in
  `harness/`, scripts in `scripts/`; `TMPDIR=.015-p9-scratch/tmp`). Host limits as in the P9 log: ONE heavy command at a
  time, `GOFLAGS=-p=4 GOMAXPROCS=8`, every test under `systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0`.

## Plan (from the brief and design §4.5.1, §4.5.2, §4.9.2; prototype `out/proto_scope_repair.go`: `repairLadder`, rule "double")

1. Framework: `api.PodMetadataKeysFn`, `Session.AddPodMetadataKeysFn`, `Session.PodMetadataKeysRead() (labels, annotations,
   complete)`. "Filters or scores" = the plugin registered one of predicate (flag `EnabledPredicate`), pre-predicate
   (`EnabledPredicate`), best node (`EnabledBestNode`), node order / batch node order / node map / node reduce
   (`EnabledNodeOrder`), HyperNode order (`EnabledHyperNodeOrder`), queue node filter (`EnabledQueueNodeFilter`), job
   node filter (`EnabledHyperNodeGradient`) and the flag is on. Derived from the session's maps, no list of names.
2. Declarations after an audit: the plugins of the list of the brief that filter or score — predicates (annotation
   `volcano.sh/template-uid` only with `predicate.CacheEnable`), proportion, capacity, nodeorder, binpack,
   network-topology-aware, group-topology-affinity, nodegroup. gang, priority, conformance, overcommit, drf register no
   filtering or scoring function (first pass by `grep ssn.Add`), to be confirmed.
3. Selector label keys, once per session at the first retry: pod (anti-)affinity terms (required and preferred, with
   matchLabelKeys / mismatchLabelKeys), topology spread constraints (with matchLabelKeys) of every pod of the session;
   default spread: `predicates` and `nodeorder` build PodTopologySpread with `SystemDefaulting`, whose selector comes from
   Services (informer always registered, `cache.go:696`) and RC / RS / StatefulSet (registered only with the feature
   gate `WorkLoadSupport`): collect the keys of their selectors from `ssn.InformerFactory()`.
4. Kinds (signature per SubGroup: policy (GID), number of tasks to place, sorted task signatures), alone when: a task
   with pod (anti-)affinity, spread constraint, PVC / ephemeral volume, ResourceClaim, nomination; the SubGroup has
   tasks that are not pending (run or allocated) or an AllocatedHyperNode; `complete == false`.
5. Rule: doubling; orders that differ only within kinds tried once (memo by the sequence of kinds, result by position);
   end "every promoted member before it is of its kind"; D = Σ(1 + ⌈log₂ m⌉); `kinds` in the summary.
6. Tests, differential P9b against P9c, benchmarks, mutation list, forced-on, gates, docs, report.

## Log

- 07:15 — branch created; nothing changed yet. The P9a mutation list is running in `.015-p9-scratch/tip` (see the P9 log);
  P9b code is written meanwhile and compiled after it.
- 07:30 — wip commit on the P9b branch (`git log -1`): framework `PodMetadataKeysFn` / `AddPodMetadataKeysFn` /
  `PodMetadataKeysRead` + `TestPodMetadataKeysRead` (table: every registration function × enabled / disabled);
  `order_retry_kinds.go` (`keysRead`: declared keys + selector keys of all pods + selectors of Services / RC / RS /
  StatefulSets from the informers; `subJobKind`, `taskKind`); `promotedSubJobs` with kinds: `maxSteps` = Σ(1+⌈log₂ m⌉),
  doubling in `promote`, memo of tried orders by the sequence of kinds with the blocked places, `canMoveForward` by
  kind. No plugin declares yet → `complete == false` → every subJob a kind of its own: **framework and allocate tests
  pass unchanged** (this is the fallback of the brief, shown by every existing row).
- NEXT: audit + declarations in the plugins (predicates, proportion, capacity, nodeorder, binpack,
  network-topology-aware, group-topology-affinity, nodegroup); the fixtures of the retry tests then get kinds →
  expectations of the table change where SubGroups are of one kind (derive each by the rules first); new rows (K36
  1/2/4, T16 no trial, one row per field that separates, rows for what must not separate, selector reads a label,
  fallback with a plugin that does not declare); differential P9b vs P9c; benchmarks; mutation; gates; docs; report.
- 08:05 — wip commit (see `git log`): declarations in predicates (annotation `volcano.sh/template-uid` with the predicate
  cache), capacity (annotation `volcano.sh/queue-allocation-gate`), proportion, nodeorder, binpack, network-topology-aware,
  group-topology-affinity, nodegroup (nothing read); the test plugins declare too (`searchCallbacks.undeclared` for the
  fallback). `TestAllocateOrderRetryKinds` (30 rows: what separates two SubGroups and what does not),
  `TestAllocateOrderRetryNextOrder` + 5 rule rows (doubling 1/2/4/8, tried once, one kind → no order, end rule, move),
  `TestAllocateOrderRetry`: rows changed by kinds — growth 4 → `{3, succeeded}` D 4, growth 8 → `{4, succeeded}` D 5 (the
  design's T11 numbers), nowhere → zone `{1, promoted_subgroup_blocked_again}`, runs in part → `{0, promoted…}`, one rack
  short 3 / 12 → zone `{0, promoted…}` D 3 / 5 (T16: no trial; callback counts = without the argument, asserted for every
  row without a trial); rows 12, 16, 17, 26, 28 change only in `kinds`. `…OfEqualSubGroups` passes with 15 unchanged
  (the guaranteed class loses nothing), D computed by kinds. All of allocate, framework, plugins pass.
- FOUND: the benchmark workloads give every SubGroup a role of its own (`volcano.sh/task-spec: worker-<g>`), so every
  SubGroup is a kind of its own there → to change for the multi-policy workloads (role per policy) + rows.
- NEXT: benchmark fixture + rows + `…OfBenchmarkWorkloads`; action-level rows for the fallback and a selector that reads
  the group label; differential P9b vs P9c (harness: `P9_KINDS=1` relaxes kinds == steps; `scripts/compare-dumps.py`);
  mutation list; docs; commits; gates; forced-on; report.
- 08:10 — benchmark fixture: the SubGroups of a policy have one role (kinds = policies) unless `distinctRoles`; rows added
  (1 × 32, 2 × 16 with distinct roles); `TestAllocateOrderRetryOfBenchmarkWorkloads` 4 rows with kinds and D;
  `TestAllocateOrderRetryOfSubGroupsOfAKind` (growth 4: 3 retries with kinds; 4 with the fallback, a declared label, a
  selector that reads the group label). wip `e8c9be2af`. **Benchmarks measured on a quiet host →
  `evidence/p9b/benchmark-p9b.txt`**: ranked 2 × 16 by pool 504 → 5,037 attempts (0.40 s; P9c 16,105, 1.22 s); 2 × 64:
  2,049 → 28,649 (4.5 s; P9c 261,893, 42.6 s); tries all 2 × 64: 130,304 → 1,824,256 (122 s; P9c ~18 min, not run);
  one policy of 32: no trial, cost of the argument off.
- NEXT: differential P9b vs P9c (build `bin/allocate-p9b.test` from a scratch worktree at the wip tip; `retry-dump.sh`
  + `scripts/compare-dumps.py`), on/off differential with `P9_KINDS=1`; smallest lost scenario → committed test; then
  mutation list, docs, commits, gates, forced-on, report.
- 08:45 — **Differential P9b against P9c** (retry on in both; `evidence/p9b/differential/p9b-against-p9c.txt`):
  - the families of P9a/P9c (1,760 scenarios × 6 sets) and three new families in which SubGroups of one kind and ties
    among the nodes are common (`P9_KINDS_FAMILY=1`, 1,440 scenarios): placements, states, messages, nodes identical in
    all 20 chunks → **0 lost, 0 gained**; task attempts fall (e.g. kindsmulti 48,721 → 43,733).
  - three families in which the pods of a SubGroup differ (`P9_KINDS_FAMILY=2`: two pods, the second 1 CPU more and a
    role of its own; 1,440 scenarios): 5 of 9 chunks identical; per option set **4 jobs lost by P9b** (placed by P9c
    only), 1 gained (another job of a session with a lost one), 2 placed by both on other nodes.
  - cause = the design's known limit (§12.1): pods that are the same to the scheduler choose differently among equally
    scored nodes (the tie key has the pod's UID), so a job can fit with one SubGroup of a kind first and not with
    another. **Committed test of the smallest case**: `TestAllocateOrderRetryTriesInterchangeableOrdersOnce`
    (`twoNodesFixture`: one rack, two nodes with 6 and 4 CPUs free, two SubGroups of a master of 3 CPUs and a worker of
    2 CPUs; kinds → no trial, nothing placed; fallback (plugin that does not declare) → 1 retry, placed; the other
    SubGroup first → the search places it). wip `6673f87d8`.
  - NOTE for fixtures: pods of one role must have the same requests (the predicate cache of the action is by role);
    my first attempt with one role for both pods failed for that reason, not for the retry.
  - harness changes (scratch, saved at the end to `evidence/p9b/harness/`): `P9_KINDS_FAMILY=1|2`, `P9_WITH_KINDS=1`
    and `P9_ONLY=<prefix>` in `scripts/retry-dump.sh`, the same families in `scripts/diff-all.sh`.
- NEXT: mutation list (`mut/gen_p9b.py`), docs, reviewable commits, gates, forced-on, on/off differential and off-path
  dump on the final tree, report.
- 08:50 — `TestPodMetadataKeysOfPlugins` (`pkg/scheduler/plugins/pod_metadata_keys_test.go`): every built-in plugin alone
  in a session with all functions enabled → what the session knows to be read of a pod. 8 plugins declare (predicates:
  the template annotation with its cache; capacity: the queue-allocation-gate annotation; proportion, nodeorder,
  binpack, network-topology-aware, group-topology-affinity, nodegroup: nothing); 7 filter or score and do not declare
  (deviceshare, resource-strategy-fit, tdm, task-topology, numa-aware, usage, extender with a predicate/prioritize
  verb) → fallback; 11 register no filtering/scoring function (drf, gang, priority, conformance, overcommit, sla, cdp,
  rescheduling, fairshare, pdb, resourcequota; extender without verbs). wip `bb0aa4818`.
- Mutation list: `.015-p9-scratch/mut/gen_p9b.py` → `mut/mutations-p9b.json` (214 = 109 of P9a/P9c, five of them
  rewritten for the rule with kinds, + 105 new: K rule, S subJob kind, T task kind, Q keys read, F framework, D plugin
  declarations). Running the 105 new first in the scratch worktree `tip` at `bb0aa4818`
  (`python3 tools/mutation-check.py tip mut/mutations-p9b-new.json 'TestAllocateOrderRetry|TestParseArgs|TestSubJobDecisionsOfATrial'`
  → `out/mutation-check-p9b-new.log`), then the 109 old (`mut/mutations-p9b-old.json`). K1, K5, K6 did not compile as
  written → to rewrite and rerun.
- Docs (uncommitted while the mutation run goes on): user guide notes — kinds for a user, doubling and "tried once",
  the known limit with the two-node example and the differential numbers, the plugins that do not declare, ends and
  step bound with kinds, cost table (0 / 9 / 13 / 31 retries per zone), `kinds`/`maxSteps` of the summary line.
  No document under `docs/` lists the session's registration functions → nothing to add there.
- 09:00 — first run of the 105 new mutations (log `.015-p9-scratch/out/mutation-check-p9b-new.log`, superseded): 19
  went unnoticed and 16 did not compile as written. What I did:
  - **code**: the kind of a task no longer has `Request` (the same object as `InitResreq`), `BestEffort` (follows from
    the requests) and `Gated` (follows from the scheduling gates) — each was masked by the field it follows from;
  - **rows added** to `TestAllocateOrderRetryKinds` (now 51): init container image, pod that cannot be preempted,
    revocable zone, NUMA policy, queue-allocation-gate annotation, the Volcano scheduling gate, scheduler name, host
    network, selector of a pending pod / of a running pod without job, mismatchLabelKeys, matchLabelKeys of a spread
    constraint, selectors of a ReplicationController / ReplicaSet / StatefulSet, same pod anti-affinity, ephemeral
    volume, SubGroups allocated to a HyperNode, SubGroups with a running pod in no known HyperNode, the same pods in
    another order, the same pods under another policy; rule row "a kind of which no other subJob is blocked does not
    double" in `TestAllocateOrderRetryNextOrder`; `extender` with a prioritize verb in `TestPodMetadataKeysOfPlugins`;
  - generator fixed for the mutations that did not compile. wip `8ded626c6`.
- 09:00 — running the full list (211 = 109 of P9a/P9c + 102 new) in scratch worktree `tip` at `8ded626c6`:
  `python3 tools/mutation-check.py tip mut/mutations-p9b.json 'TestAllocateOrderRetry|TestParseArgs|TestSubJobDecisionsOfATrial'`
  → `.015-p9-scratch/out/mutation-check-p9b.log` (≈ 45 min; some mutations take minutes).
- NEXT after it: fix what survives; reviewable commits (messages in `.015-p9-scratch/msg/p9b/1..5.txt`: framework
  declaration / plugin declarations + audit test / kinds + rule + tests / benchmark workloads / docs; tag
  `wip/015-p9b-20261130a` first); gates; forced-on; on/off differential and off-path dump (rebuild
  `bin/allocate-p9b.test` from the final tree, `P9_KINDS=1 P9_WITH_KINDS=1`); report `subagents/p9b-implementer-report.md`.
- 09:45 — **mutation list final**: `evidence/p9b/mutations-p9b.json` (211), `gen_p9b.py`, `mutation-check-p9b.log`:
  197 noticed, 10 equivalent (7 of P9a/P9c + K10, K17, Q19), 4 not covered (R2, P11, P19, P20, as before), 0 survived.
- 09:45 — **reviewable commits** built with `.015-p9-scratch/scripts/build-p9b-commits.sh 8ded626c6` (wip tip tagged
  `wip/015-p9b-20261130a`; the tree of the tip is the tree of the wip tip):
  `b55b4cc39` framework declaration, `2807baba8` plugin declarations + audit test, `4ce754c17` kinds + rule + tests,
  `f32cc2605` benchmark workloads, **`47303b33e`** docs (tip). Messages: `.015-p9-scratch/msg/p9b/1..5.txt`.
- 09:46 — gates running: `VC015_MEMORY_MAX=16G TMPDIR=… tools/gates.sh .015-p9-scratch/gates 079edaa8e 47303b33e
  evidence/p9b/gates-p9b.log` (≈ 12 min).
- NEXT (one after the other): `scripts/extra-gates-p9b.sh .015-p9-scratch/gates 079edaa8e 47303b33e
  evidence/p9b/gates-p9b-extra.log`; forced-on `P9_EVIDENCE=p9b scripts/forced.sh p9b .015-p9-scratch/gates 47303b33e`;
  rebuild `bin/allocate-p9b.test` from the tip with the harness (copy `harness/zz_p9_gen_test.go`, `zz_p9_diff_test.go`
  into the allocate package of a scratch worktree, `go test -c`, remove them); `P9_WITH_KINDS=1 scripts/retry-dump.sh
  p9b-vs-p9c prechecks p9b` (P9b against P9c); `P9_KINDS=1 P9_WITH_KINDS=1 P9_TREE=p9b scripts/diff-all.sh p9b`
  (on/off, 22 runs × 800 scenarios); `scripts/off-dump.sh off-p9b base p9b` (argument off against `1a520955f`); fill the
  report (`subagents/p9b-implementer-report.md` has @@…@@ markers for what is pending); cleanup.
- 10:00 — **first gates run found a flaky test** (`evidence/p9b/gates-p9b-first-run.log`: `TestAllocateOrderRetryKinds`
  failed at the 4th of the then five commits `47303b33e` and passed at the others with the same code). Reproduced:
  the row "pods with an ephemeral volume" failed 1 time in 60 — the scheduler cache adds a pod whose
  PersistentVolumeClaim is not known again later (`pendingPVCError`), and a session opened meanwhile has the SubGroup
  without it. Fixed in the test: the rows with a PVC and with an ephemeral volume have their claims in the session
  (`uthelper` `PVCs`); 300 runs of the test pass. wip `b523eff9f` (tag `wip/015-p9b-20261130b`), commits rebuilt:
  `794ebdbd3`, `11ac6ed6f`, `a9d1a6698`, `16224606a`, **`2c3ac7a5c`** (tip). Everything else was green in that run
  (race, race + shuffle, lint, verify).
- 10:01 — gates rerun on `079edaa8e..2c3ac7a5c` → `evidence/p9b/gates-p9b.log`.
- 10:25 — **gates on `079edaa8e..2c3ac7a5c` all ok** (`evidence/p9b/gates-p9b.log`: 5 commits × build, vet, 8 packages;
  race suite; race + shuffle; lint; verify). Extra gates (`evidence/p9b/gates-p9b-extra.log`): the plugin packages P9b
  touches per commit, gofmt, build of pkg + cmd, race + shuffle of the plugin packages — ok, except
  `TestQueueResourceMetric` (metrics) at three commits when run beside `plugins/proportion`: both tests listen on port
  8081 (unchanged since `1a520955f`); the metrics package on its own passes at every commit (addendum in the log).
- 10:26 — forced-on suites running: `P9_EVIDENCE=p9b scripts/forced.sh p9b .015-p9-scratch/gates 2c3ac7a5c` →
  `evidence/p9b/suite-forced-p9b-{1..4}.log`.
- NEXT: rebuild `bin/allocate-p9b.test` from `2c3ac7a5c` with the harness; P9b against P9c; on/off; off-path; report.
- 10:35 — forced-on suites on `2c3ac7a5c` (`evidence/p9b/suite-forced-p9b-{1..4}.log`): only the allocate package
  fails, with the same 11 top-level tests as P9c in every set; with the retry forced on, 9 subtests fewer fail (the
  three rows of `TestAllocateOrderRetry` whose job is of one kind × 3 searches: no trial is made, so "with" and
  "without" are the same again); the set without the retry is unchanged (181).
- 10:40 — differentials on the final tree (`bin/allocate-{base,prechecks,p9b}.test` rebuilt with the harness from
  `1a520955f`, `079edaa8e`, `2c3ac7a5c`):
  - **argument off, base against P9b**: 2,240 scenarios × 6 sets = 13,440 sessions in 14 chunks, byte-identical
    (`evidence/p9b/differential/off-path-base-vs-p9b.txt`);
  - **P9b against P9c**: the same numbers as on the wip tree (`evidence/p9b/differential/p9b-against-p9c.txt`; the
    first run is under `differential/first-run/`): 20 chunks identical (3,200 scenarios), mixed family 5 of 9, per
    option set 4 lost / 1 gained / 2 on other nodes.
- 10:41 — on/off differential running: `P9_KINDS=1 P9_WITH_KINDS=1 P9_TREE=p9b scripts/diff-all.sh p9b-final`
  (22 runs × 800 scenarios, chunks of 80; outputs `.015-p9-scratch/out/p9b-final/diff-*.txt`, ≈ 30 min). The harness
  now also computes the steps at most from the scenario (`p9StepsOf`).
- NEXT: aggregate (`scripts/aggregate.py`/`totals.py`) → `evidence/p9b/differential/on-off-p9b.txt`; copy the harness
  and scripts to `evidence/p9b/harness/`; fill the @@ markers of the report; cleanup (worktrees base/gates/tip,
  `.015-p9-scratch/`); final message.

## SECOND PASS OF THE CODE REVIEW — task list from the coordinator (received ~10:50, while the on/off differential ran)

Source: `subagents/p9-code-review.md` ("# Second pass": P9a fixes, P9c, P9b at `2c3ac7a5c`; no must-fix), dispositions
`subagents/p9-review-dispositions.md` ("# Second pass", F1–F4). To do **after** the running P9b differential and the
P9b report are finished, in this order:

- **F1 = S2-1 (P9a)**: the fix of Finding 1 is partial — when every SubGroup was handed out once and the queue then
  repeats one SubGroup's leftover pods where an ordered trial would take turns, the worksheet order is still
  remembered as tried. Remember the search's trial only when its hand-out sequence is exactly what an ordered trial
  makes. Run the reviewer's row unchanged first (**E5**).
- **F2 = S2-2 (P9c)**: the capacity and count prechecks charge the pods of a SubGroup with a nominated or already
  allocated HyperNode to the candidate; a job without hard topology places them outside it, so `capacity_short` can
  skip a candidate in which P9a's retry places the job. A precheck must be a proof: count only what must be placed
  inside the candidate; when that cannot be told, the prechecks do not apply. **E6** first; add nominated SubGroups to
  the P9c-against-P9a differential.
- **F3 = S2-3 (P9b)**: the kind of a SubGroup sorts the kinds of its pods; keep the order in which the pods are
  handled, or make a SubGroup whose pods are not all of one pod kind a kind of its own. **E7** first, **E8** after the
  fix; report whether the known-limit numbers change.
- **F4 = S2-4 (P9b)**: `filtersOrScores` must include every registration through which a plugin influences where a
  pod goes or whether the job counts as placed (HyperNode gradient, allocatable, job ready/pipelined, …; when in doubt
  include). A row per function in `TestPodMetadataKeysRead`; re-check the built-in plugins against the wider set (if
  one of the default configuration now counts and does not declare: audit and declare it, or say so — otherwise the
  fallback becomes the default behaviour).
- Plus the notes, missing tests and documentation corrections of the second pass.
- Then: tag the reviewed tips first (`review/015-p9a-2` = `d942869d7`, `review/015-p9c` = `079edaa8e`,
  `review/015-p9b` = `2c3ac7a5c`); rebuild the commits of the three branches; rerun what the changes invalidate
  (per-branch gates with `tools/gates.sh`, forced-on suites, mutation rows for changed lines, the differentials in
  chunks); update both reports ("Review findings and what was done", second pass); put a block
  **"FINAL TIPS FOR THE COORDINATOR"** with the three tips at the end of this file; end the turn with a short final
  message naming the three tips.
- Decision: the pre-existing Recorder defect (`evidence/p9/recorder-stale-decision/README.md`) is **not fixed in this
  stack** (it would change behaviour with every argument off); recorded as a pre-existing upstream issue; keep the
  scratch test in the evidence folder.
- A behaviour/regression analyst runs its own differentials on `d942869d7` / `079edaa8e` / `2c3ac7a5c` in
  `.015-p9-regr-scratch/` — do not touch; its findings may add one more small round later.
- Limits unchanged (one heavy command at a time, `GOFLAGS=-p=4 GOMAXPROCS=8`, 16G cap, watermark, ≤ 960 sessions per
  test process, no Kind, no push, sign-off + Copilot trailer).

- 10:58 — **P9b at `2c3ac7a5c` complete** (before the second pass): on/off differential 22 runs × 800 scenarios, 0
  problems (`evidence/p9b/differential/on-off-p9b-before-second-pass.txt`; the P9a/P9c families place the same jobs as
  P9c; D computed from the scenario equals the logged one in 24,075 candidates, is smaller in 1,930, never larger).
  Report `subagents/p9b-implementer-report.md` §0–§12 filled for that state.
- NOW: second pass. Step 1: tag the reviewed tips; step 2: F1 on the P9a branch (E5 first).
- 11:05 — second pass, done so far:
  - tags `review/015-p9a-2` = `d942869d7`, `review/015-p9c` = `079edaa8e`, `review/015-p9b` = `2c3ac7a5c`.
  - **E5 confirmed** (`evidence/p9/review/e5-before-fix.txt`): the reviewer's row at `d942869d7` → unplaced,
    `{0, step_bound}` in rack, zone, cluster. **F1 fixed on the P9a branch**: `trialSubJobs` keeps the sequence a
    trial in the worksheet order hands out (`expected`, with the taken-back subJobs appended) and `diverged` when
    the queue hands out another subJob; `jobTrial.otherSequence`; the row is committed (`{1, succeeded}`); user guide
    sentence. Fixups squashed with `GIT_SEQUENCE_EDITOR=: git rebase -i --autosquash 1a520955f`:
    **P9a = `8ce2171c7`, `44cd6e7a9`, `003aa2e57`, `b89bad4a7`, `dbaa872e8`** (tree tag `wip/015-p9a-20261130e`). The
    message of `003aa2e57` still has the old wording and numbers → reword after the P9a differential is rerun.
  - **E6 confirmed** (`evidence/p9/review/e6-before-fix.txt`, scratch test `zz_e6_test.go` there) — with N of TWO
    pods: a SubGroup of one pod loses its nomination at the first trial that allocates its pod (pre-existing:
    `SubJobInfo` clears it when its tasks go to zero during the status update), so the reviewer's one-pod scenario does
    not show the finding.
- NEXT: rebase P9c onto `dbaa872e8` (`git rebase --onto dbaa872e8 d942869d7 feat/…p9c…`), F2 (prechecks do not charge
  a SubGroup whose nomination can place it outside the candidate), tests of 2.5, docs of 2.6; then P9b (rebase, E7, F3,
  F4, notes, tests 3.6, docs 3.7, E8); then messages, gates ×3, forced-on ×3, mutation rows, differentials, reports.
- 11:35 — **F2 fixed on the P9c branch** (rebased onto `dbaa872e8` first): `retryPrechecks.nominated` = the HyperNodes
  that subJobs are nominated to and placed in wherever the candidate is (job without hard topology / anti-affinity,
  subJob without hard topology); `skip` makes no capacity or count check for a candidate that does not hold all
  usable nodes of such a HyperNode. Row "a SubGroup that is nominated to another rack, in a job without network
  topology" (`nominatedOutsideFixture`, `{1, succeeded}` in the rack); `TestFreeResources` (direct: releasing,
  waiting tasks, over-promised node, 2^53 per node and in all → covers P19/P20 and 2.5 #3); row "room for fewer pods"
  (2.5 #4); docs 2.6. Squashed: **P9c = `d758336db`, `d6874bacb`, `4dd951947`** (tree tag `wip/015-p9c-20261130d`).
- 11:38 — P9b rebased onto `4dd951947` (doc conflict resolved): `97d584693`, `9bb1e7e4c`, `3e15ea2e8`, `eede33bf8`,
  `12d19c5c7`. NEXT: E7, F3, F4, notes N16–N21, tests 3.6, docs 3.7, E8.
- 12:05 — P9b second pass, wip commits on the rebased branch (`12d19c5c7` + 2):
  - **E7 confirmed**: (a) the mutation S6 of the list (no sort) changes only the row "the same pods in another order";
    (b) scratch `evidence/p9b/review/zz_e7_test.go` at `2c3ac7a5c`: in the variants in which b's small pod takes the
    node with 2 CPUs the job is unplaced, zone `{0, promoted_subgroup_blocked_again}`, kinds 1.
  - **F3 fixed**: `subJobKind` keeps the order in which the worksheet hands the tasks out (no sort). Rows: "the same
    pods in another order" → 2 kinds; "pods that differ from each other, in the same order" → 1; "…in another order by
    their UIDs" → 2; `TestAllocateOrderRetryOfPodsInAnotherOrder` (`podOrderFixture`: zone `{1, succeeded}`, 2 kinds;
    control with the same order: the search places the job). N18: the kinds are numbered once per job
    (`subJobKinds` returns the number as the kind). N19: comment at `taskKind`.
  - **F4 fixed**: `decidesPlacement` (was `filtersOrScores`) also counts HyperNode gradient for jobs / SubJobs and the
    candidate function (`EnabledHyperNodeGradient`), allocatable, job ready / pipelined, SubJob ready / pipelined /
    minimum tasks. Rows per function, enabled and disabled, in `TestPodMetadataKeysRead`; a plugin that only orders
    is not asked (row). Built-in plugins against the wider set: **gang** (ready/pipelined) and **sla** (job
    pipelined) now count → audited (no pod label or annotation read) → declare nothing; `extender` with a job-ready
    verb → unknown (row); `tdm` was unknown already. So the default configuration keeps kinds.
- NEXT: docs 3.7 + N16/N17 sentences, cache row (3.6 #3), guaranteed class with a kind of 8 (3.6 #4); squash into the
  P9b commits; E8 (harness family with pod UIDs against names); then messages, gates ×3, forced-on ×3, mutations for
  changed lines, differentials, reports, FINAL TIPS block.
- 12:35 — P9b second pass wip tree complete: `8a9fab394` (tag `wip/015-p9b-20261130c`) = F3 + F4 + docs 3.7 + cache row
  "a job whose SubGroups are of one kind and that fits nowhere" (recorded) on top of the rebased five commits.
  Harness: `P9_NOMINATED=1` (the first SubGroup of about half of the jobs is nominated to a node),
  `P9_KINDS_FAMILY=3` (= mixed with pod names of equal index and hashed UIDs: E8). Binaries rebuilt:
  `bin/allocate-{base,p9aold,p9a,p9cold,prechecks,p9bold,p9b}.test` = `1a520955f`, `d942869d7`, `dbaa872e8`,
  `079edaa8e`, `4dd951947`, `2c3ac7a5c`, `8a9fab394`.
- 12:36 — **running** `.015-p9-scratch/scripts/second-pass-diffs.sh` (log `out/second-pass-diffs.log`, ≈ 85 min, one
  process at a time): off-path base vs p9a / prechecks / p9b (`out/s2-off-*`); P9c vs P9a with nominated SubGroups
  before (old tips) and after F2 (`out/s2-p9c-vs-p9a{-before,}`); P9b vs P9c with the shuffled families before (E8,
  old tips) and after F3 (`out/s2-p9b-vs-p9c{-before,}`); on/off for p9a, prechecks, p9b (`out/s2-onoff-*`).
- While it runs (no heavy command): mutation generators for the changed lines, commit messages, reports.
- AFTER it: mutation rows for changed lines (P9a: the hand-out sequence; P9c: nominated; P9b: no sort, the wider set,
  gang/sla declarations); final messages; rebuild commits (P9a: reword `003aa2e57`; P9c: reword `d6874bacb`; P9b:
  `scripts/build-p9b-commits.sh` with base `4dd951947`); gates ×3 + extra; forced-on ×3; reports; FINAL TIPS block.
- 12:12 — second-pass differentials, results so far (`.015-p9-scratch/out/s2-*`):
  - off-path base vs p9a / prechecks / p9b: 14 chunks identical each (evidence files written:
    `evidence/p9/differential/off-path-base-vs-p9{a,c}-second-pass.txt`, `evidence/p9b/differential/off-path-base-vs-p9b.txt`);
  - P9c vs P9a with nominated families: placements identical before and after F2 (20 chunks; the two priority chunks
    differ in the recorded HyperNode only, as before) → `evidence/p9/differential/p9c-against-p9a-second-pass.txt`;
  - P9b vs P9c: `evidence/p9b/differential/p9b-against-p9c.txt` — P9a/P9c, nominated, kinds families identical; mixed
    4 lost / 1 gained / 2 other nodes per set (unchanged); **E8**: shuffled families 8 lost / 1 gained / 3 before the
    fix of F3, **all 9 chunks identical after it**;
  - on/off P9a: the 15 runs of the earlier families 0 problems, same placed-by-retry numbers as before;
    **the new nominated families found a trace of a failed retry** (62 problems in 11 of 1,600 scenarios, all the same):
    `task.JobAllocatedHyperNode` of a task that a trial tried to place from a nomination and that had no room on the
    nominated node stays set (`allocateFromNomination` sets it before the task is allocated and nothing undoes it;
    the search leaves such tasks too). The retry's trials leave it on tasks on which the search did not.
  - I stopped the script there (P9c on/off at 11 of 17 runs, P9b not started): the fix changes the three trees.
- NOW: fix on the P9a branch — `searchLeft` captures and restores `JobAllocatedHyperNode` of the tasks; row/test;
  restack P9c and P9b; rebuild binaries; rerun on/off for the three trees (P9a: nominated + the 15), retry-dumps of the
  nominated families.

## BEHAVIOUR / REGRESSION REVIEW — additions from the coordinator (received ~12:30, no job was running)

Source: `subagents/p9-regression-review.md`; decisions `subagents/p9-review-dispositions.md`, section "Behaviour and
regression review" (G1–G7). To fold into the current round:

1. **Documentation D1–D7 and D9** of the review's section 7 (D8 declined): D1 the known limit of kinds has two
   mechanisms — add doubling skipping the sizes in between (2 → 4 never tries 3; also with one pod per SubGroup),
   replace "seen only with SubGroups whose pods differ" by the measured numbers (R2: 36 of 188 placements of P9c's
   retry lost in the kinds family; 28 % for SubGroups with pods of different sizes; 4 of 72 with pods of one size);
   D2 "free resources (idle or being released)" instead of "total resources" (~line 520); D3 "reports what it reports
   without the argument" holds without the `UnschedulableJobCache` gate — say what differs with it; D4 the declaration;
   D5 a job handled after a job that the retry leaves waiting stays pending meanwhile; D6 the trials counter is
   exported with 0 from start (`docs/design/metrics.md`); D7 the cost factor multiplies per pending job and per
   candidate; D9 (my report) two differences with the argument off (the log key and the metric series).
2. **Tests** of section 8: T3's extra row (recording status updater and event recorder, three sessions), **T4** (R1:
   off → A nothing, B bound; on → A waiting, B unplaced; pinned as accepted behaviour), **T5** (the doubling loss:
   `kinds` seed 8 scenario 79 — `evidence/p9/regression-review/runs/kinds-s8-79-replay.txt`: with kinds unplaced,
   `step_bound` after 4 retries, `kinds=2 maxSteps=5`; with a plugin that does not declare placed at the 5th retry),
   T12; T7–T9 only if the package has a fixture with the real job cache, otherwise list them as not done.
3. **One experiment, scratch only, NOT committed (G2)**: a variant of the rule that, when a doubled promoted set ends
   the retry (the order is taken for tried, or the step bound is reached right after a doubling), tries the sizes
   between the last size and the doubled one by bisection before giving the candidate up. Measure with the
   differential harness on the kinds families and the others (chunks ≤ 960 sessions, one process at a time, cap):
   placements recovered against P9c's retry, task attempts and steps against P9b, whether anything placed by P9b is
   lost. Result → `evidence/p9b/differential/variant-bisection.txt` + section "Variant measured, not adopted" in the
   P9b report. If it needs more than about an hour: stop and say what was found.
4. The Recorder defect stays unfixed and out of the user guide (G5).

Then as planned: rebuild the commits of the three branches, gates ×3, forced-on, mutation rows for the changed
lines, both reports, the "FINAL TIPS FOR THE COORDINATOR" block here, final message with the three tips.

State when this arrived: trees restacked after the fix of the placement field (`JobAllocatedHyperNode` restored by
`searchLeft`): P9a tree `5ec9d5bbf` (tag `wip/015-p9a-20261130f` = same tree), P9c `db6dba248` (tag
`wip/015-p9c-20261130e`), P9b wip tip `35370f0ce` (5 commits + 3 wip; tag `wip/015-p9b-20261130c` moved to it).
Binaries `bin/allocate-{p9a,prechecks,p9b}.test` rebuilt from these. The on/off differentials on these trees are NOT
yet rerun (P9a: nominated + spot runs; P9c: full; P9b: full) — to do after the documentation/test additions below,
since those do not change production code… unless T4/T5 show something.

### 12:14 UTC (real clock, `date -u`) — on/off differentials on the final trees started; plan while they run

- Running (the ONE heavy job): `.015-p9-scratch/scripts/second-pass-onoff.sh` (shell `s3-onoff`), log
  `.015-p9-scratch/out/second-pass-onoff.log`, outputs `out/s3-onoff-{p9a,p9c,p9b}`, then retry-dumps of the nominated
  families `out/s3-p9c-vs-p9a`, `out/s3-p9b-vs-p9c`. Trees: P9a `5ec9d5bbf`, P9c `db6dba248`, P9b `35370f0ce`.
- T7–T9: the package HAS a fixture with the real job cache (`TestAllocateQueueNodeFilterUnschedulableJobCache`:
  `unschedulable.NewJobCache(0)`, `schedulerCache.DeletePod`, `jobCache.OnEvent`), so they are to be written:
  T9 (analyst's C4) on P9a, T8 (C3) on P9c, T7 (C2z) on P9b. Scenarios: analyst's
  `evidence/p9/regression-review/zz_p9regr_cases_test.go`, observed results `runs/cache-cases-summary.md`.
- Which branch gets what: P9a = D2 (the sentence is in P9a's notes), D3, D5, D6, T3-extra (+ a row with the gate
  for D3), T4, T12, T9; P9c = T8; P9b = D1, D4, D7, T5, T7.
- Test code is written while the differential runs; tests are RUN only after it ended (one heavy command at a time).
- 12:24 UTC: on/off P9a on the final tree `5ec9d5bbf` done (`out/s3-onoff-p9a`): nominated-61, nominatedmulti-62,
  single-1, multi-11, priority-41 → **0 problems** in all (the trace of the nominated families is gone). P9c part
  running.
- Written, NOT yet run (P9a branch, uncommitted in the worktree): docs D2/D3/D5/D6; tests
  `TestAllocateOrderRetryWritesTheSame` (T3 extra row + the gate row for D3; `recordingStatusUpdater`),
  `TestAllocateOrderRetrySwitchedOff` (T12), `TestAllocateOrderRetryWakesPodLeft` (T9, real job cache),
  `podLeftFixture`, `secondRackInUseFixture` (hoisted from `TestAllocateOrderRetryKeepsWaitingTrial`), the waiting
  row of `TestAllocateOrderRetryBeforeLaterJob` (T4) with `describeOutcome`. Drafts also in
  `.015-p9-scratch/regr/`.
- 12:30 UTC: on/off P9c on the final tree `db6dba248` done (`out/s3-onoff-p9c`, 9 runs: nominated-61,
  nominatedmulti-62, noterminating-31, priority-41/42, prioritymulti-43, single-1, multi-11, strict-21) → **0
  problems**. P9b part (all runs) running since 12:29:41.
- Prepared while waiting (scratch, nothing run): `regr/p9c_tests.go.txt` (T8 `TestAllocateOrderRetryPrechecksWakeJob`),
  `regr/p9b_tests.go.txt` (T7 `TestAllocateOrderRetryOfOneKindWakesAsWithout`), `variant/order_retry.go` (the
  bisection variant of the rule for the experiment G2; `order_retry.go.orig` = P9b tree `35370f0ce`), mutation N13
  (placement restore) added to `mut/gen_p9a.py`.
- T5 needs the state of the analyst's scenario before job1 is handled (job0 is handled first): replay it once with a
  scratch test after the differential.
- 13:20 UTC: all differentials of `second-pass-onoff.sh` done on the trees `5ec9d5bbf` / `db6dba248` / `35370f0ce`:
  on/off P9a 5 runs, P9c 9 runs, P9b 24 runs → 0 problems; retry-dumps nominated families P9c vs P9a and P9b vs P9c
  → identical placements/states/messages/nodes (9 chunks each). Outputs in `.015-p9-scratch/out/s3-*` (to be copied
  to the evidence folders).
- P9a additions tested and squashed into the P9a commits (docs D2/D3/D5/D6; tests T3-extra `…WritesTheSame`, T4 row of
  `…BeforeLaterJob`, T12 `…SwitchedOff`, T9 `…WakesPodLeft`): **P9a wip tip `a39884e7c`** (tag
  `wip/015-p9a-20261130g`); production code identical to `5ec9d5bbf`.
- P9c rebased on it, T8 `TestAllocateOrderRetryPrechecksWakeJob` added: **P9c wip tip `342a96cdd`** (tag
  `wip/015-p9c-20261130f`); production code identical to `db6dba248`.
- Observation for the report (T9): with the fit bound, the pod left of a job the retry placed is not recorded with the
  node: on P9a the job is uncacheable (a trial of the retry in a rack, which was given up, had the rack left out by the
  fit bound → `placedWithLeftOut`), on P9c (racks not tried again) it is recorded with a resource rejection without
  keys (woken by any release). Both are the safe direction; the test asserts the node-only wake for the searches
  without the fit bound and "searched and placed when the node has room" for all.
- Next: P9b rebase onto `342a96cdd`, docs D1/D4/D7, T5 (replay the analyst's scenario first), T7.
- 13:45 UTC: P9b rebased onto `342a96cdd` (no conflicts) and extended: T5 `TestAllocateOrderRetrySkipsSizesOfAKind`
  (`skippedSizeFixture`: the analyst's scenario kinds/8/79 after job0 is placed — rack 0 with 8 and 6 CPUs free, four
  workers of 2 CPUs, two parameter servers of 3 CPUs; the pod names were chosen so that their tie orders give the
  analyst's sequence, `.015-p9-scratch/regr/tie.py`): with kinds unplaced, rack and zone `{4, step_bound}`, kinds 2,
  maxSteps 5; with a plugin that does not declare `{5, succeeded}` in the rack — in all three searches. T7
  `TestAllocateOrderRetryOfOneKindWakesAsWithout` (real job cache; C2z). A row in `TestPodMetadataKeysRead` for a
  declaration that is not read (D4). Docs D1, D4, D7. **P9b wip tip: tag `wip/015-p9b-20261130d`**; production code
  identical to `35370f0ce`, so the differentials of 12:14–12:59 stand for the final trees.
- Next: final commit messages → rebuild the commits of the three branches → gates ×3 → forced-on ×3 → mutation rows
  → bisection experiment → evidence, reports, FINAL TIPS.

### 13:16 UTC (real clock; the entries "13:20" and "13:45" above were written at about 13:02 and 13:12) — commits rebuilt; CANDIDATE FINAL TIPS (gates not yet run on them)

- P9a `feat/015-topology-filter-rank-verify-impl-p9a-order-retry` = **`188a426f9`** (5 commits on `1a520955f`:
  `85d3e7223`, `d52e23894`, `e537c05e4`, `8ff897968`, `188a426f9`); tree = `wip/015-p9a-20261130g`.
- P9c `…p9c-retry-prechecks` = **`c3bef561a`** (3 commits on `188a426f9`: `f3d8a5eee`, `bf6fe65b5`, `c3bef561a`); tree =
  `wip/015-p9c-20261130f`.
- P9b `…p9b-subgroup-kinds` = **`e39182339`** (5 commits on `c3bef561a`: `8234bd8ba`, `26f8aea49`, `4ee3b19bf`,
  `d7d736063`, `e39182339`); tree = `wip/015-p9b-20261130d`.
- 13 commits, each with sign-off and the Copilot trailer, no `wip:`/`fixup!`. Messages: `.015-p9-scratch/msg/final/`
  (P9a, P9c) and `msg/p9b/` (P9b).
- Old gate and forced-on logs moved to `evidence/p9/before-second-pass/` and `evidence/p9b/before-second-pass/`.
- Next (one after the other): gates P9a → P9c → P9b (`tools/gates.sh`, ≈ 12 min each), extra gates, forced-on ×3,
  mutation rows for the changed lines, the bisection experiment; meanwhile evidence files and reports.
- 13:26 UTC: **gates P9a `1a520955f..188a426f9`: all ok** (`evidence/p9/gates-p9a.log`: per commit build/vet/tests,
  race suite, race+shuffle, lint, verify; `gates-p9a-extra.log`: metrics/conf per commit, gofmt, build of pkg and cmd,
  vet). Running: `.015-p9-scratch/scripts/final-gates.sh` (shell `final-gates`, log `out/final-gates.log`): gates P9c →
  extra → gates P9b → extra → forced-on P9a, P9c, P9b.
- Prepared, to run after it (one after the other): `scripts/post-gates.sh` (off-path dumps ×3 and the complete
  retry-dumps on the final trees; mutation rows of the changed lines: `mut/changed-p9{a,c,b}-s3.json`, 9 / 17 / 32
  mutations, lists `mut/mutations-p9{a,c,b}-s3.json` validated against the final tips, N13 = the placement restore),
  then `scripts/variant.sh` (experiment G2: `variant/order_retry.go`; the analyst's family `kinds` with its harness for
  P9c, P9b and the variant, and my families variant against P9b) and `scripts/variant-analyse.py out/variant`.
- Written so far: evidence `differential/on-off-p9{a,c}-second-pass.txt`, `evidence/p9b/differential/on-off-p9b.txt`,
  nominated reruns appended to the two retry-dump files, `evidence/p9b/harness/` (+ README), `evidence/p9b/review/tie.py`;
  report drafts in `.015-p9-scratch/report/` (`p9-section15.md`, `p9-section16.md`, `p9b-section13.md`,
  `p9b-section14.md`); D9 corrected in `subagents/p9-implementer-report.md` §3.
- 13:45 UTC: **gates P9c `188a426f9..c3bef561a`: all ok** (`evidence/p9/gates-p9c.log`, `gates-p9c-extra.log`);
  **gates P9b `c3bef561a..e39182339`: all ok** (`evidence/p9b/gates-p9b.log`: 5 commits × 8 packages ok, race suite 58
  ok / 0 FAIL, race+shuffle ok × 3, lint, verify). Running now: extra gates P9b, then the forced-on suites of the
  three tips (same script).
- 14:04 UTC: `final-gates.sh` done: extra gates P9b ok; forced-on suites of the three tips written
  (`evidence/p9/suite-forced-p9{a,c}-{1..4}.log`, `evidence/p9b/suite-forced-p9b-{1..4}.log`): 57 packages ok in every
  set, only `actions/allocate` fails, with the tests that assert the behaviour without a switch (summary:
  `.015-p9-scratch/scripts/forced-summary.py`).
- 14:05 UTC: started `scripts/post-gates.sh` (shell `post-gates`, log `out/post-gates.log`): off-path dumps ×3,
  retry-dumps ×2, mutation rows ×3. After it: `scripts/variant.sh`.
- 14:23 UTC: reruns on the final trees (`post-gates.sh`):
  - argument off, base against P9a / P9c / P9b: 14 chunks each (2,240 scenarios × 6 sets = 13,440 sessions) **byte
    identical** → `evidence/p9/differential/off-path-base-vs-p9{a,c}-final.txt`,
    `evidence/p9b/differential/off-path-base-vs-p9b.txt` (the old one moved to `before-regression-review/`).
  - P9c against P9a, all families with `nominated`: 18 chunks identical, the 2 `priority` chunks differ in the recorded
    HyperNode of a SubGroup and the messages that quote it only (the Recorder defect; 2 and 96 lines), no job placed by
    one tree only; task attempts 389,325 → 267,374 and 299,524 → 222,039 (nominated) →
    `evidence/p9/differential/p9c-against-p9a-final.txt`.
  - P9b against P9c, all families: 43 chunks identical, 4 `mixed` chunks differ: 4 lost / 1 gained / 2 on other nodes
    per set, as before → `evidence/p9b/differential/p9b-against-p9c-final.txt`.
  - mutation rows of the changed lines: running (P9a → P9c → P9b).
- 14:42 UTC: mutation rows of the changed lines on the final tips (`evidence/p9/mutation-check-p9{a,c}-changed.log`,
  `evidence/p9b/mutation-check-p9b-changed.log`; lists `mutations-p9{a,c,b}.json` regenerated, every `old` occurs once
  at the tip): P9a 9 of 9 noticed (incl. N13, the placement restore); P9c 17 rows: 15 noticed, **P31 and P32
  equivalent** (they did not compile as first written; rewritten, both survive, and reading shows why: a nomination
  that must lie inside the candidate is cleared by the search in a candidate that does not hold it — 
  `evidence/p9/review/p32-equivalent.txt`, with a row that was tried and not committed); P9b 32 rows: 31 noticed, P32
  equivalent. The old lists and full logs are in `before-second-pass/`.
- A row "the same job when the nominated SubGroup must fit a rack" was added to P9c, squashed (`46c751c41`) and
  **taken back**: it does not notice P32, and keeping it would have needed new gates. The P9c branch is at the gated
  `c3bef561a` again.
- 14:42 UTC: `scripts/variant.sh` running (shell `variant`, log `out/variant.log`, outputs `out/variant/`).
- 14:55 UTC: **experiment G2 done** (12 minutes of runs): `evidence/p9b/differential/variant-bisection.txt` and
  `variant-bisection.patch` (scratch code, not committed). Analyst's family `kinds` (9,600 sessions per tree; my runs
  reproduce its baseline: P9c 188, P9b 152): the variant places 156 — it recovers the 4 job-sessions of the doubling
  (seed 8, scenario 79), loses nothing that P9b places, trials 2,088 → 2,088, task attempts 304,274 → 304,313; the 32
  other losses (jobs of one kind, tried once) remain. My families (45,120 sessions): identical to P9b in all 47
  chunks, +60 task attempts in `kinds`. With the variant only the three "with kinds" rows of T5 change in the unit
  tests.
- All heavy runs of this round are done. Left: reports (P9 §15, §16 appended; P9b §13–§15 to append), FINAL TIPS
  block, cleanup of the scratch worktrees and directory, final message.

## FINAL TIPS FOR THE COORDINATOR

(14:58 UTC, 2026-11-30. Second pass of the code review F1–F4 and the behaviour/regression review G1–G7 are answered;
all three branches gated on these commits. Worktree `volcano-015-p9`; nothing pushed; every commit signed off, with the
Copilot trailer; no `wip:` / `fixup!` commit.)

| Branch | Tip | Commits |
|---|---|---|
| P9a `feat/015-topology-filter-rank-verify-impl-p9a-order-retry` | **`188a426f9`** | on `1a520955f`: `85d3e7223` metrics · `d52e23894` Recorder · `e537c05e4` the option · `8ff897968` benchmark · `188a426f9` docs |
| P9c `feat/015-topology-filter-rank-verify-impl-p9c-retry-prechecks` | **`c3bef561a`** | on `188a426f9`: `f3d8a5eee` metrics · `bf6fe65b5` the prechecks · `c3bef561a` docs |
| P9b `feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds` | **`e39182339`** | on `c3bef561a`: `8234bd8ba` framework declaration · `26f8aea49` plugin declarations · `4ee3b19bf` kinds and the rule · `d7d736063` benchmark · `e39182339` docs |

Reviewed tips, tagged: `review/015-p9a` `21618f104`, `review/015-p9a-2` `d942869d7`, `review/015-p9c` `079edaa8e`,
`review/015-p9b` `2c3ac7a5c`. The regression review read `dbaa872e8` / `4dd951947` / `8a9fab394`; **production code
changed once after those** (P9a: a failed retry now also puts back `task.JobAllocatedHyperNode`, found by my new
`nominated` on/off family; P9c and P9b inherit it); everything after that is tests and documentation.

What ran on the final tips (or on trees with the same production code — the files say which):

- Gates ×3 (`tools/gates.sh`): all ok — per commit build/vet/tests, race suite 58 ok / 0 FAIL, race+shuffle, lint,
  verify; extra gates ok. `evidence/p9/gates-p9{a,c}.log`, `evidence/p9b/gates-p9b.log` (+ `-extra`).
- Forced-on ×3 × 4 sets: 57 packages ok, only `actions/allocate` fails, with tests that assert the behaviour without
  a switch; in addition to before only my two new tests of that kind.
- Argument off against `1a520955f`: 13,440 sessions per tree byte-identical (P9a, P9c, P9b).
- On against off: 0 problems (P9a 15 + 5 runs, P9c 11 + 9, P9b 24; 800 scenarios × 6 sets each), incl. the new
  `nominated` families.
- P9c against P9a: same jobs on the same nodes (19,200 sessions; 2 chunks differ in the recorded HyperNode only: the
  Recorder defect); P9b against P9c: 43 of 47 chunks identical, 4 jobs lost / 1 gained / 2 on other nodes per set in
  the `mixed` family.
- Mutation rows of the changed lines: P9a 9/9 noticed; P9c 15 noticed + P31, P32 equivalent; P9b 31 noticed + P32
  equivalent.
- Experiment G2 (bisection, scratch only): recovers the 4 job-sessions of the doubling in the analyst's family (152 →
  156 of P9c's 188), loses nothing, +0.013 % task attempts; the 32 losses of the other mechanism remain.

Reports: `subagents/p9-implementer-report.md` (§15 second pass, §16 regression review),
`subagents/p9b-implementer-report.md` (§13 second pass, §14 regression review, §15 variant).

Open points for the coordinator / the user:

1. The Recorder defect (`evidence/p9/recorder-stale-decision/README.md`): not fixed, as decided.
2. Known limit of kinds: two mechanisms, both documented and pinned (T5 new). Two refinements for the user to decide:
   the bisection (measured, cheap, closes the smaller part) and "only SubGroups whose pods are all the same are
   interchangeable" (not built; aims at the larger part).
3. A SubGroup of one pod loses its nomination in the first trial that allocates its pod (in `1a520955f`).
4. Not covered: mutations R2 and P11. Not added: T13. Not rerun by me: the analyst's cost test behind D7.
5. `metrics` and `plugins/proportion` tests both listen on port 8081 (before P9).
6. The row counts of T7–T9: written with the job cache of the scheduler (T9 on P9a, T8 on P9c, T7 on P9b). With the
   fit bound the pod left of a job the retry placed is not recorded with its node (P9a: job uncacheable; P9c:
   rejection without hint key) — the safe direction, described in `p9-implementer-report.md` §16.2.

Cleanup (14:59 UTC): the scratch worktrees `.015-p9-scratch/{base,gates,tip}` removed with `git worktree remove`, the
scratch directory deleted (harness, scripts, the variant's patch and the run logs are under `evidence/p9b/`);
`volcano-015-p9` is clean on the three branches and left on the P9b branch; the `review/015-*` tags and the other
worktrees were not touched; the `wip/015-p9{a,c,b}-*` tags are kept (they hold the trees the evidence files name —
`.015-p5-scratch/base` of another agent is at one of them, `35370f0ce`, which has the production code of
`e39182339` and older tests and documentation).
