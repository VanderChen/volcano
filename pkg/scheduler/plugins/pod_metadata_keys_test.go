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

package plugins

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/util/sets"

	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	schedulingv1beta1 "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
	"volcano.sh/volcano/pkg/scheduler/conf"
	"volcano.sh/volcano/pkg/scheduler/framework"
	"volcano.sh/volcano/pkg/scheduler/plugins/binpack"
	"volcano.sh/volcano/pkg/scheduler/plugins/capacity"
	"volcano.sh/volcano/pkg/scheduler/plugins/cdp"
	"volcano.sh/volcano/pkg/scheduler/plugins/conformance"
	"volcano.sh/volcano/pkg/scheduler/plugins/deviceshare"
	"volcano.sh/volcano/pkg/scheduler/plugins/drf"
	"volcano.sh/volcano/pkg/scheduler/plugins/extender"
	"volcano.sh/volcano/pkg/scheduler/plugins/fairshare"
	"volcano.sh/volcano/pkg/scheduler/plugins/gang"
	grouptopologyaffinity "volcano.sh/volcano/pkg/scheduler/plugins/group-topology-affinity"
	networktopologyaware "volcano.sh/volcano/pkg/scheduler/plugins/network-topology-aware"
	"volcano.sh/volcano/pkg/scheduler/plugins/nodegroup"
	"volcano.sh/volcano/pkg/scheduler/plugins/nodeorder"
	"volcano.sh/volcano/pkg/scheduler/plugins/numaaware"
	"volcano.sh/volcano/pkg/scheduler/plugins/overcommit"
	"volcano.sh/volcano/pkg/scheduler/plugins/pdb"
	"volcano.sh/volcano/pkg/scheduler/plugins/predicates"
	"volcano.sh/volcano/pkg/scheduler/plugins/priority"
	"volcano.sh/volcano/pkg/scheduler/plugins/proportion"
	"volcano.sh/volcano/pkg/scheduler/plugins/rescheduling"
	resourcestrategyfit "volcano.sh/volcano/pkg/scheduler/plugins/resource-strategy-fit"
	"volcano.sh/volcano/pkg/scheduler/plugins/resourcequota"
	"volcano.sh/volcano/pkg/scheduler/plugins/sla"
	tasktopology "volcano.sh/volcano/pkg/scheduler/plugins/task-topology"
	"volcano.sh/volcano/pkg/scheduler/plugins/tdm"
	"volcano.sh/volcano/pkg/scheduler/plugins/usage"
	"volcano.sh/volcano/pkg/scheduler/uthelper"
)

// A plugin that decides where a pod is placed, or whether its job counts as
// placed, declares which labels and annotations of a pod it reads, so that two
// pods that differ in nothing that is read can be taken for the same. Until a
// plugin declares, what it reads is not known.
//
// The rows are the plugins that are built in, each alone in a session with
// every function enabled: what the session then knows to be read of a pod.
func TestPodMetadataKeysOfPlugins(t *testing.T) {
	tests := []struct {
		plugin    string
		arguments framework.Arguments
		// wantAnnotations are the annotation keys that are read. No plugin
		// reads a label of the pod it places.
		wantAnnotations []string
		// wantUnknown is set for a plugin that decides and does not
		// declare.
		wantUnknown bool
	}{
		// They decide, and declare.
		{plugin: predicates.PluginName},
		{
			// The cache of the predicates is by the pod template.
			plugin:          predicates.PluginName,
			arguments:       framework.Arguments{predicates.CachePredicate: true},
			wantAnnotations: []string{batch.PodTemplateKey},
		},
		{plugin: capacity.PluginName, wantAnnotations: []string{schedulingv1beta1.QueueAllocationGateKey}},
		{plugin: proportion.PluginName},
		{plugin: nodeorder.PluginName},
		{plugin: binpack.PluginName},
		{plugin: networktopologyaware.PluginName},
		{plugin: grouptopologyaffinity.PluginName},
		{plugin: nodegroup.PluginName},
		{plugin: gang.PluginName},
		{plugin: sla.PluginName},

		// They decide, and do not declare.
		{plugin: deviceshare.PluginName, wantUnknown: true},
		{plugin: resourcestrategyfit.PluginName, wantUnknown: true},
		{plugin: tdm.PluginName, wantUnknown: true},
		{plugin: tasktopology.PluginName, wantUnknown: true},
		{plugin: numaaware.PluginName, wantUnknown: true},
		{plugin: usage.PluginName, wantUnknown: true},
		{plugin: extender.PluginName, arguments: framework.Arguments{extender.ExtenderPredicateVerb: "predicate"}, wantUnknown: true},
		{plugin: extender.PluginName, arguments: framework.Arguments{extender.ExtenderPrioritizeVerb: "prioritize"}, wantUnknown: true},
		{plugin: extender.PluginName, arguments: framework.Arguments{extender.ExtenderJobReadyVerb: "jobReady"}, wantUnknown: true},

		// They register no function that decides.
		{plugin: extender.PluginName},
		{plugin: drf.PluginName},
		{plugin: priority.PluginName},
		{plugin: conformance.PluginName},
		{plugin: overcommit.PluginName},
		{plugin: cdp.PluginName},
		{plugin: rescheduling.PluginName},
		{plugin: fairshare.PluginName},
		{plugin: pdb.PluginName},
		{plugin: resourcequota.PluginName},
	}
	// Closing the session of a row forgets the builders of all plugins.
	builders := map[string]framework.PluginBuilder{}
	for _, tt := range tests {
		builder, found := framework.GetPluginBuilder(tt.plugin)
		require.True(t, found, "plugin %s is built in", tt.plugin)
		builders[tt.plugin] = builder
	}
	t.Cleanup(func() { uthelper.RegisterPlugins(builders) })
	for _, tt := range tests {
		name := tt.plugin
		for argument := range tt.arguments {
			name += " with " + argument
		}
		t.Run(name, func(t *testing.T) {
			option := conf.PluginOption{Name: tt.plugin, Arguments: tt.arguments}
			ApplyPluginConfDefaults(&option)
			test := uthelper.TestCommonStruct{Name: name, Plugins: map[string]framework.PluginBuilder{tt.plugin: builders[tt.plugin]}}
			ssn := test.RegisterSession([]conf.Tier{{Plugins: []conf.PluginOption{option}}}, nil)
			defer test.Close()

			labels, annotations, complete := ssn.PodMetadataKeysRead()

			assert.Equal(t, !tt.wantUnknown, complete)
			assert.Empty(t, sets.List(labels))
			assert.ElementsMatch(t, tt.wantAnnotations, sets.List(annotations))
		})
	}
}
