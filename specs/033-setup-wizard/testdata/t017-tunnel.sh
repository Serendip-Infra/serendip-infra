#!/usr/bin/env bash
# Spec 033 T017: an IAP tunnel to a test VM's SSH, and optionally one SSH
# connection holding forwards; each is reopened when it drops.
#
#   bash t017-tunnel.sh VM LOCALPORT [SSH FORWARD OPTIONS...]
#
# VM is u, d, n2, n3, r or f (the VM t033-VM); the SSH host alias is the same
# (D:/t033/t017/ssh_config). Example, the console and the vault:
#   bash t017-tunnel.sh u 2241 -L 18088:127.0.0.1:8088 -L 30180:127.0.0.1:30180 \
#     -L 16443:127.0.0.1:6443 -R 127.0.0.1:3900:192.168.56.1:3900
. /d/t032/env.sh
vm=$1 port=$2
shift 2
trap 'kill $(jobs -p) 2>/dev/null' EXIT
( while :; do "$GCLOUD" compute start-iap-tunnel "t033-$vm" 22 --local-host-port "localhost:$port" \
    --zone "$ZONE" --project serendip-test-517008 --verbosity error; sleep 5; done ) &
if [ $# -gt 0 ]; then
  sleep 10
  ( while :; do ssh -F D:/t033/t017/ssh_config -N -o ExitOnForwardFailure=yes "$@" "$vm"; sleep 5; done ) &
fi
wait
