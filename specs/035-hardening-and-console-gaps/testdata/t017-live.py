"""Spec 035 T017: a full install through the wizard in its new look, on an
empty kind cluster, as spec 033's T014 did it.

    python t017-live.py WORKDIR STAGE...

Stages, in order: install walk check clean
WORKDIR has bin/serendipd.exe, built from this branch with the console
embedded. The cluster is serendip-t035, made new; no other cluster is
touched. The stages are spec 033's (t014-live.py over t010-confirm.py), with
this spec's names and walk (t017-walk.mjs).
"""
import os, sys

HERE = os.path.dirname(os.path.abspath(__file__))
OLD = os.path.join(os.path.dirname(os.path.dirname(HERE)), "033-setup-wizard", "testdata")


def source(name, *changes):
    s = open(os.path.join(OLD, name), encoding="utf-8").read()
    for a, b in changes:
        assert a in s, (name, a)
        s = s.replace(a, b)
    return s


BASE = source("t010-confirm.py", ('"serendip-t033", 8093, 30093', '"serendip-t035", 8095, 30095'))
LIVE = source("t014-live.py",
              ('exec(open(os.path.join(HERE, "t010-confirm.py"), encoding="utf-8").read())', "exec(BASE)"),
              ('os.path.join(HERE, "t014-walk.mjs")', 'os.path.join(HERE, "t017-walk.mjs")'))
exec(LIVE)
