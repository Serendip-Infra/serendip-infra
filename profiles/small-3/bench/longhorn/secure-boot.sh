#!/bin/bash
# Longhorn on one machine with Secure Boot on (spec 032 T002). Runs on that
# machine as root, beside values.yaml, serendip-agent-linux-amd64 and helm.
set -euo pipefail
export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; K="k3s kubectl" L="-n longhorn-system"
until_ok() {
  local t=$SECONDS; until eval "$3" >/dev/null 2>&1; do
    [ $((SECONDS - t)) -lt "$1" ] || { echo "TIMEOUT: $2"; $K get pods -A | grep -vE 'Running|Completed'; exit 1; }
    sleep 3
  done; echo "$(date -u +%T) $2 (after $((SECONDS - t)) s)"
}
mokutil --sb-state | grep -q enabled || { echo "Secure Boot is off"; exit 1; }
mokutil --sb-state; echo "keys waiting to be enrolled at the boot screen: $(mokutil --list-new 2>/dev/null | grep -c 'SHA1 Fingerprint' || true)"
cat /sys/kernel/security/lockdown
for m in iscsi_tcp dm_crypt nfs; do modprobe $m && echo "$m loads, signed by: $(modinfo -F signer $m)"; done
./serendip-agent-linux-amd64 bootstrap --cni cilium --confirm | tail -2
until_ok 400 "the node is ready" "$K get nodes --no-headers | grep -qw Ready"
./helm repo add longhorn https://charts.longhorn.io >/dev/null
./helm install longhorn longhorn/longhorn --version 1.13.1 $L --create-namespace -f values.yaml --set persistence.defaultClassReplicaCount=1 >/dev/null
until_ok 600 "Longhorn's CSI driver" "$K get csinodes -o yaml | grep -q driver.longhorn.io"
$K apply -f - <<'Y'
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: sb}
spec: {accessModes: [ReadWriteOnce], storageClassName: longhorn, resources: {requests: {storage: 1Gi}}}
---
apiVersion: v1
kind: Pod
metadata: {name: sb}
spec:
  containers:
    - {name: c, image: "python:3.13-alpine", command: [sh, -c, "echo kept > /data/f && sync && sleep infinity"], volumeMounts: [{name: d, mountPath: /data}]}
  volumes: [{name: d, persistentVolumeClaim: {claimName: sb}}]
Y
until_ok 300 "a Longhorn volume mounted and written" "$K exec sb -- cat /data/f | grep -q kept"
$K $L get volumes.longhorn.io; dmesg | grep -iE 'lockdown|signature|taint' | tail -5 || true
echo SECURE-BOOT-DONE
