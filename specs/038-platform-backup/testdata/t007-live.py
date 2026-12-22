"""Spec 038 T007 live on kind: criteria 1 and 2, criterion 3's apps, and kills.

    python t007-live.py WORKDIR ENDPOINT [ROUNDS]
    python t007-live.py WORKDIR ENDPOINT clean TAG

It runs serendipd on a copy of serendip-t018's store, so the real one isn't
touched. No other serendipd may run. ENDPOINT is an S3 store outside the
cluster, its credentials in WORKDIR/garage/garage.env. WORKDIR/bin has both
programs built. The API key is given the role that may write Secret values, in
the copy only.

Secrets, people and role assignments are written without pause while ROUNDS
backups run one after another, and an app is asked for an answer every 0.2 s.
Then each backup is restored into throwaway containers: every Secret in its
store must have its value, not older than the last one acknowledged before the
stop, and every role assignment's person must exist.

There's no API for platform backups before T009, so the policy, its confirmed
recovery kit and the backups are written to the store.
"""
import base64, concurrent.futures, glob, hashlib, json, os, re, secrets, shutil, socket, sqlite3, subprocess, sys, threading, time, urllib.error, urllib.parse, urllib.request, uuid

WORK, ENDPOINT = os.path.abspath(sys.argv[1]), sys.argv[2]
ROUNDS = int(sys.argv[3]) if sys.argv[3:] and sys.argv[3] != "clean" else 20
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
CLEAN = sys.argv[4] if sys.argv[3:4] == ["clean"] else ""  # only clean up after that run
TAG = CLEAN or "t007-" + secrets.token_hex(3)
DEV, STATE = os.path.expanduser("~/.serendip-t018"), os.path.join(WORK, "state-" + TAG)
DB, KC, API = os.path.join(STATE, "serendipd.db"), os.path.join(DEV, "t018.kubeconfig"), "http://127.0.0.1:8088"
CREDS = os.path.join(STATE, "openbao-init.json")
env = dict(l.strip().split("=", 1) for l in open(os.path.join(WORK, "garage", "garage.env")))
ACCESS, SECRET, BUCKET = (env["GARAGE_DEFAULT_" + k] for k in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
KEY = next(l.strip().split("=", 1)[1] for l in open(os.path.join(DEV, "t023-keys.env")) if l.startswith("verifier="))
BAO = "quay.io/openbao/openbao:2.7.1"
APP = "http://env-a1fc739c62-openchoreo-control-plane.localhost:30080/cmp-2abd6ba0c4-http"
failed = []

# The sign-in helpers of T001's harness, as they are.
src = open(os.path.join(HERE, "t001-1-comeback.py"), encoding="utf-8").read()
GATEWAY, NS_ID = 30080, "serendip-identity"


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(os.path.join(WORK, "t007-live.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def check(what, good, detail=""):
    say(("PASS " if good else "FAIL ") + what + ("  %s" % (detail,) if detail != "" else ""))
    if not good:
        failed.append(what)
    return good


def run(*args, ok=True, env=None, stdin=None):
    r = subprocess.run(args, capture_output=True, env=env, input=stdin)
    if ok and r.returncode:
        raise SystemExit("%s\n%s" % (" ".join(args[:6]), r.stderr.decode("utf-8", "replace")[-2000:]))
    return r


def kube(*args, ok=True, stdin=None):
    return run("kubectl", "--kubeconfig", KC, *args, ok=ok, stdin=stdin).stdout.decode("utf-8", "replace")


def kget(*args):
    return json.loads(kube("get", *args, "-o", "json"))


exec(compile(src[src.index("# --- people"):src.index("def value_matches")] + src[src.index("def admin_password"):src.index("def who(")], "t001-1-comeback.py", "exec"))


def cli(*args, ok=True):
    r = run(os.path.join(WORK, "bin", "serendip.exe"), *args, ok=ok, env=dict(os.environ, SERENDIP_SERVER=API, SERENDIP_API_KEY=KEY, SERENDIP_CONFIG_DIR=os.path.join(STATE, "cli")))
    return r.stdout.decode("utf-8", "replace")


def until(what, f, limit=300, every=0.5):
    end = time.time() + limit
    while time.time() < end:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


# --- serendipd ----------------------------------------------------------------
def serve():
    path = os.path.join(STATE, "dev-up.log")
    with open(path, "w") as f:
        code = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"), "-StateDir", STATE, "-Cluster", "serendip-t018", "-NoBuild"],
                               stdout=f, stderr=f, stdin=subprocess.DEVNULL)
    if code:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read()[-2000:])


def ready():
    try:
        r = json.loads(cli("readiness", "--json", ok=False) or "{}")
    except ValueError:
        return False
    return all(r.get(c, {}).get("ready") for c in ("secrets", "identity", "gateway", "application-platform"))


def kill():
    """Only the serendipd this run started: its own pid file."""
    run("taskkill", "/F", "/PID", open(os.path.join(STATE, "serendipd.pid")).read().strip(), ok=False)


def db(q, *a, write=False):
    c = sqlite3.connect(DB, timeout=20)
    try:
        rows = c.execute(q, a).fetchall()
        if write:
            c.commit()
        return rows
    finally:
        c.close()


def uuid7():
    b = bytearray(int(time.time() * 1000).to_bytes(6, "big") + os.urandom(10))
    b[6], b[8] = b[6] & 0x0F | 0x70, b[8] & 0x3F | 0x80
    return str(uuid.UUID(bytes=bytes(b)))


def put(kind, name, spec, status):
    id, now = uuid7(), time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    db("insert into resources (id, kind, name, spec, status, created_at, updated_at) values (?,?,?,?,?,?,?)", id, kind, name, json.dumps(spec), json.dumps(status), now, now, write=True)
    return id


def ask():
    time.sleep(0.002)  # IDs sort by time
    return put("PlatformRecoveryPoint", "platform-" + secrets.token_hex(3), {"vault": vault}, {"phase": "Queued", "stopDecision": "live check"})


def point(id):
    return json.loads(db("select status from resources where id=?", id)[0][0])


def ended(id, limit=240):
    until("backup %s is settled" % id, lambda: point(id).get("settled"), limit, 1)
    p = point(id)
    return p, next((c for c in p.get("conditions", []) if c["type"] == "Ready"), {})


# --- the vault ----------------------------------------------------------------
def restic(*args, volume=None, ok=True):
    e = dict(os.environ, AWS_ACCESS_KEY_ID=ACCESS, AWS_SECRET_ACCESS_KEY=SECRET, AWS_DEFAULT_REGION="garage", RESTIC_PASSWORD=password, MSYS_NO_PATHCONV="1",
             RESTIC_REPOSITORY="s3:http://t038-garage:3900/%s/%s/platform/%s" % (BUCKET, TAG, install))
    names = [x for n in ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION", "RESTIC_PASSWORD", "RESTIC_REPOSITORY") for x in ("-e", n)]
    return run("docker", "run", "--rm", "--network", "kind", *names, *(["-v", volume + ":/out"] if volume else []), "restic/restic:0.20.0", "--no-lock", "--quiet", *args, env=e, ok=ok).stdout


def snapshots():
    out = {}
    for s in json.loads(restic("snapshots", "--json") or b"[]"):
        tags = s.get("tags") or []
        out.setdefault(next(t[3:] for t in tags if t.startswith("rp-")), {})[next(t[5:] for t in tags if t.startswith("part-"))] = s["id"]
    return out


# --- writers ------------------------------------------------------------------
stopping, lock = threading.Event(), threading.Lock()
acked, people_made, errors, people_ids = {}, [], {"secrets": 0, "people": 0}, []


def value(name, seq):
    return "%d:%s" % (seq, hashlib.sha256(("%s %s %d" % (TAG, name, seq)).encode()).hexdigest())


def write_secrets():
    """60 new Secrets, then new values for them, over and over."""
    ids, seq = {}, 0
    while not stopping.is_set():
        seq += 1
        name = "%s-w%d" % (TAG, seq % 60)
        try:
            if name not in ids:
                st, o, _ = http("POST", API + "/v1/secrets", {"metadata": {"name": name}, "spec": {"path": TAG + "/" + name}}, token=KEY)
                if st != 201:
                    raise OSError(st)
                ids[name] = o["metadata"]["id"]
            st, _, _ = http("POST", API + "/v1/secrets/%s/value" % ids[name], {"data": {"value": value(name, seq)}}, token=KEY)
            if st // 100 != 2:
                raise OSError(st)
            with lock:
                acked.setdefault(name, []).append((time.time(), seq))
        except (OSError, KeyError, TypeError):
            errors["secrets"] += 1
            time.sleep(0.1)


def write_people():
    """A person, then a role for them, over and over."""
    while not stopping.is_set():
        try:
            with Forward() as t:
                me = http("GET", t.base + "/users?limit=1", token=t.token)[1]["users"][0]
                while not stopping.is_set():
                    name = TAG + "-" + secrets.token_hex(4)
                    st, u, _ = http("POST", t.base + "/users", {"ouId": me["ouId"], "type": me["type"], "attributes": {"username": name, "password": secrets.token_urlsafe(16) + "aA1!", "email": name + "@example.com", "name": name}}, token=t.token)
                    if st != 201:
                        raise OSError(st)
                    people_ids.append(u["id"])
                    st, o, _ = http("POST", API + "/v1/authorization/roleAssignments", {"metadata": {"name": name}, "spec": {"principal": {"type": "person", "id": u["id"]}, "roleDefinitionId": READER, "scope": {}}}, token=KEY)
                    if st != 201:
                        raise OSError("%s %s" % (st, o))
                    with lock:
                        people_made.append((time.time(), u["id"]))
                    time.sleep(0.2)
        except (OSError, KeyError, TypeError, IndexError, SystemExit) as e:
            errors["people"] += 1
            errors["last"] = str(e)[:200]
            time.sleep(0.3)


app = {"asked": 0, "bad": []}


def ask_app():
    while not stopping.is_set():
        t = time.time()
        try:
            st = http("GET", APP)[0]
        except OSError as e:
            st = type(e).__name__
        app["asked"] += 1
        if st != app["want"]:
            app["bad"].append((time.strftime("%H:%M:%S", time.localtime(t)), st))
        time.sleep(0.2)


# --- a backup, restored on its own --------------------------------------------
def verify(id, parts, port):
    """What's wrong with the backup, as a list, and how much was compared."""
    wrong, vol, name = [], "t038-v-" + id[-6:], "t038-c-" + id[-6:]
    d = os.path.join(WORK, "v7", id)
    os.makedirs(d, exist_ok=True)
    try:
        host = {}
        for f, where in (("store.db", "scratch"), ("secrets-keys.json", "private"), ("settings.json", "private"), ("admin-password", "private"), ("manifest.json", "private")):
            host[f] = restic("dump", parts["host"], "/%s/state/%s" % (where, f))
        m = json.loads(host["manifest.json"])
        for f, sum in m["host"].items():
            if hashlib.sha256(host[f]).hexdigest() != sum:
                wrong.append(f + " isn't what the manifest says")
        if m["snapshots"] != {p: parts[p] for p in ("secrets", "identity")}:
            wrong.append("the manifest names other snapshots")
        run("docker", "volume", "create", vol)
        for p in ("secrets", "identity"):
            restic("restore", parts[p] + ":/scratch/state", "--target", "/out/" + p, "--verify", volume=vol)
        sums = run("docker", "run", "--rm", "-v", vol + ":/v:ro", "--entrypoint", "sh", "restic/restic:0.20.0", "-c", "cd /v; find secrets identity -type f | xargs sha256sum", env=dict(os.environ, MSYS_NO_PATHCONV="1")).stdout.decode()
        got = {p: {} for p in ("secrets", "identity")}
        for l in sums.splitlines():
            s, path = l.split("  ", 1)
            p, rest = path.split("/", 1)
            got[p][rest] = s
        if got != m["files"]:
            wrong.append("the files aren't the manifest's")
        with open(os.path.join(d, "store.db"), "wb") as f:
            f.write(host["store.db"])
        c = sqlite3.connect(os.path.join(d, "store.db"))
        rows = c.execute("select name, json_extract(status, '$.providerPath') from resources where kind='Secret' and json_extract(status, '$.lastSyncedAt') is not null").fetchall()
        persons = {r[0] for r in c.execute("select json_extract(spec, '$.principal.id') from resources where kind='RoleAssignment' and json_extract(spec, '$.principal.type')='person' and name like ?", (TAG + "%",))}
        c.close()
        # People.
        tar = os.path.join(d, "entitydb.db")
        run("docker", "create", "--name", name + "-cp", "-v", vol + ":/v:ro", "restic/restic:0.20.0")
        for suffix in ("", "-wal", "-shm"):
            run("docker", "cp", name + "-cp:/v/identity/database/entitydb.db" + suffix, tar + suffix, ok=suffix == "")
        run("docker", "rm", "-f", name + "-cp", ok=False)
        c = sqlite3.connect(tar)
        known = set()
        for (t,) in c.execute("select name from sqlite_master where type='table'").fetchall():
            for col in [r[1] for r in c.execute('pragma table_info("%s")' % t)]:
                if col.lower() in ("id", "entity_id", "user_id"):
                    known |= {r[0] for r in c.execute('select "%s" from "%s"' % (col, t))}
        c.close()
        missing = persons - known
        if missing:
            wrong.append("%d role assignments name nobody" % len(missing))
        since = time.mktime(time.strptime(point(id)["stop"]["since"][:19], "%Y-%m-%dT%H:%M:%S")) - time.timezone
        with lock:
            late = {p for t, p in people_made if t < since - 1} - persons
            owed = {n: max((s for t, s in v if t < since - 1), default=0) for n, v in acked.items()}
        if late:
            wrong.append("%d people acknowledged before the stop have no role" % len(late))
        # Secrets.
        hcl = 'storage "pebbledb" { path = "/v/secrets/data" }\nlistener "tcp" { address = "0.0.0.0:8200" tls_disable = true }\n'
        run("docker", "run", "-d", "--name", name, "--memory", "256m", "-p", "127.0.0.1:%d:8200" % port, "-v", vol + ":/v", "-e", "HCL=" + hcl, "--user", "0", "--entrypoint", "sh", BAO, "-c", 'printf "%s" "$HCL" >/tmp/s.hcl; exec bao server -config=/tmp/s.hcl')
        keys = json.loads(host["secrets-keys.json"])
        unseal, root = keys["unsealKey"], keys["rootToken"]

        def bao(method, path, body=None):
            req = urllib.request.Request("http://127.0.0.1:%d/v1/%s" % (port, path), method=method, data=None if body is None else json.dumps(body).encode(), headers={"X-Vault-Token": root})
            with urllib.request.urlopen(req, timeout=10) as r:
                return json.loads(r.read() or b"{}")

        def up():
            try:
                s = bao("GET", "sys/seal-status")
                if s.get("sealed"):
                    bao("PUT", "sys/unseal", {"key": unseal})
                return not s.get("sealed")
            except (OSError, urllib.error.URLError):
                return False
        until("the copy of OpenBao opens", up, 60, 0.2)
        for n, path in rows:
            try:
                v = bao("GET", path)["data"]["data"]
            except (OSError, urllib.error.URLError, KeyError, TypeError) as e:
                wrong.append("%s has no value: %s" % (n, e))
                continue
            if n in owed:
                seq = int(v["value"].split(":")[0])
                if v["value"] != value(n, seq):
                    wrong.append(n + " has another's value")
                elif seq < owed[n]:
                    wrong.append("%s: value %d, acknowledged %d" % (n, seq, owed[n]))
        return wrong, (len(rows), len(persons), sum_files(m))
    except SystemExit as e:
        return wrong + [str(e)[-400:]], (0, 0, 0)
    finally:
        run("docker", "rm", "-f", name, name + "-cp", ok=False)
        run("docker", "volume", "rm", "-f", vol, ok=False)
        shutil.rmtree(d, ignore_errors=True)


def sum_files(m):
    return sum(len(v) for v in m["files"].values())


def services():
    return {n: kget("pods", "-n", ns, "-l", l)["items"] for n, ns, l in (("secrets", "serendip-system", "app=openbao"), ("identity", NS_ID, "app.kubernetes.io/name=thunderid,app.kubernetes.io/component!=setup"))}


def both_up():
    return all(len(p) == 1 and all(c.get("ready") for c in p[0]["status"].get("containerStatuses", [{}])) for p in services().values())


def lefts():
    """Jobs, Secrets and store copies left by platform backups."""
    out = [o["metadata"]["name"] for k in ("jobs", "secrets") for o in kget(k, "-A", "-l", "serendip.dev/platform-backup-id")["items"]]
    return out + [os.path.basename(p) for p in glob.glob(os.path.join(STATE, "platform-backup-*"))]


def clean_up():
    """The people and values of TAG's run, found in its store and by name."""
    stopping.set()
    say("removing what %s made" % TAG)
    gone, left = 0, {r[0] for r in db("select json_extract(spec, '$.principal.id') from resources where kind='RoleAssignment' and name like ? and json_extract(spec, '$.principal.type')='person'", TAG + "-%")} | set(people_ids)
    tries = 0
    while tries < 5:  # in a row with nothing deleted: a port-forward stalls after some hundred requests
        tries, before = tries + 1, gone
        try:
            with Forward() as t:
                at = 0
                while True:
                    page = http("GET", t.base + "/users?limit=100&offset=%d" % at, token=t.token)[1].get("users") or []
                    left |= {u["id"] for u in page if TAG + "-" in json.dumps(u)}
                    at += len(page)
                    if len(page) < 100:
                        break
                for p in sorted(left):
                    if http("DELETE", t.base + "/users/" + p, token=t.token)[0] in (200, 204, 404):
                        left.discard(p)
                        gone += 1
            break
        except (OSError, SystemExit, AttributeError) as e:
            if gone > before:
                tries = 0
            else:
                say("again:", type(e).__name__, str(e)[:100])
                time.sleep(3)
    say("people deleted: %d, left: %d" % (gone, len(left)))
    paths = {r[0] for r in db("select json_extract(status, '$.providerPath') from resources where kind='Secret' and name like ?", TAG + "%") if r[0]}
    with open(CREDS) as f:
        token = json.load(f)["rootToken"]
    script = '''read -r BAO_TOKEN; export BAO_TOKEN BAO_ADDR=https://127.0.0.1:8200 BAO_SKIP_VERIFY=true; n=0
while read -r p; do bao kv metadata delete -mount=secret "$p" >/dev/null </dev/null && n=$((n+1)); done; echo $n'''
    r = run("kubectl", "--kubeconfig", KC, "-n", "serendip-system", "exec", "-i", "openbao-0", "--", "sh", "-c", script,
            stdin="\n".join([token] + [p.replace("secret/data/", "", 1) for p in sorted(paths)] + [""]).encode(), ok=False)
    say("values deleted: %s of %d" % (r.stdout.decode().strip(), len(paths)))


# --- the run ------------------------------------------------------------------
if CLEAN:
    clean_up()
    sys.exit()
try:
    http("GET", API + "/healthz")
    raise SystemExit("a serendipd already answers at " + API)
except OSError:
    pass
os.makedirs(os.path.join(STATE, "bin"))
shutil.copy(os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(STATE, "bin"))
s, t = sqlite3.connect(os.path.join(DEV, "t023.db")), sqlite3.connect(DB)
s.backup(t), s.close(), t.close()
shutil.copy(os.path.join(DEV, "openbao-init.json"), CREDS)
with open(os.path.join(STATE, "dev-up.env"), "w", newline="\n") as f:
    f.write("Kubeconfig=%s\nDb=serendipd.db\nOpenBaoCredentials=openbao-init.json\nApiKeysFile=%s\nAddr=127.0.0.1:8088\n" % (KC, os.path.join(DEV, "t023-keys.env")))
vault, password = "", ""
proxy = None
serve()
until("the platform is ready", ready, 300, 1)
roles = {r["metadata"]["name"]: r["metadata"]["id"] for r in json.loads(cli("access", "roles", "list", "--json"))}
READER = roles["Reader"]
st, o, _ = http("POST", API + "/v1/authorization/roleAssignments", {"metadata": {"name": TAG}, "spec": {"principal": {"type": "apiKey", "id": "verifier"}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}}, token=KEY)
if st != 201:
    raise SystemExit("the role to write values: %s %s" % (st, o))
try:
    def secret(name, v):
        o = http("POST", API + "/v1/secrets", {"metadata": {"name": TAG + "-" + name}, "spec": {"path": TAG + "/" + name}}, token=KEY)
        st, b, _ = http("POST", API + "/v1/secrets/%s/value" % o[1]["metadata"]["id"], {"data": {"value": v}}, token=KEY)
        if st // 100 != 2:
            raise SystemExit("write a Secret's value: %s %s" % (st, b))
        return o[1]["metadata"]["id"]
    doc = os.path.join(STATE, "doc.json")
    json.dump({"metadata": {"name": TAG}, "spec": {"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": secret("access", ACCESS), "secretKeySecretId": secret("secret", SECRET)}}, open(doc, "w"))
    vault = json.loads(cli("backup", "vault", "create", "--file", doc, "--json"))["metadata"]["id"]
    password = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("backup", "vault", "create-key", vault), re.M).group(1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", password[-9:])
    install = db("select instance_id from instance")[0][0]

    p, c = ended(ask())
    check("without a recovery kit nothing is stopped", c.get("reason") == "RecoveryKitNotSaved" and "stop" not in p, c.get("message"))
    put("PlatformBackupPolicy", "platform", {"vault": vault, "schedule": {}, "keep": 7}, {"kit": {"confirmedAt": "2026-12-20T00:00:00Z", "confirmedBy": "t007", "from": {"install": install, "vault": vault}}})

    # 1. Backups under constant writes.
    app["want"] = http("GET", APP)[0]
    threads = [threading.Thread(target=f, daemon=True) for f in (write_secrets, write_people, ask_app)]
    for th in threads:
        th.start()
    until("every Secret has a value, and people are made", lambda: len(acked) == 60 and len(people_made) > 10, 120)
    ids, start = [ask() for _ in range(ROUNDS)], time.time()
    outages, good = [], []
    for id in ids:
        p, c = ended(id)
        if c.get("status") == "True":
            s = p["stop"]
            at = lambda v: time.mktime(time.strptime(v[:19], "%Y-%m-%dT%H:%M:%S")) + float("0" + re.search(r"(\.\d+)?Z", v).group(1) if "." in v else 0)
            outages.append(at(s["startedAgainAt"]) - at(s["since"]))
            good.append(id)
        else:
            say("  ", id, p["phase"], c.get("reason"), c.get("message"))
    writes = sum(len(v) for v in acked.values())
    stopping.set()
    for th in threads:
        th.join(30)
    check("every backup succeeded", len(good) == ROUNDS, "%d of %d in %d s" % (len(good), ROUNDS, time.time() - start))
    o = sorted(outages)
    if o:
        say("stopped to serving again: %.1f s median, %.1f s worst" % (o[len(o) // 2], o[-1]))
    say("written meanwhile: %d values, %d people with a role; refused during the stops: %s" % (writes, len(people_made), errors))
    check("the app answered all along", not app["bad"], "%d times with %s, bad: %s" % (app["asked"], app["want"], app["bad"][:5]))
    check("nothing is left on the cluster or the disk", not lefts(), lefts())
    snaps = snapshots()
    check("the vault has three parts of each", all(set(snaps.get(i, {})) == {"secrets", "identity", "host"} for i in good) and len(snaps) == len(good), len(snaps))
    with concurrent.futures.ThreadPoolExecutor(3) as ex:
        res = list(ex.map(lambda a: verify(a[1], snaps[a[1]], 18300 + a[0]), enumerate(good)))
    for id, (wrong, n) in zip(good, res):
        if wrong:
            say("  ", id, wrong[:4])
    check("each restored backup agrees with itself", not any(w for w, _ in res), "compared in the last: %d Secrets, %d people, %d files" % res[-1][1])

    # 2. serendipd killed.
    def phase_is(id, want, more=lambda p: True):
        def f():
            p = point(id)
            return p["phase"] == want and more(p) or p["phase"] in ("Failed", "Succeeded")
        until("phase " + want, f, 120, 0.05)

    # Both are down together for under a second: too short for a kubectl each time.
    proxy = subprocess.Popen(["kubectl", "--kubeconfig", KC, "proxy", "--port=0"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    through = "http://" + proxy.stdout.readline().decode().split()[-1]

    def stopped():
        return not any(p["status"].get("phase") not in ("Succeeded", "Failed")
                       for ns, l in (("serendip-system", "app=openbao"), (NS_ID, "app.kubernetes.io/name=thunderid"))
                       for p in http("GET", through + "/api/v1/namespaces/%s/pods?labelSelector=%s" % (ns, urllib.parse.quote(l)))[1]["items"])

    def both_stopped(id):
        """Whether the moment was seen. If not, the backup has ended."""
        while point(id)["phase"] not in ("Failed", "Succeeded"):
            if point(id)["phase"] == "Copying" and stopped():
                return True
        return False
    for name, wait in {
        "while preparing": lambda id: phase_is(id, "Preparing"),
        "as the stop is recorded": lambda id: phase_is(id, "Copying"),
        "with both stopped": both_stopped,
        "as the upload begins": lambda id: phase_is(id, "Uploading"),
        "after two parts": lambda id: phase_is(id, "Uploading", lambda p: len(p.get("parts", [])) == 2),
    }.items():
        for _ in range(5):
            id = ask()
            if wait(id) is not False:
                break
            ended(id)
        else:
            check("killed " + name, False, "the moment was missed 5 times")
            continue
        was = point(id)["phase"]
        kill()
        t0 = time.time()
        serve()
        until("the platform is ready", ready, 300, 1)
        up = until("both serve", both_up, 120, 0.5) and time.time() - t0
        p, c = ended(id)
        snaps = snapshots()
        whole = set(snaps.get(id, {})) == {"secrets", "identity", "host"}
        check("killed " + name, (p["phase"] == "Succeeded") == whole and (whole or id not in snaps) and both_up() and not lefts(),
              "was %s; %s, %s; both up %.0f s after the kill; parts in the vault: %d" % (was, p["phase"], c.get("reason"), up, len(snaps.get(id, {}))))

    proxy.kill()

    # 3. A part that can't be read, named, with nothing stopped for it.
    os.rename(CREDS, CREDS + ".away")
    try:
        p, c = ended(ask())
    finally:
        os.rename(CREDS + ".away", CREDS)
    check("the keys can't be read", p["phase"] == "Failed" and [x["part"] for x in p.get("parts", [])] == ["host"] and "stop" not in p, c.get("message"))
    p, c = ended(ask())
    check("the next backup is good", c.get("status") == "True", c.get("message"))
    log = "".join(open(f, errors="replace").read() for f in glob.glob(os.path.join(STATE, "serendipd*.log")))
    creds = json.load(open(CREDS))
    hide = [v for v in [password, SECRET, admin_password(), KEY] + [x for x in creds.values() if isinstance(x, str)] if len(v) > 8]
    rows = json.dumps(db("select before, after from audit_log")) + json.dumps(db("select status from resources where kind like 'Platform%'"))
    check("no secret in the log, the audit log or the records", not any(h in log or h in rows for h in hide), "%d searched for" % len(hide))
finally:
    try:
        clean_up()
    finally:
        kill()
        if proxy:
            proxy.kill()
        os.remove(CREDS)  # it has the root token
say("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(1 if failed else 0)
