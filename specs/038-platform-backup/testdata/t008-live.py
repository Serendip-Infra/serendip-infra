"""Spec 038 T008 live on kind: criterion 12, and "never backed up" on a new install.

    python t008-live.py WORKDIR ENDPOINT

As t007-live.py, whose helpers it uses: serendipd runs on a copy of
serendip-t018's store, and no other serendipd may run. There's no API for
the policy before T009, so it's written to the store, with a recovery kit
that's up to date. Each round moves the schedule's daily time to the next
minute, which is a day passing for the schedule. Overdue is in the unit
tests only: a good backup minutes ago is never overdue.
"""
import json, os, re, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
src = open(os.path.join(HERE, "t007-live.py"), encoding="utf-8").read()
sys.argv = [sys.argv[0], sys.argv[1], sys.argv[2]]
exec(compile(src[:src.index("# --- the run ---")].replace('"t007-"', '"t008-"').replace("t007-live.log", "t008-live.log"), "t007-live.py", "exec"))


def availability():
    st, a, _ = http("GET", API + "/v1/availability", token=KEY)
    if st != 200:
        raise SystemExit("availability: %s %s" % (st, a))
    return a.get("platformBackup") or {}


def policy():
    return db("select id, spec, status from resources where kind='PlatformBackupPolicy'")[0]


def at_next_minute():
    """Moves the daily time to the next whole minute, at least 20 s ahead."""
    t = time.gmtime(time.time() + 80)
    hhmm = "%02d:%02d" % (t.tm_hour, t.tm_min)
    db("update resources set spec=json_set(spec, '$.schedule.at', ?) where kind='PlatformBackupPolicy'", hhmm, write=True)
    return hhmm


def scheduled():
    return [r[0] for r in db("select id from resources where kind='PlatformRecoveryPoint' and json_extract(spec, '$.scheduled') order by id")]


def round_(n):
    before = set(scheduled())
    hhmm = at_next_minute()
    new = until("the backup due at %s" % hhmm, lambda: set(scheduled()) - before, 180, 1)
    id = sorted(new)[0]
    p, c = ended(id)
    say("round %d: %s at %s, %s %s" % (n, id, hhmm, p["phase"], c.get("reason")))
    return id, p, c


def alerts():
    st, a, _ = http("GET", API + "/v1/alerts?ruleId=" + rule, token=KEY)
    items = a if isinstance(a, list) else a.get("items", [])
    return [x for x in items if x["spec"]["ruleId"] == rule]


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
vault, password, proxy, rule = "", "", None, ""
serve()
until("the platform is ready", ready, 300, 1)
try:
    roles = {r["metadata"]["name"]: r["metadata"]["id"] for r in json.loads(cli("access", "roles", "list", "--json"))}
    http("POST", API + "/v1/authorization/roleAssignments", {"metadata": {"name": TAG}, "spec": {"principal": {"type": "apiKey", "id": "verifier"}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}}, token=KEY)
    b = availability()
    check("a new install says never backed up", b.get("status") == "Unknown" and b.get("message", "").startswith("never backed up"), b.get("message"))

    def secret(name, v):
        o = http("POST", API + "/v1/secrets", {"metadata": {"name": TAG + "-" + name}, "spec": {"path": TAG + "/" + name}}, token=KEY)
        st, body, _ = http("POST", API + "/v1/secrets/%s/value" % o[1]["metadata"]["id"], {"data": {"value": v}}, token=KEY)
        if st // 100 != 2:
            raise SystemExit("write a Secret's value: %s %s" % (st, body))
        return o[1]["metadata"]["id"]
    doc = os.path.join(STATE, "doc.json")
    json.dump({"metadata": {"name": TAG}, "spec": {"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": secret("access", ACCESS), "secretKeySecretId": secret("secret", SECRET)}}, open(doc, "w"))
    vault = json.loads(cli("backup", "vault", "create", "--file", doc, "--json"))["metadata"]["id"]
    password = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("backup", "vault", "create-key", vault), re.M).group(1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", password[-9:])
    install = db("select instance_id from instance")[0][0]

    # The kit a person would have saved now.
    vs = json.loads(db("select spec from resources where id=?", vault)[0][0])
    def written(id):
        return json.loads(db("select status from resources where id=?", id)[0][0])["lastSyncedAt"]
    kit = {"install": install, "vault": vault, "endpoint": vs["endpoint"], "bucket": vs["bucket"], "prefix": vs.get("prefix", ""), "region": vs.get("region", ""),
           "accessKey": {"secret": vs["accessKeySecretId"], "writtenAt": written(vs["accessKeySecretId"])},
           "secretKey": {"secret": vs["secretKeySecretId"], "writtenAt": written(vs["secretKeySecretId"])},
           "encryptionKey": {"secret": vs["encryptionKeySecretId"], "writtenAt": written(vs["encryptionKeySecretId"])}}
    now = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())
    put("PlatformBackupPolicy", "platform", {"vault": vault, "schedule": {"frequency": "daily", "at": "00:00", "timeZone": "UTC"}, "keep": 3},
        {"since": now, "savedBy": {"actor": "t008"}, "stopDecision": "live check", "kit": {"confirmedAt": now, "confirmedBy": "t008", "from": kit}})
    st, o, _ = http("POST", API + "/v1/alertrules", {"metadata": {"name": TAG}, "spec": {"severity": "critical", "summary": "Serendip's own backup needs a look",
                    "condition": {"type": "platformBackupHealth", "platformBackupHealth": {}}}}, token=KEY)
    if st != 201:
        raise SystemExit("the alert rule: %s %s" % (st, o))
    rule = o["metadata"]["id"]

    # Criterion 12: keep 3.
    ids = [round_(n)[0] for n in range(1, 5)]
    until("the oldest is deleted", lambda: not db("select 1 from resources where id=?", ids[0]), 180, 1)
    until("its delete is settled", lambda: all(json.loads(s).get("settled") for (s,) in db("select status from resources where kind='Approval' and json_extract(spec, '$.action.target.id')=?", ids[0])), 180, 1)
    snaps = snapshots()
    check("keep 3 deletes the oldest from the vault", ids[0] not in snaps and all(set(snaps.get(i, {})) == {"secrets", "identity", "host"} for i in ids[1:]), sorted(snaps))
    a = db("select status from resources where kind='Approval' and json_extract(spec, '$.action.target.id')=? and json_extract(spec, '$.action.verb')='delete'", ids[0])
    audit = db("select actor, policy_decision from audit_log where kind='PlatformRecoveryPoint' and resource_id=? and after is null", ids[0])
    check("under an Approval by policy, audited", len(a) == 1 and json.loads(a[0][0])["decision"]["byPolicy"] and len(audit) == 1, audit)
    b = availability()
    check("availability says it's good", b.get("status") == "True" and "taken at" in b.get("message", ""), b)

    # A failed one shows, and fires an alert.
    os.rename(CREDS, CREDS + ".away")
    try:
        id, p, c = round_(5)
    finally:
        os.rename(CREDS + ".away", CREDS)
    b = availability()
    check("a failed backup shows", b.get("status") == "False" and b.get("reason") == "LastBackupFailed", b.get("message"))
    firing = until("the alert fires", lambda: [x for x in alerts() if x["status"]["state"] == "firing"], 180, 2)
    check("and fires an alert", len(firing) == 1, firing[0]["status"].get("deliveries"))
    id, p, c = round_(6)
    until("the alert resolves", lambda: not [x for x in alerts() if x["status"]["state"] == "firing"], 180, 2)
    check("a good one resolves it", availability().get("status") == "True", availability().get("message"))
    check("nothing is left on the cluster or the disk", not lefts(), lefts())
finally:
    try:
        if rule:
            http("DELETE", API + "/v1/alertrules/" + rule, token=KEY)
        clean_up()
    finally:
        kill()
        os.remove(CREDS)
say("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(1 if failed else 0)
