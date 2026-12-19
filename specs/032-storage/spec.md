# Spec 032: Storage for apps: volumes, backups, and a Longhorn trial

Status: Approved, 2026-12-19, with the user's three answers: Serendip's
own backup is a separate spec straight after this one, an app's data
stays after an undeploy, and S3 destinations come first.

Epic #73, which is titled "Longhorn storage". A suitability check on
2026-12-19 changed the order of the work, and the user agreed:

- **Nothing would use Longhorn today.** No Component can declare a
  volume. Every volume on the L480 and on the kind cluster belongs to a
  platform service.
- **Longhorn's cost on our hardware isn't known.** Its docs give no idle
  CPU or memory figures, and the benchmark that ADR 0002 asks for was
  never run.

So this spec gives apps volumes on local storage first, then backups off
the cluster. Longhorn is added only if it passes a trial whose pass marks
are set here. ADR 0002's direction stands: local first, distributed
storage offered at 3 or more nodes, 2 replicas, backups separate.

## Problem

- **Apps can't keep files.** Whatever a Component writes to disk is gone
  when its pod restarts. Uploads, SQLite files and most off-the-shelf
  self-hosted software can't run on Serendip.
- **The `Volume` resource leads nowhere.** Spec 007 built it before there
  was an application platform. It has a size, belongs to nothing, and no
  Component can mount it.
- **There are no backups.** If a disk dies, everything on it is lost.
  Most installs have one node and one disk, so this matters more to them
  than replication does. `storage.md` describes backup storage, but none
  is built.
- **A dead node takes its data with it.** With three nodes, an app with
  a local volume still can't run anywhere else. Replicated storage would
  fix that, at a cost nobody has measured on this hardware.

## Scope

### In

**Part A: volumes for apps**

1. **A Component can declare volumes** (Azure: a storage mount on a
   Container App, backed by a managed disk). Each has a name, a path in
   the container and a size. A Deployment's overrides can set a different
   size for its Environment.
2. **Each Deployment has its own volume.** Development and production
   never share data. Promoting a release carries the declaration, never
   the data.
3. **One writer.** A Deployment with a volume runs one replica. Asking
   for more is refused, with the reason. An update stops the old pod
   before it starts the new one, so it has a short outage, and the docs
   and the console say so.
4. **Data outlives an undeploy** (Azure: a managed disk stays,
   unattached, when its VM is deleted).
   - Deleting a Deployment, or removing a volume from a Component, leaves
     the volume **unattached**. Deploying the same Component to the same
     Environment again attaches it.
   - Deleting the volume itself, or the Component, Application,
     Environment or Project that contains it, erases the data. That needs
     an Approval that lists the volume by name (constitution 5).
   - Unattached volumes are listed, so they don't fill the disk unseen.
5. **Honest status** (constitution 6). A volume shows its node, its size,
   whether it's attached, and two separate facts:
   - **Protection from node loss:** "none: the data is on one node", or
     the number of copies.
   - **Backup:** the last good backup's time, or "never backed up".

   Local storage doesn't enforce a volume's size, so one app can fill the
   node's disk. The status must not present the size as a limit where it
   isn't one. It shows the space actually used if that can be measured.
6. **Node operations know about app volumes.** The drain and remove
   previews from spec 031 name the Component, Environment and last backup
   of each local volume affected.
7. **Existing `Volume` resources** keep working or are migrated. The plan
   chooses, and nothing is lost either way.

**Part B: backup and restore**

8. **A backup destination** (Azure: a Recovery Services vault) outside
   the cluster: any S3-compatible store. Its credentials are Serendip
   Secrets. Serendip checks that it can write, read and delete there
   before calling it ready. A destination that Serendip can tell is on
   the same cluster is refused. If it can't tell, it says so.
9. **Schedules and retention** (Azure: a backup policy). A volume can be
   backed up on a schedule, with a number of backups to keep, or on
   demand. Backups are off until someone sets a destination. After that
   the console recommends a schedule, clearly labelled, and applies it
   only when the person accepts.
10. **Consistency is stated.** Local storage has no snapshots, so copying
    a running app can catch a file half-written. Each schedule picks one:
    - **Stop the app during the backup**, which is consistent and has an
      outage. The outage's length is recorded.
    - **Copy while it runs**, with no outage. Every such backup is marked
      "may be inconsistent".
11. **Restore** (Azure: restoring from a recovery point) into a new
    volume, or over an existing one. Overwriting needs an Approval. A
    restore that fails never leaves a half-written volume attached to a
    running app.
12. **Backups outlive what they came from.** Deleting a volume, a node or
    the whole cluster leaves its backups in the destination. A freshly
    installed Serendip can be pointed at the destination and restore from
    it. Deleting a backup on purpose needs an Approval. Expiry under the
    agreed retention is decided by policy and audited.
13. **Encryption with a recoverable key.** Backups are encrypted before
    they leave the node. The key can't exist only in the cluster, or a
    lost cluster makes every backup useless. The owner is shown the key
    and must confirm they have saved it before the first backup runs.
14. **Failures are noticed.** A failed or overdue backup shows on the
    volume and can raise an alert through spec 024's channels.

**Part C: the Longhorn trial**

15. **A time-boxed trial** (at most 3 working days), run on throwaway
    clusters, that answers the questions below with recorded evidence. It
    runs before Part C's plan is settled and doesn't hold up Parts A
    and B.
    - **On the L480,** for the idle cost on real hardware. Installing it
      there needs the user's agreement on the day and their help with the
      root steps. A one-node figure is read as a lower bound.
    - **On three Google Cloud VMs,** for node loss, drain, rebuild and
      uninstall. VM disks and networks aren't laptop ones, so speed
      figures from there are labelled.

    **Pass marks (all of them):**

    | Question | Pass |
    |---|---|
    | Idle memory added per node, with 2 volumes attached | at most 400 MiB |
    | Idle CPU added per node | at most 3% of a 4-thread node |
    | A node dies without warning | the app runs on another node within 10 minutes, with nobody stepping in |
    | Data the app was told is saved | none lost in 10 forced node losses |
    | A rebuild of a 10 GB volume | etcd keeps its leader, and the API server stays available |
    | Drain and remove through Serendip | both complete, or stop with a reason a person can act on |
    | Uninstall | refused while a volume uses it, and otherwise leaves only documented files |
    | Secure Boot on | works with no visit to the machine's boot screen |

16. **If it passes: replicated storage as an opt-in package.**
    - Offered only with 3 or more ready nodes, and never the default.
      With fewer, it's refused with the reason.
    - The preview shows its measured cost, usable space after
      replication, and any node below the recommended hardware (a shared
      disk, 8 GB of memory, or a link under 1 Gb/s).
    - A person chooses local or replicated storage for each volume. 2
      copies is the default.
    - Drain and remove keep a volume's copies safe first. A node that
      holds a volume's last copy isn't removed without an Approval that
      names the volume.
    - The package can't be removed while any volume uses it.
17. **If it fails:** the results go in `docs/build-vs-adopt.md`, ADR 0002
    is amended with the user's approval, and item 16 leaves this spec.
    Parts A and B still ship. A partial pass goes to the user to decide.
    The pass marks don't move after the results are known.

**All parts**

18. **Interface parity** (constitution 7) across the API, CLI, MCP and
    console, with the authorization, audit and graph edges that other
    resources have. Reading a backup's contents or restoring it can
    expose data, so each has its own permission.
19. **Docs:** `storage.md`, `application-platform.md`, `operations.md`
    (including "restore onto a new cluster"), `authorization.md`,
    `resource-model.md`, `docs/build-vs-adopt.md`, the risk register, and
    an ADR for the backup tool.

### Out

- **Backing up Serendip itself:** its own database, OpenBao's data, the
  identity service and the cluster's datastore. It's needed before
  anyone relies on Serendip, but its ordering and key handling differ.
  It should have its own spec before v1 GA (open question 1).
- **Moving platform services** to another node, and a standby
  `serendipd` (RP-171).
- **PostgreSQL**, database-aware backups and point-in-time recovery.
- **Volumes shared by several pods or Components**, and scaling an app
  that has a volume.
- **Moving a live volume** between local and replicated storage. A backup
  and restore does it, with an outage.
- **Object storage as a capability** (`docs/roadmap-after-ga.md`, 4).
- **Other replicated engines.** Piraeus (LINSTOR) is the runner-up if
  Longhorn fails, but with Secure Boot on its guide needs a visit to each
  machine's boot screen. Mayastor and Rook-Ceph need a block device and
  more memory than these nodes can spare.
- **Longhorn's V2 engine**, which needs a spare CPU core, 2 GiB of
  reserved memory and a raw disk on every node.
- **Full storage policies and tiers** (`storage.md`), and encrypting
  volumes at rest on the node.

## Affected resources and capabilities

- **Resources:** `Component` gains volume declarations. `Deployment`
  gains size overrides and a storage condition. `Volume` gains an owner,
  its attachment, its protection and its backup status. New resources
  cover the backup destination, the schedule and a single backup (names
  in the plan). `Node` previews name app volumes.
- **Capabilities:** Storage (primary), Storage (backup), which gets its
  first provider, Application Platform (mounting, one replica, stop
  before start), Compute (drain and remove), Secrets (destination
  credentials and the backup key), Packages, and Alerts.
- **Constitution:** Longhorn and the backup tool are named only under
  `providers/` and `profiles/`.

## Acceptance criteria

Live on kind and the L480 unless stated. Criteria 16 to 18 were to
apply only if the trial passed. It missed its idle marks, and the user
kept Longhorn as an optional package, so they apply (2026-12-19, RP-241).

1. **Files survive.** An app writes a file to its volume. The file is
   there after a pod restart, a new release and a node reboot.
2. **Environments are separate.** The same Component in two Environments
   has two volumes, and a file written in one never appears in the other.
3. **One replica.** Asking for 2 replicas with a volume is refused with
   the reason. During an update, two pods never hold the volume at once.
4. **Undeploy keeps data.** Delete the Deployment, see the volume listed
   as unattached, deploy again, and the file is back.
5. **Deletes are deliberate.** Deleting a volume, or a Project with one,
   leaves an Approval that names the volume, and the data is gone from
   the node's disk. An AI agent's request waits for a person.
6. **Honest status.** On local storage the volume says its data is on one
   node. Before any backup it says "never backed up". Neither is ever
   worded as a degraded form of replication.
7. **Node previews.** Draining or removing a node with an app volume
   names the Component, the Environment and the last backup before
   anyone approves.
8. **A destination is proved.** A wrong key, a missing bucket and an
   unreachable address each give a clear, different reason. No
   credential appears in the API, the logs, the audit log or the CLI.
9. **Backup and restore.** A 1 GB volume is backed up and restored into a
   new volume, with every file's checksum matching. The time and the
   memory used are recorded on the L480.
10. **Consistency choice.** With "stop the app", the app is stopped for
    the copy and always started again, even when the backup fails or
    `serendipd` restarts midway. "Copy while it runs" marks its backups.
11. **Restore over a live volume** needs an Approval. Killing the restore
    halfway leaves the app stopped with a clear reason, never running on
    partial data.
12. **Disaster test.** Delete the cluster. On a new one, with only the
    destination, its credentials and the saved key, the app's files are
    restored. Without the key, the backup can't be read.
13. **Retention.** With "keep 3", a fourth backup removes the oldest, and
    the removal is audited. Backups of a deleted volume stay.
14. **Failures show.** A backup to an unreachable destination marks the
    volume and fires an alert. An overdue one does too.
15. **Trial evidence.** Every pass mark in item 15 has a recorded result,
    whatever the outcome.
16. **Replicated storage on three nodes.** It's refused with two nodes.
    With three, an app on it survives an abrupt node loss within the
    trial's time.
17. **Space is honest.** Usable space is shown after replication, never
    raw.
18. **Safe node removal.** Removing a node moves its copies first. A
    volume's last copy blocks the removal until an Approval names it.
19. **Lightweight** (constitution 4). `serendipd`'s idle memory stays
    within a few MiB of `main`'s. With no backup schedule, nothing new
    runs. The backup tool's idle cost is measured and shown before
    install.
20. **Upgrades are quiet.** Upgrading the L480 rolls no Deployment
    without a volume, and existing volumes keep their data.
21. **Parity.** Every action above works through the API, CLI, MCP and
    the console.

## Open questions

Answered by the user on 2026-12-19:

1. **Serendip's own backup** gets a separate spec straight after this
   one, before v1 GA.
2. **Data after an undeploy** stays (item 4). Unattached volumes use
   space until someone deletes them.
3. **NFS destinations:** S3 first. NFS is added here only if the chosen
   tool supports it without extra host setup.

For the plan:

4. **The backup tool:** VolSync, K8up or Velero, compared in a small
   test. Velero can't back up `hostPath` volumes, which kind and
   Serendip's own storage provider create. The L480's are `local`, which
   it supports. Licence, idle cost, encryption and restoring onto a new
   cluster all count.
5. **How volumes reach OpenChoreo's workloads** without changing the
   release of Deployments that have none.
6. **How the storage provider makes volumes** on more than one node. It
   creates fixed folders on a single node today.
7. **Measuring the space used** by a local volume, which the kubelet
   doesn't report.
8. **Longhorn's host needs:** `iscsid` is installed but not running on
   the L480, and `multipathd` is running. Can `serendip-agent` set both
   up?
