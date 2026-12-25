import os, sys, json, subprocess
HERE = r"D:\serendip-infra\specs\034-https\testdata"
sys.argv = ["x", r"D:\t034\t018"]
g = {"__file__": os.path.join(HERE, "t018-live.py"), "__name__": "prep"}
exec(compile(open(g["__file__"], encoding="utf-8").read().split("\nSTAGES = ")[0], g["__file__"], "exec"), g)
kube = ["kubectl", "--kubeconfig", g["STATE"] + r"\kubeconfig", "-n", "serendip-system"]
subprocess.run(kube + ["create", "secret", "generic", "serendip-acme-dns", "--from-literal=note=made-by-hand"], check=True, capture_output=True)
try:
    v = g["setting"]()
    before = (v["generation"], json.dumps(v["spec"], sort_keys=True))
    st, b, _ = g["http"]("PUT", g["API"] + "/v1/platform/https", body=g["acme_body"](v["generation"]), token=g["token"]())
    v2 = g["setting"]()
    after = (v2["generation"], json.dumps(v2["spec"], sort_keys=True))
    detail = (b or {}).get("detail") if isinstance(b, dict) else str(b)[:300]
    g["write"]("acme", "again with the final build: the change to ACME over a Secret serendip-acme-dns made by hand (no Serendip label); the setting before and after", {"status": st, "detail": detail, "unchanged": before == after})
    g["check"]("the refusal is 409 and names the Secret with its namespace", st == 409 and "a Secret serendip-system/serendip-acme-dns" in (detail or "") and "remove it, then send the change again" in (detail or ""), (st, detail))
    g["check"]("nothing changed", before == after)
finally:
    subprocess.run(kube + ["delete", "secret", "serendip-acme-dns"], check=True, capture_output=True)
    g["say"]("the hand-made Secret removed")
