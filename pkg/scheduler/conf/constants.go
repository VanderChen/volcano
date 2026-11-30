/*
Copyright 2024 The Volcano Authors.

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

package conf

const (
	// EnablePredicateErrCacheKey is the key whether predicate error cache is enabled
	EnablePredicateErrCacheKey = "predicateErrorCacheEnable"
	// EnableDeterministicTieBreakKey is the key whether the allocate action chooses
	// between equally scored HyperNodes or nodes by a tie key instead of at random
	EnableDeterministicTieBreakKey = "deterministicTieBreakEnable"
	// EnableHyperNodeRankVerifyKey is the key whether the allocate action ranks the
	// candidate HyperNodes before trying them and keeps the first trial that works
	EnableHyperNodeRankVerifyKey = "hyperNodeRankVerifyEnable"
	// EnableHyperNodeFitBoundKey is the key whether the allocate action leaves out,
	// without trying, the candidate HyperNodes whose resources cannot hold the
	// tasks that have to be placed
	EnableHyperNodeFitBoundKey = "hyperNodeFitBoundEnable"
	// EnableSubGroupJobRankVerifyKey is the key whether the allocate action also
	// ranks the candidate HyperNodes of a job with SubGroup policy before trying
	// them and keeps the first trial that works. It needs
	// EnableHyperNodeRankVerifyKey
	EnableSubGroupJobRankVerifyKey = "subGroupJobRankVerifyEnable"
	// EnableHyperNodeQueueNodeFilterKey is the key whether the allocate action
	// compares candidate HyperNodes by the nodes the queue can use instead of
	// by all their nodes
	EnableHyperNodeQueueNodeFilterKey = "hyperNodeQueueNodeFilterEnable"
	// EnableSubJobOrderRetryKey is the key whether the allocate action, after it
	// found no HyperNode for a job with SubGroup policy, tries the candidates
	// again in which a SubGroup had no room after another one was placed, with
	// other orders of the SubGroups
	EnableSubJobOrderRetryKey = "subJobOrderRetryEnable"
	// EnableHyperNodeDecisionRecordKey is the key whether the allocate action
	// records what its search decided about every candidate HyperNode, reports
	// a summary for a job that is not placed, and counts and logs the
	// decisions. It needs EnableHyperNodeRankVerifyKey
	EnableHyperNodeDecisionRecordKey = "hyperNodeDecisionRecordEnable"
)
