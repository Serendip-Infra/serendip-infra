# Plan: Spec 028, Incidents

Status: Approved, 2026-11-29.

Spec: `spec.md` (approved 2026-11-29). Epic #69.

## Research

Nothing in this spec touches an upstream product: Incidents live in
Serendip's store and read what Serendip already has (Alerts, the audit
log, the resource graph, the notification sender). The Azure model is
Microsoft Sentinel's incident, checked on Microsoft Learn for this plan
(2026-11-29): severities High/Medium/Low/Informational; status
New/Active/Closed; a classification required to close (TruePositive,
BenignPositive, FalsePositive, Undetermined); a sequential incident
number; alert grouping over a window from 5 minutes to 7 days (default 5
hours) with at most 150 alerts per incident; comments up to 30 000
characters, 100 per incident, edited only by their author and deleted only
with Contributor; Responder = Reader plus `incidents/*` except delete.
Azure Monitor's alerts carry only a user response (New, Acknowledged,
Closed). Its newer **issues** (AIOps: title, severity, state, related
alerts and resources, action groups on create and on a severity or status
change) are the closest Monitor analogue and agree with this design;
they're made by Copilot investigations, which is spec 029's ground.

**Where this departs from Sentinel (the one departure):** a Resolved
step between Active and Closed, and a postmortem on the Incident, because
`operations.md`'s lifecycle has Verification (the symptom confirmed gone)
and Postmortem steps, and Sentinel leaves both to ticketing tools, which
Serendip doesn't have. Grouping and its window follow Sentinel's defaults
(the user's choice, 2026-11-29).

## Decisions

### 1. One new kind, `Incident`, and a child kind, `IncidentComment`

- **`Incident`** is owned by a Project, or has no owner (a platform
  Incident, from the built-in disk rule or made at `/`). Served at
  `/v1/incidents` with generic list, get, create, update and delete.
  Actions `serendip/incidents/{read,write,delete}`.
- **Spec (what people set):** `title`, `description`, `severity`
  (`high`, `medium`, `low`, `informational`), `status` (`new`, `active`,
  `resolved`, `closed`), `owner` (a principal subject, optional),
  `classification` (`truePositive`, `benignPositive`, `falsePositive`,
  `undetermined`) with an optional `classificationComment`, `resolution`
  (`summary`, `overrideReason`), `affected`
  (resources added by hand), `postmortem` (decision 7).
- **Status (what the server sets):** `number` (decision 6), `alerts` (a
  summary per Alert, decision 3), `severityPinned`, `openedAt`,
  `resolvedAt`, `closedAt`, `openedBy` (a rule or a principal), and the
  usual conditions.
- **`IncidentComment`** is owned by its Incident: `text` (at most 30 000
  characters, plain text: the console never renders it as HTML or
  Markdown) and the author, set by the server. At most 100 per Incident
  (Sentinel's limits). A `nestedPaths` kind like a Build, served beneath
  its Incident: list, create, update (the author only, as in Sentinel)
  and delete (`serendip/incidents/comments/delete`, which Contributor and
  Owner hold and Incident Responder doesn't, as in Sentinel; through an
  Approval like every DELETE). Comments are data, never instructions,
  which spec 029's AI context will say again.
- Deleting an Incident cascades to its comments (`cascade=true`, an
  Approval). Its Alerts stay; their `incidentId` is cleared.

### 2. Lifecycle rules live in `core/resource` (spec open question 1)

`resource.ValidateIncidentTransition(before, after, firing)` is the one place
the rules are, used by the API's update and the status route:
- `new` → `active` when an owner is set or the status changes;
- → `resolved` needs `resolution.summary`, and is refused (422) while an
  Alert is firing unless `resolution.overrideReason` says why;
- `resolved` → `closed` needs a `classification`, and a `high`
  `truePositive` needs a postmortem with a summary and a root cause. Only a
  `falsePositive` or `benignPositive` closes straight from `new` or
  `active` (there's nothing to fix, as Sentinel closes them); otherwise
  resolve first. `firing` is computed from `status.alerts`, never taken
  from a client;
- the postmortem is written from `resolved` on: setting or changing it
  while `new` or `active` is refused;
- `closed` → `active` (reopen) is allowed to anyone with write; nothing
  else leaves `closed`. While `closed`, only the postmortem can change;
- **severity:** an Incident made from Alerts takes the highest of its
  Alerts' (`critical` → `high`, `warning` → `medium`, `info` → `low`)
  until a person sets it; from then on the person's choice stays
  (`status.severityPinned`), even when a higher Alert joins. A joining
  Alert above it is still noted on the timeline.

### 3. The correlator: `core/reconcile/incidents.go`

`IncidentCorrelator` is called by the alert evaluator, synchronously, at
the three points an Alert changes: opened, reopened (a flap) and
resolved. It's in the evaluator's path, not an event subscriber, so the
evaluator knows before it queues an Alert's deliveries whether the Alert
goes into an Incident (decision 5).
- **Which Alerts make Incidents** (spec open question 3): an AlertRule
  gains `incidents` (`create`, `grouping`, `windowMinutes`). Absent, a
  `critical` rule creates and others don't, with no grouping (each Alert
  its own Incident, as Sentinel's default) and a 5-hour window for when a
  rule turns grouping on. No Project default in v1: a rule's setting, or
  the severity default.
- **Grouping** (Sentinel: alert grouping in an analytics rule's incident
  settings):
  - `none` (the default, as in Sentinel): always a new Incident;
  - `applicationEnvironment` (Sentinel: matching entities): an open
    Incident (`new` or `active`) whose Alerts are on the same Application
    and Environment;
  - `rule` (Sentinel: all alerts from the rule): an open Incident from the
    same rule.
  Only Incidents opened within the window join (Sentinel measures from the
  incident's first alert; 5 minutes to 7 days; default 5 hours, as in
  Sentinel). A `resolved` Incident whose Alert fires again goes back to
  `active` and keeps the Alert; a `closed` one never takes new Alerts.
- **Cap:** 150 Alerts per Incident (Sentinel's). The 151st opens a new
  Incident and the timeline says so.
- **The Alert side:** `AlertStatus.incidentId`. The Incident's
  `status.alerts` is the record (a copy of each Alert's rule, Component,
  Environment, severity, summary, start and resolution), so the timeline
  outlives the Alert's 30-day retention. Alerts in an Incident that isn't
  `closed` are skipped by Alert retention.
- **Concurrency:** one writer for Incidents' status, like `alertWriter`
  (re-read under a lock, retry a conflict with the API's writes twice).
  The API changes the spec, the correlator the status.
- **Platform Alerts** (no Component: the built-in disk rule) make
  platform Incidents with no owner.

### 4. The timeline is assembled on read (spec open question 4)

`GET /v1/incidents/{id}/timeline` builds it; nothing new is stored:
- **Alerts:** from `status.alerts` (joined, fired, resolved).
- **The Incident's own changes:** from its audit rows, before and after
  (status, severity, owner, classification, Alerts added or removed, the
  postmortem), with the actor and interface of each.
- **Comments:** the `IncidentComment` children.
- **Changes** (spec open question 5): audit rows in the window, from 24
  hours before `openedAt` to `closedAt` (or now), for the affected
  resources (the Components, their Applications, the Environments, the
  Deployments of those Components there, and what was added by hand) and
  the related ones (decision 8). Counted kinds: Component, Application,
  Deployment (release, promote, rollback, overrides), Secret (value
  writes only: the audit row never holds the value), Environment,
  AlertRule. Audit keeps every row today, so changes last as long as the
  Incident.
- **What a reader sees:** each entry needs read on its resource; an
  unreadable change shows its kind, time and "a resource you can't read",
  no name and no diff (criterion 9).
- **Cost:** one indexed audit query per resource (`idx_audit_log_resource`,
  kind and ID), plus a migration adding `at` to that index (0011) so the
  window is a range scan. At most 50 resources are read per timeline; the
  rest are counted. T013 measures criterion 15's 500 ms on the L480.

### 5. Notifications

- An Alert that goes into an Incident queues **no deliveries of its own**
  (spec scope 8): the Incident notifies. One that doesn't (below the
  threshold, or `create: false`) notifies exactly as today.
- An Incident notifies on **open**, **severity raised**, **reopened** (a
  resolved one whose Alert fired again; added in T005's review) and
  **resolved**,
  through the channels of the rules of its Alerts (an Incident made by
  hand: its Alerts' rules' channels, or with none, the Project's default
  channels; RP-118),
  each at its `minSeverity`
  (`high` counts as `critical`, `medium` as `warning`, `low` and
  `informational` as `info`).
- **IncidentStatus.deliveries** has the Alert's delivery shape, and the
  delivery loop (`core/reconcile/delivery.go`) sends both: the loop gets a
  second queue, and `core/notify/body.go` an Incident body (number,
  title, severity, status, Alert count, a link). Rate limits and retries
  are the loop's.
- If the correlator fails to place an Alert, the Alert notifies by itself:
  a missed Incident never means a missed alert.

### 6. Incident numbers (spec open question 7)

A store-wide sequence: migration 0011 adds `sequences (name, value)`, and
`sqlite.NextSequence(ctx, db, "incident")` hands out the next number in
its own transaction. A number is never reused, even when the create that
took it fails or the Incident is deleted. It's also the Incident's
unique key (`SetUniqueKey`). Shown as `INC-<n>`. One sequence for the
install, as Sentinel numbers per workspace.

### 7. The postmortem is part of the Incident's spec

`postmortem`: `summary`, `impact`, `rootCause`, `actions` (each `text`,
optional `owner`, `done`), at most 20 actions, 8 000 characters a field.
Written from `resolved` on, editable after `closed`. The timeline is
shown with it, not copied into it.

### 8. Affected and related resources

`status.affected` is computed when Alerts join or leave: the Components,
Applications and Environments of its Alerts, plus `spec.affected`. Related
resources are read on demand (`GET …/timeline` and the console): through
`depends-on` edges, what the affected Components depend on and what
depends on them, one step each way. They're not stored, so they follow
the graph.

### 9. Authorization (spec open question 6)

- New actions: `serendip/incidents/read`, `…/write`, `…/delete`,
  `…/comments/write`, `…/comments/delete`.
- **Incident Responder** (a new built-in role, like **Microsoft Sentinel
  Responder**, which is Reader plus `incidents/*` without delete):
  `*/read` (not logs or traces, like Reader), `serendip/incidents/write`
  and `serendip/incidents/comments/write`. No delete of Incidents or
  comments. It can't change rules, Applications or anything else
  (criterion 8).
- Reader reads Incidents; Contributor and Owner do everything. Agents can
  hold Incident Responder; their deletes need a person, as always.
- **Platform Incidents** are decided at `/`. Incident Responder at `/`
  works every Incident, as Owner at `/` reads every one.
- The status route and comments are decided at the Incident.

### 10. Routes

| Route | Action |
|---|---|
| `GET /v1/incidents` (`?status=`, `?severity=`, `?owner=`, newest first) | read (filtered) |
| `POST /v1/incidents` (by hand: title, severity, optional `alertIds`) | write |
| `GET`, `PUT`, `DELETE /v1/incidents/{id}` | read, write, delete |
| `POST /v1/incidents/{id}/status` (`{status, owner?, classification?, resolution?}`: take, resolve, close, reopen) | write |
| `POST /v1/incidents/{id}/alerts` (`{add: [...], remove: [...]}`) | write, plus read on each Alert |
| `GET /v1/incidents/{id}/timeline` | read |
| `GET`, `POST /v1/incidents/{id}/comments`; `PUT`, `DELETE …/comments/{cid}` | read, comments/write, comments/delete |

An Alert already in another open Incident is refused with 409 naming
that Incident (criterion 7). `PUT` changes title, description, severity,
owner, affected and the postmortem; status changes go through the status
route, so a client can't skip a rule by sending a whole document.

### 11. Retention (spec open question 8)

Closed Incidents older than 365 days (one setting for the install) are
removed hourly, at most 500 a pass, through policy-decided Approvals, as
resolved Alerts are (RP-071). Not per Project in v1.

### 12. Interfaces

- **CLI:** `serendip incidents list|get|create|update|delete`, `incidents
  take|resolve|close|reopen` (the status route), `incidents alerts
  add|remove`, `incidents timeline`, `incidents comments
  list|add|edit|delete`.
- **MCP:** the same operations from the catalogue.
- **Console:** an Incidents page (filters, counts by status), an
  Incident's page (status, owner, take/resolve/close, Alerts, affected
  and related resources, the timeline, comments, the postmortem), a link
  from each Alert and from a Component's page to its Incidents, and
  "Incident Responder" in Access control.

## Files

- `core/resource/incident.go` (new): the kinds, validation, transitions,
  severity mapping.
- `core/resource/alerting.go`: `AlertRuleSpec.Incidents`,
  `AlertStatus.IncidentID`.
- `core/policy/builtins.go`: Incident Responder; the actions.
- `core/store/sqlite/`: migration 0011 (sequences, the audit index),
  `NextSequence`, `AuditRowsFor(kind, id, from, to)`.
- `core/reconcile/incidents.go` (new): the correlator, the writer,
  retention. `alerts.go`: calls into it; Alert retention skips Alerts in
  open Incidents. `delivery.go`: the second queue.
- `core/notify/body.go`: the Incident body.
- `api/incident_handler.go` (new), `api/incident_timeline.go` (new),
  `api/authz.go` (routes, `nestedPaths`), `api/catalog/`.
- `cmd/serendipd/`: wiring. `cmd/serendip/`: nothing beyond the
  catalogue unless a convenience command needs it.
- `ui/src/screens/Incidents.tsx` (new), `Alerts.tsx`, `Components.tsx`,
  the navigation, `lib/permissions`.
- Docs: ADR 0026, `operations.md`, `resource-model.md`,
  `authorization.md`, `cli-and-mcp.md`, build-vs-adopt, risk register.

## Risks

- **Timeline cost** grows with the audit log. The index (0011) and the
  50-resource cap bound it; T013 measures it.
- **Two writers** (the correlator and the API) on one Incident: status vs
  spec split, plus retries on conflict.
- **A correlator failure** must never lose an alert notification
  (decision 5's fallback), tested.
- **Alerts kept for open Incidents** can grow if an Incident is never
  closed. Bounded by the 150 cap per Incident.
- **The audit log's own growth** isn't this spec's; it already has no
  retention (logged).

## Not done (spec "Out")

AI diagnosis and recommendations (spec 029); runbooks and actions from an
Incident; Sentinel's incident tasks (the postmortem's action items cover
follow-ups), labels beyond the generic metadata ones, group owners, and
classification sub-reasons (a closing comment covers them); on-call, paging and escalation; external ticketing; merging
and splitting; SLOs, status pages and ranking changes; alert processing
rules; a Project default for incident settings; re-opening a `closed`
Incident from a new Alert (Sentinel's option).

## Acceptance criteria → tasks

| Criterion | Tasks |
|---|---|
| 1–3 (open, grouping, threshold) | T004, T005, T011, T012 |
| 4 (lifecycle) | T002, T007, T011 |
| 5, 6 (changes, related) | T008, T011, T012 |
| 7 (by hand) | T007, T011 |
| 8, 9 (roles, what a reader sees) | T003, T008, T011 |
| 10 (postmortem) | T002, T007 |
| 11 (deletes, retention) | T006, T011 |
| 12 (numbers) | T003, T011 |
| 13, 14 (parity, agents) | T009, T010, T012 |
| 15 (lightweight) | T013 |
