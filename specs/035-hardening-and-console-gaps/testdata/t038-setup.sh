#!/bin/bash
# Spec 035 T038: lays the test files out on the L480 (~/t038/specs/...), as in the repository.
#   t038-setup.sh HOST
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd); t=$(mktemp -d)
a=$t/specs/034-https/testdata b=$t/specs/035-hardening-and-console-gaps/testdata
mkdir -p "$a" "$b"
# Two lines of t018-live.py are the desktop's: a DNS secret this doesn't use, and ipconfig.
python - "$here/../../034-https/testdata/t018-live.py" "$a/t018-live.py" <<'PY'
import sys
s = open(sys.argv[1], encoding="utf-8").read()
for old, new in (('TSIG = open(r"D:\\t034\\t003\\tsig.secret").read().strip()', 'TSIG = ""'),
                 ('subprocess.run(["ipconfig"], capture_output=True, text=True, errors="replace").stdout', '""')):
    assert old in s, old
    s = s.replace(old, new)
open(sys.argv[2], "w", encoding="utf-8", newline="\n").write(s)
PY
cp "$here"/{t024-life.py,t027-live.py,t032-live.py,t032-pty.py,t038-live.py,t038-root.sh} "$b/"
sed -i 's/\r$//' "$a"/* "$b"/*
ssh "$1" 'mkdir -p ~/t038/work'
tar -C "$t" -cf - specs | ssh "$1" 'tar -C ~/t038 -xf -'
rm -rf "$t"
