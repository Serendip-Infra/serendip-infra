#!/bin/bash
# snap.sh LABEL: what the upgrade must not change, to snap-LABEL.txt. Metadata only. Spec 033 T019's, run
# from ~/t034: every workload's generation and pod template, every pod's uid, start and restarts, claims,
# and every Helm release's chart, status and the sha256 of its values and of its rendered manifest.
cd ~/t034; export KUBECONFIG=~/.kube/config PATH=$HOME/bin:$PATH; O=snap-$1.txt
{
echo "# $1 at $(date -u +%FT%TZ)"
echo "## Deployments, StatefulSets, DaemonSets: generation and pod template's hash"
kubectl get deploy,sts,ds -A -o json | python3 -c '
import hashlib, json, sys
for o in sorted(json.load(sys.stdin)["items"], key=lambda o: (o["kind"], o["metadata"]["namespace"], o["metadata"]["name"])):
    t = hashlib.sha256(json.dumps(o["spec"]["template"], sort_keys=True).encode()).hexdigest()[:12]
    print(o["kind"], o["metadata"]["namespace"] + "/" + o["metadata"]["name"], "gen=%s" % o["metadata"]["generation"], "template=" + t)'
echo "## pods: uid, start, restarts"
kubectl get pods -A --sort-by=.metadata.uid -o jsonpath='{range .items[*]}{.metadata.namespace}/{.metadata.name} {.metadata.uid} {.status.startTime} {.status.containerStatuses[*].restartCount}{"\n"}{end}'
echo "## claims"
kubectl get pvc -A -o jsonpath='{range .items[*]}{.metadata.namespace}/{.metadata.name} {.spec.volumeName} {.status.phase}{"\n"}{end}'
echo "## helm releases: chart, app version, status, values sha, manifest sha (revision listed apart)"
helm list -A -o json | python3 -c '
import json, sys
for r in sorted(json.load(sys.stdin), key=lambda r: (r["namespace"], r["name"])):
    print(r["namespace"], r["name"], r["chart"], r["app_version"], r["status"])' | while read ns name chart app status; do
  v=$(helm get values -n "$ns" "$name" -o json | sha256sum | cut -c1-12)
  m=$(helm get manifest -n "$ns" "$name" | sha256sum | cut -c1-12)
  echo "$ns/$name $chart $app $status values=$v manifest=$m"
done
echo "## helm revisions (expected to rise on each start)"
helm list -A | awk 'NR>1{print $2"/"$1, "rev="$3}'
echo "## the gateway's Service and listeners"
kubectl -n kgateway-system get svc serendip-external -o jsonpath='{.spec.type} {range .spec.ports[*]}{.port}:{.nodePort} {end}{"\n"}'
kubectl -n kgateway-system get gateway serendip-external -o jsonpath='{range .spec.listeners[*]}{.name} {.protocol} {.port} {.hostname}{"\n"}{end}'
} > $O
