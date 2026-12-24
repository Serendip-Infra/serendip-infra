"""Spec 034 T002, the spike: OpenChoreo 1.3.1's https ingress.

    python -I t002-spike.py WORKDIR STAGE...

Stages, in order: deploy before https after clean
- deploy: as the admin, a Project, an Environment, an Application, an nginx
  Component with port 80 exposed, and a Deployment; waits for its URL.
- before: the HTTPRoute's parentRefs and status, and the ReleaseBinding's
  endpoints, with the DataPlane on `http` as serendipd made it.
- https: by hand, the gateway's 443 (NodePort 30443, an HTTPS listener
  `*.t034.test` on the wildcard from T001's test CA), then the DataPlane's
  `https` block in place of `http`.
- after: the same records once OpenChoreo re-rendered, and the app over
  HTTPS through Envoy (curl --resolve, the test CA).
- clean: the Deployment and the rest, in reverse.

The cluster is serendip-t034 (kubeconfig D:\\t034\\state\\kubeconfig) and its
serendipd on 127.0.0.1:8098, started with SERENDIP_REENSURE_INTERVAL=24h so
its foundations pass doesn't put `http` back during the spike. The admin's
password is read from D:\\t034\\state\\admin-password.txt, never printed.
"""
import base64, hashlib, json, os, re, secrets, subprocess, sys, time
import urllib.error, urllib.parse, urllib.request

WORK = sys.argv[1]
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.normpath(os.path.join(HERE, "..", "..", ".."))
STATE = r"D:\t034\state"
KC = os.path.join(STATE, "kubeconfig")
API = "http://127.0.0.1:8098"
IDP = "http://identity.localhost"  # host 80 -> node 30080, the gateway's http listener
TAG = "t002"
IMAGE = "nginx:1.27-alpine"  # on the node already
SMALL = {"config": {"resources": {"requests": {"cpu": "10m", "memory": "16Mi"}}}}
DOMAIN = "t034.test"
os.makedirs(WORK, exist_ok=True)


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    print(line, flush=True)
    with open(os.path.join(WORK, "spike.log"), "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def facts(**kv):
    path = os.path.join(WORK, "facts.json")
    f = json.load(open(path)) if os.path.exists(path) else {}
    if kv:
        f.update(kv)
        json.dump(f, open(path, "w"), indent=1)
    return f


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


OPENER = urllib.request.build_opener(NoRedirect)


def http(method, url, body=None, token=None, form=False):
    data, headers = None, {}
    if body is not None:
        if form:
            data = urllib.parse.urlencode(body).encode()
            headers["Content-Type"] = "application/x-www-form-urlencoded"
        else:
            data = json.dumps(body).encode()
            headers["Content-Type"] = "application/json"
    if token:
        headers["Authorization"] = "Bearer " + token
    u = urllib.parse.urlsplit(url)
    if u.hostname and u.hostname.endswith(".localhost"):  # Windows' resolver doesn't answer *.localhost
        headers["Host"] = u.netloc
        url = urllib.parse.urlunsplit(u._replace(netloc="127.0.0.1" + (":%d" % u.port if u.port else "")))
    req = urllib.request.Request(url, data=data, method=method, headers=headers)
    try:
        r = OPENER.open(req, timeout=60)
        st, raw, h = r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        st, raw, h = e.code, e.read(), e.headers
    try:
        b = json.loads(raw) if raw else None
    except ValueError:
        b = raw.decode(errors="replace")
    return st, b, h


def sign_in(base, user, password, client="serendip", redirect="http://127.0.0.1:8250/callback"):
    """ThunderID's own sign-in steps (as spec 033's t010-confirm.py). Answers the token, or why not."""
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


_TOKEN = []


def token():
    if not _TOKEN:
        pw = open(os.path.join(STATE, "admin-password.txt")).read().strip()
        t, why = sign_in(IDP, "admin", pw)
        if not t:
            raise SystemExit("admin can't sign in: " + why)
        _TOKEN.append(t)
    return _TOKEN[0]


def api(method, path, body=None, ok=True):
    st, b, _ = http(method, API + path, body, token=token())
    if ok and st >= 300:
        raise SystemExit("%s %s: %d %s" % (method, path, st, b))
    return b


def create(kind, name, owner=None, spec=None):
    meta = {"name": name}
    if owner:
        meta["ownerRefs"] = [{"kind": owner[0], "id": owner[1]}]
    return api("POST", "/v1/" + kind, {"metadata": meta, "spec": spec or {}})["metadata"]["id"]


def kubectl(*args, stdin=None, ok=True):
    r = subprocess.run(["kubectl", "--kubeconfig", KC, *args], input=stdin, capture_output=True, text=True)
    if ok and r.returncode:
        raise SystemExit("kubectl %s: %s" % (" ".join(args), r.stderr.strip()))
    return r.stdout


def kjson(*args):
    return json.loads(kubectl(*args, "-o", "json"))


def until(what, fn, timeout, every):
    end = time.time() + timeout
    while True:
        v = fn()
        if v:
            return v
        if time.time() > end:
            raise SystemExit("timed out waiting for " + what)
        time.sleep(every)


def ready(kind, oid):
    o = api("GET", "/v1/%s/%s" % (kind, oid))
    c = next((c for c in o.get("status", {}).get("conditions") or [] if c["type"] == "Ready"), {})
    return o if c.get("status") == "True" else None


# --- records -----------------------------------------------------------------
def routes():
    """The external HTTPRoutes (this throwaway cluster runs no other app): parentRefs, hostnames, rules, status parents."""
    items = kjson("get", "httproute", "-A", "-l", "openchoreo.dev/endpoint-visibility=external")["items"]
    out = []
    for r in items:
        out.append({"namespace": r["metadata"]["namespace"], "name": r["metadata"]["name"],
                    "generation": r["metadata"]["generation"], "labels": {k: v for k, v in r["metadata"]["labels"].items() if k.startswith("openchoreo.dev/")},
                    "parentRefs": r["spec"].get("parentRefs"), "hostnames": r["spec"].get("hostnames"),
                    "rules": r["spec"].get("rules"), "status.parents": r.get("status", {}).get("parents")})
    return out


def binding():
    """Every ReleaseBinding (only this spike's on the cluster): status.endpoints[]."""
    items = kjson("get", "releasebinding", "-A")["items"]
    return [{"namespace": b["metadata"]["namespace"], "name": b["metadata"]["name"],
             "status.endpoints": b.get("status", {}).get("endpoints")} for b in items]


def dataplane():
    return kjson("get", "dataplane", "-n", "openchoreo-control-plane", "default")["spec"]["gateway"]


def gateway():
    g = kjson("get", "gateway", "-n", "kgateway-system", "serendip-external")
    return {"spec.listeners": g["spec"]["listeners"],
            "status.listeners": [{"name": l["name"], "attachedRoutes": l["attachedRoutes"],
                                  "conditions": {c["type"]: "%s %s" % (c["status"], c["reason"]) for c in l["conditions"]}}
                                 for l in g.get("status", {}).get("listeners") or []]}


def write(name, title, obj):
    path = os.path.join(HERE, "t002-" + name)
    with open(path, "a", encoding="utf-8", newline="\n") as f:
        f.write("# ---- %s (%s)\n%s\n\n" % (title, time.strftime("%Y-%m-%d %H:%M:%S"), json.dumps(obj, indent=1)))
    say("wrote", path, "-", title)


NODE = "serendip-t034-control-plane"


def curl(*args):
    """curl (OpenSSL) in a container on the kind network; WORK is /w."""
    r = subprocess.run(["docker", "run", "--rm", "--network", "kind", "-v", WORK.replace("\\", "/") + ":/w",
                        "curlimages/curl:latest", "-sS", "--max-time", "15", *args], capture_output=True, text=True)
    return "$ curl %s\nexit %d\n%s%s" % (" ".join(args), r.returncode, r.stdout, r.stderr)


# --- stages ------------------------------------------------------------------
def deploy():
    proj = create("projects", TAG)
    env = create("environments", "dev", ("Project", proj))
    app = create("applications", "web", ("Project", proj))
    comp = create("components", "hello", ("Application", app), {"image": IMAGE, "ports": [{"name": "http", "port": 80, "expose": True}]})
    dep = create("deployments", "hello-dev", ("Environment", env), {"component": comp, "overrides": SMALL})
    facts(project=proj, environment=env, application=app, component=comp, deployment=dep)
    say("created project", proj, "component", comp, "deployment", dep)
    d = until("the Deployment is Ready with its URL", lambda: (lambda d: d if d and d["status"].get("endpoints") else None)(ready("deployments", dep)), 600, 3)
    say("Deployment Ready; endpoints:", json.dumps(d["status"]["endpoints"]))


def record(when):
    write("dataplane.txt", "DataPlane spec.gateway, " + when, dataplane())
    write("gateway.txt", "Gateway listeners, " + when, gateway())
    write("routes.txt", "the Component's HTTPRoute, " + when, routes())
    write("binding.txt", "ReleaseBinding status.endpoints, " + when, binding())
    if "Same" not in when:  # identity's route is on port 80 too until spec 034 moves it, so no sign-in then
        write("binding.txt", "the Deployment's endpoints in Serendip, " + when, api("GET", "/v1/deployments/" + facts()["deployment"]).get("status", {}).get("endpoints"))


def before():
    record("before (http, as serendipd made it)")


GATEWAY_YAML = """apiVersion: gateway.kgateway.dev/v1alpha1
kind: GatewayParameters
metadata: {name: serendip-external, namespace: kgateway-system}
spec:
  kube:
    service:
      type: NodePort
      ports: [{port: 80, nodePort: 30080}, {port: 443, nodePort: 30443}]
---
apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: serendip-external, namespace: kgateway-system}
spec:
  listeners:
  - name: https
    protocol: HTTPS
    port: 443
    hostname: "*.t034.test"
    tls: {mode: Terminate, certificateRefs: [{kind: Secret, name: serendip-wildcard}]}
    allowedRoutes: {namespaces: {from: All}}
"""

DATAPLANE_PATCH = {"spec": {"gateway": {"ingress": {"external": {
    "http": None, "https": {"listenerName": "https", "port": 443, "host": DOMAIN}}}}}}


def https():
    with open(os.path.join(HERE, "t002-manifests.yaml"), "w", encoding="utf-8", newline="\n") as f:
        f.write("# ---- applied server-side, field manager t034-spike (--force-conflicts for the ports list)\n")
        f.write(GATEWAY_YAML)
        f.write("\n# ---- the DataPlane, a merge patch (drops http, adds https)\n# kubectl patch dataplane default -n openchoreo-control-plane --type merge -p '%s'\n" % json.dumps(DATAPLANE_PATCH))
    say(kubectl("apply", "--server-side", "--force-conflicts", "--field-manager", "t034-spike", "-f", "-", stdin=GATEWAY_YAML).strip())
    until("the https listener is Programmed", lambda: any(l["name"] == "https" and l["conditions"].get("Programmed", "").startswith("True")
                                                         for l in gateway()["status.listeners"]), 120, 2)
    say(kubectl("patch", "dataplane", "default", "-n", "openchoreo-control-plane", "--type", "merge", "-p", json.dumps(DATAPLANE_PATCH)).strip())
    facts(https_at=time.time())


def after():
    # Wait for OpenChoreo to re-render: the route's parentRefs change, or a minute passes.
    before_refs = json.dumps([r["parentRefs"] for r in routes()])
    t0 = time.time()
    until("the route re-rendered", lambda: json.dumps([r["parentRefs"] for r in routes()]) != before_refs or time.time() - t0 > 90, 120, 3)
    time.sleep(10)  # status settles
    record("after the DataPlane's https block")
    eps = binding()
    ca = os.path.join(WORK, "t034-ca.crt")
    with open(ca, "w", newline="\n") as f:
        f.write(base64.b64decode(kjson("get", "secret", "-n", "kgateway-system", "t034-ca")["data"]["ca.crt"]).decode())
    rs = routes()
    host = (rs[0]["hostnames"] or ["?"])[0] if rs else "?"
    path = (((rs[0]["rules"] or [{}])[0].get("matches") or [{}])[0].get("path") or {}).get("value", "/") if rs else "/"
    tls = ["--connect-to", "%s:443:%s:30443" % (host, NODE), "--cacert", "/w/t034-ca.crt"]
    out = [
        "# the route's hostname %s, path %s; node 30443 is the gateway Service's 443, 30080 its 80" % (host, path),
        curl(*tls, "-o", "/dev/null", "-w", "%{http_code} verify=%{ssl_verify_result} %{scheme}\\n", "https://%s%s" % (host, path)),
        curl(*tls, "https://%s%s" % (host, path)),
        curl(*tls, "-v", "-o", "/dev/null", "https://%s%s" % (host, path)),
        curl("--connect-to", "%s:80:%s:30080" % (host, NODE), "-o", "/dev/null", "-w", "%{http_code}\\n", "http://%s%s" % (host, path)),
    ]
    with open(os.path.join(HERE, "t002-traffic.txt"), "w", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(out))
    say("traffic written; binding endpoints:", json.dumps(eps))


def http_listener(source):
    """Port 80's allowedRoutes: Same (plan decision 7) or All (as serendipd made it)."""
    doc = """apiVersion: gateway.networking.k8s.io/v1
kind: Gateway
metadata: {name: serendip-external, namespace: kgateway-system}
spec:
  listeners:
  - name: https
    protocol: HTTPS
    port: 443
    hostname: "*.t034.test"
    tls: {mode: Terminate, certificateRefs: [{kind: Secret, name: serendip-wildcard}]}
    allowedRoutes: {namespaces: {from: All}}
  - {name: http, protocol: HTTP, port: 80, allowedRoutes: {namespaces: {from: %s}}}
""" % source
    # Both listeners: an apply that leaves out one this field manager owns deletes it.
    with open(os.path.join(HERE, "t002-manifests.yaml"), "a", encoding="utf-8", newline="\n") as f:
        f.write("\n# ---- port 80 with from: %s, https kept (server-side, t034-spike, --force-conflicts)\n%s" % (source, doc))
    say(kubectl("apply", "--server-side", "--force-conflicts", "--field-manager", "t034-spike", "-f", "-", stdin=doc).strip())


def same():
    http_listener("Same")
    gen = kjson("get", "gateway", "-n", "kgateway-system", "serendip-external")["metadata"]["generation"]
    time.sleep(15)
    record("port 80 limited to from: Same (plan decision 7)")
    rs = routes()
    host, path = rs[0]["hostnames"][0], rs[0]["rules"][0]["matches"][0]["path"]["value"]
    out = ["\n# ---- port 80 limited to from: Same (Gateway generation %d)" % gen,
           curl("--connect-to", "%s:443:%s:30443" % (host, NODE), "--cacert", "/w/t034-ca.crt", "-o", "/dev/null", "-w", "%{http_code} verify=%{ssl_verify_result}\\n", "https://%s%s" % (host, path)),
           curl("--connect-to", "%s:80:%s:30080" % (host, NODE), "-o", "/dev/null", "-w", "%{http_code}\\n", "http://%s%s" % (host, path))]
    with open(os.path.join(HERE, "t002-traffic.txt"), "a", encoding="utf-8", newline="\n") as f:
        f.write("\n".join(out))
    say("\n".join(out))


def restore():
    http_listener("All")


def clean():
    f = facts()
    for kind, key in (("deployments", "deployment"), ("components", "component"), ("applications", "application"),
                      ("environments", "environment"), ("projects", "project")):
        if f.get(key):
            st, b, _ = http("DELETE", "%s/v1/%s/%s" % (API, kind, f[key]), token=token())
            say("delete", kind, f[key], st)
            time.sleep(5)


STAGES = {"deploy": deploy, "before": before, "https": https, "after": after, "same": same, "restore": restore, "clean": clean}
for s in sys.argv[2:]:
    say("== stage", s)
    STAGES[s]()
