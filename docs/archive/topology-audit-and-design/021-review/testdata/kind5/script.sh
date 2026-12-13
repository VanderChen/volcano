#!/usr/bin/env bash
# Run under a capped scope inside the cpu scratch directory made for 021.
set -euo pipefail
umask 077
origin=2006640ed881e632119eedb9d3fac82819402301
tested=17de98e0524ff42cb240a252e07cead54f94a116
[[ $PWD =~ ^/tmp/volcano-review021\.[a-zA-Z0-9]+$ ]]
sha256sum -c SHA256SUMS
out=$(realpath "$1")
scratch=$(mktemp -d "$PWD/run.XXXXXX")
export HOME="$scratch"
cluster=vc-021-$(basename "$scratch" | cut -d. -f2 | tr '[:upper:]' '[:lower:]')
image="volcanosh/vc-scheduler:dev-021-${cluster##*-}"
export KUBECONFIG="$scratch/config"
created=0
network_created=0
export KIND_EXPERIMENTAL_DOCKER_NETWORK="$cluster"
built=0
original_limit=$(sysctl -n fs.inotify.max_user_instances)
adjusted=0
cleanup_review() {
  set +e
  if (( created )); then
    kind delete cluster --name "$cluster"
    echo "remaining containers for $cluster"
    docker ps -a --filter "label=io.x-k8s.kind.cluster=$cluster" --format '{{.Names}}'
  fi
  if (( built )); then docker image rm "$image"; fi
  if (( network_created )); then docker network rm "$cluster"; fi
  rm -f "$scratch/config" "$scratch/vc-scheduler" "$scratch/busybox.tar"
  if (( adjusted )); then
    if [[ "$(sysctl -n fs.inotify.max_user_instances)" == 256 ]]; then
      sysctl -w "fs.inotify.max_user_instances=$original_limit"
    fi
    echo "inotify after cleanup: $(sysctl -n fs.inotify.max_user_instances)"
  fi
  echo "remaining kind nodes: $(docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l)"
  uptime; free -g; df -h /
}
trap cleanup_review EXIT
trap 'exit 124' TERM INT HUP
watermark() {
  uptime; nproc; free -g; df -h /
  awk -v n="$(nproc)" '$1+8>=n*0.85{exit 1}' /proc/loadavg
  awk '/MemTotal:/ {m=$2} /MemAvailable:/ {if ($2<0.15*m+16*1024*1024) exit 1}' /proc/meminfo
  df -P / | awk 'NR==2 && $5+0>=85 {exit 1}'
}
stamp() { echo "=== $(date -u +%T) $*"; }
p7=$PWD
stamp "$cluster $tested"
watermark
instances=$(find /proc/[0-9]*/fd -lname anon_inode:inotify 2>/dev/null | wc -l || true)
if [[ "$original_limit" == 128 ]]; then
  adjusted=1
  sysctl -w fs.inotify.max_user_instances=256
fi
imax=$(sysctl -n fs.inotify.max_user_instances)
nodes=$(docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l)
echo "nodes=$nodes inotify=$instances/$imax"
(( nodes+4 <= 16 && 100*(instances+4*35) < 70*imax ))
[[ -z "$(docker ps -a -q --filter "label=io.x-k8s.kind.cluster=$cluster")" ]]
if docker image inspect "$image" >/dev/null 2>&1; then exit 1; fi
cat > "$out/kind.yaml" <<'EOF'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
- role: worker
- role: worker
- role: worker
EOF
docker network create --driver bridge "$cluster"
network_created=1
created=1
kind create cluster --name "$cluster" --image kindest/node@sha256:a1ed56cfb0e7b93589bdf97c8cd566405a265939e3620fc4f5de89adff580ae5 --config "$out/kind.yaml" --wait 120s
[[ "$(kubectl config current-context)" = "kind-$cluster" ]]
arch=$(kubectl get nodes -o jsonpath='{.items[0].status.nodeInfo.architecture}')
kubectl version -o json | jq '.serverVersion.gitVersion'
kubectl get nodes -o wide
stamp "building $image for linux/$arch"
watermark
[[ "$arch" = amd64 ]]
sha256sum vc-scheduler
tar -cf - vc-scheduler | docker import --platform "linux/$arch" --change 'ENTRYPOINT ["/vc-scheduler"]' - "$image"
built=1
docker image inspect --format '{{.Id}} {{.Architecture}}' "$image"
stamp 'loading local images'
kind load docker-image "$image" --name "$cluster"
stamp "loading baseline"
kind load image-archive "$PWD/base.tar" --name "$cluster"
stamp "saving busybox linux/amd64"
docker save --platform linux/amd64 busybox:1.36 -o "$scratch/busybox.tar"
kind load image-archive "$scratch/busybox.tar" --name "$cluster"
stamp 'installing volcano'
./helm install volcano ./chart -n volcano-system --create-namespace --set basic.image_tag_version="$origin" --set basic.image_pull_policy=IfNotPresent --set custom.scheduler_log_level=4 --set custom.scheduler_replicas=1 --wait --timeout 120s
kubectl -n volcano-system get pods -o wide
find /proc/[0-9]*/fd -lname anon_inode:inotify 2>/dev/null | wc -l || true
uptime; free -g
# Start scheduler once for initialization of default and root queues; snapshot later from rest.
for i in {1..35}; do
  if kubectl get queues.scheduling.volcano.sh default; then break; fi
  sleep 1
done
kubectl get queues.scheduling.volcano.sh default
kubectl -n volcano-system scale deploy volcano-scheduler --replicas=0
kubectl -n volcano-system wait --for=delete pod -l app=volcano-scheduler --timeout=60s
# Real kubelets report eight extended-resource units per worker.
mapfile -t workers < <(kubectl get nodes -l '!node-role.kubernetes.io/control-plane' -o json | jq -r '.items[].metadata.name' | sort)
[[ ${#workers[@]} == 3 ]]
A=${workers[0]}; B=${workers[1]}; C=${workers[2]}
for n in "${workers[@]}"; do
  kubectl patch node "$n" --subresource=status --type=json -p '[{"op":"add","path":"/status/capacity/vc015.volcano.sh~1slot","value":"8"}]'
  kubectl label node "$n" zone=z
done
kubectl label node "$A" "$B" pool=x
kubectl label node "$B" only=y
for i in {1..35}; do
  found=$(kubectl get nodes -o json | jq '[.items[]|select(.status.allocatable["vc015.volcano.sh/slot"]=="8")]|length')
  if [[ "$found" = 3 ]]; then break; fi
  sleep 1
done
[[ "$found" = 3 ]]
for n in a b c; do
  case "$n" in a) worker=$A;; b) worker=$B;; c) worker=$C;; esac
  cat <<EOF
---
apiVersion: topology.volcano.sh/v1alpha1
kind: HyperNode
metadata: {name: rack-$n}
spec:
  tier: 1
  tierName: rack
  members:
  - type: Node
    selector: {exactMatch: {name: $worker}}
EOF
done > "$out/tree.yaml"
cat >> "$out/tree.yaml" <<'EOF'
---
apiVersion: topology.volcano.sh/v1alpha1
kind: HyperNode
metadata: {name: zone-z}
spec:
  tier: 2
  tierName: zone
  members:
  - type: HyperNode
    selector: {exactMatch: {name: rack-a}}
  - type: HyperNode
    selector: {exactMatch: {name: rack-b}}
  - type: HyperNode
    selector: {exactMatch: {name: rack-c}}
EOF
kubectl apply -f "$out/tree.yaml"
kubectl get nodes -o json | jq '[.items[] | {name:.metadata.name,labels:.metadata.labels,allocatable:.status.allocatable}]' > "$out/nodes.json"
cat > "$out/peer.yaml" <<EOF
apiVersion: scheduling.volcano.sh/v1beta1
kind: PodGroup
metadata: {name: anchor, labels: {app: inference}}
spec: {queue: default, minMember: 1}
---
apiVersion: v1
kind: Pod
metadata:
  name: anchor
  annotations: {scheduling.k8s.io/group-name: anchor}
spec:
  schedulerName: volcano
  nodeName: $A
  terminationGracePeriodSeconds: 0
  containers:
  - name: main
    image: busybox:1.36
    command: ["sleep","3600"]
    resources:
      requests: {vc015.volcano.sh/slot: "3"}
      limits: {vc015.volcano.sh/slot: "3"}
EOF
kubectl apply -f "$out/peer.yaml"
kubectl wait --for=condition=Ready pod/anchor --timeout=40s
cat > "$out/recovery.yaml" <<'EOF'
apiVersion: scheduling.volcano.sh/v1beta1
kind: PodGroup
metadata: {name: recovery}
spec:
  queue: default
  minMember: 4
  networkTopology: {mode: hard, highestTierAllowed: 2}
  subGroupPolicy:
  - name: worker
    labelSelector: {matchLabels: {worker: "yes"}}
    matchLabelKeys: ["group"]
    subGroupSize: 2
    minSubGroups: 2
    networkTopology: {mode: hard, highestTierAllowed: 2}
  topologyAffinity:
    podGroupAntiAffinity:
      preferred:
      - podGroupSelector: {matchLabels: {app: inference}}
        weight: 20
        topologyTier: 1
EOF
pod_manifest() {
  local name=$1 slots=$2 node=$3
  cat <<EOF
---
apiVersion: v1
kind: Pod
metadata:
  name: $name
EOF
  case "$name" in
    x-running) echo '  labels: {sample: recovery, worker: "yes", group: "0", role: x}';;
    x-restored) echo '  labels: {sample: recovery, worker: "yes", group: "0", role: x, component: leader}';;
    y-*) echo '  labels: {sample: recovery, worker: "yes", group: "1", role: "y"}';;
    occupant-*) echo '  labels: {sample: recovery}';;
  esac
  if [[ "$name" != occupant-* ]]; then echo '  annotations: {scheduling.k8s.io/group-name: recovery}'; fi
  echo 'spec:'
  if [[ "$name" != occupant-* ]]; then echo '  schedulerName: volcano'; fi
  if [[ -n "$node" ]]; then echo "  nodeName: $node"; fi
  case "$name" in
    x-*) echo '  nodeSelector: {pool: x}';;
    y-*) cat <<'EOF'
  nodeSelector: {only: "y"}
  affinity:
    podAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
      - labelSelector: {matchLabels: {component: leader}}
        topologyKey: zone
EOF
    ;;
  esac
  cat <<EOF
  terminationGracePeriodSeconds: 0
  containers:
  - name: main
    image: busybox:1.36
    command: ["sleep","3600"]
    resources:
      requests: {vc015.volcano.sh/slot: "$slots"}
      limits: {vc015.volcano.sh/slot: "$slots"}
EOF
}
{
  pod_manifest occupant-b 4 "$B"
  pod_manifest occupant-c 5 "$C"
  pod_manifest x-running 1 "$A"
  pod_manifest x-restored 1 ''
  pod_manifest y-0 2 ''
  pod_manifest y-1 2 ''
} >> "$out/recovery.yaml"
# Scaled analogue of the original cross-domain case: each of B,C holds two pods.
sed 's/topologyTier: 2/topologyTier: 1/g;s/slot: "6"/slot: "4"/g' "$p7/manifests/hb-k1.yaml" > "$out/span.yaml"
sed 's/topologyTier: 2/topologyTier: 1/g;s/slot: "6"/slot: "4"/g;s/highestTierAllowed: 2/highestTierName: rack/g' "$p7/manifests/hb-k3.yaml" > "$out/hard.yaml"
sed 's/highestTierName: rack/highestTierName: retired-rack/' "$out/hard.yaml" > "$out/missing.yaml"
sed 's/topologyTier: 1/topologyTierName: retired-rack/' "$out/span.yaml" > "$out/rule.yaml"
snapshot() {
  local id=$1
  kubectl get pods -o wide | tee "$out/$id-pods.txt"
  kubectl get podgroups.scheduling.volcano.sh -o json | jq '[.items[] | {name:.metadata.name,spec,status}]' > "$out/$id-groups.json"
  kubectl get events -o json | jq '[.items[] | {kind:.involvedObject.kind,name:.involvedObject.name,reason,message,count}]' > "$out/$id-events.json"
}
scheduler_down() {
  kubectl -n volcano-system scale deploy volcano-scheduler --replicas=0
  kubectl -n volcano-system wait --for=delete pod -l app=volcano-scheduler --timeout=60s
}
for mode in base off rank all; do
  stamp "$mode"
  tag="$image"
  args='{}'
  gta='{}'
  case "$mode" in
    base) tag="volcanosh/vc-scheduler:$origin";;
    rank) args='{"hyperNodeRankVerifyEnable":true}';;
    all)
      args='{"deterministicTieBreakEnable":true,"hyperNodeRankVerifyEnable":true,"hyperNodeDecisionRecordEnable":true,"hyperNodeQueueNodeFilterEnable":true,"subJobOrderRetryEnable":true,"subGroupJobRankVerifyEnable":true,"hyperNodeFitBoundEnable":true}'
      gta='{"antiaffinity.usable-region.enable":true}';;
  esac
  sed "s|__ALLOCATE_ARGUMENTS__|$args|;s|__GROUP_TOPOLOGY_AFFINITY_ARGUMENTS__|$gta|" "$p7/scheduler-conf.tmpl.yaml" > "$out/$mode-config.yaml"
  kubectl apply -f "$out/$mode-config.yaml"
  kubectl -n volcano-system set image deploy/volcano-scheduler "volcano-scheduler=$tag"
  kubectl apply -f "$out/recovery.yaml"
  kubectl wait --for=condition=Ready pod/x-running pod/occupant-b pod/occupant-c --timeout=40s
  kubectl -n volcano-system scale deploy volcano-scheduler --replicas=1
  kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=60s
  kubectl -n volcano-system get pods -l app=volcano-scheduler -o jsonpath='{range .items[*]}{.metadata.name}{" "}{.spec.containers[0].image}{" "}{.status.containerStatuses[0].imageID}{"\n"}{end}' | tee "$out/$mode-image.txt"
  grep -q "$tag" "$out/$mode-image.txt"
  sleep 11
  snapshot "$mode-recovery"
  kubectl -n volcano-system logs deploy/volcano-scheduler > "$out/$mode-recovery.log"
  kubectl delete -f "$out/recovery.yaml" --wait --timeout=40s
  if [[ "$mode" == off || "$mode" == all ]]; then
    for caseid in hard missing span rule; do
      stamp "$mode $caseid"
      start=$(date -u +%Y-%m-%dT%H:%M:%SZ)
      kubectl apply -f "$out/$caseid.yaml"
      sleep 8
      snapshot "$mode-$caseid"
      kubectl -n volcano-system logs deploy/volcano-scheduler --since-time="$start" > "$out/$mode-$caseid.log"
      kubectl delete -f "$out/$caseid.yaml" --wait --timeout=40s
      sleep 1
    done
  fi
  scheduler_down
done
stamp "completed, cleaning up"
