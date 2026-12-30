#!/usr/bin/env python3
"""Scales the staging cluster by its use. Runs on stage-1 (docs/guides/staging.md); scripts/staging.sh idle puts it there.

Each minute it reads what went through the gateway's HTTPS port. The console's traffic is still encrypted there, so it's
connections and bytes, not requests. Measured 2026-12-30: at rest no new connections; a visit makes about 10; a tab
forgotten in the background about 12 KB a minute, one in front over 100 KB. Used: the workers up to the size set by "staging.sh scale" are started. Not used for WORKERS_AFTER
minutes: their apps move to stage-1 and they stop. Not used for ALL_AFTER minutes: stage-1 stops too.

A worker that is off also gets Kubernetes' out-of-service taint, whoever stopped it, so its apps move to one that's on.
"""
import json, os, re, subprocess, time, urllib.request

CONNECTIONS = int(os.environ.get("CONNECTIONS", 2))  # new ones in a minute, or
KILOBYTES = int(os.environ.get("KILOBYTES", 50))  # sent in a minute: somebody is there
WORKERS_AFTER = float(os.environ.get("WORKERS_AFTER", 60))
ALL_AFTER = float(os.environ.get("ALL_AFTER", 240))
EVERY = 60
OUT = "node.kubernetes.io/out-of-service"
MARK = "staging-idle"  # on a Node this program cordoned
META = "http://metadata.google.internal/computeMetadata/v1/"


def get(url, headers=None, method="GET"):
    with urllib.request.urlopen(urllib.request.Request(url, headers=headers or {}, method=method), timeout=15) as r:
        return r.read().decode()


def meta(path, default=None):
    try:
        return get(META + path, {"Metadata-Flavor": "Google"})
    except urllib.error.HTTPError as e:
        if e.code == 404 and default is not None:
            return default
        raise


def kubectl(*a, timeout=60):
    r = subprocess.run(["k3s", "kubectl", *a], capture_output=True, text=True, timeout=timeout)
    if r.returncode:
        raise RuntimeError("kubectl %s: %s" % (a[0], r.stderr.strip()[:300]))
    return r.stdout


def say(text):
    print(text, flush=True)


class Google:
    def __init__(self):
        zone = meta("instance/zone")  # projects/NUMBER/zones/ZONE
        self.base = "https://compute.googleapis.com/compute/v1/projects/%s/zones/%s/instances/" % (meta("project/project-id"), zone.rsplit("/", 1)[1])

    def call(self, vm, action="", method="GET"):
        token = json.loads(meta("instance/service-accounts/default/token"))["access_token"]
        return json.loads(get(self.base + vm + action, {"Authorization": "Bearer " + token, "Content-Length": "0"}, method))

    def status(self, vm):
        return self.call(vm)["status"]


def traffic():
    """The connections to the HTTPS port and the bytes sent on it since each of the gateway's pods started."""
    found = {}
    for p in json.loads(kubectl("-n", "kgateway-system", "get", "pods", "-o", "json"))["items"]:
        ip = p["status"].get("podIP")
        if p["metadata"]["name"].startswith("serendip-external") and ip:
            text = get("http://%s:9091/metrics" % ip)
            found[p["metadata"]["name"]] = [
                sum(map(int, re.findall(r'^envoy_listener_downstream_cx_total\{[^}]*_443"\} (\d+)', text, re.M))),
                sum(map(int, re.findall(r'^envoy_(?:tcp_\w+|http)_downstream_cx_tx_bytes_total\{(?![^}]*"(?:admin|prometheus|ingress_http)")[^}]*\} (\d+)', text, re.M)))]
    return found


def grown(now, last):
    """What was added since last: a pod that started again counts from 0."""
    out = [0, 0]
    for pod, counts in now.items():
        before = last.get(pod, [0, 0])
        for i in (0, 1):
            out[i] += counts[i] - before[i] if counts[i] >= before[i] else counts[i]
    return out


def nodes():
    """The workers' Nodes by machine name (stage-2 ...)."""
    out = {}
    for n in json.loads(kubectl("get", "nodes", "-o", "json"))["items"]:
        vm = n["metadata"]["name"].split(".")[0]
        if vm != "stage-1":
            out[vm] = {"name": n["metadata"]["name"], "ready": any(c["type"] == "Ready" and c["status"] == "True" for c in n["status"]["conditions"]),
                       "out": any(t["key"] == OUT for t in n["spec"].get("taints", [])), "mark": MARK in n["metadata"].get("labels", {})}
    return out


def tidy(google, all_nodes):
    for vm, n in all_nodes.items():
        if n["ready"] and n["out"]:
            kubectl("taint", "node", n["name"], OUT + "-")
            say("%s is back" % vm)
        elif not n["ready"] and not n["out"] and google.status(vm) == "TERMINATED":
            kubectl("taint", "node", n["name"], OUT + "=nodeshutdown:NoExecute")
            say("%s is off: its apps move" % vm)
    return all_nodes


def grow(google, all_nodes, size):
    for vm in sorted(all_nodes):
        if int(vm.split("-")[1]) > size:
            continue
        n = all_nodes[vm]
        if n["ready"] and n["mark"] and google.status(vm) == "RUNNING":  # not one that's still stopping
            kubectl("uncordon", n["name"])
            kubectl("label", "node", n["name"], MARK + "-")
            say("%s takes apps again" % vm)
        elif not n["ready"] and google.status(vm) == "TERMINATED":
            google.call(vm, "/start", "POST")
            say("%s is starting" % vm)


def shrink(google, all_nodes):
    on = [vm for vm in sorted(all_nodes) if all_nodes[vm]["ready"]]
    for vm in on:  # all of them first, so no app moves from one to the next
        kubectl("cordon", all_nodes[vm]["name"])
        kubectl("label", "node", all_nodes[vm]["name"], MARK + "=1", "--overwrite")
    for vm in on:
        try:
            kubectl("drain", all_nodes[vm]["name"], "--ignore-daemonsets", "--delete-emptydir-data", "--timeout=60s", timeout=90)
        except (RuntimeError, subprocess.TimeoutExpired) as e:
            say("%s: not everything moved, stopping it anyway: %s" % (vm, e))
        google.call(vm, "/stop", "POST")
        say("%s is stopping" % vm)


def main():
    google, last, asked, used = None, None, None, time.monotonic()
    say("workers stop after %g minutes without use, everything after %g" % (WORKERS_AFTER, ALL_AFTER))
    while True:
        try:
            google = google or Google()
            now = traffic()
            connections, sent = grown(now, last) if last is not None else (0, 0)
            last = now
            busy = connections >= CONNECTIONS or sent >= KILOBYTES * 1000
            quiet = (time.monotonic() - used) / 60
            if busy and quiet > 5:
                say("used again after %d minutes: %d connections, %d KB" % (quiet, connections, sent / 1000))
            before, asked = asked, meta("instance/attributes/asked", "0")
            if busy or before not in (None, asked):  # somebody is there, or scaled it by hand
                used = time.monotonic()
            idle = (time.monotonic() - used) / 60
            workers = tidy(google, nodes())
            if busy:
                grow(google, workers, int(meta("instance/attributes/size", "7")))
            elif idle >= ALL_AFTER:
                say("not used for %d minutes: everything stops" % idle)
                shrink(google, workers)
                subprocess.run(["systemctl", "poweroff"], check=True)
                return
            elif idle >= WORKERS_AFTER and any(n["ready"] for n in workers.values()):
                say("not used for %d minutes: the workers stop" % idle)
                shrink(google, workers)
            elif idle < WORKERS_AFTER and any(n["ready"] and n["mark"] for n in workers.values()):
                grow(google, workers, int(meta("instance/attributes/size", "7")))
        except Exception as e:  # the next minute tries again
            say("%s: %s" % (type(e).__name__, e))
        time.sleep(EVERY)


if __name__ == "__main__":
    main()
