#!/usr/bin/env bash
# idle.sh BIN LABEL: spec 029's idle method (T025). Copy the stopped
# service's store for this run alone, start BIN on it, wait 10 min, then
# RSS (KiB) every 15 s for 5 min into rss-LABEL.txt, CPU ticks (1/100 s)
# over those 5 min into cpu-LABEL.txt, smaps into smaps-LABEL.txt; stop.
set -u
cd ~/t030; source ~/t029/env.sh
python3 - "$2" <<'PY'
import sqlite3, sys, os
s = sqlite3.connect("file:" + os.path.expanduser("~/.serendip/serendipd.db") + "?mode=ro", uri=True)
d = sqlite3.connect(os.path.expanduser("~/t030/idle-" + sys.argv[1] + ".db")); s.backup(d); d.close()
PY
export SERENDIP_DB_PATH=$HOME/t030/idle-$2.db
nohup "$1" > ~/t030/serendipd-$2.log 2>&1 &
P=$!; echo "$(date -u +%FT%TZ) started $2 pid $P" >> ~/t030/idle.log
sleep 600
c0=$(awk "{print \$14+\$15}" /proc/$P/stat)
for i in $(seq 1 20); do echo "$(date -u +%T) $(awk "/VmRSS/{print \$2}" /proc/$P/status)" >> ~/t030/rss-$2.txt; sleep 15; done
c1=$(awk "{print \$14+\$15}" /proc/$P/stat)
echo "$c0 $c1 $((c1-c0))" > ~/t030/cpu-$2.txt
grep -E "^(Rss|Anonymous|Pss_File)" /proc/$P/smaps_rollup > ~/t030/smaps-$2.txt
echo "$(date -u +%FT%TZ) sampled $2" >> ~/t030/idle.log
kill $P; wait $P 2>/dev/null; sleep 5
