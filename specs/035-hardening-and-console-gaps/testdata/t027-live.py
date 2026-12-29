"""Spec 035 T027: the protection setting on a real cluster (criteria 7 to 10).

    T024_NODE_PORT=30081 T024_PREFIX=t027 python t027-live.py WORKDIR STAGE...

T024's life of the platform (t024-life.py, whose stages all work here), with
Serendip itself putting the policies in the cluster, and these stages:

  shown     a new install enforces, and says so
  gap       a binding deleted while Serendip runs is put back, and in Activity
  stopped   Serendip stopped: a change is still refused, the app still answers
  foreign   Serendip under the administrator's name applies nothing
  upgrade   an install by the build before the setting starts by warning; then enforce
"""
import os, sys
_life = os.path.join(os.path.dirname(os.path.abspath(__file__)), "t024-life.py")
exec(compile(open(_life, encoding="utf-8").read().split('\nif __name__ == "__main__":')[0], _life, "exec"))
import shutil, sqlite3
PATH = "/v1/platform/protection"
BINDINGS = ["serendip-platform-objects", "serendip-platform-containers"]


_start = start


def start():
    """Started, and once it was ever set up, signed in to."""
    _start()
    if facts().get("deployment"):
        until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 300, 3)


def protection():
    return api("GET", PATH)


def conds(p):
    return {c["type"]: "%s %s" % (c["status"], c["reason"]) for c in p["status"].get("conditions", [])}


def reaches(what, in_cluster, protected, identity="True OwnName", limit=90):
    t0 = time.time()
    want = {"Protected": protected, "Identity": identity}

    def look():
        p = protection()
        return p if p["status"].get("inCluster") == in_cluster and want.items() <= conds(p).items() and p["status"].get("observedGeneration") == p["generation"] else None
    try:
        p = until(what, look, limit, 1)
    except TimeoutError:
        p = protection()
        check(what, False, p)
        return p
    say("PASS %s (%.0f s): %s, %s" % (what, time.time() - t0, p["mode"], p["status"]))
    return p


def binding_actions():
    return {b["metadata"]["name"]: b["spec"]["validationActions"] for b in kjson("get", "validatingadmissionpolicybinding")["items"] if b["metadata"]["name"] in BINDINGS}


def touch(ok, what):
    """An administrator labels a Component: refused, or let through with a warning."""
    P = "openchoreo-control-plane"
    comp = kjson("get", "components.openchoreo.dev", "-n", P)["items"][0]["metadata"]["name"]

    def once():
        r = kube("label", "components.openchoreo.dev", comp, "-n", P, "t027=" + secrets.token_hex(2), "--overwrite", ok=False)
        said = "Serendip manages this object" in r.stderr
        return r if said and (r.returncode == 0) == ok else None
    try:  # the API server takes a moment to see a new policy
        r = until(what, once, 30, 1)
        say("PASS %s: %s" % (what, r.stderr.strip()[:230]))
    except TimeoutError:
        check(what, False)


def activity():
    db = sqlite3.connect("file:%s?mode=ro" % DB.replace("\\", "/"), uri=True)
    return db.execute("SELECT actor, status_only, before, after FROM audit_log WHERE kind = 'PlatformProtection' ORDER BY at, rowid").fetchall()


def moves():
    out = []
    for _, _, b, a in activity():
        b, a = json.loads(b), json.loads(a)
        if b.get("inCluster") != a.get("inCluster"):
            out.append((b.get("inCluster", ""), a.get("inCluster", "")))
    return out


def shown():
    p = reaches("a new install enforces", "enforce", "True Enforced")
    check("generation 1, changed by nobody", p["generation"] == 1 and not p.get("updatedBy"))
    check("both bindings refuse", binding_actions() == {b: ["Deny", "Audit"] for b in BINDINGS}, binding_actions())
    warnings = [w for x in kjson("get", "validatingadmissionpolicy")["items"] if x["metadata"]["name"] in BINDINGS for w in x["status"].get("typeChecking", {}).get("expressionWarnings", [])]
    say("the API server's type check:", warnings or "no warnings")
    versions = lambda: [x["metadata"]["resourceVersion"] for k in ("validatingadmissionpolicy", "validatingadmissionpolicybinding") for x in kjson("get", k)["items"]]
    before, rows = versions(), len(activity())
    time.sleep(65)  # two of the engine's passes
    check("a pass with nothing to do writes nothing", versions() == before and len(activity()) == rows)


def gap():
    n = len(moves())
    kube("delete", "validatingadmissionpolicybinding", BINDINGS[0])
    t0 = time.time()
    until("put back", lambda: binding_actions().get(BINDINGS[0]), 90, 1)
    say("PASS a deleted binding is put back (%.0f s)" % (time.time() - t0))
    until("Activity", lambda: len(moves()) >= n + 2, 20, 1)
    check("Activity has the gap and its end", moves()[n:] == [("enforce", "missing"), ("missing", "enforce")], moves()[n:])
    # A selector that would let most objects through.
    kube("patch", "validatingadmissionpolicy", BINDINGS[0], "--type", "merge", "-p", '{"spec":{"matchConstraints":{"objectSelector":{"matchLabels":{"t027":"only"}}}}}')
    until("corrected", lambda: kjson("get", "validatingadmissionpolicy", BINDINGS[0])["spec"]["matchConstraints"]["objectSelector"] == {}, 90, 1)
    say("PASS a loosened policy is corrected")
    reaches("and it enforces", "enforce", "True Enforced")
    touch(False, "an administrator's change is refused again")


def stopped():
    url = next(e["url"] for e in api("GET", "/v1/deployments/" + facts()["deployment"])["status"]["endpoints"] if e.get("url"))
    stop()
    touch(False, "with Serendip stopped, a change is refused")
    check("with Serendip stopped, the app answers", http("GET", url, timeout=5)[0] == 200)
    start()


def foreign():
    own, kept = os.path.join(B, "serendip.kubeconfig"), os.path.join(B, "own.kubeconfig")

    def restart(kubeconfig):
        shutil.copy(kubeconfig, own)
        start()
    stop()
    shutil.copy(own, kept)
    try:
        for b in BINDINGS:
            kube("delete", "validatingadmissionpolicybinding", b)
        restart(KC)
        reaches("under the administrator's name it isn't applied", "missing", "False Missing", "False NotItsOwn")
        time.sleep(35)
        check("nor at the next pass", binding_actions() == {}, binding_actions())
        stop()
        restart(kept)
        reaches("under its own name again it is", "enforce", "True Enforced")
        stop()
        restart(KC)
        reaches("refused by its own rules under the administrator's", "enforce", "True Enforced", "False NotItsOwn")
        api("PUT", PATH, {"mode": "report"})
        reaches("an Owner's change to report still lifts them", "report", "False ReportOnly", "False NotItsOwn")
        api("PUT", PATH, {"mode": "enforce"})
        stop()
    finally:
        shutil.copy(kept, own)
    restart(kept)
    os.remove(kept)
    reaches("and under its own name it enforces", "enforce", "True Enforced")


def upgrade():
    """On a cluster of its own, installed by the build before the setting; bin/new.exe is this one."""
    check("before the upgrade the cluster has no protection", binding_actions() == {}, binding_actions())
    stop()

    def swapped():  # Windows lets go of a killed program's file a moment later
        try:
            return shutil.copy(os.path.join(B, "bin", "new.exe"), os.path.join(B, "bin", "serendipd-t035.exe"))
        except PermissionError:
            return None
    until("the old program's file is free", swapped, 30, 1)
    start()
    reaches("an install from before the setting only warns", "report", "False ReportOnly")
    touch(True, "an administrator's change goes through, with the warning")
    st, r, _ = http("PUT", API + PATH, {"mode": "enforce", "generation": 99}, token=token())
    check("a stale change is refused", st == 409, st)
    t0 = time.time()
    api("PUT", PATH, {"mode": "enforce", "generation": 1})
    p = reaches("an Owner turns enforcing on", "enforce", "True Enforced")
    say("in force %.0f s after the request, by %s" % (time.time() - t0, p["updatedBy"]))
    touch(False, "and the same change is refused")
    row = [r for r in activity() if json.loads(r[3]).get("mode")][-1]
    check("Activity says who turned it on", row[0].startswith("person:") and json.loads(row[2]) == {"mode": "report"} and json.loads(row[3]) == {"mode": "enforce"}, row)


STAGES.update(start=start, shown=shown, gap=gap, stopped=stopped, foreign=foreign, upgrade=upgrade)
if __name__ == "__main__":
    for s in sys.argv[2:]:
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
