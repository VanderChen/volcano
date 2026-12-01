# P9a — assessment of the work in progress (p9-implementer-3, 2026-11-30)

State assessed: `volcano-015-p9` at `b9c007410` (15 `wip:` commits on `1a520955f`), before any change of mine.
Method: read the whole diff `1a520955f..b9c007410` against `subagents/p9-brief.md`, design §4.4/§4.5/§12.1 and the
prototype (`probes/prototype-round8-…patch`, `scope_repair.go`: `placeSubJobsInOrder`, `repairJob`, `repairLadder`);
build; one capped run of the tests.

## Verdict

The code is sound enough to finish; I do **not** start over. The rule that is implemented is the design's rule with
every SubGroup a kind of its own (the prototype's "double" rule with classes of one), and it is implemented as a
separate file with small seams in the search. One defect found by reading (below); what is missing is verification
and packaging, not code.

## Build and tests (run)

- `go build ./pkg/scheduler/... ./cmd/scheduler/...`: exit 0.
- `go test -count=1 ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/metrics/` (cap 16G): `ok` 45.7 s, `ok` 0.04 s.

## What of the brief is implemented (static, unless noted)

| Brief | State | Where |
|---|---|---|
| Switch `subJobOrderRetryEnable`, default off, independent | done | `conf/constants.go`, `searchOptions.orderRetry`, `parseArguments`; `TestParseArgs` rows |
| Runs only after the search found no HyperNode in any layer | done | single call before the unplaced exit of `allocateForJob` |
| Candidates = those in which a trial placed SubGroups and then could not place another; narrow → wide, each to its end | done | `orderRetryNotes.failedTrial` at the 4 places a job trial fails (2 in the search that tries all, 2 in `verifyRankedForJob`) |
| Promoted set that only grows; order: promoted first, others in queue order; narrower effective tier limit first, then blocked last first; "moves to the front" | done | `promotedSubJobs.next/promote/canMoveForward` — same decisions as the prototype's `repairLadder` (`limit-recent`, `reblock ""`, `stop`, dedup) |
| Trial that does not stop at an unplaced SubGroup, knows every blocked one | done | `tryJobInHyperNode(…, order)`; the search's loop already goes on after an unplaced subJob, so the retry uses the same function with an order |
| End reasons, first that applies | done | succeeded, front_subgroup_unplaced, nothing_blocked, promoted_subgroup_blocked_again, step_bound; D = number of subJobs of the worksheet |
| Keeps the winner (no discard and replay) | done | `finalStmt.Merge(trial.statements...)`, `adoptJobWinner` |
| Leaves no trace | done | `searchLeft`: `JobFitErrors`, `NodesFitErrors`, `LastTransaction`, `Pod.Spec.NodeName`, nominations, Recorder decisions; HyperNode placement by `RecoverSubJobStatus` at the end of every trial |
| Cache rules 1, 3, 4 | done | `*failed = append(…)`; `rejectionsWithWinner` → `adoptJobWinner`; `MarkJobUncacheable` when a trial was made |
| Summary at V(3), detail at V(4), counter by end reason | done | `endOrderRetry`, `metrics.RegisterSubJobOrderRetry` (5 fixed label values) |
| Tests of the brief | present, pass | `order_retry_test.go` (13 test functions): table of 21 hand-made rows × 3 searches (T6 both variants, T9, T10, T11 ×2, T12 as assertions of every unplaced row, T13, T14, T15, T16 ×2 as "D retries"), guaranteed class (100 seeded scenarios × 2 orders × 3 searches), places-the-same over `searchBenchTestCases()`, callbacks, ResourceClaim, cache, nominations, usable region, benchmark workloads, waiting trial, later job, unusable score |
| Benchmark rows of the failure path | present, **not measured** | `failure/short-of-rack` × {pool, room} × {2×16, 2×64 SubGroups} |
| Docs | present, **not checked sentence by sentence** | user guide table row + 11 notes; `docs/design/metrics.md` row |

## What is wrong

1. **`needsEverySubJob` takes a SubGroup that is ready already for one the job still needs** (static; to be shown by a
   test). A job whose policies need every SubGroup (`minSubGroups` = number of SubGroups) and whose `minMember` is
   below its pods can have a SubGroup that runs with its minimum and has a pod left. That SubGroup is in the worksheet.
   When it is promoted and reaches the front, and its leftover pod has no room in the candidate, the trial ends with
   `front_subgroup_unplaced` and the candidate is given up, although the job does not need that pod and another
   order of the remaining SubGroups can place it. Never an illegal placement, but a lost one. Fix: such a job needs
   "every subJob" only if every subJob of the worksheet is still not ready.
2. The comment of `trialSubJobs.push` says the worksheet queue orders a ready subJob after those that are not. That
   is not so for a subJob of the required set (`organizeJobWorksheet` compares "required" first). The behaviour
   (leftover pods after the other SubGroups, as the prototype and the design say) is fine; the comment is not.

## What is missing

- **No report, no verified evidence.** The predecessor's differential outputs (`interrupted-20261130/ev/`) show no
  problem line, but nobody checked the harness or reran them; its mutation run stopped at 22 of 61 mutations.
- Off-path differential against `1a520955f` to be redone (dumps of both trees compared).
- On/off differential to be redone with the strict classification, terminating pods, and jobs that run in part.
- Mutation list to be run to the end in a scratch worktree, and extended for what I change.
- Benchmarks of the failure path to be measured.
- Gates (`tools/gates.sh`), forced-on suites.
- History: 15 `wip:` commits to be turned into reviewable ones.
- P9c: nothing exists.

## Is argument-off behaviour plausibly untouched? (static)

Yes. With `orderRetry` false: `retryNotes` is nil and every method of it is a no-op on a nil receiver;
`tryJobInHyperNode` gets `order == nil`, for which `subJobsOf` wraps the queue of the worksheet (`pop`/`push`/`empty`
are the calls the loop made before), the new `continue` only skips code guarded by the option, `leaveIn` has nothing
to push; `retryWithOtherOrders` returns at once. The only difference without the argument is one more key in the
V(3) log line "Search options of the allocate action changed". To be confirmed by the dump on both trees.

## Things I will look at more closely while finishing

- A waiting (pipelined) retry trial is kept at once, as the design says ("成功就采用"), also where a later candidate
  could bind the job. P6 prefers ready to waiting within a tier in the ranked search; the retry does not. Measure how
  often it matters before deciding.
- The cost: with every SubGroup a kind of its own D = k, and the benchmark workload (one rack short) makes k − 1
  retries of k SubGroups in every zone.
