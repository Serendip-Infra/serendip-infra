"""Spec 038 T014a live on kind, the source: an app with releases, then a platform backup.

    python t014a-source.py WORKDIR ENDPOINT          the source run
    python t014a-source.py WORKDIR ENDPOINT clean    removes what it made

As t014-source.py, whose helpers it uses: serendipd runs on a copy of
serendip-t018's store, and no other serendipd may run. WORKDIR/bin has both
programs built from the tree under test, WORKDIR/garage/garage.env the S3
store's keys.

Through the API it makes a vault and a Project with one Component, rel-app,
that has two releases: rel-old (env STEP=1) and rel-new (STEP=2). Three
Deployments run it, one per Environment (a Component runs once in each): rel-pinned, pinned to rel-old (a rollback), rel-current,
unpinned (so on rel-new), and rel-orphan, pinned to rel-old too, which
t014a-live.py's seed repins to a release no backup holds. Then the platform
backup's policy, its kit and one platform backup, of format 2. What the
restore half needs is in WORKDIR/t014a-facts.json: the backup, the kit, the
Deployments and the Component's releases in the source cluster, oldest
first. The copy also has the dev store's apps built from source: t014-pub
has a Deployment pinned to a release that was only in serendip-t018.

clean starts the source serendipd again and deletes the Project through
Serendip, then the platform backup, its policy and the vault: the dev
cluster keeps nothing of the run. Run it after t014a-live.py's cleanup.
"""
import json, os, re, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
CLEAN = sys.argv[3:4] == ["clean"]
src = open(os.path.join(HERE, "t007-live.py"), encoding="utf-8").read()
sys.argv = [sys.argv[0], sys.argv[1], sys.argv[2]] + (["clean", json.load(open(os.path.join(sys.argv[1], "t014a-facts.json")))["tag"]] if CLEAN else [])
exec(compile(src[:src.index("# --- the run ---")].replace('"t007-"', '"t014a-"').replace("t007-live.log", "t014a-source.log"), "t007-live.py", "exec"))
src10 = open(os.path.join(HERE, "t010-live.py"), encoding="utf-8").read()
exec(compile(src10[src10.index("def cli3("):src10.index("def mcp(")], "t010-live.py", "exec"))
FACTS = os.path.join(WORK, "t014a-facts.json")
src14 = open(os.path.join(HERE, "t014-source.py"), encoding="utf-8").read()
exec(compile(src14[src14.index("def doc("):src14.index("def pod_of(")] + src14[src14.index("def save_facts("):src14.index("def source():")], "t014-source.py", "exec"))
IMAGE = "t010-writer:1"  # spec 032's app: busybox that sleeps, on the node already
SMALL = {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}


def api(method, path, body=None):
    st, b, _ = http(method, API + path, body, token=KEY)
    if st // 100 != 2:
        raise SystemExit("%s %s: %s %s" % (method, path, st, str(b)[:300]))
    return b


def ready_on(dep):
    d = get("deployments", dep)
    return d if cond(d).get("status") == "True" and d["status"].get("release") else None


def releases_of(comp):
    """The Component's releases in the source cluster, oldest first."""
    rs = [r for r in kget("componentreleases.openchoreo.dev", "-n", "openchoreo-control-plane")["items"]
          if (r["metadata"].get("labels") or {}).get("serendip.dev/id") == comp]
    rs.sort(key=lambda r: (r["metadata"]["creationTimestamp"], r["metadata"]["name"]))
    return [r["metadata"]["name"] for r in rs]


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
    api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": TAG}, "spec": {"principal": {"type": "apiKey", "id": "verifier"}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}})

    def secret(name, v):
        o = api("POST", "/v1/secrets", {"metadata": {"name": TAG + "-" + name}, "spec": {"path": TAG + "/" + name}})
        api("POST", "/v1/secrets/%s/value" % o["metadata"]["id"], {"data": {"value": v}})
        return o["metadata"]["id"]
    vdoc = os.path.join(STATE, "vault.json")
    json.dump({"metadata": {"name": TAG}, "spec": {"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": secret("access", ACCESS), "secretKeySecretId": secret("secret", SECRET)}}, open(vdoc, "w"))
    vault = json.loads(cli("backup", "vault", "create", "--file", vdoc, "--json"))["metadata"]["id"]
    save_facts(vault=vault)
    password = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("backup", "vault", "create-key", vault), re.M).group(1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", password[-9:])
    until("the vault is Ready", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 120, 2)

    # One Component, two releases, three Deployments.
    proj = create("projects", TAG)
    save_facts(project=proj)
    envs = {name: create("environments", name, ("Project", proj)) for name in ("pinned", "current", "orphan")}
    app = create("applications", "shop", ("Project", proj))
    comp = create("components", "rel-app", ("Application", app), {"image": IMAGE, "ports": [{"name": "http", "port": 80}], "env": {"STEP": "1"}})
    deps = {}
    deps["pinned"] = create("deployments", "rel-pinned", ("Environment", envs["pinned"]), {"component": comp, "overrides": SMALL})
    save_facts(component=comp, environments=envs, application=app, deployments=deps)
    old = until("rel-pinned runs the first release", lambda: ready_on(deps["pinned"]), 600, 3)["status"]["release"]
    c = api("GET", "/v1/components/" + comp)
    c["spec"]["env"]["STEP"] = "2"
    api("PUT", "/v1/components/" + comp, c)
    deps["current"] = create("deployments", "rel-current", ("Environment", envs["current"]), {"component": comp, "overrides": SMALL})
    save_facts(deployments=deps)
    new = until("rel-current runs a second release", lambda: (lambda d: d if d and d["status"]["release"] != old else None)(ready_on(deps["current"])), 600, 3)["status"]["release"]
    # rel-pinned is pinned to what it runs, as a rollback leaves it.
    d = api("GET", "/v1/deployments/" + deps["pinned"])
    d["spec"]["release"] = old
    api("PUT", "/v1/deployments/" + deps["pinned"], d)
    deps["orphan"] = create("deployments", "rel-orphan", ("Environment", envs["orphan"]), {"component": comp, "release": old, "overrides": SMALL})
    save_facts(deployments=deps)
    for name, dep in deps.items():
        until("rel-%s is Ready" % name, lambda: ready_on(dep), 600, 3)
    runs = {name: get("deployments", dep)["status"]["release"] for name, dep in deps.items()}
    check("rel-pinned and rel-orphan run the old release, rel-current the new", runs == {"pinned": old, "orphan": old, "current": new}, runs)
    rels = releases_of(comp)
    check("rel-app has its two releases in the source cluster", rels == [old, new], rels)
    say("releases: old %s, new %s; Deployments %s" % (old, new, deps))
    save_facts(releases=rels, old=old, new=new)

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
    check("it's of format 2", (p.get("versions") or {}).get("format") == 2, p.get("versions"))
    # t014-pub's pinned Deployment: its release is in this cluster, so in the backup.
    pub_pinned = {r[0]: r[1] for r in db("select id, json_extract(spec, '$.release') from resources where kind = 'Deployment' and json_extract(spec, '$.component') = '01a1bf9c-74cd-79ee-a1fa-df07e3b57e63' and json_extract(spec, '$.release') is not null")}
    check("t014-pub has a pinned Deployment, its release in the source cluster", pub_pinned and all(
        run("kubectl", "--kubeconfig", KC, "get", "componentreleases.openchoreo.dev", "-n", "openchoreo-control-plane", r, ok=False).returncode == 0 for r in pub_pinned.values()), pub_pinned)
    save_facts(backup=backup, kit=kit_path, vault=vault, prefix=TAG, pub_pinned=pub_pinned, install=db("select instance_id from instance")[0][0])
    say("facts in", FACTS)


def clean():
    """Deletes the Project, its app, the platform backup and the vault, through Serendip."""
    f = json.load(open(FACTS))
    start_source()
    for name, dep in (f.get("deployments") or {}).items():
        code, out, err = cli3("deployments", "delete", dep)
        say("delete rel-%s: %d %s" % (name, code, err.strip()[-120:]))
    until("the deployments are gone", lambda: all(get("deployments", d) is None for d in (f.get("deployments") or {}).values()), 600, 3)
    if f.get("project"):
        code, out, err = cli3("projects", "delete", f["project"], "--cascade")
        say("delete the Project: %d %s" % (code, (out + err).strip()[-200:]))
        until("the Project is gone", lambda: get("projects", f["project"]) is None, 900, 5)
    pb("policy", "delete")
    until("the platform policy is gone", lambda: not db("select 1 from resources where kind='PlatformBackupPolicy'"), 300, 3)
    for p in [r[0] for r in db("select id from resources where kind='PlatformRecoveryPoint'")]:
        pb("delete", p)
    until("the platform backups are gone", lambda: not db("select 1 from resources where kind='PlatformRecoveryPoint'"), 600, 3)
    if f.get("vault"):
        def vault_gone():
            code, out, err = cli3("backup", "vault", "delete", f["vault"])
            say("delete the vault: %d %s" % (code, (out + err).strip()[-200:]))
            return code == 0 or get("backup", "vault", f["vault"]) is None
        until("the vault is deleted", vault_gone, 600, 15)
    ids = {f.get(k) for k in ("project", "application", "component")} | set((f.get("deployments") or {}).values()) | set((f.get("environments") or {}).values())
    ids.discard(None)
    kinds = [k for k in kube("api-resources", "--verbs=list", "-o", "name").split() if "openchoreo" in k]

    def objects():
        return [(o["kind"], o["metadata"]["name"]) for k in kinds for o in kget(k, "-A")["items"]
                if (o["metadata"].get("labels") or {}).get("serendip.dev/id") in ids]
    try:
        until("the run's platform objects are gone", lambda: not objects(), 900, 10)
    except SystemExit:
        pass
    check("no platform object of the run is left on the dev cluster", not objects(), objects())


try:
    clean() if CLEAN else source()
finally:
    kill()
say("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(1 if failed else 0)
