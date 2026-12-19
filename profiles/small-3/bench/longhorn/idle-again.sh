#!/bin/bash
# The idle samples again once Longhorn is uninstalled (spec 032 T002), to
# tell its cost from the cluster's own drift. Runs on the primary. Touch
# nothing else on these machines while it runs.
# Usage: idle-again.sh OUTDIR OTHER_NODE...
set -euo pipefail
out=$1; shift; K="sudo k3s kubectl"
t=$SECONDS
until [ -z "$($K get pods -A --no-headers | grep -v Completed | awk '{split($3,a,"/"); if (a[1]!=a[2]) print}')" ]; do
  [ $((SECONDS - t)) -lt 300 ] || { echo "TIMEOUT: every pod ready"; $K get pods -A | grep -vE 'Running|Completed'; exit 1; }; sleep 3
done
[ -z "$($K get pods -A --no-headers | grep longhorn || true)" ] || { echo "Longhorn still runs"; exit 1; }
$K get pods -A -o wide --no-headers | awk '{print $1, $2, $(NF-2)}' >"$out/pods-again.txt"
loop='for i in 1 2 3 4 5 6 7 8 9 10; do sh /tmp/sample.sh 60; done'; pids=()
cp sample.sh /tmp/sample.sh; bash -c "$loop" >"$out/again-primary.jsonl" & pids+=($!)
for n in "$@"; do { scp -q sample.sh "$n:/tmp/sample.sh" && ssh "$n" "$loop" </dev/null; } >"$out/again-$n.jsonl" & pids+=($!); done
for p in "${pids[@]}"; do wait "$p"; done
echo "IDLE-AGAIN-DONE $(wc -l <"$out/again-primary.jsonl")"
