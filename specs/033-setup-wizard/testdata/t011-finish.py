"""Spec 033 T011, criteria 16 and 17: a new install set up through the API,
then the record: a Reader at "/" sees what setup chose on GET /v1/setup, a
Reader can't finish, the Owner does, once, and the audit log starts with the
setup calls.

    python t011-finish.py WORKDIR STAGE...

Stages, in order: install confirm installed reader restart record finish audit clean
WORKDIR has bin/serendipd.exe. The cluster is serendip-t033, made new; no
other cluster is touched. The password and the API key stay in WORKDIR.
It reuses t010-confirm.py's helpers (everything before its stages).
"""
import json, os, secrets, sqlite3, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
# t010's helpers and its install stage; with no stages given it runs none.
_argv, sys.argv = sys.argv, sys.argv[:2]
exec(open(os.path.join(HERE, "t010-confirm.py"), encoding="utf-8").read())
sys.argv = _argv
READER = "t011-reader"


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(os.path.join(WORK, "finish.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def owner_token():
    tok, why = sign_in("http://identity.localhost:%d" % GATEWAY, USER, facts()["password"])
    if not tok:
        raise SystemExit("ops can't sign in: " + why)
    return tok


def confirm():
    c = open(CODE_FILE).read().strip()
    pw = secrets.token_urlsafe(18)
    facts(code=c, password=pw)
    draft = {"providers": {}, "packages": [], "admin": {"username": USER, "password": pw}}
    st, r, _ = http("POST", API + "/v1/setup/review", draft, code=c)
    say("review:", st, r.get("ok") if isinstance(r, dict) else r)
    st, r, _ = http("POST", API + "/v1/setup/confirm", draft, code=c)
    facts(confirmed_at=time.time())
    say("confirm:", st, json.dumps({k: v for k, v in r.items() if k != "password"}) if isinstance(r, dict) else r)


def installed():
    s = until("setup is installed", lambda: (lambda s: s if s.get("state") == "installed" else None)(state()), 1800, 5)
    say("GET /v1/setup:", json.dumps(s), "| %d s after confirm" % (time.time() - facts()["confirmed_at"]))
    st, r, _ = http("POST", API + "/v1/setup/finish", code=facts()["code"])
    say("finish with the dead setup code:", st, (r or {}).get("title") if isinstance(r, dict) else r)


def reader():
    """ops (Owner) makes API key t011-reader a Reader at "/"; the key is added at the restart."""
    tok = owner_token()
    body = {"metadata": {"name": "t011-reader"}, "spec": {"principal": {"type": "apiKey", "id": READER},
            "roleDefinitionId": "0190d1c0-0000-7000-8000-000000000003", "scope": {"kind": "", "id": ""}}}
    st, r, _ = http("POST", API + "/v1/authorization/roleAssignments", body, token=tok)
    say("ops assigns Reader at / to apiKey %s:" % READER, st, (r or {}).get("metadata", {}).get("id") if isinstance(r, dict) else r)
    key = facts().get("reader_key") or secrets.token_urlsafe(24)
    facts(reader_key=key)
    with open(os.path.join(STATE, "api-keys.env"), "w", newline="\n") as f:
        f.write("%s=%s\n" % (READER, key))


def restart():
    pid = open(os.path.join(STATE, "serendipd.pid")).read().strip()
    run("taskkill", "/F", "/PID", pid, ok=False)
    time.sleep(3)
    path = os.path.join(STATE, "dev-up-restart.log")
    with open(path, "w") as f:
        rc = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"), "-StateDir", STATE, "-Cluster", CLUSTER, "-NoBuild"], stdout=f, stderr=f, stdin=subprocess.DEVNULL)
    if rc:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read()[-3000:])
    until("serendipd answers", lambda: state().get("state"), 120, 2)
    say("serendipd restarted with the Reader's key; GET /v1/setup:", state())


def record():
    key = facts()["reader_key"]
    st, r, _ = http("GET", API + "/v1/setup", token=key)
    say("the Reader's GET /v1/setup:", st, json.dumps(r))
    say("the public GET /v1/setup:", json.dumps(state()))
    say("the Reader's GET /v1/projects (a read works):", http("GET", API + "/v1/projects", token=key)[0])


def finish():
    key = facts()["reader_key"]
    st, r, _ = http("POST", API + "/v1/setup/finish", token=key)
    say("the Reader's finish:", st, (r or {}).get("detail") if isinstance(r, dict) else r)
    tok = owner_token()
    st, r, _ = http("POST", API + "/v1/setup/finish", token=tok)
    say("ops' finish:", st, json.dumps(r))
    st, r, _ = http("POST", API + "/v1/setup/finish", token=tok)
    say("ops' finish again:", st, (r or {}).get("detail") if isinstance(r, dict) else r)
    st, r, _ = http("GET", API + "/v1/setup", token=key)
    say("the Reader's GET /v1/setup after:", st, json.dumps(r))


def audit():
    db = sqlite3.connect("file:%s?mode=ro" % os.path.join(STATE, "serendipd.db").replace("\\", "/"), uri=True)
    rows = db.execute("SELECT at, actor, interface, kind, resource_id, coalesce(policy_decision, ''), coalesce(after, '') FROM audit_log ORDER BY at, rowid LIMIT 14").fetchall()
    say("the first audit rows (at, actor, interface, kind, id, decision, state in after):")
    for at, actor, itf, kind, rid, dec, after in rows:
        st = ""
        if kind == "Setup" and after.startswith("{"):
            st = json.loads(after).get("state", "")
        say("   ", at, actor, itf, kind, rid[:24], dec[:70], st)
    f = facts()
    dump = "\n".join(str(r) for r in db.execute("SELECT * FROM audit_log").fetchall())
    say("the password in the audit log:", dump.count(f["password"]), "| the code:", dump.count(f["code"]), "| the Reader's key:", dump.count(f["reader_key"]))
    log = open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read()
    say("in serendipd's log: the password", log.count(f["password"]), "| the code", log.count(f["code"]), "| the key", log.count(f["reader_key"]))


def clean():
    pid = open(os.path.join(STATE, "serendipd.pid")).read().strip()
    run("taskkill", "/F", "/PID", pid, ok=False)
    run("kind", "delete", "cluster", "--name", CLUSTER)
    say("serendipd stopped, the cluster deleted")


STAGES = {"install": install, "confirm": confirm, "installed": installed, "reader": reader, "restart": restart,
          "record": record, "finish": finish, "audit": audit, "clean": clean}
os.makedirs(WORK, exist_ok=True)
for stage in sys.argv[2:]:
    say("== stage", stage)
    STAGES[stage]()
