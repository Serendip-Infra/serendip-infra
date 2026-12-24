# Tasks: Spec 033, the setup wizard

Status: Approved, 2026-12-22, with `plan.md`.

- **[P]** means the task can run in parallel with the task before it.
- **[A]** means a subagent can do it.
- Run `contract-guardian` before each commit that touches `core/` or
  `providers/`.
- Destructive live checks use a throwaway kind cluster or Google Cloud VMs,
  never `serendip-t018` or the L480.
- Every GitHub write (issues, the releases) is paced; a release needs the
  user's yes each time.

## T001: Live check: a chosen administrator, before the first install

- **Do:** on a throwaway kind cluster, by hand: write the admin Secret with a
  chosen password before ThunderID installs, and install it with
  `admin.username` set to another name. Sign in with both. Then check that a
  second install run doesn't change either.
- **Files:** `specs/033-setup-wizard/testdata/t001-*`, `plan.md` (decision 8,
  if it changes).
- **Verify:** the testdata file shows the sign-in with the chosen name and
  password, and the unchanged values after the re-run. If the chart ignores
  either, stop and report before T008.

**Done as** (2026-12-22, on the throwaway cluster `serendip-t033`, deleted
after; evidence in `testdata/t001-admin.*`): a `serendipd` built with the
username `owner1` installed onto a cluster whose admin Secret was written
first. The Secret kept the chosen password, `owner1` signed in with it,
`admin` didn't, and the token was an Owner at `/`. All of it held after a
restart. **Finding:** `serendipd` signs in to ThunderID's management channel
with the same username constant (`clients.go`). It worked because both
changed together; plan decision 8 now covers it.

## T002: Docs first: ADR 0033, ADR 0032's amendment, the PRD

- **Do:** write ADR 0033 (plan "ADR"). Amend ADR 0032 (the constitution 7
  exception ends with T011). Add the zero-touch installer to the PRD as a
  proposed spec, its place in the order undecided (spec open question 3).
- **Files:** `docs/decisions/0033-*.md`, `docs/decisions/0032-*.md`,
  `docs/PRD.md`.
- **Verify:** the ADR names every rejected option in the plan, and the
  PRD's proposed-specs list has the installer.

**Done as** (2026-12-22): ADR 0033 names the plan's four rejected options and
three more (driving setup over MCP, an in-process restart, signing before GA).
ADR 0032 has an amendment section, and the PRD lists the zero-touch installer
under "Proposed specs, not yet placed".

## T003: The setup state in the store

- **Do:** migration 0018 and the `sqlite` accessors (plan decision 1).
  Table-driven tests for each state change, including the ones that are
  refused (such as `done` back to `notSetUp`).
- **Files:** `core/store/sqlite/migrations/0018_setup.sql`,
  `core/store/sqlite/setup.go`, `setup_test.go`, `core/resource/setup.go`.
- **Verify:** `go test ./core/store/sqlite/... ./core/resource/...` passes, and a
  copy of the kind store migrates (`sqlite3` shows the empty table).

**Done as** (2026-12-22): `resource.Setup` and `SetupState` with the moves it
allows (`CanMove`, done is final) and `Validate`; `sqlite.Setup` and
`SaveSetup` (version check and move check in one transaction,
`ErrSetupMove`); migration 0018. Tests: every pair of states, the refusals,
and adopting an old store. A copy of the kind store migrated to 18 with an
empty `setup` table.

## T004: The catalogue data, seeded into the registry

- **Do:** write `profiles/catalogue.json` from `capability-model.md` and
  `deployment-profiles.md`. Add the new `ProviderSpec` and `CapabilitySpec`
  fields, and seed the data at startup (plan decision 6). Add the test that
  data marked `built` matches what the composition root wires.
- **Files:** `profiles/catalogue.{json,go}`, `core/resource/capability.go`,
  `core/registry/*.go`, `cmd/serendipd/wiring.go`, tests.
- **Verify:** `go test ./core/... ./profiles/... ./cmd/serendipd/...` passes;
  `check-imports.sh` passes; `contract-guardian` passes; `GET
  /v1/capabilities` on a dev `serendipd` lists every capability with its
  providers.

**Done as** (2026-12-22): `profiles/catalogue.json` has the seven required
capabilities (the ones `serendipd` wires) and three profiles. Optional
capabilities stay packages, read from `GET /v1/packages`. `ProviderSpec`
gains `summary`, `availability` (`built`, `planned`, `rejected`) and
`reason`. `CapabilitySpec` gains `title`, `recommendation` and `chosenAt`.
`registry.Seed` creates what's missing and updates the rest, keeping the
install's default and the providers the API registered.
`CapabilityRegistry.WithProviders` makes `SetDefault` (and `PUT
/v1/capabilities/{name}/default`) refuse a provider that isn't built.
`TestCatalogueMatchesWiring` keeps the data in step with `wiredProviders`.
Live, a T004 build on a copy of the kind store, with no cluster and on its
own port, listed every capability and all 15 providers
(`testdata/t004-capabilities.txt`). `contract-guardian` passed.

## T005: Always-on providers declare their cost (RP-037)

- **Do:** a `requirements.go` for each always-on provider, from the L480's
  measured footprint, and a function that sums the platform's total.
- **Files:** `providers/*/…/requirements.go`, `core/provider` (the sum),
  tests; `docs/risk-register.md` (RP-037 closed).
- **Verify:** `go test ./providers/... ./core/provider/...` passes, and the sum
  matches the benchmark's figure within 10 MiB.

**Done as** (2026-12-22): `requirements_platform.go` in compute (K3s and the
node's own use, 1483 MiB), networking (Cilium, 248), secrets (18), the
application platform (136, cert-manager included), gateway (56) and identity
(12), plus `serendipd` itself (28), all from the L480's idle run of
2026-11-29. Local-path storage is inside compute's figure. `provider.Total`
adds them up, and `platformIdle` gives 1981 MiB against the benchmark's
1980.8 MiB (its node total less Traefik, plus `serendipd`;
`TestPlatformRequirements`). RP-037 is closed. `contract-guardian` passed.

## T006: Holding back on a new store, and recognising a running one

- **Do:** plan decisions 2 and 3: the adoption rules, `SetupGate` joined with
  `Pause`, readiness `NotSetUp`, and the API's 409 `not-set-up`. Table tests
  for the adoption rules, including "cluster unreachable means undecided".
- **Files:** `cmd/serendipd/setupstate.go`, `main.go`,
  `core/reconcile/setupgate.go`, `api/platformrestore.go` (the shared
  refusal), `api/server.go`, tests.
- **Verify:** unit tests pass. Live, on a new kind cluster with an empty
  store: no platform namespace appears in 5 minutes, and `GET /v1/readiness`
  says `NotSetUp` (criterion 1). A copy of the `serendip-t018` store starts
  as before, adopted, with no wizard (criterion 3, kind part).

**Done as** (2026-12-22): `reconcile.SetupGate`, joined into `running` (it
gives up when `serendipd` stops, `bothUntil`), so the engine, the loops, the
runner and the agent channel wait for it. The platform services' setup waits
for it too, with each capability reading `NotSetUp`. `decideSetup` adopts a
store with a restore, a Project or a package, or a cluster holding the
sign-in administrator (`thunderid.AdminSecretExists`). An empty store whose
cluster can't be read is left undecided (RP-288). `SaveSetup` now writes its
own audit row in the same transaction, with the code's hash redacted.
`api/setupgate.go` answers every route but `/v1/setup*` and readiness 409
`not-set-up`, after authorization, audited under the route's kind
(`routeKind`, shared with the pause gate). Tests: the adoption table, every
route in the table (`TestSpec033_NotSetUpRefusesEverything`), 403 before
409. Live: a new kind cluster with an empty store made no namespace and no
Helm release in 5 minutes, and read `NotSetUp` and 409
(`testdata/t006-held-back.*`). A copy of the `serendip-t018` store was
adopted ("the store holds 4 Projects") and answered as before
(`testdata/t006-adopted.txt`). `contract-guardian` passed; its findings were
fixed (the audit kind, the goroutine, RP-288, `api/CLAUDE.md`).

## T007: The setup code and the setup principal

- **Do:** plan decisions 4 and 5: the code, its file, the `Setup`
  scheme, the limiter, the `setupOnly` target, and audit.
- **Files:** `cmd/serendipd/setupstate.go`, `api/authn*.go`, `api/authz.go`,
  `api/setup_handler.go`, tests.
- **Verify:** tests cover a missing code, a wrong code, the lockout, a right
  code on a non-setup route (refused) and a code after `installed`
  (refused). Live: the file is 0600 on Linux (a VM or the container), and
  each try appears in the audit log (criterion 2).

**Done as** (2026-12-22): `api/setupcode.go`. `Authorization: Setup <code>`
is resolved in the middleware into a private `setup` principal (actor
`setup`, never any part of the code), compared by hash in constant time.
Five wrong tries in a minute (a call with no code counts) lock setup for
1, 2, 4, 8, then 15 minutes, answered 429 with `Retry-After`. Each refusal
is audited, except tries while locked, so at most five rows per lock
(RP-289). `rule.setupOnly`: only the setup principal reaches such a route,
and it reaches nothing else (403, audited). `GET /v1/setup` is on the outer
mux and gives the state only. `GET /v1/setup/session` checks a code for the
console (not on the CLI or MCP: a catalogue exclusion with its reasons).
After installed, a code is refused with "setup is installed … sign in
instead". `serendipd` keeps one live code: its hash in the store, the code
in `<store>.setup-code` (0600), and a new one if the file is lost. The file
goes once setup no longer waits, and the code is printed only to a
terminal. Live: a Linux build in a new kind node
(`testdata/t007-setup-code.*`) wrote the file as `600 root`, answered 401
for no code and for a wrong one, 200 for the right one, 403 for it on
`/v1/projects`, and 429 after five wrong tries. The audit log holds each
refusal and the locking try, and the code is in neither the log nor the
audit log. `contract-guardian` passed; its findings were fixed (the actor,
the bounded rows, RP-289). Carried to T010: `setupView.set` on every state
change, or `GET /v1/setup` and the code go stale.

## T008: The first administrator

- **Do:** plan decision 8: the `core/identity.FirstAdmin` interface, its
  ThunderID implementation, the username chart value, and the password rules.
- **Files:** `core/identity/firstadmin.go`,
  `providers/identity/thunderid/{values,deploy}.go`, tests.
- **Verify:** `go test ./core/identity/... ./providers/identity/...` passes;
  `contract-guardian` passes. Live in T010.

**Done as** (2026-12-22): `core/identity/firstadmin.go`: the optional
`FirstAdmin` interface, `DefaultAdminUsername`, `ValidateAdminUsername` (3–32
of `[a-z0-9._-]`), `ValidateAdminPassword` (12–128: at least 12 characters, at
most 128 bytes; UTF-8; no control characters; the error never holds the
password), and `GeneratePassword` (20 characters from 57 with no look-alikes,
about 116 bits). The ThunderID `Deployer` implements it: `SetFirstAdmin`
checks the rules, refuses with `ErrFirstAdminExists` once the chart's certs
volume exists, writes the Secret with `WriteAdminPassword`, and keeps the
name (`SetAdminUsername`/`AdminUsername()`, under a mutex). The chart's
`setup.admin.username`, the management sign-in (`managementToken`,
`UpdateClient`), the `Directory` and `serendip-identity-redirects`
(`-username`) take the name instead of the constant. **Plan change:** the
registry holds the identity capability only once ThunderID is ready, but
confirm writes the password before it's installed. So `serendipd` will hold
the `Deployer` as `identity.FirstAdmin` directly, not type-assert it from the
registry. Carried to T010: hand the Deployer to the setup handler, and call
`SetAdminUsername` at start with the stored `choices.adminUsername` (and in
the restore's deployer, T012). `contract-guardian` passed, with no blockers.
Fixed from its notes: UTF-8 is checked first, and `SetFirstAdmin` runs one
call at a time. Also carried to T010 from them: confirm audits the write
with no password in the row, and the Directory, which is built with the
name, is built after confirm (it is: in the identity step, after `Ensure`).

## T009: The machine, the options and the fit

- **Do:** plan decision 7: `GET /v1/setup/options` (the machine, the profile
  with what it lacks, capabilities, packages with fit) and `POST
  /v1/setup/review`.
- **Files:** `api/setup_handler.go`, `cmd/serendipd/setupstate.go`,
  `core/topology` (profile by node count), tests.
- **Verify:** table tests for the fit (fits, doesn't fit by N MiB, 1 GiB
  headroom, replicated storage below 3 nodes), and for review's failures
  (criteria 5, 7, 9 in unit form). Live on kind with a memory-limited node:
  one package can't be ticked, with the reason.

**Done as** (2026-12-23): the Compute provider's node read now carries each
machine's CPU, memory (in all and for pods), disk capacity, OS, kernel and
architecture (`reconcile.ClusterNode`), from the node object it already read.
OpenChoreo's quantity parser moved to `providers/kubernetes.ParseQuantity`,
shared. `core/topology/fit.go` holds the fit, pure: allocatable memory less
the platform (1981 MiB, plus 1731 MiB per further machine) less the ticked
packages must leave `AppHeadroomMiB` (1024); each package's fit alone, short
by how much (and, on several machines, against the largest one); recommended
packages pre-ticked while together they fit; the answer says it's an
estimate.
`api/setup_options.go`: `GET /v1/setup/options` (the machine, the profile and
what it lacks, each required capability's providers from the registry with
the recommended one and why, the bootstrap ones as found, each package with
its cost and fit) and `POST /v1/setup/review` (checks a draft and writes
nothing; in `pausedReads`). Review refuses an unknown or unbuilt provider, a
bootstrap choice other than what's found, an unknown, doubled or refused
package, too little memory, and a bad username or password; it answers
"chosen" or "generated", never the password. `serendipd` gives it the
machines, what was found at bootstrap (K3s from the kubelet version, the
network from the existing detection), the profiles and the costs
(`setupoptions.go`). The profile by node count is `profileFor` over the
profiles' data, not `core/topology`. The backup destination half of
criterion 9 moves to Finish, where the backup is set (plan decision 9).
RP-290 (the fit is an estimate). Tests: the fit table
(`core/topology/fit_test.go`), options and review over the API (criteria
4–7 and 9 in unit form, a provider registered later, an unread machine).
Live: a kind node with 4100 MiB reserved (3843 MiB for pods) offered
`edge-1` with its three gaps; observability "needs 122 MiB more", replicated
storage needs three nodes, the GPU model no GPU; the workflow plane and
tracing could be ticked; review refused observability and a planned
provider, passed the workflow plane; no password in the log, nothing
installed (`testdata/t009-fit.*`). `contract-guardian` passed with no blockers; its
findings were fixed (a package must fit on one machine, `estimate`, an
explicit unknown, the wording). Found live and fixed: a cluster software
that can't be told was recorded as the default; it's now left out. Carried
to T013: `/v1/setup/options` and `/review` are CLI exclusions
(`setupCLILater`) until the `serendip setup` commands replace them.

## T010: Confirm and progress

- **Do:** plan decision 9's confirm: write the Secret, the defaults, the
  package instances and the choices, then open the gate. Progress on `GET
  /v1/setup`, and the move to `installed`.
- **Files:** `api/setup_handler.go`, `cmd/serendipd/setupstate.go`, tests.
- **Verify:** live on a new kind cluster, through the API alone: confirm, every
  required capability ready, sign in with the chosen name and password
  (criterion 8), and the code refused afterwards. With OpenBao's chart
  repository blocked, progress names the capability and the reason, and
  setup finishes once it's unblocked (criterion 11).

**Done as** (2026-12-23): `api/setup_confirm.go`: `POST /v1/setup/confirm`
(the setup code) checks the draft again as review does, stores the first
administrator's password with ThunderID (`identity.FirstAdmin`), then in one
store transaction (`sqlite.ConfirmSetup`) records the choices, moves to
`installing`, writes an audit row naming the username and whether the
password was chosen or generated, sets each changed required capability's
default and makes an instance for each chosen package; then it opens the
gate. A generated password is in confirm's answer, once; a chosen one never
is. A second confirm is a 409. Progress: `GET /v1/setup` gives each required
capability and chosen package with its ready flag and reason code while
installing; the messages (a backend's words) go only to the code holder on
`GET /v1/setup/progress` (plan decision 9 amended; RP-291). `serendipd`
moves `installing` to `installed` once every required capability is ready
(`markInstalled`, retried), clears the code's hash and deletes its file; a
restart while installing keeps the code and the chosen username.
Live (`testdata/t010-confirm.*`): a new kind cluster with OpenBao's
StatefulSet refused by an admission policy (OpenBao comes from manifests,
not a chart, so the policy stands in for a blocked chart repository). Nothing
installed before confirm; confirm 202 as `ops` with a chosen password, none
in the answer; again 409. Public progress: secrets `SetupFailed`, the rest
Ready; the code holder's message named the policy's refusal. With the policy
gone, `installed` 73 s later (263 s after confirm), the code's file gone;
`ops` signed in with the chosen password and is Owner (a write got past
authorization to validation); a wrong password failed; the code got 401 on
the setup routes; neither the password nor the code in serendipd's log. The
first run's script misread `/progress`'s answer; fixed and rerun from that
stage (both in the log). `contract-guardian` passed with no blockers; its
findings were fixed (packages matched by name, the audit key, RP-291).

## T011: Finish, and the record

- **Do:** `POST /v1/setup/finish` (Owner at `/`); the automatic `done` after
  24 h; `GET /v1/setup` for Readers.
- **Files:** `api/setup_handler.go`, `cmd/serendipd/setupstate.go`,
  `api/authz.go`, tests.
- **Verify:** tests cover finish by an Owner, finish by a Reader (refused), and
  the 24 h rule with a fake clock. Live: a Reader sees the choices
  (criterion 17 of Part D) and the audit log starts with the setup calls
  (criterion 16).

**Done as** (2026-12-23): `POST /v1/setup/finish` (`api/setup_handler.go`)
needs `serendip/setup/finish/action` at "/". That action is in Contributor's
NotActions, so only an Owner holds it. It moves `installed` to `done` with
`finishedAt/By` through `sqlite.SaveSetup`, audited. Any other state is a 409,
and so is a race with the automatic finish. A setup nobody finishes is `done`
24 h after `installedAt`, as `serendipd` (`finishLater`/`finishIfDue` in
`cmd/serendipd/setupstate.go`: serendipd's copy is checked each minute, then
the store). `GET /v1/setup` stays public. A request with a bearer token, or
the console's live session cookie with its CSRF header, goes through sign-in
instead (`stateHandler`). There, a caller with `serendip/setup/read` at "/"
(Reader's `*/read`) also gets `record`: the choices, when and by whom setup
was confirmed, installed and finished, or why it was adopted. The record never
holds the code's hash. An ended session gets the public answer, not a 401
(from `contract-guardian`'s note). A wrong bearer token is a 401, as anywhere
in `/v1`. No change to `api/authz.go`: the rules are in `setupRoutes`. Tests:
finish by an Owner, a Contributor, a Reader and someone with no role; once only;
the record for a Reader, and none for the public or the code; adopted installs;
the 24 h rule with a fake clock (at 23 h and at 24 h − 1 s it waits; at 24 h it
finishes; a person's finish is never overwritten). Live
(`testdata/t011-finish.*`, a new kind cluster): installed 178 s after confirm.
ops made API key `t011-reader` a Reader at "/", and `serendipd` restarted with
the key. The Reader's `GET /v1/setup` had the record; the public answer
didn't. The Reader's finish was a 403. ops' finish was a 200 (`finishedBy:
person:ops`), and a second one a 409. Neither the password, the code nor the
key is in the audit log or `serendipd`'s log. **Criterion 16, as read here:**
the first audit rows are `serendipd`'s own start (the catalogue seed, the
setup state, the `bootstrap-admin` assignments). After them, the first rows by
any caller are setup's: confirm's two rows as `setup`, then the move to
`installed`. `contract-guardian` passed with no blockers.

## T012: Restore through the API

- **Do:** plan decision 10: the restorer refactor, the three routes, an
  unfinished journal becoming `restoring`, the settings-file merge, the exit
  with code 75. Update `operations.md` recovery steps 2–3.
- **Files:** `cmd/serendipd/restore.go`, `restore_wiring.go`,
  `settingsfile.go`, `api/setup_handler.go`, tests, `operations.md`.
- **Verify:** the existing restore tests still pass. New tests: the same
  refusals through the API (criterion 13); the merge keeps machine lines;
  the kit is never in a log (grep the test's captured log). Live in T017.

**Done as** (2026-12-23): the restorer is split, not rewritten: `begin` (the
journal, 1. look, 2. refuse; with `write` off it renames no finished
journal) and `apply` (4 to 8b, and finished), with `restore` asking between
them as before. It takes a `stepped` hook (running, doneBefore, done,
failed), the audit `actor` (the setup code's holder through the wizard,
`restoreActor()` for the command), and `settingsFile`; it keeps the backups
found and the refusal reasons for the wizard's look. `errRestoreRefused` is
`api.ErrRestoreRefused`. `api/setup_restore.go`: `POST /v1/setup/restore/look`
(writes nothing; in `pausedReads`), `POST /v1/setup/restore` (the word
`restore`, 202, refusals and a running restore 409), `GET /v1/setup/restore`;
all `setupOnly`, only in `notSetUp` or `restoring` (409 otherwise), a query
string refused, a bad kit a 400 naming the field, 503 without a cluster.
`cmd/serendipd/setuprestore.go`: `wizardRestore` checks synchronously (a
refusal changes nothing), records `restoring` (audited as `setup`), runs the
steps in the background on serendipd's context, turns printed lines into
each step's lines, and on success closes `restored`: `run` shuts down and
`main` exits 75. A failure before the journal goes back to `notSetUp`; after
it stays `restoring`, and the kit given again goes on. At start,
`restoreAtStart` replaces the fatal check: an unfinished journal makes a
`notSetUp` install `restoring`; `restoring` without a journal goes back to
`notSetUp`; on any other install (or without a cluster) the old refusal
stands. A restore cut short after its store was moved in is finished at start
without the kit (`finishMovedRestore`). `settingsfile.go`: with
`SERENDIP_SETTINGS_FILE`, both forms merge the backup's settings into it
(machine lines kept, others take the backup's value, missing ones appended,
a machine's commented out; idempotent; the old file kept as
`.before-restore`, mode kept); otherwise `restored-settings.env` as before.
`operations.md` recovery steps 2 (2a wizard, 2b command) and 3. RP-292 (the
move under an open store, the settings file). CLI/MCP: the three routes are
`setupCLILater` for T013 (look and start never through a model).
Tests: the existing restore tests pass unchanged; `setuprestore_test.go`
(whole, refusals through the wizard with nothing written and the state
unchanged, cut short then a restart then the kit again, busy,
`restoreAtStart`'s table, the kit's keys never in the captured log, no WAL
file moved in); `settingsfile_test.go`; `api/spec033_restore_test.go`
(routes, refusals, states, no kit in the log). `-race` clean.
Carried: **T013** `serendip setup restore …` and the three exclusions;
**T014** the restore pages (look, word, steps, cut short); **T016**
`install.sh` sets `SERENDIP_SETTINGS_FILE`, keeps `/etc/serendip` writable
by serendipd's user (atomic replace), and `Restart=on-failure` covers 75;
**T017** live: the move under the open store on Linux, exit 75 and the
paused start.

## T013: The CLI and MCP operations

- **Do:** plan decision 11.
- **Files:** `api/catalog/operations.go`, `cmd/serendip/*.go`, tests.
- **Verify:** `go test ./api/catalog/... ./cmd/serendip/...` passes. Live on a
  new kind cluster: a full fresh setup by the CLI alone (criterion 15), and
  `setup_get` over MCP matches the API.

**Done as** (2026-12-23): `api/catalog/setup.go`, nine operations: `setup
status` (`setup_get`, the only MCP tool; `AuthOptional`: a token when signed
in, no Authorization when not), `options`, `review`, `confirm`, `progress`,
`restore look|run|status` (`AuthSetupCode`: `Authorization: Setup <code>`),
and `finish` (signed in). Catalogue additions: `Operation.Auth`,
`Param.Stdin` (`--password-stdin`, first line of stdin; `--password` refused)
and `Param.FromFile` (`--kit kit.txt` or `-`); `--dry-run` hides such bodies;
one flag at most reads stdin. `setupDraftEdit` puts the password or
`generate` in the draft's admin and refuses a draft that has one. The
`setupCLILater` exclusions are gone. **Deviation from plan decision 11:** no
`--code` flag: the code comes from `SERENDIP_SETUP_CODE` or `--code-file`
only, as the CLI never takes a credential on the command line (spec 021 scope
item 8). `setup_get` over MCP needs a sign-in (Readers, after setup, as
planned). Confirm prints a generated password once; a refused code gets its
own hint (exit 8). Docs: `cli-and-mcp.md` (section and rows), `operations.md`
recovery 2a. Review (go-reviewer) fixed: an over-long stdin line refused, not
cut; no-Authorization only for `AuthOptional` (`errNoCredential`); `--generate
false` changes nothing; `--code-file` refused on login/logout/mcp/investigate/
chat; a code must be one line of printable ASCII (a UTF-16 file is named).
Tests: `cmd/serendip/setup_test.go`, `TestMCPSetupGet`,
`TestSetupSecretsStayOffMCP`. Live (`testdata/t013-cli.*`, new kind cluster
serendip-t033, deleted after): the whole fresh setup by the CLI (installed
190 s after confirm), `serendip login --no-browser`, `setup finish`, the old
code refused (exit 8); `setup_get` over MCP equal to `setup status` and to
`GET /v1/setup`; Setup audit rows `cli (declared)`; neither the password nor
the code in the audit log, serendipd's log or the script's.

## T014: The console wizard

- **Do:** plan decision 12: the pages, the restore pages, Finish setting
  up, and `App`'s setup check.
- **Files:** `ui/src/screens/Setup*.tsx`, `ui/src/api/setup.ts`,
  `ui/src/App.tsx`, vitest files.
- **Verify:** `pnpm -C ui test`, `pnpm -C ui build` and `check-size.mjs` pass,
  with the first-load figure recorded. Live on a new kind cluster: a person
  goes from the first page to signing in, then Finish, with the backup
  skipped by the second click (criterion 10, kind part).

**Done as** (2026-12-23): `ui/src/screens/Setup.tsx` (the wizard: code,
machine, fresh or restore, capabilities, packages, administrator, review,
the generated password shown once, progress, installed; the restore's kit,
backup, the word `restore`, steps, cut short or failed, "starting again"),
`ui/src/screens/SetupFinish.tsx` (Finish setting up at `/setup/finish`: the
currency through `PUT /v1/insights/settings`, the backup through spec 038's
`PolicyForm` and `KitSection`, now exported, open by default, the skip a
second click that says what's lost, then `POST /v1/setup/finish`), both
loaded on demand; `ui/src/api/setup.ts` (types, the code in
`sessionStorage`), `ui/src/lib/setup.ts` (draft, failures to pages, checks),
`ui/src/lib/setupState.ts` (App's one function), `components/SetupFrame.tsx`
and its CSS. `client.ts` gets `setupFetch` (`Authorization: Setup <code>`; a
401 there doesn't end a session). `App` reads `GET /v1/setup` beside
`/v1/session`: `notSetUp`, `installing` or `restoring` shows the wizard at
any path; `installed` adds a banner on every page linking to Finish.
Decisions: a capability chosen at bootstrap stays out of the draft (the
server records what it found and refuses a name it can't tell; found live,
where `compute` on kind isn't told); a review failure names its capability
and links to its page; the console signs out once before sending a typed
code (a cookie left by an earlier install makes the server refuse any code),
never retrying, so a wrong code counts once against the lockout (found live:
the first version retried and counted twice). The console's setup calls
audit as `http`: `console` isn't a declared interface (`TestDeclaredInterface`,
spec 021), so it wasn't added. `ui/CLAUDE.md` records the setup code as the
one credential kept in the browser; RP-293. First load 170.4 of 176 KiB
(169.8 before: +0.6 KiB for App's check). Tests: `screens/setup.test.tsx`
(17): helpers, the code page (wrong, a stale cookie, sent once),
fresh to confirm with a generated password, a chosen password never shown and
a failure sent to its page, installed to sign-in with the code forgotten,
progress without the code, the restore from cut short to steps (the kit never
shown), the banner, Finish with the skip's second click, the currency. 462
console tests, typecheck and the build pass.
Live (`testdata/t014-live.py`, `t014-walk.mjs`, record `t014-live.txt`,
screenshots `t014-NN-*` in both themes; new kind cluster serendip-t033,
deleted after): every check passes. Any path shows the wizard on a new
install; a wrong code is refused (one `setup:refused` row); the machine page
names the node, `edge-1` and what it lacks; capabilities show the
recommended ones, what bootstrap found, and 5 "not available in this
version"; a package that can't be chosen says why; passwords that differ are
caught; review shows the request with `"password": "(hidden)"`. Installed
196 s after confirm; the code is gone from the browser and refused after.
Signing in as `ops` at ThunderID lands on Finish; the backup's form starts
open, Finish waits for it or a skip, the currency is saved (`person:ops`,
`LKR`), the first click on Skip only asks, the second lets Finish run
(`person:ops`, Owner at `/`), and the overview follows without the banner.
Neither the password nor the code is in serendipd's log, any page's text, any
input's value at a screenshot, or a request line. Two earlier runs found the
bootstrap-capability refusal and the double-counted wrong code (both fixed
above); memory after setup wasn't read (no metrics server on kind; T017
measures it on a VM).

## T015: Build stamp and the release script

- **Do:** plan decision 14 without `--publish`: the `buildinfo` package, the
  `version` commands, the cross-builds, `SHA256SUMS`, and rendering
  `install.sh`.
- **Files:** `buildinfo/`, `cmd/serendipd/main.go`, `cmd/serendip/version.go`,
  `cmd/serendip-agent/main.go`, `scripts/release-preview.sh`.
- **Verify:** the script makes every asset in `dist/preview-…/` on this
  machine; `sha256sum -c SHA256SUMS` passes; each Linux binary prints the
  stamp in an `ubuntu:24.04` container.

**Done as** (2026-12-23): `buildinfo/` (`Version()`: the `-X` stamp when it
matches `preview-YYYYMMDD-<sha7>[-dirty]`, otherwise `dev-<sha7>[-dirty]` from
Go's VCS stamp, or `dev`; a malformed stamp never reads as a release).
`serendipd version`, `serendip version` (no server or sign-in; it also prints
the CLI's own 0.29.0, which the MCP server and the plugin carry) and
`serendip-agent version`, each as `<binary> <stamp>`; the agent's reported
version and heartbeat use the stamp too (`main.version` is gone). `GET
/v1/setup` gains `version` in every answer (RP-294). `scripts/release-preview.sh`:
refuses a dirty tree unless `--allow-dirty` (tag `-dirty`); builds the console
(`pnpm install --frozen-lockfile`, `pnpm build`), then `CGO_ENABLED=0 go build
-trimpath -ldflags "-s -w -X …/buildinfo.stamp=<tag>"`: the three Linux
binaries for amd64 and arm64, and the CLI for darwin amd64/arm64 and windows
amd64; `SHA256SUMS` (install.sh's line last), checked by `sha256sum -c` before
it ends; `--base-url` for a test server; `--publish` stops with "T018".
Rendering install.sh needed its template now, so T015 adds
`install/install.go` (`Render`, every value checked against a strict pattern
before it lands in the script), `install/render` (the command the script
runs; a duplicate or nameless sum line is refused) and a first
`install.sh.tmpl` that downloads and checks only; T016 adds the checks and the
install steps. `SERENDIP_DOWNLOAD_BASE` changes where install.sh downloads
from, never the baked sums (T017 uses it). `/dist/` is ignored. Review
(go-reviewer): the INT/TERM traps now exit (a POSIX shell resumes after a
trap), `--help` prints the whole header; the agent's `version` output gaining
its name is intended; the public stamp is RP-294.
Live (`testdata/t015-release.txt`): every asset in 2 min 6 s; `sha256sum -c`
OK for all ten; each Linux binary prints `preview-20261223-8ebbaf1-dirty` in
`ubuntu:24.04` (arm64 under emulation); a second run from scratch gave the
same nine binaries, byte for byte. Beyond the line: the rendered install.sh
against a local file server checks all three downloads and stops on one byte
changed, naming both sums.

## T016: `install.sh`, its unit and environment

- **Do:** plan decision 13. `oss-researcher` gives the helm version to pin and
  where its official sums are published.
- **Files:** `install/{install.sh.tmpl,serendipd.service,serendipd.env.tmpl,install.go,install_test.go}`.
- **Verify:** `go test ./install/...` (render, `sh -n`, and `shellcheck` if
  present). In `ubuntu:24.04`, `debian:12` and `fedora` containers:
  `--dry-run` prints every step and writes nothing (a file list before and
  after); the OS, memory (a cgroup limit) and checksum checks each refuse
  with their names (criterion B, container part).

**Done as** (2026-12-23): `install.sh.tmpl` is the whole install, run from
`main` on its last line, every command's stdin `/dev/null` (the script arrives
on stdin). **Checks** (a real run stops at the first, naming it: "check memory
failed: … Nothing was changed."; `--dry-run` runs them all, names each failure,
prints every step and both files, exits 1 if any failed): root, os (Ubuntu
22.04+/Debian 12+ by `ID`), arch, memory (MemTotal or the cgroup limit, the
lesser; refuse under 3.5 GiB and warn under 7 GiB, so 4 GB and 8 GB machines
pass their thresholds once the kernel's share is taken off: the plan's 4/7 GiB
read as "a 4 GB machine"), disk (20 GB on `/var/lib`), tools, systemd
(`/run/systemd/system`), installed (the marker's tag: the same tag goes on,
another refuses with "upgrades aren't supported by the script yet"; without a
marker, any of K3s, `/var/lib/serendip`, `/etc/serendip`, the unit or the three
binaries refuses), ports (6443, 8088, 10250 from `/proc/net/tcp{,6}`; skipped
on a re-run), then checksum (the three binaries and helm's tarball, in a temp
dir). **Steps**, each checking first: 1 the `serendip` system user,
`/var/lib/serendip` 0700 and the marker `/var/lib/serendip/.install`
(`tag`, `state`, `env_sha256`); 2 the binaries (a file that differs from the
release's is left alone, with a warning); 3 `serendip-agent bootstrap --confirm
--cni …` unless `/usr/local/bin/k3s` is there; 4 `/etc/serendip` 0700 and
`serendipd.env` 0600, owned by `serendip`, left alone once its SHA-256 differs
from the marker's; 5 the unit (rewritten only if it differs, then restart),
enabled and started; 6 wait up to 3 min for `GET /v1/setup`, then the address,
the SSH tunnel (8088 and the gateway's 30080, for sign-in) and the code read
from `<store>.setup-code`, or "Setup is …". `--uninstall` asks on `/dev/tty`
(the word `uninstall`; no terminal and no `--yes` removes nothing), stops and
removes the unit, runs `k3s-uninstall.sh` and removes Cilium's CNI files,
removes the binaries and `/usr/local/lib/serendip`, moves `/var/lib/serendip`
and `/etc/serendip` to `/var/lib/serendip.removed-<time>/`, says to reboot
(Cilium's kernel leftovers); the user stays. `--help` prints a usage block.
**Deviations from plan decision 13:** the marker is written in step 1, before
anything else changes, with `state=installing`, then `installed` at the end, so
a run cut short can run again over what it left (written last, a K3s without a
marker would refuse); helm goes to `/usr/local/lib/serendip/bin`, first on
serendipd's `PATH` only, so a machine's own helm in `/usr/local/bin` is never
replaced. **helm v3.22.2** (the latest Helm 3, 2026-12-06; Helm 4 is out, 3 is
still patched: `oss-researcher`), its tarball checked against helm's own
`get.helm.sh/…tar.gz.sha256sum` (both fetched and compared here; the amd64
tarball hashed and listed: `linux-amd64/helm`). `install.go`: `HelmVersion`,
`Unit()`, `Env(tag)`, both files rendered into the script as quoted
here-documents. `serendipd.service`: `User=serendip`, `EnvironmentFile`,
`PATH` and `HOME`, an `ExecStartPre=+` that copies K3s's kubeconfig at each
start (RP-295), `Restart=on-failure` (covers exit 75 from T012), sandboxed with
`ReadWritePaths=/var/lib/serendip /etc/serendip` (RP-296). `serendipd.env.tmpl`:
the address, store, kubeconfig, keys and `SERENDIP_SETTINGS_FILE`. T012's carry:
a restore's merge now keeps `*_FILE` settings as this machine's
(`machineSetting`), so a backup can't move `SERENDIP_SETTINGS_FILE`
(`TestMergeSettings` covers it). Tests: `TestRender` (values, helm sums, both
files, no unrendered value, `sh -n`, shellcheck when present),
`TestFilesInScript`. Shellcheck (`koalaman/shellcheck:stable`) clean on the
rendered script. Containers (`testdata/t016-containers.{sh,txt}`, 12 cases, the
assets from `release-preview.sh --allow-dirty` on a local server): dry runs on
ubuntu:24.04 and debian:12 print every step and both files and change no file
(a list of every file's path, size and mtime before and after) and no user; the
OS (fedora), memory (`--memory 2g`, dry and real), checksum (one byte changed
in serendipd) and ports (8088 held) checks each refuse by name with nothing
changed; `--cni bogus`, `--uninstall` with nothing there and with no terminal,
`--help`. In containers systemd always fails (no init), so a real run there
stops at the first of os, memory or systemd: the install steps themselves run
live in T017.

## T017: Live on Google Cloud: Part 0 and the fresh path

- **Do:** after T015 and T016, with assets served from a GCS-free path (scp
  to the VM and a local HTTP server; no release yet). Two VMs, Ubuntu 24.04
  and Debian 12: the one command, again, a hand-edited env file, `--dry-run`,
  `--uninstall`, the busy-port check. Then the wizard through an SSH tunnel
  to sign-in (A–D, F, criterion 10). Then three VMs joined by hand as one
  K3s cluster for the profile page (criterion 4). Then a restore through the
  wizard from a backup in Garage, reached through the tunnel (criteria 12
  and 14, the restart included). Delete the VMs.
- **Files:** `specs/033-setup-wizard/testdata/t017-*`, `D:\t033\`.
- **Verify:** each criterion has a testdata file with commands and output,
  including times and the memory after setup. The VMs are gone
  (`gcloud compute instances list` is empty).

**Done as** (2026-12-23, the trial project, zone asia-southeast1-b, default
network, SSH over IAP by `testdata/t017-tunnel.sh`; all VMs deleted after,
`testdata/t017-vms-gone.txt`). Harness: `t017-live.py` (Part 0, log
`t017-live.txt`, one file per run `t017-<vm>-*.txt`), `t017-restore.py` and
`t017-restore-walk.mjs` (criteria 12 and 14, log `t017-restore.txt`),
`t014-walk.mjs` (now takes `WALK_BASE`, `WALK_NODE`), `t017-join.sh`. Assets:
`release-preview.sh` from a clean worktree of each commit, copied to the VM
and served at `127.0.0.1:8099` (the baked base URL) by `python3 -m
http.server`; shellcheck clean each time. Releases: `preview-20261223-4647e1f`,
then `-11df9c8` and `-f008296` after the fixes below.
- **A:** `curl -fsSL http://127.0.0.1:8099/install.sh | sudo sh` on Ubuntu
  24.04 (u, e2-standard-2, 7934 MiB): 82 s, again after the reinstall 83 s;
  on r 98 s. `sudo sh install.sh` on Debian 12 (d): 105 s, then 81 s. Each
  ended with the address and the code; serendipd active as `serendip` under
  systemd, K3s Ready, the code file 0600 `serendip` and equal to the one
  printed, `GET /v1/setup` `notSetUp` with the release's version, and no
  platform namespace (criterion 1).
- **B:** with 127.0.0.1:8088 held, `check ports failed: in use: 8088 …
  Nothing was changed.` on u and d, and every file (path, size, mtime under
  /etc, /usr/local, /opt, /srv and Serendip's and K3s's folders), user,
  package and unit file the same (OS, memory and checksum ran in containers,
  T016).
- **C:** the second run left Serendip's files (size, mtime, SHA-256), the unit
  and both services' PIDs and start times as they were, and ended with the
  same address (u, d with the fixed script rendered for the same tag; r with
  the `f008296` release, whose only other change was K3s's own pods starting).
  An env file edited by hand (`SERENDIP_PUBLIC_URL`, the gateway port, an API
  key) was left byte for byte, with "was changed since this script wrote it:
  left as it is", on u, d and r.
- **D:** `--dry-run` changed nothing (2705 entries on Ubuntu, 1870 on
  Debian). `--uninstall --yes` on u and d left no unit, binary or K3s and
  moved the store, the code and `/etc/serendip` to
  `/var/lib/serendip.removed-<time>/`; the `serendip` user stays, by design.
  On d the IAP tunnel dropped right after the uninstall ran, so its output was
  lost; the stage run again records what was left.
- **F and criterion 10:** the console walk (T014's) through the tunnel on u:
  every check passed, installed 136 s after confirm, about 3 min from the
  first page to signed in and Finish. After setup, idle: serendipd RSS 43 MiB,
  the node 3001 Mi used (`kubectl top`), `free` 2584 of 7934 MiB used
  (`t017-u-after-setup.txt`). The old code is then refused (401, criterion 2);
  the password and the code are in neither the journal nor the audit log nor
  any page (8); the audit log starts with the setup calls (16; the console's
  calls are interface `http`, as on kind).
- **Criterion 4:** u: `edge-1`, lacking high availability, replicated storage
  and VMs. d with n2 and n3 (e2-medium) joined by hand as K3s agents
  (`t017-join.sh`: d's own `k3s` binary, the Cilium setting serendip-agent
  writes, the token through a 0600 file; three Ready 53 s after the second):
  `small-3` and what it lacks, with the note below
  (`t017-d-machine-page.png`).
- **Criteria 12 and 14:** spec 038's disaster test with the wizard in place of
  `serendipd restore`. The source, u after the walk: ana (Reader at `/`), bo
  (Contributor at the Project) and the walk's administrator `ops`, three
  Secrets, a vault on the desktop's Garage (reached at 192.168.56.1:3900 on
  each VM through the tunnel's reverse forward), three apps (a volume, a
  Secret, built from source), an app backup, the kit and a platform backup
  (2.3 MB, 61 s). u was deleted: only the kit was kept. On r, a fresh
  `install.sh` and nothing else: the wizard (code, restore, kit, backup, the
  word); serendipd stopped and started while step 6 ran (4 and 5 done); then
  `restoring`, `cutShort`; the wizard said a restore was cut short, took the
  kit again, the backup page said it goes on; restored 109 s later, exit 75,
  systemd started it again, `PAUSED: restored from platform backup …`. The env
  file got the backup's settings (its API keys) with this machine's lines kept
  and `.before-restore`. Then the three sign in with their old passwords,
  paused; the review lists the volume with its backup and the source app to
  build again, and no app reads Ready; the resume by the CLI; the apps run
  again (75, 70 and 240 s), the volume's files, the app's Secret and every
  Secret's value match, the same 6 role assignments, all 140 audit rows up to
  the backup's copy, the restore's (actor `setup`) and the resume's, and each
  person may do exactly what they could. No test secret in r's journal, audit
  log, API answers, CLI output, pages and requests, nor in the source's
  journal and audit log. serendipd idles at 44 MiB RSS after the resume.
- **Found live and fixed:** install.sh's second run rewrote the marker with
  the same bytes, then (first fix) wrote `.install.new` and removed it:
  `write_marker` now compares before writing anything (11df9c8, f008296). One
  K3s server and two agents read as `small-3`, whose summary says the control
  plane survives a machine's loss: the catalogue's profiles name
  `minControlPlanes` (small-3, standard-5: 3) and `GET /v1/setup/options`
  carries a note on the machine, shown on its page (f008296; tests:
  `TestControlPlaneNote`, `TestSpec033_Options`, the console's). The restored
  page offered sign-in two and a half minutes before the identity provider
  was ready ("isn't ready yet. Try again in a minute."): the page now says
  sign-in can take a minute or two more (console test only; the walk's part c
  signs in as a person would, again each minute).
- **Left as is:** step 6's tunnel line names the default ports (8088, 30080)
  even when the env file was edited to others; that's the operator's own
  change, and the file says what it holds. No arm64 VM (T015 checked its
  binaries under emulation). The restore's log was deleted by mistake while
  being moved; it is rebuilt from each stage's printed output (its header says
  which lines).

## T018: The first preview release (needs your yes)

- **Do:** `scripts/release-preview.sh --publish` from `spec-033`'s head once
  T017 passes, as a paced background run. The merge commit keeps that commit,
  so the tag points into `main`'s history. Then on a fresh VM, the README's one-line
  command from the real release.
- **Files:** none in the repo; `testdata/t018-*` goes with the close.
- **Verify:** the release holds every asset and `SHA256SUMS`, and the
  one-line command on a fresh VM ends at the setup address (criterion E). The
  VM is deleted.

**Done as** (2026-12-24): `--publish` written (d8afd14, 61bb0ff): after the
build it pushes the tag to `upstream`, creates a **draft** release, uploads one
asset a minute, then makes it public and `--latest`, so `releases/latest` never
points at a release missing assets. It stops at the first 403, 429 or
rate-limit answer; a second run resumes, skipping uploaded assets; a published
release is refused; a `-dirty` build is never published. Checked first
against a stub `gh` and a local bare remote: a 429 on `install.sh` left the
draft, the resume uploaded only that and `SHA256SUMS`. (The first stub run had
`D:/` in PATH, which splits on the colon, so the real `gh` ran: one read and
one create, refused by `--verify-tag`; nothing was made, checked.) Live: the user's yes, then
**`preview-20261223-61bb0ff`** published from the clean worktree in about 14 min
(14 writes, no limit answer), all 11 assets, a normal release, latest; the
`SHA256SUMS` from `releases/latest` is identical to the build's
(`testdata/t018-release.txt`). A fresh e2-standard-2 Ubuntu 24.04.5 VM ran
`curl -fsSL …/releases/latest/download/install.sh | sudo sh`: every check ok,
all three downloads from the release checked, K3s up, and the setup address and
code in **96 s**; `GET /v1/setup` said `notSetUp`, `preview-20261223-61bb0ff`
(`testdata/t018-f-install.txt`, `t018-f-after.txt`). The VM is deleted
(`t018-vm-gone.txt`).

## T019: The L480: the upgrade and idle memory

- **Do:** build from `spec-033`; the user replaces the binary and restarts
  (`sudo`). Check there's no wizard and that nothing reinstalls; measure idle
  RSS against today's.
- **Files:** `testdata/t019-*`.
- **Verify:** `GET /v1/setup` says `done`, adopted; no Helm release changed
  (`helm list -A` before and after); idle RSS is within noise of the
  spec-038 build (criteria 3 and 17).

**Done as** (2026-12-23 UTC, on the L480; the user ran the one `sudo` step):
the figures and scripts are in
`profiles/edge-1/bench/results/2026-12-23-spec033-l480/` (`summary.md`), the
checks in `testdata/t019-l480.txt`. `root.sh` ran spec 038's and spec 033's
builds interleaved, twice each, then the release binary, each idle on its own
copy of the store, then installed the release's `serendipd`
(`preview-20261223-39296bb`).
- **Criterion 17:** spec 033 idles 0.3 MiB above spec 038 at the median
  (41.95 against 41.65 MiB), the same as the gap between spec 038's own two
  runs; same CPU. The stripped release binary's file-backed memory is the same
  (42.3 MiB median, one run).
- **Criterion 3:** every run and the service adopted the store ("the store
  holds 1 Projects"); `GET /v1/setup` says `done` with the version, and the
  record `adopted` to the Owner; a setup code is refused 401. Every workload,
  pod, claim and Helm release (chart, values, rendered manifest) was the same
  before, after each run and after the upgrade. Only Helm revisions rose, as
  they do on every start of spec 038's build too, so the check compares
  content, not revisions.
- **Found:** the first start stopped at once because `idle.sh` had CRLF line
  endings; its trap restarted the old binary, and the fixed script ran again.

## T020 [A]: Docs

- **Do:** `operations.md` "Installing" (Part 0, the wizard, the setup code);
  `README.md` and `GETTING-STARTED.md` lead with the one-line install;
  `provider-model.md` (the catalogue and seeding), `identity.md` (the chosen
  admin), `bootstrap-agent.md`, `deployment-profiles.md`; the risk register
  entries from the plan; `build-vs-adopt.md` (the script, GoReleaser
  rejected).
- **Files:** those docs.
- **Verify:** `docs-keeper` review finds nothing out of step; each RP number
  is unique; links resolve (`grep` for each path named).

**Done as** (2026-12-24): `operations.md` "Installing" (the command and its
download-then-read form, the checks, the six steps, the files laid out, the
setup code, the wizard step by step, the CLI, "Where to use it"), and its
recovery step 1 points to it. `README.md` gains "Install" and its status;
`GETTING-STARTED.md` leads with the install, and the build-from-source path
uses the setup code. `identity.md` "The first administrator",
`authorization.md` "Setup" (the `setup` actor, the gate, Finish, the record,
a route table), `provider-model.md` "The catalogue and setup",
`deployment-profiles.md` "Choosing at setup", `bootstrap-agent.md` (what
`install.sh` runs), pointers in `overview.md`, `capability-model.md` and the
architecture README. `build-vs-adopt.md`: three Built rows (the wizard, its
restore, which reverses spec 038's Rejected row, now marked, and the
scripts) and six Rejected (GoReleaser, an installer binary, K3s's script
alone, trusting localhost, setup over MCP, signing before GA). Risk register:
the index lacked rows for RP-288 to RP-296 (added), RP-037's row now reads
Closed as its entry does, and the plan's other risks are RP-297 (no
signature), RP-298 (the code's file), RP-299 (the restart needs systemd) and
RP-300 (the name set once); ADR 0033 cites them. `docs-keeper`: its four
findings fixed (the code isn't in journald, "restored by" in identity and
secrets, a sentence in `cli-and-mcp.md`, ADR 0032's pointer) and its missing
pointers added. Checks: 300 index rows and 300 entries, no number twice;
every repo path named exists (the two others are the machine's unit path
and the release's `install.sh`).

## T021: Close

- **Do:** `verification.md` with every criterion's result, reviews
  (`go-reviewer`, `contract-guardian`, `/code-review`) and their fixes, the
  epic body rewritten, `PROGRESS.md`, and the PR (as Yasindu007, `Closes #74`).
- **Files:** `specs/033-setup-wizard/verification.md`, `docs/PROGRESS.md`.
- **Verify:** every criterion is PASS or carries a reason the user accepted;
  every task issue is closed; CI is green on the PR.
- **Done as:** `verification.md`: every criterion PASS. The three reviews
  over the whole diff, fixed in a3643f4 (a code with an ended session's
  cookie, bounded rows for a dead code, a start mid-move refused, the
  setup-decision retry, no provider error text in answers, shutdown waits
  for setup's store writes) and recorded (ADR 0033 Amendment 1, the
  confirm's password write as a bounded exception to constitution 3).
  Live: a source set up by the CLI on kind, backed up and deleted, then
  restored by the CLI alone onto kind (stopped at the store's move: Windows
  can't rename an open file, RP-292; finished by `serendipd restore`) and
  onto a fresh Google Cloud VM installed from `preview-20261224-a3643f4`
  (every step, exit 75, systemd's restart, paused, then resumed; the wrong
  kit refused with the command's reason, nothing written). Harnesses:
  `t021-cli-restore.py`, `t021-vm-restore.py`; the VM deleted after.
