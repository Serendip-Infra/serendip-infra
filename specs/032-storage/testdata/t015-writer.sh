#!/bin/sh
# The node's name isn't given to apps, so the ledger gets the pod's.
export NODE=$(hostname)
(mkdir -p /tmp/www && cd /tmp/www && exec python -m http.server 8080 >/dev/null 2>&1) &
trap 'exit 0' TERM
python -u /app/writer.py &
wait $!
