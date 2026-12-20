#!/bin/bash
# Spec 032 T018: upgrade the L480 to spec-032 (e2db813), measuring first.
# Run as: sudo bash ~/t018/root.sh
# It carries on by itself (a systemd unit), so the terminal can be closed. Log: ~/t018/root.log.
#  1. imports the test app's image into K3s
#  2. records every workload's generation, to compare afterwards
#  3. stops serendipd, backs up its store and binary, and runs four idle measurements (about 62 min)
#  4. installs the new serendipd and starts it, then the new agent (serendipd is started again whatever fails)
#  5. for up to 8 hours, reboots the machine once ~/t018/reboot-please exists, then is done
set -euo pipefail
H=/home/serendip; T=$H/t018; BAK=$H/old-serendip-2026-12-20-t018
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
if [ "${1:-}" != unit ]; then
  install -o root -g root -m 0700 "$T/root.sh" /root/t018-root.sh
  systemd-run --unit=t018 --collect --property=StandardOutput=append:$T/root.log --property=StandardError=append:$T/root.log /bin/bash /root/t018-root.sh unit
  echo "started; it runs by itself. You can close this terminal."; exit 0
fi
say() { echo "$(date -u +%FT%TZ) $*"; }
trap 'c=$?; systemctl start serendipd; say "ended with $c; serendipd is $(systemctl is-active serendipd)"; chown serendip:serendip $T/root.log' EXIT
cd $T/new
sha256sum -c - <<'SUMS'
50fc7493a3c015cc237d0769fdd3b18160fa8b734d5ab6fa96f657ffc9e6a5ea  serendip-agent
a6cc89b9981088cfd6201cd7eaa210e6f5782948c92a08065397f8eb9d48c895  serendipd.main
fae85e107f7c84c7ee82c67eb69bc3d622793ec89224af61c09a31937108c6ec  serendipd.spec032
30f3d31574cf41e96381667489a32b32c665aaf362263862d0e9c47b8664a89b  writer.tar
SUMS
as() { runuser -u serendip -- env HOME=$H PATH=$H/bin:/usr/local/bin:/usr/bin:/bin "$@"; }
say "1. image"; k3s ctr images import writer.tar
say "2. what must not change"
mkdir -p $BAK; cp -a /usr/local/bin/serendip-agent $BAK/
as $T/snap.sh before
say "3. stopping serendipd, backup to $BAK"
systemctl stop serendipd
cp -a $H/.serendip/serendipd.db* $H/.serendip/bin/serendipd $BAK/
chown -R serendip:serendip $BAK
for r in main-1 spec032-1 main-2 spec032-2; do say "idle run $r"; as $T/idle.sh $T/new/serendipd.${r%-*} $r; done
say "4. the new serendipd"
install -o serendip -g serendip -m 0755 serendipd.spec032 $H/.serendip/bin/serendipd
systemctl start serendipd
sleep 15
install -o root -g root -m 0755 serendip-agent /usr/local/bin/serendip-agent
install -o serendip -g serendip -m 0755 serendip-agent $H/.serendip/agent-bin/serendip-agent-linux-amd64
systemctl restart serendip-agent
sleep 5
say "serendipd is $(systemctl is-active serendipd), agent $(systemctl is-active serendip-agent)"; touch $T/upgraded; chown serendip:serendip $T/upgraded $T/root.log
say "5. waiting for reboot-please"
for i in $(seq 2880); do
  if [ -e $T/reboot-please ]; then rm -f $T/reboot-please; say "rebooting"; systemctl reboot; exit 0; fi
  sleep 10
done
say "no reboot was asked for"
