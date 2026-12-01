package allocate

// Scratch harness of the P5 implementer (task 015). Not part of the commits.
// Only for the tree with the decision record: it compares, for every scenario
// of zz_p5_gen_test.go, the session without the record with the session with
// it, and checks the invariants of every record.

import (
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"testing"

	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"

	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
)

// p5RecordLines are the lines that the decision record logs.
var p5RecordLines = []string{
	`"Selected hyperNode for job"`, `"Verdicts of the candidate hyperNodes of job"`, `"Verdicts of the candidate hyperNodes of subJob"`,
	`"No hyperNode found for job"`,
}

func p5WithoutRecordLines(logged string) (string, map[string]int) {
	var kept []string
	removed := map[string]int{}
lines:
	for _, line := range strings.Split(logged, "\n") {
		for _, record := range p5RecordLines {
			if strings.Contains(line, record) {
				removed[record]++
				continue lines
			}
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n"), removed
}

// p5PlacedTaskWithRequests tells whether a task of the job that requests
// resources waits on a node or is allocated.
func p5PlacedTaskWithRequests(job *api.JobInfo) bool {
	for _, status := range []api.TaskStatus{api.Pipelined, api.Allocated} {
		for _, task := range job.TaskStatusIndex[status] {
			if task.HasSchedulingResourceRequests() {
				return true
			}
		}
	}
	return false
}

// p5WithoutSummary removes the summary of the search from a text that holds
// what a job reports.
func p5WithoutSummary(text, summary string) string {
	if summary == "" {
		return text
	}
	text = strings.ReplaceAll(text, "Search: "+summary+"; ", "")
	text = strings.ReplaceAll(text, "; Search: "+summary, "")
	return strings.ReplaceAll(text, "Search: "+summary, "")
}

func TestP5Differential(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	options := p5EnvOptions()
	seed, n, skip := int64(p5Env("P5_SEED", 1)), p5Env("P5_N", 100), p5Env("P5_SKIP", 0)
	extra := p5ExtraKeys()
	fmt.Printf("seed %d, scenarios %d..%d, options %+v, extra keys %v\n", seed, skip, skip+n-1, options, extra)
	logs := collectLogs(t, strconv.Itoa(p5Env("P5_V", 5)))
	// summaries holds, by job of the session that is inspected, the summary of its search.
	var summaries map[string]string
	tally := map[string]int{}
	var problems []string
	problem := func(format string, args ...interface{}) {
		if len(problems) < 20 {
			problems = append(problems, fmt.Sprintf(format, args...))
		}
		tally["PROBLEMS"]++
	}
	inspect := func(t *testing.T, action *Action, ssn *framework.Session, scenario p5Scenario) {
		if action.decisions == nil {
			problem("no record with the argument")
			return
		}
		summaries = map[string]string{}
		for id, decision := range action.decisions.jobs {
			job := ssn.Jobs[id]
			tally["decisions"]++
			before := t.Failed()
			assertDecisionInvariants(t, ssn, job, decision, fmt.Sprintf("job %s of %s", id, scenario))
			if t.Failed() && !before {
				tally["PROBLEMS"]++
			}
			// A job that has a task with resource requests that waits on a
			// node or is allocated reports no summary (review round, M1 and
			// S7): none is expected.
			switch {
			case job.SearchSummary == "":
			case p5PlacedTaskWithRequests(job):
				tally["summaries that are not reported: a task of the job waits or is allocated"]++
			default:
				summaries[job.Name] = job.SearchSummary
			}
			tally["candidates"] += decision.candidates
			tally["verdict selected"] += decision.verdicts.selected
			tally["verdict failed verification"] += decision.verdicts.failedVerify
			tally["verdict skipped by resources"] += decision.verdicts.skippedByResources
			tally["verdict not evaluated"] += decision.verdicts.notEvaluated
			tally["verdict not selected"] += decision.verdicts.passedOver
			tally["removed before ranking"] += decision.removed.total()
			tally["subJob searches"] += decision.subJobs.searches
			tally["subJob candidates"] += decision.subJobs.candidates
			tally["retry candidates"] += decision.retry.candidates()
			switch {
			case decision.byRetry:
				tally["result: placed by the retry"]++
			case decision.placed() && decision.winnerRank == 0:
				tally["result: placed in a layer that was tried as a whole"]++
			case decision.placed() && decision.winnerWaited:
				tally["result: placed where the job waits after every candidate"]++
			case decision.placed():
				tally["result: placed"]++
			case strings.HasPrefix(job.SearchSummary, "no placement exists, no hyperNode"):
				tally["result: no placement exists, no hyperNode is available"]++
			case strings.HasPrefix(job.SearchSummary, "no placement exists"):
				tally["result: no placement exists"]++
			default:
				tally["result: no placement found"]++
			}
		}
	}
	for _, keySet := range p5KeySetsOfEnv() {
		random := rand.New(rand.NewSource(seed))
		for i := 0; i < skip+n; i++ {
			scenario := p5Generate(random, options)
			if i < skip {
				continue
			}
			keys := append(append([]string{}, extra...), keySet.keys...)
			p5Inspect = nil
			off := p5Run(t, logs, scenario, keys...)
			p5Inspect = inspect
			summaries = nil
			on := p5Run(t, logs, scenario, append([]string{conf.EnableHyperNodeDecisionRecordKey}, keys...)...)
			p5Inspect = nil
			tally["sessions with the record"]++
			if off.counts != on.counts {
				problem("%s scenario %d: callbacks differ: %+v, %+v: %s", keySet.name, i, off.counts, on.counts, scenario)
			}
			if off.nodes != on.nodes {
				problem("%s scenario %d: nodes differ: %s", keySet.name, i, scenario)
			}
			names := make([]string, 0, len(off.jobs))
			for name := range off.jobs {
				names = append(names, name)
			}
			sort.Strings(names)
			written := on.written
			for _, name := range names {
				a, b := off.jobs[name], on.jobs[name]
				summary := summaries[name]
				if summary != "" {
					tally["jobs that report a summary"]++
					if !strings.Contains(b.report, "Search: "+summary) {
						problem("%s scenario %d %s: the job does not report its summary %q: %s", keySet.name, i, name, summary, b.report)
					}
					if !searchSummaryFormat.MatchString(summary) {
						problem("%s scenario %d %s: summary %q", keySet.name, i, name, summary)
					}
				} else if strings.Contains(b.report, "Search: ") {
					problem("%s scenario %d %s: a summary without a search: %s", keySet.name, i, name, b.report)
				}
				b.report = p5WithoutSummary(b.report, summary)
				if a != b {
					problem("%s scenario %d %s: the job differs:\n%+v\n%+v\n%s", keySet.name, i, name, a, b, scenario)
				}
				// The summary of a job is taken out of the lines of that job:
				// the summary of another job can begin with it.
				lines := strings.Split(written, "\n")
				for l, line := range lines {
					if strings.HasPrefix(line, "    podgroup write "+name+":") || strings.HasPrefix(line, "    event podgroup "+name+":") {
						lines[l] = p5WithoutSummary(line, summary)
					}
				}
				written = strings.Join(lines, "\n")
			}
			if strings.Contains(off.written, "Search: ") {
				problem("%s scenario %d: a summary is written without the argument", keySet.name, i)
			}
			if off.written != written {
				problem("%s scenario %d: what is written differs:\n%s\n---\n%s\n%s", keySet.name, i, off.written, written, scenario)
			}
			for _, line := range strings.Split(on.written, "\n") {
				if (strings.Contains(line, "pod write") || strings.Contains(line, "event pod ")) && strings.Contains(line, "Search: ") {
					problem("%s scenario %d: a pod reports the summary: %s", keySet.name, i, line)
				}
			}
			kept, removed := p5WithoutRecordLines(on.logged)
			for line, count := range removed {
				tally["log lines "+line] += count
			}
			if kept != off.logged {
				problem("%s scenario %d: the logs differ besides the lines of the record: %s", keySet.name, i, scenario)
			}
			if _, removedOff := p5WithoutRecordLines(off.logged); len(removedOff) > 0 {
				problem("%s scenario %d: the record logs without the argument", keySet.name, i)
			}
		}
	}
	keys := make([]string, 0, len(tally))
	for key := range tally {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		fmt.Printf("  %-70s %d\n", key, tally[key])
	}
	for _, p := range problems {
		t.Errorf("%s", p)
	}
}
