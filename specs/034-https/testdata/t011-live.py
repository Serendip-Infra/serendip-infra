"""Spec 034 T011, the live check: serendipd's console over TLS.

    python -I t011-live.py WORKDIR STAGE...

Stages:
- refuse: T011's serendipd with SERENDIP_ADDR=0.0.0.0:8098 and the stored
  setting on (t034.test) must refuse to start (criterion 13). Run it while
  no other serendipd holds the store.
- status: as the admin (a port-forward to ThunderID: port 80 is closed to
  sign-in's route once the gateway step runs, until T012), the setting's
  conditions once the console's, the gateway's and the apps' steps are
  ready; identity's is NotSupported until T012.
- traffic: through the host's 443 (kind maps it to the gateway's 30443):
  https://t034.test/healthz with the console's own certificate (the one in
  serendip-console), HSTS, the redirect to the domain for another Host,
  GET /v1/setup's build stamp (none over TLS, though Docker Desktop
  delivers the gateway's connections from loopback), the API with a bearer
  token over TLS, and http://t034.test/ answering 301.
- renew: cert-manager renews serendip-console (as `cmctl renew` does: an
  Issuing condition, ManuallyTriggered); the new key pair is served without
  a restart, and how long after the Secret changed.
- served: what https://t034.test serves now, once (before and after a
  serendipd restart, run by hand).

The cluster is serendip-t034; serendipd is T011's build on 127.0.0.1:8098
with SERENDIP_TLS_ADDR=127.0.0.1:8443 (Docker Desktop delivers
192.168.65.254:8443 there, T010).
"""
import base64, hashlib, http.client as httpclient, importlib.util, json, os, socket, ssl, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("t010", os.path.join(HERE, "t010-live.py"))
argv, sys.argv = sys.argv, [sys.argv[0], sys.argv[1]]  # only the helpers load
t010 = importlib.util.module_from_spec(spec)
spec.loader.exec_module(t010)
sys.argv = argv
t002 = t010.t002
say, kubectl, api, until, http = t002.say, t002.kubectl, t002.api, t002.until, t002.http
STATE, KC, API = t002.STATE, t002.KC, t002.API
DOMAIN = "t034.test"
BINARY = r"D:\t034\serendipd-t011.exe"


def write(name, title, obj):
    path = os.path.join(HERE, "t011-" + name)
    with open(path, "a", encoding="utf-8", newline="\n") as f:
        f.write("# ---- %s (%s)\n%s\n\n" % (title, time.strftime("%Y-%m-%d %H:%M:%S"), obj if isinstance(obj, str) else json.dumps(obj, indent=1)))
    say("wrote", path, "-", title)


def bed_env(**over):
    env = dict(os.environ, SERENDIP_KUBECONFIG=KC, SERENDIP_DB_PATH=os.path.join(STATE, "serendip.db"), SERENDIP_ADDR="127.0.0.1:8098",
               SERENDIP_OPENBAO_CREDENTIALS_PATH=os.path.join(STATE, "openbao.json"), SERENDIP_GATEWAY_NODE_PORT="30080",
               SERENDIP_REENSURE_INTERVAL="24h", SERENDIP_GATEWAY_SERVICE="NodePort", SERENDIP_CONSOLE_BACKEND_ADDR="192.168.65.254",
               SERENDIP_ACME_CA_FILE=r"D:\t034\t007\pebble-ca.pem", SERENDIP_TLS_ADDR="127.0.0.1:8443")
    env.update(over)
    return env


def refuse():
    try:
        r = subprocess.run([BINARY], cwd=STATE, env=bed_env(SERENDIP_ADDR="0.0.0.0:8098"), capture_output=True, text=True, timeout=60)
    except subprocess.TimeoutExpired:
        raise SystemExit("serendipd kept running with SERENDIP_ADDR=0.0.0.0:8098: stop it by hand")
    out = (r.stdout + r.stderr).strip()
    write("startup.txt", "SERENDIP_ADDR=0.0.0.0:8098 with the setting on: exit %d" % r.returncode, out[-1500:])
    if r.returncode == 0 or "SERENDIP_ADDR=0.0.0.0:8098 isn't a loopback address" not in out:
        raise SystemExit("serendipd didn't refuse a plain listener on every interface")


def ca_pem():
    """The internal CA, kept in WORK so it's known while serendipd is stopped."""
    path = os.path.join(t002.WORK, "ca.pem")
    try:
        st, b, _ = http("GET", API + "/v1/platform/https/ca")
    except OSError:
        st, b = 0, None
    if st == 200:
        open(path, "w", encoding="utf-8").write(b["certificate"])
    elif not os.path.exists(path):
        raise SystemExit("GET /v1/platform/https/ca: %d %s" % (st, b))
    return open(path, encoding="utf-8").read()


def secret_sha256(name="serendip-console"):
    raw = kubectl("get", "secret", "-n", "serendip-system", name, "-o", "jsonpath={.data.tls\\.crt}")
    pem = base64.b64decode(raw).decode()
    first = pem[:pem.index("-----END CERTIFICATE-----") + len("-----END CERTIFICATE-----")]
    return hashlib.sha256(ssl.PEM_cert_to_DER_cert(first)).hexdigest()


def tls_get(path, host=DOMAIN, headers=None, ca=None, port=443):
    """GET over a new TLS connection to the host's port, SNI t034.test; answers the status, headers, body and the served leaf's sha256."""
    ctx = ssl.create_default_context(cadata=ca or ca_pem())
    with socket.create_connection(("127.0.0.1", port), timeout=15) as s:
        with ctx.wrap_socket(s, server_hostname=DOMAIN) as ss:
            fp = hashlib.sha256(ss.getpeercert(binary_form=True)).hexdigest()
            lines = ["GET %s HTTP/1.1" % path, "Host: " + host, "Connection: close"] + ["%s: %s" % kv for kv in (headers or {}).items()]
            ss.sendall(("\r\n".join(lines) + "\r\n\r\n").encode())
            r = httpclient.HTTPResponse(ss)
            r.begin()
            body = r.read().decode(errors="replace")
            return r.status, {k.lower(): v for k, v in r.getheaders()}, body, fp, ss.version()


def status():
    t010.signin_forwarded()

    def steps_ready():
        s = t010.https_status()
        c = s["conditions"]
        ok = all(c.get(k, "").startswith("True") for k in ("CertificatesReady", "ConsoleListening", "GatewayReady", "AppsReady"))
        return s if ok and c.get("IdentityReady", "").startswith("False NotSupported") else None
    s = until("the console, gateway and apps steps ready", steps_ready, 300, 5)
    write("status.txt", "the HTTPS setting's status with T011's serendipd", s)


def traffic():
    t010.signin_forwarded()
    ca = ca_pem()
    want = secret_sha256()
    out = {}
    st, h, body, fp, ver = tls_get("/healthz", ca=ca)
    out["https://t034.test/healthz"] = {"status": st, "tls": ver, "served sha256": fp, "serendip-console's sha256": want,
                                        "hsts": h.get("strict-transport-security"), "body": body.strip()}
    st, h, _, _, _ = tls_get("/applications?x=1", host="192.168.65.254:8443", ca=ca)
    out["GET /applications?x=1 with Host 192.168.65.254:8443"] = {"status": st, "location": h.get("location")}
    st, _, body, _, _ = tls_get("/v1/setup", ca=ca)
    out["GET /v1/setup over TLS"] = {"status": st, "body": json.loads(body)}
    sst, sb, _ = http("GET", API + "/v1/setup")
    out["GET /v1/setup on loopback"] = {"status": sst, "version": (sb or {}).get("version")}
    st, _, body, _, _ = tls_get("/v1/platform/https", ca=ca, headers={"Authorization": "Bearer " + t002.token()})
    b = json.loads(body)
    out["GET /v1/platform/https over TLS, bearer"] = {"status": st, "spec.domain": b.get("spec", {}).get("domain")}
    st, h, _, _, _ = tls_get("/", ca=ca)
    out["GET / over TLS"] = {"status": st, "csp": h.get("content-security-policy", "")[:40] + "…", "hsts": h.get("strict-transport-security")}
    r = subprocess.run(["curl.exe", "-sS", "-o", "NUL", "-w", "%{http_code} %{redirect_url}", "--resolve", DOMAIN + ":80:127.0.0.1",
                        "http://%s/applications?x=1" % DOMAIN], capture_output=True, text=True)
    out["http://t034.test/applications?x=1"] = r.stdout.strip() or r.stderr.strip()
    write("traffic.txt", "the console through the gateway's 443 (passthrough to serendipd's TLS listener)", out)
    bad = []
    if out["https://t034.test/healthz"]["status"] != 200 or fp != want:
        bad.append("healthz")
    if out["https://t034.test/healthz"]["hsts"] != "max-age=31536000":
        bad.append("hsts")
    if out["GET /applications?x=1 with Host 192.168.65.254:8443"]["location"] != "https://t034.test/applications?x=1":
        bad.append("redirect")
    if "version" in out["GET /v1/setup over TLS"]["body"] or not out["GET /v1/setup on loopback"]["version"]:
        bad.append("setup version")
    if out["GET /v1/platform/https over TLS, bearer"]["status"] != 200:
        bad.append("bearer over TLS")
    if not out["http://t034.test/applications?x=1"].startswith("301 https://t034.test/applications?x=1"):
        bad.append("port 80")
    if bad:
        raise SystemExit("traffic: " + ", ".join(bad))


def renew():
    ca = ca_pem()
    before_secret = secret_sha256()
    _, _, _, before, _ = tls_get("/healthz", ca=ca)
    if before != before_secret:
        raise SystemExit("served %s, the Secret has %s: not settled" % (before[:16], before_secret[:16]))
    cert = json.loads(kubectl("get", "certificate", "-n", "serendip-system", "serendip-console", "-o", "json"))
    conds = cert["status"].get("conditions") or []
    cond = {"type": "Issuing", "status": "True", "reason": "ManuallyTriggered", "message": "spec 034 T011 live check: renewal requested",
            "lastTransitionTime": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "observedGeneration": cert["metadata"]["generation"]}
    i = next((n for n, c in enumerate(conds) if c["type"] == "Issuing"), None)
    op = {"op": "add", "path": "/status/conditions/-", "value": cond} if i is None else {"op": "replace", "path": "/status/conditions/%d" % i, "value": cond}
    t0 = time.time()
    kubectl("patch", "certificate", "-n", "serendip-system", "serendip-console", "--subresource=status", "--type=json", "-p", json.dumps([op]))
    say("renewal requested")
    seen = {}

    def changed():
        if "secret" not in seen:
            s = secret_sha256()
            if s != before_secret:
                seen["secret"], seen["secret_at"] = s, time.time()
        _, _, _, fp, _ = tls_get("/healthz", ca=ca)
        if fp != before:
            seen["served"], seen["served_at"] = fp, time.time()
            return True
        return False
    until("the renewed key pair served", changed, 240, 1)
    st, _, _, fp, _ = tls_get("/healthz", ca=ca)
    log = [l for l in open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read().splitlines()
           if "console" in l and ("TLS" in l or "key pair" in l)][-6:]
    write("renew.txt", "serendip-console renewed by cert-manager while served", {
        "before": before, "after": fp, "the Secret changed after (s)": round(seen.get("secret_at", t0) - t0, 1),
        "served after the Secret changed (s)": round(seen["served_at"] - seen.get("secret_at", t0), 1),
        "served after the request (s)": round(seen["served_at"] - t0, 1), "healthz after": st,
        "the Secret's sha256 now": secret_sha256(), "serendipd's log": log})
    if fp != secret_sha256():
        raise SystemExit("the served pair isn't the Secret's")


def served():
    try:
        st, h, _, fp, ver = tls_get("/healthz")
        v = {"status": st, "tls": ver, "served sha256": fp, "serendip-console's sha256": secret_sha256(), "hsts": h.get("strict-transport-security")}
    except (OSError, ssl.SSLError) as e:
        v = {"error": "%s: %s" % (type(e).__name__, e)}
    write("restart.txt", "https://t034.test/healthz now", v)


STAGES = {"refuse": refuse, "status": status, "traffic": traffic, "renew": renew, "served": served}

if __name__ == "__main__":
    for stage in sys.argv[2:]:
        say("==", stage)
        STAGES[stage]()
