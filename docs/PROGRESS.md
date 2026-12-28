# Progress / session state

**Read this file first in every new session**, before touching code or
docs. It's the single source of truth for what's done, what's in
flight and what's next. It's overwritten each session, not appended to.
Keep it short: per-task notes go in the open spec's `tasks.md` ("Done
as") and `verification.md`. When a spec closes, its notes here shrink to
one line. Git history has the detail if you need archaeology.

Companion docs: `docs/PRD.md` (why/what/roadmap, changes rarely),
`docs/constitution.md` (non-negotiable rules, changes almost never),
`docs/risk-register.md` (known risks, performance costs and trade-offs,
with when to revisit each), `docs/build-vs-adopt.md` (what Serendip
builds, adopts or rejected, and why), `docs/roadmap-after-ga.md` (the
ordered plan after v1 GA).

Last updated: 2026-12-28 (spec 034 merged, PR #645; cleaned up; spec 035: T039 built, the user's journeys left)

## Current phase

**In flight: spec 035, Hardening and console gaps (#76), branch `spec-035`.**
`specs/035-hardening-and-console-gaps/spec.md` and the design in `mockup.html`
were approved on 2026-12-26 (the mockup is also a private artifact,
https://claude.ai/artifact/9iUzYxMfy6u288TGrDhSB9). Part F, a console overhaul
(Azure-style resource menus, far less text, costs as charts), is built first;
its people, journeys and QA checks are in `user-journeys.md`. `plan.md` and
`tasks.md` (49 tasks with T040 to T049) were approved the same day. **Done: T001 to T017**
(inventory, look, requests, addresses, frame, a Project's overview API, Home
and Projects, the board, an app's pages, its logs and metrics, creating a
Project and an app, alerts, incidents and approvals, costs, delivery, secrets, volumes,
access control, the platform's pages and settings, the setup wizard and sign-in); each task's "Done as" note in `tasks.md` says what differs.
**T018 is done** (short texts everywhere, a check that keeps them so, the
journeys walked by clicks, the user's try on 2026-12-27; #664). T040 (#686) and
T041 (#687) are done too, with T038's checks on the L480.
- **From the try so far:** pasted folder links are split (done, `e724457`).
  **T040, an address for each app** (`<environment>-<app>-<project>.<domain>`, RP-342), is
  built and runs on the dev server; open until its HTTPS check on the L480
  (T038). **T041, the right port,** is built: a Git app's port can be left empty,
  and an app nothing can reach says "Nothing answers on port N". Open until the
  L480 (T038) shows its API server reaches pods. An Application named like its
  Project is left out of the path.
- **T042, names in the cluster a person can read,** is built for new apps, groups and
  environments (`web-12d7-production-08c9-…`; plan decision 23, RP-346).
- **Console, 2026-12-27:** one flat list of apps (an Application is a "group", shown only
  when a Project has several; item 49); addresses with names (item 50,
  `ui/src/lib/names.ts`); the frame survives resizing.
- **T043, production stands out,** is built: "This is production" in an environment's *Edit*
  (spec item 52). The user's own `production` isn't marked until they tick it.
- **T044, the order is dragged** (item 53), is built: Settings, and *Change the order* on an app.
- **T045, the Logs page,** is built (`ui/src/screens/app/Logs.tsx`, `Answer.tsx`,
  `logLines.ts`): not tried live are *Ask AI* and *Roll back* from the answer.
- **T046, Settings,** is built (item 55): rename in Settings, its tabs (Access control, and an
  app's Configuration, Secrets, Volumes), delete only there, three dots, one order everywhere.
- **T047, the wrong folder,** is built (item 56): a failed build says there's no Dockerfile
  where it looked, and offers the folders that have one.
- **The user made `newconsole` again themselves,** with one app, `reactdemo`, so its names in
  the cluster are readable. Its first build failed for want of a folder (hence T047).
- **T048, builds like Netlify's,** is done (item 57, #694), checked live with
  `testdata/t048-builds.mjs`.
- **T049, a plain website without a Dockerfile,** is done (item 58, #695, plan decision 30, approved
  by the user): `source.homePage`. Checked live with `testdata/t049-website.mjs` on the user's
  repository. Buildpacks wait until after GA.
- **T019, what each audit row records,** is done (#665, migration 0024, RP-351): verb, result, who,
  owners and scopes (`audit_scopes`) with each row; older rows are filled in after a start
  (`sqlite.FillActivity`).
- **T020, Activity's reading API, CLI and MCP,** is done (#666, RP-352, RP-353): `GET /v1/activity`,
  `serendip activity list|get`. What an entry may show is `core/audit/shown.go`; a new kind needs a line there.
- **T021, a million entries,** is done (#667, RP-351, RP-352), measured on the L480: every filter's first
  page under 500 ms, a write 6% slower at p95. Serendip's status writes are only on their own resource's
  page; a page ends after about 250 ms with a `next`. The tool is `cmd/bench-activity`.
- **T022, reading a secret's value leaves an entry,** is done (#668): `sqlite.RecordRead`, before the
  answer; 503 without the value if it can't be written.
- **T023, Activity in the console,** is done (#669): `/activity` and an entry in every menu, an entry beside
  the list, and "Last change" on an app's overview. The dev server runs it since 2026-12-27 (migration
  0024, older entries filled in); its store and program from before are in `~/.serendip-t018/before-activity/`,
  to delete at the end of the spec too.
- **T024, who writes the platform's objects,** is done (#670, plan decisions 10 and 11, RP-354): five
  users plus the garbage collector, all nameable; the whole life works while enforcing, on kind. Its clusters are
  deleted; `testdata/t024-life.py` runs it again (a new `serendip-t035` for T025 to T029).
- **T025, Serendip's own identity,** is done (#671, RP-355): `serendipd cluster-identity ensure`, renewal without a
  restart, field manager and user agent `serendip`, an Activity entry for each certificate. Installs use it since T026.
  `testdata/t025-cluster.sh` makes `serendip-t035` on port 30081, so it runs beside `serendip-t018`.
- **T026, install, upgrade, restore and `dev-up.ps1` under Serendip's own name,** is done (#672, RP-295 closed): the unit
  runs `cluster-identity ensure` before each start; `operations.md`, "Moving an install to another release", was followed both
  ways. The dev server gets its own name at the next `dev-up.ps1 -Restart` (the user's); `t018.kubeconfig` stays the administrator's.
- **T027, the protection setting,** is done (#673, RP-356): `GET`/`PUT /v1/platform/protection`, two admission policies the
  reconciler keeps as set, `enforce` on a new install and `report` on an upgraded one. `docs/architecture/application-platform.md` has the rules.
- **T028, direct changes and the closed API,** is done (#674, RP-357): `GET /v1/platform/protection/changes` names exactly the ten
  old `kubectl` changes on `serendip-t018`; the `PlatformAPIClosed` condition finds the API's pods by what they run.
- **T029, protection in the console and break-glass,** is done (#675, ADR 0035): Settings › Protection; both break-glass ways
  and the way back in `operations.md`, run from there by `testdata/t029-live.py`. T038 follows them once on the L480.
  Part B is done. The user's dev server doesn't have T024 to T029 until `scripts/dev-up.ps1 -Restart -BuildUI`.
- **T030, the terminal's two unknowns,** is done (#676, RP-358, ADR 0012's amendment): xterm 6.0.0 works with the CSP as it is, through a
  stand-in document and two corrections at build time (`testdata/t030-document.mjs`); closing a connection leaves the shell
  running, so Serendip marks each shell and ends what carries the mark (plan decision 15).
- **T031, terminal sessions without routes,** is done (#677, migration 0026, RP-358): `core/terminal`, the role Terminal User,
  `terminals` on an Environment. Its "Done as" lists what T032 and T033 must do.
- **T032, the terminal's routes, CLI and wiring,** is done (#678, RP-359): `serendip deployments terminal <id>`, checked on
  kind from Linux and a Windows console.
- **T033, the terminal's page,** is done (#679, ADR 0036): an app's *Terminal*, and "Allow terminals in its apps" in an
  environment's settings. Checked on kind over HTTP and HTTPS. The user's dev server gets it with
  `scripts/dev-up.ps1 -Restart -BuildUI`. Part C is done.
- **The 16 `pnpm audit` advisories** in build and test tools are fixed (vite 8.3.8, undici, parse5): branch
  `fix-ui-tool-advisories`, its own PR to main, and merged into `spec-035` already. `pnpm audit` is clean.
- **T034, secrets and their values,** is done (#680, RP-360): *New secret* on the Secrets pages and in an app's form, *Replace value*
  on a secret's page (`ui/src/components/NewSecret.tsx`). The console never reads a value.
- **T035, the other console gaps,** is done (#681, RP-361): custom roles, default providers, revoking a machine's credential,
  templates and their versions. Two API routes were missing and are added: changing a role, and listing the actions.
  The user's dev server gets it with `scripts/dev-up.ps1 -Restart -BuildUI`.
- **T036, the console coverage check,** is done (#682): `api/console_coverage_test.go` fails when an API route is neither called
  in `ui/src` nor in `ui/console-omissions.json`. It found three gaps, added since: *Change expense*, *Rename
  secret*, *Edit template*. The user's dev server gets them with `scripts/dev-up.ps1 -Restart -BuildUI`.
- **T037, notes and risks,** is done (#683): internet exposure waits for spec 039 in every note, RP-257 accepted for
  good, RP-362 new, the architecture docs name the console's pages as they are now.
- **T038, the live check on the L480,** is done (#684; T040 #686 and T041 #687 with it): upgrade, protection, break-glass, a restart,
  the terminal over HTTPS, and a wipe with a restore. Its "Done as" has the numbers and four fixes. `preview-20261228-b167eaa` runs there, without the last two (`install.sh` on a booting
  machine, packages after a restore).
- **Added by the user on 2026-12-28, before T039:** T050 ThunderID 1.0.4 (built; the dev cluster runs it), T051 a light/dark choice
  (under the person's name) and T052 one sign-in page (both built; the dev server needs `dev-up.ps1 -Restart -BuildUI`, the L480 its next
  build). Then T039. After 035 and before 039: a new spec "People and
  sign-in" (Google and GitHub for people already added, People and Groups pages, private access to ThunderID's console,
  privacy and terms links, S12), tried on a private staging cluster in Google Cloud with a real domain.
- **Roadmap additions (the user, 2026-12-28)** are in `docs/roadmap-after-ga.md`: platform updates before GA, "Make permanent" with the
  Terraform provider, items 8 to 13 (edge, networks, VMs, SKS, other clouds, SRE; order agreed), and what opening serendipinfra.com needs.
- **T039 is built** (#685, open): the reviews (no blocker, about a dozen small fixes), the accessibility pass on 76 pages, the
  journeys by clicks, `verification.md` (38 of 39 criteria PASS), RP-363 to RP-365.
- **T053, an app's Variables page,** is built: plain and secret variables in one list, from the user's walk of J5. All ten journeys
  are marked *Works* in the user's guide, but not accepted yet.
- **T054 and T055** are built, agreed with the user on 2026-12-28: a saved secret's eye, after the password again (criterion 20 changed; RP-367);
  Variables alone is enough for an app's secrets; Home warns while Serendip was never backed up. The dev cluster's ThunderID has the
  `serendip-confirm` client already. **Left:** `testdata/t034-secrets.mjs` against the new `serendipd`, after a `dev-up.ps1 -Restart -BuildUI`.
- **NEXT:** the user runs `scripts/dev-up.ps1 -Restart -BuildUI` and walks the Must journeys (criterion 31: `user-journeys.md`,
  J1 to J10); what stops them is fixed; CI passes on the PR; then close #685, rewrite epic #76's body, ask, and merge.
  After the merge, delete `~/.serendip-t018/before-035/`, `before-activity/`, `before-address-form.db` and `before-names.db`.
- **Done from the second try:** the address form above (one label: the `*.<domain>`
  certificate covers one level only), and adding an environment from Promote or a
  Project's *More* menu, since the user had one environment and couldn't promote.
- **Deleting and renaming an environment** (part of T035) is built too: Settings and *More*; the
  server joins the promotion order up around it. "Gets versions from" is "Promote from".
- **Promoting** can follow an order or go between any environments (a Project's Settings).
  A new app's port is filled in only for known images, and its application is under
  Advanced. An app no machine has room for says so.
- **A new app's port is read from its image** in the form, and "Use port N" puts a wrong
  one right (T041's notes, RP-348).
- **The dev cluster** has 74% of its processor reserved. The four old test projects are
  deleted (the user's yes, 2026-12-27); only the user's `newconsole` is left.
- **Answered, not to build now:** the user asked about separate clusters for dev and prod: OpenChoreo's Environment names its DataPlane
  (`dataPlaneRef`), but Serendip points every one at `default`; not in any spec yet.
- **The user's `openritidemo`** works: they set its port to 80, and it answers at
  `http://development-openritidemo-newconsole.localhost:30080`. Its Project has
  `production` after `development` since 2026-12-27. They tried promoting, Costs and Ctrl+K on 2026-12-27.
- `~/.serendip-t018/before-address-form.db` is a copy of the dev store from before the
  new address form, and `before-names.db` from before T042; delete both at the end of
  the spec with `before-035/`.
- **The dev server** runs the new build on the upgraded store. The store and
  program from before: `~/.serendip-t018/before-035/`, to delete at the end.
- **GitHub:** the task issues are T001 #647 to T039 #685, in order. After each
  task: `D:\t035\gh\close_task.sh ISSUE "COMMENT"`, one at a time (it paces itself).
- **Seeing a build without a new server:** `testdata/pages.mjs --dist=` opens
  every page of the dev server with the built console and measures it.
  `testdata/t011-first-app.mjs --dist=` makes a Project and its first app
  through the forms, times it, and deletes them.
- **Migrations:** 0021 release numbers (T006), 0022 app addresses (T040), 0023 cluster names (T042), 0024 activity, 0025 protection, 0026 terminal sessions, 0027 secret names.
After 035: 039 (pre-GA tightening, epic
#643, `docs/hardening-backlog.md`; B3, P2, P3, P4 and P12 moved to 035).

**Spec 034, HTTPS, merged** (PR #645, `ca62bc3`, 2026-12-26, by
`serendipinfra` with a merge commit; epic #75 and all 22 task issues
#621–#642 closed). `specs/034-https/verification.md` has every criterion
PASS and "T022's reviews".
- **What it built:** one HTTPS setting at `/` (own domain, sslip.io address
  name or `localhost`; internal CA, ACME DNS-01 or an upload), the
  Certificates capability on cert-manager, the HTTPS reconciler, the
  gateway's 443 with the console passed through to `serendipd`'s own TLS
  listener, sign-in at `https://identity.D`, the agent channel over TLS
  (pinned key, joined agents move, then plain HTTP closes), CLI trust by
  fingerprint, the wizard's page, the certificates in the platform backup.
  ADR 0034; RP-301 to RP-339.
- **Decided at the close (the user confirmed, 2026-12-26):** changing the
  domain and certificates is an Owner's at `/`, an Owner's assistant
  through MCP included; a Contributor keeps the check; removal stays a
  person's (plan decision 13 "As built in T022"). A person-only rule was
  tried and dropped: MCP's `https_set` and `certificate_import` would only
  ever answer 403. Accepted: RP-337 (no name constraints on the internal
  CA; hardening S13, for 039), RP-338, RP-339.
- **A test race fixed outside the spec:** PR #646 (`d5180b6`), the OpenBao
  test fake's events read under its lock; it had failed CI's `-race` on
  main (2026-12-24) and on PR #645.
- **Cleaned up after the merge (2026-12-26):** `serendip-t034` deleted, the
  hosts line removed (by the user), `serendip-t018` started and the dev
  `serendipd` running the merged build on `:8088` (`scripts/dev-up.ps1
  -BuildUI`). Its store `~\.serendip-t018\t023.db` migrated forward; the copy
  from before is in `~\.serendip-t018\before-spec034` (older ones beside
  it). `dev-up.ps1` under Windows PowerShell 5.1 can stop at its first
  API-server probe while the node starts: run it again.
- **The L480's admin password** (it reached a chat in spec 034's T019) waits for spec 039's supported change, hardening S12.
- **Epic bodies** go through a checked file, never a pipe (spec 034's in
  `D:\t034\gh\`, with `close_task.sh`).

**Spec 036 merged** (PR #550, `8aa3ef4`, 2026-12-14, by `serendipinfra`
with a merge commit; epic #382 and all 16 task issues closed). Specs 031
small-3 (PR #531) and 037 (PR #532) merged on 2026-12-12. F7 (promoting
a joined worker) is left to the **Node pools** spec, a proposed spec in
the PRD, its place in the order undecided.

**Spec 038 merged** (PR #598, `76124f4`, 2026-12-22, by `serendipinfra` with
a merge commit; epic #576 and all 21 task issues closed).

**Spec 033 merged** (PR #620, `c2c2bed`, 2026-12-24, by `serendipinfra` with a merge commit; epic #74,
tasks #599–#619, branch `spec-033`). `specs/033-setup-wizard/verification.md`
has every criterion PASS; epic #74 and all 21 task issues closed. What it built: a new store
waits for setup behind a one-time code (`<store>.setup-code`), the wizard in
the console, `serendip setup …` and the API (`/v1/setup*`), the catalogue in
the provider registry, the first administrator's name and password chosen at
setup, a restore through the wizard (`serendipd` exits 75 once the store is in
place, systemd starts it paused), and Part 0: `install.sh` and unversioned
preview releases (`preview-YYYYMMDD-<sha7>`, the first published:
`preview-20261223-61bb0ff`). ADR 0033 (with Amendment 1: the confirm's
password write is a bounded exception to constitution 3), RP-288 to RP-300.
On Windows the wizard's restore can't move the store into place (RP-292;
`serendipd` is Linux only): the T021 kind run was finished by `serendipd
restore`, and a Google Cloud VM did the whole restore by the CLI. A backup
can be restored once: the restore takes the vault's mark. Tools kept: the
clean worktree for releases is `D:/t033/wt` (the script refuses a dirty
tree); `GOCACHE=D:\t033\gocache`, `GOTMPDIR=D:\t033\gotmp`; GCP is
`D:\t032\env.sh` and `t017-tunnel.sh` (IAP), no VM is running; Garage
(`D:\t038\garage`) is removed; GitHub task closes go through
`D:\t033\gh\close_task.sh <issue> "<msg>"`.

**Flaky console tests:** under a full `vitest run` here one jsdom test fails
per run, a different one each time (`platformbackup`, `costs`); each passes
alone. Not yet an issue.

Bug #572 is merged (PR #575). Bug #573 stays open.

The dev build and the L480 don't have T019's fix to cost insights (RP-152),
which has unit tests only. The cloud bed's scripts are in `D:\t017`
(`deploy.sh`, `tunnels` from `D:\t015\vm`, `bed.sh`, `join-all.sh`,
`live.sh`; gcloud needs `D:\t032\env.sh`: IPv4 only).

- The dev `serendipd` (spec 038's T010 build) is **stopped**: stopped
  2026-12-26 with the user's OK so the L480's wizard could use the
  desktop's port 8088 (it was PID 44060, logging errors while
  `serendip-t018` is stopped). Start it with `scripts/dev-up.ps1` once
  `serendip-t018` runs again (after T022). Its store
  is at migration 0016 (a copy from before is in
  `~\.serendip-t018\before-0016`). If `scripts/dev-up.ps1` fails right after the kind container
  started, run it again: it stops if the API server doesn't answer yet.
  Its startup sweep removed
  the leftover assignment `01a26fe3…` (Approval `01a28c0e…`). The live
  check (Project t549, cascade) is in `D:\t549`. The CLI in
  `~\.serendip-t018\bin` is old; T012's, signed in, is
  `D:\t012\serendip3.exe`.
- `serendip-t018` is its spec-029 state, plus spec 036's OpenBao
  (Kubernetes auth, TLS) and the `secretfiles` package (refresh 2m).
  The workload audit is off. No spec 036 bed is left. The newest CLI is
  `D:\t036\t009\serendip-new.exe` (spec 036's).
- **Epic bodies** are edited through a checked file on D:, never a pipe
  into `gh issue edit` (epic #382 was blanked for 2 minutes on
  2026-12-13 and restored from GraphQL `userContentEdits`).

**After GA** (the user, 2026-12-13, after a review of floci-az):
`docs/roadmap-after-ga.md` and the PRD's "After v1 GA" section give the
order:
1. Terraform/OpenTofu provider
2. on-demand packages
3. PostgreSQL
4. object storage (S3)
5. cache and messaging
6. Azure Policy, ported from floci-az
7. optional floci-az dev/test package

Apps use standard drivers, not the Azure SDKs. There's no ARM
compatibility.

Test-bed notes (T028): a webhook receiver (`python -I
D:/t028/hook/recv.py D:/t028/evidence/webhook.log`, port 8765) for the
`t028-node-health` rule and the `t028-webhook` channel; `D:\t028\mcp_call.py`
calls MCP tools; `D:\t028\update*.sh` are the sudo scripts used. The two
VirtualBox VMs (`serendip-vm1-amd` `.12`, `serendip-vm2-intel` `.31`,
DHCP reservations) froze twice (Hyper-V underneath).

`gh`'s active account is serendipinfra: switch to Yasindu007 only to
open a PR (`gh auth switch -u Yasindu007`), then back.

- **Test beds:** Google Cloud trial, project `serendip-test-517008`
  (account `serendipinfra@gmail.com`, $10 budget alert excluding
  credits; never upgrade; delete VMs after each use; nothing is running
  now). Call gcloud by its full path
  (`/c/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/bin/gcloud`).
  Outbound port 22 may be blocked where the user is: reach VMs through
  `gcloud compute start-iap-tunnel <vm> 22 --local-host-port=localhost:222N`
  and plain `ssh -p 222N`; never `gcloud compute ssh` (it offered to
  overwrite `~/.ssh/id_ed25519`). The user will buy 2+ real nodes for the
  final run with the L480 (T028); desktop/Zenbook VMs are the fallback.
  Oracle: no Arm capacity, abandoned.
- **L480 state (2026-12-28, wiped and restored in spec 035's T038):** `preview-20261228-b167eaa` by `install.sh`, the store restored
  from a platform backup: default providers, the packages `openchoreo-observability-plane`, `openchoreo-tracing`,
  `openchoreo-workflow-plane`, `secretfiles`; HTTPS on `192-168-1-22.sslip.io` with the same internal CA (root SHA-256
  `80746411…3772e9ff`, trusted in the desktop's user store); protection enforcing; administrator `admin`, same password (the
  Secret `serendip-identity/serendip-identity-admin`, `D:\t034\t019\work-install\admin-password.txt`). No Projects, no
  backup, no agent channel. The stores from before the wipe are deleted (2026-12-28);
  older ones are in `~/old-serendip-*`. `~/.kube/config` is K3s's own administrator, not Serendip.
- **Kind state:** the currency is EUR, with no expenses or budgets.
- **Drive D: is 93% full** (3.7 GB free on 2026-12-25; a full `go test`
  filled it and failed). `D:\t033\gocache` holds 8.2 GB of build cache.
  Run tests with Go's default cache on C: (unset `GOCACHE`/`GOTMPDIR`; C:
  had 64 GB free).
- **Drive D: went RAW on 2026-12-05** (fsync and in-page I/O errors),
  and came back after a restart. If it happens again, stop writing to D:
  at once and copy work to C:. Consider checking the drive's health.

**Bug #549:** merged 2026-12-19 (PR #551, `5bf90d7`); RP-235, RP-236.
The L480 has the startup sweep since T018.

**Planned order** (the user, 2026-11-24/28): 031 small-3
(#72), 036 Workload identity (#382), 032 Storage (#73), 038 Serendip's own
backup (#576), **033 Setup wizard (#74)**, 034 HTTPS (#75), 035 Hardening and console gaps (#76),
then **039 Pre-GA tightening (#643)** (the user, 2026-12-24: a separate spec
after 035; its list is `docs/hardening-backlog.md`).
Spec 036 runs after 031 but keeps the next free number, so the other
epics keep theirs.

**Fixes outside a spec, merged 2026-12-06:** PR #481 (Serendip's logo on
ThunderID's sign-in page; the L480 gets it once it runs a build from
`main`) and PR #482 (stale status text, the CodeRabbit hook's path; the
CodeRabbit CLI is signed out: the user can run `wsl` then `coderabbit
auth login`).

## Done specs (one line each; detail in `specs/NNN-*/verification.md`)

- **038 Serendip's own backup** (#576): PR #598 merged 2026-12-22 by
  `serendipinfra` (`76124f4`, merge commit). Criteria 1–18 PASS (kind, K3s on
  Google Cloud, the L480; 14 by API tests). ADR 0032 (the restore on the
  machine until 033); RP-271 to RP-287. On the L480: a 51 s backup, a 9.9 s
  stop of sign-in and Secrets, +1.5 MiB idle.
- **032 Storage for apps** (#73): PR #574 merged 2026-12-20 by `serendipinfra`
  (`868a210`, merge commit). Criteria 1–21 PASS (kind, the L480, Google Cloud). ADR 0031 (restic in our own Jobs); RP-237
  to RP-270. Longhorn missed its idle marks and stays as an optional package,
  off by default (the user's decision, RP-241).
- **036 Workload identity** (#382): PR #550 merged 2026-12-14 by
  `serendipinfra` (`8aa3ef4`, merge commit). Criteria 1–16 PASS (kind,
  the L480 for 4 and 12–16, K3s + Cilium in a container for T012).
  ADR 0030; RP-199 to RP-234. Beyond the plan: an access log per Secret,
  every OpenBao caller audited when on, the file refresh bound is the
  interval plus ~90 s (T016). The L480 runs its build.
- **037 Disable the bundled Traefik** (#516): PR #532 merged
  2026-12-12 by `serendipinfra` (`6905506`, merge commit). Criteria 1–13 PASS (Google Cloud in both orders and on three
  members; the L480 migrated in 40 s). Amendment 1 (re-propose after a
  failure; the preview names servers and counts). RP-193, RP-194.
- **031 small-3, more nodes joining** (#72): PR #531 merged 2026-12-12
  by `serendipinfra` (`3e72b6f`, merge commit). Criteria 1–29 PASS (live
  on Google Cloud and the L480 with two VMs; 12, 13, 24 by unit tests).
  ADR 0029; RP-170 to RP-192, RP-196 to RP-198. Decisions beyond the
  plan: env vars for the agent channel; heartbeats in memory, written on
  change or every 5 min; an AI agent may hold Node Onboarding.
- **030 Cost and delivery insights** (#71): PR #483 merged 2026-12-07 by
  `serendipinfra` (`db3ec40`, merge commit). Criteria 1–36 PASS (13 by
  unit tests only: no Component can declare a volume in v1). ADR 0028;
  RP-149 to RP-169. **Optimise later:** RP-165 (sample CPU 73 ms on the
  L480) and RP-166 (idle +4.9 MiB). CI caught a console crash on
  malformed answers, fixed with `apiDocument` (`ui/src/api/client.ts`).
- **029 AI diagnosis** (#70): PR #452 merged 2026-12-05 by
  `serendipinfra` (`6c7d8ea`, merge commit). Criteria 1–20 PASS.
  RP-147 and RP-148 accepted (RP-148: +1.4 MiB idle). ADR 0027.
  Open for later (not v1): mapping the autonomy matrix's SEV1–SEV4 to
  the built severities ("Autonomy beyond Review").
- **028 Incidents** (#69): PR #425, `a7e6462`, 2026-11-29.
- **027 Templates and a scaffolder** (#68), **026 Secrets into
  Components** (#67, PR #381), **025 Networking** (#66, PR #368), **024
  Alert rules and notification channels** (#65): merged.
- **001–023:** merged; every epic is DONE with its checklist and
  `verification.md`.

## The L480 (the first real node, since 2026-11-28)

- **Hardware:** ThinkPad L480, i5-8250U (4c/8t), 7.5 GiB usable (two
  SO-DIMM slots, so 16 GB is one stick away), 128 GB NVMe. Ethernet runs
  at 100 Mb/s only (the cable or the port). Battery charge limit 75–80%.
- **OS:** Ubuntu Server 24.04.5 at **192.168.1.22** (a DHCP reservation).
- **Reach it as `serendip-l480`** (Tailscale, 100.80.135.53; since
  2026-12-06), from home or the office. No router port is forwarded.
  SSH is key only (`/etc/ssh/sshd_config.d/10-no-passwords.conf`).
  `192.168.1.22` works only at home.
  User `serendip`, key login from the desktop's `~/.ssh/id_ed25519`. Lid
  and sleep disabled, 4 GB swap. `sudo` needs the user's password, so
  **the user runs every root step**.
- **K3s** v1.36.4+k3s1 with Cilium 1.20.5, installed by `install.sh`
  (`serendip-agent bootstrap --cni cilium`) on 2026-12-28. Kubeconfig:
  `KUBECONFIG=~/.kube/config` (K3s's own administrator).
- **`serendipd`:** install.sh's layout since 2026-12-26: the service
  `serendipd.service` as `serendip`, the binaries in `/usr/local/bin`, the
  store and OpenBao's keys in `/var/lib/serendip`, settings in
  `/etc/serendip/serendipd.env`. The plain console on 127.0.0.1:8088, the
  TLS one on `:8443` behind the gateway's passthrough. Logs: `journalctl
  -u serendipd`. See "L480 state" above.
- **On it:** nothing but the platform and the four packages (no Projects
  or apps; the AI connection isn't set up).
- **From the desktop:** **https://192-168-1-22.sslip.io/** at home (the
  desktop trusts its CA), sign in as `admin`. Elsewhere, over Tailscale:
  `ssh -N -L 8088:127.0.0.1:8088 serendip@serendip-l480`, then
  http://localhost:8088 (the desktop's dev `serendipd` holds 8088 when it
  runs).
- **Measured costs:** RP-089 and the footprint doc
  (`profiles/edge-1/bench/results/2026-11-29-l480-packages/`).
- **Anytime (the user):** a better Ethernet cable, optionally a second
  8 GB stick, and a check that the battery limit survives a reboot.

## Test beds (desktop)

- **`serendip-t018`** (kind, kindnet): the main dev cluster, kubectl
  default context `kind-serendip-t018` (the repo's kube-context guard
  reads it). The spec 029 state is left on it: seed Project t029 (deleted since), INC-7
  resolved, extra role assignments on t029. CPU requests are near full,
  so a rolling update's surge pod can stay Pending. Start it with `docker
  start serendip-t018-control-plane`.
- `serendip-t025` and `t025` are stopped (`docker start
  <name>-control-plane`).
- `kind load` fails here: use docker save + ctr import into the node.
- **Orphan platform objects** (a Component or Project gone from the store
  but still running): on kind, test debris, deleted. 2026-12-05: spec 014's
  projects `app-2c9fee5557` and `app-b591c724ce` (4 Components, 5 pods),
  found by the cost sampler as unattributed. If it happens on the L480 or
  right after a delete through Serendip, treat it as a possible clean-up
  bug instead.
- The CLI needs `serendip login` again after Thunder restarts.
- **The user does these** (the permission classifier refuses them):
  starting Docker Desktop, editing `.claude/settings*.json`, and
  `dev-up.ps1 -Restart` (the user types `!` first, with no space).
- **Disk:** D: is nearly full now (see above); C: has room. Use Go's
  default cache on C:.

## GitHub

- Org repo `Serendip-Infra/serendip-infra` (remote `upstream`); fork
  `Yasindu007/serendip-infra` (remote `origin`). The fork's `main` is
  stale and not used. Branch from `upstream/main`.
- `gh` has two accounts. **`serendipinfra` is active**: it merges PRs,
  writes issues and epics. Open a spec PR as Yasindu007 (`gh auth switch -u
  Yasindu007`, then switch back), with `--no-maintainer-edit` (the fork's
  collaborator grant is refused).
- The token lacks the `project` and `workflow` scopes. Add them with `gh
  auth refresh -h github.com -s project,workflow` only when they're
  needed. If pasting a PAT fails, use the browser device flow.
- **Deferred cleanup (the user, 2026-11-16, "later but keep in mind"):**
  #283 duplicates #284 and should be closed. About 245 backfilled task
  issues lack an assignee and a milestone, and 59 have overlong titles.
  The fix is one paced PATCH per task, about 13 h, as a background run.

## Open, not scheduled

- **On hold since 2026-10-20:** RP-014 (a Secret write can answer 409
  after writing), RP-015 (show an agent's sponsor by name), RP-017 (an
  opaque paging cursor); approval retention (RP-003); approval policies
  for people (RP-007); other destructive verbs once the API has them; a
  real T470 run (RP-008).
- **Hardware tiers:** how low/medium/high/custom installs fit with the
  topology profiles (`deployment-profiles.md`, open questions).
- **Serendip's own logging** (the user, 2026-12-07: "will look into
  logging separately"): `serendipd` runs on the host, so its logs reach
  journald only, never OpenObserve; heartbeats leave no log line
  (RP-178). Don't add per-heartbeat logging in spec 031.
- **No public domain yet**, for email with DKIM. Not decided.
- **After v1 GA:** the full test pass on real hardware; releases (tags,
  semver, changelog) and branch protection on `main`; Runbooks and a
  HolmesGPT POC (PRD "After v1 GA").

## Standing instructions

- Setup wizard: every required capability shows a recommended default
  (clearly labelled) plus alternatives. See `docs/PRD.md`, "Setup wizard
  philosophy".
- Run `contract-guardian` before every commit touching `core/` or
  `providers/`.
- Keep this file current at natural checkpoints, and short. Rewrite
  stale sections, don't append.
