"""Spec 034 T012, the live check: identity over HTTPS.

    python -I t012-live.py WORKDIR STAGE...

Stages, in order:
- before: with T011's serendipd (identity NotSupported): the issuer
  ThunderID serves, the chart's publicUrl, the route's hostname, the
  CONSOLE and serendip clients' redirect URIs, and two sign-ins under the
  install's issuer through a port-forward: token A, and a refresh token R
  (kept in WORKDIR only).
- switch: once T012's serendipd runs (started by hand), the identity step
  until it's ready, the phases it reported and how long it took; then the
  same facts as before, and serendipd's log.
- tokens: token A at serendipd (refused), a new token B (signed in through
  https://identity.t034.test, the gateway's 443) at serendipd (taken), R at
  ThunderID's token endpoint (T004 left this direction open), and the
  directory's answer (live, from ThunderID).
- console: the console signs in through https://t034.test with no manual
  step, as a browser does: /auth/login over TLS, ThunderID's sign-in at
  https://identity.t034.test, the callback over TLS, then /v1/session with
  the __Host- cookie.
- off: the setting back to localhost; the identity step until ready; the
  same facts, token B refused, a sign-in through port 80 (open again), and
  the directory.
- on: the setting at t034.test again (as the bed was), until ready; the
  console's sign-in and the directory again.
- restart: after serendipd was restarted by hand with the setting on: the
  chart's revision is unchanged (no upgrade), and serendipd's log.

Tokens and passwords stay in WORKDIR or memory; evidence holds claims (iss,
aud), statuses and URIs only.
"""
import base64, hashlib, importlib.util, json, os, re, secrets, socket, ssl, subprocess, sys, time
import http.cookiejar as cookiejar, urllib.error, urllib.parse, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("t011", os.path.join(HERE, "t011-live.py"))
argv, sys.argv = sys.argv, [sys.argv[0], sys.argv[1]]  # only the helpers load
t011 = importlib.util.module_from_spec(spec)
spec.loader.exec_module(t011)
sys.argv = argv
t010, t002 = t011.t010, t011.t002
say, kubectl, until, http = t002.say, t002.kubectl, t002.until, t002.http
STATE, KC, API, WORK = t002.STATE, t002.KC, t002.API, t002.WORK
DOMAIN = "t034.test"
INSTALL = "http://identity.localhost:30080"
NEW = "https://identity." + DOMAIN
PF_PORT = 18091

# t034.test and *.t034.test -> 127.0.0.1: the host's 443 -> node 30443 -> the gateway's 443.
_gai = socket.getaddrinfo
socket.getaddrinfo = lambda host, *a, **k: _gai("127.0.0.1" if isinstance(host, str) and (host == DOMAIN or host.endswith("." + DOMAIN)) else host, *a, **k)


def write(name, title, obj):
    path = os.path.join(HERE, "t012-" + name)
    with open(path, "a", encoding="utf-8", newline="\n") as f:
        f.write("# ---- %s (%s)\n%s\n\n" % (title, time.strftime("%Y-%m-%d %H:%M:%S"), obj if isinstance(obj, str) else json.dumps(obj, indent=1)))
    say("wrote", path, "-", title)


def claims(tok):
    p = tok.split(".")[1]
    c = json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))
    return {k: c.get(k) for k in ("iss", "aud", "client_id")}


def keep(name, value=None):
    path = os.path.join(WORK, name)
    if value is not None:
        open(path, "w").write(value)
    return open(path).read().strip()


def password():
    return open(os.path.join(STATE, "admin-password.txt")).read().strip()


class PortForward:
    """kubectl port-forward to ThunderID's Service (management and sign-in, whatever the routes)."""

    def __enter__(self):
        self.p = subprocess.Popen(["kubectl", "--kubeconfig", KC, "port-forward", "-n", "serendip-identity", "svc/thunderid-service", "%d:8090" % PF_PORT],
                                  stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        until("the port-forward", lambda: "Forwarding" in (self.p.stdout.readline() or ""), 30, 0)
        return "http://127.0.0.1:%d" % PF_PORT

    def __exit__(self, *a):
        self.p.terminate()


def mgmt_token(base, issuer):
    """As clients.go's managementToken: the CONSOLE client, redirect <issuer>/console."""
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = issuer + "/console"
    q = {"response_type": "code", "client_id": "CONSOLE", "redirect_uri": redirect, "scope": "openid system", "resource": "https://localhost:8090/mcp",
         "state": "s", "code_challenge": challenge, "code_challenge_method": "S256"}
    st, _, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    if "executionId" not in loc:
        return None
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                       "inputs": {"username": "admin", "password": password()}})
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(cb["redirect_uri"]).query)["code"][0]
    _, tok, _ = http("POST", base + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "CONSOLE", "code": code, "redirect_uri": redirect,
                                                      "code_verifier": verifier, "resource": "https://localhost:8090/mcp"}, form=True)
    return (tok or {}).get("access_token")


def sign_in_keeping_refresh(base):
    """A sign-in to the serendip client through base; answers the access and refresh tokens."""
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = "http://127.0.0.1:8250/callback"
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": redirect, "scope": "openid profile", "state": "s",
         "code_challenge": challenge, "code_challenge_method": "S256"}
    _, _, h = http("GET", base + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = http("POST", base + "/flow/execute", {"executionId": ex})
    _, done, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                       "inputs": {"username": "admin", "password": password()}})
    _, cb, _ = http("POST", base + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(cb["redirect_uri"]).query)["code"][0]
    _, tok, _ = http("POST", base + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "serendip", "code": code,
                                                      "redirect_uri": redirect, "code_verifier": verifier}, form=True)
    return tok["access_token"], tok.get("refresh_token")


def bearer():
    """A token serendipd takes now: signed in through a port-forward, whatever the routes; again after a 401."""
    def fresh():
        with PortForward() as base:
            tok, _ = sign_in_keeping_refresh(base)
        t002._TOKEN[:] = [tok]
        return tok
    if not t002._TOKEN:
        fresh()
    st, _, _ = http("GET", API + "/v1/platform/https", token=t002._TOKEN[0])
    if st == 401:
        fresh()
    return t002._TOKEN[0]


def https_status():
    bearer()
    return t010.https_status()


def facts(issuer_for_mgmt):
    """What ThunderID serves and has, and where its route points."""
    out = {}
    raw = kubectl("get", "--raw", "/api/v1/namespaces/serendip-identity/services/thunderid-service:8090/proxy/.well-known/openid-configuration")
    out["discovery issuer (through the API server)"] = json.loads(raw)["issuer"]
    vals = json.loads(subprocess.run(["helm", "--kubeconfig", KC, "-n", "serendip-identity", "get", "values", "thunderid", "-o", "json"],
                                     capture_output=True, text=True, check=True).stdout)
    out["chart publicUrl"] = vals["configuration"]["server"]["publicUrl"]
    hist = json.loads(subprocess.run(["helm", "--kubeconfig", KC, "-n", "serendip-identity", "history", "thunderid", "-o", "json"],
                                     capture_output=True, text=True, check=True).stdout)
    out["chart revision"] = hist[-1]["revision"]
    out["route hostnames"] = json.loads(kubectl("get", "httproute", "-n", "serendip-identity", "serendip-identity", "-o", "jsonpath={.spec.hostnames}"))
    with PortForward() as base:
        tok = mgmt_token(base, issuer_for_mgmt)
        out["management sign-in with %s/console" % issuer_for_mgmt] = "ok" if tok else "refused"
        if tok:
            st, apps, _ = http("GET", base + "/applications", token=tok)
            for a in apps.get("applications", []):
                st, doc, _ = http("GET", base + "/applications/" + a["id"], token=tok)
                cfg = doc["inboundAuthConfig"][0]["config"]
                if cfg["clientId"] in ("CONSOLE", "serendip"):
                    out["%s client" % cfg["clientId"]] = {"redirectUris": cfg.get("redirectUris"), "postLogoutRedirectUris": cfg.get("postLogoutRedirectUris")}
    return out


def log_lines(since):
    lines = open(os.path.join(STATE, "serendipd.log"), encoding="utf-8", errors="replace").read().splitlines()
    pat = re.compile(r"thunderid|identity|console login|sign-in|issuer", re.I)
    return [l for l in lines if l[:19] >= since and pat.search(l)][-25:]


def identity_settled(want_issuer, generation=None):
    """The status once IdentityReady is True with sign-in at want_issuer; records the reasons seen on the way."""
    seen = []

    def check():
        s = https_status()
        s["status.issuer"] = t002.api("GET", "/v1/platform/https")["status"].get("issuer")
        c = s["conditions"].get("IdentityReady", "")
        if not seen or seen[-1][1] != c:
            seen.append((round(time.time() - t0, 1), c))
            say("IdentityReady:", c)
        if generation is not None and s["observedGeneration"] != generation:
            return None
        return s if c.startswith("True") and s["status.issuer"] == want_issuer else None
    t0 = time.time()
    s = until("IdentityReady at " + want_issuer, check, 600, 3)
    return s, seen, round(time.time() - t0, 1)


def directory(tok):
    st, b, _ = http("GET", API + "/v1/authorization/directory?type=person&q=admin", token=tok)
    return {"status": st, "source": (b or {}).get("source"), "items": [i.get("displayName") or i.get("id") for i in (b or {}).get("items", [])][:5]}


# ---- a browser over TLS

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a, **k):
        return None


def browser():
    ctx = ssl.create_default_context(cadata=t011.ca_pem())
    jar = cookiejar.CookieJar()
    opener = urllib.request.build_opener(NoRedirect, urllib.request.HTTPSHandler(context=ctx), urllib.request.HTTPCookieProcessor(jar))
    return opener, jar


def fetch(opener, method, url, body=None, headers=None):
    data = None
    hdrs = dict(headers or {})
    if body is not None:
        data = json.dumps(body).encode()
        hdrs["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, method=method, headers=hdrs)
    try:
        r = opener.open(req, timeout=30)
        st, raw, h = r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        st, raw, h = e.code, e.read(), e.headers
    try:
        b = json.loads(raw) if raw else None
    except ValueError:
        b = raw.decode(errors="replace")
    return st, b, h


def console_signin():
    """The console's sign-in through https://t034.test, step by step, as a browser."""
    opener, jar = browser()
    steps = {}
    st, _, h = fetch(opener, "GET", "https://%s/auth/login?return=/applications" % DOMAIN)
    authz = h.get("Location") or ""
    q = urllib.parse.parse_qs(urllib.parse.urlsplit(authz).query)
    steps["1. GET https://t034.test/auth/login"] = {"status": st, "to": urllib.parse.urlsplit(authz)._replace(query="").geturl(),
                                                    "redirect_uri": (q.get("redirect_uri") or [None])[0],
                                                    "cookies": sorted(c.name for c in jar)}
    if st != 302 or not authz.startswith(NEW + "/oauth2/authorize"):
        return steps, False
    st, _, h = fetch(opener, "GET", authz)
    gate = h.get("Location") or ""
    gq = urllib.parse.parse_qs(urllib.parse.urlsplit(gate).query)
    steps["2. GET the authorize URL"] = {"status": st, "to": urllib.parse.urlsplit(gate)._replace(query="").geturl()}
    if "executionId" not in gq:
        return steps, False
    ex, auth = gq["executionId"][0], gq["authId"][0]
    _, step, _ = fetch(opener, "POST", NEW + "/flow/execute", {"executionId": ex})
    st, done, _ = fetch(opener, "POST", NEW + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"),
                                                                 "action": "action_001", "inputs": {"username": "admin", "password": password()}})
    steps["3. POST https://identity.t034.test/flow/execute (credentials)"] = {"status": st, "flowStatus": (done or {}).get("flowStatus")}
    st, cb, _ = fetch(opener, "POST", NEW + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    back = (cb or {}).get("redirect_uri") or ""
    steps["4. POST https://identity.t034.test/oauth2/auth/callback"] = {"status": st, "back to": urllib.parse.urlsplit(back)._replace(query="").geturl()}
    if not back.startswith("https://%s/auth/callback" % DOMAIN):
        return steps, False
    st, _, h = fetch(opener, "GET", back)
    steps["5. GET the callback over TLS"] = {"status": st, "to": h.get("Location"), "cookies": sorted(c.name for c in jar)}
    st, b, h = fetch(opener, "GET", "https://%s/v1/session" % DOMAIN, headers={"X-Serendip-Csrf": "1"})
    steps["6. GET https://t034.test/v1/session"] = {"status": st, "actor": (b or {}).get("actor") if isinstance(b, dict) else None,
                                                    "method": (b or {}).get("method") if isinstance(b, dict) else None,
                                                    "hsts": h.get("Strict-Transport-Security")}
    ok = st == 200 and (b or {}).get("method") == "session" and "__Host-serendip_session" in [c.name for c in jar]
    return steps, ok


# ---- stages

def before():
    s = https_status()
    write("status.txt", "before: the setting's status with T011's serendipd", s)
    write("facts.txt", "before: ThunderID, its route and its clients", facts(INSTALL))
    with PortForward() as base:
        a, _ = sign_in_keeping_refresh(base)
        _, r = sign_in_keeping_refresh(base)
    keep("token-a", a)
    keep("refresh-r", r or "")
    st, _, _ = http("GET", API + "/v1/platform/https", token=a)
    write("tokens.txt", "before: token A and refresh token R, signed in under the install's issuer", {
        "token A": claims(a), "serendipd with token A": st, "refresh token R": bool(r)})


def switch():
    since = time.strftime("%Y/%m/%d %H:%M:%S")
    s, seen, took = identity_settled(NEW)
    write("status.txt", "switch: the setting's status once IdentityReady is True (%.0f s after the stage started)" % took, s)
    write("status.txt", "switch: IdentityReady as seen on the way (s since the stage started, condition)", seen)
    write("facts.txt", "switch: ThunderID, its route and its clients", facts(NEW))
    keep("switch-since", since)


def tokens():
    st, b, _ = fetch(browser()[0], "GET", NEW + "/.well-known/openid-configuration")
    write("facts.txt", "switch: discovery over https through the gateway", {"status": st, "issuer": (b or {}).get("issuer"),
                                                                            "authorization_endpoint": (b or {}).get("authorization_endpoint")})
    write("log.txt", "switch: serendipd's log", "\n".join(log_lines(keep("switch-since") if os.path.exists(os.path.join(WORK, "switch-since")) else "2026/12/25 10:36:00")))

    a, r = keep("token-a"), keep("refresh-r")
    out = {}
    st, b, _ = http("GET", API + "/v1/platform/https", token=a)
    out["serendipd with token A (%s)" % claims(a)["iss"]] = {"status": st, "detail": (b or {}).get("detail") if isinstance(b, dict) else None}
    opener, _ = browser()
    tok_b, _ = sign_in_keeping_refresh_over(opener)
    keep("token-b", tok_b)
    st, _, _ = http("GET", API + "/v1/platform/https", token=tok_b)
    out["serendipd with token B (%s), signed in through https://identity.t034.test" % claims(tok_b)["iss"]] = st
    if r:
        data = urllib.parse.urlencode({"grant_type": "refresh_token", "client_id": "serendip", "refresh_token": r}).encode()
        req = urllib.request.Request(NEW + "/oauth2/token", data=data, method="POST", headers={"Content-Type": "application/x-www-form-urlencoded"})
        try:
            resp = opener.open(req, timeout=30)
            st, body = resp.status, json.loads(resp.read())
        except urllib.error.HTTPError as e:
            st, body = e.code, json.loads(e.read() or b"{}")
        out["refresh token R (minted under the install's issuer) at https://identity.t034.test/oauth2/token"] = (
            {"status": st, "new access token": claims(body["access_token"])} if st == 200 and body.get("access_token") else {"status": st, "error": body.get("error")})
    out["the directory with token B"] = directory(tok_b)
    write("tokens.txt", "after the switch: old and new tokens, and the directory", out)
    bad = []
    if out["serendipd with token A (%s)" % INSTALL]["status"] != 401:
        bad.append("token A was taken")
    if out["the directory with token B"]["source"] != "live":
        bad.append("the directory isn't live")
    if bad:
        raise SystemExit("tokens: " + ", ".join(bad))


def sign_in_keeping_refresh_over(opener):
    """sign_in_keeping_refresh through https://identity.t034.test."""
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    redirect = "http://127.0.0.1:8250/callback"
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": redirect, "scope": "openid profile", "state": "s",
         "code_challenge": challenge, "code_challenge_method": "S256"}
    _, _, h = fetch(opener, "GET", NEW + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    ex, auth = loc["executionId"][0], loc["authId"][0]
    _, step, _ = fetch(opener, "POST", NEW + "/flow/execute", {"executionId": ex})
    _, done, _ = fetch(opener, "POST", NEW + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001",
                                                                "inputs": {"username": "admin", "password": password()}})
    _, cb, _ = fetch(opener, "POST", NEW + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": auth})
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(cb["redirect_uri"]).query)["code"][0]
    data = urllib.parse.urlencode({"grant_type": "authorization_code", "client_id": "serendip", "code": code, "redirect_uri": redirect,
                                   "code_verifier": verifier}).encode()
    req = urllib.request.Request(NEW + "/oauth2/token", data=data, method="POST", headers={"Content-Type": "application/x-www-form-urlencoded"})
    tok = json.loads(opener.open(req, timeout=30).read())
    return tok["access_token"], tok.get("refresh_token")


def console():
    steps, ok = console_signin()
    write("console.txt", "the console's sign-in through https://t034.test, as a browser (%s)" % ("signed in" if ok else "FAILED"), steps)
    if not ok:
        raise SystemExit("the console didn't sign in through https://t034.test")


def off():
    # T012_SINCE: when the change was stored, if this stage is run again.
    since = os.environ.get("T012_SINCE") or time.strftime("%Y/%m/%d %H:%M:%S")
    bearer()
    st = t002.api("PUT", "/v1/platform/https", {"domainSource": "localhost"})
    say("stored localhost, generation", st["generation"])
    s, seen, took = identity_settled(INSTALL, st["generation"])
    write("status.txt", "off: the setting's status once IdentityReady is True at the install's issuer (%.0f s)" % took, s)
    write("status.txt", "off: IdentityReady as seen on the way", seen)
    write("facts.txt", "off: ThunderID, its route and its clients", facts(INSTALL))
    out = {}
    tok_b = keep("token-b")
    st, _, _ = http("GET", API + "/v1/platform/https", token=tok_b)
    out["serendipd with token B (%s)" % claims(tok_b)["iss"]] = st

    def port80():
        t, why = t002.sign_in(t002.IDP, "admin", password())
        return t
    tok_c = until("a sign-in through port 80", port80, 180, 5)
    st, _, _ = http("GET", API + "/v1/platform/https", token=tok_c)
    out["serendipd with token C (%s), signed in through http://identity.localhost (port 80)" % claims(tok_c)["iss"]] = st
    out["the directory with token C"] = directory(tok_c)
    write("tokens.txt", "off: tokens and the directory", out)
    write("log.txt", "off: serendipd's log", "\n".join(log_lines(since)))
    if out["the directory with token C"]["source"] != "live":
        raise SystemExit("off: the directory isn't live")


def on():
    since = time.strftime("%Y/%m/%d %H:%M:%S")
    bearer()
    st = t002.api("PUT", "/v1/platform/https", {"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "internalCA"})
    say("stored t034.test, generation", st["generation"])
    s, seen, took = identity_settled(NEW, st["generation"])
    write("status.txt", "on again: the setting's status once IdentityReady is True (%.0f s)" % took, s)
    write("status.txt", "on again: IdentityReady as seen on the way", seen)
    write("facts.txt", "on again: ThunderID, its route and its clients", facts(NEW))
    steps, ok = console_signin()
    write("console.txt", "on again: the console's sign-in through https://t034.test (%s)" % ("signed in" if ok else "FAILED"), steps)
    write("tokens.txt", "on again: the directory", {"the directory": directory(bearer())})
    write("log.txt", "on again: serendipd's log", "\n".join(log_lines(since)))
    if not ok:
        raise SystemExit("on: the console didn't sign in")


def pod():
    """ThunderID's pod: it restarts when the chart's publicUrl changes (a config checksum, T004)."""
    p = json.loads(kubectl("get", "pods", "-n", "serendip-identity", "-l", "app.kubernetes.io/name=thunderid", "-o", "json"))["items"]
    return [{"name": i["metadata"]["name"], "uid": i["metadata"]["uid"], "started": i["status"].get("startTime")} for i in p]


def prerestart():
    keep("pod-before", json.dumps(pod()))
    keep("restarted-at", time.strftime("%Y/%m/%d %H:%M:%S"))
    say("kept the pod; restart serendipd now")


def restart():
    s, seen, took = identity_settled(NEW)
    before, after = json.loads(keep("pod-before")), pod()
    write("facts.txt", "after a restart with the setting on: ThunderID's pod before and after (the same one: no new publicUrl)", {
        "before": before, "after": after, "same pod": before == after})
    write("facts.txt", "after a restart with the setting on: ThunderID, its route and its clients", facts(NEW))
    since = keep("restarted-at")  # written by hand before the restart: "YYYY/MM/DD HH:MM:SS"
    write("log.txt", "after a restart: serendipd's log since it started", "\n".join(log_lines(since)))
    steps, ok = console_signin()
    write("console.txt", "after a restart: the console's sign-in through https://t034.test (%s)" % ("signed in" if ok else "FAILED"), steps)


STAGES = {"prerestart": prerestart, "before": before, "switch": switch, "tokens": tokens, "console": console, "off": off, "on": on, "restart": restart}

if __name__ == "__main__":
    for stage in sys.argv[2:]:
        say("== stage", stage)
        STAGES[stage]()
