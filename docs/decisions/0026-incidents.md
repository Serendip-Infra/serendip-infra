# ADR 0026: Incidents are native, made from Alerts by the evaluator, with a timeline read from the audit log

Status: Accepted
Date: 2026-11-29

## Context

Spec 024 built Alerts: a rule fires, an Alert opens, channels are
notified. Nothing groups related Alerts, gives a problem an owner, keeps
notes, or records what was learnt. `operations.md`'s lifecycle (Alert →
Incident → Diagnosis → Recommendation → Approval → Action → Verification
→ Postmortem) needs its second step, and spec 029 (AI diagnosis) needs
something concrete to diagnose: the Alerts, the affected resources and
what changed before the problem began.

`capability-model.md` already says Incidents are native, with external
ticketing (Jira, ServiceNow, Zammad, GLPI) as optional providers later.

Azure has two references (checked on Microsoft Learn, 2026-11-29):
- **Microsoft Sentinel incidents**: severity High/Medium/Low/Informational;
  status New/Active/Closed; an owner; a classification required to close;
  a sequential incident number; comments (30 000 characters, 100 per
  incident, edited by their author, deleted with Contributor); alert
  grouping set on the analytics rule (off by default; by matching
  entities or all alerts from the rule; a window of 5 minutes to 7 days,
  default 5 hours; at most 150 alerts per incident); the **Microsoft
  Sentinel Responder** role (Reader plus `incidents/*`, without delete).
- **Azure Monitor issues** (AIOps): title, severity, state, related alerts
  and resources, action groups notified on create and on a severity or
  status change. Made by Copilot investigations, which is spec 029's
  ground.

## Decision

### 1. Two native kinds: `Incident` and `IncidentComment`

Azure analogue: a Sentinel incident and its comments.
- An `Incident` belongs to a Project, or to the platform (no owner) for
  platform Alerts and Incidents made at `/`.
- **Its spec is what people set:** title, description, severity, status,
  owner, classification (with an optional comment), resolution,
  resources added by hand, and the postmortem.
- **Its status is what the server sets:** the number, a copy of each
  Alert's details, the affected resources, timestamps, deliveries.
- `IncidentComment` is owned by its Incident: plain text, the author set
  by the server, Sentinel's limits.
- Retention: closed Incidents go after 365 days, through Approvals, as
  resolved Alerts do. Affected resources are computed from the Alerts plus
  those added by hand; related ones are read from the graph when needed.
- Everything through the API, CLI, MCP and console (constitution 7).

### 2. The lifecycle has one rule set, in `core/resource`

New → Active → Resolved → Closed, and reopening. Status changes go
through their own route, so a whole-document update can't skip a rule.
- **Resolved** (Serendip's addition) needs a resolution summary, and is
  refused while an Alert fires unless a reason is given: `operations.md`'s
  Verification step.
- **Closed** needs a classification, as in Sentinel; a high-severity true
  positive also needs a postmortem: `operations.md`'s Postmortem step.
  Only a false or benign positive closes straight from New or Active
  (nothing to fix); the postmortem is written from Resolved on.
- **Severity** follows the Alerts (critical → high, warning → medium,
  info → low) until a person sets it; then the person's choice stays.

### 3. The alert evaluator places Alerts, synchronously

A correlator is called in the evaluator's path when an Alert opens,
reopens or resolves, so the evaluator knows before queuing an Alert's
own notifications whether an Incident will notify instead.
- **Settings on the AlertRule** (Sentinel: the analytics rule's incident
  settings): whether its Alerts create Incidents (default: critical rules
  do), and grouping: `none` (the default, as in Sentinel),
  `applicationEnvironment` (Sentinel: matching entities) or `rule`
  (Sentinel: all alerts from the rule), within a window of 5 minutes to 7
  days (default 5 hours).
- **150 Alerts per Incident**, as Sentinel; the next opens a new one.
- **An Alert in an Incident doesn't notify by itself;** the Incident does,
  on open, on a severity rise, on reopening and on resolution (Azure Monitor issues
  notify their action groups on the same events). If placing fails, the
  Alert notifies as before: a missed Incident never loses an alert.

### 4. The timeline is assembled on read

Nothing new is stored for it. It's read from the Incident's Alert
copies, its own audit rows, its comments, and the audit rows of the
affected and related resources (one `depends-on` step each way) from 24
hours before it opened. A change to a resource the reader can't read is
shown without its details.

### 5. Incident numbers come from a store sequence

A `sequences` table hands out numbers that are never reused, even after
a failed create or a delete. One sequence per install, as Sentinel
numbers per workspace.

### 6. Incident Responder

A built-in role, like Microsoft Sentinel Responder: everything Reader
has, plus `serendip/incidents/write` and
`serendip/incidents/comments/write`. No deletes, and nothing outside
Incidents.

## Alternatives rejected

- **Incidents as an external ticketing provider only.** `capability-model.md`
  makes them native; spec 029 needs them in the resource graph.
- **Correlating from events after the fact.** The Alert's notifications
  would already be queued, so a burst would still send one message per
  Alert.
- **A stored timeline table.** It would duplicate the audit log, and
  every new kind of change would need writing twice. Reading the audit
  log on demand costs one indexed query per resource (an index on time
  is added).
- **Grouping on by default.** Considered for small teams; Sentinel's
  default (off) was kept, and a rule turns it on (the user's choice).
- **Copying Sentinel's tasks, labels, group owners and classification
  reasons.** The postmortem's action items, metadata labels and a closing
  comment cover them in v1.

## Consequences

- An Alert in an Incident that isn't closed is kept past the 30-day Alert
  retention; closed Incidents are removed after a year through Approvals.
- The timeline's cost grows with the audit log, bounded by the index and
  a 50-resource cap (measured in spec 028 T013).
- Spec 029 reads Incidents, their timelines and comments (as data, never
  instructions).

## Revisit

- When external ticketing providers are added (the Ticketing capability).
- If the timeline is too slow on a node with a large audit log.
- If teams want a Project default for incident settings.
