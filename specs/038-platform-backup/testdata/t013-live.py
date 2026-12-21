"""Spec 038 T013 live on kind: paused after a restore (criteria 7 and 8).

    python t013-live.py WORKDIR STAGE...

Stages, in order: cluster restore seed start paused watch resume cleanup.

WORKDIR/bin has serendipd.exe and serendip.exe built from the tree under
test. The backup restored is T012's last one, in the S3 store t038-garage,
with its kit in D:\\t038\\state-t012-e97ee4: a copy of serendip-t018's store.
The cluster is serendip-t038p, made here and deleted by cleanup; no other
cluster is touched. Nothing secret is logged: the kit's keys stay in its file.

seed writes into the restored store, before serendipd first starts, what
criterion 7 says the backup holds: an approved delete that hasn't run, a
retention rule with a backup to remove, and a schedule that is due. A real
backup only catches these by timing, so they're written in, and the log
says so. For criterion 8 it reads a role assignment that the restored
store has and the source store, after the backup, doesn't: one removed
after the backup.
"""
import json, os, re, secrets, shutil, sqlite3, subprocess, sys, time, urllib.error, urllib.request

WORK = os.path.abspath(sys.argv[1])
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
HERE = os.path.dirname(os.path.abspath(__file__))
CLUSTER, PORT, GATEWAY = "serendip-t038p", 8099, 30099
NODE = CLUSTER + "-control-plane"
STATE = os.path.join(WORK, "state")
KC, DB, CREDS = os.path.join(STATE, "kubeconfig"), os.path.join(STATE, "serendipd.db"), os.path.join(STATE, "openbao-init.json")
SOURCE = r"D:\t038\state-t012-e97ee4"
KIT = os.path.join(SOURCE, "kit.txt")
# The vault's newest backup is T012's format-2 one, refused by design.
BACKUP = "01a296d3-02be-7248-ab55-d429478422ee"
SERENDIPD, CLI = os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(WORK, "bin", "serendip.exe")
API = "http://127.0.0.1:%d" % PORT
LOG = os.path.join(WORK, "t013-live.log")
FACTS = os.path.join(WORK, "facts.json")


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(LOG, "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


failures = []


def check(what, ok, detail=""):
    say(("PASS " if ok else "FAIL ") + what, ("(%s)" % detail) if detail != "" else "")
    if not ok:
        failures.append(what)


def run(*args, ok=True, env=None, stdin=None):
    r = subprocess.run(args, capture_output=True, env=env, input=stdin)
    out, err = r.stdout.decode("utf-8", "replace"), r.stderr.decode("utf-8", "replace")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:8]), out[-2500:], err[-2500:]))
    return subprocess.CompletedProcess(args, r.returncode, out, err)


def clean_env():
    return {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}


def kube(*args, ok=True):
    return run("kubectl", "--kubeconfig", KC, *args, ok=ok).stdout


def facts(**new):
    f = json.load(open(FACTS)) if os.path.exists(FACTS) else {}
    if new:
        f.update(new)
        json.dump(f, open(FACTS, "w"), indent=1)
    return f


def key():
    return open(os.path.join(STATE, "api-keys.env")).read().strip().split("=", 1)[1]


def cli(*args, ok=True):
    return run(CLI, *args, ok=ok, env=dict(clean_env(), SERENDIP_SERVER=API, SERENDIP_API_KEY=key(), SERENDIP_CONFIG_DIR=os.path.join(STATE, "cli")))


def http(method, path, body=None):
    req = urllib.request.Request(API + path, method=method, data=None if body is None else json.dumps(body).encode(),
                                 headers={"Authorization": "Bearer " + key(), "Content-Type": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=60) as r:
            return r.status, json.loads(r.read() or b"null")
    except urllib.error.HTTPError as e:
        raw = e.read()
        try:
            return e.code, json.loads(raw)
        except ValueError:
            return e.code, raw.decode("utf-8", "replace")


def until(what, f, limit=600, every=2):
    end = time.time() + limit
    while time.time() < end:
        try:
            v = f()
        except Exception as e:  # noqa: BLE001 -- a probe that fails is "not yet"
            v = None
            last = e
        if v:
            return v
        time.sleep(every)
    raise SystemExit("timed out waiting for " + what)


def q(sql, *args, db=DB):
    c = sqlite3.connect(db)
    try:
        return c.execute(sql, args).fetchall()
    finally:
        c.close()


# --- stages -------------------------------------------------------------------
def cluster():
    if CLUSTER in run("kind", "get", "clusters").stdout.split():
        raise SystemExit(CLUSTER + " exists")
    os.makedirs(STATE, exist_ok=True)
    with open(os.path.join(STATE, "kind.yaml"), "w", newline="\n") as f:
        f.write(open(os.path.join(REPO, "profiles", "edge-1", "bench", "kind-t470.yaml"), encoding="utf-8").read().replace("30080", str(GATEWAY)))
    image = run("docker", "inspect", "serendip-t018-control-plane", "--format", "{{.Config.Image}}").stdout.strip()
    run("kind", "create", "cluster", "--name", CLUSTER, "--image", image, "--config", os.path.join(STATE, "kind.yaml"), "--kubeconfig", KC, "--wait", "180s")
    cache = os.path.join(REPO, "profiles", "edge-1", "bench", "registry-cache.sh").replace("\\", "/")
    if run("bash", cache, "running", ok=False).returncode == 0:
        run("bash", cache, "wire", CLUSTER)
    say("cluster", CLUSTER, "made from", image)


def restore():
    t0 = time.time()
    r = run(SERENDIPD, "restore", "--kit", KIT, "--db", DB, "--kubeconfig", KC, "--credentials", CREDS, "--backup", BACKUP, "--yes", ok=False, env=clean_env())
    for line in (r.stdout + r.stderr).splitlines():
        say("   | " + line)
    check("the restore finished", r.returncode == 0, "%d s, exit %d" % (time.time() - t0, r.returncode))
    rs = q("select restore, version from platform_restore")
    check("the store is paused", rs and json.loads(rs[0][0]).get("resumedAt") is None, rs and rs[0][1])



# --- the vault -------------------------------------------------------------------
import datetime, hashlib, hmac, urllib.parse
ENDPOINT, VBUCKET, VPREFIX = "http://192.168.56.1:3900", "t038", "t012-e97ee4"


def s3_request(method, key="", query="", body=b""):
    env = dict(l.strip().split("=", 1) for l in open(r"D:\t038\garage\garage.env") if "=" in l)
    access, secret = env["GARAGE_DEFAULT_ACCESS_KEY"], env["GARAGE_DEFAULT_SECRET_KEY"]
    t = datetime.datetime.now(datetime.timezone.utc)
    amz, day = t.strftime("%Y%m%dT%H%M%SZ"), t.strftime("%Y%m%d")
    host = urllib.parse.urlparse(ENDPOINT).netloc
    path = "/" + VBUCKET + ("/" + urllib.parse.quote(key) if key else "")
    ph = hashlib.sha256(body).hexdigest()
    canon = "\n".join([method, path, query, "host:" + host, "x-amz-content-sha256:" + ph, "x-amz-date:" + amz, "", "host;x-amz-content-sha256;x-amz-date", ph])
    scope = day + "/garage/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amz, scope, hashlib.sha256(canon.encode()).hexdigest()])
    k = ("AWS4" + secret).encode()
    for m in (day, "garage", "s3", "aws4_request"):
        k = hmac.new(k, m.encode(), hashlib.sha256).digest()
    sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
    req = urllib.request.Request(ENDPOINT + path + ("?" + query if query else ""), data=body if method == "PUT" else None, method=method, headers={
        "x-amz-date": amz, "x-amz-content-sha256": ph,
        "Authorization": "AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s" % (access, scope, sig)})
    return urllib.request.urlopen(req, timeout=30).read()


def unmark():
    """Test setup for a second run: gives the vault's mark back to the kit's
    install, which an earlier run's restore took (as T012's reruns did)."""
    old = json.loads(s3_request("GET", VPREFIX + "/platform/owner.json"))
    kit_install = re.search(r"(?m)^\s*install\s*[:=]\s*(\S+)", open(KIT).read())
    install = kit_install.group(1) if kit_install else "ae3ee439baf5b603190f8b5a734b740c"
    s3_request("PUT", VPREFIX + "/platform/owner.json", body=json.dumps({"install": install}).encode())
    say("test setup: the vault's mark given back from", old.get("install"), "to the kit's install", install)


def vault_objects():
    """The keys and sizes under the restored install's prefix (ListObjectsV2)."""
    env = dict(l.strip().split("=", 1) for l in open(r"D:\t038\garage\garage.env") if "=" in l)
    access, secret = env["GARAGE_DEFAULT_ACCESS_KEY"], env["GARAGE_DEFAULT_SECRET_KEY"]
    out, token = {}, None
    while True:
        params = {"list-type": "2", "prefix": VPREFIX + "/"}
        if token:
            params["continuation-token"] = token
        query = "&".join("%s=%s" % (urllib.parse.quote(k, safe=""), urllib.parse.quote(v, safe="")) for k, v in sorted(params.items()))
        t = datetime.datetime.now(datetime.timezone.utc)
        amz, day = t.strftime("%Y%m%dT%H%M%SZ"), t.strftime("%Y%m%d")
        host = urllib.parse.urlparse(ENDPOINT).netloc
        ph = hashlib.sha256(b"").hexdigest()
        canon = "\n".join(["GET", "/" + VBUCKET, query, "host:" + host, "x-amz-content-sha256:" + ph, "x-amz-date:" + amz, "", "host;x-amz-content-sha256;x-amz-date", ph])
        scope = day + "/garage/s3/aws4_request"
        sts = "\n".join(["AWS4-HMAC-SHA256", amz, scope, hashlib.sha256(canon.encode()).hexdigest()])
        k = ("AWS4" + secret).encode()
        for m in (day, "garage", "s3", "aws4_request"):
            k = hmac.new(k, m.encode(), hashlib.sha256).digest()
        sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
        req = urllib.request.Request(ENDPOINT + "/" + VBUCKET + "?" + query, headers={"x-amz-date": amz, "x-amz-content-sha256": ph,
            "Authorization": "AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s" % (access, scope, sig)})
        body = urllib.request.urlopen(req, timeout=30).read().decode()
        for key_, size in re.findall(r"<Key>([^<]+)</Key>.*?<Size>(\d+)</Size>", body, re.S):
            out[key_] = int(size)
        m = re.search(r"<NextContinuationToken>([^<]+)</NextContinuationToken>", body)
        if not m:
            return out
        token = m.group(1)


# --- what may not change while paused ------------------------------------------------
APP_KINDS = ("deployments", "statefulsets", "daemonsets", "jobs", "cronjobs", "services")


def snapshot():
    ro = "file:%s?mode=ro" % DB.replace("\\", "/")
    c = sqlite3.connect(ro, uri=True)
    try:
        res = {i: (k, v) for i, k, v in c.execute("select id, kind, resource_version from resources")}
        aud = {r[0]: r[1:] for r in c.execute("select id, actor, kind, coalesce(policy_decision, '') from audit_log")}
        restore = c.execute("select version, json_extract(restore, '$.resumedAt') from platform_restore").fetchone()
    finally:
        c.close()
    work = set()
    for k in APP_KINDS:
        for o in json.loads(kube("get", k, "-A", "-o", "json"))["items"]:
            md = o["metadata"]
            work.add((k, md["namespace"], md["name"], md.get("generation", 0)))
    crds = [l.split()[0] for l in kube("get", "crd", "-o", "name").split() if "openchoreo" in l]
    for crd in crds:
        name = crd.split("/", 1)[1]
        for o in json.loads(kube("get", name, "-A", "-o", "json", ok=False) or '{"items": []}')["items"]:
            md = o["metadata"]
            work.add((name, md.get("namespace", ""), md["name"], md.get("generation", 0)))
    ns = sorted(o["metadata"]["name"] for o in json.loads(kube("get", "ns", "-o", "json"))["items"])
    return {"resources": res, "audit": aud, "restore": restore, "cluster": work, "namespaces": ns, "vault": vault_objects()}


def compare(a, b):
    """What changed from snapshot a to b, apart from refused writes' audit rows."""
    d = {}
    changed = sorted("%s/%s %s->%s" % (b["resources"].get(i, a["resources"].get(i))[0], i, a["resources"].get(i, ("", None))[1], b["resources"].get(i, ("", None))[1])
                     for i in set(a["resources"]) | set(b["resources"]) if a["resources"].get(i) != b["resources"].get(i))
    if changed:
        d["resources"] = changed
    new_audit = [b["audit"][i] for i in set(b["audit"]) - set(a["audit"])]
    other = [r for r in new_audit if not r[2].startswith("deny: paused")]
    if other:
        d["audit"] = other
    d["refusals audited"] = len(new_audit) - len(other)
    if a["restore"] != b["restore"]:
        d["restore"] = (a["restore"], b["restore"])
    for k in ("cluster",):
        plus, minus = sorted(b[k] - a[k]), sorted(a[k] - b[k])
        if plus or minus:
            d[k] = {"new": plus, "gone": minus}
    if a["namespaces"] != b["namespaces"]:
        d["namespaces"] = (a["namespaces"], b["namespaces"])
    if a["vault"] != b["vault"]:
        d["vault"] = {"new": sorted(set(b["vault"]) - set(a["vault"])), "gone": sorted(set(a["vault"]) - set(b["vault"]))}
    return d


def save_snapshot(label, snap):
    s2 = dict(snap, cluster=sorted(snap["cluster"]))
    json.dump(s2, open(os.path.join(WORK, "snap-%s.json" % label), "w"), indent=0, default=list)


def load_snapshot(label):
    s2 = json.load(open(os.path.join(WORK, "snap-%s.json" % label)))
    s2["cluster"] = {tuple(x) for x in s2["cluster"]}
    s2["resources"] = {k: tuple(v) for k, v in s2["resources"].items()}
    s2["audit"] = {k: tuple(v) for k, v in s2["audit"].items()}
    s2["restore"] = tuple(s2["restore"]) if s2["restore"] else None
    return s2


# --- seed --------------------------------------------------------------------------
def uuid7(at=None):
    """A UUIDv7, as the store's IDs are: 48 bits of milliseconds, then
    random. IDs sort by time, so one for an older record takes its time."""
    v = (int((at or time.time()) * 1000) << 80) | (0x7 << 76) | (secrets.randbits(12) << 64) | (0b10 << 62) | secrets.randbits(62)
    h = "%032x" % v
    return "%s-%s-%s-%s-%s" % (h[:8], h[8:12], h[12:16], h[16:20], h[20:])


DEPLOYMENT = "01a1da7e-3348-7bc4-81ea-ee7cb781a220"  # t023-echo, which owns nothing
ASSIGNMENT = "01a296d3-00a5-7cc1-b6ae-b209bf6b0098"  # t012-e97ee4: verifier, Secrets Officer at /


def seed():
    c = sqlite3.connect(DB)
    now = datetime.datetime.now(datetime.timezone.utc)
    stamp = c.execute("select created_at from resources limit 1").fetchone()[0]
    fmt = (lambda t: t.strftime("%Y-%m-%dT%H:%M:%S.%f") + "000Z") if "." in stamp else (lambda t: t.strftime("%Y-%m-%dT%H:%M:%SZ"))
    assert stamp.endswith("Z"), stamp
    nows = fmt(now)
    # 1. An approved delete that hasn't run.
    dname, dver, downers = c.execute("select name, resource_version, owner_refs from resources where id = ?", (DEPLOYMENT,)).fetchone()
    chain, cur = [], json.loads(downers or "[]")
    while cur:
        chain.append({"kind": cur[0]["kind"], "id": cur[0]["id"]})
        row = c.execute("select owner_refs from resources where id = ?", (cur[0]["id"],)).fetchone()
        cur = json.loads(row[0] or "[]") if row else []
    spec = json.loads(c.execute("select spec from resources where id = ?", (DEPLOYMENT,)).fetchone()[0])
    approval = uuid7()
    status = {"phase": "Approved", "requestedBy": {"actor": "verifier", "principal": {"type": "apiKey", "id": "verifier"}},
              "requestedAt": nows, "requestDecision": "allow: Owner (01a1bf8c-5669-7bc4-9222-86e29254615c) at /",
              "targetName": dname, "targetVersion": dver, "ownerChain": chain,
              "blastRadius": [{"kind": "Deployment", "id": DEPLOYMENT, "name": dname, "lastSpec": spec}],
              "decision": {"byPolicy": True, "at": nows, "evidence": "allow: Owner (01a1bf8c-5669-7bc4-9222-86e29254615c) at /"},
              "conditions": [{"type": "Decided", "status": "True", "reason": "ApprovedByPolicy", "message": "seeded by t013-live.py", "lastTransitionTime": nows}]}
    c.execute("insert into resources (id, kind, name, labels, owner_refs, relationships, spec, status, resource_version, created_at, updated_at) values (?, 'Approval', ?, 'null', 'null', 'null', ?, ?, 1, ?, ?)",
              (approval, "delete Deployment/" + DEPLOYMENT, json.dumps({"action": {"verb": "delete", "target": {"kind": "Deployment", "id": DEPLOYMENT}}}), json.dumps(status), nows, nows))
    # 2. Retention with a backup to remove: keep 1, and two older good
    # backups the schedule made (retention counts only those), settled.
    pol_id, pol_spec, pol_status = c.execute("select id, spec, status from resources where kind = 'PlatformBackupPolicy'").fetchone()
    pol_spec, pol_status = json.loads(pol_spec), json.loads(pol_status)
    pol_spec["keep"] = 1
    # 3. A schedule that comes due while paused: daily, about 12 minutes from
    # now (the platform takes about 4 to come up), within the hour a late
    # backup may still run in.
    due = (now + datetime.timedelta(minutes=12)).replace(second=0, microsecond=0)
    pol_spec["schedule"] = {"frequency": "daily", "at": due.strftime("%H:%M"), "timeZone": "UTC"}
    pol_status.pop("nextRun", None)
    c.execute("update resources set spec = ?, status = ?, resource_version = resource_version + 1, updated_at = ? where id = ?", (json.dumps(pol_spec), json.dumps(pol_status), nows, pol_id))
    restored_point = c.execute("select spec, status, relationships, id from resources where kind = 'PlatformRecoveryPoint'").fetchone()
    olds = []
    for day in ("2026-12-19", "2026-12-20"):
        old_spec, old_status = json.loads(restored_point[0]), json.loads(restored_point[1])
        old_spec["scheduled"] = True
        old_status.update(startedAt=day + "T03:00:00Z", finishedAt=day + "T03:00:20Z", settled=True,
                          conditions=[{"type": "Ready", "status": "True", "reason": "Succeeded", "message": "seeded by t013-live.py", "lastTransitionTime": day + "T03:00:20Z"}])
        old_status.pop("stop", None)
        at = datetime.datetime.fromisoformat(day + "T03:00:00+00:00")
        old_point = uuid7(at.timestamp())
        c.execute("insert into resources (id, kind, name, labels, owner_refs, relationships, spec, status, resource_version, created_at, updated_at) values (?, 'PlatformRecoveryPoint', ?, 'null', 'null', ?, ?, ?, 1, ?, ?)",
                  (old_point, "platform-%s-030000" % day.replace("-", ""), restored_point[2], json.dumps(old_spec), json.dumps(old_status), day + "T03:00:00.000000000Z", day + "T03:00:20.000000000Z"))
        for fk, _, tk, ti, et, ca in c.execute("select * from edges where from_id = ?", (restored_point[3],)).fetchall():
            c.execute("insert into edges values (?, ?, ?, ?, ?, ?)", (fk, old_point, tk, ti, et, ca))
        olds.append(old_point)
    old_point = olds[0]  # the oldest: past what the policy keeps
    c.commit()
    c.close()
    facts(approval=approval, old_point=old_point, kept_point=olds[1], policy=pol_id, due=due.timestamp())
    say("seeded (written into the restored store, not caught by the backup): approved delete", approval, "of Deployment", dname,
        "v%d; the platform policy keeps 1, with two older scheduled good backups %s, the oldest past it; daily at %s UTC, due while paused" % (dver, olds, due.strftime("%H:%M")))
    # Criterion 8: the source, after the backup, removes a role assignment.
    src = os.path.join(WORK, "source-after.db")
    s, t = sqlite3.connect(os.path.join(SOURCE, "serendipd.db")), sqlite3.connect(src)
    s.backup(t), s.close(), t.close()
    c = sqlite3.connect(src)
    c.execute("delete from resources where id = ?", (ASSIGNMENT,))
    c.commit()
    c.close()
    check("criterion 8 setup: the source (a copy of it after the backup) no longer has assignment " + ASSIGNMENT,
          not q("select 1 from resources where id = ?", ASSIGNMENT, db=src))
    check("criterion 8 setup: the restored store has it", bool(q("select 1 from resources where id = ?", ASSIGNMENT)))


# --- start, and the checks while paused ---------------------------------------------------
def serve():
    path = os.path.join(STATE, "dev-up.log")
    with open(path, "w") as f:
        code = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"),
                                "-StateDir", STATE, "-Cluster", CLUSTER, "-NoBuild"], stdout=f, stderr=f, stdin=subprocess.DEVNULL, env=clean_env())
    if code:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read()[-3000:])


def stop():
    pid = open(os.path.join(STATE, "serendipd.pid")).read().strip()
    if "serendipd" in run("tasklist", "/FI", "PID eq " + pid).stdout:
        run("taskkill", "/F", "/PID", pid)
        until("serendipd is gone", lambda: "serendipd" not in run("tasklist", "/FI", "PID eq " + pid).stdout, 30, 0.3)


CAPS = ("application-platform", "storage", "secrets", "identity", "gateway")


def readiness():
    r = cli("readiness", "--json", ok=False)
    return json.loads(r.stdout) if r.returncode == 0 else {}


def start():
    os.makedirs(os.path.join(STATE, "bin"), exist_ok=True)
    shutil.copy(SERENDIPD, os.path.join(STATE, "bin", "serendipd.exe"))
    if not os.path.exists(os.path.join(STATE, "api-keys.env")):
        open(os.path.join(STATE, "api-keys.env"), "w").write("t013=%s\n" % secrets.token_hex(24))
    with open(os.path.join(STATE, "dev-up.env"), "w", newline="\n") as f:
        f.write("Kubeconfig=kubeconfig\nDb=serendipd.db\nOpenBaoCredentials=openbao-init.json\nApiKeysFile=api-keys.env\nAddr=127.0.0.1:%d\nGatewayNodePort=%d\n" % (PORT, GATEWAY))
    t0 = time.time()
    serve()
    until("the API answers", lambda: http("GET", "/v1/platform/restore")[0] == 200, 120, 1)
    log = open(os.path.join(STATE, "serendipd.log"), errors="replace").read()
    check("serendipd says it started paused", "PAUSED: restored from platform backup " + BACKUP in log)
    until("the platform is ready", lambda: all(readiness().get(x, {}).get("ready") for x in CAPS), 1800, 5)
    say("the platform services are ready %d s after the start, while paused" % (time.time() - t0))


def paused():
    log = open(os.path.join(STATE, "serendipd.log"), errors="replace").read()
    check("the reconcile engine hasn't started", "reconcile engine starting" not in log)
    st, v = http("GET", "/v1/platform/restore")
    check("the review answers, paused", st == 200 and v["paused"], st)
    f = facts()
    check("the review lists the unfinished delete, cancellable", any(a["id"] == f["approval"] and a["cancellable"] for a in v["approvals"]), [(a["id"], a["phase"]) for a in v["approvals"]])
    check("criterion 8: the review says what the backup can't know, with its time", "2026-12-21 04:19 UTC" in v["cannotKnow"] and "Access removed" in v["cannotKnow"], v["cannotKnow"])
    st, ra = http("GET", "/v1/authorization/roleAssignments/" + ASSIGNMENT)
    check("criterion 8: the assignment removed after the backup is there again", st == 200 and ra["metadata"]["id"] == ASSIGNMENT, st)
    # Writes are refused, through the API and the CLI.
    for method, path, body in (("POST", "/v1/organizations", {"metadata": {"name": "t013"}}), ("POST", "/v1/platformbackup/backups", None),
                               ("DELETE", "/v1/deployments/" + DEPLOYMENT, None)):
        st, b = http(method, path, body)
        check("%s %s is refused as paused" % (method, path), st == 409 and isinstance(b, dict) and b.get("type") == "urn:serendip:problem:paused", st)
    r = cli("platform-backup", "run", ok=False)
    check("the CLI's platform-backup run is refused as paused", r.returncode != 0 and "paused" in (r.stdout + r.stderr), (r.stdout + r.stderr).strip()[-200:])
    r = cli("platform-restore", "review", "--json", ok=False)
    check("the CLI reads the review", r.returncode == 0 and json.loads(r.stdout)["paused"], r.returncode)
    # A restart keeps it paused.
    stop()
    serve()
    until("the API answers again", lambda: http("GET", "/v1/platform/restore")[0] == 200, 120, 1)
    st, v = http("GET", "/v1/platform/restore")
    log = open(os.path.join(STATE, "serendipd.log"), errors="replace").read()
    check("after a restart it's still paused", st == 200 and v["paused"] and "PAUSED" in log and "reconcile engine starting" not in log)
    until("the platform is ready again", lambda: all(readiness().get(x, {}).get("ready") for x in CAPS), 900, 5)


def watch():
    minutes = int(os.environ.get("T013_WATCH_MINUTES", "30"))
    if os.environ.get("T013_WATCH_PAST_DUE"):
        minutes = max(1, int((facts()["due"] + 180 - time.time()) // 60) + 1)
        check("the schedule's time hasn't come yet when the watch starts", time.time() < facts()["due"], time.strftime("%H:%M:%S"))
    first = snapshot()
    save_snapshot("start", first)
    say("watching %d minutes: %d resources, %d audit rows, %d cluster objects, %d vault objects" % (
        minutes, len(first["resources"]), len(first["audit"]), len(first["cluster"]), len(first["vault"])))
    end, last = time.time() + minutes * 60, first
    while time.time() < end:
        time.sleep(min(300, max(1, end - time.time())))
        http("POST", "/v1/organizations", {"metadata": {"name": "t013-during"}})  # one refused write each round
        now = snapshot()
        d = compare(first, now)
        say("after %d min:" % round((time.time() - (end - minutes * 60)) / 60), json.dumps(d)[:1500])
        last = now
    save_snapshot("end", last)
    d = compare(first, last)
    check("over %d minutes paused nothing in the store changed but refused writes' audit rows" % minutes,
          not any(k in d for k in ("resources", "audit", "restore")), json.dumps(d)[:800])
    check("nothing in the vault changed", "vault" not in d, d.get("vault"))
    check("no app workload or application platform object changed", "cluster" not in d and "namespaces" not in d,
          json.dumps({k: d.get(k) for k in ("cluster", "namespaces")})[:800])
    log = open(os.path.join(STATE, "serendipd.log"), errors="replace").read()
    check("still nothing started: no engine, no backup", "reconcile engine starting" not in log and "platform backup" not in log.split("PAUSED")[-1].lower().replace("restored from platform backup", ""))


def resume():
    f = facts()
    before = snapshot()
    st, v = http("GET", "/v1/platform/restore")
    t0 = time.time()
    since = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S")
    r = cli("platform-restore", "resume", "--version", str(v["version"]), "--json", ok=False)
    check("the resume, by the CLI, answers", r.returncode == 0 and not json.loads(r.stdout)["paused"], (r.stdout + r.stderr)[-300:])
    st, v = http("GET", "/v1/platform/restore")
    check("the review says resumed, by whom", st == 200 and not v["paused"] and v["restore"].get("resumedBy") == "t013", v["restore"].get("resumedBy"))
    rows = q("select count(*) from audit_log where kind = 'PlatformRecoveryPoint' and actor = 't013' and json_extract(after, '$.platformRestore.resumedBy') = 't013'")
    check("the resume is audited", rows[0][0] == 1, rows)
    until("the engine starts", lambda: "reconcile engine starting" in open(os.path.join(STATE, "serendipd.log"), errors="replace").read(), 60, 1)
    st, b = http("POST", "/v1/organizations", {"metadata": {"name": "t013-after"}})
    check("writes are let through again", st == 201, st)

    def approval_ran():
        a = q("select json_extract(status, '$.phase'), json_extract(status, '$.conditions') from resources where id = ?", f["approval"])
        return a and a[0][0] != "Approved" and a[0]
    ph = until("the held delete runs", approval_ran, 600, 3)
    check("the delete held while paused ran after the resume", ph[0] in ("Executed", "Failed"), "%s %s, %d s after the resume" % (ph[0], ph[1][-300:], time.time() - t0))

    def schedule_ran():
        return q("select id, json_extract(status, '$.phase') from resources where kind = 'PlatformRecoveryPoint' and created_at > ?", since)
    new = until("the due schedule runs", schedule_ran, 900, 5)
    say("   new platform backups:", new)
    until("it ends", lambda: all(p[1] in ("Succeeded", "Failed") for p in schedule_ran()), 900, 5)
    new = schedule_ran()
    check("the schedule due while paused ran after the resume", bool(new), new)
    ret = q("select id, json_extract(status, '$.phase') from resources where kind = 'Approval' and json_extract(spec, '$.action.target.id') = ?", f["old_point"])
    until("retention asks to remove the older backup", lambda: q("select 1 from resources where kind = 'Approval' and json_extract(spec, '$.action.target.id') = ?", f["old_point"]), 600, 5)
    ret = q("select id, json_extract(status, '$.phase') from resources where kind = 'Approval' and json_extract(spec, '$.action.target.id') = ?", f["old_point"])
    check("retention, held while paused, ran after the resume", bool(ret), ret)
    after = snapshot()
    d = compare(before, after)
    check("the vault changed only after the resume", "vault" in d, d.get("vault"))
    save_snapshot("resumed", after)


def cleanup():
    try:
        stop()
    except (OSError, SystemExit) as e:
        say("stop:", e)
    run("kind", "delete", "cluster", "--name", CLUSTER, "--kubeconfig", KC, ok=False)
    say("deleted", CLUSTER)


STAGES = {"cluster": cluster, "unmark": unmark, "restore": restore, "seed": seed, "start": start, "paused": paused, "watch": watch, "resume": resume, "cleanup": cleanup}

if __name__ == "__main__":
    os.makedirs(WORK, exist_ok=True)
    for stage in sys.argv[2:]:
        say("=== stage", stage)
        STAGES[stage]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
