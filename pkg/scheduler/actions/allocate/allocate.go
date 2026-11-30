/*
 Copyright 2021 The Volcano Authors.

 Licensed under the Apache License, Version 2.0 (the "License");
 you may not use this file except in compliance with the License.
 You may obtain a copy of the License at

     http://www.apache.org/licenses/LICENSE-2.0

 Unless required by applicable law or agreed to in writing, software
 distributed under the License is distributed on an "AS IS" BASIS,
 WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 See the License for the specific language governing permissions and
 limitations under the License.
*/

package allocate

import (
	"fmt"
	"math"
	"slices"
	"time"

	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/klog/v2"

	"volcano.sh/apis/pkg/apis/scheduling"
	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/cmd/scheduler/app/options"
	"volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/metrics"
	"volcano.sh/volcano/pkg/scheduler/plugins/util/resourcefit"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/util"
	commonutil "volcano.sh/volcano/pkg/util"
)

type allocateContext struct {
	queuesNominated      *util.PriorityQueue                 // queue of *api.QueueInfo for jobs with NominatedHyperNode
	queuesRegular        *util.PriorityQueue                 // queue of *api.QueueInfo for jobs without NominatedHyperNode
	jobsByQueueNominated map[api.QueueID]*util.PriorityQueue // queue of *api.JobInfo for jobs with NominatedHyperNode
	jobsByQueueRegular   map[api.QueueID]*util.PriorityQueue // queue of *api.JobInfo for jobs without NominatedHyperNode
	jobWorksheet         map[api.JobID]*JobWorksheet
	tasksNoHardTopology  map[api.JobID]*util.PriorityQueue // queue of *api.TaskInfo, job without any hard network topology policy use this queue
}

func hasNominatedHyperNode(job *api.JobInfo) bool {
	if job == nil {
		return false
	}
	for _, subJob := range job.SubJobs {
		if subJob != nil && subJob.NominatedHyperNode != "" {
			return true
		}
	}
	return false
}

type JobWorksheet struct {
	subJobs          *util.PriorityQueue // queue of *api.SubJobInfo
	subJobWorksheets map[api.SubJobID]*SubJobWorksheet
}

func (w *JobWorksheet) ShallowCopyFrom(another *JobWorksheet) {
	if another == nil {
		return
	}
	w.subJobs = another.subJobs
	w.subJobWorksheets = another.subJobWorksheets
}

func (w *JobWorksheet) Empty() bool {
	return w.subJobs == nil || w.subJobs.Empty()
}

func (w *JobWorksheet) Clone() *JobWorksheet {
	subJobWorksheets := make(map[api.SubJobID]*SubJobWorksheet)
	for subJobID, tasks := range w.subJobWorksheets {
		subJobWorksheets[subJobID] = tasks.Clone()
	}
	return &JobWorksheet{
		subJobs:          w.subJobs.Clone(),
		subJobWorksheets: subJobWorksheets,
	}
}

type SubJobWorksheet struct {
	tasks *util.PriorityQueue // queue of *api.TaskInfo
	// demand is what the tasks ask of nodes, counted when the fit bound needs
	// it and kept by clones, which hold the same tasks. Tasks only leave a
	// worksheet, in the order of the queue, so a demand that was counted from
	// as many tasks as the worksheet holds is the demand of its tasks; fitDemand
	// counts again otherwise.
	demand *fitDemand
}

func (w *SubJobWorksheet) ShallowCopyFrom(another *SubJobWorksheet) {
	if another == nil {
		return
	}
	w.tasks = another.tasks
	w.demand = another.demand
}

func (w *SubJobWorksheet) Empty() bool {
	return w.tasks == nil || w.tasks.Empty()
}

func (w *SubJobWorksheet) Clone() *SubJobWorksheet {
	return &SubJobWorksheet{
		tasks:  w.tasks.Clone(),
		demand: w.demand,
	}
}

type queueNodeCacheKey struct {
	queueID   api.QueueID
	hyperNode string
}

// searchOptions are the arguments that select how the action searches for
// HyperNodes and nodes. Every option is off unless the configuration turns it on.
type searchOptions struct {
	// deterministicTieBreak chooses between equally scored HyperNodes or nodes
	// by their tie key instead of at random.
	deterministicTieBreak bool
	// rankVerify ranks the candidate HyperNodes of a subJob, and of a job
	// without SubGroup policy, before trying them, tries them in rank order and
	// keeps the first trial that works, instead of trying all of them and
	// replaying the best one.
	rankVerify bool
	// fitBound leaves out, without trying, the candidate HyperNodes whose
	// resources cannot hold the tasks a subJob needs placed.
	fitBound bool
	// subGroupJobRank ranks the candidate HyperNodes of a job with SubGroup
	// policy as well, by the scores its subJobs give the candidate itself,
	// tries them in rank order and keeps the first trial that works. It is on
	// only together with rankVerify.
	subGroupJobRank bool
	// queueNodeFilter compares the candidate HyperNodes by the nodes the queue
	// of the job can use, which a trial places tasks on, instead of by all
	// their nodes: for the check of the total resources, for the fit bound
	// and for the scores. A candidate of which the queue can use no node is
	// not tried.
	queueNodeFilter bool
	// orderRetry tries a job again that the search found no HyperNode for, in
	// the candidates in which a subJob could not be placed after another one
	// was, with other orders of its subJobs (see order_retry.go).
	orderRetry bool
	// decisionRecord records what the searches decided about every candidate
	// HyperNode, reports it for a job that is not placed, counts it in
	// metrics and logs it (see decision_record.go). It is on only together
	// with rankVerify.
	decisionRecord bool
}

type Action struct {
	session    *framework.Session
	queueNodes map[queueNodeCacheKey][]*api.NodeInfo
	// configured flag for error cache
	enablePredicateErrorCache bool
	options                   searchOptions
	// subGroupJobRankIgnored tells that the configuration of the last session
	// asked for subGroupJobRank without rankVerify, and decisionRecordIgnored
	// that it asked for decisionRecord without it.
	subGroupJobRankIgnored bool
	decisionRecordIgnored  bool
	// tieRounds is kept across sessions while deterministicTieBreak is on.
	tieRounds tieRounds
	// leftOut holds, while a job is searched with the fit bound, the tasks
	// of the units that had candidate HyperNodes left out without a trial.
	leftOut leftOutTasks
	// view is the node view of the job that is being searched for. Read it
	// through nodeViewFor.
	view *nodeView
	// podKeys are the label keys and annotation keys of pods that are read
	// in the session, collected for its first retry with other orders of the
	// subJobs. Read them through keysRead.
	podKeys *podKeysRead
	// decisions is the decision record of the session, which Execute builds
	// anew. It is nil unless decisionRecord is on.
	decisions *decisionRecords

	recorder *Recorder
}

func New() *Action {
	return &Action{
		enablePredicateErrorCache: true, // default to enable it
	}
}

func (alloc *Action) Name() string {
	return "allocate"
}

func (alloc *Action) Initialize() {}

func (alloc *Action) parseArguments(ssn *framework.Session) {
	arguments := framework.GetArgOfActionFromConf(ssn.Configurations, alloc.Name())
	arguments.GetBool(&alloc.enablePredicateErrorCache, conf.EnablePredicateErrCacheKey)

	// The action lives as long as the scheduler while the configuration can be
	// reloaded, so an option whose key was removed must return to its default.
	options := searchOptions{}
	arguments.GetBool(&options.deterministicTieBreak, conf.EnableDeterministicTieBreakKey)
	arguments.GetBool(&options.rankVerify, conf.EnableHyperNodeRankVerifyKey)
	arguments.GetBool(&options.fitBound, conf.EnableHyperNodeFitBoundKey)
	arguments.GetBool(&options.subGroupJobRank, conf.EnableSubGroupJobRankVerifyKey)
	// A job with SubGroup policy is ranked by the search that ranks its
	// subJobs. Without that search the option is off: turning the other one on
	// would change more than was asked for. The warning is logged when the
	// configuration begins to ask for the option alone, not in every session.
	ignored := options.subGroupJobRank && !options.rankVerify
	if ignored {
		options.subGroupJobRank = false
		if !alloc.subGroupJobRankIgnored {
			klog.Warningf("Argument %s of action %s is ignored: it needs %s, which is off",
				conf.EnableSubGroupJobRankVerifyKey, alloc.Name(), conf.EnableHyperNodeRankVerifyKey)
		}
	}
	alloc.subGroupJobRankIgnored = ignored
	arguments.GetBool(&options.queueNodeFilter, conf.EnableHyperNodeQueueNodeFilterKey)
	arguments.GetBool(&options.orderRetry, conf.EnableSubJobOrderRetryKey)
	arguments.GetBool(&options.decisionRecord, conf.EnableHyperNodeDecisionRecordKey)
	// The record is a by-product of the search that ranks the candidates and
	// tries them in rank order. Without that search the option is off, and
	// the warning is logged as for subGroupJobRank.
	ignored = options.decisionRecord && !options.rankVerify
	if ignored {
		options.decisionRecord = false
		if !alloc.decisionRecordIgnored {
			klog.Warningf("Argument %s of action %s is ignored: it needs %s, which is off",
				conf.EnableHyperNodeDecisionRecordKey, alloc.Name(), conf.EnableHyperNodeRankVerifyKey)
		}
	}
	alloc.decisionRecordIgnored = ignored
	if options != alloc.options {
		klog.V(3).InfoS("Search options of the allocate action changed",
			"deterministicTieBreak", options.deterministicTieBreak, "hyperNodeRankVerify", options.rankVerify,
			"hyperNodeFitBound", options.fitBound, "subGroupJobRankVerify", options.subGroupJobRank,
			"hyperNodeQueueNodeFilter", options.queueNodeFilter, "subJobOrderRetry", options.orderRetry,
			"hyperNodeDecisionRecord", options.decisionRecord)
	}
	alloc.options = options
}

func (alloc *Action) Execute(ssn *framework.Session) {
	klog.V(5).Infof("Enter Allocate ...")
	defer klog.V(5).Infof("Leaving Allocate ...")

	alloc.parseArguments(ssn)

	// the allocation for pod may have many stages
	// 1. pick a queue named Q (using ssn.QueueOrderFn)
	// 2. pick a job named J from Q (using ssn.JobOrderFn)
	// 3. pick a task T from J (using ssn.TaskOrderFn)
	// 4. use predicateFn to filter out node that T can not be allocated on.
	// 5. use ssn.NodeOrderFn to judge the best node and assign it to T

	alloc.session = ssn
	alloc.queueNodes = make(map[queueNodeCacheKey][]*api.NodeInfo)
	defer func() { alloc.queueNodes, alloc.leftOut, alloc.view, alloc.podKeys = nil, leftOutTasks{}, nil, nil }()
	alloc.resetTieRounds()
	logHyperNodeTiers(ssn)
	alloc.recorder = NewRecorder()
	alloc.decisions = alloc.newDecisionRecords()
	actx := alloc.buildAllocateContext()
	klog.V(3).Infof("Try to allocate resource: %d Queues with nominated jobs, %d Queues with regular jobs",
		actx.queuesNominated.Len(), actx.queuesRegular.Len())

	alloc.allocateResources(actx)
}

// resetTieRounds keeps the tie rounds of the jobs that still exist while
// deterministicTieBreak is on, and drops all of them when it is off, so that
// turning the option on again starts every job at round zero.
func (alloc *Action) resetTieRounds() {
	if !alloc.options.deterministicTieBreak {
		alloc.tieRounds = nil
		return
	}
	if alloc.tieRounds == nil {
		alloc.tieRounds = tieRounds{}
	}
	alloc.tieRounds.prune(alloc.session.Jobs)
}

func (alloc *Action) buildAllocateContext() *allocateContext {
	ssn := alloc.session

	actx := &allocateContext{
		queuesNominated:      util.NewPriorityQueue(ssn.QueueOrderFn), // queues sort queues by QueueOrderFn.
		queuesRegular:        util.NewPriorityQueue(ssn.QueueOrderFn),
		jobsByQueueNominated: make(map[api.QueueID]*util.PriorityQueue),
		jobsByQueueRegular:   make(map[api.QueueID]*util.PriorityQueue),
		jobWorksheet:         make(map[api.JobID]*JobWorksheet),
		tasksNoHardTopology:  make(map[api.JobID]*util.PriorityQueue),
	}

	for _, job := range ssn.Jobs {
		// If not config enqueue action, change Pending pg into Inqueue state to avoid blocking job scheduling.
		if job.IsPending() {
			if conf.EnabledActionMap["enqueue"] {
				klog.V(4).Infof("Job <%s/%s> Queue <%s> skip allocate, reason: job status is pending.",
					job.Namespace, job.Name, job.Queue)
				continue
			} else {
				klog.V(4).Infof("Job <%s/%s> Queue <%s> status update from pending to inqueue, reason: no enqueue action is configured.",
					job.Namespace, job.Name, job.Queue)
				job.PodGroup.Status.Phase = scheduling.PodGroupInqueue
			}
		}

		if vr := ssn.JobValid(job); vr != nil && !vr.Pass {
			klog.V(4).Infof("Job <%s/%s> Queue <%s> skip allocate, reason: %v, message %v", job.Namespace, job.Name, job.Queue, vr.Reason, vr.Message)
			continue
		}

		if job.Skip.Allocate {
			metrics.RegisterUnschedulableJobCacheSkip(job.Namespace, job.Name, alloc.Name())
			klog.V(4).Infof("Job <%s/%s> Queue <%s> skip allocate, reason: suppressed by unschedulable-job cache",
				job.Namespace, job.Name, job.Queue)
			continue
		}
		if len(job.Skip.Tasks) > 0 {
			metrics.RegisterUnschedulableJobCacheSkip(job.Namespace, job.Name, alloc.Name())
		}

		if _, found := ssn.Queues[job.Queue]; !found {
			klog.Warningf("Skip adding Job <%s/%s> because its queue %s is not found",
				job.Namespace, job.Name, job.Queue)
			continue
		}

		if !ssn.HyperNodesReadyToSchedule && job.RequiresHyperNodeTopology() {
			klog.V(4).Infof("Job <%s/%s> Queue <%s> skip allocate, reason: hyperNodes are not ready for scheduling",
				job.Namespace, job.Name, job.Queue)
			continue
		}

		worksheet := alloc.organizeJobWorksheet(job)
		if worksheet.Empty() {
			continue
		}

		// jobs with NominatedHyperNode go into the nominated phase; everything else into the regular phase.
		queues, jobsByQueue := actx.queuesRegular, actx.jobsByQueueRegular
		phase := "regular"
		if hasNominatedHyperNode(job) {
			queues, jobsByQueue = actx.queuesNominated, actx.jobsByQueueNominated
			phase = "nominated"
			// allocateFromNomination either redeems the pin and clears it post-commit
			// or invalidates it on a validate/predicate miss; both paths must reach
			// SchedulerCache, otherwise the stale NominatedHyperNode is retried next
			// cycle.
			ssn.MarkJobDirty(job.UID)
		}
		if _, found := jobsByQueue[job.Queue]; !found {
			jobsByQueue[job.Queue] = util.NewPriorityQueue(ssn.JobOrderFn)
			queues.Push(ssn.Queues[job.Queue])
		}

		klog.V(4).Infof("Added Job <%s/%s> into Queue <%s> in %s phase", job.Namespace, job.Name, job.Queue, phase)
		jobsByQueue[job.Queue].Push(job)
		actx.jobWorksheet[job.UID] = worksheet

		// Jobs that do not need HyperNode-level allocation use actx.tasksNoHardTopology.
		if !job.RequiresHyperNodeAllocate() {
			if subJobWorksheet, exist := worksheet.subJobWorksheets[job.DefaultSubJobID()]; exist {
				actx.tasksNoHardTopology[job.UID] = subJobWorksheet.tasks
			}
		}
	}

	return actx
}

func (alloc *Action) organizeJobWorksheet(job *api.JobInfo) *JobWorksheet {
	ssn := alloc.session

	subJobs := make([]*api.SubJobInfo, 0, len(job.SubJobs))
	subJobCountMap := map[api.SubJobGID]int32{}
	for _, subJob := range job.SubJobs {
		if ssn.SubJobReady(job, subJob) {
			// Record the number of subJobs that have been satisfied in subGroupPolicy
			subJobCountMap[subJob.GID]++
		} else {
			// Filter out subJobs that are already ready.
			subJobs = append(subJobs, subJob)
		}
	}
	slices.SortFunc(subJobs, func(l, r *api.SubJobInfo) int {
		if !ssn.SubJobOrderFn(l, r) {
			return 1
		}
		return -1
	})
	// Find the smallest set of subJobs that meets the requirements for job execution.
	requireSubJobs := sets.Set[api.SubJobID]{}
	for _, subJob := range subJobs {
		if subJobCountMap[subJob.GID] < job.MinSubJobs[subJob.GID] {
			requireSubJobs.Insert(subJob.UID)
			subJobCountMap[subJob.GID]++
		}
	}
	jWorksheet := &JobWorksheet{
		subJobs: util.NewPriorityQueue(func(l, r interface{}) bool {
			lv := l.(*api.SubJobInfo)
			rv := r.(*api.SubJobInfo)

			lreq := requireSubJobs.Has(lv.UID)
			rreq := requireSubJobs.Has(rv.UID)
			if lreq != rreq {
				return lreq
			}
			return ssn.SubJobOrderFn(l, r)
		}),
		subJobWorksheets: make(map[api.SubJobID]*SubJobWorksheet),
	}

	for subJobID, subJob := range job.SubJobs {
		sjWorksheet := &SubJobWorksheet{
			tasks: util.NewPriorityQueue(ssn.TaskOrderFn),
		}

		for _, task := range subJob.TaskStatusIndex[api.Pending] {
			// Skip tasks the unschedulable-job cache has flagged as still failing.
			if job.Skip.SkipTask(task.UID) {
				klog.V(4).Infof("Task <%v/%v> skipped: suppressed by unschedulable-job cache.",
					task.Namespace, task.Name)
				continue
			}

			// Skip tasks with external (non-Volcano) scheduling gates
			// Allow Volcano-managed gates (they'll be handled by capacity plugin)
			if task.SchGated && !api.HasOnlyVolcanoSchedulingGate(task.Pod) {
				klog.V(4).Infof("Task <%v/%v> has external scheduling gate, skip it.",
					task.Namespace, task.Name)
				continue
			}

			// Leave tasks without ordinary requests or DRA claims to backfill.
			// DRA-only tasks still need device allocation and gang checks here.
			if !task.HasSchedulingResourceRequests() {
				klog.V(4).Infof("Task <%v/%v> has no resource requests or DRA claims, skip it.",
					task.Namespace, task.Name)
				continue
			}
			sjWorksheet.tasks.Push(task)
		}

		if !sjWorksheet.Empty() {
			jWorksheet.subJobs.Push(subJob)
			jWorksheet.subJobWorksheets[subJobID] = sjWorksheet
		}
	}

	return jWorksheet
}

func (alloc *Action) allocateResources(actx *allocateContext) {
	var nominatedCommitted bool
	if !actx.queuesNominated.Empty() {
		klog.V(3).InfoS("Allocating jobs with NominatedHyperNode",
			"queues", actx.queuesNominated.Len())
		nominatedCommitted = alloc.allocateResourcesForQueues(actx.queuesNominated, actx.jobsByQueueNominated, actx)
	}
	if !actx.queuesRegular.Empty() {
		klog.V(3).InfoS("Allocating jobs without NominatedHyperNode",
			"queues", actx.queuesRegular.Len())
		// Commits from the nominated phase may have changed queues' share/allocated state
		// re-heapify to force the regular phase to honor the current QueueOrderFn.
		if nominatedCommitted {
			actx.queuesRegular.Reheapify()
		}
		alloc.allocateResourcesForQueues(actx.queuesRegular, actx.jobsByQueueRegular, actx)
	}
}

// allocateResourcesForQueues allocates resources for jobs in the given queues and jobsByQueue.
// Called once for jobs with NominatedHyperNode and again for everything else.
// Returns true if at least one statement was committed.
func (alloc *Action) allocateResourcesForQueues(queues *util.PriorityQueue, jobsByQueue map[api.QueueID]*util.PriorityQueue, actx *allocateContext) bool {
	ssn := alloc.session
	var committed bool

	for {
		if queues.Empty() {
			break
		}

		queue := queues.Pop().(*api.QueueInfo)

		if ssn.Overused(queue) {
			klog.V(3).Infof("Queue <%s> is overused, ignore it.", queue.Name)
			continue
		}

		jobs, found := jobsByQueue[queue.UID]
		if !found || jobs.Empty() {
			klog.V(4).Infof("Can not find jobs for queue %s.", queue.Name)
			continue
		}

		job := jobs.Pop().(*api.JobInfo)
		// Every search for a job reads the nodes through a view of its own.
		alloc.view = alloc.newNodeView(job.UID)
		if alloc.options.deterministicTieBreak {
			alloc.tieRounds.begin(ssn.UID, job)
			klog.V(4).InfoS("Try to allocate resource for job with tie round", "job", job.UID, "tieRound", alloc.tieRounds.of(job.UID))
		}
		// Currently, both hard-mode network topology scheduling and subjob level scheduling use allocateForJob.
		// TODO: In the future, we may need to unify the logic of network topology-aware scheduling and normal scheduling.
		if job.RequiresHyperNodeAllocate() {
			jobWorksheet := actx.jobWorksheet[job.UID]

			klog.V(3).InfoS("Try to allocate resource for job contains hard topology or subjob policy", "queue", queue.Name, "job", job.UID,
				"allocatedHyperNode", job.AllocatedHyperNode, "subJobNum", jobWorksheet.subJobs.Len())
			stmt := alloc.allocateForJob(job, jobWorksheet, ssn.HyperNodes[framework.ClusterTopHyperNode])
			if stmt != nil && ssn.JobReady(job) { // do not commit stmt when job is pipelined
				stmt.Commit()
				committed = true
				ssn.MarkJobDirty(job.UID)
				alloc.recorder.UpdateDecisionToJob(job, ssn.HyperNodes)

				// There are still left tasks that need to be allocated when min available < replicas, put the job back
				if !jobWorksheet.Empty() {
					jobs.Push(job)
				}
			}
		} else {
			subJob, sjExist := job.SubJobs[job.DefaultSubJobID()]
			tasks, tasksExist := actx.tasksNoHardTopology[job.UID]
			if sjExist && tasksExist {
				klog.V(3).InfoS("Try to allocate resource", "queue", queue.Name, "job", job.UID,
					"nominatedHyperNode", subJob.NominatedHyperNode, "taskNum", tasks.Len())

				// Honor gangpreempt/gangreclaim's pin via the nomination fast path; fall back on miss.
				var stmt *framework.Statement
				if subJob.NominatedHyperNode != "" {
					sjWorksheet := actx.jobWorksheet[job.UID].subJobWorksheets[job.DefaultSubJobID()]
					if s, _, ok := alloc.allocateFromNomination(subJob, sjWorksheet, ssn.HyperNodes[framework.ClusterTopHyperNode]); ok {
						stmt = s
					}
				}
				if stmt == nil {
					stmt = alloc.allocateResourcesForTasks(subJob, tasks, framework.ClusterTopHyperNode)
				}

				if stmt != nil && ssn.JobReady(job) { // do not commit stmt when job is pipelined
					stmt.Commit()
					committed = true

					// Mirror recorder.UpdateDecisionToJob: clear the redeemed nomination.
					if subJob.NominatedHyperNode != "" {
						klog.V(3).InfoS("clear nominated hyperNode for committed subJob",
							"subJob", subJob.UID, "old", subJob.NominatedHyperNode)
						subJob.NominatedHyperNode = ""
					}

					// There are still left tasks that need to be allocated when min available < replicas, put the job back
					if tasks.Len() > 0 {
						jobs.Push(job)
					}
				}
			} else {
				klog.ErrorS(nil, "Can not find default subJob or tasks for job", "job", job.UID,
					"subJobExist", sjExist, "tasksExist", tasksExist)
			}
		}

		// Put back the queue to priority queue after job's resource allocating finished,
		// To ensure that the priority of the queue is calculated based on the latest resource allocation situation.
		queues.Push(queue)
	}

	return committed
}

func (alloc *Action) allocateForJob(job *api.JobInfo, jobWorksheet *JobWorksheet, hyperNodeToAllocate *api.HyperNodeInfo) (placed *framework.Statement) {
	ssn := alloc.session

	if jobWorksheet == nil || jobWorksheet.Empty() {
		klog.V(4).InfoS("Empty job worksheet", "job", job.UID)
		return nil
	}

	alloc.recorder.SnapshotSubJobStatus(job, jobWorksheet)
	if alloc.options.fitBound {
		// The trials work on clones of the worksheet, which keep what is
		// counted here instead of counting the tasks in every HyperNode.
		for _, subJobWorksheet := range jobWorksheet.subJobWorksheets {
			subJobWorksheet.fitDemand()
		}
	}

	alloc.leftOut = leftOutTasks{}
	var failedCandidateRejections []unschedulable.Rejection
	// retryNotes are noted only for the retry with other orders of the
	// subJobs, which a job without SubGroup policy has none of.
	var retryNotes *orderRetryNotes
	if alloc.notesForOrderRetry(job) {
		retryNotes = &orderRetryNotes{}
	}
	hyperNodeGradients, gradientStats := ssn.HyperNodeGradientForJobFn(job, hyperNodeToAllocate, api.PurposeAllocate)
	view := alloc.nodeViewFor(job.UID)
	hyperNodeGradients, gradientStats = view.withoutExcludedHyperNodes(hyperNodeGradients, gradientStats)
	hyperNodeGradients, resourceStats := view.filterGradientsByMinResource(
		hyperNodeGradients, job.GetMinResources(), job.AllocatedHyperNode,
	)
	alloc.noteLeftOutByMinResource(resourceStats, func() []api.TaskID {
		var tasks []api.TaskID
		for _, subJobWorksheet := range jobWorksheet.subJobWorksheets {
			tasks = append(tasks, subJobWorksheet.taskIDs()...)
		}
		return tasks
	})
	job.SetHyperNodeFitErrors(gradientStats, resourceStats, job.GetMinResources(),
		ssn.HyperNodesSetByTier, ssn.HyperNodeTierNameMap, ssn.HyperNodes)
	jobHyperNodeFitErrorBaseline := job.JobFitErrors
	alloc.beginJobDecision(job, hyperNodeGradients, gradientStats, resourceStats)
	defer func() { alloc.finishJobDecision(job, placed != nil) }()
	if len(hyperNodeGradients) == 0 {
		klog.V(3).InfoS("No hyperNode gradient for job", "job", job.UID, "fitError", job.JobFitErrors)
		return nil
	}
	klog.V(4).InfoS("HyperNode screening for job", "job", job.UID, "screeningSummary", job.JobFitErrors)
	// The score of a job with SubGroups in a candidate is known only after its
	// subJobs were placed there, so such a job is not ranked beforehand unless
	// the configuration asks for the rank by what the subJobs give the
	// candidate itself.
	defaultSubJob, hasDefaultSubJob := job.SubJobs[job.DefaultSubJobID()]
	rankJobCandidates := alloc.options.rankVerify && !job.ContainsSubJobPolicy() && hasDefaultSubJob
	rankSubGroupJobCandidates := alloc.options.subGroupJobRank && job.ContainsSubJobPolicy()
	// unfitLayers are the layers that were ranked: the job fits none of their
	// candidates, or the search would have ended there.
	var unfitLayers [][]*api.HyperNodeInfo
	for gradient, hyperNodes := range hyperNodeGradients {
		retryNotes.beginLayer(gradient)
		var ranked []rankedHyperNode
		var isRanked bool
		switch {
		case rankJobCandidates:
			ranked, isRanked = alloc.rankHyperNodesForJob(job, defaultSubJob, hyperNodes, unfitLayers)
		case rankSubGroupJobCandidates:
			ranked, isRanked = alloc.rankHyperNodesForSubGroupJob(job, jobWorksheet, hyperNodes)
		}
		// A layer that cannot be ranked is searched the way that tries all.
		if isRanked {
			// Only the rank of a single candidate of a job with SubGroup
			// policy carries no score.
			verdicts := alloc.decisions.layer(ranked, nil, rankJobCandidates || len(ranked) > 1)
			stmt := alloc.verifyRankedForJob(job, jobWorksheet, ranked, jobHyperNodeFitErrorBaseline, &failedCandidateRejections, retryNotes, verdicts)
			alloc.decisions.closeJobLayer(job.UID, verdicts)
			if stmt != nil {
				alloc.placedWithLeftOut(job)
				return stmt
			}
			unfitLayers = append(unfitLayers, hyperNodes)
			klog.V(5).InfoS("Find solution for job fail", "job", job.UID, "gradient", gradient)
			continue // try next gradient
		}

		stmtBackup := make(map[string]*framework.Statement)   // backup the statement after the job is allocated to a hyperNode
		jobWorksheetsBackup := make(map[string]*JobWorksheet) // backup the job worksheet after the job is allocated to a hyperNode
		subJobsAllocationScores := make(map[string]float64)   // save the subJobs allocation score of the job allocated to a hyperNode
		var candidateRejectionsByHyperNode map[string][]unschedulable.Rejection
		verdicts := alloc.decisions.layer(nil, hyperNodes, false)

		for place, hyperNode := range hyperNodes {
			trial := alloc.tryJobInHyperNode(job, jobWorksheet, hyperNode, jobHyperNodeFitErrorBaseline, true, nil)
			if len(trial.rejections) > 0 {
				if candidateRejectionsByHyperNode == nil {
					candidateRejectionsByHyperNode = make(map[string][]unschedulable.Rejection)
				}
				candidateRejectionsByHyperNode[hyperNode.Name] = trial.rejections
			}

			mergedStmt := framework.SaveOperations(trial.statements...)
			if len(mergedStmt.Operations()) == 0 {
				failedCandidateRejections = append(failedCandidateRejections, trial.rejections...)
				retryNotes.failedTrial(hyperNode, trial)
				alloc.decisions.failedTrial(job, verdicts, place)
				continue // skip recording this empty solution
			}
			if alloc.jobTrialSucceeded(job, trial) {
				stmtBackup[hyperNode.Name] = mergedStmt               // backup successful solution
				jobWorksheetsBackup[hyperNode.Name] = trial.worksheet // backup remains subJobs
				subJobsAllocationScores[hyperNode.Name] = trial.score // save the subJobs allocation score of the job
				verdicts.set(place, verdictPassedOver, passedOverForAnother)
			} else {
				failedCandidateRejections = append(failedCandidateRejections, trial.rejections...)
				retryNotes.failedTrial(hyperNode, trial)
				alloc.decisions.failedTrial(job, verdicts, place)
			}

			// dry run in every hyperNode
			for _, stmt := range trial.statements {
				stmt.Discard()
			}
		}

		if len(subJobsAllocationScores) == 0 {
			alloc.decisions.closeJobLayer(job.UID, verdicts)
			klog.V(5).InfoS("Find solution for job fail", "job", job.UID, "gradient", gradient)
			continue // try next gradient
		}

		bestHyperNode, err := alloc.selectBestHyperNodeForJob(subJobsAllocationScores, job)
		if err != nil {
			alloc.decisions.closeJobLayer(job.UID, verdicts)
			klog.ErrorS(err, "Cannot find best hyper node for job", "job", job.UID, "gradient", gradient)
			return nil
		}

		// recover the stmt
		bestStmt := stmtBackup[bestHyperNode]
		finalStmt := framework.NewStatement(ssn)
		if err = finalStmt.RecoverOperations(bestStmt); err != nil {
			alloc.decisions.closeJobLayer(job.UID, verdicts)
			klog.ErrorS(err, "Failed to recover operations", "job", job.UID, "hyperNode", bestHyperNode)
			return nil
		}
		verdicts.selectedByName(bestHyperNode, subJobsAllocationScores[bestHyperNode])
		alloc.decisions.closeJobLayer(job.UID, verdicts)

		// inherit the remains worksheet after allocate to the best hyperNode
		jobWorksheet.ShallowCopyFrom(jobWorksheetsBackup[bestHyperNode])
		alloc.adoptJobWinner(job, bestHyperNode, candidateRejectionsByHyperNode)
		alloc.placedWithLeftOut(job)

		return finalStmt
	}

	// The search found no HyperNode for the job. The candidates in which a
	// subJob had no room after another one was placed are tried again with
	// other orders of the subJobs.
	if stmt := alloc.retryWithOtherOrders(job, jobWorksheet, retryNotes, jobHyperNodeFitErrorBaseline, &failedCandidateRejections); stmt != nil {
		alloc.placedWithLeftOut(job)
		return stmt
	}

	recordJobRejections(ssn, job.UID, alloc.withLeftOut(failedCandidateRejections))
	klog.V(5).InfoS("Cannot find any solution for job", "job", job.UID)
	return nil
}

// notesForOrderRetry tells whether the trials of the job note what the retry
// with other orders of the subJobs starts from. Only a job with SubGroup
// policy has subJobs to order: for any other job the option costs nothing.
func (alloc *Action) notesForOrderRetry(job *api.JobInfo) bool {
	return alloc.options.orderRetry && job.ContainsSubJobPolicy()
}

// adoptJobWinner makes the HyperNode the result of the search for the job. The
// tasks placed by the trial in that HyperNode must be allocated in the session,
// and the caller must have taken over the worksheet the trial left.
// rejectionsByHyperNode are the rejections of the trials in the gradient of the
// winner.
func (alloc *Action) adoptJobWinner(job *api.JobInfo, bestHyperNode string, rejectionsByHyperNode map[string][]unschedulable.Rejection) {
	if len(rejectionsByHyperNode) > 0 {
		hardMode, highestAllowedTier := job.IsHardTopologyMode()
		recordAllowedCandidateRejections(alloc.session, job.UID, bestHyperNode, hardMode, highestAllowedTier, rejectionsByHyperNode)
	}

	alloc.recorder.SaveJobDecision(job.UID, bestHyperNode)
	if alloc.nodeViewFor(job.UID).partlyUsable(bestHyperNode) {
		// The job is on the nodes of the HyperNode it can use. It is recorded
		// where its tasks are, not as occupying the HyperNode as a whole.
		alloc.recorder.SaveJobPlacement(job.UID, alloc.session.HyperNodeIndex().JobAllocatedHyperNode(job))
	}
	klog.V(3).InfoS("Allocate job to hyperNode success", "job", job.UID, "hyperNode", bestHyperNode)
}

// jobTrialSucceeded reports whether the trial placed tasks and left the job
// ready or pipelined. It must be called while the statements of the trial are
// applied to the session. The plugins are not asked about a trial that placed
// nothing.
func (alloc *Action) jobTrialSucceeded(job *api.JobInfo, trial jobTrial) bool {
	return len(trial.statements) > 0 && (alloc.session.JobReady(job) || alloc.session.JobPipelined(job))
}

// jobTrial is the result of trying to place a job in one HyperNode.
type jobTrial struct {
	// statements are the statements of the subJobs that placed tasks. They are
	// still applied to the session: the caller keeps or discards them.
	statements []*framework.Statement
	// score is the sum of the allocation scores of those subJobs.
	score float64
	// worksheet holds the subJobs and tasks that remain after the trial.
	worksheet *JobWorksheet
	// rejections are the rejections that were recorded during the trial.
	rejections []unschedulable.Rejection
	// blocked are the subJobs the trial could not place after it had placed
	// another one, in the order it handled them. A subJob that was placed and
	// has tasks left is among them when the trial could not place more of
	// them. They are noted for the retry with other orders of the subJobs
	// (see notesForOrderRetry).
	blocked []api.SubJobID
	// otherSequence tells that the trial, which was given no order, handed
	// the subJobs out in another sequence than a trial in the order of the
	// worksheet does: such a trial hands a subJob out again, for the tasks
	// it has left, after every subJob that was not handed out yet and after
	// the subJobs that were taken back before it. This trial does then not
	// stand for it. It is noted like blocked.
	otherSequence bool
	// frontUnplaced tells that the trial was given an order of the subJobs and
	// ended at the first of them, which it could not place (see subJobOrder).
	frontUnplaced bool
}

// tryJobInHyperNode tries to place the subJobs of the job in the HyperNode
// until the job is ready or no subJob is left. The placed tasks stay allocated
// in the returned statements.
//
// The subJobs are handled in the order of the worksheet, or in the given
// order when the retry with other orders of the subJobs asks for one.
//
// The caller must have taken the snapshot of the recorder for the job
// (SnapshotSubJobStatus): the trial ends by restoring the HyperNode placement
// of the job and of its subJobs from it. The trial replaces the fit errors of
// the job by those of this HyperNode.
//
// needScore tells whether a subJob is scored where it has a single candidate.
// A caller that reads the score of the trial needs that. A caller that ranked
// the HyperNode before trying it does not read the score, and asks for it only
// when its rank says nothing about the HyperNodes the subJobs select (see
// verifyRankedForJob).
func (alloc *Action) tryJobInHyperNode(
	job *api.JobInfo,
	jobWorksheet *JobWorksheet,
	hyperNode *api.HyperNodeInfo,
	jobHyperNodeFitErrorBaseline string,
	needScore bool,
	order *subJobOrder,
) jobTrial {
	ssn := alloc.session
	var trial jobTrial

	alloc.decisions.beginTrial(job.UID)
	trial.rejections = ssn.CollectJobRejections(job.UID, func() {
		// Clone jobWorksheet and rest job's fit err to make sure it's a clean cache when everytime filter a hyperNode and do not affect each other between hyperNodes.
		job.JobFitErrors = jobHyperNodeFitErrorBaseline
		job.ResetFitErr()
		trial.worksheet = jobWorksheet.Clone()
		klog.V(3).InfoS("Try to allocate resource for job in hyperNode", "job", job.UID, "hyperNode", hyperNode.Name)

		noted := alloc.notesForOrderRetry(job)
		subJobs := order.subJobsOf(trial.worksheet, noted)
		for !subJobs.empty() {
			subJob := subJobs.pop()
			subJobWorksheet := trial.worksheet.subJobWorksheets[subJob.UID]

			stmt, allocationScore := alloc.allocateForSubJob(subJob, subJobWorksheet, hyperNode, jobHyperNodeFitErrorBaseline, needScore)

			if stmt != nil && len(stmt.Operations()) > 0 {
				trial.statements = append(trial.statements, stmt)
				trial.score += allocationScore
				// push back when subJob is ready and remain pending task
				if !subJobWorksheet.Empty() {
					subJobs.push(subJob)
				}

				if ssn.JobReady(job) {
					break
				}
				continue
			}
			if !noted {
				continue
			}
			if len(trial.statements) > 0 {
				trial.blocked = append(trial.blocked, subJob.UID)
			} else if order.endsAtUnplacedFront() {
				trial.frontUnplaced = true
				break
			}
		}
		subJobs.leaveIn(trial.worksheet)
		trial.otherSequence = subJobs.diverged
		// reset the subJobs to initial status
		alloc.recorder.RecoverSubJobStatus(job)
	})
	return trial
}

// allocateForSubJob places the subJob in a HyperNode inside hyperNodeForJob and
// returns the statement that holds the placed tasks and the score of that
// HyperNode. When needScore is false the caller has ranked hyperNodeForJob and
// does not read the score, which can then be zero.
func (alloc *Action) allocateForSubJob(
	subJob *api.SubJobInfo,
	subJobWorksheet *SubJobWorksheet,
	hyperNodeForJob *api.HyperNodeInfo,
	jobHyperNodeFitErrorBaseline string,
	needScore bool,
) (*framework.Statement, float64) {
	ssn := alloc.session
	job := ssn.Jobs[subJob.Job]

	if subJobWorksheet == nil || subJobWorksheet.Empty() {
		klog.V(4).InfoS("Empty subJob worksheet", "job", subJob.Job, "subJob", subJob.UID)
		return nil, 0
	}

	klog.V(3).InfoS("Try to allocate resource for subJob", "job", subJob.Job, "subJob", subJob.UID,
		"allocatedHyperNode", subJob.AllocatedHyperNode, "nominatedHyperNode", subJob.NominatedHyperNode,
		"taskNum", subJobWorksheet.tasks.Len())

	if subJob.NominatedHyperNode != "" {
		if stmt, score, ok := alloc.allocateFromNomination(subJob, subJobWorksheet, hyperNodeForJob); ok {
			alloc.decisions.noteVerified(job.UID)
			return stmt, score
		}
	}

	var failedCandidateRejections []unschedulable.Rejection
	hyperNodeGradients, gradientStats := ssn.HyperNodeGradientForSubJobFn(subJob, hyperNodeForJob, api.PurposeAllocate)
	view := alloc.nodeViewFor(job.UID)
	hyperNodeGradients, gradientStats = view.withoutExcludedHyperNodes(hyperNodeGradients, gradientStats)
	minResource := subJob.GetMinResources()
	hyperNodeGradients, resourceStats := view.filterGradientsByMinResource(
		hyperNodeGradients, minResource, subJob.AllocatedHyperNode,
	)
	alloc.noteLeftOutByMinResource(resourceStats, subJobWorksheet.taskIDs)
	search := alloc.decisions.beginSubJobSearch(subJob, hyperNodeForJob, hyperNodeGradients)
	defer search.end()
	if len(hyperNodeGradients) == 0 {
		alloc.decisions.noteWithoutCandidates(subJob, resourceStats)
		job.MergeSubJobHyperNodeFitErrors(jobHyperNodeFitErrorBaseline, subJob.UID, gradientStats, resourceStats,
			minResource, ssn.HyperNodesSetByTier, ssn.HyperNodeTierNameMap, ssn.HyperNodes)
		klog.V(3).InfoS("No hyperNode gradient for subJob", "job", subJob.Job, "subJob", subJob.UID,
			"fitError", job.JobFitErrors)
		return nil, 0
	}
	for gradient, hyperNodes := range hyperNodeGradients {
		if alloc.options.rankVerify {
			// A layer that cannot be ranked is searched the way that tries all.
			if ranked, scored, ok := alloc.rankHyperNodesForSubJob(subJob, hyperNodeForJob, hyperNodes, needScore); ok {
				verdicts := search.layer(ranked, nil, scored)
				stmt, score := alloc.verifyRankedForSubJob(job, subJob, subJobWorksheet, hyperNodeForJob, ranked, scored, &failedCandidateRejections, search, verdicts)
				search.closeSubJobLayer(verdicts)
				if stmt != nil {
					return stmt, score
				}
				klog.V(5).InfoS("Find solution for subJob fail", "subJob", subJob.UID, "gradient", gradient)
				continue // try next gradient
			}
		}

		stmtBackup := make(map[string]*framework.Statement)         // backup the statement after the subJob is allocated to a hyperNode
		subJobWorksheetsBackup := make(map[string]*SubJobWorksheet) // backup the subJob worksheet after the subJob is allocated to a hyperNode
		var candidateRejectionsByHyperNode map[string][]unschedulable.Rejection
		verdicts := search.layer(nil, hyperNodes, false)

		for place, hyperNode := range hyperNodes {
			trial := alloc.trySubJobInHyperNode(job, subJob, subJobWorksheet, hyperNode)
			if len(trial.rejections) > 0 {
				if candidateRejectionsByHyperNode == nil {
					candidateRejectionsByHyperNode = make(map[string][]unschedulable.Rejection)
				}
				candidateRejectionsByHyperNode[hyperNode.Name] = trial.rejections
			}

			if trial.statement != nil && len(trial.statement.Operations()) > 0 {
				stmtBackup[hyperNode.Name] = framework.SaveOperations(trial.statement) // backup successful solution
				subJobWorksheetsBackup[hyperNode.Name] = trial.worksheet               // backup remains tasks
				trial.statement.Discard()                                              // dry run in every hyperNode
				search.fits(verdicts, place, false)
			} else {
				failedCandidateRejections = append(failedCandidateRejections, trial.rejections...)
				search.failedTrial(job, verdicts, place, trial)
			}
			restoreHyperNodePlacement(job, subJob, trial.placementBefore)
		}

		if len(stmtBackup) == 0 {
			search.closeSubJobLayer(verdicts)
			klog.V(5).InfoS("Find solution for subJob fail", "subJob", subJob.UID, "gradient", gradient)
			continue // try next gradient
		}

		// select the best solution
		bestHyperNode, bestScore, err := alloc.selectBestHyperNodeForSubJob(stmtBackup, subJob)
		if err != nil {
			search.closeSubJobLayer(verdicts)
			klog.ErrorS(err, "Cannot find best hyper node for subJob", "subJob", subJob.UID, "gradient", gradient)
			return nil, 0
		}

		// recover the stmt and update subJob's allocatedHyperNode field
		bestStmt := stmtBackup[bestHyperNode]
		finalStmt := framework.NewStatement(ssn)
		if err = finalStmt.RecoverOperations(bestStmt); err != nil {
			search.closeSubJobLayer(verdicts)
			klog.ErrorS(err, "Failed to recover operations", "subJob", subJob.UID, "hyperNode", bestHyperNode)
			return nil, 0
		}
		verdicts.selectedByName(bestHyperNode, bestScore)
		search.closeSubJobLayer(verdicts)
		// inherit the remains worksheet after allocate to the best hyperNode
		subJobWorksheet.ShallowCopyFrom(subJobWorksheetsBackup[bestHyperNode])
		newAllocatedHyperNode := alloc.adoptSubJobWinner(job, subJob, hyperNodeForJob, bestHyperNode, candidateRejectionsByHyperNode)
		klog.V(3).InfoS("Allocate subJob to hyperNode success", "subJob", subJob.UID,
			"hyperNode", bestHyperNode, "score", bestScore, "newAllocatedHyperNode", newAllocatedHyperNode)

		return finalStmt, bestScore
	}

	recordJobRejections(ssn, job.UID, failedCandidateRejections)
	klog.V(5).InfoS("Cannot find any solution for subJob", "subJob", subJob.UID)
	return nil, 0
}

// adoptSubJobWinner makes the HyperNode the result of the search for the subJob
// inside hyperNodeForJob and updates the HyperNode placement of the subJob and
// the job. The tasks placed by the trial in that HyperNode must be allocated in
// the session, the caller must have taken over the worksheet the trial left,
// and the HyperNode placement must be the one from before the trial: the
// HyperNode is combined with it, or the HyperNode inside it that holds the
// tasks of the subJob when the job can use only some of its nodes.
// rejectionsByHyperNode are the rejections of the trials in the gradient of
// the winner. It returns the HyperNode the subJob is allocated to from now on.
func (alloc *Action) adoptSubJobWinner(
	job *api.JobInfo,
	subJob *api.SubJobInfo,
	hyperNodeForJob *api.HyperNodeInfo,
	bestHyperNode string,
	rejectionsByHyperNode map[string][]unschedulable.Rejection,
) string {
	ssn := alloc.session
	placedIn := bestHyperNode
	if alloc.nodeViewFor(job.UID).partlyUsable(bestHyperNode) {
		// The subJob is on the nodes of the HyperNode the job can use. It is
		// recorded where its tasks are, not as occupying the HyperNode as a
		// whole.
		if common := ssn.HyperNodeIndex().SubJobAllocatedHyperNode(subJob); common != "" {
			placedIn = common
		}
	}
	newAllocatedHyperNode := ssn.HyperNodes.GetLCAHyperNode(subJob.AllocatedHyperNode, placedIn)
	subJob.AllocatedHyperNode = newAllocatedHyperNode
	updateJobAllocatedHyperNodeFromSubJob(ssn, job, subJob, newAllocatedHyperNode)

	if len(rejectionsByHyperNode) > 0 {
		hardMode, highestAllowedTier := subJob.IsHardTopologyMode()
		recordAllowedCandidateRejections(ssn, job.UID, bestHyperNode, hardMode, highestAllowedTier, rejectionsByHyperNode)
	}

	alloc.recorder.SaveSubJobDecision(subJob.Job, hyperNodeForJob.Name, subJob.UID, newAllocatedHyperNode)
	return newAllocatedHyperNode
}

// subJobTrial is the result of trying to place a subJob in one HyperNode.
type subJobTrial struct {
	// statement holds the tasks that were placed. It is still applied to the
	// session: the caller keeps or discards it. It is nil when the HyperNode has
	// no node, when its resources rule it out, or when the trial left the
	// subJob neither ready nor pipelined, in which case the tasks it placed are
	// discarded already. It has no operation when no task was placed.
	statement *framework.Statement
	// worksheet holds the tasks that remain after the trial. It is nil when the
	// resources of the HyperNode rule it out.
	worksheet *SubJobWorksheet
	// rejections are the rejections that were recorded during the trial.
	rejections []unschedulable.Rejection
	// placementBefore is the HyperNode placement of the job and the subJob
	// before the trial.
	placementBefore hyperNodePlacement
}

// trySubJobInHyperNode tries to place the tasks of the subJob on the nodes of
// the HyperNode. Placing tasks changes the HyperNode placement of the job and
// the subJob: the caller restores it from the trial, after discarding the
// statement if it discards it.
//
// With the fit bound, a HyperNode whose resources cannot hold the tasks the
// subJob needs placed is not tried: the trial fails without placing a task.
func (alloc *Action) trySubJobInHyperNode(
	job *api.JobInfo,
	subJob *api.SubJobInfo,
	subJobWorksheet *SubJobWorksheet,
	hyperNode *api.HyperNodeInfo,
) subJobTrial {
	trial := subJobTrial{placementBefore: captureHyperNodePlacement(job, subJob)}

	trial.rejections = alloc.session.CollectJobRejections(job.UID, func() {
		// Clone subJobWorksheet and rest subJob's fit err to make sure it's a clean cache when everytime filter a hyperNode and do not affect each other between hyperNodes.
		job.ResetSubJobFitErr(subJob.UID)
		if alloc.options.fitBound && alloc.ruledOutByResources(job, subJob, subJobWorksheet, hyperNode) {
			return
		}
		trial.worksheet = subJobWorksheet.Clone()

		klog.V(3).InfoS("Try to allocate resource for tasks in subJob", "job", subJob.Job,
			"subJob", subJob.UID, "taskNum", trial.worksheet.tasks.Len(), "hyperNode", hyperNode.Name)
		trial.statement = alloc.allocateResourcesForTasks(subJob, trial.worksheet.tasks, hyperNode.Name)
	})
	alloc.noteTrial(trial)
	if trial.worksheet != nil {
		alloc.decisions.noteVerified(job.UID)
	}
	return trial
}

// recordJobRejections adds collected trial rejections to the Session aggregate.
func recordJobRejections(ssn *framework.Session, jobID api.JobID, rejections []unschedulable.Rejection) {
	for _, rejection := range rejections {
		ssn.AddRejectionWithKeys(jobID, rejection.Plugin, rejection.Source, rejection.HintKeys, rejection.Tasks...)
	}
}

// recordAllowedCandidateRejections records rejections from candidates that
// remain reachable after the selected HyperNode constrains future searches.
func recordAllowedCandidateRejections(
	ssn *framework.Session,
	jobID api.JobID,
	bestHyperNode string,
	hardTopology bool,
	highestAllowedTier int,
	rejectionsByHyperNode map[string][]unschedulable.Rejection,
) {
	for candidate, rejections := range rejectionsByHyperNode {
		if !candidateStaysReachable(ssn, bestHyperNode, candidate, hardTopology, highestAllowedTier) {
			continue
		}
		recordJobRejections(ssn, jobID, rejections)
	}
}

// candidateStaysReachable reports whether later searches of a unit can still
// place it in the candidate after bestHyperNode was selected for it.
func candidateStaysReachable(ssn *framework.Session, bestHyperNode, candidate string, hardTopology bool, highestAllowedTier int) bool {
	if candidate == bestHyperNode {
		return true
	}
	if !hardTopology {
		return false
	}
	commonAncestor := ssn.HyperNodes.GetLCAHyperNode(bestHyperNode, candidate)
	ancestor, found := ssn.HyperNodes[commonAncestor]
	return found && ancestor.Tier() <= highestAllowedTier
}

// selectBestHyperNodeForJob return the best hyperNode for the job,
// it will score and select the best hyperNode among all available hyperNodes.
func (alloc *Action) selectBestHyperNodeForJob(subJobsAllocationScores map[string]float64, job *api.JobInfo) (string, error) {
	highestScore := math.Inf(-1)
	bestHyperNode := ""
	var order tieOrder
	if alloc.options.deterministicTieBreak {
		order = newTieOrder(string(job.UID), alloc.tieRounds.of(job.UID))
	}
	for hyperNode, score := range subJobsAllocationScores {
		if score > highestScore {
			highestScore = score
			bestHyperNode = hyperNode
		} else if alloc.options.deterministicTieBreak && bestHyperNode != "" && score == highestScore && order.less(hyperNode, bestHyperNode) {
			bestHyperNode = hyperNode
		}
	}

	if bestHyperNode == "" {
		return "", fmt.Errorf("no solution found for job %s", job.UID)
	}

	return bestHyperNode, nil
}

// selectBestHyperNodeForSubJob return the best hyperNode for the subJob,
// it will score and select the best hyperNode among all available hyperNodes.
func (alloc *Action) selectBestHyperNodeForSubJob(stmts map[string]*framework.Statement, subJob *api.SubJobInfo) (string, float64, error) {
	if len(stmts) <= 0 {
		return "", 0, fmt.Errorf("no solution found for subJob %s", subJob.UID)
	}

	ssn := alloc.session
	view := alloc.nodeViewFor(subJob.Job)
	candidateHyperNodeGroups := make(map[string][]*api.NodeInfo)
	for hyperNode := range stmts {
		candidateHyperNodeGroups[hyperNode] = view.rankNodes(hyperNode)
	}

	hyperNodeScores, err := util.PrioritizeHyperNodes(candidateHyperNodeGroups, subJob, ssn.HyperNodeOrderMapFn)
	if err != nil {
		return "", 0, fmt.Errorf("prioritize hyperNodes for subJob %s fail: %w", subJob.UID, err)
	}

	var bestHyperNode string
	var bestScore float64
	if alloc.options.deterministicTieBreak {
		bestHyperNode, bestScore, _ = selectBestByTieKey(hyperNodeScores, func(hyperNode string) string { return hyperNode },
			newTieOrder(string(subJob.UID), alloc.tieRounds.of(subJob.Job)))
	} else {
		bestHyperNode, bestScore = util.SelectBestHyperNodeAndScore(hyperNodeScores)
	}
	if bestHyperNode == "" {
		return "", 0, fmt.Errorf("cannot find best hyperNode for subJob %s", subJob.UID)
	}
	return bestHyperNode, bestScore, nil
}

// nominationPlanEntry pairs a pending task with its NominatedHyperNode leaf node.
type nominationPlanEntry struct {
	task *api.TaskInfo
	node *api.NodeInfo
}

// allocateFromNomination is the quick path to allocate a subJob's pending
// tasks based on NominatedHyperNode + per-task NominatedNodeName, skipping
// the gradient search. On any validation miss it clears the nomination so
// the caller falls back to the regular allocate path.
func (alloc *Action) allocateFromNomination(subJob *api.SubJobInfo, subJobWorksheet *SubJobWorksheet, hyperNodeForJob *api.HyperNodeInfo) (stmt *framework.Statement, score float64, ok bool) {
	ssn := alloc.session
	job := ssn.Jobs[subJob.Job]
	queue := ssn.Queues[job.Queue]
	pinned := subJob.NominatedHyperNode

	defer func() {
		if !ok {
			invalidateSubJobNomination(subJob, subJobWorksheet)
		}
	}()

	if !alloc.nominationSatisfiesHyperNodeConstraints(job, subJob, hyperNodeForJob, pinned) {
		klog.V(3).InfoS("NominatedHyperNode no longer satisfies required topology constraints, falling back to normal allocation process",
			"job", job.UID, "subJob", subJob.UID, "nominatedHyperNode", pinned)
		return nil, 0, false
	}

	// The nominated nodes must be nodes of the nominated HyperNode that the job
	// can use. The node filter of the queue is asked about them only with the
	// queueNodeFilter option; otherwise the predicates are, as before.
	leafNodes := alloc.nodeViewFor(job.UID).rankNodes(pinned)
	if len(leafNodes) == 0 {
		klog.V(3).InfoS("NominatedHyperNode no longer in topology, falling back to normal allocation process",
			"subJob", subJob.UID, "nominatedHyperNode", pinned)
		return nil, 0, false
	}
	leafNodeNames := sets.New[string]()
	for _, n := range leafNodes {
		if n != nil {
			leafNodeNames.Insert(n.Name)
		}
	}

	plan, validated := alloc.validateNomination(subJob, subJobWorksheet, queue, leafNodeNames)
	if !validated {
		return nil, 0, false
	}

	stmt = framework.NewStatement(ssn)
	for _, p := range plan {
		if shouldTrackHyperNodePlacement(ssn, subJob) {
			p.task.JobAllocatedHyperNode = pinned
		}
		if err := alloc.allocateResourcesForTask(stmt, p.task, p.node, job); err != nil {
			klog.ErrorS(err, "Allocate from nomination fail, falling back to normal allocation process",
				"subJob", subJob.UID, "task", p.task.UID, "node", p.node.Name)
			stmt.Discard()
			return nil, 0, false
		}
	}
	// A nominated node that has no room for a task leaves the task as it is,
	// without an error. When the job cannot use every node of the HyperNodes
	// it asked about, the nomination that places some of its tasks only is
	// given up, and the subJob is searched for as without it: no HyperNode
	// that the job cannot use is tried before this one and gives the
	// nomination up, as happens when every HyperNode is tried.
	if placed := len(stmt.Operations()); placed < len(plan) && alloc.nodeViewFor(job.UID).narrowed {
		klog.V(3).InfoS("Nomination placed some of the tasks only, falling back to normal allocation process",
			"subJob", subJob.UID, "nominatedHyperNode", pinned, "tasks", len(plan), "placed", placed)
		stmt.Discard()
		return nil, 0, false
	}

	// Validation ran on a clone of tasks; drain the real worksheet so
	// allocateForSubJob's caller observes Empty() and does not re-enqueue
	// this subJob into the gradient search.
	for !subJobWorksheet.tasks.Empty() {
		subJobWorksheet.tasks.Pop()
	}
	newAllocatedHyperNode := ssn.HyperNodes.GetLCAHyperNode(subJob.AllocatedHyperNode, pinned)
	subJob.AllocatedHyperNode = newAllocatedHyperNode
	updateJobAllocatedHyperNodeFromSubJob(ssn, job, subJob, newAllocatedHyperNode)
	alloc.recorder.SaveSubJobDecision(subJob.Job, hyperNodeForJob.Name, subJob.UID, newAllocatedHyperNode)
	klog.V(3).InfoS("Allocate subJob from nomination success", "subJob", subJob.UID,
		"nominatedHyperNode", pinned, "newAllocatedHyperNode", newAllocatedHyperNode)
	return stmt, 0, true
}

func (alloc *Action) nominationSatisfiesHyperNodeConstraints(
	job *api.JobInfo,
	subJob *api.SubJobInfo,
	root *api.HyperNodeInfo,
	pinned string,
) bool {
	ssn := alloc.session
	subJobHardTopology, _ := subJob.IsHardTopologyMode()
	jobHasRequiredTopology := job.ContainsHardTopology() || job.ContainsHardPodGroupAntiAffinity()
	if !jobHasRequiredTopology && !subJobHardTopology {
		return true
	}
	if jobHasRequiredTopology && !ssn.HyperNodeContainsNomination(job, nil, root, pinned) {
		return false
	}
	if !subJobHardTopology && !job.ContainsHardPodGroupAntiAffinity() {
		return true
	}
	return ssn.HyperNodeContainsNomination(job, subJob, root, pinned)
}

// validateNomination checks each pending task's NominatedNodeName against the
// pinned hyperNode's leaf set plus PrePredicate/Predicate. On any miss the
// caller invalidates the nomination.
//
// TODO: the per-task check sequence overlaps with allocateResourcesForTasks's
// pre-bind path; consider unifying once we are ready to touch the regular
// allocate path.
func (alloc *Action) validateNomination(subJob *api.SubJobInfo, subJobWorksheet *SubJobWorksheet, queue *api.QueueInfo, leafNodeNames sets.Set[string]) ([]nominationPlanEntry, bool) {
	ssn := alloc.session
	pinned := subJob.NominatedHyperNode
	ph := util.NewPredicateHelper()
	plan := make([]nominationPlanEntry, 0, subJobWorksheet.tasks.Len())
	preview := subJobWorksheet.tasks.Clone()
	for !preview.Empty() {
		task := preview.Pop().(*api.TaskInfo)
		if !ssn.Allocatable(queue, task) {
			klog.V(3).InfoS("Task with nominated node is not allocatable, falling back to normal allocation process",
				"queue", queue.Name, "subJob", subJob.UID, "task", task.UID)
			return nil, false
		}
		nominated := task.Pod.Status.NominatedNodeName
		if nominated == "" {
			klog.V(3).InfoS("Task missing NominatedNodeName under NominatedHyperNode, falling back to normal allocation process",
				"subJob", subJob.UID, "task", task.UID, "nominatedHyperNode", pinned)
			return nil, false
		}
		if !leafNodeNames.Has(nominated) {
			if _, known := ssn.Nodes[nominated]; known && ssn.RealNodesSet[pinned].Has(nominated) {
				klog.V(3).InfoS("Nominated node is not among the nodes the job can use, falling back to normal allocation process",
					"pod", klog.KObj(task.Pod), "node", nominated, "nominatedHyperNode", pinned,
					"reason", alloc.nodeViewFor(subJob.Job).whyNotUsed(nominated))
				return nil, false
			}
			klog.V(3).InfoS("Task NominatedNodeName outside NominatedHyperNode leaf set, falling back to normal allocation process",
				"subJob", subJob.UID, "task", task.UID, "nominated", nominated, "nominatedHyperNode", pinned)
			return nil, false
		}
		nodeInfo, ok := ssn.Nodes[nominated]
		if !ok || nodeInfo == nil {
			klog.V(3).InfoS("NominatedNodeName not found in session nodes, falling back to normal allocation process",
				"subJob", subJob.UID, "task", task.UID, "nominated", nominated)
			return nil, false
		}
		if err := ssn.PrePredicateFn(task); err != nil {
			klog.V(3).InfoS("PrePredicate failed against nominated node, falling back to normal allocation process",
				"subJob", subJob.UID, "task", task.UID, "node", nominated, "err", err)
			return nil, false
		}
		predicateNodes, _ := ph.PredicateNodes(task, []*api.NodeInfo{nodeInfo}, alloc.predicate, alloc.enablePredicateErrorCache, ssn.NodesInShard)
		if len(predicateNodes) == 0 {
			klog.V(3).InfoS("Predicate failed against nominated node, falling back to normal allocation process",
				"subJob", subJob.UID, "task", task.UID, "node", nominated)
			return nil, false
		}
		plan = append(plan, nominationPlanEntry{task: task, node: nodeInfo})
	}
	return plan, true
}

func invalidateSubJobNomination(subJob *api.SubJobInfo, subJobWorksheet *SubJobWorksheet) {
	subJob.NominatedHyperNode = ""
	if subJobWorksheet == nil {
		return
	}
	preview := subJobWorksheet.tasks.Clone()
	for !preview.Empty() {
		task := preview.Pop().(*api.TaskInfo)
		if task.Pod != nil && task.Pod.Status.NominatedNodeName != "" {
			task.Pod.Status.NominatedNodeName = ""
		}
	}
}

func (alloc *Action) allocateResourcesForTasks(subJob *api.SubJobInfo, tasks *util.PriorityQueue, hyperNode string) *framework.Statement {
	ssn := alloc.session

	job := ssn.Jobs[subJob.Job]
	queue := ssn.Queues[job.Queue]
	view := alloc.nodeViewFor(job.UID)
	scope := view.allNodes(hyperNode)
	if len(scope) == 0 {
		klog.V(4).InfoS("There is no node in hyperNode", "job", job.UID, "hyperNode", hyperNode)
		return nil
	}

	// Keep the sampling target based on the original scope, before queue filtering.
	numNodesToFind := util.CalculateNumOfFeasibleNodesToFind(int32(len(scope)))

	// Static queue constraints narrow the nodes once for each HyperNode scope.
	// All dynamic predicates still run for each task.
	nodes := view.verifyNodes(hyperNode)

	nodeNameSet := make(map[string]struct{}, len(nodes))
	for _, n := range nodes {
		if n != nil {
			nodeNameSet[n.Name] = struct{}{}
		}
	}

	stmt := framework.NewStatement(ssn)
	ph := util.NewPredicateHelperWithFeasibleNodeTarget(numNodesToFind)

	allocatedHyperNode := subJob.AllocatedHyperNode
	trackHyperNodePlacement := shouldTrackHyperNodePlacement(ssn, subJob)
	placementAtStart := captureHyperNodePlacement(job, subJob)

	for !tasks.Empty() {
		task := tasks.Pop().(*api.TaskInfo)
		if !ssn.Allocatable(queue, task) {
			klog.V(3).Infof("Queue <%s> is overused when considering task <%s>, ignore it.", queue.Name, task.Name)
			continue
		}

		// If task passed allocation check and has the QueueAllocationGate, initiate async gate removal.
		// Gate will be removed by the background worker (best effort).
		if utilfeature.DefaultFeatureGate.Enabled(features.SchedulingGatesQueueAdmission) &&
			task.SchGated && api.HasQueueAllocationGateAnnotation(task.Pod) {
			klog.V(3).Infof("Task %s/%s has the QueueAllocationGate, queue async gate removal", task.Namespace, task.Name)
			ssn.SchGateManager().Enqueue(task)
		}

		// Skip gated tasks. If someone added the Volcano gate without the opt-in annotation,
		// warn them since the gate will never be removed automatically.
		if task.SchGated {
			if api.HasOnlyVolcanoSchedulingGate(task.Pod) && !api.HasQueueAllocationGateAnnotation(task.Pod) {
				klog.Warningf("Task %s/%s has Volcano scheduling gate but missing the opt-in annotation %q; gate will not be removed automatically",
					task.Namespace, task.Name, schedulingv1beta1.QueueAllocationGateKey)
			}
			continue
		}

		// check if the task with its spec has already predicates failed
		if job.TaskHasFitErrors(subJob.UID, task) {
			msg := fmt.Sprintf("Task %s with role spec %s has already predicated failed, skip", task.Name, task.TaskRole)
			klog.V(5).Info(msg)
			fitErrors := api.NewFitErrors()
			fitErrors.SetError(msg)
			job.NodesFitErrors[task.UID] = fitErrors
			continue
		}

		klog.V(3).Infof("There are <%d> nodes for Job <%v/%v>", len(nodes), job.Namespace, job.Name)

		if err := ssn.PrePredicateFn(task); err != nil {
			klog.V(3).Infof("PrePredicate for task %s/%s failed for: %v", task.Namespace, task.Name, err)
			fitErrors := api.NewFitErrors()
			for _, ni := range nodes {
				fitErrors.SetNodeError(ni.Name, err)
			}
			job.NodesFitErrors[task.UID] = fitErrors
			if job.NeedContinueAllocating(subJob.UID) {
				continue
			}
			break
		}

		var predicateNodes []*api.NodeInfo
		var fitErrors *api.FitErrors

		// "NominatedNodeName" can potentially be set in a previous scheduling cycle as a result of preemption.
		// This node is likely the only candidate that will fit the pod, and hence we try it first before iterating over all nodes.
		// Only honor it when the nominated node belongs to this iteration's leaf set (defense in depth against cross-domain leaks).
		if nominated := task.Pod.Status.NominatedNodeName; len(nominated) > 0 {
			if _, inLeafSet := nodeNameSet[nominated]; inLeafSet {
				if nominatedNodeInfo, ok := ssn.Nodes[nominated]; ok && task.InitResreq.LessEqual(nominatedNodeInfo.FutureIdle(), api.Zero) {
					predicateNodes, fitErrors = ph.PredicateNodes(task, []*api.NodeInfo{nominatedNodeInfo}, alloc.predicate, alloc.enablePredicateErrorCache, ssn.NodesInShard)
				}
			} else if _, known := ssn.Nodes[nominated]; known && ssn.RealNodesSet[hyperNode].Has(nominated) {
				// The node is in the HyperNode, and the job or its queue is
				// kept off it. The pod keeps the nomination, which says
				// nothing about where it is placed.
				klog.V(3).InfoS("Nominated node is not among the nodes the job can use, not trying it first",
					"pod", klog.KObj(task.Pod), "node", nominated, "hyperNode", hyperNode, "reason", view.whyNotUsed(nominated))
			}
		}

		// If the nominated node is not found or the nominated node is not suitable for the task, we need to find a suitable node for the task from all nodes.
		if len(predicateNodes) == 0 {
			predicateNodes, fitErrors = ph.PredicateNodes(task, nodes, alloc.predicate, alloc.enablePredicateErrorCache, ssn.NodesInShard)
		}

		if len(predicateNodes) == 0 {
			// TODO: Need to add PostFilter extension point implementation here. For example, the DRA plugin includes the PostFilter extension point,
			// but the DRA's PostFilter only occurs in extreme error conditions: Suppose a pod uses two claims. In the first scheduling attempt,
			// a node is picked and PreBind manages to update the first claim so that it is allocated and reserved for the pod.
			// But then updating the second claim fails (e.g., apiserver down) and the scheduler has to retry. During the next pod scheduling attempt,
			// the original node is no longer usable for other reasons. Other nodes are not usable either because of the allocated claim.
			// The DRA scheduler plugin detects that and then when scheduling fails (= no node passed filtering), it recovers by de-allocating the allocated claim in PostFilter.
			if fitErrors != nil && hyperNode != framework.ClusterTopHyperNode {
				fitErrors.SetHyperNode(hyperNode)
			}
			job.NodesFitErrors[task.UID] = fitErrors
			// Record every predicate plugin that rejected the task on the checked nodes
			if fitErrors != nil && ssn.RejectionTrackingEnabled() {
				for plugin := range fitErrors.UnschedulablePlugins() {
					if plugin == resourcefit.ProviderName {
						if keys, complete := resourcefit.RejectionKeys(task, fitErrors, ssn.Nodes); complete {
							ssn.AddRejectionWithKeys(job.UID, plugin, unschedulable.RejectionPredicate, keys, task.UID)
							continue
						}
					}
					ssn.AddRejection(job.UID, plugin, unschedulable.RejectionPredicate, task.UID)
				}
			}
			// Assume that all left tasks are allocatable, but can not meet gang-scheduling min member,
			// so we should break from continuously allocating.
			// otherwise, should continue to find other allocatable task
			if job.NeedContinueAllocating(subJob.UID) {
				continue
			}
			break
		}

		if trackHyperNodePlacement {
			task.JobAllocatedHyperNode = allocatedHyperNode
		}

		bestNode, _ := alloc.prioritizeNodes(ssn, task, predicateNodes)
		if bestNode == nil {
			continue
		}

		if err := alloc.allocateResourcesForTask(stmt, task, bestNode, job); err != nil {
			klog.ErrorS(err, "Allocate resources for task fail", "task", task.Name)
			continue
		}

		if trackHyperNodePlacement {
			allocatedHyperNode = getNewAllocatedHyperNode(ssn, bestNode.Name, allocatedHyperNode)
			subJob.AllocatedHyperNode = allocatedHyperNode
			updateJobAllocatedHyperNodeFromSubJob(ssn, job, subJob, allocatedHyperNode)
		}

		if ssn.SubJobReady(job, subJob) {
			break
		}
	}

	if ssn.SubJobReady(job, subJob) {
		klog.V(3).InfoS("SubJob ready, return statement", "job", job.UID, "subJob", subJob.UID)
		if subJob.IsSoftTopologyMode() {
			subJob.AllocatedHyperNode = allocatedHyperNode
		}
		return stmt
	} else if ssn.SubJobPipelined(job, subJob) {
		klog.V(3).InfoS("SubJob pipelined, return statement", "job", job.UID, "subJob", subJob.UID)
		return stmt
	}

	stmt.Discard()
	if trackHyperNodePlacement {
		restoreHyperNodePlacement(job, subJob, placementAtStart)
	}
	return nil
}

// getNewAllocatedHyperNode Obtain the newly allocated hyperNode for the job in soft topology mode
func getNewAllocatedHyperNode(ssn *framework.Session, bestNode string, jobAllocatedHyperNode string) string {
	hyperNode := ssn.HyperNodeIndex().NodeToHyperNode[bestNode]
	if hyperNode != "" {
		if jobAllocatedHyperNode == "" {
			return hyperNode
		}
		return ssn.HyperNodeIndex().LowestCommonAncestor(hyperNode, jobAllocatedHyperNode)
	}
	return jobAllocatedHyperNode
}

type hyperNodePlacement struct {
	jobAllocatedHyperNode    string
	subJobAllocatedHyperNode string
	allocatedHyperNodeDirty  bool
}

func captureHyperNodePlacement(job *api.JobInfo, subJob *api.SubJobInfo) hyperNodePlacement {
	return hyperNodePlacement{
		jobAllocatedHyperNode:    job.AllocatedHyperNode,
		subJobAllocatedHyperNode: subJob.AllocatedHyperNode,
		allocatedHyperNodeDirty:  job.AllocatedHyperNodeDirty,
	}
}

func restoreHyperNodePlacement(job *api.JobInfo, subJob *api.SubJobInfo, placement hyperNodePlacement) {
	job.AllocatedHyperNode = placement.jobAllocatedHyperNode
	subJob.AllocatedHyperNode = placement.subJobAllocatedHyperNode
	job.AllocatedHyperNodeDirty = placement.allocatedHyperNodeDirty
}

func shouldTrackHyperNodePlacement(ssn *framework.Session, subJob *api.SubJobInfo) bool {
	return subJob.WithNetworkTopology() || ssn.PodGroupPlacementEnabled(subJob.Job)
}

func updateJobAllocatedHyperNodeFromSubJob(
	ssn *framework.Session,
	job *api.JobInfo,
	subJob *api.SubJobInfo,
	subJobAllocatedHyperNode string,
) {
	if !shouldTrackHyperNodePlacement(ssn, subJob) || subJobAllocatedHyperNode == "" {
		return
	}
	// Session reservations may never reach the cache (Pipeline or failed bind).
	// Invalidate even when only a SubJob changes and the Job LCA stays the same.
	job.AllocatedHyperNodeDirty = true
	ssn.MarkJobDirty(job.UID)
	jobAllocatedHyperNode := subJobAllocatedHyperNode
	if job.AllocatedHyperNode != "" {
		jobAllocatedHyperNode = ssn.HyperNodeIndex().LowestCommonAncestor(job.AllocatedHyperNode, subJobAllocatedHyperNode)
	}
	if job.AllocatedHyperNode == jobAllocatedHyperNode {
		return
	}
	job.AllocatedHyperNode = jobAllocatedHyperNode
}

// prioritizeNodes selects the highest score node.
func (alloc *Action) prioritizeNodes(ssn *framework.Session, task *api.TaskInfo, predicateNodes []*api.NodeInfo) (*api.NodeInfo, float64) {
	// Candidate nodes are divided into two gradients:
	// - the first gradient node: a list of free nodes that satisfy the task resource request;
	// - The second gradient node: the node list whose sum of node idle resources and future idle meets the task resource request;
	// Score the first gradient node first. If the first gradient node meets the requirements, ignore the second gradient node list,
	// otherwise, score the second gradient node and select the appropriate node.
	shardingMode := options.ServerOpts.ShardingMode
	var candidateNodes [][]*api.NodeInfo
	var idleCandidateNodes []*api.NodeInfo
	var futureIdleCandidateNodes []*api.NodeInfo
	var idleCandidateNodesInOtherShards []*api.NodeInfo
	var futureIdleCandidateNodesInOtherShards []*api.NodeInfo
	for _, n := range predicateNodes {
		if task.InitResreq.LessEqual(n.Idle, api.Zero) {
			if shardingMode == commonutil.SoftShardingMode && !ssn.NodesInShard.Has(n.Name) {
				idleCandidateNodesInOtherShards = append(idleCandidateNodesInOtherShards, n)
			} else {
				idleCandidateNodes = append(idleCandidateNodes, n)
			}
		} else if task.InitResreq.LessEqual(n.FutureIdle(), api.Zero) {
			if shardingMode == commonutil.SoftShardingMode && !ssn.NodesInShard.Has(n.Name) {
				futureIdleCandidateNodesInOtherShards = append(futureIdleCandidateNodesInOtherShards, n)
			} else {
				futureIdleCandidateNodes = append(futureIdleCandidateNodes, n)
			}
		} else {
			klog.V(5).Infof("Predicate filtered node %v, idle: %v and future idle: %v do not meet the requirements of task: %v",
				n.Name, n.Idle, n.FutureIdle(), task.Name)
		}
	}

	// To allocate to nodes with enough resource and nodes within shard of this scheduler first, allocation of Pod follow below order:
	// 1. Node with IDLE resource in shard for this scheduler
	// 2. Node with IDLE resource in shard for other scheduler  (empty if sharding mode is not soft)
	// 3. Node with Future IDLE resource in shard for this scheduler
	// 4. Node with Future IDLE resource in shard for other scheduler (empty if sharding mode is not soft)
	candidateNodes = append(candidateNodes, idleCandidateNodes)
	candidateNodes = append(candidateNodes, idleCandidateNodesInOtherShards)
	candidateNodes = append(candidateNodes, futureIdleCandidateNodes)
	candidateNodes = append(candidateNodes, futureIdleCandidateNodesInOtherShards)

	var bestNode *api.NodeInfo
	var higestScore float64
	for index, nodes := range candidateNodes {
		if klog.V(5).Enabled() {
			for _, node := range nodes {
				klog.V(5).Infof("node %v, idle: %v, future idle: %v", node.Name, node.Idle, node.FutureIdle())
			}
		}
		switch {
		case len(nodes) == 0:
			klog.V(5).Infof("Task: %v, no matching node is found in the candidateNodes（index: %d） list.", task.Name, index)
		case len(nodes) == 1: // If only one node after predicate, just use it.
			bestNode = nodes[0]
		case len(nodes) > 1: // If more than one node after predicate, using "the best" one
			nodeScores := util.PrioritizeNodes(task, nodes, ssn.BatchNodeOrderFn, ssn.NodeOrderMapFn, ssn.NodeOrderReduceFn)

			bestNode = ssn.BestNodeFn(task, nodeScores)
			if bestNode == nil {
				if alloc.options.deterministicTieBreak {
					bestNode, higestScore, _ = selectBestByTieKey(nodeScores, func(node *api.NodeInfo) string { return node.Name },
						newTieOrder(string(task.UID), alloc.tieRounds.of(task.Job)))
				} else {
					bestNode, higestScore = util.SelectBestNodeAndScore(nodeScores)
				}
			}
		}

		// If a proper node is found in idleCandidateNodes, skip futureIdleCandidateNodes and directly return the node information.
		if bestNode != nil {
			break
		}
	}
	return bestNode, higestScore
}

func (alloc *Action) allocateResourcesForTask(stmt *framework.Statement, task *api.TaskInfo, node *api.NodeInfo, job *api.JobInfo) (err error) {
	// Allocate idle resource to the task.
	if task.InitResreq.LessEqual(node.Idle, api.Zero) {
		klog.V(3).Infof("Binding Task <%v/%v> to node <%v>", task.Namespace, task.Name, node.Name)
		if err = stmt.Allocate(task, node); err != nil {
			klog.Errorf("Failed to bind Task %v on %v in Session %v, err: %v",
				task.UID, node.Name, alloc.session.UID, err)
		} else {
			metrics.UpdateE2eSchedulingDurationByJob(job.Name, string(job.Queue), job.Namespace, metrics.Duration(job.CreationTimestamp.Time))
			metrics.UpdateE2eSchedulingLastTimeByJob(job.Name, string(job.Queue), job.Namespace, time.Now())
		}
		return
	}

	klog.V(3).Infof("Predicates failed in allocate for task <%s/%s> on node <%s> with limited resources",
		task.Namespace, task.Name, node.Name)

	// Allocate releasing resource to the task if any.
	if task.InitResreq.LessEqual(node.FutureIdle(), api.Zero) {
		klog.V(3).Infof("Pipelining Task <%v/%v> to node <%v> for <%v> on <%v>",
			task.Namespace, task.Name, node.Name, task.InitResreq, node.Releasing)
		if err = stmt.Pipeline(task, node.Name, false); err != nil {
			klog.Errorf("Failed to pipeline Task %v on %v in Session %v for %v.",
				task.UID, node.Name, alloc.session.UID, err)
		} else {
			metrics.UpdateE2eSchedulingDurationByJob(job.Name, string(job.Queue), job.Namespace, metrics.Duration(job.CreationTimestamp.Time))
			metrics.UpdateE2eSchedulingLastTimeByJob(job.Name, string(job.Queue), job.Namespace, time.Now())
		}
	}
	return
}

func (alloc *Action) predicate(task *api.TaskInfo, node *api.NodeInfo) error {
	// Check for Resource Predicate
	var statusSets api.StatusSets
	if ok, resources := task.InitResreq.LessEqualWithResourcesName(node.FutureIdle(), api.Zero); !ok {
		statusSets = append(statusSets, &api.Status{
			Code:                  api.Unschedulable,
			Reason:                api.WrapInsufficientResourceReason(resources),
			Plugin:                resourcefit.ProviderName,
			InsufficientResources: resources,
		})
		return api.NewFitErrWithStatus(task, node, statusSets...)
	}
	return alloc.session.PredicateForAllocateAction(task, node)
}

func logHyperNodeTiers(ssn *framework.Session) {
	if !klog.V(4).Enabled() || len(ssn.HyperNodesSetByTier) == 0 {
		return
	}
	total, tierCount, listing := api.FormatHyperNodeTierListing(
		ssn.HyperNodesTiers, ssn.HyperNodesSetByTier, ssn.HyperNodeTierNameMap, ssn.HyperNodes,
	)
	klog.V(4).Infof("HyperNode tiers in session %v: tierCount=%d total=%d; %s", ssn.UID, tierCount, total, listing)
}

// FilterGradientsByMinResource removes HyperNodes whose aggregate idle or future-idle
// resources cannot satisfy minResource. The resources of a HyperNode are those of
// the nodes nodesOf returns for it. Existing placement skips this filter so a
// running gang remains confined to its established topology domain.
func FilterGradientsByMinResource(
	gradients [][]*api.HyperNodeInfo,
	minResource *api.Resource,
	allocatedHyperNode string,
	nodesOf func(hyperNode string) []*api.NodeInfo,
) ([][]*api.HyperNodeInfo, *api.HyperNodeMinResourceFilterStats) {
	if allocatedHyperNode != "" || minResource == nil || len(gradients) == 0 {
		return gradients, nil
	}

	stats := &api.HyperNodeMinResourceFilterStats{
		FinalByTier:      make(map[int]int),
		ExcludedByTier:   make(map[int]int),
		ExcludedByReason: make(map[string]string),
	}
	filtered := make([][]*api.HyperNodeInfo, 0, len(gradients))
	for _, layer := range gradients {
		survivors := make([]*api.HyperNodeInfo, 0, len(layer))
		for _, hyperNode := range layer {
			if nodesSatisfyMinResource(nodesOf(hyperNode.Name), minResource) {
				stats.FinalByTier[hyperNode.Tier()]++
				survivors = append(survivors, hyperNode)
				continue
			}
			stats.ExcludedByTier[hyperNode.Tier()]++
			stats.ExcludedByReason[hyperNode.Name] = fmt.Sprintf("minResource (%s)", minResource.String())
		}
		if len(survivors) > 0 {
			filtered = append(filtered, survivors)
		}
	}
	if len(filtered) == 0 {
		return nil, stats
	}
	return filtered, stats
}

// filterGradientsByMinResource applies the check of the total resources to the
// search of a job: the resources of a HyperNode are those of its rankNodes.
func (v *nodeView) filterGradientsByMinResource(
	gradients [][]*api.HyperNodeInfo,
	minResource *api.Resource,
	allocatedHyperNode string,
) ([][]*api.HyperNodeInfo, *api.HyperNodeMinResourceFilterStats) {
	return FilterGradientsByMinResource(gradients, minResource, allocatedHyperNode, v.rankNodes)
}

// nodesSatisfyMinResource tells whether the idle resources of the nodes, or
// what they will have idle, add up to minResource. Without nodes there is
// nothing to add up, and the answer is left to the trial.
func nodesSatisfyMinResource(nodes []*api.NodeInfo, minResource *api.Resource) bool {
	if len(nodes) == 0 {
		return true
	}
	idle := api.EmptyResource()
	futureIdle := api.EmptyResource()
	for _, node := range nodes {
		idle.Add(node.Idle)
		futureIdle.Add(node.FutureIdle())
	}
	return minResource.LessEqual(idle, api.Zero) || minResource.LessEqual(futureIdle, api.Zero)
}

func (alloc *Action) UnInitialize() {}
