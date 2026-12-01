# Notes on `hypernode-filter-rank-verify.md`

Draft of `docs/design/hypernode-filter-rank-verify.md` for `volcano-sh/volcano`. Second round, written on 2026-11-30 after the stack was completed: P9a `188a426f9`, P9c `c3bef561a`, P9b `e39182339`, P5 `8f3f6bd99` on top of the commits of the first round.

- Read for this round: the user guide, `docs/design/scheduling-reason.md` and `docs/design/metrics.md` at `8f3f6bd99`; the code of the retry (`order_retry.go`, `order_retry_kinds.go`, `order_retry_prechecks.go`), of the declaration (`framework/session_plugins.go`, `api/types.go`, the plugins) and of the record (`decision_record.go`, `api/job_info.go`, `metrics/hypernode_search.go`) at that commit; `PROPOSAL_COMMIT.md` §6.8, §6.9, §7.15 to §7.19, §8; `perf/EXPERIMENT_SUMMARY.md`; the reports of P9 and P5 named in the brief. Read with `git show` and `git diff` only; nothing was checked out, built or run.
- For the two details of P5 that are still changing I also looked at the work-in-progress commit `3231c2278` ("not compiled yet") of the P5 branch, only to take the wording of the announced behaviour.
- Size: 550 lines, about 80,500 characters, ASCII only (first round: 410 lines, 52,400 characters). The growth is the retry in three parts, the decision record, the cost tables and the new section before the alternatives.
- Author: `VanderChen`, the login printed by `gh api user --jq .login`.
- Before the text goes upstream: remove every HTML comment. They name internal phases (P5, M1/M2) and the local commit `8f3f6bd99`.

## 1. Upstream conventions followed

Unchanged from the first round. Looked at, all at `21618f104:docs/design/`: `group-topology-affinity.md`, `unschedulable-job-cache.md`, `Network Topology Aware Scheduling.md`, `gang-aware-eviction-design.md`, `evictablefn-evolution-for-gang-eviction.md`, `hypernode-controller-standalone.md`, `queue-scoped-overcommit.md`, `scheduling-reason.md`.

| Convention | Taken from | What the draft does |
| --- | --- | --- |
| No YAML front matter. An author line directly under the title. | Forms found: `[@login](https://github.com/login); Mar 18, 2026` (`gang-aware-eviction-design.md`, `evictablefn-evolution-for-gang-eviction.md`, `scheduling-reason.md`); `Author: name · date` (`group-topology-affinity.md`, `hypernode-controller-standalone.md`); `@[login](url)` (`queue-scoped-overcommit.md`); none (`unschedulable-job-cache.md`). | `[@VanderChen](https://github.com/VanderChen); Nov 30, 2026`. The date is the day of writing; change it when the document is submitted. |
| Section set: Summary, Motivation, Goals, Non-Goals, Design, Risks, Alternatives Considered, Test Plan, Performance. | `unschedulable-job-cache.md` (closest in kind: a scheduler-internal change with performance evidence). "Compatibility and Rollout", "Implementation Plan" from `queue-scoped-overcommit.md` and `gang-aware-eviction-design.md`. | Summary; Motivation (terms, today's search, problems); Goals and Non-Goals; Design (overview + 11 numbered subsections); Configuration; Behaviour Changes and Compatibility; Observability; Performance; Known Limitations; What the Prototype Showed About This Proposal (new in the second round); Alternatives Considered; Test Plan; Rollout Plan; References. A separate "Status" paragraph closes the Summary (as `queue-scoped-overcommit.md` has a Status section). |
| Numbered design subsections, configuration table with Argument / Default / Description, diagnostics text in code spans. | `group-topology-affinity.md` Sections 6.2, 6.7, 6.9. | Design subsections 1 to 11; one configuration table; exact log and message texts in code spans. |
| One paragraph or list item per line, no hard wrap. | `group-topology-affinity.md`, `hypernode-controller-standalone.md`, `gang-aware-eviction-design.md`, `queue-scoped-overcommit.md`. (`unschedulable-job-cache.md` wraps at about 90 columns, the user guide at 120.) | Not wrapped: 550 lines for about 80,500 characters. Wrapped at 120 columns the same text would be roughly 1,000 lines; say so if a wrapped version is wanted. |
| Diagrams. | Upstream uses images under `docs/design/images/` or ASCII in `text` fences. | Two ASCII diagrams (the flow; the 0 of 4 to 4 of 4 example). No binary files. |
| Links. | Relative links between design documents; `[#NNNN](url)` for pull requests. | Relative links; the file name `Network Topology Aware Scheduling.md` has spaces, so the link is URL-encoded. |
| Vocabulary. | User guide of the stack (`how_to_configure_scheduler.md`): "argument", "HyperNode", "SubGroup", "trial", "left out". Upstream NTA document: "dry run", "gradient". | "argument" (not "switch"), "trial" (glossed once as dry run), "candidate" with "gradients" glossed once, "SubGroup" for the API object and "SubJob" for the scheduler object. |

New in this round: sub-subsections of Section 8 use `####` headings with numbers (8.1 to 8.4), as `Network Topology Aware Scheduling.md` does below its `###` headings. The new section "What the Prototype Showed About This Proposal" has no counterpart in the upstream documents I looked at; the nearest are "Risks and Mitigations" and "Performance Validation" of `unschedulable-job-cache.md`.

## 2. Where the approved design and the code differ

The draft follows the code in every row. "Design" is the final design of task 004; for the decision record also `subagents/p5-brief.md`.

### 2.1 Rows of the first round that still hold (code at `21618f104`, unchanged by the later commits)

| # | Topic | Approved design | Code | In the draft |
| --- | --- | --- | --- | --- |
| 1 | Baseline | `master` at `d423e427c` (§2.5) | `master` at `2006640ed` | Status line |
| 8 | Tie key | `hash(unit UID, HyperNode name, round)` (§4.3.8) | For HyperNodes the unit is the job ID and SubJob ID (namespace and name), not the PodGroup UID; for nodes the pod UID. A PodGroup recreated under the same name chooses the same HyperNode among ties (accepted, record §6.2 F3). Hash: FNV-1a plus the SplitMix64 finalizer. | Section 9, Behaviour Changes |
| 9 | Third rank key | Optional: "share of the unit already in the HyperNode" as a separate key instead of the tie bonus inside the `network-topology-aware` score (§4.3.4) | Not done; the bonus stays in the score. Result: the preference can apply or not apply differently under rank and verify (accepted, record §6.4). | Section 4 last paragraph, Behaviour Changes |
| 10 | When a tier is not ranked | Not in the design (§5.1 lists premises only) | A tier falls back to "try all, replay the best" when a score fails, is negative infinity or NaN, and when a job without SubGroups has an untried smaller HyperNode inside a candidate (`minResources` above the pod requests) | Section 4 |
| 11 | Reasons of a job that fits nowhere | "Chosen by a stable rule, by name" (§4.6) | Stronger: `trialDiagnosis` restores exactly what trying in name order leaves, so the text equals today's; one exception (leftover pods of a SubGroup that was placed before the job failed) | Section 5 |
| 12 | Rank of jobs with SubGroups | Score = sum over SubGroups of the score of the candidate itself (§4.3.6) | Same score, plus "ready before waiting within a tier" with a second trial of the waiting candidates; pods outside SubGroups count as one more SubJob; a tier with one candidate is not scored. Added after review found jobs going from bound to waiting (record §6.6). | Section 7 |
| 13 | Fit bound: needed pods | "From the same judgment the verification uses" (§4.2.3) | New extension point `SubJobMinTasksFn` / `Session.AddSubJobMinTasksFn`, declared by `gang`, combined by `Session.SubJobPlacementLowerBound` (at least 1) | Section 6 |
| 14 | Fit bound: guards | Not in the design | Never for the cluster-top HyperNode; no bound with scheduling-gated pods or more than 16 pod sizes; nodes that hold all pending pods are left to the trial; a resource is not counted on a node with 2^53 or more units idle or releasing | Section 6 |
| 15 | Fit bound: cache record | A skipped candidate writes a rejection without node key at once (§4.4) | Deferred: written only when the search ends with the job unplaced; a job that is placed while a HyperNode was left out is marked uncacheable for the session; no record when a trial placed nothing and left no rejection | Section 10 |
| 16 | Record for HyperNodes removed by the total resource check | To be fixed together, unconditionally (§4.4, §9) | Only with `hyperNodeFitBoundEnable`, or with `hyperNodeQueueNodeFilterEnable` for a narrowed job, and only to complete an existing record (user decision, record §5.4) | Section 10 |
| 17 | Early stop and the cache | Uncacheable whenever a search stopped early and tasks remain (§4.4) | Uncacheable only when an untried candidate stays reachable (`candidateStaysReachable`) | Section 10 ("others it can still use") |
| 18 | Fit bound: reported reason | `Schedulable` becomes `Unschedulable` (§10 step 4) | Also the other direction: a pod keeps `Schedulable` from an earlier trial when the last HyperNode by name is left out | Behaviour Changes |
| 19 | Usable region: where the switch is | A step with its own switch among the others (§10 step 6) | Plugin argument `antiaffinity.usable-region.enable` of `group-topology-affinity`; the nomination checks are unconditional | Configuration, Alternatives |
| 20 | Usable region: provider interface | A callback like `QueueNodeFilterFn` with a unit parameter that returns reasons for removed nodes; three kinds of provider (§4.9.1) | `JobNodeFilterFn(job, nodes) (usable, reason)`: one reason per plugin; two kinds exist (queue, job); the third (changes during a trial) belongs to SubGroup relations, out of scope. A wrong answer is intersected, not rejected with an error to the caller. | Section 2 |
| 21 | Usable region: placement annotation | The internal root name is not written to the annotation (§9) | `<cluster-top-hypernode>` is written for a job across top-level HyperNodes (accepted; the baseline does the same for soft topology) | Behaviour Changes, Known Limitations |
| 22 | Usable region: irregular trees | "Re-check on irregular trees" (§4.2.2) | The plugin detects an irregular topology when the session opens, logs one error and excludes by name for that session | Section 3, Configuration |
| 23 | Usable region: turning it off | The job cannot get pods back (§9, K12) | One missing pod is placed again; only pods missing in two domains at once keep a gang below its minimum pending (record §5.3 B9, §6.7) | Upgrade and rollback |
| 24 | Usable region: jobs kept off nodes and the cache | Not in the design | Such a job is marked uncacheable in every session | Section 10, Behaviour Changes |
| 25 | Ignored nominations | Log with reason category; a sentence in the message and a metric when every candidate ignores the nomination (§4.4) | V(3) log line only. A nomination that places only some tasks is given up when the node view narrowed the HyperNodes (not in the design). | Section 5, Observability, Known Limitations |
| 26 | Queue node filter | "Can change placement of jobs of limited queues" (§10.2 E1) | Additionally: a job that is placed without the argument can stay unplaced when `minResources` exceeds the pod requests | Behaviour Changes |
| 28 | Numbers | Prototype: 2.00 s to 0.046 s (20 jobs); 5% to 9% of SubGroup jobs move | Implementation: 2.83 s to 67 ms; about 5% | Performance, Behaviour Changes |

Row 7 of the first round (a retry trial that only waits is kept) still holds and is now row R7 below. Rows 2 to 6 and 27 of the first round are replaced by the tables below.

### 2.2 The retry at `e39182339` (P9a, P9c, P9b)

| # | Topic | Approved design | Code | In the draft |
| --- | --- | --- | --- | --- |
| R1 | Kinds, doubling, bound D | §4.5.1, §4.5.2 | Implemented as designed: promoted SubGroups of a kind double, orders that differ only within a kind are tried once, D = sum over the kinds of 1 + ceil(log2 m). First-round rows 2 and 4 are resolved. | Section 8.3 |
| R2 | What makes two SubGroups one kind | Same policy, same number of pods to place, pods pairwise the same in a list of fields; pods with a PVC, a ResourceClaim, pod affinity, a spread constraint or a nomination, and SubGroups with running tasks, are not comparable | Stricter in four ways: the pods are compared one for one in the order in which they are handled (review finding S2-3: sorted comparison took SubGroups with a large and a small pod in different order for one kind); ephemeral volumes are not comparable either; more fields are compared (scheduler name, scheduling gates, host network, preemptable, revocable zone, NUMA policy, the queue allocation gate annotation); a SubGroup with an allocated or a nominated HyperNode is a kind of its own | Section 8.3 "A kind" |
| R3 | Who has to declare the pod keys it reads | Filter and scoring plugins, the extender included (§4.5.1, §4.9.2) | Every enabled plugin that decides where a pod goes or whether its job counts as placed: also HyperNode gradients, node filters for queues and jobs, the allocatable function and the ready and pipelined functions (`Session.decidesPlacement`, review finding S2-4). Ten built-in plugins declare, seven do not. | Section 8.3 "Declaration by plugins" |
| R4 | Prechecks: for which jobs | "Same usable nodes" for every job; capacity and count only for jobs that need every SubGroup (§4.5.1) | All three only for jobs that need every SubGroup (as the brief of the phase says). A job without network topology of which a SubGroup was nominated to nodes outside the candidate is not checked (review finding S2-2). | Section 8.2 |
| R5 | Counting condition | The text of §4.5.1 uses the total free resources of the HyperNodes of a tier; the numbers of the design were measured with an additional per-node count (record §5.1 A17) | The text of the design: by the total free resources | Section 8.2 |
| R6 | `same_usable_nodes` | Listed with the checks that avoid useless trials | Not a proof: the tier limits of the SubGroups differ between the two candidates, so the orders can differ. No placement was lost for it in 19,200 sessions (record §6.8). | Section 8.2 says "its trials would repeat the trials made there"; see section 4 below |
| R7 | A retry trial that only waits | "Success: adopt" (§4.5.1) | Kept at once, also when a wider candidate or another HyperNode of the tier would bind the job; the ready-before-waiting rule of the ranked search does not apply to the retry. Accepted with its cost for other jobs (26 in 24,000 sessions); open for the user. | Behaviour Changes; follow-up in the new section |
| R8 | When the trial of the search counts as an order that was tried | Not in the design | Only when the search handled the SubGroups in the sequence a trial in that order does; not when it handled leftover pods of a SubGroup before another SubGroup (review findings of the first and second pass) | Section 8.1 says "the trial of the search counts as the trial of its order", without this condition; section 8.3 names the one retry of a job of one kind that follows from it |
| R9 | Metrics | Retries per candidate, count by end reason, task trials and time of the retry stage (§4.6, §11.2) | Two counters: `volcano_subjob_order_retry_candidates_total{end_reason}` (eight values) and `volcano_subjob_order_retry_trials_total`. No task trials, no time. The names changed against `21618f104` (`volcano_subjob_order_retries_total`), and so did the V(3) text (`Retry of job in hyperNode with other orders of its subJobs ended`). | Observability |
| R10 | Cache rule 4 | A job that made retry trials and has tasks left at the end of the session is uncacheable (§4.4) | Narrower: a job that the retry places and that has pods left is recorded under the normal rule; only a job that was tried again and is not placed is uncacheable. Rule 2 (candidates left out by the prechecks) completes a record and does not create one. | Section 10 |
| R11 | What kinds lose | "Not lossless" (§12.1), one mechanism, no number | Two mechanisms, 19% of the placements of the retry in scenarios where kinds are common; the second mechanism (doubling skips the numbers in between) is not in the design and has a deterministic case on a cluster | Section 8.4, new section |
| R12 | Assumptions of the retry | Not stated | Reads `minMember` and `minSubGroups` as `gang` does; takes a front SubGroup without room to have no room in any order (wrong with required pod affinity between SubGroups) | Section 8.4 |
| R13 | Scenario K36 of the design | 3 retries | 3 with kinds; 4 with every SubGroup a kind of its own | Not in the draft |

### 2.3 The decision record at `8f3f6bd99` (P5)

| # | Topic | Design and brief | Code | In the draft |
| --- | --- | --- | --- | --- |
| P1 | Verdicts | Four: selected, failed verification, skipped by resources, not evaluated (§4.6) | Five: `not selected` added, for a candidate the job fits and that was not chosen | Section 11 |
| P2 | Log line of a placed job | The winner with every score item (§4.6) | The total score only; the score items would need another return value of `PrioritizeHyperNodes` (listed as not done in the record) | Section 11 "Log lines" |
| P3 | Stability of the message | "Nothing that changes from session to session in an unchanged cluster" (§4.6, third constraint) | Holds only for a job that is searched from the same state. A job behind a job that only waits alternates (1 to 11 writes in 20 sessions). Accepted and documented; open for the user. | Section 11 "How stable the summary is"; new section, item 7 |
| P4 | Jobs with SubGroups | One record per unit, job and SubJob | The message counts the candidates of the job only; the searches of the SubJobs go to the log and the metrics | Section 11 "Format" |
| P5 | The retry in the message | The brief allows saying that orders were retried, without a number | Nothing of the retry: whether it is entered depends on ties | Section 11 "Format" |
| P6 | `skipped by resources`, `no placement exists` | Verdict of the fit bound | Also without `hyperNodeFitBoundEnable`, when the total resource check leaves a SubGroup no HyperNode inside a candidate | Section 11, verdict table |
| P7 | When the part is left out | Not in the design or the brief | A job with a task that is allocated or waits on a node reports no summary (review finding M1). At `8f3f6bd99` any such task counts; the announced final rule counts only tasks with resource requests (S7). | Section 11, with `CHECK(P5 final tip)` |
| P8 | Tiers of the summary | The brief's example has one tier | Widest first, as the part `HyperNode:`. At `8f3f6bd99` more than 8 tiers keep the widest and add `; and N more tiers`; the announced final rule keeps the narrowest. | Section 11, with `CHECK(P5 final tip)` |
| P9 | `JobInfo.FitError()` | Not in the design | Returns the message with the part, so a plugin outside the repository that calls it gets the part; `FitErrorForTasks()` is new | Section 11, Behaviour Changes |
| P10 | Where the summary shows | PodGroup condition and event | Also the `PodGroupPending` event of a Volcano Job, through the job controller (read, not run) | Section 11 |

## 3. Markers

Resolved in this round and removed from the draft: `TODO(P9b)` (two places), `TODO(P9c)` (three places), `TODO(P5)` (five places), `TODO(P10)` (folded into the remaining `TODO(verify)`), and the part of `TODO(verify)` that waited for the Kind runs of the retry and of the final commits of the usable region and the queue node filter and for the review and mutation run of the retry.

Remaining:

| Line | Marker | What is needed to resolve it |
| --- | --- | --- |
| 308 | `CHECK(P5 final tip)` in Section 11, "Bounds" | The sentence is written to the announced behaviour: with more than 8 tiers the narrowest are named and the wider ones are counted before them as `<n> wider tiers not listed`. At `8f3f6bd99` it is the other way round (`; and N more tiers` after the widest). Check at the final tip: the wording, that the count stands before the named tiers, and what the cut at 512 bytes drops. |
| 310 | `CHECK(P5 final tip)` in Section 11, "When it is left out" | Written to the announced behaviour: only a task with resource requests that is allocated or waits on a node hides the part. At `8f3f6bd99` any such task does. Check the rule and the wording of the guide at the final tip. |
| 441 | `<!-- M1/M2: final numbers -->` in Performance | The measurement of the whole stack (M1) and of the failure path with the retry and the comparison with the exhaustive solver (M2). Replace the per-phase tables and delete "measured per phase, to be re-measured on the final stack"; add times for the decision record, of which only allocation counts exist. |
| 520 | `TODO(verify)` in Test Plan, Kind | The Kind run of the decision record on its final commit (record §7.19: in progress) and the regression over combinations of the arguments (P10). Then state the results or delete the comment. |

## 4. Statements that I could not verify

Nothing was built or run for this draft, so every number is quoted. What changed against the first round:

1. **The two `CHECK` sentences** describe behaviour that is announced, not the code at `8f3f6bd99`. The wording `N wider tiers not listed` is taken from the uncompiled commit `3231c2278`.
2. **The decision record has no Kind run yet.** Its numbers (11 writes instead of one, 0.4% to 1.9%, seven times) come from the unit-level harness of the regression analyst and from the tests of the package, with a status updater standing in for the API server.
3. **Retry: numbers and their trees.** The draft uses the numbers of the regression analyst on the final trees (605 placements, 114 waiting, 80 + 26 jobs that lose their place, 18 from bound to waiting; 188 against 152). The record §7.16 also has "65 of 1,428" and "78 of 802" for what the retry places; they are from the implementer's runs of P9a and are not in the draft.
4. **Retry cost table.** Go benchmark: single runs with `-benchtime=1x` on a host with load 1 to 5 (record §7.16). Kind: the configuration with the retry alone. "About 32 times the task trials" for one policy of 32 SubGroups without kinds is the record's "x32"; it has no absolute number.
5. **The bisection variant and the cluster case**: the statement that it would leave the job pending is the Kind verifier's reading of the patch, not a run.
6. **`same_usable_nodes`**: the draft says its trials "would repeat the trials made there". By the record this is not a proof (row R6); the evidence is that no placement was lost in 19,200 sessions.
7. **Which plugins declare**: the ten from `git grep AddPodMetadataKeysFn` at `8f3f6bd99`; the seven that do not from the user guide. I did not read `pod_metadata_keys_test.go` row by row.
8. **The defect of the Recorder** (1.9% and 5.9%) is from the regression review of P9 (R5); not reproduced by me.
9. **Kind results of the usable region and the queue node filter** are now those of the run on the final commits (record §7.15, 250 checks); the pod updates are 56 to 64 in 20 sessions there (52 to 56 in the first round).
10. **"The steps can be switched in the ConfigMap"**: shown on Kind for each argument up to the retry, for the retry on the P9a image only; not yet for the decision record (a unit test switches it off and on).

Still open from the first round, unchanged: the proof of the guarantee of the retry is in `THEORY.md` of task 004, which I did not check; ResourceClaims are covered by unit tests, not by Kind; the statement about #5811 was checked with `gh pr view` on 2026-11-30 and the pull request can change; the numbers under Alternatives (71% against 85%, 8 of 16) are from the design prototype at `d423e427c`; "about 8Ti" is the wording of the user guide for the threshold 2^53; I did not trace how a job with only a soft topology is routed (`RequiresHyperNodeAllocate` is the source of "hard network topology, SubGroup policy, or PodGroup anti-affinity"); "as today" for how candidates are scored is from the user guide and code comments; the list of existing issues is copied from the record §8; the "whole stack with all arguments off" comparison (M1) is pending.

## 5. Contradictions between the sources

1. **Record §7.16, "two kinds cost D - 1 times (x10, x14)".** With D = 10 and D = 14 the factor of the task trials is D (5,037 / 504 = 10.0; 28,649 / 2,049 = 14.0). D - 1 (9 and 13) is the number of retries in each zone, as the user guide has it. The draft gives D and the absolute numbers.
2. **`EXPERIMENT_SUMMARY.md` on the decision record.** Its status line says P5 is implemented and under review; its section G4 still says the record is to be added, and G6 counts seven arguments (there are eight). Its last section has no point about P5; item 7 of the new section and the follow-up for the summary are taken from the record §6.9.
3. **The bisection variant.** `p9b-implementer-report.md` (§11, §15) says it "closes the second mechanism", and the record (§6.8 R2, §8) says it recovers all 4 losses of that mechanism. `p9-kind-report.md` (B1) and `EXPERIMENT_SUMMARY.md` say that, by reading the patch, it would not place the `skip` case, which is the second mechanism with a kind of five SubGroups. The draft says both: it recovered the measured losses and would not place the cluster case.
4. **The user guide and `scheduling-reason.md` at `8f3f6bd99` against the announced final behaviour of P5**, in the two `CHECK` places (section 3).
5. **Writes for a job behind a job that waits.** The analyst measured its case c14 as 1 to 11 writes; the implementer's fixture of the same case gives 1 to 13 (12 moves); the record §6.9 cites "11 instead of 1" and the two pinned tests "1 to 11, 1 to 13". The draft cites 11, and 10 to 14 with random ties, as the guide does.
6. **"A plugin that filters or scores".** `p9b-implementer-report.md` §3 and the V(4) log text of the code say that a plugin that filters or scores must declare. The code (`decidesPlacement`) and the user guide ask every plugin that decides placement or readiness. The draft follows the code.
7. **Kind status in the reviews.** `p9-regression-review.md` says P9b has no Kind run; the record §7.17 has it (786 checks). `p5-regression-review.md` says the same of P5, which is still true (§7.19).
8. **Time until a ConfigMap edit takes effect.** `EXPERIMENT_SUMMARY.md` says 32 to 75 seconds; the record has 5 to 80 seconds over the phases (5 s in P2, up to 80 s in P3b, 28 to 62 s for the retry). The draft says "within 80 seconds".
9. **Search time without the retry for the job of 128 SubGroups**: 0.35 s in the record §7.16 and the user guide, 0.37 s in `EXPERIMENT_SUMMARY.md` and the record §1. Different runs; the draft uses 0.35 s.

## 6. Other remarks

- **Left out of the draft on purpose** (in the design, not part of this implementation): relations between SubGroups (§4.7), plugin weights (§4.8), the extension contract beyond the node view (E2 to E4), the literature review (§6.2), the scenario matrix (§7.1; its "not solved" rows are in Known Limitations), the optional items (§4.3.4, §4.3.9, §4.5.6).
- **Requested in this round and where it is**: the retry in three parts with end reasons, metrics, guarantee, the two limits with their size and the bisection variant (Section 8.1 to 8.4); its cost table (Performance); the decision record with verdicts, format, found against exists, where it appears, log lines, metrics, bounds, dependency and limits (Section 11); the configuration row; behaviour of the retry (waiting trial, job of one kind) and of the record; observability; known limitations; the new section before the alternatives; test plan; rollout in the order of the stack with the note on why the record came last.
- **The rollout table has thirteen pull requests**, one per branch of the stack. The draft says that the three of the retry belong together; this is my reading of the reviewer's "do not offer the rule alone".
- **The usable-region diagram** uses three zones (the unit test fixture and the design example). The Kind scenario used four zones.
- **A YAML example** is still left out; the user guide has one.

## Coordinator's note (2026-11-30)

The two `CHECK(P5 final tip)` markers were checked against the final P5 commit `a3f12ac8e` (user guide lines 642 and 689, `reportedSearchSummary`, `searchSummary`) and removed; the sentence on the bounds gained the rule for the 512-byte limit. Remaining markers: `M1/M2: final numbers`, `TODO(verify)`.
