package allocate

import (
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strconv"
	"testing"

	"volcano.sh/volcano/pkg/scheduler/conf"
)

// Jobs without SubGroup policy must not see the argument that ranks the
// HyperNodes of jobs with SubGroups: every scenario is run with
// hyperNodeRankVerify (+ hyperNodeFitBound) and with subGroupJobRankVerify in
// addition, and the statuses, nodes, messages and callback counts are compared.
func TestScratchPlainJobs(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("SCRATCH_N"))
	if n == 0 {
		t.Skip()
	}
	seed, _ := strconv.ParseInt(os.Getenv("SCRATCH_SEED"), 10, 64)
	r := rand.New(rand.NewSource(seed))
	stats := map[string]int{}
	for i := 0; i < n; i++ {
		s := scratchRandom(r)
		s.plain = true
		for _, fitBound := range []bool{false, true} {
			base := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}
			if fitBound {
				base = append(base, conf.EnableHyperNodeFitBoundKey)
			}
			off := scratchRun(t, s, base...)
			on := scratchRun(t, s, append(base, conf.EnableSubGroupJobRankVerifyKey)...)
			key := fmt.Sprintf("fitBound=%t", fitBound)
			stats[key+" total"]++
			stats[key+" class "+off.class]++
			if off.status != on.status || off.describe != on.describe || off.counts != on.counts {
				stats[key+" DIFFERENT"]++
				t.Errorf("case %d %s differs\n%s\noff: %s\non: %s", i, key, s, off.status, on.status)
			}
		}
	}
	var keys []string
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		t.Logf("%-40s %d", k, stats[k])
	}
}
