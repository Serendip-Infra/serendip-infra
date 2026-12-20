set -e
docker rm -f t038-fd >/dev/null 2>&1 || true
docker run -d --name t038-fd --memory 256m -e BAO_ADDR=http://127.0.0.1:8200 -e HCL='storage "pebbledb" { path = "/openbao/data" }
listener "tcp" { address = "0.0.0.0:8200" tls_disable = true }' --user 0 --entrypoint sh quay.io/openbao/openbao:2.7.1 -c 'mkdir -p /openbao/data; printf "%s" "$HCL" >/tmp/s.hcl; exec bao server -config=/tmp/s.hcl' >/dev/null
sleep 3
X="docker exec t038-fd sh -c"
$X 'bao operator init -key-shares=1 -key-threshold=1 -format=json >/tmp/i.json; K=$(tr -d " \n" </tmp/i.json | sed "s/.*\"unseal_keys_b64\":\[\"\([^\"]*\)\".*/\1/"); T=$(tr -d " \n" </tmp/i.json | sed "s/.*\"root_token\":\"\([^\"]*\)\".*/\1/"); echo $T >/tmp/t; bao operator unseal $K >/dev/null; export BAO_TOKEN=$T; bao secrets enable -version=2 -path=s kv >/dev/null; for i in 1 2 3 4 5; do bao kv put s/$i a=$i >/dev/null; done'
echo "== unsealed: open files under the data folder"; $X 'ls -l /proc/1/fd | grep -o "/openbao/data.*" | sort'
$X 'BAO_TOKEN=$(cat /tmp/t) bao operator seal' 
echo "== sealed: open files"; $X 'ls -l /proc/1/fd | grep -o "/openbao/data.*" | sort'
A=$($X 'cd /openbao/data; ls -l --full-time | sha256sum; cat * | sha256sum'); sleep 45
B=$($X 'cd /openbao/data; ls -l --full-time | sha256sum; cat * | sha256sum')
[ "$A" = "$B" ] && echo "== sealed for 45 s: files unchanged" || echo "== sealed for 45 s: files CHANGED"
docker rm -f t038-fd >/dev/null
