#!/usr/bin/env bash
# staging.sh: Serendip's private staging cluster on Google Cloud, stage.serendipinfra.com
# (docs/guides/staging.md). One main machine and four workers, none with a public address.
#
#   scripts/staging.sh create        the network, the schedule and the five machines (resumable)
#   scripts/staging.sh up [1-5]      starts the main machine and that many in all (default 1)
#   scripts/staging.sh down [1]      stops everything, or everything but the main machine
#   scripts/staging.sh status        what runs, and an estimate of what it has cost
#   scripts/staging.sh tunnel        SSH to each machine on localhost:2241 to 2245, until Ctrl+C
#   scripts/staging.sh delete --yes  deletes the machines, their disks and the network
#
# By itself, Google starts the main machine on weekdays at 09:00 and stops all
# five every day at 19:00 (Asia/Colombo). The workers start by hand only.
# Stopped machines still cost their disks. The main machine is the only control
# plane, so scaling to one works; three wouldn't survive it.
set -euo pipefail

PROJECT=${STAGING_PROJECT:-serendip-test-517008}
REGION=${STAGING_REGION:-asia-southeast1}
ZONE=${STAGING_ZONE:-$REGION-b}
TZ_NAME=${STAGING_TZ:-Asia/Colombo}
KEY=${STAGING_SSH_KEY:-$HOME/.ssh/id_ed25519.pub}
GCLOUD=${GCLOUD:-gcloud}
NET=serendip-stage
ROLE=serendipStageSchedule
DISK_GB=40
VMS=(stage-1 stage-2 stage-3 stage-4 stage-5)

g() { "$GCLOUD" --project="$PROJECT" --quiet "$@"; }
say() { printf 'staging: %s\n' "$*"; }
die() { say "$*" >&2; exit 1; }
# have KIND NAME [FLAGS]: whether it exists. Any other failure stops the script.
have() {
	local out
	# shellcheck disable=SC2086 # "networks subnets" is two words
	out=$(g compute $1 list --filter="name=$2" --format='value(name)') || die "can't list $1"
	[ -n "$out" ]
}
# A trial may run 8 E2 vCPUs in a region, so the fifth is an N1.
type_of() { [ "$1" = stage-5 ] && echo n1-standard-2 || echo e2-standard-2; }

create() {
	[ -f "$KEY" ] || die "no SSH key at $KEY"
	have networks $NET || g compute networks create $NET --subnet-mode=custom
	have "networks subnets" $NET || g compute networks subnets create $NET --network=$NET --region="$REGION" --range=10.77.0.0/24 --enable-private-ip-google-access
	have firewall-rules $NET-internal || g compute firewall-rules create $NET-internal --network=$NET --source-ranges=10.77.0.0/24 --allow=tcp,udp,icmp
	# Google's own tunnel (IAP) is the only way in.
	have firewall-rules $NET-iap-ssh || g compute firewall-rules create $NET-iap-ssh --network=$NET --source-ranges=35.235.240.0/20 --allow=tcp:22
	have routers $NET || g compute routers create $NET --network=$NET --region="$REGION"
	[ -n "$(g compute routers nats list --router=$NET --region="$REGION" --format='value(name)')" ] ||
		g compute routers nats create $NET --router=$NET --region="$REGION" --auto-allocate-nat-external-ips --nat-all-subnet-ip-ranges
	# Google's scheduler acts as this account of its own. It may start and stop, nothing else.
	local number
	number=$(g projects describe "$PROJECT" --format='value(projectNumber)' | tr -d '\r')
	[ -n "$(g iam roles list --project="$PROJECT" --filter="name~/$ROLE$" --format='value(name)')" ] ||
		g iam roles create $ROLE --project="$PROJECT" --title='Serendip staging schedule' --permissions=compute.instances.start,compute.instances.stop --stage=GA --format='value(name)'
	g projects add-iam-policy-binding "$PROJECT" --member="serviceAccount:service-$number@compute-system.iam.gserviceaccount.com" --role="projects/$PROJECT/roles/$ROLE" --condition=None --format=none
	have resource-policies $NET-main || g compute resource-policies create instance-schedule $NET-main --region="$REGION" --timezone="$TZ_NAME" --vm-start-schedule='0 9 * * 1-5' --vm-stop-schedule='0 19 * * *'
	have resource-policies $NET-workers || g compute resource-policies create instance-schedule $NET-workers --region="$REGION" --timezone="$TZ_NAME" --vm-stop-schedule='0 19 * * *'
	local i=0 vm policy
	for vm in "${VMS[@]}"; do
		policy=$NET-workers
		[ "$vm" = stage-1 ] && policy=$NET-main
		if ! have instances "$vm"; then
			g compute instances create "$vm" --zone="$ZONE" --machine-type="$(type_of "$vm")" --subnet=$NET --private-network-ip="10.77.0.$((10 + i))" --no-address \
				--image-family=ubuntu-2404-lts-amd64 --image-project=ubuntu-os-cloud --boot-disk-size=${DISK_GB}GB --boot-disk-type=pd-balanced \
				--no-service-account --no-scopes --resource-policies="$policy" --metadata=block-project-ssh-keys=TRUE,ssh-keys="ubuntu:$(cut -d' ' -f1,2 "$KEY")" --format='value(name,status)'
		fi
		i=$((i + 1))
	done
	status
}

up() {
	local n=${1:-1}
	[[ "$n" =~ ^[1-5]$ ]] || die "up takes 1 to 5"
	# The main machine first: the workers look for it.
	g compute instances start stage-1 --zone="$ZONE"
	[ "$n" = 1 ] || g compute instances start "${VMS[@]:1:$((n - 1))}" --zone="$ZONE"
	say "up to $n; everything stops at 19:00 ($TZ_NAME)"
}

down() {
	case "${1:-0}" in
	0) g compute instances stop "${VMS[@]:1}" --zone="$ZONE" && g compute instances stop stage-1 --zone="$ZONE" ;;
	1) g compute instances stop "${VMS[@]:1}" --zone="$ZONE" ;;
	*) die "down takes 0 or 1" ;;
	esac
}

status() {
	g compute instances list --filter='name~^stage-' --sort-by=name --format='table(name,status,machineType.basename(),networkInterfaces[0].networkIP:label=ADDRESS)'
	# The audit log keeps every start and stop for 400 days, the schedule's too.
	g logging read 'resource.type="gce_instance" AND protoPayload.methodName=~"compute.instances.(insert|start|stop|delete)$" AND protoPayload.resourceName=~"/stage-[1-5]$"' \
		--freshness=100d --order=asc --limit=5000 --format='csv[no-heading](timestamp,protoPayload.methodName,protoPayload.resourceName,severity)' | spend
}

# spend adds up the hours from the log. Prices are list prices for Singapore,
# looked up on 2026-12-30; Google's billing page has the real figures.
spend() {
	awk -F, -v now="$(date -u +%s)" -v gb=$DISK_GB '
		function t(s,  a) { split(substr(s, 1, 19), a, /[-T:]/); return mktime(a[1]" "a[2]" "a[3]" "a[4]" "a[5]" "a[6], 1) }
		$4 == "ERROR" { next }
		{ n = split($3, p, "/"); vm = p[n]; at = t($1) }
		$2 ~ /insert$|start$/ { if (!(vm in on)) on[vm] = at; if ($2 ~ /insert$/ && !(vm in born)) born[vm] = at }
		$2 ~ /stop$|delete$/ { if (vm in on) { h += (at - on[vm]) / 3600; delete on[vm] } if ($2 ~ /delete$/ && vm in born) { d += at - born[vm]; delete born[vm] } }
		END { for (vm in on) { h += (now - on[vm]) / 3600; r++ } for (vm in born) d += now - born[vm]
			printf "staging: %.1f machine-hours so far, about $%.2f with the disks; now about $%.2f an hour\n", h, h * 0.085 + d / 3600 * gb * 0.11 / 730, r * 0.085 + 5 * gb * 0.11 / 730 }'
}

tunnel() {
	local i=0 vm
	trap 'kill $(jobs -p) 2>/dev/null' EXIT
	for vm in "${VMS[@]}"; do
		i=$((i + 1))
		# Tried again for as long as this runs, so a machine started later is reached too.
		(while :; do
			g compute start-iap-tunnel "$vm" 22 --local-host-port="localhost:$((2240 + i))" --zone="$ZONE" --verbosity=critical >/dev/null 2>&1 || true
			sleep 10
		done) &
	done
	say "SSH on localhost:2241 to 2245 (stage-1 to stage-5), until Ctrl+C"
	wait
}

delete() {
	[ "${1:-}" = --yes ] || die "this deletes the cluster and its data: add --yes"
	local vm found=()
	for vm in "${VMS[@]}"; do if have instances "$vm"; then found+=("$vm"); fi; done
	[ ${#found[@]} = 0 ] || g compute instances delete "${found[@]}" --zone="$ZONE" --delete-disks=all
	for vm in main workers; do if have resource-policies $NET-$vm; then g compute resource-policies delete $NET-$vm --region="$REGION"; fi; done
	if have routers $NET; then g compute routers delete $NET --region="$REGION"; fi
	for vm in internal iap-ssh; do if have firewall-rules $NET-$vm; then g compute firewall-rules delete $NET-$vm; fi; done
	if have "networks subnets" $NET; then g compute networks subnets delete $NET --region="$REGION"; fi
	if have networks $NET; then g compute networks delete $NET; fi
	if [ -n "$(g iam roles list --project="$PROJECT" --filter="name~/$ROLE$" --format='value(name)')" ]; then
		local number
		number=$(g projects describe "$PROJECT" --format='value(projectNumber)' | tr -d '\r')
		g projects remove-iam-policy-binding "$PROJECT" --member="serviceAccount:service-$number@compute-system.iam.gserviceaccount.com" --role="projects/$PROJECT/roles/$ROLE" --condition=None --format=none || true
		g iam roles delete $ROLE --project="$PROJECT" --format=none
	fi
	say "left in the project:"
	for vm in instances disks addresses; do g compute $vm list --format='value(name)'; done
}

case "${1:-}" in
create | up | down | status | tunnel | delete) "$@" ;;
*) sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
