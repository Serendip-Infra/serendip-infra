"""Spec 038 T001 item 2: is a copy of OpenBao's folder sound after a stop, and after a seal?

    python t001-2-openbao-copy.py [ROUNDS]

Throwaway containers only (t038-*), no cluster. Four writers write without
pause. Each round stops or seals OpenBao, copies its folder to a new volume,
starts another OpenBao on the copy, unseals it with the old key and compares
every value with what was acknowledged before the copy began. "live" copies
with neither, for comparison.
"""
import json, secrets, subprocess, sys, threading, time, urllib.error, urllib.request

ROUNDS = int(sys.argv[1]) if len(sys.argv) > 1 else 20
IMAGE = "quay.io/openbao/openbao:2.7.1"
SRC, DST, MAIN, COPY = "t038-src", "t038-dst", "t038-main", "t038-copy"
HCL = 'storage "pebbledb" { path = "/openbao/data" }\nlistener "tcp" { address = "0.0.0.0:8200" tls_disable = true }\n'
PORT = {MAIN: 18200, COPY: 18201}


def sh(*a, ok=True):
    r = subprocess.run(a, capture_output=True, text=True)
    if ok and r.returncode:
        raise SystemExit("%s\n%s%s" % (a, r.stdout, r.stderr))
    return r.stdout


def call(name, method, path, body=None, token=None, timeout=5):
    req = urllib.request.Request("http://127.0.0.1:%d/v1/%s" % (PORT[name], path), method=method,
                                 data=None if body is None else json.dumps(body).encode(), headers={"X-Vault-Token": token} if token else {})
    with urllib.request.urlopen(req, timeout=timeout) as r:
        raw = r.read()
    return json.loads(raw) if raw else {}


def start(name, volume):
    sh("docker", "run", "-d", "--name", name, "--memory", "256m", "-p", "127.0.0.1:%d:8200" % PORT[name], "-v", volume + ":/openbao/data",
       "-e", "HCL=" + HCL, "--entrypoint", "sh", IMAGE, "-c", 'printf "%s" "$HCL" >/tmp/s.hcl; exec bao server -config=/tmp/s.hcl')


def answering(name, limit=60):
    end = time.time() + limit
    while time.time() < end:
        try:
            return call(name, "GET", "sys/seal-status")
        except (OSError, urllib.error.URLError):
            time.sleep(0.05)
    raise SystemExit(name + " doesn't answer:\n" + subprocess.run(["docker", "logs", "--tail", "20", name], capture_output=True, text=True).stderr)


def clean():
    sh("docker", "rm", "-f", MAIN, COPY, ok=False)
    sh("docker", "volume", "rm", "-f", SRC, DST, ok=False)


def copy():
    sh("docker", "volume", "rm", "-f", DST)
    t = time.time()
    sh("docker", "run", "--rm", "-v", SRC + ":/from:ro", "-v", DST + ":/to", "--user", "0", "--entrypoint", "sh", IMAGE, "-c", "cp -a /from/. /to/ && chown 100:1000 /to")
    return time.time() - t


acked, tried, lock, quit_ = {}, {}, threading.Lock(), threading.Event()


def writer(n):
    i = 0
    while not quit_.is_set():
        key, i = "w%d-%d" % (n, i % 60), i + 1
        with lock:
            seq = tried.get(key, 0) + 1
            tried[key] = seq
        try:
            call(MAIN, "POST", "secret/data/" + key, {"data": {"seq": seq, "pad": secrets.token_hex(200)}}, ROOT)
            with lock:
                acked[key] = seq
        except (OSError, urllib.error.URLError):
            time.sleep(0.02)


clean()
try:
    sh("docker", "volume", "create", SRC)
    sh("docker", "run", "--rm", "-v", SRC + ":/d", "--user", "0", "--entrypoint", "chown", IMAGE, "100:1000", "/d")
    start(MAIN, SRC)
    answering(MAIN)
    init = call(MAIN, "PUT", "sys/init", {"secret_shares": 1, "secret_threshold": 1}, timeout=30)
    KEY, ROOT = init["keys"][0], init["root_token"]
    call(MAIN, "PUT", "sys/unseal", {"key": KEY})
    call(MAIN, "POST", "sys/mounts/secret", {"type": "kv", "options": {"version": "2"}}, ROOT)
    for n in range(4):
        threading.Thread(target=writer, args=(n,), daemon=True).start()
    time.sleep(5)
    result = {}
    for how, rounds in (("stop", ROUNDS), ("seal", ROUNDS), ("live", ROUNDS)):
        bad, outages, checked = [], [], 0
        for r in range(rounds):
            time.sleep(0.7)
            t0 = time.time()
            if how == "stop":
                sh("docker", "stop", MAIN)
            elif how == "seal":
                call(MAIN, "PUT", "sys/seal", token=ROOT, timeout=30)
            with lock:
                before = dict(acked)
            copy()
            if how == "stop":
                sh("docker", "start", MAIN)
                answering(MAIN)
            if how != "live":
                call(MAIN, "PUT", "sys/unseal", {"key": KEY}, timeout=30)
                outages.append(time.time() - t0)
            # The copy, on its own.
            wrong = []
            start(COPY, DST)
            try:
                answering(COPY, 20)
                if call(COPY, "PUT", "sys/unseal", {"key": KEY}, timeout=30).get("sealed"):
                    wrong.append("still sealed")
                end = time.time() + 20
                while call(COPY, "GET", "sys/seal-status").get("sealed") and time.time() < end:
                    time.sleep(0.1)
                for k, seq in before.items():
                    try:
                        got = call(COPY, "GET", "secret/data/" + k, token=ROOT)["data"]["data"]["seq"]
                        if got < seq:
                            wrong.append("%s: %d, acknowledged %d" % (k, got, seq))
                    except (OSError, urllib.error.URLError, KeyError, TypeError) as e:
                        wrong.append("%s: %s" % (k, e))
                    checked += 1
            except SystemExit as e:
                wrong.append(str(e)[-600:])
            sh("docker", "rm", "-f", COPY)
            if wrong:
                bad.append((r, len(wrong), wrong[:2]))
        result[how] = len(bad)
        o = sorted(outages)
        print("%s: %d rounds, %d bad, %d values compared%s" % (how, rounds, len(bad), checked,
              ", closed for %.2f s median, %.2f s worst (with this script's own container starts)" % (o[len(o) // 2], o[-1]) if o else ""), flush=True)
        for b in bad[:5]:
            print("  round %d: %d wrong, such as %s" % b, flush=True)
    quit_.set()
    print("writes acknowledged:", sum(acked.values()))
finally:
    quit_.set()
    clean()
