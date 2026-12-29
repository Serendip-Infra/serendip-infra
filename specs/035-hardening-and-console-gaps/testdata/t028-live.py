"""Spec 035 T028: direct changes and the closed API on a real cluster (criterion 12).

    T024_NODE_PORT=30081 T024_PREFIX=t028 python t028-live.py WORKDIR STAGE...

T027's stages (t027-live.py) and the life of the platform, and these:

  none      Serendip's own life left nothing to report
  direct    while only warning: what kubectl changes is reported, and what Serendip writes over isn't any more
  relabel   the API's pod relabelled: PlatformAPIClosed turns False and names it, and True once it's gone
"""
import os, sys
_t027 = os.path.join(os.path.dirname(os.path.abspath(__file__)), "t027-live.py")
exec(compile(open(_t027, encoding="utf-8").read().split('\nif __name__ == "__main__":')[0], _t027, "exec"))
P = "openchoreo-control-plane"


def changes():
    return api("GET", PATH + "/changes")["changes"]


def none():
    t0 = time.time()
    c = changes()
    took = time.time() - t0
    n = sum(len(kjson("get", k, "-A")["items"]) for k in kube("api-resources", "--api-group=openchoreo.dev", "--verbs=list", "-o", "name").stdout.split())
    check("nothing to report among the platform's %d objects (%.1f s)" % (n, took), n > 20 and c == [], c)


def direct():
    f = facts()
    api("PUT", PATH, {"mode": "report"})
    reaches("only warning", "report", "False ReportOnly")
    label = lambda o: (o["metadata"].get("labels") or {}).get("serendip.dev/id")
    name = lambda kind, id: next(o["metadata"]["name"] for o in kjson("get", kind, "-n", P)["items"] if label(o) == id)
    comp, bind = name("components.openchoreo.dev", f["component"]), name("releasebindings.openchoreo.dev", f["deployment"])
    kube("label", "components.openchoreo.dev", comp, "-n", P, "t028=x")
    kube("patch", "releasebindings.openchoreo.dev", bind, "-n", P, "--type", "merge", "-p", '{"spec":{"state":"Undeploy"}}')
    kube("create", "-f", "-", stdin=json.dumps({"apiVersion": "openchoreo.dev/v1alpha1", "kind": "DeploymentPipeline", "metadata": {"name": "t028-hand", "namespace": P}, "spec": {"promotionPaths": []}}))
    got = {(c["object"]["kind"], c["object"]["name"]): c for c in changes()}
    for c in got.values():
        say("reported:", json.dumps(c))
    c = got.get(("Component", comp), {})
    check("the label", c.get("tool") == "kubectl-label" and c["fields"] == ["metadata.labels.t028"] and c["resource"] == {"kind": "Component", "id": f["component"], "name": "web", "exists": True}, c)
    c = got.get(("DeploymentPipeline", "t028-hand"), {})
    check("the object made by hand", c.get("tool") == "kubectl-create" and "resource" not in c, c)
    check("the app's state", ("ReleaseBinding", bind) in got or kjson("get", "releasebindings.openchoreo.dev", bind, "-n", P)["spec"].get("state") == "Active", list(got))
    until("Serendip writes the state again", lambda: ("ReleaseBinding", bind) not in {(c["object"]["kind"], c["object"]["name"]) for c in changes()}, 90, 2)
    say("PASS and once Serendip wrote it again, it isn't reported")
    kube("delete", "deploymentpipelines.openchoreo.dev", "t028-hand", "-n", P)
    kube("label", "components.openchoreo.dev", comp, "-n", P, "t028-")
    check("undone by hand, they leave nothing", changes() == [], changes())
    api("PUT", PATH, {"mode": "enforce"})
    reaches("enforcing again", "enforce", "True Enforced")


def closed(want, limit=75):
    t0 = time.time()

    def look():
        c = next(c for c in protection()["status"]["conditions"] if c["type"] == "PlatformAPIClosed")
        return c if c["status"] == want else None
    c = until("PlatformAPIClosed " + want, look, limit, 1)
    say("PASS PlatformAPIClosed is %s (%.0f s): %s: %s" % (want, time.time() - t0, c["reason"], c["message"]))
    return c


def relabel():
    closed("True")
    pod = next(x["metadata"]["name"] for x in kjson("get", "pods", "-n", P, "-l", "app.kubernetes.io/component=api-server")["items"])
    kube("label", "pod", pod, "-n", P, "app.kubernetes.io/component=t028", "--overwrite")
    try:
        check("it names the pod", pod in closed("False")["message"])
    finally:
        kube("delete", "pod", pod, "-n", P)
    closed("True")


STAGES.update(none=none, direct=direct, relabel=relabel)
if __name__ == "__main__":
    for s in sys.argv[2:]:
        STAGES[s]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
