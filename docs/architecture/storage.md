# Storage

This document elaborates the storage architecture around ADR 0002
(local-first, Longhorn at 3+ nodes, replicas=2), which remains the
authoritative decision record. This doc does not re-decide anything ADR
0002 already settled — it adds the supporting detail (classes, policies,
placement, capacity reporting) that the ADR intentionally kept out of scope.

## Two separate capabilities

Serendip treats primary storage and backup storage as **separate
capabilities, never conflated** (constitution 6):

```
Storage
├── Primary Storage   — for live workloads (local-path / Longhorn / external CSI)
└── Backup Storage    — for recovery (S3-compatible / NFS / object storage)
```

Replication is not backup. A Longhorn volume with 2 replicas happily
replicates a `DROP DATABASE`. Availability (replicated) and recovery (backed
up) are reported as distinct, separately-visible status.

## Progression (ADR 0002)

| Nodes | Primary | Backup |
|---|---|---|
| 1 (edge-1) | Local storage (local-path CSI) | External (disk/NFS/S3) |
| 2 | Local storage — distributed storage still not offered | External |
| 3 (small-3) | Local storage, or Longhorn (optional, replicas=2) | S3/NFS |
| 5 (standard-5) | Longhorn (replicas=2) | Dedicated backup target (S3/NFS) |
| 6-8+ (private-cloud, design-stage) | Longhorn / external CSI | Dedicated object storage node(s) |

Below 3 nodes, Longhorn provides no real node-failure protection and only
adds CPU/RAM/management overhead — so it is not offered, and the UI reports
"distributed storage unavailable" rather than a degraded approximation of it
(constitution 6).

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
without a proportional benefit. Storage policy selection (below) is how a
workload's own replication model is taken into account.

## Storage classes / tiers

Exposed to users as tiers, not raw CSI implementation names:

| Tier | Backing | Best for |
|---|---|---|
| Fast SSD/NVMe | local-path on fastest local disk | Databases, latency-sensitive apps |
| Distributed | Longhorn | HA workloads, workloads that must survive node loss |
| Object | S3-compatible / MinIO | Backups, artifacts, archives |
| Archive | HDD / NFS | Cold data |

## Storage policies

A named policy resolves to a concrete provider configuration, so
applications request outcomes, not CSI details:

```yaml
storagePolicy:
  name: production-database
  performance: high
  replication: 2
  backup: daily
  retention: 14d
  encryption: required
```

`storagePolicy: production-database` resolves (today) to: Longhorn,
replicas=2, scheduled onto NVMe-tagged nodes, backup target = S3.

## Hardware-aware placement

Nodes are not treated as interchangeable disks. The bootstrap agent reports
each node's storage type (NVMe / SATA SSD / HDD) and Serendip uses that for
placement:

```
PostgreSQL → NVMe-tagged nodes
Application → SSD-tagged nodes
Backup/archive → HDD-tagged nodes
```

Production guidance (carried from Longhorn's own recommendations): use a
dedicated disk for distributed storage rather than the OS/root disk where
hardware allows it (e.g. a 500GB NVMe for OS+K3s, a separate 1TB disk for
Longhorn), rather than one large disk serving both roles.

## Capacity reporting

Capacity is always reported usable-after-replication, never raw
(constitution 6):

```
Raw capacity:        3 TB
Replica policy:       2
Approx. usable:       1.5 TB
Reserved/system:      ...
Available:            ...
```

For the replicated package (below), that's: each node's disk less the 30% it
leaves to others, then the smaller of half the sum and everything but the
largest disk, since a volume's two copies are never on one node.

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

## Dedicated storage nodes

A node dedicated to storage (NFS/S3/backup/archive) is supported, but is
introduced for **backup storage first**, not primary. Making a single node
the primary storage dependency for every workload reintroduces the single
point of failure that distributed primary storage (Longhorn) exists to
avoid — Longhorn's model spreads primary storage across the same nodes that
run compute, rather than centralizing it. Backup targets don't have this
problem: backups are, by design, not on the hot path.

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
"Restoring onto a new cluster").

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

## Out of scope for core

Ceph is explicitly out of scope for `core/` (ADR 0002) — it is
significantly more operationally involved than a lightweight self-hosted
default needs. It remains a possible future marketplace/provider option, not
a default.

## Networking note

Longhorn replication traffic and workload traffic share the network by
default (1GbE is workable for a small deployment). A dedicated storage
network/VLAN is supported when the underlying infrastructure has it, but is
not required.

## Open questions

- None beyond what ADR 0002 already lists as future work (benchmarking
  Longhorn on T470-class hardware before it becomes a profile default is a
  stated ADR 0002 consequence, not yet recorded as done).
