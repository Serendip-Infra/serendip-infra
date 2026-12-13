#!/bin/bash
# auditcost.sh LABEL N ROUNDS: in F's pod, N reads of A on one connection, ROUNDS times. Per round:
# the client's time per read, OpenBao's container CPU (cgroup usage_usec) per read, and OpenBao's
# log lines and bytes per read in the window. Appends to auditcost-LABEL.txt. Never a value.
cd ~/t036; export KUBECONFIG=~/.kube/config; . ./ids.txt; NS=serendip-system; O=auditcost-$1.txt
cpu() { kubectl -n $NS exec openbao-0 -- sh -c 'sed -n "s/^usage_usec //p" /sys/fs/cgroup/cpu.stat'; }
echo "# $1: $2 reads x $3 rounds, from F's pod, at $(date -u +%FT%TZ)" | tee -a $O
r=0; while [ $r -lt $3 ]; do
  T0=$(date -u +%FT%TZ); sleep 1; C0=$(cpu)
  OUT=$(bash run.sh $DF readloop:$2 | grep readloop)
  C1=$(cpu); sleep 2
  LOG=$(kubectl -n $NS logs openbao-0 --since-time=$T0)
  L=$(printf '%s\n' "$LOG" | grep -c '^{"time"'); B=$(printf '%s\n' "$LOG" | grep '^{"time"' | wc -c)
  echo "round $r: $OUT | openbao cpu $(( (C1-C0)/1000 )) ms in all, $(( (C1-C0)/$2 )) us a read | audit lines $L, $B bytes ($(( B/$2 )) bytes a read)" | tee -a $O
  r=$((r+1)); sleep 3
done
