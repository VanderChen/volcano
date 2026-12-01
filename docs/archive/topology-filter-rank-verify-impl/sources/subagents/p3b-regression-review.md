<!-- Report of the subagent p3b-regression-review (general-purpose), round 1, on fa79214a6 (before) vs 5fd064104 (after). Saved verbatim by the coordinator. -->

# P3b behaviour and regression analysis — `fa79214a6` (BEFORE) vs `5fd064104` (AFTER)

With the option off, AFTER is equivalent to BEFORE: every trace is byte-identical and the logs differ by one added key. With the option on, the "same HyperNode as before" claim does not hold in two cases that use only in-tree plugins (F1, F2), and a few smaller differences fall outside the listed intended ones. All numbers below are from `5fd064104`; everything first measured on `ba27a8a3d` was re-run.

Change 1 (`keepWinner`) is right as committed. Its status condition and its scope are both needed, but no in-repo test pins either.

## 1. Option off: trace equivalence (test)

The probe was three `_test.go` files injected with `-overlay`, the same files for both trees. It recorded:
- **Callbacks, in order:** PrePredicate, Predicate (sorted per task), Allocate/Deallocate, HyperNode-order calls with the network-topology-aware scores, job/subJob ready and pipelined calls.
- **Session state before and after `Execute`:** task status, node and last transaction; node idle/used/releasing/pipelined; job and subJob `AllocatedHyperNode` and nomination; `JobFitErrors`, `FitError()`, per-task reason/message.
- **Session close:** PodGroup phase, conditions and annotation; Pod `PodScheduled` condition; events; `Record`/`Forget` on a recording cache; cache state after close.

Variants were tie-break off and on, each with the cache gate off and on, plus tie-break on with the new key explicitly `false`. Tie-break-off variants add a per-node preference from the probe so that no two nodes tie. Seven scenarios that depend on ties (c4, t×3, u, v, y) run only with the tie-break on.

| Comparison | Result |
|---|---|
| Traces | 41 scenarios, 191 variants, 30,059 lines, 14,451 callback events: byte-identical, SHA-256 `43e5a451…e3ca49` on both trees |
| Stability | each variant run 3 times in-process, same trace each time |
| Logs at `-v=5` (allocate.go, statement.go, recorder.go) | 23,264 records, same order in 191/191 after normalising the session UID |
| Only log difference | the V(3) record "Search options of the allocate action changed" gains `hyperNodeRankVerify=false` (`allocate.go:165`) |
| Change 2 (moved log line) | "Allocate subJob to hyperNode success": 626 records on both trees, same position, keys and values |
| Older binary with the key set to `true` | ignored: 82 on/off comparisons on BEFORE, no difference |

Probe sensitivity, by mutating the option-off path of AFTER:

| Mutant | Traces that differ |
|---|---|
| null | 0/191 |
| subJob search ranked when off | 186/191 |
| job search ranked when off | 149/191 |
| every pending job uncacheable | 32/191 |
| `needScore=false` in the old loop (two sites) | 0/191 — equivalent with the option off; killed by in-repo tests with it on |
| `jobTrialSucceeded` without the statements check | 0/191 — equivalent with the option off; survives the in-repo suite (see F8) |

Per scenario (variants / lines (events)); all 41 are identical, so there is no first difference to report:

| Scenario | Exercises | Size |
|---|---|---|
| a-fits-several-racks | four feasible racks, distinct scores | 5 / 736 (405) |
| b-best-fails-in-trial | two fullest racks fail in the trial | 5 / 631 (295) |
| c-no-rack-fits | one slot, taint, selector, memory | 5 / 475 (90) |
| c2-no-fit-two-tiers | racks fail, zones fail | 5 / 489 (70) |
| c3-subgroups-no-fit | no zone hosts three SubGroups | 5 / 1246 (665) |
| c4-elastic-subgroup-no-fit | SubGroup kept with a leftover, then the job fails | 3 / 477 (183) |
| d-racks-fail-zone-fits | job-level candidates are zones of two racks | 5 / 776 (365) |
| e-subgroups, f-subgroup-fails-first-zone | SubGroups in racks of a zone; other zone fails | 5 / 1881 (1330) each |
| g-no-gang | no gang plugin, partial placement | 5 / 734 (220) |
| h-elastic | minAvailable 2 of 6, popped until full | 5 / 929 (380) |
| h2, h3, h4, h4z, h6, h7 | elastic job with a leftover task, six shapes | 5 / 529–684 (210–270) |
| h5-elastic-zone-spread | second pop places in another rack | 5 / 869 (410) |
| i-capacity-freed | three sessions | 5 / 933 (140) |
| j, j2 | nomination fast path taken / invalidated | 5 / 461 (155), 5 / 651 (310) |
| k-two-jobs | second job finds the best rack full | 5 / 969 (520) |
| l-subgroups-no-job-topology | unconstrained job gradient | 5 / 961 (525) |
| m, m2, m3, m4 | pipelined winner, four orders, one with a SubGroup | 5 / 626–661 (240–265) |
| n-order-error ×2 | injected HyperNode-order error | 5 / 631 (295), 5 / 701 (370) |
| n-allocate-error-1/-2/-9 | injected allocate-event error in trial, subJob replay, job replay | 5 / 701–746 (365–405) |
| n-prepredicate | PrePredicate rejection | 5 / 586 (270) |
| q-failed-rack-within-reach | failed rack stays reachable | 5 / 574 (255) |
| s-no-candidate | resource filter leaves nothing | 5 / 321 (10) |
| t-ties ×3 | ties, tie-break on, two sessions | 3 / 436–721 (192–465) |
| u, v, y | running-task bonus; declared minResources; two zones fit | 3 / 394–1090 (195–804) |

## 2. Option on vs off, tie-break on in both (test)

Each scenario ran with the cache gate off and on. Of 41 scenarios:
- 24 are identical in placements, HyperNodes/annotation, messages and cache calls.
- 2 differ only in cache calls.
- 9 differ in messages (three of them also in cache calls).
- 4 differ in placements.
- 2 are not comparable, because the injected fault is keyed on a call count.

Repeating every comparable scenario for 32 job names (each has its own tie order) gave no placement difference in 32 scenarios; the six that differ are below.

**Intended differences, with the smallest scenario that shows each**

| # | Difference | Scenario | Evidence |
|---|---|---|---|
| 1 | fewer trials; one Allocate per task of the winner, no Deallocate | a | task attempts 8→2, allocate events 18→2, deallocate 16→0 |
| 2 | leftover reasons come from the chosen HyperNode | h4 (large task tried first) | "In hyperNode zone-0-rack-2" → "…rack-0" on the Pod condition, Pod event and PodGroup event |
| 2 | same, and the Pod reason changes too | h6 | `Schedulable` "can possibly be assigned to zone-0-rack-2-node-0" → `Unschedulable` with rack-0 reasons |
| 3 | uncacheable mark | q, h3 | `Record` (resource-fit rejection with node keys) → `Forget` |
| 4 | scoring before trying, also when nothing fits | c | HyperNode-order calls 0→4 |
| 5 (new in `5fd064104`) | a waiting job's pods report the nodes they are held for | m3, m4 | off names rack-1 and rack-0 nodes; on names rack-2 nodes, and task-1 is `Unschedulable … once resource is released` instead of `Schedulable` |

Totals over the 41 scenarios (gate on):

| Callback | Off | On |
|---|---|---|
| task attempts (PrePredicate) | 377 | 236 |
| predicates | 620 | 354 |
| allocate events | 660 | 216 |
| deallocate events | 571 | 131 |
| HyperNode-order calls (candidates scored) | 142 (160) | 200 (227) |
| ready calls (job + subJob) | 928 | 627 |

**Differences outside the intended list**

| Scenario | What differs | Frequency |
|---|---|---|
| v-zones-declared-minresources | another zone is chosen (F1) | 32/32 names |
| u-running-task-bonus | another rack is chosen (F2) | 13/32 names |
| n-order-error ×2 | job not placed at all (F3) | 32/32 |
| j, j2 (nomination) | same rack, different node (F4) | 21/32, 23/32 |
| b, h5, j, u | PodGroup event of a placed job loses a stale "Node: …" suffix (F6) | always |
| h7 | leftover pod reports a node of a discarded rack (F5) | always |

**Risk spots you asked about**

- **Scores before vs after trials.** Static: network-topology-aware reads `used`, which its Allocate and Deallocate handlers change symmetrically (`network_topology_aware.go:365`, `:379`), and task node names, which a discard clears. group-topology-affinity reads the placement of peer PodGroups, not the job's own trials. Test: in the score listings I read, the only candidate scored by both searches in the same state with different values is u's rack-2 (14.06 vs 64.06, the bonus). I did not read every line before deleting the scratch.
- **Zones as job-level candidates.** d is identical. v differs (F1).
- **Elastic job, popped twice.** h, h2, h3 and h5 place identically; messages differ only as listed above.
- **Mixed mode.** e, f, l, y, c3 and c4 are identical; m4 differs only by intended difference 5.
- **Pipelined winner.** m and m2 are identical. On `ba27a8a3d`, m2 with the option on named a node of the failed rack; `5fd064104` fixes it. It is the only scenario of the 36 present then whose on-trace changed between the two commits.
- **DRA.** `TestAllocateRankVerifyWithResourceClaim` with the option forced off: "best rack is zone-0-rack-1" (last tried) passes; "best rack is zone-0-rack-0" fails with no bind. The log shows `Reserve plugin DynamicResources failed … claim allocation not found for node`, then `Failed to recover operations`. With the option on both pass. This matches the design's claim.

## 3. Option on without the tie-break (test, 400 runs per option)

| Scenario | Off | On | χ² (homogeneity) |
|---|---|---|---|
| y: two SubGroups choose between two tied racks | 193 / 207 | 193 / 207 | 0.00, 1 df — agree |
| t-ties-subgroups | 232 / 56 / 55 / 57 | 268 / 49 / 37 / 46 | 7.76, 3 df (5% critical value 7.81); 2.45 in an earlier run on `ba27a8a3d` |
| t-ties-hard-job: four equal racks, job without SubGroups | 243 / 42 / 53 / 62 | 105 / 88 / 96 / 111 | 97.3, 3 df — differ |
| u | 0 / 400 | 205 / 195 | 275.6, 1 df — differ (F2) |

- SubJob-level ties agree. In t-ties-subgroups the job-level choice is the old loop in both modes, so the skew towards the first rack is shared.
- Job-level ties for jobs without SubGroups do not agree: the old search favours the first candidate by name (61%; 64% in the earlier run), the ranked search is uniform (F7).
- No-fit messages under random trial order: c and c2 give one text, the same on and off; c3 gives 9 texts and c4 gives 4, the same sets on and off.

## 4. Before/after matrix

| Area | Option off | Option on | Evidence |
|---|---|---|---|
| API, CRDs | none | none | static |
| Config key | `hyperNodeRankVerifyEnable` under `configurations[allocate].arguments`, read every session (`allocate.go:155-169`) | — | static; test |
| Parsing and defaulting | absent or `false` → off | `true` and the string `"true"` → on | test (9-session toggle) |
| Validation | `"yes"` and `1` → warning log and off; a wrong-case key is ignored silently | same | test; static (`arguments.go:82-108`) |
| Hot reload with a pending job | — | mode follows the config in the next session; messages byte-identical across all 9 sessions | test; ConfigMap reload needs cluster |
| Placement | unchanged | same in 32/38 comparable scenarios; F1–F4 otherwise | test |
| PodGroup annotation | unchanged | follows placement | test; API write needs cluster |
| No-fit messages | unchanged | byte-identical (c, c2, c3, c4, s, i) | test |
| Messages of placed or waiting jobs | unchanged | intended 2 and 5; F5, F6 | test |
| Events | unchanged | same texts as the conditions; Pod "Scheduled" after bind not exercised | test; needs cluster |
| Unschedulable-job cache (alpha) | unchanged | `Forget` instead of `Record` when reachable candidates were untried; real cache not run | test (recording fake) |
| Metrics | unchanged | `e2e_job_scheduling_latency` is observed once per placement in a trial (`allocate.go:1471`, `:1488`), so its count drops with the trials | static |
| Logs, changed | one key added to the V(3) options record | "Allocate subJob to hyperNode success" comes from `rank_verify.go`, without `score` for an unscored single candidate | test |
| Logs, new | — | V(4) "Ranked hyperNodes for job" / "…for subJob"; error "Cannot rank hyperNodes for job" / "…for subJob" | test |
| Logs, gone | — | "Save operations", "Recover operations", "Failed to recover operations" on the ranked path; 5,174 → 2,669 records over the 41 scenarios | test |
| Rollout, rollback | no persisted state; only `alloc.options` | toggling needs no restart | static; test |
| Downgrade | older binary ignores the key | — | test |
| Availability | unchanged | a scorer error stops the job's whole search (F3) | test |
| Performance, success path | unchanged | see totals in §2 | test (counts only) |
| Performance, failure path | unchanged | same trials plus one scoring call per candidate (c: 0→4, c2: 0→6) | test |
| Performance, SubGroup jobs | unchanged | job level still tries every candidate (e: task attempts 30→22) | test |
| backfill, preempt, reclaim, gang-preempt | unchanged | option read only at `allocate.go:527` and `:748`; a nomination is honoured under a different condition (F4) | static; test for F4; real preemption needs cluster |
| Third-party `HyperNodeOrderFn` | unchanged | called before trials and on candidates that would fail; error handling differs (F3); set-dependent scores differ (F2) | test |
| Third-party event handlers | unchanged | no dry-run Allocate/Deallocate pairs for the winner or for untried candidates | test |
| Whole in-repo allocate suite with the option forced on | — | 73 of 77 top-level tests pass | test |

The four tests that fail when the option is forced on assert the off state by design: `TestParseArgs`, the off cases of `TestAllocateForJobCallbacks`, one off case of `TestAllocateTopologyRejectionsRespectHighestAllowedTier`, and the on-vs-off comparison in `TestAllocateRankVerifyMatchesTryingAllHyperNodes`.

## 5. Findings

**F1 — should-fix (decision): a job without SubGroups can get another zone.**
- Smallest case (v): hard tier 2, two tasks, PodGroup `minResources` above what any rack has idle, so the job's candidates are the zones. Off picks zone-0 (rack-0, 71.9); on picks zone-1 (50.0 vs 45.3). 32/32 names.
- Cause: off scores a job-level candidate by the HyperNode its subJob chooses inside it; `rankHyperNodesForJob` scores the candidate itself (`rank_verify.go:115-130`). The two agree only when the subJob lands on the candidate.
- Needs `minResources` larger than the tasks request; a controller-computed value did not trigger it in d.
- Disposition: document as a known difference or rank by the inner choice; add the scenario as a test either way.

**F2 — should-fix (decision): the running-task bonus can pick another rack.**
- Smallest case (u): a SubGroup limited to a zone runs a task in rack-2 and places one more. Rack-0 is fullest and rejects the task by node selector; rack-1 and rack-2 tie on binpack; a second SubGroup forces the job to the zone.
- Off always picks rack-2. On picks rack-1 for 13/32 names (205/400 at random), and the SubGroup's `AllocatedHyperNode` widens from rack-2 to zone-0.
- Cause: the bonus goes only to candidates tied at the maximum of the set scored together (`network_topology_aware.go:399`).
- The user guide attributes this to "a plugin"; it is the default in-tree one, and the sentence "the chosen HyperNode is the same" is not true here. Design §4.3.4 anticipated it.
- Disposition: make the bonus a tie key, or say it plainly in the doc.

**F3 — should-fix: a scorer error stops the whole search.**
- With the option on, an error for any candidate of the tier leaves the job unplaced (`rank_verify.go:95`, `:122`; `allocate.go:532`, `:751`). Off loses only that candidate.
- In-tree scorers are unaffected: network-topology-aware never errors, and group-topology-affinity errors for the whole job.
- No in-repo test executes these lines.
- Disposition: skip the candidate, or document it in the plugin contract; add a test.

**F4 — note: nomination.**
- On honours a gang-preempt nomination when the nominated HyperNode ranks first; off when it is first by name. The rack is the same, the node differs (j: 21/32, j2: 23/32). j2 with the option on keeps the nominated nodes.
- Design §4.4 item 3 anticipates this; the user guide does not mention it. I set the nominations by hand.

**F5 — should-fix (doc or small code): leftover pod names a discarded rack.**
- Smallest case (h7): minAvailable 2 of 3; the best-scored rack places the large task and fails; the next rack is kept without it. On reports "Schedulable … can possibly be assigned to zone-0-rack-1-node-0" for the leftover pod; off names rack-2. Neither is the chosen rack.
- The doc sentence for intended difference 2 overclaims here.
- A fix is safe only at job level (`verifyRankedForJob`); see the judgement of change 1.

**F6 — note: PodGroup event of a placed job.**
- Off appends the node reason of the last failed rack by name ("…; Node: job-task-1: In hyperNode zone-0-rack-3: …") to the event of a job that is fully placed; on does not (b, h5, j, u).
- Benign, but outside the documented differences.

**F7 — note: job-level ties without the tie-break.**
- `selectBestHyperNodeForJob` keeps the first maximum of a map iteration (`allocate.go:935`); the ranked search shuffles (`rank_verify.go:66`). See §3.

**F8 — should-fix (tests).**
- `TestAllocateRankVerifyLeftoverTasks` passes with the option forced off, so it does not pin intended difference 2. The small task is tried first and the large one only in the second pop, where both searches see one rack. h4 tells them apart.
- `jobTrialSucceeded` without `len(trial.statements) > 0` (`allocate.go:626`) survives the in-repo suite. With the option on it changes HyperNodes and messages in h3 and n-prepredicate, and adds ready/pipelined calls in 17 scenarios.
- `keepWinner` mutants that survive the in-repo suite: clear any status; clear only tasks the search discarded; clear `Allocated` only.

**Judgement of change 1 (`keepWinner`, `rank_verify.go:389-400`)**

- **Clearing is right.** `TaskSchedulingReason` prefers `LastTransaction` (`job_info.go:991`). m2, m3 and m4 report the right nodes; without it they do not.
- **The status condition is right and needed.** A kept trial leaves tasks only `Allocated` or `Pipelined`. Dropping the condition changes c4: a leftover task of a kept SubGroup loses its history, and when the job then fails in that candidate its no-fit message differs from the option-off one.
- **`Pipelined` is needed.** Clearing only `Allocated` leaves m4's waiting task stale.
- **Iterating all scoped tasks is needed.** Clearing only tasks this search discarded leaves m4 stale, because the history comes from earlier job-level candidates.
- **Committed rounds of an elastic job are safe.** Those tasks are `Binding` (`statement.go:336`) and already cleared by the commit; h, h3 and h5 did not change between `ba27a8a3d` and `5fd064104`.
- **Other subJobs are safe.** The job-level scope exists only for jobs without SubGroup policy (`allocate.go:527`), whose tasks all belong to the default subJob.
- **Mixed mode is safe.** The old job-level loop clones the kept tasks with a nil last transaction (`statement.go:447`), so a replayed waiting SubGroup job reports the right nodes (m4). Its discard rewrites the last transaction from the live placement (`statement.go:381`), so the failure path is untouched: c3 and c4 match the option-off messages, also over 400 random orders.
- **Gang's unschedulable count is safe.** It reads the last transaction of `Pending` tasks only (`gang.go:241-249`).
- **What it leaves stale:** leftover `Pending` tasks placed by a discarded higher-ranked trial (F5). Clearing those at subJob level would break the no-fit identity, as the c4 mutant shows.

**Coverage map**

| Risk | In-repo test | Gap / proposal |
|---|---|---|
| Parsing, reload | `TestParseArgs` | — |
| Callback counts | `TestAllocateForJobCallbacks` | — |
| No-fit messages, job level | `TestAllocateForJobFitErrors` (both modes) | — |
| No-fit messages, mixed mode | only via benchmark workloads | add c4 |
| Leftover reasons | `TestAllocateRankVerifyLeftoverTasks` | does not discriminate; put the large task first |
| Waiting job, job level | `TestAllocateRankVerifyPipelinedJob` | — |
| Waiting job, SubGroup | none | add m4; it kills the scope and `Pipelined` mutants |
| Empty trial of a ready elastic job | none | add h3 with the option on |
| Uncacheable mark | `TestAllocateTopologyRejectionsRespectHighestAllowedTier` | subJob-level mark untested |
| Scorer error | none | add after F3 is decided |
| Bonus, job level | `TestAllocateRankVerifyJobWithRunningTask` | SubGroup level (u) untested |
| Declared minResources (v) | none | add after F1 is decided |
| Nomination with the option on | none | optional |
| DRA | `TestAllocateRankVerifyWithResourceClaim` | — |
| `rank_verify.go` statement blocks | 96 of 111 executed | unexecuted: scorer-error returns, V(4) listing, `!captured` returns, discard of a failed job trial |

**Kind run: what pass means**

| Scenario | Pass |
|---|---|
| fits-best | rack a on all four builds; with the option on, one "Try to allocate resource for job in hyperNode" and no "Recover operations" for the job |
| best-fails | rack b on all four; with the option on, two trials (a fails, b kept) |
| subgroups | racks a, b, c, one partition each, same annotation on all four |
| no-fit | PodGroup condition, Pod conditions and events byte-identical on all four after UID normalisation; same number of PodGroup updates in 20 s; with the option on, "Ranked hyperNodes" appears every cycle at `-v=4` |
| pvc | rack a, claim bound, volume node equals pod node on all four |
| releasing | waits for rack c and runs there on all four; with the option on, both pods name rack c nodes while waiting; base and option-off may name other racks, which is expected |

Missing, in order of value:
1. An elastic job with a leftover pod (intended difference 2 on a real API server).
2. Editing the ConfigMap while no-fit is pending (condition unchanged, options record at `-v=3`).
3. The base image with the key set (ignored).
4. u or v, once F1 and F2 are decided.
5. DRA and gang-preempt nomination, if the cluster allows.

**Unverified risks**
- Real binder and API writes.
- The real unschedulable-job cache: the fake returns no cached rejections, so skipping was never exercised.
- group-topology-affinity with the option on.
- More than 100 nodes per HyperNode, sharding, soft topology, three or more tiers.
- PVC and scheduling gates.
- preempt, reclaim and backfill after allocate in one session.
- Nominations produced by the real gang-preempt action.
- Race detector and benchmarks were not run (benchmarks by instruction).
- The "5/8 for the first of four candidates" explanation in F7 is my inference from map iteration; the measured frequencies are in §3.

**Run record and cleanup**

- **Branch move.** The worktree changed under me at 21:41 UTC. I pinned my own worktree to `ba27a8a3d`, confirmed it reproduced the earlier outputs byte for byte, then moved it to `5fd064104` and re-ran everything: traces, logs, on/off, 32-name samples, random runs, toggle, option-off overlays, mutants, forced-on suite, coverage.
- **Commands.** `nice -n 10 go test -count=1 -timeout 120s -overlay <json> -run '^TestVC015P3b…' ./pkg/scheduler/actions/allocate/` for every probe and mutant run. Unmodified in-repo runs of `actions/allocate` and `framework` passed (36.7 s and 0.06 s). No run hit the timeout.
- **Scratch.** `<workspace>/.vc015-regress-p3b-scratch/`, with `GOTMPDIR` and `TMPDIR` pointing into it. `/tmp` was writable, but my standing instructions forbid writing there.
- **Worktrees.** Two of my own (`before`, `after`), removed with `git worktree remove`; no prune. `/tmp/vc015-base` and `/tmp/vc015-gates` are not mine.
- **Final state.** Scratch deleted. `git -C …/volcano-015 status --short` prints nothing; head is `5fd064104`. Nothing was written into the worktree or the task folder.
- **Two slips.** I created and immediately removed an empty `/tmp/vc015-regress-p3b` at the start. My first `go test` had `GOFLAGS=-mod=mod` exported; `go.mod` and `go.sum` were unchanged afterwards.
<!-- Round 2 of the subagent p3b-regression-review, on fa79214a6 (before) vs 89344c351 (after). Saved verbatim by the coordinator. -->

# P3b regression recheck — `fa79214a6` (BEFORE) vs `89344c351` (AFTER)

With the option off, AFTER is still byte-identical to BEFORE. With it on, your three expected changes are confirmed (v, the scorer-error scenarios, h7) and nothing else moved. There is no must-fix. The F5 measurement shows the PodGroup condition count changes for a waiting elastic job, and the dynamic-resource-allocation sentence in the guide does not hold in a tier that is tried all.

## 1. Option off: trace equivalence (test)

| Comparison | Result |
|---|---|
| 41 scenarios, 191 variants | byte-identical: 30,059 lines, 14,451 callback events, SHA-256 `43e5a451…e3ca49` on both trees |
| Same hash as round one | yes, so the rebuilt probe reproduces round one's BEFORE traces exactly |
| Stability | 3 in-process repeats per variant, no variation |
| Logs at `-v=5` | 23,264 records, same order in 191/191 after normalising the session UID |
| Only log difference | the V(3) options record carries `hyperNodeRankVerify=false` (123 occurrences) |
| "Allocate subJob to hyperNode success" | 632 records on both trees, same position |
| 13 scenarios added this round, 45 variants | identical on both trees (7,534 lines, 4,040 events) |

Not re-run this round: the option-off sensitivity mutants and the base image with the key set. BEFORE and the probe are unchanged, so the round-one results stand.

## 2. Option on vs off, tie-break on in both (test)

Of the 41 original scenarios, 27 are identical in placements, HyperNodes/annotation, messages and cache calls with the cache gate off and on (24 in round one). Over 32 job names, placements differ only in j, j2 and u.

**Your expected changes**

| Expectation | Result |
|---|---|
| v identical | Confirmed: 0/32 names differ; 400/400 random runs land in zone-0-rack-0 in both modes. The zone tier is not ranked (one log record). |
| Scorer-error scenarios identical to off | Confirmed for both (fitting rack, failing rack): 0/32 differ; one job-level and one subJob-level tier not ranked. |
| h7 leftover reports the chosen rack | Confirmed: reason `Unschedulable`, message `…; Node: In hyperNode zone-0-rack-0: 0/4 nodes are unavailable: 4 Insufficient cpu.` Off still says `Schedulable … zone-0-rack-2-node-2`. |
| Nothing else | Confirmed for every verdict. One callback count changed: c2 makes 7 HyperNode-order calls with the option on, where it made 6. |

**Every remaining difference, classified**

| Scenarios | Difference | Classification |
|---|---|---|
| b, h5, j, u | PodGroup event of a placed job no longer ends with node reasons of a HyperNode that was not chosen | intended: guide, "When a job is placed, the event…" |
| h4, h4z, h6, h7 | leftover pod reports the chosen rack's reasons | intended: guide, "…some of its pods are left over…" |
| m3, m4 | waiting job's pods name the nodes they are held for | intended: guide, "When a job waits…" |
| h3, q, h4z, h5, u (gate on) | `Forget` instead of `Record` | intended: guide, cache note |
| u | another rack for 13/32 names | intended: the documented exception (network-topology-aware preference) |
| j, j2 | same rack, another node for 21/32 and 23/32 names | documented: nomination note |
| failure paths (c, c2, i, …) | HyperNode-order calls before any trial | documented: scoring note |
| n-allocate-error-1, -9 | not comparable (fault keyed on a call count) | — |

**New scenarios this round**

| Scenario | Result | Classification |
|---|---|---|
| c5: a SubGroup that can be placed fails in the last rack by name; the other SubGroup fits nowhere | pod reasons equal; PodGroup condition and event name `job-group-1-task-0` with the option on, `job-group-0-task-0` with it off | intended: the documented exception in the no-fit note |
| w: waiting elastic job with a leftover pod | see finding 1 | leftover part documented; the count is not |
| x3b: three tiers, racks fail, zones fit | PodGroup event of the placed job loses a stale `subJob ns/job: 0/15 hyperNodes available (minResource…)` summary | same class as the placed-job event note |
| j3: nominated rack first by name, a better-scored rack fails | off places 32/32 names; on leaves 16/32 unplaced | nomination note; consequence not stated (finding 3) |
| j4: mirror of j3 | off leaves 19/32 unplaced; on places 32/32 | same note, opposite direction |
| r, x3, x3c, x3d, x3e, the two -Inf scenarios, scorer error for a SubGroup | identical | — |

## 3. Without the tie-break (test, 400 runs per option)

| Scenario | Off | On | χ² (homogeneity) |
|---|---|---|---|
| y: SubGroup-level tie | 197 / 203 | 191 / 209 | 0.18, 1 df — agree |
| t-ties-subgroups | 232 / 65 / 48 / 55 | 256 / 50 / 43 / 51 | 3.56, 3 df — agree |
| t-ties-hard-job | 245 / 63 / 51 / 41 | 96 / 108 / 106 / 90 | 114.5, 3 df — differ, as in round one |
| u | 0 / 400 | 217 / 183 | 297.8, 1 df — differ (documented exception) |

No-fit messages under random order: c and c2 give one text, c3 nine, c4 four, the same sets on and off. c5 gives nine on each side with no text in common, which is the documented exception.

## 4. New-code risks

**Is "ranked and failed ⇒ fits nothing inside" sound? (test + static)**

In every scenario where a later tier is ranked after an earlier ranked tier failed, placements and HyperNodes are equal on and off for 32 names:
- d and c2 (two tiers), r (job with a running task and an `AllocatedHyperNode`).
- h3, h5 and the PrePredicate variant (elastic jobs popped twice).
- m, m2, m3 (pipelined).
- x3, x3b, x3d (three tiers: 8 racks, 4 zones, 2 regions).

The nomination scenarios differ only as the nomination note says.

By reading, the argument holds because the job-level trial in a rack and the subJob-level trial in the same rack inside a wider candidate run the same placement with the same success test (`session_plugins.go:438-439`, `:462-463`), on the same session state. A nomination cannot survive the first tier: the first candidate that does not contain it clears it.

Two cases where it could fail, by inference only (not built):
- HyperNodes with more than 100 nodes, where node sampling can give a second trial in the same rack another result.
- A transient failure in a ranked tier, such as an allocate-event error.

**What now falls back (test)**

- Of the 41 original scenarios, only v and the two scorer-error scenarios have a tier that is not ranked. No scenario that was ranked before falls back otherwise.
- d is still ranked: 6 order calls (4 racks, 2 zones), task attempts 8 → 4.
- A tier that fell back is not counted as unfit: in x3e the zones are tried all and fail, then the regions are tried all too, with the same result as off.

**Cost per class (off → on, cache gate on)**

| Class | Scenarios | Task attempts | HyperNode-order calls (candidates) | Tiers not ranked (job / subJob) |
|---|---|---|---|---|
| Job without SubGroups, fits the first tier | 9 | 61 → 31 | 26 (26) → 35 (35) | 0 / 0 |
| Fits a wider tier, ranked | 4 | 34 → 22 | 7 (7) → 36 (37) | 0 / 0 |
| Elastic, popped again | 10 | 72 → 43 | 29 (29) → 50 (54) | 0 / 0 |
| Not ranked: untried HyperNode inside (v, x3c, x3e) | 3 | 48 → 32 | 6 (14) → 15 (26) | 4 / 0 |
| Not ranked: scorer error or -Inf | 5 | 72 → 70 | 27 (34) → 47 (60) | 4 / 10 |
| Jobs with SubGroups | 7 | 142 → 112 | 52 (67) → 58 (78) | 0 / 0 |
| Nomination | 4 | 20 → 14 | 4 (4) → 10 (10) | 0 / 0 |

Single scenarios:

| Scenario | Task attempts | HyperNode-order calls |
|---|---|---|
| v | 8 → 4 (2 when it was ranked at `5fd064104`) | 2 → 2 |
| x3c | 16 → 4 | 2 → 2 |
| x3e (two tiers tried all) | 24 → 24 | 2 → 11 |
| scorer error, fitting rack | 8 → 8 | 4 → 7 |
| x3 (three tiers, all ranked) | 10 → 5 | 2 → 14 |
| c (no fit) | 4 → 4 | 0 → 4 |
| c2 (no fit) | 3 → 3 | 0 → 7 |
| x3d (no fit) | 6 → 6 | 0 → 6 |

- A tier that is tried all costs at most the option-off trials, plus scoring.
- Static, not counted by the probe: `untriedHyperNodeInside` adds one subJob-gradient plugin call per candidate that has children, per tier and per pop (`rank_verify.go:226`).

## 5. Before/after matrix and the user guide

| Area | Option off | Option on | Evidence |
|---|---|---|---|
| API, CRDs, config key, parsing, defaults | unchanged since round one | `true` and `"true"` turn it on; `"yes"` and `1` fall back to off | test (9-session toggle) |
| Placement | unchanged | equal in 32/32 names except u and nominations | test |
| Tier not ranked | — | tried all when a smaller HyperNode inside was not tried, or a score is an error, -Inf or NaN; result equals off | test (v, x3c, x3e, 5 scorer scenarios) |
| No-fit messages, job without SubGroups | unchanged | byte-identical (c, c2, x3d), also under random order | test |
| No-fit messages, job with SubGroups | unchanged | pod reasons equal; PodGroup message can name another pod (c5) | test |
| Placed or waiting jobs | unchanged | leftover and waiting pods report the chosen HyperNode; condition count can change (finding 1) | test |
| Unschedulable-job cache | unchanged | `Forget` when reachable candidates were untried | test (recording fake) |
| Dynamic resource allocation | fails to bind when the winner is not the last tried | binds in a ranked tier; fails as off in a tier that is tried all | test |
| Logs, changed | options record gains a key | "Cannot rank hyperNodes for job/subJob, trying all of them" (error) | test |
| Logs, new | — | V(4) "Ranked hyperNodes …" and "Not ranking hyperNodes …, trying all of them: …" | test |
| Toggle with a pending job | — | mode follows the config next session; messages equal across 9 sessions | test |
| Metrics | unchanged | `e2e_job_scheduling_latency` sample count follows the number of trial placements | static |
| Other actions | unchanged | option read only in `allocate.go` | static |
| In-repo suite | passes (36.8 s) | forced on: 70 of 78 top-level tests pass; forced off: 68 pass | test |

The tests that fail in the forced runs are the ones that assert one mode or compare the two.

**User guide notes, sentence by sentence**

| Note | Observed |
|---|---|
| Best-scored HyperNode as before, one exception | Holds except u (the exception) and nominations (their own note). The tie distribution without the tie-break is not mentioned (finding 5). |
| Lower-scored HyperNodes are not tried | Holds (a: task attempts 8 → 2). |
| Allocation is kept, so dynamic resource allocation has the state that is used | Holds in a ranked tier. Does not hold in a tier that is tried all (finding 2). |
| Higher-scored HyperNodes that fail are tried and released | Holds (b: 2 deallocate events). |
| Jobs with SubGroups are tried in every candidate | Holds (e, f). |
| Equal scores: random or tie-break order | Holds (§3; ties scenarios 0/32 with the tie-break). |
| Scored before placing, SubGroup candidates together, jobs one at a time; the network-topology-aware case | Holds (c, u). |
| Tiers tried all: scorer failure, -Inf/NaN, untried smaller HyperNode | Holds. Inside such a tier the inner search is still ranked (v: 8 → 4 attempts). |
| No fit: pod reasons same; PodGroup message same except for SubGroups | Holds (c, c2, c3, c4, x3d same; c5 is the exception). |
| No fit takes somewhat longer | Holds (scoring calls). |
| Placed job: event no longer carries node reasons of a HyperNode not chosen | Holds for jobs without SubGroups and for SubGroup-level trials. A job with SubGroups still carries what the last job-level candidate left (finding 4). |
| Leftover pods report the chosen HyperNode | Holds (h4, h6, h7). |
| Waiting job reports the nodes it is held for | Holds (m3, m4). The condition count is not mentioned (finding 1). |
| Nominated nodes used only in the first HyperNode tried | Holds (j, j2). Consequences in finding 3. |
| Cache note | Holds (h3, q, u). |

## 6. Mutants against the in-repo suite of AFTER (test)

| Mutant | Result |
|---|---|
| `jobTrialSucceeded` without the statements check | killed: `TestAllocateRankVerifyLeftoverTasks/the task is tried after the job is placed, in a search that places nothing` |
| `keepSubJobWinner` clears any status | killed: `…LeftoverTasks/the SubGroup of the task is placed, and then the job fails` |
| `keepSubJobWinner` clears only tasks this search discarded | killed: `…PipelinedJob/a job with a SubGroup, after trials in the racks before it by name` |
| `keepSubJobWinner` clears `Allocated` only | killed: same test |
| `keepJobWinner` clears only placed tasks (F5 reverted) | killed: `…LeftoverTasks/the task was placed by the trial of a better-scored rack that failed` |
| `keepJobWinner` clears only pending tasks | survives — equivalent in-tree (finding 6) |
| No untried-HyperNode check | killed: two rows of `…Layers` |
| Tiers that were tried all counted as unfit | killed: `…Layers/zones are tried all after racks that were not ranked` |
| `rankable` always true | killed: `…Layers/racks of which one scores negative infinity are tried all` |

## 7. Findings

No must-fix.

1. **Should-fix (doc): the PodGroup condition count changes for a waiting elastic job.**
   - Scenario w: minAvailable 2 of 3; the best-scored rack places the large pod and fails; the job then waits in rack-2, which has no room for the large pod.
   - Off: `0/3 tasks in gang unschedulable: pod group is not ready, 1 Allocated, 1 Pending, 1 Pipelined, 2 minAvailable; Pending: 1 Schedulable. …`, and the large pod says `Schedulable … zone-0-rack-1-node-0`.
   - On: `1/3 tasks in gang unschedulable: … Pending: 1 Unschedulable. …`, and the large pod is `Unschedulable` with rack-2's reasons.
   - The on text is the consistent one: the job is one task short. Off counted the leftover pod as schedulable through its stale last transaction (`gang.go:241-249`).
   - By inference, the `unschedule_task_count` gauge moves from 0 to 1 the same way.
   - Disposition: one sentence in the leftover/waiting note.

2. **Should-fix (doc): the dynamic-resource-allocation sentence does not hold in a tier that is tried all.**
   - Test: on the in-repo claim fixture, with a plugin that cannot score the other rack, the option on fails to bind when the best rack is not the last tried, exactly as off does.
   - By inference, the declared-minResources case (v) behaves the same, since it uses the same replay.
   - Disposition: add "unless the tier is tried all" to the first note.

3. **Note (doc): a lost nomination can leave the job pending for the session.**
   - j3: on leaves 16/32 names unplaced where off places all.
   - j4, the mirror: off leaves 19/32 unplaced where on places all.
   - I set the nominations by hand.

4. **Note (doc wording): the placed-job event sentence is too general.**
   - With SubGroups, the event still carries the HyperNode summary of the last job-level candidate by name, on and off alike (e).
   - Without SubGroups, what disappears also includes a stale subJob summary, not only node reasons (x3b).

5. **Note: the tie distribution is not in the guide or the draft commit messages.**
   - Without the tie-break, a job without SubGroups lands on the first candidate by name about 61% of the time with the option off, and uniformly with it on.
   - You listed this as documented; I found no sentence.

6. **Note: three small code observations.**
   - The V(4) record for an unusable score prints `score="<internal error: json: unsupported value: -Inf>"`.
   - The two `!d.captured` returns (`rank_verify.go:490`, `:504`) can no longer be reached: a ranked tier that fails has tried every candidate.
   - The half of `keepJobWinner` that clears placed tasks is redundant with `keepSubJobWinner` unless the inner tier falls back, so no test can tell it apart in-tree.

**Coverage map**

| Risk | In-repo test | Gap |
|---|---|---|
| Leftover reasons, both shapes | `…LeftoverTasks` (fails when forced off) | — |
| Empty trial of a ready elastic job | `…LeftoverTasks` row 3 | — |
| Kept SubGroup, then job fails | `…LeftoverTasks` row 4 | — |
| Waiting job, with and without SubGroup | `…PipelinedJob` | condition count (w) not pinned |
| Tier ranked or tried all | `…Layers` (8 rows) | three tiers not covered; x3 and x3e would do |
| Bonus rule | `…TiedRacks` | — |
| SubGroup-level cache mark | `…UntriedRacksOfSubGroup` | — |
| SubGroup no-fit message exception | row 5 of `…LeftoverTasks` | — |
| Claim with a tier tried all | none | optional, after finding 2 |
| Nomination with the option on | none | optional (j3 or j4) |
| `rank_verify.go` statement blocks | 123 of 133 executed | unexecuted: V(4) listings, the two unreachable returns, the discard of a failed job trial's statements |

**Kind run: what pass means**

| Scenario | Pass |
|---|---|
| fits-best | rack a on every build; with the option on, one trial for the job and no replay |
| best-fails | rack b on every build; with the option on, two trials |
| subgroups | racks a, b, c, one partition each, same annotation on every build |
| no-fit | PodGroup condition, pod conditions and events byte-identical on every build after UID normalisation; same number of PodGroup updates; with the option on, "Ranked hyperNodes for job" each cycle at `-v=4` |
| pvc | rack a, claim bound, volume node equals pod node on every build |
| releasing | every build waits for rack c, then runs in rack b; while waiting, the on builds name rack c nodes for both pods and base/off may name other racks; the condition count stays `1/2` on every build |
| leftover | small pod in rack b on every build; the large pod reports rack c with base/off and rack b with on |
| base-key | equal to base in every scenario |
| ConfigMap toggle | PodGroup and pod conditions unchanged across the toggle, no extra PodGroup updates; one "Search options of the allocate action changed" record per change at `-v=3` |

One thing to check in the leftover scenario, by reading only: from the second cycle on the job should be pinned to rack b on every build, so base/off should switch to rack b's reasons then. Record which cycle the sample is from.

**Unverified risks**
- Real binder, API writes and the real unschedulable-job cache.
- group-topology-affinity with the option on.
- More than 100 nodes per HyperNode, and its interaction with the ranked-and-failed argument.
- Claims in a tier tried all because of declared minResources (only the scorer-error trigger was tested).
- Nominations produced by real preemption.
- Soft topology, PVC, scheduling gates.
- Race detector and benchmarks were not run.

**Run record and cleanup**
- **Worktrees.** Two detached worktrees of my own at `fa79214a6` and `89344c351`, under `<workspace>/.vc015-regress-p3b-scratch/`, created from the main `volcano` repository. I read and ran nothing in `/tmp/vc015-gates` or `volcano-015`.
- **Probe.** Four `_test.go` files injected with `-overlay`.
- **Limits.** Every `go test` ran with `nice -n 10`, `-p 8`, `GOMAXPROCS=8` and a `-timeout` (120 s for probes, 180 s for mutants, 300–600 s for the unmodified suite and coverage). No run hit a timeout.
- **Temp files.** `GOTMPDIR` and `TMPDIR` pointed into the scratch directory; nothing was written to `/tmp`.
- **Read from the task folder.** Only the two draft commit messages and directory listings.
- **Log counting.** Error-level log records appear three times in my captures because of how klog writes redirected output; I counted each once.
- **Cleanup.** Both worktrees removed with `git worktree remove`, no prune; scratch directory deleted. No file in a repository or in the task folder was changed.
<!-- Round 3 of the subagent p3b-regression-review, on fa79214a6 (before) vs 8827049b4 (after). Saved verbatim by the coordinator. -->

# P3b regression recheck, round 3 — `fa79214a6` (BEFORE) vs `8827049b4` (AFTER)

Nothing moved since `89344c351` except c2's scoring-call count and the formatted score in one V(4) log record. With the option off, AFTER is byte-identical to BEFORE. There is no must-fix; one sentence in the guide and commit message is too strong (finding 1).

**Read this first:** my scratch was deleted after round 2, so I rebuilt the probe. Scenarios h3, h4, h7, c4, m2, m4, u, v and the round-2 additions follow the recorded recipes; the others are rebuilt to the same intent with new numbers. Counts and hashes are therefore not comparable with round 2. To answer "what moved", I ran the same rebuilt probe on `89344c351` and on `8827049b4` and diffed the outputs.

## (a) Option off: BEFORE vs AFTER (test)

| Comparison | Result |
|---|---|
| Traces | 61 scenarios (the 41 earlier names + 20 added), 261 variants, 32,705 lines, 20,927 callback events: byte-identical on `fa79214a6`, `89344c351` and `8827049b4` (SHA-256 `78fb40ce…95e46`) |
| Stability | 3 in-process repeats per variant, no variation |
| Logs at `-v=5` | 36,060 records per tree; 32,119 in the same order, 3,941 (written by parallel workers or while walking a map) equal as per-file multisets |
| Only log difference | the options record carries `hyperNodeRankVerify=false` (183 records) |
| "Allocate subJob to hyperNode success" | 832 records on both trees |
| Claim fixture, option off | 6 rows identical on BEFORE and AFTER |
| Probe sensitivity | the on-trace differs from the off-trace in 122 of 122 scenario × gate pairs |

## (b) On vs off: what moved since round 2 (test)

Same probe on `89344c351` and `8827049b4`, tie-break on, both cache-gate values: 244 runs, 234 identical in placements, HyperNodes, messages, cache calls, callback trace and log records.

| Runs that differ | Difference |
|---|---|
| c2, option on (2 runs) | HyperNode-order calls 8 → 6 in the rebuilt c2 (7 → 6 in round 2's), now one per job-level candidate; the two V(4) "Ranked hyperNodes for subJob" records for those single candidates are gone |
| -Inf and NaN scores, option on (8 runs) | the V(4) "Not ranking…" record prints `score="-Inf"` / `score="NaN"` instead of a JSON error |

- **Nothing else moved.** The 32-name report (58 comparable scenarios) and the claim-fixture report are identical on the two commits.
- **Unscored success record.** The ranked "Allocate subJob to hyperNode success" record has no `score` key for an unscored candidate (scenario a).
- **In-repo suite of AFTER.** Passes (allocate 36.9 s, framework 0.05 s), including the new nomination, tied-racks and cache rows.

On AFTER, 38 of 61 scenarios are identical on and off with both gate values. Over 32 job names, placements differ only in j, u, j3, j4, j5 and sgz. Every difference is in the list under (d).

## (c) Guide notes and commit message against observations

| Guide note | Observed | Verdict |
|---|---|---|
| Best-scored HyperNode; lower ones not tried; allocation kept; higher ones that fail are tried and released | a: task attempts 8 → 2, no deallocate; b: 2 deallocates; claim binds in a ranked tier | holds |
| Jobs with SubGroups tried in every job candidate | e, f, m4 | holds |
| Tie order even with the argument, uneven without | job without SubGroups, 400 runs: off 257/45/47/51, on 105/96/105/94; with the option on all 24 trial orders occur, 74–121 of 2,400, χ² = 29.1 (23 df) | holds |
| Scored before placing, also where nothing fits; SubGroup candidates together, jobs one at a time | c: 0 → 4 calls; s: 0 → 2 with no trial; e: 6 calls for 7 candidates | holds |
| network-topology-aware preference can be lost or gained | u: other rack for 14/32 names, none when the fuller rack is absent; sgz: zone-1 instead of zone-0 for 32/32 | holds |
| Tiers tried all: scorer failure, -Inf, NaN, untried smaller HyperNode; allocated again, same reasons | v, x3c, x3e and seven scorer scenarios: identical to off | holds; see finding 2 for claims |
| No fit: same reasons; SubGroup exception | c, c2, c3, c4, i, s, x3d and four toggled jobs identical; c5, c6 are the exception | first half holds; exception too strong (finding 1) |
| No fit takes longer, the more pods | extra calls counted; the scorer walks the subJob's tasks (`network_topology_aware.go:415`, `:809`, reading) | holds; time not measured |
| Placed job without SubGroups: event and leftover pods | h5, j3, x3b; h4, h4z, h6, h7 | holds; see finding 3 |
| Waiting job: held nodes; leftover counted unschedulable | m2, m3, m4; w: condition `0/3` → `1/3` | holds |
| Nomination: first HyperNode tried; others dropped as before; nominated placement stays | j: nominated nodes kept; j6 identical; j5: rack-0 on, rack-1 off, 32/32; j3: on unplaced 11/32; j4: off unplaced 22/32 | holds |
| Cache note | h3, h4z, h5, q; SubGroup level u, u2, sgz: `Forget` instead of `Record` | holds |
| Arguments return to default when removed or unreadable | 9-session toggle: `"yes"`, `1`, wrong-case key → off | holds |

Feat commit message: every statement I could test holds, with two exceptions. "The message of the job no longer names a task of that subJob" is finding 1. The benchmark table was not checked, because benchmarks were not run, by instruction.

**Findings**

1. **Should-fix (wording, guide and commit message): the SubGroup no-fit exception.**
   - c6: a SubGroup is ready with two small pods, its large pod fits no rack, and the other SubGroup fits nowhere.
   - With the option on, the large pod reports the rack the SubGroup was kept in (rack-0; off reports rack-1), as the note says.
   - But the PodGroup message still names that pod: `Node: job-task-0: In hyperNode zone-0-rack-0: …`.
   - "No longer names such a pod" is true only for pods the kept trial placed (c5).
2. **Note: a pod with a ResourceClaim in a tier that is tried all does not get the same outcome as off.**
   - Fixture: one pod, hard tier 2, `minResources` above a rack, two zones.
   - Best zone first by name: on leaves the pod unbound in the session (`claim allocation not found for node` at the replay); off binds it in the other zone, because its trial in the best zone fails at its own inner replay.
   - Best zone last: on binds, off does not.
   - This is the old replay weakness on both sides and is the same on `89344c351`. Only one session was measured.
3. **Note: placed job with SubGroups.** Its event can also lose the reasons of a SubGroup-level HyperNode that is no longer tried (u, u2). The guide sentence is correct as scoped; this case is just not mentioned.

## (d) Intended differences, final list

| # | Difference with the option on | Smallest scenario | Evidence |
|---|---|---|---|
| 1 | Fewer trials; winner allocated once, not replayed | a | test |
| 2 | Scoring before trying, also when nothing fits | c, s | test |
| 3 | Even choice among ties for a job without SubGroups | four equal racks | test |
| 4 | network-topology-aware preference lost (other rack) or gained (other zone) | u, sgz | test |
| 5 | Nomination honoured in the best-scored HyperNode; nominated placement stays | j, j5 (j3, j4 for the pending case) | test |
| 6 | Placed job: event without reasons of a HyperNode not chosen | h5, x3b | test |
| 7 | Leftover pods report the chosen HyperNode | h4, h6, h7 | test |
| 8 | Waiting job reports held nodes; leftover counted unschedulable | m2, m4, w | test |
| 9 | SubGroup no-fit: leftover pod of a kept SubGroup reports its rack; PodGroup message may name another pod | c6, c5 | test |
| 10 | Cache: `Forget` when reachable candidates were untried | q, u | test |
| 11 | Claim binds in a ranked tier | in-repo claim fixture | test |
| 12 | New V(4) and error log records; no `score` key for an unscored candidate | a, v | test |

Tiers that are tried all (v, x3c, x3e, scorer error, -Inf, NaN) give the option-off result, so they are not differences. Over 58 comparable scenarios (gate on), task attempts go 591 → 456, allocate events 876 → 379 and HyperNode-order calls 198 → 350.

**Unverified risks**
- Real binder, API writes and the real unschedulable-job cache.
- group-topology-affinity with the option on, beyond the one in-repo row.
- More than 100 nodes per HyperNode (node sampling), including its effect on "ranked and failed ⇒ fits nothing inside" and on the unscored single candidate.
- A transient failure inside a ranked tier; the three injected-error scenarios are not comparable on and off.
- Claims in a tier tried all across several sessions, and with a real driver.
- Nominations produced by real preemption; nominations of jobs with SubGroups (reading only: `allocate.go:722` runs before either search).
- Soft topology, PVC, scheduling gates, sharding.
- Timing: benchmarks and the race detector were not run.
- Mutants were not re-run this round.

## (e) Run record and cleanup

- **Worktrees.** Three detached worktrees of my own (`fa79214a6`, `89344c351`, `8827049b4`) under `<workspace>/.vc015-regress-p3b-scratch/`, each clean before removal, removed with `git worktree remove` (no prune). The scratch directory is deleted.
- **Not touched.** Nothing read or run in `/tmp/vc015-gates` or `volcano-015`; no file changed in a repository or the task folder. From the task folder I read only my saved report.
- **Limits.** Every `go test` ran with `nice -n 10`, `-p 8`, `GOMAXPROCS=8` and a `-timeout` (120–600 s); none hit it.
- **`/tmp`.** I wrote nothing there; `GOTMPDIR` and `TMPDIR` pointed into the scratch. The CLI itself saved one oversized command output under `/tmp/…copilot-tool-output…`; I left it.
