# Tasks: Spec 035, Hardening and console gaps

Status: Approved, 2026-12-26, with `plan.md`.

- **[P]** means the task can run in parallel with the task before it.
- **[A]** means a subagent can do it.
- Run `contract-guardian` before each commit that touches `core/` or
  `providers/`.
- Spikes and destructive checks use the throwaway kind cluster `serendip-t035`,
  never `serendip-t018` or the L480.
- **Every console task also checks:** `corepack pnpm typecheck`, `test` and
  `build` (first load within 176 KiB), the contrast check, 390 and 1366 px wide,
  light and dark, keyboard only. "The console checks" below means these.
- Each task's commit closes its issue (`Closes #N`) and is pushed to
  `spec-035`.

## Part F: the console

### T001: What the console does today [A]

- **Do:** list every feature, address, empty and error message, and every passage
  of 20 words or more, by screen. Turn each QA line of `user-journeys.md` into a
  numbered check. Record the baseline: first load, requests per page, time to data
  on the L480, idle memory and CPU of `serendipd`.
- **Files:** `testdata/t001-features.md`, `t001-addresses.txt`, `t001-copy.md`,
  `t001-checks.md`, `t001-baseline.md`.
- **Verify:** every route in `App.tsx` and every API call in `ui/src` appears in
  the lists (a script compares them); the baseline has a number for each item.

**Done as** (2026-12-26): the inventory is read from the source by a script, so
the same script lists the rebuilt console for T018.
- `testdata/t001-inventory.mjs` parses `ui/src` with Vite's own parser and lists
  headings, actions, fields, links, requests and long passages per file.
- `testdata/pages.mjs` signs in to a real console in headless Chrome and measures
  every page: 59 pages, 14,902 words, 153 long passages on screen, 274 requests
  (25 of them repeats), 22 pages taller than two screens, no page errors.
- All 42 routes of `App.tsx` are in `t001-addresses.txt` (compared by script);
  six need a resource the dev store lacks, seeded in T018.
- The source holds **163** long passages (5,640 words), more than the plan's 128.
- 50 numbered journey checks in `t001-checks.md`.
- The L480 at idle: 46.1 MiB, 0.5% of one core. Its time to data needs the admin's
  sign-in, so it's measured in T038.

### T002: The design system

- **Do:** the mockup's tokens in light and dark; icons for the menu; the shared
  pieces: action bar with "More", side panel (previous, next, own address, focus
  returned), expanding section, skeleton, all page states, short confirmation,
  typed confirmation, segmented switch, initials (people round, agents square).
  Rewrite `ui/DESIGN.md`, with the word list and the new motion rule.
- **Files:** `ui/src/styles/*`, `ui/src/components/*`, `ui/DESIGN.md`,
  `ui/scripts/check-contrast.mjs`.
- **Verify:** component tests for keyboard and focus of each piece; the console
  checks.

**Done as** (2026-12-26): the mockup's look is the design system, and every
existing screen wears it already.
- New: `Dialog`, `Actions`/`More`, `WithPanel`/`SidePanel`, `Expand`,
  `Segmented`, `Initials`, `Toast`; skeleton rows in `LoadingState`; 23 menu
  icons. `ui/DESIGN.md` is rewritten around them.
- Confirmations are dialogs now. Four forms that are always on their page
  keep `inline`: as dialogs, two of them would have covered a key that is
  shown only once. Tests pin that.
- A delete says what goes with it by kind and name ("13 builds"), and asks
  for the name when anything goes with it.
- `check-contrast.mjs` covers the new pairs and that both dark blocks agree.
- `testdata/pages.mjs` can show a build no server embeds yet (`--dist`).
- 520 tests; type check, build, contrast; seen in light, dark and at 390 px.
- First load 173.9 of 176 KiB: T005 has to move something to on demand.

### T003: One request per page, and recovery [P]

- **Do:** the shared store under `usePoll` (P2); the error boundary with one
  reload on a missing chunk (P3); "connection lost" with the last known data.
- **Files:** `ui/src/hooks/usePoll.ts`, `ui/src/components/ErrorBoundary.tsx`,
  `ui/src/lib/lazy.ts`, `App.tsx`.
- **Verify:** tests: two users of one address make one request, and the last to
  leave stops it; a missing chunk reloads once and never loops; a crash keeps the
  menu (criterion 29, with T010 and T011).

**Done as** (2026-12-26): keys named places, not requests (`/v1/nodes` had four),
so sharing sits below them, in `api/shared.ts`, by path.
- A poll joins a request already on its way, or takes an answer at most half its
  interval old; "Updated … ago" gives that answer's real age. Any write, a
  refresh and coming back to the tab ask the server again. Forms never share.
- Over all 59 pages on the dev server: 274 requests became 216 or fewer, and 25
  repeats none.
- `ErrorBoundary` keeps the menu. A missing part reloads only when the server
  has another build, once for each build; offline it says so and keeps the page.
- Connection lost: one banner, the last known data stays, and every poll catches
  up as soon as one gets through.
- 14 new tests, 534 in all. First load 174.9 of 176 KiB.

### T004: New addresses, with the old ones kept

- **Do:** plan decision 1: the address table, the environment kept by links, old
  addresses, areas loaded on demand and fetched early on hover or focus.
- **Files:** `ui/src/lib/{router,addresses,oldAddresses,menus}.ts*`, `App.tsx`.
- **Verify:** a test opens every address of `t001-addresses.txt` and checks the
  page it reaches; an environment the caller can't read answers "not found"
  (criterion 25).

**Done as** (2026-12-26): one route table, `src/routes.tsx`, in place of the
chain in `App.tsx`; `lib/menus.ts` comes with the frame in T005.
- Old addresses go through `lib/oldAddresses.ts`, in links too, so a page not
  rebuilt yet already leads to the new addresses. When only an Application is
  named, its Project is looked up. One made without a Project, or whose owner the
  caller can't read, opens where it always did.
- `InProject` answers "not found" for an environment the caller can't read,
  another Project's application or another application's component.
- Every link keeps `?env=` inside its Project, in the address itself.
- `/applications` and `/platform` stay until T011 and T016 replace them.
- A test opens all 65 addresses of T001's list; on the dev server each opens the
  page it did before, by title.
- Areas load on demand and early on hover or focus: the first load fell from
  174.9 to 91.9 KiB.

### T005: The console's frame and menus

- **Do:** the switching menu, project and environment switches, path, phone menu,
  Ctrl+K, account and sign-out, banners made short. Every existing screen works
  inside it, unchanged.
- **Files:** `ui/src/components/{Shell,Menu,EnvironmentSwitch,QuickMenu}.tsx`,
  `App.tsx`.
- **Verify:** menu order tests (criterion 22); the environment survives moving
  around and a shared link; a page the switch doesn't change says so
  (criterion 24); the console checks.

**Done as** (2026-12-26): the menus are data in `lib/menus.ts`, and the frame
shows an entry only once its page exists, so Activity, Terminal and the rest
appear with their tasks.
- The environment is part of the address. A page that doesn't follow it says
  "This page covers all environments" under its name; each area's task marks its
  entries as following it (`follows`) when it does.
- Moving to another Project keeps the page and drops the environment.
- Ctrl+K lists only what the caller can read, and never opens over a question.
- Lists across all Projects (applications, secrets, volumes) left the menu and
  are reached with Ctrl+K until their tasks replace them.
- The single-node warning shows on Home only; Nodes says it in full.
- On a phone the menu takes the focus, and Escape or a tap beside it closes it.
- On the dev server all 65 addresses open without page errors or sideways
  scrolling. One request is repeated on purpose: the configure form reads the
  Application fresh before editing. First load 94.4 KiB.

### T006: A Project's overview in one request [P]

- **Do:** `GET /v1/projects/{id}/overview`, `serendip projects overview`, MCP
  `projects_overview` (plan decision 3).
- **Files:** `api/project_overview.go`, `api/catalog/`, `api/authz.go`,
  `docs/cli-and-mcp.md`.
- **Verify:** Go tests: a caller who reads one Environment sees only its column and
  no hint of the rest; 20 components × 4 environments answer with a bounded number
  of queries; the catalogue parity test.

**Done as** (2026-12-26): the answer is flat (environments in promotion order,
applications, components, one entry per Deployment) and carries the Ready
condition as stored, so the console keeps its one mapping to words.
- The route is filtered by its handler, since a role on one Environment doesn't
  reach the Project. Someone who can read none of it gets one refusal, whether or
  not the Project exists.
- Eight reads, whatever the size: a test compares 20 × 4 with 1 × 1.
- Versions are stored numbers, given by the Deployment reconciler when a release
  first runs. On the dev store 7 of 8 running releases had no delivery record.
  Upgrades number what ran before from each Deployment's history, as well as
  that can tell (RP-340).
- The contract review found four faults, all fixed: Alerts hidden from someone
  with a role on the Component, the numbering's order across Deployments,
  Incidents that name only a Deployment, and the promotion order shown to
  someone who can't read the Project.
- `status.releasedAt` is new. A release already running before the upgrade has
  none, so its age isn't shown.

### T007: Home and Projects

- **Do:** what needs attention, worst first; the caller's Projects; the platform's
  essentials; the single-node sentence. "All good" when nothing does.
- **Files:** `ui/src/screens/{Home,Projects}.tsx`.
- **Verify:** tests for each state, including an unreachable cluster and a new
  install; J8's checks; the console checks.

**Done as** (2026-12-26):
- Home's title is the answer: "4 things need you", "All good", "Not everything
  could be checked" or "Welcome to Serendip". It never says "All good" when a
  source failed; a source the person may not read is left out.
- Beyond the spec's list, it also says unhealthy and joining machines, a missed
  platform backup, a service that isn't ready and a certificate in trouble (so
  that banner isn't repeated on Home).
- More than three open incidents, or alerts, count as one line: the dev store's
  48 pushed everything else off the page. An alert in a listed incident isn't
  said twice.
- The rules are in `lib/attention.ts`, the cards in `components/ProjectCards.tsx`.
- Found on the way: the empty toast area took a grid row, so short pages ended
  104 px early (T005's frame); fixed.

### T008: The board and the Environment's page

- **Do:** the Project's overview in both forms; the Environment's settings,
  promotion order; a Project's settings with the typed delete.
- **Files:** `ui/src/screens/project/*`.
- **Verify:** tests against the mockup's cases (not deployed, failing, in
  progress, one environment only); every action names its environment; the
  console checks.

**Done as** (2026-12-26):
- `screens/project/`: `Overview.tsx` (the board, or one environment's page),
  `Settings.tsx` (environments, "Gets versions from", delete), and the shared
  typed delete. `lib/promotion.ts` checks an order before it's sent, and the
  settings say when an environment is outside it (nothing can be deployed there).
- "New app" inside a Project makes an application there without asking which
  Project; T011 turns it into the one flow.
- An alert in the overview names its open Incident, so one problem isn't listed
  twice.
- **A bug found and fixed:** the delete dialog sent a Project's, an Expense's and
  a Budget's delete to an address that doesn't exist, so none could be deleted
  from the console. A kind without a known address no longer compiles.
- Seen on the dev store's real data: `pages.mjs --api=` answers a new route from
  a new build on a copy of the store. Each overview took under 10 ms.

### T009: An app's pages: overview, deployments, builds, configuration

- **Do:** what's wrong in one sentence with the last change and who made it;
  deploy, promote and roll back with "Requested", "In progress", then the result;
  builds with the side panel; the configuration form with "Advanced".
- **Files:** `ui/src/screens/app/*`, replacing `Components.tsx`, `Deploy.tsx`.
- **Verify:** J2's checks as tests (skipped environment, changed target, failed
  rollout with the old version still serving); no feature of T001's list missing;
  the console checks.

**Done as** (2026-12-26):
- `screens/app/`: `pages.tsx` (one page per menu entry), `Overview.tsx`,
  `Deployments.tsx`, `Releases.tsx` (every change of version), `Builds.tsx`,
  `Configuration.tsx` with `Form.tsx` (everywhere) and `EnvironmentForm.tsx`
  (one environment). `Components.tsx` and `Deploy.tsx` are gone. Secrets and
  volumes got their own small pages, so nothing the old overview showed is lost.
- **What's wrong, in one sentence** (`lib/rollout.ts`): crash loops, memory,
  images and configuration errors in plain words, with the app's own last log
  line, and "Version 29 is still running" only when an instance of another
  version is healthy. Anything else keeps the platform's words in the details.
- **One small addition to the API:** `Deployment.status.rollingOut`, the version
  the platform was given that hasn't run yet; the overview answers it with the
  history. Without it "in progress" and "failed, the old one still serves"
  couldn't be told apart. A restore clears it. contract-guardian: pass.
- **Promoting reads both environments again just before it's sent** and sends
  nothing if either changed, saying what runs there now.
- **A gap closed:** after a rollback, new versions stopped coming in with no way
  back in the console. "Run the newest version" lets them in again. Rolling back
  to the version that still serves after a failed rollout is offered too.
- The overview says when a version was deployed; **who did it comes with T023**.
- An app outside a Project keeps its old address with Overview, Builds and
  Configuration. "Restart" is shown as not available yet: the API has no such route.
- A Project with one environment shows it without asking which.
- Checked on the dev store's real apps, light, dark and at 390 px; J2's checks
  are named in `testdata/t001-checks.md`. First load 102.5 of 176 KiB.

### T010: Logs, metrics, traces, network [P]

- **Do:** the four as menu entries that follow the switch; the windowed log view
  (P4); the shared chart component, with "Show as table".
- **Files:** `ui/src/screens/app/*`, `ui/src/components/{LogView,charts/*}`.
- **Verify:** 5,000 lines while following: under 100 rows in the page and no
  frame over 50 ms in a recorded run; charts read by keyboard; the console checks.

**Done as** (2026-12-26):
- `screens/app/Logs.tsx` (recent lines, live, or "Search older" for stored ones)
  and `Observed.tsx` (Metrics, Traces, Network), which follow the environment
  switch. With "All environments" the first is shown and the others are links.
- **The log view draws only what's in view.** Measured in Chrome by
  `testdata/t010-logs.mjs`, 5,000 lines kept while 200 a second arrive: at most
  23 rows in the page, no task over 50 ms while following, the longest frame
  34 ms (17 ms at a quarter of the processor's speed; the first 5,000 lines at
  once took one task of 52 ms there). The line being read stays put.
- Lines are shown ten times a second at most, however fast they arrive.
- "Find in these lines" and "Copy" are new: the browser's own find can't see
  lines that aren't drawn. Pod names are shortened to what differs.
- **A trace opens in place of the list, at its own address**, not in a side
  panel: its timeline needs the width.
- What the platform runs and its events are closed on the Logs page, and aren't
  read until opened.
- Charts moved to `components/charts/`, all with "Show as table" (`ChartTable`).
- The old Observability tab also held an app's alerts, so they have their own
  page and menu entry now. T012 rebuilds what's on it.
- **Found and fixed:** with "reduce motion" on, every change of size was a
  transition of one frame, which made the log view lag behind its own end.
- The architecture docs still say "Observability tab"; T037 updates them.

### T011: Applications and the first-app flow

- **Do:** an Application's pages; *New project* → *New app* → progress → address;
  templates in the same place; nothing made outside a Project; B3 in
  `schemaForm.ts`.
- **Files:** `ui/src/screens/{NewProject,NewApp,application/*,Templates}.tsx`,
  `ui/src/lib/schemaForm.ts`.
- **Verify:** J1's checks as tests; a schema naming `__proto__.x` changes nothing;
  on kind, a new Project to a running app timed under 5 minutes (downloads left
  out); nothing made in a Project asks for it again (criterion 24); the console
  checks.

**Done as** (2026-12-26):
- *New project* (a name, and its environments as chips) leads to *New app* (an
  image, a repository or a template), then to the app's own page, which shows
  Created, Building (for a repository), Starting and Running, then its address.
- **Timed on kind by `testdata/t011-first-app.mjs`, through the forms:** 1.7 s
  to a created and deployed app, 16.5 s to "web is running." and 19.6 s to
  nginx's own page in the browser. The image was already on the node. An
  earlier run took 27.5 s to running. The dev server predates T006, so the
  script put the Project's overview answer together from the server's lists.
- A Project's first app makes an application named after it, without asking.
  With an application there, the form asks which one it goes in.
- **Old addresses that name no Project** (`/applications/new`,
  `/templates/{id}/create`) ask which one first. An application outside any
  Project says so and offers no new app.
- What was made is kept when a later step fails, and "Try again" or "Deploy
  again" carries on from there. Nothing is made twice.
- **Found by the real run and fixed:** a Project just made is still getting its
  status, so saving its promotion order answered 409. `saveOrder` now goes
  through `putSpec`, which gets past a change of status only.
- An image that can't be downloaded is reported while the rollout is still in
  progress, with "Change the image".
- An Application has its own pages: overview, logs, alerts, delivery and costs.
  T012 and T013 rebuild what's on the alerts and costs ones.
- **A page's code loads in one step.** The Application's sections were lazy
  parts inside a lazy page, which cost the first visit 300 ms more; each is now
  a file of its own in `screens/application/`. The log search itself takes
  about 1 s in the dev cluster's log store, so stored lines miss the 1 s target
  there (criterion 28 is measured on the L480, T038).
- B3: a schema's property is one key, whatever is in its name, read and written
  as the object's own.

### T012: Lists with a side panel

- **Do:** alerts, incidents, approvals, platform-wide and inside a Project; their
  full pages; acknowledging shows at once.
- **Files:** `ui/src/screens/{Alerts,Incidents,Investigations,Approvals}.tsx`.
- **Verify:** J3's and J6's checks as tests (my own request, already decided, grown
  since asked); from an alert's address to its app's logs in three clicks; the
  console checks.

**Done as** (2026-12-26):

- **One list, one panel.** `ItemTable` with `WithPanel` and `SidePanel` is used
  for all three, and the same component is the item beside the list and on its
  own page. Each file was split: `screens/alerts/`, `screens/incidents/`; the
  platform's own alert rules moved from the alerts list to `/alerts/rules`.
- **Inside a Project:** alerts (they follow the environment switch) and
  incidents; an Application has its incidents too. Approvals stay
  platform-wide, as in the plan's address table. Home inside a Project now
  leads to the Project's own lists.
- **API:** `GET /v1/alerts` takes `projectId` (CLI and MCP through the
  catalogue), as filtering in the browser would miss alerts past the limit.
- **From an alert's address to its app's logs is two clicks**, with the
  environment kept.
- **An approval says what changed since it was asked for.** The server deletes
  nothing when the target has grown, so Approve is held and what's new is
  listed. Found on the way: one more alert since the request is enough to make
  it fail (RP-341).
- An incident's page has its next step as the one main action; editing, closing
  without resolving and deleting are under More. The timeline is newest first,
  ten at first.
- Looked at on real data (firing alerts and a waiting request added by a
  read-only stand-in, as the dev server had none) at 1366 and 390 px, light
  and dark. Deleting something with many old alerts asks for far less: they're
  counted, not read one by one (136 requests to 49).

### T013: Costs

- **Do:** `?component=` and daily amounts per group in `GET /v1/costs` (CLI and
  MCP too); the page of the mockup at `/`, Project, Environment, Application and
  app; budgets; nodes and policy one step away.
- **Files:** `api/costs_handler.go`, `core/cost/analysis/`, `api/catalog/`,
  `ui/src/screens/Costs.tsx`, `ui/src/components/charts/*`.
- **Verify:** Go tests: the groups' days add up to the total; J9's checks as tests
  (no prices, partial month, no budget, first day, twenty apps); at 1366×768 the
  total, the verdict and the largest cost show without scrolling
  (criterion 30); the console checks.

**Done as** (2026-12-27): `GET /v1/costs` takes `component` (narrows any
scope; one the caller may not read is the same 400 as none), `partDays` (every
group, line and category carries its own days) and `forecast` (this month's
end). The two are asked for, so an assistant's answer stays small. The forecast
moved out of the budget reconciler into `analysis.ForecastMonth`: a page and a
budget can't show two. A test holds that on each day the groups and lines, and
also the kinds of cost, add up to the total exactly. One page
(`screens/costs/Report.tsx`) serves the platform, a Project, an environment, an
Application and an app, all of it in the address. Below the platform "by kind"
is CPU and memory, the only kinds a Project's cost has. Added past the task:
last month, one click away (else the 1st shows nothing), and changing a budget
(it could only be deleted). A Project's budgets are in its Settings; expenses,
machines, platform budgets and prices are one step from `/costs`. At 1366×768
the total, verdict and four largest costs show without scrolling. On real data
(26 days, 19 Projects) the answer took 18 ms and 18 KB.

### T014: Delivery [P]

- **Do:** the four delivery figures with their trend first, the table behind; in a
  Project and platform-wide.
- **Files:** `ui/src/screens/Insights.tsx`.
- **Verify:** tests with no data, little data and a year of it; the console checks.

**Done as** (2026-12-27): four figures as buttons, the chosen one charted, for
4 weeks, 12 weeks or a year; the deploys behind it, the other figures and how
it's worked out are one step away. One page serves a Project and an
Application, and follows the environment switch. A Project with several
Applications lists them side by side, each with its weeks as small bars. No
API change: days and failures are counted by week from what the answer lists,
and lead time and recovery are one dot per deploy, because spec 030 forbids a
median of fewer than five and most weeks have fewer (a first version with
weekly medians was dropped for that). Times use a stepped axis: on real data
one 27-day deploy pressed the rest flat. When the Project has no promotion
order, the page asks which environment. **Not built: a platform-wide page.**
The approved menu and address table have none, and DORA figures of different
applications are never summed.

### T015: Secrets, volumes, access control

- **Do:** each inside its Project, app or Environment, and platform-wide; access
  always names its scope and where an inherited role is removed.
- **Files:** `ui/src/screens/{Secrets,Storage,BackupVaults,Access}.tsx`.
- **Verify:** J7's and J10's checks as tests; the console checks.
- **Done as** (2026-12-27): *Access control* says where its roles apply, gives
  a role in a dialog that states who gets what and where before the button, in
  the whole Project or one environment, and links an inherited role to where it
  was given. No role is chosen beforehand (the first in the list was Owner).
  *Secrets*: a Project's list has its applications' too; a Secret has its own
  menu (Overview, Access control, Used by, Reads) and opens inside its Project.
  *Volumes*: `/projects/{p}/volumes`, following the environment, with its
  backups; a volume and a backup open there too, and the old addresses lead to
  it. Lists say which files were never backed up. *Deletes* name the volumes
  never backed up and the apps that call or use it; an approval says what isn't
  cleaned up yet. Creating a Secret in the console is T034. The Secret menu's
  Activity comes with T022. `pages.mjs` got `--answers`, for what a store has
  none of.

### T016: The platform's pages

- **Do:** nodes, packages, backup, notifications, AI, domain and certificates,
  secrets settings, in the new layout and words.
- **Files:** `ui/src/screens/{Nodes,Platform,PlatformBackup,Notifications,AISettings,HTTPSSettings,SecretsSettings}.tsx`.
- **Verify:** no feature of T001's list missing; the warnings of spec item 39 are
  there; the console checks.
- **Done as** (2026-12-27): *Nodes* has four tabs (Machines, If one fails,
  Invitations, Plans); a machine has its own menu, with the app files it holds
  on a page of their own, new. *Packages* go by what they do, installed ones
  first, one cost line each, the rest under "About". `/platform` is now
  Settings, Platform, and lists the platform's services, which it never did
  though Home sent people there; its list of Projects and environments is gone
  (each Project's overview has it), and so is its backup line (Backup has it).
  *Backup* says first whether Serendip can come back, and puts the recovery kit
  first until it's saved. *Settings*: channels in a table, forms in a shared
  `DialogForm`. The words of about 30 long texts were cut; every warning of
  spec item 39 is still there, shorter. Looked at with example answers from a
  file for what the dev store has none of (a second machine, a plan).
  `pages.mjs --keys` now checks use by keyboard alone: 14 pages, nothing out of
  reach. T015 had left three errors outside any test, so the suite ended with a
  failure although every test passed: its stand-in server gave a list for one
  secret, volume or backup. Fixed here.

### T017: The setup wizard and sign-in [P]

- **Do:** the new look and words; the steps and what they send don't change.
- **Files:** `ui/src/screens/{Setup,SetupFinish,SignIn,HTTPSForm}.tsx`.
- **Verify:** the wizard's existing tests pass on the same requests; a full install
  through the wizard on an empty kind cluster; the console checks.

**Done as** (2026-12-27): the wizard's steps are one numbered line (a phone
names the current one); a done step leads back to it. A service with one
possible provider is a line, not a question; what this machine can't run is
folded away with its reason. `components/Choice.tsx` is the card for a real
choice, `lib/packages.ts` the plain names of services and packages, now also
used by Packages and Platform. Same requests as before.
- **Live:** a full install through the wizard on an empty kind cluster, 225 s
  in all, about 2.5 minutes of it installing (`testdata/t017-live.txt`,
  `t017-live.py`, `t017-walk.mjs`): sign-in, currency, backup skipped with the
  second click, Finish. The setup code stops working; neither it nor the
  password is in a page, an address or the log. Not done live: a restore, whose
  requests didn't change.
- The walk's one failure was its own: on a time field's last stop Chrome draws
  the ring around the clock button, not the field. The check knows that now;
  the install wasn't run again for it.
- **Found by it, fixed:** a new install's Home said the AI service "isn't
  ready" though nobody set one up. It's now "Not set up" and needs nobody. The
  progress table's details are sentences.

### T018: The words, and a first look for the user

- **Do:** `check-copy.mjs` and its exceptions; go through T001's passages until
  each is cut, moved or excepted; compare every screen with T001's features; a
  scripted click-through of the Must journeys.
- **Files:** `ui/scripts/check-copy.mjs`, `ui/copy-exceptions.json`, screens.
- **Verify:** the check fails on a planted long passage and passes on the console;
  no feature is unaccounted for (criteria 26 and 27); each place in criterion 23 is
  three clicks from Home at most; the click-through passes on the dev `serendipd`
  with a real cluster. **Then the user tries it; their changes come before
  T019's console work.**

**Done as** (2026-12-27; the user finished their try the same day):
- **Words:** no text of 20 words or more is left, so `copy-exceptions.json` is
  empty. The check reads the source, counts the longer side of an either/or and
  skips what's folded away; it failed on planted texts and runs in `pnpm test`
  and `pnpm build`. One long text still shows: a template's own description,
  which comes with the template.
- **Features (criterion 27):** `t001-inventory.mjs` before and after: all of the
  old console's API calls are still made (3 of 156 are written differently, the
  same requests), and every field is there, 25 under plainer names.
- **The walk:** `testdata/t018-journeys.mjs`, by clicks alone on the dev
  `serendipd` and cluster, desktop (dark) and phone: J1, J2, J3 and J5 to J10
  pass (`t018-journeys.txt`). First app: 3 clicks and 17 s from Home, image
  already on the machine. No alert was firing, so J3 starts at a resolved one.
  Not walked: J4 (T022) and setting a secret's value in J5 (T034).
- **Three clicks (criterion 23):** all five places, at desktop width; on a phone
  opening the menu is one tap more.
- **All 59 pages at 390 px:** none scrolls sideways or throws an error; data in
  6 ms at the median and 315 ms at p95, on the dev machine (the L480 is T038).
- **Found and fixed:** on a phone, tapping the menu entry of the page you're on
  left the menu open; who has access to an application took four clicks; a
  delete's list said "component" and didn't mention the access that goes; the
  first deploy's progress line broke in two on a phone; AI settings gave its
  reason twice, in the API's words.

**From the user's try:**
- 2026-12-27: a link to a folder on GitHub, pasted as the repository, was saved
  as it was, and the build failed with "exit code 128". The form now splits such
  a link into repository, branch and folder and says what it builds (GitHub,
  GitLab, Bitbucket, Gitea; a stored one opens split). A failed build says in
  words whether the code couldn't be fetched or the image couldn't be built. The
  API still takes such a link as it is.

- 2026-12-27: `test` was linked to development but nothing ran there, and nothing said
  that promoting is a step of its own. Settings says so now, and "Not deployed" on the
  board leads to the page with the Promote button.
- The user expected any environment to take an app from any other. Without an order the
  API always allowed it, but the console then offered no Promote. Now it does, and
  Settings has the choice: "In an order" or "Between any environments". The order stays
  what a new environment gets.
- An nginx app got port 8080, the form's guess, and didn't answer. The port is empty now
  unless the image is a known one (`ui/src/lib/imagePorts.ts`: nginx 80).
- Why choose an application? It's under Advanced now; a new app goes in the first one.
- Found while trying this: the dev cluster is full (94% of its processor reserved), and a
  third copy of an app said "Starting" for ever. The app's page now says there's no room.
  The slow address noted under T035 is something else: that app had room and was running.
- "Why would I need an app inside an app": one flat list of apps now (item 49). "Now I
  have an app in test, how do I take it to production": its order led there only from
  development, where it didn't run. The page says so, with "Deploy to development" and
  "Change the order".
- The addresses say names (item 50, `ui/src/lib/names.ts`). An old link with IDs opens,
  and turns into the named one.
- Widening a narrow window with the menu open left the page squeezed into the menu's
  column. Fixed, and the menu is 280 px at most. Looked at on 390, 680, 916 and 1100 px.
- The try ended with promoting, Ctrl+K and Costs. With one shared expense and no price for
  the machine, Costs showed only "Shared costs" and left the apps out without a word. It
  says so now, and leads an owner to entering the machine's cost.

## Part G: An address for each app

### T040: Each app at an address of its own

Added 2026-12-27, before T019 (spec item 47, criterion 34; plan decision 21).

- **Do:** the names and who has them (migration 0022); the route beside the
  platform's; the address shown on the app's page.
- **Files:** `core/reconcile/address.go`, `core/store/sqlite/addresses.go`,
  `providers/application/openchoreo/address.go`, `ui/src/screens/app/Overview.tsx`,
  `docs/architecture/`.
- **Verify:** criterion 34 on the dev cluster, and its HTTPS part on the L480
  (with T038: the dev cluster has no domain); all Go and console tests; a second
  pass writes nothing.

**Done as** (2026-12-27; its HTTPS check on the L480 passed in T038):
- **The user's sample,** built from their folder link, opens at
  `web-development.localhost:30080` and shows its page: its script and stylesheet
  answer 200 (404 before). First app to a working page: 28 s, image already there.
- **The same name twice:** a second `web` in another Project got
  `web-development-<project>`. Deleting both removed their routes and freed the
  names.
- **Apps already running:** all five had a new address within 36 s of the restart,
  with no new version, and answered as before at both the new and the old one.
- **`contract-guardian`** found three problems, fixed with tests: a problem with the
  new route hid the address that worked; renaming a port changed the address; a
  deleted app's name was free before the app had stopped.
- The app's page shows the address itself instead of "Open app".
- **The form changed the same day, at the user's request:**
  `<environment>-<app>-<project>`, before it was released anywhere. The dev server's
  five apps got their new address after a restart, and the user's answers 200 there.

**Found in the user's try** (2026-12-27): with one environment an app had no Promote,
and nothing said why. Promote now offers to add another environment, and a Project's
*More* menu does too. Walked by clicks: add production, promote, both run. What a
person makes shows in the frame at once (0.3 s; it took up to a minute).

**Found next** (2026-12-27): the user added `test` with the old form's "Nothing yet",
and saw no way to promote to it, nor any rollback.
- An environment outside the order says so on the app's page and links to Settings.
- With several environments next, each gets its Promote button; only the first did, and
  none once that one was up to date. *More* says "It already runs this version."
- *Roll back* (spec 020) is in *More* on the app's page too, not only once a version has
  failed. With nothing to go back to, it says so instead of being absent.

### T041: The right port, or a plain word about it

Added 2026-12-27, before T019 (spec item 48, criterion 35; plan decision 22).

- **Do:** the port from the image; "Nothing answers on port N"; an Application named
  like its Project left out of the path (item 31).
- **Files:** `core/resource/app.go`, `core/reconcile/`, `providers/build/openchoreo/`,
  `providers/application/openchoreo/answer.go`, `providers/kubernetes/client.go`,
  `ui/src/screens/NewApp.tsx`, `ui/src/screens/app/`, `ui/src/components/Shell.tsx`.
- **Verify:** criterion 35 on the dev cluster; all Go and console tests; with T038,
  that the API server reaches pods on the L480 (Cilium).

**Done as** (2026-12-27; on the L480 in T038, which had to teach it how K3s words a refusal):
- **The user's sample with its port left empty:** the build read 80 from the image, and
  the page opened with its script and stylesheet. 311 s from the form, nearly all of it
  the build.
- **An app on a wrong port** ran after 15 s and said "Nothing answers on port 8080" 30 s
  later, on its page and the board. It wrote nothing more in 40 s. Changing the port to
  80 cleared it in about 40 s, and so did closing the port.
- **The user's own app,** still on 8080, says so too. No working app was flagged.
- **`contract-guardian`** blocked the first version, then passed: the warning stayed
  after the port was closed; a pinned release was asked on the Component's newer port;
  "can't tell" counted as an answer; several slow ports could hold the reconciler. All
  fixed with tests, and its two later points too.
- **Found on the way:** the form said a port could be left empty when nothing connects,
  but the platform can't run an app without one. It asks for it now.

**Then, from the user's try** (2026-12-27: "why do we have to change the port … it
deploys then fails"):
- **The form reads the port from the image** (`core/imageinfo`,
  `GET /v1/projects/{id}/imagePorts`), signed in to nothing. An image it can't read gets
  the usual port of a well-known one, or an empty field that says why.
- **"Use port 80"** on the "Nothing answers" message, where saving also deploys. A
  promoted version keeps its port, so there it's still a link.
- **What a typed image name can reach** is limited: RP-348.
- **On the dev server:** Docker Hub, GitHub's and Quay's registries answered in 0.8 to 3 s;
  the form filled in 80 for `traefik/whoami`, which then answered 17 s after "Create and
  deploy"; an app on 8080 answered 13 s after "Use port 80".
- **`contract-guardian`** blocked the first version: a machine's public address could be
  connected to, and the button could say "Changed" when nothing was. Fixed with tests, and
  its four smaller points too.

### T042: Names in the cluster a person can read

Added 2026-12-27, before T019 (spec item 51, criterion 36; plan decision 23).

- **Do:** a stored name for each new Application, Component and Environment, used
  wherever the platform's objects are made, read or deleted.
- **Files:** `core/store/sqlite/platformnames.go` and migration 0023,
  `providers/application/openchoreo/names.go`, `providers/observability/openchoreo/`,
  `cmd/serendipd/wiring.go`.
- **Verify:** criterion 36 on the dev cluster; all Go tests.

**Built** (2026-12-27):
- **On the dev cluster,** a throwaway app in development and production ran as
  `whomami-12d7-development-6b2e-…` and `whomami-12d7-production-08c9-…`, answered at
  both addresses after 15 s, and its page found its pods and logs. Deleting it left
  nothing after 12 s.
- **Its costs** showed under its name once the hour's first samples were in, 11 minutes on.
- **Nothing that ran before changed:** 69 objects and pods, compared by UID, generation
  and restarts before and after the upgrade.
- **`contract-guardian`** passed it with six small points. Fixed: a name stored by a
  write that looked failed is found again; a test that old apps keep their names through
  the migration; the cost benchmark. The rest is in RP-346.
- The app comes before the environment in a pod's name, the other way round from the web
  address (plan decision 23).

### T043: Production stands out

Added 2026-12-27, before T019 (spec item 52; plan decision 24).

- **Do:** `spec.production` on the Environment; its name set apart on the board, an app's
  page, Settings and in the switch; the choice in New project, Add and Edit environment.
- **Files:** `core/resource/orgtree.go`, `core/delivery/metrics.go`,
  `api/project_overview.go`, `ui/src/components/Small.tsx`, `ui/src/screens/project/`.
- **Verify:** all Go and console tests; on the dev server, a marked environment stands out
  in light and dark, and nothing in it restarts.

**Built** (2026-12-27):
- **On the dev server,** a new project from the form had `production` marked and
  `development` not. It stood out on the board, the app's page, Settings and in the
  switch, in light and dark. Unticking it in *Edit* took the label away, and the app's
  pods in both environments stayed the same ones.
- *Rename* is *Edit* now, with the name and the mark.
- **`contract-guardian`** passed it. Its two points are fixed: the delivery note gave a
  reason that could be false, and this spec promised an untick in *New project*.
- **Environments made before this aren't marked,** also ones called production.

### T044: The order, dragged

Added 2026-12-27, before T019 (spec item 53; plan decision 25).

- **Do:** the environments as a list dragged into order, in Settings and in a dialog from an
  app's page; one Promote button with a menu.
- **Files:** `ui/src/components/OrderList.tsx`, `ui/src/lib/promotion.ts`,
  `ui/src/screens/project/Order.tsx`, `ui/src/screens/app/Releases.tsx`.
- **Verify:** all console tests; on the dev server, a real mouse drag takes an app that runs
  only in `test` to production.

**Built** (2026-12-27):
- **On the dev server,** a throwaway app that ran only in `test`: *Change the order* on its
  production page, `test` dragged above `production` (its field changed to `test` while
  held), saved, promoted, and running in production 15 s later. Settings showed the order.
- **Every move of four orders** (a row, a fork, a fork after the first, a join) gives one
  the server accepts: a test tries them all.
- **With no order yet,** *In an order* suggests one, production last.
- *Nowhere, deploy to it directly* is gone from the list: the first stop says "New versions
  start here".

### T045: The Logs page

Added 2026-12-27, before T019 (spec item 54; plan decision 26).

- **Do:** the accepted mockup on real data: one list with lines, builds, deploys and stops;
  live; text, level, source and time; bars that narrow it; a line's own link; the lines
  around it; *Why did it fail?*, answered by Serendip first and by AI on request.
- **Files:** `ui/src/screens/app/Logs.tsx`, `ui/src/lib/logs.ts`,
  `ui/src/components/LogView.tsx`.
- **Verify:** all console tests; on the dev server, a throwaway app that logs, then fails:
  its lines, its failure and the answer are found, a copied link opens the same line, and
  the page stays quick with 2,000 lines, in light and dark and on a phone.

**Built** (2026-12-27):
- **On the dev server,** a throwaway nginx app, then a version that stops at once. Live
  lines, search, a line's link and the lines around it work. *Why did it fail?* quoted the
  failing version's own error, and that line opened from the answer. The page had it right in
  light, dark and at 390 px, with no sideways scroll.
- **With 2,500 lines** the page showed them 1.5 s after it opened, a typed letter took
  5 ms, and 21 rows were in the page.
- **A link into a busy time** opened nothing at first: more lines followed than are read at
  once. It now ends the time just after the line and reads on, up to 12,000 lines.
- **An instance's errors are quoted only when it's the one failing,** not an older version's.
- *What the platform runs* (objects and events) moved to the app's Overview.
- **Asking AI wasn't tried live,** as it opens a real incident and uses the person's AI
  account: tests check that nothing is sent before *Ask AI*, and what is sent after.
- *Roll back* in the answer is the same dialog as on Deployments; it wasn't pressed live.

### T046: Settings, renaming, and one order

Added 2026-12-27, before T019 (spec item 55; plan decision 27).

- **Do:** rename a Project, a group and an app in their Settings; Access control,
  Configuration, Secrets and Volumes as its tabs; delete only there; three dots for "More";
  one order of environments on every page.
- **Files:** `core/resource/deployment.go`, `ui/src/components/Settings.tsx`,
  `ui/src/screens/app/Settings.tsx`, `ui/src/screens/project/`, `ui/src/lib/menus.ts`,
  `ui/src/lib/pipeline.ts`, `ui/src/lib/promotion.ts`.
- **Verify:** all core, API and console tests; on the dev server, the board and Settings of a
  project whose order is stored from the middle say the same, and an app and its project are
  renamed while it runs: same pod, same release, same web address.

**Built** (2026-12-27):
- **The user's own project** showed `development production test` on its board and
  `test development production` in Settings. Both say the second now, without a change to it.
- **Renamed live:** a throwaway app and its project. Same pod, release and address, which
  answered. The page's address and the path above it followed.

### T047: The wrong folder

Added 2026-12-27, before T019 (spec item 56; plan decision 28).

- **Do:** when there's no Dockerfile where a build looked, say so, and offer the
  repository's folders that have one.
- **Files:** `providers/build/openchoreo/workflow.go`, `ui/src/screens/app/Builds.tsx`.
- **Verify:** provider and console tests; on the dev server, an app made from a repository
  with many apps and no folder fails, offers them, and builds the one picked.

**Built** (2026-12-27):
- **Live,** with the user's repository and no folder: "There's no Dockerfile in the
  repository's top folder.", 26 folders offered, and `webapp-react-nginx` built.
- **From the review,** before the commit: folders the API would refuse were offered, a
  Dockerfile setting with a path gave the wrong ones, and a line break in a folder's
  name could fake one. A test runs the script itself now, on Linux.

### T048: Builds like Netlify's

Added 2026-12-27, before T019 (spec item 57; plan decision 29).

- **Do:** a build's log in stages with one button for all of it; a list that says where each
  build went; a changed repository clears the old one's folder; no Dockerfile anywhere is said.
- **Files:** `providers/build/openchoreo/workflow.go`,
  `ui/src/screens/app/{Builds,Form}.tsx`, `ui/src/screens/app/buildStages.ts`,
  `ui/src/lib/componentForm.ts`.
- **Verify:** provider and console tests; the user's own builds on the dev server show their
  stages and environments; there, a new build shows all four stages live, and the user's
  repository without a folder says it has no Dockerfile.

**Built** (2026-12-27):
- **From the review,** before the commit: a build's last lines could be missed as it ended, a cut
  list of deploys was read as "no deploy", and a failed deploy looked like one that arrived.
- **Live** (`testdata/t048-builds.mjs`, a Project of its own, deleted after): a sample went
  through its four stages, deployed after 81 s; the user's repository without a folder said
  "This repository has no Dockerfile, so it can't be built yet."
- **Seen** with the user's two builds, at 1366 and 390 px, light and dark.

### T049: A plain website

Added 2026-12-27, before T019 (spec item 58; plan decision 30).

- **Do:** an app from a folder of web pages, without a Dockerfile; offered by a build that
  found none.
- **Files:** `core/resource/build.go`, `providers/build/openchoreo/{workflow,builds}.go`,
  `ui/src/lib/componentForm.ts`, `ui/src/screens/NewApp.tsx`,
  `ui/src/screens/app/{Form,Builds,Configuration}.tsx`.
- **Verify:** core, provider and console tests; on the dev server, the user's repository runs as
  a plain website, its address opens `home.html` with its styles, and another home page rolls out.

**Built** (2026-12-27):
- **Outside the cluster,** the script ran in the real build image on the user's repository: 135
  files; its pages, styles and pictures opened, `.git` was refused.
- **Live** (`testdata/t049-website.mjs`, a Project of its own, deleted after): the user's
  repository failed without a Dockerfile, was built from that page's offer, and opened at its
  address with `home.html` and its styles; `/.git/config` was a 404. Another home page of the
  same commit made another image, and was served 10 s after its build.

## Part A: Activity

### T019: Activity: what each audit row records

- **Do:** migration 0024 and `writeAudit` (plan decisions 6 and 7); the background
  fill of old rows.
- **Files:** `core/audit/`, `core/store/sqlite/`.
- **Verify:** store tests for each writer the code reading listed; a copy of the dev
  store migrates, fills and gives the same counts; stopping the fill halfway and
  starting again loses nothing.

**Done as** (2026-12-27):
- **Every writer** (creates, updates, deletes and their cascades, refusals, approvals,
  retention, settings, credentials, notes of outside changes) is one test: what each row
  says, and where it belongs. The same rows, made to look old, are filled in with a stop
  after each round and come out identical.
- **A copy of the dev store** (33,498 rows, 47 days): migrated in 0.09 s; the fill was stopped
  partway and went on; counts, sizes and times per kind are unchanged. A batch of 500
  held the store for about 90 ms at most, with 200 ms of rest between.
- **Two changes to plan decision 7,** noted there: every entry also links to `/`, and a link
  says whether the write was Serendip's own.
- **No "done" mark:** a row without a verb is one to fill, so rows an older Serendip writes
  after a step back are filled in too.
- **About 4.8 links per entry,** some 0.5 KB. What that costs a write is T021's to measure.
- **An API key can't be called** `serendipd`, `system:…` or `node:…` any more (skipped at
  startup, with a warning): it would pass as Serendip's own, which Activity hides by default.
- **From the review,** before the commit: deletes a person had approved were hidden as
  Serendip's own; a refused approval request could name one resource's kind with another's ID,
  as could a refusal on a nested route while paused; a delete refused by a pause was an "action".
- Conversations with AI get no links, so no page can show them (decision 8).

### T020: Activity: the reading API, CLI and MCP

- **Do:** the reader on its own connection, the allow-list, who may see what, the
  API, CLI and MCP (plan decisions 8 and 9).
- **Files:** `core/audit/`, `core/store/`, `api/activity_handler.go`,
  `api/catalog/`, `docs/cli-and-mcp.md`.
- **Verify:** tests for criteria 1–4; a test that fails when a kind has no
  allow-list; planted secrets of every raw kind (webhook address, variable, join
  hash) appear in no answer; the dev store's whole activity is searched for its
  known secrets (criterion 5).

**Done as** (2026-12-27):
- **The allow-list** is `core/audit/shown.go`, one line per kind. Tests read the kinds from
  `core/resource`, so a new one without a line fails, and so does a path that isn't in its kind.
- **Criteria 1 to 4** are `api/activity_test.go`; each filter, alone and with every other,
  at three page sizes and with entries arriving, is `core/store/sqlite/activity_test.go`.
- **Criterion 5:** 21 planted rows, written as an older Serendip left them, show their secret
  in no answer. A copy of the dev store was read whole as an Owner: 33,430 entries, none
  with any of its 71 known sensitive values or anything shaped like a token
  (`TestActivity_StoreCopy`, run by hand with `SERENDIP_ACTIVITY_STORE`).
- **Found on the way:** a client can choose an Application's ID, so taking a deleted one's
  would have shown its old entries; they're decided at their recorded owner instead.
- **The Incident timeline** uses the same field code: fields have full names there now
  (`source.branch`), and variables and labels show no values.
- **From the review,** before the commit: an unreadable entry and a missing one answered 404 in
  different words; `next` held the position of an entry the caller may not read (sealed now);
  `cause` named Investigations and chat messages; hidden references could be counted.
- What a page may miss or cut short is RP-352; the texts people write are RP-353.

### T021: Activity: a million entries [P]

- **Do:** a benchmark that fills a store and times every filter's first page while
  writes run; the index choice of plan decision 7.
- **Files:** `cmd/bench-edge1/`, `testdata/t021-*`.
- **Verify:** on the L480, p95 under 500 ms for each filter, and write p95 no more
  than 10% slower than before migration 0024. Otherwise the fallback, measured
  again.

**Done as** (2026-12-27; `testdata/t021-l480.txt`):
- **The tool** is `cmd/bench-activity`, not part of `bench-edge1`, which measures clusters: it has to
  build at the commit before migration 0024 too. Its rows follow the dev store's kinds, sizes and actors.
- **Pages:** 48 cases (each filter, with Serendip's own and without, three callers), p95 under 300 ms,
  with writes going on. As it was, 11 took over 500 ms, up to 46 s: a filter by kind made SQLite
  read every entry of that kind. Filters now never choose the index.
- **No index was added:** a page also ends after about 250 ms, with a `next`. A filter that matches
  nothing in what it looked at answers empty, so a client must go on (RP-352).
- **Writes:** 18% slower at p95, so the fallback was needed, and with one link left still about 15%.
  As built, Serendip's status writes have no link, and their resource's page reads them from the
  log: 6.0% slower (21.5 against 20.3 ms, 3,600 each, in short alternating runs).
- **Measured on a store made to match:** its links were cut to the new rule by a script. The 16.5
  minutes the upgrade's fill took are with the old one.

### T022: Secret value reads leave an entry [P]

- **Do:** plan decision 9's last-but-one point.
- **Files:** `api/secret_handler.go`.
- **Verify:** a read leaves one entry without the value; with the store refusing
  writes, the answer is 503 and holds no value.

**Done as** (2026-12-27):
- **The entry** (`sqlite.RecordRead`, verb `read`) says who, which Secret, when, through what and
  by which role. It's written after the value is fetched and before the answer, and the Secret's
  version doesn't move. It's on the Secret's page and those above it; a Reader there sees it.
- **`TestActivity_SecretValueRead`:** one read, one entry, no value in it; the log refusing the row
  gives 503 without the value; a refused read or a missing Secret leaves nothing.
- **Not recorded:** Serendip's own uses of a value (RP-100) and reading logs (RP-031, half closed).
  A recovery kit stays recorded on the backup policy, not on the three Secrets it prints.

### T023: Activity in the console

- **Do:** the page at `/`, in every menu, with the side panel, filters, the switch
  for Serendip's own, people round and agents square; the "last change" on an app's
  overview. The switch says that Serendip's status updates are only on their own
  resource's page (T021), and a short page with a `next` goes on by itself.
- **Files:** `ui/src/screens/Activity.tsx`.
- **Verify:** J4's checks as tests; the console checks.

**Done as** (2026-12-27):
- **The page** (`screens/Activity.tsx`) is at `/activity` and in the menu of a Project, a group, an app,
  a Secret and a machine. An entry opens beside the list (`?item=`) or at `/activity/{id}`.
- **In words** (`lib/activity.ts`): "Deployed app web", "Tried to give access"; under it the environment
  or what changed. IDs are names where the page knows them. A decision it doesn't know is only in
  "Technical details", as the API gives it.
- **"Only this"** in an entry asks for that resource's own page (`?about=`), which is where Serendip's
  status updates are, a Deployment's too; with the switch on, the page says so.
- **From the user's try:** a changed promotion order is said as one ("development → staging →
  production"), and a port, file or volume once, not once for each of its fields. When only some steps
  differ, the API doesn't give the rest, so each says what it leads to now.
- **Short pages** (`hooks/useActivity.ts`): it goes on by itself, 40 in a row at most, then asks. New
  entries come on top every 15 s; when there could be a gap, the list starts again.
- **An app's overview** says "Last change: …, by …" with a link to the entry, for all its environments.
- **It covers all environments,** and says so when one is chosen.
- **J4's checks** are `screens/activity.test.tsx`; what one may read is the server's (T020's tests). Looked
  at with a copy of the dev store behind the new API, light, dark, at 390 px and by keyboard alone.

## Part B: only Serendip writes

### T024: Spike: who writes the platform's objects

- **Do:** on `serendip-t035`: the policies by hand in "warn and record"; the
  platform's whole life (criterion 8's list) with the API server's audit log on;
  list every user that writes the platform's objects. Then enforce, and repeat.
  Sign a client certificate through a CSR on kind and on K3s, check its lifetime,
  and that a node restart keeps both.
- **Files:** `testdata/t024-*`, `plan.md` (decisions 10 and 11).
- **Verify:** testdata lists each writer with an example, a full run with nothing
  wrongly refused, and a refused `kubectl edit`, `create`, `delete` and namespace
  deletion. If a needed writer can't be named safely, stop and report.

**Done as** (2026-12-28, on `serendip-t035` and, for the restore, `serendip-t035r`; both deleted).
Every writer can be named; the lists are in plan decision 10. `testdata/t024-life.py` drives the
platform's life through Serendip's API, `t024-policies.sh` and `t024-identity.sh` are the policies
and the certificate by hand, `t024-writers-*.txt` are the audit log's answers, with examples.
- **Report only:** install, deploy, new version, promote, roll back, build, the builds, secret-files,
  observability and tracing packages installed and removed, domain changed and back, platform
  backup, deletes.
- **Enforcing, the same again,** plus the platform chart's upgrade, a restart of the node with
  Serendip stopped (the app answered 127 s after it), and a restore onto a new cluster that
  enforced before anything was installed. The only refusals were this check's own `kubectl`.
- **Refused to the cluster's administrator,** with Serendip running and stopped
  (`t024-refused.txt`): `edit`, `patch` (a status too), `create`, `delete`, `delete --all`, the
  platform's and an app's Namespace, a CRD, and the network policy. Reading, other Namespaces and
  `--as serendip:control-plane` work.
- **Failures in `t024-log.txt`** are the script's, each fixed and run again: an invalid object, two
  vaults under one prefix, a count that took in the Gateway API's own binding, and requests before
  sign-in was ready.
- **Not covered:** *restart* in criterion 8, since Serendip has no Restart yet: a configuration
  change stood in for it. The life ran on kind only; K3s had the certificate, and the policies
  compiled there. Criterion 9 on the L480 covers the rest.

### T025: Serendip's own identity

- **Do:** `serendipd cluster-identity ensure`, renewal and the swap without a
  restart; field manager and user agent on every request.
- **Files:** `core/compute/`, `providers/kubernetes/`, `cmd/serendipd/`.
- **Verify:** tests with a short-lived certificate renewed under load without a
  failed request; every write on kind carries `serendip` in `managedFields`; the
  file is 0600 and never holds the admin credential.

**Done as** (2026-12-28, on `serendip-t035`; `testdata/t025-identity.txt`):
- **`serendipd cluster-identity ensure --admin-kubeconfig … --kubeconfig … [--owner …]`**
  (`cmd/serendipd/clusteridentity.go`, `providers/kubernetes/clusteridentity.go`). It keeps a good
  certificate, and starts Serendip with one that hasn't ended when the cluster is down or signs no
  other. `docs/architecture/provider-model.md`, "Who Serendip is in the cluster", has the rules.
- **Renewal** is `KeepClusterIdentity` in `core/reconcile` (there's no `core/compute`: the Compute
  capability's interfaces are there). It uses new connections for new requests, because the API
  server checks a certificate's dates on every request.
- **Under load:** a test keeps 8 callers going over several four-second certificates, and none is
  refused. On kind a ten-minute certificate was renewed during an app's life, which went
  on after the old one had ended.
- **Added from the review:** an Activity entry for each certificate (`ClusterCredential`), a minute's
  limit on a renewal, and root without `--owner` leaves the file its owner.
- **Not `serendip` in `managedFields`:** what Helm writes for Serendip says `helm`. The user is
  Serendip's all the same; decision 13's report must count it (T028).
- **Not wired into an install yet:** the service, `dev-up.ps1` and restore still copy the
  administrator's kubeconfig until T026, and `serendipd` says so in its log.
- **Accepted:** RP-355 (the certificate can't be revoked).

### T026: Install, upgrade, restore and dev use Serendip's identity

- **Do:** the service unit, install script, `dev-up.ps1`, restore; the check before
  going back to an older version.
- **Files:** `install/*`, `scripts/dev-up.ps1`, `cmd/serendipd/restore*.go`,
  `docs/architecture/operations.md`.
- **Verify:** a fresh install, an upgrade from `main`'s build and a restore, each on
  a throwaway cluster, end with Serendip under its own name (criterion 13).

**Done as** (2026-12-28; `testdata/t026-log.txt`, by `t026-bed.sh` and `t026-live.py`): each machine was a
systemd container with `install.sh`'s own K3s, deleted after.
- **A fresh install,** waiting for setup and after it, has Serendip under its own name; a restart keeps the certificate.
- **An upgrade from `main`'s build** (`ca62bc3`) by the steps in `operations.md`, "Moving an install to another
  release": its app stays Ready and gets a new version. Going back by the same steps works too.
- **Both restores,** through the setup API that the wizard uses and with `serendipd restore`, resume with the
  app Ready and Serendip under its own name.
- **With K3s down** a start takes about a minute, then goes on with the certificate there is. With none yet it
  fails, and systemd tries again until K3s is back.
- **`dev-up.ps1`** on `serendip-t035`, its node stopped: made `serendip.kubeconfig` in the state folder and
  started with it; run again with `-NoBuild`, it kept it. It no longer stops at its first look at a starting node.
- **Not walked:** the wizard's pages for the restore; the API they call was used.
- **The check before going back is in the notes, not the script:** the script that would run is
  the older release's, which can't know it (it refuses to run over another release anyway).
- **Also:** `serendipd` refuses a command it doesn't know; before, it started the server.
- **For T028:** objects from before the upgrade still name `Go-http-client` as a field manager. That was Serendip.
- **For T038:** the L480's `~/.kube/config` is a copy of `serendipd`'s; make it one of K3s's own first, or a
  person's `kubectl` there is Serendip in the cluster's eyes.

### T027: The protection setting

- **Do:** plan decisions 10 and 12: migration 0025, the reconciler, the provider's
  policies, API, CLI, MCP (read), permissions.
- **Files:** `core/{application,resource,reconcile,policy,store}/`,
  `providers/application/openchoreo/protection.go`, `api/protection_handler.go`,
  `api/catalog/`.
- **Verify:** criteria 7, 8, 9 and 10 on `serendip-t035`; it isn't applied while
  Serendip runs under another name; `contract-guardian` and `/security-review`.

**Done as** (2026-12-28, on `serendip-t035`; `testdata/t027-log.txt`, by `t027-live.py`):
- **`GET` and `PUT /v1/platform/protection`**, `serendip protection show|set --mode enforce|report`, and
  `protection_show` for an assistant. Changing it is an Owner's at `/`, never an agent's or an assistant's.
- **The setting** is migration 0025's one row. A store whose setup went past waiting, or from before setup was
  recorded, starts in report.
- **The policies** are T024's, from `providers/application/openchoreo/protection.go`. What somebody
  loosened or removed is put back within a pass (30 s), and Activity has the gap and its end.
- **Enforcing from before the platform was installed:** install, deploy, new version, promote, roll back, build, two
  packages installed and removed, domain changed and back, a node restart, and deletes. An administrator's `kubectl`
  was refused all eleven changes, with Serendip stopped too (one of them tried), and the app went on answering.
- **An upgrade** from the build before this (`010571e`) starts by warning; an Owner turned enforcing on.
- **Under another name** (the administrator's kubeconfig) nothing is applied, and the status says so. Added from the
  review: a change to report is applied even then, since Serendip may be what the cluster refuses.
- **Not run again here:** the platform backup and restore, which ran under the same rules in T024; the setting's part of
  a restore (kept, its status unknown until the resume) has a unit test. *Restart* isn't in Serendip yet.
- **For T038:** criterion 9 on the L480.
- **Reviews:** `contract-guardian` (three findings: two fixed, the third is RP-356) and a security review (none).

### T028: Direct changes, and the closed API [P]

- **Do:** plan decision 13, and the condition that the network policy matches a
  pod.
- **Files:** `providers/application/openchoreo/`, `api/protection_handler.go`.
- **Verify:** on `serendip-t018` (reading only), the report names the objects found
  on 2026-12-26 (criterion 12); relabelling the API's pod on `serendip-t035` turns
  the condition false.

**Done as** (2026-12-28; `testdata/t028-t018.txt`, and `t028-log.txt` by `t028-live.py`):
- **`GET /v1/platform/protection/changes`**, `serendip protection changes`, and `protection_changes` for an
  assistant; a Reader's at `/`. One entry for an object and a tool: when, which fields (20 at most, then a count),
  and Serendip's resource, with `exists: false` when that was deleted.
- **On `serendip-t018`** it names exactly the ten objects of 2026-12-26 (nine bindings' state, one workload's
  image), read in about 0.2 s. `providers/application/openchoreo/protection_live_test.go` reads it again.
- **On `serendip-t035`** the platform's life (install, deploy, promote, roll back, a package, a build, deletes) leaves
  nothing to report. `kubectl label`, `create` and `patch` are reported until undone or written over.
- **`PlatformAPIClosed`** finds the API's pods by what they run. "Matches at least one pod" wasn't enough:
  a relabelled pod gets a replacement that matches, and stays open itself. Another policy that lets traffic in
  counts too. It names the pod.
- **Limits, said in the docs:** the record names a tool, not a person (RP-357), and the condition can't
  tell whether the cluster's network enforces its policies.
- **Review:** `contract-guardian`, five findings, all fixed.
- **For T029:** link an entry's resource only when it `exists`; an empty report isn't proof that nothing was changed.

### T029: Protection in the console, break-glass, ADR 0035

- **Do:** the page under Settings; the break-glass steps and the way back; the ADR.
- **Files:** `ui/src/screens/Protection.tsx`, `docs/architecture/operations.md`,
  `docs/decisions/0035-*.md`, risk register.
- **Verify:** both break-glass ways followed word for word on `serendip-t035`, and
  back (criterion 11); the console checks.

**Done as** (2026-12-28, on a new `serendip-t035`; `testdata/t029-log.txt`, by `t029-live.py`):
- **Settings › Protection:** what the cluster does now, the setting, Serendip's name in the cluster, the platform's
  own API, and what was changed around Serendip, each leading to its app while that exists.
- **Break-glass** is in `operations.md`. The script reads the commands from there and runs them as written: one edit
  in Serendip's name with the protection left on; then Serendip stopped, the bindings deleted, a change let through,
  and the start, after which the cluster refused again (14 s with the start).
- **The gap in the status:** nothing can show it while Serendip is stopped, and the first pass closes it, so the status
  never said `missing` here. Activity has the gap and its end. A gap that lasts (under another name) shows, as T027 saw.
- **ADR 0035;** no new risk entry: RP-354 to RP-357 cover it.
- **For T038:** on kind, `systemctl` was the script's own stop and start, and `kubectl` wasn't `sudo k3s kubectl`: follow
  the steps once on the L480.
- **Console checks:** in Chrome, light, dark and 390 px: no error, no failed or repeated request, nothing sideways, no text
  of 20 words; by keyboard, nothing wrong. All console tests pass.
- **Review:** `contract-guardian`, four findings (texts that claimed more than is checked), all fixed.

## Part C: the terminal

### T030: Spike: the terminal's two unknowns

- **Do:** `@xterm/xterm` under the console's CSP, in plan decision 16's order; what
  happens to a shell and its children when the connection closes, on kind and K3s.
- **Files:** `testdata/t030-*`, `plan.md`, ADR 0012.
- **Verify:** colours, resizing, selection and a screen reader's mode work with no
  CSP report, in Chrome and Firefox; testdata shows which processes survive. If
  neither way works, stop and ask.

**Done as** (2026-12-28; `testdata/t030-xterm.txt`, `t030-shells.txt`):
- **xterm: the first way works,** so the CSP stays as it is. `t030-page.mjs` serves xterm 6.0.0 under the CSP read from
  `api/hardening.go`; `t030-browser.mjs` drives it with a real mouse and keys, in Chrome 159 and Firefox 161 (headless in a
  container, as Firefox isn't installed here). As shipped: no colours, about 100 reports. With the stand-in document alone: RGB
  colours and the scroll bar still blocked. With two corrections to xterm as well: everything works, no report.
- **The screen reader's mode** was checked by what it gives a reader (the live region, the rows, and Chrome's
  accessibility tree), not by listening to one.
- **Shells: a closed connection isn't enough,** and kind (containerd 2.1.3) and K3s v1.36.4 (2.3.4, in a container) agree on every
  row. After an orderly close the shell and all its children keep running, with the newer protocol's end-of-input too. A cut
  connection ends the shell and what runs in front, not what it left behind. Typed end-of-input ends only a shell at its prompt.
- **What works:** a mark in the shell's environment and a second command that ends every process with it. It left nothing of
  the session, `nohup` and `setsid` included, as root and in a hardened container, on busybox and Debian. Only a process
  started with `env -i` escaped (RP-358). Plan decision 15 now says so.
- **For T031:** set the mark with `sh -c 'SERENDIP_TERMINAL=$1 exec sh ...'` (no `env` needed), sweep after every end and at the
  next start for sessions a crash left open; the script is `SWEEP` in `t030-shells.py`. **For T033:** `t030-document.mjs`,
  no `@xterm/addon-fit`, and give a page that is left `term.dispose()`, which removes its style sheets.

### T031: Terminal sessions

- **Do:** plan decisions 14 and 15 without the API: the cluster side, limits,
  repeated checks, entries, the Environment's field, the action and the role; the
  mark and the sweep that end what a session started (decision 15, T030).
- **Files:** `core/terminal/`, `core/policy/`, `core/resource/orgtree.go`,
  `providers/kubernetes/`, `providers/application/openchoreo/`.
- **Verify:** tests for each way a session ends (criterion 17) with a fake clock;
  agents, API keys, Reader and Contributor refused (criterion 15); a planted
  secret, typed and shown, is in no log or store (criterion 16).

**Done as** (2026-12-28; no routes and no wiring yet, those are T032):
- **`core/terminal`:** one check (signed in, permission, Environment, instance) opens a session and repeats every
  30 s; two unanswered checks in a row end it. Each way to end is tested with a fake clock.
- **Choices the plan left open:** idle counts typing, not output. A session nobody reads within 30 s ends, and one
  whose reader goes away ends at once, so there is no re-attaching. `terminals` is a yes or no. An Owner's API key may
  allow terminals in an Environment but not open one.
- **The record** is on the Deployment. Migration 0026 keeps only open sessions, for the next start.
- **On kind** (`terminal_live_test.go`, `TestTerminal_Live`): sizes, Ctrl+C, exit codes, an image with no shell, and the
  sweep in root and hardened busybox and hardened Debian: nothing of the session left, another's untouched, 2.4 s.
- **Found:** a child started with `su` escapes the sweep, and it can't tell (RP-358).
- **Review:** `contract-guardian`, eight findings: seven fixed, the `su` one documented.
- **For T032:** wire `terminal.NewManager`, `Recover` (after a restore's pause) and `Stop` in `serendipd`; `Caller`
  must not renew the browser session's idle time; record refusals from `Open` (`Refused`) as other refusals are;
  put overtaking input in order before `Session.Type`.
- **For T033:** xterm answers some of a program's queries by itself, through the same input as typing: leave those out
  of what counts, or a program could keep an unattended session open.

### T032: The terminal's API and CLI

- **Do:** the routes and `serendip deployments terminal`; the exclusion from MCP.
- **Files:** `api/terminal_handler.go`, `api/catalog/`, `cmd/serendip/`.
- **Verify:** tests: input in order when requests overtake each other, another
  person's session is "not found", a foreign origin or missing header is refused
  (criterion 18); from the CLI on kind: `vi`, resizing, Ctrl+C, a lost connection;
  `/security-review`.

**Done as** (2026-12-28):
- **Six routes** under `/v1/deployments/{id}/terminals` (`application-platform.md` has the table): list, open, output
  (NDJSON), input, size, close. None is an MCP tool. Input and sizes carry a number: overtaking input is put in
  order, a piece sent twice is typed once, the newest size wins.
- **CLI:** `serendip deployments terminal <id>`, and `terminals` to list the instances. The person's screen is
  prepared with `golang.org/x/sys`, which was there already, on Linux, macOS and Windows.
- **Sign-in:** a terminal never keeps a console session alive. The CLI sends its size every 20 s, so the server gets
  its renewed token and the CLI notices a sign-out.
- **In `serendipd`:** what an earlier run left is ended at the start; a stop ends open terminals first.
- **On kind** (`testdata/t032-live.py`, `t032-pty.py`, `t032-log.txt`), with the real CLI in a Linux pseudo-terminal
  and in a Windows console: sizes, Ctrl+C, `vi`, 20,000 lines, `exit`. With Serendip killed, a background process
  stayed and the next start ended it, with its entry. Nothing typed or shown was in the store or the log.
  With its network cut, the CLI said so after 72 s and the server ended the terminal as idle at 10 minutes.
  macOS is only compiled.
- **Reviews:** `/security-review` found nothing. `contract-guardian` found three weak spots with a slow server or
  identity provider, all fixed: the CLI took a provider that didn't answer for a sign-out, gave up on input a
  program wasn't reading yet, and could stop waiting before a terminal was open.
- **Accepted:** RP-359.
- **For T033:** send the size every 20 s too, and read "no last line" as a broken connection.

### T033: The terminal's page, and ADR 0036

- **Do:** the page with its sentence before connecting (and that a process with a
  cleared environment, or started as another user, stays, RP-358), the choice of instance and
  container, the reasons when it's off; the switch in the Environment's settings.
- **Files:** `ui/src/screens/app/Terminal.tsx`, `docs/decisions/0036-*.md`,
  `ui/CLAUDE.md`, build-vs-adopt.
- **Verify:** criterion 14 on kind from both; an image without a shell says so; the
  console checks.

**Done as** (2026-12-28; ADR 0036):
- **The page** (`Terminal.tsx`) says what's recorded, what a terminal can read, when it closes and what stays, then opens
  one. An instance is named by what tells it from the others. The switch is "Allow terminals in its apps" in the
  Environment's settings, an Owner's to turn on.
- **xterm 6.0.0** loads on this page only (82 KiB of its own; the first load is 110 of 176 KiB). The two corrections are
  in `ui/scripts/xterm.ts`, and a build stops when they no longer fit.
- **Answers aren't typing:** input xterm sends by itself carries `"answer": true` and doesn't renew the idle time.
- **From the review:** a passing error of the app's page no longer closes an open terminal; an image without a shell
  says so even when it ends before its reader comes (10 such wait at most); a terminal's own requests don't keep a
  console sign-in alive, typing does; another deployment can't take an open terminal's place under "All environments".
- **On kind** (`testdata/t033-live.py`, `t033-browser.mjs`, `t033-log.txt`): from the console, over HTTP and through the
  gateway over HTTPS and HTTP/2: sizes, Ctrl+C, colours, `vi`, copy and paste, 200,000 lines in 8 s, `exit`, close,
  leaving the page; no CSP report, nothing left in the pods, nothing typed in a store or log. The CLI again from Linux
  and Windows.
- **Left for T038:** the CLI over HTTPS, on the L480.
- **Seen:** `pnpm audit` names 16 advisories in build and test tools (vite, and jsdom's undici and parse5), one critical in
  vite. They were there before, and none ships (`--prod`: none). They need an update of their own.

## Part D: console gaps

### T034: Secrets and their values

- **Do:** create a Secret, set and replace a value, from its page and in place from
  an app's form; `ui/CLAUDE.md`'s rule becomes "never reads".
- **Files:** `ui/src/screens/Secrets.tsx`, `ui/src/components/NewSecret.tsx`,
  `ui/CLAUDE.md`.
- **Verify:** J5's checks as tests; no request of the console reads a value; the
  typed value is in no address, storage or shown request (criterion 20).

**Done as** (2026-12-28):
- **New secret** is on the Secrets page of a Project, a group and the platform, and in an app's form beside secret
  variables and secret files, for one environment too. There it's chosen only once its value is stored.
- **Set value, Replace value** is on a secret's page. A write replaces every key and the console can't read which there
  are, so it starts with the keys apps ask for and warns about one left out.
- **The field** takes several lines, shown as dots until asked for. It isn't a password field: those take one line and
  browsers offer to remember them. A stray space or line break at an end is pointed out, and kept.
- **Two requests:** if only the value fails, the dialog says so and trying again sends only the value.
- **Who may:** an Owner can't set values (ADR 0014). They can make a secret without one, and are told that a Secrets
  Officer sets it, with a link to Access control.
- **The same name twice** is refused by the server, for every client (RP-360, migration 0027).
- **Checked:** `newsecret.test.tsx`, and by clicks on the dev server (`testdata/t034-secrets.mjs`, `t034-log.txt`): 243
  requests recorded, none reads a value, the typed one is in the two that store it only, and the store had it exactly
  as typed. The Owner's view is in the tests only: the dev server's administrator has the role on values.

### T035: Roles, environments, defaults, credentials, template versions [P]

- **Do:** the other five rows of the spec's Problem 4.
- **Files:** `ui/src/screens/{Access,Nodes,Platform,Templates}.tsx`,
  `ui/src/screens/project/*`.
- **Verify:** each done as someone with the permission, and unavailable with its
  reason to someone without (criterion 19); the console checks.
- **Deleting an environment was built early** (2026-12-27, the user missed it in their
  try): from a Project's Settings and from *More* with that environment chosen.
  - **The server now takes it out of the promotion order** and joins the rest: with
    development, staging and production, deleting staging leaves development to
    production. Before, the order kept naming it and refused every later change;
    orders already in that state are repaired by the Project's next reconcile.
  - **Refused (409, and unavailable with the reason)** when it's the first and several
    come right after it: a person says which is next, so production never becomes the
    first by accident. A delete approved later is checked too.

**Done as** (2026-12-28):
- **Two routes were missing,** though the plan counted on existing ones: a role could be made and deleted but not
  changed, and nothing listed the actions one can grant. Added `PUT /v1/authorization/roleDefinitions/{id}` and
  `GET /v1/authorization/actions`, with `serendip access roles update` and `access actions`; kept from MCP.
- **Changing a role regrants it,** so it's checked against its assignments and delegations
  (`policy.CheckRedefine`, `docs/architecture/authorization.md`): nobody widens a role they hold or hand out.
- **Roles** (Access control, "Roles, and what each allows"): *New role* from an existing one, Change, Delete.
- **Default providers** (Packages): what each service uses and could use. Every service has one built provider today, or
  was chosen with the cluster, so *Change* is unavailable with that reason until another is registered. Changing
  records the choice only (RP-361). The server now refuses one chosen at bootstrap too.
- **Revoke credential** (a machine's *More*). The primary's is refused by the server too (409): it can't be removed and
  joined again, so it would never get another.
- **Templates:** *New template*, *Publish version* (JSON, from an example or another template), delete a version or
  the template. Built-in ones can't change, so without *New template* there was nothing to publish to.
- **Review:** `contract-guardian` found no way to escalate through the new PUT. Fixed from it: console texts that said
  more than is so, renaming a role in use without the right to assign it, a check made before the lock but not
  under it (no test: it's a race), and the two server refusals above.
- **Checked:** `consolegaps.test.tsx`, and by clicks as an Owner and as a Reader on a throwaway serendipd with no
  cluster (`testdata/t035-gaps.mjs`, `t035-log.txt`). The machine there was written into the store, not a real one.
  - **The dialog says where new versions go then,** with "another environment" for one
    the person can't see.
  - "Gets versions from" is now "Promote from", which the user found unclear. *Add
    environment* no longer offers a choice that leaves the environment unusable.
  - **`contract-guardian`** blocked it twice; all fixed with tests: the first stage was
    guessed; Enter in the dialog saved the order; the text could be untrue; old orders
    stayed stuck; two quick deletes got past the check.
  - Walked by clicks on the dev server: the order joined in 0.2 s and could be changed.
- **Renaming one** (2026-12-27, the user asked): Settings and *More*. Everything refers
  to it by ID, so nothing restarts and apps keep the web address they were given.
  Settings also shows the order as lines, "development → test → production", as it's
  changed. Choosing which apps are in an environment needed nothing new: each is
  promoted, and removed, on its own.
  - Walked by clicks: one of two apps promoted to test, the order changed, test renamed;
    the address still answered 200, on the same version.
  - A new address was ready 14 and 15 s after promoting. Once, right after a restart
    of `serendipd`, it wasn't after a minute; the cause isn't confirmed. Watch in T038.

### T036: The console coverage check [P] [A]

- **Do:** plan decision 18.
- **Files:** `api/console_coverage_test.go`, `ui/console-omissions.json`.
- **Verify:** it fails on a planted operation and passes on the rest (criterion 21).

**Done as** (2026-12-28):
- **It checks the API's own route table,** not only the operations catalogue, so a route that no command or tool has is
  checked too. The list is by route, grouped by reason.
- **It reads the console's source** and follows how a request is written (method and path, consts, path functions, the
  delete and rename dialogs). A request only shown in "Same request through the API" doesn't count as sent. Its limit:
  it sees that a request is in the code, not that a person can reach it.
- **It also fails** for an entry the console now calls, one whose route is gone, and one without a reason.
- **What's left out:** what agents and AI runners call, a secret's value, organizations, teams, sites and clusters, and
  single reads the lists already answer.
- **Three it found missing were added** (the user's yes, 2026-12-28): *Change expense*, *Rename secret* and *Edit template*,
  each in its *More* menu. Moving an expense to another machine counts from today, as the server keeps the past; a new
  monthly amount changes past months too, which the form says. A secret's new name restarts nothing: apps refer to its ID.
  Checked by clicks (`testdata/t036-changes.mjs`, `t036-log.txt`): the rename on the dev server, the others on a throwaway one.
- **Checked:** `TestConsoleCoverageCatches` plants a new route, a new method on a known path, a new word beside an ID and
  a new action on a machine; each fails with that one error.

## Part E: closing

### T037: Notes and risks [A]

- **Do:** plan decision 19; the architecture docs; the risk entries the plan names.
- **Files:** `docs/`.
- **Verify:** no note says internet exposure waits for spec 035; each risk in the
  plan has an entry or is closed; every command in the docs was run.

**Done as** (2026-12-28; `testdata/t037-log.txt`, by `t037-docs.sh`):
- **Internet exposure** waits for spec 039 in `operations.md`, ADR 0034 and RP-310.
- **Risks:** RP-257 is accepted for good; RP-031's index line says that value reads are recorded; RP-018's gap was
  closed in T028. New: RP-362, a person's own AI tool driving the CLI's terminal. The plan's other risks: locking
  itself out and impersonation (RP-354, ADR 0035), slower writes (RP-351), what outlives a terminal (RP-358), the
  certificate (RP-355). The two about the console's rebuild are checked by T018 and T039, not kept as entries.
- **The architecture docs** name the console's pages as they are now: no "Observability", "Deploy" or "Builds" tab.
- **Commands:** the CLI's ran on a throwaway `serendipd` without a cluster. Changing a role and revoking a machine's
  credential ran only as `--help` there; T035 did both for real, through the console. Break-glass, the direct changes,
  the move to another release and terminals ran on kind in T026, T028, T029 and T032; T038 repeats them on the L480.

### T038: Live check on the L480

- **Do:** upgrade it to this build; criteria 6, 7–9, 14, 28, 32 and 33 there, and
  34 over HTTPS (T040) and 35 (T041). **The user
  runs the steps that need root.**
- **Files:** `testdata/t038-*`.
- **Verify:** each criterion's evidence; memory and CPU against T001's baseline, with
  a risk entry if over 10 MiB or 1%.

**Done as** (2026-12-28; `t038-live.py` on the L480 itself, `t038-root.sh` for the user's root steps; `t038-log.txt`,
`t038-root.txt`, `t038-refused.txt`, `t038-pages.txt`, `t038-idle.txt`):
- **Upgrade** by `operations.md`'s steps, from spec 034's build: 9 s. An app from before wasn't touched, has a new
  address and answers at the old one. The protection started by warning; then an Owner turned enforcing on.
- **Criterion 7:** 11 kinds of direct change refused, reading works. **8:** the app's life, a build, a package removed
  and installed, the domain changed and back (the same authority), a platform backup. Then **the machine was wiped,
  installed again and restored** through the setup API: 7 min 37 s to the resume, the apps back at the same addresses,
  the authority, domain, password and protection as they were. The app built from source took 6 min more to be built again.
  The observability package took 79 minutes to come back, some of it during a power cut that took the network down.
- **Criterion 9:** with Serendip stopped, refused, and the apps answered; after a restart of the machine the apps
  answered in 74 s and everything installed was ready in about 2.5 minutes. **11:** break-glass (b) and the way back.
- **Criterion 14:** the CLI's terminal over HTTPS, signed in as a person; nothing typed is in the store or the log.
- **Criteria 34 and 35:** the React sample with its port left empty opens over HTTPS, two apps called `web` have two
  addresses, a deleted app's address is gone; a wrong port is said after 49 s and cleared 8 s after it's put right.
- **Criterion 28:** 131 page loads over HTTPS, p95 888 ms to the data (a few single ones up to 1.6 s); a click reacts in
  9 ms at p95. **6** was measured on the L480 in T021, and not again.
- **Criterion 32:** idle 46.6 MiB against T001's 46.1 (memory of its own about 20.5 against 16; the rest is the binary's
  file pages, which the kernel can take back), and 0.65% of one core against 0.5%: no risk entry needed. The old build read 35.7 MiB
  just before the upgrade, after two days up; that sample has no split, so how much of the 10.9 MiB is file pages isn't known (`t038-idle.txt`).
- **Found and fixed:** "Nothing answers on port N" never showed on K3s, whose tunnel words a refusal its own way (RP-344);
  *Protection*'s list took 3 to 4 s, now 70 ms (RP-357); `install.sh` started on a machine still booting and stopped halfway.
  After a restore a package was taken for installed, from the old cluster's record, and repaired a release at a time with
  growing waits: the restore now forgets what was applied, so it's installed whole. The last two fixes have unit tests only.
- **Not walked:** the wizard's pages for the restore (its API was used), and the terminal's page in a browser on the L480 (T033 did
  it over HTTPS on kind).

### T050: ThunderID's security update

Added 2026-12-28, before T039 (spec item 59; plan decision 31).

- **Do:** chart and image 1.0.4.
- **Files:** `providers/identity/thunderid/{values.go,VERSIONS.md}`.
- **Verify:** `testdata/t050-signin.py` before and after an upgrade on the dev cluster; the provider's tests.

**Built** (2026-12-28): on the dev cluster, upgraded by Helm with the release's own values: 15 s, and the sign-in keys, a token
and a session from before all kept working. Recovery and registration are refused, and the console and
management paths aren't served to browsers. The L480 gets it with its next build.

### T051: Light, dark, or the computer's setting

Added 2026-12-28, before T039 (spec item 60; plan decision 32).

- **Do:** the choice in a menu under the person's name, with *Sign out*; kept in the browser, without a flash on load.
- **Files:** `ui/src/components/Shell.tsx`, `ui/src/lib/theme.ts`, `ui/src/styles/components.css`, `ui/index.html`.
- **Verify:** console tests; in a real browser each choice holds after a reload and over the computer's setting; the
  terminal and the charts follow it; the contrast check.

**Built** (2026-12-28): every choice holds after a reload with no light frame first, and over the computer's setting
(`testdata/t052-signin.mjs`); the charts and the terminal's screen follow it. The terminal's screen was tried on its own:
no environment on the dev cluster allows terminals.

### T052: One sign-in page

Added 2026-12-28, before T039 (spec item 61; plan decision 33). **Starts when the user accepts `signin-mockup.html`.**

- **Do:** the theme, layout and words on ThunderID's applications, on new and existing installs; the console goes
  straight to it; Serendip's page only for a failed sign-in.
- **Files:** `providers/identity/thunderid/`, `api/console.go`, `ui/src/screens/SignIn.tsx`, `docs/architecture/identity.md`.
- **Verify:** provider and console tests; in a real browser: sign in, sign out, an ended session back to its page, a
  failed one without a loop, light and dark, 390 px, by keyboard; the CLI's sign-in still works.

**Built** (2026-12-28): `testdata/t052-signin.mjs`, 14 of 14 on the dev cluster, with the new console in front of the running
server; the CLI signs in. The design was written by the live test through `serendipd`'s own code; a start of the new
`serendipd` itself comes with the next `dev-up.ps1 -Restart -BuildUI`. An ended session is covered by the console's test.
Contract-guardian's finding (an operator's own design was written over at each start) is fixed and tested.

### T053: An app's Variables page

Added 2026-12-28, before T039 (spec item 62; plan decision 34).

- **Do:** the page as in `variables-mockup.html`; variables leave the app's and the environment's forms; the old Secrets
  address leads to it; the menu's environment says whose variables are shown.
- **Files:** `ui/src/screens/app/Variables.tsx`, `ui/src/lib/variables.ts`, the app's other forms, routes and menus.
- **Verify:** console tests; `testdata/t034-secrets.mjs` on the dev cluster (a secret and a plain variable, one
  environment's own value, no value read); axe, light and dark, 390 px.

**Built** (2026-12-28): `testdata/t034-secrets.mjs` all good on the dev cluster with the new console in front of the
running server. An open dialog took its own variable for a duplicate once the page read the list again; the tests found it.
From the user's try: plain values are dots until their eye is pressed, and the page says which saved secret a variable
uses and where saved secrets are kept.

### T054: See a saved secret, after the password again

Added 2026-12-28, before T039 (spec item 63, criterion 20 changed; plan decision 35).

- **Do:** the server's check on the console's value reads; the `serendip-confirm` application and its flow; the eye in Variables.
- **Files:** `api/confirm.go`, `api/console.go`, `core/identity`, `providers/identity/oidc`, `providers/identity/thunderid/confirm.go`,
  `cmd/serendipd/confirm.go`, `ui/src/components/SecretPeek.tsx`.
- **Verify:** Go and console tests; `contract-guardian` and a security review; the password asked for each time on the real
  ThunderID; `testdata/t034-secrets.mjs` on the dev cluster.
- **Built** (2026-12-28): as planned. The two reviews' findings, fixed: the recovery kit takes the password too; the
  flow is looked at each hour and put back if changed; another app's page can't start it; a failed try says why; an AI connection's key needs
  its value's read before it goes to another endpoint. The live run found one more: at startup two administrator sign-ins in one second made
  ThunderID refuse one, and the next try took five minutes. It now retries after 5 seconds, then less often. The retry has a unit test only.

### T055: Variables alone is enough, and Home's backup warning

Added 2026-12-28, before T039 (spec items 64 and 65; plan decision 36).

- **Do:** hide which saved secret a variable uses when it's its own; offer to delete it with the variable; say on Home that Serendip was never backed up.
- **Files:** `ui/src/screens/app/Variables.tsx`, `ui/src/components/UnusedSecret.tsx`, `ui/src/lib/attention.ts`.
- **Verify:** console tests; `testdata/t034-secrets.mjs` on the dev cluster.
- **Built** (2026-12-28): as planned; both pass. The user's try found a variable asking for the key `value` of a secret whose only key was another:
  that now means the only one, as for Serendip's own settings. With several keys the row says "Wrong key", and Fix explains. Secret files still
  need the exact key: OpenBao delivers those itself.

### T039: Reviews, the journeys, and closing

- **Do:** `go-reviewer`, `contract-guardian`, `/security-review` and an
  accessibility pass over the whole change; fix what they find; **the user walks
  the Must journeys** (criterion 31); `verification.md`; the PR.
- **Files:** `verification.md`, `docs/PROGRESS.md`.
- **Verify:** all 39 criteria have a result; the user has accepted the journeys; CI
  passes.

**Built** (2026-12-28; open until the user has walked the Must journeys and CI passes):
- **Reviews of the whole branch:** no blocker, and nothing from the security review. What was fixed, and what wasn't
  with its reason, is in `verification.md`, "T039's reviews"; RP-363 to RP-365 are new.
- **Accessibility:** axe-core and the keyboard on 76 pages (`testdata/t039-a11y.txt`), no finding left.
- **The journeys** by clicks again on the dev server, J4 with them, J3 not: no alert to start from (`testdata/t039-journeys.txt`). The script goes
  through Settings now for Configuration and Access control, where T046 put them.
- **From the user's walk:** an alert didn't say which project it's in. Its page, the platform's lists of alerts and
  incidents, an incident's page and Home do now. Both lists sort by their headings, a time newest first and the rest
  from A, as Azure's alerts API orders them. Activity and Approvals don't: they come a page at a time, newest first.
- **Also from the walk:** J3's app went down after 20 minutes. A version that crashes as it starts had passed for ready
  and replaced the working one. A new version must now stay up for 10 seconds first (RP-366).
  Promoting from an older view asked to run "version 2, instead of version 2"; now it says production already has it.
- **J5 and J7, from the walk:** adding a secret variable is one dialog now, a name and a value, and the secret is made
  behind it; before, a value could be typed as the key's name. A listed one has *Edit* and *Replace value*, and an eye in
  the field shows what's typed. Secret files work the same way. When a secret of that name is saved already, the
  dialog says so and offers it; a separate one gets the next free name, and nobody is asked for a second name. A row's boxes stay in line when one has an error.
  A Project's Access control lists and checks roles given in only one environment, which had looked like no access.
