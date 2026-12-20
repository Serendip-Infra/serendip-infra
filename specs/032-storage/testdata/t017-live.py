"""Spec 032 T017 live on three Google Cloud VMs: criterion 18.

    python3 t017-live.py PHASE...     (on the primary, in ~/t002)

Phases, in order: install, apps, drain, remove, rejoined, dead, last, end.
`install` prepares the nodes with the topology plan (T016), never by hand.
Between `remove` and `rejoined` the removed machine joins again under its old
name. `dead` powers a machine off. It needs ./s (the CLI as the
installation's Owner), the image t015-writer:1 on every node, and ledger.py
(a second copy on port 9100, for the app whose volume is left unattached).
"""
import json, os, subprocess, sys, time

PKG, NS, GIB = "replicatedstorage", "longhorn-system", 1 << 30
STATE = json.load(open("state.json")) if os.path.exists("state.json") else {}
HOST = subprocess.run(["hostname"], capture_output=True, text=True).stdout.strip()


def run(*args, ok=True):
    r = subprocess.run(args, capture_output=True, text=True, errors="replace")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:8]), r.stdout[-2000:], r.stderr[-2000:]))
    return r


def s(*args, ok=True):
    return run("./s", *args, ok=ok)


def get(*args):
    r = s(*args, "--json", ok=False)
    return json.loads(r.stdout) if r.returncode == 0 else None


def kube(*args, ok=True):
    return run("sudo", "k3s", "kubectl", *args, ok=ok).stdout


def items(*args):
    out = kube("get", *args, "-o", "json", ok=False)
    return json.loads(out)["items"] if out else []


def say(text):
    line = time.strftime("%H:%M:%S ", time.gmtime()) + str(text)
    print(line, flush=True)
    open("live.log", "a").write(line + "\n")


def check(what, good, detail=""):
    say(("PASS " if good else "FAIL ") + what + ("  %s" % (detail,) if detail != "" else ""))
    if not good:
        raise SystemExit(1)


def until(what, f, limit=300, every=2):
    start = time.time()
    while time.time() - start < limit:
        v = f()
        if v:
            return v
        time.sleep(every)
    check("NOT REACHED in %d s: %s" % (limit, what), False)


def keep(**kw):
    STATE.update(kw)
    json.dump(STATE, open("state.json", "w"))


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    json.dump({"metadata": meta, "spec": spec or {}}, open("doc.json", "w"))
    return json.loads(s(kind, "create", "--file", "doc.json", "--json").stdout)["metadata"]["id"]


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def short(n):
    return n.split(".")[0]


def node(machine):
    """The Node of a machine, the newest if it joined twice."""
    ns = [n for n in get("node", "list") if short(n["metadata"]["name"]) == short(machine) and n["status"].get("phase") not in ("Removed", "Rejected")]
    return ns[0] if ns else None


def ledger(app):
    f = "ledger.jsonl" if app == "orders" else "ledger2.jsonl"
    return [json.loads(l) for l in open(f).read().splitlines()] if os.path.exists(f) else []


def acked(app):
    return max([e.get("seq", 0) for e in ledger(app)] or [0])


def starts(app):
    return [e for e in ledger(app) if e["event"] == "start"]


def volume(app):
    return next((v for v in get("volumes", "list") if v["spec"].get("component") == STATE[app]["component"]), None)


def copies(app):
    v = volume(app)
    p = v["status"].get("protection") or {}
    return p.get("copies"), p.get("wanted"), [short(n) for n in v["status"].get("nodes") or []]


def pod(app):
    for p in items("pods", "-A"):
        claims = [v.get("persistentVolumeClaim", {}).get("claimName") for v in p["spec"].get("volumes", [])]
        if STATE[app].get("claim") in claims and "deletionTimestamp" not in p["metadata"] and p["status"]["phase"] == "Running":
            return p["metadata"]["namespace"], p["metadata"]["name"], p["spec"]["nodeName"]


def replicas(machine):
    return [r["metadata"]["name"] for r in items("replicas.longhorn.io", "-n", NS) if r["spec"].get("nodeID") == machine]


def record(machine):
    return next((n for n in items("nodes.longhorn.io", "-n", NS) if n["metadata"]["name"] == machine), None)


def watch(machine, kind, done, limit):
    """Says each change of a Node's condition until done(node) or the limit."""
    nid, seen, start = node(machine)["metadata"]["id"], None, time.time()
    while time.time() - start < limit:
        n = get("node", "get", nid)
        c = cond(n, kind)
        now = (n["status"]["phase"], c.get("reason"), c.get("message"))
        if now != seen:
            say("  %3d s %s" % (time.time() - start, " | ".join(str(x) for x in now)))
            seen = now
        if done(n, c):
            return n, c, time.time() - start
        time.sleep(3)
    check("%s of %s ended" % (kind, short(machine)), False)


def drained(machine, limit=1500):
    s("node", "drain", node(machine)["metadata"]["id"])
    until("the drain started", lambda: node(machine)["status"]["phase"] == "Draining" or cond(node(machine), "Drained").get("reason") == "CopiesRemain", 60, 1)
    return watch(machine, "Drained", lambda n, c: n["status"]["phase"] == "Joined", limit)


def removed(machine, *ack, limit=1800):
    nid = node(machine)["metadata"]["id"]
    s("node", "remove", nid, *[x for a in ack for x in ("--acknowledgeVolumes", a)])
    seen, start = None, time.time()
    while time.time() - start < limit:
        n = get("node", "get", nid)
        c = cond(n, "Removed")
        if c.get("message") != seen:
            seen = c.get("message")
            say("  %3d s %s | %s" % (time.time() - start, n["status"]["phase"], seen))
        if n["status"]["phase"] == "Removed" or c.get("reason") in ("RemoveFailed", "RemoveRefused"):
            return n, c, time.time() - start
        time.sleep(3)
    check("the removal of %s ended" % short(machine), False)


def whole(app, n=2, limit=900):
    until("%s has %d whole copies" % (app, n), lambda: copies(app)[0] == n, limit)


def intact(app, was_on, before):
    """The app saves records now, after it moved if it was on that machine, and no start found one missing."""
    if was_on:
        until(app + " started again elsewhere", lambda: len(starts(app)) > before, 600)
    n = acked(app)
    until(app + " writes on", lambda: acked(app) > n + 50, 300)
    check("%s has every record it was told was saved" % app, all(e["verdict"] == "ok" and not e["bad"] for e in starts(app)),
          "%d records, %d starts, the last found %d of %d" % (acked(app), len(starts(app)), starts(app)[-1]["last"], starts(app)[-1]["acked"]))


def install():
    check("three nodes are ready", sum(cond(n).get("status") == "True" for n in items("nodes")) == 3)
    start = time.time()
    inst = create("provider-instances", PKG, spec={"capabilityId": PKG, "providerId": PKG})
    keep(instance=inst)
    plan = until("the plan to prepare the nodes is proposed", lambda: next((p for p in get("plan", "list") if p["spec"]["goal"] == "prepareReplicatedStorage" and p["status"]["phase"] == "Proposed"), None), 600)
    say("plan proposed after %d s: %s" % (time.time() - start, [(x["action"], x.get("nodeName") or x.get("nodeId", "")[:8]) for x in plan["spec"]["steps"]]))
    t = time.time()
    s("plan", "apply", plan["metadata"]["id"])
    p = until("the plan ended", lambda: (lambda p: p if p["status"]["phase"] in ("Succeeded", "Failed") else None)(get("plan", "get", plan["metadata"]["id"])), 900)
    check("T016's plan prepared every node, by its resident agent", p["status"]["phase"] == "Succeeded", "%d s; %s" % (time.time() - t, [r.get("message") for r in p["status"].get("results", p["status"].get("steps", []))]))
    until("the package is ready", lambda: cond(get("provider-instances", "get", inst)).get("status") == "True", 1200)
    say("the package is ready after %d s: %s" % (time.time() - start, cond(get("provider-instances", "get", inst)).get("message")))
    time.sleep(90)
    check("no second plan to prepare them is proposed", not [p for p in get("plan", "list") if p["spec"]["goal"] == "prepareReplicatedStorage" and p["status"]["phase"] == "Proposed"])


def apps():
    ip = run("hostname", "-I").stdout.split()[0]
    project = create("projects", "t017")
    keep(environment=create("environments", "live", ("Project", project)))
    application = create("applications", "shop", ("Project", project))
    for app, port in (("orders", 9099), ("archive", 9100)):
        c = create("components", app, ("Application", application), {"image": "docker.io/library/t015-writer:1", "ports": [{"name": "http", "port": 8080}], "env": {"LEDGER": "http://%s:%d/" % (ip, port)},
                   "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 5 * GIB, "storage": "replicated"}]})
        keep(**{app: {"component": c, "deployment": create("deployments", app, ("Environment", STATE["environment"]), {"component": c})}})
    for app in ("orders", "archive"):
        until(app + " saves records", lambda: acked(app) > 0, 600)
        whole(app)
        STATE[app]["claim"] = volume(app)["status"]["claim"]
        STATE[app]["volume"] = volume(app)["metadata"]["id"]
        keep()
    until("archive has some data", lambda: acked("archive") > 500, 300)
    s("deployments", "delete", STATE["archive"]["deployment"])
    until("archive's volume is unattached", lambda: not pod("archive") and all(v["status"]["state"] == "detached" for v in items("volumes.longhorn.io", "-n", NS) if v["status"]["kubernetesStatus"]["pvcName"] == STATE["archive"]["claim"]), 300)
    say("orders: %d records, copies on %s; archive, unattached: %d records, copies on %s" % (acked("orders"), copies("orders")[2], acked("archive"), copies("archive")[2]))


def target():
    """A worker with a copy of each volume if there is one, else of orders."""
    on = {a: copies(a)[2] for a in ("orders", "archive")}
    workers = [n["metadata"]["name"] for n in items("nodes") if n["metadata"]["name"] != HOST]
    return max(workers, key=lambda m: (short(m) in on["orders"]) * 2 + (short(m) in on["archive"]))


def drain():
    m = target()
    had = replicas(m)
    check("%s has copies to move" % short(m), had, had)
    was_on, b0 = pod("orders")[2] == m, len(starts("orders"))
    n, c, took = drained(m)
    check("the drain of %s completes" % short(m), c["status"] == "True" and c["reason"] == "Drained", "%d s: %s" % (took, c["message"]))
    check("no copy is left on it", not replicas(m))
    for app in ("orders", "archive"):
        got = copies(app)
        check("%s has 2 whole copies, on other nodes" % app, got[0] == 2 and short(m) not in got[2], got)
    intact("orders", was_on, b0)
    check("the package may put nothing on it", record(m)["spec"]["allowScheduling"] is False and record(m)["spec"]["evictionRequested"] is True)
    s("node", "uncordon", node(m)["metadata"]["id"])
    until("uncordoned, it may hold copies again", lambda: record(m)["spec"]["allowScheduling"] is True and record(m)["spec"]["evictionRequested"] is False, 60)
    say("PASS uncordoned, it may hold copies again")


def remove():
    m = target()
    check("%s has copies" % short(m), replicas(m), replicas(m))
    was_on, b0 = pod("orders")[2] == m, len(starts("orders"))
    n, c, took = removed(m)
    check("the removal of %s completes" % short(m), n["status"]["phase"] == "Removed", "%d s" % took)
    check("it says what's left on the disk", "/var/lib/longhorn" in c["message"], c["message"])
    check("the package has no record of it, nor of copies there", record(m) is None and not replicas(m))
    for app in ("orders", "archive"):
        check("%s has 2 whole copies on the nodes left" % app, copies(app)[0] == 2, copies(app))
    intact("orders", was_on, b0)
    keep(removed=m)


def rejoined():
    m = STATE["removed"]
    until("%s is ready again" % short(m), lambda: node(m) and node(m)["status"]["phase"] == "Joined", 60)
    until("the package takes it back under its old name", lambda: record(m) and record(m)["spec"]["allowScheduling"] and next((c["status"] for c in record(m)["status"]["conditions"] if c["type"] == "Schedulable"), "") == "True", 600)
    say("PASS the package takes it back under its old name")


def dead():
    m = next(x for x in [n["metadata"]["name"] for n in items("nodes")] if x != HOST and x != STATE["removed"])
    had = replicas(m)
    check("%s has copies" % short(m), had, had)
    was_on, b0 = pod("orders")[2] == m, len(starts("orders"))
    say("powering off %s%s" % (short(m), ", where orders runs" if was_on else ""))
    run("timeout", "15", "ssh", "-o", "ConnectTimeout=5", short(m), "sudo sh -c 'echo 1 > /proc/sys/kernel/sysrq; echo o > /proc/sysrq-trigger'", ok=False)
    until("the cluster sees it's gone", lambda: next(cond(n).get("status") for n in items("nodes") if n["metadata"]["name"] == m) != "True", 300)
    until("its agent is silent", lambda: cond(node(m), "AgentConnected").get("status") == "False", 300)
    n, c, took = removed(m)
    check("a dead machine is removed", n["status"]["phase"] == "Removed", "%d s: %s" % (took, c["message"]))
    check("the package has no record of it, nor of copies there", record(m) is None and not replicas(m))
    whole("orders", 2, 1200)
    intact("orders", was_on, b0)
    say("archive, unattached: %s" % (copies("archive"),))


def last():
    """The only copy of a volume, on a worker with nowhere to move it."""
    m = STATE["removed"]
    check("two nodes are left", len(items("nodes")) == 2)
    vol = next(v["metadata"]["name"] for v in items("volumes.longhorn.io", "-n", NS) if v["status"]["kubernetesStatus"]["pvcName"] == STATE["orders"]["claim"])
    until("the worker has a whole copy", lambda: short(m) in copies("orders")[2], 600)
    kube("patch", "nodes.longhorn.io", "-n", NS, HOST, "--type", "merge", "-p", '{"spec":{"allowScheduling":false}}')
    for r in items("replicas.longhorn.io", "-n", NS, "-l", "longhornvolume=" + vol):
        if r["spec"].get("nodeID") != m:
            kube("delete", "replicas.longhorn.io", "-n", NS, r["metadata"]["name"], "--wait=false")
    until("the worker has the only copy", lambda: copies("orders")[0] == 1 and copies("orders")[2] == [short(m)], 300)
    n, c, took = drained(m)
    check("a drain stops, and says the data has no other copy", c["reason"] == "CopiesRemain" and vol in c["message"] and "no other copy" in c["message"], "%d s: %s" % (took, c["message"]))
    check("it names no pod to delete", "longhorn-system" not in c["message"])
    r = s("node", "remove", node(m)["metadata"]["id"], ok=False)
    text = (r.stderr + r.stdout).strip()
    check("a removal is refused, naming the volume and the app", r.returncode != 0 and vol in text and "orders" in text, text[:700])
    until("orders writes on meanwhile", lambda: (lambda n0: time.sleep(3) or acked("orders") > n0)(acked("orders")), 60)
    say("acknowledging the loss of %s" % vol)
    acks = [vol] + [v["metadata"]["name"] for v in items("volumes.longhorn.io", "-n", NS) if v["metadata"]["name"] != vol and v["metadata"]["name"] in text]
    n, c, took = removed(m, *acks)
    check("acknowledged, the removal completes", n["status"]["phase"] == "Removed", "%d s" % took)
    check("the package has no record of it", record(m) is None and not replicas(m))
    gone()


def gone():
    c = until("the volume says its data is gone", lambda: (lambda c: c if c.get("reason") == "DataMissing" else None)(cond(volume("orders"), "Bound")), 180)
    say("PASS the volume says its data is gone: %s" % c["message"])


def end():
    """archive's data is checked by starting it again; then the package goes, with nothing hung on gone nodes."""
    kube("patch", "nodes.longhorn.io", "-n", NS, HOST, "--type", "merge", "-p", '{"spec":{"allowScheduling":true}}')
    if get("deployments", "get", STATE["archive"]["deployment"]) is None:
        n, saved = len(starts("archive")), acked("archive")
        STATE["archive"].update(saved=saved, deployment=create("deployments", "archive", ("Environment", STATE["environment"]), {"component": STATE["archive"]["component"]}))
        keep()
        until("archive starts again", lambda: len(starts("archive")) > n, 600)
    saved = STATE["archive"].get("saved", starts("archive")[-1]["acked"])
    e = starts("archive")[-1]
    check("archive, moved while unattached, has every record", e["verdict"] == "ok" and not e["bad"] and e["last"] >= saved, e)
    for app in ("orders", "archive"):
        s("deployments", "delete", STATE[app]["deployment"])
    until("no app runs", lambda: not pod("orders") and not pod("archive"), 300)
    for app in ("orders", "archive"):
        until("the volume of %s is deleted" % app, lambda: s("volumes", "delete", STATE[app]["volume"], ok=False).returncode == 0, 120, 5)
    until("their storage is gone", lambda: not items("volumes.longhorn.io", "-n", NS), 300)
    start = time.time()
    s("provider-instances", "delete", STATE["instance"])
    until("the package is gone", lambda: not any(n["metadata"]["name"] == NS for n in items("ns")), 900, 5)
    say("PASS the package is removed in %d s, after three machines left" % (time.time() - start))


for phase in sys.argv[1:]:
    globals()[phase]()
    say("DONE " + phase)
