/*
Round-7 extensibility probe that needs the round-7 tweak (necessary conditions
as a provider list). Compiled only when the tweak overlay is active.
*/

package allocate

import (
	"fmt"
	"testing"

	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// The quota of Q3 raised from "verify only" to "filter too": the plugin also
// reports, per candidate, whether the remaining quota can hold the unit.
func TestExtR7QueueDomainQuotaAsNecessaryCondition(t *testing.T) {
	t.Log(quotaHeader)
	t.Log("|---|---|---|---|---|---|---|---|---|---|---|")
	for _, racks := range []int{4, 16, 32} {
		for _, mode := range []extMode{
			{name: "ranked+fit", rank: true, fit: true},
			{name: "ranked+fit+unifiedView+necessaryCondition", rank: true, fit: true, unified: true},
		} {
			sc := buildQuotaScenario(fmt.Sprintf("q3n-%d-%s", racks, mode.name), racks)
			action := mode.action(t)
			if mode.unified {
				action.necessaryConditions = []NecessaryCondition{
					func(job *api.JobInfo, _ *api.SubJobInfo, pending *util.PriorityQueue, hyperNode string, _ []*api.NodeInfo) string {
						if job.Queue != "q1" {
							return ""
						}
						need := 0.0
						for queue := pending.Clone(); !queue.Empty(); {
							need += queue.Pop().(*api.TaskInfo).Resreq.MilliCPU
						}
						if left := sc.plugin.remaining(hyperNode); need > left {
							return fmt.Sprintf("queue q1 quota in hyperNode %s: %.0fm left, unit needs %.0fm", hyperNode, left, need)
						}
						return ""
					},
				}
			}
			res := runProbe(t, sc.tc, sc.tiers, sc.extra, action, nil)
			logQuotaRow(t, racks, mode.name, sc, action, res)
		}
	}
}
