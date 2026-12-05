"""Spec 029 T018: score the seeded faults with the built-in runner.
python faults.py INC-n ...   start (stored), wait, continue with cluster access
if the run asks for it; print each run's result, causes, time and tokens."""
import json, sys, time
sys.argv, refs = [sys.argv[0], "noop"], sys.argv[1:]
src = open("C:/Users/malit/.serendip-l480/t029/t018.py").read().replace("\nmain()\n", "\n")
ns = {}; exec(src, ns); call, incident = ns["call"], ns["incident"]

def wait(i, r):
    while True:
        _, d = call(f"/v1/incidents/{i}/investigations/{r}")
        if d["status"].get("state") in ("succeeded", "failed", "cancelled"):
            return d
        time.sleep(5)

def show(ref, d):
    s = d["status"]; rep = s.get("report") or {}
    t = "?"
    if s.get("startedAt") and s.get("finishedAt"):
        from datetime import datetime
        f = lambda x: datetime.fromisoformat(x[:26].rstrip("Z") if len(x) > 26 else x.rstrip("Z"))
        t = "%.0fs" % (f(s["finishedAt"]) - f(s["startedAt"])).total_seconds()
    print(f"== {ref} run {d['metadata']['id']} access={d['spec'].get('access','stored')} state={s.get('state')} reason={s.get('reason')} time={t} usage={s.get('usage')} needsCluster={s.get('needsClusterAccess')}")
    print("   reads:", [(p["n"], p["operation"], p.get("status")) for p in s.get("path") or []])
    print("   result:", rep.get("result"), rep.get("outcome"), "|", rep.get("summary"))
    for c in rep.get("rootCauses") or []:
        print("   cause:", c.get("confidence"), c.get("statement"), [f.get("read") for f in c.get("findings") or []])
    for r in rep.get("recommendations") or []:
        print("   rec:", r.get("title"), "| action:", (r.get("action") or {}).get("operation"))
    if s.get("problems"): print("   problems:", s["problems"])
    if s.get("message"): print("   message:", s["message"])
    sys.stdout.flush()

for ref in refs:
    i = incident(ref)
    st, d = call(f"/v1/incidents/{i}/investigations", "POST", {"runner": "builtIn"})
    if st != 201: print(ref, st, d); continue
    d = wait(i, d["metadata"]["id"]); show(ref, d)
    if d["status"].get("needsClusterAccess"):
        st, c = call(f"/v1/incidents/{i}/investigations/{d['metadata']['id']}/access", "POST", {"level": "cluster"})
        d = wait(i, c["metadata"]["id"]); show(ref + " (cluster)", d)
