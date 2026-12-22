"""Spec 038 T014 live on kind: apps after the resume.

    python t014-live.py WORKDIR STAGE...

Stages, in order: cluster restore seed start review resume apps cleanup.

The backup is t014-source.py's, whose facts are in SOURCE_FACTS: three apps
with volumes (vol-restore and vol-later backed up, vol-empty not), on a copy
of serendip-t018's store, which also has two apps built from source in the
cluster's registry (t014-pub and t014-priv). T013's helpers do the rest:
the throwaway cluster serendip-t038p, `serendipd restore`, and the paused
start. WORKDIR/bin has serendipd.exe and serendip.exe built from the tree
under test.

seed writes one thing into the restored store, and the log says so: the
commit t014-priv's image was built from is replaced by one that doesn't
exist, as after a force-push, so that its source is gone when the resume
builds it again. The repository itself is left alone.

At the resume vol-restore restores its backup, vol-empty starts empty and
vol-later is left for later. Then each must end as chosen: the backup's
file in vol-restore, an empty vol-empty, vol-later's app waiting with its
data missing and no storage made; t014-pub's image built again at the same
commit before its apps start, and t014-priv's named as lost.
"""
import json, os, sqlite3, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
SOURCE_FACTS = r"D:\t038\t014-facts.json"
SF = json.load(open(SOURCE_FACTS))
src = open(os.path.join(HERE, "t013-live.py"), encoding="utf-8").read()
src = src[:src.index("# --- seed ---")] + src[src.index("# --- start, and the checks while paused"):src.index("def paused():")] + src[src.index("def cleanup():"):src.index("STAGES = {")]
for old, new in ((r'r"D:\t038\state-t012-e97ee4"', "r%r" % SF["state"]), ('"01a296d3-02be-7248-ab55-d429478422ee"', repr(SF["backup"])),
                 ('"t012-e97ee4"', repr(SF["prefix"])), ('"t013-live.log"', '"t014-live.log"'), ('"t013=%s', '"t014=%s'),
                 ('KIT = os.path.join(SOURCE, "kit.txt")', "KIT = %r" % SF["kit"])):
    if old not in src:
        raise SystemExit("t013-live.py changed: no " + old)
    src = src.replace(old, new)
exec(compile(src, "t013-live.py", "exec"))
_check = check


def check(what, ok, detail=""):
    """t013's, with any detail: a tuple's would break its formatting."""
    return _check(what, ok, detail if isinstance(detail, str) else repr(detail))
PUB, PRIV = "01a1bf9c-74cd-79ee-a1fa-df07e3b57e63", "01a1bfad-8418-7ca5-ac32-37e8728e0451"
PRIV_BUILD = "01a1bfad-841c-7738-95fc-dd82c3da8dbf"
GONE = "00000000000000000000000000000000deaddead"
APPS = SF["apps"]


def make_cluster():
    """T013's cluster, with spec 032's app image, which kind can't load here."""
    cluster()
    # docker cp out of the node fails here: through exec and a pipe.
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
    st = json.loads(c.execute("select status from resources where id = ?", (PRIV_BUILD,)).fetchone()[0])
    was = st["commit"]
    st["commit"] = GONE
    c.execute("update resources set status = ? where id = ?", (json.dumps(st), PRIV_BUILD))
    c.commit()
    others = [r for r in c.execute("select id from resources where kind = 'Build' and json_extract(owner_refs, '$[0].id') = ? and json_extract(status, '$.phase') = 'Succeeded' and id != ?", (PRIV, PRIV_BUILD))]
    c.close()
    check("seed: t014-priv's only good build is the one changed", not others, others)
    say("seeded (written into the restored store): build %s of t014-priv says it built commit %s, not %s, a commit the repository doesn't have" % (PRIV_BUILD, GONE, was[:12]))


def get(path):
    st, b = http("GET", path)
    return b if st == 200 else None


def cond(o, kind="Ready"):
    return next((c for c in (o or {}).get("status", {}).get("conditions") or [] if c["type"] == kind), {})


def review():
    v = get("/v1/platform/restore")
    check("the review answers, paused", v and v["paused"])
    vols = {x["id"]: x for x in v["volumes"]}
    check("the review lists vol-restore with its backup as the default", vols.get(APPS["restore"]["volume"], {}).get("default") == "restore"
          and vols[APPS["restore"]["volume"]]["lastBackup"]["id"] == APPS["restore"]["backup"], vols.get(APPS["restore"]["volume"]))
    check("...vol-later too", vols.get(APPS["later"]["volume"], {}).get("default") == "restore", vols.get(APPS["later"]["volume"]))
    check("...and vol-empty with no backup and no default", APPS["empty"]["volume"] in vols and not vols[APPS["empty"]["volume"]].get("default")
          and not vols[APPS["empty"]["volume"]].get("lastBackup"), vols.get(APPS["empty"]["volume"]))
    rebuild = {x["component"] for x in v["rebuild"]}
    check("the review lists the apps built from source", {PUB, PRIV} <= rebuild, sorted(rebuild))
    facts(version=v["version"], releases={d["deployment"]: d.get("release") for d in v["rebuild"]})
    # A resume that leaves out vol-empty, which has no backup, is refused.
    st, b = http("POST", "/v1/platform/restore/resume", {"version": v["version"]})
    check("a resume without vol-empty's choice is refused, naming it", st == 400 and APPS["empty"]["volume"] in json.dumps(b), (st, str(b)[:200]))


def resume():
    f = facts()
    body = {"version": f["version"], "volumes": {APPS["restore"]["volume"]: {"choice": "restore"}, APPS["empty"]["volume"]: {"choice": "empty"},
                                                APPS["later"]["volume"]: {"choice": "later"}}}
    t0 = time.time()
    st, v = http("POST", "/v1/platform/restore/resume", body)
    check("the resume answers", st == 200 and not v["paused"], (st, str(v)[:300]))
    images = {i["component"]: i for i in v["restore"].get("images") or []}
    check("the resume lists the images to look for, t014-pub's at its commit", images.get(PUB, {}).get("commit", "").startswith("23d9050bf200")
          and images[PUB]["state"] == "Checking", images.get(PUB))
    check("...and t014-priv's at the commit seeded", images.get(PRIV, {}).get("commit") == GONE, images.get(PRIV))
    rows = q("select resource_id from audit_log where kind = 'Volume' and actor = 't014' and json_extract(after, '$.status.resume.choice') is not null")
    check("each Volume's choice is written with the resume, audited as the person who resumed", {r[0] for r in rows} == {a["volume"] for a in APPS.values()}, rows)
    facts(resumed=t0)


def pod_in(ns, claim):
    """The app's one running pod that mounts claim: the apps share a namespace."""
    for p in json.loads(kube("get", "pods", "-n", ns, "-o", "json"))["items"]:
        if p["status"]["phase"] == "Running" and "deletionTimestamp" not in p["metadata"] and \
                not any(l.startswith(("serendip.dev/backup-", "serendip.dev/restore-")) for l in p["metadata"].get("labels") or {}) and \
                any((v.get("persistentVolumeClaim") or {}).get("claimName") == claim for v in p["spec"].get("volumes") or []):
            return p["metadata"]["name"]
    return None


def claim_ns(claim):
    return next((c["metadata"]["namespace"] for c in json.loads(kube("get", "pvc", "-A", "-o", "json"))["items"] if c["metadata"]["name"] == claim), None)


def groups():
    """t014-pub's Deployments, unpinned and pinned to a release, and t014-priv's."""
    deps = {d: get("/v1/deployments/" + d) for d in facts()["releases"]}
    pub = [d for d, o in deps.items() if o["spec"]["component"] == PUB]
    return [d for d in pub if not deps[d]["spec"].get("release")], [d for d in pub if deps[d]["spec"].get("release")], [d for d in deps if d not in pub]


def apps():
    """Watches the apps from the resume until each ends as chosen."""
    f = facts()
    t0 = f["resumed"]
    timeline = []
    pub_deps, pinned, priv_deps = groups()
    pub_deps = pub_deps + pinned

    def state():
        out = {"t": round(time.time() - t0)}
        r = get("/v1/platform/restore")
        out["images"] = {k: (i["state"], i.get("build")) for k, i in ((i["component"], i) for i in r["restore"].get("images") or [])}
        for d in pub_deps + priv_deps:
            c = cond(get("/v1/deployments/" + d))
            out[d[:13]] = (c.get("status"), c.get("reason"))
        for name in ("restore", "empty", "later"):
            dc, vol = cond(get("/v1/deployments/" + APPS[name]["deployment"])), get("/v1/volumes/" + APPS[name]["volume"])
            out["vol-" + name] = (dc.get("status"), dc.get("reason"), cond(vol, "Bound").get("reason"), (vol["status"].get("restore") or {}).get("phase"))
        return out

    def done():
        s = state()
        if not timeline or {k: v for k, v in s.items() if k != "t"} != {k: v for k, v in timeline[-1].items() if k != "t"}:
            timeline.append(s)
            say("   +%ds %s" % (s["t"], json.dumps({k: v for k, v in s.items() if k != "t"})))
        # The restored store still says what ran before: each needs this
        # cluster's evidence too.
        # A pinned one can't run: its release was only in the old cluster
        # (RP-278, T014a).
        pub_ok = s["images"].get(PUB, ("",))[0] == "Rebuilt" and all(s[d[:13]][0] == "True" for d in pub_deps if d not in pinned) \
            and all(s[d[:13]][1] == "Unsupported" for d in pinned)
        priv_known = s["images"].get(PRIV, ("",))[0] == "Lost"
        empty_claim = get("/v1/volumes/" + APPS["empty"]["volume"])["status"].get("claim")
        vols_ok = (s["vol-restore"][3] == "Succeeded" and s["vol-restore"][0] == "True" and s["vol-empty"][0] == "True" and empty_claim
                   and claim_ns(empty_claim) and s["vol-later"][2] == "DataMissing")
        return pub_ok and priv_known and vols_ok
    try:
        until("the apps end as chosen", done, 2700, 10)
    except SystemExit as e:
        check("the apps end as chosen within 45 minutes", False, str(e))
    json.dump(timeline, open(os.path.join(WORK, "t014-timeline.json"), "w"), indent=1)


def verdict():
    """The checks, on the timeline apps() saved."""
    f = facts()
    t0 = f["resumed"]
    timeline = json.load(open(os.path.join(WORK, "t014-timeline.json")))
    pub_deps, pinned, priv_deps = groups()
    # vol-restore: the backup's file.
    vol = get("/v1/volumes/" + APPS["restore"]["volume"])
    rs = vol["status"].get("restore") or {}
    check("vol-restore: its backup was restored, as asked by the resume", rs.get("phase") == "Succeeded" and rs.get("recoveryPoint") == APPS["restore"]["backup"]
          and (rs.get("requestedBy") or {}).get("actor") == "t014" and not rs.get("approval"), {k: rs.get(k) for k in ("phase", "recoveryPoint", "requestedBy", "approval")})
    ns = claim_ns(vol["status"]["claim"])
    pod = ns and pod_in(ns, vol["status"]["claim"])
    out = kube("exec", "-n", ns, pod, "--", "sha256sum", "/data/payload", ok=False) if pod else ""
    check("vol-restore: the app runs with the backup's file, checksum as at the source", out.split()[:1] == [APPS["restore"]["sha256"]], out.strip()[:80])
    # vol-empty: new storage, nothing in it.
    vol = get("/v1/volumes/" + APPS["empty"]["volume"])
    ns = claim_ns(vol["status"].get("claim", ""))
    pod = ns and pod_in(ns, vol["status"].get("claim", ""))
    out = kube("exec", "-n", ns, pod, "--", "ls", "-a", "/data", ok=False) if pod else "no pod"
    check("vol-empty: the app runs on an empty volume", pod and "payload" not in out and cond(vol, "Bound").get("status") == "True", out.split())
    check("vol-empty: no restore was made", not vol["status"].get("restore"), vol["status"].get("restore"))
    # vol-later: waiting, nothing made.
    vol = get("/v1/volumes/" + APPS["later"]["volume"])
    d = get("/v1/deployments/" + APPS["later"]["deployment"])
    claims = [c["metadata"]["name"] for c in json.loads(kube("get", "pvc", "-A", "-o", "json"))["items"] if APPS["later"]["volume"] in c["metadata"]["name"]]
    check("vol-later: its data is missing, and said so", cond(vol, "Bound").get("reason") == "DataMissing", cond(vol, "Bound").get("message"))
    check("vol-later: its app waits, saying why", cond(d).get("status") == "False" and "DataMissing" in json.dumps(d["status"]["conditions"]), cond(d))
    check("vol-later: no storage was made for it", not claims, claims)
    # t014-pub: built again first, then its apps, with the same release.
    r = get("/v1/platform/restore")["restore"]
    img = next(i for i in r["images"] if i["component"] == PUB)
    b = get("/v1/builds/" + img["build"]) if img.get("build") else None
    check("t014-pub: its image was gone, and built again at the same commit", img["state"] == "Rebuilt" and b and b["status"]["phase"] == "Succeeded"
          and b["status"]["commit"] == img["commit"] and b["status"]["image"] == img["image"], (img, b and b["status"].get("phase")))
    if b:
        built = time.mktime(time.strptime(b["status"]["finishedAt"][:19], "%Y-%m-%dT%H:%M:%S")) - time.timezone - t0
        # Each of its Deployments was held (WaitingForComponent), and was
        # Ready again only once the build had ended.
        for d in pub_deps + pinned:
            held = next((i for i, s in enumerate(timeline) if s[d[:13]][1] == "WaitingForComponent"), None)
            moved = next((s["t"] for s in timeline[held or 0:] if s[d[:13]][1] != "WaitingForComponent"), None) if held is not None else None
            check("t014-pub: Deployment %s was held until the build ended" % d, held is not None and moved is not None and moved >= built - 12,
                  "held from +%s s, applied at +%s s, built at +%.0f s" % (held is not None and timeline[held]["t"], moved, built))
    for d in pub_deps:
        dd = get("/v1/deployments/" + d)
        rel = dd["status"].get("release", "")
        r2 = kube("get", "componentreleases.openchoreo.dev", "-n", "openchoreo-control-plane", rel, "-o", "json", ok=False) if rel else ""
        check("t014-pub: unpinned Deployment %s runs again on the rebuilt image" % d, cond(dd).get("status") == "True" and img["image"] in r2,
              "release %s, was %s: a new name (RP-278)" % (rel, f["releases"][d]))
    for d in pinned:
        c = cond(get("/v1/deployments/" + d))
        check("t014-pub: pinned Deployment %s waits, its release named (RP-278, T014a)" % d, c.get("reason") == "Unsupported" and f["releases"][d] in c.get("message", ""),
              c.get("message"))
    # t014-priv: the source is gone, and named.
    img = next(i for i in r["images"] if i["component"] == PRIV)
    comp = get("/v1/components/" + PRIV)
    built = cond(comp, "Built")
    check("t014-priv: lost, the review says so", img["state"] == "Lost" and GONE in img.get("message", ""), img.get("message"))
    check("t014-priv: its Component names the repository and the commit", built.get("reason") == "ImageLostInRestore" and "serendip-t014-private" in built.get("message", "")
          and GONE in built.get("message", ""), built.get("message"))
    for d in priv_deps:
        c = cond(get("/v1/deployments/" + d))
        check("t014-priv: Deployment %s waits, not started on a missing image" % d, c.get("status") == "False" and c.get("reason") == "WaitingForComponent", c)
    out = cli("platform-restore", "review", "--json", ok=False).stdout
    check("the CLI's review shows the images", '"Lost"' in out and '"Rebuilt"' in out, out[-200:])


STAGES = {"cluster": make_cluster, "restore": restore, "seed": seed, "start": start, "review": review, "resume": resume, "apps": apps, "verdict": verdict, "cleanup": cleanup}

if __name__ == "__main__":
    os.makedirs(WORK, exist_ok=True)
    for stage in sys.argv[2:]:
        say("=== stage", stage)
        STAGES[stage]()
    say("failures:", failures or "none")
    sys.exit(1 if failures else 0)
