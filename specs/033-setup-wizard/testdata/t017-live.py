"""Spec 033 T017 live on Google Cloud: Part 0 (install.sh) and the fresh path.

    python t017-live.py STAGE VM [ARGS...]

VMs (t033-VM in the trial project, zone asia-southeast1-b), each reached as
the SSH host alias VM through t017-tunnel.sh:
  u   Ubuntu 24.04, e2-standard-2: Part 0, then the wizard to sign-in, then
      the restore's source
  d   Debian 12, e2-standard-2: Part 0 with --uninstall, then the first of
      three machines joined by hand
  n2, n3  Ubuntu 24.04, e2-medium: K3s agents joined by hand to d
  r   Ubuntu 24.04, e2-standard-2: a new machine restored through the wizard

Part 0 stages (the work folder is D:/t033/t017):
  serve VM      the release's assets onto the VM, served at 127.0.0.1:8099
                (the base URL baked into install.sh) by a python http.server
  dryrun VM     --dry-run: every file under /etc, /usr/local, /opt, /srv and
                Serendip's and K3s's folders (path, size, mtime), the users,
                the packages and the unit files, before and after: unchanged
  busyport VM   a listener on 127.0.0.1:8088, then install.sh: refused by name,
                nothing changed, the listener stopped
  installed VM  after the install (run by hand, its output in
                WORK/install-VM.txt): serendipd active as serendip, K3s Ready,
                the code file 0600 serendip, the code printed equal to the
                file's, GET /v1/setup notSetUp, no platform namespace
  again VM      install.sh again: Serendip's files, the unit and both
                services' PIDs unchanged, the same address
  edit VM       the env file edited by hand (this harness's lines), serendipd
                restarted, install.sh again: the file left as it is
  uninstall VM  install.sh --uninstall --yes: no unit, binary or K3s; the store
                kept aside

The code is never written to a file under testdata: outputs saved there have
it replaced by <the code>.
"""
import hashlib, json, os, re, secrets, subprocess, sys, time

WORK = "D:/t033/t017"
HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
TAG = os.environ.get("T017_TAG") or open("D:/t033/t017/tag").read().strip()
DIST = os.path.join(REPO, "dist", TAG)
SSHCFG = WORK + "/ssh_config"
LOG = os.path.join(HERE, "t017-live.txt")
failures = []


def say(*a):
    line = time.strftime("%H:%M:%S ") + " ".join(str(x) for x in a)
    for code in codes():
        line = line.replace(code, "<the code>")
    print(line, flush=True)
    with open(LOG, "a", encoding="utf-8", newline="\n") as f:
        f.write(line + "\n")


def codes():
    p = os.path.join(WORK, "codes.json")
    return json.load(open(p)) if os.path.exists(p) else []


def remember_code(code):
    c = codes()
    if code and code not in c:
        json.dump(c + [code], open(os.path.join(WORK, "codes.json"), "w"))


def check(what, ok, detail=""):
    say(("PASS " if ok else "FAIL ") + what, ("(%s)" % (detail,)) if detail != "" else "")
    if not ok:
        failures.append(what)
    return ok


def run(*args, ok=True, stdin=None, timeout=1800):
    r = subprocess.run(args, capture_output=True, input=stdin, timeout=timeout)
    out, err = r.stdout.decode("utf-8", "replace"), r.stderr.decode("utf-8", "replace")
    if ok and r.returncode:
        raise SystemExit("%s -> %d\n%s%s" % (" ".join(str(a) for a in args[:6]), r.returncode, out[-2500:], err[-2500:]))
    return subprocess.CompletedProcess(args, r.returncode, out, err)


def ssh(vm, cmd, ok=True, stdin=None, timeout=1800):
    return run("ssh", "-F", SSHCFG, vm, cmd, ok=ok, stdin=stdin, timeout=timeout)


def scp(vm, local, remote):
    run("scp", "-F", SSHCFG, "-q", local, "ubuntu@%s:%s" % (vm, remote))


def until(what, f, limit=600, every=3):
    end = time.time() + limit
    while time.time() < end:
        try:
            v = f()
        except (OSError, ValueError, KeyError, subprocess.TimeoutExpired):
            v = None
        if v:
            return v
        time.sleep(every)
    raise SystemExit("NOT REACHED in %d s: %s" % (limit, what))


# --- the VM's state ----------------------------------------------------------------
SNAP = r"""
find /etc /usr/local /opt /srv /var/lib/serendip /var/lib/serendip.removed-* /var/lib/rancher /etc/rancher -xdev \
  -printf '%p %s %T@\n' 2>/dev/null | grep -v -E '^/etc/(ld\.so\.cache|machine-id)' | sort
echo '== users'; getent passwd | cut -d: -f1 | sort
echo '== packages'; dpkg-query -W -f '${Package} ${Version}\n' | sort
echo '== units'; systemctl list-unit-files --no-legend --no-pager | awk '{print $1, $2}' | grep -v -E '^session-[0-9]+\.scope ' | sort
"""


def snapshot(vm):
    return ssh(vm, "sudo sh -c " + sh_quote(SNAP)).stdout


def sh_quote(s):
    return "'" + s.replace("'", "'\\''") + "'"


def diff(a, b):
    la, lb = set(a.splitlines()), set(b.splitlines())
    return sorted("- " + l for l in la - lb) + sorted("+ " + l for l in lb - la)


SERENDIP_FILES = ("/usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent /usr/local/bin/k3s "
                  "/etc/systemd/system/serendipd.service /etc/systemd/system/k3s.service /etc/serendip/serendipd.env "
                  "/var/lib/serendip/.install /usr/local/lib/serendip/bin/helm")


def serendip_state(vm):
    """Serendip's own files (path, size, mtime, sha256) and both services' PIDs and start times."""
    return ssh(vm, "sudo sh -c " + sh_quote(
        "for f in %s; do printf '%%s ' \"$f\"; stat -c '%%s %%Y' \"$f\" | tr '\\n' ' '; sha256sum \"$f\" | cut -c1-16; done; "
        "for s in serendipd k3s; do systemctl show $s -p MainPID -p ActiveEnterTimestamp --no-pager | tr '\\n' ' '; echo; done" % SERENDIP_FILES)).stdout


def install(vm, *flags, stdin=None):
    t0 = time.time()
    r = ssh(vm, "sudo sh install.sh " + " ".join(flags), ok=False, stdin=stdin)
    return r, time.time() - t0


def save(name, text):
    for code in codes():
        text = text.replace(code, "<the code>")
    with open(os.path.join(HERE, name), "w", encoding="utf-8", newline="\n") as f:
        f.write(text)


# --- stages -----------------------------------------------------------------------
def serve(vm):
    until(vm + " answers over SSH", lambda: ssh(vm, "true", ok=False, timeout=60).returncode == 0, 300, 5)
    say(vm + ":", ssh(vm, ". /etc/os-release; echo $PRETTY_NAME; uname -r; nproc; free -m | awk '/Mem:/{print $2\" MiB\"}'").stdout.replace("\n", " | "))
    ssh(vm, "mkdir -p dist")
    for name in sorted(os.listdir(DIST)):
        if os.path.isfile(os.path.join(DIST, name)):
            scp(vm, os.path.join(DIST, name), "dist/" + name)
    ssh(vm, "systemctl is-active -q t017-assets || sudo systemd-run --unit t017-assets --property=WorkingDirectory=$HOME/dist python3 -m http.server 8099 --bind 127.0.0.1")
    got = until("the assets are served", lambda: ssh(vm, "curl -fsS http://127.0.0.1:8099/SHA256SUMS", ok=False).stdout, 30, 1)
    check(vm + ": the assets are served at 127.0.0.1:8099", "install.sh" in got, "%d lines in SHA256SUMS" % len(got.splitlines()))
    ssh(vm, "curl -fsS -o install.sh http://127.0.0.1:8099/install.sh")


def dryrun(vm):
    before = snapshot(vm)
    r, took = install(vm, "--dry-run")
    save("t017-%s-dryrun.txt" % vm, "$ sudo sh install.sh --dry-run   (exit %d, %.1f s)\n%s%s" % (r.returncode, took, r.stdout, r.stderr))
    after = snapshot(vm)
    d = diff(before, after)
    check(vm + ": --dry-run exits 0 and says nothing was changed", r.returncode == 0 and "a dry run: nothing was changed" in r.stdout + r.stderr, r.returncode)
    check(vm + ": --dry-run changed no file, user, package or unit (%d paths, users, packages and units compared)" % len(before.splitlines()), not d, d[:20])


def busyport(vm):
    ssh(vm, "sudo systemd-run --unit t017-busy python3 -m http.server 8088 --bind 127.0.0.1")
    until("the listener holds 8088", lambda: ssh(vm, "ss -ltn | grep -q '127.0.0.1:8088 '", ok=False).returncode == 0, 30, 1)
    before = snapshot(vm)
    r, took = install(vm)
    after = snapshot(vm)
    ssh(vm, "sudo systemctl stop t017-busy")
    save("t017-%s-busyport.txt" % vm, "$ sudo sh install.sh   (port 8088 held; exit %d, %.1f s)\n%s%s" % (r.returncode, took, r.stdout, r.stderr))
    out = r.stdout + r.stderr
    check(vm + ": a busy port 8088 stops the script, naming the check", r.returncode != 0 and re.search(r"check ports.*8088|8088.*in use|port 8088", out, re.I) is not None,
          [l for l in out.splitlines() if "8088" in l][:3])
    d = diff(before, after)
    check(vm + ": nothing changed", not d, d[:20])


def installed(vm):
    out = open(os.path.join(WORK, "install-%s.txt" % vm), encoding="utf-8").read()
    m = re.search(r"The setup code: (\S+)", out)
    code = m.group(1) if m else ""
    remember_code(code)
    save("t017-%s-install.txt" % vm, out)
    check(vm + ": the command ends with the address and the code", "Open http://localhost:8088/" in out and bool(code), [l for l in out.splitlines()[-6:]])
    st = ssh(vm, "systemctl is-active serendipd; ps -o user= -C serendipd; sudo k3s kubectl get nodes --no-headers; "
             "sudo stat -c '%a %U' /var/lib/serendip/serendip.db.setup-code; sudo cat /var/lib/serendip/serendip.db.setup-code | tr -d '\\n'; echo; "
             "curl -fsS http://127.0.0.1:8088/v1/setup | tr -d '\\n'; echo; sudo k3s kubectl get ns --no-headers -o custom-columns=:metadata.name | tr '\\n' ' '").stdout.splitlines()
    say(vm + ": active, user, node:", st[0], st[1], st[2])
    check(vm + ": serendipd is active under systemd, as serendip", st[0] == "active" and st[1] == "serendip")
    check(vm + ": K3s is Ready", " Ready " in st[2] + " ")
    check(vm + ": the code's file is 0600, owned by serendip", st[3] == "600 serendip", st[3])
    check(vm + ": the code printed is the file's", st[4].strip() == code)
    setup = json.loads(st[5])
    say(vm + ": GET /v1/setup:", st[5])
    check(vm + ": GET /v1/setup says notSetUp, with the release's version", setup.get("state") == "notSetUp" and setup.get("version") == TAG)
    platform = [n for n in st[6].split() if n.startswith(("serendip-", "openchoreo", "longhorn", "cnpg", "openbao", "thunder", "kgateway"))]
    say(vm + ": namespaces:", st[6])
    check(vm + ": no platform service's namespace is made (criterion 1)", not platform, platform)
    m = re.search(r"took (\d+) s|real\s+(\S+)", out)
    say(vm + ": the command's time:", re.findall(r"^real.*$", out, re.M) or "see the file")


def again(vm, label="again"):
    before, snap0 = serendip_state(vm), snapshot(vm)
    r, took = install(vm)
    after, snap1 = serendip_state(vm), snapshot(vm)
    save("t017-%s-%s.txt" % (vm, label), "$ sudo sh install.sh   (exit %d, %.1f s)\n%s%s\n== Serendip's files and services before\n%s== after\n%s" %
         (r.returncode, took, r.stdout, r.stderr, before, after))
    out = r.stdout + r.stderr
    check("%s: %s: exits 0 and ends with the same address" % (vm, label), r.returncode == 0 and "Open http://localhost:8088/" in out, r.returncode)
    check("%s: %s: Serendip's files, the unit and both services' PIDs are unchanged" % (vm, label), before == after, diff(before, after))
    d = [l for l in diff(snap0, snap1) if not re.match(r"^[-+] /var/lib/(rancher|serendip)/", l)]
    check("%s: %s: no other file, user, package or unit changed" % (vm, label), not d, d[:20])
    return out


def edit(vm, key_too="key"):
    """key_too "nokey": the API key's line is left out (r: the restore brings it back)."""
    lines = ["# t017: edited by hand", "SERENDIP_PUBLIC_URL=http://localhost:18088", "SERENDIP_GATEWAY_NODE_PORT=30180"]
    keyfile = os.path.join(WORK, "api-key")
    if not os.path.exists(keyfile):
        open(keyfile, "w").write(secrets.token_hex(24))
    key = open(keyfile).read().strip()
    ssh(vm, "sudo tee -a /etc/serendip/serendipd.env >/dev/null", stdin=("\n".join(lines) + ("\nSERENDIP_API_KEYS=%s:t018\n" % key if key_too == "key" else "\n")).encode())
    ssh(vm, "sudo systemctl restart serendipd")
    until("serendipd answers again", lambda: '"state"' in ssh(vm, "curl -fsS http://127.0.0.1:8088/v1/setup", ok=False).stdout, 120, 2)
    sha = ssh(vm, "sudo sha256sum /etc/serendip/serendipd.env").stdout.split()[0]
    out = again(vm, "edited")
    check(vm + ": the edited env file is left as it is, and the script says so",
          ssh(vm, "sudo sha256sum /etc/serendip/serendipd.env").stdout.split()[0] == sha and "was changed since this script wrote it: left as it is" in out)
    check(vm + ": its lines are still there", ssh(vm, "sudo grep -c '^# t017: edited by hand' /etc/serendip/serendipd.env", ok=False).stdout.strip() == "1")


def uninstall(vm):
    r, took = install(vm, "--uninstall", "--yes")
    left = ssh(vm, "sudo sh -c " + sh_quote(
        "for p in /etc/systemd/system/serendipd.service /usr/local/bin/serendipd /usr/local/bin/serendip /usr/local/bin/serendip-agent "
        "/usr/local/bin/k3s /usr/local/lib/serendip /var/lib/serendip /etc/serendip /etc/rancher/k3s /var/lib/rancher/k3s; do [ -e $p ] && echo $p; done; "
        "systemctl list-units --all --no-legend 'serendipd*' 'k3s*' | awk '{print $1}'; echo '== aside'; ls -la /var/lib/serendip.removed-*/ /var/lib/serendip.removed-*/* 2>&1; "
        "echo '== user'; getent passwd serendip")).stdout
    save("t017-%s-uninstall.txt" % vm, "$ sudo sh install.sh --uninstall --yes   (exit %d, %.1f s)\n%s%s\n== left afterwards\n%s" % (r.returncode, took, r.stdout, r.stderr, left))
    gone, aside = left.split("== aside")
    check(vm + ": --uninstall exits 0 and leaves no service, binary or K3s", r.returncode == 0 and not gone.strip(), gone.strip())
    check(vm + ": the store and the code are kept aside", "serendip.db" in aside and "setup-code" in aside)


def options(vm, want):
    """GET /v1/setup/options with the code: the machine page's data (criterion 4)."""
    code = ssh(vm, "sudo cat /var/lib/serendip/serendip.db.setup-code").stdout.strip()
    remember_code(code)
    r = ssh(vm, "curl -sS -H 'Authorization: Setup %s' http://127.0.0.1:8088/v1/setup/options" % code)
    o = json.loads(r.stdout)
    save("t017-%s-options.json" % vm, json.dumps(o, indent=1) + "\n")
    m = o.get("machine") or {}
    say(vm + ": machine:", json.dumps({k: m[k] for k in m if k != "nodes"})[:1500])
    say(vm + ": nodes:", [(x.get("name"), x.get("role") or x.get("roles"), x.get("memoryMiB") or x.get("memory")) for x in m.get("nodes") or []])
    check("%s: the machine page recommends %s" % (vm, want), (m.get("profile") or {}).get("name") == want, (m.get("profile") or {}).get("name"))
    return o


def aftersetup(vm):
    """After the console walk: criteria 2, 8, 10 (time, memory) and 16 on the VM."""
    walk = json.load(open(os.path.join(WORK, "walk.json")))
    remember_code(walk["code"])
    ssh(vm, "command -v sqlite3 >/dev/null || { sudo DEBIAN_FRONTEND=noninteractive apt-get -qq update && sudo DEBIAN_FRONTEND=noninteractive apt-get -qq install -y sqlite3 >/dev/null; }")
    pub = ssh(vm, "curl -sS http://127.0.0.1:8088/v1/setup").stdout
    say(vm + ": public GET /v1/setup:", pub)
    check(vm + ": setup is installed or done", json.loads(pub).get("state") in ("installed", "done"))
    for path in ("/v1/setup/options", "/v1/setup/session"):
        r = ssh(vm, "curl -sS -o /dev/null -w '%%{http_code}' -H 'Authorization: Setup %s' http://127.0.0.1:8088%s" % (walk["code"], path)).stdout
        check("%s: the old code on %s is refused (criterion 2)" % (vm, path), r in ("401", "403", "409"), r)
    rows = ssh(vm, "sudo sqlite3 -readonly /var/lib/serendip/serendip.db \"SELECT at, actor, interface, coalesce(policy_decision, ''), coalesce(json_extract(after, '$.state'), '') "
               "FROM audit_log WHERE kind = 'Setup' ORDER BY at, rowid\"").stdout
    say(vm + ": the Setup audit rows (at|actor|interface|decision|state):")
    for l in rows.splitlines():
        say("    " + l)
    first = ssh(vm, "sudo sqlite3 -readonly /var/lib/serendip/serendip.db \"SELECT kind, actor, interface FROM audit_log WHERE actor NOT LIKE 'serendipd%' AND actor NOT LIKE 'system%' ORDER BY at, rowid LIMIT 3\"").stdout
    say(vm + ": the first audit rows not serendipd's own:", first.replace("\n", " ; "))
    check(vm + ": the audit log starts with the setup calls, through the console (criterion 16)", first.startswith("Setup|") and "|console" in first.splitlines()[0], first.splitlines()[:1])
    log = ssh(vm, "sudo journalctl -u serendipd -o cat --no-pager").stdout
    audit = ssh(vm, "sudo sqlite3 -readonly /var/lib/serendip/serendip.db 'SELECT * FROM audit_log'").stdout
    for name, value in (("password", walk["password"]), ("setup code", walk["code"])):
        check("%s: the %s is in neither serendipd's journal nor the audit log" % (vm, name), value not in log and value not in audit, (log.count(value), audit.count(value)))
    ev = os.path.join(WORK, "evidence-walk")
    pages = "".join(open(os.path.join(ev, "text", n), encoding="utf-8").read() for n in sorted(os.listdir(os.path.join(ev, "text"))))
    check(vm + ": neither is on any page the walk saw", walk["password"] not in pages and walk["code"] not in pages)
    time.sleep(120)  # idle a little after setup
    mem = ssh(vm, "ps -o rss=,etimes= -C serendipd; free -m | sed -n 1,2p; sudo k3s kubectl top node --no-headers 2>&1; "
              "sudo k3s kubectl top pod -A --no-headers 2>/dev/null | awk '{s+=$4} END {print \"pods total: \" s \" Mi\"}'").stdout
    rss = mem.split()[0]
    say(vm + ": memory after setup: serendipd RSS %d MiB;" % (int(rss) // 1024), mem.replace("\n", " | "))
    save("t017-%s-after-setup.txt" % vm, "public GET /v1/setup: %s\n\nSetup audit rows (at|actor|interface|decision|state):\n%s\nfirst rows not serendipd's own:\n%s\nmemory after setup (ps rss KiB, etimes s; free -m; kubectl top):\n%s" % (pub, rows, first, mem))


STAGES = {"aftersetup": aftersetup, "options": options, "serve": serve, "dryrun": dryrun, "busyport": busyport, "installed": installed, "again": again, "edit": edit, "uninstall": uninstall}

if __name__ == "__main__":
    stage, args = sys.argv[1], sys.argv[2:]
    t = time.time()
    say("=== stage", stage, *args)
    STAGES[stage](*args)
    say("=== %s %s took %d s; failures: %s" % (stage, " ".join(args), time.time() - t, failures or "none"))
    sys.exit(1 if failures else 0)
