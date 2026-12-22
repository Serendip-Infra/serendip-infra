"""Spec 038 T016 live on kind: the console's platform backup pages in a browser.

    python t016-live.py WORKDIR ENDPOINT

As t010-live.py, whose harness it uses (through t007-live.py): serendipd runs
on a copy of serendip-t018's store, and no other serendipd may run. WORKDIR/bin
has both programs built from this branch, the console embedded, and
WORKDIR/garage/garage.env the throwaway S3 store's keys. The vault is made
through the CLI; everything on the platform backup page is then done in the
browser (t016-walk.mjs backup): the policy, the kit, a backup, its delete.

Then serendipd is stopped, the copy is marked restored (a platform_restore
row, as the restore command leaves it, without the rest of its preparation),
and started again: it starts paused. The browser sees the banner, reads the
review and resumes (t016-walk.mjs paused). Screenshots and page texts go to
WORKDIR/evidence.
"""
import json, os, re, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
src = open(os.path.join(HERE, "t007-live.py"), encoding="utf-8").read()
sys.argv = [sys.argv[0], sys.argv[1], sys.argv[2]]
exec(compile(src[:src.index("# --- the run ---")].replace('"t007-"', '"t016-"').replace("t007-live.log", "t016-live.log"), "t007-live.py", "exec"))
EV = os.path.join(WORK, "evidence")
os.makedirs(EV, exist_ok=True)


def walk(stage, *args):
    r = subprocess.run(["node", os.path.join(HERE, "t016-walk.mjs"), stage, EV, *args], capture_output=True, text=True, encoding="utf-8")
    for l in r.stdout.strip().splitlines():
        say("  walk " + l)
    if r.stderr.strip():
        say("  walk stderr: " + r.stderr.strip()[-1500:])
    check("the %s walk passes" % stage, r.returncode == 0)


# --- the run ------------------------------------------------------------------
try:
    http("GET", API + "/healthz")
    raise SystemExit("a serendipd already answers at " + API)
except OSError:
    pass
import shutil, sqlite3
os.makedirs(os.path.join(STATE, "bin"))
shutil.copy(os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(STATE, "bin"))
s, t = sqlite3.connect(os.path.join(DEV, "t023.db")), sqlite3.connect(DB)
s.backup(t), s.close(), t.close()
shutil.copy(os.path.join(DEV, "openbao-init.json"), CREDS)
with open(os.path.join(STATE, "dev-up.env"), "w", newline="\n") as f:
    f.write("Kubeconfig=%s\nDb=serendipd.db\nOpenBaoCredentials=openbao-init.json\nApiKeysFile=%s\nAddr=127.0.0.1:8088\n" % (KC, os.path.join(DEV, "t023-keys.env")))
say("state", STATE)
serve()
until("the platform is ready", ready, 300, 1)
try:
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
    until("the vault is checked", lambda: any(c["type"] == "Ready" and c["status"] == "True" for c in json.loads(cli("backup", "vault", "get", vault, "--json")).get("status", {}).get("conditions", [])), 180, 3)
    install = db("select instance_id from instance")[0][0]
    say("vault", vault, "install", install)

    walk("backup", vault)
    point = open(os.path.join(EV, "backup-id.txt")).read().strip() if os.path.exists(os.path.join(EV, "backup-id.txt")) else "none"
    texts = os.path.join(EV, "text")
    # The kit's own page is hidden before it's recorded (t016-walk.mjs).
    every = "".join(open(os.path.join(texts, f), encoding="utf-8").read() for f in os.listdir(texts))
    check("no page text holds the vault's encryption key", password not in every and password[-9:] not in every)
    check("no page text holds the store's secret key", SECRET not in every)

    # Paused: the copy marked restored, as the restore command leaves it.
    kill()
    time.sleep(3)
    now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    restore = {"recoveryPoint": point, "backupAt": now, "fromInstall": install, "restoredAt": now, "version": 1}
    db("insert into platform_restore (id, restore, version) values (1, ?, 1)", json.dumps(restore), write=True)
    serve()
    until("the platform is ready", ready, 300, 1)
    st, body, _ = http("POST", API + "/v1/secrets", {"metadata": {"name": TAG + "-paused"}, "spec": {"path": TAG + "/paused"}}, token=KEY)
    check("a write while paused is refused 409 Paused", st == 409 and "paused" in json.dumps(body), "%s %s" % (st, json.dumps(body)[:200]))
    walk("paused")
    row = json.loads(db("select restore from platform_restore")[0][0])
    check("the store records the resume", bool(row.get("resumedAt")), row.get("resumedBy", ""))
finally:
    kill()
say("FAILED: " + "; ".join(failed) if failed else "all pass")
