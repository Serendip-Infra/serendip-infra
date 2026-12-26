"""Spec 034 T020, the live check on Google Cloud: criterion 9 (joining over TLS) and criterion 17's
more-than-one-Node half.

    python -I t020-live.py WORKDIR STAGE...

Three VMs in the trial project (t020-vms.sh), Ubuntu 24.04, reached over IAP (t020-tunnel.sh) as p, n2 and n3
(D:/t034/t020/ssh_config): t034-p is the primary, installed by install.sh from a preview built from this
branch (served on its loopback at the base URL baked in); n2 and n3 join through the agent channel. The API
is p's loopback listener through an SSH forward (127.0.0.1:18088), ThunderID its Service through the same
SSH connection (127.0.0.1:18090: a token's issuer is ThunderID's publicUrl, whatever the gateway serves).

Stages, in the order they ran:
  serve     the release's Linux assets onto p, served at 127.0.0.1:8099
  install   install.sh on p as root: its output, serendipd waiting for setup
  setup     the CLI (the release's Windows build) with the setup code: options, the HTTPS check, review, confirm
            with the recommended HTTPS choice (the address name of p's address, Serendip's CA); installed; the
            setting Ready; finish, signed in
  channel   the agent channel turned on as operations.md says (SERENDIP_AGENT_ADDR, SERENDIP_AGENT_BINARIES,
            a restart); the readiness entry; the channel's certificate verified from n2 with the CA alone;
            SingleNodeEndpoints with no Node yet
  adopt     an invitation's printed command run on p itself, approved as controlPlane: the first Node;
            SingleNodeEndpoints False (one Node)
  join      criterion 9: an invitation for n2, the printed command's pin against what n2 sees on the
            channel, the command run as printed; what the agent kept (the CA, the https address); approved
            as a worker, Joined, channel tls; SingleNodeEndpoints True (two Nodes)
  impostor  criterion 9's refusal, on n3: the channel's address redirected to an impostor
            (t020-impostor.py) whose certificate names the same address and issuer but has another key and
            another CA. The printed command (refused by the pin), the install script fetched through the
            real channel then run against the impostor (its download refused by the CA), and the agent's
            join (refused by the CA): nothing downloaded or run, no request reached the impostor, the
            invitation unspent. Then the redirect removed and the same command joins n3, approved as a
            worker; SingleNodeEndpoints True (three Nodes)
  report    criterion 17 through the API and the CLI
  walk      criterion 17 in the console: t020-walk.mjs through an SSH SOCKS proxy on p
  leaks     no invitation code, setup code or password in serendipd's or the agents' journals

Test values (the admin's password, the setup code, invitation codes, tokens, the agents' credentials) stay in
WORKDIR or memory and are scrubbed from every line written. The VMs' public addresses are written as
documentation ones; their private 10.148.0.0/20 addresses are left as they are.
"""
import base64, contextlib, hashlib, json, os, re, secrets, shlex, socket, ssl, subprocess, sys, time
import urllib.error, urllib.parse, urllib.request

sys.stdout.reconfigure(encoding="utf-8", errors="replace")
WORK = os.path.abspath(sys.argv[1])
os.makedirs(WORK, exist_ok=True)
HERE = os.path.dirname(os.path.abspath(__file__))
LOG = os.path.join(HERE, "t020-live.txt")
SSHCFG = "D:/t034/t020/ssh_config"
TAG = "preview-20261226-e8c6c42"
DIST = "D:/t033/wt/dist/" + TAG
CLI = r"D:\t034\t020\bin\serendip.exe"
CLI_DIR = os.path.join(WORK, "cli")
API = "http://127.0.0.1:18088"
TID = "http://127.0.0.1:18090"
ADMIN = "admin"
STORE = "/var/lib/serendip/serendip.db"
ENVFILE = "/etc/serendip/serendipd.env"
PASSWORD_FILE = os.path.join(WORK, "admin-password.txt")
CODE_FILE = os.path.join(WORK, "setup-code.txt")
failures = []

# ---- evidence ---------------------------------------------------------------
_secrets = []


def secret(v):
    if v and len(v) >= 6 and v not in _secrets:
        _secrets.append(v)
    return v


def facts(**new):
    path = os.path.join(WORK, "facts.json")
    f = json.load(open(path)) if os.path.exists(path) else {}
    if new:
        f.update(new)
        json.dump(f, open(path, "w"), indent=1)
    return f


_masks = []


def _addresses():
    out = subprocess.run(["ipconfig"], capture_output=True, text=True, errors="replace").stdout
    n = 10
    for a in re.findall(r"IPv4 Address[ .]*: ([0-9.]+)", out):
        if a.startswith(("100.", "192.168.")):  # the desktop's Tailscale and LAN addresses
            _masks.append((a, "192.0.2.%d" % n))
            n += 1
    for i, a in enumerate(facts().get("public", []), 1):  # the VMs' public addresses
        _masks.append((a, "198.51.100.%d" % i))
        _masks.append((a.replace(".", "-"), "198-51-100-%d" % i))


_addresses()
for p in (PASSWORD_FILE, CODE_FILE):
    if os.path.exists(p):
        secret(open(p).read().strip())
for c in facts().get("codes", []):
    secret(c)


def scrub(text):
    text = str(text)
    for s in _secrets:
        if s and s in text:
            text = text.replace(s, "<secret>")
    text = re.sub(r"snode_[A-Za-z0-9_-]+", "snode_<credential>", text)
    text = re.sub(r"K10[0-9a-f]{20,}(::[a-z]+:)?[0-9a-f]*", "<k3s token>", text)
    text = re.sub(r"(?<![0-9a-fA-F:])(?!2001:db8:)[23][0-9a-f]{3}:[0-9a-f]{1,4}:[0-9a-f:]+", "2001:db8::22", text, flags=re.I)
    for a, d in _masks:
        pre = r"(?<![0-9-])" if "-" in a else r"(?<![0-9.])"
        text = re.sub(pre + "%s(?![0-9])" % re.escape(a), d, text)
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
    path = os.path.join(HERE, "t020-%s.txt" % name)
    body = obj if isinstance(obj, str) else json.dumps(obj, indent=1, default=str)
    with open(path, "a", encoding="utf-8", newline="\n") as f:
        f.write(scrub("# ---- %s (%s)\n%s\n\n" % (title, time.strftime("%Y-%m-%d %H:%M:%S"), body.rstrip())))
    say("wrote", os.path.basename(path), "-", title)


# ---- processes, the VMs --------------------------------------------------------
def run(*args, ok=True, stdin=None, env=None, timeout=300):
    # Bytes in and out: text mode on Windows would send a script's lines to bash ending in CRLF.
    r = subprocess.run(args, capture_output=True, input=stdin.encode() if stdin is not None else None, env=env, timeout=timeout)
    r.stdout = r.stdout.decode("utf-8", "replace").replace("\r\n", "\n")
    r.stderr = r.stderr.decode("utf-8", "replace").replace("\r\n", "\n")
    if ok and r.returncode != 0:
        raise SystemExit("%s: exit %d: %s" % (" ".join(args[:5]), r.returncode, scrub((r.stderr or r.stdout)[-800:])))
    return r


def ssh(host, cmd, ok=True, stdin=None, timeout=300):
    return run("ssh", "-F", SSHCFG, host, cmd, ok=ok, stdin=stdin, timeout=timeout)


def script(host, text, timeout=900):
    """Runs a bash script on host through its stdin; answers stdout and stderr together, and the exit code."""
    r = run("ssh", "-F", SSHCFG, host, "bash -s", ok=False, stdin=text, timeout=timeout)
    return r.returncode, (r.stdout + r.stderr).strip()


def scp(local, host, remote):
    run("scp", "-q", "-F", SSHCFG, local, "ubuntu@%s:%s" % (host, remote))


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
    return ssh("p", "sudo k3s kubectl " + " ".join(shlex.quote(a) for a in args), ok=ok)


def ip(host):
    f = facts()
    if host not in f.get("ips", {}):
        ips = f.get("ips", {})
        ips[host] = ssh(host, "hostname -I | awk '{print $1}'").stdout.strip()
        facts(ips=ips)
    return facts()["ips"][host]


class Tunnel:
    """ssh -N -L: p's loopback API at 18088 and, once it exists, ThunderID's Service at 18090."""

    def __enter__(self):
        fwd = ["-L", "18088:127.0.0.1:8088"]
        tid = kube("get", "svc", "-n", "serendip-identity", "thunderid-service", "-o", "jsonpath={.spec.clusterIP}", ok=False).stdout.strip()
        if re.fullmatch(r"[0-9.]+", tid or ""):
            fwd += ["-L", "18090:%s:8090" % tid]
        self.p = subprocess.Popen(["ssh", "-F", SSHCFG, "-o", "ExitOnForwardFailure=yes", "-N", *fwd, "p"],
                                  stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        until("the tunnel", lambda: socket.create_connection(("127.0.0.1", 18088), 2).close() or True, 60, 0.5)
        return self

    def __exit__(self, *a):
        self.p.terminate()


# ---- HTTP -----------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


PLAIN = urllib.request.build_opener(NoRedirect)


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


def password():
    return secret(open(PASSWORD_FILE).read().strip())


def flow(base, authorize_url):
    """ThunderID's sign-in steps from an authorize URL; answers the redirect back (with the code)."""
    st, _, h = http("GET", authorize_url)
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    if "executionId" not in loc:
        raise SystemExit("authorize answered %d, no executionId" % st)
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                        "inputs": {"username": ADMIN, "password": password()}})
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    return cb["redirect_uri"]


def sign_in():
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = "http://127.0.0.1:8250/callback"
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": redirect, "scope": "openid profile", "state": "s",
         "code_challenge": challenge, "code_challenge_method": "S256"}
    back = flow(TID, TID + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(back).query)["code"][0]
    _, tok, _ = http("POST", TID + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "serendip", "code": code,
                                                     "redirect_uri": redirect, "code_verifier": verifier}, form=True)
    return secret(tok["access_token"])


_TOKEN = []


def token(fresh=False):
    if _TOKEN and not fresh and http("GET", API + "/v1/platform/https", token=_TOKEN[0])[0] != 401:
        return _TOKEN[0]
    _TOKEN[:] = [sign_in()]
    return _TOKEN[0]


def api(method, path, body=None, want=2):
    st, b, _ = http(method, API + path, body, token=token())
    if want is not None and st // 100 != want:
        raise SystemExit("%s %s: %s %s" % (method, path, st, scrub(str(b)[:600])))
    return b


def items(b):
    return b if isinstance(b, list) else (b or {}).get("items") or []


def cond(conds, t="Ready"):
    return next((c for c in conds or [] if c.get("type") == t), {})


def setting():
    return api("GET", "/v1/platform/https")


def conditions(v):
    return {c["type"]: "%s %s: %s" % (c["status"], c.get("reason", ""), c.get("message", "")) for c in v["status"].get("conditions") or []}


def single(want, nodes, limit=180):
    """Waits for SingleNodeEndpoints to say want with this many joined Nodes (the setting's resync is 30 s)."""
    def look():
        c = cond(setting()["status"].get("conditions"), "SingleNodeEndpoints")
        if c.get("status") == want and (want == "False" or c.get("message", "").startswith("%d Nodes run" % nodes)):
            return c
    t0 = time.time()
    try:
        c = until("SingleNodeEndpoints %s" % want, look, limit, 5)
    except TimeoutError:
        c = cond(setting()["status"].get("conditions"), "SingleNodeEndpoints")
    return c, round(time.time() - t0)


def internal_ca():
    path = os.path.join(WORK, "internal-ca.pem")
    st, b, _ = http("GET", API + "/v1/platform/https/ca")
    with open(path, "w", newline="\n") as f:
        f.write(b["certificate"])
    return path, b["sha256"]


# ---- the CLI ---------------------------------------------------------------------
def cli_env(**over):
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env.update(SERENDIP_CONFIG_DIR=CLI_DIR, SERENDIP_SERVER=API)
    env.update(over)
    return env


def cli(*args, stdin=None, code=False, signed_in=True):
    pre = ["--code-file", CODE_FILE] if code else []
    env = cli_env(SERENDIP_TOKEN=token()) if signed_in and not code else cli_env()
    r = subprocess.run([CLI, *pre, *args], capture_output=True, text=True, encoding="utf-8", errors="replace", env=env, input=stdin or "", timeout=180)
    return r.returncode, (r.stdout + ("\n" + r.stderr if r.stderr.strip() else "")).strip()


def nodes():
    return items(api("GET", "/v1/nodes"))


def node_named(prefix):
    return next((n for n in nodes() if n["metadata"]["name"].startswith(prefix + ".") or n["metadata"]["name"] == prefix), None)


def node_row(n):
    st = n.get("status", {})
    return {"id": n["metadata"]["id"], "name": n["metadata"]["name"], "phase": st.get("phase"), "role": n.get("spec", {}).get("role"),
            "primary": st.get("primary"), "agentTlsSince": st.get("agentTlsSince"), "lastHeartbeat": st.get("lastHeartbeat")}


def invite(name, role):
    """serendip node invite create; answers the printed command, its code and pin, and the invitation's ID."""
    code, out = cli("node", "invite", "create", "--name", name, "--role", role)
    line = next((l.strip() for l in out.splitlines() if "--pinnedpubkey" in l and "| sudo sh -s --" in l), "")
    if code != 0 or not line:
        raise SystemExit("node invite create: %d %s" % (code, scrub(out)))
    c = secret(line.rsplit(" ", 1)[1])
    facts(codes=facts().get("codes", []) + [c])
    pin = re.search(r"sha256//([A-Za-z0-9+/=]+)", line).group(1)
    inv = next(i for i in items(api("GET", "/v1/joininvitations")) if i["metadata"]["name"] == name)
    return line, c, pin, inv["metadata"]["id"], out


def invitation(iid):
    st = api("GET", "/v1/joininvitations/" + iid).get("status", {})
    return {"phase": st.get("phase"), "usedBy": st.get("usedBy"), "usedAt": st.get("usedAt")}


def pin_seen(host, target):
    """The SHA-256 of the key the channel answers with, as host sees it, in curl's pin form."""
    return ssh(host, "openssl s_client -connect %s </dev/null 2>/dev/null | openssl x509 -pubkey -noout | openssl pkey -pubin -outform der "
                     "| openssl dgst -sha256 -binary | base64" % target).stdout.strip()


def cert_seen(host, target):
    return ssh(host, "openssl s_client -connect %s </dev/null 2>/dev/null | openssl x509 -noout -subject -issuer -startdate -enddate "
                     "-ext subjectAltName -fingerprint -sha256 -nameopt RFC2253" % target, ok=False).stdout.strip()


def approve(n, role, addr):
    code, out = cli("node", "approve-join", n["metadata"]["id"], "--role", role, "--address", addr, "--reason", "spec 034 T020")
    return code, out


def joined(prefix, limit=900):
    t0 = time.time()
    n = until(prefix + " Joined", lambda: (lambda n: n if n and n["status"].get("phase") in ("Joined", "Failed", "Rejected") else None)(node_named(prefix)), limit, 5)
    return n, round(time.time() - t0)


# ---- stages -----------------------------------------------------------------------------
def serve():
    ssh("p", "mkdir -p ~/dist ~/t020")
    for f in ("install.sh", "SHA256SUMS", "serendipd-linux-amd64", "serendip-linux-amd64", "serendip-agent-linux-amd64"):
        scp(os.path.join(DIST, f), "p", "dist/" + f)
    sums = ssh("p", "cd ~/dist && sha256sum -c --ignore-missing SHA256SUMS").stdout
    write("install", "the preview's Linux assets on t034-p, checked against its SHA256SUMS (%s)" % TAG, sums)
    ssh("p", "systemctl is-active -q t020-assets || sudo systemd-run --unit t020-assets --uid ubuntu --working-directory /home/ubuntu/dist "
             "python3 -m http.server 8099 --bind 127.0.0.1 >/dev/null 2>&1")
    head = until("the assets served", lambda: ssh("p", "curl -fsS http://127.0.0.1:8099/install.sh | grep -m1 -o 'preview-[0-9]*-[0-9a-f]*'", ok=False).stdout.strip(), 30, 1)
    check("the release's install.sh is served at 127.0.0.1:8099 on t034-p", head == TAG, head)
    pub = []
    for h in ("p", "n2", "n3"):
        pub.append(ssh(h, "curl -fsS -H Metadata-Flavor:Google http://metadata.google.internal/computeMetadata/v1/instance/network-interfaces/0/access-configs/0/external-ip").stdout.strip())
        ip(h)
    facts(public=pub)
    _addresses()
    say("VMs:", facts()["ips"])


def install():
    if not os.path.exists(CODE_FILE):  # run once: a second run's output isn't the evidence
        t0 = time.time()
        code, out = script("p", "curl -fsSL http://127.0.0.1:8099/install.sh | sudo sh; echo \"install.sh ended with ${PIPESTATUS[1]}\"", timeout=1200)
        took = round(time.time() - t0)
        c = ssh("p", "sudo cat %s.setup-code" % STORE).stdout.strip()
        secret(c)
        with open(CODE_FILE, "w", newline="\n") as f:
            f.write(c + "\n")
        write("install", "curl -fsSL http://127.0.0.1:8099/install.sh | sudo sh on t034-p (%d s)" % took, out)
    ended = re.findall(r"^install.sh ended with \d+$", open(os.path.join(HERE, "t020-install.txt"), encoding="utf-8").read(), re.M)
    check("install.sh ended with 0", ended == ["install.sh ended with 0"], ended)
    left = ssh("p", "cat /var/lib/serendip/.install; echo; systemctl is-active k3s serendipd; sudo cat %s; echo; "
                    "sha256sum /usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent; ss -ltnH | awk '{print $4}' | sort -u | tr '\\n' ' '" % ENVFILE).stdout
    write("install", "what install.sh left: the marker, the services, the environment file, the binaries' SHA-256, the TCP listeners", left)
    sums = dict(reversed(l.split()) for l in open(os.path.join(DIST, "SHA256SUMS")).read().splitlines() if l.strip())
    for b in ("serendipd", "serendip", "serendip-agent"):
        check("/usr/local/bin/%s is the preview's" % b, "%s  /usr/local/bin/%s" % (sums.get(b + "-linux-amd64"), b) in left)
    st = json.loads(ssh("p", "curl -s http://127.0.0.1:8088/v1/setup").stdout)
    check("serendipd waits for setup", st.get("state") == "notSetUp", st)


def setup():
    rc, out = cli("--json", "setup", "options", code=True)
    o = json.loads(out)
    rec = o["https"]["recommended"]
    write("setup", "serendip setup options: the HTTPS choices (the rest left out)", o["https"])
    p_name = ip("p").replace(".", "-") + ".sslip.io"
    check("the recommended HTTPS choice is the address name of t034-p's address with Serendip's CA",
          (rec.get("domainSource"), rec.get("domain"), rec.get("certificateSource")) == ("addressName", p_name, "internalCA"), rec)
    hf = os.path.join(WORK, "https.json")
    json.dump(rec, open(hf, "w"))
    rc, out = cli("setup", "https", "check", "--file", hf, code=True)
    write("setup", "serendip setup https check --file https.json (exit %d)" % rc, out)
    check("the check passes", rc == 0, out.splitlines()[0] if out else "")
    if not os.path.exists(PASSWORD_FILE):
        with open(PASSWORD_FILE, "w", newline="\n") as f:
            f.write(secrets.token_urlsafe(18))
    pw = password()
    draft = os.path.join(WORK, "draft.json")
    json.dump({"providers": {}, "packages": [], "admin": {"username": ADMIN}, "https": rec}, open(draft, "w"), indent=1)
    rc, out = cli("--json", "setup", "review", "--file", draft, "--password-stdin", stdin=pw + "\n", code=True)
    r = json.loads(out)
    write("setup", "serendip setup review (the draft: default providers, no packages, admin, the recommended HTTPS)", r)
    check("the review passes", r.get("ok") is True, r.get("failures"))
    t0 = time.time()
    rc, out = cli("setup", "confirm", "--file", draft, "--password-stdin", stdin=pw + "\n", code=True)
    write("setup", "serendip setup confirm (exit %d)" % rc, out)
    check("confirmed", rc == 0)
    last = [None]

    def installed():
        s = http("GET", API + "/v1/setup")[1] or {}
        if s.get("state") != last[0]:
            say("setup state:", s.get("state"), "after %d s" % (time.time() - t0))
            last[0] = s.get("state")
        return s if s.get("state") in ("installed", "done") else None
    until("installed", installed, 1800, 10)
    took = round(time.time() - t0)
    check("the platform installed", True, "%d s after confirm" % took)
    facts(installed_after=took)


def setup_after():
    """After the install: the setting Ready, finish, signed in."""
    t0 = time.time()
    v = until("the setting Ready", lambda: (lambda v: v if v["status"].get("observedGeneration") == v["generation"]
                                             and cond(v["status"].get("conditions")).get("status") == "True" else None)(setting()), 900, 5)
    write("setup", "the HTTPS setting once Ready (%d s after the install was)" % (time.time() - t0),
          {"generation": v["generation"], "spec": v["spec"], "conditions": conditions(v), "gatewayAddresses": v["status"].get("gatewayAddresses")})
    check("the setting is Ready on the address name with Serendip's CA", v["spec"].get("domainSource") == "addressName", v["spec"].get("domain"))
    c = cond(v["status"]["conditions"], "SingleNodeEndpoints")
    check("no Node joined yet: SingleNodeEndpoints False", c.get("status") == "False", c)
    rc, out = cli("setup", "finish")
    write("setup", "serendip setup finish (exit %d)" % rc, out)
    s = http("GET", API + "/v1/setup")[1]
    check("setup is done", s.get("state") == "done", s)


def channel():
    p = ip("p")
    text = """set -e
sudo install -d -m 0755 /var/lib/serendip/agent-bin
sudo install -m 0755 /usr/local/bin/serendip-agent /var/lib/serendip/agent-bin/serendip-agent-linux-amd64
if ! sudo grep -q '^SERENDIP_AGENT_ADDR=' %(env)s; then
  printf 'SERENDIP_AGENT_ADDR=%(p)s:8089\\nSERENDIP_AGENT_BINARIES=/var/lib/serendip/agent-bin\\n' | sudo tee -a %(env)s >/dev/null
fi
sudo systemctl restart serendipd
sudo grep -E '^SERENDIP_AGENT_' %(env)s
""" % {"env": ENVFILE, "p": p}
    rc, out = script("p", text)
    write("channel", "the agent channel turned on (operations.md, \"Turning on the agent channel\"): two lines in the environment file, a restart", out)
    t0 = time.time()

    def serving():
        st, r, _ = http("GET", API + "/v1/readiness", token=token())
        e = (r or {}).get("agentChannel") if isinstance(r, dict) else None
        return e if e and e.get("reason") == "Serving" else None
    e = until("the agent channel serving", serving, 300, 3)
    write("channel", "GET /v1/readiness: the agentChannel entry (%d s after the restart)" % (time.time() - t0), e)
    check("the agent channel serves", e.get("ready") is True, e.get("message"))
    ca, ca_sha = internal_ca()
    facts(ca_sha256=ca_sha)
    scp(ca, "n2", "t020-ca.pem")
    seen = cert_seen("n2", "%s:8089" % p)
    write("channel", "the channel's certificate as t034-n2 sees it (openssl s_client)", seen)
    v = ssh("n2", "openssl s_client -connect %s:8089 </dev/null -CAfile t020-ca.pem -verify_ip %s -verify_return_error 2>&1 | grep -E 'Verify return code|verify error'" % (p, p), ok=False).stdout.strip()
    write("channel", "verified from t034-n2 with the internal CA alone and the address", v)
    check("the channel's certificate names the address and verifies with the internal CA alone", "IP Address:" + p in seen and "0 (ok)" in v, v)
    plain = ssh("n2", "curl -s -o /dev/null -w '%%{http_code}' http://%s:8089/agent/install.sh" % p, ok=False).stdout
    check("over plain HTTP the channel serves no install script", plain == "403", plain)
    c, took = single("False", 0, 60)
    check("no Node yet: SingleNodeEndpoints False", c.get("status") == "False", c.get("message"))


def run_printed(host, line):
    """Runs the printed command as it is, in bash; answers the exit code of curl and of sh, and the output."""
    rc, out = script(host, line + '\necho "exit statuses: curl ${PIPESTATUS[0]}, sh ${PIPESTATUS[1]}"')
    m = re.search(r"exit statuses: curl (\d+), sh (\d+)", out)
    return (int(m.group(1)), int(m.group(2))) if m else (None, None), out


def adopt():
    line, c, pin, iid, out = invite("t020-p", "controlPlane")
    write("adopt", "serendip node invite create --name t020-p --role controlPlane", out)
    (curl, sh), out = run_printed("p", line)
    write("adopt", "the printed command, run on t034-p itself", out)
    check("t034-p asked to join", curl == 0 and sh == 0, (curl, sh))
    n = until("t034-p's join request", lambda: node_named("t034-p"), 120, 3)
    rc, out = approve(n, "controlPlane", ip("p"))
    write("adopt", "serendip node approve-join (t034-p) --role controlPlane --address <its address> (exit %d)" % rc, out)
    n, took = joined("t034-p", 600)
    write("adopt", "the Node, %d s after the approval" % took, node_row(n))
    check("t034-p Joined, its first use of the channel over TLS recorded", n["status"].get("phase") == "Joined" and n["status"].get("agentTlsSince"), node_row(n))
    c, took = single("False", 1)
    write("adopt", "SingleNodeEndpoints with one Node", c)
    check("one Node: SingleNodeEndpoints False (OneNode)", c.get("status") == "False" and c.get("reason") == "OneNode", c.get("message"))


def agent_kept(host):
    """What the agent keeps after joining: the channel's CA (the API's), the https address, the unit running."""
    p = ip("p")
    kept = ssh(host, "sudo ls -la /var/lib/serendip-agent; echo; sudo cat /var/lib/serendip-agent/ca.pem | openssl x509 -outform der | sha256sum; "
                     "sudo openssl x509 -in /var/lib/serendip-agent/ca.pem -noout -subject -issuer -nameopt RFC2253; "
                     "echo node.json:; sudo cat /var/lib/serendip-agent/node.json; echo; systemctl is-active serendip-agent").stdout
    write("join" if host == "n2" else "impostor", "what the agent kept on t034-%s (the credential file not read)" % host, kept)
    state = json.loads(kept.split("node.json:", 1)[1].rsplit("\n", 2)[0])
    check("t034-%s's agent kept the channel's CA (ca.pem, the one the API serves) and the https address" % host,
          facts()["ca_sha256"] in kept and state.get("server") == "https://%s:8089" % p and kept.rstrip().endswith("active"), state.get("server"))


def join():
    p = ip("p")
    before = ssh("n2", "ls -la /var/lib/serendip-agent /usr/local/bin/serendip-agent /etc/systemd/system/serendip-agent.service 2>&1", ok=False).stdout
    write("join", "t034-n2 before: no agent, no state, no unit", before)
    line, c, pin, iid, out = invite("t020-n2", "worker")
    write("join", "serendip node invite create --name t020-n2 --role worker: the printed command", out)
    seen = pin_seen("n2", "%s:8089" % p)
    write("join", "the pin in the command, and the SHA-256 of the key t034-n2 sees on the channel", {"command": pin, "seen from t034-n2": seen})
    check("the printed command pins the key the channel answers with", pin == seen, pin)
    check("the command is curl with the pin, then sh with the code", line.startswith("curl -fsSL --insecure --pinnedpubkey 'sha256//") and
          ("https://%s:8089/agent/install.sh | sudo sh -s -- " % p) in line, line)
    t0 = time.time()
    (curl, sh), out = run_printed("n2", line)
    write("join", "the printed command, run on t034-n2 as it is (%d s)" % (time.time() - t0), out)
    check("curl and the install script succeeded on t034-n2", curl == 0 and sh == 0, (curl, sh))
    check("the script said which CA it trusts, by its SHA-256", facts()["ca_sha256"] in out, facts()["ca_sha256"][:16])
    agent_kept("n2")
    inv = invitation(iid)
    check("the invitation is used, by the new Node", inv["phase"] == "Used" and inv["usedBy"], inv)
    n = until("t034-n2's join request", lambda: node_named("t034-n2"), 120, 3)
    rc, out = approve(n, "worker", ip("n2"))
    write("join", "serendip node approve-join (t034-n2) --role worker --address <its address> (exit %d)" % rc, out)
    n, took = joined("t034-n2", 900)
    write("join", "the Node, %d s after the approval" % took, node_row(n))
    check("t034-n2 Joined as a worker, over TLS", n["status"].get("phase") == "Joined" and n["status"].get("agentTlsSince"), node_row(n))
    code, out = cli("node", "list")
    write("join", "serendip node list", out)
    check("serendip node list shows both Nodes on tls", code == 0 and len(re.findall(r"channel tls", out)) == 2, out.count("channel tls"))
    k = kube("get", "nodes", "-o", "wide").stdout
    write("join", "kubectl get nodes -o wide (on t034-p)", k)
    log = ssh("n2", "sudo journalctl -u serendip-agent -o cat --no-pager | tail -25").stdout
    write("join", "t034-n2's agent log (the last 25 lines)", log)
    c, took = single("True", 2)
    write("join", "SingleNodeEndpoints with two Nodes (%d s after the join)" % took, c)
    check("two Nodes: SingleNodeEndpoints True, naming the domain and the count", c.get("status") == "True" and c.get("message", "").startswith("2 Nodes run"), c.get("message"))


IMPOSTOR_DIR = "/home/ubuntu/t020"
MARKER = "/tmp/t020-impostor-ran"
REDIRECT = "sudo iptables -t nat -%s OUTPUT -p tcp -d {p} --dport 8089 -j REDIRECT --to-ports 18089"


def mark(host, title):
    """A section line in the impostor's log, so each try's connections are told apart."""
    ssh(host, "printf '\\n---- %%s\\n' %s >> %s/impostor.log" % (shlex.quote(title), IMPOSTOR_DIR))


def section(host, title):
    return ssh(host, "cat %s/impostor.log" % IMPOSTOR_DIR).stdout.split("---- " + title, 1)[1].split("\n---- ", 1)[0]


def nothing_left(host):
    return ssh(host, "ls %s 2>&1; sudo ls /var/lib/serendip-agent /usr/local/bin/serendip-agent /etc/systemd/system/serendip-agent.service 2>&1" % MARKER, ok=False).stdout


def impostor_up(host, ev):
    """On host: the look-alike certificate (the real one's subject, issuer name, address and critical SAN; another
    key, from another CA), the impostor started, the channel's address redirected to it."""
    p = ip("p")
    target = "%s:8089" % p
    ssh(host, "mkdir -p %s" % IMPOSTOR_DIR)
    scp(os.path.join(HERE, "t020-impostor.py"), host, IMPOSTOR_DIR + "/impostor.py")
    scp(os.path.join(WORK, "internal-ca.pem"), host, IMPOSTOR_DIR + "/real-ca.pem")
    real = cert_seen(host, target)
    real_pin = pin_seen(host, target)
    subj = lambda s: "/" + "/".join(reversed([x.strip() for x in re.split(r"(?<!\\),", s)])) if s else "/"
    leaf_subject = re.search(r"^subject=(.*)$", real, re.M).group(1).strip()
    ca_subject = ssh(host, "openssl x509 -in %s/real-ca.pem -noout -subject -nameopt RFC2253" % IMPOSTOR_DIR).stdout.split("=", 1)[1].strip()
    algo = ssh(host, "openssl s_client -connect %s </dev/null 2>/dev/null | openssl x509 -noout -text | grep -m1 'Public Key Algorithm'" % target).stdout
    newkey = "-newkey ec -pkeyopt ec_paramgen_curve:P-256" if "id-ecPublicKey" in algo else "-newkey rsa:2048"
    crit = "critical," if "Subject Alternative Name: critical" in real else ""
    text = """set -e
cd %(d)s
rm -f impostor.log %(marker)s
openssl req -x509 %(newkey)s -nodes -keyout fake-ca.key -out fake-ca.pem -days 30 -subj '%(ca_subj)s' \\
  -addext basicConstraints=critical,CA:TRUE -addext keyUsage=critical,keyCertSign,cRLSign 2>/dev/null
openssl req -new %(newkey)s -nodes -keyout leaf.key -out leaf.csr -subj '%(leaf_subj)s' 2>/dev/null
printf 'subjectAltName=%(crit)sIP:%(p)s\\nkeyUsage=critical,digitalSignature,keyEncipherment\\nextendedKeyUsage=serverAuth\\n' > leaf.ext
openssl x509 -req -in leaf.csr -CA fake-ca.pem -CAkey fake-ca.key -CAcreateserial -days 30 -extfile leaf.ext -out leaf.pem 2>/dev/null
cat leaf.pem fake-ca.pem > chain.pem
systemctl is-active -q t020-impostor && sudo systemctl stop t020-impostor || true
sudo systemctl reset-failed t020-impostor 2>/dev/null || true
sudo systemd-run --unit t020-impostor --uid ubuntu python3 -I %(d)s/impostor.py %(d)s/chain.pem %(d)s/leaf.key 18089 %(d)s/impostor.log %(marker)s >/dev/null 2>&1
sleep 1
%(check)s 2>/dev/null || %(add)s
sudo iptables -t nat -S OUTPUT | grep 18089
""" % {"d": IMPOSTOR_DIR, "marker": MARKER, "newkey": newkey, "ca_subj": subj(ca_subject), "leaf_subj": subj(leaf_subject), "p": p, "crit": crit,
       "check": REDIRECT.format(p=p) % "C", "add": REDIRECT.format(p=p) % "A"}
    rc, out = script(host, text)
    if rc != 0:
        raise SystemExit("the impostor didn't start: " + scrub(out))
    write(ev, "on t034-%s: the impostor's look-alike certificate made, the impostor started, %s redirected to it (iptables)" % (host, target), out)
    mark(host, "the harness's own looks at what answers (openssl s_client, sending nothing)")
    fake = cert_seen(host, target)
    fake_pin = pin_seen(host, target)
    write(ev, "the channel's certificate as t034-%s saw it before the redirect, and what answers there now" % host,
          {"real": real, "real key (pin form)": real_pin, "impostor": fake, "impostor's key (pin form)": fake_pin})
    strip = lambda s: [l for l in s.splitlines() if not l.lower().startswith(("sha256 fingerprint", "notbefore", "notafter"))]
    check("the impostor's certificate has the real one's subject, issuer name and address, with another key",
          strip(fake) == strip(real) and fake_pin != real_pin, strip(fake))
    return target


def refusals(host, ev, name):
    """Criterion 9's three refusals on host, the impostor answering: answers the printed command, its code and the
    invitation's ID, the invitation still unspent."""
    p = ip("p")
    before = nothing_left(host)
    write(ev, "t034-%s before: no marker, no agent, no state, no unit" % host, before)
    check("t034-%s has no agent, state or unit before" % host, before.count("No such file or directory") == 4)
    line, c, pin, iid, out = invite(name, "worker")
    write(ev, "serendip node invite create --name %s --role worker: the printed command" % name, out)

    # 1. The printed command.
    mark(host, "1. the printed command")
    (curl, sh), out = run_printed(host, line)
    write(ev, "1. the printed command, run on t034-%s as it is, with the impostor answering" % host, out)
    check("1. curl refused the impostor's key (exit 90: the pinned key doesn't match); sh was handed nothing", curl == 90 and sh == 0, (curl, sh))
    sec = section(host, "1. the printed command")
    write(ev, "1. the impostor's log for this try", sec)
    check("1. curl ended the connection after the handshake without one byte of HTTP: no request reached the impostor",
          "REQUEST RECEIVED" not in sec and ("NO REQUEST" in sec or "NOT completed" in sec), sec.count("connection from"))
    left = nothing_left(host)
    check("1. nothing was downloaded or run: no marker, no agent, no state, no unit", left.count("No such file or directory") == 4, left.count("No such file"))
    inv = invitation(iid)
    check("1. the invitation is unspent", inv["phase"] == "Active" and not inv["usedBy"], inv)

    # 2. The install script, fetched through the real channel, then run against the impostor.
    fetch = re.sub(r"\| sudo sh -s -- \S+$", "-o %s/install.sh" % IMPOSTOR_DIR, line)
    rc, out = script(host, "set -e\n%s\n%s\n%s\ngrep -c '' %s/install.sh" % (REDIRECT.format(p=p) % "D", fetch, REDIRECT.format(p=p) % "A", IMPOSTOR_DIR))
    check("2. the install script fetched through the real channel with the command's pin (the redirect lifted, then put back)", rc == 0, out[-60:])
    mark(host, "2. the install script run against the impostor")
    rc, out = script(host, "sudo sh %s/install.sh %s; echo \"install script ended with $?\"" % (IMPOSTOR_DIR, c))
    write(ev, "2. the install script (from the real channel) run on t034-%s with the code, the impostor answering" % host, out)
    check("2. its download, trusting the channel's CA alone, refused the impostor", "the download failed" in out and "ended with 1" in out,
          out.splitlines()[-1] if out else "")
    sec = section(host, "2. the install script run against the impostor")
    check("2. the handshake didn't complete: no request reached the impostor", "REQUEST RECEIVED" not in sec and "NOT completed" in sec, sec.strip()[-120:])

    # 3. The agent's join, straight at the impostor, with the CA and SHA-256 the script names.
    if not os.path.exists(os.path.join(WORK, "serendip-agent")):
        run("scp", "-q", "-F", SSHCFG, "ubuntu@p:/usr/local/bin/serendip-agent", os.path.join(WORK, "serendip-agent"))
    scp(os.path.join(WORK, "serendip-agent"), host, IMPOSTOR_DIR + "/serendip-agent")
    mark(host, "3. the agent join against the impostor")
    text = """cd %(d)s
chmod 0755 serendip-agent
sed -n "/<<'SERENDIP_CA'/,/^SERENDIP_CA/p" install.sh | sed '1d;$d' > script-ca.pem
sha=$(sed -n "s/^CA_SHA256='\\(.*\\)'$/\\1/p" install.sh)
echo "the script's CA: $(openssl x509 -in script-ca.pem -outform der | sha256sum | cut -c1-64), named $sha"
sudo ./serendip-agent join %(code)s --server https://%(p)s:8089 --ca-file script-ca.pem --ca-sha256 "$sha" --state-dir %(d)s/state
echo "join ended with $?"
sudo ls -la %(d)s/state 2>&1
""" % {"d": IMPOSTOR_DIR, "code": c, "p": p}
    rc, out = script(host, text)
    write(ev, "3. serendip-agent join with the script's CA, straight at the channel's address (the impostor answering)", out)
    check("3. the agent refused the impostor's certificate (another CA) and kept no state",
          re.search(r"join ended with [1-9]", out) and "unknown authority" in out and "credential" not in out and "node.json" not in out,
          out.splitlines()[-3:])
    sec = section(host, "3. the agent join against the impostor")
    check("3. the handshake didn't complete: no request reached the impostor", "REQUEST RECEIVED" not in sec and "NOT completed" in sec, sec.strip()[-120:])

    whole = ssh(host, "cat %s/impostor.log" % IMPOSTOR_DIR).stdout
    left = nothing_left(host)
    write(ev, "the impostor's whole log after the three tries, then the marker and the agent's files", whole + "\n" + left)
    check("no request reached the impostor in any try", "REQUEST RECEIVED" not in whole.split("---- 1. the printed command", 1)[1])
    check("nothing was installed or run on t034-%s" % host, left.count("No such file or directory") == 4)
    inv = invitation(iid)
    check("the invitation is still unspent after the three tries", inv["phase"] == "Active" and not inv["usedBy"], inv)
    journal = ssh("p", "sudo journalctl -u serendipd -o cat --since '-15 min' --no-pager | grep -i -E 'join|invitation|agent channel' | tail -20", ok=False).stdout
    write(ev, "serendipd's log lines about joins in the last 15 minutes", journal or "(none)")
    return line, c, iid


def impostor_down(host):
    p = ip("p")
    rc, out = script(host, "%s; sudo systemctl stop t020-impostor; sudo iptables -t nat -S OUTPUT | grep -c 18089 || true" % (REDIRECT.format(p=p) % "D"))
    check("the redirect removed and the impostor stopped", out.strip().endswith("0"), out)


def impostor():
    """On t034-n3 (ran first): the refusals, then the same command joins."""
    impostor_up("n3", "impostor")
    line, c, iid = refusals("n3", "impostor", "t020-n3")
    impostor_down("n3")
    (curl, sh), out = run_printed("n3", line)
    write("impostor", "the same printed command again, the real channel answering", out)
    check("the same command joins: the code had never been sent", curl == 0 and sh == 0, (curl, sh))
    agent_kept("n3")
    inv = invitation(iid)
    check("the invitation is used now", inv["phase"] == "Used", inv)
    n = until("t034-n3's join request", lambda: node_named("t034-n3"), 120, 3)
    rc, out = approve(n, "worker", ip("n3"))
    write("impostor", "serendip node approve-join (t034-n3) --role worker --address <its address> (exit %d)" % rc, out)
    n, took = joined("t034-n3", 900)
    write("impostor", "the Node, %d s after the approval" % took, node_row(n))
    check("t034-n3 Joined as a worker, over TLS", n["status"].get("phase") == "Joined" and n["status"].get("agentTlsSince"), node_row(n))
    c, took = single("True", 3)
    write("impostor", "SingleNodeEndpoints with three Nodes", c)
    check("three Nodes: SingleNodeEndpoints True", c.get("status") == "True" and c.get("message", "").startswith("3 Nodes run"), c.get("message"))


def refusal():
    """On t034-n4, a fresh machine that never joins: the refusals again with the harness's looks sending nothing and
    each try in its own section of the impostor's log; then the invitation revoked."""
    ip("n4")
    pub = ssh("n4", "curl -fsS -H Metadata-Flavor:Google http://metadata.google.internal/computeMetadata/v1/instance/network-interfaces/0/access-configs/0/external-ip").stdout.strip()
    if pub not in facts()["public"]:
        facts(public=facts()["public"] + [pub])
        _addresses()
    impostor_up("n4", "refusal")
    line, c, iid = refusals("n4", "refusal", "t020-n4")
    impostor_down("n4")
    code, out = cli("node", "invite", "revoke", iid)
    write("refusal", "serendip node invite revoke (t020-n4) (exit %d)" % code, out)
    inv = invitation(iid)
    check("the unspent invitation revoked", inv["phase"] == "Revoked", inv)


def report():
    v = setting()
    write("report", "GET /v1/platform/https: the spec and conditions", {"spec": v["spec"], "conditions": conditions(v)})
    c = cond(v["status"]["conditions"], "SingleNodeEndpoints")
    check("API: SingleNodeEndpoints True, the names on one machine (OneMachine)", c.get("status") == "True" and c.get("reason") == "OneMachine", c.get("message"))
    code, out = cli("https", "show")
    write("report", "serendip https show (exit %d)" % code, out)
    check("CLI: serendip https show says so", code == 0 and "point at one machine's address" in out)
    code, out = cli("node", "list")
    write("report", "serendip node list", out)
    check("three Nodes, each on tls", code == 0 and out.count("channel tls") == 3, out.count("channel tls"))
    write("report", "kubectl get nodes -o wide (on t034-p)", kube("get", "nodes", "-o", "wide").stdout)


def leaks():
    vals = [v for v in _secrets if len(v) >= 12]
    path = os.path.join(WORK, "leak-values.txt")
    with open(path, "w", newline="\n") as f:
        f.write("\n".join(vals) + "\n")
    for h, units in (("p", "serendipd serendip-agent"), ("n2", "serendip-agent"), ("n3", "serendip-agent")):
        scp(path, h, "/tmp/t020-leaks")
        u = " ".join("-u " + x for x in units.split())
        r = ssh(h, "n=$(sudo journalctl %s -o cat --no-pager | grep -c -F -f /tmp/t020-leaks); lines=$(sudo journalctl %s -o cat --no-pager | wc -l); "
                   "rm -f /tmp/t020-leaks; echo \"$n $lines\"" % (u, u), ok=False).stdout.split()
        check("no test secret in t034-%s's journal (%s)" % (h, units), r and r[0] == "0", "%s of %s lines" % (r[0], r[1]) if len(r) == 2 else r)
    os.remove(path)


def walk():
    """Criterion 17 in the console: t020-walk.mjs through an SSH SOCKS proxy on t034-p, accepting only the
    console's and the wildcard's keys (read here on t034-p)."""
    d = ip("p").replace(".", "-") + ".sslip.io"
    spki = []
    for name in (d, "identity." + d):
        spki.append(ssh("p", "openssl s_client -connect %s:443 -servername %s </dev/null 2>/dev/null | openssl x509 -pubkey -noout "
                             "| openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | base64" % (ip("p"), name)).stdout.strip())
    write("report", "the keys the console walk accepts (SHA-256 of each key, base64): the console's, the wildcard's (sign-in)", spki)
    proxy = subprocess.Popen(["ssh", "-F", SSHCFG, "-o", "ExitOnForwardFailure=yes", "-N", "-D", "127.0.0.1:11080", "p"],
                             stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        until("the SOCKS proxy", lambda: socket.create_connection(("127.0.0.1", 11080), 2).close() or True, 60, 0.5)
        r = subprocess.run(["node", os.path.join(HERE, "t020-walk.mjs"), HERE, WORK, "11080", ",".join(spki)], capture_output=True, timeout=600)
        out = r.stdout.decode("utf-8", "replace")
        say("t020-walk.mjs:\n" + out.strip())
        check("the console walk passed (t020-walk.log)", r.returncode == 0, out.strip().splitlines()[-1] if out.strip() else r.stderr.decode()[-300:])
    finally:
        proxy.terminate()


STAGES = {"kept": lambda: agent_kept("n2"), "serve": serve, "install": install, "setup": setup, "setup-after": setup_after, "channel": channel, "adopt": adopt,
          "join": join, "impostor": impostor, "refusal": refusal, "report": report, "walk": walk, "leaks": leaks}

if __name__ == "__main__":
    bad = [s for s in sys.argv[2:] if s not in STAGES]
    if bad or len(sys.argv) < 3:
        raise SystemExit("stages: " + " ".join(STAGES))
    tunnel = any(s not in ("serve", "install") for s in sys.argv[2:])
    for s in sys.argv[2:]:
        say("==== stage", s)
        with Tunnel() if tunnel else contextlib.nullcontext():
            STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
