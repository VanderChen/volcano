## Scheduler Monitoring

## Introduction
Currently users can leverage controller logs and job events to monitor scheduler. While useful for debugging, none of these options is particularly practical for monitoring volcano behaviour over time. There's also requirement like to monitor volcano in one view to resolve critical performance issue in time [#427](https://github.com/kubernetes-sigs/kube-batch/issues/427).

This document describes metrics we want to add into volcano to better monitor performance.

## Metrics
In order to support metrics, volcano needs to expose a metrics endpoint which can provide golang process metrics like number of goroutines, gc duration, cpu and memory usage, etc as well as volcano custom metrics related to time taken by plugins or actions.

All the metrics are prefixed with `volcano_`.

### volcano execution
This metrics track execution of plugins and actions of volcano loop.

| **Metric Name**                           | **Metric Type** | **Labels**                                                                                | **Description**                                                                |
|-------------------------------------------|-----------------|-------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------|
| `e2e_scheduling_latency_milliseconds`     | Histogram       | None                                                                                      | Duration of a single scheduling session execution in milliseconds. It covers the entire cycle from session open, action executions to session close. |
| `open_session_duration_milliseconds`      | Histogram       | None                                                                                      | Duration of opening a scheduling session in milliseconds, including cache snapshot, session initialization and plugin OnSessionOpen. |
| `e2e_job_scheduling_latency_milliseconds` | Histogram       | None                                                                                      | End-to-end job scheduling latency in milliseconds (per-job duration from creation to last task assumed). The `allocate` action adds one sample for every pod that a trial places, also in trials that are discarded, so the number of samples of a job depends on how many HyperNodes it is tried in (allocate arguments `hyperNodeRankVerifyEnable`, `subGroupJobRankVerifyEnable` and `hyperNodeFitBoundEnable`) |
| `e2e_job_scheduling_duration`             | Gauge           | `job_name`=&lt;job_name&gt;, `queue`=&lt;queue&gt;, `job_namespace`=&lt;job_namespace&gt; | Per-job duration from job creation to last task assumed in scheduler cache, in milliseconds. Set for every pod that a trial of the `allocate` action places, also in trials that are discarded |
| `e2e_job_scheduling_start_time`           | Gauge           | `job_name`=&lt;job_name&gt;, `queue`=&lt;queue&gt;, `job_namespace`=&lt;job_namespace&gt; | End-to-end job scheduling start time                                           |
| `e2e_job_scheduling_last_time`            | Gauge           | `job_name`=&lt;job_name&gt;, `queue`=&lt;queue&gt;, `job_namespace`=&lt;job_namespace&gt; | Time at which a pod of the job was last placed. Set for every pod that a trial of the `allocate` action places, also in trials that are discarded |
| `plugin_scheduling_latency_milliseconds`  | Histogram       | `plugin`=&lt;plugin_name&gt;, `OnSession`=&lt;OnSession&gt;                               | Plugin scheduling latency in milliseconds                                      |
| `action_scheduling_latency_milliseconds`  | Histogram       | `action`=&lt;action_name&gt;                                                              | Action scheduling latency in milliseconds                                      |
| `task_scheduling_latency_milliseconds`    | HistogramVector | `stage`=&lt;stage&gt;                                                                      | Task scheduling latency from creation to various stages in milliseconds        |
| `scheduling_stage_duration_milliseconds`  | HistogramVector | `stage`=&lt;stage&gt;                                                                      | Duration of per-task scheduling stages (Predicate, Scoring, PreBind, Bind) in milliseconds |

### volcano operations
This metrics describe internal state of volcano.

| **Metric Name**                        | **Metric Type** | **Labels**                                                        | **Description**                               |
|----------------------------------------|-----------------|-------------------------------------------------------------------|-----------------------------------------------|
| `pod_preemption_victims`               | Gauge           | None                                                              | The number of selected preemption victims     |
| `total_preemption_attempts`            | Counter         | None                                                              | Total preemption attempts in the cluster      |
| `eviction_transactions_total`          | Counter         | `action`=&lt;`preempt`\|`reclaim`\|`gangpreempt`\|`gangreclaim`&gt; | Scheduler commit batches with one or more per-Pod eviction decisions; counted once per batch regardless of victim count; not a Pod/PodGroup count and does not report Pod deletion outcomes |
| `subjob_order_retry_candidates_total` | Counter         | `end_reason`=&lt;`succeeded`\|`front_subgroup_unplaced`\|`nothing_blocked`\|`promoted_subgroup_blocked_again`\|`step_bound`\|`same_usable_nodes`\|`capacity_short`\|`count_short`&gt; | Candidate HyperNodes in which the search found no room for a SubGroup of a job after another one, counted when the search found no HyperNode for the job (allocate argument `subJobOrderRetryEnable`), by how the retry with other orders of the SubGroups ended there, or why the candidate was not tried again; the retry can end without a trial |
| `subjob_order_retry_trials_total`     | Counter         | None                                                              | Trials of a job in a candidate HyperNode that the retry with other orders of its SubGroups made. Exported with the value 0 from the start of the scheduler, also when `subJobOrderRetryEnable` is off |
| `hypernode_search_decisions_total`    | Counter         | `unit`=&lt;`job`\|`subjob`&gt;, `result`=&lt;`placed`\|`not_found`\|`no_placement`&gt; | Searches of a job or a SubGroup for a HyperNode that the decision record of the allocate action recorded (argument `hyperNodeDecisionRecordEnable`), by how they ended: a candidate was selected; none was selected and the unit was tried in one at least; none was selected and none was tried, every one being removed before the search or skipped by resources. Only jobs that are placed by HyperNode are searched (network topology, SubGroups, PodGroup anti-affinity). A SubGroup is searched once in every trial of its job, and not when it is placed on the nodes a preemption nominated it to. A job that waits for resources that are being released counts as `placed` in every session it waits in. The series of the five metrics appear for a unit with its first search after the argument takes effect, all at once, the results that did not occur yet with the value 0, and stay at their last values after the argument is unset, until the scheduler restarts |
| `hypernode_search_candidates`         | Histogram       | `unit`=&lt;`job`\|`subjob`&gt;                                      | Candidate HyperNodes of one search, after the HyperNodes that were removed before the candidates were ranked |
| `hypernode_search_trials`             | Histogram       | `unit`=&lt;`job`\|`subjob`&gt;                                      | Trials in candidate HyperNodes that one search made: for a SubGroup those in which its pods were tried on nodes, for a job those in which a SubGroup was tried, the second trial of a HyperNode in which the job waits and the trials of the retry with other orders included |
| `hypernode_search_candidates_left_out` | Histogram      | `unit`=&lt;`job`\|`subjob`&gt;                                      | Candidate HyperNodes that one search skipped without a trial because their free resources cannot hold the unit |
| `hypernode_search_winner_rank`        | Histogram       | `unit`=&lt;`job`\|`subjob`&gt;                                      | Rank of the HyperNode that a search selected among its candidates, 1 being the first one tried; not observed when the candidates of the tier were not ranked or when the retry with other orders selected the HyperNode |
| `unschedule_task_count`                | Gauge           | `job_id`=&lt;job_id&gt;                                           | The number of tasks failed to schedule        |
| `unschedule_job_counts`                | Gauge           | None                                                              | The number of jobs could not be scheduled     |
| `queue_allocated_milli_cpu`            | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Allocated CPU count for one queue             |
| `queue_allocated_memory_bytes`         | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Allocated memory for one queue                |
| `queue_allocated_scalar_resources`     | Gauge           | `queue_name`=&lt;queue_name&gt;, `resource`=&lt;resource_name&gt; | Allocated scalar resource for one queue       |
| `queue_request_milli_cpu`              | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Requested CPU count for one queue             |
| `queue_request_memory_bytes`           | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Requested memory for one queue                |
| `queue_request_scalar_resources`       | Gauge           | `queue_name`=&lt;queue_name&gt;, `resource`=&lt;resource_name&gt; | Requested scalar resource for one queue       |
| `queue_deserved_milli_cpu`             | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Deserved CPU count for one queue              |
| `queue_deserved_memory_bytes`          | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Deserved memory for one queue                 |
| `queue_deserved_scalar_resources`      | Gauge           | `queue_name`=&lt;queue_name&gt;,                                  | Deserved scalar resource for one queue        |
| `queue_capacity_mill_cpu`              | Gauge           | `queue_name`=&lt;queue_name&gt;,                                  | CPU count capacity for one queue              |
| `queue_capacity_memory_bytes`          | Gauge           | `queue_name`=&lt;queue_name&gt;,                                  | memory capacity for one queue                 |
| `queue_capacity_scalar_resources`      | Gauge           | `queue_name`=&lt;queue_name&gt;, `resource`=&lt;resource_name&gt; | Scalar resource capacity for one queue        |
| `queue_real_capacity_mill_cpu`         | Gauge           | `queue_name`=&lt;queue_name&gt;,                                  | CPU count real capacity for one queue         |
| `queue_real_capacity_memory_bytes`     | Gauge           | `queue_name`=&lt;queue_name&gt;,                                  | Memory real capacity for one queue            |
| `queue_real_capacity_scalar_resources` | Gauge           | `queue_name`=&lt;queue_name&gt;, `resource`=&lt;resource_name&gt; | Scalar resource real capacity for one queue   |
| `queue_inqueue_milli_cpu`              | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Inqueue CPU for admitted but not yet running jobs in one queue              |
| `queue_inqueue_memory_bytes`           | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Inqueue memory for admitted but not yet running jobs in one queue           |
| `queue_inqueue_scalar_resources`       | Gauge           | `queue_name`=&lt;queue_name&gt;, `resource`=&lt;resource_name&gt; | Inqueue scalar resources for admitted but not yet running jobs in one queue |
| `queue_share`                          | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Share for one queue                           |
| `queue_weight`                         | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Weight for one queue                          |
| `queue_overused`                       | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | Whether one queue is overused                 |
| `queue_pod_group_inqueue_count`        | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | The number of Inqueue PodGroups in this queue |
| `queue_pod_group_pending_count`        | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | The number of Pending PodGroups in this queue |
| `queue_pod_group_running_count`        | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | The number of Running PodGroups in this queue |
| `queue_pod_group_unknown_count`        | Gauge           | `queue_name`=&lt;queue_name&gt;                                   | The number of Unknown PodGroups in this queue |
| `queue_session_start_task_count`       | Gauge           | `queue_name`=&lt;queue_name&gt;, `status`=&lt;status&gt;           | Number of tasks by status in jobs directly assigned to this queue at the beginning of the latest scheduling session |
| `namespace_share`                      | Gauge           | `namespace_name`=&lt;namespace_name&gt;, `queue`=&lt;queue&gt;, `resource`=&lt;resource_name&gt; | Share for one namespace in one queue, for one resource |
| `namespace_weight`                     | Gauge           | `namespace_name`=&lt;namespace_name&gt;                           | Weight for one namespace                      |
| `namespace_decayed_usage`              | Gauge           | `namespace_name`=&lt;namespace_name&gt;, `queue`=&lt;queue&gt;, `resource`=&lt;resource_name&gt; | Decayed cumulative resource-seconds usage for one namespace in one queue (fairshare plugin) |
| `job_share`                            | Gauge           | `job_id`=&lt;job_id&gt;, `job_ns`=&lt;job_ns&gt;                  | Share for one job                             |
| `job_retry_counts`                     | Counter         | `job_id`=&lt;job_id&gt;                                           | The number of retry counts for one job        |
| `job_completed_phase_count`            | Counter         | `job_name`=&lt;job_name&gt; `queue_name`=&lt;queue_name&gt;       | The number of job completed phase             |
| `job_failed_phase_count`               | Counter         | `job_name`=&lt;job_name&gt; `queue_name`=&lt;queue_name&gt;       | The number of job failed phase                |

### volcano agent scheduler related metrics

| **Metric Name**                           | **Metric Type** | **Labels**                                                                                | **Description**                                                                |
|-------------------------------------------|-----------------|-------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------|
| `worker_scheduling_cycle_duration_milliseconds` | Histogram | None | Duration of a single scheduling cycle execution in agent worker. |
| `update_snapshot_duration_milliseconds` | Histogram | None | Duration of updating the scheduling snapshot from cache in agent worker. |
| `task_scheduling_latency_milliseconds`    | HistogramVector | `stage`=&lt;stage&gt;                                                                      | Task scheduling latency from creation to various stages in milliseconds        |

### volcano controller-manager related metrics

| **Metric Name**                                      | **Metric Type** | **Labels**                                                                                | **Description**                                                                              |
|------------------------------------------------------|-----------------|-------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------|
| `controller_job_to_pod_creation_latency_milliseconds` | Histogram      | None                                                                                      | Latency from VCJob creation to pod created in milliseconds                                   |

The existing `queue_pod_group_*_count` metrics also use the canonical
`queue_name` for NamespaceQueues. NamespaceQueue metric series are removed
when the corresponding NamespaceQueue is deleted.

### volcano Liveness
Healthcheck last time of volcano activity and timeout
