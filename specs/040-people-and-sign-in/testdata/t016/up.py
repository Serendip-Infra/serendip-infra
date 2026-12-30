"""Spec 040 T016: a serendipd of its own on the throwaway cluster, for walk.mjs.

    python up.py WORKDIR        start; WORKDIR has serendipd.exe and kc, the cluster's kubeconfig
    python up.py WORKDIR stop   stop what it started

It keeps its store, a random API key and the process IDs in WORKDIR. ThunderID is
reached through a port-forward on 30180, since 30080 may be another cluster's.
"""
import os,sys,subprocess,secrets,json,time,urllib.request
S=os.path.abspath(sys.argv[1])
if sys.argv[2:]==["stop"]:
    f=json.load(open(os.path.join(S,"facts.json")))
    for k,n in (("pid","serendipd.exe"),("pf","kubectl.exe")):
        if n in subprocess.run(["tasklist","/FI","PID eq %s"%f.get(k)],capture_output=True,text=True).stdout:
            subprocess.run(["taskkill","/F","/PID",str(f[k])],capture_output=True); print("stopped",n)
    sys.exit()
f=os.path.join(S,"facts.json")
facts=json.load(open(f)) if os.path.exists(f) else {"key":secrets.token_hex(24)}
env={k:v for k,v in os.environ.items() if not k.startswith("SERENDIP_")}
env.update(SERENDIP_KUBECONFIG=S+"/kc",SERENDIP_DB_PATH=S+"/t016.db",SERENDIP_OPENBAO_CREDENTIALS_PATH=S+"/openbao.json",SERENDIP_ADDR="127.0.0.1:8098",SERENDIP_API_KEYS=facts["key"]+":t016")
fl=subprocess.DETACHED_PROCESS|subprocess.CREATE_NEW_PROCESS_GROUP
out=open(S+"/serendipd.log","ab")
p=subprocess.Popen([S+"/serendipd.exe"],cwd=S,env=env,stdin=subprocess.DEVNULL,stdout=out,stderr=out,creationflags=fl)
o2=open(S+"/pf.log","ab")
q=subprocess.Popen(["kubectl","--kubeconfig",S+"/kc","-n","serendip-identity","port-forward","svc/thunderid-service","30180:8090"],stdin=subprocess.DEVNULL,stdout=o2,stderr=o2,creationflags=fl)
facts.update(pid=p.pid,pf=q.pid); json.dump(facts,open(f,"w"))
t=time.time()
while time.time()-t<100:
    time.sleep(3)
    try:
        r=json.load(urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8098/v1/readiness",headers={"Authorization":"Bearer "+facts["key"]}),timeout=5))
        if r.get("identity",{}).get("ready"): print("identity ready after %d s"%(time.time()-t)); break
    except Exception as e: r=str(e)
else: print("not ready",str(r)[:600])
print(p.pid,q.pid)
