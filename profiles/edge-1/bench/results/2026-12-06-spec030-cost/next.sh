#!/usr/bin/env bash
# After the year runs: time the queries, then (service stopped) the idle runs.
cd ~/t030
while pgrep -x bench-cost >/dev/null; do sleep 30; done
echo "$(date -u +%FT%TZ) year runs done" >> idle.log
./query.sh
echo "$(date -u +%FT%TZ) queries done" >> idle.log
until ! systemctl is-active --quiet serendipd; do sleep 30; done
echo "$(date -u +%FT%TZ) service stopped, idle runs start" >> idle.log
./chain.sh
