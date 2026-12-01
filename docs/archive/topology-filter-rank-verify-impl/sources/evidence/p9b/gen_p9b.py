import json, pathlib, sys
O = "pkg/scheduler/actions/allocate/order_retry.go"
K = "pkg/scheduler/actions/allocate/order_retry_kinds.go"
F = "pkg/scheduler/framework/session_plugins.go"
PL = "pkg/scheduler/plugins/"
# The mutations of P9a and P9c (mutations-p9c.json, argv[2]) come first: they must still be noticed with kinds.
m = json.loads(pathlib.Path(sys.argv[2]).read_text())
# Five of them are written for the rule with kinds.
changed = {
    "O9 ": ("\"maxSteps\", promoted.maxSteps)", "\"maxSteps\", promoted.maxSteps+1)"),
    "O12 ": ("\t\tfor _, ahead := range p.order {\n\t\t\tif ahead == id {\n\t\t\t\tbreak\n\t\t\t}",
             "\t\tfor _, ahead := range p.order {\n\t\t\tif ahead == id {\n\t\t\t\treturn true\n\t\t\t}"),
    "O16 ": ("\t\t\tif move {\n\t\t\t\tp.moved.Insert(id)\n\t\t\t}\n", ""),
    "O17 ": ("\t\tp.promoted.Insert(id)\n\t\tp.blockedAt[id] = [2]int{p.steps, place}\n\t}",
             "\t\tif move {\n\t\t\tp.moved.Insert(id)\n\t\t}\n\t\tp.promoted.Insert(id)\n\t\tp.blockedAt[id] = [2]int{p.steps, place}\n\t}"),
    "O47 ": ("\treturn p.kindCount\n}", "\treturn p.kindCount + 1\n}"),
}
for x in m:
    for prefix, (old, new) in changed.items():
        if x["name"].startswith(prefix):
            x["old"], x["new"] = old, new
def add(name, file, old, new, **extra):
    m.append(dict(name=name, file=file, old=old, new=new, **extra))

# order_retry.go: kinds in the rule
add("K1 a kind takes one step, however many members it has", O,
    "\t\tfor promoted := 1; promoted < count; promoted *= 2 {\n\t\t\tp.maxSteps++\n\t\t}\n", "\t\tfor promoted := 1; promoted < count; promoted *= 2 {\n\t\t}\n")
add("K2 a kind takes a step for every member", O,
    "\t\tfor promoted := 1; promoted < count; promoted *= 2 {", "\t\tfor promoted := 1; promoted < count; promoted++ {")
add("K3 the subJobs are counted for the kinds", O,
    "\tp.kindCount = len(members)\n", "\tp.kindCount = len(queue)\n")
add("K4 every subJob is a kind of its own in the rule", O,
    "\t\tif !found {\n\t\t\tnumber = len(members)", "\t\tif !found || true {\n\t\t\tnumber = len(members)")
add("K5 an order is remembered by its subJobs, not by their kinds", O,
    "\t\tkey.WriteString(strconv.Itoa(p.kind[id]))", "\t\tkey.WriteString(strconv.Itoa(p.kind[id]) + string(id))")
add("K6 the first place is remembered for every subJob that was blocked", O,
    "\t\tplaces = append(places, place[id])", "\t\tplaces = append(places, 0*place[id])")
add("K7 the result of an order that was tried is read by the places of the queue", O,
    "\t\t\tblocked = append(blocked, order[place])", "\t\t\tblocked = append(blocked, p.queue[place])")
add("K8 a promoted subJob that is blocked again moves before subJobs of its own kind", O,
    "\t\t\tif p.kind[ahead] != p.kind[id] {\n\t\t\t\treturn true", "\t\t\tif true {\n\t\t\t\treturn true")
add("K9 the promoted members of a kind are not doubled", O,
    "\t\t} else if had[p.kind[id]] > 0 {\n\t\t\tdoubled.Insert(p.kind[id])", "\t\t} else if had[p.kind[id]] > 0 && false {\n\t\t\tdoubled.Insert(p.kind[id])")
add("K10 a kind without promoted members is doubled as well (equivalent: twice none is none)", O,
    "\t\t} else if had[p.kind[id]] > 0 {\n\t\t\tdoubled.Insert(p.kind[id])", "\t\t} else {\n\t\t\tdoubled.Insert(p.kind[id])", equivalent=True)
add("K11 the members that join come from the front of the queue", O,
    "\t\tfor i := len(p.queue) - 1; i >= 0; i-- {\n\t\t\tid := p.queue[i]\n\t\t\tif kind := p.kind[id]; doubled.Has(kind)",
    "\t\tfor i := 0; i < len(p.queue); i++ {\n\t\t\tid := p.queue[i]\n\t\t\tif kind := p.kind[id]; doubled.Has(kind)")
add("K12 one member more than twice as many is promoted", O,
    "have[kind] < 2*had[kind] {", "have[kind] < 2*had[kind]+1 {")
add("K13 three times as many members are promoted", O,
    "have[kind] < 2*had[kind] {", "have[kind] < 3*had[kind] {")
add("K14 every kind with promoted members is doubled, not only one of which another member is blocked", O,
    "\t\t\tif kind := p.kind[id]; doubled.Has(kind) && !p.promoted.Has(id)", "\t\t\tif kind := p.kind[id]; !p.promoted.Has(id)")
add("K15 the members that join go before the subJobs that were blocked", O,
    "\t\tplace := len(blocked)\n", "\t\tplace := -len(p.queue)\n")
add("K16 the members that join keep no step", O,
    "\t\t\tif joined.Has(id) {\n\t\t\t\tp.blockedAt[id] = [2]int{p.steps, place}\n", "\t\t\tif joined.Has(id) {\n")
add("K17 the members that join share one place (equivalent: the order is made from the queue by a stable sort, so they stay in its order)", O,
    "\t\t\t\tp.blockedAt[id] = [2]int{p.steps, place}\n\t\t\t\tplace++\n", "\t\t\t\tp.blockedAt[id] = [2]int{p.steps, place}\n", equivalent=True)
add("K18 the kinds are not computed: every subJob is like every other", O,
    "\tkinds := alloc.subJobKinds(queue, jobWorksheet)\n", "\tkinds := map[api.SubJobID]string{}\n")

# order_retry_kinds.go: when a subJob is a kind of its own
add("S1 the subJobs are compared although a plugin has not declared what it reads", K,
    "\tif !keys.complete || worksheet == nil || worksheet.tasks == nil {", "\tif worksheet == nil || worksheet.tasks == nil {")
add("S2 a subJob that is placed in part is compared", K,
    "\tif subJob.AllocatedHyperNode != \"\" || subJob.NominatedHyperNode", "\tif subJob.NominatedHyperNode")
add("S3 a subJob that is nominated to a HyperNode is compared", K,
    "subJob.AllocatedHyperNode != \"\" || subJob.NominatedHyperNode != \"\" || worksheet", "subJob.AllocatedHyperNode != \"\" || worksheet")
add("S4 a subJob with tasks that run is compared by the tasks it has left", K,
    " || worksheet.tasks.Len() != len(subJob.Tasks) {", " {")
add("S5 a task that is not comparable is left out of the kind", K,
    "\t\tif !comparable {\n\t\t\treturn kindOfItsOwn(subJob)\n\t\t}", "\t\tif !comparable {\n\t\t\tcontinue\n\t\t}")
add("S6 (S2-3) the tasks of a subJob are compared whatever their order", K,
    "\t\tkindsOfTasks = append(kindsOfTasks, kind)\n\t}\n\treturn fmt.Sprintf(", "\t\tkindsOfTasks = append(kindsOfTasks, kind)\n\t}\n\tsort.Strings(kindsOfTasks)\n\treturn fmt.Sprintf(")
add("S9 (N18) every subJob gets a number of its own for its kind", K,
    "\t\tnumber, found := numbers[kind]\n\t\tif !found {", "\t\tnumber, found := numbers[kind]\n\t\tif !found || true {")
add("S10 (N18) every kind gets the same number", K,
    "\t\t\tnumber = strconv.Itoa(len(numbers))\n", "\t\t\tnumber = strconv.Itoa(0 * len(numbers))\n")
add("S7 the policy is not part of the kind", K,
    "\treturn fmt.Sprintf(\"policy/%s/%s\", subJob.GID, strings.Join(kindsOfTasks, \"\\n\"))", "\treturn fmt.Sprintf(\"policy/%s/%s\", \"\", strings.Join(kindsOfTasks, \"\\n\"))")
add("S8 the kind of a subJob that is like no other does not name it", K,
    "\treturn \"subJob/\" + string(subJob.UID)", "\treturn \"subJob/\"")

# order_retry_kinds.go: what makes a task not comparable
add("T1 a task that is nominated to a node is compared", K,
    "\tif pod.Status.NominatedNodeName != \"\" || len(spec.ResourceClaims) > 0", "\tif len(spec.ResourceClaims) > 0")
add("T2 a task with a ResourceClaim is compared", K,
    "pod.Status.NominatedNodeName != \"\" || len(spec.ResourceClaims) > 0 || len(", "pod.Status.NominatedNodeName != \"\" || len(")
add("T3 a task with a topology spread constraint is compared", K,
    " || len(spec.TopologySpreadConstraints) > 0 {", " {")
add("T4 a task with pod affinity is compared", K,
    "(spec.Affinity.PodAffinity != nil || spec.Affinity.PodAntiAffinity != nil)", "(spec.Affinity.PodAntiAffinity != nil)")
add("T5 a task with pod anti-affinity is compared", K,
    "(spec.Affinity.PodAffinity != nil || spec.Affinity.PodAntiAffinity != nil)", "(spec.Affinity.PodAffinity != nil)")
add("T6 a task with a PersistentVolumeClaim is compared", K,
    "\t\tif volume.PersistentVolumeClaim != nil || volume.Ephemeral != nil {", "\t\tif volume.Ephemeral != nil {")
add("T7 a task with an ephemeral volume is compared", K,
    "\t\tif volume.PersistentVolumeClaim != nil || volume.Ephemeral != nil {", "\t\tif volume.PersistentVolumeClaim != nil {")

# order_retry_kinds.go: what two tasks are compared by
add("T8 the volumes are not compared", K, "\t\tvolumes = append(volumes, volume.VolumeSource)\n", "")
add("T9 the images are not compared", K, "\t\t\timages = append(images, container.Image)\n", "")
add("T10 the host ports are not compared", K, "\t\t\t\tif port.HostPort != 0 {", "\t\t\t\tif false {")
add("T11 the init containers are not looked at", K,
    "[][]v1.Container{spec.InitContainers, spec.Containers}", "[][]v1.Container{spec.Containers}")
add("T12 every label is compared", K,
    "\t\t\tif keys.Has(key) {\n\t\t\t\tvalues[key] = value", "\t\t\tif true {\n\t\t\t\tvalues[key] = value")
add("T13 no label is compared", K, "Labels: read(pod.Labels, keys.labels), ", "Labels: nil, ")
add("T14 no annotation is compared", K, "Annotations: read(pod.Annotations, keys.annotations),", "Annotations: nil,")
for i, (what, old, new) in enumerate([
    ("requests", "Request: task.InitResreq.String(),", "Request: \"\","),
    ("role", "Role:    task.TaskRole, ", "Role:    \"\", "),
    ("priority", "Priority: task.Priority,", "Priority: 0,"),
    ("preemptable flag", "Preemptable: task.Preemptable, ", "Preemptable: false, "),
    ("revocable zone", "RevocableZone: task.RevocableZone, ", "RevocableZone: \"\", "),
    ("NUMA policy", "Numa: fmt.Sprintf(\"%+v\", task.NumaInfo),", "Numa: \"\","),
    ("annotation of the queue allocation gate", "QueueAllocationGate: api.HasQueueAllocationGateAnnotation(pod),", "QueueAllocationGate: false,"),
    ("scheduler name", "SchedulerName:       spec.SchedulerName, ", "SchedulerName:       \"\", "),
    ("scheduling gates", "SchedulingGates: spec.SchedulingGates,", "SchedulingGates: nil,"),
    ("node selector", "NodeSelector: spec.NodeSelector, ", "NodeSelector: nil, "),
    ("node affinity", "\t\tnodeAffinity = spec.Affinity.NodeAffinity\n", "\t\t_ = spec.Affinity.NodeAffinity\n"),
    ("tolerations", "Tolerations: spec.Tolerations,", "Tolerations: nil,"),
    ("host network", "HostNetwork: spec.HostNetwork, ", "HostNetwork: false, "),
]):
    add(f"T{15 + i} the {what} of two tasks is not compared", K, old, new)

# order_retry_kinds.go: the keys that are read
add("Q1 the label selectors of the tasks of the jobs are not read", K,
    "\t\tfor _, task := range job.Tasks {\n\t\t\tinsertSelectorKeysOfPod(keys.labels, task.Pod)\n", "\t\tfor _, task := range job.Tasks {\n\t\t\t_ = task\n")
add("Q2 the label selectors of the pods on the nodes are not read", K,
    "\t\tfor _, task := range node.Tasks {\n\t\t\tinsertSelectorKeysOfPod(keys.labels, task.Pod)\n", "\t\tfor _, task := range node.Tasks {\n\t\t\t_ = task\n")
add("Q3 the selectors the default spread constraints count by are not read", K,
    "\talloc.insertDefaultSpreadSelectorKeys(keys.labels)\n", "")
add("Q4 the keys a selector matches by value are not read", K,
    "\tfor key := range selector.MatchLabels {\n\t\tkeys.Insert(key)\n\t}\n", "")
add("Q5 the keys of the expressions of a selector are not read", K,
    "\t\tkeys.Insert(expression.Key)\n", "\t\t_ = expression.Key\n")
add("Q6 the matchLabelKeys of an affinity term are not read", K, "\t\tkeys.Insert(term.MatchLabelKeys...)\n", "")
add("Q7 the mismatchLabelKeys of an affinity term are not read", K, "\t\tkeys.Insert(term.MismatchLabelKeys...)\n", "")
add("Q8 the selector of an affinity term is not read", K, "\t\tinsertSelectorKeys(keys, term.LabelSelector)\n", "")
add("Q9 the required affinity terms are not read", K, "\t\tfor i := range required {\n\t\t\tterm(&required[i])\n\t\t}\n", "")
add("Q10 the preferred affinity terms are not read", K, "\t\tfor i := range preferred {\n\t\t\tterm(&preferred[i].PodAffinityTerm)\n\t\t}\n", "")
add("Q11 the terms of pod affinity are not read", K,
    "\t\t\tterms(podAffinity.RequiredDuringSchedulingIgnoredDuringExecution, podAffinity.PreferredDuringSchedulingIgnoredDuringExecution)\n", "")
add("Q12 the terms of pod anti-affinity are not read", K,
    "\t\t\tterms(podAntiAffinity.RequiredDuringSchedulingIgnoredDuringExecution, podAntiAffinity.PreferredDuringSchedulingIgnoredDuringExecution)\n", "")
add("Q13 the selector of a topology spread constraint is not read", K,
    "\t\tinsertSelectorKeys(keys, pod.Spec.TopologySpreadConstraints[i].LabelSelector)\n", "")
add("Q14 the matchLabelKeys of a topology spread constraint are not read", K,
    "\t\tkeys.Insert(pod.Spec.TopologySpreadConstraints[i].MatchLabelKeys...)\n", "")
add("Q15 the selectors of the Services are not read", K,
    "\t\t\tfor key := range service.Spec.Selector {\n\t\t\t\tkeys.Insert(key)\n\t\t\t}\n", "\t\t\t_ = service\n")
add("Q16 the selectors of the ReplicationControllers are not read", K,
    "\t\t\tfor key := range controller.Spec.Selector {\n\t\t\t\tkeys.Insert(key)\n\t\t\t}\n", "\t\t\t_ = controller\n")
add("Q17 the selectors of the ReplicaSets are not read", K,
    "\t\t\tinsertSelectorKeys(keys, replicaSet.Spec.Selector)\n", "\t\t\t_ = replicaSet\n")
add("Q18 the selectors of the StatefulSets are not read", K,
    "\t\t\tinsertSelectorKeys(keys, statefulSet.Spec.Selector)\n", "\t\t\t_ = statefulSet\n")
add("Q19 the keys are collected for every retry (equivalent: the same keys, collected again)", K,
    "\tif alloc.podKeys != nil {\n\t\treturn alloc.podKeys\n\t}\n", "", equivalent=True)

# framework: which plugins are asked
FP = dict(package="./pkg/scheduler/framework/", pattern="TestPodMetadataKeysRead")
add("F1 a plugin that filters or scores and does not declare is passed over", F,
    "\t\t\tif !found {\n\t\t\t\tcomplete = false\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\tlabelKeys, annotationKeys := declared()",
    "\t\t\tif !found {\n\t\t\t\tcontinue\n\t\t\t}\n\t\t\tlabelKeys, annotationKeys := declared()", **FP)
add("F2 every plugin of the tiers is asked, also one that neither filters nor scores", F,
    "\t\t\tif !ssn.decidesPlacement(plugin) {\n\t\t\t\tcontinue\n\t\t\t}\n", "", **FP)
add("F3 the label keys a plugin declares are dropped", F, "\t\t\tlabels.Insert(labelKeys...)\n", "\t\t\t_ = labelKeys\n", **FP)
add("F4 the annotation keys a plugin declares are dropped", F, "\t\t\tannotations.Insert(annotationKeys...)\n", "\t\t\t_ = annotationKeys\n", **FP)
for i, (what, old, new) in enumerate([
    ("a predicate", "\t\tif _, found := ssn.predicateFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a pre-predicate", "\t\tif _, found := ssn.prePredicateFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a function that chooses the best node", "\t\tif _, found := ssn.bestNodeFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a function that orders nodes", "\t\tif order || batch || mapped || reduced {", "\t\tif (order && false) || batch || mapped || reduced {"),
    ("a function that orders nodes in a batch", "\t\tif order || batch || mapped || reduced {", "\t\tif order || (batch && false) || mapped || reduced {"),
    ("a function that maps nodes to scores", "\t\tif order || batch || mapped || reduced {", "\t\tif order || batch || (mapped && false) || reduced {"),
    ("a function that reduces the scores of nodes", "\t\tif order || batch || mapped || reduced {", "\t\tif order || batch || mapped || (reduced && false) {"),
    ("a function that orders HyperNodes", "\t\tif _, found := ssn.hyperNodeOrderFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a node filter for queues", "\t\tif _, found := ssn.queueNodeFilterFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a node filter for jobs", "\t\tif filter || forJob || forSubJob || candidate {", "\t\tif (filter && false) || forJob || forSubJob || candidate {"),
]):
    add(f"F{5 + i} a plugin with {what} is not taken to filter or score", F, old, new, **FP)
add("F15 a predicate that is disabled counts", F, "\tif isEnabled(plugin.EnabledPredicate) {\n\t\tif _, found := ssn.predicateFns[name]; found {",
    "\tif true {\n\t\tif _, found := ssn.predicateFns[name]; found {", **FP)
add("F16 a function that chooses the best node counts when it is disabled", F, "\tif isEnabled(plugin.EnabledBestNode) {", "\tif true {", **FP)
add("F17 a function that orders nodes counts when it is disabled", F, "\tif isEnabled(plugin.EnabledNodeOrder) {", "\tif true {", **FP)
add("F18 a function that orders HyperNodes counts when it is disabled", F, "\tif isEnabled(plugin.EnabledHyperNodeOrder) {", "\tif true {", **FP)
add("F19 the node filter for queues does not follow the predicate setting", F,
    "\tif queueNodeFilter == nil {\n\t\tqueueNodeFilter = plugin.EnabledPredicate\n\t}\n", "", **FP)
add("F20 the node filter for queues counts when it is disabled", F, "\tif isEnabled(queueNodeFilter) {", "\tif true {", **FP)
add("F21 the node filter for jobs counts when the HyperNode gradient is disabled", F, "\tif isEnabled(plugin.EnabledHyperNodeGradient) {", "\tif true {", **FP)

# the second pass of the code review (S2-4): the other functions with which a plugin decides
for i, (what, old, new) in enumerate([
    ("a HyperNode gradient for jobs", "\t\tif filter || forJob || forSubJob || candidate {", "\t\tif filter || (forJob && false) || forSubJob || candidate {"),
    ("a HyperNode gradient for subJobs", "\t\tif filter || forJob || forSubJob || candidate {", "\t\tif filter || forJob || (forSubJob && false) || candidate {"),
    ("a function that tells whether a HyperNode holds a nomination", "\t\tif filter || forJob || forSubJob || candidate {", "\t\tif filter || forJob || forSubJob || (candidate && false) {"),
    ("an allocatable function", "\t\tif _, found := ssn.allocatableFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a job-ready function", "\t\tif _, found := ssn.jobReadyFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a job-pipelined function", "\t\tif _, found := ssn.jobPipelinedFns[name]; found {\n\t\t\treturn true\n\t\t}\n", ""),
    ("a subJob-ready function", "\t\tif _, found := ssn.subJobReadyFns[name]; found || minTasks {", "\t\tif _, found := ssn.subJobReadyFns[name]; (found && false) || minTasks {"),
    ("a subJob-pipelined function", "\t\tif _, found := ssn.subJobPipelinedFns[name]; found || minTasks {", "\t\tif _, found := ssn.subJobPipelinedFns[name]; (found && false) || minTasks {"),
    ("a function that tells how many tasks a subJob needs", "\t_, minTasks := ssn.subJobMinTasksFns[name]\n", "\tminTasks := false\n"),
]):
    add(f"F{22 + i} (S2-4) a plugin with {what} is not taken to decide", F, old, new, **FP)
add("F31 (S2-4) an allocatable function counts when it is disabled", F, "\tif isEnabled(plugin.EnabledAllocatable) {", "\tif true {", **FP)
add("F32 (S2-4) a job-ready function counts when it is disabled", F, "\tif isEnabled(plugin.EnabledJobReady) {", "\tif true {", **FP)
add("F33 (S2-4) a job-pipelined function counts when it is disabled", F, "\tif isEnabled(plugin.EnabledJobPipelined) {", "\tif true {", **FP)
add("F34 (S2-4) a subJob-ready function counts when it is disabled", F, "\tif isEnabled(plugin.EnabledSubJobReady) {", "\tif true {", **FP)
add("F35 (S2-4) a subJob-pipelined function counts when it is disabled", F, "\tif isEnabled(plugin.EnabledSubJobPipelined) {", "\tif true {", **FP)

# the plugins: what they declare
PP = dict(package="./pkg/scheduler/plugins/", pattern="TestPodMetadataKeysOfPlugins")
def declaration(number, plugin, file, receiver):
    add(f"D{number} the {plugin} plugin does not declare what it reads of a pod", PL + file,
        f"\tssn.AddPodMetadataKeysFn({receiver}.Name(), func() (labels, annotations []string) {{ return nil, nil }})\n", "", **PP)
declaration(1, "binpack", "binpack/binpack.go", "bp")
declaration(2, "proportion", "proportion/proportion.go", "pp")
declaration(3, "nodeorder", "nodeorder/nodeorder.go", "pp")
declaration(4, "nodegroup", "nodegroup/nodegroup.go", "np")
declaration(5, "network-topology-aware", "network-topology-aware/network_topology_aware.go", "nta")
declaration(6, "group-topology-affinity", "group-topology-affinity/group_topology_affinity.go", "gta")
declaration(10, "gang", "gang/gang.go", "gp")
declaration(11, "sla", "sla/sla.go", "sp")
add("D7 the predicates plugin declares the template annotation without its cache", PL + "predicates/predicates.go",
    "\t\tif pp.enabledPredicates.cacheEnable {\n\t\t\tannotations = []string{batch.PodTemplateKey}", "\t\tif true {\n\t\t\tannotations = []string{batch.PodTemplateKey}", **PP)
add("D8 the predicates plugin does not declare the template annotation its cache reads", PL + "predicates/predicates.go",
    "\t\tif pp.enabledPredicates.cacheEnable {\n\t\t\tannotations = []string{batch.PodTemplateKey}", "\t\tif false {\n\t\t\tannotations = []string{batch.PodTemplateKey}", **PP)
add("D9 the capacity plugin does not declare the annotation of the queue allocation gate", PL + "capacity/capacity.go",
    "\t\treturn nil, []string{schedulingv1beta1.QueueAllocationGateKey}\n", "\t\treturn nil, []string{schedulingv1beta1.QueueAllocationGateKey}[:0]\n", **PP)

pathlib.Path(sys.argv[1]).write_text(json.dumps(m, indent=1) + "\n")
print(len(m), "mutations")
