// Reuse the unmodified G2 workload generator, independent placement oracle
// and production allocate path. Only vary relative creation timestamps.
package allocate

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"os"
	"strings"
	"testing"
	"time"
	sv "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
)

type orderRecord struct {
	Seed                       int
	Routed                     bool
	MinTier                    int
	JobTier                    int
	Sizes                      []int64
	Normal, Descending         map[string]string
	NormalTier, DescendingTier int
}

func TestAllocateMixedTaskOrder(t *testing.T) {
	start := g2EnvInt(t, "START")
	require.Greater(t, start, 0)
	out, err := os.Create(os.Getenv("RESULT"))
	require.NoError(t, err)
	defer out.Close()
	enc := json.NewEncoder(out)
	cfg := g2Config{name: "all", keys: []string{"deterministicTieBreakEnable", "hyperNodeRankVerifyEnable", "hyperNodeDecisionRecordEnable", "hyperNodeQueueNodeFilterEnable", "subJobOrderRetryEnable", "subGroupJobRankVerifyEnable", "hyperNodeFitBoundEnable"}, region: true}
	for i := start; i < start+100; i++ {
		s := genSingleJobScenario(int64(i))
		if !mixSizes(s, int64(i)) {
			continue
		}
		p := extractOracleProblem(s.tc)
		r := orderRecord{Seed: i, MinTier: p.minTier(), JobTier: p.jobTier}
		for _, pg := range s.tc.PodGroups {
			if pg.Name == "job" {
				r.Routed = p.jobTier > 0 || pg.Spec.TopologyAffinity != nil
			}
		}
		desc := genSingleJobScenario(int64(i))
		require.True(t, mixSizes(desc, int64(i)))
		for _, pod := range desc.tc.Pods {
			if pod.Annotations[sv.KubeGroupNameAnnotationKey] != "job" {
				continue
			}
			require.True(t, strings.HasPrefix(pod.Name, "job-plain-p"))
			cpu := pod.Spec.Containers[0].Resources.Requests.Cpu().Value()
			r.Sizes = append(r.Sizes, cpu)
			// CompareTask breaks ties for nonnumeric suffixes by timestamp
			// then UID. The values used here are synthetic, never API writes.
			pod.CreationTimestamp = metav1.NewTime(time.Unix(1700000000-cpu, 0))
		}
		require.Equal(t, p, extractOracleProblem(desc.tc), "same feasible set at seed %d", i)
		r.Normal = g2Run(s, cfg)
		r.Descending = g2Run(desc, cfg)
		checkedTier := func(placed map[string]string) int {
			if len(placed) == 0 {
				return 0
			}
			require.Len(t, placed, s.pods, "partial gang at %d", i)
			require.Empty(t, illegalPlacement(s.tc, placed), "illegal placement at %d", i)
			require.Positive(t, r.MinTier, "oracle mismatch at %d", i)
			tier := placementTier(placed)
			require.GreaterOrEqual(t, tier, r.MinTier)
			return tier
		}
		r.NormalTier = checkedTier(r.Normal)
		r.DescendingTier = checkedTier(r.Descending)
		require.NoError(t, enc.Encode(r))
	}
}
