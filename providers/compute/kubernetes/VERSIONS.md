# Versions: providers/compute/kubernetes

Upstream assumptions for the Compute provider (spec 031 T017). It uses
only stable Kubernetes APIs, so it has no pinned version; checked against
K3s v1.36.4+k3s1 in T001 and against a fake API server in its tests.

| Item | Value | Used for |
|---|---|---|
| Nodes | `core/v1` `/api/v1/nodes`: `spec.unschedulable` (merge patch), `status.conditions[Ready]`, `status.addresses`, `status.nodeInfo.kubeletVersion` | `Nodes`, `SetSchedulable`, `DeleteNode` |
| Role labels | `node-role.kubernetes.io/control-plane` (or the older `master`), `node-role.kubernetes.io/etcd` (K3s sets it on a member of its embedded etcd) | `ClusterNode.ControlPlane`, `DatastoreMember` |
| Eviction | `policy/v1` `Eviction`, `POST /api/v1/namespaces/{ns}/pods/{pod}/eviction`; 201 on success, 429 while a PodDisruptionBudget allows no disruption, 404 for a pod already gone | `Evict` (3 tries, 5 s apart, per pass) |
| Pods left on a drain | owned by a `DaemonSet`; static (annotation `kubernetes.io/config.mirror`); `Succeeded`/`Failed` | `Evict` |
| Local volumes | a bound PersistentVolume whose `spec.nodeAffinity.required` pins every term to the machine by `kubernetes.io/hostname` `In` (local-path's shape) | `LocalVolumes`, `Evict` |
| Workload placement | `apps/v1` Deployments (pods by their ReplicaSet, `<deployment>-<pod-template-hash>`) and StatefulSets; Running pods' `spec.nodeName` | `PlatformWorkloads` |
| Managed objects | Namespaces, Deployments, StatefulSets, DaemonSets, Services, PVCs (platform namespaces or a managed label), PVs (their claim's) | `ManagedObjects` |
