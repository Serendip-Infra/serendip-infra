"""Spec 033 T021, criteria 15 and 13 (live): a restore by the CLI alone, and
its refusal of a wrong kit matching `serendipd restore`'s.

    python t021-cli-restore.py WORKDIR STAGE...

T017 ran spec 038's whole disaster test through the console's wizard; T013
set up a new install by the CLI alone. This is the other half of criterion
15: a new install restored from a platform backup by `serendip setup restore
…` only. The data is lighter than T017's (no apps): people with roles,
Secrets, a vault, a Project.

Stages, in order:
  garage   the S3 store t038-garage, new, from D:\\t038\\garage (key imported)
  source   a kind cluster serendip-t021s; serendipd on an empty store, set up
           by `serendip setup confirm` (administrator "admin", a chosen
           password), then `serendip setup finish` as the harness's API key
  seed     a Project, three Secrets, a vault, ana (Reader at /) and bo
           (Contributor at the Project)
  backup, before    spec 038's (t018-live.py): the kit, a platform backup, and
           what's true before (sign-ins, what each may do, Secrets, audit)
  destroy  spec 038's: the cluster and the whole state folder go; the kit stays
  target   a new kind cluster serendip-t021t; serendipd on an empty store
  restore  criterion 13: a kit with the wrong encryption key, refused by
           `serendip setup restore look` and by `serendipd restore` with the
           same reason, nothing written; then criterion 15: `serendip setup
           restore look`, `run --confirm restore`, `status` until serendipd
           exits 75
  start    spec 038's: the restored settings, then serendipd, paused
  paused   sign-in while paused, and the review by the CLI
  resume   spec 038's: the resume by the CLI
  after    people, roles, what each may do, Secrets, the audit log
  leaks    spec 038's search, with the setup code added
  cleanup  serendipd stopped, the cluster and t038-garage removed

WORKDIR/bin has serendipd.exe and serendip.exe built from the tree under
test. Test data only, random, kept in WORKDIR; this log says whether things
match, never a value.
"""
import json, os, re, secrets, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
_src = open(os.path.join(REPO, "specs", "038-platform-backup", "testdata", "t018-live.py"), encoding="utf-8").read()
_src = _src[:_src.index('if __name__ == "__main__":')]
for old, new in (('HERE = os.path.dirname(os.path.abspath(__file__))', 'HERE = os.path.join(REPO, "specs", "038-platform-backup", "testdata")'),
                 ('REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))', 'pass'),
                 ('SRC_CLUSTER, DST_CLUSTER = "serendip-t038s", "serendip-t038t"', 'SRC_CLUSTER, DST_CLUSTER = "serendip-t021s", "serendip-t021t"'),
                 ('LOG = os.path.join(WORK, "t018-live.log")', 'LOG = os.path.join(REPO, "specs", "033-setup-wizard", "testdata", "t021-cli-restore.txt")')):
    if old not in _src:
        raise SystemExit("t018-live.py changed: no " + old)
    _src = _src.replace(old, new)
exec(compile(_src, "t018-live.py", "exec"))

CODE_FILE = DB + ".setup-code"
GARAGE_TOML = r"D:\t038\garage\garage.toml"
procs = {}


def serendipd_env():
    env = clean_env()
    env.update(SERENDIP_KUBECONFIG=KC, SERENDIP_DB_PATH=DB, SERENDIP_OPENBAO_CREDENTIALS_PATH=CREDS, SERENDIP_ADDR="127.0.0.1:%d" % PORT,
               SERENDIP_GATEWAY_NODE_PORT=str(GATEWAY), SERENDIP_API_KEYS="%s:t018" % key())
    return env


def launch():
    """serendipd on this state folder, in the background, its logs beside the store."""
    p = subprocess.Popen([os.path.join(STATE, "bin", "serendipd.exe")], cwd=STATE, env=serendipd_env(), stdin=subprocess.DEVNULL,
                         stdout=open(os.path.join(STATE, "serendipd.out.log"), "ab"), stderr=open(os.path.join(STATE, "serendipd.log"), "ab"),
                         creationflags=subprocess.DETACHED_PROCESS | subprocess.CREATE_NEW_PROCESS_GROUP)
    open(os.path.join(STATE, "serendipd.pid"), "w").write(str(p.pid))
    procs["serendipd"] = p
    return p


def public_setup():
    st, b, _ = http("GET", API + "/v1/setup")
    return b if st == 200 else None


def code():
    return open(CODE_FILE, encoding="utf-8").read().strip()


def scli(*args, stdin=None, with_code=True, keep=True):
    """The CLI with the setup code from its file, and no API key."""
    env = dict(clean_env(), SERENDIP_SERVER=API, SERENDIP_CONFIG_DIR=os.path.join(WORK, "cli-setup"))
    pre = ["--code-file", CODE_FILE] if with_code else []
    r = subprocess.run([CLI, *pre, *args], capture_output=True, input=(stdin or "").encode(), env=env)
    out, err = r.stdout.decode("utf-8", "replace"), r.stderr.decode("utf-8", "replace")
    if keep:
        record("cli.txt", "$ serendip %s -> %d\n%s%s" % (" ".join(args), r.returncode, out, err))
    return r.returncode, out, err


def short(s, n=400):
    s = " ".join(s.split())
    return s if len(s) <= n else s[:n] + "…"


# --- stages --------------------------------------------------------------------------
def garage():
    if "t038-garage" in run("docker", "ps", "-a", "--format", "{{.Names}}").stdout.split():
        raise SystemExit("t038-garage exists")
    run("docker", "run", "-d", "--name", "t038-garage", "-p", "3900:3900", "-v", GARAGE_TOML.replace("\\", "/") + ":/etc/garage.toml", "dxflrs/garage:v2.6.0")

    def g(*a, ok=True):
        return run("docker", "exec", "t038-garage", "/garage", *a, ok=ok)
    node = until("garage answers", lambda: (lambda r: r.returncode == 0 and re.search(r"^([0-9a-f]{16})\s", r.stdout, re.M))(g("status", ok=False)), 60, 1).group(1)
    g("layout", "assign", "-z", "dc1", "-c", "10G", node)
    g("layout", "apply", "--version", "1")
    g("key", "import", "--yes", "-n", "t021", GARAGE["GARAGE_DEFAULT_ACCESS_KEY"], GARAGE["GARAGE_DEFAULT_SECRET_KEY"])
    g("bucket", "create", GARAGE["GARAGE_DEFAULT_BUCKET"])
    g("bucket", "allow", "--read", "--write", "--owner", GARAGE["GARAGE_DEFAULT_BUCKET"], "--key", GARAGE["GARAGE_DEFAULT_ACCESS_KEY"])
    st = run("curl", "-s", "-o", "/dev/null", "-w", "%{http_code}", ENDPOINT + "/", ok=False).stdout
    check("the vault answers at " + ENDPOINT, st in ("200", "403"), st)


def source_cli():
    if not port_free():
        raise SystemExit("something listens on %d already" % PORT)
    if os.path.exists(STATE):
        raise SystemExit(STATE + " exists")
    make_cluster(SRC_CLUSTER)
    os.makedirs(os.path.join(STATE, "bin"))
    shutil.copy(SERENDIPD, os.path.join(STATE, "bin", "serendipd.exe"))
    if not os.path.exists(KEYFILE):
        open(KEYFILE, "w").write(secrets.token_hex(24))
    launch()
    s = until("serendipd answers", public_setup, 120, 1)
    check("a new store waits: notSetUp", s.get("state") == "notSetUp", s.get("state"))
    pw = secrets.token_urlsafe(18)
    facts(admin_password=pw, setup_code=code())
    draft = os.path.join(WORK, "draft.json")
    json.dump({"providers": {}, "packages": [], "admin": {"username": "admin"}}, open(draft, "w"))
    t0 = time.time()
    rc, out, err = scli("setup", "confirm", "--file", draft, "--password-stdin", stdin=pw + "\n")
    check("serendip setup confirm", rc == 0, short(out + err))
    until("setup is installed", lambda: (public_setup() or {}).get("state") == "installed", 1800, 5)
    until("the platform is ready", platform_ready, 1800, 5)
    say("installed and ready %d s after the CLI's confirm" % (time.time() - t0))
    r = cli("setup", "finish", ok=False)
    check("serendip setup finish, as the harness's key (Owner at /)", r.returncode == 0, short(r.stdout + r.stderr))
    check("the setup code is refused after setup", scli("setup", "progress")[0] != 0)


def seed_light():
    roles = {r["spec"]["roleName"]: r["metadata"]["id"] for r in items(api("GET", "/v1/authorization/roleDefinitions"))}
    api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": "t018-secrets"}, "spec": {"principal": {"type": "apiKey", "id": "t018"}, "roleDefinitionId": roles["Secrets Officer"], "scope": {}}})
    values = {n: secrets.token_hex(20) for n in ("greeting", "db-password", "api-token")}
    sids = {n: secret(n, {"word": v}) for n, v in values.items()}
    access, secret_key = secret("vault-access", {"value": GARAGE["GARAGE_DEFAULT_ACCESS_KEY"]}), secret("vault-secret", {"value": GARAGE["GARAGE_DEFAULT_SECRET_KEY"]})
    prefix = "t021-" + secrets.token_hex(3)
    vault = create("/v1/backupvaults", prefix, None, {"endpoint": ENDPOINT, "bucket": GARAGE["GARAGE_DEFAULT_BUCKET"], "prefix": prefix, "region": "garage", "accessKeySecretId": access, "secretKeySecretId": secret_key})
    r = cli("backup", "vault", "create-key", vault, keep=False)
    password = re.search(r"^  ((?:[A-Z2-7]{4}-){12}[A-Z2-7]{4})$", r.stdout, re.M).group(1)
    cli("backup", "vault", "confirm-key", vault, "--lastCharacters", password[-9:])
    until("the vault is Ready", lambda: cond(get("/v1/backupvaults/" + vault)).get("status") == "True", 180, 2)
    proj = create("/v1/projects", "shop")
    facts(values=values, secrets=sids, vault=vault, prefix=prefix, vault_key=password, project=proj, files={})
    people = {}
    with Forward() as t:
        for user, role, scope in (("ana", "Reader", {}), ("bo", "Contributor", {"kind": "Project", "id": proj})):
            pid, pw = make_person(t, user)
            api("POST", "/v1/authorization/roleAssignments", {"metadata": {"name": "t021-" + user}, "spec": {"principal": {"type": "person", "id": pid}, "roleDefinitionId": roles[role], "scope": scope}})
            people[user] = {"id": pid, "password": pw, "role": role}
    people["admin"] = {"id": None, "password": facts()["admin_password"], "role": "Owner"}
    check("the administrator's password Secret holds the one chosen in setup", admin_password() == facts()["admin_password"])
    facts(people=people)
    say("seeded: Project shop, 3 Secrets, vault", prefix, "; people: ana (Reader at /), bo (Contributor at shop), admin (chosen at setup)")


def target_cli():
    target()
    if not os.path.exists(KEYFILE):
        raise SystemExit("no api-key")
    launch()
    s = until("serendipd answers", public_setup, 120, 1)
    check("the new machine waits: notSetUp", s.get("state") == "notSetUp", s.get("state"))
    facts(target_code=code())


def tree():
    """What a refusal must not change: the state folder's files and the cluster's namespaces."""
    files = sorted((os.path.relpath(os.path.join(r, n), STATE), os.path.getsize(os.path.join(r, n)))
                   for r, _, ns in os.walk(STATE) for n in ns if not n.endswith(".log") and not n.startswith("serendipd.db"))
    nss = sorted(n["metadata"]["name"] for n in kget("namespaces")["items"])
    return files, nss, q("select json_extract(setup, '$.state') from setup")


def restore_cli():
    if "serendipd" not in procs:  # a stage run on its own: this process must see serendipd's exit
        stop()
        launch()
        until("serendipd answers", public_setup, 120, 1)
    kit = open(KIT, encoding="utf-8").read()
    os.makedirs(os.path.join(WORK, "kits"), exist_ok=True)
    _state = STATE
    globals()["STATE"] = os.path.join(WORK, "kits")  # kit_with writes beside STATE
    try:
        lines = [l if not l.startswith("encryption-key: ") else "encryption-key: wrong-" + "x" * 20 for l in kit.split("\n")]
        body = "".join(l + "\n" for l in lines if l and not l.startswith("#") and not l.startswith("check: "))
        import base64, hashlib
        c = base64.b32encode(hashlib.sha256(body.encode()).digest()[:5]).decode()
        wrong = os.path.join(WORK, "kits", "kit-encryption-key.txt")
        open(wrong, "w", encoding="utf-8", newline="\n").write("\n".join(l if not l.startswith("check: ") else "check: %s-%s" % (c[:4], c[4:8]) for l in lines))
    finally:
        globals()["STATE"] = _state
    before_tree = tree()
    # Criterion 13: the CLI's look and run refuse the wrong kit, as the command does.
    rc, out, err = scli("--json", "setup", "restore", "look", "--kit", wrong)
    look_wrong = out + err
    say("serendip setup restore look, the wrong key:", rc, short(look_wrong, 600))
    rc2, out2, err2 = scli("setup", "restore", "run", "--kit", wrong, "--confirm", "restore")
    say("serendip setup restore run, the wrong key:", rc2, short(out2 + err2, 600))
    tmp = os.path.join(WORK, "cmd-refusal")
    shutil.rmtree(tmp, ignore_errors=True)
    os.makedirs(tmp)
    r = run(SERENDIPD, "restore", "--kit", wrong, "--kubeconfig", KC, "--db", os.path.join(tmp, "serendipd.db"), "--credentials", os.path.join(tmp, "openbao-init.json"),
            "--yes", ok=False, env=clean_env())
    cmd = r.stdout + r.stderr
    record("restore-cmd-refusal.txt", cmd)
    say("serendipd restore, the wrong key:", r.returncode, short(cmd, 600))
    m = re.search(r"[^\n.]*another encryption key[^\n.]*", cmd)
    check("serendipd restore refuses the wrong key", r.returncode != 0 and m is not None)
    check("the CLI's look gives the command's reason", m is not None and "another encryption key" in look_wrong, m.group(0).strip() if m else "")
    check("and so does the CLI's run", rc2 != 0 and "another encryption key" in out2 + err2)
    check("nothing was written by the refusals (files, namespaces, setup state)", tree() == before_tree)
    check("the state is still notSetUp", (public_setup() or {}).get("state") == "notSetUp")
    # Criterion 15: the restore by the CLI alone.
    rc, out, err = scli("--json", "setup", "restore", "look", "--kit", KIT)
    look = json.loads(out) if rc == 0 else {}
    say("serendip setup restore look:", rc, "| keys", sorted(look.keys()) if isinstance(look, dict) else type(look), "| backups", len(look.get("backups") or []) if isinstance(look, dict) else "")
    check("look finds the source's platform backup", rc == 0 and facts()["backup"] in out, short(err))
    t0 = time.time()
    rc, out, err = scli("setup", "restore", "run", "--kit", KIT, "--confirm", "restore")
    check("serendip setup restore run starts it", rc == 0, short(out + err, 500))
    p = procs["serendipd"]
    last = None
    while p.poll() is None and time.time() - t0 < 1800:
        rc, out, err = scli("--json", "setup", "restore", "status", keep=False)
        if rc == 0:
            s = json.loads(out)
            now = (s.get("status"), tuple((x.get("number"), x.get("status")) for x in s.get("steps") or []))
            if now != last:
                say("  status:", now[0], [("%s:%s" % st) for st in now[1]])
                record("cli.txt", "$ serendip --json setup restore status -> 0\n" + out)
                last = now
        time.sleep(3)
    took = time.time() - t0
    check("serendipd exited with 75 once the restore was in place", p.poll() == 75, "exit %s after %d s" % (p.poll(), took))
    log = open(os.path.join(STATE, "serendipd.log"), errors="replace").read()
    m = re.search(r"The backup to restore: \S+, made (\S+)", log)
    if not m:
        m = re.search(r"The backup to restore: \S+, made (\S+)", open(os.path.join(EVID, "cli.txt"), encoding="utf-8").read())
    facts(copied=m.group(1) if m else None, restore_took=took)
    check("the restore's lines name the copy's time", m is not None)
    check("it wrote the backup's settings (restored-settings.env)", os.path.exists(os.path.join(STATE, "restored-settings.env")))


def finish_cmd():
    """serendipd on Windows can't rename its own open store (RP-292), so the
    wizard restore's last step, the move, fails here; `serendipd restore`,
    with serendipd stopped, goes on from the journal and finishes it."""
    stop()
    j = json.load(open(DB + ".restore.json", encoding="utf-8"))
    say("the journal: backup", j.get("backup"), "| done", sorted((j.get("done") or {}).keys()), "| finished", j.get("finishedAt"))
    restore()
    s = q("select json_extract(setup, '$.state') from setup")
    say("the restored store's setup state:", s)


def start_cli():
    procs.pop("serendipd", None)
    start()
    s = public_setup() or {}
    check("GET /v1/setup after the restart", s.get("state") in ("done", "installed"), s.get("state"))


def paused_cli():
    sign_ins("paused")
    r = cli("platform-restore", "review", "--json", ok=False)
    v = json.loads(r.stdout) if r.returncode == 0 else {}
    check("the review answers by the CLI, paused", r.returncode == 0 and v.get("paused"), short(r.stdout + r.stderr))


def after_cli():
    f = facts()
    s = state("after")
    want = {n: __import__("hashlib").sha256(v.encode()).hexdigest() for n, v in f["values"].items()}
    check("every Secret's value matches its checksum", s["sums"] == want, {n: s["sums"][n] == want[n] for n in want})
    check("the same role assignments", s["assignments"] == f["before"]["assignments"], len(s["assignments"]))
    copied = ts(f["copied"])
    have = {r[0] for r in s["audit"]}
    held = [r for r in f["before"]["audit"] if ts(r[1]) <= copied]
    gone = [r for r in held if r[0] not in have]
    check("the audit log has every record from before the backup's copy of the store", not gone and held,
          "%d of %d there" % (len(held) - len(gone), len(held)))
    rows = q("select interface, actor, kind, count(*) from audit_log where actor = 'setup' and at > ? group by 1, 2, 3", f["copied"])
    say("the restore's audit rows (actor setup, after the copy):", rows)
    check("the restore is audited as the setup code's holder, through the CLI", any(r[0].startswith("cli") for r in rows), rows)
    resumed = q("select actor, count(*) from audit_log where kind = 'PlatformRecoveryPoint' and json_extract(after, '$.platformRestore.resumedBy') is not null group by 1")
    check("and the resume's", bool(resumed), resumed)
    m = sign_ins("after")
    check("each person may do what they could before", m == f["may_before"], json.dumps({u: (f["may_before"].get(u), m.get(u)) for u in m if m.get(u) != f["may_before"].get(u)}))


def leaks_cli():
    _needles = needles

    def more():
        n = _needles()
        for k in ("setup_code", "target_code"):
            v = facts().get(k)
            if v:
                n[k] = {v}
        return n
    globals()["needles"] = more
    leaks()


def cleanup_cli():
    cleanup()
    run("docker", "rm", "-f", "t038-garage", ok=False)
    say("t038-garage removed")


STAGES = {"garage": garage, "source": source_cli, "seed": seed_light, "backup": backup, "before": before, "destroy": destroy, "target": target_cli,
          "restore": restore_cli, "finish-cmd": finish_cmd, "start": start_cli, "paused": paused_cli, "resume": resume, "after": after_cli, "leaks": leaks_cli, "cleanup": cleanup_cli}

if __name__ == "__main__":
    os.makedirs(WORK, exist_ok=True)
    for stage in sys.argv[2:]:
        t = time.time()
        say("=== stage", stage)
        STAGES[stage]()
        say("=== %s took %d s" % (stage, time.time() - t))
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
