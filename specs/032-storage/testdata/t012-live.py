"""Spec 032 T012 live on kind: every storage command once, and what an AI
assistant can and can't do through serendip mcp.

    python t012-live.py CLI WORKDIR ENDPOINT

CLI is signed in as an Owner who may read Secret values. ENDPOINT is an S3
store outside the cluster, its credentials in WORKDIR/garage.env. The app
(t010-writer:1, from t010-writer.Dockerfile) is loaded into kind first.

At the end it compares the commands it ran with those "serendip help" lists,
so a storage command nobody ran fails the run.
"""
import json, os, re, secrets, subprocess, sys, time

CLI, WORK, ENDPOINT = sys.argv[1:4]
env = dict(l.strip().split("=", 1) for l in open(os.path.join(WORK, "garage.env")))
ACCESS, SECRET, BUCKET = (env["GARAGE_DEFAULT_" + k] for k in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
TAG = "t012-" + secrets.token_hex(3)
failed, printed, ran, made = [], [], set(), []


def run(*args, ok=True):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", errors="replace")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:6]), r.stdout, r.stderr))
    return r


commands = sorted((l.split("  ")[1].split(" <")[0].strip() for l in run(CLI, "help").stdout.splitlines() if re.match(r"  (volumes|backup) ", l)), key=len, reverse=True)


def cli(*args, ok=True, keep=True):
    r = run(CLI, *args, ok=ok)
    if keep:
        printed.append(r.stdout + r.stderr)
    line = " ".join(args)
    name = next((c for c in commands if line == c or line.startswith(c + " ")), None)
    if name and r.returncode == 0:
        ran.add(name)
    return r


def say(text):
    line = time.strftime("%H:%M:%S ") + str(text)
    print(line, flush=True)
    with open(os.path.join(WORK, "live.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def check(what, good, detail=""):
    say(("PASS " if good else "FAIL ") + what + ("  %s" % (detail,) if detail != "" else ""))
    if not good:
        failed.append(what)


def until(what, f, limit=300, every=1):
    start = time.time()
    while time.time() - start < limit:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def get(*kind_id):
    r = cli(*kind_id[:-1], "get", kind_id[-1], "--json", ok=False)
    return json.loads(r.stdout) if r.returncode == 0 else None


def write(verb, kind, doc, *args):
    path = os.path.join(WORK, "doc.json")
    json.dump(doc, open(path, "w"))
    return json.loads(cli(*kind, verb, *args, "--file", path, "--json").stdout)


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return write("create", kind.split(), {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def row(id, *command):
    """id's row in the table a person sees."""
    return next((l for l in cli(*command).stdout.splitlines() if l.startswith(id)), "")


def secret(name, value):
    id = create("secrets", TAG + "-" + name, spec={"path": TAG + "/" + name})
    made.append(id)
    path = os.path.join(WORK, "value.json")
    json.dump({"value": value}, open(path, "w"))
    try:
        cli("secrets", "value", "set", id, "--data", "@" + path)
    finally:
        os.remove(path)
    return id


def volume(comp, e):
    return next((v for v in json.loads(cli("volumes", "list", "--json").stdout) if v["spec"].get("component") == comp and v["spec"].get("environment") == e), None)


def settled(*kind_id):
    def f():
        o = get(*kind_id)
        st = o["status"].get("restore") or {} if kind_id[0] == "volumes" else o["status"]
        return o if st.get("settled") else None
    return until("%s settled" % (kind_id,), f, 600)


def kube(*args, ok=True):
    return run("kubectl", "--context", "kind-serendip-t018", *args, ok=ok).stdout


def sh(command, ok=True):
    """Runs command in the app's one running pod."""
    def pod():
        ps = [p for p in json.loads(kube("get", "pods", "-n", ns, "-o", "json"))["items"]
              if not any(l.startswith(("serendip.dev/backup-", "serendip.dev/restore-")) for l in p["metadata"].get("labels") or {})
              and p["status"]["phase"] == "Running" and "deletionTimestamp" not in p["metadata"]]
        return ps[0]["metadata"]["name"] if len(ps) == 1 else None
    return kube("exec", "-n", ns, until("one pod runs", pod, 120), "--", "sh", "-c", command, ok=ok).strip()


class MCP:
    """serendip mcp on stdio: an assistant acting for the signed-in person."""

    def __init__(self):
        self.n = 0
        self.p = subprocess.Popen([CLI, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True, encoding="utf-8")
        self.ask("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t012", "version": "1"}})
        self.send({"method": "notifications/initialized"})

    def send(self, m):
        self.p.stdin.write(json.dumps(dict(m, jsonrpc="2.0")) + "\n")
        self.p.stdin.flush()

    def ask(self, method, params):
        self.n += 1
        self.send({"id": self.n, "method": method, "params": params})
        for l in self.p.stdout:
            m = json.loads(l)
            if m.get("id") == self.n:
                return m
        raise SystemExit("serendip mcp closed")

    def call(self, tool, **args):
        """The tool's text, and whether it was refused."""
        m = self.ask("tools/call", {"name": tool, "arguments": args})
        if "error" in m:
            return json.dumps(m["error"]), True
        text = "".join(c.get("text", "") for c in m["result"]["content"])
        printed.append(text)
        return text, m["result"].get("isError", False)


open(os.path.join(WORK, "live.log"), "w").close()
proj = vault = key = ai = None
try:
    # 1. A vault and its key.
    access, secretkey = secret("access", ACCESS), secret("secret", SECRET)
    vault = create("backup vault", TAG, spec={"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": access, "secretKeySecretId": secretkey})
    out = cli("backup", "vault", "create-key", vault, keep=False).stdout
    key = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", out, re.M).group(1)
    v = get("backup", "vault", vault)
    made.append(v["spec"]["encryptionKeySecretId"])
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", key[-9:])
    until("the vault is Ready", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 90)
    v = get("backup", "vault", vault)
    v["metadata"]["labels"] = {"run": TAG}
    v = write("update", ["backup", "vault"], v, vault)
    check("vault: create, create-key, confirm-key, get, update", v["metadata"]["labels"] == {"run": TAG} and get("backup", "vault", vault)["status"]["keyConfirmed"])
    check("vault: list", "Ready=True" in row(vault, "backup", "vault", "list"), row(vault, "backup", "vault", "list"))

    # 2. An app with a volume, and another size in this Environment.
    proj = create("projects", TAG)
    dev, copy = create("environments", "dev", ("Project", proj)), create("environments", "copy", ("Project", proj))
    app = create("applications", "shop", ("Project", proj))
    comp = create("components", "files", ("Application", app), {"image": "t010-writer:1", "ports": [{"name": "http", "port": 80}],
                  "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 28}]})
    dep = create("deployments", "files", ("Environment", dev), {"component": comp, "overrides": {"volumes": [{"name": "data", "sizeBytes": 1 << 29}],
                 "config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
    v = until("the volume is bound", lambda: (lambda v: v if cond(v, "Bound").get("status") == "True" else None)(volume(comp, dev)))
    vol = v["metadata"]["id"]
    ns = next(c["metadata"]["namespace"] for c in json.loads(kube("get", "pvc", "-A", "-o", "json"))["items"] if c["metadata"]["name"] == v["status"]["claim"])
    check("a volume declared on the Component, sized by the Deployment", v["spec"]["sizeBytes"] == 1 << 29 and v["status"]["attachedTo"] == dep)
    r = row(vol, "volumes", "list")
    check("volumes list: in use, never backed up", "in use, never backed up" in r, r)
    r = cli("volumes", "delete", vol, ok=False)
    check("volumes delete: refused while it's in use", r.returncode == 6 and dep in r.stderr, r.stderr.strip())
    until("the app is Ready", lambda: cond(get("deployments", dep)).get("status") == "True")

    # 3. Backups, both ways.
    live = json.loads(cli("backup", "run", vol, "--vault", vault, "--consistency", "live", "--json").stdout)["metadata"]["id"]
    settled("backup", live)
    point = json.loads(cli("backup", "run", vol, "--vault", vault, "--consistency", "stop", "--json").stdout)["metadata"]["id"]
    settled("backup", point)
    rows = [row(i, "backup", "list", "--volume", vol) for i in (live, point)]
    check("backup run and list: live may be inconsistent, stop is consistent", "may be inconsistent" in rows[0] and ", consistent" in rows[1] and all("Succeeded" in r for r in rows), rows)
    check("backup list --vault: the same two", cli("backup", "list", "--vault", vault).stdout.count("Succeeded, ") == 2)
    r = row(vol, "volumes", "list")
    check("volumes list: the last backup", "last backup 20" in r, r)

    # 4. A policy.
    pol = create("backup policy", TAG, ("Volume", vol), {"vault": vault, "keep": 3, "consistency": "live", "schedule": {"frequency": "weekly", "weekday": "sunday", "at": "02:30", "timeZone": "Europe/Amsterdam"}})
    until("the policy has its next run", lambda: get("backup", "policy", pol)["status"].get("nextRun"), 90)
    p = get("backup", "policy", pol)
    p["spec"]["enabled"] = False
    p = write("update", ["backup", "policy"], p, pol)
    check("policy: create, get, update, list", p["spec"]["enabled"] is False and row(pol, "backup", "policy", "list") != "", row(pol, "backup", "policy", "list"))

    # 5. Into a new volume.
    new = json.loads(cli("backup", "restore", point, "--environment", copy, "--json").stdout)["metadata"]["id"]
    dep2 = create("deployments", "files", ("Environment", copy), {"component": comp, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
    v = settled("volumes", new)
    check("backup restore: a new volume", v["status"]["restore"]["phase"] == "Succeeded" and v["spec"]["environment"] == copy, cond(v, "Restored").get("reason"))
    cli("deployments", "delete", dep2)
    until("the new volume is unattached", lambda: not get("volumes", new)["status"].get("attachedTo"), 180)
    r = row(new, "volumes", "list")
    check("volumes list: unattached", "unattached, never backed up" in r, r)

    # 6. An AI assistant.
    ai = MCP()
    tools = {t["name"]: t for t in ai.ask("tools/list", {})["result"]["tools"]}
    check("MCP: the tool says how to declare a volume", "spec.volumes" in tools["components_create"]["description"] and "spec.overrides.volumes" in tools["deployments_create"]["description"])
    check("MCP: no tool changes a vault or policy, or runs, deletes or restores a backup", not [t for t in tools if t.startswith(("backup", "volumes")) or t in ("recoverypoints_delete",)])
    for path, id in (("volumes", vol), ("backupvaults", vault), ("backuppolicies", pol)):
        l, g = ai.call("resources_list", kind=path), ai.call("resources_get", kind=path, id=id)
        check("MCP: reads " + path, not l[1] and not g[1] and id in l[0] and id in g[0])
    l, g = ai.call("recoverypoints_list", volume=vol), ai.call("recoverypoints_get", id=point)
    check("MCP: reads backups", not l[1] and not g[1] and live in l[0] and point in g[0])
    text, bad = ai.call("components_create", resource={"metadata": {"name": "by-ai", "ownerRefs": [{"kind": "Application", "id": app}]},
                        "spec": {"image": "t010-writer:1", "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 28}]}})
    check("MCP: declares a volume", not bad and json.loads(text)["spec"]["volumes"][0]["name"] == "data")

    text, bad = ai.call("approvals_request", verb="delete", kind="RecoveryPoint", id=live, reason="t012: not needed")
    a = json.loads(text)
    check("MCP: a backup's delete waits for a person", not bad and a["status"]["phase"] == "Pending")
    cli("approvals", "reject", a["metadata"]["id"], "--comment", "t012")
    check("rejected: the backup stays", get("backup", live) is not None)

    sh("echo since > /data/since-the-backup")
    text, bad = ai.call("approvals_request", verb="restore", kind="Volume", id=vol, recoveryPoint=point, reason="t012: an assistant asks")
    a = json.loads(text)
    check("MCP: a restore over a volume waits for a person", not bad and a["status"]["phase"] == "Pending" and not get("volumes", vol)["status"].get("restore") and sh("cat /data/since-the-backup") == "since")
    cli("approvals", "approve", a["metadata"]["id"], "--comment", "t012")
    v = settled("volumes", vol)
    check("approved by the person: it's restored", v["status"]["restore"]["phase"] == "Succeeded" and v["status"]["restore"]["recoveryPoint"] == point and sh("ls /data/since-the-backup", ok=False) == "")

    # 7. Over a volume, from the CLI.
    sh("echo since > /data/since-the-backup")
    a = json.loads(cli("volumes", "restore", vol, "--recoveryPoint", live, "--reason", "t012", "--json").stdout)
    until("the second restore settled", lambda: (lambda r: r.get("settled") and r["recoveryPoint"] == live)(get("volumes", vol)["status"]["restore"]), 600)
    v = get("volumes", vol)
    check("volumes restore: restored, under an Approval", v["status"]["restore"]["phase"] == "Succeeded" and sh("ls /data/since-the-backup", ok=False) == "" and get("approvals", a["metadata"]["id"])["spec"]["action"]["verb"] == "restore")

    # 8. Deletes, and a Volume that isn't an app's.
    r = cli("backup", "policy", "delete", pol)
    check("policy: delete, recorded as an Approval", "Recorded as approval" in r.stderr and get("backup", "policy", pol) is None)
    r = cli("volumes", "delete", new)
    check("volumes delete: an unattached one, recorded as an Approval", "Recorded as approval" in r.stderr)
    until("it's gone", lambda: get("volumes", new) is None, 120)
    r = cli("backup", "delete", live)
    check("backup delete: recorded as an Approval", "Recorded as approval" in r.stderr and get("backup", live) is None)
    plain = create("volumes", TAG, ("Project", proj), {"sizeBytes": 1 << 20})
    v = until("the volume has a status", lambda: (lambda v: v if v["status"].get("conditions") else None)(get("volumes", plain)), 90)
    v["metadata"]["labels"] = {"run": TAG}
    check("volumes create and update", write("update", ["volumes"], v, plain)["metadata"]["labels"] == {"run": TAG})
    cli("volumes", "delete", plain)

    cli("projects", "delete", proj, "--cascade")
    proj = None
    until("the namespace is gone", lambda: not kube("get", "ns", ns, "--ignore-not-found"), 300, 2)

    def vault_gone():
        return cli("backup", "vault", "delete", vault, ok=False).returncode == 0
    until("the vault can be deleted", vault_gone, 300, 5)
    check("vault: delete", get("backup", "vault", vault) is None)
    vault = None
finally:
    if ai:
        ai.p.stdin.close()
        ai.p.wait(10)
    if proj:
        cli("projects", "delete", proj, "--cascade", ok=False)
    if vault:
        say("vault deleted: exit %d" % cli("backup", "vault", "delete", vault, ok=False).returncode)
    for i in made:
        cli("secrets", "delete", i, ok=False)

check("every storage command ran", set(commands) == ran, "%d commands%s" % (len(commands), "" if set(commands) == ran else ", not run: %s" % sorted(set(commands) - ran)))
said = "".join(printed)
check("no credential or key in any other output", TAG in said and not any(x in said for x in (SECRET, ACCESS, key)))
say("FAILED: %s" % failed if failed else "ALL PASSED")
sys.exit(bool(failed))
