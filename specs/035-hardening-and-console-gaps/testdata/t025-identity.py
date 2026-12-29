"""Spec 035 T025: whose name is on what Serendip writes, on serendip-t035
(t025-cluster.sh), read from the API server's audit log and from every object.

    python t025-identity.py WORKDIR

The life itself is t024-life.py's (T024_PREFIX=t025 T024_NODE_PORT=30081),
run with a kubeconfig from `serendipd cluster-identity ensure --lifetime 10m`,
so the certificate is renewed while it runs.
"""
import collections, json, os, sqlite3, subprocess, sys
from urllib.parse import parse_qs, urlsplit
B, NODE, ME = os.path.abspath(sys.argv[1]), "serendip-t035-control-plane", "serendip:control-plane"
bad = []


def check(what, ok, detail=""):
    print("%s %s%s" % ("PASS" if ok else "FAIL", what, " (%s)" % (detail,) if detail != "" else ""))
    ok or bad.append(what)


def kubectl(*a):
    return subprocess.run(["kubectl", "--kubeconfig", os.path.join(B, "admin.kubeconfig"), *a], capture_output=True, check=True).stdout.decode("utf-8")


log = subprocess.run(["docker", "exec", NODE, "sh", "-c", "cat /var/log/kubernetes/audit*.log"], capture_output=True).stdout.decode("utf-8", "replace")
events = []
for line in log.splitlines():
    try:
        events.append(json.loads(line))
    except ValueError:
        pass
mine = [e for e in events if e["user"].get("username") == ME and e["stage"] == "ResponseComplete"]
helm = [e for e in mine if e.get("userAgent", "").startswith("Helm/")]
# kubectl is a person's: the check on Linux asked who it was with it.
own = [e for e in mine if not e.get("userAgent", "").startswith(("Helm/", "kubectl/"))]
creds = sorted({c for e in mine for c in e["user"].get("extra", {}).get("authentication.kubernetes.io/credential-id", [])})
print("requests as %s: %d by serendipd, %d by the Helm it runs; first %s, last %s" % (ME, len(own), len(helm), mine[0]["stageTimestamp"], mine[-1]["stageTimestamp"]))
for c in creds:
    at = [e["stageTimestamp"] for e in mine if c in e["user"].get("extra", {}).get("authentication.kubernetes.io/credential-id", [])]
    print("  certificate %s...: %d requests, %s to %s" % (c[:23], len(at), at[0], at[-1]))
agents = collections.Counter(e.get("userAgent") for e in own)
check("serendipd's user agent is always serendip", set(agents) == {"serendip"}, dict(agents))
# The Service proxy's requests are the cluster's own services', not writes to it.
writes = [e for e in own if e["verb"] in ("create", "update", "patch") and (e.get("objectRef") or {}).get("subresource") not in ("proxy", "exec", "portforward")]
managers = collections.Counter(parse_qs(urlsplit(e["requestURI"]).query).get("fieldManager", ["none"])[0] for e in writes)
check("every write names a field manager of Serendip's", all(m.startswith("serendip") for m in managers), dict(managers))
no = [e for e in events if e.get("responseStatus", {}).get("code") == 401 and e.get("userAgent", "").startswith(("serendip", "Helm"))]
check("no request of Serendip's or Helm's was refused for its certificate", not no, "%d refused" % len(no))
check("more than one certificate was used", len(creds) > 1, len(creds))

# Every object there is: whoever Go's or serendipd's default names would show here.
kinds = [k for k in kubectl("api-resources", "--verbs=list", "-o", "name").split() if not k.startswith(("events", "componentstatuses"))]
seen, wrong = collections.Counter(), []
for o in json.loads(kubectl("get", ",".join(kinds), "-A", "-o", "json", "--show-managed-fields", "--ignore-not-found"))["items"]:
    for m in o["metadata"].get("managedFields", []):
        seen[m["manager"]] += 1
        if m["manager"].startswith(("Go-http", "serendipd")):
            wrong.append("%s/%s" % (o["kind"], o["metadata"]["name"]))
print("field managers on the cluster's objects:", dict(seen.most_common()))
check("no object has a write of Serendip's under another name", not wrong and seen["serendip"] > 0, wrong[:5] or "%d entries by serendip" % seen["serendip"])
rows = sqlite3.connect("file:%s?mode=ro" % os.path.join(B, "serendip.db").replace("\\", "/"), uri=True).execute(
    "SELECT at, actor, verb, after FROM audit_log WHERE kind = 'ClusterCredential' ORDER BY at").fetchall()
for r in rows:
    print("  activity:", *r)
check("Activity has an entry for each certificate of this build", len(rows) == 2 and len({r[3] for r in rows}) == 2)
f = open(os.path.join(B, "serendip.kubeconfig")).read()
admin = [l.split(": ", 1)[1].strip() for l in open(os.path.join(B, "admin.kubeconfig")) if "client-" in l]
check("Serendip's file holds nothing of the administrator's", len(admin) == 2 and not any(a in f for a in admin))
print("failures:", bad or "none")
sys.exit(bool(bad))
