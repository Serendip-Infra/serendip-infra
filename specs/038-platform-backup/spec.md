# Spec 038: Backing up Serendip itself

Status: Approved, 2026-12-20, with the recommendation taken on each of open
questions 1 to 5.

Epic: opened with the tasks, once the plan is approved. The user asked for it on
2026-12-19 as a separate spec straight after spec 032, so it comes before 033
(Setup wizard).

Azure runs its own control plane, so there's no direct analogue. The shapes
come from Azure Backup (a vault, a policy, recovery points), as in spec 032.

## Problem

Spec 032 backs up apps' files. If the machine or its disk is lost, everything
that says what those files belong to is lost with it:

| What | Where it is | If it's lost |
|---|---|---|
| Serendip's store: every Project, Component, Deployment, role assignment, policy, Approval and audit record | an SQLite file on `serendipd`'s machine | all of it is made again by hand, and the audit history is gone |
| The Secrets' values | a volume on the cluster | every password and key is gone |
| The key that opens them, and the root token | one file on `serendipd`'s machine | the values can't be read, even if their volume survives |
| People, groups, sign-in clients and signing keys | volumes on the cluster | nobody can sign in. People made again get new IDs, so their role assignments match nobody |
| `serendipd`'s settings | its service's environment | set again by hand |

Today's way back ("Restoring onto a new cluster", `operations.md`) starts
from an empty Serendip. The vault's own credentials and key are Secrets, so
they're lost too unless somebody saved them.

## Scope

### In

**Part A: the backup**

1. **One platform backup holds all five rows above**, as one recovery point.
   It's good only if every part is. A part that fails fails the backup, and
   says which one.
2. **The parts agree with each other.** A restored store never names a Secret
   value or a person the same backup should have and doesn't. If that takes a
   short stop of sign-in or of Secrets, its length is measured, shown before
   someone turns the schedule on, and recorded on each backup. Apps that are
   already running keep serving.
3. **It goes to a backup vault** (spec 032), with the same checks, and is
   encrypted before it leaves the machine.
4. **On demand, and on a schedule** with a number to keep. It's off until
   someone sets it. The console recommends a daily one, clearly labelled.
5. **Honest status** (constitution 6). The platform's availability shows the
   last good platform backup, or "never backed up". Failed and overdue ones
   show there, and can raise an alert as in spec 032.
6. **A recovery kit.** The person gets one short text with what a restore
   needs: where the vault is, its credentials and its encryption key. It's
   shown once, and they confirm that they saved it before the first platform
   backup runs. If any of it changes, the status says the saved kit is out of
   date.

**Part B: the restore**

7. **Onto a new, empty Serendip**, on the same or other hardware, from the
   recovery kit alone. It's refused on one that already has Projects, so it
   never overwrites anything.
8. **Look first.** Before anything is written, it shows the backup's time,
   the Serendip version and what's in it. A backup from a newer Serendip is
   refused. One from an older Serendip is brought up to date.
9. **It starts paused.** After a restore nothing is deployed, deleted,
   backed up, expired or sent until a person has reviewed it and resumed.
   Otherwise an unfinished delete or a retention rule from before the loss
   would run at once. The review lists:
   - operations and Approvals that were under way;
   - machines that were in the old cluster;
   - **what the backup can't know:** access removed, keys revoked and Secrets
     changed after it was made are back as they were. The review gives the
     backup's time and says to check them.
10. **Then Serendip makes the cluster match**, by its ordinary reconciling:
    the platform's services, then each app.
11. **Apps' volumes** come from their own backups (spec 032). The review lists
    each volume with its last good backup, and they can be restored together.
    An app whose volume has no backup says its data is missing, and never
    starts on an empty volume without a person saying so.
12. **The old install doesn't fight the new one.** If the lost machine comes
    back, it can tell from the vault that another install has taken over. It
    stops writing there and says so.

**All parts**

13. **Who may.** Only an Owner at `/` sets up, runs, deletes or restores a
    platform backup. Whoever holds the vault's files and key can read every
    Secret, and the docs and the console say so. AI assistants can read the
    status and nothing else.
14. **Interface parity** (constitution 7) and audit, as for other resources.
    A restore is recorded in the restored audit log.
15. **Docs:** `operations.md` gets one recovery procedure that replaces
    today's, plus `storage.md`, `secrets.md`, `identity.md`,
    `authorization.md`, `docs/cli-and-mcp.md`, the risk register and
    `docs/build-vs-adopt.md`.

### Out

- **The cluster's own datastore.** Serendip makes the cluster again from its
  store (open question 1). Anything made by hand with `kubectl` isn't covered,
  and the docs say so.
- **Logs, metrics and traces.** They're history, and large.
- **Images built in the cluster** (open question 4).
- **Restoring over a running Serendip,** such as to undo an upgrade or one
  deleted Project.
- **A standby `serendipd`** (RP-171), and moving the platform's services to
  another node.
- **Point-in-time recovery.** What changed since the last backup is lost.
- **Destinations that aren't S3-compatible,** as in spec 032.

## Affected resources and capabilities

- **Resources:** platform backups, their schedule and the paused state after a
  restore (names in the plan). `BackupVault` may now hold platform backups, so
  its delete guard and search know about them.
- **Capabilities:** Storage (backup), Secrets and Identity, which each gain a
  way to hand over and take back their data, and Alerts.
- **Constitution:** `core/` asks each capability for its part and never names
  a product. A provider that can't give its part says so, and the platform
  backup isn't called complete.

## Acceptance criteria

Live on kind unless stated.

1. **Whole or failed.** A backup holds all five parts. With any one of them
   made unreadable, it fails and names that part.
2. **The parts agree.** Secrets, people and role assignments are written
   without pause while backups run. After restoring each backup, no Secret
   lacks its value and no role assignment names a missing person.
3. **Apps keep serving.** A running app answers throughout a backup. The
   outage of sign-in and of Secrets is measured on the L480 and shown before
   the schedule is turned on.
4. **The disaster test.** The cluster and all of Serendip's state are deleted.
   On a new install, with only the recovery kit:
   - the same people sign in with their old passwords and hold the same roles;
   - every Secret's value matches its checksum;
   - every app runs again, and its volume's files match their checksums;
   - the audit log has the records from before, and the restore.
5. **Without the key** nothing can be read. With a wrong one the reason says
   so, and nothing is written.
6. **An empty install only.** A restore onto a Serendip with a Project is
   refused, and changes nothing.
7. **Paused means paused.** The backup holds an unfinished delete, a retention
   rule with a backup to remove and a due schedule. None of them runs before
   the resume. The review lists the unfinished operations.
8. **What came back is said.** A role assignment removed after the backup is
   there again, and the review warned that this can happen, with the backup's
   time.
9. **A restore cut short** at each step can be run again and ends whole. It
   never leaves a Serendip that looks ready on part of the data.
10. **Versions.** A backup from an older version restores. One from a newer
    version is refused before anything is written.
11. **The old install comes back.** Started again after a restore elsewhere,
    it writes nothing to the vault and says why.
12. **Retention, failures and alerts** work as in spec 032: "keep 3" removes
    the oldest, audited, and a failed or overdue backup shows and fires an
    alert.
13. **No leaks.** No credential, key or Secret value is in the logs, the audit
    log, the API's answers or the CLI's output, except the recovery kit the
    one time it's shown.
14. **Permissions.** A Contributor at `/` and an AI assistant are refused each
    action, and it's audited.
15. **Real hardware.** A backup of the L480's own Serendip is good. Its time,
    memory, size and outage are recorded. It's the user's real data, so it
    isn't restored anywhere without their agreement.
16. **Another kind of machine.** A backup made on kind restores onto K3s on a
    throwaway cloud VM, with test data only.
17. **Lightweight** (constitution 4). With no schedule, nothing new runs, and
    `serendipd`'s idle memory stays within a few MiB of `main`'s.
18. **Parity.** Setting up, running, listing and deleting work through the
    API, CLI and console, and reading the status through MCP too. For the
    restore, see open question 5.

## Open questions

Decided by the user on 2026-12-20: the recommendation on all five, including
question 5's departure from constitution 7 until spec 033 is built.

1. **The cluster's own datastore: leave it out?** Recommended: yes. Making the
   cluster again from Serendip's store also works on different hardware, and a
   datastore copy would bring back the old machines' names and addresses. The
   cost is that anything made by hand in the cluster is lost.
2. **A short stop of sign-in and Secrets during a backup: acceptable?**
   Recommended: yes, at night, if the plan finds no way to copy them while they
   run. The plan sets a limit after measuring.
3. **Same vault and key as the apps' backups?** Recommended: yes, so there's
   one thing to save. The cost is that the one key then opens everything.
4. **Images built in the cluster: build them again?** Recommended: yes, from
   the commit each Deployment runs, and say which can't be because their
   source is gone. Backing up the images would add their full size to the
   vault. It makes recovery slower.
5. **Where does a restore start?** On a new install nobody can sign in with
   their old account yet. Recommended: a command on the machine itself in this
   spec, with "restore from a backup" as a choice in the Setup wizard (033).
   **This departs from constitution 7** until 033 is built, so it needs your
   explicit agreement.

For the plan:

6. How each part is copied consistently, and in what order.
7. Whether the copy runs in the cluster, as volume backups do, or beside
   `serendipd`, where two of the parts are.
8. What in the store belongs to the old cluster (machines, node credentials,
   addresses) and has to be dropped or marked on a restore.
9. Whether every platform object really comes back from the store alone. This
   hasn't been tried, so it's the plan's first live check.
