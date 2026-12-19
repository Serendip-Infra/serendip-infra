#!/bin/bash
# While a 10 GB volume rebuilds (spec 032 T002): once a second, every
# member's /readyz (answer and time), etcd's leader and its leader-change
# count, and the rebuild's progress. Runs on the primary.
# Usage: rebuild-watch.sh OUTFILE VOLUME IP...   Stops when VOLUME is
# healthy again after being degraded, or after 3600 s.
out=$1 vol=$2; shift 2
K="sudo k3s kubectl" seen=0 end=$(($(date +%s) + 3600))
while [ "$(date +%s)" -lt "$end" ]; do
  l=$(date +%s)
  for ip in "$@"; do l="$l $ip=$(curl -sk -m 5 -o /dev/null -w '%{http_code}/%{time_total}' "https://$ip:6443/readyz")"; done
  l="$l $(curl -s -m 2 http://127.0.0.1:2381/metrics | awk '/^etcd_server_is_leader /{a=$2}/^etcd_server_leader_changes_seen_total /{b=$2}/^etcd_server_has_leader /{c=$2}/^etcd_server_slow_apply_total /{d=$2}END{print "isLeader="a" leaderChanges="b" hasLeader="c" slowApply="d}')"
  r=$($K -n longhorn-system get volumes.longhorn.io "$vol" -o jsonpath='{.status.robustness}' 2>/dev/null)
  l="$l $r $($K -n longhorn-system get engines.longhorn.io -l longhornvolume="$vol" -o jsonpath='{range .items[*].status.rebuildStatus.*}{.progress}% {.state} {end}' 2>/dev/null)"
  echo "$l" >>"$out"
  [ "$r" = degraded ] && seen=1
  [ "$r" = healthy ] && [ $seen = 1 ] && exit 0
  sleep 1
done
exit 1
