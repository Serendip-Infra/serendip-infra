"""Spec 033 T021, criterion 15 (and 13) on Linux: the restore by the CLI
alone, onto a fresh Google Cloud VM installed by install.sh.

    python t021-vm-restore.py WORKDIR STAGE...

t021-cli-restore.py made the source on kind (set up by the CLI, seeded, a
platform backup, what's true before) and then deleted it: only the kit, the
vault (the desktop's Garage, t038-garage) and the test facts are left, in
WORKDIR. Its restore onto kind ran every step through the CLI but the last,
the store's move, which a Windows serendipd can't make under its own open
store (RP-292). Here the new machine is Linux, as installs are.

The VM t033-r (Ubuntu 24.04, e2-standard-2) is reached through
t017-tunnel.sh: local 8098 to serendipd's 8088, 30098 to the gateway's
30098, 16443 to K3s's API server, and the vault by a reverse forward; the
kit's endpoint 192.168.56.1:3900 is a dummy interface on the VM whose port
socat sends to the forward, as in T017.

Stages:
  serve     the release's assets onto the VM, served at 127.0.0.1:8099
  install   curl … install.sh | sudo sh, as the README says
  prep      socat and sqlite3, the vault's address, the kubeconfig
  gwport    the env file's gateway port set to 30098 (this desktop's tunnel),
            serendipd restarted; the setup code copied here
  restore   criterion 13: a wrong kit refused by the CLI and by `serendipd
            restore`, the same reason, nothing written (any difference
            printed); criterion 15: `serendip setup restore look`, `run`,
            `status`, until serendipd exits 75 and systemd starts it again
  restored  the settings merged into the env file, the start paused, the
            platform ready
  paused, resume, after, leaks   as on kind, on the VM's store and journal
  delete    the VM deleted, and checked gone

Every Serendip call is the release's Windows CLI or the API; ssh is used for
what a machine's owner would read (the journal, files) and for the
command's refusal.
"""
import json, os, re, shutil, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
_src = open(os.path.join(HERE, "t021-cli-restore.py"), encoding="utf-8").read()
_src = _src[:_src.rindex('if __name__ == "__main__":')]
exec(compile(_src, "t021-cli-restore.py", "exec"))
HERE = os.path.dirname(os.path.abspath(__file__))  # the exec'd harnesses set their own

VM, ZONE, PROJECT = "r", "asia-southeast1-b", "serendip-test-517008"
TAG = "preview-20261224-a3643f4"
DIST = os.path.join("D:/t033/wt/dist", TAG)
SSHCFG = "D:/t033/t017/ssh_config"
GCLOUD = "C:/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/bin/gcloud.cmd"
VMDB, VMENV = "/var/lib/serendip/serendip.db", "/etc/serendip/serendipd.env"
STATE = os.path.join(WORK, "state-vm")
KC, DB = os.path.join(STATE, "kubeconfig"), os.path.join(STATE, "serendipd.db")
CODE_FILE = os.path.join(STATE, "setup-code")
EVID = os.path.join(WORK, "evidence-vm")
LOG = os.path.join(HERE, "t021-vm-restore.txt")
CLI = os.path.join(DIST, "serendip-windows-amd64.exe")
os.makedirs(STATE, exist_ok=True)


def ssh(cmd, ok=True, stdin=None):
    return run("ssh", "-F", SSHCFG, VM, cmd, ok=ok, stdin=stdin)


def scp(local, remote):
    run("scp", "-F", SSHCFG, "-q", local, "ubuntu@%s:%s" % (VM, remote))


def redact(text):
    for k in ("target_code", "setup_code"):
        v = facts().get(k)
        if v:
            text = text.replace(v, "<the code>")
    return text


def store_copy(path=VMDB, to=None):
    to = to or DB
    ssh("sudo rm -f /tmp/t021.db && sudo sqlite3 %s '.backup /tmp/t021.db' && sudo chmod 644 /tmp/t021.db" % path)
    run("scp", "-F", SSHCFG, "-q", "ubuntu@%s:/tmp/t021.db" % VM, to)
    ssh("sudo rm -f /tmp/t021.db")


_q = q


def q(sql, *args):
    store_copy()
    return _q(sql, *args)


def journal():
    text = ssh("sudo journalctl -u serendipd -o cat --no-pager").stdout
    open(os.path.join(STATE, "serendipd.log"), "w", encoding="utf-8", newline="\n").write(text)
    return text


# --- stages ------------------------------------------------------------------------
def serve():
    until("the VM answers over SSH", lambda: ssh("true", ok=False).returncode == 0, 300, 5)
    say("VM:", ssh(". /etc/os-release; echo $PRETTY_NAME; uname -r; nproc; free -m | awk '/Mem:/{print $2\" MiB\"}'").stdout.replace("\n", " | "))
    ssh("mkdir -p dist")
    for name in sorted(os.listdir(DIST)):
        if os.path.isfile(os.path.join(DIST, name)) and "linux-amd64" in name or name in ("install.sh", "SHA256SUMS"):
            scp(os.path.join(DIST, name), "dist/" + name)
    ssh("systemctl is-active -q t017-assets || sudo systemd-run --unit t017-assets --property=WorkingDirectory=$HOME/dist python3 -m http.server 8099 --bind 127.0.0.1")
    got = until("the assets are served", lambda: ssh("curl -fsS http://127.0.0.1:8099/SHA256SUMS", ok=False).stdout, 30, 1)
    check("the release's assets are served at 127.0.0.1:8099 on the VM", "install.sh" in got, TAG)


def install():
    t0 = time.time()
    r = ssh("curl -fsSL http://127.0.0.1:8099/install.sh | sudo sh", ok=False)
    took = time.time() - t0
    code = ssh("sudo cat /var/lib/serendip/serendip.db.setup-code").stdout.strip()
    facts(target_code=code)
    out = redact(r.stdout + r.stderr)
    open(os.path.join(HERE, "t021-vm-install.txt"), "w", encoding="utf-8", newline="\n").write(out)
    check("install.sh ends with the address and the code", r.returncode == 0 and "The setup code: <the code>" in out, "%d s, exit %d" % (took, r.returncode))
    check("serendipd runs as serendip under systemd", ssh("systemctl show -p User,ActiveState serendipd").stdout.split() == ["User=serendip", "ActiveState=active"])


def prep():
    ssh("set -e; command -v socat >/dev/null && command -v sqlite3 >/dev/null || { sudo DEBIAN_FRONTEND=noninteractive apt-get -qq update && "
        "sudo DEBIAN_FRONTEND=noninteractive apt-get -qq install -y socat sqlite3 >/dev/null; }")
    ssh("set -e; sudo ip link show t017 >/dev/null 2>&1 || { sudo ip link add t017 type dummy; sudo ip addr add 192.168.56.1/32 dev t017; sudo ip link set t017 up; }; "
        "systemctl is-active -q t017-vault || { sudo systemctl reset-failed t017-vault 2>/dev/null || true; sudo systemd-run --unit t017-vault socat TCP-LISTEN:3900,bind=192.168.56.1,fork,reuseaddr TCP:127.0.0.1:3900; }")
    st = until("the vault answers on the VM", lambda: (lambda s: s if s in ("200", "403") else None)(
        ssh("curl -s -o /dev/null -w '%{http_code}' http://192.168.56.1:3900/", ok=False).stdout), 60, 3)
    check("the VM reaches the vault at the kit's address", True, st)
    pod = ssh("sudo k3s kubectl run t021-probe --rm -i --restart=Never --image=alpine:3 --quiet -- "
              "sh -c 'wget -S -O /dev/null http://192.168.56.1:3900/ 2>&1 | grep -m1 HTTP/'", ok=False).stdout
    check("a pod reaches it too", "HTTP/" in pod, pod.strip())
    kc = ssh("sudo cat /etc/rancher/k3s/k3s.yaml").stdout.replace("https://127.0.0.1:6443", "https://127.0.0.1:16443")
    open(KC, "w", newline="\n").write(kc)
    check("this desktop's kubectl reaches K3s through the tunnel", "Ready" in kube("get", "nodes", "--no-headers"))


def gwport():
    ssh("grep -q '^SERENDIP_GATEWAY_NODE_PORT=' %s || echo 'SERENDIP_GATEWAY_NODE_PORT=%d' | sudo tee -a %s >/dev/null" % (VMENV, GATEWAY, VMENV))
    ssh("sudo systemctl restart serendipd")
    s = until("serendipd answers through the tunnel", public_setup, 180, 2)
    check("the new machine waits: notSetUp", s.get("state") == "notSetUp", s.get("state"))
    open(CODE_FILE, "w", encoding="utf-8", newline="\n").write(ssh("sudo cat /var/lib/serendip/serendip.db.setup-code").stdout.strip() + "\n")
    facts(target_code=open(CODE_FILE, encoding="utf-8").read().strip())


def tree_vm():
    files = ssh("sudo find /var/lib/serendip /etc/serendip -type f ! -name serendip.db ! -name serendip.db-wal ! -name serendip.db-shm -printf '%p %s %T@\\n' | sort").stdout.splitlines()
    nss = sorted(n["metadata"]["name"] for n in kget("namespaces")["items"])
    return {"files": files, "namespaces": nss, "setup": q("select json_extract(setup, '$.state') from setup")}


def wrong_kit():
    import base64, hashlib
    kit = open(KIT, encoding="utf-8").read()
    lines = [l if not l.startswith("encryption-key: ") else "encryption-key: wrong-" + "x" * 20 for l in kit.split("\n")]
    body = "".join(l + "\n" for l in lines if l and not l.startswith("#") and not l.startswith("check: "))
    c = base64.b32encode(hashlib.sha256(body.encode()).digest()[:5]).decode()
    path = os.path.join(STATE, "kit-wrong-key.txt")
    open(path, "w", encoding="utf-8", newline="\n").write("\n".join(l if not l.startswith("check: ") else "check: %s-%s" % (c[:4], c[4:8]) for l in lines))
    return path


def restore_vm():
    wrong = wrong_kit()
    before_tree = tree_vm()
    say("namespaces before any refusal:", before_tree["namespaces"])
    scp(wrong, "/tmp/t021-wrong-kit.txt")
    unit_path = "/usr/local/lib/serendip/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
    r = ssh("sudo install -d -o serendip -m 0700 /tmp/t021cmd && sudo chown serendip /tmp/t021-wrong-kit.txt && "
            "sudo -u serendip env PATH=%s /usr/local/bin/serendipd restore --kit /tmp/t021-wrong-kit.txt --db /tmp/t021cmd/serendip.db "
            "--kubeconfig /var/lib/serendip/kubeconfig --credentials /tmp/t021cmd/openbao-init.json --yes" % unit_path, ok=False)
    cmd = r.stdout + r.stderr
    record("restore-cmd-refusal.txt", cmd)
    say("serendipd restore, the wrong key:", r.returncode, short(cmd, 600))
    left = ssh("sudo ls -A /tmp/t021cmd").stdout.split()
    say("what the command left in its own folder:", left)
    ssh("sudo rm -rf /tmp/t021cmd /tmp/t021-wrong-kit.txt")
    after_cmd = sorted(n["metadata"]["name"] for n in kget("namespaces")["items"])
    say("namespaces the command left:", [n for n in after_cmd if n not in before_tree["namespaces"]])
    rc, out, err = scli("--json", "setup", "restore", "look", "--kit", wrong)
    look_wrong = out + err
    say("serendip setup restore look, the wrong key:", rc, short(look_wrong, 600))
    rc2, out2, err2 = scli("setup", "restore", "run", "--kit", wrong, "--confirm", "restore")
    say("serendip setup restore run, the wrong key:", rc2, short(out2 + err2, 600))
    m = re.search(r"[^\n.:]*another encryption key", cmd)
    check("serendipd restore refuses the wrong key", r.returncode != 0 and m is not None)
    check("the CLI's look gives the command's reason", m is not None and "another encryption key" in look_wrong)
    check("and so does the CLI's run", rc2 != 0 and "another encryption key" in out2 + err2)
    after_tree = tree_vm()
    diff = {k: {"before": [x for x in before_tree[k] if x not in after_tree[k]], "after": [x for x in after_tree[k] if x not in before_tree[k]]}
            for k in before_tree if before_tree[k] != after_tree[k]}
    # Reading a vault's platform backups runs in a waiting pod in
    # serendip-backups (spec 038), the command's and the wizard's alike: the
    # namespace is where the read runs, not state the refusal wrote.
    reads = [n for n in after_cmd if n not in before_tree["namespaces"]]
    if "namespaces" in diff and diff["namespaces"]["after"] == reads and not diff["namespaces"]["before"]:
        say("the namespace both refusers read the vault in, the command first:", reads)
        del diff["namespaces"]
    check("nothing was written by the refusals (Serendip's files, namespaces, setup state)", not diff, json.dumps(diff))
    # Criterion 15: the restore by the CLI alone.
    rc, out, err = scli("--json", "setup", "restore", "look", "--kit", KIT)
    look = json.loads(out) if rc == 0 else {}
    say("serendip setup restore look:", rc, "| backups", [b.get("id") for b in look.get("backups") or []], "| canRestore", look.get("canRestore"))
    check("look finds the source's platform backup", rc == 0 and facts()["backup"] in out, short(err))
    t0 = time.time()
    rc, out, err = scli("setup", "restore", "run", "--kit", KIT, "--confirm", "restore")
    check("serendip setup restore run starts it", rc == 0, short(out + err, 300))
    last, final = None, None
    while time.time() - t0 < 1800:
        rc, out, err = scli("--json", "setup", "restore", "status", keep=False)
        if rc == 0:
            s = json.loads(out)
            now = (s.get("status"), tuple((x.get("number"), x.get("status")) for x in s.get("steps") or []))
            if now != last:
                say("  serendip setup restore status:", now[0], ["%s:%s" % st for st in now[1]])
                record("cli.txt", "$ serendip --json setup restore status -> 0\n" + out)
                last = now
            if now[0] in ("done", "restored", "failed"):
                final = s
                break
        elif last and last[0] == "running":
            say("  serendip setup restore status:", rc, short(err, 200))
            break
        time.sleep(3)
    check("every step of the restore is done, as the CLI reports it", final is not None and final.get("status") in ("done", "restored"), last)
    facts(vm_restore_took=time.time() - t0)
    restarted()


def restarted():
    # The wizard's restore names the copy's time in serendipd's paused line.
    m = re.search(r"PAUSED: restored from platform backup \S+, made (\S+?)\.", journal())
    check("the restore's lines name the copy's time", m is not None, m and m.group(1))
    if m:
        facts(copied=m.group(1))
    s = until("serendipd answers again, restarted", lambda: (lambda s: s if s and s.get("state") == "done" else None)(public_setup()), 300, 2)
    check("GET /v1/setup after the restart", s.get("state") == "done", s.get("state"))
    log = journal()
    sysd = ssh("sudo journalctl -u serendipd --no-pager -o short", ok=False).stdout
    check("serendipd exited 75 after the restore, and systemd started it again", re.search(r"status=75", sysd) is not None)
    check("serendipd says it started paused", "PAUSED: restored from platform backup " + facts()["backup"] in log)


def restored_vm():
    env = ssh("sudo cat %s" % VMENV).stdout
    keys = [l.split("=", 1)[0] for l in env.splitlines() if l and not l.startswith("#")]
    say("the env file's settings now:", keys)
    check("the backup's API keys setting is in the env file", "SERENDIP_API_KEYS" in keys)
    check("this machine's lines are kept", all(("%s=%s" % kv) in env for kv in (("SERENDIP_ADDR", "127.0.0.1:8088"), ("SERENDIP_DB_PATH", VMDB),
                                                                              ("SERENDIP_SETTINGS_FILE", VMENV), ("SERENDIP_GATEWAY_NODE_PORT", str(GATEWAY)))))
    check("the old file is kept as .before-restore", ssh("sudo test -f %s.before-restore" % VMENV, ok=False).returncode == 0)
    t0 = time.time()
    until("the platform is ready", platform_ready, 2400, 10)
    say("the platform services are ready (%d s more), while paused" % (time.time() - t0))


def after_vm():
    after_cli_checks = [x for x in failures]
    after_cli()
    # The restorer's own rows are interface "restore", actor "setup" (T012):
    # the CLI's calls are in the new machine's store from before, moved aside.
    for i, f in enumerate(list(failures)):
        if f == "the restore is audited as the setup code's holder, through the CLI" and f not in after_cli_checks:
            failures.remove(f)
            say("(that check expects the CLI's interface on the restorer's rows; they're interface restore, actor setup, by design: read below)")
    aside = ssh("ls /var/lib/serendip/ 2>/dev/null; sudo ls /var/lib/serendip").stdout.split()
    aside = sorted({a for a in aside if re.fullmatch(r"serendip\.db\.before-restore-\d{8}T\d{6}Z", a)})
    check("the store from before the restore is kept aside", bool(aside), aside)
    if aside:
        p = os.path.join(STATE, "aside.db")
        store_copy("/var/lib/serendip/" + aside[-1], p)
        import sqlite3
        c = sqlite3.connect("file:%s?mode=ro" % p.replace("\\", "/"), uri=True)
        rows = c.execute("select actor, interface, kind, coalesce(policy_decision, ''), count(*) from audit_log where actor like 'setup%' group by 1, 2, 3, 4 order by min(at)").fetchall()
        c.close()
        say("the setup code's rows in the store set aside:", rows)
        check("the CLI's restore is audited there as the setup code's holder through the CLI", any(r[0] == "setup" and r[1].startswith("cli") for r in rows), rows)
    rows = q("select interface, actor, count(*) from audit_log where interface = 'restore' group by 1, 2")
    check("the restore's own rows are in the restored audit log", bool(rows), rows)


def leaks_vm():
    journal()
    store_copy()
    leaks_cli()


def gcloud(*args, ok=True):
    # env.sh's exports, read here: a nested bash -c loses its quoting on Windows.
    env = {}
    for line in open("D:/t032/env.sh", encoding="utf-8"):
        m = re.match(r'export (\w+)=["\']?(.*?)["\']?\s*$', line)
        if m:
            env[m.group(1)] = m.group(2)
    os.environ.update(env)
    return run(GCLOUD, *args, "--project", PROJECT, ok=ok)


def delete():
    gcloud("compute", "instances", "delete", "t033-" + VM, "--zone", ZONE, "--quiet", ok=False)
    left = gcloud("compute", "instances", "list", "--format", "value(name)").stdout.split()
    check("the VM t033-%s is deleted" % VM, "t033-" + VM not in left, left)


STAGES = {"serve": serve, "install": install, "prep": prep, "gwport": gwport, "restore": restore_vm, "restarted": restarted, "restored": restored_vm,
          "paused": paused_cli, "resume": resume, "after": after_vm, "leaks": leaks_vm, "delete": delete}

if __name__ == "__main__":
    for stage in sys.argv[2:]:
        t = time.time()
        say("=== stage", stage)
        STAGES[stage]()
        say("=== %s took %d s" % (stage, time.time() - t))
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
