#!/usr/bin/env bash
# Usage: disk-guard.sh
#
# Keeps the heavy jobs of task 015 from filling the root disk of the shared
# host (workspace AGENTS.md, "Host Resource Limits"). On 2026-11-30 the Go
# build cache had grown to 349 GB (every mutation and every forced-options run
# compiles and links its own test binaries) and the disk was full.
#
# 1. When the Go build cache is larger than VC015_GOCACHE_MAX_GB (100), the
#    entries that were not used for VC015_GOCACHE_KEEP_MIN minutes (360) are
#    deleted. Go refreshes the time of an entry when it is used, so builds that
#    are running keep theirs; a deleted entry is only compiled again.
#    ("go clean -cache" is not used: it would take the entries of running builds.)
# 2. Exit status 1 when less than 15% of the filesystem of the cache is free
#    afterwards: the caller must not start its job.
set -euo pipefail
cache="$(go env GOCACHE)"
max_gb="${VC015_GOCACHE_MAX_GB:-100}"
keep_min="${VC015_GOCACHE_KEEP_MIN:-360}"
if [[ -d "${cache}" ]]; then
    size_gb=$(( $(du -sk "${cache}" 2>/dev/null | cut -f1) / 1024 / 1024 ))
    if (( size_gb > max_gb )); then
        echo "disk-guard: Go build cache ${size_gb} GB > ${max_gb} GB, deleting entries not used for ${keep_min} minutes" >&2
        find "${cache}" -type f -mmin "+${keep_min}" -delete 2>/dev/null || true
    fi
fi
read -r total avail < <(df -k --output=size,avail "${cache}" | tail -1)
if (( 100 * avail < 15 * total )); then
    echo "disk-guard: only $(( avail / 1024 / 1024 )) GB of $(( total / 1024 / 1024 )) GB free on the filesystem of ${cache}; not starting" >&2
    exit 1
fi
