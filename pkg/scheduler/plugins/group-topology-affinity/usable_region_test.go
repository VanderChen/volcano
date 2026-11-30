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

package grouptopologyaffinity

import (
	"bytes"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"

	"volcano.sh/apis/pkg/apis/scheduling"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// The topology of the usable region tests: the supernodes sn-a, sn-b and sn-c
// under one root, each with two racks of one node. A node is named after its
// rack, node-a1 being the node of rack cab-a1 of sn-a.
var usableRegionTestSupernodes = []string{"a", "b", "c"}

func usableRegionTestTopology() (api.HyperNodeInfoMap, map[int]sets.Set[string], map[string]sets.Set[string]) {
	hyperNodes := api.HyperNodeInfoMap{"root": newTestHyperNode("root", 3, "cluster", "")}
	byTier := map[int]sets.Set[string]{1: sets.New[string](), 2: sets.New[string](), 3: sets.New("root")}
	nodes := map[string]sets.Set[string]{"root": sets.New[string]()}
	for _, supernode := range usableRegionTestSupernodes {
		sn := "sn-" + supernode
		hyperNodes[sn] = newTestHyperNode(sn, 2, "supernode", "root")
		hyperNodes["root"].Children.Insert(sn)
		byTier[2].Insert(sn)
		nodes[sn] = sets.New[string]()
		for _, rack := range []string{"1", "2"} {
			cab, node := "cab-"+supernode+rack, "node-"+supernode+rack
			hyperNodes[cab] = newTestHyperNode(cab, 1, "rack", sn)
			hyperNodes[sn].Children.Insert(cab)
			byTier[1].Insert(cab)
			nodes[cab] = sets.New(node)
			nodes[sn].Insert(node)
			nodes["root"].Insert(node)
		}
	}
	return hyperNodes, byTier, nodes
}

// usableRegionTestNodes lists the nodes of the topology in the order of their
// names, and looseNodes after them: nodes that belong to no HyperNode.
func usableRegionTestNodes(looseNodes ...string) []*api.NodeInfo {
	_, _, members := usableRegionTestTopology()
	names := append(sets.List(members["root"]), looseNodes...)
	nodes := make([]*api.NodeInfo, 0, len(names))
	for _, name := range names {
		nodes = append(nodes, api.NewNodeInfo(util.BuildNode(name, api.BuildResourceList("4", "8Gi"), nil)))
	}
	return nodes
}

// openUsableRegionTestSession opens a session on the topology with the jobs
// and with the plugin, built from the arguments, as the only plugin. change,
// when set, changes the topology before the plugin sees it.
func openUsableRegionTestSession(t *testing.T, arguments framework.Arguments, change func(ssn *framework.Session), jobs ...*api.JobInfo) (*framework.Session, *groupTopologyAffinityPlugin) {
	t.Helper()
	sc := cache.NewCustomMockSchedulerCache("usable-region-test", util.NewFakeBinder(0), util.NewFakeEvictor(0), &util.FakeStatusUpdater{}, nil, nil)
	t.Cleanup(func() { cache.ShutdownMockSchedulerCache(sc) })
	ssn := framework.OpenSession(sc, nil, nil)
	t.Cleanup(func() { framework.CloseSession(ssn) })
	ssn.HyperNodes, ssn.HyperNodesSetByTier, ssn.RealNodesSet = usableRegionTestTopology()
	ssn.HyperNodesTiers = []int{1, 2, 3}
	ssn.HyperNodeTierNameMap = defaultTierNameMap()
	ssn.HyperNodesReadyToSchedule = true
	ssn.HyperNodeGeneration++
	if change != nil {
		change(ssn)
	}
	ssn.Jobs = map[api.JobID]*api.JobInfo{}
	for _, job := range jobs {
		ssn.Jobs[job.UID] = job
	}
	ssn.Tiers = []conf.Tier{{Plugins: []conf.PluginOption{{Name: PluginName, EnabledHyperNodeGradient: ptr.To(true)}}}}
	plugin := New(arguments).(*groupTopologyAffinityPlugin)
	plugin.OnSessionOpen(ssn)
	t.Cleanup(func() { plugin.OnSessionClose(ssn) })
	return ssn, plugin
}

func usableRegionTestTerm(tierName string) scheduling.PodGroupAffinityTerm {
	return scheduling.PodGroupAffinityTerm{
		TopologyTierName: tierName,
		PodGroupSelector: &metav1.LabelSelector{MatchLabels: map[string]string{testGroupLabel: "prod"}},
	}
}

// overlapSupernodes makes node-b1 a member of sn-a as well, so that the
// HyperNodes that hold it are not ancestors of one another.
func overlapSupernodes(ssn *framework.Session) {
	ssn.RealNodesSet["sn-a"].Insert("node-b1")
}

// With the usable region the required terms of a job exclude nodes, and the
// gradient of the plugin no longer excludes HyperNodes from a search for a
// placement. A search for victims gets the HyperNodes by name either way.
func TestUsableRegionGradient(t *testing.T) {
	// A matching PodGroup runs in sn-a. By name the job may be placed in the
	// supernodes sn-b and sn-c and in their racks.
	freeByName := []string{"cab-b1", "cab-b2", "cab-c1", "cab-c2", "sn-b", "sn-c"}

	tests := []struct {
		name         string
		usableRegion bool
		term         scheduling.PodGroupAffinityTerm
		purpose      api.SearchPurpose
		// change changes the topology of the session.
		change func(ssn *framework.Session)
		// wantUnconstrained tells that the plugin leaves every HyperNode to
		// the search, and wantHyperNodes are the HyperNodes it offers
		// otherwise.
		wantUnconstrained bool
		wantHyperNodes    []string
		// wantNodeFilter tells whether the plugin narrows the nodes of jobs.
		wantNodeFilter bool
	}{
		{
			name:           "without the usable region a placement is searched in the HyperNodes inside free domains",
			term:           usableRegionTestTerm("supernode"),
			purpose:        api.PurposeAllocate,
			wantHyperNodes: freeByName,
		},
		{
			name:              "with the usable region a placement is searched in every HyperNode",
			usableRegion:      true,
			term:              usableRegionTestTerm("supernode"),
			purpose:           api.PurposeAllocate,
			wantUnconstrained: true,
			wantNodeFilter:    true,
		},
		{
			name:           "with the usable region victims are searched in the HyperNodes inside free domains",
			usableRegion:   true,
			term:           usableRegionTestTerm("supernode"),
			purpose:        api.PurposeEvict,
			wantHyperNodes: freeByName,
			wantNodeFilter: true,
		},
		{
			name:           "a term whose tier is unknown leaves no HyperNode for a placement",
			usableRegion:   true,
			term:           usableRegionTestTerm("missing"),
			purpose:        api.PurposeAllocate,
			wantNodeFilter: true,
		},
		{
			name:           "the usable region is not applied to a topology that is not a tree",
			usableRegion:   true,
			term:           usableRegionTestTerm("supernode"),
			purpose:        api.PurposeAllocate,
			change:         overlapSupernodes,
			wantHyperNodes: freeByName,
		},
		{
			name:         "the usable region is not applied when a HyperNode is not below the tier of its parent",
			usableRegion: true,
			term:         usableRegionTestTerm("supernode"),
			purpose:      api.PurposeAllocate,
			change: func(ssn *framework.Session) {
				ssn.HyperNodes["cab-c2"] = newTestHyperNode("cab-c2", 2, "supernode", "sn-c")
			},
			// cab-c2 is a domain of the tier of the term now.
			wantHyperNodes: freeByName,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := jobWithTopologyAffinity([]scheduling.PodGroupAffinityTerm{tt.term}, nil)
			peer := otherJobWithTaskOnNode("peer", "node-a1", "prod")
			ssn, plugin := openUsableRegionTestSession(t, framework.Arguments{UsableRegionEnable: tt.usableRegion}, tt.change, job, peer)

			result := plugin.hyperNodeGradientForJob(ssn, job, ssn.HyperNodes["root"], tt.purpose)

			assert.Equal(t, tt.wantUnconstrained, result.Unconstrained)
			assert.ElementsMatch(t, tt.wantHyperNodes, hyperNodeNamesFromGradients(result.Gradients))
			assert.Equal(t, tt.wantNodeFilter, ssn.JobNodeFilterEnabled())
			if tt.wantUnconstrained {
				return
			}
			// The session is told the same for the job and for a subJob of
			// it, with the purpose it asks for.
			forJob, _ := ssn.HyperNodeGradientForJobFn(job, ssn.HyperNodes["root"], tt.purpose)
			assert.ElementsMatch(t, tt.wantHyperNodes, hyperNodeNamesFromGradients(forJob), "for the job")
			forSubJob, _ := ssn.HyperNodeGradientForSubJobFn(&api.SubJobInfo{Job: job.UID}, ssn.HyperNodes["root"], tt.purpose)
			assert.ElementsMatch(t, tt.wantHyperNodes, hyperNodeNamesFromGradients(forSubJob), "for a subJob")
		})
	}
}

// With the usable region a job can use the nodes outside the domains that the
// PodGroups its required terms select occupy.
func TestUsableRegionNodes(t *testing.T) {
	all := []string{"node-a1", "node-a2", "node-b1", "node-b2", "node-c1", "node-c2"}
	tests := []struct {
		name string
		// terms are the required terms of the job.
		terms []scheduling.PodGroupAffinityTerm
		// peerNodes are the nodes a matching PodGroup runs on.
		peerNodes []string
		// looseNode adds a node that belongs to no HyperNode.
		looseNode  string
		want       []string
		wantReason []string
	}{
		{
			name:      "a job without required term uses every node",
			peerNodes: []string{"node-a1"},
			want:      all,
		},
		{
			name:  "a term that selects no placed PodGroup excludes no node",
			terms: []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			want:  all,
		},
		{
			name:       "the nodes of an occupied supernode are excluded",
			terms:      []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			peerNodes:  []string{"node-a1"},
			want:       []string{"node-b1", "node-b2", "node-c1", "node-c2"},
			wantReason: []string{antiAffinityReason},
		},
		{
			name:       "the nodes of every occupied supernode are excluded",
			terms:      []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			peerNodes:  []string{"node-a1", "node-c2"},
			want:       []string{"node-b1", "node-b2"},
			wantReason: []string{antiAffinityReason},
		},
		{
			name:       "a term at the tier of the racks excludes the nodes of the occupied rack",
			terms:      []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("rack")},
			peerNodes:  []string{"node-b1"},
			want:       []string{"node-a1", "node-a2", "node-b2", "node-c1", "node-c2"},
			wantReason: []string{antiAffinityReason},
		},
		{
			name:       "every term excludes the nodes of the domains occupied at its tier",
			terms:      []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode"), usableRegionTestTerm("rack")},
			peerNodes:  []string{"node-a1"},
			want:       []string{"node-b1", "node-b2", "node-c1", "node-c2"},
			wantReason: []string{antiAffinityReason},
		},
		{
			name:       "a node that belongs to no domain of the tier of a term is excluded",
			terms:      []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			looseNode:  "node-loose",
			want:       all,
			wantReason: []string{antiAffinityReason},
		},
		{
			name:       "a term whose tier is unknown excludes every node",
			terms:      []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("missing")},
			want:       []string{},
			wantReason: []string{antiAffinityReason},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			job := jobWithTopologyAffinity(tt.terms, nil)
			// The session needs a job with a required term to apply the usable
			// region at all.
			other := jobWithTopologyAffinity([]scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")}, nil)
			other.UID = "other"
			jobs := []*api.JobInfo{job, other}
			if len(tt.peerNodes) > 0 {
				jobs = append(jobs, otherJobWithTasksOnNodes("peer", "prod", tt.peerNodes...))
			}
			ssn, _ := openUsableRegionTestSession(t, framework.Arguments{UsableRegionEnable: true}, nil, jobs...)
			var nodes []*api.NodeInfo
			if tt.looseNode != "" {
				nodes = usableRegionTestNodes(tt.looseNode)
			} else {
				nodes = usableRegionTestNodes()
			}
			given := slices.Clone(nodes)

			usable, leftOut := ssn.JobNodeFilterFn(job, nodes)

			names := make([]string, 0, len(usable))
			for _, node := range usable {
				names = append(names, node.Name)
			}
			assert.Equal(t, tt.want, names, "the nodes the job can use, in the order they were given")
			var reasons []string
			for _, node := range given {
				if reason, out := leftOut[node.Name]; out && !slices.Contains(reasons, reason) {
					reasons = append(reasons, reason)
				}
			}
			assert.Equal(t, tt.wantReason, reasons)
			assert.Len(t, leftOut, len(given)-len(tt.want), "every node the job cannot use is left out with the reason")
			assert.Equal(t, given, nodes, "the nodes that were given are not modified")
			if len(tt.wantReason) == 0 {
				require.Len(t, usable, len(nodes))
				assert.Same(t, &nodes[0], &usable[0], "nodes of which none is excluded are not copied")
			}
		})
	}
}

// The usable region must not change where a job is placed that fits a
// HyperNode inside a free domain. Such a HyperNode stays a candidate with all
// its nodes, and the HyperNodes that are candidates only because the job can
// use some of their nodes come after all of them in the order a placement is
// searched in.
func TestUsableRegionKeepsCandidatesByNameFirst(t *testing.T) {
	tests := []struct {
		name      string
		terms     []scheduling.PodGroupAffinityTerm
		peerNodes []string
		// wantAdded are the candidates the usable region adds, in the order
		// they are searched in.
		wantAdded []string
	}{
		{
			name:      "a supernode is occupied",
			terms:     []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			peerNodes: []string{"node-a1"},
			wantAdded: []string{"root"},
		},
		{
			name:      "two supernodes are occupied",
			terms:     []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			peerNodes: []string{"node-a1", "node-b2"},
			wantAdded: []string{"root"},
		},
		{
			name:  "no supernode is occupied",
			terms: []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			// By name the root is no candidate even then.
			wantAdded: []string{"root"},
		},
		{
			name:      "every supernode is occupied",
			terms:     []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")},
			peerNodes: []string{"node-a1", "node-b1", "node-c1"},
		},
		{
			name:      "a rack is occupied",
			terms:     []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("rack")},
			peerNodes: []string{"node-b1"},
			wantAdded: []string{"sn-a", "sn-b", "sn-c", "root"},
		},
		{
			name:      "a rack is occupied for one term and a supernode for another",
			terms:     []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("rack"), usableRegionTestTerm("supernode")},
			peerNodes: []string{"node-b1"},
			wantAdded: []string{"sn-a", "sn-c", "root"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// candidates returns the HyperNodes a placement of the job is
			// searched in, in that order, with the nodes the job can use.
			candidates := func(usableRegion bool) (order []string, usable map[string]sets.Set[string]) {
				job := jobWithTopologyAffinity(tt.terms, nil)
				jobs := []*api.JobInfo{job}
				if len(tt.peerNodes) > 0 {
					jobs = append(jobs, otherJobWithTasksOnNodes("peer", "prod", tt.peerNodes...))
				}
				ssn, _ := openUsableRegionTestSession(t, framework.Arguments{UsableRegionEnable: usableRegion}, nil, jobs...)
				nodes := usableRegionTestNodes()
				usable = map[string]sets.Set[string]{}
				gradients, _ := ssn.HyperNodeGradientForJobFn(job, ssn.HyperNodes["root"], api.PurposeAllocate)
				for _, layer := range gradients {
					for _, hyperNode := range layer {
						members := slices.DeleteFunc(slices.Clone(nodes), func(node *api.NodeInfo) bool {
							return !ssn.RealNodesSet[hyperNode.Name].Has(node.Name)
						})
						left, _ := ssn.JobNodeFilterFn(job, members)
						if len(left) == 0 {
							continue // the job is not tried in a HyperNode without usable nodes
						}
						order = append(order, hyperNode.Name)
						usable[hyperNode.Name] = sets.New[string]()
						for _, node := range left {
							usable[hyperNode.Name].Insert(node.Name)
						}
					}
				}
				return order, usable
			}
			byName, nodesByName := candidates(false)
			withRegion, nodesWithRegion := candidates(true)

			require.GreaterOrEqual(t, len(withRegion), len(byName))
			assert.Equal(t, byName, withRegion[:len(byName)], "the candidates by name come first, in their order")
			for _, hyperNode := range byName {
				assert.Equal(t, nodesByName[hyperNode], nodesWithRegion[hyperNode], "nodes of %s", hyperNode)
			}
			assert.Equal(t, tt.wantAdded, slices.Clone(withRegion[len(byName):]), "the candidates the usable region adds")
		})
	}
}

// The plugin tells the allocate action which nodes a job can use only in a
// session that has a job with a required term: the other sessions pay nothing
// for the usable region.
func TestUsableRegionFilterRegistration(t *testing.T) {
	withTerm := func() *api.JobInfo {
		return jobWithTopologyAffinity([]scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")}, nil)
	}
	tests := []struct {
		name         string
		usableRegion bool
		job          *api.JobInfo
		change       func(ssn *framework.Session)
		want         bool
	}{
		{name: "a job with a required term", usableRegion: true, job: withTerm(), want: true},
		{name: "no job with a required term", usableRegion: true, job: jobWithTopologyAffinity(nil, nil)},
		{name: "without the argument", job: withTerm()},
		{
			name: "HyperNodes that are not ready", usableRegion: true, job: withTerm(),
			change: func(ssn *framework.Session) { ssn.HyperNodesReadyToSchedule = false },
		},
		{name: "a topology that is not regular", usableRegion: true, job: withTerm(), change: overlapSupernodes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ssn, _ := openUsableRegionTestSession(t, framework.Arguments{UsableRegionEnable: tt.usableRegion}, tt.change, tt.job)

			assert.Equal(t, tt.want, ssn.JobNodeFilterEnabled())
		})
	}
}

// collectedLogs holds what is logged while a test runs. Other goroutines of
// the test binary can log at the same time.
type collectedLogs struct {
	mu   sync.Mutex
	logs bytes.Buffer
}

func (c *collectedLogs) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.logs.Write(p)
}

// take returns what was logged since the last call.
func (c *collectedLogs) take() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	defer c.logs.Reset()
	return c.logs.String()
}

// On a topology that is not a regular tree the usable region is not applied.
// The plugin says so when it first finds such a topology, and again when the
// topology was regular, or the argument off, in between: not in every session.
func TestUsableRegionIrregularTopologyLog(t *testing.T) {
	const message = "The usable region of required podGroup anti-affinity is not applied"
	steps := []struct {
		name         string
		usableRegion bool
		irregular    bool
		// withoutTerm leaves the session without a job that has a required
		// term: the plugin does not look at the topology.
		withoutTerm bool
		wantLogged  bool
	}{
		{name: "a regular topology", usableRegion: true},
		{name: "the topology is not regular", usableRegion: true, irregular: true, wantLogged: true},
		{name: "it still is not", usableRegion: true, irregular: true},
		{name: "nor in a session without a job that has a term", usableRegion: true, irregular: true, withoutTerm: true},
		{name: "nor in the session after that", usableRegion: true, irregular: true},
		{name: "the topology is regular again", usableRegion: true},
		{name: "and not regular once more", usableRegion: true, irregular: true, wantLogged: true},
		{name: "the argument is turned off", irregular: true},
		{name: "and on again", usableRegion: true, irregular: true, wantLogged: true},
	}
	logs := &collectedLogs{}
	klog.LogToStderr(false)
	klog.SetOutput(logs)
	defer func() {
		klog.LogToStderr(true)
		klog.SetOutput(nil)
	}()
	irregularTopologyReported.Store(false)
	defer irregularTopologyReported.Store(false)
	for _, step := range steps {
		t.Run(step.name, func(t *testing.T) {
			var terms []scheduling.PodGroupAffinityTerm
			if !step.withoutTerm {
				terms = []scheduling.PodGroupAffinityTerm{usableRegionTestTerm("supernode")}
			}
			var change func(ssn *framework.Session)
			if step.irregular {
				change = overlapSupernodes
			}
			logs.take()

			ssn, _ := openUsableRegionTestSession(t, framework.Arguments{UsableRegionEnable: step.usableRegion}, change, jobWithTopologyAffinity(terms, nil))

			assert.Equal(t, step.wantLogged, strings.Contains(logs.take(), message))
			assert.False(t, step.irregular && ssn.JobNodeFilterEnabled(), "the usable region is not applied to a topology that is not regular")
		})
	}
}
