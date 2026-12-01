<!-- 子代理 p9-regression-analyst 的报告，逐字保存。 -->

# P9 (P9a, P9c, P9b) — customer behaviour and regression analysis

Role: customer behaviour and regression analyst (AGENTS.md, "Required Subagent Participation", item 4). I did not write
or change the code of P9. The only files I wrote are this report and `evidence/p9/regression-review/`. No Kind, no
docker, no benchmark, no linter, no `-race` suite, no mutation run. Nothing was committed, pushed, tagged or stashed.

Paths: T = `issues/features/015-topology-filter-rank-verify-impl-IP/`; E = `T/evidence/p9/regression-review/`.
`file:line` references are to `8a9fab394` unless a commit is named. "The retry" is what `subJobOrderRetryEnable` adds.

## 0. Commits analysed

**The three branches moved while I worked** (rebuilt 11:08–11:13 UTC, the "second pass" after the second code
review). I analysed both sets; the second set is the one the branches pointed at when I finished (checked 12:06 UTC).

| | Before | P9a | P9c | P9b |
|---|---|---|---|---|
| First set (tips at 10:07 UTC) | `1a520955f` | `d942869d7` | `079edaa8e` | `2c3ac7a5c` |
| Second set (tips at 11:26 and at 12:06 UTC) | `1a520955f` | `dbaa872e8` | `4dd951947` | `8a9fab394` — **three `wip(p9b)` commits on top, not final** |

- Second against first: production code changed in `order_retry.go`, `order_retry_kinds.go`, `order_retry_prechecks.go`,
  `framework/session_plugins.go`, `api/types.go`, `plugins/gang`, `plugins/sla`, and the user guide (review findings
  S2-1 … S2-4).
- **In my scenarios the two sets behave identically**: all 150 single-session dump files (144,000 sessions) and all 48
  multi-session files of P9b (43,200 sessions) of the second set are byte-identical to those of the first set, tree by
  tree and arm by arm; so are the cache cases, the cost constructions and the log checksums. Every number below
  therefore holds for both sets, and I name the set only where it matters. What the second pass changed (leftover pods
  of two SubGroups out of turn, nominated SubGroups in the prechecks, the order of the pods in a kind, plugins that
  decide without filtering) is not reached by my generator; it has the implementer's rows only.
- If the P9b tip moves again, sections 3–5 need the reruns of section 10 (about 35 minutes).

## 1. Verdict

**No regression against `1a520955f` was found, with the argument off or on, for the job that is searched.** With the
argument off the scheduler is byte-identical in everything I can observe from a session (two disclosed, harmless
surface differences: one more key in one log line, one more metric series with the value 0). With the argument on, a
job the search places is placed identically and never enters the retry; a job that stays unplaced leaves the same
state, messages, events and writes, session after session; no illegal placement occurred in the 144,000 single sessions
and the 48,600 sessions of runs of five that I checked with the argument.

**What changes for customers who turn the argument on, and needs an explicit acceptance** (section 6): jobs handled
after a job the retry places can lose their place, also to a job that only waits (R1); the retry with kinds (P9b)
misses about a fifth of the placements that the retry without kinds finds where SubGroups of a kind are common, by a
second mechanism that the user guide does not describe (R2); with a plugin that does not declare (`deviceshare` among
them) P9b costs what P9c costs; a pre-existing defect of the Recorder is reached three times as often per placed job.

**Not verified, and blocking `DONE` under AGENTS.md**: P9b has no Kind run, and the Kind run of P9a/P9c was made on
the first set of commits.

Regressions in the strict sense of the brief ("worked before and does not now, or a risk the feature adds to jobs
that do not use it"): **one, R1, low to medium, opt-in and documented in part.** Everything else is intended, or
accepted-if-documented with the documentation gaps of section 7.

## 2. Before / after matrix

"Before" = `1a520955f` with the same other switches. S = static analysis, T = tests I ran, K = Kind (cited, P9a/P9c
of the first set only). Classifications: **intended** (brief / design / user guide say so), **accepted-if-documented**,
**regression**, **pre-existing**.

| # | Aspect | Before | After, argument off | After, argument on | Classification, evidence |
|---|---|---|---|---|---|
| 1 | Argument, default | no such key; an unknown key is ignored | `subJobOrderRetryEnable` read at every `Execute` into fresh options, default off | on: boolean `true`, or a string `strconv.ParseBool` accepts | intended. S `allocate.go:200,219`; T `1a520955f` given the key = without it in 14,400 sessions; K O5 (`base-key`) |
| 2 | Invalid value, key removed, reload | — | a value that is no boolean → warning `Could not parse argument` in every session, treated as off (as for every argument); key removed → off at the next session; no restart needed | same | intended (existing behaviour of `GetBool`). S `framework/arguments.go:82`; K `toggle` (read 28–62 s after the ConfigMap change, same pod, 0 restarts) |
| 3 | Other switches | — | — | works with each and with all; `subGroupJobRankVerifyEnable` only changes the order of the candidates within a tier; the usable region and the queue's node filter bound the nodes of every trial | intended. T 4 argument sets × 4 families, 0 violations; K `on`, `on-all`, `ur` |
| 4 | A job the search places (bound or waiting) | placed | identical | **identical**: class, nodes, messages, task and pod state, HyperNodes recorded, cache record; no retry line; callback counts equal | intended. T 22,166 to 22,174 bound + 1,718 waiting jobs per tree, 0 differences (§5.2 b) |
| 5 | A job the search places nowhere | unplaced | identical | placed by another order when the rule finds one: 491 bound + 114 waiting of 13,168 such jobs (P9b); otherwise unplaced | intended; 114 waiting = decision B1 |
| 6 | Other jobs of the session | — | identical | after a job the retry places: 106 jobs lose their place (26 of them to a job that only waits), 18 go from bound to waiting, 70 are placed elsewhere, in 605 sessions of 24,000 (P9b). After a retry that places nothing: identical | bound case intended and documented; **waiting case = R1** |
| 7 | Later sessions | — | identical | identical when the retry placed nothing (also across a scheduler restart, also after the argument is switched off) | intended. T §5.2 c |
| 8 | Messages, conditions, events of a job that stays unplaced | text of the search | identical | identical, session after session, without the unschedulable job cache. **With the cache the texts differ by design** (cached → short text; tried again → never cached → detailed text) | intended; doc gap D3. T §5.2 c; K K5, O6 |
| 9 | A job the retry places: status, annotation | — | — | reports like a job the search places; pods left report the reasons of the kept trial; the PodGroup annotation is the candidate of the kept trial | intended. T (no reference to compare with; legality only); K K4, `pvc` |
| 10 | Writes to the API server for a pending job | condition written once, then nothing | identical | identical: same pod status writes, PodGroup writes and events in every session | intended. T 10,505 sessions; K K5 (0 PodGroup and 0 pod updates in 20 sessions, all configurations) |
| 11 | Unschedulable job cache (feature gate, default off) | record of the search | identical | tried again and unplaced → not cached; no trial → the record of the search; candidate left out for its resources → record completed with a key-less resource rejection; placed → normal rule. Never sleeps longer than without the argument | intended; D3. T §5.2 d; K K33, k33c, K39 (P9a/P9c) |
| 12 | Restart, switch off, rollback | — | — | no state of the retry survives a session; pods left of a job the retry placed are searched as for any job; `2006640ed` ignores the key | intended. T restart arm, `onoff` arm; K `toggle`, `redo`, O5 |
| 13 | Session time for a pending job | 1 search | identical | × D per candidate that passes the checks: one kind ×1; kinds that all differ ×k (k SubGroups); linear in the number of pending jobs; every other job of the session waits meanwhile | intended, documented with measurements. T counts §5.2 e; implementer's benchmarks; K K32 (×9.7 allocate latency at 24 SubGroups) |
| 14 | Log at `-v=3` (chart default) | — | identical but one key in one line | × the same factor for a job that is tried again: 311,084 lines instead of 14,722 for one pending job of 32 kinds | accepted, documented. T §5.2 a, e |
| 15 | Metrics | — | **one new series**, `volcano_subjob_order_retry_trials_total 0` | + `volcano_subjob_order_retry_candidates_total{end_reason}`, 8 fixed values | intended; D6. S `metrics.go:195,204,378`; K (counters = log lines in every pod) |
| 16 | Plugins built against the framework | — | compile and behave unchanged (only additions) | a plugin that decides placement and does not declare → every SubGroup a kind of its own (cost of P9c, no lost placement); a wrong declaration loses placements of the retry only | intended; S4. S `session_plugins.go:238,585,608` |
| 17 | Recorder: SubGroup recorded wider than its tier limit | 1.9 % of bound jobs (elastic jobs) | identical | 5.9 % of the jobs the retry binds | **pre-existing**; S5 |

## 3. Findings, by severity

### R1 — regression for other jobs, low to medium: a job that only waits after the retry displaces jobs that run without the argument

- **What.** The retry keeps the first trial that works, also when the job only waits for resources that are being
  released (decision B1, accepted for the job itself: nothing → waiting is never worse). The tasks of a waiting job
  stay allocated in the session, so the jobs handled after it do not get those nodes. Without the argument the first
  job holds nothing and the later job is bound; with it neither runs until the terminating pods are gone, in every
  session.
- **Numbers (T, P9b, 24,000 sessions of four families, `runs/analysis-other-jobs.txt`).** The retry places a job in
  605 sessions; in 114 of them the job only waits (19 %; my scenarios have a terminating pod on about one node in
  five). Other jobs that lose their place: 80 to a job the retry binds (they had 488 pods bound), **26 to a job that
  only waits**; 18 more go from bound to waiting; 70 are placed on other nodes. No other job gains a place. P9a and
  P9c: 641 sessions, 126 waiting, 80 + 30 lost.
- **Who.** Any job handled later in the session, with or without SubGroups: jobs that do not use the feature. The
  order of the jobs is not changed (a later job loses to an earlier one), so priorities are not inverted.
- **Classification.** The bound case is intended and documented ("one of them can stay pending that is placed without
  the argument"). The waiting case follows from B1, whose reasoning looked at the job only; the guide says the
  waiting job "holds … the nodes … without running" but not that a job which would have run stays pending for it.
  This is how the search treats a job it can only pipeline, with or without the argument; the argument adds jobs to
  that set. Severity low where terminating pods end quickly, medium where pods hang in termination.
- **Reproduction.** `E/run-dump.sh p9b off|on sub 1` etc., then `E/analyse_dump.py`; e.g. family `sub`, seed 2,
  scenario 235 (job2 waits after the retry).
- **Guard.** Test T4 of section 8 (missing).

### R2 — accepted-if-documented, medium for the feature's own users: with kinds the retry misses placements, also by doubling, and the guide describes only one mechanism

- **What.** In the family `kinds` (SubGroups of a policy have the same pods; 2,400 scenarios × 4 argument sets) the
  retry of P9c places 188 job-sessions, that of P9b 152: **36 lost (19 %), 4 gained** (a side effect of a lost job in
  the same session), in 9 of 2,400 scenarios. By shape of the job: SubGroups whose two pods differ in size 32 of 116
  (28 %); SubGroups whose pods are of one size 4 of 72 (one scenario, with **one pod per SubGroup**). In the three other families (14,400 sessions, kinds rare):
  0 lost, 0 gained, 4 job-sessions with two SubGroups of a kind swapped. Identical at `2c3ac7a5c` and `8a9fab394`:
  keeping the order of the pods in a kind (S2-3) changed none of these.
- **Second mechanism, not in the guide.** Family `kinds`, seed 8, scenario 79, job1: two policies, 4 SubGroups of one
  pod of 2 CPUs and 2 SubGroups of one pod of 3 CPUs, all selecting the pool. P9c places it at its 5th retry, with
  three SubGroups of the first policy, then the two of the second, then the fourth of the first
  (`first=[p0-1,p0-2,p0-3,p1-4,p1-5]`). P9b tries the same four orders first; then **doubling** takes the promoted
  SubGroups of the first kind from 2 to 4, the order is by kinds the order of the search, it is taken for tried, and
  the retry ends with `step_bound` after 4 retries (`kinds=2 maxSteps=5`). The order with 3 of 4 is never made. No
  pod differs from another pod of its SubGroup and no tie among nodes is involved. `E/runs/kinds-s8-79-replay.txt`.
- **The guide** (at `8a9fab394`): "In the random scenarios of the tests this was seen only with SubGroups whose pods
  differ from each other … in all of 3,200 scenarios whose SubGroups have pods of one size [the same jobs]". That is
  true of those scenarios and not of the rule: the limit also arises from doubling, for SubGroups of one pod.
- **Classification.** The design says the rule is not lossless (§12.1), and a job is never worse off than without the
  argument. The size of the loss and the second mechanism are new information for the decision B4 that added P9b.
- **Guard.** T5 (missing); `TestAllocateOrderRetryTriesInterchangeableOrdersOnce` covers the tie mechanism only.

### R3 — accepted-if-documented, low: a job of one kind is cached as without the argument (P9b), where P9a and P9c never let it sleep

- **What (T, `runs/cache-cases-summary.md`, case C2z).** Two SubGroups of one kind, the job hard in its zone with
  `minResources`, one rack short by what the pods select; unschedulable job cache on, `hyperNodeFitBoundEnable` off.
  P9a and P9c try the job again, so it is never cached, and it is bound in the first session after the pod that
  blocks it is deleted. P9b makes no trial and records what the search records
  (`NodeAffinity/predicate` for one pod, no key): the job is left out by the cache in the sessions after the deletion,
  **exactly as without the argument**, although the search would place it. With `hyperNodeFitBoundEnable` the record
  has the resource rejection and the job is woken, with and without the argument.
- **Classification.** Equal to `1a520955f`; the sleeping is a gap of the cache record without the fit bound that
  exists before P9 (10 jobs in my random runs without the argument, 0 with it). It is a change within the feature
  (Kind K39 as written for P9a/P9c will not hold for a job of one kind). The guide at `8a9fab394` now says the job
  "is cached, also when another order of its SubGroups would place it".

### R4 — accepted, documented, sign-off: cost and log volume for jobs with many kinds, and with a plugin that does not declare

- **T (`runs/cost-p9b2.md`, task attempts and log lines of one session, no time measured).** One pending job of k
  SubGroups, hard in a zone, 2 zones each one rack short by what the pods select:

  | Job | Kinds, P9b | Task attempts off → on (argument alone / with all arguments) | Lines at `-v=3` off → on (argument alone) |
  |---|---|---|---|
  | 8 SubGroups of one kind | 1 | 102 → 102 / 50 → 50 | 1,162 → 1,162 |
  | the same, a plugin that does not declare | 8 | 102 → 606 (×5.9) / 50 → 187 (×3.7) | 1,162 → 5,756 (×5.0) |
  | 16 that are a kind each | 16 | 334 → 4,414 (×13.2) / 99 → 664 (×6.7) | 4,018 → 41,100 (×10.2) |
  | 32 that are a kind each | 32 | 1,182 → 33,918 (×28.7) / 197 → 2,412 (×12.2) | 14,722 → 311,084 (×21.1) |
  | 10 jobs of 8 kinds | 8 | 1,020 → 6,060 (×5.9): linear in the pending jobs | 11,593 → 57,533 |
  | 5 jobs of 16 kinds, 6 zones | 16 | 5,010 → 66,210 (×13.2): linear in the zones | 60,218 → 616,448 |

  P9a tries the racks again as well (×14.6 at 16, ×30.3 at 32). In the random scenarios the sessions with trials cost
  ×2.55 (P9a), ×1.79 (P9c), ×1.67 (P9b) the task attempts, at most ×11.8 in one session.
- **Who gets no benefit from kinds.** A configuration with `deviceshare`, `resource-strategy-fit`, `tdm`,
  `task-topology`, `numa-aware`, `usage`, or `extender` with a predicate, prioritize or job-ready verb
  (`plugins/pod_metadata_keys_test.go`), and any plugin of the user's own that decides and does not declare. Network
  topology is used on GPU clusters, where `deviceshare` is common: for them P9b is P9c. The default chart
  configuration is complete (S: `priority`, `conformance`, `overcommit`, `drf` register nothing that decides;
  `gang`, `predicates`, `proportion`, `nodeorder`, `binpack` declare).
- **Classification.** Intended and documented with measurements; listed because the affected group is large.

### R5 — pre-existing defect, reached more often: a SubGroup is recorded in a wider HyperNode than its tier limit

- **What.** `evidence/p9/recorder-stale-decision/README.md`: decisions of trials that were given up are applied at a
  later commit of the same job in the session. It needs a job that is committed more than once in a session, that is
  an elastic job (`minMember` below its pods, or SubGroups placed with fewer pods than they have).
- **Numbers (T, `runs/analysis-recorder-symptom.txt`, 24,000 sessions).** Without the argument at `1a520955f`: 435 of
  22,366 bound jobs (1.9 %) have a SubGroup with a rack or zone limit recorded in a wider HyperNode (often the
  cluster) while its pods are within the limit; in 41 of them a pod left of that SubGroup reports
  `subJob …: 0/9 hyperNodes available: … (networkTopology)`. With the argument (P9b): of the 495 jobs the retry binds,
  29 (5.9 %) have such a record and 4 (0.8 %) the symptom; the jobs the search binds are unchanged (437, 41). The
  retry reaches it more often because the jobs it binds have pods left five times as often (106 of 495 against 896 of
  22,366). P9a: 25; P9c and P9b: 29.
- **Customer-visible symptom.** A pod of the SubGroup that is placed later (left over, added, or recreated) is not
  placed and reports that 0 of n HyperNodes are available for the SubGroup because of the network topology, although
  the HyperNode its other pods run in has room.
- **Classification.** Pre-existing; not a regression of P9. See S5 for the decision.

### Notes (no action required beyond the documentation)

- **N1, off-path surface.** With the argument off, P9 adds one time series (`volcano_subjob_order_retry_trials_total
  0`, a plain counter registered at start, `metrics.go:204`; K: seen in `off` and `p9c-off`) and one key
  (`subJobOrderRetry=false`) in the `-v=3` line "Search options of the allocate action changed", which is logged when
  an option changes. The implementer's reports name the log key only.
- **N2, in-memory pod.** A discarded allocation leaves the node in `Pod.Spec.NodeName` of the cached pod object
  (`framework/statement.go:269`, before P9). A failed retry puts back what the search left (verified: my state dump
  includes it). After a retry that places the job, the pods it leaves pending carry the node of a trial of the retry
  that was given up. P9a and P9c, which place the same jobs on the same nodes, differ in the state of 43
  job-sessions: in 38 only in this field, in 5 in the HyperNode recorded for a SubGroup (R5). I found no reader of the
  field for a pending pod; not verified in a cluster.
- **N3.** The scheduler restart, the argument switched off after the first session, and a deletion between sessions
  change nothing that the argument off does not change (§5.2 c).

## 4. Answers to the seven questions

**1. Argument off: is anything different from `1a520955f`?** No, apart from N1.
(T) My dump of every session — per job: class, placements, `FitError`, per task: status, node, `Pod.Spec.NodeName`,
nominated node, `LastTransaction`, reason and message; HyperNodes of the job and its SubGroups; idle / used /
pipelined / releasing of every node; the plugin ledger; callback counts; the cache record — is **byte-identical** on
`1a520955f` and on each of P9a, P9c, P9b (both sets): 24,000 sessions per tree (3,600 scenarios of the families
`sub`, `queue`, `anti` and 2,400 of `kinds`, × 4 argument sets). The scenarios have SubGroup jobs with pod priorities
0/100/200 and the `priority` plugin (job, SubGroup and task order) in a third of them, running pods, terminating
pods, `minSubGroups` and `minMember` below the totals, hard / soft / no job topology, a queue limited to a node group
(`nodegroup` plugin), and a required PodGroup anti-affinity with and without the usable region. `1a520955f` given the
key behaves as without it (14,400 sessions). Log at `-v=3`: 1,920 sessions, 559,359 lines, per-session checksum of the
sorted lines without headers equal after taking the one key out of the one line (also at `8a9fab394`). Log at `-v=4`:
the text of 160 sessions (107,973 lines) is equal after leaving out the lines that differ between two runs of
`1a520955f` itself (traces of the order functions, the session UID). (S) nil notes, a queue wrapper, one `continue`
(`allocate.go:584,814,834`); the declarations of the plugins are closures that only the retry calls.

**2. Argument on, a job the search places.** Never placed differently, never retried.
(T) Per tree, in 24,000 on/off pairs: 22,166 (P9a, P9c) to 22,174 (P9b) jobs bound and 1,718 waiting by the search are
identical in every dumped
field with the argument, and none has a summary line of the retry (the line is logged at `-v=4` for every candidate,
with or without a trial; I read all of them). In sessions without a trial the callback counts are equal. Classes are
strict: bound = ready and ≥ 1 task binding; waiting = tasks held and not bound; nothing. Terminating pods are on
about a fifth of the nodes (an eighth in `kinds`). The only search-placed jobs that differ are other jobs in a
session in which the retry placed a job (row 6 of the matrix), which the analysis separates and counts.

**3. A job that stays unplaced.** Identical, session after session, without the cache.
(T) Single sessions: 12,563 jobs unplaced both ways per tree (3,194 of them tried again under P9b, 3,824 under P9c,
8,080 under P9a): report and state equal; node resources and the plugin ledger equal whenever the retry placed no
job; allocate and deallocate events pair on the same node, and what the plugins were told is held equals what is
held, in every session, with and without the argument. Five consecutive sessions on one scheduler cache with one action (as
the scheduler runs), 1,080 scenario × argument-set combinations per tree: in the 1,051 in which the retry places
nothing, all 5,255 sessions (704 with trials under P9b, 736 P9c, 1,815 P9a) are equal to the argument off in what the
session starts from (pods as the cache holds them, conditions written before), in what it leaves, and in **what is
written: pod status updates, PodGroup updates, events**; the same with an occupant pod deleted after the second
session (5,250 sessions), with a scheduler restart before every session (2,560), and with the argument only in the
first session (5,260). `LastTransaction` is in the dump and in the conditions the `gang` plugin writes from it.
With the unschedulable job cache the comparison is not expected to hold and does not: 649 of 5,240 sessions differ
(P9b), because one arm caches the job and the other searches it (D3).

**4. P9c against P9a, P9b against P9c, argument on.**

| | Lost / gained | Same jobs on other nodes | Illegal placements | Trials | Task attempts in sessions with trials |
|---|---|---|---|---|---|
| P9c against P9a, 24,000 sessions | **0 / 0** | 0 | 0 | 91,048 → 21,181 | 846,943 → 504,350 (−40 %) |
| P9b against P9c, families `sub`, `queue`, `anti` | **0 / 0** | 4 (two SubGroups of a kind swapped) | 0 | 16,181 → 15,081 | 280,726 → 271,134 (−3.4 %) |
| P9b against P9c, family `kinds` | **36 lost / 4 gained** (9 + 1 scenarios of 2,400) | 4 | 0 | 5,000 → 2,088 | 109,992 → 73,798 (−33 %) |

Illegal placements checked in every session: a SubGroup or a job outside its hard tier, a node with negative idle
resources or more in use than it has or more waiting than it releases, a pod on a tainted node, outside the pool it
selects, on a node its queue cannot use, or in the zone of the PodGroup it must stay away from; allocate / deallocate
events that do not pair. **None**, in any tree, arm or family. P9c against P9a differs only in the cache record
(2,743 jobs) and in the state of 43 job-sessions (N2). The known limit of P9b and the guide's description: R2 — the description is **not right** as
to who is affected.

**5. The cache** (T, hand-made cases with the scheduler's own `unschedulable.JobCache`, `runs/cache-cases-summary.md`;
argument set `tie`, so without the fit bound):

| Case | Recorded with the argument | Deletion that makes room | Deletion elsewhere |
|---|---|---|---|
| C1 tried again, still unplaced (P9a, P9c, P9b) | nothing: not cached, searched in every session | bound in the next session | searched, unplaced |
| C2 one kind, a rack is a candidate and is left out for its resources (P9b) | record of the search + resource rejection for all pending pods, no key | woken, bound in the next session | woken, searched, cached again |
| C2z one kind, no candidate left out (P9b) | the record of the search (no trial) | **not woken — as without the argument** (R3) | not woken |
| C3 every candidate short of free resources (P9c, P9b) | record of the search + key-less resource rejection | woken, bound | woken, tried again where room appeared |
| C4 placed by the retry with a pod left | resource rejection of the pod left, with the keys of the node it needs | the pod is placed in the next session | left out, as it should be |
| every case without the argument, on every tree | `NodeAffinity/predicate`, no key | C1–C3: **not woken**, although the job now fits. C4: the job is bound with two pods, the third is left out although it fits | not woken |

So: tried again → never sleeps; no trial → sleeps exactly where the argument off sleeps; a candidate left out →
woken by any pod deletion. In the random runs (1,080 combinations, deletion after session 2) 10 jobs are left
unplaced by the cache without the argument although the run without the cache places them, and **0** with it, on
P9a, P9c and P9b. I found no job that sleeps with the argument and not without it.

**6. The Recorder defect.** R5. P9 does not change the defect; it makes it more reachable (5.9 % of the jobs the retry
binds against 1.9 % of those the search binds, in my scenarios) because the retry places elastic jobs that then have
pods left. The symptom is a pod of an elastic job that stays pending with `0/n hyperNodes available …
(networkTopology)` for its SubGroup. I agree that it must not be fixed inside the P9 commits (the fix changes records
without the argument). I do not agree with leaving it open without a decision: see S5 and D8.

**7. Targeted regression tests.** Section 8.

## 5. Evidence

### 5.1 Static analysis

- Switch: `conf/constants.go:45`; parsed into a fresh `searchOptions{}` at every `Execute` (`allocate.go:200,219`);
  per-session state `alloc.podKeys` reset when `Execute` returns (`allocate.go:244`). No state of the retry outlives a
  session.
- Off path: `notesForOrderRetry` (`allocate.go:717`) is false, `retryNotes` stays nil (`:584`), `retryWithOtherOrders`
  returns at once (`order_retry.go:661`); `tryJobInHyperNode` uses the queue of the worksheet through a wrapper
  (`allocate.go:814`) and leaves at `if !noted` (`:834`).
- A job without SubGroup policy pays nothing with the argument on (`notesForOrderRetry`).
- Failed retry: `searchLeft.restore` (`order_retry.go:622`, called at `:741`) puts back fit errors,
  `LastTransaction`, `Pod.Spec.NodeName`, nominations and the Recorder's decisions; `MarkJobUncacheable` (`:742`) only
  when a trial was made.
- Kept trial: merged, never replayed (`order_retry.go:719`).
- Bound of the cost: `p.steps >= p.maxSteps` before every step (`order_retry.go:447`); doubling
  `have[kind] < 2*had[kind]` (`:513`); an order with the kinds of a tried one is not tried (`:453`).
- Prechecks: `order_retry_prechecks.go:156` (`same_usable_nodes` `:168`, `capacity_short` `:189`, `count_short`
  `:193`); free = idle + releasing − pipelined (`:211`).
- Kinds: fallback when a deciding plugin does not declare (`order_retry_kinds.go:90,224`).
- Framework: `AddPodMetadataKeysFn` (`session_plugins.go:238`), `PodMetadataKeysRead` (`:585`), `decidesPlacement`
  (`:608`). `git diff 1a520955f 8a9fab394 -- pkg/scheduler/framework pkg/scheduler/api` removes no line: additions
  only, no interface changed.
- Metrics: counter vector with 8 fixed label values, unknown values dropped (`metrics.go:378`); one plain counter
  (`:204`). No job name in a label.
- Not shipped in any configuration: `installer/` has no occurrence of the key.

### 5.2 Tests and differentials I ran

Harness: `E/zz_p9regr_test.go` and `E/zz_p9regr_cases_test.go`, scratch tests copied into detached worktrees, never
committed. **Written by me**, using only fixtures that exist at `1a520955f` so that one file runs on every tree. From
the implementer's harness I took the rule for the three classes and the way resources and rejections are printed;
I did not reuse its generator or its comparisons. What mine adds: the families `queue` (queue limited to a node
group), `anti` (PodGroup anti-affinity under a region, usable region on in the set `all`) and `kinds`; the `priority`
plugin with job, SubGroup and task order; a ledger plugin that pairs allocate and deallocate events by node; the
checks for taints, pools, the queue's nodes and the excluded zone; `LastTransaction`; the retry's counters read from
the registry; consecutive sessions on one cache with a status updater and an event recorder that record and stand in
for the API server, with the scheduler's own job cache, a deletion, a restart; log checksums; cache cases; cost
constructions. All runs with `deterministicTieBreakEnable` (two trees cannot be compared otherwise).

a. **Off path** — answer 1. `runs/all-dump.txt`, `runs/kinds-dump.txt`, `runs/second-dump.txt`,
   `runs/analysis-dump*.txt`, `runs/analysis-kinds*.txt`, `runs/analysis-offlogs.txt`.

b. **On against off, single sessions** (per tree; identical in both sets; 0 problems in every tree):

   | Tree | Search-placed, identical (bound / waiting) | Unplaced both ways (tried again) | Placed by the retry (bound / waiting) | Sessions with trials | Task attempts there |
   |---|---|---|---|---|---|
   | P9a | 22,166 / 1,718 | 12,527 (8,080) | 515 / 126 | 7,488 | ×2.55 |
   | P9c | 22,166 / 1,718 | 12,527 (3,824) | 515 / 126 | 4,137 | ×1.79 |
   | P9b | 22,174 / 1,718 | 12,563 (3,194) | 491 / 114 | 3,511 | ×1.67 |

   Also checked: the counter of trials equals the retries logged and the counter of candidates the ends logged, per
   session; one end per job and candidate; retries ≤ `maxSteps`; `kinds` ≤ `maxSteps`; a cache record with the
   argument is the record without it, or absent after a trial, or completed with a key-less resource rejection that
   names at least the same pods.

c. **Consecutive sessions on one cache** — answer 3. `runs/sessions-*.txt`, `runs/analysis-sessions-*.txt`,
   `runs/analysis-sessions-p9b-restart.txt`. Arms: never the argument, always, only in the first session. From
   session 2 the arm "only in the first session" equals "always" in every scenario in which "always" makes no later
   trial, including the 29 in which the retry had placed a job (3,724 sessions): the pods such a job has left are
   searched the same with and without the argument.

d. **Cache** — answer 5. `runs/cache-cases-*.txt`, `runs/cache-cases-summary.md`.

e. **Cost** — R4. `runs/cost-*.md`. Counts only.

f. **Recorder** — R5. `runs/analysis-recorder.txt`, `runs/analysis-recorder-symptom.txt`.

Illegal placements in the runs of five: none in the 43,200 sessions with the argument and without the job cache (four
trees); with the job cache I counted them in a separate run of P9b at `8a9fab394` (`run-cache-violations.sh`,
`runs/cache-violations-p9b2.txt`: 5,400 sessions with the argument, 767 with trials, and 5,400 without: none); for the
first set with the cache the listing was cut and I did not count them.

What these runs cannot show: a lost placement where no tree places the job (no oracle); random ties; nominations,
preemption, ResourceClaims, PVCs (none generated); several queues and the `proportion` / `capacity` plugins (one
queue; queue accounting is checked through the ledger, not through those plugins); clusters above 27 nodes in the
random runs and 96 in the constructions; time.

### 5.3 Kind observations (not mine; `subagents/p9-kind-report.md`)

Covers **P9a `d942869d7` and P9c `079edaa8e`** (first set) against `2006640ed`, 456 checks, 0 deviations. What I rely
on: K4, K34, K37, K38, K36, K35, K23 (jobs placed by the retry, the orders); K5 (a job that fits nowhere: conditions,
pod messages and events identical to the argument off over 20 sessions, 0 PodGroup and 0 pod updates); K24 (elastic
jobs the search makes ready: no line of the retry); K32 (24 SubGroups pending: allocate ×9.7 alone, ×5.3 with every
argument); K33, k33c, K39 (cache); `pvc`; `ur`; `redo`; `toggle` (argument switched through the ConfigMap, same pod);
O5 (the unmodified scheduler ignores the key); O6 (a cached job reports the short text).

It does **not** cover: P9b (the addendum of 11:30 UTC says the scripts are extended and nothing was run); the second
set of commits of P9a and P9c; k33c and the cache scenarios on `2006640ed`; the effect on a second job; log size; any
single other argument together with the retry.

## 6. Sign-off items for the coordinator

| # | Behaviour that is a change for customers | What I recommend |
|---|---|---|
| S1 | R1: with the argument on, a job that would run can stay pending behind a job that the retry leaves waiting (26 + 18 jobs in 24,000 sessions; 114 waiting retry placements) | accept with B1, say it in the guide (D5), pin it (T4). The alternative (keep only a trial that binds) was measured by the implementer and rejected in B1 |
| S2 | R2: P9b loses 19 % of the retry's placements where SubGroups of a kind are common, 28 % for SubGroups with pods of different sizes, and by doubling also for SubGroups of one pod | accept or change the rule; in either case correct the guide (D1) and commit the scenario (T5). Options: the implementer's "middle way" (interchangeable only when all pods of the SubGroups are the same) covers the tie mechanism, not doubling; trying the skipped sizes before the retry ends with `step_bound` would cover doubling at a cost of at most the kind's size in steps |
| S3 | R3: under P9b a job of one kind is cached as without the argument; the Kind expectation K39 does not hold for it | accept (equal to before); Kind for P9b must expect it |
| S4 | R4: with `deviceshare` and the other plugins that do not declare, kinds are off and the cost is P9c's | accept; decide whether `deviceshare` is audited and declared before the feature is proposed upstream |
| S5 | R5: the Recorder defect stays; the retry reaches it three times as often per bound job | do not fix inside P9; decide now whether a separate fix (its own commit, its own approval, because records without the argument change) goes before P9 upstream. Until then D8 |
| S6 | N1: one metric series and one log key with the argument off | accept; correct the implementer's statement "the only difference" |
| S7 | D1/B1 as accepted, and the cost of R4 | re-confirm with the numbers above |
| S8 | **Kind**: P9b not verified; P9a/P9c verified on commits that were rebuilt since | the task stays `IP` until both are run on the final commits |

## 7. Documentation gaps (`docs/user-guide/how_to_configure_scheduler.md` at `8a9fab394` unless said)

| # | Gap | What it must say |
|---|---|---|
| D1 | Known limit (lines 456–464): only the tie mechanism, "seen only with SubGroups whose pods differ from each other" | name doubling: when a kind is doubled the sizes in between are skipped, and a job that fits only with such a number of its SubGroups first is missed, also when every SubGroup has one pod. Replace or complete the numbers (R2) |
| D2 | Line 520: "The search does not try the candidates whose total resources are below the `minResources`" | "free resources (idle or being released)" — Kind O4, still unchanged |
| D3 | Line 497: "A job that is still not placed reports what it reports without the argument" | true without the `UnschedulableJobCache` gate. With it, a job that is cached reports the short text and a job that was tried again, which is never cached, keeps the detailed one: the texts and the writes differ between on and off |
| D4 | The declaration | (fixed at `8a9fab394` for functions that decide.) State that a declaration of a plugin that registers none of these functions is not read, and that a plugin which only orders jobs, SubGroups or tasks by a pod label is not asked |
| D5 | Waiting (lines 403–404, 415) | add: a job handled after it that would have run without the argument stays pending meanwhile |
| D6 | Metrics | `volcano_subjob_order_retry_trials_total` is exported with the value 0 also when the argument is off (`docs/design/metrics.md`) |
| D7 | Cost | the factor applies per pending job and per candidate that passes the checks: both multiply (R4 table) |
| D8 | Recorder | until fixed: an elastic job (also one the retry places) can have a pod left that reports `0/n hyperNodes available … (networkTopology)` for its SubGroup although its HyperNode has room; not specific to the argument |
| D9 | `p9-implementer-report.md` §3 "The only difference without the argument is one more key" | two: the key and the metric series |

## 8. Targeted regression tests

Exists = committed at `8a9fab394`. "Missing" rows are what I would add; expectations are what I observed.

| # | Risk | Fixture | Expectation | Exists |
|---|---|---|---|---|
| T1 | a job the search places is touched | benchmark workloads, growth job, a job that can only wait for terminating pods, a job without SubGroups | same result and state, same callback counts, counters untouched | yes: `TestAllocateOrderRetryPlacesTheSame` |
| T2 | a failed retry leaves a trace | the hand-made table | `describeSearchResult` and `describeSearchState` equal to the argument off | yes: `TestAllocateOrderRetry` |
| T3 | … for the next session | `nowhereFixture`, `nominatedNowhereFixture`, two sessions on one cache | second session starts and ends the same | yes: `TestAllocateOrderRetryBeforeNextSession`. **Missing row**: the same with a status updater and an event recorder that record, three sessions: the same pod status writes, PodGroup writes and events as without the argument |
| T4 | **R1** | one zone, two racks; a terminating pod in rack 0; job A of two SubGroups that the retry leaves waiting with a pod allocated in rack 1; job B of one pod that fits rack 1 only, handled after A | off: A nothing, B bound. on: A waiting, B unplaced. Pinned as the accepted behaviour | **missing** (`TestAllocateOrderRetryBeforeLaterJob` has the bound case only) |
| T5 | **R2, doubling** | `kinds` seed 8 scenario 79 (`E/runs/kinds-s8-79-replay.txt`): 4 racks of 2 nodes, job1 = 4 × one pod of 2 CPUs and 2 × one pod of 3 CPUs, pool, zone tier | with kinds: unplaced, `step_bound` after 4 retries, `kinds=2 maxSteps=5`; with a plugin that does not declare: placed at the 5th retry | **missing** |
| T6 | R2, ties | `twoNodesFixture` | no trial with kinds; placed with a kind each | yes: `TestAllocateOrderRetryTriesInterchangeableOrdersOnce` |
| T7 | R3 | C2z with the scheduler's `JobCache`: session, delete the occupant of the pool rack, `OnEvent`, session | the record equals the record without the argument; with `hyperNodeFitBoundEnable` the job is woken and bound | partly: `TestAllocateOrderRetryUnschedulableJobCache` "a job for which there is no other order to try" (record, fake cache). **Missing**: the wake-up with the real cache |
| T8 | a candidate left out → woken by any release | C3 with the real cache; deletion in a rack the search did not record | woken and bound | partly: `TestAllocateOrderRetryPrechecksUnschedulableJobCache` (record); Kind k33c (P9c). **Missing**: real cache |
| T9 | pods left after a retry are woken by the right node only | C4 with the real cache | deletion on the node of the record → pod placed; elsewhere → left out | **missing** (record rows exist) |
| T10 | queue node filter, usable region | rows 22–23, `TestAllocateOrderRetryInUsableRegion` | no pod on an excluded node, job placed only with both | yes |
| T11 | a plugin that does not declare | undeclared counter plugin | kinds = SubGroups, same ends as P9c | yes: `TestAllocateOrderRetryOfSubGroupsOfAKind`, `TestPodMetadataKeysRead`, `TestPodMetadataKeysOfPlugins` |
| T12 | the argument switched off with a job the retry placed that has pods left | C4, second session without the argument | the pod left is searched and reports as with the argument | **missing** as a unit test (my `onoff` arm; Kind `toggle` steps 4–5) |
| T13 | R5 | `evidence/p9/recorder-stale-decision/zz_recorder_stale_test.go` | SubGroup recorded where its pods are | **missing** by decision (not fixed) |

## 9. Unverified risks

1. **Kind**: nothing of P9b; P9a/P9c only on the first set of commits (S8).
2. **The P9b tip is work in progress.** My second set is `8a9fab394`; a later commit is not covered.
3. Random ties: every run of mine uses `deterministicTieBreakEnable`. The argument alone is covered by Kind `on`
   (P9a/P9c) and one committed test.
4. Preemption, reclaim, backfill, nominations, ResourceClaims, PVCs with the retry: hand-made rows and Kind `pvc`
   only. The second-pass fix S2-2 (nominated SubGroups in the prechecks) is not reached by my scenarios.
5. Several queues, `proportion` / `capacity` accounting, queue fairness across queues: not exercised.
6. The API round trip of the writes is imitated; a real cluster is in K5 for P9a/P9c only.
7. Time: I measured none. The session times are the implementer's benchmarks and Kind K32.
8. N2: the stale node in the in-memory pod of a pending pod after a retry that placed the job.
9. R5: whether the wide record outlives the session until the scheduler restarts, and whether `2006640ed` has it, I
   did not check.
10. The selectors of the default spread constraints (Services, ReplicaSets, …) come from informers my harness does
    not have; only the committed rows of `TestAllocateOrderRetryKinds` exercise them.
11. A custom plugin that only orders tasks or SubGroups by a pod label makes two SubGroups differ without being asked.
12. `1a520955f` against the unmodified `2006640ed` was not compared again; I rely on the earlier phases and Kind O5.

## 10. What I ran

All under `systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 30m`, `GOFLAGS=-p=4 GOMAXPROCS=8`,
one process after the other, at most 960 sessions per process, after a check of load and memory (`E/lib.sh`). Load
average stayed below 5, no process hit the cap, no run failed. Dumps (2.6 GB) were kept in the scratch directory only.

| What | Script | Trees | Processes × sessions | Seeds | Result file |
|---|---|---|---|---|---|
| Build of the test binaries (`go test -c`) | `lib.sh build` | 7 worktrees | — | — | — |
| Single-session dumps, families `sub`, `queue`, `anti` | `run-all-dump.sh` | base, P9a, P9c, P9b (first set), off and on | 120 × 960 | 1–5 | `runs/all-dump.txt`, `runs/analysis-dump.txt` |
| … family `kinds` | `run-kinds.sh` | base off; first set off and on | 70 × 960 | 1–10 | `runs/kinds-dump.txt`, `runs/analysis-kinds.txt`, `runs/analysis-kinds-lost.txt` |
| … all four families | `run-second.sh` | second set, off and on | 150 × 960 | as above | `runs/second-dump.txt`, `runs/analysis-*-second.txt` |
| Five sessions on one cache: 3 arms × with / without deletion, 2 arms with the job cache | `run-all-sessions.sh` | P9a, P9c, P9b (first set), P9b (second set) | 4 × 48 × 900 | 1–2 | `runs/sessions-*.txt`, `runs/analysis-sessions-*.txt` |
| … with a restart before every session | `run-restart.sh` | P9b (first set) | 9 × 900 | 3 | `runs/analysis-sessions-p9b-restart.txt` |
| Cache cases, cost constructions | `run-cases.sh`, `run-second-rest.sh` | all | 80 and 36 sessions each | — | `runs/cache-cases-*`, `runs/cost-*.md` |
| Log checksums without the argument, `-v=3` and `-v=4`; text at `-v=4`; replay of `kinds` 8/79 | `run-extra.sh`, `run-second-rest.sh` | base (twice), P9b (both sets); P9c | 28 × 480, 3 × 160 | 11 | `runs/analysis-offlogs.txt`, `runs/extra.txt`, `runs/kinds-s8-79-replay.txt` |

Totals: 326,400 single sessions, 191,700 sessions in runs of five (10,800 of them the rerun `run-cache-violations.sh`). Harness checksums (sha256, first 16):
`2601b9957d6455d3` `zz_p9regr_test.go`, `f551a31cd48fba47` `zz_p9regr_cases_test.go`. The generator of the families
`sub`, `queue`, `anti` did not change after the first run (the dump of `1a520955f`, `sub`, seed 1 has the checksum
`26d0a327ef3c16eb` before and after the later additions).

To repeat: create the worktrees (`git -C volcano worktree add --detach <scratch>/<name> <commit>` for `base`, `p9a`,
`p9c`, `p9b`, and `p9a2`, `p9c2`, `p9b2` for the second set), then `source E/lib.sh; build <name>` and the scripts
above; the analyses are `uv run --no-project python E/analyse_*.py <scratch>/out …`.

## 11. Assumptions

- "Before" is `1a520955f` as the brief says; I did not rebuild `2006640ed`.
- I took the second set of commits to be the one to report on, because the branches pointed at it when I finished,
  and kept the first set because the Kind report and the first code review are about it.
- A job counts as "placed by the retry" when a candidate of it ends with `succeeded`.
- The percentages are of my generator; they show that a behaviour exists and roughly how often among small random
  clusters, not a rate for a production workload.
- I did not use `T/tools/go-test-with-options.sh`: it writes under `/tmp`, which my session may not do, and my
  harness passes the arguments through the scheduler configuration.

## 12. Cleanup

The scratch worktrees (`base`, `p9a`, `p9c`, `p9b`, `p9a2`, `p9c2`, `p9b2`) and
`<workspace>/.015-p9-regr-scratch/` are removed (`git worktree remove --force`, then the
directory); no `git worktree prune`, no branch, tag, commit or stash; nothing of mine under `/tmp`; no background
process. The worktrees `volcano-015*`, `.015-p9-scratch`, `.015-p9-review-scratch` and `/tmp/vc015-gates` were not
touched.
