#!/usr/bin/env bash
# Usage: PHASE=<phase> cluster.sh up <volcano-worktree> <base-image-tag> | image <volcano-worktree> | down
#
#   up     create the Kind cluster vc-015-<phase> (from common/kind-config.yaml,
#          or from the file named by KIND_CONFIG), build the scheduler image of
#          the worktree as volcanosh/vc-scheduler:dev-015-<phase>, load it
#          together with the images of <base-image-tag> (controller and webhook,
#          which task 015 does not change, and the unmodified scheduler) and the
#          workload image, and install Volcano from the worktree's chart
#   image  rebuild and reload only the scheduler image, then restart the scheduler
#   down   delete the cluster and its kubeconfig
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
source "${here}/env.sh"

log() { echo "=== $(date -u +%H:%M:%S) $* ==="; }

build_scheduler() {
    local worktree="$1"
    log "build volcanosh/vc-scheduler:${IMAGE_TAG} from ${worktree} @ $(git -C "${worktree}" rev-parse --short HEAD)"
    # Not "make vc-scheduler-image": it compiles with one process per CPU of the host.
    "${here}/build-scheduler-image.sh" "${worktree}" "${IMAGE_TAG}"
    kind load docker-image "volcanosh/vc-scheduler:${IMAGE_TAG}" --name "${CLUSTER_NAME}"
}

# A pulled multi-platform image holds the content of one platform only, and
# "kind load docker-image" then fails to import it ("content digest ... not
# found"), so the workload image is loaded from an archive of the node's platform.
load_workload_image() {
    local arch archive
    arch="$(kubectl get nodes -o jsonpath='{.items[0].status.nodeInfo.architecture}')"
    archive="$(mktemp --suffix=.tar)"
    docker save --platform "linux/${arch}" "${WORKLOAD_IMAGE}" -o "${archive}"
    kind load image-archive "${archive}" --name "${CLUSTER_NAME}"
    rm -f "${archive}"
}

show_images() {
    kubectl -n volcano-system get pods \
        -o jsonpath='{range .items[*]}{.metadata.name}{"\n  image:   "}{.spec.containers[0].image}{"\n  imageID: "}{.status.containerStatuses[0].imageID}{"\n"}{end}'
    echo "local image id of volcanosh/vc-scheduler:${IMAGE_TAG}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${IMAGE_TAG}")"
}

case "${1:-}" in
up)
    worktree="$(cd "$2" && pwd)"
    base_tag="$3"
    # A cluster left by a failed "up" is reused instead of being created again.
    if kind get clusters 2>/dev/null | grep -qx "${CLUSTER_NAME}"; then
        log "reuse cluster ${CLUSTER_NAME}"
    else
        log "create cluster ${CLUSTER_NAME} (kubeconfig ${KUBECONFIG})"
        kind create cluster --name "${CLUSTER_NAME}" --config "${KIND_CONFIG:-${here}/kind-config.yaml}" --wait 180s
    fi
    echo "kubernetes: $(kubectl version -o json | jq -r .serverVersion.gitVersion), node architecture: $(kubectl get nodes -o jsonpath='{.items[0].status.nodeInfo.architecture}')"
    build_scheduler "${worktree}"
    # The unmodified scheduler is loaded too: the scenarios run against it first.
    for image in "volcanosh/vc-controller-manager:${base_tag}" "volcanosh/vc-webhook-manager:${base_tag}" \
        "volcanosh/vc-scheduler:${base_tag}"; do
        kind load docker-image "${image}" --name "${CLUSTER_NAME}"
    done
    load_workload_image
    log "install Volcano (scheduler ${IMAGE_TAG}, other components ${base_tag})"
    helm install volcano "${worktree}/installer/helm/chart/volcano" --namespace volcano-system --create-namespace \
        --set basic.image_tag_version="${base_tag}" --set basic.scheduler_image_tag_version="${IMAGE_TAG}" \
        --set basic.image_pull_policy=IfNotPresent --set custom.scheduler_log_level=4 --wait --timeout 240s
    show_images
    ;;
image)
    worktree="$(cd "$2" && pwd)"
    build_scheduler "${worktree}"
    kubectl -n volcano-system rollout restart deploy/volcano-scheduler
    kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s
    show_images
    ;;
down)
    kind delete cluster --name "${CLUSTER_NAME}"
    rm -f "${KUBECONFIG}"
    ;;
*)
    echo "usage: PHASE=<phase> $0 up <worktree> <base-image-tag> | image <worktree> | down" >&2
    exit 2
    ;;
esac
