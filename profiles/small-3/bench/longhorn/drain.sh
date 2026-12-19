#!/bin/bash
# Drain and remove through Serendip with replicated volumes (spec 032
# T002). Runs on the primary, after node-loss.sh, with three healthy nodes.
#   1. a drain of the node with a volume's last copy: must stop and say why;
#   2. a drain and a remove of the writer's node: must complete.
# Usage: drain.sh OUTDIR      (~/t002/s is the serendip CLI, signed in)
set -euo pipefail
out=$1; mkdir -p "$out"
K="sudo k3s kubectl" L="-n longhorn-system" S=$HOME/t002/s
until_ok() {
  local t=$SECONDS; until eval "$3" >/dev/null 2>&1; do
    [ $((SECONDS - t)) -lt "$1" ] || { echo "TIMEOUT: $2"; return 1; }
    sleep 3
  done; echo "$(date -u +%T) $2 (after $((SECONDS - t)) s)"
}
id() { $S node list | awk -v n="$1" '$2==n{print $1}'; }
conds() { $S node get "$1" --json | python3 -c '
import json, sys
s = json.load(sys.stdin)["status"]
print("phase", s.get("phase"))
for c in s.get("conditions", []): print(c["type"], c["status"], c.get("reason"), "|", c.get("message", ""))'; }
# ended NODE_ID CONDITION SINCE: that condition was settled after SINCE, so
# an earlier drain's result is never taken for this one's.
ended() { $S node get "$1" --json | python3 -c '
import json, sys
want, since = sys.argv[1:]
for c in json.load(sys.stdin)["status"].get("conditions", []):
    if c["type"] == want and c.get("reason") != "InProgress":
        t = c["lastTransitionTime"]
        assert t.endswith("Z"), t
        sys.exit(t[:19] < since)
sys.exit(1)' "$2" "$3"; }
now() { date -u +%FT%T; }
# drain NODE: ask for it, see it start, and wait for it to end either way
# (Serendip stops one after 10 minutes, naming what stayed).
drain() {
  local i since; i=$(id "$1"); since=$(now)
  $S node drain "$i" | tail -3
  until_ok 60 "the drain started" "conds $i | grep -q 'phase Draining' || ended $i Drained $since"
  until_ok 780 "the drain ended" "ended $i Drained $since"
}
pod_node() { $K -n t002 get pod -l app="$1" -o jsonpath='{.items[0].spec.nodeName}'; }
robust() { $K $L get volumes.longhorn.io -o custom-columns=n:.metadata.name,s:.status.state,r:.status.robustness,on:.status.currentNodeID --no-headers; }
all_healthy="test -z \"\$($K $L get volumes.longhorn.io --no-headers -o custom-columns=r:.status.robustness | grep -v healthy)\""
until_ok 900 "every volume healthy" "$all_healthy"

echo "== 1. a last copy"
vol=$($K -n t002 get pvc idle-b -o jsonpath='{.spec.volumeName}')
node=$($S node list | awk '$3=="Draining"{print $2}')
if [ -n "$node" ]; then
  echo "taking up the drain of $node already running"
  until_ok 900 "the drain ended" "ended $(id "$node") Drained 1970"
else
$K $L patch volumes.longhorn.io "$vol" --type merge -p '{"spec":{"numberOfReplicas":1}}'
# Keep one healthy copy, on a node other than the primary (which can't be
# drained). A stopped copy from an earlier power-off isn't one.
keep=$($K $L get replicas.longhorn.io -l longhornvolume="$vol" -o jsonpath='{range .items[*]}{.metadata.name} {.spec.nodeID} {.status.currentState} failed={.spec.failedAt}{"\n"}{end}' |
  awk -v p="$(hostname)" '$2!=p && $3=="running" && $4=="failed=" {print $1, $2; exit}')
[ -n "$keep" ] || { echo "no healthy copy off the primary"; exit 1; }
for r in $($K $L get replicas.longhorn.io -l longhornvolume="$vol" -o name); do
  [ "$r" = "replica.longhorn.io/${keep%% *}" ] || $K $L delete "$r"
done
node=${keep##* }
echo "the only copy of $vol is on $node"
drain "$node"
fi
conds "$(id "$node")" | tee "$out/drain-last-copy.txt"; $K $L get pdb | tee -a "$out/drain-last-copy.txt"
$S node uncordon "$(id "$node")" | tail -1
$K $L patch volumes.longhorn.io "$vol" --type merge -p '{"spec":{"numberOfReplicas":2}}'
until_ok 900 "every volume healthy again" "$all_healthy && test \$($K $L get replicas.longhorn.io -l longhornvolume=$vol --no-headers | grep -c running) = 2"

echo "== 2. drain and remove the writer's node"
node=$(pod_node writer); echo "the writer is on $node"; robust
drain "$node"
conds "$(id "$node")" | tee "$out/drain.txt"; $K $L get pdb | tee -a "$out/drain.txt"; robust | tee -a "$out/drain.txt"
nid=$(id "$node"); since=$(now)
$S node remove "$nid" | tail -3
until_ok 2100 "the removal ended" "ended $nid Removed $since" || true
conds "$nid" | tee "$out/remove.txt"; $K get nodes | tee -a "$out/remove.txt"
until_ok 900 "every volume healthy on two nodes" "$all_healthy" || true
robust | tee -a "$out/remove.txt"
grep '"event": "start"' ledger.jsonl | tail -2 | tee -a "$out/remove.txt"
echo DRAIN-DONE
