package allocate

import (
	"flag"
	"os"
	"testing"

	"k8s.io/klog/v2"

	"volcano.sh/volcano/pkg/scheduler/conf"
)

// One scenario of the cache comparison, with the log of the search.
func TestScratchOne(t *testing.T) {
	s := scratchScenario{
		racksInZone: []int{1, 1, 2, 1}, nodesPerRack: 2,
		used: map[string]int{"zone-0-rack-0-node-0": 4, "zone-0-rack-0-node-1": 7, "zone-1-rack-0-node-0": 5, "zone-1-rack-0-node-1": 0,
			"zone-2-rack-0-node-0": 1, "zone-2-rack-0-node-1": 8, "zone-2-rack-1-node-0": 6, "zone-2-rack-1-node-1": 6,
			"zone-3-rack-0-node-0": 4, "zone-3-rack-0-node-1": 6},
		tainted:   map[string]bool{"zone-3-rack-0": true},
		subGroups: 4, tasks: 1, taskCPU: []int{4, 4, 1, 1}, jobTier: 0, groupTier: 1, minMember: 1, minSubGroups: 1,
		terminating: "zone-1-rack-0-node-1",
	}
	fs := flag.NewFlagSet("klog", flag.ContinueOnError)
	klog.InitFlags(fs)
	_ = fs.Set("v", os.Getenv("SCRATCH_V"))
	defer func() { _ = fs.Set("v", "0") }()
	base := []string{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey}
	keys := base
	if os.Getenv("SCRATCH_ON") != "" {
		keys = append(keys, conf.EnableSubGroupJobRankVerifyKey)
	}
	res := scratchRun(t, s, keys...)
	t.Logf("keys=%v\n%s\ncounts=%+v\n%s", keys, res.status, res.counts, res.describe)
}
