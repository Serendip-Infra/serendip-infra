#!/bin/sh
# Spec 035 T037: runs the CLI commands the docs name for spec 035, on a
# throwaway serendipd without a cluster. Those that need a cluster, or root,
# were run by t026-live.py, t028-live.py, t029-live.py and t032-live.py.
#   sh t037-docs.sh BIN_DIR WORK_DIR   (BIN_DIR has serendip and serendipd)
bin=$1 work=$2
rm -rf "$work/t037" && mkdir -p "$work/t037" && cd "$work/t037" || exit 1
key=t037-throwaway-key-0123456789abcdef
SERENDIP_DB_PATH=t.db SERENDIP_ADDR=127.0.0.1:18437 SERENDIP_API_KEYS=$key:tester "$bin/serendipd" > d.log 2>&1 &
pid=$!
trap 'kill $pid' EXIT
export SERENDIP_SERVER=http://127.0.0.1:18437 SERENDIP_TOKEN=$key
i=0; until curl -s -o /dev/null "$SERENDIP_SERVER/v1/session"; do i=$((i+1)); [ $i -lt 60 ] || { cat d.log; exit 1; }; sleep 1; done
run() { echo "\$ serendip $*"; "$bin/serendip" "$@" > out 2>&1 < /dev/null; code=$?; head -c 700 out; echo; echo "-> $code"; }
idof() { grep -oE '[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}' out | head -1; }
run projects create --resource '{"metadata":{"name":"t037"},"spec":{}}'
project=$(idof)
run projects overview "$project"
run projects image-ports "$project" --image nginx:1.29-alpine
run activity list --scope "Project/$project"
run activity list --scope "Project/$project" --includeSerendip
entry=$(idof)
run activity get "$entry"
run activity list --actorType agent --result refused --from 2026-12-01
run access actions
run access roles update --help
run protection show
run protection changes
run protection set --mode enforce
run protection set --mode report
run node revoke-credential --help
run deployments terminals 01a2ba71-27dc-7e31-963e-601e96de2ad0
run deployments terminal 01a2ba71-27dc-7e31-963e-601e96de2ad0
run networking show
