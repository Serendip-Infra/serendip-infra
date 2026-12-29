"""Spec 040 T017: what signed-in people cost, with their groups read from ThunderID. After idle.py's `run new`.

    python people.py WORKDIR make PEOPLE GROUPS   adds them (each person in 5 groups), signs everyone in; tokens in WORKDIR/tokens.json
    python people.py WORKDIR visit SECONDS EVERY  everyone asks for GET /v1/session, once in EVERY seconds, for SECONDS

Passwords are random and forgotten at once. The tokens last an hour.
"""
import base64, json, os, re, secrets, socket, subprocess, sys, time, hashlib, urllib.error, urllib.parse, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.abspath(os.path.join(HERE, "..", "..", "..", ".."))
src = open(os.path.join(HERE, "idle.py"), encoding="utf-8").read()
exec(src[src.index("import base64"):src.index('if __name__ == ')])
_h = open(os.path.join(REPO, "specs", "038-platform-backup", "testdata", "t001-1-comeback.py"), encoding="utf-8").read()
exec(_h[_h.index("class NoRedirect"):_h.index("def issuer")])


class Thunder:
    """ThunderID through a port-forward."""
    def __enter__(self):
        s = socket.socket(); s.bind(("127.0.0.1", 0)); port = s.getsockname()[1]; s.close()
        self.p = subprocess.Popen(["kubectl", "--kubeconfig", KC, "-n", NS, "port-forward", "svc/thunderid-service", "%d:8090" % port], stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        self.p.stdout.readline()
        self.base = "http://127.0.0.1:%d" % port
        return self

    def __exit__(self, *a):
        self.p.kill()


def ask(method, path, body=None):
    out = api(method, path, body)
    try:
        return json.loads(out) if out else {}
    except ValueError:
        sys.exit("%s %s: %s" % (method, path, out[:300]))


def choose(base, link, password):
    q = urllib.parse.parse_qs(urllib.parse.urlparse(link).query)
    ex = q["executionId"][0]
    _, s, _ = http("POST", base + "/flow/execute", {"executionId": ex, "inputs": {"inviteToken": q["inviteToken"][0]}})
    _, s, _ = http("POST", base + "/flow/execute", {"executionId": ex, "challengeToken": s["challengeToken"], "action": "set", "inputs": {"password": password}})
    if s.get("flowStatus") != "COMPLETE":
        sys.exit("the link didn't work: %s" % str(s)[:300])


def make(people, groups):
    gs = [ask("POST", "/v1/groups", {"name": "t017-%02d" % i, "description": ""})["id"] for i in range(groups)]
    tokens = {}
    with Thunder() as t:
        for i in range(people):
            name = "t017-%s" % secrets.token_hex(3)
            a = ask("POST", "/v1/people", {"username": name, "email": name + "@example.com", "groups": [gs[(i + k) % groups] for k in range(5)]})
            pw = "T017-" + secrets.token_urlsafe(18)
            choose(t.base, a["passwordLink"]["url"], pw)
            time.sleep(1.2)  # ThunderID counts in seconds (RP-364)
            tok, why = sign_in(t.base, name, pw)
            if not tok:
                sys.exit("no sign-in: " + why)
            tokens[a["person"]["id"]] = tok
    json.dump(tokens, open(W + "/tokens.json", "w"))
    print(len(tokens), "people in", groups, "groups, signed in")


VISIT = r'''
import json, sys, time, urllib.request
tokens, seconds, every = json.load(sys.stdin), float(sys.argv[1]), float(sys.argv[2])
end, took, codes = time.time() + seconds, [], {}
while time.time() < end:
    turn = time.time()
    for t in tokens.values():
        b = time.time()
        r = urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8088/v1/session", headers={"Authorization": "Bearer " + t}), timeout=20); r.read()
        took.append((time.time() - b) * 1000); codes[r.status] = codes.get(r.status, 0) + 1
        time.sleep(every / len(tokens) * 0.9)
    time.sleep(max(0, turn + every - time.time()))
took.sort()
print("requests %s; answered in %.1f ms (median), %.1f ms (slowest)" % (codes, took[len(took) // 2], took[-1]))
'''


def visit(seconds, every):
    print(run("docker", "run", "--rm", "-i", "--network", "container:" + BOX, "python:3.13-alpine", "python", "-c", VISIT, seconds, every, stdin=open(W + "/tokens.json", "rb").read()))


if __name__ == "__main__":
    {"make": lambda a, b: make(int(a), int(b)), "visit": visit}[sys.argv[2]](*sys.argv[3:])
