# Phase brief: P7a, P7b and P8 — the node view, the usable region, and the queue's node filter in ranking

Read `implementer-common-brief.md` (same folder) first. It holds the rules, the fixtures and the gates.

## Where

- Worktree: `<workspace>/volcano-015-p7` (created for you; a git worktree of the same
  repository as `volcano-015`).
- Start: the tip of P4, branch `feat/015-topology-filter-rank-verify-impl-p4-fit-bound`.
- Three stacked branches, in this order, each ending in a state that passes the gates:
  1. `feat/015-topology-filter-rank-verify-impl-p7a-node-view`
  2. `feat/015-topology-filter-rank-verify-impl-p7b-usable-region`
  3. `feat/015-topology-filter-rank-verify-impl-p8-queue-node-filter`
- P6 (SubGroup job-level ranking) is being built at the same time by another subagent in
  `<workspace>/volcano-015` on `feat/015-topology-filter-rank-verify-impl-p6-subgroup-job-rank`.
  Do not read or touch that worktree. When P6 is finished the coordinator will ask you to rebase your three
  branches onto it; P6 adds one ranking function in `rank_verify.go` and extends the job-level loop of
  `allocateForJob`, so keep your changes to those places small and local.

## Why

The defect a user reported (design §2.3, §4.2.2, §5.3): a job with a **required PodGroup anti-affinity** is
unschedulable although nodes outside the excluded domains could hold it. Today the group-topology-affinity
plugin (`pkg/scheduler/plugins/group-topology-affinity`) expresses "do not use these domains" by removing
HyperNodes **by name** from the gradient. A parent HyperNode that contains an excluded domain is removed as
a whole, although the job could use the rest of it. The design separates two kinds of constraint:

- a **container**: the unit must fit into one of these HyperNodes (hard topology, existing placement);
- a **usable region**: the unit may only use these nodes (required PodGroup anti-affinity).

Candidates = containers ∩ usable region: a container stays a candidate when it has usable nodes, and only
those nodes are used in it.

The probes that show the defect and the fix (004 task folder, `probes/`; run with `probes/run_probe.sh`
only in a throwaway worktree of your own, they are not repository tests):
`TestProbeHBAllowedUnion` (unmodified code: HB1–HB6, HB1n, HB2n all place 0 of 4 pods; four controls) and
`TestProto2R1ScopeUnion` (prototype: all place 4 of 4, no pod in the excluded domain), in
`probes/prototype2/zz_probe_round2_test.go` and `probes/history/`. Port these scenarios into repository
tests (see below); they are the acceptance test of P7b.

## P7a — thread a node view through the allocate action (pure refactor, no switch, no behaviour change)

Proposal analysis §1.4 and §4b. Introduce the per-search `nodeView` with `rankNodes(hyperNode)` (total
resource check, fit bound, HyperNode scoring) and `verifyNodes(hyperNode)` (trial, nominated node,
membership check of a nominated HyperNode), wrapping the existing queue filter cache
(`queueNodeCacheKey`, `alloc.queueNodes`). In P7a both return what the code reads today, so nothing
changes: `rankNodes` = the nodes of the HyperNode, `verifyNodes` = those nodes after the queue's filter.
Every place of the allocate action that reads the nodes of a HyperNode goes through the view
(`allocateResourcesForTasks`, `FilterGradientsByMinResource`/`hyperNodeSatisfiesMinResource`, the scoring
calls in `rank_verify.go` and in `selectBestHyperNodeFor…`, `ruledOutByResources`, the nomination code).
Exported functions that tests of other packages call keep their signatures (proposal analysis A12: four
internal functions are called directly by existing tests in 17 places; do not change those signatures —
add a variant if you need another parameter).

Acceptance: all tests pass unchanged; the benchmark `BenchmarkAllocateWithHyperNodeSearch` shows no
regression (run `-benchtime=3x -count=3` before and after on the rows `racks=64` and report);
with no provider removing nodes the view returns the original slice without copying.

## P7b — the usable region (design §4.2.2, §4.4, §9, §10 step 6; proposal analysis §2.3, §3.4, §4b, §1.5 row P7b)

The switch is **not** an allocate argument. It is an argument of the `group-topology-affinity` plugin:
`antiaffinity.usable-region.enable` (default false). The node view works unconditionally: when no plugin
registers a job node filter it returns the lists of P7a.

1. `feat(api,framework)`: a new extension point shaped like `QueueNodeFilterFn`:
   `JobNodeFilterFn func(job *JobInfo, nodes []*NodeInfo) (usable []*NodeInfo, reason string)`,
   `Session.AddJobNodeFilterFn`, `Session.JobNodeFilterFn`. It only removes nodes and keeps their order. The
   framework checks that what a provider returns is a subset of its input; if not, it logs an error and
   keeps the input.
2. `feat(group-topology-affinity)`: with the plugin argument on and for the allocate purpose, the gradient
   returns only the container part, and the required PodGroup anti-affinity becomes a job node filter.
   For eviction purposes and for the membership check of a nominated HyperNode the plugin keeps filtering
   by name (design §4.4 item 2, §9). Add the assertion and the unit test the design asks for: the
   candidates that the usable region adds come, in gradient order, after all candidates that filtering by
   name keeps (on a regular tree).
3. The view applies the job filter: `verifyNodes` = nodes of the HyperNode → queue filter → job filter;
   `rankNodes` = nodes → job filter. A candidate whose `verifyNodes` are empty is removed before any trial,
   with the reason "excluded by <provider>" in the HyperNode summary of the job (`JobFitErrors`), so that a
   user can tell "wholly usable", "partly usable" and "excluded" apart.
4. Nomination (design §4.4, a precondition that takes effect together with the usable region and has no
   switch of its own): the nominated node and the nominated HyperNode are checked against the filtered
   list.
5. The placement record: with a partly usable container, the HyperNode recorded for the job and its
   SubJobs is the lowest common ancestor of where the tasks really are; the annotation never names the
   virtual cluster root.
6. Tests and documentation.

Pre-approved by the user's delegation ("intermediate decisions follow the coordinator's recommendation"),
only for the behaviour with the plugin argument **on**; with it off every existing expectation must hold
unchanged:

- `docs/design/group-topology-affinity.md`: the sentence that a candidate coarser than the comparison tier
  "spans several domains and is not a legal candidate for a required entry" becomes: a coarser HyperNode is
  a legal container, but only its part that is not excluded may be used — when the plugin argument is on.
  Describe both behaviours.
- `TestNominationFastPathMatchesPluginGradients`
  (`pkg/scheduler/plugins/group-topology-affinity/constraints_test.go`): with the argument off it stays as
  it is. With the argument on the reference becomes "fast ⇒ full′", computed over the usable nodes, and the
  cases where the fast check may be stricter are listed one by one (behaviour analysis §3.3 lists 8).
  Report every expectation you add or change, with old and new value.

Tests the phase needs:

- The HB scenarios as a repository test in the plugin package or in `actions/allocate` (table: HB1–HB6,
  HB1n, HB2n and the four controls): argument off → today's result (0 of 4 placed; this row is the
  characterization of the defect), argument on → 4 of 4 placed and **no pod on a node of an excluded
  domain**.
- Differential: for jobs without required PodGroup anti-affinity, argument on and off give the same
  `describeSearchResult` over the benchmark test cases.
- A job that is schedulable today with a required anti-affinity is placed on the same nodes with the
  argument on (the added candidates come later in the order).
- The total resource check, the fit bound and the HyperNode score count only usable nodes: a container
  whose free resources are all in its excluded part is not chosen (design: Kueue issue 15787).
- A candidate without usable nodes is not tried (callback counts) and is reported as excluded.
- Nomination: a nominated node outside the usable nodes is not honoured; a nominated HyperNode that is
  partly usable.
- The provider contract: a provider that returns a node that was not in its input.
- Unschedulable job cache: when the usable region is what keeps a job pending, the job must be woken when
  the excluding PodGroup goes away or moves (check which rejection the plugin records today for an
  excluded domain and keep an equivalent one; report what you found).
- Benchmark: a row with a required anti-affinity that excludes one zone (success path), off and on.

## P8 — E1: the queue's node filter in ranking (design §10.2 E1; proposal analysis §1.5 row P8)

A new allocate argument `hyperNodeQueueNodeFilterEnable` (`conf.EnableHyperNodeQueueNodeFilterKey`, field
`queueNodeFilter` in `searchOptions`), default off. With it, `rankNodes` also applies the queue's node
filter, so that the total resource check, the fit bound and the HyperNode score see only the nodes the
queue can use, and a candidate in which the queue can use no node is not tried and is reported with the
reason. network-topology-aware's HyperNode score must then be computed over the nodes it is given (design
§10.2: "its binpack score does not read the node list it is passed today; that has to change first") —
make that change so that it is a no-op while the list is complete.

Tests: `TestAllocateNodeGroupCandidates` gets rows with the switch; `TestParseArgs`; a scenario where the
best-scored rack is unusable for the queue (off: tried in vain, on: not tried; same placement); a scenario
where the score over the usable nodes changes the choice (document it as the placement change of this
switch); documentation in the user guide.

## Report

One report for the three branches, as the common brief describes, with the three commit lists. State for
each branch whether `git status --short` is empty and what the gates printed.
