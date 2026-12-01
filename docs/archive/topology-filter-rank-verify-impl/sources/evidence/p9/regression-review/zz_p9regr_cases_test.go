package allocate

// Scratch tests of the P9 regression analyst (task 015): hand-made cases for
// the unschedulable job cache and constructions for the cost. Never
// committed. They print what happens and assert nothing: the report reads the
// output. They use the helpers of zz_p9regr_test.go.

import (
	"fmt"
	"os"
	"sort"
	"strings"
	"testing"

	v1 "k8s.io/api/core/v1"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/client-go/tools/record"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	fwk "k8s.io/kube-scheduler/framework"
	"k8s.io/utils/ptr"

	"volcano.sh/apis/pkg/apis/scheduling"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
)

func regrOne(cpu int, pool bool) regrGroup {
	return regrGroup{Cpus: []int{cpu}, Roles: []string{"w"}, Pool: pool}
}

type regrCacheCase struct {
	name     string
	scenario regrScenario
	// deletions are the nodes whose occupant is deleted after the second
	// session, one run per entry.
	deletions []string
}

func regrCacheCases() []regrCacheCase {
	node := func(rack int) string { return rackTreeNode(0, rack, 0) }
	base := func(racks int, used map[string]int, pool ...int) regrScenario {
		s := regrScenario{Family: "sub", RacksInZone: []int{racks}, NodesPerRack: 1, Used: used, Terminating: map[string]int{},
			Pool: map[string]bool{}, Tainted: map[string]bool{}, Other: map[string]bool{}, AnchorZone: -1}
		for _, rack := range pool {
			s.Pool[rackTreeRack(0, rack)] = true
		}
		return s
	}
	var cases []regrCacheCase

	// x fits any rack, y and z select pool a, which is rack 0 with 2 CPUs
	// free. Whatever the order, one of y and z has no room.
	s := base(3, map[string]int{node(0): 6, node(2): 3}, 0)
	s.Jobs = []regrJob{{Name: "job0", Policies: []regrPolicy{
		{Tier: 1, Size: 1, MinGroups: 1, Groups: []regrGroup{regrOne(2, false)}},
		{Tier: 1, Size: 1, MinGroups: 2, Groups: []regrGroup{regrOne(2, true), regrOne(2, true)}},
	}}}
	cases = append(cases, regrCacheCase{name: "C1 tried again and still unplaced", scenario: s, deletions: []string{node(0), node(2)}})

	// Two SubGroups of one kind of 6 CPUs that select pool a (racks 0 and
	// 1); rack 1 has 4 CPUs free, rack 2 is not of the pool.
	s = base(3, map[string]int{node(1): 4, node(2): 2}, 0, 1)
	s.Jobs = []regrJob{{Name: "job0", Policies: []regrPolicy{
		{Tier: 1, Size: 1, MinGroups: 2, Groups: []regrGroup{regrOne(6, true), regrOne(6, true)}},
	}}}
	cases = append(cases, regrCacheCase{name: "C2 SubGroups of one kind, one rack short", scenario: s, deletions: []string{node(1), node(2)}})

	// As C2 with the job limited to the zone and minResources, so that the
	// racks are no candidates and nothing is left out for its resources.
	s = base(3, map[string]int{node(1): 4, node(2): 2}, 0, 1)
	s.Jobs = []regrJob{{Name: "job0", Mode: "hard", MinRes: true, Policies: []regrPolicy{
		{Tier: 1, Size: 1, MinGroups: 2, Groups: []regrGroup{regrOne(6, true), regrOne(6, true)}},
	}}}
	cases = append(cases, regrCacheCase{name: "C2z the same job, hard in the zone with minResources", scenario: s, deletions: []string{node(1), node(2)}})

	// x fits rack 1 (2 CPUs free); y and z select pool a, which is rack 0 and
	// full. The job asks for 3 CPUs where 2 are free.
	s = base(3, map[string]int{node(0): 8, node(1): 6, node(2): 8}, 0)
	s.Jobs = []regrJob{{Name: "job0", Policies: []regrPolicy{
		{Tier: 1, Size: 1, MinGroups: 1, Groups: []regrGroup{regrOne(1, false)}},
		{Tier: 1, Size: 1, MinGroups: 2, Groups: []regrGroup{regrOne(1, true), regrOne(1, true)}},
	}}}
	cases = append(cases, regrCacheCase{name: "C3 every candidate short of free resources", scenario: s, deletions: []string{node(0), node(2)}})

	// x fits any rack and takes rack 0 (2 CPUs free); y selects pool a (rack
	// 0), has two pods and is placed with one; the job needs x and one pod of
	// y. With y first the job is ready, and the second pod of y is left.
	s = base(3, map[string]int{node(0): 6, node(2): 3}, 0)
	s.Jobs = []regrJob{{Name: "job0", MinMember: 2, Policies: []regrPolicy{
		{Tier: 1, Size: 1, MinGroups: 1, Groups: []regrGroup{regrOne(2, false)}},
		{Tier: 1, Size: 1, MinGroups: 1, Groups: []regrGroup{{Cpus: []int{2, 2}, Roles: []string{"w", "w"}, Pool: true}}},
	}}}
	cases = append(cases, regrCacheCase{name: "C4 placed by the retry with a pod left", scenario: s, deletions: []string{node(0), node(2)}})
	return cases
}

// TestP9RegrCacheCases runs four sessions on one scheduler cache with the
// unschedulable job cache of the scheduler (REGR_CACHE=0: without it), for
// each hand-made case, with and without the argument, and for each deletion:
// two sessions, then the occupant of a node is deleted, then two sessions.
func TestP9RegrCacheCases(t *testing.T) {
	realCache := regrEnv("REGR_CACHE", 1) == 1
	if realCache {
		featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	}
	logs := regrCollectLogs(t, "4", false)
	t.Cleanup(framework.CleanupPluginBuilders)
	out, err := os.Create(os.Getenv("REGR_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	keySets := regrKeySetsOfEnv()
	for _, tt := range regrCacheCases() {
		fmt.Fprintf(out, "\n### %s\n", tt.name)
		for _, keySet := range keySets {
			for _, retry := range []bool{false, true} {
				for _, deletion := range tt.deletions {
					built := tt.scenario.build(keySet.usableRegion)
					updater := &regrStatusUpdater{pods: map[string]*v1.Pod{}, pgStatus: map[api.JobID]scheduling.PodGroupStatus{}}
					recorder := &record.FakeRecorder{Events: make(chan string, 1<<16)}
					schedulerCache := regrNewCache(t, built, updater, recorder)
					callbacks := &searchCallbacks{}
					plugins := searchPluginBuilders(callbacks)
					for name, builder := range built.fixture.plugins {
						plugins[name] = builder
					}
					uthelper.RegisterPlugins(plugins)
					var options []framework.SessionOption
					var jobCache *unschedulable.JobCache
					if realCache {
						jobCache = unschedulable.NewJobCache(0)
						options = append(options, framework.WithUnschedulableJobCache(jobCache))
					}
					action := New()
					fmt.Fprintf(out, "## [%s] argument=%t cache=%t, deleted after session 2: occupant of %s\n", keySet.name, retry, realCache, deletion)
					for session := 1; session <= 4; session++ {
						ssn := framework.OpenSession(schedulerCache, built.fixture.tiers, searchConfiguration(regrKeys(keySet, retry)...), options...)
						job := ssn.Jobs[api.JobID(searchTestNamespace+"/job0")]
						skip := fmt.Sprintf("leaves out: job=%t tasks=%d", job.Skip.Allocate, len(job.Skip.Tasks))
						cached := "-"
						if jobCache != nil {
							cached = regrDescribeRejections(jobCache.CachedRejections(job), len(jobCache.CachedRejections(job)) > 0)
						}
						before := callbacks.counts()
						logs.on.Store(true)
						action.Execute(ssn)
						logs.on.Store(false)
						dump := regrSessionDump{}
						regrDescribe(ssn, tt.scenario, built, &dump)
						attempts := callbacks.counts().taskAttempts - before.taskAttempts
						framework.CloseSession(ssn)
						built.ledger.carry()
						pods, podGroups := updater.settle(schedulerCache)
						var ends []string
						for _, end := range regrEnds(logs.take()) {
							ends = append(ends, fmt.Sprintf("%s:%d:%s(kinds=%d)", end.HyperNode, end.Retries, end.End, end.Kinds))
						}
						fmt.Fprintf(out, "  session %d: cache %s; record at the start: %s\n             -> %s, placed [%s], task attempts %d, retry [%s], writes: %d pods, %d PodGroups%s\n",
							session, skip, cached, dump.Jobs["job0"].Class, dump.Jobs["job0"].Placed, attempts, strings.Join(ends, " "), len(pods), len(podGroups),
							map[bool]string{true: " VIOLATIONS " + strings.Join(dump.Violations, "; "), false: ""}[len(dump.Violations) > 0])
						if session == 2 {
							for _, pod := range built.occupants {
								if pod.Spec.NodeName == deletion {
									schedulerCache.DeletePod(pod)
									if jobCache != nil {
										jobCache.OnEvent(fwk.ClusterEvent{Resource: fwk.Pod, ActionType: fwk.Delete}, pod, nil)
									}
								}
							}
						}
					}
					cache.ShutdownMockSchedulerCache(schedulerCache)
				}
			}
		}
	}
}

// regrUndeclared is a plugin that filters and does not declare what it reads
// of a pod: a plugin written before the declaration existed.
type regrUndeclared struct{}

func (regrUndeclared) Name() string { return "regr-undeclared" }

func (regrUndeclared) OnSessionOpen(ssn *framework.Session) {
	ssn.AddPredicateFn("regr-undeclared", func(*api.TaskInfo, *api.NodeInfo) error { return nil })
}

func (regrUndeclared) OnSessionClose(*framework.Session) {}

// regrCostScenario is a cluster of zones of racks of one node, in which the
// last rack of every zone is not of pool a, and jobs that must fit a zone,
// with as many SubGroups of one pod as a zone has racks. Every pod selects
// pool a and fills more than half a node, so a zone is one rack short for a
// job, by what the pods select: the free resources do not tell.
func regrCostScenario(zones, racks, jobs int, distinct bool) regrScenario {
	s := regrScenario{Family: "sub", NodesPerRack: 1, Used: map[string]int{}, Terminating: map[string]int{},
		Pool: map[string]bool{}, Tainted: map[string]bool{}, Other: map[string]bool{}, AnchorZone: -1}
	for zone := 0; zone < zones; zone++ {
		s.RacksInZone = append(s.RacksInZone, racks)
		for rack := 0; rack < racks-1; rack++ {
			s.Pool[rackTreeRack(zone, rack)] = true
		}
	}
	for j := 0; j < jobs; j++ {
		policy := regrPolicy{Tier: 1, Size: 1, MinGroups: racks}
		for g := 0; g < racks; g++ {
			role := "w"
			if distinct {
				role = fmt.Sprintf("w%d", g)
			}
			policy.Groups = append(policy.Groups, regrGroup{Cpus: []int{5}, Roles: []string{role}, Pool: true})
		}
		s.Jobs = append(s.Jobs, regrJob{Name: fmt.Sprintf("job%d", j), Mode: "hard", Policies: []regrPolicy{policy}})
	}
	return s
}

// TestP9RegrCost counts, for constructed pending jobs, the task attempts, the
// trials of the retry and the lines logged at verbosity 3 (the default of the
// Helm chart) by the allocate action of one session, without and with the
// argument. It measures no time.
func TestP9RegrCost(t *testing.T) {
	logs := regrCollectLogs(t, "3", true)
	out, err := os.Create(os.Getenv("REGR_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	tests := []struct {
		name               string
		zones, racks, jobs int
		distinct           bool
		undeclared         bool
	}{
		{name: "1 job, 8 SubGroups of one kind, 2 zones", zones: 2, racks: 8, jobs: 1},
		{name: "1 job, 8 SubGroups of one kind, 2 zones, a plugin that does not declare", zones: 2, racks: 8, jobs: 1, undeclared: true},
		{name: "1 job, 8 SubGroups that are a kind each, 2 zones", zones: 2, racks: 8, jobs: 1, distinct: true},
		{name: "10 jobs, 8 SubGroups that are a kind each, 2 zones", zones: 2, racks: 8, jobs: 10, distinct: true},
		{name: "1 job, 16 SubGroups of one kind, 2 zones, a plugin that does not declare", zones: 2, racks: 16, jobs: 1, undeclared: true},
		{name: "1 job, 16 SubGroups that are a kind each, 2 zones", zones: 2, racks: 16, jobs: 1, distinct: true},
		{name: "1 job, 16 SubGroups that are a kind each, 6 zones", zones: 6, racks: 16, jobs: 1, distinct: true},
		{name: "5 jobs, 16 SubGroups that are a kind each, 6 zones", zones: 6, racks: 16, jobs: 5, distinct: true},
		{name: "1 job, 32 SubGroups that are a kind each, 2 zones", zones: 2, racks: 32, jobs: 1, distinct: true},
	}
	fmt.Fprintf(out, "| Construction | Argument set | Task attempts off -> on | Trials of the retry | Candidates by end | Log lines at -v=3 off -> on | Jobs placed off / on |\n|---|---|---|---|---|---|---|\n")
	for _, tt := range tests {
		for _, keySet := range regrKeySetsOfEnv() {
			var attempts, lines, placed [2]int64
			var trials float64
			ends := map[string]float64{}
			for arm, retry := range []bool{false, true} {
				scenario := regrCostScenario(tt.zones, tt.racks, tt.jobs, tt.distinct)
				built := scenario.build(keySet.usableRegion)
				if tt.undeclared {
					built.fixture.tiers[1].Plugins = append(built.fixture.tiers[1].Plugins, conf.PluginOption{Name: "regr-undeclared", EnabledPredicate: ptr.To(true)})
					built.fixture.plugins["regr-undeclared"] = func(framework.Arguments) framework.Plugin { return regrUndeclared{} }
				}
				callbacks := &searchCallbacks{}
				trialsBefore, candidatesBefore := regrRetryCounters()
				ssn, test := built.fixture.open(callbacks, regrKeys(keySet, retry)...)
				logs.on.Store(true)
				test.Run([]framework.Action{New()})
				logs.on.Store(false)
				dump := regrSessionDump{}
				regrDescribe(ssn, scenario, built, &dump)
				for _, job := range dump.Jobs {
					if job.Class != "nothing" {
						placed[arm]++
					}
				}
				test.Close()
				attempts[arm] = callbacks.counts().taskAttempts
				lines[arm] = int64(len(logs.take()))
				if retry {
					after, candidates := regrRetryCounters()
					trials = after - trialsBefore
					for reason, count := range candidates {
						if count != candidatesBefore[reason] {
							ends[reason] = count - candidatesBefore[reason]
						}
					}
				}
				if len(dump.Violations) > 0 {
					t.Errorf("%s: %v", tt.name, dump.Violations)
				}
			}
			var reasons []string
			for reason, count := range ends {
				reasons = append(reasons, fmt.Sprintf("%s %.0f", reason, count))
			}
			sort.Strings(reasons)
			fmt.Fprintf(out, "| %s | %s | %d -> %d (x %.1f) | %.0f | %s | %d -> %d (x %.1f) | %d / %d |\n", tt.name, keySet.name, attempts[0], attempts[1],
				float64(attempts[1])/float64(max(1, attempts[0])), trials, strings.Join(reasons, ", "), lines[0], lines[1], float64(lines[1])/float64(max(1, lines[0])), placed[0], placed[1])
		}
	}
}
