#!/bin/bash
# pkgsample.sh LABEL SECONDS EVERY: the secretfiles package's pods (metrics-server, per container,
# summed), the node's working set, `free` used, and the containerd shims' RSS, to pkg-LABEL.txt.
cd ~/t036; export KUBECONFIG=~/.kube/config; O=pkg-$1.txt
echo "# $1 from $(date -u +%FT%TZ), every $3 s for $2 s" > $O
END=$(( $(date +%s) + $2 ))
while [ $(date +%s) -lt $END ]; do
  P=$(kubectl top pod -n serendip-secretfiles --containers --no-headers 2>/dev/null | awk '{c+=$3; m+=$4} END {printf "cpu=%dm mem=%dMi containers=%d", c, m, NR}')
  N=$(kubectl top node --no-headers | awk '{print "node_cpu=" $2 " node_ws=" $4}')
  S=$(ps -o rss= -C containerd-shim-runc-v2 | awk '{s+=$1; n++} END {printf "shims=%d shim_rss=%dMi", n, s/1024}')
  echo "$(date -u +%T) $P | $N | free_used=$(free -m | awk '/Mem:/{print $3}')Mi | $S | pods=$(kubectl get pods -A --no-headers | wc -l)" >> $O
  sleep $3
done
echo "# done" >> $O
