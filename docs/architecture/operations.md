# Operations

Serendip owns incident, alerting, and SLO semantics natively — this is one
of the areas the project is explicitly meant to differentiate on, rather
than embed a third-party ITSM/observability product wholesale
(`capability-model.md`'s native/external split).

## Incident lifecycle

```
Alert → Incident → Diagnosis → Recommendation → Approval → Action → Verification → Postmortem
```

- **Alert** — a single detected anomaly (metric threshold, log pattern,
  synthetic check). Built in spec 024: "Alerts (spec 024)" below.
- **Incident** — one or more correlated Alerts, triaged with a severity and
  affected-resource set. First-class Serendip resource (`resource-model.md`).
- **Diagnosis** — AI or human analysis of probable cause, using the
  resource graph and recent-change history (see below). Built in spec 029
  as an Investigation: "AI diagnosis (spec 029)" below.
- **Recommendation** — a proposed remediation, often referencing a Runbook.
  Built in spec 029 as an Investigation's recommendations, each
  `suggested` until a person applies or dismisses it.
- **Approval** — required before any non-pre-approved action executes
  (constitution 5).
- **Action** — the executed remediation, always via
  `AI → Serendip Action → Policy → Provider → Execution` (never direct
  infra access). In v1 a person applies it, as themselves.
- **Verification** — confirms the action actually resolved the symptom
  before the Incident is closed.
- **Postmortem** — recorded root cause, timeline, and action taken, once
  resolved.

### Incident shape (the target, illustrative)

The built Incident is in "Incidents (spec 028)" below; its numbers are
`INC-<n>` and its severities `high` to `informational`. This sketch is
where spec 029 took it: diagnosis and proposed actions on top. What was
built differs: confidence is a category (`high`, `medium`, `low`), never
a number like `0.91`, and the diagnosis is an Investigation record, not
a field ("AI diagnosis (spec 029)" below).

```yaml
Incident:
  id: INC-2026-001
  severity: SEV2
  service: payments
  environment: production
  detected_by: [metric, log, trace]
  symptoms:
    - HTTP 500 increased
    - DB latency increased
  # Not built in this form: the diagnosis is an Investigation record
  # (confidence high/medium/low, never a number) and its recommendations
  # are applied by a person; see "AI diagnosis (spec 029)".
```

This structure is what makes AI diagnosis operate on something concrete
rather than free text — see `ai-operations.md`.

## Alerts (spec 024)

The first step of the lifecycle is built: alert rules, Alerts and
notification channels. Incidents and correlation are spec 028's
("Incidents (spec 028)" below); runbooks are not built yet.
`serendipd` evaluates every rule itself and sends every notification
through one validating client (ADR 0022). OpenChoreo's alerting path,
Alertmanager and the Prometheus Operator aren't used. Design detail:
`specs/024-alerts/plan.md`.

### Rules

An `AlertRule` is owned by a Component or an Application, with an
`environmentId`. Its spec is a `condition`, a `severity` (`info`,
`warning`, `critical`), a `summary`, its `channelIds` (or the Project's
default channels when empty), an `interval` (1–60 minutes, default 1) and
`enabled`.

| Condition | Data | Fires when |
|---|---|---|
| `metric`: `cpu` or `memory`, as `value` (millicores or MiB), `percentOfRequest` or `percentOfLimit`; `above`; `for` | the metrics adapter | every point in `for` is above |
| `restarts`: `above` within `window` | kube-state-metrics' restart counter through Prometheus (max − min per container, summed) | the count is above |
| `logMatch`: `text`, `above` (at most 999, RP-073) within `window` | the logs adapter's `total` | more lines match |
| `requestErrorRate`: `abovePercent`, `minRequests` within `windowMinutes` (spec 025) | Hubble's request metrics through Prometheus, 5xx over all, server side | the rate is above, with at least `minRequests` |
| `requestLatency`: `percentile` 95 or 99, `aboveMs` within `windowMinutes` (spec 025) | Hubble's latency histogram (interpolated in its buckets, RP-085) | the percentile is above |
| `traceErrors`: `above` within `windowMinutes` (spec 025) | the stored traces, `count(DISTINCT trace_id)` with an error | more traces failed |
| `packageDisk`: `percentOfBudget` | the package's `usage` | built-in only |

The three request and trace conditions need their source: on a CNI
without request metrics, or without the tracing package, the rule reads
`ConditionRefused` with the reason (`networking.md`).

- **Every query is Serendip's,** a fixed template filled from validated
  IDs, scoped by all three OpenChoreo UIDs. There's no query language.
- **The evaluator** (`core/reconcile/alerts.go`) ticks every 15 s, runs
  at most 2 queries at once (20 s each), and caps an install at 200
  enabled rules with a 1-minute floor. Next runs count from the due
  time, not the tick.
- **Status:** `active` with its reason (`PackageNotReady` while the
  observability package isn't Ready), `lastEvaluated` and `lastValue`,
  `silence` (who, why, until, at most 30 days), and an `Evaluating`
  condition. A query error, a refused condition or no data
  (`QueryFailed`, `ConditionRefused`, `NoData`) sets the condition and
  never changes an Alert. Values are held in memory and written on a change, with an
  hourly refresh of `lastEvaluated`; the API answers the live time
  (RP-080).
- **The built-in disk rule** (`observability-disk`, warning at 85% of the
  budget) is created when the package becomes Ready, notifies the
  platform's default channels, and can be silenced, retuned or disabled
  but not deleted (409). It goes with the package, so removal needs
  `cascade=true`.

### Alerts

An `Alert` is written only by `serendipd` and owned by its rule; there's
no generic write or delete route.
- **Folding:** the fingerprint is `rule|component|environment`, or
  `rule|node/<id>|` for a `nodeHealth` rule's Alert, which names its
  Node (`nodeId`) and no Component or Environment. While it fires,
  evaluations update the one Alert; a firing within 5 minutes of its
  last resolution reopens the same Alert, so a flapping rule is one
  record.
- **Status:** `state` (`firing` or `resolved`), `startedAt`, `resolvedAt`
  with its reason (`clear`, `ruleDeleted`, `packageRemoved`,
  `componentGone`, `ruleDisabled`, `nodeGone`), `value` and
  `threshold`, `acknowledged` (who, when), and up to 20 `deliveries`.
- **A `logMatch` Alert records the count,** never the log lines.
- **`nodeHealth` (spec 031):** reads Serendip's own Node records, never
  the observability package, so it fires with that package removed. It
  watches one Node, or every Node in the cluster (joined or draining),
  one Alert each. The value is the whole minutes the Node's `Healthy`
  condition has been False, and it fires at `forMinutes`. A Node that is
  removed or leaving resolves its Alert as `nodeGone`. `Healthy`
  Unknown (or not set yet) is no data, which never resolves an Alert.
  The rule reads `NodeGone` or `NotJoined` when there's nothing to
  watch. The delay adds up: 90 s of missed heartbeats (or the cluster's NotReady), the Node
  reconciler's 30 s requeue, then `forMinutes`, then the rule's interval.
- **Retention:** resolved Alerts older than 30 days are removed hourly,
  at most 500 a pass, through one policy-decided Approval per rule
  (RP-071).

### Channels and delivery

| Type | Settings | Secrets |
|---|---|---|
| `telegram` | `chatId`; the host is always `api.telegram.org` | `botTokenSecretId` (the whole credential, RP-069) |
| `email` | `smtpServerId`, `to` (at most 20) | the SMTP server's username and password |
| `webhook` | `url`, or `urlSecretId` when the URL holds a token (only its host is stored) | `signingSecretId` (optional) |

- **A channel** is platform-wide or owned by a Project, with a
  `minSeverity` (default `info`) and `default`. An `SMTPServer`
  (platform-only: `host`, `port`, `tls` of `starttls` or `implicit`,
  `from` and its two Secrets) is a relay Projects use without holding
  its credentials. A Gmail app password or Brevo works; a mail server on
  the laptop doesn't.
- **The sender** (`core/notify`) checks the address actually dialed and
  refuses loopback, unspecified, private (RFC 1918, ULA), link-local,
  CGNAT, multicast, broadcast and the cluster's own pod, Service and node
  ranges (RP-076), for IPv4, IPv6 and IPv4-mapped IPv6. It follows no
  redirects, uses no proxy, needs TLS 1.2 or later and pools no
  connections. The check runs at save, at test send and at every
  delivery. Only an Owner can set `allowPrivateDestination` (an in-house
  LAN receiver; the cluster's ranges and loopback stay refused) or
  `allowPlainHTTP`, each with a reason.
- **Delivery** (`core/reconcile/delivery.go`) keeps pending deliveries on
  the Alert, so a restart resumes them. Up to 5 attempts, waiting 10 s,
  30 s, 1 min and 5 min; a 4xx other than 408 or 429 isn't retried. A 429's
  `Retry-After` (Telegram's `retry_after`) is honoured up to 15 minutes.
  At most one send a second per channel, and 20 a minute to a Telegram
  group; when more are queued, Telegram and email get one digest.
- **Recorded on each delivery,** so "why wasn't I told" has an answer:
  `pending`, `sent`, `failed` with its host-only error, `silenced`, or
  `belowMinSeverity`. Silences suppress deliveries, not Alerts.
- **Alert content leaves the machine** (RP-070): the summary, names,
  values and a console link, never log lines. The channel form says so.

### The bodies

**Telegram** (`sendMessage`, HTML). A firing is:
- a bold first line, "🔴 FIRING · critical" (🟠 warning, 🔵 info);
- the Component in bold, then "Environment · Project";
- a detail line: the value against the threshold, and when it started;
- "Summary: <summary>";
- an italic footer, "Rule <name>";
- a "View in console" URL button.

A resolution is one line, "✅ RESOLVED · Component · Environment ·
Project", plus its detail (how long it lasted), sent as a reply to the
firing. A test is "🧪 TEST". A `localhost` console URL can't be a button,
so the link goes in the text. Every value is HTML-escaped.

**Email:** the subject "[CRITICAL] firing: <summary>" or "[RESOLVED]
<summary>", a plain-text and an HTML part with the same fields and the
link, and `Message-ID`/`In-Reply-To` so the resolution threads under the
firing.

**Webhook, `serendip.alert.v1`:** a `POST` with
`Content-Type: application/json`, `X-Serendip-Event` (`firing`,
`resolved` or `test`), `User-Agent: serendip-notify/1`, one body per
Alert (never a digest):

```json
{
  "version": "serendip.alert.v1",
  "event": "firing",
  "alert": {
    "id": "…", "rule": "checkout-memory", "severity": "critical",
    "summary": "checkout memory above 400 MiB", "state": "firing",
    "project": "shop", "application": "storefront",
    "component": "checkout", "environment": "production",
    "startedAt": "2026-11-15T12:25:39Z",
    "value": 412.5, "threshold": 400,
    "consoleUrl": "https://…/alerts/…"
  }
}
```

`project`, `application`, `component`, `environment`, `resolvedAt` and
`consoleUrl` are left out when empty; times are UTC. The shape is fixed
for `v1`: a change to it is a new version, never people's templates.

**The signature,** when the channel has a `signingSecretId`:

```
X-Serendip-Signature: t=<unix seconds>,v1=<hex HMAC-SHA256(secret, t + "." + raw body)>
```

A receiver recomputes the HMAC over the raw bytes it received, compares
in constant time, and refuses a `t` more than a few minutes old (a
replay). `docs/guides/alert-integrations.md` has a working check.

### Heartbeat

One platform `Heartbeat` (`PUT /v1/heartbeat`, Owners) sends `GET` or an
empty `POST` to an outside monitor's URL (a Secret) every 1–10 minutes,
through the same checked client. **It sends only while Serendip can
alert:** the evaluator ticked within 2 minutes, the delivery loop ran and
the store answers. Otherwise it sends nothing, and the monitor's own
timeout raises the alarm; it never sends a "fail". It proves Serendip
can alert, not that a message reached a person (RP-074). The monitor
must not run on the same machine (the guide).

### Where to use it

- **API:** `/v1/alertrules` (CRUD, `…/silence`, `…/unsilence`),
  `/v1/alerts` (list with filters and `limit`, `summary`, get,
  `…/acknowledge`), `/v1/notificationchannels` (CRUD, `…/test`),
  `/v1/smtpservers`, `/v1/heartbeat` (`PUT`, `GET`, `DELETE`, `…/test`),
  and `POST /v1/secrets/{id}/telegramchats` to find a chat ID.
  Authorization: `authorization.md` "Alerts and notifications".
- **CLI and MCP:** `docs/cli-and-mcp.md` "Alerts and notifications".
  Channel, SMTP and heartbeat writes are CLI-only.
- **Console:** Alerts on a Component's Observability tab and on an
  Application, the bell in the top bar and `/alerts`, and Settings ›
  Notifications (channels, SMTP servers, the heartbeat).

## Incidents (spec 028)

The second step of the lifecycle. An Incident groups related Alerts,
gives the problem an owner, keeps notes, shows what changed before it
began, and records what was learnt. ADR 0026; design detail in
`specs/028-incidents/plan.md`. The model is Microsoft Sentinel's
incident (severity, New/Active/Closed, an owner, a classification to
close, a sequential number, comments, alert grouping on the rule, the
Responder role). **The one departure** is a Resolved step and a
postmortem: Sentinel leaves verification and postmortems to ticketing
tools, and Serendip has none.

### The Incident

Owned by a Project, or by the platform (no owner) for platform Alerts
(the built-in disk rule) and Incidents made at `/`.
- **Spec (people set it):** `title`, `description`, `severity` (`high`,
  `medium`, `low`, `informational`), `status` (`new`, `active`,
  `resolved`, `closed`), `owner` (a principal such as `person:ana`),
  `classification` (`truePositive`, `benignPositive`, `falsePositive`,
  `undetermined`) with `classificationComment`, `resolution` (`summary`,
  `overrideReason`), `affected` (resources added by hand) and
  `postmortem` (`summary`, `impact`, `rootCause`, up to 20 `actions` with
  `text`, `owner`, `done`; 8 000 characters a field).
- **Status (the server sets it):** `number` (shown as `INC-<n>`), a copy
  of each Alert (`alerts`: rule, Component, Application, Environment,
  severity, summary, state, start, resolution, when it joined, whether
  by hand), `affected` (its Alerts' Components, Applications and
  Environments plus `spec.affected`), `severityPinned`, `openedAt`,
  `resolvedAt`, `closedAt`, `openedBy` (a rule or a principal) and
  `deliveries`. The copies keep the record after the Alerts' 30-day
  retention.
- **Numbers** come from one store-wide sequence (`sqlite.NextSequence`,
  migration 0011), never reused, even after a failed create or a delete.
- **Comments** (`IncidentComment`, its children): plain text, at most
  30 000 characters and 100 an Incident; the author is set by the
  server, and only the author edits one. The console never renders
  them as HTML or Markdown, and they're data, never instructions to an
  AI.

### The lifecycle

`resource.ValidateIncidentTransition` holds every rule; status changes
go through `POST /v1/incidents/{id}/status`, never the whole-document
`PUT`, so a client can't skip one. A refused change is 422.

```
new ──take/owner──▶ active ──resolve──▶ resolved ──close──▶ closed
 │                    ▲                    │                  │
 └──close (false or benign positive)───────┼──────────────────▶
                      └────reopen──────────┴───────reopen─────┘
```

- **Resolve** needs `resolution.summary`, and is refused while an Alert
  fires unless `resolution.overrideReason` says why (the Verification
  step).
- **Close** needs a `classification`. A `high` `truePositive` also needs
  a postmortem with a summary and a root cause (the Postmortem step).
  Only a false or benign positive closes straight from `new` or
  `active`; the rest resolve first.
- **The postmortem** is written from `resolved` on, and stays editable
  after `closed`, the only thing that does.
- **Reopen** (`closed` or `resolved` → `active`) is open to anyone with
  write.
- **Severity** follows the Alerts (`critical` → `high`, `warning` →
  `medium`, `info` → `low`) until a person sets it; then the person's
  choice stays (`severityPinned`), and a higher Alert joining is noted on
  the timeline only.

### From Alerts to Incidents

The alert evaluator calls the correlator (`core/reconcile/incidents.go`)
in its own path when an Alert opens, reopens or resolves, before it
queues the Alert's notifications.
- **A rule's `incidents` settings** (Sentinel: an analytics rule's
  incident settings): `create` (default: only `critical` rules create
  Incidents), `grouping` and `windowMinutes` (5 minutes to 7 days,
  default 5 hours).
- **Grouping:** `none` (the default): each Alert opens its own Incident.
  `applicationEnvironment` (Sentinel: matching entities): it joins an
  open (`new` or `active`) Incident on the same Application and
  Environment, including one made by hand (RP-122). `rule` (Sentinel:
  all alerts from the rule): it joins an open Incident from the same
  rule. Only Incidents opened within the window take it.
- **A resolved Incident** whose Alert fires again goes back to `active`.
  A closed one never takes new Alerts.
- **At most 150 Alerts an Incident** (Sentinel's cap); the next opens a
  new one. An Alert is in at most one Incident (`AlertStatus.incidentId`).
- **An Alert in an Incident doesn't notify by itself;** the Incident does.
  If placing it fails, the Alert notifies as before: a missed Incident
  never means a missed alert.
- **Alert retention skips** Alerts in an Incident that isn't closed
  (RP-117).

### By hand

`POST /v1/incidents` opens one with a title and severity, optionally
with `alertIds`. `POST /v1/incidents/{id}/alerts` (`{add, remove}`) adds
or removes Alerts; one already in another Incident that isn't closed is
refused with 409, naming that Incident. A hand-made Incident notifies
its Alerts' rules' channels, or the Project's default channels when it
has none (RP-118).

### Notifications

An Incident notifies on **opened**, **severityRaised**, **reopened** (an
Alert fired again in a resolved one) and **resolved**, through the
channels of its Alerts' rules, each at its `minSeverity` (`high` counts
as `critical`, `medium` as `warning`, `low` and `informational` as
`info`). A person's resolve, reopen or higher severity notifies too. The
delivery loop sends them with the Alerts' rules: retries, rate limits,
digests and the recorded outcome per delivery.
- **Telegram and email** use the Alert layouts: "INC-7 opened: <title>",
  the Alert count and how many fire, and a link to the Incident's page.
  A resolution replies to the opening.
- **Webhook, `serendip.incident.v1`**, signed like `serendip.alert.v1`:

  ```json
  {
    "version": "serendip.incident.v1",
    "event": "opened",
    "incident": {
      "id": "…", "number": 7, "title": "checkout memory above 400 MiB",
      "severity": "high", "status": "new", "alerts": 1, "firing": 1,
      "project": "shop", "application": "storefront",
      "environment": "production",
      "openedAt": "2026-11-29T09:12:03Z",
      "consoleUrl": "https://…/incidents/…"
    }
  }
  ```

  `event` is `opened`, `severityRaised`, `reopened` or `resolved`.
  `project`, `application`, `environment`, `resolvedAt` and `consoleUrl`
  are left out when empty.

### The timeline

`GET /v1/incidents/{id}/timeline` is built on read
(`api/incident_timeline.go`); nothing extra is stored (RP-116). Oldest
first:
- the Alerts (joined, fired, resolved), from the Incident's copies and
  its audit rows;
- the Incident's own changes (status, severity, owner, classification,
  Alerts added or removed, the postmortem), with who made each and
  through which interface;
- the comments;
- **changes** from 24 hours before it opened until it closed (or now),
  from the audit log, to the affected resources (Components,
  Applications, Environments, those Components' Deployments there,
  Alert rules, what was added by hand) and the related ones, one
  `depends-on` step each way. Secrets count only for value writes, and
  status-only and label-only writes don't show.

A change to a resource the reader can't read keeps its kind, time and
change, without a name or diff (RP-120: a deleted resource's changes
are judged at `/`). At most 50 resources are read; the rest are counted
(`omittedResources`), and past 1 000 rows the answer says `truncated`.
On the L480 a timeline of 50 Alerts and 200 changes took 49.8 ms
(median; spec 028 T013).

### Retention and deletes

- **Deleting an Incident** goes through an Approval, with `cascade=true`
  for its comments. Its Alerts stay and no longer name it. Deleting a
  comment needs `serendip/incidents/comments/delete` (Contributor and
  Owner), also through an Approval.
- **Closed Incidents older than 365 days** are removed hourly, at most
  500 a pass, through policy-decided Approvals (`sqlite.PurgeClosedIncidents`),
  as resolved Alerts are.

### Where to use it

- **API:** `/v1/incidents` (list with `status`, `severity` and `owner`
  filters, newest first; create, get, update, delete), `…/status`,
  `…/alerts`, `…/timeline`, `…/comments` (list, create) and
  `…/comments/{commentId}` (update, delete). Authorization:
  `authorization.md` "Incidents".
- **CLI and MCP:** `docs/cli-and-mcp.md` "Incidents".
- **Console:** `/incidents` (counts by status, filters), an Incident's
  page (take, resolve, close, reopen; Alerts; affected and related
  resources; the timeline; comments; the postmortem), a link from each
  Alert (or open an Incident from it) and from a Component's Overview,
  and the rule form's incident settings. Incident Responder is in Access
  control's role list.

## AI diagnosis (spec 029)

The lifecycle's Diagnosis and Recommendation steps. ADR 0027; the design
is in `ai-operations.md` "AI diagnosis (spec 029)", detail in
`specs/029-ai-diagnosis/plan.md`. The model is Azure Monitor's deep
investigation on an issue.

- **An Investigation** is a child of an Incident
  (`/v1/incidents/{id}/investigations`): purpose `diagnosis` or
  `postmortem`, trigger `onDemand` or `automatic`, a window (30 minutes
  by default), an access level (`stored` or `cluster`). One is active per
  Incident; up to 20 are kept, and they go with the Incident.
- **States:** `pending` (waiting for a runner), `running` (claimed, under
  a lease), then `succeeded`, `failed` (with a reason such as `noRunner`)
  or `cancelled`.
- **The report:** root causes with confidence `high`/`medium`/`low` and
  evidence from numbered reads, excluded causes, the path of reads,
  `noRootCauseIdentified` with an outcome, recommendations. A person
  judges each cause and recommendation.
- **What a run is given up front:** the Incident, its Alerts, affected
  resources, timeline (change intelligence, below), comments, earlier
  judgements and the accepted causes of similar closed Incidents (the
  same AlertRule or Component, the last 90 days, `…/history`). Runtime,
  logs, metrics, traces and the graph it reads through tools.
- **Automatic runs:** an alert rule's `incidents.investigate` (off by
  default) starts one with each new Incident, and its result is sent
  once through the Incident's channels.
- **Chat:** an Incident's conversations, private to the person who
  started them.
- **Postmortem draft:** `…/postmortem/draft` on a resolved Incident,
  shown in the postmortem editor, saved only by the person.

### Where to use it

- **API:** `…/investigations` (start, list, get, cancel, judge, access,
  apply a recommendation), the runner's claim, renew, release and submit,
  `…/conversations`, `…/postmortem/draft`, `…/history`; `/v1/ai`
  (runners, tier, hardware), `/v1/ai/connection`, `/v1/ai/settings`,
  `/v1/ai/work`. Authorization: `authorization.md` "AI diagnosis".
- **CLI and MCP:** `docs/cli-and-mcp.md` (`serendip incidents
  investigations`, `serendip incidents chat`, `serendip ai`, `serendip
  investigate --watch`, `serendip mcp --investigate`).
- **Console:** the Investigation panel and the chat card on an Incident's
  page, **Draft with AI** on its postmortem, and Settings, AI.
- **Set-up:** `docs/guides/ai-diagnosis.md`.

## Networking (spec 025)

Design: `networking.md`, ADR 0023. What an operator does with it:

- **Which CNI runs:** `serendip networking show` (or Platform › Network
  layer) gives the plugin, version, policy enforcement and every reason
  something is unavailable, refreshed every 5 minutes.
- **Changing a cluster's CNI is a reinstall.** K3s's CNI is fixed at
  install, and `serendipd` never changes it. To move from Flannel to
  Cilium (or back): back up what the store and the platform hold,
  uninstall K3s (below), bootstrap again with `serendip-agent
  bootstrap --cni cilium|default`, and let `serendipd` re-ensure the
  platform. The new networking provider is detected on its next pass.
- **Uninstalling K3s with Cilium** (checked on the L480, 2026-11-28,
  RP-083). `k3s-uninstall.sh` leaves Cilium's links (`cilium_host`,
  `cilium_net`, `cilium_vxlan`), the route to the pod range through
  `cilium_host`, `/run/cilium` with its cgroup2 mount, BPF maps pinned
  in `/sys/fs/bpf`, about 44 iptables rules, and its CNI files. Clean up
  with:

  ```sh
  sudo /usr/local/bin/k3s-uninstall.sh
  sudo rm -f /etc/cni/net.d/05-cilium.conflist /opt/cni/bin/cilium-cni /opt/cni/bin/loopback
  sudo reboot
  ```

  The reboot clears the links, route, mounts, maps and rules; the host
  was clean afterwards. The uninstall's closing "Failed to reset failed
  state of unit k3s.service" is harmless. Move `serendipd`'s store and
  `openbao-init.json` aside before the next bootstrap: they belong to the
  old cluster.
- **Drift:** if Cilium's pinned values change (Hubble's metrics or
  export, or Envoy's retry and path settings), the facts say so. On the
  Envoy settings, request visibility is removed until they're back
  (RP-081). Re-check on every Cilium upgrade
  (`providers/networking/cilium/VERSIONS.md`).
- **Flows** (`serendip flows <deployment>`, the Component's Networking
  tab › Connections): drops first, with the policy reason. A dropped
  connection between two Components usually means the platform's
  NetworkPolicy refuses it (a missing dependency). Records are per
  minute, not per packet, kept 3 days.
- **Requests and traffic:** the Observability tab's HTTP requests block and
  the topology diagram's traffic overlay. A Component without request
  metrics says why (TCP-only, a policy shape skipped, an `external`
  CNI).
- **Traces:** install the `tracing` package (Platform › Packages), then
  redeploy a Component to give it the OTLP endpoint (`serendip traces
  list|show`, the Observability tab › Traces). Removing the package deletes
  the stored traces, through an Approval, and rolls each traced
  Component once.
- **Disk:** flows and traces share the logs store's 5 GiB and its 3-day
  retention, and count towards the built-in `observability-disk` rule
  (RP-088, RP-092).

## Secrets encryption at rest (spec 026)

Design: `secrets.md`, "Encryption at rest in the cluster". New installs
by `serendip-agent bootstrap` start K3s with `--secrets-encryption`.
Clusters installed before then keep Secrets unencrypted in the
datastore, and Serendip reports `off` for them. To turn encryption on
for a single K3s server, follow K3s's own `secrets-encrypt` guide. These
steps were run on the L480 (K3s v1.36.4+k3s1, 2026-11-28), in both
directions:

1. Back up the datastore and the key first, with K3s stopped so the
   datastore copy is consistent: `/var/lib/rancher/k3s/server/db` and
   `/var/lib/rancher/k3s/server/cred` (keep the archive 0600).
2. `sudo k3s secrets-encrypt enable` (or `disable`).
3. `sudo systemctl restart k3s`, then wait until
   `kubectl get --raw /readyz` answers `ok`. `secrets-encrypt status`
   fails with "runtime core not ready" until then.
4. `sudo k3s secrets-encrypt reencrypt --force --skip`, so Secrets
   written earlier are rewritten under the new setting (37 Secrets on
   that node).
5. `sudo k3s secrets-encrypt status` shows `Encryption Status: Enabled`
   (or `Disabled`). Its stage stayed `start` rather than
   `reencrypt_finished`, which didn't matter.

The key is in `/var/lib/rancher/k3s/server/cred/`, so back it up with the
datastore. A kind dev cluster always reads `unknown`.

**Serendip follows it** (bug #403, fixed): `serendip secrets status`
reads how the API server stores Secrets since it started (`secrets.md`),
so after step 3's restart it says `on` or `off` to match. Before the fix
it read a K3s node annotation that never changes, and said `on` after a
disable.

### Running secret variables

Design: `application-platform.md`, "Secret variables".
- **Check delivery** on the Deployment: `SecretEnvDelivered` and
  `status.secretEnvVersion` (`serendip deployments get <id>`, or the
  console's Deploy tab). Messages name the variable, Secret and key.
- **Rotate** by writing the Secret's new value (`serendip secrets value
  set <id> --data -`, or `POST /v1/secrets/{id}/value`). Every Deployment using it rolls, one
  rolling restart each (RP-098). On a full node the surge pod can wait
  Pending.
- **If OpenBao's pod restarts,** it comes back sealed. `serendipd`
  unseals it again with the stored key within a resync (spec 026 T012,
  ADR 0009). Until then Deployments whose secret variables changed read
  `ProviderNotReady`, and running pods keep their values. If it stays
  sealed, look for "uninitialized" in `serendipd`'s log: that means
  OpenBao's storage was lost, and Serendip won't initialize it again.
- **Upgrading to spec 026** gives every Component a new release, because
  the component type changed, so every Deployment that follows the
  latest release rolls once. A Deployment pinned to an older release
  doesn't roll, and reads `NeedsNewRelease` if it gains secret
  variables: deploy a newer release to it (RP-099).
- **Downgrading** to a build older than spec 026 drops secret variables
  from running pods: the type loses the property, so the pods roll
  without them until the upgrade comes back. The `<component>-secret-env`
  Secrets stay in the namespaces (RP-099).
- **Who can read the values in the cluster:** anyone with `get secrets`
  in the Environment's namespace, or a cluster-admin kubeconfig
  (RP-096). Keep the kubeconfig as guarded as OpenBao's credentials
  file.

## Cost and delivery insights (spec 030)

ADR 0028; detail in `specs/030-cost-and-delivery-insights/plan.md`. The
models are Azure Cost Management (cost analysis, budgets, forecast) and
DORA's metric definitions.

- **Three layers, never mixed:** resource units, measured (core-hours,
  GiB-hours); expenses, entered by an Owner at `/`; and money, derived
  at query time and never stored. Every figure is labelled `measured`,
  `entered`, `estimated` or `unavailable`. With no expenses an answer is
  units only, never 0.
- **Collection:** one goroutine samples every 5 minutes, UTC-aligned,
  and applies each interval in one transaction with the node's
  checkpoint, so a restart re-applies nothing and loses nothing
  measured. Gaps count as unobserved hours, never filled. It works
  without the observability package. The sampler lists pods and claims
  from the API server's watch cache (`resourceVersion=0`): K3s answered
  the same list through its datastore in 6–850 ms, the cache in 5 ms.
  The cache may trail by a moment, which a 5-minute sample doesn't
  notice.
- **Measured on the L480** (T025,
  `profiles/edge-1/bench/results/2026-12-06-spec030-cost/`): one sample
  with 50 Deployments takes 73 ms CPU and 90 ms wall (median; RP-165);
  `serendipd` idles 4.9 MiB higher than without spec 030 (RP-166); a
  simulated year's store is 10.8 MB; a Project's 30-day costs answer in
  151 ms and an Application's 90-day insights in 21 ms (median).
- **Accounting is on requests,** reconciled per interval: each holder
  gets its request × min(1, allocatable ÷ requested), and idle,
  overcommitment and non-allocatable are lines of their own, so the
  lines add up to the node's capacity. Measured use is shown beside
  requests, never charged.
- **Pricing:** a node's hourly cost (its amortized hardware, other
  linked expenses, electricity from `nodeWatts` × `kWhPrice`) is split
  between CPU and memory by `cpuWeightPercent` (50 by default).
  Storage has no cost of its own. Shared expenses (no node link) stay
  a line at `/`, never spread over Projects.
- **What each scope sees:** `/` has the platform, unattributed, idle,
  unobserved-hours, shared and no-running-node lines and the expense
  categories; a Project, Application or Environment has only its own
  Deployments, priced.
- **Budgets:** after each hour closes, every Budget is analysed for its
  month: spend, data quality and a forecast (observed + estimated gaps
  + a straight-line projection). The status is written only on change.
  Each threshold notifies once a month through the Budget's channels,
  by spec 024's delivery loop (event `thresholdCrossed`, webhook
  version `serendip.budget.v1`, never folded into a digest, counted as
  a warning for `minSeverity`). A forecast threshold never fires while
  data is insufficient.
- **Delivery insights** (per Application, in one Environment; the
  pipeline's last by default): deployment days with per-Component
  counts, change lead time (commit to Ready; median and P90, or each
  value under 5), the rollout failure rate (platform-observed) and the
  change fail rate (interventions Serendip sees) kept apart, deployment
  recovery and Incident resolution. An Incident during a release is
  context, never a failure. Records come from the API's writes,
  advanced by the Deployment reconciler; deploys before spec 030 are
  rebuilt from the audit log and not counted. Every answer lists its
  limitations. A Project's view shows its Applications side by side,
  never one blended figure.

### Where to use it

- **API:** `GET /v1/costs`, `GET /v1/costs/nodes`, `/v1/expenses`,
  `/v1/budgets`, `GET`/`PUT /v1/insights/settings`,
  `GET /v1/deliveries`, `GET /v1/insights/delivery`. Authorization:
  `authorization.md` (spec 030 rows).
- **CLI and MCP:** `docs/cli-and-mcp.md` (`serendip cost show|nodes`,
  `serendip cost expense`, `serendip cost settings`, `serendip budget`,
  `serendip deliveries`, `serendip insights delivery`). MCP reads cost
  and insights; it doesn't write expenses, budgets or settings.
- **Console:** the Costs page (overview, nodes, expenses, budgets,
  settings), a Project's Costs and Insights tabs, and the cost and
  Insights cards on an Application page.

## SLOs and error budgets

SLO/SLI/error-budget/burn-rate are first-class Serendip concepts, not just a
Grafana dashboard convention:

```
Application
├── SLO (e.g. 99.95%)
├── SLI
├── Error Budget
├── Burn Rate
└── SLO Alerts
```

The observability backend (`capability-model.md`) may *visualize* these
(e.g. via Grafana-style dashboards), but Serendip owns the semantics —
computing burn rate and firing SLO alerts is not delegated to the backend
provider.

## Change intelligence

Serendip tracks changes as first-class events and correlates them against
degradation:

```
Change (deployment, config, Terraform/Crossplane, Helm, Kubernetes,
        secret rotation, infra change)
  → Metric degradation
  → Alert
  → Incident
```

This is powered by the resource graph (`resource-model.md`): an Incident on
a Component can be correlated against the most recent Change on that
Component or its dependencies (e.g. "the strongest correlation is a
PostgreSQL connection-saturation event that began 4 minutes after
deployment #184").

## Runbooks

A Runbook is a structured, referenceable remediation procedure:

```yaml
Alert: PostgreSQL connections > 90%
Runbook:
  1. Inspect connection pool
  2. Check recent deployments
  3. Check DB CPU
  4. Check long-running queries
  5. Scale pool if approved
```

AI recommendations reference Runbook steps rather than inventing arbitrary
actions — this keeps recommendations auditable and keeps the
severity-based autonomy matrix (`ai-operations.md`) meaningful.

Not built yet: a post-GA epic (PRD, "After v1 GA"). It includes
read-only diagnostic runbooks, pre-approved scripts an investigation may
ask Serendip to run; an AI never writes or runs a script of its own
(constitution 5).

## Resource / service graph

Incident diagnosis depends on the same resource graph defined in
`resource-model.md` (`depends-on` / `runs-on` edges). Example:

```
Internet → Gateway → Frontend → API → {Redis, PostgreSQL} → Kubernetes → Node
```

When the API degrades, the graph is what lets diagnosis walk from symptom to
probable cause instead of surfacing an undifferentiated pile of alerts.

## Ticketing / ITSM

Incidents (operational, Serendip-native) and Tickets (ITSM, e.g. a customer
support request) overlap but are not the same resource. Native Incidents are
always available; ITSM systems (ServiceNow, Jira, Zammad, GLPI) are optional
providers for the Ticketing capability (`capability-model.md`) that
Serendip correlates against, rather than replaces.

## Open questions

- On-call scheduling/paging is explicitly deferred — the source material
  marks it "integrate/provider initially," not a native capability for v1.
- Security posture, vulnerability scanning, status pages, and synthetic
  monitoring are all marked "later" in the source discussion — not
  scoped for v1, not designed yet. (Cost/FinOps was too; spec 030 built
  it, "Cost and delivery insights" above.)
