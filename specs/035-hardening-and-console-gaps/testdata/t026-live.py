"""Spec 035 T026, inside a throwaway machine of t026-bed.sh: criterion 13's
part for the installs. Each ends with Serendip under its own name.

    python3 /td/t026-live.py MACHINE STAGE...

  install new|old   install.sh of this branch, or of main, as it's published
  waiting           the kubeconfig of an install that still waits for setup
  setup app backup  through the API (t024-life.py's), and a platform backup
  own admin         whose name serendipd has: Serendip's, or an administrator's
  restart           a restart keeps the certificate
  move TAGDIR [STORE]  operations.md, "Moving an install to another release",
                    word for word; STORE is the copy put back when going back
  still             the app from before still answers, and a new version deploys
  wizard FROM       restore MACHINE FROM's backup through the setup API
  command FROM      the same with `serendipd restore`, as operations.md says
"""
import os, pwd, re, sys, tempfile
NAME, ARGS = sys.argv[1], sys.argv[2:]
WORKDIR = "/bed/work/" + NAME
os.makedirs(WORKDIR, exist_ok=True)
os.environ.update(T018_STATE=WORKDIR, T018_PREFIX="t026")
sys.argv = [sys.argv[0], WORKDIR]
src = open("/t034/t018-live.py", encoding="utf-8").read().split("\nSTAGES = ")[0]
life = open("/td/t024-life.py", encoding="utf-8").read()
life = life[life.index("def install():"):life.index("def package():")]
for old, new in (('TSIG = open(r"D:\\t034\\t003\\tsig.secret").read().strip()', 'TSIG = ""'), ('subprocess.run(["ipconfig"], capture_output=True, text=True, errors="replace").stdout', '""')):
    assert old in src, old
    src = src.replace(old, new)
exec(compile(src, "t018-live.py", "exec"))
B = WORKDIR
exec(compile(life, "t024-life.py", "exec"))
back = open("/td/t024-life.py", encoding="utf-8").read()
back = back[back.index("def backup():"):back.index("def delete():")].replace('os.path.join(B, "garage", "keys.json")', '"/bed/keys.json"').replace('"http://192.168.56.1:3900"', 'k["endpoint"]').replace('"region": "garage"', '"region": "garage"')
exec(compile(back, "t024-life.py", "exec"))
ADMIN = "/etc/rancher/k3s/k3s.yaml"
OWN, DB, API = "/var/lib/serendip/kubeconfig", "/var/lib/serendip/serendip.db", "http://localhost:8088"
KC, LOG = ADMIN, os.path.join(WORKDIR, "log.txt")
USER = "serendip:control-plane"


def sh(cmd, ok=True, timeout=1200):
    return run("sh", "-c", cmd, ok=ok, timeout=timeout)


def installer(rel):
    r = sh("curl -fsSL http://t026-files:8000/%s/install.sh | sh -s -- --cni default" % rel, ok=False)
    open(os.path.join(WORKDIR, "install-%s.txt" % rel), "w").write(re.sub(r"(setup code: ).*", r"\1<code>", r.stdout + r.stderr))
    if not check("install.sh (%s, %s)" % (rel, open("/bed/%s/tag" % rel).read().strip()), r.returncode == 0):
        raise SystemExit(scrub((r.stdout + r.stderr)[-1500:]))


def fingerprint():
    data = re.search(r"client-certificate-data: (\S+)", open(OWN).read())[1]
    return der_sha256(base64.b64decode(data))


def who():
    return json.loads(run("k3s", "kubectl", "--kubeconfig", OWN, "auth", "whoami", "-o", "json").stdout)["status"]["userInfo"]["username"]


def journal():
    inv = run("systemctl", "show", "-p", "InvocationID", "--value", "serendipd").stdout.strip()
    return run("journalctl", "-o", "cat", "_SYSTEMD_INVOCATION_ID=" + inv, "+", "INVOCATION_ID=" + inv).stdout


def own():
    st = os.stat(OWN)
    admin = re.findall(r"client-\S+-data: (\S+)", open(ADMIN).read())
    check("the cluster knows serendipd's kubeconfig as " + USER, who() == USER, who())
    check("it is 0600 and the user serendip's", oct(st.st_mode & 0o777) == "0o600" and pwd.getpwuid(st.st_uid).pw_name == "serendip")
    check("it holds nothing of the administrator's", len(admin) == 2 and not any(a in open(OWN).read() for a in admin))
    line = until("serendipd's log says who it is", lambda: re.search(r"in the cluster as (\S+),", journal()), 60, 2)
    check("serendipd runs as " + USER, line[1] == USER)


def recorded():
    fp = fingerprint()
    until("Activity has the certificate", lambda: [r for r in sqlite3.connect("file:%s?mode=ro" % DB, uri=True).execute("SELECT after FROM audit_log WHERE kind = 'ClusterCredential'") if fp in str(r[0])], 120, 3)
    say("PASS Activity has an entry for this certificate")
    seen = {m["manager"] for k in ("deployments", "services", "namespaces") for o in json.loads(kube("get", k, "-A", "-o", "json", "--show-managed-fields").stdout)["items"] for m in o["metadata"].get("managedFields", [])}
    check("the cluster's objects name serendip as field manager", "serendip" in seen, sorted(seen))


def admin():
    check("serendipd's kubeconfig is an administrator's", who() == "system:admin", who())


def restart():
    before = fingerprint()
    sh("systemctl restart serendipd")
    until("healthz", lambda: http("GET", API + "/healthz")[0] == 200, 120, 1)
    check("a restart keeps the certificate", fingerprint() == before)
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 300, 3)


def move(rel, store=None):
    tag = open("/bed/%s/tag" % rel).read().strip()
    doc = """cd /tmp && curl -fsSLO http://t026-files:8000/%s/install.sh
systemctl stop serendipd
cp -a /var/lib/serendip /var/lib/serendip.before-$TAG
mkdir -p /usr/local/lib/serendip.before-$TAG
mv /usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent \\
  /usr/local/lib/serendip/bin/helm /usr/local/lib/serendip.before-$TAG/
%s
sed -i "s/^tag=.*/tag=$TAG/" /var/lib/serendip/.install
sh install.sh""" % (rel, "rm -rf /var/lib/serendip && cp -a %s /var/lib/serendip" % store if store else "")
    r = sh("set -e; TAG=%s\n%s" % (tag, doc), ok=False)
    open(os.path.join(WORKDIR, "move-%s.txt" % rel), "w").write(r.stdout + r.stderr)
    if not check("moved to %s (%s)" % (rel, tag), r.returncode == 0):
        raise SystemExit(scrub((r.stdout + r.stderr)[-1500:]))
    check("GET /v1/setup gives that release", http("GET", API + "/v1/setup")[1].get("version") == tag, http("GET", API + "/v1/setup")[1])


def still():
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 600, 3)
    d = facts()["deployment"]
    o = ready("deployments", d, "the app from before is Ready", 600, also=lambda o: o["status"].get("endpoints"))
    url = next(e["url"] for e in o["status"]["endpoints"] if e.get("url"))
    until("it answers", lambda: http("GET", url, timeout=5)[0] == 200, 180, 2)
    first = o["status"]["release"]
    edit("components", facts()["component"], lambda s: s.update(env={"T026": secrets.token_hex(2)}))
    ready("deployments", d, "and a new version of it is deployed", 600, also=lambda o: o["status"].get("release") not in (None, first))


def take(frm):
    for f in ("facts.json", "admin-password.txt", "kit.txt"):
        open(os.path.join(WORKDIR, f), "w").write(open("/bed/work/%s/%s" % (frm, f)).read())
    secret(open(PASSWORD_FILE).read().strip())


def restored():
    until("signing in", lambda: http("GET", API + "/v1/platform/https", token=token(fresh=True))[0] == 200, 900, 5)

    def platform():
        c = http("GET", API + "/v1/readiness", token=token())[1]
        c = c.get("capabilities", c)
        return all((c.get(n) or {}).get("ready") for n in ("secrets", "gateway", "application-platform", "identity"))
    until("the platform is ready, paused", platform, 900, 5)
    v = api("GET", "/v1/platform/restore")
    api("POST", "/v1/platform/restore/resume", {"version": v["version"], "volumes": {}})
    say("PASS restored, and resumed")


def wizard(frm):
    take(frm)
    h = {"Authorization": "Setup " + open(DB + ".setup-code").read().strip()}
    st, r, _ = http("POST", API + "/v1/setup/restore", {"kit": open(os.path.join(WORKDIR, "kit.txt")).read(), "confirm": "restore"}, headers=h, timeout=120)
    check("the restore starts", st == 202, scrub(str(r)[:300]) if st != 202 else "")
    until("serendipd exits with 75 and systemd starts it again", lambda: "status=75" in run("journalctl", "-u", "serendipd", "-o", "cat").stdout and "PAUSED" in journal(), 900, 3)
    say("PASS serendipd exited with 75, and systemd started it paused")
    restored()


def command(frm):
    take(frm)
    sh("systemctl stop serendipd; install -m 0600 -o serendip -g serendip %s/kit.txt /var/lib/serendip/kit.txt" % WORKDIR)
    r = sh("cd /var/lib/serendip && sudo -u serendip env HOME=/var/lib/serendip PATH=/usr/local/lib/serendip/bin:$PATH SERENDIP_SETTINGS_FILE=/etc/serendip/serendipd.env SERENDIP_ADDR=127.0.0.1:8088 "
           "serendipd restore --yes --kit kit.txt --kubeconfig %s --db %s --credentials /var/lib/serendip/secrets/openbao-init.json" % (OWN, DB), ok=False)
    open(os.path.join(WORKDIR, "restore.txt"), "w").write(scrub(r.stdout + r.stderr))
    if not check("serendipd restore", r.returncode == 0):
        raise SystemExit(scrub((r.stdout + r.stderr)[-1500:]))
    check("it has nothing to say about its kubeconfig", "isn't Serendip's own" not in r.stderr)
    sh("rm /var/lib/serendip/kit.txt; systemctl start serendipd")
    restored()


stages = dict(waiting=own, own=lambda: (own(), recorded()), setup=install, app=app, backup=backup, admin=admin, restart=restart, still=still)
i = 0
while i < len(ARGS):
    a = ARGS[i]
    i += 1
    if a in ("install", "wizard", "command"):
        dict(install=installer, wizard=wizard, command=command)[a](ARGS[i])
        i += 1
    elif a == "move":
        rel, store = ARGS[i], ARGS[i + 1] if i + 1 < len(ARGS) and ARGS[i + 1].startswith("/") else None
        i += 2 if store else 1
        move(rel, store)
    else:
        stages[a]()
say("failures:", failures or "none")
sys.exit(bool(failures))
