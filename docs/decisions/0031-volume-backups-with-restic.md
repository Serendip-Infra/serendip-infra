# ADR 0031: Volume backups with restic, in Jobs that Serendip creates

Status: Accepted
Date: 2026-12-19 (spec 032 T001)

## Context

Spec 032 backs up app volumes to an S3-compatible store outside the
cluster. Our volumes come from the local-path provisioner: `local` ones
on K3s, `hostPath` ones on kind, with no snapshots. A backup must be
encrypted with a key its owner can save, and must restore on a new
cluster from the bucket, its credentials and that key alone. Serendip
already does scheduling, approvals and audit (constitution 3, 5 and 8),
and an idle platform should run nothing for backups (constitution 4).

T001 compared four ways on one volume: 998 MB in 5,008 files, with other
owners, a `0400` key in a `0700` folder, links and a sparse file. The
evidence is `specs/032-storage/testdata/t001-2-backup-tools.txt`.

## Decision

**Serendip runs the unmodified `restic/restic` image in a Kubernetes Job
for each backup, restore and clean-up.** The provider package is
`providers/backup/restic`. `core/` sees only the `BackupProvider`
interface.

- **One repository per volume,** under the vault's prefix. Clean-up takes
  an exclusive lock, so a shared repository would block other volumes,
  and damage stays within one volume.
- **Least privilege.** A backup mounts the volume read-only and adds only
  `DAC_READ_SEARCH`. A restore adds `CHOWN`, `DAC_OVERRIDE` and `FOWNER`.
  Neither gets an API-server token.
- **Exit codes decide the result,** never the message text. 0 is the only
  success. 3 means some files couldn't be read, and the backup is
  reported as failed, naming what was missed. 10, 11 and 12 are a missing
  repository, a lock and a wrong key.
- **Serendip checks the destination itself.** restic gives the same code
  for a missing bucket and a missing repository, and no code for bad
  credentials. It also retries an unreachable server for over a minute,
  so every Job has a deadline.
- **Locks.** A killed backup leaves a lock that doesn't stop the next
  backup but does stop clean-up. Serendip removes it only when it knows
  that no Job of that volume is running.
- **The version is pinned,** and upgrades go through a test of reading an
  older repository.

## Measured (kind, 2026-12-19)

| | Backup | Restore |
|---|---|---|
| Time | 16.4 s | 6.1 s |
| Peak memory | 225 MiB | 217 MiB |

The restored copy matched in every checksum, owner, mode, time and link,
on a new claim and in a plain container with no cluster. Nothing runs
between backups. The L480's figures come with T018.

## Rejected

- **K8up 2.16.1** (Apache-2.0). It works on our volumes and uses
  restic's format. With its defaults it skipped the folder it couldn't
  read and its Job still ended `Complete`. It also keeps an operator
  (20.5 MiB idle), 9 CRDs and its own scheduler beside Serendip's.
- **VolSync 0.17.0** (AGPL-3.0). Its operator restarted in a loop because
  the cluster has no `VolumeSnapshot` CRD, even for the mode that takes
  no snapshot.
- **Velero 1.19.0** (Apache-2.0). Not run: its docs rule out `hostPath`
  volumes, and every repository shares one static key, so the owner
  couldn't hold it.

## Consequences

- **We own** where the Job runs, retries, stale locks and clean-up. That
  is the cost of this choice, and T009 to T011 test each with a crash.
- A copy of a running app can catch a file half-written. restic doesn't
  change that (spec 032 item 10).
- Anyone can recover files with the standard `restic` program.
- No Go dependency is added. restic is BSD-2-Clause.

## Revisit

- If replicated storage brings snapshots (spec 032 T015), a backup can
  read a snapshot instead of the live volume.
- If clean-up of a large repository needs more memory than a small node
  has. Users report that pruning needs far more than a backup.
