# Stale decisions of the Recorder: check at upstream and draft of a bug report

Nothing here was published: no commit, push, issue, pull request or comment was made. The patches are not applied
anywhere. Date of the runs: 2026-11-30.

## What was shown and what was not

**Shown.** The defect is in unmodified upstream scheduler code. A unit test that uses only helpers of upstream fails
in 50 of 50 runs at `9723e8291` (its non-test files are those of `2006640ed`) and in 50 of 50 runs on a tree whose
tracked files are identical to `2006640ed`; no tie is involved. A SubGroup with `highestTierAllowed` = rack tier,
whose only placed pod is in `rack-b`, is recorded in `zone` after the second commit of its job, and its second pod,
which the job reaches in a third search of the same session, is refused with
`subJob ns/job/worker-0: 0/4 hyperNodes available: … (networkTopology)` although `rack-b` has room. The tried fix
(drop the decisions of a job when a search of the job begins) makes the test pass (50 of 50) and the tests of the
package pass.

**Not shown, and different from the brief.** The stronger form "a pod of the SubGroup placed in a *following* session
fails" does **not** reproduce on upstream code: the wide record is not written to the scheduler cache, the next
session rebuilds the record from the nodes of the pods (`rack-b`) and places the pod. What stays after the session
is only what the session did: in a variant with a pending pod of a job ordered later, that pod takes the room in the
session and the pod of the SubGroup is still pending in the next session (`Insufficient cpu`). Nothing was run in a
cluster (the upstream bug template requires it), and nothing was run at `1a520955f`.

## Files

| File | What it is |
| --- | --- |
| `recorder-stale-decision-test.go.txt` | The reproduction, as run (`pkg/scheduler/actions/allocate/zz_recorder_stale_upstream_test.go`, sha256 `d5c228a4…`). `TestAllocateSubGroupAllocatedHyperNode`, two cases (SubGroups limited to a rack, to a zone). It asserts the expected result, so it fails without the fix and passes with it. |
| `recorder-stale-decision-next-session-test.go.txt` | Evidence on how long the record lasts (`…/zz_recorder_stale_next_session_test.go`, sha256 `56a5758f…`). `TestAllocateSubGroupAllocatedHyperNodeInNextSession`, two cases. It describes the code without the fix: it passes there and fails with the fix. Not a regression test. |
| `recorder-stale-decision-test-output.txt` | Exact commands and output of all runs (sections 1–9). |
| `logs/` | The raw logs behind that file. |
| `recorder-stale-decision-fix.patch` | The tried fix, `git diff` against `9723e8291` (same blobs at `2006640ed`), with the sentence on what it changes. |
| `recorder-stale-decision-fix-variant.patch` | The other proposal of the evidence README (drop after `UpdateDecisionToJob`). Run with the test and the Recorder unit tests only. |
| `upstream-issue-recorder-stale-decision.md` | **DRAFT — not published.** Bug report to the fields of `.github/ISSUE_TEMPLATE/bug_report.yaml` at `2006640ed`. |

## Runs (all in `recorder-stale-decision-test-output.txt`)

| Tree | Test | Runs | Result |
| --- | --- | --- | --- |
| `9723e8291`, unmodified | reproduction | 1 + 50 | fail, 50 of 50, same output each time |
| tracked files = `2006640ed` | reproduction | 1 + 50 | fail, 50 of 50, same output each time |
| `9723e8291` + fix | reproduction | 50 | pass, 50 of 50 |
| `9723e8291` + fix | whole package `./pkg/scheduler/actions/allocate/` | 1 | pass (33.5 s) |
| `9723e8291` + variant | reproduction; Recorder unit tests | 50; 1 | pass; pass (package **not** run) |
| `9723e8291`, unmodified | next-session test | 1 + 20 | pass (= behaviour as described in the test) |
| tracked files = `2006640ed` | next-session test | 1 | pass |
| `9723e8291` + fix | next-session test | 1 | fails as intended; its log shows the left pod placed in session 1 and the later job's pod left pending |

`9723e8291` adds two test files to `2006640ed` and nothing else (`git diff --stat 2006640ed 9723e8291 -- . ':!*_test.go'`
is empty). "Tracked files = `2006640ed`" is the same worktree with these two files moved out, so that
`git diff --stat 2006640ed` is empty. The tests use nothing of the two files.

## The scenario

One zone, racks `rack-a` and `rack-b` with one 8-CPU node each, 6 CPUs of `rack-a` in use. PodGroup with
`minMember` 2 and one SubGroup policy (hard, `subGroupSize` 1); four 2-CPU pods: SubGroup 0 has two, SubGroups 1
and 2 have one.

1. Search 1: the trial in `rack-a` places a pod of SubGroup 0 and is given up (no room for SubGroup 1); `rack-b` is
   committed with SubGroups 0 and 1.
2. Search 2: SubGroup 2 fits both racks, `rack-a` scores 100 against 75 and is committed. The decision
   "SubGroup 0 → `rack-a`" of the trial given up in search 1 is applied: SubGroup 0 goes from `rack-b` to `zone`.
3. Search 3: the second pod of SubGroup 0. With the rack limit no HyperNode is left for the SubGroup (`zone` is above
   tier 1) and the pod is refused. With the zone limit it is placed in `rack-b`; SubGroup 0 stays in `zone`, and
   SubGroup 2 (its only pod is in `rack-a`) is also set to `zone`, by the decision of the `rack-b` trial that
   search 2 did not select — a second occurrence in one session.

The first search has one candidate with a solution and the second has different scores, so no tie decides anything.

## For the coordinator

- **How long the record lasts.** `evidence/p9/recorder-stale-decision/README.md` says the record is copied to the
  cache at session close (`cache.go:1903`) "so it stays". On upstream code the copy is conditional
  (`placementCurrent`, `cache.go:1893-1904`): the pods bound at the commit change `TaskPlacementGeneration` of the
  cached job, the record is not copied (the test reads `""` from the cache after session 1), and
  `refreshAllocatedHyperNode` (`framework/session.go:382`) rebuilds it from the pods when the next session opens.
  `pkg/scheduler/cache/` is identical at `9723e8291` and `1a520955f`, and `framework/session.go` differs in four
  lines that add maps of callbacks, so the same is to be expected at `1a520955f`; **that was not run**. The wording
  of finding R5 ("a pod … placed later (left over, added, or recreated)") fits pods left over in the same session;
  for pods added or recreated in a later session this test shows the opposite on upstream code.
- **The upstream template requires a cluster reproduction** ("Reports without cluster reproduction steps and actual
  evidence will be closed. Unit tests, mocks, static analysis, and AI output cannot replace cluster reproduction.").
  The draft has none; the places are marked `[CLUSTER RUN MISSING]`, and an outline of a cluster run (not run) is
  at the top of the draft. By the next-session test the refused pod is placed in the next session unless another
  pod takes the room; in a cluster that would be about one scheduling period later (not run), so the evidence
  that stays is the variant with a waiting pod, or the scheduler log.
- **Fix.** It changes the recorded HyperNode only where the code without it applies a decision of a trial other
  than the committed one (see the patch header). It was applied to upstream code only; at `1a520955f` the Recorder
  has more code (`jobPlacements`) and the patch was neither applied nor run there.
- **Already reported?** Read-only search on 2026-11-30 in issues and pull requests of `volcano-sh/volcano` (queries
  listed at the end of the draft): no report of this behaviour. Related, different: #5514 / #5539 (open; job-level
  HyperNode during a trial with soft topology, touches the snapshot of the Recorder), #5008, #5440, #5476.
  `master` was at `2006640ed` on that day, with the same `recorder.go` and `allocate.go`.
- **Unit-test standards** (`docs/development/development.md#unit-test-standards`, referred to by `AGENTS.md` of the
  repository): the tests are table-driven, use `testify` and the builders of `uthelper`/`util`, and do not repeat
  runs inside the test (`-count=50` was a check from the command line that no tie is involved). They are separate
  files because they are scratch files; the table of `TestAllocateWithPartitionPolicyNetworkTopology` checks binds
  only and cannot assert the record of a SubGroup or the reason of a pod. A regression test that goes upstream with
  a fix could be a case of that table that expects the four binds.

## Not done

- No cluster (Kind) run, no run at `1a520955f` or on any branch of the task, no `-race`, no other package.
- The whole package was run once, with the fix; not with the variant and not without a fix.
- Jobs that reach `allocateForJob` without `subGroupPolicy` (hard network topology on the PodGroup, PodGroup
  anti-affinity) and nominated SubGroups (`allocateFromNomination` also saves decisions) were not tried.
- The scratch worktree and directory were removed after the runs.
