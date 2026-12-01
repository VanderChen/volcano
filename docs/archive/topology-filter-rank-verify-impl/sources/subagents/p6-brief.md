# Phase brief: P6 — rank the job-level candidates of a job with SubGroup policy

Read `implementer-common-brief.md` (same folder) first. It holds the rules, the fixtures and the gates.

## Where

- Worktree: `<workspace>/volcano-015`
- Start: the tip of P4, branch `feat/015-topology-filter-rank-verify-impl-p4-fit-bound`.
- Create and work on: `feat/015-topology-filter-rank-verify-impl-p6-subgroup-job-rank`.

(P5, the decision record, is implemented after the phases that add verdicts to it, so P6 follows P4.)

## What exists

With `hyperNodeRankVerifyEnable` (P3b, `rank_verify.go`), `allocateForJob` ranks the candidate HyperNodes of
a layer only for a job **without** SubGroup policy (`rankJobCandidates`, `rankHyperNodesForJob`,
`verifyRankedForJob`). A job with SubGroup policy is still tried in every candidate of the job (for example
every zone); in each of them its SubGroups are searched (ranked, since P3b); the candidate with the best sum
of the scores its SubGroups reached is chosen, and the trial in it is discarded and replayed
(`RecoverOperations`). Replaying is what breaks plugins that keep state per allocation (design §2.3), and
trying every candidate is the cost (design §4.3.6: 1.37 s against 0.041 s on the 1024-node benchmark).

## What to build

Design §4.3.6 and §10 step 8; proposal analysis §1.5 row P6 and §2.5.

1. A new argument of the allocate action, `subGroupJobRankVerifyEnable`
   (`conf.EnableSubGroupJobRankVerifyKey`, field `subGroupJobRank` in `searchOptions`), default off.
   It depends on `hyperNodeRankVerifyEnable`: when that is off, the new argument counts as off and the action
   logs one warning when the combination appears (not every session). Do not turn the other switch on
   implicitly.
2. With both on, a job with SubGroup policy ranks the job-level candidates of a layer before trying any of
   them, tries them in rank order and **keeps the first trial that works**: the statements of that trial stay
   applied and are merged, nothing is discarded and replayed for the winner. Reuse `verifyRankedForJob`,
   `tryJobInHyperNode(…, needScore=false)`, `keepJobWinner`, `markUncacheableForUntried`, `trialDiagnosis`
   as far as they fit; check each of them against a job that has several SubJobs (comments in
   `rank_verify.go` say where they assume a single SubJob) and adjust code and comments where the assumption
   breaks.
3. The score that ranks a candidate C: the sum, over the SubJobs of the job that still have tasks to place,
   of the score `ssn.HyperNodeOrderFn` gives C itself for that SubJob (asked about C alone, the way
   `rankHyperNodesForJob` asks). Look at what the prototype patch does at the job level
   (`VC_PROBE_JOB_RANK` or the job-level part of its rank code) and at how the try-all path sums
   `trial.score`; if you find a reason to count other SubJobs (only the required ones, see
   `organizeJobWorksheet`), say so in the report. Ties: the same tie handling as the other ranked searches
   (`sortRankedHyperNodes`).
4. A layer that cannot be ranked (a scorer fails, a score is not rankable, see `rankable`) is searched the
   way that tries all, as in P3b. The exactness check of P3b (`untriedHyperNodeInside`, `unfitLayers`) is not
   needed here: this phase is allowed to choose another HyperNode of the same layer (see below).
5. The fit bound (P4) and the tie-break (P2) keep working in combination.

## What changes for a user, and must be documented

This switch is the one phase so far that is **allowed to change placements**: among several HyperNodes of
one layer in which the job fits, the chosen one can differ (design: 5–9 % of SubGroup jobs in random
scenarios; the layer is the same). It must **not** lose schedulability: a job that is placed with the switch
off is placed with it on.

Document in `docs/user-guide/how_to_configure_scheduler.md` ("Action Arguments": table row plus notes, in
the style of the notes on `hyperNodeRankVerifyEnable`): what is ranked by what, that the chosen HyperNode can
differ and how, the dependency on `hyperNodeRankVerifyEnable`, what is no longer replayed, cost.

## Tests the phase needs (names are suggestions)

- `TestParseArgs`: the new key; the downgrade when `hyperNodeRankVerifyEnable` is off.
- Choice: extend `TestAllocateForJobSubGroupScores` (it pins the try-all choice: the zone where the SubGroups
  reach the highest scores in the racks they select) with the new switch: the job goes to the zone that
  scores highest as a whole. One table, both expectations.
- Schedulability is kept: a differential over the benchmark test cases with SubGroups
  (`searchBenchTestCases`) and over scenarios where the best-ranked zone fails and a lower one works
  (best zone tainted; best zone with room in total and not per rack): the same number of tasks placed, every
  SubGroup inside one rack, the job inside one zone.
- Work: callback counts (`TestAllocateForJobCallbacks` style): with the switch, the number of task attempts
  and of allocate events does not grow with the number of zones; no deallocate events for the winner.
- The winner is not replayed, with a pod that carries a ResourceClaim (see
  `TestAllocateRankVerifyWithResourceClaim` and `TestAllocateWithDRA`).
- A job with SubGroups that fits no zone reports the same as with the switch off (same rule as P3b: what
  trying the candidates in the order of their names leaves), with and without the fit bound.
- A job that waits for resources being released (pipelined, statement neither committed nor discarded):
  see `TestAllocateRankVerifyPipelinedJob`.
- Unschedulable job cache: a search that stops before trying reachable candidates marks the job uncacheable
  (`TestAllocateRankVerifyUnschedulableJobCache` has the pattern).
- Benchmark: the existing `success/subgroup-jobs` rows must get faster with the switches forced on; add a row
  with more zones (for example 16 zones × 4 racks × 16 nodes, 8 jobs × 4 SubGroups × 4 tasks) if the existing
  shapes have too few job-level candidates to show the effect. Report numbers off and on
  (`tools/go-test-with-options.sh <worktree> 'rankVerify: true, subGroupJobRank: true' -run '^$' -bench
  'BenchmarkAllocateWithHyperNodeSearch/success/subgroup' -benchtime=3x ./pkg/scheduler/actions/allocate/`).

## Commits (proposal analysis §1.5)

1. the job-level score of a job with SubGroups (pure, tested);
2. the switch and the ranked search for these jobs;
3. tests that need both, and the documentation.
