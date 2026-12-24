"""Spec 034 T004, the spike: ThunderID's issuer over HTTPS.

    python -I t004-spike.py WORKDIR STAGE...

Stages, in order: before switch after verifier restore
- before: discovery on the old issuer (http://identity.localhost:30080,
  reached on host port 80), a sign-in (token A, kept in WORKDIR only), the
  CONSOLE client's redirect URIs, and serendipd taking token A.
- switch: by hand, an HTTPRoute `t004-identity` for identity.t034.test on
  the gateway's `https` listener, and `helm upgrade --reuse-values` with
  only configuration.server.publicUrl changed; the rendered config after.
- after: discovery and the sign-in page's redirect over HTTPS through Envoy,
  a sign-in there (token B), each token at ThunderID's userinfo and token
  exchange, the management sign-in with the new redirect, and serendipd
  (still expecting the old issuer) with each token.
- verifier: after serendipd was restarted (by hand, a background task) with
  SERENDIP_IDENTITY_ISSUER set to the https issuer: each token again (plan
  decision 10's switch).
- restore: after serendipd was restarted without it: the hand route deleted.

Tokens and passwords stay in WORKDIR or memory; the evidence holds claims
(iss, aud, client_id) and status codes only. Reuses t002-spike.py's helpers.
"""
import base64, json, os, socket, ssl, subprocess, sys, time, urllib.parse, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
_src = open(os.path.join(HERE, "t002-spike.py"), encoding="utf-8").read()
exec(compile(_src[:_src.index("# --- records")], "t002-spike.py", "exec"))

OLD = "http://identity.localhost:30080"      # what tokens carried until now
OLD_REACH = "http://identity.localhost"      # the same route, through host port 80
NEW = "https://identity.t034.test"
CHART = "oci://ghcr.io/thunder-id/helm-charts/thunderid"
OUT = os.path.join(HERE, "t004-evidence.txt")

# *.t034.test -> 127.0.0.1 (host 443 -> node 30443 -> the gateway's 443); the test CA is trusted.
_gai = socket.getaddrinfo
socket.getaddrinfo = lambda host, *a, **k: _gai("127.0.0.1" if isinstance(host, str) and host.endswith(".t034.test") else host, *a, **k)
CA = os.path.join(WORK, "t034-ca.crt")
if not os.path.exists(CA):
    with open(CA, "w", newline="\n") as f:
        f.write(base64.b64decode(json.loads(subprocess.run(["kubectl", "--kubeconfig", KC, "get", "secret", "-n", "kgateway-system", "t034-ca", "-o", "json"],
                                                           capture_output=True, text=True, check=True).stdout)["data"]["ca.crt"]).decode())
OPENER = urllib.request.build_opener(NoRedirect, urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=CA)))


def ev(title, obj):
    with open(OUT, "a", encoding="utf-8", newline="\n") as f:
        f.write("# ---- %s (%s)\n%s\n\n" % (title, time.strftime("%Y-%m-%d %H:%M:%S"), obj if isinstance(obj, str) else json.dumps(obj, indent=1)))
    say("evidence:", title)


def claims(tok):
    p = tok.split(".")[1]
    c = json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))
    return {k: c.get(k) for k in ("iss", "aud", "client_id", "sub", "exp")}


def keep(name, tok=None):
    path = os.path.join(WORK, name + ".token")
    if tok:
        open(path, "w").write(tok)
    return open(path).read().strip()


def admin_password():
    return open(os.path.join(STATE, "admin-password.txt")).read().strip()


def discovery(base):
    st, d, _ = http("GET", base + "/.well-known/openid-configuration")
    if st != 200 or not isinstance(d, dict):
        return {"status": st, "body": str(d)[:300]}
    return {"status": st, **{k: d.get(k) for k in ("issuer", "authorization_endpoint", "token_endpoint", "jwks_uri", "userinfo_endpoint", "end_session_endpoint")}}


def authorize_location(base):
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": "http://127.0.0.1:8250/callback", "scope": "openid",
         "state": "s", "code_challenge": "x" * 43, "code_challenge_method": "S256"}
    st, _, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = h.get("Location") or ""
    u = urllib.parse.urlsplit(loc)
    return {"status": st, "location": urllib.parse.urlunsplit(u._replace(query="…" if u.query else ""))}


def serendipd_with(tok):
    st, b, _ = http("GET", API + "/v1/authorization/roleAssignments", token=tok)
    return {"status": st, "detail": (b.get("detail") or b.get("title")) if isinstance(b, dict) and st >= 300 else "ok"}


def userinfo(base, tok):
    st, b, _ = http("GET", base + "/oauth2/userinfo", token=tok)
    return {"status": st, "body": b if st >= 300 else sorted(b) if isinstance(b, dict) else str(b)[:200]}


def exchange(base, tok):
    st, b, _ = http("POST", base + "/oauth2/token", {"grant_type": "urn:ietf:params:oauth:grant-type:token-exchange", "client_id": "serendip-mcp",
                                                     "subject_token": tok, "subject_token_type": "urn:ietf:params:oauth:token-type:access_token"}, form=True)
    if st == 200 and isinstance(b, dict) and b.get("access_token"):
        return {"status": st, "exchanged": claims(b["access_token"])}
    return {"status": st, "body": b}


class PortForward:
    """kubectl port-forward to ThunderID's Service (the management API answers only there)."""

    def __enter__(self):
        self.p = subprocess.Popen(["kubectl", "--kubeconfig", KC, "port-forward", "-n", "serendip-identity", "svc/thunderid-service", "18090:8090"],
                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        self.p.stdout.readline()
        time.sleep(1)
        return "http://127.0.0.1:18090"

    def __exit__(self, *a):
        self.p.terminate()


def mgmt_token(base, issuer):
    """As clients.go's managementToken: CONSOLE, scope "openid system", resource https://localhost:8090/mcp, redirect <issuer>/console."""
    import hashlib, secrets as _s
    pw = base64.b64decode(kjson("get", "secret", "-n", "serendip-identity", "serendip-identity-admin")["data"]["password"]).decode()
    verifier = _s.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = issuer + "/console"
    q = {"response_type": "code", "client_id": "CONSOLE", "redirect_uri": redirect, "scope": "openid system", "resource": "https://localhost:8090/mcp",
         "state": "s", "code_challenge": challenge, "code_challenge_method": "S256"}
    st, b, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    if "executionId" not in loc:
        return None, {"redirect_uri": redirect, "authorize": st, "location": urllib.parse.urlsplit(h.get("Location") or "")._replace(query="").geturl(),
                      "error": loc.get("error"), "error_description": loc.get("error_description"), "body": str(b)[:300]}
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    st, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                        "inputs": {"username": "admin", "password": pw}})
    if not isinstance(done, dict) or not done.get("assertion"):
        return None, {"redirect_uri": redirect, "credentials": st}
    st, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    if not isinstance(cb, dict) or "redirect_uri" not in cb:
        return None, {"redirect_uri": redirect, "callback": st, "body": str(cb)[:300]}
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(cb["redirect_uri"]).query)["code"][0]
    st, tok, _ = http("POST", base + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "CONSOLE", "code": code, "redirect_uri": redirect,
                                                       "code_verifier": verifier, "resource": "https://localhost:8090/mcp"}, form=True)
    return (tok or {}).get("access_token"), {"redirect_uri": redirect, "token": st}


def console_redirects(base, tok):
    st, apps, _ = http("GET", base + "/applications", token=tok)
    lst = apps.get("applications", apps) if isinstance(apps, dict) else apps
    out = {}
    for a in lst or []:
        st, doc, _ = http("GET", base + "/applications/" + a["id"], token=tok)
        cfg = ((doc.get("inboundAuthConfig") or [{}])[0].get("config") or {}) if isinstance(doc, dict) else {}
        out[doc.get("name") if isinstance(doc, dict) else a["id"]] = {"clientId": cfg.get("clientId"), "redirectUris": cfg.get("redirectUris")}
    return out


def refresh_token_at(base):
    """sign_in's steps, keeping the refresh token too (scope adds offline_access only if ThunderID needs it)."""
    import hashlib, re as _re, secrets as _s
    verifier = _s.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = "http://127.0.0.1:8250/callback"
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": redirect, "scope": "openid profile", "state": "s",
         "code_challenge": challenge, "code_challenge_method": "S256"}
    _, _, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                       "inputs": {"username": "admin", "password": admin_password()}})
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(cb["redirect_uri"]).query)["code"][0]
    st, tok, _ = http("POST", base + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "serendip", "code": code,
                                                       "redirect_uri": redirect, "code_verifier": verifier}, form=True)
    return tok.get("refresh_token"), claims(tok["access_token"])


def refresh(base, rt):
    st, b, _ = http("POST", base + "/oauth2/token", {"grant_type": "refresh_token", "client_id": "serendip", "refresh_token": rt}, form=True)
    if st == 200 and isinstance(b, dict) and b.get("access_token"):
        return {"status": st, "new access token": claims(b["access_token"]), "new refresh token": bool(b.get("refresh_token"))}
    return {"status": st, "body": b}


def sign_in_as_admin(base):
    t, why = sign_in(base, "admin", admin_password())
    if not t:
        raise SystemExit("sign-in at %s failed: %s" % (base, why))
    return t


# --- stages ------------------------------------------------------------------
def before():
    ev("before: discovery at the old issuer (reached through host port 80)", discovery(OLD_REACH))
    ev("before: authorize's redirect to the sign-in page", authorize_location(OLD_REACH))
    a = keep("A", sign_in_as_admin(OLD_REACH))
    ev("before: token A's claims (signed in at the old issuer)", claims(a))
    ev("before: serendipd with token A", serendipd_with(a))
    with PortForward() as pf:
        tok, how = mgmt_token(pf, OLD)
        ev("before: management sign-in with redirect <old issuer>/console", how)
        if tok:
            ev("before: the clients' redirect URIs", console_redirects(pf, tok))


def switch():
    route = kjson("get", "httproute", "-n", "serendip-identity", "serendip-identity")
    doc = {"apiVersion": "gateway.networking.k8s.io/v1", "kind": "HTTPRoute",
           "metadata": {"name": "t004-identity", "namespace": "serendip-identity"},
           "spec": {"parentRefs": [{"name": "serendip-external", "namespace": "kgateway-system", "sectionName": "https"}],
                    "hostnames": ["identity.t034.test"], "rules": route["spec"]["rules"]}}
    with open(os.path.join(HERE, "t004-manifests.yaml"), "w", encoding="utf-8", newline="\n") as f:
        f.write("# ---- the hand route (serendip-identity's rules, the https listener, the new name)\n%s\n" % json.dumps(doc, indent=1))
        f.write("# ---- helm, only the public URL changed\n# helm upgrade thunderid %s --version 1.0.1 -n serendip-identity --reuse-values --set configuration.server.publicUrl=%s --wait\n" % (CHART, NEW))
    say(kubectl("apply", "--server-side", "--field-manager", "t034-spike", "-f", "-", stdin=json.dumps(doc)).strip())
    pod0 = kubectl("get", "pod", "-n", "serendip-identity", "-l", "app.kubernetes.io/name=thunderid", "-o", "jsonpath={.items[*].metadata.name}")
    r = subprocess.run(["helm", "--kubeconfig", KC, "upgrade", "thunderid", CHART, "--version", "1.0.1", "-n", "serendip-identity", "--reuse-values",
                        "--set", "configuration.server.publicUrl=" + NEW, "--wait", "--timeout", "5m"], capture_output=True, text=True)
    say("helm:", r.returncode, r.stdout.strip()[-400:], r.stderr.strip()[-400:])
    if r.returncode:
        raise SystemExit("helm upgrade failed")
    time.sleep(5)
    pod1 = kubectl("get", "pod", "-n", "serendip-identity", "-l", "app.kubernetes.io/name=thunderid", "-o", "jsonpath={.items[*].metadata.name}")
    restarted = pod0 != pod1
    if not restarted:
        say(kubectl("rollout", "restart", "-n", "serendip-identity", "deployment/thunderid-deployment").strip())
        say(kubectl("rollout", "status", "-n", "serendip-identity", "deployment/thunderid-deployment", "--timeout=180s").strip())
    cm = kjson("get", "cm", "-n", "serendip-identity", "thunderid-config-map")["data"]
    dep = cm["deployment.yaml"]
    pick = lambda s, key: s[s.index(key):s.index("\n\n", s.index(key))]
    gate = cm["gate-config.js"]
    console = cm["console-config.js"]
    ev("switch: what helm rendered (pod %s by the upgrade itself)" % ("restarted" if restarted else "NOT restarted; rollout restart done by hand"),
       "\n".join(["deployment.yaml:", pick(dep, "server:"), pick(dep, "gate_client:"), pick(dep, "jwt:"), pick(dep, "passkey:"),
                  "gate-config.js server: " + gate[gate.index("server:"):gate.index("};")].strip(),
                  "console-config.js: " + console[console.index("resource_identifier"):console.index("\n", console.index("resource_identifier"))].strip()]))


def after():
    until("ThunderID answers on the new name", lambda: discovery(NEW).get("status") == 200, 180, 3)
    ev("after: discovery over HTTPS through Envoy", discovery(NEW))
    ev("after: discovery at the old name (route serendip-identity, port 80)", discovery(OLD_REACH))
    ev("after: authorize's redirect to the sign-in page (its scheme)", authorize_location(NEW))
    st, body, h = http("GET", NEW + "/gate/signin")
    ev("after: the sign-in page over HTTPS", {"status": st, "content-type": h.get("Content-Type"), "csp": h.get("Content-Security-Policy"),
                                              "strict-transport-security": h.get("Strict-Transport-Security")})
    b = keep("B", sign_in_as_admin(NEW))
    ev("after: token B's claims (signed in through Envoy's HTTPS)", claims(b))
    a = keep("A")
    ev("after: ThunderID's userinfo with token A (old iss) / token B", {"A": userinfo(NEW, a), "B": userinfo(NEW, b)})
    ev("after: ThunderID's token exchange (serendip-mcp) of token A / token B", {"A": exchange(NEW, a), "B": exchange(NEW, b)})
    with PortForward() as pf:
        for issuer in (NEW, OLD):
            tok, how = mgmt_token(pf, issuer)
            ev("after: management sign-in with redirect <%s>/console" % issuer, how)
        if tok:
            ev("after: the clients' redirect URIs", console_redirects(pf, tok))
    ev("after: serendipd (still expecting %s) with token A / token B" % OLD, {"A": serendipd_with(a), "B": serendipd_with(b)})
    rt, c = refresh_token_at(NEW)
    keep("R", rt)
    ev("after: a sign-in under the https issuer that keeps its refresh token R (for restore's check)", {"refresh token": bool(rt), "access token": c})
    st, d, _ = http("GET", API + "/v1/authorization/directory?type=person&q=adm", token=a)
    ev("after: serendipd's directory search (its management token is cached up to an hour)", {"status": st, "body": d if st >= 300 else "ok, %d entries" % len(d.get("items", d) if isinstance(d, dict) else d)})


def serendipd_lines():
    """serendipd's identity lines since its last start (the restart is a background task in the session, not this script's)."""
    log = os.path.join(STATE, "serendipd.log")
    t0 = time.time()
    until("serendipd is ready, or 3 minutes", lambda: "all capabilities ready" in open(log, errors="replace").read() or time.time() - t0 > 180, 240, 5)
    text = open(log, errors="replace").read()
    return (["(no 'all capabilities ready' within 3 minutes)"] if "all capabilities ready" not in text else []) + \
        [l for l in text.splitlines() if "identity" in l.lower() or "console login" in l.lower() or "thunderid" in l.lower()][-15:]


def gateway_443():
    """serendipd's start re-applies GatewayParameters with port 80 only (forced); the spike's 443 goes back."""
    y = """apiVersion: gateway.kgateway.dev/v1alpha1
kind: GatewayParameters
metadata: {name: serendip-external, namespace: kgateway-system}
spec:
  kube:
    service:
      type: NodePort
      ports: [{port: 80, nodePort: 30080}, {port: 443, nodePort: 30443}]
"""
    say(kubectl("apply", "--server-side", "--force-conflicts", "--field-manager", "t034-spike", "-f", "-", stdin=y).strip())


def verifier():
    lines = serendipd_lines()
    gateway_443()
    ev("verifier: serendipd restarted with SERENDIP_IDENTITY_ISSUER=%s: its identity log lines" % NEW, "\n".join(lines))
    route = kjson("get", "httproute", "-n", "serendip-identity", "serendip-identity")
    ev("verifier: serendipd's own identity route now", {"hostnames": route["spec"]["hostnames"], "parentRefs": route["spec"]["parentRefs"]})
    until("ThunderID answers on the new name", lambda: discovery(NEW).get("status") == 200, 180, 3)
    a, b = keep("A"), keep("B")
    ev("verifier: serendipd with token A (old iss) / token B (https iss)", {"A": serendipd_with(a), "B": serendipd_with(b)})
    st, d, _ = http("GET", API + "/v1/authorization/directory?type=person&q=adm", token=b)
    ev("verifier: serendipd's directory search (a fresh management sign-in at <new issuer>/console)", {"status": st, "body": d if st >= 300 else "ok"})


def restore():
    lines = serendipd_lines()
    gateway_443()
    say(kubectl("delete", "httproute", "-n", "serendip-identity", "t004-identity", "--ignore-not-found").strip())
    ev("restore: serendipd back on the default issuer; the hand route deleted", "\n".join(lines))
    until("ThunderID answers on the old issuer", lambda: discovery(OLD_REACH).get("issuer") == OLD, 180, 3)
    ev("restore: discovery at the old issuer", discovery(OLD_REACH))
    ev("restore: refresh token R (from the https issuer) at the old issuer's token endpoint", refresh(OLD_REACH, keep("R")))


STAGES = {"before": before, "switch": switch, "after": after, "verifier": verifier, "restore": restore}
for s in sys.argv[2:]:
    say("== stage", s)
    STAGES[s]()
