# Tasks: Spec 028, Incidents

Status: Approved, 2026-11-29. Plan: `plan.md`. Epic #69.

[P] can run beside the task before it. [A] can be handed to a subagent
(tests, docs).

## T001: ADR and the spec's wording

- **Do:** ADR 0026 (the Incident model, Sentinel as the reference, the
  correlator in the evaluator's path, the timeline on read). Mark the
  spec's open questions answered by the plan. RP rows for what the plan
  accepts (timeline cost, alerts kept for open Incidents).
- **Files:** `docs/decisions/0026-incidents.md`, `spec.md`,
  `docs/risk-register.md`.
- **Verify:** the ADR names every decision in `plan.md` and the Azure
  analogue of each kind and role.

## T002: The kinds, validation and transitions (core)

- **Do:** `core/resource/incident.go`: `Incident`, `IncidentComment`,
  their specs and statuses, `ValidateIncident`,
  `ValidateIncidentTransition`, the severity mapping, postmortem limits.
  `AlertRuleSpec.Incidents` and `AlertStatus.IncidentID` with validation.
- **Files:** `core/resource/incident.go`, `incident_test.go`,
  `alerting.go`.
- **Verify:** `go test ./core/resource/...`: table tests for every
  transition in plan decision 2 (allowed and refused), severity pinning,
  limits; contract-guardian review.

## T003: Store: sequence, audit range, role (core)

- **Do:** migration 0011 (`sequences`, the audit index with `at`),
  `sqlite.NextSequence`, `sqlite.AuditRowsFor`; Incident Responder and
  the actions in `core/policy/builtins.go`.
- **Files:** `core/store/sqlite/migrations/0011_*.sql`,
  `core/store/sqlite/sequence.go`, `audit_query.go`, tests;
  `core/policy/builtins.go`, tests.
- **Verify:** `go test ./core/...`: numbers unique and never reused
  after a failed create, a delete and a reopen of the database
  (criterion 12); the audit query's window and order; the role allows
  incident writes and refuses rule and Component writes.

## T004: The correlator (core)

- **Do:** `core/reconcile/incidents.go`: placing an Alert (create,
  grouping, window, cap), resolution and reopening, the writer, affected
  resources, platform Incidents.
- **Files:** `core/reconcile/incidents.go`, `incidents_test.go`.
- **Verify:** `go test ./core/reconcile/...`: criteria 1–3 at unit level
  (with grouping off by default, one Incident per Alert; with
  `applicationEnvironment` on both rules, one Incident for two rules on
  one Application and Environment, and a new one after the 5-hour
  window, on another Environment or past 150 Alerts; none for a
  `warning` rule by default; a resolved Incident back to `active`).

## T005: The evaluator and delivery (core)

- **Do:** the evaluator calls the correlator; an Alert in an Incident
  queues no deliveries; the fallback when placing fails; Alert retention
  skips Alerts in open Incidents; the delivery loop's Incident queue;
  `core/notify` Incident body.
- **Files:** `core/reconcile/alerts.go`, `delivery.go`,
  `core/notify/body.go`, tests.
- **Verify:** `go test ./core/...`: a burst of three Alerts on rules
  grouping by Application and Environment gives one Incident delivery; a failing correlator still delivers the Alert; an
  Alert below the threshold delivers as before; existing alert tests
  unchanged. Contract-guardian review.

## T006: Incident retention (core)

- **Do:** hourly removal of closed Incidents past 365 days through
  policy-decided Approvals (with their comments), at most 500 a pass.
- **Files:** `core/reconcile/incidents.go`, `core/store/sqlite/` (the
  purge query), tests.
- **Verify:** `go test`: an old closed Incident goes with an `Executed`
  Approval; an old `resolved` one and a recent closed one stay.

## T007: API: Incidents, status, Alerts, comments

- **Do:** `api/incident_handler.go`: the routes in plan decision 10, the
  server fields, the transition checks, the Alert add/remove rules (409
  naming the other Incident), comments (author-only edit, at most 100 per
  Incident: 409 past it), list filters.
  Route table and catalogue entries (pulled here for the parity tests).
- **Files:** `api/incident_handler.go`, `api/authz.go`, `api/server.go`,
  `api/catalog/`, tests.
- **Verify:** `go test ./api/...`: every route allowed and refused by
  role; criteria 4, 7 and 10 through the API; a DELETE leaves an
  Approval; contract-guardian review.

## T008: API: the timeline

- **Do:** `api/incident_timeline.go`: Alerts, the Incident's own audit
  rows, comments, changes of affected and related resources in the
  window, the read filter, the 50-resource cap.
- **Files:** `api/incident_timeline.go`, tests.
- **Verify:** `go test ./api/...`: criteria 5, 6 and 9 (a release before
  the Alert and an edit during it appear with their actors; an unrelated
  change doesn't; an unreadable one shows without details; a Secret
  value write without the value).

## T009: CLI and MCP [A]

- **Do:** the commands in plan decision 12 (from the catalogue, plus
  `take`, `resolve`, `close` and `reopen`), MCP tool tests.
- **Files:** `cmd/serendip/`, tests.
- **Verify:** `go test ./cmd/...`; live against a local `serendipd`:
  list, create, take, comment, resolve, close.
- **Done 2026-11-29:** `take`, `resolve`, `close` and `reopen` are
  CLI-only catalogue operations on the status route; MCP keeps the one
  `incidents_status` tool. Alerts are `incidents alerts <id> --add …
  --remove …`, one request, not `add|remove` subcommands. The CLI's table
  shows an Incident's status and severity after its title, and a
  comment's author and start (control characters removed). Live on
  :8097: create, take, comment, resolve (refused without a summary),
  close (a high true positive refused without a postmortem, closed after
  `incidents update` wrote one), reopen, timeline.

## T010: Console

- **Do:** Incidents list and page, links from Alerts and Components,
  Incident Responder in Access control, the navigation.
- **Files:** `ui/src/screens/Incidents.tsx`, `Alerts.tsx`,
  `Components.tsx`, `components/Shell.tsx`, `App.tsx`, tests.
- **Verify:** `corepack pnpm typecheck && corepack pnpm test`; live in
  Chrome on kind: take, comment, resolve (refused while firing, then with
  a reason), close with a postmortem.

- **Done 2026-11-29:** `ui/src/screens/Incidents.tsx` and
  `ui/src/lib/incidents.ts`. The Incidents page (`/incidents`) filters
  status here (open by default, with counts, over the newest 500) and
  severity and owner ("Me") at the server, and opens one by hand in a
  Project (or at `/` for those who can write there). An Incident's page
  has take, resolve (a reason asked for while an Alert fires), close
  (unresolved: only a false or benign positive; a high true positive
  held for its postmortem), reopen, edit (PUT, never the status), delete
  (cascade, an Approval), Alerts (add firing ones, remove), affected and
  related resources, the postmortem (from resolved on, also after
  closing), comments (plain text; edit your own; delete needs
  comments/delete), the timeline and notifications. An Alert's page
  links to its Incident or opens one from it; a Component's Overview
  lists the Incidents affecting it. The rail has Incidents. Incident
  Responder appears in Access control from the API's role list (for
  agents too). **Found and fixed:** the alert rule form rebuilt the spec
  on save, so editing a rule would have dropped its `incidents`
  settings; it now keeps and edits them (open incidents, grouping, its
  window). `TextAreaField` gained `prose`, and `.text-block` shows
  people's text with its line breaks. Tests:
  `ui/src/screens/incidents.test.tsx` (25). Live on `serendip-t018`
  (`serendipd` from this tree, store `t028/t028.db`, evidence in
  `~/.serendip-t018/t028/evidence/`): a real critical Alert (rule
  `t028-mem`, 1 MiB on `t014-pub`) opened INC-1; in Chrome as `admin`:
  take, a comment (`<b>` stayed text), resolve refused while firing (the
  server's 422 and the console's own message), resolved with a reason,
  close held for the postmortem, postmortem written, closed as a true
  positive; the Alert and Component links; Access control at the
  Incident.

## T011: Acceptance tests (api) [A]

- **Do:** one test per criterion 1–12 and 14, end to end over an API
  test world with a fake evaluator source.
- **Files:** `api/spec028_acceptance_test.go`.
- **Verify:** `go test ./api/ -run Spec028`.
- **Done 2026-11-29:** 12 tests (`TestSpec028Criterion1`…`12`, `14`).
  Alerts come from the real evaluator over a fake condition source on its
  own clock, sharing its correlator and delivery loop with the server as
  serendipd does. The approval reconciler's clean-up runs for the
  delete; criterion 12 reopens the store and rewires everything.
  Criterion 13 is the CLI, MCP and console tests (T009, T010).

## T012: Live check on kind

- **Do:** criteria 1–14 on `serendip-t018` with real rules (a `restarts`
  rule and a `logMatch` rule on one Application), a real release before
  the Alert, an Incident Responder and an agent through MCP. Write
  `verification.md`.
- **Files:** `specs/028-incidents/verification.md`.
- **Verify:** every criterion has a result in `verification.md`.
- **Done 2026-11-29:** every criterion has a result (15's RSS and timeline
  timing are T013's). Real `restarts` crashes (SIGKILL from the node) and
  a real `logMatch` (`T028-KNOWN-ERROR` lines) on `t028-app`, a release 12
  minutes before the Alert, the Incident Responder as a ThunderID person
  (CLI) and as `serendip mcp`'s agent.
  - **Fixed:** F1, the timeline lost an Alert's resolve when it fired
    again; F2, an empty comment list was `null`.
  - **Accepted:** RP-122 (grouping joins any open Incident on the
    Application and Environment).

## T013: Live check on the L480

- **Do:** an Incident from a real Alert on the L480; criterion 15 (idle
  RSS A/B against `main` on the same node and store, and the timeline of
  an Incident with 50 Alerts and 200 changes timed).
- **Files:** `verification.md`.
- **Verify:** criterion 15's numbers recorded; RSS within a few MiB,
  the timeline under 500 ms.
- **Done 2026-11-29:** on the package benchmark's cluster (still up,
  with observability), a copy of its store, no sudo needed.
  - **Criteria 1 and 4:** INC-1 from a real memory Alert; the full
    lifecycle, including the 422 without a reason.
  - **Criterion 15:** idle RSS `spec-028` 28.04 / 28.56 MiB against
    `main` 28.30 / 28.42 (empty store / with the workload). The timeline
    of 50 Alerts and 200 changes answers in 49.8 ms median (max 69.4).
  - **Criterion 14** isn't repeated on the node: MCP refuses API keys,
    and it passed on kind.

## T014: Docs [A]

- **Do:** `operations.md` (Incidents), `resource-model.md`,
  `authorization.md` (the role), `cli-and-mcp.md`, build-vs-adopt (native
  Incidents; Sentinel as the model; external ticketing later), risk
  register rows.
- **Files:** those docs.
- **Verify:** docs-keeper review; every route and role named in the docs
  exists in the code.

## T015: Close the spec

- **Do:** `verification.md`'s summary, `docs/PROGRESS.md`, epic #69's
  body, the `spec-028` PR (`Closes #69`) as Yasindu007.
- **Files:** `verification.md`, `docs/PROGRESS.md`.
- **Verify:** every task issue closed and every criterion with a result
  before the PR.
