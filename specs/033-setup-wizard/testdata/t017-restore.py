"""Spec 033 T017, criteria 12 and 14: spec 038's disaster test on Google Cloud
VMs, restored through the console's wizard in place of `serendipd restore`.

    python t017-restore.py VM STAGE...

The source is VM u (set up in the console by t014-walk.mjs, then given spec
038's test data); the new machine is VM r (only install.sh run on it). Each is
reached through t017-tunnel.sh with local 18088 to serendipd, 30180 to the
gateway, 16443 to K3s's API server, and the vault (the desktop's Garage)
through a reverse forward: 192.168.56.1:3900 on the VM, as on this machine,
is a dummy interface whose port socat sends to the forward, so the kit's
endpoint is the same on both.

Stages:
  prep VM      socat and sqlite3, the vault's address, the app image, the
               kubeconfig through the tunnel
  seed, backup, before   spec 038's (t018-live.py), on u
  destroy      the source's logs, audit log and OpenBao's keys kept as
               evidence, then the VM u deleted: only the kit is left
  restore      on r: t017-restore-walk.mjs a (the wizard, to the steps); once
               step 6 runs, serendipd is stopped and started again; then
               t017-restore-walk.mjs b (the kit again, to the end, and sign-in)
  restored     what the restore left: the settings merged into the env file,
               the start paused, the platform ready
  paused, resume, after, leaks   spec 038's, on r
  delete VM    deletes the VM and checks it's gone

t018-live.py's checks and facts are used as they are, with its store reads
made on a copy of the VM's store, and its administrator the one the console
walk made (facts in WORK/walk.json).
"""
import json, os, re, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
VM = sys.argv[1]
WALK = json.load(open("D:/t033/t017/walk.json"))
sys.argv = [sys.argv[0], "D:/t033/t017"] + sys.argv[2:]
_src = open(os.path.join(REPO, "specs", "038-platform-backup", "testdata", "t018-live.py"), encoding="utf-8").read()
_src = _src[:_src.index('if __name__ == "__main__":')]
TAG = open("D:/t033/t017/tag").read().strip()
for old, new in (('HERE = os.path.dirname(os.path.abspath(__file__))', 'HERE = os.path.join(REPO, "specs", "038-platform-backup", "testdata")'),
                 ('REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))', 'REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))'),
                 ('PORT, GATEWAY = 8098, 30098', 'PORT, GATEWAY = 18088, 30180'),
                 ('STATE = os.path.join(WORK, "state")', 'STATE = os.path.join(WORK, "state-" + VM)'),
                 ('EVID = os.path.join(WORK, "evidence")', 'EVID = os.path.join(WORK, "evidence-" + VM)'),
                 ('SERENDIPD, CLI = os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(WORK, "bin", "serendip.exe")',
                  'SERENDIPD, CLI = None, os.path.join(REPO, "dist", TAG, "serendip-windows-amd64.exe")'),
                 ('LOG = os.path.join(WORK, "t018-live.log")', 'LOG = os.path.join(HERE, "t017-restore.txt")'),
                 ('people["admin"] = {"id": None, "password": admin_password(), "role": "Owner"}',
                  'people[WALK["user"]] = {"id": None, "password": WALK["password"], "role": "Owner"}'),
                 ('_t001[_t001.index("def admin_password"):_t001.index("def who(")]',
                  '_t001[_t001.index("def admin_password"):_t001.index("def who(")].replace(\'sign_in(self.base, "admin", admin_password()\', \'sign_in(self.base, WALK["user"], WALK["password"]\')')):
    if old not in _src:
        raise SystemExit("t018-live.py changed: no " + old)
    _src = _src.replace(old, new)
exec(compile(_src, "t018-live.py", "exec"))
HERE = os.path.dirname(os.path.abspath(__file__))  # t018-live.py set its own

ZONE, PROJECT = "asia-southeast1-b", "serendip-test-517008"
GCLOUD = "C:/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/bin/gcloud.cmd"
SSHCFG = "D:/t033/t017/ssh_config"
VMDB = "/var/lib/serendip/serendip.db"
os.makedirs(STATE, exist_ok=True)


def gcloud(*args, ok=True):
    env = dict(os.environ, CLOUDSDK_CORE_DISABLE_PROMPTS="1", CLOUDSDK_PYTHON_SITEPACKAGES="1", PYTHONPATH="D:/t032/ipv4",
               CLOUDSDK_PYTHON="C:/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/platform/bundledpython/python.exe")
    return run(GCLOUD, *args, "--project", PROJECT, ok=ok, env=env)


def ssh(cmd, ok=True, stdin=None):
    return run("ssh", "-F", SSHCFG, VM, cmd, ok=ok, stdin=stdin)


def scp(local, remote):
    run("scp", "-F", SSHCFG, "-q", local, "ubuntu@%s:%s" % (VM, remote))


def store_copy():
    ssh("sudo rm -f /tmp/t017.db && sudo sqlite3 %s '.backup /tmp/t017.db' && sudo chmod 644 /tmp/t017.db" % VMDB)
    run("scp", "-F", SSHCFG, "-q", "ubuntu@%s:/tmp/t017.db" % VM, DB)
    ssh("sudo rm -f /tmp/t017.db")


_q = q


def q(sql, *args):
    """t018-live.py's store reads, on a fresh copy of the VM's store."""
    store_copy()
    return _q(sql, *args)


def journal():
    text = ssh("sudo journalctl -u serendipd -o cat --no-pager").stdout
    open(os.path.join(STATE, "serendipd.log"), "w", encoding="utf-8", newline="\n").write(text)
    return text


def setup_code():
    return ssh("sudo cat /var/lib/serendip/serendip.db.setup-code").stdout.strip()


def restore_progress(code):
    r = run("curl", "-s", "-H", "Authorization: Setup " + code, API + "/v1/setup/restore", ok=False)
    try:
        return json.loads(r.stdout)
    except ValueError:
        return None


# --- stages ----------------------------------------------------------------------------
def prep():
    ssh("set -e; command -v socat >/dev/null && command -v sqlite3 >/dev/null || { sudo DEBIAN_FRONTEND=noninteractive apt-get -qq update && "
        "sudo DEBIAN_FRONTEND=noninteractive apt-get -qq install -y socat sqlite3 >/dev/null; }")
    ssh("set -e; sudo ip link show t017 >/dev/null 2>&1 || { sudo ip link add t017 type dummy; sudo ip addr add 192.168.56.1/32 dev t017; sudo ip link set t017 up; }; "
        "systemctl is-active -q t017-vault || sudo systemd-run --unit t017-vault socat TCP-LISTEN:3900,bind=192.168.56.1,fork,reuseaddr TCP:127.0.0.1:3900")
    st = ssh("curl -s -o /dev/null -w '%{http_code}' http://192.168.56.1:3900/", ok=False).stdout
    check(VM + ": the VM reaches the vault at its address", st in ("200", "403"), st)
    scp(os.path.join(WORK, "t038_writer_1.tar"), "t038-writer.tar")
    ssh("sudo k3s ctr -n k8s.io images import t038-writer.tar >/dev/null")
    pod = ssh("sudo k3s kubectl run t017-probe --rm -i --restart=Never --image=alpine:3 --quiet -- "
              "sh -c 'wget -S -O /dev/null http://192.168.56.1:3900/ 2>&1 | grep -m1 HTTP/'", ok=False).stdout
    check(VM + ": a pod reaches it too", "HTTP/" in pod, pod.strip())
    kc = ssh("sudo cat /etc/rancher/k3s/k3s.yaml").stdout.replace("https://127.0.0.1:6443", "https://127.0.0.1:16443")
    open(KC, "w", newline="\n").write(kc)
    check(VM + ": this machine's kubectl reaches K3s through the tunnel", "Ready" in kube("get", "nodes", "--no-headers"))
    if not os.path.exists(KEYFILE):
        raise SystemExit("no api-key: run t017-live.py edit first")


def destroy_src():
    f = facts()
    for k in ("backup", "install", "before", "may_before", "files"):
        if k not in f:
            raise SystemExit("no %s yet: run seed, backup and before first" % k)
    os.makedirs(os.path.join(EVID, "source"), exist_ok=True)
    open(os.path.join(EVID, "source", "serendipd.log"), "w", encoding="utf-8", newline="\n").write(journal())
    store_copy()
    import sqlite3
    c = sqlite3.connect(DB)
    with open(os.path.join(EVID, "source", "audit.jsonl"), "w", encoding="utf-8") as out:
        cols = [d[1] for d in c.execute("pragma table_info(audit_log)")]
        for row in c.execute("select * from audit_log"):
            out.write(json.dumps(dict(zip(cols, row)), default=str) + "\n")
    c.close()
    bao = json.loads(ssh("sudo cat /var/lib/serendip/secrets/openbao-init.json").stdout)
    facts(openbao={"root": bao.get("root_token"), "keys": bao.get("unseal_keys_b64") or bao.get("keys_base64") or []})
    delete()
    check("all of the source is gone: only the kit is left of it", os.path.exists(KIT))


def walk_node(part):
    r = subprocess.run(["node", os.path.join(HERE, "t017-restore-walk.mjs"), part, EVID, os.path.join(STATE, "restore-walk.json")], capture_output=True, text=True, encoding="utf-8")
    for l in r.stdout.strip().splitlines():
        say("  walk %s %s" % (part, l))
    if r.stderr.strip():
        say("  walk stderr: " + r.stderr.strip()[-1500:])
    return check("the restore walk, part %s" % part, r.returncode == 0)


def signin():
    """Part c: the restored page's sign-in, again while the identity provider starts."""
    walk_node("c")


def restore_wizard():
    code = setup_code()
    walk = dict(code=code, kit=open(KIT, encoding="utf-8").read(), backup=facts()["backup"], user=WALK["user"], password=WALK["password"])
    wf = os.path.join(STATE, "restore-walk.json")
    json.dump(walk, open(wf, "w"))
    t0 = time.time()

    def node(part):
        r = subprocess.run(["node", os.path.join(HERE, "t017-restore-walk.mjs"), part, EVID, wf], capture_output=True, text=True, encoding="utf-8")
        for l in r.stdout.strip().splitlines():
            say("  walk %s %s" % (part, l))
        if r.stderr.strip():
            say("  walk stderr: " + r.stderr.strip()[-1500:])
        check("the restore walk, part %s" % part, r.returncode == 0)
    node("a")
    # Criterion 14: stopped mid-restore, once step 6 runs.
    p = until("step 6 runs", lambda: (lambda p: p if p and any(s["name"] == "identity" and s["status"] in ("running", "done") for s in p.get("steps") or []) else None)(restore_progress(code)), 900, 1)
    say("steps when stopped:", [(s["number"], s["status"]) for s in p["steps"]])
    m = re.search(r"The backup to restore: \S+, made (\S+)", "\n".join(p.get("look") or []))
    facts(copied=m.group(1) if m else None)
    ssh("sudo systemctl stop serendipd")
    say("serendipd stopped mid-restore, %d s after the walk started" % (time.time() - t0))
    ssh("sudo systemctl start serendipd")
    until("serendipd answers again", lambda: '"state"' in ssh("curl -fsS http://127.0.0.1:8088/v1/setup", ok=False).stdout, 120, 2)
    st = json.loads(ssh("curl -fsS http://127.0.0.1:8088/v1/setup").stdout)
    check("after the restart the install is restoring", st.get("state") == "restoring", st.get("state"))
    p = restore_progress(code)
    say("GET /v1/setup/restore after the restart:", p and p.get("status"), [(s["number"], s["status"]) for s in (p or {}).get("steps") or []])
    check("the restore reads cut short", (p or {}).get("status") == "cutShort", (p or {}).get("status"))
    node("b")
    say("the restore through the wizard: %d s from the first page to the review, the restart included" % (time.time() - t0))
    j = journal()
    check("serendipd exited 75 after the restore and systemd started it again", re.search(r"status=75|exit(ed)?.{0,20}75", ssh("sudo journalctl -u serendipd --no-pager -o cat SYSLOG_IDENTIFIER=systemd", ok=False).stdout + ssh("sudo journalctl --no-pager -u serendipd", ok=False).stdout) is not None)
    check("serendipd says it started paused", "PAUSED: restored from platform backup " + facts()["backup"] in j)


def restored():
    env = ssh("sudo cat /etc/serendip/serendipd.env").stdout
    keys = [l.split("=", 1)[0] for l in env.splitlines() if l and not l.startswith("#")]
    say("the env file's settings now:", keys)
    check("the backup's API keys setting is in the env file", "SERENDIP_API_KEYS" in keys)
    check("this machine's lines are kept", all(("%s=%s" % kv) in env for kv in (("SERENDIP_ADDR", "127.0.0.1:8088"), ("SERENDIP_DB_PATH", VMDB),
                                                                              ("SERENDIP_SETTINGS_FILE", "/etc/serendip/serendipd.env"))))
    check("the old file is kept as .before-restore", ssh("sudo test -f /etc/serendip/serendipd.env.before-restore", ok=False).returncode == 0)
    t0 = time.time()
    until("the platform is ready", platform_ready, 2400, 10)
    say("the platform services are ready (%d s more), while paused" % (time.time() - t0))


def delete():
    gcloud("compute", "instances", "delete", "t033-" + VM, "--zone", ZONE, "--quiet", ok=False)
    left = [n for n in gcloud("compute", "instances", "list", "--format", "value(name)").stdout.split() if n == "t033-" + VM]
    check("the VM t033-%s is deleted" % VM, not left, left)


def r_paused():
    store_copy()
    paused()


def r_after():
    after()
    journal()


def r_leaks():
    journal()
    store_copy()
    leaks()


def leaks_all():
    """The leak search over the new machine's evidence and the source's journal and audit log too."""
    src = os.path.join(WORK, "evidence-u", "source")
    leaks(extra=[os.path.join(src, n) for n in sorted(os.listdir(src))])


STAGES = {"leaks-all": leaks_all, "signin": signin, "prep": prep, "seed": seed, "backup": backup, "before": before, "destroy": destroy_src, "restore": restore_wizard, "restored": restored,
          "paused": r_paused, "resume": resume, "after": r_after, "leaks": r_leaks, "delete": delete}

for stage in sys.argv[2:]:
    t = time.time()
    say("=== stage", stage, "on", VM)
    STAGES[stage]()
    say("=== %s took %d s" % (stage, time.time() - t))
say("failures:", failures or "none")
sys.exit(1 if failures else 0)
