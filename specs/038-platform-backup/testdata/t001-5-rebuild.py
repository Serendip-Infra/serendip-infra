import json, time, urllib.request, os, subprocess
K=os.environ["SERENDIP_API_KEY"]; B="http://localhost:8098/v1"
def call(m,p,b=None):
    r=urllib.request.Request(B+p,method=m,data=None if b is None else json.dumps(b).encode(),headers={"Authorization":"Bearer "+K,"Content-Type":"application/json"})
    try: return json.load(urllib.request.urlopen(r,timeout=20))
    except urllib.error.HTTPError as e: raise SystemExit("%s %s: %d %s"%(m,p,e.code,e.read().decode()))
def log(*a):
    l=time.strftime("%H:%M:%S ")+" ".join(map(str,a)); print(l,flush=True); open("D:/t038/comeback.log","a",encoding="utf-8",newline="\n").write(l+"\n")
f=json.load(open("D:/t038/facts.json"))["apps"]["source"]; c=f["component"]
bs=call("GET","/components/%s/builds"%c); bs=bs if isinstance(bs,list) else bs.get("items",bs)
old=bs[-1]; assert len(bs)==2 and old["metadata"]["id"].startswith("01a293bf"),[x["metadata"]["id"] for x in bs]; commit=old["status"]["commit"]; log("rebuild: the old build:",old["metadata"]["id"],old["status"].get("phase"),"commit",commit[:12],"image",old["status"].get("image"))
d0=call("GET","/deployments/"+f["deployment"])["status"].get("release")
n=bs[0]; import datetime; t=datetime.datetime.fromisoformat(n["metadata"]["createdAt"][:19]+"+00:00").timestamp()
while time.time()-t<600:
    b=call("GET","/builds/"+n["metadata"]["id"])
    if b["status"].get("image") or b["status"].get("phase") in("Failed","Succeeded"): break
    time.sleep(3)
log("rebuild: the same commit again:",b["status"].get("phase"),"image",b["status"].get("image"),"in %d s; same tag: %s"%(time.time()-t,b["status"].get("image")==old["status"].get("image")))
while time.time()-t<1200:
    d=call("GET","/deployments/"+f["deployment"])["status"]; r=next(x for x in d["conditions"] if x["type"]=="Ready")
    if r["status"]=="True": break
    time.sleep(3)
log("rebuild: the app is",r["status"],r["reason"],"%d s after asking; its release is unchanged: %s"%(time.time()-t,d.get("release")==d0))
