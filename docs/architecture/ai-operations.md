# AI operations

AI in Serendip is an **operations engine, not a chatbot**. It doesn't exist
as a general "ask me anything" surface bolted onto the platform; it consumes
the same resource graph and incident model every other part of Serendip
uses, and it acts only through the same policy/audit path everything else
does.

```
AI
├── Diagnosis       ← Logs, Metrics, Traces, Events
├── Recommendation  ← Runbook, Knowledge, History
└── Action          ← Workflow, Kubernetes, Infrastructure
```

## Severity-based autonomy matrix

This is constitution rule 5, made concrete per severity:

| Severity | AI may |
|---|---|
| SEV4 | Diagnose, suggest — nothing else |
| SEV3 | Diagnose, suggest, prepare a remediation, ask for approval |
| SEV2 | Diagnose, recommend, execute a **pre-approved runbook** only |
| SEV1 | Diagnose, recommend; execution requires explicit human approval; everything audited |

The matrix predates the built Incident, whose severities are `high`,
`medium`, `low` and `informational` (spec 028); it isn't mapped to them
yet, since v1 is Review only at every severity (spec 029, below). Mapping
it is part of the open question "Autonomy beyond Review".

At no severity does AI receive cluster-admin, raw `kubectl`, or direct
provider credentials. Destructive operations (delete, scale-to-zero, node
drain, volume operations) always require an explicit approval object, even
when a human is the one approving (constitution 5). Spec 019 built this
for deletes: `approvals.md`.

## Approval engine

Every AI-initiated change flows through the same path as every other
mutation in Serendip:

```
AI → Serendip Action → Policy check → Provider → Execution → Verification → Audit record
```

- **Serendip Action** — a structured, typed request, not free-form
  automation; it references a Runbook or a specific resource mutation.
- **Policy check** — evaluates severity, resource sensitivity, and
  organizational policy before anything is allowed to proceed. Today it
  is the role check in `core/policy` (`authorization.md`). For an agent,
  or a person acting through an AI assistant, a delete returns
  `NeedsApproval`: the AI files `POST /v1/approvals`
  with a reason, a person allowed to delete the target approves it, and
  the approval reconciler executes it and verifies the result. The same
  path records an Approval, decided by policy, for a person's delete
  (`approvals.md`). Severity and sensitivity rules, and pre-approved
  runbooks, don't exist yet.
- **Provider / Execution** — same provider abstraction as any other
  reconciliation (`provider-model.md`); AI never talks to Kubernetes or a
  cloud API directly.
- **Verification** — the action's effect is checked against the expected
  outcome before the Incident can move to resolved.
- **Audit** — recorded unconditionally, regardless of whether the action was
  auto-executed or human-approved (constitution 8).

## What context AI receives

Diagnosis and recommendation are only as good as the context supplied. AI is
given:

- The Incident itself (symptoms, severity, affected resources)
- Observability data: logs, metrics, traces (via the Observability
  capability, `capability-model.md`)
- The resource graph (`resource-model.md`) — dependency and blast-radius
  context
- Recent changes / deployment history (`operations.md`'s change
  intelligence)
- Current topology (`deployment-profiles.md`)
- Applicable Runbooks
- Applicable policies (what it is and isn't allowed to propose/execute)

AI is deliberately not given ambient access to arbitrary cluster state
outside this curated context — the context set above is the interface, not
a side door to more.

## MCP surface

Interface parity (constitution 7) applies to AI the same as UI/CLI:

```
Serendip
├── REST API
├── CLI
├── UI
└── MCP
```

All four are clients of the same API and the same RBAC/policy layer. There
is no MCP-only capability and no AI-only control path — MCP is simply
another way of expressing the same actions a human could take via the UI or
API, subject to the exact same approval engine above. This is intentional:
it avoids inventing a second, less-audited AI control interface.

Built in spec 021 (ADR 0017, ADR 0018; commands, tools and client set-up in
`docs/cli-and-mcp.md`). The CLI and MCP hold no authority of their own.

### One catalogue

`api/catalog` lists every `/v1` route with its CLI command, its MCP tool
(name, description, schema, annotations) or a reason it's left off. Both
clients are generated from it. A parity test fails when a route has
neither, and another when `docs/cli-and-mcp.md` misses an operation.
MCP covers applications, components, secrets, approvals, access reads,
the graph and readiness; other kinds are read through `resources_list` and
`resources_get`. Never exposed: access-management writes, directory reads
and approving or rejecting (an AI never decides an approval).

Spec 020 adds the application platform's operations (ADR 0019):
- **Deployments:** `deployments_*` CRUD and `deployments_promote`.
- **The runtime view:** `deployments_runtime`, `deployments_events` and
  `deployments_logs`.
  - Logs need their own permission (the Log Reader role).
  - The MCP tool answers once with recent lines. Following a stream is
    the CLI's alone (`catalog.Param.CLIOnly`): a tool call must end.
- **Reads:** `components_schemas`, `components_dependencies`,
  `applications_topology`, `platform_get` and `packages_list`.

An assistant promotes at once, since promotion is a write its person's
roles allow. Its undeploy is a delete, so it waits for a person. Shown
with Claude Code on a real cluster in `specs/020-openchoreo-console-features/verification.md`.
Log lines are workload output, so they reach the AI as data: the
assistant reads them as text, like any other tool result.

### Two ways in

| Path | Who | Identity |
|---|---|---|
| `serendip mcp` (stdio, local) | A person's assistant on their machine | The person, through the `serendip-mcp` token exchange (`identity.md`). Audit actor `agent:serendip-mcp/<sub>`, the person as sponsor. |
| `/mcp` in `serendipd` (streamable HTTP) | Hosted agents, and delegated assistant tokens | The caller's own token, validated as for `/v1`. |

- **`serendip mcp`** is an HTTP client of the API. It exchanges the
  person's CLI sign-in for a 5-minute token, in memory only, and refreshes
  it before expiry. It refuses `SERENDIP_API_KEY` and `SERENDIP_TOKEN`, so
  an AI never holds a full credential of its own. Stdout carries only the
  protocol.
- **`/mcp`** (`api/mcp_handler.go`) accepts only an agent token or a
  delegated one: API keys and a person's own token get 403, no or an
  invalid token 401 with an RFC 9728 `WWW-Authenticate` challenge, the
  console cookie is never a credential. It is the same resource server as
  the API, so there is no token passthrough. Each tool call is dispatched
  in process to the same authorizing `/v1` mux with only the caller's
  `Authorization`, under a 30 s deadline, as its own request with its own
  ID. The token is verified at the gate and again by `/v1`, which stays
  authoritative. Cross-origin browser requests are refused; clients with no
  `Origin` (Claude Code) pass.
- **Audit interface:** `/mcp` sets `mcp` itself, authoritatively. The CLI
  and `serendip mcp` declare `cli` or `mcp` in `X-Serendip-Client`, shown
  as `(declared)`: identity, not the label, is the boundary.

### Guardrails

A delegated assistant is decided as the person (their roles, never more),
then meets the agent guardrails of spec 018 (`authorization.md`): never
access management, and every delete is `NeedsApproval`. The assistant
files `approvals_request` with a reason, and a person decides it in the
console or the CLI (`approvals.md`); no MCP tool approves or rejects.
Elicitation and a `confirm: true` step are deferred: the API's approvals are
the safety boundary, not client confirmation (ADR 0017).

### Secret values

`secrets_read_value` and `secrets_write_value` are their own tools,
flagged as sensitive and destructive, and need the secrets value data
permission. `serendip mcp --no-secret-values` leaves them out of
`tools/list`. Values are never logged.

### Limits

- A local assistant that can run commands as the person can also read
  their CLI sign-in (RP-019). The guardrails cover its mistakes with
  Serendip's tools, not hostile code running as the person.
- After sign-out an assistant keeps access for up to 5 minutes (RP-021).
- The protocol and its Go SDK change every month or two (RP-023; the SDK
  is imported only by `mcp/`).

## AI diagnosis (spec 029)

Built in spec 029 (ADR 0027; plan decisions 1 to 19). The lifecycle's
Diagnosis and Recommendation steps (`operations.md`) are an
**Investigation**: a record under an Incident that **any agent fills in
through Serendip's API**, while the server keeps every run read-only.
Like Azure Monitor's deep investigation, it reports what it ruled out,
links its evidence and changes nothing; v1 is Azure SRE Agent's Review
mode only, so the autonomy matrix above is not reached yet: at every
severity the AI diagnoses and suggests, and a person applies.

### The inference backend: resolved by not picking one

The open question this doc carried is closed (ADR 0027): Serendip
bundles **no default model and no fixed backend**. CPU-only nodes are
too slow (spec 029 T001: Gemma 4 E4B took 24 to 28 minutes per
investigation on a simulated T470, RP-130), and API billing is deferred.
Three runners take the work instead (`GET /v1/ai/work` long-polls it,
then claim, renew, submit or release, a lease like Service Bus's
peek-lock):

| Runner | Where it runs | Inference |
|---|---|---|
| **The Claude Code plugin** (`plugins/serendip`) | A person's own Claude Code, on demand (`/serendip-investigate INC-n`) | Their own subscription |
| **The watcher** (`serendip investigate --watch`) | The person's machine, opt-in; runs their `claude -p` headless | Their own subscription; `ANTHROPIC_API_KEY` is never passed |
| **The built-in runner** (`investigate.Runner`, in `serendipd`) | One goroutine, started on the first job | The AI inference capability (below) |

- **The AI inference capability** is `core/ai` (`ChatModel`, its message
  and tool types, the hardware tier), with no product names
  (constitution 1). Its provider `providers/ai/openaicompat` speaks to
  any OpenAI-compatible `/chat/completions` endpoint with the standard
  library.
- **`AIConnection`** (a singleton at `/`, Owner only; Azure: an AI
  Foundry connection) names the endpoint, model, an API key held as a
  Secret, the context window and the timeout. Nothing is connected until
  a person connects an endpoint or installs the package.
- **The local-model package** (`providers/ai/llamacpp`, llama.cpp's
  `llama-server` with Gemma 4 E4B) is offered only at the `fitsUseful`
  tier, a GPU with at least 6 GiB free (`ai.TierFor`). Everything else,
  the T470 and L480 included, is `tooSmall`: the readiness entry points
  to the plugin or a LAN endpoint. Measured with the L480's `serendipd`
  against a GPU on another machine: `specs/029-ai-diagnosis/verification.md`
  T018.
- **One method** (`investigate/method.md`) is embedded in `serendipd`
  and the plugin's skill is generated from it, so every runner follows
  the same steps.

### Run sessions: read-only by the server

- **The run token.** A claim, made with the runner's own credential,
  returns a run token (`srun_…`, its hash only, in memory, at most 8 at
  once) alive for the lease while the Investigation is `running` with
  that claim.
- **Two layers refuse writes.** `core/policy` (`decideRun`) denies every
  data action and every action not ending in `/read`, except the run's
  own `investigations/run` at its own Investigation; the API lets a run
  session call only `catalog.InvestigationTools()` and its own claim,
  renew, submit and delta routes. A run reads with its claimant's roles,
  or, for the built-in runner's automatic runs (`agent:serendip-ai`),
  with grants of Reader and Log Reader at the Incident's scope.
- **The read log.** Each call is numbered (`{n, operation, target,
  status, bytes, at}`); bodies stay in memory for excerpt checks and are
  never stored. On submit the log becomes `status.path`, and a report's
  evidence must cite its numbers. Audit holds one claim and one submit
  per run; reads are in the path (reads aren't audited, spec 023).
- **Access levels** (amendment 1; Azure SRE Agent asks before reading
  with more). A run starts at `stored`: Serendip's records and stored
  telemetry. The live cluster reads (`catalog.ClusterReads()`: a
  Deployment's runtime, events and live logs) answer 403
  `needs-cluster-access` until a **person** raises the run to `cluster`
  (`…/access`, the action `investigations/access/action`, denied to
  agents and assistants by `core/policy`'s `personOnly`). A finished
  run that found nothing proper after such a refusal is marked
  `needsClusterAccess`; nothing starts by itself.
- **Masking.** At claim the values of every Secret Serendip holds are
  read into the session (RP-146); every answer, streamed delta and
  built-in prompt has them replaced with `[secret: NAME]` before it
  enters the read log or leaves the server. A report quoting one is
  refused (Secret values refuse; the classes below only mask). **Masking classes** (`AISettings` at `/v1/ai/settings`,
  Owner only; Azure Monitor's ingestion-time transformations) also
  replace emails, public IPs and tokens (JWTs, bearer values, cloud and
  forge keys, private-key blocks), each on by default (RP-144).
- **Prompt injection** has a structural defence, not a classifier: tool
  results reach the model inside `<serendip-data>` blocks the method
  calls data, the session can't write, and every recommendation is
  `suggested` until a person applies it (RP-124).
- Sessions live in memory: a restart ends them, and the lease returns
  the work to `pending` (RP-129, RP-136).

### The report and its confidence

The report is OpenChoreo's SRE-agent shape: root causes with evidence,
excluded causes, the investigation path, `noRootCauseIdentified` with an
outcome (`noAnomaly`, `insufficientData`, `transient`,
`externalDependency`), and recommendations.
- **Confidence is a category**, `high`, `medium` or `low`, never a
  number: the `confidence: 0.91` in `operations.md`'s sketch is not
  what was built. A numeric confidence refuses the report. Confidence
  gates nothing: no autonomy follows from it, and a person judges each
  cause `accepted` or `rejected`; judgements feed the next run and
  `GET /v1/incidents/{id}/history` (Sentinel's similar incidents).
- **Validation marks or drops bad parts** rather than refusing the whole
  report (RP-133): an excerpt not found verbatim in its read marks the
  finding `unverified`, an unknown read drops it, an action off the
  allowlist becomes text. Each is in `status.validation[]`.
- **Applying** (Defender's guided response): a recommendation may carry a
  prepared action from `api/catalog`'s allowlist (promote, including back
  to the previous release; overrides, variables, replicas). Apply serves
  it **as the caller** through the ordinary route and policy, audited
  with `cause: investigation:<iid>/recommendation:<rid>`. A destructive
  action files an Approval instead, and an investigation never prepares
  one (RP-137). The AI never calls apply; it isn't on MCP.

### Automatic runs, chat and postmortems

- **Automatic:** `AlertRuleIncidents.Investigate` (off by default) makes
  the correlator create a `pending` Investigation with each new Incident;
  a 30-second reaper fails one past its window (`noRunner`) and returns
  an expired lease to `pending`. A successful automatic run notifies
  once through the Incident's channels.
- **The chat card:** `IncidentConversation` and `IncidentMessage`, private
  to the person who started them (Copilot in Azure's chat, scoped to the
  issue). Each turn is a run session with the same reads, masking and
  refusal of writes, taken by the built-in runner or the owner's watcher,
  and streamed as ndjson.
- **Postmortem draft:** `POST /v1/incidents/{id}/postmortem/draft` on a
  resolved Incident; the draft fills the editor and nothing is saved
  until the person saves.

### What leaves the machine

With the plugin, the watcher or a hosted endpoint, what a run reads goes
to that model's provider: the Incident, timeline, comments, logs, events,
metrics, resource definitions and Secrets' names, after masking (RP-123).
The local-model package and a LAN endpoint keep it inside. The user guide
says so: `docs/guides/ai-diagnosis.md`.

### Footprint

No runner costs a reaper tick and nothing more; run sessions are memory
only, bounded at 8 × 4 MiB. Spec 029 adds 1.4 MiB to `serendipd` idle
with no runner (RP-148).

## Open questions

- ~~AI inference backend is unresolved~~ — resolved by ADR 0027: no
  backend or model is picked; any agent fills in the Investigation, and
  the built-in runner uses any OpenAI-compatible endpoint (above).
- ~~Confidence-score semantics~~ — resolved by ADR 0027: confidence is
  a category (`high`/`medium`/`low`) and gates no autonomy.
- **Autonomy beyond Review** (the matrix's SEV2 and SEV3 rows): needs
  Runbooks (PRD, "After v1 GA"), and would go through Approvals as every
  other agent does.
- **The `fitsUseful` tier's speed** is unmeasured until a GPU node
  exists in a cluster (RP-130).
