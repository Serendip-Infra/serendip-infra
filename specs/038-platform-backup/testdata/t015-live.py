"""Spec 038 T015 live on kind: the old install steps back (criterion 11).

    python t015-live.py WORKDIR ENDPOINT [MINUTES]   the run (default 60)
    python t015-live.py WORKDIR ENDPOINT hour [MINUTES]   the takeover and
                                                     the hour only, on the last source run
    python t015-live.py WORKDIR ENDPOINT clean       removes what it made

As t014-source.py, whose helpers it uses: serendipd runs on a copy of
serendip-t018's store, and no other serendipd may run. WORKDIR/bin has both
programs built from the tree under test, WORKDIR/garage/garage.env the S3
store's keys.

The source half makes, through the API: a vault, a Project with one app and
its volume, two backups of the volume, the platform backup's policy, its
recovery kit and one platform backup. This install holds the vault's mark.

Then the takeover, as test setup: the vault's mark is written with a new
install's ID, exactly what `serendipd restore` does at its last step on
another machine (plan decision 8, step 8). From then on, for MINUTES, the old
install has everything that would write to the vault due or asked for:

- an app backup asked for, and the volume's policy due a few minutes in;
- one of the app's backups deleted, and the other restored into a second
  Environment;
- a platform backup asked for, the platform policy due a few minutes in, and
  the older platform backup deleted;
- the vault's own check, which runs by itself.

Criterion 11 passes when the vault's object list is the same at every look
and at the end as at the takeover, the S3 store's request log has no PUT,
POST or DELETE under the vault's prefix since then, and each of the above
says why it wrote nothing.
"""
import datetime, hashlib, hmac, json, os, re, secrets as _secrets, subprocess, sys, time, urllib.parse, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
DO_CLEAN, DO_HOUR = sys.argv[3:4] == ["clean"], sys.argv[3:4] == ["hour"]  # t007 reassigns CLEAN
MINUTES = int(sys.argv[-1]) if sys.argv[3:] and sys.argv[-1].isdigit() else 60
src = open(os.path.join(HERE, "t007-live.py"), encoding="utf-8").read()
FACTS_PATH = os.path.join(sys.argv[1], "t015-facts.json")
# clean and hour run as the source run's TAG, so they find its state.
sys.argv = [sys.argv[0], sys.argv[1], sys.argv[2]] + (["clean", json.load(open(FACTS_PATH))["tag"]] if DO_CLEAN or DO_HOUR else [])
exec(compile(src[:src.index("# --- the run ---")].replace('"t007-"', '"t015-"').replace("t007-live.log", "t015-live.log"), "t007-live.py", "exec"))
src10 = open(os.path.join(HERE, "t010-live.py"), encoding="utf-8").read()
exec(compile(src10[src10.index("def cli3("):src10.index("def mcp(")], "t010-live.py", "exec"))
src14 = open(os.path.join(HERE, "t014-source.py"), encoding="utf-8").read()
exec(compile(src14[src14.index("def doc("):src14.index("def source(")].replace("FACTS", "FACTS_PATH"), "t014-source.py", "exec"))
IMAGE = "t010-writer:1"  # spec 032's app: busybox that sleeps, on the node already


# --- the vault's objects ------------------------------------------------------
def s3(method, key="", query="", body=b""):
    """One signed request to the S3 store (path style, region garage)."""
    t = datetime.datetime.now(datetime.timezone.utc)
    amz, day = t.strftime("%Y%m%dT%H%M%SZ"), t.strftime("%Y%m%d")
    u = urllib.parse.urlparse(ENDPOINT)
    path = "/" + BUCKET + ("/" + urllib.parse.quote(key) if key else "")
    ph = hashlib.sha256(body).hexdigest()
    canon = "\n".join([method, path, query, "host:" + u.netloc, "x-amz-content-sha256:" + ph, "x-amz-date:" + amz, "", "host;x-amz-content-sha256;x-amz-date", ph])
    scope = day + "/garage/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amz, scope, hashlib.sha256(canon.encode()).hexdigest()])
    k = ("AWS4" + SECRET).encode()
    for m in (day, "garage", "s3", "aws4_request"):
        k = hmac.new(k, m.encode(), hashlib.sha256).digest()
    sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
    req = urllib.request.Request(ENDPOINT + path + ("?" + query if query else ""), data=body if method == "PUT" else None, method=method, headers={
        "x-amz-date": amz, "x-amz-content-sha256": ph,
        "Authorization": "AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s" % (ACCESS, scope, sig)})
    return urllib.request.urlopen(req, timeout=30).read()


def objects():
    """Every object under the vault's prefix: key -> (size, ETag)."""
    out, token = {}, None
    while True:
        params = {"list-type": "2", "prefix": TAG + "/"}
        if token:
            params["continuation-token"] = token
        query = "&".join("%s=%s" % (urllib.parse.quote(k, safe=""), urllib.parse.quote(v, safe="")) for k, v in sorted(params.items()))
        body = s3("GET", query=query).decode()
        for c in re.findall(r"<Contents>(.*?)</Contents>", body, re.S):
            key = re.search(r"<Key>([^<]+)</Key>", c).group(1)
            out[key] = (int(re.search(r"<Size>(\d+)</Size>", c).group(1)), (re.search(r"<ETag>([^<]*)</ETag>", c) or [None, ""])[1])
        m = re.search(r"<NextContinuationToken>([^<]+)</NextContinuationToken>", body)
        if not m:
            return out
        token = m.group(1)


def mark():
    return json.loads(s3("GET", TAG + "/platform/owner.json"))["install"]


def requests_since(since):
    """The S3 store's logged requests under the vault's prefix since then:
    method -> count, and the writes' lines."""
    r = subprocess.run(["docker", "logs", "--since", since, "t038-garage"], capture_output=True)
    lines = (r.stdout + r.stderr).decode("utf-8", "replace").splitlines()
    pat = re.compile(r"\) (GET|HEAD|PUT|POST|DELETE) /%s/%s/" % (re.escape(BUCKET), re.escape(TAG)))
    counts, writes = {}, []
    for l in lines:
        m = pat.search(l)
        if m:
            counts[m.group(1)] = counts.get(m.group(1), 0) + 1
            if m.group(1) in ("PUT", "POST", "DELETE"):
                writes.append(re.sub(r"\x1b\[[0-9;]*m", "", l)[:220])
    return counts, writes


def soon(minutes):
    return time.strftime("%H:%M", time.gmtime(time.time() + minutes * 60))


def taken_over(c):
    return c.get("reason") == "TakenOver"


# --- the source ---------------------------------------------------------------
def source():
    import shutil, sqlite3
    os.makedirs(os.path.join(STATE, "bin"))
    shutil.copy(os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(STATE, "bin"))
    s, t = sqlite3.connect(os.path.join(DEV, "t023.db")), sqlite3.connect(DB)
    s.backup(t), s.close(), t.close()
    shutil.copy(os.path.join(DEV, "openbao-init.json"), CREDS)
    with open(os.path.join(STATE, "dev-up.env"), "w", newline="\n") as f:
        f.write("Kubeconfig=%s\nDb=serendipd.db\nOpenBaoCredentials=openbao-init.json\nApiKeysFile=%s\nAddr=127.0.0.1:8088\n" % (KC, os.path.join(DEV, "t023-keys.env")))
    save_facts()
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
    save_facts(vault=vault)

    proj = create("projects", TAG)
    save_facts(project=proj)
    env_id = create("environments", "dev", ("Project", proj))
    other = create("environments", "other", ("Project", proj))
    app = create("applications", "shop", ("Project", proj))
    comp = create("components", "vol-app", ("Application", app), {"image": IMAGE, "ports": [{"name": "http", "port": 80}],
                  "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 26}]})
    dep = create("deployments", "vol-app", ("Environment", env_id), {"component": comp,
                 "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
    save_facts(environment=env_id, other=other, application=app, apps={"app": {"component": comp, "deployment": dep}})
    until("vol-app is Ready", lambda: cond(get("deployments", dep)).get("status") == "True", 600, 3)
    vol = until("vol-app's volume is bound", lambda: next((v for v in json.loads(cli("volumes", "list", "--json"))
                if v["spec"].get("component") == comp and cond(v, "Bound").get("status") == "True"), None), 300, 2)
    volume, claim = vol["metadata"]["id"], vol["status"]["claim"]
    ns = next(c["metadata"]["namespace"] for c in kget("pvc", "-A")["items"] if c["metadata"]["name"] == claim)
    pod = until("vol-app's pod", lambda: pod_of(ns, claim), 120, 2)
    sha = kube("exec", "-n", ns, pod, "--", "sh", "-c", "head -c 1048576 /dev/urandom > /data/payload && sha256sum /data/payload").split()[0]
    save_facts(apps={"app": {"component": comp, "deployment": dep, "volume": volume}}, claim=claim, namespace=ns, sha256=sha)
    backups = []
    for _ in range(2):
        st, body, _ = http("POST", API + "/v1/volumes/%s/backups" % volume, {"vault": vault, "consistency": "live"}, token=KEY)
        if st != 201:
            raise SystemExit("backup run: %s %s" % (st, body))
        point = body["metadata"]["id"]
        p = until("the app's backup settles", lambda: (lambda o: o if o and o["status"].get("settled") else None)(get("backup", point)), 900, 3)
        check("the app's backup succeeds", p["status"].get("phase") == "Succeeded", p["status"].get("phase"))
        backups.append(point)

    pdoc = os.path.join(STATE, "policy.json")
    json.dump({"metadata": {"name": "platform"}, "spec": {"vault": vault, "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 3}}, open(pdoc, "w"))
    until("the policy is saved", lambda: pb("policy", "set", "--policy", "@" + pdoc)[0] == 0, 120, 3)
    code, kit, err = pb("kit", "create")
    pb("kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", kit, re.M).group(1))
    code, out, err = pb("run", "--json")
    platform = json.loads(out)["metadata"]["id"]
    p, c = ended(platform, 600)
    if not check("the platform backup succeeds", p.get("phase") == "Succeeded", c.get("message")):
        raise SystemExit("no platform backup")
    install = db("select instance_id from instance")[0][0]
    check("this install holds the vault's mark", mark() == install, mark())
    save_facts(volume=volume, backups=backups, platform=platform, install=install, policy_doc=pdoc)


# --- the takeover and the hour ---------------------------------------------------
def hour():
    f = json.load(open(FACTS_PATH))
    vault, volume = f["vault"], f["volume"]
    new = _secrets.token_hex(16)
    s3("PUT", TAG + "/platform/owner.json", body=json.dumps({"install": new}).encode())
    say("test setup: the vault's mark written with a new install's ID, %s, as `serendipd restore` does at its last step" % new)
    save_facts(new_install=new)
    time.sleep(2)
    since = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")
    time.sleep(1)
    before = objects()
    say("the vault has %d objects under %s/ at %s" % (len(before), TAG, since))

    # Everything that would write, due or asked for.
    st, body, _ = http("POST", API + "/v1/volumes/%s/backups" % volume, {"vault": vault, "consistency": "live"}, token=KEY)
    asked = body["metadata"]["id"] if st == 201 else None
    say("an app backup asked for: %s %s" % (st, asked or body))
    st, body, _ = http("POST", API + "/v1/backuppolicies", {"metadata": {"name": TAG, "ownerRefs": [{"kind": "Volume", "id": volume}]},
                       "spec": {"vault": vault, "schedule": {"frequency": "daily", "at": soon(5), "timeZone": "UTC"}, "keep": 1, "consistency": "live"}}, token=KEY)
    check("the volume's backup policy is saved, due in 5 minutes", st // 100 == 2, "%s %s" % (st, body if st // 100 != 2 else ""))
    st, body, _ = http("POST", API + "/v1/recoverypoints/%s/restore" % f["backups"][1], {"environment": f["other"]}, token=KEY)
    restored = body["metadata"]["id"] if st // 100 == 2 else None
    say("a restore into the other Environment asked for: %s %s" % (st, restored or body))
    # A restore into a new volume waits for the app to be deployed there
    # (spec 032): its storage is made where it runs.
    comp = f["apps"]["app"]["component"]
    other_dep = create("deployments", "vol-app-other", ("Environment", f["other"]), {"component": comp,
                       "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
    save_facts(apps=dict(f["apps"], other={"component": comp, "deployment": other_dep}))
    st, body, _ = http("DELETE", API + "/v1/recoverypoints/%s" % f["backups"][0], token=KEY)
    check("an app backup is deleted", st // 100 == 2, st)
    pol = json.load(open(f["policy_doc"]))
    pol["spec"]["schedule"]["at"] = soon(8)
    json.dump(pol, open(f["policy_doc"], "w"))
    code, _, _ = pb("policy", "set", "--policy", "@" + f["policy_doc"])
    say("the platform policy due in 8 minutes: exit %d" % code)
    code, out, err = pb("run", "--json")
    prun = json.loads(out)["metadata"]["id"] if code == 0 else None
    code, _, _ = pb("delete", f["platform"])
    check("the older platform backup is deleted", code == 0, code)

    # The hour: nothing changes in the vault.
    end, looks, changed = time.time() + MINUTES * 60, 0, []
    while time.time() < end:
        time.sleep(30)
        now = objects()
        looks += 1
        if now != before:
            changed.append((time.strftime("%H:%M:%S"), sorted(set(now) ^ set(before))[:5]))
            say("CHANGED:", changed[-1])
        if looks % 10 == 0:
            counts, _ = requests_since(since)
            say("%d looks, the vault unchanged so far: %s; requests under the prefix %s" % (looks, not changed, counts))
    after = objects()
    counts, writes = requests_since(since)
    check("the vault's object list is the same at every look (%d) and at the end" % looks, not changed and after == before, changed[:3])
    check("no PUT, POST or DELETE under the vault's prefix since the takeover", not writes, writes[:5])
    say("requests under the prefix since the takeover:", counts)
    check("the mark is still the new install's", mark() == new)

    # Each says why.
    v = get("backup", "vault", vault)
    check("the vault's check says TakenOver", taken_over(cond(v)), cond(v).get("message"))
    if asked:
        p = get("backup", asked)
        check("the app backup asked for failed, TakenOver", p["status"].get("phase") == "Failed" and taken_over(cond(p)), cond(p))
    else:
        say("the app backup was refused at once (the vault's check already said TakenOver)")
    st, listed, _ = http("GET", API + "/v1/recoverypoints?volume=" + volume, token=KEY)
    listed = listed.get("items", listed) if isinstance(listed, dict) else listed
    points = [p for p in listed if p["metadata"]["id"] not in f["backups"] + [asked]]
    check("the policy's scheduled backup failed, TakenOver", any(p["status"].get("phase") == "Failed" and taken_over(cond(p)) for p in points),
          [(p["status"].get("phase"), cond(p).get("reason")) for p in points])
    if restored:
        r = get("volumes", restored) or {}
        rs = (r.get("status") or {}).get("restore") or {}
        check("the restore failed, TakenOver", rs.get("phase") == "Failed" and any(taken_over(c) for c in r["status"].get("conditions") or []), rs)
    check("the deleted app backup's record is gone", get("backup", f["backups"][0]) is None)
    if prun:
        p, c = ended(prun, 60)
        check("the platform backup asked for failed, TakenOver", p.get("phase") == "Failed" and taken_over(c), c)
    sched = [r for r in db("select id, status from resources where kind='PlatformRecoveryPoint'") if r[0] not in (prun, f["platform"])]
    say("scheduled platform backups made after the takeover:", [(json.loads(s).get("phase")) for _, s in sched], "(none once the policy knows)")
    for _, s in sched:
        c = next((c for c in json.loads(s).get("conditions") or [] if c["type"] == "Ready"), {})
        check("a scheduled platform backup failed, TakenOver", json.loads(s).get("phase") == "Failed" and taken_over(c), c)
    st, body, _ = http("GET", API + "/v1/platformbackup/policy", token=KEY)
    health = json.dumps(body)
    check("the platform policy says TakenOver", "TakenOver" in health, health[:300])
    check("the platform backup deleted is gone from the store", not db("select 1 from resources where id=?", f["platform"]))
    log = open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read()
    lines = [l for l in log.splitlines() if "writes nothing there" in l or "left in its vault" in l]
    for l in lines[:6]:
        say("    log: " + l[-200:])
    check("serendipd's log says why (the deletes left in the vault)", sum("left in its vault" in l for l in lines) >= 2, len(lines))
    claim_ok = kube("exec", "-n", f["namespace"], pod_of(f["namespace"], f["claim"]), "--", "sha256sum", "/data/payload").split()[0] == f["sha256"]
    check("the app runs with its data", claim_ok)


try:
    if DO_CLEAN:
        # t014's clean-up finds a run's storage by each app's volume; the
        # second Environment's app has none of its own.
        exec(compile(src14[src14.index("def clean("):src14.index("try:\n    clean()")].replace("FACTS", "FACTS_PATH")
                     .replace('a.get("volume", "-") in p', 'a.get("volume") and a["volume"] in p'), "t014-source.py", "exec"))
        clean()
    elif DO_HOUR:
        start_source()
        hour()
    else:
        source()
        hour()
finally:
    kill()
say("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(1 if failed else 0)
