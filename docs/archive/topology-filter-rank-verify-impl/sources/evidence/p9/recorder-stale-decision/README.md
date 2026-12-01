# A decision of a trial that was given up is applied at a later commit of the job (found on the way, NOT fixed)

Found 2026-11-30 06:40 UTC by the P9 implementer while comparing P9c with P9a. **It is in the code of the starting
commit `1a520955f` and needs no argument of the retry.** It is reported for a decision; nothing in P9a/P9c changes it.

## What happens

`Recorder.SaveSubJobDecision` keeps, by job and by the candidate HyperNode the job is tried in, the HyperNode decided
for each subJob. Nothing drops these entries when a trial is given up or when the search of the job ends.
`Recorder.UpdateDecisionToJob` applies **every** entry under the candidate that is committed, by the LCA with what the
subJob has.

A job that becomes ready with pods left is searched again in the same session. When that second search ends in a
candidate that an earlier search tried and gave up, the decisions of the earlier trial are still there and are applied
to subJobs the second search did not touch: such a subJob is recorded in the LCA of where its tasks are and where the
given-up trial would have put it — a wider HyperNode than its tasks are in, and it can be wider than its own tier limit
allows. `subJob.AllocatedHyperNode` is copied to the cache when the session closes (`cache.go:1903`), so it stays.

## Shown at `1a520955f`, no argument of the retry

`zz_recorder_stale_test.go` (scratch test, run in a detached worktree at `1a520955f`): one zone, two racks of one node
with 4 CPUs, 2 CPUs in use in the first rack; a job of two SubGroups that must fit a zone and are placed with one pod
(a: one pod, b: two pods), `minMember` 2. The search tries both racks, keeps the second one for a1 and b1, and the
job is searched again for b2, which goes to the first rack.

```
keys=[deterministicTieBreakEnable] placed: a1=zone-0-rack-1-node-0 b1=zone-0-rack-1-node-0 b2=zone-0-rack-0-node-0
  subJob worker-0 (a) allocated to "zone-0",  tasks [a1=zone-0-rack-1-node-0]       <- wrong: its only task is in rack 1
  subJob worker-1 (b) allocated to "zone-0",  tasks [b1=…rack-1…, b2=…rack-0…]      <- right
keys=[deterministicTieBreakEnable hyperNodeRankVerifyEnable]
  subJob worker-0 (a) allocated to "zone-0-rack-1"                                   <- the ranked search did not try rack 0 first
```

## How it showed in P9

The differential "P9c against P9a, both with `subJobOrderRetryEnable`" is identical in placements, task states and node
resources in all 1,760 scenarios; in 3 scenarios with the `priority` plugin (14 sessions) the recorded HyperNode of one
subJob differs after the **second** commit of a job that the retry placed with pods left (seed 204: scenarios 67, 174,
309). The trial the retry keeps and the first commit are the same in both trees. Which given-up decision is still in
the Recorder differs: the retry of P9a clears the decisions of a candidate before every trial it makes there, P9c
leaves candidates out. Neither is right: in scenario 174 P9a records a SubGroup that must fit a rack in `zone-0`
(its tasks are in `zone-0-rack-1`), and its third pod then reports "0/5 hyperNodes available … networkTopology"; in
scenarios 67 and 309 P9c records the wider HyperNode. With the argument off these jobs are not placed at all.

## What I would do (not done: it changes the behaviour without the argument, in exactly these cases)

Drop the decisions of a job when a search of the job begins (`allocateForJob`), or right after
`UpdateDecisionToJob` applied the ones of the committed candidate. One line and a test like the one above. The off-path
comparison with `1a520955f` would then differ where `1a520955f` records the wider HyperNode.
