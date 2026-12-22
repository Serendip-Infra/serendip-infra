"""Spec 038 T018 live: the disaster test (criteria 4 and 13; criterion 16 is t018-k3s.py).

    python t018-live.py WORKDIR STAGE...

Stages, in order:
  source   a throwaway kind cluster, serendip-t038s, and a new install of Serendip on it
  seed     people, Secrets, a vault, three apps (a volume, a Secret, built from source) and an app backup
  backup   the platform backup's policy, its recovery kit and one platform backup
  before   what is true before: sign-ins and what each person may do, Secrets, files, the audit log
  destroy  stops serendipd, deletes the cluster and the whole state folder: only the kit is kept
  target   a new kind cluster, serendip-t038t, and an empty state folder
  restore  `serendipd restore` as operations.md "Recovering from a lost machine" says, answering "restore"
  start    the restored settings (restored-settings.env) with this machine's, then serendipd
  paused   sign-in while paused, and the review
  resume   the resume, by the CLI, each volume left at its default
  after    criterion 4: people and roles, Secrets, apps and their files, the audit log
  newkit   the procedure's last step: a new kit, confirmed, and a platform backup of the restored
           install (t018-k3s.py restores it onto K3s)
  leaks    criterion 13: every test secret searched for in the logs, the audit log, the API's
           answers and the CLI's output
  cleanup  deletes the target cluster

WORKDIR/bin has serendipd.exe and serendip.exe built from the tree under test.
The vault is the S3 store t038-garage (keys in D:\\t038\\garage\\garage.env),
reached by pods and this machine at 192.168.56.1:3900, under a new prefix.

Test data only. Passwords, Secret values and keys are random, made here, and
stay in WORKDIR (facts.json, kit.txt), never in this log: the log says
whether things match, and counts. Only one cluster of this run exists at a
time; no other cluster is touched. serendip-t018 must be stopped meanwhile
(memory), and no other serendipd may use port 8098.

What isn't Serendip's state and so is kept across the destroy: the kit
(kit.txt), the harness's own API key (the operator's, as a script's would
be; the restore brings its setting back), the test facts (the tester's
knowledge, never given to Serendip), and the app images: imported onto each
new node, standing in for a registry, since kind can't pull local images.
"""
import base64, hashlib, json, os, re, secrets, shutil, socket, sqlite3, subprocess, sys, time, urllib.error, urllib.parse, urllib.request

WORK = os.path.abspath(sys.argv[1])
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
SRC_CLUSTER, DST_CLUSTER = "serendip-t038s", "serendip-t038t"
PORT, GATEWAY = 8098, 30098
API = "http://127.0.0.1:%d" % PORT
STATE = os.path.join(WORK, "state")
KC, DB, CREDS = os.path.join(STATE, "kubeconfig"), os.path.join(STATE, "serendipd.db"), os.path.join(STATE, "openbao-init.json")
FACTS, KIT, KEYFILE = os.path.join(WORK, "facts.json"), os.path.join(WORK, "kit.txt"), os.path.join(WORK, "api-key")
EVID = os.path.join(WORK, "evidence")
SERENDIPD, CLI = os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(WORK, "bin", "serendip.exe")
LOG = os.path.join(WORK, "t018-live.log")
NS_ID, NS_SYS = "serendip-identity", "serendip-system"
GARAGE = dict(l.strip().split("=", 1) for l in open(r"D:\t038\garage\garage.env") if "=" in l)
ENDPOINT = "http://192.168.56.1:3900"
IMAGES = ("t038-writer:1", "nginx:1.27-alpine", "alpine:3")
SMALL = {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}
CAPS = ("application-platform", "storage", "secrets", "identity", "gateway")
failures = []


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(LOG, "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def check(what, ok, detail=""):
    say(("PASS " if ok else "FAIL ") + what, ("(%s)" % (detail,)) if detail != "" else "")
    if not ok:
        failures.append(what)
    return ok


def record(name, text):
    """Keeps what Serendip answered, for the leak search."""
    os.makedirs(EVID, exist_ok=True)
    with open(os.path.join(EVID, name), "a", encoding="utf-8", newline="\n") as f:
        f.write(text if text.endswith("\n") else text + "\n")


def run(*args, ok=True, env=None, stdin=None, raw=False):
    r = subprocess.run(args, capture_output=True, env=env, input=stdin)
    out, err = (r.stdout if raw else r.stdout.decode("utf-8", "replace")), r.stderr.decode("utf-8", "replace")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(str(a) for a in args[:8]), "" if raw else out[-2500:], err[-2500:]))
    return subprocess.CompletedProcess(args, r.returncode, out, err)


def clean_env():
    return {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}


def kube(*args, ok=True, stdin=None):
    return run("kubectl", "--kubeconfig", KC, *args, ok=ok, stdin=stdin).stdout


def kget(*args):
    return json.loads(kube("get", *args, "-o", "json"))


def facts(**new):
    f = json.load(open(FACTS)) if os.path.exists(FACTS) else {}
    if new:
        f.update(new)
        json.dump(f, open(FACTS, "w"), indent=1)
    return f


def key():
    return open(KEYFILE).read().strip()


def cli(*args, ok=True, keep=True):
    """The CLI as the harness's API key. keep=False only for the kit, shown once."""
    r = run(CLI, *args, ok=False, env=dict(clean_env(), SERENDIP_SERVER=API, SERENDIP_API_KEY=key(), SERENDIP_CONFIG_DIR=os.path.join(WORK, "cli")))
    if keep:
        record("cli.txt", "$ serendip %s -> %d\n%s%s" % (" ".join(args), r.returncode, r.stdout, r.stderr))
    if ok and r.returncode:
        raise SystemExit("serendip %s: %s" % (" ".join(args), (r.stdout + r.stderr)[-1500:]))
    return r


def until(what, f, limit=600, every=2):
    end = time.time() + limit
    while time.time() < end:
        try:
            v = f()
        except (OSError, ValueError, KeyError, TypeError):  # a probe that fails is "not yet"
            v = None
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def q(sql, *args):
    c = sqlite3.connect("file:%s?mode=ro" % DB.replace("\\", "/"), uri=True)
    try:
        return c.execute(sql, args).fetchall()
    finally:
        c.close()


# T001's sign-in helpers, as they are: http, sign_in, Forward, who.
_t001 = open(os.path.join(HERE, "t001-1-comeback.py"), encoding="utf-8").read()
exec(compile(_t001[_t001.index("class NoRedirect"):_t001.index("def value_matches")] + _t001[_t001.index("def admin_password"):_t001.index("def who(")], "t001-1-comeback.py", "exec"))
_http = http


def http(method, url, body=None, token=None, form=False):
    """T001's http, keeping every answer of serendipd's API but a Secret's value."""
    st, b, h = _http(method, url, body, token, form)
    if url.startswith(API) and not re.search(r"/v1/secrets/[^/]+/value", url):
        record("api.jsonl", json.dumps({"method": method, "path": url[len(API):], "status": st, "body": b}))
    return st, b, h


def api(method, path, body=None, want=2):
    st, b, _ = http(method, API + path, body, token=key())
    if st // 100 != want:
        raise SystemExit("%s %s: %s %s" % (method, path, st, str(b)[:400]))
    return b


def create(path, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return api("POST", path, {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def items(b):
    """A list's answer: a bare list, or one under "items"."""
    return b.get("items") or [] if isinstance(b, dict) else (b or [])


def get(path):
    st, b, _ = http("GET", API + path, token=key())
    return b if st == 200 else None


def cond(o, t="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == t), {})


def readiness():
    r = cli("readiness", "--json", ok=False, keep=False)
    return json.loads(r.stdout) if r.returncode == 0 else {}


def platform_ready():
    return all(readiness().get(x, {}).get("ready") for x in CAPS)


# --- clusters and serendipd ---------------------------------------------------
def make_cluster(name):
    if name in run("kind", "get", "clusters").stdout.split():
        raise SystemExit(name + " exists")
    os.makedirs(STATE, exist_ok=True)
    with open(os.path.join(STATE, "kind.yaml"), "w", newline="\n") as f:
        f.write(open(os.path.join(REPO, "profiles", "edge-1", "bench", "kind-t470.yaml"), encoding="utf-8").read().replace("30080", str(GATEWAY)))
    run("kind", "create", "cluster", "--name", name, "--image", "kindest/node:v1.34.0", "--config", os.path.join(STATE, "kind.yaml"), "--kubeconfig", KC, "--wait", "180s")
    cache = os.path.join(REPO, "profiles", "edge-1", "bench", "registry-cache.sh").replace("\\", "/")
    if run("bash", cache, "running", ok=False).returncode == 0:
        run("bash", cache, "wire", name)
    for image in IMAGES:  # kind load fails here: docker save, then ctr import
        tar = os.path.join(WORK, re.sub(r"\W", "_", image) + ".tar")
        if not os.path.exists(tar):
            run("docker", "save", "-o", tar, image)
        with open(tar, "rb") as f:
            subprocess.run(["docker", "exec", "-i", name + "-control-plane", "ctr", "-n", "k8s.io", "images", "import", "-"], stdin=f, check=True, stdout=subprocess.DEVNULL)
    say("cluster", name, "made, images on its node:", ", ".join(IMAGES))


def pid_alive(pid):
    return "serendipd" in run("tasklist", "/FI", "PID eq %s" % pid).stdout


def stop():
    p = os.path.join(STATE, "serendipd.pid")
    if not os.path.exists(p):
        return
    pid = open(p).read().strip()
    if pid_alive(pid):
        run("taskkill", "/F", "/PID", pid)
        until("serendipd is gone", lambda: not pid_alive(pid), 30, 0.3)
    say("serendipd stopped (PID %s)" % pid)


def port_free():
    s = socket.socket()
    try:
        return s.connect_ex(("127.0.0.1", PORT)) != 0
    finally:
        s.close()


# --- part A: the source ---------------------------------------------------------
def source():
    if not port_free():
        raise SystemExit("something listens on %d already" % PORT)
    if os.path.exists(STATE):
        raise SystemExit(STATE + " exists")
    make_cluster(SRC_CLUSTER)
    os.makedirs(os.path.join(STATE, "bin"))
    shutil.copy(SERENDIPD, os.path.join(STATE, "bin", "serendipd.exe"))
    if not os.path.exists(KEYFILE):
        open(KEYFILE, "w").write(secrets.token_hex(24))
    open(os.path.join(STATE, "api-keys.env"), "w").write("t018=%s\n" % key())
    open(os.path.join(STATE, "dev-up.env"), "w").write("Kubeconfig=kubeconfig\nAddr=127.0.0.1:%d\nGatewayNodePort=%d\n" % (PORT, GATEWAY))
    t0 = time.time()
    path = os.path.join(STATE, "dev-up.log")
    with open(path, "w") as f:
        code = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"),
                                "-StateDir", STATE, "-Cluster", SRC_CLUSTER, "-NoBuild"], stdout=f, stderr=f, stdin=subprocess.DEVNULL, env=clean_env())
    if code:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read()[-3000:])
    until("the platform is ready", platform_ready, 1800, 5)
    say("a new install on %s: the platform is ready %d s after the start" % (SRC_CLUSTER, time.time() - t0))


def make_person(t, username):
    pw = "T018-" + secrets.token_urlsafe(18)
    st, me, _ = _http("GET", t.base + "/users?limit=5", token=t.token)
    ou, typ = me["users"][0].get("ouId"), me["users"][0].get("type")
    st, u, _ = _http("POST", t.base + "/users", {"ouId": ou, "type": typ, "attributes": {"username": username, "password": pw, "email": username + "@example.com", "name": username.title()}}, token=t.token)
    if st != 201:
        raise SystemExit("make %s: %s" % (username, st))
    return u["id"], pw


def secret(name, data):
    sid = create("/v1/secrets", name, None, {"path": "t018/" + name})
    st, b, _ = http("POST", API + "/v1/secrets/%s/value" % sid, {"data": data}, token=key())
    if st // 100 != 2:
        raise SystemExit("write %s's value: %s" % (name, st))
    return sid


def ts(t):
    """A condition's time, as seconds."""
    import datetime
    return datetime.datetime.fromisoformat(re.sub(r"(\.\d{6})\d+", r"\1", t).replace("Z", "+00:00")).timestamp()


def release_pod(release):
    """The running pod of an app's release: the platform labels it with the release's Component name."""
    comp = release.rsplit("-", 1)[0]
    ps = [(p["metadata"]["namespace"], p["metadata"]["name"]) for p in kget("pods", "-A", "-l", "openchoreo.dev/component=" + comp)["items"]
          if p["status"].get("phase") == "Running" and "deletionTimestamp" not in p["metadata"]]
    return ps[0] if len(ps) == 1 else None


def app_pod(component, claim=None):
    """The app's one running pod that mounts a volume's claim."""
    pods = []
    for p in kget("pods", "-A")["items"]:
        md, labels = p["metadata"], p["metadata"].get("labels") or {}
        if p["status"].get("phase") != "Running" or "deletionTimestamp" in md:
            continue
        if any(l.startswith(("serendip.dev/backup-", "serendip.dev/restore-")) for l in labels):
            continue
        claims = [(v.get("persistentVolumeClaim") or {}).get("claimName") for v in p["spec"].get("volumes") or []]
        if claim in claims:
            pods.append((md["namespace"], md["name"]))
    return pods[0] if len(pods) == 1 else None


def seed():
    roles = {r["spec"]["roleName"]: r["metadata"]["id"] for r in items(api("GET", "/v1/authorization/roleDefinitions"))}
    api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": "t018-secrets"}, "spec": {"principal": {"type": "apiKey", "id": "t018"}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}})
    # Secrets: three of the person's, and the vault's two store keys.
    values = {n: secrets.token_hex(20) for n in ("greeting", "db-password", "api-token")}
    sids = {n: secret(n, {"word": v}) for n, v in values.items()}
    access, secret_key = secret("vault-access", {"value": GARAGE["GARAGE_DEFAULT_ACCESS_KEY"]}), secret("vault-secret", {"value": GARAGE["GARAGE_DEFAULT_SECRET_KEY"]})
    prefix = "t018-" + secrets.token_hex(3)
    vault = create("/v1/backupvaults", prefix, None, {"endpoint": ENDPOINT, "bucket": GARAGE["GARAGE_DEFAULT_BUCKET"], "prefix": prefix, "region": "garage", "accessKeySecretId": access, "secretKeySecretId": secret_key})
    r = cli("backup", "vault", "create-key", vault, keep=False)  # the vault's key, shown once
    password = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", r.stdout, re.M).group(1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", password[-9:])
    until("the vault is Ready", lambda: cond(get("/v1/backupvaults/" + vault)).get("status") == "True", 180, 2)
    facts(values=values, secrets=sids, vault=vault, prefix=prefix, vault_key=password)
    # The apps: Project shop, Environment production, Application store.
    proj = create("/v1/projects", "shop")
    env = create("/v1/environments", "production", ("Project", proj))
    app = create("/v1/applications", "store", ("Project", proj))
    builds = create("/v1/provider-instances", "builds", None, {"capabilityId": "build", "providerId": "openchoreo-workflow-plane"})
    http80 = [{"name": "http", "port": 80}]
    specs = {
        "volume": {"image": "t038-writer:1", "ports": http80, "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 28}]},
        "secret": {"image": "nginx:1.27-alpine", "ports": http80, "secretEnv": [{"env": "WORD", "secret": sids["greeting"], "key": "word"}]},
        "source": {"source": {"repository": "https://github.com/serendipinfra/serendip-t014-public"}, "ports": http80},
    }
    apps = {}
    for name, spec in specs.items():
        if name == "source":
            until("the builds package is Ready", lambda: cond(get("/v1/provider-instances/" + builds)).get("status") == "True", 900, 3)
        comp = create("/v1/components", name, ("Application", app), spec)
        apps[name] = {"component": comp, "deployment": create("/v1/deployments", name, ("Environment", env), {"component": comp, "overrides": SMALL})}
    facts(project=proj, environment=env, application=app, apps=apps)
    for name, a in apps.items():
        until(name + " is Ready", lambda: cond(get("/v1/deployments/" + a["deployment"])).get("status") == "True", 1800, 3)
        say("app", name, "is Ready")
    # People: ana, Reader at /; bo, Contributor at the Project.
    people = {}
    with Forward() as t:
        for user, role, scope in (("ana", "Reader", {}), ("bo", "Contributor", {"kind": "Project", "id": proj})):
            pid, pw = make_person(t, user)
            api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": "t018-" + user}, "spec": {"principal": {"type": "person", "id": pid}, "roleDefinitionId": roles[role], "scope": scope}})
            people[user] = {"id": pid, "password": pw, "role": role}
    people["admin"] = {"id": None, "password": admin_password(), "role": "Owner"}
    facts(people=people)
    say("people: ana (Reader at /), bo (Contributor at Project shop), admin")
    # The volume's files, then an app backup of it.
    vol = until("the volume is bound", lambda: next((v for v in items(api("GET", "/v1/volumes"))
                if v["spec"].get("component") == apps["volume"]["component"] and cond(v, "Bound").get("status") == "True"), None), 300, 2)
    ns, pod = until("the volume app's pod", lambda: app_pod(None, vol["status"]["claim"]), 120, 2)
    out = kube("exec", "-n", ns, pod, "--", "sh", "-c", "head -c 1048576 /dev/urandom > /data/payload && mkdir -p /data/notes && "
               "echo t018 written $(date -u) > /data/notes/first.txt && cd /data && sha256sum payload notes/first.txt")
    files = {l.split()[1]: l.split()[0] for l in out.strip().splitlines()}
    r = cli("backup", "run", vol["metadata"]["id"], "--vault", vault, "--consistency", "stop", "--json")
    point = json.loads(r.stdout)["metadata"]["id"]
    p = until("the app backup settles", lambda: (lambda o: o if o and o["status"].get("settled") else None)(get("/v1/recoverypoints/" + point)), 900, 3)
    check("the volume's app backup succeeds", p["status"].get("phase") == "Succeeded", p["status"].get("phase"))
    facts(volume=vol["metadata"]["id"], files=files, app_backup=point)
    say("the volume's files:", {k: v[:12] for k, v in files.items()}, "backed up as", point)


def backup():
    f = facts()
    pdoc = os.path.join(WORK, "policy.json")
    json.dump({"metadata": {"name": "platform"}, "spec": {"vault": f["vault"], "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 7}}, open(pdoc, "w"))
    until("the policy is saved", lambda: cli("platform-backup", "policy", "set", "--policy", "@" + pdoc, ok=False).returncode == 0, 180, 3)
    r = cli("platform-backup", "kit", "create", keep=False)  # the kit, the one time it's shown
    open(KIT, "w", encoding="utf-8", newline="\n").write(r.stdout)
    say("the kit is in", KIT, "(%d lines; not logged)" % len(r.stdout.splitlines()))
    cli("platform-backup", "kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", r.stdout, re.M).group(1))
    r = cli("platform-backup", "run", "--json")
    bid = json.loads(r.stdout)["metadata"]["id"]

    def settled():
        b = get("/v1/platformbackup/backups/" + bid)
        return b if b and b["status"].get("settled") else None
    b = until("the platform backup settles", settled, 900, 3)
    check("the platform backup succeeds", b["status"].get("phase") == "Succeeded", cond(b).get("message"))
    h = api("GET", "/v1/availability").get("platformBackup") or {}
    check("the platform's availability says BackedUp", h.get("reason") == "BackedUp", h)
    install = q("select instance_id from instance")[0][0]
    facts(backup=bid, install=install, made=b["status"].get("finishedAt"))
    say("platform backup", bid, "of install", install, "parts:", sorted((b["status"].get("parts") or {}).keys()) if isinstance(b["status"].get("parts"), dict) else b["status"].get("parts"))


def may(token):
    """What serendipd lets a token do. Empty bodies, so nothing is made."""
    proj = facts()["project"]
    return {"GET project": http("GET", API + "/v1/projects/" + proj, token=token)[0],
            "GET roleAssignments": http("GET", API + "/v1/authorization/roleAssignments", token=token)[0],
            "POST environment in project": http("POST", API + "/v1/environments", {"metadata": {"ownerRefs": [{"kind": "Project", "id": proj}]}}, token=token)[0],
            "POST project": http("POST", API + "/v1/projects", {}, token=token)[0],
            "POST backupvault": http("POST", API + "/v1/backupvaults", {}, token=token)[0]}


def sign_ins(label):
    out = {}
    for user, p in facts()["people"].items():
        tok, why = sign_in(issuer(), user, p["password"])
        out[user] = may(tok) if tok else None
        check("%s: %s signs in with the password from before the backup" % (label, user), bool(tok), "" if tok else why)
    return out


def state(label):
    """What criterion 4 compares, read through the API (values only as checksums)."""
    f = facts()
    sums = {}
    for n, sid in f["secrets"].items():
        st, v, _ = http("GET", API + "/v1/secrets/%s/value" % sid, token=key())
        sums[n] = hashlib.sha256(v["data"]["word"].encode()).hexdigest() if st == 200 else st
    assignments = sorted([a["metadata"]["id"], a["spec"]["principal"]["id"], a["spec"]["roleDefinitionId"], json.dumps(a["spec"].get("scope") or {}, sort_keys=True)]
                         for a in items(api("GET", "/v1/authorization/roleAssignments")))
    audit = [list(r) for r in q("select id, at from audit_log order by id")]
    return {"sums": sums, "assignments": assignments, "audit": audit}


def before():
    s = state("before")
    want = {n: hashlib.sha256(v.encode()).hexdigest() for n, v in facts()["values"].items()}
    check("before: every Secret's value matches its checksum", s["sums"] == want)
    facts(before=s, may_before=sign_ins("before"))
    say("before: %d role assignments, %d audit rows" % (len(s["assignments"]), len(s["audit"])))


def destroy():
    f = facts()
    for k in ("backup", "install", "before", "may_before", "files"):
        if k not in f:
            raise SystemExit("no %s yet: run seed, backup and before first" % k)
    stop()
    # Keep the source's logs and audit log for the leak search, outside the state.
    os.makedirs(os.path.join(EVID, "source"), exist_ok=True)
    for n in ("serendipd.log", "serendipd.out.log", "dev-up.log"):
        if os.path.exists(os.path.join(STATE, n)):
            shutil.copy(os.path.join(STATE, n), os.path.join(EVID, "source", n))
    c = sqlite3.connect(DB)
    with open(os.path.join(EVID, "source", "audit.jsonl"), "w", encoding="utf-8") as out:
        cols = [d[1] for d in c.execute("pragma table_info(audit_log)")]
        for row in c.execute("select * from audit_log"):
            out.write(json.dumps(dict(zip(cols, row)), default=str) + "\n")
    c.close()
    bao = json.load(open(CREDS))
    facts(openbao={"root": bao.get("root_token"), "keys": bao.get("unseal_keys_b64") or bao.get("keys_base64") or []})
    run("kind", "delete", "cluster", "--name", SRC_CLUSTER, "--kubeconfig", KC)
    shutil.rmtree(STATE)
    check("the source cluster is gone", SRC_CLUSTER not in run("kind", "get", "clusters").stdout.split())
    check("all of the source's state is gone: only the kit is left of it", not os.path.exists(STATE) and os.path.exists(KIT))


# --- part A: the new machine ------------------------------------------------------
def target():
    if os.path.exists(STATE):
        raise SystemExit(STATE + " exists")
    make_cluster(DST_CLUSTER)
    os.makedirs(os.path.join(STATE, "bin"))
    shutil.copy(SERENDIPD, os.path.join(STATE, "bin", "serendipd.exe"))
    say("a new, empty machine: cluster %s, state %s (empty but for serendipd), serendipd not started" % (DST_CLUSTER, STATE))


def restore():
    t0 = time.time()
    r = run(os.path.join(STATE, "bin", "serendipd.exe"), "restore", "--kit", KIT, "--kubeconfig", KC, "--db", DB, "--credentials", CREDS,
            ok=False, env=clean_env(), stdin=b"restore\n")
    record("restore.txt", r.stdout + r.stderr)
    for line in (r.stdout + r.stderr).splitlines():
        say("   | " + line)
    check("the restore finished", r.returncode == 0, "%d s, exit %d" % (time.time() - t0, r.returncode))
    f = facts()
    check("it restored the source's platform backup", f["backup"] in r.stdout + r.stderr)
    m = re.search(r"The backup to restore: \S+, made (\S+)", r.stdout)
    facts(copied=m.group(1) if m else None)
    check("the store is paused", bool(q("select 1 from platform_restore where json_extract(restore, '$.resumedAt') is null")))
    check("it wrote the backup's settings", os.path.exists(os.path.join(STATE, "restored-settings.env")))


def start():
    """operations.md step 3: the restored settings, this machine's own set, then the start."""
    env, kept, mine = clean_env(), [], []
    for line in open(os.path.join(STATE, "restored-settings.env"), encoding="utf-8"):
        line = line.rstrip("\n")
        m = re.match(r"#\s*(SERENDIP_[A-Z0-9_]+)=", line)
        if m:
            mine.append(m.group(1))
        if not line or line.startswith("#"):
            continue
        k, v = line.split("=", 1)
        env[k] = v
        kept.append(k)
    say("restored settings kept:", kept, "; this machine's, commented out:", mine)
    check("the API keys' setting came back with the backup", "SERENDIP_API_KEYS" in kept)
    env.update(SERENDIP_KUBECONFIG=KC, SERENDIP_DB_PATH=DB, SERENDIP_OPENBAO_CREDENTIALS_PATH=CREDS, SERENDIP_ADDR="127.0.0.1:%d" % PORT, SERENDIP_GATEWAY_NODE_PORT=str(GATEWAY))
    t0 = time.time()
    p = subprocess.Popen([os.path.join(STATE, "bin", "serendipd.exe")], cwd=STATE, env=env, stdin=subprocess.DEVNULL,
                         stdout=open(os.path.join(STATE, "serendipd.out.log"), "ab"), stderr=open(os.path.join(STATE, "serendipd.log"), "ab"),
                         creationflags=subprocess.DETACHED_PROCESS | subprocess.CREATE_NEW_PROCESS_GROUP)
    open(os.path.join(STATE, "serendipd.pid"), "w").write(str(p.pid))
    until("the API answers", lambda: http("GET", API + "/v1/platform/restore", token=key())[0] == 200, 120, 1)
    log = open(os.path.join(STATE, "serendipd.log"), errors="replace").read()
    check("serendipd says it started paused", "PAUSED: restored from platform backup " + facts()["backup"] in log)
    until("the platform is ready", platform_ready, 1800, 5)
    say("the platform services are ready %d s after the start, while paused" % (time.time() - t0))


def paused():
    sign_ins("paused")
    st, v, _ = http("GET", API + "/v1/platform/restore", token=key())
    check("the review answers, paused", st == 200 and v.get("paused"), st)
    f = facts()
    vols = v.get("volumes") or []
    say("review: volumes", [(x.get("volume") or x.get("id"), x.get("choice") or x.get("default"), x.get("recoveryPoint")) for x in vols])
    say("review: to build again", [(i.get("name"), i.get("release")) for i in v.get("rebuild") or []])
    say("review: machines", [(m.get("name"), m.get("reason")) for m in v.get("machines") or []])
    say("review: keys", sorted(v.keys()))
    check("the review lists the volume with its backup", any(f["volume"] in json.dumps(x) and f["app_backup"] in json.dumps(x) for x in vols), vols)
    check("the review lists the app built from source, to build again", f["apps"]["source"]["component"] in json.dumps(v.get("rebuild")), v.get("rebuild"))
    ready = {n: cond(get("/v1/deployments/" + a["deployment"])) for n, a in f["apps"].items()}
    check("while paused no app reads Ready: none runs on this cluster yet", all(c.get("status") != "True" for c in ready.values()),
          {n: (c.get("status"), c.get("reason")) for n, c in ready.items()})
    facts(review_version=v["version"])


def resume():
    r = cli("platform-restore", "review", "--json")
    v = json.loads(r.stdout)
    r = cli("platform-restore", "resume", "--version", str(v["version"]), "--json", ok=False)
    check("the resume, by the CLI, answers", r.returncode == 0 and not json.loads(r.stdout or "{}").get("paused", True), (r.stdout + r.stderr)[-300:])
    facts(resumed_at=time.time())


def after():
    f = facts()
    t0 = f.get("resumed_at", time.time())
    pods = {}
    for name, a in f["apps"].items():
        def running():
            d = get("/v1/deployments/" + a["deployment"])
            c = cond(d)
            if c.get("status") != "True" or ts(c["lastTransitionTime"]) < t0 - 1:
                return None
            pod = release_pod(d["status"]["release"])
            return pod and (c, pod)
        c, pods[name] = until(name + " runs on this cluster", running, 2400, 5)
        check("app %s runs again" % name, True, "Ready since %d s after the resume, pod %s" % (ts(c["lastTransitionTime"]) - t0, pods[name][1]))
    vol = get("/v1/volumes/" + f["volume"])
    ns, pod = until("the volume app's pod", lambda: app_pod(None, get("/v1/volumes/" + f["volume"])["status"]["claim"]), 300, 2)
    out = kube("exec", "-n", ns, pod, "--", "sh", "-c", "cd /data && sha256sum " + " ".join(sorted(f["files"])))
    got = {l.split()[1]: l.split()[0] for l in out.strip().splitlines()}
    check("the volume's files match their checksums", got == f["files"], {k: (v[:12], got.get(k, "")[:12]) for k, v in f["files"].items()})
    ns, pod = pods["secret"]
    out = kube("exec", "-n", ns, pod, "--", "sh", "-c", 'printf %s "$WORD" | sha256sum').split()[0]
    check("the app with a Secret has its value", out == hashlib.sha256(f["values"]["greeting"].encode()).hexdigest())
    s = state("after")
    want = {n: hashlib.sha256(v.encode()).hexdigest() for n, v in f["values"].items()}
    check("every Secret's value matches its checksum", s["sums"] == want, {n: s["sums"][n] == want[n] for n in want})
    check("the same role assignments", s["assignments"] == f["before"]["assignments"], len(s["assignments"]))
    # The backup holds the store as it was copied; its own progress after that is written by the restore.
    copied = ts(f["copied"])
    have = {r[0] for r in s["audit"]}
    held = [r for r in f["before"]["audit"] if ts(r[1]) <= copied]
    gone = [r for r in held if r[0] not in have]
    check("the audit log has every record from before the backup's copy of the store", not gone and held,
          "%d of %d there; %d rows written after the copy at %s" % (len(held) - len(gone), len(held), len(f["before"]["audit"]) - len(held), f["copied"]))
    rows = q("select interface, actor, kind, count(*) from audit_log where interface = 'restore' group by 1, 2, 3")
    check("and the restore's", bool(rows), rows)
    resumed = q("select actor, count(*) from audit_log where kind = 'PlatformRecoveryPoint' and json_extract(after, '$.platformRestore.resumedBy') is not null group by 1")
    check("and the resume's", bool(resumed), resumed)
    m = sign_ins("after")
    check("each person may do what they could before", m == f["may_before"], json.dumps({u: (f["may_before"].get(u), m.get(u)) for u in m if m.get(u) != f["may_before"].get(u)}))


def newkit():
    """operations.md 'After the resume': make a new kit, confirm it, back up the restored install."""
    h = api("GET", "/v1/availability").get("platformBackup") or {}
    check("the health asks for a new kit", h.get("reason") == "RecoveryKitOutOfDate", h.get("reason"))
    r = cli("platform-backup", "kit", "create", keep=False)
    kit2 = os.path.join(WORK, "kit2.txt")
    open(kit2, "w", encoding="utf-8", newline="\n").write(r.stdout)
    cli("platform-backup", "kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", r.stdout, re.M).group(1))
    r = cli("platform-backup", "run", "--json")
    bid = json.loads(r.stdout)["metadata"]["id"]
    b = until("the platform backup settles", lambda: (lambda b: b if b and b["status"].get("settled") else None)(get("/v1/platformbackup/backups/" + bid)), 900, 3)
    check("a platform backup of the restored install succeeds", b["status"].get("phase") == "Succeeded", cond(b).get("message"))
    h = until("BackedUp", lambda: (lambda h: h if h.get("reason") == "BackedUp" else None)(api("GET", "/v1/availability").get("platformBackup") or {}), 120, 3)
    check("the health says BackedUp", True)
    facts(backup2=bid, install2=q("select instance_id from instance")[0][0], kit2=kit2, after=state("after"))


# --- criterion 13 ----------------------------------------------------------------------
def needles():
    f = facts()
    n = {}
    for k, v in f["values"].items():
        n["Secret " + k] = v
    for u, p in f["people"].items():
        n["password of " + u] = p["password"]
    n["vault access key"], n["vault secret key"] = GARAGE["GARAGE_DEFAULT_ACCESS_KEY"], GARAGE["GARAGE_DEFAULT_SECRET_KEY"]
    n["vault encryption key"] = f["vault_key"]
    for path, tag in ((KIT, "kit"), (f.get("kit2"), "kit2")):
        if path and os.path.exists(path):
            for line in open(path, encoding="utf-8"):
                m = re.match(r"(access-key|secret-key|encryption-key): (\S+)", line)
                if m:
                    n["%s %s" % (tag, m.group(1))] = m.group(2)
    n["OpenBao root token"] = (f.get("openbao") or {}).get("root")
    for i, k in enumerate((f.get("openbao") or {}).get("keys") or []):
        n["OpenBao unseal key %d" % i] = k
    n["API key"] = key()
    out = {}
    for k, v in n.items():
        if v and len(v) >= 8:
            out[k] = {v, base64.b64encode(v.encode()).decode().rstrip("=")}
    return out


def leaks(extra=()):
    hay = []
    for root, _, names in os.walk(EVID):
        hay += [os.path.join(root, n) for n in names]
    for n in ("serendipd.log", "serendipd.out.log"):
        if os.path.exists(os.path.join(STATE, n)):
            hay.append(os.path.join(STATE, n))
    hay += list(extra)
    texts = {p: open(p, encoding="utf-8", errors="replace").read() for p in hay}
    if os.path.exists(DB):
        c = sqlite3.connect("file:%s?mode=ro" % DB.replace("\\", "/"), uri=True)
        cols = [d[1] for d in c.execute("pragma table_info(audit_log)")]
        texts["target audit log"] = "\n".join(json.dumps(dict(zip(cols, r)), default=str) for r in c.execute("select * from audit_log"))
        c.close()
    texts["this log"] = open(LOG, encoding="utf-8").read()
    found = []
    for what, forms in needles().items():
        for where, text in texts.items():
            if any(x in text for x in forms):
                found.append((what, os.path.relpath(where, WORK) if os.path.isabs(where) else where))
    say("searched %d sources (%s) for %d test secrets" % (len(texts), ", ".join(sorted(os.path.basename(t) for t in texts)), len(needles())))
    sizes = {os.path.basename(p): os.path.getsize(p) for p in hay}
    say("sizes:", sizes)
    check("no test secret is in the logs, the audit logs, the API's answers or the CLI's output", not found, found)


def cleanup():
    try:
        stop()
    except (OSError, SystemExit) as e:
        say("stop:", e)
    for c in (SRC_CLUSTER, DST_CLUSTER):
        if c in run("kind", "get", "clusters").stdout.split():
            run("kind", "delete", "cluster", "--name", c, ok=False)
            say("deleted", c)


STAGES = {"source": source, "seed": seed, "backup": backup, "before": before, "destroy": destroy, "target": target, "restore": restore,
          "start": start, "paused": paused, "resume": resume, "after": after, "newkit": newkit, "leaks": leaks, "cleanup": cleanup}

if __name__ == "__main__":
    os.makedirs(WORK, exist_ok=True)
    for stage in sys.argv[2:]:
        t = time.time()
        say("=== stage", stage)
        STAGES[stage]()
        say("=== %s took %d s" % (stage, time.time() - t))
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
