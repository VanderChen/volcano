import json, pathlib, sys
# gen_p5.py <mutations-p5.json> <worktree>: writes the mutations of the code of P5 and checks that every old text occurs once.
A = "pkg/scheduler/actions/allocate/allocate.go"
D = "pkg/scheduler/actions/allocate/decision_record.go"
R = "pkg/scheduler/actions/allocate/rank_verify.go"
FB = "pkg/scheduler/actions/allocate/fit_bound.go"
O = "pkg/scheduler/actions/allocate/order_retry.go"
J = "pkg/scheduler/api/job_info.go"
U = "pkg/scheduler/api/unschedule_info.go"
C = "pkg/scheduler/cache/cache.go"
M = "pkg/scheduler/metrics/hypernode_search.go"
API = dict(package="./pkg/scheduler/api/", pattern="TestJobInfoFitError|TestTaskSchedulingReason")
MET = dict(package="./pkg/scheduler/metrics/", pattern="TestRegisterHyperNodeSearchDecision")
m = []
def add(name, file, old, new, **extra):
    m.append(dict(name=name, file=file, old=old, new=new, **extra))

# allocate.go: the argument
add("A1 the argument of the record is not read", A, "\targuments.GetBool(&options.decisionRecord, conf.EnableHyperNodeDecisionRecordKey)\n", "")
add("A2 the record is on without the rank of HyperNodes", A, "\tignored = options.decisionRecord && !options.rankVerify\n", "\tignored = false\n")
add("A3 the record is ignored with the rank of HyperNodes", A, "\tignored = options.decisionRecord && !options.rankVerify\n", "\tignored = options.decisionRecord\n")
add("A4 the warning is logged in every session", A, "\t\tif !alloc.decisionRecordIgnored {\n", "\t\tif true {\n")
add("A5 the warning is never logged", A, "\t\tif !alloc.decisionRecordIgnored {\n", "\t\tif false {\n")
add("A6 the action forgets that it warned", A, "\talloc.decisionRecordIgnored = ignored\n", "")
add("A7 the warning names the other argument that needs the rank", A,
    "\t\t\t\tconf.EnableHyperNodeDecisionRecordKey, alloc.Name(), conf.EnableHyperNodeRankVerifyKey)", "\t\t\t\tconf.EnableSubGroupJobRankVerifyKey, alloc.Name(), conf.EnableHyperNodeRankVerifyKey)")
add("A8 the record of a session is kept for the next one", A, "\talloc.decisions = alloc.newDecisionRecords()\n",
    "\tif alloc.decisions == nil {\n\t\talloc.decisions = alloc.newDecisionRecords()\n\t}\n")
# allocate.go: the search of a job
add("A9 the search of a job is not recorded", A, "\talloc.beginJobDecision(job, hyperNodeGradients, gradientStats, resourceStats)\n", "")
add("A10 the record of a job is not finished", A, "\tdefer func() { alloc.finishJobDecision(job, placed != nil) }()\n", "")
add("A11 every search of a job ends as one that placed it", A, "\tdefer func() { alloc.finishJobDecision(job, placed != nil) }()\n", "\tdefer func() { alloc.finishJobDecision(job, true) }()\n")
add("A12 every search of a job ends as one that did not place it", A, "\tdefer func() { alloc.finishJobDecision(job, placed != nil) }()\n", "\tdefer func() { alloc.finishJobDecision(job, false) }()\n")
add("A13 the ranked candidates of a job are taken to carry no score", A, "alloc.decisions.layer(ranked, nil, rankJobCandidates || len(ranked) > 1)", "alloc.decisions.layer(ranked, nil, false)")
add("A14 a single ranked candidate of a job with SubGroups is taken to carry a score (equivalent: a score of zero is logged for the only candidate, which no test of a job with SubGroups and one zone reads)", A,
    "alloc.decisions.layer(ranked, nil, rankJobCandidates || len(ranked) > 1)", "alloc.decisions.layer(ranked, nil, true)", uncovered=True)
add("A15 a ranked layer of a job is not closed", A, "\t\t\talloc.decisions.closeJobLayer(job.UID, verdicts)\n\t\t\tif stmt != nil {\n", "\t\t\tif stmt != nil {\n")
add("A16 a trial of a layer that is tried as a whole and places nothing gets no verdict", A,
    "\t\t\t\tretryNotes.failedTrial(hyperNode, trial)\n\t\t\t\talloc.decisions.failedTrial(job, verdicts, place)\n\t\t\t\tcontinue // skip recording this empty solution\n",
    "\t\t\t\tretryNotes.failedTrial(hyperNode, trial)\n\t\t\t\tcontinue // skip recording this empty solution\n")
add("A17 a trial of a layer that is tried as a whole and leaves the job unready gets no verdict", A,
    "\t\t\t\tretryNotes.failedTrial(hyperNode, trial)\n\t\t\t\talloc.decisions.failedTrial(job, verdicts, place)\n\t\t\t}\n",
    "\t\t\t\tretryNotes.failedTrial(hyperNode, trial)\n\t\t\t}\n")
add("A18 a candidate the job fits in a layer that is tried as a whole gets no verdict", A, "\t\t\t\tverdicts.set(place, verdictPassedOver, passedOverForAnother)\n", "")
add("A19 a layer of a job that is tried as a whole and fits nothing is not closed", A,
    "\t\tif len(subJobsAllocationScores) == 0 {\n\t\t\talloc.decisions.closeJobLayer(job.UID, verdicts)\n", "\t\tif len(subJobsAllocationScores) == 0 {\n")
add("A20 the layer is not closed when no best HyperNode is found for the job (not covered: the scores of the trials of a job that fits are those of its subJobs, which are not placed with a score that cannot be used, so the choice among them does not fail in a test)", A,
    "\t\tif err != nil {\n\t\t\talloc.decisions.closeJobLayer(job.UID, verdicts)\n\t\t\tklog.ErrorS(err, \"Cannot find best hyper node for job\"",
    "\t\tif err != nil {\n\t\t\tklog.ErrorS(err, \"Cannot find best hyper node for job\"", uncovered=True)
add("A21 the layer is not closed when the trial of the best HyperNode cannot be replayed for the job (not covered: no test makes the replay of a trial fail)", A,
    "\t\t\talloc.decisions.closeJobLayer(job.UID, verdicts)\n\t\t\tklog.ErrorS(err, \"Failed to recover operations\", \"job\"",
    "\t\t\tklog.ErrorS(err, \"Failed to recover operations\", \"job\"", uncovered=True)
add("A22 the winner of a layer that is tried as a whole is not noted", A, "\t\tverdicts.selectedByName(bestHyperNode, subJobsAllocationScores[bestHyperNode])\n", "")
add("A23 a layer of a job that is tried as a whole is not closed after its winner", A,
    "\t\tverdicts.selectedByName(bestHyperNode, subJobsAllocationScores[bestHyperNode])\n\t\talloc.decisions.closeJobLayer(job.UID, verdicts)\n",
    "\t\tverdicts.selectedByName(bestHyperNode, subJobsAllocationScores[bestHyperNode])\n")
add("A24 a trial of a job does not begin anew in the record", A, "\talloc.decisions.beginTrial(job.UID)\n", "")
add("A25 a subJob that is placed by its nomination does not count as tried", A,
    "\t\t\talloc.decisions.noteVerified(job.UID)\n\t\t\treturn stmt, score\n", "\t\t\treturn stmt, score\n")
add("A26 the search of a subJob is not recorded", A, "\tsearch := alloc.decisions.beginSubJobSearch(subJob, hyperNodeForJob, hyperNodeGradients)\n", "\tvar search *subJobSearch\n")
add("A27 the record of the search of a subJob is not ended", A, "\tdefer search.end()\n", "")
add("A28 a subJob without a HyperNode left does not count as left out", A, "\t\talloc.decisions.noteWithoutCandidates(subJob, resourceStats)\n", "")
add("A29 a ranked layer of a subJob is not closed", A, "\t\t\t\tsearch.closeSubJobLayer(verdicts)\n\t\t\t\tif stmt != nil {\n", "\t\t\t\tif stmt != nil {\n")
add("A30 a candidate a subJob fits in a layer that is tried as a whole gets no verdict", A, "\t\t\t\tsearch.fits(verdicts, place, false)\n", "")
add("A31 a candidate a subJob does not fit in a layer that is tried as a whole gets no verdict", A, "\t\t\t\tsearch.failedTrial(job, verdicts, place, trial)\n\t\t\t}\n\t\t\trestoreHyperNodePlacement", "\t\t\t}\n\t\t\trestoreHyperNodePlacement")
add("A32 a layer of a subJob that is tried as a whole and fits nothing is not closed", A,
    "\t\tif len(stmtBackup) == 0 {\n\t\t\tsearch.closeSubJobLayer(verdicts)\n", "\t\tif len(stmtBackup) == 0 {\n")
add("A33 the layer is not closed when no best HyperNode is found for the subJob", A,
    "\t\t\tsearch.closeSubJobLayer(verdicts)\n\t\t\tklog.ErrorS(err, \"Cannot find best hyper node for subJob\"", "\t\t\tklog.ErrorS(err, \"Cannot find best hyper node for subJob\"")
add("A34 the layer is not closed when the trial of the best HyperNode cannot be replayed for the subJob (not covered: no test makes the replay of a trial fail)", A,
    "\t\t\tsearch.closeSubJobLayer(verdicts)\n\t\t\tklog.ErrorS(err, \"Failed to recover operations\", \"subJob\"", "\t\t\tklog.ErrorS(err, \"Failed to recover operations\", \"subJob\"", uncovered=True)
add("A35 the winner of a layer of a subJob that is tried as a whole is not noted", A, "\t\tverdicts.selectedByName(bestHyperNode, bestScore)\n", "")
add("A36 a layer of a subJob that is tried as a whole is not closed after its winner", A,
    "\t\tverdicts.selectedByName(bestHyperNode, bestScore)\n\t\tsearch.closeSubJobLayer(verdicts)\n", "\t\tverdicts.selectedByName(bestHyperNode, bestScore)\n")
add("A37 a trial of a subJob in a HyperNode does not count as tried", A, "\tif trial.worksheet != nil {\n\t\talloc.decisions.noteVerified(job.UID)\n\t}\n", "")
add("A38 a HyperNode the fit bound ruled out counts as tried", A, "\tif trial.worksheet != nil {\n\t\talloc.decisions.noteVerified(job.UID)\n\t}\n", "\talloc.decisions.noteVerified(job.UID)\n")
# fit_bound.go, order_retry.go
add("F1 a HyperNode the fit bound ruled out does not count as left out", FB, "\talloc.decisions.noteLeftOut(job.UID, message)\n", "")
add("O1 the ends of the retry are not noted", O, "\talloc.decisions.retryEnded(job.UID, hyperNode, retries, end)\n", "")
# rank_verify.go
add("R1 a ranked candidate a subJob does not fit gets no verdict", R, "\t\t\tsearch.failedTrial(job, verdicts, i, trial)\n", "")
add("R2 the ranked candidate a subJob is placed in is not noted", R, "\t\tsearch.fits(verdicts, i, true)\n", "")
add("R3 the ranked candidate a subJob is placed in is noted as one of several it fits", R, "\t\tsearch.fits(verdicts, i, true)\n", "\t\tsearch.fits(verdicts, i, false)\n")
add("R4 a ranked candidate a job does not fit gets no verdict", R,
    "\t\t\tdiscard(candidate, trial)\n\t\t\talloc.decisions.failedTrial(job, verdicts, i)\n", "\t\t\tdiscard(candidate, trial)\n")
add("R5 a candidate in which the job waits is not noted", R, "\t\t\tverdicts.set(i, verdictWaiting, \"\")\n", "")
add("R6 a candidate in which the job waits is noted as failed", R, "\t\t\tverdicts.set(i, verdictWaiting, \"\")\n", "\t\t\tverdicts.set(i, verdictFailedVerify, \"\")\n")
add("R7 the ranked candidate a job is placed in is not noted", R, "\t\tverdicts.selected(i)\n\t\treturn keep(candidate, trial, ranked[i+1:])\n", "\t\treturn keep(candidate, trial, ranked[i+1:])\n")
add("R8 the candidate a job waits in after all is not noted", R, "\t\t\tverdicts.selected(candidate.place)\n", "")
add("R9 the place of a candidate in which the job waits is that of the first candidate (not covered: the place is read when a candidate in which the job waits is tried a second time; in the tests that candidate is the first one of the layer, or the first one in which the job waits is selected)", R,
    "waitingCandidate{rankedHyperNode: candidate, nominations: before, place: i}", "waitingCandidate{rankedHyperNode: candidate, nominations: before, place: 0}", uncovered=True)
add("R10 a candidate in which the job waited and that fails when it is tried again keeps no verdict (not covered: the second trial of a candidate in which the job waits fails only when the first one placed tasks by a nomination that is gone; no test of the record has one)", R,
    "\t\tdiscard(candidate.rankedHyperNode, trial)\n\t\talloc.decisions.failedTrial(job, verdicts, candidate.place)\n", "\t\tdiscard(candidate.rankedHyperNode, trial)\n", uncovered=True)

# decision_record.go: verdicts and counts
add("D1 failed verification is named skipped by resources", D, "\tcase verdictFailedVerify:\n\t\treturn \"failed verification\"\n", "\tcase verdictFailedVerify:\n\t\treturn \"skipped by resources\"\n")
add("D2 skipped by resources is named failed verification", D, "\tcase verdictSkippedByResources:\n\t\treturn \"skipped by resources\"\n", "\tcase verdictSkippedByResources:\n\t\treturn \"failed verification\"\n")
add("D3 not selected is named not evaluated", D, "\tcase verdictPassedOver:\n\t\treturn \"not selected\"\n", "\tcase verdictPassedOver:\n\t\treturn \"not evaluated\"\n")
add("D4 a candidate that is not selected is counted as not evaluated", D, "\tcase verdictPassedOver:\n\t\tc.passedOver += candidates\n", "\tcase verdictPassedOver:\n\t\tc.notEvaluated += candidates\n")
add("D5 a candidate that was skipped is counted as failed", D, "\tcase verdictSkippedByResources:\n\t\tc.skippedByResources += candidates\n", "\tcase verdictSkippedByResources:\n\t\tc.failedVerify += candidates\n")
add("D6 the counts of the subJobs leave the skipped candidates out", D, "\tc.skippedByResources += other.skippedByResources\n", "")
add("D7 the total of the verdicts leaves the candidates out that were not selected", D, "\treturn c.selected + c.failedVerify + c.skippedByResources + c.notEvaluated + c.passedOver\n", "\treturn c.selected + c.failedVerify + c.skippedByResources + c.notEvaluated\n")
add("D8 the verdicts are listed with those not evaluated before those not selected", D,
    "\t\t{verdictPassedOver, c.passedOver},\n\t\t{verdictNotEvaluated, c.notEvaluated},\n", "\t\t{verdictNotEvaluated, c.notEvaluated},\n\t\t{verdictPassedOver, c.passedOver},\n")
add("D9 the verdicts are listed with those skipped before those that failed", D,
    "\t\t{verdictFailedVerify, c.failedVerify},\n\t\t{verdictSkippedByResources, c.skippedByResources},\n", "\t\t{verdictSkippedByResources, c.skippedByResources},\n\t\t{verdictFailedVerify, c.failedVerify},\n")
add("D10 a search that tried a candidate counts as one that tried none", D, "\tcase s.verdicts.skippedByResources == s.candidates:\n", "\tcase s.verdicts.skippedByResources > 0:\n")
add("D11 a search that tried no candidate counts as one that found none", D, "\tcase s.verdicts.skippedByResources == s.candidates:\n", "\tcase false:\n")
# decision_record.go: a layer
add("D12 a later verdict does not replace an earlier one", D, "\tl.verdicts[place] = verdict\n\tif l.details != nil {", "\tif l.verdicts[place] == verdictUndecided {\n\t\tl.verdicts[place] = verdict\n\t}\n\tif l.details != nil {")
add("D13 the winner is not told to have waited", D, "\tl.waited = l.verdicts[place] == verdictWaiting\n", "")
add("D14 every winner is told to have waited", D, "\tl.waited = l.verdicts[place] == verdictWaiting\n", "\tl.waited = true\n")
add("D15 the score of the winner of a layer that is tried as a whole is not kept (not covered: no test reads the score of such a winner in the log)", D, "\t\t\tl.score = score\n", "", uncovered=True)
add("D16 a candidate the search did not come to counts as failed", D, "\t\t\tl.verdicts[place] = verdictNotEvaluated\n", "\t\t\tl.verdicts[place] = verdictFailedVerify\n")
add("D17 a candidate in which the job waited counts as not evaluated", D, "\t\t\tl.verdicts[place] = verdictPassedOver\n\t\t\tif l.details != nil {", "\t\t\tl.verdicts[place] = verdictNotEvaluated\n\t\t\tif l.details != nil {")
add("D18 an untried candidate of a layer without a winner is consistent", D, "\t\t\tif l.winner < 0 || !l.isRanked() || place < l.winner || l.waited {", "\t\t\tif !l.isRanked() || place < l.winner || l.waited {")
add("D19 an untried candidate before the winner is consistent", D, "\t\t\tif l.winner < 0 || !l.isRanked() || place < l.winner || l.waited {", "\t\t\tif l.winner < 0 || !l.isRanked() || l.waited {")
add("D20 an untried candidate of a layer whose winner waited is consistent (not covered: the searches of the tests give every candidate of such a layer a verdict, and TestLayerVerdicts has no row for one that does not)", D,
    "\t\t\tif l.winner < 0 || !l.isRanked() || place < l.winner || l.waited {", "\t\t\tif l.winner < 0 || !l.isRanked() || place < l.winner {", uncovered=True)
add("D21 an untried candidate of a layer that is tried as a whole is consistent (not covered: as D20, for a layer that is not ranked)", D,
    "\t\t\tif l.winner < 0 || !l.isRanked() || place < l.winner || l.waited {", "\t\t\tif l.winner < 0 || place < l.winner || l.waited {", uncovered=True)
add("D22 a candidate in which the job waited without a winner is consistent", D, "\t\tcase verdictWaiting:\n\t\t\tif l.winner < 0 {\n\t\t\t\tconsistent = false\n\t\t\t}\n", "\t\tcase verdictWaiting:\n")
add("D23 a candidate that was tried after the winner is consistent", D, "\t\t\tif l.winner >= 0 && l.isRanked() && place > l.winner && !l.waited {\n\t\t\t\tconsistent = false\n\t\t\t}\n", "")
add("D24 a candidate that was tried after a winner that waited is inconsistent", D, "\t\t\tif l.winner >= 0 && l.isRanked() && place > l.winner && !l.waited {", "\t\t\tif l.winner >= 0 && l.isRanked() && place > l.winner {")
add("D25 a candidate that was tried after the winner of a layer tried as a whole is inconsistent", D, "\t\t\tif l.winner >= 0 && l.isRanked() && place > l.winner && !l.waited {", "\t\t\tif l.winner >= 0 && place > l.winner && !l.waited {")
add("D26 the table does not number the ranked candidates", D, "\t\tif l.isRanked() {\n\t\t\ttable.WriteString(\"#\")", "\t\tif false {\n\t\t\ttable.WriteString(\"#\")")
add("D27 the table has no scores", D, "\t\tif l.isRanked() && l.scored {\n", "\t\tif false {\n")
add("D28 the table has scores for candidates that were not scored", D, "\t\tif l.isRanked() && l.scored {\n", "\t\tif l.isRanked() {\n")
add("D29 the table has no reasons", D, "\t\tif l.details != nil && l.details[place] != \"\" {\n\t\t\ttable.WriteString(\" [\")", "\t\tif false {\n\t\t\ttable.WriteString(\" [\")")
# decision_record.go: a search
add("D30 an inconsistent layer is not noticed", D, "\tif !layer.close() {\n\t\ts.inconsistent = true\n\t}\n", "\tlayer.close()\n")
add("D31 the rank of the winner does not count the layers before", D, "\t\t\ts.winnerRank = s.searched + layer.winner + 1\n", "\t\t\ts.winnerRank = layer.winner + 1\n")
add("D32 the rank of the winner starts at zero", D, "\t\t\ts.winnerRank = s.searched + layer.winner + 1\n", "\t\t\ts.winnerRank = s.searched + layer.winner\n")
add("D33 the winner of a layer that is tried as a whole has a rank", D, "\t\tif layer.isRanked() {\n\t\t\ts.winnerRank", "\t\tif true {\n\t\t\ts.winnerRank")
add("D34 the layers that were searched are not counted", D, "\ts.searched += layer.size()\n", "")
add("D35 the candidates of the layers that were not searched get no verdict", D, "\ts.verdicts.notEvaluated += unsearched\n", "")
add("D39 the metrics count the candidates that failed as left out", D, "LeftOut: s.verdicts.skippedByResources, WinnerRank: s.winnerRank,", "LeftOut: s.verdicts.failedVerify, WinnerRank: s.winnerRank,")
add("D40 the metrics get no rank", D, "LeftOut: s.verdicts.skippedByResources, WinnerRank: s.winnerRank,", "LeftOut: s.verdicts.skippedByResources, WinnerRank: 0,")
add("D41 the metrics get the candidates for the trials", D, "Unit: unit, Result: s.result(), Candidates: s.candidates, Trials: s.trials,", "Unit: unit, Result: s.result(), Candidates: s.candidates, Trials: s.candidates,")
add("D42 the metrics get the trials for the candidates", D, "Unit: unit, Result: s.result(), Candidates: s.candidates, Trials: s.trials,", "Unit: unit, Result: s.result(), Candidates: s.trials, Trials: s.trials,")
# decision_record.go: the record of a session and of a job
add("D43 no record is made with the argument", D, "\tif !alloc.options.decisionRecord {\n\t\treturn nil\n\t}\n", "\tif true {\n\t\treturn nil\n\t}\n")
add("D44 a record is made without the argument", D, "\tif !alloc.options.decisionRecord {\n\t\treturn nil\n\t}\n", "")
add("D45 the candidates before the winner are kept at verbosity 4 only", D, "rows: bool(klog.V(3).Enabled()), table: bool(klog.V(4).Enabled())}", "rows: bool(klog.V(4).Enabled()), table: bool(klog.V(4).Enabled())}")
add("D46 the verdicts of every layer are built at verbosity 3 (equivalent in what is logged: the lines are logged at verbosity 4, so at 3 they are built and dropped; only the work differs)", D,
    "rows: bool(klog.V(3).Enabled()), table: bool(klog.V(4).Enabled())}", "rows: bool(klog.V(3).Enabled()), table: bool(klog.V(3).Enabled())}", equivalent=True)
add("D47 the decision of another job than the one being searched is used", D, "\tif r == nil || r.current == nil || r.current.job != job {\n", "\tif r == nil || r.current == nil {\n", uncovered=True,)
m[-1]["name"] += " (not covered: the action searches one job at a time, so a subJob of another job is searched only by a caller outside the action)"
add("D48 the candidates of a job are counted for the next tier", D, "\t\t\tdecision.tierOf(hyperNode.Tier()).candidates++\n", "\t\t\tdecision.tierOf(hyperNode.Tier() + 1).candidates++\n")
add("D49 the tiers of a job are not sorted (not covered reliably: the candidates are offered narrowest tier first, so a test notices it only when the map of the HyperNodes that were removed is read in another order than by tier; D49b is noticed always)", D,
    "\tslices.SortFunc(decision.tiers, func(l, r tierVerdicts) int { return cmp.Compare(l.tier, r.tier) })\n",
    "\tslices.SortFunc(decision.tiers, func(l, r tierVerdicts) int { return cmp.Compare(l.tier, l.tier) })\n", uncovered=True)
add("D49b the tiers of a job are sorted widest first", D,
    "\tslices.SortFunc(decision.tiers, func(l, r tierVerdicts) int { return cmp.Compare(l.tier, r.tier) })\n",
    "\tslices.SortFunc(decision.tiers, func(l, r tierVerdicts) int { return cmp.Compare(r.tier, l.tier) })\n")
add("D50 the decision of a job is not kept", D, "\trecords.jobs[job.UID] = decision\n", "")
add("D51 HyperNodes are counted as held back without a plugin that offers any", D, "\t\tif len(gradientStats.PluginEligibleByTier) > 0 {\n", "\t\tif true {\n")
add("D52 the HyperNodes a plugin held back are not counted", D, "\t\tif len(gradientStats.PluginEligibleByTier) > 0 {\n", "\t\tif false {\n")
add("D53 the HyperNodes the queue can use no node of are counted with those the job can use none of", D, "\t\t\t\t\tif reason == queueNodeFilterReason {\n", "\t\t\t\t\tif reason == \"\" {\n")
add("D54 the HyperNodes the job can use no node of are counted with those of the queue", D, "\t\t\t\t\tif reason == queueNodeFilterReason {\n", "\t\t\t\t\tif reason != \"\" {\n")
add("D55 the HyperNodes the check of the total resources removed are not counted", D, "\t\t\tremove(tier, removedByTotalResources, hyperNodes)\n", "\t\t\t_, _ = tier, hyperNodes\n")
add("D56 the HyperNodes that were removed are not counted in all", D, "\t\t\td.removed[step] += hyperNodes\n", "")
add("D57 a trial that tried nothing counts as a trial", D, "\tif d.trial.verified > 0 {\n\t\td.trials++\n\t}\n", "\td.trials++\n")
add("D58 the trials of a job are not counted", D, "\tif d.trial.verified > 0 {\n\t\td.trials++\n\t}\n", "")
add("D59 what a trial did is kept for the next one", D, "\td.trial = trialMarks{}\n", "")
add("D60 a subJob without a HyperNode left counts as left out whatever removed its HyperNodes", D,
    "\tif decision == nil || resourceStats == nil || len(resourceStats.ExcludedByReason) == 0 {\n", "\tif decision == nil {\n", uncovered=True)
m[-1]["name"] += " (not covered: in the tests a subJob is left without a HyperNode inside a candidate of its job only by the check of the total resources)"
add("D61 the reasons of a layer are kept without a log that reads them (equivalent in what is logged and kept: the reasons are built only for a log, so the slice stays empty; only the work differs)", D,
    "\treturn newLayerVerdicts(ranked, unranked, scored, r.rows || r.table)\n", "\treturn newLayerVerdicts(ranked, unranked, scored, true)\n", equivalent=True)
add("D62 the reasons of a layer are not kept for the decision of a job that is placed", D, "\treturn newLayerVerdicts(ranked, unranked, scored, r.rows || r.table)\n", "\treturn newLayerVerdicts(ranked, unranked, scored, r.table)\n")
add("D63 a trial that tried a subJob and left another out is skipped", D, "\tif decision.trial.verified == 0 && decision.trial.leftOut > 0 {\n", "\tif decision.trial.leftOut > 0 {\n")
add("D64 a trial that tried nothing and left nothing out for the resources is skipped (not covered: in the tests a trial that tries no subJob leaves one out for the resources; it would show for a subJob whose HyperNodes inside the candidate were all removed by another rule)", D,
    "\tif decision.trial.verified == 0 && decision.trial.leftOut > 0 {\n", "\tif decision.trial.verified == 0 {\n", uncovered=True)
add("D65 a candidate that was skipped carries no reason", D, "\t\tlayer.set(place, verdictSkippedByResources, decision.trial.detail)\n", "\t\tlayer.set(place, verdictSkippedByResources, \"\")\n")
add("D66 the reason of a candidate that failed is built for every candidate at verbosity 3", D,
    "\tif r.table || (r.rows && len(decision.rows)+layer.described < maxDecisionRows) {\n", "\tif r.table || r.rows {\n", uncovered=True)
m[-1]["name"] += " (equivalent in what is logged: the reasons beyond the candidates a decision keeps are dropped when the layer is closed; only the work differs)"
add("D67 the reason of a candidate that failed is not built for the decision of a job that is placed", D,
    "\tif r.table || (r.rows && len(decision.rows)+layer.described < maxDecisionRows) {\n", "\tif r.table {\n")
add("D68 the verdicts of a layer are not counted by tier", D, "\t\tdecision.tierOf(layer.hyperNode(place).Tier()).verdicts.add(verdict, 1)\n", "")
add("D69 the candidates that were not evaluated are kept with those before the winner", D,
    "\t\tif !r.rows || verdict == verdictSelected || verdict == verdictNotEvaluated {\n", "\t\tif !r.rows || verdict == verdictSelected {\n")
add("D70 the winner is kept with the candidates before it", D,
    "\t\tif !r.rows || verdict == verdictSelected || verdict == verdictNotEvaluated {\n", "\t\tif !r.rows || verdict == verdictNotEvaluated {\n")
add("D71 the candidates before the winner are kept without a log that reads them", D,
    "\t\tif !r.rows || verdict == verdictSelected || verdict == verdictNotEvaluated {\n", "\t\tif verdict == verdictSelected || verdict == verdictNotEvaluated {\n")
add("D72 a decision keeps every candidate before the winner", D, "\t\tif len(decision.rows) == maxDecisionRows {\n\t\t\tdecision.moreRows++\n\t\t\tcontinue\n\t\t}\n", "")
add("D73 the candidates a decision does not keep are not counted", D, "\t\tif len(decision.rows) == maxDecisionRows {\n\t\t\tdecision.moreRows++\n", "\t\tif len(decision.rows) == maxDecisionRows {\n")
add("D74 the verdicts of a layer of a job are not logged", D, "\tif r.table {\n\t\tklog.V(4).InfoS(\"Verdicts of the candidate hyperNodes of job\"", "\tif false {\n\t\tklog.V(4).InfoS(\"Verdicts of the candidate hyperNodes of job\"")
# decision_record.go: the retry
add("D75 the trials of the retry are not counted", D, "\tdecision.retry.trials += retries\n", "")
add("D76 the candidate the retry placed the job in is not the winner", D, "\t\tdecision.winner, decision.winnerTier, decision.byRetry = hyperNode.Name, hyperNode.Tier(), true\n", "\t\tdecision.byRetry = true\n")
add("D77 the winner of the retry is not told to be one", D, "\t\tdecision.winner, decision.winnerTier, decision.byRetry = hyperNode.Name, hyperNode.Tier(), true\n", "\t\tdecision.winner, decision.winnerTier = hyperNode.Name, hyperNode.Tier()\n")
add("D78 the winner of the retry keeps the verdict of the search in all", D, "\t\tdecision.verdicts.add(verdictFailedVerify, -1)\n\t\tdecision.verdicts.add(verdictSelected, 1)\n", "")
add("D79 the winner of the retry keeps the verdict of the search in its tier", D, "\t\ttier.verdicts.add(verdictFailedVerify, -1)\n\t\ttier.verdicts.add(verdictSelected, 1)\n", "\t\t_ = tier\n")
add("D80 a candidate the retry left out for its resources counts as failed", D, "\tcase orderRetryCapacity, orderRetryCount:\n\t\tdecision.retry.skippedByResources++\n", "\tcase orderRetryCapacity, orderRetryCount:\n\t\tdecision.retry.failed++\n")
add("D81 a candidate with the nodes of another counts as failed", D, "\tcase orderRetrySameNodes:\n\t\tdecision.retry.sameNodes++\n", "\tcase orderRetrySameNodes:\n\t\tdecision.retry.failed++\n")
# decision_record.go: the end of the search of a job
add("D82 the record of a job stays the one being searched", D, "\trecords.current = nil\n\tdecision.endTrial()\n", "\tdecision.endTrial()\n")
add("D83 the last trial of a job is not counted", D, "\trecords.current = nil\n\tdecision.endTrial()\n", "\trecords.current = nil\n")
add("D84 a search that ends otherwise than its record tells is consistent (not covered: no search of the tests ends otherwise than its record tells; the check reports a winner that was not noted, or one that was noted for a search that placed nothing)", D,
    "\tif placed != decision.placed() {\n\t\tdecision.inconsistent = true\n\t}\n", "", uncovered=True)
add("D85 the tiers the search did not come to keep their candidates without a verdict", D, "\t\t\ttier.verdicts.notEvaluated += tier.candidates - tier.verdicts.total()\n", "\t\t\t_ = tier\n")
add("D86 the search of a job is not counted in the metrics", D, "\tdecision.register(metrics.HyperNodeSearchUnitJob)\n", "")
add("D87 the search of a job is counted as that of a subJob", D, "\tdecision.register(metrics.HyperNodeSearchUnitJob)\n", "\tdecision.register(metrics.HyperNodeSearchUnitSubJob)\n")
add("D88 an inconsistent record of a job is not reported", D, "\tif decision.inconsistent {\n\t\tklog.ErrorS(nil, \"Decision record of job is inconsistent\"", "\tif false {\n\t\tklog.ErrorS(nil, \"Decision record of job is inconsistent\"", uncovered=True)
m[-1]["name"] += " (not covered: no search of the tests leaves an inconsistent record, and the tests read the record itself)"
add("D89 a job that is placed reports a summary", D, "\tif !placed {\n\t\tdecision.summary = decision.searchSummary(tierName)\n\t}\n", "\tdecision.summary = decision.searchSummary(tierName)\n")
add("D90 a job that is not placed reports no summary", D, "\tjob.SearchSummary = decision.summary\n", "")
add("D91 the summary of a job that is not placed is logged from verbosity 3 on (equivalent in what is logged: the line is logged at verbosity 4, so at 3 its values are built and dropped; only the work differs)", D,
    "\tcase !placed && records.table:\n", "\tcase !placed && records.rows:\n", equivalent=True)
add("D92 a job that is placed logs its decision at verbosity 4 only", D, "\tcase placed && records.rows:\n", "\tcase placed && records.table:\n")
add("D93 the decision of a job has no rank", D, "\t\tif decision.winnerRank > 0 {\n", "\t\tif false {\n")
add("D94 the decision of a job has no score", D, "\t\tif decision.winnerScored && !decision.byRetry {\n", "\t\tif false {\n")
add("D95 the decision of a job that the retry placed has a score (not covered: no test reads the log of a job that the retry places)", D, "\t\tif decision.winnerScored && !decision.byRetry {\n", "\t\tif decision.winnerScored {\n", uncovered=True)
add("D96 the log of a job tells of the retry when it considered no candidate (not covered: no test reads that the key is absent)", D, "\tif decision.retry.candidates() > 0 {\n\t\tkeysAndValues", "\tif true {\n\t\tkeysAndValues", uncovered=True)
add("D97 the candidates before the winner are listed without their reasons", D, "\t\tif row.detail != \"\" {\n", "\t\tif false {\n")
add("D98 the candidates a decision does not keep are not told", D, "\tif d.moreRows > 0 {\n", "\tif false {\n")
# decision_record.go: the summary
add("D99 a job without candidates reports no placement found", D, "\t\treturn \"no placement exists, no hyperNode is available\"\n", "\t\treturn \"no placement found, no hyperNode is available\"\n")
add("D100 no placement exists when no candidate failed verification", D, "\tif d.verdicts.skippedByResources == d.candidates {\n\t\tsummary.WriteString(\"no placement exists\")", "\tif d.verdicts.failedVerify == 0 {\n\t\tsummary.WriteString(\"no placement exists\")")
add("D101 no placement exists when a candidate was skipped", D, "\tif d.verdicts.skippedByResources == d.candidates {\n\t\tsummary.WriteString(\"no placement exists\")", "\tif d.verdicts.skippedByResources > 0 {\n\t\tsummary.WriteString(\"no placement exists\")")
add("D102 a tier without candidates is named", D, "\t\tif tier.candidates == 0 {\n\t\t\tcontinue\n\t\t}\n\t\tif named == maxSummaryTiers {", "\t\tif named == maxSummaryTiers {")
add("D103 the summary names every tier", D, "\t\tif named == maxSummaryTiers {\n\t\t\tmore++\n\t\t\tcontinue\n\t\t}\n", "")
add("D104 the summary does not tell of the tiers it does not name", D, "\tif more > 0 {\n", "\tif false {\n")
add("D105 the tiers are separated like the counts", D, "\t\t} else {\n\t\t\tsummary.WriteString(\"; \")\n\t\t}\n\t\tnamed++", "\t\t} else {\n\t\t\tsummary.WriteString(\", \")\n\t\t}\n\t\tnamed++")
add("D106 the summary is not cut", D, "\treturn cutText(summary.String(), maxSummaryLength)\n", "\treturn summary.String()\n")
add("D107 the summary names the number of the tier", D, "\t\tsummary.WriteString(tierName(tier.tier))\n", "\t\tsummary.WriteString(strconv.Itoa(tier.tier))\n")
# decision_record.go: the search of a subJob
add("D108 the candidates of a subJob are not counted", D, "\t\tsearch.candidates += len(layer)\n", "\t\tsearch.candidates += len(layer) - len(layer)\n")
add("D109 the reasons of a layer of a subJob are kept without the log that reads them", D, "\treturn newLayerVerdicts(ranked, unranked, scored, s.records.table)\n", "\treturn newLayerVerdicts(ranked, unranked, scored, true)\n", uncovered=True)
m[-1]["name"] += " (equivalent in what is logged and counted: the reasons are read only by the log of verbosity 4; only the work differs)"
add("D110 a HyperNode the fit bound ruled out for a subJob failed verification", D, "\tif trial.worksheet == nil {\n\t\tverdict = verdictSkippedByResources\n\t} else {\n\t\ts.trials++\n\t}\n", "\ts.trials++\n")
add("D111 a HyperNode a subJob was tried in was skipped", D, "\tif trial.worksheet == nil {\n\t\tverdict = verdictSkippedByResources\n\t} else {\n\t\ts.trials++\n\t}\n", "\tverdict = verdictSkippedByResources\n")
add("D112 the trials of a subJob that fail are not counted", D, "\t} else {\n\t\ts.trials++\n\t}\n\tdetail := \"\"\n\tif layer.detailed() {\n\t\tdetail = firstFitError(job, s.subJob)", "\t}\n\tdetail := \"\"\n\tif layer.detailed() {\n\t\tdetail = firstFitError(job, s.subJob)")
add("D113 the reason of a candidate of a subJob is that of a task of the job", D, "\t\tdetail = firstFitError(job, s.subJob)\n", "\t\tdetail = firstFitError(job, \"\")\n")
add("D114 the trials of a subJob that work are not counted", D, "\tif s == nil {\n\t\treturn\n\t}\n\ts.trials++\n\tif winner {", "\tif s == nil {\n\t\treturn\n\t}\n\tif winner {")
add("D115 the verdicts of a layer of a subJob are not counted", D, "\ts.closeLayer(layer)\n\tif s.records.table {", "\tif s.records.table {")
add("D116 the verdicts of a layer of a subJob are not logged", D, "\tif s.records.table {\n\t\tklog.V(4).InfoS(\"Verdicts of the candidate hyperNodes of subJob\"", "\tif false {\n\t\tklog.V(4).InfoS(\"Verdicts of the candidate hyperNodes of subJob\"")
add("D117 the search of a subJob is not finished", D, "\ts.finish()\n\ts.register(metrics.HyperNodeSearchUnitSubJob)\n", "\ts.register(metrics.HyperNodeSearchUnitSubJob)\n")
add("D118 the search of a subJob is not counted in the metrics", D, "\ts.finish()\n\ts.register(metrics.HyperNodeSearchUnitSubJob)\n", "\ts.finish()\n")
add("D119 the search of a subJob is counted as that of a job", D, "\ts.register(metrics.HyperNodeSearchUnitSubJob)\n", "\ts.register(metrics.HyperNodeSearchUnitJob)\n")
add("D120 the searches of the subJobs of a job are not counted", D, "\tdecision.subJobs.searches++\n", "")
add("D121 every search of a subJob counts as one that placed it", D, "\tif s.placed() {\n\t\tdecision.subJobs.placed++\n\t}\n", "\tdecision.subJobs.placed++\n")
add("D122 the candidates of the subJobs of a job are not added up", D, "\tdecision.subJobs.candidates += s.candidates\n", "")
add("D123 the verdicts of the subJobs of a job are not added up", D, "\tdecision.subJobs.verdicts.addAll(s.verdicts)\n", "")
add("D124 the trials of the subJobs of a job are not added up", D, "\tdecision.subJobs.trials += s.trials\n", "")
# decision_record.go: reasons and cuts
add("D125 the reason of a candidate is that of the last task by name", D, "\t\tif selected == nil || task.Name < selected.Name {\n\t\t\tselected, selectedError = task, fitErrors", "\t\tif selected == nil || task.Name > selected.Name {\n\t\t\tselected, selectedError = task, fitErrors")
add("D126 the reason of a candidate does not name the task", D, "\treturn selected.Name + \": \" + selectedError.Error()\n", "\treturn selectedError.Error()\n")
add("D127 the reason of a candidate is not cut (not covered: no reason of the tests is longer than 256 bytes; the cut itself is that of the summary)", D, "\t\tl.details[place] = cutDetail(detail)\n", "\t\tl.details[place] = detail\n", uncovered=True)
add("D128 a text is cut in the middle of a character", D, "\tfor cut > 0 && !isCharacterStart(text[cut]) {\n\t\tcut--\n\t}\n", "")
add("D129 a text is cut without a mark", D, "\treturn text[:cut] + mark\n", "\treturn text[:cut]\n")
add("D130 a text is cut to the length without the mark", D, "\tcut := length - len(mark)\n", "\tcut := length\n")

# api: what a job and its tasks report
add("J1 a job reports no summary of its search", J, "\treturn ji.fitError(ji.SearchSummary)\n", "\treturn ji.fitError(\"\")\n", **API)
add("J2 the tasks report the summary of the search", J, "func (ji *JobInfo) FitErrorForTasks() string {\n\treturn ji.fitError(\"\")\n", "func (ji *JobInfo) FitErrorForTasks() string {\n\treturn ji.fitError(ji.SearchSummary)\n", **API)
add("J3 the summary of the search is not joined with what a job reports", J, "\treturn FormatJobSchedulingDimensions(ji.JobFitErrors, searchSummary, nodeSummary)\n", "\treturn FormatJobSchedulingDimensions(ji.JobFitErrors, \"\", nodeSummary)\n", **API)
add("J4 a copy of a job loses the summary of its search (not covered: a session reads the summary of the job it searched, and no test copies a job after its search)", J, "\t\tSearchSummary:  ji.SearchSummary,\n", "", uncovered=True, **API)
add("U1 a task reports the summary of the search of its job", U, "\treturn FormatJobSchedulingDimensions(hyperNodeSummary, \"\", nodeSummary)\n", "\treturn FormatJobSchedulingDimensions(hyperNodeSummary, hyperNodeSummary, nodeSummary)\n", **API)
add("U2 the summary of the search follows the reasons of the nodes", U,
    "\tif searchSummary != \"\" {\n\t\tparts = append(parts, fmt.Sprintf(\"%s: %s\", SearchSummaryPrefix, searchSummary))\n\t}\n\tif nodeSummary != \"\" {\n\t\tparts = append(parts, fmt.Sprintf(\"%s: %s\", NodeFitSummaryPrefix, nodeSummary))\n\t}\n",
    "\tif nodeSummary != \"\" {\n\t\tparts = append(parts, fmt.Sprintf(\"%s: %s\", NodeFitSummaryPrefix, nodeSummary))\n\t}\n\tif searchSummary != \"\" {\n\t\tparts = append(parts, fmt.Sprintf(\"%s: %s\", SearchSummaryPrefix, searchSummary))\n\t}\n", **API)
add("U3 the summary of the search has another label", U, "\tSearchSummaryPrefix = \"Search\"\n", "\tSearchSummaryPrefix = \"Searched\"\n", **API)
# cache: a task without a message of its own
add("C1 a task without a message of its own reports the summary of the search", C, "\tif job.SearchSummary != \"\" {\n", "\tif false {\n",
    pattern="TestAllocateDecisionRecordAcrossSessions")
# metrics
add("M1 a search of an unknown unit is counted", M, "\tcase HyperNodeSearchUnitJob, HyperNodeSearchUnitSubJob:\n\tdefault:\n\t\treturn\n\t}\n", "\tcase HyperNodeSearchUnitJob, HyperNodeSearchUnitSubJob:\n\t}\n", **MET)
add("M2 a search with an unknown result is counted", M, "\tcase HyperNodeSearchPlaced, HyperNodeSearchNotFound, HyperNodeSearchNoPlacement:\n\tdefault:\n\t\treturn\n\t}\n", "\tcase HyperNodeSearchPlaced, HyperNodeSearchNotFound, HyperNodeSearchNoPlacement:\n\t}\n", **MET)
add("M3 the searches are not counted", M, "\thyperNodeSearchDecisions.WithLabelValues(decision.Unit, decision.Result).Inc()\n", "", **MET)
add("M4 the candidates are not observed", M, "\thyperNodeSearchCandidates.WithLabelValues(decision.Unit).Observe(float64(decision.Candidates))\n", "", **MET)
add("M5 the trials are not observed", M, "\thyperNodeSearchTrials.WithLabelValues(decision.Unit).Observe(float64(decision.Trials))\n", "", **MET)
add("M6 the candidates that were left out are not observed", M, "\thyperNodeSearchCandidatesLeftOut.WithLabelValues(decision.Unit).Observe(float64(decision.LeftOut))\n", "", **MET)
add("M7 the rank of the winner is not observed", M, "\t\thyperNodeSearchWinnerRank.WithLabelValues(decision.Unit).Observe(float64(decision.WinnerRank))\n", "", **MET)
add("M8 a rank is observed for a search without a ranked winner", M, "\tif decision.WinnerRank > 0 {\n", "\tif true {\n", **MET)
add("M9 the trials are observed for the candidates", M, "Observe(float64(decision.Candidates))", "Observe(float64(decision.Trials))", **MET)
add("M10 the candidates that were left out are observed for the trials", M, "hyperNodeSearchTrials.WithLabelValues(decision.Unit).Observe(float64(decision.Trials))", "hyperNodeSearchTrials.WithLabelValues(decision.Unit).Observe(float64(decision.LeftOut))", **MET)


# ---- the review round (code review and regression review of 9b972fccd) ----
# Rows whose lines changed are replaced, rows of the new lines are added (V…), and four rows that the review asked a
# test for lose their mark.
def replace(name, file, old, new, **extra):
    key = name.split(" ")[0]
    for i, x in enumerate(m):
        if x["name"].split(" ")[0] == key:
            m[i] = dict(name=name, file=file, old=old, new=new, **extra)
            return
    raise SystemExit("no row " + key)

def covered(key):
    for x in m:
        if x["name"].split(" ")[0] == key:
            x.pop("uncovered", None)
            x["name"] = x["name"].split(" (not covered")[0]
            return
    raise SystemExit("no row " + key)

for key in ("R9", "R10", "D60", "D64"):
    covered(key)
replace("D12 a later verdict does not replace an earlier one", D, "\tl.verdicts[place] = verdict\n\tif l.keepsReason(place) {\n\t\tl.details[place] = reason\n",
        "\tif l.verdicts[place] == verdictUndecided {\n\t\tl.verdicts[place] = verdict\n\t}\n\tif l.keepsReason(place) {\n\t\tl.details[place] = reason\n")
replace("D17 a candidate in which the job waited counts as not evaluated", D, "\t\t\tl.verdicts[place] = verdictPassedOver\n\t\t\tif l.keepsReason(place) {",
        "\t\t\tl.verdicts[place] = verdictNotEvaluated\n\t\t\tif l.keepsReason(place) {")
replace("D29 the table has no reasons", D, "\t\tif detail := l.reason(place).String(); detail != \"\" {\n", "\t\tif detail := l.reason(place).String(); false && detail != \"\" {\n")
replace("D61 the reasons of a layer of a job are kept without a log that reads them (equivalent in what is logged and kept: the reasons are made texts only for a log; only the work differs)", D,
        "\tcase records.rows:\n", "\tdefault:\n", equivalent=True)
replace("D62 the reasons of a layer are not kept for the decision of a job that is placed", D, "\t\trecords.jobReasons = maxDecisionRows + 1\n", "")
replace("D65 a candidate that was skipped carries no reason", D, "\t\tlayer.setReason(place, verdictSkippedByResources, decision.trial.reason)\n",
        "\t\tlayer.setReason(place, verdictSkippedByResources, candidateReason{})\n")
replace("D66 a layer keeps one reason less than the decision of a job can list (not covered: the seventeenth reason is read when the winner is among the first seventeen candidates of a layer that is tried as a whole, or of one in which the job waited; no test has such a layer with that many candidates)", D,
        "\t\trecords.jobReasons = maxDecisionRows + 1\n", "\t\trecords.jobReasons = maxDecisionRows\n", uncovered=True)
replace("D67 the reason of a candidate that failed is not kept", D,
        "\tif layer.keepsReason(place) {\n\t\treason = firstFitError(job, \"\")\n\t}\n\tlayer.setReason(place, verdictFailedVerify, reason)\n",
        "\tlayer.setReason(place, verdictFailedVerify, reason)\n")
replace("D97 the candidates before the winner are listed without their reasons", D, "\t\tif reason := row.reason.String(); reason != \"\" {\n",
        "\t\tif reason := row.reason.String(); false && reason != \"\" {\n")
replace("D109 the reasons of a layer of a subJob are kept without the log that reads them (equivalent in what is logged and counted: the reasons are read only by the log of verbosity 4; only the work differs)", D,
        "\tcase records.rows:\n", "\tcase records.rows:\n\t\trecords.subJobReasons = maxLayerTableRows\n", uncovered=True)
replace("D112 the trials of a subJob that fail are not counted", D,
        "\t} else {\n\t\ts.trials++\n\t}\n\tvar reason candidateReason\n\tif layer.keepsReason(place) {\n\t\treason = firstFitError(job, s.subJob)",
        "\t}\n\tvar reason candidateReason\n\tif layer.keepsReason(place) {\n\t\treason = firstFitError(job, s.subJob)")
replace("D113 the reason of a candidate of a subJob is that of a task of the job", D, "\t\treason = firstFitError(job, s.subJob)\n", "\t\treason = firstFitError(job, \"\")\n")
replace("D126 the reason of a candidate does not name the task", D, "\t\treturn cutDetail(r.task + \": \" + r.fitErrors.Error())\n", "\t\treturn cutDetail(r.fitErrors.Error())\n")
replace("D127 the reason of a candidate is not cut (not covered: no reason of the tests is longer than 256 bytes; the cut itself is that of the summary)", D,
        "\treturn cutDetail(r.text)\n", "\treturn r.text\n", uncovered=True)
replace("J1 a job reports no summary of its search", J, "\treturn ji.fitError(ji.reportedSearchSummary())\n", "\treturn ji.fitError(\"\")\n", **API)
replace("M1 a search of an unknown unit is counted", M, "\tdefault:\n\t\treturn\n\t}\n\tswitch decision.Result {\n\tcase HyperNodeSearchPlaced:\n\t\tseries.placed.Inc()\n",
        "\tdefault:\n\t}\n\tswitch decision.Result {\n\tcase HyperNodeSearchPlaced:\n\t\tseries.placed.Inc()\n", **MET)
replace("M3 the searches that select a candidate are not counted", M, "\t\tseries.placed.Inc()\n", "", **MET)
replace("M4 the candidates are not observed", M, "\tseries.candidates.Observe(float64(decision.Candidates))\n", "", **MET)
replace("M5 the trials are not observed", M, "\tseries.trials.Observe(float64(decision.Trials))\n", "", **MET)
replace("M6 the candidates that were left out are not observed", M, "\tseries.leftOut.Observe(float64(decision.LeftOut))\n", "", **MET)
replace("M7 the rank of the winner is not observed", M, "\t\tseries.winnerRank.Observe(float64(decision.WinnerRank))\n", "", **MET)
replace("M10 the candidates that were left out are observed for the trials", M, "series.trials.Observe(float64(decision.Trials))", "series.trials.Observe(float64(decision.LeftOut))", **MET)

# D71 survived the first run of the review round: since the rows are dropped when the search of a job ends (S2), keeping
# them without a log that reads them changes the work of the search only.
replace("D71 the candidates before the winner are kept without a log that reads them (equivalent in what is logged and kept: the rows are dropped when the search of the job ends, and without a log they hold no reason; only the work differs)", D,
        "\t\tif !r.rows || verdict == verdictSelected || verdict == verdictNotEvaluated {\n", "\t\tif verdict == verdictSelected || verdict == verdictNotEvaluated {\n", equivalent=True)
add("V1 the candidates of a decision are kept after the search of the job", D, "\tdefer func() { decision.rows, decision.moreRows = nil, 0 }()\n", "")
add("V2 the summary names the tiers narrowest first", D, "\tfor i := len(d.tiers) - 1; i >= 0; i-- {\n", "\tfor i := 0; i < len(d.tiers); i++ {\n")
add("V3 the line with the verdicts of a layer lists every candidate", D, "\t\tif place == maxLayerTableRows {\n", "\t\tif false {\n")
add("V4 the candidates that the line of a layer does not list are miscounted", D, "\t\t\ttable.WriteString(strconv.Itoa(len(l.verdicts) - place))\n", "\t\t\ttable.WriteString(strconv.Itoa(len(l.verdicts)))\n")
add("V5 a layer keeps the reasons of all its candidates", D, "\t\tlayer.details = make([]candidateReason, min(reasons, size))\n", "\t\tlayer.details = make([]candidateReason, size)\n")
add("V6 a subJob that no HyperNode has the resources for is not named as the reason", D, "\tcase r.subJob != \"\":\n", "\tcase false:\n")
add("V7 a subJob that is left without a HyperNode leaves no reason", D, "\tdecision.trial.reason = candidateReason{subJob: subJob.UID}\n", "")
add("V8 the verdicts of a layer of a subJob keep no reason at verbosity 4", D,
    "\t\trecords.jobReasons, records.subJobReasons = maxLayerTableRows, maxLayerTableRows\n", "\t\trecords.jobReasons = maxLayerTableRows\n")
add("V9 a reason that the fit bound gives is not kept", D, "\t\tdecision.trial.reason = candidateReason{text: reason}\n", "")
add("V10 a job with a task that waits on a node reports the summary of its search", J,
    "\tif len(ji.TaskStatusIndex[Pipelined]) > 0 || len(ji.TaskStatusIndex[Allocated]) > 0 {\n", "\tif len(ji.TaskStatusIndex[Allocated]) > 0 {\n", **API)
add("V11 a job with an allocated task reports the summary of its search", J,
    "\tif len(ji.TaskStatusIndex[Pipelined]) > 0 || len(ji.TaskStatusIndex[Allocated]) > 0 {\n", "\tif len(ji.TaskStatusIndex[Pipelined]) > 0 {\n", **API)
add("V12 a job that preempt lets wait reports the summary of its search", J,
    "\tif len(ji.TaskStatusIndex[Pipelined]) > 0 || len(ji.TaskStatusIndex[Allocated]) > 0 {\n", "\tif len(ji.TaskStatusIndex[Allocated]) > 0 {\n")
add("V13 the searches that select no candidate after a trial are not counted", M, "\t\tseries.notFound.Inc()\n", "", **MET)
add("V14 the searches that try nothing are not counted", M, "\t\tseries.noPlacement.Inc()\n", "", **MET)
add("V15 the searches of a subJob are counted as those of a job", M,
    "\thyperNodeSearchSubJobSeries.lookUp(HyperNodeSearchUnitSubJob)\n", "\thyperNodeSearchSubJobSeries.lookUp(HyperNodeSearchUnitJob)\n", **MET)
add("V16 the searches that select no candidate are counted as those that try nothing", M,
    "\ts.notFound = hyperNodeSearchDecisions.WithLabelValues(unit, HyperNodeSearchNotFound)\n",
    "\ts.notFound = hyperNodeSearchDecisions.WithLabelValues(unit, HyperNodeSearchNoPlacement)\n", **MET)


# ---- the second pass of the code review (8f3f6bd99): S7, N11, N12 ----
# The summary: the widest tiers are left out, by number and by length (N11).
replace("D100 no placement exists when no candidate failed verification", D, "\tif d.verdicts.skippedByResources == d.candidates {\n\t\thead = ",
        "\tif d.verdicts.failedVerify == 0 {\n\t\thead = ")
replace("D101 no placement exists when a candidate was skipped", D, "\tif d.verdicts.skippedByResources == d.candidates {\n\t\thead = ",
        "\tif d.verdicts.skippedByResources > 0 {\n\t\thead = ")
replace("D102 a tier without candidates is named", D, "\t\tif tier.candidates == 0 {\n\t\t\tcontinue\n\t\t}\n\t\tif tiers > 0 {", "\t\tif tiers > 0 {")
replace("D103 the summary names every tier", D, "\t\tcase named < maxSummaryTiers:\n", "\t\tcase true:\n")
replace("D104 the summary does not tell of the tiers it does not name", D, "\tsummary.WriteString(widerTiers(wider))\n", "")
replace("D105 the tiers are separated like the counts", D, "\t\tif tiers > 0 {\n\t\t\tsummary.WriteString(\"; \")\n", "\t\tif tiers > 0 {\n\t\t\tsummary.WriteString(\", \")\n")
replace("D106 a summary whose narrowest tier is too long alone is not cut", D,
        "\treturn cutText(head+widerTiers(wider+first)+text[starts[first]:], maxSummaryLength)\n", "\treturn head + widerTiers(wider+first) + text[starts[first]:]\n")
replace("V2 the summary names the tiers narrowest first", D, "\tfor i := widest; i >= 0; i-- {\n", "\tfor i := 0; i <= widest; i++ {\n")
# W1, W2, W11, W12 did not compile as first written (they left a variable unused); these are the corrected rows.
add("W1 a tier without candidates counts among the tiers the summary names", D, "\t\tcase tier.candidates == 0:\n", "\t\tcase tier.candidates < 0:\n")
add("W2 the widest tier that the summary names is the narrowest one", D, "\t\t\tnamed++\n\t\t\twidest = i\n", "\t\t\tnamed++\n\t\t\twidest = min(i, 0)\n")
add("W3 a summary that is too long is cut at its narrow end", D, "\tif summary.Len() <= maxSummaryLength {\n\t\treturn summary.String()\n\t}\n",
    "\tif true {\n\t\treturn cutText(summary.String(), maxSummaryLength)\n\t}\n")
add("W4 a summary that is too long gives up its narrowest tier as well", D, "\tfor first < named-1 && ", "\tfor first < named && ")
add("W5 the count of the tiers that are left out is not part of the length", D,
    "len(head)+len(widerTiers(wider+first))+len(text)-starts[first] > maxSummaryLength", "len(head)+len(text)-starts[first] > maxSummaryLength")
add("W6 the tiers that are left out for the length are not counted", D,
    "\treturn cutText(head+widerTiers(wider+first)+text[starts[first]:], maxSummaryLength)\n", "\treturn cutText(head+widerTiers(wider)+text[starts[first]:], maxSummaryLength)\n")
add("W7 a tier begins with the mark that separates it from the one before", D,
    "\t\tif tiers > 0 {\n\t\t\tsummary.WriteString(\"; \")\n\t\t}\n\t\tstarts[tiers] = summary.Len()\n", "\t\tstarts[tiers] = summary.Len()\n\t\tif tiers > 0 {\n\t\t\tsummary.WriteString(\"; \")\n\t\t}\n")
add("W8 the only tier of a summary is not cut", D, "\t\treturn cutText(text, maxSummaryLength)\n", "\t\treturn text\n")
add("W9 one wider tier is told like several", D, "\tcase 1:\n\t\treturn \"1 wider tier not listed; \"\n", "")
add("W10 a summary that leaves out no tier tells so", D, "\tcase 0:\n\t\treturn \"\"\n\tcase 1:\n\t\treturn \"1 wider tier not listed; \"\n", "\tcase 1:\n\t\treturn \"1 wider tier not listed; \"\n")
# The summary is kept back by the tasks that the search places (S7).
replace("V10 a job with a task that waits on a node reports the summary of its search", J,
        "\tfor _, status := range [...]TaskStatus{Pipelined, Allocated} {\n", "\tfor _, status := range [...]TaskStatus{Allocated} {\n", **API)
replace("V11 a job with an allocated task reports the summary of its search", J,
        "\tfor _, status := range [...]TaskStatus{Pipelined, Allocated} {\n", "\tfor _, status := range [...]TaskStatus{Pipelined} {\n", **API)
replace("V12 a job that preempt lets wait reports the summary of its search", J,
        "\tfor _, status := range [...]TaskStatus{Pipelined, Allocated} {\n", "\tfor _, status := range [...]TaskStatus{Allocated} {\n")
add("W11 a task without resource requests keeps the summary back", J,
    "\t\t\tif task.HasSchedulingResourceRequests() {\n\t\t\t\treturn \"\"\n", "\t\t\tif task != nil {\n\t\t\t\treturn \"\"\n", **API)
add("W12 a pod without resource requests that backfill places keeps the summary back", J,
    "\t\t\tif task.HasSchedulingResourceRequests() {\n\t\t\t\treturn \"\"\n", "\t\t\tif task != nil {\n\t\t\t\treturn \"\"\n")
add("W13 a job without a summary looks at its tasks (equivalent in what is reported: the summary that is returned in the end is empty; only the work differs)", J,
    "\tif ji.SearchSummary == \"\" {\n\t\treturn \"\"\n\t}\n\tfor _, status := range", "\tfor _, status := range", equivalent=True, **API)
# What a task without a message of its own reports (N12).
replace("C1 a task without a message of its own reports the summary of the search", C, "\t\t\t\tif fitErrorForTasks != nil {\n", "\t\t\t\tif false {\n",
        pattern="TestAllocateDecisionRecordAcrossSessions")
add("W14 the text for the tasks of a job is the text of the job", C, "\treturn sync.OnceValue(job.FitErrorForTasks)\n", "\treturn sync.OnceValue(job.FitError)\n",
    pattern="TestAllocateDecisionRecordAcrossSessions")
add("W15 the text for the tasks is built for a job without a summary as well (equivalent in what is reported: without a summary the two texts are the same; only the work differs, which is what N12 is about and no test measures)", C,
    "\tif job.SearchSummary == \"\" {\n\t\treturn nil\n\t}\n\treturn sync.OnceValue", "\treturn sync.OnceValue", equivalent=True,
    pattern="TestAllocateDecisionRecordAcrossSessions")

names = [x["name"].split(" ")[0] for x in m]
assert len(names) == len(set(names)), "duplicate mutation ids"
if len(sys.argv) > 2:
    tree = pathlib.Path(sys.argv[2])
    for x in m:
        count = (tree / x["file"]).read_text().count(x["old"])
        if count != 1:
            print("NOT UNIQUE", count, x["name"][:80])
pathlib.Path(sys.argv[1]).write_text(json.dumps(m, indent=1) + "\n")
print(len(m), "mutations,", sum(1 for x in m if x.get("uncovered")), "marked not covered,", sum(1 for x in m if x.get("equivalent")), "marked equivalent")
