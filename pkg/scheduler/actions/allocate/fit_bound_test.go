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
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	v1 "k8s.io/api/core/v1"

	"volcano.sh/volcano/pkg/scheduler/api"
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
