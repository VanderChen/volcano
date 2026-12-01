#!/usr/bin/env bash
# Environment shared by the Kind + KWOK benchmark scripts of task 015.
# Source it; do not execute it.
#
# The host is shared with other sessions. Every kind, kubectl and helm command
# of this task uses the private kubeconfig below, never ~/.kube/config, and a
# cluster name of its own.
_here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export CLUSTER_NAME="vc-015-bench"
# The kubeconfig holds cluster credentials, so it stays outside the task folder.
export KUBECONFIG="${VC015_KUBECONFIG:-/tmp/vc015-kube/kubeconfig}"
# 4 spines x 16 racks x 16 nodes, the shape of the Go benchmark's first case.
export KWOK_NODE_COUNT="${KWOK_NODE_COUNT:-1024}"
export ENABLE_TOPOLOGY=true
export TOPOLOGY_RACKS="${TOPOLOGY_RACKS:-64}"
export TOPOLOGY_SPINES="${TOPOLOGY_SPINES:-4}"
export CPU_PER_NODE=32
export MEMORY_PER_NODE=256Gi
unset _here
