"""Spec 038 T018 live, criterion 16: a backup made on kind restored onto K3s on a throwaway cloud VM.

    python t018-k3s.py WORKDIR STAGE...

Stages, in order:
  vm       makes the VM t018-k3s in the Google Cloud trial project (Ubuntu 24.04, e2-standard-4)
  prep     serendipd, the CLI and the agent (built for Linux) and helm on it; K3s by
           `serendip-agent bootstrap`; the app image t038-writer:1; the vault's address
  restore  `serendipd restore` on the VM with kit2.txt, as operations.md says, answering "restore"
  start    the restored settings with this machine's own, in a systemd unit, then the start
  paused   sign-in while paused, and the review (t018-live.py's)
  resume   the resume, by the CLI
  after    criterion 4's checks again, on K3s (t018-live.py's)
  leaks    criterion 13 on the VM: its journal, the restore's output, the API's answers, the CLI's output
  delete   deletes the VM, and checks it's gone

The backup is the one t018-live.py's newkit stage made of the install it
restored on kind, with its new kit (WORKDIR/kit2.txt): a backup made on kind.
t018-live.py's checks and facts are used as they are, with the API, the
issuer and the cluster reached through an SSH connection over IAP
(D:/t018/tunnel.sh must be running): local 18088 to serendipd, 30099 to the
gateway, 16443 to K3s's API server. The VM reaches the vault through the same
connection: 192.168.56.1:3900 on the VM, as on this machine, is a dummy
interface whose port 3900 socat sends to the SSH connection's reverse
forward, so the kit's endpoint is unchanged. Pods reach it the same way.

The gateway's port on the VM is 30099, not the backup's 30098, so the
issuer's address differs from the one the people's sign-in was made with.
"""
import json, os, re, shutil, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
_src = open(os.path.join(HERE, "t018-live.py"), encoding="utf-8").read()
_src = _src[:_src.index('if __name__ == "__main__":')]
for old, new in (('PORT, GATEWAY = 8098, 30098', 'PORT, GATEWAY = 18088, 30099'),
                 ('STATE = os.path.join(WORK, "state")', 'STATE = os.path.join(WORK, "k3s-state")'),
                 ('os.path.join(WORK, "facts.json"), os.path.join(WORK, "kit.txt")', 'os.path.join(WORK, "facts-k3s.json"), os.path.join(WORK, "kit2.txt")'),
                 ('EVID = os.path.join(WORK, "evidence")', 'EVID = os.path.join(WORK, "evidence-k3s")'),
                 ('LOG = os.path.join(WORK, "t018-live.log")', 'LOG = os.path.join(WORK, "t018-k3s.log")')):
    if old not in _src:
        raise SystemExit("t018-live.py changed: no " + old)
    _src = _src.replace(old, new)
exec(compile(_src, "t018-live.py", "exec"))

VM, ZONE, PROJECT = "t018-k3s", "asia-southeast1-b", "serendip-test-517008"
GCLOUD = "C:/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/bin/gcloud.cmd"
SSHCFG = os.path.join(WORK, "ssh_config")
VMDIR = "/var/lib/serendipd"


def gcloud(*args, ok=True):
    env = dict(os.environ, CLOUDSDK_CORE_DISABLE_PROMPTS="1", CLOUDSDK_PYTHON_SITEPACKAGES="1", PYTHONPATH="D:/t032/ipv4",
               CLOUDSDK_PYTHON="C:/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/platform/bundledpython/python.exe")
    return run(GCLOUD, *args, "--project", PROJECT, ok=ok, env=env)


def ssh(cmd, ok=True, stdin=None):
    return run("ssh", "-F", SSHCFG, "k3s", cmd, ok=ok, stdin=stdin)


def scp(local, remote):
    run("scp", "-F", SSHCFG, "-q", local, "k3s:" + remote)


def vm():
    pub = open(os.path.expanduser("~/.ssh/id_ed25519.pub")).read().split()
    keyfile = os.path.join(WORK, "vm-ssh-keys")
    open(keyfile, "w", newline="\n").write("ubuntu:%s %s ubuntu\n" % (pub[0], pub[1]))
    gcloud("compute", "instances", "create", VM, "--zone", ZONE, "--machine-type", "e2-standard-4", "--image-family", "ubuntu-2404-lts-amd64",
           "--image-project", "ubuntu-os-cloud", "--boot-disk-size", "50GB", "--boot-disk-type", "pd-balanced", "--labels", "purpose=serendip-t018,spec=038",
           "--metadata", "block-project-ssh-keys=true", "--metadata-from-file", "ssh-keys=" + keyfile.replace("\\", "/"))
    with open(SSHCFG, "w", newline="\n") as f:
        f.write("Host k3s\n  User ubuntu\n  HostName localhost\n  Port 2231\n  HostKeyAlias %s\n  UserKnownHostsFile D:/t018/known_hosts\n"
                "  StrictHostKeyChecking accept-new\n  ServerAliveInterval 30\n  ConnectTimeout 20\n" % VM)
    say("VM", VM, "made in", ZONE, "(e2-standard-4, Ubuntu 24.04); start D:/t018/tunnel.sh now")


def prep():
    until("the VM answers over SSH", lambda: ssh("true", ok=False).returncode == 0, 300, 5)
    bins = os.path.join(WORK, "linux")
    os.makedirs(bins, exist_ok=True)
    for name in ("serendipd", "serendip", "serendip-agent"):
        run("go", "build", "-C", REPO, "-o", os.path.join(bins, name), "./cmd/" + name, env=dict(os.environ, GOOS="linux", GOARCH="amd64", CGO_ENABLED="0"))
        scp(os.path.join(bins, name), name)
    scp(os.path.join(WORK, "t038_writer_1.tar"), "t038-writer.tar")
    ssh("set -e; sudo install -d /opt/serendip/bin " + VMDIR + "; sudo install -m 0755 serendipd serendip /opt/serendip/bin/; sudo install -m 0755 serendip-agent /usr/local/bin/")
    ssh("set -e; sudo DEBIAN_FRONTEND=noninteractive apt-get -qq update && sudo DEBIAN_FRONTEND=noninteractive apt-get -qq install -y socat sqlite3 >/dev/null; "
        "cd /tmp; v=helm-v3.16.4-linux-amd64.tar.gz; curl -fsSLO https://get.helm.sh/$v; curl -fsSLO https://get.helm.sh/$v.sha256sum; sha256sum -c $v.sha256sum; "
        "tar xzf $v; sudo install -m 0755 linux-amd64/helm /usr/local/bin/helm")
    t0 = time.time()
    r = ssh("command -v k3s >/dev/null && echo K3s is installed already || sudo serendip-agent bootstrap --confirm 2>&1 | tail -5", ok=False)
    say("K3s by serendip-agent bootstrap: exit %d, %d s;" % (r.returncode, time.time() - t0), r.stdout.strip().replace("\n", " | ")[-400:])
    check("K3s is installed and the node is Ready", "Ready" in ssh("sudo k3s kubectl get nodes --no-headers").stdout)
    ssh("sudo k3s ctr -n k8s.io images import t038-writer.tar >/dev/null")
    # The vault's address, as on the machine the backup was made on.
    ssh("set -e; sudo ip link show t018 >/dev/null 2>&1 || { sudo ip link add t018 type dummy; sudo ip addr add 192.168.56.1/32 dev t018; sudo ip link set t018 up; }; "
        "systemctl is-active -q t018-vault || sudo systemd-run --unit t018-vault socat TCP-LISTEN:3900,bind=192.168.56.1,fork,reuseaddr TCP:127.0.0.1:3900")
    st = ssh("curl -s -o /dev/null -w '%{http_code}' http://192.168.56.1:3900/", ok=False).stdout
    check("the VM reaches the vault at its address", st in ("200", "403"), st)
    pod = ssh("sudo k3s kubectl run t018-probe --rm -i --restart=Never --image=alpine:3 --quiet -- "
              "sh -c 'wget -S -O /dev/null http://192.168.56.1:3900/ 2>&1 | grep -m1 HTTP/'", ok=False).stdout
    check("a pod reaches it too", "HTTP/" in pod, pod.strip())
    # The kubeconfig for this machine's kubectl, through the tunnel.
    os.makedirs(STATE, exist_ok=True)
    kc = ssh("sudo cat /etc/rancher/k3s/k3s.yaml").stdout.replace("https://127.0.0.1:6443", "https://127.0.0.1:16443")
    open(KC, "w", newline="\n").write(kc)
    check("this machine's kubectl reaches K3s", "Ready" in kube("get", "nodes", "--no-headers"))


def restore():
    scp(KIT, "kit.txt")
    ssh("chmod 600 kit.txt")
    t0 = time.time()
    r = ssh("cd %s && sudo env PATH=$PATH:/usr/local/bin /opt/serendip/bin/serendipd restore --kit $HOME/kit.txt --kubeconfig /etc/rancher/k3s/k3s.yaml "
            "--db %s/serendipd.db --credentials %s/openbao-init.json" % (VMDIR, VMDIR, VMDIR), ok=False, stdin=b"restore\n")
    record("restore.txt", r.stdout + r.stderr)
    for line in (r.stdout + r.stderr).splitlines():
        say("   | " + line)
    check("the restore finished", r.returncode == 0, "%d s, exit %d" % (time.time() - t0, r.returncode))
    check("it restored the kind backup", facts()["backup"] in r.stdout + r.stderr)
    check("it wrote the backup's settings", ssh("sudo test -f %s/restored-settings.env" % VMDIR, ok=False).returncode == 0)


def start():
    lines = ssh("sudo cat %s/restored-settings.env" % VMDIR).stdout.splitlines()
    kept = [l for l in lines if l and not l.startswith("#")]
    mine = [m.group(1) for l in lines for m in [re.match(r"#\s*(SERENDIP_[A-Z0-9_]+)=", l)] if m]
    say("restored settings kept:", [l.split("=", 1)[0] for l in kept], "; this machine's, commented out:", mine)
    check("the API keys' setting came back with the backup", any(l.startswith("SERENDIP_API_KEYS=") for l in kept))
    here = ["SERENDIP_KUBECONFIG=/etc/rancher/k3s/k3s.yaml", "SERENDIP_DB_PATH=%s/serendipd.db" % VMDIR,
            "SERENDIP_OPENBAO_CREDENTIALS_PATH=%s/openbao-init.json" % VMDIR, "SERENDIP_ADDR=127.0.0.1:8088", "SERENDIP_GATEWAY_NODE_PORT=%d" % GATEWAY]
    unit = ("[Unit]\nDescription=serendipd (spec 038 T018)\nAfter=k3s.service\n[Service]\nEnvironmentFile=%s/env\nEnvironment=PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin\n"
            "WorkingDirectory=%s\nExecStart=/opt/serendip/bin/serendipd\nRestart=on-failure\n[Install]\nWantedBy=multi-user.target\n" % (VMDIR, VMDIR))
    ssh("set -e; umask 077; sudo tee %s/env >/dev/null; sudo chmod 600 %s/env" % (VMDIR, VMDIR), stdin=("\n".join(kept + here) + "\n").encode())
    ssh("sudo tee /etc/systemd/system/serendipd.service >/dev/null && sudo systemctl daemon-reload && sudo systemctl enable --now serendipd", stdin=unit.encode())
    t0 = time.time()
    until("the API answers", lambda: http("GET", API + "/v1/platform/restore", token=key())[0] == 200, 180, 2)
    check("serendipd says it started paused", "PAUSED: restored from platform backup " + facts()["backup"] in journal())
    until("the platform is ready", platform_ready, 2400, 10)
    say("the platform services are ready %d s after the start, while paused" % (time.time() - t0))


def journal():
    text = ssh("sudo journalctl -u serendipd -o cat --no-pager").stdout
    os.makedirs(STATE, exist_ok=True)
    open(os.path.join(STATE, "serendipd.log"), "w", encoding="utf-8", newline="\n").write(text)
    return text


def store_copy():
    ssh("sudo rm -f /tmp/t018.db && sudo sqlite3 %s/serendipd.db '.backup /tmp/t018.db' && sudo chmod 644 /tmp/t018.db" % VMDIR)
    run("scp", "-F", SSHCFG, "-q", "k3s:/tmp/t018.db", DB)
    ssh("sudo rm -f /tmp/t018.db")


def k3s_paused():
    store_copy()
    paused()


def k3s_resume():
    resume()
    store_copy()


def k3s_after():
    after()
    store_copy()
    journal()


def k3s_leaks():
    journal()
    store_copy()
    leaks()


def delete():
    gcloud("compute", "instances", "delete", VM, "--zone", ZONE, "--quiet", ok=False)
    left = gcloud("compute", "instances", "list", "--format", "value(name)").stdout.split()
    check("the VM is deleted, and no VM is left in the project", not left, left)


def prepare_facts():
    """Part A's facts, with the kind backup's ID and install for this restore."""
    if os.path.exists(FACTS):
        return
    a = json.load(open(os.path.join(WORK, "facts.json")))
    if "backup2" not in a:
        raise SystemExit("run t018-live.py's newkit first")
    a.update(backup=a["backup2"], install=a["install2"])
    for k in ("review_version", "resumed_at"):
        a.pop(k, None)
    json.dump(a, open(FACTS, "w"), indent=1)


STAGES = {"vm": vm, "prep": prep, "restore": restore, "start": start, "paused": k3s_paused, "resume": k3s_resume, "after": k3s_after, "leaks": k3s_leaks, "delete": delete}

os.makedirs(WORK, exist_ok=True)
prepare_facts()
for stage in sys.argv[2:]:
    t = time.time()
    say("=== stage", stage)
    STAGES[stage]()
    say("=== %s took %d s" % (stage, time.time() - t))
say("failures:", failures or "none")
sys.exit(1 if failures else 0)
