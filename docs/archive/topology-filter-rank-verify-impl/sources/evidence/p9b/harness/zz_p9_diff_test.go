package allocate

// Scratch harness of the P9 implementer (task 015). Not part of the commits.
// It compares, for every scenario of zz_p9_gen_test.go, the session without
// the retry with the session with it.

import (
	"fmt"
	"math/rand"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"

	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/conf"
)

// p9EndLine is the summary of the retry in a candidate. A candidate in which
// no trial was made is logged at verbosity 4, so the logs are read at 4.
var p9EndLine = regexp.MustCompile(`"Retry of job in hyperNode with other orders of its subJobs ended" job="([^"]*)" hyperNode="([^"]*)" ` +
	`retries=(\d+) endReason="([^"]*)" promoted=\S+ kinds=(\d+) maxSteps=(\d+)`)

var p9RejectionLine = regexp.MustCompile(`^(\S+) tasks=\[([^\]]*)\] keys=\[([^\]]*)\]$`)

// p9CompletedRecord tells whether the record with the retry is the record
// without it, completed with a rejection by the resources that names no node:
// the rejections of the other plugins are the same, and the rejections by the
// resources are merged into one without keys that names at least their tasks.
func p9CompletedRecord(without, with string) bool {
	const resources = "predicates-resource-fit/predicate"
	others := func(record string) (kept []string, tasks []string, keys string, found bool) {
		for _, rejection := range strings.Split(record, " | ") {
			match := p9RejectionLine.FindStringSubmatch(rejection)
			if match != nil && match[1] == resources {
				tasks, keys, found = strings.Fields(match[2]), match[3], true
				continue
			}
			kept = append(kept, rejection)
		}
		return kept, tasks, keys, found
	}
	keptWithout, tasksWithout, _, _ := others(without)
	keptWith, tasksWith, keysWith, found := others(with)
	if strings.Join(keptWithout, " | ") != strings.Join(keptWith, " | ") || !found || keysWith != "" {
		return false
	}
	named := map[string]bool{}
	for _, task := range tasksWith {
		named[task] = true
	}
	for _, task := range tasksWithout {
		if !named[task] {
			return false
		}
	}
	return true
}

// p9Held is the number of tasks of the jobs that a session left on a node.
func (o p9Outcome) held() int64 {
	held := int64(0)
	for _, job := range o.jobs {
		if job.placed != "" {
			held += int64(strings.Count(job.placed, ",") + 1)
		}
	}
	return held
}

func TestP9Differential(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	options := p9EnvOptions()
	seed, n, skip := int64(p9Env("P9_SEED", 1)), p9Env("P9_N", 100), p9Env("P9_SKIP", 0)
	extra := strings.Fields(os.Getenv("P9_EXTRA_KEYS"))
	fmt.Printf("seed %d, scenarios %d..%d, options %+v, extra keys %v\n", seed, skip, skip+n-1, options, extra)
	logs := collectLogs(t, strconv.Itoa(p9Env("P9_V", 4)))
	for _, keySet := range p9KeySetsOfEnv() {
		random := rand.New(rand.NewSource(seed))
		transitions := map[string]int{}
		var problems []string
		problem := func(format string, args ...interface{}) {
			if len(problems) < 20 {
				problems = append(problems, fmt.Sprintf(format, args...))
			}
			transitions["PROBLEMS"]++
		}
		var attemptsOff, attemptsOn, retriedSessions int64
		maxRatio := 0.0
		maxRetries, maxSteps := 0, 0
		for i := 0; i < skip+n; i++ {
			scenario := p9Generate(random, options)
			if i < skip {
				continue
			}
			off := p9Run(scenario, keySet.keys...)
			logs.take()
			on := p9Run(scenario, append(append([]string{conf.EnableSubJobOrderRetryKey}, extra...), keySet.keys...)...)
			// What the retry logged: one end for a job and a candidate, no
			// more retries than steps, every subJob a kind of its own.
			ended := map[string]bool{}
			trials := 0
			// leftOut tells that a candidate was kept out of the retry by its free resources.
			leftOut := false
			onLogs := logs.take()
			if os.Getenv("P9_PRINT_LOGS") != "" {
				fmt.Printf("scenario %d: %s\n", i, scenario)
				for _, line := range strings.Split(onLogs, "\n") {
					if regexp.MustCompile(os.Getenv("P9_PRINT_LOGS")).MatchString(line) {
						fmt.Println("  LOG " + line)
					}
				}
				fmt.Printf("off: %s\n%+v\non: %s\n%+v\n", off.dump(), off.counts, on.dump(), on.counts)
			}
			for _, match := range p9EndLine.FindAllStringSubmatch(onLogs, -1) {
				key := match[1] + " in " + match[2]
				retries, _ := strconv.Atoi(match[3])
				kinds, _ := strconv.Atoi(match[5])
				steps, _ := strconv.Atoi(match[6])
				// A job can be searched twice in a session; its candidates end once per search.
				if ended[key] {
					transitions["a candidate that ends twice for a job (searched twice)"]++
				}
				ended[key] = true
				if retries > steps {
					problem("scenario %d: %s: %d retries, %d steps at most: %s", i, key, retries, steps, scenario)
				}
				// Every subJob a kind of its own: as many steps as kinds. With kinds (P9_KINDS=1, the
				// tree tells the SubGroups of a kind): at least one step for a kind, at most as many as kinds times the
				// subJobs, and the summary tells both.
				if os.Getenv("P9_KINDS") == "" && kinds != steps {
					problem("scenario %d: %s: %d kinds, %d steps at most", i, key, kinds, steps)
				}
				if kinds > steps {
					problem("scenario %d: %s: %d kinds, %d steps at most", i, key, kinds, steps)
				}
				if kinds < steps {
					transitions["candidates of a job with SubGroups of one kind"]++
				}
				// The steps at most, computed from the scenario: no more than the job has SubGroups (and the
				// subJob of its loose pods), and with kinds what the kinds of the scenario give.
				if subGroups, byKinds, found := p9StepsOf(scenario, match[1]); found {
					if steps > subGroups {
						problem("scenario %d: %s: %d steps at most, the job has %d SubGroups: %s", i, key, steps, subGroups, scenario)
					}
					if os.Getenv("P9_KINDS") != "" {
						switch {
						case steps == byKinds:
							transitions["candidates with the steps at most that the kinds of the scenario give"]++
						case steps < byKinds:
							transitions["candidates with fewer steps at most than the kinds of the scenario give (SubGroups without pods to place)"]++
						default:
							transitions["candidates with more steps at most than the kinds of the scenario give"]++
							if os.Getenv("P9_PRINT_STEPS") != "" {
								fmt.Printf("scenario %d: %s: %d steps at most, %d by the kinds of the scenario: %s\n", i, key, steps, byKinds, scenario)
							}
						}
					}
				}
				transitions["end: "+match[4]]++
				leftOut = leftOut || match[4] == "capacity_short" || match[4] == "count_short"
				if retries > 0 && (match[4] == "capacity_short" || match[4] == "count_short" || match[4] == "same_usable_nodes") {
					problem("scenario %d: %s: %d retries in a candidate that is not tried again", i, key, retries)
				}
				transitions["retries in all"] += retries
				if retries == 0 {
					transitions["candidates that end without a trial"]++
				}
				trials += retries
				maxRetries, maxSteps = max(maxRetries, retries), max(maxSteps, steps)
			}
			for _, violation := range on.violations {
				problem("scenario %d: %s: %s", i, violation, scenario)
			}
			for _, violation := range off.violations {
				problem("scenario %d, without the retry: %s: %s", i, violation, scenario)
			}
			// The plugins saw as many tasks allocated and not deallocated as the jobs hold.
			if got := off.counts.allocates - off.counts.deallocates; got != off.held() {
				problem("scenario %d, without the retry: %d tasks stay allocated for the plugins, the jobs hold %d: %s", i, got, off.held(), scenario)
			}
			if got := on.counts.allocates - on.counts.deallocates; got != on.held() {
				problem("scenario %d: %d tasks stay allocated for the plugins, the jobs hold %d: %s", i, got, on.held(), scenario)
			}
			if trials == 0 && off.counts != on.counts {
				problem("scenario %d: the callbacks differ although no trial of the retry was made: %+v, %+v: %s", i, off.counts, on.counts, scenario)
			}
			if trials > 0 && off.counts == on.counts {
				// The trials reached no task: their subJobs had no HyperNode left to be tried in.
				transitions["sessions with trials of the retry and the same callbacks"]++
			}
			names := make([]string, 0, len(off.jobs))
			for name := range off.jobs {
				names = append(names, name)
			}
			sort.Strings(names)
			// The jobs of a session take turns, so a job that the retry places
			// can change what the others find. A session in which the retry
			// places no job is the same session, apart from the record of the
			// jobs that were tried again.
			placedByRetry := false
			for _, name := range names {
				if off.jobs[name].class == "nothing" && on.jobs[name].class != "nothing" {
					placedByRetry = true
				}
			}
			if placedByRetry && trials == 0 {
				problem("scenario %d: a job is placed with the argument although no trial of the retry was made: %s", i, scenario)
			}
			for _, name := range names {
				a, b := off.jobs[name], on.jobs[name]
				if placedByRetry {
					if a.class == "nothing" && b.class != "nothing" {
						transitions[fmt.Sprintf("job: %s -> %s (by the retry)", a.class, b.class)]++
						continue
					}
					transitions[fmt.Sprintf("other job of a session in which the retry places one: %s -> %s", a.class, b.class)]++
					if a.class != b.class || a.placed != b.placed {
						transitions["other job of a session in which the retry places one: differs"]++
					}
					continue
				}
				transitions[fmt.Sprintf("job: %s -> %s", a.class, b.class)]++
				switch {
				case a.class != "nothing":
					// A job that the search places is left as without the retry.
					if a != b {
						problem("scenario %d %s: a job that is %s without the retry differs with it:\n%+v\n%+v\n%s", i, name, a.class, a, b, scenario)
					}
				default:
					if a.report != b.report || a.state != b.state {
						problem("scenario %d %s: a job that stays unplaced reports or is left differently:\n%s\n---\n%s\n%s", i, name, a.report+"\n"+a.state, b.report+"\n"+b.state, scenario)
					}
					switch {
					case a.record == b.record:
						transitions["unplaced: same record"]++
					case b.record == "not recorded":
						transitions["unplaced: recorded -> not recorded"]++
						if trials == 0 {
							problem("scenario %d %s: a job that was not tried again is not recorded: %q", i, name, a.record)
						}
					default:
						// A job of which a candidate was left out for its resources has its record
						// completed with a rejection by the resources that names no node.
						if leftOut && a.record != "not recorded" && p9CompletedRecord(a.record, b.record) {
							transitions["unplaced: record completed with a rejection that names no node"]++
						} else {
							problem("scenario %d %s: record differs: %q -> %q", i, name, a.record, b.record)
						}
					}
				}
			}
			if !placedByRetry {
				if off.nodes != on.nodes {
					problem("scenario %d: nodes differ although no job is placed by the retry:\n%s\n---\n%s\n%s", i, off.nodes, on.nodes, scenario)
				}
				if off.counts != on.counts {
					transitions["same outcome, more callbacks (tried again)"]++
				}
			}
			if off.counts != on.counts {
				retriedSessions++
				attemptsOff += off.counts.taskAttempts
				attemptsOn += on.counts.taskAttempts
				if off.counts.taskAttempts > 0 {
					maxRatio = max(maxRatio, float64(on.counts.taskAttempts)/float64(off.counts.taskAttempts))
				}
				if on.held() < off.held() {
					if len(names) == 1 {
						problem("scenario %d: fewer tasks stay allocated with the retry", i)
					}
					if os.Getenv("P9_SHOW_FEWER") != "" {
						fmt.Printf("FEWER scenario %d: %s\noff: %s\non: %s\n", i, scenario, off.dump(), on.dump())
					}
					transitions["sessions with fewer tasks held in all"]++
				}
				if on.held() > off.held() {
					transitions["sessions with more tasks held in all"]++
				}
			}
		}
		keys := make([]string, 0, len(transitions))
		for key := range transitions {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		fmt.Printf("## %s\n", keySet.name)
		for _, key := range keys {
			fmt.Printf("  %-58s %d\n", key, transitions[key])
		}
		fmt.Printf("  sessions with other callback counts: %d; task attempts there: %d -> %d; at most x%.2f in one session; at most %d retries in a candidate, %d steps\n",
			retriedSessions, attemptsOff, attemptsOn, maxRatio, maxRetries, maxSteps)
		for _, p := range problems {
			t.Errorf("%s: %s", keySet.name, p)
		}
	}
}

// p9StepsOf returns, for the job with the given ID, the number of its SubGroups with the subJob of its loose pods,
// and the steps the retry makes at most by the kinds the scenario gives its SubGroups: the SubGroups of a policy
// that select the same nodes, have as many pods and the same priority are of one kind, a SubGroup with pods that run
// is a kind of its own, and a kind of m SubGroups takes 1 + ceil(log2(m)) steps.
func p9StepsOf(scenario p9Scenario, id string) (subGroups, byKinds int, found bool) {
	for _, job := range scenario.jobs {
		if searchTestNamespace+"/"+job.name != id {
			continue
		}
		steps := func(members int) int {
			steps := 1
			for promoted := 1; promoted < members; promoted *= 2 {
				steps++
			}
			return steps
		}
		for p, policy := range job.policies {
			subGroups += policy.subGroups
			members := map[string]int{}
			for g := 0; g < policy.subGroups; g++ {
				kind := fmt.Sprintf("%t/%d", policy.pool[g], policy.extra[g])
				if len(policy.priority) > 0 {
					kind += fmt.Sprintf("/%d", policy.priority[g])
				}
				if job.running && p == 0 && g == 0 {
					kind = "running"
				}
				members[kind]++
			}
			for _, count := range members {
				byKinds += steps(count)
			}
		}
		if job.loose > 0 {
			subGroups++
			byKinds++
		}
		return subGroups, byKinds, true
	}
	return 0, 0, false
}
