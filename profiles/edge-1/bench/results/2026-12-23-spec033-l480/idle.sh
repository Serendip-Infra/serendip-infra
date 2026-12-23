#!/bin/bash
# idle.sh BIN LABEL: spec 029's idle method, as spec 030 T025 and spec 032 T018 ran it. BIN runs alone on its
# own copy of the stopped service's store, with the agent channel on. 10 min idle, then RSS (KiB) every 15 s
# for 5 min (rss-LABEL.txt), CPU ticks (1/100 s) over them (cpu-LABEL.txt), smaps (smaps-LABEL.txt).
# Spec 038 T019 and spec 033 T019: also the copy's platform backup rows, to show nothing new was made (none-LABEL.txt).
set -u
cd ~/t033; source ~/t029/env.sh
export KUBECONFIG=~/.kube/config SERENDIP_AGENT_ADDR=192.168.1.22:8089 SERENDIP_AGENT_BINARIES=$HOME/.serendip/agent-bin
export SERENDIP_DB_PATH=$HOME/t033/idle-$2.db
python3 - "$2" <<'PY'
import os, sqlite3, sys
s = sqlite3.connect("file:" + os.path.expanduser("~/.serendip/serendipd.db") + "?mode=ro", uri=True)
d = sqlite3.connect(os.path.expanduser("~/t033/idle-" + sys.argv[1] + ".db")); s.backup(d); d.close()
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
echo "$(date -u +%FT%TZ) sampled $2, pods $(kubectl get pods -A --no-headers | wc -l), jobs $(kubectl get jobs -A --no-headers 2>/dev/null | wc -l)" >> idle.log
kill $P; wait $P 2>/dev/null
python3 - "$2" > none-$2.txt <<'PY'
import os, sqlite3, sys
d = sqlite3.connect(os.path.expanduser("~/t033/idle-" + sys.argv[1] + ".db"))
names = [r[0] for r in d.execute("select name from sqlite_master where type='table'")]
print("platform tables:", sorted(n for n in names if n in ("vault_marks", "platform_restore", "restored_releases")))
for k in ("PlatformBackupPolicy", "PlatformRecoveryPoint"):
    print(k, d.execute("select count(*) from resources where kind=?", (k,)).fetchone()[0])
if "setup" in names:
    for r in d.execute("select setup, version from setup"):
        print("setup row:", r[0], "version", r[1])
else:
    print("setup: no table (this build has no setup)")
PY
./snap.sh $2
