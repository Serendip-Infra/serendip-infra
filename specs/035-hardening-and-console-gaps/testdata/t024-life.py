"""Spec 035 T024: the platform's whole life (criterion 8), driven through
Serendip's API, while the API server's audit log says who writes what.

    python t024-life.py WORKDIR STAGE...

WORKDIR (~/.serendip-t035) holds admin.kubeconfig (the cluster's administrator,
which this script's kubectl uses), serendip.kubeconfig (t024-identity.sh's,
which serendipd uses) and bin/. Helpers are spec 034's (t018-live.py).

  start stop     serendipd, by the PID this script started
  install        a new store set up through the API: the default platform
  app            a Project, two environments, an app deployed
  release        a new version, promote, roll back, a configuration change
  build          the builds package, and an app built from source
  package        the secret-files package installed and removed
  domain         t035.test with the internal CA, then localhost again
  unbuild        the builds package removed (it holds platform objects)
  observe        the observability and tracing packages installed and removed
  backup         a vault on Garage, one platform backup
  delete         an environment's app, then the Project with all in it
  refused        what an administrator's kubectl gets (enforcing, an app deployed)
  restore        a new cluster, enforcing from the start: restore and resume
  reboot         the node restarts while serendipd is stopped
  writers        every user that wrote the platform's objects (audit log)

Steps wait until the cluster has done them, so a refused controller shows.
"""
import collections, os, sys
B = os.path.abspath(sys.argv[1])
_t034 = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "034-https", "testdata", "t018-live.py")
os.environ.update(T018_STATE=B, T018_PREFIX=os.environ.get("T024_PREFIX", "t024"))
_here = os.path.abspath(__file__)
_src = open(_t034, encoding="utf-8").read().split("\nSTAGES = ")[0]
exec(compile(_src, _here, "exec"))
KC = os.path.join(B, "admin.kubeconfig")
DOMAIN = "t035.test"
NODE = os.environ.get("T024_NODE", "serendip-t035-control-plane")
SERENDIP = "serendip:control-plane"


def start(paused=False):
    if facts().get("pid"):
        raise SystemExit("started already: PID %s" % facts()["pid"])
    e = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    e.update(SERENDIP_KUBECONFIG=os.path.join(B, "serendip.kubeconfig"), SERENDIP_DB_PATH=DB, SERENDIP_ADDR="127.0.0.1:8098",
             SERENDIP_OPENBAO_CREDENTIALS_PATH=os.path.join(B, "openbao.json"), SERENDIP_GATEWAY_NODE_PORT=os.environ.get("T024_NODE_PORT", "30080"), SERENDIP_GATEWAY_SERVICE="NodePort",
             SERENDIP_TLS_ADDR="127.0.0.1:8443", SERENDIP_CONSOLE_BACKEND_ADDR="192.168.65.254")
    log = open(SERVERLOG, "a")
    p = subprocess.Popen([os.path.join(B, "bin", "serendipd-t035.exe")], env=e, cwd=B, stdout=log, stderr=log, stdin=subprocess.DEVNULL, creationflags=0x208)
    facts(pid=p.pid)
    until("healthz", lambda: http("GET", API + "/healthz")[0] == 200, 60, 1)
    say("serendipd started, PID", p.pid)


def stop():
    if facts().get("pid"):
        run("taskkill", "/F", "/PID", str(facts()["pid"]), ok=False)
        say("serendipd stopped, PID", facts()["pid"])
    facts(pid=None)


def install():
    code = until("the setup code", lambda: open(DB + ".setup-code").read().strip(), 60, 1)
    pw = secret(secrets.token_urlsafe(18))
    open(PASSWORD_FILE, "w").write(pw)
    draft = {"providers": {}, "packages": [], "admin": {"username": "admin", "password": pw}}
    h = {"Authorization": "Setup " + code}
    st, r, _ = http("POST", API + "/v1/setup/review", draft, headers=h)
    if not (r or {}).get("ok"):
        raise SystemExit("review: %s %s" % (st, scrub(r)))
    t0 = time.time()
    st, r, _ = http("POST", API + "/v1/setup/confirm", draft, headers=h)
    if st >= 300:
        raise SystemExit("confirm: %s %s" % (st, scrub(r)))
    until("installed", lambda: http("GET", API + "/v1/setup")[1].get("state") == "installed", 1800, 5)
    say("PASS installed in %.0f s" % (time.time() - t0))


def ready(kind, id, what, limit=420, also=lambda o: True):
    t0 = time.time()

    def look():
        o = api("GET", "/v1/%s/%s" % (kind, id))
        return o if cond(o["status"].get("conditions")).get("status") == "True" and o["status"].get("observedGeneration", o["metadata"].get("generation")) == o["metadata"].get("generation") and also(o) else None
    try:
        o = until(what, look, limit, 2)
    except TimeoutError:
        check(what, False, cond(api("GET", "/v1/%s/%s" % (kind, id))["status"].get("conditions")))
        raise SystemExit(1)
    say("PASS %s (%.0f s)" % (what, time.time() - t0))
    return o


def edit(kind, id, change):
    o = api("GET", "/v1/%s/%s" % (kind, id))
    change(o["spec"])
    return api("PUT", "/v1/%s/%s" % (kind, id), {"metadata": o["metadata"], "spec": o["spec"]})


def app():
    n = "t024-" + secrets.token_hex(2)
    p = create("projects", n)
    dev, prod = create("environments", "development", ("Project", p)), create("environments", "production", ("Project", p))
    a = create("applications", "shop", ("Project", p))
    c = create("components", "web", ("Application", a), {"image": "nginx:1.27-alpine", "ports": [{"name": "http", "port": 80, "expose": True}]})
    d = create("deployments", "web", ("Environment", dev), {"component": c, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
    facts(project=p, dev=dev, prod=prod, application=a, component=c, deployment=d, deployment_prod=None)
    o = ready("deployments", d, "create and deploy an app", also=lambda o: o["status"].get("endpoints"))
    url = next(e["url"] for e in o["status"]["endpoints"] if e.get("url"))
    until("the app answers", lambda: http("GET", url, timeout=5)[0] == 200, 60, 1)
    say("PASS the app answers at", url)


def release():
    f = facts()
    first = api("GET", "/v1/deployments/" + f["deployment"])["status"]["release"]
    edit("components", f["component"], lambda s: s.update(env={"T024": "two"}))
    ready("deployments", f["deployment"], "a new version is deployed", also=lambda o: o["status"].get("release") not in (None, first))
    r = api("POST", "/v1/deployments/%s/promote" % f["deployment"], {"to": f["prod"]})
    facts(deployment_prod=r["metadata"]["id"])
    ready("deployments", r["metadata"]["id"], "promote to production", also=lambda o: o["status"].get("release"))
    edit("deployments", f["deployment"], lambda s: s.update(release=first))
    ready("deployments", f["deployment"], "roll back", also=lambda o: o["status"].get("release") == first)
    pods = lambda: {x["metadata"]["name"] for x in kjson("get", "pods", "-A", "-l", "openchoreo.dev/component")["items"] if x["status"]["phase"] == "Running"}
    before = pods()
    edit("deployments", f["deployment"], lambda s: s["overrides"].setdefault("env", {}).update(T024_RESTART=secrets.token_hex(3)))
    until("a new pod", lambda: pods() - before, 120, 2)
    ready("deployments", f["deployment"], "a configuration change restarts the app with a new pod (there's no Restart in Serendip yet)")

def instance(name, capability, limit=600):
    i = create("provider-instances", name, spec={"capabilityId": capability, "providerId": name})
    ready("provider-instances", i, "install the package " + name, limit)
    return i


def capability(name):
    return next(p["capability"] for p in api("GET", "/v1/packages")["packages"] if p["provider"] == name)


def gone(path, what, limit=300):
    t0 = time.time()
    try:
        until(what, lambda: http("GET", API + path, token=token())[0] == 404, limit, 2)
        say("PASS %s (%.0f s)" % (what, time.time() - t0))
    except TimeoutError:
        check(what, False, http("GET", API + path, token=token())[1])


def build():
    f = facts()
    n = "openchoreo-workflow-plane"
    if not f.get("builds"):
        facts(builds=instance(n, capability(n)))
    c = create("components", "site", ("Application", f["application"]), {"image": "", "source": {"repository": "https://github.com/openriti-platform/sample-workloads", "path": "project-url-shortener/redis"},
                                                                     "ports": [{"name": "tcp", "port": 6379}]})
    d = create("deployments", "site", ("Environment", f["dev"]), {"component": c})
    b = until("a build ends", lambda: next((b for b in items(api("GET", "/v1/components/%s/builds" % c)) if b["status"].get("phase") in ("Succeeded", "Failed")), None), 600, 3)
    check("build from source", b["status"]["phase"] == "Succeeded", cond(b["status"].get("conditions")).get("message"))
    ready("deployments", d, "deploy what was built")


def package():
    n = "secretfiles"
    unpackage(n, instance(n, capability(n)))


def unpackage(name, i, release=None):
    api("DELETE", "/v1/provider-instances/%s?cascade=true" % i)
    gone("/v1/provider-instances/" + i, "Serendip forgets the package " + name)
    t0 = time.time()
    left = lambda: [r["name"] for r in json.loads(run("helm", "--kubeconfig", KC, "list", "-A", "-a", "-o", "json").stdout) if r["name"] == (release or name)]
    until("its release goes", lambda: not left(), 300, 3)
    say("PASS remove the package %s: its Helm release is gone (%.0f s)" % (name, time.time() - t0))


def unbuild():
    unpackage("openchoreo-workflow-plane", facts()["builds"])
    facts(builds=None)


def observe():
    """The two packages that hold platform objects of their own besides builds."""
    n, t = "openchoreo-observability-plane", "openchoreo-tracing"
    o = instance(n, capability(n), 900)
    unpackage(t, instance(t, capability(t)), "none")
    unpackage(n, o)


def domain():
    for spec, what in (({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"}, "change the domain to " + DOMAIN), ({"domainSource": "localhost"}, "and back to localhost")):
        t0 = time.time()
        api("PUT", "/v1/platform/https", dict(spec, generation=setting()["generation"]))
        until(what, settled, 600, 2)
        say("PASS %s (%.0f s)" % (what, time.time() - t0))
        if facts().get("deployment"):
            ready("deployments", facts()["deployment"], "the app is Ready after it", also=lambda o: o["status"].get("endpoints"))


def backup():
    k = json.load(open(os.path.join(B, "garage", "keys.json")))
    tok = token()
    sub = json.loads(base64.urlsafe_b64decode(tok.split(".")[1] + "==="))["sub"]
    role = next(r["metadata"]["id"] for r in items(api("GET", "/v1/authorization/roleDefinitions")) if r["spec"]["roleName"] == "Secrets Officer")
    http("POST", API + "/v1/authorization/roleAssignments", {"metadata": {"name": "t024"}, "spec": {"principal": {"type": "person", "id": sub}, "roleDefinitionId": role, "scope": {}}}, token=tok)
    ids = []
    for n in ("access", "secret"):
        s = create("secrets", "t024-" + n, spec={"path": "t024/" + n})
        until("the value of " + n, lambda: http("POST", API + "/v1/secrets/%s/value" % s, {"data": {"value": secret(k[n])}}, token=token())[0] // 100 == 2, 60, 2)
        ids.append(s)
    v = create("backupvaults", "t024", spec={"endpoint": "http://192.168.56.1:3900", "bucket": k["bucket"], "prefix": "t024-" + secrets.token_hex(3), "region": "garage", "accessKeySecretId": ids[0], "secretKeySecretId": ids[1]})
    key = api("POST", "/v1/backupvaults/%s/key" % v)["key"]
    api("POST", "/v1/backupvaults/%s/confirmkey" % v, {"lastCharacters": key[-9:]})
    ready("backupvaults", v, "a vault")
    api("PUT", "/v1/platformbackup/policy", {"metadata": {"name": "platform"}, "spec": {"vault": v, "schedule": {"frequency": "daily", "at": "03:00", "timeZone": "UTC"}, "keep": 7}})
    kit = api("POST", "/v1/platformbackup/policy/kit")["kit"]
    open(os.path.join(B, "kit.txt"), "w", encoding="utf-8", newline="\n").write(kit)
    api("POST", "/v1/platformbackup/policy/confirmkit", {"lastCharacters": re.search(r"^check: (\S+)$", kit, re.M).group(1)})
    i = api("POST", "/v1/platformbackup/backups")["metadata"]["id"]
    b = until("the platform backup", lambda: (lambda b: b if b["status"].get("settled") else None)(api("GET", "/v1/platformbackup/backups/" + i)), 900, 3)
    check("back up the platform", b["status"].get("phase") == "Succeeded", cond(b["status"].get("conditions")).get("message"))


def delete():
    f = facts()
    if f.get("deployment_prod"):
        api("DELETE", "/v1/deployments/" + f["deployment_prod"])
        gone("/v1/deployments/" + f["deployment_prod"], "delete a Deployment")
        api("DELETE", "/v1/environments/" + f["prod"])
        gone("/v1/environments/" + f["prod"], "delete an environment")
    api("DELETE", "/v1/projects/%s?cascade=true" % f["project"])
    gone("/v1/projects/" + f["project"], "delete the Project with all in it")
    until("its namespaces go", lambda: not [n for n in kjson("get", "ns")["items"] if n["metadata"]["name"].startswith("dp-")], 180, 3)
    say("PASS its namespaces are gone")
    facts(deployment=None, deployment_prod=None)


STAGES = dict(start=start, stop=stop, install=install, app=app, release=release, build=build, package=package, domain=domain, backup=backup, delete=delete, unbuild=unbuild, observe=observe)


def reboot():
    """The node restarts with Serendip stopped, then Serendip starts: everything comes back (criterion 9)."""
    run("docker", "restart", NODE)
    t0 = time.time()
    until("the API server", lambda: kube("get", "--raw=/readyz", ok=False).returncode == 0, 120, 2)
    who = json.loads(run("kubectl", "--kubeconfig", os.path.join(B, "serendip.kubeconfig"), "auth", "whoami", "-o", "json").stdout)["status"]["userInfo"]["username"]
    check("Serendip's certificate still works after the node's restart", who == SERENDIP, who)
    ks = [k for k in kjson("get", "validatingadmissionpolicybinding")["items"] if k["metadata"]["name"].startswith("serendip-platform-")]
    check("the policies are still there and enforce", len(ks) == 2 and all("Deny" in k["spec"]["validationActions"] for k in ks))
    start()
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 300, 3)
    ready("deployments", facts()["deployment"], "the app is Ready again", also=lambda o: o["status"].get("endpoints"))
    url = next(e["url"] for e in api("GET", "/v1/deployments/" + facts()["deployment"])["status"]["endpoints"] if e.get("url"))
    until("the app answers", lambda: http("GET", url, timeout=5)[0] == 200, 180, 2)
    say("PASS the app answers %.0f s after the restart" % (time.time() - t0))


def restore():
    """`serendipd restore` onto a new cluster that enforces before anything is installed, then the resume."""
    t0 = time.time()
    e = {k: v for k, v in os.environ.items() if not k.startswith("SERENDIP_")}
    r = run(os.path.join(B, "bin", "serendipd-t035.exe"), "restore", "--kit", os.path.join(B, "kit.txt"), "--kubeconfig", os.path.join(B, "serendip.kubeconfig"),
            "--db", DB, "--credentials", os.path.join(B, "openbao.json"), ok=False, env=e, stdin="restore\n", timeout=900)
    open(os.path.join(B, "restore.txt"), "w", encoding="utf-8").write(r.stdout + r.stderr)
    if not check("restore the platform's backup", r.returncode == 0, "%.0f s" % (time.time() - t0)):
        raise SystemExit(scrub((r.stdout + r.stderr)[-1500:]))
    start()
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 900, 5)

    def platform():
        c = http("GET", API + "/v1/readiness", token=token())[1]
        c = c.get("capabilities", c)
        return all((c.get(n) or {}).get("ready") for n in ("secrets", "gateway", "application-platform", "identity"))
    until("the platform is ready, paused", platform, 900, 5)
    v = api("GET", "/v1/platform/restore")
    api("POST", "/v1/platform/restore/resume", {"version": v["version"], "volumes": {}})
    say("PASS the platform is installed, and resumed (%.0f s)" % (time.time() - t0))
    d = next(d for d in items(api("GET", "/v1/deployments")) if d["metadata"]["name"] == "web")
    facts(deployment=d["metadata"]["id"])
    ready("deployments", d["metadata"]["id"], "the app from before the restore is Ready", 600, also=lambda o: o["status"].get("endpoints"))


def audit():
    out = subprocess.run(["docker", "exec", NODE, "sh", "-c", "cat /var/log/kubernetes/audit*.log"], capture_output=True).stdout.decode("utf-8", "replace")
    for l in out.splitlines():
        try:
            yield json.loads(l)
        except ValueError:
            pass


def ours(e):
    r = e.get("objectRef") or {}
    return r.get("apiGroup") == "openchoreo.dev" or r.get("name") == "serendip-deny-openchoreo-api" or \
        (e["verb"].startswith("delete") and (r.get("resource") == "namespaces" and re.match(r"openchoreo-|dp-|workflows-", r.get("name", "")) or r.get("resource") == "customresourcedefinitions" and r.get("name", "").endswith(".openchoreo.dev")))


def writers():
    since = os.environ.get("T024_SINCE", "")
    who, refused = collections.defaultdict(collections.Counter), collections.Counter()
    agents, ex = collections.defaultdict(collections.Counter), {}
    for e in audit():
        if not ours(e) or e["stageTimestamp"] < since or e.get("stage") != "ResponseComplete":
            continue
        r, u = e["objectRef"], (e.get("impersonatedUser") or e["user"])["username"]
        what = "%s %s%s" % (e["verb"], r["resource"], "/" + r["subresource"] if r.get("subresource") else "")
        who[u][what] += 1
        agents[u][(e.get("userAgent") or "").split(" ")[0]] += 1
        ex.setdefault(u, "%s %s/%s" % (what, r.get("namespace", ""), r.get("name", "")))
        if any("validation_failure" in k for k in e.get("annotations") or {}) or e.get("responseStatus", {}).get("code") == 403:
            refused[(u, what, e.get("responseStatus", {}).get("code"))] += 1
    lines = []
    for u, c in sorted(who.items(), key=lambda x: -sum(x[1].values())):
        lines.append("%s: %d writes, for example %s\n    agents: %s\n    %s" % (u, sum(c.values()), ex[u], dict(agents[u].most_common(4)), ", ".join("%s %d" % x for x in c.most_common())))
    lines.append("\nnot on the list (warned about or refused):")
    lines += ["  %s: %s, answer %s, %d times" % (*k, n) for k, n in refused.most_common()] or ["  nobody"]
    text = "\n".join(lines)
    print(text)
    write(os.environ.get("T024_OUT", "writers"), "who wrote the platform's objects" + (" since " + since if since else ""), text)


def refused():
    """An administrator's kubectl, while the policies enforce (criteria 7 and 9). Run with an app deployed."""
    P = "openchoreo-control-plane"
    ed = os.path.join(B, "editor.py")
    open(ed, "w").write("import re, sys\np = sys.argv[-1]\ns = open(p).read()\nopen(p, 'w').write(re.sub(r'(?m)^metadata:$', 'metadata:\\n  labels: {t024: x}', re.sub(r'(?ms)^  labels:\\n(    .*?\\n)+', '', s), count=1))\n")
    editor = dict(os.environ, KUBE_EDITOR='"%s" -I "%s"' % (sys.executable.replace("\\", "/"), ed.replace("\\", "/")))
    comp = kjson("get", "components.openchoreo.dev", "-n", P)["items"][0]["metadata"]["name"]
    app_ns = next(n["metadata"]["name"] for n in kjson("get", "ns")["items"] if n["metadata"]["name"].startswith("dp-"))
    pr = kjson("get", "projects.openchoreo.dev", "-n", P)["items"][0]
    obj = json.dumps({"apiVersion": pr["apiVersion"], "kind": "Project", "metadata": {"name": "t024-by-hand", "namespace": P}, "spec": pr["spec"]})
    tries = {
        "edit a Component": (["edit", "components.openchoreo.dev", comp, "-n", P], None),
        "patch a Component": (["patch", "components.openchoreo.dev", comp, "-n", P, "--type", "merge", "-p", '{"metadata":{"labels":{"t024":"x"}}}'], None),
        "patch a DataPlane's status": (["patch", "dataplanes.openchoreo.dev", "default", "-n", P, "--subresource", "status", "--type", "merge", "-p", '{"status":{"observedGeneration":99}}'], None),
        "create a Project": (["create", "-f", "-"], obj),
        "delete a Component": (["delete", "components.openchoreo.dev", comp, "-n", P], None),
        "delete every ReleaseBinding": (["delete", "releasebindings.openchoreo.dev", "--all", "-n", P], None),
        "delete the platform's Namespace": (["delete", "ns", P, "--wait=false"], None),
        "delete an app's Namespace": (["delete", "ns", app_ns, "--wait=false"], None),
        "delete a CRD": (["delete", "crd", "projects.openchoreo.dev", "--wait=false"], None),
        "patch the policy that closes the API": (["patch", "networkpolicy", "serendip-deny-openchoreo-api", "-n", P, "--type", "merge", "-p", '{"spec":{"podSelector":{"matchLabels":{"t024":"x"}}}}'], None),
        "delete the policy that closes the API": (["delete", "networkpolicy", "serendip-deny-openchoreo-api", "-n", P], None),
    }
    out = []
    for what, (args, stdin) in tries.items():
        r = run("kubectl", "--kubeconfig", KC, *args, ok=False, stdin=stdin, env=editor, timeout=40)
        said = (r.stderr + r.stdout).strip()
        check("refused: " + what, r.returncode != 0 and "Serendip manages this object" in said, "" if r.returncode else said[:200])
        out.append("$ kubectl %s\n%s" % (" ".join(args), said[-700:]))
    check("reading works", kube("get", "components.openchoreo.dev", "-A", ok=False).returncode == 0)
    check("other Namespaces can be made and deleted", kube("create", "ns", "t024-other", ok=False).returncode == 0 and kube("delete", "ns", "t024-other", ok=False).returncode == 0)
    r = kube("--as", SERENDIP, "annotate", "components.openchoreo.dev", comp, "-n", P, "t024=x", ok=False)
    check("break-glass (a), --as " + SERENDIP + ", passes", r.returncode == 0, r.stderr[:200])
    kube("--as", SERENDIP, "annotate", "components.openchoreo.dev", comp, "-n", P, "t024-", ok=False)
    write("refused", "what an administrator's kubectl gets", "\n\n".join(out))


STAGES.update(restore=restore, reboot=reboot, writers=writers, refused=refused)
if __name__ == "__main__":
    for s in sys.argv[2:]:
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
