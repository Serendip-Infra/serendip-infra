#!/usr/bin/env bash
# Shows the quotas deploy.sh needs, and whether billing is on, before
# anything is created (spec 031 T002). Read-only.
set -euo pipefail
cd "$(dirname "$0")"
# shellcheck source=common.sh
. ./common.sh
require_project

echo "project: $PROJECT   region: $REGION"
echo "billing enabled: $("$GCLOUD" billing projects describe "$PROJECT" --format='value(billingEnabled)' 2>/dev/null || echo unknown)"

count=$(wc -w <<<"$NODES")
need_cpus=$((count * 2))
need_disk=$((count * DISK_GB))
echo "this deploy needs: $need_cpus vCPUs (E2), $need_disk GB of SSD-class disk, 0 external IPs"
echo

echo "== all regions"
"$GCLOUD" compute project-info describe --project "$PROJECT" --format=json |
  python3 -c 'import json,sys
want={"CPUS_ALL_REGIONS","NETWORKS","FIREWALLS","IN_USE_ADDRESSES"}
for q in json.load(sys.stdin).get("quotas",[]):
    if q["metric"] in want: print("  %-20s %6.0f used of %.0f" % (q["metric"], q["usage"], q["limit"]))'
echo "== $REGION"
"$GCLOUD" compute regions describe "$REGION" --project "$PROJECT" --format=json |
  python3 -c 'import json,sys
want={"CPUS","E2_CPUS","SSD_TOTAL_GB","DISKS_TOTAL_GB","INSTANCES","ROUTERS"}
for q in json.load(sys.stdin).get("quotas",[]):
    if q["metric"] in want: print("  %-20s %6.0f used of %.0f" % (q["metric"], q["usage"], q["limit"]))'
