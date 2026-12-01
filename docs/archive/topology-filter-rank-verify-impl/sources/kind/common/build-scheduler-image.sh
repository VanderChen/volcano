#!/usr/bin/env bash
# Usage: build-scheduler-image.sh <volcano-worktree> <tag>
#
# Builds volcanosh/vc-scheduler:<tag> from the worktree the way
# "make vc-scheduler-image" does (same Dockerfile, same context, same build
# command), except that the compile step inside the builder stage runs with
# GOFLAGS=-p=<n> (VC015_BUILD_PARALLELISM, 8 by default). Without it "go build"
# starts one compiler per CPU of the host, which alone takes the shared host
# to its limit (workspace AGENTS.md, "Host Resource Limits").
#
# The worktree is not modified: the changed Dockerfile is a temporary file
# outside it.
set -euo pipefail
worktree="$(cd "$1" && pwd)"
tag="$2"
parallelism="${VC015_BUILD_PARALLELISM:-8}"
build_line='RUN cd volcano && make vc-scheduler'
dockerfile="${worktree}/installer/dockerfile/scheduler/Dockerfile"

if [[ "$(grep -cxF "${build_line}" "${dockerfile}")" != 1 ]]; then
    echo "${dockerfile}: expected exactly one line '${build_line}'" >&2
    exit 1
fi

wait_for_quiet_host() {
    # Watermark: 85% of the CPUs and 85% of the memory of the host.
    local limit=$(( $(nproc) * 85 / 100 )) load
    while :; do
        load="$(cut -d' ' -f1 /proc/loadavg)"
        if (( ${load%.*} < limit - parallelism )) && (( $(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a >= 15*t)}' /proc/meminfo) )); then
            return 0
        fi
        echo "load average ${load} (limit ${limit}, the build adds about ${parallelism}) or available memory below 15%; waiting" >&2
        sleep 60
    done
}

scratch="$(mktemp -d)"
trap 'rm -rf "${scratch}"' EXIT
sed "s|^${build_line}\$|RUN cd volcano \&\& GOFLAGS=-p=${parallelism} make vc-scheduler|" "${dockerfile}" >"${scratch}/Dockerfile"
if cmp -s "${dockerfile}" "${scratch}/Dockerfile"; then
    echo "could not bound the build step of ${dockerfile}" >&2
    exit 1
fi

arch="$(go env GOARCH)"
if [[ -n "${KUBECONFIG:-}" ]] && node_arch="$(kubectl get nodes -o jsonpath='{.items[0].status.nodeInfo.architecture}' 2>/dev/null)" && [[ -n "${node_arch}" ]]; then
    arch="${node_arch}"
fi

wait_for_quiet_host
# The root disk: trim the Go build cache when it is large, stop when the disk is nearly full.
"$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/../../tools/disk-guard.sh"
echo "build volcanosh/vc-scheduler:${tag} from ${worktree} @ $(git -C "${worktree}" rev-parse --short HEAD) for linux/${arch}, go build -p=${parallelism}"
docker buildx build -t "volcanosh/vc-scheduler:${tag}" "${worktree}" \
    -f "${scratch}/Dockerfile" \
    --output=type=docker \
    --platform "linux/${arch}"
echo "image id: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${tag}")"
