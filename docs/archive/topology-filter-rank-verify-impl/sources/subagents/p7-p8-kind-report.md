<!-- 子代理 p7-kind-verifier 的报告，逐字保存。 -->
# Kind verification of P7b (usable region) and P8 (queue node filter) — task 015

Verified commits: P7b `ca0e75496` (tag `review/015-p7b`), P8 `55dd8f42c` (tag `review/015-p8`), against the unmodified scheduler `2006640ed881e632119eedb9d3fac82819402301`. These are the commits before the rebase onto P6; the run has to be repeated on the final commits (one command, see "How to repeat").

## Result

Both switches do on a real cluster what the implementer's report and the documentation say. With the arguments off, and with the unmodified scheduler given the new arguments, every scenario ends as with the unmodified scheduler. `compare.sh` ran 215 checks; all are ok.

| Scenario group | Result |
| --- | --- |
| 1. Reported defect (K1) | pass: 0/4 before, 4/4 with the argument, no pod in the occupied zone |
| 2. Variants (K2 a–d, HB4–HB6), including no common parent | pass, with deviation D1 (what is recorded for the placement) |
| 3. Controls (fits one zone, preferred only, no term, K3, 5 pods) | pass: same result and same nodes with the argument off and on |
| 4. Empty usable region | pass: Pending everywhere; new text with the argument |
| 5. Two jobs that must avoid each other, both orders (K6) | pass: never share a zone |
| 6. Pod recreated, scale-up, scheduler restart (K10) | pass |
| 7. Switch by ConfigMap only, and back to the unmodified scheduler (K30, K12) | pass, with deviation D4 (differs from the design's K12, matches the implementer) |
| 8. Status churn of a pending job (K5/K9/K13) | PodGroup: 0 updates everywhere. Pods: observation D3 (new pod status updates with the argument on) |
| Nominated nodes (K18, K19) | pass, with deviation D2 (no log line, nominatedNodeName cleared) |
| Irregular topology, unschedulable job cache, placement record | pass |
| 9. Queue node filter (K31) and a queue without node group | pass |
| Both node filters on one job | pass |

Deviations and observations, most important first (details below):

- **D3** With the argument on, a pending job whose usable region is too small has its pods rewritten every few sessions: 52–56 pod status updates and 81–85 events in 20 sessions, against 0 and 19 with the argument off. `hyperNodeFitBoundEnable` does not prevent it.
- **D1** A job placed across zones that have no common HyperNode is recorded as `<cluster-top-hypernode>`. The design (K2) wanted no virtual root name there. The unmodified scheduler writes the same name for a job without the term, as the implementer said.
- **D2** A nominated node the job may not use is skipped without any log line, and `status.nominatedNodeName` is empty after binding. The design (K18) expected a logged reason and the name to stay.
- **D4** After the argument is turned off, or the unmodified scheduler is put back, one recreated pod of a cross-zone job runs again; two pods in two zones stay Pending. The design (K12) expected the single pod to stay Pending; the implementer's report and the documentation say what was observed.
- **D5** Unchanged behaviour worth knowing: a job with the term that grows beyond its zone ends up in two zones in every configuration, the unmodified scheduler included.

## Environment

| Item | Value |
| --- | --- |
| Cluster | `vc-015-p7` (Kind v0.33.0, node image `kindest/node:v1.37.0`); the records come from two instances of it, a full run and a short second session |
| Kubernetes | v1.37.0 |
| Architecture | amd64 (host x86_64; the scheduler images are built for it) |
| Nodes | 9: one control-plane node and 8 workers |
| Volcano | chart of the P7b worktree; controller and webhook `2006640ed…`, log level 4, schedule period 1 s |
| Capacity | extended resource `vc015.volcano.sh/slot`, 8 per worker; a pod of a job asks for 6, so a node holds one |
| Workload image | `busybox:1.36` |
| Kubeconfig | `<workspace>/.015-p7-kind-scratch/kube/vc-015-p7.kubeconfig` (directory mode 700), not `/tmp/vc015-kube/`: my harness forbids writing under `/tmp`, and `common/env.sh` takes the directory from `VC015_KUBECONFIG_DIR`. `~/.kube/config` was not touched (still dated Nov 17); `kubectl` wrote its discovery cache under `~/.kube/cache` as usual |

Two topologies over the 8 workers (`kind/p7/manifests/topology-*.yaml`):

- **hb** (scenarios of P7b): `region-1` (tier 3) > `zone-a…d` (tier 2) > `rack-a1…d2` (tier 1) > one node per rack. Nodes are called a1, a2, b1 … d2. Without `region-1` the zones have no common HyperNode.
- **racks** (scenarios of P8): `zone-1`, `zone-2` (tier 2) > `rack-1…4` (tier 1) > two nodes per rack. Nodes are called 1a, 1b … 4b.

`vcjob` has no field for PodGroup anti-affinity, so every job is a `PodGroup` plus bare pods that name it (`scheduling.k8s.io/group-name`), as in the user guide. "Recreated" and "added" pods are created by the script as a controller would.

## Configurations

| Label | Scheduler image | Commit | sha256 of `/vc-scheduler` in the pod | allocate arguments | `group-topology-affinity` arguments |
| --- | --- | --- | --- | --- | --- |
| base | `volcanosh/vc-scheduler:2006640ed881e632119eedb9d3fac82819402301` | `2006640ed` | `4db23e3c…6863a19f` | `{}` | `{}` |
| base-key | same | same | same | `{"hyperNodeQueueNodeFilterEnable": true}` | `{"antiaffinity.usable-region.enable": true}` |
| off | `volcanosh/vc-scheduler:dev-015-p7` | `ca0e75496` | `94121166…fbbf35cc` | `{}` | `{}` |
| on | same | same | same | `{}` | `{"antiaffinity.usable-region.enable": true}` |
| on-all | same | same | same | `{"hyperNodeRankVerifyEnable": true, "hyperNodeFitBoundEnable": true, "deterministicTieBreakEnable": true}` | as on |
| toggle | `dev-015-p7`, then the unmodified image | | both | `{}` | changed through the ConfigMap |
| p8-off | `volcanosh/vc-scheduler:dev-015-p7-p8` | `55dd8f42c` | `6016bde9…9dacbe45` | `{}` | `{}` |
| p8-on | same | same | same | `{"hyperNodeQueueNodeFilterEnable": true}` | `{}` |
| p8-on-all | same | same | same | `hyperNodeQueueNodeFilterEnable` and the three of on-all, all `true` | as on |

- **Image check.** After every restart `run.sh` records the pod's image, imageID and arguments, the loaded configuration, and the sha256 of `/vc-scheduler` in the pod and in the local image (`results-p7/<label>/environment.txt`). They are equal in all 30 scheduler pods of the two sessions.
- **Which binary knows which argument** (`results-p7/images.txt`, `grep -c` on the binary): unmodified 0/0, P7b knows `antiaffinity.usable-region.enable` only, P8 knows both.
- **imageID.** The nodes report the digest of the import, not the local image ID. For `dev-015-p7` two digests appear on different nodes (`2feeffcb…`, `806244f2…`); the binary is the same in all of them.
- **Two tags, not one.** P8 is built as `dev-015-p7-p8` so that P7b and P8 cannot be confused in one cluster.
- **Build cache.** The builds of the recorded run reused Docker layers cached from my builds of the same worktrees earlier that day, which compiled the scheduler.

Scheduler configuration: `actions: "enqueue, allocate, backfill"`; tier 1 `priority`, `gang`; tier 2 `predicates`, `network-topology-aware` (binpack on the slot resource) and `group-topology-affinity` (P7b scenarios), `nodegroup` with `strict: false` (P8 scenarios), or both (scenario "stack"). Templates: `kind/p7/scheduler-conf*.tmpl.yaml`.

## Scenarios and results

"Before" is base, base-key and off, which recorded the same in every scenario. "After" is on and on-all, and p8-on-all where it ran the scenario. A record is running pods / pods, zones used, and the PodGroup annotation `volcano.sh/job-allocated-hypernode`. Node choice among equal nodes is random, so node sets are compared, not which pod is where. Full side-by-side output: `results-p7/compare.txt`.

### P7b: usable region

Setup unless noted: PodGroup `anchor` (label `app=inference`) runs one pod on a1. Zone d is filled by pods that belong to no job, so the cluster is the one of the report: zones a (occupied), b, c. The job has label `app=inference`, a required term to that label at tier 2, and 4 pods, which need the four nodes of zones b and c.

| # | Scenario (design case) | Before | After | Runs per label |
| --- | --- | --- | --- | --- |
| 1 | k1: every pod a SubGroup that must fit a rack (K1, HB1) | 0/4, Pending | 4/4 on b1,b2,c1,c2; `region-1` | 2 |
| 2 | k2a no SubGroups (K2a); k2b job hard tier 3 (K2b); hb4; hb5 SubGroups of 2 per zone; hb6 job soft tier 2 | 0/4 | 4/4 on b1,b2,c1,c2; `region-1` | 2 each |
| 2 | k2c, k2d: as k1, k2a without `region-1` (K2c, K2d) | 0/4 | 4/4 on b1,b2,c1,c2; `<cluster-top-hypernode>` (D1) | 2 each |
| 3 | fit-one, fit-one-zone: 2 pods with the term; zone b is the fuller free zone | 2/2 on b1,b2; `zone-b` | same nodes, same record | 3 each |
| 3 | preferred: preferred term only, 2 pods, hard tier 2 | 2/2 in zone b or c, never a | same | 3 |
| 3 | no-term: no term, 2 pods, hard tier 2 | 2/2 on a1,a2; `zone-a` | same | 3 |
| 3 | preferred-span, no-term-span, no-term-no-region: 4 pods, no required term | 4/4 | 4/4 | 2–3 |
| 3 | k3: as k1, job hard tier 2 (K3); five: 5 pods | 0/4, 0/5 | 0/4, 0/5; text changes | 2 each |
| 3 | no-tier: term at tier 3 while no node has a tier-3 HyperNode above it | 0/2 | 0/2 (fails closed) | 1 |
| — | record: 2 pods, PodGroup `minResources` larger than a zone | 0/2 | 2/2 in one zone, recorded as that zone (`zone-b` or `zone-c`) | 3 |
| 4 | empty: anchors in all four zones | 0/4 | 0/4; text changes | 2 shapes |
| 5 | mutual small: two jobs of 2 pods with the term to each other; X first, Y first, together (K6) | both 2/2, different zones | same | 3 |
| 5 | mutual span, plain: two jobs of 4 pods (zone d free) | both 0/4 | both 4/4, two zones each, no zone shared | 7 |
| 6 | recover (K10), job k2a | job not placed, steps not run | see below | 1 |
| — | nominated k18: 4 gated pods nominated to a2, gate removed (K18) | 0/4 | 4/4 on b1,b2,c1,c2, none on a2 | 2 |
| — | nominated k19: pods nominated to c2, b1, c1, b2 (K19) | 0/4 | 4/4, every pod on its nominated node | 3 |
| — | irregular: node c1 is also a member of a second rack | 0/4; 0/4 after the rack is removed | 0/4 and an error in the log; 4/4 within 5 s of removing the rack | 1 |
| — | cache (feature gate `UnschedulableJobCache`, max skip 1m): the avoided PodGroup is deleted | 2-pod job runs after 1–2 s; 5-pod job never | 2-pod job after 1–2 s; 5-pod job after 1–3 s | 1 |

**Messages (scenario 1, 3, 4).** PodGroup condition `Unschedulable`, reason `NotEnoughResources`:

- k1, before: `2/4 tasks in gang unschedulable: … HyperNode: 9/14 hyperNodes available: tier-4 0/1 (1 podGroupAntiAffinity); region 0/1 (1 podGroupAntiAffinity); zone 3/4 (1 podGroupAntiAffinity); rack 6/8 (2 podGroupAntiAffinity); subJob default/job/decode-3: 0/14 hyperNodes available …`. This is the reported `2/4 tasks in gang unschedulable`.
- five, after: `1/5 tasks in gang unschedulable: … HyperNode: 11/14 hyperNodes available: tier-4 1/1 (1 partly excluded by podGroupAntiAffinity); region 1/1 (1 partly excluded by podGroupAntiAffinity); zone 3/4 (1 excluded by podGroupAntiAffinity); rack 6/8 (2 excluded by podGroupAntiAffinity); Node: job-3: 0/6 nodes are unavailable: 6 Insufficient vc015.volcano.sh/slot.`
- empty, before: `… 0/14 hyperNodes available: tier-4 0/1 (1 podGroupAntiAffinity); region 0/1 (1 podGroupAntiAffinity); zone 0/4 (4 podGroupAntiAffinity); rack 0/8 (8 podGroupAntiAffinity)`; after: the same counts with `excluded by podGroupAntiAffinity`.
- k1, after, scheduler log: `"Leave out hyperNodes in which the job can use no node" … excluded={"rack-a1":…,"rack-a2":…,"zone-a":"podGroupAntiAffinity"}` and `"HyperNode screening for job" … "11/14 hyperNodes available: tier-4 1/1 (1 partly excluded by podGroupAntiAffinity); region 1/1 (1 partly excluded …); zone 3/4 (1 excluded …); rack 6/8 (2 excluded …)"`.

- irregular, after, scheduler log, once per session (15 lines in about 15 s): `"The usable region of required podGroup anti-affinity is not applied: the HyperNodes are not a regular tree" argument="antiaffinity.usable-region.enable" reason="a node is a member of HyperNodes that are not ancestors of one another"`.

Files: `results-p7/<label>/hb-<id>-reported.txt`, `hb-<id>-scheduler.log`, `empty-*-reported.txt`, `irregular-scheduler.log`.

**Scenario 6, recover (on and on-all; `recover.txt`).** No pod in zone a at any step; annotation `region-1` throughout.

| Step | Observed |
| --- | --- |
| Placed | 4/4 on b1,b2,c1,c2 |
| Pod deleted and created again | 4/4 on the same four nodes |
| Fifth pod added while only zone a has room | 4/5; the pod is Pending: `… zone 3/4 (1 excluded by podGroupAntiAffinity) …; Node: 0/6 nodes are unavailable: 6 Insufficient vc015.volcano.sh/slot.` |
| Zone d freed | 5/5, the pod runs in zone d within 2 s |
| Scheduler restarted | same pods (UIDs unchanged), same nodes, same annotation |
| Pod deleted and created again after the restart | 5/5 in zones b, c, d |
| Sixth pod added | 6/6 in zones b, c, d |
| Seventh pod added while only zone a has room | 6/7 |

**Scenario 6, grow** (second cluster session, base, off, on, on-all; `grow.txt`):

- g1: a 2-pod job with the term is placed in zone b; two more pods are added. Every configuration, the unmodified scheduler included, runs them in zone c: 4/4 in b+c, record `region-1` (D5).
- g2: job k2d without `region-1`, placed across b and c with the argument (`<cluster-top-hypernode>`). A pod recreated, the scheduler restarted, another pod recreated, zone d freed and a fifth pod added: all run again, in zones b, c, d. Before: the job is not placed.

**Scenario 7, toggle (`toggle/toggle.txt`).** One scheduler pod, UID `2d40f692-…`, restarts 0, from step 1 to step 6.

| Step | Observed |
| --- | --- |
| 1 argument off (after a restart) | 0/4 |
| 2 argument on, ConfigMap only | loaded after 56 s; 4/4 on b1,b2,c1,c2, `region-1`, 56 s after the change |
| 3 argument off, ConfigMap only | loaded after 62 s; the 4 pods stay, none replaced |
| 4 one pod deleted and created again | 4/4, runs again after 2 s |
| 5 two pods, one in zone b and one in zone c, deleted and created again | 2/4, both Pending after 20 s |
| 6 argument on, ConfigMap only | loaded after 32 s; 4/4, 33 s after the change |
| 7 unmodified scheduler image (restart) | the 4 pods stay, none replaced |
| 8 one pod deleted and created again | 4/4 after 1 s (D4) |
| 9 two pods of two zones deleted and created again | 2/4, both Pending |

**Scenario 8, churn (`churn.txt`).** Updates are counted with `kubectl get --watch` over 20 sessions; session time is from `Start scheduling` to `End scheduling` in the scheduler log at `-v=4`.

| Pending job | Label | PodGroup updates | Pod updates | Events | Mean session |
| --- | --- | --- | --- | --- | --- |
| empty (no usable node) | base, off, on, on-all | 0 | 0 | 19 | 1.8–2.3 ms |
| k3 (must fit one zone) | base / off / on / on-all | 0 | 30 / 20 / 22 / 14 | 51 / 41 / 45 / 35 | 8.5–11.9 ms |
| five (usable region too small) | base, off | 0 | 0 | 19 | 2.1–2.2 ms |
| five | on / on-all | 0 | 56 / 52 | 85 / 81 | 60 ms (one session of 994 ms; about 11 ms without it) / 15 ms |

### P8: queue node filter (K31)

Topology racks. Queue `team` has `nodeGroupAffinity.required: [team]`. The job is 2 pods that must share a rack (hard, tier 1). "Tried" is the set of racks in the log line `Try to allocate resource for tasks in subJob`. Before is base, base-key, off and p8-off, which recorded the same.

| Scenario | Before | p8-on | p8-on-all |
| --- | --- | --- | --- |
| q-excluded: rack 4 is the fullest and has no node of the group | rack 2; tried racks 1–4 | rack 2; tried racks 1–3 | rack 2; tried rack 2 |
| q-pending: no rack of the group holds the job; rack 4 is empty | 0/2; tried racks 1–4 | 0/2; tried racks 1–3 | 0/2; tried none |
| q-partial: rack 1 is fuller as a whole, rack 2 fuller on the node of the group | rack 1 (pods on 1a) | rack 2 (pods on 2a) | rack 2 |
| q-none: no node group, queue `default` | rack 4, the fullest | rack 4 | rack 4; tried rack 4 |

3 runs each, q-pending 1. Messages of q-pending:

- before: `… rack 4/4; Node: job-<n>: 0/0 nodes are unavailable`
- p8-on: `… rack 3/4 (1 excluded by queueNodeFilter); Node: job-0: In hyperNode rack-3: 0/2 nodes are unavailable: 2 Insufficient vc015.volcano.sh/slot.`
- p8-on-all: `… rack 3/4 (1 excluded by queueNodeFilter); Node: job-1: In hyperNode rack-3: resources fit at most 1 of 2 required pods: Insufficient vc015.volcano.sh/slot.`
- q-partial, p8-on, log: `rack 4/4 (2 partly excluded by queueNodeFilter)`.

The pending q-pending job: 0 PodGroup updates and 0 pod updates in 20 sessions in every label.

### Both node filters on one job ("stack")

Topology hb, both plugins, anchor on a1, zone d full, job in queue `team` with the term.

| Scenario | base, base-key, off, p8-off, p8-on | on, on-all | p8-on-all |
| --- | --- | --- | --- |
| s-fit: 3 pods; nodes of the group are b1, b2, c1 | 0/3 | 3/3 on b1,b2,c1 | 3/3 on b1,b2,c1 |
| s-none: 1 pod; the only node of the group is a2 | 0/1 | 0/1; tried in 8–9 HyperNodes in vain, `Node: job-0: 0/0 nodes are unavailable` | 0/1; tried in none; `tier-4 0/1 (1 excluded by queueNodeFilter and podGroupAntiAffinity); …; rack 0/8 (1 excluded by podGroupAntiAffinity, 7 excluded by queueNodeFilter)` |

s-none confirms the implementer's note that without P8 a candidate in which the two filters together leave nothing is still tried.

## Deviations and observations

**D3. Pod status churn of a pending job with the argument on.**

- Reproduction: topology hb, anchor on a1, 3 slots taken on d1 and d2, a job of 5 pods × 6 slots with the term, no network topology (`manifests/hb-five.yaml`). Four nodes outside zone a have room, so the job stays Pending in every configuration.
- Off: no candidate HyperNode passes, nothing is tried, and the pods all report `Unschedulable` with a fixed text. 0 pod updates in 20 sessions.
- On: the job is tried every session in `region-1` and in `<cluster-top-hypernode>`. Four pods are placed in the trial and report `Schedulable: Pod … can possibly be assigned to <node>, once minAvailable is satisfied`; the node changes between sessions, so the pod conditions and events are rewritten. 52–56 pod updates and 81–85 events in 20 sessions.
- The PodGroup object is not updated in either case.
- `hyperNodeFitBoundEnable` does not help, consistent with its documentation: a job without network topology is not affected.
- The mechanism is not new: the unmodified scheduler does the same for k3 (20–30 pod updates). What is new is that jobs that were not tried at all are now tried.
- Not measured: the effect on a large cluster with many such jobs.

**D1. `<cluster-top-hypernode>` as the placement record.** k2c, k2d and g2 are recorded with the name of the virtual root. The unmodified scheduler records the same for `no-term-no-region` (4 pods, no term, pods in two or three zones; 2 runs). Recreating pods, restarting the scheduler and adding a pod all work for such a job (g2), so I saw no functional consequence.

**D2. Nominated nodes.**

- With the argument on, a pod nominated to a2 is placed in zones b and c; nothing in the scheduler log at `-v=4` says the nomination was not used (`nominated-k18-scheduler.log` is empty).
- `status.nominatedNodeName` is empty on every pod after binding, in K18 and K19. While the pods are Pending (before) it keeps its value. The scheduler has no code that writes an empty value to the API, so I attribute the clearing to the API server of Kubernetes v1.37; I did not verify that further.

**D4. After turning the argument off.** Steps 4, 5, 8, 9 of the toggle: one missing pod is placed again, by the P7b build with the argument off and by the unmodified build; pods missing in two zones stay Pending, with `Node: tog-<n>: In hyperNode zone-d: 0/2 nodes are unavailable: 2 Insufficient …` (the reason of the last candidate by name; it does not mention the term). Running pods are never evicted.

**D5. A job that grows (g1).** Not caused by the change, the same in base, off, on, on-all. The user guide's sentence that by default a PodGroup with a required term "is placed inside one free domain" holds for pods that are placed together; pods added later are placed in another free zone.

**Smaller observations.**

- Which pod a message names (`Node: job-0: …` or `job-1`) differs between runs. Pods created in the same second are ordered by UID (`CompareTask`; bare pod names have no task index). `compare.sh` leaves the index out when it compares messages.
- With the usable region off and the queue filter on (p8-on, s-none) one message mixes both styles: `zone 0/4 (1 podGroupAntiAffinity, 3 excluded by queueNodeFilter)`.
- With both filters, a HyperNode that the queue filter empties is attributed to `queueNodeFilter` only, also when the term would exclude it too (s-fit: `zone-a` excluded by `queueNodeFilter`).
- The cache scenario did not show a job being skipped by the unschedulable job cache in any configuration (0 skips in 10 s), so it shows that the reaction is not slower with the argument, not that the "uncacheable" mark is what makes it fast.
- K13 on 8 nodes: see the session times in the churn table. They include logging at `-v=4` and the host was loaded.

## Not run, and why

- **Real preemption** (K20, K21, and the 8 stricter nomination cases of the implementer's report): they need a HyperNode nominated by gang preemption; the configuration has no `preempt` or `reclaim` action. Gang preemption and reclaim with the usable region were not exercised at all.
- **Nominated nodes with the queue filter** (P8): not run; the nodegroup predicate rejects such a node with or without the option, so nothing would be visible.
- **Irregular topologies** other than one node in two racks (for example a parent with a lower tier than its child).
- **Namespace selectors, a required and a preferred term together, DRA, PVC** with the usable region.
- **Scale**: 8 nodes. No statement about scheduling time or status write load on a large cluster.
- **Retry cases** K4, K5, K23 and later belong to P9.
- **e2e suites**: not asked for.
- **base-key** ran hb, controls, empty, queue and stack only; p8-off and p8-on ran queue and stack; p8-on-all ran hb, controls, queue and stack.

Everything in the request's list fit 8 nodes and the API. The suggested topology (2 zones × 2 racks × 2 nodes) is used for P8; the P7b scenarios use 4 zones × 2 racks × 1 node under a region, because K1 and K2 need SubGroups limited to a tier below the tier of the term and a HyperNode above the zones.

## How to repeat

```bash
cd <workspace>
git -C volcano worktree add --detach "$PWD/.015-p7-kind-scratch/wt-p7b" <commit of P7b>
git -C volcano worktree add --detach "$PWD/.015-p7-kind-scratch/wt-p8"  <commit of P8>
issues/features/015-topology-filter-rank-verify-impl-IP/kind/p7/verify.sh \
    .015-p7-kind-scratch/wt-p7b .015-p7-kind-scratch/wt-p8
```

`verify.sh` creates the cluster, builds both images, runs every configuration, runs `compare.sh`, and deletes the cluster and the two images also when a step fails. It takes a little over 2 hours. Results of an earlier run are renamed to `results-p7-superseded-<commit>-<time>`. The worktrees are removed by hand afterwards (`git -C volcano worktree remove …`).

What it runs, in this order (`PHASE=p7`, `B=2006640ed881e632119eedb9d3fac82819402301`, `U='{"antiaffinity.usable-region.enable": true}'`):

```bash
KIND_CONFIG=kind/p7/kind-config.yaml kind/common/cluster.sh up <wt-p7b> $B
make -C <wt-p8> vc-scheduler-image TAG=dev-015-p7-p8 FORCE_REBUILD=true
kind load docker-image volcanosh/vc-scheduler:dev-015-p7-p8 --name vc-015-p7
kind/p7/run.sh base $B '{}' '{}'
SCENARIOS="hb controls empty queue stack" kind/p7/run.sh base-key $B '{"hyperNodeQueueNodeFilterEnable": true}' "$U"
kind/p7/run.sh off dev-015-p7 '{}' '{}'
SCENARIOS="<all but queue>" kind/p7/run.sh on dev-015-p7 '{}' "$U"
SCENARIOS="<all but queue>" kind/p7/run.sh on-all dev-015-p7 '{"hyperNodeRankVerifyEnable": true, "hyperNodeFitBoundEnable": true, "deterministicTieBreakEnable": true}' "$U"
kind/p7/toggle.sh toggle dev-015-p7 $B
SCENARIOS="queue stack" kind/p7/run.sh p8-off dev-015-p7-p8 '{}' '{}'
SCENARIOS="queue stack" kind/p7/run.sh p8-on dev-015-p7-p8 '{"hyperNodeQueueNodeFilterEnable": true}' '{}'
SCENARIOS="hb controls queue stack" kind/p7/run.sh p8-on-all dev-015-p7-p8 '{"hyperNodeQueueNodeFilterEnable": true, <the three>}' "$U"
kind/p7/compare.sh
kind/common/cluster.sh down
```

Files in `kind/p7/`: `verify.sh`, `run.sh` (scenarios, described in its header), `toggle.sh`, `compare.sh`, `lib.sh` (topology, capacity, job manifests, observations), `kind-config.yaml`, `scheduler-conf*.tmpl.yaml`, `queue-team.yaml`, `manifests/` (every manifest that was applied), `results-p7/` (`<label>/…`, `<label>.log`, `compare.txt`, `cluster-up.log`, `commits.txt`, `images.txt`, `verify.log`, `cleanup.txt`).

What happened in this round, so that the records can be read correctly:

- **Full run**, 21:08–23:09 UTC: `results-p7/verify.log`. It ended with exit status 1 because of one failed check, `p8-on-all: the PodGroup is not updated`. That was a mistake in `compare.sh`: it applied a check to a label that has no such records. I fixed it and ran `compare.sh` again on the recorded results.
- **`compare.sh` also changed after the run** to leave out the pod index in compared messages (see the smaller observations). Without that, base and off differed in one message by `job-0` against `job-1`.
- **Second session**, 23:13–23:19 UTC: the scenario `grow` was added after the full run and run with `ONLY_SCENARIOS=grow verify.sh …` on a new cluster of the same name, for base, off, on, on-all (`verify-grow.log`, `cluster-up-grow.log`). A full run now includes it.
- **One line of `lib.sh` changed after both sessions**: the environment record now also names the node of the scheduler pod. It has not run on a cluster; I checked the template offline with `kubectl patch --local`.

## Cleanup

- `kind get clusters` printed `No kind clusters found.` at the end of both sessions (`results-p7/cleanup.txt`). When this report was written it listed only `vc-015-p6`, which belongs to another verifier and which I did not touch. Cluster `vc-015-p7` was created three times (once for developing the scripts, twice for the records) and deleted each time.
- Images `volcanosh/vc-scheduler:dev-015-p7` and `:dev-015-p7-p8` are deleted. The images of `2006640ed…` are untouched.
- My worktrees `.015-p7-kind-scratch/wt-p7b` and `wt-p8` are removed, and the scratch directory with the kubeconfig and temporary files is deleted. My commands wrote nothing to `/tmp`, and `~/.kube/config` is untouched. `kubectl` and `helm` wrote their usual discovery cache under `~/.kube/cache`, as in the earlier phases; I left it, because it is shared and holds no credentials.
- No production code was changed, nothing was pushed, no GitHub issue, PR or comment was created.

---

<!-- 以下一节由协调者追加（不是子代理写的）：子代理在最终提交上的重跑被 2026-11-30 的主机重启打断，协调者用它的 verify.sh 重跑。 -->

## Final run (P7b 9eeffa322, P8 1a520955f), run by the coordinator

- Command: `kind/p7/verify.sh /tmp/vc015-kind-p7b /tmp/vc015-kind-p8 /tmp/vc015-kind-p8old` (detached, clean worktrees at `9eeffa322`, `1a520955f` and, for the wake-up comparison only, `55dd8f42c` = P8 before the review fixes), 2026-11-30 03:52–06:09 UTC, one 9-node cluster, no other Kind node on the host.
- Exit status 0. `kind/p7/results-p7/compare.txt`: 250 checks `ok`, none failed, last line `every check is ok`. It is the first complete end-to-end run of the final `compare.sh`.
- Binaries in the pods equal those of the local images: base `4db23e3c…`, P7b `9ffc3996…`, P8 `eb59c57a…`, P8 before the fixes `ddf10cc3…`.
- The four checks added after the first run: nominated-node log lines (4 lines, one per pod, reason `podGroupAntiAffinity`; none when the nominated nodes are usable); the irregular-topology error is logged once over 10+ sessions and once more when the tree becomes irregular again; the queue-filter wake-up from the unschedulable job cache takes 3 s with the final P8 and 81 s with the build before the review fixes; jobs with SubGroups under `on-all` (which includes `subGroupJobRankVerifyEnable`) are placed 4/4 across zones b and c.
- Everything else as in the first run; the deviations D1 (cluster-top name in the annotation), D3 (pod status updates of a pending job: 56–64 in 20 sessions with the usable region, 0 without) and D4 (rollback behaviour) are unchanged and accepted (PROPOSAL_COMMIT.md §6.7, §8).
- Cleanup: cluster and images deleted by the script (`results-p7/cleanup.txt`); worktrees and scratch directory removed by the coordinator.
