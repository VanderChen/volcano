# P3a independent code review — extracting the trial and the adoption of a HyperNode

Subagent: `p3a-code-review` (`code-review` type), role: independent code reviewer. It did not write the
code and changed no file. Reviewed `b2b68d08e..84e17e3f7` (commits `671b42a19`, `ab0034d33`, `84e17e3f7`).
The text below is its answer. Dispositions are in `PROPOSAL_COMMIT.md` §6.3.

**No must-fix, should-fix or nit findings: P3a is a pure move.** Every call into the session, plugins, recorder, statements and job/subJob objects keeps its arguments, count and order on every path. The only change in log output is the `allocate.go:<line>` call site of the four moved `klog.V(3).InfoS` lines.

## Findings

All four are suggestions for the next phase; none is a defect in this one.

1. **suggestion — `allocate.go:615-617` (doc of `tryJobInHyperNode`)**
   - What: the trial ends with `RecoverSubJobStatus(job)` (:654), which restores from the snapshot the caller took at :502. The doc does not state that precondition.
   - It also understates the reset: `job.AllocatedHyperNode` and `AllocatedHyperNodeDirty` are reset too, and the trial overwrites the job's fit errors (:629-630).
   - Scenario: a second caller that does not call `SnapshotSubJobStatus` first silently rolls the placement back to the snapshot of an earlier `allocateForJob` call for the same job.
   - Fix: comment only — name the precondition and the full reset.

2. **suggestion — `allocate.go:702/718`, `:751-755`, `:767` (placement boundary)**
   - What: `adoptSubJobWinner` folds `bestHyperNode` into the current `subJob.AllocatedHyperNode` / `job.AllocatedHyperNode`. It therefore expects the pre-trial placement, which today is guaranteed only because :718 runs before selection. The doc does not say so.
   - Scenario: a caller that keeps the winner live and skips the restore adopts on trial-modified placement. Equivalence would then depend on two different LCA implementations agreeing (`HyperNodeIndex().LowestCommonAncestor` in the trial, `HyperNodes.GetLCAHyperNode` in adopt).
   - Fix: document "restore before adopt". Alternatively, make `captureHyperNodePlacement` the first statement of `trySubJobInHyperNode` and return it in `subJobTrial`; nothing runs between :702 and :703, so that is still a pure move. The restore stays in the caller after `Discard`.

3. **suggestion — `allocate.go:533-537` vs `:711`, `:785-787` ("did the trial work")**
   - What: the verdict lives in different places. For a subJob it is inside the trial: `allocateResourcesForTasks` returns nil, already discarded, unless the subJob is ready or pipelined. For a job the caller must evaluate `ops > 0 && (JobReady || JobPipelined)` while the statements are live, after `RecoverSubJobStatus`, and without calling either plugin for an empty trial.
   - Scenario: the second caller has to reproduce that sequence exactly.
   - Fix: do not move it into `tryJobInHyperNode` now, since that would shift plugin calls into the `CollectJobRejections` scope. In the next phase, put the verdict in one helper shared by both callers. The `subJobTrial.statement` doc could say "nil when the subJob ended neither ready nor pipelined".

4. **suggestion — `allocate.go:584-590`, `:756-765` (same-typed parameters)**
   - What: `jobWorksheet` / `remaining` (and the subJob pair) are the same type, so a swapped call compiles.
   - Scenario: swapped in a scratch tree, the suite catches it only as a livelock: `TestAllocateWithNetWorkTopologies` spins until the test timeout.
   - Fix: for the second caller, pass the trial or a struct rather than two positional worksheets.

## Verified identical

- **Moved bodies:** all four are token-identical to the removed code after renaming (scripted comparison). The only additions are `var trial`, `ssn := alloc.session` and `return trial`.
- **Job loop order:** trial → `SaveOperations` → empty check and `continue` → `JobReady || JobPipelined` → backup → `Discard`.
- **SubJob loop order:** capture → trial → `SaveOperations` → `Discard` → restore.
- **Winner path:** `RecoverOperations` and both error returns stay in the callers, ahead of the adopt call.
- **`adoptSubJobWinner` order:** LCA → set subJob → update job → `ShallowCopyFrom` → rejections → `SaveSubJobDecision` → log.
- **Closure always runs:** `CollectJobRejections` calls `evaluate` on both branches, so `trial.worksheet` is never nil.
- **No field overwrite:** `trial.rejections = …` assigns one field, so the fields the closure wrote survive.
- **Same session:** `alloc.session` is assigned once in `Execute` (:177).
- **Struct copy:** the trial structs hold only pointers, slice headers and a float; there is no lock and `go vet` is clean. The callers never append to the returned slices.
- **Allocation:** before and after, the closures do not escape and nothing moves to the heap.
- **Control flow:** no `defer`, no new shadowing of `err` or `stmt`, no added early return.
- **Logs:** levels, messages, keys and values are unchanged; nothing in `pkg/scheduler` uses caller function names.

## Tests

The existing tests are sufficient for a move.

- **Suite:** the allocate package passes at each of the three commits.
- **Coverage at HEAD:** every block of the four new functions and both loops is executed. That includes the empty trial, the not-ready trial, gradient fallthrough and rejections present. A probe showed the subJob loop hits both a nil statement (97 times) and a non-nil statement without operations (42 times).
- **Not executed by any test:**
  - the error returns at :558-560, :566-568, :729-731 and :737-739 (they sit between the loop and the adopt calls; correct by inspection);
  - the nomination fast path inside `allocateForSubJob` at :678-680, i.e. a job trial fed by `allocateFromNomination`.
- **Scratch mutations, all caught:**
  - swapped worksheets in either adopt function → timeout;
  - placement captured after the trial → 2 tests fail;
  - `RecoverSubJobStatus` removed → 6 tests fail.
- **Caveat:** the characterization tests pin callback counts, not the order of `JobReady`, `JobPipelined` and recorder calls. That order rests on the textual comparison, not on tests.

## Commit hygiene

- **Build:** each hash passes `go build ./pkg/scheduler/...` and `go vet` on the package; gofmt and `git diff --check` are clean.
- **Self-contained:** the per-commit stats sum to the total (167+/83−), so no commit rewrites lines from an earlier one.
- **Messages and trailers:** the messages are accurate, and `Signed-off-by` and `Co-authored-by: Copilot` are present on all three.

## Housekeeping

- **Clean-up:** the scratch directory and worktree are removed, and `git status --short` prints nothing.
- **Other worktrees:** `/tmp/vc015-base` and `.vc015-regress-p3a-scratch/before` are not the reviewer's; left untouched.
- **Host load:** no benchmarks. Test runs were niced with `GOMAXPROCS=4`, but the swapped-worksheet mutation runs livelocked and spun for about 8 minutes in total, which may show as noise in the benchmark comparison.
