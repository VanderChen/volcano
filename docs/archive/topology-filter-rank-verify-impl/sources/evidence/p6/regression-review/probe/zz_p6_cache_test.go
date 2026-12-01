package allocate

// What the unschedulable job cache keeps for a job that is placed with pods
// left over (caveat 2 of the P6 implementer). The file uses nothing that
// exists only in the trees of task 015, so it runs on the unmodified base, on
// P4 and on P6. Set P6_CACHE_PROBE=1.

import (
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	"k8s.io/client-go/tools/record"
	featuregatetesting "k8s.io/component-base/featuregate/testing"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	topologyv1alpha1 "volcano.sh/apis/pkg/apis/topology/v1alpha1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

// p6LeftoverScenario: one zone of two racks of two nodes with 8 units. 5 units
// are in use on both nodes of the first rack, so it has 6 units left and no
// node with more than 3; the second rack is empty. The job has no network
// topology of its own; its SubGroups of one pod must each fit a rack, and it
// needs one of three: group 0 (1 unit) is the one it needs, group 1 (5 units)
// fits a node of the second rack only, group 2 (1 unit) fits both racks.
func p6LeftoverScenario() (*p6Tree, []*schedulingv1beta1.PodGroup, []*v1.Pod) {
	tree := newP6Tree([][]int{{2, 2}}, []int{8}, false)
	spec := p6JobSpec{name: p6Job, subGroups: 3, size: 1, unitsOfGroup: []int{1, 5, 1}, groupMode: "hard", groupTier: p6RackTier, minSubGroups: 1}
	podGroup, pods := spec.build()
	pods = append(pods, p6Occupant(p6Node(0, 0, 0), 5), p6Occupant(p6Node(0, 0, 1), 5))
	return tree, []*schedulingv1beta1.PodGroup{podGroup, p6OccupantGroup()}, pods
}

// p6PersistentCache returns a scheduler cache that outlives a session.
func p6PersistentCache(t *testing.T, tree *p6Tree, podGroups []*schedulingv1beta1.PodGroup, pods []*v1.Pod) *cache.SchedulerCache {
	sc := cache.NewCustomMockSchedulerCache("volcano", nil, nil, &util.FakeStatusUpdater{}, nil, &record.FakeRecorder{})
	sc.BindFlowChannel = make(chan *cache.BindContext, 4*len(pods))
	sc.AddQueueV1beta1(util.BuildQueue(p6Queue, 1, nil))
	for _, node := range tree.nodes {
		require.NoError(t, sc.AddOrUpdateNode(node))
	}
	for _, info := range tree.hyperNodes {
		for _, member := range info.HyperNode.Spec.Members {
			if member.Type != topologyv1alpha1.MemberTypeHyperNode || member.Selector.ExactMatch == nil {
				continue
			}
			info.Children.Insert(member.Selector.ExactMatch.Name)
			tree.hyperNodes[member.Selector.ExactMatch.Name].Parent = info.Name
		}
	}
	ready := &atomic.Bool{}
	ready.Store(true)
	sc.HyperNodesInfo = api.NewHyperNodesInfoWithCache(tree.hyperNodes, tree.byTier, tree.realNodes, ready)
	for _, podGroup := range podGroups {
		sc.AddPodGroupV1beta1(podGroup)
	}
	for _, pod := range pods {
		sc.AddPod(pod)
	}
	return sc
}

func p6SkippedTasks(job *api.JobInfo) string {
	var names []string
	for id := range job.Skip.Tasks {
		if task, found := job.Tasks[id]; found {
			names = append(names, task.Name)
		}
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

func TestP6CacheLeftover(t *testing.T) {
	if os.Getenv("P6_CACHE_PROBE") == "" {
		t.Skip("set P6_CACHE_PROBE=1")
	}
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	variants := []p6Variant{
		{name: "no argument"},
		{name: "tie", keys: []string{p6KeyTie}},
		{name: "tie+rank", keys: []string{p6KeyTie, p6KeyRank}},
		{name: "tie+rank+fit", keys: []string{p6KeyTie, p6KeyRank, p6KeyFit}},
		{name: "tie+rank+sg", keys: []string{p6KeyTie, p6KeyRank, p6KeySGJob}},
	}
	for _, variant := range variants {
		t.Run(variant.name, func(t *testing.T) {
			// What one session records, seen by a recording cache.
			tree, podGroups, pods := p6LeftoverScenario()
			session := p6Fixture{tree: tree, podGroups: podGroups[:1], pods: pods}.run(p6Keys(variant.keys...))
			placement := strings.Join(p6Placement(session.jobs[p6JobID(p6Job)]), " ")
			session.close()
			t.Logf("one session: %s", placement)
			for _, line := range session.cache.describe(p6JobID(p6Job)) {
				t.Logf("  record: %s", line)
			}

			// The same with the real cache, over several sessions without any event.
			tree, podGroups, pods = p6LeftoverScenario()
			schedulerCache := p6PersistentCache(t, tree, podGroups, pods)
			uthelper.RegisterPlugins(p6Plugins(&p6Calls{}))
			defer framework.CleanupPluginBuilders()
			jobCache := unschedulable.NewJobCache(0)
			conf.EnabledActionMap = map[string]bool{"allocate": true}
			action := New()
			for number := 1; number <= 4; number++ {
				ssn := framework.OpenSession(schedulerCache, p6Tiers(), p6Arguments(p6Keys(variant.keys...)), framework.WithUnschedulableJobCache(jobCache))
				job := ssn.Jobs[p6JobID(p6Job)]
				skipped := p6SkippedTasks(job)
				action.Execute(ssn)
				t.Logf("session %d: skipped by the cache at the start: [%s] (whole job: %t); after the action: %s",
					number, skipped, job.Skip.Allocate, strings.Join(p6Placement(job), " "))
				framework.CloseSession(ssn)
			}
		})
	}
}
