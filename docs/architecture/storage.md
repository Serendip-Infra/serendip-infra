# Storage

How Serendip keeps apps' files and backs them up, as built in specs 007 and
032. ADR 0002 (local first, replicated storage from 3 nodes, 2 copies) and
ADR 0031 (backups with restic) have the decisions. What isn't built is in one
place, "Not built" below.

| Question | Section |
|---|---|
| How does an app keep files? | "Volumes for apps" |
| What if the node is lost? | "Replicated volumes" |
| What if the data is lost? | "Backup vaults" and the sections after it |
| What if the whole cluster is lost? | "Platform backups in a vault", and `operations.md`, "Recovering from a lost machine" |

## Two separate capabilities

Primary storage and backup storage are **separate capabilities, never
conflated** (constitution 6):

| | Primary storage | Backup storage |
|---|---|---|
| For | the files of running apps | recovery |
| Providers | `providers/storage/localpath`, the default; `providers/storage/longhorn`, an optional package | `providers/backup/restic`, to any S3-compatible store |
| Shown on a Volume as | `status.protection`: how many nodes hold the data | `status.lastBackup` and the `BackedUp` Condition |

Replication is not backup. A volume with 2 copies happily replicates a
`DROP DATABASE`.

## Progression (ADR 0002)

| Nodes | Primary | Backup |
|---|---|---|
| 1 or 2 | Local | An S3-compatible store outside the cluster |
| 3 or more | Local, or replicated with 2 copies for each volume that asks for it | The same |

Local stays the default at every size. Below 3 nodes the replicated storage
package is refused with the reason, since losing one node would leave nowhere
to make the second copy again.

## Why replicas=2, not 3

Reference hardware (T470-class) typically has one disk per node. At 3 nodes
with 1TB each: 3 replicas gives ~1TB usable out of 3TB raw; 2 replicas gives
~1.5TB usable. Two replicas is the balance point between availability and
usable capacity on small hardware, and is consistent with Longhorn's own
guidance for data-intensive workloads on constrained hardware. This is
codified in ADR 0002; do not change it here.

Database engines that already replicate at the application layer (e.g.
CloudNativePG running primary + replicas) should not automatically also get
3x infrastructure-level replication underneath — that compounds redundancy
without a proportional benefit. Each volume chooses its storage, so such a
database can stay on local storage.

## Volumes for apps (spec 032)

`core/resource/volumes.go`, `core/reconcile/claims.go` and
`providers/storage/localpath/claims.go`. Azure: a storage mount on a Container
App, backed by a managed disk. How the pods mount one is in
`application-platform.md`, "Volumes".

- **Declaring one:** a Component's `spec.volumes` has up to 8, each with a
  `name`, a `mountPath` in the container, `sizeBytes` (1 MiB to 16 TiB) and
  `storage` (`local` when left out, or `replicated`). A Deployment's
  `overrides.volumes` sets another size or storage for its Environment.
- **One Volume per Component, Environment and name,** made by Serendip.
  Development and production never share data, and promoting a release never
  carries any.
- **One writer.** A Deployment with a volume runs at most 1 replica; asking
  for more is refused (422). An update stops the old pod before it starts the
  new one, so it has a short outage.
- **Undeploying keeps the data** (Azure: a disk stays when its VM is deleted).
  So does removing the volume from the Component. The Volume is then
  unattached (`attachedTo` is empty), still listed and still using the disk.
  Deploying the Component to that Environment again attaches it.
- **Deleting erases it:** the Volume itself, refused while a Deployment uses
  it, or the Component, Application, Environment or Project it's in. The
  Approval names each Volume, and is verified once the storage is gone
  (RP-238).
- **A size can't change once the Volume is made** (422). To get a larger one,
  back it up, delete it, change the size, and restore the backup into the new
  one.
- **Storage is made once.** If it disappears from the cluster, the Volume says
  `DataMissing` and nothing empty is put in its place.

**What the status says:**

| Field | Local storage | Replicated storage |
|---|---|---|
| `nodes` | the one node with the data, which is the only one the app can run on | the nodes with a copy |
| `protection` | `copies: 1`: none, the data is on one node | `copies` whole now, of `wanted` |
| `sizeEnforced` | `false`: an app can write past its size and fill the node's disk | `true`: a full volume stops the app's writes (RP-261) |
| `usage` | the space its files took at the last good backup; left out before that | the same |
| `lastBackup` | the last good backup; left out when there's none | the same |

The kubelet doesn't measure local volumes, so a backup's own count is the only
measure. Nothing measures them on a timer.

**Cost insights** count an app's volume under the Deployment whose pods mount
it. An unattached one is unattributed (RP-152).

**A Volume made directly** (`POST /v1/volumes`, spec 007) belongs to no app:
no Component can mount it, and it has none of the fields above.

## Capacity reporting

Space on replicated storage is always shown usable after replication, never
raw (constitution 6). `GET /v1/packages/replicatedstorage` has it, before the
install too. It's each node's disk less the 30% left to others, then the
smaller of half the sum and everything but the largest disk, since a volume's
two copies are never on one node. Three cloud VMs with 142 GiB of disk had
49.8 GiB usable.

## Replicated volumes (spec 032)

`providers/storage/longhorn/`, `core/reconcile/claims.go`. The package
`replicatedstorage` (Longhorn) is optional and off by default. Local storage
stays the default with it installed: each volume chooses.

- **Choosing it:** `"storage": "replicated"` on a Component's volume, or in a
  Deployment's `overrides.volumes` for one Environment. Once the Volume is
  made, its storage can't change. To move one: back it up, delete it, change
  the declaration, deploy, and restore the backup over the new one.
- **Installing it** needs 3 ready nodes that take workloads, and is refused
  with the reason otherwise. With two, losing one leaves nowhere to make the
  second copy again.
- **Each node is set up by its agent,** once a person allows it: after the
  install, the planner proposes the topology plan `prepareReplicatedStorage`
  (`serendip plan list`, `serendip plan apply <id>`, or the Nodes screen). The
  package stays "starting" until it has run. No app restarts. A node needs the
  package `open-iscsi`, which Ubuntu Server has; the plan's step says so when
  it's missing. Removing the package leaves this setup on the nodes (RP-262).
- **The preview** has its measured cost, its space after replication, the
  largest volume that fits, and what about each node is below the recommended
  hardware: 8 GB of memory or less, under 4 CPU threads, a link under 1 Gb/s or
  of unknown speed, and copies sharing the system disk.
- **Copies:** 2, on different nodes. `status.protection` is how many are whole
  and on a ready node, and how many there should be: "1 of 2" while one is
  made again. It's empty while the package can't be asked. Copies aren't a
  backup.
- **When a node is lost,** its apps with replicated volumes start again on
  another node. That took 7 to 10 minutes in the trial: the cluster waits
  before it takes a silent node for dead.
- **Draining or removing a node** makes its copies on other nodes first, then
  moves the pods (`core/reconcile/nodecopies.go`; operations.md, "Leaving").
  A volume's only usable copy stops it, and a removal goes on only with an
  Approval that names the volume. Uncordoning the node lets it hold copies
  again.
- **Who may write:** the volume is a filesystem owned by root, so the pod gets
  a group of its own (`fsGroup` 64032) that can write to it. Local volumes are
  open directories and don't need it.
- **`lost+found`:** the top directory of a replicated volume isn't empty. A
  database that wants an empty one needs a folder inside it, such as
  Postgres's `PGDATA=/data/pgdata`.
- **Backups:** only one node can mount the volume at a time, so a backup of a
  running app runs on the app's node.
- **Removing it** is refused while any Volume is on it, unattached ones
  included, and while the cluster has any volume of it that Serendip didn't
  make. Longhorn's own removal flag is on only during the removal, and the next
  pass turns it off again if that fails. Each node keeps an empty
  `/var/lib/longhorn`.
- **A Longhorn that's already there** is neither taken over nor removed.

## Backup vaults (spec 032)

`core/reconcile/backupvault.go`, `providers/backup/restic/s3.go`. A
`BackupVault` (Azure: a Recovery Services vault) is a folder in a bucket of an
S3-compatible store outside the cluster. Its access key, secret key and
encryption key are Serendip Secrets, named by ID. Only an Owner at `/` changes
one (`authorization.md`, "Backup vaults").

- **`Ready` is proved, not assumed:** Serendip writes, reads, lists and deletes
  a test object. It checks again when the vault or its Secrets change, every 5
  minutes while failing, and once a day while good (RP-243). Each failure has
  its own reason, such as `BadCredentials`, `NoSuchBucket`, `Unreachable`,
  `WrongRegion`, `MissingPermission`, `BadCertificate` or `ClockSkew`.
- **A store on this cluster** is refused when Serendip can tell
  (`OnThisCluster`), since it would be lost with the cluster.
- **The encryption key** is made by Serendip and shown once. No backup runs
  until a person confirms they saved it, by repeating its end. **Without the
  key nobody can read the backups,** so keep it outside the cluster.
- **One repository per volume,** encrypted on the node before anything leaves
  it. The standard `restic` program can read it too (ADR 0031).
- **Nothing runs between backups.** Each backup, restore and clean-up is a Job
  of its own.

## Backing up an app's volume (spec 032)

`core/reconcile/recoverypoint.go`, `deploymentstop.go` and
`providers/backup/restic/job.go`. A backup is asked for on the Volume
(`serendip backup run`), and the person picks what happens to the app:

- **`stop`:** the app is stopped for the copy, so its files agree with
  each other. It's an outage.
- **`live`:** the app keeps running, and the backup is marked
  `consistent: false`, as it may hold files caught half-written.

The steps of a `stop` backup:

1. Everything that can fail early is checked while the app still runs: the
   volume, the vault (a fresh check) and the encryption key.
2. The stop is written on the Deployment (`status.stop`), with its
   Approval and the backup's phase, in one transaction.
3. The app is scaled to zero. The copy starts only once no pod is left.
   The platform still reports a stopped app as ready, so Serendip looks at
   the pods itself, and shows the Deployment as `StoppedForBackup`.
4. The copy runs in a Job next to the volume.
5. The backup ends, well or not, and the Deployment's reconciler starts
   the app. It shows as `StartingAfterBackup` until it serves, for at most
   2 minutes; a problem that lasts longer is then shown as it is.

**The app always starts again.** Only the Deployment's reconciler starts
it, and it does so whenever the backup has ended, is gone, or is past its
deadline of 30 minutes. It needs nothing from the backup for that, so a
crash of `serendipd` at any step only delays it until `serendipd` runs
again (RP-245). Until then a change to the Deployment waits.

**How long it takes:** on the L480, over a 100 Mb/s link, a first `stop`
backup of 1 GB took 156 s, and the app was away for up to 168 s. At that
pace about 11 GB fits in the 30 minutes (an estimate). For a larger volume,
make the first backup `live`, which has 6 hours: later ones copy only what
changed (RP-268).

A copy that the cluster refuses, or doesn't get going in 5 minutes, has
failed (`NotStarted`), so a stopped app doesn't wait out the 30 minutes.
A backup whose Job has disappeared has failed (`Lost`). It's never run a
second time by itself. A good one sets the Volume's `lastBackup` and its
`usage`, the space its files took.

### Schedules and retention

A **BackupPolicy** backs one Volume up every day or every week, at a time in
a time zone (`core/reconcile/backuppolicy.go`):

```json
{"metadata": {"name": "nightly", "ownerRefs": [{"kind": "Volume", "id": "…"}]},
 "spec": {"vault": "…", "keep": 7, "consistency": "stop",
          "schedule": {"frequency": "weekly", "weekday": "sunday", "at": "02:30", "timeZone": "Europe/Amsterdam"}}}
```

- **Each scheduled time makes one RecoveryPoint,** within 30 seconds, in the
  name of whoever saved the policy. It then runs like any other. One that
  fails isn't tried again before the next time.
- **If `serendipd` was off,** the latest missed backup is made when it's
  back, and only that one. A `stop` backup more than an hour late is left
  out, so an outage planned for the night never comes in the morning.
- **`keep`** counts the Volume's good backups that a policy made. Once a new
  one is good, the oldest beyond `keep` are deleted, each with an Approval
  decided by policy. Backups asked for by hand don't count and stay until
  someone deletes them. Those of an earlier policy on the same Volume do
  count, or they'd stay for ever. A policy that's off deletes nothing.
- **Failed backups' records** are kept to the same number, and only go once
  a newer backup is good.

### Restoring a backup

`core/reconcile/volumerestore.go` and `providers/backup/restic/restore.go`.
There are two ways:

- **Into a new volume** (`serendip backup restore`): the app declares the
  volume and doesn't have it yet in that Environment. It can be another
  Environment or Component of the same Project.
- **Over a volume that exists** (`serendip volumes restore`): this replaces
  data, so it's an Approval (`approvals.md`).

Both fill new storage first, and the app never sees it half-filled:

1. New storage is made next to the old.
2. A Job copies the backup into it, then reads every file back and compares
   it with the backup. **The app keeps running on its old data.** What it
   writes from here on isn't in the backup and is lost (RP-253).
3. Once the copy is whole, the Volume changes to the new storage in one
   write. The app's ordinary rollout stops the old pod and starts a new one,
   which is the only outage.
4. The old storage is deleted once the app is ready on the new.

| When it goes wrong | What happens |
|---|---|
| The copy fails, or its Job is killed | The half-filled storage is deleted. The app never stopped and has its old data |
| `serendipd` is killed at any step | It carries on from there when it's back |
| The app isn't ready within 10 minutes of the change | The restore is `Failed` (`AppNotReady`) and both copies are kept (RP-254). It becomes `Succeeded` if the app gets ready later |
| A restore into a new volume fails | The app gets no empty volume in its place; it waits, and the Volume says `RestoreFailed`. Restore again, or delete the Volume to start empty |

The Volume's `Restored` Condition says how it goes. Backups of the volume
wait for a restore and a restore waits for them. The backup being restored
can't be deleted until the copy is done. A copy may take 6 hours.

The new storage goes on the node of the app's other volumes, since one pod
mounts them all (RP-252).

### Deleting a backup

`serendip backup delete`, or retention, deletes the record first. Its
Approval's clean-up then runs a Job in the namespace `serendip-backups` that
deletes the backup from the vault and frees the space only it used. The
Approval stays unsettled until that's done, and a failed try is made again
after 15 minutes.

- **Only one Job at a time works on a volume's backups,** and a delete waits
  while a backup is under way, so no app stays stopped for one. That's why the
  Jobs may remove any lock they find: it can only be a killed Job's.
- **Deleting a Project** removes its backups' records and leaves the files
  in the vault, so a Project deleted by mistake can still be recovered.
- **A vault** can't be deleted while it has backups or a policy uses it, nor
  for a day while backups are still being deleted from it or it's being
  searched.

### Finding the backups in a vault

`core/reconcile/vaultsearch.go` and `providers/backup/restic/search.go`.
After a lost cluster, a new Serendip has no record of the backups in its
vault. `serendip backup vault search` finds them (`operations.md`,
"Recovering from a lost machine", "Without a platform backup"). With a
platform backup, the restore brings the backups' records back with the
store, so no search is needed.

- **Each backup says what it's of.** The names of its Project, app,
  Component, Environment and volume are kept with it, encrypted like the
  files. That's all a new install knows about the app: its settings aren't in
  the backup.
- **A search only reads the vault.** It lists the volumes' folders, then
  runs one Job in `serendip-backups` that opens each with the vault's key.
- **With a Project,** it makes a `RecoveryPoint` there for each backup that
  has none, under the backup's original ID. So searching twice adds nothing,
  and deleting one later deletes it from the vault.
- **What isn't known isn't claimed.** Whether a stopped app stayed stopped
  isn't in the vault, so `consistent` is left out. A found backup belongs to
  no policy: retention never deletes it.
- **The wrong key** finds nothing: the search fails with `WrongKey`. If only
  some volumes have another key, they're listed as unreadable.
- **One search reads 500 volumes,** the newest, and says how many it left
  out. Name volumes to read those (100 at a time).
- **A backup that missed files** is deleted from the vault again, so a search
  doesn't take it for a good one (RP-255).

### When backups go wrong

An app's Volume with a policy or a backup has a `BackedUp` Condition:

| Status | Reason | Meaning |
|---|---|---|
| True | `BackedUp` | the last backup was good, and none is overdue |
| False | `LastBackupFailed` | the last one failed; the message says why |
| False | `BackupOverdue` | no good backup began within an hour of its time |
| Unknown | `NeverBackedUp` | none has been made yet |

A `backupHealth` alert rule fires while it's False (`operations.md`).

## Platform backups in a vault (spec 038)

`core/reconcile/platformbackup*.go`, `vaultguard.go`,
`providers/backup/restic/platform*.go`. A vault may hold Serendip's own
backups beside the apps' (`operations.md`, "Serendip's own backup", has what's
in one and how to use it).

- **One repository per install,** `<prefix>/platform/<install ID>`, apart from
  the apps' volumes. A backup's three parts are snapshots there under one tag;
  the `host` part is written last, with a manifest of the others and every
  file's checksum, so a backup without it is never listed.
- **The copy runs in the cluster,** in ADR 0031's restic Jobs: one beside each
  service's volumes, and one for the `host` part, whose files are sent in
  through the Kubernetes API's `exec` with their length and checksum. No port
  is opened and no restic runs on the host. Keys and settings wait in a
  memory-backed volume, never on a node's disk (RP-283).
- **The vault's owner mark,** `<prefix>/platform/owner.json`, holds the ID of
  the install that makes platform backups there. The first platform backup
  writes it, and a restore replaces it with the new install's. An install
  that never held it can't make platform backups there (use another prefix),
  though its apps' backups work as before (RP-256, RP-272).
- **Taken over:** an install that held the mark reads it before each write to
  the vault: an app's backup, restore or delete, a platform backup or its
  delete, and the vault's own check. If another install has it now, it writes
  nothing more there and says `TakenOver`, on the vault and on the platform
  backup's health (RP-280). A search still reads.
- **Deleting a vault** is refused (409) while the platform backup policy names
  it or a platform backup is in it, as for apps' backups.
- **Its size:** about 70 to 80 MiB per backup on the dev cluster, most of it
  the Identity service's files, deduplicated between backups by restic.
  Every release is kept in full in each (RP-279).

## Not built

Ideas from the first design, with no spec yet. Nothing in the API accepts
them today:

- **Tiers** (fast, distributed, object, archive) and **named storage
  policies** that pick a provider, copies, backups and retention together. A
  volume chooses `local` or `replicated`, and its BackupPolicy is separate.
- **Placing volumes by disk type.** Agents report each node's disk type, and
  the topology planner reads it, but no volume is placed by it. The scheduler
  picks a local volume's node when the app first starts.
- **Dedicated storage nodes.** If they come, they come for backups first: one
  node holding every app's primary storage would be a single point of failure.
- **NFS as a backup destination,** and any store that isn't S3-compatible.
- **An external CSI provider** for primary storage (ADR 0002).
- **Volumes shared by several pods or Components,** growing a volume, and
  moving a live volume between local and replicated storage.
- **Encrypting volumes at rest on the node.** Backups are encrypted.
- **Database-aware backups** and point-in-time recovery. A `stop` backup is
  consistent because nothing writes during it.
- **Backing up the cluster's own datastore.** Spec 038 backs up Serendip
  itself and makes the cluster again from its store, so anything made in the
  cluster by hand is lost (`operations.md`, "Serendip's own backup").

Ceph is out of scope for `core/` (ADR 0002). It could be an optional provider
later.

## Networking and disks

Copies travel over the same network as the apps. 1 Gb/s is workable for a
small cluster; the package's preview names each node whose link is slower or
unknown. Copies also share the node's system disk unless one is mounted at
`/var/lib/longhorn` (RP-260).

## Open questions

- **The replicated package's cost on real laptops.** The trial ran on cloud
  VMs, where it missed its idle marks on one node of three (RP-241,
  `profiles/small-3/bench/longhorn/README.md`).
