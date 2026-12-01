# Final whole-stack review — dispositions (coordinator)

Source: `final-stack-review.md` (independent reviewer, the whole stack at `a3f12ac8e`, by reading). Verdict: the stack is
coherent — no switch combination behaves wrongly, no state leaks across `Execute` or jobs, both illegal combinations
are handled alike, the off path differs from `2006640ed` only in recorded small ways (plus one exported signature
change) — but the branches are not yet ready to be proposed one by one, for hygiene and upstream rules.

The user delegated intermediate decisions to the coordinator (PROPOSAL_COMMIT.md §3.2). What changes behaviour or is
cheap and local is done now, in a fix round on top of the stack (`feat/015-…-p10-fixes`, one commit per finding, each
naming the branch it folds into). What only matters when a branch is proposed upstream goes on a checklist
(`PRE_UPSTREAM_CHECKLIST.md` in the task folder), because the user has not asked for a push and every history rewrite
changes the commit hashes the evidence names.

| # | Finding | Disposition |
| --- | --- | --- |
| M1 | 22 of 47 commit subjects exceed the 70 characters of `CONTRIBUTING.md`; two bodies have lines over 80 | **Checklist** (reword before proposing; trees unchanged). New commits of the fix round follow the limits. |
| S1 | P6: a job with SubGroups that can only wait is tried a second time; with random ties (the default) the second run can fail where the first worked, and the job is then not placed in that session (constructed: 9/16 against 3/4) | **Fix now**, option (a) of the review: remember the operations of the first waiting trial and replay them when no second run works; confirm with E1 first. Kind: the P6 scenarios (`waits`, `waits-all`) are run again on the final binary. |
| S2 | P5: `decisionRecords.jobs` is written in production and read only by tests | **Fix now.** |
| S3 | P7b: two production functions of `group-topology-affinity` are called only from tests | **Fix now.** |
| S4 | The benchmark cannot turn an argument on from the repository (the numbers in commit messages and the guide need the task's overlay tool) | **Checklist** (an option flag of the benchmark; it was already a carry-over). |
| S5 | P7a (a refactor branch) ends with a `feat` commit that nothing reaches before P7b; the changed signature of `FilterGradientsByMinResource` is named only in a commit message | **Checklist** for the move; the signature change is documented now (docs commit of the fix round, design draft). |
| S6 | P9a, P9c, P9b are not independent pull requests (P9a ships a `kinds` placeholder and must not be merged alone) | **Checklist**: propose the retry as one pull request of three commits groups, or reorder so that kinds come with the rule. Recorded in the rollout section of the design draft. |
| S7 | Fewer samples of `e2e_job_scheduling_latency_milliseconds` with rank-verify are documented only for the fit bound | **Fix now** (docs). |
| S8 | Five loose sentences of the retry notes (P9 review, third pass) and nine sentences of the design draft that are not true of the final code | **Fix now**: the guide in the docs commit of the fix round; the draft by the coordinator. |
| S9, S10 | klog capture exists three times and 21 call sites read results from log text; two multi-session status recorders | **Checklist** (test hygiene; no behaviour). The record's sentence that calls the klog capture an upstream pattern is corrected. |
| S11 | `volcano_subjob_order_retry_trials_total` is exported at 0 with every switch off, P5's five metrics are not | **Checklist** (make it consistent when the retry is proposed). |
| S12 | Names a user must correlate do not match (verdict `skipped by resources` vs metric `…candidates_left_out`; `not_found`/`no_placement` vs "no placement found/exists"; `front_subgroup_unplaced`) | **Checklist** (naming pass before release; metric names are hard to change afterwards). |
| S13 | 19 local tags `review/015-*` and the branch names carry the task number | **Cleanup at the end of the task** for the tags; branch names are renamed when pushed. |
| Notes | The pull-request template's line for AI agents; `CONTRIBUTING.md` on large AI-generated pull requests and commit messages (six messages exceed 80 lines) | **For the user**: listed in the final report; nothing is pushed or proposed by this task. |

Experiments of the review: E1 and E3 in the fix round; E2 (the whole-stack off path against `2006640ed`), E4 (random
sessions with every switch on, six invariants), E5 (allocations per op at the base and at the tip), E8 by the final
regression analyst on the tip of the fix round; E6 and E7 are recorded as not run unless time allows.
