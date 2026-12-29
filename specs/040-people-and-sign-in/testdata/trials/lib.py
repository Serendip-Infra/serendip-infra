"""Talks to a throwaway ThunderID 1.0.4 container on 127.0.0.1:18090. Its password is for that container only."""
import base64, hashlib, json, secrets, ssl, sys, urllib.parse as up, urllib.request as ur, urllib.error
CTX = ssl.create_default_context(); CTX.check_hostname = False; CTX.verify_mode = ssl.CERT_NONE
class NoRedir(ur.HTTPRedirectHandler):
    def redirect_request(self, *a, **k): return None
OP = ur.build_opener(ur.HTTPSHandler(context=CTX), NoRedir)
OU = "01900000-0000-7000-8000-000000000001"; PW = 'Trial#Admin040'; KEY = 't040-management-key-for-the-trial-only-0001'
RES = "https://localhost:8090/mcp"; REDIR = "https://localhost:8090/console"
class T:
    def __init__(s, new):
        s.new = new; s.base = "https://127.0.0.1:%d" % (18190 if new else 18090); s.tok = None
        s.ptype = "person" if new else "Person"
    def call(s, m, path, body=None, tok=True, form=False, hdr=None):
        h = dict(hdr or {}); data = None
        if body is not None:
            data = (up.urlencode(body) if form else json.dumps(body)).encode()
            h["Content-Type"] = "application/x-www-form-urlencoded" if form else "application/json"
        if tok and s.tok: h["Authorization"] = "Bearer " + (s.tok if tok is True else tok)
        try: r = OP.open(ur.Request(s.base + path, data=data, method=m, headers=h), timeout=20)
        except urllib.error.HTTPError as e: r = e
        raw = r.read().decode(errors="replace")
        try: j = json.loads(raw) if raw else {}
        except ValueError: j = raw
        return r.status, j, r.headers
    def must(s, m, path, body=None, **k):
        c, j, _ = s.call(m, path, body, **k)
        if c >= 300: raise SystemExit("FAILED %s %s -> %s %s" % (m, path, c, json.dumps(j)[:900]))
        return j
    def login(s, client="CONSOLE"):
        if s.new:
            client = "TRIAL_ADMIN"
            y = json.dumps({"resource_type": "application", "id": "01900000-0000-7000-8000-0000000009aa", "name": "Trial admin", "type": "browser", "ouId": OU,
                "authFlowId": "01900000-0000-7000-8000-000000000061", "signOutFlowId": "01900000-0000-7000-8000-00000000006a", "allowedUserTypes": ["person"],
                "inboundAuthConfig": [{"type": "oauth2", "config": {"clientId": client, "redirectUris": [REDIR], "grantTypes": ["authorization_code"], "responseTypes": ["code"],
                "pkceRequired": True, "tokenEndpointAuthMethod": "none", "publicClient": True}}]})
            c, j, _ = s.call("POST", "/import/managed", {"content": y, "variables": {}, "options": {"target": "runtime"}}, tok=False, hdr={"API-Key": KEY})
            if '"failed": 0' not in json.dumps(j): print("import:", c, json.dumps(j)[:700])
        v = secrets.token_urlsafe(48); ch = base64.urlsafe_b64encode(hashlib.sha256(v.encode()).digest()).rstrip(b"=").decode()
        q = up.urlencode({"response_type": "code", "client_id": client, "redirect_uri": REDIR, "scope": "system", "resource": RES, "state": "x", "code_challenge": ch, "code_challenge_method": "S256"})
        c, j, h = s.call("GET", "/oauth2/authorize?" + q, tok=False); loc = up.parse_qs(up.urlparse(h["Location"]).query)
        if "executionId" not in loc: raise SystemExit("authorize: %s %s" % (c, h["Location"]))
        ex = loc["executionId"][0]; st = s.must("POST", "/flow/execute", {"executionId": ex}, tok=False)
        act = [a["ref"] for a in st["data"].get("actions", [])]
        d = s.must("POST", "/flow/execute", {"executionId": ex, "challengeToken": st.get("challengeToken"), "action": act[0], "inputs": {"username": "admin", "password": PW}}, tok=False)
        if "assertion" not in d: raise SystemExit("login: " + json.dumps(d)[:600])
        cb = s.must("POST", "/oauth2/auth/callback", {"assertion": d["assertion"], "authId": loc["authId"][0]}, tok=False)
        code = up.parse_qs(up.urlparse(cb["redirect_uri"]).query)["code"][0]
        s.tok = s.must("POST", "/oauth2/token", {"grant_type": "authorization_code", "client_id": client, "code": code, "redirect_uri": REDIR, "code_verifier": v, "resource": RES}, form=True, tok=False)["access_token"]
    # -- fixtures
    def conn(s, name, link=("email",)):
        ac = {"userTypeResolution": {"default": s.ptype}, "userTypeAttributeMappings": [{"userType": s.ptype, "attributes": [
            {"externalAttribute": "email", "localAttribute": "email"}, {"externalAttribute": "email", "localAttribute": "username"}]}]}
        if link: ac["accountLinking"] = {"attributes": list(link)}
        b = {"name": name + "-" + secrets.token_hex(3), "clientId": "c", "clientSecret": "s", "redirectUri": "https://localhost:8090/gate/callback",
             "authorizationEndpoint": "http://t040-idp:9000/%s/authorize" % name, "tokenEndpoint": "http://t040-idp:9000/%s/token" % name,
             "userInfoEndpoint": "http://t040-idp:9000/%s/user" % name, "scopes": ["email"], "attributeConfiguration": ac}
        if s.new: b["ouId"] = OU
        return s.must("POST", "/connections/oauth", b)["id"]
    def flow(s, name, ftype, nodes):
        b = {"name": name, "handle": name.lower().replace(" ", "-") + "-" + secrets.token_hex(3), "flowType": ftype, "nodes": nodes}
        if s.new: b["ouId"] = OU
        return s.must("POST", "/flows", b)["id"]
    def app(s, name, auth, reg=None, attrs=()):
        n = name + "-" + secrets.token_hex(3)
        b = {"name": n, "type": "browser", "ouId": OU, "authFlowId": auth, "allowedUserTypes": [s.ptype], "isRegistrationFlowEnabled": bool(reg),
             "inboundAuthConfig": [{"type": "oauth2", "config": {"clientId": n, "redirectUris": ["https://localhost:3000/cb"], "grantTypes": ["authorization_code", "refresh_token"], "responseTypes": ["code"],
             "pkceRequired": True, "tokenEndpointAuthMethod": "none", "publicClient": True}}], "assertion": {"userAttributes": ["ouId", "ouName", "ouHandle", "email"]}}
        if reg: b["registrationFlowId"] = reg
        s.must("POST", "/applications", b); return n
    def user(s, name, email, pw=None, ou=OU):
        a = {"username": name, "email": email}
        if pw: a["password"] = pw
        return s.must("POST", "/users", {"type": s.ptype, "ouId": ou, "attributes": a})["id"]
    # -- driving
    def start(s, app, ftype="AUTHENTICATION"):
        v = secrets.token_urlsafe(48); ch = base64.urlsafe_b64encode(hashlib.sha256(v.encode()).digest()).rstrip(b"=").decode()
        c, j, h = s.call("GET", "/oauth2/authorize?" + up.urlencode({"response_type": "code", "client_id": app, "redirect_uri": "https://localhost:3000/cb", "scope": "openid", "state": "x", "code_challenge": ch, "code_challenge_method": "S256"}), tok=False)
        l = up.parse_qs(up.urlparse(h.get("Location") or "").query)
        if "executionId" not in l: return {"code": "authorize", "message": h.get("Location")}
        st = s.step({"executionId": l["executionId"][0]}); st["_authId"] = l["authId"][0]; st["_v"] = v; st["_client"] = app; return st
    def tokens(s, st0, done):
        """Finish the OIDC part: the tokens a client really gets."""
        cb = s.must("POST", "/oauth2/auth/callback", {"assertion": done["assertion"], "authId": st0["_authId"]}, tok=False)
        code = up.parse_qs(up.urlparse(cb["redirect_uri"]).query)["code"][0]
        return s.must("POST", "/oauth2/token", {"grant_type": "authorization_code", "client_id": st0["_client"], "code": code, "redirect_uri": "https://localhost:3000/cb", "code_verifier": st0["_v"]}, form=True, tok=False)
    def step(s, st, inputs=None, action=None, token=None):
        b = {"executionId": st.get("executionId"), "challengeToken": token or st.get("challengeToken")}
        if inputs: b["inputs"] = inputs
        if action: b["action"] = action
        c, j, _ = s.call("POST", "/flow/execute", b, tok=False)
        if isinstance(j, dict): j.setdefault("executionId", st.get("executionId")); j["_http"] = c
        return j
    def outside(s, st, ident, state=None):
        """The browser's trip to the provider and back."""
        url = st["data"]["redirectURL"]; q = up.parse_qs(up.urlparse(url).query)
        return s.step(st, {"code": base64.urlsafe_b64encode(json.dumps(ident).encode()).decode(), "state": state or q.get("state", [""])[0]})
def sub(st):
    a = st.get("assertion") if isinstance(st, dict) else None
    if not a: return None
    p = a.split(".")[1]; return json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))
def brief(st):
    if not isinstance(st, dict): return str(st)[:300]
    d = st.get("data") or {}; e = st.get("error") or ({"code": st.get("code"), "message": st.get("message")} if st.get("code") else None)
    r = {"status": st.get("flowStatus")}
    if sub(st): r["signedInAs"] = sub(st)["sub"]
    if e: r["error"] = [e.get("code"), (e.get("message") or {}).get("defaultValue") if isinstance(e.get("message"), dict) else e.get("message")]
    if d.get("inputs"): r["asks"] = [i["identifier"] for i in d["inputs"]]
    if d.get("actions"): r["actions"] = [a["ref"] for a in d["actions"]]
    if (d.get("additionalData") or {}).get("linkingPromptDetails"): r["prompt"] = d["additionalData"]["linkingPromptDetails"]
    return r
