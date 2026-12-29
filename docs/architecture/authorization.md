# Authorization

Who may do what, where. Spec 017 (`specs/017-authorization/`), ADR 0014.
Serendip copies **Azure RBAC**: roles at scopes decide authority, the
industry-standard model that most operators already know. Approvals (spec
019, `approvals.md`) are the exception path, not the default.

## The model

```
role definition  = what may be done (actions, notActions, dataActions, notDataActions)
role assignment  = principal + role + scope
scope            = "/" or one resource; applies to everything that resource owns
```

- **Scopes inherit down the ownership tree.** An assignment at a Project
  applies to its Environments, Applications, Components and Secrets, and
  to the Deployments in its Environments (spec 020: an Environment is the
  resource group you deploy into, ADR 0019). The
  tree is the resources' `ownerRefs` ("owns" edges in the graph).
  A scope references a resource by `{kind, id}`, not a path, so renaming
  or moving never orphans an assignment.
- **Access is additive.** A principal's permissions at a resource are the
  union of every role assigned to it, or to its groups, at that resource
  or any ancestor. There are no deny assignments. `notActions` subtracts
  within its own role only; a role assigned lower down never takes access
  away.
- **Control plane and data plane are separate.** `actions` cover managing
  resources (`serendip/{resourceType}/{read|write|delete}`). `dataActions`
  cover what a resource holds; today that's a Secret's value
  (`serendip/secrets/value/{read|write}`). Owner has `*` actions and no
  data actions, so it can't read a Secret's value without a Secrets role.
- **Wildcards:** one `*` per pattern, matching any run of characters
  including `/`; case-insensitive (`*/read`, `serendip/components/*`).

### Principals

| Type | ID | From |
|---|---|---|
| `person` | the identity provider's subject (`sub`) | OIDC access token, or the console session |
| `group` | the group's ID | the identity provider's directory (spec 040); its name in the access token's `groups` claim for a provider without one |
| `apiKey` | the key's actor name | `SERENDIP_API_KEYS` |
| `agent` | `<issuer alias>/<sub>` | a token from a trusted agent issuer (spec 018, `identity.md`); must carry a person sponsor |
| `node` | the Node's ID (actor `node:<name>`) | an `snode_` credential issued when a machine redeems a join invitation (spec 031); only on the agent channel's routes |
| `workload` | a Deployment's `status.identity.principalId` | turning on the Deployment's system-assigned identity (spec 036). It never calls Serendip's API, so it has no audit actor: it's only named in role assignments ("Workload identities" below) |

A person acting through an AI assistant (spec 021) is not another type: it
is a `person` principal with `Via` set to the assistant's client
(`serendip-mcp`). Their own assignments and groups apply, plus the agent
guardrails below. A role assignment can never carry `Via` (400): roles are
assigned to the person, never to their assistant.

A person's groups come from **the identity provider's directory, by ID**
(`identity.md`, "Groups by ID"). A change made through Serendip counts from
their next request, one made in the provider itself within 5 minutes. A
deleted group's name, used again, brings nothing.

### Built-in roles

Fixed IDs, the same on every install (`core/policy/builtins.go`):

| Role | Actions | Data actions |
|---|---|---|
| Owner | `*` | none |
| Contributor | `*` except `serendip/authorization/*/write`, `serendip/authorization/*/delete`, `serendip/notificationchannels/allowPrivateDestination/action` (spec 024), `serendip/ai/connection/write` and `serendip/ai/settings/write` (spec 029), `serendip/insightssettings/write`, `serendip/expenses/write` and `serendip/expenses/delete` (spec 030); `serendip/nodes/write`, `/delete`, `serendip/nodes/*/action`, `serendip/nodes/agent/*`, `serendip/topologyplans/write`, `/delete` and `serendip/topologyplans/*/action` (spec 031); `serendip/secretssettings/write` (spec 036); `serendip/backupvaults/write`, `/delete` and `serendip/backupvaults/*/action` (spec 032); `serendip/deployments/terminal/action` and `serendip/environments/allowTerminals/action` (spec 035); `serendip/people/*` and `serendip/groups/*`, reading included (spec 040) | none |
| Reader | `*/read` except `serendip/components/logs/read` and `serendip/components/traces/read` (spec 025), `serendip/people/read` and `serendip/groups/read` (spec 040) | none |
| User Access Administrator | `*/read`, `serendip/authorization/*`; no logs or traces | none |
| Role Based Access Control Administrator | `*/read`, role assignments write and delete; no logs or traces | none |
| Secrets Officer | `serendip/secrets/*`; assignable to a `workload` (spec 036) | `serendip/secrets/value/*` |
| Secrets User | `serendip/secrets/read`; assignable to a `workload` (spec 036) | `serendip/secrets/value/read` |
| Log Reader | `*/read`, including logs and traces; no people or groups | none |
| Node Agent (spec 031) | `serendip/nodes/agent/*`; assignable only to a `node` principal at its own Node, and the only role a node may hold | none |
| Node Onboarding (spec 031) | `serendip/joininvitations/*`, `serendip/nodes/read` | none |
| Backup Contributor (spec 032) | `*/read` except logs and traces, `serendip/backuppolicies/*`, `serendip/recoverypoints/write`, `serendip/recoverypoints/restore/action`. It restores into a new volume only. No deleting backups and no vault changes; using a vault also needs Reader there, and `stop` needs `serendip/deployments/write` | none |
| Terminal User (spec 035) | `*/read` except logs and traces, `serendip/deployments/terminal/action`. A terminal can read every Secret given to the app, whatever the role says | none |
| Incident Responder (spec 028) | `*/read` except logs and traces, `serendip/incidents/write`, `serendip/incidents/comments/write`; since spec 029 `serendip/incidents/investigations/write`, `/run` and `/access/action` | none |
| User Administrator (spec 040) | `serendip/people/*`, `serendip/groups/read`; assignable only at `/` | none |
| Groups Administrator (spec 040) | `serendip/groups/*`, `serendip/people/read`; assignable only at `/` | none |

**People and groups** (spec 040) can be read by Owner, the two roles above and
the two that assign roles, which already search the directory. Reader, Log
Reader, Incident Responder, Backup Contributor and Terminal User leave both
out: the lists hold everyone's email, and automatic AI runs read as Reader.

**Logs are their own action** (`serendip/components/logs/read`, spec 020):
they can carry sensitive data, so the read-only and access-management
roles leave them out. Log Reader adds them; Owner and Contributor have
them. Spec 023's stored logs use the same action; its metrics use
`serendip/observability/read`, which `*/read` includes. **Traces**
(spec 025) have their own action too, `serendip/components/traces/read`,
left out of the same roles and granted by Log Reader, Contributor and
Owner: span attributes carry URLs, queries and user data. Request
metrics, the traffic overlay and connection records stay
`serendip/observability/read`; `GET /v1/networking` is
`serendip/platform/read` (`networking.md`).

Built-in roles can't be changed or deleted (400). **Custom roles**
(`POST /v1/authorization/roleDefinitions`):
- They must name assignable scopes, never `/`.
- Creating one needs `roleDefinitions/write` at every scope it's assignable
  at, and deleting one needs delete at all of them.
- Names are unique, built-in ones included, compared without case (409).
- One that's still assigned can't be deleted (409).
- **Changing one** (`PUT .../roleDefinitions/{id}`, spec 035) needs
  `roleDefinitions/write` at every scope it's assignable at now and at every
  scope the change adds. Everyone who holds it gets the change at once, so a
  change to its name, permissions or scopes counts as assigning it again
  (`policy.CheckRedefine`): wherever it's assigned, or named in a
  delegation, the caller must be able to assign roles without a delegation
  of their own (403). It can't leave out a scope it's assigned at, or become
  one an agent can't hold while an agent holds it (400).
- `GET /v1/authorization/actions` lists the actions a role can grant, from
  the route table and the few that handlers check themselves. Anyone signed
  in may read it, like the role definitions. (Azure: provider operations.)

**Role assignments** (`POST /v1/authorization/roleAssignments`): the scope
must exist (400), an identical principal, role and scope is refused (409),
and the server chooses the ID. `GET .../roleAssignments?scope=` lists those
that apply there, made there or inherited, and needs read at that scope.

### Constrained delegation

An assignment may carry `delegation: {roleDefinitionIds, principalTypes}`,
like Azure's RBAC Administrator with a condition. A caller whose grant to
assign roles comes only from such assignments:
- may grant only the listed roles, to the listed principal types;
- may not grant to themselves or to a group they're in;
- when granting a role that can itself assign roles, must pass on a
  delegation within their own, so a constrained delegate can't mint a
  wider administrator.

An Owner or User Access Administrator without a delegation is
unrestricted, as in Azure.

## Enforcement (`api/authz.go`)

- **Every route needs a rule.** Every `/v1` route is registered through an
  authorizing mux. A route missing from `routeTable()` panics at startup,
  and a test enumerates every registered route, so nothing can be added
  unchecked.
- **The target scope depends on the request:**
  - read, update and delete are decided at the resource itself;
  - create is decided at each `ownerRef` in the body, or `/`;
  - an update that adds or removes an owner also needs write at each
    owner gained or lost, and at `/` when it drops them all;
  - `?cascade=true` needs delete on every descendant, by its own kind;
  - Secret values use the data actions.
- **The body is checked as the handler reads it.** Owners and scopes are
  read from it with the same decoder the handler uses, and a body the
  check can't read is refused (400/413), never handed on.
- **Platform-wide routes** (`GET /v1/readiness`, a capability's default
  provider, `GET /v1/platform`, `GET /v1/packages`) are decided at `/`.
- **Packages** (spec 020): creating or updating a `ProviderInstance` is
  decided at `/`, whatever owner the body names, and the handler refuses
  any owner, so removing one (decided at the instance) inherits from `/`
  alone. A Project's Contributor can't install a package for everyone.
- **Deployments: read the source, write the target** (spec 020, ADR 0019).
  - **Deploying or changing** a Deployment needs
    `serendip/deployments/write` at its Environment, by the route's rule.
    The handler also checks read on the Component it runs.
  - **Promoting** needs read on the source Deployment (the route's rule),
    and the handler checks `serendip/deployments/write` at the target
    Environment.
  - **Declaring a dependency** needs read on the Component called.
  - **Runtime state** (`…/runtime`, `…/events`) needs
    `serendip/components/runtime/read`; **logs** need their own
    `serendip/components/logs/read`, at the Deployment.
  - **These handler checks** are refused, and audited, exactly like the
    route's own (below).
- **Builds** (spec 022): a Build sits under its Component, so roles at
  the Project, Application or Component apply.
  - **Triggering and cancelling** need `serendip/builds/write`; runs and
    events need `serendip/builds/read`; **logs** need
    `serendip/components/logs/read`. So a Reader sees runs and events but
    not logs, and Log Reader adds them.
  - **Builds have no generic CRUD routes** and no delete of their own. A
    Component's cascade delete needs `serendip/builds/delete` for its
    Builds.
  - **Turning auto-build on or off** is a Component edit, so
    `serendip/components/write`. Builds Serendip starts itself are
    audited as `system:auto-build`.
  - **Naming a `credentialSecret`** on a Component's source, or changing
    the repository of a source that has one, needs the data action
    `serendip/secrets/value/read` at that Secret (403, audited, without
    it). The build sends the value to the repository's host, so a
    Contributor mustn't be able to point someone else's credential at a
    host they control. **So Owner and Contributor need a Secrets role**
    (Secrets User or Officer) to name one. Other source fields stay
    editable without it, which holds only while the build step can't see
    the credential (RP-044).
  - **Naming a Secret for a secret variable** (spec 026,
    `application-platform.md` "Secret variables") on a Component's
    `secretEnv` or a Deployment's `overrides.secretEnv` needs the same
    data action, `serendip/secrets/value/read`, at that Secret (403,
    audited, with the checks in the policy evidence). The workload gets
    the value, and a Component that prints its environment hands it to
    anyone who can read its logs. Only newly named entries are checked:
    a new entry, or a changed Secret, key or variable (a key choice is a
    value choice). Removing an entry or keeping one needs nothing more.
    The Secret must also be in the Component's Project or above it (422).
    Azure analogue: an App Service Key Vault reference, which resolves
    only when the app's identity holds *Key Vault Secrets User*.
  - **Installing or removing the builds package** is a package write at
    `/`, like any package; an agent's removal waits for a person's
    Approval.
  - **Stored logs and metrics** (spec 023, `application-platform.md`
    "Observability"):
    - **Stored logs** are `serendip/components/logs/read`, the same as
      live pod logs, since they keep what pods print, secrets included,
      for 3 days (RP-067). An Application's search checks
      `serendip/applications/read` on it, then logs read on each
      Deployment; the ones left out are counted (`omitted`), not named,
      and none allowed is 403.
    - **Metrics** are a new action, `serendip/observability/read`, on the
      Deployment. Unlike logs it isn't excluded from Reader and the other
      read-only roles; they get it through `*/read`.
    - **A finished build's stored logs** keep the build logs' rule.
    - **Reads aren't audited;** installing and removing the package are,
      through the package path.
- **Lists and graph results** keep only what the caller may read.
- **A refusal** is 403 naming the missing action and scope.
- **Authenticated only:** `GET /v1/session`,
  `GET /v1/authorization/permissions` and reading role definitions.
  `GET /v1/authorization/principals` is a directory of people and groups,
  so it also requires being able to assign roles somewhere.

## Alerts and notifications (spec 024)

`api/authz.go`'s `alertingRoutes()`; the model is in `operations.md`
"Alerts". Like Azure Monitor, alert rules are resources at their target's
scope, and fired alerts inherit the rule's.

| Route | Action, scope |
|---|---|
| `/v1/alertrules` CRUD | `serendip/alertrules/{read,write,delete}` at the rule (its Component or Application) |
| `POST /v1/alertrules/{id}/silence`, `…/unsilence` | `serendip/alertrules/silence/action` at the rule |
| `GET /v1/alerts`, `…/summary` | `serendip/alerts/read`, each Alert kept only if readable at its rule's scope |
| `GET /v1/alerts/{id}` | `serendip/alerts/read` at its rule |
| `POST /v1/alerts/{id}/acknowledge` | `serendip/alerts/acknowledge/action` at its rule (a write, so no Approval) |
| `/v1/notificationchannels` CRUD | `serendip/notificationchannels/{read,write,delete}` at the channel (a Project, or `/`) |
| `POST /v1/notificationchannels/{id}/test` | `serendip/notificationchannels/test/action` |
| `/v1/smtpservers` CRUD | `serendip/smtpservers/{read,write,delete}` at `/` |
| `GET`, `PUT /v1/heartbeat`, `POST /v1/heartbeat/test` | `serendip/heartbeat/read` or `/write` at `/` |
| `DELETE /v1/heartbeat` | `serendip/heartbeat/delete` at `/`, through an Approval |
| `POST /v1/secrets/{id}/telegramchats` | `serendip/secrets/value/read` (data) on the Secret |

Checks beyond the route's own action:
- **Naming a channel in a rule** needs `notificationchannels/read` on it,
  so a Contributor in one Project can't route alerts to another's.
  Platform `default` channels can be named by anyone who may write a
  rule; their settings are shown only to readers at `/` ("platform
  channel" to everyone else).
- **A channel's Secrets** (bot token, URL, signing key) need
  `serendip/secrets/value/read` where they're newly named, as a build's
  credential does. An email channel's SMTP server needs nothing more.
- **An SMTP server's Secrets** need `serendip/secrets/value/read` where
  newly named and again when its host or port changes: the server sends
  them to its host in AUTH (T012 security review,
  `TestAuthz_SMTPServerSecretsNeedValueRead`). An Owner setting up a
  relay needs Secrets User on them.
- **`allowPrivateDestination` and `allowPlainHTTP`** (on a channel or the
  heartbeat) need
  `serendip/notificationchannels/allowPrivateDestination/action`, which
  only Owner holds among the built-in roles, and a reason. So does
  changing where a channel that has one sends. A custom role with
  `serendip/notificationchannels/*` includes it (RP-075).
- **Reader** gets every alerting read through `*/read`. Alerts carry no
  log text, so `logMatch` needs no logs permission to read.
- **Agents** use the same roles. Over MCP they can read Alerts and rules,
  acknowledge, and write, silence and unsilence rules; channel, SMTP and
  heartbeat writes are CLI and console only (RP-070).
- **Status is the server's:** a body's `status` is ignored, so a silence
  can't be set through the generic `PUT`.

## Templates (spec 027)

`api/authz.go`'s `templateRoutes()`; plan decisions 1, 5 and 10. Like
Azure's `templateSpecs` and `templateSpecs/versions`, a Template is a
resource at its scope (its Project, or `/`), and its versions inherit
from it. No built-in role changes: Reader's `*/read` includes both
reads, and Contributor and Owner have `*`.

| Route | Action, scope |
|---|---|
| `/v1/templates` CRUD | `serendip/templates/{read,write,delete}` at the Template (its Project, or `/`); one at `/` needs write at `/` |
| `GET /v1/templates/{id}/versions`, `…/versions/{version}` | `serendip/templates/versions/read` at the Template |
| `POST /v1/templates/{id}/versions` | `serendip/templates/versions/write` at the Template |
| `DELETE /v1/templates/{id}/versions/{version}` | `serendip/templates/versions/delete` at the version, through an Approval that names it |

- **Built-in templates** (fixed IDs, `core/template`) are readable by
  anyone signed in, like built-in role definitions: `GET` on one, its
  versions, or the list, which merges them in first. Changing,
  deleting or publishing to one is 400 (after the route's own check,
  so 403 without a role).
- **Deleting a Template** with `cascade=true` takes its versions under
  one Approval, which needs `serendip/templates/versions/delete` for
  each. Without it, a Template with versions is 409.
- **An approval request** may name a `TemplateVersion`
  (`approvableNested`), so an agent's version delete can be asked for.
- **Using a template** (`POST /v1/templates/{id}/preview` and
  `…/create`, `api/template_create.go`) needs
  `serendip/templates/versions/read` at it (Azure:
  `templateSpecs/versions/read`); a built-in passes for anyone signed in.
  Every resource it makes is then admitted as on its own route, each
  decided before what it names is looked up:
  - a new Application: `serendip/applications/write` at the Project;
    an existing one: `serendip/components/write` at it;
  - each Component: `serendip/components/write` at its Application, then
    `ComponentHandler.admit` (dependencies' read, the source's
    credential, `serendip/secrets/value/read` on each Secret it names);
  - each Deployment: `serendip/deployments/write` at the Environment,
    then `DeploymentHandler.admit` (the Component's read, the pipeline).

  A create's 403 is audited (kind `Template`, the template's ID) and
  makes nothing; a preview's isn't, since it changes nothing. Each
  created resource's audit row names its own decisions.

## Incidents (spec 028)

`api/authz.go`'s `incidentRoutes()`, plus the generic CRUD; plan
decision 9. Like a Microsoft Sentinel incident, an Incident is a
resource at its Project (or at `/`, a platform Incident), and its
comments inherit from it. The model is in `operations.md` "Incidents".

| Route | Action, scope |
|---|---|
| `GET /v1/incidents` | `serendip/incidents/read`, each Incident kept only if readable |
| `POST /v1/incidents` | `serendip/incidents/write` at its Project (or `/`), plus `serendip/alerts/read` on each Alert it names |
| `GET`, `PUT`, `DELETE /v1/incidents/{id}` | `serendip/incidents/{read,write,delete}` at the Incident; the delete through an Approval |
| `POST /v1/incidents/{id}/status` | `serendip/incidents/write` at the Incident |
| `POST /v1/incidents/{id}/alerts` | `serendip/incidents/write` at the Incident, plus `serendip/alerts/read` on each Alert added or removed |
| `GET /v1/incidents/{id}/timeline` | `serendip/incidents/read` at the Incident; each entry filtered by the reader's read on its resource |
| `GET /v1/incidents/{id}/comments` | `serendip/incidents/read` at the Incident |
| `POST /v1/incidents/{id}/comments` | `serendip/incidents/comments/write` at the Incident |
| `PUT /v1/incidents/{id}/comments/{commentId}` | `serendip/incidents/comments/write` at the comment, and only its author (403 otherwise, audited) |
| `DELETE /v1/incidents/{id}/comments/{commentId}` | `serendip/incidents/comments/delete` at the comment, through an Approval that names it |

- **Incident Responder** (role ID `…0009`; Azure: **Microsoft Sentinel
  Responder**, Sentinel Reader plus `incidents/*` without delete): reads
  what Reader reads (no logs or traces), and works Incidents: takes,
  assigns, changes status and severity, adds and removes Alerts,
  comments, writes the postmortem. It can't delete an Incident or a
  comment, or change rules, Applications or anything else.
- **Reader** reads Incidents, their timelines and comments through
  `*/read`. **Contributor and Owner** do everything, including deleting
  anyone's comment (as Sentinel's Contributor).
- **Platform Incidents** are decided at `/`: Incident Responder at `/`
  works every Incident.
- **The timeline** carries the route flag `readsOthers`, which puts the
  reader's read filter on the request; without it the timeline fails
  closed. A change to a resource the reader can't read keeps only its
  kind, time and change (RP-120).
- **An approval request** may name an `IncidentComment`
  (`approvableNested`), so an agent's comment delete can be asked for.
- **Agents** can hold Incident Responder. Over MCP they read, take,
  resolve and close through `incidents_status`, edit, comment and read
  the timeline (`incidents_list` answers at most 20); their deletes need
  a person, as always.
- **Status is the server's:** the generic `PUT` refuses a change to
  `status`, `classification` or `resolution` (400, naming the status
  route), and a body's `status` block is ignored.

## AI diagnosis (spec 029)

`api/authz.go`'s investigation, chat and `aiRoutes()` rules; plan
decisions 12 and 18, ADR 0027. Azure analogues: the Microsoft Sentinel
Responder role for working investigations; an investigation agent's
managed identity with Monitoring Reader for automatic runs; a person's
own RBAC for interactive runs.

| Route | Action, scope |
|---|---|
| `GET /v1/incidents/{id}/investigations`, `…/{iid}` | `serendip/incidents/investigations/read` at the Incident |
| `POST /v1/incidents/{id}/investigations`, `…/{iid}/cancel`, `…/{iid}/judge`, `POST …/postmortem/draft` | `serendip/incidents/investigations/write` at the Incident; starting with `access: cluster` also needs `…/access/action` |
| `POST …/investigations/{iid}/access` | `serendip/incidents/investigations/access/action` at the Incident; a person only |
| `POST …/investigations/{iid}/claim`, `/renew`, `/release`, `/submit` | `serendip/incidents/investigations/run`: the claim with the runner's own credential, the rest with the run token |
| `POST …/investigations/{iid}/recommendations/{rid}/apply` | `…/investigations/read` here; the prepared operation is then served through its own route as the caller, whose rule is the real check |
| `GET /v1/incidents/{id}/history` | `serendip/incidents/read` at the Incident |
| `…/conversations`, their messages and turns | `…/investigations/read` or `/write`, then the owner check (404 for anyone else, an Owner at `/` included); `…/access` as for investigations; a turn's claim, renew, deltas, submit and release with `…/run` |
| `GET /v1/ai`, `GET /v1/ai/connection` | `serendip/ai/connection/read` at `/` |
| `PUT /v1/ai/connection`, `POST /v1/ai/connection/test` | `serendip/ai/connection/write` at `/`: Owner only (Contributor's NotActions). Naming the key's Secret, or changing the endpoint it's sent to, also needs `serendip/secrets/value/read` at it |
| `GET`, `PUT /v1/ai/settings` | `serendip/ai/settings/read`, `/write` at `/`: the write Owner only |
| `GET /v1/ai/work` | any caller; it answers only the jobs the caller may run |
| `GET`, `PUT /v1/insights/settings` | `serendip/insightssettings/read`, `/write` at `/`: the write Owner only. A currency change is 409 while any Expense or Budget exists (spec 030) |
| `/v1/expenses` (generic CRUD) | `serendip/expenses/*`; writes decided at `/` whatever the body names: Owner only (Contributor's NotActions). A bill overlapping another of the same category and node is 409 |
| `/v1/budgets` (generic CRUD) | `serendip/budgets/*` at the owner (a Project, or `/`); naming a channel needs read on it, as for an alert rule |
| `GET /v1/costs` | `serendip/costs/read` at the `scope` named (`/`, or a Project, Application or Environment). Below `/` the answer is the scope's own Deployments, and names only what's beneath the scope or what the caller may read, 400 messages included (spec 030). `component` naming one the caller may not read is the same 400 as one that doesn't exist (spec 035) |
| `GET /v1/costs/nodes` | `serendip/costs/read` at `/` |
| `GET /v1/deliveries`, `GET /v1/insights/delivery` | `serendip/deliveries/read` at the Application or Project named. Incidents and Builds the caller can't read are neither counted nor linked (spec 030) |

- **Incident Responder** starts, runs, judges and widens investigations;
  **Reader** reads them. A reader sees a finding whose read they can't
  repeat as `{hidden: true, kind}`, so a report never shows more than its
  reader's roles.
- **A run session** (`core/policy`'s `decideRun`, `Run` on the
  principal): every data action and every action not ending in `/read`
  is denied, except the run action at its own Investigation or chat
  answer. Its reads are decided with its claimant's roles, so a run
  never reads more than the person or agent who claimed it. The audit
  actor is `agent:investigation/<sub>`, the claimant as sponsor.
- **The built-in agent** `agent:serendip-ai` has no stored assignment.
  Its automatic runs carry grants of Reader and Log Reader at the
  Incident's scope; `CheckRunGrants` accepts only read-only built-in
  roles, so no grant widens a run. Its on-demand runs use the
  requester's roles.
- **Access levels.** A run at `stored` is refused the cluster reads
  (`catalog.ClusterReads()`) with 403 `needs-cluster-access`, whatever
  its roles. Raising it is `investigations/access/action`, which
  `core/policy` keeps for people: an agent, a person acting through an
  assistant (`Via`) and a run are denied it whatever their roles say
  (`personOnly`, beside spec 018's access-management rule). An automatic
  run always starts at `stored`.
- **Applying** never runs as the AI: a recommendation's operation is
  decided as the person who applies it, audited with
  `cause: investigation:<iid>/recommendation:<rid>`; a destructive one
  files an Approval.

## Nodes (spec 031)

`api/node_handler.go`'s `nodeRoutes()`, `api/nodegate.go`'s
`agentRouteRules()` and the approval verbs; plan decisions 3–5, ADR
0029. Azure analogues: Azure Connected Machine Onboarding (Node
Onboarding); an Arc machine's system-assigned managed identity with its
role at the machine (Node Agent); Azure Connected Machine Resource
Administrator, which Contributor isn't (node actions Owner-only).

| Route | Action, scope |
|---|---|
| `GET /v1/nodes`, `…/{id}`; `GET /v1/topologyplans`, `…/{id}` | `serendip/nodes/read`, `serendip/topologyplans/read` (Reader, Node Onboarding reads nodes) |
| `POST`, `PUT /v1/nodes…`; `DELETE /v1/nodes/{id}` | `serendip/nodes/write`, `/delete` at `/`: Owner only. The spec is the server's (a create with one, or a change, is 400); a client writes only hardware facts (single-node enrolment) |
| `POST /v1/nodes/{id}/cordon`, `/uncordon` | `serendip/nodes/cordon/action`, `/uncordon/action` at the Node: Owner only; no approval |
| `POST /v1/nodes/{id}/rejectJoin`, `/revokeCredential` | `serendip/nodes/rejectJoin/action`, `/revokeCredential/action` (the primary's is refused, 409): Owner only, and a person only (`personOnly`): an agent or an assistant (`Via`) is denied whatever its roles |
| `POST`, `GET /v1/joininvitations`, `…/{id}`; `POST …/{id}/revoke` | `serendip/joininvitations/*`: Node Onboarding, Contributor and Owner (Contributor isn't excluded: an invitation only lets a machine ask, and its join waits for an Owner's approval); Reader reads them, never a code. Generic `PUT` and `DELETE` don't exist |
| `POST /v1/approvals` with `join`, `drain`, `remove` | `serendip/nodes/join/action`, `/drain/action`, `/remove/action` at the Node, as a delete's request is decided (`approvals.md`) |
| `POST /v1/approvals` with `apply` | `serendip/topologyplans/apply/action` at the plan. `POST`, `PUT`, `DELETE` on plans don't exist: the planner writes them |
| `GET /v1/availability` | `serendip/availability/read` at `/` |
| `POST /v1/agent/nodes/{id}/heartbeat`, `/report`, `GET …/operations`, `POST …/operations/{opId}/claim`, `/progress`, `/result` | `serendip/nodes/agent/<verb>` at the Node: only that Node's own credential |
| `GET /agent/install.sh`, `/agent/download/{arch}`, `POST /agent/join`, `/agent/join/status` | none: the agent channel only, the code is the credential. The two `/agent/join` routes are limited to 10 a minute per address; the script and downloads aren't |

- **The node gate** (beside the policy, so neither is the only guard): a
  `node` caller reaches only its own Node's `/v1/agent/nodes/{id}/…`
  routes; anyone else calling them, an Owner included, is 403. Refused
  writes are audited.
- **A node credential** is resolved on every request (no cache), so a
  revoked one is refused at once. It's revoked on reject, on removal and
  by an Owner. A Node Agent assignment can't be made by hand for any
  other principal or scope (400).
- **The server-filed join and apply approvals wait for a person.** The
  server files them (`system:reconciler`, no principal), so no policy
  allows them. An Owner's own request (`node approve-join`, `plan
  apply`, drain, remove) is decided at once like any other; an agent's
  or an assistant's waits for a person (`approvals.md`, "Filed by the
  server").
- **AI.** MCP reads nodes, invitations (never a code: creating one isn't
  an MCP tool), plans and availability. An agent may hold Node
  Onboarding; its node verbs and an assistant's always wait for a
  person.

### Backup vaults (spec 032)

`api/backupvaults.go`; plan decisions 8 and 11. A vault says where every
app's data is sent, so only an Owner at `/` changes one, as with the AI
connection. (Azure lets Contributor create vaults: Serendip is stricter.)

| Route | Action, scope |
|---|---|
| `GET /v1/backupvaults`, `…/{id}` | `serendip/backupvaults/read` (Reader). It shows Secrets' IDs, never a value |
| `POST /v1/backupvaults`, `PUT …/{id}` | `serendip/backupvaults/write` at `/`: Owner only. Naming a Secret also needs `serendip/secrets/value/read` at it, and so does changing the endpoint its credentials are used with. Once the vault has backups, its endpoint, bucket and prefix can't change (409) |
| `DELETE /v1/backupvaults/{id}` | `serendip/backupvaults/delete`: Owner only, with an Approval. 409 while Serendip has backups in it (failed ones don't count), or while it's being searched |
| `POST …/{id}/key`, `…/{id}/confirmkey` | `serendip/backupvaults/createKey/action`, `/confirmKey/action`: Owner only, and a person only (`personOnly`). The key is in the first one's answer, once |
| `POST …/{id}/search` | `serendip/backupvaults/search/action`: an Owner at `/` or at the vault, and a person only. What it finds names every Project's apps, so `status.search` is left out for anyone without this action. With a `project`, also `serendip/recoverypoints/write` there (RP-257) |

### Backups (spec 032)

`api/recoverypoints.go`; plan decisions 10 and 11.

| Route | Action, scope |
|---|---|
| `POST /v1/volumes/{id}/backups` | `serendip/recoverypoints/write` at the Volume, and `serendip/backupvaults/read` at the vault. A vault is at `/`, so a Project's Contributor needs Reader there, which can be given on that vault alone (Azure asks for a role on the vault too) |
| the same, with `consistency: stop` | also `serendip/deployments/write` at the Deployment, since stopping the app is a scale to zero. An AI agent, or a person acting through one, is refused |
| `GET /v1/recoverypoints`, `…/{id}` | `serendip/recoverypoints/read`. A list holds what the caller may read |

| `DELETE /v1/recoverypoints/{id}` | `serendip/recoverypoints/delete`, with an Approval. It deletes the backup from the vault too. 409 until the backup has ended. An AI agent asks for an approval |
| `POST /v1/recoverypoints/{id}/restore` | `serendip/recoverypoints/restore/action` at the backup and at the Environment it goes to, and `serendip/components/read` at the Component. Into a new volume only (409 for one that exists). An AI agent, or a person acting through one, is refused |
| `POST /v1/approvals` with the verb `restore` | `serendip/volumes/restore/action` at the Volume and `serendip/recoverypoints/restore/action` at the backup (`approvals.md`) |
| `GET /v1/backuppolicies`, `…/{id}` | `serendip/backuppolicies/read` |
| `POST /v1/backuppolicies`, `PUT …/{id}` | `serendip/backuppolicies/write` at the Volume. A person only (`personOnly`): a lower `keep` deletes backups with no one asked. Choosing a vault needs what `POST …/backups` needs there, and saving an enabled policy with `stop` needs `serendip/deployments/write` every time. Keeping fewer than the Volume has needs `serendip/recoverypoints/delete` |
| `DELETE /v1/backuppolicies/{id}` | `serendip/backuppolicies/delete`, with an Approval. Its backups stay |

A `RecoveryPoint` has no create or update route of its own. What a policy
may do is checked when it's saved, not at each run (RP-247).

## Platform backups (spec 038)

`api/platformbackups.go`, `api/platformrestore.go`; plan decision 12. A
platform backup holds every Secret and every person's password, so only an
Owner at `/` sets one up, runs it, deletes one or restores, and only a person.
All are decided at `/`. Contributor's `NotActions` hold back the writes,
deletes and actions of `serendip/platformbackups/*`, but not the reads. An AI
assistant reads the status and nothing else: the rest is refused (403, not
sent for approval), and every refusal is audited.

| Route | Action |
|---|---|
| `GET /v1/platformbackup/policy`, `GET /v1/platformbackup/backups`, `…/{id}` | `serendip/platformbackups/policy/read`, `…/recoverypoints/read` (Reader) |
| `PUT /v1/platformbackup/policy` | `…/policy/write`: Owner, a person only |
| `DELETE /v1/platformbackup/policy` | `…/policy/delete`: Owner, a person only, with an Approval. The backups stay |
| `POST …/policy/kit` | `…/policy/createKit/action`: Owner, a person only, plus `serendip/backupvaults/read` at the vault and `serendip/secrets/value/read` at each of its three Secrets. The console's session also needs the password again (identity.md). The kit is in this answer only |
| `POST …/policy/confirmkit` | `…/policy/confirmKit/action`: Owner, a person only |
| `POST /v1/platformbackup/backups` | `…/recoverypoints/write`: Owner, a person only. The services' stop is an Approval decided by policy |
| `DELETE /v1/platformbackup/backups/{id}` | `…/recoverypoints/delete`: Owner, a person only, with an Approval. It deletes the backup from the vault too |
| `GET /v1/platform/restore` | `…/restore/read` (Reader at `/`; on MCP too) |
| `POST /v1/platform/restore/approvals/{id}/cancel` | `…/restore/cancelApproval/action`: Owner, a person only |
| `POST /v1/platform/restore/resume` | `…/restore/resume/action`: Owner, a person only, with the review's version |

**Paused after a restore,** every route but reads and the two restore routes
answers 409 `urn:serendip:problem:paused`, audited, whoever asks
(`api/platformrestore.go`, `pauseGate`).

## Workload identities (spec 036)

A Deployment with its identity on is a `workload` principal
(`identity.md` section 3, ADR 0030). Azure analogue: an App Service's
system-assigned managed identity, given *Key Vault Secrets User* or
*Secrets Officer*.

- **The roles it may hold are a list,** `policy.WorkloadAssignableRoles`:
  Secrets User and Secrets Officer. `Engine.CheckAssign` refuses any
  other role, custom ones included, with 400 (`ErrNotAssignable`), as
  for a `node`. Role definitions carry `assignableToWorkloads`, so the
  console offers only these. A later capability adds its data roles to
  the list.
- **The usual check comes first:** User Access Administrator or Owner at
  the scope (403, audited), and constrained delegation applies. Only a
  caller who may assign there learns whether the workload exists.
- **Then `workloadReach` (422):**
  - the principal must be live: a Deployment whose identity is on and
    whose `status.identity.principalId` is this ID;
  - the scope must be in reach: the Deployment's Project, a resource
    inside it, or a scope on the Project's path up to `/`.
- **What an assignment covers is cut to reach.** One at `/` covers the
  Secrets at `/` and in the Deployment's own Project, never another
  Project's (RP-199). That's narrower than an Azure assignment at a
  management group, and matches Microsoft's advice of a vault per
  application per environment, with roles at the vault.
- **Grants are worked out per Secret.** The Deployment reconciler asks
  the engine for `serendip/secrets/value/read` and `/write` at each
  Secret in reach, and gives OpenBao the answer (`secrets.md`, "Workload
  identity"). Data actions only: the control-plane actions a role
  carries mean nothing to a workload, since it never calls the API.
- **A change reaches the pod within a pass.** A role-assignment event
  drops the engine's cache (`Invalidate`) and wakes every Deployment
  with an identity (RP-209); the 30 s resync is the backstop. Live on
  kind, an assignment took 2 s and a removal 1 s.
- **The graph:** each assignment adds `has-access-to` from the
  Deployment to the assignment's scope (none for `/`), in the
  assignment's own transaction. Two roles at one scope are one edge. It
  never blocks a delete.
- **The directory:** `GET /v1/authorization/principals?type=workload`
  (and with no type) lists the Deployments whose identity is on, as
  "<component> in <environment>", filtered to those the caller may read.
- **When the identity goes** (turned off, or the Deployment deleted with
  its Component, Application or Project), the reconciler removes every
  assignment to it in one transaction
  (`sqlite.DeleteAssignmentsToPrincipal`), audited as
  `system:reconciler`, with one Approval decided by policy (RP-202).
  Azure leaves such assignments as "Identity not found".
- **Anyone who can change what a Deployment runs can read every Secret
  its identity can read,** as in Azure (RP-233). Anyone who may write
  the Component or the Deployment (a Contributor on the Project, say)
  can make it run code that prints its files or fetches more. Granting
  the role is the guard, so assign it as narrowly as the workload needs,
  at the Secret where possible.

## The evaluation (`core/policy`)

`Engine.Decide(principal, action, scope)`:
1. Builds the scope chain: the target, its ancestors nearest first, then
   `/`.
2. Collects the assignments to the principal or any of its groups on that
   chain.
3. Allows if any of their roles' permission blocks grants the action
   (actions minus notActions, or data actions minus notDataActions).
4. The evidence is the nearest such assignment.

Keeping it fast and current:
- **The assignment index** is in memory. Change events mark it stale, and
  a 30 s tick catches writes from other processes (break-glass).
- **Ownership is cached** per resource (its direct owners). A change event
  drops only that resource's entry, and a generation counter stops a
  lookup that raced a change from storing stale data.
- **Measured cost** (`profiles/edge-1/bench/results/2026-10-18-spec017-authz/`):
  about +10 µs per request (p99 +36 µs) and +0.24 ms p99 per 100-item list
  on the simulated T470. Idle memory: +0.7 MiB on the dev machine, +1.8 MiB
  on the simulated T470 (target < 5 MiB).
- **Assignment changes** hold `Engine.LockAssignments` across the check and
  the write, so two concurrent removals can't both pass the last-Owner
  check.

## Agents (spec 018)

Constitution 5 holds AI to more than roles do. For a principal of type
`agent`, `core/policy` (`agents.go`) adds the following. People and API
keys are unaffected.

**Delegated principals (spec 021, ADR 0018).** The same guardrails apply to
a person acting through an AI assistant (`Via` set). One predicate,
`Principal.guarded()` in `engine.go`, is true for an agent or a `Via`
person, and `Decide`, `EffectivePermissions`, `checkDelegated` and
`GrantedAnywhere` all use it. The person's own roles decide first (so the
assistant is capped at them), then:
- access management is denied whatever their roles say, and the
  permissions API doesn't claim it;
- every delete their roles allow returns `NeedsApproval`;
- the person's groups do apply, unlike an agent's. The sponsor and
  group-assignment rules below concern agents only.

The same person acting directly (no `Via`) is unaffected, so Owner keeps
`DELETE` and access management in the console and the CLI.

- **Person-only acts** (spec 029): `serendip/incidents/investigations/access/action`,
  which lets an AI run read the live cluster, is denied to an agent and a
  `Via` person whatever their roles (`personOnly`), as access
  management is. Azure analogue: the consent a person gives the SRE
  Agent before it reads with more.
- **People and groups** (spec 040): every change is person-only too. Reading
  them isn't.

- **Never authority over access.**
  - **At evaluation:** `Decide` denies an agent `roleAssignments/write`
    and `/delete`, and `roleDefinitions/write` and `/delete`, whatever
    its roles say.
  - **For delegation:** `checkDelegated` refuses an agent caller
    outright.
  - **At assignment:** `CheckAssign` refuses to give an agent a role whose
    permissions grant any of those four actions, wildcards included
    (`AgentMayHold`). That means Owner, User Access Administrator, RBAC
    Administrator and such custom roles; the refusal is a 400 "agent
    guardrail". Agents can hold Contributor, Reader, Secrets Officer and
    Secrets User.
  - **Elsewhere:** `GrantedAnywhere` and `EffectivePermissions` agree, so
    an agent can't read the directory, and the permissions API doesn't
    claim rights it lacks.
- **Deletes need an approval.** Any `…/delete` action an agent's roles
  allow, control or data plane, cascade included, returns `NeedsApproval`.
  - The API answers 403 with problem type
    `urn:serendip:problem:needs-approval` and title "approval required",
    and nothing changes.
  - The refusal is audited as `needsApproval: <action> at <scope>, allowed
    by <role> (<assignment>) at <scope>: an agent's delete needs an
    approval`.
  - The detail names the way forward: `POST /v1/approvals` with the
    action and a reason creates a `Pending` approval, naming the agent's
    sponsor. A person who may delete the target approves it, and the
    approval reconciler deletes it (`approvals.md`). An agent can never
    approve, its own request or anyone's.
  - A test pins every DELETE route to an action ending in `/delete`.
- **One sponsor per agent.** Every assignment for an agent names the same
  person sponsor. A different one is refused, after the caller's own
  authority is checked, so nothing about the agent leaks to a caller who
  couldn't assign anyway.
  - The engine indexes sponsors at reload (`SponsorOf`).
- **No groups.** Agent tokens' group claims are never read, so a group
  assignment never applies to an agent.
- **The role view** carries `assignableToAgents`, worked out by
  `AgentMayHold`, so clients offer only the roles the server accepts.
- **Measured cost** (spec 018 T010): an agent request costs the same as a
  person's on Linux, and adds +56 µs p99 on the simulated T470.

## Audit

Every mutation's audit row carries the subject of the person behind it
(`actor_subject`) and the decision that allowed it (`policy_decision`:
`allow: <role> (<assignment>) at <scope>`). A refused mutation leaves its
own row with no before or after (`deny: missing <action> at <scope>`).
That includes a check a handler makes beyond its route's rule, such as
promote's write at the target Environment (`auditRefusal`, spec 020 T016:
found missing on a real cluster). Refused reads are logged, not audited,
as in Azure.

Every delete also records an Approval (`approvals.md`, spec 019). The
request, the decision and the execution each have their own row. A direct
`DELETE` keeps the `allow: …` evidence. A delete that an approved request
runs carries `approved: <approval> by <approver or policy>; requested by
<requester>`. A refused approval decision is `deny: policy: forbidden: …`,
and a request that waits is `needsApproval: …`.

### Reading it: Activity (spec 035)

`GET /v1/activity` is the log at a scope and under it, like Azure's Activity
log. It needs no action of its own:

- **Which entries:** those whose resource the caller may read. A deleted
  resource's are decided at the nearest of its recorded owners that still
  exists, or at `/`. If its ID was used again, the older entries stay with that
  owner.
- **Which scopes are read:** the asked one, for a caller with a role there or
  above; otherwise only the scopes under it where they have roles. So another
  Project's entries change nothing, not even a page's length.
- **What an entry shows:** the fields its kind lists (`core/audit/shown.go`).
  Any other is named without its value. A resource the caller can't read is
  hidden wherever an entry names it.
- **Nothing there** and **not yours** look the same: an empty page, or 404.

## Managing people and groups (spec 040)

Managing people is no way to gain access. The role says who may manage; three
kinds of check in `core/policy/people.go` say whom. (Azure: Entra ID's User
Administrator can't reset an administrator's password, nor a Groups
Administrator fill a role-assignable group.)

- **`CheckManagePerson`:** a password link, block, unblock, sign-out or removal
  takes an Owner at `/` when the person can manage access, people or groups
  anywhere, directly or through a group, or controls the identity provider.
  Groups that can't be read count as if they did. Nobody blocks or removes
  themselves.
- **`CheckJoinGroup`:** whoever adds someone to a group must be able to give
  that person each role of the group, and of every group around it, under the
  delegation rules of role assignments. `GroupReach` names those groups.
- **`CheckLeaveGroup`, `CheckDeleteGroup`:** the reverse. Taking someone out, or
  deleting the group, needs the right to remove each of those roles.
- **An Owner's API key** may manage people and groups, so a script can set them
  up. An agent, an assistant and an investigation run may not.
- **`CheckOwnersRemain`:** one person who can sign in stays Owner at `/` after a
  block, a removal, leaving or deleting a group, or deleting an assignment. API
  keys, agents and empty groups don't count. Nor does someone who is Owner only
  through a group inside a group, so it may refuse too much, never too little.
- **A block by an Owner** while the identity provider is down needs no look at
  who else is Owner: the one who blocks remains.
- **More access ends earlier password links.** A role for a person or a group,
  joining a group with roles, or a custom role's new permissions first cancel
  the unused links of whoever gains by it. If one can't be cancelled, nothing
  is given. Otherwise whoever made the link could use it and have that access.
- **Someone being removed** can't be given a role, nor sponsor an agent.
- **The handlers hold `LockAssignments`** over the checks and the change, calls
  to the identity provider included (RP-380).
- **What the console is told beforehand:** `needsOwner` on `GET /v1/people/{id}`
  and `needsRoles` on `GET /v1/groups/{id}` say that the caller would be
  refused, and `blocked` on `/v1/authorization/principals` who is blocked,
  to those who may read people.
  They're for showing only: each change is decided again when it's asked for.
- **Role definitions** say which roles a person may hold (`assignableToPeople`)
  and which are given only at `/` (`wholePlatformOnly`).
- **One's own account** (`/v1/account`) needs no role. Only the person changes
  it, not an assistant.
- **What the sign-in page links to** (`/v1/signin/settings`) is an Owner's to
  write (`serendip/signinsettings/write`), and a person's only.
- **Not protected:** someone who can't manage access but holds other powerful
  roles, such as Contributor or Secrets Officer (RP-378).

## Bootstrap, lockout and recovery

- **Bootstrap administrator:** on start, the identity provider's bootstrap
  administrator (ThunderID's fixed subject, kept in its provider) gets
  Owner and Secrets Officer at `/`, each role only if it has never held
  it. So an upgrade gets a working administrator, a restart never
  overrules a removal, and an interrupted start finishes.
- **API keys:**
  - A key in `SERENDIP_API_KEYS` that has never had an assignment becomes
    Owner at `/`, so a key the operator revoked stays revoked.
  - A key removed from config loses its assignments at the next start,
    except the last Owner at `/`.
- **The last Owner at `/`** can't be removed (409, audited).
- **Break-glass:** `serendipd break-glass grant-owner --subject <sub>` (or
  `--username`, resolved among people who have signed in) restores an
  Owner, like Azure's "elevate access".
  - It needs host access to the store file, never the API.
  - It's audited with interface `break-glass` and prints a warning.
  - A running `serendipd` applies it within 30 s.
  - `serendipd break-glass reset-password --username <name>` makes a link to
    choose a new password, for a forgotten one (`identity.md`).
  - `serendipd break-glass identity-credential` is its sibling for
    `serendipd`'s own sign-in at the identity provider (`identity.md`).
- **Restore** (spec 038, ADR 0032): `serendipd restore --kit <file>` puts a
  platform backup onto a new, empty Serendip. Like break-glass, access to the
  machine and the kit is the permission. Since spec 033 a new install can
  also restore through the setup wizard, with the setup code (below).
  It's audited in the restored audit log (interface `restore`, actor `restore:<the
  machine's user>`). Role assignments come back as they were at the backup's
  time, including ones removed since: the review says so (RP-285).

## Setup (spec 033, ADR 0033)

Before anyone can sign in, a new install is set up with a one-time setup
code (`operations.md`, "Installing").

- **The `setup` actor:** a request with `Authorization: Setup <code>` is the
  private principal `setup`. It holds no role; the setup routes are marked
  `setupOnly`, and the gate in `api/authz.go` lets only `setup` call them
  and keeps `setup` from every other route. Every try, right or wrong, is
  audited. Wrong codes lock setup for everyone (RP-289). A setup code
  sent with a console session cookie is refused (RP-293).
- **Until setup**, every route but `/v1/setup*`, readiness and the console's
  files answers 409 `not-set-up`.
- **The first administrator** gets Owner and Secrets Officer at `/` as the
  bootstrap administrator always has (below).
- **Finish:** `POST /v1/setup/finish` needs `serendip/setup/finish/action` at
  `/`. It's in Contributor's NotActions, so only an Owner holds it, like
  Azure's role-assignment writes.
- **The record:** `GET /v1/setup` is public (the state; the build only to a
  caller on this machine, RP-294).
  With a bearer token or a live console session, a caller with
  `serendip/setup/read` at `/` (Reader's `*/read`) also gets the choices and
  who confirmed and finished. The code's hash is never in it.

| Route | Authorization |
|---|---|
| `GET /v1/setup` | none; the record needs `serendip/setup/read` at `/` |
| `GET /v1/setup/session`, `/options`, `/progress`, `/restore`; `POST /v1/setup/review`, `/confirm`, `/https/check`, `/restore/look`, `/restore` | the setup code only (`setupOnly`), until `installed` |
| `POST /v1/setup/finish` | `serendip/setup/finish/action` at `/`: Owner only |

## HTTPS and certificates (spec 034, ADR 0034)

`api/https_handler.go`, `api/certificates_handler.go`, `api/setup_https.go`;
plan decision 13. The platform's HTTPS setting is one setting at `/`, like
App Service's custom domains and certificates (Azure's
`Microsoft.Web/sites/hostNameBindings/*` and `Microsoft.Web/certificates/*`).
A Reader at `/` reads it; a Contributor checks a draft; only an Owner
changes it (spec 034 T022's security review). The domain also says where
sign-in sends its codes: the identity switch registers
`https://D/auth/callback` on the public `serendip` client and moves the
issuer to `https://identity.D`, so whoever chooses `D` could receive an
Owner's sign-in. So `serendip/platform/https/write` and
`…/certificates/write` and `/delete` are in Contributor's NotActions, as
the AI connection is, which says where incident data goes. As for the AI
connection, an Owner's assistant may change it through MCP with the
Owner's roles, audited as `agent:serendip-mcp/<sub>` with the Owner as
sponsor (criterion 16); no agent can hold Owner, so
another agent only through a custom role an Owner grants. Removing the
uploaded certificate stays a person's (below). (Azure splits the same way:
App Service's `hostNameBindings` are a Contributor's, but the redirect
URIs of an Entra app registration take its owner or an Application
Administrator.)
Credentials and keys are written to their Secrets and answered as
`"<set>"`, never their value; audit rows name the credential fields
written, as `"<set>"`. Stored DNS credentials are kept only while the DNS
provider and its settings stay the same: a change of either needs every
credential again, so a changer can't send the stored ones to a server a
setting newly names (`acmeDNS`'s `host`, Akamai's
`serviceConsumerDomain`), as `smtpSecrets` does for a channel's SMTP
server.

- **Removing the uploaded certificate** is a delete: it records an Approval
  naming the certificate by its SHA-256 (constitution 5; the plan had said
  none, and the constitution wins). It's a person's only (`personOnly`):
  an agent is refused with a plain 403 and can't ask for an approval,
  since taking a key pair away isn't something an agent asks for, as for a
  backup. It's refused (409) while `imported` is the certificate source.
- **The check** changes nothing but makes outbound lookups and one request
  from serendipd's network, so it's an action (`…/https/check/action`), not
  a read: a Reader can't make serendipd fetch a URL (RP-312). It's let
  through while paused.
- **The internal CA's certificate** (`GET /v1/platform/https/ca`) is public,
  on the outer mux: clients are asked to trust it before they can sign in.

| Route | Action |
|---|---|
| `GET /v1/platform/https` | `serendip/platform/https/read` (Reader at `/`) |
| `PUT /v1/platform/https` | `serendip/platform/https/write`: Owner at `/`. 202; the HTTPS reconciler applies it |
| `POST /v1/platform/https/check` | `serendip/platform/https/check/action`: Owner or Contributor at `/` |
| `GET /v1/platform/https/ca` | none |
| `GET /v1/platform/certificates` | `serendip/platform/certificates/read` (Reader at `/`) |
| `PUT /v1/platform/certificates/imported` | `serendip/platform/certificates/write`: Owner at `/` |
| `DELETE /v1/platform/certificates/imported` | `serendip/platform/certificates/delete`: Owner at `/`, a person only, with an Approval |
| `POST /v1/setup/https/check` | the setup code only (`setupOnly`), until `installed` |

## Protection of the platform's objects (spec 035)

`api/protection_handler.go`; plan decisions 10 and 12. One setting at `/`:
whether the cluster refuses changes to the application platform's objects that
aren't Serendip's (`enforce`), or only warns (`report`). A Reader at `/` reads
it. Changing it is an Owner's (it's in Contributor's NotActions), never
an agent's or an assistant's (`personOnly`), since it also holds an agent that has cluster access of
its own. An Owner's API key may, so a script can set up an install: don't give an agent one.
(Azure: a resource lock, `Microsoft.Authorization/locks/*`, which takes an Owner
or a User Access Administrator.)

| Route | Action |
|---|---|
| `GET /v1/platform/protection` | `serendip/platform/protection/read` (Reader at `/`) |
| `GET /v1/platform/protection/changes` | `serendip/platform/protection/read`. It names objects and resources of every Project, which a Reader at `/` may read |
| `PUT /v1/platform/protection` | `serendip/platform/protection/write`: Owner at `/`, never an agent or an assistant. 202; the protection reconciler applies it |

## Terminals (spec 035)

Plan decision 15. (Azure: `Microsoft.App/containerApps/exec/action`, which Contributor has. Serendip keeps Secret
values from Contributor, and a terminal shows them, so it doesn't.)
- **Opening one** is `serendip/deployments/terminal/action` at the Deployment: Owner and Terminal User. Only a person
  who signed in themselves: agents, assistants, investigation runs **and API keys** are refused whatever their roles
  (`terminalRefused`). Whoever has it also enters their password again, in the console and the CLI (identity.md, "The password again").
- **Allowing them** in an Environment (`spec.terminals`, off when absent) is `serendip/environments/allowTerminals/action`:
  Owner only, never an agent or an assistant (`personOnly`). An Owner's API key may, so a script can set up
  environments: it still opens no terminal. It's needed at the Environment to turn them on, and at the
  Project to create one with them on or to move one there (`api/environment_terminals.go`). Turning them off needs only the
  Environment's write, and leaving the field out turns them off.

## The console

- **Access control (IAM)** is a page per scope: the platform (`/access`), a
  Project and its Environments, an Application, a Component (each under its
  Settings) and a Secret. It's laid out like Azure's blade:
  - **Check access** works in the browser, from the assignments and the
    person's groups as of their last sign-in.
  - **Role assignments** shows those made here and those inherited from
    above, marked with their source. Assignments can be added, and removed
    with a confirmation. Removing one revokes access and destroys nothing;
    like every delete it records an Approval, decided by policy. An
    inherited assignment is removed where it was made, not here. A
    Project's page, and its Check access, also cover roles given in only
    one of its Environments, marked with it (Azure's lists only what
    applies to the whole scope).
  - **Roles** lists every role, and makes, changes and deletes custom ones
    (spec 035).
  - **The principal picker** has a Workload type (spec 036), listing
    Deployments as "<component> in <environment>" and offering only the
    roles marked `assignableToWorkloads`. A Deployment's configure form
    links here with the workload filled in.
- **Controls follow `GET /v1/authorization/permissions`:**
  - create actions are hidden when not allowed;
  - edits are disabled with the reason (`Guarded`);
  - while access is still loading, controls stay disabled.
- **Delete** (spec 019) on the Application, Component and Secret pages is
  shown when the permissions API allows it. It sends the ordinary `DELETE`,
  which records an Approval decided by policy, and shows its ID. The
  Approvals page lists requests waiting for a person, who approves or
  rejects them if they may delete the target (`approvals.md`).

## Secrets and authorization

A Secret's value is stored by its provider under the **Secret's ID and
path**, never at a path alone. Access is decided per Secret, so two
Secrets must never share a value; a shared path would let a Secret in one
project reach another's (spec 017 T011). Paths are validated and can't
change after creation, and Secret IDs are always the server's.

**A build's Git credential** (spec 022) is read by the build reconciler
as the system, so the check is made when a person names it on a
Component (above, "Builds"), not at build time. The reconciler copies the
value into a plain Kubernetes Secret for that one run, deleted once the
run ends (RP-050).

**A secret variable's value** (spec 026) is read the same way, by the
Deployment reconciler as the system, and written into a plain Secret in
the Deployment's namespace for as long as the Deployment uses it
(RP-096). The check is again made when a person names the Secret.
`GET /v1/secrets/status`, the cluster's encryption at rest, is
`serendip/secrets/read` at `/` (RP-103).

**A secret file** (spec 036) is different: the person naming it needs
no Secrets role. The Deployment's own identity reads the value on the
pod's node, so its role assignment decides, as in Azure. The reach rule
still applies (422), and that 422 tells a writer whether a Secret ID
exists and is in reach (RP-200). Without the assignment the file isn't
delivered (`NotAuthorized`). A workload's own fetches are decided the
same way, by OpenBao's policy for its role.

**Spec 036's routes:**
- `GET /v1/secrets/settings` is `serendip/secretssettings/read` at `/`,
  and `PUT` is `serendip/secretssettings/write` at `/`. That action is
  outside `serendip/secrets/*`, so Secrets Officer doesn't hold it, and
  Contributor's notActions leave it out: only an Owner at `/` turns the
  workload audit on or off, since it covers every Project's workloads.
- `GET /v1/secrets/{id}/accesslog` is the logs action
  (`serendip/components/logs/read`) at the Secret: Log Reader, not
  Reader, as Key Vault's diagnostic logs need Log Analytics Reader. A
  workload's Deployment is named only for a caller who may read it.

## Known limits

Recorded in `specs/017-authorization/plan.md` Risks:
- **Ownership staleness:** ownership written by another process is picked
  up within 30 s.
- **The audit log:** `EverAssigned` relies on role-assignment audit rows
  being kept.
- **Directory reads are for callers who can assign roles somewhere,**
  even at a single project. Such a caller can read the whole directory,
  including any person's groups, the same as with `/principals`. Spec 018
  made the directory live (`identity.md`, ADR 0015).
