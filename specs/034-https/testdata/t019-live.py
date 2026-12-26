"""Spec 034 T019, the live check on the L480 (lab.serendipinfra.com): criteria 2 (Let's Encrypt staging,
then production), 5, 10, 17 and 18's numbers; criterion 1 is the reinstall's (t019-install.*).

    python -I t019-live.py WORKDIR STAGE...

The L480 is reached as serendip-l480 over Tailscale (key-only SSH): its API through an SSH tunnel to its
loopback listener (127.0.0.1:8088, here 127.0.0.1:18088), ThunderID through the same tunnel to its Service
(sign-in whatever the gateway serves: a token's issuer is ThunderID's publicUrl), kubectl through ssh. Its
root steps (the upgrade, ~/t034/root.sh) are the person's. Names under the domains resolve through public
DNS to the L480's Tailscale address, so only machines on the tailnet reach them.

Stages, in the order they ran:
  agent       criterion 10: after root.sh's upgrade, the L480's own agent (joined over plain HTTP in spec
              031) on the TLS channel: its node.json and log, `serendip node list`, the Node healthy,
              plain HTTP closed for good (the audit row) and refused, the channel's certificate
  address     criterion 17 (one Node): the check, then the address name of the Tailscale address with
              the internal CA, through the API; Ready; PublicDNSName through the API, the CLI and MCP;
              the console, sign-in and the app verified with the internal CA alone
  staging     criterion 2: after the person's change in the console (own domain, ACME on Let's Encrypt
              staging, Cloudflare, the token from a file): Ready, both certificates from the staging CA,
              every name verified with the staging roots alone and refused by this machine's own
  production  the same setting on Let's Encrypt production through the API (the stored token kept); every
              name verified with this machine's trust store alone, and with the L480's
  signin      criterion 5: the console's sign-in through https://identity.<D> as a browser (the __Host-
              cookie, Secure, HSTS), the CLI's `serendip login` (no CA, no question), MCP; the console's
              addresses registered with ThunderID by Serendip
  apps        the app's URL https on 443, http redirecting there; the client address the app sees
              through Envoy (RP-321)
  tls         hardening H2 (the console's and the gateway's TLS: versions, groups) and RP-320's bind
  audit       every change's audit row (actor, interface, diff); no secret in answers, logs or rows

Criterion 1, after the L480 was reinstalled from scratch (~/t034/reinstall.sh, run by the person as root: teardown and
a reboot, then the preview built from this branch through install.sh), with its own WORKDIR:
  install     what the reinstall and install.sh left (the log, the marker, the services, the binaries' SHA-256),
              serendipd waiting for setup on loopback only, and nothing on the LAN address yet; makes
              ~/.kube/config the new cluster's for the stage after
  wizard      after the person's setup wizard in the desktop's browser (through the SSH tunnel install.sh
              prints): the address name of the LAN address with Serendip's CA, Ready; the console and
              sign-in at https://<name>/ from this desktop straight over the LAN (no tunnel), verified with
              the downloaded CA alone, with the desktop's trust store once the person installed it, and
              with Windows' own TLS; the console's sign-in as a browser. The administrator's password is
              the one the person chose in the wizard, written by them to WORKDIR/admin-password.txt
              (T019_USER names the administrator if it isn't "admin").

Test values (the admin's password, tokens, the service key) stay in WORKDIR or memory: evidence holds
fingerprints, statuses and names only, and `scrub` checks every line written. The Cloudflare token is
never read here: the person enters it in the console from a file. The machines' LAN and Tailscale
addresses are written as documentation ones (the address name too).
"""
import base64, contextlib, hashlib, json, os, re, secrets, shlex, socket, ssl, subprocess, sys, threading, time
import http.cookiejar as cookiejar, urllib.error, urllib.parse, urllib.request

WORK = os.path.abspath(sys.argv[1])
os.makedirs(WORK, exist_ok=True)
HERE = os.path.dirname(os.path.abspath(__file__))
LOG = os.path.join(HERE, "t019-live.txt")
L480 = "serendip@serendip-l480"
DOMAIN = "lab.serendipinfra.com"
TS_ADDR = socket.gethostbyname(DOMAIN)  # the L480's Tailscale address, which lab and *.lab point at (masked in evidence)
ADDR_NAME = TS_ADDR.replace(".", "-") + ".sslip.io"
LAN_ADDR = "192.168.1.22"  # the L480's LAN address (a DHCP reservation); criterion 1's address name is made from it
LAN_NAME = LAN_ADDR.replace(".", "-") + ".sslip.io"
ADMIN = os.environ.get("T019_USER", "admin")
STORE = "~/.serendip/serendipd.db"  # the store before the reinstall; install.sh's is /var/lib/serendip/serendip.db
API = "http://127.0.0.1:18088"
TID = "http://127.0.0.1:18090"
CLI = os.environ.get("T019_CLI", r"D:\t034\t019\bin\serendip.exe")
CLI_DIR = os.path.join(WORK, "cli")
PASSWORD_FILE = os.path.join(WORK, "admin-password.txt")
LE_STAGING = "https://acme-staging-v02.api.letsencrypt.org/directory"
LE_PRODUCTION = "https://acme-v02.api.letsencrypt.org/directory"
STAGING_ROOTS = ["https://letsencrypt.org/certs/staging/letsencrypt-stg-root-x1.pem",
                 "https://letsencrypt.org/certs/staging/letsencrypt-stg-root-x2.pem"]
failures = []

# ---- evidence ---------------------------------------------------------------
_secrets = []


def secret(v):
    if v and len(v) >= 6:
        _secrets.append(v)
    return v


_masks = [(TS_ADDR, "192.0.2.53"), (TS_ADDR.replace(".", "-"), "192-0-2-53"), ("192.168.1.22", "192.0.2.22"), ("192-168-1-22", "192-0-2-22")]


def _addresses():
    out = subprocess.run(["ipconfig"], capture_output=True, text=True, errors="replace").stdout
    n = 10
    for a in re.findall(r"IPv4 Address[ .]*: ([0-9.]+)", out):
        if a.startswith(("100.", "192.168.1.")):  # the desktop's Tailscale and LAN addresses
            _masks.append((a, "192.0.2.%d" % n))
            _masks.append((a.replace(".", "-"), "192-0-2-%d" % n))
            n += 1
    for i, a in enumerate(re.findall(r"(?<!Link-local )IPv6 Address[ .]*: ([0-9a-fA-F:]+)", out), 1):
        _masks.append((a.lower(), "2001:db8::%x" % i))


_addresses()
for p in (PASSWORD_FILE, os.path.join(WORK, "service.key")):
    if os.path.exists(p):
        secret(open(p).read().strip())


def scrub(text):
    text = str(text)
    for s in _secrets:
        if s and s in text:
            text = text.replace(s, "<secret>")
    text = re.sub(r"fd7a:115c:a1e0:[0-9a-f:]+", "2001:db8::7a", text, flags=re.I)  # Tailscale's IPv6 addresses
    # Any global IPv6 address (2000::/3) but a documentation one: the L480's public address.
    text = re.sub(r"(?<![0-9a-fA-F:])(?!2001:db8:)[23][0-9a-f]{3}:[0-9a-f]{1,4}:[0-9a-f:]+", "2001:db8::22", text, flags=re.I)
    text = re.sub(r"[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}", "<email>", text)  # the ACME account's email
    for a, d in _masks:
        # IPv4 (and its dashed form) may follow a colon ("IP Address:a.b.c.d"); IPv6 may not touch hex or colons.
        pre = r"(?<![0-9a-fA-F:])" if ":" in a else r"(?<![0-9-])" if "-" in a else r"(?<![0-9.])"
        text = re.sub(pre + "%s(?![0-9a-fA-F])" % re.escape(a), d, text, flags=re.I)
    return text


def say(*a):
    line = scrub(time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a))
    print(line, flush=True)
    with open(LOG, "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def check(what, ok, detail=""):
    say(("PASS " if ok else "FAIL ") + what + ("" if detail in ("", None) else " (%s)" % (detail,)))
    if not ok:
        failures.append(what)
    return ok


def write(name, title, obj):
    path = os.path.join(HERE, "t019-%s.txt" % name)
    body = obj if isinstance(obj, str) else json.dumps(obj, indent=1, default=str)
    with open(path, "a", encoding="utf-8", newline="\n") as f:
        f.write(scrub("# ---- %s (%s)\n%s\n\n" % (title, time.strftime("%Y-%m-%d %H:%M:%S"), body)))
    say("wrote", os.path.basename(path), "-", title)


def facts(**new):
    path = os.path.join(WORK, "facts.json")
    f = json.load(open(path)) if os.path.exists(path) else {}
    if new:
        f.update(new)
        json.dump(f, open(path, "w"), indent=1)
    return f


# ---- processes, the L480 --------------------------------------------------------
def run(*args, ok=True, stdin=None, env=None, timeout=300):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", errors="replace", input=stdin, env=env, timeout=timeout)
    if ok and r.returncode != 0:
        raise SystemExit("%s: exit %d: %s" % (" ".join(args[:4]), r.returncode, scrub((r.stderr or r.stdout)[-800:])))
    return r


def ssh(cmd, ok=True, stdin=None, timeout=300):
    return run("ssh", "-o", "BatchMode=yes", L480, cmd, ok=ok, stdin=stdin, timeout=timeout)


def until(what, f, limit=600, every=2):
    t0 = time.time()
    while True:
        try:
            v = f()
        except Exception:  # a look that fails is tried again
            v = None
        if v:
            return v
        if time.time() - t0 > limit:
            raise TimeoutError("gave up waiting for %s after %d s" % (what, limit))
        time.sleep(every)


def kube(*args, ok=True):
    return ssh("KUBECONFIG=~/.kube/config kubectl " + " ".join(shlex.quote(a) for a in args), ok=ok)


def kjson(*args):
    return json.loads(kube(*args, "-o", "json").stdout)


def cert_info(pem):
    p = subprocess.run(["openssl", "x509", "-noout", "-subject", "-issuer", "-startdate", "-enddate", "-ext", "subjectAltName", "-nameopt", "RFC2253"],
                       input=pem, capture_output=True)
    return " | ".join(l.strip() for l in p.stdout.decode().splitlines() if l.strip() and "Subject Alternative Name" not in l)


class Tunnel:
    """ssh -N -L: the L480's loopback API at 18088 and ThunderID's Service at 18090."""

    def __enter__(self):
        ip = kube("get", "svc", "-n", "serendip-identity", "thunderid-service", "-o", "jsonpath={.spec.clusterIP}").stdout.strip()
        self.p = subprocess.Popen(["ssh", "-o", "BatchMode=yes", "-o", "ExitOnForwardFailure=yes", "-N",
                                   "-L", "18088:127.0.0.1:8088", "-L", "18090:%s:8090" % ip, L480], stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)
        until("the tunnel", lambda: socket.create_connection(("127.0.0.1", 18088), 2).close() or True, 30, 0.5)
        return self

    def __exit__(self, *a):
        self.p.terminate()


def password():
    if not os.path.exists(PASSWORD_FILE):
        r = ssh("KUBECONFIG=~/.kube/config kubectl get secret -n serendip-identity serendip-identity-admin -o jsonpath='{.data.password}' | base64 -d")
        with open(PASSWORD_FILE, "w", newline="\n") as f:
            f.write(r.stdout.strip())
    return secret(open(PASSWORD_FILE).read().strip())


# ---- HTTP -----------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def opener(cafile=None, cadata=None, jar=None, system=False):
    hs = [NoRedirect]
    if cafile or cadata:
        hs.append(urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=cafile, cadata=cadata)))
    elif system:
        hs.append(urllib.request.HTTPSHandler(context=ssl.create_default_context()))
    if jar is not None:
        hs.append(urllib.request.HTTPCookieProcessor(jar))
    return urllib.request.build_opener(*hs)


PLAIN = opener()


def http(method, url, body=None, token=None, form=False, op=None, headers=None, timeout=60):
    data, hdrs = None, dict(headers or {})
    if body is not None:
        data = urllib.parse.urlencode(body).encode() if form else json.dumps(body).encode()
        hdrs["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
    if token:
        hdrs["Authorization"] = "Bearer " + token
    try:
        r = (op or PLAIN).open(urllib.request.Request(url, data=data, method=method, headers=hdrs), timeout=timeout)
        st, raw, h = r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        st, raw, h = e.code, e.read(), e.headers
    try:
        b = json.loads(raw) if raw else None
    except ValueError:
        b = raw.decode(errors="replace")
    return st, b, h


def flow(base, authorize_url, op=None, user=None):
    """ThunderID's sign-in steps from an authorize URL; answers the redirect back (with the code)."""
    user = user or ADMIN
    st, _, h = http("GET", authorize_url, op=op)
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    if "executionId" not in loc:
        raise SystemExit("authorize answered %d, no executionId" % st)
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex}, op=op)
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                        "inputs": {"username": user, "password": password()}}, op=op)
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth}, op=op)
    return cb["redirect_uri"]


def sign_in(base=TID, op=None):
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = "http://127.0.0.1:8250/callback"
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": redirect, "scope": "openid profile", "state": "s",
         "code_challenge": challenge, "code_challenge_method": "S256"}
    back = flow(base, base + "/oauth2/authorize?" + urllib.parse.urlencode(q), op=op)
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(back).query)["code"][0]
    _, tok, _ = http("POST", base + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "serendip", "code": code,
                                                      "redirect_uri": redirect, "code_verifier": verifier}, form=True, op=op)
    return secret(tok["access_token"])


_TOKEN = []


def token(fresh=False):
    if _TOKEN and not fresh and http("GET", API + "/v1/platform/https", token=_TOKEN[0])[0] != 401:
        return _TOKEN[0]
    _TOKEN[:] = [sign_in()]
    return _TOKEN[0]


def api(method, path, body=None, want=2, tok=None):
    st, b, _ = http(method, API + path, body, token=tok or token())
    if want is not None and st // 100 != want:
        raise SystemExit("%s %s: %s %s" % (method, path, st, scrub(str(b)[:600])))
    return b


def items(b):
    return b if isinstance(b, list) else (b or {}).get("items") or []


def cond(conds, t="Ready"):
    return next((c for c in conds or [] if c.get("type") == t), {})


def setting():
    return api("GET", "/v1/platform/https")


def settled(v=None):
    v = v or setting()
    s = v["status"]
    return s.get("observedGeneration") == v["generation"] and cond(s.get("conditions")).get("status") == "True"


def wait_ready(what, limit=900):
    t0 = time.time()
    v = until(what, lambda: (lambda v: v if settled(v) else None)(setting()), limit, 5)
    return v, round(time.time() - t0, 1)


def conditions(v):
    return {c["type"]: "%s %s: %s" % (c["status"], c.get("reason", ""), c.get("message", "")) for c in v["status"].get("conditions") or []}


def certificates():
    return api("GET", "/v1/platform/certificates")


def cert_rows(view):
    return [{k: c.get(k) for k in ("name", "dnsNames", "ipAddresses", "source", "issuer", "sha256", "notBefore", "notAfter", "renewalTime")} |
            {"conditions": {x["type"]: "%s %s" % (x["status"], x.get("reason", "")) for x in c.get("conditions") or []}} for c in view["certificates"]]


# ---- TLS as a client ------------------------------------------------------------------
def served(name, cafile=None, cadata=None, system=False, port=443, sni=None):
    """name:port's leaf and whether it verified: against the CA given alone, or this machine's trust store."""
    raw = ssl.create_default_context()
    raw.check_hostname, raw.verify_mode = False, ssl.CERT_NONE
    sni = sni or name
    with socket.create_connection((name, port), timeout=15) as s, raw.wrap_socket(s, server_hostname=sni) as t:
        der, version = t.getpeercert(binary_form=True), t.version()
    out = {"sha256": hashlib.sha256(der).hexdigest(), "cert": cert_info(ssl.DER_cert_to_PEM_cert(der).encode()), "tls": version}
    if cafile or cadata or system:
        ctx = ssl.create_default_context(cafile=cafile, cadata=cadata)  # a CA given alone: the machine's roots aren't loaded
        try:
            with socket.create_connection((name, port), timeout=15) as s, ctx.wrap_socket(s, server_hostname=sni):
                out["verified"] = True
        except ssl.SSLError as e:
            out["verified"], out["why"] = False, str(e)
    return out


def internal_ca():
    path = os.path.join(WORK, "internal-ca.pem")
    st, b, _ = http("GET", API + "/v1/platform/https/ca")
    if st == 200:
        with open(path, "w", newline="\n") as f:
            f.write(b["certificate"])
    return path


def staging_roots():
    path = os.path.join(WORK, "le-staging-roots.pem")
    if not os.path.exists(path):
        pems = [urllib.request.urlopen(u, timeout=30).read().decode() for u in STAGING_ROOTS]
        with open(path, "w", newline="\n") as f:
            f.write("\n".join(pems))
    return path


# ---- the CLI and MCP ---------------------------------------------------------------------
def cli_env(**over):
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env["SERENDIP_CONFIG_DIR"] = CLI_DIR
    env.update(over)
    return env


def loopback_env():
    """The CLI against the plain loopback listener (through the tunnel) with the admin's token."""
    return cli_env(SERENDIP_SERVER=API, SERENDIP_TOKEN=token())


def cli(*args, env=None, stdin=None):
    r = subprocess.run([CLI, *args], capture_output=True, text=True, encoding="utf-8", errors="replace", env=env or cli_env(), input=stdin or "", timeout=120)
    return r.returncode, (r.stdout + r.stderr).strip()


class Interactive:
    """A CLI run answered as a person would: waits for a prompt, types an answer."""

    def __init__(self, *args, env=None):
        self.p = subprocess.Popen([CLI, *args], env=env or cli_env(), stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.buf = bytearray()
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        while True:
            b = self.p.stdout.read(1)
            if not b:
                return
            self.buf += b

    def text(self):
        return self.buf.decode("utf-8", "replace")

    def type(self, line):
        self.p.stdin.write((line + "\n").encode())
        self.p.stdin.flush()

    def end(self, limit=60):
        self.p.wait(limit)
        time.sleep(0.3)
        return self.p.returncode, self.text()


trust_asked = []  # the CA-trust questions the last cli_login was asked


def cli_login(server, extra=()):
    """serendip login --no-browser; the browser's part is ThunderID's flow at the https issuer, with this
    machine's trust store. Answers the exit code, the output and how many questions it asked."""
    s = Interactive("login", "--server", server, "--no-browser", *extra)
    asked = 0
    trust_asked.clear()
    while True:
        until("a question or the sign-in link", lambda: (s.text().count("[y/N]:") > asked and s.text().rstrip().endswith("[y/N]:")) or
              re.search(r"Paste that whole address here: \Z|Signed in|serendip: .*", s.text()), 60, 0.2)
        t = s.text()
        if t.count("[y/N]:") > asked and t.rstrip().endswith("[y/N]:"):
            asked += 1
            last_q = t[t.rfind("\n", 0, len(t.rstrip()) - 8) + 1:]
            if "Trust this root" in last_q:
                trust_asked.append(last_q.strip()[:160])
                s.type("n")  # a public CA needs no trust question; one asked is refused here
            else:
                s.type("y")  # spec 021's first sign-in to a server: confirm its identity provider
            continue
        if "Paste that whole address here:" in t:
            url = re.search(r"(https://\S+/oauth2/authorize\?\S+)", t).group(1)
            base = "https://" + urllib.parse.urlsplit(url).netloc
            s.type(flow(base, url, op=opener(system=True)))
        code, out = s.end()
        return code, out, asked


def mcp(tool, args, env=None):
    """One tool call through `serendip mcp` (stdio JSON-RPC), as an assistant makes it."""
    p = subprocess.Popen([CLI, "mcp"], env=env or cli_env(), stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True, encoding="utf-8")

    def send(o):
        p.stdin.write(json.dumps(o) + "\n")
        p.stdin.flush()

    def recv(i):
        while True:
            line = p.stdout.readline()
            if not line:
                raise SystemExit("serendip mcp ended: " + scrub(p.stderr.read()[-500:]))
            m = json.loads(line)
            if m.get("id") == i:
                return m

    try:
        send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t019", "version": "1"}}})
        recv(1)
        send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        send({"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": tool, "arguments": args}})
        return recv(2)
    finally:
        p.stdin.close()
        p.terminate()


def mcp_text(r):
    return "\n".join(c.get("text", "") for c in (r.get("result") or {}).get("content") or [])


# ---- stages -----------------------------------------------------------------------------
def agent():
    """Criterion 10: the L480's agent, joined over plain HTTP in spec 031, on TLS after the upgrade."""
    t = ssh("cd ~/t034; cat root.log; echo; cat agent-node-before.json; echo; cat agent-node-after.json; echo; cat agent-dir-after.txt").stdout
    write("agent", "root.sh's log, the agent's node.json before and after (it holds no secret), its state folder", t)
    before = json.loads(ssh("cat ~/t034/agent-node-before.json").stdout)
    after = json.loads(ssh("cat ~/t034/agent-node-after.json").stdout)
    check("the agent was on plain HTTP before", before["server"].startswith("http://"), before["server"])
    check("the same Node is on TLS after, with its CA kept (ca.pem) and the same credential file",
          after["nodeId"] == before["nodeId"] and after["server"].startswith("https://") and "ca.pem" in t, after["server"])
    log = ssh("cat ~/t034/agent-after.log").stdout
    moved = [l for l in log.splitlines() if re.search(r"TLS|tls|moved|plain|ca\b", l)]
    write("agent", "the agent's log since its restart (lines about the move)", "\n".join(moved[:40]) or log[-3000:])
    code, out = cli("node", "list", env=loopback_env())
    write("agent", "serendip node list (exit %d)" % code, out)
    row = next((l for l in out.splitlines() if before["nodeId"] in l), "")
    check("serendip node list shows the Node on tls", code == 0 and re.search(r"\btls\b", row), row)
    n = api("GET", "/v1/nodes/" + before["nodeId"])
    st = n.get("status", {})
    write("agent", "the Node's status", {k: st.get(k) for k in ("phase", "primary", "ready", "lastHeartbeat", "agentVersion", "agentTlsSince", "conditions")})
    check("the Node records its first TLS use", bool(st.get("agentTlsSince")), st.get("agentTlsSince"))
    beat = time.mktime(time.strptime(st.get("lastHeartbeat", "1970-01-01T00:00:00")[:19], "%Y-%m-%dT%H:%M:%S")) - time.timezone
    check("the Node stays healthy: Joined, Ready, a heartbeat in the last 6 minutes (written on change or every 5)",
          st.get("phase") == "Joined" and str(st.get("ready")).lower() in ("true", "ready") and time.time() - beat < 360,
          (st.get("phase"), st.get("ready"), st.get("lastHeartbeat")))
    rows = store_rows("SELECT at, actor, interface, kind, after FROM audit_log WHERE kind = 'AgentChannel' ORDER BY at")
    write("agent", "the audit row of plain HTTP's closing (audit_log, kind AgentChannel)", rows)
    check("plain HTTP closed for good, audited once", len(rows) == 1, len(rows))
    closed = store_rows("SELECT plain_closed_at FROM agent_channel")
    check("the store records the closing (agent_channel)", bool(closed), closed)
    addr = before["server"].split("://", 1)[1].rstrip("/")
    plain = ssh("curl -s -o /dev/null -w '%%{http_code}' http://%s/v1/agent/nodes/%s/heartbeat -X POST" % (addr, before["nodeId"]), ok=False).stdout
    check("a plain HTTP request on the channel is refused now", plain in ("403", "401"), plain)
    host, port = addr.rsplit(":", 1)
    tls = ssh("echo | openssl s_client -connect %s -servername %s 2>/dev/null | openssl x509 -noout -subject -issuer -ext subjectAltName -nameopt RFC2253" % (addr, host), ok=False).stdout
    write("agent", "the channel's certificate (openssl s_client on the L480)", tls)
    check("the channel serves the internal CA's certificate naming its address", "Serendip internal CA" in tls and host in tls, tls.replace("\n", " | ")[:200])
    r = api("GET", "/v1/readiness")
    write("agent", "readiness: the agent channel's entry", [e for e in (r if isinstance(r, list) else r.get("capabilities") or r.get("entries") or [r])
                                                           if "agent" in json.dumps(e).lower()] or r)


def address():
    """Criterion 17 on one Node: the address name of the Tailscale address, internal CA, through the API."""
    v = setting()
    body = {"domainSource": "addressName", "domain": ADDR_NAME, "certificateSource": "internalCA"}
    rep = api("POST", "/v1/platform/https/check", body)
    write("address", "POST /v1/platform/https/check (no change made)", rep)
    t0 = time.time()
    ans = api("PUT", "/v1/platform/https", body | {"generation": v["generation"]})
    write("address", "PUT /v1/platform/https: the address name, the internal CA", ans)
    v, took = wait_ready("the setting on the address name", 900)
    say("Ready on the address name after %.0f s" % (time.time() - t0))
    c = conditions(v)
    write("address", "the setting once Ready (%.0f s)" % (time.time() - t0), {"generation": v["generation"], "spec": v["spec"], "conditions": c})
    pub = cond(v["status"]["conditions"], "PublicDNSName")
    check("API: PublicDNSName says the name depends on public DNS and the address",
          pub.get("status") == "True" and "public wildcard DNS" in pub.get("message", "") and "address changes" in pub.get("message", ""), pub.get("message"))
    one = cond(v["status"]["conditions"], "SingleNodeEndpoints")
    check("API: one Node, so SingleNodeEndpoints is False", one.get("status") == "False", one)
    code, out = cli("https", "show", env=loopback_env())
    write("address", "serendip https show (exit %d)" % code, out)
    check("CLI: the same", code == 0 and "public wildcard DNS" in out, out[:120])
    # MCP acts only for the person signed in to the CLI (no token or key), so it's checked in signin.
    facts(address_generation=v["generation"])
    address_after()


def address_after():
    """The names on the address name served, verified with the internal CA alone, from this desktop over the VPN;
    the gateway's Service takes connections on the record's address (the T019 fix)."""
    v = setting()
    write("address", "the setting's gateway addresses and GatewayReady", {"gatewayAddresses": v["status"].get("gatewayAddresses"),
                                                                           "gatewayDomain": v["status"].get("gatewayDomain"),
                                                                           "GatewayReady": cond(v["status"]["conditions"], "GatewayReady")})
    svc = kjson("get", "svc", "-n", "kgateway-system", "serendip-external")
    write("address", "the gateway's Service (type, ports, external IPs, load balancer address)",
          {"type": svc["spec"]["type"], "ports": [(p["port"], p.get("nodePort")) for p in svc["spec"]["ports"]],
           "externalIPs": svc["spec"].get("externalIPs"), "loadBalancer": svc.get("status", {}).get("loadBalancer")})
    check("the gateway's Service takes connections on the record's address (externalIPs)", svc["spec"].get("externalIPs") == [TS_ADDR],
          svc["spec"].get("externalIPs"))
    ca = internal_ca()
    for n in (ADDR_NAME, "identity." + ADDR_NAME):
        s = served(n, cafile=ca)
        write("address", "https://%s/, verified with the internal CA alone" % n, s)
        check("%s verified with the internal CA alone" % n, s.get("verified"), s.get("why"))
    st, _, h = http("GET", "https://%s/healthz" % ADDR_NAME, op=opener(cafile=ca))
    check("the console answers at https://<address name>/ (HSTS)", st == 200 and h.get("Strict-Transport-Security"), st)
    st, _, h = http("GET", "http://%s/" % ADDR_NAME)
    check("http://<address name>/ redirects to https", st in (301, 308) and (h.get("Location") or "").startswith("https://" + ADDR_NAME), (st, h.get("Location")))


def staging():
    """Criterion 2, staging: the person's change in the console, then what's served."""
    until("the person's Save in the console (the setting on %s)" % DOMAIN, lambda: setting()["spec"].get("domain") == DOMAIN, 3600, 10)
    t0 = time.time()
    v, took = wait_ready("the setting on Let's Encrypt staging", 1800)
    say("Ready on staging %.0f s after the Save was seen" % (time.time() - t0))
    c = conditions(v)
    write("staging", "the setting once Ready", {"generation": v["generation"], "spec": v["spec"], "conditions": c, "updatedBy": v.get("updatedBy"),
                                                "updatedAt": v.get("updatedAt")})
    check("the person's change: own domain, ACME on Let's Encrypt staging, Cloudflare, the token kept as <set>",
          v["spec"].get("domain") == DOMAIN and (v["spec"].get("acme") or {}).get("directory") == LE_STAGING and
          (v["spec"]["acme"]["dns"].get("provider") == "cloudflare") and "<set>" in json.dumps(v["spec"]["acme"]["dns"].get("credentials")), v["spec"])
    view = certificates()
    write("staging", "GET /v1/platform/certificates", cert_rows(view))
    check("both certificates from Let's Encrypt's staging CA", all("STAGING" in (x.get("issuer") or "") for x in view["certificates"] if x["name"] != "serendip-agent-channel"),
          [x.get("issuer") for x in view["certificates"]])
    roots = staging_roots()
    for n in (DOMAIN, "identity." + DOMAIN):
        s = served(n, cafile=roots)
        write("staging", "https://%s/: with the staging roots alone" % n, s)
        check("%s verified with Let's Encrypt's staging roots alone" % n, s.get("verified"), s.get("why"))
        s2 = served(n, system=True)
        check("%s refused by this machine's trust store (staging isn't trusted)" % n, s2.get("verified") is False, s2.get("why", "")[:80])
    facts(staging_generation=v["generation"])


def production():
    """The same setting on Let's Encrypt production, through the API; the stored token kept."""
    v = setting()
    spec = json.loads(json.dumps(v["spec"]))
    spec["acme"]["directory"] = LE_PRODUCTION
    spec["acme"]["dns"].pop("credentials", None)
    spec["acme"]["dns"].pop("credentialsSecret", None)
    rep = api("POST", "/v1/platform/https/check", spec)
    write("production", "POST /v1/platform/https/check (production, no change made)", rep)
    t0 = time.time()
    ans = api("PUT", "/v1/platform/https", spec | {"generation": v["generation"]})
    write("production", "PUT /v1/platform/https: Let's Encrypt production, no credentials sent (the stored token kept)", ans)
    v, took = wait_ready("the setting on Let's Encrypt production", 1800)
    say("Ready on production after %.0f s" % (time.time() - t0))
    write("production", "the setting once Ready (%.0f s)" % (time.time() - t0), {"generation": v["generation"], "spec": v["spec"], "conditions": conditions(v)})
    view = certificates()
    write("production", "GET /v1/platform/certificates", cert_rows(view))
    check("both certificates from Let's Encrypt production", all("Let's Encrypt" in (x.get("issuer") or "") and "STAGING" not in x["issuer"]
                                                                  for x in view["certificates"] if x["name"] != "serendip-agent-channel"),
          [x.get("issuer") for x in view["certificates"]])
    facts(production_generation=v["generation"])
    clients()


def reissue():
    """After the fix for a directory change (0dabcd3): from serendipd's restart, the Certificates move to the production
    directory's Issuer and are issued again; the setting isn't Ready while a staging leaf is served under it."""
    t0, seen, bad, last = time.time(), [], [], None
    while time.time() - t0 < 1800:
        try:
            v = setting()
            refs = kjson("get", "certificate", "-n", "serendip-system", "serendip-console", "serendip-wildcard")
        except (Exception, SystemExit):  # serendipd restarting, or its sign-in not ready yet (503)
            time.sleep(3)
            continue
        ready = (cond(v["status"].get("conditions") or [], "Ready") or {}).get("status")
        names = sorted({i["spec"]["issuerRef"]["name"] for i in refs["items"]})
        leaves = [x.get("issuer") or "" for x in certificates()["certificates"] if x["name"] != "serendip-agent-channel"]
        staging = any("STAGING" in x for x in leaves)
        state = (ready, tuple(names), tuple(leaves))
        if state != last:
            seen.append({"after_s": round(time.time() - t0), "Ready": ready, "issuerRef": names, "leaf issuers": leaves})
            say("reissue:", seen[-1])
            last = state
        moved = names and all(n != "serendip-acme" for n in names)
        if moved and staging and ready == "True":
            bad.append(seen[-1])
        if moved and not staging and ready == "True":
            break
        time.sleep(3)
    write("production", "the reissue after serendipd's restart with the fix, each change seen (polled every 3 s)", seen)
    check("the Certificates moved to a new Issuer (named after the production directory)", last and all(n.startswith("serendip-acme-") for n in last[1]), last and last[1])
    check("both leaves issued again by Let's Encrypt production", last and all("Let's Encrypt" in x and "STAGING" not in x for x in last[2]), last and last[2])
    check("never Ready while a staging leaf was served under the new Issuer", not bad, bad)
    iss = kube("get", "issuer", "-n", "serendip-system", "-o", "custom-columns=NAME:.metadata.name,SERVER:.spec.acme.server", ok=False).stdout
    write("production", "the Issuers in serendip-system after the reissue", iss)
    check("the Issuer named before the fix is gone", not re.search(r"(?m)^serendip-acme\s", iss), iss)
    clients()


def records():
    """The check's suggested records after 2e8fff9: no pod-network address, the public address apart."""
    v = setting()
    opts = v.get("options") or {}
    write("records", "GET /v1/platform/https: the form's addresses, address names, records and public addresses",
          {k: opts.get(k) for k in ("addresses", "addressesFrom", "addressNames", "records", "publicAddresses")})
    pod = [a for a in opts.get("addresses") or [] if a.startswith("10.42.")]
    check("the pod network's address isn't offered (addresses, address names)", not pod and not any(n.startswith("10-42-") for n in opts.get("addressNames") or []),
          (opts.get("addresses"), opts.get("addressNames")))
    spec = json.loads(json.dumps(v["spec"]))
    spec["acme"]["dns"].pop("credentials", None)
    rep = api("POST", "/v1/platform/https/check", spec)
    write("records", "POST /v1/platform/https/check (no change made)", rep)
    vals = [x for r in rep.get("records") or [] if r["type"] in ("A", "AAAA") for x in r["values"]]
    pub = rep.get("publicAddresses") or []
    check("the records name the LAN and Tailscale addresses, not the pod network's", TS_ADDR in vals and "192.168.1.22" in vals and not any(x.startswith("10.42.") for x in vals), vals)
    check("the public IPv6 address is left out of the records and listed apart", pub and not any(x in vals for x in pub), (vals, pub))
    check("the check passes (the records name the Tailscale address)", rep.get("ok"), [(c["name"], c["result"]) for c in rep["checks"]])


def clients():
    """Criterion 2: the console, sign-in and an app load with no CA installed: this machine's trust store, and the L480's."""
    for n in (DOMAIN, "identity." + DOMAIN):
        s = served(n, system=True)
        write("production", "https://%s/: this machine's own trust store" % n, s)
        check("%s verified with this machine's trust store, no CA installed" % n, s.get("verified"), s.get("why"))
    for what, url in (("the console loads", "https://%s/" % DOMAIN), ("sign-in answers", "https://identity.%s/oauth2/jwks" % DOMAIN)):
        try:
            st = http("GET", url, op=opener(system=True))[0]
        except (OSError, urllib.error.URLError) as e:
            st = str(e)[:120]
        check("%s (%s), this machine's trust store" % (what, url), st == 200, st)
    host, url = app_host()
    if url:
        st, b, _ = http("GET", url, op=opener(system=True))
        check("the app loads at its https URL", st == 200, "%s %s" % (st, url))
    out = ssh("for u in https://%s/healthz https://identity.%s/oauth2/jwks %s; do curl -sS -o /dev/null -w \"%%{http_code} %%{ssl_verify_result} $u\\n\" $u; done"
              % (DOMAIN, DOMAIN, url or ""), ok=False).stdout
    write("production", "the same from the L480 (Ubuntu's CA bundle): status, verify result, URL", out)
    check("the L480's own curl verifies each name (result 0)", all(l.split()[1] == "0" for l in out.strip().splitlines()) and out.strip(), out.strip())


def deployment_id():
    if not facts().get("deployment"):
        for d in items(api("GET", "/v1/deployments")):
            eps = (d.get("status") or {}).get("endpoints") or []
            if eps:
                facts(deployment=d["metadata"]["id"], deployment_name=d["metadata"]["name"])
                break
    return facts().get("deployment")


def app_host(scheme="https"):
    d = deployment_id()
    if not d:
        return None, None
    for e in (api("GET", "/v1/deployments/" + d).get("status") or {}).get("endpoints") or []:
        u = e.get("url") or ""
        if u.startswith(scheme + "://"):
            return urllib.parse.urlsplit(u).hostname, u
    return None, None


def console_signin():
    """The console's sign-in through https://<D>, step by step, as a browser with this machine's trust store."""
    jar = cookiejar.CookieJar()
    op = opener(jar=jar, system=True)
    new = "https://identity." + DOMAIN
    steps = {}
    st, _, h = http("GET", "https://%s/auth/login?return=/applications" % DOMAIN, op=op)
    authz = h.get("Location") or ""
    q = urllib.parse.parse_qs(urllib.parse.urlsplit(authz).query)
    steps["1. GET https://D/auth/login"] = {"status": st, "to": urllib.parse.urlsplit(authz)._replace(query="").geturl(),
                                            "redirect_uri": (q.get("redirect_uri") or [None])[0], "cookies": sorted(c.name for c in jar)}
    if st != 302 or not authz.startswith(new + "/oauth2/authorize"):
        return steps, False, jar
    back = flow(new, authz, op=op)
    steps["2. ThunderID's sign-in at https://identity.D"] = {"back to": urllib.parse.urlsplit(back)._replace(query="").geturl()}
    st, _, h = http("GET", back, op=op)
    steps["3. GET the callback over TLS"] = {"status": st, "to": h.get("Location"), "Set-Cookie": [scrub(re.sub(r"=[^;]+", "=<value>", c, count=1))
                                                                                                  for c in h.get_all("Set-Cookie") or []]}
    st, b, h = http("GET", "https://%s/v1/session" % DOMAIN, op=op, headers={"X-Serendip-Csrf": "1"})
    steps["4. GET https://D/v1/session"] = {"status": st, "actor": (b or {}).get("actor") if isinstance(b, dict) else None,
                                            "method": (b or {}).get("method") if isinstance(b, dict) else None, "hsts": h.get("Strict-Transport-Security")}
    cookie = next((c for c in jar if c.name == "__Host-serendip_session"), None)
    steps["the session cookie"] = {"name": cookie.name, "secure": cookie.secure, "path": cookie.path, "domain": cookie.domain,
                                   "host-only": not cookie.domain_specified} if cookie else None
    ok = st == 200 and (b or {}).get("method") == "session" and cookie is not None and cookie.secure
    return steps, ok, jar


def thunder_clients():
    """ThunderID's CONSOLE and serendip clients' redirect URIs, read through its management API."""
    issuer = "https://identity." + DOMAIN
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = issuer + "/console"
    q = {"response_type": "code", "client_id": "CONSOLE", "redirect_uri": redirect, "scope": "openid system", "resource": "https://localhost:8090/mcp",
         "state": "s", "code_challenge": challenge, "code_challenge_method": "S256"}
    back = flow(TID, TID + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(back).query)["code"][0]
    _, tok, _ = http("POST", TID + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "CONSOLE", "code": code, "redirect_uri": redirect,
                                                     "code_verifier": verifier, "resource": "https://localhost:8090/mcp"}, form=True)
    t = secret(tok["access_token"])
    out = {}
    _, apps, _ = http("GET", TID + "/applications", token=t)
    for a in apps.get("applications", []):
        _, doc, _ = http("GET", TID + "/applications/" + a["id"], token=t)
        cfg = doc["inboundAuthConfig"][0]["config"]
        if cfg["clientId"] in ("CONSOLE", "serendip"):
            out[cfg["clientId"]] = {"redirectUris": cfg.get("redirectUris"), "postLogoutRedirectUris": cfg.get("postLogoutRedirectUris")}
    return out


def signin():
    """Criterion 5: the console, the CLI and MCP sign in through the https issuer."""
    disc = http("GET", "https://identity.%s/.well-known/openid-configuration" % DOMAIN, op=opener(system=True))[1]
    write("signin", "sign-in's discovery document (issuer, endpoints)", {k: disc.get(k) for k in ("issuer", "authorization_endpoint", "token_endpoint", "jwks_uri")})
    check("the issuer is https://identity.<D>", disc.get("issuer") == "https://identity." + DOMAIN, disc.get("issuer"))
    steps, ok, _ = console_signin()
    write("signin", "the console's sign-in through https://%s, as a browser" % DOMAIN, steps)
    check("console: signed in through the https issuer; the session cookie is __Host-, Secure, host-only, with HSTS", ok and steps["4. GET https://D/v1/session"]["hsts"],
          steps.get("the session cookie"))
    os.makedirs(CLI_DIR, exist_ok=True)
    code, out, asked = cli_login("https://" + DOMAIN)
    out = re.sub(r"(https://\S+/oauth2/authorize\?)\S+", r"\1<query>", out)
    write("signin", "serendip login --server https://%s --no-browser (exit %d, %d questions)" % (DOMAIN, code, asked), out)
    check("CLI: signed in through the https issuer, no CA given and no question to trust one (the one question is spec 021's: confirm the identity provider)",
          code == 0 and not trust_asked and "Signed in" in out and "identity provider https://identity." + DOMAIN in out, out[-200:])
    code, out = cli("https", "show")
    write("signin", "serendip https show, as signed in over https://%s (exit %d)" % (DOMAIN, code), out)
    check("CLI: a command over https://<D> works", code == 0 and DOMAIN in out, out[:120])
    roots = os.path.join(CLI_DIR, "trusted-roots.json")
    check("CLI: nothing pinned for a public CA", not os.path.exists(roots) or not json.load(open(roots)), open(roots).read()[:200] if os.path.exists(roots) else "no file")
    t = mcp_text(mcp("certificates_list", {}))
    write("signin", "MCP certificates_list through serendip mcp, as the person signed in to the CLI", t[:3000])
    check("MCP: a tool call as the person signed in over https://<D>", "serendip-console" in t and "Let's Encrypt" in t, t[:120])
    cl = thunder_clients()
    write("signin", "ThunderID's clients' redirect URIs (its management API)", cl)
    uris = json.dumps(cl)
    check("the console's addresses are registered with ThunderID by Serendip (CONSOLE and serendip clients)",
          "https://%s/auth/callback" % DOMAIN in uris, [u for c in cl.values() for u in c.get("redirectUris") or []])


def apps():
    """The app over https, http redirecting; and the client address the app sees through Envoy (RP-321)."""
    host, url = app_host()
    d = api("GET", "/v1/deployments/" + deployment_id())
    write("apps", "the Deployment %s's endpoints as Serendip reports them" % facts().get("deployment_name"), d["status"]["endpoints"])
    check("the reported URL is https", url and url.startswith("https://"), url)
    st, body, _ = http("GET", url, op=opener(system=True))
    check("the app answers at its https URL on 443 with a publicly trusted certificate", st == 200, st)
    plain = "http://%s%s" % (host, urllib.parse.urlsplit(url).path or "/")
    st2, _, h2 = http("GET", plain)
    check("http:// on port 80 redirects to it", st2 in (301, 308) and (h2.get("Location") or "").startswith("https://" + host), "%s %s" % (st2, h2.get("Location")))
    write("apps", "https: %d, served %s; http: %d Location %s" % (st, served(host, system=True)["cert"], st2, h2.get("Location")), "")
    mark = "t019-rp321-" + secrets.token_hex(4)
    http("GET", url.rstrip("/") + "/" + mark, op=opener(system=True))
    pods = kjson("get", "pods", "-A", "-l", "openchoreo.dev/component-uid")["items"]
    seen = []
    for p in pods:
        lg = kube("logs", "-n", p["metadata"]["namespace"], p["metadata"]["name"], "--tail=50", ok=False).stdout
        seen += [l for l in lg.splitlines() if mark in l]
    write("apps", "the app's access log line for one request from this desktop (over Tailscale): the address it saw, and X-Forwarded-For", seen)


def tls():
    """H2 and RP-320: the TLS each name offers; where the console's TLS port listens."""
    out = {}
    for n in (DOMAIN, "identity." + DOMAIN):
        s = served(n, system=True)
        out[n] = {"tls": s["tls"]}
        for v in ("-tls1_1", "-tls1_2", "-tls1_3"):
            r = run("openssl", "s_client", "-connect", n + ":443", "-servername", n, v, ok=False, stdin="")
            out[n][v] = "accepted" if "BEGIN CERTIFICATE" in r.stdout or "Cipher is" in r.stdout and "(NONE)" not in r.stdout else "refused"
        r = run("openssl", "s_client", "-connect", n + ":443", "-servername", n, "-groups", "X25519MLKEM768", ok=False, stdin="")
        out[n]["X25519MLKEM768"] = re.findall(r"(?:Negotiated TLS1.3 group|Server Temp Key|Peer Temp Key): [^\n]+", r.stdout + r.stderr) or (r.stderr.strip()[-200:])
    write("tls", "TLS versions and the post-quantum group, from this desktop (openssl %s)" % run("openssl", "version").stdout.strip(), out)
    ss = ssh("ss -ltnpH | grep -E ':(8443|8088|8089) '", ok=False).stdout
    write("tls", "where serendipd listens (ss on the L480)", ss)


def store_rows(sql, args=()):
    """Rows from the L480's store, read-only, through ssh."""
    code = ("import json, os, sqlite3, sys; c = sqlite3.connect('file:' + os.path.expanduser(%r) + '?mode=ro', uri=True); " % STORE +
            "print(json.dumps(c.execute(sys.argv[1], json.loads(sys.argv[2])).fetchall()))")
    return json.loads(ssh("python3 -c %s %s %s" % (shlex.quote(code), shlex.quote(sql), shlex.quote(json.dumps(list(args))))).stdout)


def audit():
    since = facts().get("t019_start", "2026-12-26T00:00:00Z")
    rows = store_rows("SELECT at, actor, interface, kind, before, after FROM audit_log WHERE kind IN ('PlatformHTTPS', 'ImportedCertificate', 'AgentChannel') "
                      "AND at >= ? ORDER BY at", (since,))
    write("audit", "audit rows for the setting and the agent channel since T019 began", [{"at": r[0], "actor": r[1], "interface": r[2], "kind": r[3],
                                                                                         "after": (r[5] or "")[:600]} for r in rows])
    ifaces = {r[2] for r in rows if r[3] == "PlatformHTTPS"}
    check("the person's change through the console and ours through the API, each audited with its interface", {"console", "http"} <= ifaces, sorted(ifaces))
    blob = json.dumps(rows) + ssh("journalctl -u serendipd --since '%s' --no-pager" % since.replace("T", " ").rstrip("Z"), ok=False).stdout
    hits = [s[:4] + "..." for s in _secrets if len(s) > 8 and s in blob]
    check("no secret (the admin's password, a token, the service key) in an audit row or serendipd's log", not hits, hits)
    meta = kube("get", "secret", "-n", "serendip-system", "serendip-acme-dns", "-o",
                "go-template={{range $k, $v := .metadata.labels}}{{$k}}={{$v}} {{end}}| keys: {{range $k, $v := .data}}{{$k}} {{end}}", ok=False).stdout
    write("audit", "the DNS token's Secret: its labels and key names (its value is never read)", meta)
    check("the DNS token is a Secret Serendip labelled as its own", "serendip" in meta.split("|")[0], meta)


def reachable(host, port):
    try:
        socket.create_connection((host, port), timeout=5).close()
        return "connected"
    except OSError as e:
        return type(e).__name__


def install():
    """Criterion 1, the machine's part: what the reinstall and install.sh left, before the wizard."""
    log = ssh("cat ~/t034/reinstall.log").stdout
    write("install", "the reinstall's log (~/t034/reinstall.sh, run as root by the person: teardown, a reboot, then install.sh)", log)
    check("the teardown passed every step and rebooted", "done: rebooting in 5 s" in log and "NOT rebooting" not in log)
    check("install.sh finished, serendipd waiting for setup", "install ended with 0" in log and "is running (notSetUp)" in log)
    out = ssh("cat /var/lib/serendip/.install; echo; systemctl is-active k3s serendipd; echo; cat /etc/serendip/serendipd.env; echo; "
              "sha256sum /usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent").stdout
    listens = sorted(set(ssh("ss -ltnH | awk '{print $4}'").stdout.split()))
    write("install", "what install.sh left: the marker, the services, the environment file, the binaries' SHA-256", out)
    write("install", "the L480's TCP listeners (ss -ltn)", listens)
    sums = dict(reversed(l.split()) for l in ssh("cat ~/t034/dist/SHA256SUMS").stdout.splitlines() if l.strip())
    for b in ("serendipd", "serendip", "serendip-agent"):
        check("/usr/local/bin/%s is the preview's" % b, "%s  /usr/local/bin/%s" % (sums.get(b + "-linux-amd64"), b) in out)
    check("the install marker names the preview, installed", "tag=preview-20261226-7cb8224" in out and "state=installed" in out)
    check("serendipd listens on 127.0.0.1:8088 alone; nothing on 80, 443 or 8443 yet",
          "127.0.0.1:8088" in listens and not [a for a in listens if a.rsplit(":", 1)[-1] in ("80", "443", "8443", "8088") and a != "127.0.0.1:8088"], listens)
    st = json.loads(ssh("curl -s http://127.0.0.1:8088/v1/setup").stdout)
    write("install", "GET /v1/setup on the L480's loopback", st)
    check("setup is awaited", st.get("state") == "notSetUp", st.get("state"))
    seen = {p: reachable(LAN_ADDR, p) for p in (80, 443, 8088, 8443)}
    write("install", "from this desktop, the L480's LAN address before setup", seen)
    check("nothing answers on the LAN address before setup", "connected" not in seen.values(), seen)
    ssh("install -d -m 0700 ~/.kube && install -m 0600 /var/lib/serendip/kubeconfig ~/.kube/config")
    write("install", "kubectl get nodes -o wide (serendipd's kubeconfig)", kube("get", "nodes", "-o", "wide").stdout)


def wizard():
    """Criterion 1: after the person's setup wizard, the console at https://<address name>/ from this desktop over the LAN."""
    global DOMAIN
    DOMAIN = LAN_NAME  # console_signin and thunder_clients read it
    s = api("GET", "/v1/setup")
    write("wizard", "GET /v1/setup, signed in: what setup chose", s)
    check("setup is done", s.get("state") == "done", s.get("state"))
    v = setting()
    write("wizard", "the HTTPS setting", {"generation": v["generation"], "spec": v["spec"], "conditions": conditions(v),
                                          "gatewayAddresses": v["status"].get("gatewayAddresses"), "gatewayDomain": v["status"].get("gatewayDomain")})
    sp = v["spec"]
    check("the setting is the LAN address's name with Serendip's CA, as the wizard chose",
          (sp.get("domainSource"), sp.get("domain"), sp.get("certificateSource")) == ("addressName", LAN_NAME, "internalCA"), sp)
    check("the setting is Ready", settled(v), conditions(v).get("Ready"))
    pub = cond(v["status"]["conditions"], "PublicDNSName")
    check("PublicDNSName says the name depends on public DNS and the address", pub.get("status") == "True" and "address changes" in pub.get("message", ""),
          pub.get("message"))
    write("wizard", "the certificates", cert_rows(certificates()))
    svc = kjson("get", "svc", "-n", "kgateway-system", "serendip-external")
    write("wizard", "the gateway's Service", {"type": svc["spec"]["type"], "externalIPs": svc["spec"].get("externalIPs"),
                                              "loadBalancer": svc.get("status", {}).get("loadBalancer")})
    check("the gateway takes connections on the LAN address", LAN_ADDR in (svc["spec"].get("externalIPs") or []) or
          LAN_ADDR in json.dumps(svc.get("status", {}).get("loadBalancer")), svc["spec"].get("externalIPs"))
    ca = internal_ca()
    der = ssl.PEM_cert_to_DER_cert(open(ca).read())
    sha256, sha1 = hashlib.sha256(der).hexdigest(), hashlib.sha1(der).hexdigest()
    store = run("certutil", "-user", "-store", "Root", "Serendip internal CA", ok=False).stdout
    write("wizard", "the internal CA (SHA-256 %s): this desktop's user trust store (certutil -user -store Root)" % sha256,
          "\n".join(l for l in store.splitlines() if re.search(r"Serial|Issuer|Subject|NotAfter|Hash|command", l)))
    check("the desktop trusts this install's CA (the person installed the one the console offered)", sha1 in re.sub(r"\s", "", store).lower(), sha1)
    addr = socket.gethostbyname(LAN_NAME)
    check("%s resolves (public DNS) to the L480's LAN address, so the desktop connects to it directly" % LAN_NAME, addr == LAN_ADDR, addr)
    for n in (LAN_NAME, "identity." + LAN_NAME):
        a = served(n, cafile=ca)
        write("wizard", "https://%s/, verified with the downloaded CA alone" % n, a)
        check("%s verified with the downloaded CA alone" % n, a.get("verified"), a.get("why"))
        b = served(n, system=True)
        write("wizard", "https://%s/, verified with this desktop's trust store" % n, b)
        check("%s verified with this desktop's trust store" % n, b.get("verified"), b.get("why"))
        r = run(r"C:\Windows\System32\curl.exe", "--ssl-no-revoke", "-sS", "-o", "NUL", "-w", "%{http_code} %{ssl_verify_result}",
                "https://%s/" % n, ok=False)
        write("wizard", "Windows' own TLS (curl.exe, Schannel, as Edge and Chrome): https://%s/ (status, verify result; exit %d)" % (n, r.returncode),
              r.stdout + r.stderr)
        check("%s: Windows' own TLS accepts it" % n, r.returncode == 0 and r.stdout.split()[:1] != ["000"], (r.stdout + r.stderr)[:160])
    st, body, h = http("GET", "https://%s/" % LAN_NAME, op=opener(system=True))
    check("the console's page loads at https://%s/ (HSTS)" % LAN_NAME, st == 200 and "<html" in str(body).lower() and h.get("Strict-Transport-Security"), st)
    st, _, h = http("GET", "http://%s/" % LAN_NAME)
    check("http://<name>/ redirects to https", st in (301, 308) and (h.get("Location") or "").startswith("https://" + LAN_NAME), (st, h.get("Location")))
    disc = http("GET", "https://identity.%s/.well-known/openid-configuration" % LAN_NAME, op=opener(system=True))[1]
    check("sign-in's issuer is https://identity.<name>", disc.get("issuer") == "https://identity." + LAN_NAME, disc.get("issuer"))
    steps, ok, _ = console_signin()
    write("wizard", "the console's sign-in through https://%s, as a browser with this desktop's trust store" % LAN_NAME, steps)
    check("the console signs in over TLS: the session cookie __Host-, Secure, host-only, with HSTS",
          ok and steps["4. GET https://D/v1/session"]["hsts"], steps.get("the session cookie"))


STAGES = {"agent": agent, "address": address, "address-after": address_after, "staging": staging, "production": production, "reissue": reissue, "records": records, "clients": clients, "signin": signin,
          "apps": apps, "tls": tls, "audit": audit, "install": install, "wizard": wizard}

if __name__ == "__main__":
    bad = [s for s in sys.argv[2:] if s not in STAGES]
    if bad or len(sys.argv) < 3:
        raise SystemExit("stages: " + " ".join(STAGES))
    if "wizard" in sys.argv[2:]:
        STORE = "/var/lib/serendip/serendip.db"
        if not os.path.exists(PASSWORD_FILE):
            raise SystemExit("write the administrator's password (the one chosen in the wizard) to " + PASSWORD_FILE)
    tunnel = any(s != "install" for s in sys.argv[2:])  # install runs before ThunderID exists
    with Tunnel() if tunnel else contextlib.nullcontext():
        if tunnel:
            password()
        for s in sys.argv[2:]:
            say("==== stage", s)
            STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
