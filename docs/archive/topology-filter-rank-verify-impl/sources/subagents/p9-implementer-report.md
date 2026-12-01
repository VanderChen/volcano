<!-- 子代理 p9-implementer-3 的报告，逐字保存。 -->

# P9a (and P9c) — implementer report

> **State of this file (final, after the second pass of the code review and the behaviour/regression review): P9a tip
> `188a426f9` (5 commits on `1a520955f`), P9c tip `c3bef561a` (3 commits on the P9a tip); both gated, with forced-on
> suites, differentials and mutation rows rerun (§15.5). §0–§14 describe the state after the first review
> (`d942869d7` / `079edaa8e`, tags `review/015-p9a-2` and `review/015-p9c`); what changed since is in §15 (second pass
> of the code review: F1, F2, and a trace of a failed retry that the new differential family found) and §16
> (behaviour and regression review: documentation D2, D3, D5, D6, D9; tests T3, T4, T8, T9, T12). The commit ids of
> §1 and §12 are those of that earlier state; the final lists are in §15.6. One point is decided and not fixed
> (§9, §15.7: a defect of the Recorder that is in `1a520955f`). P9b has a report of its own
> (`subagents/p9b-implementer-report.md`).**
> Running log of the work, for whoever continues after an interruption: `evidence/p9b/progress.md` (and, for the
> time before P9b, `evidence/p9/progress.md`).
> What the first reviewer read is the tag `review/015-p9a` (`21618f104`); the evidence of that state is under
> `evidence/p9/before-review/` and `evidence/p9/differential/before-review/`, that of the state the second pass read
> under `evidence/p9/before-second-pass/`. **The file names in §0–§14** (`gates-p9{a,c}.log`, `suite-forced-…`,
> `mutations-p9{a,c}.json`, `mutation-check-p9{a,c}.log`) **mean the files of that name in `before-second-pass/`**;
> the files of these names directly under `evidence/p9/` are those of the final tips (§15.5).

## 0. Summary

- **P9a is finished on `feat/015-topology-filter-rank-verify-impl-p9a-order-retry`: 5 commits on `1a520955f`, tip
  `188a426f9`** (after the first review: `d942869d7`, tag `review/015-p9a-2`; before it: `21618f104`, tag
  `review/015-p9a`). **P9c: 3 commits on it, tip `c3bef561a`** (§12; read by the second pass: `079edaa8e`). Nothing is
  pushed.
- I did **not** start over. The predecessor's code implements the design's rule faithfully (compared line by line with
  the prototype's `repairLadder`). I found **one defect** in it by reading, showed it with a test and fixed it; the
  code review found a second one (Finding 1: the search's trial was taken for the trial in the worksheet order also
  when it had handed a SubGroup's leftover pods out early), confirmed by experiment E1 and fixed (§14). The rest of my
  work is verification, tests for what was not pinned, tighter documentation, and the commit history.
- The retry does what it is for: of the jobs the search places nowhere it places 4.6 % (one random job), 9.7 % (jobs
  that need every pod) — and every hand-made scenario of the design that has a placement.
- **The cost on the failure path is the open point.** With every SubGroup a kind of its own (the decision for P9a), a
  pending job of *k* interchangeable SubGroups that is one rack short is tried *k − 1* more times in every zone: 128
  SubGroups → **128 × the task attempts, 0.37 s → 43 s for one session** (ranked search). P9b (kinds) is what the design
  has against this; P9c helps only where the resources alone show it.

## 1. Commits (`git log --oneline 1a520955f..d942869d7`)

| Commit | What it does |
|---|---|
| `8ce2171c7` feat(metrics): count the candidates and the trials of the retry with other orders of the SubGroups | counters `volcano_subjob_order_retry_candidates_total{end_reason}` (five fixed label values, `RegisterSubJobOrderRetryCandidate`) and `volcano_subjob_order_retry_trials_total` (`RegisterSubJobOrderRetryTrial`), tests, `docs/design/metrics.md` rows |
| `44cd6e7a9` feat(allocate): let the Recorder drop and restore the decisions for the subJobs of a job | `Recorder.ClearSubJobDecisions`, `SnapshotSubJobDecisions`, `RestoreSubJobDecisions` with a table test; not called yet (unchanged by the review) |
| `47059254f` feat(allocate): add an option to try a job again with other orders of its SubGroups | the argument `subJobOrderRetryEnable` (`conf.EnableSubJobOrderRetryKey`, `searchOptions.orderRetry`); `order_retry.go` (the rule, the trial in an order, "leaves no trace"); the seams in `allocate.go` (`tryJobInHyperNode` takes an order and notes the blocked subJobs and how the queue handed the subJobs out; the search notes its failed trials; one call before the unplaced exit; `notesForOrderRetry`) and `rank_verify.go` (the ranked search notes its failed trials); `order_retry_test.go` (15 test functions, the 16th comes with the benchmark workloads); `TestParseArgs` rows |
| `772fb3812` test(allocate): benchmark a job that is one rack short in every zone | benchmark workloads `shortOfRack` (by pool, by room) with several policies, 4 benchmark rows (2 × 16 and 2 × 64 SubGroups), `TestAllocateOrderRetryOfBenchmarkWorkloads`; the measured numbers are in the message (unchanged by the review; attempt counts re-checked) |
| `d942869d7` docs: describe subJobOrderRetryEnable | user guide: table row and 15 notes |

The tree of the tip is the tree of the last `wip:` commit (`27416a6dd`, tag `wip/015-p9a-20261130d`). Earlier states
are kept as tags: `review/015-p9a` (`21618f104`, the five commits the reviewer read), `wip/015-p9a-20261130` (`b9c007410`,
the predecessor's tip), `…b`, `…c` (my wip tips before the first squash).

## 2. What I found in the predecessor's work, and what I changed

Assessment written before any change: `evidence/p9/assessment.md`.

**Found sound (kept as it was):** the production code — `order_retry.go`, the seams in `allocate.go` and
`rank_verify.go`, the Recorder methods, the metric — and the tests. The rule is the prototype's (`double` with classes
of one, `limit-recent`, move across tier limits, stop on a promoted SubGroup that cannot move, an order that was tried
is not tried again), the trial of the retry is the search's own `tryJobInHyperNode` with an order, and the switch-off
path is a nil receiver and a wrapper around the queue of the worksheet.

**Found wrong:**

1. `needsEverySubJob` took a SubGroup that is **ready already** (it runs with the pods it needs and has a pod left)
   for one the job still needs, when the policy needs every SubGroup and `minMember` is below the number of pods. Such
   a SubGroup is in the worksheet for its leftover pod. When it was promoted and reached the front and the pod had no
   room, the trial ended with `front_subgroup_unplaced` and the candidate was given up — although the job is ready
   without that pod. New table row "a SubGroup that runs has a pod left without room, in a job that needs every
   SubGroup": before the fix the job stays unplaced (`front_subgroup_unplaced` in all five candidates), after it the job
   is placed after 2 retries in the zone. Never an illegal placement; a lost one.
2. The comment of `trialSubJobs.push` claimed the worksheet queue hands a ready subJob out after the others. It does
   not for a subJob of the required set. The behaviour (leftover pods after every other SubGroup, as in the prototype)
   is unchanged; the comment now says what happens.

**Found missing or unverified, and done:**

- No report and no checked evidence. The predecessor's differential harness was sound in what it compared, but ran
  12,000 sessions per process; its multi-job comparison assumed that jobs are handled in name order (they take turns),
  which hid nothing but would have flagged legitimate differences once tightened. I reran everything in chunks of 960
  sessions with a corrected and extended harness (§5).
- Its mutation run had stopped at 22 of 61. Rerun to the end and extended (§7).
- Tests added: the rule that orders the next trial as a table of its own (`TestAllocateOrderRetryNextOrder`, 9 rows —
  this covers the branch the predecessor had marked "not covered"); what is logged at V(3) and V(4), which also pins
  "y first" for the §2.3 example (`TestAllocateOrderRetryLogs`); the waiting trial as a table with the case "waits in
  the zone although the cluster would bind it" and its control (`TestAllocateOrderRetryKeepsWaitingTrial`).
- Documentation: five sentences said more than a test shows; reworded (§8). The cost note now carries a measurement.
- Benchmarks measured (§6). 15 `wip:` commits turned into 5.

## 3. What the argument changes for a user, and what it does not

- **Placements.** A job the search places (bound or waiting) is placed identically and no other order is tried for it.
  A job the search places nowhere can be placed. A job placed by the retry uses nodes that jobs handled later in the
  session find taken (13 of the other jobs lost their place in 2,400 three-job scenarios; 66 jobs were gained).
- **Waiting.** The first trial that works is kept, also when it only waits (pipelined) and a wider candidate, or
  another candidate of the same tier, would bind the job, also with `subGroupJobRankVerifyEnable`. See decision D1
  (accepted by the coordinator, B1 in §14).
- **Order of the candidates.** Narrowest tier first; within a tier the order in which the search tried them: by name,
  or by rank with `subGroupJobRankVerifyEnable`. Jobs the retry places use the first candidates in that order in which
  an order works.
- **Messages on pods and the PodGroup, events.** A job that stays unplaced: byte-identical to the argument off
  (`JobFitErrors`, `NodesFitErrors`, `LastTransaction`, `Pod.Spec.NodeName`, nominations). A job the retry places
  reports like a job the ranked search places: its leftover pods report `Unschedulable` with the reasons of the kept
  trial, never the node of a trial that was given up.
- **Plugin callbacks.** Trials of the retry are ordinary trials: allocate events, and deallocate events when a trial is
  given up; the kept trial is not replayed (allocates − deallocates = tasks held, in every session of the differential).
- **Metrics and log.** `volcano_subjob_order_retry_candidates_total{end_reason}` counts the candidates in which a
  SubGroup was blocked, with and without a trial; `volcano_subjob_order_retry_trials_total` counts the trials the retry
  made. V(3): one line per candidate in which a trial was made (`retries`, `endReason`, `promoted`, `kinds`,
  `maxSteps`); V(4): the same line for a candidate without a trial (`retries=0`), and one line per retry (`first`).
- **Unschedulable job cache.** Tried again and still unplaced → not cached (`MarkJobUncacheable`). No other order to
  try (0 trials) → recorded as without the argument. Placed by the retry → recorded under the normal rule with the
  rejections of the kept trial and of the other candidates of its tier that stay reachable; not cached when the fit
  bound left a HyperNode out (`placedWithLeftOut`).
- **Cost.** Nothing on the success path, and nothing for a job without SubGroup policy. On the failure path up to *k*
  more trials of the whole job per candidate that had a blocked SubGroup, every session (§6); the other jobs of the
  session wait meanwhile, and the log grows by the same factor (E4 in §14).
- **Off.** Byte-identical to `1a520955f` in 9,600 sessions per tree (§5). Two things differ without the argument
  (corrected after the regression review, D9 / N1; the first version of this report named the first only): one more
  key (`subJobOrderRetry=false`) in the V(3) line "Search options of the allocate action changed", and one more metric
  series, `volcano_subjob_order_retry_trials_total` with the value 0, which is a plain counter registered when the
  scheduler starts (the candidates counter has a label and exports nothing until a candidate is counted).
  `docs/design/metrics.md` and the user guide say so now.

## 4. The hand-made scenarios (`TestAllocateOrderRetry`, each row × 3 searches: tries all / `rankVerify` / every other argument)

"Placed" is pods of the job placed without → with the argument. Ends are `{retries, end reason}` per candidate that was
tried again; D is the step bound (= SubGroups with pods to place). The expectations are the same for the three
searches. Rows marked T… are the probes of the design's appendix B, ported.

| # | Row | Design | Placed | Ends | D |
|---|---|---|---|---|---|
| 1 | a SubGroup that is handled first takes the only rack of the other | §2.3, T9 | 0/2 → 2/2 (y rack 0, x rack 1: "y first") | rack 0 {1, step_bound}; rack 1 {1, front_subgroup_unplaced}; zone {1, succeeded} | 2 |
| 2 | the same job when only its minMember tells that it needs every pod | T9 | 0/2 → 2/2 | as row 1 | 2 |
| 3 | a SubGroup that a running pod keeps out of the other rack (required anti-affinity of the running pod) | T14 | 0/2 → 2/2 | as row 1 | 2 |
| 4 | two SubGroups that are blocked in one trial | T6 (needs 3 of 3) | 0/3 → 3/3 | rack 0 {1, step_bound}; rack 1 {1, front}; zone {1, succeeded} | 2 |
| 5 | the same job when it needs two of its three pods | T6 (needs 2 of 3) | 0/3 → 3/3 | as row 4 | 2 |
| 6 | a SubGroup that is blocked again moves before the others | T13 (K37) | 0/3 → 3/3 | rack 0 {2, step_bound}; rack 1 {2, front}; rack 2 {1, front}; zone {3, succeeded} | 3 |
| 7 | also before one with a narrower tier limit | T15 (K38) | 0/3 → 3/3 | as row 6 (3 retries in the zone) | 3 |
| 8 | a SubGroup that needs a rack goes before one that needs a zone and was blocked after it (region of two zones) | §4.5.1 order | 0/6 → 6/6 | rack {2, step_bound}; zone 0 {3, step_bound}; zone 1 {1, front}; region {2, succeeded} | 3 |
| 9 | four SubGroups are promoted one after the other | T11 | 0/10 → 10/10 | 4 racks {4, step_bound}; zone {4, succeeded} | 5 |
| 10 | eight SubGroups are promoted one after the other | T11 | 0/18 → 18/18 | 8 racks {8, step_bound}; zone {8, succeeded} | 9 |
| 11 | a SubGroup with a pod more than it is placed with | — | 0/4 → 3/4 (the job needs 3) | rack 0 {1, front}; rack 1 {1, front}; zone {1, succeeded} | 3 |
| 12 | a job that needs two of its three SubGroups | elastic | 0/3 → 3/3 (two by the retry, the third when the job is searched again) | rack 0 {1, succeeded} | 3 |
| 13 | a job that fits nowhere | T12 | 0/3 → 0/3, same report and state | rack 0 {2, step_bound}; rack 1 {1, front}; zone {2, step_bound}; cluster {2, step_bound} | 3 |
| 14 | a job that fits nowhere and runs in part | — | 0 → 0 | rack 0, zone, cluster {1, step_bound} | 2 |
| 15 | a SubGroup that runs has a pod left without room, in a job that needs every SubGroup (**new, the defect of §2**) | — | 0 → 3 pods placed | rack 0 {2, step_bound}; rack 1 {2, step_bound}; rack 2 {1, nothing_blocked}; zone {2, succeeded} | 4 |
| 16 | a SubGroup that fits nowhere, in a job that needs every SubGroup | — | 0 → 0 | racks, zone, cluster {1, front} | 3 |
| 17 | a SubGroup that fits nowhere, in a job that does not need every SubGroup | T10 | 0 → 0 | rack 0 {4, step_bound}; rack 1 {1, nothing_blocked}; zone, cluster {2, nothing_blocked} | 4 |
| 18 | a SubGroup that is blocked for its second pod and is handled first | — | 0 → 0 | rack, zone, cluster {0, promoted_subgroup_blocked_again} | 2 |
| 19 | a SubGroup that is blocked for its second pod, and again when it is handled first | — | 0 → 0 | rack, zone, cluster {1, promoted_subgroup_blocked_again} | 2 |
| 20 | three SubGroups in a zone with room for two | T16 | 0 → 0 | 2 racks, zone, cluster {2, step_bound} | 3 |
| 21 | twelve SubGroups in a zone with room for eleven | T16 | 0 → 0 | 11 racks, zone, cluster {11, step_bound} | 12 |
| 22 | a job that is kept off the node it would need (job node filter) | §4.4 L | 0 → 0 | rack 0, zone, cluster {1, step_bound} | 2 |
| 23 | a job whose queue cannot use the node it would need | §4.4 L | 0 → 0 | rack 0, zone, cluster {1, step_bound} | 2 |
| 24 | a SubGroup whose other pods the search places before the next SubGroup (`priority` plugin; **review Finding 1**) | — | 0 → 2 of 4 pods (`high-0`, `low`; the job needs 2, one SubGroup of each policy) | rack 0 {1, succeeded} — before the fix: {0, step_bound} everywhere, unplaced | 2 |
| 25 | a job that must fit a zone and fits only across two (review test 4) | — | 0 → 0 | rack 0 {1, step_bound}; zone-1-rack-0 {1, front}; zone 0 {1, step_bound}; zone 1 {1, front}; nothing for the cluster | 2 |
| 26 | SubGroups that are placed with fewer pods than they have, in racks that hold them (`subGroupSize` 1 of 2 pods; review Finding 3 / E2; **a miss: the job fits**) | — | 0 → 0 | rack 0 {1, step_bound}; rack 1, rack 2 {0, step_bound}; zone, cluster {0, promoted_subgroup_blocked_again} | 2 |
| 27 | a SubGroup whose nominated node another SubGroup takes in an order that is given up (review N2) | — | 0/4 → 4/4, x on its nominated node | zone {2, succeeded} (3 retries and x elsewhere without the restore before each trial) | 3 |
| 28 | a SubGroup the job does not need goes first with one it needs (review test 9) | — | 0 → 3 (without the optional one) | zone {3, succeeded} | 4 |
| 29 | a pod outside the SubGroup policy, in a job that needs every pod (review test 10) | — | 0/3 → 3/3 | rack 0 {2, step_bound}; rack 1 {1, front}; zone {1, succeeded} | 3 |
| 30 | a pod outside the SubGroup policy, in a job that needs its SubGroups only | — | 0/3 → 3/3 | rack 0 {2, step_bound}; rack 1 {1, nothing_blocked}; zone {1, succeeded} | 3 |

Every row also asserts: retries ≤ D in every candidate; exactly one end per candidate; the number of job trials counted
at the entry of every trial (the V(3) line of `tryJobInHyperNode`) equals the trials of the search plus the reported
retries; the candidates counter increased by exactly the ends and the trials counter by the sum of the retries;
allocates − deallocates = pods placed; for an unplaced job
`describeSearchResult` and `describeSearchState` (task and pod state, HyperNodes of job and subJobs, nominations, idle /
used / pipelined resources of every node) equal those without the argument.

How the numbers relate to the design's: T11 needs 3 and 4 retries with doubling of a kind (P9b); with every SubGroup a
kind of its own it needs 4 and 8. T16 starts no trial with kinds; here it makes k − 1 per candidate. T9 makes 2
retries in the prototype (capacity threshold skips rack 0); here 3 (P9c brings it to 2).

**The guaranteed class** (`TestAllocateOrderRetryOfEqualSubGroups`): 100 seeded scenarios with a planted placement
(same request, same SubGroup size, tier limits rack / zone / none, every pod needed; up to 12 nodes and 6 SubGroups),
each in the drawn order and widest-first, × 3 searches = 600 sessions: every job is placed in full, every SubGroup
keeps to its tier, no node is overfilled, retries ≤ D; 15 of the 200 sessions per search are placed by the retry.

## 5. Differentials

All numbers of this section are from the runs **after the review fixes**, on the tree of the P9a tip (`27416a6dd` =
`d942869d7`), with one version of the harness. The runs of before the review are in
`evidence/p9/differential/before-review/` (same checks, 0 problems; superseded).

Harness and scripts: `evidence/p9/harness/` (scratch tests `zz_p9_gen_test.go`, `zz_p9_diff_test.go`; never committed).
Generator: 1–3 zones × 1–3 racks × 1–2 nodes of 8 CPUs, used and tainted nodes, a pool label on half of the racks, pods
that are terminating on about 1/6 of the nodes; jobs with 0–2 policies × 1–4 SubGroups (tier none / rack / zone, 1–2
pods + sometimes one more, some SubGroups select the pool), loose pods, hard or soft topology of the job, `minMember`
and `minSubGroups` below the totals, `minResources`, a first SubGroup that runs already (with or without a pod left).
New after the review (`P9_PRIORITY=1`): the `priority` plugin orders the subJobs, the pods of a SubGroup have priority
0, 100 or 200, and half of the SubGroups have a pod more than they are placed with — the situation of Finding 1.
Six argument sets: tie; +rank; +fit; +rank+fit; +rank+fit+subGroupJobRank; all of these + queueNodeFilter. The
unschedulable job cache gate is on. Outcome of a job, strictly: **bound** (job ready and ≥ 1 task Binding), **waiting**
(not ready, tasks Allocated or Pipelined), **nothing**. At most 960 sessions per process, one process after the other,
cap 16G.

**Off path** (`differential/off-path-base-vs-p9a.txt`): the dump of every session (placements, task and pod state,
messages, HyperNodes, nominations, node resources incl. releasing, cache record, callback counts) without the argument,
on `1a520955f` and on P9a: **1,600 scenarios × 6 sets = 9,600 sessions per tree, 10 of 10 chunks byte-identical**
(43 MB compared, not kept), 320 of the scenarios with the `priority` plugin.

**On against off** (`differential/on-off-p9a.txt`, 15 runs of 800 scenarios, 144,000 sessions, **0 problems**). Checked
in every scenario: a job the search places is left identical (class, placement, report, state, record); a job that
stays unplaced has the same report and state, and the same record or "recorded → not recorded" only when a trial of the
retry was made; node resources are the same when the retry places no job; allocates − deallocates = tasks held, both
ways; callback counts differ only when a trial of the retry was made; one end per job and candidate, retries ≤ steps,
kinds = steps; no SubGroup or job outside its hard tier, no node overcommitted. Numbers for the argument set "tie" (the
others agree within a few jobs):

| Scenarios | Placed by the search (identical with the argument) | Unplaced both ways | Placed by the retry | Other jobs that lose their place | Sessions with retries: task attempts |
|---|---|---|---|---|---|
| one job, 5 seeds, 4,000 | 2,572 (2,430 bound, 142 waiting) | 1,363 | **65** (57 bound, 8 waiting) of 1,428 = 4.6 % | — | 972 sessions, 29,647 → 87,449 (× 2.95), at most × 14.6 |
| up to 3 jobs, 3 seeds, 2,400 | 2,576 (2,394 / 182) | 1,825 | **66** (56 / 10) | 13 | 1,021 sessions, × 2.44, at most × 12.2 |
| every job needs every pod, 3 seeds, 2,400 | 1,598 (1,478 / 120) | 724 | **78** (65 / 13) of 802 = 9.7 % | — | 581 sessions, × 2.73, at most × 12.8 |
| no terminating pods, 1 seed, 800 | 505 | 280 | **15** of 295 | — | 202 sessions, × 3.06, at most × 14.3 |
| `priority` plugin, one job, 2 seeds, 1,600 | 915 (869 / 46) | 660 | **25** (22 / 3) of 685 = 3.6 % | — | 473 sessions, × 3.45, at most × 13.7 |
| `priority` plugin, up to 3 jobs, 1 seed, 800 | 820 (771 / 49) | 636 | **28** (23 / 5) | 5 | 375 sessions, × 2.80, at most × 9.5 |

Ends of the 4,047 candidates with a blocked SubGroup in the one-job runs: 65 succeeded, 1,669 front_subgroup_unplaced,
80 nothing_blocked, 323 promoted_subgroup_blocked_again, 1,910 step_bound; 53 of them ended without a trial; 9,725
retries (9,582 before the review: with A1 the worksheet order is tried where the search had handed leftover pods out
early); at most 9 retries in a candidate (D ≤ 9). The placements of the first four rows are those of before the review
(the scenarios are the same and have no `priority` plugin).

What the differential cannot show, as the reviewer notes: a lost placement (there is no oracle, so a miss counts as
"unplaced both ways"), nominations, PodGroup anti-affinity, queue node filters, ResourceClaims, several sessions per
scenario, random ties. These have hand-made rows (§4, §14.3).

**Variants measured and not adopted** (`differential/variants-not-adopted.txt`, measured before the review): see D1
and §9.

## 6. Cost on the failure path

`evidence/p9/benchmark-p9a.txt`; `BenchmarkAllocateWithHyperNodeSearch/failure/short-of-rack`, `-benchtime=1x`, one run
each, **load average 3.4–4.8 (not a quiet host)**. Measured before the review fixes; the 32-SubGroup rows with the
argument were run again on the P9a tip tree (load 2.4–5.5): the callback counts are identical (16,105 / 15,872 ranked,
256,000 / 253,952 for the search that tries all), 1.30 s and 15.1 s. A job of 2 policies × 16 or × 64 SubGroups of 8 tasks that fill a
rack each, two zones that are one rack short. "ranked" = tie-break, rankVerify, fitBound, subGroupJobRank forced on.

| Search | SubGroups | Argument | Task attempts | Time |
|---|---|---|---|---|
| tries all | 32 | off | 8,000 | 0.59 s |
| tries all | 32 | on | 256,000 (× 32) | 15.2 s (× 26) |
| tries all | 128 | off | 130,304 | 8.5 s |
| tries all | 128 | on | **not run** — × 128 expected: ≈ 16.7 M, ≈ 18 min | |
| ranked | 32 | off | 504 | 46 ms |
| ranked | 32 | on | 16,105 (× 32) | 1.32 s (× 29) |
| ranked | 128 | off | 2,049 | 0.37 s |
| ranked | 128 | on | 261,893 (× 128) | 43.2 s (× 117) |

The factor is *k*: each retry places all SubGroups but one and blocks one more, the promoted set grows by one per step,
and the retry ends at the step bound after k − 1 retries, in both zones, every session. This is the worst case, and it
is the case of the most ordinary pending job (interchangeable SubGroups, a cluster that is slightly too small). The
design's 3.7–5.1 × at 36 SubGroups (§4.5.5) is with kinds, doubling and "an interchangeable order is tried once", which
P9a does not have by decision. In the random scenarios (≤ 9 subJobs) the sessions with retries cost × 2.4–3.1, at most
× 14.6. **I recommend not enabling the argument on clusters with jobs of many SubGroups before P9b** — the user
guide now says so, with these numbers, the fact that the other jobs of the session wait, and the log volume (§14.4).

## 7. Mutation list

`evidence/p9/mutations-p9a.json` (**81 mutations**; generator `evidence/p9/gen_p9a.py`): the 68 of before the review
(four `old` strings follow the changed code), 12 for the review fixes (N1–N12: A1 ×6, A2, A3, A4 ×2, A5 ×2) and M3
(the counter of the trials). Run with `tools/mutation-check.py` in a scratch worktree at the P9a tip against
`TestAllocateOrderRetry|TestParseArgs|TestSubJobDecisionsOfATrial` and, for the metrics, `TestRegisterSubJobOrderRetry`.

Log: `evidence/p9/mutation-check-p9a.log` (07:07–07:28 UTC, exit 0). The log of the 68 mutations on `21618f104` is in
`evidence/p9/before-review/`.

| Result | Count | Which |
|---|---|---|
| noticed by a test | 75 | all 12 of the review fixes but N11 (N1, N4–N7: the rows of Finding 1 and of the nomination; N2: 82 subtests; N3: 20; N8: 88; N9, N10: `TestAllocateOrderRetryLogs`; N12: 142) |
| equivalent, as recorded | 5 | A2 (a trial notes its blocked subJobs also when nothing is noted for the job: nobody reads them); O29 (the Recorder's decisions are not put back: an unplaced job is not searched again in the session and the decisions are read only at commit); O35 (the rejections of failed retries are not added: such a job is either placed, and they are dropped, or kept out of the cache); O45 (the fit errors of the tasks are not copied: every trial starts with a map of its own); N11 (A5: notes are made for a job without SubGroup policy — such a job has one subJob, which is never blocked after another, so no candidate is noted; only the memory of the notes differs) |
| not covered, as recorded | 1 | R2 (the ranked search does not note a candidate whose *second* trial fails after its first one worked: needs a trial that is not repeatable) |
| survived | 0 | |

O35 is rule 1 of the cache rules of the brief ("rejections of failed retry trials are added to those of the job"): it
is implemented, and it cannot be observed, because rule 4 keeps exactly those jobs out of the cache.

## 8. Decisions where the design left a choice

- **D1. A trial that leaves the job waiting is kept at once** (design: "成功就采用"; brief: "adopt the trial and keep
  it (no discard and replay)"). Rejected: preferring a trial that binds the job, as P6 does within a tier of the ranked
  search, which needs discard and replay. The rejected rule changes nothing in the random scenarios: with the variant
  "only a ready trial is kept", the 10 jobs that the retry leaves waiting in 2,400 three-job scenarios stay unplaced
  instead (bound 18 / 20 / 18 both ways). It can matter: `TestAllocateOrderRetryKeepsWaitingTrial` pins a job that waits
  in its zone for a terminating pod while another order in the cluster would bind it. It is never a regression against
  the argument off (nothing → waiting), and the search itself keeps a waiting candidate of a narrower tier before a
  binding one of a wider tier. **Decided after the review: accepted (B1), also within a tier; documented and pinned
  (§14.2).**
- **D2. Which jobs "cannot be ready without every SubGroup"**: `minMember` ≥ number of tasks, or every policy of the
  SubGroups with pods to place has `minSubGroups` ≥ its SubGroups and none of these SubGroups is ready yet. The
  prototype used the first half only (design §12.1 names that as its gap).
- **D3. D counts the subJobs of the worksheet** (those with pods to place), not all SubGroups of the PodGroup.
- **D4. Leftover pods of a SubGroup that was placed with its minimum are handled after every other SubGroup** in a
  trial of the retry (prototype and design), where the queue of the search can hand such a SubGroup out earlier.
- **D5. The retry scores the HyperNodes of a SubGroup also where it has one candidate** (`needScore`), as the ranked
  search does for jobs with SubGroups: a HyperNode with an unusable score must not be used
  (`TestAllocateOrderRetryWithUnusableScore`).
- **D6. Metric name** — superseded by the review (A3): `volcano_subjob_order_retry_candidates_total{end_reason}` counts
  candidates, `volcano_subjob_order_retry_trials_total` counts the trials.
- **D7. An order that was tried in the candidate is not tried again** and the step is made with what that trial
  blocked. This is the design's "only tried once" for the one case P9a has (the same order). After the review (A1)
  the trial of the search counts as the trial in the worksheet order only when it handled the subJobs as an ordered
  trial does.

## 9. Deviations from the brief or the design

- None in the rule. Every SubGroup is a kind of its own, as decided; "doubling" and "interchangeable orders" do not
  exist in P9a.
- The brief asks for "a few hundred" planted scenarios of the guaranteed class: 100 scenarios × 2 orders × 3 searches
  (600 sessions) are committed, to keep the package test time (46 s) and memory bounded.
- Benchmark: the 128-SubGroup rows were not run with the search that tries all and the argument (≈ 18 min per run).
- Found on the way, **not done**: for a job that needs every subJob, a candidate in which the search's *own* trial
  could not place its first subJob needs no retry (the same argument as `front_subgroup_unplaced`). Measured as a
  variant: same placements, 10–13 % fewer retries, 5–9 % fewer task attempts in the sessions with retries. It is not
  in the design, so I left it out; it would fit P9c.
- Found on the way, **not fixed, needs a decision** (it is in `1a520955f` and needs no argument of the retry): the
  Recorder keeps the subJob decisions of trials that were given up and applies them at a later commit of the same job
  in the session, so a subJob can be recorded in a wider HyperNode than its tasks are in, wider even than its tier
  limit. Reproduction at `1a520955f`, how it showed in the P9c-against-P9a differential, and the one-line fix I would
  propose: `evidence/p9/recorder-stale-decision/README.md`. Jobs that the retry places with pods left are searched
  again in the session, so the retry reaches it more often than the search alone.

## 10. Gates (on `d942869d7`, after the review fixes)

`tools/gates.sh .015-p9-scratch/gates 1a520955f d942869d7 evidence/p9/gates-p9a.log` (cap 16G, `-p=4`, 11 min, 06:11–
06:22 UTC), plus `evidence/p9/gates-p9a-extra.log`. The logs of the gates on `21618f104` are in
`evidence/p9/before-review/`.

| Gate | Result |
|---|---|
| per commit (5): `go build ./pkg/scheduler/... ./cmd/scheduler/...`, `go vet` and `go test -count=1` of allocate, framework, gang, network-topology-aware, group-topology-affinity, util, api, unschedulable | `ok` × 8 for every commit |
| `go test -race -count=1 ./pkg/scheduler/...` | 58 `ok`, 0 `FAIL` (allocate 93 s) |
| `go test -race -shuffle=on -count=1` allocate, framework, gang | `ok` × 3 |
| `GOTOOLCHAIN=go1.26.11 make lint` | `SUCCESS: golangci-lint verified.` |
| `GOTOOLCHAIN=go1.26.11 make verify` | `hack/../pkg up to date.`; `git status` clean after the cleanup of the script |
| per commit (5): `go test -count=1 ./pkg/scheduler/metrics/ ./pkg/scheduler/conf/` (packages `gates.sh` does not list) | `ok` for metrics in every commit; conf has no test files |
| `gofmt -l pkg/ cmd/` | no output |
| `go build ./pkg/... ./cmd/...` | exit 0 (`go build ./...` was not run: it fails at `example/custom-plugin` on the base as well, see the P6 report) |
| `go vet` allocate, framework, conf, metrics | exit 0 |

**Forced-on suites** (`tools/go-test-with-options.sh`, `-count=1 ./pkg/scheduler/...`, logs
`evidence/p9/suite-forced-p9a-{1..4}.log`).

57 packages `ok` in every set; only `actions/allocate` fails.

| Forced | Failing top-level tests | Failing tests and subtests (lines) |
|---|---|---|
| `orderRetry` | 10 | 162 |
| `deterministicTieBreak, rankVerify, orderRetry` | 25 | 212 |
| `deterministicTieBreak, rankVerify, fitBound, subGroupJobRank, queueNodeFilter, orderRetry` | 40 | 313 |
| the same without `orderRetry` (for comparison) | 34 | 178 |

With `orderRetry` alone the failing tests are, each a test that asserts the behaviour with the switch off or compares
the two (lines = the test and its subtests):

- `TestParseArgs` (15): asserts the exact options.
- `TestAllocateOrderRetry` (88), `…Alone` (1), `…BeforeLaterJob` (7), `…BeforeNextSession` (7), `…InUsableRegion` (4),
  `…KeepsWaitingTrial` (19), `…UnschedulableJobCache` (16): their "without the argument" session now makes the retry.
- `TestAllocateTieBreakAdvancesRounds/the_first_SubGroup_chooses_between_two_racks` (2): the test needs a job that stays
  pending in a cycle and is placed in a later round ("some job must depend on a later round"); with the retry every job
  is placed in the first cycle.
- `TestAllocateFitBoundUnschedulableJobCache/a_rack_that_is_left_out_for_a_SubGroup_after_a_trial_of_another_SubGroup_failed_and_was_dropped/rankVerify=false/*`
  (3): expects the unplaced job to be recorded; it was tried again, so it is kept out of the cache.

Adding `orderRetry` to the set of all other switches adds failures in exactly these families (the difference of the two
name lists: `TestAllocateOrderRetry*`, `TestAllocateFitBoundUnschedulableJobCache` and
`TestAllocateTieBreakAdvancesRounds`), and no test fails without it that passes with it.

## 11. Not done, not tested, uncertain

- No Kind run (not my part). No e2e.
- The retry assumes the gang plugin's meaning of `minMember` and `minSubGroups` for "the job needs every SubGroup". With
  another plugin deciding readiness the retry cannot place a job illegally, but it can give a candidate up early.
  Without the gang plugin a trial that places anything makes the job ready, so the retry is never entered.
- Not covered by a test (in the mutation list as `uncovered`): the ranked search noting a candidate whose *second* trial
  fails after its first one worked (needs a trial that is not repeatable).
- The differentials are small clusters (≤ 9 racks, ≤ 18 nodes, CPU only, one queue). No queue with a node filter and no
  PodGroup anti-affinity in the random scenarios; both have hand-made rows only
  (`TestAllocateOrderRetry` rows 22–23, `TestAllocateOrderRetryInUsableRegion`).
- A scenario with a placement that the retry misses is committed since the review (row 26 of §4).
- Two sessions on one cache after a failed retry are tested since the review (`TestAllocateOrderRetryBeforeNextSession`).
  The same pending job over many sessions with tie rounds is still reasoned, not run.
- `deterministicTieBreakEnable` off: one test (`TestAllocateOrderRetryAlone`, a job without ties). Without the
  tie-break a trial is not repeatable where scores tie, and "an order that was tried is not tried again" then reuses
  what another draw found (the reviewer's N7, recorded).
- The second assumption named in the user guide (a SubGroup whose pods need pods of another SubGroup next to them) is
  stated from the rule; no test places such a job.
- The Recorder defect of §9 (pre-existing) is not fixed (decided: §15.7).
- Added by the second pass and the regression review (§15, §16): a SubGroup of **one** pod loses its nomination in
  the first trial that allocates its pod (`api.SubJobInfo`, in `1a520955f`; §15.1) — not mine to fix, and it means a
  gang preemption for such a SubGroup is honoured in the first candidate only; mutations P31 and P32 are equivalent
  and P11 and R2 uncovered (§15.5); T13 is not added (G5); with the fit bound the pod left of a job the retry placed
  is not recorded with its node (§16.2, the safe direction); `metrics` and `plugins/proportion` both listen on port
  8081 in their tests (before P9), so the two packages can fail when they run in parallel.

## 12. P9c — the prechecks (`feat/015-topology-filter-rank-verify-impl-p9c-retry-prechecks`)

Three commits on the P9a tip `d942869d7`, tip **`079edaa8e`** (rebased after the review fixes; the state of before is
the tag `wip/015-p9c-20261130b`, `023b775db`, which was never gated):

| Commit | What it does |
|---|---|
| `81fa705f0` feat(metrics): count the HyperNodes that are not tried again with other orders of the SubGroups | three more values of `end_reason` of `volcano_subjob_order_retry_candidates_total`: `same_usable_nodes`, `capacity_short`, `count_short`; test; `docs/design/metrics.md` |
| `11c434579` feat(allocate): leave a HyperNode out of the retry when its free resources cannot hold the job | `order_retry_prechecks.go` (the three checks), the call in `retryWithOtherOrders`, `noteLeftOutOfRetry` (cache record), `tierLimit`; `order_retry_prechecks_test.go`; changed expectations in `order_retry_test.go` |
| `079edaa8e` docs: describe the candidates that subJobOrderRetryEnable does not try again | user guide: one more note, the cost notes, the log and metric note, the cache note |

### 12.1 What it does

For a job that cannot be ready without each of its SubGroups (`needsEverySubJob`, the same predicate as the
`front_subgroup_unplaced` end of P9a), a candidate with a blocked SubGroup is checked before it is tried again, in
this order (the prototype's):

1. **Same usable nodes** as a candidate before it (a narrower one) → `same_usable_nodes`.
2. **Capacity**: the nodes a trial can place tasks on (`nodeView.verifyNodes`: job node filters and the queue's node
   filter) have less of a resource free (`FutureIdle`: idle + releasing − pipelined) than the pods that must be placed
   request in all → `capacity_short`.
3. **Count** (design §4.5.1, domain totals): for every tier limit of the SubGroups, resource and amount, the HyperNodes
   of the tier inside the candidate have room for fewer SubGroups that need at least the amount than the job has with
   that limit or a narrower one → `count_short`.

"The pods that must be placed": all pending pods of the worksheet when `minMember` ≥ the number of tasks; otherwise,
per SubGroup, as many pods as `Session.SubJobPlacementLowerBound` says (P4's bound from the plugins' declarations), taken
as those that request least of each resource. Tasks behind a scheduling gate give no bound (only check 1 is made), and
a resource of which a node has ≥ 2^53 is not counted — both as in the fit bound of P4.

A candidate that is left out is reported like one in which the retry ended without a trial (the summary line at
V(4) with `retries=0`, the candidates counter with the three new `end_reason` values). When check 2 or 3 leaves a candidate out, the tasks of the job are noted like
those of a HyperNode that the total-resource check removes (`leftOut.byMinResource`), so that the record of a job that
is not placed is completed with a key-less resource rejection (proposal analysis §4e, rule 2); the job is marked
uncacheable only when a trial of the retry was made (rule 4).

### 12.2 What changes against P9a

- **Placements: none.** P9c against P9a, both with the argument, 1,760 random scenarios × 6 argument sets (10,560
  sessions per tree, `differential/p9c-against-p9a.txt`), 320 of them with the `priority` plugin: classes of the jobs,
  placements, task states and node resources are identical in every chunk; messages too, except in one scenario.
  Task attempts of all sessions: 389,325 → 267,374 (−31 %). Three scenarios (14 sessions, all with the `priority`
  plugin) differ in the HyperNode recorded for one subJob after a **second** commit of a job that the retry placed
  with pods left — in one of them P9a has the wrong record, in two P9c. The kept trial and the first commit are the
  same in both trees; the difference is a decision of a given-up trial that the Recorder still holds and applies. That
  is a defect of `1a520955f`, reproduced there without the argument, **reported and not fixed**:
  `evidence/p9/recorder-stale-decision/README.md` (§9).
- **On against off with P9c** (`differential/on-off-p9c.txt`, the 15 runs of §5, 144,000 sessions, 0 problems): the
  retry places the same jobs (65 / 66 / 78 / 15 / 25 / 28). One-job runs: of 4,047 candidates with a blocked
  SubGroup, 3,044 are not tried again (2,321 capacity, 50 count, 673 same nodes); retries 9,725 → 2,253; sessions
  with a retry 972 → 472, and they try × 2.2 the tasks instead of × 2.95; jobs kept out of the cache 772 → 396, and
  381 are recorded with the completed record. Strict jobs: retries 5,434 → 797. `priority` runs: 5,812 → 1,187.
- **The hand-made table** (same rows, expectations changed where a candidate is left out; every expectation was
  derived by hand before the first run and all matched):

| Row (§4) | P9a ends | P9c ends |
|---|---|---|
| 1–3 (§2.3) | rack 0 {1, step_bound}; rack 1 {1, front}; zone {1, succeeded} | rack 0 {0, **capacity_short**}; rack 1 {1, front}; zone {1, succeeded} — the design's "2 retries" |
| 4, 5 (T6) | rack 0 {1, step_bound}; rack 1 {1, front}; zone {1, succeeded} | racks {0, capacity_short}; zone {1, succeeded} |
| 6, 7 (T13, T15) | racks {2 / 2 / 1}; zone {3, succeeded} | racks {0, capacity_short}; zone {3, succeeded} |
| 8 | rack {2}; zone 0 {3}; zone 1 {1}; region {2, succeeded} | rack, zones {0, capacity_short}; region {2, succeeded} |
| 9, 10 (T11) | 4 / 8 racks {4 / 8, step_bound}; zone succeeded | racks {0, capacity_short}; zone {4 / 8, succeeded} |
| 11 | racks {1, front}; zone {1, succeeded} | racks {0, capacity_short}; zone {1, succeeded} (need counted by the pods the job needs) |
| 13 (T12) | rack 0 {2}; rack 1 {1}; zone {2}; cluster {2} | racks {0, capacity_short}; zone {2, step_bound}; cluster {0, **same_usable_nodes**} |
| 14 | rack 0, zone, cluster {1, step_bound} | rack 0 {0, capacity_short}; zone {1, step_bound}; cluster {0, same_usable_nodes} |
| 16 | 4 candidates {1, front} | racks {0, capacity_short}; zone {1, front}; cluster {0, same_usable_nodes} |
| 18, 19 | rack, zone, cluster {0 / 1, promoted…} | rack {0 / 1, promoted…}; zone, cluster {0, same_usable_nodes} |
| 20, 21 (T16) | racks, zone, cluster {k − 1, step_bound} | racks {0, capacity_short}; zone {k − 1, step_bound}; cluster {0, same_usable_nodes} |
| 22, 23 (node filter, queue) | rack 0, zone, cluster {1, step_bound} | rack 0 {0, capacity_short}; zone, cluster {0, same_usable_nodes} |
| 12, 15, 17 (jobs that are ready without a SubGroup) | — | **unchanged** (never for elastic jobs) |
| new: a zone with room for the pods the job needs and not for all its pods | — | rack 0 {0, capacity_short}; rack 1 {1, front}; zone {1, succeeded} |
| 25 (job that must fit a zone; review) | rack 0 {1, step_bound}; zone-1-rack-0 {1, front}; zone 0 {1, step_bound}; zone 1 {1, front} | rack 0 {0, capacity_short}; zone-1-rack-0 {1, front}; zone 0 {0, capacity_short}; zone 1 {0, same_usable_nodes} |
| 26 (the miss; review) | rack 0 {1, step_bound}; racks 1, 2 {0, step_bound}; zone, cluster {0, promoted…} | racks {0, capacity_short} (no rack has the 4 devices); zone {0, promoted…}; cluster {0, same_usable_nodes} — still a miss |
| 29 (a pod outside the policy, every pod needed; review) | rack 0 {2, step_bound}; rack 1 {1, front}; zone {1, succeeded} | rack 0 {0, capacity_short}; rack 1 {1, front}; zone {1, succeeded} |
| 24, 27, 28, 30 (review rows: jobs that are ready without a SubGroup or a pod, or that are kept out of the racks by `minResources`) | — | **unchanged** |

- New tests: `TestAllocateOrderRetryPrechecks` (the 12-CPU example of §4.5.1 → `count_short`; the same with a rack
  the job is kept off; a zone without the CPUs; a resource no node has), `TestAllocateOrderRetryPrechecksUnschedulableJobCache`,
  one more row of `TestAllocateOrderRetryNextOrder` (the tier limit in a narrower candidate, which the table no longer
  exercises since racks are left out), and the adapted callbacks, logs and benchmark-workload tests. The planted
  scenarios of the guaranteed class pass unchanged (15 of 200 sessions per search placed by the retry, as in P9a).
  `TestAllocateOrderRetryLogs` on P9c: the first rack of the contention job is left out and so logged at V(4) only;
  the job of `fewerPodsFixture` is tried again nowhere and logs nothing at V(3).

### 12.3 Decisions and deviations (P9c)

- **Counting condition by domain totals only**, as design §4.5.1 describes it. The prototype's data were produced with
  the per-node variant in addition (proposal analysis §3.5 flags this as "to be decided before P9c"). I took the text:
  it is the proven condition (THEORY 5C) and the simpler one. The per-node count is not implemented.
- **All three checks only for jobs that need every SubGroup**, as the brief says. The design applies "same usable
  nodes" to elastic jobs as well; following the brief is the conservative reading (it only makes more trials).
- **"Needs every SubGroup but not every pod"** (the design's §12.1 gap of the prototype, which treated such jobs as
  elastic): handled with P4's lower bound instead of being left out.
- **`same_usable_nodes` is not a proof**: the two candidates have the same nodes but can order the promoted SubGroups
  differently (the effective tier limits differ), so P9a could in principle place a job in the wider one. It did not
  in 10,560 sessions.
- **Record of a job without any rejection**: a candidate left out for its resources only *completes* a record (as the
  total-resource check does under P4/P8): a job the search recorded nothing for stays unrecorded, as without the
  argument.
- `tierLimit` is now one function used by the rule and the checks (a small move inside `order_retry.go`).

### 12.4 Cost with the prechecks, mutation list, gates

**Cost** (`evidence/p9/benchmark-p9c.txt`; same rows and conditions as §6, load average 3.0–4.3; the 32-SubGroup rows
were run again on the rebased tree, counts unchanged). Task attempts and time of one session: argument off → P9a → P9c.

| Short of a rack by | Search | SubGroups | Task attempts | Time |
|---|---|---|---|---|
| room (two racks have room for all tasks of a SubGroup but one) | ranked | 32 | 496 → 15,872 → **496** | 45 ms → 1.28 s → 45 ms |
| room | ranked | 128 | 2,032 → 260,096 → **2,032** | 0.33 s → 41.7 s → 0.34 s |
| room | tries all | 32 | 7,936 → 253,952 → **7,936** | 0.48 s → 14.5 s → 0.45 s |
| the pool the pods select | ranked | 32 | 504 → 16,105 → 16,105 | 46 ms → 1.32 s → 1.29 s |
| the pool | ranked | 128 | 2,049 → 261,893 → 261,893 | 0.37 s → 43.2 s → 42.6 s |
| the pool | tries all | 32 | 8,000 → 256,000 → 256,000 | 0.59 s → 15.2 s → 15.1 s |

The count leaves out the zones that are short of room: such a job costs what it costs without the argument. A zone
that is short because of what the pods select passes the checks, which look at resources only, and costs what it costs
in P9a: P9c does not replace P9b.

**Mutation list** (`evidence/p9/mutations-p9c.json`, generator `evidence/p9/gen_p9c.py`: the list of P9a on the P9c
tree, so that the retry still notices them behind the checks, plus the mutations of the checks):

109 mutations (the 81 of P9a + 28 of P9c: P1–P7 when the checks are made and what follows, P8–P11 what must be placed,
P12–P15 the usable nodes, P16–P20 the capacity, P21–P29 the count, M4 the metric), run at `079edaa8e` in a scratch
worktree; log `evidence/p9/mutation-check-p9c.log` (07:30–07:56 UTC, exit 0).

| Result | Count | Which |
|---|---|---|
| noticed by a test | 98 | |
| equivalent, as recorded | 7 | the five of P9a (§7); P7 (the tasks are noted without the unschedulable job cache: what is noted is read only when the rejections of a job are recorded); P29 (every subJob of an amount is counted on its own: of the subJobs that need the same amount the last one counts most against the same room) |
| not covered, as recorded | 4 | R2 (§7); P11 (tasks behind a scheduling gate are counted like the others: shows only for a job with a task behind a Volcano scheduling gate, which the fixtures of the retry do not have); P19, P20 (a resource of which a node, or the candidate, has 2^53 or more free is counted) |
| survived | 0 | |

**Gates** on `079edaa8e` (`tools/gates.sh .015-p9-scratch/gates d942869d7 079edaa8e evidence/p9/gates-p9c.log`):

| Gate | Result |
|---|---|
| per commit (3): build, `go vet`, `go test -count=1` of the 8 packages of `gates.sh` | `ok` × 8 for every commit |
| per commit: `go test` of metrics (extra, `evidence/p9/gates-p9c-extra.log`) | `ok` × 3 |
| `gofmt -l pkg/ cmd/`, `go build ./pkg/... ./cmd/...`, `go vet` allocate, framework, conf, metrics | no output; exit 0; exit 0 |
| `go test -race -count=1 ./pkg/scheduler/...` | 58 `ok`, 0 `FAIL` |
| `go test -race -shuffle=on -count=1` allocate, framework, gang | `ok` × 3 |
| `make lint`, `make verify` (`GOTOOLCHAIN=go1.26.11`) | `SUCCESS: golangci-lint verified.`; `hack/../pkg up to date.`; clean after the cleanup |

Forced-on suites on `079edaa8e` (`evidence/p9/suite-forced-p9c-{1..4}.log`, the four sets of §10): 57 packages `ok`, only
`actions/allocate` fails, with 159 / 209 / 310 / 181 lines. The families are those of §10 plus
`TestAllocateOrderRetryPrechecksUnschedulableJobCache`, which asserts the record of the search without the fit bound and
so fails where the fit bound is forced (also without `orderRetry`: the fourth set). No test fails without `orderRetry`
that passes with it.

## 13. Cleanup

Done at the end of the last round, after P9b: see `subagents/p9b-implementer-report.md` §12. Nothing of the scratch
harness is in a commit; `git status` of `volcano-015-p9` is clean on the three branches.

## 14. Review findings and what was done

Review: `subagents/p9-code-review.md` (of `1a520955f..21618f104`, tag `review/015-p9a`). Dispositions:
`subagents/p9-review-dispositions.md`. Every item is answered here. The fixes are **in the five P9a commits** (rebuilt;
`git range-diff review/015-p9a...<P9a tip>` or `git diff review/015-p9a <P9a tip>` shows them), P9c is rebased on top.

### 14.1 Code (section A)

| # | What was done | Where | Test |
|---|---|---|---|
| **A1** Finding 1 | **E1 first: confirmed.** The reviewer's row, unchanged, at `21618f104`: job unplaced, `{0, step_bound}` in the rack, the zone and the cluster, for all three searches (`evidence/p9/review/e1-before-fix.txt`). **Fix:** a trial of the search now notes how the queue of the worksheet hands the subJobs out (`trialSubJobs.noted/waiting/takenBack/early`): when a subJob that was taken back with tasks left is handed out again while another subJob has not been handed out, the trial did not handle the subJobs as a trial in the order of the worksheet does (`jobTrial.leftoversEarly` → `blockedCandidate.asOrdered = false`), and the retry does **not** remember the worksheet order as tried for that candidate (`retryWithOtherOrders`: `if candidate.asOrdered { promoted.remember(nil, …) }`). The first step then tries that order as an ordered trial (leftover pods last). Noted only for jobs the retry can concern (`notesForOrderRetry`), so the off path is untouched. | `order_retry.go` (`trialSubJobs`, `subJobsOf`, `pop`, `push`, `failedTrial`, `retryWithOtherOrders`), `allocate.go` (`jobTrial.leftoversEarly`) | row "a SubGroup whose other pods the search places before the next SubGroup" (fixture with the `priority` plugin): `{rack: {1, succeeded}}`, pods `high-0` and `low` placed |
| **A2** N2 | `left.nominations.restore()` before **every** trial of the retry: each order starts from the nominations the search left. | `retryWithOtherOrders` | row "a SubGroup whose nominated node another SubGroup takes in an order that is given up" (`nominatedPoolMoveFixture`): zone `{2, succeeded}`, x on its nominated node. Without the line the row fails (3 retries, x elsewhere) — checked by removing it. Mutation N-A2 in the list. |
| **A3** N3 a–c | Counter renamed to `volcano_subjob_order_retry_candidates_total{end_reason}` (`RegisterSubJobOrderRetryCandidate`): it counts candidates, with and without a trial. New counter `volcano_subjob_order_retry_trials_total` (`RegisterSubJobOrderRetryTrial`): the job trials the retry made. Log line renamed to "Retry of job in hyperNode with other orders of its subJobs ended" (true of a candidate without a trial). Help texts, `docs/design/metrics.md`, user guide follow. | `metrics/metrics.go`, `order_retry.go` | `TestRegisterSubJobOrderRetryCandidate`, `TestRegisterSubJobOrderRetryTrial`; the table test asserts both counters for every row (candidates by end, trials = sum of the retries) |
| **A4** N3 e | The summary line is at `V(3)` only for a candidate in which at least one trial of the retry was made; a candidate that ends without a trial is logged at `V(4)`. The metric counts both. | `endOrderRetry` | `TestAllocateOrderRetryLogs`: four rows (V(3)/V(4) × a job tried again in every candidate / a job with candidates without a trial, `fewerPodsFixture`) |
| **A5** N9 | `notesForOrderRetry(job) = options.orderRetry && job.ContainsSubJobPolicy()`: no notes are made for a job without SubGroup policy and its trials do not note the queue. | `allocate.go` | Not observable from outside (such a job never has a blocked subJob, so no candidate was ever noted for it; only the memory of the notes differs). Row "a job without SubGroups that fits no rack" in `TestAllocateOrderRetryPlacesTheSame` pins what is observable: same reports, state, callbacks, counters untouched. The mutation that drops the condition is listed as `equivalent` with this reason. |
| **A6** N6 | Comments: `subJobOrder.needsEverySubJob` names the exception (a subJob whose tasks need tasks of another subJob first, as with a required pod affinity); `needsEverySubJob` names the assumption about `gang`. User guide: the two assumptions (14.4). | `order_retry.go` | — (comments) |
| **A7** N5 | Accepted as implemented; the reviewer's reason is now the comment where the mark is made: a job that the retry places is recorded like one the search places, also when it has tasks left — a job that is ready is not tried again in another order when it is searched for them, and a job that waits is not kept in the cache. | `retryWithOtherOrders` (comment) | `TestAllocateOrderRetryUnschedulableJobCache` (unchanged) |
| **A8** N4, N7, N8 | Recorded, no change. N7 has missing test 5 (`TestAllocateOrderRetryAlone`). | — | — |

### 14.2 Behaviour decisions (section B)

- **B1 (D1 / Finding 4) accepted:** the retry keeps the first trial that works, also when the job only waits, also
  within a tier and with `subGroupJobRankVerifyEnable`. Pinned by the rows "a job that must fit a rack: the first rack
  is being released, and the second rack is free" (the job waits in the first rack, all three searches) and its control
  ("… in use …": bound in the second rack) in `TestAllocateOrderRetryKeepsWaitingTrial`; the user guide says it
  (14.4). Open item for upstream review, not done: follow P6's preference within a tier.
- **B2 (N1) accepted, documented, and now pinned:** row "… the second rack is free and scored higher": the searches
  that try the candidates of the job by name keep the waiting trial in the first rack; the search that ranks them
  (`subGroupJobRankVerifyEnable`) tried the second rack first, so the retry does too and the job is bound there.
- **B3 (D2–D7)**: no change; D6 is superseded by A3; D7 holds after A1.
- **B4**: P9b is in progress as the third branch (report `subagents/p9b-implementer-report.md`). The cost paragraph of
  the user guide carries Finding 2's content until P9b's measurements replace it.

### 14.3 Tests (section C; numbers are those of section 5 of the review)

| # | Test | Result |
|---|---|---|
| 1 | `TestAllocateOrderRetry` row "a SubGroup whose other pods the search places before the next SubGroup" | A1 |
| 2 | `TestAllocateOrderRetryBeforeLaterJob`, now a table: "a job that the retry places" (as before) and "a job that the retry does not place" (`nowhereFixture` + a later job of one pod for the second rack) | later job on the same node with and without the argument; `describeSearchResult` and `describeSearchState` equal; allocates − deallocates = pods held (1); the retry did make trials |
| 3 (E3) | `TestAllocateOrderRetryBeforeNextSession`: two sessions on one cache with one action, `nowhereFixture` and `nominatedNowhereFixture`; the second session runs without the argument | start state and end (result + state) of the second session equal whether the first session retried or not. Fails when the restore of `Pod.Spec.NodeName` or of the nominations is removed (checked both). |
| 4 | row "a job that must fit a zone and fits only across two" | P9a: `rack-0 {1, step_bound}`, `zone-1-rack-0 {1, front}`, `zone-0 {1, step_bound}`, `zone-1 {1, front}`; no summary for the cluster; job unplaced |
| 5 | `TestAllocateOrderRetryAlone` (no `deterministicTieBreakEnable`) | the contention job is placed: x second rack, y first |
| 6, 12 (E2) | row "SubGroups that are placed with fewer pods than they have, in racks that hold them" (`fewerPodsFixture`, the reviewer's scenario with `example.com/device`) | **E2 confirmed**: unplaced with and without the argument although racks 1 and 2 hold the job; P9a ends `rack-0 {1, step_bound}`, `rack-1/2 {0, step_bound}`, zone and cluster `{0, promoted_subgroup_blocked_again}`. This is the committed example of a miss. |
| 7 | `TestAllocateOrderRetryKeepsWaitingTrial` rows of B1 / B2 | see 14.2 |
| 8 | A2's row | see 14.1 |
| 9 | row "a SubGroup the job does not need goes first with one it needs" | placed after 3 retries in the zone (`{3, succeeded}`): the optional SubGroup is promoted with a needed one, takes a rack, and the job is placed without it in the end |
| 10 | rows "a pod outside the SubGroup policy, in a job that needs every pod" / "… that needs its SubGroups only" | placed in the zone after 1 retry in both; in the second rack the retry ends `front_subgroup_unplaced` in the first and `nothing_blocked` in the second (the trial goes on past y, places x and the loose pod, and no subJob is blocked after another) |
| 11 | R2 | **not constructed**, stays `uncovered` in the mutation list: the ranked search notes a candidate at its *second* trial only when the first trial left the job waiting and the second fails; with the same session state and the deterministic tie-break the second trial repeats the first. A construction needs random ties (not repeatable). |
| — | `TestAllocateOrderRetryWithUnusableScore` | self-contained now: row "the second rack has a score that can be used" (−1) → placed; row "scored negative infinity" → unplaced |
| — | `wantRetried = 15` in `…OfEqualSubGroups` | still exact after A1–A5: kept exact |
| — | `jobTrialLine` | comment that the tests rely on the text of the upstream line |

### 14.4 Documentation (section D)

`docs/user-guide/how_to_configure_scheduler.md` notes rewritten; every row of the review's table:

| Review row | Now |
|---|---|
| "fits no HyperNode" | "the search finds no HyperNode for a job" in the table row, the first note, the cost note, `docs/design/metrics.md`, the help text and the header comment of `order_retry.go` |
| waiting sentence (Finding 4), order within a tier (N1) | new note: the candidates are not compared; a job that can wait in a HyperNode waits there, also when it would be bound in a wider one or in another one of the same tier, also with `subGroupJobRankVerifyEnable`; it holds its nodes in the session without running. Order: narrowest tier first, within a tier the order of the search (by name, or by rank with `subGroupJobRankVerifyEnable`); jobs the retry places use the first candidates by name in which an order works. Each sentence has a row (14.2). |
| "An order that was tried … is not tried again" + D4 | kept (true after A1) with: the pods a SubGroup has beyond `subGroupSize` are handled after every other SubGroup in a trial of the retry; the trial of the search counts as the trial of its order when it handled these pods last as well |
| `nothing_blocked` | "… jobs that need fewer SubGroups than they have and … jobs that have pods they do not need, such as a pod that is left of a SubGroup which runs already" |
| guaranteed class (Finding 3) | "… every SubGroup has the same number of pods and is placed with all of them at once (its `subGroupSize` is the number of its pods) …"; the list of jobs without guarantee gains "whose SubGroups are placed with fewer pods than they have" |
| N6 | new note "The retry rests on two assumptions" (`gang`'s reading of `minMember`/`minSubGroups`; a SubGroup without room while nothing else is placed is taken to have none in any order — not so with required pod affinity among the SubGroups). The second is stated from the rule; no test places such a job. |
| cost (Finding 2) | "paid only for jobs for which the search finds no HyperNode and in which a SubGroup had no room after another"; numbers with the argument alone (0.59 s → 15.2 s at 32 SubGroups, measured; 128 SubGroups 8.5 s without, "not measured, by the same factor about 18 minutes") and with the three other arguments (0.05 s → 1.3 s; 0.4 s → 43 s); new note: the session handles its jobs one after the other, so the other jobs wait, in every session; log volume at verbosity 3 (E4: 3,326 → 106,218 lines, 52,529 → 1,680,838 lines / 230 MB with the argument alone); "Do not turn the argument on in a cluster that has jobs of many SubGroups which can stay pending." |
| "Every candidate that was tried again is logged at verbosity 3" | "Every candidate in which the job was tried again … A candidate in which the retry ended without a trial … at verbosity 4, with `retries=0`"; both counters named |
| "does not depend on the other arguments" | "works without the other arguments …; the order of the candidates within a tier, and so the HyperNode the job is placed in, follows the search that is configured" |
| cache | "… with the rejections of the trial that placed it and of the other candidates of its tier that it can still use" |

Added beyond the table: "The jobs handled after it in the session, and the next session, find what they find without
the argument" (rows 2 and 3).

### 14.5 Experiments

- **E1** confirmed (14.1, A1). **E2** confirmed (row 6/12). **E3** is row 3: equal.
- **E4** (log lines of one session, 2 zones, 2 × 16 SubGroups of 8 tasks, one rack short by pool; klog captured):
  at `V(3)` ranked 3,326 → 106,218 lines (×31.9), search that tries all 52,529 → 1,680,838 (×32.0, 7 MB → 230 MB); at
  `V(4)` ×31–33. Before and after A4 the same (`evidence/p9/review/e4-log-lines-before.txt`, `…-after.txt`): in this
  workload every candidate that is logged had trials; A4 removes the lines of candidates without a trial, which are few
  against the lines of the trials themselves. The volume is in the trials, as the reviewer wrote; it is in the user
  guide now.

### 14.6 Harness (section E)

- Provenance: the file that produced the P9a differential before the review was overwritten at 04:33 by the P9c
  version (which only adds the three end reasons of P9c and the "record completed" class). I cannot restore it byte
  for byte. The results of before the review are kept in `evidence/p9/differential/before-review/` with the P9c-era
  harness in `evidence/p9/harness/before-review/`, and are **superseded**: every differential was rerun after the
  review fixes with **one** harness version, the one now in `evidence/p9/harness/` (sha256 in 14.7).
- The generator has the option `P9_PRIORITY=1`: the `priority` plugin orders the subJobs, the pods of a SubGroup have
  priority 0, 100 or 200, and half of the SubGroups have a pod more than they are placed with. The draws are made only
  with the option, so the other runs use the scenarios of the earlier runs. The end line is the renamed one and the
  logs are read at `V(4)`.
- Still not generated (as the reviewer listed): nominations, PodGroup anti-affinity, queue node filters,
  ResourceClaims, several sessions per scenario, random ties. These have hand-made rows only.

### 14.7 What was rerun after the fixes

| What | Result | Evidence |
|---|---|---|
| unit tests of allocate, metrics, conf | pass | gates |
| gates on the five rebuilt commits | all ok | §10, `evidence/p9/gates-p9a.log` |
| forced-on suites | §10 | `evidence/p9/suite-forced-p9a-*.log` |
| off-path comparison with `1a520955f` | 1,600 scenarios × 6 sets byte-identical | §5 |
| on/off differential, chunks of 960 sessions | 15 runs × 800 scenarios, 0 problems | §5 |
| mutation list (81) | §7 | `evidence/p9/mutation-check-p9a.log` |
| benchmark rows with the argument (32 SubGroups) | callback counts unchanged | `evidence/p9/benchmark-p9a.txt` |
| P9c rebased, its differentials, gates, mutation list | §12 | |

Harness that produced every differential of this report (sha256): `5c64cb4e557a3edb…` `zz_p9_gen_test.go`,
`e18c5694775e4c3c…` `zz_p9_diff_test.go` (full sums: `sha256sum evidence/p9/harness/zz_p9_*.go`).

## 15. Second pass of the code review: findings and what was done (P9a, P9c)

Review: `subagents/p9-code-review.md`, "# Second pass", parts 1 and 2; dispositions:
`subagents/p9-review-dispositions.md`, "# Second pass" (F1, F2). Part 3 (P9b: F3, F4) is answered in
`subagents/p9b-implementer-report.md` §13. The reviewed tips are tagged `review/015-p9a-2` (`d942869d7`) and
`review/015-p9c` (`079edaa8e`). **The tips after the second pass and the regression review (§16): P9a `188a426f9`, P9c `c3bef561a`** (commit lists
in §15.6).

### 15.1 The two findings

| # | Experiment first | Fix | Test |
|---|---|---|---|
| **F1 = S2-1** (P9a): the search's trial was remembered as the trial in the worksheet order also when the queue handed one SubGroup's leftover pods out again and again where an order takes turns | **E5 confirmed** (`evidence/p9/review/e5-before-fix.txt`): the reviewer's row, unchanged, at `d942869d7` → the job is unplaced, `{0, step_bound}` in the rack, the zone and the cluster, in all three searches | `trialSubJobs` keeps the sequence in which a trial in the worksheet order hands the subJobs out from here on (`expected`: the order of the worksheet, then every subJob that is taken back, appended) and sets `diverged` when the queue hands out another subJob than the first of them. `jobTrial.otherSequence` → `blockedCandidate.asOrdered`. This is the comparison of the whole sequence the reviewer asked for; it covers Finding 1's case as well (the `waiting` / `takenBack` / `early` bookkeeping is gone). When the two sequences are the same nothing changes; when they differ the candidate costs one trial more, which is counted as a step | the reviewer's row, unchanged: "a SubGroup whose other pods the search places before the other pods of the next SubGroup" → `{1, succeeded}` in the rack, two pods of each task placed. Finding 1's row still passes |
| **F2 = S2-2** (P9c): capacity and count charged the pods of a SubGroup that is nominated to nodes outside the candidate to the candidate | **E6 confirmed, with one change to the scenario** (`evidence/p9/review/e6-before-fix.txt`, scratch test `zz_e6_test.go` beside it): with N of **two** pods, `d942869d7` ends rack 0 `{1, succeeded}` and `079edaa8e` ends rack 0 `{0, capacity_short}` (and places the job in the zone after one retry). With N of **one** pod, as the reviewer wrote it, the finding does not show: see below | `retryPrechecks.nominated` holds the HyperNodes that subJobs of the worksheet are nominated to and are placed in wherever the candidate is — exactly the case in which `nominationSatisfiesHyperNodeConstraints` returns true without looking at the candidate: neither the job (hard topology, hard PodGroup anti-affinity) nor the subJob must fit a HyperNode. `skip` takes neither the capacity nor the count for a candidate that does not hold every usable node of such a HyperNode (`view.rankNodes`, the nodes `allocateFromNomination` places the tasks on). Where the nominated nodes are inside the candidate, or the nomination must lie inside it to be used, the tasks are placed inside in any case and are counted as before. "Same usable nodes" is unchanged | row "a SubGroup that is nominated to another rack, in a job without network topology" (`nominatedOutsideFixture`): `{1, succeeded}` in the rack; it fails at `079edaa8e` |

**An observation from E6 that is not mine to fix.** A SubGroup of **one** pod loses its nomination in the first trial
that allocates the pod: `api.SubJobInfo` clears `NominatedHyperNode` "if the subJob scaled down to 0"
(`pkg/scheduler/api/sub_job_info.go`), and the status update of its only task removes and adds the task, so the
subJob has no task for a moment. The discard of the trial does not bring the nomination back. From the second trial
of the search on, and in every trial of the retry, such a SubGroup is placed like one that was never nominated. This is
in `1a520955f` and has nothing to do with the retry; with it, the reviewer's one-pod scenario ends rack 0
`{3, step_bound}` at `d942869d7` because rack 0 is short in fact. It means that a gang preemption for a SubGroup of
one pod is honoured in the first candidate only.

**A trace of a failed retry, found by the new family of the differential (not by the review).** F2 made me add
scenarios in which preemption nominated a SubGroup to a node (`P9_NOMINATED=1`). The P9c-against-P9a dumps of these
families were identical, but the on/off differential of P9a reported 62 problems in 11 of 1,600 scenarios
(`evidence/p9/differential/on-off-p9a-second-pass.txt`, Part B): after a retry that placed the job nowhere, tasks kept
`task.JobAllocatedHyperNode` of a trial. `allocateFromNomination` writes the HyperNode into every task of the subJob
before it allocates them, and a task for which the nominated node has no room has no statement that undoes it. The
search has the same leftover; the retry made more of them, which "leaves no trace" forbids. Fix:
`searchLeft.placements` keeps the field of every task before the first trial of the retry and `restore` puts it back.
Test: `TestAllocateOrderRetryKeepsNominations`, row "another SubGroup takes the room of the nominated node first"
(`nominatedNoRoomFixture`; fails without the restore; mutation N13). After the fix the two families report 0
problems on P9a, P9c and P9b (Part C of the same file, and the P9c/P9b files).

### 15.2 Notes of part 2

| Note | Answer |
|---|---|
| N11 "same usable nodes" is the design's rule, not a proof | agreed; no code change. The user guide no longer says "a trial in it would repeat one that was made" (§15.4) |
| N12 a SubGroup that waits already is counted with one pod; `needsEverySubJob` asks ready, not "ready or pipelined" | recorded, not changed: not reachable with allocate before the actions that pipeline tasks. The effect would be a candidate left out although the job could wait there (N12) or a retry given up at the front (the assumption stated in the user guide) |
| N13 a node with ≥ 2^53 of a resource idle or releasing, most of it promised | no change. `TestFreeResources` pins it: such a resource is "not counted" and never short, also when little of it is free |
| N14 the cache wakes the job when a pod is deleted, not when it starts terminating | user guide (§15.4); checked in `plugins/predicates/hintprovider/resource_fit_provider.go` (Pod `Delete`, and scale-down updates) |
| N15 | nothing to do |

### 15.3 Missing tests of part 2 (section 2.5)

| # | What | Done |
|---|---|---|
| 1 | S2-2's row | yes (§15.1) |
| 2 | a candidate that passes only through resources that are being released | no new row: `TestAllocateOrderRetryKeepsWaitingTrial` shows it by its outcome and mutation P17 ("resources that are being released do not count as free") is noticed; `TestFreeResources` has the row "what is being released" |
| 3 | a node on which another job's task waits | `TestFreeResources`, rows "not what a task waits for" and "a node that is promised more than it has takes nothing from another" (direct test of `freeResources`; no session with a pipelined task of another job) |
| 4 | pods per node | row "a zone with the CPUs of the job and room for fewer pods than the job has" in `TestAllocateOrderRetryPrechecks` → `capacity_short` |
| 5 | P11, P19, P20 | P19 and P20 are covered now (`TestFreeResources`: "a node with too much to count", "nodes with too much to count in all") and no longer marked; **P11 (a task behind the Volcano scheduling gate) is still not covered** |
| 6 | count with two tier limits in one job | **not added**; mutation P23 ("a subJob that may use a wider tier is counted with those that must fit the narrower one") is noticed by the existing rows |

### 15.4 Documentation corrections of part 2 (section 2.6) and of part 1

| Sentence | Now |
|---|---|
| "… or when a trial in it would repeat one that was made" | "… or when a candidate before it has the same usable nodes" |
| "have less of a resource free, idle or being released" | "…, idle or being released and not promised to a pod that waits for it" |
| "the free resources of its nodes tell that no order places the job in it" | true with F2; the note ends with the case in which the checks are not made (a job without network topology with a SubGroup nominated to nodes outside the candidate) |
| "it is left out and costs nothing" | "costs no trial" |
| "is recorded with a rejection by the resources that names all its pending pods and no node, so that it is looked at again when resources are released on any node" | "is recorded, when the search recorded anything for it, with a rejection … so that it is looked at again when a pod is deleted on any node, which is later than when the pod starts terminating" |
| part 1: "the trial of the search counts as the trial of its order when it handled these pods last as well" | "…the pods … are handled after every other SubGroup, and the SubGroups that have such pods take turns. … the trial of the search counts as the trial of its order when it handled the SubGroups in the same sequence" |

### 15.5 What was rerun, and what changed in the numbers

Everything below is on the final tips — P9a `188a426f9`, P9c `c3bef561a` — or on trees with the same production code
(the differentials ran before the tests and documentation of §16 were added: P9a `5ec9d5bbf`, P9c `db6dba248`; the
only difference to the tips is in `*_test.go` and `docs/`). One heavy job at a time, `GOFLAGS=-p=4 GOMAXPROCS=8`,
every test process under `systemd-run --scope -p MemoryMax=16G -p MemorySwapMax=0`, at most 960 sessions per process.
The logs of the state the second pass read are in `evidence/p9/before-second-pass/`.

| What | Result |
|---|---|
| **Gates P9a** `tools/gates.sh … 1a520955f 188a426f9 evidence/p9/gates-p9a.log` (13:17–13:26 UTC) and `gates-p9a-extra.log` | per commit (5): build, vet, tests of the 8 packages `ok`; `go test -race -count=1 ./pkg/scheduler/...` 58 `ok`, 0 `FAIL` (allocate 89 s); `-race -shuffle=on` allocate, framework, gang `ok`; `make lint` SUCCESS; `make verify` up to date, `git status` clean after the cleanup; metrics `ok` in every commit, `gofmt -l` empty, `go build ./pkg/... ./cmd/...` exit 0, vet exit 0 |
| **Gates P9c** `… 188a426f9 c3bef561a evidence/p9/gates-p9c.log` (13:26–13:33) and `gates-p9c-extra.log` | the same, 3 commits; race suite 58 `ok`, 0 `FAIL` |
| **Forced-on P9a** `evidence/p9/suite-forced-p9a-{1..4}.log` | 57 packages `ok` in every set, only `actions/allocate` fails. Failing top-level tests / failing tests and subtests: `orderRetry` 11 / 187 (was 10 / 162); `deterministicTieBreak, rankVerify, orderRetry` 26 / 237 (25 / 212); all six 42 / 343 (40 / 313); the five without `orderRetry` 35 / 183 (34 / 178). The tests that fail in addition are the two new ones that assert the behaviour without a switch: `TestAllocateOrderRetryWritesTheSame` when `orderRetry` is forced (its sessions without the argument then make the retry), `TestAllocateOrderRetryWakesPodLeft` when `fitBound` is forced (its rows without the fit bound expect the record to name the node). No test stopped failing |
| **Forced-on P9c** `evidence/p9/suite-forced-p9c-{1..4}.log` | 57 `ok`; 12 / 187 (11 / 159), 27 / 237 (26 / 209), 43 / 341 (41 / 310), 36 / 184 (35 / 181); the same two tests in addition |
| **Mutation rows of the changed lines** (`evidence/p9/mutations-p9a.json`, `mutations-p9c.json`: the lists regenerated and validated against the tips — every `old` occurs exactly once; `mutation-check-p9{a,c}-changed.log`) | P9a at `188a426f9`: 9 rows (N1–N6 with N5b and N5c for F1, **N13** "the HyperNode that a trial of the retry wrote into a task is not put back"), **9 noticed**. P9c at `c3bef561a`: 17 rows (the 9 of P9a; P16, P17, P19, P20; P30–P33 for F2): **15 noticed, P31 and P32 equivalent**. P30–P32 did not compile as I first wrote them (an unused variable); rewritten, P30 is noticed and P31 and P32 ("a nominated subJob of a job / a subJob that must fit a HyperNode is taken to be placed anywhere") survive. Reading shows why: a nomination that must lie inside the candidate to be used is cleared by the first trial of the search in a candidate that does not hold it, so when the retry starts the subJob has no nomination or every candidate holds the nominated HyperNode — the two conditions state when a nomination is used wherever the candidate is, and dropping one changes nothing that can be observed (`evidence/p9/review/p32-equivalent.txt`, with a row that I tried in order to notice P32 and did not commit). The other rows of the lists (75 and 99) were run on the earlier tips (`before-second-pass/mutation-check-p9{a,c}.log`); P11 (a task behind the Volcano scheduling gate) and R2 stay marked uncovered |
| **Argument off**, the final trees against `1a520955f` (`evidence/p9/differential/off-path-base-vs-p9{a,c}-final.txt`) | 14 chunks per tree, 2,240 scenarios × 6 sets = 13,440 sessions: **byte-identical** dumps (placements, task states, messages, node resources, cache records, callback counts) for P9a and for P9c (14:05–14:09 UTC). The same on the trees of `dbaa872e8` / `4dd951947` (`off-path-base-vs-p9{a,c}-second-pass.txt`) |
| **On against off, P9a** (`evidence/p9/differential/on-off-p9a-second-pass.txt`) | 15 runs × 800 scenarios on the tree of `dbaa872e8` (F1): 0 problems; the jobs the retry places are those of §5.2 (65 of 1,428; 78 of 802; 25 of 685; 66 of 1,891 with 13 other jobs that lose their place). The two `nominated` runs on that tree: 62 problems in 11 of 1,600 scenarios — the trace of §15.1. On the final tree: the two `nominated` runs and three spot runs (single-1, multi-11, priority-41), 5 × 800 scenarios: **0 problems**; the retry places 14 of 275 jobs (`nominated`) and 27 of 621 (`nominatedmulti`, 6 other jobs lose their place) |
| **On against off, P9c** (`evidence/p9/differential/on-off-p9c-second-pass.txt`) | 11 runs on the tree of `4dd951947` (F1, F2): 0 problems; on the final tree 9 runs (noterminating-31, priority-41/42, prioritymulti-43, nominated-61, nominatedmulti-62, single-1, multi-11, strict-21): **0 problems**; the retry places the same jobs as P9a in the runs both made |
| **P9c against P9a**, the retry on in both (`evidence/p9/differential/p9c-against-p9a-second-pass.txt`, and `p9c-against-p9a-final.txt` for the rerun on the final trees) | 20 chunks, 3,200 scenarios × 6 sets = 19,200 sessions: **18 identical**; the two `priority` chunks differ in the recorded HyperNode of a SubGroup and in the messages that quote it only (2 and 96 lines; the Recorder defect of §9), and are identical in the classes of the jobs, the placements, the task states and the node resources; no job is placed by one tree only. Task attempts 389,325 → 267,374 (−31.3 %) in the families of §5, 299,524 → 222,039 (−25.9 %) in the three `nominated` families (1,440 scenarios, new). The numbers are the same on the trees of the second pass and on the final ones. In the random `nominated` scenarios P9c and P9a placed the same jobs before F2 as well: the loss of S2-2 needs the hand-made case of E6 |

What changed in the numbers of §0–§12: nothing in what the retry places. New are the `nominated` families (F2) and the
tests of §16. The statement of §3 on the argument off is corrected (two differences, D9).

### 15.6 Commits after the second pass

`git log --oneline 1a520955f..188a426f9` (P9a) and `188a426f9..c3bef561a` (P9c); every commit has the sign-off and the
Copilot trailer; nothing is pushed. The tips the reviews read are tagged `review/015-p9a` (`21618f104`),
`review/015-p9a-2` (`d942869d7`), `review/015-p9c` (`079edaa8e`); the regression review read `dbaa872e8` / `4dd951947`.

| Commit | Against the commit the second pass read |
|---|---|
| `85d3e7223` feat(metrics): count the candidates and the trials of the retry with other orders of the SubGroups | `docs/design/metrics.md`: the counter of the trials is exported with 0 from the start (D6); message |
| `d52e23894` feat(allocate): let the Recorder drop and restore the decisions for the subJobs of a job | unchanged |
| `e537c05e4` feat(allocate): add an option to try a job again with other orders of its SubGroups | F1 (`trialSubJobs.expected` / `diverged`, `jobTrial.otherSequence`), the placement restore (`searchLeft.placements`), the rows and tests of §15.1 and §16.2 |
| `8ff897968` test(allocate): benchmark a job that is one rack short in every zone | unchanged |
| `188a426f9` docs: describe subJobOrderRetryEnable | the sentences of §15.4 (part 1) and of §16.1 (D2, D3, D5, D6) |
| `f3d8a5eee` feat(metrics): count the HyperNodes that are not tried again with other orders of the SubGroups | unchanged |
| `bf6fe65b5` feat(allocate): leave a HyperNode out of the retry when its free resources cannot hold the job | F2 (`retryPrechecks.nominated`), `TestFreeResources`, the rows of §15.1 and §15.3, T8 |
| `c3bef561a` docs: describe the candidates that subJobOrderRetryEnable does not try again | the sentences of §15.4 (part 2), D2 |

### 15.7 The Recorder (decision of the coordinator)

The defect of §9 (`evidence/p9/recorder-stale-decision/README.md`: the Recorder keeps the subJob decisions of trials
that were given up and applies them at a later commit of the job in the session) is **not fixed in this stack**: a fix
changes what is recorded with every argument off. It is recorded as a pre-existing issue of `1a520955f`; the scratch
test stays in the evidence folder.

## 16. Behaviour and regression review: what was done (P9a, P9c)

Review: `subagents/p9-regression-review.md` (independent harness; argument off byte-identical, no illegal placement,
a job the search places never touched, no trace of a failed retry over consecutive sessions). Decisions:
`subagents/p9-review-dispositions.md`, "Behaviour and regression review", G1–G7. The parts that concern P9b (D1, D4,
D7, T5, T7 and the variant that was measured) are answered in `subagents/p9b-implementer-report.md` §14 and §15. No
production code changed for this review: the trees of the final tips differ from the trees the differentials of
§15.5 ran on in tests and documentation only.

### 16.1 Documentation (section 7 of the review)

| # | Where | What it says now |
|---|---|---|
| D2 | the note on the candidates that are too small (P9a), which P9c folds into the note "Where the free resources tell that a candidate is short" | "The search does not try the candidates whose free resources (idle or being released) are below the `minResources` of the PodGroup" (was: "total resources") |
| D3 | the note "A job that is still not placed reports what it reports without the argument" | adds: with the `UnschedulableJobCache` feature gate this holds for the session in which the job is searched; without the argument the job can be cached, and while the cache leaves it out its pods and its PodGroup report that the pod group is not ready, without the reasons of the HyperNodes and nodes; a job that was tried again is not cached, is searched in every session and keeps the reasons of the search. Shown by `TestAllocateOrderRetryWritesTheSame` |
| D5 | the note "The job is tried again only after the search ended without a HyperNode for it" | adds: "That is also so when the other order only leaves the job waiting for resources that are being released: the pods it has placed keep their nodes in every session until those resources are free, and a job handled after it that would have run on these nodes without the argument stays pending meanwhile, while neither of the two runs." Shown by T4 |
| D6 | `docs/design/metrics.md`, and the note on what is logged and counted | the counter of the trials is exported with the value 0 from the start of the scheduler, also when the argument is off |
| D9 | this report, §3 "Off" | corrected: two differences without the argument, the key in the V(3) line and the metric series |
| D8 | — | declined by the coordinator (G5): the Recorder defect is not described in the guide of the argument |

### 16.2 Tests (section 8 of the review)

| # | Test | What it shows |
|---|---|---|
| T3, the missing row | `TestAllocateOrderRetryWritesTheSame`: `nowhereFixture` and `nominatedNowhereFixture` × 3 searches × without and with the unschedulable job cache of the scheduler (`unschedulable.NewJobCache`); three sessions on one scheduler cache with a status updater that records (`recordingStatusUpdater`: it also puts a written condition on the pod of the cache and a written PodGroup status into the cache, as the API server and the informers do) and a `record.FakeRecorder` | without the cache: the same writes of pod conditions, the same writes of PodGroups and the same events in each of the three sessions, with the argument and without it; the retry makes trials in every session. With the cache: the same in the first session; without the argument the job is left out of the sessions 2 and 3 and its pods report `pod group is not ready, 3 Pending, 3 minAvailable; Pending: 3 Unschedulable`, without the reasons of the search; with the argument the job is never left out and writes in every session what it writes without the cache |
| **T4** (R1) | `TestAllocateOrderRetryBeforeLaterJob`, new row "a job that the retry leaves waiting" (`secondRackInUseFixture`: the job of `contentionFixture` with the second rack in use by a pod that is terminating; the later job has one pod of 1 CPU that selects the pool of the first rack) | off: the job nothing, the later job bound. On: the job waits (`waiting: 1 allocated, 1 pipelined`), the later job nothing. The plugins see as many tasks allocated and not deallocated as the jobs hold. Pinned as the accepted behaviour (G1). The outcomes are now told as bound / waiting / nothing (`describeOutcome`) in all rows |
| T12 | `TestAllocateOrderRetrySwitchedOff` (`podLeftFixture`, the analyst's C4) | after a session in which the retry placed the job with a pod left, the next session without the argument ends as with it: same result, state and writes, and no trial of the retry is made in either |
| T9 | `TestAllocateOrderRetryWakesPodLeft`, with the job cache of the scheduler and `JobCache.OnEvent` (fixture pattern of `TestAllocateQueueNodeFilterUnschedulableJobCache`) | the pod left is recorded with the node of the trial that is kept: it is left out of the next session; when the pod on that node ends it is searched and placed there; when a pod of another rack ends it is left out as before. With the fit bound see below |
| T8 | P9c: `TestAllocateOrderRetryPrechecksWakeJob` (`shortZoneFixture`, the job cache of the scheduler) | the job makes no trial, is cached and left out of the next session; when the pod that fills the first rack ends — a node for which the search alone records nothing without the fit bound — the job is searched again and placed (3 pods), in all three searches |
| T7 | P9b | see the P9b report §14 |
| T13 | — | not added (G5) |

**An observation from T9 (no change).** With `hyperNodeFitBoundEnable` the pod left is not recorded with the node.
On P9a the job is kept out of the cache: a trial of the retry in the first rack, which was given up, had that rack
left out by the fit bound for the other SubGroup, and a job that is placed while a HyperNode was left out for it is
not cached (`placedWithLeftOut`, the rule of P4). On P9c the racks are not tried again, nothing is left out by the fit
bound, and the pod is recorded with a rejection by the resources that has no hint key, so that a pod that ends on any
node has it searched again (verified not to come from the note of the prechecks: the record is the same with
`noteLeftOutOfRetry` disabled). Both are the safe direction — the pod is searched more often, never less. The test
asserts the wake-up by the node alone for the searches without the fit bound, and for all three that the pod is
searched and placed when its node has room.

### 16.3 Findings that needed no change in P9a and P9c

- **R1 / G1** (a job that only waits after the retry displaces a later job): accepted with B1; documented (D5) and
  pinned (T4).
- **R5 / G5** (the Recorder defect of §9 and §15.7): not fixed, not in the guide.
- **N2** (the node of a trial that was given up stays in `Pod.Spec.NodeName` of a pod that is left pending after a
  retry that places the job): this is `framework/statement.go` before P9; a failed retry puts the field back
  (`searchLeft.podNodes`), a retry that places the job keeps the trial as it is. Not changed; no reader of the field
  for a pending pod was found by the analyst or by me.
- **N3**: nothing to do.

### 16.4 Notes on the run

- The heavy jobs of this round ran one after the other (differentials, tests, gates ×3, forced-on ×3, off-path and
  retry dumps, mutation rows, the experiment of the P9b report §15), each under the 16G cap, with `-p=4` and
  `GOMAXPROCS=8`, at most 960 sessions per process; the 1-minute load average was between 1 and 3 of 32 whenever I
  checked before a start. No Kind, no docker, no subagent.
- A deviation from the workspace guide: I ran the task's Python scripts (`tools/mutation-check.py`, my generators and
  summaries) with the system `python3` instead of `uv run`. They use the standard library only; nothing was
  installed.
- A row "the same job when the nominated SubGroup must fit a rack" was added to P9c to notice mutation P32, squashed,
  and taken back when it did not (the gated tip `c3bef561a` is unchanged); it is kept as evidence
  (`evidence/p9/review/p32-equivalent.txt`).
- The worktree `volcano-015-p9` is left on the P9b branch, clean. The scratch directory is removed (P9b report §12).
