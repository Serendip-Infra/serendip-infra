"""Spec 033 T010, criteria 8 and 11: a new install, set up through the API
alone. OpenBao's StatefulSet is refused by an admission policy at first, so
progress names the secrets capability and why; once the policy goes, setup
finishes, the chosen administrator signs in, and the setup code is refused.

    python t010-confirm.py WORKDIR STAGE...

Stages, in order: install block confirm stuck unblock installed signin clean
WORKDIR has bin/serendipd.exe. The cluster is serendip-t033, made new; no
other cluster is touched. The password is random and stays in WORKDIR.
"""
import base64, hashlib, json, os, re, secrets, shutil, subprocess, sys, time, urllib.error, urllib.parse, urllib.request

WORK = os.path.abspath(sys.argv[1])
REPO = os.path.dirname(os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__)))))
CLUSTER, PORT, GATEWAY = "serendip-t033", 8093, 30093
API = "http://localhost:%d" % PORT
STATE, FACTS = os.path.join(WORK, "state"), os.path.join(WORK, "facts.json")
KC = os.path.join(STATE, "kubeconfig")
CODE_FILE = os.path.join(STATE, "serendipd.db.setup-code")
USER = "ops"
POLICY = """apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicy
metadata: {name: t010-no-openbao}
spec:
  failurePolicy: Fail
  matchConstraints:
    resourceRules:
    - apiGroups: [apps]
      apiVersions: [v1]
      operations: [CREATE, UPDATE]
      resources: [statefulsets]
  validations:
  - expression: "object.metadata.name != 'openbao'"
    message: "t010: OpenBao is blocked for the test"
---
apiVersion: admissionregistration.k8s.io/v1
kind: ValidatingAdmissionPolicyBinding
metadata: {name: t010-no-openbao}
spec:
  policyName: t010-no-openbao
  validationActions: [Deny]
"""


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(os.path.join(WORK, "confirm.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def run(*args, ok=True, stdin=None):
    r = subprocess.run(args, capture_output=True, input=stdin.encode() if stdin else None)
    out, err = r.stdout.decode("utf-8", "replace"), r.stderr.decode("utf-8", "replace")
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:8]), out[-2500:], err[-2500:]))
    return subprocess.CompletedProcess(args, r.returncode, out, err)


def kube(*args, ok=True, stdin=None):
    return run("kubectl", "--kubeconfig", KC, *args, ok=ok, stdin=stdin).stdout


def facts(**new):
    f = json.load(open(FACTS)) if os.path.exists(FACTS) else {}
    if new:
        f.update(new)
        json.dump(f, open(FACTS, "w"), indent=1)
    return f


def until(what, f, limit=600, every=3):
    start = time.time()
    while time.time() - start < limit:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a):
        return None


def http(method, url, body=None, token=None, code=None, form=False):
    data, h = None, {}
    u = urllib.parse.urlparse(url)
    if (u.hostname or "").endswith(".localhost"):  # Windows doesn't resolve these outside a browser
        h["Host"], url = u.netloc, u._replace(netloc="127.0.0.1:%d" % u.port).geturl()
    if body is not None:
        data = urllib.parse.urlencode(body).encode() if form else json.dumps(body).encode()
        h["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
    if token:
        h["Authorization"] = "Bearer " + token
    if code:
        h["Authorization"] = "Setup " + code
    try:
        r = urllib.request.build_opener(NoRedirect).open(urllib.request.Request(url, data=data, headers=h, method=method), timeout=30)
    except urllib.error.HTTPError as e:
        r = e
    raw = r.read()
    try:
        return r.status, json.loads(raw) if raw else {}, r.headers
    except ValueError:
        return r.status, raw[:300].decode("utf-8", "replace"), r.headers


def sign_in(base, user, password, client="serendip", redirect="http://127.0.0.1:8250/callback"):
    """The steps of ThunderID's own sign-in page (clients.go). Answers the token, or why not."""
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    q = {"response_type": "code", "client_id": client, "redirect_uri": redirect, "scope": "openid profile", "state": "s",
         "code_challenge": challenge, "code_challenge_method": "S256"}
    st, _, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlparse(h.get("Location") or "").query)
    if "executionId" not in loc:
        return None, "authorize answered %d" % st
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    src = open(os.path.join(REPO, "providers", "identity", "thunderid", "clients.go"), encoding="utf-8").read()
    action = re.search(r'credentialsAction\s*=\s*"([^"]+)"', src).group(1)
    st, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": action, "inputs": {"username": user, "password": password}})
    if not isinstance(done, dict) or not done.get("assertion"):
        return None, "credentials not accepted (%d)" % st
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    code = urllib.parse.parse_qs(urllib.parse.urlparse(cb["redirect_uri"]).query)["code"][0]
    st, tok, _ = http("POST", base + "/oauth2/token", {"grant_type": "authorization_code", "client_id": client, "code": code, "redirect_uri": redirect, "code_verifier": verifier}, form=True)
    return tok.get("access_token"), "token answered %d" % st


def state():
    return http("GET", API + "/v1/setup")[1]


def code():
    return facts().get("code") or open(CODE_FILE).read().strip()


def brief(p):
    """Progress, the items not ready, without messages."""
    if not p:
        return "-"
    return {k: [(i["name"], i.get("reason")) for i in p.get(k) or [] if not i["ready"]] for k in ("capabilities", "packages")}


# --- stages -------------------------------------------------------------------
def install():
    if CLUSTER in run("kind", "get", "clusters").stdout.split():
        raise SystemExit(CLUSTER + " exists")
    os.makedirs(os.path.join(STATE, "bin"), exist_ok=True)
    with open(os.path.join(STATE, "kind.yaml"), "w", newline="\n") as f:
        f.write(open(os.path.join(REPO, "profiles", "edge-1", "bench", "kind-t470.yaml"), encoding="utf-8").read().replace("30080", str(GATEWAY)))
    run("kind", "create", "cluster", "--name", CLUSTER, "--image", "kindest/node:v1.34.0", "--config", os.path.join(STATE, "kind.yaml"), "--kubeconfig", KC, "--wait", "180s")
    cache = os.path.join(REPO, "profiles", "edge-1", "bench", "registry-cache.sh").replace("\\", "/")
    if run("bash", cache, "running", ok=False).returncode == 0:
        run("bash", cache, "wire", CLUSTER)
    shutil.copy(os.path.join(WORK, "bin", "serendipd.exe"), os.path.join(STATE, "bin", "serendipd.exe"))
    open(os.path.join(STATE, "dev-up.env"), "w").write("Kubeconfig=kubeconfig\nAddr=127.0.0.1:%d\nGatewayNodePort=%d\n" % (PORT, GATEWAY))
    path = os.path.join(STATE, "dev-up.log")
    with open(path, "w") as f:
        rc = subprocess.call(["powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", os.path.join(REPO, "scripts", "dev-up.ps1"), "-StateDir", STATE, "-Cluster", CLUSTER, "-NoBuild"], stdout=f, stderr=f, stdin=subprocess.DEVNULL)
    if rc:
        raise SystemExit("dev-up.ps1 failed:\n" + open(path, errors="replace").read()[-3000:])
    say("a new install, GET /v1/setup:", state())
    say("platform namespaces before confirm (none: held back):", [n for n in kube("get", "ns", "-o", "name").split() if re.search("serendip|openchoreo|openbao|kgateway", n)])


def block():
    kube("apply", "-f", "-", stdin=POLICY)
    say("OpenBao's StatefulSet is refused by admission policy t010-no-openbao")


def confirm():
    c = open(CODE_FILE).read().strip()
    pw = secrets.token_urlsafe(18)
    facts(code=c, password=pw)
    st, s, _ = http("GET", API + "/v1/setup/session", code=c)
    say("the code works:", st, s)
    draft = {"providers": {}, "packages": [], "admin": {"username": USER, "password": pw}}
    st, r, _ = http("POST", API + "/v1/setup/review", draft, code=c)
    say("review:", st, json.dumps(r)[:400])
    started = time.time()
    st, r, _ = http("POST", API + "/v1/setup/confirm", draft, code=c)
    facts(confirmed_at=started)
    say("confirm:", st, json.dumps({k: v for k, v in r.items() if k != "password"}) if isinstance(r, dict) else r, "| a password in the answer:", isinstance(r, dict) and "password" in r)
    st, r, _ = http("POST", API + "/v1/setup/confirm", draft, code=c)
    say("confirm again:", st, (r or {}).get("title") if isinstance(r, dict) else r)


def stuck():
    def openbao_named():
        s = state()
        caps = {i["name"]: i for i in (s.get("progress") or {}).get("capabilities") or []}
        others = [n for n, i in caps.items() if n != "secrets" and not i["ready"]]
        return s if "secrets" in caps and not caps["secrets"]["ready"] and caps["secrets"].get("reason") and not others else None
    try:
        s = until("only the secrets capability waits, with a reason", openbao_named, 1500, 5)
    except SystemExit as e:
        say("public GET /v1/setup now:", json.dumps(state()))
        raise e
    say("public GET /v1/setup, waiting on OpenBao:", json.dumps(s))
    st, d, _ = http("GET", API + "/v1/setup/progress", code=code())
    sec = next(i for i in d["progress"]["capabilities"] if i["name"] == "secrets")
    say("GET /v1/setup/progress, the code holder's view of secrets:", st, json.dumps(sec)[:600])
    say("public view has messages:", any("message" in i for k in ("capabilities", "packages") for i in s["progress"].get(k) or []))
    say("the admission refusal:", kube("get", "events", "-n", "serendip-system", "--field-selector", "involvedObject.name=openbao", ok=False).strip()[-300:] or "(no event; the apply is refused before an object exists)")


def unblock():
    kube("delete", "validatingadmissionpolicybinding,validatingadmissionpolicy", "t010-no-openbao")
    facts(unblocked_at=time.time())
    say("the admission policy is gone")


def installed():
    s = until("setup is installed", lambda: (lambda s: s if s.get("state") == "installed" else None)(state()), 1800, 5)
    f = facts()
    say("GET /v1/setup:", json.dumps(s), "| %d s after unblocking, %d s after confirm" % (time.time() - f["unblocked_at"], time.time() - f["confirmed_at"]))
    say("the code's file is gone:", not os.path.exists(CODE_FILE))
    log = open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read()
    say("log:", [l.split("serendipd: ")[-1] for l in log.splitlines() if "SETUP:" in l][-2:])


def signin():
    f = facts()
    tok, why = sign_in("http://identity.localhost:%d" % GATEWAY, USER, f["password"])
    say("%s signs in with the chosen password:" % USER, bool(tok), "" if tok else why)
    if tok:
        say("what %s may do:" % USER, {"GET projects": http("GET", API + "/v1/projects", token=tok)[0], "POST backupvaults (empty)": http("POST", API + "/v1/backupvaults", {}, token=tok)[0]})
    tok, why = sign_in("http://identity.localhost:%d" % GATEWAY, USER, "not-" + f["password"])
    say("a wrong password:", bool(tok), why)
    for path in ("/v1/setup/session", "/v1/setup/progress"):
        st, r, _ = http("GET", API + path, code=f["code"])
        say("the setup code on %s now:" % path, st, (r or {}).get("title") if isinstance(r, dict) else r)
    log = open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read()
    say("the password in serendipd's log:", log.count(f["password"]), "| the code:", log.count(f["code"]))


def clean():
    pid = open(os.path.join(STATE, "serendipd.pid")).read().strip()
    run("taskkill", "/F", "/PID", pid, ok=False)
    run("kind", "delete", "cluster", "--name", CLUSTER)
    say("serendipd stopped, the cluster deleted")


STAGES = {"install": install, "block": block, "confirm": confirm, "stuck": stuck, "unblock": unblock, "installed": installed, "signin": signin, "clean": clean}
os.makedirs(WORK, exist_ok=True)
for stage in sys.argv[2:]:
    say("== stage", stage)
    STAGES[stage]()
