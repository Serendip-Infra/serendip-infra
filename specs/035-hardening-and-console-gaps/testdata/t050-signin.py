"""Spec 035 T050: ThunderID on the dev cluster, before and after its upgrade.

    python t050-signin.py before|after|again STATE

STATE is a file outside the repo; `before` keeps its tokens there for `after` (deleted by `after`).
The administrator's password is read from the cluster's Secret, and nothing secret is printed.
"""
import base64, hashlib, json, os, secrets, subprocess, sys, urllib.error, urllib.parse, urllib.request
B, API, FAILED = "http://identity.localhost:30080", "http://localhost:8088", []


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a):
        return None


def http(method, url, body=None, form=False, token=None):
    # *.localhost is this machine: Windows' resolver doesn't know it, a browser does.
    u = urllib.parse.urlsplit(url)
    h = {"Host": u.netloc}
    if body is not None:
        h["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
        body = (urllib.parse.urlencode(body) if form else json.dumps(body)).encode()
    if token:
        h["Authorization"] = "Bearer " + token
    r = urllib.request.Request("http://127.0.0.1:%d%s?%s" % (u.port, u.path, u.query), body, h, method=method)
    try:
        a = urllib.request.build_opener(NoRedirect).open(r, timeout=20)
    except urllib.error.HTTPError as e:
        a = e
    raw = a.read()
    try:
        return a.status, json.loads(raw), a.headers
    except ValueError:
        return a.status, None, a.headers


def check(what, ok, more=""):
    print("PASS" if ok else "FAIL", what, more)
    FAILED.extend([] if ok else [what])


def sign_in():
    pw = base64.b64decode(subprocess.check_output(["kubectl", "get", "secret", "-n", "serendip-identity", "serendip-identity-admin", "-o", "jsonpath={.data.password}"])).decode()
    v, cb = secrets.token_urlsafe(48), "http://127.0.0.1:8250/callback"
    q = {"response_type": "code", "client_id": "serendip", "redirect_uri": cb, "scope": "openid profile", "state": "s", "code_challenge_method": "S256",
         "code_challenge": base64.urlsafe_b64encode(hashlib.sha256(v.encode()).digest()).rstrip(b"=").decode()}
    st, _, h = http("GET", B + "/oauth2/authorize?" + urllib.parse.urlencode(q))
    loc = urllib.parse.parse_qs(urllib.parse.urlsplit(h.get("Location") or "").query)
    ex = loc["executionId"][0]
    _, step, _ = http("POST", B + "/flow/execute", {"executionId": ex})
    _, done, _ = http("POST", B + "/flow/execute", {"executionId": ex, "challengeToken": step.get("challengeToken"), "action": "action_001", "inputs": {"username": "admin", "password": pw}})
    _, back, _ = http("POST", B + "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": loc["authId"][0]})
    code = urllib.parse.parse_qs(urllib.parse.urlsplit(back["redirect_uri"]).query)["code"][0]
    return http("POST", B + "/oauth2/token", {"grant_type": "authorization_code", "client_id": "serendip", "code": code, "redirect_uri": cb, "code_verifier": v}, form=True)[1]


def refresh(t):
    return http("POST", B + "/oauth2/token", {"grant_type": "refresh_token", "client_id": "serendip", "refresh_token": t["refresh_token"]}, form=True)


def works(token):
    return http("GET", API + "/v1/projects", token=token)[0] == 200


def claims(token):
    p = token.split(".")[1]
    return json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))


stage, state = sys.argv[1:3]
kids = sorted(k["kid"] for k in http("GET", B + "/oauth2/jwks")[1]["keys"])
if stage == "after":
    old = json.load(open(state))
    check("the signing keys are the same", kids == old["kids"])
    check("a token from before the upgrade still works", works(old["access_token"]))
    st, r, _ = refresh(old)
    check("a session from before the upgrade refreshes", st == 200 and works(r["access_token"]), st)
    os.remove(state)
t = sign_in()
c = claims(t["access_token"])
check("sign in with a password", works(t["access_token"]))
check("the token says who it is", c["sub"] == "01900000-0000-7000-8000-000000000030" and c["username"] == "admin" and "Administrators" in c["groups"], sorted(c))
st, r, _ = refresh(t)
check("the session refreshes", st == 200 and works(r["access_token"]), st)
st, x, _ = http("POST", B + "/oauth2/token", {"grant_type": "urn:ietf:params:oauth:grant-type:token-exchange", "client_id": "serendip-mcp", "subject_token": r["access_token"],
                                            "subject_token_type": "urn:ietf:params:oauth:token-type:access_token"}, form=True)
check("an assistant's token by exchange", st == 200 and claims(x["access_token"])["client_id"] == "serendip-mcp", st)
for kind in "RECOVERY", "REGISTRATION":
    st, b, _ = http("POST", B + "/flow/execute", {"applicationId": "01900000-0000-7000-8000-0000000005e1", "flowType": kind})
    check("%s is refused" % kind.lower(), st >= 400 and "not allowed" in json.dumps(b), (b or {}).get("code"))
for path in "/console", "/users", "/design/themes", "/oauth2/introspect":
    check("%s isn't served to browsers" % path, http("GET", B + path)[0] == 404)
if stage == "before":
    json.dump(dict(refresh(r)[1], kids=kids), open(state, "w"))
print("failures:", FAILED or "none")
sys.exit(bool(FAILED))
