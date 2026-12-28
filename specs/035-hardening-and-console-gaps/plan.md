# Plan: spec 035, Hardening and console gaps

Status: Approved, 2026-12-26.

Spec: `spec.md` (approved 2026-12-26), `user-journeys.md`, `mockup.html` (the
accepted design). Read with `docs/constitution.md`, `authorization.md`,
`application-platform.md`, `operations.md`, ADR 0012, 0013, 0014, 0019, 0033
and 0034.

## Approach in one paragraph

The **console is rebuilt first**, in place: a new frame (one switching menu, the
environment switch, new addresses) goes in with every existing screen still
working inside it, then each area is rebuilt to the mockup until none of the old
layout is left. **Activity** adds a few columns and an index table to the audit
log, a reading path of its own, and an allow-list of what may be shown.
**Protection** gives Serendip its own client certificate and lets the Kubernetes
API server itself refuse everyone else, with a ValidatingAdmissionPolicy, so it
holds while Serendip is stopped. The **terminal** runs over ordinary requests
instead of a WebSocket, so the console's existing session, CSRF and origin
checks cover it. The console gaps are then built in the new layout.

## What the research and code reading changed

| Finding | Effect |
|---|---|
| The long passages number about **128** (some 4,000 words) by a stricter count, not the spec's 70 | Same rule, more work: T018 lists every one |
| A namespace's deletion removes the platform's objects through a controller that must stay exempt | The Namespaces and the platform's CRDs are protected from deletion too (decision 10) |
| Whoever may impersonate a user passes as that user, and a cluster administrator may | It's the simplest break-glass, and a stated limit (decision 12) |
| Every write Serendip makes needs cluster-admin in practice (it installs arbitrary manifests) | Its own identity is **a separate name, not less power**. Said plainly in the docs and status |
| Browsers can't send Serendip's CSRF header on a WebSocket, and HTTP/2 has no upgrade | The terminal uses requests and a stream (decision 14) |
| The best terminal component injects styles the console's CSP blocks | A spike decides how, before anything is built on it (decision 16) |
| Audit rows hold no owner, no marker for status-only writes, and some raw values (webhook addresses, plain environment variables, a join code's hash) | Columns written with each row, and an allow-list for reading (decisions 6 and 8) |

## Decisions

### Console

**1. Addresses.** The environment is a query parameter, kept by every link.

| Address | Page |
|---|---|
| `/` | Home |
| `/projects`, `/projects/new` | Projects |
| `/projects/{p}` + `/activity` `/access` `/applications` `/secrets` `/volumes` `/alerts` `/incidents` `/delivery` `/costs` `/settings` | A Project's menu; `?env={id}` or none for all |
| `/projects/{p}/applications/{a}` + its menu | An Application |
| `/projects/{p}/applications/{a}/components/{c}` + `/activity` `/access` `/deployments` `/builds` `/configuration` `/secrets` `/volumes` `/logs` `/metrics` `/traces` `/network` `/alerts` `/costs` `/terminal` `/settings` | A Component |
| `/alerts` `/incidents` `/approvals` `/activity` `/nodes` `/packages` `/backup` `/costs` `/templates` `/settings/...` | Platform-wide |

- A side panel's item is `?item={id}` on its list, and opens as a page at the
  item's own address (`/alerts/{id}`, unchanged).
- **Old addresses** go through one table (`lib/oldAddresses.ts`). One that names
  no Project (`/applications/{a}/...`) looks the owner up, then replaces the
  address. The table is tested against T001's list.
- An address with an environment the caller can't read shows "not found", never
  a different environment.

**2. One menu definition per kind** (`lib/menus.ts`): data, not markup, so the
order in spec 29 is checked by a test. The shell draws it.

**3. The board's data is one request.** With today's API it takes one request
per Application and per Environment, too slow for the 1 s target. New:
`GET /v1/projects/{id}/overview` (components × environments with version,
health and age; what needs attention), also on the CLI and MCP. It returns only
what the caller may read. Home uses the existing lists.
- **Version numbers are stored** (T006; migration `0021_release_number.sql`),
  given when a release first runs. Counting delivery records was the first idea,
  but they are purged, and most releases have none.

**4. Shared requests and recovery.**
- `usePoll` keys a small shared store by request, so one page asks once (P2).
- An error boundary around the page keeps the menu. A failed chunk load reloads
  once, then offers a button (P3).
- The log view renders only the visible rows and keys them by position in the
  stream (P4). Tables load as a still skeleton of the same shape (P12).
- `schemaForm` checks every segment of a path and builds objects without a
  prototype (B3).

**5. Size.** The first load is 171.4 KiB of its 176 today. The new first load is
the frame, Home, a Project's overview and a Component's overview; every other
area loads on demand, and hovering or focusing a menu entry fetches it early.
The budget stays 176 KiB. No new runtime dependency except the terminal's
(decision 16).

**Look:** the mockup's tokens become `tokens.css` (light and dark), and
`ui/DESIGN.md` is rewritten to it: a quiet menu instead of the dark rail, white
work area, one accent. Text sizes stay at five, with the page title at 26 and one
46 px size for a page's single headline number.

**Words** (the list the spec asked for):

| On screen | Elsewhere |
|---|---|
| app | Component (each row of the board) |
| application | Application: the apps that belong together. Shown as a heading, only when it holds more than one app or has another name |
| environment, project, secret, volume, alert | the same |
| running / failing / in progress / not deployed | Ready and its reasons |
| version 14 | the release's number in its Component's history |
| "deploy", "promote", "roll back" | the same |
| machine (in sentences), Nodes (in the menu) | Node |
| activity | audit log |

Technical details, the CLI and the API keep Serendip's own words.

**Checks that keep it so**, run by `pnpm test` or the build:
- `check-copy.mjs`: a passage of 20 words or more fails unless it's in
  `copy-exceptions.json` with its reason (spec 39's warnings).
- A test per menu (order), per page (states, one main action, at most three
  outside "More") and per old address.
- `check-contrast.mjs`, extended to the new tokens.

**Charts** are drawn by the console (`components/charts/`), as in the mockup:
one axis, keyboard and pointer reading, "Show as table". Costs gain
`?component=` and, per group, the daily amounts, so choosing a bar needs no
second model. Partial data says "at least", as today.

### Activity

**6. Written with each row** (migration `0024_activity.sql`): `verb` (create,
update, delete, action, read, session), `result` (done, refused, needs
approval), `actor_type` (person, agent, serendip, other) and `status_only`. All
are set in `writeAudit`, the only insert, from what it already has.

**7. Scope links.** A new table `audit_scopes(scope, own, at, audit_id)` holds one
short row per ancestor of the changed resource (itself, its owners, its Project).
A Deployment also links to its Component and Application. A scope's page is then
one ordered index read, however large the log is.
- **As built in T019:** every entry also links to `/`, so the platform's page is read
  the same way. `own` marks Serendip's own business (over 90% of the log), so a page
  without them never reads past them; with them, it's two ordered reads merged.
  What a person approved, a refusal and a request that waits for a person aren't `own`,
  though Serendip wrote them. A moved resource is on both places' pages, so who may read
  an entry is decided for each entry, never by the page it's on.
- The owner path is also kept on the row, so a deleted resource's entries stay
  readable at the scope that owned it.
- **Old rows** are filled in by a background step in batches of 500, with pauses,
  from their stored `ownerRefs`. A row whose owner can't be known keeps no scope:
  only readers at `/` see it (spec 5).
- **Cost:** about four short rows per write, most of them for Serendip's own
  writes. T021 measures it at 1,000,000 entries. If it's too much, status-only
  rows link to their own resource alone.
- **Decided in T021:** it was too much on the L480 (write p95 18% slower), so
  Serendip's own status writes are on their resource's page alone, and that page
  reads them from `audit_log`, without a link. Anyone else's write is on every page,
  as before. No filter got an index.

**8. What an entry shows is an allow-list.** Each kind lists the fields whose
values may be shown. Any other changed field is named without its value
("changed"). Environment variables show their names only, webhook addresses
their host only. Conversations and their messages are never entries. A new field
is hidden until someone lists it, which is the safe way to forget.

**9. Reading.**
- `GET /v1/activity` (`scope`, `from`, `to`, `actor`, `actorType`, `kind`,
  `resource`, `interface`, `result`, `includeSerendip`, `limit`, `after`) and
  `GET /v1/activity/{id}`; `serendip activity list|get`; MCP `activity_list` and
  `activity_get`.
- **Its own read-only connection** (the store is already in WAL mode), so a long
  read doesn't hold up writes.
- Who may see an entry: the kind's read permission, decided at the resource or,
  once deleted, at its nearest recorded owner. The query is first limited to
  scopes where the caller has a role, so nothing about other Projects affects a
  page, not even its length.
- The cursor is a position (time and ID), so new entries neither repeat nor hide
  one.
- `GET /v1/secrets/{id}/value` writes its row **before** answering; if that
  fails, it answers 503 and no value.
- The Incident timeline keeps its own query and shares the new field code.
- **As built in T020:** with a role at the asked scope or above it, that scope is read;
  otherwise only the scopes under it where the caller has roles. A resource whose ID was used
  again is not where the older entries are decided: their recorded owner is, since clients
  choose some kinds' IDs. A value or a reason that names a resource the caller may not read is
  hidden. A page looks at 50,000 entries at most, and for about 250 ms (T021), then ends
  early with a `next`.

### Protection

**10. The rule** is a ValidatingAdmissionPolicy (GA since Kubernetes 1.30; K3s
runs 1.36, kind 1.34), evaluated inside the API server. It needs no webhook, so
nothing can fail to start because of it. Two policies, rendered by the
application platform's provider:
- **Objects:** create, update and delete of anything in the platform's API group,
  and the network policy that closes its API.
- **Containers of those objects:** deleting the platform's Namespaces, the ones
  it makes for apps, or its CRDs.
- **Who passes:** Serendip's user; the platform's own controllers; the
  garbage-collection and namespace controllers; the platform chart's own
  installation job. The exact list comes from T024, which runs the whole life of
  the platform under "warn and record" first.
- **The list, as T024 found it** (`testdata/t024-allowed.txt`; each policy has its own):
  - *Objects:* `serendip:control-plane`; the platform's `controller-manager` (statuses,
    finalizers, rendered releases); `openchoreo-authz-bootstrap`, the control-plane chart's hook
    job after an install or upgrade; `namespace-controller`, which empties a deleted Namespace.
    `generic-garbage-collector` never wrote in the runs; it stays on the list because the
    platform's objects have owners.
  - *Containers:* `serendip:control-plane`; `cluster-agent-dataplane`, which deletes an app's
    Namespace when its Environment or Project goes. Without it those Namespaces would stay.
  - `serendip-builds` and `workflows-serendip-builds` are protected too: they hold build runs.
- Subresources count (`*/*`), so a status can't be written by hand either.
- The refusal's `reason` is `Forbidden` (403). With the default, `Invalid`, `kubectl edit`
  shows the message only inside the reopened editor.
- Enforce is `Deny` and `Audit`; report only is `Warn` and `Audit`. In report only the listed
  users pass silently, so the platform's own log isn't filled with warnings.
- The message: "Serendip manages this object. Change it in Serendip (console, CLI
  or API). If Serendip is broken, see 'Break-glass' in operations.md."
- **Not covered, and said so:** the Kubernetes objects the platform makes for
  apps (Deployments, Pods). The platform puts those back by itself.

**11. Serendip's identity** is a client certificate for the user
`serendip:control-plane`, issued by the cluster's own CA through a
CertificateSigningRequest and bound to cluster-admin.
- A certificate, not a service account's token: several of Serendip's clients
  authenticate by certificate only.
- **Made** by `serendipd cluster-identity ensure`, run as root before each start
  in place of today's copy of the admin kubeconfig. It writes
  `/var/lib/serendip/kubeconfig` with the new identity and never leaves the admin
  one there.
- **Renewed** by `serendipd` itself when a third of its life is left (asked for: one
  year), and swapped in without a restart. If the machine was off past the expiry,
  the step before start makes a new one.
- **Checked in T024:** kind (1.34) and K3s (1.36.4) both sign it for the full year asked for, and
  it works after a restart of either. It names no group, so its rights come only from the binding.
- **Taken away** by removing its binding; a certificate itself can't be revoked.
- `dev-up.ps1`, the wizard, the upgrade and restore use the same command.
- Every request names `serendip` as field manager and user agent. Today creates,
  patches and deletes don't, so the cluster can't tell whose they are.
- **As built in T025:** Helm, which Serendip runs for charts, keeps its own field manager and
  user agent (it has no setting for them); its requests are `serendip:control-plane`'s too. So
  the user says whose a request is, and decision 13's report must take `helm` for Serendip's.
- **Order matters:** protection is applied only after Serendip has asked the
  cluster who it is and got its own name. Otherwise it would lock itself out.

**12. The setting** follows spec 034's pattern: one row (`0025_protection.sql`),
a reconciler, conditions, `GET`/`PUT /v1/platform/protection`.
- `Protected` (enforced, report only, missing, or not available with the reason),
  `Identity`, `PlatformAPIClosed` (the network policy matches at least one pod,
  which closes RP-018's gap).
- The migration writes *report only* when the store already has an install, and
  *enforce* when it doesn't.
- Changing it is an Owner's at `/`, a person's only. MCP can read it; the change is
  on the list of exclusions, with that reason.
- **Break-glass,** in this order: (a) `kubectl --as serendip:control-plane` for one
  fix, which leaves the protection up; (b) delete the policy's binding, when
  Serendip is broken for longer. **Back:** start Serendip. It puts the binding back
  and records in Activity that it was missing.
- **Before going back to an older version,** switch to report only: an older
  Serendip uses the admin credential and would be refused. The upgrade's notes and
  the install script's check say so.

**13. The report of direct changes** (`GET /v1/platform/protection/changes`) reads
the objects' `managedFields` when asked: which object, which Serendip resource,
which tool, when, which fields. It's as complete as the cluster's own record: a
deletion leaves no trace there.

### Terminal

**14. Transport.** `POST /v1/deployments/{id}/terminals` opens a session. The
output is a stream like followed logs; input and size are small ordered `POST`s;
`POST .../close` ends it. Every request passes the same session, CSRF and origin
checks as any other, works over HTTP/2 and through the gateway, and the CLI uses
the same routes. Towards the cluster, Serendip's own WebSocket client gains a
terminal, resizing and open-ended input. No Go dependency.
- **MCP:** excluded, with the reason (constitution 5).

**15. Who, and for how long.**
- `Environment.spec.terminals` (`off` when absent). Turning it **on** needs a new
  action that only Owner has; turning it off needs ordinary write. A client that
  leaves the field out turns it off, never on.
- The action `serendip/deployments/terminal/action`: excluded from Contributor,
  granted by Owner and the new built-in role **Terminal User**, on the
  people-only list. API keys, agents and people acting through an assistant are
  refused.
- 2 sessions per person, 10 for the server, 10 minutes idle, 60 in total. Every
  30 seconds the server checks again: signed in, permission, Environment setting,
  instance. A failed check ends the session with its reason.
- Two Activity entries: start, and end with the reason. After a crash, the next
  start closes any left open ("Serendip stopped").
- **Closing** hangs up, and that alone ends nothing for certain (T030, on kind and
  K3s): after an orderly close even the shell keeps running, and end-of-input
  only ends a shell that waits at its prompt. So each shell gets a mark in its
  environment (`SERENDIP_TERMINAL=<session>`), which its children inherit, and
  after every end Serendip runs a second command in the container that ends
  (HUP, then KILL) every process with that mark. The next start does the same for
  sessions left open by a crash. The entry says if the sweep couldn't run. A
  process that clears its environment escapes it, and the page says so (RP-358).
- Output Serendip can't deliver is bounded at 1 MiB, then the session pauses the
  container's output. Nothing typed or shown reaches a log.

**16. The screen part** is `@xterm/xterm` (MIT, no dependencies, about 88 KiB
gzipped, loaded only on this page). It creates `<style>` elements, which the
console's CSP blocks. T030 tries, in this order:
1. its document option with constructed style sheets, keeping the CSP as it is;
2. the terminal in a document of its own, whose CSP allows inline **styles** only
   (scripts stay strict).

If neither works, I stop and ask before weakening anything else. ADR 0012 gets the
dependency.

**As found in T030: the first way works**, in Chrome and Firefox, with no CSP report.
xterm gets a stand-in document that turns its `<style>` elements into constructed
style sheets and its style attributes into CSSOM. xterm 6.0.0 ignores that option in
two places, so the build corrects both by exact text and stops if either isn't found
exactly once (another version). The CSP stays as it is. `testdata/t030-document.mjs`
has both parts, for T033 to move into the console.

### Console gaps

**17.** Each row of the spec's Problem 4, built on routes that exist:
- **Secrets:** create, and set or replace a value, also in place from an app's
  form (J5). The value lives in the field until sent, is never in "Same request
  through the API" (`(hidden)`), and the field asks the browser not to keep it.
  Owner has no permission on values (ADR 0014), so the page says which role does
  and links to giving it.
- Custom roles: create, change, delete, from the permissions the API lists.
  (T035: the API had neither the change nor the list; both routes were added.)
- Delete an Environment, through the typed confirmation.
- A capability's default provider, on Packages. Revoke a node's credential, on the
  node. Publish and delete template versions, on Templates.

**18. The coverage check** is a Go test over the operations catalogue: each
operation is either called somewhere in `ui/src`, or listed in
`ui/console-omissions.json` with a reason.

### An address for each app

**21. Serendip adds the route, beside the platform's** (T040). OpenChoreo publishes
every app of an Environment on one host and tells them apart by a path it strips,
so a page that asks for `/static/main.js` gets a 404 (RP-342).
- **Not a change to the component type's template:** a release keeps a copy of its
  type, so no running app would get it without a new version. Serendip applies one
  HTTPRoute per open port instead, with the gateway and backend copied from the
  platform's route.
- **Clean-up is the cluster's:** the platform's route owns it (`ownerReferences`),
  so an undeploy, a closed port or a delete takes both.
- **Scheme, domain and port come from the URL the platform reports,** so changing
  the domain or turning HTTPS on carries over. One label under `D`, so the wildcard
  certificate covers it.
- **The name** is `<environment>-<app>-<project>`, then with letters of its own if
  another app has it; a second open port adds its own name. The store's keys make
  it one Deployment's alone (migration `0022_app_address.sql`). It always has a
  hyphen, so it's never `identity`, and never the form of the platform's own hosts.
- **Shown only once the gateway has taken it.** Until then, or if that fails, the
  platform's address is shown, which works all along, and the reconciler looks
  again soon.
- **It outlives its port's name** (a renamed port keeps it), and is free only once
  the clean-up has undeployed the app, not when its record goes.

**22. The port** (T041).
- **From the image:** the build's last step reads the image's `EXPOSE` (the lowest
  TCP port of several) into an output, kept on the Build and, as `imagePort`, on the
  Component. `ComponentPort.port` 0 means that one, for one port of a source
  Component. Without an `EXPOSE` it's 8080, as on Google Cloud Run.
- **Whether anything listens:** Kubernetes calls a container without a probe ready
  once it starts. So after a rollout is confirmed, Serendip sends one `GET /` to each
  open port of one instance, through the API server, as `kubectl proxy` does. No probe
  is added to the app: a wrong one would stop an app that works.
- **Only "connection refused" counts,** and only after 30 s of it. A slow app, a 404
  or a network that keeps the API server out says nothing. It's a condition of its
  own (`Answering`), and Ready stays as it is, so nothing is rolled back over it.
- **Cost:** one request per rollout for an app that works, and one after a restart
  of `serendipd`. A look takes 2 s at most, for all ports together, and three times at
  most when nothing can be told.
- **The running release's own ports** are asked, not the Component's current ones, and
  only once its rollout is confirmed. "Can't tell" keeps what was said of the same
  release; after three in a row nothing is claimed, and an app that ever refused is
  still looked at.
  **For a ready image** the server asks its registry (OCI distribution, anonymous, HTTPS
  only), through the alerts' address check, so private addresses and the cluster's own
  are refused (RP-348). It takes `components/write` at the Project, not read. It isn't an MCP tool.

**23. Names in the cluster** (T042; OpenChoreo 1.3.1's source read 2026-12-27).
- **Given and kept** (migration `0023_platform_name.sql`): the resource's name cut to
  fit, and the first 4 characters of its ID's hash, more when they're taken. The code
  is needed: Projects, Components and Environments of every Project share one
  namespace, and every Project has a `development`.
- **Stored,** because a delete only has the ID, and a rename must not move an app.
  Never freed. What existed at the migration gets an empty row: its hash name.
- **Given before the first write that uses it,** also one that only refers to it (a
  promotion order names Environments, an app the ones it calls). If it can't be stored,
  nothing is written.
- **Lengths:** Component 28, Environment 20, so together at most 49; Application 24.
- **The app comes first** in a pod's name, not the environment as in the web address:
  the platform joins them so. Changing its template would rename apps that run.
- Pipelines (`pl-…`) and image folders (`cmp-…`) keep their hashes.

**24. Production** (T043): `spec.production` on the Environment, changed with the same right
as its name (`environments/write`). It has no migration: what exists isn't marked until
someone does it. The delivery page drops its "may not be production" note for a marked
one. The platform isn't told (OpenChoreo's `isProduction` stays false): what it changes
there hasn't been looked at.

**25. The order as a list** (T044): moving an environment closes the gap it left, puts it
after the one above, and puts the one it landed on after it (`ui/src/lib/promotion.ts`), so
every move gives an order the server accepts. It's still the same `PUT` of the Project's
`pipeline.paths`; nothing changes in the API. No drag library (ADR 0012): pointer events
and a transform, with the page's rows left in place until it's dropped.

**26. The Logs page** (T045) uses what the API has: stored lines when the observability
package is ready (up to 2,000 at a time, older ones on request), the live stream with a
minute's overlap, and only the live lines without it. Builds come from the app's builds,
deploys from the delivery records (spec 028), stops from the platform's events. One
environment at a time: a person may hold three streams.

**27. Settings and the order** (T046).
- **The order:** `Pipeline.Environments()` listed them as the paths were written, the
  console walked the paths in two other ways. All three now walk alike: the first, then
  each with what it leads to after it, none before all that lead to it. What's stored
  doesn't change. `Last` (Delivery's default) is the stage the most promotions away, as
  a branch may now come after it.
- **Renaming** is the `PUT` the API had, on the resource as it is at that moment. The names
  in the cluster and in web addresses are given once (decisions 21 and 23), so nothing moves.
- **The tabs** come from `lib/menus.ts` and the frame draws them, so each page and its
  address stay as they are.

**28. The wrong folder** (T047). The build step has the checkout, so it lists the folders:
nothing new reads repositories. The console reads its fixed words from the log, and
saves the folder as Configuration does; a changed source already starts a build.
- The names are the repository's words: safe characters only, 60 at most, shown as text,
  and nothing happens until someone who may change the app picks one.
- The builds package installs itself again once, as its workflow changed.
- **Not done:** checking the folder before the first build. The server doesn't read
  repositories, and a private one needs its credential.

**29. Builds in stages** (T048). All in the console, from what the API already gives:
- **Building and storing are one step** on the platform. The script says "storing the image"
  before its push, and the console divides the lines there. A build from before that, or one
  whose lines have expired, shows them as one stage.
- **Where a build went** comes from the delivery records (spec 030), which name the build. A
  build on its way shows the environments that take new versions. A failed one says "Not
  deployed", and one without a record says so: none is guessed.
- **A build is a page,** not a side panel: a log needs the width. Old `?item=` links open it.
- **Up to 1,000 lines of a step** are read, the server's limit; it says when some are left out.
- **The lines are the build's own words.** A Dockerfile that prints the same sentence can only
  confuse its own log.

**30. Plain websites** (T049, spec item 58; approved 2026-12-27).
- **One field,** `source.homePage`: set, the source is a plain website; `dockerfile` can't be
  given with it. No new kind, route or component, and nothing runs that didn't before.
- **The same build step** copies the folder beside a Dockerfile of Serendip's own: nginx's
  unprivileged image (`1.29-alpine`), port 8080, about 5 MiB of memory for the user's site.
- **Left out:** hidden files (`.well-known` stays) and links, which could name a file outside
  the folder. A folder that is hidden, or a link to one such as `.git`, is refused. Names reach the server's settings, so they keep the source's plain grammar.
- **`/` shows the home page;** one in a folder is redirected to, so its own links work.
  `/team` opens `team.html`.
- **The image's tag has the folder and page in it,** beside the commit: another home page of the
  same commit is another image. Tags by commit alone wouldn't roll it out (RP-350).
- **Buildpacks wait until after GA:** large, slow builder images.

### Follow-ups

**19.** RP-257 is **accepted for good:** the names are in the cluster only until
the search ends, only cluster administrators can read them there, and only a
platform or vault Owner can search. RP-031 is half closed (value reads). RP-018's
gap closes with decision 12. The three notes on internet exposure point to spec
039.

**20. ADRs:** 0035 (Serendip's cluster identity and the admission policy), 0036
(the terminal: rule 3's reading, its conditions and transport). ADR 0012 is
updated for the terminal's dependency.

## Interfaces and types

```go
// core/audit
type Entry struct { /* Record + Verb, Result, ActorType, StatusOnly, Scope, Changes []FieldChange */ }
type FieldChange struct { Path string; Before, After *string } // nil values: changed, not shown
type Query struct { Scopes []resource.Scope; From, To time.Time; Actor, ActorType, Kind, Resource, Interface, Result string; IncludeSerendip bool; Limit int; After Cursor }

// core/store
type ActivityReader interface {
    Activity(ctx context.Context, q audit.Query) (rows []audit.Entry, next audit.Cursor, err error)
    ActivityEntry(ctx context.Context, id string) (audit.Entry, error)
}

// core/application (the capability; no product names)
type PlatformProtector interface {
    Protect(ctx context.Context, mode ProtectionMode, owner ClusterUser) (ProtectionState, error)
    DirectChanges(ctx context.Context) ([]DirectChange, error)
}
type TerminalOpener interface {
    OpenTerminal(ctx context.Context, d DeploymentRef, instance, container string, size TerminalSize) (Terminal, error)
}
type Terminal interface { io.ReadWriteCloser; Resize(TerminalSize) error; Wait() (reason string, err error) }

// core/compute
type ClusterIdentity interface { WhoAmI(ctx context.Context) (user string, notAfter time.Time, err error); Renew(ctx context.Context) error }
```

Names may change in the tasks; what they may do doesn't.

## Files touched

- `core/`: `audit/`, `store/` and `store/sqlite/` (migrations 0021 to 0025),
  `application/`, `compute/`, `policy/` (actions, the role, people-only list),
  `resource/` (Environment, protection), `reconcile/protection.go`,
  `terminal/` (new: sessions, limits, checks).
- `providers/`: `kubernetes/` (certificate swap, field manager, terminal exec),
  `application/openchoreo/` (policies, direct changes, terminal).
- `api/` (activity, protection, terminals, project overview, costs) and
  `api/catalog/`; `cmd/serendip/`; `cmd/serendipd/` (wiring,
  `cluster-identity`); `install/`; `scripts/dev-up.ps1`.
- `ui/`: every screen, `components/`, `lib/`, `styles/`, `DESIGN.md`,
  `CLAUDE.md`, `scripts/`.
- `docs/`: architecture (authorization, application-platform, operations,
  identity, resource-model), ADRs, risk register, build-vs-adopt,
  `cli-and-mcp.md`.

## Risks

| Risk | What is done about it |
|---|---|
| **Serendip locks itself out** (wrong name, a writer nobody knew of) | T024 records every writer first. Protection applies only after the identity check. Break-glass (a) always works |
| **The rebuild loses a feature** | T001 lists every feature and address before anything moves; T018 and T039 check against it |
| **The spec is large** (40 tasks) | Every task leaves a working console and passes on its own. The order puts what you see first |
| Rebuilding 30-odd screens breaks their tests | Tests ask for roles and names, not layout; each is changed with its screen, never deleted without its replacement |
| Audit writes get slower or the store grows | Measured in T021 on the L480, with a fallback (decision 7) |
| A process outlives its terminal | It does (T030). Serendip ends them itself (decision 15); what escapes is stated on the page and is RP-358 |
| A person's own AI tool could drive the CLI's terminal as that person | Can't be told apart from the person. A risk entry; the Environment's switch is the control |
| The certificate can't be revoked, and is as powerful as the admin's | It's in a 0600 file of Serendip's own user, as the admin one is today. Risk entry |
| Impersonation passes the rule | A cluster administrator's right anyway (spec 15). Documented |
| Old browsers or phones and the new layout | 390 px wide and keyboard checks in each console task |

**31. ThunderID 1.0.4** (T050, spec item 59; approved 2026-12-28).
- 1.0.3 closed three published holes, 1.0.4 more. We were open to one: revoked tokens kept working on some
  endpoints. The takeover by password recovery needs recovery or invites on, and both are off here (checked).
- 1.0.4 rather than 1.1.2: same chart, same defaults, no database change. The move to 1.1 waits for the sign-in spec.

**32. The theme choice** (T051, item 60). `data-theme` on the page, which `tokens.css` already knows. It's kept in
`localStorage` and set before the first paint, by a file of its own, not an inline script.

**33. One sign-in page** (T052, item 61).
- **The form stays ThunderID's.** It leaves its advertising out once the application has a theme (`SignInPage`
  in 1.0.4), so Serendip gives its applications a theme and a layout with a little CSS, through the management
  API it already uses. No page of our own handles passwords.
- **It follows the computer's setting,** not the console's choice: it's on another address, which can't read it.
- **Rejected:** our own form over `/flow/execute`: we'd own every later step (Google, a second factor).

**34. Variables** (T053, item 62).
- **A tab of an app's Settings,** in place of its Secrets page, whose address still leads there. Azure's analogue is an
  App Service's *Environment variables*; the list is laid out as Vercel's. The app's form and an environment's form no longer
  edit variables, and send them back as stored. A new app's form still has them.
- **No API change.** Everywhere is the Component's `env` and `secretEnv`, one environment its Deployment's overrides. A
  save reads the resource, changes the one variable and writes it back, and stops if that variable isn't what was shown.
- **When a change arrives is said beside *Where*:** one for everywhere makes a new version, which restarts the environments
  that follow the newest and reaches the others by promotion. One environment's own value restarts only that one.
- **One kind per name:** what's plain everywhere can't be secret in one environment, nor the other way, as the server rules.
- **Not here:** showing a saved secret after a fresh sign-in. It changes criterion 20: decision 35.

**35. The password again** (T054, item 63).
- **The server decides.** `GET /v1/secrets/{id}/value` with the console's session answers 403 with a problem type of its own until
  that session's person has signed in again within 5 minutes. A bearer token is as before: it isn't a browser left open.
- **A second sign-in application, `serendip-confirm`, with its own flow:** ask for the password, check it, done.
  ThunderID 1.0.4 ignores `prompt=login` and `max_age`, and calls a sign-in it reused fresh (`auth_time`), so the flow is what makes it proof. It's
  made at startup like the sign-in page's look (decision 33), then looked at each hour and put back if someone changed it. Its ID token must be for that application, name the
  session's person and be from now; its tokens go no further, and it gets no refresh token.
- **The value** is in the eye's own state for 30 seconds. On the trip to the password page the browser remembers which eye, never a value.
- **The recovery kit** takes the password too: it's the only other answer with stored values in it (both reviews' check).
- **Not covered:** having the server use a value elsewhere (RP-367).
- **Rejected:** `prompt=login` on the ordinary sign-in (it would stop being proof, unseen, the day that flow
  reuses sign-ins); our own password form (decision 33). A passkey comes with "People and sign-in".

**36. A variable's own secret** (T055, items 64 and 65).
- **No new model:** a secret is still the project's, and "its own" is one with the variable's name and the usual key.
- **After removing,** the usual delete dialog opens for the secret, which records an Approval, only when nothing the person can see depends on it and
  every environment runs the newest version: an older one still asks for it.

## What is not done

Everything under the spec's "Out", and: least-privilege rights for Serendip in the
cluster (it installs charts, so it can't be narrower yet); protection for objects
outside the application platform (gateway, certificates, backups); a WebSocket
endpoint; recording or replaying terminal sessions; search in Activity by free
text; exporting it.

## How it's verified

- Unit and store tests per task; the policy's rules against a real API server on
  a throwaway kind cluster, `serendip-t035`. Never `serendip-t018` for anything
  destructive.
- The L480 for what depends on K3s, HTTPS or speed (criteria 6, 9, 14, 28, 32).
  Steps that need root there are the user's.
- The console: component tests, a scripted click-through of the Must journeys on a
  real `serendipd`, at 390 and 1366 px, light and dark. Then the user walks them.
- `verification.md` records each of the 39 criteria.

## Sources for the console's rules (checked 2026-12-26)

Microsoft's Azure portal documentation (resource menu, service menu), Nielsen
Norman Group (progressive disclosure, reading on the web, response times),
AWS Cloudscape (split panel, delete patterns), IBM Carbon and Microsoft Fluent 2
(tables, motion), GOV.UK Design System (one thing per page, hints), Vercel's web
interface guidelines, Linear's published design notes, GitHub Primer (saving
patterns).
