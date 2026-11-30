# How to Configure Scheduler

## Requirements
* Before reading the guidance, please make sure you are aware of basic concepts such as `action` `plugin` `session` `tier`
`volcano job` `podgroup` `queue` and so on. If they are still strange to you, please refer to [Volcano Docs](https://volcano.sh/en/docs/)
for more details.
* Before reading the guidance, please make sure you have general understanding of Volcano scheduling workflow(this part will
be added later).

## Background
In order to adjust the scheduling process and algorithms to different scenarios, Volcano allows users to configure actions
and plugins for volcano scheduler. The scheduling pipeline consists of a series of actions. The plugins implement the algorithms,
which will be called in actions as registered session functions. As what you can see in the configmap `volcano-scheduler-configmap`,
plugins are divided into 2 tiers by default. It may confuse some users. Besides, it is necessary to provide a guidance about
how to configure volcano scheduler.

## Key Points
* All the configurations are configured in the configmap `volcano-scheduler-configmap`, which is under the namespace `volcano-system`.
* The configuration is made up of 2 parts: `actions` and `tiers`. 
* `actions` defines the scheduling pipeline. They will be executed in order in each session.
* `tiers` divides the plugins into several categories. All the functions defined in the plugins will be registered when
a session is open and called when actions are executed. 
* In some scenarios, users may configure different plugins which registers the same functions. It will depend on the business
requirement to decide how to combine these functions. That's why `tier` is required.

## Actions
* `Action` implements the main logic of scheduling. 
* Volcano allow users to make self-defined actions.
* Volcano provides 7 built-in actions until April 2022. The details are as follows.

| ID  | Name     | Required | Description                                                                                                                                                                                                                                                           |
|-----|----------|----------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| 1   | enqueue  | Y        | Judge whether the idle resource in the cluster can satisfy the basic demand of a workload. If yes, set the podgroup of the workload to be `inqueue`, otherwise keep the podgroup `pending`. Notice that the default value for parameter `overcommit-factor` is `1.2`. |
| 2   | allocate | Y        | Try to allocate resource to workloads whose corresponding podgroup status is `inqueue`.                                                                                                                                                                               |
| 3   | backfill | N        | Try to allocate resource to workloads whose pods are `BestEffort`.                                                                                                                                                                                                    |
| 4   | preempt  | N        | Recognise workloads with high priority. Try to evict pods with low priority and allocate the resource to them.                                                                                                                                                        |
| 5   | reclaim  | N        | Pick out queues whose resources have been borrowed by other queues and reclaim them back.                                                                                                                                                                             |
| 6   | elect    | N        | Select a workload satisfying some conditions. It is designed to work with resource reservation for target workload. Will deprecated at future releases.                                                                                                               |
| 7   | reserve  | N        | Select a series of nodes and reserve resource. It is designed to work with resource reservation for target workload. Will deprecated at future releases.                                                                                                              |

## Tiers and Plugins
* `Plugin` provides implementation details about scheduling algorithms by registering a series of functions. These functions
will be called during actions are executed.
* In general, a plugin mainly consists of 3 functions: `Name` `OnSessionOpen` `OnSessionClose`. `Name` provides the name of the
plugin. `OnSessionOpen` executes some operations when a session starts and register some functions about scheduling details.
`OnSessionClose` clean up some resource when a session finishes.
* Some plugins provide arguments for users to match their custom scenarios.
* Different plugins may register same functions with different logic. Please make sure they can work together when configuring
plugins.
* Volcano provides 15 built-in plugins until April 2022. The details are as follows.

| ID  | Name          | Arguments                                                                                                                                                                                                                                                                                                                                         | Registered Functions                                                                                                                    | Description                                                                                               |
|-----|---------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------|-----------------------------------------------------------------------------------------------------------|
| 1   | binpack       | * binpack.weight<br/> * binpack.cpu<br/> * binpack.memory<br/> * binpack.resources                                                                                                                                                                                                                                                                | * nodeOrderFn                                                                                                                           | Try to bind pods to nodes with high resource usage to reduce fragmentation.                               |
| 2   | conformance   | /                                                                                                                                                                                                                                                                                                                                                 | * preemptableFn<br/> * reclaimableFn                                                                                                    | Skip critical pods and not evict them.                                                                    |
| 3   | drf           | /                                                                                                                                                                                                                                                                                                                                                 | * preemptableFn<br/> * queueOrderFn<br/> * reclaimFn<br/> * jobOrderFn<br/> * namespaceOrderFn                                          | Provide fair resource shares for all queues.                                                              |
| 4   | extender      | * extender.urlPrefix<br/> * extender.httpTimeout<br/> * extender.onSessionOpenVerb<br/> * extender.onSessionCloseVerb<br/> * extender.predicateVerb<br/> * extender.prioritizeVerb<br/> * extender.preemptableVerb<br/> * extender.reclaimableVerb<br/> * extender.queueOverusedVerb<br/> * extender.jobEnqueueableVerb<br/> * extender.ignorable | * predicateFn<br/> * batchNodeOrderFn<br/> * preemptableFn<br/> * reclaimableFn<br/> * jobEnqueueableFn<br/> * overusedFn               | Add outer http server to execute custom actions.                                                          |
| 5   | gang          | /                                                                                                                                                                                                                                                                                                                                                 | * jobValidFn<br/> * reclaimableFn<br/> * preemptableFn<br/> * jobOrderFn<br/> * JobReadyFn<br/> * jobPipelineFn<br/> * jobStarvingFn    | Consider the minimal resource requirement or member number for a workload when allocate resource to it.   |
| 6   | nodeorder     | * nodeaffinity.weight<br/> * podaffinity.weight<br/> * leastrequested.weight<br/> * balancedresource.weight<br/> * balancedresource.resources<br/> * mostrequested.weight<br/> * tainttoleration.weight<br/> * imagelocality.weight                                                                                                                                                 | * nodeOrderFn<br/> * batchNodeOrderFn                                                                                                   | Sort all nodes in custom way.                                                                             |
| 7   | numaaware     | * weight                                                                                                                                                                                                                                                                                                                                          | * predicateFn<br/> * batchNodeOrderFn                                                                                                   | Consider CPU Numa as a key factor when binding a pod to a node.                                           |
| 8   | overcommit    | * overcommit-factor                                                                                                                                                                                                                                                                                                                               | * jobEnqueueableFn<br/> * jobEnqueuedFn                                                                                                 | Set the available resource as the given times of the whole resource of the cluster.                       |
| 9   | predicate     | * predicate.GPUSharingEnable<br/> * predicate.CacheEnable<br/> * predicate.ProportionalEnable<br/> * predicate.resources<br/> * predicate.resources.nvidia.com/gpu.cpu<br/> * predicate.resources.nvidia.com/gpu.memory                                                                                                                           | * predicateFn<br/>                                                                                                                      | Add custom functions about how to filter nodes for pods.                                                  |
| 10  | priority      | /                                                                                                                                                                                                                                                                                                                                                 | * taskOrderFn<br/> * jobOrderFn<br/> * preemptableFn<br/> * jobStarvingFn                                                               | Defines priority for workloads.                                                                           |
| 11  | proportion    | /                                                                                                                                                                                                                                                                                                                                                 | * queueOrderFn<br/> * reclaimableFn<br/> * overusedFn<br/> * allocatableFn<br/> * jobEnqueueableFn<br/>                                 | Divide the whole resources of the cluster to all queues as proportion according to queues' configurations |
| 12  | reservation   | /                                                                                                                                                                                                                                                                                                                                                 | * targetJobFn<br/> * reservedNodesFn                                                                                                    | Sort nodes as resource usage and lock parts for target workload as reservation.                           |
| 13  | sla           | * sla-waiting-time                                                                                                                                                                                                                                                                                                                                | * jobOrderFn<br/> * jobEnqueueableFn<br/> * JobPipelinedFn                                                                              | Sort workloads according to the SLA settings.                                                             |
| 14  | task-topology | /                                                                                                                                                                                                                                                                                                                                                 | * taskOrderFn<br/> * nodeOrderFn                                                                                                        | Bind pods with different roles to nodes according to the given policy.                                    |
| 15  | tdm           | * tdm.revocable-zone.rz1<br/> * tdm.revocable-zone.rz2<br/> * tdm.evict.period                                                                                                                                                                                                                                                                    | * predicateFn<br/> * nodeOrderFn<br/> * preemptableFn<br/> * victimTasksFn<br/> * jobOrderFn<br/> * jobPipelinedFn<br/> * jobStarvingFn | Enable part of nodes to be in the charge of K8s and other clusters in different period.                   |

## Examples
```yaml
# default configuration for scheduler
actions: "enqueue, allocate, backfill"
tiers:
- plugins:
  - name: priority
  - name: gang
  - name: conformance
- plugins:
  - name: overcommit
  - name: drf
  - name: predicates
  - name: proportion
  - name: nodeorder
  - name: binpack
```

Note:
* According to the default configuration, the scheduling process works as follows at a session. The scheduler will run the
following pipeline regularly. The period is `1s` by default.

```mermaid
graph LR
    1(Start) --> 2(OpenSession) --> 3(enqueue) --> 4(allocate) --> 5(backfill) --> 6(CloseSession) --> 7(End)
```

* All the functions in the configured plugins will be registered when executing `OpenSession` and called when executing
the configured actions. For example, `jobEnqueueable` function, which is registered in `overcommit` plugin and called at
`enqueue` action, aims to judge whether the idle resource of the cluster can satisfy the minimal demand of a workload. 
* Both `overcommit` and `proportion` plugin have registered function `jobEnqueueableFn`, which will be called in the function
`JobEnqueueable`. Besides, `overcommit` and `proportion` are in the same tier. According to the implementation of `JobEnqueueable`,
it will get through all the plugins in different tiers in order. If any `jobEnqueueableFn` returns a value belows `0`, it
stops executing the `jobEnqueueableFn` registered in the following plugins and returns `false`. Namely, if the `jobEnqueueableFn`
registered in `overcommit` returns a value belows `0`, `jobEnqueueableFn`, which is called in `enqueue` action, will return
`false` and never call the `jobEnqueueableFn` registered in the `proportion` plugin.

## Action Arguments
Some actions accept arguments. They are set under `configurations`, next to `actions` and `tiers`, and are read at the
beginning of every scheduling session, so a change takes effect without restarting the scheduler, in the first session
after the scheduler has loaded the changed configuration.

```yaml
actions: "enqueue, allocate, backfill"
configurations:
- name: allocate
  arguments:
    deterministicTieBreakEnable: true
tiers:
# ...
```

The `allocate` action accepts the following arguments that select how it searches for HyperNodes and nodes. Each of
them returns to its default when it is removed from the configuration or when its value cannot be read as a boolean.

| Argument                         | Default | Description                                                                                                                                                                                                                                                                                                                                                                                                                          |
|----------------------------------|---------|--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `deterministicTieBreakEnable`    | `false` | When several HyperNodes or nodes have the same highest score, choose among them by a key instead of at random, so that the same candidates with the same scores lead to the same choice. Only the `allocate` action is affected. See the notes below.                                                                                                                                                                                |
| `hyperNodeRankVerifyEnable`      | `false` | Score the candidate HyperNodes of a SubGroup, and of a job without SubGroups, before trying to place it in any of them, try them from the best score down and keep the first one in which it fits, instead of trying all of them. See the notes below.                                                                                                                                                                               |
| `hyperNodeFitBoundEnable`        | `false` | Do not try to place a job or SubGroup in a candidate HyperNode whose nodes do not have the free resources to hold the pods that still have to be placed. The pods are placed as without the argument; what a job that is not placed reports changes. See the notes below.                                                                                                                                                            |
| `subGroupJobRankVerifyEnable`    | `false` | Together with `hyperNodeRankVerifyEnable`, score the candidate HyperNodes of a job with SubGroups as well before trying to place it in any of them, try them from the best score down and keep the first one in which it can be bound, or else the first one in which it can wait for resources that are being released. The job can be placed in another HyperNode of the same tier than without the argument. See the notes below. |
| `hyperNodeQueueNodeFilterEnable` | `false` | Compare the candidate HyperNodes of a job by the nodes its queue can use instead of by all their nodes, and do not try a HyperNode of which the queue can use no node. A job of a queue that is limited to some nodes can be placed in another HyperNode than without the argument. See the notes below.                                                                                                                             |
| `subJobOrderRetryEnable`         | `false` | When the search finds no HyperNode for a job with SubGroups, try the job again in the candidate HyperNodes in which a SubGroup had no room after others were placed, with other orders of its SubGroups, and place it by the first trial that works. A job for which the search finds a HyperNode is placed as without the argument. See the notes below. |
| `hyperNodeDecisionRecordEnable`  | `false` | Together with `hyperNodeRankVerifyEnable`, record what the search for a HyperNode decided about every candidate. A job for which no HyperNode is found reports, in the condition and the event of its PodGroup, how many candidates of each tier failed verification and how many were skipped by resources. A candidate can be skipped by resources also without `hyperNodeFitBoundEnable`. The searches are counted in metrics, and the decision of a job that is placed is logged. Where jobs are placed, and what their pods report, does not change. See the notes below. |

Notes on `deterministicTieBreakEnable`:

* The key is computed from the name of the candidate, from what is being placed and from the number of earlier sessions
  in which the action tried to place the job. Different jobs, SubGroups and pods therefore still spread over tied
  candidates, and a job that stays pending tries the tied candidates in another order in each session.
* What is being placed is identified by the namespace and name of the PodGroup, and of the SubGroup, when a HyperNode is
  chosen, and by the UID of the pod when a node is chosen. A PodGroup that is deleted and created again under the same
  name chooses among tied HyperNodes as it did the first time; its new pods choose anew among tied nodes.
* The number of earlier sessions is kept in memory. It starts again from zero when the scheduler restarts and when the
  argument is turned off.
* Only the choice among the candidates that were evaluated is repeatable. When a pod is offered more nodes than
  `--minimum-feasible-nodes` (100 by default) and `--percentage-nodes-to-find` is below 100 (as it is by default), the
  scheduler evaluates only a part of the nodes, and which part differs between sessions.

Notes on `hyperNodeRankVerifyEnable`:

* The chosen HyperNode is the best-scored one in which the job or SubGroup fits, as without the argument; the exceptions
  are described below. What changes is the work. HyperNodes that score lower than the chosen one are not tried. The pods
  are no longer allocated in every HyperNode, released and allocated again in the chosen one: the allocation in the
  chosen HyperNode is kept, so a plugin that keeps state per allocation, such as dynamic resource allocation, has the
  state of the allocation that is used. HyperNodes that score higher than the chosen one, and in which the job or
  SubGroup turned out not to fit, are still tried and released.
* A job with SubGroups is still tried in every candidate HyperNode of the job and allocated again in the chosen one;
  only the HyperNodes of its SubGroups are ranked. `subGroupJobRankVerifyEnable` ranks the HyperNodes of such a job as
  well.
* Equally scored HyperNodes are tried in random order, every order being equally likely, or in the order of
  `deterministicTieBreakEnable` when it is on. Without the argument the choice among equally scored HyperNodes of a job
  without SubGroups is random as well, but not even.
* HyperNodes are scored before anything is placed in them, including HyperNodes in which nothing fits; without the
  argument only the HyperNodes in which the job or SubGroup fits are scored. The candidates of a SubGroup are scored
  together, those of a job without SubGroups one at a time, as before. This matters to a plugin whose score for a
  HyperNode depends on the other HyperNodes it is asked about, and `network-topology-aware` is one: among the HyperNodes
  that share the highest resource score it prefers the one in which the SubGroup already has pods. Which HyperNodes
  share the highest score depends on which ones are scored, so that preference can now apply where it did not, and not
  apply where it did. A SubGroup that is partly placed can get its remaining pods placed in another of several equally
  full HyperNodes than the one it already uses, when a fuller HyperNode in which it does not fit is among the
  candidates. A job with SubGroups is placed where its SubGroups score highest in sum, so it can be placed in another
  HyperNode of the job when the preference changes the score of a SubGroup.
* The candidates of a tier are all tried, as without the argument, when ranking them would not lead to the same choice:
  when a plugin fails to score one of them or gives it a score of negative infinity or not a number, and when a job
  without SubGroups could be placed in a smaller HyperNode inside a candidate that was not tried for the job. The latter
  happens when `minResources` of the PodGroup asks for more than the pods of the job, so that HyperNodes with room for
  the pods are left out for the job. In such a tier the pods are allocated again in the chosen HyperNode, with what that
  means for a plugin that keeps state per allocation, and reasons are reported as without the argument.
* When a job fits no HyperNode, the reasons reported on its pods and on the PodGroup are the same as without the
  argument. A job with SubGroups of which one could be placed before the job failed is the exception: the pods of that
  SubGroup that were left over report the reasons of the HyperNode it was placed in, and the message on the PodGroup no
  longer names a pod that was placed with it. A job that fits no HyperNode takes longer to handle than without the
  argument, the more pods it has, because its candidates are scored as well as tried.
* When a job without SubGroups is placed, the event recorded for the PodGroup no longer carries reasons of a HyperNode
  that was tried and not chosen, and pods that are left over report why they do not fit the chosen HyperNode, where they
  used to report the reasons, or a node, of another HyperNode that was tried. When a job waits for resources that are
  being released, its pods report the nodes they are held for, where they used to report nodes of another HyperNode that
  was tried, and the condition of the PodGroup counts a pod that is left over as unschedulable, where it could count it
  as schedulable on such a node.
* The nodes that preemption nominated for a job without SubGroups are tried only in the first HyperNode the job is tried
  in. That is the best-scored one, where it used to be the first one by name; a nomination to any other HyperNode is
  dropped, as before. A job that is placed on its nominated nodes stays there, where any other HyperNode in which the
  job fits used to be preferred to them.
* `e2e_job_scheduling_latency_milliseconds` gets a sample, and `e2e_job_scheduling_duration` and
  `e2e_job_scheduling_last_time` get a value, for every pod that a trial places, also in a trial that is released again;
  allocating the pods again in the chosen HyperNode adds none. With the argument a job is no longer placed in every
  HyperNode it fits, so it adds fewer samples: a job of two pods that fits each of four racks adds eight samples in the
  session that places it without the argument, and two with it. A dashboard on the count or the distribution of that
  histogram shifts when the argument is turned on.
* With the `UnschedulableJobCache` feature gate, a job is not cached when a search for it, or for one of its SubGroups,
  stopped at a HyperNode before trying others that it can still use, because nothing is known about why its pods would
  not fit there.

Notes on `hyperNodeFitBoundEnable`:

* A HyperNode is a candidate for a job or SubGroup that has no pod placed yet only if its free resources add up to what
  the pods ask for; this is so without the argument. Resources that are free on nodes with no room for a pod count in
  that sum, so a HyperNode can pass and still not hold the pods. Without the argument the scheduler finds out by placing
  pods in it until one finds no node, and releasing them again. With the argument it first counts, node by node, how
  many of the pending pods the free resources of the node hold, adds the counts up, and does not try a HyperNode that
  holds fewer pods than still have to be placed. Free resources are what the resource check for a pod uses: idle
  resources and resources that are being released, less what is promised to pods that wait for them.
* A HyperNode is left out only when placing the pods in it would have failed, so the same pods are placed in the same
  HyperNodes as without the argument. The count looks at resources only, and it counts pods of different sizes as if
  each size had the nodes to itself, so a HyperNode that is not left out can still fail when it is tried. A resource
  other than CPU and memory is not counted on a node that has more than about 8Ti of it idle or being released, as a
  node with that much `ephemeral-storage` or huge pages has: the scheduler holds such amounts rounded. Where a
  HyperNode has more nodes than the scheduler evaluates for a pod (see the last note on `deterministicTieBreakEnable`),
  the part that is evaluated depends on the trials made before, so the nodes chosen inside the HyperNode can differ, as
  they can from one session to the next without the argument.
* The number of pods that still have to be placed is what the plugins that decide whether a job is ready ask for. With
  `gang` it is `minAvailable` of the job, or the size of the SubGroup, less the pods that are placed already, that wait
  on a node for resources being released, or that request no resources; a job that runs and gets more pods needs one.
  It is one when no enabled plugin decides, which includes `gang` with `enableJobReady` or `enableJobPipelined` off
  (`enabledSubJobReady` or `enabledSubJobPipelined` for a SubGroup), and when a plugin in an earlier tier than `gang`
  can let the job wait for resources with fewer pods; `sla` and `tdm` are such plugins.
* Only HyperNodes are left out, never the cluster as a whole. The argument therefore concerns the jobs that are placed
  by HyperNode: jobs with network topology, with SubGroups, or with PodGroup anti-affinity. A HyperNode is tried as
  without the argument when one of the pods is behind a scheduling gate, when the pods ask for more than 16 different
  combinations of resources, and when the nodes hold all pending pods while more pods than that are needed.
* When a job fits no HyperNode, the reasons reported are still those of the last candidate by name. If that HyperNode
  was left out, the reason is `In hyperNode <name>: resources fit at most <n> of <m> required pods: Insufficient
  <resource>.` It is reported on the first pending pod of the job or SubGroup and in the condition of the PodGroup. The
  resources named are those of which the HyperNode has too little even if the others are not counted; when there is no
  such resource, because what is free of one resource and of another is on different nodes, the resources that limit a
  node are named; `pods`, the number of pods a node takes, can be among them. Other reasons why the nodes would reject
  the pods, such as taints, are not reported for a HyperNode that is left out, and the reason is reported whether or
  not the queue has room for the pods.
* No pod is placed and released in a HyperNode that is left out, so no pod gets the reason `Schedulable` on its account:
  the pods that would have fit there on their own are `Unschedulable`, and the condition of the PodGroup counts them so,
  for example `2/2 tasks in gang unschedulable` instead of `1/2`. A cluster autoscaler that acts on the `Unschedulable`
  reason then sees every pod of such a job, where it saw only the pods that found no node. A pod that was placed in the
  trial of another HyperNode keeps the reason `Schedulable` and the node of that trial. This can also lower the count:
  a pod that the trial of the last HyperNode would have left waiting for resources being released is `Unschedulable`
  without the argument, with the message that names the node it waits for, and keeps `Schedulable` from the earlier
  trial when that HyperNode is left out.
* A job whose candidates are all left out adds no samples to `e2e_job_scheduling_latency_milliseconds`,
  `e2e_job_scheduling_duration` and `e2e_job_scheduling_last_time`, which are updated when a pod is placed in a trial.
  `unschedule_task_count` follows the count in the condition of the PodGroup.
* With the `UnschedulableJobCache` feature gate, a job that is not placed is recorded for the HyperNodes that were left
  out as rejected by the resources, with its pods and without a node, so it is looked at again when the resources are
  released on any node. The same is then recorded for a HyperNode whose free resources do not add up to what the pods
  ask for, when the job is recorded for other HyperNodes as well; without the argument such a HyperNode leaves no
  record. What else the nodes of such a HyperNode would have rejected the pods for, such as taints, is not recorded.
  A job that is placed while a HyperNode was left out for it is not recorded in that session, so the pods that remain
  are looked at again in the next one: the HyperNode was left out for the number of pods the job needed then, and what
  the trials recorded names only the nodes that were tried. Neither is a job recorded for the HyperNodes that were left
  out alone when a trial placed no pod without the scheduler learning why, for example when a plugin fails with an
  internal error, and no trial left a rejection: it is looked at again in the next session, as without the argument.

Notes on `subGroupJobRankVerifyEnable`:

* The argument has an effect only together with `hyperNodeRankVerifyEnable`. Without it the argument is ignored; it
  does not turn `hyperNodeRankVerifyEnable` on. The scheduler logs a warning when it starts with such a configuration
  and each time the configuration changes to it, not in every session.
* Without the argument, a job with SubGroups is tried in every candidate HyperNode of the job, every zone for example.
  In each of them its SubGroups choose their own HyperNodes, racks for example, and the job is placed in the candidate
  in which the scores of the HyperNodes its SubGroups chose add up highest. With the argument the candidates are scored
  before anything is placed in them. The score of a candidate is the sum of the scores that the plugins give the
  candidate itself for every SubGroup of the job that has pods to place, as if the SubGroup were to use the candidate as
  a whole; the pods of the job that belong to no SubGroup count as one more SubGroup. The candidates are tried from the
  best score down, and the job stays in the first one in which it can be bound. Inside a candidate the SubGroups choose
  their HyperNodes as without the argument.
* The two scores can order the HyperNodes of a tier differently, so the job can be placed in another HyperNode of that
  tier. With `network-topology-aware`, which scores a HyperNode by how full it is once the pods are in it, the job is
  placed in the candidate that is the fullest as a whole, where it is placed in the candidate with the fullest
  HyperNodes for its SubGroups without the argument. What a pod that is terminating uses counts as in use for that
  score. Of a zone whose racks are half full and a larger zone that is emptier as a whole and has racks that the
  SubGroups fill, the first one is chosen with the argument and the second one without. The tier of the candidates is
  the same: a wider tier is tried only when the job fits no HyperNode of the narrower one, with or without the argument.
* The HyperNode that is recorded for a job, in the annotation `volcano.sh/job-allocated-hypernode` of its PodGroup,
  covers all pods of the job that are placed. Pods that are placed later than others of their job, because the job
  already runs in part or needs fewer SubGroups than it has, can go to another HyperNode than without the argument when
  no hard topology holds them to the HyperNode of the others. The recorded HyperNode can then be of a wider or of a
  narrower tier than without the argument.
* A job that is placed without the argument is placed with it, given the same state of the cluster when the job is
  searched; placed means that its pods are bound or wait for resources that are being released. Whether the job fits a
  HyperNode is found out in the same way, by placing it there. A job that can only wait is released and tried a second
  time (see below); when the second trial does not place it, it is left as the first one placed it, so this holds for it
  as well. This holds for one job, not for the jobs that are searched after it in the same session. They find another
  HyperNode taken: they can be placed in another HyperNode than without the argument, and one of them can be left
  without a place that had one, or get one that had none.
* A job that needs fewer SubGroups than it has, by `minSubGroups`, gets the SubGroups it needs either way; how many of
  the others are placed depends on the HyperNode that was chosen, and can be more or fewer. A job with a hard topology
  stays in the chosen HyperNode, so SubGroups for which that HyperNode has no room stay pending for as long as it has
  none.
* As without the argument, a job fits a HyperNode also when it can only wait there for resources that are being
  released. With the argument, a candidate in which the pods the job needs can be bound is preferred, within a tier, to
  one in which the job can only wait, whatever their scores: the candidates are tried from the best score down until
  one binds the job, and the job waits, in the best-scored candidate in which it can, only when no candidate of the
  tier binds it. A job that is bound without the argument is therefore bound with it. Without the argument the scores
  decide between the two, so a job that waits without the argument can be bound with it. A job that already has
  the pods it needs bound, and is searched for the others, is placed in the best-scored candidate in which any of them
  fits, bound or waiting. Jobs without SubGroups are not affected: they are placed in the best-scored HyperNode in which
  they fit, bound or waiting, with and without `hyperNodeRankVerifyEnable`.
* The pods of the job are no longer allocated in every candidate, released and allocated again in the chosen one: the
  allocation in the HyperNode that is kept is the one that is used, also when the job has a single candidate. A plugin
  that keeps state per allocation, such as dynamic resource allocation, has the state of that allocation; without the
  argument a pod with a ResourceClaim that is not allocated yet can fail to be bound when its job has SubGroups and the
  chosen HyperNode was not the last one that was tried. The same holds for a pod with a PersistentVolumeClaim that is
  bound once the pod is scheduled (`WaitForFirstConsumer`). Candidates that score higher than the chosen one, and in
  which the job turned out not to fit or could only wait, are still tried and released. A candidate in which the job
  waits in the end, after the others were tried, is tried a second time; that allocation is the one that is kept.
* The second trial of a candidate does not always place the job as the first one did: equally scored HyperNodes and
  nodes are chosen at random unless `deterministicTieBreakEnable` is on, and a pod evaluates only a part of the nodes of
  a large HyperNode (see the last note on `deterministicTieBreakEnable`). The candidates in which the job could wait are
  tried a second time in the order of their scores, and the first one that places it again is kept. When none does, the
  pods are allocated again on the nodes of the first trial in the best-scored of these candidates, as without the
  argument the pods are allocated again in the chosen HyperNode: the plugins see the pods allocated and are not asked
  again whether they fit, and a plugin that keeps state per allocation has what it has without the argument. No pod is
  bound by it, because the job waits. Should a plugin refuse one of the pods then, none of them stays allocated and the
  job has no HyperNode in that tier. The scheduler logs the case at verbosity 3 (`Job waits as its first trial in
  hyperNode left it`), and with the `UnschedulableJobCache` feature gate the job is not cached in that session.
* The candidates of a tier are all tried, as without the argument, when a plugin fails to score one of them for a
  SubGroup or gives it a score of negative infinity or not a number. In such a tier the pods are allocated again in the
  chosen HyperNode, and reasons are reported as without the argument.
* Equally scored candidates are tried in random order, or in the order of `deterministicTieBreakEnable` when it is on.
* When a job fits no HyperNode, the reasons reported on its pods and on the PodGroup are the same as without the
  argument. When a job with SubGroups is placed, or waits for resources that are being released, it reports what the
  notes on `hyperNodeRankVerifyEnable` describe for a job without SubGroups: the reasons on its pods and on the
  PodGroup are those of the chosen HyperNode, where they could be those of another candidate that was tried, and a pod
  that is left over is `Unschedulable`, where it could be `Schedulable` on a node of a trial that was released.
* The nodes that preemption nominated for a SubGroup are tried only in the first candidate the job is tried in. That is
  the best-scored one, where it is the first one by name without the argument; a nomination to another HyperNode is
  dropped, as before. A job that is bound on its nominated nodes stays there, where any other candidate in which the
  job fits is preferred to them without the argument. A job that can only wait on its nominated nodes, because the pods
  that were preempted for it are still terminating, is tried in the other candidates of the tier: when one of them
  binds it, it is placed there and the nomination is dropped, as without the argument; otherwise it waits on its
  nominated nodes and keeps the nomination.
* The plugins that score HyperNodes are asked about every candidate for every SubGroup with pods to place, each time
  about that candidate alone and before anything is placed in it. They are asked in every tier that is ranked and
  every time the job is searched: in every session while the job is pending, and again in the same session for each of
  the SubGroups a job does not need. A tier with a single candidate is not scored.
* A plugin that scores a HyperNode only in relation to the others it is asked about gives every candidate of the job
  the same score, and the order of equally scored candidates then decides where the job is placed.
  `network-topology-aware` scores a HyperNode by how full it is, whatever the others are. Its preference, among the
  HyperNodes that share the highest resource score, for the one in which the SubGroup already has pods does not apply
  to the candidates of the job; it applies inside the candidate, where the SubGroups choose their HyperNodes.
* In exchange for the scoring, a job that can be bound in the best-scored candidate is tried in that one only, so the
  work to place a job no longer grows with the number of HyperNodes in which it fits. A job that fits no HyperNode is
  tried in all candidates as before, which are scored in addition. So is a job that can only wait, which is tried once
  more in the candidate it waits in, and in the others in which it could wait when that trial does not place it again.
* The metrics `e2e_job_scheduling_latency_milliseconds`, `e2e_job_scheduling_duration` and
  `e2e_job_scheduling_last_time` get fewer samples for a job with SubGroups that is bound, as described in the notes on
  `hyperNodeRankVerifyEnable`: its pods are placed in the candidates that are tried, and no longer in every candidate.
  Each second trial of a job that can only wait adds the samples of its pods once more.
* With the `UnschedulableJobCache` feature gate, a job with SubGroups is also not cached when the search for the job
  stopped at a HyperNode before trying others that its hard topology still allows. Far fewer jobs that are placed are
  cached than without the argument. The pods such a job has left over are tried again in every session, where a cached
  job has them skipped until an event that can make them fit.

Notes on `hyperNodeQueueNodeFilterEnable`:

* A plugin can limit a queue to some of the nodes; `nodegroup` does so for a queue with an affinity to node groups. The
  pods of a job are placed on those nodes only, with or without the argument. Without the argument the candidate
  HyperNodes of the job are compared by all their nodes before that: the check that the free resources of a HyperNode add
  up to what the pods ask for, the count of `hyperNodeFitBoundEnable` and the scores of the HyperNodes include nodes the
  queue cannot use. A HyperNode of which the queue can use no node is then tried and fails, a HyperNode whose free
  resources are on nodes the queue cannot use passes the checks and fails when it is tried, and a HyperNode scores as
  fuller or emptier than it is for the queue.
* With the argument, the checks and the scores count the nodes the queue can use, which are the nodes the pods are placed
  on. `network-topology-aware` scores a HyperNode by what those nodes have allocatable and in use. That includes the
  scores by which `subGroupJobRankVerifyEnable` orders the candidate HyperNodes of a job with SubGroups.
* This changes where a job is placed. Among the HyperNodes that can hold a job, the one that scores best by the nodes the
  queue can use is chosen, which can be another one than the one that scores best by all its nodes. Jobs of queues that
  are not limited to nodes are placed as without the argument, and so are jobs that select no HyperNode.
* A job that is placed without the argument can stay unplaced with it when its PodGroup sets `minResources` above what
  its pods request: the check of the free resources then compares `minResources` with the nodes the queue can use, where
  it compared them with all nodes of the HyperNode.
* A HyperNode of which the queue can use no node is not tried. What a job reports about its HyperNodes tells it apart:
  `<n> excluded by queueNodeFilter` counts such HyperNodes, which are not available, and `<n> partly excluded by
  queueNodeFilter` counts available HyperNodes of which the queue can use some of the nodes. Without the argument the
  trial in such a HyperNode fails for the first pod with `0/0 nodes are unavailable`. Both count the HyperNodes that
  nothing else rules out: a HyperNode that the `networkTopology` of the job excludes is listed under `networkTopology`
  only. A partly excluded HyperNode whose usable nodes lack the resources is listed under `minResource` as well and is
  then not available. When a plugin also keeps the job off nodes of the HyperNode, as `group-topology-affinity` does
  with `antiaffinity.usable-region.enable`, the reasons are joined: `<n> excluded by podGroupAntiAffinity and
  queueNodeFilter`.
* Because HyperNodes the queue cannot use are no longer tried, pods of a job that is not placed can report
  `Unschedulable` where they reported `Schedulable` with the node of a trial, and the condition of the PodGroup counts
  them so, for example `2/2 tasks in gang unschedulable` instead of `1/2`. A cluster autoscaler that acts on the
  `Unschedulable` reason then sees these pods as well.
* The nodes that preemption nominated for a job together with a HyperNode are used only when the queue can use them;
  without the argument that is left to the predicates of the plugins. A nominated node that is not used for that reason
  is logged at verbosity 3 with the pod and the reason `queueNodeFilter`; the pod keeps its `nominatedNodeName`. When
  the queue cannot use every node of the candidate HyperNodes of a job, a nomination that places only some of the pods,
  because a nominated node has no room for all the pods nominated to it, is given up as well, and the job is searched
  for as without the nomination.
* A job that is placed in a HyperNode of which the queue can use some of the nodes is recorded in the HyperNode that
  holds its pods, which can be a HyperNode inside the chosen one: a job that is placed in a zone and whose pods share
  one rack is recorded in that rack, where it is recorded in the zone without the argument.
* With the `UnschedulableJobCache` feature gate, a job that is not placed is recorded with the nodes that were tried.
  A HyperNode that the check of the free resources removes is not tried. When a job of a queue that is limited to nodes
  is recorded for other HyperNodes, the record is completed for such a HyperNode with a rejection by the resources that
  names the pods and no node, as with `hyperNodeFitBoundEnable`, so that the job is looked at again when resources are
  released on any node; without it a release on the nodes of that HyperNode that the queue can use would not wake the
  job. A job of a queue that can use every node is recorded as without the argument. A job whose candidates are
  all removed by that check leaves no record and is looked at again in every session, where without the argument the
  trials in those HyperNodes record the nodes of them that the queue can use. A HyperNode of which the queue can use no
  node leaves no record with or without the argument.
* The node filter of a queue is still asked once for a queue and a HyperNode in a session. It is asked for every
  candidate HyperNode of a job, where without the argument it is asked for the HyperNodes the job is tried in.

Notes on `subJobOrderRetryEnable`:

* A job with SubGroups is placed SubGroup by SubGroup, in one order. A SubGroup that is handled early can take the only
  place a later one can use, and the search then finds no HyperNode for the job although it fits with the later SubGroup
  first. Take two racks, of which the first has room for one pod and the second is empty, and a job of two SubGroups of
  one pod that needs a rack: the pod of the first SubGroup may use any node, the pod of the second one selects the nodes
  of the first rack. The first SubGroup is placed in the first rack, which is the fuller one, and the second has no
  room. Without the argument no other order is tried. With it the job is tried once more with the second SubGroup first,
  which takes the first rack and leaves the second rack to the other.
* The job is tried again only after the search ended without a HyperNode for it, in any tier. A job that the search
  places, bound or waiting for resources that are being released, is placed exactly as without the argument: no other
  order is tried for it, and the plugins see the same calls. This holds for the job itself. A job that is placed by
  another order uses nodes that the jobs handled after it in the same session find taken, so one of them can stay
  pending that is placed without the argument. That is also so when the other order only leaves the job waiting for
  resources that are being released: the pods it has placed keep their nodes in every session until those resources are
  free, and a job handled after it that would have run on these nodes without the argument stays pending meanwhile,
  while neither of the two runs.
* The candidates that are tried again are the candidate HyperNodes of the job in which the search placed at least one
  SubGroup and then found no room for another one. They are tried from the narrowest tier to the widest, and within a
  tier in the order in which the search tried them: by name, or by rank where the search ranks the HyperNodes of the
  job (`subGroupJobRankVerifyEnable`). Each is tried until its orders are used up. The first trial that works places the
  job; its pods stay allocated as that trial allocated them and are not released and allocated again. A trial works, as
  in the search, when it leaves the job ready to be bound or waiting for resources that are being released.
* The candidates after the one in which a trial works are not tried again, and the candidates are not compared: a job
  that can wait in a HyperNode waits there, also when another order would bind it in a wider HyperNode, and also when it
  would be bound in another HyperNode of the same tier. `subGroupJobRankVerifyEnable`, with which the search prefers
  among the HyperNodes of a tier one in which the job is bound, does not change that for the retry. A job that waits
  holds, in the session, the nodes of the pods it has placed, without running. Where the candidates of a tier are tried
  by name, their scores do not choose among them: jobs that the retry places use the first candidates by name in which
  an order works.
* A candidate is not tried again when the free resources of its nodes tell that no order places the job in it, or when a
  candidate before it has the same usable nodes. Three checks are made, for a job that cannot be ready without every one
  of its SubGroups. A candidate with the same usable nodes as a candidate before it is left to that one. A candidate is
  left out when the nodes the job can use in it have less of a resource free, idle or being released and not promised to
  a pod that waits for it, than the pods that must be placed request in all. And it is left out when the HyperNodes of a
  tier inside it have room for fewer SubGroups than must fit one of them: three SubGroups that need 4 CPUs in a rack
  each do not fit a zone with 12 CPUs free of which two racks have 4 and two have 2. The pods that must be placed are
  all pending pods of a job that needs every pod, and otherwise as many pods of each SubGroup as it needs to be ready,
  counted as those that request least. The checks look at resources only, so a candidate that passes them need not hold
  the job. A job that is ready without one of its SubGroups is tried again in every candidate. The two checks of the
  free resources are not made for a job that is held to no HyperNode, having no hard network topology, also not for one
  of its SubGroups, and no required PodGroup anti-affinity, when preemption nominated one of its SubGroups to nodes
  outside the candidate: that SubGroup is placed on those nodes, and what the others need in the candidate is not known.
  A candidate with the same usable nodes as one before it is still left to that one.
* In the next order the SubGroups that had no room in the last trial are handled first, and the others follow in the
  order they had. Among those that were moved to the front, a SubGroup that must fit a narrower tier is handled before
  one that may use a wider tier, and of two with the same tier the one that had no room last. A SubGroup that was moved
  to the front and has no room again is moved before the others that were. In a trial of the retry, the pods that a
  SubGroup has beyond those it is placed with (`subGroupSize`) are handled after every other SubGroup, and the
  SubGroups that have such pods take turns. An order that was tried in the candidate before is not tried again; the
  trial of the search counts as the trial of its order when it handled the SubGroups in the same sequence.
* SubGroups of the same kind are taken to be interchangeable. Two SubGroups are of the same kind when they come from the
  same SubGroup policy, have as many pods to place, and their pods are the same to the scheduler, one for one in the
  order in which they are handled: the same requests, role (`volcano.sh/task-spec`), priority, node selector, node
  affinity, tolerations, host network and host ports, images, volumes, scheduling gates and scheduler name, and the same
  in what Volcano reads of a pod besides: whether it can be preempted, its revocable zone, its NUMA policy and whether
  it asks for the queue allocation gate. The pods of a SubGroup are handled in the order of the scheduler, which for
  pods of one priority follows the number at the end of their names and, where two pods have the same number or one has
  none, the time they were created and then their UIDs. Of the labels and annotations of a pod only those count that
  something reads: the label keys in the label selectors of the pod affinity terms and topology spread constraints of
  any pod, and of the Services, ReplicationControllers, ReplicaSets and StatefulSets, by which pods are spread when they
  have no constraint of their own, and the keys a plugin reads. A label that nothing reads, such as the index a
  controller writes to every pod (`volcano.sh/task-index`), the name of a pod and its owner do not tell two SubGroups
  apart. A SubGroup is a kind of its own when one of its pods has pod affinity, pod anti-affinity or a topology spread
  constraint, uses a PersistentVolumeClaim or a ResourceClaim, or was nominated to a node by preemption, and when the
  SubGroup has pods that run already or was nominated to a HyperNode.
* Kinds make the retry cheaper in two ways. When a kind has SubGroups at the front and another SubGroup of it has no
  room, as many more of its SubGroups move to the front as are there already, taken from the end of the order, so the
  SubGroups of a kind at the front double from trial to trial instead of growing by one. And an order that differs from
  one that was tried only in which SubGroups of a kind stand where is not tried: the result of the first is taken for
  it. A job whose SubGroups are all of one kind is therefore not tried again at all, unless the search placed pods that
  a SubGroup has beyond its `subGroupSize` out of turn; then it is tried once. The more its SubGroups differ, the more a
  job costs: what makes two SubGroups different kinds is listed above.
* Kinds make the retry miss placements that it finds when every SubGroup is a kind of its own, in two ways. First,
  taking one order for another is not always right. Pods that are the same to the scheduler still choose differently
  among nodes that score the same for them, and SubGroups among HyperNodes that score the same, so a job can fit with
  one SubGroup of a kind first and not with another. Take a rack with two nodes that have 6 and 4 CPUs free, and a job
  of two SubGroups with a pod of 3 CPUs and a pod of 2 CPUs each, which fits only with the pods of 3 CPUs on the first
  node: when the pods of the SubGroup that is handled first take other nodes, the job is not placed, although it would
  be with the other SubGroup first, and that order is not tried. Second, doubling skips the numbers in between: when the
  SubGroups of a kind at the front go from two to four, the order with three of them at the front is never made, and a
  job that fits only with such a number of them first is missed, also when every SubGroup has one pod. Take a rack with
  two nodes that have 8 and 6 CPUs free, and a job of four SubGroups of one pod of 2 CPUs and two SubGroups of one pod
  of 3 CPUs, handled in that order, which fills the rack. The two nodes score the same for a pod, and with the nodes the
  pods choose between them the job is placed only with three of the SubGroups of 2 CPUs first: after the orders with one
  and with two of them first, all four go first, which is the order of the search, and the retry ends. In random
  scenarios in which the SubGroups of a policy have the same pods, the retry with kinds placed 152 of the 188 jobs that
  the retry places when every SubGroup is a kind of its own: it missed 32 of the 116 whose SubGroups have two pods of
  different sizes, and 4 of the 72 whose SubGroups have pods of one size. In scenarios in which few SubGroups are of a
  kind it placed the same jobs.
* The plugins tell which labels and annotations of a pod they read when they decide where a pod is placed or whether its
  job counts as placed: when they filter or score nodes or HyperNodes, tell in which HyperNodes a job or a SubGroup is
  tried, tell whether a pod of a queue may be allocated, or tell whether a job or a SubGroup is ready or can wait. When
  a plugin is enabled that does one of these and does not tell, every SubGroup is a kind of its own, and the retry costs
  what it costs for a job whose SubGroups all differ. Of the plugins that come with the scheduler these are
  `deviceshare`, `resource-strategy-fit`, `tdm`, `task-topology`, `numa-aware`, `usage`, and `extender` with a verb for
  predicates, for prioritizing or for the readiness of a job; a plugin of your own tells with `AddPodMetadataKeysFn` of
  the session. A plugin that does none of these is not asked, and what it tells is not read: a plugin that only orders
  jobs, SubGroups or pods, also by a label of the pods, makes no SubGroup a kind of its own by telling nothing. The
  order it gives the pods of a SubGroup is part of the kind, as said above.
* There is no number of retries to configure. The retry in a candidate ends when a trial works; when the SubGroup that
  is handled first has no room in the candidate although nothing else of the job is placed there, for a job that cannot
  be ready without every one of its SubGroups; when a trial fails and no SubGroup was left without room after another
  one was placed, which happens to jobs that need fewer SubGroups than they have and to jobs that have pods they do not
  need, such as a pod that is left of a SubGroup which runs already; when a SubGroup that was moved to the front has no
  room again and only SubGroups of its own kind are handled before it, or none; or after as many orders as it takes at
  most to move every SubGroup to the front, which is one for a kind of one SubGroup and 1 + ⌈log₂ m⌉ for a kind of m
  SubGroups, added up over the kinds. A job cannot be ready without every SubGroup when its `minMember` is the number of
  its pods, or when every policy of the SubGroups that have pods to place has as many SubGroups as its `minSubGroups`
  and none of these SubGroups is ready already with the pods of it that run.
* For one class of jobs the retry places the job whenever one of its candidates has room for it, whatever the order of
  its SubGroups, also with kinds: all its pods request the same resources and may use the same nodes, nothing but the
  free resources of the nodes limits where they run, every SubGroup has the same number of pods and is placed with all
  of them at once (its `subGroupSize` is the number of its pods), and the job needs all of them; the SubGroups may
  differ in the tier they must fit. For other jobs there is no such guarantee: jobs whose SubGroups differ in size or in
  what their pods request, whose pods select different nodes, that need fewer SubGroups than they have, or whose
  SubGroups are placed with fewer pods than they have. The orders that are tried are those the failures lead to, not all
  orders, and only the order changes: a SubGroup still chooses its HyperNode as it does in the search, for the pods it
  is placed with. That the job is not placed says that no placement was found, not that there is none.
* The retry rests on two assumptions. It reads `minMember` and `minSubGroups` as the `gang` plugin does: where another
  plugin decides in a tier before `gang` whether a job is ready or can wait, the retry can give a candidate up in which
  the job could have waited. And it takes a SubGroup that has no room while nothing else of the job is placed to have
  no room in any order: that is not so for a SubGroup whose pods must run next to pods of another SubGroup of the job
  (required pod affinity), and a placement of such a job can be missed.
* A job that is still not placed reports what it reports without the argument: the reasons on its pods and on the
  PodGroup are those the search left, nothing stays allocated, and the nodes that preemption nominated for its
  SubGroups are kept as the search left them. The jobs handled after it in the session, and the next session, find
  what they find without the argument. With the `UnschedulableJobCache` feature gate this holds for the session in
  which the job is searched, and the sessions after it can differ: without the argument the job can be cached, and
  while the cache leaves it out its pods and its PodGroup report that the pod group is not ready, without the reasons
  of the HyperNodes and nodes; a job that was tried again is not cached (see below), is searched in every session and
  keeps the reasons of the search.
* The cost is paid only for jobs for which the search finds no HyperNode and in which a SubGroup had no room after
  another one. Every retry is a trial of the whole job in the candidate, like the trial of the search, and a job can be
  tried as many more times as the retry has orders at most (see above) in every candidate in which a SubGroup had no
  room after another, and that in every session while the job is pending, since a job that is not placed is searched
  again in every session. A job for which there is no room therefore takes many times the work it takes without the
  argument, the more the more kinds of SubGroups it has. Measured for a job of SubGroups that fill a rack each, in two
  zones that are one rack short for it because a rack is not of the pool the pods select, with
  `hyperNodeRankVerifyEnable`, `hyperNodeFitBoundEnable` and `subGroupJobRankVerifyEnable` and, in brackets, with the
  argument alone:

  | SubGroups of the job | Retries in each zone | Search without the argument | With the argument |
  |---|---|---|---|
  | 32 of one policy, one kind | 0 | 0.04 s (0.45 s) | 0.04 s (0.45 s) |
  | 2 policies of 16, two kinds | 9 | 0.05 s (0.41 s) | 0.40 s (4.5 s) |
  | 2 policies of 64, two kinds | 13 | 0.35 s (8.6 s) | 4.5 s (122 s) |
  | 32 that are a kind each | 31 | 0.05 s (0.44 s) | 1.2 s (14.1 s) |

  These numbers are for one pending job and two zones. The cost is paid for every job that stays pending and for every
  candidate of it that is tried again, and the two multiply: counted in the pods that are tried, ten such jobs cost ten
  times what one costs, and five jobs in six zones fifteen times what one costs in two.
* Where the free resources tell that a candidate is short, it is left out and costs no trial: the same job in zones in
  which two racks have room for all pods of a SubGroup but one is searched as without the argument, and so is a rack
  that is too small for a job that needs a zone. A job that is ready without one of its SubGroups is tried again in such
  candidates as well. The search does not try the candidates whose free resources (idle or being released) are below
  the `minResources` of the PodGroup, so these are not tried again either.
* The session handles its jobs one after the other, so while a job is tried again no other job is scheduled: the jobs
  after it wait until its retries have ended, in every session while the job is pending. The trials of the retry log
  what every trial of the search logs, so the log of the scheduler grows by the same factor: at verbosity 3, the
  session of the job of 32 SubGroups above that are a kind each wrote 106,218 lines instead of 3,326 with the three
  other arguments, and 1,680,838 lines (230 MB) instead of 52,529 with the argument alone. Do not turn the argument on
  in a cluster that has jobs of many kinds of SubGroups which can stay pending.
* Every candidate in which the job was tried again is logged at verbosity 3 with the number of retries, the SubGroups
  that were moved to the front, the reason the retry ended (`endReason`), `kinds`, the number of kinds among the
  SubGroups with pods to place, and `maxSteps`, the number of orders the retry makes there at most. A candidate in which
  the retry ended without a trial, because there was no other order to try or because the candidate was left out, is
  logged in the same way at verbosity 4, with `retries=0`. Each retry is logged at verbosity 4. The counter
  `volcano_subjob_order_retry_candidates_total` counts the candidates, with and without a trial, by `end_reason`:
  `succeeded`, `front_subgroup_unplaced`, `nothing_blocked`, `promoted_subgroup_blocked_again` and `step_bound` for
  those in which the retry ended, and `same_usable_nodes`, `capacity_short` and `count_short` for those that were left
  out. The counter `volcano_subjob_order_retry_trials_total` counts the trials of a job that the retry made, which is
  what the retry costs; it is exported from the start of the scheduler with the value 0, also without the argument.
* The argument works without the other arguments: the trials of the retry are made by the search they are configured
  for, on the nodes the job and its queue can use. The order of the candidates within a tier, and so the HyperNode the
  job is placed in, follows the search that is configured.
* With the `UnschedulableJobCache` feature gate, a job that was tried again and is still not placed is not cached, and
  is searched in every session: the orders that were tried are not all orders, so the rejections that were recorded do
  not tell which events can make the job schedulable. A job for which there was no other order to try is recorded as
  without the argument, and so is a job whose SubGroups are all of one kind, which is not tried again: it is cached,
  also when another order of its SubGroups would place it. A job of which a candidate was left out for its free
  resources, and that is not placed, is recorded, when the search recorded anything for it, with a rejection by the
  resources that names all its pending pods and no node, so that it is looked at again when a pod is deleted on any
  node, which is later than when the pod starts terminating; it is cached unless it was tried again in another
  candidate. A job that another order places is recorded as a job the search places, with the rejections of the trial
  that placed it and of the other candidates of its tier that it can still use.

Notes on `hyperNodeDecisionRecordEnable`:

* The argument takes effect only together with `hyperNodeRankVerifyEnable`: the record is a by-product of the search that
  ranks the candidates and tries them in rank order. Without it the argument is ignored, and the scheduler logs a
  warning when the configuration begins to ask for it alone. It applies to the jobs that are placed by HyperNode: jobs
  with network topology, with SubGroups, or with PodGroup anti-affinity. A job with SubGroups in a cluster without
  HyperNodes is one of them: the cluster as a whole is its only candidate. Other jobs report what they report without
  it.
* The record changes nothing about the search: the same HyperNodes are tried in the same order, the same one is chosen,
  the plugins are called as often, and the same is recorded in the unschedulable job cache. It adds a summary to what a
  job reports, metrics, and log lines.
* Every candidate HyperNode of a search gets exactly one verdict:

  | Verdict | Meaning |
  |---------|---------|
  | selected | The job, or the SubGroup, was placed in the HyperNode. |
  | failed verification | It was tried in the HyperNode and was not placed there: its pods do not fit, or they fit and the HyperNode has no score that can be used. |
  | skipped by resources | The HyperNode was not tried, because its free resources cannot hold what has to be placed: `hyperNodeFitBoundEnable` left it out. A HyperNode also counts as skipped for a job when nothing of the job was tried in it and a SubGroup, or the job as its only SubGroup, was left without a HyperNode inside it by the free resources. |
  | not evaluated | The search ended before it came to the HyperNode, which ranks after the one that was selected or is of a wider tier. |
  | not selected | The job fits the HyperNode, and another one was chosen. That happens where the candidates of a tier cannot be ranked and are all tried, and to a HyperNode in which a job with SubGroups could only wait for resources that are being released when another one was preferred to it (see `subGroupJobRankVerifyEnable`). In the summary of a job that is not placed the count appears only when choosing among the HyperNodes the job fits failed with an error, which the scheduler log tells: no other HyperNode was chosen then. |

  The HyperNodes that were removed before the candidates were ranked are counted apart: those that a plugin did not
  offer (the tiers above `highestTierAllowed`, the domains of required PodGroup anti-affinity), those in which the job,
  or with `hyperNodeQueueNodeFilterEnable` its queue, can use no node, and those whose free resources add up to less
  than `minResources`. The HyperNode summary of the job reports them, as without the argument.
* A job for which no HyperNode is found reports a summary of its search, as a part `Search:` between the parts
  `HyperNode:` and `Node:` of the message of the `Unschedulable` condition of its PodGroup and of the `Unschedulable`
  event of the PodGroup. With `hyperNodeRankVerifyEnable` and `hyperNodeFitBoundEnable`, a job of two pods that must
  share one of four racks, of which three have room for one pod and the fourth has nodes the pods do not select,
  reports without the argument:

  ```text
  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Node: job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: 4 node(s) didn't match Pod's node affinity/selector.
  ```

  and with it:

  ```text
  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources; Node: job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: 4 node(s) didn't match Pod's node affinity/selector.
  ```

  The same job, when all four racks have room for one pod only, reports
  `Search: no placement exists, tier-1: 4 skipped by resources`, and when no rack has the free resources that
  `minResources` asks for, so that none is a candidate, `Search: no placement exists, no hyperNode is available`.
* The summary says `no placement found` when a candidate was tried: the search is not complete, and a job that failed
  verification in a HyperNode might fit it with its pods on other nodes or its SubGroups in another order. It says
  `no placement exists` only when no candidate was tried and none is left that the job fits: every candidate was
  removed before the search or skipped by resources, which no placement of the pods changes. The statement is relative
  to what the allocate action saw when it searched the job:
  * the resources that are free or being released on the nodes the job can use, without what the jobs that were
    searched before it in the session were given or wait for;
  * no eviction: the summary is the result of the `allocate` action. An action that runs after it, such as `preempt`,
    `gangpreempt` or `reclaim`, can still place the job by evicting pods. A job reports no summary when one of its
    pods that request resources was given a node in the session, that is, when the message is built the pod is
    `Allocated` (given a node and not yet bound) or `Pipelined` (waiting on a node for resources that are being
    released): its PodGroup does not say `no placement exists` while it says that pods are `Pipelined`. A pod without
    resource requests does not count: the search does not place it, and the `backfill` action gives it a node in every
    session while the job waits for the others, so a job with such a pod, a launcher for example, reports its summary;
  * the HyperNodes that pass the filters, and `minResources` as the PodGroup declares it. The check of the total
    resources removes a HyperNode that has less free than `minResources`, on the nodes the queue can use with
    `hyperNodeQueueNodeFilterEnable`. A PodGroup whose `minResources` is more than `minMember` of its pods request
    reports `no placement exists, no hyperNode is available` although those pods would fit.
  A candidate can be skipped by resources, and the summary can say `no placement exists`, without
  `hyperNodeFitBoundEnable`: when the check of the total resources leaves a SubGroup, or the job as its only SubGroup,
  no HyperNode inside the candidate and nothing of the job was tried in it.
* The summary holds counts by tier only, with the tier names and in the tier order of the HyperNode summary next to it:
  the widest tier first, although the search begins with the narrowest. It names no HyperNode and holds no rank, no
  score, no tie round and nothing of the retry of `subJobOrderRetryEnable`: those change from session to session for a
  job that stays pending, and every change of the message is an update of the status of the PodGroup. The summary names
  at most 8 tiers and is at most 512 bytes long. Both limits work the same way: tiers are left out from the widest on
  and counted in front of the others (`3 wider tiers not listed; tier-8: ...`), so that the narrowest tiers, in which
  the search begins and which hold the most candidates, are named; with long tier names more tiers are left out, until
  the summary fits. Only when a single tier is too long alone is its text cut, and marked with `...`. The widest tier
  of a job that no hard network topology limits is the cluster as a whole: one candidate, as in the HyperNode summary,
  and no HyperNode object. `hyperNodeFitBoundEnable` never skips it, so it is skipped by resources only when it has
  less free in all than a SubGroup requests.
* For a job that is searched from the same state, the counts do not depend on the order in which the candidates were
  tried, on how ties were broken, on the tie round or on the retry: such a job reports the same summary in every
  session, and the status of its PodGroup is written as often as without the argument. The counts do depend on that
  state, and every change of a count is one update of the status of the PodGroup, and of none of its pods:
  * **A job that waits ahead.** A job that is searched before it in the session and can only wait for resources that
    are being released is given a place anew in every session, and where HyperNodes or nodes score the same for it,
    another one from session to session (by its tie round with `deterministicTieBreakEnable`, at random without).
    What it waits for is not free for the jobs behind it. A HyperNode can then be `skipped by resources` for a job
    behind in one session and `failed verification` in the next, and the summary can change between
    `no placement exists` and `no placement found`, while no pod and no node of the cluster changes. Without the
    argument the message of such a job changes only when the count of available HyperNodes or the reason of the one
    pod it names does. In a test of 20 sessions the PodGroup of the job behind was updated 11 times instead of once
    (10 to 14 times with ties at random). It lasts as long as the job ahead waits: the grace period of the pods it
    waits for, or without end for a pod that hangs in termination, with up to one update per scheduling period for
    every pending job behind it.
  * **A cluster that changes.** A count changes when the free resources of a candidate cross what the job needs. The
    HyperNode summary has counts that follow the total free resources of a HyperNode; the summary of the search adds
    the split between `failed verification` and `skipped by resources`, which also follows how the free resources
    are spread over the nodes. A job that no plugin restricts has every HyperNode as a candidate. In randomly drawn
    scenarios the argument added 0.4 % to 1.9 % updates of PodGroups. In a constructed worst case, 20 pending jobs
    and 64 racks that cross the threshold one after the other, it was seven times as many (140 instead of 20 in 20
    sessions): every pending job is updated once whenever a rack crosses.
  * **The cache of unschedulable jobs** (feature gate `UnschedulableJobCache`). A job that the cache holds is not
    searched while it is held, and reports neither `HyperNode:` nor `Search:` nor `Node:` in those sessions, with or
    without the argument: its summary is on the PodGroup from the session that searched it to the next one, and it
    does not follow a job that waits ahead. A job that the cache does not hold is searched in every session and keeps
    its summary: for example one whose candidates were all removed by the check of the total resources, or one that a
    plugin keeps off nodes.

  Do not set the argument where many jobs with network topology stay pending while pods hang in termination, or
  in a cluster whose racks hover around what those jobs need, unless the cache of unschedulable jobs holds them.
* The pods report what they report without the argument: the summary is in no pod condition and in no pod event, so a
  count that changes updates one PodGroup and none of its pods. The scheduler writes it to the condition and the
  event of the PodGroup; for a Volcano Job, the job controller copies the message of the condition into the
  `PodGroupPending` event of the Job, so `kubectl describe` of the Job shows the summary as well.
* When the argument is unset again, or the scheduler is rolled back to a version without it (which ignores the key),
  the next session rewrites the condition of every pending PodGroup once, without the summary. A PodGroup that was
  scheduled in the meantime keeps its last `Unschedulable` condition, with the summary, until it is pending again or
  deleted, as it keeps the old text without the argument; events expire as events do. The metrics stay at their last
  values until the scheduler restarts.
* For authors of plugins: `JobInfo.FitError()` returns the message with the summary once the allocate action has
  searched the job, unless a task of the job that requests resources was given a node since (it is `Allocated` or
  `Pipelined`); `JobInfo.FitErrorForTasks()` returns the message without the summary.
* The summary is that of the search of the job itself. For a job with SubGroups it counts the HyperNodes the job was
  tried in, and not the racks its SubGroups were tried in inside them: those searches are made again in every trial of
  the job, and their number depends on the order the HyperNodes and SubGroups were tried in. They are counted in the
  metrics and logged. The part `Node:` still names a pod of the job with the reason of the last HyperNode by name.
* With `subJobOrderRetryEnable`, a job that another order of its SubGroups places is a job that is placed: its
  decision is logged with the HyperNode the retry selected, which the search had found the job not to fit in the order
  of its SubGroups. A job that the retry does not place reports the summary of the search; the summary does not tell
  that other orders were tried. The log lines and the metrics of the retry tell.
* A job that is placed logs one line at verbosity 3, `Selected hyperNode for job`, with the HyperNode, its tier, its
  rank among the candidates (1 is the first one tried) and its score, the counts of the verdicts, and the candidates
  that were left before it with their reasons: the pod with the first name that found no node, with its reason, for
  a candidate that failed verification, and what the resources hold for one that was skipped. At most 16 candidates
  are listed, the rest is counted (`and 2 more`). At verbosity 4 every tier of every search, of a job and of a
  SubGroup, logs the verdict of each candidate in the order they were tried (`Verdicts of the candidate hyperNodes of
  job`, `... of subJob`), the first 256 candidates of a tier and the number of the others, and a job that is not
  placed logs its summary (`No hyperNode found for job`). The reasons are made texts only for these lines: at verbosity
  3 for a job that is placed, at verbosity 4 for every candidate that a line lists.
* The metrics `volcano_hypernode_search_decisions_total`, `volcano_hypernode_search_candidates`,
  `volcano_hypernode_search_trials`, `volcano_hypernode_search_candidates_left_out` and
  `volcano_hypernode_search_winner_rank` count the searches of jobs and of SubGroups (label `unit`), see
  [metrics](../design/metrics.md). They have no label that names a job. A SubGroup is searched once in every trial of
  its job, so its searches are many more than the jobs. A SubGroup that is placed on the nodes a preemption nominated
  it to is not searched, and not counted. A job that waits for resources that are being released is searched, and
  counted as `placed`, in every session it waits in.
* What a search keeps does not grow with the number of candidates: counts by tier, the HyperNode that was selected
  and, for the log, at most 16 candidates with their reasons. Nothing of it is kept after the search of the job.
* A job that is ready and has pods left beyond `minAvailable` is searched again in the same session for those pods:
  both searches are counted and logged. When the second one finds no HyperNode, the pods that are left report why, as
  without the argument. The PodGroup has no `Unschedulable` condition then, and the `Unschedulable` event that is
  recorded for it in that session, as without the argument, carries the summary of the second search, unless a pod of
  the job that requests resources waits on a node for resources that are being released.

## FAQ
* How can I decide which plugins should be grouped into a tier? How many tiers should I set for my business?
> In most scenarios, users should not concern about how to divide plugins to different tiers. It's OK to configure all
plugins within a single tier. Only on condition that it is related with **eviction** will you need to think of how to organize
the plugins in different tiers. For example, when enable `reclaim` action, the scheduler will try to collect a set of victims.
In order to reduce the influence to users' business, it is reasonable to pick out victims as less as possible. Then you can 
configure the plugins evicting the least pods in the first tier. And configure other plugins with eviction at the second tier.
If the first tier can pick out victims, it will not call the functions registered in the plugins, which is configured at
the second tier.

