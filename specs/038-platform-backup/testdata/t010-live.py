"""Spec 038 T010 live on kind: every `serendip platform-backup` command, and MCP.

    python t010-live.py WORKDIR ENDPOINT

As t007-live.py, whose helpers it uses: serendipd runs on a copy of
serendip-t018's store, and no other serendipd may run. WORKDIR/bin has both
programs built. Unlike T007 and T008, nothing is written to the store: the
policy, the kit, the backups and their deletes all go through the CLI, which
goes through the API.
"""
import json, os, re, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
src = open(os.path.join(HERE, "t007-live.py"), encoding="utf-8").read()
sys.argv = [sys.argv[0], sys.argv[1], sys.argv[2]]
exec(compile(src[:src.index("# --- the run ---")].replace('"t007-"', '"t010-"').replace("t007-live.log", "t010-live.log"), "t007-live.py", "exec"))


def cli3(*args):
    """The CLI's exit code, stdout and stderr."""
    r = run(os.path.join(WORK, "bin", "serendip.exe"), *args, ok=False, env=dict(os.environ, SERENDIP_SERVER=API, SERENDIP_API_KEY=KEY, SERENDIP_CONFIG_DIR=os.path.join(STATE, "cli")))
    return r.returncode, r.stdout.decode("utf-8", "replace"), r.stderr.decode("utf-8", "replace")


def pb(*args):
    code, out, err = cli3("platform-backup", *args)
    say("$ serendip platform-backup %s -> %d" % (" ".join(args), code))
    for l in (out + err).strip().splitlines()[:12]:
        say("    " + l)
    return code, out, err


def mcp(calls):
    """tools/list, then each (tool, arguments) call; the answers in order.

    serendip mcp acts only for a signed-in person, never with an API key, so
    it runs with the CLI's own sign-in (its default config).
    """
    e = {k: v for k, v in os.environ.items() if k not in ("SERENDIP_API_KEY", "SERENDIP_TOKEN", "SERENDIP_CONFIG_DIR")}
    p = subprocess.Popen([os.path.join(WORK, "bin", "serendip.exe"), "--server", "http://localhost:8088", "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding="utf-8", env=e)

    def send(m):
        p.stdin.write(json.dumps(m) + "\n")
        p.stdin.flush()

    def recv(i):
        while True:
            l = p.stdout.readline()
            if not l:
                raise SystemExit("mcp closed: " + p.stderr.read()[-500:])
            m = json.loads(l)
            if m.get("id") == i:
                return m
    try:
        send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t010", "version": "1"}}})
        recv(1)
        send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        send({"jsonrpc": "2.0", "id": 2, "method": "tools/list"})
        out = [[t["name"] for t in recv(2)["result"]["tools"]]]
        for i, (name, a) in enumerate(calls, 3):
            send({"jsonrpc": "2.0", "id": i, "method": "tools/call", "params": {"name": name, "arguments": a}})
            out.append(recv(i).get("result", {}))
        return out
    finally:
        p.stdin.close()
        p.terminate()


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
vault, password = "", ""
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
    install = db("select instance_id from instance")[0][0]

    # No policy yet.
    code, out, err = pb("policy", "get")
    check("policy get without a policy is refused", code != 0 and ("404" in out + err or "no platform backup policy" in (out + err).lower()), (out + err).strip()[:200])
    code, out, err = pb("kit", "create")
    check("kit create without a policy is refused", code != 0, (out + err).strip()[:200])

    # policy set.
    pdoc = os.path.join(STATE, "policy.json")
    json.dump({"metadata": {"name": "platform"}, "spec": {"vault": vault, "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 3}}, open(pdoc, "w"))
    # A vault made a moment ago isn't checked yet: the answer says to try
    # again, as a person would.
    code, out, err = pb("policy", "set", "--policy", "@" + pdoc)
    check("policy set saves it, or says try again while the vault is unchecked", code == 0 or "try again" in err, err.strip()[:200])
    res = until("the vault is checked", lambda: (lambda r: r if r[0] == 0 else None)(pb("policy", "set", "--policy", "@" + pdoc)), 120, 3)
    if not check("policy set saves the policy", res[0] == 0, res[2].strip()[:200]):
        raise SystemExit("no policy")
    code, out, err = pb("run")
    check("run before the kit is confirmed is refused", code != 0 and "recovery kit" in out + err, (out + err).strip()[:200])

    # kit create: the kit alone on stdout, the next step on stderr.
    code, kit, err = pb("kit", "create")
    path = os.path.join(STATE, "kit.txt")
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write(kit)
    m = re.search(r"^check: ([A-Z2-7]{4}-[A-Z2-7]{4})\n\Z", kit, re.M)
    check("kit create prints the kit alone, ending with its check code", code == 0 and m and ("install: " + install) in kit and ("prefix: " + TAG) in kit, kit.count("\n"))
    check("its next step goes to stderr, without the code", "kit confirm --lastCharacters" in err and (not m or m.group(1) not in err), err.strip()[-200:])
    check("the kit holds the vault's key", password in kit)
    code, out, err = pb("kit", "confirm", "--lastCharacters", "AAAA-AAAA")
    check("a wrong check code is refused", code != 0 and "isn't how the kit ends" in out + err, (out + err).strip()[:200])
    code, out, err = pb("kit", "confirm", "--lastCharacters", m.group(1) if m else "")
    check("the saved kit's check code confirms it", code == 0, (out + err).strip()[:200])
    code, out, err = pb("policy", "get", "--json")
    p = json.loads(out) if code == 0 else {}
    check("policy get shows the kit confirmed", (p.get("status", {}).get("kit") or {}).get("confirmedAt") and "kitShownAt" in p.get("status", {}), json.dumps(p.get("status", {}).get("kit", {}))[:120])
    code, out, err = pb("policy", "get")
    check("policy get prints", code == 0 and vault in out)

    # run, list, get.
    code, out, err = pb("run", "--json")
    id = json.loads(out)["metadata"]["id"] if code == 0 else ""
    if not check("run asks for a backup", code == 0 and id, err.strip()[:200]):
        raise SystemExit("no backup")
    p, c = ended(id)
    check("the backup succeeds", p.get("phase") == "Succeeded", c.get("message"))
    code, out, err = pb("list")
    row = next((l for l in out.splitlines() if id in l), "")
    check("list shows it: phase, size and the stop", re.search(r"Succeeded, [\d.]+ (MiB|bytes), stopped \d+s", row) is not None, row)
    code, out, err = pb("get", id, "--json")
    g = json.loads(out) if code == 0 else {}
    check("get shows its parts and versions", {x["part"] for x in g.get("status", {}).get("parts", [])} == {"secrets", "identity", "host"} and g["status"].get("versions"), "")
    before = snapshots()
    check("the vault has its three parts", set(before.get(id, {})) == {"secrets", "identity", "host"}, sorted(before.get(id, {})))

    # MCP: the reads, and no writes.
    try:
        tools, pol, lst, one = mcp([("platformbackup_policy_get", {}), ("platformbackup_list", {}), ("platformbackup_get", {"id": id})])
        pbt = sorted(t for t in tools if t.startswith("platformbackup_"))
        check("MCP has the three reads and no writes", pbt == ["platformbackup_get", "platformbackup_list", "platformbackup_policy_get"], pbt)
        text = lambda r: "".join(x.get("text", "") for x in r.get("content", []))
        check("MCP reads answer", not pol.get("isError") and vault in text(pol) and id in text(lst) and id in text(one) and password not in text(pol) + text(lst) + text(one), text(pol)[:200])
    except SystemExit as e:
        check("MCP runs", False, str(e)[:300])
    st, a, _ = http("GET", API + "/v1/availability", token=KEY)
    check("availability gives the newest good backup", st == 200 and (a.get("platformBackup") or {}).get("status") == "True", (a.get("platformBackup") or {}).get("message"))

    # delete, then the policy's delete.
    code, out, err = pb("delete", id)
    check("delete is recorded as an Approval", code == 0 and "Recorded as approval" in err, err.strip())
    until("the backup is gone", lambda: not db("select 1 from resources where id=?", id), 180, 1)
    until("its delete is settled", lambda: all(json.loads(s).get("settled") for (s,) in db("select status from resources where kind='Approval' and json_extract(spec, '$.action.target.id')=?", id)), 180, 1)
    check("and from the vault", id not in snapshots(), "")
    code, out, err = pb("get", id)
    check("get of a deleted backup is refused", code != 0, (out + err).strip()[:120])
    code, out, err = pb("policy", "delete")
    check("policy delete is recorded as an Approval", code == 0 and "Recorded as approval" in err, err.strip())
    until("the policy is gone", lambda: not db("select 1 from resources where kind='PlatformBackupPolicy'"), 120, 1)
finally:
    try:
        clean_up()
    finally:
        kill()
say("FAILED: %s" % failed if failed else "ALL PASS")
sys.exit(1 if failed else 0)
