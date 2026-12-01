package allocate

import (
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"testing"

	"volcano.sh/volcano/pkg/scheduler/conf"
)

// Dumps the result of every scenario for the key sets that exist on the baseline.
func TestScratchDump(t *testing.T) {
	out := os.Getenv("SCRATCH_OUT")
	if out == "" {
		t.Skip()
	}
	n, _ := strconv.Atoi(os.Getenv("SCRATCH_N"))
	seed, _ := strconv.ParseInt(os.Getenv("SCRATCH_SEED"), 10, 64)
	r := rand.New(rand.NewSource(seed))
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	keySets := [][]string{
		{conf.EnableDeterministicTieBreakKey},
		{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey},
		{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeFitBoundKey},
		{conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey},
	}
	for i := 0; i < n; i++ {
		s := scratchRandom(r)
		s.plain = os.Getenv("SCRATCH_PLAIN") != ""
		for k, keys := range keySets {
			res := scratchRun(t, s, keys...)
			fmt.Fprintf(f, "case %d keys %d\n%s\n%s\n%+v\n", i, k, res.status, res.describe, res.counts)
		}
	}
}
