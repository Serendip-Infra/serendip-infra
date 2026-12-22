"""Spec 038 T014 live on kind, the source: apps with volumes, then a platform backup.

    python t014-source.py WORKDIR ENDPOINT          the source run
    python t014-source.py WORKDIR ENDPOINT clean    removes what it made

As t010-live.py, whose helpers it uses: serendipd runs on a copy of
serendip-t018's store, and no other serendipd may run. WORKDIR/bin has both
programs built, WORKDIR/garage/garage.env the S3 store's keys.

Through the CLI it makes a vault, a Project with three apps that each write a
1 MiB file of random bytes to a volume, a backup of two of those volumes, the
platform backup's policy, its recovery kit and one platform backup. What the
restore half (t014-live.py) needs is in WORKDIR/t014-facts.json: the backup,
the kit's path, the volumes and their files' checksums. The copy also has the
dev store's two apps built from source, t014-pub and t014-priv.

clean starts the source serendipd again and deletes the Project through
Serendip, with its apps, volumes and backups, then the vault: the dev cluster
keeps nothing of the run. Run it after t014-live.py's cleanup.
"""
import json, os, re, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
CLEAN = sys.argv[3:4] == ["clean"]
src = open(os.path.join(HERE, "t007-live.py"), encoding="utf-8").read()
# clean runs as the source run's TAG, so it finds its state.
sys.argv = [sys.argv[0], sys.argv[1], sys.argv[2]] + (["clean", json.load(open(os.path.join(sys.argv[1], "t014-facts.json")))["tag"]] if CLEAN else [])
exec(compile(src[:src.index("# --- the run ---")].replace('"t007-"', '"t014-"').replace("t007-live.log", "t014-source.log"), "t007-live.py", "exec"))
src10 = open(os.path.join(HERE, "t010-live.py"), encoding="utf-8").read()
exec(compile(src10[src10.index("def cli3("):src10.index("def mcp(")], "t010-live.py", "exec"))
FACTS = os.path.join(WORK, "t014-facts.json")
IMAGE = "t010-writer:1"  # spec 032's app: busybox that sleeps, on the node already


def doc(kind, verb, body, *args):
    path = os.path.join(STATE, "doc.json")
    json.dump(body, open(path, "w"))
    return json.loads(cli(*kind.split(), verb, *args, "--file", path, "--json"))


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return doc(kind, "create", {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def get(*kind_id):
    code, out, _ = cli3(*kind_id[:-1], "get", kind_id[-1], "--json")
    return json.loads(out) if code == 0 else None


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def pod_of(ns, claim):
    """The app's one running pod that mounts claim: the apps share a namespace."""
    ps = [p for p in kget("pods", "-n", ns)["items"]
          if not any(l.startswith(("serendip.dev/backup-", "serendip.dev/restore-")) for l in p["metadata"].get("labels") or {})
          and p["status"]["phase"] == "Running" and "deletionTimestamp" not in p["metadata"]
          and any((v.get("persistentVolumeClaim") or {}).get("claimName") == claim for v in p["spec"].get("volumes") or [])]
    return ps[0]["metadata"]["name"] if len(ps) == 1 else None


def save_facts(**f):
    """Written as the run goes, so clean can undo one cut short."""
    old = json.load(open(FACTS)) if os.path.exists(FACTS) else {}
    if old.get("tag") != TAG:
        old = {"tag": TAG, "state": STATE}
    old.update(f)
    json.dump(old, open(FACTS, "w"), indent=1)


def start_source():
    try:
        http("GET", API + "/healthz")
        raise SystemExit("a serendipd already answers at " + API)
    except OSError:
        pass
    serve()
    until("the platform is ready", ready, 600, 2)


def source():
    import shutil, sqlite3
    os.makedirs(os.path.join(STATE, "bin"))
    shutil.copy(os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(STATE, "bin"))
    s, t = sqlite3.connect(os.path.join(DEV, "t023.db")), sqlite3.connect(DB)
    s.backup(t), s.close(), t.close()
    shutil.copy(os.path.join(DEV, "openbao-init.json"), CREDS)
    with open(os.path.join(STATE, "dev-up.env"), "w", newline="\n") as f:
        f.write("Kubeconfig=%s\nDb=serendipd.db\nOpenBaoCredentials=openbao-init.json\nApiKeysFile=%s\nAddr=127.0.0.1:8088\n" % (KC, os.path.join(DEV, "t023-keys.env")))
    start_source()
    roles = {r["metadata"]["name"]: r["metadata"]["id"] for r in json.loads(cli("access", "roles", "list", "--json"))}
    http("POST", API + "/v1/authorization/roleAssignments", {"metadata": {"name": TAG}, "spec": {"principal": {"type": "apiKey", "id": "verifier"}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}}, token=KEY)

    def secret(name, v):
        o = http("POST", API + "/v1/secrets", {"metadata": {"name": TAG + "-" + name}, "spec": {"path": TAG + "/" + name}}, token=KEY)
        st, body, _ = http("POST", API + "/v1/secrets/%s/value" % o[1]["metadata"]["id"], {"data": {"value": v}}, token=KEY)
        if st // 100 != 2:
            raise SystemExit("write a Secret's value: %s %s" % (st, body))
        return o[1]["metadata"]["id"]
    vdoc = os.path.join(STATE, "vault.json")
    json.dump({"metadata": {"name": TAG}, "spec": {"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": secret("access", ACCESS), "secretKeySecretId": secret("secret", SECRET)}}, open(vdoc, "w"))
    vault = json.loads(cli("backup", "vault", "create", "--file", vdoc, "--json"))["metadata"]["id"]
    password = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("backup", "vault", "create-key", vault), re.M).group(1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", password[-9:])
    until("the vault is Ready", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 120, 2)

    # Three apps, each with a volume and a file in it.
    save_facts(vault=vault)
    proj = create("projects", TAG)
    save_facts(project=proj)
    env_id = create("environments", "dev", ("Project", proj))
    app = create("applications", "shop", ("Project", proj))
    apps = {}
    for name in ("restore", "empty", "later"):
        comp = create("components", "vol-" + name, ("Application", app), {"image": IMAGE, "ports": [{"name": "http", "port": 80}],
                      "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 26}]})
        dep = create("deployments", "vol-" + name, ("Environment", env_id), {"component": comp,
                     "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
        apps[name] = {"component": comp, "deployment": dep}
        save_facts(apps=apps)
    for name, a in apps.items():
        until("vol-%s is Ready" % name, lambda: cond(get("deployments", a["deployment"])).get("status") == "True", 600, 3)
        vol = until("vol-%s's volume is bound" % name, lambda: next((v for v in json.loads(cli("volumes", "list", "--json"))
                    if v["spec"].get("component") == a["component"] and cond(v, "Bound").get("status") == "True"), None), 300, 2)
        a["volume"], claim = vol["metadata"]["id"], vol["status"]["claim"]
        ns = next(c["metadata"]["namespace"] for c in kget("pvc", "-A")["items"] if c["metadata"]["name"] == claim)
        pod = until("vol-%s's pod" % name, lambda: pod_of(ns, claim), 120, 2)
        out = kube("exec", "-n", ns, pod, "--", "sh", "-c", "head -c 1048576 /dev/urandom > /data/payload && sha256sum /data/payload")
        a["sha256"] = out.split()[0]
        save_facts(apps=apps)
        say("vol-%s: volume %s, claim %s in %s, payload %s" % (name, a["volume"], claim, ns, a["sha256"][:16]))
    # Backups of two of the volumes; vol-empty has none.
    for name in ("restore", "later"):
        code, out, err = cli3("backup", "run", apps[name]["volume"], "--vault", vault, "--consistency", "stop", "--json")
        if code:
            raise SystemExit("backup run: " + err)
        point = json.loads(out)["metadata"]["id"]
        p = until("vol-%s's backup settles" % name, lambda: (lambda o: o if o and o["status"].get("settled") else None)(get("backup", point)), 900, 3)
        check("vol-%s's backup succeeds" % name, p["status"].get("phase") == "Succeeded", p["status"].get("phase"))
        apps[name]["backup"] = point

    # The platform backup.
    pdoc = os.path.join(STATE, "policy.json")
    json.dump({"metadata": {"name": "platform"}, "spec": {"vault": vault, "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 3}}, open(pdoc, "w"))
    until("the policy is saved", lambda: pb("policy", "set", "--policy", "@" + pdoc)[0] == 0, 120, 3)
    code, kit, err = pb("kit", "create")
    kit_path = os.path.join(STATE, "kit.txt")
    open(kit_path, "w", encoding="utf-8", newline="\n").write(kit)
    pb("kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", kit, re.M).group(1))
    code, out, err = pb("run", "--json")
    backup = json.loads(out)["metadata"]["id"]
    p, c = ended(backup, 600)
    if not check("the platform backup succeeds", p.get("phase") == "Succeeded", c.get("message")):
        raise SystemExit("no platform backup")
    save_facts(backup=backup, kit=kit_path, vault=vault, prefix=TAG, project=proj, environment=env_id, application=app, apps=apps,
               install=db("select instance_id from instance")[0][0])
    say("facts in", FACTS)


def clean():
    """Deletes the Project, its apps, volumes and backups, through Serendip."""
    f = json.load(open(FACTS))
    start_source()
    f.setdefault("apps", {})
    for name, a in f["apps"].items():
        code, out, err = cli3("deployments", "delete", a["deployment"])
        say("delete vol-%s's deployment: %d %s" % (name, code, err.strip()[-120:]))
    until("the deployments are gone", lambda: all(get("deployments", a["deployment"]) is None for a in f["apps"].values()), 600, 3)
    if f.get("project"):
        code, out, err = cli3("projects", "delete", f["project"], "--cascade")
        say("delete the Project: %d %s" % (code, (out + err).strip()[-200:]))
        until("the Project is gone", lambda: get("projects", f["project"]) is None, 900, 5)
        until("its volumes are gone", lambda: not [v for v in json.loads(cli("volumes", "list", "--json")) if v["spec"].get("component") in {a["component"] for a in f["apps"].values()}], 900, 5)
    code, out, err = pb("policy", "delete")
    until("the platform policy is gone", lambda: not db("select 1 from resources where kind='PlatformBackupPolicy'"), 300, 3)
    for p in [r[0] for r in db("select id from resources where kind='PlatformRecoveryPoint'")]:
        pb("delete", p)
    until("the platform backups are gone", lambda: not db("select 1 from resources where kind='PlatformRecoveryPoint'"), 600, 3)
    if f.get("vault"):
        # Refused while its backups are still being deleted from it.
        def vault_gone():
            code, out, err = cli3("backup", "vault", "delete", f["vault"])
            say("delete the vault: %d %s" % (code, (out + err).strip()[-200:]))
            return code == 0 or get("backup", "vault", f["vault"]) is None
        until("the vault is deleted", vault_gone, 600, 15)
    def left():
        return [p["metadata"]["name"] for p in kget("pvc", "-A")["items"] if any(a.get("volume", "-") in p["metadata"]["name"] for a in f["apps"].values())]
    # The deletes' clean-ups remove the storage after the records go.
    try:
        until("the run's storage is gone from the cluster", lambda: not left(), 900, 5)
    except SystemExit:
        pass
    left = left()
    ids = {f.get(k) for k in ("project", "environment", "application")} | {a[k] for a in f["apps"].values() for k in ("component", "deployment")}
    kinds = [k for k in kube("api-resources", "--verbs=list", "-o", "name").split() if "openchoreo" in k]

    def objects():
        return [(o["kind"], o["metadata"]["name"]) for k in kinds for o in kget(k, "-A")["items"]
                if (o["metadata"].get("labels") or {}).get("serendip.dev/id") in ids]
    try:
        until("the run's platform objects are gone", lambda: not objects(), 900, 10)
    except SystemExit:
        pass
    check("no platform object of the run is left on the dev cluster", not objects(), objects())
    check("no volume of the run is left on the dev cluster", not left, left)


try:
    clean() if CLEAN else source()
finally:
    kill()
say("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(1 if failed else 0)
