"""Spec 032 T014 live on kind: criterion 12, the disaster test.

    python t014-live.py WORKDIR ENDPOINT

It makes a kind cluster serendip-t014 with a Serendip of its own, backs an
app up, DELETES that cluster and that Serendip's whole state, and makes both
again with nothing but ENDPOINT, its credentials (WORKDIR/garage.env) and the
encryption key as a person would have saved it. The dev cluster is never
touched, and it refuses to start if a serendip-t014 exists.

ENDPOINT is an S3 store outside the cluster. The image t014-writer:1 is built
from t014-writer.Dockerfile first. One install needs about 5 GB of memory in
Docker, so other clusters may have to be stopped. WORKDIR/serendip.exe is this
tree's CLI.
"""
import json, os, re, secrets, shutil, subprocess, sys, time

WORK, ENDPOINT = sys.argv[1:3]
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
CLUSTER, PORT, GATEWAY = "serendip-t014", 8094, 30094
NODE, CTX = CLUSTER + "-control-plane", "kind-" + CLUSTER
CLI = os.path.join(WORK, "serendip.exe")
env = dict(l.strip().split("=", 1) for l in open(os.path.join(WORK, "garage.env")))
ACCESS, SECRET, BUCKET = (env["GARAGE_DEFAULT_" + k] for k in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
PREFIX = "t014-" + secrets.token_hex(3)
# T014_REUSE=1 starts from the first install an earlier try left.
REUSE = bool(os.environ.get("T014_REUSE"))
failed, state, cli_env = [], None, {}


def run(*args, ok=True, env=None):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", errors="replace", env=env)
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:6]), r.stdout[-3000:], r.stderr[-3000:]))
    return r


def cli(*args, ok=True):
    return run(CLI, *args, ok=ok, env=cli_env)


def kube(*args, ok=True):
    return run("kubectl", "--kubeconfig", os.path.join(state, "kubeconfig"), *args, ok=ok).stdout


def items(*args):
    return json.loads(kube("get", *args, "-o", "json"))["items"]


def log(line):
    print(line, flush=True)
    with open(os.path.join(WORK, "live.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def say(text):
    log(time.strftime("%H:%M:%S ") + str(text))


def check(what, good, detail=""):
    say(("PASS " if good else "FAIL ") + what + ("  %s" % (detail,) if detail != "" else ""))
    if not good:
        failed.append(what)


def until(what, f, limit=300, every=1):
    start = time.time()
    while time.time() - start < limit:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


def install(name):
    """A new cluster with a new Serendip: its own state folder and API key."""
    global state, cli_env
    state = os.path.join(WORK, name)
    cli_env = dict(os.environ, SERENDIP_SERVER="http://localhost:%d" % PORT, SERENDIP_CONFIG_DIR=os.path.join(state, "cli"))
    if REUSE and os.path.isdir(state):
        cli_env["SERENDIP_API_KEY"] = open(os.path.join(state, "api-keys.env")).read().strip().split("=", 1)[1]
        say("%s: an install that an earlier try of this script left" % name)
        return officer()
    os.makedirs(os.path.join(state, "cli"))
    with open(os.path.join(state, "kind.yaml"), "w", newline="\n") as f:
        f.write("""kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
- role: control-plane
  extraPortMappings:
  - {containerPort: %d, hostPort: %d, listenAddress: "127.0.0.1", protocol: TCP}
containerdConfigPatches:
- |-
  [plugins."io.containerd.grpc.v1.cri".registry]
    config_path = "/etc/containerd/certs.d"
""" % (GATEWAY, GATEWAY))
    kubeconfig = os.path.join(state, "kubeconfig")
    # --kubeconfig: the person's own kubeconfig and its current context stay
    # as they are.
    run("kind", "create", "cluster", "--name", CLUSTER, "--image", "kindest/node:v1.34.0", "--config", os.path.join(state, "kind.yaml"), "--kubeconfig", kubeconfig, "--wait", "180s")
    cache = os.path.join(REPO, "profiles", "edge-1", "bench", "registry-cache.sh").replace("\\", "/")
    if run("bash", cache, "running", ok=False).returncode == 0:
        run("bash", cache, "wire", CLUSTER)
    tar = os.path.join(WORK, "images.tar")
    if not os.path.exists(tar):
        run("docker", "save", "-o", tar, "t014-writer:1")
    with open(tar, "rb") as f:
        subprocess.run(["docker", "exec", "-i", NODE, "ctr", "-n", "k8s.io", "images", "import", "-"], stdin=f, check=True, stdout=subprocess.DEVNULL)
    key = secrets.token_hex(24)
    with open(os.path.join(state, "api-keys.env"), "w") as f:
        f.write("t014=%s\n" % key)
    with open(os.path.join(state, "dev-up.env"), "w") as f:
        f.write("Kubeconfig=kubeconfig\nAddr=127.0.0.1:%d\nGatewayNodePort=%d\n" % (PORT, GATEWAY))
    cli_env["SERENDIP_API_KEY"] = key
    # Its output goes to a file: serendipd inherits the handles, and a pipe
    # would stay open for as long as it runs.
    path = os.path.join(state, "dev-up.log")
    with open(path, "w") as f:
        code = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"), "-StateDir", state, "-Cluster", CLUSTER],
                               stdout=f, stderr=f, stdin=subprocess.DEVNULL)
    if code:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read())

    def platform():
        r = cli("readiness", "--json", ok=False)
        caps = json.loads(r.stdout) if r.returncode == 0 else {}
        return all(caps.get(c, {}).get("ready") for c in ("application-platform", "storage", "secrets"))

    start = time.time()
    until("the platform is ready", platform, 1800, 5)
    say("%s: a new cluster and a new Serendip, ready %d s after serendipd started" % (name, time.time() - start))
    officer()


def officer():
    """Writing Secret values is a data action, which Owner doesn't have."""
    roles = json.loads(cli("access", "roles", "list", "--json").stdout)
    role = next(r["metadata"]["id"] for r in roles if r["spec"]["roleName"] == "Secrets Officer")
    held = json.loads(cli("access", "assignments", "list", "--json").stdout)
    if not any(a["spec"]["roleDefinitionId"] == role and a["spec"]["principal"]["id"] == "t014" for a in held):
        write("create", ["access", "assignments"], {"spec": {"principal": {"type": "apiKey", "id": "t014"}, "roleDefinitionId": role, "scope": {}}})


def destroy():
    """The disaster: the cluster, and everything Serendip knew, are gone."""
    pid = open(os.path.join(state, "serendipd.pid")).read().strip()
    if "serendipd" in run("tasklist", "/FI", "PID eq " + pid).stdout:
        run("taskkill", "/F", "/PID", pid)
        until("serendipd is gone", lambda: "serendipd" not in run("tasklist", "/FI", "PID eq " + pid).stdout, 30)
    run("kind", "delete", "cluster", "--name", CLUSTER, "--kubeconfig", os.path.join(state, "kubeconfig"))
    shutil.rmtree(state)


def get(*kind_id):
    r = cli(*kind_id[:-1], "get", kind_id[-1], "--json", ok=False)
    return json.loads(r.stdout) if r.returncode == 0 else None


def write(verb, kind, doc):
    path = os.path.join(WORK, "doc.json")
    json.dump(doc, open(path, "w"))
    return json.loads(cli(*kind, verb, "--file", path, "--json").stdout)


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return write("create", kind if isinstance(kind, list) else [kind], {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def secret(name, value):
    id = create("secrets", name, spec={"path": "t014/" + name})
    path = os.path.join(WORK, "value.json")
    json.dump({"value": value}, open(path, "w"))
    try:
        cli("secrets", "value", "set", id, "--data", "@" + path)
    finally:
        os.remove(path)
    return id


def vault(name, encryption=None):
    spec = {"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": PREFIX, "region": "garage", "accessKeySecretId": secret(name + "-access", ACCESS), "secretKeySecretId": secret(name + "-secret", SECRET)}
    if encryption:
        spec["encryptionKeySecretId"] = secret(name + "-key", encryption)
    id = create(["backup", "vault"], name, spec=spec)
    until("the vault is Ready", lambda: cond(get("backup", "vault", id)).get("status") == "True", 120)
    if encryption:
        cli("backup", "vault", "confirm-key", id, "--lastCharacters", encryption[-9:])
    return id


def search(id, *args):
    cli("backup", "vault", "search", id, *args)
    start = time.time()
    s = until("the search settled", lambda: (lambda s: s if s.get("settled") else None)(get("backup", "vault", id)["status"]["search"]), 600)
    say("the search took %d s" % (time.time() - start))
    return s


def app(project, names):
    environment = create("environments", names[0], ("Project", project))
    application = create("applications", names[1], ("Project", project))
    component = create("components", names[2], ("Application", application), {"image": "t014-writer:1", "ports": [{"name": "http", "port": 80}],
                       "volumes": [{"name": "data", "mountPath": "/data", "sizeBytes": 1 << 30}]})
    return environment, component


def deploy(environment, component):
    return create("deployments", "app", ("Environment", environment), {"component": component, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})


def serving(deployment, component, environment):
    """The app is Ready. Answers its volume and its namespace."""
    until("the app is Ready", lambda: cond(get("deployments", deployment)).get("status") == "True", 600, 2)
    v = next(v for v in json.loads(cli("volumes", "list", "--json").stdout) if v["spec"].get("component") == component and v["spec"].get("environment") == environment)
    ns = next(c["metadata"]["namespace"] for c in items("pvc", "-A") if c["metadata"]["name"] == v["status"]["claim"])
    return v, ns


def pod(ns):
    return next(p["metadata"]["name"] for p in items("pods", "-n", ns) if p["status"]["phase"] == "Running" and "deletionTimestamp" not in p["metadata"]
                and not any(l.startswith("serendip.dev/backup-") or l.startswith("serendip.dev/restore-") for l in p["metadata"].get("labels") or {}))


def sh(ns, command):
    return kube("exec", "-n", ns, pod(ns), "--", "sh", "-c", command).strip()


def files(ns):
    """Every file's checksum, owner and mode, read now."""
    return sh(ns, "cd /data && find files -type f | sort | xargs sha256sum; find files | sort | xargs stat -c '%n %u:%g:%a'")


def backup(volume, to, consistency):
    id = json.loads(cli("backup", "run", volume, "--vault", to, "--consistency", consistency, "--json").stdout)["metadata"]["id"]
    p = until("the backup settled", lambda: (lambda p: p if p["status"].get("settled") else None)(get("backup", id)), 900)
    check("a good backup (%s)" % consistency, p["status"]["phase"] == "Succeeded", "%d MB in %d files" % (p["status"].get("sizeBytes", 0) // 10**6, p["status"].get("files", 0)))
    return id


def leftovers():
    return [o["metadata"]["name"] for o in items("jobs,secrets", "-n", "serendip-backups") if o["metadata"]["name"].startswith("search-")]


if not REUSE and CLUSTER in run("kind", "get", "clusters").stdout.split():
    raise SystemExit(CLUSTER + " exists: is another run going?")
open(os.path.join(WORK, "live.log"), "w").close()
done = False
try:
    # 1. The first install, its app and its backups.
    install("one")
    first = vault("offsite")
    out = cli("backup", "vault", "create-key", first).stdout
    saved = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", out, re.M).group(1)
    cli("backup", "vault", "confirm-key", first, "--lastCharacters", saved[-9:])
    e, c = app(create("projects", "shop"), ("production", "storefront", "uploads"))
    v, ns = serving(deploy(e, c), c, e)
    old_volume = v["metadata"]["id"]
    until("the app has its files", lambda: "WHOLE" in kube("logs", "-n", ns, pod(ns)), 300)
    before = files(ns)
    check("the app has its files", before.count("\n") > 400, "%d lines of checksums, owners and modes" % (before.count("\n") + 1))
    older, newer = backup(old_volume, first, "live"), backup(old_volume, first, "stop")

    # 2. The disaster.
    destroy()
    check("the cluster and Serendip's state are gone", CLUSTER not in run("kind", "get", "clusters").stdout.split() and not os.path.exists(os.path.join(WORK, "one")))

    # 3. A new install, which knows nothing.
    install("two")
    check("it knows of no backup", json.loads(cli("backup", "list", "--json").stdout) == [])

    # 4. Without the key, nothing can be read.
    wrong = vault("wrong-key", "-".join(secrets.token_hex(2).upper() for _ in range(13)))
    project = create("projects", "recovered")
    s = search(wrong, "--project", project)
    check("the wrong key reads nothing", s["phase"] == "Failed" and s.get("reason") == "WrongKey" and not s.get("found") and json.loads(cli("backup", "list", "--json").stdout) == [], s.get("message"))

    # 5. With it, the backups say what they're of.
    second = vault("offsite", saved)
    s = search(second)
    f = (s.get("found") or [{}])[0]
    check("the search finds the volume", s["phase"] == "Succeeded" and len(s["found"]) == 1 and f["volume"] == old_volume and f["backups"] == 2 and f["recorded"] == 0, f)
    src = f.get("source") or {}
    check("by the names it had", [src.get(k) for k in ("project", "application", "component", "environment", "volume", "mountPath")] == ["shop", "storefront", "uploads", "production", "data", "/data"])
    check("looking records nothing", json.loads(cli("backup", "list", "--json").stdout) == [])
    s = search(second, "--project", project, "--volumes", old_volume)
    points = {p["metadata"]["id"]: p for p in json.loads(cli("backup", "list", "--json").stdout)}
    check("both are recorded, under their own IDs", set(points) == {older, newer} and s["found"][0]["recorded"] == 2)
    check("neither is called consistent", not any(p["status"].get("consistent") for p in points.values()))
    s = search(second, "--project", project)
    check("searching again adds nothing", s["found"][0]["recorded"] == 2 and len(json.loads(cli("backup", "list", "--json").stdout)) == 2)
    check("a search leaves nothing on the cluster", not leftovers(), leftovers())

    # 6. The app, made again under other names, gets its files back.
    e, c = app(project, ("live", "shop-again", "files"))
    start = time.time()
    new = json.loads(cli("backup", "restore", newer, "--environment", e, "--component", c, "--json").stdout)["metadata"]["id"]
    d = deploy(e, c)
    r = until("the restore settled", lambda: (lambda r: r if r.get("settled") else None)(get("volumes", new)["status"].get("restore") or {}), 900)
    check("the restore succeeded", r["phase"] == "Succeeded", cond(get("volumes", new), "Restored").get("message"))
    v, ns = serving(d, c, e)
    say("from asking to an app that serves: %d s" % (time.time() - start))
    after = files(ns)
    check("every file's checksum, owner and mode matches", after == before, "%d files" % sum(1 for l in after.splitlines() if re.match(r"[0-9a-f]{64} ", l)))
    said = kube("logs", "-n", ns, pod(ns)).split()
    check("the app never started on part of them", "WHOLE" in said and "PARTIAL" not in said, said)

    # 7. The vault goes on being useful.
    again = backup(new, second, "stop")
    cli("backup", "delete", older)
    until("the old backup is out of the vault", lambda: all(a["status"].get("settled") for a in json.loads(cli("approvals", "list", "--json").stdout) if a["spec"]["action"]["target"].get("id") == older), 600, 2)
    s = search(second)
    counts = {f["volume"]: (f["backups"], f["recorded"]) for f in s["found"]}
    check("a found backup can be deleted, and new ones are beside it", counts == {old_volume: (1, 1), new: (1, 1)}, counts)
    logs = "".join(open(os.path.join(state, n), errors="replace").read() for n in ("serendipd.log", "serendipd.out.log"))
    db = b"".join(open(os.path.join(state, n), "rb").read() for n in os.listdir(state) if n.startswith("serendipd.db"))
    check("no credential or key in the log or the store", not any(x in logs or x.encode() in db for x in (ACCESS, SECRET, saved)))
    done = True
finally:
    # T014_KEEP=1 leaves the second install up, to look at the console.
    if done and not failed and not os.environ.get("T014_KEEP"):
        destroy()
    elif state:
        say("left for a look: %s and %s" % (CLUSTER, state))
log("FAILED: %s" % failed if failed else "ALL PASSED")
sys.exit(bool(failed))
