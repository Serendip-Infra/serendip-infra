#!/usr/bin/env bash
# Spec 033 T007, criterion 2: on Linux the setup code's file is 0600, and
# every try at a setup call is audited. A Linux serendipd runs inside a new
# kind node against that node's own cluster, so it's a new install.
#   bash t007-setup-code.sh WORKDIR   (WORKDIR has serendipd-linux and helm-linux)
set -euo pipefail
export MSYS_NO_PATHCONV=1
W=$1; C=serendip-t033; N=$C-control-plane; U=http://127.0.0.1:8093
cd "$W"; rm -f code.txt store.db
say() { echo "$(date +%T) $*" | tee -a code.txt; }
kind create cluster --name $C --image kindest/node:v1.34.0 --wait 180s >/dev/null 2>&1
docker cp serendipd-linux $N:/usr/local/bin/serendipd >/dev/null
docker cp helm-linux $N:/usr/local/bin/helm >/dev/null
docker exec -d $N sh -c 'mkdir -p /var/lib/sd && cd /var/lib/sd && SERENDIP_DB_PATH=/var/lib/sd/s.db SERENDIP_ADDR=127.0.0.1:8093 SERENDIP_KUBECONFIG=/etc/kubernetes/admin.conf serendipd > log 2>&1'
sleep 10
say "log: $(docker exec $N grep -E 'SETUP:|NOT SET UP' /var/lib/sd/log | sed 's/^.*serendipd: //' | tr '\n' '|')"
say "the code's file: $(docker exec $N stat -c '%a %U %n' /var/lib/sd/s.db.setup-code)"
CODE=$(docker exec $N cat /var/lib/sd/s.db.setup-code)
q() { docker exec $N curl -s -o /dev/null -w '%{http_code}' "$@"; }
say "GET /v1/setup, no sign-in: $(docker exec $N curl -s $U/v1/setup)"
say "no code: $(q $U/v1/setup/session)"
say "a wrong code: $(q -H 'Authorization: Setup AAAA-AAAA-AAAA-AAAA' $U/v1/setup/session)"
say "the right code: $(q -H "Authorization: Setup $CODE" $U/v1/setup/session)"
say "the right code on GET /v1/projects: $(q -H "Authorization: Setup $CODE" $U/v1/projects)"
for i in 1 2 3 4; do q -H "Authorization: Setup BBBB-BBBB-BBBB-BBB$i" $U/v1/setup/session >/dev/null; done
say "the right code after 5 wrong ones in a minute: $(q -H "Authorization: Setup $CODE" $U/v1/setup/session)"
docker exec $N pkill -x serendipd || true
for i in $(seq 30); do docker exec $N pgrep -x serendipd >/dev/null || break; sleep 1; done
rm -f store.db store.db-wal store.db-shm
for f in "" -wal -shm; do docker cp $N:/var/lib/sd/s.db$f store.db$f >/dev/null 2>&1 || true; done
say "the audit log's setup rows:"
python -I -c "
import sqlite3; d=sqlite3.connect('store.db')
for r in d.execute(\"select actor, policy_decision from audit_log where kind='Setup' order by id\"): print('    %s  %s' % r)" | tee -a code.txt
say "the code in the audit log or log: $(docker exec $N grep -c "$CODE" /var/lib/sd/log || true) in the log, $(python -I -c "import sqlite3;print(sum(1 for r in sqlite3.connect('store.db').execute('select * from audit_log') if '$CODE' in str(r)))") in the audit log"
kind delete cluster --name $C >/dev/null 2>&1
say "the cluster deleted"
