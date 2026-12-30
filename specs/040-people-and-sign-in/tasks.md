# Tasks: spec 040, People and sign-in (part 1)

Status: Approved, 2026-12-29, with `plan.md`.

- **[P]** can run beside the task before it. **[A]** can be done by a subagent.
- `contract-guardian` runs before each commit under `core/` or `providers/`.
- Trials use a separate ThunderID container or the throwaway cluster `serendip-t040`, never `serendip-t018` or the L480.
- **The console checks:** `corepack pnpm typecheck`, `test`, `build`, the contrast check, 390 and 1366 px wide, light and dark, keyboard only.
- Each task's commit closes its issue and is pushed to `spec-040`.

## Foundations

### T001: The trials that are left
- **Do:** keep the trial scripts. Try: an assistant's token inheriting the sign-in's ID; a link surviving a restart; the chart's upgrade once the administrator's password has changed; ThunderID's console through a local tunnel with an HTTPS install.
- **Files:** `testdata/t001-*.{py,md}`.
- **Verify:** each has a result; decisions 4 and 12 are confirmed, or changed and brought to you.

**Done as** (2026-12-29): `testdata/t001-results.md`, scripts in `testdata/trials/`.
- Decision 12 is confirmed. Decision 4 now uses a stamp on the person, because the chart can't set what the first idea needed; what you see is the same.
- The link flow gained a page, without which a link opened once couldn't be opened again.

### T002: ADR 0037 [P] [A]
- **Do:** people live in the identity provider: direct writes, the four gaps, and what 2.0 should replace.
- **Files:** `docs/decisions/0037-*.md`, `docs/build-vs-adopt.md`.
- **Verify:** `contract-guardian` finds no conflict with the constitution.

**Done as** (2026-12-29): `contract-guardian` found eight things, all fixed in the text. The main one: removing a person
or a group follows ADR 0016, so its Approval is recorded first and a reconciler does the removal at the provider.
`authorization.md` and `identity.md` change with the code (T003, T006, T017).

### T003: Serendip's own credential
- **Do:** decision 1, for new and existing installs; every use of the administrator's password moves to it.
- **Files:** `providers/identity/thunderid/credential.go`, `directory.go`, `https.go`, `clients.go`, `confirm.go`, `design.go`.
- **Verify:** on `serendip-t040`, a fresh install and one from the last release both move over; after the password is changed in ThunderID, the live directory and a domain change work.

**Done as** (2026-12-29): `TestCredential_Live` runs all of it on `serendip-t040` in 40 s, with only ThunderID installed.
- The install from before is the same release with the credential, its role and its Secret taken away: the chart and its values are those of `main`.
- The command that takes the current password is `serendipd break-glass identity-credential`, tried with the real binary.
- `contract-guardian` found six things, all fixed. The two that mattered: an interrupted try could stay out of Activity, and a cluster outage was taken for a changed password.
- The backup still holds the administrator's password: T014. `serendip-identity-redirects`, the operator's own tool, still asks for it.

### T004: The keeper and the flows
- **Do:** decision 2, with the link, sign-out and sign-in flows.
- **Files:** `providers/identity/thunderid/setup.go`, `flows.go`.
- **Verify:** a second run writes nothing; a flow changed by hand is put back, with an entry in Activity; someone without permission can start neither the link nor the sign-out flow.

**Done as** (2026-12-29): `TestSetup_Live` and `TestIdentitySetup_Live` pass on `serendip-t040`; both flows refuse a caller with no token and a signed-in person without the permission.
- ThunderID 1.0.4 starts a link flow only as its one onboarding flow, so its own *invite a user* no longer works. `identity.md` says so.
- A sign-in flow an operator chose or edited is kept, not put back: it may ask for more than Serendip's. T013's links won't show on such a flow.
- The credential's role needs no keeping of its own: the keeper's sign-in proves it, and `credential.go` makes it again.
- The keeper adds the link's stamp only; the sign-in stamp comes with T008.
- Not looked at in a browser here: what the link's page shows once the password is set (T016).

## People and groups

### T005: The identity interfaces
- **Do:** `PeopleManager`, `GroupManager` and their ThunderID implementation, with paging and read-back.
- **Files:** `core/identity/people.go`, `providers/identity/thunderid/people.go`, `groups.go`.
- **Verify:** table tests; a live test adds, links, resets and removes a person; an earlier, a used and an expired link are refused.

**Done as** (2026-12-29): `TestPeople_Live` passes on `serendip-t040` in 7 s, own password with an ordinary console token included; table tests in `people_test.go`.
- Not only `Administrators` is marked `ProviderManaged`: every group with a role in ThunderID is, and a group inside one, since 1.0.4 lets an operator make more. A person given such a role directly is marked too.
- **For T007:** `CheckManagePerson` must also ask for an Owner when the person, or one of their groups, is `ProviderManaged`. Otherwise a User Administrator could reset a ThunderID administrator's password and control every sign-in. Removing such a person needs an Owner too.
- **For T006:** ThunderID keeps group names escaped for HTML, so an assignment to `R & D` may be stored as `R &amp; D`. The move must match both.
- `ErrNotSupported` wasn't added: `ErrUnsupported` was there, and the interfaces are optional. ThunderID doesn't say when someone last signed in or whether they have a password yet, so T009 and T016 can show only what Serendip knows.
- **For T009:** an add whose answer was lost says `ErrTaken` when repeated, so look the person up by username then. `SetOwnPassword` leaves the password's rules to the handler (`ValidateAdminPassword`).
- `contract-guardian` found three things, all fixed. The main one: describing a group would have moved it to the default organisation unit.

### T006: Groups by ID
- **Do:** decision 5, with the one-time move of assignments.
- **Files:** `core/policy/engine.go`, `api/middleware.go`, `cmd/serendipd/lazy.go`, migration `0028`.
- **Verify:** on a copy of a real store, everyone's effective permissions are the same before and after; a removal counts on the next request; a deleted group's name used again gives nothing; ThunderID stopped for over an hour behaves as decided.

**Done as** (2026-12-29): `TestGroupIDs_SamePermissions` compares everyone's permissions before and after on a copy of `serendip-t018`'s store (its groups made up from the names it had seen);
`TestGroupIDs_Live` and `TestPeople_Live` pass on `serendip-t040`, ThunderID stopped included. The hour is tested with a clock, not waited for.
- The move is Go, not SQL: it needs the directory. `0028` holds only its mark. Until it succeeds, names in tokens count as before, and roles can't be given to groups (503).
- **Groups inside groups count:** tokens name the outer ones, so `GroupsOf` works them out (RP-377). `GroupsOfPerson` stays direct, for pages.
- An assignment typed as `R & D` never matched before; the move gives it to that group.
- `contract-guardian` found four things, all fixed. The two that mattered: nested groups would have lost their roles, and an Owner assignment to a missing group counted as an Owner.
- **For T007:** "directly or through a group" must use `GroupsOf`, not `GroupsOfPerson`. `CheckOwnersRemain` must skip an assignment whose `PrincipalFound` is False (`ownsRoot`).
- **For T009:** take the `GroupManager` through `Memberships.Managing`, or a change waits up to 5 minutes. Someone removed also needs `Memberships.Forget`.
- **For T016:** who can't list principals sees a group's ID instead of its name, as with people.

### T007: Roles and the three checks
- **Do:** decision 6.
- **Files:** `core/policy/builtins.go`, `agents.go`, `people.go`.
- **Verify:** table tests for criteria 9, 10 and 11, including an Owner through a group, the last Owner in a group, and an assistant.

**Done as** (2026-12-29): `core/policy/people.go`, table tests in `people_test.go`. The checks aren't called by anything yet: T009 does that.
- **Reading people and groups** is left out of Reader and the roles like it: the lists hold everyone's email, and automatic AI runs read as Reader. The two roles that assign roles keep it.
- The two new roles can be given only at `/`; elsewhere it's a 400.
- RP-378: a User Administrator can still reset the password of a Contributor or Secrets Officer, as the spec has it.
- **Beyond decision 6:** taking someone out of a group, or deleting it, needs the right to remove its roles (`CheckLeaveGroup`, `CheckDeleteGroup`). Without it a Groups Administrator could take an Owner's role away, and a User Administrator then reset their password.
- `GroupManager.GroupReach` is new: a group and those around it.
- `contract-guardian` found eight things. Three are fixed: leaving a group, `GroupReach`, and what the checks need while groups go by name. One was known (RP-378), one is by design (an Owner's API key may manage people), and three are notes for T009.
- **For T008:** `OwnerPeople.CanSignIn` is false for someone blocked.
- **For T009:**
  - Refuse every change to people and groups with 503 until `Memberships.IsByID()`, as giving a group a role does: before that the checks see no group's roles.
  - Hold `LockAssignments` over the checks and the write. `reaches` and `Loss.Around` come from `GroupReach`; refuse the change when it can't answer.
  - When a role assignment is deleted, call `CheckOwnersRemain` beside `CheckUnassign`, not in its place: today's guard lets an empty Owner group stand in for the last Owner, and the new one ignores API keys.
  - `CanSignIn` is true only for someone who has signed in before (the principals Serendip has seen).
  - Giving someone a role, or a group with roles, must cancel a password link made earlier: whoever made it could still use it and get that access. The add form's own link comes after its roles.
  - `Target.Groups` is `GroupReach` of each of `GroupsOfPerson`; `Target.ProviderManaged` is the person's own mark or any of those groups'.
  - `OwnerPeople.DirectMembers` reads every page, and answers an error when the list is `Truncated`.
  - In `activityRead`, map every new kind (person, group, `PersonAccess`) to `serendip/people/read` or `serendip/groups/read`. Otherwise Reader, and AI runs, would see people's names in Activity.
  - Another identity provider can't list a group's members: decide what `CheckOwnersRemain` asks there, or it refuses unless an Owner is named directly.
- **For T008 and T009:** write a block or removal while still holding `LockAssignments`, and have `CanSignIn` see it at once, or two Owners could block each other.

### T008: Blocking and signing out everywhere
- **Do:** decision 4.
- **Files:** `core/resource/personaccess.go`, `core/reconcile/personaccess.go`, `api/middleware.go`, `session.go`, `terminal_handler.go`, `providers/identity/oidc`.
- **Verify:** criteria 4 and 5 live, with an unexpired token in the console, CLI, API and an assistant, and an open terminal; a token refreshed after signing out is refused; the middleware's benchmark is no more than 5% slower.

**Done as** (2026-12-29): `core/identity/access.go` (the check), `core/reconcile/personaccess.go` (`PersonAccessWriter`, the reconciler), `cmd/serendipd/personaccess.go`. It works as `identity.md` says under "Blocking and signing out everywhere". There's no route or button yet: T009 and T010 on.
- **Live** (`TestPersonAccess_Live`, ThunderID on `serendip-t040`): criteria 4 and 5 pass with real tokens in the console, the CLI's binary, the API, an assistant's exchanged token and MCP. An open terminal closed within a few milliseconds. The shell behind it was a stand-in, since that cluster runs no apps.
- Also live: a code from before signing out, redeemed after, is refused; so is a token renewed twice.
- **Benchmark:** `BenchmarkAuth` against the code before: API key +2.9%, session cookie 0.0% (medians of six, alternating; differences between runs are larger). With the check on, among 1000 blocked people, no difference shows (`BenchmarkPersonAccess`).
- **Beyond decision 4:** blocking gives a new stamp too, so someone unblocked signs in again, with the same roles and groups. The provider's sign-ins end before the new stamp is written there. Followed logs, chat answers and the person's AI runs end as well.
- `contract-guardian` found three things. Two are fixed: a stamp that the provider doesn't keep made the reconciler try again without a pause, and a terminal being opened during a block stayed up to 30 seconds. The third can't happen on an upgrade: nothing gets a new stamp before the tokens carry it (the order in `setup.go`).
- An AI run that ended this way shows as running until its lease lapses. Its token is refused at once.
- ThunderID doesn't renew a sign-in made in the same second as the password was set: that person signs in again when the token expires.
- **For T009:**
  - Make a `PersonAccessWriter` from the store and the `Access` in the server's options, and call it while holding `LockAssignments`. It answers once `Access` has the change.
  - `OwnerPeople.CanSignIn` must be false when `Access.Blocked`. Nothing implements it yet.
  - Removing a person: block them first, so that they're refused at once and the ID stays refused, then remove them.
  - `SignInsEnded` in the status says whether they can sign in again yet: show it.

### T009: The API
- **Do:** the people, groups, account and settings routes, removal by Approval, Activity.
- **Files:** `api/*_handler.go`, `api/authz.go`.
- **Verify:** every route has a rule and a test; a search of Activity, logs and answers finds no password, link or token but the one shown link.

**Done as** (2026-12-29): `api/directory_admin.go` (what they share), `people_handler.go`, `groups_handler.go`, `account_handler.go`,
`signin_settings_handler.go`; records and removal in `core/store/sqlite/directory.go` (migration `0029`), clean-up in `core/reconcile/directory.go`.
`TestPeople_Routes` tries every route as six callers; `TestPeople_NothingSecretIsKept` does the search. `TestPeopleAPI_Live` passes on `serendip-t040`
in 7 s: a person added, their link, a password changed through ThunderID's own prompt, a group and the person removed.
- **A new role ends earlier links.** Giving a role to a person or a group, adding someone to a group with roles, or changing a custom role's permissions
  cancels their unused password links. The answer has `passwordLinksCancelled` (a role's change doesn't say).
- **Sponsors:** someone who sponsors agents can't be removed (409, with the agents) until each has another.
- **While the identity provider is down,** block, unblock and sign-out still work, for an Owner. With another provider they work too, and the rest
  answers 501 `urn:serendip:problem:people-managed-elsewhere`, naming where people are managed.
- `contract-guardian` found eight things. Seven are fixed, among them: blocking failed while ThunderID was down, and someone being removed could still be
  given a role. The eighth is RP-379.
- **For T010:** the CLI and MCP exclusions are in `api/catalog/investigations.go`. MCP gets reads only.
- **For T011:** `POST /v1/account/password` with a bearer token is refused with `urn:serendip:problem:confirm-sign-in`: the CLI needs its own proof of the old password.
- **For T013:** the `SignInSettings` kind and its route are there; nothing puts the links on the sign-in page yet.
- **For T014:** `PersonAccess.spec.removed` marks who was removed, so a restore that brings them back can say so. Unblocking clears it.
- **For T016:** the list doesn't have each person's groups; the person's page does. The new routes are in `ui/console-omissions.json`. Adding
  someone back to a group right after taking them out can answer 409 for a moment.

### T010: CLI and MCP [P]
- **Do:** `serendip people`, `groups`, `account`; MCP's reads.
- **Files:** `cmd/serendip/people.go`, `api/mcp_handler.go`.
- **Verify:** the parity test covers each route; MCP offers no change.

**Done as** (2026-12-29): `api/catalog/people.go` (the commands and tools), `cmd/serendip/people.go` (what they print). `TestCatalogueCoversEveryRoute` covers
each route; `TestPeopleToolsAreReads` and `TestMCPReadsPeople` show that MCP has the four reads only. `TestPeopleCommands` runs every command against the API,
with a stand-in for ThunderID.
- **Not on the CLI yet:** changing your own password, left off with its reason until T011.
- `people add` prints the link alone to standard output, and exits 1 when the person was added without something asked for.
- `--role ROLE_ID@SCOPE` has no delegation: that role is given afterwards with `access assignments create`.
- `GET /v1/account` and the sign-in settings aren't MCP tools: the plan gives MCP people and groups only.
- **For T011:** give `POST /v1/account/password` its command (`account password`, read with `--password-stdin`), and take its CLI exclusion out of `peopleExclusions`.

## Sign-in and the administrator

### T011: Terminals ask for the password
- **Do:** decision 9.
- **Files:** `api/terminal_handler.go`, `api/confirm.go`, `cmd/serendip/terminal.go`, `providers/identity/thunderid/confirm.go`.
- **Verify:** criterion 12 in the console and the CLI; another person's proof, an old one and a normal sign-in's token are refused.

**Done as** (2026-12-29): `refuseUnproved` in `api/confirm.go`, `identity.Confirmer.Proved`, `cmd/serendip/proof.go`. `TestPeopleAPI_Live` passes on
`serendip-t040` in 11 s, with the CLI's binary and ThunderID's real tokens: no proof, another person's, a normal sign-in's ID token and its access token are
refused. An old one is a table test (`TestTerminal_NeedsThePasswordAgain`): waiting for one live takes minutes. The shell isn't real there.
- **The CLI asks each time,** not once in 5 minutes: ThunderID's proof lasts a minute, and decision 9 has the CLI keep it in memory only.
- `serendip account password --password-stdin` is new, so nothing is left off the CLI. Both commands take `--no-browser`.
- The new password's own mistakes are said before the old one is asked for.
- The CLI asks where a terminal can be opened first, so nobody enters a password to be told no.
- `contract-guardian` found three things, all fixed. The one that mattered: an Owner could make a password link for themselves, so a stolen sign-in could
  choose a password and prove itself with it. Nobody can now; that's for `account password`, or T012's command.
- **For T012:** a person whose password was forgotten can't make a proof: `break-glass reset-password` is their way.
- **For T016:** the console goes to the password page and comes back, and the person presses *Open terminal* once more, with the instance chosen again.
  The page's first note says that it asks.

### T012: The administrator, and the private console
- **Do:** decisions 11 and 12.
- **Files:** `cmd/serendipd/breakglass.go`, `identityconsole.go`.
- **Verify:** criteria 13, 14 and 15; the public address answers none of the management paths.

**Done as** (2026-12-29): `break-glass reset-password` in `breakglass.go`, `serendipd identity console` in `identityconsole.go` and
`providers/identity/thunderid/console.go`. Both are in `identity.md`, with what Serendip puts back.
- **Criterion 14**, in a real browser on `serendip-t040`: the command's link set the administrator's password, and they signed in with it.
- **Criterion 15:** through the command, the browser listed ThunderID's users with every request on `localhost`. `TestIdentityPublic_Live` puts a real kgateway in front and
  asks for 42 paths, by GET and POST, with Serendip's own token (which does list people privately): none gets through, detours like `/.well-known/..%2fusers` included.
- **Criterion 13:** a domain change and the live directory after a new password are `TestCredential_Live` (T003), a person changing their own is `TestPeopleAPI_Live` (T011). The
  platform backup is T014's.
- **The console command needs Serendip's store,** not only the kubeconfig: what it changes at ThunderID must be in Activity. So it runs on the server, and `ssh -L` brings it to your own machine.
- The chart gives ThunderID's console a resource name that isn't registered, so its sign-in fails (`invalid_target`). The proxy corrects it.
- The keeper takes away an address that a killed command left (`TestSetup_Live`). If it does so while the console is open, the next sign-in registers it again.
- Activity has the console's opening and closing each time, by whom. What's done inside it has no entry.
- `contract-guardian` found five things. Four are fixed: the keeper takes that address away first, so another step that fails can't stop it; the entries for opening and closing; the list of
  what's put back; and `[::1]`, where another program could have waited for the browser. The fifth is RP-381.
- **For T016:** three seconds after *Set password*, ThunderID's page still showed its form, though the password was set. Look at what a person sees there.

### T013: Privacy and terms
- **Do:** decision 10.
- **Files:** `core/resource/signin.go`, `core/reconcile/signin.go`, `providers/identity/thunderid/flows.go`.
- **Verify:** criterion 16 in a browser; `javascript:` and plain text are refused.

**Done as** (2026-12-29): `core/reconcile/signin.go`, `signInFlow` and `EnsureSignInLinks` in `providers/identity/thunderid`, `cmd/serendipd/identitysetup.go`.
- **Criterion 16, the sign-in page:** `TestSignInLinks_Live` sets both links, then one, then none on `serendip-t040`, and reads the page in Chrome each time: the
  links are there with their addresses unchanged, and gone when cleared. `TestSignInSettings` (`api`) refuses `javascript:`, plain text, `http://` and more.
- The hourly look and the reconciler write the same flow, one at a time.
- **With a sign-in flow of the operator's own** the links don't show, and the condition `LinksShown` says so.
- They open in a new tab, so nobody loses their place. The page that asks for the password again has none.
- The page's look has the links in Serendip's colours, so `serendipd` writes its design once more after this update.
- `contract-guardian` found three small things in what the status says, all fixed. The main one: links changed and quickly changed back could have left the ones in between on the page for an hour.
- **For T016:** criterion 16's other half, the links in the console, and the settings page, which shows `LinksShown`. Someone with no role can't read `/v1/signin/settings`: decide how they see the links.

### T014: Backup and restore
- **Do:** decision 13.
- **Files:** `cmd/serendipd/platformbackup.go`, `restore_wiring.go`.
- **Verify:** criterion 19 on a second throwaway cluster; a backup from before this spec restores and moves over.

**Done as** (2026-12-29): backup format 4 holds `identity-credential` in place of `admin-password`. `testdata/t014/restore-live.py` runs the whole of it on throwaway kind
clusters: spec 035's `serendipd` and its backup, the update, a second backup, then each backup restored on a new cluster.
- **Criterion 19:** people with their passwords, a group with its ID, role and people, a block and the sign-in page's links come back, first paused and then resumed. Serendip adds a person with a link afterwards.
- **Criterion 13, the platform backup:** it was made after the administrator's password had changed. After the restore they sign in with the new one, and the first is refused.
- **A backup from before this spec** (format 3): `serendipd` makes its credential by itself while still paused, and its groups go by ID.
- **The backup signs in with the credential first,** and has it made again if ThunderID refuses it. If that can't be done, it holds the install's password instead, as before.
- After a restore, the Secret `serendip-identity-admin` holds a random password that is nobody's.
- `contract-guardian` found two things, both fixed: a backup could have held a credential that no longer worked, which could lock everyone out after a restore; and messages that still pointed to that Secret after one.
- **For T016:** the review's text says that people removed or blocked since may be back; the page shows it as it is.

## The console

### T015: The mockup
- **Do:** a clickable mockup of People, a person, Groups, a group, Account, and the sign-in settings, in spec 035's design.
- **Files:** `mockup.html`.
- **Verify:** **you accept it** before T016 starts.

**Done as** (2026-12-29): `mockup.html`, accepted by the user the same day.
- **No settings tab for the privacy and terms links** (the user): `serendip signin settings set` sets them. They go in a Branding page as a small section if Serendip gets one, as other
  identity products do. They still show on the sign-in page and in the menu under the person's name, for everyone.
- People and Groups are two entries in the platform's menu. Roles and groups show on a person's page, not in the list.
- With another identity provider, People lists who has signed in; blocking and signing out still work.
- **For T016:** someone with no role must get the two links too, which `GET /v1/signin/settings` refuses them. An agent's sponsor is part of its role assignment, so there is no "hand over".

### T016: The pages
- **Do:** build the mockup, with the password asked before a terminal, and what shows for another identity provider.
- **Files:** `ui/src/screens/{People,Groups,Account}.tsx`, `ui/src/lib/menus.ts`, `App.tsx`.
- **Verify:** component tests; the console checks; criteria 1 to 7 by hand on `serendip-t040`.

**Done as** (2026-12-29): People, a person, Add a person, Groups, a group and Your account, as in the mockup. `testdata/t016/walk.mjs` goes through criteria 1 to 7 in two
browsers on `serendip-t040`, one the administrator's and one the added person's: all pass, and no password or link is in Activity, the approvals or the log.
- **Criterion 4's CLI, API and assistant** are `TestPersonAccess_Live`'s, which passes. It failed once in four runs, with several sign-ins in one second (RP-364).
- **ThunderID's page said nothing after *Set password*** (the open question from T012): the form stayed as if it had failed. The link flow now ends on a page that says it's set.
  `serendipd` updates the flow by itself. A used link, and its form sent again, still do nothing.
- **Privacy and terms links** are under the person's name for everyone, from `GET /v1/session`. Only the CLI sets them (`console-omissions.json`).
- **The server says beforehand** what the caller can't do to someone (`needsOwner`, `needsRoles`), so the page gives the reason instead of a button that fails.
- **Differences from the mockup:** "their password link stopped working" shows only to whoever made the change, right then, since the API doesn't keep it. Giving a role again that failed while adding
  someone ends their link, so the page makes a new one by itself. A person's page doesn't list roles that come from a group around their group.
- **With another identity provider** the pages are covered by component tests with the API's real answers (501), not tried against a live one.
- **`contract-guardian`** found four small things, all fixed: the pages said "sees nothing" where a group around a group may bring a role; who is blocked was told to anyone who gives roles in one project;
  a removal's dialog left the roles out when they couldn't be read; and adding someone already in a group ended their password link.
- **For T019:** `testdata/t016/up.py` starts a separate `serendipd` for the walk.

## Closing

### T017: Cost and docs [A]
- **Do:** idle memory and CPU before and after; the architecture docs, a guide to people and groups, the risk register, and hardening S12 closed.
- **Verify:** criterion 20; every documented command is run as written.

**Done as** (2026-12-29): the guide is `docs/guides/people-and-groups.md`; hardening S12 is closed. Scripts and results are in `testdata/t017/`.
- **Criterion 20,** on a throwaway kind cluster with everything installed, each build on a copy of one store, twice in turn:

  | | Before (`5d7e6d0c`) | After |
  |---|---|---|
  | Idle memory | 35.7 and 34.6 MiB | 34.8 and 37.8 MiB |
  | of it the program's own (anonymous) | 11.0 and 10.4 MiB | 10.7 and 11.1 MiB |
  | Idle CPU, of one core | 0.06% | 0.06 to 0.07% |
  | CPU with ten people active in 50 groups | 0.14% | 0.17% |

  No idle difference beyond what two runs of one build show, and far within constitution 4 (256 MB, 5%). **Not measured on the L480:** its next update is the time for that. Reading groups: RP-377.
- **Every command** in the guide, `cli-and-mcp.md`'s people section and `identity.md`'s server sections ran as written, by `docs.py`, which takes them from the docs' own code blocks. It runs them on a
  server laid out as `install.sh` does, the `ssh` one from a second machine. A script stood in for the browser. `docs.txt` has the answers.
- `serendip deployments terminal` wasn't run again: it needs an app, and T011 ran it with the CLI's binary.
- `break-glass identity-credential` was tried in the case it's for: the credential gone and the administrator's password changed.
- **For T019:** README, GETTING-STARTED and the PRD name this spec as done when it closes.

### T018: The staging trial
- **Do:** a private cluster in Google Cloud under the real domain, with test people. Keep it until 2027-03-05: five machines, off when unused (the user, 2026-12-30). `scripts/staging.sh` makes, scales and deletes it.
- **Verify:** criterion 21; scaling by hand and by the schedule.

**Done as** (2026-12-30): `https://stage.serendipinfra.com`, installed with the release's own `install.sh` and setup wizard, a Let's Encrypt certificate through Cloudflare, four workers joined by invitation. The guide is `docs/guides/staging.md`; scripts are in `testdata/t018/`.
- **Criteria 1, 4 and 7 PASS:** T016's walk of the console, 28 of 28, in real browsers at the real domain (`walk.txt`), on both builds. Criterion 4 also from the CLI, an AI assistant (`serendip mcp`) and a terminal: the next request of each is refused, and the open terminal closed in 0.2 s.
- **Criterion 13 PASS:** after the first administrator's password changed, the live directory answers, a platform backup succeeds (56 s), and the domain moved to an sslip.io name with Serendip's own CA and back. An install from before this spec can't be tried on a new cluster: T003 did that on `serendip-t040`.
- **Found and fixed:** the first certificates failed twice, because one of Let's Encrypt's servers hadn't seen the new account, then the validated challenge. cert-manager waits an hour after a failure, so a new install had no HTTPS. Serendip now asks again at its next pass, at most twice (RP-382). Checked here by writing the recorded failure into the certificate's status: issued again 9 s later. The two real failures were retried by hand, before the fix.
- **Moving off a domain drops its DNS token,** as designed: going back asks for it again.
- **Closed to the internet:** no machine has a public address, and ThunderID's management pages answer 404 inside too.
- **Scaling by hand:** from five to one, the console and sign-in still answer; back to five, every machine is Ready in about 35 s and the app answers. A worker was also removed (36 s) and joined again.
- **By itself,** 2026-12-30: the six workers stopped at 18:07 after an hour without use, and Google's schedule stopped stage-1 at 19:00:23, Sri Lanka time; all seven were off at 19:20. The button on GitHub had
  started it from nothing in 4 minutes the same day. Not seen: stage-1's own stop after four hours without use.

### T019: Acceptance
- **Do:** all criteria in `verification.md`; your walk through the pages; one PR.
- **Verify:** 22 of 22 pass, and you accept the pages.

**Done as** (2026-12-30): `verification.md`, 22 of 22; the pages accepted by the user the same day. The walk ran again on staging with the final build (`testdata/t019/walk.txt`), and so did every test and
the live identity tests. The two boxes left open below are later work: narrower roles in `docs/PRD.md`, the old password in RP-383.

**From the user's walk on staging** (2026-12-30):
- [x] A running app read as failing for 17 minutes after the machine started (bug #573): RP-269. Recreated on staging with the fix: the gateway away and the controller restarted, 14 failed tries; the app read as in progress, never failed, and was Ready 34 s after the gateway came back.
- [x] Logs: *Copy logs* and *Copy line*; *Copy link to this view* is gone, as the address bar has it.
- [x] *Why it failed*: *Copy the reason*.
- [x] The app's page: *Why did it fail?* beside the problem.
- [x] A package whose install waits for a machine that's off, room or an image says so, instead of "installing; this can take several minutes".
- [x] An app's address follows a rename of its environment, app or project; the earlier ones keep working. This changes spec 035 T040, where an address never changed.
- [x] An environment marked production isn't named in its apps' addresses: `whoami-test.D`.
- [x] *Where* for a role: the whole platform or a project, then all its environments or one.
- [ ] A role for one environment name across every project, or for one app in one environment: a change of the role model, asked 2026-12-30.
- [x] "Their password link stopped working" shows only when they haven't been active since the link was made.
- [x] The eye on every password field.
- [ ] A new password may be the old one: ThunderID's to add (RP-383).
- [x] Staging's own backup read as failed: the schedule pointed at T018's test vault, on a machine that is in the cluster. The schedule is deleted; staging has no backup of its own until it has a vault outside.
- [x] Staging backs itself up to Cloudflare R2 (2026-12-30): vault `stage-r2-2` (the first, `stage-r2`, went the same day with its key and backup, after its kit was pasted in a chat), daily at 10:00, keeps 7. The first took 56 s and stopped sign-in and Secrets for 14 s. Restored from a local copy of the bucket onto a throwaway kind cluster the same day, left paused: people, projects and every resource count as on staging, all 9 Secret values, and the administrator's password signs in. Not straight from R2, as a restore takes the vault over from the install that uses it.
- [x] Numbers of our own documents ("spec 017", "ADR 0001") are out of what people read, saved texts included.
- [x] Signing in with an email as well as a username, asked 2026-12-30. Built the same day: one field, "Email or username", on the sign-in page and where the password is asked again (`testdata/t019/signin-page.mjs`; `both-ways.mjs` signs in by each on staging). Also seen: after an update nobody can sign in for about 35 s, as `serendipd` looks at the gateway first. ThunderID 1.0.4 matches one field only (its #2105, closed as not planned). To try: a second way in, by email, on the same page. Tried 2026-12-30 (`testdata/trials/by_email.py`): it works as a second form with its own password check, reached by a link, and gives the same person. An email with capitals isn't found, so the page's message says that capitals count; it's the same for an unknown person and a wrong password (RP-385).
- [x] The tab icon, on the console and on the sign-in page.
- [x] Adding a person suggests a username from the name: `malith`, then `malithds`.
- [x] An environment's page has its settings, access and delete at hand.
- [x] People and Groups say which role it takes, not "missing serendip/people/read at /".

## You need to

- Accept the mockup (T015) and walk through the pages (T019). Done: People, Groups and Your account accepted, 2026-12-30.
- Before T018: allow the Google Cloud cost, and add the DNS records I give you for the domain.
