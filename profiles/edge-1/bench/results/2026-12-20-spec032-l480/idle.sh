#!/bin/bash
# idle.sh BIN LABEL: spec 029's idle method, as spec 030 T025 ran it. BIN runs alone on its own copy of
# the stopped service's store, with the agent channel on. 10 min idle, then RSS (KiB) every 15 s for
# 5 min (rss-LABEL.txt), CPU ticks (1/100 s) over them (cpu-LABEL.txt), smaps (smaps-LABEL.txt).
set -u
cd ~/t018; source ~/t029/env.sh
export KUBECONFIG=~/.kube/config SERENDIP_AGENT_ADDR=192.168.1.22:8089 SERENDIP_AGENT_BINARIES=$HOME/.serendip/agent-bin
export SERENDIP_DB_PATH=$HOME/t018/idle-$2.db
python3 - "$2" <<'PY'
import os, sqlite3, sys
s = sqlite3.connect("file:" + os.path.expanduser("~/.serendip/serendipd.db") + "?mode=ro", uri=True)
d = sqlite3.connect(os.path.expanduser("~/t018/idle-" + sys.argv[1] + ".db")); s.backup(d); d.close()
PY
nohup "$1" > serendipd-$2.log 2>&1 &
P=$!; echo "$(date -u +%FT%TZ) started $2 pid $P" >> idle.log
sleep 600
kill -0 $P || { echo "$2 died" >> idle.log; exit 1; }
c0=$(awk '{print $14+$15}' /proc/$P/stat)
for i in $(seq 1 20); do echo "$(date -u +%T) $(awk '/VmRSS/{print $2}' /proc/$P/status)" >> rss-$2.txt; sleep 15; done
c1=$(awk '{print $14+$15}' /proc/$P/stat)
echo "$c0 $c1 $((c1-c0))" > cpu-$2.txt
grep -E '^(Rss|Anonymous|Pss_File)' /proc/$P/smaps_rollup > smaps-$2.txt
echo "$(date -u +%FT%TZ) sampled $2, pods $(kubectl get pods -A --no-headers | wc -l)" >> idle.log
kill $P; wait $P 2>/dev/null
./snap.sh $2
