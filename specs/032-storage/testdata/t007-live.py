"""Spec 032 T007 live on kind: criterion 5 and a crash between a delete
and its clean-up. Run with the CLI signed in as an Owner:
    python t007-live.py before CLI WORKDIR
    (stop serendipd and start it again)
    python t007-live.py after CLI WORKDIR
Between the two, a Project's delete is executed but its volume's data is
held by a finalizer. Criterion 7 needs an enrolled Node, which kind has none of.
"""
import json, os, subprocess, sys, time

HALF, CLI, WORK = sys.argv[1:4]
STATE = os.path.join(WORK, "t007-state.json")
NODE = "serendip-t018-control-plane"
HOLD = "serendip.test/t007-hold"
HELD_FOR = 60  # seconds; unheld, the clean-up took 26
failed = []


def run(*args, ok=True, stdin=None):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", input=stdin)
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args), r.stdout, r.stderr))
    return r


def cli(*args, ok=True):
    return run(CLI, *args, ok=ok)


def get(kind, id):
    return json.loads(cli(kind, "get", id, "--json").stdout)


def kube(*args, ok=True, stdin=None):
    return run("kubectl", "--context", "kind-serendip-t018", *args, ok=ok, stdin=stdin).stdout


def create(kind, name, owner=None, spec=None):
    path = os.path.join(WORK, "doc.json")
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    json.dump({"metadata": meta, "spec": spec or {}}, open(path, "w"))
    return json.loads(cli(kind, "create", "--file", path, "--json").stdout)["metadata"]["id"]


def check(what, good, detail=""):
    print((time.strftime("%H:%M:%S") + (" PASS " if good else " FAIL ") + what + " " + str(detail)).rstrip(), flush=True)
    if not good:
        failed.append(what)


def until(what, f, limit=180):
    start = time.time()
    while time.time() - start < limit:
        last = f()
        if last:
            print(time.strftime("%H:%M:%S"), "  reached: %s (%.0f s)" % (what, time.time() - start), flush=True)
            return last
        time.sleep(1)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def cond(o, typ):
    return next((c for c in o["status"].get("conditions") or [] if c["type"] == typ), {})


def directory(path):
    return run("docker", "exec", NODE, "ls", "-A", path, ok=False)


def agent(kind, id, cascade, reason):
    """An AI assistant's request, through MCP: the approval it opened."""
    p = subprocess.Popen([CLI, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, encoding="utf-8")

    def ask(i, method, params):
        p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": i, "method": method, "params": params}) + "\n")
        p.stdin.flush()
        for line in p.stdout:
            if json.loads(line).get("id") == i:
                return json.loads(line)

    ask(1, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t007", "version": "1"}})
    p.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
    r = ask(2, "tools/call", {"name": "approvals_request", "arguments": {"kind": kind, "id": id, "cascade": cascade, "reason": reason}})
    p.stdin.close()
    p.terminate()
    return r["result"]["content"][0]["text"]


def newest(target):
    items = json.loads(cli("approvals", "list", "--json").stdout)
    items = items.get("items", items) if isinstance(items, dict) else items
    return next(a for a in items if a["spec"]["action"]["target"]["id"] == target)


def server():
    """The running serendipd's process id."""
    out = run("netstat", "-ano", "-p", "TCP").stdout
    return next(l.split()[-1] for l in out.splitlines() if "127.0.0.1:8088" in l and "LISTENING" in l)


def radius(a):
    return [(r["kind"], r.get("name")) for r in a["status"].get("blastRadius") or []]


if HALF == "before":
    proj = create("projects", "t007")
    env = create("environments", "dev", ("Project", proj))
    app = create("applications", "shop", ("Project", proj))
    comp = create("components", "web", ("Application", app), {
        "image": "nginx:1.27-alpine", "ports": [{"name": "http", "port": 80}],
        "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 64 << 20}]})
    dep = create("deployments", "web", ("Environment", env), {"component": comp, "overrides": {
        "config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
    until("ready with its volume", lambda: cond(get("deployments", dep), "Ready").get("status") == "True"
          and cond(get("deployments", dep), "VolumesReady").get("status") == "True")
    items = json.loads(cli("volumes", "list", "--json").stdout)
    items = items.get("items", items) if isinstance(items, dict) else items
    vol = next(v for v in items if v["spec"].get("component") == comp)
    vid, claim = vol["metadata"]["id"], vol["status"]["claim"]
    pv = next(p for p in json.loads(kube("get", "pv", "-o", "json"))["items"] if p["spec"]["claimRef"]["name"] == claim)
    ns, path = pv["spec"]["claimRef"]["namespace"], (pv["spec"].get("hostPath") or pv["spec"].get("local"))["path"]
    pod = json.loads(kube("get", "pods", "-n", ns, "-o", "json"))["items"][0]["metadata"]["name"]
    kube("exec", "-n", ns, pod, "--", "sh", "-c", "echo keep > /data/f && sync")
    check("the file is on the node's disk", "f" in directory(path).stdout.split())

    r = cli("volumes", "delete", vid, ok=False)
    check("an attached Volume's delete is refused, naming the Deployment", r.returncode != 0 and dep in r.stdout + r.stderr)

    agent("Project", proj, True, "t007: the assistant asks")
    a = newest(proj)
    check("an AI assistant's request waits for a person", a["status"]["phase"] == "Pending" and a["status"]["requestedBy"]["actor"].startswith("agent"),
          "%s by %s" % (a["status"]["phase"], a["status"]["requestedBy"]["actor"]))
    check("it names the volume", ("Volume", "web-data") in radius(a), radius(a))
    cli("approvals", "reject", a["metadata"]["id"], "--comment", "t007")
    check("rejected, nothing changed", get("volumes", vid)["status"].get("attachedTo") == dep and "f" in directory(path).stdout.split())

    # A finalizer of ours holds the claim, so its data can't go yet. (A pod
    # can't hold it: the namespace's delete takes the pod too.)
    kube("patch", "pvc", claim, "-n", ns, "--type=json", "-p", json.dumps([{"op": "add", "path": "/metadata/finalizers/-", "value": HOLD}]))
    cli("projects", "delete", proj, "--cascade")
    a = newest(proj)["metadata"]["id"]
    until("the claim is being deleted", lambda: json.loads(kube("get", "pvc", claim, "-n", ns, "-o", "json"))["metadata"].get("deletionTimestamp"))
    time.sleep(HELD_FOR)
    got = get("approvals", a)
    check("the delete names the volume", ("Volume", "web-data") in radius(got))
    check("executed, and %d s later not Verified while the data is there" % HELD_FOR, got["status"]["phase"] == "Executed" and cond(got, "Verified").get("status") != "True"
          and "f" in directory(path).stdout.split(), cond(got, "CleanedUp").get("message", ""))
    json.dump({"approval": a, "claim": claim, "ns": ns, "path": path, "pv": pv["metadata"]["name"], "volume": vid, "server": server()}, open(STATE, "w"))
else:
    s = json.load(open(STATE))
    check("another server process runs now", server() != s["server"], "%s, then %s" % (s["server"], server()))
    got = get("approvals", s["approval"])
    check("after the restart it's still not Verified, and the data is there", cond(got, "Verified").get("status") != "True" and "f" in directory(s["path"]).stdout.split())
    if failed:
        raise SystemExit("not a crash test: %s" % failed)
    held = json.loads(kube("get", "pvc", s["claim"], "-n", s["ns"], "-o", "json"))["metadata"]["finalizers"]
    kube("patch", "pvc", s["claim"], "-n", s["ns"], "--type=json", "-p", json.dumps([
        {"op": "test", "path": "/metadata/finalizers/%d" % held.index(HOLD), "value": HOLD},
        {"op": "remove", "path": "/metadata/finalizers/%d" % held.index(HOLD)}]))
    got = until("the Approval is Verified", lambda: (lambda a: a if cond(a, "Verified").get("status") == "True" else None)(get("approvals", s["approval"])), 240)
    check("the data is gone from the node's disk", directory(s["path"]).returncode != 0)
    check("the claim and its volume are gone", not kube("get", "pvc", s["claim"], "-n", s["ns"], ok=False) and not kube("get", "pv", s["pv"], ok=False))
    check("the Volume's clean-up is recorded", all(r.get("cleanedUp") for r in got["status"]["blastRadius"] if r["kind"] == "Volume"))
    until("the namespace is gone", lambda: not kube("get", "ns", s["ns"], ok=False))
print("FAILED: %s" % failed if failed else "%s: ALL PASS" % HALF)
sys.exit(bool(failed))
