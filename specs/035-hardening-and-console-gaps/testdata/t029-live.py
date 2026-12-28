"""Spec 035 T029: break-glass followed word for word, and the way back (criterion 11).

    T024_NODE_PORT=30081 T024_PREFIX=t029 python t029-live.py WORKDIR one open

The commands are read from docs/architecture/operations.md, "Break-glass", and run
as they stand there: kubectl with an administrator's kubeconfig, NAME filled in, and
an editor that makes one change. On kind there's no systemd, so `systemctl stop|start
serendipd` is this script's stop and start. T027's and T028's stages work here too.

  one    (a) one fix in Serendip's name, with the protection left on
  open   (b) Serendip stopped, the bindings deleted, and the way back
"""
import os, re, shlex, sys
_t028 = os.path.join(os.path.dirname(os.path.abspath(__file__)), "t028-live.py")
exec(compile(open(_t028, encoding="utf-8").read().split('\nif __name__ == "__main__":')[0], _t028, "exec"))
DOC = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "..", "docs", "architecture", "operations.md")
RB = "releasebindings.openchoreo.dev"


def documented():
    text = open(DOC, encoding="utf-8").read().split("\n### Break-glass\n")[1].split("\n### ")[0]
    blocks = [b.strip().split("\n") for b in re.findall(r"```sh\n(.*?)```", text, re.S)]
    if [len(b) for b in blocks] != [1, 1, 2, 2]:
        raise SystemExit("the documented steps changed: %s" % blocks)
    return blocks


def follow(line, name="", ok=True):
    """One documented line."""
    words = [name if w == "NAME" else w for w in shlex.split(line)]
    if words[:2] == ["sudo", "systemctl"] and words[3] == "serendipd":
        say("$", line)
        return {"stop": stop, "start": start}[words[2]]()
    if words[0] != "kubectl":
        raise SystemExit("not a step this script knows: " + line)
    ed = os.path.join(B, "editor.py")
    open(ed, "w").write("import re, sys\np = sys.argv[-1]\ns = open(p).read()\nt = re.sub(r'(?m)^    t029: .*\\n', '', s)\n"
                        "if t == s:\n    t = re.sub(r'(?m)^  labels:\\n', '  labels:\\n    t029: fixed\\n', s, count=1)\nopen(p, 'w').write(t)\n")
    env = dict(os.environ, KUBECONFIG=KC, KUBE_EDITOR='"%s" -I "%s"' % (sys.executable.replace("\\", "/"), ed.replace("\\", "/")))
    r = run(*words, ok=False, env=env, timeout=60)
    say("$", " ".join(words), "->", r.returncode, (r.stdout + r.stderr).strip()[:330])
    if ok and r.returncode != 0:
        check("the step works: " + line, False)
    return r


def binding():
    return next(o["metadata"]["name"] for o in kjson("get", RB, "-n", P)["items"] if (o["metadata"].get("labels") or {}).get("serendip.dev/id") == facts()["deployment"])


def labelled(name):
    return (kjson("get", RB, name, "-n", P)["metadata"].get("labels") or {}).get("t029")


def app_answers(what):
    url = next(e["url"] for e in api("GET", "/v1/deployments/" + facts()["deployment"])["status"]["endpoints"] if e.get("url")) if facts().get("pid") else facts()["url"]
    facts(url=url)
    check(what, http("GET", url, timeout=5)[0] == 200)


def one():
    (can,), (edit,), _, _ = documented()
    name = binding()
    reaches("enforcing", "enforce", "True Enforced")
    app_answers("the app answers")
    r = follow(edit.replace("--as serendip:control-plane ", ""), name, ok=False)
    check("an administrator's own edit is refused, and says where to look", r.returncode != 0 and "Break-glass" in r.stdout + r.stderr and labelled(name) is None)
    check("the check says yes", follow(can).stdout.strip() == "yes")
    follow(edit, name)
    check("in Serendip's name the same edit is made", labelled(name) == "fixed")
    check("the protection stayed on", binding_actions() == {b: ["Deny", "Audit"] for b in BINDINGS}, binding_actions())
    touch(False, "others are still refused")
    c = next((c for c in changes() if c["object"]["name"] == name), {})
    check("the change is reported", c.get("tool") == "kubectl-edit", c)
    if labelled(name):
        follow(edit, name)
    check("undone the same way", labelled(name) is None)


def open_():
    (can,), _, away, back = documented()
    name, n = binding(), len(moves())
    app_answers("the app answers")
    # What the documented check says once Serendip's rights are gone.
    follow(away[0])
    crb = kjson("get", "clusterrolebinding", "serendip-control-plane")
    kube("delete", "clusterrolebinding", "serendip-control-plane")
    try:
        said = until("no", lambda: follow(can, ok=False).stdout.strip() == "no", 20, 2)
        check("without Serendip's rights the check says no", said)
    finally:
        crb["metadata"] = {"name": crb["metadata"]["name"], "labels": crb["metadata"].get("labels") or {}}
        kube("create", "-f", "-", stdin=json.dumps(crb))
    touch(False, "with Serendip stopped, a change is refused")
    follow(away[1])
    check("no binding is left", binding_actions() == {}, binding_actions())

    def through():
        r = kube("label", RB, name, "-n", P, "t029=open", "--overwrite", ok=False)
        return r if r.returncode == 0 and "Serendip manages" not in r.stderr else None
    t0 = time.time()
    until("a change goes through", through, 30, 1)
    say("PASS an administrator's change goes through, without a warning (%.0f s)" % (time.time() - t0))
    app_answers("the app goes on answering")
    t0 = time.time()
    follow(back[0])
    seen = []

    def listed():
        s = protection()["status"].get("inCluster")
        if s not in seen:
            seen.append(s)
        return len(binding_actions()) == 2
    until("both listed again", listed, 90, 0.5)
    follow(back[1])
    reaches("and it enforces", "enforce", "True Enforced")
    say("in force again %.0f s after the start; the status said: %s" % (time.time() - t0, seen))
    check("Activity has the gap and its end", moves()[n:] == [("enforce", "missing"), ("missing", "enforce")], moves()[n:])
    touch(False, "a change is refused again")
    c = next((c for c in changes() if c["object"]["name"] == name), {})
    check("what was changed meanwhile is reported", c.get("tool") == "kubectl-label" and "metadata.labels.t029" in c["fields"], c)
    e = dict(os.environ, SERENDIP_TOKEN=token())
    for args, want in ((("protection", "show"), '"inCluster": "enforce"'), (("protection", "changes"), "kubectl-label")):
        r = run(os.path.join(B, "bin", "serendip.exe"), "--server", API, *args, env=e, ok=False)
        check("serendip " + " ".join(args), r.returncode == 0 and want in r.stdout, scrub((r.stdout + r.stderr)[:300]))
    kube("--as", "serendip:control-plane", "label", RB, name, "-n", P, "t029-")
    check("undone", labelled(name) is None)


STAGES.update(one=one, open=open_)
if __name__ == "__main__":
    for s in sys.argv[2:]:
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
