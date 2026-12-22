#!/bin/bash
# Spec 038 T019: upgrade the L480 to spec-038 (9451b0e), measuring the idle cost first.
# Run as: sudo bash ~/t019/root.sh
# It carries on by itself (a systemd unit), so the terminal can be closed. Log: ~/t019/root.log.
#  1. records every workload's generation, to compare afterwards
#  2. stops serendipd, backs up its store and binary, and runs four idle measurements (about 62 min)
#  3. installs the new serendipd and starts it (serendipd is started again whatever fails)
# The agent is unchanged since spec 032, so it isn't touched. Nothing reboots.
set -euo pipefail
H=/home/serendip; T=$H/t019; BAK=$H/old-serendip-2026-12-22-t019
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
if [ "${1:-}" != unit ]; then
  install -o root -g root -m 0700 "$T/root.sh" /root/t019-root.sh
  systemd-run --unit=t019 --collect --property=StandardOutput=append:$T/root.log --property=StandardError=append:$T/root.log /bin/bash /root/t019-root.sh unit
  echo "started; it runs by itself. You can close this terminal."; exit 0
fi
say() { echo "$(date -u +%FT%TZ) $*"; }
trap 'c=$?; systemctl start serendipd; say "ended with $c; serendipd is $(systemctl is-active serendipd)"; chown serendip:serendip $T/root.log' EXIT
cd $T/new
sha256sum -c - <<'SUMS'
dabcdf26500574daa79d5bf81c5dc838da89978cf75ba24bd3feb177f1cfcd08  serendipd.main
44121e16cd00049f48732034d9114fda0a170d00db2d9d7f0a104b64cdfce6e6  serendipd.spec038
SUMS
as() { runuser -u serendip -- env HOME=$H PATH=$H/bin:/usr/local/bin:/usr/bin:/bin "$@"; }
say "1. what must not change"
as $T/snap.sh before
say "2. stopping serendipd, backup to $BAK"
systemctl stop serendipd
mkdir -p $BAK
cp -a $H/.serendip/serendipd.db* $H/.serendip/bin/serendipd $BAK/
chown -R serendip:serendip $BAK
for r in main-1 spec038-1 main-2 spec038-2; do say "idle run $r"; as $T/idle.sh $T/new/serendipd.${r%-*} $r; done
say "3. the new serendipd"
install -o serendip -g serendip -m 0755 serendipd.spec038 $H/.serendip/bin/serendipd
systemctl start serendipd
sleep 15
say "serendipd is $(systemctl is-active serendipd)"; touch $T/upgraded; chown serendip:serendip $T/upgraded $T/root.log
