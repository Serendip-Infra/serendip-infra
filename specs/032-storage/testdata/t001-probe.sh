export KUBECONFIG=C:/Users/malit/.serendip-t018/t018.kubeconfig MSYS_NO_PATHCONV=1
N=openchoreo-control-plane; D=dp-openchoreo-co-app-5a9fba377-env-b7166194-ae9648e7
say(){ echo "[$(date -u +%T)] $*"; }
dep(){ kubectl -n $D get deploy -o name | grep t032-probe; }
# until_ SECONDS DESCRIPTION CMD...: waits for CMD to succeed, says so if it never does
until_(){ local s=$1 d=$2 e=$((SECONDS+$1)); shift 2; until "$@" >/dev/null 2>&1; do [ $SECONDS -ge $e ] && { say "NOT REACHED in ${s}s: $d"; return 1; }; sleep 1; done; say "reached: $d"; }
tmpl(){ kubectl -n $D get $(dep) -o json | python -I -c "import json,sys;d=json.load(sys.stdin);s=d['spec'];print('  gen',d['metadata']['generation'],'strategy',s['strategy'],'volumes',s['template']['spec'].get('volumes'))"; }
ready(){ [ "$(kubectl -n $D get $(dep) -o jsonpath='{.status.observedGeneration}/{.status.updatedReplicas}/{.status.readyReplicas}/{.status.replicas}')" = "$(kubectl -n $D get $(dep) -o jsonpath='{.metadata.generation}')/1/1/1" ]; }
strat(){ [ "$(kubectl -n $D get $(dep) -o jsonpath='{.spec.strategy.type}')" = "$1" ]; }
hasenv(){ kubectl -n $D exec $(dep) -- sh -c '[ "$T032" = second ]'; }
synced(){ [ "$(kubectl -n $N get renderedreleases.openchoreo.dev -o json | python -I -c "import json,sys;print(any('t032-probe' in r['metadata']['name'] for r in json.load(sys.stdin)['items']))")" = True ]; }
rendered(){ kubectl -n $N get renderedreleases.openchoreo.dev -o json | python -I -c "
import json,sys
for r in json.load(sys.stdin)['items']:
    if 't032-probe' in r['metadata']['name']:
        for x in r['spec'].get('resources',[]):
            o=x.get('object',x)
            if o.get('kind')=='Deployment': print(json.dumps(o['spec'],sort_keys=True))"; }
bindrel(){ [ "$(kubectl -n $N get releasebindings.openchoreo.dev t032-probe-env-b7166194a9 -o json | python -I -c "
import json,sys;b=json.load(sys.stdin);print(b['metadata']['generation']==min([c.get('observedGeneration',0) for c in b.get('status',{}).get('conditions',[])] or [0]))")" = True ]; }
why(){ kubectl -n $N get renderedreleases.openchoreo.dev -o json | python -I -c "
import json,sys
for r in json.load(sys.stdin)['items']:
    if 't032-probe' in r['metadata']['name']:
        for c in r.get('status',{}).get('conditions',[]): print('  rendered:',c['type'],c['status'],c.get('reason'),c.get('message','')[:400])"
 kubectl -n $N get releasebindings.openchoreo.dev t032-probe-env-b7166194a9 -o json | python -I -c "
import json,sys
for c in json.load(sys.stdin).get('status',{}).get('conditions',[]): print('  binding:',c['type'],c['status'],c.get('reason'),c.get('message','')[:300])"; }
fileis(){ [ "$(kubectl -n $D exec $(dep) -- cat /data/f 2>/dev/null)" = kept ]; }
gone(){ [ -z "$(dep)" ]; }
pod(){ kubectl -n $D get pods -o name | grep t032-probe | head -1; }
podnew(){ local p=$(pod); [ -n "$p" ] && [ "$p" != "$OLD" ] && kubectl -n $D get $p -o jsonpath='{.status.containerStatuses[0].ready}' | grep -q true; }
cond(){ kubectl -n $N get releasebindings.openchoreo.dev t032-probe-env-b7166194a9 -o json | python -I -c "
import json,sys
b=json.load(sys.stdin);c={x['type']:x for x in b.get('status',{}).get('conditions',[])}.get('ResourcesReady',{})
print(c.get('reason','')+'|'+c.get('message','')[:330] if c.get('observedGeneration')==b['metadata']['generation'] else 'stale|')"; }
# settles as soon as the strategy is as wanted, or the platform refuses this generation
settle(){ local e=$((SECONDS+60)) c; while [ $SECONDS -lt $e ]; do strat $1 && { say "strategy $1"; return 0; }; c=$(cond); case "$c" in ResourceApplyFailed*) say "REFUSED: $c"; return 1;; esac; sleep 1; done; say "neither in 60s: $c"; return 2; }
. ./probe.sh
kubectl apply -f type.json -f comp.json -f rels.json | sed 's/^/  /'
kubectl -n $D apply -f - <<Y
{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"name":"t032-claim","labels":{"t032":"probe"}},"spec":{"accessModes":["ReadWriteOnce"],"storageClassName":"standard","resources":{"requests":{"storage":"64Mi"}}}}
Y
say "A: today's type"; kubectl apply -f b-base.json; until_ 60 "deployment exists" dep || { why; exit 1; }; until_ 120 "ready on base" ready || { why; exit 1; }
tmpl; rendered > r-base.json
say "B: new type, no volume"; kubectl apply -f b-new.json; until_ 60 "binding observed" bindrel; until_ 20 "still ready" ready; rendered > r-new.json
[ -s r-base.json ] && cmp r-base.json r-new.json && say "rendered Deployment BYTE-IDENTICAL ($(wc -c < r-base.json) bytes)"; tmpl
say "C: volume on a running RollingUpdate Deployment"; kubectl -n $D get pvc t032-claim --no-headers; kubectl apply -f b-vol.json
until_ 90 "strategy Recreate" strat Recreate || { why; tmpl; }; until_ 90 "ready with volume" ready || why; tmpl; kubectl -n $D get pvc t032-claim --no-headers
kubectl -n $D exec $(dep) -- sh -c 'echo kept > /data/f && sync && cat /data/f && mount | grep " /data "'
say "done"
. ./probe.sh
fileis(){ [ "$(kubectl -n $D exec $(dep) -- cat /data/f 2>/dev/null)" = kept ]; }
gone(){ [ -z "$(dep)" ]; }
pod(){ kubectl -n $D get pods -o name | grep t032-probe | head -1; }
podnew(){ local p=$(pod); [ -n "$p" ] && [ "$p" != "$OLD" ] && kubectl -n $D get $p -o jsonpath='{.status.containerStatuses[0].ready}' | grep -q true; }
kubectl -n $N delete releasebindings.openchoreo.dev t032-probe-env-b7166194a9 --timeout=60s; until_ 60 "old deployment gone" gone || exit 1
kubectl -n $N delete componentreleases.openchoreo.dev -l t032=probe --timeout=60s
kubectl apply -f type.json -f rels.json | sed 's/^/  /'
say "A/B: new type, no volume"; kubectl apply -f b-new.json; until_ 60 "deployment exists" dep || { why; exit 1; }; until_ 90 "ready" ready || exit 1; tmpl
say "C: attach a volume to the running app"; kubectl apply -f b-vol.json; until_ 60 "strategy Recreate" strat Recreate || { why; exit 1; }
until_ 90 "ready with volume" ready || { why; exit 1; }; tmpl; kubectl -n $D get pvc t032-claim --no-headers
kubectl -n $D exec $(dep) -- sh -c 'echo kept > /data/f && sync && ls -ld /data'; until_ 5 "file written" fileis || exit 1
say "D1: pod restart"; OLD=$(pod); kubectl -n $D delete $OLD --wait=false; until_ 90 "a new pod is ready" podnew; until_ 10 "file kept" fileis
say "D2: new release"; OLD=$(pod); kubectl apply -f b-vol2.json; until_ 90 "new env in the pod" hasenv; until_ 10 "file kept" fileis
kubectl -n $D get events --field-selector involvedObject.kind=Pod --sort-by=.lastTimestamp -o custom-columns=T:.lastTimestamp,R:.reason,O:.involvedObject.name | grep t032 | tail -8
say "E: remove the volume from the running app"; kubectl apply -f b-new.json; until_ 60 "strategy RollingUpdate" strat RollingUpdate || why; until_ 90 "ready" ready; tmpl; kubectl -n $D get pvc t032-claim --no-headers
say "F: undeploy, then deploy again"; kubectl apply -f b-vol.json; until_ 90 "Recreate again" strat Recreate; until_ 90 "ready" ready; until_ 10 "file kept" fileis
kubectl -n $N delete releasebindings.openchoreo.dev t032-probe-env-b7166194a9 --timeout=60s; until_ 90 "deployment gone" gone; kubectl -n $D get pvc t032-claim --no-headers
kubectl apply -f b-vol.json; until_ 60 "deployment exists" dep; until_ 90 "ready" ready; until_ 10 "file kept after the undeploy" fileis
kubectl get pv -o json | python -I -c "
import json,sys
for p in json.load(sys.stdin)['items']:
    if p['spec'].get('claimRef',{}).get('name')=='t032-claim': print('  pv',p['metadata']['name'],'hostPath' if 'hostPath' in p['spec'] else 'local',p['spec']['persistentVolumeReclaimPolicy'],json.dumps(p['spec'].get('nodeAffinity',{}).get('required'))[:200])"
say done
. ./probe.sh
cond(){ kubectl -n $N get releasebindings.openchoreo.dev t032-probe-env-b7166194a9 -o json | python -I -c "
import json,sys
b=json.load(sys.stdin);c={x['type']:x for x in b.get('status',{}).get('conditions',[])}.get('ResourcesReady',{})
print(c.get('reason','')+'|'+c.get('message','')[:330] if c.get('observedGeneration')==b['metadata']['generation'] else 'stale|')"; }
# settles as soon as the strategy is as wanted, or the platform refuses this generation
settle(){ local e=$((SECONDS+60)) c; while [ $SECONDS -lt $e ]; do strat $1 && { say "strategy $1"; return 0; }; c=$(cond); case "$c" in ResourceApplyFailed*) say "REFUSED: $c"; return 1;; esac; sleep 1; done; say "neither in 60s: $c"; return 2; }
kubectl apply -f rels-v.json | sed 's/^/  /'
say "API check: server-side apply with a JSON null, on a scratch Deployment"
S='{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"t032-scratch","labels":{"t032":"probe"}},"spec":{"replicas":0,"selector":{"matchLabels":{"t":"s"}},"template":{"metadata":{"labels":{"t":"s"}},"spec":{"containers":[{"name":"m","image":"nginx:1.27-alpine"}]}}%s}}'
printf "$S" '' | kubectl -n $D apply --server-side --field-manager t032 -f - ; printf "$S" ',"strategy":{"type":"Recreate","rollingUpdate":null}' | kubectl -n $D apply --server-side --field-manager t032 -f - ; kubectl -n $D get deploy t032-scratch -o jsonpath='{.spec.strategy}{"\n"}'; kubectl -n $D delete deploy t032-scratch
say "n1: field-level null"; kubectl apply -f b-n1.json; until_ 60 "ready" ready; tmpl; rendered > r-n1.json; cmp r-base.json r-n1.json && say "n1 byte-identical without volumes"
kubectl apply -f b-n1-vol.json; settle Recreate; N1=$?
if [ $N1 = 0 ]; then until_ 90 "ready" ready; tmpl; fi
say "n2: the provider patches the strategy first"; kubectl apply -f b-n2.json; settle RollingUpdate; until_ 60 "ready" ready; rendered > r-n2.json; cmp r-base.json r-n2.json && say "n2 byte-identical without volumes"; tmpl
kubectl -n $D patch $(dep) --type=merge --field-manager=serendip -p '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'; OLD=$(kubectl -n $D get pods -o name | grep t032-probe)
kubectl apply -f b-n2-vol.json; until_ 60 "volume in the template" sh -c "kubectl -n $D get $(dep) -o json | grep -q t032-claim" || cond; until_ 90 "ready" ready; cond; tmpl
say done
. ./probe.sh; . ./helpers.sh
set_strategy(){ kubectl -n $D patch $(dep) --type=merge --field-manager=serendip -p "$1"; }
kubectl -n $D get pvc t032-claim --no-headers; kubectl -n $D exec $(dep) -- sh -c 'echo kept > /data/f && sync'; until_ 10 "file written" fileis || exit 1
say "D1: pod restart"; OLD=$(pod); kubectl -n $D delete $OLD --wait=false; until_ 90 "a new pod is ready" podnew; until_ 10 "file kept" fileis
say "D2: new release, watching for two pods at once"
( e=$((SECONDS+25)); while [ $SECONDS -lt $e ]; do kubectl -n $D get pods -o json | python -I -c "
import json,sys
r=[p['metadata']['name'][-5:] for p in json.load(sys.stdin)['items'] if 't032-probe' in p['metadata']['name'] and any('running' in c.get('state',{}) for c in p.get('status',{}).get('containerStatuses',[]))]
print(len(r),r)"; done ) > pods-d2.txt & W=$!
kubectl apply -f b-n2-vol2.json; until_ 90 "new env in the pod" hasenv; until_ 10 "file kept" fileis; wait $W; echo "  running-pod counts seen:"; sort pods-d2.txt | uniq -c | sed 's/^/  /'
say "E: remove the volume from the running app"; kubectl apply -f b-n2.json; until_ 60 "volume gone from the template" sh -c "! kubectl -n $D get $(dep) -o json | grep -q t032-claim"; until_ 90 "ready" ready; tmpl
set_strategy '{"spec":{"strategy":{"type":"RollingUpdate"}}}'; until_ 30 "ready" ready; tmpl; kubectl -n $D get pvc t032-claim --no-headers
say "F: attach again, undeploy, deploy from nothing with the volume"
set_strategy '{"spec":{"strategy":{"type":"Recreate","rollingUpdate":null}}}'; kubectl apply -f b-n2-vol.json; until_ 60 "volume in the template" sh -c "kubectl -n $D get $(dep) -o json | grep -q t032-claim"; until_ 90 ready ready; until_ 10 "file kept" fileis
kubectl -n $N delete releasebindings.openchoreo.dev t032-probe-env-b7166194a9 --timeout=60s; until_ 90 "deployment gone" gone; kubectl -n $D get pvc t032-claim --no-headers
kubectl apply -f b-n2-vol.json; until_ 60 "deployment exists" dep; until_ 90 "ready" ready; tmpl; until_ 10 "file kept after the undeploy" fileis
kubectl get pv -o json | python -I -c "
import json,sys
for p in json.load(sys.stdin)['items']:
    if p['spec'].get('claimRef',{}).get('name')=='t032-claim': print('  pv',p['metadata']['name'],'hostPath' if 'hostPath' in p['spec'] else 'local',p['spec']['persistentVolumeReclaimPolicy'],json.dumps(p['spec'].get('nodeAffinity',{}).get('required'))[:200])"
say done
