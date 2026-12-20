"""Spec 032 T009 live on kind: criterion 10, killing serendipd at each step.

    python t009-live.py CLI WORKDIR ENDPOINT STATEDIR [--no-kills]

IT RESTARTS THE DEV serendipd: once with this tree's build, then four times
by killing it and starting it again (scripts/dev-up.ps1). With --no-kills it
does neither, and skips those steps. CLI is signed in
as an Owner who may read Secret values. ENDPOINT is an S3 store outside the
cluster, its credentials in WORKDIR/garage.env. STATEDIR holds serendipd's
log and store.

The app (t009-writer:1, built from t009-writer.Dockerfile and loaded into
kind first) writes a line every 0.1 s, goes on for 6 s after
it's told to stop, and writes "end" as its very last line. So a copy whose
last line is "end" was made after the app had really stopped.
"""
import glob, json, os, re, secrets, subprocess, sys, time

CLI, WORK, ENDPOINT, STATE = sys.argv[1:5]
KILLS = "--no-kills" not in sys.argv
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
env = dict(l.strip().split("=", 1) for l in open(os.path.join(WORK, "garage.env")))
ACCESS, SECRET, BUCKET = (env["GARAGE_DEFAULT_" + k] for k in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
TAG = "t009-" + secrets.token_hex(3)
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


def pods():
    return [p for p in items("pods", "-n", ns) if p["metadata"]["name"] not in jobs_pods()]


def jobs_pods():
    return {p["metadata"]["name"] for p in items("pods", "-n", ns, "-l", "serendip.dev/backup-id")}


def job(id):
    return next((j for j in items("jobs", "-n", ns) if j["metadata"]["name"] == "backup-" + id), None)


def finished(id):
    j = job(id)
    return j and any(c["type"] in ("Complete", "SuccessCriteriaMet") and c["status"] == "True" for c in j["status"].get("conditions") or [])


def last_line(snapshot):
    """The last line of the counter file in the backup, read with the key."""
    e = dict(os.environ, AWS_ACCESS_KEY_ID=ACCESS, AWS_SECRET_ACCESS_KEY=SECRET, AWS_DEFAULT_REGION="garage", RESTIC_PASSWORD=key, MSYS_NO_PATHCONV="1",
             RESTIC_REPOSITORY="s3:%s/%s/%s/volumes/%s" % (ENDPOINT, BUCKET, TAG, vol))
    r = run("docker", "run", "--rm", "-e", "AWS_ACCESS_KEY_ID", "-e", "AWS_SECRET_ACCESS_KEY", "-e", "AWS_DEFAULT_REGION", "-e", "RESTIC_PASSWORD", "-e", "RESTIC_REPOSITORY",
            "restic/restic:0.20.0", "--no-lock", "dump", snapshot, "/data/counter", env=e)
    return r.stdout.split("\n")[-2]


def ask(consistency):
    r = cli("backup", "run", vol, "--vault", vault, "--consistency", consistency, "--json")
    return json.loads(r.stdout)["metadata"]["id"]


def phase(id, *want):
    return lambda: (lambda p: p if p and p["status"]["phase"] in want else None)(get("backup", id))


def ended(id):
    return until("backup %s ended and settled" % id, lambda: (lambda p: p if p and p["status"].get("settled") else None)(get("backup", id)), 400, 1)


def running_again(what):
    """The app serves, Serendip says so, and nothing of the backup is left."""
    reasons = []

    def serves():
        c = cond(get("deployments", dep))
        if c.get("reason") not in reasons:
            reasons.append(c.get("reason"))
        return c.get("status") == "True"

    until(what + ": the Deployment is Ready", serves, 240, 1)
    check(what + ": starting isn't shown as a failed deploy", "DeployFailed" not in reasons, reasons)
    d, ps = get("deployments", dep), pods()
    good = len(ps) == 1 and all(c["ready"] for c in ps[0]["status"].get("containerStatuses") or [{"ready": False}]) and "stop" not in d["status"]
    left = [j["metadata"]["name"] for j in items("jobs,secrets", "-n", ns) if j["metadata"]["name"].startswith("backup-")]
    check(what + ": the app runs, and nothing of the backup is left", good and not left, left or "")


def outage(p):
    t = [time.mktime(time.strptime(p["status"][k][:19], "%Y-%m-%dT%H:%M:%S")) for k in ("stoppedAt", "startedAgainAt")]
    return "down for %d s" % (t[1] - t[0])


def good_stop(what, p):
    s = p["status"]
    check(what + ": one good, consistent backup", s["phase"] == "Succeeded" and s.get("consistent") is True and s["sizeBytes"] > 700000000,
          "%d MB, %s" % (s.get("sizeBytes", 0) // 10**6, outage(p)) if s.get("startedAgainAt") else (s["phase"], cond(p)))
    if s.get("snapshot"):
        line = last_line(s["snapshot"])
        check(what + ": the copy has the app's very last write", line == "end", "last line %r" % line)
    running_again(what)


open(os.path.join(WORK, "live.log"), "w").close()
if KILLS:
    say("restarting serendipd with this tree's build")
    dev_up("-Restart")


def ready():
    r = cli("readiness", "--json", ok=False)
    caps = json.loads(r.stdout) if r.returncode == 0 else {}
    return all(caps.get(c, {}).get("ready") for c in ("application-platform", "storage", "secrets"))


until("the platform is ready", ready, 300, 2)

try:
    access, secretkey = secret("access", ACCESS), secret("secret", SECRET)
    vault = create(["backup", "vault"], TAG, spec={"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": access, "secretKeySecretId": secretkey})
    out = cli("backup", "vault", "create-key", vault, keep=False).stdout
    key = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", out, re.M).group(1)
    made.append((["secrets"], get("backup", "vault", vault)["spec"]["encryptionKeySecretId"]))
    until("the vault is Ready", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 90, 1)

    proj = create("projects", TAG)
    e = create("environments", "dev", ("Project", proj))
    app = create("applications", "shop", ("Project", proj))
    comp = create("components", "writer", ("Application", app), {"image": "t009-writer:1", "ports": [{"name": "http", "port": 80}],
                  "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 2 << 30}]})
    dep = create("deployments", "writer", ("Environment", e), {"component": comp, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})

    def volume():
        for v in json.loads(cli("volumes", "list", "--json").stdout):
            if v["spec"].get("component") == comp and v["status"].get("claim") and cond(v, "Bound").get("status") == "True":
                return v

    v = until("the volume is bound", volume, 240, 1)
    vol = v["metadata"]["id"]
    ns = next(c["metadata"]["namespace"] for c in items("pvc", "-A") if c["metadata"]["name"] == v["status"]["claim"])
    until("the app writes", lambda: [p for p in items("pods", "-n", ns) if run("kubectl", "--context", "kind-serendip-t018", "exec", "-n", ns, p["metadata"]["name"], "--", "test", "-s", "/data/counter", ok=False).returncode == 0], 240, 1)
    until("the app is Ready", lambda: cond(get("deployments", dep)).get("status") == "True", 240, 1)

    r = cli("backup", "run", vol, "--vault", vault, "--consistency", "stop", ok=False)
    check("no backup before the key is confirmed", r.returncode != 0 and "encryption key" in r.stdout + r.stderr)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", key[-9:])

    # 1. Nothing goes wrong.
    id = ask("stop")
    seen = set()
    while True:
        p = get("backup", id)
        d = get("deployments", dep)
        if cond(d).get("reason") == "StoppedForBackup":
            seen.add("StoppedForBackup")
        if p["status"]["phase"] in ("Succeeded", "Failed"):
            break
        time.sleep(0.3)
    p = ended(id)
    check("the Deployment says it's stopped for a backup", "StoppedForBackup" in seen)
    good_stop("undisturbed", p)
    a = get("approvals", p["status"]["stopApproval"])
    check("the stop has its Approval, decided by policy", a["spec"]["action"]["verb"] == "stop" and a["status"]["phase"] == "Executed" and a["status"]["decision"]["byPolicy"], a["status"]["requestedBy"]["actor"].split(":")[0])
    v = get("volumes", vol)
    check("the Volume has its last backup and the space used", v["status"].get("lastBackup") and v["status"]["usage"]["bytes"] == p["status"]["sizeBytes"])

    if KILLS:
        # 2 to 4. serendipd killed at each step.
        id = ask("stop")
        until("Stopping", phase(id, "Stopping"), 60, 0.05)
        kill()
        say("killed while the app is being stopped; its pods: %d" % len(pods()))
        dev_up("-NoBuild")
        good_stop("killed while stopping", ended(id))

        id = ask("stop")
        until("the copy runs", lambda: (job(id) or {}).get("status", {}).get("active"), 120)
        kill()
        j = job(id)
        say("killed during the copy; the Job is %s, the app's pods: %d" % ("done" if finished(id) else "running", len(pods())))
        dev_up("-NoBuild")
        p = ended(id)
        good_stop("killed during the copy", p)

        id = ask("stop")
        until("the copy is done", lambda: finished(id), 300, 0.1)
        kill()
        p = None
        check("killed after the copy: the app is still down without serendipd", not pods())
        time.sleep(5)
        check("and stays down until it's back (RP-245)", not pods())
        dev_up("-NoBuild")
        good_stop("killed after the copy", ended(id))

    # 5. A backup that fails.
    id = ask("stop")
    until("the copy runs", lambda: (job(id) or {}).get("status", {}).get("active"), 120)
    kube("delete", "job", "-n", ns, "backup-" + id, "--wait=false")
    p = ended(id)
    check("a copy that's lost is a failed backup", p["status"]["phase"] == "Failed" and not p["status"].get("snapshot"), cond(p).get("reason"))
    running_again("after a failed backup")

    if KILLS:
        # 6. And one killed while failing.
        id = ask("stop")
        until("the copy runs", lambda: (job(id) or {}).get("status", {}).get("active"), 120)
        kill()
        kube("delete", "job", "-n", ns, "backup-" + id, "--wait=false")
        dev_up("-NoBuild")
        p = ended(id)
        check("failed while serendipd was down", p["status"]["phase"] == "Failed", cond(p).get("reason"))
        running_again("failed while serendipd was down")

    # 7. A copy while it runs.
    before = [x["metadata"]["uid"] for x in pods()]
    p = ended(ask("live"))
    s = p["status"]
    check("a live backup is marked as maybe inconsistent", s["phase"] == "Succeeded" and s.get("consistent") is False and "stoppedAt" not in s, cond(p).get("message"))
    check("the app ran on", [x["metadata"]["uid"] for x in pods()] == before)
    check("its copy ends mid-writing", last_line(s["snapshot"]) != "end")

    # 8. Quiet when nothing happens.
    versions = lambda: [get(*k)["metadata"]["resourceVersion"] for k in (("backup", p["metadata"]["id"]), ("deployments", dep), ("volumes", vol))]
    was = versions()
    time.sleep(70)
    check("no writes while nothing changes", versions() == was, (was, versions()))

    r = cli("backup", "vault", "delete", vault, ok=False)
    check("the vault can't be deleted while it holds backups", r.returncode != 0 and "backups" in r.stdout + r.stderr)
    cli("backup", "list", "--volume", vol)
    cli("approvals", "list", "--json")

    # 9. The Project deleted in the middle of a copy.
    id = ask("stop")
    until("the copy runs", lambda: (job(id) or {}).get("status", {}).get("active"), 120)
    cli("projects", "delete", proj, "--cascade")
    proj = None
    until("the namespace is gone", lambda: kube("get", "ns", ns, "--ignore-not-found") == "", 300, 2)
    check("a Project deleted during a backup leaves nothing", get("backup", id) is None)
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
