<!-- 子代理 p7-implementer 的报告，逐字保存；针对 f26ba02e9 之上的 P7a 170b5e2e1 / P7b ca0e75496 / P8 55dd8f42c（rebase 之前）。 -->
# Report: P7a, P7b, P8 (task 015)

All three branches are finished and gated. One brief item is not delivered: the placement annotation can still name the virtual cluster root, because the baseline already writes it there.

The branches are local in `<workspace>/volcano-015-p7`, with P8 checked out and `git status --short` empty. Nothing was pushed. No Kind, e2e or full benchmark matrix was run.

## Commits

| Branch (`feat/015-topology-filter-rank-verify-impl-…`) | Commit | Subject |
|---|---|---|
| `p7a-node-view` | `2ad511541` | refactor(allocate): read the nodes of HyperNodes through a node view |
| | `170b5e2e1` | feat(network-topology-aware): score a HyperNode by the nodes it is given |
| `p7b-usable-region` | `51ca0ddb7` | feat(api,framework): let plugins narrow the nodes a job can use |
| | `05529ad29` | feat(allocate): place a job on the nodes of a HyperNode it can use |
| | `fd0042aa5` | feat(group-topology-affinity): add the usable region of required anti-affinity |
| | `eb80bcd7b` | test(allocate): place jobs with required anti-affinity across free domains |
| | `129001e8d` | feat(allocate): record a job where its tasks are in a HyperNode it uses in part |
| | `ca0e75496` | docs: describe the usable region of required PodGroup anti-affinity |
| `p8-queue-node-filter` | `19714a0af` | feat(allocate): add an option to compare HyperNodes by the nodes the queue can use |
| | `55dd8f42c` | docs: describe hyperNodeQueueNodeFilterEnable |

Every commit builds, vets and passes the tests of the packages it touches.

## What changes for a user

**P7a:** nothing. Callback counts are identical to `f26ba02e9`.

**P7b, argument off (default):** nothing. No job filter is registered, the view returns the session's slices, and summaries are unchanged.

**P7b, `antiaffinity.usable-region.enable: true`:**
- **The defect is fixed.** The eight HB scenarios place 0 of 4 pods without the argument and 4 of 4 with it, with no pod in the occupied zone.
- **Other jobs end the same.** The four control scenarios end the same either way, and jobs that fit one free domain get the same nodes (`TestAllocateUsableRegionKeepsPlacements`).
- **Summary text changes.** `(1 podGroupAntiAffinity)` becomes `(1 excluded by podGroupAntiAffinity)` for a HyperNode with no usable node, and `(1 partly excluded by podGroupAntiAffinity)` for an available one. I did not re-capture the HB "on" message after adding "partly excluded"; the two formats are asserted with a test plugin's reason.
- **Unschedulable job cache.** A job that the filter keeps off nodes is marked uncacheable, so it is searched every session.
- **Nomination is stricter in 8 enumerated cases.** These are nominated `cab-b` and `sn-b` under `root`, for a SubJob without hard topology with network-topology-aware on. Such a nomination is searched as without it.
- **Placement record.** A job placed in a partly usable HyperNode is recorded at the lowest common ancestor of its tasks.
- **Unchanged.** Gang preemption and reclaim still go by HyperNode name. On an irregular topology the plugin logs an error and filters by name for that session.
- **Turning it off later.** For a job placed across zones, one missing pod is placed again; pods missing in two zones are not.

**P8, `hyperNodeQueueNodeFilterEnable: true`:**
- The total resource check, fit bound and scores count only the nodes the queue can use.
- A HyperNode the queue cannot use is no longer tried: 0 task attempts instead of 1.
- The message becomes `tier-1 0/1 (1 excluded by queueNodeFilter)` instead of `0/0 nodes are unavailable`.
- Placement can change for queues with a node filter.
- Nominated nodes must be nodes the queue can use.
- The queue filter is now asked for every candidate HyperNode of a job (still once per queue and HyperNode per session), not only for the ones tried.

## Decisions for you

- **Summary texts need user approval:** `<n> excluded by <reason>` and `<n> partly excluded by <reason>`, with reasons `podGroupAntiAffinity` and `queueNodeFilter`.
- **Fail-open on a bad filter answer:** a filter that returns anything other than its input with nodes left out is logged as an error and ignored, as the brief says. Please have the reviewer confirm.
- **Annotation and the virtual root:** fixing it means changing reconcile for argument-off cases, which needs approval. A baseline probe shows `<cluster-top-hypernode>` is already written for a SubGroup job spanning top-level zones.

## Design choices

- **View on the Action, not a parameter.** It is created when a job is popped and lazily by `nodeViewFor(jobID)`. I rejected an extra parameter because it would change four signatures that tests call and widen the P6 rebase.
- **No new conf field.** `JobNodeFilterFn` is gated by the plugin's `EnabledHyperNodeGradient`.
- **A node is judged as its finest HyperNode is judged by name.** A missing ancestor or an unreadable term excludes the node.
- **No uncacheable mark for the queue filter**, matching today, where such a trial records nothing.

## Deviations from the brief

- **Nomination leaf set reads `rankNodes`, not `verifyNodes`.** `verifyNodes` would add a queue-filter call and stricter nominations with every switch off. P8's option brings the queue filter in.
- **The network-topology-aware change is in P7a**, not P8, because P7b needs scores over usable nodes.
- **P7b commit order.** The plugin commit follows the allocate commit, so the argument never exists unhonoured. Nomination and summary are folded into the allocate commit, and tests come before the placement-record commit.
- **Removal criterion.** Without P8, a candidate where queue and job filters together leave nothing is still tried in vain.
- **Scratch location.** I used a directory in the workspace instead of `/tmp` (my harness forbids it) and removed it. Evidence is in the session folder under `files/015-p7-p8-evidence/`.
- **Shared cache.** I ran `go clean -testcache` once by mistake; it only drops cached test results on the host.

## Gates (final tips)

| Gate | P7a `170b5e2e1` | P7b `ca0e75496` | P8 `55dd8f42c` |
|---|---|---|---|
| `gofmt -l pkg/ cmd/` | empty | empty | empty |
| `go build ./pkg/... ./cmd/...` | ok | ok | ok |
| `go vet` (allocate, framework, both plugins) | ok | ok | ok |
| `go test -count=1 ./pkg/scheduler/...` | 58 ok | 58 ok | 58 ok |
| race + shuffle (4 packages) | ok | ok | ok |
| `make lint` | verified | verified | verified |
| forced-on failing tests / sub-tests | 16 / 74 | 17 / 77 | 18 / 81 |

- **`go build ./...`** fails on all three tips only for `example/custom-plugin` ("function main is undeclared"), which my changes do not touch.
- **Forced-on, P7a:** the same list as the baseline. It includes `TestAllocateFitBoundLeavesToTrial`, which is missing from your recorded log; I checked it fails at `f26ba02e9` too.
- **Forced-on, P7b additions:** all three assert the try-all search.
  - Two new anti-affinity rows in `TestAllocateRankVerifyMatchesTryingAllHyperNodes` ("16 is not less than 16").
  - `TestAllocateWithJobNodeFilter/the_score_of_a_rack…/rule=true` (4 attempts expected, 2 actual).
- **Forced-on, P8 additions** (run with `queueNodeFilter: true` added to the forced fields):
  - Three `TestAllocateQueueNodeFilterInRanking` arms: the off arms see the option on, and one on arm expects 4 attempts and gets 2.
  - `TestParseArgs/nor_does_the_last_one`.
- **Usable region defaulted to on** (build overlay, whole scheduler suite): 57 packages ok. Only four `TestNew` rows fail, and they assert the default.

## Benchmarks

Racks=64 rows, 3 rounds of `-benchtime=3x`, on a noisy host (load 14–24).

| Comparison | sec/op geomean | Per-row significance | Callback counts and allocs |
|---|---|---|---|
| P7a vs `f26ba02e9` | −2.55% | none | identical |
| P7b vs P7a | +1.64% | none | identical |
| P8 vs `f26ba02e9` | −2.98% | none | identical |

New row `success/anti-affinity/racks=64/nodes=1024/jobs=20/tasks=8`:

| usable-region | sec/op (3 runs) | predicates/op |
|---|---|---|
| false | 2.16, 2.29, 2.25 | 122,248 |
| true | 2.10, 2.12, 2.28 | 122,248 |

## Changed test expectations

Existing expectations that changed:
- **`TestParseArgs` "every search option is read":** the row gained the new key, so the expected options went from three `true` fields to four.
- **`TestNominationFastPathMatchesPluginGradients`:** subtest names gained `/usableRegion=%t`. The off arm is unchanged; the on arm expects the 8 stricter cases above.

Additions to existing tests:
- **`TestParseArgs`:** new row "nor does the last one".
- **`TestAllocateNodeGroupCandidates`:** three rows with the option, expecting the same as off (visits 90 / 3 / 0, allocated 3 / 3 / 0).
- **`TestNew`:** three rows for the argument.
- **`TestHyperNodeOrderFn`:** one row with nodes left out (s0 36.1, s1 83.3, s2 66.7, s3–s6 0, top 36.1).
- **`searchBenchTestCases()`:** two anti-affinity cases, which every test iterating them now runs.

New test files: `node_view_test.go`, `job_node_filter_test.go`, `queue_node_filter_test.go`, and `usable_region_test.go` in both the allocate and plugin packages. `TestJobNodeFilterFn` was added to the framework tests. 28 manual mutations were all killed (24 in P7b, 4 in P8).

## Not done or uncertain

- A job that selects no HyperNode and whose nodes a third-party job filter removes entirely reports `0/0 nodes are unavailable`, with no reason.
- The network-topology-aware partial sum counts `Used + Pipelined`; there is no test with pipelined tasks.
- Irregular trees are handled by the fallback, not analysed node by node.
- Gang preemption and reclaim do not make room for cross-domain placements.
- After the P6 rebase, P6's ranking function must read `alloc.nodeViewFor(job.UID).rankNodes(...)` instead of `ssn.RealNodesList`.

## Rebase onto 0edb15aad

The three branches are rebased onto the P6 tip `0edb15aad` (tag `review/015-p6`), which sits on the final P4 tip `6cbb5f4c3`. The commit split is the same, ten commits. All gates pass on each rebased tip. No review fix is applied. The tags `review/015-p7a`, `review/015-p7b` and `review/015-p8` still point at the old tips. Evidence is in `evidence/p7-p8/rebase/`.

### New hashes

| Branch | Old (on `f26ba02e9`) | New (on `0edb15aad`) | Subject |
|---|---|---|---|
| `p7a-node-view` | `2ad511541` | `0a88f7935` | refactor(allocate): read the nodes of HyperNodes through a node view |
| | `170b5e2e1` | `b636d0699` | feat(network-topology-aware): score a HyperNode by the nodes it is given |
| `p7b-usable-region` | `51ca0ddb7` | `6632da770` | feat(api,framework): let plugins narrow the nodes a job can use |
| | `05529ad29` | `872a1a593` | feat(allocate): place a job on the nodes of a HyperNode it can use |
| | `fd0042aa5` | `27eebaae4` | feat(group-topology-affinity): add the usable region of required anti-affinity |
| | `eb80bcd7b` | `93203d74e` | test(allocate): place jobs with required anti-affinity across free domains |
| | `129001e8d` | `04515f708` | feat(allocate): record a job where its tasks are in a HyperNode it uses in part |
| | `ca0e75496` | `f4a8f57d2` | docs: describe the usable region of required PodGroup anti-affinity |
| `p8-queue-node-filter` | `19714a0af` | `e5cba147e` | feat(allocate): add an option to compare HyperNodes by the nodes the queue can use |
| | `55dd8f42c` | `890e098e9` | docs: describe hyperNodeQueueNodeFilterEnable |

Branch tips: P7a `b636d0699`, P7b `f4a8f57d2`, P8 `890e098e9`. P8 is checked out in `volcano-015-p7` and `git status --short` is empty.

### Conflicts

| Commit | File | Conflict | Resolution |
|---|---|---|---|
| P7a `0a88f7935` | `allocate.go` | The `Action` field `leftOutTasks` became `leftOut` next to my new `view` field, and the `defer` in `Execute` that clears both. | Kept P4's `leftOut leftOutTasks` and its reset to `leftOutTasks{}`, and added `view`. |
| P7b `93203d74e` | `hypernode_search_benchmark_test.go` | P6 added a `success/subgroup-jobs` row at the place where I add the two `success/anti-affinity` rows. | Kept both, P6's row first. |
| P8 `e5cba147e` | `conf/constants.go` | Both phases add a key after `EnableHyperNodeFitBoundKey`. | Kept both, P6's first. |
| | `allocate.go` | `searchOptions` and `parseArguments`: both phases add an option. | Both fields. `queueNodeFilter` is read after P6's block that switches `subGroupJobRank` off without `rankVerify`. The log line of changed options names both. |
| | `allocate_test.go` | `TestParseArgs`: the row "every search option is read" and the rows after "nor does another one". | The row sets all five keys and expects all five options. My row comes before P6's four rows and is renamed from "nor does the last one" to "nor does a third one". |
| P8 `890e098e9` | `how_to_configure_scheduler.md` | The table of arguments. | Six rows, re-padded to one width. |

Everything else applied without conflict. That includes `fit_bound.go`, where P4 rewrote `ruledOutByResources` around the one line I change, and `rank_verify.go`.

### Adaptation to P6

- **Code.** `rankHyperNodesForSubGroupJob` read `ssn.RealNodesList` directly. It now reads `alloc.nodeViewFor(job.UID).rankNodes(...)`, in the P7a refactor commit. It is the only place P6 added that reads the nodes of a HyperNode or scores HyperNodes. The rest of P6's path (`verifyRankedForJob`, `tryJobInHyperNode`, `adoptJobWinner`) already went through the view, so a ranked job with SubGroups placed in a partly usable HyperNode is recorded where its tasks are.
- **Test, P7b.** `TestAllocateUsableRegionRanksZonesOfSubGroupJob`, two rows, in the test commit. A job with two SubGroups must fit one zone and stay out of the racks of its application; `hyperNodeRankVerifyEnable` and `subGroupJobRankVerifyEnable` are on. Zone 0 is fuller as a whole (16/24 against 20/32 with a SubGroup in it) and emptier where the job can use it (8/16). The job is placed in zone 1 when it is kept out of the rack, and in zone 0 when the other PodGroup is not of its application.
- **Test, P8.** `TestAllocateQueueNodeFilterRanksZonesOfSubGroupJob`, the same shape with a node group the queue cannot use. The job is placed in zone 0 without `hyperNodeQueueNodeFilterEnable` and in zone 1 with it.
- **Both tests fail without the adaptation.** With `rankHyperNodesForSubGroupJob` reading all nodes, the row with the anti-affinity term and the arm with the option on get `zone-0` where `zone-1` is expected (`subgroup-job-rank-mutation.txt`).
- **Messages.** The P7b test commit gained one bullet for the new test. The P8 feature commit says that the scores include those that rank a job with SubGroups. The other eight messages are unchanged.
- **Docs.** The note on `hyperNodeQueueNodeFilterEnable` gained one sentence: the scores include those by which `subGroupJobRankVerifyEnable` orders the HyperNodes of a job with SubGroups. The design document and the anti-affinity user guide are unchanged.

### Gates

| Gate | P7a `b636d0699` | P7b `f4a8f57d2` | P8 `890e098e9` |
|---|---|---|---|
| Per commit: build, vet, tests of touched packages | 2 of 2 ok | 6 of 6 ok | 2 of 2 ok |
| `gofmt -l pkg/ cmd/` | empty | empty | empty |
| `go build ./pkg/... ./cmd/...` | ok | ok | ok |
| `go vet` (allocate, framework, group-topology-affinity, network-topology-aware) | ok | ok | ok |
| `go test -count=1 ./pkg/scheduler/...` | 58 ok, 0 FAIL | 58 ok, 0 FAIL | 58 ok, 0 FAIL |
| `go test -race -shuffle=on -count=1` (allocate, framework, gang, group-topology-affinity, network-topology-aware) | ok (allocate 50.0s) | ok (allocate 50.0s) | ok (allocate 51.4s) |
| `GOTOOLCHAIN=go1.26.11 make lint` | verified | verified | verified |
| Forced on: failing tests / subtests | 20 / 108 | 21 / 111 | 23 / 116 |

- **`go build ./...`** exits 1 on all three tips, only at `example/custom-plugin`, as on the base.
- **Forced on** means `deterministicTieBreak, rankVerify, fitBound, subGroupJobRank`, plus `queueNodeFilter` for P8. In every run 57 packages are ok and only `actions/allocate` fails (`forced-on.txt`).
  - P7a: the list is identical to the one of the P6 tip with the same fields (`evidence/p6/forced-on-4.log`).
  - P7b adds the same three subtests as before the rebase: two anti-affinity rows of `TestAllocateRankVerifyMatchesTryingAllHyperNodes` and `TestAllocateWithJobNodeFilter/the_score_of_a_rack…/rule=true`. They assert the search that tries all.
  - P8 adds the same four as before (three arms of `TestAllocateQueueNodeFilterInRanking`, the renamed `TestParseArgs/nor_does_a_third_one`) and the arm `queueNodeFilter=false` of the new test, which sees the option on.
- **Usable region defaulting to on** (build overlay, whole scheduler suite, P8 tip): 57 packages ok; only four `TestNew` rows fail, which assert the default. Same as before the rebase.

### Off path against `0edb15aad`

Callback counts of `BenchmarkAllocateWithHyperNodeSearch`, one execution per row (`off-equivalence.txt`). Times were not compared.

| Binaries | Rows | Result |
|---|---|---|
| P7a and base, no argument set | all 14 | 12 identical; 2 differ |
| P7a and base, `deterministicTieBreak` forced | 9 (32, 64, 128 racks) | identical |
| P7a and base, all four options forced | 10 (8, 32, 64, 128 racks) | 9 identical; the 8-rack row differs in predicates only |
| P8 tip and base, `deterministicTieBreak` forced | 9 | identical |
| P8 tip and base, all four options forced | 9 | identical |

The rows that differ are not deterministic on the base itself. I ran each binary five times.
- `success/rack-jobs/racks=8` has 128 nodes per rack, so nodes are sampled at random; only its predicate count varies. The base gave five different counts (133,255 to 133,662), P7a five within that range.
- `success/subgroup-jobs/racks=128`, P6's new row, depends on which zone the random tie-break gives the earlier jobs. The base gave four different counts of task attempts (23,040 to 23,232), P7a four (23,088 to 23,376). Two P7a runs are above the highest base run, so these runs alone do not show equality. With `deterministicTieBreak` forced the row is identical on both: 23,280.

### Notes

- **One flake, not mine.** `TestAllocateRankVerifyWithResourceClaim/a_job_with_a_SubGroup/the_best_rack_is_zone-0-rack-0` failed once in a whole-package run at load 19 and passed in three reruns of the test, three reruns of the package and all gate runs. `uthelper.CheckBind` waits 300 ms for the bind; the P6 report notes the same flake.
- **Review fixes are not applied**, as instructed.
- **Not re-run after the rebase:** benchmark timings, Kind, e2e.

## Review fixes

All of section A is implemented, every test of section C that the dispositions name is added, and the docs of sections B and D are written. Each fix is in the commit of the stack it belongs to. With both arguments off the callback counts are identical to the P6 tip `0edb15aad`. Three things are done differently from the dispositions and are listed under "Done differently". Evidence is in `evidence/p7-p8/review-fixes/` and the mutation lists are in `evidence/p7-p8/`.

### New hashes

| Branch | After the rebase | Now | Subject |
|---|---|---|---|
| `p7a-node-view` | `0a88f7935` | `6e7eea7fc` | refactor(allocate): read the nodes of HyperNodes through a node view |
| | `b636d0699` | `9346a8e63` | feat(network-topology-aware): score a HyperNode by the nodes it is given |
| `p7b-usable-region` | `6632da770` | `f84fb0691` | feat(api,framework): let plugins narrow the nodes a job can use |
| | `872a1a593` | `c61870b09` | feat(allocate): place a job on the nodes of a HyperNode it can use |
| | `27eebaae4` | `c67c319ff` | feat(group-topology-affinity): add the usable region of required anti-affinity |
| | `93203d74e` | `b68de6227` | test(allocate): place jobs with required anti-affinity across free domains |
| | `04515f708` | `b4b67f293` | feat(allocate): record a job where its tasks are in a HyperNode it uses in part |
| | `f4a8f57d2` | `5f04cf72e` | docs: describe the usable region of required PodGroup anti-affinity |
| `p8-queue-node-filter` | `e5cba147e` | `40bea3316` | feat(allocate): add an option to compare HyperNodes by the nodes the queue can use |
| | `890e098e9` | `43d226ca8` | docs: describe hyperNodeQueueNodeFilterEnable |

Branch tips: P7a `9346a8e63`, P7b `5f04cf72e`, P8 `43d226ca8`. P8 is checked out in `volcano-015-p7` and `git status --short` is empty. The `review/015-*` tags are untouched.

### Section A

| # | What changed | Commit | Test that pins it |
|---|---|---|---|
| A1 | `Session.JobNodeFilterFn` no longer drops an answer that is not the input with nodes left out. It keeps the nodes that were given and returned (by name, in the order given), never adds a node, and logs the breach as an error. | `f84fb0691` | `TestJobNodeFilterFn`: a provider that changes the order, returns a node twice, returns a node it was not given, returns more nodes than given, or returns copies; each asserts the kept nodes and the error log |
| A2 | The view asks the providers once in the search for a job, about all nodes of the session, and narrows every HyperNode by that answer. I chose the first variant of the disposition (the view asks once); the plugin is unchanged for this. | `c61870b09` | `TestNodeViewJobNodeFilters` (each provider asked once for five HyperNodes); `TestAllocateWithJobNodeFilter` asserts one call per search in every row; benchmark rows in `b68de6227` |
| A3 | `noteLeftOutByMinResource` also notes with `hyperNodeQueueNodeFilterEnable`. | `40bea3316` | `TestAllocateQueueNodeFilterUnschedulableJobCache`: RR's reproduction with a real `JobCache` and the three argument sets of CR 5; the job is woken and placed in all three |
| A4 | A nomination that places fewer tasks than it holds is given up when the view narrowed a HyperNode for the job: its statement is discarded, the nomination dropped, the SubJob searched normally. Without a narrowed HyperNode nothing changes. | `c61870b09` (a plugin keeps the job off nodes), `40bea3316` (the queue filter with the option) | `TestAllocateNominationWithJobNodeFilter/a_nomination_that_places_one_of_the_tasks_is_given_up…`; `TestAllocateQueueNodeFilterNomination`: RR's scenario places 2 of 2 with and without the option, and the row "a nominated node the queue cannot use is not used" |
| A5 | The irregular-topology fallback is logged when it first appears, and again only after the topology was regular or the argument off in between. | `c67c319ff` | `TestUsableRegionIrregularTopologyLog` (nine sessions in sequence) |
| A6 | A nominated node that is in the HyperNode of a trial, or in the nominated HyperNode, and is not used is logged at V(3) with the pod, the node and the reason. | `c61870b09` | `TestAllocateNominationWithJobNodeFilter` (reasons `nodeRule` and `queueNodeFilter`); `TestAllocateQueueNodeFilterNomination` |
| A7 | Nothing outside the allocate tests called `FilterGradientsByMinResource`; only a comment in network-topology-aware and the design document name it. It now takes the function that returns the nodes of a HyperNode and is what the view calls. `hyperNodeSatisfiesMinResource` and the internal copy are removed. | `6e7eea7fc` | `TestFilterGradientsByMinResourceTierStats`, now through the view: the original case with its assertions, plus idle only, releasing only, a HyperNode without nodes, a placed unit, no minimum |

### Sections B and D

- **Design document and anti-affinity guide** (`5f04cf72e`): D1–D6 and D9, B1–B5. "Nothing changes for jobs without a required term" is replaced by what holds: a job looked at on its own gets the same nodes, and later jobs of the same session can find the nodes taken.
- **Configuration guide** (`43d226ca8`): D7 with B4, B6, B7, the cache after A3, the nomination and its log.
- **D8:** the sentence stays. `TestAllocateQueueNodeFilterPlacementRecord` shows a case: a job placed in a zone whose pods share a rack is recorded in the zone without the option and in the rack with it.
- **Commit messages:** `6e7eea7fc` (A7), `f84fb0691` (A1), `c61870b09` (A2, A4, A6), `c67c319ff` (A5, D1), `b68de6227` (new tests, benchmark numbers, D3), `5f04cf72e`, `40bea3316` (A3, A4, B7), `43d226ca8`.

### Section C

Tests added, besides those in the table above:

| Phase | Test | Covers |
|---|---|---|
| P7a | `TestHyperNodeOrderFn` row with a running and a pipelined task on the nodes given | a14, a15, a16 |
| P7b | `TestAllocateWithJobNodeFilter` rows with a queue filter on the same rack; every rack excluded | b11, b12, b28 |
| P7b | `TestAllocateJobNodeFilterReasons` (two plugins, four groups in one tier) | b30 |
| P7b | `TestAllocateSubJobWithJobNodeFilter` | b20 |
| P7b | `TestAllocateJobNodeFilterWithoutGradients` | the summary of b15 |
| P7b | `TestUpdateDecisionToJobWithPlacement` | b24 |
| P7b | `TestUsableRegionFilterRegistration` | g9 |
| P7b | `TestAllocateUsableRegionJobOrder`, `…ElasticLeftovers`, `…WithoutUsableNodes`, `…SummaryWithOtherPlugins` | design §11.1, S1, S2, S5 |
| P8 | `TestAllocateQueueNodeFilterInRanking` rows for the total-resource check, the fit bound and the ranked search | c14, c13, c17 |
| P8 | `TestAllocateQueueNodeFilterRanksRacksOfSubGroups` | c16 |
| P8 | `TestAllocateQueueNodeFilterWithJobNodeFilter` | c5, c6 |
| P8 | `TestAllocateQueueNodeFilterCallCounts` | once per queue and HyperNode, three jobs |

Mutation lists, run with `tools/mutation-check.py` on the three tips:

| List | Mutants | Killed | Equivalent | Uncovered |
|---|---|---|---|---|
| `mutations-p7a.json` | 15 | 13 | 1 (a4) | 1 (a12) |
| `mutations-p7b.json` | 38 | 35 | 2 (b21, g5) | 1 (b15) |
| `mutations-p8.json` | 24 | 22 | 2 (c7, c21) | 0 |

- Every non-equivalent survivor of CR's tables is killed, except b15.
- **b15 is listed as uncovered.** The count it removes is read only in a session whose HyperNodes are not listed by tier. The summary CR asked for is pinned by `TestAllocateJobNodeFilterWithoutGradients`, which does not read that count.
- **a12 is listed as uncovered:** it shows only when the session evicted a task of the HyperNode.
- **g5 is marked equivalent on CR's word**, not mine: the test topology agrees, but I did not verify it for every tree.
- The lists are mine. CR's own lists were not kept, so the names follow CR's where I could identify the mutant.

### Done differently

- **`Session.JobNodeFilterFn` returns the nodes left out with their reasons**, by node name, instead of a list of reasons. A2 needs to know, for one answer about all nodes, which provider left out which node.
- **The reasons of one HyperNode are joined in alphabetical order.** They were in plugin order, with the queue first. With both filters the text is now `podGroupAntiAffinity and queueNodeFilter`. This is a text change that needs the same sign-off as the other summary texts.
- **A6 also logs with both arguments off**, when the queue filter leaves out a nominated node of the HyperNode that is tried. It is a V(3) line and changes nothing else.
- **A trial of a job whose queue is not in the session follows the job filters in P7b as well** (`verifyNodes` returned all nodes there). The new view test found it; the allocate action does not search such jobs.

### Gates

| Gate | P7a `9346a8e63` | P7b `5f04cf72e` | P8 `43d226ca8` |
|---|---|---|---|
| Per commit: build, vet, tests of touched packages | 2 of 2 ok | 6 of 6 ok | 2 of 2 ok |
| `gofmt -l pkg/ cmd/` | empty | empty | empty |
| `go build ./pkg/... ./cmd/...` | ok | ok | ok |
| `go vet` (allocate, framework, both plugins) | ok | ok | ok |
| `go test -count=1 ./pkg/scheduler/...` | 58 ok | 58 ok | 58 ok (second run) |
| `go test -race -shuffle=on -count=1` (five packages) | ok | ok | ok |
| `GOTOOLCHAIN=go1.26.11 make lint` | verified | verified | verified |
| Forced on: lines of failing tests and subtests | 128 | 134 | 156 |

- **P8, first run of the scheduler suite:** `TestQueueResourceMetric` and `TestProportion` failed with `listen tcp :8081: bind: address already in use`. Another process on the host held the port. The second run passed (`gates/p8/test-rerun.log`); the first log is kept.
- **`go build ./...`** exits 1 only at `example/custom-plugin`, as on the base.
- **Forced on** (`forced-on.txt`): P7a is identical to the P6 tip. P7b adds six lines and P8 twenty-two; all are tests that assert the search that tries all, or the behaviour with `hyperNodeQueueNodeFilterEnable` off.
- **An earlier gate run failed and is superseded:** `TestNodeViewJobNodeFilters` failed at the P7b commits because of the `verifyNodes` case above. I fixed it, restacked P8 and re-ran the P7b and P8 gates.

### Off path against `0edb15aad`

Callback counts of `BenchmarkAllocateWithHyperNodeSearch`, one execution per row (`off-equivalence.txt`):

| Binaries | Rows | Result |
|---|---|---|
| P7a and base, no argument set | 8 (32 and 64 racks) | identical |
| P7a and base, P8 tip and base, `deterministicTieBreak` forced | 9 (32, 64, 128 racks) | identical |
| P7a and base, P8 tip and base, all four options forced | 9 | identical |

The two rows that are not deterministic on the base itself (see the rebase section) are left out where they are not.

### A2 before and after

`success/anti-affinity`, 1,024 nodes in 64 racks, 20 jobs of 8 tasks, with `deterministicTieBreak`, `hyperNodeRankVerifyEnable` and `hyperNodeFitBoundEnable` forced. Milliseconds per execution, three runs of `-benchtime=5x` (`bench/a2-before-forced.txt`, `bench/a2-after-forced.txt`). "Before" is the rebased P7b tip `f4a8f57d2` with the new benchmark file.

| Selected PodGroups | By name (argument off), after | Usable region, before | Usable region, after |
|---|---|---|---|
| 1 | 59–66 | 61–67 | 63–64 |
| 65 (`peers=64`) | 66–68 | 132–135 | 62–67 |
| 513 (`peers=512`) | 84–92 | 661–688 | 77–92 |

Task attempts are 160 in every cell. Without forced options the trials dominate (about 2.2 s per execution) and the rows do not differ beyond noise. "After" was measured right after A2 was written; the commits changed later only in tests, in docs and in `verifyNodes` for a job without queue, so I did not measure again on the final tip.

### Left to P10

Not written, as the dispositions allow: the seeded random placement test, the reload tests, the pod-reason tests, and the further rows of `TestAllocateAfterPlacementAcrossZones`. Kind, e2e and the full benchmark matrix were not run.

## Rebase onto c9478ca04

The three branches are rebased onto the final P6 tip `c9478ca04` (tag `review/015-p6-final`). The commit split is the same, ten commits, and all gates pass on each tip. One test is added and one commit message is extended; nothing else changed. Evidence is in `evidence/p7-p8/rebase-2/`.

### New hashes

| Branch | After the review fixes | Now | Subject |
|---|---|---|---|
| `p7a-node-view` | `6e7eea7fc` | `4df427abe` | refactor(allocate): read the nodes of HyperNodes through a node view |
| | `9346a8e63` | `a1b7a5ac8` | feat(network-topology-aware): score a HyperNode by the nodes it is given |
| `p7b-usable-region` | `f84fb0691` | `bf81fb2cc` | feat(api,framework): let plugins narrow the nodes a job can use |
| | `c61870b09` | `2f214203d` | feat(allocate): place a job on the nodes of a HyperNode it can use |
| | `c67c319ff` | `b86a87c09` | feat(group-topology-affinity): add the usable region of required anti-affinity |
| | `b68de6227` | `e5b00d367` | test(allocate): place jobs with required anti-affinity across free domains |
| | `b4b67f293` | `a8a4a0984` | feat(allocate): record a job where its tasks are in a HyperNode it uses in part |
| | `5f04cf72e` | `ba434833e` | docs: describe the usable region of required PodGroup anti-affinity |
| `p8-queue-node-filter` | `40bea3316` | `c8aeb789d` | feat(allocate): add an option to compare HyperNodes by the nodes the queue can use |
| | `43d226ca8` | `f1fb72001` | docs: describe hyperNodeQueueNodeFilterEnable |

Branch tips: P7a `a1b7a5ac8`, P7b `ba434833e`, P8 `f1fb72001`. P8 is checked out in `volcano-015-p7` and `git status --short` is empty. The `review/015-*` tags are untouched.

### Conflicts

| Commit | File | Conflict | Resolution |
|---|---|---|---|
| P7b `e5b00d367` | `hypernode_search_benchmark_test.go` | P6 added the workload field `releasingZones`, a test case and a benchmark row at the three places where I add the anti-affinity ones. | Kept both at each place, P6's first. |
| P8 `f1fb72001` | `how_to_configure_scheduler.md` | The table of arguments; P6 rewrote the row of `subGroupJobRankVerifyEnable`. | P6's five rows as they are, plus mine, re-padded to one width. |

P7a and the other commits applied without conflict, including `rank_verify.go` and `TestParseArgs`.

### P6's second trial, the view and the nomination rule

- **The second trial reads the same nodes.** P6's `verifyRankedForJob` tries a candidate again through `tryJobInHyperNode`, which was on the view already. The view belongs to the search of the job, keeps what it worked out per HyperNode, and asks the plugins once, so the second trial sees the nodes of the first. P6 added no reader of node lists.
- **A restored nomination is checked again.** The second trial enters `allocateFromNomination` with the nomination P6 restored. The nominated nodes must again be among the nodes the job can use, and the view still knows that a HyperNode was narrowed, so a nomination that places some of its tasks only is given up again.
- **The combination is reachable, and is now tested.** `TestAllocateNominationTriedAgainWithJobNodeFilter` (in `2f214203d`) has a job with SubGroups that can only wait in one zone, is rejected by the other and is tried again, with a plugin that keeps it off a node:
  - nominations that place every task are used in the second trial as in the first;
  - a nominated node the job is kept off is used in neither trial;
  - a nomination that places one of its two tasks is given up in both trials, and the job waits in other racks.
  
  Every row asserts that the plugin is asked once. The second row fails when the nominated nodes need not be usable, and the third fails without the nomination rule.
- **Not tested separately for `hyperNodeQueueNodeFilterEnable`.** The option reaches the same code by the same two means, which `TestAllocateQueueNodeFilterNomination` covers for a first trial.
- **Commit message.** `2f214203d` now says that the V(3) line for a nominated node that is not used is also logged without a plugin that narrows the nodes of jobs, and that a second trial reads the nodes through the same view.

### Gates

| Gate | P7a `a1b7a5ac8` | P7b `ba434833e` | P8 `f1fb72001` |
|---|---|---|---|
| Per commit: build, vet, tests of touched packages | 2 of 2 ok | 6 of 6 ok | 2 of 2 ok |
| `gofmt -l pkg/ cmd/` | empty | empty | empty |
| `go build ./pkg/... ./cmd/...` | ok | ok | ok |
| `go vet` (allocate, framework, both plugins) | ok | ok | ok |
| `go test -count=1 ./pkg/scheduler/...` | 58 ok | 58 ok | 58 ok |
| `go test -race -shuffle=on -count=1` (five packages) | ok | ok | ok |
| `GOTOOLCHAIN=go1.26.11 make lint` | verified | verified | verified |
| Forced on: lines of failing tests and subtests | 135 | 141 | 163 |
| Mutation list | 13 of 15 killed | 35 of 38 killed | 22 of 24 killed |

- **`go build ./...`** exits 1 only at `example/custom-plugin`, as on the base.
- **Forced on** (`forced-on.txt`): P7a is identical to P6's list in `evidence/p6/review-fixes/forced-on-4.log`. P7b adds the same six lines and P8 the same twenty-two as before this rebase.
- **Mutation lists:** the three lists are unchanged and apply to the new tips as they are. The mutants that are not killed are the same: a4, b21, g5, c7 and c21 are marked equivalent, and a12 and b15 stay recorded as uncovered.

### Off path against `c9478ca04`

Callback counts of `BenchmarkAllocateWithHyperNodeSearch`, one execution per row (`off-equivalence.txt`):

| Binaries | Rows | Result |
|---|---|---|
| P7a and base, no argument set | 8 (32 and 64 racks) | identical |
| P7a and base, P8 tip and base, `deterministicTieBreak` forced | 10 (32, 64, 128 racks) | identical |
| P7a and base, P8 tip and base, all four options forced | 10 | identical |

The ten rows include P6's new row with a zone in which the jobs can only wait.

### Not run

Benchmark timings, Kind and e2e were not run again.

## Second review pass

N1, N2 and the nit of the second pass of the code review are applied and folded into the commits they belong to. The production code of P7a and P7b did not change: only P8 has a production change, in `fit_bound.go`. Evidence is in `evidence/p7-p8/review-fixes-2/`.

### Is the production code of P7a and P7b unchanged?

Yes.

- **P7a** is not touched: its two commits keep their hashes, `4df427abe` and `a1b7a5ac8`.
- **P7b** differs from `ba434833e` in one file, `pkg/scheduler/actions/allocate/job_node_filter_test.go`. Every non-test `.go` file and every docs file of the new tip `9eeffa322` is byte-identical to `ba434833e`: `git diff --name-only ba434833e 9eeffa322` lists that one file, and `git range-diff` shows the other seven commits as equal (`range-diff-p7b.txt`).
- **P8** differs from `f1fb72001` in `fit_bound.go` (N1), the two test files and one note of the guide.

So a Kind result on `a1b7a5ac8` and `ba434833e` holds for the new P7a and P7b tips, and only P8 needs to be run again.

### New hashes

| Branch | Before | Now | What changed |
|---|---|---|---|
| `p7a-node-view` | `4df427abe` | `4df427abe` | nothing |
| | `a1b7a5ac8` | `a1b7a5ac8` | nothing |
| `p7b-usable-region` | `bf81fb2cc` | `bf81fb2cc` | nothing |
| | `2f214203d` | `fccd1ad2e` | `job_node_filter_test.go` (N2, nit) |
| | `b86a87c09` | `0be9c637c` | new parent only |
| | `e5b00d367` | `20b836371` | new parent only |
| | `a8a4a0984` | `0fe0e2655` | new parent only |
| | `ba434833e` | `9eeffa322` | new parent only |
| `p8-queue-node-filter` | `c8aeb789d` | `cf34ecbff` | `fit_bound.go` (N1), `queue_node_filter_test.go` (N1, N2), commit message |
| | `f1fb72001` | `1a520955f` | one note of `how_to_configure_scheduler.md` (N1) |

Branch tips: P7a `a1b7a5ac8`, P7b `9eeffa322`, P8 `1a520955f`, all on `c9478ca04`. P8 is checked out in `volcano-015-p7` and `git status --short` is empty. The `review/015-*` tags are untouched.

### N1: the cache record of a job whose queue can use every node

- **Change** (`cf34ecbff`, `fit_bound.go`, `noteLeftOutByMinResource`): without the fit bound, the tasks are noted only when `hyperNodeQueueNodeFilterEnable` is on and the view of the job was narrowed, that is, when the search asked about a HyperNode of which fewer nodes count than it has. Before, the option alone was enough.
- **Test that fails without it:** `TestAllocateQueueNodeFilterRecordOfQueueWithoutNodeFilter`. A queue without node filter, the cache gate on, the fit bound off; one rack is removed by the check of the total resources and the other is tried and recorded. The record with the option equals the record without it.
- **R1 still holds:** `TestAllocateQueueNodeFilterUnschedulableJobCache` passes unchanged.
- **A job that a plugin keeps off nodes:** the view of such a job is narrowed also when its queue can use every node, so its tasks are still noted with the option on. Nothing can be observed of it: a job that a job node filter narrows is kept out of the cache (`MarkJobUncacheable`), and the noted tasks are read only when the record is written.
- **Texts:** the commit message of `cf34ecbff` and the cache note of the guide (`1a520955f`) now say that a job of a queue that can use every node is recorded as without the argument.

### N2: tests of the nomination rule (A4)

- **(a) Nothing is left of a nomination that is given up.** New helper `assertOnlyPlacedTasksAllocated`: allocate events minus deallocate events equal the number of placed tasks, and no node holds a task of the job that is not placed on it. It runs in every row of `TestAllocateNominationWithJobNodeFilter` (`fccd1ad2e`) and of `TestAllocateQueueNodeFilterNomination` (`cf34ecbff`). Removing `stmt.Discard()` now fails both.
- **(b) The behaviour with both arguments off is pinned.** New row in `TestAllocateNominationWithJobNodeFilter`: "without a node the job is kept off, such a nomination is kept and the job is not placed". No plugin narrows anything; the stale nomination places one of two tasks, the job is not placed and keeps its nominated HyperNode, as on the base. Applying the rule unconditionally fails this row.

### Nit: the order of the "partly excluded" reasons

`TestAllocateJobNodeFilterReasons` (`fccd1ad2e`) now has six racks and two reasons for HyperNodes that are partly excluded, and runs ten sessions. It expects `1 partly excluded by nodeRule, 1 partly excluded by otherRule` in the summary. Reporting them in the order of the map fails it.

### Mutants

| Reviewer's mutant | In my list as | Killed by |
|---|---|---|
| b30p: partly excluded reasons in map order | P7b `b30p` | `TestAllocateJobNodeFilterReasons` |
| x3: `stmt.Discard()` removed (job node filter) | P7b `b31` | `TestAllocateNominationWithJobNodeFilter` |
| x6: `&& …narrowed` dropped | P7b `b32`, P8 `c24` | `TestAllocateNominationWithJobNodeFilter` |
| y3: `stmt.Discard()` removed (queue node filter) | P8 `c23` | `TestAllocateQueueNodeFilterNomination` |
| N1: noted with the option alone | P8 `c22` | `TestAllocateQueueNodeFilterRecordOfQueueWithoutNodeFilter` |

P8 `c20` (nothing noted with the option) is rewritten for the new condition and is still killed by the R1 test.

| List | Tip | Mutants | Killed | Equivalent | Uncovered |
|---|---|---|---|---|---|
| `mutations-p7b.json` | `9eeffa322` | 41 | 38 | b21, g5 | b15 |
| `mutations-p8.json` | `1a520955f` | 27 | 25 | c7, c21 | none |

Both runs end with exit status 0. The P7a list was not run again because P7a did not change.

### Gates

| Gate | P7b `9eeffa322` | P8 `1a520955f` |
|---|---|---|
| Per commit: build, vet, tests of touched packages | 5 of 5 changed commits ok | 2 of 2 ok |
| `gofmt -l pkg/ cmd/` | empty | empty |
| `go build ./pkg/... ./cmd/...` | ok | ok |
| `go vet` (allocate, framework, both plugins) | ok | ok |
| `go test -race -shuffle=on -count=1` (five packages) | ok | ok |
| `GOTOOLCHAIN=go1.26.11 make lint` | verified | verified |
| `go test -count=1 ./pkg/scheduler/...` | not run | 58 ok |

### Off path against `c9478ca04`

Callback counts of `BenchmarkAllocateWithHyperNodeSearch` on the P8 tip and on the base, one execution per row (`off-equivalence.txt`):

| Binaries | Rows | Result |
|---|---|---|
| `deterministicTieBreak` forced | 10 (32, 64, 128 racks) | identical |
| all four options forced | 10 | identical |

### Not run

- P7a gates and the P7a mutation list, because P7a did not change.
- The forced-on suites, the whole scheduler suite on the P7b tip, benchmark timings, Kind and e2e.

### For the coordinator

The branch `…-p9a-order-retry` and the worktrees `.015-p9-scratch/wt-base` and `/tmp/vc015-gates` sit on the old P8 tip `f1fb72001`. P9 needs a rebase onto `1a520955f` to pick up N1.
