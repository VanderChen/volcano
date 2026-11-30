# Scheduling Reason

[@eggiter](https://github.com/eggiter); Aug 13, 2021
[@tgaddair](https://github.com/tgaddair); Dec 12, 2022
[@ouyangshengjia](https://github.com/ouyangshengjia); Mar 20, 2025

## Table of Contents

* [Table of Contents](#table-of-contents)
* [Problem](#problem)
* [Solution](#solution)

## Problem

- Currently, the reason and message in `pod.status.conditions["PodScheduled"]` and `podgroup.status.conditions["Unschedulable"]` is **NOT** informative, for example `x/x tasks in gang unschedulable: pod group is not ready, x Pending, x minAvailable`.
- Users want to know which one breaks the scheduling cycle and why is that.
- (@tgaddair): However, cluster autoscaling systems like [Karpenter](https://github.com/aws/karpenter) explicitly check for the `Unschedulable` reason on the pod to trigger scale-up (see [here](https://github.com/aws/karpenter-core/blob/fedb036e598fb51cda28bd5ae150743df009312f/pkg/utils/pod/scheduling.go#L25)). As such, we need to keep the `Reason` field consistent with default scheduler behavior.

## Solution

- Introducing an extra scheduling reasons in PodScheduled PodCondition:
  + `Schedulable`: means that the scheduler can schedule the pod right now, but not bind yet.

- Case:
  + 3 nodes: node1, node2, node3;
  + 6 tasks in the PodGroup(`minAvailable = 6`);
    + 3 tasks(Task1 ~ 3) can be scheduled and other 3 tasks(Task4 ~ 6) is unschedulable, thus the whole job is unschedulable.
  
- Current information:
  +  | Tasks     | Reason             | Message                                                                                                                                                                                         |
     |-----------|--------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
     | PodGroup  | NotEnoughResources | 6/6 tasks in gang unschedulable: pod group is not ready, 6 Pending, 6 minAvailable                                                                                                              |
     | Task1 ~ 3 | Unschedulable      | 6/6 tasks in gang unschedulable: pod group is not ready, 6 Pending, 6 minAvailable                                                                                                              |
     | Task4 ~ 6 | Unschedulable      | all nodes are unavailable: 1 plugin InterPodAffinity predicates failed node(s) didn't match pod affinity/anti-affinity, node(s) didn't match pod affinity rules, 2 node(s) resource fit failed. |

- Improved information:
  + | Tasks     | Reason             | Message                                                                                                                                                                                         |
    |-----------|--------------------|-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
    | PodGroup  | NotEnoughResources | **3/6** tasks in gang unschedulable: pod group is not ready, 6 Pending, 6 minAvailable; **Pending: 3 Unschedulable, 3 Schedulable**                                                             |
    | Task1     | **Schedulable**    | **Pod ns1/task-1 can possibly be assigned to node1, once minAvailable is satisfied**                                                                                                            |
    | Task2     | **Schedulable**    | **Pod ns1/task-2 can possibly be assigned to node2, once minAvailable is satisfied**                                                                                                            |
    | Task3     | **Schedulable**    | **Pod ns1/task-3 can possibly be assigned to node3, once minAvailable is satisfied**                                                                                                            |
    | Task4     | Unschedulable      | all nodes are unavailable: 1 plugin InterPodAffinity predicates failed node(s) didn't match pod affinity/anti-affinity, node(s) didn't match pod affinity rules, 2 node(s) resource fit failed. |
    | Task5 ~ 6 | Unschedulable      | **3/6** tasks in gang unschedulable: pod group is not ready, 6 Pending, 6 minAvailable; **Pending: 3 Unschedulable, 3 Schedulable**                                                             |

    - Note: Task5 ~ 6 are `Unschedulable` maybe because that this two locate after task4 by `TaskOrderFn`;

- In improved information, we can easily find the one that breaks the whole scheduling cycle and why dose that happen. Additionally,  we can find the histogram of reason why there are some tasks whose status is pending.

- A task is `Schedulable` when a node was found for it while the scheduler tried to place the job. With the
  `hyperNodeFitBoundEnable` argument of the `allocate` action, a job that is placed by HyperNode is not tried in one
  whose free resources cannot hold the tasks that have to be placed, so no task is `Schedulable` on account of such a
  HyperNode: all tasks of a job that fits no HyperNode can be `Unschedulable`, and the first one carries the reason
  `In hyperNode <name>: resources fit at most <n> of <m> required pods: Insufficient <resource>.` See
  [Action Arguments](../user-guide/how_to_configure_scheduler.md#action-arguments).

- Four more arguments change in which HyperNodes a job is tried, and with that which of its tasks are `Schedulable`.
  With `hyperNodeRankVerifyEnable` and `subGroupJobRankVerifyEnable` of the `allocate` action, a task that is left
  over of a job that is placed, or that waits, is `Unschedulable` and reports why it does not fit the chosen
  HyperNode, where it could be `Schedulable` on a node of a trial that was released. With
  `hyperNodeQueueNodeFilterEnable`, a job is not tried in a HyperNode of which its queue can use no node, so its tasks
  can be `Unschedulable` where they were `Schedulable`. With `antiaffinity.usable-region.enable` of the
  `group-topology-affinity` plugin, a job is tried in HyperNodes that a required PodGroup anti-affinity term kept it
  out of, so its tasks can be `Schedulable` where they were `Unschedulable`. With the last two, the part `HyperNode:`
  of the message of the PodGroup also counts, by tier, the HyperNodes of which the job can use no node
  (`<n> excluded by <reason>`) and those of which it can use some of the nodes (`<n> partly excluded by <reason>`).
  See [Action Arguments](../user-guide/how_to_configure_scheduler.md#action-arguments) and
  [PodGroup anti-affinity](../user-guide/how_to_use_podgroup_anti_affinity.md).

- The message of a PodGroup that is placed by HyperNode ends with the parts `HyperNode:` and `Node:`: how many
  HyperNodes of each tier are available to the job, and the reason of one of its tasks. With the
  `hyperNodeDecisionRecordEnable` argument of the `allocate` action, a job for which no HyperNode is found reports a
  third part `Search:` between them, the summary of its search: how many candidate HyperNodes of each tier were left
  in which way.

  ```text
  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources; Node: job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: 4 node(s) didn't match Pod's node affinity/selector.
  ```

  + The part is `no placement found` or `no placement exists`, followed by the tiers of the candidates, each with the
    counts of its candidates that `failed verification` (the job was tried in the HyperNode and does not fit), were
    `skipped by resources` (not tried: the free resources cannot hold what has to be placed), were `not selected`
    (the job fits, and no candidate was chosen) or `not evaluated` (an error ended the search before it came to
    them). Tiers are separated by `; `, the counts of a tier by `, `. The tiers come in the order of the part
    `HyperNode:`, the widest first, so that the two parts of one message are read and parsed the same way; the search
    itself begins with the narrowest tier.
  + `no placement exists` is reported only when no candidate was tried and none is left that the job fits: every
    HyperNode was removed before the search (`no placement exists, no hyperNode is available`) or skipped by resources.
    Otherwise the search, which does not try every placement of the tasks, reports `no placement found`. A candidate
    can be skipped by resources without `hyperNodeFitBoundEnable` as well, when the check of the total resources
    leaves a SubGroup no HyperNode inside it. `exists` is relative to what the allocate action saw when it searched
    the job: the resources that are free or being released on the nodes the job can use, without what the jobs
    searched before it in the session were given or wait for; no eviction; and, for the HyperNodes that were removed
    before the search, the `minResources` that the PodGroup declares, which can be more than `minMember` of its pods
    request.
  + A job does not report the part when one of its tasks that request resources is `Allocated` (given a node in the
    session and not yet bound) or `Pipelined` (waiting on a node) when the message is built: an action that runs
    after `allocate`, such as `preempt`, can place a job for which the search found no HyperNode. A task without
    resource requests does not count: the search leaves it to `backfill`, which gives it a node in every session.
  + The part names at most 8 tiers and is at most 512 bytes long. For both limits it leaves out tiers from the
    widest on and counts them in front of the others (`3 wider tiers not listed; tier-8: ...`), so that the narrowest
    tiers, which hold the most candidates, are named. Only a single tier that is too long alone is cut, with `...`.
  + The part holds counts only: no HyperNode name, rank, score or tie round. For a job that is searched from the same
    state the counts do not depend on the order of the trials, on ties, on the tie round or on the retry with other
    orders of the SubGroups, so the part is the same in every session. The state includes where the jobs that are
    searched before it in the session wait for resources that are being released: when such a job waits on another
    node from session to session, the counts of a job behind it can change, and with them the status of its PodGroup,
    in a cluster whose pods and nodes do not change.
  + In a cluster that changes, a count changes when the free resources of a candidate cross what the job needs,
    also where the other parts of the message stay as they are; the status of the PodGroup is then written for the
    part alone. With the cache of unschedulable jobs, a job that the cache holds is not searched and reports none of
    the three parts in those sessions.
  + The scheduler writes the part to the condition and the event of the PodGroup only. The `PodScheduled` condition
    and the `FailedScheduling` event of a pod are the same with and without the argument. The job controller copies
    the message of the condition into the `PodGroupPending` event of a Volcano Job, which so shows the part too.
  + `JobInfo.FitError()` returns the message with the part, and `JobInfo.FitErrorForTasks()` the message without it.
    A plugin outside this repository that calls `FitError()` gets the part as well once the argument is set, unless
    a task of the job that requests resources was given a node since the search (it is `Allocated` or `Pipelined`).
