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
  for a day while backups are still being deleted from it.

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
