#!/usr/bin/env bash
# idle.sh BIN LABEL [keep]: start serendipd BIN by hand, wait 10 min after start,
# sample its RSS (KiB) every 15 s for 5 min into rss-LABEL.txt; stop it unless keep.
cd ~/.serendip; source ~/t029/env.sh
nohup "$1" > ~/t029/serendipd-$2.log 2>&1 &
P=$!; echo "$P" > ~/t029/serendipd.pid; echo "$(date -u +%FT%TZ) started $2 pid $P" >> ~/t029/idle.log
sleep 600
echo noop >/dev/null
for i in $(seq 1 20); do echo "$(date -u +%T) $(awk "/VmRSS/{print \$2}" /proc/$P/status)" >> ~/t029/rss-$2.txt; sleep 15; done
grep -E "^(Rss|Anonymous|Pss_File)" /proc/$P/smaps_rollup > ~/t029/smaps-$2.txt
echo "$(date -u +%FT%TZ) sampled $2" >> ~/t029/idle.log
[ "$3" = keep ] || { kill $P; wait $P 2>/dev/null; sleep 3; }

#!/usr/bin/env bash
P=$(cat ~/t029/serendipd.pid)
while kill -0 $P 2>/dev/null; do echo "$(date -u +%T) $(awk "/VmRSS/{print \$2}" /proc/$P/status) $(awk "{print \$14+\$15}" /proc/$P/stat)" >> ~/t029/rss-run.txt; sleep 2; done
