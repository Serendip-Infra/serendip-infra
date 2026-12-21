"""Spec 038 T012 live on kind: `serendipd restore` (criteria 5, 6, 9 and 10).

    python t012-live.py WORKDIR ENDPOINT

The source is as in t010-live.py: serendipd runs on a copy of serendip-t018's
store, and no other serendipd may run. Through the CLI it makes a vault, a
policy, a recovery kit and one platform backup. A build whose backup format is
2 (WORKDIR/../t012/live/serendipd-newer.exe) then makes a second backup: one
from a newer Serendip.

The new machine is a folder of its own and a throwaway kind cluster,
serendip-t038r, that the run deletes at the end. On it:

- refusals, each leaving the folder and the cluster as they were: a kit with
  the wrong encryption key and one with the wrong access key (criterion 5),
  the newer backup (10), no confirmation, a store with a Project (6), and a
  serendipd running on the store;
- the restore killed after each step that the journal records, and in the
  middle of two of them, then run again until it ends (9). After each kill,
  serendipd refuses to start and the store in place isn't the restored one;
- what the finished restore left: the store paused, with a new install ID and
  the old one's Projects, its audit record, the keys, the admin password, the
  vault's mark, and what was there before moved aside;
- a build with one more store migration (0017) restores the same backup: a
  backup from an older Serendip, brought up to date (10).

WORKDIR/bin has both programs built, and WORKDIR/garage/garage.env the S3
store's keys.
"""
import base64, datetime, hashlib, hmac, json, os, re, shutil, sqlite3, subprocess, sys, threading, time, urllib.parse, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
src = open(os.path.join(HERE, "t007-live.py"), encoding="utf-8").read()
sys.argv = [sys.argv[0], sys.argv[1], sys.argv[2]]
exec(compile(src[:src.index("# --- the run ---")].replace('"t007-"', '"t012-"').replace("t007-live.log", "t012-live.log"), "t007-live.py", "exec"))
src10 = open(os.path.join(HERE, "t010-live.py"), encoding="utf-8").read()
exec(compile(src10[src10.index("def cli3("):src10.index("def mcp(")], "t010-live.py", "exec"))

LIVE = os.path.join(os.path.dirname(WORK), "t012", "live")
NEWER, OLDER = os.path.join(LIVE, "serendipd-newer.exe"), os.path.join(LIVE, "serendipd-0017.exe")
SERENDIPD = os.path.join(WORK, "bin", "serendipd.exe")
# The same build, but T012_KILL_AFTER=<step> ends it (exit 9, no clean-up)
# once that step's work is done and before its journal records it: the
# steps after the sign-in install take less than a poll.
KILLPOINTS = os.path.join(LIVE, "serendipd-killpoints.exe")
TC = "serendip-t038r"
NEW = os.path.join(STATE, "new-machine")
TKC = os.path.join(STATE, "t038r.kubeconfig")
RDB, RCREDS = os.path.join(NEW, "serendip.db"), os.path.join(NEW, "secrets", "openbao-init.json")
for x in (NEWER, OLDER, SERENDIPD, KILLPOINTS):
    if not os.path.exists(x):
        raise SystemExit("missing " + x)


# --- the vault's objects ------------------------------------------------------
def s3(method, key, body=b""):
    """One signed request to the S3 store (path style, region garage)."""
    t = datetime.datetime.now(datetime.timezone.utc)
    amz, day = t.strftime("%Y%m%dT%H%M%SZ"), t.strftime("%Y%m%d")
    u = urllib.parse.urlparse(ENDPOINT)
    path = "/" + BUCKET + "/" + urllib.parse.quote(key)
    ph = hashlib.sha256(body).hexdigest()
    canon = "\n".join([method, path, "", "host:" + u.netloc, "x-amz-content-sha256:" + ph, "x-amz-date:" + amz, "", "host;x-amz-content-sha256;x-amz-date", ph])
    scope = day + "/garage/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amz, scope, hashlib.sha256(canon.encode()).hexdigest()])
    k = ("AWS4" + SECRET).encode()
    for m in (day, "garage", "s3", "aws4_request"):
        k = hmac.new(k, m.encode(), hashlib.sha256).digest()
    sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
    req = urllib.request.Request(ENDPOINT + path, data=body if method == "PUT" else None, method=method, headers={
        "x-amz-date": amz, "x-amz-content-sha256": ph,
        "Authorization": "AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s" % (ACCESS, scope, sig)})
    return urllib.request.urlopen(req, timeout=30).read()


def mark():
    return json.loads(s3("GET", TAG + "/platform/owner.json"))["install"]


def set_mark(install):
    s3("PUT", TAG + "/platform/owner.json", json.dumps({"install": install}).encode())


# --- kits ---------------------------------------------------------------------
def kit_with(text, field, value):
    """The kit with one field changed and its check code made again."""
    lines = [l if not l.startswith(field + ": ") else "%s: %s" % (field, value) for l in text.split("\n")]
    body = "".join(l + "\n" for l in lines if l and not l.startswith("#") and not l.startswith("check: "))
    code = base64.b32encode(hashlib.sha256(body.encode()).digest()[:5]).decode()
    out = "\n".join(l if not l.startswith("check: ") else "check: %s-%s" % (code[:4], code[4:8]) for l in lines)
    path = os.path.join(STATE, "kit-%s.txt" % field)
    open(path, "w", encoding="utf-8", newline="\n").write(out)
    return path


# --- the new machine ----------------------------------------------------------
def clean_env():
    return {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}


def journal(db=RDB):
    try:
        return json.load(open(db + ".restore.json"))
    except (OSError, ValueError):
        return {}


outputs = []


def restore(*args, exe=SERENDIPD, kit=None, db=RDB, creds=RCREDS, stdin="", kill_when=None, limit=900, env_extra=None):
    """Runs a restore; kill_when(lines, started) is asked every 0.2 s, and a
    true answer kills it at once. Its exit code (None if killed), output."""
    cmd = [exe, "restore", "--kit", kit or KIT, "--db", db, "--kubeconfig", TKC, "--credentials", creds] + list(args)
    p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, env=dict(clean_env(), **(env_extra or {})))
    p.stdin.write(stdin.encode())
    p.stdin.close()
    lines, started = [], time.time()

    def read():
        for raw in p.stdout:
            l = raw.decode("utf-8", "replace").rstrip()
            lines.append((time.time(), l))
            say("      | " + l)
    t = threading.Thread(target=read, daemon=True)
    t.start()
    while p.poll() is None:
        if time.time() - started > limit:
            p.kill()
            raise SystemExit("the restore took over %d s" % limit)
        if kill_when and kill_when(lines, started):
            p.kill()
            p.wait()
            t.join(5)
            say("   killed, the journal's steps done: %s" % sorted(journal(db).get("done", {})))
            outputs.append("\n".join(l for _, l in lines))
            return None, outputs[-1]
        time.sleep(0.2)
    t.join(5)
    outputs.append("\n".join(l for _, l in lines))
    if exe == KILLPOINTS and p.returncode == 9:
        say("   stopped after its step's work, before the journal recorded it: %s" % sorted(journal(db).get("done", {})))
        return None, outputs[-1]
    return p.returncode, outputs[-1]


def after(step):
    return lambda lines, started: step in journal().get("done", {})


def during(number, secs):
    """secs after the step numbered number began."""
    def f(lines, started):
        at = next((t for t, l in lines if l.startswith(number + ". ") and l.endswith("...")), None)
        return at is not None and time.time() - at >= secs
    return f


def folder(path=NEW):
    """Every file in the new machine's folder, with its checksum."""
    out = {}
    for d, _, files in os.walk(path):
        for f in files:
            if f.endswith(".lock"):  # held by whoever runs on the store
                continue
            p = os.path.join(d, f)
            out[os.path.relpath(p, path)] = hashlib.sha256(open(p, "rb").read()).hexdigest()
    return out


def cluster_state():
    """What a restore would make on the new cluster."""
    ns = {n["metadata"]["name"] for n in json.loads(run("kubectl", "--kubeconfig", TKC, "get", "ns", "-o", "json").stdout)["items"]}
    pvcs = json.loads(run("kubectl", "--kubeconfig", TKC, "get", "pvc", "-A", "-o", "json").stdout)["items"]
    return sorted(ns & {"serendip-system", "serendip-identity"}), sorted(p["metadata"]["name"] for p in pvcs)


def store_facts(db):
    """The store's install, whether it's paused after a restore, its Projects,
    its schema, read without changing it."""
    if not os.path.exists(db) or os.path.getsize(db) == 0:
        return None
    # With a log holding data (a serendipd killed), the log is read too.
    wal = os.path.exists(db + "-wal") and os.path.getsize(db + "-wal") > 0
    c = sqlite3.connect("file:%s?%s" % (db.replace("\\", "/"), "mode=ro" if wal else "immutable=1"), uri=True)
    try:
        tables = {r[0] for r in c.execute("select name from sqlite_master where type='table'")}
        if "instance" not in tables:
            return {"install": "", "paused": False, "projects": 0, "schema": 0}
        install = c.execute("select instance_id from instance").fetchone()[0]
        paused = "platform_restore" in tables and bool(c.execute("select 1 from platform_restore where json_extract(restore, '$.resumedAt') is null").fetchone())
        return {"install": install, "paused": paused,
                "projects": c.execute("select count(*) from resources where kind='Project'").fetchone()[0],
                "schema": c.execute("select max(version) from schema_migrations").fetchone()[0],
                "audit": c.execute("select count(*) from audit_log where interface='restore'").fetchone()[0] if "audit_log" in tables else -1}
    finally:
        c.close()


def serendipd_refuses(db=RDB):
    """serendipd started on db: it must stop at once, saying why."""
    try:
        r = subprocess.run([SERENDIPD], capture_output=True, timeout=30, env=dict(clean_env(), SERENDIP_DB_PATH=db, SERENDIP_ADDR="127.0.0.1:8099"))
    except subprocess.TimeoutExpired:
        return False, "it started"
    out = r.stderr.decode("utf-8", "replace").strip()
    return r.returncode != 0 and "unfinished" in out, out[-200:]


def secret_sha(kc, ns, name):
    o = json.loads(run("kubectl", "--kubeconfig", kc, "-n", ns, "get", "secret", name, "-o", "json").stdout)
    return hashlib.sha256(json.dumps(o["data"], sort_keys=True).encode()).hexdigest()


def refused(what, code, out, reason, before_files, before_cluster):
    check(what + ": refused, saying why", code not in (0, None) and reason in out, out.strip().splitlines()[-1][:220] if out.strip() else "")
    after_files = {k: v for k, v in folder().items() if not k.endswith(".lock")}
    check(what + ": nothing written here or on the cluster", after_files == before_files and cluster_state() == before_cluster, (sorted(after_files), cluster_state()))
    for s in (ACCESS, SECRET, password):
        if s and s in out:
            check(what + ": no key printed", False)


# --- the run ------------------------------------------------------------------
try:
    http("GET", API + "/healthz")
    raise SystemExit("a serendipd already answers at " + API)
except OSError:
    pass
os.makedirs(os.path.join(STATE, "bin"))
os.makedirs(NEW)
shutil.copy(SERENDIPD, os.path.join(STATE, "bin"))
s, t = sqlite3.connect(os.path.join(DEV, "t023.db")), sqlite3.connect(DB)
s.backup(t), s.close(), t.close()
shutil.copy(os.path.join(DEV, "openbao-init.json"), CREDS)
with open(os.path.join(STATE, "dev-up.env"), "w", newline="\n") as f:
    f.write("Kubeconfig=%s\nDb=serendipd.db\nOpenBaoCredentials=openbao-init.json\nApiKeysFile=%s\nAddr=127.0.0.1:8088\n" % (KC, os.path.join(DEV, "t023-keys.env")))
vault, password, KIT = "", "", ""
image = run("docker", "inspect", "serendip-t018-control-plane", "--format", "{{.Config.Image}}").stdout.decode().strip()
# The new cluster comes up while the source makes its backups.
mk = subprocess.Popen(["kind", "create", "cluster", "--name", TC, "--image", image, "--kubeconfig", TKC, "--wait", "180s"], stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
try:
    serve()
    until("the platform is ready", ready, 300, 1)
    roles = {r["metadata"]["name"]: r["metadata"]["id"] for r in json.loads(cli("access", "roles", "list", "--json"))}
    http("POST", API + "/v1/authorization/roleAssignments", {"metadata": {"name": TAG}, "spec": {"principal": {"type": "apiKey", "id": "verifier"}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}}, token=KEY)

    def secret(name, v):
        o = http("POST", API + "/v1/secrets", {"metadata": {"name": TAG + "-" + name}, "spec": {"path": TAG + "/" + name}}, token=KEY)
        st, body, _ = http("POST", API + "/v1/secrets/%s/value" % o[1]["metadata"]["id"], {"data": {"value": v}}, token=KEY)
        if st // 100 != 2:
            raise SystemExit("write a Secret's value: %s %s" % (st, body))
        return o[1]["metadata"]["id"]
    doc = os.path.join(STATE, "vault.json")
    json.dump({"metadata": {"name": TAG}, "spec": {"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": secret("access", ACCESS), "secretKeySecretId": secret("secret", SECRET)}}, open(doc, "w"))
    vault = json.loads(cli("backup", "vault", "create", "--file", doc, "--json"))["metadata"]["id"]
    password = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("backup", "vault", "create-key", vault), re.M).group(1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", password[-9:])
    source = db("select instance_id from instance")[0][0]
    projects = db("select count(*) from resources where kind='Project'")[0][0]
    pdoc = os.path.join(STATE, "policy.json")
    json.dump({"metadata": {"name": "platform"}, "spec": {"vault": vault, "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 3}}, open(pdoc, "w"))
    until("the policy is saved", lambda: pb("policy", "set", "--policy", "@" + pdoc)[0] == 0, 120, 3)
    code, kit, err = pb("kit", "create")
    KIT = os.path.join(STATE, "kit.txt")
    open(KIT, "w", encoding="utf-8", newline="\n").write(kit)
    pb("kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", kit, re.M).group(1))
    code, out, err = pb("run", "--json")
    B1 = json.loads(out)["metadata"]["id"]
    p, c = ended(B1)
    if not check("the source's backup succeeds", p.get("phase") == "Succeeded", c.get("message")):
        raise SystemExit("no backup")
    admin_sha = secret_sha(KC, NS_ID, "serendip-identity-admin")
    keys_sha = hashlib.sha256(open(CREDS, "rb").read()).hexdigest()

    # A backup from a newer Serendip: format 2.
    kill()

    def swap():
        # Windows keeps a killed program's file open for a moment.
        try:
            shutil.copy(NEWER, os.path.join(STATE, "bin", "serendipd.exe"))
            return True
        except PermissionError:
            return False
    until("the old serendipd's file is free", swap, 60, 1)
    serve()
    until("the newer build is ready", ready, 300, 1)
    code, out, err = pb("run", "--json")
    B2 = json.loads(out)["metadata"]["id"]
    p, c = ended(B2)
    check("the newer build's backup succeeds, of format 2", p.get("phase") == "Succeeded" and p.get("versions", {}).get("format") == 2, (c.get("message"), p.get("versions")))
    kill()
    say("source install %s, %d Projects; backups %s (format 1) and %s (format 2)" % (source, projects, B1, B2))

    out, _ = mk.communicate(timeout=300)
    if mk.returncode:
        raise SystemExit("kind create: " + out.decode(errors="replace")[-1000:])
    say("the new cluster %s is up" % TC)

    # --- refusals -------------------------------------------------------------
    files0, cluster0 = folder(), cluster_state()
    code, out = restore("--yes", "--backup", B1, kit=kit_with(kit, "encryption-key", "wrong-" + "x" * 20))
    refused("a kit with the wrong encryption key", code, out, "another encryption key", files0, cluster0)
    code, out = restore("--yes", "--backup", B1, kit=kit_with(kit, "access-key", "GKwrong00000000000000000"))
    refused("a kit with the wrong access key", code, out, "can't be read with the kit's keys", files0, cluster0)
    code, out = restore("--yes", "--backup", B2)
    refused("a backup of a newer format", code, out, "format 2", files0, cluster0)
    code, out = restore("--backup", B1, stdin="no\n")
    refused("no confirmation", code, out, "not confirmed", files0, cluster0)
    s, t = sqlite3.connect(DB), sqlite3.connect(RDB)
    s.backup(t), s.close(), t.close()
    files1 = {k: v for k, v in folder().items() if not k.endswith(".lock")}
    code, out = restore("--yes", "--backup", B1)
    refused("a store here with Projects", code, out, "Project(s)", files1, cluster0)
    for ext in ("", "-wal", "-shm"):
        if os.path.exists(RDB + ext):
            os.remove(RDB + ext)
    # An empty serendipd, without a cluster, running on the store.
    empty = subprocess.Popen([SERENDIPD], env=dict(clean_env(), SERENDIP_DB_PATH=RDB, SERENDIP_ADDR="127.0.0.1:8099"), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        until("the empty serendipd answers", lambda: http("GET", "http://127.0.0.1:8099/healthz")[0] == 200 if empty.poll() is None else SystemExit("it stopped"), 60, 1)
        files2 = {k: v for k, v in folder().items() if not k.endswith(".lock") and "-wal" not in k and "-shm" not in k}
        code, out = restore("--yes", "--backup", B1)
        check("a running serendipd: refused, saying why", code not in (0, None) and "serendipd is running" in out, out.strip().splitlines()[-1][:200])
        check("a running serendipd: nothing written on the cluster", cluster_state() == cluster0, cluster_state())
    finally:
        empty.terminate()
        empty.wait(30)
    os.makedirs(os.path.dirname(RCREDS))
    open(RCREDS, "w").write('{"the empty install": "its own keys"}')
    empty_install = store_facts(RDB)["install"]
    say("an empty Serendip ran here: install %s" % empty_install)

    # --- cut short, and again -------------------------------------------------
    kills = [("after fetch", after("fetch")), ("2 s into 5 (Secrets)", during("5", 2)), ("after secrets", after("secrets")),
             ("15 s into 6 (sign-in)", during("6", 15)), ("after identity", "identity"), ("after store", "store"),
             ("after mark", "mark"), ("after move", "move")]
    for name, when in kills:
        say("-- a restore killed %s" % name)
        if isinstance(when, str):
            code, out = restore("--yes", "--backup", B1, exe=KILLPOINTS, env_extra={"T012_KILL_AFTER": when})
        else:
            code, out = restore("--yes", "--backup", B1, kill_when=when)
        if code is not None:
            check("killed %s: it was still running" % name, False, "exit %s" % code)
            break
        good, why = serendipd_refuses()
        check("killed %s: serendipd refuses to start" % name, good, why)
        f = store_facts(RDB)
        if name == "after move":
            check("killed %s: the restored store is in place, and only the journal lags" % name, f and f["paused"], f)
        else:
            check("killed %s: the store in place isn't the restored one" % name, f and f["install"] == empty_install and not f["paused"], f)
    say("-- the last run")
    t0 = time.time()
    code, out = restore("--yes", "--backup", B1)
    check("the restore ends whole", code == 0 and "Restored platform backup " + B1 in out, out.strip().splitlines()[-3:])
    say("the last run took %.0f s" % (time.time() - t0))

    # --- what it left ---------------------------------------------------------
    j = journal()
    f = store_facts(RDB)
    check("the store in place: a new install, paused, with the old one's Projects", f and f["paused"] and f["install"] == j.get("newInstall") and f["install"] not in (source, empty_install) and f["projects"] == projects, f)
    check("the restore is in its audit log", f and f["audit"] > 0, f and f["audit"])
    check("the journal is finished, every step recorded", j.get("finishedAt") and len(j.get("done", {})) == 6, sorted(j.get("done", {})))
    check("the vault's mark is the new install's", mark() == j.get("newInstall"), mark())
    check("the Secrets service's keys are the backup's", hashlib.sha256(open(RCREDS, "rb").read()).hexdigest() == keys_sha)
    aside = [p for p in os.listdir(os.path.dirname(RCREDS)) if ".before-restore" in p]
    check("the keys that were here are moved aside", len(aside) == 1 and "the empty install" in open(os.path.join(os.path.dirname(RCREDS), aside[0])).read(), aside)
    moved = [p for p in os.listdir(NEW) if ".before-restore-" in p]
    check("the empty store is moved aside, with its install", any(store_facts(os.path.join(NEW, p)) and store_facts(os.path.join(NEW, p))["install"] == empty_install for p in moved if p.endswith(".db") or re.search(r"Z$", p)), moved)
    check("the admin password is the backup's", secret_sha(TKC, NS_ID, "serendip-identity-admin") == admin_sha)
    reps = json.loads(run("kubectl", "--kubeconfig", TKC, "-n", NS_ID, "get", "deploy", "-o", "json").stdout)["items"]
    check("sign-in is installed with nothing running", reps and all(d["spec"].get("replicas") == 0 for d in reps), [d["metadata"]["name"] for d in reps])
    check("the Secrets volume is there, with nothing running on it", "openbao-data" in cluster_state()[1] and not json.loads(run("kubectl", "--kubeconfig", TKC, "-n", "serendip-system", "get", "pods", "-o", "json").stdout)["items"], cluster_state())
    left = [o["metadata"]["name"] for k in ("jobs", "secrets") for o in json.loads(run("kubectl", "--kubeconfig", TKC, "get", k, "-A", "-l", "serendip.dev/platform-backup-id", "-o", "json").stdout)["items"]]
    check("no Job or Secret of the restore is left", not left, left)
    check("the staging folder, which held keys, is gone", not [p for p in os.listdir(NEW) if p.startswith("restore-")])
    settings = open(os.path.join(NEW, "restored-settings.env")).read()
    check("the settings are written, the machine's commented out", "# SERENDIP_DB_PATH=" in settings or "SERENDIP_DB_PATH" not in settings, settings.count("\n"))
    check("no run printed a key or the admin password", not any(s_ in o for o in outputs for s_ in (ACCESS, SECRET, password, open(os.path.join(DEV, "openbao-init.json")).read()[:40])), len(outputs))
    code, out = restore("--yes", "--backup", B1)
    check("run again: nothing to do", code == 0 and "nothing to do" in out, out.strip()[-120:])

    # --- an older Serendip's backup -------------------------------------------
    set_mark(source)  # as if this restore hadn't taken the vault
    NEW2 = os.path.join(STATE, "new-machine-0017")
    os.makedirs(NEW2)
    db2 = os.path.join(NEW2, "serendip.db")
    code, out = restore("--yes", "--backup", B1, exe=OLDER, db=db2, creds=os.path.join(NEW2, "openbao-init.json"))
    f2 = store_facts(db2)
    check("a build with migration 0017 restores the schema-16 backup, brought up to date", code == 0 and f2 and f2["schema"] == 17 and f2["paused"] and f2["projects"] == projects, (code, f2))
    check("...and its prepare says so", "schema 16 to 17" in out, [l for l in out.splitlines() if "schema" in l][:2])
    check("the first restore's store stays at schema 16", f["schema"] == 16, f["schema"])
finally:
    try:
        kill()
    except Exception:
        pass
    try:
        clean_up()
    finally:
        run("kind", "delete", "cluster", "--name", TC, "--kubeconfig", TKC, ok=False)
say("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(1 if failed else 0)
