#!/usr/bin/env bash
# staging.sh: Serendip's private staging cluster on Google Cloud, stage.serendipinfra.com
# (docs/guides/staging.md). One main machine and six workers, none with a public address.
#
#   scripts/staging.sh create        the network, the schedule and the seven machines (resumable)
#   scripts/staging.sh scale 0-7     that many machines on, the others off
#   scripts/staging.sh up [1-7]      starts machines until that many run (default 7)
#   scripts/staging.sh down [0-6]    stops machines until that many run (default 0: everything)
#   scripts/staging.sh idle          sets up the scaling by use on stage-1 (restarts it the first time)
#   scripts/staging.sh button OWNER/REPO  lets that GitHub repository's main branch start and stop the machines
#   scripts/staging.sh status        what runs, and an estimate of what it has cost
#   scripts/staging.sh tunnel        SSH to each machine on localhost:2241 to 2247, until Ctrl+C
#   scripts/staging.sh delete --yes  deletes the machines, their disks and the network
#
# Nothing starts by itself. Google stops all of them every day at 19:00
# (Asia/Colombo). staging-idle.py, on stage-1, starts and stops the workers by
# use, and stops stage-1 last.
# Stopped machines still cost their disks. The main machine is the only control
# plane, so scaling to one works. stage-1 always stays on longest, stage-7 shortest.
set -euo pipefail

PROJECT=${STAGING_PROJECT:-serendip-test-517008}
REGION=${STAGING_REGION:-asia-southeast1}
ZONE=${STAGING_ZONE:-$REGION-b}
TZ_NAME=${STAGING_TZ:-Asia/Colombo}
KEY=${STAGING_SSH_KEY:-$HOME/.ssh/id_ed25519.pub}
GCLOUD=${GCLOUD:-gcloud}
NET=serendip-stage
ROLE=serendipStageSchedule
SCALER=serendip-stage-scaler
SCALER_ROLE=serendipStageScaler
BUTTON=serendip-stage-button
BUTTON_ROLE=serendipStageButton
VMS=(stage-1 stage-2 stage-3 stage-4 stage-5 stage-6 stage-7)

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
# A trial may run 12 vCPUs, 8 of them E2 in a region, with 250 GB of SSD: so the
# fifth is an N1, and the last two have one processor, 4 GB and a smaller disk.
type_of() { case $1 in stage-5) echo n1-standard-2 ;; stage-[67]) echo t2d-standard-1 ;; *) echo e2-standard-2 ;; esac; }
disk_of() { case $1 in stage-[67]) echo 25 ;; *) echo 40 ;; esac; }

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
	have resource-policies $NET-workers || g compute resource-policies create instance-schedule $NET-workers --region="$REGION" --timezone="$TZ_NAME" --vm-stop-schedule='0 19 * * *'
	local i=0 vm
	for vm in "${VMS[@]}"; do
		if ! have instances "$vm"; then
			g compute instances create "$vm" --zone="$ZONE" --machine-type="$(type_of "$vm")" --subnet=$NET --private-network-ip="10.77.0.$((10 + i))" --no-address \
				--image-family=ubuntu-2404-lts-amd64 --image-project=ubuntu-os-cloud --boot-disk-size="$(disk_of "$vm")GB" --boot-disk-type=pd-balanced \
				--no-service-account --no-scopes --resource-policies=$NET-workers --metadata=block-project-ssh-keys=TRUE,ssh-keys="ubuntu:$(cut -d' ' -f1,2 "$KEY")" --format='value(name,status)'
		fi
		i=$((i + 1))
	done
	status
}

up() {
	local n=${1:-${#VMS[@]}}
	[[ "$n" =~ ^[1-7]$ ]] || die "up takes 1 to 7"
	# The main machine first: the workers look for it. One that runs stays as it is.
	g compute instances start stage-1 --zone="$ZONE"
	[ "$n" = 1 ] || g compute instances start "${VMS[@]:1:$((n - 1))}" --zone="$ZONE"
	size "$n"
	say "stage-1 to stage-$n are on; everything stops at 19:00 ($TZ_NAME)"
}

down() {
	local n=${1:-0}
	[[ "$n" =~ ^[0-6]$ ]] || die "down takes 0 to 6"
	# The workers first, so the main machine sees them go.
	g compute instances stop "${VMS[@]:$((n > 0 ? n : 1))}" --zone="$ZONE"
	[ "$n" != 0 ] || g compute instances stop stage-1 --zone="$ZONE"
	[ "$n" = 0 ] || size "$n"
	say "the machines after the first $n are off"
}

scale() {
	[[ "${1:-}" =~ ^[0-7]$ ]] || die "scale takes 0 to 7"
	[ "$1" = 0 ] || up "$1"
	[ "$1" = 7 ] || down "$1"
}

# size tells the scaling by use how many machines to go back to. Asking counts as use.
size() { g compute instances add-metadata stage-1 --zone="$ZONE" --metadata="size=$1,asked=$(date +%s)" >/dev/null; }

# idle lets stage-1 start, stop and look at the six workers, and nothing else,
# and puts staging-idle.py on it. Any pod on stage-1 can ask Google for the same
# right: the worst it can do with it is turn staging's workers on or off.
idle() {
	local vm account=$SCALER@$PROJECT.iam.gserviceaccount.com
	[ -n "$(g iam roles list --project="$PROJECT" --filter="name~/$SCALER_ROLE$" --format='value(name)')" ] ||
		g iam roles create $SCALER_ROLE --project="$PROJECT" --title='Serendip staging scaling' --permissions=compute.instances.start,compute.instances.stop,compute.instances.get --stage=GA --format='value(name)'
	[ -n "$(g iam service-accounts list --filter="email=$account" --format='value(email)')" ] ||
		{ g iam service-accounts create $SCALER --display-name='Staging: scaling by use'; sleep 15; }
	for vm in "${VMS[@]:1}"; do
		g compute instances add-iam-policy-binding "$vm" --zone="$ZONE" --member="serviceAccount:$account" --role="projects/$PROJECT/roles/$SCALER_ROLE" --format=none
	done
	if [ -z "$(g compute instances describe stage-1 --zone="$ZONE" --format='value(serviceAccounts[].email)' | tr -d '\r')" ]; then
		g compute instances stop stage-1 --zone="$ZONE"
		g compute instances set-service-account stage-1 --zone="$ZONE" --service-account="$account" --scopes=https://www.googleapis.com/auth/compute
		g compute instances start stage-1 --zone="$ZONE"
	fi
	# IDLE_SSH reaches stage-1, e.g. "ssh ubuntu@10.77.0.10" with Tailscale on.
	${IDLE_SSH:-ssh ubuntu@10.77.0.10} 'sudo tee /usr/local/lib/staging-idle.py >/dev/null' <"$(dirname "$0")/staging-idle.py"
	${IDLE_SSH:-ssh ubuntu@10.77.0.10} 'sudo tee /etc/systemd/system/staging-idle.service >/dev/null && sudo systemctl daemon-reload && sudo systemctl enable --quiet staging-idle && sudo systemctl restart staging-idle' <<-'UNIT'
		[Unit]
		Description=Scales the staging cluster by its use
		After=k3s.service network-online.target
		[Service]
		ExecStart=/usr/bin/python3 /usr/local/lib/staging-idle.py
		EnvironmentFile=-/etc/default/staging-idle
		Restart=always
		RestartSec=30
		[Install]
		WantedBy=multi-user.target
	UNIT
	say "stage-1 scales the workers by use"
}

# button lets GitHub Actions, on the main branch of one repository, start, stop
# and look at the seven machines. No key: Google checks GitHub's own signed token
# for each run. Not setting a size: that needs the right to change a machine's
# metadata, which can also add an SSH key to it.
button() {
	local repo=${1:-} id number pool vm verb=create
	[[ "$repo" == */* ]] || die "button takes OWNER/REPO"
	id=$(gh api "repos/$repo" --jq .id) || die "can't read $repo"
	number=$(g projects describe "$PROJECT" --format='value(projectNumber)' | tr -d '\r')
	g services enable iam.googleapis.com sts.googleapis.com
	[ -z "$(g iam roles list --project="$PROJECT" --filter="name~/$BUTTON_ROLE$" --format='value(name)')" ] || verb=update
	g iam roles $verb $BUTTON_ROLE --project="$PROJECT" --title='Serendip staging button' --permissions=compute.instances.start,compute.instances.stop,compute.instances.get --stage=GA --format='value(name)'
	[ -n "$(g iam workload-identity-pools list --location=global --filter="name~/$BUTTON$" --format='value(name)')" ] ||
		g iam workload-identity-pools create $BUTTON --location=global --display-name='Staging button'
	[ -n "$(g iam workload-identity-pools providers list --workload-identity-pool=$BUTTON --location=global --format='value(name)')" ] ||
		g iam workload-identity-pools providers create-oidc github --workload-identity-pool=$BUTTON --location=global --issuer-uri=https://token.actions.githubusercontent.com \
			--attribute-mapping='google.subject=assertion.sub,attribute.repository_id=assertion.repository_id' \
			--attribute-condition="assertion.repository_id == '$id' && assertion.ref == 'refs/heads/main' && assertion.event_name == 'workflow_dispatch'"
	pool=projects/$number/locations/global/workloadIdentityPools/$BUTTON
	for vm in "${VMS[@]}"; do
		g compute instances add-iam-policy-binding "$vm" --zone="$ZONE" --member="principalSet://iam.googleapis.com/$pool/attribute.repository_id/$id" --role="projects/$PROJECT/roles/$BUTTON_ROLE" --format=none
	done
	say "provider: $pool/providers/github"
}

status() {
	g compute instances list --filter='name~^stage-' --sort-by=name --format='table(name,status,machineType.basename(),networkInterfaces[0].networkIP:label=ADDRESS)'
	# The audit log keeps every start and stop for 400 days, the schedule's too.
	g logging read 'resource.type="gce_instance" AND protoPayload.methodName=~"compute.instances.(insert|start|stop|delete)$" AND protoPayload.resourceName=~"/stage-[1-7]$" AND operation.last=true' \
		--freshness=100d --order=asc --limit=5000 --format='csv[no-heading](timestamp,protoPayload.methodName,protoPayload.resourceName,severity)' | spend
}

# spend adds up the hours from the log. Prices are from Google's price list for
# Singapore on 2026-12-30: an E2, the N1 and a small T2D with its memory, and what
# the NAT gateway takes for each machine and for its address. Not counted: $0.045
# for each GB downloaded through it. With that, the days Google had billed by
# 2026-12-30 came to $6.06, and its page said $5.80.
spend() {
	awk -F, -v now="$(date -u +%s)" '
		function t(s,  a) { split(substr(s, 1, 19), a, /[-T:]/); return mktime(a[1]" "a[2]" "a[3]" "a[4]" "a[5]" "a[6], 1) }
		function small(vm) { return vm ~ /[67]$/ }
		function rate(vm) { return (small(vm) ? 0.0521 : vm == "stage-5" ? 0.1172 : 0.0827) + 0.0014 }
		function disk(vm) { return (small(vm) ? 25 : 40) * 0.11 / 730 }
		$4 == "ERROR" { next }
		{ n = split($3, p, "/"); vm = p[n]; at = t($1) }
		$2 ~ /insert$|start$/ { if (!(vm in on)) on[vm] = at; if ($2 ~ /insert$/ && !(vm in born)) born[vm] = at }
		$2 ~ /stop$|delete$/ { if (vm in on) { x = (at - on[vm]) / 3600; h += x; c += x * rate(vm); delete on[vm] } if ($2 ~ /delete$/ && vm in born) { c += (at - born[vm]) / 3600 * disk(vm); delete born[vm] } }
		END { for (vm in on) { x = (now - on[vm]) / 3600; h += x; c += x * rate(vm); r += rate(vm) } for (vm in born) { c += (now - born[vm]) / 3600 * disk(vm); r += disk(vm) }
			printf "staging: %.1f machine-hours so far, about $%.2f with the disks, without downloads; now about $%.2f an hour\n", h, c, r + 0.005 }'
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
	say "SSH on localhost:2241 to 2247 (stage-1 to stage-7), until Ctrl+C"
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
	if [ -n "$(g iam service-accounts list --filter="email~^$SCALER@" --format='value(email)')" ]; then g iam service-accounts delete "$SCALER@$PROJECT.iam.gserviceaccount.com"; fi
	if [ -n "$(g iam roles list --project="$PROJECT" --filter="name~/$SCALER_ROLE$" --format='value(name)')" ]; then g iam roles delete $SCALER_ROLE --project="$PROJECT" --format=none; fi
	if [ -n "$(g iam workload-identity-pools list --location=global --filter="name~/$BUTTON$" --format='value(name)')" ]; then g iam workload-identity-pools delete $BUTTON --location=global; fi
	if [ -n "$(g iam roles list --project="$PROJECT" --filter="name~/$BUTTON_ROLE$" --format='value(name)')" ]; then g iam roles delete $BUTTON_ROLE --project="$PROJECT" --format=none; fi
	say "left in the project:"
	for vm in instances disks addresses; do g compute $vm list --format='value(name)'; done
}

case "${1:-}" in
create | scale | up | down | idle | button | status | tunnel | delete) "$@" ;;
*) sed -n '2,/^set -euo/p' "$0" | sed '$d' | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
