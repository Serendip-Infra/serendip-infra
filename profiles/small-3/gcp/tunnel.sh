#!/usr/bin/env bash
# Opens one IAP tunnel per test VM to localhost:2221, 2222, ... and
# prints how to reach them (spec 031 T002). The VMs have no external IP,
# and IAP runs over HTTPS, so this also works where outbound port 22 is
# blocked. Ctrl-C closes the tunnels.
#
# Use plain ssh through these tunnels. Don't use `gcloud compute ssh` on
# Windows: it offers to overwrite ~/.ssh/id_ed25519 to make a PuTTY key.
set -euo pipefail
cd "$(dirname "$0")"
# shellcheck source=common.sh
. ./common.sh
require_project

pids=()
trap 'kill "${pids[@]}" 2>/dev/null' EXIT INT TERM
port=2221
for vm in $(vm_names); do
  "$GCLOUD" compute start-iap-tunnel "$vm" 22 --local-host-port "localhost:$port" \
    --zone "$ZONE" --project "$PROJECT" --verbosity error &
  pids+=($!)
  echo "$vm: ssh -p $port -o HostKeyAlias=$vm -o UserKnownHostsFile=~/.ssh/known_hosts_small3 ubuntu@localhost"
  port=$((port + 1))
done
wait
