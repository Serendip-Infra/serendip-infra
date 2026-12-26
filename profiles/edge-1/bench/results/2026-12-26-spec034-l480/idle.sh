#!/bin/bash
# idle.sh BIN LABEL: spec 029's idle method, as spec 033 T019 ran it. BIN runs alone on its own copy of the
# stopped service's store, with the service's environment (the agent channel on). 10 min idle, then RSS
# (KiB) every 15 s for 5 min (rss-LABEL.txt), CPU ticks (1/100 s) over them (cpu-LABEL.txt), smaps
# (smaps-LABEL.txt), and the copy's HTTPS setting and agent channel (https-LABEL.txt).
set -u
cd ~/t034; source ~/t029/env.sh
eval "$(systemctl show serendipd -p Environment --value | tr ' ' '\n' | grep -E '^SERENDIP_AGENT_(ADDR|BINARIES)=' | sed 's/^/export /')"
export KUBECONFIG=~/.kube/config SERENDIP_DB_PATH=$HOME/t034/idle-$2.db
python3 - "$2" <<'PY'
import os, sqlite3, sys
s = sqlite3.connect("file:" + os.path.expanduser("~/.serendip/serendipd.db") + "?mode=ro", uri=True)
d = sqlite3.connect(os.path.expanduser("~/t034/idle-" + sys.argv[1] + ".db")); s.backup(d); d.close()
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
echo "$(date -u +%FT%TZ) sampled $2, pods $(kubectl get pods -A --no-headers | wc -l), listening $(ss -ltnpH 2>/dev/null | grep -c "pid=$P,")" >> idle.log
kill $P; wait $P 2>/dev/null
python3 - "$2" > https-$2.txt <<'PY'
import os, sqlite3, sys
d = sqlite3.connect(os.path.expanduser("~/t034/idle-" + sys.argv[1] + ".db"))
names = [r[0] for r in d.execute("select name from sqlite_master where type='table'")]
if "platform_https" in names:
    for r in d.execute("select domain_source, domain, certificate_source, generation, observed_generation from platform_https"):
        print("https:", r)
    print("agent_channel:", list(d.execute("select plain_closed_at from agent_channel")))
else:
    print("https: no table (this build has no HTTPS setting)")
PY
