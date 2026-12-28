#!/bin/bash
# Spec 035 T038: the steps on the L480 that need root. Run as
#
#   sudo bash ~/t038/root.sh upgrade
#   sudo bash ~/t038/root.sh window
#   sudo bash ~/t038/root.sh both       (upgrade to the build in ~/t038/dist, then window)
#   sudo bash ~/t038/root.sh wipe
#
# Each part runs by itself (a systemd unit), so the terminal can be closed. Log: ~/t038/root.log.
#
# upgrade: docs/architecture/operations.md, "Moving an install to another release", step by step. It checks
#   the preview's files in ~/t038/dist against SHA256SUMS and serves them on 127.0.0.1:18099 (this machine
#   only), stops serendipd, copies /var/lib/serendip and moves the old programs beside it
#   (/var/lib/serendip.before-TAG, /usr/local/lib/serendip.before-TAG), and runs the new install.sh. K3s and
#   the apps go on running. Nothing is deleted.
# window: stops serendipd; tries a change to the platform's objects (it must be refused) and asks the apps;
#   then operations.md, "Break-glass" (b): deletes the two protection bindings, tries the change again, and
#   starts serendipd, which puts them back. Then it REBOOTS the machine, 20 s after saying so in the log,
#   only if serendipd is back. If a step fails, serendipd is started and there's no reboot.
# wipe: REMOVES Serendip and K3s with every app and volume on it (install.sh --uninstall --yes), REBOOTS, and
#   after the reboot installs the build in ~/t038/dist again, up to the setup wizard. The store, its keys and
#   /etc/serendip are moved to /var/lib/serendip.removed-TIME, not deleted. It first checks that the build's
#   files and the recovery kit are there. The login `serendip` and its home, SSH and Tailscale aren't touched.
#   If the part after the reboot fails: sudo bash ~/t038/root.sh install_again. It is a systemd unit that switches itself off before it does anything.
set -euo pipefail
H=/home/serendip; T=$H/t038; LOG=$T/root.log
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
part=${1:-}
case "$part" in upgrade | window | both | wipe | install_again) ;; *) echo "usage: sudo bash ~/t038/root.sh upgrade|window|both|wipe"; exit 1 ;; esac
if [ "${2:-}" != unit ]; then
  install -o root -g root -m 0700 "$T/root.sh" /root/t038-root.sh
  touch "$LOG"; chown serendip:serendip "$LOG"
  systemd-run --unit="t038-$part" --collect --property=StandardOutput=append:"$LOG" --property=StandardError=append:"$LOG" \
    /bin/bash /root/t038-root.sh "$part" unit
  echo "started; it runs by itself (log: ~/t038/root.log). You can close this terminal."; exit 0
fi
say() { echo "$(date -u +%FT%TZ) $*"; }
live() { runuser -u serendip -- env HOME=$H python3 $T/specs/035-hardening-and-console-gaps/testdata/t038-live.py $T/work "$@"; }
answers() { for _ in $(seq 1 90); do curl -sf -o /dev/null http://127.0.0.1:8088/healthz && return 0; sleep 2; done; return 1; }

upgrade() {
  trap 'c=$?; kill ${srv:-} 2>/dev/null || true; say "upgrade ended with $c"' EXIT
  say "==== upgrade"
  cd $T/dist
  grep -E ' (install\.sh|[a-z-]+-linux-amd64)$' SHA256SUMS | sha256sum -c -
  TAG=$(sed -n "s/^TAG='\(.*\)'$/\1/p" install.sh); [ -n "$TAG" ]
  [ ! -e /var/lib/serendip.before-$TAG ] || { say "/var/lib/serendip.before-$TAG is there already: stopping"; exit 1; }
  runuser -u serendip -- python3 -m http.server 18099 --bind 127.0.0.1 --directory $T/dist >/dev/null 2>&1 &
  srv=$!
  for _ in $(seq 1 30); do curl -sf -o /dev/null http://127.0.0.1:18099/SHA256SUMS && break; sleep 1; done
  say "2. stop, and keep what's there"
  systemctl stop serendipd
  cp -a /var/lib/serendip /var/lib/serendip.before-$TAG
  mkdir -p /usr/local/lib/serendip.before-$TAG
  mv /usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent \
    /usr/local/lib/serendip/bin/helm /usr/local/lib/serendip.before-$TAG/
  say "3. the new release's install.sh"
  sed -i "s/^tag=.*/tag=$TAG/" /var/lib/serendip/.install
  sh $T/dist/install.sh </dev/null
  say "4. after"
  answers
  systemctl is-active k3s serendipd
  curl -s http://127.0.0.1:8088/v1/setup; echo
  journalctl -u serendipd --since -5min -o cat | grep -i "in the cluster as" || true
}

window() {
  ok=0
  trap 'c=$?; if [ $ok = 0 ]; then systemctl start serendipd || true; say "NOT rebooting: see above"; fi; say "window ended with $c"' EXIT
  say "==== window"
  live urls
  say '$ sudo systemctl stop serendipd'
  systemctl stop serendipd
  live stopped
  say '$ sudo k3s kubectl delete validatingadmissionpolicybinding serendip-platform-objects serendip-platform-containers'
  k3s kubectl delete validatingadmissionpolicybinding serendip-platform-objects serendip-platform-containers
  live opened
  say '$ sudo systemctl start serendipd'
  systemctl start serendipd
  answers
  live back
  say '$ sudo k3s kubectl get validatingadmissionpolicybinding serendip-platform-objects serendip-platform-containers'
  k3s kubectl get validatingadmissionpolicybinding serendip-platform-objects serendip-platform-containers
  ok=1
  say "all passed: rebooting in 20 s"
  sync; sleep 20
  systemctl reboot
}

wipe() {
  ok=0
  trap 'c=$?; [ $ok = 1 ] || say "NOT rebooting: see above"; say "wipe ended with $c"' EXIT
  say "==== wipe"
  (cd $T/dist; grep -E ' (install\.sh|[a-z-]+-linux-amd64)$' SHA256SUMS | sha256sum -c -)
  [ -s $T/work/kit.txt ] || { say "no recovery kit in ~/t038/work: stopping"; exit 1; }
  sh $T/dist/install.sh --uninstall --yes </dev/null
  for f in /usr/local/bin/k3s /etc/rancher/k3s /var/lib/serendip /etc/serendip /etc/systemd/system/serendipd.service; do
    [ ! -e "$f" ] || { say "still there: $f"; exit 1; }
  done
  cat > /etc/systemd/system/t038-install.service <<U
[Unit]
Description=Spec 035 T038: install Serendip again after the wipe (once)
Wants=network-online.target
After=network-online.target
[Service]
Type=exec
ExecStart=/bin/bash /root/t038-root.sh install_again unit
StandardOutput=append:$LOG
StandardError=append:$LOG
[Install]
WantedBy=multi-user.target
U
  systemctl daemon-reload; systemctl enable t038-install.service
  ok=1
  say "removed: rebooting in 5 s"
  sync; sleep 5
  systemctl reboot
}

install_again() {
  trap 'c=$?; kill ${srv:-} 2>/dev/null || true; say "install ended with $c"' EXIT
  systemctl disable t038-install.service 2>/dev/null || true; rm -f /etc/systemd/system/t038-install.service
  say "==== install"
  # serendip-agent bootstrap wants a machine that has finished starting.
  systemctl is-system-running --wait >/dev/null || true
  runuser -u serendip -- python3 -m http.server 18099 --bind 127.0.0.1 --directory $T/dist >/dev/null 2>&1 &
  srv=$!
  for _ in $(seq 1 30); do curl -sf -o /dev/null http://127.0.0.1:18099/SHA256SUMS && break; sleep 1; done
  (cd $T/dist; grep -E ' (install\.sh|[a-z-]+-linux-amd64)$' SHA256SUMS | sha256sum -c -)
  sh $T/dist/install.sh </dev/null 2>&1 | sed -u 's/The setup code: .*/The setup code: (left out of this log)/'
  install -o serendip -g serendip -m 0600 /etc/rancher/k3s/k3s.yaml $H/.kube/config
  curl -s http://127.0.0.1:8088/v1/setup; echo
}

both() { (upgrade); window; }

"$part"
