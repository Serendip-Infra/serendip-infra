# Spec 032 T018: app volumes and backups on the L480 (2026-12-20)

ThinkPad L480 (i5-8250U 4c/8t, 7.7 GiB, Ubuntu 24.04.5), K3s v1.36.4+k3s1
with Cilium 1.20.5, one node, the observability package installed. Times are
UTC. `main` is `5bf90d7`; spec 032 is `spec-032` at `e2db813`, each built with
its own console. The L480 ran spec 036's build before. The checks are
`specs/032-storage/testdata/t018-live.py` and `.log`.

## `serendipd` at idle (criterion 19)

Spec 030 T025's method (`idle.sh`, run by `root.sh`). With the service
stopped, each build ran alone on its own copy of the store, with the agent
channel on: 10 minutes idle, then RSS every 15 s and CPU over 5 minutes.
Interleaved, twice each.

| Run | RSS min / median / max (MiB) | anonymous | CPU over 5 min |
|---|---|---|---|
| `main`, run 1 | 38.2 / 38.7 / 39.3 | 13.1 | 1.72 s |
| spec 032, run 1 | 39.2 / 39.9 / 40.2 | 13.8 | 2.11 s |
| `main`, run 2 | 38.2 / 38.6 / 39.2 | 13.0 | 1.96 s |
| spec 032, run 2 | 39.5 / 39.8 / 40.7 | 13.7 | 1.77 s |

- **+1.2 MiB** (3%): about 0.7 MiB heap, the rest the larger binary.
- **CPU:** 0.6 to 0.7% of a core for both. The runs overlap.
- **With no backup schedule, nothing new runs:** 30 pods on both builds.
  The backup tool has no idle cost, as it runs only in a backup's or a
  restore's own Job.

## A 1 GB backup and restore (criterion 9)

The app has 1,020 MB in 2,011 files. The vault is Garage 2.6.0 on the desktop,
over the L480's 100 Mb/s link (Tailscale). One run each. The Job's figures are
its pod's cgroup, read twice a second.

| | Backup (`stop`) | Restore into a new volume |
|---|---|---|
| From asking to done | 156 s | 149 s, with the app serving |
| The app was away | at most 168 s, from asking to Ready | it's a new app |
| The processes' own memory, highest sample | 210 MiB | 185 MiB |
| The pod's peak, page cache included | 512 MiB | 520 MiB |
| CPU time | 153.8 s | 65.2 s |
| `serendipd`'s highest RSS meanwhile | 42.4 MiB | 42.9 MiB |

- **Every file's checksum matches** in the restored volume, and its list of
  checksums is the original's.
- **The pod's peak is the container's 512 MiB limit** because the kernel keeps
  the files it read in memory until something needs it. The tool itself used
  well under half.
- **A backup keeps about one core busy** for its whole length (RP-268).
- **Not separated:** the time to pull the backup tool's image, if the first
  backup did.

## Reading the list of backups (RP-251)

`BenchmarkRecoveryPoints`, 5 runs each: 1.3 to 1.4 ms for 100 backups, 13.7 to
13.9 ms for 1,000 (`bench-recoverypoints.txt`).

## The upgrade is quiet (criterion 20)

`snap.sh` before the upgrade, after each of the four idle runs (so `main` and
spec 032 in turn), after the upgrade, and at the end (the generations, templates
and claims): every workload's generation and pod template, every pod's ID,
start and restarts, and every claim were the same. No app had a volume before
the upgrade, so "existing volumes keep their data" covers the platform's own 7
claims here.

## After a reboot (criterion 1)

The machine answered again 53 s after the reboot was asked for, and
`serendipd` said all capabilities were ready about 2 minutes after it. Both apps ran
again on their own, found all 2,011 files whole, and the file written just
before the reboot was there.

**Their status was wrong for 17 minutes.** Both said `DeployFailed` until
09:38:55 although they served (RP-269, `after-the-reboot.txt`).

## Files

- `root.sh`, `idle.sh`, `snap.sh`: what ran on the L480.
- `idle-and-upgrade.txt`: the run's log, each idle run's figures and the
  comparison of the snapshots, as printed.
- **Not kept:** the single RSS samples and the snapshots themselves. They were
  deleted with the test bed before they were copied, by mistake. The figures
  above are from what was printed.
