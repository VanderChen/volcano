# P9 — dispositions of the review findings (coordinator)

Source: `p9-code-review.md` (independent code reviewer, P9a at `21618f104`, by reading; no must-fix). The user delegated
intermediate decisions to the coordinator (PROPOSAL_COMMIT.md §3.2: "按用户授权采用推荐项"). The implementer applies
the items marked **fix** to the P9a commits (rebuild the commits, rebase P9c on them), and answers every item in
`p9-implementer-report.md` under "Review findings".

## A. Code

| # | Finding | Disposition |
| --- | --- | --- |
| A1 | **Finding 1** — the worksheet order is remembered as tried although the search handed a SubGroup's leftover pods out before the next SubGroup (the `priority` plugin prefers the SubGroup with higher pod priority) | **fix.** First run experiment E1 (the row of the finding, unchanged) at the current tip and report the result; then fix as suggested (the search's trial is remembered under the worksheet order only when it handled the subJobs as an ordered trial does) or better; the row becomes a committed test with the `priority` plugin in the fixture. |
| A2 | **N2** — a failed order drops nominations for the orders after it | **fix**: restore the captured nominations before every trial of the retry, so that each order starts from what the search left (what P6 does before it tries a waiting candidate again). Test row (missing test 8). |
| A3 | **N3 a, b, c** — metric name reads as a number of retries; no metric for the cost; `retries=0` candidates are logged and counted as "tried again" | **fix**: rename the counter so that the name says what it counts (candidates by end: e.g. `volcano_subjob_order_retry_candidates_total{end_reason}`); add a counter of the job trials the retry made (e.g. `volcano_subjob_order_retry_trials_total`); the log line, the help text and the documents must be true of a candidate in which no trial was made (with P9b "no trial" becomes the common case). `docs/design/metrics.md` follows. |
| A4 | **N3 e** — one V(3) line per candidate per session for a pending job | **fix**: the summary line stays at V(3) for candidates in which at least one trial of the retry was made; candidates that end without a trial are logged at V(4). The metric counts both. |
| A5 | **N9** — notes are kept for jobs that can never be retried (no SubGroup policy) | **fix** (`job.ContainsSubJobPolicy()` or the equivalent at the entry): with the argument on, a job without SubGroup policy pays nothing. Pin with the callback/allocation-free assertion that exists for the off path if one fits, otherwise a row. |
| A6 | **N6** — header comment says "no order places it in the HyperNode" without the exception (pods that need pods of another SubGroup first); assumption about `gang` | **fix the comment**; the user guide names the two assumptions (see D). |
| A7 | **N5** — cache rule 4 implemented narrower than the design's sentence | **accepted as implemented**; write the reviewer's reason as a comment where the mark is made and in the report. |
| A8 | **N4**, **N7**, **N8** | **recorded**, no change (harmless leftovers of a failed retry; random ties; the one more key in the "options changed" line). N7 gets missing test 5. |

## B. Behaviour decisions

| # | Topic | Decision |
| --- | --- | --- |
| B1 | **D1 / Finding 4** — the retry keeps the first trial that works, also when the job only waits there, also within a tier and with `subGroupJobRankVerifyEnable` | **Accepted for P9 (a, b, c).** Reasons: it is the design's rule ("成功就采用"); it is never worse than the argument off for the job (nothing → waiting); preferring a binding trial needs discard-and-replay or remembered trials with up to *k* more trials per remaining candidate on the failure path. The user guide must say it plainly (see D), and a test row pins the within-tier case so that a later change is visible. Following P6's preference within a tier is recorded as an open item for upstream review, not done here. |
| B2 | **N1** — within a tier the candidates are tried again in the order the search tried them; jobs placed by the retry gather in the first candidates | **Accepted**, documented. |
| B3 | **D2–D7** | Accepted as the reviewer agrees; D6 is superseded by A3; D7 holds after A1. |
| B4 | **The reviewer's recommendation "do not offer P9a on its own"** (cost × *k* for *k* interchangeable SubGroups) | **Agreed. P9b (kinds, doubling, interchangeable orders tried once) is added to the task** — brief `p9b-brief.md`. The stack order becomes P9a → P9c → P9b. The user guide's cost paragraph is rewritten with P9b's measurements; until then it carries the reviewer's wording of Finding 2. |

## C. Tests (section 5 of the review)

Add rows 1–10 and 12 (1 = A1, 8 = A2); row 11 (uncovered mutation R2) if a repeatable construction exists, otherwise keep
it in the mutation list as `uncovered` with the reason. "Tests as they are": make
`TestAllocateOrderRetryWithUnusableScore` self-contained (second row: the same fixture with a usable score is placed);
`wantRetried` exact → keep exact only if it stays stable through A1–A5, otherwise `Positive` with the comment; a comment
at `jobTrialLine` that the upstream log text is relied on.

Experiments E1–E4 of the review: the implementer runs E1 (before the fix), E2 (it becomes row 6/12), E3 (becomes row
3), E4 (log lines at V(3) off / on, before and after A4; numbers into the report).

## D. Documentation (section 6 of the review and Findings 2, 3, 4)

Apply every row of the table in section 6. In particular: "a job for which the search finds no HyperNode" instead of
"fits no HyperNode" (user guide, `docs/design/metrics.md`, help text); the guaranteed class gains "every SubGroup is
placed with all its pods at once (`subGroupSize` equals its number of pods)"; the waiting sentence (B1) and the order
within a tier (B2); D4 (leftover pods last in a trial of the retry); the cost with the argument alone and with the
ranked search, that the session and so the other jobs wait while a job is tried again, the log volume; the two
assumptions of N6.

## E. Harness

`evidence/p9/harness/zz_p9_diff_test.go` was changed after the P9a differential (the reviewer's housekeeping note):
keep the version that produced `on-off-p9a.txt` (from the tag or the scratch history) next to the current one, or say
in the report which runs each version produced. After A1–A5 rerun the on/off differential (chunks ≤ 960 sessions, one
process at a time, memory cap) and the off-path comparison; add the `priority` plugin and pod priorities to the
generator (the reviewer: no scenario of the harness reaches Finding 1).

---

# Second pass (code review of the P9a fixes `review/015-p9a..d942869d7`, P9c `d942869d7..079edaa8e`, P9b `079edaa8e..2c3ac7a5c`)

Source: `p9-code-review.md`, "# Second pass" (by reading; no must-fix; everything of the first pass resolved except
what follows). All four should-fix findings are **fix**; the implementer runs the reviewer's experiments E5–E7 first
(each row unchanged, to confirm or refute the finding), reports the result, then fixes, and the row becomes a committed
test.

| # | Finding | Disposition |
| --- | --- | --- |
| F1 | **S2-1** (P9a) — the fix of Finding 1 is partial: when every SubGroup was handed out once and the queue then repeats one SubGroup's leftover pods where an ordered trial takes turns, the worksheet order is still remembered as tried (`retries=0`, a placement is lost) | **fix** in P9a: the search's trial is remembered under the worksheet order only when the sequence in which it handed the subJobs out is the sequence an ordered trial makes; anything else → not remembered (costs at most one trial). Experiment E5. |
| F2 | **S2-2** (P9c) — the capacity and count prechecks charge the pods of a SubGroup that has a nominated (or already allocated) HyperNode to the candidate, although a job without hard topology places them outside it; `capacity_short` can then skip a candidate in which the retry of P9a places the job | **fix** in P9c: a precheck must be a proof. Count only what must be placed inside the candidate; when that cannot be told for a SubGroup, the prechecks do not apply to the candidate. Experiment E6; the differential P9c against P9a must include nominated SubGroups. |
| F3 | **S2-3** (P9b) — the kind of a SubGroup sorts the kinds of its pods, so two SubGroups with the same pods handled in another order are one kind; they are not interchangeable when the pods differ | **fix** in P9b: the signature keeps the order in which the pods are handled (the task order of the session); if that order cannot be derived cheaply and reliably, a SubGroup whose pods are not all of one pod kind is a kind of its own. Experiment E7, and E8 (the `mixed` family with pod UIDs shuffled against the names) afterwards; report whether the "known limit" numbers of §5.3 of the P9b report change. |
| F4 | **S2-4** (P9b) — `filtersOrScores` leaves out the functions of a plugin that decide candidates or readiness without filtering or scoring nodes (HyperNode gradient, allocatable, job ready / pipelined …); a plugin that registers only those and reads a pod label would get `complete == true` | **fix** in P9b: every registration through which a plugin can influence where a pod goes or whether the job counts as placed belongs to the set; when in doubt include it (a needless fallback only costs time). Extend `TestPodMetadataKeysRead` by a row per function. Check the built-in plugins again against the wider set: one that now counts and does not declare makes the fallback the default configuration's behaviour — if so, audit and declare it, or say so. |

The remaining notes, missing tests and documentation corrections of the second pass: apply them; answer each in the
reports (`p9-implementer-report.md` for parts 1 and 2, `p9b-implementer-report.md` for part 3).

---

# Behaviour and regression review (P9a, P9c, P9b; analysed at `d942869d7` / `079edaa8e` / `2c3ac7a5c` and again at `dbaa872e8` / `4dd951947` / `8a9fab394`)

Source: `p9-regression-review.md` (independent analyst; own generator and harness in `evidence/p9/regression-review/`;
24,000 single sessions per arm and tree, 5,255 multi-session runs). Verdict: no regression against `1a520955f` for the
job that is searched, argument off or on; off is byte-identical; no illegal placement. One regression for *other* jobs
(R1). Decisions (the user delegated intermediate decisions; each is listed for the user in the final report):

| # | Item | Decision |
| --- | --- | --- |
| G1 | **R1 / S1** — a job the retry leaves only waiting holds the nodes of its trial in the session, so a job handled after it that would have run stays pending (26 jobs lost their place and 18 went from bound to waiting in 24,000 sessions; 114 waiting retry placements) | **Accepted with B1.** It is what the search does for every job it can only pipeline; the argument adds jobs to that set, the order of jobs is not changed. The guide says it plainly (D5) and a test pins it (T4). Listed for the user as a decision that can be reversed ("the retry keeps only a trial that binds the job": measured by the implementer, the bound placements are the same). |
| G2 | **R2 / S2** — with kinds the retry misses 36 of the 188 placements (19 %) that P9c's retry finds in the scenarios where SubGroups of a kind are common; two mechanisms: orders that differ only within a kind are tried once (pods that differ inside a SubGroup), and **doubling skips the sizes in between** (2 → 4 never tries 3; also with one pod per SubGroup) | **The committed rule stays the design's** (§4.5.1; §12.1 says it is not lossless) — the loss is the price of ×1.67 instead of ×k. The guide describes both mechanisms with the measured numbers (D1); T5 is committed as the known limit. **Experiment requested, scratch only, not committed**: a variant that, when a doubled promoted set ends the retry (the order is taken for tried, or the step bound), tries the sizes between the last size and the doubled one by bisection; measure on the `kinds` family and the other families: placements recovered against P9c, task attempts against P9b, steps. The numbers go into the report as "variant measured, not adopted" and into the final summary as a proposed refinement of the design for the user to decide. |
| G3 | **R3 / S3** — a job of one kind makes no trial and is cached as without the argument | Accepted (equal to `1a520955f`; documented). The Kind expectations for P9b follow it. |
| G4 | **R4 / S4** — a configuration with `deviceshare`, `resource-strategy-fit`, `tdm`, `task-topology`, `numa-aware`, `usage` or an `extender` gets no kinds (cost of P9c) | Accepted and documented with the list. Auditing and declaring `deviceshare` (GPU clusters) is recorded as the first follow-up before the feature is proposed upstream; not done in this task. |
| G5 | **R5 / S5** — the pre-existing Recorder defect (a SubGroup recorded in a wider HyperNode than its tier limit; 1.9 % of bound jobs at `1a520955f`, 5.9 % of the jobs the retry binds) | Not fixed in this stack (it changes records with every argument off). Recorded in PROPOSAL_COMMIT.md §8 with the reproduction; an upstream issue text is drafted at the end of the task (draft only). **Not** described in the user guide of the argument (D8 is declined: the guide of a feature is not the place for a defect that does not depend on it); the task record and the draft carry the symptom. |
| G6 | **N1 / S6** — with the argument off: one more key in one V(3) line and one metric series with the value 0 | Accepted; `docs/design/metrics.md` says the counter is exported from start (D6); the implementer's report is corrected (D9). |
| G7 | **S8** — Kind for P9b; P9a/P9c on rebuilt commits | The Kind verification runs on the three final commits (scripts ready: `kind/p9/verify.sh <p9a> <p9c> <p9b>`). |

Documentation gaps D1–D7, D9: **apply** (D8 declined, see G5). Targeted tests of section 8: add the missing ones that
need no real scheduler cache — T3's extra row (status updater and event recorder over three sessions), T4, T5, T12;
T7–T9 with the real cache only if the package already has a fixture for it, otherwise list them as not done; T13 is
not added (G5).
