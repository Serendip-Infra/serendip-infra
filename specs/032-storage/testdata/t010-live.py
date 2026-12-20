"""Spec 032 T010 live on kind: criteria 13 and 14, with real schedules.

    python t010-live.py CLI WORKDIR ENDPOINT STORE

CLI is signed in as an Owner who may read Secret values, and serendipd runs
this tree's build. ENDPOINT is an S3 store outside the cluster: the Docker
container STORE, its credentials in WORKDIR/garage.env. The script stops and
starts STORE. The app (t010-writer:1, from t010-writer.Dockerfile) is loaded
into kind first.

It takes about 70 minutes. A backup is overdue after an hour, and that hour
is waited for: the second app's volume is kept busy from the start, by a pod
with the label of a running backup.
"""
import json, os, re, secrets, subprocess, sys, time
from datetime import datetime, timedelta, timezone

CLI, WORK, ENDPOINT, STORE = sys.argv[1:5]
env = dict(l.strip().split("=", 1) for l in open(os.path.join(WORK, "garage.env")))
ACCESS, SECRET, BUCKET = (env["GARAGE_DEFAULT_" + k] for k in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
TAG = "t010-" + secrets.token_hex(3)
failed, made = [], []


def run(*args, ok=True, env=None, stdin=None):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", errors="replace", env=env, input=stdin)
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:6]), r.stdout, r.stderr))
    return r


def cli(*args, ok=True):
    return run(CLI, *args, ok=ok)


def kube(*args, ok=True, stdin=None):
    return run("kubectl", "--context", "kind-serendip-t018", *args, ok=ok, stdin=stdin).stdout


def items(*args):
    return json.loads(kube("get", *args, "-o", "json"))["items"]


def say(text):
    line = time.strftime("%H:%M:%S ") + str(text)
    print(line, flush=True)
    with open(os.path.join(WORK, "live.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def check(what, good, detail=""):
    say(("PASS " if good else "FAIL ") + what + ("  %s" % (detail,) if detail != "" else ""))
    if not good:
        failed.append(what)


def until(what, f, limit=240, every=1):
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
    return write("create", kind if isinstance(kind, list) else [kind], {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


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


def snapshots(vol):
    """The backups in the vault, by RecoveryPoint, read with the key."""
    e = dict(os.environ, AWS_ACCESS_KEY_ID=ACCESS, AWS_SECRET_ACCESS_KEY=SECRET, AWS_DEFAULT_REGION="garage", RESTIC_PASSWORD=key,
             RESTIC_REPOSITORY="s3:%s/%s/%s/volumes/%s" % (ENDPOINT, BUCKET, TAG, vol))
    names = [a for k in ("AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_DEFAULT_REGION", "RESTIC_PASSWORD", "RESTIC_REPOSITORY") for a in ("-e", k)]
    r = run("docker", "run", "--rm", *names, "restic/restic:0.20.0", "--no-lock", "snapshots", "--json", env=e)
    return [t[3:] for s in json.loads(r.stdout) for t in s["tags"] if t.startswith("rp-")]


def points(vol):
    """The volume's backups, oldest first."""
    return sorted(json.loads(cli("backup", "list", "--volume", vol, "--json").stdout), key=lambda p: p["metadata"]["id"])


def volume(comp):
    for v in json.loads(cli("volumes", "list", "--json").stdout):
        if v["spec"].get("component") == comp and v["status"].get("claim") and cond(v, "Bound").get("status") == "True":
            return v


def soon():
    """A time of day at least 40 s from now, and that moment."""
    t = (datetime.now(timezone.utc) + timedelta(seconds=100)).replace(second=0, microsecond=0)
    return t.strftime("%H:%M"), t


def schedule(policy, **change):
    at, t = soon()
    p = get("backup", "policy", policy)
    p["spec"]["schedule"]["at"] = at
    p["spec"].update(change)
    write("update", ["backup", "policy"], p, policy)
    return t


def backed_up(vol, status, reason=None, limit=300):
    return until("BackedUp %s %s" % (status, reason or ""), lambda: (lambda c: c if c.get("status") == status and (reason is None or c["reason"] == reason) else None)(cond(get("volumes", vol), "BackedUp")), limit)


def alert(rule, state, limit=240):
    def look():
        for a in json.loads(cli("alerts", "list", "--json").stdout):
            if a["spec"]["ruleId"] == rule and a["status"]["state"] == state:
                return a
    return until("the alert is " + state, look, limit, 2)


def next_run(policy, vol, t, n):
    """Waits for the nth backup, made by the schedule for t, and for it to settle."""
    ps = until("backup %d" % n, lambda: (lambda l: l if len(l) >= n else None)(points(vol)), 200)
    p = ps[-1]
    begun = datetime.strptime(p["metadata"]["createdAt"][:19], "%Y-%m-%dT%H:%M:%S").replace(tzinfo=timezone.utc)
    late = (begun - t).total_seconds()
    check("a scheduled backup begins within a resync of its time", 0 <= late <= 45 and p["spec"].get("policy") == policy, "%d s after %s UTC" % (late, t.strftime("%H:%M")))
    return until("it settled", lambda: (lambda x: x if x and x["status"].get("settled") else None)(get("backup", p["metadata"]["id"])), 300)


open(os.path.join(WORK, "live.log"), "w").close()
proj = vault = None
try:
    access, secretkey = secret("access", ACCESS), secret("secret", SECRET)
    vault = create(["backup", "vault"], TAG, spec={"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": access, "secretKeySecretId": secretkey})
    out = cli("backup", "vault", "create-key", vault).stdout
    key = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", out, re.M).group(1)
    made.append(get("backup", "vault", vault)["spec"]["encryptionKeySecretId"])
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", key[-9:])
    until("the vault is Ready", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 90)

    proj = create("projects", TAG)
    e = create("environments", "dev", ("Project", proj))
    app = create("applications", "shop", ("Project", proj))
    comps, rules, vols, policies = {}, {}, {}, {}
    for name in ("files", "late"):
        comps[name] = create("components", name, ("Application", app), {"image": "t010-writer:1", "ports": [{"name": "http", "port": 80}],
                             "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 28}]})
        create("deployments", name, ("Environment", e), {"component": comps[name], "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
        rules[name] = create("alertrules", TAG + "-" + name, ("Component", comps[name]), {"environmentId": e, "severity": "warning", "summary": "a backup needs a look", "intervalMinutes": 1,
                             "condition": {"type": "backupHealth", "backupHealth": {}}})
    for name in comps:
        vols[name] = until("the volume of %s is bound" % name, lambda: volume(comps[name]), 300)
    ns = next(c["metadata"]["namespace"] for c in items("pvc", "-A") if c["metadata"]["name"] == vols["late"]["status"]["claim"])

    # 1. From here on, the second volume looks busy.
    kube("apply", "-f", "-", stdin=json.dumps({"apiVersion": "v1", "kind": "Pod", "metadata": {"name": "t010-busy", "namespace": ns, "labels": {"serendip.dev/backup-volume": vols["late"]["metadata"]["id"]}},
         "spec": {"containers": [{"name": "c", "image": "t010-writer:1", "command": ["sleep", "7200"]}], "terminationGracePeriodSeconds": 0}}))

    def policy(name, t_at, **spec):
        return create(["backup", "policy"], TAG + "-" + name, ("Volume", vols[name]["metadata"]["id"]),
                      dict({"vault": vault, "schedule": {"frequency": "daily", "at": t_at, "timeZone": "UTC"}, "keep": 3, "consistency": "live"}, **spec))

    until("the busy pod runs", lambda: kube("get", "pod", "-n", ns, "t010-busy", "-o", "jsonpath={.status.phase}") == "Running", 60)
    late_at, late_due = soon()
    policies["late"] = policy("late", late_at)

    # 2. Criterion 13: keep 3, and a fourth. One is made by hand first.
    vol = vols["files"]["metadata"]["id"]
    hand = json.loads(cli("backup", "run", vol, "--vault", vault, "--consistency", "live", "--json").stdout)["metadata"]["id"]
    until("the one by hand settled", lambda: get("backup", hand)["status"].get("settled"), 300)
    at, t = soon()
    policies["files"] = policy("files", at)
    for n in range(2, 5):
        p = next_run(policies["files"], vol, t, n)
        check("scheduled backup %d is good" % (n - 1), p["status"]["phase"] == "Succeeded", cond(p).get("reason"))
        t = schedule(policies["files"])
    before = points(vol)
    check("three scheduled, one by hand, all in the vault", sorted(snapshots(vol)) == sorted(p["metadata"]["id"] for p in before) and len(before) == 4)
    oldest = before[1]["metadata"]["id"]
    until("the fourth is made", lambda: len(points(vol)) == 5 or get("backup", oldest) is None, 200)
    until("the oldest scheduled one is gone", lambda: get("backup", oldest) is None, 200)
    after = [p["metadata"]["id"] for p in points(vol)]
    check("keep 3 removed the oldest scheduled one, and only that", after[:3] == [p["metadata"]["id"] for p in before if p["metadata"]["id"] != oldest] and len(after) == 4)

    def settled():
        for a in json.loads(cli("approvals", "list", "--json").stdout):
            if a["spec"]["action"]["target"]["id"] == oldest and a["status"].get("settled"):
                return a
    a = until("its delete is cleaned up", settled, 300, 2)
    check("the delete has an Approval, decided by the policy", a["status"]["decision"]["byPolicy"] and policies["files"] in a["status"]["decision"]["evidence"], a["spec"]["reason"])
    check("it's gone from the vault too, and the others aren't", sorted(snapshots(vol)) == sorted(after))
    check("nothing of the delete is left on the cluster", not [j for j in items("jobs,secrets,pods", "-n", "serendip-backups") if oldest in j["metadata"]["name"] and j["kind"] != "Pod"])

    # 3. Criterion 14: the store can't be reached.
    backed_up(vol, "True")
    run("docker", "stop", STORE)
    t = schedule(policies["files"])
    p = next_run(policies["files"], vol, t, 5)
    check("a backup to a store that's down fails", p["status"]["phase"] == "Failed", cond(p).get("reason"))
    c = backed_up(vol, "False", "LastBackupFailed")
    check("the Volume says so", True, c["message"])
    a = alert(rules["files"], "firing")
    check("the alert fires", a["spec"]["componentId"] == comps["files"])
    run("docker", "start", STORE)
    until("the vault is Ready again", lambda: cond(get("backup", "vault", vault)).get("status") == "True", 600, 5)
    t = schedule(policies["files"])
    p = next_run(policies["files"], vol, t, 6)
    check("the next one is good", p["status"]["phase"] == "Succeeded", cond(p).get("reason"))
    backed_up(vol, "True")
    alert(rules["files"], "resolved")
    check("and the Volume and the alert recover", True)

    # 4. Quiet when nothing happens.
    versions = lambda: [get(*k)["metadata"]["resourceVersion"] for k in (("backup", "policy", policies["files"]), ("volumes", vol), ("backup", "policy", policies["late"]), ("volumes", vols["late"]["metadata"]["id"]))]
    was = versions()
    time.sleep(70)
    check("no writes while nothing changes", versions() == was, (was, versions()))

    # 5. Deleting one by hand, then the Volume's policy and Deployment.
    last = points(vol)[-1]["metadata"]["id"]
    cli("backup", "delete", last)
    until("it's gone from the vault", lambda: last not in snapshots(vol), 300, 5)
    check("a backup deleted by hand is deleted from the vault", True)
    cli("components", "delete", comps["files"], "--cascade")
    until("the Volume is gone", lambda: get("volumes", vol) is None, 120)
    left = points(vol)
    time.sleep(65)
    check("backups of a deleted Volume stay", left and [p["metadata"]["id"] for p in points(vol)] == [p["metadata"]["id"] for p in left] and get("backup", "policy", policies["files"]) is None, "%d left" % len(left))
    check("in the vault too", sorted(snapshots(vol)) == sorted(p["metadata"]["id"] for p in left if p["status"]["phase"] == "Succeeded"))

    # 6. Criterion 14: overdue, an hour after its time.
    vol = vols["late"]["metadata"]["id"]
    early = cond(get("volumes", vol), "BackedUp")
    if datetime.now(timezone.utc) < late_due + timedelta(minutes=59):
        check("under an hour late isn't overdue", early.get("status") == "Unknown", early.get("reason"))
    c = backed_up(vol, "False", "BackupOverdue", 4200)
    over = (datetime.now(timezone.utc) - late_due).total_seconds()
    check("an hour after its time, the backup is overdue", 3600 <= over <= 3660, "%d s late: %s" % (over, c["message"]))
    alert(rules["late"], "firing")
    check("the alert fires for that too", True)
    kube("delete", "pod", "-n", ns, "t010-busy")
    backed_up(vol, "True", limit=300)
    alert(rules["late"], "resolved")
    check("once it's made, the Volume and the alert recover", True)
finally:
    run("docker", "start", STORE, ok=False)
    if proj:
        cli("projects", "delete", proj, "--cascade", ok=False)
    time.sleep(5)
    if vault:
        say("vault deleted: exit %d" % cli("backup", "vault", "delete", vault, ok=False).returncode)
    for i in made:
        cli("secrets", "delete", i, ok=False)

say("FAILED: %s" % failed if failed else "ALL PASSED")
sys.exit(bool(failed))
