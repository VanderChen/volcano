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

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/sets"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	volcanofeatures "volcano.sh/volcano/pkg/features"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/cache"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	pluginutil "volcano.sh/volcano/pkg/scheduler/plugins/util"
	"volcano.sh/volcano/pkg/scheduler/plugins/util/resourcefit"
	"volcano.sh/volcano/pkg/scheduler/unschedulable"
	"volcano.sh/volcano/pkg/scheduler/util"
)

const fitTestDevice = "example.com/device"

// fitTestTasks returns pending tasks that request the same.
func fitTestTasks(name string, count int, request v1.ResourceList) []*api.TaskInfo {
	tasks := make([]*api.TaskInfo, 0, count)
	for i := 0; i < count; i++ {
		tasks = append(tasks, api.NewTaskInfo(util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-%d", name, i), "", v1.PodPending, request,
			searchTestJob, nil, nil)))
	}
	return tasks
}

// fitTestTasksKeeping returns pending tasks that need the request to start
// and keep less of the node once they are placed.
func fitTestTasksKeeping(name string, count int, request, kept v1.ResourceList) []*api.TaskInfo {
	tasks := fitTestTasks(name, count, request)
	for _, task := range tasks {
		task.Resreq = fitTestTasks(name, 1, kept)[0].Resreq
	}
	return tasks
}

// fitTestHolder is a task that holds resources of a node.
type fitTestHolder struct {
	status  api.TaskStatus
	request v1.ResourceList
}

// fitTestNode returns a node with the given tasks on it.
func fitTestNode(t *testing.T, name string, allocatable v1.ResourceList, holders ...fitTestHolder) *api.NodeInfo {
	t.Helper()
	node := api.NewNodeInfo(util.BuildNode(name, allocatable, nil))
	for i, holder := range holders {
		task := api.NewTaskInfo(util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-holder-%d", name, i), name, v1.PodRunning, holder.request,
			searchTestOccupantJob, nil, nil))
		task.Status = holder.status
		require.NoError(t, node.AddTask(task))
	}
	return node
}

func fitTestDemand(tasks ...[]*api.TaskInfo) *fitDemand {
	demand := &fitDemand{}
	for _, sameSize := range tasks {
		for _, task := range sameSize {
			demand.add(task)
		}
	}
	return demand
}

// The fit bound of a set of nodes is how many of the pending tasks their
// resources can hold at most. The resources named are those that keep the
// nodes from holding all of the tasks.
func TestFitDemand(t *testing.T) {
	node := func(cpu, memory string, scalars ...api.ScalarResource) v1.ResourceList {
		return api.BuildResourceList(cpu, memory, append(scalars, api.ScalarResource{Name: "pods", Value: "10"})...)
	}
	running := func(cpu, memory string) fitTestHolder {
		return fitTestHolder{status: api.Running, request: api.BuildResourceList(cpu, memory)}
	}

	tests := []struct {
		name  string
		nodes func(t *testing.T) []*api.NodeInfo
		tasks [][]*api.TaskInfo
		// needed is the number of tasks to hold; all tasks when zero.
		needed        int
		wantPlaceable int
		// wantShort are the resources named when the nodes hold fewer tasks.
		wantShort []string
	}{
		{
			name: "every node holds as many tasks as fit it",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi")), fitTestNode(t, "b", node("8", "16Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 5, api.BuildResourceList("3", "1Gi"))},
			wantPlaceable: 4,
			wantShort:     []string{"cpu"},
		},
		{
			name: "the nodes hold all tasks",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi")), fitTestNode(t, "b", node("8", "16Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 3, api.BuildResourceList("3", "1Gi"))},
			wantPlaceable: 3,
		},
		{
			// 8 CPUs are free, as many as the tasks request together.
			name: "what is free on different nodes does not add up",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{
					fitTestNode(t, "a", node("8", "16Gi"), running("4", "1Gi")),
					fitTestNode(t, "b", node("8", "16Gi"), running("6", "1Gi")),
					fitTestNode(t, "c", node("8", "16Gi"), running("6", "1Gi")),
				}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 2, api.BuildResourceList("4", "1Gi"))},
			wantPlaceable: 1,
			wantShort:     []string{"cpu"},
		},
		{
			name: "a task fits what is free exactly",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"), running("4", "15Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 2, api.BuildResourceList("4", "1Gi"))},
			wantPlaceable: 1,
			wantShort:     []string{"cpu", "memory"},
		},
		{
			name: "resources that are being released count",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"),
					fitTestHolder{status: api.Releasing, request: api.BuildResourceList("8", "1Gi")})}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 3, api.BuildResourceList("4", "1Gi"))},
			wantPlaceable: 2,
			wantShort:     []string{"cpu"},
		},
		{
			name: "resources that tasks wait for do not count",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"),
					fitTestHolder{status: api.Releasing, request: api.BuildResourceList("8", "1Gi")},
					fitTestHolder{status: api.Pipelined, request: api.BuildResourceList("4", "1Gi")})}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 3, api.BuildResourceList("4", "1Gi"))},
			wantPlaceable: 1,
			wantShort:     []string{"cpu"},
		},
		{
			// The node takes a task while it has 6 CPUs free, and has 2 CPUs
			// less afterwards.
			name: "a task keeps less than it needs to start",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasksKeeping("task", 4, api.BuildResourceList("6", "1Gi"), api.BuildResourceList("2", "1Gi"))},
			wantPlaceable: 2,
			wantShort:     []string{"cpu"},
		},
		{
			name: "memory is short",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 4, api.BuildResourceList("1", "6Gi"))},
			wantPlaceable: 2,
			wantShort:     []string{"memory"},
		},
		{
			name: "the node takes no more pods",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "3"}),
					running("1", "1Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 4, api.BuildResourceList("1", "1Gi"))},
			wantPlaceable: 2,
			wantShort:     []string{"pods"},
		},
		{
			name: "a node without the device the tasks request",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{
					fitTestNode(t, "a", node("8", "16Gi")),
					fitTestNode(t, "b", node("8", "16Gi", api.ScalarResource{Name: fitTestDevice, Value: "2"})),
				}
			},
			tasks: [][]*api.TaskInfo{fitTestTasks("task", 4,
				api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: fitTestDevice, Value: "1"}))},
			wantPlaceable: 2,
			wantShort:     []string{fitTestDevice},
		},
		{
			// Counting only CPUs, or only memory, the nodes hold both tasks.
			name: "no resource is short on its own",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{
					fitTestNode(t, "a", node("8", "16Gi"), running("0", "15Gi")),
					fitTestNode(t, "b", node("8", "16Gi"), running("7", "0")),
				}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 2, api.BuildResourceList("4", "4Gi"))},
			wantPlaceable: 0,
			wantShort:     []string{"cpu", "memory"},
		},
		{
			// The node holds the large task or the two small ones.
			name: "every size is counted as if it had the nodes to itself",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"))}
			},
			tasks: [][]*api.TaskInfo{
				fitTestTasks("large", 1, api.BuildResourceList("8", "1Gi")),
				fitTestTasks("small", 2, api.BuildResourceList("4", "1Gi")),
			},
			wantPlaceable: 3,
		},
		{
			// The device is short for the tasks that request it, and the
			// other tasks do not need it.
			name: "a resource only some of the tasks request",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi", api.ScalarResource{Name: fitTestDevice, Value: "1"}))}
			},
			tasks: [][]*api.TaskInfo{
				fitTestTasks("with-device", 2, api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: fitTestDevice, Value: "1"})),
				fitTestTasks("without", 2, api.BuildResourceList("1", "1Gi")),
			},
			wantPlaceable: 3,
			wantShort:     []string{fitTestDevice},
		},
		{
			// The first node has the CPUs for one task, the second node has
			// neither the CPUs nor the memory for one. Counting memory only,
			// the first node holds both tasks.
			name: "a resource that is short on its own is named without the others",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{
					fitTestNode(t, "a", node("8", "16Gi"), running("4", "0")),
					fitTestNode(t, "b", node("8", "16Gi"), running("6", "15Gi")),
				}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 2, api.BuildResourceList("4", "4Gi"))},
			wantPlaceable: 1,
			wantShort:     []string{"cpu"},
		},
		{
			// The node holds the task that requests its device. Of the other
			// two tasks, the first node lacks the memory and the second the
			// CPUs, and neither resource is short on its own.
			name: "the resources of a size that the nodes hold are not named",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{
					fitTestNode(t, "a", node("9", "16Gi", api.ScalarResource{Name: fitTestDevice, Value: "1"}), running("0", "14Gi")),
					fitTestNode(t, "b", node("8", "16Gi"), running("7", "0")),
				}
			},
			tasks: [][]*api.TaskInfo{
				fitTestTasks("with-device", 1, api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: fitTestDevice, Value: "1"})),
				fitTestTasks("without", 2, api.BuildResourceList("4", "4Gi")),
			},
			wantPlaceable: 1,
			wantShort:     []string{"cpu", "memory"},
		},
		{
			// Either size is short of CPUs.
			name: "a resource that is short for two sizes is named once",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("4", "16Gi"))}
			},
			tasks: [][]*api.TaskInfo{
				fitTestTasks("large", 2, api.BuildResourceList("4", "1Gi")),
				fitTestTasks("small", 2, api.BuildResourceList("3", "1Gi")),
			},
			wantPlaceable: 2,
			wantShort:     []string{"cpu"},
		},
		{
			// The first node lacks the memory and the second the CPUs for a
			// task of either size.
			name: "the resources that limit a node for two sizes are named once",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{
					fitTestNode(t, "a", node("8", "16Gi"), running("0", "15Gi")),
					fitTestNode(t, "b", node("8", "16Gi"), running("7", "0")),
				}
			},
			tasks: [][]*api.TaskInfo{
				fitTestTasks("large", 2, api.BuildResourceList("4", "4Gi")),
				fitTestTasks("small", 2, api.BuildResourceList("3", "3Gi")),
			},
			wantPlaceable: 0,
			wantShort:     []string{"cpu", "memory"},
		},
		{
			// The first two nodes have the CPUs for sixteen small tasks. The
			// two that exist count, so that the one large task the CPUs of the
			// third node hold is too few: CPUs are short. Memory is not: the
			// first node alone has it for both large tasks.
			name: "a size counts for no more tasks than it has",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{
					fitTestNode(t, "a", node("4", "16Gi")),
					fitTestNode(t, "b", node("4", "16Gi")),
					fitTestNode(t, "c", node("8", "16Gi"), running("0", "12Gi")),
				}
			},
			tasks: [][]*api.TaskInfo{
				fitTestTasks("small", 2, api.BuildResourceList("1", "1Gi")),
				fitTestTasks("large", 2, api.BuildResourceList("8", "8Gi")),
			},
			wantPlaceable: 2,
			wantShort:     []string{"cpu"},
		},
		{
			// The first size requests the device that sorts last.
			name: "the resources of different sizes are named in one order",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"))}
			},
			tasks: [][]*api.TaskInfo{
				fitTestTasks("second-device", 1, api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: "example.com/second", Value: "1"})),
				fitTestTasks("first-device", 1, api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: "example.com/first", Value: "1"})),
			},
			wantPlaceable: 0,
			wantShort:     []string{"example.com/first", "example.com/second"},
		},
		{
			// The third node is not looked at.
			name: "counting stops when enough tasks fit",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi")), fitTestNode(t, "b", node("8", "16Gi")),
					fitTestNode(t, "c", node("8", "16Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 8, api.BuildResourceList("4", "1Gi"))},
			needed:        3,
			wantPlaceable: 4,
		},
		{
			// Two tasks are all there is to place, and the node holds them.
			name: "more tasks are needed than there are",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 2, api.BuildResourceList("4", "1Gi"))},
			needed:        3,
			wantPlaceable: 2,
		},
		{
			name: "more tasks are needed than there are, and they do not fit",
			nodes: func(t *testing.T) []*api.NodeInfo {
				return []*api.NodeInfo{fitTestNode(t, "a", node("8", "16Gi"), running("4", "1Gi"))}
			},
			tasks:         [][]*api.TaskInfo{fitTestTasks("task", 2, api.BuildResourceList("4", "1Gi"))},
			needed:        3,
			wantPlaceable: 1,
			wantShort:     []string{"cpu"},
		},
		{
			// The node has 8Ti of storage idle and 4Ti being released, more
			// than a float counts exactly, and 8Ti are promised to a task
			// that waits. The 4Ti that are left hold four of the tasks, but
			// the storage is not counted, and the CPUs hold all five.
			name: "a resource the node has too much of to count is not counted",
			nodes: func(t *testing.T) []*api.NodeInfo {
				storage := func(quantity string) v1.ResourceList {
					return api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: "ephemeral-storage", Value: quantity})
				}
				return []*api.NodeInfo{fitTestNode(t, "a", node("16", "16Gi", api.ScalarResource{Name: "ephemeral-storage", Value: "12Ti"}),
					fitTestHolder{status: api.Releasing, request: storage("4Ti")},
					fitTestHolder{status: api.Pipelined, request: storage("8Ti")})}
			},
			tasks: [][]*api.TaskInfo{fitTestTasks("task", 5,
				api.BuildResourceList("1", "1Gi", api.ScalarResource{Name: "ephemeral-storage", Value: "1Ti"}))},
			wantPlaceable: 5,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			demand := fitTestDemand(tt.tasks...)
			require.False(t, demand.noBound)
			needed := tt.needed
			if needed == 0 {
				needed = demand.tasks
			}

			placeable, short := demand.fit(tt.nodes(t), needed)

			assert.Equal(t, tt.wantPlaceable, placeable)
			assert.Equal(t, tt.wantShort, short)
		})
	}
}

// For tasks of one size on one node the bound is the number of tasks that the
// resource check of the predicate lets onto the node one after the other,
// whichever resource decides. A resource the node has too much of to count
// holds every task.
func TestFitDemandMatchesResourceCheck(t *testing.T) {
	const tasks = 24
	// placedByCheck places the tasks the way the action does.
	placedByCheck := func(t *testing.T, node *api.NodeInfo, pending []*api.TaskInfo) int {
		placed := 0
		for _, task := range pending {
			if fits, _ := task.InitResreq.LessEqualWithResourcesName(node.FutureIdle(), api.Zero); !fits {
				break
			}
			task.Status = api.Pipelined
			if task.InitResreq.LessEqual(node.Idle, api.Zero) {
				task.Status = api.Allocated
			}
			require.NoError(t, node.AddTask(task))
			placed++
		}
		return placed
	}
	// resources returns a resource list with the quantity of the resource
	// under test; the node has plenty of the others, the tasks ask little.
	resources := func(resource, quantity, cpu, memory string, scalars ...api.ScalarResource) v1.ResourceList {
		switch resource {
		case "cpu":
			cpu = quantity
		case "memory":
			memory = quantity
		default:
			scalars = append(scalars, api.ScalarResource{Name: resource, Value: quantity})
		}
		return api.BuildResourceList(cpu, memory, scalars...)
	}
	// needs is what a task needs of the resource to start, keeps what it
	// keeps of it once it is placed.
	type request struct{ needs, keeps string }

	tests := []struct {
		resource string
		free     []string
		// uncounted are amounts a float does not count exactly.
		uncounted []string
		requests  []request
	}{
		{
			resource: "cpu",
			free:     []string{"0", "999m", "1", "3999m", "4", "4001m", "7999m", "8", "16"},
			requests: []request{{"1", "1"}, {"4", "4"}, {"4", "1"}, {"8", "4"}, {"4", "0"}},
		},
		{
			resource: "memory",
			free:     []string{"0", "1023Mi", "1Gi", "4095Mi", "4Gi", "4097Mi", "8Gi", "16Gi"},
			requests: []request{{"1Gi", "1Gi"}, {"4Gi", "4Gi"}, {"4Gi", "1Gi"}, {"8Gi", "4Gi"}, {"4Gi", "0"}},
		},
		{
			resource: fitTestDevice,
			free:     []string{"0", "1", "3", "4", "5", "8", "16"},
			requests: []request{{"1", "1"}, {"4", "4"}, {"4", "1"}, {"8", "4"}, {"4", "0"}},
		},
		{
			// A scalar resource is held in thousandths, and a float counts
			// thousandths of bytes exactly below 9007199254740992 of them.
			resource:  "ephemeral-storage",
			free:      []string{"4Ti", "5Ti", "6Ti", "8Ti", "9007199254740"},
			uncounted: []string{"9007199254741", "10T", "16Ti"},
			requests:  []request{{"1Ti", "1Ti"}, {"2Ti", "2Ti"}, {"4Ti", "4Ti"}, {"500G", "500G"}, {"2Ti", "1Ti"}},
		},
		{
			resource: "hugepages-1Gi",
			free:     []string{"6144Gi"},
			requests: []request{{"512Gi", "512Gi"}},
		},
	}
	for _, tt := range tests {
		for i, free := range slices.Concat(tt.free, tt.uncounted) {
			for _, request := range tt.requests {
				t.Run(fmt.Sprintf("%s/free=%s/needs=%s/keeps=%s", tt.resource, free, request.needs, request.keeps), func(t *testing.T) {
					allocatable := resources(tt.resource, free, "64", "256Gi", api.ScalarResource{Name: "pods", Value: "110"})
					pending := fitTestTasksKeeping("task", tasks,
						resources(tt.resource, request.needs, "10m", "1Mi"), resources(tt.resource, request.keeps, "10m", "1Mi"))
					bound, _ := fitTestDemand(pending).fit([]*api.NodeInfo{fitTestNode(t, "a", allocatable)}, tasks)

					want := tasks
					if i < len(tt.free) {
						want = placedByCheck(t, fitTestNode(t, "a", allocatable), pending)
					}
					assert.Equal(t, want, bound)
				})
			}
		}
	}
}

// What a HyperNode that is left out reports.
func TestFitBoundMessage(t *testing.T) {
	tests := []struct {
		name  string
		short []string
		want  string
	}{
		{
			name:  "one resource is short",
			short: []string{"cpu"},
			want:  "In hyperNode rack-a: resources fit at most 1 of 2 required pods: Insufficient cpu.",
		},
		{
			name:  "several resources are short",
			short: []string{"cpu", "memory", fitTestDevice},
			want: "In hyperNode rack-a: resources fit at most 1 of 2 required pods: " +
				"Insufficient cpu, Insufficient memory, Insufficient " + fitTestDevice + ".",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, fitBoundMessage("rack-a", 1, 2, tt.short))
		})
	}
}

// Tasks have no fit bound when they come in more sizes than a demand tells
// apart, or when one of them is behind a scheduling gate.
func TestFitDemandWithoutBound(t *testing.T) {
	sizes := func(count int) []*api.TaskInfo {
		var tasks []*api.TaskInfo
		for size := 1; size <= count; size++ {
			tasks = append(tasks, fitTestTasks(fmt.Sprintf("size-%d", size), 2, api.BuildResourceList(fmt.Sprintf("%d", size), "1Gi"))...)
		}
		return tasks
	}
	gated := fitTestTasks("gated", 1, api.BuildResourceList("1", "1Gi"))
	gated[0].SchGated = true

	tests := []struct {
		name        string
		tasks       []*api.TaskInfo
		wantSizes   int
		wantNoBound bool
	}{
		{name: "as many sizes as a demand tells apart", tasks: sizes(maxTaskSizes), wantSizes: maxTaskSizes},
		{
			name:      "more tasks of a size that is known",
			tasks:     append(sizes(maxTaskSizes), fitTestTasks("known", 1, api.BuildResourceList("1", "1Gi"))...),
			wantSizes: maxTaskSizes,
		},
		{name: "one size more", tasks: sizes(maxTaskSizes + 1), wantSizes: maxTaskSizes, wantNoBound: true},
		{
			name:        "a task behind a scheduling gate",
			tasks:       append(fitTestTasks("task", 2, api.BuildResourceList("1", "1Gi")), gated...),
			wantSizes:   1,
			wantNoBound: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			demand := fitTestDemand(tt.tasks)

			assert.Len(t, demand.sizes, tt.wantSizes)
			assert.Equal(t, tt.wantNoBound, demand.noBound)
			assert.Equal(t, len(tt.tasks), demand.tasks)
		})
	}
}

// fitTestNodeResources are the resources of a node of the trees below.
func fitTestNodeResources() v1.ResourceList {
	return api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"})
}

// fitTestOptions returns the keys of the search options for a run with or
// without the fit bound. The tie-break makes the runs comparable.
func fitTestOptions(fitBound bool, others ...string) []string {
	keys := append([]string{conf.EnableDeterministicTieBreakKey}, others...)
	if fitBound {
		keys = append(keys, conf.EnableHyperNodeFitBoundKey)
	}
	return keys
}

// fitTestVoter lets every job wait for resources, whatever it has placed.
type fitTestVoter struct{}

const fitTestVoterPlugin = "fit-test-voter"

func (fitTestVoter) Name() string { return fitTestVoterPlugin }

func (fitTestVoter) OnSessionOpen(ssn *framework.Session) {
	ssn.AddJobPipelinedFn(fitTestVoterPlugin, func(interface{}) int { return pluginutil.Permit })
}

func (fitTestVoter) OnSessionClose(*framework.Session) {}

// The fit bound leaves a HyperNode out only when its resources are what keeps
// the tasks from being placed in it and a trial does nothing else. In all other
// cases the HyperNode is tried, with the same result as without the fit bound.
// The cluster as a whole is always tried.
func TestAllocateFitBoundLeavesToTrial(t *testing.T) {
	const (
		taskA = searchTestJob + "-task-0"
		taskB = searchTestJob + "-task-1"
	)
	// One rack whose first node has room for one 4-CPU task.
	fragmented := func() (*rackTree, []*v1.Pod) {
		return newRackTree([]int{1}, 4, fitTestNodeResources()), searchTestOccupants(0, 0, []int{4, 6, 6, 8})
	}
	gate := func(pods []*v1.Pod, name, gate string) {
		for _, pod := range pods {
			if pod.Name == name {
				pod.Spec.SchedulingGates = []v1.PodSchedulingGate{{Name: gate}}
			}
		}
	}

	tests := []struct {
		name  string
		build func() searchFixture
		// wantPlaced are the tasks that are placed.
		wantPlaced []string
		// wantLeftOut tells that the fit bound leaves HyperNodes out before
		// the one that is tried.
		wantLeftOut bool
	}{
		{
			// Its only candidate is the cluster as a whole.
			name: "a job without network topology",
			build: func() searchFixture {
				tree, occupants := fragmented()
				podGroup := util.BuildPodGroup(searchTestJob, searchTestNamespace, searchTestQueue, 2, nil, schedulingv1beta1.PodGroupInqueue)
				_, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: append(pods, occupants...)}
			},
		},
		{
			// The SubGroup may use any HyperNode. The rack and the zone are
			// left out; the cluster as a whole has the same nodes and is tried.
			name: "a job with SubGroup policy and without network topology",
			build: func() searchFixture {
				tree, occupants := fragmented()
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{searchTestRoleLabel}, "", 0, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "", 0, []schedulingv1beta1.SubGroupPolicySpec{policy})
				_, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: append(pods, occupants...)}
			},
			wantLeftOut: true,
		},
		{
			// The trial is where the queue is asked to release the gate.
			name: "a task behind the scheduling gate of the queue",
			build: func() searchFixture {
				tree, occupants := fragmented()
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				gate(pods, taskB, schedulingv1beta1.QueueAllocationGateKey)
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: append(pods, occupants...)}
			},
		},
		{
			// A task behind another gate is not handled, so one task is left
			// while the job needs two. The rack has room for both.
			name: "fewer tasks to place than the job needs",
			build: func() searchFixture {
				tree := newRackTree([]int{1}, 4, fitTestNodeResources())
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				gate(pods, taskB, "example.com/gate")
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
		},
		{
			// The plugin votes before gang is asked, so the job waits with the
			// one task the rack has room for.
			name: "a plugin that lets the job wait with fewer tasks than gang",
			build: func() searchFixture {
				tree, occupants := fragmented()
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				tiers := append([]conf.Tier{{Plugins: []conf.PluginOption{{Name: fitTestVoterPlugin, EnabledJobPipelined: ptr.To(true)}}}},
					searchTestTiers()...)
				return searchFixture{
					tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: append(pods, occupants...), tiers: tiers,
					plugins: map[string]framework.PluginBuilder{
						fitTestVoterPlugin: func(framework.Arguments) framework.Plugin { return fitTestVoter{} },
					},
				}
			},
			wantPlaced: []string{taskA},
		},
		{
			// The last task is larger than a node.
			name: "tasks of more sizes than the fit bound tells apart",
			build: func() searchFixture {
				tree := newRackTree([]int{1}, 4, fitTestNodeResources())
				tasks := maxTaskSizes + 1
				podGroup, _ := searchTestRackJob(tasks, nil)
				var pods []*v1.Pod
				for i := 0; i < tasks; i++ {
					cpu := fmt.Sprintf("%dm", 100+i)
					if i == tasks-1 {
						cpu = "16"
					}
					pods = append(pods, searchTestTask(fmt.Sprintf("task-%02d", i), cpu, fmt.Sprintf("size-%d", i), nil, nil))
				}
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
		},
		{
			name: "a rack without nodes",
			build: func() searchFixture {
				tree := newRackTree([]int{1}, 4, fitTestNodeResources())
				tree.realNodes[rackTreeRack(0, 0)] = sets.New[string]()
				podGroup, pods := searchTestRackJob(2, api.BuildResourceList("4", "1Gi"))
				return searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			results := map[bool]string{}
			counts := map[bool]searchCallbackCounts{}
			for _, fitBound := range []bool{false, true} {
				callbacks := &searchCallbacks{}
				ssn := tt.build().execute(t, callbacks, fitTestOptions(fitBound)...)
				results[fitBound] = describeSearchResult(ssn)
				counts[fitBound] = callbacks.counts()

				placed := sets.KeySet(placedNodes(ssn.Jobs[searchTestJobID()]))
				assert.ElementsMatch(t, tt.wantPlaced, sets.List(placed), "fitBound=%t", fitBound)
			}
			assert.Equal(t, results[false], results[true])
			if tt.wantLeftOut {
				assert.Positive(t, counts[true].taskAttempts)
				assert.Less(t, counts[true].taskAttempts, counts[false].taskAttempts)
				return
			}
			assert.Equal(t, counts[false], counts[true])
		})
	}
}

// The number of tasks that the resources of a HyperNode must hold is the
// number that is still missing for the job, or for the SubGroup of a job with
// SubGroup policy, to become ready.
func TestAllocateFitBoundNeededTasks(t *testing.T) {
	worker := func(name, node string, phase v1.PodPhase, group string) *v1.Pod {
		return util.BuildPod(searchTestNamespace, searchTestJob+"-"+name, node, phase, api.BuildResourceList("4", "1Gi"), searchTestJob,
			map[string]string{searchTestRoleLabel: "worker" + group}, nil)
	}
	pending := func(count int) []*v1.Pod {
		pods := make([]*v1.Pod, 0, count)
		for i := 0; i < count; i++ {
			pods = append(pods, worker(fmt.Sprintf("task-%d", i), "", v1.PodPending, ""))
		}
		return pods
	}
	rackJob := func(minAvailable int32, phase schedulingv1beta1.PodGroupPhase) *schedulingv1beta1.PodGroup {
		return util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, minAvailable, nil,
			phase, "hard", searchTestRackTier)
	}

	tests := []struct {
		name string
		// usedCPU lists the CPUs other pods use on the four 8-CPU nodes of
		// the rack, or of both racks; usedCPUByRack lists them rack by rack.
		usedCPU       []int
		usedCPUByRack [][]int
		build         func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod)
		// wantPlaced is the number of tasks placed with and without the fit bound.
		wantPlaced int
		// wantLeftOut is what the fit bound reports of the rack it leaves out
		// last.
		wantLeftOut string
		// wantUnreported is a reason of a rack tried before that one, which
		// must not be reported next to it.
		wantUnreported string
	}{
		{
			name:    "a job that needs both tasks in a rack with room for one",
			usedCPU: []int{4, 6, 6, 8},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				return newRackTree([]int{1}, 4, fitTestNodeResources()), rackJob(2, schedulingv1beta1.PodGroupInqueue), pending(2)
			},
			wantLeftOut: "In hyperNode zone-0-rack-0: resources fit at most 1 of 2 required pods: Insufficient cpu.",
		},
		{
			// Once two tasks are placed the job is ready, and one more task
			// is enough for the rest of it.
			name:    "a job that needs two of its four tasks in a rack with room for two",
			usedCPU: []int{4, 4, 6, 8},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				return newRackTree([]int{1}, 4, fitTestNodeResources()), rackJob(2, schedulingv1beta1.PodGroupInqueue), pending(4)
			},
			wantPlaced:  2,
			wantLeftOut: "In hyperNode zone-0-rack-0: resources fit at most 0 of 1 required pods: Insufficient cpu.",
		},
		{
			name:    "a job that needs two of its four tasks in a rack with room for one",
			usedCPU: []int{4, 6, 6, 8},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				return newRackTree([]int{1}, 4, fitTestNodeResources()), rackJob(2, schedulingv1beta1.PodGroupInqueue), pending(4)
			},
			wantLeftOut: "In hyperNode zone-0-rack-0: resources fit at most 1 of 2 required pods: Insufficient cpu.",
		},
		{
			// The running tasks are on the last two nodes. The rack is tried
			// for the two new tasks and left out for the one that remains.
			name:    "a job that runs and gets more tasks in a rack with room for one",
			usedCPU: []int{4, 6, 4, 4},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				pods := append(pending(2),
					worker("running-0", rackTreeNode(0, 0, 2), v1.PodRunning, ""), worker("running-1", rackTreeNode(0, 0, 3), v1.PodRunning, ""))
				return newRackTree([]int{1}, 4, fitTestNodeResources()), rackJob(2, schedulingv1beta1.PodGroupRunning), pods
			},
			wantPlaced:  1,
			wantLeftOut: "In hyperNode zone-0-rack-0: resources fit at most 0 of 1 required pods: Insufficient cpu.",
		},
		{
			name:    "a job that runs and gets more tasks in a rack without room",
			usedCPU: []int{6, 6, 4, 4},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				pods := append(pending(2),
					worker("running-0", rackTreeNode(0, 0, 2), v1.PodRunning, ""), worker("running-1", rackTreeNode(0, 0, 3), v1.PodRunning, ""))
				return newRackTree([]int{1}, 4, fitTestNodeResources()), rackJob(2, schedulingv1beta1.PodGroupRunning), pods
			},
			wantLeftOut: "In hyperNode zone-0-rack-0: resources fit at most 0 of 1 required pods: Insufficient cpu.",
		},
		{
			// The first node has 4 CPUs left. The small task is placed on it
			// and makes the job ready. The large tasks that remain are counted
			// on their own: the 2 CPUs that are left hold none of them.
			name:    "a job whose first task is placed and whose other tasks are larger",
			usedCPU: []int{4, 8, 8, 8},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				pods := []*v1.Pod{
					searchTestTask("task-0", "2", "small", nil, nil),
					searchTestTask("task-1", "8", "large", nil, nil),
					searchTestTask("task-2", "8", "large", nil, nil),
				}
				return newRackTree([]int{1}, 4, fitTestNodeResources()), rackJob(1, schedulingv1beta1.PodGroupInqueue), pods
			},
			wantPlaced:  1,
			wantLeftOut: "In hyperNode zone-0-rack-0: resources fit at most 0 of 1 required pods: Insufficient cpu.",
		},
		{
			// The job needs four tasks; each of its SubGroups needs its two
			// tasks in one rack.
			name:    "SubGroups of two tasks in racks with room for one",
			usedCPU: []int{4, 6, 6, 8},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				var pods []*v1.Pod
				for _, group := range []string{"-0", "-1"} {
					pods = append(pods, worker("group"+group+"-task-0", "", v1.PodPending, group), worker("group"+group+"-task-1", "", v1.PodPending, group))
				}
				return newRackTree([]int{2}, 4, fitTestNodeResources()), podGroup, pods
			},
			wantLeftOut: "In hyperNode zone-0-rack-1: resources fit at most 1 of 2 required pods: Insufficient cpu.",
		},
		{
			// The first rack has room for the large task and is tried: the
			// small task finds no node. The second rack has no room for the
			// large task and is left out. What the trial in the first rack
			// left for the small task does not stay next to it.
			name:          "a SubGroup whose first rack is tried and whose second rack is left out",
			usedCPUByRack: [][]int{{2, 6, 6, 8}, {4, 6, 6, 6}},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				group := map[string]string{tieTestGroupLabel: "0"}
				pods := []*v1.Pod{searchTestTask("task-0", "6", "large", group, nil), searchTestTask("task-1", "4", "small", group, nil)}
				return newRackTree([]int{2}, 4, fitTestNodeResources()), podGroup, pods
			},
			wantLeftOut:    "In hyperNode zone-0-rack-1: resources fit at most 1 of 2 required pods: Insufficient cpu.",
			wantUnreported: "In hyperNode zone-0-rack-0",
		},
		{
			// The third task is behind a gate that is not the scheduler's, so
			// two tasks are there to place while the job needs three. The rack
			// has 13 CPUs left, more than three tasks request.
			name:    "a job that needs more tasks than it has to place, in a rack with room for one",
			usedCPU: []int{4, 5, 5, 5},
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				pods := pending(3)
				pods[2].Spec.SchedulingGates = []v1.PodSchedulingGate{{Name: "example.com/gate"}}
				return newRackTree([]int{1}, 4, fitTestNodeResources()), rackJob(3, schedulingv1beta1.PodGroupInqueue), pods
			},
			wantLeftOut: "In hyperNode zone-0-rack-0: resources fit at most 1 of 3 required pods: Insufficient cpu.",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reports := map[bool]string{}
			for _, fitBound := range []bool{false, true} {
				tree, podGroup, pods := tt.build()
				for rack := 0; rack < len(tree.byTier[searchTestRackTier]); rack++ {
					used := tt.usedCPU
					if tt.usedCPUByRack != nil {
						used = tt.usedCPUByRack[rack]
					}
					pods = append(pods, searchTestOccupants(0, rack, used)...)
				}
				fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}
				ssn := fixture.execute(t, &searchCallbacks{}, fitTestOptions(fitBound)...)

				require.Len(t, placedNodes(ssn.Jobs[searchTestJobID()]), tt.wantPlaced, "fitBound=%t", fitBound)
				reports[fitBound] = describeSearchResult(ssn)
			}
			assert.NotContains(t, reports[false], "resources fit at most")
			assert.Contains(t, reports[true], tt.wantLeftOut)
			if tt.wantUnreported != "" {
				assert.NotContains(t, reports[true], tt.wantUnreported)
			}
		})
	}
}

// With the fit bound the jobs of the benchmark workloads are placed on the
// same nodes, with either search, and fragmented racks are not tried.
func TestAllocateFitBoundPlacesTheSame(t *testing.T) {
	for _, tt := range searchBenchTestCases() {
		for _, rankVerify := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/rankVerify=%t", tt.name, rankVerify), func(t *testing.T) {
				placed := map[bool]map[api.JobID][]string{}
				counts := map[bool]searchCallbackCounts{}
				for _, fitBound := range []bool{false, true} {
					var others []string
					if rankVerify {
						others = append(others, conf.EnableHyperNodeRankVerifyKey)
					}
					fixture := newSearchBenchFixture(t, tt.shape, tt.workload)
					ssn := framework.OpenSession(fixture.cache, fixture.tiers, searchConfiguration(fitTestOptions(fitBound, others...)...))
					New().Execute(ssn)
					placed[fitBound] = fixture.placedNodes(ssn)
					for _, nodes := range placed[fitBound] {
						slices.Sort(nodes)
					}
					counts[fitBound] = fixture.callbacks.counts()
					framework.CloseSession(ssn)
					cache.ShutdownMockSchedulerCache(fixture.cache)
				}

				assert.Equal(t, placed[false], placed[true])
				if tt.workload.fragmented {
					assert.Positive(t, counts[false].taskAttempts)
					assert.Zero(t, counts[true].taskAttempts)
					return
				}
				assert.Equal(t, counts[false], counts[true])
			})
		}
	}
}

// fitTestBroken fails every task before the predicates with an error that is
// no rejection.
type fitTestBroken struct{}

const fitTestBrokenPlugin = "fit-test-broken"

func (fitTestBroken) Name() string { return fitTestBrokenPlugin }

func (fitTestBroken) OnSessionOpen(ssn *framework.Session) {
	ssn.AddPrePredicateFn(fitTestBrokenPlugin, func(*api.TaskInfo) error { return errors.New("internal error") })
}

func (fitTestBroken) OnSessionClose(*framework.Session) {}

// A HyperNode that the fit bound leaves out is recorded for the unschedulable
// job cache as a rejection by the resources that names every task and no node:
// the job is looked at again when resources are released on any node. With the
// fit bound the same holds for a HyperNode that the check of the total
// resources removes from the search, when the job is recorded at all.
func TestAllocateFitBoundUnschedulableJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)
	const (
		taskA = api.TaskID(searchTestNamespace + "-" + searchTestJob + "-task-0")
		taskB = api.TaskID(searchTestNamespace + "-" + searchTestJob + "-task-1")
	)

	tests := []struct {
		name string
		// taskCPU lists the CPUs the two tasks request.
		taskCPU [2]string
		// usedCPU lists the CPUs in use on the four 8-CPU nodes of both racks.
		usedCPU [2][]int
		// minResources makes the PodGroup ask for what its tasks request, as
		// the Job controller does, so that the total resources of a rack are
		// checked for the job as well as for its SubJob.
		minResources bool
		// withLargerJob adds a job that is handled first and whose two tasks
		// request more than a rack has left.
		withLargerJob bool
		// broken makes every trial fail without a rejection.
		broken bool
		// emptyRack adds a third rack, which has no nodes.
		emptyRack bool
		// build, when set, replaces the tree, the PodGroup and the pods.
		build func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod)
		// tryAllOnly leaves out the search that ranks, which ends the search
		// of a SubGroup at the first rack that works and then does not record
		// the job.
		tryAllOnly bool
		// subGroups tells that the job has SubGroups: it is also searched
		// with its HyperNodes ranked for the job.
		subGroups bool
		// wantTasks and wantKeys are those of the rejection by the resources,
		// with and without the fit bound. Without tasks there is no rejection.
		wantTasks map[bool][]api.TaskID
		wantKeys  map[bool]bool
	}{
		{
			// Without the fit bound the second task is the one that fails, on
			// the nodes of the racks.
			name:      "both racks have room for one of the two tasks",
			taskCPU:   [2]string{"4", "4"},
			usedCPU:   [2][]int{{4, 6, 6, 8}, {4, 6, 6, 8}},
			wantTasks: map[bool][]api.TaskID{false: {taskB}, true: {taskA, taskB}},
			wantKeys:  map[bool]bool{false: true, true: false},
		},
		{
			// The first node of the first rack has room for either task, which
			// is all the fit bound sees, so the rack is tried: the second task
			// fails on its nodes. The second rack has no room for the first
			// task and is left out, so the rejection of the job names no node.
			name:      "a rack that is tried and a rack that is left out",
			taskCPU:   [2]string{"6", "4"},
			usedCPU:   [2][]int{{2, 6, 6, 8}, {4, 6, 6, 6}},
			wantTasks: map[bool][]api.TaskID{false: {taskA, taskB}, true: {taskA, taskB}},
			wantKeys:  map[bool]bool{false: true, true: false},
		},
		{
			// The first rack is tried as above. The second rack has 6 CPUs
			// left, fewer than the 10 the tasks request, so the check of the
			// total resources removes it: it leaves no rejection without the
			// fit bound, and one that names no node with it.
			name:      "a rack that is tried and a rack that the total resources remove",
			taskCPU:   [2]string{"6", "4"},
			usedCPU:   [2][]int{{2, 6, 6, 8}, {6, 6, 6, 8}},
			wantTasks: map[bool][]api.TaskID{false: {taskB}, true: {taskA, taskB}},
			wantKeys:  map[bool]bool{false: true, true: false},
		},
		{
			name:         "a rack that is tried and a rack that the total resources remove for the job",
			taskCPU:      [2]string{"6", "4"},
			usedCPU:      [2][]int{{2, 6, 6, 8}, {6, 6, 6, 8}},
			minResources: true,
			wantTasks:    map[bool][]api.TaskID{false: {taskB}, true: {taskA, taskB}},
			wantKeys:     map[bool]bool{false: true, true: false},
		},
		{
			// No rack is tried, so there is no rejection to complete, and the
			// job is not recorded.
			name:    "the total resources remove both racks",
			taskCPU: [2]string{"6", "4"},
			usedCPU: [2][]int{{6, 6, 6, 8}, {6, 6, 6, 8}},
		},
		{
			// The racks that are removed for the other job do not count for
			// this one, whose racks are both tried.
			name:          "the total resources remove both racks for another job",
			taskCPU:       [2]string{"6", "4"},
			usedCPU:       [2][]int{{2, 6, 6, 8}, {2, 6, 6, 8}},
			withLargerJob: true,
			wantTasks:     map[bool][]api.TaskID{false: {taskB}, true: {taskB}},
			wantKeys:      map[bool]bool{false: true, true: true},
		},
		{
			// The first rack has room for one task and is left out. The trial
			// in the second rack, which is empty, fails for a reason the cache
			// is not told, so resources are not all the job waits for, and it
			// is not recorded.
			name:    "a rack that is left out and a rack whose trial leaves no rejection",
			taskCPU: [2]string{"4", "4"},
			usedCPU: [2][]int{{4, 6, 6, 8}, {0, 0, 0, 0}},
			broken:  true,
		},
		{
			// Two SubGroups in racks of a job in a zone, and two zones of one
			// rack. The first zone has 10 CPUs left, fewer than the 16 the job
			// requests, and is removed for the job. In the rack of the second
			// zone every node has 4 CPUs left: the SubGroup of small tasks is
			// placed, the one of large tasks finds the rack left out, or, when
			// it is tried, no node for its first task.
			name:      "a zone that the total resources remove for the job and a rack that is left out for a SubGroup",
			usedCPU:   [2][]int{{4, 6, 6, 6}, {4, 4, 4, 4}},
			subGroups: true,
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				minResources := api.BuildResourceList("16", "4Gi")
				podGroup.Spec.MinResources = &minResources
				large, small := map[string]string{tieTestGroupLabel: "0"}, map[string]string{tieTestGroupLabel: "1"}
				return newRackTree([]int{1, 1}, 4, fitTestNodeResources()), podGroup, []*v1.Pod{
					searchTestTask("task-0", "6", "large", large, nil), searchTestTask("task-1", "6", "large", large, nil),
					searchTestTask("task-2", "2", "small", small, nil), searchTestTask("task-3", "2", "small", small, nil),
				}
			},
			wantTasks: map[bool][]api.TaskID{false: {taskA}, true: {taskA, taskB,
				api.TaskID(searchTestNamespace + "-" + searchTestJob + "-task-2"), api.TaskID(searchTestNamespace + "-" + searchTestJob + "-task-3")}},
			wantKeys: map[bool]bool{false: true, true: false},
		},
		{
			// As the row with a rack that is tried and a rack that is left
			// out. The trial in the rack without nodes leaves no rejection;
			// the one in the first rack does, so the job is recorded, and the
			// rack that is left out with it.
			name:      "a rack that is tried, a rack that is left out and a rack without nodes",
			taskCPU:   [2]string{"6", "4"},
			usedCPU:   [2][]int{{2, 6, 6, 8}, {4, 6, 6, 6}},
			emptyRack: true,
			wantTasks: map[bool][]api.TaskID{false: {taskA, taskB}, true: {taskA, taskB}},
			wantKeys:  map[bool]bool{false: true, true: false},
		},
		{
			// Two SubGroups in racks of a job in the zone. The racks have
			// fewer CPUs left than the 12 the job requests, so only the zone
			// is tried for the job. The first SubGroup finds no node for its
			// small task in the first rack and is placed in the second; what
			// the first rack rejected is dropped, because the SubGroup cannot
			// move there any more. The second SubGroup needs 12Gi twice: the
			// first rack has that on one node and is left out, or rejects the
			// second task when it is tried, and the second rack has no CPU
			// left. The trial that failed left a rejection, so the racks that
			// were left out still make a record of their own.
			name:       "a rack that is left out for a SubGroup after a trial of another SubGroup failed and was dropped",
			tryAllOnly: true,
			build: func() (*rackTree, *schedulingv1beta1.PodGroup, []*v1.Pod) {
				policy := util.BuildSubGroupPolicyWithSubGroupSize("worker", []string{tieTestGroupLabel}, "hard", searchTestRackTier, 2)
				podGroup := util.BuildPodGroupWithSubGroupPolicy(searchTestJob, searchTestNamespace, "", searchTestQueue, 4, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier, []schedulingv1beta1.SubGroupPolicySpec{policy})
				minResources := api.BuildResourceList("12", "26Gi")
				podGroup.Spec.MinResources = &minResources
				first := map[string]string{tieTestGroupLabel: "0"}
				wide := func(name string) *v1.Pod {
					return util.BuildPod(searchTestNamespace, searchTestJob+"-"+name, "", v1.PodPending, api.BuildResourceList("1", "12Gi"),
						searchTestJob, map[string]string{searchTestRoleLabel: "wide", tieTestGroupLabel: "1"}, nil)
				}
				pods := []*v1.Pod{
					searchTestTask("task-0", "6", "large", first, nil), searchTestTask("task-1", "4", "small", first, nil),
					wide("task-2"), wide("task-3"),
				}
				pods = append(pods, searchTestOccupants(0, 0, []int{2, 6, 6, 8})...)
				pods = append(pods, searchTestOccupants(0, 1, []int{2, 0, 8, 8})...)
				pods = append(pods, searchTestOccupant(rackTreeNode(0, 1, 1), api.BuildResourceList("4", "6Gi")))
				return newRackTree([]int{2}, 4, fitTestNodeResources()), podGroup, pods
			},
			wantTasks: map[bool][]api.TaskID{
				false: {api.TaskID(searchTestNamespace + "-" + searchTestJob + "-task-3")},
				true: {taskA, taskB,
					api.TaskID(searchTestNamespace + "-" + searchTestJob + "-task-2"), api.TaskID(searchTestNamespace + "-" + searchTestJob + "-task-3")},
			},
			wantKeys: map[bool]bool{false: true, true: false},
		},
	}
	for _, tt := range tests {
		searches := []struct{ rankVerify, subGroupJobRank, fitBound bool }{
			{false, false, false}, {false, false, true}, {true, false, false}, {true, false, true},
		}
		if tt.subGroups {
			searches = append(searches, struct{ rankVerify, subGroupJobRank, fitBound bool }{true, true, false},
				struct{ rankVerify, subGroupJobRank, fitBound bool }{true, true, true})
		}
		for _, options := range searches {
			if tt.tryAllOnly && options.rankVerify {
				continue
			}
			name := fmt.Sprintf("%s/rankVerify=%t/fitBound=%t", tt.name, options.rankVerify, options.fitBound)
			if options.subGroupJobRank {
				name += "/subGroupJobRank"
			}
			t.Run(name, func(t *testing.T) {
				fitBound := options.fitBound
				var others []string
				if options.rankVerify {
					others = append(others, conf.EnableHyperNodeRankVerifyKey)
				}
				if options.subGroupJobRank {
					others = append(others, conf.EnableSubGroupJobRankVerifyKey)
				}
				tree := newRackTree([]int{2}, 4, fitTestNodeResources())
				if tt.emptyRack {
					tree = newRackTree([]int{3}, 4, fitTestNodeResources())
					tree.realNodes[rackTreeRack(0, 2)] = sets.New[string]()
				}
				podGroup, _ := searchTestRackJob(2, nil)
				if tt.minResources {
					minResources := api.BuildResourceList("10", "2Gi")
					podGroup.Spec.MinResources = &minResources
				}
				podGroups := []*schedulingv1beta1.PodGroup{podGroup}
				pods := []*v1.Pod{
					searchTestTask("task-0", tt.taskCPU[0], "first", nil, nil),
					searchTestTask("task-1", tt.taskCPU[1], "second", nil, nil),
				}
				if tt.withLargerJob {
					// Jobs are handled in the order of their names.
					const largerJob = "a-" + searchTestJob
					require.Less(t, largerJob, searchTestJob)
					podGroups = append(podGroups, util.BuildPodGroupWithNetWorkTopologies(largerJob, searchTestNamespace, "", searchTestQueue, 2, nil,
						schedulingv1beta1.PodGroupInqueue, "hard", searchTestRackTier))
					for i := 0; i < 2; i++ {
						pods = append(pods, util.BuildPod(searchTestNamespace, fmt.Sprintf("%s-task-%d", largerJob, i), "", v1.PodPending,
							api.BuildResourceList("8", "1Gi"), largerJob, map[string]string{searchTestRoleLabel: "worker"}, nil))
					}
				}
				if tt.build != nil {
					tree, podGroup, pods = tt.build()
					podGroups = []*schedulingv1beta1.PodGroup{podGroup}
				}
				// The racks are numbered within their zone.
				for rack, used := range tt.usedCPU {
					zone := 0
					if len(tree.byTier[searchTestZoneTier]) > 1 {
						zone, rack = rack, 0
					}
					pods = append(pods, searchTestOccupants(zone, rack, used)...)
				}
				unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
				fixture := searchFixture{
					tree: tree, podGroups: podGroups, pods: pods,
					sessionOptions: []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulableJobs)},
				}
				if tt.broken {
					fixture.tiers = searchTestTiers()
					fixture.tiers[1].Plugins = append([]conf.PluginOption{{Name: fitTestBrokenPlugin, EnabledPredicate: ptr.To(true)}},
						fixture.tiers[1].Plugins...)
					fixture.plugins = map[string]framework.PluginBuilder{
						fitTestBrokenPlugin: func(framework.Arguments) framework.Plugin { return fitTestBroken{} },
					}
				}
				ssn, closeSession := fixture.run(&searchCallbacks{}, fitTestOptions(fitBound, others...)...)
				placed := placedNodes(ssn.Jobs[searchTestJobID()])
				// The rejections are recorded when the session is closed.
				closeSession()
				require.Empty(t, placed)

				var byResources []unschedulable.Rejection
				for _, rejection := range unschedulableJobs.recorded[searchTestJobID()] {
					if rejection.Plugin == resourcefit.ProviderName {
						byResources = append(byResources, rejection)
					}
				}
				if tt.wantTasks[fitBound] == nil {
					require.Empty(t, unschedulableJobs.recorded[searchTestJobID()])
					return
				}
				require.Len(t, byResources, 1)
				assert.Equal(t, unschedulable.RejectionPredicate, byResources[0].Source)
				assert.ElementsMatch(t, tt.wantTasks[fitBound], byResources[0].Tasks)
				assert.Equal(t, tt.wantKeys[fitBound], len(byResources[0].HintKeys) > 0)
			})
		}
	}
}

// fitTestOveruse reports the queue overused once the job of the search tests
// has as many tasks placed as it needs, so that the tasks that remain are not
// searched in the same session.
type fitTestOveruse struct{}

const fitTestOverusePlugin = "fit-test-overuse"

func (fitTestOveruse) Name() string { return fitTestOverusePlugin }

func (fitTestOveruse) OnSessionOpen(ssn *framework.Session) {
	ssn.AddOverusedFn(fitTestOverusePlugin, func(interface{}) bool {
		job := ssn.Jobs[searchTestJobID()]
		return job != nil && job.ReadyTaskNum() >= job.MinAvailable
	})
}

func (fitTestOveruse) OnSessionClose(*framework.Session) {}

// A HyperNode is left out for the number of tasks a job needs at that moment.
// When the job is then placed in another HyperNode, the tasks that remain need
// fewer, and what the trials recorded for them names the nodes that were tried
// only. The job is then not recorded for the unschedulable job cache, so that
// the tasks that remain are looked at again in the next session.
func TestAllocateFitBoundPlacedJobCache(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, volcanofeatures.UnschedulableJobCache, true)

	tests := []struct {
		name string
		// taskCPU lists the CPUs the tasks request; tasks that request the
		// same have the same role.
		taskCPU []string
		// usedCPU lists the CPUs in use on the four 8-CPU nodes of both racks.
		usedCPU [2][]int
		// overused makes the queue overused once the job has the tasks it
		// needs, so that the tasks that remain are not searched again.
		overused bool
		// subGroups makes the tasks that request the same a SubGroup of two
		// tasks that must share a rack. The job needs one of its SubGroups,
		// and is also searched with its racks ranked for the job.
		subGroups bool
		// wantRecorded tells whether the job is recorded without the fit
		// bound, by the search that tries all and by the search that ranks.
		wantRecorded map[bool]bool
	}{
		{
			// The first rack has room for three tasks. The second rack has
			// the CPUs of two tasks left and room for one. Without the fit
			// bound the task that found no node in the second rack is
			// recorded; it is placed in the first rack.
			name:         "tasks remain that the rack that was left out holds one by one",
			taskCPU:      []string{"4", "4", "4", "4"},
			usedCPU:      [2][]int{{0, 4, 8, 8}, {4, 6, 6, 8}},
			overused:     true,
			wantRecorded: map[bool]bool{false: true, true: true},
		},
		{
			// The first rack holds the two small tasks and not the large one.
			// The second rack has room for one small task. Without the fit
			// bound the large task is recorded with the nodes of the first
			// rack, and the small task that found no node in the second rack
			// with the nodes of that rack. With it, the nodes of the second
			// rack would be missing.
			name:         "a task remains that no rack holds",
			taskCPU:      []string{"4", "8", "4"},
			usedCPU:      [2][]int{{0, 8, 8, 7}, {4, 6, 6, 8}},
			wantRecorded: map[bool]bool{false: true, true: true},
		},
		{
			// The first rack holds the small SubGroup and one task of the
			// large one. The second rack has room for one small task. Without
			// the fit bound the tasks that found no node are recorded with
			// the nodes of their racks. With it, the first rack is left out
			// for the large SubGroup once the small one is placed, which
			// would be recorded for the number of tasks it needed.
			name:         "a SubGroup remains that no rack holds",
			taskCPU:      []string{"4", "4", "5", "5"},
			usedCPU:      [2][]int{{0, 4, 4, 6}, {4, 6, 6, 8}},
			subGroups:    true,
			wantRecorded: map[bool]bool{false: true, true: true},
		},
	}
	for _, tt := range tests {
		searches := []struct{ rankVerify, subGroupJobRank, fitBound bool }{
			{false, false, false}, {false, false, true}, {true, false, false}, {true, false, true},
		}
		if tt.subGroups {
			searches = append(searches, struct{ rankVerify, subGroupJobRank, fitBound bool }{true, true, false},
				struct{ rankVerify, subGroupJobRank, fitBound bool }{true, true, true})
		}
		for _, options := range searches {
			name := fmt.Sprintf("%s/rankVerify=%t/fitBound=%t", tt.name, options.rankVerify, options.fitBound)
			if options.subGroupJobRank {
				name += "/subGroupJobRank"
			}
			t.Run(name, func(t *testing.T) {
				// The job needs two of its tasks and may use the zone. The
				// second rack scores higher, so the search that ranks tries it
				// first.
				tree := newRackTree([]int{2}, 4, fitTestNodeResources())
				podGroup := util.BuildPodGroupWithNetWorkTopologies(searchTestJob, searchTestNamespace, "", searchTestQueue, 2, nil,
					schedulingv1beta1.PodGroupInqueue, "hard", searchTestZoneTier)
				if tt.subGroups {
					podGroup.Spec.SubGroupPolicy = []schedulingv1beta1.SubGroupPolicySpec{
						util.BuildSubGroupPolicyWithMinSubGroups("worker", []string{searchTestRoleLabel}, "hard", searchTestRackTier, 2, 1)}
				}
				var pods []*v1.Pod
				for i, cpu := range tt.taskCPU {
					pods = append(pods, searchTestTask(fmt.Sprintf("task-%d", i), cpu, "cpu-"+cpu, nil, nil))
				}
				for rack, used := range tt.usedCPU {
					pods = append(pods, searchTestOccupants(0, rack, used)...)
				}
				unschedulableJobs := &fakeUnschedulableCacheForAllocate{}
				fixture := searchFixture{
					tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods,
					sessionOptions: []framework.SessionOption{framework.WithUnschedulableJobCache(unschedulableJobs)},
				}
				if tt.overused {
					fixture.tiers = searchTestTiers()
					fixture.tiers[1].Plugins = append(fixture.tiers[1].Plugins,
						conf.PluginOption{Name: fitTestOverusePlugin, EnabledOverused: ptr.To(true)})
					fixture.plugins = map[string]framework.PluginBuilder{
						fitTestOverusePlugin: func(framework.Arguments) framework.Plugin { return fitTestOveruse{} },
					}
				}
				var others []string
				if options.rankVerify {
					others = append(others, conf.EnableHyperNodeRankVerifyKey)
				}
				if options.subGroupJobRank {
					others = append(others, conf.EnableSubGroupJobRankVerifyKey)
				}
				callbacks := &searchCallbacks{scores: map[string]float64{rackTreeRack(0, 1): 100}}
				ssn, closeSession := fixture.run(callbacks, fitTestOptions(options.fitBound, others...)...)
				job := ssn.Jobs[searchTestJobID()]
				placed := placedNodes(job)
				// The rejections are recorded when the session is closed.
				closeSession()

				require.Len(t, placed, 2)
				for _, node := range placed {
					require.Equal(t, rackTreeRack(0, 0), tree.rackOfNode[node])
				}
				recorded := unschedulableJobs.recorded[searchTestJobID()]
				assert.Equal(t, !options.fitBound && tt.wantRecorded[options.rankVerify], len(recorded) > 0)
				if tt.overused {
					// Every task that remains fits a node on its own.
					skip := unschedulable.ComputeSkip(job, recorded)
					assert.False(t, skip.Allocate)
					for _, task := range job.TaskStatusIndex[api.Pending] {
						assert.NotContains(t, skip.Tasks, task.UID, "task %s", task.Name)
					}
				}
			})
		}
	}
}
