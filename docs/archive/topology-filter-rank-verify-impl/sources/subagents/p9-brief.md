# Phase brief: P9a and P9c — retry with another order of the SubGroups when no solution is found

Read `implementer-common-brief.md` (same folder) first. It holds the rules, the fixtures and the gates.

## Where

- Worktree and starting commit: given in your prompt (the tip of P8, which contains P4, P6, P7a, P7b, P8).
- Two stacked branches:
  1. `feat/015-topology-filter-rank-verify-impl-p9a-order-retry`
  2. `feat/015-topology-filter-rank-verify-impl-p9c-retry-prechecks`
- P9b (which SubGroups are of the same kind, doubling, "try only once") is **not** part of this brief. P9a
  treats every SubGroup as a kind of its own, which the design names as the fallback (§4.5.1, proposal
  analysis §4g: "P9a does not implement the declaration, which equals always taking the fallback").

## Why

A job with several SubGroups is placed SubGroup by SubGroup in a fixed order. An earlier SubGroup can take
the only place a later one can use (design §2.3: SubGroup X takes rack a; SubGroup Y, whose pods select
nodes that only rack a has, finds no room; the job fails although "Y first" works). The normal search
never tries another order. Design §4.5 adds a retry that runs **only after** the normal search found no
solution in any layer; a job the normal search places never enters it, so its placement does not change.

## The rules (design §4.5.1 is authoritative; read it twice, and §4.5.2–§4.5.5, §4.4 for the cache, §12.1)

Switch: allocate argument `subJobOrderRetryEnable` (`conf.EnableSubJobOrderRetryKey`, field `orderRetry`
in `searchOptions`), default off, independent of the other switches (it must work with and without
`hyperNodeRankVerifyEnable`, `hyperNodeFitBoundEnable`, `subGroupJobRankVerifyEnable`, the usable region).

P9a, per candidate HyperNode of the job in which the normal search placed some SubGroups and then failed
to place another one ("blocked"), from narrow to wide, each to its end:

1. A promoted set, empty at first, that only grows. After each failed trial the blocked SubGroups join it.
2. The next order: promoted SubGroups first, the others after them in their queue order. Inside the
   promoted set: narrower effective tier limit first; equal limits: most recently blocked first. A promoted
   SubGroup that is blocked again moves to the front as the design describes ("前移"); with every SubGroup
   a kind of its own this is always possible unless it is already at the front.
3. One job-level trial in that order which does **not** stop at the first SubGroup that cannot be placed:
   it skips it and goes on, and ends knowing every blocked SubGroup.
4. Success → adopt the trial and keep it (no discard and replay). Otherwise check the end conditions of
   the design (success; the first SubGroup in the order cannot be placed even in the empty candidate; a
   failed trial without any blocked SubGroup; a promoted SubGroup blocked again that cannot move forward;
   the step bound D, which is the number of SubGroups while each is a kind of its own) and go on.
5. **A failed retry leaves no trace**: the reasons of the job and the state of its tasks
   (`NodesFitErrors`, `JobFitErrors`, `LastTransaction`, HyperNode placement of the job and its SubJobs,
   the recorder) are what the normal search left. With the switch on, a job that stays unschedulable reports
   exactly what it reports with the switch off.
6. Unschedulable job cache (proposal analysis §4e, rules 1, 3, 4): rejections of failed retry trials are
   added to those of the job; a successful retry records the rejections of its winning trial under the
   normal rule; a job that made retry trials and stays unschedulable is marked uncacheable
   (`ssn.MarkJobUncacheable`).
7. A summary per candidate that entered the retry: number of retries, the promoted SubGroups at the end,
   the end reason (exactly one of the design's list), the number of kinds, D. Log it at V(3) (details per
   retry at V(4)); add a counter metric by end reason (look at `pkg/scheduler/metrics` for the conventions;
   keep label cardinality bounded: no job names).

P9c, in a second branch: the three prechecks of the design that avoid useless trials, **only for jobs that
cannot be ready without every SubGroup** (not for elastic jobs): the capacity threshold; the counting
condition; of two candidates with the same usable nodes only the narrower one is retried. A candidate that a
precheck skips records a key-less resource rejection like the fit bound does (proposal analysis §4e, rule 2)
and its end reason says which precheck.

The prototype patch implements the rules (search it for the retry code and its environment switch); the
probes that exercised it are in the 004 task folder: `probes/termination-cases/` (`TestProto8T6`, `T9`–`T16`:
hand-made scenarios, design appendix B says what each shows), `probes/termination/`,
`probes/termination-theory/`. Port the hand-made scenarios into a repository table test; they are the
acceptance test. Do not copy the prototype's structure where the proposal analysis §3.5 objects to it.

## Tests the phase needs

- The §2.3 example: off → 0 of 2 SubGroups placed, on → both, with the order "Y first".
- The hand-made scenarios T6, T9–T16 as table rows: scheduled or not, number of retries, end reason.
- The guaranteed class (design §4.5.3): same task spec, same SubGroup size, different tier limits, every
  task required. Small random scenarios with a planted legal placement (seeded, a few hundred, memory
  bounded): the retry always schedules them, whatever the initial order; the number of retries never
  exceeds D.
- A job the normal search places is placed identically with the switch on, and makes no retry trial
  (differential over the benchmark test cases and the SubGroup scenarios; callback counts equal).
- A job that stays unschedulable reports the same with the switch on and off (`describeSearchResult`), and
  the failed retries leave no allocation behind (allocate and deallocate events balance; node idle
  resources as before).
- The retry keeps its winner: no deallocate events for the adopted trial; with a ResourceClaim.
- Elastic job (minAvailable below the number of tasks; minSubGroups below the number of SubGroups).
- Cache rules: uncacheable after failed retries; rejections of a successful retry.
- Interaction rows: with rank-verify on and off; with the fit bound; with the usable region (the HB
  scenario of design §4.7.3 that needs both, if the P7b tests have it).
- P9c: each precheck skips exactly the candidates the design says (the 12-CPU example of §4.5.1 for the
  counting condition), never for elastic jobs, and never a candidate in which the retry would have
  succeeded (differential against P9a on the random scenarios above).
- Benchmark rows for the failure path: an unschedulable job of 2 policies × 16 and × 64 SubGroups in the
  benchmark fixture; report task attempts and time, switch off, P9a, P9c.

## Documentation

`docs/user-guide/how_to_configure_scheduler.md`: table row and notes — when the retry runs, what it
guarantees and what it does not (design §4.5.3: say "not found", never "does not exist"), cost on the
failure path and its bound, no configuration of a count, what is logged.

## Report

One report for the two branches in the format of the common brief. Include the table of hand-made
scenarios with the observed number of retries and end reasons, and the benchmark numbers.
