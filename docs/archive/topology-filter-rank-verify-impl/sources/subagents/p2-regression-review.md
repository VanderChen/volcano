# P2 behaviour and regression report — `deterministicTieBreakEnable`

Subagent: `p2-regression-review` (general-purpose), role: customer behaviour and regression analyst.
Reviewed: `9723e8291..c610f0e5e` (the first version of the P2 commits). The report below is the
subagent's final message, unedited except for this header. Dispositions are in `PROPOSAL_COMMIT.md` §6.2.

Evidence tags: **[S]** static reading, **[T]** test result, **[K]** only observable on a cluster and not verified by the subagent. Paths are relative to `volcano-015/`; `allocate.go` and `tie_break.go` are in `pkg/scheduler/actions/allocate/`.

The subagent put its probe files in `<workspace>/.vc015-regress-p2-scratch/` rather than `/tmp`, because its run constraints forbid writing to `/tmp`. They were injected with `go test -overlay`, the directory is deleted, and `git -C volcano-015 status --short` prints nothing. No benchmarks were run.

## Summary verdict

**Ship with changes.** No must-fix. With the key absent or off, the code path at all three places is the base code behind one boolean test. With the option on, the tied set, the returned score and the errors match the base helpers, with one exception: the job level can return a candidate scored `-Inf` where base returns an error. That needs a one-line guard. The user doc also overstates "same input gives the same placement" and should name the limits. The Kind plan shows the round mechanism at node level but neither determinism nor the two HyperNode-level sites; one added scenario and one added step are suggested.

## Before/after matrix

| Area | Base `2006640ed` | Option off / absent | Option on | Intended or regression | Evidence |
|---|---|---|---|---|---|
| Config key | Only `predicateErrorCacheEnable` | New key ignored when absent | `deterministicTieBreakEnable` under `configurations[name=allocate].arguments` (`conf/constants.go:22-24`, `allocate.go:157`) | Intended | [S] |
| Value parsing | — | — | See F4: unquoted `true/True/TRUE/yes/on/y` and quoted `"true"/"1"/"t"` turn it on; `1`, `1.0`, `"yes"`, `"on"`, `~`, `""` leave it off | Intended; `1` vs `"1"` is a pre-existing `GetBool` quirk | [S] `framework/arguments.go:82-108`, `scheduler/util.go:30,58`; [T] probe |
| Unparsable value | Existing key keeps its last value | Same for the existing key | New key falls to `false`, with a warning every session | Intended (fail-safe) | [S] `allocate.go:156-157`; [T] probe |
| Mistyped key, wrong case, wrong action | Ignored silently | Same | Off, no log | Pre-existing pattern | [S] `arguments.go:87-90,150-158`; [T] probe |
| Interaction with `predicateErrorCacheEnable` | Sticky | Unchanged | Independent | No change | [S] `allocate.go:152`; [T] `TestParseArgs`, probe |
| Hot reload | Conf copied per `runOnce`, parsed per `Execute` | Same | Takes effect in the first session after the file changes; removing the key or the whole `configurations` entry turns it off | Intended | [S] `scheduler.go:143-147,155,162-166,228-254`, `framework/framework.go:67`, `allocate.go:168`; [T] `TestParseArgs` step 3, probe |
| Leader change / restart | No state | No state | Rounds are in memory only; the process exits on lost leadership, so every job restarts at round 0 | Intended (design §4.3.8), acceptable, see F5 | [S] `cmd/scheduler/app/server.go:146-147`, `actions/factory.go:37` |
| Job-level HyperNode choice | First maximum in Go map order | Identical code path | Smallest tie key among exact maxima | Intended | [S] `allocate.go:768-789`; [T] `TestAllocateTieBreak` |
| Job-level, all scores `-Inf` | Error `no solution found` | Same | May return a candidate | **Regression (minor), F1** | [S] `allocate.go:779`; [T] probe |
| SubJob-level HyperNode choice | `util.SelectBestHyperNodeAndScore` | Same call (`allocate.go:815`) | `selectBestByTieKey`: same tied slice, same score, same empty / `-Inf` / NaN results | Intended | [S] `tie_break.go:145-168` vs `util/scheduler_helper.go:213-228`; [T] probe, `TestSelectBestByTieKey` |
| Node choice | `ssn.BestNodeFn`, else `util.SelectBestNodeAndScore` | Same call (`allocate.go:1290`) | Plugin's node first; tie key only when it returns nil; a single candidate bypasses both (`allocate.go:1279-1280`) | Intended | [S] `allocate.go:1284-1292`, `util/scheduler_helper.go:195-210` |
| Other actions | Random ties | Unchanged | Unchanged: backfill and the gang-preempt simulation still call the util helpers | Intended ("only allocate") | [S] `backfill/backfill.go:108`, `actions/utils/simulate.go:360`; no file under `pkg/scheduler/util` is in the diff |
| Nominated node / HyperNode | Fast path, no tie | Unchanged | Unchanged; neither path calls a selection helper | No change | [S] `allocate.go:833-895,1079-1085` |
| Logs | — | No new line at any level | V(3) one line when the option changes; V(4) one line per job pop with `tieRound`; a warning per session for an unparsable value | Intended | [S] `allocate.go:158-160,422-425` |
| Metrics, events, PodGroup conditions | — | No change | No change | — | [S] none in the diff |
| CPU | — | One branch per pop and per selection | One map lookup and one 64-bit hash per tied candidate; 0 allocations | Intended | [S]; [T] probe (`AllocsPerRun` = 0 for off and on); benchmark numbers are the coordinator's |
| Memory | — | `tieRounds` is nil | One small entry per job allocate has popped, pruned when the PodGroup or its queue is gone | Intended | [S] `allocate.go:193-202`, `tie_break.go:67-73`, `cache/cache.go:1716-1728` |
| Spreading | Uniform random | Same | Uniform by hash; no bias toward names; levels of one job independent | Intended | [T] probe (below) |
| Retry after failure | New random draw each session | Same | New order each session the job is popped; counted once per session | Intended | [S] `tie_break.go:46-56`; [T] `TestAllocateTieBreakAdvancesRounds`, probe |
| Downgrade | — | — | Old binary ignores the key; nothing is persisted | Safe | [S] `arguments.go:87-90` |

## Findings

### F1 — should-fix (code, one line): job level can return a `-Inf` candidate where base errors

- **Evidence [S]:** `allocate.go:779`. With `bestHyperNode == ""` and `score == highestScore == -Inf`, `order.less(hyperNode, "")` can be true. Base never selects a `-Inf` score and returns `no solution found for job` (`allocate.go:784-786`).
- **Evidence [T]:** probe with one candidate scored `-Inf`, 200 names. Off: error 200/200. On: candidate returned 162/200.
- **Reach:** no in-tree plugin returns `-Inf`; only an out-of-tree `HyperNodeOrderFn` could. The SubJob and node levels behave like base here.
- **Disposition:** add `bestHyperNode != ""` to the `else if`, plus one table row asserting the error in both modes.

### F2 — should-fix (doc): "The same input then gives the same placement" needs its limits

`docs/user-guide/how_to_configure_scheduler.md:126`. All [S]:

- The input includes the number of earlier attempts, which depends on timing and restarts at 0 on scheduler restart or an off/on toggle (`allocate.go:193-202`).
- A scope with more nodes than `--minimum-feasible-nodes` (default 100) is sampled from a process-wide cursor, so the tied set itself differs between runs (`util/predicate_helper.go:82,120-127,150-151`, `cmd/scheduler/app/options/options.go:197`).
- The unit is the pod UID at node level but `namespace/PodGroup-name` at HyperNode level (see F3).
- "Next session" (line 109) is after the kubelet has synced the ConfigMap into the pod.

Disposition: two or three sentences in the table row; no code.

### F3 — note, decision for the coordinator/user: a re-created PodGroup with the same name repeats its first HyperNode choice

- **Evidence [S]:** `api.JobID` is `namespace/group-name` (`api/job_info.go:183-191`). The default SubJob ID equals it (`:1474-1476`) and SubGroup IDs derive from it (`api/sub_job_info.go:229-236`). A new PodGroup UID resets the round to 0 by design (`tie_break.go:48-50`).
- **Who is affected:** PodGroups with a fixed name — user-created ones, and operators that name the PodGroup after the job. Volcano Jobs and auto-created PodGroups are not, because their names embed a UID (`controllers/job/job_controller_util.go:114`, `controllers/podgroup/pg_controller_handler.go:76,129`).
- **Customer effect:** "delete and resubmit to land on another rack" works in base and stops working for these jobs while the racks tie. Node choices still change because pods get new UIDs.
- **Disposition:** accept and document (it is the reproducibility the option promises), or use the PodGroup UID as the unit. Not to be changed in P2 without the user's decision.

### F4 — note: value parsing

- **Evidence [T]:** probe through the real decode (yaml.v2 into `conf.SchedulerConfiguration`) and `parseArguments`:
  - On: unquoted `true`, `True`, `TRUE`, `yes`, `on`, `y`; quoted `"true"`, `"True"`, `"1"`, `"t"`.
  - Off with a `Could not parse argument` warning: `1`, `0`, `1.0`, `~`, `"yes"`, `"on"`, `""`, `enabled`, `[true]`.
- The warning has no verbosity level and repeats every session (`arguments.go:97,103`); this is pre-existing for the other key.
- A previous `true` followed by an unparsable value gives `false`. Two `allocate` entries: the first wins.
- **Disposition:** optional — add two `TestParseArgs` steps (unparsable value after on → off; string `"true"` → on).

### F5 — note: rounds restart at 0 after restart, leader change or off/on

- A job at round r replays choices 0..r-1. Cost is at most r extra sessions; base has no such replay.
- It can only starve a job if the scheduler restarts more often than the job needs rounds.
- Considered acceptable: it is in design §4.3.8, and persisting rounds would add API writes.
- **Disposition:** mention in the doc (part of F2).

### F6 — note: starvation and livelock analysis found nothing

- **Round advances [S]:** it advances in every session in which the job is popped, whatever the outcome (`allocate.go:421-425`). Failure, pipelined-only and bind failure are all covered, because a rejected binding returns the pod to pending (`cache/cache.go:1125-1137`) and the retry is in a later session.
- **Popped twice [S]:** elastic jobs are pushed back and popped again in the same session (`allocate.go:441-443,476-478`); the round is counted once (`tie_break.go:52-55`). A job is in only one of the nominated and regular phases (`allocate.go:263-273`).
- **Popped twice [T]:** probe with minMember 1, three pods that fit and one that never fits: 3 placements per session, round 0, 1, 2, 3 over four sessions.
- **Never popped [S]:** pending phase, invalid job, unschedulable-cache skip, missing queue, HyperNodes not ready, empty worksheet, overused queue (`allocate.go:218-260,410-413`). The round stays, which is correct because nothing was tried.
- **Key quality [T]:** probe over 200,000 samples per set, k = 2, 3, 4, 8, 100. All chi-square values are below the p=0.001 critical value, for pod-UID units, for job-name units and for the rounds of one unit. Consecutive rounds agree at 1/k. Job-level against SubGroup-level choice, and two SubGroups of one job, are independent.
- **Sessions to success [T]:** avoid 1 of 2: mean 2.00, worst 16 in 100,000, more than 12 in 0.025%. Avoid 1 of 3: mean 1.50, worst 11. This matches a random draw.
- **One real difference [S]:** base can draw again within one session when a higher gradient re-evaluates the same task; with the option on, the same unit and round give the same order until the next session. Design §4.3.8 measured the effect.
- **Test brittleness:** `maxCycles = 12` in `TestAllocateTieBreakAdvancesRounds` holds for the current job names; renaming them has under 1% chance of breaking it.

### F7 — note: observability

- The round is visible only at V(4) (`allocate.go:424`); the chart default is V(3) (`installer/helm/chart/volcano/values.yaml:257`).
- At V(3) there is only the "options changed" line. A mistyped key gives no signal.
- The log gives unit and round but not the tied set, so a placement can be checked but not fully explained.
- Metric, event and decision record belong to P5. The round must stay out of PodGroup condition text, or status would be rewritten every session.
- Nothing required in P2.

### F8 — note: how often ties occur

All [S]:

- **Node level, frequent with default plugins:** `nodeorder` map scores are floored to integers (`util/scheduler_helper.go:99`), and empty or homogeneous nodes are exactly equal.
- **`binpack`, `usage`:** continuous scores, so ties only on identical load.
- **`task-topology`, NUMA, `network-topology-aware`:** integer or tier-based scores, so ties are common.
- **`BestNodeFn`:** no in-tree plugin registers one (grep of `pkg/scheduler/plugins`).
- **Soft sharding:** the key works inside each of the four candidate groups (`allocate.go:1263-1266`).
- **DRA, multiple queues, predicate error cache:** no interaction; the cache lives per `allocateResourcesForTasks` call (`allocate.go:1017`).

### F9 — note: `TestAllocateTieBreakSpreadsTasks` is weak

It asserts more than one of 8 nodes is used by 16 tasks (`tie_break_test.go:341`). A key biased toward two nodes would pass. Optional: assert at least 4.

## Coverage map

Suites the subagent ran at `c610f0e5e`: `./pkg/scheduler/actions/allocate/` (ok, 33.9s), `util`, `actions/backfill`, `actions/utils`, `framework`, `pkg/scheduler` (all ok). The `-race` run, the forced-on suite and the mutation check are the coordinator's evidence.

| Risk | In-repo test | Gap / proposal |
|---|---|---|
| Off stays random at all three levels | `TestAllocateTieBreak/*/deterministic=false` | — |
| Off: search, events, fit errors unchanged | P1 pins `TestAllocateForJobCallbacks`, `…FitErrors`, `…SubGroupScores`, `…WithoutJobReadyPlugin` | — |
| On: one outcome per input, three levels | `TestAllocateTieBreak/*/deterministic=true` | — |
| Same tied set, score and empty result as the helpers | `TestSelectBestByTieKey` | **Job level `-Inf` (F1):** add row `{h: -Inf}` → error, on and off |
| Units spread | `TestTieOrder`, `TestAllocateTieBreakSpreadsTasks` | Weak (F9); optional |
| Round makes a stuck job succeed | `TestAllocateTieBreakAdvancesRounds` (SubGroup and node) | Job-level scenario absent; same mechanism, not needed |
| Once per session, reset on new PodGroup, prune | `TestTieRounds`, `TestTieRoundsPrune`, `TestAllocateTieRoundsLifecycle` | Elastic job in a real session is only in the probe; optional |
| Key removed → off; on → off → on | `TestParseArgs` step 3, `TestAllocateTieRoundsLifecycle` | — |
| Non-bool values | none | Two `TestParseArgs` steps (F4); cheap, worth having |
| Bind failure → another node | none | Kind K27; no unit test needed |
| Backfill and simulation unaffected | Structural: no shared file changed | — |
| Scopes over 100 nodes | none | Known limit; document (F2) |
| `BestNodeFn` precedence | none | Not needed |

## Items for Kind

**K14** (2-pod gang, node tie under contention)
- **Shows:** a failed gang gets another order next session and schedules; the V(4) round log.
- **Pass, all three configurations:** every job reaches 2/2 Running.
- **Pass, option on:** `highest-tie-round == sessions-tried − 1`.
- **Pass, base and off:** no `tieRound=` and no `Search options` line.
- **Fail:** an on-run job times out while `tieRound` grows, or `tieRound` stays 0 across sessions.
- **Validity:** at least one on-run job must need 2 or more sessions. All 6 succeeding first time has probability 1/64; if so, rerun with `K14_JOBS=12`.
- **Cannot show:** determinism (each job has new pod UIDs), off equal to base beyond a rough distribution, or anything at HyperNode level.

**K27** (Deployment, three tied nodes, bindings to one rejected)
- **Shows:** allocation succeeds, binding fails, the round advances, the pod lands elsewhere.
- **Pass:** every scale step reaches all-Running; 0 pods on the denied node.
- **Validity:** the on run needs at least one rejected binding and a highest tie round of 1 or more. With 6 replicas there is a 9% chance of no rejection; use `K27_REPLICAS=12` if so.
- **Cannot show:** behaviour with scoring plugins (the denied node would win on score in every configuration), determinism, HyperNode level.

**Toggle** (`toggle.sh`)
- **Pass:** scheduler pod UID and restart count unchanged.
- **Pass:** `deterministicTieBreak=true/false` logged after each ConfigMap change; allow up to about 2 minutes for the kubelet sync.
- **Pass:** no `tieRound=` lines while off, and after re-enabling the pending job's rounds start again at 0.

**Suggested additions (two)**
1. **Determinism at HyperNode level.** Neither property is otherwise seen on a cluster.
   - Setup: add `network-topology-aware`, four tier-1 HyperNodes with one worker each, and a directly created PodGroup with a fixed name (hard topology, tier 1) plus one pod carrying the `scheduling.k8s.io/group-name` annotation. A Volcano Job will not do, because its PodGroup name embeds the Job UID.
   - Run: create and delete it 8 times.
   - Pass: on gives the same rack 8 times; base and off give at least 2 racks. If base shows only one rack, the racks do not tie and the scenario is invalid.
   - This also shows F3 to the user.
2. **Restart step in `toggle.sh`.** With the option on and the `stuck` job pending, run `kubectl rollout restart`. Pass: the first sessions of the new pod log `tieRound=0` and counting resumes. This closes the open item on rounds after a leader change. Optionally add a step with value `1` and expect the parse warning and `deterministicTieBreak=false`.

## Unverified risks

- **[K]** Everything in "Items for Kind": bind-failure recovery, ConfigMap reload timing, restart behaviour, log volume at V(4) on a busy cluster.
- **[K]** Off-path performance on a real cluster; only zero allocations were shown, and the benchmark comparison is the coordinator's.
- **Unschedulable-job cache** (alpha, default off, `pkg/features/volcano_features.go:83`): a skipped job is not popped, so "another order each session" becomes "each wake-up". Base has the same wait; not tested.
- **Scopes over 100 nodes:** sampling makes placements non-reproducible with the option on; schedulability there is not tested in either mode.
- **Out-of-tree plugins** returning `-Inf` or NaN HyperNode scores (F1), or implementing `BestNodeFn`.
- **Sessions to success** in multi-tier searches compared with base's repeated draws within a session: only the design's 16-job measurement exists.
- **PodGroup status write frequency and event aggregation** for a long-pending job with real per-job rounds: expected equal to base, not measured.
- **`pkg/agentscheduler`:** not analysed beyond confirming the shared `util` helpers are untouched.

---

# Round 2 — final recheck against `2fe52e5de`, `b2b68d08e` and the Kind evidence

Read-only: the subagent ran no tests and changed no file. Its final message, unedited:

Nothing blocks treating P2 as verified on the code and Kind evidence. Two conditions remain before closing the phase: the off-path benchmark result, which I have not seen, and the P2 section of `PROPOSAL_COMMIT.md`, which does not exist yet.

## 1. Dispositions against the final diff

- **F1 (`-Inf` at job level): confirmed.** `allocate.go:779` now requires `bestHyperNode != ""`. The row at `tie_break_test.go:288` expects an error in both modes, and mutation M18 fails on it.
- **F2 + F5 (docs): confirmed.** The notes at `how_to_configure_scheduler.md:129` cover all four limits: attempt count, unit identity, reset on restart or turn-off, and sampling above `--minimum-feasible-nodes`. Line 109 now says "after the scheduler has loaded the changed configuration", and line 123 says "cannot be read as a boolean". The commit message of `2fe52e5de` matches.
- **F3 (fixed-name PodGroup repeats its HyperNode choice): confirmed as documented and shown on Kind.** I cannot confirm from the files that it was reported to the user; `PROPOSAL_COMMIT.md` has no P2 entry. The tie key is in design §4.3.8, not §4.2.
- **F4: confirmed.** `allocate_test.go:110` sets the value `1` after the option was on and expects the default; M21 fails on it. Leaving the string `"true"` unpinned is reasonable.
- **F7: agreed**, nothing in P2.
- **F9 and review gaps: confirmed, with one small overstatement.** `TestAllocateTieBreakSpreadsTasks` now has the one-job/16-task case and asserts at least 4 of 8 nodes. `TestSelectBestHyperNodeForJob` pins unit, round, tied set and highest-score-only (M16, M17, M22). `TestSelectBestHyperNodeForSubJob` pins unit and round (M15, M19), but its candidates all tie. Highest-score-only for that site is pinned in `TestSelectBestByTieKey` on the helper, not at the call site. Not blocking.
- **Production code otherwise unchanged:** `tie_break.go`, `conf` and `util` are identical to the version I analysed; `allocate.go` differs by that one line.

## 2. Kind scenarios

The changed image was built from `b2b68d08e` at 18:31:31, after the commits at 18:31:17. The binary sha256 in the pod equals the local image in every run: `b13a44cf…` for off and on, `4db23e3c…` for base. The base binary does not contain the key.

| Scenario | base | off | on | Numbers relied on |
|---|---|---|---|---|
| K14 (gang, node tie) | pass | pass | pass, valid | 10/10 jobs reached 2/2 Running in each run (2–4 s, 2–7 s, 2–9 s). Sessions tried: 15, 18, 25 in total; worst 2, 5, 8. On: `highest-tie-round = sessions-tried − 1` for all 10 jobs; 25 `tieRound=` lines for 25 sessions, consecutive at 1 s. Four on-run jobs needed 2 or more sessions. `tieRound=` lines in base and off: 0. |
| K27 (rejected bindings) | pass | pass | pass, valid | All 9 scale steps reached all-Running (2–4 s, 1–3 s, 1–4 s). Pods on the denied node: 0, 0, 0. Rejected bindings: 5, 4, 5. On: highest tie round 13, which equals 9 first attempts + 5 retries − 1. One pod was rejected in three consecutive sessions and then placed elsewhere. |
| HyperNode determinism | pass, valid | pass | pass | Racks used in 8 submissions: base 4/1/3 (rack-0/1/2), off 6/1/1 (rack-0/1/3), on 8 × rack-3 with `tieRound=0` every time. Requests are equal on all four workers. Off and on ran back to back on the same cluster state. |
| Toggle, restart, non-boolean | — | — | pass | Same pod UID `076cae66…`, restarts 0 across four ConfigMap changes. Change logged after 5, 53, 62, 75 s. No rounds while off; rounds 0…9 after each re-enable. Value `1`: warning at `arguments.go:103` plus `deterministicTieBreak=false`, after the rounds had reached 69. Restart: new pod UID `915935c6…`, rounds 0…8, job still pending. |

What the files cannot support, or what looks odd:

- **Speed parity is not shown.** Ten jobs per run give means of 1.5, 1.8 and 2.5 sessions with a standard error near 0.45. Base never needing more than 2 sessions is luck (about 6%). The parity claim rests on my earlier hash probe, not on Kind.
- **"No `Search options` line in base/off" cannot be checked.** The saved logs are filtered excerpts. Off is supported instead by 0 `tieRound=` lines at V(4) against 25 in the on run.
- **The HyperNode scenario reaches only the job-level site.** There are four dry-run placements per submission, one node per rack and one SubGroup-level candidate. A SubGroup-level tie was not seen on the cluster.
- **Base and off lean to rack-0 (10 of 16).** That is base's map-order choice, not a P2 effect; 8 submissions cannot quantify it.
- **Toggle shows the option state and the rounds, not a placement change at a hot toggle.** Every placement comparison followed a rollout restart. The same flag drives both, so I do not consider this a gap that needs another run.
- **`k14-podgroups.txt` shows `Inqueue` for 5, 2 and 4 jobs.** This is status lag at sampling time and is in base too; the pass check was pods Running.
- **`subagents/p2-code-review.md` points to `PROPOSAL_COMMIT.md` §6.2, which is not there.** (Written after this round.)

## 3. Remaining unverified risks

- SubGroup-level tie on a real cluster (unit tests only).
- Scopes above 100 nodes: placement and schedulability under sampling, on or off.
- Ties under real node scoring (`nodeorder`, `binpack`); the Kind configurations had no node-scoring plugin.
- Leader failover with two replicas; only a single-replica restart was shown, though the mechanism is the same.
- Unschedulable-job cache gate (alpha, off by default) combined with rounds.
- Sessions-to-success against base in multi-tier searches, where base can redraw within a session.
- Out-of-tree `BestNodeFn` or `HyperNodeOrderFn` plugins.
- PodGroup status write frequency for long-pending jobs with the option on.
- Final-tree test, `-race`, lint and `make verify` results are the coordinator's and the reviewer's; the subagent ran nothing this round.
