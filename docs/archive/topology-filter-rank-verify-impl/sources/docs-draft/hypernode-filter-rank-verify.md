# HyperNode Search in Allocate: Filter, Rank, Verify

[@VanderChen](https://github.com/VanderChen); Nov 30, 2026

## Summary

For a job that is placed by HyperNode, the `allocate` action today dry-runs the job in every candidate HyperNode of a tier, discards every dry run, scores the candidates in which the job fit, and replays the dry run of the best one. This document replaces that search by three fixed stages:

1. **Filter**: remove the candidates that cannot hold the job, and say why.
2. **Rank**: order the remaining candidates of a tier before anything is placed in them, by the scores the existing plugins give (`HyperNodeOrderFn`). Equal scores are ordered by a tie key.
3. **Verify**: try the candidates in rank order with the unchanged per-task flow. The first candidate in which the job fits is the result, and its allocation is kept instead of being discarded and replayed.

Five additions sit around the stages: a **node view**, through which every stage reads the nodes of a HyperNode that the job can use; a **fit bound**, a necessary condition on resources that leaves a candidate out without a trial; the **usable region** of a required PodGroup anti-affinity, which excludes nodes instead of whole HyperNodes; a **retry** with other orders of the SubGroups when the search found nothing, bounded by the structure of the job; and a **decision record**, with which a job that is not placed reports how many candidates of each tier failed verification or were skipped by resources.

Effects, measured per step on a prototype ([Performance](#performance)): a job that fits is tried in one candidate instead of in all of them (20 jobs on 64 racks: 2.8 s to 67 ms per `allocate`). The chosen HyperNode stays the same for jobs without SubGroups, apart from the exceptions listed under [Behaviour Changes](#behaviour-changes-and-compatibility). The tasks of the chosen candidate get one Allocate event and no Deallocate event, so volumes that bind on first consumer and ResourceClaims work with a hard topology. A job that has to avoid one zone and needs the other two is placed (0 of 4 pods to 4 of 4), and a job whose SubGroups block each other is placed by another order.

Status: proposal with a prototype on `volcano-sh/volcano` `master` at `2006640ed`. Every step is behind an argument that is off by default; with all arguments off the scheduler places jobs, reports reasons and calls plugins as today. All steps are implemented. The measurements on the whole stack are pending, and [What the Prototype Showed](#what-the-prototype-showed-about-this-proposal) lists where building the prototype corrected the proposal and what is proposed as follow-up.

## Motivation

### Terms

| Term | Meaning |
| --- | --- |
| HyperNode, tier | A HyperNode is a set of nodes or of HyperNodes, such as a rack or a zone. Its tier tells how wide it is; a lower tier is narrower. The examples use tier 1 = rack, tier 2 = zone, tier 3 = region. |
| Unit | What is placed as a whole: a job (PodGroup), or a SubJob of it. |
| SubGroup, SubJob | A SubGroup policy splits the pods of a PodGroup into SubGroups. The scheduler handles each SubGroup as a SubJob. A job without a SubGroup policy has one default SubJob. |
| Candidate | A HyperNode a unit may be placed in as a whole. Plugins offer the candidates grouped by tier (the "gradients"). |
| Trial | Placing a whole unit in one candidate with the real predicates, node scores and `Statement.Allocate`, without committing. A trial can be discarded. Other documents call it a dry run. |
| Ready, waiting | A unit is ready when enough of its pods are placed to be bound (with `gang`: `minAvailable`). It waits (is "pipelined") when the pods it needs are placed on resources that are still being released; nothing is bound yet. A trial works when it leaves the unit ready or waiting. |
| Hard topology | `networkTopology` with mode `hard`: all pods of the unit must be in one HyperNode of at most `highestTierAllowed`. |
| Required PodGroup anti-affinity | A term that keeps a PodGroup out of the domains (HyperNodes of the tier of the term) that matching PodGroups occupy. See [PodGroup Topology Affinity](group-topology-affinity.md). |
| Usable nodes, node view | The nodes of a HyperNode a job can use, and the object of the `allocate` action that answers this for every stage. |
| Fit bound | An upper bound of the number of pending pods that the free resources of a set of nodes can hold. |
| Tie, tie round | Candidates with the same best score are tied. The tie round of a job is the number of earlier sessions in which `allocate` tried to place it. |

### How allocate searches today

The search is used for jobs with a hard network topology, with a SubGroup policy, or with PodGroup anti-affinity ([Network Topology Aware Scheduling](./Network%20Topology%20Aware%20Scheduling.md), "Allocate Action").

```text
allocateForJob(job):
  the plugins offer candidate HyperNodes, grouped by tier
  for each tier, from narrow to wide:
    for each candidate C of the tier:
      try the whole job in C        # SubJob by SubJob; each SubJob runs the same loop inside C
      remember the result, discard the trial
    if the job fit some candidates:
      score those and take the best # at random among equally scored ones
      replay the trial of the best one
      return
  no tier has a solution: the job is unschedulable in this session
```

Scores are used only after the trials, and the winner is discarded and replayed. The problems below follow from these two properties and from evaluating constraints on HyperNode names.

### Problems

**1. The cost grows with the number of candidates.** A hard-topology job of 4 tasks that fits each of R empty racks triggers `2*4*R + 4` Allocate events: 12, 36, 132 and 260 for R = 1, 4, 16 and 32, with R times the predicate calls. Every event calls the event handlers of all plugins. In the benchmark of this work, 20 jobs of 8 pods on 64 racks cost 10,208 task trials and 20,420 Deallocate events to place 160 pods. The draft [#5811](https://github.com/volcano-sh/volcano/pull/5811) reports about 5.5 minutes to schedule one PodGroup on a cluster of 6000 nodes and 9600 HyperNodes for the same reason.

**2. The replay breaks plugins whose Allocate cannot be replayed.** A task has one scheduling state per plugin, and a later trial overwrites what an earlier one reserved. When the winner is not the last candidate that was tried, the replay finds the state of another trial. On a Kind cluster, a pod with a `WaitForFirstConsumer` PersistentVolumeClaim in a job with a hard topology was not running after 45 s in three of three runs: the volume never bound. A pod with a ResourceClaim that is not allocated yet can fail to be bound in the same way.

**3. A required PodGroup anti-affinity removes whole candidates.** The term is evaluated on HyperNode names: a HyperNode that holds an occupied and a free domain is dropped as a whole. Take zones A, B and C with two racks of one node each; a node holds one pod; a matching PodGroup runs in A. A job of four pods that must avoid A needs B and C together. The region is no candidate because it contains A, and B and C hold two pods each: 0 of 4 pods are placed although four free nodes exist. A user reported this defect. It occurs with and without SubGroups ([Section 3](#3-the-usable-region-of-a-required-podgroup-anti-affinity)).

**4. A fixed order of the SubGroups can block a solution.** Two racks; rack a has room for one pod, rack b is empty. A job has two SubGroups of one pod that must each fit a rack: the pod of X may use any node, the pod of Y selects the nodes of rack a. X is handled first and placed in rack a, the fuller one; Y has no room; the job is not placed. With Y first both are placed. No other order is ever tried.

**5. Random ties make runs unrepeatable.** One PodGroup, created and deleted eight times on four equally scored racks of a Kind cluster, landed in three different racks. A placement cannot be reproduced when a user asks about it.

**6. A pending job cannot say why.** The node-level reasons come from one candidate, the last one by name. Nothing tells how many candidates were looked at and why each was not used, and a placed job says nothing about why this HyperNode.

## Goals and Non-Goals

Goals:

- **G1 Keep schedulability.** With an argument off, nothing changes. With it on, a job that is placed today is still placed, and in the same HyperNode unless the argument is documented to change the choice.
- **G2 Miss fewer placements**, with one general mechanism per class of missed placement.
- **G3 Efficiency.** A job that fits is not tried once per candidate. The extra work for a job that fits nowhere is bounded by the structure of the job.
- **G4 A search that can be retold.** The same input gives the same result, and a decision can state the rank and the verdict of every candidate.
- **G5 No change to plugin contracts.** Predicates, node scoring, queue and quota plugins and device plugins are not changed. The tasks of the chosen candidate are allocated once.
- **G6 Step-by-step rollout.** Each step has its own argument, off by default and read in every session.
- **G7 Extensibility.** A rule about which nodes a job may use is declared by a plugin, not coded into the search.

Non-goals: a global optimum across jobs (jobs are still placed one after the other in the order of queues and priorities); how nodes are chosen for the tasks inside a HyperNode; preemption, reclaim and backfill, including gang preemption and gang reclaim; new API fields; affinity and anti-affinity between SubGroups, which Volcano does not implement; rules whose candidates are combinations of HyperNodes ("at most k racks"), several topologies at once, and scores that need the result of a trial.

## Design

### Overview

```text
search for one unit: a job, or a SubJob inside the candidate of its job

  FILTER   candidates of the plugins, by tier (gradients, intersected by name)
           - drop HyperNodes in which the job can use no node                    (node view)
           - drop HyperNodes whose usable free resources are below minResources  (total resource check)
  for each tier, from narrow to wide:
    RANK   score every candidate on its usable nodes; sort by score, then by the tie order
    VERIFY for each candidate in rank order:
             the fit bound shows it cannot hold the pods -> leave it out, keep the numbers   (no trial)
             the trial fails                              -> discard it, keep the reason, next candidate
             the trial works                              -> keep this allocation, stop
  no tier worked:
    RETRY  for a job with SubGroups: the candidates in which a SubGroup was blocked, with other orders
    still nothing -> unschedulable in this session, with the reasons the search left
```

Units nest as today: to verify a candidate for a job is to place its SubJobs in it one after the other, and each SubJob runs the same stages inside that candidate.

| Stage | Reads | Decides | Guarantees |
| --- | --- | --- | --- |
| Filter | Gradient callbacks of the plugins; the node view; `minResources` | Which HyperNodes are candidates of each tier | It only removes. A removed HyperNode is counted with its reason in the summary of the job. |
| Rank | `HyperNodeOrderFn` scores on the usable nodes; the tie order | The order in which the candidates of a tier are tried | Nothing is placed. A tier that cannot be ranked reliably is searched as today. |
| Verify | The fit bound; the unchanged per-task flow | The candidate that is used | Every placement passed the real predicates. The winner is allocated once and kept. |

### 1. Filter

Two steps exist today: the plugins offer the HyperNodes a unit may be placed in and the framework intersects their answers by name; `FilterGradientsByMinResource` then removes a HyperNode whose free resources add up to less than `minResources` of the unit. A new step between them removes a HyperNode in which the job can use no node: a trial would find no node in it and report nothing useful. The total resource check then counts the usable nodes only. Both changes do nothing unless a plugin registers a job node filter or `hyperNodeQueueNodeFilterEnable` is on.

### 2. The node view and its providers

Today the stages of a search read different nodes: the total resource check and the HyperNode scores see all nodes of a HyperNode, and only the trial applies the node filter of the queue. A HyperNode whose free resources are on nodes the job cannot use passes the check, scores high, and fails when it is tried. The node view gives all stages one answer.

| Nodes | Read by | Left out |
| --- | --- | --- |
| `rankNodes` | Total resource check, fit bound, HyperNode scores | Nodes that job node filters remove. With `hyperNodeQueueNodeFilterEnable`: also the nodes the queue cannot use. |
| `verifyNodes` | The trial, which places tasks on these nodes only; nominated nodes | Nodes that job node filters remove and nodes the queue cannot use, with or without the argument. |

Two kinds of providers narrow the nodes. `QueueNodeFilterFn` exists (`nodegroup` registers one); its answer holds for a session and is kept per queue and HyperNode. `JobNodeFilterFn` is new:

```go
// JobNodeFilterFn narrows nodes to those a job can use.
type JobNodeFilterFn func(job *JobInfo, nodes []*NodeInfo) (usable []*NodeInfo, reason string)
```

A plugin registers it with `Session.AddJobNodeFilterFn`. It is asked while the HyperNode gradient of the plugin is enabled, once in the search for a job, about all nodes of the session; every HyperNode is narrowed by that answer. The contract: only leave nodes out, keep their order, add none; whether a node is usable must not depend on the other nodes passed and must not change during the search. An answer that breaks the contract never lets a job onto a node the plugin did not return: the framework keeps the nodes that were given and returned, and logs an error. `reason` names the rule in a few words and is reported with the HyperNodes the rule excludes.

Only `allocate` reads the node view; a rule that must hold wherever a task is placed also needs a predicate. The number of nodes a task samples in a HyperNode still follows from all nodes of the HyperNode.

### 3. The usable region of a required PodGroup anti-affinity

A constraint can mean two things, which a search by names cannot tell apart. A **container** says that the unit must be inside one of these HyperNodes (hard topology); the HyperNodes are alternatives. **Usable nodes** say that the unit may only use these nodes and need not be in one HyperNode (required anti-affinity). The rule is: a candidate is a container, and a trial in it uses only its usable nodes.

With the plugin argument `antiaffinity.usable-region.enable`, `group-topology-affinity` no longer removes HyperNodes for required terms from the gradients of `allocate`. It registers a `JobNodeFilterFn` that removes the nodes of the domains that matching PodGroups occupy; a node is judged as its finest HyperNode is judged by name.

```text
                     region                      tier 3
          +-----------+-----------+
       zone A       zone B      zone C           tier 2: required anti-affinity at this tier
       /    \       /    \      /    \
     a1     a2    b1     b2   c1     c2          tier 1: one node each, one pod per node
     [peer PodGroup]

job: four SubGroups of one pod, each must fit a rack
by names: candidates b1 b2 c1 c2 (one SubGroup fits each), B and C (two fit each); region dropped  -> 0 of 4
by nodes: the same candidates first; then the region with the usable nodes of b1 b2 c1 c2          -> 4 of 4, none in A
```

A job that is placed without the argument, looked at on its own, is placed on the same nodes with it: the HyperNodes that are legal by name stay candidates with all their nodes, and the added candidates are wider than the tier of the term, so they are tried after all of them. This needs a regular tree: every HyperNode has a lower tier than its parent, and the HyperNodes that hold a node are its finest HyperNode and the ancestors of that one. The plugin checks this when a session opens; for a topology that is not regular it logs an error once and excludes by name in that session. Searches for victims (`PurposeEvict`) and the validation of a nominated HyperNode still compare names.

### 4. Rank

The candidates of a unit are compared by three keys:

1. **Tier**: narrow tiers first, as today. Tier and score are never weighed against each other.
2. **Score**: the sum of the `HyperNodeOrderFn` scores of the plugins, as today, but computed before anything is placed and on `rankNodes`. With `network-topology-aware`, the HyperNode that is fullest with the unit in it comes first.
3. **Tie**: equally scored candidates are tried in random order, every order being equally likely, or in the order of the tie key ([Section 9](#9-deterministic-tie-break)).

`hyperNodeRankVerifyEnable` ranks the candidates of a SubJob (scored together, as today) and those of a job without a SubGroup policy (scored one at a time, as today). Jobs with SubGroups are covered in [Section 7](#7-jobs-with-subgroups).

Why the choice stays the same: let C be the candidates of a tier, F those in which a trial works, and s the score. Today the best of F by s is taken after trying all of C. Sorting C by s and taking the first candidate that works gives the same one, provided that s is known before the trial and does not depend on F, that a trial does not depend on trials that were discarded before it, and that ties are decided by the same rule.

A tier is searched as today, all candidates tried and the best one replayed, when ranking would not lead to the same choice: when a plugin fails to score a candidate or gives it negative infinity or not a number, and when a job without SubGroups could be placed in a smaller HyperNode inside a candidate that was not tried for the job (this happens when `minResources` of the PodGroup asks for more than its pods).

A scoring plugin must not depend on what a trial leaves behind. A score that depends on which other candidates are scored works but can change the choice. `network-topology-aware` has one such term: among the HyperNodes that share the highest resource score it prefers the one in which the SubGroup already has pods.

### 5. Verify

Verification is the existing per-task flow (`allocateResourcesForTasks`): PrePredicate, predicates, node scoring and `Statement.Allocate` for each task on `verifyNodes`, then the check whether the unit is ready or waiting. Plugins see the same calls as today, fewer of them. Three things differ:

- **The first candidate that works is the result.** Candidates ranked after it are not tried.
- **The winner is kept.** Its statements stay applied; there is no Deallocate and no replay, so a plugin that keeps state per allocation has the state of the allocation that is used. Candidates ranked before the winner in which the unit did not fit are allocated and released as today.
- **With rank and verify alone, a job that fits nowhere reports what it reports today.** The search restores what trying the candidates in the order of their names would have left. The exception is a SubGroup that was placed before its job failed: its leftover pods report the reasons of the HyperNode it was placed in.

A node that preemption nominated for a pod is tried first only when it is among `verifyNodes`. Otherwise the pod is placed as without the nomination and keeps its `nominatedNodeName`.

### 6. The fit bound

The total resource check cannot see fragmentation: a rack whose nodes have 4, 2, 2 and 0 CPUs free passes for a gang of two pods of 4 CPUs, and holds one of them. With `hyperNodeFitBoundEnable`, before a SubJob is tried in a HyperNode, the action counts how many of the pending pods the resources can hold, and does not try the HyperNode when that is fewer than the pods that still have to be placed.

- **Placeable**: for every node and every size of pod (pods with the same requests), the number of pods the node takes one after the other, the smallest over the requested resources; summed over the nodes, at most the number of pods of that size; summed over the sizes. Free resources are what the resource predicate uses: idle plus releasing, less what is promised to pods that wait.
- **Needed**: what the plugins that decide readiness ask for. A plugin declares it with the new `Session.AddSubJobMinTasksFn`; `gang` declares `minAvailable` less the tasks that are ready, waiting, or pending without requests. `Session.SubJobPlacementLowerBound` combines the declarations. It returns 1 when no enabled plugin decides, so a configuration without `gang` still places the pods that fit.

The bound is a necessary condition: a HyperNode is left out only when a trial in it would fail. Whatever is inexact makes the bound larger: other predicates are not looked at, and every size is counted as if it had the nodes to itself, so a HyperNode that is not left out can still fail its trial. The guards: the cluster as a whole is never left out; a HyperNode without nodes, pods behind a scheduling gate and pods of more than 16 sizes are left to the trial; so are nodes that hold all pending pods while more are needed; a resource other than CPU and memory is not counted on a node that has more than about 8Ti of it idle or releasing, because the scheduler holds such amounts rounded.

When the last candidate by name is left out, the job reports `In hyperNode <name>: resources fit at most <n> of <m> required pods: Insufficient <resource>.` on its first pending pod and in the condition of the PodGroup.

### 7. Jobs with SubGroups

Today a job with SubGroups is scored in a candidate by the HyperNodes its SubJobs chose inside it, which is known only after the trial. `hyperNodeRankVerifyEnable` alone therefore ranks the candidates of its SubJobs and still tries the job in every candidate of the job. `subGroupJobRankVerifyEnable` ranks the candidates of the job as well:

- **Score**: the sum, over the SubJobs with pods to place, of the scores the plugins give the candidate itself for that SubJob, each asked about it alone. Pods outside any SubGroup count as one more SubJob. A tier with one candidate is not scored.
- **Ready before waiting within a tier**: the candidates are tried from the best score down until one leaves the job ready to be bound. A trial that leaves it waiting is discarded while the tier has other candidates; when none makes it ready, the candidates in which it could wait are tried again in rank order and the first is kept. A job that is bound today is therefore bound.

The two scores can order the candidates of a tier differently, so the job can be placed in another HyperNode of the same tier. The tier does not change.

### 8. Retry with other orders of the SubGroups

`subJobOrderRetryEnable` adds a retry that runs only after the search ended without a HyperNode for a job with SubGroups, in any tier. A job that the search places is placed exactly as without the argument, and plugins see the same calls. The retry has three parts: the rule, prechecks that keep hopeless candidates out, and kinds of SubGroups, which keep the number of orders down.

#### 8.1 The rule

- **Candidates.** Those in which a trial of the search placed at least one SubGroup and then had no room for another one (a *blocked* SubGroup). They are tried again from the narrowest tier to the widest, within a tier in the order in which the search tried them, each until its orders are used up.
- **Promoted set.** Per candidate, a set of SubGroups that starts empty and only grows: the SubGroups that were blocked in the last trial join it. The next order has the promoted SubGroups first and the others after them in the order they had. Among the promoted ones, a SubGroup that must fit a narrower tier comes first, and of two with the same tier the one that was blocked last. A promoted SubGroup that is blocked again moves before the others.
- **A retry** is one trial of the whole job in the candidate in that order. A trial goes on after a SubGroup that has no room, so it ends knowing every blocked SubGroup. An order that was tried in the candidate is not tried again, and the trial of the search counts as the trial of its order. The first trial that works places the job, ready or waiting; it is kept and not replayed. The candidates after it are not tried, and candidates are not compared: a job that can wait in a HyperNode waits there, also when another order would bind it in a wider one.
- **End.** There is no number of retries to configure. The retry in a candidate ends in exactly one way, reported as `end_reason`: `succeeded`; `front_subgroup_unplaced` (the first SubGroup of an order has no room although nothing else of the job is placed, for a job that needs every SubGroup); `nothing_blocked` (a trial failed and no SubGroup was blocked, which happens to jobs that have SubGroups or pods they do not need); `promoted_subgroup_blocked_again` (a promoted SubGroup has no room again, and only SubGroups of its own kind, or none, are handled before it); `step_bound` (as many orders were made as it takes at most to promote every SubGroup, the bound D of Section 8.3).
- **A failed retry leaves no trace.** The reasons on the pods and the PodGroup, the state of the tasks, the recorded HyperNodes and the nominations are those the search left. Nothing stays allocated.

A job *needs every SubGroup* when its `minMember` is the number of its pods, or when every policy of the SubGroups with pods to place has as many SubGroups as its `minSubGroups` and none of them is ready already.

#### 8.2 Prechecks

For a job that needs every SubGroup, three checks keep a candidate out of the retry without a trial. The candidate is counted under the reason:

| `end_reason` | The candidate is left out when |
| --- | --- |
| `same_usable_nodes` | a candidate before it, which is a narrower one, has the same usable nodes: its trials would repeat the trials made there. |
| `capacity_short` | its usable nodes have less of a resource free (idle or being released, and not promised to a pod that waits) than the pods that must be placed request in all. |
| `count_short` | the HyperNodes of a tier inside it have room for fewer SubGroups than must each fit one of them. Three SubGroups that need 4 CPUs in a rack each do not fit a zone with 12 CPUs free of which two racks have 4 and two have 2. |

The last two look at free resources only, and no plugin is asked: failing one of them proves that no order places the job in the candidate, and passing proves nothing. A job that is ready without one of its SubGroups is tried again in every candidate, because it may leave out the SubGroups a candidate has no room for.

#### 8.3 Kinds of SubGroups

The rule alone promotes one SubGroup per step. A pending job of k SubGroups that is one rack short is then tried k - 1 more times in every candidate, in every session, although its SubGroups are replicas of each other and every order of them is the same order. So SubGroups of the same *kind* are taken to be interchangeable.

- **A kind.** Two SubGroups are of the same kind when they come from the same SubGroup policy, have as many pods to place, and their pods are the same to the scheduler, one for one in the order in which they are handled: the same requests, role, priority, node selector, node affinity, tolerations, host ports, images and volumes. A SubGroup is a kind of its own wherever that is in doubt: when one of its pods has pod affinity, pod anti-affinity or a topology spread constraint, uses a PersistentVolumeClaim or a ResourceClaim, or was nominated to a node, and when the SubGroup has pods that are placed already or was nominated to a HyperNode.
- **Labels and annotations.** Of the labels and annotations of a pod only the keys count that something reads: the label keys in the selectors of the pod affinity terms and topology spread constraints of any pod, those in the selectors of Services, ReplicationControllers, ReplicaSets and StatefulSets (by which pods without a constraint of their own are spread), and the keys that plugins declare. A label that nothing reads, such as the index a controller writes to every pod (`volcano.sh/task-index`), does not tell two SubGroups apart; comparing all labels would make every SubGroup of a Volcano Job a kind of its own. The keys are collected once in a session, for its first retry.
- **Declaration by plugins.** A plugin declares the keys it reads:

  ```go
  type PodMetadataKeysFn func() (labels, annotations []string)

  func (ssn *Session) AddPodMetadataKeysFn(name string, fn api.PodMetadataKeysFn)
  func (ssn *Session) PodMetadataKeysRead() (labels, annotations sets.Set[string], complete bool)
  ```

  It has to when it decides where a pod is placed or whether its job counts as placed: when it filters or scores nodes or HyperNodes, offers the HyperNodes a job or SubGroup is tried in, narrows the nodes of a queue or a job, tells whether a pod of a queue may be allocated, or tells whether a job or SubGroup is ready or can wait. A plugin that only orders jobs, SubGroups or pods is not asked. **Fallback:** when an enabled plugin that decides has not declared, `complete` is false and every SubGroup is a kind of its own; no placement is missed, and the retry costs what it costs without kinds. Of the built-in plugins, `predicates`, `nodeorder`, `binpack`, `proportion`, `capacity`, `gang`, `sla`, `nodegroup`, `network-topology-aware` and `group-topology-affinity` declare. `deviceshare`, `resource-strategy-fit`, `tdm`, `task-topology`, `numa-aware`, `usage`, and `extender` with a verb for predicates, for prioritizing or for the readiness of a job do not.
- **Doubling.** When a kind has promoted SubGroups and another SubGroup of it is blocked, as many more of its SubGroups are promoted as are promoted already, taken from the end of the order. The promoted SubGroups of a kind so double from step to step instead of growing by one.
- **Orders within a kind are tried once.** An order that differs from one that was tried only in which SubGroups of a kind stand where is not tried; the result of the first is taken for it. A job whose SubGroups are all of one kind therefore makes no retry trial at all, except one when the search handled the pods that a SubGroup has beyond its `subGroupSize` out of turn.
- **Bound D.** At most D orders are made in a candidate: D is the sum over the kinds of `1 + ceil(log2(m))`, m being the number of SubGroups of the kind, which is as many steps as it takes at most to promote every SubGroup. D is 10 for two policies of 16 SubGroups, 14 for two policies of 64, and the number of SubGroups when each is a kind of its own.

#### 8.4 What is guaranteed, and the known limits

For one class of jobs the retry places the job whenever one of its candidates has room for it, whatever the order of its SubGroups: all its pods request the same resources and may use the same nodes, nothing but the free resources of the nodes limits where they run, every SubGroup has the same number of pods and is placed with all of them at once, and the job needs all of them; the SubGroups may differ in the tier they must fit. For other jobs the retry finds a placement in some cases and not in others: only the order changes, a SubGroup still chooses its HyperNode as in the search, and the orders tried are those the failures lead to, not all orders. A job that is still not placed means **no placement was found**, never that none exists.

The retry rests on two assumptions, each of which can only miss a placement. It reads `minMember` and `minSubGroups` as `gang` does: where another plugin decides before `gang` whether a job is ready or can wait, the retry can give up a candidate in which the job could have waited. And it takes a SubGroup that has no room while nothing else of the job is placed to have no room in any order, which is not so for a SubGroup whose pods must run next to pods of another SubGroup of the job (required pod affinity).

Kinds make the retry miss placements that it finds when every SubGroup is a kind of its own, by two mechanisms:

1. **Taking one order for another is not always right.** Pods that are the same to the scheduler still choose differently among nodes that score the same for them. Take a rack with two nodes that have 6 and 4 CPUs free, and a job of two SubGroups with a pod of 3 CPUs and a pod of 2 CPUs each, which fits only with both pods of 3 CPUs on the first node. When the pods of the SubGroup that is handled first take other nodes, the job is not placed, although it would be with the other SubGroup first, and that order is not tried.
2. **Doubling skips the numbers in between.** When the promoted SubGroups of a kind go from two to four, the order with three of them first is never made. A job that fits only with such a number of them first is missed, also when every SubGroup has one pod.

| Where it was measured | Every SubGroup a kind of its own | With kinds |
| --- | --- | --- |
| Random scenarios in which the SubGroups of a policy have the same pods: jobs placed by the retry | 188 | 152, which is 19% fewer: 32 of 116 missed where the SubGroups have two pods of different sizes (first mechanism), 4 of 72 where their pods are of one size (second mechanism) |
| Random scenarios in which few SubGroups are of a kind | | The same jobs are placed |
| Kind cluster, first mechanism: six jobs like the example above, unschedulable job cache on | 6 of 6 running within 8 s | 1 of 6; the other five were searched once without a retry trial, were then held by the cache, and were pending after 20 s |
| Kind cluster, second mechanism: racks with 6, 7 and 8 free slots; three SubGroups of one pod of 2 slots and five SubGroups of one pod of 3 slots | Running after 3 retries | Pending for as long as the cluster does not change: 7 retries in each of three candidates in every session, `step_bound`. Nothing in this case is random. |

A variant that tries the numbers a doubling skips, by bisection, was measured and not adopted. In the random scenarios it recovered the 4 placements of the second mechanism for 0.013% more task trials and lost none; by a reading of its change, not by a run, it would still leave the job of the cluster case pending. It does not touch the first mechanism.

### 9. Deterministic tie-break

With `deterministicTieBreakEnable`, tied HyperNodes and tied nodes are ordered by a 64-bit hash of the unit, the name of the candidate and the tie round of the job. The unit is the namespace and name of the PodGroup, and of the SubGroup, when a HyperNode is chosen, and the UID of the pod when a node is chosen. The unit spreads different jobs over tied candidates. The round makes a job that stays pending try the tied candidates in another order in each session; a key without it would repeat a first choice that led nowhere, which the random choice of today does not.

### 10. Unschedulable job cache

The [unschedulable job cache](unschedulable-job-cache.md) decides when to look at a job again from the rejections a search recorded. Stopping early and leaving candidates out record fewer rejections, so:

- A job is not cached (`Session.MarkJobUncacheable`) in a session in which a search for it stopped at a candidate before trying others it can still use; in which it was placed while the fit bound left a HyperNode out; in which a job node filter kept it off nodes of a HyperNode; or in which the retry made a trial for it and it is still not placed.
- A job that is not placed is recorded for the HyperNodes the fit bound left out as rejected by the resources, with its pods and without a node, so that a release on any node wakes it. With the fit bound, or with `hyperNodeQueueNodeFilterEnable` for a job whose queue narrowed its HyperNodes, the same completes the record for the HyperNodes the total resource check removed; with the retry it completes the record for the candidates that `capacity_short` or `count_short` left out. Without these arguments such HyperNodes leave no record, as today.
- A job that the retry places is recorded like a job the search places, with the rejections of the kept trial. A job for which the retry made no trial, such as a job of one kind, is recorded and cached as without the argument.
- The decision record changes no record.

### 11. Decision record

`hyperNodeDecisionRecordEnable` records what every search for a HyperNode decided about every candidate, and uses the record in three places: a summary in what a job that is not placed reports, log lines, and metrics. It takes effect only together with `hyperNodeRankVerifyEnable`, because the record is a by-product of the search that ranks and verifies; alone it is ignored, and a warning is logged when the configuration begins to ask for it. The record only observes: the same HyperNodes are tried in the same order, the same one is chosen, the plugins are called as often, and the same is recorded in the unschedulable job cache.

**Verdicts.** Every candidate of a search gets exactly one:

| Verdict | Meaning |
| --- | --- |
| `selected` | The job, or the SubGroup, was placed in the HyperNode. |
| `failed verification` | It was tried in the HyperNode and was not placed there. |
| `skipped by resources` | The HyperNode was not tried, because its free resources cannot hold what has to be placed: the fit bound left it out, or nothing of the job was tried in it and the total resource check left a SubGroup no HyperNode inside it. The latter does not need `hyperNodeFitBoundEnable`. |
| `not evaluated` | The search ended before it came to the HyperNode, which ranks after the selected one or is of a wider tier. |
| `not selected` | The job fits the HyperNode and another one was chosen: in a tier that is searched as today, or for a candidate in which a job with SubGroups could only wait. |

The HyperNodes that were removed before the candidates were ranked (not offered by a plugin, no usable node, less free than `minResources`) are counted apart. The part `HyperNode:` of the message reports them, as today.

**The part `Search:`.** A job for which no HyperNode is found reports a summary of its search between the parts `HyperNode:` and `Node:` of its message:

```text
... HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources; Node: job-task-0: In hyperNode zone-0-rack-3: 0/4 nodes are unavailable: ...
```

- **Format.** `no placement found` or `no placement exists`, then the tiers that have candidates, separated by `; `, each with its counts by verdict, separated by `, `. The tiers come in the order of the part `HyperNode:`, the widest first, although the search begins with the narrowest. The summary holds counts only: no HyperNode name, rank, score or tie round, and nothing of the retry. Those change from session to session for a job that stays pending, and every change of the message is a write of the status of the PodGroup. For a job with SubGroups the summary counts the candidates of the job, not those of its SubGroups inside them, which go to the log and the metrics.
- **Found or exists.** `no placement found` is reported whenever a candidate was tried: the search does not try every placement of the pods. `no placement exists` is reported only when no candidate was tried and none is left that the job fits: every candidate was skipped by resources, or every HyperNode was removed before the search (`no placement exists, no hyperNode is available`). "Exists" is relative to what the `allocate` action saw when it searched the job: the resources that are free or being released on the nodes the job can use, without what the jobs searched before it in the session were given or wait for; no eviction, so `preempt`, `gangpreempt` or `reclaim` can still place the job; and `minResources` as the PodGroup declares it, which can be more than `minMember` of its pods request.
- **Bounds.** The summary names at most 8 tiers and stays within 512 bytes. With more tiers the narrowest ones are named, and the wider ones are counted before them as `<n> wider tiers not listed`; a summary that is still too long drops further wide tiers the same way, and only a single tier that is too long on its own is cut.
- **Where it appears.** In the `Unschedulable` condition and the `Unschedulable` event of the PodGroup and, because the job controller copies the message of the condition, in the `PodGroupPending` event of a Volcano Job. It is in no condition and no event of a pod: a count that changes updates one PodGroup and none of its pods. `JobInfo.FitError()` returns the message with the part, and the new `JobInfo.FitErrorForTasks()` returns it without.
- **When it is left out.** A job that is placed reports no summary, also when it only waits or when the retry placed it. Neither does a job that has a task with resource requests that is allocated or waits on a node when the message is built: an action that ran after `allocate` gave it the node, and the PodGroup must not say `no placement exists` while it counts pods as `Pipelined`.

**Log lines.** A job that is placed logs one line at verbosity 3, `Selected hyperNode for job`, with the HyperNode, its tier, its rank and its score, the counts of the verdicts, and the candidates that were left before it with their reasons (at most 16; the rest is counted). At verbosity 4 every tier of every search logs the verdict of each candidate in the order they were tried (`Verdicts of the candidate hyperNodes of job`, `... of subJob`; the first 256 candidates), and a job that is not placed logs its summary (`No hyperNode found for job`).

**Metrics.** Five, labelled by `unit` (`job` or `subjob`) and never by a job: the counter `volcano_hypernode_search_decisions_total` with `result` = `placed`, `not_found` or `no_placement`, and the histograms `volcano_hypernode_search_candidates`, `volcano_hypernode_search_trials`, `volcano_hypernode_search_candidates_left_out` and `volcano_hypernode_search_winner_rank`. A SubGroup is searched once in every trial of its job, so the searches of SubGroups are many more than those of jobs.

**What is kept.** The counts by tier and the selected HyperNode of the last search of each job, dropped when the next session begins. The candidates with their reasons are kept only while the job is searched, and a reason is made a text only for a log line that shows it.

**How stable the summary is.** For a job that is searched from the same state the counts do not depend on the order of the trials, on ties, on the tie round or on the retry: the job reports the same summary in every session, and its PodGroup is written as often as without the argument. The counts do depend on that state:

- **A job that waits ahead.** A job that is searched earlier in the session and can only wait for resources that are being released is given a place anew in every session, and among HyperNodes or nodes that score the same for it another one from session to session. What it waits for is not free for the jobs behind it. A HyperNode can then be `skipped by resources` for a job behind in one session and `failed verification` in the next, in a cluster in which no pod and no node changes. In a test of 20 sessions the PodGroup of the job behind was written 11 times instead of once (10 to 14 times with ties at random). This lasts as long as the job ahead waits, which is without end for a pod that hangs in termination.
- **A cluster that changes.** A count changes when the free resources of a candidate cross what the job needs, also where the rest of the message stays as it is. In random scenarios the argument added 0.4% to 1.9% updates of PodGroups. In a constructed worst case, 20 pending jobs and 64 racks that cross the threshold one after the other, it was seven times as many: 140 instead of 20 in 20 sessions.
- **The unschedulable job cache.** A job that the cache holds is not searched and reports none of the three parts while it is held, so it does not follow a job that waits ahead. A job that the cache does not hold, such as one that a node filter keeps off nodes, is searched in every session and shows both effects.

The argument should not be set where many jobs with network topology stay pending while pods hang in termination, or in a cluster whose racks hover around what those jobs need, unless the unschedulable job cache holds those jobs.

## Configuration

The arguments of the `allocate` action are set under `configurations` of the scheduler configuration; the usable region is an argument of the `group-topology-affinity` plugin ([user guide](../user-guide/how_to_configure_scheduler.md#action-arguments)). All are read at the beginning of every session, so an edit of the ConfigMap takes effect in the first session after the scheduler has loaded it, without a restart. An argument that is removed, or whose value cannot be read as a boolean, is `false`.

| Argument | Where | Scope | Depends on |
| --- | --- | --- | --- |
| `deterministicTieBreakEnable` | `allocate` | All jobs: ties among HyperNodes and among nodes | Nothing |
| `hyperNodeRankVerifyEnable` | `allocate` | Candidates of SubJobs, and of jobs without a SubGroup policy | Nothing |
| `hyperNodeFitBoundEnable` | `allocate` | Jobs placed by HyperNode, with either search | Nothing |
| `subGroupJobRankVerifyEnable` | `allocate` | Candidates of jobs with a SubGroup policy | `hyperNodeRankVerifyEnable`. Alone it is ignored and does not turn the other on; a warning is logged when the configuration begins to ask for it. |
| `antiaffinity.usable-region.enable` | `group-topology-affinity` | Jobs with a required PodGroup anti-affinity term, in `allocate` | A regular HyperNode tree. Otherwise the terms exclude by name in that session and an error is logged once. |
| `hyperNodeQueueNodeFilterEnable` | `allocate` | Jobs of queues that a plugin limits to nodes (`nodegroup`) | Nothing |
| `subJobOrderRetryEnable` | `allocate` | Jobs with a SubGroup policy for which the search finds no HyperNode | Nothing. The trials of the retry are made by the search that is configured. Kinds apply only while every enabled plugin that decides placement declares the pod keys it reads; otherwise every SubGroup is a kind of its own. |
| `hyperNodeDecisionRecordEnable` | `allocate` | Jobs placed by HyperNode: the summary of a job that is not placed, log lines, metrics | `hyperNodeRankVerifyEnable`. Alone it is ignored and does not turn the other on; a warning is logged when the configuration begins to ask for it. |

## Behaviour Changes and Compatibility

With an argument off, the step it guards is not reached. From rank and verify on, every step was compared with its base on random sessions (placements, messages on pods and PodGroups, plugin callback counts, cache records) and was the same; on Kind, the changed builds with the arguments off behaved like the unmodified build in every scenario that was run. A scheduler without these changes ignores the new keys. With an argument on:

**`deterministicTieBreakEnable`.** Ties are decided by the key; the result stays within what the random choice allows. A PodGroup that is deleted and created again under the same name chooses the same HyperNode among tied ones; its new pods choose anew among tied nodes. The rounds are kept in memory and start from zero after a restart and when the argument is turned off. Only the choice among the evaluated candidates is repeatable: where a pod is offered more nodes than the scheduler evaluates (`--minimum-feasible-nodes`, `--percentage-nodes-to-find`), that part differs between sessions.

**`hyperNodeRankVerifyEnable`.** The chosen HyperNode is the best-scored one in which the unit fits, as today, except:

- The preference of `network-topology-aware` for the HyperNode a SubGroup already uses can apply where it did not, and not apply where it did, because it depends on which candidates are scored (3 of 12,000 random scenarios differed).
- Equally scored candidates of a job without SubGroups are chosen evenly; today the choice is random but not even.
- Nominated nodes of a job without SubGroups are tried only in the first candidate, which is the best-scored one where it was the first by name.

Other visible changes: a job that is placed or waits reports the reasons of the chosen HyperNode, and its leftover pods are `Unschedulable` where they could be `Schedulable` on a node of a discarded trial; pods with a ResourceClaim or a `WaitForFirstConsumer` volume are bound where the replay could fail; a job that fits nowhere costs the scores in addition to the trials, the more so the more pods it has.

**`hyperNodeFitBoundEnable`.** The same pods are placed in the same HyperNodes. What a job that is not placed reports changes: no pod is placed and released in a HyperNode that is left out, so no pod is `Schedulable` on its account, and the condition can count `2/2 tasks in gang unschedulable` instead of `1/2`. A cluster autoscaler that acts on `Unschedulable` then sees every pod of such a job. The count can also go down: a pod keeps `Schedulable` from an earlier trial when the last HyperNode by name is left out. Reasons other than resources, such as taints, are not reported for a HyperNode that is left out.

**`subGroupJobRankVerifyEnable`.** A job that is placed today is placed, and a job that is bound today is bound.

- The job can be placed in **another HyperNode of the same tier**: the candidate that is fullest as a whole instead of the one with the fullest HyperNodes for its SubGroups (about 5% of the placed jobs in random scenarios).
- A job that needs fewer SubGroups than it has (`minSubGroups`) gets the SubGroups it needs either way. How many of the **surplus SubGroups** are placed depends on the chosen HyperNode and can be more or fewer; a job with a hard topology stays in that HyperNode, so the difference lasts.
- **Later jobs in the session** find another HyperNode taken: one of them can be placed elsewhere, lose its place, or get one.
- The HyperNode recorded for a job that is placed in several steps can be of a wider or a narrower tier. A job that waits today can be bound. Far fewer placed jobs are cached, so their leftover pods are tried in every session.

**`antiaffinity.usable-region.enable`.** A job looked at on its own is placed as without the argument, or is placed where it was not placed at all.

- **Later jobs in the session** can stay pending where they were placed, because the job that is now placed across the free domains uses them. Of two jobs that exclude each other, the one that is handled first is placed.
- **Pod status writes.** A pending job that was not tried at all is now tried in the wider HyperNodes in every session. Its pods can report `Schedulable` with the node of a trial where they reported `Unschedulable`, and the node can change between sessions. On a Kind cluster the pods of such a job were updated 56 to 64 times in 20 sessions, where they were not updated without the argument. The PodGroup itself was not updated.
- **Placement annotation.** A job that is placed across top-level HyperNodes is recorded in the annotation `volcano.sh/job-allocated-hypernode` as `<cluster-top-hypernode>`, the internal name of the cluster as a whole. A job with a soft topology across top-level HyperNodes is recorded so today.
- The summary counts `<n> excluded by podGroupAntiAffinity` and `<n> partly excluded by podGroupAntiAffinity`. A job that a term keeps off nodes is not cached. Preemption and reclaim do not make room for a job that needs several free domains.

**`hyperNodeQueueNodeFilterEnable`.** Jobs of queues that are not limited to nodes are placed as without it. A job of a limited queue is placed in the candidate that scores best by the nodes its queue can use, which can be another one. A job that is placed without the argument can stay unplaced when `minResources` of its PodGroup is above what its pods request, because the check compares it with the nodes the queue can use. HyperNodes the queue cannot use are not tried, so pods can report `Unschedulable` where a trial made them `Schedulable`. A job that is placed in a HyperNode the queue can use in part is recorded in the HyperNode that holds its pods, which can be inside the chosen one.

**`subJobOrderRetryEnable`.** Only jobs with SubGroups for which the search finds no HyperNode are affected; a job that the search places is not tried again and pays nothing.

- A job that the retry places uses nodes that **later jobs in the session** find taken.
- **A retry trial that only waits is kept.** The first trial that works places the job, also when the job only waits there for resources that are being released while a wider candidate, or another HyperNode of the same tier, would bind it. The job holds the nodes of its pods in every session until those resources are free, so a job behind it that would have run without the argument stays pending meanwhile, and neither of the two runs. In 24,000 random sessions the retry placed a job 605 times, 114 of them waiting; 80 other jobs lost their place to a job that the retry binds and 26 to a job that only waits, and 18 more went from bound to waiting.
- A job that is still not placed reports exactly what it reports without the argument.
- **A job of one kind makes no retry trial.** It is searched, reported and cached by the unschedulable job cache as without the argument, also when another order of its SubGroups would place it. A job that was tried again and is not placed is never cached and is searched in every session, so it keeps the reasons of the search where a cached job reports only that the pod group is not ready.
- With kinds the retry misses placements that it finds without them ([Section 8.4](#84-what-is-guaranteed-and-the-known-limits)).
- While a job is tried again no other job is scheduled, in every session while the job is pending ([Performance](#performance)). With the argument off, the counter `volcano_subjob_order_retry_trials_total` is exported with the value 0.

**`hyperNodeDecisionRecordEnable`.** Placements, trials, plugin calls, the conditions and events of pods and the records of the unschedulable job cache do not change. The message of the PodGroup of a job for which no HyperNode is found gets the part `Search:`, and the event of the PodGroup and the `PodGroupPending` event of a Volcano Job with it.

- A job that is searched from the same state reports the same summary in every session, and its PodGroup is written as often as without the argument.
- **A job behind a job that only waits** changes its summary as the job ahead waits elsewhere: 11 writes of its PodGroup instead of one in 20 sessions of an unchanged cluster. **A cluster that changes** adds 0.4% to 1.9% PodGroup updates in random scenarios, and seven times as many in a constructed worst case ([Section 11](#11-decision-record)). No pod is updated on account of the summary.
- A plugin outside the repository that calls `JobInfo.FitError()` gets the part as well, and so does a tool that parses the message of the PodGroup.

Upgrade and rollback:

- Upgrading changes nothing until an argument is set. Each argument can be turned on and off in the ConfigMap; on Kind the change took effect within 80 seconds of the edit, in the same scheduler pod. The search keeps no state between sessions except the tie rounds.
- Turning the usable region off: a job that is placed across several free domains keeps running, and its pods that are recreated are placed by name again. One missing pod finds its free domain. When pods are missing in two domains at once, a gang that is below its minimum without them stays pending until the argument is on again; a job whose running pods still meet `minAvailable` gets them back one after the other.
- Turning the decision record off, or rolling back to a scheduler without it: the next session writes the condition of every pending PodGroup once, without the summary. A PodGroup that was scheduled in the meantime keeps its last `Unschedulable` condition, with the summary, until it is pending again or deleted, as it keeps the old text today. The metrics keep their last values until the scheduler restarts.
- [PodGroup Topology Affinity](group-topology-affinity.md) states that a HyperNode wider than the tier of a required term is not a legal candidate. The usable region changes this; that document is updated to describe both behaviours.

## Observability

| What | Where |
| --- | --- |
| Effective arguments | V(3) `Search options of the allocate action changed`, when they change. Warning `Argument <name> of action allocate is ignored: it needs hyperNodeRankVerifyEnable, which is off` for `subGroupJobRankVerifyEnable` and `hyperNodeDecisionRecordEnable`. |
| Tie round | V(4) `Try to allocate resource for job with tie round`, key `tieRound`. |
| Rank | V(4) `Ranked hyperNodes for job` and `Ranked hyperNodes for subJob`, key `ranked` (`zone-1=150, zone-2=112.5`). V(4) `Not ranking hyperNodes for job, trying all of them: ...` and error `Cannot rank hyperNodes for job, trying all of them` for a tier that is searched as today. |
| Fit bound | V(3) `Leave out hyperNode whose resources cannot hold the tasks the subJob needs`, keys `placeable`, `needed`, `shortResources`. Message `In hyperNode <name>: resources fit at most <n> of <m> required pods: Insufficient <resource>.` |
| Node view | Summary of the PodGroup: `<n> excluded by <reason>`, `<n> partly excluded by <reason>`; reasons `podGroupAntiAffinity` and `queueNodeFilter`, joined by ` and `. V(4) `Leave out hyperNodes in which the job can use no node`. V(3) `Nominated node is not among the nodes the job can use, not trying it first`, keys `pod`, `node`, `hyperNode`, `reason`. |
| Usable region | Error `The usable region of required podGroup anti-affinity is not applied: the HyperNodes are not a regular tree`. Error `Job node filter did not return its input with nodes left out; ...` for a plugin that breaks the contract. |
| Retry | `Retry of job in hyperNode with other orders of its subJobs ended`, keys `retries`, `endReason`, `promoted`, `kinds`, `maxSteps`: at V(3) for a candidate in which a trial was made, at V(4) with `retries=0` for one without a trial. V(4) one line per retry, and one line when a plugin that decides does not declare the pod keys it reads. Counter `volcano_subjob_order_retry_candidates_total{end_reason}` counts the candidates, with and without a trial, by the eight reasons of Section 8. Counter `volcano_subjob_order_retry_trials_total` counts the trials of the retry, which is what it costs; it is exported with the value 0 from the start of the scheduler, also without the argument. |
| Decision record | The part `Search:` in the condition and the event of the PodGroup and in the `PodGroupPending` event of a Volcano Job; the log lines at V(3) and V(4) and the five `volcano_hypernode_search_*` metrics of [Section 11](#11-decision-record). The series of the metrics appear with the first search after the argument takes effect and keep their last values until the scheduler restarts. |
| Existing metrics | `e2e_job_scheduling_latency_milliseconds`, `e2e_job_scheduling_duration` and `e2e_job_scheduling_last_time` are updated when a pod is placed in a trial: a job whose candidates are all left out adds no samples. `unschedule_task_count` follows the count in the condition. |

## Performance

The numbers are **measured per phase, to be re-measured on the final stack**. They come from the Go benchmark `BenchmarkAllocateWithHyperNodeSearch` (one execution of `allocate`, on a host with other load) and from Kind clusters.

| Workload | All off | On | Trials and events |
| --- | --- | --- | --- |
| Success: 20 jobs x 8 pods, 64 racks / 1024 nodes | 2.83 s | 67 ms (-97.6%), rank and verify | Task trials 10,208 to 160; Deallocate events 20,420 to 0 |
| Success: the same on 8 racks of 128 nodes | 1.03 s | 140 ms (-86.4%) | |
| Success: 8 jobs with SubGroups, 64 racks / 1024 nodes | about 2.9 s | about 50 ms, with the rank of jobs with SubGroups | Task trials 8,192 to 128; Deallocate events 8,192 to 0 |
| Success: 8 jobs with SubGroups, 16 zones / 128 nodes | about 1.36 s | about 18 ms | Task trials 4,000 to 256 |
| Failure: fragmented racks, 20 jobs, 64 racks | 89 ms | 27 ms (-70%), fit bound | |
| Failure: every rack holds 7 of 8 pods | 651 ms | 28 ms (-96%), fit bound | Task trials 1,280 to 0 |
| Failure: selector matches no node, 20 jobs | | No significant difference | The fit bound sees resources only |
| Failure: selector matches no node, 2 jobs x 1000 pods | 44.7 ms | 57.3 ms (+28%), rank and verify | Cost of scoring every candidate |

On Kind: a gang that fits no rack was tried 30 to 33 times in 10 seconds, and not at all with the fit bound; a job with a `WaitForFirstConsumer` volume and a hard topology was running after 5 to 7 seconds; a cached job was woken 2 seconds after resources were released in a rack that the total resource check had removed, instead of after about 105 seconds.

**The retry.** A job that the search places never enters the retry, so the success path is not affected. The table gives the task trials and the time of one `allocate` for one pending job. The benchmark rows are a job that is one rack short in each of two zones, with rank and verify, the fit bound and the rank of jobs with SubGroups on; the Kind rows are a job on a cluster of nine nodes with the retry alone. "Every SubGroup a kind of its own" is also what a configuration with a plugin that does not declare gets.

| Pending job | Retry off | Every SubGroup a kind of its own | With kinds |
| --- | --- | --- | --- |
| 32 SubGroups of one policy: one kind | 499, 42 ms | About 32 times the task trials | 499, 42 ms: no retry trial |
| 2 policies of 16 SubGroups: two kinds, D = 10 | 504, 49 ms | 16,105, 1.2 s | 5,037, 0.40 s |
| 2 policies of 64 SubGroups: two kinds, D = 14 | 2,049, 0.35 s | 261,893, 43 s | 28,649, 4.5 s |
| 128 SubGroups, short of free room, which the prechecks see | 2,032, 0.33 s | 2,032, 0.34 s (260,096, 41.7 s without the prechecks) | 2,032, 0.34 s |
| On Kind: 24 SubGroups in 3 policies of 8 | 165, 44 ms | 1,485, 405 ms | 330, 91 ms |
| On Kind: a Volcano Job of 6 interchangeable SubGroups | 63, 14 ms | 378, 85 ms | 63, 15.5 ms |

The cost is paid in every session, for every job that stays pending and for every candidate of it that is tried again, and the two multiply. In random scenarios the sessions in which the retry made trials cost 1.67 times the task trials with kinds (1.79 times without them), and at most 11.8 times in one session. The log of the scheduler grows by the same factor: at verbosity 3, the session of a job of 32 SubGroups that are a kind each wrote 106,218 lines instead of 3,326.

**The decision record.** Allocation counts of single benchmark runs; times are not measured yet. With the argument off the counts are those of the step before, within what two runs of one binary differ by (at most 0.09%). With it on, at verbosity 0: +0.03% for jobs that are placed (8 jobs with 4 SubGroups: 7,031,333 to 7,033,418 allocations per `allocate`) and +0.4% for jobs that fail (20 jobs on 64 fragmented racks: 346,555 to 348,067). At verbosity 3, 20 jobs that fail verification in 64 racks add 1,576 allocations.

<!-- M1/M2: final numbers -->

## Known Limitations

Of the design:

- Ranking does not help a job that fits nowhere: every candidate is still tried, and scored in addition. The fit bound removes only what resources prove.
- A candidate that scores high and is unusable for a reason the scores do not see (node selector, taint) is tried and fails; in such clusters the trials still grow with the number of those candidates.
- The retry is not complete, and it is paid for in every session while a job is pending. Its cost is bounded by D only where kinds apply. For a job whose SubGroups all differ, or with an enabled plugin that decides placement and does not declare the pod keys it reads (`deviceshare` and six more of the built-in plugins), it is the number of SubGroups times the search, in every candidate that is tried again. Kinds in turn miss placements in two ways ([Section 8.4](#84-what-is-guaranteed-and-the-known-limits)). The argument is not recommended for clusters in which jobs of many kinds of SubGroups can stay pending.
- A retry trial that only waits is kept and holds its nodes in the session, so a job behind it that would have run can stay pending while neither runs.
- The summary of the decision record alternates for a job that is searched behind a job that only waits, and adds writes of PodGroups in a cluster that changes ([Section 11](#11-decision-record)). `no placement exists` is a statement about the `allocate` action and about `minResources` as declared.
- Jobs are placed one after the other. Of two pending jobs that exclude each other the first takes the domains, and a small job can close the only domain a later, larger one fits.
- The node view applies to `allocate` only. Gang preemption and reclaim select HyperNodes by name; per-pod `preempt` and `reclaim` and `backfill` do not evaluate the usable region.
- "Ranked and failed means nothing inside fits" relies on trials that can be repeated. It is not verified where they cannot: HyperNodes with more nodes than the scheduler evaluates for a pod, random ties among nodes without the tie-break, and a readiness check that is not a function of the session. A third-party `HyperNodeOrderFn` that reads what a trial leaves gets other results.
- Not addressed: a small task taking the node a large task of the same unit needs; a job landing in a wider tier than necessary because a tier is left when all its candidates fail; an idle HyperNode losing to one that has only releasing resources (handled within a tier for jobs with SubGroups only).
- A nominated node that is not used stays in `status.nominatedNodeName` of the pod.

Existing issues seen during this work and not addressed by it:

- The `allocate` argument `predicateErrorCacheEnable` does not return to its default when its key is removed.
- `allocateFromNomination` reports success when a nominated node holds only some of the tasks nominated to it; the job is then not placed and keeps the nomination. The new code gives such a nomination up only when the node view narrowed the HyperNodes of the job.
- A placed job without a hard topology of its own is cached with the node keys of the chosen HyperNode only, so its remaining pods can be skipped although they fit elsewhere.
- The Recorder of the `allocate` action keeps the HyperNodes that discarded trials decided for the SubGroups of a job and applies them when the job is committed again in the same session. A SubGroup can so be recorded in a wider HyperNode than its tier limit, and pods that are added to it later report `0/n hyperNodes available ... (networkTopology)`. In random scenarios this happened to 1.9% of the bound jobs with no argument set, and to 5.9% of the jobs that the retry binds, which more often have pods left.
- A HyperNode that is deleted while its parent still lists it is kept and tried.
- A job across top-level HyperNodes is annotated with `<cluster-top-hypernode>`.
- When every candidate fails, the event of the PodGroup and the condition written by `gang` can disagree on the number of unschedulable tasks.

## What the Prototype Showed About This Proposal

The proposal started from a design that had been tried on a throw-away prototype with unit tests only. Building it step by step, with independent reviews, differential runs and Kind clusters, confirmed its core and corrected it in seven places.

What held as written:

- Ranking before the trials chooses, for jobs without SubGroups, the HyperNode that the search chooses today: no placement difference in 12,000 random scenarios of one generator and 3 in 12,000 of another, all three from the one score term that depends on which candidates are scored.
- The fit bound is a necessary condition: among 192,546 pairs of SubGroup and HyperNode that it left out, no trial would have worked.
- Keeping the winner removes the failures of volumes that bind on first consumer and of ResourceClaims.
- Excluding nodes instead of HyperNodes places the reported case and its variants, and no pod entered an excluded domain.
- The retry places the hand-made cases of the design and every job of the class it guarantees, and never makes more than D orders in a candidate.
- The steps can be switched in the ConfigMap without a restart, which was shown on Kind for the arguments up to the retry, and each behaves as its base while its argument is off.

What the prototype corrected:

1. **A rank needs scores at the granularity of the trials.** Ranking a job with SubGroups by the score of the candidate as a whole favoured candidates with terminating pods, in which the job could only wait: 486 of 9,000 random scenarios went from bound to waiting. "Ready before waiting within a tier" was added ([Section 7](#7-jobs-with-subgroups)).
2. **Float arithmetic near 2^53.** The fit bound was one pod short for resources that are counted in bytes: a node with 8Ti held 7 pods of 1Ti by the bound and 8 by the predicate. Such amounts are no longer counted.
3. **Cache records must tell a job that was placed from one that was not.** A record for a HyperNode that was left out, written for a job that was then placed elsewhere, kept the surplus pods of an elastic job from being looked at again.
4. **The retry is not affordable without kinds.** The most ordinary pending job, replicas of one role in a cluster that is slightly too small, was tried once more per SubGroup in every candidate: 0.35 s to 43 s per `allocate` at 128 SubGroups. The rule is not to be offered alone, so kinds were added.
5. **Kinds lose placements, in two ways.** The design said that taking SubGroups of a kind for interchangeable is not lossless, and gave no number. Measured, it loses 19% of what the retry places where kinds are common, and by a second mechanism that the design did not have: doubling skips the numbers in between, which keeps a constructed job pending for good.
6. **Kinds rest on a declaration that seven built-in plugins do not make.** With `deviceshare`, which is common where network topology is used, every SubGroup is a kind of its own, and the retry costs what it costs without kinds.
7. **"The message is the same in a cluster that does not change" holds only for a job that is searched from the same state.** A job behind a job that only waits sees other free resources from session to session, and its summary alternates.

Follow-ups that are proposed, none of them done here:

- Audit `deviceshare` and the other plugins that do not declare, and declare what they read. This comes first: without it the retry should not be proposed for clusters that use them.
- Improve the doubling. Bisection of the numbers that a doubling skips recovered the measured losses of the second mechanism at almost no cost, but would not, by a reading of the change, place the constructed job. Taking SubGroups for interchangeable only when all their pods are the same aims at the first mechanism and was not built.
- Decide whether a retry trial that only waits is kept. Keeping only the trials that bind placed as many bound jobs in the measurement; the jobs that wait would then stay unplaced.
- For the summary: a rate limit for changes that only move candidates between two verdicts, one count for `failed verification` and `skipped by resources` together, or no new tie round for a job that only waits.
- Fix the defect of the Recorder ([Known Limitations](#known-limitations)) as a change of its own, because it changes what is recorded with every argument off.

## Alternatives Considered

- **Bound the scan by sampling, or stop at "enough" feasible candidates** ([#5811](https://github.com/volcano-sh/volcano/pull/5811)). Cheaper to add. Ranking first stops at the best-scored feasible candidate and never skips a candidate while none has worked.
- **Joint backtracking over SubGroups.** It finds every case of SubGroups blocking each other. Rejected: every plugin would have to undo its event handlers and state exactly, which the replay shows they do not; the search could no longer be retold; the worst case is exponential.
- **Min-cost flow or integer programming.** Rejected: predicates of arbitrary plugins cannot be written as a model.
- **Rank the emptiest candidate first**, so that the first trial nearly always works. Rejected: on the design prototype it scheduled 71% of the free capacity of random job streams where ranking by the score scheduled 85%. Saving trials is the job of the fit bound.
- **One weighted sum of tier and score.** Rejected: a fuller zone would beat a rack that fits, against the topology the user declared.
- **Tie-break by name, or by a hash without the round.** By name all jobs prefer the same HyperNode. Without the round a job whose first choice leads nowhere repeats it: on the design prototype 8 of 16 such jobs were never placed.
- **A configured number of retries, or retries until an order repeats.** A fixed number does not grow with the job; without a bound the number of orders can grow exponentially with the number of SubGroups.
- **The rule of the retry without kinds, or kinds without the declaration by plugins.** Without kinds an ordinary pending job is tried once more per SubGroup in every candidate and session. Kinds without the declaration would take SubGroups for interchangeable that a plugin tells apart by a label, and skip trials that were due.
- **Ranks, scores or the retry in the message of a pending job.** Rejected: they change from session to session for a job that stays pending, and every change is a write of the PodGroup status. The summary holds counts only.
- **Keep one trial in the last candidate by name when the fit bound leaves all out**, to keep most of today's text. Rejected: it keeps one trial per unsolvable unit in every session instead of none.
- **Express the exclusion of a required term as a per-node predicate.** It would also hold in preempt, reclaim and backfill. Not done here because it changes those actions and their messages.
- **Make the usable region an argument of `allocate`.** Rejected: what changes is what the plugin declares, and the node view of the action works the same whether or not a plugin registers a filter.

## Test Plan

- **Unit tests.** Table-driven tests in the `allocate`, `framework`, `gang`, `network-topology-aware` and `group-topology-affinity` packages pin the behaviour of today before each change (callback counts, reasons, scores), and each rule of the new search with the argument off and on. One test pins, for every built-in plugin, which pod keys it declares. The existing scheduler tests were also run with each argument forced on; the only failures are tests that assert the behaviour with an argument off or compare the two searches.
- **Differential runs.** From rank and verify on, one probe per step ran random sessions on the tree before and after the step and compared placements, messages, callback counts and cache records: 5,000 to 45,000 sessions per step with the argument off, all the same. The first refactoring step was compared on 132 recorded scenario variants, byte for byte. With the arguments on: no placement difference in 18,000 pairs with the fit bound, and no trial that would have worked among 192,546 pairs of SubJob and HyperNode that it left out; no job with SubGroups lost its placement; no pod in an excluded domain in 9,800 sessions with the usable region. With the retry, in 144,000 single sessions and in runs of five consecutive sessions, a job that the search places was never tried again, a job that stayed unplaced reported and left what it does without the argument, and no placement broke a constraint. With the decision record a session is the session without it once `Search:` is taken out (14,880 single sessions and 108,000 sessions in runs of 20). These runs stay outside the repository, whose unit tests are small and deterministic.
- **Mutation checks.** For each step, 15 to 212 single mutants of the new code are run against the tests. Every mutant that is not marked equivalent is detected, except those that each step lists as uncovered with the condition under which they would show: 16 of 212 for the decision record, at most four for any other step.
- **Kind.** Each step that changes the binary, up to the retry, ran on a Kind cluster of up to nine nodes with three builds: unmodified, changed with the argument off, changed with it on. Scenarios: best rack fits and fails, SubGroups across racks, no fit, `WaitForFirstConsumer` volume, releasing resources, the reported anti-affinity defect and its variants, two jobs that exclude each other, a queue limited to a node group, cache wake-up, toggling each argument by ConfigMap, and for the retry blocked SubGroups, promoted sets that grow, kinds, the fallback for a plugin that does not declare, and the two known limits. The last runs passed 250 checks for the usable region and the queue node filter and 786 checks for the retry.
  <!-- TODO(verify): pending at the time of writing: the Kind run of the decision record on its final commit, and the regression over combinations of the arguments. -->
- **Benchmarks.** `BenchmarkAllocateWithHyperNodeSearch` has success and failure rows, among them a job that is one rack short in every zone for the retry; each step is compared with its base in alternating rounds. The measurement of the whole stack, and the comparison of missed placements with an exhaustive solver, are pending.

## Rollout Plan

The changes are a stack of branches that can be reviewed as independent pull requests, in the order of the stack. Each one keeps the behaviour of its base while its argument is off.

| # | Pull request | Argument |
| --- | --- | --- |
| 1 | Tests that pin how `allocate` searches HyperNodes; benchmark | None (tests only) |
| 2 | Tie key with rounds; arguments that return to their default | `deterministicTieBreakEnable` |
| 3 | Refactor: extract the trial of a job and of a SubJob in one HyperNode, and adopting the winner | None (no behaviour change) |
| 4 | Rank and verify; `Session.MarkJobUncacheable` | `hyperNodeRankVerifyEnable` |
| 5 | Fit bound; `AddSubJobMinTasksFn`, declared by `gang` | `hyperNodeFitBoundEnable` |
| 6 | Rank of jobs with SubGroups | `subGroupJobRankVerifyEnable` |
| 7 | Refactor: node view; `network-topology-aware` scores the nodes it is given | None (no behaviour change) |
| 8 | `JobNodeFilterFn`; usable region; update of `group-topology-affinity.md` | `antiaffinity.usable-region.enable` |
| 9 | Queue node filter in the node view | `hyperNodeQueueNodeFilterEnable` |
| 10 | Retry: the rule; two counters | `subJobOrderRetryEnable` |
| 11 | Retry: prechecks | Same argument |
| 12 | Retry: kinds; `AddPodMetadataKeysFn`, declared by ten built-in plugins | Same argument |
| 13 | Decision record; update of `scheduling-reason.md` and `metrics.md` | `hyperNodeDecisionRecordEnable` |

Pull requests 2 to 6 do not change what a constraint means and can go first. Pull request 8 changes what a required PodGroup anti-affinity term means for wider HyperNodes and needs explicit approval of that change. Pull requests 10 to 12 belong together: the rule alone costs too much for ordinary pending jobs. The decision record needs only rank and verify to be on; it was built last so that the record covers every verdict that the other steps add. Whether the arguments should also sit behind one feature gate is left to review. All defaults stay `false`.

## References

- [Network Topology Aware Scheduling](./Network%20Topology%20Aware%20Scheduling.md)
- [PodGroup Topology Affinity Design](group-topology-affinity.md), [Scheduling Reason](scheduling-reason.md), [Unschedulable Job Cache](unschedulable-job-cache.md), [Metrics](metrics.md)
- [How to Configure Scheduler: Action Arguments](../user-guide/how_to_configure_scheduler.md#action-arguments)
- [volcano-sh/volcano#5811](https://github.com/volcano-sh/volcano/pull/5811): bound the HyperNode candidate scan in `allocate`
