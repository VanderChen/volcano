package allocate

import (
	"fmt"
	"testing"

	v1 "k8s.io/api/core/v1"
	resourcev1 "k8s.io/api/resource/v1"
	utilfeature "k8s.io/apiserver/pkg/util/feature"
	featuregatetesting "k8s.io/component-base/featuregate/testing"
	"k8s.io/kubernetes/pkg/features"
	"k8s.io/utils/ptr"

	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/api"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
	"volcano.sh/volcano/pkg/scheduler/util"
)

func TestScratchDRA(t *testing.T) {
	featuregatetesting.SetFeatureGateDuringTest(t, utilfeature.DefaultFeatureGate, features.DynamicResourceAllocation, true)

	const (
		racks       = 2
		driver      = "gpu.example.com"
		claim       = "claim"
		claimedTask = searchTestJob + "-group-0-task-0"
	)
	tiers := searchTestTiers()
	for i := range tiers {
		for j := range tiers[i].Plugins {
			if tiers[i].Plugins[j].Name == predicates.PluginName {
				tiers[i].Plugins[j].Arguments = framework.Arguments{predicates.DynamicResourceAllocationEnable: true}
			}
		}
	}

	for _, zonesShape := range [][]int{{2}, {1, 1}} {
		for bestRack := 0; bestRack < racks; bestRack++ {
			for _, keys := range [][]string{{}, {conf.EnableHyperNodeRankVerifyKey}, {conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey}} {
				t.Run(fmt.Sprintf("shape=%v best=%d keys=%d", zonesShape, bestRack, len(keys)), func(t *testing.T) {
					tree := newRackTree(zonesShape, 1, api.BuildResourceList("8", "16Gi", api.ScalarResource{Name: "pods", Value: "10"}))
					podGroup, pods := searchTestSubGroupJob(1, 1, api.BuildResourceList("4", "8Gi"))
					pod := util.BuildPodWithResourceClaim(searchTestNamespace, claimedTask, "", v1.PodPending, api.BuildResourceList("4", "8Gi"),
						searchTestJob, pods[0].Labels, nil,
						[]v1.ResourceClaim{{Name: "gpu", Request: "gpu"}}, []v1.PodResourceClaim{{Name: "gpu", ResourceClaimName: ptr.To(claim)}})
					bestNode := tree.nodes[bestRack].Name
					test := uthelper.TestCommonStruct{
						Plugins:   searchPluginBuilders(&searchCallbacks{}),
						PodGroups: []*schedulingv1beta1.PodGroup{podGroup, searchTestOccupantGroup()},
						Pods:      append([]*v1.Pod{pod}, searchTestOccupant(bestNode, api.BuildResourceList("2", "1Gi"))),
						Queues:    []*schedulingv1beta1.Queue{util.BuildQueue(searchTestQueue, 1, nil)},
						ResourceClaims: []*resourcev1.ResourceClaim{util.BuildResourceClaim(searchTestNamespace, claim,
							[]resourcev1.DeviceRequest{util.BuildDeviceRequest("gpu", driver, nil, nil, nil)}, nil, nil)},
						DeviceClasses: []*resourcev1.DeviceClass{util.BuildDeviceClass(driver,
							[]resourcev1.DeviceSelector{{CEL: &resourcev1.CELDeviceSelector{Expression: fmt.Sprintf("device.driver == '%s'", driver)}}}, nil)},
						ExpectBindsNum: 1,
						ExpectBindMap:  map[string]string{searchTestNamespace + "/" + claimedTask: bestNode},
					}
					tree.applyTo(&test)
					for _, node := range test.Nodes {
						test.ResourceSlices = append(test.ResourceSlices, util.BuildResourceSlice("slice-"+node.Name, driver, node.Name,
							resourcev1.ResourcePool{Name: "pool-" + node.Name, Generation: 1, ResourceSliceCount: 1},
							[]resourcev1.Device{util.BuildDevice("gpu-1", nil, nil)}))
					}
					test.RegisterSession(tiers, searchConfiguration(keys...))
					defer test.Close()

					test.Run([]framework.Action{New()})

					t.Logf("bind check: %v", test.CheckBind(0))
				})
			}
		}
	}
}
