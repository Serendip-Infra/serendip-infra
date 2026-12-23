#!/usr/bin/env bash
# Spec 033 T017, criterion 4: n2 and n3 joined by hand to d's K3s as agents,
# with d's own k3s binary (no download) and the Cilium setting
# serendip-agent writes on every machine (bug #527). The token goes through
# a 0600 file, never a command line or this log.
set -euo pipefail
S="ssh -F D:/t033/t017/ssh_config"
C="scp -q -F D:/t033/t017/ssh_config"
w=$(mktemp -d D:/t033/t017/join.XXXX)
trap 'rm -rf "$w"' EXIT
$S d 'sudo cat /usr/local/bin/k3s' > "$w/k3s"
$S d 'sudo cat /etc/sysctl.d/60-serendip-cilium.conf' > "$w/60-serendip-cilium.conf"
server=$($S d "hostname -I | awk '{print \$1}'")
echo "server https://$server:6443, k3s $(sha256sum "$w/k3s" | cut -c1-16)"
for n in n2 n3; do
  $C "$w/k3s" "$w/60-serendip-cilium.conf" "ubuntu@$n:"
  $S d 'sudo cat /var/lib/rancher/k3s/server/node-token' | $S $n 'sudo install -d -m 0700 /etc/rancher; umask 077; sudo tee /etc/rancher/t017-token >/dev/null'
  $S $n "set -e; sudo install -m 0755 k3s /usr/local/bin/k3s; sudo install -m 0644 60-serendip-cilium.conf /etc/sysctl.d/; sudo sysctl -q --system
    ip=\$(hostname -I | awk '{print \$1}')
    systemctl is-active -q t017-k3s-agent || sudo systemd-run --unit t017-k3s-agent /usr/local/bin/k3s agent --server https://$server:6443 --token-file /etc/rancher/t017-token --node-ip \$ip
    echo \"$n: k3s agent started, node IP \$ip\""
done
t=$SECONDS
until [ "$($S d 'sudo k3s kubectl get nodes --no-headers' | grep -c ' Ready ')" = 3 ]; do
  [ $((SECONDS - t)) -lt 600 ] || { echo TIMEOUT; $S d 'sudo k3s kubectl get nodes -o wide'; exit 1; }
  sleep 5
done
echo "three nodes Ready $((SECONDS - t)) s after the second agent started"
$S d 'sudo k3s kubectl get nodes -o wide'
