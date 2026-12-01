# Kind verification of P5 (the decision record of the search for a HyperNode) — task 015

Role: Kind verifier of phase P5. I did not write the code under test and did not change it. Everything I wrote is in
`issues/features/015-topology-filter-rank-verify-impl-IP/kind/p5/` (T = that task folder) and this report.

Verified commit: **P5 `a3f12ac8e`** (`feat/015-topology-filter-rank-verify-impl-p5-decision-record`, five commits on
`e39182339`: `7f3143871`, `ef59ccab1`, `13876c40b`, `37972af8d`, `a3f12ac8e`), against the commit it starts from,
**`e39182339`** (the tip of P9b, "before"), and against the unmodified scheduler
`2006640ed881e632119eedb9d3fac82819402301` ("base"). Allocate argument under test:
`hyperNodeDecisionRecordEnable` ("the argument"), which takes effect together with `hyperNodeRankVerifyEnable`.

## Result

`kind/p5/results-p5/compare.txt` ends with

```
RESULT: everything is as expected
```

**834 checks ok, 0 deviations**, `verify.sh` exit status 0, every one of the 18 configurations ran, from **one
complete run** (2026-11-30 22:19:06 – 2026-12-01 00:05:46 UTC, 106 min 40 s) made after the last script change
(`results-p5/scripts-during-the-run.sha256` still matches the scripts; no rule of `compare.sh` was changed after the
run, so there is no `compare-as-run.txt`). The run deleted its cluster, its two images, their build-cache records
and its kubeconfig (`results-p5/cleanup.txt`).

What the run shows, in one paragraph: without the argument — the unmodified scheduler, the unmodified scheduler
given the key, the scheduler before P5, P5 without the argument, and P5 with the argument alone — nothing of the
record is reported, logged or exported, and P5 records what the scheduler before P5 records. With the argument and
`hyperNodeRankVerifyEnable`, every job for which no HyperNode is found reports the expected part `Search:` in the
`Unschedulable` condition and event of its PodGroup, tiers widest first; the message without that part is the message
of the scheduler before P5 byte for byte; no pod condition and no pod event holds the part; jobs that are placed go to
the same nodes and log one line each. The two documented costs in write traffic are there and are measured (K4, K15).
The two review fixes hold on the cluster: a job that `gangpreempt` or `preempt` pipelines reports no `Search:` (M1),
and a job whose only placed pod has no resource requests reports it (S7).

| Check (regression review §5.3) | Configurations | Observed | Evidence under `kind/p5/results-p5/` |
| --- | --- | --- | --- |
| **K1** the argument with rank-verify / alone / no boolean | `on*`; `alone`; `toggle` step 4 | pass. With rank-verify the summary appears. Alone: one line `Argument hyperNodeDecisionRecordEnable of action allocate is ignored: it needs hyperNodeRankVerifyEnable, which is off`, no summary, no series, no line of the record, texts of `base`. `"maybe"`: `Could not parse argument: maybe for key hyperNodeDecisionRecordEnable to bool` in each of the 14 sessions after the reload, the argument off | `alone/instance-1.txt`, `toggle/toggle.txt`, `toggle/toggle-scheduler.log` |
| **K2** a pending job hard in a rack (c01) | all with `pending` | pass. `Search: no placement found, rack: 2 failed verification, 2 skipped by resources` in the condition and in the event of the PodGroup; with the part removed, conditions and events of the PodGroups, `PodScheduled` conditions and `FailedScheduling` events of the pods equal the scheduler before P5 byte for byte (72 file comparisons); the `PodGroupPending` event of the Volcano Job carries the summary | `*/pending-reported.txt`, `*/pending-events.txt`, `*/pending-vcjob-events.txt` |
| **K3** ≥ 20 periods in an unchanged cluster | 15 configurations | pass. 21 sessions: 0 PodGroup writes and 0 pod writes for the eight pending jobs with and without the argument, `metadata.resourceVersion` unchanged (tie-break, ties at random, every argument incl. `subJobOrderRetryEnable`, cache gate, `-v=3`); one event object per PodGroup. Exception that is not P5's: the pods of `cfit` where the fit bound is off (O3) | `*/pending-writes.txt`, `*/pending.txt` |
| **K4** a pod of another workload is deleted | all with `pending` | pass, W1 as documented: c01 `rack: 2 failed verification, 2 skipped by resources` → `rack: 3 failed verification, 1 skipped by resources`; PodGroup written once, no pod, with the argument; 0/0 without | `*/pending-k4.txt`, `*/pending-k4-reported.txt` |
| **K5** c00 / c07a / c07b | `pending`, `wait` | pass. c00 `no placement exists, rack: 4 skipped by resources`; c07a waits and reports no summary; c07b `no placement exists, rack: 2 skipped by resources` | `*/pending.txt`, `*/wait.txt` |
| **K6** elastic job ready with a pod left (c06) | `before`, `off`, `on-fit`, `before-rank`, `on` | pass. One `Unschedulable` event `pod group is ready, 1 Pending, 2 Binding, …`, count 1, with `Search: no placement exists, rack: 1 skipped by resources` (fit) / `no placement found, rack: 1 failed verification` (no fit); no `Unschedulable` condition; no further event once the pods run | `*/elastic-c06.txt`, `*/elastic-events.txt` |
| **K7** the argument switched by the ConfigMap only | `toggle` steps 1–5 | pass. Same scheduler pod, UID and 0 restarts; read after 44 s (off), 55 s (on), 62 s (no boolean), 70 s (on); every switch rewrites the two pending PodGroups once and no pod; the PodGroup that runs keeps `Unschedulable=True … Search: …` | `toggle/toggle.txt`, `toggle/toggle-reported.txt` |
| **K8** image rolled back with the key left | `toggle` steps 6, 7 | pass. `e39182339`: pending PodGroups rewritten once without the part; unmodified: not rewritten (same text for these jobs); no warning or error line names the key, no error line; the only line with the key is the scheduler printing its configuration at its start | `toggle/toggle.txt`, `toggle/instance-*.txt` |
| **K9** `/metrics` | all | pass. No `volcano_hypernode_search_*` series before the first search and none at any time without the argument; with it the five families, labels `unit`, `result` (and `le` of the histograms); counters = log lines; they move with the searches and stay constant while the argument is off | `*/metrics-start-*.txt`, `*/metrics-*.txt`, `*/families-*.txt`, `*/instance-*.txt`, `*/pending-window.txt` |
| **K10** log at `-v=3` and `-v=4` | `before-v3`, `on-v3`; all at 4 | pass. `-v=3`: exactly one `Selected hyperNode for job` per placed job (5) and nothing else of the record; lines and bytes per session with the pending jobs equal to before P5 (233.0 lines, 77 821 bytes both). `-v=4`: tables and `No hyperNode found for job`: +44 lines and +20 kB per session with 8 pending jobs (O6) | `on-v3/instance-1.txt`, `*/pending-window.txt`, `*/log-kinds-*.txt` |
| **K11** a later action pipelines the job (M1, R2) | `preempt-before`, `preempt` | **pass: M1 is fixed.** `gangpreempt` (k11g) and `preempt` (k11p): of the 6 distinct messages of each PodGroup, 4 count Pipelined tasks and **none holds `Search:`**; the scheduler log has the summary of the allocate action of that session (`no placement exists, …`); both jobs run in rack-0 | `preempt/preempt.txt`, `preempt/preempt-k11*-messages.txt`, `-events.txt`, `-states.json`, `preempt/preempt-scheduler.log` |
| **K12** scheduler pod replaced with jobs pending | `before`, `off`, `on-fit`, cache pair | pass. 0 PodGroup and 0 pod writes after the restart with and without the argument; with the cache the same writes in both (2 PodGroup writes and 2 writes of each pod for every job the cache holds, none for the others) | `*/restart.txt` |
| **K13** a message near 1 kB | all with `pending` | pass. The condition of k13 is 1 045 bytes with the argument (892 without) and the `Unschedulable` event of the PodGroup holds all 1 045 | `*/pending-k13.txt` |
| **K14** usable region (c03), queue node filter (c04) | `on`, `on-fit`, `on-all` and their twins | pass, the texts of the cases: c03 `no placement found, zone: 1 failed verification; rack: 2 skipped by resources` (tie, rank) / `no placement exists, zone: 1 skipped by resources; rack: 2 skipped by resources` (+ fit) / `…, region: 1 skipped by resources; zone: …; rack: …` (every argument and the usable region); c04 `no placement found, rack: 2 failed verification, 2 skipped by resources` / `no placement exists, rack: 3 skipped by resources` (queue node filter) | `*/region.txt`, `*/queue.txt` |
| **K15** a job behind a job that can only wait (c14, R1) | 10 configurations | **measured, as documented**: PodGroup of the job behind written 0 times in 21 sessions without the argument; **13 times** with it and the tie-break (three argument sets), **9 times** with ties at random; 0 with the cache, which holds the job. Its pods: 0 writes everywhere | `*/wait-c14.txt`, `*/wait-c14-samples.txt` |
| A job with SubGroups | `pending` (`csg`, `cnt`) | pass. The summary counts the candidates of the job only (4 racks and 2 zones; with no network topology of the job also the region and the cluster); tier by tier the counts add up to the HyperNodes the part `HyperNode:` reports as available, in every message; the searches of the SubGroups are counted in the metrics (2 086 with `unit="subjob"` against 287 with `unit="job"` after the observed sessions) | `*/pending-reported.txt`, `*/pending-window.txt` |
| The Volcano Job's event (regression review S5) | `pending` (`cvj`) | **confirmed on the cluster**: the `PodGroupPending` event of the Job ends with the message of the PodGroup, summary included | `*/pending-vcjob-events.txt`, `*/pending-vcjob.txt` |
| Jobs that are placed | 13 configurations | pass. The six jobs run on the same nodes in all of them; one `Selected hyperNode for job` for each job placed by HyperNode (5), none for the job without network topology and SubGroups; none without the argument | `*/placed.txt`, `*/placed-lines.log` |
| A job with a launcher (second review pass, S7) | 8 configurations | **pass: S7 is fixed.** `backfill` gives the request-less pod a node in each of the 11 sessions; the condition reads `… 1 Allocated, 2 Pending, 3 minAvailable; … Search: no placement found, rack: 3 failed verification, 1 skipped by resources; …` with the argument and the same without the part before P5 | `*/launcher.txt`, `*/launcher-state.txt`, `*/launcher-reported.txt` |
| `off` = `before`; `base-key` = `base` | | pass. Texts, events, pod conditions, writes, nodes, 15 metric families, 30 kinds of log lines of the allocate action (but the key in the options line), 567.0 against 567.1 log lines per session; the unmodified scheduler ignores the key silently | `compare.txt` |

## Observations

Each is something the run showed. None is a deviation from what the documents of `a3f12ac8e` say.

- **O1 — K15 / R1 is there, at the documented size.** Two full racks, a terminating pod of 4 slots on n1 and one of 8
  on n3 (kept by a finalizer and by ignoring SIGTERM), `c14a` (1 pod × 4) that can only wait in either rack, `c14b`
  (2 pods × 2 that select nodes no rack has) created after it. With `deterministicTieBreakEnable` `c14a` waited in
  rack `101101001101001000011` over 21 sessions (12 changes) — the same sequence in all nine configurations with the
  tie-break, with and without the argument. Without the argument the PodGroup of `c14b` was not written in those
  sessions. With it, its summary followed the rack (`BABBABAABBABAABAAAABB`: A = `no placement found, rack: 1 failed
  verification, 1 skipped by resources` while `c14a` waits in rack-0, B = `no placement found, rack: 2 failed
  verification` while it waits in rack-1) and the PodGroup was written **13 times in 21 sessions** (21 since its
  creation, against 1), in `on-fit`, `on` and `on-all` alike. With ties at random (`on-random`): 9 changes, **9
  writes** in 21 sessions (18 since the creation). The pods of `c14b` were never written in those sessions; the pods
  of `c14a` were written 13 times with and without the argument (9 with ties at random). Harness of the regression
  review: 1 → 11 (10 changes in 20 sessions), 10–14 at random; implementer's test: 1 → 13. With the
  `UnschedulableJobCache` gate the cache left `c14b` out in all 21 sessions: 0 writes, 2 → 2 since the creation. The
  messages, sampled on the cluster for 12 s (`on-fit/wait-c14-samples.txt`):

  ```text
  5 × … HyperNode: 2/4 hyperNodes available: tier-3 0/1 (1 networkTopology); zone 0/1 (1 networkTopology); rack 2/2; Search: no placement found, rack: 1 failed verification, 1 skipped by resources; Node: c14b-p-0: In hyperNode rack-1: 0/2 nodes are unavailable: 1 Insufficient vc015.volcano.sh/slot, 1 node(s) didn't match Pod's node affinity/selector.
  7 × … rack 2/2; Search: no placement found, rack: 2 failed verification; Node: c14b-p-0: In hyperNode rack-1: … (the same)
  ```

- **O2 — K4 / W1.** Deleting one pod of another workload (the extra occupant of n4) wrote, with the argument, the
  PodGroups of the three pending jobs whose summary changed (`c01`, `csg`, `cnt`: one write each, no pod write) and
  none without it; the jobs whose summary did not change were not written more often than before P5. (`cvj` is
  written with and without: the deletion changes its `HyperNode:` part.)
- **O3 — pre-existing, not P5: the pods of `cfit` are rewritten in every session where the fit bound is off.** `cfit`
  (3 pods × 5) is tried in the two racks that have 16 free slots and room for two of its pods. In 21 sessions of an
  unchanged cluster its **pods** were written 20 (`base`), 22 (`base-key`), 20 (`alone`), 24 (`before-rank`), 16
  (`on`) and 32 times (`on-random`); its PodGroup never. Without `hyperNodeRankVerifyEnable` the pods report the
  reason of the rack that was tried last; with it and without the fit bound two pods get a node in the trial and
  report `Pod default/cfit-p-0 can possibly be assigned to <n5>, once minAvailable is satisfied; …`, and the node
  changes with the tie round. The unmodified scheduler and the scheduler before P5 do it as P5 does, with and without
  the argument; `hyperNodeFitBoundEnable` removes it (0 writes in every configuration that has it). `compare.sh`
  reports the numbers as notes and leaves the pods of `cfit` out of the comparisons of those six configurations.
- **O4 — K11: what the PodGroup of a preemptor shows at `a3f12ac8e`.** `k11g` (`gangpreempt`), conditions in the
  order they were written (`preempt/preempt-k11g-messages.txt`):

  ```text
  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pipelined, 2 minAvailable. HyperNode: 4/8 hyperNodes available: tier-4 0/1 (1 networkTopology); region 0/1 (1 networkTopology); zone 0/2 (2 networkTopology); rack 4/4; subJob default/k11g: 0/8 hyperNodes available (minResource: cpu 0.00, memory 0.00, pods 2.00, vc015.volcano.sh/slot 8000.00): tier-4 0/1 (1 networkTopology); region 0/1 (1 networkTopology); zone 0/2 (2 networkTopology); rack 0/4 (3 networkTopology, 1 minResource)
  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pipelined, 2 minAvailable. HyperNode: 4/8 hyperNodes available: tier-4 0/1 (1 networkTopology); region 0/1 (1 networkTopology); zone 0/2 (2 networkTopology); rack 4/4
  ```

  and the scheduler in that first session (`preempt/preempt-scheduler.log`):
  `"No hyperNode found for job" job="default/k11g" search="no placement exists, rack: 4 skipped by resources" candidates=4 trials=0 …`,
  then `Evicting pod default/vlow-v-1, because of gangpreempt`. For `k11p` (`preempt`): `… 2 Pipelined, 2 minAvailable.
  HyperNode: 0/8 hyperNodes available (minResource: …): …` without the part, and the log line
  `search="no placement exists, no hyperNode is available"`. The parts `HyperNode:` and `subJob …:` of the first
  message are those of the search that found nothing — stale in the same way before P5 (`preempt-before` has the same
  two messages). The job is preempted for in the session in which it is first searched, so no message of it holds
  `Search:` at all.
- **O5 — the cache holds some pending jobs and not others** (`on-cache`, `before-cache`). Held, and then reporting
  the short text without `HyperNode:`, `Search:`, `Node:`: `c01`, `cfit`, `csg`, `cnt`, `cvj`, `c14b` (2 PodGroup
  writes since the creation with and without the argument). Not held, searched in every session and keeping their
  summary: `c00`, `c10`, `k13` (every candidate removed or skipped by the total resources), `c07b`. As the guide says:
  the gate removes the effect of O1 only for jobs the cache holds.
- **O6 — log volume at `-v=4`.** With the eight pending jobs, per session: 611.2 lines / 178 368 bytes with the
  argument against 567.1 / 157 967 before P5 (+7.8 % lines, +12.9 % bytes; `on` +7.1 % / +12.2 %, `on-all` +7.3 % /
  +12.3 %): 8 summaries, 14 job tables and 22 SubJob tables per session. At `-v=3` nothing is added for pending jobs.
- **O7 — a job that waits counts as placed in every session.** `c07a`, `c14a` and the preemptors while they wait log
  one `Selected hyperNode for job` per session (13 lines for `k11g` while it waited for its victims) and add one to
  `…decisions_total{result="placed"}` each time, as `docs/design/metrics.md` says.
- **O8 — error lines in the scheduler logs, with and without P5** (`compare.txt`, note under "Scheduler pods"; the
  first six of every scheduler pod are kept in `*/instance-*.txt`): `Failed to clone subJob default/vlow for job
  default/vlow`, once a second while **both** pods of the preempted job terminate (10 error lines in `preempt-before`,
  7 + 7 in `preempt`). The line follows the number of victims and not the scheduler: `gangpreempt` evicted both pods
  in both configurations; `preempt` evicted one pod with the scheduler before P5 (both pods of `k11p` went to n2: no
  such line) and two with P5 (n1 and n2: 7 lines) — a tie between n1 and n2, which fell the other way round in the
  rehearsal (not evidence: before P5 two evictions and 8 lines, P5 one eviction and none). And `Failed to update job <…>: podgroups.scheduling.volcano.sh "…" not found` / `Error while
  updating PodGroup …` / `Failed to update unschedulable task status … not found` at the moment a scenario deletes a
  job (`base` 4, `base-key` 2, `before` 2, `off` 2, `before-rank` 2). None in the steps of `toggle`, none in the other
  configurations. No line `Decision record of … is inconsistent` in any of the 50 scheduler pods of the run.
- **O9 — metrics at `a3f12ac8e`.** All series of a unit appear with its first search, the unused results at 0
  (`on-fit/metrics-1.txt` after only pending jobs: `volcano_hypernode_search_decisions_total{result="placed",unit="job"} 0`,
  `…{result="no_placement",unit="job"} 328`, `…{result="not_found",unit="job"} 327`; 126 series). The P5 image without
  any argument exports one family more than the unmodified scheduler, `volcano_subjob_order_retry_trials_total`,
  which P9 added; the scheduler before P5 exports it too.
- **O10 — events.** The `Unschedulable` event of a PodGroup stops counting at 25 (the event recorder's limit per
  object), with and without the argument. A summary that alternates (O1) makes two event objects instead of one.

## Environment

| Item | Value |
| --- | --- |
| Cluster | `vc-015-p5` (Kind v0.33.0, node image `kindest/node:v1.37.0`), created and deleted by the run |
| Kubernetes | v1.37.0 |
| Architecture | amd64 (host x86_64; the scheduler images are built for it) |
| Nodes | 9: one control-plane node and 8 workers (n1 … n8 in the results) |
| Volcano | chart of the P5 worktree; controller manager and webhook `2006640ed…` (task 015 does not change them); schedule period 1 s; scheduler at `-v=4` except in the two `*-v3` configurations |
| Scheduler configuration | `kind/p5/scheduler-conf.tmpl.yaml`: actions `enqueue, allocate, backfill` (`enqueue, allocate, gangpreempt` and `enqueue, allocate, preempt` in the scenario `preempt`); plugins `priority`, `gang` (`enablePreemptable: false`) / `predicates`, `network-topology-aware` (binpack on the slot resource), `group-topology-affinity`; `nodegroup` (`strict: false`) in the scenario `queue` |
| Capacity | extended resource `vc015.volcano.sh/slot`, 8 per worker (patched into the node status), so that the cases of the regression review, which have 8-CPU nodes, carry over number for number. Pods bound by `nodeName` ("occupants") leave free what a scenario needs: "free 1=3 2=3" is 3 free slots on n1 and n2, none elsewhere |
| Terminating pods | bound by `nodeName`, deleted at once, kept by a finalizer **and** by a container that ignores SIGTERM with a grace period of 3600 s: the scheduler counts a pod as releasing only while it runs with a deletion timestamp; with a finalizer alone the kubelet would end the pod and it would be `Failed`/`Succeeded` |
| Workload image | `busybox:1.36` |
| Kubeconfig, temporary files, worktrees | `<workspace>/.015-p5-kind-scratch/` (`VC015_SCRATCH`), not `/tmp` and not `~/.kube/config` |
| Host | 32 CPUs, 125 GB memory, shared. At the start of the run: load average 9.84 (limit 27), 120 GB memory available, 0 other Kind nodes, 26 of 1 024 inotify instances, **280 GB free on `/`** (42 % used); at the end 274 GB free (`results-p5/cluster-up.log`, `cleanup.txt`) |

Topologies (`kind/p5/manifests/topology-*.yaml`): **quad** — `region-0` (tier 3) > `zone-0` (`rack-0` = n1 n2, `rack-1` =
n3 n4), `zone-1` (`rack-2` = n5 n6, `rack-3` = n7 n8); **two** — `zone-0` > `rack-0` = n1 n2, `rack-1` = n3 n4, the
other workers in no HyperNode. In the messages the tiers carry the `tierName` of the HyperNodes (`rack`, `zone`,
`region`); the cluster as a whole, the widest candidate of a job without hard network topology, is `tier-4` (`tier-3`
in the topology two).

## Commits, images, binaries

| | Commit / tag | Image | Local image ID | sha256 of `/vc-scheduler` (pod = image in every one of the 50 scheduler pods) |
| --- | --- | --- | --- | --- |
| P5 | `a3f12ac8ed7fb8ea988e09fe588984a8eb8bd4e5` (worktree clean; 5 commits on before) | `volcanosh/vc-scheduler:dev-015-p5`, built by the run | `sha256:d4c4cedc5bfe…` | `576ac2b4d931bd6348e2d942669910226b97a2929ac6903c081d80a719fc7df3` |
| before | `e39182339b674381a24a50ea06e3a5d5f5ae7038` (worktree clean; an ancestor of P5) | `volcanosh/vc-scheduler:dev-015-p5-before`, built by the run | `sha256:6d71a6bedee3…` | `8faaf267734ec58fd1f6c967c8554c9c602269625c2d50aff3e8e401f12e1a3a` |
| base | upstream `2006640ed881e632119eedb9d3fac82819402301` | `volcanosh/vc-scheduler:2006640ed881e632119eedb9d3fac82819402301` (existing; also controller manager and webhook of that tag) | `sha256:c3b33f141d5a…` | `4db23e3cdc01c0bcb715439ffe071759e09f78a90c5f931558a948996863a19f` |

The image ID a node reports is the digest of the import, not the local image ID, so `run.sh` compares the binary:
`sha256sum /vc-scheduler` in the running pod against the same in the local image, for every scheduler pod
(`*/environment.txt`). Three different binaries; each pod ran the one of the image its configuration names, was the
only scheduler pod, and had 0 restarts at its start and at its end.

## What was run

One command, from `issues/features/015-topology-filter-rank-verify-impl-IP/kind/p5/`:

```bash
./verify.sh <workspace>/.015-p5-kind-scratch/wt-p5-a3f12ac8e <workspace>/.015-p5-kind-scratch/wt-before-e39182339
```

(two detached worktrees I created for the run, both clean). `verify.sh` creates the cluster, builds the two scheduler
images with `kind/common/build-scheduler-image.sh` (`dev-015-p5` from `a3f12ac8e`, `dev-015-p5-before` from
`e39182339`; the compile step bounded to `-p=8`, one image at a time), loads them together with the unmodified images,
runs 18 configurations (`run.sh` 17 times, `toggle.sh` once), runs `compare.sh`, and deletes everything in a trap.

| Configuration | Scheduler | Allocate arguments (besides `hyperNodeDecisionRecordEnable`) | The argument | Scenarios |
| --- | --- | --- | --- | --- |
| `base` | unmodified `2006640ed…` | none | no | pending placed |
| `base-key` | unmodified | none | **yes** | pending placed |
| `before` | `e39182339` | tie, rank, fit | no | pending restart placed region wait elastic queue launcher |
| `off` | **P5** | tie, rank, fit | no | as `before` |
| `on-fit` | **P5** | tie, rank, fit | **yes** | as `before` |
| `before-rank` | `e39182339` | tie, rank | no | pending placed region wait elastic launcher |
| `on` | **P5** | tie, rank | **yes** | as `before-rank` |
| `before-all` | `e39182339` | tie, rank, fit, `subGroupJobRankVerifyEnable`, `hyperNodeQueueNodeFilterEnable`, `subJobOrderRetryEnable`; plugin argument `antiaffinity.usable-region.enable` | no | pending placed region wait queue launcher |
| `on-all` | **P5** | the same | **yes** | as `before-all` |
| `on-random` | **P5** | rank (ties at random) | **yes** | pending placed wait launcher |
| `before-cache` | `e39182339` | tie, rank, fit; feature gate `UnschedulableJobCache` | no | pending restart wait |
| `on-cache` | **P5** | the same | **yes** | as `before-cache` |
| `alone` | **P5** | none | **yes** (alone) | pending placed |
| `before-v3` | `e39182339` | tie, rank, fit; `-v=3` | no | pending placed |
| `on-v3` | **P5** | the same | **yes** | as `before-v3` |
| `preempt-before` | `e39182339` | tie, rank, fit; actions with `gangpreempt`, then `preempt` | no | preempt |
| `preempt` | **P5** | the same | **yes** | preempt |
| `toggle` | P5, then `e39182339`, then unmodified | tie, rank, fit | on, off, on, `"maybe"`, on by the ConfigMap only; then the image rolled back with the key left | `toggle.sh` |

tie = `deterministicTieBreakEnable`, rank = `hyperNodeRankVerifyEnable`, fit = `hyperNodeFitBoundEnable`. A
configuration with the argument is compared with the scheduler **before P5** with the same other arguments: `off` and
`on-fit` with `before`, `on` and `on-random` with `before-rank`, `on-all` with `before-all`, `on-cache` with
`before-cache`, `on-v3` with `before-v3`, `preempt` with `preempt-before`; `base-key` and `alone` with `base`.

### Scenarios (`run.sh`, header) and the checks they carry

A worker has 8 slots; "free 1=3" is 3 free slots on n1. Unless said, a job has no SubGroups, its pods must share a
rack (hard, tier 1) and it needs all its pods.

| Scenario | Topology and layout | Jobs | Checks |
| --- | --- | --- | --- |
| `pending` | quad. rack-0: 3 + 3 free; rack-1: 4 + 3 free (n4: an occupant of 4 and an extra one of 1); rack-2 and rack-3 free; pool p = rack-0 and rack-3; rack-3 tainted | eight jobs pending **together** (none waits, so none changes what another sees): `c01` 2 pods × 4, pool p (case c01 of the regression review); `c00` 3 × 6 (c00: no rack has 18 slots); `cfit` 3 × 5 (two racks have 16 slots and room for two pods: left out by the fit bound, tried without it); `csg` 2 SubGroups of 2 × 4, pool p, a rack each, the job in a zone (c02); `cnt` the same without network topology of the job (four tiers of candidates); `c10` 2 × 2 with `minResources` 20 slots (c10); `k13` 2 SubGroups of 2 × 9 without network topology of the job, with a 249-character name and a 200-character policy name (message of 1 kB); `cvj` a Volcano Job of 2 × 4, pool p | K2, K3, K5, K9, K10, K13, SubGroups, the Volcano Job's event; then the extra occupant of n4 is deleted (K4); then, in `restart`, the scheduler pod is replaced (K12) |
| `placed` | quad, free 1=4 3=5 5=6 7=7; pool one = n3 | `rhard` (2 SubGroups of 2 × 2, a rack each, the job in a zone), `rsoft` (the same, soft), `rnone` (the same, no network topology), `rplain` (2 × 2 in a rack), `rsoftp` (2 × 2, soft), `rgang` (2 × 2 without network topology, pool one: not placed by HyperNode) | regression: nodes; one line `Selected hyperNode for job` (K10) |
| `region` | quad; PodGroup `anchor` (app=inference) on n1; zone-0 free, the nodes of zone-1 have 2 slots | `c03` 2 × 4, hard in the region, required PodGroup anti-affinity at the zone tier (case c03) | K14 |
| `wait` | two; terminating pods | `c07a` (n1: a terminating pod of 4 and no room, n2 4 free: the job of 2 × 4 waits), `c07b` (terminating pod of 2: not enough); `c14a` 1 × 4 that can only wait in either rack (terminating pods of 4 on n1 and 8 on n3, both racks full) and `c14b` 2 × 2 that select nodes no rack has, created after it (case c14) | K5, K15 |
| `elastic` | two, free 1=4 2=4 | `c06` 3 × 4 of which 2 are enough (case c06) | K6 |
| `queue` | quad with the `nodegroup` plugin; queue `team` can use n4 … n8; free 1=8 2=8 3=8 4=3 5=3 6=3 | `c04` 2 × 4 of the queue team (case c04) | K14 |
| `launcher` | quad, the layout of `pending` after the deletion (rack-1 has 4 + 4 free); pool l = n5 | `cbf`: the two pods of c01 and one pod **without resource requests** that selects pool l; needs all three | second pass of the code review (S7) |
| `preempt` | quad; every worker full: n1 and n2 by the two pods of `vlow` (low priority, preemptable, ignore SIGTERM for 12 s), the others by occupants | `k11g` 2 × 4, high priority, in a rack (actions `enqueue, allocate, gangpreempt`); `k11p` 2 SubGroups of 1 × 4 without network topology, `minResources` 8 slots, high priority (actions `enqueue, allocate, preempt`) | K11 |
| `toggle.sh` | quad, layout of `pending`; pool q = rack-1 | `tp1` (= c01), `tp2` (= c00), `tsch` (2 × 4, pool q: pending with a summary until the extra occupant is deleted, then running) | K1 (no boolean), K7, K8, K9 |

`compare.sh` holds the expectations. The expected summaries are derived from the cases of the regression review
(`evidence/p5/regression-review/zz_p5regr_cases_test.go`, `runs/cases-session1.txt`) for these layouts. Four
expectations depend on the commit and are in `kind/p5/expect.env`, set for `a3f12ac8e` before the run:
`SEARCH_TIER_ORDER=widest-first` (S4), `SEARCH_WITH_PIPELINED=no` (M1), `SEARCH_OF_READY_JOB=yes` (K6),
`SEARCH_WITH_REQUESTLESS_ALLOCATED=yes` (S7).

### Self-test of the scripts (no cluster)

`kind/p5/selftest/selftest.sh`, run after the last script change and before the run (`selftest/last-run.txt`): 123
checks ok, 0 failures. It parses the manifests of the jobs, renders the scheduler configuration, reads a hand-written
scheduler log, runs `compare.sh` on the records of the rehearsal (`selftest/model`, `9b972fccd`: 767 ok), on those
records with launcher records added by hand (834 ok), on a copy rewritten as the final tip is expected to report
(tiers widest first, no `Search:` next to Pipelined tasks: 834 ok; with the expectations of another commit:
deviations), and on 76 copies with one record changed each: every change is reported.

## Records of the run, by table

Printed by `kind/p5/selftest/report-tables.sh` from `kind/p5/results-p5/`. Writes are counted by a watch that runs from before the jobs are created; "in the sessions" is the window of 21 whole sessions (11 for the launcher) in which nothing changes in the cluster.

### Scheduler pods

| Configuration | Image | Scheduler pods | Binary in the pod = binary of the image (sha256, first 16) | Restarts (start / end of every pod) | Options the scheduler logged | Cache gate, -v |
| --- | --- | --- | --- | --- | --- | --- |
| `base` | `2006640ed881e632119e` | 1 | `4db23e3cdc01c0bc` = image | 1 × 0 / 1 × 0 | none | off, 4 |
| `base-key` | `2006640ed881e632119e` | 1 | `4db23e3cdc01c0bc` = image | 1 × 0 / 1 × 0 | none | off, 4 |
| `before` | `dev-015-p5-before` | 5 | `8faaf267734ec58f` = image | 5 × 0 / 5 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false | off, 4 |
| `off` | `dev-015-p5` | 5 | `576ac2b4d931bd63` = image | 5 × 0 / 5 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false record=false | off, 4 |
| `on-fit` | `dev-015-p5` | 5 | `576ac2b4d931bd63` = image | 5 × 0 / 5 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false record=true | off, 4 |
| `before-rank` | `dev-015-p5-before` | 3 | `8faaf267734ec58f` = image | 3 × 0 / 3 × 0 | tie=true rank=true fit=false sgRank=false queue=false retry=false | off, 4 |
| `on` | `dev-015-p5` | 3 | `576ac2b4d931bd63` = image | 3 × 0 / 3 × 0 | tie=true rank=true fit=false sgRank=false queue=false retry=false record=true | off, 4 |
| `before-all` | `dev-015-p5-before` | 4 | `8faaf267734ec58f` = image | 4 × 0 / 4 × 0 | tie=true rank=true fit=true sgRank=true queue=true retry=true | off, 4 |
| `on-all` | `dev-015-p5` | 4 | `576ac2b4d931bd63` = image | 4 × 0 / 4 × 0 | tie=true rank=true fit=true sgRank=true queue=true retry=true record=true | off, 4 |
| `on-random` | `dev-015-p5` | 3 | `576ac2b4d931bd63` = image | 3 × 0 / 3 × 0 | tie=false rank=true fit=false sgRank=false queue=false retry=false record=true | off, 4 |
| `before-cache` | `dev-015-p5-before` | 3 | `8faaf267734ec58f` = image | 3 × 0 / 3 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false | on, 4 |
| `on-cache` | `dev-015-p5` | 3 | `576ac2b4d931bd63` = image | 3 × 0 / 3 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false record=true | on, 4 |
| `alone` | `dev-015-p5` | 1 | `576ac2b4d931bd63` = image | 1 × 0 / 1 × 0 | none | off, 4 |
| `before-v3` | `dev-015-p5-before` | 1 | `8faaf267734ec58f` = image | 1 × 0 / 1 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false | off, 3 |
| `on-v3` | `dev-015-p5` | 1 | `576ac2b4d931bd63` = image | 1 × 0 / 1 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false record=true | off, 3 |
| `preempt-before` | `dev-015-p5-before` | 2 | `8faaf267734ec58f` = image | 2 × 0 / 2 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false | off, 4 |
| `preempt` | `dev-015-p5` | 2 | `576ac2b4d931bd63` = image | 2 × 0 / 2 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false record=true | off, 4 |
| `toggle` | `2006640ed881e632119e dev-015-p5 dev-015-p5-before` | 3 | `4db23e3cdc01c0bc 576ac2b4d931bd63 8faaf267734ec58f` = image | 3 × 0 / 3 × 0 | tie=true rank=true fit=true sgRank=false queue=false retry=false/tie=true rank=true fit=true sgRank=false queue=false retry=false record=true/none | off, 4 |

### Pod of every scheduler instance (name, UID)

```text
base            instance 1:  volcano-scheduler-588cc557b5-nxhlc uid=cbd0a169-5340-4755-9f52-47e1f4b8fda0
base-key        instance 1:  volcano-scheduler-746d5678bc-7476v uid=8968f018-085a-4621-89c2-f6c55e6b6645
before          instance 1:  volcano-scheduler-57fbb4f7c4-xq422 uid=2dde577e-77af-4143-a7aa-6225db40ebae
before          instance 2:  volcano-scheduler-58b8ccb7-zndbq uid=6feefd11-2710-46d8-9ef2-fa0a8b17b80a
before          instance 3:  volcano-scheduler-7c7d95f7c7-8stnd uid=fd9cdff8-7f90-40aa-8ccb-577588f2d50e
before          instance 4:  volcano-scheduler-6d956bcc69-nkjjl uid=4c531214-c835-4078-96f8-0af0c698f3e1
before          instance 5:  volcano-scheduler-55d86d6955-wchmg uid=e1c8e02c-c1d1-4628-b007-b756d8192968
off             instance 1:  volcano-scheduler-57f7bcf489-2qcx5 uid=4295217d-c9ca-46d7-bcb1-bf3a46ba423b
off             instance 2:  volcano-scheduler-7579d657d4-dbm9d uid=7c9c0096-d57c-4141-9373-cee2b47a8cc9
off             instance 3:  volcano-scheduler-c8b44b585-qpnj7 uid=26be4ed4-9453-46a8-a0f0-1b0db3436c4d
off             instance 4:  volcano-scheduler-dd67b887d-t5rhn uid=7ca88624-5167-4112-b482-26b269c6b44e
off             instance 5:  volcano-scheduler-6c8dd896d8-2nzvw uid=fa560e7d-b32b-4523-a8ee-b4de89a0aa58
on-fit          instance 1:  volcano-scheduler-6469b45f79-qzzrw uid=7675378a-babe-4eb8-a35d-f849d9547220
on-fit          instance 2:  volcano-scheduler-75766ff55-5xc52 uid=84933474-38e1-4200-9dfc-366465960765
on-fit          instance 3:  volcano-scheduler-9d5764768-k64cq uid=ef267ad8-5ecd-47e4-93d1-c8994b90e652
on-fit          instance 4:  volcano-scheduler-5b6b6cc844-ntk6x uid=61ce51b2-b03a-48e8-bae1-70677b0a0555
on-fit          instance 5:  volcano-scheduler-66bbd8b456-pnm82 uid=90f2d3a3-3f8f-451c-a534-18441bc99116
before-rank     instance 1:  volcano-scheduler-767469b9f8-qjn79 uid=1281e439-52c5-42dd-bdff-02951921d30d
before-rank     instance 2:  volcano-scheduler-5f566f5465-95xcv uid=6eeea682-8569-43dd-b66f-631807f8c6a6
before-rank     instance 3:  volcano-scheduler-7bf9954574-ttqkh uid=fd3ad6ef-b789-463d-a4d1-d94294dff8eb
on              instance 1:  volcano-scheduler-b9ccc5594-ktf4v uid=bf7b7019-431a-4e7e-8cf5-889b03f33998
on              instance 2:  volcano-scheduler-567b9dbc54-5rwdv uid=6b9fba46-2cf9-472c-9d8e-5ec480dac273
on              instance 3:  volcano-scheduler-594dd4575c-9ss4f uid=69cc5e57-1abd-4aa6-b558-e52d1ece2736
before-all      instance 1:  volcano-scheduler-7f544cb685-6rzsk uid=d61a0ac0-bfd7-45dc-b95b-9e6af4d27380
before-all      instance 2:  volcano-scheduler-77479cb6d5-wzvz2 uid=1f5f8531-7402-42a8-9322-95806e560764
before-all      instance 3:  volcano-scheduler-59d76986d4-bkl2z uid=471050e3-a967-4d22-9520-991c50f94256
before-all      instance 4:  volcano-scheduler-5bb65dc4d5-rqvvf uid=8b3f0c18-70eb-481b-a9de-8a4f7411a7e9
on-all          instance 1:  volcano-scheduler-698bfc979-jj865 uid=5016b8b8-6492-4e78-ac16-247eb4184436
on-all          instance 2:  volcano-scheduler-5b9b459b87-f24bj uid=16e511f0-d287-4d6d-9e71-a5742fc3accf
on-all          instance 3:  volcano-scheduler-5f6f68fbc7-2ktbx uid=52a409a2-3ae3-46d2-ba18-db64f71476c9
on-all          instance 4:  volcano-scheduler-68f55467b9-qdvgs uid=606cbcf1-af4c-492f-b62f-b1473de5db58
on-random       instance 1:  volcano-scheduler-777d47fcd-ktzxf uid=cf519315-216c-4581-924b-5aa70e78b1f1
on-random       instance 2:  volcano-scheduler-78478f596b-fvq26 uid=129e0eee-1441-4c21-bcf7-796c96fe3378
on-random       instance 3:  volcano-scheduler-fff544f57-8ths9 uid=d6517a9b-44a3-494f-90fb-1eb217e868d4
before-cache    instance 1:  volcano-scheduler-dc4444859-njwxp uid=15edbc03-f07f-42f1-a0a3-6214e52af1d9
before-cache    instance 2:  volcano-scheduler-6f9c8549c4-vzkh9 uid=ba18361a-4b70-417e-b9f2-482a8134520f
before-cache    instance 3:  volcano-scheduler-84bcf85c99-dxfbm uid=22563652-b2be-4a93-acff-687dfe948751
on-cache        instance 1:  volcano-scheduler-6f65768b8f-tzdf5 uid=8e6ff50c-bad7-4708-94dc-2e4cafe978ea
on-cache        instance 2:  volcano-scheduler-56d6ffd5dd-sprsn uid=d557e621-d1e1-414f-9349-039f60a1c88c
on-cache        instance 3:  volcano-scheduler-68c98965c5-txp6n uid=708791ab-aaf1-43d1-b8fe-89f39811057f
alone           instance 1:  volcano-scheduler-55c66d97df-d86hl uid=0a45135f-4f45-484c-ba7e-a21f8a902d96
before-v3       instance 1:  volcano-scheduler-79bbffd66d-qwn97 uid=831413d9-2282-4c29-bdaf-76596199707b
on-v3           instance 1:  volcano-scheduler-d97d6df6d-9rf7t uid=f7a654b3-ec07-4a44-b6b5-2aa8e8eb4ec0
preempt-before  instance 1:  volcano-scheduler-7fc868c7d5-6k5nb uid=35246112-6e3d-492a-9ca9-62a212ba2955
preempt-before  instance 2:  volcano-scheduler-84787bc459-vtz5s uid=b646605e-68f6-4e5f-aea2-aa33bf73383e
preempt         instance 1:  volcano-scheduler-5d788cf48f-29xd5 uid=106fb2ef-319d-4085-b3c4-efd26a9ef1ca
preempt         instance 2:  volcano-scheduler-666c476c9-swg8s uid=c17c068e-bb6f-4697-958f-a76f1f0f885e
toggle          instance 1:  volcano-scheduler-5899678b7b-rwgcd uid=1c755b4d-45ea-4562-9e15-45563a6f8772
toggle          instance 2:  volcano-scheduler-648bc4559f-nwrsk uid=dc86653d-fce2-4007-a140-1a5696ee609f
toggle          instance 3:  volcano-scheduler-fb5b5c9dc-gtm9c uid=0a390a8e-b6ed-40d5-8631-41eb9adb0f50
```

### The part "Search:" by job and configuration

| Job | `on-fit` | `on` | `on-all` | `on-random` | `on-cache` | `on-v3` | 
| --- | --- | --- | --- | --- | --- | --- | 
| c01 | found, rack: 2 f, 2 s | found, rack: 2 f, 2 s | found, rack: 2 f, 2 s | found, rack: 2 f, 2 s | none | found, rack: 2 f, 2 s |
| c00 | exists, rack: 4 s | exists, rack: 4 s | exists, rack: 4 s | exists, rack: 4 s | exists, rack: 4 s | exists, rack: 4 s |
| cfit | exists, rack: 4 s | found, rack: 2 f, 2 s | exists, rack: 4 s | found, rack: 2 f, 2 s | none | exists, rack: 4 s |
| csg | found, zone: 1 f, 1 s; rack: 2 f, 2 s | found, zone: 1 f, 1 s; rack: 2 f, 2 s | found, zone: 1 f, 1 s; rack: 2 f, 2 s | found, zone: 1 f, 1 s; rack: 2 f, 2 s | none | found, zone: 1 f, 1 s; rack: 2 f, 2 s |
| cnt | found, tier-4: 1 f; region: 1 f; zone: 1 f, 1 s; rack: 2 f, 2 s | found, tier-4: 1 f; region: 1 f; zone: 1 f, 1 s; rack: 2 f, 2 s | found, tier-4: 1 f; region: 1 f; zone: 1 f, 1 s; rack: 2 f, 2 s | found, tier-4: 1 f; region: 1 f; zone: 1 f, 1 s; rack: 2 f, 2 s | none | found, tier-4: 1 f; region: 1 f; zone: 1 f, 1 s; rack: 2 f, 2 s |
| c10 | exists, no hyperNode is available | exists, no hyperNode is available | exists, no hyperNode is available | exists, no hyperNode is available | exists, no hyperNode is available | exists, no hyperNode is available |
| k13 | exists, tier-4: 1 s; region: 1 s; zone: 2 s; rack: 4 s | exists, tier-4: 1 s; region: 1 s; zone: 2 s; rack: 4 s | exists, tier-4: 1 s; region: 1 s; zone: 2 s; rack: 4 s | exists, tier-4: 1 s; region: 1 s; zone: 2 s; rack: 4 s | exists, tier-4: 1 s; region: 1 s; zone: 2 s; rack: 4 s | exists, tier-4: 1 s; region: 1 s; zone: 2 s; rack: 4 s |
| cvj | found, rack: 2 f | found, rack: 2 f | found, rack: 2 f | found, rack: 2 f | none | found, rack: 2 f |
| c07a | none | none | none | none | none | — |
| c07b | exists, rack: 2 s | exists, rack: 2 s | exists, rack: 2 s | exists, rack: 2 s | exists, rack: 2 s | — |
| c03 | exists, zone: 1 s; rack: 2 s | found, zone: 1 f; rack: 2 s | exists, region: 1 s; zone: 1 s; rack: 2 s | — | — | — |
| c04 | found, rack: 2 f, 2 s | — | exists, rack: 3 s | — | — | — |
| cbf | found, rack: 3 f, 1 s | found, rack: 3 f, 1 s | found, rack: 3 f, 1 s | found, rack: 3 f, 1 s | — | — |

(f = failed verification, s = skipped by resources; — = the scenario does not run in the configuration; none = no part. Without the argument every cell is none.)

### Write traffic of the pending jobs (K3)

PodGroup writes since the creation / in the sessions observed, pod writes since the creation / in the sessions observed.

| Configuration | Sessions | c01 | c00 | cfit | csg | cnt | c10 | k13 | cvj | 
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | 
| `base` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 43/20 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `base-key` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 45/22 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `before` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 3/0 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `off` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 3/0 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `on-fit` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 3/0 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `before-rank` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 49/24 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `on` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 43/16 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `before-all` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 3/0 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `on-all` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 3/0 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `on-random` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 65/32 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `before-cache` | 21 | 2/0, 4/0 | 1/0, 3/0 | 2/0, 6/0 | 2/0, 8/0 | 2/0, 8/0 | 1/0, 2/0 | 1/0, 4/0 | 3/0, 4/0 |
| `on-cache` | 21 | 2/0, 4/0 | 1/0, 3/0 | 2/0, 6/0 | 2/0, 8/0 | 2/0, 8/0 | 1/0, 2/0 | 1/0, 4/0 | 3/0, 4/0 |
| `alone` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 41/20 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `before-v3` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 3/0 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |
| `on-v3` | 21 | 1/0, 2/0 | 1/0, 3/0 | 1/0, 3/0 | 1/0, 4/0 | 1/0, 4/0 | 1/0, 2/0 | 1/0, 4/0 | 2/0, 2/0 |

### After the extra occupant of n4 is deleted (K4) and after the scheduler pod is replaced (K12): PodGroup writes/pod writes

| Configuration | Step | c01 | c00 | cfit | csg | cnt | c10 | k13 | cvj | 
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | 
| `base` | K4 | 0/0 | 0/0 | 0/14 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `base-key` | K4 | 0/0 | 0/0 | 0/12 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `before` | K4 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `before` | K12 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 |
| `off` | K4 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `off` | K12 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 |
| `on-fit` | K4 | 1/0 | 0/0 | 0/0 | 1/0 | 1/0 | 0/0 | 0/0 | 1/2 |
| `on-fit` | K12 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 |
| `before-rank` | K4 | 0/0 | 0/0 | 0/16 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `on` | K4 | 1/0 | 0/0 | 0/14 | 1/0 | 1/0 | 0/0 | 0/0 | 1/2 |
| `before-all` | K4 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `on-all` | K4 | 1/0 | 0/0 | 0/0 | 1/0 | 1/0 | 0/0 | 0/0 | 1/2 |
| `on-random` | K4 | 1/0 | 0/0 | 0/18 | 1/0 | 1/0 | 0/0 | 0/0 | 1/2 |
| `before-cache` | K4 | 2/4 | 0/0 | 2/6 | 2/8 | 2/8 | 0/0 | 0/0 | 2/4 |
| `before-cache` | K12 | 2/4 | 0/0 | 2/6 | 2/8 | 2/8 | 0/0 | 0/0 | 2/4 |
| `on-cache` | K4 | 2/4 | 0/0 | 2/6 | 2/8 | 2/8 | 0/0 | 0/0 | 2/4 |
| `on-cache` | K12 | 2/4 | 0/0 | 2/6 | 2/8 | 2/8 | 0/0 | 0/0 | 2/4 |
| `alone` | K4 | 0/0 | 0/0 | 0/4 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `before-v3` | K4 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 0/0 | 1/2 |
| `on-v3` | K4 | 1/0 | 0/0 | 0/0 | 1/0 | 1/0 | 0/0 | 0/0 | 1/2 |

### A job behind a job that can only wait (K15, case c14)

| Configuration | Sessions | Rack c14a waits in, by session | Changes | Summary of c14b, by session | PodGroup of c14b: writes since the creation / in the sessions | Pods of c14b | Pods of c14a | Sessions the cache left c14b out |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `before` | 21 | `101101001101001000011` | 12 | `---------------------` | 1 / **0** | 2 / 0 | 21 / 13 | 0 |
| `off` | 21 | `101101001101001000011` | 12 | `---------------------` | 1 / **0** | 2 / 0 | 22 / 13 | 0 |
| `on-fit` | 21 | `101101001101001000011` | 12 | `BABBABAABBABAABAAAABB` | 21 / **13** | 2 / 0 | 21 / 13 | 0 |
| `before-rank` | 21 | `101101001101001000011` | 12 | `---------------------` | 1 / **0** | 2 / 0 | 21 / 13 | 0 |
| `on` | 21 | `101101001101001000011` | 12 | `BABBABAABBABAABAAAABB` | 21 / **13** | 2 / 0 | 21 / 13 | 0 |
| `before-all` | 21 | `101101001101001000011` | 12 | `---------------------` | 1 / **0** | 2 / 0 | 21 / 13 | 0 |
| `on-all` | 21 | `101101001101001000011` | 12 | `BABBABAABBABAABAAAABB` | 21 / **13** | 2 / 0 | 22 / 13 | 0 |
| `on-random` | 21 | `001110111000001101011` | 9 | `AABBBABBBAAAAABBABABB` | 18 / **9** | 2 / 0 | 17 / 9 | 0 |
| `before-cache` | 21 | `101101001101001000011` | 12 | `---------------------` | 2 / **0** | 4 / 0 | 21 / 13 | 21 |
| `on-cache` | 21 | `101101001101001000011` | 12 | `---------------------` | 2 / **0** | 4 / 0 | 21 / 13 | 21 |

### The job with a launcher (scenario launcher)

| Configuration | Sessions | Message counts an Allocated task | backfill gave the launcher a node (sessions, node) | Summary in the condition | Summary in the scheduler log | PodGroup / pod writes in the sessions |
| --- | --- | --- | --- | --- | --- | --- |
| `before` | 11 | 1 | 11, n5 | none | none | 0 / 0 |
| `off` | 11 | 1 | 11, n5 | none | none | 0 / 0 |
| `on-fit` | 11 | 1 | 11, n5 | no placement found, rack: 3 failed verification, 1 skipped by resources | 11xno placement found, rack: 3 failed verification, 1 skipped by resources | 0 / 0 |
| `before-rank` | 11 | 1 | 11, n5 | none | none | 0 / 0 |
| `on` | 11 | 1 | 11, n5 | no placement found, rack: 3 failed verification, 1 skipped by resources | 11xno placement found, rack: 3 failed verification, 1 skipped by resources | 0 / 0 |
| `before-all` | 11 | 1 | 11, n5 | none | none | 0 / 0 |
| `on-all` | 11 | 1 | 11, n5 | no placement found, rack: 3 failed verification, 1 skipped by resources | 11xno placement found, rack: 3 failed verification, 1 skipped by resources | 0 / 0 |
| `on-random` | 11 | 1 | 11, n5 | no placement found, rack: 3 failed verification, 1 skipped by resources | 11xno placement found, rack: 3 failed verification, 1 skipped by resources | 0 / 0 |

### Log volume per session with the pending jobs (K10)

| Configuration | -v | Sessions | Lines | Bytes | Selected | Summaries | Job tables | SubJob tables |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| `base` | 4 | 21 | 541.4 | 155184 | 0.00 | 0.00 | 0.00 | 0.00 |
| `base-key` | 4 | 21 | 539.6 | 154524 | 0.00 | 0.00 | 0.00 | 0.00 |
| `before` | 4 | 21 | 567.1 | 157967 | 0.00 | 0.00 | 0.00 | 0.00 |
| `off` | 4 | 21 | 567.0 | 157806 | 0.00 | 0.00 | 0.00 | 0.00 |
| `on-fit` | 4 | 21 | 611.2 | 178368 | 0.00 | 8.00 | 14.00 | 22.00 |
| `before-rank` | 4 | 21 | 608.3 | 165127 | 0.00 | 0.00 | 0.00 | 0.00 |
| `on` | 4 | 21 | 651.5 | 185212 | 0.00 | 8.00 | 14.00 | 22.00 |
| `before-all` | 4 | 21 | 627.6 | 171852 | 0.00 | 0.00 | 0.00 | 0.00 |
| `on-all` | 4 | 21 | 673.2 | 192918 | 0.00 | 8.00 | 14.00 | 22.00 |
| `on-random` | 4 | 21 | 644.5 | 183566 | 0.00 | 8.00 | 14.00 | 22.00 |
| `before-cache` | 4 | 21 | 196.1 | 81994 | 0.00 | 0.00 | 0.00 | 0.00 |
| `on-cache` | 4 | 21 | 204.1 | 87657 | 0.00 | 3.00 | 5.00 | 0.00 |
| `alone` | 4 | 21 | 541.2 | 155357 | 0.00 | 0.00 | 0.00 | 0.00 |
| `before-v3` | 3 | 21 | 233.0 | 77821 | 0.00 | 0.00 | 0.00 | 0.00 |
| `on-v3` | 3 | 21 | 233.0 | 77821 | 0.00 | 0.00 | 0.00 | 0.00 |

### The argument switched by the ConfigMap, and the rollback (K7, K8, K1; `toggle/toggle.txt`)

Jobs: `tp1` (= c01) and `tp2` (= c00) stay pending; `tsch` is pending with a summary until the extra occupant is
deleted in step 1 and runs from then on. Other allocate arguments: tie, rank, fit throughout.

| Step | What changes | Scheduler pod | Read after | `tp1`, `tp2`: summary; PodGroup / pod writes in the step | `tsch` (Running): `Unschedulable` condition; PodGroup writes | Warnings about the argument since the reload; counters of the record |
| --- | --- | --- | --- | --- | --- | --- |
| 1 | the argument on (after a restart); the extra occupant is deleted | `…-rwgcd` uid `1c755b4d…`, 0 restarts | — | `found, rack: 2 f, 2 s`; `exists, rack: 4 s` | keeps `Search: no placement found, rack: 2 failed verification, 2 skipped by resources`, next to `Scheduled` | 0; counters move |
| 2 | the argument removed, ConfigMap only | the same pod, 0 restarts | 44 s | none, none; 1/0 and 1/0 | keeps it; 0 | 0; counters constant (6 s apart), series still exported |
| 3 | the argument on, ConfigMap only | the same | 55 s | as step 1; 1/0 and 1/0 | keeps it; 0 | 0; counters move |
| 4 | the argument `"maybe"`, ConfigMap only | the same | 62 s | none, none; 1/0 and 1/0 | keeps it; 0 | `Could not parse argument: maybe for key hyperNodeDecisionRecordEnable to bool` 14 times in 14 sessions; counters constant |
| 5 | the argument on, ConfigMap only | the same | 70 s | as step 1; 1/0 and 1/0 | keeps it; 0 | 0; counters move |
| 6 | image `e39182339`, the key left in the ConfigMap | new pod `…-nwrsk`, 0 restarts | — | none, none; 1/0 and 1/0 | keeps it; 0 | no warning, no error line, no line with the key but the configuration the scheduler prints at its start; no series of the record |
| 7 | unmodified image, the key left | new pod `…-gtm9c`, 0 restarts | — | none, none; 0/0 and 0/0 (the unmodified scheduler reports the same text for these two jobs as `e39182339` does) | keeps it; 0 | the same as step 6 |

(f = failed verification, s = skipped by resources.) "Read after" is the time from `kubectl apply` of the ConfigMap
to the scheduler's line `Search options of the allocate action changed … hyperNodeDecisionRecord=…` (for step 4 to
the first `Could not parse argument`): the kubelet's ConfigMap sync, as in the earlier phases. The PodGroup that was
scheduled while it had a summary keeps `Unschedulable=True … Search: …` through every step, also under the two older
schedulers, as the guide says.

## Deviations

**None in the run.** `compare.txt` of the run is the one in `results-p5/`; nothing was rerun or corrected afterwards.

## Script corrections before the run (for the record)

All of these were made before the complete run started; the self-test ran after the last of them.

- After the rehearsal on `9b972fccd` four rules of `compare.sh` were wrong and were corrected: `alone` was compared
  with the unmodified scheduler in its metric families, which lacks `volcano_subjob_order_retry_trials_total` (P9);
  the node of rack-0 a preemptor of K11 lands on (n1 or n2) and the number of evicted victims (1 or 2) depend on a
  tie; the check now is "runs in rack-0, 1 or 2 evictions".
- Where the fit bound is off the pods of `cfit` are left out of the comparisons (O3).
- `verify.sh` goes through the list of build-cache records of its builds three times (a record that others depend
  on is removed only after them; the rehearsal left two, which I pruned by hand).
- The scenario `launcher`, the expectation `SEARCH_WITH_REQUESTLESS_ALLOCATED` and the form `<n> wider tiers not
  listed; ` of a summary were added for the second review pass.

## Earlier runs — not evidence

These runs were made while the scripts were written and while the commit was still changing. Their records are kept
under names that say so; nothing in "Result" rests on them.

| Run | Commits | What it was | Records |
| --- | --- | --- | --- |
| development on a hold cluster, 18:43–19:46 UTC | P5 `9b972fccd` (the tip the two reviews read), before `e39182339` | scenario by scenario, in pieces, with scripts that changed | `kind/p5/results-p5-dev1-20261130-not-evidence/` |
| **rehearsal**, 19:46:25–21:25:10 UTC, 99 min | `9b972fccd`, `e39182339` | one complete `verify.sh` (without the scenario `launcher`, which did not exist yet); 760 ok and 4 deviations as run, all four wrong rules of `compare.sh` (see "Script corrections"); 767 ok, 0 deviations with the corrected rules and the expectations of `9b972fccd` | `kind/p5/results-p5-rehearsal-9b972fccd-not-evidence/` (`compare.txt` as run, `compare-corrected.txt`), `.console.log` |
| short hold, 21:51–22:07 UTC | **`a3f12ac8e`**, `e39182339` | `launcher` in `on-fit`, the whole of `before`, the configuration `preempt` | `kind/p5/results-p5-dev2-a3f12ac8e-not-evidence/` |

**No run on a cluster was made at `8f3f6bd99`**: the coordinator's hold arrived before a run on it started.

What they showed for the three items the coordinator asked about:

- **K11 at `9b972fccd`** (rehearsal, configuration `preempt`, the real actions): the defect M1, with both actions.
  `gangpreempt`, job `k11g`: the first condition written to the PodGroup is

  ```text
  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pipelined, 2 minAvailable. HyperNode: 4/8 hyperNodes available: tier-4 0/1 (1 networkTopology); region 0/1 (1 networkTopology); zone 0/2 (2 networkTopology); rack 4/4; subJob default/k11g: 0/8 hyperNodes available (minResource: cpu 0.00, memory 0.00, pods 2.00, vc015.volcano.sh/slot 8000.00): tier-4 0/1 (1 networkTopology); region 0/1 (1 networkTopology); zone 0/2 (2 networkTopology); rack 0/4 (3 networkTopology, 1 minResource); Search: no placement exists, rack: 4 skipped by resources
  ```

  and one `Unschedulable` event of the PodGroup has the same text. `preempt`, job `k11p`: `… 2 Pipelined, 2
  minAvailable. HyperNode: 0/8 hyperNodes available (minResource: …): …; Search: no placement exists, no hyperNode is
  available`. For each job 2 of its 6 distinct messages (2 conditions, 4 events) count Pipelined tasks and hold
  `Search: no placement exists`; the sessions after (the job waits 12 s for the victims) report `2 Pipelined` without
  the part. With the scheduler before P5 (`preempt-before`) no message holds the part. The job is preempted for in its
  first session, so there is no message with the part and without Pipelined tasks.
- **K15 at `9b972fccd`** (rehearsal), writes of the PodGroup of the job behind (c14b) in 21 sessions of an unchanged
  cluster, without → with the argument: tie, rank, fit 0 → 13; tie, rank 0 → 13; every argument 0 → 13 (c14a changed
  its rack 12 times, the sequence `101101001101001000011` in every configuration with the tie-break; summaries of
  c14b `BABBABAABBABAABAAAABB`); rank with ties at random 0 → 15 (14 changes); with the cache 0 → 0 (the cache left
  c14b out in all 21 sessions; 2 → 2 writes since its creation). The pods of c14b were not written in those sessions
  in any configuration.
- **The backfill case** (job with a launcher): run only at `a3f12ac8e` (short hold): the condition of `cbf` in
  `on-fit` was `2/3 tasks in gang unschedulable: pod group is not ready, 1 Allocated, 2 Pending, 3 minAvailable;
  Pending: 2 Unschedulable. HyperNode: …; rack 4/4; Search: no placement found, rack: 3 failed verification, 1
  skipped by resources; Node: cbf-p-0: In hyperNode rack-3: …`, and the same without `Search:` in `before`. It was
  **not** run at `9b972fccd` (the scenario did not exist) nor at `8f3f6bd99` (no run): that `8f3f6bd99` hides the part
  for this job is the implementer's test result (`p5-implementer-report.md` §12.4), not an observation of mine.
- K11 at `a3f12ac8e` in the short hold: no message counts Pipelined tasks and holds `Search:` (0 of 4 each).

## Assumptions I made (recorded as the brief asks)

1. `on` = tie-break + rank-verify + the argument; `on-random` = rank-verify + the argument without the tie-break
   (the brief lists both "rank-verify + the argument" and "without the tie-break").
2. A configuration with the argument is compared with the scheduler **before P5** with the same other arguments
   (`before`, `before-rank`, `before-all`, `before-cache`, `before-v3`), not with the P5 image without the argument;
   `off` = `before` is checked on the main argument set. `on-random` is compared with `before-rank` (texts do not
   depend on ties; the write counts of the job that waits do, and are reported).
3. Cache gate: `--feature-gates=UnschedulableJobCache=true --unschedulable-job-cache-max-skip-duration=5m` (the
   default duration; `kind/p4` and `kind/p9` used 2m and 1m). With 5m no record expires inside a scenario, so what is
   compared does not depend on when one expires.
4. K11 with `preempt`: that action leaves out jobs with network topology, so the preemptor is a job with SubGroups
   and no network topology whose `minResources` exceed what is free (summary `no placement exists, no hyperNode is
   available`); with `gangpreempt` it is a job hard in a rack.
5. "≥ 20 scheduling periods" = 20 whole sessions or more between two marks in the scheduler log (21 here); writes are
   counted by a watch (`kubectl get --watch`) from before the jobs are created, and `metadata.resourceVersion` of
   every PodGroup and pod is read before and after the sessions.
6. The neighbourhood of the harness numbers for K15 is taken as 4 to 16 PodGroup writes per 20 sessions.
7. A short hold cluster on `a3f12ac8e` before the complete run (16 minutes, scenario `launcher` and configuration
   `preempt`; not a complete run) — the scenario had never run on a cluster.

## What could not be done on Kind / limits

- 8 workers, 4 racks: no scale. W1's constructed worst case (64 racks, 20 jobs: ×7 PodGroup updates) is not
  reproduced; K4 shows the mechanism for one rack and the eight pending jobs.
- `reclaim` as the later action (K11 covers `gangpreempt` and `preempt`; `backfill` is covered by the scenario
  `launcher`).
- N11 of the second review pass (more than 8 tiers, or more than 512 bytes: the widest tiers counted in front): no
  scenario has more than 5 tiers, and the longest summary is 126 bytes. Counts `not selected` / `not evaluated` in a
  summary (error paths) do not occur.
- Records of the unschedulable job cache that expire (assumption 3).
- The time of the allocate action is not measured (the coordinator's benchmark campaign).
- The event recorder stops counting a PodGroup's `Unschedulable` event at 25 (its rate limit per object), so "the
  count grows" is checked as "one event object, count ≥ 2".
- No run on a cluster was made at `8f3f6bd99`; the launcher case was run only at `a3f12ac8e` (short hold and the
  complete run), not at `9b972fccd` or `8f3f6bd99`.

## Cleanup

By the run itself (`results-p5/cleanup.txt`, written by the trap of `verify.sh`):

```text
cleanup at 2026-12-01T00:05:46Z, exit status of the run 0
kind get clusters: No kind clusters found.
Kind nodes on the host: 0
docker images | grep dev-015-p5:
unmodified images still there: vc-scheduler vc-controller-manager vc-webhook-manager
records of the Docker build cache that the builds of this run added: 12; still there after the cleanup: 0
kubeconfig <workspace>/.015-p5-kind-scratch/kube/vc-015-p5.kubeconfig: removed
temporary directory <workspace>/.015-p5-kind-scratch/tmp: removed
kubectl followers (logs -f, --watch) on the host: 0
root file system at the end: 504G, 205G used, 274G available, 43%
```

By me after the report: the two detached worktrees (`git worktree remove`; no `git worktree prune`) and the scratch
directory `<workspace>/.015-p5-kind-scratch/` are removed; no Kind cluster, no `dev-015-p5*` image, no background
process of mine is left. The unmodified images `volcanosh/vc-scheduler|vc-controller-manager|vc-webhook-manager:2006640ed…`
and `busybox:1.36` are untouched. The earlier holds and the rehearsal cleaned up in the same way; after the rehearsal
two build-cache records of its builds (`[builder 6/7] ADD . volcano`, 59 MB each) were left and I pruned them by id.
One thing I cannot account for: the build cache of the host had 260 records before my first build and 257 after the
first cleanup (60 MB less) — three records that were not in my list went with mine, or BuildKit collected them.

Nothing was committed, pushed or tagged in the volcano repository; no file outside `kind/p5/`, this report and my
scratch directory was written; `kind/common`, `kind/p4`, `kind/p6`, `kind/p7`, `kind/p9`, `PROPOSAL_COMMIT.md` and the
worktrees `volcano-015*` were not touched.

## Files

| Path (under T) | What |
| --- | --- |
| `kind/p5/verify.sh` | the one command; header lists the configurations |
| `kind/p5/run.sh`, `lib.sh`, `toggle.sh` | scenarios, helpers, the ConfigMap switch and the rollback |
| `kind/p5/compare.sh`, `expect.env` | expectations and checks; the four expectations that depend on the commit |
| `kind/p5/selftest/` | dry test without a cluster (`selftest.sh`, `last-run.txt`), the model (records of the rehearsal), `report-tables.sh` (prints the tables of this report from the records) |
| `kind/p5/results-p5/` | **the evidence**: `compare.txt`, `commits.txt`, `plan.txt`, `cluster-up.log`, `cleanup.txt`, `scripts-during-the-run.sha256`, one directory and one log per configuration |
| `kind/p5/results-p5.console.log`, `results-p5.sha256` | console output of the run; sha256 of the 885 files of `results-p5/` |
| `kind/p5/results-p5-rehearsal-9b972fccd-not-evidence/`, `results-p5-dev1-20261130-not-evidence/`, `results-p5-dev2-a3f12ac8e-not-evidence/` | earlier runs, not evidence |
| `kind/p5/manifests/` | the manifests the scenarios applied (last configuration that wrote them) |
| `kind/p5/PROGRESS.md` | running notes |
