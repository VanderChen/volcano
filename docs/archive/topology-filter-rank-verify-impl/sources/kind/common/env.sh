#!/usr/bin/env bash
# Environment of the Kind verification of task 015. Source it with the phase
# name set, for example: PHASE=p2 source env.sh
#
# The host is shared. Every command uses a kubeconfig of its own (outside the
# task folder, because it holds credentials) and a cluster named after the phase.
: "${PHASE:?set PHASE, for example PHASE=p2}"
export CLUSTER_NAME="vc-015-${PHASE}"
export KUBECONFIG="${VC015_KUBECONFIG_DIR:-/tmp/vc015-kube}/${CLUSTER_NAME}.kubeconfig"
export IMAGE_TAG="dev-015-${PHASE}"
mkdir -p "$(dirname "${KUBECONFIG}")"
chmod 700 "$(dirname "${KUBECONFIG}")"
# Image of the pods the scenarios create; it must exist locally.
export WORKLOAD_IMAGE="busybox:1.36"
