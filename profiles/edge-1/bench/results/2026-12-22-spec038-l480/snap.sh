#!/bin/bash
# snap.sh LABEL: what the upgrade must not change (spec 032 T018's, as it was), to snap-LABEL.txt. Metadata only.
cd ~/t019; export KUBECONFIG=~/.kube/config; O=snap-$1.txt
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
} > $O
