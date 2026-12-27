#!/usr/bin/env bash
# Spec 035 T025: a throwaway kind cluster, serendip-t035, with an audit log of
# every write and every refused sign-in. It has ports of its own (30081), so it runs
# beside serendip-t018, and writes no kubeconfig but WORKDIR's.
#     t025-cluster.sh WORKDIR
set -euo pipefail
w=$(cygpath -m "$1" 2>/dev/null || echo "$1"); mkdir -p "$w/audit"
cat >"$w/audit/policy.yaml" <<'Y'
apiVersion: audit.k8s.io/v1
kind: Policy
omitStages: [RequestReceived]
rules:
- level: Metadata
  users: ["system:anonymous", "serendip:control-plane", "kubernetes-admin", ""]
- level: Metadata
  verbs: [create, update, patch, delete, deletecollection]
  resources: [{group: openchoreo.dev}]
- level: None
Y
cat >"$w/kind.yaml" <<Y
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
  extraPortMappings: [{containerPort: 30081, hostPort: 30081, listenAddress: 127.0.0.1}]
  extraMounts: [{hostPath: "$w/audit", containerPath: /etc/kubernetes/audit, readOnly: true}]
  kubeadmConfigPatches:
  - |
    kind: ClusterConfiguration
    apiServer:
      extraArgs:
        audit-policy-file: /etc/kubernetes/audit/policy.yaml
        audit-log-path: /var/log/kubernetes/audit.log
        audit-log-maxsize: "200"
      extraVolumes:
      - {name: policy, hostPath: /etc/kubernetes/audit, mountPath: /etc/kubernetes/audit, readOnly: true, pathType: DirectoryOrCreate}
      - {name: logs, hostPath: /var/log/kubernetes, mountPath: /var/log/kubernetes, readOnly: false, pathType: DirectoryOrCreate}
Y
kind create cluster --name serendip-t035 --image kindest/node:v1.34.0 --config "$w/kind.yaml" --kubeconfig "$w/admin.kubeconfig" --wait 90s
