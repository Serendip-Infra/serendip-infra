#!/bin/bash
# Spec 033 T019: upgrade the L480 from spec-038 (9451b0e) to spec-033 (39296bb), measuring the idle cost first.
# Run as: sudo bash ~/t033/root.sh
# It carries on by itself (a systemd unit), so the terminal can be closed. Log: ~/t033/root.log.
#  1. records every workload, pod, claim and Helm release (chart, values, manifest), to compare afterwards
#  2. stops serendipd, backs up its store and binary, and runs five idle measurements (about 78 min):
#     spec 038, spec 033 built the same way (unstripped), twice each interleaved, then the release binary once
#  3. installs the release's serendipd (preview-20261223-39296bb) and starts it (serendipd is started again
#     whatever fails), then records the same snapshot 5 minutes later
# The agent isn't touched. Nothing reboots.
set -euo pipefail
H=/home/serendip; T=$H/t033; BAK=$H/old-serendip-2026-12-24-t033
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
if [ "${1:-}" != unit ]; then
  install -o root -g root -m 0700 "$T/root.sh" /root/t033-root.sh
  systemd-run --unit=t033 --collect --property=StandardOutput=append:$T/root.log --property=StandardError=append:$T/root.log /bin/bash /root/t033-root.sh unit
  echo "started; it runs by itself. You can close this terminal."; exit 0
fi
say() { echo "$(date -u +%FT%TZ) $*"; }
trap 'c=$?; systemctl start serendipd; say "ended with $c; serendipd is $(systemctl is-active serendipd)"; chown serendip:serendip $T/root.log' EXIT
cd $T/new
sha256sum -c - <<'SUMS'
44121e16cd00049f48732034d9114fda0a170d00db2d9d7f0a104b64cdfce6e6  serendipd.spec038
62f9eb53790b7b3d7a826f5bb027e57d4982a181ed02bf6311924c3d1a58d89f  serendipd.spec033
c4c52495fb7dc14cabcdf5775c76cbe1db38eb246ef594e1a8b202e99f19a80c  serendipd.release
SUMS
as() { runuser -u serendip -- env HOME=$H PATH=$H/bin:/usr/local/bin:/usr/bin:/bin "$@"; }
say "1. what must not change"
as $T/snap.sh before
say "2. stopping serendipd, backup to $BAK"
systemctl stop serendipd
mkdir -p $BAK
cp -a $H/.serendip/serendipd.db* $H/.serendip/bin/serendipd $BAK/
chown -R serendip:serendip $BAK
for r in spec038-1 spec033-1 spec038-2 spec033-2 release-1; do say "idle run $r"; as $T/idle.sh $T/new/serendipd.${r%-*} $r; done
say "3. the new serendipd"
install -o serendip -g serendip -m 0755 serendipd.release $H/.serendip/bin/serendipd
systemctl start serendipd
sleep 300
say "serendipd is $(systemctl is-active serendipd)"
as $T/snap.sh after
touch $T/upgraded; chown serendip:serendip $T/upgraded $T/root.log
