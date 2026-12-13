package allocate

import (
	"fmt"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	sv "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	nta "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
)

func TestAllocateUnresolvedTierNames(t *testing.T) {
	for _, mode := range []string{"absent", "numericZone", "unknownJob", "unknownRule"} {
		for _, usable := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/usable=%v", mode, usable), func(t *testing.T) {
				logs := collectLogs(t, "4")
				f := antiAffinityScenario{tasks: 4, subGroups: rackSubGroups}.fixture(usable)
				pg := f.podGroups[1]
				switch mode {
				case "numericZone":
					tier := searchTestZoneTier
					pg.Spec.NetworkTopology = &sv.NetworkTopologySpec{Mode: sv.HardNetworkTopologyMode, HighestTierAllowed: &tier}
				case "unknownJob":
					pg.Spec.NetworkTopology = &sv.NetworkTopologySpec{Mode: sv.HardNetworkTopologyMode, HighestTierName: "retired-zone"}
				case "unknownRule":
					term := &pg.Spec.TopologyAffinity.PodGroupAntiAffinity.Required[0]
					term.TopologyTier = nil
					term.TopologyTierName = "retired-zone"
				}
				ssn := f.execute(t, &searchCallbacks{}, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeDecisionRecordKey, conf.EnableDeterministicTieBreakKey)
				job := ssn.Jobs[searchTestJobID()]
				placed := placedNodes(job)
				t.Logf("placed=%v ready=%t summary=%q fit=%s", placed, ssn.JobReady(job), job.SearchSummary, job.FitError())
				for _, line := range strings.Split(logs.take(), "\n") {
					if strings.Contains(line, "retired-zone") || strings.Contains(line, "hyperNode for job") {
						t.Log(line)
					}
				}
				for _, name := range placed {
					assert.NotEqual(t, rackTreeZone(0), f.tree.zoneOfNode(name))
				}
				if mode == "absent" && usable {
					require.Len(t, placed, 4)
				} else {
					require.Empty(t, placed, "a declared hard zone constraint should not permit placement across zones")
				}
			})
		}
	}
}

// Same state and tie round throughout. The production plugin iterates resource
// maps. 256 calls sample different map iteration orders with no retries on error.
func TestRankHyperNodesRepeatedResourceScores(t *testing.T) {
	const card = "example.com/card"
	for _, extended := range []bool{false, true} {
		t.Run(fmt.Sprintf("threeResources=%v", extended), func(t *testing.T) {
			tree := newRackTree([]int{2}, 1, api.BuildResourceList("10", "10Gi", api.ScalarResource{Name: "pods", Value: "10"}, api.ScalarResource{Name: card, Value: "10"}))
			pg, pods := searchTestRackJob(1, api.BuildResourceList("1", "2Gi", api.ScalarResource{Name: card, Value: "3"}))
			tiers := searchTestTiers()
			if extended {
				for i, p := range tiers[1].Plugins {
					if p.Name == nta.PluginName {
						tiers[1].Plugins[i].Arguments = map[string]interface{}{nta.HyperNodeBinPackResources: card}
					}
				}
			}
			f := searchFixture{tree: tree, podGroups: []*sv.PodGroup{pg}, pods: pods, tiers: tiers}
			ssn, test := f.open(&searchCallbacks{}, conf.EnableHyperNodeRankVerifyKey, conf.EnableDeterministicTieBreakKey)
			defer test.Close()
			a := New()
			a.session = ssn
			a.parseArguments(ssn)
			a.resetTieRounds()
			j := ssn.Jobs[searchTestJobID()]
			a.tieRounds.begin(ssn.UID, j)
			a.view = a.newNodeView(j.UID)
			racks := []*api.HyperNodeInfo{ssn.HyperNodes[rackTreeRack(0, 0)], ssn.HyperNodes[rackTreeRack(0, 1)]}
			counts, orders := map[string]int{}, map[string]int{}
			for i := 0; i < 256; i++ {
				ranked, ok := a.rankHyperNodesForJob(j, j.SubJobs[j.DefaultSubJobID()], racks, nil)
				require.True(t, ok)
				require.Len(t, ranked, 2)
				counts[ranked[0].hyperNode.Name]++
				orders[describeRanked(ranked)]++
			}
			t.Logf("round=%d first=%v ordered scores=%v", a.tieRounds.of(j.UID), counts, orders)
			assert.Len(t, counts, 1, "fixed round and identical nodes")
			assert.Len(t, orders, 1, "same scores for identical inputs")
		})
	}
}
