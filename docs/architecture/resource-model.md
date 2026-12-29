# Resource model

Serendip's domain model is the thing every provider, profile, and UI/CLI/MCP
surface hangs off. This document describes what exists today (types) and the
conventions that apply to all of them. Field-level Go definitions live in
`core/` and `specs/001-resource-model/`; this doc stays at the architecture
level.

## Resource envelope

Every Serendip resource — regardless of type — shares one envelope:

```
Resource
├── Metadata   (id, name, labels, created/updated timestamps, owner refs,
│               resourceVersion for optimistic concurrency)
├── Spec       (desired state, type-specific)
└── Status     (observed state, type-specific fields + Conditions)
```

This follows Kubernetes API conventions deliberately (constitution 3), even
for resources that have nothing to do with Kubernetes underneath (an
`Incident` gets the same envelope as a `Cluster`).

## Hierarchy

### Organizational tree

```
Organization → Team → Project ┬→ Application → Component → Build
                              └→ Environment → Deployment ⇢ Component
```

Since spec 020 (ADR 0019), a Project is the subscription and an Environment
the resource group you deploy into. Applications sit directly under their
Project; Environments are their siblings. Before spec 020 an Application
was owned by one Environment; migration 0008 moved existing ones up.

- **Organization** — top-level tenant boundary.
- **Team** — groups humans and RBAC bindings within an Organization.
- **Project** — groups related Applications and Environments; roughly "a
  product." Its spec has a `pipeline` (`paths: [{from, to: [...]}]`, by
  Environment ID): the order releases move through its Environments.
  Serendip enforces it.
- **Environment** — a deployment target within a Project (production,
  staging, ...); carries its own capability configuration (e.g. "this
  Environment's Database is HA, that one isn't"). `production: true` marks
  it as production (spec 035 item 52): a person says so, and it only makes
  it stand out. `terminals: true` lets people open a terminal in what runs
  there (spec 035); only an Owner turns it on.
- **Application** — a deployable unit a developer thinks in terms of.
  It's pure grouping: its only spec field is `createdFrom` (spec 027),
  set by the server when a template made it.
- **Component** — a piece of an Application (e.g. `frontend`, `backend`,
  `worker`); what a workload is made from. Its spec (spec 011) has an
  `image`, `ports` (`[{name, port, expose}]`), a plain `env` map and, since
  spec 020, `dependencies` (`[{component, port, env}]`: calls to other
  Components of the same Application). It is owned by exactly one
  Application, and its name is unique within it (409 naming the other;
  the store's unique key backs it, bug #399). It runs nowhere by itself: it's `Released` once its current
  spec is a release.
  - **`createdFrom`** (spec 027, on Applications and Components):
    `resource.TemplateOrigin`, the template's ID and name, the version's
    label and ID, who, when and the parameters used. Only the template
    path sets it: a client's create with it is 400, and an update must
    keep it. It's a field, not an edge, so it survives the template's
    delete. Detail: `templates.md`.
  - **Since spec 022 it has exactly one of `image` or `source`.**
    `source` is `repository` (HTTPS or SSH), `branch` (default `main`),
    `path` (default `.`), `dockerfile` (default `Dockerfile`) or
    `homePage` (a plain website, without a Dockerfile),
    `credentialSecret` (a Secret's ID) and `autoBuild`. Its values reach
    a build script, so `ValidateComponentSource` holds them to a plain,
    shell-inert grammar. It needs the build capability ready.
  - **A source Component's status** has `image`: the newest successful
    build of its current source (or, until that exists, of an earlier
    one), which its releases and Deployments use. It reads
    `WaitingForBuild` with no successful build, and has `Built` and,
    with auto-build on, `AutoBuild` conditions.
- **Build** (spec 022) — one build of a Component's source into an
  image, owned by exactly one Component, so the Component's scope governs
  it and it goes with the Component. Its spec is an optional full
  `commit` (empty: the branch's head) and `cancel`. Its status has the
  phase (`Queued`, `Running`, `Succeeded`, `Failed`, `Cancelled`), the
  commit built, the image, start and finish times, steps, and the
  Component's source as it was when the build was first seen. Triggering
  is creating one, by a person, an agent, or `system:auto-build`; there's
  no delete of its own. Records outlive the platform's runs, whose logs
  then read "expired". Detail: `application-platform.md`, "Builds (spec
  022)".
- **Deployment** (spec 020) — one Component running in one Environment,
  owned by that Environment, with a `depends-on` edge to the Component.
  Its spec names the `component`, an optional `release` (empty: the
  latest) and per-environment `overrides` (`env`, `config`, `traits`); its
  status reports the running `release`, a bounded `history` and
  `endpoints`. At most one per Component per Environment. Deploying,
  promoting and rolling back write it; undeploying deletes it, through an
  Approval. Releases themselves are provider-reported, not a kind.
  **It goes with its Component** (bug #402): though its Environment owns
  it, a delete treats its `depends-on` edge to the Component as an owns
  edge (`resource.GoesWithDependency`, `graph.CascadeChildren`). A plain
  Component delete with Deployments answers 409 naming them;
  `cascade=true` (and an Application's or Project's cascade) removes
  them, each checked for delete and listed in the Approval.
  **Since spec 036** a Deployment can have its own identity
  (`spec.identity`, a system-assigned `workload` principal whose ID is
  `status.identity.principalId`), and a Component or Deployment can name
  Secret keys as files (`secretFiles`): `application-platform.md`,
  "Workload identity and secret files"; ADR 0030.

### Templates (spec 027)

```
Project (or none, at /) → Template → TemplateVersion
```

- **Template** — a named set of Components to make together, like
  Azure's `templateSpecs`: `displayName` and `description`, owned by a
  Project or platform-wide. Built-in ones are declared in Go, not stored.
- **TemplateVersion** — owned by its Template, named by its label
  (unique within the Template, the store's unique key): `parameters` (a
  JSON Schema object) and `body` (the Components, with placeholders).
  It can't be changed once published. Detail: `templates.md`.

### Infrastructure tree

```
Site → Cluster → Node
```

- **Site** — a physical or logical location (a room, a cloud region, a
  colo). Groups Clusters that share physical proximity/network locality.
- **Cluster** — a Kubernetes (or other compute substrate) cluster. Has a
  `Provider` (K3s, Rancher-managed, external, Harvester, ...).
- **Node** — a machine. Carries hardware facts (CPU, RAM, disk type/size,
  network, virtualization support) reported by the bootstrap agent — see
  `bootstrap-agent.md`. Nodes are the input to the topology planner
  (`deployment-profiles.md`). Built out in spec 031 (ADR 0029), at `/`,
  owner-less (*Azure:* an Arc-enabled server):
  - **spec**, written only by the server (approvals and cordon): `role`
    (`controlPlane` or `worker`), `address`, `schedulable`, `remove`;
  - **status**: `phase` (`Requested` → `Joining` → `Joined`, then
    `Draining` or `Removing` → `Removed`; or `Rejected`, `Failed`),
    `primary` (runs `serendipd`), the agent's `report` (OS, kernel,
    addresses, preflight), `compatibility` findings, the
    `recommendation`, the Kubernetes node it maps to (name, UID, Ready,
    version), its datastore, the last heartbeat and agent version, and
    the conditions `Healthy`, `AgentConnected`, `Schedulable`,
    `SettingsDrift`, `Joined`, `Drained`, `Removed`.
  A join request is a `Requested` Node; deleting a `Removed` Node is an
  ordinary delete.
- **JoinInvitation** (spec 031) — a one-time, expiring (1 h by default),
  revocable code that enrols one machine; stored as SHA-256, shown once
  in the create answer. At `/`. *Azure:* Arc's onboarding script.
- **NodeOperation** (spec 031) — owned by its Node: one typed host action
  for its agent (`adopt`, `issueJoinToken`, `readServerToken`,
  `joinWorker`, `joinServer`, `backupDatastore`, `convertDatastore`,
  `restartCluster`, `disableBundledIngress`, `prepareReplicatedStorage`,
  `leave`), with the Approval or plan step behind it;
  phase `Pending` → `Claimed` → `Succeeded`/`Failed`, progress lines and
  a result. Params never hold a secret. Written only by the server and
  the agent. *Azure:* an Arc machine's run command.
- **TopologyPlan** (spec 031) — the planner's recommended change of
  roles: a goal (`ha`, `oddMembers`, `removeBundledIngress` or
  `prepareReplicatedStorage`), ordered steps (action,
  node, why, risk, check), the digest of the inventory it was made from;
  phase `Proposed` → `Approved` → `Running` → `Succeeded`/`Failed`, or
  `Superseded`. Written only by the planner and runner; applied through
  an `apply` Approval. *Azure:* an Advisor recommendation applied after
  a what-if.

### Cross-cutting infrastructure resources

- **Network** — virtual network / subnet / security-policy abstraction. Not
  yet detailed in a dedicated capability (see `capability-model.md` open
  questions); referenced here for completeness.
- **Database** — a managed data store request (engine, size, environment,
  replication mode). Distinct from the control plane's own persistence
  (ADR 0003 governs *Serendip's* store only, not user Databases).
- **Storage** — a primary or backup storage request. See `storage.md`.
  Implemented (spec 007) as `core/resource.Volume`
  (`resource.KindVolume`), not literally named "Storage" as written
  above — deliberately, to avoid colliding with "Storage" already
  naming the *capability* throughout `capability-model.md`/`storage.md`.
  A resource kind and the capability it belongs to sharing one
  identifier would be confusing in API paths (`/v1/volumes`), logs, and
  error messages. Spec 007's `Volume` is deliberately minimal (one
  size). Spec 032 added apps' volumes (below), their storage (`local` or
  `replicated`) and backups as kinds of their own; tiers and storage
  policies aren't built (`storage.md`, "Not built").
  **An app's volume (spec 032)** is the same kind, made by the server
  from a Component's `volumes` (`[{name, mountPath, sizeBytes, storage}]`), with
  `component`, `environment` and `name` in its spec. One exists per
  Component, Environment and name (a unique key), so Environments never
  share data. Its Environment owns it and it `depends-on` its Component,
  so it's deleted with either one (`resource.GoesWithDependency`). It has
  no edge to the Deployment: undeploying keeps the data, and deploying
  again finds it. A Volume made directly has none of these fields.
- **BackupVault** (spec 032; Azure: a Recovery Services vault) — an
  S3-compatible store outside the cluster that backups go to
  (`core/resource/backup.go`). It's the platform's, owned by nothing, and
  `depends-on` the Secrets it names: the store's two credentials and the
  encryption key. `Ready` is True once Serendip has written, read, listed
  and deleted a test object there. `keyConfirmed` is true once a person
  has repeated the end of the key, and is dropped if the key's value
  changes. A vault can't be deleted, or pointed elsewhere, while Serendip
  has backups in it. Deleting one keeps its Secrets.
- **RecoveryPoint** (spec 032; Azure: a recovery point) — one backup of an
  app's volume (`core/resource/recoverypoint.go`). Its Project owns it and
  it `depends-on` the vault. It has no edge to the Volume, so it outlives
  it, and keeps the Component, Environment and name it was a copy of.
  `status.phase` goes `Queued`, `Stopping` (only when it stops the app),
  `Running`, then `Succeeded` or `Failed`. `consistent` is true only when
  nothing could write during the copy. `stoppedAt` and `startedAgainAt`
  are the app's outage. `spec.policy` names the BackupPolicy that made it.
  See `storage.md`, "Backing up an app's volume". A restore has no kind of
  its own: it's the Volume's `status.restore` and its `Restored` Condition.
- **BackupPolicy** (spec 032; Azure: a backup policy) — when a Volume is
  backed up, to which vault, how, and how many backups are kept
  (`core/resource/backuppolicy.go`). Its Volume owns it, with at most one
  each, and it `depends-on` the vault. The backups it made outlive it.
  `status` has the next run, the last backup and who saved it. See
  `storage.md`, "Schedules and retention".

### Operational resources

- **Alert** — a single detected anomaly (metric threshold, log pattern,
  synthetic check failure, ...). Built in spec 024 with four kinds around
  it (`core/resource/alerting.go`; behaviour in `operations.md`
  "Alerts"):
  - **`AlertRule`** — owned by a Component or an Application, with an
    `environmentId`: a fixed `condition` (`metric`, `restarts`,
    `logMatch`, or the built-in `packageDisk`), `severity`, `summary`,
    `channelIds`, `interval` and `enabled`. Status: `active`,
    `lastEvaluated`, `lastValue`, `silence`. A built-in rule
    (`builtIn: true`) is owned by its `ProviderInstance` and can't be
    deleted on its own (`resource.OwnerKept`, 409).
  - **`Alert`** — owned by its rule, written only by `serendipd`, like
    `Approval`, so it has no generic write or delete route. Spec fixed at
    creation (rule, Component, Environment, severity, summary,
    fingerprint); status `state`, `startedAt`, `resolvedAt` with its
    reason, `value`, `threshold`, `acknowledged`, up to 20 `deliveries`.
    Replaces spec 001's placeholder `AlertSpec`.
  - **`NotificationChannel`** — platform-wide or owned by a Project:
    `telegram`, `email` or `webhook`, `minSeverity`, `default`, and the
    Owner-only `allowPrivateDestination`/`allowPlainHTTP` with reasons.
    Credentials are Secret references; responses show only `secretSet`.
  - **`SMTPServer`** — platform-only: a relay (`host`, `port`, `tls`,
    `from`, two Secret references) that email channels name.
  - **`Heartbeat`** — platform-only and at most one (the store's unique
    key): an outside monitor's URL (a Secret) and an interval.
  - **Status is the server's** on these kinds: a body's `status` is
    ignored (a silence changes only through `…/silence`).
- **Incident** — a correlated, triaged operational event, made from one
  or more Alerts or by hand. Built in spec 028 with one child kind
  (`core/resource/incident.go`, ADR 0026; behaviour in `operations.md`
  "Incidents"; the model is a Microsoft Sentinel incident):
  - **`Incident`** — owned by a Project, or with no owner (a platform
    Incident). Spec: `title`, `description`, `severity` (`high`,
    `medium`, `low`, `informational`), `status` (`new`, `active`,
    `resolved`, `closed`), `owner`, `classification`, `resolution`,
    `affected`, `postmortem`. Status: `number` (a store-wide sequence,
    its unique key, shown `INC-<n>`), a copy of each Alert (at most 150),
    `affected`, `severityPinned`, `openedAt`, `resolvedAt`, `closedAt`,
    `openedBy`, `deliveries`. Status changes only through
    `…/status`, checked by `resource.ValidateIncidentTransition`.
  - **`IncidentComment`** — owned by its Incident and served beneath it
    (`nestedPaths`, like a Build): `text` (plain, at most 30 000
    characters, 100 an Incident) and `author`, set by the server.
  - **On the Alert side:** `AlertStatus.incidentId`, and an AlertRule's
    `incidents` (`create`, `grouping`, `windowMinutes`).
  - **`Investigation`** (spec 029, ADR 0027) — owned by its Incident
    and served beneath it: spec `purpose` (`diagnosis`, `postmortem`),
    `trigger`, `runner`, `windowMinutes`, `access` (`stored`,
    `cluster`), `notes`, `continues`; status `state` (`pending`, `running`,
    `succeeded`, `failed`, `cancelled`), `requestedBy`, the runner and
    lease, the `report`, `path` (the numbered reads),
    `unreadable`, `validation`, `needsClusterAccess`, judgements. At
    most 20 an Incident. Its applied recommendations are ordinary
    writes by a person (`ai-operations.md`).
  - **`IncidentConversation`** and **`IncidentMessage`** (spec 029) —
    the chat card, owned by the Incident and private to the person who
    started the conversation.
  - **`AIConnection`** and **`AISettings`** (spec 029) — singletons at
    `/`: the built-in runner's endpoint (its API key a Secret ID, never
    returned) and the masking classes.
  - Spec 001's placeholder `IncidentSpec` in `ops.go` is gone.
- **Cost and delivery insights** (spec 030, ADR 0028; behaviour in
  `operations.md` "Cost and delivery insights"; the model is Azure Cost
  Management). Three kinds for what people write:
  - **`InsightsSettings`** — a singleton at `/`: `currency` (fixed once
    any Expense or Budget exists, 409), `kWhPrice`, `nodeWatts` (by node
    UID), `cpuWeightPercent`, `completeCoveragePercent`,
    `minForecastHours`, `deployReadyMinutes`. A field left out is its
    default. Writes are Owner only.
  - **`Expense`** — platform-only (`/`), Owner-only writes: `type`
    (`asset`, `oneOff`, `recurring`, `bill`, which decides CAPEX or
    OPEX), `category`, `amount`, `salvage` and `lifetimeMonths` (an
    asset), `from`, `until`, and `nodeLinks` (`nodeName`, `nodeUID`,
    `from`, `until`). An Expense with no node link is shared
    infrastructure. A bill overlapping another of the same category and
    node is 409.
  - **`Budget`** — owned by a Project, or platform-wide: `amount`,
    `thresholds` (`percent`, `type` `actual` or `forecast`),
    `channelIds`. Status, written by `serendipd`: `month`, `spend` (a
    lower bound while data is partial), `forecast` (observed, estimated
    gaps, projected, total), `quality` (`complete`, `partial`,
    `insufficient`), the `Evaluated` condition, `notified` (each
    threshold once a month) and up to 100 `deliveries`.
  - **What Serendip measures is in plain tables, not resources**
    (migration 0013, written only by `serendipd`): `cost_hour` and
    `cost_hour_node` (hourly units per holder and per node), `cost_day`
    and `cost_day_node` (daily rollups after 35 days),
    `cost_node_progress` and `cost_sample_last` (the collector's
    checkpoint), `cost_holder` (attribution snapshots), and `delivery`
    (one row per deploy). Money is never stored.
- **ProviderInstance** — "this provider, for this capability, installed."
  Since spec 020 it's how an optional package (builds, observability) is
  installed: `capabilityId` and `providerId` name it, it's platform-wide
  (no owner, no `environmentId`), and one exists per capability. Removing
  it goes through an Approval, whose clean-up uninstalls the package.
  - **One per capability is enforced by the store** since spec 022:
    `resources.unique_key` (`capabilityId/environmentId`) with
    `UNIQUE (kind, unique_key)`, so a racing install gets 409 (RP-033).
  - **`status.applied`** (spec 022) is the fingerprint of what the last
    full install applied, so an unchanged resync skips Helm.
- **Approval** — the record of one destructive action (today, a delete):
  what was asked, who asked, what it removes (its blast radius), who or
  what decided (policy, or a person), and how execution and verification
  went. Every delete writes one. It has no owner, so a cascade never
  removes it, and it can't be deleted or changed once decided. Spec in
  `approvals.md`.

## Relationships (resource graph)

Resources are connected by typed edges, not implicit foreign keys:

| Edge | Example |
|---|---|
| `owns` | Project owns Environment and Application; Application owns Component; Component owns Build (spec 022); Environment owns Deployment; a Project (or none) owns a Template, and a Template its TemplateVersions (spec 027); a Component or Application owns its AlertRules, and an AlertRule its Alerts (spec 024) |
| `runs-on` | Component runs-on Cluster; Cluster runs-on Node(s) |
| `depends-on` | Deployment depends-on its Component; Component depends-on the Components it calls (spec 020); Component depends-on Database; AlertRule depends-on its channels, NotificationChannel on its Secrets and SMTP server, SMTPServer and Heartbeat on their Secrets (spec 024; deleting one still depended on is 409); BackupVault on its Secrets (spec 032); Component and Deployment depend-on the Secrets their secret variables (spec 026) and secret files (spec 036) name |
| `has-access-to` | Deployment has-access-to each scope its workload identity's role assignments name, other than `/` (spec 036). Read by the graph endpoints only; it never blocks a delete |
| `provided-by` | Database provided-by a Provider instance (e.g. CloudNativePG) |

The graph supports traversal in both directions (children, dependents) and
blast-radius queries ("what breaks if this Node dies") — this is what makes
AI root-cause correlation possible (`operations.md`, `ai-operations.md`).

Deleting a resource with children is rejected unless cascade is explicitly
requested.

**A store delete requires an Approval** (constitution 5, `approvals.md`).
`Store.Delete` takes it from the context and writes it in the delete's own
transaction, listing every row removed. A delete with no approval on its
context is refused with `store.ErrNoApproval` and changes nothing.

## Status conventions

Every resource's `Status` carries `Conditions`: a list of
`{type, status, reason, message, lastTransitionTime}`, Kubernetes-style
(constitution 3). This applies uniformly — a `Cluster` and an `Incident` use
the same Condition shape, just different `type` values.

### Honest reporting (constitution 6)

Status must never imply a capability that doesn't exist:

- A single-node install reports `Availability: single instance, no
  node-failure protection` — not silently "healthy" in a way that implies HA.
- Replication and backup are reported as separate, never-conflated
  Conditions/fields (see `storage.md`).
- Storage capacity is reported usable-after-replication, not raw.

## Open questions

Three of the four questions originally carried forward from
`specs/001-resource-model/spec.md` are resolved as of spec 001's
implementation (see `specs/001-resource-model/plan.md` for the full
reasoning):

- **ID format: UUIDv7**, via `github.com/google/uuid` (ADR 0007). Chosen
  over ULID for a single well-audited dependency rather than two
  time-sortable-ID options with no meaningful difference for this use.
- **Conditions: one shared status package** (`core/resource.Condition`/
  `Status`), embedded by every kind's Status struct.
- **Label/selector semantics: exact-match only.** `core/store.ListOptions`
  filters by kind/owner/exact label equality; the full Kubernetes
  set-based selector grammar (`in`/`notin`/`exists`) is deferred until a
  real consumer needs it (likely the topology planner) — building it
  speculatively would violate constitution rule 10 (scope discipline).

Still open:

- **Network resource**: the source design discussion sketches a Network
  capability (VPC/subnet/security-group equivalents) in detail conceptually
  but it has no committed field-level shape yet — needs its own spec before
  implementation.
