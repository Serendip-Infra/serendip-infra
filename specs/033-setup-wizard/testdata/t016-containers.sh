#!/bin/sh
# spec 033 T016: install.sh's checks and --dry-run in containers (criterion B,
# container part). Run from Git Bash on the dev machine with the release's
# assets served on :8765 (python -m http.server from dist/<tag>/, a copy with
# one byte changed in tampered/), MSYS_NO_PATHCONV=1.
#
#   sh t016-containers.sh <dist/tag dir>
#
# Each case pipes install.sh into sh, as curl | sh does. A dry run is checked
# to write nothing: a list of every file (path, size, mtime) and /etc/passwd
# before and after.
set -u
dir=$(cd "$1" && pwd -W)

# snapshot lists every file outside /proc, /sys, /dev and /run.
snap='find / -xdev \( -path /proc -o -path /sys -o -path /dev -o -path /run \) -prune -o -printf "%p %s %T@\n" | sort'

run() {
	name=$1
	image=$2
	prep=$3
	shift 3
	echo
	echo "=== $name ($image${*:+, docker $*})"
	docker run --rm "$@" -v "$dir:/rel:ro" --add-host host.docker.internal:host-gateway "$image" sh -c "
		$prep
		$snap >/tmp/before 2>/dev/null
		cat /rel/install.sh | sh -s -- \$ARGS
		echo \"exit status \$?\"
		$snap >/tmp/after 2>/dev/null
		grep -v '^/tmp[/ ]' /tmp/before | grep -v '^/ ' >/tmp/b; grep -v '^/tmp[/ ]' /tmp/after | grep -v '^/ ' >/tmp/a
		if [ \"\$(sha256sum </tmp/b)\" = \"\$(sha256sum </tmp/a)\" ]; then echo \"files: none new, none changed, none gone (\$(wc -l </tmp/a) files)\"; else echo 'files CHANGED:'; diff /tmp/b /tmp/a 2>&1 | head -20; fi
		grep -c . /etc/passwd | sed 's/^/users: /'
	"
}

apt='apt-get update -qq >/dev/null && apt-get install -y -qq curl >/dev/null 2>&1'

run "ubuntu 24.04, a dry run" ubuntu:24.04 "$apt" -e ARGS=--dry-run
run "debian 12, a dry run" debian:12 "$apt" -e ARGS=--dry-run
run "fedora, a dry run (the OS check)" fedora:latest "true" -e ARGS=--dry-run
run "fedora, a real run (the OS check)" fedora:latest "true" -e ARGS=
run "ubuntu 24.04, 2 GiB, a dry run (the memory check)" ubuntu:24.04 "$apt" --memory 2g -e ARGS=--dry-run
run "ubuntu 24.04, 2 GiB, a real run (the memory check)" ubuntu:24.04 "$apt" --memory 2g -e ARGS=
run "debian 12, a tampered serendipd, a dry run (the checksum check)" debian:12 "$apt" \
	-e ARGS=--dry-run -e SERENDIP_DOWNLOAD_BASE=http://host.docker.internal:8765/tampered
run "debian 12, a busy port 8088, a dry run (the ports check)" debian:12 \
	"$apt && apt-get install -y -qq python3 >/dev/null 2>&1 && (python3 -m http.server 8088 >/dev/null 2>&1 &) && sleep 1" -e ARGS=--dry-run
run "ubuntu 24.04, --cni bogus" ubuntu:24.04 "true" -e "ARGS=--cni bogus"
run "ubuntu 24.04, --uninstall with nothing installed" ubuntu:24.04 "true" -e ARGS=--uninstall
run "ubuntu 24.04, --uninstall with no terminal to ask on" ubuntu:24.04 "mkdir -p /etc/serendip" -e ARGS=--uninstall
run "ubuntu 24.04, --help" ubuntu:24.04 "true" -e ARGS=--help
