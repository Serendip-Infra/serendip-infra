"""Spec 033 T013, criterion 15: a new install set up by the CLI alone, and
setup_get over MCP answering as the API does.

    python t013-cli.py WORKDIR STAGE...

Stages, in order: install setup installed login finish mcp audit clean
WORKDIR has bin/serendipd.exe and bin/serendip.exe. The cluster is
serendip-t033, made new; no other cluster is touched. The password stays in
WORKDIR. Every setup call is the CLI's; this script only reads the answers,
and plays the browser for `serendip login --no-browser` (ThunderID's own
sign-in steps, as t010's sign_in does).
It reuses t010-confirm.py's helpers and its install stage.
"""
import json, os, secrets, sqlite3, subprocess, sys, time, urllib.parse

HERE = os.path.dirname(os.path.abspath(__file__))
_argv, sys.argv = sys.argv, sys.argv[:2]
exec(open(os.path.join(HERE, "t010-confirm.py"), encoding="utf-8").read())
sys.argv = _argv
CLI = os.path.join(WORK, "bin", "serendip.exe")
CONF = os.path.join(WORK, "cli-config")


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(os.path.join(WORK, "cli.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def cli(*args, stdin=None, code=False):
    """Runs serendip against the new install; the setup code from its file."""
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env.update(SERENDIP_SERVER=API, SERENDIP_CONFIG_DIR=CONF)
    pre = ["--code-file", CODE_FILE] if code else []
    r = subprocess.run([CLI, *pre, *args], capture_output=True, input=(stdin or "").encode(), env=env)
    return r.returncode, r.stdout.decode("utf-8", "replace"), r.stderr.decode("utf-8", "replace")


def short(s, n=300):
    s = " ".join(s.split())
    return s if len(s) <= n else s[:n] + "…"


def setup():
    rc, out, err = cli("--json", "setup", "status")
    say("serendip setup status (no code, signed out):", rc, short(out))
    rc, out, err = cli("setup", "options")
    say("serendip setup options without a code:", rc, short(err))
    rc, out, err = cli("--json", "setup", "options", code=True)
    o = json.loads(out)
    say("serendip setup options:", rc, "capabilities", [c.get("name") for c in o.get("capabilities") or []],
        "| packages", [p.get("name") for p in o.get("packages") or []])
    pw = secrets.token_urlsafe(18)
    facts(code=open(CODE_FILE).read().strip(), password=pw)
    draft = os.path.join(WORK, "draft.json")
    json.dump({"providers": {}, "packages": [], "admin": {"username": USER}}, open(draft, "w"))
    rc, out, err = cli("setup", "review", "--file", draft, "--password", pw, code=True)
    say("serendip setup review --password on the command line:", rc, short(err))
    rc, out, err = cli("--json", "setup", "review", "--file", draft, "--password-stdin", stdin=pw + "\n", code=True)
    r = json.loads(out)
    say("serendip setup review --password-stdin:", rc, "ok", r.get("ok"), "| password", r.get("password"), "| choices", json.dumps(r.get("choices")), "| failures", r.get("failures"))
    rc, out, err = cli("--dry-run", "setup", "confirm", "--file", draft, "--password-stdin", stdin=pw + "\n")
    say("serendip --dry-run setup confirm (no code):", rc, short(out), "| the password printed:", pw in out)
    started = time.time()
    rc, out, err = cli("setup", "confirm", "--file", draft, "--password-stdin", stdin=pw + "\n", code=True)
    facts(confirmed_at=started)
    say("serendip setup confirm:", rc, short(out), "|", short(err), "| the password printed:", pw in out + err)
    rc, out, err = cli("setup", "confirm", "--file", draft, "--password-stdin", stdin=pw + "\n", code=True)
    say("serendip setup confirm again:", rc, short(err))
    rc, out, err = cli("--json", "setup", "progress", code=True)
    say("serendip setup progress:", rc, short(out, 600))


def installed():
    def done():
        rc, out, _ = cli("--json", "setup", "status")
        s = json.loads(out) if rc == 0 else {}
        return s if s.get("state") == "installed" else None
    s = until("setup is installed", done, 1800, 10)
    say("serendip setup status:", json.dumps(s), "| %d s after confirm" % (time.time() - facts()["confirmed_at"]))
    rc, out, err = cli("setup", "progress", code=True)
    say("serendip setup progress with the dead code:", rc, short(err))


def login():
    """serendip login --no-browser: this script opens the link as a browser
    would, signs in on ThunderID's page, and pastes back where it lands."""
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env.update(SERENDIP_SERVER=API, SERENDIP_CONFIG_DIR=CONF)
    p = subprocess.Popen([CLI, "login", "--no-browser", "--yes"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    link, seen = None, []
    while link is None:
        line = p.stderr.readline().decode("utf-8", "replace")
        if not line:
            break
        seen.append(line.rstrip())
        for word in line.split():
            if "/oauth2/authorize?" in word:
                link = word
    if not link:
        p.kill()
        raise SystemExit("no sign-in link:\n" + "\n".join(seen))
    st, _, h = http("GET", link)
    loc = urllib.parse.parse_qs(urllib.parse.urlparse(h.get("Location") or "").query)
    base = link.split("/oauth2/")[0]
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    src = open(os.path.join(REPO, "providers", "identity", "thunderid", "clients.go"), encoding="utf-8").read()
    action = re.search(r'credentialsAction\s*=\s*"([^"]+)"', src).group(1)
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": action,
                                                        "inputs": {"username": USER, "password": facts()["password"]}})
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    out, err = p.communicate((cb["redirect_uri"] + "\n").encode(), timeout=60)
    say("serendip login --no-browser:", p.returncode, short(out.decode()), "|", short(err.decode().splitlines()[-1] if err else ""))
    rc, out, err = cli("whoami")
    say("serendip whoami:", rc, short(out))


def finish():
    rc, out, err = cli("--json", "setup", "status")
    say("serendip setup status, signed in (the record):", rc, short(out, 700))
    rc, out, err = cli("setup", "finish")
    say("serendip setup finish:", rc, short(out, 700), short(err))
    rc, out, err = cli("setup", "finish")
    say("serendip setup finish again:", rc, short(err))


def mcp():
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env.update(SERENDIP_SERVER=API, SERENDIP_CONFIG_DIR=CONF)
    meta = {"io.modelcontextprotocol/protocolVersion": "2026-07-28", "io.modelcontextprotocol/clientInfo": {"name": "t013", "version": "1"},
            "io.modelcontextprotocol/clientCapabilities": {}}
    reqs = [{"jsonrpc": "2.0", "id": 1, "method": "server/discover", "params": {"_meta": meta}},
            {"jsonrpc": "2.0", "id": 2, "method": "tools/list", "params": {"_meta": meta}},
            {"jsonrpc": "2.0", "id": 3, "method": "tools/call", "params": {"name": "setup_get", "arguments": {}, "_meta": meta}}]
    p = subprocess.Popen([CLI, "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    answers = {}
    for r in reqs:
        p.stdin.write((json.dumps(r) + "\n").encode())
        p.stdin.flush()
        while r["id"] not in answers:
            line = p.stdout.readline()
            if not line:
                raise SystemExit("serendip mcp ended: " + p.stderr.read().decode()[-2000:])
            m = json.loads(line)
            if "id" in m:
                answers[m["id"]] = m
    p.stdin.close()
    p.wait(timeout=30)
    names = [t["name"] for t in answers[2]["result"]["tools"]]
    say("MCP tools named setup_*:", [n for n in names if n.startswith("setup_")], "of", len(names))
    text = answers[3]["result"]["content"][0]["text"]
    say("setup_get over MCP:", short(text, 700))
    rc, out, err = cli("--json", "setup", "status")
    tok = json.load(open(os.path.join(CONF, "credentials.json")))["accessToken"]
    st, api, _ = http("GET", API + "/v1/setup", token=tok)
    say("the same as serendip setup status:", json.loads(text) == json.loads(out), "| as GET /v1/setup with the token:", st, json.loads(text) == api)


def audit():
    db = sqlite3.connect("file:%s?mode=ro" % os.path.join(STATE, "serendipd.db").replace("\\", "/"), uri=True)
    rows = db.execute("SELECT at, actor, interface, coalesce(policy_decision, ''), coalesce(after, '') FROM audit_log WHERE kind = 'Setup' ORDER BY at, rowid").fetchall()
    say("the Setup audit rows (at, actor, interface, decision, state in after):")
    for at, actor, itf, dec, after in rows:
        st = json.loads(after).get("state", "") if after.startswith("{") else ""
        say("   ", at, actor, itf, dec[:70], st)
    f = facts()
    dump = "\n".join(str(r) for r in db.execute("SELECT * FROM audit_log").fetchall())
    log = open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read()
    say("the password in the audit log:", dump.count(f["password"]), "| the code:", dump.count(f["code"]),
        "| in serendipd's log: the password", log.count(f["password"]), "| the code", log.count(f["code"]))
    clog = open(os.path.join(WORK, "cli.log"), encoding="utf-8").read()
    say("in this script's log: the password", clog.count(f["password"]), "| the code", clog.count(f["code"]))


def clean():
    pid = open(os.path.join(STATE, "serendipd.pid")).read().strip()
    run("taskkill", "/F", "/PID", pid, ok=False)
    run("kind", "delete", "cluster", "--name", CLUSTER)
    say("serendipd stopped, the cluster deleted")


STAGES = {"install": install, "setup": setup, "installed": installed, "login": login, "finish": finish,
          "mcp": mcp, "audit": audit, "clean": clean}
os.makedirs(WORK, exist_ok=True)
for stage in sys.argv[2:]:
    say("== stage", stage)
    STAGES[stage]()
