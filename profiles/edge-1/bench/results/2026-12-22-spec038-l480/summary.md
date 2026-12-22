# Spec 038 T019: Serendip's own backup on the L480 (2026-12-22)

ThinkPad L480 (i5-8250U 4c/8t, 7.7 GiB, Ubuntu 24.04.5), K3s v1.36.4+k3s1
with Cilium 1.20.5, one node, the observability package installed. Times are
UTC. `main` is `f2a6bbd`; spec 038 is `spec-038` at `9451b0e`, each built with
its own console. The L480 ran spec 032's build (`e2db813`) before. The agent is
unchanged since spec 032 and wasn't touched. The backup's checks are
`specs/038-platform-backup/testdata/t019-live.py` and `.txt`.

## `serendipd` at idle (criterion 17)

The same method as spec 032 T018 (`idle.sh`, run by `root.sh`). With the
service stopped, each build ran alone on its own copy of the store, with the
agent channel on: 10 minutes idle, then RSS every 15 s and CPU over 5 minutes.
The runs were interleaved, twice each, from 05:58 to 06:58.

| Run | RSS min / median / max (MiB) | anonymous | CPU over 5 min |
|---|---|---|---|
| `main`, run 1 | 39.4 / 39.9 / 40.4 | 13.8 | 1.52 s |
| spec 038, run 1 | 41.1 / 41.7 / 42.3 | 14.1 | 1.95 s |
| `main`, run 2 | 39.8 / 40.2 / 41.0 | 13.2 | 1.74 s |
| spec 038, run 2 | 40.9 / 41.3 / 41.9 | 14.1 | 1.87 s |

- **+1.5 MiB** (4%) at the median. About 0.6 MiB of that is heap, and the rest
  is the larger binary (46.0 MB against 44.4 MB).
- **CPU:** 0.5 to 0.7% of a core for both builds. The runs overlap.
- **With no policy, nothing new runs:** 30 pods and 2 Jobs (the ones already
  there) on both builds. Neither copy of the store gained a policy or a backup
  (`none-*.txt`).
- **The upgrade is quiet:** every workload's generation and pod template, and
  every pod's ID, start time and restart count, were the same before, between
  each of the four runs and after them (`snap-before.txt`, `snap.sh`).

## One platform backup of the L480's own Serendip (criteria 15 and 3)

- **The vault:** Garage 2.6.0 on the desktop (bucket `t019`), over Tailscale.
  It's a test vault, removed with this backup when the spec closes.
- **The policy:** daily at 03:00 UTC, keep 7, but `enabled: false`, so nothing
  runs by itself afterwards.
- **The backup:** one run, asked for at 06:59:59.
- **The checks:** `t019-live.py` checked these every 0.5 s, from 10 s before
  the backup to 10 s after it (`t019-probes.json`):
  - sign-in: the issuer's discovery document, which ThunderID serves
  - Secrets: a value read through `serendipd`'s API
  - the nginx app through the gateway
  - `serendipd`'s RSS
  - each backup pod's cgroup memory

| | |
|---|---|
| From asking to settled | 51.2 s (started 07:00:00.2, finished 07:00:48.3) |
| **The stop** (sign-in and Secrets) | **9.9 s** by `serendipd`'s record, 10.0 s as checked from outside (07:00:11.2 to 07:00:21.2), well inside the 2-minute limit |
| The app | answered all 143 checks |
| Size before upload | the host part 60.6 MiB in 6 files (the store), identity 39.4 MiB in 21 files, secrets 45 KiB in 7 files: 100.0 MiB |
| **Added to the vault** | **17.4 MiB** (restic's compression) |
| `serendipd`'s RSS during the run | 40.9 to 52.3 MiB |
| The backup pods' own memory, highest sample | host 175 MiB, identity 118 MiB, secrets 38 MiB |
| The pods' peak, page cache included | host 278 MiB, identity 221 MiB, secrets 51 MiB |
| Versions recorded | format 2, store schema 17, OpenBao 2.7.1, ThunderID 1.0.1 |

- **The health afterwards:** `platformBackup` is Unknown `NoSchedule`, which is
  right for a good backup with the schedule off.
- **Only two pods changed:** `openbao-0` and ThunderID's pod were the only
  ones replaced, and both ran again within a minute. No other pod restarted.
- **The stop is shorter than on kind** (10 s here, about 12 s on kind, T007).
- **`serendipd`'s +11 MiB during the run** is the store's copy and the `host`
  part's stream into its Job. It was down to 44.9 MiB at 07:02:01, about a
  minute after the backup.
- **It's the user's real data,** so nothing from this backup was restored
  anywhere (criterion 15).

## What was changed on the L480, and what stays

- `serendipd` runs spec 038's build. The one from before, and its store, are in
  `~/old-serendip-2026-12-22-t019/`.
- **Until the spec closes:** the vault `t019-l480`, its three Secrets, three
  role assignments, the policy and this one backup stay in place:
  - the Secrets are `t019-access`, `t019-secret` and the vault's key
  - each role assignment gives `t030-verifier` Secrets Officer on one of those
    Secrets only, because Owner has no data actions
  - the policy's schedule is off

  The kit is in `~/t019/kit.txt` (0600). `t019-live.py clean` removes all of
  them.

## Files

- `root.sh`, `idle.sh`, `snap.sh`: what ran on the L480 as root, then as
  `serendip`. `root.log` and `idle.log` are their logs.
- `rss-*.txt`, `cpu-*.txt`, `smaps-*.txt`, `none-*.txt`: each idle run's raw
  figures.
- `t019-probes.json`: the backup's checks (status codes, RSS), every 0.5 s.
