"""Spec 035 T038: the live check on the L480, on the machine itself, as the user `serendip`.

    python3 t038-live.py WORKDIR STAGE...      (t038-setup.sh lays the files out in ~/t038)

T024's, T027's and T032's stages work here too; this file says where things are on a
machine that install.sh set up: serendipd is a systemd service, the domain is real, the
certificates come from Serendip's own CA. What needs root is t038-root.sh's.

  before    on the build before the spec: a Project with an app, and what its objects are
  after     on this build: the old app wasn't touched, and has a new address and the old one
  report    the protection starts by warning; then an Owner turns enforcing on
  sample    the React sample with its port left empty: built, opened, its files answer (34, 35)
  wrong     an app on a wrong port says so, and stops saying so when it's put right (35)
  twins     two apps of the same name in two Projects have two addresses (34)
  repackage the secret-files package removed and installed again
  move      the domain changed to t035.test and back; the CA stays the same
  terminal  the CLI's terminal over HTTPS through the gateway, signed in as a person (14)
  backup    a vault on the S3 store of t038-garage.sh (on the desktop), and one platform backup
  unbackup  the policy and the vault removed again
  stopped   run by t038-root.sh while Serendip is stopped: refused, and the apps answer (9)
  opened    run by t038-root.sh after break-glass (b): the same change goes through (11)
  back      after the start: it's refused again
  returned  after the machine's restart: everything came back by itself (9)
  noted     before the wipe: what the restore must bring back
  restore   after it: the backup restored through the setup API, which the wizard uses, and resumed (8)
  restored  the apps, addresses, authority, domain and protection are as they were
  clean     the Projects this made are deleted, and nothing of them is left
"""
import os, sys
os.umask(0o077)
_t032 = os.path.join(os.path.dirname(os.path.abspath(__file__)), "t032-live.py")
os.environ["T024_PREFIX"] = "t038"
exec(compile(open(_t032, encoding="utf-8").read().split('\nif __name__ == "__main__":')[0], _t032, "exec"))
API = "http://127.0.0.1:8088"
KC = os.path.expanduser("~/.kube/config")
DB = "/var/lib/serendip/serendip.db"
CLI = "/usr/local/bin/serendip"
P = "openchoreo-control-plane"
NODE_IP = "192.168.1.22"
os.environ["PATH"] = "/usr/local/lib/serendip/bin:" + os.environ["PATH"] + ":" + os.path.expanduser("~/bin")
_masks += [(NODE_IP, "192.0.2.10"), (NODE_IP.replace(".", "-"), "192-0-2-10"), ("100.80.135.53", "192.0.2.11")]
# t035.test is in no DNS: its names lead to the node's gateway.
socket.getaddrinfo = lambda host, *a, **k: _gai(NODE_IP if isinstance(host, str) and (host == DOMAIN or host.endswith("." + DOMAIN)) else host, *a, **k)
PASSWORD_FILE = os.path.join(B, "admin-password.txt")
if not os.path.exists(PASSWORD_FILE):
    open(PASSWORD_FILE, "w").write(secret_data("serendip-identity-admin", "serendip-identity")["password"].decode())
secret(open(PASSWORD_FILE).read().strip())


def trust():
    """What this machine's Python trusts: the system's authorities and Serendip's own."""
    c = ssl.create_default_context()
    c.load_verify_locations(cafile=internal_ca())
    return c


PLAIN = urllib.request.build_opener(NoRedirect, urllib.request.HTTPSHandler(context=trust()))


def url_of(d):
    return next(e["url"] for e in api("GET", "/v1/deployments/" + d)["status"]["endpoints"] if e.get("url"))


def answers(url, limit=90):
    until(url + " answers", lambda: http("GET", url, timeout=5)[0] == 200, limit, 2)


def app_objects():
    """The old app's objects in the cluster, and its pods: names, uids and generations."""
    out = {}
    for kind in ("components.openchoreo.dev", "projects.openchoreo.dev", "environments.openchoreo.dev", "releasebindings.openchoreo.dev"):
        for o in kjson("get", kind, "-n", P)["items"]:
            out["%s/%s" % (kind.split(".")[0], o["metadata"]["name"])] = [o["metadata"]["uid"], o["metadata"].get("generation")]
    for o in kjson("get", "pods", "-A", "-l", "openchoreo.dev/component")["items"]:
        out["pod/" + o["metadata"]["name"]] = [o["metadata"]["uid"], o["status"].get("startTime")]
    return out


def before():
    app()
    f = facts()
    url = url_of(f["deployment"])
    facts(old={k: f[k] for k in ("project", "dev", "prod", "application", "component", "deployment")}, old_url=url, old_objects=app_objects())
    say("the build before:", http("GET", API + "/v1/setup")[1].get("version"), "- the old app is at", url)


def after():
    f = facts()
    say("this build:", http("GET", API + "/v1/setup")[1].get("version"))
    d = f["old"]["deployment"]
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 300, 3)
    ready("deployments", d, "the app from before the upgrade is Ready", also=lambda o: o["status"].get("endpoints"))
    try:
        new = until("a new address", lambda: (lambda u: u if u != f["old_url"] else None)(url_of(d)), 180, 2)
    except TimeoutError:
        check("the app from before has a new address", False, url_of(d))
        return
    answers(new)
    say("PASS the app from before has a new address, and it answers:", new)
    check("and it still answers at the old one", http("GET", f["old_url"], timeout=5)[0] == 200, f["old_url"])
    now = app_objects()
    changed = {k: (v, now.get(k)) for k, v in f["old_objects"].items() if now.get(k) != v}
    check("none of its objects was replaced or changed, and no pod restarted", not changed, changed or "%d objects" % len(now))
    who = json.loads(run("kubectl", "--kubeconfig", "/var/lib/serendip/kubeconfig", "auth", "whoami", "-o", "json").stdout)["status"]["userInfo"]["username"]
    check("Serendip is in the cluster under its own name", who == SERENDIP, who)


def report():
    reaches("the upgraded install only warns", "report", "False ReportOnly")
    touch(True, "an administrator's change goes through, with the warning")
    api("PUT", PATH, {"mode": "enforce", "generation": protection()["generation"]})
    p = reaches("an Owner turns enforcing on", "enforce", "True Enforced")
    say("turned on by", p.get("updatedBy"))
    touch(False, "and the same change is refused")
    row = [r for r in activity() if json.loads(r[3]).get("mode")][-1]
    check("Activity says who turned it on", row[0].startswith("person:"), row[0])


def project(name):
    n = name + "-" + secrets.token_hex(2)
    p = create("projects", n)
    e = create("environments", "development", ("Project", p))
    a = create("applications", n, ("Project", p))
    facts(made=(facts().get("made") or []) + [p])
    return p, e, a


def deploy(a, e, name, spec):
    c = create("components", name, ("Application", a), spec)
    return c, create("deployments", name, ("Environment", e), {"component": c, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})


def sample():
    _, e, a = project("sample")
    t0 = time.time()
    c, d = deploy(a, e, "web", {"image": "", "source": {"repository": "https://github.com/openriti-platform/sample-workloads", "path": "webapp-react-nginx"},
                                "ports": [{"name": "http", "port": 0, "expose": True}]})
    b = until("a build ends", lambda: next((b for b in items(api("GET", "/v1/components/%s/builds" % c)) if b["status"].get("phase") in ("Succeeded", "Failed")), None), 1500, 3)
    if not check("the sample is built, its port left empty", b["status"]["phase"] == "Succeeded", cond(b["status"].get("conditions")).get("message") or "%.0f s" % (time.time() - t0)):
        return
    o = ready("deployments", d, "and it runs", also=lambda o: o["status"].get("endpoints"))
    url = url_of(d)
    answers(url)
    st, page, _ = http("GET", url)
    files = re.findall(r'(?:src|href)="(/[^"]+\.(?:js|css))"', page if isinstance(page, str) else "")
    got = {f: http("GET", urllib.parse.urljoin(url, f))[0] for f in files}
    check("its page and its files answer over HTTPS, with the certificate trusted", url.startswith("https://") and got and set(got.values()) == {200}, "%s %s" % (url, got))
    check("no warning about its port", "Nothing answers" not in json.dumps(o["status"]), o["status"].get("conditions"))
    facts(sample=d, sample_url=url)


def wrong():
    _, e, a = project("wrong")
    c, d = deploy(a, e, "web", {"image": "nginx:1.27-alpine", "ports": [{"name": "http", "port": 8080, "expose": True}]})
    said = lambda: "Nothing answers on port 8080" in json.dumps(api("GET", "/v1/deployments/" + d)["status"])
    until("the pod runs", lambda: any(p["status"]["phase"] == "Running" for p in kjson("get", "pods", "-A", "-l", "openchoreo.dev/component")["items"] if p["spec"]["containers"][0]["image"].startswith("nginx") and "wrong" in p["metadata"]["namespace"] + p["metadata"]["name"]), 180, 1)
    t0 = time.time()
    try:
        until("the warning", said, 120, 1)
        check("an app on a wrong port says so within a minute of running (the API server reaches pods here)", time.time() - t0 <= 60, "%.0f s" % (time.time() - t0))
    except TimeoutError:
        return check("an app on a wrong port says so", False, api("GET", "/v1/deployments/" + d)["status"])
    edit("components", c, lambda s: s["ports"][0].update(port=80))
    t0 = time.time()
    until("no warning, and Ready", lambda: not said() and http("GET", url_of(d), timeout=5)[0] == 200, 240, 2)
    say("PASS with the port put right it answers, and the warning is gone (%.0f s)" % (time.time() - t0))
    check("the app that works isn't flagged", "Nothing answers" not in json.dumps(api("GET", "/v1/deployments/" + facts()["old"]["deployment"])["status"]))


def twins():
    made = []
    for n in ("one", "two"):
        _, e, a = project(n)
        made.append(deploy(a, e, "web", {"image": "nginx:1.27-alpine", "ports": [{"name": "http", "port": 80, "expose": True}]})[1])
    for d in made:
        ready("deployments", d, "an app called web", also=lambda o: o["status"].get("endpoints"))
    urls = [url_of(d) for d in made]
    for u in urls:
        answers(u)
    check("two apps called web have two addresses, both HTTPS and trusted", len(set(urls)) == 2 and all(u.startswith("https://") for u in urls), urls)
    first = facts()["made"][-2]
    api("DELETE", "/v1/projects/%s?cascade=true" % first)
    gone("/v1/projects/" + first, "delete the first one's Project")
    try:
        until("its address is gone", lambda: http("GET", urls[0], timeout=5)[0] != 200, 120, 2)
        say("PASS a deleted app's address is gone")
    except TimeoutError:
        check("a deleted app's address is gone", False, urls[0])
    check("the other one still answers", http("GET", urls[1], timeout=5)[0] == 200)
    facts(made=[p for p in facts()["made"] if p != first])


def newapp():
    """T024's app, in a Project of this build: for release, terminal and what follows."""
    app()
    facts(made=(facts().get("made") or []) + [facts()["project"]])


def repackage():
    n = "secretfiles"
    i = next(i["metadata"]["id"] for i in items(api("GET", "/v1/provider-instances")) if i["spec"]["providerId"] == n)
    unpackage(n, i)
    instance(n, capability(n))


def move():
    was = setting()["spec"]
    ca = http("GET", API + "/v1/platform/https/ca")[1]
    for spec, what in (({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"}, "change the domain to " + DOMAIN), (was, "and back")):
        t0 = time.time()
        api("PUT", "/v1/platform/https", dict(spec, generation=setting()["generation"]))
        until(what, settled, 600, 2)
        say("PASS %s (%.0f s)" % (what, time.time() - t0))
        token(fresh=True)
        ready("deployments", facts()["deployment"], "the app is Ready after it", also=lambda o: o["status"].get("endpoints"))
        answers(url_of(facts()["deployment"]))
        say("PASS the app answers at", url_of(facts()["deployment"]))
    check("the authority is the same one, so devices still trust it", http("GET", API + "/v1/platform/https/ca")[1] == ca)


def terminal():
    d = setting()["spec"]["domain"]
    edit("environments", facts()["dev"], lambda s: s.update(terminals=False))
    st, b, _ = http("POST", API + terminals(), {}, token=token())
    check("refused while the Environment doesn't allow it", st == 403 and "doesn't allow terminals" in str(b), (st, b))
    edit("environments", facts()["dev"], lambda s: s.update(terminals=True))
    until("the instance", lambda: http("GET", API + terminals(), token=token())[1].get("instances"), 90, 2)
    code, said = cli_login("https://" + d, cacert=internal_ca())
    check("the CLI signs in over HTTPS", code == 0, said[-300:] if code else "")
    env = cli_env(SERENDIP_SERVER="https://" + d, SERENDIP_CLI=CLI, TERM="xterm")
    r = subprocess.run([sys.executable, os.path.join(HERE, "t032-pty.py"), facts()["deployment"]], env=env, capture_output=True, text=True, encoding="utf-8", timeout=240)
    for line in r.stdout.splitlines():
        ok, what, more = json.loads(line)
        check("over HTTPS: " + what, ok, "" if ok else more)
    check("over HTTPS: it ran to the end", r.returncode == 0 and "CLI that dies" in r.stdout, r.stderr[-400:])
    until("nothing marked left in the pod", lambda: not marked(), 60, 2)
    say("PASS nothing the terminals started is left; ends:", [e[1] for e in ends()])
    raw = b"".join(open(p, "rb").read() for p in (DB, DB + "-wal")) + subprocess.run(["journalctl", "-u", "serendipd", "-o", "cat"], capture_output=True).stdout
    for planted in ("hello from vi", "mark-42", "sleep 4321"):
        for form in (planted.encode(), base64.b64encode(planted.encode())[:-4]):
            check("%r is in no store and no log" % form, form not in raw)


def stopped():
    check("Serendip is stopped", subprocess.run(["systemctl", "is-active", "--quiet", "serendipd"]).returncode != 0)
    touch(False, "with Serendip stopped, a change is refused")
    for u in facts()["urls"]:
        check("with Serendip stopped, the app answers: " + u, http("GET", u, timeout=5)[0] == 200)


def opened():
    check("the bindings are gone", binding_actions() == {}, binding_actions())
    comp = kjson("get", "components.openchoreo.dev", "-n", P)["items"][0]["metadata"]["name"]

    def once():
        r = kube("label", "components.openchoreo.dev", comp, "-n", P, "t038=" + secrets.token_hex(2), "--overwrite", ok=False)
        return r if r.returncode == 0 and "Serendip manages" not in r.stderr else None
    until("the change goes through", once, 30, 1)
    say("PASS after break-glass (b) an administrator's change goes through, with no warning")
    facts(labelled=comp)


def back():
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 300, 3)
    reaches("Serendip started: enforcing again", "enforce", "True Enforced")
    touch(False, "and the change is refused again")
    check("Activity has the gap and its end", moves()[-2:] == [("enforce", "missing"), ("missing", "enforce")], moves()[-2:])
    ch = api("GET", PATH + "/changes")
    check("the change is in what was changed around Serendip", facts()["labelled"] in json.dumps(ch), json.dumps(ch)[:300])


def urls():
    """The addresses `stopped` and `returned` ask, noted while Serendip runs."""
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 300, 3)
    f = facts()
    facts(urls=[f["old_url"], url_of(f["old"]["deployment"]), url_of(f["deployment"])] + ([url_of(f["sample"])] if f.get("sample") else []))
    say("will ask:", facts()["urls"])


def returned():
    boot = float(open("/proc/uptime").read().split()[0])
    say("the machine started %.0f s ago" % boot)
    for u in facts()["urls"]:
        answers(u, 600)
        say("PASS answers:", u)
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 300, 3)
    until("every installed capability ready", lambda: all(c.get("ready") or c.get("reason") in ("NotInstalled", "noRunner") for c in (lambda r: r.get("capabilities", r))(http("GET", API + "/v1/readiness", token=token())[1]).values()), 600, 5)
    reaches("the protection enforces", "enforce", "True Enforced")
    touch(False, "a change is refused")
    say("PASS everything came back by itself, at most %.0f s after the start" % float(open("/proc/uptime").read().split()[0]))


def noted():
    f = facts()
    facts(was=dict(ca=http("GET", API + "/v1/platform/https/ca")[1], domain=setting()["spec"], mode=protection()["mode"], url=f["old_url"],
                   names=sorted(p["metadata"]["name"] for p in items(api("GET", "/v1/projects")))))
    say("the CA, the domain, the protection and %d Projects are noted" % len(facts()["was"]["names"]))


def restore():
    was, t0 = facts()["was"], time.time()
    check("a new install waits for setup", http("GET", API + "/v1/setup")[1].get("state") == "notSetUp", http("GET", API + "/v1/setup")[1])
    h = {"Authorization": "Setup " + open(DB + ".setup-code").read().strip()}
    st, r, _ = http("POST", API + "/v1/setup/restore", {"kit": open(os.path.join(B, "kit.txt"), encoding="utf-8").read(), "confirm": "restore"}, headers=h, timeout=120)
    if not check("the restore starts", st == 202, scrub(str(r)[:400]) if st != 202 else ""):
        return
    log = lambda: subprocess.run(["journalctl", "-u", "serendipd", "-b", "-o", "cat"], capture_output=True, text=True).stdout
    until("serendipd restarts paused", lambda: "status=75" in log() and "PAUSED" in log(), 900, 3)
    say("PASS serendipd exited with 75 and systemd started it paused (%.0f s)" % (time.time() - t0))
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 900, 5)
    check("the administrator's password is the one from before", True)

    def platform():
        c = http("GET", API + "/v1/readiness", token=token())[1]
        c = c.get("capabilities", c)
        return all((c.get(n) or {}).get("ready") for n in ("secrets", "gateway", "application-platform", "identity"))
    until("the platform is ready, paused", platform, 900, 5)
    v = api("GET", "/v1/platform/restore")
    api("POST", "/v1/platform/restore/resume", {"version": v["version"], "volumes": {}})
    say("PASS the platform is installed, and resumed (%.0f s)" % (time.time() - t0))


def restored():
    was, f = facts()["was"], facts()
    until("the domain", settled, 600, 3)
    for d, what in ((f["old"]["deployment"], "the oldest app"), (f["deployment"], "the newer app"), (f["sample"], "the app built from source")):
        ready("deployments", d, what + " is Ready", 1200, also=lambda o: o["status"].get("endpoints"))
    for u in f["urls"]:
        try:
            answers(u, 120)
            say("PASS answers at the same address:", u)
        except TimeoutError:
            check("answers at the same address: " + u, False)
    check("the same authority, so devices still trust it", http("GET", API + "/v1/platform/https/ca")[1] == was["ca"])
    check("the same domain", setting()["spec"] == was["domain"], setting()["spec"])
    reaches("the protection is as it was", was["mode"], "True Enforced")
    touch(False, "a change is refused")
    who = json.loads(run("kubectl", "--kubeconfig", "/var/lib/serendip/kubeconfig", "auth", "whoami", "-o", "json").stdout)["status"]["userInfo"]["username"]
    check("Serendip is in the cluster under its own name", who == SERENDIP, who)


def clean():
    for p in dict.fromkeys((facts().get("made") or []) + [facts()["old"]["project"]]):
        if http("GET", API + "/v1/projects/" + p, token=token())[0] == 200:
            api("DELETE", "/v1/projects/%s?cascade=true" % p)
            gone("/v1/projects/" + p, "delete a Project with all in it")
    until("their namespaces go", lambda: not [n for n in kjson("get", "ns")["items"] if n["metadata"]["name"].startswith("dp-")], 300, 3)
    left = [o["metadata"]["name"] for k in ("components.openchoreo.dev", "releasebindings.openchoreo.dev") for o in kjson("get", k, "-A")["items"]]
    check("nothing of them is left in the cluster", not left, left)


def unbackup():
    if http("GET", API + "/v1/platformbackup/policy", token=token())[0] == 200:
        say("the policy:", http("DELETE", API + "/v1/platformbackup/policy", token=token())[:2])
    for v in items(api("GET", "/v1/backupvaults")):
        if v["metadata"]["name"] == "t024":
            say("the vault:", http("DELETE", API + "/v1/backupvaults/" + v["metadata"]["id"], token=token())[:2])
    for s in items(api("GET", "/v1/secrets")):
        if s["metadata"]["name"].startswith("t024-"):
            say("a secret:", http("DELETE", API + "/v1/secrets/" + s["metadata"]["id"], token=token())[:2])


_life_build = build


def build():
    """T024's build; the builds package is installed already on this machine."""
    facts(builds=True)
    _life_build()


_src24 = open(os.path.join(HERE, "t024-life.py"), encoding="utf-8").read()
_src24 = _src24[_src24.index("def backup():"):_src24.index("def delete():")].replace('"http://192.168.56.1:3900"', 'k["endpoint"]').replace('os.path.join(B, "garage", "keys.json")', 'os.path.expanduser("~/t038/garage/keys.json")')
exec(compile(_src24, "t024-life.py", "exec"))


STAGES.update(before=before, after=after, report=report, sample=sample, wrong=wrong, twins=twins, newapp=newapp, repackage=repackage, move=move,
              terminal=terminal, stopped=stopped, opened=opened, back=back, noted=noted, restore=restore, restored=restored, urls=urls, backup=backup, unbackup=unbackup, returned=returned, clean=clean, build=build)
if __name__ == "__main__":
    for s in sys.argv[2:]:
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
