# Shared settings for the small-3 Google Cloud test bed (spec 031 T002).
# Sourced by the other scripts; not run on its own.
#
# Everything can be overridden from the environment:
#   GCLOUD   the gcloud launcher (it isn't on Git Bash's PATH on the
#            desktop, so the default is its install path there)
#   PROJECT  the project (default: gcloud's configured project)
#   REGION / ZONE, PREFIX (names), SUBNET_RANGE, NODES (names after PREFIX-)
#   PRIMARY_TYPE / NODE_TYPE, DISK_GB, STOP_AT (cron, in TZ)
#   SSH_PUBKEY  the public key the VMs accept (user "ubuntu")

: "${GCLOUD:=/c/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/bin/gcloud}"
if ! "$GCLOUD" version >/dev/null 2>&1; then
  GCLOUD=gcloud
fi
: "${PROJECT:=$("$GCLOUD" config get-value project 2>/dev/null)}"
: "${REGION:=asia-southeast1}"
: "${ZONE:=${REGION}-a}"
: "${PREFIX:=small3}"
: "${SUBNET_RANGE:=10.20.0.0/24}"
: "${NODES:=1 2 3}"
# node 1 runs serendipd and the platform: 8 GB. The others: 4 GB.
: "${PRIMARY_TYPE:=e2-standard-2}"
: "${NODE_TYPE:=e2-medium}"
: "${DISK_GB:=50}"
# Stop every VM at 23:00 Sri Lanka time; nothing starts them again.
: "${STOP_AT:=0 23 * * *}"
: "${TZ_NAME:=Asia/Colombo}"
: "${SSH_PUBKEY:=$HOME/.ssh/id_ed25519.pub}"

NETWORK="${PREFIX}-net"
SUBNET="${PREFIX}-subnet"
ROUTER="${PREFIX}-router"
NAT="${PREFIX}-nat"
SCHEDULE="${PREFIX}-nightly-stop"
# Google's IAP TCP forwarding range: SSH reaches the VMs only through it.
IAP_RANGE="35.235.240.0/20"
LABELS="purpose=serendip-small3,spec=031"

DRY_RUN=${DRY_RUN:-0}

die() { echo "error: $*" >&2; exit 1; }

# run prints a command, then runs it unless DRY_RUN=1.
run() {
  printf '+'; printf ' %q' "$@"; printf '\n'
  if [ "$DRY_RUN" != 1 ]; then
    "$@"
  fi
}

g() { run "$GCLOUD" "$@" --project "$PROJECT"; }

vm_names() {
  local n
  for n in $NODES; do printf '%s-%s ' "$PREFIX" "$n"; done
}

require_project() {
  [ -n "$PROJECT" ] || die "no project: set PROJECT or run 'gcloud config set project ...'"
}
