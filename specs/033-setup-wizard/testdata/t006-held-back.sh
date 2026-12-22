#!/usr/bin/env bash
# Spec 033 T006, criterion 1: serendipd on an empty store and a new kind
# cluster installs nothing for 5 minutes, and says it's not set up.
#   bash t006-held-back.sh WORKDIR   (WORKDIR has serendipd.exe; kind cluster serendip-t033 is made and deleted)
set -euo pipefail
W=$1; C=serendip-t033; KC=$W/kubeconfig; PORT=8094
cd "$W"; rm -f new.db* new.log
say() { echo "$(date +%T) $*" | tee -a held-back.txt; }
kind create cluster --name $C --image kindest/node:v1.34.0 --kubeconfig "$KC" --wait 180s >/dev/null 2>&1
before=$(kubectl --kubeconfig "$KC" get ns -o name | sort)
K=$(python -I -c "import secrets;print(secrets.token_hex(16))")
SERENDIP_DB_PATH=new.db SERENDIP_ADDR=127.0.0.1:$PORT SERENDIP_KUBECONFIG="$KC" SERENDIP_API_KEYS="$K:t006" ./serendipd.exe > new.log 2>&1 &
sleep 8
PID=$(netstat -ano | grep "127.0.0.1:$PORT .*LISTEN" | awk '{print $5}' | head -1)
say "serendipd pid $PID on an empty store; its log:"; grep -E "NOT SET UP|setup" new.log | sed 's/^/    /' | tee -a held-back.txt
say "waiting 5 minutes"; sleep 300
after=$(kubectl --kubeconfig "$KC" get ns -o name | sort)
say "namespaces made in 5 minutes: $(comm -13 <(echo "$before") <(echo "$after") | tr '\n' ' ')(none if empty)"
say "helm releases: $(helm --kubeconfig "$KC" list -A -q | tr '\n' ' ')(none if empty)"
say "readiness: $(curl -s -H "Authorization: Bearer $K" http://127.0.0.1:$PORT/v1/readiness | python -I -c "import json,sys; d=json.load(sys.stdin); print(', '.join('%s=%s'%(k,v['reason']) for k,v in sorted(d.items()) if k in ('storage','secrets','gateway','application-platform','identity')))")"
say "GET /v1/projects: $(curl -s -o /dev/null -w '%{http_code}' -H "Authorization: Bearer $K" http://127.0.0.1:$PORT/v1/projects)"
say "its problem type: $(curl -s -H "Authorization: Bearer $K" http://127.0.0.1:$PORT/v1/projects | python -I -c "import json,sys; print(json.load(sys.stdin)['type'])")"
say "setup row: $(python -I -c "import sqlite3; print(sqlite3.connect('new.db').execute('select setup from setup').fetchone()[0])")"
taskkill //F //PID "$PID" >/dev/null
kind delete cluster --name $C --kubeconfig "$KC" >/dev/null 2>&1
say "serendipd stopped, the cluster deleted"
