"""Can the sign-in page take a username, or an email instead, on 1.0.4? Two forms, each with its own password check."""
import time
from lib import *
t = T(False)
for _ in range(60):
    try: t.login(); break
    except (SystemExit, OSError, KeyError, TypeError): time.sleep(2)
def inp(ref, name, kind): return {"ref": ref, "identifier": name, "type": kind, "required": True}
def form(id, name, other, check):
    f = lambda i, n, k: {"id": i, "ref": n, "type": k, "required": True, "label": n, "placeholder": n}
    b = lambda i, label, v, e: {"id": i, "type": "ACTION", "variant": v, "eventType": e, "label": label}
    return {"id": id, "type": "PROMPT", "meta": {"components": [{"id": "b_" + id, "type": "BLOCK", "components": [
        f("in_" + name, name, "TEXT_INPUT"), f("pw_" + name, "password", "PASSWORD_INPUT"), b("go_" + name, "Sign in", "PRIMARY", "SUBMIT"), b("to_" + other[0], "Use " + other[0] + " instead", "TEXT", "TRIGGER")]}]},
        "prompts": [{"action": {"ref": "go_" + name, "nextNode": check}, "inputs": [inp("in_" + name, name, "TEXT_INPUT"), inp("pw_" + name, "password", "PASSWORD_INPUT")]},
                    {"action": {"ref": "to_" + other[0], "nextNode": other[1]}}]}
def task(id, ex, nxt, **k):
    e = {"name": ex}; e.update({"inputs": k.pop("inputs")} if "inputs" in k else {})
    return dict({"id": id, "type": "TASK_EXECUTION", "executor": e, "onSuccess": nxt}, **k)
nodes = [{"id": "start", "type": "START", "onSuccess": "by_username"}, form("by_username", "username", ("email", "by_email"), "check_username"), form("by_email", "email", ("username", "by_username"), "check_email"),
    task("check_username", "CredentialsAuthExecutor", "authz", onIncomplete="by_username", inputs=[inp("in_username", "username", "TEXT_INPUT"), inp("pw_username", "password", "PASSWORD_INPUT")]),
    task("check_email", "CredentialsAuthExecutor", "authz", onIncomplete="by_email", inputs=[inp("in_email", "email", "TEXT_INPUT"), inp("pw_email", "password", "PASSWORD_INPUT")]),
    task("authz", "AuthorizationExecutor", "assert"), task("assert", "AuthAssertExecutor", "end"), {"id": "end", "type": "END"}]
app = t.app("email", t.flow("By email", "AUTHENTICATION", nodes))
n = secrets.token_hex(3); pw = "Trial#%s-Pass1" % n; me = "ann" + n; mail = me + "@example.com"; uid = t.user(me, mail, pw)
def go(what, *acts):
    st = t.start(app); st0 = st
    for a, i in acts: st = t.step(st, i, a)
    print("%-44s" % what, brief(st)); return st0, st
go("opening the page")
go("username", ("go_username", {"username": me, "password": pw}))
st0, st = go("email, after 'Use email instead'", ("to_email", None), ("go_email", {"email": mail, "password": pw}))
if sub(st): tk = t.tokens(st0, st); print("tokens for the same person:", sub({"assertion": tk["id_token"]})["sub"] == uid)
go("email in capitals", ("to_email", None), ("go_email", {"email": mail.upper(), "password": pw}))
go("email, wrong password", ("to_email", None), ("go_email", {"email": mail, "password": "wrong"}))
go("email nobody has", ("to_email", None), ("go_email", {"email": "no" + mail, "password": pw}))
go("wrong password, then the right one", ("to_email", None), ("go_email", {"email": mail, "password": "wrong"}), ("go_email", {"email": mail, "password": pw}))
go("wrong by email, then by username", ("to_email", None), ("go_email", {"email": mail, "password": "wrong"}), ("to_username", None), ("go_username", {"username": me, "password": pw}))
go("an email typed as the username", ("go_username", {"username": mail, "password": pw}))
go("both given: own username, another's email", ("go_username", {"username": me, "email": "admin@example.com", "password": pw}))
c, j, _ = t.call("POST", "/users", {"type": t.ptype, "ouId": OU, "attributes": {"username": "x" + me, "email": mail, "password": pw}}); print("a second person with that email:", c)
c, j, _ = t.call("POST", "/users", {"type": t.ptype, "ouId": OU, "attributes": {"username": mail, "email": "y" + mail, "password": pw}}); print("a username that is another's email:", c)
