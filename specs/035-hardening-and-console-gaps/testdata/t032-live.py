"""Spec 035 T032: the terminal through Serendip's API and CLI on a real cluster (criteria 14, 16, 17).

    T024_NODE_PORT=30081 T024_PREFIX=t032 python t032-live.py WORKDIR STAGE...

T027's and T024's stages work here too (start install app ...). WORKDIR/bin also holds
serendip-linux, the CLI built for Linux.

  off      refused while the Environment doesn't allow terminals, then allowed
  linux    a person at the CLI in a pseudo-terminal (t032-pty.py), and nothing left in the pod
  cut      the CLI's network goes away under an open terminal
  windows  the same CLI in a Windows console (cmd/serendip's live test)
  lost     Serendip killed under an open terminal; its next start ends what was left
  record   Activity's entries, and none of the content in the store or the log
"""
import os, sys
os.environ.setdefault("T018_CLI", os.path.join(sys.argv[1], "bin", "serendip.exe"))
_t027 = os.path.join(os.path.dirname(os.path.abspath(__file__)), "t027-live.py")
exec(compile(open(_t027, encoding="utf-8").read().split('\nif __name__ == "__main__":')[0], _t027, "exec"))
HERE = os.path.dirname(os.path.abspath(__file__))


def terminals():
    return "/v1/deployments/%s/terminals" % facts()["deployment"]


def marked():
    """What runs in the app's pod with a terminal's mark."""
    pod = next(p for p in kjson("get", "pods", "-A", "-l", "openchoreo.dev/component")["items"] if p["status"]["phase"] == "Running")
    r = kube("exec", "-n", pod["metadata"]["namespace"], pod["metadata"]["name"], "-c", "main", "--", "sh", "-c",
             "for p in $(grep -ls SERENDIP_TERMINAL= /proc/[0-9]*/environ); do tr '\\0' ' ' < ${p%environ}cmdline; echo; done", ok=False)
    return [l.strip() for l in (r if isinstance(r, str) else r.stdout).splitlines() if l.strip()]


def off():
    edit("environments", facts()["dev"], lambda s: s.update(terminals=False))
    st, b, _ = http("POST", API + terminals(), {}, token=token())
    check("refused while the Environment doesn't allow it", st == 403 and "doesn't allow terminals" in str(b), (st, b))
    edit("environments", facts()["dev"], lambda s: s.update(terminals=True))
    b = until("the platform after a start", lambda: (lambda a: a[1] if a[0] == 200 else None)(http("GET", API + terminals(), token=token())), 90, 2)
    check("allowed, and it lists the instance", len(b["instances"]) == 1 and b["instances"][0]["containers"][0] == "main", b)


def screen(name, *mode):
    """The command that runs t032-pty.py in a container."""
    return (["docker", "run", "--rm", "--name", name, "-e", "SERENDIP_TOKEN", "-e", "SERENDIP_SERVER=http://host.docker.internal:8098", "-e", "TERM=xterm",
                        "-v", os.path.join(B, "bin").replace("\\", "/") + ":/bed:ro", "-v", HERE.replace("\\", "/") + ":/td:ro",
                        "python:3.13-alpine", "python", "/td/t032-pty.py", facts()["deployment"], *mode])


def linux():
    r = subprocess.run(screen("t032-linux"), env=dict(os.environ, SERENDIP_TOKEN=token(fresh=True)), capture_output=True, text=True, encoding="utf-8", timeout=240)
    for line in r.stdout.splitlines():
        ok, what, more = json.loads(line)
        check("linux: " + what, ok, "" if ok else more)
    check("linux: it ran to the end", r.returncode == 0 and "CLI that dies" in r.stdout, r.stderr[-400:])
    until("nothing marked left in the pod", lambda: not marked(), 45, 2)
    say("PASS nothing the terminals started is left")


def cut():
    """The person's network goes away without a word."""
    p = subprocess.Popen(screen("t032-cut", "cut"), env=dict(os.environ, SERENDIP_TOKEN=token(fresh=True)), stdout=subprocess.PIPE, text=True, encoding="utf-8")
    line = json.loads(p.stdout.readline())
    check("cut: the terminal is open", line[0], line[2])
    before = {e[0] for e in ends()}
    t = time.time()
    subprocess.run(["docker", "network", "disconnect", "bridge", "t032-cut"], check=True)
    code, took, said = json.loads(p.stdout.readline())[2]
    check("cut: the CLI says so and stops", code == 1 and took < 90, (code, took, said))
    until("the server to end it too", lambda: any(e[0] not in before and e[1] == "idle" for e in ends()) and not marked(), 660, 3)
    say("PASS cut: ended on the server as idle, %d s after the cut" % (time.time() - t))


def windows():
    env = dict(os.environ, SERENDIP_TERMINAL_LIVE=facts()["deployment"], SERENDIP_SERVER=API, SERENDIP_TOKEN=token(fresh=True))
    r = subprocess.run(["go", "test", "./cmd/serendip", "-run", "TestScreen", "-count=1", "-v"], cwd=os.path.join(HERE, "..", "..", ".."),
                       env=env, capture_output=True, text=True, encoding="utf-8", timeout=300)
    check("windows: the CLI in a console", r.returncode == 0 and "--- PASS: TestScreen_Live" in r.stdout, r.stdout[-900:] + r.stderr[-300:])


def lost():
    b = api("POST", terminals(), {})
    path = API + terminals() + "/" + b["id"]
    q = urllib.request.Request(path + "/output", headers={"Authorization": "Bearer " + token()})
    out = urllib.request.urlopen(q, timeout=30)
    http("POST", path + "/input", {"seq": 1, "data": base64.b64encode(b"sleep 9876 & echo planted-$((50+5))\n").decode()}, token=token())
    seen = b""
    while b"planted-55" not in seen:
        l = json.loads(out.readline())
        seen += base64.b64decode(l.get("output", ""))
    n = marked()
    p = subprocess.Popen(screen("t032-lost", "cut"), env=dict(os.environ, SERENDIP_TOKEN=token()), stdout=subprocess.PIPE, text=True, encoding="utf-8")
    line = json.loads(p.stdout.readline())
    check("lost: a CLI has one open too", line[0], line[2])
    stop()
    code, took, said = json.loads(p.stdout.readline())[2]
    check("lost: the CLI says the connection is gone", code == 1 and took < 90, (code, took, said))
    left = marked()
    check("lost: a killed Serendip leaves what the shell started", "sleep 9876" in left, "before %s, after %s" % (n, left))
    start()
    until("the next start ended it", lambda: not marked(), 90, 2)
    say("PASS the next start ended what was left")
    end = until("its entry", lambda: next((a for a in ends() if a[0] == b["id"]), None), 30, 2)
    check("the entry says Serendip stopped", end[1] == "serverStopped" and not end[2], end)


def ends():
    db = sqlite3.connect("file:%s?mode=ro" % DB.replace("\\", "/"), uri=True)
    rows = db.execute("SELECT after FROM audit_log WHERE kind='Deployment' AND after LIKE '%endedBecause%' ORDER BY at").fetchall()
    out = []
    for (a,) in rows:
        t = next(iter(json.loads(a).values()))
        out.append((t["session"], t["endedBecause"], t.get("processesMayRemain")))
    return out


def record():
    say("ends:", [e[1:] for e in ends()])
    raw = b"".join(open(p, "rb").read() for p in (DB, DB + "-wal", SERVERLOG))
    for planted in ("hello from vi", "mark-42", "planted-55", "sleep 9876", "back-2"):
        for form in (planted.encode(), base64.b64encode(planted.encode())[:-4]):
            check("%r is in no store and no log" % form, form not in raw)
    c, o = cli("activity", "list", "--limit", "12", env=loopback_env())
    say("activity list:", c, o[:900])


STAGES.update(off=off, linux=linux, cut=cut, windows=windows, lost=lost, record=record)
if __name__ == "__main__":
    for s in sys.argv[2:]:
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
