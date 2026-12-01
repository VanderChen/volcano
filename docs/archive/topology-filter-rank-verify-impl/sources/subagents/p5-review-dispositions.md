# P5 — dispositions of the review findings (coordinator)

The user delegated intermediate decisions to the coordinator (PROPOSAL_COMMIT.md §3.2: "按用户授权采用推荐项"). The
implementer applies the items marked **fix** to the P5 commits (rebuild the commits so that each stays reviewable) and
answers every item in `p5-implementer-report.md` under "Review findings and what was done".

# Code review (`p5-code-review.md`, at `9b972fccd`, by reading: 1 must-fix, 6 should-fix, 10 notes)

| # | Finding | Disposition |
| --- | --- | --- |
| M1 | `Search: no placement exists, …` stays on a job that a later action of the same session (`preempt`, `gangpreempt`, `reclaim`) pipelines: the condition says "N Pipelined" and "no placement exists" at once | **fix, option (a)**: the part `Search:` is not reported for a job that has Pipelined or Allocated tasks when the message is built (a job that `allocate` left without a HyperNode has neither). Run the reviewer's experiment E1 first (unchanged), report the result; the row becomes a committed test with `allocate` and `preempt` in one session. |
| S1 | The counts of a pending job follow where a job searched **earlier in the session** waits (its pipelined tasks lower `FutureIdle` on a tied node that changes with the tie round or at random), so the summary can flip between "failed verification" and "skipped by resources" and the PodGroup is written at each flip. The stability sentences of the user guide, of `scheduling-reason.md` and of the test comment are false as written | **fix the statements and pin the behaviour; measure.** Run E2 (the fixture of the review, 20 sessions, tie-break on and off, PodGroup writes of Y with and without the argument) and commit it as a test that pins what happens. The documents say what the summary is stable against (the order of trials, ties, the tie round, the retry, for a job searched from the same state) and what it is not (the tentative places of jobs that wait ahead of it). The cause — a job that waits is placed anew on another tied node every session — is base behaviour and P2's tie round; **not changed in P5**. Recorded as a follow-up for the user: do not advance the tie round of a job that ended the last session waiting. |
| S2 | At V(3) up to 16 reasons are built and kept until the next `Execute` for jobs that end unplaced, which no V(3) line shows | **fix**: release the rows when the search of the job ends; build no reason for a job that ends unplaced below V(4). Keep the counts (tests read them). Test row as suggested. |
| S3 | No measurement of the cost: hooks in the search loop, three allocations and five `WithLabelValues` look-ups per SubJob search with the argument on | **fix** the look-ups (resolve the observers once per unit). Run E4 as single `-benchtime=1x -benchmem` runs (base against tip with the argument off: allocs/op equal; on against off at V(0) and V(3)) and report the numbers; the full campaign is the coordinator's (M1, configuration `all-record`). |
| S4 | The tiers of `Search:` run narrowest first, those of `HyperNode:` next to it widest first | **fix: `Search:` lists the tiers in the order of `HyperNode:`** (widest first), so that the two parts of one message read and parse the same way; say so in `scheduling-reason.md` and the user guide. Golden messages change accordingly. |
| S5 | Documentation stronger than the code: stability (S1); what "exists" is relative to (free or releasing resources incl. what earlier jobs wait for; no eviction; the `minResources` the PodGroup declares); "not selected" in a pending job's message | **fix** as the review's section 7 lists, including the smaller items (a job with SubGroups in a cluster without HyperNodes; `result="placed"` counts a waiting job once per session; "skipped by resources" and "no placement exists" can appear without `hyperNodeFitBoundEnable`, D5). |
| S6 | Stability and truth are each tested for one job, one action, cache gate off | **fix**: E1 (other action), E2 (second job), E3 (the 20-session test with the `UnschedulableJobCache` gate on: write counts and cache records equal with and without the argument), E5 (option on, off, on across sessions: no stale summary), E6 (rows for R10 and D60/D64, then those mutations). |
| N1 | `firstFitError` calls `FitErrors.Error()`, which caches its text in the shared object, only at V ≥ 3 | **comment** at the call. |
| N2 | `RecordJobStatusEvent` builds the fallback text for every job with a summary | **fix**: compute it when a task needs it. |
| N3 | The V(4) table line has no cap (0.6 MB for 2,000 candidates) | **fix**: "and n more" beyond 256 rows of a layer. |
| N4, N5, N9, N10 | one more slot in `FormatSchedulingDimensions`; `NameForTier` with mixed tier names; the cache gate; counts that move with fragmentation in a changing cluster | **recorded**; N10 goes into the user guide's note on write traffic (the summary adds the split between failed and skipped over every candidate). |
| N6 | a candidate with an unusable score counts as "failed verification" without a `Node:` reason | **accepted** (the guide has the sentence). |
| N7 | the "inconsistent" line is a tripwire | say so in the commit message. |
| N8 | `JobInfo.FitError()` returns the summary to out-of-tree callers | **release note** sentence in `scheduling-reason.md` (D8). |
| Dev. 5 | the score items of the winner are not logged, only the sum (design §4.6 "各评分项") | **accepted as not done**; list it under "not done", not only under deviations. |

The implementer's decisions D1–D15: accepted as the reviewer agrees (D9: keeping the counts is fine, the rows go — S2).

E7 (status updates per minute under churn on KWOK) is the coordinator's, as part of M2 if the framework's audit data
allow it; otherwise it is recorded as not measured.

---

# Behaviour and regression review (`p5-regression-review.md`, at `9b972fccd`; own harness in `evidence/p5/regression-review/`)

Verdict of the analyst: with the argument off byte-identical to `e39182339` (20,160 single sessions, 18,000 sessions in
runs of 20; no metric series exported); with it on a pure observer (a session equals the one without the argument once
`Search:` is removed: 14,880 single sessions, 108,000 sessions in runs of 20; pod conditions and events identical).
Two regressions in what is written, two accepted-if-documented items. Decisions (delegated; listed for the user in the
final report):

| # | Item | Decision |
| --- | --- | --- |
| H1 | **R1 (medium)** — in an unchanged cluster the summary of a job searched behind a job that can only wait alternates (the waiting job is given another tied HyperNode from session to session); the PodGroup of the job behind is updated 11 times in 20 sessions instead of once (10–14 with random ties; not with the `UnschedulableJobCache` gate). Same as S1 of the code review | **Accepted and documented** (option (a)); the case `c14` of the analyst is committed as a test that pins the numbers (T4). The guide says who is affected and for how long, and that the `UnschedulableJobCache` gate removes it. **Listed for the user** with the alternatives the analyst names: (c) do not write a summary that differs from the last one only in the split between two verdicts more often than every n seconds; (d) one count instead of the split; and the root cause outside P5 (a waiting job is placed on another tied HyperNode every session). None of them is implemented in this task. |
| H2 | **R2 (low)** — the summary outlives the allocate action (a later action of the session places the job) | Fixed by M1 of the code review; the Kind run checks it with the real `preempt` / `gangpreempt` action (K11). |
| H3 | **W1** — in a changing cluster a count can change where the rest of the message does not: +0.4 % to +1.9 % PodGroup updates in the random scenarios (pod updates never change); a constructed worst case ×7 (20 → 140 updates for 20 pending jobs when 64 racks cross the threshold one after the other) | **Accepted and documented with these numbers** (D3), with the sentence who should not turn the argument on (many pending jobs with network topology in a cluster whose racks hover around what the jobs need, and no `UnschedulableJobCache`); test T5 pins the constructed case. |
| H4 | **T1** — "no placement exists" is a statement under the `minResources` the PodGroup declares, and about the allocate action only | Documented (D7), together with S5 of the code review. |
| H5 | **S5–S7** — the summary also reaches the Volcano Job's `PodGroupPending` event through the job controller; with the job cache a cached job shows its summary for one session only; PodGroups that were pending and are scheduled keep the old `Unschedulable=True … Search: …` condition after the argument is switched off or the scheduler is rolled back | Documented (D1, D2, D5); none is a change of how conditions live (the base keeps the last `Unschedulable` condition as well). |
| H6 | Documentation gaps D0–D9 | **Apply all.** |
| H7 | Targeted tests of section 8 | Add the missing ones (T4 = c14, T5 = the constructed changing cluster, and the others the section marks missing) where the package fixtures allow; list what is not added. |
| H8 | Kind checks K1–K15 of section 5.3 | Given to the Kind verifier of P5. |

---

# Code review, second pass (`review/015-p5..8f3f6bd99`)

Everything of the first pass is resolved; no must-fix. One open should-fix and three notes, all **fix** in a last small
round:

| # | Finding | Disposition |
| --- | --- | --- |
| S7 | With `backfill`, a pending pod without resource requests is given a node every session and stays `Allocated`, so the M1 rule hides `Search:` for the whole pending life of such a job | **fix**: the rule counts only Pipelined / Allocated tasks that have resource requests; test with `allocate` + `backfill` and a request-less pod. |
| N11 | With more than 8 tiers the cut drops the narrowest tiers, which hold the most candidates | **fix**: keep the narrowest, cut the widest. |
| N12 | `RecordJobStatusEvent` allocates two small objects per job per session also with the argument off | **fix**: the off path allocates nothing more than `e39182339`. |
| N13 | The plugin-author sentence omits the M1 exception | **fix** in both documents. |

The Kind verification waits for the commit of this round.
