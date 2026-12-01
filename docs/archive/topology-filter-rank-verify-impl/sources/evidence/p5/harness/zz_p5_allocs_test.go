package cache

// Scratch test of the P5 implementer (task 015), not part of the commits:
// what RecordJobStatusEvent allocates for a job without tasks and without a
// summary of its search (N12 of the second pass of the code review).

import (
	"testing"

	schedulingapi "volcano.sh/volcano/pkg/scheduler/api"
)

func TestP5RecordJobStatusEventAllocs(t *testing.T) {
	sc := &SchedulerCache{}
	job := schedulingapi.NewJobInfo("ns/job")
	allocs := testing.AllocsPerRun(1000, func() { sc.RecordJobStatusEvent(job, false) })
	t.Logf("allocations of one RecordJobStatusEvent, job without tasks and without a summary: %v", allocs)
}
