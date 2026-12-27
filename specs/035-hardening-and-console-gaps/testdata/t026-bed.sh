#!/usr/bin/env bash
# Spec 035 T026: throwaway machines (systemd in a container, install.sh's own K3s) and an S3 store.
#     t026-bed.sh build BED NAME SRC   install.sh and the binaries of the tree SRC, in BED/NAME
#     t026-bed.sh up BED               the image, the network, the downloads' server, Garage
#     t026-bed.sh machine BED NAME     a new machine, t026-NAME, with BED at /bed and this folder at /td
#     t026-bed.sh gone NAME...         those machines and their volumes deleted
#     t026-bed.sh down                 everything of the bed deleted
set -euo pipefail
export MSYS_NO_PATHCONV=1
here=$(cd "$(dirname "$0")" && pwd)
win() { cygpath -m "$1" 2>/dev/null || echo "$1"; }
case $1 in
build)
	out=$2/$3; mkdir -p "$out"; cd "$4"
	sha=$(git rev-parse --short=7 HEAD); tag=preview-$(TZ=UTC git show -s --format=%cd --date=format-local:%Y%m%d HEAD)-$sha
	[ -z "$(git status --porcelain)" ] || tag=$tag-dirty
	for b in serendip-agent serendipd serendip; do
		CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w -X github.com/serendip-infra/serendip-infra/buildinfo.stamp=$tag" -o "$(win "$out")/$b-linux-amd64" ./cmd/$b
	done
	# This machine is amd64: arm64's sums only have to be there.
	(cd "$out" && sha256sum --text *-linux-amd64 && printf "%064d  %s-linux-arm64\n" 0 serendip-agent 0 serendipd 0 serendip) | sed 's/ \*/  /' >"$out/SUMS"
	go run ./install/render -tag "$tag" -base-url "http://t026-files:8000/$3" -sums "$(win "$out")/SUMS" -o "$(win "$out")/install.sh"
	echo "$tag" | tee "$out/tag" ;;
up)
	docker build -q -t t026-machine - <<'D'
FROM ubuntu:24.04
RUN apt-get update -qq && apt-get install -y -qq systemd systemd-sysv curl python3 openssl iptables kmod iproute2 sudo sqlite3 >/dev/null && systemctl mask systemd-logind getty.target systemd-udevd systemd-resolved
CMD ["/lib/systemd/systemd"]
D
	docker network create t026 >/dev/null
	docker run -d --name t026-files --network t026 -v "$(win "$2"):/bed:ro" python:3.13-alpine python -m http.server 8000 -d /bed >/dev/null
	cat >"$2/garage.toml" <<G
metadata_dir = "/tmp/meta"
data_dir = "/tmp/data"
db_engine = "sqlite"
replication_factor = 1
rpc_bind_addr = "[::]:3901"
rpc_secret = "$(openssl rand -hex 32)"
[s3_api]
s3_region = "garage"
api_bind_addr = "[::]:3900"
G
	docker run -d --name t026-garage --network t026 --tmpfs /tmp -v "$(win "$2")/garage.toml:/etc/garage.toml:ro" dxflrs/garage:v2.6.0 >/dev/null
	sleep 3; g() { docker exec t026-garage /garage "$@" 2>/dev/null; }
	g layout assign -z z -c 2G "$(g node id -q | cut -d@ -f1)" >/dev/null; g layout apply --version 1 >/dev/null
	g bucket create t026 >/dev/null; g key create t026 >"$2/key.txt"; g bucket allow --read --write --owner t026 --key t026 >/dev/null
	ip=$(docker inspect -f '{{(index .NetworkSettings.Networks "t026").IPAddress}}' t026-garage)
	python -c "import re,json,sys;t=open(sys.argv[1]).read();json.dump({'access':re.search(r'Key ID:\s*(\S+)',t)[1],'secret':re.search(r'Secret key:\s*(\S+)',t)[1],'bucket':'t026','endpoint':'http://$ip:3900'},open(sys.argv[2],'w'))" "$(win "$2")/key.txt" "$(win "$2")/keys.json" ;;
machine)
	docker run -d --name "t026-$3" --hostname "t026-$3" --network t026 --privileged --cgroupns=private --tmpfs /run --tmpfs /tmp:exec \
		-v "t026-$3-k3s:/var/lib/rancher" -v "t026-$3-kubelet:/var/lib/kubelet" -v "$(win "$2"):/bed" -v "$(win "$here"):/td:ro" -v "$(win "$here/../../034-https/testdata"):/t034:ro" t026-machine >/dev/null
	sleep 3; docker exec "t026-$3" sh -c 'mount --make-rshared /; systemctl is-system-running || true' ;;
gone) shift; for n; do docker rm -f "t026-$n" >/dev/null; docker volume rm "t026-$n-k3s" "t026-$n-kubelet" >/dev/null; done ;;
down)
	for c in $(docker ps -aq --filter name=^t026-); do docker rm -f "$c" >/dev/null; done
	for v in $(docker volume ls -q --filter name=^t026-); do docker volume rm "$v" >/dev/null; done
	docker network rm t026; docker rmi -f t026-machine >/dev/null ;;
esac
