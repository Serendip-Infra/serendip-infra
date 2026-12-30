"""Spec 040 T017: serendipd's idle memory and CPU before and after the spec, on a throwaway kind cluster.

    python idle.py WORKDIR up                     the cluster serendip-t017, installed by old/serendipd
    python idle.py WORKDIR run old|new STORE      (re)start that build on the Docker volume t017-STORE
    python idle.py WORKDIR copy FROM TO           copies a store while nothing runs on it
    python idle.py WORKDIR sample LABEL N EVERY   N samples, EVERY seconds apart, appended to WORKDIR/idle.txt
    python idle.py WORKDIR api METHOD PATH [JSON]
    python idle.py WORKDIR down                   deletes the container and the cluster

WORKDIR has old/serendipd and new/serendipd, built for Linux, both with the same
console in them. serendipd runs in a container of its own beside the node, so its
memory is counted as Linux counts it. The API key is random and stays in WORKDIR.
"""
import base64, json, os, secrets, subprocess, sys, time

W = os.path.abspath(sys.argv[1]).replace("\\", "/")
CLUSTER, BOX, NODE, NS = "serendip-t017", "t017-serendipd", "serendip-t017-control-plane", "serendip-identity"
HELM = "alpine/helm:3.16.4"
KC = W + "/kc-t017"


def run(*a, stdin=None, ok=True):
    r = subprocess.run(a, input=stdin, capture_output=True)
    if ok and r.returncode:
        sys.exit("%s: %s" % (" ".join(a[:4]), (r.stderr or r.stdout).decode("utf-8", "replace")[:800]))
    return r.stdout.decode("utf-8", "replace")


def key():
    p = W + "/key"
    if not os.path.exists(p):
        open(p, "w").write(secrets.token_hex(24))
    return open(p).read()


def kube(*a, stdin=None, ok=True):
    return run("kubectl", "--kubeconfig", KC, *a, stdin=stdin, ok=ok)


def api(method, path, body=None):
    """Asked from inside the container, where serendipd listens on loopback only."""
    a = ["docker", "run", "--rm", "-i", "--network", "container:" + BOX, "curlimages/curl:latest", "-s", "-K", "-", "-X", method, "http://127.0.0.1:8088" + path]
    conf = 'header = "Authorization: Bearer %s"\n' % key()
    if body:
        conf += 'header = "Content-Type: application/json"\ndata = %s\n' % json.dumps(json.dumps(body))
    return run(*a, stdin=conf.encode(), ok=False)


def up():
    cfg = "kind: Cluster\napiVersion: kind.x-k8s.io/v1alpha4\nnodes:\n- role: control-plane\n"
    run("kind", "create", "cluster", "--name", CLUSTER, "--image", "kindest/node:v1.34.0", "--config", "-", "--kubeconfig", KC, "--wait", "180s", stdin=cfg.encode())
    open(W + "/kc-t017-internal", "w", newline="\n").write(run("kind", "get", "kubeconfig", "--internal", "--name", CLUSTER))
    # as an install from before the setup wizard: the administrator's Secret is there first
    kube("create", "namespace", NS)
    kube("apply", "-f", "-", stdin=json.dumps({"apiVersion": "v1", "kind": "Secret", "metadata": {"name": "serendip-identity-admin", "namespace": NS, "labels": {"app.kubernetes.io/managed-by": "serendip"}},
         "data": {"password": base64.b64encode(("T017-" + secrets.token_urlsafe(18)).encode()).decode()}}).encode())
    start("old", "store")


def stop():
    run("docker", "stop", "-t", "20", BOX, ok=False)
    run("docker", "rm", "-f", BOX, ok=False)


def copy(a, b):
    stop()
    run("docker", "volume", "rm", "t017-" + b, ok=False)
    run("docker", "run", "--rm", "-v", "t017-%s:/a:ro" % a, "-v", "t017-%s:/b" % b, "--entrypoint", "cp", HELM, "-a", "/a/.", "/b/")


def start(build, store):
    stop()
    run("docker", "run", "-d", "--name", BOX, "--network", "kind", "-v", W + "/" + build + ":/b:ro", "-v", "t017-" + store + ":/s", "-v", W + "/kc-t017-internal:/kc:ro",
        "-e", "SERENDIP_KUBECONFIG=/kc", "-e", "SERENDIP_DB_PATH=/s/serendipd.db", "-e", "SERENDIP_OPENBAO_CREDENTIALS_PATH=/s/openbao.json", "-e", "SERENDIP_ADDR=127.0.0.1:8088",
        "-e", "SERENDIP_API_KEYS=" + key() + ":t017", "--entrypoint", "/b/serendipd", HELM)
    print("started", build, "on", store)


def reading():
    st = {l.split(":")[0]: l.split()[1] for l in run("docker", "exec", BOX, "cat", "/proc/1/status").splitlines() if l.startswith(("VmRSS", "RssAnon", "RssFile"))}
    f = run("docker", "exec", BOX, "cat", "/proc/1/stat").rsplit(")", 1)[1].split()
    # ThunderID: its container's own cgroup, through the node
    cid = run("docker", "exec", NODE, "crictl", "ps", "-q", "--name", "thunderid").split()[0]
    g = run("docker", "exec", NODE, "sh", "-c", "d=$(find /sys/fs/cgroup -type d -name '*%s*' | head -1); cat $d/memory.current; grep usage_usec $d/cpu.stat" % cid).split()
    return {"rss": int(st["VmRSS"]), "anon": int(st["RssAnon"]), "file": int(st["RssFile"]), "ticks": int(f[11]) + int(f[12]), "tid_mem": int(g[0]) // 1024, "tid_us": int(g[2]), "t": time.time()}


def sample(label, n, every):
    rows = []
    for i in range(n):
        rows.append(reading())
        if i < n - 1:
            time.sleep(every)
    med = lambda k: sorted(r[k] for r in rows)[len(rows) // 2]
    dt = rows[-1]["t"] - rows[0]["t"]
    line = "%s %s: RSS %.1f MiB (%.1f-%.1f), anonymous %.1f, file %.1f; CPU %.2f%% of a core over %d s; ThunderID %.1f MiB, %.2f%%" % (
        time.strftime("%Y-%m-%d %H:%M"), label, med("rss") / 1024, min(r["rss"] for r in rows) / 1024, max(r["rss"] for r in rows) / 1024, med("anon") / 1024, med("file") / 1024,
        (rows[-1]["ticks"] - rows[0]["ticks"]) / dt, dt, med("tid_mem") / 1024, (rows[-1]["tid_us"] - rows[0]["tid_us"]) / 1e4 / dt)
    print(line)
    open(W + "/idle.txt", "a", newline="\n").write(line + "\n")


def down():
    stop()
    run("kind", "delete", "cluster", "--name", CLUSTER, "--kubeconfig", KC)
    for v in run("docker", "volume", "ls", "-q", "--filter", "name=^t017-").split():
        run("docker", "volume", "rm", v)


if __name__ == "__main__":
    c, a = sys.argv[2], sys.argv[3:]
    if c == "up": up()
    elif c == "run": start(*a)
    elif c == "copy": copy(*a)
    elif c == "sample": sample(a[0], int(a[1]), float(a[2]))
    elif c == "api": print(api(a[0], a[1], json.loads(a[2]) if a[2:] else None))
    elif c == "down": down()
