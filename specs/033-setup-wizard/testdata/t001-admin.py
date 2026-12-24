"""Spec 033 T001: does ThunderID take a chosen administrator, set before its first install?

    python -I t001-admin.py WORKDIR STAGE...

Stages, in order: install check restart check destroy
WORKDIR/bin holds serendipd.exe built with thunderid.AdminUsername = "owner1"
(a temporary change, reverted after the build) and serendip.exe. The cluster
serendip-t033 is made and deleted; no other cluster is touched. The chosen
password is random and stays in WORKDIR.
"""
import base64, json, os, secrets, sys, time
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "038-platform-backup", "testdata"))
import importlib.util
spec = importlib.util.spec_from_file_location("c038", os.path.join(sys.path[0], "t001-1-comeback.py"))
ARGS = sys.argv[:]
sys.argv = ARGS[:2]  # its own stages run from argv[2:]: none while it loads
c = importlib.util.module_from_spec(spec)
spec.loader.exec_module(c)
sys.argv = ARGS

# Point spec 038's helpers at this check's cluster and folder.
c.CLUSTER, c.PORT, c.GATEWAY = "serendip-t033", 8097, 30097
c.NODE, c.API = c.CLUSTER + "-control-plane", "http://localhost:8097"
c.STATE = os.path.join(c.WORK, "state"); c.KC = os.path.join(c.STATE, "kubeconfig")
c.CLI = os.path.join(c.WORK, "bin", "serendip.exe")
c.APP = "alpine:3"
LOG = os.path.join(c.WORK, "t001.log")
USER = "owner1"


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    open(LOG, "a", encoding="utf-8", newline="\n").write(line + "\n")


def chosen():
    p = os.path.join(c.WORK, "chosen-password")
    if not os.path.exists(p):
        open(p, "w").write(secrets.token_urlsafe(18))
    return open(p).read().strip()


def install():
    c.cluster()
    # The wizard's confirm, by hand: the Secret, before ThunderID installs.
    c.kube("create", "namespace", c.NS_ID)
    c.kube("-n", c.NS_ID, "create", "secret", "generic", "serendip-identity-admin", "--from-literal=password=" + chosen())
    c.kube("-n", c.NS_ID, "label", "secret", "serendip-identity-admin", "app.kubernetes.io/managed-by=serendip")
    say("secret written before the install, rv", c.kget("secret", "serendip-identity-admin", "-n", c.NS_ID)["metadata"]["resourceVersion"])
    os.makedirs(os.path.join(c.STATE, "bin"), exist_ok=True)
    import shutil
    shutil.copy(os.path.join(c.WORK, "bin", "serendipd.exe"), os.path.join(c.STATE, "bin", "serendipd.exe"))
    open(os.path.join(c.STATE, "api-keys.env"), "w").write("t033=%s\n" % secrets.token_hex(24))
    open(os.path.join(c.STATE, "dev-up.env"), "w").write("Kubeconfig=kubeconfig\nAddr=127.0.0.1:%d\nGatewayNodePort=%d\n" % (c.PORT, c.GATEWAY))
    c.serve()


def check():
    s = c.kget("secret", "serendip-identity-admin", "-n", c.NS_ID)
    same = base64.b64decode(s["data"]["password"]).decode() == chosen()
    say("the Secret still holds the chosen password:", same, "rv", s["metadata"]["resourceVersion"])
    # Sign in through the management API's port-forward, as the chosen name and as admin.
    import socket, subprocess, re
    sk = socket.socket(); sk.bind(("127.0.0.1", 0)); port = sk.getsockname()[1]; sk.close()
    p = subprocess.Popen(["kubectl", "--kubeconfig", c.KC, "-n", c.NS_ID, "port-forward", "svc/thunderid-service", "%d:8090" % port], stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    p.stdout.readline()
    try:
        base = "http://127.0.0.1:%d" % port
        for user in (USER, "admin"):
            tok, why = c.sign_in(base, user, chosen())
            say("sign-in as %s with the chosen password:" % user, bool(tok), "" if tok else why)
        tok, _ = c.sign_in(base, USER, chosen())
        if tok:
            say("serendipd lets that token read and write:", c.who(tok))
        say("serendipd's own readiness:", c.cli("readiness", "--json").stdout.strip())
    finally:
        p.kill()


def restart():
    c.stop()
    c.serve()
    say("serendipd started again")


def destroy():
    c.run("kind", "delete", "cluster", "--name", c.CLUSTER, "--kubeconfig", c.KC)
    say("the cluster is gone")


for stage in sys.argv[2:]:
    say("== " + stage)
    globals()[stage]()
