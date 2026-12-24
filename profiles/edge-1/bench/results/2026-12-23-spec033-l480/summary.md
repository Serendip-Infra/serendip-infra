# Spec 033 T019: the L480's upgrade to the setup wizard's build (2026-12-23)

ThinkPad L480 (i5-8250U 4c/8t, 7.7 GiB, Ubuntu 24.04.5), K3s v1.36.4+k3s1
with Cilium 1.20.5, one node, the observability package installed. Times are
UTC. The L480 ran spec 038's build (`9451b0e`, sha256 `44121e16…`). Spec 033
is `spec-033` at `39296bb`, built twice: unstripped like spec 038's
(`serendipd.spec033`, 46.6 MB, `62f9eb53…`) for a like-for-like comparison,
and the preview release's stripped binary (`serendipd.release`, 33.7 MB,
`c4c52495…`, stamped `preview-20261223-39296bb`), which is what the L480 runs
now. The agent wasn't touched.

## `serendipd` at idle (criterion 17)

The same method as spec 038 T019 (`idle.sh`, run by `root.sh`). With the
service stopped, each build ran alone on its own copy of the store, with the
agent channel on: 10 minutes idle, then RSS every 15 s and CPU over 5 minutes.
The runs were interleaved, 21:28 to 22:43.

| Run | RSS min / median / max (MiB) | anonymous (MiB) | CPU over 5 min |
|---|---|---|---|
| spec 038, run 1 | 41.5 / 41.8 / 42.4 | 14.3 | 1.97 s |
| spec 033, run 1 | 41.3 / 42.1 / 42.5 | 14.6 | 1.87 s |
| spec 038, run 2 | 41.1 / 41.5 / 42.4 | 13.9 | 1.95 s |
| spec 033, run 2 | 41.5 / 41.8 / 42.5 | 15.1 | 1.99 s |
| the release binary | 42.0 / 42.3 / 42.8 | 14.4 | 1.73 s |

- **+0.3 MiB** at the median (41.95 against 41.65), the same as the gap
  between spec 038's own two runs (0.3 MiB): within noise. About 0.8 MiB more
  heap at the end of each run, with the file-backed part the same (27.7 MiB).
- **The release binary** is stripped but its file-backed part is the same
  (27.8 MiB): the symbols it drops were never paged in. Its one run is 0.5 MiB
  above spec 038's higher run, inside the spread of the four others' samples.
- **CPU:** 0.6 to 0.7% of a core for every build.
- **Nothing new runs:** 30 pods and 2 Jobs on every run. No copy of the store
  gained a platform backup policy or a backup (`none-*.txt`).

## The upgrade (criterion 3)

- **Adopted, no wizard:** every spec 033 run, and then the service, logged
  "setup: this install was set up before setup was recorded (the store holds 1
  Projects)". The store's `setup` row is `{"state":"done","adopted":"the store
  holds 1 Projects"}` (`none-spec033-*.txt`). No `serendipd.db.setup-code` file
  was written.
- **Nothing reinstalled:** every Deployment, StatefulSet and DaemonSet's
  generation and pod template, every pod's ID, start time and restart count,
  every claim, and every Helm release's chart, app version, status, values and
  rendered manifest were the same before, after each of the five runs and 5
  minutes after the new service started (`snap-*.txt`). Only the Helm
  revisions rose: every `serendipd` start runs `helm upgrade`, on spec 038's
  build too (`snap.sh`'s last section).
- **The live service** answers `GET /v1/setup` with
  `{"state":"done","version":"preview-20261223-39296bb"}`, and to the Owner
  API key also with `"record":{"adopted":"the store holds 1 Projects"}`. A
  setup call with a setup code is refused 401 "setup is done; the setup code no
  longer works, sign in instead". All 30 pods are Running or Completed.

## Found on the way

The first start of `root.sh` stopped at once: `idle.sh` was copied with CRLF
line endings, so its `#!` line failed (`root-try1.log`). Its trap started
`serendipd` again on the old binary. The script was fixed and run again from the
start.

## What was changed on the L480

- `serendipd` runs the preview release's binary. Spec 038's binary and the
  store from before are in `~/old-serendip-2026-12-24-t033/`.
- The store is at migration 0018, with its `setup` row.
- The scripts, the binaries and the idle copies of the store are in `~/t033`.
