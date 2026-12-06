#!/usr/bin/env python3
"""Spec 030 T025, criterion 23 live on the L480: deploy outcomes.

Creates the throwaway Project t030l (Environment t030l-dev, Application
t030l-app, Components good / bad / slow) with the insights deploy deadline
at 1 minute, runs the five cases, prints the delivery records, and resets
the deadline to its default. The Project is left for a look, then deleted
by hand (cascade).

  good   nginx:1.27, port named        -> ready
  bad    nginx:t030-no-such-tag        -> failed before the deadline
  slow   nginx:1.27, port with no name -> past the deadline, fixed -> lateReady
  good   two env redeploys 1 s apart   -> the first superseded
  bad    image fixed, then redeployed  -> the failed record keeps failedAt,
                                          gains supersededAt
"""
import json
import os
import sys
import time
import urllib.error
import urllib.request

BASE = "http://127.0.0.1:8088"
KEYS = dict(
    reversed(kv.split(":", 1))
    for kv in open(os.path.expanduser("~/t030/service-keys.env")).read().strip().split("=", 1)[1].split(",")
)
TOKEN = KEYS["t030-verifier"]


def api(method, path, body=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(BASE + path, data=data, method=method,
                                 headers={"Authorization": "Bearer " + TOKEN, "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            raw = r.read()
            return r.status, (json.loads(raw) if raw else None)
    except urllib.error.HTTPError as e:
        raw = e.read()
        return e.code, (json.loads(raw) if raw else None)


def must(method, path, body=None):
    code, out = api(method, path, body)
    if code >= 300:
        sys.exit(f"{method} {path}: {code} {out}")
    return out


def log(msg):
    print(time.strftime("%H:%M:%S", time.gmtime()) + "Z " + msg, flush=True)


def owned(kind, id_):
    return [{"kind": kind, "id": id_}]


def create(path, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = owner
    out = must("POST", path, {"metadata": meta, "spec": spec or {}})
    log(f"created {path} {name} {out['metadata']['id']}")
    return out


def put(path, obj):
    return must("PUT", path, {"metadata": obj["metadata"], "spec": obj["spec"]})


def settings(minutes):
    s = must("GET", "/v1/insights/settings")
    spec = dict(s["spec"])
    spec["deployReadyMinutes"] = minutes
    must("PUT", "/v1/insights/settings", {"metadata": s["metadata"], "spec": spec})
    log(f"deploy deadline set to {minutes} min")


def records(app):
    out = must("GET", f"/v1/deliveries?application={app}")
    return out.get("records", out) if isinstance(out, dict) else out


def show(app, names):
    for r in sorted(records(app), key=lambda r: r["requestedAt"]):
        comp = r["component"]["name"] if isinstance(r.get("component"), dict) else r.get("component")
        times = {k: r[k] for k in ("requestedAt", "readyAt", "deadlineAt", "failedAt", "supersededAt") if r.get(k)}
        print(f"  {names.get(r['deployment'], r['deployment'])[:10]:10} {comp:5} {r['kind']:10} {r['outcome']:11} {json.dumps(times)}", flush=True)


def wait_outcome(app, dep, want, timeout):
    end = time.time() + timeout
    while time.time() < end:
        mine = [r for r in records(app) if r["deployment"] == dep]
        if mine and max(mine, key=lambda r: r["requestedAt"])["outcome"] in want:
            return max(mine, key=lambda r: r["requestedAt"])
        time.sleep(3)
    return None


def main():
    settings(1)
    proj = create("/v1/projects", "t030l")
    pid = proj["metadata"]["id"]
    env = create("/v1/environments", "t030l-dev", owned("Project", pid))
    app = create("/v1/applications", "t030l-app", owned("Project", pid))
    aid, eid = app["metadata"]["id"], env["metadata"]["id"]
    good = create("/v1/components", "good", owned("Application", aid), {"image": "nginx:1.27", "ports": [{"name": "http", "port": 80}]})
    bad = create("/v1/components", "bad", owned("Application", aid), {"image": "nginx:t030-no-such-tag", "ports": [{"name": "http", "port": 80}]})
    slow = create("/v1/components", "slow", owned("Application", aid), {"image": "nginx:1.27", "ports": [{"name": "", "port": 80}]})
    deps = {}
    for c in (good, bad, slow):
        d = create("/v1/deployments", "t030l-" + c["metadata"]["name"], owned("Environment", eid), {"component": c["metadata"]["id"]})
        deps[c["metadata"]["name"]] = d
    names = {d["metadata"]["id"]: n for n, d in deps.items()}
    json.dump({"project": pid, "application": aid, "environment": eid,
               "deployments": {n: d["metadata"]["id"] for n, d in deps.items()}},
              open(os.path.expanduser("~/t030/c23-ids.json"), "w"), indent=1)

    log("case 1-3: good, bad, slow deployed; waiting")
    r = wait_outcome(aid, deps["good"]["metadata"]["id"], ("ready",), 180)
    log(f"good: {r and r['outcome']}")
    r = wait_outcome(aid, deps["bad"]["metadata"]["id"], ("failed",), 120)
    log(f"bad: {r and r['outcome']}")
    r = wait_outcome(aid, deps["slow"]["metadata"]["id"], ("timedOut",), 150)
    log(f"slow: {r and r['outcome']} (past the deadline); fixing its port name")
    s = must("GET", f"/v1/components/{slow['metadata']['id']}")
    s["spec"]["ports"][0]["name"] = "http"
    put(f"/v1/components/{slow['metadata']['id']}", s)
    r = wait_outcome(aid, deps["slow"]["metadata"]["id"], ("lateReady",), 240)
    log(f"slow after the fix: {r and r['outcome']}")

    log("case 4: two env redeploys of good, 1 s apart")
    for v in ("1", "2"):
        d = must("GET", f"/v1/deployments/{deps['good']['metadata']['id']}")
        d["spec"].setdefault("overrides", {}).setdefault("env", {})["T030_REDEPLOY"] = v
        put(f"/v1/deployments/{deps['good']['metadata']['id']}", d)
        time.sleep(1)
    wait_outcome(aid, deps["good"]["metadata"]["id"], ("ready",), 180)

    log("case 5: bad's image fixed, then redeployed")
    b = must("GET", f"/v1/components/{bad['metadata']['id']}")
    b["spec"]["image"] = "nginx:1.27"
    put(f"/v1/components/{bad['metadata']['id']}", b)
    d = must("GET", f"/v1/deployments/{deps['bad']['metadata']['id']}")
    d["spec"].setdefault("overrides", {}).setdefault("env", {})["T030_REDEPLOY"] = "1"
    put(f"/v1/deployments/{deps['bad']['metadata']['id']}", d)
    r = wait_outcome(aid, deps["bad"]["metadata"]["id"], ("ready",), 180)
    log(f"bad after the fix: {r and r['outcome']}")

    settings(15)
    log("records:")
    show(aid, names)


if __name__ == "__main__":
    try:
        main()
    finally:
        # The deadline never stays at 1 minute, whatever happened.
        s = must("GET", "/v1/insights/settings")
        if s["spec"].get("deployReadyMinutes") != 15:
            settings(15)
