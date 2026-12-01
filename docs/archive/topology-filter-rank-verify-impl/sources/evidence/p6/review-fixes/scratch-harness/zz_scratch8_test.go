package allocate

import (
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"

	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"

	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
)

// Compares, with the unschedulable job cache, what is recorded for the job
// with and without the rank for jobs with SubGroups.
func TestScratchCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	n := 500
	if v := os.Getenv("SCRATCH_N"); v != "" {
		n, _ = strconv.Atoi(v)
	}
	seed, _ := strconv.ParseInt(os.Getenv("SCRATCH_SEED"), 10, 64)
	r := rand.New(rand.NewSource(seed))
	stats := map[string]int{}
	run := func(s scratchScenario, keys ...string) (scratchResult, string, bool) {
		fake := &fakeUnschedulableCacheForAllocate{}
		fixture := s.build()
		fixture.sessionOptions = []framework.SessionOption{framework.WithUnschedulableJobCache(fake)}
		callbacks := &searchCallbacks{}
		ssn, closeFn := fixture.run(callbacks, keys...)
		res := scratchCollect(ssn, fixture.tree, callbacks)
		closeFn()
		rejections, recorded := fake.recorded[searchTestJobID()]
		var lines []string
		for _, rejection := range rejections {
			tasks := make([]string, 0, len(rejection.Tasks))
			for _, task := range rejection.Tasks {
				tasks = append(tasks, string(task))
			}
			sort.Strings(tasks)
			keys := make([]string, 0, len(rejection.HintKeys))
			for _, key := range rejection.HintKeys {
				keys = append(keys, fmt.Sprintf("%v", key))
			}
			sort.Strings(keys)
			lines = append(lines, fmt.Sprintf("%s/%v tasks=%v keys=%v", rejection.Plugin, rejection.Source, tasks, keys))
		}
		sort.Strings(lines)
		return res, strings.Join(lines, "\n"), recorded
	}
	for i := 0; i < n; i++ {
		s := scratchRandom(r)
		for _, fitBound := range []bool{false, true} {
			base := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}
			if fitBound {
				base = append(base, conf.EnableHyperNodeFitBoundKey)
			}
			off, offRecord, offRecorded := run(s, base...)
			on, onRecord, onRecorded := run(s, append(base, conf.EnableSubGroupJobRankVerifyKey)...)
			key := fmt.Sprintf("fitBound=%t", fitBound)
			stats[key+" total"]++
			if off.placed+off.pipelined == 0 && on.placed+on.pipelined == 0 {
				stats[key+" both-unplaced"]++
				if offRecorded {
					stats[key+" both-unplaced recorded(off)"]++
				}
				if offRecorded != onRecorded || offRecord != onRecord {
					stats[key+" UNPLACED-RECORD-DIFF"]++
					t.Errorf("case %d %s: record of an unplaced job differs\n%s\noff(%t):\n%s\non(%t):\n%s", i, key, s, offRecorded, offRecord, onRecorded, onRecord)
				}
				continue
			}
			stats[key+" placed"]++
			if !strings.Contains(off.status, "Pending") && offRecorded {
				stats[key+" placed: no task is left pending and the job is recorded, without the rank"]++
			}
			if !strings.Contains(on.status, "Pending") && onRecorded {
				stats[key+" placed: no task is left pending and the job is recorded, with the rank"]++
			}
			if strings.Contains(off.status, "Pending") && offRecorded && s.jobTier == 0 {
				stats[key+" placed: tasks are left pending, the job has no topology of its own and is recorded, without the rank"]++
			}
			if strings.Contains(on.status, "Pending") && onRecorded && s.jobTier == 0 {
				stats[key+" placed: tasks are left pending, the job has no topology of its own and is recorded, with the rank"]++
			}
			switch {
			case offRecorded && !onRecorded:
				stats[key+" placed: recorded only without the rank"]++
			case !offRecorded && onRecorded:
				stats[key+" placed: RECORDED ONLY WITH THE RANK"]++
				t.Logf("case %d %s: recorded only with the rank\n%s\noff: %s\non: %s\nrecord:\n%s", i, key, s, off.status, on.status, onRecord)
			case offRecorded && onRecorded:
				stats[key+" placed: recorded by both"]++
			}
		}
	}
	var keys []string
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%-115s %d", k, stats[k])
	}
}
