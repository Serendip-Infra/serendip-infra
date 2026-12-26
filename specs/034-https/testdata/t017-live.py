"""Spec 034 T017, the live check: the platform backup carries the
certificates' Secrets, and a restore onto a new cluster serves certificates
from the same CA (criterion 14).

    python -I t017-live.py WORKDIR STAGE...

Stages, in order:
  garage   the S3 store t034-garage, new, in a container on the desktop,
           reached by pods and this machine at 192.168.56.1:3900
  source   on the bed (serendip-t034, T017's serendipd running): what's true
           before (the internal CA's SHA-256, OpenBao's CA, the certificates
           https://t034.test and https://identity.t034.test serve, checked
           with the CA alone), then a vault on t034-garage
  backup   the platform backup's policy, its recovery kit, one platform
           backup, and the host part's files
  -- by hand: the bed's serendipd stopped, then `docker stop
     serendip-t034-control-plane` (memory: one platform at a time) --
  target   a new kind cluster serendip-t034r (the bed's ports: 80 and 443),
           wired to the registry caches; an empty state folder
  restore  `serendipd restore` onto it, answering "restore"; the restored CA
           in the new cluster, before serendipd ever ran there
  start    the restored settings with this machine's, then serendipd,
           paused, until the platform services are ready; OpenBao's
           certificate from the restored CA, and the CA's certificate the
           same byte for byte once cert-manager ran
  resume   the review and the resume; the HTTPS setting until Ready
  check    the certificates the new cluster serves for t034.test and
           identity.t034.test, verified by a client holding only the source's
           CA (Python's ssl, and curl --cacert)
  cleanup  serendipd stopped, the cluster and t034-garage removed
  -- by hand: the bed started again --

Test values (the kit, the vault's keys, Garage's keys) stay in WORKDIR,
never in this log: the log says whether things match, with fingerprints of
certificates, which are public. The admin's password is the bed's
(D:\\t034\\state\\admin-password.txt): the restore brings the sign-in data
back.
"""
import base64, hashlib, json, os, re, secrets, socket, ssl, subprocess, sys, time, urllib.error, urllib.parse, urllib.request

WORK = os.path.abspath(sys.argv[1])
HERE = os.path.dirname(os.path.abspath(__file__))
LOG = os.path.join(HERE, "t017-live.txt")
DOMAIN = "t034.test"
BIN = os.environ.get("T017_BIN", r"D:\t034\serendipd-t017.exe")
SRC_STATE = r"D:\t034\state"
SRC_KC = os.path.join(SRC_STATE, "kubeconfig")
PASSWORD_FILE = os.path.join(SRC_STATE, "admin-password.txt")
TGT_CLUSTER = "serendip-t034r"
TGT = os.path.join(WORK, "target")
TGT_KC, TGT_DB, TGT_CREDS = os.path.join(TGT, "kubeconfig"), os.path.join(TGT, "serendip.db"), os.path.join(TGT, "openbao.json")
API = "http://127.0.0.1:8098"
GARAGE_DIR = os.path.join(WORK, "garage")
ENDPOINT = "http://192.168.56.1:3900"
KIT = os.path.join(WORK, "kit.txt")
SRC_CA = os.path.join(WORK, "source-ca.pem")
CACHE = os.path.normpath(os.path.join(HERE, "..", "..", "..", "profiles", "edge-1", "bench", "registry-cache.sh"))
PF_PORT = 18097
BASH = r"C:\Program Files\Git\bin\bash.exe"  # not WSL's, which Python finds first
failures = []

# t034.test and *.t034.test -> 127.0.0.1 (the hosts file says so too): the host's 443 -> node 30443.
_gai = socket.getaddrinfo
socket.getaddrinfo = lambda host, *a, **k: _gai("127.0.0.1" if isinstance(host, str) and (host == DOMAIN or host.endswith("." + DOMAIN)) else host, *a, **k)


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(LOG, "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def check(what, ok, detail=""):
    say(("PASS " if ok else "FAIL ") + what + ("" if detail in ("", None) else " (%s)" % detail))
    if not ok:
        failures.append(what)


def facts(**new):
    path = os.path.join(WORK, "facts.json")
    f = json.load(open(path)) if os.path.exists(path) else {}
    if new:
        f.update(new)
        json.dump(f, open(path, "w"), indent=1)
    return f


def run(*args, ok=True, stdin=None, env=None):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", errors="replace", input=stdin, env=env)
    if ok and r.returncode != 0:
        raise SystemExit("%s: exit %d: %s" % (" ".join(args[:4]), r.returncode, (r.stderr or r.stdout)[-600:]))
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
            raise TimeoutError("gave up waiting for %s after %d s" % (what, limit))  # an outer until tries again
        time.sleep(every)


def kube(kc, *args, ok=True):
    return run("kubectl", "--kubeconfig", kc, *args, ok=ok)


def secret_field(kc, name, key, ns="serendip-system"):
    r = kube(kc, "get", "secret", "-n", ns, name, "-o", "jsonpath={.data.%s}" % key.replace(".", "\\."), ok=False)
    return base64.b64decode(r.stdout) if r.returncode == 0 and r.stdout else None


def pem_sha256(pem):
    """The SHA-256 of a PEM's first certificate, in hex: what the CLI and the agents pin."""
    if not pem:
        return None
    m = re.search(rb"-----BEGIN CERTIFICATE-----(.+?)-----END CERTIFICATE-----", pem, re.S)
    return hashlib.sha256(base64.b64decode(b"".join(m.group(1).split()))).hexdigest() if m else None


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


OPENER = urllib.request.build_opener(NoRedirect)


def http(method, url, body=None, token=None, form=False):
    data, headers = None, {}
    if body is not None:
        data = urllib.parse.urlencode(body).encode() if form else json.dumps(body).encode()
        headers["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    try:
        r = OPENER.open(urllib.request.Request(url, data=data, method=method, headers=headers), timeout=60)
        st, raw, h = r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        st, raw, h = e.code, e.read(), e.headers
    try:
        b = json.loads(raw) if raw else None
    except ValueError:
        b = raw.decode(errors="replace")
    return st, b, h


# --- signing in, through a port-forward to ThunderID (whatever its routes) ---
class Forward:
    def __init__(self, kc):
        self.kc = kc

    def __enter__(self):
        self.p = subprocess.Popen(["kubectl", "--kubeconfig", self.kc, "port-forward", "-n", "serendip-identity", "svc/thunderid-service", "%d:8090" % PF_PORT],
                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        until("the port-forward", lambda: "Forwarding" in (self.p.stdout.readline() or ""), 30, 0)
        return "http://127.0.0.1:%d" % PF_PORT

    def __exit__(self, *a):
        self.p.terminate()


def sign_in(base):
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = "http://127.0.0.1:8250/callback"
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": redirect, "scope": "openid profile", "state": "s",
         "code_challenge": challenge, "code_challenge_method": "S256"}
    _, _, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                       "inputs": {"username": "admin", "password": open(PASSWORD_FILE).read().strip()}})
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(cb["redirect_uri"]).query)["code"][0]
    _, tok, _ = http("POST", base + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "serendip", "code": code,
                                                      "redirect_uri": redirect, "code_verifier": verifier}, form=True)
    return tok["access_token"]


_TOKEN = {}


def token(kc):
    """A token serendipd takes now; signed in again after a 401 (the issuer moves on a resume)."""
    t = _TOKEN.get(kc)
    if t and http("GET", API + "/v1/platform/https", token=t)[0] != 401:
        return t
    with Forward(kc) as base:
        _TOKEN[kc] = sign_in(base)
    return _TOKEN[kc]


def api(kc, method, path, body=None, want=2):
    st, b, _ = http(method, API + path, body, token=token(kc))
    if st // 100 != want:
        raise SystemExit("%s %s: %s %s" % (method, path, st, str(b)[:400]))
    return b


def cond(o, t="Ready"):
    return next((c for c in ((o or {}).get("status") or {}).get("conditions") or [] if c.get("type") == t), {})


# --- TLS as a client that holds only the source's CA ---------------------------
def served(name, cafile=None):
    """The leaf name's TLS answers with (its SHA-256, issuer CN), and whether it verified against cafile alone."""
    raw = ssl.create_default_context()
    raw.check_hostname, raw.verify_mode = False, ssl.CERT_NONE
    with socket.create_connection((name, 443), timeout=15) as s, raw.wrap_socket(s, server_hostname=name) as t:
        der = t.getpeercert(binary_form=True)
    p = subprocess.run(["openssl", "x509", "-noout", "-issuer", "-subject", "-enddate"], input=ssl.DER_cert_to_PEM_cert(der).encode(), capture_output=True)
    info = " ".join(p.stdout.decode().split())
    verified, why = None, ""
    if cafile:
        ctx = ssl.create_default_context(cafile=cafile)  # cafile alone: the machine's roots aren't loaded
        try:
            with socket.create_connection((name, 443), timeout=15) as s, ctx.wrap_socket(s, server_hostname=name):
                verified = True
        except ssl.SSLError as e:
            verified, why = False, str(e)
    return hashlib.sha256(der).hexdigest(), info, verified, why


# --- stages ---------------------------------------------------------------------
def garage():
    if "t034-garage" in run("docker", "ps", "-a", "--format", "{{.Names}}").stdout.split():
        raise SystemExit("t034-garage exists")
    os.makedirs(GARAGE_DIR, exist_ok=True)
    toml = os.path.join(GARAGE_DIR, "garage.toml")
    open(toml, "w", newline="\n").write("""metadata_dir = "/var/lib/garage/meta"
data_dir = "/var/lib/garage/data"
db_engine = "sqlite"
replication_factor = 1
rpc_bind_addr = "[::]:3901"
rpc_public_addr = "127.0.0.1:3901"
rpc_secret = "%s"

[s3_api]
s3_region = "garage"
api_bind_addr = "[::]:3900"
root_domain = ".s3.garage.localhost"
""" % secrets.token_hex(32))
    keys = {"access": "GK" + secrets.token_hex(12), "secret": secrets.token_hex(32), "bucket": "t034-backups"}
    json.dump(keys, open(os.path.join(GARAGE_DIR, "keys.json"), "w"))
    run("docker", "run", "-d", "--name", "t034-garage", "-p", "3900:3900", "-v", toml.replace("\\", "/") + ":/etc/garage.toml", "dxflrs/garage:v2.6.0")

    def g(*a, ok=True):
        return run("docker", "exec", "t034-garage", "/garage", *a, ok=ok)
    node = until("garage answers", lambda: (lambda r: r.returncode == 0 and re.search(r"^([0-9a-f]{16})\s", r.stdout, re.M))(g("status", ok=False)), 60, 1).group(1)
    g("layout", "assign", "-z", "dc1", "-c", "10G", node)
    g("layout", "apply", "--version", "1")
    g("key", "import", "--yes", "-n", "t017", keys["access"], keys["secret"])
    g("bucket", "create", keys["bucket"])
    g("bucket", "allow", "--read", "--write", "--owner", keys["bucket"], "--key", keys["access"])
    st = run("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", ENDPOINT + "/", ok=False).stdout
    check("the vault's store answers at " + ENDPOINT, st in ("200", "403"), st)


def source():
    say("== source: the bed, before")
    ca = secret_field(SRC_KC, "serendip-internal-ca", "tls.crt")
    open(SRC_CA, "wb").write(ca)
    ca_sha = pem_sha256(ca)
    key_sha = hashlib.sha256(secret_field(SRC_KC, "serendip-internal-ca", "tls.key")).hexdigest()
    bao_ca = pem_sha256(secret_field(SRC_KC, "openbao-tls", "ca.crt"))
    say("the internal CA's certificate SHA-256:", ca_sha)
    check("OpenBao's certificate is from that CA", bao_ca == ca_sha, bao_ca)
    st, https, _ = http("GET", API + "/v1/platform/https", token=token(SRC_KC))
    spec = (https or {}).get("spec") or {}
    say("the HTTPS setting:", spec.get("domain"), spec.get("domainSource"), spec.get("certificateSource"), "Ready", cond(https).get("status"))
    leaves = {}
    for name in (DOMAIN, "identity." + DOMAIN):
        sha, info, ok, why = served(name, SRC_CA)
        leaves[name] = sha
        say("served at https://%s: leaf %s; %s" % (name, sha[:16], info))
        check("https://%s verifies against the internal CA alone" % name, ok, why)
    facts(ca_sha=ca_sha, ca_key_sha=key_sha, leaves_before=leaves)

    say("== source: a vault on t034-garage")
    keys = json.load(open(os.path.join(GARAGE_DIR, "keys.json")))
    tok = token(SRC_KC)
    sub = json.loads(base64.urlsafe_b64decode(tok.split(".")[1] + "==="))["sub"]
    roles = {r["spec"]["roleName"]: r["metadata"]["id"] for r in (lambda b: b.get("items", b) if isinstance(b, dict) else b)(api(SRC_KC, "GET", "/v1/authorization/roleDefinitions"))}
    st, b, _ = http("POST", API + "/v1/authorization/roleAssignments", {"metadata": {"name": "t017-secrets"},
                    "spec": {"principal": {"type": "person", "id": sub}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}}, token=tok)
    say("Secrets Officer for admin at /:", st)

    def secret(name, value):
        sid = api(SRC_KC, "POST", "/v1/secrets", {"metadata": {"name": name}, "spec": {"path": "t017/" + name}})["metadata"]["id"]
        until("Secrets Officer applies", lambda: http("POST", API + "/v1/secrets/%s/value" % sid, {"data": {"value": value}}, token=token(SRC_KC))[0] // 100 == 2, 60, 2)
        return sid
    access, secret_key = secret("t017-vault-access", keys["access"]), secret("t017-vault-secret", keys["secret"])
    prefix = "t017-" + secrets.token_hex(3)
    vault = api(SRC_KC, "POST", "/v1/backupvaults", {"metadata": {"name": prefix}, "spec": {"endpoint": ENDPOINT, "bucket": keys["bucket"], "prefix": prefix,
                "region": "garage", "accessKeySecretId": access, "secretKeySecretId": secret_key}})["metadata"]["id"]
    k = api(SRC_KC, "POST", "/v1/backupvaults/%s/key" % vault)["key"]
    open(os.path.join(WORK, "vault-key.txt"), "w").write(k)
    api(SRC_KC, "POST", "/v1/backupvaults/%s/confirmkey" % vault, {"lastCharacters": k[-9:]})
    until("the vault is Ready", lambda: cond(api(SRC_KC, "GET", "/v1/backupvaults/" + vault)).get("status") == "True", 300, 3)
    v = api(SRC_KC, "GET", "/v1/backupvaults/" + vault)
    say("the vault's conditions:", [(c["type"], c["status"], c.get("reason")) for c in v["status"].get("conditions") or []])
    facts(vault=vault, vault_secrets=[access, secret_key], prefix=prefix)


def backup():
    say("== backup")
    f = facts()
    api(SRC_KC, "PUT", "/v1/platformbackup/policy", {"metadata": {"name": "platform"},
        "spec": {"vault": f["vault"], "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 7}})
    text = api(SRC_KC, "POST", "/v1/platformbackup/policy/kit")["kit"]
    open(KIT, "w", encoding="utf-8", newline="\n").write(text)
    api(SRC_KC, "POST", "/v1/platformbackup/policy/confirmkit", {"lastCharacters": re.search(r"^check: (\S+)$", text, re.M).group(1)})
    say("the kit is in", KIT, "(not logged)")
    bid = api(SRC_KC, "POST", "/v1/platformbackup/backups")["metadata"]["id"]

    def settled():
        b = api(SRC_KC, "GET", "/v1/platformbackup/backups/" + bid)
        return b if b["status"].get("settled") else None
    b = until("the platform backup settles", settled, 1200, 3)
    st = b["status"]
    check("the platform backup succeeds", st.get("phase") == "Succeeded", cond(b).get("message"))
    parts = {p.get("part"): p.get("files") for p in st.get("parts") or []}
    say("parts and their files:", parts, "format", (st.get("versions") or {}).get("format"))
    check("the backup is of format 3", (st.get("versions") or {}).get("format") == 3)
    facts(backup=bid)


def target():
    if TGT_CLUSTER in run("kind", "get", "clusters").stdout.split():
        raise SystemExit(TGT_CLUSTER + " exists")
    if "serendip-t034-control-plane" in run("docker", "ps", "--format", "{{.Names}}").stdout.split():
        raise SystemExit("serendip-t034 still runs: stop it first (memory, and its ports)")
    if os.path.exists(TGT):
        raise SystemExit(TGT + " exists")
    os.makedirs(TGT)
    cfg = os.path.join(TGT, "kind.yaml")
    open(cfg, "w", newline="\n").write("""kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
  extraPortMappings:
  - {containerPort: 30080, hostPort: 80, listenAddress: "127.0.0.1"}
  - {containerPort: 30443, hostPort: 443, listenAddress: "127.0.0.1"}
containerdConfigPatches:
- |-
  [plugins."io.containerd.grpc.v1.cri".registry]
    config_path = "/etc/containerd/certs.d"
""")
    run(BASH, CACHE.replace("\\", "/"), "up")
    run("kind", "create", "cluster", "--name", TGT_CLUSTER, "--image", "kindest/node:v1.34.0", "--config", cfg, "--kubeconfig", TGT_KC, "--wait", "180s")
    run(BASH, CACHE.replace("\\", "/"), "wire", TGT_CLUSTER)
    r = kube(TGT_KC, "get", "secrets", "-A", "-o", "name")
    check("the new cluster holds none of Serendip's Secrets", "serendip" not in r.stdout, r.stdout.strip()[:200])
    say("cluster", TGT_CLUSTER, "made; state folder", TGT, "is empty but for kind.yaml and the kubeconfig")


def clean_env():
    return {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}


def restore():
    say("== restore")
    t0 = time.time()
    r = run(BIN, "restore", "--kit", facts().get("kit", KIT), "--kubeconfig", TGT_KC, "--db", TGT_DB, "--credentials", TGT_CREDS, ok=False, env=clean_env(), stdin="restore\n")
    out = r.stdout + r.stderr
    open(os.path.join(WORK, "restore.txt"), "w", encoding="utf-8").write(out)
    for line in out.splitlines():
        say("   | " + line)
    check("the restore finished", r.returncode == 0, "%d s, exit %d" % (time.time() - t0, r.returncode))
    f = facts()
    check("it restored the source's backup", f["backup"] in out)
    check("it says the certificates' Secrets are back", "the certificates' Secrets are back: serendip-internal-ca, serendip-acme-account" in out)
    check("the DNS credentials T003 made by hand (no Serendip label) weren't saved", "serendip-acme-dns" not in out)
    ca = secret_field(TGT_KC, "serendip-internal-ca", "tls.crt")
    key = secret_field(TGT_KC, "serendip-internal-ca", "tls.key")
    check("the new cluster's internal CA is the source's, before serendipd ran there", pem_sha256(ca) == f["ca_sha"], pem_sha256(ca))
    check("with the same key", key is not None and hashlib.sha256(key).hexdigest() == f["ca_key_sha"])
    r = kube(TGT_KC, "get", "secret", "-n", "serendip-system", "serendip-internal-ca", "-o", "jsonpath={.type} {.metadata.annotations.cert-manager\\.io/certificate-name} {.metadata.labels}")
    say("its type, cert-manager's certificate-name annotation and labels:", r.stdout)


def start():
    say("== start")
    env, kept = clean_env(), []
    for line in open(os.path.join(TGT, "restored-settings.env"), encoding="utf-8"):
        line = line.rstrip("\n")
        if not line or line.startswith("#"):
            continue
        k, v = line.split("=", 1)
        env[k] = v
        kept.append(k)
    say("restored settings kept:", sorted(kept))
    # This machine's own, which the restore leaves commented out (operations.md): the bed's values, since
    # the new cluster runs on the same desktop with the same ports.
    env.update(SERENDIP_KUBECONFIG=TGT_KC, SERENDIP_DB_PATH=TGT_DB, SERENDIP_OPENBAO_CREDENTIALS_PATH=TGT_CREDS, SERENDIP_ADDR="127.0.0.1:8098",
               SERENDIP_TLS_ADDR="127.0.0.1:8443", SERENDIP_CONSOLE_BACKEND_ADDR="192.168.65.254", SERENDIP_GATEWAY_NODE_PORT="30080",
               SERENDIP_ACME_CA_FILE=r"D:\t034\t007\pebble-ca.pem")
    say("this machine's own settings set:", sorted(k for k in env if k.startswith("SERENDIP_") and k not in kept))
    t0 = time.time()
    p = subprocess.Popen([BIN], cwd=TGT, env=env, stdin=subprocess.DEVNULL,
                         stdout=open(os.path.join(TGT, "serendipd.out.log"), "ab"), stderr=open(os.path.join(TGT, "serendipd.log"), "ab"),
                         creationflags=subprocess.DETACHED_PROCESS | subprocess.CREATE_NEW_PROCESS_GROUP)
    open(os.path.join(TGT, "serendipd.pid"), "w").write(str(p.pid))
    until("the API answers", lambda: http("GET", API + "/healthz")[0] == 200, 120, 1)
    log = open(os.path.join(TGT, "serendipd.log"), errors="replace").read()
    check("serendipd started paused", "PAUSED: restored from platform backup " + facts()["backup"] in log)

    def ready():
        st, b, _ = http("GET", API + "/v1/readiness", token=token(TGT_KC))
        caps = (b or {}).get("capabilities", b) if isinstance(b, dict) else {}
        return st == 200 and all((caps.get(c) or {}).get("ready") for c in ("storage", "secrets", "gateway", "application-platform", "identity"))
    until("the platform services are ready (paused)", ready, 2400, 10)
    say("the platform services are ready %d s after the start, while paused" % (time.time() - t0))
    f = facts()
    bao = pem_sha256(secret_field(TGT_KC, "openbao-tls", "ca.crt"))
    check("OpenBao's new certificate is from the restored CA", bao == f["ca_sha"], bao)
    ca = pem_sha256(secret_field(TGT_KC, "serendip-internal-ca", "tls.crt"))
    check("the CA's certificate is the same, byte for byte, once cert-manager ran (not issued again)", ca == f["ca_sha"], ca)
    r = kube(TGT_KC, "get", "certificate", "-n", "serendip-system", "serendip-internal-ca", "-o",
             "jsonpath={.status.conditions[?(@.type=='Ready')].status} {.status.conditions[?(@.type=='Ready')].message} revision={.status.revision}")
    say("the CA's Certificate:", r.stdout)
    r = kube(TGT_KC, "get", "certificaterequests", "-n", "serendip-system", "-o", "name", ok=False)
    say("CertificateRequests:", " ".join(r.stdout.split()))
    check("cert-manager made no request for the CA", "serendip-internal-ca" not in r.stdout)


def resume():
    say("== resume")
    v = api(TGT_KC, "GET", "/v1/platform/restore")
    say("review: paused", v.get("paused"), "version", v.get("version"), "keys", sorted(v.keys()))
    b = api(TGT_KC, "POST", "/v1/platform/restore/resume", {"version": v["version"], "volumes": {}})
    check("the resume answers, not paused", not (b or {}).get("paused", True))
    t0 = time.time()

    def https_ready():
        b = api(TGT_KC, "GET", "/v1/platform/https")
        return b if cond(b).get("status") == "True" else None
    b = until("the HTTPS setting is Ready", https_ready, 1200, 5)
    say("HTTPS Ready %d s after the resume:" % (time.time() - t0), [(c["type"], c["status"], c.get("reason")) for c in b["status"]["conditions"]])


def check_served():
    say("== check")
    f = facts()
    for name in ("serendip-console", "serendip-wildcard"):
        ca = pem_sha256(secret_field(TGT_KC, name, "ca.crt"))
        check("%s was issued on the new cluster by the restored CA" % name, ca == f["ca_sha"], ca)
    for name in (DOMAIN, "identity." + DOMAIN):
        sha, info, ok, why = served(name, SRC_CA)
        say("served at https://%s: leaf %s; %s" % (name, sha[:16], info))
        check("https://%s verifies against the source's CA alone (a client that trusted it before)" % name, ok, why)
        check("its leaf is a new one, issued on the new cluster", sha != f["leaves_before"][name])
    # Sign-in's route has exact paths only, so its discovery document stands for it.
    for url in ("https://%s/healthz" % DOMAIN, "https://identity.%s/.well-known/openid-configuration" % DOMAIN):
        st = run("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "--ssl-no-revoke", "--cacert", SRC_CA, "--resolve",
                 urllib.parse.urlsplit(url).hostname + ":443:127.0.0.1", url, ok=False).stdout
        check("curl --cacert <the source's CA> %s answers" % url, st in ("200", "302", "303"), st)
    r = run("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "--ssl-no-revoke", "--resolve", DOMAIN + ":443:127.0.0.1", "https://%s/healthz" % DOMAIN, ok=False)
    say("without the CA, curl answers %s (exit %d): the machine's own roots don't trust it" % (r.stdout, r.returncode))


def paused_status():
    """While paused, what the restored HTTPS setting says (the engine doesn't run yet)."""
    b = api(TGT_KC, "GET", "/v1/platform/https")
    cs = b["status"].get("conditions") or []
    say("while paused, the HTTPS setting's conditions:", [(c["type"], c["status"], c.get("reason")) for c in cs])
    check("while paused, no condition says how the old cluster served it", cs and all(c["status"] == "Unknown" and c.get("reason") == "RestoredFrom" for c in cs))


def rebackup():
    """operations.md after a resume: a new kit, confirmed, and a platform backup of the restored install."""
    say("== rebackup: the restored install's own backup")
    text = api(TGT_KC, "POST", "/v1/platformbackup/policy/kit")["kit"]
    kit = os.path.join(WORK, "kit-2.txt")
    open(kit, "w", encoding="utf-8", newline="\n").write(text)
    api(TGT_KC, "POST", "/v1/platformbackup/policy/confirmkit", {"lastCharacters": re.search(r"^check: (\S+)$", text, re.M).group(1)})
    bid = api(TGT_KC, "POST", "/v1/platformbackup/backups")["metadata"]["id"]
    b = until("the platform backup settles", lambda: (lambda b: b if b["status"].get("settled") else None)(api(TGT_KC, "GET", "/v1/platformbackup/backups/" + bid)), 1200, 3)
    check("the restored install's platform backup succeeds", b["status"].get("phase") == "Succeeded", cond(b).get("message"))
    say("parts and their files:", {p.get("part"): p.get("files") for p in b["status"].get("parts") or []})
    facts(backup=bid, kit=kit)


def cleanup():
    pid = open(os.path.join(TGT, "serendipd.pid")).read().strip() if os.path.exists(os.path.join(TGT, "serendipd.pid")) else ""
    if pid:
        run("taskkill", "/PID", pid, "/F", ok=False)
    run("kind", "delete", "cluster", "--name", TGT_CLUSTER, "--kubeconfig", TGT_KC, ok=False)
    run("docker", "rm", "-f", "t034-garage", ok=False)
    check("the target cluster is gone", TGT_CLUSTER not in run("kind", "get", "clusters").stdout.split())
    check("t034-garage is gone", "t034-garage" not in run("docker", "ps", "-a", "--format", "{{.Names}}").stdout.split())


STAGES = {"garage": garage, "source": source, "backup": backup, "target": target, "restore": restore, "start": start,
          "paused": paused_status, "resume": resume, "check": check_served, "rebackup": rebackup, "cleanup": cleanup}

if __name__ == "__main__":
    os.makedirs(WORK, exist_ok=True)
    for s in sys.argv[2:]:
        say("#### stage", s)
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
