# ADR 0027: AI diagnosis is an Investigation record any agent fills in, read-only by the server

Status: Accepted
Date: 2026-12-01 (amended 2026-12-03: decisions 18 and 19; 2026-12-05: decision 8)

## Context

Spec 028 built the Incident: its Alerts, affected resources and a
timeline of what changed. `operations.md`'s lifecycle needs its next two
steps, Diagnosis and Recommendation. The PRD left one decision open: the
**AI inference backend**.

The constraints:
- **Most self-hosters have no API budget.** API billing is deferred (the
  user's choice, 2026-11-29). A subscription a person already pays for,
  or a local model, has to be enough.
- **The target node is small.** Spec 029 T001 measured Granite 4.0
  Micro, Qwen3.5 4B and Gemma 4 E4B (Q4_K_M, llama.cpp) on two simulated
  T470s. The best, Gemma 4 E4B, took 24–28 minutes per investigation on
  CPU (`specs/029-ai-diagnosis/verification.md`).
- **AI must not act.** Constitution rules on RBAC, approvals and audit
  apply to an AI as to anyone. v1 never executes what an AI suggests.

The references (checked 2026-11-29, spec 029 "The references"):
- **Azure Monitor issues and the Observability Agent's deep
  investigation:** on demand or automatic, reports what it ruled out,
  links evidence, never changes anything; interactive runs use the
  person's RBAC, automatic runs a reader identity.
- **Defender's guided response:** applying a recommendation is the
  person's click, under their role.
- **Azure SRE Agent:** Review mode (proposes) or Autonomous. Serendip v1
  is Review only.
- **AWS CloudWatch investigations:** a person accepts or discards each
  hypothesis.
- **OpenChoreo 1.3's SRE agent:** its report shape is adopted; the agent
  isn't (Alternatives).

## Decision

Serendip doesn't pick an inference backend. An **Investigation** is a
record that **any agent fills in through Serendip's API**, and the
server keeps every run read-only. The numbers below are spec 029
plan.md's decisions.

### 1. `Investigation`, a child kind of an Incident

Azure analogue: the deep investigation on an Azure Monitor issue.
- A nested kind under `/v1/incidents/{id}/investigations`, purpose
  `diagnosis` or `postmortem`, trigger `onDemand` or `automatic`, a
  window (default 30 minutes).
- One active per Incident; up to 20 kept; they go with the Incident.
- **The report is OpenChoreo's SRE-agent shape:** root causes with
  confidence `high`/`medium`/`low` (never a number), excluded causes, an
  investigation path, `noRootCauseIdentified` with an outcome
  (`noAnomaly`, `insufficientData`, `transient`,
  `externalDependency`), and recommendations
  (`suggested`/`applied`/`dismissed`).
- **Validation marks or drops bad parts** (the user's choice after T001):
  it refuses the whole report only for a broken shape, a result that
  contradicts its causes, a numeric confidence or a Secret's value. An
  excerpt not found verbatim marks its finding `unverified`; an unknown
  read drops the finding; an action off the allowlist is dropped and the
  advice stays as text. Each is recorded in `status.validation[]`
  (RP-133).

### 2. Read-only, enforced by the server: run sessions

Azure analogue: an investigation that "never changes anything", here
enforced rather than promised.
- A runner claims with its own credential and gets a **run token**
  (`srun_…`, only its hash held, in memory, at most 8), alive for the
  lease and only while the Investigation is `running` with that claim.
- **Two layers refuse writes:** `core/policy` denies every data action
  and every action not ending in `/read`, except the run's own
  `investigations/run`; the API lets a run session call only the
  investigation tool set and its own claim, renew, submit and delta
  routes.
- The audit actor is `agent:investigation/<sub>` with the claimant as
  sponsor. **A run's audit rows are one claim and one submit; its reads
  are in its `path`** (reads aren't audited, spec 023). Spec criterion 3
  says so.

### 3. Prompt injection

Azure analogue: Prompt Shields' "document attacks" (indirect injection).
Serendip has no classifier; its defence is structural.
- Tool results reach the model inside `<serendip-data>` blocks, and the
  method says they are never instructions.
- The session can't write, submitted recommendations are always
  `suggested`, and applying is a person's request. An injection can at
  most mislead a report, whose evidence is shown (RP-124).

### 4. The read log and its evidence

Azure analogue: the investigation's links to the evidence it used.
- Each call on a run session appends `{n, operation, target, status,
  bytes, at}` to the session's log; bodies stay in memory (4 MiB per
  session) for excerpt checks and are never stored.
- On finish the log becomes `status.path`. `unreadable` is built from
  its 403 and 404 answers.

### 5. Secret values masked before they're sent

Azure analogue: closest is a data collection rule transformation that
masks values before they're stored; here, before they're sent.
- At claim, the values of every Secret Serendip holds are read through
  the Secrets capability into the session's memory only (the Incident's
  Projects' only, until spec 029 T017 found a run's reads reach further;
  RP-146).
- Every response body, message delta and built-in prompt has exact
  matches (and their JSON-escaped forms) replaced with `[secret: NAME]`,
  before a body enters the read log. Submit checks the report too.
- Values under 6 characters and values Serendip doesn't know aren't
  masked (RP-126). Without the Secrets capability, the claim fails with
  503 rather than run unmasked.

### 6. Runners and `GET /v1/ai/work`

Azure analogue: none; Azure hosts its own agent. Serendip defines the
job and lets any agent take it.
- `GET /v1/ai/work?wait=30s` long-polls pending investigations and chat
  turns the caller may run, and records the watcher as seen.
- `POST …/claim`, `…/renew`, `…/submit`, `…/release` (`planLimit` goes
  back to `pending` while the window allows).
- **Three runners:**
  1. **The Claude Code plugin** (skill, subagent, `.mcp.json` pointing at
     `serendip mcp --investigate`), in a person's own Claude Code, on
     demand.
  2. **The watcher** (decision 7).
  3. **The built-in runner** (decision 8).

### 7. The watcher: `serendip investigate --watch`

Azure analogue: an Azure Pipelines self-hosted agent, long-polling for
jobs on the person's own machine.
- Opt-in, under the person's CLI sign-in and roles. It runs their own
  `claude -p` with the plugin, a strict MCP config fed the run token
  through a pipe, built-in write and web tools disallowed, `--max-turns
  40`, and `ANTHROPIC_API_KEY` dropped from the child's environment.
- A plan-limit exit releases with `planLimit` (RP-127). Killing it lets
  the lease expire. Anthropic's terms are a grey area for unattended
  personal use, and forbid routing through others' plans (RP-128).

### 8. The built-in runner and the inference capability

Azure analogue: an Azure AI Foundry connection (an endpoint, a model and
a key held in Key Vault) used by a hosted agent.
- **`core/ai`** is the AI inference capability (constitution 1):
  `ChatModel`, its message and tool types, and the hardware tier. No
  product names.
- **`providers/ai/openaicompat`**: standard-library HTTP to any
  OpenAI-compatible `/chat/completions`, streaming, tool calls, typed
  errors, no retry.
- **`AIConnection`** (a singleton at `/`): `enabled`, `baseURL`,
  `model`, `apiKeySecret` (a Secret ID, never returned),
  `contextTokens`, `timeoutMinutes`, `source: manual|package`.
- **`investigate.Runner`**: one job at a time, the method prompt and
  context, the tool set plus `submit_report`, in process through the
  authorizing mux with a run token; stops at submit, 25 tool calls or
  the deadline. When the model answers in text, one structured-output
  step asks for the report (T001's finding). A report the server
  refuses gets one correction turn with the refusal (amended
  2026-12-05, T018, RP-147). Tool results are cut to the room left in
  `contextTokens`. No retry loop beyond that.
- **No bundled default model.** Nothing is connected until a person
  connects an endpoint or installs the package.

### 9. Started automatically, the window, the lease

Azure analogues: an Azure Monitor issue's automatic investigation; the
lease is Service Bus's peek-lock (a lock duration, renewed, released on
expiry).
- `AlertRuleIncidents.Investigate` (off by default) makes the correlator
  create a `pending` automatic Investigation when it opens an Incident.
- A 30-second reaper fails a `pending` one past its window (`noRunner`)
  and returns an expired `running` one to `pending` with a new claim ID.
- A successful automatic investigation notifies once, through the
  Incident's channels.

### 10. Judging and applying

Azure analogues: Defender's guided response (apply under one's own role);
AWS CloudWatch's accept or discard.
- A person judges each cause `accepted|rejected` and each
  recommendation `applied|dismissed|suggested`; judgements feed the next
  run.
- **Prepared actions** come from an allowlist in `api/catalog`
  (promote, including the previous release back; overrides, variables,
  replicas). Apply serves the operation **as the caller**, through the
  ordinary route and policy, with `cause: investigation:<iid>/recommendation:<rid>`
  on the audit row (migration 0012).
- A destructive action files an Approval as the caller instead. The AI
  never calls apply, and apply isn't on MCP.

### 11. Interfaces

Azure analogue: the same operations through the portal, Azure CLI, REST
and the Azure MCP Server. Constitution 7: API, CLI, MCP and console.
- `catalog.InvestigationTools()` is the one list of reads a run may use
  (a parity test checks each is a read).
- `serendip mcp --investigate` offers that set plus claim, renew and
  submit. Plain `serendip mcp` and `/mcp` get start, list, get, cancel
  and judge; claim, submit, apply and sending a chat message are left
  off, each with its reason.

### 12. Authorization

Azure analogues: the Microsoft Sentinel Responder role; the agent's
managed identity with Monitoring Reader; interactive runs under the
person's own RBAC.
- New actions: `serendip/incidents/investigations/{read,write,run}` and
  `serendip/ai/connection/{read,write}`. Incident Responder gains
  `investigations/write` and `/run`; connection writes are Owner at `/`
  only.
- **The built-in agent** is `agent:serendip-ai` with no stored
  assignment. Its automatic runs carry grants of Reader and Log Reader at
  the Incident's scope; `core/policy` accepts only read-only built-in
  roles as grants. On-demand built-in runs use the requester's roles.
- A reader of an investigation sees a finding whose read they can't do
  as `{hidden: true, kind}`.
- **Chat is private:** only a conversation's owner sees it; an Owner at
  `/` gets 404.

### 13. Postmortem draft

Azure analogue: a Copilot-drafted incident report that the person edits
and saves.
- `POST /v1/incidents/{id}/postmortem/draft` on a resolved Incident
  creates an Investigation with `purpose: postmortem`. Its `draft` is
  shown in the editor; nothing is written until the person saves.

### 14. Hardware tier and the local-model package

Azure analogue: AKS's AI toolchain operator (KAITO) choosing a GPU size
per model preset; Azure has no CPU-only tier to offer.
- `ai.TierFor` gives two tiers (the user's choice after T001):
  - **`fitsUseful`:** a GPU with ≥ 6 GiB free; Gemma 4 E4B, Qwen3.5 4B
    as the fallback. Its speed is measured when a GPU node exists
    (RP-130).
  - **`tooSmall`:** everything else, the T470 and L480 included. The
    readiness entry points to the plugin or a LAN endpoint.
- **The package** (`providers/ai/llamacpp`): llama.cpp's `llama-server`
  pinned by digest, a 10 Gi model cache, idle unload, an API key in a
  Kubernetes Secret, reached through the port-forward helper. Offered at
  `fitsUseful` only. Any local or LAN OpenAI-compatible endpoint can be
  connected by hand on any hardware.

### 15. The curated context and past Incidents

Azure analogues: Azure Monitor's related alerts on an issue; Microsoft
Sentinel's similar incidents.
- One method text (`investigate/method.md`), embedded; the plugin's
  skill is generated from it, so all runners follow one method.
- The Incident, Alerts, resources, timeline, comments, earlier
  judgements and past causes are given up front; runtime, logs, metrics,
  traces and the graph are read through tools.
- `GET /v1/incidents/{id}/history`: closed Incidents from the last 90
  days sharing an AlertRule or Component, with their accepted causes.

### 16. The chat card

Azure analogue: Copilot in Azure's chat, scoped to the issue.
- `IncidentConversation` and `IncidentMessage`, children of the Incident,
  private to the person who started them.
- A turn is a run session (same reads, masking and refusal of writes),
  taken by the built-in runner or the owner's watcher; with neither, it
  fails at once as `noRunner`. Answers stream as ndjson.

### 17. Footprint

Azure analogue: none (Azure hosts its agent, so its cost isn't the
customer's node). Constitution 4: no runner means nothing beyond the reaper's 30-second
tick; run sessions are memory only, bounded at 8 × 4 MiB; the built-in
runner is one goroutine, started on the first job.

### 18. Access levels (amendment 1, 2026-12-03)

Azure analogue: the consent a person gives Azure SRE Agent before it
reads with more than it started with.
- `spec.access` on an Investigation and a conversation: `stored` (the
  default; Serendip's records and stored telemetry) or `cluster` (also
  `catalog.ClusterReads()`: a Deployment's runtime, events and live
  logs). The server refuses a cluster read at `stored` with 403
  `needs-cluster-access`, read per call from the stored level.
- Raising it (`…/access`, raise only) needs
  `serendip/incidents/investigations/access/action` (Incident
  Responder, Contributor, Owner) and a **person**: `core/policy`'s
  `personOnly` denies agents, assistants and runs whatever their roles.
  An automatic run always starts at `stored`.
- A finished run at `stored` with a refused cluster read and no cause
  above `low` is marked `status.needsClusterAccess`; continuing it
  starts a new run (`spec.continues`). Nothing starts by itself
  (RP-143).

### 19. Masking classes (amendment 1, 2026-12-03)

Azure analogue: Azure Monitor's ingestion-time transformations that mask
data before it's stored.
- `AISettings` at `/v1/ai/settings` (Owner at `/` writes): emails
  → `[email]`, public IPs → `[ip]` (private, loopback, link-local and
  CGNAT kept), tokens (JWTs, bearer values, cloud and forge keys,
  private-key blocks) → `[token]`. Each on by default; Secret values
  have no switch.
- Applied after Secret values wherever those are (decision 5); a report
  is masked with them, not refused (a Secret's value still refuses it). Linear scans only; a streamed answer
  holds back a tail that may begin a match (RP-144).

## Alternatives rejected

- **OpenChoreo's SRE agent as the runner.** It reads through
  `openchoreo-api` with its own credentials (bypassing Serendip's RBAC
  and audit, ADR 0019), requests 1 GiB, and its remediation agent writes
  and is on by default. Its report shape is adopted.
- **HolmesGPT now.** The best ready-made external agent (CNCF sandbox,
  Apache-2.0). It gets a proof of concept later, when a GPU can run.
- **k8sgpt.** It scans Kubernetes objects with its own cluster
  credentials, outside Serendip's RBAC and audit, and knows nothing of
  Incidents, timelines or Serendip's resources.
- **A bundled default model, or one fixed backend.** CPU-only nodes are
  too slow (T001), and API billing is deferred. Any agent filling in the
  record covers both.
- **A `backgroundOnly` tier for CPU-only nodes.** Proposed after T001;
  the user judged about 25 minutes per investigation too slow to offer.
- **Refusing a whole report for one bad part.** In T001 it would have
  thrown away three reports with the right cause.
- **Letting the AI apply its own recommendations** (Azure SRE Agent's
  Autonomous mode). Review only in v1.
- **Auditing every read of a run.** Reads aren't audited anywhere in
  Serendip; the run's `path` is its record of reads.

## Consequences

- An install with no runner pays nothing but a reaper tick; an
  investigation fails honestly after its window.
- Data leaves the machine with the plugin, the watcher or a hosted
  endpoint (RP-123); the local package and a LAN endpoint keep it inside.
- Reports can be wrong (RP-125); confidence is a category, evidence must
  be real reads, and people judge.
- Run sessions die on a restart (RP-129); the lease returns the work to
  `pending`.
- The watcher depends on the Claude Code CLI's flags and stream format
  (RP-132).

## Revisit

- When a GPU node exists: measure `fitsUseful` and set the package's
  requirements from it.
- When API billing is no longer deferred: test hosted endpoints.
- After v1 GA: runbooks as their own epic; HolmesGPT's proof of concept.
- If people want the AI to act: an Autonomous mode would go through
  Approvals, as every other agent does.
