<!-- 子代理 p6-regression-kind 的报告（Kind 验证部分），逐字保存。 -->

# P6 Kind verification — `review/015-p6` (`0edb15aad`) against the unmodified scheduler (`2006640ed`)

One command runs everything: `kind/p6/verify.sh <worktree>`. It creates the cluster, builds the image, runs every configuration, compares them and deletes the cluster and the image, also when a step fails. The results below are from one invocation, 2026-11-29 22:00:33Z to 23:07:59Z, on a clean detached worktree of `0edb15aad`. One thing was done after it: `compare.txt` was written again (see "Deviations", D4).

## Result per scenario

| # of the brief | Scenario | Result |
|---|---|---|
| 1 | `zones`: two feasible zones, differently full | **pass**. zone-1 in every configuration; `on` tries 1 zone, the others 2; annotation `zone-1` |
| 2 | `differs`: the choice differs | **pass**. zone-2 without the switch, zone-1 with it |
| 3 | `bestfails`: the best-ranked zone fails | **pass**. `on` tries zone-1, releases it, keeps zone-2; same placement as `off` |
| 4 | `nofit`: no zone fits | **pass**. Same report byte for byte in all seven configurations; the PodGroup is not written in 22 s |
| 5 | `pvc`: `WaitForFirstConsumer` claim | **pass**. `on` binds in 4 of 4 runs; without any argument 0 of 4; `rank` 2 of 4 (only when the chosen zone is the last by name) |
| 6 | `elastic`: `minSubGroups` | **as documented, needs sign-off** (S1): 8 of 8 pods run without the switch, 4 of 8 with it |
| 7 | `plain`: a job without SubGroups, hard and soft | **pass**. `rank` and `on` identical |
| 8 | toggle by ConfigMap; the warning of `alone` | **pass**. Same pod, 0 restarts; 1 warning per entry into the state |
| — | `waits` (added: R1 of the regression review) | **fail**. Bound in 1–3 s without the switch; 0 of 2 pods run with it for as long as a pod is terminating |
| — | `ghost` (added: not about P6) | the unmodified scheduler and P6 behave alike |

`compare.sh`: 66 comparisons the same, 57 expectations met, 1 not met (`waits`). `verify.sh` therefore ends with status 1 on this commit.

## 1. Environment

- Cluster `vc-015-p6`, Kind v0.33.0, node image `kindest/node:v1.37.0`: Kubernetes v1.37.0, amd64, one control-plane node and eight workers (`vc-015-p6-worker`, `…-worker2` … `…-worker8`). `kind/p6/kind-config.yaml`.
- Kubeconfig of its own under `.015-p6-kind-scratch/kube/` at the root of the workspace (`kind/common/env.sh` with `PHASE=p6` and `VC015_KUBECONFIG_DIR`); `~/.kube/config` and `/tmp` were not written. The cluster `vc-015-p7` of the other agent was not touched.
- Volcano from the chart of the worktree. Controller manager and webhook: `2006640ed881e632119eedb9d3fac82819402301` (unmodified). Scheduler: the image of the configuration; flags of the chart (`--schedule-period=1s`, `-v=4`, no leader election).
- Scheduler configuration (`scheduler-conf.tmpl.yaml`): actions `enqueue, allocate, backfill`; tiers `priority`, `gang`; `predicates`, `network-topology-aware` with binpack weight 10 on `vc015.volcano.sh/slot`. No plugin scores nodes. The unschedulable job cache gate is off (the default).
- Capacity is the extended resource `vc015.volcano.sh/slot`, as in P3 and P4. The pods request nothing else.
- Two topologies, both with `region-1` (tier 3) over `zone-1`, `zone-2` (tier 2). A node's alias is zone, rack, position.
  - **even**: 2 zones × 2 racks × 2 nodes, 4 slots per node. Racks `rack-1a rack-1b rack-2a rack-2b`.
  - **uneven**: zone-1 has `rack-1a`, `rack-1b` with two nodes of 8 slots; zone-2 has `rack-2a` … `rack-2d` with one node of 16 slots. Every rack has 16 slots; zone-2 has twice the slots of zone-1. This is the shape of `TestAllocateForJobSubGroupScores`.
- Jobs are a PodGroup and its pods, created directly (`lib.sh`, `group`); the manifests of the run are in `kind/p6/manifests/`. A SubGroup is 2 pods × 2 slots that must share a rack; the job is hard at the zone and has `minResources` equal to what its needed pods request, unless said otherwise.

## 2. Configurations

| Configuration | Scheduler image | Built from | sha256 of `/vc-scheduler` in the pod | Arguments of the allocate action |
|---|---|---|---|---|
| base | `volcanosh/vc-scheduler:2006640ed881e632119eedb9d3fac82819402301` | unmodified | `4db23e3cdc01c0bcb715439ffe071759e09f78a90c5f931558a948996863a19f` | `{}` |
| base-key | the same | unmodified | the same | `{"hyperNodeRankVerifyEnable": true, "subGroupJobRankVerifyEnable": true}` |
| off | `volcanosh/vc-scheduler:dev-015-p6` | `0edb15aad` | `f061f8dd48113515322eed699b16a4442095c0b3f4073a4af994e74d73c65df7` | `{}` |
| alone | the same | `0edb15aad` | the same | `{"subGroupJobRankVerifyEnable": true}` |
| rank | the same | `0edb15aad` | the same | `{"hyperNodeRankVerifyEnable": true}` |
| on | the same | `0edb15aad` | the same | `{"hyperNodeRankVerifyEnable": true, "subGroupJobRankVerifyEnable": true}` |
| on-all | the same | `0edb15aad` | the same | the two, plus `"hyperNodeFitBoundEnable": true, "deterministicTieBreakEnable": true` |
| toggle | the same | `0edb15aad` | the same | changed through the ConfigMap only |

For every configuration `run.sh` restarts the scheduler with the image and the ConfigMap, and records in `<label>/environment.txt` the pod's image and imageID, the sha256 of `/vc-scheduler` inside the pod and inside the local image, and the configuration file as mounted. `compare.sh` checks that the two sha256 agree for every configuration, that base-key runs the binary of base, that the five P6 configurations run the binary of off, and that this is not the binary of base. All met. The imageID reported by the node is the digest of the import, so it is the binary that is compared. Local image IDs: `dev-015-p6` `sha256:239e9868…81e27`, base `sha256:c3b33f14…2833` (`cluster-up.log`).

What the scheduler logged about its options (`<label>/options.txt`): nothing in base, base-key, off and alone; `hyperNodeRankVerify=true … subGroupJobRankVerify=false` in rank; `… subGroupJobRankVerify=true` in on; all four `true` in on-all.

## 3. Scenarios

Every job is created twice per configuration (`REPEATS=2`). `run.sh` has the full description.

| Scenario | Topology, occupants | Job | What is recorded |
|---|---|---|---|
| `zones` | even; 4 slots taken on 1a1, 2 on 2a1 | 3 SubGroups. Hard at the zone (`zhard`), at the region (`zregion`), soft (`zsoft`), no topology of the job (`znone`). It fits no rack and both zones; zone-1 is fuller | zone, racks, annotation, phase; candidates ranked, tried and chosen in the first session that searched for the job |
| `bestfails` | as `zones`, node 1a2 tainted: zone-1 has 12 free slots, as many as the job asks for, but room for two SubGroups only | 3 SubGroups | the same |
| `nofit` | as `bestfails`, node 2a2 tainted too | 3 SubGroups | conditions of the PodGroup and `PodScheduled` of the six pods, six samples; writes of the PodGroup and of the pods in 22 s; events; trials per session |
| `pvc` | as `zones` (`pvcfirst`: the job goes to zone-1); occupants swapped (`pvclast`: to zone-2) | 3 SubGroups; the first pod mounts a `standard` (local-path, `WaitForFirstConsumer`) claim | pods running after at most 45 s, claim phase, node of the volume |
| `plain` | as `zones` | 2 pods without SubGroups, hard at the rack (`plainrack`), soft (`plainsoft`) | as `zones` |
| `waits` | even; 2 slots taken on 1a1 and on 1b1; a pod that ignores SIGTERM holds all of 1a2 and is terminating; zone-2 full | 2 SubGroups of 1 pod × 2 slots. rack-1b holds both now; rack-1a holds one now and the other once the terminating pod is gone | pods running after 20 s, what they report; then the terminating pod is removed |
| `differs` | uneven; 10 of 16 slots taken in both racks of zone-1; 12, 12, 9, 9 of 16 in the racks of zone-2 | 2 SubGroups | as `zones` |
| `elastic` | as `differs` | 4 SubGroups, of which the job needs 2 | pods running 12 s after the needed ones run |
| `ghost` (base, off) | uneven → `rack-2c`, `rack-2d` deleted while zone-2 lists them → even | the job of `zones` | candidates tried; what the scheduler logs about the deleted racks |
| toggle | even, as `zones` | `trun` runs with one SubGroup and has one left over; `tpend` is pending; `tprobe` (1 SubGroup of 2 pods × 1 slot, four candidate racks) is created in every state | pod UID and restarts; reports of `trun` and `tpend`; candidates tried for `tprobe`; warnings |

## 4. Results

base, base-key, off and alone recorded the same in every scenario they ran (`compare.txt`: where the jobs ran, the candidates tried and chosen, the `nofit` report, the claim), and so did on and on-all. The table merges them. The table per configuration is `results-p6/tables.md` (`uv run --no-project python kind/p6/tables.py`).

| Scenario | base = base-key = off = alone | rank | on = on-all |
|---|---|---|---|
| `zones`, 4 jobs × 2 runs | 6/6 in zone-1; zone-1 and zone-2 tried; annotation `zone-1` | the same | 6/6 in zone-1; ranked `zone-1=150, zone-2=112.5`; **only zone-1 tried**; annotation `zone-1` |
| `differs` | 4/4 in **zone-2** (racks 2a, 2b); both zones tried | the same | 4/4 in **zone-1** (racks 1a, 1b); ranked `zone-1=150, zone-2=143.75`; only zone-1 tried |
| `bestfails` | 6/6 in zone-2; both zones tried | the same | 6/6 in zone-2; zone-1 tried first and released, zone-2 kept |
| `nofit` | 6 Pending; report sha256 `5d03e05b3f2e…`; PodGroup written 0 times in 22 s; 2 trials of the job per session | the same, same sha256 | the same, same sha256; the rank is logged every session |
| `pvcfirst` | **5/6 run, claim Pending** after 45 s (2 of 2 runs) | 5/6, claim Pending (2 of 2) | **6/6 run in 4–9 s, claim Bound**, volume on the node of the pod (2 of 2) |
| `pvclast` | 5/6, claim Pending (2 of 2) | 6/6 in 5–6 s, claim Bound (2 of 2) | 6/6 in 4–5 s, claim Bound (2 of 2) |
| `elastic` | **8/8** run in zone-2 (racks 2a–2d) | the same | **4/8** run in zone-1; 4 pods Pending |
| `plainrack`, `plainsoft` | 2/2 in rack-1a; 4 racks tried | 2/2 in rack-1a; 1 rack tried | as rank |
| `waits` | **2/2 run** in rack-1b after 1–3 s | the same | **0/2 run** after 20 s; the job waits in rack-1a. 1–2 s after the terminating pod is removed: 2/2 |
| warnings | 0 (base, base-key, off); **1** in 554 sessions (alone) | 0 | 0 |

base-key ran `zones`, `nofit`, `differs` and `elastic`.

**1. `zones`.** The first session that searched for `zhard`, `off` and `on` (`<label>/zones-scheduler.log`):

```
off                               on
try job in zone-1                 rank job: zone-1=150, zone-2=112.5
  worker-0 -> rack-1a             try job in zone-1
  worker-1 -> rack-1b               rank worker-0 in zone-1: rack-1a=100, rack-1b=50
  worker-2 -> rack-1b               worker-0 -> rack-1a
try job in zone-2                   worker-1 -> rack-1b
  worker-0 -> rack-2a               worker-2 -> rack-1b
  worker-1 -> rack-2b             job -> zone-1
  worker-2 -> rack-2b
job -> zone-1
```

150 is 3 SubGroups × (4 + 4)/16 × 100, 112.5 is 3 × (2 + 4)/16 × 100: every SubGroup is asked about the zone on its own. The job with soft topology and the job without topology of its own are searched and ranked the same way as the hard ones.

**2. `differs`.** Without the switch the SubGroups fill `rack-2a` and `rack-2b` to 16/16 (score 100 each) against 14/16 in zone-1 (87.5 each), so zone-2 wins. With it, zone-1 is 24/32 with one SubGroup and zone-2 46/64. This is the pair of zones of the unit test and of the guide's example.

**3. `bestfails`.** `on`: `rank job: zone-1=150, zone-2=112.5`, `try job in zone-1` (two SubGroups go to rack-1b, the third fits no rack), `try job in zone-2`, `job -> zone-2`. Same racks as `off`.

**4. `nofit`.** `nofit-reported.txt` (the conditions of the PodGroup and the reason and message of every pod, node names replaced by their rack) is the same file in all seven configurations; `compare.sh` compares base with base-key, off, and off with alone, rank and on byte for byte, and on with on-all. The node name is replaced because the node named in `can possibly be assigned to <node>` is the one a released trial happened to use and changes between sessions, in every configuration. That is also why the six pods are patched 36–58 times in 22 s everywhere (base 50, off 36, rank 40, on 40, on-all 44) while the PodGroup is not written at all; the events repeat likewise (the `Unschedulable` event of the PodGroup has count 25 when recorded, in base and in on). None of this differs between the builds.

**5. `pvc`.** Without the switch the pod with the claim is *bound to its node* and then stays `ContainerCreating`: events `Scheduled: Successfully assigned default/pvcfirst-0-0 to <1a2>` and `FailedMount … PVC is not bound`; the claim stays at `WaitForFirstConsumer`. With the switch: `Provisioning`, `ProvisioningSucceeded`, `Scheduled`, `Started`. See D2 for why base fails in both orders and `rank` in one.

**6. `elastic`.** `on`, first session: `rank job: zone-1=300, zone-2=287.5`, `job -> zone-1` with the two needed SubGroups; the second visit, in the same session, ranks the racks for the two SubGroups left (`rack-1b=0, rack-1a=0`: a SubGroup would overfill either), tries both and then the zone, and places nothing. The four pods report `Unschedulable` with the HyperNode summary of the job, and stay so: the job is hard at the zone, and zone-1 has 2 free slots per rack. Without the switch the four SubGroups are in `rack-2a` … `rack-2d` within the first session.

**7. `plain`.** A job without SubGroups is ranked by `hyperNodeRankVerifyEnable` (1 rack tried instead of 4) and unaffected by the new switch. The soft job goes through the same search as the hard one, in every build.

**`waits`.** `on`, every session while the pod on 1a2 is terminating:

```
rank job: rack-1a=200, rack-1b=100
try job in rack-1a
  rank worker-0 in rack-1a: rack-1a=100      worker-0 -> rack-1a
  rank worker-1 in rack-1a: rack-1a=0        worker-1 -> rack-1a
job -> rack-1a
```

PodGroup: `1/2 tasks in gang unschedulable: pod group is not ready, 1 Allocated, 1 Pipelined, 2 minAvailable`. Pods: `waits-0-0` `Schedulable`, `can possibly be assigned to <1a1>, once minAvailable is satisfied`; `waits-1-0` `Unschedulable`, `can possibly be assigned to <1a2>, once resource is released and minAvailable is satisfied`. `off` and `rank` try rack-1a and rack-1b and choose rack-1b, where both pods run after 1–3 s. The terminating pod has a grace period of an hour and ignores the signal, so the job would wait that long; it runs 1–2 s after the pod is force-deleted.

## 5. Toggle by ConfigMap

`results-p6/toggle/toggle.txt`. One scheduler pod throughout: `volcano-scheduler-758d669b4-74mkk`, same UID, 0 restarts, before and after. 482 sessions.

| State | Arguments | Logged after | `tprobe`: racks tried | Warnings since the change |
|---|---|---|---|---|
| on (restart) | both | — | 1 (`rack-2b=100, rack-1a=75, rack-2a=50, rack-1b=25`) | — |
| rank | `hyperNodeRankVerifyEnable` | 30 s | 4 | 0 in 44 sessions |
| on | both | 64 s | 1 | 0 in 78 |
| alone | `subGroupJobRankVerifyEnable` | 65 s | 4 | **1** in 78 |
| on | both | 60 s | 1 | 0 in 73 |
| alone | `subGroupJobRankVerifyEnable` | 75 s | 4 | **1** in 87 |
| on | both | 71 s | 1 | 0 in 84 |

- Every change is followed by one `Search options of the allocate action changed … subGroupJobRankVerify=<value>` record. In the `alone` state the record shows `hyperNodeRankVerify=false … subGroupJobRankVerify=false`: the switch counts as off.
- Two warnings in the life of the pod, at 23:03:35 and 23:06:17, one per entry into `alone`.
- `trun` (2 of 4 pods running in rack-2b, annotation `rack-2b`, 0 container restarts) and `tpend` (pending) report the same in all seven states: one SHA-256 (`9dcf3fdfe10c1a41`) over conditions, reasons and messages.

## 6. Deviations from expectations

**D1 — `waits`: a job that is bound without the switch waits with it (R1 of the regression review).** Expected by the brief: a job placed with the switch off is placed with it on. Observed: 2 of 2 pods run in rack-1b after 1–3 s in base, off, alone and rank; 0 of 2 run in on and on-all, in 2 of 2 runs each, until the terminating pod is removed.

- Cause: the rank asks each SubGroup about the rack on its own (`rack-1a`: (6 + 2)/8 twice = 200). Trying all scores the second SubGroup after the first one is allocated, and network-topology-aware gives 0 to a HyperNode the SubGroup would bring above its capacity, the terminating pod included (100 + 0 against 50 + 75 for rack-1b).
- Minimal reproduction on Kind: the scenario `waits` (`SCENARIOS=waits PHASE=p6 kind/p6/run.sh <label> <tag> '<arguments>'` on a cluster left by `KEEP_CLUSTER=1`). On the unit fixtures: `TestP6ReproWaitsWhereItWasBound` in `evidence/p6/regression-review/probe/zz_p6_targeted_test.go`, and a prototype of a fix with its effect, in `subagents/p6-regression-review.md` §4.
- `compare.sh` expects `2/2` for rank and on and reports the mismatch; it will pass once this is fixed, and has to be changed if the behaviour is accepted.

**D2 — `pvc`: without any argument the claim does not bind in either order.** I expected the claim to bind when the chosen zone is the last one tried, as the guide says for a ResourceClaim. That holds for `rank` (`pvclast` binds, `pvcfirst` does not) but not for base, off and alone, where neither binds.

- Cause, from the trial order in the logs: the candidates of a tier are tried in the order of their names and the pod is bound with the volume state the last trial left. Without `hyperNodeRankVerifyEnable` the SubGroup of the pod is itself tried in every rack of the zone and replayed; in both jobs it goes to the first rack by name (`rack-1a`, `rack-2a`), so the last trial was in another rack. With `hyperNodeRankVerifyEnable` the SubGroup keeps its trial and only the job is replayed.
- Not caused by P6 and already known for jobs without SubGroups (PROPOSAL_COMMIT §7.9). With the switch the claim binds in 8 of 8 runs.
- The pod is not merely unschedulable: it is bound to a node while its claim has no selected node, and stays `ContainerCreating`.

**D3 — `ghost`: a deleted HyperNode stays a candidate (not P6; the unmodified scheduler does the same).** Found while developing the scripts: after the topology changed from uneven to even, every job was tried in `rack-2c` and `rack-2d`, which no longer existed.

- Reproduction (`run.sh`, scenario `ghost`): with zone-2 listing `rack-2a` … `rack-2d`, `kubectl delete hypernode rack-2c rack-2d`, then apply zone-2 with `rack-2a`, `rack-2b` only. No scheduler restart.
- Observed, identical for base (`2006640ed`) and off: `kubectl get hypernode` lists seven HyperNodes, without the two; the scheduler logs `HyperNode is being deleted name="rack-2c"`, then `HyperNode not exists in cache, maybe not created or not be watched, will set parent first name="rack-2c"`, and from then on `Try to allocate resource for job in hyperNode … hyperNode="rack-2c"` and `There is no node in hyperNode … hyperNode="rack-2c"` for the job; the job's candidates are `rack-2c, rack-2d, zone-1, zone-2` (4 trials instead of 2) although its `minResources` exceed any rack. The job is still placed in zone-1.
- It lasts until the scheduler restarts. Whether deleting a HyperNode *after* its parent was updated leaves the same entry was not tested: the scripts apply the new topology first, delete afterwards, and restart the scheduler for every configuration.
- Effect on this verification: none on the recorded scenarios (the scheduler starts with the even topology in place, and the change to the uneven one only adds and updates HyperNodes). With the ranked search such an entry would be scored like any candidate.

**D4 — `compare.sh` stopped during the run.** A display function read `$3` where it is called with two arguments, so `compare.sh` ended at the section `## pvc` with `unbound variable` and `verify.sh` ended with status 1 before any check was printed. I corrected the function (and the listing of a scenario, which misaligned jobs whose rank had ties) and ran `PHASE=p6 kind/p6/compare.sh` again; it only reads the recorded files. What was written during the run is kept as `results-p6/compare-as-written-during-the-run.txt`; `results-p6/NOTE.txt` says the same. `verify.sh` calls the script in the same way (no arguments, output to `results-p6/compare.txt`), but the corrected script was not run through `verify.sh` end to end.

**D5 — an earlier invocation was stopped.** I started `verify.sh` at 21:27Z with the scripts before `waits` and `ghost` existed, and stopped it during `alone` to run the complete set instead. Its cleanup ran. What it recorded (base, base-key, off complete) is kept as `results-p6-superseded-0edb15aad-partial-20261129T2127Z/` and agrees with the final run.

Expected and observed alike, worth knowing: the soft job without SubGroups is searched HyperNode by HyperNode like a hard one; the pods of a pending job are patched about twice a second per job because the node named in their message changes.

## 7. Scenarios not run

- **The next job in the queue (S2) and a job that already runs in part (S3)** of the regression review: unit fixtures only. S2 needs two jobs in one session, which depends on timing.
- **Nomination with real preemption, DRA.** No preempt action in the configuration, no DRA driver in the cluster. Unit tests only.
- **The unschedulable job cache** (alpha gate, off by default), including caveat 2 of the implementer: unit fixtures with the real `JobCache` only.
- **Metrics.** Not scraped.
- **A tier that cannot be ranked** (a scoring plugin that fails or returns negative infinity): needs a custom plugin in the image; unit fixtures only.
- **Scale.** Eight workers; cost is measured by the benchmark, not here.
- **e2e suites.** Not asked for.

## 8. Commands

```
# everything (about 68 minutes); this run: a clean detached worktree of 0edb15aad
kind/p6/verify.sh <worktree>

# what verify.sh runs, for a cluster kept with KEEP_CLUSTER=1
export PHASE=p6 VC015_KUBECONFIG_DIR=<scratch>/kube TMPDIR=<scratch>/tmp KIND_CONFIG=kind/p6/kind-config.yaml
kind/common/cluster.sh up <worktree> 2006640ed881e632119eedb9d3fac82819402301
kind/p6/run.sh <label> <image tag> '<allocate arguments>'           # SCENARIOS="zones waits" selects, REPEATS=2
kind/p6/toggle.sh toggle dev-015-p6
kind/p6/compare.sh                                                  # reads results-p6/, writes to stdout
uv run --no-project python kind/p6/tables.py                        # the tables of this report
kind/common/cluster.sh down
```

`verify.sh` takes `BASE_TAG` (the unmodified images), `VC015_SCRATCH` (kubeconfig and temporary files) and `KEEP_CLUSTER=1`. It moves the results of an earlier run to `results-p6-superseded-<commit>-<time>` and exits with 0 only when every configuration ran and every check of `compare.sh` passed.

Files: `kind/p6/{verify,run,toggle,compare,lib}.sh`, `tables.py`, `kind-config.yaml`, `scheduler-conf.tmpl.yaml`, `manifests/`; `results-p6/<label>/` per configuration, `results-p6/{compare.txt,tables.md,cluster-up.log,commits.txt,cleanup.txt,NOTE.txt}`, the console output of `verify.sh` (`verify-console.log`) and the log of each configuration.

Two things in the scripts differ from P3 and P4 and matter for a rerun: the log of the scheduler is followed into a file from the start of the pod, because at `-v=4` the kubelet rotates it within minutes and `kubectl logs --since-time` then misses lines; and a job's pods are created before its PodGroup, so that the scheduler never sees a job with part of its pods.

## 9. Cleanup

- Cluster `vc-015-p6`: created and deleted for development, for the stopped invocation and for the final one. `kind get clusters` shows `vc-015-p7` only (`results-p6/cleanup.txt`).
- Image `volcanosh/vc-scheduler:dev-015-p6`: deleted by `verify.sh` (`Untagged`, `Deleted: sha256:239e9868…`). The images of `2006640ed…` were neither rebuilt nor deleted. No dangling image is left.
- Kubeconfig and temporary files of the run (`.015-p6-kind-scratch/`): removed by `verify.sh`.
- My worktrees and scratch directory (`.015-p6-regress-scratch/`, including the development kubeconfig): removed at the end of the task; `git worktree list` shows none of mine.
- Nothing pushed; no issue, PR or comment.

---

<!-- 以下一节由协调者追加（不是子代理写的）：子代理的重跑被 2026-11-30 的主机重启打断，协调者用它的 verify.sh 在最终提交上重跑。 -->

## Final run (c9478ca04), run by the coordinator

- Command: `kind/p6/verify.sh /tmp/vc015-kind-p6` (detached worktree at `c9478ca04`, clean), 2026-11-30 02:34–03:50 UTC, under the host limits of the workspace `AGENTS.md` (one 9-node cluster, no other Kind node on the host).
- Exit status 0; `kind/p6/results-p6/compare.txt` ends with `RESULT: everything is as expected`. This is also the first end-to-end run of the fixed `compare.sh`.
- Binaries: base `4db23e3cdc01c0bc…`, P6 `66f455f88e2da0a7…`; for every configuration the binary in the pod equals the one in the local image (first lines of `compare.txt`).
- `waits` (the regression of the first run): with `on` and `on-all` both pods run at once in the rack that binds them, as in every other configuration (tried `rack-1a`, which only waits, then `rack-1b`; ranked `rack-1a=200, rack-1b=100`).
- `waits-all` (new): `on` and `on-all` wait in the best-ranked zone (`zone-2=162.5, zone-1=150`; tried `zone-2, zone-1, zone-2`), in each of 25 sessions; 1–2 s after the terminating pods are removed all pods run in zone-2. The other configurations wait in zone-1 and end in zone-2 as well.
- Everything else as in the first run: `zones` (one zone tried instead of two), `differs` (zone-2 → zone-1), `bestfails` (falls back, same placement), `nofit` (identical report, PodGroup not written), `pvc` (binds with `on` in both orders), `elastic` (8/8 → 4/8, sign-off item S1), `plain`, `toggle` (same pod, 0 restarts, one warning per entry into the ignored state).
- Cleanup: cluster and image deleted by the script (`results-p6/cleanup.txt`); worktree removed.
- The partial results of the two interrupted runs are kept as `results-p6-superseded-c9478ca04-partial-*`.
