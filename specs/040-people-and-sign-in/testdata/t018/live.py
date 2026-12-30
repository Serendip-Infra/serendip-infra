"""Spec 040 T018, on the staging cluster's main machine: criterion 4 beyond the console, and criterion 13.

    python3 live.py app|block|admin|backup|there|back

It runs as the machine's user, with the CLI signed in as the administrator and
"xdg-open" a script that signs in as a browser would (t017/docs.py), as ~/who.json
or the file named by WHO. Passwords are random and are never printed.
"""
import json, os, pty, re, secrets, select, subprocess, sys, time

HOME = os.path.expanduser("~")
DOMAIN, SERVER = "stage.serendipinfra.com", "https://stage.serendipinfra.com"
FACTS = HOME + "/facts.json"
failures = []


def facts(**new):
    f = json.load(open(FACTS)) if os.path.exists(FACTS) else {}
    if new:
        f.update(new)
        with open(os.open(FACTS, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as h:
            json.dump(f, h)
    return f


def check(what, ok, detail=""):
    print(("PASS " if ok else "FAIL ") + what + ("" if ok else " " + str(detail)[:500]), flush=True)
    if not ok:
        failures.append(what)


def env(who="admin", server=SERVER):
    e = dict(os.environ, SERENDIP_SERVER=server, PATH=HOME + "/bin:" + os.environ["PATH"])
    if who != "admin":
        e.update(SERENDIP_CONFIG_DIR=HOME + "/cli-" + who, WHO=HOME + "/who-%s.json" % who)
    return e


def cli(*a, who="admin", stdin="", server=SERVER):
    r = subprocess.run(["serendip", *a], input=stdin, capture_output=True, text=True, env=env(who, server))
    return r.returncode, r.stdout, r.stderr


def j(*a, **k):
    c, out, err = cli(*a, "--json", **k)
    if c:
        sys.exit("serendip %s: %s" % (" ".join(a[:3]), (err or out)[:600]))
    return json.loads(out) if out.strip() else {}


def items(x):
    return x.get("items") or [] if isinstance(x, dict) else x


def until(what, f, limit=300, every=3):
    t0 = time.time()
    while time.time() - t0 < limit:
        try:
            v = f()
        except (SystemExit, ValueError, KeyError, StopIteration):
            v = None
        if v:
            return v, round(time.time() - t0)
        time.sleep(every)
    check(what, False, "not within %d s" % limit)
    sys.exit(1)


def known(who, username, password):
    p = HOME + ("/who.json" if who == "admin" else "/who-%s.json" % who)
    with open(os.open(p, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as h:
        json.dump({"username": username, "password": password}, h)


def make(kind, name, parent=None, spec=None):
    m = {"name": name}
    if parent:
        m["ownerRefs"] = [{"kind": parent[0], "id": parent[1]}]
    return j(kind, "create", "--resource", json.dumps({"metadata": m, "spec": spec or {}}))["metadata"]["id"]


def app():
    p = next((x["metadata"]["id"] for x in items(j("projects", "list")) if x["metadata"]["name"] == "stage-check"), None) or make("projects", "stage-check")
    dev = make("environments", "development", ("Project", p), {"terminals": True})
    a = make("applications", "shop", ("Project", p))
    c = make("components", "web", ("Application", a), {"image": "nginx:1.27-alpine", "ports": [{"name": "http", "port": 80, "expose": True}]})
    d = make("deployments", "web", ("Environment", dev), {"component": c, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
    facts(project=p, deployment=d)
    url, took = until("the app is deployed", lambda: next(e["url"] for e in j("deployments", "get", d)["status"]["endpoints"] if e.get("url")))
    code, _ = until("the app answers", lambda: subprocess.run(["curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", url], capture_output=True, text=True).stdout == "200", 120)
    check("an app answers at %s after %d s" % (url, took), code)


class Assistant:
    """`serendip mcp` as an AI assistant's client runs it."""
    def __init__(self, who):
        self.p = subprocess.Popen(["serendip", "mcp"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True, env=env(who))
        self.n = 0
        self.ask("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t018", "version": "1"}})
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "method": "notifications/initialized"}) + "\n"); self.p.stdin.flush()

    def ask(self, method, params):
        self.n += 1
        self.p.stdin.write(json.dumps({"jsonrpc": "2.0", "id": self.n, "method": method, "params": params}) + "\n"); self.p.stdin.flush()
        while True:
            line = self.p.stdout.readline()
            if not line:
                return {"error": "ended"}
            m = json.loads(line)
            if m.get("id") == self.n:
                return m

    def projects(self):
        r = self.ask("tools/call", {"name": "resources_list", "arguments": {"kind": "projects"}})
        return "result" in r and not r["result"].get("isError"), json.dumps(r)[:300]


def terminal(who, deployment):
    pid, fd = pty.fork()
    if pid == 0:
        os.execvpe("serendip", ["serendip", "deployments", "terminal", deployment], env(who))
    out, end = b"", time.time() + 40
    while b"#" not in out.split(b"isn't")[-1] and time.time() < end:
        if select.select([fd], [], [], 1)[0]:
            try:
                out += os.read(fd, 65536)
            except OSError:
                break
    return pid, fd, out.decode("utf-8", "replace")


def choose(link, password):
    code = open(HOME + "/choose.py").read()
    return subprocess.run(["python3", "-c", code], input=json.dumps([link, password]), capture_output=True, text=True).stdout.strip() == "COMPLETE"


def block():
    f, n, pw = facts(), "bo" + secrets.token_hex(2), "T018-" + secrets.token_urlsafe(18)
    roles = {r["spec"]["roleName"]: r["metadata"]["id"] for r in items(j("access", "roles", "list"))}
    at = "@Project/" + f["project"]
    c, link, err = cli("people", "add", "--username", n, "--email", n + "@example.com", "--role", roles["Contributor"] + at, "--role", roles["Terminal User"] + at)
    check("a person is added with two roles", c == 0, err)
    check("they choose a password by the link", choose(link.strip(), pw))
    time.sleep(1.5)
    known("bo", n, pw)
    me = next(p["id"] for p in items(j("people", "list")) if p["username"] == n)
    c, _, err = cli("login", "--yes", who="bo")
    check("they sign the CLI in", c == 0, err)
    look = lambda: cli("projects", "get", f["project"], who="bo")
    check("the CLI reads their project", look()[0] == 0, look())
    ai = Assistant("bo")
    check("so does their assistant", ai.projects()[0], ai.projects())
    pid, fd, seen = terminal("bo", f["deployment"])
    check("a terminal is open, after the password again", "enter your password again" in seen and "#" in seen, seen[-300:])
    t0 = time.time()
    c, _, err = cli("people", "block", me)
    check("blocked", c == 0, err)
    c, _, said = look()
    check("the CLI's next request is refused", c != 0, said)
    ok, said = ai.projects()
    check("the assistant's too, as someone blocked", not ok and re.search("block|unauthori|sign", said, re.I) and "unknown" not in said, said)
    print("     it was told:", said[-170:], flush=True)
    code = None
    while time.time() - t0 < 30 and code is None:
        if select.select([fd], [], [], 0.2)[0]:
            try:
                os.read(fd, 65536)
            except OSError:
                pass
        got, st = os.waitpid(pid, os.WNOHANG)
        code = os.waitstatus_to_exitcode(st) if got else None
    check("the open terminal closed within %.1f s" % (time.time() - t0), code is not None)
    cli("people", "unblock", me)
    time.sleep(3)
    c, _, err = cli("login", "--yes", who="bo")
    check("unblocked: signing in again gives the same access", c == 0 and look()[0] == 0, err)
    c, _, err = cli("people", "remove", me)
    check("and removed", c == 0, err)


def admin():
    """Criterion 13: a new password, then what depended on it."""
    new = "T018-" + secrets.token_urlsafe(18)
    c, out, err = cli("account", "password", "--password-stdin", stdin=new + "\n")
    check("the first administrator changes their password", c == 0, err)
    old = json.load(open(HOME + "/who.json"))["password"]
    time.sleep(4)
    known("admin", "admin", old)
    r = subprocess.run(["timeout", "15", "serendip", "login", "--yes"], capture_output=True, text=True, env=env())
    check("the old password no longer signs in", r.returncode != 0)
    known("admin", "admin", new)
    c, _, err = cli("login", "--yes")
    check("the new one does", c == 0, err)
    check("the live directory answers", any(p["username"] == "admin" for p in items(j("people", "list"))))
    c, link, err = cli("people", "add", "--username", "after" + secrets.token_hex(2), "--email", "after@example.com")
    check("and takes a new person", c == 0 and "inviteToken" in link, err)
    for p in items(j("people", "list")):
        if p["username"].startswith("after"):
            cli("people", "remove", p["id"])


def backup():
    k = json.load(open(HOME + "/s3.json"))  # {"endpoint","bucket","ak","sk"}
    def secret(name, value):
        name += "-" + secrets.token_hex(2)
        sid = make("secrets", name, spec={"path": "t018/" + name})
        until("the Secret " + name, lambda: cli("secrets", "value", "set", sid, "--data", "-", stdin=json.dumps({"value": value}))[0] == 0, 60)
        return sid
    c, out, err = cli("backup", "vault", "create", "--json", "--resource", json.dumps({"metadata": {"name": "stage"}, "spec": {"endpoint": k["endpoint"], "bucket": k["bucket"], "prefix": "stage",
              "region": "garage", "accessKeySecretId": secret("vault-access", k["ak"]), "secretKeySecretId": secret("vault-secret", k["sk"])}}))
    check("a vault", c == 0, err)
    v = json.loads(out)["metadata"]["id"]
    shown = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("backup", "vault", "create-key", v)[1], re.M).group(1)
    cli("backup", "vault", "confirm-key", v, "--lastCharacters", shown[-9:])
    until("the vault is Ready", lambda: any(x["type"] == "Ready" and x["status"] == "True" for x in j("backup", "vault", "get", v)["status"]["conditions"]), 180)
    policy = json.dumps({"metadata": {"name": "platform"}, "spec": {"vault": v, "schedule": {"frequency": "daily", "at": "10:00", "timeZone": "Asia/Colombo"}, "keep": 7}})
    until("the policy is saved", lambda: cli("platform-backup", "policy", "set", "--policy", policy)[0] == 0, 120)
    kit = cli("platform-backup", "kit", "create")[1]
    with open(os.open(HOME + "/kit.txt", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as h:
        h.write(kit)
    cli("platform-backup", "kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", kit, re.M).group(1))
    b = j("platform-backup", "run")["metadata"]["id"]
    s, took = until("the platform backup settles", lambda: (lambda s: s if s.get("settled") else None)(j("platform-backup", "get", b)["status"]), 600)
    check("a platform backup succeeds after the password change (format %s, %d s)" % ((s.get("versions") or {}).get("format"), took), s["phase"] == "Succeeded", s)


THERE = {"domainSource": "addressName", "domain": "10-77-0-10.sslip.io", "certificateSource": "internalCA"}


def curl(*a):
    return subprocess.run(["curl", "-s", "-m", "5", *a], capture_output=True, text=True).stdout


def switch(setting, now, what):
    """Changes the domain, asked at the address served now, and waits for both names at the new one."""
    c, out, err = cli("https", "set", "--spec", "-", stdin=json.dumps(setting), server=now)
    check(what + ": accepted", c == 0, err)
    if c:
        sys.exit(1)
    for name, path in (("console", "/v1/setup"), ("sign-in", "/.well-known/openid-configuration")):
        u = "https://" + ("identity." if name == "sign-in" else "") + setting["domain"] + path
        # -k until the certificate check below: which CA it is, is checked by the sign-in.
        _, took = until("%s: the %s answers" % (what, name), lambda: curl("-k", "-o", "/dev/null", "-w", "%{http_code}", u) == "200", 600)
        print("     the %s answers after %d more s" % (name, took), flush=True)


def signed_in(server, *extra):
    r, _ = until("signing in at " + server, lambda: (lambda x: x if x[0] == 0 else None)(cli("login", "--yes", *extra, server=server)), 120, 8)
    check("the administrator signs in at %s with the new password" % server, r[0] == 0)
    check("and the live directory answers", any(p["username"] == "admin" for p in items(j("people", "list", server=server))))


def there():
    """To an address name with Serendip's own CA."""
    if curl("-k", "-o", "/dev/null", "-w", "%{http_code}", "https://" + THERE["domain"] + "/v1/setup") != "200":
        facts(back=j("https", "show")["spec"])
        switch(THERE, SERVER, "to an address name")
    # The CA is read on the machine itself, from the cluster, not over the connection it's meant to check.
    pem = subprocess.run("sudo k3s kubectl -n serendip-system get secret serendip-internal-ca -o jsonpath='{.data.tls\\.crt}' | base64 -d", shell=True, capture_output=True, text=True).stdout
    open(HOME + "/ca.pem", "w").write(pem)
    fp = subprocess.run("openssl x509 -outform der | sha256sum", shell=True, input=pem, capture_output=True, text=True).stdout.split()[0]
    os.environ["SSL_CERT_FILE"] = HOME + "/ca.pem"  # for the stand-in browser
    signed_in("https://" + THERE["domain"], "--ca-sha256", fp)


def back():
    """And back to the real domain and its public certificate. The DNS token, which Serendip
    didn't keep while it wasn't used, comes on standard input."""
    setting = facts()["back"]
    setting["acme"]["dns"]["credentials"] = {"apiToken": sys.stdin.readline().strip()}
    os.environ["SSL_CERT_FILE"] = HOME + "/ca.pem"
    switch(setting, "https://" + THERE["domain"], "back to the real domain")
    del os.environ["SSL_CERT_FILE"]
    until("a certificate that verifies", lambda: curl("-o", "/dev/null", "-w", "%{http_code}", SERVER + "/v1/setup") == "200", 300)
    signed_in(SERVER)


for step in sys.argv[1:]:
    {"app": app, "block": block, "admin": admin, "backup": backup, "there": there, "back": back}[step]()
print("%d failed" % len(failures) if failures else "all passed")
sys.exit(1 if failures else 0)
