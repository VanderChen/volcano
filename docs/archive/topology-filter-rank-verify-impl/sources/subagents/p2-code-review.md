# P2 independent code review — `deterministicTieBreakEnable`

Subagent: `p2-code-review` (`code-review` type), role: independent code reviewer. It did not write the
code and changed no file. Three passes; the texts below are its answers, shortened only where marked.
Dispositions are in `PROPOSAL_COMMIT.md` §6.2.

## Pass 1 — `9723e8291..c610f0e5e` (commits `4c5f506b9`, `c610f0e5e`)

No must-fix issues. Two should-fix (one docs/commit claim, one test gap) and one nit; the code paths themselves held up.

### Issue 1: "The same input then gives the same placement" does not hold above 100 nodes per scope

- File: `docs/user-guide/how_to_configure_scheduler.md:126` (same claim in the body of `4c5f506b9`). Severity: should-fix.
- Problem: the tie key only orders the candidates that reach `prioritizeNodes`, and that set is not deterministic. `allocateResourcesForTasks` samples feasible nodes (`CalculateNumOfFeasibleNodesToFind`), starting from the process-global `lastProcessedNodeIndex` in `pkg/scheduler/util/predicate_helper.go:82-151`. That cursor advances by a count that depends on the timing of 16 parallel workers.
- Evidence: with the option on, default flags, one single-pod job and a fresh cache per run, 20 identical runs gave 1 placement with 100 tied nodes and 3 different placements with 300 tied nodes.
- Related caveats: the node-level unit is `task.UID`, which is the pod UID (`job_info.go:224`), so resubmitting a workload changes node choices, while job and SubGroup units are name-based; rounds live in memory, so a restart or toggling the option resets them; the P1 benchmark has a 128-nodes-per-rack shape (`hypernode_search_benchmark_test.go:343`) and does not appear to override the sampling flags, so it may be affected.
- Suggested fix: reword the docs and commit message to say the choice among the evaluated tied candidates is deterministic. State that full reproducibility needs `--percentage-nodes-to-find=100` (or scopes no larger than `--minimum-feasible-nodes`), the same pod UIDs and the same round.

### Issue 2: Tests do not pin the unit at node or SubGroup level, or anything at job level beyond "runs agree"

- File: `pkg/scheduler/actions/allocate/tie_break_test.go:312` (also `:230`, `:370`). Severity: should-fix.
- Problem: `TestAllocateTieBreakSpreadsTasks` uses 16 jobs with one task each, so job ID and task UID are interchangeable, despite its comment "The tie key contains the task".
- Evidence: mutated through `go test -overlay`, all eight targeted tests still passed with each of these:
  - `allocate.go:1288` unit `string(task.Job)` instead of `string(task.UID)`. With this mutant, 16 tasks of one job on 8 tied nodes all land on one node; the real code uses 6.
  - `allocate.go:813` unit `string(subJob.Job)` instead of `subJob.UID`.
  - `allocate.go:773` round replaced by `0`, or unit replaced by `""`. The job-level round, which is the rejected-binding case that motivates rounds, is untested.
- Eleven other mutants were killed: key ignoring round, unit or candidate; prune as a no-op; no session guard; no PodGroup reset; rounds kept when off; round 0 at SubJob or node level; constant node unit; map order at job level when on.
- Suggested fix: add a one-job, N-task case asserting more than one node is used (confirmed to kill the first mutant); add a SubGroup analogue; add a job-level case showing the pick changes with round and with job, for example a table over `selectBestHyperNodeForJob`.

### Issue 3: Job-level `-Inf` scores behave differently when the option is on

- File: `pkg/scheduler/actions/allocate/allocate.go:779`. Severity: nit.
- Problem: if every candidate scores `-Inf`, `score == highestScore` is true on the first iteration and the candidate is compared against the `""` sentinel. Base and off always return "no solution found".
- Evidence: with the option on, 18 of 32 jobs got a HyperNode and 14 got the error. Not reachable with today's finite plugin scores.
- Suggested fix: add `bestHyperNode != ""` to the condition.

### No findings

Logging (levels and keys match the surrounding code); commit hygiene (`Signed-off-by` and `Co-authored-by: Copilot` on both commits; the only inaccuracy is the claim in Issue 1).

### Checked and found correct

- Off path: only flag-guarded additions against `9723e8291`, no change in `math/rand` use; the full allocate package passes.
- Unit and round: correct at all three call sites.
- Round advance: once per session (`ssn.UID` is a fresh UUID per `OpenSession`); a re-pop in the same session keeps the round, and the nominated and regular phases are disjoint.
- Nil map: `begin` is only reachable after `resetTieRounds`, with no early return between; `of` on a nil map is safe; on/off/on toggling works.
- Pruning: the map is bounded by `ssn.Jobs`; a recreated job is reset in `begin` before any `of`; a job missing from one snapshot restarts at 0.
- Suppressed jobs: with the alpha UnschedulableJobCache gate they are not popped, so their round does not advance; base does not retry them either.
- Races: the non-test allocate code starts no goroutines, and the tie code runs on the session goroutine.
- Tie order: strict total order with a name fallback; the NUL separator is unambiguous for Kubernetes names; FNV and SplitMix constants are right.
- Semantics when on: NaN, exact-float ties and empty-set returns match the util helpers; the `BestNodeFn` and single-candidate paths are unchanged.
- Test stability: targeted tests pass with `-race -shuffle=on -count=5`; the off-path "more than one outcome" assertion fails falsely with probability about 7e-9.
- Test standards: repetition is justified in comments, and the hand-built multi-session cache has precedent in `capacity_test.go`.
- Docs: the YAML matches `conf.Configuration`; "returns to its default when removed" is covered by `TestParseArgs`.

## Pass 2 — `9723e8291..428f4b329` (commits `6713932d2`, `428f4b329`)

All three dispositions hold; one new test gap (should-fix) and two nits, no code defects.

### Issue: Job-level tests do not pin that only highest-scored candidates can win

- File: `pkg/scheduler/actions/allocate/tie_break_test.go:257` (`TestSelectBestHyperNodeForJob`). Severity: should-fix (test only).
- Problem: dropping `score == highestScore` from the tie branch at `allocate.go:779` still passes every test, yet that mutant lets a lower-scored HyperNode win when the option is on. The sampled subtests only assert `chosen.Len() > 1` or `== 1`, never that the choices are in `tieTestRacks`. The "highest score wins without a tie" row passes only because, for job `ns/job` in round 0, `high` happens to have the smallest key.
- Evidence: with the mutant applied through `go test -overlay`, `TestSelectBestHyperNodeForJob` passed 200 of 200 runs. On the subtests' own inputs the mutant returned `zone-0-rack-low` (score 1 against 5) in 17 of 256 calls; the real code did so in 0 of 256.
- Suggested fix: have `tieTestChoices` take the allowed candidates and assert each result is one of them. Because the mutant's result also depends on map iteration order, also run the "highest score wins" row over the sample jobs, or compute the expected winner with `order.less` as `TestSelectBestByTieKey` does.

### Nits

- `docs/user-guide/how_to_configure_scheduler.md:123`: "returns to its default when … its value is not a boolean" is slightly off. `Arguments.GetBool` also accepts strings that `strconv.ParseBool` can parse, so a quoted `"true"` turns the option on. Suggest "cannot be read as a boolean".
- `tie_break_test.go:231-234`: the "1 in a billion" comment on `tieTestSamples` holds for `math/rand` but not for the job-level case. Map iteration order favours the first slot at 5/8, so a regression to map order would pass "the same job and round" about once in 2000 runs. `TestAllocateTieBreak` (40 runs) still covers it; only the comment needs rewording.

### Dispositions of pass 1

- Issue 1 (overclaim): confirmed. The docs notes and the `6713932d2` message match the code: flag names and defaults, units per level, recreated-PodGroup behaviour, in-memory rounds and their reset, node sampling.
- Issue 2 (test gaps): confirmed. The four mutants that survived before are now killed.
- Issue 3 (`-Inf`): confirmed. The `bestHyperNode != ""` guard restores base behaviour, and removing it fails the `-Inf` row.
- Mutation claim: consistent with the reviewer's rerun (13 of its 14 mutants killed; the survivor is the new one above).
- Gates: targeted tests pass with `-race -shuffle=on -count=10`; the full allocate package, `go vet` and `gofmt` are clean. The reviewer did not rerun `./pkg/scheduler/...`, lint or `make verify`.

### Answers to specific questions

- `wantUsed = nodes / 2`: justified and stable. The bound is about 56·(3/8)^16 ≈ 8.5e-6, matching the comment. The result is fixed for the current hash and name-derived pod UIDs, so there is no run-to-run flakiness.
- `newTieTestAction(nil, …)`: hides nothing. `selectBestHyperNodeForJob` never reads `alloc.session`.
- Helpers `tieTestChoices`, `newTieTestAction`, `tieTestRacks`: reasonable. Setting the round directly is acceptable because it is an input to the function under test, and the `begin` → `of` wiring is covered by the multi-session tests.
- `deterministic=false` rows: not flaky. Membership always holds, and the rows pin base behaviour, including the `-Inf` error.

## Pass 3 — `9723e8291..b2b68d08e` (commits `2fe52e5de`, `b2b68d08e`)

All three dispositions are confirmed and there are no new findings.

- Job-level tests pin highest-scored only (should-fix): confirmed. With `score == highestScore` dropped via `go test -overlay`, `TestSelectBestHyperNodeForJob` failed in 2000 of 2000 runs. The row "the highest score wins without a tie/deterministic=true" alone failed in all 2000, so the kill does not depend on map iteration order in practice. The other three checks that can catch it failed in 1470 to 1738 of the 2000 runs.
- Docs "cannot be read as a boolean" (nit): confirmed; it matches `Arguments.GetBool`.
- `tieTestSamples` comment (nit): confirmed; 4·(1/4)^16 is about 1 in a billion for evenly spread choices.

Other checks on this pass:

- Production code: `allocate.go`, `tie_break.go` and `conf` are identical to the second-pass tree.
- Earlier mutants: the four that survived the first pass and the removed `-Inf` guard are still killed (only these five plus the one above were rerun, not the coordinator's full list of 22).
- Stability of the real tree: the function-level tests pass 200 times shuffled, and all tie tests pass with `-race -shuffle=on -count=5`. `go vet` and `gofmt` are clean.
- Commits: both carry `Signed-off-by` and `Co-authored-by: Copilot`.

The reviewer ran only the allocate package and no benchmarks. Its scratch directory `/tmp/vc015-review-p2` is removed and `git status --short` is empty.
