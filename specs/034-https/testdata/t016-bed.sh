#!/usr/bin/env bash
# Spec 034 T016: runs a serendipd build on the serendip-t034 bed, with the
# bed's environment (as t011-live.py's bed_env), in the foreground.
#
#     t016-bed.sh BINARY            the bed's store, console on 127.0.0.1:8098
#     t016-bed.sh BINARY wizard     a fresh store in D:\t034\t016\wizard, on
#                                   127.0.0.1:8099, against the empty kind
#                                   cluster serendip-t016w: the setup wizard,
#                                   which installs nothing until confirmed
#                                   (the walk never confirms)
#
# Never the bed's cluster for the wizard: a fresh store against a cluster
# that holds the sign-in administrator is recorded as set up before spec
# 033 and starts installing (it happened once, for 8 s, in T016).
#
# Run it as a background task; its log is the state directory's serendipd.log.
set -eu
bin=$1
mode=${2:-bed}
export SERENDIP_GATEWAY_NODE_PORT=30080 SERENDIP_REENSURE_INTERVAL=24h SERENDIP_GATEWAY_SERVICE=NodePort
export SERENDIP_CONSOLE_BACKEND_ADDR=192.168.65.254 SERENDIP_ACME_CA_FILE='D:\t034\t007\pebble-ca.pem'
if [ "$mode" = wizard ]; then
	# Nothing of the bed's: its own store, OpenBao file and listeners.
	dir=/d/t034/t016/wizard
	mkdir -p "$dir"
	export SERENDIP_KUBECONFIG='D:\t034\t016\wizard\kubeconfig'
	grep -q 'kind-serendip-t016w' /d/t034/t016/wizard/kubeconfig || { echo "the wizard's kubeconfig isn't serendip-t016w's" >&2; exit 1; }
	export SERENDIP_DB_PATH='D:\t034\t016\wizard\serendip.db' SERENDIP_ADDR=127.0.0.1:8099 SERENDIP_TLS_ADDR=127.0.0.1:8444
	export SERENDIP_OPENBAO_CREDENTIALS_PATH='D:\t034\t016\wizard\openbao.json'
else
	dir=/d/t034/state
	export SERENDIP_KUBECONFIG='D:\t034\state\kubeconfig'
	export SERENDIP_DB_PATH='D:\t034\state\serendip.db' SERENDIP_ADDR=127.0.0.1:8098 SERENDIP_TLS_ADDR=127.0.0.1:8443
	export SERENDIP_OPENBAO_CREDENTIALS_PATH='D:\t034\state\openbao.json'
fi
cd "$dir"
exec "$bin" >>"$dir/serendipd.log" 2>&1
