#!/bin/bash
# What Longhorn costs when idle, per node (spec 032 T002). Runs on the
# primary, from a folder holding this directory's files. Ten one-minute
# samples on every node at once, before the install and again with two
# attached idle volumes. Touch nothing else while it runs.
# Usage: idle-cost.sh OUTDIR OTHER_NODE...
set -euo pipefail
out=$1; shift
K="sudo k3s kubectl" L="-n longhorn-system"
export KUBECONFIG=$HOME/t002/kubeconfig
mkdir -p "$out"
sudo cat /etc/rancher/k3s/k3s.yaml >"$KUBECONFIG"; chmod 600 "$KUBECONFIG"
# until_ok SECONDS WHAT COMMAND: polls a condition, fails loudly at the limit.
until_ok() {
  local t=$SECONDS; until eval "$3" >/dev/null 2>&1; do
    [ $((SECONDS - t)) -lt "$1" ] || { echo "TIMEOUT: $2"; $K get pods -A | grep -vE 'Running|Completed'; exit 1; }
    sleep 3
  done; echo "$(date -u +%T) $2 (after $((SECONDS - t)) s)"
}
sample() {
  local pids=() n
  loop='for i in 1 2 3 4 5 6 7 8 9 10; do sh /tmp/sample.sh 60; done'
  cp sample.sh /tmp/sample.sh; bash -c "$loop" >"$out/$1-primary.jsonl" & pids+=($!)
  for n in "$@"; do
    [ "$n" = "$1" ] && continue
    { scp -q sample.sh "$n:/tmp/sample.sh" && ssh "$n" "$loop" </dev/null; } >"$out/$1-$n.jsonl" & pids+=($!)
  done
  for p in "${pids[@]}"; do wait "$p" || { echo "a sampler failed"; exit 1; }; done
  echo "$(date -u +%T) sampled $1"
}
all_ready="test -z \"\$($K get pods -A --no-headers | grep -v Completed | awk '{split(\$3,a,\"/\"); if (a[1]!=a[2]) print}')\""

until_ok 300 "every pod ready" "$all_ready"
sample before "$@"
helm repo add longhorn https://charts.longhorn.io >/dev/null
helm install longhorn longhorn/longhorn --version 1.13.1 -n longhorn-system --create-namespace -f values.yaml >/dev/null
until_ok 600 "Longhorn's CSI driver on every node" "test \$($K get csinodes -o jsonpath='{range .items[*]}{.spec.drivers[*].name}{\"\\n\"}{end}' | grep -c driver.longhorn.io) = $(($# + 1))"
until_ok 300 "every pod ready" "$all_ready"
$K create namespace t002 --dry-run=client -o yaml | $K apply -f - >/dev/null
$K apply -f idle.yaml
until_ok 300 "two volumes attached and healthy" "test \$($K $L get volumes.longhorn.io --no-headers -o custom-columns=s:.status.state,r:.status.robustness | grep -c 'attached *healthy') = 2"
until_ok 120 "every pod ready" "$all_ready"
$K $L get settings.longhorn.io -o custom-columns=n:.metadata.name,v:.value >"$out/settings.txt"
$K $L get pods -o wide >"$out/pods.txt"
sample after "$@"
$K $L top pods --containers >"$out/top-longhorn.txt"
$K top nodes >"$out/top-nodes.txt"
$K $L get volumes.longhorn.io >"$out/volumes.txt"
echo IDLE-DONE
