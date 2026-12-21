"""Spec 038 T014a live on kind: the apps' releases come back with the backup.

    python t014a-live.py WORKDIR STAGE...

Stages, in order: cluster restore seed start review resume apps verdict cleanup.

The backup is t014a-source.py's, of format 2, whose facts are in
SOURCE_FACTS: rel-app with two releases and three Deployments, on a copy of
serendip-t018's store, which also has t014-pub (built from source) with a
Deployment pinned to a release that was only in serendip-t018. T013's
helpers do the rest: the throwaway cluster serendip-t038p, `serendipd
restore`, and the paused start. WORKDIR/bin has serendipd.exe and
serendip.exe built from the tree under test.

seed writes one thing into the restored store, and the log says so:
rel-orphan's pinned release is replaced by a name no backup holds, as for a
release made after the backup's read. The review must list it.

After the resume: rel-pinned runs the old release again under its name,
rel-app's releases in the new cluster are the source's, in the same order,
t014-pub's pinned Deployment runs its release once its image is built again,
and rel-orphan waits with ReleaseNotRestored, naming its release.
"""
import json, os, sqlite3, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
SOURCE_FACTS = r"D:\t038\t014a-facts.json"
SF = json.load(open(SOURCE_FACTS))
src = open(os.path.join(HERE, "t013-live.py"), encoding="utf-8").read()
src = src[:src.index("# --- seed ---")] + src[src.index("# --- start, and the checks while paused"):src.index("def paused():")] + src[src.index("def cleanup():"):src.index("STAGES = {")]
for old, new in ((r'r"D:\t038\state-t012-e97ee4"', "r%r" % SF["state"]), ('"01a296d3-02be-7248-ab55-d429478422ee"', repr(SF["backup"])),
                 ('"t012-e97ee4"', repr(SF["prefix"])), ('"t013-live.log"', '"t014a-live.log"'), ('"t013=%s', '"t014a=%s'),
                 ('KIT = os.path.join(SOURCE, "kit.txt")', "KIT = %r" % SF["kit"])):
    if old not in src:
        raise SystemExit("t013-live.py changed: no " + old)
    src = src.replace(old, new)
exec(compile(src, "t013-live.py", "exec"))
_check = check


def check(what, ok, detail=""):
    return _check(what, ok, detail if isinstance(detail, str) else repr(detail))


PUB = "01a1bf9c-74cd-79ee-a1fa-df07e3b57e63"
DEPS = SF["deployments"]
ORPHAN_RELEASE = SF["old"].rsplit("-", 1)[0] + "-0000dead00"  # the Component's prefix, a hash no release has
NS = "openchoreo-control-plane"


def make_cluster():
    """T013's cluster, with spec 032's app image, which kind can't load here."""
    cluster()
    tar = os.path.join(WORK, "t010-writer.tar")
    if not os.path.exists(tar):
        run("docker", "exec", "serendip-t018-control-plane", "ctr", "-n", "k8s.io", "images", "export", "/tmp/t010-writer.tar", "docker.io/library/t010-writer:1")
        with open(tar, "wb") as f:
            subprocess.run(["docker", "exec", "serendip-t018-control-plane", "cat", "/tmp/t010-writer.tar"], stdout=f, check=True)
    with open(tar, "rb") as f:
        subprocess.run(["docker", "exec", "-i", NODE, "ctr", "-n", "k8s.io", "images", "import", "-"], stdin=f, check=True)
    say("t010-writer:1 is on", NODE)


def seed():
    c = sqlite3.connect(DB)
    kept = c.execute("select count(*) from restored_releases").fetchone()[0]
    mine = [r[0] for r in c.execute("select name from restored_releases where component = ? order by created, name", (SF["component"],))]
    spec = json.loads(c.execute("select spec from resources where id = ?", (DEPS["orphan"],)).fetchone()[0])
    was = spec["release"]
    spec["release"] = ORPHAN_RELEASE
    c.execute("update resources set spec = ? where id = ?", (json.dumps(spec), DEPS["orphan"]))
    c.commit()
    c.close()
    check("the restore kept the backup's releases in the store, rel-app's as in the source", kept > 2 and mine == SF["releases"], (kept, mine))
    say("seeded (written into the restored store): rel-orphan is pinned to %s, a release no backup holds, not %s" % (ORPHAN_RELEASE, was))


def get(path):
    st, b = http("GET", path)
    return b if st == 200 else None


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def pub_pinned():
    return {d: r for d, r in SF["pub_pinned"].items()}


def review():
    v = get("/v1/platform/restore")
    check("the review answers, paused", v and v["paused"])
    missing = {x["deployment"]: x["release"] for x in v.get("missingReleases") or []}
    check("the review lists rel-orphan, naming its release, and no Deployment whose release the backup holds",
          missing == {DEPS["orphan"]: ORPHAN_RELEASE}, missing)
    # No volume here needs a choice but the dev store's own; each takes its default.
    facts(version=v["version"], volumes={x["id"]: x.get("default") for x in v["volumes"]})


def resume():
    f = facts()
    body = {"version": f["version"], "volumes": {k: {"choice": d or "later"} for k, d in f["volumes"].items()}}
    t0 = time.time()
    st, v = http("POST", "/v1/platform/restore/resume", body)
    check("the resume answers", st == 200 and not v["paused"], (st, str(v)[:300]))
    facts(resumed=t0)


def cluster_releases(comp_name_prefix):
    """A Component's releases in the new cluster, in the order Releases lists them, oldest first."""
    out = []
    for r in json.loads(kube("get", "componentreleases.openchoreo.dev", "-n", NS, "-o", "json"))["items"]:
        if r["metadata"]["name"].startswith(comp_name_prefix):
            created = (r["metadata"].get("annotations") or {}).get("serendip.dev/created") or r["metadata"]["creationTimestamp"]
            out.append((created, r["metadata"]["name"]))
    return [n for _, n in sorted(out)]


def apps():
    """Watches the Deployments from the resume until each settles as expected."""
    t0 = facts()["resumed"]
    timeline = []
    watched = dict(DEPS, **{"pub-" + d[:8]: d for d in pub_pinned()})

    def state():
        out = {"t": round(time.time() - t0)}
        for name, d in watched.items():
            o = get("/v1/deployments/" + d)
            c = cond(o)
            out[name] = (c.get("status"), c.get("reason"), (o or {}).get("status", {}).get("release"))
        return out

    def done():
        s = state()
        if not timeline or {k: v for k, v in s.items() if k != "t"} != {k: v for k, v in timeline[-1].items() if k != "t"}:
            timeline.append(s)
            say("   +%ds %s" % (s["t"], json.dumps({k: v for k, v in s.items() if k != "t"})))
        runs = all(s[n][0] == "True" for n in watched if n != "orphan")
        return runs and s["orphan"][1] == "ReleaseNotRestored"
    try:
        until("the Deployments settle", done, 2700, 10)
    except SystemExit as e:
        check("the Deployments settle within 45 minutes", False, str(e))
    json.dump(timeline, open(os.path.join(WORK, "t014a-timeline.json"), "w"), indent=1)


def verdict():
    timeline = json.load(open(os.path.join(WORK, "t014a-timeline.json")))
    d = get("/v1/deployments/" + DEPS["pinned"])
    check("rel-pinned runs its old release again, under the same name", cond(d).get("status") == "True" and d["status"].get("release") == SF["old"],
          (cond(d).get("reason"), d["status"].get("release"), SF["old"]))
    obj = kube("get", "componentreleases.openchoreo.dev", "-n", NS, SF["old"], "-o", "json", ok=False)
    check("...a release put back with the source's creation time", '"serendip.dev/created"' in obj, obj[:200])
    prefix = SF["old"].rsplit("-", 1)[0] + "-"
    rels = cluster_releases(prefix)
    check("rel-app's releases are the source's, in the same order", rels[:len(SF["releases"])] == SF["releases"], (rels, SF["releases"]))
    extra = rels[len(SF["releases"]):]
    d = get("/v1/deployments/" + DEPS["current"])
    check("rel-current, unpinned, runs", cond(d).get("status") == "True", cond(d))
    say("rel-current runs %s (was %s); releases beyond the source's: %s (RP-278: a new one only if this cluster's component type differs)"
        % (d["status"].get("release"), SF["new"], extra))
    d = get("/v1/deployments/" + DEPS["orphan"])
    c = cond(d)
    check("rel-orphan waits with ReleaseNotRestored, naming its release", c.get("status") == "False" and c.get("reason") == "ReleaseNotRestored"
          and ORPHAN_RELEASE in c.get("message", ""), c)
    for dep, rel in pub_pinned().items():
        d = get("/v1/deployments/" + dep)
        check("t014-pub's pinned Deployment %s runs its release %s again once its image is back" % (dep, rel),
              cond(d).get("status") == "True" and d["status"].get("release") == rel, (cond(d).get("reason"), d["status"].get("release")))
        held = next((s for s in timeline if s.get("pub-" + dep[:8], (None, None))[1] == "WaitingForComponent"), None)
        say("   t014-pub's %s was held at +%s s" % (dep, held and held["t"]))
    rows = q("select count(*), sum(put_at is not null), sum(length(content) = 0) from restored_releases")[0]
    say("restored releases: %d kept, %d put back, %d with their content let go" % rows)
    rv = get("/v1/platform/restore")
    check("the review still lists rel-orphan after the resume", {x["deployment"] for x in rv.get("missingReleases") or []} == {DEPS["orphan"]}, rv.get("missingReleases"))


STAGES = {"cluster": make_cluster, "restore": restore, "seed": seed, "start": start, "review": review, "resume": resume, "apps": apps, "verdict": verdict, "cleanup": cleanup}

if __name__ == "__main__":
    os.makedirs(WORK, exist_ok=True)
    for stage in sys.argv[2:]:
        say("=== stage", stage)
        STAGES[stage]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
