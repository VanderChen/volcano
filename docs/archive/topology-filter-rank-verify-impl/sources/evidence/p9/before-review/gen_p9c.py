import json, pathlib, sys
O = "pkg/scheduler/actions/allocate/order_retry.go"
P = "pkg/scheduler/actions/allocate/order_retry_prechecks.go"
M = "pkg/scheduler/metrics/metrics.go"
# The mutations of P9a (mutations-p9a.json, argv[2]) come first: the retry must still notice them with the checks in
# front of it. The tier limit moved into a function of its own.
m = json.loads(pathlib.Path(sys.argv[2]).read_text())
for x in m:
    if x["name"].startswith(("O6 ", "O7 ")):
        x["old"] = x["old"].replace("\t\tif hard, tier", "\tif hard, tier")
        x["new"] = x["new"].replace("\t\tif hard, tier", "\tif hard, tier")
    if x["name"].startswith("M1 "):
        x["old"] = x["old"].replace("SubJobOrderRetryStepBound:\n\tdefault:", "SubJobOrderRetryCount:\n\tdefault:")
        x["new"] = x["new"].replace("SubJobOrderRetryStepBound:\n\tdefault:", "SubJobOrderRetryCount:\n\tdefault:")
def add(name, file, old, new, **extra):
    m.append(dict(name=name, file=file, old=old, new=new, **extra))

# order_retry.go: when the checks are made and what follows from them
add("P1 the checks are made for a job that is ready without one of its subJobs", O,
    "\tif needsEvery {\n\t\tchecks = alloc.newRetryPrechecks(", "\tif true {\n\t\tchecks = alloc.newRetryPrechecks(")
add("P2 no candidate is kept out of the retry", O,
    "\t\tif reason := checks.skip(hyperNode); reason != \"\" {", "\t\tif reason := checks.skip(hyperNode); reason != \"\" && false {")
add("P3 a candidate that is kept out is not reported", O,
    "\t\t\talloc.endOrderRetry(job, hyperNode, promoted, 0, reason)\n", "")
add("P4 the candidates after one that is kept out are not looked at", O,
    "\t\t\t\talloc.noteLeftOutOfRetry(jobWorksheet)\n\t\t\t}\n\t\t\tcontinue", "\t\t\t\talloc.noteLeftOutOfRetry(jobWorksheet)\n\t\t\t}\n\t\t\tbreak")
add("P5 the tasks of a job of which a candidate was left out for its resources are not noted for the cache", O,
    "\t\t\tif reason != orderRetrySameNodes {\n\t\t\t\talloc.noteLeftOutOfRetry(jobWorksheet)\n\t\t\t}\n", "")
add("P6 the tasks are noted as well when a candidate is left to a narrower one with the same nodes", O,
    "\t\t\tif reason != orderRetrySameNodes {", "\t\t\tif true {")
add("P7 the tasks are noted without the unschedulable job cache (equivalent: what is noted is read only when the rejections of a job are recorded, which needs the cache)", O,
    "\tif !alloc.session.RejectionTrackingEnabled() {\n\t\treturn\n\t}\n\tfor _, subJobWorksheet := range jobWorksheet.subJobWorksheets {", "\tfor _, subJobWorksheet := range jobWorksheet.subJobWorksheets {", equivalent=True)

# order_retry_prechecks.go: what must be placed
add("P8 a job that needs every task is taken to need as few tasks of a subJob as make it ready", P,
    "\tneedsEveryTask := int(job.MinAvailable) >= len(job.Tasks)\n", "\tneedsEveryTask := false\n")
add("P9 a subJob is taken to need every task it has left", P,
    "\t\tif !needsEveryTask {\n\t\t\tneeded = min(tasks,", "\t\tif false {\n\t\t\tneeded = min(tasks,")
add("P10 the tasks that request most are taken for those that must be placed", P,
    "\t\t\tslices.Sort(values)\n", "\t\t\tslices.Sort(values)\n\t\t\tslices.Reverse(values)\n")
add("P11 tasks behind a scheduling gate are counted like the others (shows only for a job with a task behind a Volcano scheduling gate, which the fixtures of the retry do not have)", P,
    "\t\t\tif task.SchGated {\n\t\t\t\tchecks.noBound = true\n\t\t\t\treturn checks\n\t\t\t}\n", "", uncovered=True)

# the usable nodes
add("P12 a candidate with the usable nodes of one before it is tried again", P,
    "\tif c.seen.Has(key) {\n\t\treturn orderRetrySameNodes\n\t}", "\tif false {\n\t\treturn orderRetrySameNodes\n\t}")
add("P13 the usable nodes of a candidate are not remembered", P,
    "\tc.seen.Insert(key)\n", "")
add("P14 the nodes the job or its queue cannot use count for a candidate", P,
    "\tnodes := c.view.verifyNodes(candidate.Name)\n", "\tnodes := c.view.allNodes(candidate.Name)\n")
add("P15 the nodes the job or its queue cannot use count for the HyperNodes inside a candidate", P,
    "\t\t\tfree = append(free, freeResources(c.view.verifyNodes(hyperNode)))", "\t\t\tfree = append(free, freeResources(c.view.allNodes(hyperNode)))")

# the capacity
add("P16 the capacity is not checked", P,
    "\t\tif need > 0 && free.holds(name, need) < 1 {", "\t\tif false {")
add("P17 resources that are being released do not count as free", P,
    "\t\tfutureIdle := node.FutureIdle()\n", "\t\tfutureIdle := node.Idle\n")
add("P18 a resource that no node has free is not known to be short", P,
    "\tif f.uncounted.Has(name) {\n\t\treturn math.Inf(1)\n\t}", "\tif _, found := f.amounts[name]; !found || f.uncounted.Has(name) {\n\t\treturn math.Inf(1)\n\t}")
add("P19 a resource of which a node has too much to count is counted (shows only on a node with 2^53 or more of a resource free, in thousandths for a scalar resource)", P,
    "\t\t\tif node.Idle.Get(name)+node.Releasing.Get(name) >= maxCountable {\n\t\t\t\tfree.uncounted.Insert(name)\n\t\t\t\tcontinue\n\t\t\t}\n", "", uncovered=True)
add("P20 a resource of which the nodes have too much in all to count is counted (shows only with 2^53 or more of a resource free in a candidate)", P,
    "\t\tif amount >= maxCountable {\n\t\t\tfree.uncounted.Insert(name)\n\t\t}", "\t\tif false {\n\t\t\tfree.uncounted.Insert(name)\n\t\t}", uncovered=True)

# the count
add("P21 the count is not taken", P,
    "\tif !c.holdsEverySubJob(candidate) {", "\tif false {")
add("P22 the subJobs are counted against the candidate as a whole", P,
    "func (c *retryPrechecks) hyperNodesOfTier(hyperNode *api.HyperNodeInfo, limit int, hyperNodes []string) []string {\n\tif hyperNode.Tier() <= limit {",
    "func (c *retryPrechecks) hyperNodesOfTier(hyperNode *api.HyperNodeInfo, limit int, hyperNodes []string) []string {\n\tif true {")
add("P23 a subJob that may use a wider tier is counted with those that must fit the narrower one", P,
    "\t\t\t\tif need := unit.need[name]; need > 0 && tierLimit(unit.subJob, candidate) <= limit {", "\t\t\t\tif need := unit.need[name]; need > 0 {")
add("P26 an amount goes into what is free once more than it does", P,
    "\treturn math.Floor((f.amounts[name] + fitMargin) / amount)", "\treturn math.Ceil((f.amounts[name] + fitMargin) / amount)")
add("P27 one subJob fewer is counted", P,
    "\t\t\t\tif float64(i+1) > room {", "\t\t\t\tif float64(i) > room {")
add("P28 the subJobs that need most come last", P,
    "\t\t\tslices.SortFunc(amounts, func(l, r float64) int { return cmp.Compare(r, l) })", "\t\t\tslices.SortFunc(amounts, func(l, r float64) int { return cmp.Compare(l, r) })")
add("P29 every subJob of an amount is counted on its own (equivalent: of the subJobs that need the same amount, the last one counts most against the same room)", P,
    "\t\t\t\tif i+1 < len(amounts) && amounts[i+1] == amount {\n\t\t\t\t\tcontinue\n\t\t\t\t}\n", "", equivalent=True)

# metrics.go
MP = dict(package="./pkg/scheduler/metrics/", pattern="TestRegisterSubJobOrderRetry")
add("M3 a reason why a candidate is not tried again is not counted", M,
    "\t\tSubJobOrderRetryStepBound,\n\t\tSubJobOrderRetrySameNodes,\n\t\tSubJobOrderRetryCapacity,\n\t\tSubJobOrderRetryCount:\n\tdefault:",
    "\t\tSubJobOrderRetryStepBound,\n\t\tSubJobOrderRetrySameNodes,\n\t\tSubJobOrderRetryCapacity:\n\tdefault:", **MP)

pathlib.Path(sys.argv[1]).write_text(json.dumps(m, indent=1) + "\n")
print(len(m), "mutations")
