#!/usr/bin/env bash
# Starts or stops every small-3 test VM (spec 031 T002).
# Usage: toggle.sh start|stop [--dry-run]
# A stopped VM costs only its disk; teardown.sh removes that too.
set -euo pipefail
cd "$(dirname "$0")"
# shellcheck source=common.sh
. ./common.sh
action=${1:-}
[ "${2:-}" = "--dry-run" ] && DRY_RUN=1
case "$action" in
  start|stop) ;;
  *) die "usage: toggle.sh start|stop [--dry-run]" ;;
esac
require_project
# shellcheck disable=SC2046 # one word per VM name
g compute instances "$action" $(vm_names) --zone "$ZONE"
