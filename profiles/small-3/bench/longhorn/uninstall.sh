#!/bin/bash
# Uninstall Longhorn (spec 032 T002). Runs on the primary, last.
#   1. asked while volumes are in use: must be refused, with nothing lost;
#   2. after the apps and their claims are gone: what stays, per host.
# Usage: uninstall.sh OUTDIR OTHER_NODE...
set -euo pipefail
out=$1; shift; mkdir -p "$out"; others=("$@")
K="sudo k3s kubectl" L="-n longhorn-system"
helm() { sudo KUBECONFIG=/etc/rancher/k3s/k3s.yaml helm "$@"; }
until_ok() {
  local t=$SECONDS; until eval "$3" >/dev/null 2>&1; do
    [ $((SECONDS - t)) -lt "$1" ] || { echo "TIMEOUT: $2"; return 1; }
    sleep 2
  done; echo "$(date -u +%T) $2 (after $((SECONDS - t)) s)"
}
saved() { grep -c '"event": "saved"' ledger.jsonl || true; }
starts() { grep -c '"event": "start"' ledger.jsonl || true; }
traces() { # what Longhorn may leave on a host
  for f in /var/lib/longhorn /dev/longhorn /var/lib/kubelet/plugins/driver.longhorn.io /var/lib/kubelet/plugins/kubernetes.io/csi/driver.longhorn.io \
    /var/lib/kubelet/plugins_registry/driver.longhorn.io-reg.sock /var/lib/rancher/longhorn /etc/iscsi/nodes /etc/cni/net.d; do
    sudo test -e "$f" && sudo du -sh "$f" 2>/dev/null
  done
  sudo find /var/lib/longhorn -maxdepth 2 2>/dev/null | head -20
  sudo iscsiadm -m session 2>&1 | head -5 || true # 21 when there are none
  lsmod | grep -E '^(iscsi_tcp|dm_crypt|nfs)' || true
}
everywhere() {
  echo "== $(hostname -s)"; traces
  for n in "${others[@]}"; do echo "== $n"; ssh "$n" "$(declare -f traces); traces" </dev/null; done
}
objects() {
  $K get crd -o name | grep -c longhorn || true
  $K get ns longhorn-system --no-headers 2>&1 || true
  $K get sc,csidriver,priorityclass,validatingwebhookconfiguration,mutatingwebhookconfiguration,clusterrole,clusterrolebinding,volumeattachment,pv -o name | grep -i longhorn || true
  $K get nodes -o json | python3 -c '
import json, sys
for n in json.load(sys.stdin)["items"]:
    m = n["metadata"]
    left = [k for d in ("labels", "annotations") for k in m.get(d, {}) if "longhorn" in k] + [k for k, v in m.get("annotations", {}).items() if "driver.longhorn.io" in v]
    print(m["name"].split(".")[0], "labels and annotations:", sorted(set(left)))'
}

if $K get ns t002 >/dev/null 2>&1; then # gone when a stopped run is taken up
echo "== 1. asked while in use"
$K $L get settings.longhorn.io deleting-confirmation-flag -o jsonpath='{.value}{"\n"}'
a=$(saved)
if helm uninstall longhorn -n longhorn-system --timeout 5m 2>&1 | tee "$out/uninstall-in-use.txt"; then
  echo "NOT REFUSED"; exit 1
fi
$K $L get jobs,pods --no-headers | tee -a "$out/uninstall-in-use.txt"
$K $L logs job/longhorn-uninstall --tail=5 2>&1 | tee -a "$out/uninstall-in-use.txt" || true
helm status longhorn -n longhorn-system 2>&1 | grep STATUS | tee -a "$out/uninstall-in-use.txt"
until_ok 120 "the writer still saves" "test \$(saved) -gt $((a + 100))"
# Only a start reads everything back, so start it again and want "ok".
# Stopped fully first: deleting the pod instead starts the next one while
# the old one still writes, and the two spoil each other's file.
b=$(starts); $K -n t002 scale deploy/writer --replicas=0
until_ok 120 "the writer has stopped" "test -z \"\$($K -n t002 get pods -l app=writer -o name)\""
$K -n t002 scale deploy/writer --replicas=1
until_ok 300 "the writer read its data back" "test \$(starts) -gt $b"
verdict=$(grep '"event": "start"' ledger.jsonl | tail -1); echo "$verdict" | tee -a "$out/uninstall-in-use.txt"
case $verdict in *'"verdict": "ok"'*) ;; *) echo "LOSS after a refused uninstall"; exit 1;; esac
echo "volumes: $($K $L get volumes.longhorn.io --no-headers -o custom-columns=r:.status.robustness | sort | uniq -c | xargs)" | tee -a "$out/uninstall-in-use.txt"

echo "== 2. out of use, then uninstalled"
everywhere > "$out/hosts-before-uninstall.txt"
$K delete ns t002 --timeout=180s
fi
if $K $L get settings.longhorn.io deleting-confirmation-flag >/dev/null 2>&1; then
  until_ok 180 "no Longhorn volume is left" "test -z \"\$($K $L get volumes.longhorn.io -o name)\""
  # Longhorn keeps its record of a node that left the cluster, and its
  # uninstall then retries for ever: its own webhook refuses the delete
  # until scheduling is off (results/uninstall-stuck.txt).
  for n in $($K $L get nodes.longhorn.io -o jsonpath='{.items[*].metadata.name}'); do
    $K get node "$n" >/dev/null 2>&1 && continue
    $K $L patch nodes.longhorn.io "$n" --type merge -p '{"spec":{"allowScheduling":false}}'
    $K $L delete nodes.longhorn.io "$n" --timeout=60s
  done
  $K $L patch settings.longhorn.io deleting-confirmation-flag --type merge -p '{"value":"true"}'
fi
t=$SECONDS
helm uninstall longhorn -n longhorn-system --timeout 10m 2>&1 | tee "$out/uninstall.txt"
echo "uninstalled in $((SECONDS - t)) s" | tee -a "$out/uninstall.txt"
until_ok 180 "no Longhorn pod is left" "test -z \"\$($K $L get pods -o name)\"" || true
{ echo "--- cluster objects (CRDs, namespace, the rest)"; objects; echo "--- hosts"; everywhere; } | tee "$out/leftovers.txt"
echo UNINSTALL-DONE
