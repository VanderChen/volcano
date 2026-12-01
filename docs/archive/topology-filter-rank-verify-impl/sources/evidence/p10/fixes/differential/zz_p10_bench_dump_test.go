/*
Copyright 2026 The Volcano Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package allocate

// Scratch harness of the P10 fix round (task 015). Not part of the commits.
// TestP10BenchDump runs the benchmark workloads of the package, those of the
// tests and some rows of BenchmarkAllocateWithHyperNodeSearch, with six sets
// of arguments that all have the deterministic tie-break, and writes what
// every session leaves to the file named by P10_OUT. It compiles on the base
// a3f12ac8e and on the tip; the two dumps are compared.
//
// The workload whose racks have more nodes than a pod evaluates goes to a
// file of its own, P10_OUT with the suffix .sampled: which nodes are sampled
// differs between two runs of one binary.

import (
	"fmt"
	"os"
	"testing"

	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
)

func TestP10BenchDump(t *testing.T) {
	out, err := os.Create(os.Getenv("P10_OUT"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	sampled, err := os.Create(os.Getenv("P10_OUT") + ".sampled")
	if err != nil {
		t.Fatal(err)
	}
	defer sampled.Close()
	type workloadCase struct {
		name     string
		shape    searchBenchShape
		workload searchBenchWorkload
	}
	var cases []workloadCase
	for _, tt := range searchBenchTestCases() {
		cases = append(cases, workloadCase{name: "test/" + tt.name, shape: tt.shape, workload: tt.workload})
	}
	cases = append(cases,
		workloadCase{name: "bench/rack-jobs", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 20, tasks: 8}},
		workloadCase{name: "bench/rack-jobs-sampled", shape: searchBenchShape{zones: 2, racksPerZone: 4, nodesPerRack: 128}, workload: searchBenchWorkload{jobs: 20, tasks: 8}},
		workloadCase{name: "bench/subgroup-jobs-one-rack", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 4}},
		workloadCase{name: "bench/subgroup-jobs-zone", shape: searchBenchShape{zones: 2, racksPerZone: 32, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 8}},
		workloadCase{name: "bench/subgroup-jobs-releasing-zone", shape: searchBenchShape{zones: 16, racksPerZone: 8, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 8, releasingZones: 1}},
		workloadCase{name: "bench/fragmented-subgroups", shape: searchBenchShape{zones: 4, racksPerZone: 16, nodesPerRack: 16}, workload: searchBenchWorkload{jobs: 8, subGroups: 4, tasks: 4, fragmented: true}},
		workloadCase{name: "bench/short-of-rack", shape: searchBenchShape{zones: 2, racksPerZone: 32, nodesPerRack: 1}, workload: searchBenchWorkload{jobs: 1, policies: 2, subGroups: 16, tasks: 8, shortOfRack: shortOfRackByPool}},
	)
	tie := conf.EnableDeterministicTieBreakKey
	keySets := []struct {
		name string
		keys []string
	}{
		{"tie", []string{tie}},
		{"tie+rank", []string{tie, conf.EnableHyperNodeRankVerifyKey}},
		{"tie+rank+fit", []string{tie, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey}},
		{"tie+rank+fit+sg", []string{tie, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey, conf.EnableSubGroupJobRankVerifyKey}},
		{"all-but-record", []string{tie, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey, conf.EnableSubGroupJobRankVerifyKey,
			conf.EnableHyperNodeQueueNodeFilterKey, conf.EnableSubJobOrderRetryKey}},
		{"all", []string{tie, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey, conf.EnableSubGroupJobRankVerifyKey,
			conf.EnableHyperNodeQueueNodeFilterKey, conf.EnableSubJobOrderRetryKey, conf.EnableHyperNodeDecisionRecordKey}},
	}
	sessions := 0
	for _, c := range cases {
		for _, keySet := range keySets {
			func() {
				fixture := newSearchBenchFixture(t, c.shape, c.workload)
				defer cache.ShutdownMockSchedulerCache(fixture.cache)
				ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(keySet.keys...))
				defer framework.CloseSession(ssn)
				New().Execute(ssn)
				file := out
				if c.shape.nodesPerRack > 100 {
					file = sampled
				}
				fmt.Fprintf(file, "### %s racks=%d nodes=%d %s / %s\n%s\n%s\ncallbacks %+v\n", c.name, c.shape.racks(), c.shape.nodes(), c.workload, keySet.name,
					describeSearchResult(ssn), describeSearchState(ssn), fixture.callbacks.counts())
				sessions++
			}()
		}
	}
	fmt.Printf("sessions %d\n", sessions)
}
