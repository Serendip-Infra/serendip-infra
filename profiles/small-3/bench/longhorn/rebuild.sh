#!/bin/bash
# Rebuilds one copy of a full 10 GiB volume while the writer keeps
# writing (spec 032 T002). Runs on the primary after idle-cost.sh.
# Usage: rebuild.sh OUTDIR IP...
set -euo pipefail
out=$1; shift
K="sudo k3s kubectl" L="-n longhorn-system"
mkdir -p "$out"
until_ok() {
  local t=$SECONDS; until eval "$3" >/dev/null 2>&1; do
    [ $((SECONDS - t)) -lt "$1" ] || { echo "TIMEOUT: $2"; exit 1; }
    sleep 3
  done; echo "$(date -u +%T) $2 (after $((SECONDS - t)) s)"
}
systemctl is-active -q t002-ledger || sudo systemd-run --unit t002-ledger --uid "$(id -u)" --working-directory "$PWD" -p Restart=no python3 "$PWD/ledger.py" "$PWD/ledger.jsonl"
$K -n t002 create configmap writer --from-file=writer.py --dry-run=client -o yaml | $K apply -f -
sed "s/LEDGER_IP/$1/; s/PRIMARY_NODE/$(hostname)/" writer.yaml | $K apply -f -
until_ok 300 "the writer saves records" "grep -q saved ledger.jsonl"
$K -n t002 exec deploy/idle-a -- sh -c 'dd if=/dev/urandom of=/data/fill bs=1M count=9200 2>/dev/null; sync; df -m /data | tail -1; sha256sum /data/fill' | tee "$out/fill-before.txt"
vol=$($K -n t002 get pvc idle-a -o jsonpath='{.spec.volumeName}')
until_ok 600 "both volumes healthy" "test \$($K $L get volumes.longhorn.io $vol -o jsonpath='{.status.robustness}') = healthy"
host=$($K -n t002 get pod -l app=idle-a -o jsonpath='{.items[0].spec.nodeName}')
# The copy that isn't beside the app, when there is one.
rep=$($K $L get replicas.longhorn.io -l longhornvolume="$vol" -o jsonpath='{range .items[*]}{.metadata.name} {.spec.nodeID}{"\n"}{end}' | sort | awk -v h="$host" '$2!=h{print $1; exit}')
echo "app on $host; deleting $rep"
bash rebuild-watch.sh "$out/rebuild.txt" "$vol" "$@" & w=$!
sleep 15 # 15 quiet samples first, for comparison
$K $L delete replicas.longhorn.io "$rep" --wait=false
wait $w || { echo "TIMEOUT: the rebuild"; exit 1; }
$K -n t002 exec deploy/idle-a -- sha256sum /data/fill | tee "$out/fill-after.txt"
sudo journalctl -u k3s --since "-30min" -o cat | grep -cE 'took too long|lost leader|elected leader' | sed 's/^/k3s slow or leader lines, last 30 min: /'
echo REBUILD-DONE
