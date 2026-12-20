"""Spec 032 T018 live on the L480: criteria 1, 7 and 9, and what a backup costs.

    python3 t018-live.py PHASE...     (on the L480, in ~/t018)

Phases, in order: bed, files, refused, vault, backup, restore, drain, preview,
ready-to-reboot, and after the reboot: rebooted, end, unvault. `vault`, `drain`
(the request an AI assistant makes) and `unvault` need a signed-in person who
may write Secret values: they ran on the desktop, with CLI naming the signed-in
CLI, and state.json copied between the two.

It needs ./cli.sh (the new CLI, with the API key of an Owner at /), the image
t011-writer:1 in K3s, and garage.env with ENDPOINT and the credentials of an
S3 store on another machine. The app makes 1 GB in 2,011 files and checks each
one's checksum and owner at every start: its log says WHOLE or PARTIAL.
"""
import glob, json, os, re, subprocess, sys, threading, time

STATE = json.load(open("state.json")) if os.path.exists("state.json") else {}
ENV = dict(l.strip().split("=", 1) for l in open("garage.env") if "=" in l)
# The default limit is 100m, under which the app takes minutes to hash 1 GB.
SMALL = {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}, "limits": {"cpu": "2", "memory": "256Mi"}}}
CGROUP = "/sys/fs/cgroup/kubepods.slice"
WHERE = {"backup": "serendip.dev/backup-volume", "restore": "serendip.dev/restore-into"}


def run(*args, ok=True):
    r = subprocess.run(args, capture_output=True, text=True, errors="replace")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:7]), r.stdout[-2000:], r.stderr[-2000:]))
    return r


def cli(*args, ok=True):
    return run(os.environ.get("CLI", "./cli.sh"), *args, ok=ok)


def kube(*args, ok=True):
    return run("kubectl", *args, ok=ok).stdout


def items(*args):
    return json.loads(kube("get", *args, "-o", "json"))["items"]


def get(*kind_id):
    r = cli(*kind_id[:-1], "get", kind_id[-1], "--json", ok=False)
    return json.loads(r.stdout) if r.returncode == 0 else None


def keep(**kv):
    STATE.update(kv)
    json.dump(STATE, open("state.json", "w"), indent=1)


def say(text):
    line = time.strftime("%H:%M:%S ", time.gmtime()) + str(text)
    print(line, flush=True)
    open("live.log", "a").write(line + "\n")


def check(what, good, detail=""):
    say(("PASS " if good else "FAIL ") + what + ("  %s" % (detail,) if detail != "" else ""))
    if not good:
        raise SystemExit(1)


def until(what, f, limit=300, every=1):
    start = time.time()
    while time.time() - start < limit:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def write(verb, kind, doc, *args):
    json.dump(doc, open("doc.json", "w"))
    return json.loads(cli(*kind, verb, *args, "--file", "doc.json", "--json").stdout)


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return write("create", kind, {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def ready(dep):
    return lambda: cond(get("deployments", dep)).get("status") == "True"


def app_pods(ns):
    return [p for p in items("pods", "-n", ns) if not p["metadata"].get("deletionTimestamp")
            and not any(l.startswith(("serendip.dev/backup-", "serendip.dev/restore-")) for l in p["metadata"].get("labels") or {})]


def whole(ns):
    """The app's one pod, once it has checked every file and found them whole."""
    def f():
        ps = app_pods(ns)
        if len(ps) != 1:
            return None
        words = kube("logs", "-n", ns, ps[0]["metadata"]["name"], ok=False).split()
        if "PARTIAL" in words:
            raise SystemExit("PARTIAL: the app started without all its files")
        return ps[0] if "WHOLE" in words else None
    return until("the app found its files whole", f, 600)


def sh(ns, command):
    return kube("exec", "-n", ns, app_pods(ns)[0]["metadata"]["name"], "--", "sh", "-c", command).strip()


def volume(comp, env):
    return next((v for v in json.loads(cli("volumes", "list", "--json").stdout)
                 if v["spec"].get("component") == comp and v["spec"].get("environment") == env), None)


def place(v):
    return next(c["metadata"]["namespace"] for c in items("pvc", "-A") if c["metadata"]["name"] == v["status"]["claim"])


class Cost(threading.Thread):
    """The job's own memory and CPU, from its pod's cgroup, twice a second,
    and serendipd's RSS beside it. memory.peak counts the page cache too, so
    the processes' own memory (anon) is kept apart."""

    def __init__(self, what, vol):
        super().__init__(daemon=True)
        self.what, self.sel, self.over, self.out = what, "%s=%s" % (WHERE[what], vol), threading.Event(), {}

    def run(self):
        path, o = None, self.out
        pid = run("pgrep", "-x", "serendipd").stdout.split()[0]
        while not self.over.is_set():
            rss = int(re.search(r"VmRSS:\s+(\d+)", open("/proc/%s/status" % pid).read()).group(1)) / 1024
            o["serendipd_rss_mib"] = round(max(o.get("serendipd_rss_mib", 0), rss), 1)
            if not path:
                for p in items("pods", "-A", "-l", self.sel):
                    found = glob.glob("%s/**/*%s*" % (CGROUP, p["metadata"]["uid"].replace("-", "_")), recursive=True)
                    if p["status"]["phase"] in ("Pending", "Running") and found:
                        path = found[0]
            else:
                try:
                    stat = dict(l.split() for l in open(path + "/memory.stat"))
                    o["peak_mib"] = round(int(open(path + "/memory.peak").read()) / 2**20)
                    o["anon_mib"] = max(o.get("anon_mib", 0), round(int(stat["anon"]) / 2**20))
                    o["cpu_s"] = round(int(open(path + "/cpu.stat").read().split()[1]) / 1e6, 1)
                    o["samples"] = o.get("samples", 0) + 1
                except OSError:
                    pass
            time.sleep(0.5)

    def end(self):
        self.over.set()
        self.join()
        # The job's own times: its container's start and end.
        for p in items("pods", "-A", "-l", self.sel):
            t = ((p["status"].get("containerStatuses") or [{}])[0].get("state") or {}).get("terminated")
            if t:
                self.out["container"] = "%s to %s" % (t["startedAt"], t["finishedAt"])
        check("the %s's cost was sampled" % self.what, self.out.get("samples", 0) > 3, self.out)


def vault():
    ids = {}
    for name in ("access", "secret"):
        ids[name] = create(["secrets"], "t018-" + name, spec={"path": "t018/" + name})
        keep(secrets=list(ids.values()))
        json.dump({"value": ENV["GARAGE_DEFAULT_%s_KEY" % name.upper()]}, open("value.json", "w"))
        try:
            cli("secrets", "value", "set", ids[name], "--data", "@value.json")
        finally:
            os.remove("value.json")
    vault = create(["backup", "vault"], "t018", spec={"endpoint": ENV["ENDPOINT"], "bucket": ENV["GARAGE_DEFAULT_BUCKET"], "prefix": "t018",
                   "region": "garage", "accessKeySecretId": ids["access"], "secretKeySecretId": ids["secret"]})
    keep(vault=vault)
    key = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("backup", "vault", "create-key", vault).stdout, re.M).group(1)
    keep(secrets=list(ids.values()) + [get("backup", "vault", vault)["spec"]["encryptionKeySecretId"]])
    until("the vault is Ready", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 120)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", key[-9:])
    check("the vault is Ready and its key confirmed", True)


def bed():
    keep(pods_before=len(items("pods", "-A")))
    proj = create(["projects"], "t018")
    keep(proj=proj)
    live, copy = (create(["environments"], n, ("Project", proj)) for n in ("live", "copy"))
    app = create(["applications"], "shop", ("Project", proj))
    comp = create(["components"], "writer", ("Application", app), {"image": "t011-writer:1", "ports": [{"name": "http", "port": 80}],
                  "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 3 << 30}]})
    dep = create(["deployments"], "writer", ("Environment", live), {"component": comp, "overrides": {"config": SMALL}})
    keep(live=live, copy=copy, comp=comp, dep=dep)
    v = until("the volume is bound", lambda: (lambda v: v if v and cond(v, "Bound").get("status") == "True" else None)(volume(comp, live)))
    keep(vol=v["metadata"]["id"], ns=place(v))
    whole(STATE["ns"])
    until("the app is Ready", ready(dep))
    check("an app with 1 GB in 2,011 files serves", True)


def files():
    """Criterion 1: a pod restart and a new release."""
    ns, comp = STATE["ns"], STATE["comp"]
    sh(ns, "echo t018 > /data/mine && sync")
    was = app_pods(ns)[0]["metadata"]["uid"]
    kube("delete", "pod", "-n", ns, app_pods(ns)[0]["metadata"]["name"])
    p = whole(ns)
    check("criterion 1: the files survive a pod restart", p["metadata"]["uid"] != was and sh(ns, "cat /data/mine") == "t018")
    was, gen = p["metadata"]["uid"], items("deploy", "-n", ns)[0]["metadata"]["generation"]
    c = get("components", comp)
    c["spec"]["env"] = {"T018": "second"}
    write("update", ["components"], c, comp)
    until("the new release", lambda: items("deploy", "-n", ns)[0]["metadata"]["generation"] > gen)
    until("its pod", lambda: (lambda ps: len(ps) == 1 and ps[0]["metadata"]["uid"] != was)(app_pods(ns)))
    whole(ns)
    until("the app is Ready", ready(STATE["dep"]))
    check("criterion 1: the files survive a new release", sh(ns, "cat /data/mine; echo $T018").split() == ["t018", "second"])


def backup():
    """Criterion 9, the backup's half."""
    cost = Cost("backup", STATE["vol"])
    cost.start()
    start = time.time()
    point = json.loads(cli("backup", "run", STATE["vol"], "--vault", STATE["vault"], "--consistency", "stop", "--json").stdout)["metadata"]["id"]
    p = until("the backup settled", lambda: (lambda p: p if p["status"].get("settled") else None)(get("backup", point)), 1200)
    took = time.time() - start
    cost.end()
    check("criterion 9: a good backup of 1 GB", p["status"]["phase"] == "Succeeded" and p["status"]["sizeBytes"] > 10**9,
          "%d MB, %d s from asking" % (p["status"].get("sizeBytes", 0) // 10**6, took))
    until("the app is Ready again", ready(STATE["dep"]))
    say("the app was back %d s after the backup was asked for" % (time.time() - start))
    whole(STATE["ns"])
    keep(point=point)


def restore():
    """Criterion 9, into a new volume."""
    start = time.time()
    new = json.loads(cli("backup", "restore", STATE["point"], "--environment", STATE["copy"], "--json").stdout)["metadata"]["id"]
    cost = Cost("restore", new)
    cost.start()
    dep2 = create(["deployments"], "writer", ("Environment", STATE["copy"]), {"component": STATE["comp"], "overrides": {"config": SMALL}})
    keep(new=new, dep2=dep2)
    r = until("the restore settled", lambda: (lambda r: r if r.get("settled") else None)(get("volumes", new)["status"].get("restore") or {}), 1200)
    cost.end()
    check("the restore Succeeded", r["phase"] == "Succeeded", cond(get("volumes", new), "Restored").get("message"))
    until("the copy's app is Ready", ready(dep2))
    say("a new volume, from asking to an app that serves: %d s" % (time.time() - start))
    ns2 = place(get("volumes", new))
    keep(ns2=ns2)
    whole(ns2)
    n = sh(ns2, "cd /data && sha256sum -c SUMS 2>&1 | grep -c ': OK$'")
    check("criterion 9: every file's checksum matches", n == "2011", n)
    check("the list of checksums is the original's", sh(STATE["ns"], "sha256sum /data/SUMS") == sh(ns2, "sha256sum /data/SUMS"))


def refused():
    """Criterion 7, removing: the L480 is the primary, so a remove is always
    refused, for that reason alone. Nothing is recorded or started. A refusal
    that names an app's volume ran live on T017's workers (t017-live.log)."""
    n = next(x for x in json.loads(cli("node", "list", "--json").stdout) if x["status"].get("phase") == "Joined")
    keep(node=n["metadata"]["id"])
    r = cli("node", "remove", n["metadata"]["id"], ok=False)
    out = (r.stdout + r.stderr).strip()
    check("a remove is refused", r.returncode != 0 and "can't be removed" in out, out)
    check("the node is still Joined", get("node", STATE["node"])["status"]["phase"] == "Joined")


def drain():
    """An AI assistant asks for a drain, through MCP. It can only ask."""
    p = subprocess.Popen([os.environ["CLI"], "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True, encoding="utf-8")

    def ask(i, method, params):
        p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": i, "method": method, "params": params}) + "\n")
        p.stdin.flush()
        for line in p.stdout:
            if json.loads(line).get("id") == i:
                return json.loads(line)

    ask(1, "initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t018", "version": "1"}})
    p.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
    r = ask(2, "tools/call", {"name": "approvals_request", "arguments": {"verb": "drain", "kind": "Node", "id": STATE["node"], "reason": "T018: only the preview is wanted; it will be rejected"}})
    p.stdin.close()
    p.terminate()
    found = json.loads(cli("approvals", "list", "--json").stdout)
    found = found.get("items", found) if isinstance(found, dict) else found
    a = next((a for a in found if a["spec"]["action"]["target"]["id"] == STATE["node"] and a["spec"]["action"]["verb"] == "drain" and a["status"]["phase"] == "Pending"), None)
    check("the assistant's request is recorded and Pending", a is not None, r if a is None else a["status"]["requestedBy"]["actor"])
    keep(drain=a["metadata"]["id"])


def preview():
    """Criterion 7, draining: the assistant's request, still Pending."""
    a = get("approvals", STATE["drain"])
    vols = a["status"]["preview"].get("appVolumes") or []
    check("the drain waits for a person", a["status"]["phase"] == "Pending" and a["spec"]["action"]["verb"] == "drain")
    say(json.dumps(vols))
    by = {v["environment"]["name"]: v for v in vols}
    check("its preview names the Component, both Environments and the last backup",
          set(by) == {"live", "copy"} and all(v["component"]["name"] == "writer" for v in vols) and by["live"].get("lastBackup") and not by["copy"].get("lastBackup"))
    cli("approvals", "reject", a["metadata"]["id"])
    n = get("node", STATE["node"])
    check("rejected: the node was never cordoned or drained", n["status"]["phase"] == "Joined"
          and not any(x["spec"].get("unschedulable") for x in items("nodes")), get("approvals", a["metadata"]["id"])["status"]["phase"])


def ready_to_reboot():
    keep(boot=open("/proc/sys/kernel/random/boot_id").read().strip(), uid=app_pods(STATE["ns"])[0]["metadata"]["uid"])
    sh(STATE["ns"], "echo before-the-reboot > /data/mine && sync")


def rebooted():
    check("the machine rebooted", open("/proc/sys/kernel/random/boot_id").read().strip() != STATE["boot"])
    until("serendipd answers", lambda: cli("projects", "list", "--json", ok=False).returncode == 0, 600, 3)
    for ns in (STATE["ns"], STATE["ns2"]):
        until("the app runs", lambda: (lambda ps: len(ps) == 1 and all(c.get("ready") for c in ps[0]["status"].get("containerStatuses") or [{}]))(app_pods(ns)), 600, 3)
        whole(ns)
    until("the app is Ready", ready(STATE["dep"]), 600)
    check("criterion 1: the files survive a node reboot", sh(STATE["ns"], "cat /data/mine") == "before-the-reboot")


def end():
    cli("projects", "delete", STATE["proj"], "--cascade")
    until("its namespaces are gone", lambda: not kube("get", "ns", STATE["ns"], STATE["ns2"], "--ignore-not-found"), 300, 3)
    check("no volume is left", not [v for v in json.loads(cli("volumes", "list", "--json").stdout)])
    check("no claim's storage is left", not [p for p in items("pv") if p["spec"]["claimRef"]["namespace"] in (STATE["ns"], STATE["ns2"])])
    until("the pods are as many as before", lambda: len(items("pods", "-A")) <= STATE["pods_before"], 300, 3)
    check("the app and its storage are gone", True)


def unvault():
    cli("backup", "vault", "delete", STATE["vault"])
    until("the vault is gone", lambda: get("backup", "vault", STATE["vault"]) is None, 120)
    for i in STATE["secrets"]:
        cli("secrets", "delete", i)
    check("the vault and its Secrets are gone", not [i for i in STATE["secrets"] if get("secrets", i)])


for name in sys.argv[1:]:
    {"vault": vault, "drain": drain, "unvault": unvault, "bed": bed, "files": files, "backup": backup, "restore": restore, "refused": refused, "preview": preview,
     "ready-to-reboot": ready_to_reboot, "rebooted": rebooted, "end": end}[name]()
    say("DONE " + name)
