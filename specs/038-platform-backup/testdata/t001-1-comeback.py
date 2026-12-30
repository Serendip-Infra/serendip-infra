"""Spec 038 T001 items 1, 3, 4 and 5: does it all come back from the store,
OpenBao's folder and ThunderID's volumes alone?

    python t001-1-comeback.py WORKDIR STAGE...

Stages, in order: install seed facts outage save destroy fill start facts2
WORKDIR has serendip.exe and serendipd.exe's parent bin/. The cluster is
serendip-t038, deleted and made again; no other cluster is touched. Test
passwords and values are random and stay in WORKDIR.
"""
import base64, hashlib, json, os, re, secrets, shutil, socket, sqlite3, subprocess, sys, time, urllib.error, urllib.parse, urllib.request

WORK = os.path.abspath(sys.argv[1])
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
HERE = os.path.dirname(os.path.abspath(__file__))
CLUSTER, PORT, GATEWAY = "serendip-t038", 8098, 30098
NODE, CLI, API = CLUSTER + "-control-plane", os.path.join(WORK, "bin", "serendip.exe"), "http://localhost:8098"
STATE, SAVED, FACTS = os.path.join(WORK, "state"), os.path.join(WORK, "saved"), os.path.join(WORK, "facts.json")
KC = os.path.join(STATE, "kubeconfig")
NS_ID, NS_SYS = "serendip-identity", "serendip-system"
ID_CLAIMS = ["thunderid-database-pvc", "thunderid-certs-pvc", "thunderid-secrets-pvc"]
APP = "t038-writer:1"


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(os.path.join(WORK, "comeback.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def run(*args, ok=True, env=None, stdin=None, raw=False):
    r = subprocess.run(args, capture_output=True, env=env, input=stdin)
    out, err = (r.stdout if raw else r.stdout.decode("utf-8", "replace")), r.stderr.decode("utf-8", "replace")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:8]), "" if raw else out[-2500:], err[-2500:]))
    return subprocess.CompletedProcess(args, r.returncode, out, err)


def kube(*args, ok=True, stdin=None):
    return run("kubectl", "--kubeconfig", KC, *args, ok=ok, stdin=stdin).stdout


def kget(*args):
    return json.loads(kube("get", *args, "-o", "json"))


def facts(**new):
    f = json.load(open(FACTS)) if os.path.exists(FACTS) else {}
    if new:
        f.update(new)
        json.dump(f, open(FACTS, "w"), indent=1)
    return f


def key():
    return open(os.path.join(STATE, "api-keys.env")).read().strip().split("=", 1)[1]


def cli(*args, ok=True):
    return run(CLI, *args, ok=ok, env=dict(os.environ, SERENDIP_SERVER=API, SERENDIP_API_KEY=key(), SERENDIP_CONFIG_DIR=os.path.join(STATE, "cli")))


def lst(*kind):
    return json.loads(cli(*kind, "list", "--json").stdout) or []


def get(kind, id):
    r = cli(*kind.split(), "get", id, "--json", ok=False)
    return json.loads(r.stdout) if r.returncode == 0 else None


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    p = os.path.join(WORK, "doc.json")
    json.dump({"metadata": meta, "spec": spec or {}}, open(p, "w"))
    return json.loads(cli(*kind.split(), "create", "--file", p, "--json").stdout)["metadata"]["id"]


def ensure(kind, name, owner=None, spec=None):
    """create, or the one an earlier try made."""
    for o in lst(*kind.split()):
        if o["metadata"]["name"] == name and (not owner or any(x["id"] == owner[1] for x in o["metadata"].get("ownerRefs") or [])):
            return o["metadata"]["id"]
    return create(kind, name, owner, spec)


def cond(o, t="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == t), {})


def until(what, f, limit=600, every=2):
    start = time.time()
    while time.time() - start < limit:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


# --- people -------------------------------------------------------------------
class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a):
        return None


def http(method, url, body=None, token=None, form=False):
    data, h = None, {}
    u = urllib.parse.urlparse(url)
    if (u.hostname or "").endswith(".localhost"):  # Windows doesn't resolve these outside a browser
        h["Host"], url = u.netloc, u._replace(netloc="127.0.0.1:%d" % u.port).geturl()
    if body is not None:
        data = urllib.parse.urlencode(body).encode() if form else json.dumps(body).encode()
        h["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
    if token:
        h["Authorization"] = "Bearer " + token
    try:
        r = urllib.request.build_opener(NoRedirect).open(urllib.request.Request(url, data=data, headers=h, method=method), timeout=20)
    except urllib.error.HTTPError as e:
        r = e
    raw = r.read()
    try:
        return r.status, json.loads(raw) if raw else {}, r.headers
    except ValueError:
        return r.status, raw[:300].decode("utf-8", "replace"), r.headers


def sign_in(base, user, password, client="serendip", redirect="http://127.0.0.1:8250/callback", extra=None):
    """The steps of ThunderID's own sign-in page (clients.go). Answers the token, or why not."""
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    q = dict({"response_type": "code", "client_id": client, "redirect_uri": redirect, "scope": "openid profile", "state": "s",
              "code_challenge": challenge, "code_challenge_method": "S256"}, **(extra or {}))
    st, _, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlparse(h.get("Location") or "").query)
    if "executionId" not in loc:
        return None, "authorize answered %d" % st
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    src = open(os.path.join(REPO, "providers", "identity", "thunderid", "clients.go"), encoding="utf-8").read()
    action = re.search(r'credentialsAction\s*=\s*"([^"]+)"', src).group(1)
    if any(a.get("ref") == "use_username" for a in (step.get("data") or {}).get("actions") or []):  # spec 040: the email's form comes first
        _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "use_username"})
    st, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": action, "inputs": {"username": user, "password": password}})
    if not isinstance(done, dict) or not done.get("assertion"):
        return None, "credentials not accepted (%d)" % st
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    code = urllib.parse.parse_qs(urllib.parse.urlparse(cb["redirect_uri"]).query)["code"][0]
    st, tok, _ = http("POST", base + "/oauth2/token", dict({"grant_type": "authorization_code", "client_id": client, "code": code, "redirect_uri": redirect, "code_verifier": verifier},
                      **({"resource": extra["resource"]} if extra and "resource" in extra else {})), form=True)
    return tok.get("access_token"), "token answered %d" % st


def issuer():
    return "http://identity.localhost:%d" % GATEWAY


def value_matches():
    """Reads the Secret's value through the API, and answers only whether it's the first install's."""
    f = facts()
    try:
        st, v, _ = http("GET", API + "/v1/secrets/%s/value" % f["secret"], token=key())
    except OSError:
        return False
    return st == 200 and f["word"] in json.dumps(v)


def audit_rows():
    db = sqlite3.connect("file:%s?mode=ro" % os.path.join(STATE, "serendipd.db").replace("\\", "/"), uri=True)
    n = db.execute("select count(*), min(at) from audit_log").fetchone()
    db.close()
    return n


def admin_password():
    return base64.b64decode(kget("secret", "serendip-identity-admin", "-n", NS_ID)["data"]["password"]).decode()


class Forward:
    """The management API, which the gateway doesn't route."""
    def __enter__(self):
        s = socket.socket(); s.bind(("127.0.0.1", 0)); self.port = s.getsockname()[1]; s.close()
        self.p = subprocess.Popen(["kubectl", "--kubeconfig", KC, "-n", NS_ID, "port-forward", "svc/thunderid-service", "%d:8090" % self.port], stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.p.stdout.readline()
        self.base = "http://127.0.0.1:%d" % self.port
        src = open(os.path.join(REPO, "providers", "identity", "thunderid", "clients.go"), encoding="utf-8").read()
        c = lambda n: re.search(r'%s\s*=\s*"([^"]+)"' % n, src).group(1)
        self.token, why = sign_in(self.base, "admin", admin_password(), c("consoleClientID"), issuer() + "/console", {"scope": c("systemScope"), "resource": c("systemResource")})
        if not self.token:
            raise SystemExit("no management sign-in: " + why)
        return self

    def __exit__(self, *a):
        self.p.kill()


def who(token):
    """What serendipd lets this token do: reads, and a write only an Owner may make (an empty body, so nothing is made)."""
    return {"GET projects": http("GET", API + "/v1/projects", token=token)[0], "POST backupvaults": http("POST", API + "/v1/backupvaults", {}, token=token)[0]}


# --- stages -------------------------------------------------------------------
def cluster():
    if CLUSTER in run("kind", "get", "clusters").stdout.split():
        raise SystemExit(CLUSTER + " exists")
    os.makedirs(STATE, exist_ok=True)
    with open(os.path.join(STATE, "kind.yaml"), "w", newline="\n") as f:
        f.write(open(os.path.join(REPO, "profiles", "edge-1", "bench", "kind-t470.yaml"), encoding="utf-8").read().replace("30080", str(GATEWAY)))
    run("kind", "create", "cluster", "--name", CLUSTER, "--image", "kindest/node:v1.34.0", "--config", os.path.join(STATE, "kind.yaml"), "--kubeconfig", KC, "--wait", "180s")
    cache = os.path.join(REPO, "profiles", "edge-1", "bench", "registry-cache.sh").replace("\\", "/")
    if run("bash", cache, "running", ok=False).returncode == 0:
        run("bash", cache, "wire", CLUSTER)
    for image in (APP, "alpine:3"):
        tar = os.path.join(WORK, re.sub(r"\W", "_", image) + ".tar")
        if not os.path.exists(tar):
            run("docker", "save", "-o", tar, image)
        with open(tar, "rb") as f:
            subprocess.run(["docker", "exec", "-i", NODE, "ctr", "-n", "k8s.io", "images", "import", "-"], stdin=f, check=True, stdout=subprocess.DEVNULL)


def serve():
    path = os.path.join(STATE, "dev-up.log")
    with open(path, "w") as f:
        code = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"), "-StateDir", STATE, "-Cluster", CLUSTER, "-NoBuild"], stdout=f, stderr=f, stdin=subprocess.DEVNULL)
    if code:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read()[-3000:])
    start = time.time()
    caps = ("application-platform", "storage", "secrets", "identity", "gateway")

    def ready():
        r = cli("readiness", "--json", ok=False)
        c = json.loads(r.stdout) if r.returncode == 0 else {}
        return all(c.get(x, {}).get("ready") for x in caps)
    until("the platform is ready", ready, 1800, 3)
    say("platform ready %d s after serendipd started" % (time.time() - start))


def stop():
    pid = open(os.path.join(STATE, "serendipd.pid")).read().strip()
    if "serendipd" in run("tasklist", "/FI", "PID eq " + pid).stdout:
        run("taskkill", "/F", "/PID", pid)
        until("serendipd is gone", lambda: "serendipd" not in run("tasklist", "/FI", "PID eq " + pid).stdout, 30, 0.3)


def install():
    cluster()
    os.makedirs(os.path.join(STATE, "bin"), exist_ok=True)
    shutil.copy(os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(STATE, "bin", "serendipd.exe"))
    open(os.path.join(STATE, "api-keys.env"), "w").write("t038=%s\n" % secrets.token_hex(24))
    open(os.path.join(STATE, "dev-up.env"), "w").write("Kubeconfig=kubeconfig\nAddr=127.0.0.1:%d\nGatewayNodePort=%d\n" % (PORT, GATEWAY))
    serve()


def seed():
    role = next(r["metadata"]["id"] for r in lst("access", "roles") if r["spec"]["roleName"] == "Secrets Officer")
    if not any(a["spec"]["roleDefinitionId"] == role and a["spec"]["principal"]["id"] == "t038" for a in lst("access", "assignments")):
        create("access assignments", "", None, {"principal": {"type": "apiKey", "id": "t038"}, "roleDefinitionId": role, "scope": {}})
    builds = ensure("provider-instances", "builds", None, {"capabilityId": "build", "providerId": "openchoreo-workflow-plane"})
    value = secrets.token_hex(16)
    sec = ensure("secrets", "greeting", None, {"path": "t038/greeting"})
    p = os.path.join(WORK, "value.json")
    json.dump({"word": value}, open(p, "w"))
    cli("secrets", "value", "set", sec, "--data", "@" + p)
    os.remove(p)
    project = ensure("projects", "shop")
    env, app = ensure("environments", "production", ("Project", project)), ensure("applications", "store", ("Project", project))
    small = {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}
    http80 = [{"name": "http", "port": 80}]
    comps = {
        "volume": {"image": APP, "ports": http80, "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 28}]},
        "secret": {"image": "nginx:1.27-alpine", "ports": http80, "secretEnv": [{"env": "WORD", "secret": sec, "key": "word"}]},
        "source": {"source": {"repository": "https://github.com/serendipinfra/serendip-t014-public"}, "ports": http80},
    }
    out = {}
    for name, spec in comps.items():
        if name == "source":
            until("the builds package is Ready", lambda: cond(get("provider-instances", builds)).get("status") == "True", 900, 3)
            say("the builds package is Ready")
        c = ensure("components", name, ("Application", app), spec)
        out[name] = {"component": c, "deployment": ensure("deployments", name, ("Environment", env), {"component": c, "overrides": small})}
    facts(secret=sec, word=value, project=project, apps=out)
    for name, a in out.items():
        until(name + " is Ready", lambda: cond(get("deployments", a["deployment"])).get("status") == "True", 1500, 3)
        say("seeded and Ready:", name)


def snapshot(label):
    """What's true now, to compare before with after."""
    f, out = facts(), {}
    for name, a in f["apps"].items():
        d = get("deployments", a["deployment"])
        c = cond(d)
        out[name] = {"ready": c.get("status"), "reason": c.get("reason"), "message": (c.get("message") or "")[:200], "others": {x["type"]: x.get("reason") for x in d["status"].get("conditions", []) if x["status"] != "True"}, "status": {k: v for k, v in d["status"].items() if k != "conditions"}}
        say(label, name, json.dumps({k: out[name][k] for k in ("ready", "reason", "message", "others")}))
    say(label, "the Secret's value matches:", value_matches())
    for i in lst("provider-instances"):
        say(label, "package", i["spec"]["capabilityId"], cond(i).get("status"), cond(i).get("reason"))
    for vol in lst("volumes"):
        say(label, "volume", vol["spec"].get("name"), {c["type"]: (c["status"], c["reason"]) for c in vol["status"].get("conditions", [])})
    say(label, "audit rows, and the oldest:", audit_rows())
    pods = [(p["metadata"]["namespace"], p["metadata"]["name"], p["status"]["phase"]) for p in kget("pods", "-A")["items"]]
    say(label, "pods not Running or Succeeded:", [p for p in pods if p[2] not in ("Running", "Succeeded")])
    return out


def people(label, make=False):
    """admin and a second person, with their IDs; make creates the second."""
    f = facts()
    with Forward() as t:
        if make:
            pw = secrets.token_urlsafe(18)
            st, me, _ = http("GET", t.base + "/users?limit=5", token=t.token)
            ou, typ = me["users"][0].get("ouId"), me["users"][0].get("type")
            st, u, _ = http("POST", t.base + "/users", {"ouId": ou, "type": typ, "attributes": {"username": "ana", "password": pw, "email": "ana@example.com", "name": "Ana"}}, token=t.token)
            say("second person made:", st, "" if st == 201 else u)
            reader = next(r["metadata"]["id"] for r in lst("access", "roles") if r["spec"]["roleName"] == "Reader")
            create("access assignments", "", None, {"principal": {"type": "person", "id": u["id"]}, "roleDefinitionId": reader, "scope": {}})
            f = facts(ana=u["id"], ana_password=pw, admin_password=admin_password())
        st, users, _ = http("GET", t.base + "/users?limit=100", token=t.token)
        say(label, "people and IDs:", sorted((u["attributes"].get("username"), u["id"]) for u in users["users"]))
    tokens = {}
    for user, pw in (("admin", f["admin_password"]), ("ana", f["ana_password"])):
        tok, why = sign_in(issuer(), user, pw)
        tokens[user] = tok
        say(label, user, "signs in with the first install's password:", bool(tok), "" if tok else why, who(tok) if tok else "")
    return tokens


def node_path(ns, claim):
    vol = kget("pvc", claim, "-n", ns)["spec"]["volumeName"]
    s = kget("pv", vol)["spec"]
    return (s.get("hostPath") or s.get("local"))["path"]


def scale(which, n):
    kube("scale", "-n", *(([NS_SYS, "statefulset/openbao"]) if which == "openbao" else ([NS_ID, "deployment/thunderid-deployment"])), "--replicas=%d" % n)


def gone(ns, label):
    return not [p for p in kget("pods", "-n", ns)["items"] if label in p["metadata"]["name"] and "setup" not in p["metadata"]["name"]]


def save():
    os.makedirs(SAVED, exist_ok=True)
    stop()
    for n in os.listdir(STATE):
        if n.startswith("serendipd.db") or n in ("openbao-init.json", "api-keys.env", "dev-up.env"):
            shutil.copy(os.path.join(STATE, n), os.path.join(SAVED, n))
    json.dump(kget("secret", "serendip-identity-admin", "-n", NS_ID)["data"], open(os.path.join(SAVED, "admin.json"), "w"))
    open(os.path.join(SAVED, "thunderid-values.json"), "w").write(run("helm", "--kubeconfig", KC, "-n", NS_ID, "get", "values", "thunderid", "-o", "json").stdout)
    scale("openbao", 0); scale("thunderid", 0)
    until("both are stopped", lambda: gone(NS_SYS, "openbao") and gone(NS_ID, "thunderid"), 120, 0.5)
    for ns, claim in [(NS_SYS, "openbao-data")] + [(NS_ID, c) for c in ID_CLAIMS]:
        data = run("docker", "exec", NODE, "tar", "-C", node_path(ns, claim), "-cf", "-", ".", raw=True).stdout
        open(os.path.join(SAVED, claim + ".tar"), "wb").write(data)
        say("saved", claim, len(data), "bytes")


def destroy():
    assert os.path.getsize(os.path.join(SAVED, "thunderid-database-pvc.tar")) > 10000
    run("kind", "delete", "cluster", "--name", CLUSTER, "--kubeconfig", KC)
    shutil.move(STATE, STATE + "-one-" + time.strftime("%H%M%S"))
    say("the cluster is gone")


def filler(ns, claim):
    """Replaces what's in claim with the saved files, through a pod, as a Job would."""
    name = "fill-" + claim
    kube("apply", "-f", "-", stdin=json.dumps({"apiVersion": "v1", "kind": "Pod", "metadata": {"name": name, "namespace": ns}, "spec": {
        "restartPolicy": "Never", "volumes": [{"name": "d", "persistentVolumeClaim": {"claimName": claim}}],
        "containers": [{"name": "c", "image": "alpine:3", "imagePullPolicy": "IfNotPresent", "command": ["sleep", "3600"], "volumeMounts": [{"name": "d", "mountPath": "/d"}]}]}}).encode())
    kube("wait", "-n", ns, "--for=condition=Ready", "pod/" + name, "--timeout=120s")
    kube("exec", "-n", ns, name, "--", "sh", "-c", "find /d -mindepth 1 -delete")
    kube("exec", "-i", "-n", ns, name, "--", "tar", "-C", "/d", "-xf", "-", stdin=open(os.path.join(SAVED, claim + ".tar"), "rb").read())
    say("filled", claim, kube("exec", "-n", ns, name, "--", "sh", "-c", "find /d -type f | wc -l").strip(), "files")
    kube("delete", "pod", name, "-n", ns, "--now")


def fill():
    cluster()
    for ns in (NS_SYS, NS_ID):
        kube("create", "namespace", ns)
    kube("apply", "-f", "-", stdin=json.dumps({"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": {"name": "openbao-data", "namespace": NS_SYS},
         "spec": {"accessModes": ["ReadWriteOnce"], "resources": {"requests": {"storage": "1Gi"}}}}).encode())
    filler(NS_SYS, "openbao-data")
    kube("apply", "-f", "-", stdin=json.dumps({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "serendip-identity-admin", "namespace": NS_ID, "labels": {"app.kubernetes.io/managed-by": "serendip"}},
         "data": json.load(open(os.path.join(SAVED, "admin.json")))}).encode())
    src = open(os.path.join(REPO, "providers", "identity", "thunderid", "values.go"), encoding="utf-8").read()
    version = re.search(r'ChartVersion\s*=\s*"([^"]+)"', src).group(1)
    run("helm", "--kubeconfig", KC, "upgrade", "--install", "thunderid", "oci://ghcr.io/thunder-id/helm-charts/thunderid", "--version", version, "--namespace", NS_ID,
        "-f", os.path.join(SAVED, "thunderid-values.json"), "--set", "deployment.replicaCount=0", "--wait", "--timeout", "8m")
    say("thunderid installed with no replicas")
    for c in ID_CLAIMS:
        filler(NS_ID, c)


def start():
    os.makedirs(os.path.join(STATE, "bin"), exist_ok=True)
    shutil.copy(os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(STATE, "bin", "serendipd.exe"))
    for n in ("serendipd.db", "serendipd.db-wal", "openbao-init.json", "api-keys.env", "dev-up.env"):
        if os.path.exists(os.path.join(SAVED, n)):
            shutil.copy(os.path.join(SAVED, n), os.path.join(STATE, n))
    serve()


def facts2():
    end, last = time.time() + 900, None
    while time.time() < end:
        now = {n: (cond(get("deployments", a["deployment"])).get("status"), cond(get("deployments", a["deployment"])).get("reason")) for n, a in facts()["apps"].items()}
        if now != last:
            say("after:", now)
            last = now
        if all(v[0] == "True" for v in now.values()):
            break
        time.sleep(5)
    snapshot("after")
    people("after")
    old = facts().get("old_token")
    if old:
        say("after: a token signed by the first install is accepted:", who(old))


def before():
    snapshot("before")
    facts(old_token=people("before", make="ana" not in facts())["ana"])


def outage():
    """Item 4: from scaling to zero until it serves again."""
    import threading
    for what in (["openbao"], ["thunderid"], ["openbao", "thunderid"]):
        took = []
        for _ in range(5):
            t0 = time.time()
            for w in what:
                scale(w, 0)
            until("stopped", lambda: all(gone(*((NS_SYS, "openbao") if w == "openbao" else (NS_ID, "thunderid"))) for w in what), 120, 0.1)
            stopped = time.time() - t0
            for w in what:
                scale(w, 1)

            def back():
                a = "openbao" not in what or value_matches()
                try:
                    b = "thunderid" not in what or http("GET", issuer() + "/.well-known/openid-configuration")[0] == 200
                except OSError:
                    b = False
                return a and b
            until("serving", back, 180, 0.2)
            took.append((round(stopped, 1), round(time.time() - t0, 1)))
            time.sleep(12)
        say("outage", "+".join(what), "(stopped after, serving after) s:", took)


stages = {"install": install, "seed": seed, "facts": before, "outage": outage, "save": save, "destroy": destroy, "fill": fill, "start": start, "facts2": facts2, "snapshot": lambda: snapshot("now")}
for s in sys.argv[2:]:
    t = time.time()
    say("== " + s)
    stages[s]()
    say("== %s took %d s" % (s, time.time() - t))
