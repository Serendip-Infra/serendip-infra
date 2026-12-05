"""Spec 029 T018 on the L480: API helper (desktop side, through ssh -L 18088).

  python t018.py call METHOD PATH [JSON]     one API call as `verifier`
  python t018.py connect URL [TIMEOUT_MIN]   point the built-in connection at URL
  python t018.py start INC-n|ID [access]     start an on-demand investigation (builtIn)
  python t018.py wait INCIDENT INV           wait for a run to end; print its summary
"""
import json
import sys
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:18088"
KEYS = dict(l.strip().split("=", 1) for l in open("C:/Users/malit/.serendip-l480/t029/keys.env") if "=" in l)


def call(path, method="GET", body=None, key="verifier"):
    req = urllib.request.Request(BASE + path, method=method,
                                 data=json.dumps(body).encode() if body is not None else None,
                                 headers={"Authorization": "Bearer " + KEYS[key], "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=120) as r:
            return r.status, json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(errors="replace")


def items(got):
    return got if isinstance(got, list) else (got.get("items") or [])


def incident(ref):
    if not ref.upper().startswith("INC-"):
        return ref
    n = int(ref[4:])
    _, got = call("/v1/incidents?limit=500")
    for it in items(got):
        if (it.get("status") or {}).get("number") == n:
            return it["metadata"]["id"]
    sys.exit("no " + ref)


def key_secret():
    _, got = call("/v1/projects")
    pid = next(p["metadata"]["id"] for p in items(got) if p["metadata"]["name"] == "t029")
    _, got = call("/v1/secrets")
    sid = next((s["metadata"]["id"] for s in items(got) if s["metadata"]["name"] == "t029-ai-endpoint"), None)
    if not sid:
        st, got = call("/v1/secrets", "POST", {"metadata": {"name": "t029-ai-endpoint", "ownerRefs": [{"kind": "Project", "id": pid}]},
                                                "spec": {"path": "t029/ai-endpoint"}})
        assert st in (200, 201), got
        sid = got["metadata"]["id"]
    key = open("D:/t029/gpu-key.txt").read().strip()
    st, got = call(f"/v1/secrets/{sid}/value", "POST", {"data": {"apiKey": key}})
    assert st in (200, 201, 204), got
    return sid


def main():
    a = sys.argv[1:]
    if a[0] == "call":
        st, got = call(a[2], a[1], json.loads(a[3]) if len(a) > 3 else None)
        print(st)
        print(json.dumps(got, indent=1) if not isinstance(got, str) else got)
    elif a[0] == "connect":
        sid = key_secret()
        spec = {"enabled": True, "baseURL": a[1], "model": "gemma-4-e4b", "apiKeySecret": sid,
                "contextTokens": 16384, "timeoutMinutes": int(a[2]) if len(a) > 2 else 30}
        st, got = call("/v1/ai/connection", "PUT", {"spec": spec})
        print(st, json.dumps(got.get("spec") if isinstance(got, dict) else got))
    elif a[0] == "start":
        iid = incident(a[1])
        body = {"runner": "builtIn"}
        if len(a) > 2:
            body["access"] = a[2]
        st, got = call(f"/v1/incidents/{iid}/investigations", "POST", body)
        print(st, iid, got["metadata"]["id"] if isinstance(got, dict) else got)
    elif a[0] == "wait":
        t0 = time.time()
        while True:
            _, got = call(f"/v1/incidents/{a[1]}/investigations/{a[2]}")
            s = got.get("status") or {}
            if s.get("state") in ("succeeded", "failed", "cancelled"):
                break
            time.sleep(5)
        print(json.dumps({k: s.get(k) for k in ("state", "reason", "message", "startedAt", "finishedAt", "usage",
                                                 "needsClusterAccess")}, indent=1))
        print("waited %.0fs" % (time.time() - t0))


main()
