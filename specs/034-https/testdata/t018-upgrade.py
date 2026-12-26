"""Spec 034 T018, criterion 11: an install from before this spec, upgraded.
It serves as before (HTTP, localhost, the console on loopback for a tunnel),
and choosing a domain later through the API gives what the wizard gave.

    python -I t018-upgrade.py WORKDIR STAGE...

WORKDIR (D:\\t034\\t018\\upgrade) has bin/serendipd-main.exe and
bin/serendip-main.exe, built from main (bin/main-commit.txt), the last
commit before this spec. Its state folder is WORKDIR\\state. It reuses
t018-live.py's helpers, pointed at that folder; evidence goes to
t018-upgrade-*.txt.

Stages, in order:
  -- by hand: t018-live.py bed-snapshot on the bed; the bed's serendipd
     stopped; `docker stop serendip-t034-control-plane` (one platform at a
     time, as T017) --
  cluster   a new kind cluster serendip-t034u: the host's 127.0.0.1:30080
            to the gateway's node port (as dev-up's clusters), and 80 and 443
            to 30080 and 30443 (as the bed), for the domain later; the
            registry caches
  install   main's serendipd on a new store, set up through the API (main
            has no HTTPS step): the default platform, the administrator
  app       the same Component as the bed's (t018 / dev / web / hello)
  before    what main serves: the snapshot (gateways, routes, certificates,
            issuers, the console on 8098, its sign-in redirect, the app's
            URL and answer, serendipd's listeners)
  upgrade   main's serendipd stopped; this branch's started on the same
            store with the same environment
  after     the same snapshot, compared; the HTTPS setting (localhost, the
            default) and the certificates, as the API answers them
  domain    t034.test with the internal CA, through the API: Ready, the
            snapshot compared with the bed's (bed-snapshot.json), sign-in
            and the app over https
  clean     serendipd stopped, the cluster deleted
  -- by hand: the bed started again --

Only the processes this script started are stopped, by their PID.
"""
import os, sys

HERE = os.path.dirname(os.path.abspath(__file__))
UWORK = os.path.abspath(sys.argv[1])
os.environ["T018_STATE"] = os.path.join(UWORK, "state")
os.environ["T018_PREFIX"] = "t018-upgrade"
os.makedirs(os.environ["T018_STATE"], exist_ok=True)
_src = open(os.path.join(HERE, "t018-live.py"), encoding="utf-8").read()
exec(compile(_src.split("\nSTAGES = ")[0], os.path.join(HERE, "t018-live.py"), "exec"))

CLUSTER = "serendip-t034u"
BIN_MAIN = os.path.join(UWORK, "bin", "serendipd-main.exe")
BIN_NEW = os.environ.get("T018_SERENDIPD", r"D:\t034\serendipd-t018c.exe")
CODE_FILE = DB + ".setup-code"
KIND_YAML = """kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
  extraPortMappings:
  - {containerPort: 30080, hostPort: 30080, listenAddress: "127.0.0.1", protocol: TCP}
  - {containerPort: 30080, hostPort: 80, listenAddress: "127.0.0.1", protocol: TCP}
  - {containerPort: 30443, hostPort: 443, listenAddress: "127.0.0.1", protocol: TCP}
containerdConfigPatches:
- |-
  [plugins."io.containerd.grpc.v1.cri".registry]
    config_path = "/etc/containerd/certs.d"
"""


def env(tls=False):
    """serendipd's environment: the bed's, without what spec 034 added; tls adds the console's TLS listener, as the bed has it."""
    e = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    e.update(SERENDIP_KUBECONFIG=KC, SERENDIP_DB_PATH=DB, SERENDIP_ADDR="127.0.0.1:8098",
             SERENDIP_OPENBAO_CREDENTIALS_PATH=os.path.join(STATE, "openbao.json"),
             SERENDIP_GATEWAY_NODE_PORT="30080", SERENDIP_GATEWAY_SERVICE="NodePort", SERENDIP_REENSURE_INTERVAL="24h")
    if tls:
        e.update(SERENDIP_TLS_ADDR="127.0.0.1:8443", SERENDIP_CONSOLE_BACKEND_ADDR="192.168.65.254")
    return e


def serendipd_pid():  # t018-live's looks for the bed's binary by name
    pid = facts().get("pid")
    if not pid:
        return None
    out = run("tasklist", "/FI", "PID eq %d" % pid, "/FO", "CSV", "/NH", ok=False).stdout
    return pid if '"%d"' % pid in out else None


def start(binary, tls=False):
    if serendipd_pid():
        raise SystemExit("serendipd (PID %d) still runs" % serendipd_pid())
    facts(ready_seen=log_count("all capabilities ready"))
    log = open(SERVERLOG, "a")
    p = subprocess.Popen([binary], env=env(tls), cwd=STATE, stdout=log, stderr=log, stdin=subprocess.DEVNULL,
                         creationflags=0x00000008 | 0x00000200)  # detached, its own group
    facts(pid=p.pid, binary=os.path.basename(binary))
    until("serendipd's healthz", lambda: http("GET", API + "/healthz")[0] == 200, 120, 2)
    say("serendipd started:", os.path.basename(binary), "PID", p.pid, "(tls listener)" if tls else "")


def stop():
    pid = serendipd_pid()
    if pid:
        run("taskkill", "/F", "/PID", str(pid), ok=False)
        until("serendipd gone", lambda: http_down(), 30, 1)
        say("serendipd stopped: PID", pid)
    facts(pid=None)


def http_down():
    try:
        http("GET", API + "/healthz", timeout=2)
        return False
    except OSError:
        return True


def log_count(text):
    return open(SERVERLOG, encoding="utf-8", errors="replace").read().count(text) if os.path.exists(SERVERLOG) else 0


def ready_all():
    """serendipd's log says all capabilities ready, once more since this start."""
    until("all capabilities ready", lambda: log_count("all capabilities ready") > facts().get("ready_seen", 0), 900, 5)


# ---- stages ----------------------------------------------------------------------
def cluster():
    if "serendip-t034-control-plane" in run("docker", "ps", "--format", "{{.Names}}").stdout.split():
        raise SystemExit("the bed's node runs: stop the bed first (one platform at a time)")
    if CLUSTER in run("kind", "get", "clusters").stdout.split():
        raise SystemExit(CLUSTER + " exists")
    path = os.path.join(STATE, "kind.yaml")
    with open(path, "w", newline="\n") as f:
        f.write(KIND_YAML)
    run("kind", "create", "cluster", "--name", CLUSTER, "--image", "kindest/node:v1.34.0", "--config", path, "--kubeconfig", KC, "--wait", "180s")
    cache = os.path.join(REPO, "profiles", "edge-1", "bench", "registry-cache.sh").replace("\\", "/")
    if run("bash", cache, "running", ok=False).returncode == 0:
        run("bash", cache, "wire", CLUSTER)
        say("the registry caches wired")
    say("cluster", CLUSTER, "made; kubeconfig", KC)


def install():
    start(BIN_MAIN)
    code = until("the setup code's file", lambda: os.path.exists(CODE_FILE) and open(CODE_FILE).read().strip(), 60, 1)
    pw = secret(secrets.token_urlsafe(18))
    with open(PASSWORD_FILE, "w") as f:
        f.write(pw)
    draft = {"providers": {}, "packages": [], "admin": {"username": "admin", "password": pw}}
    h = {"Authorization": "Setup " + code}
    st, r, _ = http("POST", API + "/v1/setup/review", draft, headers=h)
    say("review:", st, (r or {}).get("ok") if isinstance(r, dict) else r)
    t0 = time.time()
    st, r, _ = http("POST", API + "/v1/setup/confirm", draft, headers=h)
    say("confirm:", st)
    if st >= 300:
        raise SystemExit("confirm refused: %s" % r)
    s = until("setup installed", lambda: (lambda s: s if s.get("state") == "installed" else None)(http("GET", API + "/v1/setup")[1]), 3000, 15)
    write("install", "main's serendipd (%s) on a new store, set up through the API; installed after %.0f s" % (open(os.path.join(UWORK, "bin", "main-commit.txt")).read().strip(), time.time() - t0), s)


def app():
    prep_app()


def before():
    snap = snapshot()
    st, body, _ = http("GET", (lambda u: u)(app_url_plain()), timeout=15)
    snap["the app answers"] = st
    json.dump(snap, open(os.path.join(UWORK, "before.json"), "w"), indent=1, sort_keys=True)
    write("before", "what main serves (before the upgrade)", snap)


def app_url_plain():
    eps = deployment().get("status", {}).get("endpoints") or []
    return next(e["url"] for e in eps if (e.get("url") or "").startswith("http://"))


def upgrade():
    stop()
    start(BIN_NEW)
    ready_all()
    write("upgrade", "main's serendipd stopped; this branch's (%s) started on the same store, same environment" % os.path.basename(BIN_NEW),
          [l for l in open(SERVERLOG, encoding="utf-8", errors="replace").read().splitlines()[-400:] if "https" in l.lower()][-15:])


def diff(a, b, path=""):
    if isinstance(a, dict) and isinstance(b, dict):
        out = []
        for k in sorted(set(a) | set(b)):
            out += diff(a.get(k, "<absent>"), b.get(k, "<absent>"), path + "/" + str(k))
        return out
    return [] if a == b else [{"path": path, "before": a, "after": b}]


def after():
    was = json.load(open(os.path.join(UWORK, "before.json")))
    snap = snapshot()
    st, _, _ = http("GET", app_url_plain(), timeout=15)
    snap["the app answers"] = st
    d = diff(was, snap)
    write("after", "what this branch serves after the upgrade: the differences from before", d or "none")
    v = setting()
    write("after", "GET /v1/platform/https and /v1/platform/certificates after the upgrade",
          {"spec": v["spec"], "generation": v.get("generation"), "conditions": conditions(v), "certificates": cert_rows(certificates())})
    agent = [x for x in d if x["path"].startswith("/certificates/serendip-agent-channel") or x["path"] == "/issuers"]
    rest = [x for x in d if x not in agent]
    check("after the upgrade it serves as before (the console on 8098 over HTTP, its sign-in, the app's http URL, the gateway, routes)", not rest, rest)
    check("the HTTPS setting is the default: localhost, nothing to serve", v["spec"].get("domainSource") == "localhost", v["spec"])
    check("no TLS listener for the console", not any(p.endswith(":8443") for p in snap["serendipd listens on"]), snap["serendipd listens on"])


def domain():
    stop()
    start(BIN_NEW, tls=True)
    ready_all()
    v = setting()
    if v["spec"].get("domainSource") != "localhost":
        # A run again: back to the upgrade's own state first, so the change is made from it.
        api("PUT", "/v1/platform/https", body_of({"domainSource": "localhost"}, v["generation"]))
        v, took = wait_ready("the setting back on localhost", 600)
        say("back on localhost through the API, Ready after %.0f s" % took)
        until("the app's reported URL back on http", lambda: app_host("http")[0], 300)
    t0 = time.time()
    b = api("PUT", "/v1/platform/https", body_of({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"}, v["generation"]))
    write("domain", "PUT /v1/platform/https: t034.test with the internal CA (the answer's clientUpdates)", b.get("clientUpdates"))
    v, took = wait_ready("the setting on t034.test", 1200)
    ready = time.time() - t0
    until("the app's reported URL on https://…" + DOMAIN, lambda: (app_host()[0] or "").endswith("." + DOMAIN), 600)
    reported = time.time() - t0
    write("domain", "timings from the change", {"setting Ready (s)": round(ready, 1), "the app's reported URL on the new name (s)": round(reported, 1)})
    snap = snapshot()
    snap["setting"] = {"spec": {k: v["spec"].get(k) for k in ("domainSource", "domain", "certificateSource")}, "conditions": conditions(v)}
    snap["certificates (API)"] = [{k: r[k] for k in ("name", "dnsNames", "ipAddresses", "source", "issuer", "conditions")} for r in cert_rows(certificates())]
    ca = internal_ca()
    st, disc, _ = http("GET", "https://identity.%s/.well-known/openid-configuration" % DOMAIN, op=opener(cafile=ca))
    snap["sign-in"] = {k: (disc or {}).get(k) for k in ("issuer", "authorization_endpoint", "token_endpoint")} if isinstance(disc, dict) else st
    snap["/auth/login on https://" + DOMAIN] = login_redirect("https://" + DOMAIN, op=opener(cafile=ca))
    snap = _norm(snap)
    bed = _norm(json.load(open(os.path.join(r"D:\t034\t018", "bed-snapshot.json"))))
    d = diff(bed, snap)
    write("domain", "the upgraded install on t034.test (through the API) against the bed (through the wizard): the differences", d or "none")
    check("choosing the domain through the API gives what the wizard gave", not d, d)
    op = console_session(ca)
    check("the console signs in over https", op is not None and session_ok(op))
    host, url = app_host()
    st, _, _ = http("GET", url, op=opener(cafile=ca))
    st2, _, h2 = http("GET", "http://%s%s" % (host, urllib.parse.urlsplit(url).path))
    write("domain", "the app: %s -> %d; http -> %d %s" % (url, st, st2, h2.get("Location")), "")
    check("the app answers over https, and http redirects", st == 200 and st2 in (301, 308), (st, st2))


def clean():
    stop()
    run("kind", "delete", "cluster", "--name", CLUSTER)
    say("cluster", CLUSTER, "deleted")


STAGES = {"cluster": cluster, "install": install, "app": app, "before": before, "upgrade": upgrade, "after": after, "domain": domain, "clean": clean}
for s in sys.argv[2:]:
    say("== upgrade stage", s)
    STAGES[s]()
if failures:
    say("FAILED:", "; ".join(failures))
    sys.exit(1)
