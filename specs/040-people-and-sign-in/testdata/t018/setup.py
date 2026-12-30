"""Spec 040 T018: sets up the staging cluster under stage.serendipinfra.com, by the CLI on the main machine.

    python setup.py WORKDIR review|confirm|finish

After install.sh on stage-1 and with scripts/staging.sh tunnel running. WORKDIR has
ssh_config (host s1) and gets admin-password.txt; the Cloudflare token is read from
the file beside WORKDIR. Secrets go to the machine on standard input, into memory
files only its user reads, and are deleted after each step. None is printed.
"""
import json, os, secrets, subprocess, sys

W = os.path.abspath(sys.argv[1]).replace("\\", "/")
DOMAIN = "stage.serendipinfra.com"
DIRECTORY = "https://acme-v02.api.letsencrypt.org/directory"
PW = W + "/admin-password.txt"


def on(script, stdin=""):
    r = subprocess.run(["ssh", "-F", W + "/ssh_config", "s1", script], input=stdin.encode(), capture_output=True)
    return r.returncode, r.stdout.decode("utf-8", "replace") + r.stderr.decode("utf-8", "replace")


def main(step):
    if not os.path.exists(PW):
        open(PW, "w", newline="\n").write(secrets.token_urlsafe(18) + "\n")
    token = open(W + "/../cloudflare-token.txt", encoding="utf-8-sig").read().strip()
    password = open(PW).read().strip()
    draft = {"providers": {}, "packages": [], "admin": {"username": "admin"},
             "https": {"domainSource": "ownDomain", "domain": DOMAIN, "certificateSource": "acme",
                       "acme": {"directory": DIRECTORY, "dns": {"provider": "cloudflare", "credentials": {"apiToken": token}}}}}
    bundle = json.dumps({"d": draft, "h": draft["https"], "p": password})
    pre = """set -e; umask 077; d=$(mktemp -d -p /dev/shm); trap 'rm -rf "$d"' EXIT; cat > $d/b
python3 - $d <<'P'
import json,sys
d=sys.argv[1]; b=json.load(open(d+"/b")); json.dump(b["d"],open(d+"/draft.json","w")); json.dump(b["h"],open(d+"/https.json","w")); open(d+"/pw","w").write(b["p"]+"\\n")
P
sudo cat /var/lib/serendip/serendip.db.setup-code > $d/code
export SERENDIP_SERVER=http://127.0.0.1:8088; set +e
"""
    s = "serendip setup "
    do = {"options": s + "options --code-file $d/code --json",
          "review": s + "https check --code-file $d/code --file $d/https.json; " + s + "review --code-file $d/code --file $d/draft.json --password-stdin < $d/pw",
          "confirm": s + "confirm --code-file $d/code --file $d/draft.json --password-stdin < $d/pw"}[step]
    code, out = on(pre + do, bundle)
    for x in (token, password):
        out = out.replace(x, "<secret>")
    print(out[-6000:], "\nexit", code)


main(sys.argv[2])
