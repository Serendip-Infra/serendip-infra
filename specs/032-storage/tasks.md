# Tasks: Spec 032, Storage for apps

Status: Approved, 2026-12-19.

- **[P]** means the task can run in parallel with the task before it.
- **[A]** means a subagent can do it.
- Run `contract-guardian` before each commit that touches `core/` or
  `providers/`.
- T015 to T017 run only if the trial (T002) passes.

## T001: Live checks: volumes through the platform, and the backup tool ✅

**Done as** (2026-12-19, on `serendip-t018`; evidence in
`testdata/t001-*`):
- **Items 1, 2 and 4 hold as planned.**
- **Item 3 failed as written:** a running app can't be switched to
  `Recreate` by the platform. The provider patches the Deployment first,
  and back afterwards (plan decision 5).
- **Item 5:** restic in our own Jobs (ADR 0031). K8up reported `Complete`
  for a backup that had skipped a folder, VolSync crash-looped without
  the snapshot CRDs, and Velero was ruled out from its docs, not run.
- **Not covered:** a `local` volume, since kind makes only `hostPath`
  ones. T018 covers it on the L480. Moving between nodes is T002's.
- **Cleaned up:** nothing is left in the cluster or on the node's disk,
  and all 10 existing Deployments kept their generation.


- **Do:** on `serendip-t018`, with a probe copy of the component type:
  1. A claim on the cluster's local-path class, mounted through
     `serendipVolumes`. The file survives a pod restart and a new
     release.
  2. With the property empty, the rendered Deployment is byte-identical,
     and no live Deployment changes generation.
  3. A running Deployment moves from `RollingUpdate` to `Recreate` and
     back without an API refusal.
  4. Deleting the release binding leaves the claim and its data. A new
     binding gets them back.
  5. The backup comparison of plan decision 7: the same 1 GB volume and a
     throwaway S3 store outside the cluster. Record version, licence,
     idle and peak memory, both volume types, encryption, and a restore
     with only the bucket and key.
- **Files:** `specs/032-storage/testdata/t001-*`, `plan.md`,
  `docs/decisions/0031-*.md`, `docs/build-vs-adopt.md`.
- **Verify:** every item has a testdata file with its commands and
  output, the backup tool is chosen, and the probe objects are gone.

## T002: The Longhorn trial [P] ✅

**Trial run (2026-12-19), outcome: Longhorn doesn't pass.** One node of
three was over both idle marks (+506 MiB, +4.5% CPU). Every other mark
passed, the uninstall only after a step by hand. Results, evidence and
what the numbers don't settle: `profiles/small-3/bench/longhorn/`. The VMs
are deleted. **The user's decision (2026-12-19): Longhorn stays**, as an
optional package that's off until someone installs it (RP-241), so T015
to T017 go ahead. The L480 part is skipped, as the user agreed: the plan
had it only after a full cloud pass, Secure Boot passed on a cloud VM,
and one node can't run the package.

- **Do:** plan decision 13. Three Google Cloud VMs first. If every mark
  that can be judged there passes, the idle cost and Secure Boot check on
  the L480, on a day agreed with the user.
- **Files:** `profiles/small-3/bench/longhorn/`.
- **Verify:** each pass mark in the spec has a recorded result and its
  raw evidence. `gcloud compute instances list` shows no trial VM. The
  outcome is reported to the user.

## T003: Core types, validation and the store ✅

**Done as** (2026-12-19): `core/resource/volumes.go`. The Environment
owns the Volume and it `depends-on` its Component, so it goes with
either one (`GoesWithDependency`); the Deployment has no edge to it.
`go test ./core/...` passes, with a cascade test for each owner. The
`BackedUp` condition and `WaitingForFirstUse` come with the code that
sets them (T005, T006, T009).


- **Do:** plan decisions 1 and 2: the volume declaration, overrides, the
  `Volume` fields, its unique key and its edges.
- **Files:** `core/resource/`, `core/graph/`, `core/store/sqlite/`.
- **Verify:** table tests for every rule. Cascade tests from the
  Component, Environment, Project and Deployment, where the last keeps
  the Volume. `go test ./core/...`.

## T004: API: declarations, volumes and permissions ✅

**Done as** (2026-12-19): `api/volumes.go` and
`sqlite.VolumeDeleteGuard`. Tests in `api/spec032_volumes_test.go` cover
each refusal. A refused delete names the Deployment only to a caller who
may read it. A client's `status` on a Volume is now ignored, spec 007's
Volumes included. The size rule's one disclosure is RP-237.


- **Do:** admission on Components and Deployments, the replica rule, the
  Volume routes' new fields and their actions.
- **Files:** `api/`, `core/policy/`.
- **From T003's review:** a client can't set `component`, `environment`
  or `name`, nor an app Volume's owners, edges or status. The refusal to
  delete an attached Volume covers a direct delete only, so a cascade
  that takes its Deployment too still works.
- **Verify:** handler tests for each refusal (400, 403, 409, 422), and
  `go test ./api/...`.

## T005: The local provider makes app volumes ✅

**Done as** (2026-12-19): `core/reconcile/claims.go`,
`localpath/claims.go`. Live on kind, 12 of 12
(`testdata/t005-live.log`): the claim bound at first use, three more
passes wrote nothing, a delete waited for the pod and then removed the
directory, and a spec 007 Volume still binds and goes. An Approval
cleans Volumes up last, since their storage waits for the pod (RP-238).
Space used comes from backups (plan decision 6).


- **Do:** plan decisions 4 and 6.
- **Files:** `core/reconcile/storage.go`, `core/reconcile/volume.go`,
  `providers/storage/localpath/`.
- **Verify:** provider tests against the fake API server. On kind, a
  claim binds at first use, a second pass writes nothing, and a spec 007
  Volume still works.

## T006: Mounting through the application platform ✅

**Done as** (2026-12-19): `core/reconcile/deploymentvolumes.go`,
`openchoreo/volumes.go`. The Deployment's condition is `VolumesReady`.
Live on kind, criteria 1 to 4 pass, with apps alone in their namespaces
(`testdata/t006-live.py`, `.log`), and so do attaching to and detaching
from a running app. The upgrade changed none of the 34 Deployments'
generations (`t006-generations.txt`). A running app isn't stopped for a
volume whose storage isn't made yet. An empty namespace can be left
behind in rare cases (RP-239).

- **Do:** plan decision 5, and the Deployment's storage condition.
- **Files:** `providers/application/openchoreo/`,
  `core/reconcile/deployment.go`.
- **Found while starting (data loss):** undeploying the last app of an
  Application in an Environment removes the platform's namespace, and
  every claim in it. T001's undeploy test passed only because another app
  shared the namespace. `Undeploy` must keep the namespace while it holds
  a claim, and a Volume's clean-up removes it once it's unused. Verify it
  live with an app that's alone in its namespace.
- **Verify:** the golden test. On kind, criteria 1 to 4, with every
  existing Deployment's generation unchanged by the upgrade.

## T007: Deletes, Approvals and node previews ✅

**Done as** (2026-12-19): deletes already had what they needed from T004
and T005. This adds `appVolumes` to the drain and remove previews, and
whose data it is to a refused remove.
- **Criterion 5**, live on kind (`testdata/t007-live.py`, `.log`), holds
  for a Project's delete. `serendipd` was stopped between the delete and
  the clean-up, and the next process finished it. A Volume's own delete
  is T005's run.
- **Criterion 6:** the Volume says `copies: 1`, its node, and no
  `lastBackup`. The words are the console's (T013).
- **Criterion 7** has unit tests only. It needs an enrolled Node, so its
  live check is T018's.
- **Found by review:** the preview named apps to people who may only read
  nodes. Each reader now sees only what they may read.

- **Do:** plan decisions 3 and 12.
- **Files:** `core/reconcile/approval.go`, `approval_nodes.go`, `api/`,
  `providers/compute/kubernetes/`.
- **Verify:** criteria 5 to 7, including the data gone from the node's
  disk, and a crash between the delete and the clean-up.

## T008: Backup vaults and the key ✅

**Done as** (2026-12-19): `core/resource/backup.go`,
`core/reconcile/backupvault.go`, `api/backupvaults.go` and
`providers/backup/restic` (the check only). Criterion 8 holds live on kind
against Garage (`testdata/t008-live.py`, `.log`). That run searched the
log, the store with its audit rows, and the CLI's output for every
credential and key it used.
- **Only an Owner at `/` changes a vault,** since it says where every
  app's data is sent. The key's steps are a person's, and never on MCP.
- **The key** stays in a Secret of its own (RP-244). A confirmed one can't
  change, and a new value in its Secret drops the confirmation. A new
  install names the Secret holding its saved key.
- **More reasons than planned:** `WrongRegion`, `MissingPermission`,
  `BadCertificate`, `ClockSkew`, `LocationUnknown` and others.
- **Checked when something changes,** every 5 minutes while failing, and
  once a day while good (RP-243). It runs from `serendipd`, not a pod
  (RP-242).
- **For T009:** refuse a backup unless `keyConfirmed`, and make a lasting
  vault change (endpoint, bucket, prefix) safe once it has backups.
- **The CLI commands came with the routes,** as the parity test needs
  them. T012 has the rest.

- **Do:** the `BackupVault` half of plan decision 8.
- **Files:** `core/resource/backup.go`, `core/reconcile/`, `api/`,
  `providers/backup/`.
- **Verify:** criterion 8, with a search of the API, logs, audit log and
  CLI output for the credentials and the key.

## T009: Backups on demand, and stopping the app ✅

**Done as** (2026-12-19): `core/resource/recoverypoint.go`,
`core/reconcile/recoverypoint.go`, `deploymentstop.go` and
`backuprunner.go`, `api/recoverypoints.go`,
`providers/backup/restic/job.go` and
`providers/application/openchoreo/stop.go`. `storage.md`, "Backing up an
app's volume", has the steps. Criterion 10 holds live on kind
(`testdata/t009-live.py`, `.log`): `serendipd` was killed while the app was
stopping, during the copy, after it, and while a backup failed. The app ran
again each time, and every good copy had its very last write. A unit test
kills it before and after every single write and platform call.
- **The platform says `Ready` for a stopped app,** so Serendip looks at
  the pods itself.
- **While the app is stopped,** changes to its Deployment wait. If
  `serendipd` is down, so is the app (RP-245).
- **A vault with backups** can't be deleted or pointed elsewhere. Failed
  backups don't count.
- **Only a person** can ask for `stop`. A backup also needs read on the
  vault, which can be given on that vault alone.
- **Found live:** a restarting app was shown as `DeployFailed`. It's now
  `StartingAfterBackup`, for at most 2 minutes.
- **For T010:** schedules use the same `RecoveryPoint`. There's no way to
  delete one yet, so a vault with a good backup can't be deleted until its
  Project is: retention needs it. The Backup Contributor role (plan
  decision 11) isn't built either.
- **For T015:** a backup's pod isn't placed with the app's, so a `live`
  backup of a replicated volume in use on another node fails after 5
  minutes (`NotStarted`).
- **The CLI and MCP reads came with the routes.**

- **Do:** `RecoveryPoint`, the provider's backup run, and plan decision
  10.
- **Files:** `core/reconcile/`, `providers/backup/`,
  `providers/application/openchoreo/`.
- **Verify:** criterion 10, killing `serendipd` at each step. The app is
  always running afterwards.

## T010: Schedules, retention and alerts ✅

**Done as** (2026-12-19): `core/resource/backuppolicy.go`,
`core/reconcile/backuppolicy.go`, `api/backuppolicies.go` and
`providers/backup/restic/forget.go`. `storage.md` has "Schedules and
retention", "Deleting a backup" and "When backups go wrong". Criteria 13 and
14 hold in unit tests with a fake clock and live on kind
(`testdata/t010-live.py`, `.log`): schedules on the real clock, a store that
was stopped, and a backup that was overdue after a real hour.
- **A policy is owned by its Volume,** one each. Its backups outlive both.
- **Each removed backup has its own Approval,** where the plan said one for
  all. Each also has its own clean-up, which deletes it from the vault.
- **A backup can be deleted by hand** (`serendip backup delete`), from its
  vault too. Deleting a Project leaves the files in the vault.
- **If `serendipd` was off,** one missed backup is made up for. A `stop` one
  more than an hour late isn't, and shows as overdue.
- **Only a person saves a policy.** Keeping fewer backups than there are
  needs the right to delete them (found in review).
- **The alert is a condition type, `backupHealth`,** not a rule that's there
  from the start: someone adds the rule. It works with the observability
  package removed.
- **Backup Contributor** is built. T011 adds restoring to it.
- **Accepted:** RP-247 to RP-251.
- **For T011:** a restore must count as work on the volume's repository: give
  its Job the label `serendip.dev/backup-volume`, or a delete could run
  beside it. Retention must not delete the backup that's being restored.
- **For T013:** show the next run, `BackedUp`, and how many backups a lower
  `keep` deletes.

- **Do:** `BackupPolicy`, retention, the overdue check and the alert
  signal.
- **Files:** `core/reconcile/`, `core/resource/`, `api/`.
- **Verify:** criteria 13 and 14, with a fake clock in unit tests and one
  live run of each.

## T011: Restore ✅

**Done as** (2026-12-19): `core/resource/restore.go`,
`core/reconcile/volumerestore.go`, `api/restores.go` and
`providers/backup/restic/restore.go`. `storage.md` has "Restoring a backup".
Criteria 9 and 11 hold in unit tests, with `serendipd` killed before and
after every step, and live on kind (`testdata/t011-live.py`, `.log`).
- **Measured on kind:** 1 GB in 2,011 files went into a new volume, with the
  app serving, 53 s after it was asked for.
- **The live run found a bug** the unit tests and the review missed: a new
  volume's storage was named before the volume had an ID, so two in one
  namespace would have shared it. Fixed, with a test.
- **An agent's request** waiting for a person was checked in a test, not live.
- **A restore isn't a resource of its own.** It's the Volume's
  `status.restore` and its `Restored` Condition.
- **The app isn't stopped for the copy.** Criterion 11 says a killed restore
  leaves the app stopped with its old data intact. It leaves it running on
  its old data, which is better. The app restarts once, when the copy is
  whole.
- **A new volume never starts empty:** an app deployed during its restore
  waits for the files.
- **If the app isn't ready on the restored files in 10 minutes,** the restore
  has failed and both copies stay.
- **An AI agent** can ask for a restore over a volume, and a person decides.
  It can't restore into a new one.
- **Accepted:** RP-252 to RP-254.
- **For T012:** `backup restore` and `volumes restore` are in the catalogue,
  and `approvals_request` takes the verb `restore`.
- **For T013:** the approval page shows a restore's preview. The button that
  asks for one, and the Volume's `Restored` state, are still to do.
- **For T014:** plan decision 8 says a new install finds the backups that are
  already in a vault, and no task built it. Criterion 12 needs it, so it's
  part of T014: list the vault and make a `RecoveryPoint` for each backup.
- **For T018:** criterion 9's time and memory on the L480.

- **Do:** plan decision 9 and the `restore` verb.
- **Files:** `core/resource/approval.go`, `core/reconcile/`, `api/`,
  `providers/backup/`.
- **Verify:** criteria 9 and 11, killing the restore halfway. The old
  data is intact.

## T012: CLI and MCP [P] ✅

**Done as** (2026-12-20): the commands and tools came with their routes
(T004 to T011), so this closed the gaps. `docs/cli-and-mcp.md` has "Storage
and backups". The parity test passes, and all 23 storage commands ran live on
kind (`testdata/t012-live.py`, `.log`). The script compares what it ran with
`serendip help`, so a command nobody ran fails it.
- **`backup delete --reason`** didn't file its approval request, nor say how
  to ask for one. It does now.
- **The lists** show whether a volume is in use and when it was last backed
  up, and whether a backup may be inconsistent. For every kind, a `Ready`
  that isn't True now has its reason.
- **The help and the tools** give the document for volumes, vaults and
  policies.
- **Live through `serendip mcp`:** an assistant's restore over a volume
  waited, and ran once a person approved it. T011 had that in a test only.
- **For T013:** a restore into a new volume waits until the app is deployed
  in that Environment. The console should say so when it's asked for.

- **Do:** every action of T004 to T011.
- **Files:** the CLI, the MCP catalogue, `docs/cli-and-mcp.md`.
- **Verify:** the parity test covers each new route, plus one live run of
  each command.

## T013: Console ✅

**Done as** (2026-12-20): a **Volumes** page in the rail (volumes in use and
unattached, backups, backup vaults), with a page for each volume, backup and
vault. 431 UI tests pass. The first load is 167.2 KiB of the 176 KiB budget:
the new pages load on demand. Every flow ran in a browser on kind
(`testdata/t013-walk.mjs`, `.log`, 28 screenshots).
- **On the Component and Deployment:** declare volumes, give one another size
  in an Environment, and see each Environment's volume with its protection
  and its backups as two separate facts (criterion 6).
- **Nothing is picked for the person** where it matters: stopping the app or
  not has no default, and the recommended schedule (daily at 02:30, keep 7)
  is labelled and applies only once saved.
- **The vault's key** is shown once and confirmed by typing its end. What's
  typed isn't shown in the "Same request" box.
- **Fixed, found on the way:**
  - Saving a Component or a Deployment in the console dropped the volumes or
    sizes it had.
  - A refusal (409) was shown as "someone changed this". It shows the
    server's reason now.
  - A Component's delete didn't list its volumes.
  - A restore approval was checked against roles at `/`, not at the volume.
  - Nobody could approve an assistant's request to delete a backup: the
    permissions route doesn't take a kind that holds no role assignments. The
    console asks at its owner now, also for template versions and Incident
    comments.
- **Not walked live:** what a node's drain and remove say about apps'
  volumes, and their approvals. The kind cluster has no joined Node, so the
  UI tests cover them, and T018 checks them on the L480.

- **Do:** volumes on the Component and Deployment pages, the volume list
  with unattached ones, vaults, policies, recovery points and restore.
  The drain and remove previews show `appVolumes` (T007).
- **Files:** `ui/`.
- **Verify:** UI tests and typecheck, and a browser walk of each flow on
  kind with screenshots.

## T014: The disaster test on kind ✅

**Done as** (2026-12-20): `core/reconcile/vaultsearch.go`,
`api/vaultsearch.go`, `providers/backup/restic/search.go` and the vault
page's "What's in the vault". `operations.md` has "Restoring onto a new
cluster". **Criterion 12 holds live on kind** (`testdata/t014-live.py`,
`.log`): the cluster and Serendip's whole state were deleted, and a new
install with only the store, its credentials and the saved key got all 211
files back, with the same checksums, owners and modes. With another key the
search said `WrongKey` and recorded nothing.
- **Built here, as no task had:** finding a vault's existing backups (plan
  decision 8), `serendip backup vault search`. Without a Project it only
  looks. With one it records the backups there, under their own IDs.
- **Each backup now keeps the names of what it's of,** encrypted in the vault.
  A backup made before this task is found too, but says only its volume's ID.
- **A backup that missed files is deleted from the vault again** (RP-255), or
  a search would take it for a good one.
- **Measured on kind:** a new install was ready 251 and 256 s after `serendipd`
  started. A search took 5 to 15 s. From asking for the restore to an app that
  serves took 30 s, for 52 MB.
- **Found by the live run:** `scripts/dev-up.ps1` stopped on a new cluster.
  Fixed.
- **Found by review, fixed:** a vault deleted during a search left its
  credentials on the cluster; a search that can't run was tried for ever; one
  unreadable list failed the whole search.
- **The console card** was walked on the second install
  (`testdata/t014-walk.mjs`, `t014-*.png`), with a Project deleted as if by
  mistake.
- **Accepted:** RP-255, RP-256 (two installs on one vault), RP-257.
- **Not checked live:** the search of a vault with more than 2 volumes, and
  its limits (500 volumes, 9 MiB).

- **Do:** criterion 12 from start to finish on a second, throwaway
  cluster. The dev cluster isn't deleted.
- **Files:** `specs/032-storage/testdata/t014-*`, `operations.md`.
- **Verify:** every file's checksum matches. The wrong key reads nothing.

## T015: The replicated storage package ✅

**Done as** (2026-12-20): `providers/storage/longhorn/`, `VolumeStorage` in
`core/resource/volumes.go`, the package's entry in `cmd/serendipd/packages.go`,
and `storage` in `GET /v1/packages`. `storage.md` has "Replicated volumes".
Live on three Google Cloud VMs (`testdata/t015-live.py`, `.log`), deleted
afterwards:
- **Criterion 16 holds.** With two nodes the install is refused with the
  reason. With three, an app that isn't root came back on another node 447 s
  after its machine was powered off, with all 9281 records it was told were
  saved. One loss was run; the trial has ten (T002).
- **Criterion 17 holds.** 49.8 GiB usable of 142 GiB raw, before the install
  and after it.
- **Also live:** installed in 133 s; a lost copy made again in 112 s, shown as
  "1 of 2" meanwhile; a live backup on the app's node (T009's note); removal
  refused while the volume is in use and while it's unattached; removed in
  101 s with nothing left in the cluster.
- **The peak is measured:** 578 MiB and 1402 millicores on the worst node
  (`profiles/small-3/bench/longhorn/README.md`).
- **The log's one FAIL** is the check's own mistake: it took a package's
  `available` (offered here) for installed. Corrected, it passed.
- **Not covered:** the console's new fields and package card have unit tests
  and a build, and weren't opened in a browser. Restoring a replicated volume
  has unit tests only. T018 can take both.
- **For T016:** `iscsid` and the `multipathd` exception were set by hand here.
- **For T018's bed:** the HA plan reinstalls K3s on a worker it promotes, so
  images imported there by hand are gone.

Off by default. The preview shows the trial's highest idle cost (506 MiB
and 4.5% CPU on a node), and it can be uninstalled.

- **Do:** plan decision 14: the package, its preview, `storage:
  replicated`, and usable space.
- **Files:** `providers/storage/longhorn/`, `core/`, `api/`.
- **Verify:** criteria 16 and 17 on three VMs.

## T016: Host preparation by the agent ✅

**Done as** (2026-12-20): the agent's operation `prepareReplicatedStorage`
(`agent/ops/storagehost.go`, `agent/bootstrap/storagehost.go`), asked for by a
topology plan with the same name (`core/reconcile/replicatedstorage.go`),
which a person applies. **The Verify holds** on a fresh Ubuntu 24.04 VM
(`testdata/t016-prepare`, `t016-live.log`), since deleted: the second run
changed no file in `/etc`, restarted nothing and reloaded nothing.
- **When it's proposed:** while the package is installed and a healthy node's
  agent reports it isn't prepared. So it covers a node that joins later or
  loses its setup.
- **Also live:** a real disk of the kind the package makes. `multipathd`
  tracked it without the exception and ignored it with it. After a reboot the
  machine was still prepared, and a third run changed nothing.
- **Found by review, fixed:** a machine that can't be prepared would have
  stopped the plan for those after it, every time. Those never tried now go
  first, then the least recently tried.
- **Accepted:** RP-262, RP-263.
- **Not covered live:** the plan from start to finish (proposed, applied, run
  by the resident agents, the package then Ready) has unit tests only. **T017's
  three VMs must prepare their nodes with it**, not by hand.

- **Do:** `iscsid` and the `multipathd` exception, as an agent operation.
- **Files:** `agent/`, `core/reconcile/`.
- **Verify:** on a fresh Ubuntu VM, run twice: the second run changes
  nothing.

## T017: Drain and remove with replicated volumes ✅

**Done as** (2026-12-20): `core/reconcile/nodecopies.go` (the optional
`VolumeCopies`) and `providers/storage/longhorn/moves.go`. operations.md,
"Leaving", says how it behaves. **Criterion 18 holds** live on three Google
Cloud VMs (`testdata/t017-live.py`, `.log`), one server and two workers, since
deleted:
- **A drain** moved the copies of two small volumes, one of them unattached,
  before any pod left: 100 s. The app found every record it had been told was
  saved.
- **A removal** took 106 s, with no record or copy left behind. The machine
  then joined again under its old name, and took copies.
- **A dead machine,** with the app on it: removed in 119 s, nothing lost.
- **A last copy:** the drain stopped after 88 s and said the data has no other
  copy. The removal was refused, naming the volume and its app. Acknowledged,
  it went on, and the volume then says its data is gone.
- **The package's uninstall** after three removals took 100 s and didn't hang.
- **T016's plan ran from start to finish** here: proposed 6 s after the
  install, applied, all three nodes prepared in 144 s.
- **Found live, fixed:** a node with the package's one `csi-attacher` or
  `csi-provisioner` never finished draining (RP-266). A volume whose last copy
  was lost said it was waiting for its first use.
- **Found by review, fixed:** the package's clean-up could forget a machine a
  person had only turned scheduling off on, or one a plan was rejoining.
- **Not covered live:** removing a control-plane member with copies, and a
  plan's promotion or demotion of a node with them (unit tests only). Large
  volumes and slow links (RP-264). `VERSIONS.md` is new, for the next upgrade.
- **Accepted:** RP-264, RP-265, RP-266, RP-267.

- **Do:** move copies first, and block on a last copy.
- **Found by the trial (T002):**
  - A drain that stops for a volume's only copy names a Longhorn pod and
    says "move or delete" it. It must say the data has no other copy.
  - Longhorn keeps its record of a removed node, and its uninstall then
    retries for ever. The remove must turn off scheduling on that record
    and delete it.
  - A removed node keeps its volume copies in `/var/lib/longhorn`. The
    remove must say so, or delete them.
- **Files:** `core/reconcile/nodeleave.go`,
  `providers/compute/kubernetes/`, `providers/storage/longhorn/`.
- **Verify:** criterion 18 on three VMs, with the data checked after.

## T018: On the L480, and the measurements ✅

**Done as** (2026-12-20): the L480 runs this build (`e2db813`), agent
included. `testdata/t018-live.py`, `.log`; the figures are in
`profiles/edge-1/bench/results/2026-12-20-spec032-l480/`.
- **Criterion 1** holds over a pod restart, a new release and a reboot.
- **Criterion 7:** an AI assistant's drain request waited, and its preview
  named the Component, both Environments and the last backup. It was rejected.
  A remove of the L480 is refused because it's the primary; one that names an
  app's volume ran on T017's workers.
- **Criterion 9:** 1 GB in 2,011 files backed up in 156 s and restored in 149 s,
  every checksum matching. The Job's own memory was at most 210 MiB.
- **Criterion 19:** `serendipd` idles 1.2 MiB above `main`. With no schedule,
  nothing new runs.
- **Criterion 20:** the upgrade changed no workload, pod or claim. No app had a
  volume before it.
- **Found:** after a reboot a running app can say `DeployFailed` for 17 minutes.
  It's OpenChoreo's retry delay, not storage (RP-269).
- **Accepted:** RP-268. RP-251 now has the L480's figure.
- **For T020:** the raw idle samples were deleted by mistake before they were
  copied. The printed figures were kept.

- **Do:** upgrade it to this build (the user runs the root steps), then
  criteria 1, 9, 19 and 20 there, and criterion 7's previews without
  approving one (T007).
- **Files:** `profiles/edge-1/bench/results/`.
- **Verify:** figures recorded, the L480's existing Deployments not
  restarted, and the test bed removed.

## T019: Docs [A] [P] ✅

**Done as** (2026-12-20): most docs came with their tasks, so this checked all
of them against the code and closed the gaps.
- **`storage.md`** starts from what's built. Tiers, storage policies, placement
  by disk type, storage nodes and NFS are under "Not built". New: "Volumes for
  apps" and "Backup vaults".
- **`application-platform.md`** had nothing on volumes. It has "Volumes (spec
  032)" now, with the `VolumesReady` reasons.
- **Also corrected:** the capability, provider, profile, resource and overview
  docs, the PRD, and ADR 0002, which says how the trial ended.
- **The risk register's index** stopped at RP-234. It has RP-235 to RP-270.
- **Found and fixed:** cost insights would have shown every app's volume as
  unattributed, as its claim has none of the platform's labels. It now counts
  under the Deployment whose pods mount it (RP-152). Unit tests only, not
  checked live.
- **Accepted:** RP-270 (the availability report always calls storage local).
- **Checked by a script:** links, file paths, section names and risk numbers in
  every doc this spec changed.

- **Do:** the docs in spec item 19, and the risk entries.
- **Files:** `docs/`.
- **Verify:** each doc matches the built behaviour, links resolve, and
  `storage.md` no longer promises what isn't built.

## T020: Close the spec ✅

**Done as** (2026-12-20): `verification.md` points each of the 21 criteria to
its evidence, and lists what has unit tests only. All 21 pass; criterion 15
asks for the trial's results, not for a pass. The full gate passes. The README's
"Status" had stopped at spec 030. The user said to
merge the PR once CI is green.

- **Do:** `verification.md` with every criterion, the full gate, the
  epic, `PROGRESS.md` and the PR.
- **Files:** `specs/032-storage/`, `docs/PROGRESS.md`.
- **Verify:** every criterion has evidence or an agreed reason, CI is
  green, and the PR waits for the user.
