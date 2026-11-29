# PodGroup Anti-Affinity User Guide

## Introduction

PodGroup anti-affinity places different PodGroups in separate HyperNode domains, such as racks or supernodes. It can be used to isolate workload instances across failure domains.

The `group-topology-affinity` plugin supports two types of rules:

- `required`: matching PodGroups must be placed in different domains.
- `preferred`: matching PodGroups are preferably placed in different domains, but may share a domain when needed.

## Environment setup

### Prerequisites

1. Install Volcano in your Kubernetes cluster. See the [Volcano Installation Guide](../../installer/README.md).
2. Configure the HyperNode topology for the Nodes running your workloads. See [Building Network Topology](how_to_use_network_topology_aware_scheduling.md#32-building-network-topology) or the [HyperNode Auto-Discovery Guide](how_to_use_hypernode_auto_discovery.md).

### Update scheduler ConfigMap

Update the Volcano scheduler configuration:

```shell
kubectl edit configmap -n volcano-system volcano-scheduler-configmap
```

Add `group-topology-affinity` to an existing `tiers[].plugins` list in `volcano-scheduler.conf`. Add `network-topology-aware` as well to use the combined network topology example below. Retain the existing actions and other plugins.

```yaml
- name: group-topology-affinity
  arguments:
    weight: 10
- name: network-topology-aware
  arguments:
    weight: 10
```

The `group-topology-affinity` plugin is not enabled by default. Its gradient and order hooks default to enabled and do not need explicit configuration. The optional `arguments.weight` controls the plugin's contribution to scoring and defaults to `1` for both plugins.

## Usage

### Configure required PodGroup anti-affinity

The following example separates PodGroups labeled `app: model-a` in the `default` namespace at the `supernode` tier. The HyperNode topology must contain that tier and enough domains to satisfy the rules.

Save the following configuration as `podgroup-a.yaml`:

```yaml
apiVersion: scheduling.volcano.sh/v1beta1
kind: PodGroup
metadata:
  name: inference-a
  namespace: default
  labels:
    app: model-a
spec:
  minMember: 2
  queue: default
  topologyAffinity:
    podGroupAntiAffinity:
      required:
      - podGroupSelector:
          matchLabels:
            app: model-a
        topologyTierName: supernode
```

Create `podgroup-b.yaml` with the same configuration, changing only `metadata.name` to `inference-b`. Apply both PodGroups:

```shell
kubectl apply -f podgroup-a.yaml -f podgroup-b.yaml
```

Configure the rule on each PodGroup that needs mutual isolation. `podGroupSelector` matches PodGroup labels, not Pod labels, and excludes the current PodGroup.

Each term must specify exactly one of `topologyTierName` and `topologyTier`, corresponding to HyperNode `spec.tierName` or `spec.tier`. All `required` terms must be satisfied.

### Create member Pods

Set `schedulerName: volcano` and use the `scheduling.k8s.io/group-name` annotation to associate each Pod with its PodGroup. For example, save the following as `pod-a-0.yaml`:

```yaml
apiVersion: v1
kind: Pod
metadata:
  name: inference-a-0
  namespace: default
  labels:
    app: model-a
  annotations:
    scheduling.k8s.io/group-name: inference-a
spec:
  schedulerName: volcano
  containers:
  - name: worker
    image: registry.k8s.io/pause:3.9
    resources:
      requests:
        cpu: "100m"
        memory: "64Mi"
```

Create a second Pod named `inference-a-1` in `pod-a-1.yaml`, using the same PodGroup annotation. Create `pod-b-0.yaml` and `pod-b-1.yaml` with Pod names `inference-b-0` and `inference-b-1`, and set their PodGroup annotation to `inference-b`.

```shell
kubectl apply -f pod-a-0.yaml -f pod-a-1.yaml -f pod-b-0.yaml -f pod-b-1.yaml
```

When using a workload controller, configure the policy on its PodGroup and ensure the controller preserves it. The `topologyAffinity` field shown here belongs to the PodGroup API.

### Verify the scheduling result

Check the Nodes selected for the Pods and their HyperNode membership:

```shell
kubectl get pods -n default -l app=model-a -o wide
kubectl get hypernodes
kubectl describe hypernode <hypernode-name>
```

Pods from `inference-a` and `inference-b` should not share a supernode. If there are no domains satisfying the required rules and resource requests, the affected Pods remain Pending.

### Let a PodGroup use several free domains

By default a PodGroup with a required term is placed inside one free domain of the tier of the term. In the example, the Pods of `inference-b` must all fit one supernode that `inference-a` does not occupy. If no single free supernode has room for them, they remain Pending, even when two free supernodes together have room.

The term only asks the PodGroup to stay out of the occupied domains. To let the scheduler place it across several free domains, turn on the usable region of the plugin:

```yaml
- name: group-topology-affinity
  arguments:
    weight: 10
    antiaffinity.usable-region.enable: true
```

The scheduler then also considers the HyperNodes that hold several domains, and uses only their Nodes outside the occupied domains. A PodGroup that fits one free domain, looked at on its own, is placed on the same Nodes as without the argument. To keep a PodGroup inside one domain, use `networkTopology` as in the next section; the argument does not change that.

What to expect with the argument:

- **Other PodGroups in the same scheduling cycle.** A PodGroup that is now placed across the free domains uses them. A PodGroup that the scheduler turns to later in the same cycle can then stay Pending where it was placed before: another PodGroup with a required term that needs one of those domains, the Pods an elastic PodGroup has beyond `minMember`, or a PodGroup without a term that would have used those Nodes. Of two PodGroups that exclude each other, the one the scheduler turns to first is placed.
- **Actions.** The argument takes effect for the `allocate` action. Preemption and reclaim do not make room for a PodGroup that needs several free domains.
- **Topology.** If the HyperNodes do not form a regular tree, for example because Node selectors of HyperNodes overlap, the scheduler behaves as without the argument. It logs an error when it first finds such a topology, and again only after the topology was regular, or the argument off, in between.
- **Pod reasons.** Pods of a PodGroup that is not placed can report `Schedulable` where they reported `Unschedulable` before, because the PodGroup is now tried in larger HyperNodes in which some of its Pods fit. A cluster autoscaler that acts on `Unschedulable` Pods does not see those Pods.
- **Unschedulable job cache.** With the `UnschedulableJobCache` feature gate, a PodGroup that a required term keeps off Nodes is not cached and is looked at in every scheduling cycle, so that it is placed as soon as the PodGroup that occupies the other Nodes goes away.
- **Nominated Nodes.** A Node that preemption nominated for a Pod is not used when it lies in an occupied domain. The Pod keeps its `nominatedNodeName`; the scheduler logs the Pod, the Node and the reason at verbosity 3.
- **Recorded placement.** A PodGroup that is placed across HyperNodes of the highest tier, which have no common HyperNode, gets the annotation `volcano.sh/job-allocated-hypernode: <cluster-top-hypernode>`, the name the scheduler uses for the cluster as a whole. This is a known limitation.
- **Turning the argument off.** A PodGroup that was placed across several free domains keeps running. A Pod of it that is recreated is placed in its free domain again. When Pods are missing in two domains at once, a PodGroup that is below `minMember` without them stays Pending until the argument is on again; a PodGroup whose running Pods still meet `minMember` gets them back one after the other.

### Combine anti-affinity with network topology affinity

To also keep all members of each PodGroup within one supernode, add `networkTopology` to the PodGroup specification before creating the workloads:

```yaml
spec:
  networkTopology:
    mode: hard
    highestTierName: supernode
```

Keep the `topologyAffinity` configuration from the required anti-affinity example. Each PodGroup will stay within one supernode, and the two PodGroups will use different supernodes.

### Configure preferred PodGroup anti-affinity

Use `preferred` instead of `required` when separation is desirable but not mandatory:

```yaml
topologyAffinity:
  podGroupAntiAffinity:
    preferred:
    - podGroupSelector:
        matchLabels:
          app: model-a
      topologyTierName: supernode
      weight: 80
```

Each preferred term must set `weight` to a value from `1` to `100`. A larger weight gives the preference more influence, but does not guarantee separation. Required terms must omit `weight`.

### Select PodGroups across namespaces

By default, `podGroupSelector` selects PodGroups in the current namespace. Use `namespaceSelector` to change the scope:

- Omit it to select only the current namespace.
- Set it to `{}` to select all namespaces.
- Provide a label selector to select namespaces by their labels.

The following rule selects PodGroups labeled `app: model-a` in namespaces labeled `environment: production`:

```yaml
topologyAffinity:
  podGroupAntiAffinity:
    required:
    - podGroupSelector:
        matchLabels:
          app: model-a
      namespaceSelector:
        matchLabels:
          environment: production
      topologyTierName: supernode
```

An empty `podGroupSelector: {}` matches all other PodGroups in the selected namespaces.

## Supported scope and limitations

The `allocate` action supports required and preferred PodGroup anti-affinity, namespace selection, and composition with `networkTopology`.

The following scenarios are not supported:

- Required or preferred PodGroup anti-affinity for BestEffort Pods scheduled by backfill. Whole-PodGroup isolation is not guaranteed if any members are placed through backfill.
- Affinity and anti-affinity between subGroups within a PodGroup.
- Affinity between different PodGroups.
- Automatic relocation of running Pods after label, policy, or topology changes.
- Evicting another PodGroup solely to clear an anti-affinity conflict.

## Troubleshooting

Check PodGroup and Pod events for scheduling failures:

```shell
kubectl describe podgroup -n default inference-a
kubectl describe pod -n default inference-a-0
```

- If rules have no effect, check the scheduler name, plugin configuration, PodGroup labels, and the limitations above.
- If Pods remain Pending, check the HyperNode tier, Node membership, available resources, and whether matching PodGroups already occupy all eligible domains.
- The message of a Pending PodGroup lists, per tier, how many HyperNodes are available and why the others are not. `1 podGroupAntiAffinity` counts HyperNodes that a required term rules out. With `antiaffinity.usable-region.enable`, `1 excluded by podGroupAntiAffinity` counts HyperNodes of which the PodGroup may use no Node, and `1 partly excluded by podGroupAntiAffinity` counts available HyperNodes of which it may use only the Nodes outside the occupied domains. Both count the HyperNodes that nothing else rules out: a HyperNode that the `networkTopology` of the PodGroup excludes is listed under `networkTopology` only, and a partly excluded HyperNode whose usable Nodes lack the requested resources is listed under `minResource` as well.
- For cross-namespace rules, check the Namespace labels used by `namespaceSelector`.
