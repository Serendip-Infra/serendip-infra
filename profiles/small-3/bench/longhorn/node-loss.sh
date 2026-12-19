#!/usr/bin/env bash
# Kills the writer's node without warning, N times (spec 032 T002).
# Runs on the desktop. SSH is ssh to the primary ("n1" in SSH_CONFIG),
# which reaches the others with its own key. A kill is sysrq "o": the
# machine powers off at once, with nothing flushed.
# Pass: the writer starts on another node within 600 s, with no one acting,
# and has every record it was told was saved.
# Stops at the first round that doesn't pass, with the node started again.
# Usage: node-loss.sh ROUNDS OUTFILE [FIRST_ROUND]
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
. "$here/../../gcp/common.sh"
rounds=$1 out=$2
: "${SSH_CONFIG:?}" "${LEDGER_FILE:=/home/ubuntu/t002/ledger.jsonl}"
n1() { ssh -F "$SSH_CONFIG" n1 "$@" </dev/null; }
starts() { n1 "grep -c '\"event\": \"start\"' $LEDGER_FILE || true"; }
# Until a command on the primary succeeds, or the limit in seconds passes.
until_ok() {
  local limit=$1 t=$SECONDS; shift
  until n1 "$@" >/dev/null 2>&1; do
    [ $((SECONDS - t)) -lt "$limit" ] || return 1
    sleep 5
  done
}
healthy="test \$(sudo k3s kubectl get nodes --no-headers | grep -cw Ready) = 3 && \
test -z \"\$(sudo k3s kubectl -n longhorn-system get volumes.longhorn.io -o jsonpath='{range .items[*]}{.status.state}={.status.robustness} {end}' | tr ' ' '\n' | grep -v '^$' | grep -v attached=healthy)\""

for i in $(seq "${3:-1}" "$rounds"); do
  until_ok 1800 "$healthy" || { echo "{\"round\":$i,\"error\":\"not healthy before the kill\"}" | tee -a "$out"; exit 1; }
  sleep 20 # some writes on a healthy volume
  node=$(n1 "sudo k3s kubectl -n t002 get pod -l app=writer -o jsonpath='{.items[0].spec.nodeName}'")
  before=$(starts)
  t0=$(n1 date +%s)
  n1 "ssh -o ConnectTimeout=5 ${node%%.*} 'sudo sh -c \"echo 1 > /proc/sys/kernel/sysrq; echo o > /proc/sysrq-trigger\"'" >/dev/null 2>&1 || true
  moved=true
  until_ok 900 "test \$(grep -c '\"event\": \"start\"' $LEDGER_FILE) -gt $before" || moved=false
  start=$(n1 "grep '\"event\": \"start\"' $LEDGER_FILE | tail -1")
  python3 -I - "$i" "$node" "$t0" "$moved" "$start" <<'P' | tee -a "$out"
import json, sys
i, node, t0, moved, start = sys.argv[1:]
s = json.loads(start)
r = {"round": int(i), "killed": node, "killed_at": int(t0), "moved": moved == "true"}
if r["moved"]:
    r.update(to=s["node"], seconds=round(s["t"] - int(t0)), acked=s["acked"],
             found=s["last"], bad=s["bad"], verdict=s["verdict"])
print(json.dumps(r))
P
  # Back on, so the next round starts with three nodes.
  until "$GCLOUD" compute instances describe "${node%%.*}" --zone "$ZONE" --project "$PROJECT" --format='value(status)' </dev/null | grep -q TERMINATED; do sleep 5; done
  "$GCLOUD" compute instances start "${node%%.*}" --zone "$ZONE" --project "$PROJECT" --quiet </dev/null >/dev/null 2>&1
  tail -1 "$out" | grep -q '"verdict": "ok"' || { echo "round $i did not pass: stopping"; exit 1; }
done
echo LOSS-DONE
