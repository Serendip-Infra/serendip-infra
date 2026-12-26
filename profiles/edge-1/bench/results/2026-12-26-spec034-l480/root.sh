#!/bin/bash
# Spec 034 T019, part A: upgrade the L480 from the preview release (39296bb) to spec-034 (4c0c91d), measuring
# the idle cost first, and let its agent move to the TLS channel (criterion 10).
# Run as: sudo bash ~/t034/root.sh
# It carries on by itself (a systemd unit), so the terminal can be closed. Log: ~/t034/root.log.
#  1. records every workload, pod, claim and Helm release, to compare afterwards (snap-before.txt), and the
#     agent's node.json (it holds no secret)
#  2. stops serendipd, backs up its store and binary (~/old-serendip-2026-12-26-t034) and the agent's binary
#     and state (/root/t034-agent-backup, root only: it holds the agent's credential), then runs four idle
#     measurements (about 61 min): the release and spec 034 (HTTPS off), twice each, interleaved
#  3. installs spec 034's serendipd and agent (and the copy serendipd hands to joining machines), starts
#     serendipd (it's started again whatever fails), restarts the agent, which moves to TLS by itself,
#     then records the same snapshot 5 minutes later, the agent's node.json and its log since the restart
# Nothing reboots. K3s isn't touched.
set -euo pipefail
H=/home/serendip; T=$H/t034; BAK=$H/old-serendip-2026-12-26-t034; ABAK=/root/t034-agent-backup
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
if [ "${1:-}" != unit ]; then
  install -o root -g root -m 0700 "$T/root.sh" /root/t034-root.sh
  systemd-run --unit=t034 --collect --property=StandardOutput=append:$T/root.log --property=StandardError=append:$T/root.log /bin/bash /root/t034-root.sh unit
  echo "started; it runs by itself. You can close this terminal."; exit 0
fi
say() { echo "$(date -u +%FT%TZ) $*"; }
trap 'c=$?; systemctl start serendipd; say "ended with $c; serendipd is $(systemctl is-active serendipd), the agent $(systemctl is-active serendip-agent)"; chown serendip:serendip $T/root.log' EXIT
cd $T/bin
sha256sum -c - <<'SUMS'
c4c52495fb7dc14cabcdf5775c76cbe1db38eb246ef594e1a8b202e99f19a80c  serendipd.release
c5f6e1f1ec1ce403529b4d5177e4fda015be917550b3eee49c746d6c1d8e95f7  serendipd.spec034
c7e008d8b083582283cdf40a081084258a71a80372413ad7efb731bfc6981a2b  serendip-agent.spec034
SUMS
as() { runuser -u serendip -- env HOME=$H PATH=$H/bin:/usr/local/bin:/usr/bin:/bin "$@"; }
say "1. what must not change"
as $T/snap.sh before
cat /var/lib/serendip-agent/node.json > $T/agent-node-before.json; chown serendip:serendip $T/agent-node-before.json
say "2. stopping serendipd, backups to $BAK and $ABAK"
systemctl stop serendipd
mkdir -p $BAK; cp -a $H/.serendip/serendipd.db* $H/.serendip/bin/serendipd $BAK/; chown -R serendip:serendip $BAK
mkdir -p -m 0700 $ABAK; cp -a /usr/local/bin/serendip-agent $ABAK/serendip-agent; rm -rf $ABAK/state; cp -a /var/lib/serendip-agent $ABAK/state
for r in release-1 spec034-1 release-2 spec034-2; do say "idle run $r"; as $T/idle.sh $T/bin/serendipd.${r%-*} off-$r; done
say "3. spec 034's serendipd and agent"
install -o serendip -g serendip -m 0755 serendipd.spec034 $H/.serendip/bin/serendipd
install -o serendip -g serendip -m 0755 serendip-agent.spec034 $H/.serendip/agent-bin/serendip-agent-linux-amd64
install -o root -g root -m 0755 serendip-agent.spec034 /usr/local/bin/serendip-agent
systemctl start serendipd
for i in $(seq 1 60); do curl -sf http://127.0.0.1:8088/healthz >/dev/null && break; sleep 2; done
say "serendipd answers: $(curl -s http://127.0.0.1:8088/healthz)"
since=$(date '+%F %T'); systemctl restart serendip-agent
say "the agent restarted: $(systemctl is-active serendip-agent)"
sleep 300
say "serendipd is $(systemctl is-active serendipd), the agent $(systemctl is-active serendip-agent)"
as $T/snap.sh after
cat /var/lib/serendip-agent/node.json > $T/agent-node-after.json
ls -la /var/lib/serendip-agent > $T/agent-dir-after.txt
journalctl -u serendip-agent --since "$since" --no-pager > $T/agent-after.log
chown serendip:serendip $T/agent-node-after.json $T/agent-dir-after.txt $T/agent-after.log
touch $T/upgraded; chown serendip:serendip $T/upgraded
