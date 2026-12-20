"""Spec 032 T008 live on kind: criterion 8, and the encryption key's steps.

    python t008-live.py CLI WORKDIR ENDPOINT STATEDIR

CLI is signed in as an Owner who may read Secret values. ENDPOINT is an S3
store outside the cluster, its credentials in WORKDIR/garage.env. STATEDIR
holds serendipd's log and store, which are searched for every credential
and key used here.
"""
import glob, json, os, re, secrets, subprocess, sys, time

CLI, WORK, ENDPOINT, STATE = sys.argv[1:5]
env = dict(l.strip().split("=", 1) for l in open(os.path.join(WORK, "garage.env")))
ACCESS, SECRET, BUCKET = (env["GARAGE_DEFAULT_" + k] for k in ("ACCESS_KEY", "SECRET_KEY", "BUCKET"))
WRONG = secrets.token_hex(32)
TAG = "t008-" + secrets.token_hex(3)
failed, printed, made = [], [], []


def run(*args, stdin=None):
    r = subprocess.run(args, capture_output=True, text=True, encoding="utf-8", input=stdin)
    return r.returncode, r.stdout, r.stderr


def cli(*args, ok=True, keep=True):
    code, out, err = run(CLI, *args)
    if keep:
        printed.append(out + err)
    if ok and code:
        raise SystemExit("%s\n%s%s" % (" ".join(args[:4]), out, err))
    return code, out, err


def doc(name, spec, meta=None):
    path = os.path.join(WORK, "doc.json")
    json.dump({"metadata": dict(meta or {}, name=name), "spec": spec}, open(path, "w"))
    return path


def check(what, good, detail=""):
    print((time.strftime("%H:%M:%S") + (" PASS " if good else " FAIL ") + what + "  " + str(detail)).rstrip(), flush=True)
    if not good:
        failed.append(what)


def refused(what, why, *args):
    """A command that must fail, for the reason expected."""
    code, out, err = cli(*args, ok=False)
    check(what, code != 0 and why in out + err, "" if why in out + err else out + err)


def secret(name, value):
    id = json.loads(cli("secrets", "create", "--file", doc(TAG + "-" + name, {"path": TAG + "/" + name}), "--json")[1])["metadata"]["id"]
    made.append(("secrets", id))
    write(id, value)
    return id


def write(id, value):
    path = os.path.join(WORK, "value.json")
    json.dump({"value": value}, open(path, "w"))
    try:
        cli("secrets", "value", "set", id, "--data", "@" + path)
    finally:
        os.remove(path)


def get(id):
    return json.loads(cli("backup", "vault", "get", id, "--json")[1])


def ready(id, reason, limit=60, then=None):
    """Waits for the vault's Ready reason, and any further condition."""
    start, c = time.time(), {}
    while time.time() - start < limit:
        v = get(id)
        c = next((c for c in v["status"].get("conditions") or [] if c["type"] == "Ready"), {})
        if c.get("reason") == reason and (then is None or then(v)):
            return True, "%.0f s: %s" % (time.time() - start, c["message"])
        time.sleep(1)
    return False, c


def vault(name, **change):
    spec = dict({"endpoint": ENDPOINT, "bucket": BUCKET, "prefix": TAG, "region": "garage", "accessKeySecretId": access, "secretKeySecretId": good}, **change)
    id = json.loads(cli("backup", "vault", "create", "--file", doc(TAG + "-" + name, spec), "--json")[1])["metadata"]["id"]
    made.append(("vault", id))
    return id


access, good, bad = secret("access", ACCESS), secret("secret", SECRET), secret("wrong", WRONG)

main = vault("good")
check("a good store is Ready", *ready(main, "Verified"))
check("a wrong key", *ready(vault("wrong-key", secretKeySecretId=bad), "BadCredentials"))
check("a missing bucket", *ready(vault("no-bucket", bucket="t008-none"), "NoSuchBucket"))
host = re.sub(r":\d+$", ":3999", ENDPOINT)
check("an unreachable address", *ready(vault("unreachable", endpoint=host), "Unreachable"))
check("a wrong region", *ready(vault("region", region="elsewhere"), "WrongRegion"))
node = run("kubectl", "--context", "kind-serendip-t018", "get", "nodes", "-o", "jsonpath={.items[0].status.addresses[0].address}")[1].strip()
service = run("kubectl", "--context", "kind-serendip-t018", "get", "svc", "kubernetes", "-o", "jsonpath={.spec.clusterIP}")[1].strip()
check("the cluster's node address", *ready(vault("node", endpoint="http://%s:3900" % node), "OnThisCluster"))
check("a Service's address", *ready(vault("service", endpoint="http://%s:3900" % service), "OnThisCluster"))

# A rotated credential is noticed without touching the vault.
write(good, WRONG)
check("a credential that stopped working", *ready(main, "BadCredentials"))
write(good, SECRET)
check("and works again", *ready(main, "Verified"))

# The key: shown once, then confirmed.
code, out, err = cli("backup", "vault", "create-key", main, keep=False)
m = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", out, re.M)
check("create-key prints the key", code == 0 and m, out.replace(m.group(1), "<key>").splitlines()[0] if m else "exit %d" % code)
if not m:
    raise SystemExit("no key to go on with")
key = m.group(1)
refused("a second one is refused", "nobody confirmed", "backup", "vault", "create-key", main)
check("not confirmed yet", get(main)["status"]["keyConfirmed"] is False)
refused("wrong last characters are refused", "how the key ends", "backup", "vault", "confirm-key", main, "--lastCharacters", "AAAA-AAAA")
cli("backup", "vault", "confirm-key", main, "--lastCharacters", key[-9:])
check("confirmed", get(main)["status"]["keyConfirmed"] is True)
keySecret = get(main)["spec"]["encryptionKeySecretId"]
made.append(("secrets", keySecret))
refused("a confirmed key can't be replaced", "is confirmed", "backup", "vault", "create-key", main, "--replace")
refused("its Secret can't be deleted", "is used by BackupVault", "secrets", "delete", keySecret)
write(keySecret, "another-value-of-the-key-32-chars")
check("a changed key needs confirming again", *ready(main, "Verified", then=lambda v: v["status"]["keyConfirmed"] is False))

# Nothing about an unchanged vault is written again (two resyncs).
before = get(main)["metadata"]["resourceVersion"]
time.sleep(70)
check("no writes while nothing changes", get(main)["metadata"]["resourceVersion"] == before, "version %s" % before)

# What's left in the store is nothing: every test object was deleted.
cli("backup", "vault", "list")
cli("approvals", "list", "--json")
for kind, id in sorted(made, key=lambda m: m[0] != "vault"):  # a vault in use keeps its Secrets
    cli(*(["backup", "vault"] if kind == "vault" else [kind]), "delete", id)
refused("the vaults are deleted", "not found", "backup", "vault", "get", main)
refused("and their Secrets", "not found", "secrets", "get", keySecret)

values = {"the access key": ACCESS, "the secret key": SECRET, "the wrong key": WRONG, "the encryption key": key}
files = [f for f in glob.glob(os.path.join(STATE, "serendipd*.log")) + glob.glob(os.path.join(STATE, "*.db*")) if os.path.getmtime(f) > time.time() - 3600]
check("there's a log and a store to search", any(f.endswith(".log") for f in files) and any(".db" in f for f in files), [os.path.basename(f) for f in files])
blobs = {os.path.basename(f): open(f, "rb").read() for f in files}
check("the search sees this run", any(TAG.encode() in b for b in blobs.values()))
blobs["the CLI's output"] = "".join(printed).encode()
for what, value in values.items():
    check("%s is nowhere in the log, the store with its audit rows, or the CLI's output" % what, not [n for n, b in blobs.items() if value.encode() in b],
          [n for n, b in blobs.items() if value.encode() in b] or "")
print("FAILED: %s" % failed if failed else "ALL PASSED")
sys.exit(bool(failed))
