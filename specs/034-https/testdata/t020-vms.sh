#!/usr/bin/env bash
# Spec 034 T020: the three Google Cloud VMs (the trial project, the default
# network). t034-p is the primary (install.sh, serendipd, the platform);
# t034-n2 and t034-n3 join through the agent channel; t034-n4 (made later,
# smaller) only meets the impostor and never joins. Ubuntu 24.04; SSH only
# with the desktop's key (user ubuntu), reached through IAP (t020-tunnel.sh).
#
#   bash t020-vms.sh create [VM...] | list | delete
#
# create makes t034-p, t034-n2 and t034-n3 unless VMs are named; delete
# removes every t034-* instance there is.
. /d/t032/env.sh
set -euo pipefail
P=(--project serendip-test-517008 --zone "$ZONE")
case "${1:-}" in
create)
	shift
	VMS=("$@")
	[ ${#VMS[@]} -gt 0 ] || VMS=(t034-p t034-n2 t034-n3)
	# The primary takes the platform (8 GB); the others join as workers (4 GB);
	# t034-n4 runs only the impostor's tries (2 GB).
	for vm in "${VMS[@]}"; do
		type=e2-medium
		[ "$vm" = t034-p ] && type=e2-standard-2
		[ "$vm" = t034-n4 ] && type=e2-small
		"$GCLOUD" compute instances create "$vm" "${P[@]}" --machine-type "$type" \
			--image-family ubuntu-2404-lts-amd64 --image-project ubuntu-os-cloud \
			--boot-disk-size 30GB --boot-disk-type pd-balanced \
			--labels purpose=serendip-t034,spec=034 \
			--metadata block-project-ssh-keys=true --metadata-from-file ssh-keys=D:/t033/t017/vm-ssh-keys &
	done
	wait
	"$GCLOUD" compute instances list --project serendip-test-517008 --format='table(name,zone.basename(),machineType.basename(),status,networkInterfaces[0].networkIP)'
	;;
list)
	"$GCLOUD" compute instances list --project serendip-test-517008 --format='table(name,zone.basename(),machineType.basename(),status,networkInterfaces[0].networkIP)'
	;;
delete)
	mapfile -t VMS < <("$GCLOUD" compute instances list --project serendip-test-517008 --filter='name~^t034-' --format='value(name)' | tr -d '\r')
	[ ${#VMS[@]} -eq 0 ] || "$GCLOUD" compute instances delete "${VMS[@]}" "${P[@]}" --quiet
	echo "after the delete, every instance in the project:"
	"$GCLOUD" compute instances list --project serendip-test-517008 --format='table(name,zone.basename(),status)'
	;;
*)
	echo "usage: t020-vms.sh create [VM...] | list | delete" >&2
	exit 2
	;;
esac
