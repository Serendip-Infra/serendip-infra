#!/usr/bin/env bash
# Deletes everything deploy.sh created, VMs and disks first, then lists
# what is left so nothing keeps billing (spec 031 T002).
# Usage: teardown.sh [--dry-run]
# Steps that find nothing to delete are reported and skipped, so it can be
# re-run after a partial deploy.
set -uo pipefail
cd "$(dirname "$0")"
# shellcheck source=common.sh
. ./common.sh
[ "${1:-}" = "--dry-run" ] && DRY_RUN=1
require_project

try() { g "$@" --quiet || echo "  (skipped: not there, or already gone)"; }

# shellcheck disable=SC2046 # one word per VM name
try compute instances delete $(vm_names) --zone "$ZONE" --delete-disks all
try compute resource-policies delete "$SCHEDULE" --region "$REGION"
try compute routers nats delete "$NAT" --router "$ROUTER" --region "$REGION"
try compute routers delete "$ROUTER" --region "$REGION"
try compute firewall-rules delete "${PREFIX}-internal" "${PREFIX}-iap-ssh"
try compute networks subnets delete "$SUBNET" --region "$REGION"
try compute networks delete "$NETWORK"

[ "$DRY_RUN" = 1 ] && exit 0
echo
echo "== left in $PROJECT (each list should be empty):"
for what in instances disks addresses snapshots; do
  echo "$what: $("$GCLOUD" compute "$what" list --project "$PROJECT" --format='value(name)' | tr '\n' ' ')"
done
echo "routers: $("$GCLOUD" compute routers list --project "$PROJECT" --format='value(name)' | tr '\n' ' ')"
echo "resource policies: $("$GCLOUD" compute resource-policies list --project "$PROJECT" --format='value(name)' | tr '\n' ' ')"
echo "networks (only 'default' should remain): $("$GCLOUD" compute networks list --project "$PROJECT" --format='value(name)' | tr '\n' ' ')"
