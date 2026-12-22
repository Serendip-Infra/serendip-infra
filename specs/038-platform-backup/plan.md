# Plan: Spec 038, Backing up Serendip itself

Status: Approved, 2026-12-20. Amended by T001 the same day.

Spec: `spec.md` (approved 2026-12-20). Epic: #576.

## Research (2026-12-20)

**Checked by us** (a throwaway Go test, and reads of `serendip-t018`):

- **The store can be copied while it's written to.** `VACUUM INTO` on a second
  connection made 5 copies of a 97 MB store during 6,708 writes. Each took
  about 0.45 s and was consistent, and the slowest write took 8 ms.
- **OpenBao's data** is 84 KB, in one Pebble folder.
- **ThunderID's data** is about 17 MB: four SQLite files in WAL mode, in one
  volume. 16 MB of it is `runtime_transient.db`. Its signing keys and its
  encryption key (`crypto.key`) are in a second volume, and the direct-auth
  secret is in a third.
- **ThunderID's three volumes are first-install hooks with no delete policy.**
  Helm then deletes and remakes them on a first install, so they can't be
  filled before it. An upgrade doesn't touch them.
- **OpenBao's volume is applied by Serendip**, so it can be filled first.
  `Bootstrap` then finds an initialized instance and reads the credentials
  file, as after any restart.
- **An app's volume whose storage is gone** already reads `DataMissing`, and
  nothing empty is made in its place (spec 032).

**From upstream** (oss-researcher):

- OpenBao's docs recommend offline backups for storage without atomic
  snapshots. We found no online snapshot for Pebble storage, and nothing that
  says sealing makes the files safe to copy.
- restic writes a snapshot only when a run ends. Exit code 3 still leaves an
  incomplete one, which spec 032 already handles.
- ThunderID has no backup guidance.

**T001, on kind** (`testdata/t001-*`): a cluster was deleted, and Serendip
started on a new one from the saved files alone.

- **Back by itself:** the Project and its resources, the audit log, the
  Secret's value, both people with their IDs, passwords and access, a token
  signed before, the builds package, and the app that uses the Secret.
- **Not back by itself:** the app with a volume (`DataMissing`, nothing empty
  made) and the app built from source (its image was in the old cluster).
  Decision 11 covers both.
- **OpenBao:** 20 copies after a stop, 20 after a seal and 20 while running
  all opened elsewhere with every value right.
- **The stop:** both services serve again 11.3 to 12.5 s after it, without
  the copy.
- **A rebuild of the same commit** gave the same image tag, and the old
  release ran again unchanged.

## Decisions

### 1. The parts and their order (spec items 1 and 2, question 6)

| Part | How it's copied |
|---|---|
| `secrets` | OpenBao's folder, with OpenBao stopped |
| `identity` | ThunderID's three volumes, with ThunderID stopped |
| `host` | the store, the unseal key and root token, the admin password, the settings and a manifest |

1. A copy Job starts beside each service's volumes and waits, with its
   image already pulled.
2. Serendip stops both services.
3. The Jobs copy the files to their own scratch space. The store is copied at
   the same time.
4. Both services start again, and OpenBao is unsealed.
5. Only then is anything uploaded.

Neither service can change while the store is copied, so the parts agree.
The outage is two pod restarts and a copy of about 17 MB. The upload isn't in
it. T001 measured about 12 s for the restarts. **The limit is 2 minutes,**
then the backup fails and both start again.

**OpenBao is stopped, not sealed** (ADR 0032). Copies of a running OpenBao
passed the same test, so the test can't prove a sealed one safe.

### 2. One recovery point (spec item 1)

- All parts go to one restic repository, `<prefix>/platform/<install>`, under
  one tag.
- **The `host` part is written last** and its manifest names the other parts'
  snapshots and every file's checksum. A backup without it doesn't exist, so
  one cut short can't be taken for a good one.
- A failed part fails the backup by name, and what was uploaded is deleted.

### 3. Where the copy runs (question 7)

- In the cluster, with ADR 0031's restic Jobs. No restic binary on the host.
- The `host` part is sent into its Job through the Kubernetes API's `exec`,
  with a known length and a checksum. No port is opened. `Client.Exec` takes
  no input and keeps 1 MiB today, so a streaming form is added.
- Credentials and settings wait in a memory-backed volume, never on the
  node's disk.

### 4. Stopping and starting (spec item 2, constitution 5)

- A scale to zero needs an Approval. Saving the schedule, or asking for a
  backup, takes the right to do it. Each run records an Approval decided by
  policy, as in spec 032 decision 10.
- The stop is recorded on the recovery point before it happens. Every start
  of `serendipd` and every reconcile undoes one with no copy running.
- While `serendipd` is down, nothing starts them again (as RP-245).
- The stop runs in one goroutine, not the 10 s reconcile, since a wait for
  the next pass would lengthen the outage. `core/reconcile/CLAUDE.md` gets
  it as an exception, beside package jobs.
- Automatic unsealing isn't paused: OpenBao is stopped, not sealed, so there's
  nothing to unseal during the copy. After the start it's tried every second.
- A `serendipd` that starts while the services are stopped starts them, even
  with a copy under way. That backup then fails.

### 5. Resources and interfaces

- **`PlatformBackupPolicy`:** one per install, with `vault`, `schedule`,
  `keep` and `enabled`. Off until saved. The console suggests daily at 03:00,
  keep 7, labelled "Recommended".
- **`PlatformRecoveryPoint`:** phase, time, size, each part's result, the
  outage, versions and any error.
- **`BackupVault`** can't be deleted while either uses it.
- **In `core/`:** `StateKeeper`, an optional interface of the Secrets and
  Identity capabilities, says which volumes hold its state and stops and
  starts it. A provider without it makes the backup fail as
  `PartUnsupported`.
- `BackupProvider` gains the platform runs: start, observe, read a manifest,
  fetch and forget. `core/` names no product.

### 6. The recovery kit (spec item 6)

- A short text: the vault's endpoint, bucket, prefix, region and CA, the
  store's two keys, the encryption key and the install's ID.
- Made on request and shown in that one answer. The person repeats its last
  characters to confirm, as for a vault's key. No platform backup runs before
  that.
- Serendip keeps the versions of what it was made from, never a copy or a
  hash. If one moves, the status says `KitOutOfDate`. Backups go on.

### 7. Whose vault it is (spec item 12)

- The first platform backup writes a small object, `platform/owner.json`,
  with the install's random ID. A restore replaces it with the new one's.
- Before each write to that vault, apps' backups and deletes included, the
  install reads it. If it held the mark and another has it now, it writes
  nothing and says `TakenOver`.
- An install that never held the mark can't make platform backups there, and
  the reason tells it to use another prefix. Its apps' backups work as today
  (RP-256).

### 8. The restore command (spec items 7 and 8, question 5)

`serendipd restore --kit <file>`, on the new machine, with `serendipd`
stopped. Like `break-glass`, access to the machine is the permission. ADR
0032 records the exception to constitution 3 and 7.

1. **Look:** check the vault and key, list the backups, and show the chosen
   one's time, versions and contents. Nothing is written.
2. **Refuse** if the store here has a Project, if `serendipd` is running, or
   if the backup's store schema, format, OpenBao or ThunderID is newer.
3. Ask for the word `restore` (`--yes` for scripts).
4. Fetch the `host` part and check every checksum.
5. Fill OpenBao's volume and write its credentials file.
6. Write the admin password, install ThunderID with no replicas, then replace
   what its setup made with the backup's files.
7. Prepare the store: run migrations, give it a new install ID, mark it paused
   and drop the old cluster's claims (decision 10).
8. Take the vault's mark, then **move the store into place, last.**

- A journal beside the store records each step, and each can be repeated.
  `serendipd` refuses to start while an unfinished journal is there.
- What was there before is moved aside, never deleted.
- **Settings** are written to a file for the person to use: the service's unit
  isn't Serendip's. Those that belong to a machine (paths, addresses) are
  commented out, and the differences are listed.

### 9. Paused (spec item 9)

- The store holds the paused state, so a restart keeps it.
- **Runs while paused:** the platform services people need to sign in and
  look: storage, gateway, application platform, Secrets and identity.
- **Doesn't run:** the reconcile engine, alerts and notifications, costs,
  investigations, the startup sweeps and the agent channel.
- **The API answers reads.** Any other write is 409 `Paused`, in one place for
  the API, CLI, console and MCP. Only the review's own routes are let through.

### 10. What belonged to the old cluster (question 8)

| In the store | On a restore |
|---|---|
| Nodes | marked `Removed`, reason `LostInRestore`; history stays |
| Node credentials, invitations | revoked |
| Node operations, topology plans under way | `Failed`, same reason |
| Backups and restores under way | `Failed`, same reason |
| Volumes' storage | kept as recorded, so they read `DataMissing` |
| Approvals, role assignments, policies, audit log | unchanged |

### 11. The review and the resume (spec items 9 to 11)

- `GET /v1/platform/restore` lists the backup's time, what the backup can't
  know, unfinished operations and Approvals, lost machines, apps whose image
  must be built again, and each volume with its last good backup.
- A person may cancel an approved operation that hasn't run.
- **Each volume needs a choice:** restore a backup (the default when there is
  one), start empty, or decide later. "Start empty" is never preselected.
  "Later" leaves the app waiting.
- The resume needs an Owner at `/` and the review's version, so nobody resumes
  on an old list. It's audited, then everything starts. The volumes' restores
  use spec 032's path.
- **Images:** a Build at the same commit for each Deployment's release whose
  image was in the cluster. The tag is made from the commit, so the image is
  the same. The restored Component still says
  `Built`, so the resume decides by asking the registry, not by that
  condition.
- **The Build comes before the app.** In T001 the image was back after 177 s
  but the app only after 417 s, because the cluster waits longer between
  pulls after each failure. So such a Deployment is applied once its image is
  there.
- A rebuilt image isn't byte for byte the old one: its base image may have
  moved. The review says so.

### 13. Releases come back with the backup (added 2026-12-21, T014a)

T014's live check found that OpenChoreo's ComponentRelease objects live only
in the cluster. After a restore, a Deployment without a pinned release makes
a new one from its Component, under a new name, because the content includes
the new cluster's component type. A Deployment pinned to a release (a
promotion or a rollback) can't run: its release doesn't exist. Rollback
history is lost too.

- The platform backup saves each Component's releases, and they're put back
  after a restore with their names, content and order unchanged.
- So a pinned Deployment runs its release again, and a rollback finds its
  history.
- A release the backup doesn't hold, such as one from before a backup format
  that saves releases, leaves its Deployment waiting with the release named.
  The review lists such Deployments.
- **As built (T014a):** backup format 2 adds `releases.json` to the host
  part, read before the stop. The restore keeps the releases in the store
  (migration 0017). They're put back after the resume, not before: while
  paused nothing acts on apps (decision 9). Each Component's reconciler puts
  its own back once its project is there, and its Deployments wait for that,
  so the effect is the same: no app runs before its releases are back. The
  waiting message is `ReleaseNotRestored`, for a Component older than the
  backup (RP-278, RP-279).
  Each saved release keeps its image too. That closes a gap T014 left in
  decision 11 (found in T014a's live run): T014 rebuilt only a Component's
  current image, so a Deployment pinned to an older build's release didn't
  run. The resume now plans one entry per image a source Component's
  Deployments run, each at its own commit. A Deployment waits only for its
  own image. A Build that remakes an older, pinned image never becomes the
  Component's own image.

### 12. Status, alerts and permissions

- `GET /v1/availability` gains `platformBackup`: the last good one, "never
  backed up", failed, overdue, `KitOutOfDate` or `TakenOver`.
- A new alert condition, `platformBackupHealth`, is platform-wide like
  `nodeHealth`. Overdue means the same as in spec 032.
- New actions `serendip/platformbackups/*` are in Contributor's `NotActions`
  and decided at `/`. All but reading the status are for people only.
- Retention works as in spec 032: the oldest beyond `keep` goes under an
  Approval decided by policy, and only after a newer good one.

## Files touched

- **core/resource:** new `platformbackup.go`; `backup.go`, `alerting.go`.
- **core/reconcile:** new `platformbackup*.go`, `platformrestore.go`;
  `backuprunner.go`, `alerts.go`, `backupvault.go`.
- **core/store/sqlite:** migration 0016, `snapshot.go`, `restoreprep.go`.
- **core/policy, core/topology:** the actions, the availability line.
- **providers:** `backup/restic/platform*.go`, `kubernetes/exec.go`,
  `secrets/openbao/state.go`, `identity/thunderid/state.go`.
- **cmd/serendipd:** `restore.go`, `main.go`, `setup.go`.
- **api/**, the CLI, the MCP catalogue, `ui/`, and the docs in spec item 15.

No new Go dependency.

## Risks

- **A commit that can't be built again** (the repository or its base image is
  gone) leaves that app down. The review lists each app that needs a Build.
- **One key opens everything.** Accepted with question 3; the docs and
  console say so.
- **A stop that doesn't end** locks people out. The limit, the recorded stop
  and the undo at startup cover it, each with a kill test.
- **The secrets pass through a pod.** Anyone with admin rights on the cluster
  can read them there, as they already can today.
- **An old install that can't reach the vault** doesn't know it was replaced.
  Its own cluster and notifications carry on. The procedure says so.
- **Access removed after the backup is back.** The review says so; it can't
  list what it doesn't know.
- **No release numbers exist yet,** so versions are compared by store schema
  and backup format.

## Not done

- The spec's "Out" list.
- Writing the service's unit file, or restoring the kubeconfig.
- Restore from the console (spec 033).
- Detecting two installs that share a vault and make no platform backups
  (RP-256 stays).
- Backing up while `serendipd` is down.
