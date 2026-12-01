# Phase brief: P5 — the decision record and its output

Read `implementer-common-brief.md` (same folder) first. It holds the rules, the fixtures and the gates.

## Where

- Worktree and starting commit: given in your prompt (the tip of the stack: P4, P6, P7a, P7b, P8, P9a, P9c).
- Branch: `feat/015-topology-filter-rank-verify-impl-p5-decision-record`.

P5 comes after the phases that add verdicts (fit bound, usable region, queue filter, retry), so that the
record covers all of them at once.

## Why

Design §4.6, §5.4: the search must be retellable. Today a job that is not placed reports the HyperNode
summary and the node-level reasons of one candidate; nothing says how many candidates were looked at and
why each was not used. A job that is placed says nothing about why this HyperNode.

## What to build (design §4.6; proposal analysis §4d and §1.5 row P5; behaviour analysis §1.5, §4.5 "P5")

Switch: allocate argument `hyperNodeDecisionRecordEnable` (`conf.EnableHyperNodeDecisionRecordKey`, field
`decisionRecord` in `searchOptions`), default off. It depends on `hyperNodeRankVerifyEnable` (the record is
a by-product of rank plus verify): without it the switch counts as off, with one warning when the
combination appears — the same handling P6 uses for `subGroupJobRankVerifyEnable`.

1. The record: per search of a unit (a job, a SubJob) and layer, exactly one verdict per candidate:
   `selected`, `failedVerify` (with the first task that found no node and its reason), `skippedByResources`
   (the fit bound: HyperNode, short resources, placeable, needed), `notEvaluated` (ranked after the winner);
   candidates removed before ranking (container rules, total resource check, no usable node, queue filter)
   are counted apart with their provider or constraint. Invariants, to be asserted by tests: every candidate
   has exactly one verdict; everything ranked before the winner is evaluated, everything after is not; a job
   without SubGroup policy whose candidate is left out by the fit bound at the SubJob level is recorded as
   `skippedByResources` at the job level, not as `failedVerify` (design §12.1 names this prototype flaw;
   proposal analysis §4d gives the argument).
   Bounds: rebuilt at every `Execute` (the action is a singleton: nothing may accumulate across sessions);
   per job only the counts per verdict (always exact), the winner and the candidates ranked before it up to
   16 rows, and one failure reason chosen by the stable rule that exists since P3b (last by name);
   "and n more" beyond the cap. No per-row detail is built when the switch is off or the log level is too low.
2. Metrics (`pkg/scheduler/metrics`): per decision the number of candidates, trials, candidates left out,
   and the rank of the winner, as histograms or counters without job names in labels.
3. Log: one line per decision of a job that is placed — winner, its rank, its score, and the reasons of the
   candidates ranked before it — at V(3); the full table at V(4).
4. The message of a job that is not placed. Decided format (the user delegated the choice; this is the
   coordinator's recommendation from behaviour analysis §4.5): a third dimension `Search:` between
   `HyperNode:` and `Node:` of the PodGroup condition and PodGroup event, holding **only counts per
   verdict per tier**, for example

   ```text
   … HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources; Node: job-p00: In hyperNode z0-r03: …
   ```

   - Never ranks, scores, rounds, retry counts or names of retried HyperNodes in the message: they change
     from session to session and every change is a status write (design §4.6, third constraint).
   - It says "no placement found", not "no placement exists" (the search is not complete, design §6.3) —
     except when every candidate was removed by filtering or left out by the fit bound, where the reason is
     a proof: then `Search: no placement exists, tier-1: 4 skipped by resources`.
   - The `Search:` dimension goes into the PodGroup condition and event only. The messages of the pods stay
     as they are (a 1000-pod job would otherwise get 1000 pod status writes whenever a count changes).
   - With the retry (P9) on, the dimension may say that orders were retried, without a number.
   - Length is bounded whatever the number of tiers and candidates.

## Tests the phase needs

- Golden messages for the scenarios of `TestAllocateForJobFitErrors` with the switches on (old text with
  the switch off stays pinned by the existing rows).
- The message is the same over 20 consecutive sessions for a job that stays pending, including scenarios
  with tied candidates and with the tie-break on (`TestAllocateTieBreakAdvancesRounds` has the multi-session
  pattern).
- The message contains no rank, score or round (assert on the format, not on absence of digits).
- Length bound: 64 candidates, 4 tiers.
- Invariants of the record over the benchmark test cases and the random scenarios the package already has.
- The record is reset every session: the same action runs three sessions, nothing accumulates.
- One case per metric.
- The pods' messages are unchanged by the switch.

## Documentation

User guide (table row, notes with the old and new message side by side) and
`docs/design/scheduling-reason.md` (the new dimension).

## Report

As the common brief describes; include the golden messages old and new.

## Addendum (2026-11-30): the stack P5 starts from

- The stack below P5 is now P4, P6, P7a, P7b, P8, **P9a, P9c, P9b** (the retry with other orders of the SubGroups:
  `order_retry.go`, `order_retry_prechecks.go`, `order_retry_kinds.go`; reports `p9-implementer-report.md`,
  `p9b-implementer-report.md`). Its review is still running: expect to rebase P5 once on the reviewed tips; keep the
  seams you add to `order_retry*.go` small.
- What the retry offers the record: per candidate that was considered again exactly one end
  (`succeeded`, `front_subgroup_unplaced`, `nothing_blocked`, `promoted_subgroup_blocked_again`, `step_bound`, and the
  ends of the prechecks; take the names from the code), the number of trials, `kinds`, `maxSteps`. In the message the
  `Search:` dimension may say **that** other orders of the SubGroups were tried, never how many or in which HyperNode
  (they change from session to session); a candidate the prechecks left out counts as "skipped by resources". A job the
  retry places is a placed job: log line and metrics only.
- Do not confuse the decision record with the existing `Recorder` of the allocate action (`recorder.go`: the HyperNode
  decided for each subJob of a trial). The Recorder has a known pre-existing defect that is **not** to be fixed in this
  task (`evidence/p9/recorder-stale-decision/README.md`): do not build on its entries surviving a trial.
- Metrics of the retry that exist: `volcano_subjob_order_retry_candidates_total{end_reason}`,
  `volcano_subjob_order_retry_trials_total`. Name the metrics of the record in the same family style and list them in
  `docs/design/metrics.md`.
- Illegal combination handling as P6 does it (`subGroupJobRankVerifyEnable` without `hyperNodeRankVerifyEnable`): one
  warning when the combination appears, the option counts as off.
- With the switch off: byte-identical to the starting commit — messages, events, pod conditions, callbacks, logs.
- Progress file: `evidence/p5/progress.md` (create it; update it at least every 30 minutes). Report:
  `subagents/p5-implementer-report.md`.
