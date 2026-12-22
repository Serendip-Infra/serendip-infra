# Tasks: Spec 038, Backing up Serendip itself

Status: Approved, 2026-12-20, with `plan.md`.

- **[P]** means the task can run in parallel with the task before it.
- **[A]** means a subagent can do it.
- Run `contract-guardian` before each commit that touches `core/` or
  `providers/`.
- Destructive live checks use a throwaway kind cluster, never `serendip-t018`
  or the L480.

## T001: Live checks: does it come back, and how long is the stop

- **Do:** on a throwaway kind cluster, by hand:
  1. An app with a volume, one with a Secret, and one built from source. Delete
     the cluster, keep only the store file and OpenBao's and ThunderID's
     files, and start Serendip on a new cluster. List what comes back by
     itself and what doesn't.
  2. OpenBao's folder copied after a stop, and after a seal, during constant
     writes, 20 times each. Every copy opens elsewhere with the old key, and
     every value matches.
  3. ThunderID's three volumes put under a new install. The old password, the
     IDs and a token signed before all work.
  4. The time from stop to serving again, for each service and both together.
  5. Whether a built image's release can be used again after a rebuild.
- **Files:** `specs/038-platform-backup/testdata/t001-*`, `plan.md`,
  `docs/decisions/0032-*.md`, `docs/build-vs-adopt.md`.
- **Verify:** each item has a testdata file with commands and output. The plan
  states the stop method, its limit and the image rule. If item 1 fails in a
  way the plan doesn't cover, stop and report to the user.

**Done as** (2026-12-20, on the throwaway cluster `serendip-t038`; evidence in
`testdata/t001-*`):
- **Item 1 holds as planned.** Everything came back except the app with a
  volume and the app built from source, which decision 11 covers.
- **Item 2:** 20 of 20 copies were good after a stop and after a seal. So were
  20 from a running OpenBao, so the test can't prove sealing safe. The plan
  uses the stop (ADR 0032).
- **Item 3:** both passwords, both IDs and a token signed before all worked.
- **Item 4:** both services serve again in 11.3 to 12.5 s, without the copy.
  The limit is 2 minutes.
- **Item 5:** the same commit gives the same tag, and the old release runs
  again. The Build must come before the app (decision 11).
- **Not covered:** a service's own `local` volumes on K3s, and an app whose
  commit can't be built again. T019 backs up `local` volumes on the L480, and
  T014 covers the failed Build.
- **Cleaned up:** the cluster, its saved files and test passwords are gone.

## T002: Core types, validation and the store

- **Do:** plan decision 5's resources and migration 0016: the singleton
  policy, the recovery point, the paused state, the kit's versions and the
  vault mark held. The vault's delete guard.
- **Files:** `core/resource/`, `core/store/sqlite/`.
- **Verify:** table tests for every rule, a migration test from 0015, and
  `go test ./core/...`.

**Done as** (2026-12-20): `core/resource/platformbackup.go` and
`core/store/sqlite/platformbackup.go`.
- **One policy** is kept by the store's unique key, so two saves at once can't
  make two.
- **The vault mark** remembers the place it was held, so a vault pointed
  elsewhere isn't taken for one that was taken over.
- **The vault's guard** also counts platform backups and their policy.
- **From the review:** the kit's record holds only what a kit contains, so a
  setting added to vaults later can't make saved kits look out of date.
- **For T006, T012 and T013:** the mark and the restore aren't resources, so
  their callers write the audit record.

## T003: Copying the store [P]

- **Do:** `sqlite.Snapshot` with `VACUUM INTO` on its own connection, an
  integrity check and a checksum. A clear error when the disk is full.
- **Files:** `core/store/sqlite/snapshot.go`.
- **Verify:** a test copies during constant paired writes, and each copy is
  consistent. A failed copy leaves no file.

**Done as** (2026-12-20): 10 copies during constant paired writes, all
consistent, and no write failed. A copy never overwrites a file, and looking
for a missing store doesn't create one. A full disk is `ErrDiskFull`; the test
makes SQLite answer that code with a full database, not a really full disk.

## T004: Streaming exec [P]

- **Do:** plan decision 3: input of a known length, and output to a writer
  with no 1 MiB limit.
- **Files:** `providers/kubernetes/`.
- **Verify:** tests against the fake server, with a cut connection and a short
  input. On kind, 200 MB goes in and comes out with the same checksum.

**Done as** (2026-12-20, on `serendip-t018` in a namespace of its own):
`Client.ExecStream`, and the live check `exec_live_test.go`.
- **200 MB** went in in 4.5 s and came back in 1.5 s, with the same checksum.
- **Found and fixed:** when a command closes its output or error stream early
  (`head -c N >file`), the node closes the whole connection. The file is then
  short, and the command still exits 0. `ExecStream` runs each command under a
  `sh` that keeps both open. 72 of 72 such sends then arrived whole.
- **For T006:** "sent" doesn't prove "received", so the Job checks the
  checksum.

## T005: Secrets and Identity hand over their state

- **Do:** `StateKeeper` in core, and both providers' stop, start and volume
  list. Automatic unsealing pauses. Setup undoes a stop left over.
- **Files:** `core/reconcile/`, `providers/secrets/openbao/state.go`,
  `providers/identity/thunderid/state.go`.
- **Verify:** provider tests. On kind, stop and start each 10 times. A
  `serendipd` killed while they're stopped starts them when it's back.

**Done as** (2026-12-20, on `serendip-t018`): `reconcile.StateKeeper`, with
`openbao.Provider` and `thunderid.State`. The live check is
`cmd/serendipd/statekeeper_live_test.go`.
- **10 of 10 rounds:** both stopped in 6 to 8 s and served again about 4.2 s
  later.
- **"Stopped" uses the workload's own pod selector,** found in review: with
  labels written in the code, a renamed one would match no pod, and a running
  service would look stopped.
- **Left stopped,** as by a killed `serendipd`: its next start had Secrets back
  after 16 s and sign-in after 33 s.
- **Unsealing isn't paused,** since OpenBao is stopped and not sealed (plan
  decision 4).
- **For T007:** a `serendipd` that starts during a copy starts the services, so
  a backup found in `Copying` at a start must fail. Setup that runs again
  during a copy starts them too, so the state is checked again after each copy.

## T006: The platform runs in the backup provider

- **Do:** plan decisions 1 to 3: the waiting copy Jobs, the upload, the
  manifest last, reading a manifest, fetching, forgetting, and the owner mark.
- **Files:** `providers/backup/restic/`, `core/reconcile/backuprunner.go`.
- **Verify:** tests for each exit code and a Job killed at each step. On kind,
  a backup without its `host` part is never listed.

**Done as** (2026-12-20, on `serendip-t018` with services and an S3 store of
its own): `PlatformBackupRunner`, `PlatformRestorer` and `VaultMarker` in
`core/reconcile/platformrunner.go`. The live check is `platform_live_test.go`.
- **A whole backup:** ready in 5 to 8 s with nothing stopped, the copy took
  0.3 s, and it came back with every checksum, owner and mode. What had been
  added to the volumes since was gone.
- **Never listed:** one whose `host` part wasn't written, and ones with a Job
  killed while waiting and while uploading. The next backup worked after each.
- **The `host` part's Job starts first,** since it makes the repository. Two
  that make it at once could leave one that neither opens.
- **Reading back** is one waiting Job that commands run in, so listing takes
  6 s. It writes nothing to the vault, not even a lock.
- **Found in review and fixed:** a slow node could make an upload look
  started when it wasn't. A host part sent twice could be uploaded half
  written. A `host` upload that missed files left a backup that was listed.
- **For T007:** give `PlatformRun.Limit` time for the image pull, the copy and
  the uploads together. Compare the files `FillPlatformPart` answers with the
  manifest (T012).

## T007: The backup reconciler

- **Do:** plan decisions 1, 2 and 4, with the Approval and the outage
  recorded.
- **Files:** `core/reconcile/platformbackup.go`, `cmd/serendipd/`,
  `core/reconcile/CLAUDE.md`.
- **Verify:** criteria 1 and 2 live (20 backups under constant writes), and
  criterion 3's apps keep answering. `serendipd` killed at each step leaves
  both services up and no good-looking partial backup.

**Done as** (2026-12-20, on `serendip-t018` with a copy of its store and an S3
store outside the cluster): `PlatformRecoveryPointReconciler`, wired in
`cmd/serendipd/platformbackup.go`. The live check is `testdata/t007-live.py`.
- **20 of 20 backups succeeded** while 16,232 Secret values and 1,070 people
  with a role were written. Each was restored on its own: every file matched
  its manifest, every Secret had its value, none older than the last one
  acknowledged before the stop, and every role named a person who exists.
- **The outage,** from the stop to both serving again: 11.0 s median, 12.7 s
  worst. The app answered all 4,473 requests.
- **`serendipd` killed at 5 moments:** both services served again 40 to 50 s
  after the kill, most of it its own start. The backup killed before the stop
  went on and succeeded. The other four failed and left nothing in the vault.
  Unit tests kill it before and after each of 20 steps.
- **Found live and fixed:** the vault's mark refused the install's real ID,
  which isn't a UUID. The tests had used UUIDs.
- **Found in review and fixed:** a failed request to start the services wasn't
  repeated until the upload ended. Now it is, and if none is accepted in 2
  minutes the backup fails with nothing uploaded. Services that don't come back are now said
  in the backup's condition. The store's copy is removed first.
- **The final build** was checked again with 2 backups (11.1 to 12.3 s) and
  every kill. The 20 ran on the build before the last review fix.
- **For T008:** writes to Secrets and sign-ins are refused during the stop, so
  the schedule's default time should be a quiet one.
- **For T009:** nothing but the store starts a backup yet. The live check
  writes the policy, the confirmed kit and the backups there itself.

## T008: Schedule, retention, status and alerts

- **Do:** plan decision 12 but for the permissions, reusing spec 032's
  schedule and retention code.
- **Files:** `core/reconcile/`, `core/resource/alerting.go`, `core/topology/`,
  `api/availability_handler.go`.
- **Verify:** criterion 12 live, with "never backed up" shown on a new install.

**Done as** (2026-12-21, on `serendip-t018` with a copy of its store and an S3
store outside the cluster): `PlatformBackupPolicyReconciler` in
`core/reconcile/platformbackuppolicy.go`, the `platformBackupHealth` alert
condition, and `platformBackup` in `GET /v1/availability`. The live check is
`testdata/t008-live.py`.
- **A new install** answers "never backed up: there's no platform backup
  policy".
- **Keep 3:** four scheduled backups ran at their minute. The fourth deleted the
  first from the vault, under one Approval decided by policy, with an audit
  row. The availability answer then gave the newest good backup's time.
- **A failed backup** showed as `LastBackupFailed` with its reason, and the
  alert fired 42 s later. The next good one resolved it.
- **Overdue** is in the unit tests only: a good backup minutes old is never
  overdue.
- **Found in review and fixed:** without a schedule, or with a newer failed
  backup, the health said "good". Now it says when the newest good one was
  taken and that nothing makes new ones, and a newer failure always shows. A
  delete from the vault could race a backup that starts later: none starts
  while one is pending. Retention no longer deletes in a vault another install
  has taken over.
- **For T009:** set `PlatformRecoveryPointSpec.Install` on backups asked for
  by hand: without it a deleted backup stays in its vault. The policy's
  `Since` is set when it's saved.

## T009: API, the recovery kit and permissions

- **Do:** the routes, plan decision 6, and the new actions.
- **Files:** `api/`, `core/policy/`.
- **Verify:** tests for each refusal (401, 403, 409, 422). Criterion 14: a
  Contributor at `/` and an AI assistant are refused and audited. A changed
  store key makes the kit out of date.

**Done as** (2026-12-21, unit tests): `api/platformbackups.go`, the kit's text
in `core/resource/recoverykit.go`, and the actions in `core/policy`. The tests
are `api/spec038_platformbackup_test.go` and `recoverykit_test.go`.
- **Routes:** the policy is a singleton at `/v1/platformbackup/policy`, like
  the heartbeat (GET, PUT, DELETE with an Approval). The kit is `POST
  …/policy/kit` then `…/policy/confirmkit`. Backups are under
  `/v1/platformbackup/backups` (ask now, list, get, delete with an Approval).
  All are decided at `/`.
- **Actions:** `serendip/platformbackups/policy/*` and
  `…/recoverypoints/*`. Contributor's NotActions hold back their writes,
  deletes and actions, but not reads. All but reads are person-only, so an AI
  assistant is refused (403), not sent for approval.
- **The kit** is a text file of `name: value` lines that ends with a check
  code (40 bits of a SHA-256 of the fields). Confirming means typing the code.
  The kit is made again to compare, so one made before a key changed doesn't
  confirm. `ParseRecoveryKit` is for T012, and refuses a kit that was changed
  or copied short. Serendip keeps only when and for whom a kit was shown
  (`kitShownAt`, `kitShownTo`).
- **Kit out of date:** `reconcile.KitSourcesNow` is shared by the API and the
  health. A rotated store key makes the saved kit out of date, and a new kit
  confirms.
- **Changing the policy's vault** drops the saved kit, so no backup runs until
  a kit for the new vault is confirmed.
- **Pulled forward from T010:** the catalogue's nine operations, their rows in
  `docs/cli-and-mcp.md`, and the two kinds for `approvals_request`. The parity
  tests needed them. Reads are on MCP, and the rest are left off with a
  reason.
- **Found in review and fixed:**
  - Making a kit didn't check that the caller may read the vault and the
    values of its three Secrets. It does now, so an Owner at `/` without a
    Secrets role is refused (403), as when naming those Secrets in a vault.
  - A CA certificate pasted with indents, blank lines or CRLF could make a kit
    whose check code failed at restore time. Its lines are now trimmed, blank
    ones are dropped, and `Text` reads its own output back before showing it.
  - Parser errors quoted text from the kit. Now they name only the line.
  - A status-only write kept a stale spec on a retry. Now it takes the spec
    from each fresh read.
- **Left as is, by design:**
  - The schedule can make a backup between the "one under way" check and the
    create. The second waits for the first, then runs.
  - The 8-character confirmation is as weak as the vault key's, and it proves
    only that the person has the text.
  - A Secret read that fails is logged with its provider error, as
    `backupvaults` already does. That error holds no value.
- **For T010:** `kit create` answers `{policy, kit}`: the CLI should print the
  kit's text as is, as `backup vault create-key` does with its key.

## T010: CLI and MCP [P] [A]

- **Do:** `serendip platform-backup …`, and the status for MCP.
- **Files:** `cmd/serendip/`, `api/catalog/`, `docs/cli-and-mcp.md`.
- **Verify:** the catalogue parity test, and each command run on kind.

**Done as** (2026-12-21, on `serendip-t018` with a copy of its store): the
catalogue, the commands and their rows in `docs/cli-and-mcp.md` came with T009,
so T010 is how the CLI prints. The live check is `testdata/t010-live.py`, the
tests `cmd/serendip/platformbackup_test.go`.
- **`kit create`** prints the kit alone on stdout, as the server made it (no
  `\r`, no control characters), so `> kit.txt` saves exactly what a restore
  reads. What to do next goes to stderr, and doesn't repeat the check code:
  copying it from there would confirm a kit nobody saved. `--json` gives the
  answer as is.
- **`list`** shows each backup's phase, the size of its parts, how long sign-in
  and Secrets were stopped and whether the schedule made it (`Succeeded, 71.0
  MiB, stopped 10s`). A failed one shows its Ready message.
- **Live, every command** through the CLI, with nothing written to the store:
  `policy get` and `kit create` without a policy (404), `policy set`, `run`
  before the kit is confirmed (409), `kit create`, `kit confirm` with a wrong
  code (422) and the saved kit's, `run` (succeeded in 40 s, stopped 10 s),
  `list`, `get`, `delete` (an Approval, gone from the vault too) and `policy
  delete` (an Approval). `GET /v1/availability` gave the new backup's time.
- **MCP:** the three reads are tools and the writes aren't (the parity tests).
  Run live after a new sign-in (2026-12-21, `t010-run2.out`, all 25 checks
  pass): `tools/list` has exactly the three reads, and each answered with the
  live policy and backup.
- **Seen live:** `policy set` with a vault made a second before answers 409
  "the vault hasn't been checked yet; try again in a moment". That's by design
  (the vault's check runs first); the script retries, as a person would.

## T011: Preparing a restored store

- **Do:** plan decision 10, the new install ID and the paused mark, in one
  transaction. Version checks.
- **Files:** `core/store/sqlite/restoreprep.go`.
- **Verify:** a table test per row of decision 10. A newer schema is refused
  with the file unchanged. Running it twice changes nothing more.

**Done as** (2026-12-21, unit tests): `sqlite.PrepareRestoredStore(ctx, path,
RestoredBackup)`, tested in `restoreprep_test.go`.
- **Checks first, read only:** the file is opened with `mode=ro`, so a refused
  store keeps every byte (the tests compare its SHA-256). It refuses a missing
  file (and makes none), a store or backup schema newer than this build
  (`ErrNewerStore`), a store older than the backup says, and a store whose
  install ID isn't the backup's.
- **Then** the migrations, and one transaction: a new install ID, the
  `platform_restore` row (paused) and decision 10's table, each change audited
  as ctx's actor. Nodes not `Removed` or `Rejected` become `Removed` with a
  `Removed` condition, reason `LostInRestore`, and lose `primary`. Every live
  node credential is revoked; active invitations are revoked; pending or
  claimed operations, and proposed, approved or running plans, fail. Backups,
  platform backups and volume restores under way fail and are settled.
  Volumes' storage, Approvals, role assignments and the audit log are left.
- **The backup being restored** was copied mid-backup, so its own record says
  `Copying`. It becomes `Succeeded`, Ready `RestoredFrom`, with the parts and
  versions T012 reads from the vault, and `finishedAt` the backup's time.
- **Twice:** a store already prepared for the same backup, still paused, is
  left as is (`AlreadyDone`), install ID included.
- **Found in review and fixed:**
  - The prepared store could be left partly in its write-ahead log, which a
    move of the file alone would lose. It's checkpointed (`TRUNCATE`) before
    it's closed, and a close error is returned.
  - A read-only open of a WAL store left an empty `-wal` beside it. The checks
    open it `immutable=1` unless a log holding data is there.
  - The install ID and the restore are read again inside the transaction, and
    a change since the checks is a conflict.
  - A run after a person resumed said "not the backup's store". It's now
    `ErrAlreadyResumed`.
  - A store from before migration 0016 has no restore table, which counts as
    no restore. The read-only open waits on a lock (`busy_timeout`).
  - The tests compare every file beside the store, check each refusal's
    message, and add: a failure part way through changes nothing, another
    backup and a resumed store are refused, and nothing is left in the log.
- **For T012:** set the audit actor and interface on ctx, pass the manifest's
  parts and versions, and `RestoredAt` (zero takes the clock). Check that
  `serendipd` isn't running first, since the function can't.

## T012: The restore command

- **Do:** plan decision 8, with the journal and the running check.
- **Files:** `cmd/serendipd/restore.go`, `main.go`, `providers/`.
- **Verify:** criteria 5, 6, 9 and 10 live on kind, cut short after each of
  the 8 steps and run again.

**Done as** (2026-12-21, a throwaway kind cluster, `serendip-t038r`, deleted
after; the source was a copy of `serendip-t018`'s store): `serendipd restore`
in `cmd/serendipd/restore.go` and `restore_wiring.go`. The tests are in
`restore_test.go`, the live check is `testdata/t012-live.py`, and its log is
`t012-live.txt` (all pass).
- **The steps:** look, refuse and ask write nothing. Then 4 to 8b are each
  recorded in a journal beside the store (`<store>.restore.json`): fetch and
  check, Secrets, sign-in, the store, the mark, the move. Each can be run
  again. The fetched files wait in `restore-<backup>/` beside the store, which
  is removed before the journal says finished.
- **The running check:** `serendipd` now holds a lock on `<store>.lock` while
  it runs (`flock`, `LockFileEx`, from `golang.org/x/sys`, already a
  dependency). The restore takes the same lock, and `serendipd` refuses to
  start while a journal is unfinished.
- **Refused, nothing written** (live): a kit with the wrong encryption key
  (`WrongKey`), one with the wrong access key (`BadCredentials`), a backup of
  format 2 from a build made for it, no confirmation, a store with 4 Projects,
  and a `serendipd` running on the store. The only file made is the lock's.
- **Cut short and run again** (live): killed after the fetch, 2 s into the
  Secrets step, after it, 15 s into the sign-in install, and, through a
  build that exits at a chosen step before the journal records it, after the
  sign-in, store, mark and move steps. After each, `serendipd` refused to
  start and the store in place was the empty one, until the move. The last
  run then finished in 6 s.
- **What it left** (live): the store paused, with a new install ID and the 4
  Projects, its restore audited (2 rows); the vault's mark the new install's;
  the backup's keys and admin password; sign-in installed with no replicas;
  no Job or Secret left. The empty store and keys that were there are moved
  aside.
- **An older backup** (criterion 10): a build with a migration 0017 restored
  the schema-16 backup, brought up to 17.
- **Found live and fixed:**
  - The vault's mark couldn't be read: the S3 client waits for the cluster's
    own address ranges, which only `serendipd`'s alerts loop set. The
    restore reads them from the new cluster first.
  - A wrong access key said `Unreachable`, as a Job on the cluster can only
    say it failed. The restore now reads the mark from this machine before
    it lists, so the vault's own answer gives the reason.
- **Found in review and fixed:** a finished journal blocked every later
  restore (now it's kept under another name, unless it's this restore and
  its store is still in place). The folder holding keys could outlive the
  restore. Files moved aside could be written over: each now takes a free
  name. A stray store in place after the move was taken for the restored
  one: the move checks the install ID. A store a `serendipd` never got to
  migrate was refused as unreadable. The kit's keys are hidden in every
  error, should a provider quote one.
- **Left as is, by design:**
  - The mark is taken before the store moves into place (RP-274).
  - Each run of the sign-in step installs the chart again. It's slow on a
    small machine, but the fill then replaces what the install made.
  - `testAfterStep` is nil in every real build; the live check's build sets
    it from a file given to `go build -overlay`, kept out of the repo.
- **For T013:** the restored store is paused but nothing enforces it yet. A
  `serendipd` started on it today runs everything, so T013 comes before any
  start on a restored store outside a throwaway cluster.
- **For T017:** the procedure needs `--kubeconfig` (or `SERENDIP_KUBECONFIG`),
  `--credentials` where the keys go, the settings file
  `restored-settings.env`, and helm on the PATH.

## T013: Paused, the review and the resume

- **Do:** plan decisions 9 and 11.
- **Files:** `cmd/serendipd/main.go`, `api/`, `core/reconcile/`.
- **Verify:** criteria 7 and 8 live. A test goes through every write route and
  finds each one refused while paused. Over 30 minutes paused, nothing
  changes but the platform services.

**Done as** (2026-12-21, a throwaway kind cluster, `serendip-t038p`, deleted
after; restored from T012's format-1 backup): `reconcile.Pause`
(`core/reconcile/pause.go`), `pauseGate` and the review's routes
(`api/platformrestore.go`), and the held start in `cmd/serendipd/main.go`.
The tests are in `api/spec038_paused_test.go`, `core/reconcile/pause_test.go`,
`cmd/serendipd/pause_test.go` and the store's `TestResumePlatformRestore`. The
live check is `testdata/t013-live.py`, and its log is `t013-live.txt` (all
pass).
- **Paused:** a store with an unresumed `platform_restore` row starts paused.
  The API answers reads and refuses every other route with 409
  `urn:serendip:problem:paused`, each refusal audited. The engine, the ops
  loops, the networking loop, the built-in runner and the agent channel wait
  for the resume. Startup sweeps that write, and removing the assignments of
  API keys not configured here, run at the resume, before writes reopen. A
  restart stays paused. The test sends every write route, as an Owner, and
  finds each refused and audited; after the resume a create answers 201.
- **The review** (`GET /v1/platform/restore`, Reader at `/`): what the backup
  can't know, with its time, the unsettled approvals, nodes lost in the
  restore, Deployments to build again, and each volume's default choice.
  `POST /v1/platform/restore/approvals/{id}/cancel` settles an approved,
  unexecuted one as `Failed`, `CancelledInReview`.
  `POST /v1/platform/restore/resume` takes the review's version and each
  volume's choice (recorded only, until T014). Both are a person's, Owner
  only, audited. CLI `serendip platform-restore review|cancel-approval|resume`;
  the review is an MCP read.
- **Criterion 7, live:** seeded into the restored store, an approved delete
  of a Deployment, a policy keeping 1 with two older scheduled good backups,
  and a daily schedule due 8 minutes into the pause. The review listed the
  delete as cancellable. Nothing ran while paused: the store changed only by
  audited refusals, and neither the vault nor any app or application platform
  object changed. After the resume, by the CLI, the delete ran (33 s), the
  missed schedule made a backup that succeeded, and retention removed the
  oldest backup by policy; only then did the vault change.
- **Criterion 8, live:** an assignment removed from the source after the
  backup was there again, and the review said so with the backup's time.
- **30 minutes paused, live (first round):** nothing changed but the
  platform services' own setup and 6 audited refusals.
- **Found live and fixed:** a paused start removed the restored assignments of
  API keys this machine doesn't configure, a delete while paused. It now waits
  for the resume, so the keys can be set first. The first round's seeds were
  wrong for the reconcilers (an unscheduled old backup, a `nextRun` the policy
  recomputes), so retention and the schedule had nothing to do; the second
  round seeded them as the schedule makes them.
- **Found in review and fixed:** the engine re-read the pause and could
  start early; sweeps ran after writes reopened; a closed agent listener was
  left open; a failed re-read after the resume answered 500; the refusals
  weren't audited; the touch before a cancel read then wrote.
- **Left as is, by design:** sign-in records principals, a newly configured
  API key gets its Owner assignment, and the platform services are set up and
  repaired while paused (RP-275). A cancel moves the review's version
  without an audit row of its own; the approval's change is audited.

## T014: Apps after a resume

- **Do:** the volumes' choices, and images built again (T001's rule).
- **Files:** `core/reconcile/`, `api/`.
- **Verify:** on kind, an app with a restored volume, one set to start empty,
  one left for later and one built from source each end as chosen. A source
  that's gone is named.

**Done as** (2026-12-21, a throwaway kind cluster, `serendip-t038p`, deleted
after; restored from a backup `testdata/t014-source.py` made on a copy of
`serendip-t018`'s store): `core/reconcile/restoredvolumes.go` and
`restoredimages.go`, the resume in `api/platformrestore.go`, the store's
`RestoredImages` and an atomic `ResumePlatformRestore`, and
`(*Builds).ImageExists` in `providers/build/openchoreo/registry.go`. Unit
tests are in `core/reconcile/restoredvolumes_test.go`, `restoredimages_test.go`,
`api/spec038_paused_test.go`, the store's `TestRestoredImages` and
`registry_test.go`. The live check is `testdata/t014-live.py`; the logs are
`t014-source.txt` and `t014-live.txt` (all pass).
- **Volumes:** the resume writes each Volume's choice (`status.resume`), in
  the same transaction, audited as the person. The Volume's reconciler
  carries it out only once it has seen the storage is gone. Storage that came
  back with the cluster keeps its data and the choice is dropped, so nothing
  is replaced without an Approval. An app waits while a choice is pending.
- **Images:** the resume lists each source Component with a Deployment, at
  the commit of its newest good Build of that image. The registry is asked;
  a missing image is built again at that commit as `system:auto-build`, and
  its Deployments are applied only after. A failed rebuild marks it `Lost`
  and names the repository, branch and commit in the review and in the
  Component's `Built` condition. The registry not answering yet is a quiet
  wait.
- **Live:** vol-restore restored its backup (file checksum as at the source,
  Ready at +71 s). vol-empty ran on new, empty storage (+60 s). vol-later
  waited `DataMissing` with no storage made. A resume without vol-empty's
  choice was refused, naming it. `t014-pub`'s image was gone and built again
  at the same commit (+751 s); both its Deployments were held until then.
  `t014-priv`'s seeded, missing commit failed to build and was named.
- **Found live, now T014a:** OpenChoreo's releases live only in the cluster.
  A Deployment pinned to a release can't run after a restore, and an
  unpinned one runs under a new release name (RP-278, plan decision 13).
  The live check expects that until T014a.
- **Found live and fixed:** a missing place with a recorded claim read
  `Pending`, so a "later" app was deployed on empty storage; it now reads
  `DataMissing`.
- **Found in review and fixed:** a nil map in the image cache, adopting a
  rebuild by name without its commit, a registry not answering read as
  missing, a URL's query in a message, and the resume clearing a Volume's
  storage without seeing it was gone.
- **Left as is, by design:** an image's state changes aren't audited
  (RP-277); a source app waits for its image, and some are built again
  (RP-276).

## T014a: Releases come back with the backup

- **Do:** plan decision 13. Added 2026-12-21, after T014's live check found
  pinned Deployments can't run after a restore (RP-278).
- **Files:** `core/reconcile/`, `providers/backup/restic/`,
  `providers/application/openchoreo/`, `cmd/serendipd/`, `api/`.
- **Verify:** on kind, after a restore and resume, a Deployment pinned to an
  old release runs it under the same name, and the Component's releases list
  is the source's. A Deployment whose release isn't in the backup waits,
  naming it, and the review lists it.

**Done as** (2026-12-21, a throwaway kind cluster, `serendip-t038p`, deleted
after; restored from a backup `testdata/t014a-source.py` made on the dev
cluster `serendip-t018`, cleaned up after): backup format 2 adds
`releases.json` to the host part, `PlatformBackupDeps.Releases` read before
the stop. The restore keeps them in `restored_releases` (migration 0017).
`core/reconcile/restoredreleases.go` puts each Component's back after the
resume, before its Deployments run, through the platform's `ReleaseKeeper`
(`SaveReleases`/`PutReleases` in
`providers/application/openchoreo/deployments.go`, same names and content,
creation time in `serendip.dev/created`). A missing pinned release of a
Component older than the backup reads `ReleaseNotRestored`, and the review
lists it (`missingReleases`). Unit tests are in `restoredreleases_test.go`,
`restoredimages_test.go`, `platformbackup_test.go`,
`restoreprep_test.go`, `cmd/serendipd/restore_test.go` and `setup_test.go`,
`deployments_test.go` and `api/spec038_paused_test.go`. The live check is
`testdata/t014a-live.py`; the logs are `t014a-source.txt` and
`t014a-live.txt` (all pass).
- **The first live run found a T014 gap:** a source app pinned to an older
  build's release ran an image T014 never rebuilt (`ImagePullBackOff`).
  Plan decision 11 asks for one rebuild per release's image. Each saved
  release now keeps its image, and the resume plans one `RestoreImage` per
  image (`Pinned`, `Releases`). Each is rebuilt at its own commit. A
  Deployment waits only for its own (`Held(comp, release)`), and a Build
  that remakes an older image is never the Component's own (`OwnBuilds`).
  Rerun: t014-pub's two images were rebuilt at `23d9050bf200` and
  `d6798a8b7113`; its pinned Deployment ran its release, and the Component
  kept its current image.
- **Reviews:** contract-guardian and go-reviewer; every finding fixed but
  three edges, accepted in RP-278: a pinned app waits on its Component's own
  image too; a release with no image recorded isn't held; and a remade older
  image's Build never counts for the Component. RP-279 is the cost of
  keeping every release.
- **For later:** t014-priv's rebuild failed at checkout (exit 128) both
  runs: the private repository's access in this setup, not T014a's.

## T015: The old install steps back

- **Do:** plan decision 7 for platform and apps' backups and deletes.
- **Files:** `core/reconcile/`, `providers/backup/restic/`.
- **Verify:** criterion 11 live: the vault's object list is the same before
  and after the old install runs for an hour with schedules due.

**Done as** (2026-12-21, on the dev cluster `serendip-t018`, a copy of its
store, cleaned up after): `core/reconcile/vaultguard.go`'s `VaultGuard` reads
the vault's mark before each write, only for a vault whose mark this install
held (RP-256 otherwise). It runs through `VaultAccess.write` (an app's
backup, at the queue and the start; an app's restore, which locks the
repository; the deletes of app and platform backups; a platform backup's
parts), the vault's own check (`UseGuard`) and `holdVault`, which now reads
the mark before its check writes a test object. On another install's mark
it notes `TakenBy` once (audited, under a lock), tells `Taken` (serendipd
queues the BackupVault, whose check input holds the note, so it shows
`TakenOver` at once) and never asks the vault again. Taken-over deletes end
locally, leave the files and log why. The vault's search stays a read (no
lock). `providers/backup/restic/` needed no change. RP-280. Unit tests are
in `vaultguard_test.go`, `volumerestore_test.go` and `platformbackup_test.go`.
The live check is `testdata/t015-live.py`, the log `t015-live.txt`.
- **Live, an hour with everything due:** the mark was rewritten with a new
  install's ID as a restore's last step does. Then the old install got an app
  backup asked for, its policy due, a backup deleted, another restored into a
  second Environment, a platform backup asked for, the platform policy due
  and a platform backup deleted. In 120 looks the vault's 22 objects never
  changed, and Garage's request log had no PUT, POST or DELETE under the
  prefix, only the guard's one GET of the mark. Each one failed or ended
  with `TakenOver`, and the app kept its data.
- **The first run** passed criterion 11 too, but found two gaps in what is
  shown: the vault kept "Verified" until its next check (fixed with
  `Taken`), and the script never deployed the restore's Environment, so the
  restore waited (spec 032's rule, not a gap). The rerun's one FAIL was the
  script still matching a log line reworded between the runs; the two lines
  are in the log ("left in its vault, which another Serendip … has now"), and
  the script now matches them. Its clean-up (`t015-clean.txt`) left nothing
  of the run on the cluster; its one FAIL lists only the platform's own
  PVCs, a script bug (an app with no volume matched every name), since fixed.
- **Reviews:** contract-guardian and go-reviewer; all fixed, but the guard
  built on each call when none is wired (serendipd always wires one), and no
  unit test of a failed platform backup's own clean-up after a takeover (it
  needs a backup that fails after uploading; the branch is the delete path's,
  which is tested).

## T016: Console

- **Do:** the platform backup page (status, schedule, kit, backups), the
  paused banner and the review. The outage is shown before the schedule is
  turned on.
- **Files:** `ui/`.
- **Verify:** `pnpm -C ui test` and the build pass. Each page is checked in a
  browser on kind, in light and dark.

**Done as** (2026-12-22): `ui/src/screens/PlatformBackup.tsx` (loaded on
demand), `ui/src/lib/platformbackup.ts`, the banner in `App.tsx`, a section on
the Platform page and a line in the Nodes page's availability. Tests in
`screens/platformbackup.test.tsx` (10); typecheck, 445 tests and the build
pass (first load 169.7 of 176 KiB). The live walk is
`testdata/t016-live.py` and `t016-walk.mjs`, its record `t016-live.txt`, the
screenshots `t016-NN-*` in both themes.
- **The page** (`/platform/backup`): the health from `GET /v1/availability`,
  who can read every Secret, the schedule (the recommended daily 03:00,
  keep 7, labelled), the kit (shown once, confirmed by its check code, out of
  date said), Back up now (held until the kit is saved, with why), and the
  backups with their stop in seconds and size. **The outage before the
  schedule:** the form says the last stop measured here, or that it hasn't
  been (then T001's 12 s on a test machine), and the 2-minute limit.
- **One backup** (`/platform/backup/:id`): its parts, versions, the stop's
  approval; delete through `DeleteConfirm`.
- **Paused:** a banner on every page, linking to the review
  (`/platform/restore`): approvals to cancel, lost machines, what ended,
  images to build and missing releases, each volume's choice ("Start empty"
  never preselected; one without a backup must be chosen), the resume with
  the review's version. After it, each image's state.
- **Live on kind** (2026-12-22, a copy of the dev store): every step in both
  themes, a real backup (12 s stop, 76.4 MiB), its delete, then the copy
  restarted paused, the review and the resume.
- **Found live and fixed:** the kit's screenshots were readable (an injected
  style is refused by the CSP; the pictures were deleted, and the walk now
  swaps the text out); the banner stayed up to a minute after the resume (the
  resume now tells it); a long notice squeezed its icon (`.notice svg`).
- **Not seen live after the fixes:** the three fixes have tests or are CSS
  only; the walk wasn't run again.

## T017: Docs [P] [A]

- **Do:** spec item 15. One recovery procedure replaces "Restoring onto a new
  cluster". Risk entries from RP-271 on, including the plan's risks.
- **Files:** `docs/`.
- **Verify:** T018 follows the procedure as written, with no other help.

**Written** (2026-12-22, docs only; the verify is T018's, so #593 closes with
it). **Verified** by T018 (2026-12-22): kind to kind and kind to K3s, each
followed the procedure as written, step by step, with no other help. One
line was added: what an app reads while paused (T018's fix).
- **`operations.md`:** "Serendip's own backup" (the parts, the stop, setting
  it up with the kit, health and alerts, where to use it) and "Recovering from
  a lost machine", which replaces "Restoring onto a new cluster": a new
  machine, `serendipd restore`, settings and the start, the review, the
  resume, after it, the old machine coming back, and spec 032's steps kept as
  "Without a platform backup". "Losing the primary" points to it.
- **`storage.md`** "Platform backups in a vault" (the repository, the owner
  mark, taken over, the delete guard); its "Not built" keeps only the
  cluster's datastore. **`secrets.md`** and **`identity.md`** "In a platform
  backup". **`authorization.md`** "Platform backups" (routes, actions,
  paused) and the restore beside break-glass. **`cli-and-mcp.md`** "Serendip's
  own backup", with `serendipd restore`'s flags. **`build-vs-adopt.md`:** the
  datastore copy, backing up images and a console restore, rejected.
- **Risks:** RP-281 to RP-287, the plan's risks not yet in the register (the
  kit, a stop that doesn't end, the pod, the old install, what comes back,
  versions, what's left out); RP-276 already had the commit that can't be
  built. RP-280's index row was missing, now added.
- **Checked against the code, not run:** every command, flag, route, action,
  reason and file name in the procedure (`restore.go`'s flags and messages,
  the catalogue's `--policy`, `--lastCharacters`, `--version`, `--volumes`,
  the health reasons, the vault's delete guard, the audit actor
  `restore:<user>`). Fixed while checking: a vault read is checked when
  making the kit, not when saving the policy.

## T018: The disaster test

- **Do:** criterion 4 in full on kind, then criterion 16: a backup from kind
  restored onto K3s on a throwaway Google Cloud VM, test data only.
- **Files:** `specs/038-platform-backup/testdata/t018-*`.
- **Verify:** criteria 4, 13 and 16 pass, with the logs, audit log and API
  answers searched for every test secret. The VM is deleted.

**Done as** (2026-12-22, a throwaway kind cluster for each machine, then a
throwaway Google Cloud VM, all deleted after): `testdata/t018-live.py` (kind)
and `t018-k3s.py` (K3s), logs `t018-live.txt` and `t018-k3s.txt` (all pass).
- **Criterion 4, kind to kind:** a new install on `serendip-t038s` got ana
  (Reader at `/`), bo (Contributor at the Project) and the administrator,
  three Secrets and the vault's two keys, an app with a volume (two files), one
  with a Secret, one built from source, an app backup, then the policy, the kit
  and a platform backup (1.9 MB, 37 s). The cluster and the whole state folder
  were deleted: only the kit was kept. On a new cluster, `serendipd restore`
  as written in `operations.md` (132 s, answering `restore`), then the
  restored settings with this machine's, the start (ready in 297 s, paused),
  the review (the volume with its backup; the source app to build again) and
  the resume by the CLI. After it: the three sign in with their old passwords
  and may do exactly what they could before (5 probes each); every Secret's
  value matches its checksum; the three apps run on the new cluster (Ready
  51 s, 61 s and, after the rebuild, 344 s after the resume), the volume's
  files match, the app's Secret is in its environment; the 6 role assignments
  are the same; all 95 audit rows up to the backup's copy of the store are
  there, with the restore's and the resume's. The 6 rows after the copy are
  the backup's own progress, which the restore writes as Succeeded.
- **The procedure's last step:** the health said `RecoveryKitOutOfDate`; a
  new kit, confirmed, and a platform backup of the restored install, then
  `BackedUp`.
- **Criterion 16, kind to K3s:** that backup restored onto K3s on a throwaway
  VM (e2-standard-4, Ubuntu 24.04, K3s by `serendip-agent bootstrap`,
  serendipd in a systemd unit with the restored settings), with the gateway on
  port 30099, not the backup's 30098, so the issuer's address changed. The
  vault was reached at the kit's own address through an SSH reverse forward.
  Restore 102 s, ready in 127 s, every criterion 4 check passed again (the
  source app rebuilt in 262 s), the audit log holding both restores. The VM
  was deleted and none is left in the project.
- **Criterion 13:** the test secrets (Secret values, passwords, the vault's
  keys, both kits' keys, OpenBao's root token and unseal key, the API key),
  plain and base64, are in none of: both installs' `serendipd` logs and the
  K3s journal, the source's and both targets' audit logs, every API answer
  the harness got (but Secret values' reads), all CLI output (but the kit
  and the vault key, each shown once), the restores' output, and the run logs.
  `restored-settings.env` holds the API keys by design (`operations.md`).
- **Found live and fixed:** while paused, and until each reconciler ran after
  the resume, every Deployment read Ready `True` "ReleaseBinding is ready"
  from the backup, though nothing ran on the new cluster. The store's prep
  (`core/store/sqlite/restoreprep.go`) now sets a Deployment's Ready to
  `Unknown`, reason `RestoredFrom`, audited like the rest of the prep; the
  console shows "Restored, not running yet". Checked on K3s: all three read
  it while paused, and `Ready` again only once running. contract-guardian:
  pass; its two low findings: the console's wording, fixed, and a second
  run, already covered by `TestPrepareRestoredStore_Twice`.
- **Left as is:** the restore's "Type "restore" to go on:" prompt has no line
  break when the answer comes from a pipe, so the next step's line follows
  it. It reads fine at a terminal.

## T019: The L480 and the idle cost

- **Do:** criterion 15 on a day agreed with the user, who runs the `sudo`
  steps and picks the vault. Criterion 17 against `main`.
- **Files:** `specs/038-platform-backup/testdata/t019-*`,
  `profiles/edge-1/bench/results/`.
- **Verify:** time, memory, size and outage are recorded, and the idle memory
  is within a few MiB of `main`'s. Nothing from it is restored.

**Done as** (2026-12-22, on the L480; the user ran the one `sudo` step and
chose the vault): the figures and scripts are in
`profiles/edge-1/bench/results/2026-12-22-spec038-l480/` (`summary.md`). The
backup's checks are `testdata/t019-live.py`, with its log `t019-live.txt`
(all pass).
- **Criterion 17:** `serendipd` idles 1.5 MiB above `main` at the median (41.5
  against 40.05 MiB; 0.6 MiB of it heap, the rest the larger binary), with the
  same CPU. The builds were run interleaved, twice each. With no policy,
  nothing new runs and nothing is made. The upgrade changed no workload or
  pod.
- **Criterion 15:** one platform backup of the L480's own Serendip went to a
  test vault on the desktop's Garage over Tailscale, with the schedule off.
  - It took 51 s from asking to done.
  - Sign-in and Secrets stopped for 9.9 s (10.0 s as checked from outside),
    against about 12 s on kind.
  - 100 MiB of state added 17.4 MiB to the vault.
  - `serendipd` peaked at 52.3 MiB. The backup pods' own memory was at most
    175 MiB (host), 118 MiB (identity) and 38 MiB (secrets).
  - Nothing from it was restored.
- **Criterion 3 there:** the nginx app answered all 143 checks. Only OpenBao's
  and ThunderID's pods were replaced.
- **Found and fixed in the script:** the first run logged the vault key's last
  characters (the `confirm-key` argument). That log line was redacted before
  it was copied, and the script no longer logs the key's characters or the
  kit's check code.
- **For T020:** at the close, run `t019-live.py clean` on the L480. It removes
  the backup, the policy, the vault, its three Secrets, the three Secrets
  Officer assignments for `t030-verifier` (one per Secret) and the kit. Then
  remove the bucket `t019` and the forwarder (`D:\t019\fwd.py`) on the
  desktop. The L480 keeps spec 038's build. The build from before is in
  `~/old-serendip-2026-12-22-t019/`.

## T020: Close the spec

- **Do:** review of the whole diff (`contract-guardian`, `go-reviewer`),
  `verification.md`, `docs/PROGRESS.md`, the epic's body and the PR.
- **Files:** `specs/038-platform-backup/`, `docs/`.
- **Verify:** criteria 1 to 18 each have evidence. CI is green. The merge
  waits for the user's permission.

**Done as** (2026-12-22): `verification.md`, criteria 1 to 18 PASS (14 by API
tests). The logs of T007, T008 and T010 were in the work folder only and are
now in `testdata/`. T008's own check of the retention Approval failed in its
run, as `verification.md` says; the unit test and T013's run cover it.
- **Clean-up:** T019's backup, policy, vault, Secrets, assignments and kit are
  gone from the L480 (`t019-live.py clean`), and the forwarder, the Garage
  container `t038-garage` (with its buckets) and the worktree `D:\t019\main`
  are removed.
- **Reviews of the whole diff:** contract-guardian passed (two low findings,
  by design: the three tables outside the resource model are audited or in
  RP-277/278, and the kit's showing is audited without its text).
  go-reviewer, in two passes, found that a lost save made a second rebuild
  (Build names aren't unique), now fixed with a test, and three small points
  in `restore.go`, fixed.
