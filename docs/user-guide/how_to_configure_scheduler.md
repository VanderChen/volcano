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

| Argument                      | Default | Description                                                                                                                                                                                                                                                |
|-------------------------------|---------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `deterministicTieBreakEnable` | `false` | When several HyperNodes or nodes have the same highest score, choose among them by a key instead of at random, so that the same candidates with the same scores lead to the same choice. Only the `allocate` action is affected. See the notes below. |
| `hyperNodeRankVerifyEnable`   | `false` | Score the candidate HyperNodes of a SubGroup, and of a job without SubGroups, before trying to place it in any of them, try them from the best score down and keep the first one in which it fits, instead of trying all of them. See the notes below. |
| `hyperNodeFitBoundEnable`     | `false` | Do not try to place a job or SubGroup in a candidate HyperNode whose nodes do not have the free resources to hold the pods that still have to be placed. The pods are placed as without the argument; what a job that is not placed reports changes. See the notes below.          |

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
  only the HyperNodes of its SubGroups are ranked.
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

## FAQ
* How can I decide which plugins should be grouped into a tier? How many tiers should I set for my business?
> In most scenarios, users should not concern about how to divide plugins to different tiers. It's OK to configure all
plugins within a single tier. Only on condition that it is related with **eviction** will you need to think of how to organize
the plugins in different tiers. For example, when enable `reclaim` action, the scheduler will try to collect a set of victims.
In order to reduce the influence to users' business, it is reasonable to pick out victims as less as possible. Then you can 
configure the plugins evicting the least pods in the first tier. And configure other plugins with eviction at the second tier.
If the first tier can pick out victims, it will not call the functions registered in the plugins, which is configured at
the second tier.

