#!/bin/bash
# swap.sh SHA256: install ~/t034/bin/serendipd.next as the service's serendipd (the one it replaces kept as
# serendipd.prev beside it) and restart serendipd. Run as: sudo bash ~/t034/swap.sh <sha256>
# Log: ~/t034/swap.log.
set -euo pipefail
H=/home/serendip; T=$H/t034
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
[ -n "${1:-}" ] || { echo "usage: sudo bash ~/t034/swap.sh <sha256 of serendipd.next>"; exit 1; }
exec >> $T/swap.log 2>&1
echo "$(date -u +%FT%TZ) swap to $1"
echo "$1  $T/bin/serendipd.next" | sha256sum -c -
cp -p $H/.serendip/bin/serendipd $T/bin/serendipd.prev
install -o serendip -g serendip -m 0755 $T/bin/serendipd.next $H/.serendip/bin/serendipd
systemctl restart serendipd
for i in $(seq 1 60); do curl -sf http://127.0.0.1:8088/healthz >/dev/null && break; sleep 2; done
echo "$(date -u +%FT%TZ) serendipd is $(systemctl is-active serendipd): $(curl -s http://127.0.0.1:8088/healthz)"
chown serendip:serendip $T/swap.log
