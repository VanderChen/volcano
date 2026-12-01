# Phase brief: P9b — SubGroups of the same kind in the retry

Read `implementer-common-brief.md` (same folder) first: rules, fixtures, gates, host resource limits. Then
`p9-brief.md` (P9a, P9c) and `p9-implementer-report.md` (what P9a and P9c do, measured).

## Where

- Worktree and starting commit: given in your prompt (the tip of P9c, which contains P9a).
- Branch: `feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds`, stacked on P9c.

## Why (decided by the coordinator on 2026-11-30 from the P9a measurements, under the user's delegation)

P9a treats every SubGroup as a kind of its own. Measured (`p9-implementer-report.md` §6): a pending job of *k*
interchangeable SubGroups that is one rack short is tried *k − 1* more times in every candidate, every session —
128 SubGroups: 128 × the task attempts, 0.37 s → 43 s for one session of the ranked search. That is the most ordinary
pending job (a replicated role, a cluster slightly too small). The design's cost claim (§4.5.2, §4.5.5: 3.7–5.1 × at
36 SubGroups; "a job with one kind of SubGroup starts no retry trial") rests on three rules P9a does not have:
kinds, doubling, and "orders that differ only in which SubGroup of a kind comes first are tried once". Without them
the prototype contradicts goal G3 on the failure path. P9b adds them.

## What to build (design §4.5.1 is authoritative: the paragraphs 同类, 标签只比较被读到的键, 同类的子组成倍提前, 不做没有用的试放, 什么时候结束; §4.5.2 for D; §4.9.2 for the declaration; proposal analysis §4g for the interface)

No new switch: the rules are part of `subJobOrderRetryEnable` (nothing of P9 is released; fewer keys). With the
argument off nothing changes (byte-identical to the starting commit, as always).

1. **Declaration of the pod metadata a plugin reads** (framework, proposal analysis §4g):

   ```go
   // PodMetadataKeysFn returns the pod label keys and annotation keys the plugin reads when it filters or scores.
   type PodMetadataKeysFn func() (labels, annotations []string)
   func (ssn *Session) AddPodMetadataKeysFn(name string, fn api.PodMetadataKeysFn)
   // complete is false when an enabled plugin that filters or scores has not declared.
   func (ssn *Session) PodMetadataKeysRead() (labels, annotations sets.Set[string], complete bool)
   ```

   - "An enabled plugin that filters or scores": it registered a predicate, pre-predicate, node order (the three
     forms), best node, HyperNode order, queue node filter or job node filter function and the matching enable flag of
     the tier configuration is on. Find how the session keeps these functions by plugin name and derive the set from
     that; do not keep a static list of plugin names.
   - `complete == false` → **every SubGroup is a kind of its own**, which is exactly P9a. This is the safe fallback
     and must be covered by a test.
   - Declare in the in-tree plugins you have audited by reading every place they touch `pod.Labels`,
     `pod.Annotations`, `task.Pod…` (and the `TaskInfo` fields derived from annotations: NUMA policy, revocable zone,
     preemptable, cooldown, …): at least the plugins of the default configuration and of this task's Kind
     configurations — `gang`, `priority`, `conformance`, `overcommit`, `drf`, `predicates`, `proportion`,
     `capacity`, `nodeorder`, `binpack`, `network-topology-aware`, `group-topology-affinity`, `nodegroup`. A plugin
     you have not audited, or whose reads you cannot bound (a device plugin, the extender, `usage`, …), **does not
     declare**; say so in the report with the list. A wrong declaration loses placements; a missing one only costs
     time. When in doubt, do not declare.
   - A key that comes from a plugin argument (the GPU-exclusive rule) is known when the session opens: that is why
     the declaration is a function registered in `OnSessionOpen`.
2. **Label keys read by selectors**, computed once per session at the first retry and kept in per-session state:
   the label keys used by the pod affinity and anti-affinity terms and the topology spread constraints of every pod
   of the session (on nodes and pending), including `matchLabelKeys` / `mismatchLabelKeys`; plus the selectors the
   **default** topology spread constraints use, if the predicates plugin runs the spread plugin with system
   defaults (read how `plugins/predicates` configures it; the design says main does): the keys of the selectors of
   Services, ReplicationControllers, ReplicaSets and StatefulSets. If you cannot collect those reliably, treat the
   collection as incomplete → every SubGroup a kind of its own, and report it.
3. **Kinds** (design 同类). Two SubGroups are of the same kind when they come from the same SubGroup policy, have the
   same number of pods to place, and their pods are pairwise the same for the scheduler: resource requests (init
   containers and overhead included), nodeSelector, node affinity, tolerations, host ports, images, sources of
   volumes other than PVCs, priority, task role, scheduling gates/`schedulerName` if they can differ, the declared
   annotation keys, and the label keys read by selectors or declared by plugins. A SubGroup is a kind of its own when
   one of its pods has pod (anti-)affinity or a topology spread constraint, references a PVC or a ResourceClaim, or
   is nominated, or when the SubGroup has tasks that run or are allocated already. Compare by a canonical signature
   computed once per SubGroup and retry, not pairwise. Labels are **not** compared as a whole (the controller's
   `volcano.sh/task-index` would make every SubGroup a kind of its own).
4. **Doubling** (同类的子组成倍提前): when a kind has members in the promoted set and another member is blocked,
   the number of its promoted members is doubled, taking the new ones from the back of the queue.
5. **Orders that differ only within kinds are tried once**: the second one takes over the result of the first; taking
   over counts as a step. A job whose SubGroups are all of one kind starts no retry trial at all.
6. **End "a promoted SubGroup is blocked again and cannot move"**: now "every promoted member before it is of its
   kind" (P9a: "it is at the front").
7. **D** = Σ over kinds (1 + ⌈log₂ m⌉), m = members of the kind (§4.5.2). The summary line and the per-retry line
   already carry `kinds` and `maxSteps`; they now differ from the number of SubGroups. Keep the metric labels.
8. P9c's prechecks stay as they are.

The prototype patch has kinds, doubling and "tried once" (search it for the retry code); the probes
`TestProto8T11GrowthBeforeSuccess` (K36), `T16`, and `probes/termination*/` of the 004 task show the expected numbers:
T11 needs 3 and 4 retries with doubling (P9a: 4 and 8); T16 starts no trial (P9a: k − 1 per candidate).

## Tests the phase needs

- The table of hand-made scenarios (`TestAllocateOrderRetry`): update the expected ends where kinds change them, and
  say in the report which rows changed and why (each change must follow from a rule above). Rows whose SubGroups are
  all different kinds must not change.
- K36: the promoted set of the kind has 1, 2, 4 members; design's numbers for T11.
- T16 (k SubGroups of one kind, room for k − 1): no retry trial, the summary says so; callback counts equal those
  without the argument.
- Kinds, one row per field that separates two SubGroups, and rows for what must **not** separate them (a per-pod
  label nobody reads, `volcano.sh/task-index`, pod name, owner); a row where a selector somewhere in the session
  reads that label and they separate.
- The fallback: one enabled plugin without declaration → kinds = SubGroups, same ends as P9a.
- The guaranteed class (`TestAllocateOrderRetryOfEqualSubGroups`) still places every planted job.
- Differential P9b against P9c (retry on in both, scratch harness of `evidence/p9/harness/`, ≤ 960 sessions per
  process, one process at a time, under the memory cap): no illegal placement; jobs placed by P9c and not by P9b
  ("lost by trying an order once", the design §12.1 says it is not lossless) and the other way round — count both,
  report them, and keep the smallest lost scenario as a committed test that documents the known limit. Task attempts
  in the sessions with retries, P9c against P9b.
- Benchmarks: the `short-of-rack` rows (2 × 16, 2 × 64 SubGroups) and one with kinds that differ (two policies whose
  pods differ) — task attempts and time, off / P9c / P9b.
- Mutation list for the new rules; forced-on suites; gates.

## Documentation

User guide notes of `subJobOrderRetryEnable`: what "the same kind" means for a user (which differences between
SubGroups make the retry cost more), the fallback when a plugin does not declare, the cost with measurements, and the
known limit of trying interchangeable orders once. `docs/design/` only if a document there lists the session's
registration functions.

## Report

`subagents/p9b-implementer-report.md`, format of the common brief; keep `evidence/p9b/progress.md` up to date while
you work (the session can be restarted at any time). Include: the audit table of plugins (declares what / does not
declare and why), the rows of the scenario table that changed, the differential numbers, the benchmark numbers.
