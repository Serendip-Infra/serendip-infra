#!/usr/bin/env bash
# Creates the small-3 test bed on Google Cloud (spec 031 T002):
#   - its own VPC and one subnet in one zone (etcd needs one network);
#   - firewall: everything between the VMs, SSH only from Google's IAP
#     range (no port is open to the internet);
#   - Cloud NAT, so VMs without external IPs can still download K3s,
#     charts and images;
#   - the VMs: <prefix>-1 (8 GB, for serendipd and the platform) and the
#     others (4 GB), Ubuntu 24.04, 50 GB pd-balanced, no external IP;
#   - a schedule that stops every VM each night (disks still bill while
#     stopped: run teardown.sh when the test is over).
#
# Usage: deploy.sh [--dry-run]     (DRY_RUN=1 does the same)
set -euo pipefail
cd "$(dirname "$0")"
# shellcheck source=common.sh
. ./common.sh
[ "${1:-}" = "--dry-run" ] && DRY_RUN=1
require_project
[ -f "$SSH_PUBKEY" ] || die "no public key at $SSH_PUBKEY (set SSH_PUBKEY)"

# The key without its comment (a comment is often an email address).
keyfile=$(mktemp)
trap 'rm -f "$keyfile"' EXIT
awk '{print "ubuntu:" $1 " " $2 " ubuntu"}' "$SSH_PUBKEY" >"$keyfile"

g services enable compute.googleapis.com iap.googleapis.com

g compute networks create "$NETWORK" --subnet-mode=custom
g compute networks subnets create "$SUBNET" --network "$NETWORK" \
  --region "$REGION" --range "$SUBNET_RANGE" --enable-private-ip-google-access
g compute firewall-rules create "${PREFIX}-internal" --network "$NETWORK" \
  --allow all --source-ranges "$SUBNET_RANGE"
g compute firewall-rules create "${PREFIX}-iap-ssh" --network "$NETWORK" \
  --allow tcp:22 --source-ranges "$IAP_RANGE"

g compute routers create "$ROUTER" --network "$NETWORK" --region "$REGION"
g compute routers nats create "$NAT" --router "$ROUTER" --region "$REGION" \
  --auto-allocate-nat-external-ips --nat-all-subnet-ip-ranges

# The schedule acts as Compute Engine's service agent, which needs
# permission to stop the project's VMs.
if [ "$DRY_RUN" = 1 ]; then
  number=PROJECT_NUMBER
else
  number=$("$GCLOUD" projects describe "$PROJECT" --format='value(projectNumber)')
fi
g projects add-iam-policy-binding "$PROJECT" \
  --member "serviceAccount:service-${number}@compute-system.iam.gserviceaccount.com" \
  --role roles/compute.instanceAdmin.v1 --condition=None --quiet
g compute resource-policies create instance-schedule "$SCHEDULE" \
  --region "$REGION" --vm-stop-schedule "$STOP_AT" --timezone "$TZ_NAME" \
  --description "Stops the small-3 test VMs every night"

first=1
for vm in $(vm_names); do
  type=$NODE_TYPE
  if [ $first = 1 ]; then type=$PRIMARY_TYPE; first=0; fi
  g compute instances create "$vm" --zone "$ZONE" --machine-type "$type" \
    --subnet "$SUBNET" --no-address \
    --image-family ubuntu-2404-lts-amd64 --image-project ubuntu-os-cloud \
    --boot-disk-size "${DISK_GB}GB" --boot-disk-type pd-balanced \
    --labels "$LABELS" --resource-policies "$SCHEDULE" \
    --metadata block-project-ssh-keys=true \
    --metadata-from-file ssh-keys="$keyfile"
done

echo
echo "Done. Open SSH tunnels with ./tunnel.sh; stop or start with ./toggle.sh;"
echo "delete everything with ./teardown.sh."
[ "$DRY_RUN" = 1 ] || "$GCLOUD" compute instances list --project "$PROJECT" \
  --filter "labels.purpose=serendip-small3" --format "table(name,machineType.basename(),networkInterfaces[0].networkIP,status)"
