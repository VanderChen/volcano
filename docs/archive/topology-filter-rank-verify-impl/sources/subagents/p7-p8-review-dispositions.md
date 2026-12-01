# P7a / P7b / P8: review findings and what to do about them

Coordinator's dispositions of `p7-p8-code-review.md` (CR) and `p7-p8-regression-review.md` (RR), taken under the user's
delegation of 2026-11-29 ("中途方案可以按照你推荐的方式进行"). Both reports were written against the tags
`review/015-p7a|p7b|p8` (before the rebase onto P6). The fixes go onto the rebased branches, each into the commit of the
stack it belongs to (same commit split; no "fix review" commits).

Invariant that every fix must keep: with `antiaffinity.usable-region.enable` and `hyperNodeQueueNodeFilterEnable` off,
behaviour is identical to the P6 tip (placements, messages, callback counts, cache records).

## A. Code changes

| # | Source | Finding | Decision |
|---|---|---|---|
| A1 | CR 1, RR S7 | `JobNodeFilterFn`: an answer that is not the input with nodes left out *in the same order* is dropped and the job may use every node (fail open). A provider that sorts its answer breaks a required rule in 13 of 30 sessions | Do not fail open. Keep the input nodes that the provider returned, in input order (intersection by node name), and log the error. Never add a node the provider did not return. Test: a provider that returns its answer sorted, and one that returns a node that was not in the input (ignored, logged) |
| A2 | CR 2, RR R3 | The usable region rebuilds the constraints (walks the placed tasks of every selected PodGroup) once per candidate HyperNode: rank-verify 94 ms → 1,141 ms at 320 racks and 200 selected PodGroups; 3.5× session time at 75 peers | Work the rule out once per search of a job. Either the view asks every provider once for the nodes of the search root and narrows each HyperNode by membership (the contract already says a node's answer does not depend on the other nodes passed), or the plugin keeps the constraints of a job and drops them in its allocate / deallocate event handlers. Choose the one that keeps "asked once in a search" testable. Add benchmark rows `anti-affinity/peers=64` and `peers=512`, and show before/after numbers |
| A3 | CR 5, RR R1 | P8 with the unschedulable job cache and without `hyperNodeFitBoundEnable`: a rack whose free resources are on nodes the queue cannot use is removed by the total-resource check and leaves nothing in the record, so a release on the queue's nodes of that rack does not wake the job (without the option the rack is tried and its nodes are in the record) | `noteLeftOutByMinResource` also notes when `hyperNodeQueueNodeFilterEnable` is on (not only with the fit bound), so that the record of a job that is not placed is completed with the key-less resource rejection. Test: RR's `TestP8ReproReleaseOnNodesOfTheQueueDoesNotWake` with a real `JobCache` (three argument sets as in CR 5) |
| A4 | RR R2 | P8: a stale gang-preemption nomination (the nominated node holds one of two pods) is "successful" with one pod placed; without the option an unusable rack tried first drops the nomination and the search then places the job; with the option the job is not placed, session after session. The fault in `allocateFromNomination` exists on the baseline whenever the nominated rack is tried first | With `hyperNodeQueueNodeFilterEnable` or the usable region narrowing the candidates (that is, whenever the view left a candidate out or narrowed one for the job), a nomination that does not place every task it was asked to place counts as a miss: discard its statement, drop the nomination, fall back to the search. Without the arguments nothing changes (the baseline fault stays and is recorded as an upstream issue; fixing it unconditionally would change argument-off behaviour). Test: RR's scenario, both arguments, plus "nominated node the queue cannot use" |
| A5 | RR S8 | On an irregular topology the fallback (filter by name) logs an error in every session | Log when the condition appears and again only after it went away and came back (same pattern as the P6 dependency warning). Test: `TestUsableRegionIrregularTopologyLog` |
| A6 | RR docs 6 | A nominated node that is ignored because it is outside the usable nodes leaves no trace | Log it at V(3) with the reason (`queueNodeFilter`, `podGroupAntiAffinity`, …) and the pod. The metric is left to P5 (decision record) |
| A7 | CR 7 | `FilterGradientsByMinResource` / `hyperNodeSatisfiesMinResource` are no longer called by production; the copy in use (`nodesSatisfyMinResource`) is covered end to end only | No dead production code: if nothing outside tests calls the old functions (check every package, including gangpreempt / gangreclaim / reclaim), remove them and point `TestFilterGradientsByMinResourceTierStats` at the function production uses without weakening its assertions; if another package calls them, keep them and add the table test for the view's function (HyperNode without nodes, idle only, releasing only) |

## B. Kept as it is (accepted; must be written down in the docs)

| # | Source | Behaviour | Why kept |
|---|---|---|---|
| B1 | CR 4, RR S6 | A job placed across top-level HyperNodes is recorded at `<cluster-top-hypernode>`, also in the PodGroup annotation | The baseline writes the same for a soft-topology job across top-level HyperNodes; not writing it changes argument-off output. Documented as a known limitation; listed for the final report as a separate upstream fix |
| B2 | RR S1, S2 | With the usable region, a job that is placed across the free domains uses them: a later job in the same session that would have had a free domain, or the leftover pods of an elastic job, can stay pending (197 + 48 + 60 jobs lose pods, 1,154 gain, in RR's runs) | Inherent in placing the earlier job; the design says later jobs in the same cycle can be affected. The docs must stop saying "nothing changes for jobs without a required term" and say "for a job that is alone in the session" |
| B3 | RR S3, CR checklist 6 | A job with a term and an excluded node is never cached (searched every session) | Conservative and sufficient; narrowing it is an optimisation for later. Documented |
| B4 | RR S4, S9 | Pod reasons: P7b `Unschedulable` → `Schedulable` for pods of unplaced jobs (more HyperNodes are tried); P8 `Schedulable` → `Unschedulable` and the PodGroup count rises (unusable HyperNodes are not tried) | Follows from what is tried. Documented like the P4 notes, including what a cluster autoscaler sees |
| B5 | RR S5, CR 8 | The summary counts `excluded` / `partly excluded` only for HyperNodes no other plugin removed; several reasons are joined with " and "; a partly excluded HyperNode can also be listed under `minResource` in the same tier | Documented in both documents |
| B6 | RR S10 | P8: a job of a limited queue whose candidates are all removed by the total-resource check leaves no record (searched every session) | Same as the baseline for candidates removed by that check: a job without any rejection is not recorded |
| B7 | CR checklist 9 | P8: with PodGroup `minResources` above what the pods request, a job that is placed without the option can stay unplaced with it (total over the queue's nodes < `minResources`) | Intended: the check now counts what the queue can use. Documented |

## C. Tests to add (besides those named in A)

Every non-equivalent survivor of CR's mutants must be killed by a test, or listed as uncovered with the reason in the
mutation list of the phase (`"uncovered": true`, see `tools/mutation-check.py`).

- P7a (CR 7): `TestHyperNodeOrderFn` row whose remaining nodes carry running and pipelined tasks (kills a14, a15, a16);
  the total-resource check of the view (a6, a8), see A7.
- P7b (CR 3): `TestAllocateWithJobNodeFilter` rows with a queue node filter over the same rack in both directions
  (b11, b12); every rack excluded, asserting the summary (b28) and two reasons in one tier (b30); `withoutExcludedHyperNodes`
  at SubJob level (b20); stale narrower placement after a later decision (b24); stats when no plugin offers gradients
  (b15); "asked once in a search" (b9, g9).
- P7b (CR 3, RR §6): `TestAllocateUsableRegionJobOrder` (two jobs that exclude each other, both orders — design §11.1);
  empty usable region and region disjoint from the container, asserting the reason; `TestAllocateUsableRegionElasticLeftovers`;
  `TestAllocateUsableRegionSummaryWithOtherPlugins`; one row with a SubGroup job and `subGroupJobRankVerifyEnable`
  (the rebase request).
- P8 (CR 6): rows in `TestAllocateQueueNodeFilterInRanking` for the total-resource check (c14), the fit bound (c13),
  the ranked scores (c16, c17), the nominated node of another group (c12), the placement record (c18), both filters on
  one HyperNode and the joined reason (c5, c6); `TestAllocateQueueNodeFilterCallCounts` (once per queue and HyperNode
  in a session, with several jobs).
- Not required now (left to P10, list them in the report): the seeded random placement test, reload tests, pod-reason
  tests, the after-placement-across-zones rows.

## D. Docs and commit messages (RR §5)

1. "Nothing changes for jobs without a required term" (`fd0042aa5`, design doc) → for a job alone; say what can happen to
   later jobs (B2).
2. User guide "A PodGroup that fits one free domain is placed as without the argument" → same qualification.
3. "Pods that are missing in two domains at once stay Pending" after turning the argument off → only for a gang below
   its minimum; a job whose running pods meet `minAvailable` gets both, one after the other.
4. Irregular topology: say how the error is logged (after A5).
5. Diagnostics: B3, B4, B5; the user guide must mention the unschedulable job cache.
6. Nominated nodes that are ignored (after A6).
7. P8 notes: B4, B6, B7 and the cache (after A3).
8. P8 guide "is recorded in the HyperNode that holds its pods, which can be a HyperNode inside the chosen one": keep only
   if a test shows a case; otherwise remove.
9. B1 in the user guide and the design doc.
