"""Spec 032 T015 live on three Google Cloud VMs: criteria 16 and 17.

    python3 t015-live.py PHASE     (on the primary, in ~/t002)

Phases, in order: two, before, install, app, rebuild, backup, loss, remove.
`two` runs while the cluster has two nodes, the rest with three. It needs
./s (the CLI as the installation's Owner), the image t015-writer:1 on every
node, iscsid running on each (T016 will do that), ledger.py, and for
`backup` an S3 store outside the cluster (garage.json). `loss` powers the app's machine off; it
has to be started again from outside.
"""
import concurrent.futures, json, os, subprocess, sys, time

PKG, NS, GIB = "replicatedstorage", "longhorn-system", 1 << 30
LEDGER = "ledger.jsonl"
STATE = json.load(open("state.json")) if os.path.exists("state.json") else {}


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
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def keep(**kw):
    STATE.update(kw)
    json.dump(STATE, open("state.json", "w"))


def create(kind, name, owner=None, spec=None, ok=True):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    json.dump({"metadata": meta, "spec": spec or {}}, open("doc.json", "w"))
    r = s(*(kind if isinstance(kind, list) else [kind]), "create", "--file", "doc.json", "--json", ok=ok)
    return json.loads(r.stdout)["metadata"]["id"] if ok else r


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def package():
    return get("packages", "get", PKG)


def installed():
    return [i["metadata"]["id"] for i in get("provider-instances", "list") if i["spec"]["providerId"] == PKG]


def install(ok=True):
    return create("provider-instances", PKG, spec={"capabilityId": PKG, "providerId": PKG}, ok=ok)


def volume():
    return next((v for v in get("volumes", "list") if v["spec"].get("component") == STATE["component"]), None)


def app_pod():
    for p in items("pods", "-A"):
        m = p["metadata"]
        claims = [v.get("persistentVolumeClaim", {}).get("claimName") for v in p["spec"].get("volumes", [])]
        if STATE.get("claim") in claims and "deletionTimestamp" not in m and p["status"]["phase"] == "Running" and not m["name"].startswith("backup-"):
            return m["namespace"], m["name"], p["spec"]["nodeName"]


def starts():
    return [json.loads(l) for l in open(LEDGER) if '"event": "start"' in l] if os.path.exists(LEDGER) else []


def acked():
    lines = open(LEDGER).read().splitlines() if os.path.exists(LEDGER) else []
    return json.loads(lines[-1]).get("seq", 0) if lines else 0


def copies():
    v = volume()
    p = v["status"].get("protection") or {}
    return p.get("copies"), p.get("wanted"), v["status"].get("nodes")


def usage():
    """The package's pods on each node now: MiB of memory (working set) and millicores."""
    def one(n):
        raw = kube("get", "--raw", "/api/v1/nodes/%s/proxy/stats/summary" % n, ok=False)
        if not raw:
            return n, None
        pods = [p for p in json.loads(raw)["pods"] if p["podRef"]["namespace"] == NS]
        return n, (sum(p.get("memory", {}).get("workingSetBytes", 0) for p in pods) / 2**20, sum(p.get("cpu", {}).get("usageNanoCores", 0) for p in pods) / 1e6)
    names = [n["metadata"]["name"] for n in items("nodes")]
    with concurrent.futures.ThreadPoolExecutor() as pool:
        return {n: u for n, u in pool.map(one, names) if u}


def space(p):
    return {k: (round(v / GIB, 1) if k.endswith("Bytes") else v) for k, v in p["storage"].items() if k != "warnings"}


def two():
    check("the cluster has two nodes", len(items("nodes")) == 2)
    p = package()
    check("the package isn't offered, with the reason", not p["installable"] and "this cluster has 2" in p["notInstallable"], p["notInstallable"])
    r = install(ok=False)
    check("installing it is refused", r.returncode != 0 and "this cluster has 2" in r.stderr + r.stdout, (r.stderr + r.stdout).strip()[:300])
    check("nothing was installed", not any(n["metadata"]["name"] == NS for n in items("ns")) and not installed())


def before():
    check("three nodes are ready", sum(cond(n).get("status") == "True" for n in items("nodes")) == 3)
    p = package()
    check("it's offered, and off", p["installable"] and not installed() and not get("readiness")[PKG]["ready"])
    sp = p["storage"]
    fs = [json.loads(kube("get", "--raw", "/api/v1/nodes/%s/proxy/stats/summary" % n["metadata"]["name"]))["node"]["fs"]["capacityBytes"] for n in items("nodes")]
    check("the preview's space is after replication", sp["estimate"] and sp["copies"] == 2 and abs(sp["usableBytes"] - 0.7 * sum(fs) / 2) < GIB, "%s of %.0f GiB raw" % (space(p), sum(fs) / GIB))
    check("and its cost", p["requirements"]["idleMemoryMiB"] == 506, p["requirements"])
    for w in sp["warnings"]:
        say("  warning: " + w)
    check("each node's small size is said", sum("has 7." in w for w in sp["warnings"]) == 3)
    default = kube("get", "storageclass", "-o", "json")
    keep(default=[c["metadata"]["name"] for c in json.loads(default)["items"] if c["metadata"].get("annotations", {}).get("storageclass.kubernetes.io/is-default-class") == "true"])


def install_phase():
    start = time.time()
    keep(instance=install())
    until("the package is ready", lambda: cond(get("provider-instances", "get", STATE["instance"])).get("status") == "True", 1200)
    say("installed in %d s: %s" % (time.time() - start, cond(get("provider-instances", "get", STATE["instance"])).get("message")))
    check("local storage is still the default", STATE["default"] == [c["metadata"]["name"] for c in items("storageclass") if c["metadata"].get("annotations", {}).get("storageclass.kubernetes.io/is-default-class") == "true"], STATE["default"])
    until("its disks are read", lambda: not package()["storage"].get("estimate") and package()["storage"]["usableBytes"], 180, 5)
    p = package()
    disks = [d for n in items("nodes.longhorn.io", "-n", NS) for d in n["status"]["diskStatus"].values()]
    raw = sum(d["storageMaximum"] for d in disks)
    check("the space is after replication, from its own records", len(disks) == 3 and 0 < p["storage"]["usableBytes"] < raw / 2, "%s of %.0f GiB raw" % (space(p), raw / GIB))
    keep(space=p["storage"])


def app():
    env = "http://%s:9099/" % run("hostname", "-I").stdout.split()[0]
    if "deployment" in STATE:
        return writing()
    project = create("projects", "t015")
    environment = create("environments", "live", ("Project", project))
    application = create("applications", "shop", ("Project", project))
    component = create("components", "orders", ("Application", application), {"image": "docker.io/library/t015-writer:1", "ports": [{"name": "http", "port": 8080}], "env": {"LEDGER": env},
                       "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 15 * GIB, "storage": "replicated"}]})
    deployment = create("deployments", "orders", ("Environment", environment), {"component": component})
    keep(project=project, environment=environment, component=component, deployment=deployment, deployed=time.time())
    writing()


def writing():
    until("the app saves records", lambda: acked() > 0, 600)
    say("deployed and writing after %d s" % (time.time() - STATE["deployed"]))
    until("both copies are whole", lambda: copies()[:2] == (2, 2), 600)
    v = volume()
    keep(claim=v["status"]["claim"], volume=v["metadata"]["id"])
    check("the volume says where its 2 copies are", len(set(v["status"]["nodes"])) == 2 and cond(v, "Bound").get("status") == "True", v["status"]["nodes"])
    ns, pod, node = app_pod()
    who = kube("exec", "-n", ns, pod, "--", "sh", "-c", "id; ls -ldn /data; df -m /data | tail -1")
    check("an app that isn't root writes to it", "uid=10001" in who, who.replace("\n", " | "))
    check("the size is the volume's own", v["status"]["sizeEnforced"] is True)
    if node == run("hostname").stdout.strip():
        say("the app is on the primary, which holds the ledger")


def rebuild():
    """Loses one copy of a volume with 8 GiB in it, and samples the package's use while it's made again."""
    idle = [usage() for _ in range(6) if not time.sleep(10)]
    ns, pod, node = app_pod()
    peak = []

    def sample():
        while not stop:
            peak.append(usage())
            time.sleep(5)
    stop = []
    with concurrent.futures.ThreadPoolExecutor() as pool:
        t = pool.submit(sample)
        try:
            say(kube("exec", "-n", ns, pod, "--", "sh", "-c", "dd if=/dev/urandom of=/data/fill bs=1M count=8192 2>&1 | tail -1; sync").strip())
            pv = next(c["spec"]["volumeName"] for c in items("pvc", "-n", ns) if c["metadata"]["name"] == STATE["claim"])
            gone = next(r["metadata"]["name"] for r in items("replicas.longhorn.io", "-n", NS, "-l", "longhornvolume=" + pv) if r["spec"]["nodeID"] != node)
            kube("delete", "replicas.longhorn.io", "-n", NS, gone, "--wait=false")
            start = time.time()
            until("one copy is reported", lambda: copies()[:2] == (1, 2), 300)
            say("reported as 1 of 2 after %d s" % (time.time() - start))
            until("both copies are whole again", lambda: copies()[:2] == (2, 2), 1500)
            say("rebuilt in %d s" % (time.time() - start))
        finally:
            stop.append(1)
        t.result()
    out = {}
    for n in idle[0]:
        rows, base = [u[n] for u in peak if n in u], [u[n] for u in idle if n in u]
        out[n] = {"idle_mib": round(sum(b[0] for b in base) / len(base)), "idle_millicores": round(sum(b[1] for b in base) / len(base)),
                  "peak_mib": round(max(r[0] for r in rows)), "peak_millicores": round(max(r[1] for r in rows)), "samples": len(rows)}
        say("%s %s" % (n.split(".")[0], out[n]))
    json.dump(out, open("peak.json", "w"), indent=1)


def backup():
    g = json.load(open("garage.json"))
    role = next(r["metadata"]["id"] for r in get("access", "roles", "list") if r["spec"]["roleName"] == "Secrets Officer")
    json.dump({"spec": {"principal": {"type": "apiKey", "id": "ops"}, "roleDefinitionId": role, "scope": {}}}, open("doc.json", "w"))
    s("access", "assignments", "create", "--file", "doc.json", "--json", ok=False)
    ids, tag = {}, "t015-%d-" % time.time()
    for k in ("access", "secret"):
        ids[k] = create("secrets", tag + k, spec={"path": tag + k})
        json.dump({"value": g[k]}, open("value.json", "w"))
        s("secrets", "value", "set", ids[k], "--data", "@value.json")
        os.remove("value.json")
    vault = create(["backup", "vault"], tag + "vault", spec={"endpoint": g["endpoint"], "bucket": g["bucket"], "prefix": "t015", "region": "garage", "accessKeySecretId": ids["access"], "secretKeySecretId": ids["secret"]})
    until("the vault is checked", lambda: cond(get("backup", "vault", "get", vault)), 120)
    key = next(l.strip() for l in s("backup", "vault", "create-key", vault).stdout.splitlines() if l.count("-") == 12)
    s("backup", "vault", "confirm-key", vault, "--lastCharacters", key[-9:])
    until("the vault is Ready", lambda: cond(get("backup", "vault", "get", vault)).get("status") == "True", 120)
    ns, pod, node = app_pod()
    kube("exec", "-n", ns, pod, "--", "rm", "-f", "/data/fill")
    n, start = acked(), time.time()
    point = json.loads(s("backup", "run", STATE["volume"], "--vault", vault, "--consistency", "live", "--json").stdout)["metadata"]["id"]
    seen = set()

    def settled():
        seen.update(p["spec"].get("nodeName") for p in items("pods", "-n", ns) if p["metadata"]["name"].startswith("backup-"))
        p = get("backup", "get", point)
        return p if p["status"].get("settled") else None
    p = until("the backup settled", settled, 900, 1)
    check("a live backup of a replicated volume in use", p["status"]["phase"] == "Succeeded", "%d MB in %d files, %d s" % (p["status"].get("sizeBytes", 0) // 10**6, p["status"].get("files", 0), time.time() - start))
    check("it ran on the app's node", seen - {None} == {node}, sorted(x for x in seen if x))
    check("and the app went on writing", acked() > n and app_pod()[1] == pod)


def loss():
    primary = run("hostname").stdout.strip()
    ns, pod, node = app_pod()
    if node == primary:
        mine = next(n["metadata"]["id"] for n in get("node", "list") if n["status"].get("clusterName") == primary)
        s("node", "cordon", mine)
        kube("delete", "pod", "-n", ns, pod)
        ns, pod, node = until("the app moved off the primary", lambda: (lambda p: p if p and p[2] != primary else None)(app_pod()), 300)
        s("node", "uncordon", mine)
    until("both copies are whole", lambda: copies()[:2] == (2, 2), 900)
    n, t0 = len(starts()), time.time()
    say("powering off %s, where the app runs; %d records saved" % (node.split(".")[0], acked()))
    run("timeout", "15", "ssh", "-o", "ConnectTimeout=5", node.split(".")[0], "sudo sh -c 'echo 1 > /proc/sys/kernel/sysrq; echo o > /proc/sysrq-trigger'", ok=False)
    seen = None
    while len(starts()) == n:
        now = copies()
        if now != seen:
            say("  %3d s: the volume says %s of %s copies, on %s" % (time.time() - t0, now[0], now[1], [x.split(".")[0] for x in now[2]]))
            seen = now
        if time.time() - t0 > 900:
            check("the app came back", False)
        time.sleep(3)
    b = starts()[-1]
    check("the app is back within 600 s, with every record it was told was saved", b["t"] - t0 < 600 and b["verdict"] == "ok", "%d s, %d saved, found %d" % (b["t"] - t0, b["acked"], b["last"]))
    until("the app's pod is seen", app_pod, 120)
    check("on another node", app_pod()[2] != node, app_pod()[2].split(".")[0])
    until("the Deployment is Ready", lambda: cond(get("deployments", "get", STATE["deployment"])).get("status") == "True", 300)
    check("it says it's down to one copy, or has made the second again", copies()[0] in (1, 2), copies())
    keep(lost=node)


def remove():
    until("three nodes are ready again", lambda: sum(cond(n).get("status") == "True" for n in items("nodes")) == 3, 900, 5)
    until("both copies are whole", lambda: copies()[:2] == (2, 2), 900)
    p = package()
    check("the package names its user", [u["name"] for u in p["users"]] == ["data of orders in live"])
    r = s("provider-instances", "delete", STATE["instance"], ok=False)
    check("it can't be removed while the app uses it", r.returncode != 0 and "data of orders in live" in r.stderr + r.stdout, (r.stderr + r.stdout).strip()[:400])
    s("deployments", "delete", STATE["deployment"])
    until("the volume is unattached", lambda: not volume()["status"].get("attachedTo") and not app_pod(), 300)
    r = s("provider-instances", "delete", STATE["instance"], ok=False)
    check("nor while the volume is kept, unattached", r.returncode != 0)
    check("the safeguard is still on", json.loads(kube("get", "settings.longhorn.io", "-n", NS, "deleting-confirmation-flag", "-o", "json"))["value"] == "false")
    s("volumes", "delete", STATE["volume"])
    until("its storage is gone", lambda: not items("volumes.longhorn.io", "-n", NS), 300)
    start = time.time()
    s("provider-instances", "delete", STATE["instance"])
    until("the package is gone", lambda: not installed() and not any(n["metadata"]["name"] == NS for n in items("ns")), 900, 5)
    say("removed in %d s" % (time.time() - start))
    left = [c["metadata"]["name"] for c in items("storageclass") if "longhorn" in c["metadata"]["name"]] + [c["metadata"]["name"] for c in items("crd") if "longhorn" in c["metadata"]["name"]] + \
        [c["metadata"]["name"] for k in ("validatingwebhookconfigurations", "mutatingwebhookconfigurations", "csidrivers", "clusterroles", "clusterrolebindings", "priorityclasses") for c in items(k) if "longhorn" in c["metadata"]["name"]]
    check("nothing of it is left in the cluster", not left, left)
    until("it's offered again, as an estimate", lambda: package()["installable"] and package()["storage"].get("estimate"), 60)


{"install": install_phase}.get(sys.argv[1], globals().get(sys.argv[1]))()
say("DONE " + sys.argv[1])
