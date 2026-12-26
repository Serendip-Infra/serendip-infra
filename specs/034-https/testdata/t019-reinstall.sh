#!/bin/bash
# Spec 034 T019, criterion 1: reinstall the L480 from scratch, up to the setup wizard.
# Run as:  sudo bash ~/t034/reinstall.sh teardown   (it reboots by itself when it's done)
#          sudo bash ~/t034/reinstall.sh install    (after the reboot)
# Each part carries on by itself (a systemd unit), so the terminal can be closed. Log: ~/t034/reinstall.log.
#
# teardown: records what's there (namespaces, Helm releases, pods) in the log; stops and disables
#   serendipd and serendip-agent; moves ~/.serendip (the store, OpenBao's keys, the binaries) and both
#   units with serendipd's drop-ins to ~/old-serendip-2026-12-26-t034-reinstall, and the agent's state
#   (its credential) to /root/t034-agent-backup-reinstall (root only); removes the units and
#   /usr/local/bin/serendip-agent; runs K3s's own k3s-uninstall.sh (every workload and volume on it) and
#   removes what it leaves of Cilium (as install.sh --uninstall does); checks that none of the paths
#   install.sh refuses to run over is left; then reboots, which clears Cilium's links and BPF maps.
#   It reboots only if every step passed.
# install: checks the preview's files in ~/t034/dist against its SHA256SUMS, serves them on
#   127.0.0.1:18099 (only this machine reaches it, install.sh downloads the binaries from there), and
#   runs the checked install.sh with sh (what "curl -fsSL <release>/install.sh | sudo sh" runs):
#   K3s with Cilium, then serendipd as a service in /var/lib/serendip. It ends waiting for the setup
#   wizard. The setup code isn't written to the log: it's in /var/lib/serendip/serendip.db.setup-code.
# Tailscale, SSH, the user serendip and its home (other than ~/.serendip) aren't touched.
set -euo pipefail
H=/home/serendip; T=$H/t034; LOG=$T/reinstall.log
BAK=$H/old-serendip-2026-12-26-t034-reinstall; ABAK=/root/t034-agent-backup-reinstall
[ "$(id -u)" = 0 ] || { echo "run with sudo"; exit 1; }
part=${1:-}
case "$part" in teardown | install) ;; *) echo "usage: sudo bash ~/t034/reinstall.sh teardown|install"; exit 1 ;; esac
if [ "${2:-}" != unit ]; then
  install -o root -g root -m 0700 "$T/reinstall.sh" /root/t034-reinstall.sh
  touch $LOG; chown serendip:serendip $LOG
  systemd-run --unit=t034-$part --collect --property=StandardOutput=append:$LOG --property=StandardError=append:$LOG \
    /bin/bash /root/t034-reinstall.sh "$part" unit
  echo "started; it runs by itself (log: ~/t034/reinstall.log). You can close this terminal."; exit 0
fi
say() { echo "$(date -u +%FT%TZ) $*"; }

teardown() {
  trap 'c=$?; say "teardown ended with $c"; [ $c = 0 ] || say "NOT rebooting: see above"' EXIT
  say "==== teardown"
  say "1. what's there now"
  k3s kubectl get nodes -o wide || true
  k3s kubectl get ns || true
  k3s kubectl get pods -A --no-headers 2>/dev/null | awk '{print $1}' | sort | uniq -c || true
  [ -x $H/.serendip/bin/helm ] && HELM=$H/.serendip/bin/helm || HELM=$(command -v helm || true)
  [ -n "$HELM" ] && KUBECONFIG=/etc/rancher/k3s/k3s.yaml $HELM list -A 2>/dev/null || true
  say "2. stopping serendipd and serendip-agent"
  systemctl disable --now serendipd.service serendip-agent.service
  say "3. backups: $BAK (the store, OpenBao's keys, the units) and $ABAK (the agent's state)"
  [ -e "$BAK" ] && { say "$BAK is there already: stopping"; exit 1; }
  mkdir -p $BAK/units
  cp -a /etc/systemd/system/serendipd.service /etc/systemd/system/serendipd.service.d \
    /etc/systemd/system/serendip-agent.service $BAK/units/
  mv $H/.serendip $BAK/dot-serendip
  chown -R serendip:serendip $BAK
  mkdir -p -m 0700 $ABAK
  mv /var/lib/serendip-agent $ABAK/state
  cp -a /usr/local/bin/serendip-agent $ABAK/serendip-agent
  say "4. the units and the agent's binary"
  rm -rf /etc/systemd/system/serendipd.service /etc/systemd/system/serendipd.service.d \
    /etc/systemd/system/serendip-agent.service /usr/local/bin/serendip-agent
  systemctl daemon-reload
  say "5. K3s (k3s-uninstall.sh) and what it leaves of Cilium"
  /usr/local/bin/k3s-uninstall.sh </dev/null
  rm -f /etc/cni/net.d/05-cilium.conflist /opt/cni/bin/cilium-cni /opt/cni/bin/loopback
  say "6. nothing install.sh refuses to run over is left"
  left=''
  for f in /usr/local/bin/k3s /etc/rancher/k3s /var/lib/serendip /etc/serendip /etc/systemd/system/serendipd.service \
    /usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent; do
    [ -e "$f" ] && left="$left $f"
  done
  [ -z "$left" ] || { say "still there:$left"; exit 1; }
  ls -la /var/lib/rancher /etc/rancher 2>&1 || true
  say "done: rebooting in 5 s"
  sync; sleep 5
  systemctl reboot
}

install_part() {
  trap 'c=$?; kill ${srv:-} 2>/dev/null || true; say "install ended with $c"' EXIT
  say "==== install"
  say "1. the preview's files"
  cd $T/dist
  grep -E ' (install\.sh|[a-z-]+-linux-amd64)$' SHA256SUMS | sha256sum -c -
  say "2. serving them on 127.0.0.1:18099"
  runuser -u serendip -- python3 -m http.server 18099 --bind 127.0.0.1 --directory $T/dist &
  srv=$!
  for i in $(seq 1 30); do curl -sf -o /dev/null http://127.0.0.1:18099/SHA256SUMS && break; sleep 1; done
  say "3. sh install.sh (checked above)"
  sh $T/dist/install.sh </dev/null 2>&1 | sed -u 's/The setup code: .*/The setup code: (left out of this log)/'
  say "4. after"
  systemctl is-active k3s serendipd
  k3s kubectl get nodes -o wide
  curl -s http://127.0.0.1:8088/v1/setup; echo
}

case "$part" in teardown) teardown ;; install) install_part ;; esac
