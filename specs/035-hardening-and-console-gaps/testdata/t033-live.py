"""Spec 035 T033: the terminal's page on a real cluster (criterion 14, the console's half).

    T024_NODE_PORT=30081 T024_PREFIX=t033 python t033-live.py WORKDIR STAGE...

T032's stages work here too (start install app off ...). serendipd must embed the console.

  hint     with terminals off, the page says why
  browser  two instances; t033-browser.mjs in Chrome; nothing left in the pods, nothing kept
  noshell  an image without a shell says so
  https    the same page through the gateway, over HTTPS and HTTP/2, then localhost again
"""
import os, sys
_t032 = os.path.join(os.path.dirname(os.path.abspath(__file__)), "t032-live.py")
exec(compile(open(_t032, encoding="utf-8").read().split('\nif __name__ == "__main__":')[0], _t032, "exec"))
CONSOLE = "http://localhost:8098"


def page(component=None):
    f = facts()
    return "/projects/%s/applications/%s/components/%s/terminal?env=%s" % (f["project"], f["application"], component or f["component"], f["dev"])


def browser_run(stage, base=CONSOLE, where=None, *more):
    shots = os.path.join(B, "shots", stage + ("-https" if base != CONSOLE else ""))
    os.makedirs(shots, exist_ok=True)
    r = subprocess.run(["node", os.path.join(HERE, "t033-browser.mjs"), base, where or page(), PASSWORD_FILE, stage, "--shots=" + shots, *more], capture_output=True, text=True, encoding="utf-8", timeout=280)
    for line in r.stdout.splitlines():
        ok, what, extra = json.loads(line)
        check("%s: %s" % (stage, what), ok, extra)
    say(r.stderr.strip()[:400])
    check(stage + ": the browser ran", r.stdout.strip() != "", r.stderr[-600:])


def all_marked():
    """What carries a terminal's mark in any of the app's pods."""
    out = []
    for p in kjson("get", "pods", "-A", "-l", "openchoreo.dev/component")["items"]:
        if p["status"]["phase"] == "Running" and p["spec"]["containers"][0]["image"].startswith("nginx"):
            r = kube("exec", "-n", p["metadata"]["namespace"], p["metadata"]["name"], "-c", "main", "--", "sh", "-c", "grep -ls SERENDIP_TERMINAL= /proc/[0-9]*/environ; true", ok=False)
            out += (r if isinstance(r, str) else r.stdout).split()
    return out


def allow(yes):
    edit("environments", facts()["dev"], lambda s: s.update(terminals=yes))


def hint():
    allow(False)
    browser_run("off")
    allow(True)


def two():
    d = facts()["deployment"]
    until("the platform after a start", lambda: http("GET", API + terminals(), token=token())[0] == 200, 90, 2)
    if len(api("GET", terminals())["instances"]) != 2:
        edit("deployments", d, lambda s: s["overrides"].setdefault("config", {}).update(replicas=2))
        until("two instances", lambda: len(api("GET", terminals())["instances"]) == 2, 180, 2)


def nothing_left():
    until("nothing marked left in the pods", lambda: not all_marked(), 45, 2)
    say("PASS nothing the terminals started is left")


def browser():
    two()
    before = len(ends())
    browser_run("all")
    nothing_left()
    got = until("three ends", lambda: (lambda e: e if len(e) >= 3 else None)([x[1] for x in ends()[before:] if x[1] != "noShell"]), 30, 1)
    check("the ends are recorded", got == ["exited", "closed", "disconnected"], got)
    raw = b"".join(open(p, "rb").read() for p in (DB, DB + "-wal", SERVERLOG))
    for planted in ("hello from vi", "copy-42", "pasted-55", "sleep 8765"):
        for form in (planted.encode(), base64.b64encode(planted.encode())[:-4]):
            check("%r is in no store and no log" % form, form not in raw)


def noshell():
    f = facts()
    if not f.get("noshell_port"):
        c = create("components", "noshell-" + secrets.token_hex(2), ("Application", f["application"]), {"image": "registry.k8s.io/pause:3.10", "ports": [{"name": "http", "port": 8080}]})
        d = create("deployments", "noshell", ("Environment", f["dev"]), {"component": c, "overrides": {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}})
        facts(noshell=c, noshell_deployment=d, noshell_port=8080)
    until("it runs", lambda: http("GET", API + "/v1/deployments/%s/terminals" % facts()["noshell_deployment"], token=token())[1].get("instances"), 180, 2)
    browser_run("noshell", CONSOLE, page(facts()["noshell"]))


def https():
    def to(spec):
        api("PUT", "/v1/platform/https", dict(spec, generation=setting()["generation"]))
        until("the domain", settled, 600, 2)
    two()
    to({"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"})
    gw = next(s for s in kjson("get", "svc", "-A")["items"] if any(p["port"] == 443 for p in s["spec"]["ports"]) and s["metadata"]["name"] == "serendip-external")
    fwd = subprocess.Popen(["kubectl", "--kubeconfig", KC, "-n", gw["metadata"]["namespace"], "port-forward", "svc/" + gw["metadata"]["name"], "18443:443"], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        time.sleep(3)
        browser_run("all", "https://" + DOMAIN, None, "--host=%s=18443" % DOMAIN)
        nothing_left()
    finally:
        fwd.kill()
        to({"domainSource": "localhost"})


STAGES.update(hint=hint, browser=browser, noshell=noshell, https=https)
if __name__ == "__main__":
    for s in sys.argv[2:]:
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
