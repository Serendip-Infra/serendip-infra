"""Spec 040 T017: runs the commands the docs give for people, groups, one's account and the server, as they're written.

    python docs.py WORKDIR up      the containers t017-server (laid out as install.sh does) and t017-laptop
    python docs.py WORKDIR run     every command, taken from the docs' own code blocks
    python docs.py WORKDIR down

It needs idle.py's cluster, with idle.py's own serendipd stopped, and the store
volume t017-docs. Only what stands in <angle brackets>, and USER@SERVER, is filled
in. "xdg-open" is a script that signs in as a browser would. Passwords are random
and aren't printed.
"""
import json, os, re, secrets, subprocess, sys, time

W = os.path.abspath(sys.argv[1]).replace("\\", "/")
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
SERVER, LAPTOP, IMAGE = "t017-server", "t017-laptop", "t017-ubuntu:1"
failures = []

DOCKERFILE = """FROM ubuntu:24.04
RUN apt-get update -q && apt-get install -qy --no-install-recommends sudo openssh-server openssh-client python3 curl ca-certificates bsdutils procps >/dev/null \\
 && useradd -r -m -d /var/lib/serendip -s /usr/sbin/nologin serendip && useradd -m -s /bin/bash op && echo 'op ALL=(ALL) NOPASSWD: ALL' > /etc/sudoers.d/op \\
 && mkdir -p /usr/local/lib/serendip/bin /run/sshd /home/op/.ssh && ssh-keygen -q -t ed25519 -N '' -f /home/op/.ssh/id_ed25519 && cp /home/op/.ssh/id_ed25519.pub /home/op/.ssh/authorized_keys \\
 && printf 'Host *\\n StrictHostKeyChecking accept-new\\n LogLevel ERROR\\n' > /home/op/.ssh/config && chown -R op:op /home/op
"""

# Follows the sign-in page's own steps (clients.go), then goes where the page would.
BROWSER = r'''#!/usr/bin/python3
import json, sys, urllib.parse, urllib.request, urllib.error
who = json.load(open("/home/op/who.json"))
class Stay(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a): return None
def http(url, body=None):
    r = urllib.request.Request(url, data=json.dumps(body).encode() if body is not None else None, headers={"Content-Type": "application/json"} if body is not None else {})
    try: a = urllib.request.build_opener(Stay).open(r, timeout=20)
    except urllib.error.HTTPError as e: a = e
    b = a.read()
    return (json.loads(b) if body is not None and b else {}), a.headers
u = urllib.parse.urlparse(sys.argv[1]); base = u.scheme + "://" + u.netloc
q = urllib.parse.parse_qs(urllib.parse.urlparse(http(sys.argv[1])[1]["Location"]).query)
s, _ = http(base + "/flow/execute", {"executionId": q["executionId"][0]})
s, _ = http(base + "/flow/execute", {"executionId": q["executionId"][0], "challengeToken": s.get("challengeToken"), "action": "action_001", "inputs": who})
to = http(base + "/oauth2/auth/callback", {"assertion": s["assertion"], "authId": q["authId"][0]})[0]["redirect_uri"]
if sys.argv[2:] == ["print"]: print(to)
else: http(to)
'''

# Sets a password with a link, as its page does.
CHOOSE = r'''
import json, sys, urllib.parse, urllib.request
link, password = json.load(sys.stdin)
u = urllib.parse.urlparse(link); q = urllib.parse.parse_qs(u.query)
def post(b): return json.load(urllib.request.urlopen(urllib.request.Request(u.scheme + "://" + u.netloc + "/flow/execute", json.dumps(b).encode(), {"Content-Type": "application/json"}), timeout=20))
s = post({"executionId": q["executionId"][0], "inputs": {"inviteToken": q["inviteToken"][0]}})
s = post({"executionId": q["executionId"][0], "challengeToken": s["challengeToken"], "action": "set", "inputs": {"password": password}})
print(s.get("flowStatus"))
'''


def docker(*a, stdin=None, ok=True):
    r = subprocess.run(["docker", *a], input=stdin, capture_output=True)
    if ok and r.returncode:
        sys.exit("docker %s: %s" % (" ".join(a[:3]), (r.stderr or r.stdout).decode("utf-8", "replace")[-800:]))
    return r


def put(box, path, text, owner="op", mode="600"):
    docker("exec", "-i", box, "sh", "-c", "cat > %s && chown %s %s && chmod %s %s" % (path, owner, path, mode, path), stdin=text.encode())


def up():
    docker("build", "-q", "-t", IMAGE, "-", stdin=DOCKERFILE.encode())
    ip = docker("inspect", "-f", "{{.NetworkSettings.Networks.kind.IPAddress}}", "serendip-t017-control-plane").stdout.decode().strip()
    for box in (SERVER, LAPTOP):
        docker("run", "-d", "--name", box, "--network", "kind", "--add-host", "identity.localhost:" + ip, "-v", W + "/new:/n:ro", "-v", "t017-docs:/s", IMAGE, "sleep", "infinity")
        docker("exec", box, "sh", "-c", "cp /n/serendip /n/serendipd /usr/local/bin/ && chmod 755 /usr/local/bin/serendip*")
        put(box, "/usr/local/bin/xdg-open", BROWSER, "root", "755")
    helm = docker("run", "--rm", "--entrypoint", "cat", "alpine/helm:3.16.4", "/usr/bin/helm").stdout
    docker("exec", "-i", SERVER, "sh", "-c", "cat > /usr/local/lib/serendip/bin/helm && chmod 755 /usr/local/lib/serendip/bin/helm", stdin=helm)
    docker("exec", "-d", SERVER, "/usr/sbin/sshd")
    time.sleep(1)
    # the CLI takes *.localhost for this machine, as a browser does
    docker("exec", "-u", "op", SERVER, "ssh", "-fN", "-L", "30080:%s:30080" % ip, "op@localhost")
    put(SERVER, "/var/lib/serendip/kubeconfig", open(W + "/kc-t017-internal").read(), "serendip")
    docker("exec", SERVER, "sh", "-c", "cp /s/serendipd.db /var/lib/serendip/serendip.db && cp /s/openbao.json /var/lib/serendip/ && chown -R serendip: /var/lib/serendip")
    docker("exec", "-d", "-u", "serendip", "-w", "/var/lib/serendip", "-e", "PATH=/usr/local/lib/serendip/bin:/usr/local/bin:/usr/bin:/bin", "-e", "SERENDIP_KUBECONFIG=/var/lib/serendip/kubeconfig",
           "-e", "SERENDIP_DB_PATH=/var/lib/serendip/serendip.db", "-e", "SERENDIP_OPENBAO_CREDENTIALS_PATH=/var/lib/serendip/openbao.json", "-e", "SERENDIP_ADDR=127.0.0.1:8080",
           SERVER, "sh", "-c", "serendipd > /var/lib/serendip/d.log 2>&1")
    print("up")


def blocks(doc, heading):
    """The commands in the code blocks under a heading, each on one line."""
    text = open(os.path.join(REPO, "docs", doc), encoding="utf-8").read().replace("\r\n", "\n")
    level = heading.split(" ")[0]
    part = text[text.index("\n" + heading + "\n") + len(heading) + 2:]
    end = re.search(r"^#{1,%d} " % len(level), part, re.M)
    part = part[:end.start()] if end else part
    out = []
    for b in re.findall(r"^ *```\n(.*?)^ *```", part, re.M | re.S):
        out += [l.strip() for l in re.sub(r" *\\\n *", " ", b).splitlines() if l.strip()]
    return out


def sh(command, box=SERVER, env=(), stdin=b"", want=0, show=True, secret=()):
    a = ["exec", "-i", "-u", "op", "-w", "/home/op", "-e", "SERENDIP_SERVER=http://localhost:8080"]
    for e in env:
        a += ["-e", e]
    r = docker(*a, box, "bash", "-c", command, stdin=stdin, ok=False)
    out = r.stdout.decode("utf-8", "replace")
    said = (out + r.stderr.decode("utf-8", "replace")).strip()
    for s in secret:
        said = said.replace(s, "…")
    said = re.sub(r"(inviteToken|executionId|code_challenge|state)=[^&\s]+", r"\1=…", said)
    ok = r.returncode == want
    if not ok:
        failures.append(command)
    print("%s $ %s\n%s\n" % ("PASS" if ok else "FAIL (%d)" % r.returncode, command, "\n".join("    " + l[:220] for l in said.splitlines()[:6]) if show or not ok else "    …"), flush=True)
    return out


def who(user, password):
    for box in (SERVER, LAPTOP):
        put(box, "/home/op/who.json", json.dumps({"username": user, "login_hint": user, "password": password}))


def choose(link, password):
    r = docker("exec", "-i", SERVER, "python3", "-c", CHOOSE, stdin=json.dumps([link, password]).encode(), ok=False)
    if r.stdout.decode().strip() != "COMPLETE":
        failures.append("a link's page")
        print("FAIL a link's page:", r.stderr.decode()[-300:])


def link_in(out):
    m = re.search(r"https?://\S*inviteToken=\S+", out)
    return m.group(0) if m else sys.exit("no link in the answer")


def run():
    guide, ident = "guides/people-and-groups.md", "architecture/identity.md"
    pw = ["T017-" + secrets.token_urlsafe(18) for _ in range(4)]
    j = lambda c: json.loads(sh(c + " --json", show=False) or "{}")

    # The server's own commands. The administrator's password is forgotten first: nobody here knows it.
    out = sh(" ".join(blocks(ident, "### A forgotten administrator password (spec 040)")))
    choose(link_in(out), pw[0])
    read = [c for c in blocks(ident, "### Serendip's own credential (spec 040, ADR 0037)")]
    # Its case: the credential is gone, and the password isn't the installed one any more.
    subprocess.run(["kubectl", "--kubeconfig", W + "/kc-t017", "-n", "serendip-identity", "delete", "secret", "serendip-identity-client"], check=True, capture_output=True)
    sh("\n".join(read), stdin=(pw[0] + "\n").encode(), secret=pw)

    who("admin", pw[0]); time.sleep(1.2)
    sh("serendip login --yes")
    sh("serendip access assignments list")
    project = j("""serendip projects create --resource '{"metadata":{"name":"shop"},"spec":{}}'""")["metadata"]["id"]
    roles = j("serendip access roles list")
    roles = roles.get("items", roles) if isinstance(roles, dict) else roles
    reader = next(r["metadata"]["id"] for r in roles if r["spec"]["roleName"] == "Reader")
    fill = {"<role ID>": reader, "<project ID>": project}

    def written(c, **kw):
        for k, v in fill.items():
            c = c.replace(k, v)
        return sh(c, **kw)

    def person(name):
        return next(p["id"] for p in j("serendip people list")["items"] if p["username"] == name)

    for h in ("## Add someone", "## A forgotten password", "## Give several people the same access", "## Take access away"):
        for c in blocks(guide, h):
            out = written(c)
            if " people add " in " " + c:
                choose(link_in(out), pw[1]); fill["<person ID>"] = person("ann")
            if "groups create" in c:
                fill["<group ID>"] = next(g["id"] for g in j("serendip groups list")["items"] if g["name"] == "builders")
        if h.startswith("## Give"):
            sh("serendip groups get " + fill["<group ID>"])
            sh("serendip groups members remove %s %s" % (fill["<group ID>"], fill["<person ID>"]))
            sh("serendip people get " + fill["<person ID>"])
    # cli-and-mcp.md's own example, once ann is gone, then unblock
    time.sleep(4)
    for c in blocks("cli-and-mcp.md", "## People, groups and your account (spec 040)"):
        out = written(c)
    ann = person("ann")
    sh("serendip people block " + ann); sh("serendip people unblock " + ann); sh("serendip people remove " + ann)
    sh("serendip groups delete " + fill["<group ID>"])
    for c in blocks(guide, "## Privacy and terms on the sign-in page"):
        written(c)
    sh("serendip signin settings get")
    sh('serendip signin settings set --terms-url ""')
    # One's own account. Each new password signs everyone out, so sign in again between.
    for c in blocks(guide, "## Your own account"):
        if "password" in c:
            sh(c, stdin=(pw[2] + "\n").encode(), secret=pw)
            sh("serendip account get", want=8)  # signed out
            who("admin", pw[2]); time.sleep(4)
            sh("serendip login --yes")
        else:
            sh(c)
    sh("serendip account get", want=8)  # signed out

    # ThunderID's console, from the other machine.
    c = " ".join(blocks(ident, "### ThunderID's own console (spec 040)")).replace("USER@SERVER", "op@" + SERVER)
    p = subprocess.Popen(["docker", "exec", "-i", "-u", "op", LAPTOP, "script", "-qec", c, "/dev/null"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    code = ""
    for _ in range(20):
        time.sleep(1)
        code = docker("exec", LAPTOP, "curl", "-sL", "-o", "/dev/null", "-w", "%{http_code}", "http://localhost:8095/console", ok=False).stdout.decode()
        if code == "200":
            break
    p.stdin.write(b"\x03"); p.stdin.flush()
    said = p.communicate(timeout=30)[0].decode("utf-8", "replace")
    time.sleep(1)
    gone = docker("exec", LAPTOP, "curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", "http://localhost:8095/console", ok=False).stdout.decode()
    ok = code == "200" and gone == "000"
    if not ok:
        failures.append(c)
    print("%s $ %s\n    the console's page answers %s, and nothing (%s) after Ctrl+C\n%s\n" % ("PASS" if ok else "FAIL", c, code, gone, "\n".join("    " + l for l in said.strip().splitlines()[:8])))

    log = docker("exec", SERVER, "cat", "/var/lib/serendip/d.log").stdout.decode("utf-8", "replace")
    leaked = [i for i, x in enumerate(pw) if x in log]
    print("no password in serendipd's log" if not leaked else "FAIL a password is in the log")
    print("%d failed" % len(failures) if failures or leaked else "all as written")


def down():
    docker("rm", "-f", SERVER, LAPTOP, ok=False)
    docker("rmi", IMAGE, ok=False)


{"up": up, "run": run, "down": down}[sys.argv[2]]()
