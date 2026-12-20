"""Spec 032 T011 live on kind: criteria 9 and 11.

    python t011-live.py CLI WORKDIR ENDPOINT STATEDIR

IT RESTARTS THE DEV serendipd: once with this tree's build, then by killing
it and starting it again (scripts/dev-up.ps1). CLI is signed in as an Owner
who may read Secret values. ENDPOINT is an S3 store outside the cluster, its
credentials in WORKDIR/garage.env. STATEDIR holds serendipd's log and store.

The app (t011-writer:1, from t011-writer.Dockerfile, loaded into kind first)
makes 1 GB in 2,011 files and, at every start, checks each one's checksum and
owner before it serves: its log says WHOLE or PARTIAL.
"""
import glob, json, os, re, secrets, subprocess, sys, time

CLI, WORK, ENDPOINT, STATE = sys.argv[1:5]
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
env = dict(l.strip().split("=", 1) for l in open(os.path.join(WORK, "garage.env")))
ACCESS, SECRET, BUCKET = (env["GARAGE_DEFAULT_" + k] for k in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
TAG = "t011-" + secrets.token_hex(3)
failed, printed, made = [], [], []


def run(*args, ok=True, env=None):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", errors="replace", env=env)
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:6]), r.stdout, r.stderr))
    return r


def cli(*args, ok=True, keep=True):
    r = run(CLI, *args, ok=ok)
    if keep:
        printed.append(r.stdout + r.stderr)
    return r


def kube(*args, ok=True):
    return run("kubectl", "--context", "kind-serendip-t018", *args, ok=ok).stdout


def items(*args):
    return json.loads(kube("get", *args, "-o", "json"))["items"]


def log(line):
    print(line, flush=True)
    with open(os.path.join(WORK, "live.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def say(text):
    log(time.strftime("%H:%M:%S ") + str(text))


def check(what, good, detail=""):
    say(("PASS " if good else "FAIL ") + what + ("  %s" % (detail,) if detail != "" else ""))
    if not good:
        failed.append(what)


def until(what, f, limit=240, every=0.2):
    start = time.time()
    while time.time() - start < limit:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def server():
    out = run("netstat", "-ano", "-p", "TCP").stdout
    return next((l.split()[-1] for l in out.splitlines() if "127.0.0.1:8088" in l and "LISTENING" in l), None)


def kill():
    pid = server()
    if "serendipd" not in run("tasklist", "/FI", "PID eq %s" % pid).stdout:
        raise SystemExit("port 8088 isn't serendipd's")
    run("taskkill", "/F", "/PID", pid)
    until("serendipd is gone", lambda: server() is None, 20)


def dev_up(*args):
    # Its output goes to a file: serendipd inherits the handles, and a pipe
    # would stay open for as long as it runs.
    path = os.path.join(WORK, "dev-up.log")
    with open(path, "w") as f:
        code = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"), "-StateDir", STATE, *args],
                               stdout=f, stderr=f, stdin=subprocess.DEVNULL)
    if code:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read())
    # Signing in needs the identity provider, which is ready a little later.
    until("serendipd takes the CLI's sign-in", lambda: cli("projects", "list", "--json", ok=False).returncode == 0, 180, 1)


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
    return write("create", kind if isinstance(kind, list) else [kind], {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def secret(name, value):
    id = create("secrets", TAG + "-" + name, spec={"path": TAG + "/" + name})
    made.append((["secrets"], id))
    path = os.path.join(WORK, "value.json")
    json.dump({"value": value}, open(path, "w"))
    try:
        cli("secrets", "value", "set", id, "--data", "@" + path)
    finally:
        os.remove(path)
    return id


def pods(where):
    return [p for p in items("pods", "-n", where) if not any(l.startswith("serendip.dev/backup-") or l.startswith("serendip.dev/restore-") for l in p["metadata"].get("labels") or {})]


def sh(where, command, ok=True):
    """Runs command in the app's one running pod."""
    name = next(p["metadata"]["name"] for p in pods(where) if p["status"]["phase"] == "Running" and "deletionTimestamp" not in p["metadata"])
    return run("kubectl", "--context", "kind-serendip-t018", "exec", "-n", where, name, "--", "sh", "-c", command, ok=ok).stdout.strip()


def said(where):
    return {p["metadata"]["uid"]: kube("logs", "-n", where, p["metadata"]["name"], ok=False).split() for p in pods(where)}


def whole(where):
    """Every file there, read again now."""
    return sh(where, "cd /data && sha256sum -c SUMS 2>&1 | grep -c ': OK$'") == "2011"


def checked(where):
    """The app checked its files when it started, and found them whole."""
    words = until("the app has checked its files", lambda: (lambda w: w if w and all(w) else None)([[x for x in s if x in ("WHOLE", "PARTIAL")] for s in said(where).values()]), 120, 1)
    return all(w == ["WHOLE"] for w in words)


def claims(where):
    return sorted(c["metadata"]["name"] for c in items("pvc", "-n", where))


def ready(dep):
    return lambda: cond(get("deployments", dep)).get("status") == "True"


def volume(comp, e, name="data"):
    for v in json.loads(cli("volumes", "list", "--json").stdout):
        if v["spec"].get("component") == comp and v["spec"].get("environment") == e and v["spec"]["name"] == name:
            return v


def restored(id, want="Succeeded"):
    def f():
        r = get("volumes", id)["status"].get("restore") or {}
        return r if r.get("settled") else None
    r = until("the restore settled", f, 900, 1)
    check("the restore is " + want, r["phase"] == want, cond(get("volumes", id), "Restored"))
    return r


def left(where):
    return [j["metadata"]["name"] for j in items("jobs,secrets", "-n", where) if j["metadata"]["name"].startswith(("restore-", "backup-"))]


def over(reason):
    r = cli("volumes", "restore", vol, "--recoveryPoint", point, "--reason", reason, "--json")
    return json.loads(r.stdout)["metadata"]["id"]


def filling():
    """The restore's Job, once its copy is under way."""
    def f():
        for j in items("jobs", "-n", ns, "-l", "serendip.dev/restore-into=" + vol):
            if j["status"].get("active") and any(p["status"]["phase"] == "Running" for p in items("pods", "-n", ns, "-l", "job-name=" + j["metadata"]["name"])):
                return j
    return until("the copy runs", f, 180, 0.2)


open(os.path.join(WORK, "live.log"), "w").close()
say("restarting serendipd with this tree's build")
dev_up("-Restart")


def platform():
    r = cli("readiness", "--json", ok=False)
    caps = json.loads(r.stdout) if r.returncode == 0 else {}
    return all(caps.get(c, {}).get("ready") for c in ("application-platform", "storage", "secrets"))


until("the platform is ready", platform, 300, 2)

try:
    access, secretkey = secret("access", ACCESS), secret("secret", SECRET)
    vault = create(["backup", "vault"], TAG, spec={"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": access, "secretKeySecretId": secretkey})
    out = cli("backup", "vault", "create-key", vault, keep=False).stdout
    key = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", out, re.M).group(1)
    made.append((["secrets"], get("backup", "vault", vault)["spec"]["encryptionKeySecretId"]))
    until("the vault is Ready", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 90, 1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", key[-9:])

    proj = create("projects", TAG)
    dev, copy = create("environments", "dev", ("Project", proj)), create("environments", "copy", ("Project", proj))
    app = create("applications", "shop", ("Project", proj))
    comp = create("components", "writer", ("Application", app), {"image": "t011-writer:1", "ports": [{"name": "http", "port": 80}],
                  "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 3 << 30}]})
    small = {"component": comp, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}}
    dep = create("deployments", "writer", ("Environment", dev), small)
    v = until("the volume is bound", lambda: (lambda v: v if v and cond(v, "Bound").get("status") == "True" else None)(volume(comp, dev)), 300, 1)
    vol = v["metadata"]["id"]
    ns = next(c["metadata"]["namespace"] for c in items("pvc", "-A") if c["metadata"]["name"] == v["status"]["claim"])
    until("the app has its files", lambda: any("WHOLE" in s for s in said(ns).values()), 600, 2)
    until("the app is Ready", ready(dep), 240, 1)

    point = json.loads(cli("backup", "run", vol, "--vault", vault, "--consistency", "stop", "--json").stdout)["metadata"]["id"]
    p = until("the backup settled", lambda: (lambda p: p if p["status"].get("settled") else None)(get("backup", point)), 600, 1)
    check("a good backup of 1 GB", p["status"]["phase"] == "Succeeded" and p["status"]["sizeBytes"] > 10**9, "%d MB" % (p["status"].get("sizeBytes", 0) // 10**6))
    until("the app is Ready again", ready(dep), 240, 1)

    # 1. Criterion 9: into a new volume, in another Environment.
    r = cli("backup", "restore", point, ok=False)
    check("into a volume that exists: refused, and it names the other way", r.returncode != 0 and "volumes restore" in r.stdout + r.stderr)
    start = time.time()
    new = json.loads(cli("backup", "restore", point, "--environment", copy, "--json").stdout)["metadata"]["id"]
    dep2 = create("deployments", "writer", ("Environment", copy), small)
    restored(new)
    v = get("volumes", new)
    ns2 = next(c["metadata"]["namespace"] for c in items("pvc", "-A") if c["metadata"]["name"] == v["status"]["claim"])
    until("the copy's app is Ready", ready(dep2), 300, 1)
    say("a new volume, from asking to an app that serves: %d s" % (time.time() - start))
    words = until("the copy's app has checked its files", lambda: (lambda w: w if w and all(w) else None)([[x for x in s if x in ("WHOLE", "PARTIAL")] for s in said(ns2).values()]), 120, 1)
    check("the app never saw part of its files", all(w == ["WHOLE"] for w in words), words)
    check("every file's checksum matches", whole(ns2))
    check("its storage is named after it", claims(ns2) == ["vol-%s-1" % new], claims(ns2))
    check("its files are the backup's own", sh(ns, "sha256sum /data/SUMS").split()[0] == sh(ns2, "sha256sum /data/SUMS").split()[0])
    check("one claim, nothing left over", len(claims(ns2)) == 1 and not left(ns2), (claims(ns2), left(ns2)))

    # 2. Criterion 11: the copy's Job is killed halfway.
    sh(ns, "echo since > /data/since-the-backup")
    uids, before = set(said(ns)), claims(ns)
    a = over("t011: the Job is killed")
    j = filling()
    kube("delete", "job", "-n", ns, j["metadata"]["name"], "--wait=false")
    restored(vol, "Failed")
    check("the Job killed: the app ran on, on its old data", set(said(ns)) == uids and sh(ns, "cat /data/since-the-backup") == "since" and whole(ns))
    check("the Job killed: no half-filled storage is left", claims(ns) == before and not left(ns), (claims(ns), left(ns)))
    ap = get("approvals", a)
    check("it has its Approval", ap["spec"]["action"]["verb"] == "restore" and ap["status"]["preview"]["restore"]["restartsApp"], ap["status"]["phase"])

    # 3. serendipd killed halfway through the copy, with the Job too.
    over("t011: serendipd and the Job are killed")
    j = filling()
    kill()
    kube("delete", "job", "-n", ns, j["metadata"]["name"], "--wait=false")
    check("serendipd down: the app has its old data", set(said(ns)) == uids and sh(ns, "cat /data/since-the-backup") == "since")
    dev_up("-NoBuild")
    restored(vol, "Failed")
    check("both killed: the old data is intact", set(said(ns)) == uids and sh(ns, "cat /data/since-the-backup") == "since" and whole(ns) and claims(ns) == before)

    # 4. serendipd killed halfway; the restore carries on.
    a = over("t011: serendipd is killed")
    filling()
    kill()
    dev_up("-NoBuild")
    restored(vol)
    until("the app is Ready", ready(dep), 300, 1)
    until("one claim is left", lambda: len(claims(ns)) == 1, 120, 1)
    check("killed during the copy: it has the backup's files, all of them", whole(ns) and sh(ns, "ls /data/since-the-backup", ok=False) == "" and checked(ns))
    check("the old storage is gone", claims(ns) != before and not left(ns), claims(ns))
    check("its Approval is settled", until("settled", lambda: get("approvals", a)["status"].get("settled"), 120, 1), get("approvals", a)["status"]["phase"])

    # 5. serendipd killed just after the change to the new storage.
    sh(ns, "echo since > /data/since-the-backup")
    over("t011: serendipd is killed after the change")
    until("the change", lambda: (get("volumes", vol)["status"].get("restore") or {}).get("phase") == "Starting", 600, 0.1)
    kill()
    say("killed with the claims %s" % claims(ns))
    dev_up("-NoBuild")
    restored(vol)
    until("the app is Ready", ready(dep), 300, 1)
    until("one claim is left", lambda: len(claims(ns)) == 1, 120, 1)
    check("killed after the change: it has the backup's files, all of them", whole(ns) and sh(ns, "ls /data/since-the-backup", ok=False) == "" and checked(ns))

    versions = lambda: [get(*k)["metadata"]["resourceVersion"] for k in (("backup", point), ("deployments", dep), ("volumes", vol), ("volumes", new))]
    was = versions()
    time.sleep(70)
    check("no writes while nothing changes", versions() == was, (was, versions()))
    again = json.loads(cli("backup", "run", vol, "--vault", vault, "--consistency", "live", "--json").stdout)["metadata"]["id"]
    p = until("the next backup settled", lambda: (lambda p: p if p["status"].get("settled") else None)(get("backup", again)), 600, 1)
    check("a backup after the restores is good", p["status"]["phase"] == "Succeeded", cond(p).get("message"))

    # 6. The Project deleted in the middle of a copy.
    over("t011: the Project is deleted")
    filling()
    cli("projects", "delete", proj, "--cascade")
    proj = None
    until("the namespaces are gone", lambda: not kube("get", "ns", ns, ns2, "--ignore-not-found"), 300, 2)
    check("a Project deleted during a restore leaves nothing", get("volumes", vol) is None)
finally:
    if server() is None:
        dev_up("-NoBuild")
    if globals().get("proj"):
        cli("projects", "delete", proj, "--cascade", ok=False)
    if globals().get("vault"):
        say("vault deleted: exit %d" % cli("backup", "vault", "delete", vault, ok=False).returncode)
    for kind, i in made:
        cli(*kind, "delete", i, ok=False)

values = {"the access key": ACCESS, "the secret key": SECRET, "the encryption key": key}
files = [f for f in glob.glob(os.path.join(STATE, "serendipd*.log")) + glob.glob(os.path.join(STATE, "*.db*")) if os.path.getmtime(f) > time.time() - 3600]
blobs = {os.path.basename(f): open(f, "rb").read() for f in files}
check("the search sees this run", any(TAG.encode() in b for b in blobs.values()), list(blobs))
blobs["the CLI's output"] = "".join(printed).encode()
for what, value in values.items():
    found = [n for n, b in blobs.items() if value.encode() in b]
    check("%s is nowhere in the log, the store or the CLI's output" % what, not found, found or "")
log("FAILED: %s" % failed if failed else "ALL PASSED")
sys.exit(bool(failed))
