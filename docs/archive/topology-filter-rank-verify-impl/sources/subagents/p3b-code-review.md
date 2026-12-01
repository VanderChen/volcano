<!-- Report of the subagent p3b-code-review (code-review type; it did not author the code and changed no file), pass 1, on fa79214a6..5fd064104. Saved verbatim by the coordinator. Dispositions are in PROPOSAL_COMMIT.md §6.4. -->

Reviewed `fa79214a6..5fd064104`; everything below was re-measured on `5fd064104`. The worktree was not modified, scratch files and my two temporary worktrees are removed, and `git status --short` prints nothing.

The option-off path is identical to `fa79214a6`. With the option on, the "same HyperNode as before" claim fails in two reproducible cases, and the failure path gets about 2.3× slower for large gangs.

## Issue 1: Job-level ranking picks a different HyperNode when the subJob lands narrower than the job's candidate
**File:** `pkg/scheduler/actions/allocate/rank_verify.go:111-130`, `allocate.go:527`, `docs/user-guide/how_to_configure_scheduler.md:146`
**Severity:** must-fix (restrict it, or get it approved as a placement change and document it)
**Problem:** The comment at 111–114 says the old search scores a job without SubGroups in a candidate "on its own". That only holds when the subJob ends up in the candidate itself. If the candidate is a zone and the subJob lands in a rack inside it, the old job-level score is that rack's score; the ranked search uses the zone's own score.
**Evidence:** Reproduced deterministically with 2 zones × 2 racks × 1 node (8 CPU each), CPUs in use 6/0 in zone-0 and 3/4 in zone-1. The job is hard at the zone tier with one 2-CPU task and PodGroup `minResources` of 9 CPU, so every rack is dropped as a job candidate while the task still fits a rack.
- Try-all places it on `zone-0-rack-0-node-0`; rank-verify on `zone-1-rack-1-node-0`.
- In a 3000-scenario random differential (deterministic tie-break on both sides) this is the only source of placement differences: 2 scenarios.
- The trigger is a job-level `minResources` filter stricter than the subJob-level one. By reading (not run), the Job controller produces this for elastic jobs with unequal task sizes: it sums the first `minAvailable` tasks by priority, while the subJob filter sums the smallest.

**Suggested fix:** Either rank job-level candidates only when the subJob cannot go narrower (subJob not hard, or the tier is the narrowest). A scratch patch doing this gave 0 placement differences in 3000 scenarios and the package tests pass, but it gives up job-level early stop for zone-tier candidates. Or keep the behaviour, have it approved (design §4.3.6 requires approval for placement-changing job-level ranking), and correct the comment, doc line 146 and the commit message, with a pinning test.

## Issue 2: A SubGroup with running tasks can be split across racks (network-topology-aware tie bonus)
**File:** `rank_verify.go:84-109`, docs lines 146 and 151-153
**Severity:** should-fix
**Problem:** The plugin adds its "tasks already here" bonus only among candidates tied at the highest binpack score. The old search scores the candidates that fit; the ranked search scores all candidates of the tier. When the fullest candidate fails its trial, the bonus is never applied to the tied candidates below it.
**Evidence:** 4 racks in one zone, a SubGroup with one running pod in rack-1 and one pending pod, rack-0 as full as rack-1, rack-2 fullest and tainted. Over 16 job names, try-all puts the pending pod in rack-1 16/16 times; rank-verify 9/16, rack-0 otherwise. The doc mentions plugins whose score depends on the other candidates but not that the in-tree plugin is one. No test pins scoring together: a mutant that scores subJob candidates one by one survives.
**Suggested fix:** Re-rank the untried candidates after each failed trial. A scratch patch gave 16/16 and no new differences in 3000 scenarios; by my argument (not a test) the returned score can still differ when a tied candidate fails. Otherwise document it as a known difference and add a test.

## Issue 3: The failure path is about 2.3× slower for large gangs
**File:** `rank_verify.go:318-355` (`newTrialDiagnosis`, `begin`, `observeTransactions`), `rank_verify.go:115-130`
**Severity:** should-fix (at least measure and record it)
**Problem:** Each trial walks every task of the unit twice, at both the job and subJob level. Separately, job-level ranking makes one scorer call per candidate, and the plugin re-sums all task requests on each call; the old search never scores a tier in which nothing fits.
**Evidence:** Timed in a plain unit test (not `-bench`, noisy), 64 racks × 4 nodes, every node rejects the first task:

| Tasks | Try-all | Rank-verify | Rank-verify with the diagnosis task list emptied |
|---|---|---|---|
| 100 | 4–5 ms | 6–7 ms | 5 ms |
| 1000 | 17–19 ms | 39–42 ms | 25 ms |
| 4000 | 42–45 ms | 102–107 ms | 82 ms |

The success path for an elastic job placed one task per round showed no regression (400 tasks: 117 vs 114 ms).
**Suggested fix:** Have the diagnosis look only at tasks the trial touched (for example, the trial returns the tasks it discarded). Add a large-gang failing workload to the benchmarks and state the cost in the docs.

## Issue 4: Important ranked-path behaviours have no test
**File:** `rank_verify_test.go`, `allocate_test.go`
**Severity:** should-fix
**Problem:** I ran 29 mutants of my own against the whole package with `-timeout 90s`: 14 killed, 15 survived.

| Survivor | Site | What is unpinned |
|---|---|---|
| SubJob-level early stop does not mark the job uncacheable | `rank_verify.go:193-194` | The cache-safety call at subJob level; only the job-level call is tested |
| SubGroup job with a default subJob is ranked at job level | `allocate.go:527` | The `!job.ContainsSubJobPolicy()` guard |
| Ranking error tries the next tier | `allocate.go:750-753` | Scorer error path (uncovered at both levels) |
| Non-hard topology treated as reachable | `allocate.go:918-920` | The extracted reachability rule for non-hard units |
| SubJob candidates scored one by one | `rank_verify.go:93` | See Issue 2 |
| Tie order of a subJob keyed on the job | `rank_verify.go:107` | SubJob tie unit matches the old search |
| Diagnosis captures every subJob's fit errors / skips the reset / skips `JobFitErrors` | `rank_verify.go:366`, `418`, `430` | SubJob-level restore details |
| Only the first statement of a job-level trial merged | `rank_verify.go:261` | Trials with several statements |
| `keepWinner` clears every task / only Allocated; either call removed alone | `rank_verify.go:395`, `195`, `259` | See the `keepWinner` section |
| Placement never restored after a subJob trial | `rank_verify.go:185` | Equivalent (consistent with M22) |

- Dropping either worksheet take-over (`rank_verify.go:196`, `262`) is caught only by the 90 s timeout, as a livelock.
- Nothing tests nomination with the option on, a -Inf/NaN score inside a real search, or the discard at `rank_verify.go:251`.
- `evidence/p3b` is stale for this head: the M26/M27 patterns no longer match the code, and `mutation-check.log` (21:04) has no M28 result.

**Suggested fix:** Add cases for the first four rows at least, and regenerate the mutation evidence on `5fd064104`.

## Issue 5: User guide statements that the code does not bear out
**File:** `docs/user-guide/how_to_configure_scheduler.md:146-162`
**Severity:** should-fix
**Problem:**
- Line 146, "the chosen HyperNode is the same": false in Issues 1 and 2.
- Line 149, "sees only the allocation that is kept": better-scored candidates that fail are still allocated and released, and a job with SubGroups is still discarded and replayed at job level.
- Line 151, "together with the other candidates of its tier": job-level candidates are scored one call each.
- Line 154, "the reasons reported on the PodGroup … are the same": holds for pods. For failed SubGroup jobs the PodGroup message named a different task in 5 of 1017 failed jobs, because the old search left a stale fit error on a SubGroup that was in fact placed.
- Line 161, "a job that is placed in part is not cached": a SubGroup job with nothing placed can also be kept out (10 of 139 in my sample).

**Suggested fix:** Correct these, and add what a third-party HyperNodeOrder plugin must know: it is now called before trials, including in tiers where nothing fits; an error aborts the search there; -Inf/NaN candidates are never tried.

## Issue 6: Commit message of `ad0127a60` is behind the code
**File:** commit `ad0127a60`
**Severity:** nit
**Problem:** The message is word-for-word that of `2636098c9`. It omits `keepWinner` and the pipelined-message difference, the single-candidate scoring skip, and the moved log line with its optional `score` key. Its "as before" claims need the exceptions from Issues 1 and 2.
**Suggested fix:** Update the message.

## Smaller items
- **nit**, `allocate.go:696`: `allocateForSubJob` is now called only from tests.
- **nit**, `hypernode_search_benchmark_test.go:255`: the comment for `TestAllocateWithHyperNodeSearch` now sits above the `searchBenchTestCase` type.
- **nit**, `rank_verify_test.go:278`: the only assertion is inside a loop behind `continue`, so it is vacuous if the task name ever changes.
- **nit**, `rank_verify.go:160-163` vs `134-139`: an unscored single candidate bypasses the -Inf/NaN rule. Dropped candidates leave no rejection and do not set the uncacheable mark. The old search aborts when its only fitting candidates score -Inf; the new one moves to the next tier.
- **suggestion**: the uncacheable mark lasts the whole session. By reading, it could be cleared when a later search of the same job tries every candidate and fails; the reasoning is subtle and I did not test it.

## Judgement of `keepWinner` (change 1)
- **Clearing is right.** In 3000 scenarios, 0 of 728 tasks left Allocated or Pipelined keep a last transaction with the option on; with it off, 369 of 729 do. This includes jobs with SubGroups.
- **The status condition is right.** A kept trial can only leave Allocated or Pipelined; committed tasks are Binding and already cleared. A task in scope that is currently placed and still has a last transaction is stale by definition, so there is nothing it must not clear.
- **Scope is safe.** SubJob scope touches only that subJob's tasks. In mixed mode the job-level loop saves clones after the clear and its later discard writes a fresh last transaction, so what a failed job-level search leaves is unchanged.
- **Stale state it leaves:** leftover Pending tasks of SubGroup jobs still name nodes of other job-level candidates (64 of 972 leftover tasks, 74 with the option off). For jobs without SubGroups I saw 0.
- **Test gaps:** the new test's Pipelined task was never placed in a discarded trial, and the job has no SubGroups, so the "only Allocated", "clear everything" and single-call mutants survive. The job-level call looks redundant today; it is harmless.

## Verified as correct
- **Off path:** placements, messages, fit errors, callback counts and cache records are byte-identical between `fa79214a6` and `5fd064104` over 3000 random scenarios; reading agrees. The moved log line keeps its position and keys.
- **Cache rule:** over 6009 jobs, all 655 records present in both modes are identical, and the option never caches on a narrower record. 164 jobs are recorded only with the option off; 2 only with it on, both from Issue 1.
- **Failed searches:** 1012 of 1017 failed jobs leave identical state; the 5 differences are the SubGroup case in Issue 5.
- **Tests:** new and changed tests pass with `-race -shuffle=on -count=10`.
- **Commits:** all four build and vet, and all carry both trailers; the allocate and framework tests pass at `4468e8887`, `18e559a56` and `5fd064104`.
- **Author's equivalent mutants:** M22 is truly equivalent. M19 is equivalent only while JobReady/JobPipelined are functions of session state; the extender's remote `jobReadyVerb` can break that, so keeping the discard is right.
- **By reading:** mixed mode, `Statement.Merge`, nil-set safety in `reconcileUnschedulableCache`, tier-by-tier search and the `needScore` threading.

<!-- Pass 2 of the subagent p3b-code-review, on fa79214a6..89344c351. Saved verbatim by the coordinator. -->

# Pass 2 review of `fa79214a6..89344c351`

Issue 1 is fixed and I found no hole in the restriction. One should-fix remains: the `network-topology-aware` exception is wider than the user guide and draft commit message say, because it can move a whole job with SubGroups to another HyperNode. I also disagree that the "non-hard reachable" mutant is unreachable.

Everything was run in my own detached worktrees at `89344c351` and `fa79214a6`; I did not read or run anything in `/tmp/vc015-gates` or `volcano-015`. No `-bench` was run, so the benchmark figures in the draft are unchecked. `mutation-check.log` was empty when I looked, so I reviewed `mutations.json` only.

## A. Status of the pass-1 issues

| # | Status | Evidence |
|---|---|---|
| 1 Job-level rank vs. where the subJob lands | Fixed | Ran: the two seeds that differed now agree; my reproducer gives `zone-0-rack-0-node-0` in both modes; 0 placement differences in 12,000 generator-1 scenarios. |
| 2 Tie bonus | Unchanged, as decided | Ran: my reproducer still gives 16/16 vs 9/16. The description is too narrow; see Issue A. |
| 3 Failure path for large gangs | Partly | Ran: 1.3–1.5× / 1.8× / 2.2× at 100 / 1000 / 4000 tasks, down from 1.5× / 2.3× / 2.4×. See section D. |
| 4 Tests | Fixed, except one mutant | 11 of my 15 survivors are now killed; 3 are equivalent; 1 is reachable (Issue B). |
| 5 Docs | Mostly fixed | Remaining inaccuracies are in Issues A, C and D. |
| 6 Commit message | Draft is mostly accurate | Remaining points are in Issues A, C, D and E. |
| Smaller items | Fixed | Read: `allocateForSubJob` is the real function again, the comment is moved, the leftover assertion requires the task. The session-long uncacheable mark is unchanged, as noted. |

## Issue A: The tie-bonus exception can move a job with SubGroups to another HyperNode
**File:** `rank_verify.go:113` (score returned at `:293`, summed at `allocate.go:682`); user guide lines 155–162; draft commit message lines 37–44
**Severity:** should-fix (text, a pinning test, and the pending question to the user)
**Problem:** The text describes one direction only: the preference is lost and a SubGroup lands in another equally full rack. The opposite also happens. When a SubGroup is searched again after some of its pods were placed in the same job-level trial, try-all scores the one rack it fits alone, so no bonus applies. The ranked search scores it together with racks it does not fit; they tie at resource score 0, so the bonus applies. The SubGroup's score rises, the sum for the job changes, and the job-level loop picks another HyperNode.
**Evidence (ran):**
- 3 placement differences in 12,000 generator-2 scenarios, all this cause; 0 in generator 1.
- Standalone reproducer: zones of 3, 2 and 3 racks, one 8-CPU node per rack. Job `j0` is hard at zone tier with 2 SubGroups (size 2, 4 pods each, hard at rack tier), 2 pods outside the SubGroups, 2 CPU per pod, `minMember` 6. CPUs in use: `zone-0-rack-0` 6, `zone-1-rack-0` 3, `zone-2-rack-0` 5, `zone-2-rack-1` 5, `zone-2-rack-2` 3.
- Try-all places it in zone-0 (7 pods over the session); rank-verify in zone-1 (6 pods).
- In the trace, zone-1 sums to 140.6 with try-all and 190.6 ranked, against 187.5 for zone-0. The difference is the second search of the default subJob: `{rack-0: 0}` alone versus `rack-0=50, rack-1=0` together.

**Suggested fix:** State in the guide and commit message that the preference can be gained as well as lost, and that for a job with SubGroups this can change the job's HyperNode. Add a row to `TestAllocateRankVerifyTiedRacks`. When asking the user about re-ranking, note that by my reading it would not remove this variant: no trial fails before the winner, so nothing is re-ranked. Making the preference a separate sort key (design §4.3.4) would.

## Issue B: The "non-hard counts as reachable" mutant is reachable in-tree
**File:** `allocate.go:911`
**Severity:** should-fix (one test row)
**Problem:** A job with a PodGroup anti-affinity and no network topology goes through `allocateForJob` with `hard=false` and every HyperNode as a candidate.
**Evidence (ran):** A job with a preferred anti-affinity, 2 racks, one blocked and one schedulable task, cache gate on. Unmutated: recorded in both modes, with node keys for the chosen rack only. With the mutant: try-all records both racks; rank-verify does not record the job. Coverage confirms no in-tree test executes the line.
**Suggested fix:** Add this as a row next to `TestAllocateTopologyRejectionsRespectHighestAllowedTier`.

## Issue C: With a nomination the chosen HyperNode differs, not only the nodes
**File:** `allocate.go:723`, `:1047`; user guide lines 146 and 177–178; draft lines 37 and 61–63
**Severity:** nit
**Problem:** The fast path returns score 0. Try-all therefore prefers any other candidate that fits; the ranked search keeps the nominated one when it ranks first. "The one exception" and "one difference in the choice remains" are not accurate.
**Evidence (ran):** 2 racks, job hard at rack tier, nominated to `rack-0`, which is first by name and the fuller rack. Option off places it in `rack-1`; option on in `rack-0`. Nominated to `rack-1`, both place it in `rack-0`. No in-tree test covers a nomination through `allocateForJob`.
**Suggested fix:** Say so in both texts and add a test.

## Issue D: Remaining statements the runs do not bear out
**File:** user guide lines 168–176; draft lines 52–57
**Severity:** nit
**Evidence (ran, 24,000 scenarios):**
- Line 168, "the reasons reported on its pods are the same": 4 of 7,392 failed jobs differ on pod messages. These are surplus pods of a SubGroup that was placed before the job failed; they report the node reasons of the kept trial. Another 99 differ on the PodGroup message only, as documented.
- Lines 172–176 (draft 55–57), leftover pods report the chosen HyperNode: this does not hold when the tier was tried all. In one case the leftover pod still names a node of the other zone, as with the option off.
- Not mentioned anywhere: `keepJobWinner` changes the count in gang's Unschedulable condition for a waiting job with a leftover pod, from "0/4 tasks in gang unschedulable" to "1/4" (3 jobs). The new count is minAvailable minus ready, which is the more sensible one.
- Line 170, "somewhat longer": I measured 1.3–2.2× on my shape (section D).

**Suggested fix:** Adjust the four statements.

## Issue E: Small points in the code and the mutant list
**Severity:** nit
- `rank_verify.go:490-492` and `504-506`: `captured` is always true after a failed layer, since no candidate is dropped any more. The two returns are dead and uncovered.
- M51's reason is wrong. A job-level trial can have two statements when the job only waits: the subJob returns pipelined, is pushed back, and is searched again. By reading `NeedContinueAllocating`, such a trial cannot end ready, so its statement is never committed and the mutant has no visible effect. The "equivalent" label holds; the reason should say this.
- `rank_verify.go:147-150`: the job's score in a candidate is the sum over every time its subJob is searched there, not one score. I saw no placement difference from this.

## Judgement of the changed code

**`untriedHyperNodeInside` + `unfitLayers` (read, plus mutants and differential).** I found no hole. The argument is an induction over tiers:
- A leaf candidate of a ranked layer has itself as its only inner candidate, and that one is unscored, so its failure is a pure fit failure.
- For a wider candidate, every smaller HyperNode inside is in the unfit set, fails again, and leaves only the unscored candidate itself.
- An inner layer that falls back cannot lose a fitting candidate to scoring, because nothing smaller fits.
- A nomination that succeeds without making the job ready has placed every pending task, so the normal search cannot do better.
- Soft mode (converted to hard at the top tier), jobs with running tasks, and pipelined trials follow the same paths.

It relies on a trial in the same HyperNode being repeatable. That breaks only with random node ties (tie-break off), node sampling above 100 nodes, or a readiness plugin that is not a function of session state, such as the extender.

**`trialDiagnosis`.** Correct by reading; every discard creates a fresh pointer, so `seen` cannot match by accident. The nil receiver is guarded at all four entry points. Mutants on `seen`, on the name comparison and on the two-candidate threshold are all killed.

**`keepJobWinner`.** Correct. Ran: 0 of 6,357 tasks left Allocated or Pipelined keep a last transaction with the option on. The only other reader of `LastTransaction` is gang's count at session close (Issue D).

**`needScore` rule.** Correct. Relaxing it to any single candidate survives as a mutant, but by reading it has no effect on outcomes: such a candidate is already known not to fit.

## B. Random differential on `89344c351`

Generator 1 is the pass-1 generator. Generator 2 adds running pods, anti-affinity without topology, inflated `minResources`, and SubGroup jobs with pods outside the SubGroups. Deterministic tie-break on both sides.

| | Generator 1 | Generator 2 |
|---|---|---|
| Scenarios | 12,000 | 12,000 |
| Placement differences | 0 | 3, all Issue A |
| Failed jobs differing | 29 of 4,163 | 74 of 3,229 |
| Cache records present in both modes | 2,631, all identical | 3,650, all identical |
| Recorded only with the option off | 606 | 1,193 |
| Recorded only with the option on, or narrower | 0 | 0 |

All differing failed jobs have SubGroups.

Option-off equivalence against `fa79214a6`: 3,000 scenarios per generator, byte-identical. The dumps now also include last transactions and gang's PodGroup conditions.

## C. Mutants on `89344c351`

Whole package, `-timeout 240s`.

| Mutant (pass-1 survivor, adapted) | Result |
|---|---|
| SubJob-level early stop does not mark uncacheable | killed by `TestAllocateRankVerifyUntriedRacksOfSubGroup` |
| Diagnosis captures every subJob's fit errors | survives; equivalent (your M48, I agree) |
| Restore skips the subJob reset | killed |
| SubJob candidates scored one by one | killed by `TestAllocateRankVerifyTiedRacks` |
| SubJob tie order keyed on the job | killed by `TestAllocateRankVerifyTiedRacks` |
| SubGroup job with a default subJob ranked at job level | killed by `TestAllocateRankVerifyLayers` |
| Restore skips `JobFitErrors` | killed |
| Placement never restored after a subJob trial | survives; equivalent |
| Only the first statement merged | survives; equivalent in effect (your M51, see Issue E) |
| Unscorable layer skipped instead of tried all (subJob, and a job-level twin) | both killed |
| Non-hard counts as reachable | survives; reachable (Issue B) |
| `keepSubJobWinner` clears everything / only Allocated; either keep call removed | all four killed |

I added 12 mutants on the new code: 10 killed, 2 survive. The survivors are the relaxed `needScore` rule above, and applying the min-resource filter inside `untriedHyperNodeInside` for jobs with running tasks. By reading, neither changes an outcome.

## D. Large-gang failure case

64 racks × 4 nodes, every node rejects the first task. Timed unit test, best of 3, three repetitions.

| Tasks | Option off | Option on, pass 1 | Option on, now | Now, diagnosis disabled |
|---|---|---|---|---|
| 100 | 3.4–4.2 ms | 6–7 ms | 5.1–5.7 ms | 5.4–5.5 ms |
| 1000 | 15.6–17.7 ms | 39–42 ms | 29.1–30.6 ms | 23.6–23.9 ms |
| 4000 | 40.1–43.8 ms | 102–107 ms | 88.7–97.8 ms | 79.5–83.4 ms |

What remains is almost entirely the per-candidate scoring call, as you say. My racks are small (4 nodes), so scoring weighs more than in your 128-node-per-rack benchmark row.

## E. Texts against the code

- **User guide:** every sentence of lines 144–181 matches the code except those in Issues A, C and D. I checked line 172 specifically: the PodGroup phase stays Inqueue in the session that binds, so the Unschedulable event does carry the fit error text.
- **Draft feat message:** accurate except the same points. The benchmark table is unchecked.
- **Draft docs message:** accurate, apart from "the one case" (Issues A and C).

## Verified as correct

- **Ran:** new and changed tests pass with `-race -shuffle=on -count=10`; the full allocate and framework packages pass; `go vet` and `gofmt` are clean.
- **Read:** `802821cbe` and `89344c351` differ only in the docs file, and both carry both trailers. The framework and conf packages are unchanged since pass 1.
- **Read:** the equivalence reasons for M19 (with the extender caveat), M22, M40, M47 and M48 hold.

## Cleanup

My two worktrees were removed with `git worktree remove`, and `/tmp/vc015-review-p3b` is deleted. `git worktree list` shows only `volcano`, `volcano-015`, `/tmp/vc015-base` and `/tmp/vc015-gates`. I changed no file in any repository or task folder.

<!-- Pass 3 of the subagent p3b-code-review, on fa79214a6..8827049b4. Saved verbatim by the coordinator (findings and status; the sections on what it ran are summarised in PROPOSAL_COMMIT.md §6.4). -->

# Pass 3 review of `fa79214a6..8827049b4`

No must-fix or should-fix findings. A–E are all resolved, the simplified `needScore` rule is sound, and the reduced differential shows no regression. Five nits remain: four on wording and one on a test.

## Findings (all nits)

1. **PodGroup message can still name a pod of a placed SubGroup** (guide lines 174-176; commit `ab25f3d4d`, last bullet of "What else is observable"). "No longer names such a pod" is too strong: the message can name a surplus pod of the placed SubGroup, carrying the kept trial's fit error (pass 2, generator 2 seed 1528). Suggested: "no longer names a pod that was placed with its SubGroup".
2. **Nomination is dropped beyond the session** (guide lines 185-186). The HyperNode nomination is gone for later sessions too: `invalidateSubJobNomination` clears it and `updateJobInfo` writes the cleared value back to the scheduler cache. Suggested: "is dropped, as before".
3. **Two commit-message bullets lack the "ranked tier" qualifier.** The last-transaction statements hold only in a tier that was ranked; with scorer anomalies (generator 3), 10 of 413 placed or pipelined tasks carried a last transaction with the option on, all in fallback tiers.
4. **Nomination test does not separate "best-scored" from "first by name"**: in both rows the best-scored rack is also the first by name; a mutant that orders the job-level rank by name passes this test (it is killed by two other tests). Suggested: a row with the occupants in rack 1 and the nomination to rack 1.
5. **Comment on the new cache row states the wrong reason**: it rests on the existing rule that a unit without hard topology cannot be held to candidates later (`candidateStaysReachable`), not on a property of the ranked search.

## Status of A–E

A: text and test fixed, code unchanged by decision. B: fixed (mutant killed). C: fixed. D: fixed, one residue (nit 1). E: fixed.

## The simplified rule `!needScore && len(hyperNodes) == 1`

Sound. `needScore` is false only under a caller that ranked `hyperNodeForJob`; a single inner candidate is then that HyperNode or a member of a layer that was ranked and failed. The -Inf row is unaffected: a layer with a -Inf candidate is never ranked, so `needScore` stays true throughout that search. Option-on dumps of `89344c351` and `8827049b4` are identical except for the scoring-call count, which is one lower in 23 / 31 / 20 scenarios of generators 1 / 2 / 3. Both mutants of the rule are killed.

## Reduced differential (ran, 2,000 scenarios per generator, deterministic tie-break on both sides)

- Option off against `fa79214a6`: byte-identical for generators 1 and 2 (placements, allocated HyperNodes, fit errors, last transactions, pod reasons and messages, callback counts, PodGroup conditions, cache records).
- Option on against off, placements: generator 1: 0 of 2,000; generator 2: 0 of 2,000; generator 3 (generator 2 plus a scorer giving -Inf/NaN or failing): 6, all from a scorer that returns -Inf/NaN for a HyperNode only when asked about it alone (no in-tree plugin behaves this way); without those anomalies 0.
- The Issue A variant occurred 3 times in 12,000 scenarios in pass 2, so 0 in 2,000 does not mean it is gone; the new test row pins it.
- Failed jobs whose reported state differs: 3 of 689 and 16 of 558, all jobs with SubGroups. Cache records present in both modes are identical (429 and 580); recorded only with the option off: 111 and 207; none narrower with the option on. The gang count differs for 1 job.
- Tests: the allocate and framework packages pass; new and changed tests pass with `-race -shuffle=on -count=5`; `go vet` and `gofmt` clean. Five targeted mutants, all killed.

## Not verified by the reviewer

The benchmark table (no `-bench` run); "not even" for the map-iteration choice (accepted by reading); the V(4) log output; `mutation-check.log` for the final head.

## Cleanup

Its three worktrees removed with `git worktree remove`; `/tmp/vc015-review-p3b` deleted; no file changed in any repository or task folder.

<!-- Pass 4 of the subagent p3b-code-review, on git diff 8827049b4 3709b7ba2. Saved verbatim by the coordinator. -->

# Pass 4 review of `git diff 8827049b4 3709b7ba2`

All six items are resolved, and nothing in this diff is wrong or newly inaccurate. One optional wording remark on the item 5 comment is below.

**Scope (ran):** the non-test source of `f61608c62` is identical to `ab25f3d4d`; only `rank_verify_test.go` differs between the two feat commits. The docs commit touches only the guide and its message is unchanged. Both commits carry `Co-authored-by: Copilot` and `Signed-off-by`. The pass-3 differential and source-mutant results therefore still hold.

1. **Resolved (read).** The guide (lines 173-177) now says the leftover pods of the placed SubGroup report the reasons of its HyperNode, and that the PodGroup message "no longer names a pod that was placed with it". The commit message says "a task that was placed with that subJob". Both match the code: the fit errors of the kept trial cover only tasks it did not place, so the message can name a leftover pod and never a placed one.
2. **Resolved (read).** The guide (lines 185-186) now reads "is dropped, as before", which matches the cleared nomination being written back to the scheduler cache.
3. **Resolved (read).** The two last-transaction bullets now read "In a tier that was ranked, …" and "… is placed in such a tier, …". The rest of the message is unchanged from pass 3.
4. **Resolved (ran).** The new row "nominated to the best-scored rack, which is the last one by name" passes. My by-name mutant of the job-level rank fails exactly that row with `rankVerify=true` (expected `zone-0-rack-1` / `zone-0-rack-1-node-1`, got `zone-0-rack-0` / `zone-0-rack-0-node-1`); the other five subtests pass under the mutant. Asserting the node only where `wantNominated` is true loses nothing in the first two rows, since the rack assertion already excludes the nominated node there.
5. **Resolved (read).** The comment now gives the rule that decides which rejections are recorded as the reason, which is what the code does (`candidateStaysReachable` returns false without a hard topology).
   - Optional: the clause "Later searches of such a job are not held to the HyperNodes around the rack it is placed in, so … the rack that was not tried is not one the job can still use" reads as a non sequitur. Such a job can in fact be placed in that rack later; the rule simply counts other candidates only under a hard topology.
   - A tighter wording: "The rule that decides which rejections are recorded counts another candidate only under a hard topology; this job has none, so the untried rack does not count and the job is recorded, as with the search that tries all."
6. **Resolved (read).** The guide (lines 171-172) now reads "the pods are allocated again in the chosen HyperNode, with what that means for a plugin that keeps state per allocation, and reasons are reported as without the argument". That matches the code: a tier that falls back runs the old discard-and-replay loop. The sentence no longer promises the same plugin state as with the option off. I did not reproduce the ResourceClaim case myself.

**Tests (ran on `3709b7ba2`):** `TestAllocateRankVerifyNomination` and `TestAllocateRankVerifyUnschedulableJobCache` pass with `-count=5 -race -shuffle=on`; `gofmt -l` on the package is clean.

**Not checked:** the benchmark table. At `f61608c62` it still shows the earlier numbers, and I ran no `-bench`, so the new figures are unverified by me.

**Cleanup:** my worktree is removed with `git worktree remove` and `/tmp/vc015-review-p3b` is deleted. `git status --short` in `volcano` prints nothing, and `git worktree list` shows only `volcano`, `volcano-015`, `/tmp/vc015-base` and `/tmp/vc015-gates`. I did not read or run anything in `volcano-015` or `/tmp/vc015-gates`, and changed no file in any repository or task folder.
