"""Spec 034 T018, the live check on kind: criteria 2, 3, 4, 6, 7, 8, 12, 13,
15 and 16 on serendip-t034 (criterion 11, an upgraded install from before
the spec, has its own cluster: t018-upgrade.py).

    python -I t018-live.py WORKDIR STAGE...

Stages, in the order they ran (each says what it leaves the bed in):
  prep-dns    CoreDNS forwards t034.test to BIND, and BIND's NS record names
              its Service address, so cert-manager's DNS-01 check finds the
              zone's server (T003's test-only controller flags are gone)
  prep-app    a Project t018 with an nginx Component on port 80, exposed,
              and a Deployment, until it reports its URL
  prep-reader the API key t018-reader (SERENDIP_API_KEYS, WORKDIR's
              reader.env, given to serendipd at its start) as a Reader at /:
              its Owner, which a new key gets, removed
  prep-alerts a webhook receiver on 192.168.56.1:8765 (the host-only
              adapter, nothing on the LAN), a platform channel to it and a
              certificateHealth rule (every minute)
  login       criterion 15: the CLI signs in to https://t034.test, showing
              the internal CA's root once and keeping it; a second command
              and a second sign-in ask nothing
  check       criterion 4: the check, with no change made, for a name that
              doesn't resolve, a name that resolves elsewhere, a wrong DNS
              token (Cloudflare's own API refuses it) and an ACME directory
              that can't be reached; generation and certificates unchanged
  shortlife   criterion 7: both certificates with a one-hour life renewed
              every 2 minutes by cert-manager, watched for two renewals:
              when each name served the new leaf, a console session and a
              token kept, nothing restarted; then their usual life again
  acme        criteria 2, 15, 16 (CLI): the CLI's https set to an own domain
              on ACME (Pebble, RFC2136 to BIND); the console, sign-in and the
              app verified with Pebble's root alone; the CLI then refuses the
              new root; a forced renewal served without a restart
  apps        criterion 6: the app at its https URL on 443, http redirecting
              there, and its reported URL https
  status      criterion 8: the certificates through the API, the CLI and MCP
  failrenew   criterion 8: wrong DNS credentials, a forced renewal, until
              RenewalFailed, the alert and its webhook; then the right ones
  imported    criteria 3, 16 (MCP): uploads refused with their reasons and
              nothing changed; the good pair through MCP's certificate_import
              (a 10-day certificate: Expiring, the alert); the switch itself
              is the console's (t018-walk.mjs imported), then: served
  recovery    criterion 13: the uploaded pair broken in its Secret (expired,
              then another name); http://127.0.0.1:8098 still serves the API
              and the console, another machine (the L480, over Tailscale)
              can't reach it; the fix through the loopback
  remove      criterion 16: removing the upload refused while in use, then
              done with its Approval; a Reader refused every change
  domain      criterion 12: t034.test to an address name and back, timed
              with the app; certificates, URLs and sign-in registrations
              follow; signed-in people sign in once more; the change's
              answer lists what clients must update
  audit       criterion 16: the audit rows of every change (actor,
              interface, diff), and no secret in any answer, log or row

Test values (the admin's password, the TSIG secret, tokens, keys, the
reader's key) stay in WORKDIR or memory: evidence holds fingerprints,
statuses and names only, and `scrub` checks every line written. The
machine's LAN and Tailscale addresses are written as documentation ones.
"""
import base64, hashlib, json, os, re, secrets, socket, sqlite3, ssl, subprocess, sys, threading, time
import http.cookiejar as cookiejar, urllib.error, urllib.parse, urllib.request

WORK = os.path.abspath(sys.argv[1])
os.makedirs(WORK, exist_ok=True)
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.normpath(os.path.join(HERE, "..", "..", ".."))
# t018-upgrade.py reuses these helpers against another install: its state folder, log and evidence names.
PREFIX = os.environ.get("T018_PREFIX", "t018")
LOG = os.path.join(HERE, PREFIX + ("-live.txt" if PREFIX == "t018" else "-log.txt"))
DOMAIN = "t034.test"
ADDR_NAME = "192-168-56-1.sslip.io"  # the host-only adapter's address name (criterion 12)
STATE = os.environ.get("T018_STATE", r"D:\t034\state")
KC = os.path.join(STATE, "kubeconfig")
DB = os.path.join(STATE, "serendip.db")
SERVERLOG = os.path.join(STATE, "serendipd.log")
PASSWORD_FILE = os.path.join(STATE, "admin-password.txt")
API = "http://127.0.0.1:8098"
CLI = os.environ.get("T018_CLI", r"D:\t034\serendip-t018.exe")
CLI_DIR = os.path.join(WORK, "cli")
BIND = "10.96.201.39:53"
PEBBLE_DIR = "https://pebble:14000/dir"
PEBBLE_TLS_CA = r"D:\t034\t007\pebble-ca.pem"
TSIG = open(r"D:\t034\t003\tsig.secret").read().strip()
HOOK = "http://192.168.56.1:8765/t018"
PF_PORT = 18098
failures = []

# t034.test and the names under it -> 127.0.0.1 (the host's 443 -> node 30443). The address name
# resolves in public DNS to 192.168.56.1, where t018-forward.py relays to the same ports.
_gai = socket.getaddrinfo


def _ours(host):
    # Windows resolves localhost, but not the names under it outside a browser (an install without a domain uses them).
    return isinstance(host, str) and (host == DOMAIN or host.endswith("." + DOMAIN) or host.endswith(".localhost"))


socket.getaddrinfo = lambda host, *a, **k: _gai("127.0.0.1" if _ours(host) else host, *a, **k)

# ---- evidence ---------------------------------------------------------------
_secrets = [TSIG]


def secret(v):
    if v and len(v) >= 6:
        _secrets.append(v)
    return v


if os.path.exists(PASSWORD_FILE):
    secret(open(PASSWORD_FILE).read().strip())

_masks = []


def _addresses():
    out = subprocess.run(["ipconfig"], capture_output=True, text=True, errors="replace").stdout
    n = 10
    for a in re.findall(r"IPv4 Address[ .]*: ([0-9.]+)", out):
        if a.startswith(("100.", "192.168.1.")):  # Tailscale's and the LAN's; 192.168.56.1 is VirtualBox's default
            _masks.append((a, "192.0.2.%d" % n))
            _masks.append((a.replace(".", "-"), "192-0-2-%d" % n))
            n += 1
    for i, a in enumerate(re.findall(r"(?<!Link-local )IPv6 Address[ .]*: ([0-9a-fA-F:]+)", out), 1):  # Tailscale's, an ISP's
        _masks.append((a.lower(), "2001:db8::%x" % i))


_addresses()


def scrub(text):
    text = str(text)
    for s in _secrets:
        if s and s in text:
            text = text.replace(s, "<secret>")
    for a, d in _masks:
        text = re.sub(r"(?<![0-9a-fA-F:])%s(?![0-9a-fA-F])" % re.escape(a), d, text, flags=re.I)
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
    path = os.path.join(HERE, "%s-%s.txt" % (PREFIX, name))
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


def keep(name, value=None):
    """A test value kept in WORKDIR only."""
    path = os.path.join(WORK, name)
    if value is not None:
        with open(path, "w", newline="\n") as f:
            f.write(value)
    return secret(open(path).read().strip()) if os.path.exists(path) else None


# ---- processes and the cluster ----------------------------------------------
def run(*args, ok=True, stdin=None, env=None, timeout=300):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", errors="replace", input=stdin, env=env, timeout=timeout)
    if ok and r.returncode != 0:
        raise SystemExit("%s: exit %d: %s" % (" ".join(args[:4]), r.returncode, scrub((r.stderr or r.stdout)[-800:])))
    return r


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


def kube(*args, ok=True, stdin=None):
    return run("kubectl", "--kubeconfig", KC, *args, ok=ok, stdin=stdin)


def kjson(*args):
    return json.loads(kube(*args, "-o", "json").stdout)


def secret_data(name, ns="serendip-system"):
    r = kube("get", "secret", "-n", ns, name, "-o", "json", ok=False)
    return {k: base64.b64decode(v) for k, v in json.loads(r.stdout).get("data", {}).items()} if r.returncode == 0 else {}


def der_sha256(pem):
    m = re.search(rb"-----BEGIN CERTIFICATE-----(.+?)-----END CERTIFICATE-----", pem, re.S)
    return hashlib.sha256(base64.b64decode(b"".join(m.group(1).split()))).hexdigest() if m else None


def cert_info(pem):
    p = subprocess.run(["openssl", "x509", "-noout", "-subject", "-issuer", "-startdate", "-enddate", "-ext", "subjectAltName", "-nameopt", "RFC2253"],
                       input=pem, capture_output=True)
    return " | ".join(l.strip() for l in p.stdout.decode().splitlines() if l.strip() and "Subject Alternative Name" not in l)


def serendipd_pid():
    out = run("tasklist", "/FI", "IMAGENAME eq serendipd-t018*", "/FO", "CSV", "/NH", ok=False).stdout
    m = re.search(r'"serendipd-t018[a-z]?\.exe","(\d+)"', out)
    return int(m.group(1)) if m else None


def pods_started(ns, selector=None):
    """name -> (container start times, restart counts) for a namespace's pods."""
    args = ["get", "pods", "-n", ns] + (["-l", selector] if selector else [])
    out = {}
    for p in kjson(*args)["items"]:
        cs = p.get("status", {}).get("containerStatuses") or []
        out[p["metadata"]["name"]] = [(c["name"], (c.get("state", {}).get("running") or {}).get("startedAt"), c.get("restartCount")) for c in cs]
    return out


# ---- HTTP -----------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def opener(cafile=None, cadata=None, jar=None):
    hs = [NoRedirect]
    if cafile or cadata:
        hs.append(urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=cafile, cadata=cadata)))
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


class Forward:
    """A port-forward to ThunderID: sign-in whatever the gateway serves (the token's issuer is ThunderID's publicUrl)."""

    def __enter__(self):
        self.p = subprocess.Popen(["kubectl", "--kubeconfig", KC, "port-forward", "-n", "serendip-identity", "svc/thunderid-service", "%d:8090" % PF_PORT],
                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        until("the port-forward", lambda: "Forwarding" in (self.p.stdout.readline() or ""), 30, 0)
        return "http://127.0.0.1:%d" % PF_PORT

    def __exit__(self, *a):
        self.p.terminate()


def flow(base, authorize_url, op=None, user="admin"):
    """ThunderID's sign-in steps from an authorize URL; answers the redirect back (with the code)."""
    st, _, h = http("GET", authorize_url, op=op)
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    if "executionId" not in loc:
        raise SystemExit("authorize answered %d, no executionId" % st)
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex}, op=op)
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                        "inputs": {"username": user, "password": open(PASSWORD_FILE).read().strip()}}, op=op)
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth}, op=op)
    return cb["redirect_uri"]


def sign_in(base, op=None):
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
    with Forward() as base:
        t = sign_in(base)
    _TOKEN[:] = [t]
    return t


def api(method, path, body=None, want=2, tok=None):
    st, b, _ = http(method, API + path, body, token=tok or token())
    if want is not None and st // 100 != want:
        raise SystemExit("%s %s: %s %s" % (method, path, st, scrub(str(b)[:600])))
    return b


def items(b):
    """A list's entries, whether answered bare or as {"items": [...]}."""
    return b if isinstance(b, list) else (b or {}).get("items") or []


def reader():
    return keep("reader.key")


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
    v = until(what, lambda: (lambda v: v if settled(v) else None)(setting()), limit, 3)
    return v, round(time.time() - t0, 1)


def conditions(v):
    return {c["type"]: "%s %s" % (c["status"], c.get("reason", "")) for c in v["status"].get("conditions") or []}


def certificates():
    return api("GET", "/v1/platform/certificates")


def cert_rows(view):
    return [{k: c.get(k) for k in ("name", "dnsNames", "ipAddresses", "source", "issuer", "sha256", "notBefore", "notAfter", "renewalTime")} |
            {"conditions": {x["type"]: "%s %s" % (x["status"], x.get("reason", "")) for x in c.get("conditions") or []}} for c in view["certificates"]]


# ---- TLS as a client ------------------------------------------------------------------
def served(name, cafile=None, cadata=None, port=443):
    """name:port's leaf: (its SHA-256, issuer and dates, chain length) and whether it verified against the CA given alone."""
    raw = ssl.create_default_context()
    raw.check_hostname, raw.verify_mode = False, ssl.CERT_NONE
    with socket.create_connection((name, port), timeout=15) as s, raw.wrap_socket(s, server_hostname=name) as t:
        der = t.getpeercert(binary_form=True)
    info = cert_info(ssl.DER_cert_to_PEM_cert(der).encode())
    verified, why = None, ""
    if cafile or cadata:
        ctx = ssl.create_default_context(cafile=cafile, cadata=cadata)  # that CA alone: the machine's roots aren't loaded
        try:
            with socket.create_connection((name, port), timeout=15) as s, ctx.wrap_socket(s, server_hostname=name):
                verified = True
        except ssl.SSLError as e:
            verified, why = False, str(e)
    return {"sha256": hashlib.sha256(der).hexdigest(), "cert": info, "verified": verified, "why": why}


def internal_ca():
    path = os.path.join(WORK, "internal-ca.pem")
    if not os.path.exists(path):
        st, b, _ = http("GET", API + "/v1/platform/https/ca")
        with open(path, "w", newline="\n") as f:
            f.write(b["certificate"])
    return path


def pebble_root():
    """Pebble's current issuing root (it makes a new one at each start), from its management port."""
    path = os.path.join(WORK, "pebble-root.pem")
    p = subprocess.Popen(["kubectl", "--kubeconfig", KC, "port-forward", "-n", "cert-manager", "svc/pebble", "15000:15000"],
                         stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    try:
        until("pebble's port-forward", lambda: "Forwarding" in (p.stdout.readline() or ""), 30, 0)
        ctx = ssl.create_default_context(cafile=PEBBLE_TLS_CA)
        pem = urllib.request.urlopen(urllib.request.Request("https://localhost:15000/roots/0"), context=ctx, timeout=15).read()
    finally:
        p.terminate()
    with open(path, "wb") as f:
        f.write(pem)
    return path


# ---- the CLI and MCP ---------------------------------------------------------------------
def cli_env(**over):
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env["SERENDIP_CONFIG_DIR"] = CLI_DIR
    env.update(over)
    return env


def cli(*args, env=None, stdin=None):
    r = subprocess.run([CLI, *args], capture_output=True, text=True, encoding="utf-8", errors="replace", env=env or cli_env(), input=stdin or "", timeout=120)
    return r.returncode, (r.stdout + r.stderr).strip()


def loopback_env():
    """The CLI against the plain loopback listener with the admin's token (no TLS in the way)."""
    return cli_env(SERENDIP_SERVER=API, SERENDIP_TOKEN=token())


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

    def wait(self, pattern, limit=60):
        return until("the CLI to say %r" % pattern, lambda: re.search(pattern, self.text()), limit, 0.2)

    def type(self, line):
        self.p.stdin.write((line + "\n").encode())
        self.p.stdin.flush()

    def end(self, limit=60):
        self.p.wait(limit)
        time.sleep(0.3)
        return self.p.returncode, self.text()


def cli_login(server, cacert=None, extra=()):
    """serendip login --no-browser, answering its questions; the browser's part is ThunderID's flow over TLS."""
    s = Interactive("login", "--server", server, "--no-browser", *extra)
    op = opener(cafile=cacert) if cacert else None
    answered = 0
    while True:
        # \Z, not $: $ also matches before a final newline, so an answered question would match again.
        m = until("a question or the sign-in link", lambda: (s.text().count("[y/N]:") > answered and s.text().rstrip().endswith("[y/N]:")) or
                  re.search(r"Paste that whole address here: \Z|Signed in|serendip: .*", s.text()), 60, 0.2)
        t = s.text()
        if t.count("[y/N]:") > answered and t.rstrip().endswith("[y/N]:"):
            answered += 1
            s.type("y")
            continue
        if "Paste that whole address here:" in t:
            url = re.search(r"(https://\S+/oauth2/authorize\?\S+)", t).group(1)
            base = "https://" + urllib.parse.urlsplit(url).netloc
            s.type(flow(base, url, op=op))
            return s.end()
        return s.end()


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
        send({"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "t018", "version": "1"}}})
        recv(1)
        send({"jsonrpc": "2.0", "method": "notifications/initialized"})
        send({"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": {"name": tool, "arguments": args}})
        return recv(2)
    finally:
        p.stdin.close()
        p.terminate()


def mcp_text(r):
    return "\n".join(c.get("text", "") for c in (r.get("result") or {}).get("content") or [])


# ---- certificates of our own (criterion 3) -------------------------------------------------
OWN = os.path.join(WORK, "own")


def openssl(*args, stdin=None):
    return run("openssl", *args, stdin=stdin)


def own_ca():
    os.makedirs(OWN, exist_ok=True)
    ca, key = os.path.join(OWN, "ca.pem"), os.path.join(OWN, "ca.key")
    if not os.path.exists(ca):
        openssl("req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-keyout", key, "-out", ca, "-days", "30",
                "-subj", "/CN=T018 test CA", "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign")
    return ca, key


def own_leaf(name, names, days=None, start=None, end=None):
    """A leaf from our CA: name.pem is the leaf then the CA (as an upload carries its chain), name.key its key."""
    ca, cakey = own_ca()
    leaf, key, csr = (os.path.join(OWN, name + ext) for ext in (".leaf.pem", ".key", ".csr"))
    openssl("req", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-keyout", key, "-out", csr, "-subj", "/CN=" + names[0])
    ext = os.path.join(OWN, name + ".ext")
    with open(ext, "w", newline="\n") as f:
        f.write("subjectAltName=" + ",".join("DNS:" + n for n in names) + "\nextendedKeyUsage=serverAuth\nbasicConstraints=CA:FALSE\n")
    if days:
        openssl("x509", "-req", "-in", csr, "-CA", ca, "-CAkey", cakey, "-CAcreateserial", "-out", leaf, "-days", str(days), "-extfile", ext)
    else:  # dates of our choosing (an expired one): openssl ca, which takes them
        db = os.path.join(OWN, "index.txt")
        open(db, "a").close()
        cnf = os.path.join(OWN, "ca.cnf")
        with open(cnf, "w", newline="\n") as f:
            f.write("[ca]\ndefault_ca=t018\n[t018]\ndatabase=%s\nnew_certs_dir=%s\nserial=%s\npolicy=any\ndefault_md=sha256\nunique_subject=no\ncopy_extensions=none\n[any]\ncommonName=supplied\n"
                    % (db.replace("\\", "/"), OWN.replace("\\", "/"), os.path.join(OWN, "ca.srl").replace("\\", "/")))
        if not os.path.exists(os.path.join(OWN, "ca.srl")):
            with open(os.path.join(OWN, "ca.srl"), "w") as f:
                f.write("1000\n")
        openssl("ca", "-batch", "-config", cnf, "-cert", ca, "-keyfile", cakey, "-in", csr, "-out", leaf, "-startdate", start, "-enddate", end,
                "-extfile", ext, "-notext")
    full = os.path.join(OWN, name + ".pem")
    with open(full, "wb") as f:
        f.write(open(leaf, "rb").read() + open(ca, "rb").read())
    return full, key


# ---- stages --------------------------------------------------------------------------------
def prep_dns():
    cf = kube("get", "cm", "-n", "kube-system", "coredns", "-o", "jsonpath={.data.Corefile}").stdout
    if "t034.test:53" not in cf:
        block = "t034.test:53 {\n    errors\n    cache 30\n    forward . %s\n}\n" % BIND
        kube("patch", "cm", "-n", "kube-system", "coredns", "--type", "merge", "-p", json.dumps({"data": {"Corefile": block + cf}}))
        say("CoreDNS: t034.test forwarded to BIND", BIND)
    zone = kube("get", "cm", "-n", "t034-dns", "bind", "-o", "jsonpath={.data.t034\\.test\\.zone}").stdout
    if "ns IN A 127.0.0.1" in zone:
        new = zone.replace("ns IN A 127.0.0.1", "ns IN A " + BIND.split(":")[0]).replace("admin.t034.test. 1 ", "admin.t034.test. 2 ")
        kube("patch", "cm", "-n", "t034-dns", "bind", "--type", "merge", "-p", json.dumps({"data": {"t034.test.zone": new}}))
        kube("rollout", "restart", "deploy/bind", "-n", "t034-dns")
        kube("rollout", "status", "deploy/bind", "-n", "t034-dns", "--timeout=120s")
        say("BIND: ns.t034.test is its Service address now")
    dig = lambda *q: kube("exec", "-n", "t034-dns", "deploy/bind", "--", "dig", "+short", "@10.96.0.10", *q, ok=False).stdout.strip()
    soa = until("CoreDNS to answer for t034.test", lambda: dig("t034.test", "SOA"), 120, 5)
    write("dns", "the cluster's DNS for t034.test, asked of CoreDNS (10.96.0.10) from BIND's pod",
          "SOA: %s\nns.t034.test A: %s\nt034.test A: %s\n\nCorefile's first block:\n%s" % (soa, dig("ns.t034.test", "A"), dig("t034.test", "A"),
                                                                                    kube("get", "cm", "-n", "kube-system", "coredns", "-o", "jsonpath={.data.Corefile}").stdout.split("}")[0] + "}"))


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return api("POST", "/v1/" + kind, {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def deployment():
    return api("GET", "/v1/deployments/" + facts()["deployment"])


def app_host(scheme="https"):
    eps = deployment().get("status", {}).get("endpoints") or []
    for e in eps:
        u = e.get("url") or ""
        if u.startswith(scheme + "://"):
            return urllib.parse.urlsplit(u).hostname, u
    return None, None


def prep_app():
    if not facts().get("deployment"):
        proj = create("projects", "t018")
        env = create("environments", "dev", ("Project", proj))
        app = create("applications", "web", ("Project", proj))
        comp = create("components", "hello", ("Application", app), {"image": "nginx:1.27-alpine", "ports": [{"name": "http", "port": 80, "expose": True}]})
        dep = create("deployments", "hello-dev", ("Environment", env),
                     {"component": comp, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
        facts(project=proj, environment=env, application=app, component=comp, deployment=dep)
    t0 = time.time()
    d = until("the Deployment to report its URL", lambda: (lambda d: d if cond(d.get("status", {}).get("conditions")).get("status") == "True"
                                                           and d["status"].get("endpoints") else None)(deployment()), 900, 5)
    write("app", "the Deployment hello-dev (Project t018), Ready after %.0f s: its endpoints" % (time.time() - t0), d["status"]["endpoints"])


def prep_reader():
    """Run after serendipd started with reader.env's SERENDIP_API_KEYS: the key is then an Owner at /, made a Reader."""
    owner, rdr = "0190d1c0-0000-7000-8000-000000000001", "0190d1c0-0000-7000-8000-000000000003"
    st, b, _ = http("GET", API + "/v1/platform/https", token=reader())
    if st != 200:
        raise SystemExit("the reader's key isn't taken (%d): start serendipd with WORKDIR's reader.env" % st)
    mine = [a for a in items(api("GET", "/v1/authorization/roleAssignments")) if a["spec"]["principal"] == {"type": "apiKey", "id": "t018-reader"}]
    if not any(a["spec"]["roleDefinitionId"] == rdr for a in mine):
        api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": "t018-reader"}, "spec": {
            "principal": {"type": "apiKey", "id": "t018-reader"}, "roleDefinitionId": rdr, "scope": {}, "description": "spec 034 T018: a Reader at /"}})
    for a in mine:
        if a["spec"]["roleDefinitionId"] == owner:
            api("DELETE", "/v1/authorization/roleAssignments/" + a["metadata"]["id"])
    left = [a["spec"]["roleDefinitionId"] for a in items(api("GET", "/v1/authorization/roleAssignments")) if a["spec"]["principal"]["id"] == "t018-reader"]
    check("t018-reader holds Reader at / only", left == [rdr], left)


def prep_alerts():
    log = os.path.join(WORK, "webhook.log")
    try:
        urllib.request.urlopen(urllib.request.Request(HOOK, data=b"{}", method="POST"), timeout=3)
    except OSError:
        recv = os.path.join(WORK, "recv.py")
        with open(recv, "w", newline="\n") as f:
            f.write("import http.server, sys, datetime\nLOG = sys.argv[1]\nclass H(http.server.BaseHTTPRequestHandler):\n"
                    "    def do_POST(self):\n        body = self.rfile.read(int(self.headers.get('Content-Length', 0)))\n"
                    "        with open(LOG, 'a', encoding='utf-8') as f:\n"
                    "            f.write(datetime.datetime.now(datetime.timezone.utc).isoformat() + ' ' + self.path + ' ' + body.decode('utf-8', 'replace') + '\\n')\n"
                    "        self.send_response(200); self.end_headers(); self.wfile.write(b'ok')\n    def log_message(self, *a): pass\n"
                    "http.server.ThreadingHTTPServer(('192.168.56.1', 8765), H).serve_forever()\n")
        subprocess.Popen([sys.executable, "-I", recv, log], creationflags=0x00000008 | 0x00000200, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)  # detached
        time.sleep(2)
        say("the webhook receiver runs on", HOOK)
    f = facts()
    if not f.get("channel"):
        ch = api("POST", "/v1/notificationchannels", {"metadata": {"name": "t018-hook"}, "spec": {
            "type": "webhook", "webhook": {"url": HOOK},
            "allowPrivateDestination": {"reason": "spec 034 T018: a receiver on the desktop's host-only adapter"},
            "allowPlainHTTP": {"reason": "spec 034 T018: a test receiver"}}})["metadata"]["id"]
        facts(channel=ch)
    if not facts().get("rule"):
        rule = api("POST", "/v1/alertrules", {"metadata": {"name": "t018-certificates"}, "spec": {
            "condition": {"type": "certificateHealth", "certificateHealth": {}}, "severity": "warning",
            "summary": "A platform certificate isn't healthy", "channelIds": [facts()["channel"]], "intervalMinutes": 1}})["metadata"]["id"]
        facts(rule=rule)
    write("alerts", "the channel and the rule", {"channel": api("GET", "/v1/notificationchannels/" + facts()["channel"])["spec"],
                                                  "rule": api("GET", "/v1/alertrules/" + facts()["rule"])["spec"]})


def login():
    ca = internal_ca()
    fp = der_sha256(open(ca, "rb").read())
    code, out = cli_login("https://" + DOMAIN, cacert=ca)
    out = re.sub(r"(https://\S+/oauth2/authorize\?)\S+", r"\1<query>", out)
    write("cli", "serendip login --server https://t034.test --no-browser, first time (exit %d)" % code, out)
    check("login shows the internal CA's root SHA-256 once and keeps it", code == 0 and out.count("doesn't trust") == 1 and "SHA-256 " + fp + "\n" in out and "Trusted the root SHA-256 " + fp in out)
    roots = json.load(open(os.path.join(CLI_DIR, "trusted-roots.json")))
    write("cli", "trusted-roots.json, as kept", json.dumps(roots, indent=1)[:600])
    code, out2 = cli("https", "show", env=cli_env())
    check("a command afterwards asks nothing and verifies", code == 0 and '"domain": "t034.test"' in out2, out2[:120])
    code, out3 = cli_login("https://" + DOMAIN, cacert=ca)
    out3 = re.sub(r"(https://\S+/oauth2/authorize\?)\S+", r"\1<query>", out3)
    write("cli", "serendip login again (exit %d)" % code, out3)
    check("a second sign-in shows no root", code == 0 and fp not in out3 and "doesn't trust" not in out3)
    code, help_ = cli("--help")
    flags = sorted(set(re.findall(r"--[a-z0-9-]+", help_)))
    write("cli", "every flag in serendip --help (none turns verification off; --insecure is plain http to another machine)", " ".join(flags))
    src = run("git", "-C", REPO, "grep", "-n", "InsecureSkipVerify", "--", "cmd/serendip", ":!*_test.go", ok=False).stdout.strip()
    check("the CLI has no InsecureSkipVerify", src == "", src)


def body_of(spec, gen=None):
    b = dict(spec)
    if gen is not None:
        b["generation"] = gen
    return b


def do_check(b):
    return api("POST", "/v1/platform/https/check", b)


def check_stage():
    before = setting()
    certs = certificates()
    cases = {
        "a name that doesn't resolve": {"domainSource": "ownDomain", "domain": "t018-norecord.test", "certificateSource": "internalCA"},
        "a name that resolves elsewhere (t034.test is 127.0.0.1 here)": {"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"},
        "a wrong DNS token (Cloudflare)": {"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "acme", "acme": {
            "directory": "https://acme-staging-v02.api.letsencrypt.org/directory", "email": "t018@t034.test",
            "dns": {"provider": "cloudflare", "credentials": {"apiToken": secret(secrets.token_urlsafe(30)[:40])}}}},  # a token's shape, no account's
        "an ACME directory that can't be reached": {"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "acme", "acme": {
            "directory": "https://acme.t018.invalid/directory", "email": "t018@t034.test",
            "dns": {"provider": "rfc2136", "settings": {"nameserver": BIND, "tsigKeyName": "t034-key", "tsigAlgorithm": "HMACSHA256"},
                    "credentials": {"tsigSecret": TSIG}}}},
    }
    for what, b in cases.items():
        r = do_check(b)
        write("check", what, {"ok": r.get("ok"), "checks": [{k: c.get(k) for k in ("name", "target", "result", "message")} for c in r["checks"]]})
        failed = [c for c in r["checks"] if c["result"] == "Failed"]
        check("check: %s is reported" % what, not r["ok"] and failed, "; ".join("%s %s" % (c["name"], c["target"]) for c in failed))
    after = setting()
    check("the checks changed nothing (generation, spec, certificates)", after["generation"] == before["generation"] and after["spec"] == before["spec"]
          and [c["sha256"] for c in certificates()["certificates"]] == [c["sha256"] for c in certs["certificates"]], after["generation"])


def console_session(cafile):
    """The console's sign-in over TLS as a browser does (t012-live's steps); answers the opener holding the session cookie."""
    jar = cookiejar.CookieJar()
    op = opener(cafile=cafile, jar=jar)
    st, _, h = http("GET", "https://%s/auth/login?return=/" % DOMAIN, op=op)
    back = flow("https://identity." + DOMAIN, h["Location"], op=op)
    http("GET", back, op=op)
    st, b, _ = http("GET", "https://%s/v1/session" % DOMAIN, op=op, headers={"X-Serendip-Csrf": "1"})
    if st != 200:
        raise SystemExit("the console's sign-in over TLS: /v1/session %d" % st)
    return op


def session_ok(op):
    try:
        st, b, _ = http("GET", "https://%s/v1/session" % DOMAIN, op=op, headers={"X-Serendip-Csrf": "1"}, timeout=15)
        return st == 200 and isinstance(b, dict) and b.get("method") == "session"
    except OSError:
        return False


def force_renew(name):
    """An issuance now, as cmctl renew asks for one: the Issuing condition, ManuallyTriggered, for the Certificate's
    generation (as cmctl stamps it; a condition about an older generation is ignored), the other conditions kept."""
    c = kjson("get", "certificate", "-n", "serendip-system", name)
    conds = [x for x in c.get("status", {}).get("conditions") or [] if x.get("type") != "Issuing"]
    conds.append({"type": "Issuing", "status": "True", "reason": "ManuallyTriggered", "message": "spec 034 T018",
                  "observedGeneration": c["metadata"]["generation"], "lastTransitionTime": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime())})
    kube("patch", "certificate", "-n", "serendip-system", name, "--subresource", "status", "--type", "merge", "-p", json.dumps({"status": {"conditions": conds}}))


def leaves(names):
    return {n: der_sha256(secret_data(n).get("tls.crt", b"")) for n in names}


def watch_renewals(names, cafile, rounds, limit, extra_check=None, before=None):
    """Polls the Secrets and what each name serves; answers, per renewal of each Secret, when each name served the new leaf.
    before: the leaves as they were before a renewal was forced (else as they are now)."""
    hosts = {"serendip-console": [DOMAIN], "serendip-wildcard": ["identity." + DOMAIN] + ([app_host()[0]] if app_host()[0] else [])}
    seen = dict(before) if before else leaves(names)
    out, t0 = [], time.time()
    pending = {}  # (secret, sha) -> {when changed, hosts left}
    counts = {n: 0 for n in names}
    while time.time() - t0 < limit and (pending or min(counts.values()) < rounds):
        now = time.time()
        for n in names:
            sha = der_sha256(secret_data(n).get("tls.crt", b""))
            if sha and sha != seen[n]:
                seen[n] = sha
                counts[n] += 1
                pending[(n, sha)] = {"secret": n, "leaf": sha[:16], "changed": time.strftime("%H:%M:%S"), "t": now, "served": {}}
        for key, p in list(pending.items()):
            for h in hosts[key[0]]:
                if h in p["served"]:
                    continue
                try:
                    if served(h, cafile=cafile)["sha256"] == key[1]:
                        p["served"][h] = round(time.time() - p["t"], 1)
                except OSError:
                    pass
            if len(p["served"]) == len(hosts[key[0]]):
                out.append({k: v for k, v in p.items() if k != "t"})
                say("renewal of", key[0], "served by every name:", p["served"])
                del pending[key]
                if extra_check:
                    extra_check()
        time.sleep(1)
    return out, counts, pending


def shortlife():
    ca = internal_ca()
    names = ["serendip-console", "serendip-wildcard"]
    op = console_session(ca)
    tok = token()
    pid, envoy, idp = serendipd_pid(), pods_started("kgateway-system"), pods_started("serendip-identity")
    patch = json.dumps({"apiVersion": "cert-manager.io/v1", "kind": "Certificate", "spec": {"duration": "1h", "renewBefore": "58m"}})
    for n in names:
        kube("patch", "certificate", "-n", "serendip-system", n, "--type", "merge", "--field-manager", "t018", "-p", patch)
    write("renew", "short life: duration 1h, renewBefore 58m on both (field manager t018); one issuance forced, so the leaf has the short life "
          "and cert-manager renews each every ~2 minutes after it", {n: kjson("get", "certificate", "-n", "serendip-system", n)["spec"] for n in names})
    kept = []
    for n in names:
        force_renew(n)

    def sessions():
        kept.append({"console session": session_ok(op), "token": http("GET", API + "/v1/platform/https", token=tok)[0] == 200})

    got, counts, pending = watch_renewals(names, ca, 3, 900, sessions)
    write("renew", "each renewal: when its Secret changed, and how long until each name served the new leaf (s)", got)
    check("every renewal was served by every name within the bound (60 s)", got and not pending and all(max(r["served"].values()) <= 60 for r in got),
          "%s; pending %s" % (counts, list(pending)))
    check("the console session and the token held through every renewal", kept and all(all(k.values()) for k in kept), kept[-3:])
    check("nothing restarted (serendipd, the gateway's proxy, sign-in)", serendipd_pid() == pid and pods_started("kgateway-system") == envoy
          and pods_started("serendip-identity") == idp, pid)
    # Their usual life again: the field manager's fields removed.
    for n in names:
        kube("patch", "certificate", "-n", "serendip-system", n, "--type", "json", "-p", json.dumps([{"op": "remove", "path": "/spec/duration"},
                                                                                                    {"op": "remove", "path": "/spec/renewBefore"}]))
    for n in names:
        force_renew(n)
    until("90-day leaves again", lambda: all((lambda c: c and c.get("notAfter") and c["notAfter"] > time.strftime("%Y-%m-%dT", time.gmtime(time.time() + 30 * 86400)))(
        next((c for c in certificates()["certificates"] if c["name"] == n), None)) for n in names), 300, 5)
    write("renew", "after the short life: the fields removed and one issuance forced, the usual life again", cert_rows(certificates()))


def acme_body(gen, tsig=None):
    return body_of({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "acme", "acme": {
        "directory": PEBBLE_DIR, "email": "t018@t034.test",
        "dns": {"provider": "rfc2136", "settings": {"nameserver": BIND, "tsigKeyName": "t034-key", "tsigAlgorithm": "HMACSHA256"},
                "credentials": {"tsigSecret": tsig or TSIG}}}}, gen)


def acme():
    v = setting()
    spec = os.path.join(WORK, "acme.json")
    with open(spec, "w", newline="\n") as f:
        json.dump(acme_body(v["generation"]), f)
    t0 = time.time()
    code, out = cli("https", "set", "--spec", "@" + spec, env=cli_env())
    write("acme", "serendip https set --spec @acme.json (as signed in, over https://t034.test; exit %d)" % code, out)
    if code != 0 and "a Secret named serendip-acme-dns" in out:
        # T003 made the bed's DNS credentials by hand (no Serendip label): the change is refused
        # (409, core's words) and the Secret is left alone. T018 found this answered 500 before.
        check("a Secret Serendip didn't store, in the way: refused, saying which and what to do, not a 500",
              "already exists" in out and "remove it, then send the change again" in out and "internal error" not in out, out[:300])
        kube("delete", "secret", "-n", "serendip-system", "serendip-acme-dns")
        write("acme", "T003's hand-made Secret removed (kubectl delete secret serendip-acme-dns); the same change again", "")
        with open(spec, "w", newline="\n") as f:
            json.dump(acme_body(setting()["generation"]), f)
        t0 = time.time()
        code, out = cli("https", "set", "--spec", "@" + spec, env=cli_env())
        write("acme", "serendip https set --spec @acme.json, again (exit %d)" % code, out)
    if not check("the CLI's change was taken", code == 0, out[:200]):
        raise SystemExit("the change wasn't taken: the rest of the stage would test the old setting")
    v, took = wait_ready("the setting on ACME", 900)
    say("Ready on ACME after %.0f s (from the CLI's change)" % (time.time() - t0))
    write("acme", "the setting once Ready (%.0f s after the change)" % (time.time() - t0), {"generation": v["generation"], "spec": v["spec"], "conditions": conditions(v)})
    acme_after()


def acme_after():
    """What the ACME setting serves, the CLI's refusal of the new root, and a forced renewal (resumable)."""
    rows = cert_rows(certificates())
    write("acme", "the certificates", rows)
    root = pebble_root()
    acme_rows = [r for r in rows if r["source"] == "acme"]
    check("the served certificates come from Pebble (issuer named)", len(acme_rows) == 2 and all("Pebble" in (r.get("issuer") or "") for r in acme_rows),
          [(r["name"], r["source"], r.get("issuer")) for r in rows])
    host, url = app_host()
    out = {}
    for name in (DOMAIN, "identity." + DOMAIN, host):
        s = served(name, cafile=root)
        out[name] = s
        check("%s verifies with Pebble's root alone (no internal CA)" % name, s["verified"], s["why"] or s["cert"])
    write("acme", "what each name serves, verified with Pebble's root alone (the client holds no other CA)", out)
    r1, _, _ = http("GET", "https://%s/healthz" % DOMAIN, op=opener(cafile=root))
    r2, _, _ = http("GET", "https://identity.%s/.well-known/openid-configuration" % DOMAIN, op=opener(cafile=root))
    r3, _, _ = http("GET", url, op=opener(cafile=root))
    check("the console, sign-in and the app load over it", (r1, r2, r3) == (200, 200, 200), (r1, r2, r3))
    code, out = cli("https", "show", env=cli_env())
    write("cli", "serendip https show after the console moved to Pebble's certificate (exit %d)" % code, out)
    check("criterion 15: the CLI refuses the new root, saying so", code != 0 and "root" in out.lower(), out[:200])
    acme_renew()


def acme_renew():
    """A forced renewal from the ACME CA (as cmctl renew does), served without a restart."""
    root = pebble_root()
    pid, envoy = serendipd_pid(), pods_started("kgateway-system")
    names = ["serendip-console", "serendip-wildcard"]
    before = leaves(names)
    for n in names:
        force_renew(n)
    got, counts, pending = watch_renewals(names, root, 1, 600, before=before)
    write("renew", "a forced renewal from Pebble: when each name served the new leaf (s; counted from when the test saw the Secret change)", got)
    check("the forced renewal from ACME was served by every name within 60 s",
          all(counts[n] >= 1 for n in names) and not pending and all(max(r["served"].values()) <= 60 for r in got), counts)
    check("nothing restarted for it", serendipd_pid() == pid and pods_started("kgateway-system") == envoy)


def apps():
    root = os.path.join(WORK, "pebble-root.pem")
    host, url = app_host()
    d = deployment()
    write("apps", "the Deployment's endpoints as Serendip reports them", d["status"]["endpoints"])
    check("the reported URL is https", url and url.startswith("https://"), url)
    st, body, h = http("GET", url, op=opener(cafile=root))
    check("the app answers at its https URL on 443 with a valid certificate", st == 200 and "nginx" in str(body).lower(), st)
    plain = "http://%s%s" % (host, urllib.parse.urlsplit(url).path or "/")
    st2, _, h2 = http("GET", plain)
    check("http:// on port 80 redirects to it", st2 in (301, 308) and (h2.get("Location") or "").startswith("https://" + host), "%s %s" % (st2, h2.get("Location")))
    routes = kjson("get", "httproute", "-A", "-l", "openchoreo.dev/endpoint-visibility=external")["items"]
    write("apps", "https://%s: %d, served %s; http://%s: %d Location %s" % (host, st, served(host, cafile=root)["cert"], host, st2, h2.get("Location")),
          [{"name": r["metadata"]["name"], "parentRefs": r["spec"].get("parentRefs"), "hostnames": r["spec"].get("hostnames")} for r in routes])


def status():
    v = certificates()
    write("status", "GET /v1/platform/certificates", cert_rows(v))
    check("API: every served certificate has names, issuer, dates and a condition",
          all((c.get("dnsNames") or c.get("ipAddresses")) and c.get("issuer") and c.get("notAfter") and c.get("conditions") for c in v["certificates"]))
    code, out = cli("certificates", "list", env=loopback_env())
    write("status", "serendip certificates list (exit %d)" % code, out)
    check("CLI: the same", code == 0 and all(c["name"] in out and c["issuer"] in out for c in v["certificates"]))


def status_mcp():
    """MCP's view, through serendip mcp as the person signed in to the CLI (which must trust what the server serves)."""
    v = certificates()
    r = mcp("certificates_list", {}, env=cli_env())
    t = mcp_text(r)
    write("status", "MCP certificates_list (serendip mcp, as the person signed in to the CLI)", t[:4000])
    check("MCP: every served certificate's names, issuer, dates and conditions", all(c["name"] in t and c["issuer"] in t and c["notAfter"] in t for c in v["certificates"]))


def acme_cli():
    """What the change's clientUpdates told the CLI to do, on a test ACME CA: --reset-trust forgets the old root; the
    server shows no root of its own to offer, so the CLI stops and says to put the CA in the machine's trust store."""
    roots = json.load(open(os.path.join(CLI_DIR, "trusted-roots.json")))
    code, out = cli_login("https://" + DOMAIN, cacert=pebble_root(), extra=("--reset-trust",))
    out = re.sub(r"(https://\S+/oauth2/authorize\?)\S+", r"\1<query>", out)
    write("cli", "serendip login --server https://t034.test --reset-trust, as the change's clientUpdates said (exit %d)" % code, out)
    after = json.load(open(os.path.join(CLI_DIR, "trusted-roots.json")))
    write("cli", "trusted-roots.json, before and after", {"before": roots, "after": after})
    check("--reset-trust on a test ACME CA: the old root forgotten, then a stop saying to install the CA in the trust store",
          code != 0 and "Forgot the root" in out and "Install the CA that signed it in this machine's trust store" in out and not after, out[-300:])


def internal():
    """Back to the internal CA through the API; the CLI signs in again (its root is shown, since it was forgotten); MCP's view."""
    v = setting()
    api("PUT", "/v1/platform/https", body_of({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"}, v["generation"]))
    v, took = wait_ready("the setting on the internal CA", 600)
    rows = cert_rows(certificates())
    write("status", "back on the internal CA (through the API), Ready after %.0f s" % took, rows)
    check("both certificates from the internal CA again", all(r["source"] == "internalCA" and r.get("issuer") == "CN=Serendip internal CA" for r in rows), [r.get("issuer") for r in rows])
    ca = internal_ca()
    fp = der_sha256(open(ca, "rb").read())
    # The clientUpdates' CLI line for a move back to the internal CA: --reset-trust --ca-sha256 <its SHA-256>.
    code, out = cli_login("https://" + DOMAIN, cacert=ca, extra=("--reset-trust", "--ca-sha256", fp))
    out = re.sub(r"(https://\S+/oauth2/authorize\?)\S+", r"\1<query>", out)
    write("cli", "serendip login --server https://t034.test --reset-trust --ca-sha256 <the internal CA's>, as clientUpdates say for the internal CA (exit %d)" % code, out)
    check("the CLI trusts the internal CA's root by the SHA-256 given, without asking", code == 0 and "[y/N]" not in out and "Trusted the root SHA-256 " + fp in out, out[-200:])
    status_mcp()


def _norm(o):
    """IDs that differ per install (an Environment's, a Component's) as placeholders, so two installs compare."""
    t = json.dumps(o, sort_keys=True)
    t = re.sub(r"env-[0-9a-f]{10}", "env-<id>", t)
    t = re.sub(r"cmp-[0-9a-f]{10}", "cmp-<id>", t)
    # The app's route: its namespace and name carry hashes of the install's IDs.
    t = re.sub(r"dp-[a-z0-9-]+/cmp-<id>-http-[0-9a-f]+", "dp-<app namespace>/cmp-<id>-http-<hash>", t)
    return json.loads(t)


def snapshot():
    """What the install serves, as objects and answers, without what differs per install or per minute (keys, dates, UIDs)."""
    gws = kjson("get", "gateway", "-A")["items"]
    routes = kjson("get", "httproute,tlsroute", "-A")["items"]
    certs = kjson("get", "certificate", "-n", "serendip-system")["items"]
    issuers = kjson("get", "issuer", "-n", "serendip-system")["items"]
    out = {
        "gateways": {"%s/%s" % (g["metadata"]["namespace"], g["metadata"]["name"]): [
            {k: l.get(k) for k in ("name", "port", "protocol", "hostname")} | {"tls": l.get("tls")} for l in g["spec"].get("listeners", [])] for g in gws},
        "routes": sorted([{"kind": r["kind"], "name": r["metadata"]["namespace"] + "/" + r["metadata"]["name"], "hostnames": r["spec"].get("hostnames"),
                           "parents": [(p.get("namespace"), p.get("name"), p.get("sectionName")) for p in r["spec"].get("parentRefs", [])]}
                          for r in routes], key=lambda r: json.dumps(_norm(r), sort_keys=True)),
        "certificates": {c["metadata"]["name"]: {k: c["spec"].get(k) for k in ("dnsNames", "ipAddresses", "issuerRef", "secretName", "privateKey", "duration", "renewBefore", "isCA", "commonName")}
                         for c in certs},
        "issuers": {i["metadata"]["name"]: sorted(k for k in i["spec"] if k in ("ca", "selfSigned", "acme")) for i in issuers},
    }
    st, _, h = http("GET", API + "/")
    out["http://127.0.0.1:8098/"] = [st, h.get("Location")]
    st, page, _ = http("GET", "http://localhost:8098/")
    out["http://localhost:8098/"] = [st, "the console's page" if "<html" in str(page).lower() else str(page)[:60]]
    out["/auth/login on http://localhost:8098"] = login_redirect("http://localhost:8098")
    d = deployment()
    out["app"] = {"endpoints": [{k: e.get(k) for k in ("name", "url", "visibility")} for e in (d or {}).get("status", {}).get("endpoints") or []]}
    net = run("netstat", "-ano", "-p", "TCP").stdout
    pid = serendipd_pid()
    out["serendipd listens on"] = sorted({l.split()[1] for l in net.splitlines() if "LISTENING" in l and l.split()[-1] == str(pid)})
    return _norm(out)


def login_redirect(origin, op=None):
    """Where the console at origin sends a browser to sign in: the authorize endpoint, the redirect URI, the client."""
    st, _, h = http("GET", origin + "/auth/login", op=op)
    loc = urllib.parse.urlsplit(h.get("Location") or "")
    q = urllib.parse.parse_qs(loc.query)
    return {"status": st, "to": "%s://%s%s" % (loc.scheme, loc.netloc, loc.path), "redirect_uri": q.get("redirect_uri"), "client_id": q.get("client_id")}


def bed_snapshot():
    """The bed (installed through the wizard with t034.test and the internal CA), on the internal CA: what the upgraded install is compared with."""
    v = setting()
    if v["spec"].get("certificateSource") != "internalCA" or v["spec"].get("domain") != DOMAIN:
        raise SystemExit("the bed isn't on t034.test with the internal CA: %s" % v["spec"])
    snap = snapshot()
    snap["setting"] = {"spec": {k: v["spec"].get(k) for k in ("domainSource", "domain", "certificateSource")}, "conditions": conditions(v)}
    snap["certificates (API)"] = [{k: r[k] for k in ("name", "dnsNames", "ipAddresses", "source", "issuer", "conditions")} for r in cert_rows(certificates())]
    st, disc, _ = http("GET", "https://identity.%s/.well-known/openid-configuration" % DOMAIN, op=opener(cafile=internal_ca()))
    snap["sign-in"] = {k: (disc or {}).get(k) for k in ("issuer", "authorization_endpoint", "token_endpoint")} if isinstance(disc, dict) else st
    snap["/auth/login on https://" + DOMAIN] = login_redirect("https://" + DOMAIN, op=opener(cafile=internal_ca()))
    snap = _norm(snap)
    json.dump(snap, open(os.path.join(WORK, "bed-snapshot.json"), "w"), indent=1, sort_keys=True)
    write("upgrade", "the bed on t034.test with the internal CA (made by the wizard; what the upgraded install's API change is compared with)", snap)


def hook_lines():
    path = os.path.join(WORK, "webhook.log")
    return open(path, encoding="utf-8").read().splitlines() if os.path.exists(path) else []


def alert_state():
    alerts = items(api("GET", "/v1/alerts"))
    return [{"rule": a["spec"].get("ruleId"), "state": a.get("status", {}).get("state"), "summary": a["spec"].get("summary"),
             "detail": a.get("status", {}).get("message") or a["spec"].get("detail")} for a in alerts if a["spec"].get("ruleId") == facts()["rule"]]


def acme_heal():
    """The right DNS credentials, a renewal of both from the CA as it is now, every condition healthy, no alert firing."""
    v = setting()
    api("PUT", "/v1/platform/https", acme_body(v["generation"]))
    wait_ready("the right credentials", 300)
    names = ["serendip-console", "serendip-wildcard"]
    before = leaves(names)
    for n in names:
        force_renew(n)

    def healthy():
        cs = {c["name"]: c for c in certificates()["certificates"]}
        return all(leaves([n])[n] != before[n] and cond(cs[n].get("conditions"), "RenewalFailed").get("status") == "False"
                   and cond(cs[n].get("conditions")).get("status") == "True" for n in names)
    until("both renewed and healthy", healthy, 900, 10)
    until("no alert firing", lambda: not [x for x in alert_state() if x["state"] == "firing"], 600, 15)
    write("failrenew", "before: the right credentials, both renewed from Pebble as it is now, healthy, no alert firing", cert_rows(certificates()))


def failrenew():
    v = setting()
    hooks = len(hook_lines())
    api("PUT", "/v1/platform/https", acme_body(v["generation"], tsig=base64.b64encode(b"t018-wrong-" + secrets.token_bytes(21)).decode()))
    wait_ready("the wrong credentials applied (the setting stays Ready until a renewal needs them)", 300)
    force_renew("serendip-wildcard")
    t0 = time.time()
    say("forced a renewal of serendip-wildcard with wrong DNS credentials; RenewalFailed is due after 10 minutes")

    def failed():
        c = next(c for c in certificates()["certificates"] if c["name"] == "serendip-wildcard")
        rf = cond(c.get("conditions"), "RenewalFailed")
        if rf.get("status") == "True" and rf.get("reason") != "ChallengeFailing":
            raise SystemExit("RenewalFailed for another reason than the DNS challenge: %s %s" % (rf.get("reason"), rf.get("message")))
        return c if rf.get("status") == "True" else None
    c = until("RenewalFailed", failed, 1500, 15)
    rf = cond(c["conditions"], "RenewalFailed")
    write("failrenew", "serendip-wildcard once RenewalFailed (%.0f s after the forced renewal)" % (time.time() - t0), cert_rows({"certificates": [c]}) + [{"RenewalFailed": rf}])
    check("a failed renewal shows RenewalFailed (ChallengeFailing) with the DNS server's refusal, after 10 minutes",
          rf.get("reason") == "ChallengeFailing" and "the DNS challenge fails" in rf.get("message", "") and time.time() - t0 >= 600, rf.get("message"))
    a = until("the alert to fire", lambda: [x for x in alert_state() if x["state"] == "firing"], 300, 10)
    write("failrenew", "the t018-certificates alert", a)
    h = until("the webhook", lambda: hook_lines()[hooks:] or None, 300, 5)
    write("failrenew", "what the webhook received (first delivery)", h[0][:1500])
    check("the alert fired and notified the channel", a and h)
    log = [l for l in open(SERVERLOG, encoding="utf-8", errors="replace").read().splitlines()[-4000:] if "serendip-wildcard" in l and ("RenewalFailed" in l or "renewal" in l.lower())]
    write("failrenew", "serendipd's log about it (its event lines)", "\n".join(log[-10:]))
    v = setting()
    api("PUT", "/v1/platform/https", acme_body(v["generation"]))
    t1 = time.time()

    def healthy():
        c = next(c for c in certificates()["certificates"] if c["name"] == "serendip-wildcard")
        return c if cond(c.get("conditions"), "RenewalFailed").get("status") != "True" and cond(c.get("conditions")).get("status") == "True" and not c.get("conditions", [{}]) == [] else None
    c = until("the renewal to finish with the right credentials", healthy, 900, 10)
    write("failrenew", "serendip-wildcard after the right credentials (%.0f s)" % (time.time() - t1), cert_rows({"certificates": [c]}))
    until("the alert to resolve", lambda: not [x for x in alert_state() if x["state"] == "firing"], 600, 15)
    check("the renewal finished and the alert resolved", True)


def upload(pem, key, gen=None, tok=None):
    b = {"certificate": open(pem).read(), "key": open(key).read()}
    secret(open(key).read().split("\n")[1] if "\n" in open(key).read() else None)
    if gen is not None:
        b["generation"] = gen
    return http("PUT", API + "/v1/platform/certificates/imported", b, token=tok or token())


def imported():
    """Uploads while the internal CA serves: one for another domain is kept but not served, and switching to it is refused;
    a wrong key or an expired certificate is refused at once; then the good pair through MCP (10 days: it will be Expiring)."""
    good, gkey = own_leaf("good", [DOMAIN, "*." + DOMAIN], days=10)
    other, okey = own_leaf("other", ["other.test", "*.other.test"], days=60)
    own_leaf("half", ["*." + DOMAIN], days=60)
    _, wrongkey = own_leaf("wrongkey", [DOMAIN, "*." + DOMAIN], days=60)
    expired, ekey = own_leaf("expired", [DOMAIN, "*." + DOMAIN], start="20251101000000Z", end="20251201000000Z")
    certs = certificates()["certificates"]
    st, b, _ = upload(other, okey)
    write("imported", "upload of a certificate for other.test while the internal CA serves t034.test: kept, not served (checked when it would be)",
          {"status": st, "imported": (b or {}).get("imported") if isinstance(b, dict) else b})
    check("an upload that isn't in use is kept, and nothing served changes", st == 200 and certificates()["certificates"] == certs, st)
    v = setting()
    st, b, _ = http("PUT", API + "/v1/platform/https", body_of({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "imported"}, v["generation"]), token=token())
    write("imported", "switching to the upload for other.test: refused", {"status": st, "answer": b})
    check("switching to an upload that doesn't cover the domain is refused with its reason", st == 400 and "t034.test" in str((b or {}).get("detail")), (b or {}).get("detail") if isinstance(b, dict) else b)
    before, certs = setting(), certificates()
    for what, (pem, key) in {"a key that isn't the certificate's": (good, wrongkey), "an expired one": (expired, ekey)}.items():
        st, b, _ = upload(pem, key)
        write("imported", "upload refused: %s" % what, {"status": st, "answer": b})
        check("upload of %s refused with its reason" % what, st == 400 and isinstance(b, dict) and b.get("detail"), (b or {}).get("detail") if isinstance(b, dict) else b)
    after = setting()
    check("the refusals changed nothing", after["generation"] == before["generation"] and after.get("imported") == before.get("imported")
          and certificates()["certificates"] == certs["certificates"])
    gen = setting()["generation"]
    r = mcp("certificate_import", {"certificateFile": good, "keyFile": gkey, "generation": gen}, env=cli_env())
    write("imported", "MCP certificate_import (serendip mcp, as the person signed in to the CLI), the good pair (10 days: Expiring)", mcp_text(r)[:2000])
    imp = setting().get("imported") or {}
    check("the upload through MCP is on record", imp.get("sha256") == der_sha256(open(good, "rb").read()), imp.get("sha256"))
    write("imported", "the record", imp)


def imported_served():
    """After the console's switch to the uploaded certificate (t018-walk.mjs imported)."""
    v, _ = wait_ready("the setting on the uploaded certificate", 600)
    check("the source is imported", v["spec"]["certificateSource"] == "imported", v["spec"]["certificateSource"])
    ca, _ = own_ca()
    host, url = app_host()
    out = {n: served(n, cafile=ca) for n in (DOMAIN, "identity." + DOMAIN, host)}
    write("imported", "what each name serves, verified with our test CA alone", out)
    check("every name serves the uploaded certificate, verified", all(s["verified"] and s["sha256"] == der_sha256(open(os.path.join(OWN, "good.leaf.pem"), "rb").read())
                                                                    for s in out.values()))
    rows = cert_rows(certificates())
    write("imported", "the certificates: the upload is Expiring (10 days < 21)", rows)
    check("Expiring is shown", any("Expiring" in str(r["conditions"]) and "True" in r["conditions"].get("Expiring", "") for r in rows))
    a = until("the alert to fire for Expiring", lambda: [x for x in alert_state() if x["state"] == "firing"], 300, 10)
    write("imported", "the alert for the near expiry", a)
    # Now that the upload is served, one that doesn't cover the domain is refused at once, and nothing changes.
    before, certs = setting(), certificates()
    for what, leaf in (("a certificate for another domain", "other"), ("one missing t034.test", "half")):
        st, b, _ = upload(os.path.join(OWN, leaf + ".pem"), os.path.join(OWN, leaf + ".key"))
        write("imported", "while the upload is served: upload refused: %s" % what, {"status": st, "answer": b})
        check("while served: upload of %s refused with its reason" % what, st == 400 and isinstance(b, dict) and "t034.test" in str(b.get("detail")), (b or {}).get("detail") if isinstance(b, dict) else b)
    after = setting()
    check("those refusals changed nothing", after["generation"] == before["generation"] and after.get("imported") == before.get("imported")
          and certificates()["certificates"] == certs["certificates"])
    imported_cli()


def imported_cli():
    """Criterion 15 with the upload served: the CLI, which trusts the internal CA's root, refuses, naming both roots' SHA-256."""
    ca, _ = own_ca()
    code, out = cli("https", "show", env=cli_env())
    write("cli", "serendip https show with our CA's certificate on the console (exit %d)" % code, out)
    check("criterion 15: a different root is refused, naming both by SHA-256, and what to do",
          code != 0 and der_sha256(open(ca, "rb").read()) in out and der_sha256(open(internal_ca(), "rb").read()) in out and "--reset-trust" in out, out[:300])


def recovery():
    """Break the served upload by hand in its Secret (an expired pair, then one for another name): https fails verification
    where the broken pair is served, while http://localhost:8098 (the loopback; 127.0.0.1 redirects there, the console's
    origin) still serves the console and the API."""
    good = der_sha256(open(os.path.join(OWN, "good.leaf.pem"), "rb").read())
    st, _, _ = upload(os.path.join(OWN, "good.pem"), os.path.join(OWN, "good.key"))
    until("the good upload served by the console and the gateway", lambda: served(DOMAIN)["sha256"] == good and served("identity." + DOMAIN)["sha256"] == good, 120, 3)
    name = (setting().get("imported") or {}).get("secretName")
    out = []
    loop = "http://localhost:8098"
    for what, leaf in (("expired", "expired"), ("another name", "other")):
        pem, key = os.path.join(OWN, leaf + ".pem"), os.path.join(OWN, leaf + ".key")
        n0 = len(open(SERVERLOG, encoding="utf-8", errors="replace").read())
        kube("patch", "secret", "-n", "serendip-system", name, "--type", "merge", "-p", json.dumps({"data": {
            "tls.crt": base64.b64encode(open(pem, "rb").read()).decode(), "tls.key": base64.b64encode(open(key, "rb").read()).decode()}}))
        want = der_sha256(open(os.path.join(OWN, leaf + ".leaf.pem"), "rb").read())
        names = [DOMAIN, "identity." + DOMAIN]
        until("a name to serve the broken pair", lambda: any(served(n)["sha256"] == want for n in names), 120, 3)
        time.sleep(35)  # the console re-reads its pair every 30 s: give it its chance
        ca, _ = own_ca()
        seen = {n: served(n, cafile=ca) for n in names}
        st, page, _ = http("GET", API + "/")
        st1, page1, _ = http("GET", loop + "/")
        st2, v, _ = http("GET", loop + "/v1/platform/https", token=token())
        logged = [l.split("serendipd: ", 1)[-1] for l in open(SERVERLOG, encoding="utf-8", errors="replace").read()[n0:].splitlines()
                  if "console's key pair" in l or "serendip-imported" in l][:4]
        out.append({"broken": what, "served": {n: {"broken pair": x["sha256"] == want, "verified": x["verified"], "why": x["why"], "cert": x["cert"]} for n, x in seen.items()},
                    "http://127.0.0.1:8098/": st, loop + "/": [st1, "console page" if "<html" in str(page1).lower() else str(page1)[:80]],
                    "GET " + loop + "/v1/platform/https": st2, "serendipd's log": logged})
        broken = [n for n, x in seen.items() if x["sha256"] == want]
        check("broken (%s): where it's served (%s) https fails verification; the loopback serves the console and the API" % (what, ", ".join(broken)),
              broken and all(seen[n]["verified"] is False for n in broken) and st == 307 and st1 == 200 and "<html" in str(page1).lower() and st2 == 200,
              [seen[n]["why"] for n in broken])
    write("recovery", "the uploaded pair broken by hand in its Secret %s" % name, out)
    net = run("netstat", "-ano", "-p", "TCP").stdout
    write("recovery", "listeners on 8098 and 8443 (netstat)", "\n".join(l.strip() for l in net.splitlines() if ":8098 " in l and "LISTENING" in l or ":8443 " in l and "LISTENING" in l))
    ts = next((a for a, d in _masks if a.startswith("100.") and "." in a), None)
    r = run("ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "serendip@serendip-l480",
            "curl -sS -m 5 -o /dev/null -w '%%{http_code}' http://%s:8098/healthz; echo \" exit $?\"; curl -sS -m 5 -o /dev/null -w '%%{http_code}' http://%s:8443/healthz; echo \" exit $?\"" % (ts, ts), ok=False)
    write("recovery", "from another machine (the L480, over Tailscale) to this machine's 8098 and 8443", (r.stdout + r.stderr).strip())
    check("another machine can't reach the loopback listener", "200" not in r.stdout, r.stdout.strip())
    # The fix, through the loopback: the internal CA again.
    v = setting()
    api("PUT", "/v1/platform/https", body_of({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"}, v["generation"]))
    v, took = wait_ready("the internal CA again", 600)
    s = served(DOMAIN, cafile=internal_ca())
    write("recovery", "fixed through http://127.0.0.1:8098: the internal CA again (%.0f s)" % took, {"served": s, "conditions": conditions(v)})
    check("recovered through the loopback", s["verified"], s["why"])


def remove():
    rk = reader()
    st, b, _ = http("DELETE", API + "/v1/platform/certificates/imported", token=token())
    write("remove", "DELETE /v1/platform/certificates/imported as the admin (the source is the internal CA again)", {"status": st, "answer": b})
    check("the upload is removed, with its Approval", st in (200, 204), st)
    for what, (m, p, b) in {"read the setting": ("GET", "/v1/platform/https", None), "read the certificates": ("GET", "/v1/platform/certificates", None),
                            "change the setting": ("PUT", "/v1/platform/https", {"domainSource": "localhost"}),
                            "run the check": ("POST", "/v1/platform/https/check", {"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"}),
                            "upload": ("PUT", "/v1/platform/certificates/imported", {"certificate": "x", "key": "y"}),
                            "remove the upload": ("DELETE", "/v1/platform/certificates/imported", None)}.items():
        st, ans, _ = http(m, API + p, b, token=rk)
        write("remove", "t018-reader (Reader at /): %s" % what, {"status": st, "detail": ans.get("detail") if isinstance(ans, dict) else None})
        check("Reader: %s -> %s" % (what, st), st == 200 if m == "GET" else st == 403)


def relay():
    """t018-forward.py on 192.168.56.1:80/443, started once (detached)."""
    try:
        socket.create_connection(("192.168.56.1", 443), timeout=3).close()
    except OSError:
        subprocess.Popen([sys.executable, "-I", os.path.join(HERE, "t018-forward.py")], creationflags=0x00000008 | 0x00000200,
                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        until("the relay", lambda: socket.create_connection(("192.168.56.1", 443), timeout=3).close() or True, 30, 1)
        say("the relay runs on 192.168.56.1:80 and :443")


def domain():
    """t034.test (internal CA) -> the address name -> t034.test: the second is criterion 12's direction."""
    relay()
    r = do_check({"domainSource": "addressName", "domain": ADDR_NAME, "certificateSource": "internalCA"})
    write("domain", "the check for the address name (public DNS: 192.168.56.1, one of this machine's addresses)",
          {"ok": r.get("ok"), "checks": [{k: c.get(k) for k in ("name", "target", "result", "message")} for c in r["checks"]]})
    for target in ({"domainSource": "addressName", "domain": ADDR_NAME, "certificateSource": "internalCA"},
                   {"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"}):
        d = target["domain"]
        old = setting()
        old_d = old["spec"]["domain"]
        old_tok = token()
        op = console_session(internal_ca()) if old_d == DOMAIN else None
        old_host, _ = app_host()
        t0 = time.time()
        b = api("PUT", "/v1/platform/https", body_of(target, old["generation"]))
        write("domain", "PUT %s -> %s: the change's clientUpdates" % (old_d, d), b.get("clientUpdates"))
        check("%s -> %s: the change lists what clients must update" % (old_d, d),
              {u["client"] for u in b.get("clientUpdates") or []} >= {"signIn", "browsers", "cli", "agents"})
        # The app's downtime: from the change until it answers at its new name.
        down = {"first ok at the new name (s)": None}

        def app_new():
            h, u = app_host()
            if h and h.endswith("." + d):
                st, _, _ = http("GET", u, op=opener(cafile=internal_ca()), timeout=5)
                return st == 200 and (h, u)
        try:
            h, u = until("the app at its new name", app_new, 900, 2)
            down["first ok at the new name (s)"] = round(time.time() - t0, 1)
            down["url"] = u
        except TimeoutError:
            pass
        v, _ = wait_ready("the setting at %s" % d, 900)
        down["setting Ready (s)"] = round(time.time() - t0, 1)
        write("domain", "%s -> %s: timings (the app's names change with the domain)" % (old_d, d), down)
        rows = cert_rows(certificates())
        check("every certificate names %s" % d, all(any(n.endswith(d) for n in r["dnsNames"] or []) for r in rows if r["name"] != "serendip-agent-channel"),
              [r["dnsNames"] for r in rows])
        st_old, _, _ = http("GET", API + "/v1/platform/https", token=old_tok)
        new_tok = token(fresh=True)
        st_new, _, _ = http("GET", API + "/v1/platform/https", token=new_tok)
        check("the token from before is refused, a new sign-in taken", st_old == 401 and st_new == 200, (st_old, st_new))
        if op:
            check("the console session from before has ended (signed in once more)", not session_ok(op))
        st, disc, _ = http("GET", "https://identity.%s/.well-known/openid-configuration" % d, op=opener(cafile=internal_ca()))
        write("domain", "%s: the issuer, certificates and app URL now" % d, {"issuer": (disc or {}).get("issuer") if isinstance(disc, dict) else st,
                                                                             "certificates": rows, "app": app_host()[1], "conditions": conditions(v)})
        check("sign-in's issuer is https://identity.%s" % d, isinstance(disc, dict) and disc.get("issuer") == "https://identity." + d)


def audit():
    conn = sqlite3.connect("file:%s?mode=ro" % DB.replace("\\", "/"), uri=True)
    since = facts().get("t018_start") or "2026-12-25T00:00:00Z"
    rows = conn.execute("SELECT at, actor, interface, kind, before, after FROM audit_log WHERE kind IN ('PlatformHTTPS', 'ImportedCertificate', 'imported-certificate') "
                        "AND at >= ? ORDER BY at", (since,)).fetchall()
    conn.close()
    out = [{"at": r[0], "actor": r[1], "interface": r[2], "kind": r[3], "after": (r[5] or "")[:600]} for r in rows]
    write("audit", "audit rows for the setting and the upload since T018 began", out)
    ifaces = {r[2] for r in rows}
    # The server sets http and console (from the credential); the CLI and MCP declare theirs, recorded as declared.
    check("changes through the API, CLI, console and MCP are each audited with their interface", {"http", "cli (declared)", "console", "mcp (declared)"} <= ifaces, sorted(ifaces))
    blob = "\n".join("%s %s" % (r[4], r[5]) for r in rows)
    logtext = open(SERVERLOG, encoding="utf-8", errors="replace").read()
    hits = [s[:4] + "…" for s in _secrets if s in blob or s in logtext]
    check("no secret (TSIG, tokens, the password, a key) in an audit row or serendipd's log", not hits, hits)


STAGES = {"prep-dns": prep_dns, "prep-app": prep_app, "prep-reader": prep_reader, "prep-alerts": prep_alerts, "login": login, "check": check_stage,
          "shortlife": shortlife, "acme": acme, "acme-after": acme_after, "acme-renew": acme_renew, "acme-cli": acme_cli, "apps": apps, "status": status, "status-mcp": status_mcp, "internal": internal, "acme-heal": acme_heal, "failrenew": failrenew, "imported": imported,
          "imported-served": imported_served, "imported-cli": imported_cli, "recovery": recovery, "remove": remove, "domain": domain, "audit": audit, "bed-snapshot": bed_snapshot}
for s in sys.argv[2:]:
    say("== stage", s)
    STAGES[s]()
if failures:
    say("FAILED:", "; ".join(failures))
    sys.exit(1)
