"""Spec 029 T018, criterion 10: one built-in run per failure case.
python fail.py CASE URL TIMEOUT_MIN INC-n   (connection pointed at URL first)"""
import json, subprocess, sys, time
case, url, tmo, ref = sys.argv[1:5]
sys.argv = [sys.argv[0], "noop"]
src = open("C:/Users/malit/.serendip-l480/t029/t018.py").read().replace("\nmain()\n", "\n")
ns = {}; exec(src, ns); call, incident = ns["call"], ns["incident"]
sid = ns["key_secret"]()
st, got = call("/v1/ai/connection", "PUT", {"spec": {"enabled": True, "baseURL": url, "model": "gemma-4-e4b", "apiKeySecret": sid, "contextTokens": 16384, "timeoutMinutes": int(tmo)}})
print("connection", st, url, "timeout", tmo)
i = incident(ref)
t0 = time.time()
st, d = call(f"/v1/incidents/{i}/investigations", "POST", {"runner": "builtIn"})
rid = d["metadata"]["id"]
while True:
    _, d = call(f"/v1/incidents/{i}/investigations/{rid}")
    s = d["status"]
    if s.get("state") in ("succeeded", "failed", "cancelled"): break
    time.sleep(2)
print(json.dumps({"case": case, "run": rid, "state": s.get("state"), "reason": s.get("reason"), "message": s.get("message"),
                  "startedAt": s.get("startedAt"), "finishedAt": s.get("finishedAt"), "waited_s": round(time.time() - t0)}, indent=1))
