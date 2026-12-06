#!/usr/bin/env bash
# query.sh: spec-030 serendipd on the simulated-year store copy, with no
# cluster (SERENDIP_KUBECONFIG unset), on its own port; 1 warm-up and 21
# timed calls each to a Project's 30-day costs and an Application's
# 90-day delivery insights (criterion 33).
set -u
cd ~/t030; source ~/t029/env.sh
# A key actor never seen before, so serendipd makes it Owner at / on start
# (verifier was assigned once already, and the service dropped it).
TOKEN=$(head -c 24 /dev/urandom | base64 | tr -dc A-Za-z0-9)
export SERENDIP_API_KEYS="$TOKEN:t030-query"
unset SERENDIP_KUBECONFIG
export SERENDIP_DB_PATH=$HOME/t030/query.db SERENDIP_ADDR=127.0.0.1:8099
nohup ./serendipd.spec030 > serendipd-query.log 2>&1 &
P=$!
until curl -sf http://127.0.0.1:8099/healthz >/dev/null; do sleep 1; done
sleep 20
PROJ=$(python3 -c "import json;t=open(\"query-year.json\").read();print(json.loads(t[t.index(\"{\"):])[\"projects\"][0])")
APP=$(python3 -c "import json;t=open(\"query-year.json\").read();print(json.loads(t[t.index(\"{\"):])[\"applications\"][0])")
TO=$(date -u +%F); FROM30=$(date -u -d "29 days ago" +%F); FROM90=$(date -u -d "89 days ago" +%F)
call() { curl -s -o "$2" -w "%{http_code} %{time_total}\n" -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:8099$1"; }
for name in costs insights; do
  case $name in
    costs) url="/v1/costs?scope=Project/$PROJ&from=$FROM30&to=$TO";;
    insights) url="/v1/insights/delivery?application=$APP&from=$FROM90&to=$TO";;
  esac
  echo "$url" > q-$name.txt
  call "$url" q-$name.json >> q-$name.txt
  for i in $(seq 1 21); do call "$url" /dev/null >> q-$name.txt; sleep 0.5; done
done
kill $P; wait $P 2>/dev/null
echo done >> q-insights.txt
