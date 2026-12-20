"""Spec 032 T006 live on kind: criteria 1 to 4, and an app alone in its
namespace. Run with the CLI signed in as an Owner:
    python t006-live.py CLI_PATH WORKDIR
Everything it makes is in one Project, deleted at the end.
"""
import json, os, subprocess, sys, time

CLI, WORK = sys.argv[1], sys.argv[2]
failed = []


def run(*args, ok=True):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args), r.stdout, r.stderr))
    return r


def cli(*args, ok=True):
    return run(CLI, *args, ok=ok)


def get(kind, id):
    return json.loads(cli(kind, "get", id, "--json").stdout)


def write(verb, kind, doc, *args, ok=True):
    path = os.path.join(WORK, "doc.json")
    json.dump(doc, open(path, "w"))
    return cli(kind, verb, *args, "--file", path, "--json", ok=ok)


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return json.loads(write("create", kind, {"metadata": meta, "spec": spec or {}}).stdout)["metadata"]["id"]


def kube(*args, ok=True):
    return run("kubectl", "--context", "kind-serendip-t018", *args, ok=ok).stdout


def check(what, good, detail=""):
    print(time.strftime("%H:%M:%S"), "PASS" if good else "FAIL", what, detail, flush=True)
    if not good:
        failed.append(what)


def until(what, f, limit=180):
    start, last = time.time(), None
    while time.time() - start < limit:
        last = f()
        if last:
            print(time.strftime("%H:%M:%S"), "  reached: %s (%.0f s)" % (what, time.time() - start), flush=True)
            return last
        time.sleep(1)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def conds(o):
    return {c["type"]: (c["status"], c.get("reason"), c.get("message", "")) for c in o["status"].get("conditions") or []}


def ready(id, mounted=True):
    c = conds(get("deployments", id))
    return c.get("Ready", ("",))[0] == "True" and (c.get("VolumesReady", ("",))[0] == "True" if mounted else "VolumesReady" not in c)


def volumes(comp):
    items = json.loads(cli("volumes", "list", "--json").stdout)
    items = items.get("items", items) if isinstance(items, dict) else items
    return [v for v in items if v["spec"].get("component") == comp]


def live(env_volume):
    """The app's workload and pods in the namespace of a Volume's claim."""
    claim = env_volume["status"]["claim"]
    for c in json.loads(kube("get", "pvc", "-A", "-o", "json"))["items"]:
        if c["metadata"]["name"] == claim:
            return c["metadata"]["namespace"]
    return None


def pod(ns, want=1):
    ps = [p for p in json.loads(kube("get", "pods", "-n", ns, "-o", "json"))["items"]
          if not p["metadata"].get("deletionTimestamp") and all(s["ready"] for s in p["status"].get("containerStatuses") or [{"ready": False}])]
    return ps[0]["metadata"]["name"] if len(ps) == want else None


def read(ns):
    p = pod(ns)
    return kube("exec", "-n", ns, p, "--", "cat", "/data/f", ok=False).strip() if p else ""


def workload(ns):
    d = json.loads(kube("get", "deploy", "-n", ns, "-o", "json"))["items"]
    return d[0] if d else None


def put_component(comp, change):
    c = get("components", comp)
    change(c["spec"])
    write("update", "components", c, comp)


proj = create("projects", "t006")
try:
    dev, stg = (create("environments", n, ("Project", proj)) for n in ("dev", "staging"))
    app = create("applications", "shop", ("Project", proj))
    small = {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}
    comp = create("components", "web", ("Application", app), {
        "image": "nginx:1.27-alpine", "ports": [{"name": "http", "port": 80}],
        "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 64 << 20}]})

    def deploy(env):
        return create("deployments", "web", ("Environment", env), {"component": comp, "overrides": {"config": small}})

    d1, d2 = deploy(dev), deploy(stg)
    until("both Deployments ready with their volumes", lambda: ready(d1) and ready(d2))
    vols = {v["spec"]["environment"]: v for v in volumes(comp)}
    check("two Environments, two Volumes", len(vols) == 2 and vols[dev]["status"]["claim"] != vols[stg]["status"]["claim"])
    check("each attached to its Deployment", vols[dev]["status"].get("attachedTo") == d1 and vols[stg]["status"].get("attachedTo") == d2)
    ns1, ns2 = live(vols[dev]), live(vols[stg])
    kube("exec", "-n", ns1, until("a dev pod", lambda: pod(ns1)), "--", "sh", "-c", "echo one > /data/f && sync")
    check("criterion 2: a file in dev isn't in staging", read(ns1) == "one" and read(ns2) != "one")

    kube("delete", "pod", "-n", ns1, pod(ns1))
    until("a new pod", lambda: pod(ns1))
    check("criterion 1: the file survives a pod restart", read(ns1) == "one")

    r = get("deployments", d1)
    r["spec"]["overrides"]["config"] = dict(small, replicas=2)
    r = write("update", "deployments", r, d1, ok=False)
    check("criterion 3: two replicas are refused", r.returncode != 0 and "volume" in r.stdout + r.stderr, (r.stderr or r.stdout).strip()[:200])

    log = open(os.path.join(WORK, "pods.txt"), "w")
    watch = subprocess.Popen(["kubectl", "--context", "kind-serendip-t018", "get", "pods", "-n", ns1, "-w", "--no-headers", "--output-watch-events"], stdout=log)
    before = workload(ns1)["metadata"]["generation"]
    put_component(comp, lambda s: s.update(env={"T006": "second"}))
    until("the new release runs", lambda: workload(ns1)["metadata"]["generation"] > before and workload(ns1)["status"].get("updatedReplicas") == 1 and ready(d1) and pod(ns1), 240)
    watch.terminate()
    log.close()
    up, most = set(), 0
    for l in open(os.path.join(WORK, "pods.txt")):
        f = l.split()
        if len(f) > 3:
            (up.add if f[0] != "DELETED" and f[3] in ("Running", "ContainerCreating", "Terminating") else up.discard)(f[1])
            most = max(most, len(up))
    check("criterion 3: never two pods during an update", most == 1, "most at once: %d" % most)
    check("criterion 1: the file survives a new release", read(ns1) == "one")

    r = cli("volumes", "delete", vols[dev]["metadata"]["id"], ok=False)
    check("an attached Volume can't be deleted", r.returncode != 0 and d1 in r.stdout + r.stderr)

    # Alone in its namespace: undeploying must not take the data.
    cli("deployments", "delete", d1)
    until("undeployed", lambda: workload(ns1) is None)
    until("the Volume is unattached", lambda: not get("volumes", vols[dev]["metadata"]["id"])["status"].get("attachedTo"))
    n = json.loads(kube("get", "ns", ns1, "-o", "json"))
    check("the namespace and its claim stay", not n["metadata"].get("deletionTimestamp") and vols[dev]["status"]["claim"] in kube("get", "pvc", "-n", ns1))
    d1 = deploy(dev)
    until("deployed again", lambda: ready(d1) and pod(ns1))
    check("criterion 4: the file is back", read(ns1) == "one")
    check("criterion 4: the same Volume", get("volumes", vols[dev]["metadata"]["id"])["status"].get("attachedTo") == d1)

    # Removing the declaration detaches, and gives the rolling update back.
    put_component(comp, lambda s: s.pop("volumes"))
    until("no volume left on either", lambda: ready(d1, False) and ready(d2, False), 240)
    w = workload(ns1)
    check("detached, rolling again", w["spec"]["strategy"]["type"] == "RollingUpdate" and not w["spec"]["template"]["spec"].get("volumes"))
    check("the Volume is kept, unattached", not get("volumes", vols[dev]["metadata"]["id"])["status"].get("attachedTo"))
    # And onto a running app, which T001 found the platform can't do alone.
    put_component(comp, lambda s: s.update(volumes=[{"name": "data", "mountPath": "/data", "sizeBytes": 64 << 20}]))
    until("mounted on the running app", lambda: ready(d1) and ready(d2) and pod(ns1), 240)
    check("attached to a running app, with its file", workload(ns1)["spec"]["strategy"]["type"] == "Recreate" and read(ns1) == "one")

    # An unused Volume's delete takes the place kept for it.
    cli("deployments", "delete", d2)
    until("staging undeployed", lambda: workload(ns2) is None)
    until("staging's Volume is unattached", lambda: not get("volumes", vols[stg]["metadata"]["id"])["status"].get("attachedTo"))
    put_component(comp, lambda s: s.pop("volumes"))
    cli("volumes", "delete", vols[stg]["metadata"]["id"])
    until("staging's namespace is gone", lambda: kube("get", "ns", ns2, ok=False) == "")
    check("deleting the last Volume removes the empty namespace", True)
finally:
    r = cli("projects", "delete", proj, "--cascade", ok=False)
    check("the Project's delete is accepted", r.returncode == 0, r.stderr.strip()[:200])
until("dev's namespace is gone with the Project", lambda: kube("get", "ns", ns1, ok=False) == "")
check("nothing left", not volumes(comp) and not [p for p in json.loads(kube("get", "pv", "-o", "json"))["items"] if p["spec"]["claimRef"]["namespace"] in (ns1, ns2)])
print("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(bool(failed))
