#!/usr/bin/env bash
# Spec 034 T020: one IAP tunnel to each VM's SSH (t034-p on 2261, t034-n2 on
# 2262, t034-n3 on 2263, t034-n4 on 2264), each reopened when it drops. SSH
# then goes through D:/t034/t020/ssh_config (hosts p, n2, n3, n4).
#
#   bash t020-tunnel.sh [VM...]     (default: p n2 n3)
. /d/t032/env.sh
trap 'kill $(jobs -p) 2>/dev/null' EXIT
[ $# -gt 0 ] || set -- p n2 n3
for vm in "$@"; do
	case $vm in p) port=2261 ;; n2) port=2262 ;; n3) port=2263 ;; n4) port=2264 ;; *) echo "unknown VM $vm" >&2; exit 2 ;; esac
	( while :; do "$GCLOUD" compute start-iap-tunnel "t034-$vm" 22 --local-host-port "localhost:$port" \
		--zone "$ZONE" --project serendip-test-517008 --verbosity error; sleep 5; done ) &
done
wait
