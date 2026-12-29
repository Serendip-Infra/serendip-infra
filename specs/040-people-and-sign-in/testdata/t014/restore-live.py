"""Spec 040 T014 live: people, groups, blocks and Serendip's own credential through a platform backup.

    python restore-live.py WORKDIR STAGE...

  source    the S3 store t040-garage, the cluster serendip-t040s, and the OLD serendipd (spec 035's) on it
  old       ana in the group "readers" (Reader), a platform backup (format 3)
  upgrade   the NEW serendipd on the same store: it makes its credential by itself
  new       the administrator's password is changed; bob in a new group, cyd blocked, links; a second backup (format 4)
  destroy   the store's state is kept as an image (a restore takes the vault's mark), the cluster and state are deleted
  after-new a new cluster, serendip-t040d: the second backup restored by the NEW serendipd, and looked at
  after-old the same with the first backup
  cleanup   deletes the clusters, the S3 store and the images

WORKDIR has old/ and new/, each with serendipd.exe and serendip.exe. Everything
is throwaway: passwords, keys and kits are random, stay in WORKDIR and are never
printed. Ports 8098, 30098 and 3900 must be free. The new install skips the
setup wizard as one from before spec 033 does: its administrator's Secret is
there first. No app is made, so nothing waits for the application platform.
"""
import base64, json, os, re, secrets, shutil, subprocess, sys, time, urllib.parse

WORK = os.path.abspath(sys.argv[1])
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
PORT, GATEWAY = 8098, 30098
API = "http://127.0.0.1:%d" % PORT
STATE = os.path.join(WORK, "state")
KC, DB, CREDS = (os.path.join(STATE, n) for n in ("kubeconfig", "serendipd.db", "openbao-init.json"))
FACTS, LOG = os.path.join(WORK, "facts.json"), os.path.join(WORK, "restore-live.log")
SRC, DST, NS_ID = "serendip-t040s", "serendip-t040d", "serendip-identity"
S3, SNAP = "t040-garage", "t040-garage-snap:1"
ENDPOINT = "http://192.168.56.1:3900"  # the desktop, as pods and this machine reach it
failures = []

# The helpers of spec 038's T001: run, kube, kget, http, sign_in.
_src = open(os.path.join(REPO, "specs", "038-platform-backup", "testdata", "t001-1-comeback.py"), encoding="utf-8").read()
import hashlib, socket, urllib.error, urllib.request
exec(_src[_src.index("def run("):_src.index("def key(")] + _src[_src.index("class NoRedirect"):_src.index("def value_matches")])


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    open(LOG, "a", encoding="utf-8", newline="\n").write(line + "\n")


def check(what, ok, detail=""):
    say(("PASS " if ok else "FAIL ") + what, "(%s)" % (detail,) if detail != "" and not ok else "")
    if not ok:
        failures.append(what)


def until(what, f, limit=900, every=2):
    end = time.time() + limit
    while time.time() < end:
        try:
            v = f()
        except (OSError, ValueError, KeyError, TypeError, SystemExit):
            v = None
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


class Refused(BaseException):
    """Waiting longer won't help."""


def api(method, path, body=None, token=None, any=False):
    st, b, _ = http(method, API + path, body, token=token or facts()["key"])
    if st == 401 and not token:
        raise Refused("the API key is refused: %s %s" % (method, path))
    if not any and st // 100 != 2:
        raise SystemExit("%s %s: %s %s" % (method, path, st, str(b)[:400]))
    return (st, b) if any else b


def items(b):
    return b.get("items") or [] if isinstance(b, dict) else b or []


def cli(which, *args):
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    return run(os.path.join(WORK, which, "serendip.exe"), *args, env=dict(env, SERENDIP_SERVER=API, SERENDIP_API_KEY=facts()["key"], SERENDIP_CONFIG_DIR=os.path.join(WORK, "cli"))).stdout


def log_text():
    p = os.path.join(STATE, "serendipd.log")
    return open(p, encoding="utf-8", errors="replace").read() if os.path.exists(p) else ""


def cluster(name):
    if os.path.exists(STATE):
        raise SystemExit(STATE + " exists")
    os.makedirs(STATE)
    cfg = open(os.path.join(REPO, "profiles", "edge-1", "bench", "kind-t470.yaml"), encoding="utf-8").read().replace("30080", str(GATEWAY))
    open(os.path.join(STATE, "kind.yaml"), "w", newline="\n").write(cfg)
    run("kind", "create", "cluster", "--name", name, "--image", "kindest/node:v1.34.0", "--config", os.path.join(STATE, "kind.yaml"), "--kubeconfig", KC, "--wait", "180s")
    # git's bash, found from its git: a bare "bash" may be WSL's
    git = os.path.dirname(shutil.which("git"))
    bash = next(p for up in ("..", "../..") for p in [os.path.normpath(os.path.join(git, up, "bin", "bash.exe"))] if os.path.exists(p))
    run(bash, "profiles/edge-1/bench/registry-cache.sh", "wire", name)
    say("cluster", name, "made")


def serve(which):
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env.update(SERENDIP_KUBECONFIG=KC, SERENDIP_DB_PATH=DB, SERENDIP_OPENBAO_CREDENTIALS_PATH=CREDS, SERENDIP_ADDR="127.0.0.1:%d" % PORT,
               SERENDIP_GATEWAY_NODE_PORT=str(GATEWAY), SERENDIP_API_KEYS=facts()["key"] + ":t014")
    out = open(os.path.join(STATE, "serendipd.log"), "ab")
    p = subprocess.Popen([os.path.join(WORK, which, "serendipd.exe")], cwd=STATE, env=env, stdin=subprocess.DEVNULL, stdout=out, stderr=out,
                         creationflags=subprocess.DETACHED_PROCESS | subprocess.CREATE_NEW_PROCESS_GROUP)
    facts(pid=p.pid)
    t0 = time.time()

    def ready():
        r = api("GET", "/v1/readiness")
        return all(r.get(c, {}).get("ready") for c in ("identity", "secrets"))
    until("identity and secrets are ready", ready, 1500, 3)
    say("%s serendipd: identity and secrets ready after %d s" % (which, time.time() - t0))


def stop():
    pid = facts().get("pid")
    if pid and "serendipd" in run("tasklist", "/FI", "PID eq %s" % pid).stdout:
        run("taskkill", "/F", "/T", "/PID", str(pid))  # a helm it started too
        time.sleep(1)
    facts(pid=None)


def may(user, password):
    """What user may do, or why they can't sign in."""
    tok, why = sign_in(issuer(), user, password)
    if not tok:
        return "no sign-in"
    return [http("GET", API + "/v1/projects", token=tok)[0], http("POST", API + "/v1/projects", {}, token=tok)[0]]


class Manage:
    """ThunderID's management API through a port-forward, as its administrator."""
    def __init__(self, password):
        self.password = password

    def __enter__(self):
        s = socket.socket(); s.bind(("127.0.0.1", 0)); port = s.getsockname()[1]; s.close()
        self.p = subprocess.Popen(["kubectl", "--kubeconfig", KC, "-n", NS_ID, "port-forward", "svc/thunderid-service", "%d:8090" % port], stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.p.stdout.readline()
        self.base = "http://127.0.0.1:%d" % port
        src = open(os.path.join(REPO, "providers", "identity", "thunderid", "clients.go"), encoding="utf-8").read()
        c = lambda n: re.search(r'%s\s*=\s*"([^"]+)"' % n, src).group(1)
        if self.password is None:  # as serendipd does
            secret = base64.b64decode(kget("secret", "serendip-identity-client", "-n", NS_ID)["data"]["clientSecret"]).decode()
            _, b, _ = http("POST", self.base + "/oauth2/token", {"grant_type": "client_credentials", "scope": c("systemScope"), "resource": c("systemResource"), "client_id": "serendipd", "client_secret": secret}, form=True)
            if not b.get("access_token"):  # client_secret_basic only
                req = urllib.request.Request(self.base + "/oauth2/token", urllib.parse.urlencode({"grant_type": "client_credentials", "scope": c("systemScope"), "resource": c("systemResource")}).encode(),
                                             {"Authorization": "Basic " + base64.b64encode(("serendipd:" + secret).encode()).decode()})
                b = json.load(urllib.request.urlopen(req, timeout=20))
            self.token = b["access_token"]
            return self
        self.token, why = sign_in(self.base, "admin", self.password, c("consoleClientID"), issuer() + "/console", {"scope": c("systemScope"), "resource": c("systemResource")})
        if not self.token:
            self.p.kill()
            raise SystemExit("no management sign-in: " + why)
        return self

    def __exit__(self, *a):
        self.p.kill()

    def call(self, method, path, body=None):
        st, b, _ = http(method, self.base + path, body, token=self.token)
        if st // 100 != 2:
            raise SystemExit("thunderid %s %s: %s %s" % (method, path, st, str(b)[:300]))
        return b

    def person(self, name):
        pw = "T014-" + secrets.token_urlsafe(18)
        me = self.call("GET", "/users?limit=1")["users"][0]
        u = self.call("POST", "/users", {"ouId": me["ouId"], "type": me["type"], "attributes": {"username": name, "password": pw, "email": name + "@example.com", "name": name.title()}})
        return {"id": u["id"], "password": pw}, me["ouId"]


def set_password(m, person, password):
    m.call("POST", "/users/%s/update-credentials" % person, {"credentials": {"password": password}})


def platform_backup(which):
    bid = json.loads(cli(which, "platform-backup", "run", "--json"))["metadata"]["id"]
    b = until("the platform backup settles", lambda: (lambda b: b if b["status"].get("settled") else None)(api("GET", "/v1/platformbackup/backups/" + bid)), 900, 2)
    check("a platform backup by the %s serendipd succeeds" % which, b["status"]["phase"] == "Succeeded", b["status"].get("conditions"))
    return bid, (b["status"].get("versions") or {}).get("format")


# --- stages ---------------------------------------------------------------------
def source():
    garage = r"D:\t038\garage"
    env = dict(l.strip().split("=", 1) for l in open(os.path.join(garage, "garage.env")) if "=" in l)
    ak, sk, bucket = (env["GARAGE_DEFAULT_" + n] for n in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
    run("docker", "run", "-d", "--name", S3, "-p", "3900:3900", "-v", garage.replace("\\", "/") + "/garage.toml:/etc/garage.toml", "dxflrs/garage:v2.6.0")
    g = lambda *a, ok=True: run("docker", "exec", S3, "/garage", *a, ok=ok)
    node = until("garage answers", lambda: (lambda r: r.stdout.split("@")[0].strip() if r.returncode == 0 else None)(g("node", "id", "-q", ok=False)), 60, 1)
    g("layout", "assign", "-z", "dc1", "-c", "2G", node)
    g("layout", "apply", "--version", "1")
    until("garage's layout", lambda: g("key", "import", "--yes", "-n", "t014", ak, sk, ok=False).returncode == 0, 60, 1)
    g("bucket", "create", bucket)
    g("bucket", "allow", "--read", "--write", "--owner", bucket, "--key", "t014")
    facts(key=secrets.token_hex(24), ak=ak, sk=sk, bucket=bucket, admin_first="T014-" + secrets.token_urlsafe(18))
    cluster(SRC)
    kube("create", "namespace", NS_ID)
    doc = {"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "serendip-identity-admin", "namespace": NS_ID, "labels": {"app.kubernetes.io/managed-by": "serendip"}},
           "data": {"password": base64.b64encode(facts()["admin_first"].encode()).decode()}}
    kube("apply", "-f", "-", stdin=json.dumps(doc).encode())
    serve("old")


def again():
    """source's last step once more, on the cluster it made."""
    stop()
    serve("old")


def old():
    f = facts()
    roles = {r["spec"]["roleName"]: r["metadata"]["id"] for r in items(api("GET", "/v1/authorization/roleDefinitions"))}
    facts(roles=roles)
    assign = lambda name, typ, who, role: api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": name}, "spec": {"principal": {"type": typ, "id": who}, "roleDefinitionId": roles[role], "scope": {}}})
    assign("t014-secrets", "apiKey", "t014", "Secrets Officer")
    with Manage(f["admin_first"]) as m:
        ana, ou = m.person("ana")
        m.call("POST", "/groups", {"name": "readers", "ouId": ou, "members": [{"id": ana["id"], "type": "user"}]})
    assign("t014-readers", "group", "readers", "Reader")
    check("before: ana reads through her group, and can't write", may("ana", ana["password"]) == [200, 403], may("ana", ana["password"]))

    def secret(name, value):
        sid = api("POST", "/v1/secrets", {"metadata": {"name": name}, "spec": {"path": "t014/" + name}})["metadata"]["id"]
        until("the Secret " + name, lambda: api("POST", "/v1/secrets/%s/value" % sid, {"data": {"value": value}}, any=True)[0] // 100 == 2, 60, 1)
        return sid
    vault = api("POST", "/v1/backupvaults", {"metadata": {"name": "t014"}, "spec": {"endpoint": ENDPOINT, "bucket": f["bucket"], "prefix": "t014", "region": "garage",
                "accessKeySecretId": secret("vault-access", f["ak"]), "secretKeySecretId": secret("vault-secret", f["sk"])}})["metadata"]["id"]
    shown = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", cli("old", "backup", "vault", "create-key", vault), re.M).group(1)
    cli("old", "backup", "vault", "confirm-key", vault, "--lastCharacters", shown[-9:])
    until("the vault is Ready", lambda: any(c["type"] == "Ready" and c["status"] == "True" for c in api("GET", "/v1/backupvaults/" + vault)["status"]["conditions"]), 180)
    doc = os.path.join(WORK, "policy.json")
    json.dump({"metadata": {"name": "platform"}, "spec": {"vault": vault, "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 7}}, open(doc, "w"))
    until("the policy is saved", lambda: cli("old", "platform-backup", "policy", "set", "--policy", "@" + doc) or True, 180, 3)
    kit = cli("old", "platform-backup", "kit", "create")
    open(os.path.join(WORK, "kit.txt"), "w", encoding="utf-8", newline="\n").write(kit)
    cli("old", "platform-backup", "kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", kit, re.M).group(1))
    bid, fmt = platform_backup("old")
    check("it's of format 3", fmt == 3, fmt)
    facts(ana=ana, backup_old=bid)


def credential_made():
    return "signs in with its own credential from now on" in log_text()


def upgrade():
    stop()
    os.replace(os.path.join(STATE, "serendipd.log"), os.path.join(WORK, "source-old.log"))
    serve("new")
    until("serendipd made its credential", credential_made, 120)
    until("groups go by ID", lambda: "name groups by ID now" in log_text(), 120)
    check("after the update: ana has the same access", may("ana", facts()["ana"]["password"]) == [200, 403])


def new():
    f = facts()
    changed = "T014-" + secrets.token_urlsafe(18)
    with Manage(None) as m:
        admin = next(u["id"] for u in m.call("GET", "/users?limit=100")["users"] if u["attributes"].get("username") == "admin")
        set_password(m, admin, changed)
    group = next((g["id"] for g in items(api("GET", "/v1/groups")) if g["name"] == "crew"), None) or api("POST", "/v1/groups", {"name": "crew", "description": "T014"})["id"]
    api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": "t014-crew"}, "spec": {"principal": {"type": "group", "id": group}, "roleDefinitionId": f["roles"]["Contributor"], "scope": {}}}, any=True)
    people = {}
    for name in ("bob", "cyd"):
        pid = api("POST", "/v1/people", {"username": name, "name": name.title(), "email": name + "@example.com", "groups": [group]})["person"]["id"]
        people[name] = {"id": pid, "password": "T014-" + secrets.token_urlsafe(18)}
    with Manage(changed) as m:
        for p in people.values():
            set_password(m, p["id"], p["password"])
    api("PUT", "/v1/signin/settings", {"spec": {"privacyUrl": "https://example.com/privacy", "termsUrl": "https://example.com/terms"}})
    before = may("cyd", people["cyd"]["password"])
    api("POST", "/v1/people/%s/block" % people["cyd"]["id"], {})
    check("bob and cyd write through their group; cyd, once blocked, can't", may("bob", people["bob"]["password"])[1] != 403 and before != "no sign-in" and before[1] != 403
          and may("cyd", people["cyd"]["password"]) in ("no sign-in", [401, 401]), (before, may("cyd", people["cyd"]["password"])))
    bid, fmt = platform_backup("new")
    check("it's of format 4, and made after the administrator's password changed", fmt == 4, fmt)
    facts(admin_now=changed, group=group, bob=people["bob"], cyd=people["cyd"], backup_new=bid)


def destroy():
    stop()
    shutil.copy(os.path.join(STATE, "serendipd.log"), os.path.join(WORK, "source-new.log"))
    run("docker", "commit", S3, SNAP)
    run("kind", "delete", "cluster", "--name", SRC, "--kubeconfig", KC)
    shutil.rmtree(STATE)
    say("the source is gone; its vault is kept")


def restored(backup):
    """A new cluster with backup restored on it, and the vault as it was."""
    run("docker", "rm", "-f", S3)
    run("docker", "run", "-d", "--name", S3, "-p", "3900:3900", "-v", "D:/t038/garage/garage.toml:/etc/garage.toml", SNAP)
    cluster(DST)
    env = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    env["SERENDIP_GATEWAY_NODE_PORT"] = str(GATEWAY)
    t0 = time.time()
    r = subprocess.run([os.path.join(WORK, "new", "serendipd.exe"), "restore", "--kit", os.path.join(WORK, "kit.txt"), "--backup", backup, "--kubeconfig", KC, "--db", DB,
                        "--credentials", CREDS, "--yes"], capture_output=True, env=env)
    out = (r.stdout + r.stderr).decode("utf-8", "replace")
    open(os.path.join(WORK, "restore-%s.txt" % backup), "w", encoding="utf-8").write(out)
    check("the restore finishes", r.returncode == 0, out[-1500:])
    say("restored in %d s" % (time.time() - t0))
    f = facts()
    shown = [n for n in ("admin_first", "admin_now", "sk", "key") if f[n] in out]
    check("it prints no secret", not shown, shown)
    serve("new")
    return out


def stored_admin_password():
    return base64.b64decode(kget("secret", "serendip-identity-admin", "-n", NS_ID)["data"]["password"]).decode()


def resume():
    v = api("GET", "/v1/platform/restore")
    check("the review says people may be back", "removed or blocked since may be back" in v["cannotKnow"])
    api("POST", "/v1/platform/restore/resume", {"version": v["version"]})


def manages(what):
    """Serendip manages people with its credential."""
    st, b = until(what, lambda: (lambda a: a if a[0] // 100 == 2 else None)(api("POST", "/v1/people", {"username": "dee", "email": "dee@example.com"}, any=True)), 180)
    check(what, b.get("passwordLink") is not None, st)


def after_new():
    f = facts()
    restored(f["backup_new"])
    until("serendipd looked at the directory", lambda: "identity directory reachable" in log_text(), 180)
    check("the credential is the backup's: none was made", not credential_made())
    check("the Secret for the administrator's password is neither of theirs", stored_admin_password() not in (f["admin_first"], f["admin_now"]))
    check("paused: ana, bob and the administrator sign in with the same access", (may("ana", f["ana"]["password"]), may("bob", f["bob"]["password"])[0], may("admin", f["admin_now"])[0]) == ([200, 403], 200, 200),
          (may("ana", f["ana"]["password"]), may("bob", f["bob"]["password"]), may("admin", f["admin_now"])))
    check("the administrator's first password stays refused", may("admin", f["admin_first"]) == "no sign-in")
    check("cyd is still blocked", api("GET", "/v1/people/" + f["cyd"]["id"])["blocked"] and may("cyd", f["cyd"]["password"]) in ("no sign-in", [401, 401]))
    g = api("GET", "/v1/groups/" + f["group"])
    check("the group has its ID, description and people", g["description"] == "T014" and {m["username"] for m in items(g["members"])} == {"bob", "cyd"}, g)
    resume()
    until("bob writes", lambda: may("bob", f["bob"]["password"])[1] not in (403, 409), 60)
    check("resumed: bob writes through the group again", True)
    manages("a person is added after the restore, with a link")
    until("the settings have the links", lambda: "https://example.com/terms" in json.dumps(api("GET", "/v1/signin/settings")), 30)
    check("the sign-in page's links are set", True)
    away("after-new")


def after_old():
    f = facts()
    out = restored(f["backup_old"])
    check("it says that the backup has no credential", "no sign-in credential of Serendip's own" in out)
    until("serendipd made its credential", credential_made, 180)
    check("it makes its credential by itself, while paused", True)
    check("paused: ana reads through her group", may("ana", f["ana"]["password"]) == [200, 403], may("ana", f["ana"]["password"]))
    check("the administrator has the password of then", may("admin", f["admin_first"])[0] == 200 and may("admin", f["admin_now"]) == "no sign-in")
    resume()
    until("groups go by ID", lambda: "name groups by ID now" in log_text(), 180)
    check("resumed: ana reads through her group, by its ID", may("ana", f["ana"]["password"]) == [200, 403])
    manages("a person is added after the restore, with a link")
    away("after-old")


def away(name):
    stop()
    log = log_text()
    f = facts()
    leaks = [n for n in ("admin_first", "admin_now", "sk", "key") if f[n] in log] + [n for n in ("ana", "bob", "cyd") if f[n]["password"] in log]
    check("serendipd's log holds none of the secrets", not leaks, leaks)
    open(os.path.join(WORK, name + ".log"), "w", encoding="utf-8").write(log)
    run("kind", "delete", "cluster", "--name", DST, "--kubeconfig", KC)
    until("the state is deleted", lambda: shutil.rmtree(STATE, ignore_errors=True) or not os.path.exists(STATE), 30, 1)  # Windows holds it a moment


def cleanup():
    if os.path.exists(FACTS):
        stop()
    for c in (SRC, DST):
        run("kind", "delete", "cluster", "--name", c, ok=False)
    run("docker", "rm", "-f", S3, ok=False)
    run("docker", "rmi", SNAP, ok=False)
    shutil.rmtree(STATE, ignore_errors=True)


os.chdir(REPO)
for s in sys.argv[2:]:
    say("==", s)
    globals()[s.replace("-", "_")]()
    if failures:
        raise SystemExit("%d FAILED: %s" % (len(failures), failures))
say("all passed:", *sys.argv[2:])
