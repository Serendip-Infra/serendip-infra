"""Spec 029 T018, criterion 13's first line: chat through the built-in runner.
python chat.py INC-n "question" """
import json, sys, time
ref, q = sys.argv[1], sys.argv[2]
sys.argv = [sys.argv[0], "noop"]
src = open("C:/Users/malit/.serendip-l480/t029/t018.py").read().replace("\nmain()\n", "\n")
ns = {}; exec(src, ns); call, incident = ns["call"], ns["incident"]
i = incident(ref)
st, c = call(f"/v1/incidents/{i}/conversations", "POST", {"title": "T018 built-in chat"})
cid = c["metadata"]["id"]
t0 = time.time()
st, a = call(f"/v1/incidents/{i}/conversations/{cid}/messages", "POST", {"text": q})
print("ask", st)
mid = a["answer"]["metadata"]["id"]
while True:
    _, m = call(f"/v1/incidents/{i}/conversations/{cid}/messages/{mid}")
    s = m.get("status") or {}
    if s.get("state") in ("done", "failed", "cancelled"): break
    time.sleep(2)
print(json.dumps({"conversation": cid, "answer": mid, "state": s.get("state"), "reason": s.get("reason"), "runner": s.get("runner"),
                  "seconds": round(time.time() - t0), "usage": s.get("usage"), "citations": s.get("citations")}, indent=1))
print("TEXT:", (m.get("spec") or {}).get("text") or s.get("text"))
