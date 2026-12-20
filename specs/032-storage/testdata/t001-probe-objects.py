import json,copy
N="openchoreo-control-plane"
def meta(n,ns=True): return {"name":n,**({"namespace":N} if ns else {}),"labels":{"t032":"probe"}}
def dump(n,o): json.dump(o,open(n,"w"),indent=1)
t=json.load(open("type-live.json")); spec=copy.deepcopy(t["spec"])
spec["environmentConfigs"]["openAPIV3Schema"]["properties"]["serendipVolumes"]={"type":"array","default":[],"items":{"type":"object","properties":{k:{"type":"string"} for k in("name","claimName","mountPath")}}}
d=[r for r in spec["resources"] if r["id"]=="deployment"][0]["template"]["spec"]
p=d["template"]["spec"]; c=p["containers"][0]
V="environmentConfigs.serendipVolumes"; ON="environmentConfigs.serendipIdentity.serviceAccount != \"\""
def widen(old,m):
    inner=old.strip()[2:-1]; head,rest=inner.split("?",1); on=rest.rsplit(": oc_omit()",1)[0].strip()
    return "${(%s || size(%s) > 0) ? (%s ? (%s) : dyn([])) + %s.map(v, dyn(%s)) : oc_omit()}"%(ON,V,ON,on,V,m)
c["volumeMounts"]=widen(c["volumeMounts"],'{"name": "vol-" + v.name, "mountPath": v.mountPath}')
p["volumes"]=widen(p["volumes"],'{"name": "vol-" + v.name, "persistentVolumeClaim": {"claimName": v.claimName}}')
d["strategy"]='${size(%s) > 0 ? dyn({"type": "Recreate", "rollingUpdate": null}) : oc_omit()}'%V
dump("type.json",{"apiVersion":t["apiVersion"],"kind":t["kind"],"metadata":meta("t032-service",False),"spec":spec})
own={"componentName":"t032-probe","projectName":"app-5a9fba377b"}; A="openchoreo.dev/v1alpha1"
wl={"container":{"image":"nginx:1.27-alpine"},"endpoints":{"http":{"port":80,"type":"HTTP","visibility":["project"]}}}
dump("comp.json",{"apiVersion":"v1","kind":"List","items":[
 {"apiVersion":A,"kind":"Component","metadata":meta("t032-probe"),"spec":{"autoDeploy":False,"componentType":{"kind":"ClusterComponentType","name":"deployment/t032-service"},"owner":{"projectName":"app-5a9fba377b"}}},
 {"apiVersion":A,"kind":"Workload","metadata":meta("t032-probe"),"spec":{**wl,"owner":own}}]})
live=json.load(open("release-live.json"))["spec"]
def rel(n,tn,s,w):
    ct=copy.deepcopy(live["componentType"]); ct["spec"]=s; ct["name"]=tn
    return {"apiVersion":A,"kind":"ComponentRelease","metadata":meta(n),"spec":{"owner":own,"componentType":ct,"workload":w}}
w2=copy.deepcopy(wl); w2["container"]["env"]=[{"key":"T032","value":"second"}]
nm=live["componentType"]["name"].replace("serendip-service","t032-service")
dump("rels.json",{"apiVersion":"v1","kind":"List","items":[rel("t032-base",live["componentType"]["name"],t["spec"],wl),rel("t032-new",nm,spec,wl),rel("t032-new2",nm,spec,w2)]})
def bind(r,v=None):
    s={"environment":"env-b7166194a9","owner":own,"releaseName":r,"state":"Active"}
    cfg={"resources":{"requests":{"cpu":"10m","memory":"16Mi"}}}
    if v: cfg["serendipVolumes"]=[{"name":"data","claimName":"t032-claim","mountPath":"/data"}]
    s["componentTypeEnvironmentConfigs"]=cfg
    return {"apiVersion":A,"kind":"ReleaseBinding","metadata":meta("t032-probe-env-b7166194a9"),"spec":s}
for n,a in {"b-base":("t032-base",),"b-new":("t032-new",),"b-vol":("t032-new",1),"b-vol2":("t032-new2",1)}.items(): dump(n+".json",bind(*a))
# variants of the strategy, as releases with their own type snapshot
def variant(n,strategy):
    s=copy.deepcopy(spec); [r for r in s["resources"] if r["id"]=="deployment"][0]["template"]["spec"]["strategy"]=strategy
    return [rel("t032-"+n,nm,s,wl),rel("t032-"+n+"-2",nm,s,w2)]
on="size(%s) > 0"%V
items=variant("n1",{"type":'${%s ? "Recreate" : oc_omit()}'%on,"rollingUpdate":"${%s ? dyn(null) : oc_omit()}"%on})
items+=variant("n2",'${%s ? dyn({"type": "Recreate"}) : oc_omit()}'%on)
dump("rels-v.json",{"apiVersion":"v1","kind":"List","items":items})
for v in("n1","n2"):
    dump("b-%s.json"%v,bind("t032-"+v)); dump("b-%s-vol.json"%v,bind("t032-"+v,1)); dump("b-%s-vol2.json"%v,bind("t032-"+v+"-2",1))
