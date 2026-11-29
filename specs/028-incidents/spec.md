# Spec 028: Incidents

Status: Approved, 2026-11-29.

Epic #69. The PRD's Phase 5, the second step of the lifecycle in
`operations.md`:

```
Alert → Incident → Diagnosis → Recommendation → Approval → Action → Verification → Postmortem
```

Spec 024 built Alerts. This spec builds the **Incident**: a record people
work, made from Alerts or by hand, with an owner, a status, a timeline
and a postmortem. Spec 029 (AI diagnosis) builds Diagnosis and
Recommendation on top of it, so the Incident must already carry what
diagnosis needs: the Alerts, the affected resources and what changed
before it started.

**The Azure model.** Azure Monitor alerts carry a user response (New,
Acknowledged, Closed) but have no incident of their own. The Azure
incident is **Microsoft Sentinel's**, and it's the shape this spec
follows:
- an incident made from alerts by the rule that raised them, with **alert
  grouping** (alerts that match within a time window join one open
  incident);
- a **severity** (High, Medium, Low, Informational), a **status** (New,
  Active, Closed), an **owner**, **comments**, the related **alerts and
  entities**, and a **classification** on close (true positive, benign
  positive, false positive, undetermined);
- an **incident number** people quote;
- the **Microsoft Sentinel Responder** role, which can work incidents
  without changing anything else.

Serendip departs from Sentinel in two places, both from `operations.md`:
a **Resolved** step between Active and Closed (the symptom is gone, the
write-up isn't done), and a **postmortem** on the Incident. Sentinel
leaves both to ticketing tools.

## Problem

- **Alerts aren't work items.** An Alert says a rule fired. When three
  rules fire on one Application in a minute, there are three Alerts and
  three notifications, and nothing that says "this is one problem, Ana
  is on it".
- **No one owns a problem.** An Alert can be acknowledged, but there's no
  owner, no status beyond firing or resolved, and no place for notes.
- **What changed is the first question, and it's hard to answer.**
  Deployments, releases, configuration and secret rotations are in the
  audit log. Nothing puts the ones that touched the affected resources
  next to the problem.
- **Nothing is learnt.** When an Alert resolves, its record says so.
  Nothing records what caused it, what was done, or what should change.
- **AI diagnosis (spec 029) has nothing concrete to work on.**
  `ai-operations.md` gives AI "the Incident itself (symptoms, severity,
  affected resources)" and "recent changes". Neither exists.

## Scope

### In

1. **An `Incident` resource** (Sentinel: an incident). It belongs to a
   Project, or to the platform for platform alerts (the built-in disk
   rule). It has:
   - a **title** and a **description**;
   - a **severity**: `high`, `medium`, `low` or `informational`;
   - a **status**: `new`, `active`, `resolved` or `closed`;
   - an **owner** (a principal), optional;
   - an **incident number**, unique in the install and never reused,
     shown as `INC-<n>`;
   - its **Alerts**, its **affected resources** and its **timeline**
     (below).
2. **Made from Alerts** (Sentinel: an analytics rule's incident
   settings). An AlertRule says whether its Alerts create Incidents, at
   what Alert severity and above, and how they're **grouped**: a firing
   Alert joins an open Incident (status `new` or `active`) from the same
   rule, or from any rule on the same Application and Environment, within
   a grouping window. Otherwise it opens a new Incident. Creating is on
   by default for `critical` Alerts; grouping is off by default, as in
   Sentinel (each Alert its own Incident), and a rule turns it on. An
   Alert that reopens joins the Incident it was in, if that's still
   open. (Amended 2026-11-29 with the plan: grouping and its 5-hour
   window follow Sentinel's defaults.)
3. **Made by hand.** A person creates an Incident, blank or from one or
   more Alerts, and can add Alerts to an open Incident or remove them.
   An Alert is in at most one Incident.
4. **Status and its rules.**
   - `new` → `active` when someone takes ownership or changes the status.
   - `active` → `resolved` when the person resolving says the impact has
     stopped, with a resolution summary. Resolving is refused while any of
     its Alerts is still firing, unless the person says why
     (`operations.md`'s Verification: the symptom must be gone).
   - `resolved` → `closed` with a **classification** (`truePositive`,
     `benignPositive`, `falsePositive`, `undetermined`). A `high`
     Incident that's a true positive needs a postmortem to close.
   - **Reopening:** a `resolved` Incident whose Alert fires again goes
     back to `active` on its own. A person can reopen a `closed` one.
   - Severity, title, description and owner can change at any time
     before `closed`.
5. **Affected resources** (Sentinel: entities). The Components,
   Applications and Environments of its Alerts, plus what's added by
   hand. The resource graph (`depends-on`) adds what those depend on and
   what depends on them, marked as related, not affected.
6. **The timeline.** One ordered list, written by the server:
   - Alerts joining, leaving, firing again and resolving;
   - status, severity, owner and classification changes, with who made
     them;
   - comments (Sentinel: comments), plain text, written by people and
     by agents;
   - **changes** to the affected and related resources, from the audit
     log: deployments, releases, promotions, configuration, secret
     variables and secret value writes. That's the window before the
     Incident started (by default 24 hours) and everything during it, so
     a fix made through the ordinary routes shows up too. A change
     shows what was changed and by whom, never a Secret value.
7. **A postmortem** on the Incident: summary, impact, root cause, what
   was done (the timeline is included), and action items (text, each
   with an optional owner and done flag). It can be written from
   `resolved` onwards, and edited after closing.
8. **Notifications.** Opening an Incident, a severity change and
   resolving one notify the Project's channels (spec 024's; Azure: an
   action group), at the channel's `minSeverity`. Alerts grouped into an
   open Incident stop notifying one by one, so a burst is one message.
9. **Authorization** (Azure RBAC):
   - new actions `serendip/incidents/{read,write,delete}` and
     `serendip/incidents/comments/write`;
   - **Reader** reads Incidents; **Contributor** and **Owner** do
     everything;
   - a new built-in **Incident Responder** role (Sentinel Responder): read
     Incidents and the resources they affect, take ownership, change
     status and severity, comment, write the postmortem. It can't change
     alert rules, Applications or anything else;
   - an Incident's affected resources and changes are shown only as far
     as the reader may read them.
10. **Deletes and retention.** Deleting an Incident goes through an
    Approval (ADR 0016). Its Alerts stay. Closed Incidents are kept for a
    retention period (by default a year), then removed through the same
    path as resolved Alerts (RP-071).
11. **Interface parity** (constitution 7): API, CLI, MCP and console. The
    console gets an Incidents list (filter by status, severity and
    owner), an Incident page (status, owner, Alerts, affected resources,
    timeline, comments, postmortem), and links from Alerts and Components
    to their Incidents.
12. **Agents.** An AI agent can read Incidents, comment and change
    status within its roles, like a person. Resolving and closing work
    the same for it. Diagnosis is spec 029's.
13. **Docs:** an ADR for the Incident model, `operations.md`,
    `resource-model.md`, `authorization.md`, `cli-and-mcp.md`,
    build-vs-adopt and the risk register.

### Out

- **AI diagnosis and recommendations:** spec 029. This spec leaves room
  for them (the timeline, affected resources and changes are what 029
  reads) but adds no AI field.
- **Runbooks and remediation actions** started from an Incident: spec
  029 (recommendations name runbook steps). Fixes made through the
  ordinary routes during an Incident show up in its timeline.
- **On-call schedules, paging and escalation:** deferred by
  `operations.md` ("integrate/provider initially").
- **External ticketing** (Jira, ServiceNow, Zammad, GLPI): the Ticketing
  capability's `external` providers, later. Incidents are native, as
  `capability-model.md` says.
- **Merging and splitting Incidents** (Sentinel has merge): moving Alerts
  between Incidents covers it for v1.
- **SLOs, status pages and correlation scoring** ("the strongest
  correlation is …"): the timeline lists changes in order, it doesn't
  rank them. Ranking is diagnosis.
- **Alert processing rules** (Azure's suppression and routing rules):
  silences (spec 024) stay the way to quiet a rule.

## Affected resources and capabilities

- **New kind:** `Incident` (Project-owned or platform-wide), with its
  timeline and postmortem.
- **Changed:** `AlertRule` gains incident settings; `Alert` gains the
  Incident it's in.
- **Capabilities:** Observability (unchanged; its Alerts feed Incidents),
  Notifications (spec 024's channels and sender), Authorization (new
  actions, the Incident Responder role), Audit (the timeline's changes
  come from it, and every Incident change is audited), Approvals
  (delete, retention).
- **Resource graph:** read for related resources.
- **Interfaces:** `/v1/incidents` (with comments, Alerts, status and
  postmortem routes), CLI, MCP tools, console.

## Acceptance criteria

Run on a real cluster (kind, then the L480) unless a unit test is named.

1. **An Alert opens an Incident.** A critical rule that fires on a
   Component opens one Incident (`new`, severity `high`), lists the Alert
   and the Component, Application and Environment as affected, and
   sends one notification for the Incident.
2. **Grouping.** With grouping by Application and Environment turned on
   for both rules, a second rule firing on the same Application and
   Environment inside the window joins the same Incident and sends no
   notification of its own. With the default (no grouping), it opens its
   own Incident. One firing after the window, or on another
   Environment, opens a new Incident. Unit-tested and checked live.
3. **Below the threshold.** A `warning` Alert from a rule with the default
   settings opens no Incident, and its notification is unchanged.
4. **Lifecycle.** Taking ownership makes it `active`. Resolving is
   refused while an Alert fires, unless a reason is given. A `resolved`
   Incident whose Alert fires again goes back to `active`. Closing needs a
   classification, and a `high` true positive needs a postmortem.
   Every change is on the timeline with who made it, and audited.
   Unit-tested.
5. **What changed.** A Deployment rolled to a new release 10 minutes
   before the Alert, and a Component edited during the Incident, both
   appear in its timeline with who did them. A change to an unrelated
   Component doesn't. A secret value write appears without its value.
6. **Related resources.** For a front end that depends on an API, an
   Incident on the front end lists the API as related, and the API's
   changes appear in the timeline.
7. **By hand.** A person creates an Incident from two Alerts, adds a
   third, removes one. An Alert already in another open Incident can't
   be added (409, naming the Incident).
8. **Incident Responder.** A principal with only Incident Responder on
   the Project can take ownership, comment, resolve and write the
   postmortem, and gets 403 editing the alert rule or the Component.
   A Reader can read but not comment. Someone with no role in the Project
   doesn't see its Incidents. Unit-tested.
9. **What a reader sees.** A change to a resource the reader can't read
   appears without its details. Unit-tested.
10. **Postmortem.** Written on a resolved Incident, it holds its fields
    and the timeline, and stays editable after closing.
11. **Deletes and retention.** Deleting an Incident leaves an Approval and
    keeps its Alerts. A closed Incident past retention is removed by the
    retention pass. Unit-tested.
12. **Numbers.** Incident numbers are unique and never reused, also after
    a delete and a `serendipd` restart. Unit-tested.
13. **Parity.** Listing, viewing, creating, ownership, status, comments,
    Alerts and the postmortem work through the API, CLI, MCP and console.
14. **Agents.** An agent with Incident Responder comments and resolves
    through MCP; its changes are on the timeline as the agent's, audited.
15. **Lightweight** (constitution 4): no new pods, no new Go dependency
    (or an ADR), and `serendipd` idle RSS within a few MiB of today's
    (27.75 MiB on the L480, spec 027 T012). Building the timeline for an
    Incident with 50 Alerts and 200 changes answers in under 500 ms on
    the L480.

## Open questions (for the plan)

**All answered in `plan.md` (2026-11-29):** 1 → decision 2 (the mapping as
proposed; a person's severity sticks), 2 → decision 3 (grouping off by
default and a 5-hour window, as Sentinel), 3 → decision 3 (on the
AlertRule; no Project default in v1), 4 → decision 4 (assembled on read
from the audit log), 5 → decision 4 (the kinds listed there; 24 hours
before), 6 → decision 9 (decided at `/`; Incident Responder at `/` works
every Incident), 7 → decision 6 (one sequence per install), 8 → decision
11 (365 days, not per Project), 9 → decision 1 (30 000 characters, 100
per Incident, author-only edit, delete with Contributor, data not
instructions).

1. **Severity mapping.** Alert `critical` → `high`, `warning` → `medium`,
   `info` → `low`, and an Incident's severity is the highest of its
   Alerts' until a person sets it. Confirm, and whether a person's
   setting sticks when a higher Alert joins.
2. **Grouping defaults.** The window (Sentinel's default is 5 hours; one
   hour is proposed here), and whether grouping by Application and
   Environment is on by default or only by rule.
3. **Where the incident settings live:** on the AlertRule (Sentinel: on
   the analytics rule), with a Project default for new rules.
4. **The timeline's storage:** its own rows, or derived from the audit log
   and Alert history when read. Audit retention decides how long changes
   last.
5. **The "changes" kinds:** which audit actions count as a change, and
   the window before the Incident (24 hours proposed).
6. **Platform Incidents:** who reads them (Owner at `/`, like the built-in
   disk rule's notifications) and whether Incident Responder at `/` sees
   every Project's.
7. **Incident numbers:** one sequence for the install (Sentinel: per
   workspace) kept in the store.
8. **Retention:** the default period, and whether it's per Project.
9. **Comments:** the size limit, whether they can be edited or deleted
   (Sentinel: edit and delete your own), and that they're never treated
   as instructions by spec 029's AI (they're data).
