"""Spec 034 T010, the live check: gateway listeners and apps over HTTPS.

    python -I t010-live.py WORKDIR STAGE...

Stages, in order: release setting deploy signin on serendip-https gens
(restart) gens check off signin serendip-http clean
- signin: the admin's token, taken before port 80 closes to sign-in's
  route (until T012 moves it to https) and held by this invocation.
- release: the spikes' field manager (t034-spike) gives up the Gateway's
  listeners and the GatewayParameters' 443, so what's left is serendipd's.
- setting: as the admin, PUT /v1/platform/https (t034.test, an own domain,
  the internal CA); waits for the certificates, and records the status:
  the console's step stops it (NotSupported) until T011.
- deploy: an nginx Component with port 80 exposed, and a Deployment
  (T002's stage), waiting for its http URL.
- on / check / off: `go test ./cmd/serendipd -run Live` with
  SERENDIP_HTTPS_LIVE set to the stage: on applies the gateway's and the
  DataPlane's HTTPS shapes through the providers and checks the traffic,
  check only checks, off goes back and checks plain HTTP. Then the objects.
- serendip-https / serendip-http: the Deployment's endpoints as serendipd
  reports them, once Ready with URLs of that scheme, and how long it took.
- gens: the Gateway's, GatewayParameters' and DataPlane's generation and
  resourceVersion (before and after a serendipd restart, run by hand).
- clean: T002's clean stage.

The cluster is serendip-t034 and its serendipd on 127.0.0.1:8098 (T010's
build). Sign-in goes through port 80, so stages that call the API run
before `on` or after `off`, or with the token one invocation holds.
"""
import importlib.util, json, os, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("t002", os.path.join(HERE, "t002-spike.py"))
argv, sys.argv = sys.argv, [sys.argv[0], sys.argv[1]]  # t002's stages don't run: only its helpers load
t002 = importlib.util.module_from_spec(spec)
spec.loader.exec_module(t002)
sys.argv = argv
say, kubectl, kjson, api, until, facts = t002.say, t002.kubectl, t002.kjson, t002.api, t002.until, t002.facts
REPO, KC = t002.REPO, t002.KC


def write(name, title, obj):
    path = os.path.join(HERE, "t010-" + name)
    with open(path, "a", encoding="utf-8", newline="\n") as f:
        f.write("# ---- %s (%s)\n%s\n\n" % (title, time.strftime("%Y-%m-%d %H:%M:%S"), obj if isinstance(obj, str) else json.dumps(obj, indent=1)))
    say("wrote", path, "-", title)


def release():
    for kind in ("Gateway", "GatewayParameters"):
        group = "gateway.networking.k8s.io/v1" if kind == "Gateway" else "gateway.kgateway.dev/v1alpha1"
        doc = "apiVersion: %s\nkind: %s\nmetadata: {name: serendip-external, namespace: kgateway-system}\n" % (group, kind)
        out = kubectl("apply", "--server-side", "--force-conflicts", "--field-manager", "t034-spike", "-f", "-", stdin=doc).strip()
        write("objects.txt", "release: %s applied empty as t034-spike (%s)" % (kind, out), managers(kind))


def release_dataplane():
    """T002's restore put `http` back with kubectl patch, whose manager still owns it: serendipd's apply can't drop it."""
    before = dataplane_managers()
    out = kubectl("patch", "dataplane", "default", "-n", "openchoreo-control-plane", "--type", "json",
                  "-p", '[{"op":"remove","path":"/spec/gateway/ingress/external/http"}]').strip()
    write("objects.txt", "release: the DataPlane's http block, owned by T002's kubectl-patch, removed by hand (%s)" % out,
          {"before": before, "after": dataplane_managers()})


def dataplane_managers():
    o = kjson("get", "dataplane", "-n", "openchoreo-control-plane", "default", "--show-managed-fields")
    return {"managers": {m["manager"]: list(m.get("fieldsV1", {}).get("f:spec", {}).get("f:gateway", {}).get("f:ingress", {}).get("f:external", {}).keys())
                         for m in o["metadata"]["managedFields"]},
            "spec.gateway": o["spec"]["gateway"]}


def managers(kind):
    o = kjson("get", kind.lower(), "-n", "kgateway-system", "serendip-external", "--show-managed-fields")
    return {"managers": [m["manager"] for m in o["metadata"]["managedFields"]],
            "spec": o["spec"].get("listeners") if kind == "Gateway" else o["spec"]}


def https_status():
    v = api("GET", "/v1/platform/https")
    return {"spec": v["spec"], "generation": v["generation"], "observedGeneration": v["status"].get("observedGeneration"),
            "conditions": {c["type"]: "%s %s: %s" % (c["status"], c.get("reason", ""), c.get("message", "")) for c in v["status"].get("conditions") or []},
            "certificates": [{k: c.get(k) for k in ("name", "dnsNames", "source", "notAfter")} for c in v["status"].get("certificates") or []]}


def setting():
    st = api("PUT", "/v1/platform/https", {"domainSource": "ownDomain", "domain": "t034.test", "certificateSource": "internalCA"})
    say("stored, generation", st["generation"])

    def certs_ready():
        s = https_status()
        c = s["conditions"].get("CertificatesReady", "")
        return s if s["observedGeneration"] == st["generation"] and c.startswith("True") else None
    write("status.txt", "the HTTPS setting's status once its certificates are served", until("the certificates", certs_ready, 300, 5))


def go_live(stage):
    env = dict(os.environ, SERENDIP_HTTPS_LIVE=stage, SERENDIP_KUBECONFIG=KC)
    r = subprocess.run(["go", "test", "./cmd/serendipd", "-run", "TestHTTPSGatewayAndApps_Live", "-count=1", "-v", "-timeout", "10m"],
                       cwd=REPO, env=env, capture_output=True, text=True)
    write("traffic.txt", "SERENDIP_HTTPS_LIVE=%s go test ./cmd/serendipd -run Live -v (exit %d)" % (stage, r.returncode), r.stdout + r.stderr)
    objects(stage)
    if r.returncode:
        raise SystemExit("the live test failed: see t010-traffic.txt")


def objects(when):
    g = kjson("get", "gateway", "-n", "kgateway-system", "serendip-external")
    write("objects.txt", "after %s: the Gateway" % when, {
        "generation": g["metadata"]["generation"], "spec.listeners": g["spec"]["listeners"],
        "status.conditions": {c["type"]: "%s %s" % (c["status"], c["reason"]) for c in g["status"].get("conditions") or []},
        "status.listeners": [{"name": l["name"], "attachedRoutes": l["attachedRoutes"],
                              "conditions": {c["type"]: "%s %s" % (c["status"], c["reason"]) for c in l["conditions"]}}
                             for l in g["status"].get("listeners") or []]})
    write("objects.txt", "after %s: GatewayParameters and the Service" % when, {
        "parameters": kjson("get", "gatewayparameters", "-n", "kgateway-system", "serendip-external")["spec"],
        "service": kubectl("get", "svc", "-n", "kgateway-system", "serendip-external", "--no-headers").strip()})
    side = {}
    for kind, ns, name in (("tlsroute", "kgateway-system", "serendip-console"), ("httproute", "kgateway-system", "serendip-https-redirect"),
                           ("service", "kgateway-system", "serendip-console"), ("endpointslice", "kgateway-system", "serendip-console"),
                           ("referencegrant", "serendip-system", "serendip-external-certificates")):
        r = subprocess.run(["kubectl", "--kubeconfig", KC, "get", kind, "-n", ns, name, "-o", "json"], capture_output=True, text=True)
        if r.returncode:
            side[kind] = r.stderr.strip()
            continue
        o = json.loads(r.stdout)
        keep = {k: o.get(k) for k in ("spec", "addressType", "endpoints", "ports") if o.get(k) is not None}
        if o.get("status", {}).get("parents"):
            keep["status.parents"] = [{"parentRef": p["parentRef"], "conditions": {c["type"]: "%s %s" % (c["status"], c["reason"]) for c in p["conditions"]}}
                                      for p in o["status"]["parents"]]
        side[kind] = keep
    write("objects.txt", "after %s: what the HTTPS shape adds" % when, side)
    write("objects.txt", "after %s: the DataPlane's gateway and the app's route" % when,
          {"dataplane": kjson("get", "dataplane", "-n", "openchoreo-control-plane", "default")["spec"]["gateway"],
           "routes": [{k: r[k] for k in ("hostnames", "parentRefs", "status.parents")} for r in t002.routes()]})


def signin_forwarded():
    """The admin's token through a port-forward to ThunderID, while port 80 is closed to sign-in's route."""
    pf = subprocess.Popen(["kubectl", "--kubeconfig", KC, "port-forward", "-n", "serendip-identity", "svc/thunderid-service", "18090:8090"],
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    try:
        until("the port-forward", lambda: "Forwarding" in (pf.stdout.readline() or ""), 30, 0)
        pw = open(os.path.join(t002.STATE, "admin-password.txt")).read().strip()
        tok, why = t002.sign_in("http://127.0.0.1:18090", "admin", pw)
        if not tok:
            raise SystemExit("admin can't sign in through the port-forward: " + why)
        t002._TOKEN[:] = [tok]
        say("signed in through a port-forward to ThunderID")
    finally:
        pf.terminate()


def serendip(scheme):
    """The Deployment as Serendip reports it, once Ready with a URL of scheme; how long that took from the stage's start."""
    t0 = time.time()

    def settled():
        d = api("GET", "/v1/deployments/" + facts()["deployment"])
        ok = any(c["type"] == "Ready" and c["status"] == "True" for c in d.get("status", {}).get("conditions") or [])
        eps = d.get("status", {}).get("endpoints") or []
        return d if ok and eps and all(e["url"].startswith(scheme + "://") for e in eps) else None
    d = until("the Deployment Ready with %s endpoints" % scheme, settled, 300, 2)
    say("Serendip reports %s after %.0f s" % (scheme, time.time() - t0))
    write("serendip.txt", "the Deployment's endpoints and Ready in Serendip, %.0f s after the stage started" % (time.time() - t0), {
        "endpoints": d.get("status", {}).get("endpoints"),
        "Ready": next(("%s %s: %s" % (c["status"], c.get("reason"), c.get("message")) for c in d["status"].get("conditions") or [] if c["type"] == "Ready"), None)})


def gens():
    out = {}
    for kind, ns in (("gateway", "kgateway-system"), ("gatewayparameters", "kgateway-system")):
        m = kjson("get", kind, "-n", ns, "serendip-external")["metadata"]
        out[kind] = {"generation": m["generation"], "resourceVersion": m["resourceVersion"]}
    m = kjson("get", "dataplane", "-n", "openchoreo-control-plane", "default")["metadata"]
    out["dataplane"] = {"generation": m["generation"], "resourceVersion": m["resourceVersion"]}
    log = os.path.join(t002.STATE, "serendipd.log")
    out["serendipd started"] = [l for l in open(log, errors="replace").read().splitlines() if "listening" in l or "all capabilities ready" in l][-2:]
    write("restart.txt", "generations and resourceVersions", out)


STAGES = {"signin": t002.token, "signin-forwarded": signin_forwarded, "release": release, "release-dataplane": release_dataplane, "setting": setting, "deploy": t002.deploy, "on": lambda: go_live("on"), "check": lambda: go_live("check"),
          "off": lambda: go_live("off"), "serendip-https": lambda: serendip("https"), "serendip-http": lambda: serendip("http"), "gens": gens, "clean": t002.clean}
for s in sys.argv[2:]:
    say("== stage", s)
    STAGES[s]()
