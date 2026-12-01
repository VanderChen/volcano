#!/usr/bin/env bash
# Usage: setup.sh <volcano-worktree> [step...]
#
# Creates the benchmark cluster of task 015 with the benchmark framework of the
# given Volcano worktree. Steps, in order (all of them when none is given):
#
#   cluster     Kind cluster with apiserver audit logging
#   images      build the Volcano images of the worktree and load them
#   exporter    build and load the audit exporter image
#   load-images    instead of "images": load the images tagged with the
#                  worktree's commit that exist locally already, without building
#   load-exporter  instead of "exporter": load the existing audit exporter image
#   nodes       KWOK controller and nodes with rack and spine labels
#   volcano     install Volcano from the worktree's chart with the built images
#   hypernodes  rack and spine HyperNodes (the framework's `make setup` omits them)
#   monitoring  Prometheus, Grafana, audit exporter
#
# The framework's `make build-images` loads every local volcanosh/vc-* image,
# whatever its tag, and fails on images left by other work on this host. The
# images step loads only the images tagged with the worktree's commit.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
source "${here}/env.sh"
worktree="$(cd "$1" && pwd)"
shift
bench="${worktree}/benchmark"
tag="$(git -C "${worktree}" rev-parse --verify HEAD)"
export TAG="${tag}"
exporter_image="volcanosh/kube-apiserver-audit-exporter:dev"

log() { echo "=== $(date -u +%H:%M:%S) $* ==="; }

step_cluster() {
    log "create cluster ${CLUSTER_NAME} (kubeconfig ${KUBECONFIG})"
    make -C "${bench}" create-cluster
    # The framework's Kind configuration makes the node lifecycle controller
    # look at nodes once an hour, so the not-ready taint a node gets when it
    # registers outlives its becoming Ready, and the taint manager evicts every
    # pod of the node 300 seconds after it starts. Remove the stale taint.
    kubectl wait --for=condition=Ready node --all --timeout=180s
    kubectl taint node --all node.kubernetes.io/not-ready:NoExecute- 2>/dev/null || true
}

step_images() {
    log "build Volcano images of ${worktree} @ ${tag}"
    make -C "${worktree}" images TAG="${tag}"
    for component in scheduler agent-scheduler controller-manager webhook-manager; do
        log "load volcanosh/vc-${component}:${tag}"
        kind load docker-image "volcanosh/vc-${component}:${tag}" --name "${CLUSTER_NAME}"
    done
}

# The images of an unchanged commit are built once and kept (the task keeps the
# images of its base commit until its end); building all of them again starts
# one compiler per CPU for each component.
step_load-images() {
    for component in scheduler agent-scheduler controller-manager webhook-manager; do
        docker image inspect "volcanosh/vc-${component}:${tag}" >/dev/null
        log "load volcanosh/vc-${component}:${tag}"
        kind load docker-image "volcanosh/vc-${component}:${tag}" --name "${CLUSTER_NAME}"
    done
}

step_load-exporter() {
    docker image inspect "${exporter_image}" >/dev/null
    log "load ${exporter_image}"
    kind load docker-image "${exporter_image}" --name "${CLUSTER_NAME}"
}

# At 2006640ed the exporter's Dockerfile builds with golang:1.26.2 while go.mod
# requires the Go version the component Dockerfiles use. Build from a copy of
# the Dockerfile with that builder image; the worktree stays untouched.
step_exporter() {
    local builder dockerfile
    builder="$(grep -m1 '^FROM golang:' "${worktree}/installer/dockerfile/scheduler/Dockerfile" | awk '{print $2}')"
    dockerfile="$(mktemp)"
    sed "s|^FROM golang:[^ ]* AS builder|FROM ${builder} AS builder|" "${bench}/manifests/audit-exporter/Dockerfile" > "${dockerfile}"
    log "build and load ${exporter_image} (builder ${builder})"
    docker build -f "${dockerfile}" -t "${exporter_image}" "${worktree}"
    rm -f "${dockerfile}"
    kind load docker-image "${exporter_image}" --name "${CLUSTER_NAME}"
}

step_nodes() {
    log "create ${KWOK_NODE_COUNT} KWOK nodes in ${TOPOLOGY_RACKS} racks / ${TOPOLOGY_SPINES} spines"
    make -C "${bench}" create-nodes
}

step_volcano() {
    log "install Volcano (image tag ${tag})"
    make -C "${bench}" install-volcano
}

step_hypernodes() {
    log "create HyperNodes"
    make -C "${bench}" create-hypernodes
}

step_monitoring() {
    log "install monitoring"
    make -C "${bench}" install-monitoring
}

steps=("$@")
if [[ ${#steps[@]} -eq 0 ]]; then
    steps=(cluster images exporter nodes volcano hypernodes monitoring)
fi
for step in "${steps[@]}"; do
    "step_${step}"
done

log "done"
echo "nodes: $(kubectl get nodes --no-headers | wc -l)"
echo "hypernodes: $(kubectl get hypernodes --no-headers 2>/dev/null | wc -l)"
kubectl get pods -n volcano-system -o wide 2>/dev/null || true
