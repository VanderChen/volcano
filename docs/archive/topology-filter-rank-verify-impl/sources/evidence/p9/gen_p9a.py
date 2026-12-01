import json, pathlib, sys
A = "pkg/scheduler/actions/allocate/allocate.go"
R = "pkg/scheduler/actions/allocate/rank_verify.go"
O = "pkg/scheduler/actions/allocate/order_retry.go"
C = "pkg/scheduler/actions/allocate/recorder.go"
M = "pkg/scheduler/metrics/metrics.go"
m = []
def add(name, file, old, new, **extra):
    m.append(dict(name=name, file=file, old=old, new=new, **extra))

# allocate.go
add("A1 the argument of the retry is not read", A,
    "\targuments.GetBool(&options.orderRetry, conf.EnableSubJobOrderRetryKey)\n", "")
add("A2 the blocked subJobs of a trial are noted also when nothing is noted for the job (equivalent: without the option, or for a job without SubGroup policy, the search keeps no notes, so what a trial notes is read by nobody, and a trial without an order does not end at its first subJob)", A,
    "\t\t\tif !noted {\n\t\t\t\tcontinue\n\t\t\t}\n", "", equivalent=True)
add("A3 a subJob that is not placed before any other counts as blocked", A,
    "\t\t\tif len(trial.statements) > 0 {\n\t\t\t\ttrial.blocked = append(trial.blocked, subJob.UID)",
    "\t\t\tif true {\n\t\t\t\ttrial.blocked = append(trial.blocked, subJob.UID)")
add("A4 a trial in an order does not end at a first subJob that cannot be placed", A,
    "\t\t\t} else if order.endsAtUnplacedFront() {", "\t\t\t} else if false {")
add("A5 the subJobs that a trial in an order did not handle are not left in its worksheet", A,
    "\t\tsubJobs.leaveIn(trial.worksheet)\n", "")
add("A6 a job that the retry places is cached although a HyperNode was left out for it", A,
    "&failedCandidateRejections); stmt != nil {\n\t\talloc.placedWithLeftOut(job)\n\t\treturn stmt",
    "&failedCandidateRejections); stmt != nil {\n\t\treturn stmt")
add("A7 the search that tries all does not note a trial that placed nothing", A,
    "\t\t\t\tfailedCandidateRejections = append(failedCandidateRejections, trial.rejections...)\n\t\t\t\tretryNotes.failedTrial(hyperNode, trial)\n\t\t\t\tcontinue // skip recording this empty solution",
    "\t\t\t\tfailedCandidateRejections = append(failedCandidateRejections, trial.rejections...)\n\t\t\t\tcontinue // skip recording this empty solution")
add("A8 the search that tries all does not note a trial that placed subJobs and failed", A,
    "\t\t\t} else {\n\t\t\t\tfailedCandidateRejections = append(failedCandidateRejections, trial.rejections...)\n\t\t\t\tretryNotes.failedTrial(hyperNode, trial)\n\t\t\t}",
    "\t\t\t} else {\n\t\t\t\tfailedCandidateRejections = append(failedCandidateRejections, trial.rejections...)\n\t\t\t}")
add("A9 the layer of the candidates is not noted", A,
    "\t\tretryNotes.beginLayer(gradient)\n", "")
add("A10 the retry is not entered", A,
    "\tif stmt := alloc.retryWithOtherOrders(job, jobWorksheet, retryNotes, jobHyperNodeFitErrorBaseline, &failedCandidateRejections); stmt != nil {",
    "\tif stmt := alloc.retryWithOtherOrders(job, jobWorksheet, nil, jobHyperNodeFitErrorBaseline, &failedCandidateRejections); stmt != nil {")

# rank_verify.go
add("R1 the search that ranks does not note a trial that failed", R,
    "\t\t\t*failed = append(*failed, trial.rejections...)\n\t\t\tretryNotes.failedTrial(candidate.hyperNode, trial)\n\t\t\tdiscard(candidate, trial)\n\t\t\tcontinue",
    "\t\t\t*failed = append(*failed, trial.rejections...)\n\t\t\tdiscard(candidate, trial)\n\t\t\tcontinue")
add("R2 the search that ranks does not note a candidate in which the job could wait and that fails when it is tried again (shows only when the second trial in a candidate fails where the first worked, which needs a trial that is not repeatable)", R,
    "\t\t*failed = append(*failed, trial.rejections...)\n\t\tretryNotes.failedTrial(candidate.hyperNode, trial)\n\t\tdiscard(candidate.rankedHyperNode, trial)",
    "\t\t*failed = append(*failed, trial.rejections...)\n\t\tdiscard(candidate.rankedHyperNode, trial)", uncovered=True)

# order_retry.go: the order of a trial
add("O1 the subJobs that go first go in the opposite order", O,
    "\t\treturn lFirst && l < r\n", "\t\treturn lFirst && l > r\n")
add("O2 the subJobs that go first go last", O,
    "\t\tif lFirst != rFirst {\n\t\t\treturn lFirst\n\t\t}", "\t\tif lFirst != rFirst {\n\t\t\treturn rFirst\n\t\t}")
add("O3 a subJob with tasks left is handled again before the subJobs that were not handled", O,
    "\tif s.ordered {\n\t\ts.sequence = append(s.sequence, subJob)\n\t\treturn\n\t}",
    "\tif s.ordered {\n\t\ts.sequence = append([]*api.SubJobInfo{subJob}, s.sequence...)\n\t\treturn\n\t}")
# notes
add("O4 the rejections of the trials that failed are not kept for the retry", O,
    "\t\tn.rejections[n.layer][hyperNode.Name] = trial.rejections\n", "")
add("O5 a candidate without a blocked subJob is tried again", O,
    "\tif len(trial.blocked) > 0 {\n\t\tn.candidates = append(", "\tif true {\n\t\tn.candidates = append(")
# promoted set
add("O6 a subJob has its own tier limit in a narrower candidate", O,
    "\t\tif hard, tier := subJob.IsHardTopologyMode(); hard && tier < limit {", "\t\tif hard, tier := subJob.IsHardTopologyMode(); hard {")
add("O7 every subJob has the tier of the candidate as its limit", O,
    "\t\tif hard, tier := subJob.IsHardTopologyMode(); hard && tier < limit {", "\t\tif hard, tier := subJob.IsHardTopologyMode(); hard && tier < limit && false {")
add("O8 the retry makes one step more than the job has subJobs", O,
    "\t\tif p.steps >= p.maxSteps {", "\t\tif p.steps >= p.maxSteps+1 {")
add("O9 the summary reports one step more", O,
    "\t\tmaxSteps:  len(queue),", "\t\tmaxSteps:  len(queue) + 1,")
add("O10 a trial without a blocked subJob does not end the retry", O,
    "\t\tif len(blocked) == 0 {\n\t\t\treturn nil, orderRetryNothingBlocked\n\t\t}\n", "")
add("O11 a promoted subJob that is blocked again ends the retry although it can move", O,
    "\t\tmove := again && p.canMoveForward(blocked)", "\t\tmove := false")
add("O12 a promoted subJob that is blocked again does not end the retry when it is first already", O,
    "\t\tif p.promoted.Has(id) && len(p.order) > 0 && p.order[0] != id {", "\t\tif p.promoted.Has(id) && len(p.order) > 0 {")
add("O13 an order that was tried before is tried again", O,
    "\t\tif !tried {\n\t\t\treturn p.order, \"\"\n\t\t}", "\t\tif !tried || true {\n\t\t\treturn p.order, \"\"\n\t\t}")
add("O14 what the search found in the order of the worksheet is not remembered", O,
    "\t\tif candidate.asOrdered {\n\t\t\tpromoted.remember(nil, candidate.blocked)\n\t\t}\n", "")
add("O15 what a retry found is not remembered", O,
    "\t\t\tpromoted.remember(first, blocked)\n", "")
add("O16 a promoted subJob that is blocked again keeps its tier limit", O,
    "\t\tif move && p.promoted.Has(id) {\n\t\t\tp.moved.Insert(id)\n\t\t}\n", "")
add("O17 a subJob that is blocked for the first time beside one that moves, moves as well", O,
    "\t\tif move && p.promoted.Has(id) {", "\t\tif move {")
add("O18 of the promoted subJobs the one with the wider tier limit goes first", O,
    "\t\t\treturn limit(l) < limit(r)", "\t\t\treturn limit(l) > limit(r)")
add("O19 the tier limit does not order the promoted subJobs", O,
    "\t\tif limit(l) != limit(r) {\n\t\t\treturn limit(l) < limit(r)\n\t\t}\n", "\t\tif limit(l) != limit(r) && false {\n\t\t\treturn limit(l) < limit(r)\n\t\t}\n")
add("O20 of the promoted subJobs the one that was blocked earlier goes first", O,
    "\t\t\treturn p.blockedAt[l][0] > p.blockedAt[r][0]", "\t\t\treturn p.blockedAt[l][0] < p.blockedAt[r][0]")
add("O21 of the subJobs blocked in one trial the one that was blocked later goes first", O,
    "\t\treturn p.blockedAt[l][1] < p.blockedAt[r][1]", "\t\treturn p.blockedAt[l][1] > p.blockedAt[r][1]")
# needs every subJob
add("O22 a job that needs every task is not taken to need every subJob", O,
    "\tif int(job.MinAvailable) >= len(job.Tasks) {\n\t\treturn true\n\t}\n", "")
add("O23 a job whose policies need every SubGroup is not taken to need every subJob", O,
    "\t\t\treturn false\n\t\t}\n\t}\n\treturn true\n}", "\t\t\treturn false\n\t\t}\n\t}\n\treturn false\n}")
add("O24 a job that needs fewer SubGroups than a policy has is taken to need every subJob", O,
    "\t\tif job.MinSubJobs[subJob.GID] < subJobsOfPolicy[subJob.GID] || ssn.SubJobReady(job, subJob) {", "\t\tif ssn.SubJobReady(job, subJob) {")
add("O24b a SubGroup that is ready already is taken for one the job still needs", O,
    "\t\tif job.MinSubJobs[subJob.GID] < subJobsOfPolicy[subJob.GID] || ssn.SubJobReady(job, subJob) {", "\t\tif job.MinSubJobs[subJob.GID] < subJobsOfPolicy[subJob.GID] {")
# no trace
add("O25 the fit errors of the search are not put back", O,
    "\tjob.JobFitErrors = left.jobFitErrors\n\tjob.NodesFitErrors = left.nodesFitErrors\n", "")
add("O26 the last transactions of the search are not put back", O,
    "\t\ttask.LastTransaction = left.lastTransactions[id]\n", "")
add("O27 the nodes in the pods are not put back", O,
    "\t\tif node, found := left.podNodes[id]; found && task.Pod != nil {", "\t\tif node, found := left.podNodes[id]; found && task.Pod != nil && false {")
add("O28 the nominations are not put back", O,
    "\tleft.nominations.restore()\n\talloc.recorder.RestoreSubJobDecisions(job.UID, left.decisions)\n",
    "\talloc.recorder.RestoreSubJobDecisions(job.UID, left.decisions)\n")
add("O29 the decisions of the Recorder are not put back (equivalent: a job that is not placed is not searched again in the session, and the decisions are read only when a job is committed)", O,
    "\talloc.recorder.RestoreSubJobDecisions(job.UID, left.decisions)\n", "", equivalent=True)
add("O30 the decisions of an earlier trial in the candidate are kept", O,
    "\t\t\talloc.recorder.ClearSubJobDecisions(job.UID, hyperNode.Name)\n", "")
# the retry
add("O31 the subJobs of a trial of the retry are not scored where they have one candidate", O,
    "jobHyperNodeFitErrorBaseline, true,\n\t\t\t\t&subJobOrder{", "jobHyperNodeFitErrorBaseline, false,\n\t\t\t\t&subJobOrder{")
add("O32 the last transactions of the trials that were given up are kept by a job the retry places", O,
    "\t\t\t\tkeepJobWinner(job)\n\t\t\t\tfinalStmt := framework.NewStatement(ssn)", "\t\t\t\tfinalStmt := framework.NewStatement(ssn)")
add("O33 the statements of the trial that is kept are not returned", O,
    "\t\t\t\tfinalStmt.Merge(trial.statements...)\n\t\t\t\tjobWorksheet.ShallowCopyFrom(trial.worksheet)", "\t\t\t\tjobWorksheet.ShallowCopyFrom(trial.worksheet)")
add("O34 the worksheet of the trial that is kept is not taken over", O,
    "\t\t\t\tfinalStmt.Merge(trial.statements...)\n\t\t\t\tjobWorksheet.ShallowCopyFrom(trial.worksheet)", "\t\t\t\tfinalStmt.Merge(trial.statements...)")
add("O35 the rejections of the trials of the retry that failed are not added to those of the job (equivalent: a job with such a trial is either placed, and the rejections of failed trials are dropped, or kept out of the cache)", O,
    "\t\t\t*failed = append(*failed, trial.rejections...)\n\t\t\tklog.V(4).InfoS(\"Job does not fit hyperNode with another order", "\t\t\tklog.V(4).InfoS(\"Job does not fit hyperNode with another order", equivalent=True)
add("O36 a trial that ended at its first subJob does not end the retry", O,
    "\t\t\tif trial.frontUnplaced {\n", "\t\t\tif false {\n")
add("O37 a job that was tried again and is not placed is cached", O,
    "\t\tleft.restore(alloc)\n\t\tssn.MarkJobUncacheable(job.UID)\n", "\t\tleft.restore(alloc)\n")
add("O38 a job that was not tried again is kept out of the cache", O,
    "\tif left != nil {\n\t\tleft.restore(alloc)\n\t\tssn.MarkJobUncacheable(job.UID)\n\t}\n", "\tif left != nil {\n\t\tleft.restore(alloc)\n\t}\n\tssn.MarkJobUncacheable(job.UID)\n")
add("O39 the rejections of the trial of the search in the candidate are recorded with the trial that is kept", O,
    "\tdelete(rejections, candidate.hyperNode.Name)\n", "")
add("O40 the rejections of the trial that is kept are not recorded", O,
    "\tif len(trial.rejections) > 0 {\n\t\tif rejections == nil {\n\t\t\trejections = make(map[string][]unschedulable.Rejection)\n\t\t}\n\t\trejections[candidate.hyperNode.Name] = trial.rejections\n\t}\n", "")
add("O41 the rejections of the other candidates of the layer are not recorded", O,
    "\trejections := maps.Clone(n.rejections[candidate.layer])\n", "\tvar rejections map[string][]unschedulable.Rejection\n")
add("O42 the end of a retry is not counted", O,
    "\tmetrics.RegisterSubJobOrderRetryCandidate(end)\n", "")
add("O43 the retries of a candidate are counted from one", O,
    "\t\tretries := 0\n\t\tfor {\n\t\t\tfirst, end := promoted.next(blocked)", "\t\tretries := 1\n\t\tfor {\n\t\t\tfirst, end := promoted.next(blocked)")
add("O44 what the retry left in an earlier candidate is kept as what the search left", O,
    "\t\t\tif left == nil {\n\t\t\t\tleft = alloc.captureSearchLeft(job, jobWorksheet)\n\t\t\t}", "\t\t\tif left == nil || retries == 1 {\n\t\t\t\tleft = alloc.captureSearchLeft(job, jobWorksheet)\n\t\t\t}")

add("O45 the fit errors of the tasks that the search left are not copied (equivalent: every trial begins with a map of its own, JobInfo.ResetFitErr, so the map the search left is not written to)", O,
    "\t\tnodesFitErrors:   maps.Clone(job.NodesFitErrors),", "\t\tnodesFitErrors:   job.NodesFitErrors,", equivalent=True)
add("O46 the candidates are tried again from the last one that was noted", O,
    "\tfor _, candidate := range notes.candidates {\n\t\thyperNode := candidate.hyperNode", "\tfor i := len(notes.candidates) - 1; i >= 0; i-- {\n\t\tcandidate := notes.candidates[i]\n\t\thyperNode := candidate.hyperNode")
add("O47 the summary reports one kind more", O,
    "\treturn len(p.queue)\n}", "\treturn len(p.queue) + 1\n}")
add("O48 the retry goes on in the next candidate after a trial that works", O,
    "\t\t\t\talloc.adoptJobWinner(job, hyperNode.Name, notes.rejectionsWithWinner(candidate, trial))\n\t\t\t\treturn finalStmt", "\t\t\t\talloc.adoptJobWinner(job, hyperNode.Name, notes.rejectionsWithWinner(candidate, trial))\n\t\t\t\t_ = finalStmt\n\t\t\t\tbreak")
add("O49 a trial that leaves the job waiting does not count as one that works", O,
    "\t\t\tif alloc.jobTrialSucceeded(job, trial) {\n\t\t\t\talloc.endOrderRetry(", "\t\t\tif alloc.jobTrialSucceeded(job, trial) && ssn.JobReady(job) {\n\t\t\t\talloc.endOrderRetry(")
add("O50 the trials that were given up are not discarded", O,
    "\t\t\tfor _, stmt := range trial.statements {\n\t\t\t\tstmt.Discard()\n\t\t\t}\n\t\t\t*failed", "\t\t\t*failed")

# recorder.go
add("C1 the decisions of a HyperNode are not cleared", C,
    "\tdelete(d.subJobDecisions[job], hyperNodeForJob)\n", "")
add("C2 the snapshot shares the decisions of a HyperNode with the Recorder", C,
    "\t\tsnapshot[hyperNodeForJob] = maps.Clone(subJobs)", "\t\tsnapshot[hyperNodeForJob] = subJobs\n\t\t_ = maps.Clone(subJobs)")
add("C3 restoring a job that had no decisions keeps those of the trials", C,
    "\tif snapshot == nil {\n\t\tdelete(d.subJobDecisions, job)\n\t\treturn\n\t}", "\tif snapshot == nil {\n\t\treturn\n\t}")

# metrics.go
MP = dict(package="./pkg/scheduler/metrics/", pattern="TestRegisterSubJobOrderRetry")
add("M1 an unknown end reason is counted", M,
    "\t\tSubJobOrderRetryStepBound:\n\tdefault:\n\t\treturn\n\t}\n\tsubJobOrderRetryCandidates", "\t\tSubJobOrderRetryStepBound:\n\tdefault:\n\t}\n\tsubJobOrderRetryCandidates", **MP)
add("M2 an end reason is not counted", M,
    "\tcase SubJobOrderRetrySucceeded,\n\t\tSubJobOrderRetryFrontUnplaced,", "\tcase SubJobOrderRetrySucceeded:\n\t\treturn\n\tcase SubJobOrderRetryFrontUnplaced,", **MP)
add("M3 a trial of the retry is not counted by the counter of the trials", M,
    "\tsubJobOrderRetryTrials.Inc()\n", "", **MP)

# The fixes after the code review (subagents/p9-code-review.md, p9-review-dispositions.md).
add("N1 (A1) the trial of the search stands for the trial in the order of the worksheet although it handed a subJob out again before another", O,
    "\t\tif candidate.asOrdered {\n", "\t\tif true {\n")
add("N2 (A1) the trial of the search never stands for the trial in the order of the worksheet", O,
    "asOrdered: !trial.otherSequence,", "asOrdered: false,")
add("N3 (A1, S2-1) the subJobs the queue hands out are not compared with those an order hands out", O,
    "\t\tif len(s.expected) == 0 || s.expected[0] != subJob.UID {\n\t\t\ts.diverged = true", "\t\tif false {\n\t\t\ts.diverged = true")
add("N4 (A1, S2-1) the subJobs an order hands out first are not kept", O,
    "\t\t\tfor _, subJob := range queueOrder(worksheet) {\n\t\t\t\tsubJobs.expected = append(subJobs.expected, subJob.UID)\n\t\t\t}\n", "")
add("N5 (A1, S2-1) a subJob that is taken back with tasks left is not expected again", O,
    "\tif s.noted {\n\t\ts.expected = append(s.expected, subJob.UID)\n\t}\n", "")
add("N5b (S2-1) a subJob that was handed out as an order does stays the next one expected", O,
    "\t\t} else {\n\t\t\ts.expected = s.expected[1:]\n\t\t}\n", "\t\t}\n")
add("N5c (S2-1) a subJob that is taken back goes before those that were taken back earlier", O,
    "\tif s.noted {\n\t\ts.expected = append(s.expected, subJob.UID)\n\t}\n", "\tif s.noted {\n\t\ts.expected = append([]api.SubJobID{subJob.UID}, s.expected...)\n\t}\n")
add("N6 (A1) a trial does not tell that it handed the subJobs out in another sequence", A,
    "\t\ttrial.otherSequence = subJobs.diverged\n", "")
add("N7 (A2) a trial of the retry does not start from the nominations the search left", O,
    "\t\t\tleft.nominations.restore()\n", "")
add("N8 (A3) the trials of the retry are not counted", O,
    "\t\t\tmetrics.RegisterSubJobOrderRetryTrial()\n", "")
add("N9 (A4) a candidate in which no trial was made is logged at verbosity 3", O,
    "\tif retries > 0 {\n\t\tverbosity = 3\n\t}", "\tif true {\n\t\tverbosity = 3\n\t}")
add("N10 (A4) a candidate in which a trial was made is logged at verbosity 4 only", O,
    "\tif retries > 0 {\n\t\tverbosity = 3\n\t}", "\tif retries > 0 {\n\t\tverbosity = 4\n\t}")
add("N11 (A5) notes are made for a job without SubGroup policy (equivalent: such a job has one subJob, which is never blocked after another, so no candidate is noted and the retry is not entered; only the memory of the notes differs)", A,
    "\treturn alloc.options.orderRetry && job.ContainsSubJobPolicy()\n", "\treturn alloc.options.orderRetry\n", equivalent=True)
add("N12 (A5) the retry is made without the argument", A,
    "\treturn alloc.options.orderRetry && job.ContainsSubJobPolicy()\n", "\treturn job.ContainsSubJobPolicy()\n")
add("N13 the HyperNode that a trial of the retry wrote into a task is not put back", O,
    "\t\t\ttask.JobAllocatedHyperNode = hyperNode\n", "\t\t\t_ = hyperNode\n")

for x in m:
    x.pop("uncovered", None) if x.get("uncovered") is False else None
pathlib.Path(sys.argv[1]).write_text(json.dumps(m, indent=1) + "\n")
print(len(m), "mutations")
