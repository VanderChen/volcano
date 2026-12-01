# P3a behaviour and regression analysis — trace equivalence

Subagent: `p3a-regression-review` (general-purpose), role: customer behaviour and regression analyst.
BEFORE = `b2b68d08e` (head of P2). AFTER = `84e17e3f7` (first version of the P3a commits) and
`dc4e4205f` (the revised commits that are kept). The text below is the subagent's final message,
unedited except for this header. Dispositions are in `PROPOSAL_COMMIT.md` §6.3.

## Summary verdict

**Equivalent, within what the probe exercises.** That holds for both the commits I was given (`84e17e3f7`) and the revised tree that will be kept (`dc4e4205f`), each compared with BEFORE `b2b68d08e`.

- **Traces:** all 132 scenario variants (28 scenarios) are byte-identical — 28,276 lines, 2,727,046 bytes, same SHA-256.
- **Stability:** each variant ran three times in-process and produced the same trace each time, so a random tie cannot explain a match.
- **Logs, metrics, allocations:** equal at verbosity 5 under a stated canonicalisation, equal metric snapshots, heap objects per `Execute` within run-to-run noise.
- **Coverage:** every statement of the four new functions is executed; three blocks of unchanged code in the two search functions are not.

**Not proven:**
- wall-clock performance (no benchmarks, by instruction);
- real bind and API-server effects;
- configurations I did not build (listed under Unverified risks).

**Not run:** 13 of the 27 planned sensitivity mutants (m15–m27), cut by the wrap-up request.

## Trace comparison

The probe was one `_test.go` file injected with `-overlay`, the same file for all three trees. A probe plugin sits first in the first tier and records:

- **Ordered events:** PrePredicate, Predicate (sorted per task, since they run in parallel), Allocate/Deallocate, Allocatable, QueueNodeFilter, node score tables, HyperNode order with scores, job/subJob ready and pipelined calls, job/subJob gradient calls.
- **Session state before and after `Execute`:**
  - task status, node, last transaction;
  - node idle/used/releasing/pipelined;
  - job and subJob `AllocatedHyperNode`, `NominatedHyperNode`;
  - `JobFitErrors`, `FitError()`, per-task reason/message/fit errors;
  - dirty jobs, tie rounds.
- **Session close:** PodGroup status and conditions, Pod `PodScheduled` condition, recorder events, `Record`/`Forget` calls on a recording unschedulable-job cache.
- **Cache state after close.**

Variants per scenario:
- `deterministicTieBreakEnable` off and on (on only for the three tie scenarios);
- `UnschedulableJobCache` gate off and on;
- a minimal probe (predicate and event handler only) to check that the full probe changes nothing — its projection matched in every case.

No scenario without ties showed a shared best score with the option off.

| Scenario | What it exercises | Variants / lines (events) | BEFORE vs `84e17e3f7` | BEFORE vs `dc4e4205f` |
|---|---|---|---|---|
| a-hard-job-fits-several-racks | (a) four feasible racks, fullest wins | 5 / 1256 (850) | identical | identical |
| b-best-racks-fail-in-trial | (b) two fullest racks pass the resource filter and fail in the trial (selector mismatch; fragmentation) | 5 / 1118 (707) | identical | identical |
| c-no-rack-fits-for-different-reasons | (c) all-fail path: one slot, taint, selector, memory; fifth rack filtered; fit-error text and rejections | 5 / 596 (170) | identical | identical |
| d-no-rack-fits-a-zone-does | (d) gradient fallthrough rack → zone | 5 / 1734 (1328) | identical | identical |
| e-subgroups-fit-racks-of-a-zone | (e) three SubGroups, each in a rack, job in a zone | 5 / 1344 (918) | identical | identical |
| f-subgroup-fails-in-first-job-candidate | (f) first rack places two SubGroups, third fails; statements discarded | 5 / 1816 (1320) | identical | identical |
| g-without-gang-partial-placement | (g) no gang: 3 of 4 tasks committed over four rounds | 5 / 728 (397) | identical | identical |
| h-elastic-job-is-pushed-back | (h) minMember 2 of 6: five `allocateForJob` rounds, last fails | 5 / 995 (614) | identical | identical |
| i-two-sessions-capacity-freed | (i) fails, occupant removed, succeeds, idle third session | 5 / 1376 (468) | identical | identical |
| j-nominated-rack-is-first-candidate | (j) nomination fast path taken | 5 / 587 (321) | identical | identical |
| j-nominated-rack-is-last-candidate | (j) nomination invalidated in the first trial | 5 / 641 (375) | identical | identical |
| k-two-jobs-compete-for-racks | second job finds the first job's rack full | 5 / 942 (513) | identical | identical |
| l-subgroups-of-a-job-without-topology | unconstrained job gradient; racks fail partially, zone fits | 5 / 850 (549) | identical | identical |
| m-pipelined-rack-wins | winner is pipelined (one allocated, one on releasing resources), not committed | 5 / 513 (257) | identical | identical |
| n-hypernode-order-fails | injected HyperNode-order error for one rack | 4 / 1020 (696) | identical | identical |
| n-allocate-fails-in-trial | injected Allocate-event error inside a trial | 5 / 1213 (807) | identical | identical |
| n-allocate-fails-in-subjob-replay | "Failed to recover operations" at subJob level | 5 / 1223 (817) | identical | identical |
| n-allocate-fails-in-job-replay | "Failed to recover operations" at job level | 5 / 1287 (841) | identical | identical |
| n-prepredicate-fails | PrePredicate rejection collected in the trial scope | 5 / 879 (428) | identical | identical |
| n-queue-cannot-allocate-a-task | Allocatable rejection collected in the trial scope | 4 / 832 (476) | identical | identical |
| p-subgroups-with-soft-topology | as (e) with soft SubGroup topology | 5 / 1344 (918) | identical | identical |
| q-failed-rack-stays-within-reach | `adoptJobWinner` records rejections of a reachable failed rack although the job is placed | 5 / 973 (612) | identical | identical |
| r-subgroup-fails-in-a-rack-within-reach | same through `adoptSubJobWinner`, propagated to the job level | 5 / 1054 (723) | identical | identical |
| s-no-rack-passes-the-resource-filter | "No hyperNode gradient for job" early return | 5 / 338 (12) | identical | identical |
| t-ties-hard-job | ties at every level, tie-break on | 3 / 874 (594) | identical | identical |
| t-ties-subgroups | ties with SubGroups, tie-break on | 3 / 1004 (748) | identical | identical |
| t-ties-rounds-advance | three sessions, tie rounds 0, 1, 2 | 3 / 1272 (612) | identical | identical |
| u-last-rack-is-not-tried-for-subgroups | makes `job.ResetFitErr()` per job candidate observable | 5 / 467 (126) | identical | identical |
| **Total** | 28 scenarios | **132 / 28,276 (17,197)** | **132/132** | **132/132** |

**Supporting comparisons**

- **Runs.** BEFORE and `84e17e3f7` were each run twice plus two coverage runs. `dc4e4205f` was run once (three repeats) plus one coverage run.
- **Metrics.** Snapshots of `volcano_*` series after each variant are identical for all three trees (5,490 lines). Counter values and histogram sample counts are compared; time-valued gauges only by presence.
- **Logs.**
  - `allocate.go` records in order: identical in 132/132 files (8,070 records), after excluding the V(5) node listing in `prioritizeNodes` and the "Added Job" lines, which follow map and parallel order.
  - `statement.go` records in order: identical in 132/132 (11,430 records).
  - Whole log as a multiset: identical in 132/132 (88,980 lines), after dropping four record kinds from `gang.go`, `binpack.go` and `network_topology_aware.go` that depend on map iteration order and differ just as much between two runs of the same build.
  - Counts of the four moved messages match (`84e17e3f7`): 484, 678, 130, 410.
- **Block execution counts** (`84e17e3f7`).
  - 70 of 72 blocks in the moved code that start with the same statement have equal counts. The other two are a keying artefact: `ssn := alloc.session` now also appears in the new functions.
  - Of 364 blocks in unchanged functions, all are equal except 4–6 in the sort comparator of `organizeJobWorksheet` and the map loop of `selectBestHyperNodeForJob`, which differ equally between two runs of the same build.
- **Allocations.** Heap objects per `Execute`, median of 21, deterministic tie-break on, small benchmark-fixture workloads:

| Workload | BEFORE (2 runs) | `84e17e3f7` (2 runs) | `dc4e4205f` (1 run) |
|---|---|---|---|
| rack-jobs | 318,731 / 318,745 | 318,696 / 318,735 | 318,726 |
| subgroup-jobs | 140,379 / 140,367 | 140,356 / 140,357 | 140,368 |
| fragmented | 17,271 / 17,269 | 17,274 / 17,274 | 17,275 |
| unmatched-selector | 19,630 / 19,630 | 19,627 / 19,626 | 19,628 |

  The min–max spread within one run is about 0.1%; one extra object per trial would add 128 to rack-jobs.
- **Existing tests.** 37 search-related tests (148 subtests) pass identically on BEFORE and `84e17e3f7`.

**Probe sensitivity (partial)**

The moved code of `84e17e3f7` was mutated through an overlay to check whether any trace changed. The null mutant gave 0/132.

| Mutant | Result |
|---|---|
| m01 no `RecoverSubJobStatus` | 104/132 traces differ |
| m02 no `JobFitErrors` baseline | 10 |
| m03 no `ResetFitErr` | 5 (scenario u only) |
| m04 job worksheet not cloned | 127 |
| m05 score not summed | test fails |
| m06 no push-back | 10 |
| m07 no ready break | 86 |
| m08 job trial drops rejections | 28 |
| m09 `adoptJobWinner` without worksheet | endless loop (timeout) |
| m10 `adoptJobWinner` without rejection record | 6 |
| m11 no `SaveJobDecision` | 95 |
| m12 no `ResetSubJobFitErr` | 10 |
| m13 subJob worksheet not cloned | 30 |
| m14 subJob trial drops rejections | 28 |

- All 14 mutants that ran were detected.
- m03 was undetected until scenario u was added; that was a real blind spot, now closed.
- m08, m10 and m14 are visible only with the `UnschedulableJobCache` gate on.
- **Not run:** m15–m27 (five in `adoptSubJobWinner`, six loop statements, two log mutants). Sensitivity to those statements rests on the block-count and log comparisons only.

## Uncovered paths

All blocks of `tryJobInHyperNode` (14/14), `adoptJobWinner` (3/3), `trySubJobInHyperNode` (5/5) and `adoptSubJobWinner` (4/4) were executed, in both `84e17e3f7` and `dc4e4205f`. Not executed, in unchanged code, and equally uncovered in BEFORE:

- **`allocate.go:498-500`** — "Empty job worksheet" return. Callers only pass non-empty worksheets (`allocate.go:258`, `:441`).
- **`allocate.go:558-560`** — "Cannot find best hyper node for job". Needs a non-empty score map with no score above −Inf (`allocate.go:869`).
- **`allocate.go:669-671`** (`:674-676` in `dc4e4205f`) — "Empty subJob worksheet" return. SubJobs are queued and pushed back only when non-empty (`allocate.go:368`, `:644`).

Static cross-check of what the probe cannot see:

- **Textual move.** The four extracted bodies are line-for-line identical to BEFORE `:529-555`, `:602-610`, `:667-673`, `:711-724` after the renames (`trial.*`, `remaining`, `rejectionsByHyperNode`, `alloc.session`).
- **Evaluation order.** `subJobWorksheetsBackup[bestHyperNode]` is now read before the three placement statements instead of after (`allocate.go:740-741`); those statements do not touch the map.
- **Follow-up in `dc4e4205f`.** `captureHyperNodePlacement` moved to the first statement of `trySubJobInHyperNode` (`:815`) and is restored from `trial.placementBefore` (`:722`). Nothing runs between the old and new capture points.
- **Logs.**
  - `84e17e3f7`: 70 klog call sites before and after, same message texts; 26 keep their line, 29 shift by +84, 15 move by other offsets.
  - `dc4e4205f`: the set of verbosity plus message is identical to BEFORE. The four moved calls are at `:599`, `:637`, `:785`, `:822`.
- **Metrics.** No metric call is in the moved code; the call sites stay in `buildAllocateContext` (`:236`, `:242`) and `allocateResourcesForTask` (`:1395-1396`, `:1412-1413`).
- **Events.** `allocate.go` sends none. They are derived from job state in `cache.go:1793` and `:1204`, which the probe compared.
- **Compiler** (`84e17e3f7` only). Both trial closures "do not escape" and nothing is "moved to heap" in either version; the new functions are not inlined.
- **Exported API.** `go doc -all` is identical for all three trees.

## Before/after matrix

| Area | Before → after | Evidence |
|---|---|---|
| API, CRDs, exported Go API | no change (one file; unexported functions and types only) | static |
| Configuration, arguments, defaulting, validation | no change (`parseArguments` at `allocate.go:150` untouched) | static; test (both tie-break values) |
| Placement and HyperNode choice | no change | test (132 traces) |
| Plugin-visible callback order and counts | no change | test (17,197 events) |
| PodGroup phase, conditions, `job-allocated-hypernode` annotation | no change | test; needs cluster for the real API write |
| Pod `PodScheduled` reason/message, nominated node | no change | test; needs cluster |
| Events (`FailedScheduling`, `Unschedulable`, `Scheduled` on PodGroup) | no change | test |
| Pod "Scheduled" event after bind | not exercised (mock cache does not bind) | needs cluster |
| Unschedulable-job cache records (alpha gate, default off at `volcano_features.go:83`) | no change | test (recording fake); real cache not run |
| Metrics | no change in series, counters, histogram counts; time-valued gauges not compared | test + static |
| Logs | same messages, keys, verbosity and order; only the `allocate.go:<line>` header changes for 44 call sites | test + static |
| Performance | no extra heap object per trial; one extra non-inlined call per trial and per adoption; wall time not measured | test (allocation counts) + static; benchmark is the coordinator's |
| State across sessions, upgrade, rollback | no change: cache state after close identical, including the three-session scenarios; no persisted format involved | test + static |
| Concurrency | moved code is sequential; race detector not run by the subagent | static |

## Items for Kind

The coordinator's `kind/p3/run.sh` scenarios already match the paths that matter. Pass means base and P3a builds agree on the following.

1. **fits-best** — same rack, same nodes, since scores are distinct.
2. **best-fails** — same winning rack; scheduler log at `-v=3` shows the same sequence of "Try to allocate resource for job in hyperNode" and one "Allocate job to hyperNode success".
3. **no-fit** — byte-identical PodGroup `Unschedulable` condition message, Pod `PodScheduled` reason/message per pod, and PodGroup/Pod `FailedScheduling` event messages. It should name the last rack by name.
4. **subgroups** — same rack per partition, same `volcano.sh/job-allocated-hypernode` annotation.

Worth adding if cheap: an elastic job (minAvailable below replicas) to see the push-back on a real binder, and freeing capacity under no-fit to see the job placed in a later cycle. Compare messages after normalising timestamps and the transition ID.

## Unverified risks

- **No benchmark and no race-detector run by the subagent.**
- **Thinner evidence for `dc4e4205f`.** It got one probe run and one coverage run; the escape-analysis diff, the existing-test subset and the mutants were run on `84e17e3f7` only.
- **Mutants m15–m27 not run.**
- **Job-level ties are not visible to the probe.** The absence of ties with the option off rests on three in-process repeats per variant across all runs.
- **Paths not built as scenarios** (all in unchanged code, but they feed the moved rejection wrappers):
  - hard or preferred PodGroup anti-affinity;
  - several queues with proportion or capacity;
  - more than 100 nodes per HyperNode (node sampling);
  - sharding;
  - DRA and PVC;
  - scheduling gates;
  - the real unschedulable-job cache;
  - a real binder.
- **Base quirks surfaced, not caused by P3a.**
  - The PodGroup event and the gang condition count unschedulable tasks differently ("2/2" vs "1/2" in scenario c).
  - A failed job-level replay leaves one task allocated in the session.

## Run record and cleanup

- **Scratch location.** Everything lived under `<workspace>/.vc015-regress-p3a-scratch/`; nothing was written to `/tmp`, and `GOTMPDIR`/`TMPDIR` pointed into the scratch directory. It held the probe (`probe_test.go`, injected as `zz_vc015_p3a_probe_test.go`), overlay files, helper scripts and outputs.
- **BEFORE tree.** `git -C volcano-015 worktree add --detach <scratch>/before b2b68d08e`.
- **Probe command**, run in each tree:
  `VC015_PROBE_OUT=… VC015_PROBE_REPEAT=3 nice -n 10 go test -p 4 -count=1 -overlay <overlay>.json -run '^TestVC015P3a' ./pkg/scheduler/actions/allocate/`
  Coverage runs added `-covermode=atomic -coverpkg=…/actions/allocate -coverprofile=…`; mutants added `-timeout 45s`.
- **Other commands.** `go build -gcflags=-m` and `go doc -all` on the package; the existing-test subset with `go test -v -run '<list>'`.
- **Incident.** One mutant (m09) looped at over 100% CPU for about six minutes before it was killed by PID. That overlapped a `go test -race ./pkg/scheduler/...` of the coordinator on the host (19:38–19:46 UTC).
- **Cleanup.** `git worktree remove <scratch>/before` succeeded and the scratch directory is deleted.
- **Disclosure.** The subagent also ran `git worktree prune` on the shared repository, which was not needed. The registration of `/tmp/vc015-review-p3a/wt`, whose directory no longer exists, is gone from `git worktree list`; it cannot tell whether its owner removed it or the prune cleared a stale entry.
- **Final state.** `git -C <workspace>/volcano-015 status --short` prints nothing. `/tmp/vc015-p3a-fix` was also clean at `dc4e4205f`. No file was written into either worktree or the task folder.
