#!/usr/bin/env bash
# Spec 033 T009, criteria 4 and 7 (live part): on a memory-limited kind node
# the wizard's options name the machine and its profile, and a package that
# doesn't fit can't be ticked, with the reason; review refuses it. The node's
# kubelet reserves memory (systemReserved), so its allocatable memory is
# about 3.7 GiB. A Linux serendipd runs inside the node, a new install.
#   bash t009-fit.sh WORKDIR   (WORKDIR has serendipd-linux and helm-linux)
set -euo pipefail
export MSYS_NO_PATHCONV=1
W=$1; C=serendip-t033; N=$C-control-plane; U=http://127.0.0.1:8093
cd "$W"; rm -f fit.txt
say() { echo "$(date +%T) $*" | tee -a fit.txt; }
cat > kind.yaml <<'EOF'
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
  kubeadmConfigPatches:
  - |
    kind: KubeletConfiguration
    systemReserved:
      memory: 4100Mi
EOF
kind create cluster --name $C --image kindest/node:v1.34.0 --config kind.yaml --wait 180s >/dev/null 2>&1
docker cp serendipd-linux $N:/usr/local/bin/serendipd >/dev/null
docker cp helm-linux $N:/usr/local/bin/helm >/dev/null
docker exec -d $N sh -c 'mkdir -p /var/lib/sd && cd /var/lib/sd && SERENDIP_DB_PATH=/var/lib/sd/s.db SERENDIP_ADDR=127.0.0.1:8093 SERENDIP_KUBECONFIG=/etc/kubernetes/admin.conf serendipd > log 2>&1'
sleep 10
CODE=$(docker exec $N cat /var/lib/sd/s.db.setup-code)
say "kubectl's view: $(docker exec $N kubectl --kubeconfig /etc/kubernetes/admin.conf get node $N -o jsonpath='capacity {.status.capacity.memory}, allocatable {.status.allocatable.memory}')"
docker exec $N curl -s -H "Authorization: Setup $CODE" $U/v1/setup/options > options.json
say "GET /v1/setup/options:"
python -I - options.json <<'EOF' | tee -a fit.txt
import json, sys
o = json.load(open(sys.argv[1]))
m = o["machine"]
for n in m["nodes"]:
    print("    machine: %(name)s, %(cpuMillicores)d mCPU, %(memoryMiB)d MiB (%(allocatableMiB)d for pods), disk %(diskGiB)d GiB, %(os)s, kernel %(kernel)s, %(arch)s, %(kubernetesVersion)s" % n)
if m.get("nodesError"): print("    machine error:", m["nodesError"])
p = m.get("profile") or {}
print("    profile: %s (%s); lacks: %s" % (p.get("name"), p.get("summary"), "; ".join(p.get("lacks", []))))
for c in o["capabilities"]:
    rec = [x["name"] for x in c["providers"] if x["recommended"]]
    other = ["%s (%s)" % (x["name"], x["availability"]) for x in c["providers"] if not x["recommended"]]
    extra = " found %s" % c["found"] if c.get("found") else (" not told: %s" % c["foundError"] if c.get("foundError") else "")
    print("    capability %s [%s]: recommended %s; also %s%s" % (c["name"], c["chosenAt"], ",".join(rec), ", ".join(other) or "-", extra))
for k in o["packages"]:
    f = k["fit"]
    idle = (k.get("requirements") or {}).get("idleMemoryMiB")
    print("    package %s (idle %s MiB): %s%s" % (k["name"], idle, "tickable" if f["tickable"] else "can't be ticked: " + f["reason"], ", ticked" if f["ticked"] else ""))
print("    fit: %s" % json.dumps(o["fit"]))
EOF
rv() { docker exec $N curl -s -H "Authorization: Setup $CODE" -H 'Content-Type: application/json' -d "$1" $U/v1/setup/review; }
say "review, observability ticked: $(rv '{"packages":["openchoreo-observability-plane"],"admin":{"generate":true}}')"
say "review, builds (the workflow plane) ticked: $(rv '{"packages":["openchoreo-workflow-plane"],"admin":{"username":"ops","password":"a long enough password"}}')"
say "review, a planned provider: $(rv '{"providers":{"secrets":"external-secrets"},"admin":{"generate":true}}')"
say "the password in the log: $(docker exec $N grep -c 'a long enough password' /var/lib/sd/log || true)"
say "platform namespaces (none: still held back): $(docker exec $N kubectl --kubeconfig /etc/kubernetes/admin.conf get ns -o name | grep -c -E 'serendip|openchoreo|openbao|kgateway' || true)"
docker exec $N pkill -x serendipd || true
kind delete cluster --name $C >/dev/null 2>&1
say "the cluster deleted"
