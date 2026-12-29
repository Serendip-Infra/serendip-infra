#!/bin/bash
# Spec 035 T038: an S3 store (Garage 2.6.0) in a container on the desktop, for the L480's platform backup
# (Serendip refuses a vault on the machine it backs up). It listens on the desktop's Tailscale address only.
#   t038-garage.sh up HOST DIR|down        its keys go to DIR and to HOST:~/t038/garage/keys.json only
set -euo pipefail
case "$1" in
up)
  ip=$(tailscale ip -4 | tr -d '\r'); d=$3; mkdir -p "$d"
  cat > "$d/garage.toml" <<G
metadata_dir = "/var/lib/garage/meta"
data_dir = "/var/lib/garage/data"
db_engine = "sqlite"
replication_factor = 1
rpc_bind_addr = "[::]:3901"
rpc_secret = "$(openssl rand -hex 32)"
[s3_api]
s3_region = "garage"
api_bind_addr = "[::]:3900"
G
  docker run -d --name t038-garage -p "$ip:3900:3900" -v t038-garage:/var/lib/garage -v "$(cygpath -m "$d")/garage.toml:/etc/garage.toml:ro" dxflrs/garage:v2.6.0 >/dev/null
  sleep 3; g() { MSYS_NO_PATHCONV=1 docker exec t038-garage /garage "$@" 2>/dev/null; }
  g layout assign -z z -c 2G "$(g node id -q | cut -d@ -f1)" >/dev/null; g layout apply --version 1 >/dev/null
  g bucket create t038 >/dev/null; g key create t038 > "$d/key.txt"; g bucket allow --read --write --owner t038 --key t038 >/dev/null
  python -c "import re,json,sys;t=open(sys.argv[1]).read();print(json.dumps({'access':re.search(r'Key ID:\s*(\S+)',t)[1],'secret':re.search(r'Secret key:\s*(\S+)',t)[1],'bucket':'t038','endpoint':'http://$ip:3900'}))" "$(cygpath -m "$d")/key.txt" |
    ssh "$2" 'umask 077; mkdir -p ~/t038/garage; cat > ~/t038/garage/keys.json; timeout 5 bash -c "</dev/tcp/'"$ip"'/3900" && echo "the L480 reaches the store"' ;;
down) docker rm -f t038-garage >/dev/null; docker volume rm t038-garage >/dev/null ;;
esac
