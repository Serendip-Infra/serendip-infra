"""Spec 035 T030: what is left of a shell and its children when a terminal's
connection closes. Talks to the API server as Serendip's client does (WebSocket,
v4.channel.k8s.io), with a terminal, and looks at the node's processes.

    python -I t030-shells.py KUBECONFIG CONTEXT NODE_CONTAINER

Makes a namespace t030-shells and deletes it. About a minute.
"""
import base64, json, os, socket, ssl, struct, subprocess, sys, tempfile, threading, time, urllib.parse

KUBECONFIG, CONTEXT, NODE = sys.argv[1:4]
NS = "t030-shells"

def kubectl(*a, stdin=None):
    r = subprocess.run(["kubectl", "--kubeconfig", KUBECONFIG, "--context", CONTEXT, *a], input=stdin, capture_output=True, text=True)
    if r.returncode: sys.exit("kubectl " + " ".join(a[:3]) + ": " + r.stderr)
    return r.stdout

cfg = json.loads(kubectl("config", "view", "--raw", "--minify", "-o", "json"))
cluster, user = cfg["clusters"][0]["cluster"], cfg["users"][0]["user"]
ctx = ssl.create_default_context(cadata=base64.b64decode(cluster["certificate-authority-data"]).decode())
with tempfile.TemporaryDirectory() as d:
    pem = os.path.join(d, "c.pem")
    with open(pem, "wb") as f: f.write(base64.b64decode(user["client-certificate-data"]) + b"\n" + base64.b64decode(user["client-key-data"]))
    ctx.load_cert_chain(pem)
api = urllib.parse.urlparse(cluster["server"])

class Terminal:
    def __init__(self, pod, command, tty=True, protocol="v4.channel.k8s.io"):
        q = [("container", "c"), ("stdin", "true"), ("stdout", "true"), ("tty", "true")] if tty else [("container", "c"), ("stdout", "true"), ("stderr", "true")]
        q += [("command", c) for c in command]
        self.s = ctx.wrap_socket(socket.create_connection((api.hostname, api.port), 20), server_hostname=api.hostname)
        self.s.sendall((f"GET /api/v1/namespaces/{NS}/pods/{pod}/exec?{urllib.parse.urlencode(q)} HTTP/1.1\r\nHost: {api.netloc}\r\n"
            "Connection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\n"
            f"Sec-WebSocket-Key: {base64.b64encode(os.urandom(16)).decode()}\r\nSec-WebSocket-Protocol: {protocol}\r\n\r\n").encode())
        self.f = self.s.makefile("rb")
        status = self.f.readline()
        assert b" 101 " in status, status
        while self.f.readline() != b"\r\n": pass
        self.out = b""
        threading.Thread(target=self.read, daemon=True).start()
    def read(self):
        try:
            while True:
                h = self.f.read(2)
                n = h[1] & 127
                if n == 126: n = struct.unpack(">H", self.f.read(2))[0]
                elif n == 127: n = struct.unpack(">Q", self.f.read(8))[0]
                m = self.f.read(n)
                if h[0] & 15 == 8: return
                self.out += m[1:] if m[:1] in (b"\1", b"\2") else b""
        except Exception: pass
    def frame(self, op, b):
        mask = os.urandom(4)
        assert len(b) < 65536
        head = bytes([0x80 | op, 0x80 | len(b)]) if len(b) < 126 else bytes([0x80 | op, 0x80 | 126]) + struct.pack(">H", len(b))
        self.s.sendall(head + mask + bytes(x ^ mask[i % 4] for i, x in enumerate(b)))
    def type(self, t): self.frame(2, b"\0" + t.encode())
    def close(self):
        self.frame(8, b""); time.sleep(.3); socket.close(self.s.detach())
    def cut(self):  # a reset, with no goodbye: the client died or the network went
        self.s.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("hh" if os.name == "nt" else "ii", 1, 0))
        socket.close(self.s.detach())

# Ends everything a session started, found by the mark in the shell's environment,
# which its children inherit. The sweep has the mark as an argument only. Last, how
# many ended processes nothing has collected (the container's first process should).
SWEEP = r'''for s in HUP KILL; do n=0; for p in $(grep -ls "SERENDIP_TERMINAL=$1" /proc/[0-9]*/environ); do
p=${p#/proc/}; kill -$s ${p%/environ} 2>/dev/null && n=$((n+1)); done; echo $s $n; sleep 1; done
echo left $(grep -ls "SERENDIP_TERMINAL=$1" /proc/[0-9]*/environ | wc -l), uncollected $(grep -s "^State:.Z" /proc/[0-9]*/status | wc -l)'''

HARD = {"runAsNonRoot": True, "runAsUser": 1000, "allowPrivilegeEscalation": False, "readOnlyRootFilesystem": True, "capabilities": {"drop": ["ALL"]}}
PODS = {"busybox-root": ("busybox:1.36", {}), "busybox-hardened": ("busybox:1.36", HARD), "debian-hardened": ("nginx:1.27", HARD)}
KINDS = ["fore", "back", "nohup", "setsid", "bare"]
ENDS = ["close", "cut", "ctrl-d", "v5-eof", "sweep"]

def node_processes():
    out = subprocess.run(["docker", "exec", NODE, "sh", "-c", r"for p in /proc/[0-9]*; do tr '\0' ' ' <$p/cmdline 2>/dev/null; echo; done"], capture_output=True, text=True).stdout
    return [l.strip() for l in out.splitlines() if l.strip()]

results, base = {}, 700000
def session(pod, busy, end, n, gate):
    mark = f"t030-{n}"
    t = Terminal(pod, ["sh", "-c", "SERENDIP_TERMINAL=$1 exec sh -i -s $2", "sh", mark, f"shell{n}"],
                 protocol="v5.channel.k8s.io" if end == "v5-eof" else "v4.channel.k8s.io")
    time.sleep(1.5)
    # By its path, so that busybox runs a process of that name.
    for i, c in enumerate(["", "nohup ", "setsid ", "env -i setsid "]): t.type(f"{c}/bin/sleep {n+1+i} >/dev/null 2>&1 &\n")
    time.sleep(1)
    if busy: t.type(f"/bin/sleep {n}\n")
    gate.wait()   # every session is up: the first look at the node
    gate.wait()   # it has been taken
    if end == "ctrl-d": t.type("\x04"); time.sleep(1); t.close()
    elif end == "cut": t.cut()
    elif end == "v5-eof": t.frame(2, b"\xff\0"); time.sleep(1); t.close()
    else: t.close()
    if end == "sweep":
        s = Terminal(pod, ["sh", "-c", SWEEP, "sh", mark], tty=False); time.sleep(6); results[n] = s.out.decode().split("\n"); s.s.close()

def alive(n, busy, ps):
    names = [("shell", f"shell{n}")] + [(k, f"/bin/sleep {n+i}") for i, k in enumerate(KINDS) if busy or k != "fore"]
    return [k for k, w in names if any(w in p for p in ps)]

try:
    items = [{"apiVersion": "v1", "kind": "Namespace", "metadata": {"name": NS}}] + [
        {"apiVersion": "v1", "kind": "Pod", "metadata": {"name": p, "namespace": NS}, "spec": {"automountServiceAccountToken": False, "terminationGracePeriodSeconds": 0,
         "containers": [{"name": "c", "image": i, "imagePullPolicy": "IfNotPresent", "command": ["sleep", "3600"], "securityContext": sc}]}} for p, (i, sc) in PODS.items()]
    for o in items: kubectl("apply", "-f", "-", stdin=json.dumps(o))
    kubectl("wait", "-n", NS, "--for=condition=Ready", "pod", "--all", "--timeout=150s")
    v = json.loads(kubectl("get", "node", "-o", "json"))["items"][0]["status"]["nodeInfo"]
    print(f"# {CONTEXT}: kubelet {v['kubeletVersion']}, {v['containerRuntimeVersion']}")
    cases = [(p, busy, e, base + 10 * i) for i, (p, busy, e) in enumerate((p, b, e) for p in PODS for b in (True, False) for e in ENDS)]
    gate = threading.Barrier(len(cases) + 1, timeout=60)
    ts = [threading.Thread(target=session, args=(*c, gate)) for c in cases]
    for t in ts: t.start()
    gate.wait(); before = node_processes(); gate.wait()
    for t in ts: t.join()
    time.sleep(3); after = node_processes(); time.sleep(25); later = node_processes()
    print(f"{'pod':17}{'doing':9}{'ended by':9}{'before':40}{'about 5 s after':40}{'30 s later'}")
    for p, busy, e, n in cases:
        a, b, c = (" ".join(alive(n, busy, x)) or "none" for x in (before, after, later))
        print(f"{p:17}{'sleep' if busy else 'prompt':9}{e:9}{a:40}{b:40}{'same' if b == c else c}  {'; '.join(filter(None, results.get(n, [])))}")
finally:
    kubectl("delete", "namespace", NS, "--ignore-not-found", "--wait=false")
