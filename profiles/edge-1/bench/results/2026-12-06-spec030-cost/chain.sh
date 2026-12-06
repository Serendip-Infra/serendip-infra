#!/usr/bin/env bash
# The four idle runs, interleaved, after the service is stopped.
cd ~/t030
systemctl is-active --quiet serendipd && { echo "the service is still running: stop it first" >> idle.log; exit 1; }
for r in main-1 spec030-1 main-2 spec030-2; do ./idle.sh ./serendipd.${r%-*} $r; done
echo "$(date -u +%FT%TZ) done" >> idle.log
