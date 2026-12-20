# Plan: Spec 032, Storage for apps

Status: Approved, 2026-12-19 (the user approved the short form of this
plan; amended by T001, and T002 may amend it again).

Spec: `spec.md` (approved 2026-12-19). Epic #73.

## Research (2026-12-19, oss-researcher, and checks on our clusters)

**Longhorn 1.13.1** (2026-12-15).
- Kubernetes 1.34 to 1.36 are supported. Its stated minimum is 3 nodes
  with 4 vCPU and 4 GiB each.
- It reserves 12% of each node's CPU by default. No official idle CPU or
  memory figure exists.
- `iscsid` must run on every node. `multipathd` is known to conflict.
- A pod on a dead node stays stuck by default
  (`node-down-pod-deletion-policy: do-nothing`).
- Its PodDisruptionBudgets can block an eviction drain.
- Upgrades go one minor version at a time, with no downgrade.

**Alternatives.** Piraeus (LINSTOR) is the runner-up; with Secure Boot
its guide needs a visit to each machine's boot screen. Mayastor and
Rook-Ceph need a block device and more memory.

**Backup tools.** None takes snapshots of local volumes. Velero's
file-system backup refuses `hostPath` volumes. Versions, licences and
idle costs weren't verified: T001 does that.

**Our clusters** (read 2026-12-19):
- No `Volume` is stored on `serendip-t018` or the L480.
- The L480's provisioner (v0.0.37) makes `local` volumes; kind's makes
  `hostPath` ones. Both default classes use `WaitForFirstConsumer`, and
  kind's doesn't allow expansion.
- The L480: `open-iscsi` installed, `iscsid` inactive, `multipathd`
  active, Secure Boot on, one disk with 83 GB free, a 1 Gb/s link.

## Checked live in T001 (2026-12-19)

On `serendip-t018`; evidence in `testdata/t001-*`.

**Held as planned:**
- With no volume, the new component type renders a byte-identical
  Deployment (1,247 bytes), and no existing Deployment changed.
- Files survive a pod restart, a new release, removing and re-adding the
  volume, and an undeploy.
- With `Recreate`, 161 checks during an update never saw two pods.

**Changed** (decisions amended below):
- **A running app can't be switched to `Recreate` by the platform**
  (decision 5). Kubernetes refuses it, and no template can avoid that.
- **The backup tool is restic, in our own Jobs** (decision 7, ADR 0031).
- **Our own destination check, deadline and lock handling** (decision 8).

## Decisions

### 1. Declaring a volume (spec items 1–3)

- `ComponentSpec.Volumes` is `[{name, mountPath, sizeBytes}]`, at most 8.
  - `name` is a DNS label, unique in the Component.
  - `mountPath` is absolute and clean. It can't be `/`, sit under
    `/proc`, `/sys`, `/dev` or `/var/run/secrets`, or overlap another
    volume's path or the secret files' path.
- `DeploymentOverrides.Volumes` is `[{name, sizeBytes}]`. It may only
  name a declared volume.
- Like secret files, the list isn't part of a release. Promotion never
  carries an override.
- A Deployment whose Component has volumes runs at most one replica:
  `config.replicas` above 1 is 422.
- **Size** can be changed until the volume is created. After that a
  change is 422 unless the storage says it can expand.

### 2. The `Volume` resource (spec items 2, 4, 5 and 7)

- `VolumeSpec` gains `component`, `environment` and `name`, set by the
  server. One Volume exists per (Component, Environment, name), by a
  unique key in the store.
- It's deleted with its Environment or its Component, whichever goes
  first, and stays when the Deployment goes. T003 chooses the edges so
  that `graph.CascadeChildren` gives this, with a test for each owner.
- The Deployment reconciler creates it. Removing the declaration or the
  Deployment only clears the attachment.
- `VolumeStatus` gains:
  - `claim` (the platform's current claim, decision 4);
  - `attachedTo` (a Deployment) and `nodes`;
  - `protection {copies}`, where 1 copy reads "none: the data is on one
    node";
  - `lastBackup`;
  - `usedBytes` with `measuredAt`, left out when unknown;
  - `sizeEnforced`, which is false on local storage.
- **Conditions:** `Bound`, with the new reason `WaitingForFirstUse`, and
  `BackedUp`.
- **A Volume made directly** through `POST /v1/volumes` (spec 007) has no
  component. It keeps spec 007's code path unchanged.

### 3. Deletes (spec item 4)

- Deleting a Volume is an ordinary delete with an Approval. An attached
  one is refused (409, naming the Deployment).
- A cascade lists each Volume by name in the Approval's blast radius.
- The claim is removed by the Approval's clean-up from the ref's last
  status, so a crash between the two is repeated safely. `Verified` waits
  until the claim is gone.

### 4. Creating the storage (spec open question 6)

- `StorageProvider` keeps its shape for spec 007's Volumes. A new
  optional interface handles app volumes: `EnsureClaim`, `DeleteClaim`
  and `DescribeClaim` (phase, nodes, size enforced, expandable).
- The local provider applies a claim in the Deployment's data-plane
  namespace on the cluster's local-path class. The scheduler picks the
  node at first use. It finds the class by its provisioner, not its
  name.
- **A claim is made once** (T005). If it goes missing later, the Volume
  says `DataMissing` and nothing is made in its place.
- The claim's name comes from the Volume's ID plus a number. A restore
  makes the next number (decision 9).

### 5. Mounting (spec open question 5)

- The component type gains one `environmentConfigs` property,
  `serendipVolumes [{name, claimName, mountPath}]`, as spec 036 added
  `serendipIdentity`.
- When it's non-empty, the pod gets the mounts, and the Deployment's
  strategy is `Recreate`. When it's empty, the rendered Deployment is
  byte-identical to today's, proved by the golden test.
- A release from before this spec ignores the property. The provider
  checks `releaseTakesVolumes` and reports `NeedsNewRelease`.
- **Switching the strategy (amended by T001).** Server-side apply can't
  move a running Deployment to `Recreate`: Kubernetes had filled in
  `rollingUpdate`, refuses it beside `Recreate`, and treats an applied
  `null` as absent.
  - Before the binding gets its first volume, the provider switches the
    live Deployment itself with a merge patch (`type: Recreate`,
    `rollingUpdate: null`). The pods don't change until the binding does.
  - After the last volume is removed, it patches back to `RollingUpdate`,
    because the patch made Serendip a co-owner of the field.
  - A new Deployment needs neither. Both steps are repeated safely.
- The component type needs at least one endpoint, so an app with a
  volume needs one too, as every Component does today.

### 6. Space used (spec open question 7)

- The kubelet doesn't report local volumes. A read happens only when
  asked for or with a backup, never on a timer, so an idle platform does
  no extra work.
- **Settled by T005:** the backup's own count is the measure (T009).
  Reading a live volume otherwise needs a pod of our own on its node, or
  tools in the app's image. Until the first backup the field is left out,
  and the surfaces say "not measured".

### 7. The backup tool (spec open question 4; settled by T001)

- restic 0.20.0, unmodified, in a Job that Serendip creates for each run
  (ADR 0031). Nothing runs in between.
- One repository per volume. Backups get only `DAC_READ_SEARCH`.
- Any exit code but 0 is a failure. Code 3, files that couldn't be read,
  is never reported as a good backup.
- `core/` sees only a `BackupProvider` interface: `CheckVault`, `Start`,
  `Observe`, `List`, `Restore` and `DeletePoint`.

### 8. Vaults, policies and recovery points (spec items 8, 9, 12–14)

- **`BackupVault`** (Azure: Recovery Services vault): endpoint, bucket,
  prefix, region and an optional CA, with the credentials and the
  encryption key as Secret references.
  - `Ready` needs a write, read and delete of a probe object. The reasons
    are `BadCredentials`, `NoSuchBucket`, `Unreachable` and
    `OnThisCluster`. Serendip makes this check itself: restic can't tell a
    missing bucket from a missing repository (T001).
  - Every Job has a deadline, because restic retries an unreachable
    server for minutes.
  - A lock left by a killed Job is removed only when no Job of that
    volume is running.
  - **The key** is made by Serendip and shown once. `keyConfirmed` is
    false until a person says it's saved, by repeating its last
    characters. No backup starts before that.
- **`BackupPolicy`** (Azure: backup policy): one Volume, a vault, a
  schedule (daily or weekly, with a time and zone), `keep` and
  `consistency` (`stop` or `live`). There's no default `consistency`: a
  person picks.
- **`RecoveryPoint`** (Azure: recovery point): made by the reconciler,
  with the vault, volume, time, size, `consistent` and any error.
  - It isn't owned by the Volume, so it outlives it.
  - A new install finds existing ones by listing the vault. (T014: a person
    asks for it, `POST /v1/backupvaults/{id}/search`, since the caller must
    choose the Project they go to.)
- **Retention** deletes the oldest points beyond `keep` under one
  Approval decided by policy, as spec 024 does for old Alerts. A
  successful new backup must exist first.
- **Alerts:** a built-in signal for a failed or overdue backup, through
  spec 024's rules.

### 9. Restore (spec item 11)

- Restoring always fills a **new claim** first. It's checked complete,
  and only then does the Volume's `claim` switch to it.
- Into a new Volume: needs the restore permission.
- Over an existing one: a new `restore` Approval verb. The app stops, the
  claim switches and the app starts. The old claim is removed only after
  the app is Ready. A failure leaves the old data in place.

### 10. Stopping an app for a backup (spec item 10)

- It's a scale to zero, so it needs an Approval (constitution 5). Saving
  a policy with `consistency: stop` needs the right to scale the
  Deployment. Each run then records an Approval decided by policy, naming
  the BackupPolicy.
- The stop is recorded on the Deployment before it happens. Every
  reconcile starts the app again if no backup is running, so a crash
  can't leave it down. A stop has a deadline (30 minutes by default),
  after which the backup is abandoned and the app starts.

### 11. Permissions

- New actions: `serendip/volumes/*`, `serendip/backupVaults/*`,
  `serendip/backupPolicies/*`, `serendip/recoveryPoints/read`, `/delete`
  and `/restore/action`.
- New built-in role **Backup Contributor** (Azure has the same name):
  policies, backups on demand and restore to a new Volume, without
  deleting points or changing vaults.
- AI agents may read. A restore over live data waits for a person.

### 12. Node previews (spec item 6)

- `reconcile.VolumeRef` is matched to Volumes by claim, so drain and
  remove previews name the Component, Environment and last backup. The
  acknowledgement rule is unchanged.

### 13. The Longhorn trial (spec item 15)

- The harness lives in `profiles/small-3/bench/longhorn/`, and results
  in its `results/`. It sets, and records, 2 copies, one replica of each
  CSI sidecar and the UI off, a lower CPU reservation, 1 concurrent
  rebuild and the pod deletion policy that lets an app move.
- **Cloud:** three VMs, deleted after each session.
- **The L480:** on a day agreed with the user, after the cloud part
  passes, so a failure there saves touching it. The order is the opposite
  of the risk: a failure on the cheap bed ends the trial.
- The pass marks are the spec's. They don't move.
- **Outcome (2026-12-19):** it missed both idle marks on one node. The
  user kept it anyway, as an optional package (decision 14, RP-241), and
  the L480 part was skipped.

### 14. The replicated storage package

- Longhorn is an optional package, `replicatedstorage`, with the same
  checks as other packages, plus 3 ready nodes.
- `VolumeSpec` gains `storage: local | replicated`, chosen per
  declaration and override.
- `serendip-agent` prepares each host (`iscsid`, the `multipathd`
  exception) as a new reviewed operation.
- Drain and remove move copies first (T017).

## Files touched

- **core/resource:** `app.go`, `deployment.go`, `storage.go`,
  `approval.go`, new `backup.go`.
- **core/reconcile:** `storage.go`, `volume.go`, `deployment.go`,
  `approval.go`, `approval_nodes.go`, new `backup*.go`.
- **core/store/sqlite:** a migration for the Volume's unique key.
- **api/**, **cmd/serendipd**, the CLI, the MCP catalogue, `ui/`.
- **providers/storage/localpath**, **providers/application/openchoreo**,
  **providers/compute/kubernetes**, a new `providers/backup/restic`.
- **For replicated storage:** `providers/storage/longhorn`, `agent/`.

## Risks

- **An upgrade restarts apps.** Covered by the byte-identical golden
  test and a before-and-after check of every Deployment (T001, T006).
- **Local size isn't enforced:** one app can fill the disk. Shown
  plainly, with a risk entry.
- **A lost key loses the backups.** The confirmation in decision 8.
- **Live copies can be inconsistent.** Marked on each point.
- **OpenChoreo may remove a namespace or claim** we think is ours. T001
  checks an undeploy, and T007 every delete path.
- **The spec is large.** Parts A and B don't wait for the trial.

## Not done

- Serendip's own backup (a proposed spec straight after this one).
- NFS, unless the chosen tool gives it with no host setup.
- Shared volumes, scaling out, PostgreSQL, moving live volumes between
  storage types, storage tiers, encryption at rest on the node.
- Longhorn's V2 engine, and any other replicated engine.
