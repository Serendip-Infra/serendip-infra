"""Spec 033 T014, criterion 10 (kind part): a new install set up in the console
by a person, from the first page to signing in, then Finish with the backup
skipped by the second click.

    python t014-live.py WORKDIR STAGE...

Stages, in order: install walk check clean
WORKDIR has bin/serendipd.exe, built from this branch with the console
embedded. The cluster is serendip-t033, made new (t010-confirm.py's install
stage); no other cluster is touched. The walk is t014-walk.mjs, in headless
Chrome; this script only makes the password, reads the answers after, and
checks the audit log and serendipd's log. Screenshots and page texts go to
WORKDIR/evidence.
"""
import json, os, secrets, sqlite3, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
_argv, sys.argv = sys.argv, sys.argv[:2]
exec(open(os.path.join(HERE, "t010-confirm.py"), encoding="utf-8").read())
sys.argv = _argv
EV = os.path.join(WORK, "evidence")


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(os.path.join(WORK, "live.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def walk():
    os.makedirs(EV, exist_ok=True)
    facts(code=open(CODE_FILE).read().strip(), password=secrets.token_urlsafe(18), user=USER)
    started = time.time()
    r = subprocess.run(["node", os.path.join(HERE, "t014-walk.mjs"), EV, FACTS], capture_output=True, text=True, encoding="utf-8")
    for l in r.stdout.strip().splitlines():
        say("  walk " + l)
    if r.stderr.strip():
        say("  walk stderr: " + r.stderr.strip()[-1500:])
    say("the walk:", "passed" if r.returncode == 0 else "FAILED", "in %d s" % (time.time() - started))


def check():
    f = facts()
    st, s, _ = http("GET", API + "/v1/setup")
    say("public GET /v1/setup:", st, json.dumps(s))
    for path in ("/v1/setup/session", "/v1/setup/options"):
        st, r, _ = http("GET", API + path, code=f["code"])
        say("the setup code on %s now:" % path, st, (r or {}).get("title") if isinstance(r, dict) else r)
    db = sqlite3.connect(os.path.join(STATE, "serendipd.db"))
    rows = db.execute("SELECT at, actor, interface, coalesce(policy_decision, ''), json_extract(after, '$.state') FROM audit_log WHERE kind = 'Setup' ORDER BY at, rowid").fetchall()
    say("the Setup audit rows (at, actor, interface, decision, state in after):")
    for row in rows:
        say("   ", *[x if x is not None else "" for x in row])
    first = db.execute("SELECT kind, actor, interface FROM audit_log WHERE actor NOT LIKE 'serendipd%' AND actor NOT LIKE 'system%' ORDER BY at, rowid LIMIT 3").fetchall()
    say("the first audit rows not serendipd's own:", first)
    cur = db.execute("SELECT actor, interface, json_extract(after, '$.spec.currency') FROM audit_log WHERE kind = 'InsightsSettings' ORDER BY at DESC, rowid DESC LIMIT 1").fetchall()
    say("the currency's audit row (actor, interface, currency):", cur)
    db.close()
    log = open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read()
    say("the password in serendipd's log:", log.count(f["password"]), "| the code:", log.count(f["code"]))
    every = ""
    for name in sorted(os.listdir(os.path.join(EV, "text"))):
        every += open(os.path.join(EV, "text", name), encoding="utf-8").read()
    reqs = open(os.path.join(EV, "requests.txt"), encoding="utf-8").read()
    say("the password or the code in any page text:", f["password"] in every or f["code"] in every, "| in a request line:", f["password"] in reqs or f["code"] in reqs)
    say("the console's requests, in order (setup ones):")
    for l in reqs.splitlines():
        if "/v1/setup" in l or "/auth/" in l or "/v1/insights" in l:
            say("   ", l)
    used = kube("top", "node", ok=False).strip()
    say("memory after setup (kubectl top node):", used.splitlines()[-1] if used else "(metrics not available)")


STAGES = {"install": install, "walk": walk, "check": check, "clean": clean}
os.makedirs(WORK, exist_ok=True)
for stage in sys.argv[2:]:
    say("== stage", stage)
    STAGES[stage]()
