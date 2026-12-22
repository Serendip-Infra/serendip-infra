"""Spec 038 T019 live on the L480: criterion 15 (a platform backup of the L480's own Serendip, its time,
memory, size and outage) and criterion 3's apps there.

    python3 t019-live.py PHASE...     (on the L480, in ~/t019, as serendip)

Phases: vault, policy, backup, and at the spec's close: clean.

  vault   two Secrets with the S3 store's keys, the API key given Secrets Officer on each of the vault's
          three Secrets only (Owner has no data actions), the vault, its key made and confirmed
  policy  the policy (daily 03:00 UTC, keep 7, but enabled: false, so nothing runs by itself), the kit
          (kit.txt, 0600, never logged) and its confirmation
  backup  one platform backup on demand while probing, every 0.5 s: sign-in (the issuer's discovery
          document, served by ThunderID), Secrets (a value read through serendipd's API), the nginx app
          through the gateway, serendipd's RSS, and each backup pod's cgroup memory
  clean   deletes the backup (and so its data in the vault), the policy, the vault, its Secrets and the
          three role assignments

It's the user's real data: nothing from it is restored anywhere. It needs ./cli.sh (the new CLI with the
Owner API key t030-verifier) and garage.env (ENDPOINT and the S3 store's keys). State is in state.json, IDs
only. The log is t019-live.txt.
"""
import glob, json, os, re, subprocess, sys, threading, time, urllib.error, urllib.request

HERE = os.path.dirname(os.path.abspath(__file__))
STATE_PATH, LOG, KIT = (os.path.join(HERE, n) for n in ("state.json", "t019-live.txt", "kit.txt"))
STATE = json.load(open(STATE_PATH)) if os.path.exists(STATE_PATH) else {}
API = "http://127.0.0.1:8088"
GW = "http://127.0.0.1:30080"
ISSUER_HOST = "identity.localhost"
APP_HOST, APP_PATH = "env-5741cec4b2-openchoreo-control-plane.localhost", "/cmp-be13c5a065-http/"
OFFICER = "0190d1c0-0000-7000-8000-000000000006"
ACTOR = "t030-verifier"
CGROUP = "/sys/fs/cgroup/kubepods.slice"
os.environ["KUBECONFIG"] = os.path.expanduser("~/.kube/config")
failed = []


def say(*a):
    line = "%s %s" % (time.strftime("%H:%M:%S", time.gmtime()), " ".join(str(x) for x in a))
    print(line, flush=True)
    open(LOG, "a").write(line + "\n")


def check(what, good, detail=""):
    say("PASS" if good else "FAIL", what, detail if detail != "" else "")
    if not good:
        failed.append(what)


def keep(**kv):
    STATE.update(kv)
    json.dump(STATE, open(STATE_PATH, "w"), indent=1)


def key():
    for l in open(os.path.expanduser("~/t030/service-keys.env")):
        if l.startswith("SERENDIP_API_KEYS="):
            for pair in l.strip().split("=", 1)[1].strip('"').split(","):
                k, _, who = pair.partition(":")
                if who == ACTOR:
                    return k
    raise SystemExit("no key for " + ACTOR)


KEY = key()


def http(method, url, body=None, headers=None, timeout=5):
    req = urllib.request.Request(url, method=method, data=None if body is None else json.dumps(body).encode(), headers=dict(headers or {}))
    if body is not None:
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except (OSError, ValueError) as e:
        return 0, str(e).encode()


def api(method, path, body=None, ok=True):
    st, out = http(method, API + path, body, {"Authorization": "Bearer " + KEY}, timeout=30)
    if ok and not 200 <= st < 300:
        raise SystemExit("%s %s: %d %s" % (method, path, st, out[:800].decode(errors="replace")))
    return json.loads(out) if out and out[:1] in (b"{", b"[") else {"status": st}


def cli(*args, ok=True, logged=True):
    r = subprocess.run([os.path.join(HERE, "cli.sh")] + list(args), capture_output=True, text=True)
    if logged:
        say("$ serendip", " ".join(args), "->", r.returncode)
    if ok and r.returncode:
        raise SystemExit("serendip %s: %s" % (" ".join(args), (r.stdout + r.stderr)[-1500:]))
    return r


def until(what, f, limit=300, every=2):
    end = time.time() + limit
    while time.time() < end:
        v = f()
        if v:
            return v
        time.sleep(every)
    raise SystemExit("timed out: " + what)


def ready(o):
    return next((c for c in o.get("status", {}).get("conditions") or [] if c["type"] == "Ready"), {})


def env():
    return dict(l.strip().split("=", 1) for l in open(os.path.join(HERE, "garage.env")) if "=" in l)


def assign(scope_id):
    a = api("POST", "/v1/authorization/roleAssignments", {"spec": {"principal": {"type": "apiKey", "id": ACTOR},
            "roleDefinitionId": OFFICER, "scope": {"kind": "Secret", "id": scope_id}}})
    keep(assignments=STATE.get("assignments", []) + [a["metadata"]["id"]])


def vault():
    e = env()
    ids = {}
    for name in ("access", "secret"):
        s = api("POST", "/v1/secrets", {"metadata": {"name": "t019-" + name}, "spec": {"path": "t019/" + name}})
        ids[name] = s["metadata"]["id"]
        keep(secrets=list(ids.values()))
        assign(ids[name])
    time.sleep(2)
    for name in ("access", "secret"):
        st, out = http("POST", API + "/v1/secrets/%s/value" % ids[name], {"data": {"value": e["GARAGE_DEFAULT_%s_KEY" % name.upper()]}},
                       {"Authorization": "Bearer " + KEY}, timeout=30)
        check("the %s key's value is written" % name, 200 <= st < 300, st if 200 <= st < 300 else out[:300])
    if failed:
        raise SystemExit("stopped")
    v = api("POST", "/v1/backupvaults", {"metadata": {"name": "t019-l480"}, "spec": {"endpoint": e["ENDPOINT"], "bucket": "t019",
            "prefix": "l480", "region": "garage", "accessKeySecretId": ids["access"], "secretKeySecretId": ids["secret"]}})
    keep(vault=v["metadata"]["id"])
    r = cli("backup", "vault", "create-key", STATE["vault"], logged=False)
    say("$ serendip backup vault create-key ->", r.returncode, "(its output isn't logged)")
    if r.returncode:
        raise SystemExit(r.stderr[-800:])
    vkey = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", r.stdout, re.M).group(1)
    enc = api("GET", "/v1/backupvaults/" + STATE["vault"])["spec"]["encryptionKeySecretId"]
    keep(secrets=list(ids.values()) + [enc])
    assign(enc)
    until("the vault is Ready", lambda: ready(api("GET", "/v1/backupvaults/" + STATE["vault"])).get("status") == "True", 180, 3)
    r = cli("backup", "vault", "confirm-key", STATE["vault"], "--lastCharacters", vkey[-9:], logged=False)
    say("$ serendip backup vault confirm-key", STATE["vault"], "--lastCharacters <the key's last characters> ->", r.returncode)
    check("the vault is Ready and its key confirmed", True, STATE["vault"])


def policy():
    doc = os.path.join(HERE, "policy.json")
    json.dump({"metadata": {"name": "platform"}, "spec": {"vault": STATE["vault"], "schedule": {"frequency": "daily", "at": "03:00",
               "timeZone": "UTC"}, "keep": 7, "enabled": False}}, open(doc, "w"))
    until("the policy is saved", lambda: cli("platform-backup", "policy", "set", "--policy", "@" + doc, ok=False).returncode == 0, 180, 5)
    r = cli("platform-backup", "kit", "create", logged=False)
    fd = os.open(KIT, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(r.stdout)
    say("$ serendip platform-backup kit create -> 0; the kit is in", KIT, "(0600, %d lines, not logged)" % len(r.stdout.splitlines()))
    r = cli("platform-backup", "kit", "confirm", "--lastCharacters", re.search(r"^check: (\S+)$", r.stdout, re.M).group(1), logged=False)
    say("$ serendip platform-backup kit confirm --lastCharacters <the kit's check code> ->", r.returncode)
    p = api("GET", "/v1/platformbackup/policy")
    say("the policy:", json.dumps({k: p["spec"].get(k) for k in ("schedule", "keep", "enabled")}), "Ready:", ready(p).get("reason"))


class Probes(threading.Thread):
    """Every 0.5 s: sign-in, a Secret's value, the app, serendipd's RSS and the backup pods' memory."""

    def __init__(self):
        super().__init__(daemon=True)
        self.stop, self.rows, self.pods, self.mem = threading.Event(), [], {}, {}
        self.pid = int(subprocess.run(["systemctl", "show", "-p", "MainPID", "--value", "serendipd"], capture_output=True, text=True).stdout)
        threading.Thread(target=self.find_pods, daemon=True).start()

    def find_pods(self):
        while not self.stop.is_set():
            r = subprocess.run(["kubectl", "get", "pods", "-A", "-l", "serendip.dev/platform-backup-id", "-o", "json"], capture_output=True, text=True)
            try:
                for p in json.loads(r.stdout)["items"]:
                    self.pods[p["metadata"]["uid"]] = "%s/%s" % (p["metadata"]["namespace"], p["metadata"]["name"])
            except (ValueError, KeyError):
                pass
            self.stop.wait(1)

    def run(self):
        while not self.stop.is_set():
            t = time.time()
            row = {"t": t,
                   "signin": http("GET", GW + "/.well-known/openid-configuration", headers={"Host": ISSUER_HOST}, timeout=2)[0],
                   "secret": http("GET", API + "/v1/secrets/%s/value" % STATE["secrets"][0], headers={"Authorization": "Bearer " + KEY}, timeout=2)[0],
                   "app": http("GET", GW + APP_PATH, headers={"Host": APP_HOST}, timeout=2)[0]}
            try:
                row["rss_kib"] = int(re.search(r"VmRSS:\s+(\d+)", open("/proc/%d/status" % self.pid).read()).group(1))
            except (OSError, AttributeError):
                pass
            for uid, name in list(self.pods.items()):
                for path in glob.glob("%s/**/*pod%s.slice" % (CGROUP, uid.replace("-", "_")), recursive=True):
                    try:
                        stat = dict(l.split() for l in open(path + "/memory.stat"))
                        m = self.mem.setdefault(name, {"anon_mib": 0, "peak_mib": 0})
                        m["anon_mib"] = max(m["anon_mib"], round(int(stat["anon"]) / 2**20, 1))
                        m["peak_mib"] = max(m["peak_mib"], round(int(open(path + "/memory.peak").read()) / 2**20))
                    except (OSError, KeyError, ValueError):
                        pass
            self.rows.append(row)
            self.stop.wait(max(0, 0.5 - (time.time() - t)))


def gaps(rows, field):
    """The spans where field wasn't 200, as (start, end, seconds)."""
    out, start = [], None
    for r in rows:
        bad = r[field] != 200
        if bad and start is None:
            start = r["t"]
        if not bad and start is not None:
            out.append((start, r["t"], round(r["t"] - start, 1)))
            start = None
    if start is not None:
        out.append((start, rows[-1]["t"], round(rows[-1]["t"] - start, 1)))
    return out


def hms(t):
    return time.strftime("%H:%M:%S", time.gmtime(t)) + ".%d" % int((t % 1) * 10)


def backup():
    pods_before = subprocess.run(["kubectl", "get", "pods", "-A", "-o", "jsonpath={range .items[*]}{.metadata.uid} {.status.containerStatuses[*].restartCount}{\"\\n\"}{end}"],
                                 capture_output=True, text=True).stdout.split("\n")
    p = Probes()
    p.start()
    time.sleep(10)
    t0 = time.time()
    r = cli("platform-backup", "run", "--json")
    bid = json.loads(r.stdout)["metadata"]["id"]
    keep(backup=bid)
    b = until("the platform backup settles", lambda: (lambda o: o if o["status"].get("settled") else None)(api("GET", "/v1/platformbackup/backups/" + bid)), 1800, 1)
    t1 = time.time()
    time.sleep(10)
    p.stop.set()
    p.join()
    json.dump(p.rows, open(os.path.join(HERE, "t019-probes.json"), "w"))
    s = b["status"]
    check("the platform backup succeeds", s.get("phase") == "Succeeded", ready(b).get("message", ""))
    h = api("GET", "/v1/availability").get("platformBackup") or {}
    say("availability's platformBackup:", h.get("status"), h.get("reason"), "(the schedule is off, so NoSchedule is right)")
    say("asked to settled: %.1f s; started %s, finished %s" % (t1 - t0, s.get("startedAt"), s.get("finishedAt")))
    say("added to the vault: %.1f MiB" % (s.get("addedBytes", 0) / 2**20))
    say("the stop (serendipd's record):", json.dumps(s.get("stop")))
    for part in s.get("parts") or []:
        say("part:", json.dumps(part))
    say("versions:", json.dumps(s.get("versions")))
    for field, what in (("signin", "sign-in"), ("secret", "Secrets (a value read)")):
        g = gaps(p.rows, field)
        say("%s was away:" % what, ", ".join("%s to %s (%.1f s)" % (hms(a), hms(c), d) for a, c, d in g) or "never")
    app = gaps(p.rows, "app")
    check("the app answered throughout (%d probes)" % len(p.rows), not app, app)
    rss = [r["rss_kib"] for r in p.rows if "rss_kib" in r]
    say("serendipd's RSS during the run: min %.1f, max %.1f MiB" % (min(rss) / 1024, max(rss) / 1024))
    for name, m in sorted(p.mem.items()):
        say("pod %s: processes' own memory at most %.1f MiB, the pod's peak (page cache included) %d MiB" % (name, m["anon_mib"], m["peak_mib"]))
    after = subprocess.run(["kubectl", "get", "pods", "-A", "-o", "jsonpath={range .items[*]}{.metadata.uid} {.status.containerStatuses[*].restartCount}{\"\\n\"}{end}"],
                           capture_output=True, text=True).stdout.split("\n")
    changed = sorted(set(pods_before) - set(after))
    say("pods before the run that are gone or restarted since: %d (OpenBao's and ThunderID's are expected)" % len(changed))
    for c in changed:
        uid = c.split()[0] if c.strip() else ""
        r = subprocess.run(["kubectl", "get", "pods", "-A", "-o", "jsonpath={range .items[?(@.metadata.uid==\"%s\")]}{.metadata.namespace}/{.metadata.name}{end}" % uid],
                           capture_output=True, text=True).stdout
        say("  ", c, r or "(gone)")


def clean():
    if STATE.get("backup"):
        cli("platform-backup", "delete", STATE["backup"], ok=False)
    cli("platform-backup", "policy", "delete", ok=False)
    if STATE.get("vault"):
        until("the vault is deleted", lambda: http("DELETE", API + "/v1/backupvaults/" + STATE["vault"], headers={"Authorization": "Bearer " + KEY}, timeout=30)[0] in (200, 204, 404), 300, 10)
    for s in STATE.get("secrets", []):
        api("DELETE", "/v1/secrets/" + s, ok=False)
    for a in STATE.get("assignments", []):
        api("DELETE", "/v1/authorization/roleAssignments/" + a, ok=False)
    if os.path.exists(KIT):
        os.remove(KIT)
    say("cleaned: the backup, the policy, the vault, %d Secrets, %d role assignments and the kit" % (len(STATE.get("secrets", [])), len(STATE.get("assignments", []))))


if __name__ == "__main__":
    for phase in sys.argv[1:]:
        say("== phase", phase)
        {"vault": vault, "policy": policy, "backup": backup, "clean": clean}[phase]()
    say("failed:", failed or "nothing")
    sys.exit(1 if failed else 0)
