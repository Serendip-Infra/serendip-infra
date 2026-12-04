# Plan: Spec 029, AI diagnosis

Status: Approved, 2026-11-29. **Amendment 1 (2026-12-03): decisions 18
and 19, approved 2026-12-03** (tasks T021 and T022, after T014 and before the console tasks).

Spec: `spec.md` (approved 2026-11-29, draft 3). Epic #70.

## Research (2026-11-29)

Two subagents, distilled here. Anything marked *unverified* gets checked
by the task that depends on it.

- **llama.cpp** (MIT; latest release v1.1.0, 2026-11-26; it now tags
  `vX.Y.Z`, not `bNNNN`):
  - The images are `ghcr.io/ggml-org/llama.cpp:server` (CPU) and
    `:server-cuda`/`-vulkan`. We pin by digest.
  - Whether `llama-bench` is in the `:full` image is unverified. T001
    checks and builds it if not.
  - Flags we use: `-hf <repo>:Q4_K_M` (download into a mounted cache),
    `-c` (set it explicitly, since the KV cache costs RAM), `-np 1`,
    `--jinja` (the default; tool calls need it), `--api-key-file` and
    `GET /health` (503 while loading).
  - Idle unload is `--sleep-idle-seconds N`. Reports disagree on how
    much it frees, and one blog saw a crash near sleep. T001 and T014
    measure RSS after the timeout on the pinned image.
  - Tool calls on `/v1/chat/completions` are documented. Native templates
    cover Qwen 2.5, Hermes and Llama 3.x; other models get a generic
    handler. `tool_choice`, `response_format: json_schema`, and streaming
    combined with tools are unverified, so T005 smoke-tests them.
- **Candidate models**, all real, Q4_K_M:
  - Qwen3.5 4B: about 2.7–3.0 GB
    (`bartowski/Qwen_Qwen3.5-4B-GGUF`).
  - Gemma 4 E4B: about 5.0–5.4 GB (`ggml-org/gemma-4-e4b-it-GGUF`).
  - The spec's "Granite 4 3B" is **Granite 4.0 Micro** (the user agreed, 2026-11-29): about 2.1 GB
    (`bartowski/ibm-granite_granite-4.0-micro-GGUF`).
  - Licences: Qwen and Granite look Apache-2.0. Gemma has its own terms.
    T001 checks each model card and records it in build-vs-adopt.
- **Claude Code plugins and headless runs** (code.claude.com docs):
  - **Plugin layout:** `.claude-plugin/plugin.json` (`name`, `version`),
    then `skills/<name>/SKILL.md`, `agents/*.md` and `.mcp.json` at the
    plugin root.
    - `${CLAUDE_PLUGIN_ROOT}` works in MCP `command`/`args`.
    - Skills take `$ARGUMENTS`. A skill directory named
      `serendip-investigate` gives a bare `/serendip-investigate INC-12`.
  - **Installing:** a repo-root `.claude-plugin/marketplace.json` with a
    relative `source` makes it installable with `claude plugin
    marketplace add <owner/repo>` and then `claude plugin install`.
  - **Tool restriction:** a subagent's `tools:` is an allowlist and
    takes `mcp__<server>__*`. A skill's `allowed-tools` only pre-approves
    tools; it restricts nothing.
  - **Headless:**
    - Output: `claude -p --output-format stream-json --verbose
      --include-partial-messages`. Text deltas are `stream_event` with
      `delta.type == "text_delta"`, and a final event has
      `type == "result"`.
    - Sessions: `--session-id <uuid>` and `--resume <id>`.
    - Tools: `--mcp-config` with `--strict-mcp-config`, plus
      `--disallowedTools` and `--permission-prompts none`.
    - Limits: `--max-turns`.
  - **A plan limit** ends the run non-zero with the result text "You've
    hit your session|weekly|… limit · resets …". The exact exit code is
    unverified. A subscription login works for `-p`, but
    `ANTHROPIC_API_KEY`, if set, always wins and bills the API.

## Decisions

### 1. `Investigation`, a child kind of an Incident

- **Kind and actions.** A `nestedPaths` kind like `IncidentComment`,
  served under `/v1/incidents/{id}/investigations`, with actions under
  `serendip/incidents/investigations/*`.
- **Spec (set when it's created):**
  - `purpose`: `diagnosis`, or `postmortem` (decision 13);
  - `trigger`: `onDemand` or `automatic`;
  - `windowMinutes`: default 30, at most 1440;
  - `notes`: an optional question for the runner, up to 2 000
    characters.
- **Status (the server's):**
  - `state`: `pending`, `running`, `succeeded`, `failed` or `cancelled`;
  - `requestedBy`: an actor, or `rule:<id>`;
  - `runner`: `{type: plugin|watcher|builtIn, name, principal}`;
  - `lease`: `{claimId, expiresAt}`;
  - `startedAt`, `finishedAt`, and `reason` (one of `noRunner`,
    `planLimit`, `endpointUnreachable`, `timeout`, `malformedReport`,
    `cancelled` or `runnerError`, plus a message);
  - `path`: the server's read log (decision 4);
  - `unreadable`: what it couldn't read, and why;
  - `report`, `judgements`, and `usage` (tokens, if the runner says).
- **One active per Incident.** Creating one while another is `pending`
  or `running` returns 409 naming it. Older ones are kept, up to 20 per
  Incident (oldest finished removed first). They go with the Incident
  (cascade) and its retention.
- **The report** (`core/resource/investigation.go`), in OpenChoreo's
  shape:
  - `summary`;
  - `result`: `rootCauseIdentified`, or `noRootCauseIdentified` with
    `outcome` (`noAnomaly`, `insufficientData`, `transient` or
    `externalDependency`) and an `explanation`;
  - `rootCauses[]`: `{id, statement, confidence: high|medium|low,
    analysis, findings[]}`;
  - `excludedCauses[]`: `{statement, reason, findings[]}`;
  - `recommendations[]`: `{id, title, rationale, addresses: [causeId],
    target: {kind, id}, action?}`, where `action` is
    `{operation, args}` (decision 10);
  - `draft`: only for `purpose: postmortem`, the existing `Postmortem`
    type.
- **A finding** is `{read, excerpt?, note?}`:
  - `read` is the number of an entry in the server's read log;
  - `excerpt`, up to 2 000 characters, must appear verbatim in what that
    read returned (decision 4).
- **`ValidateReport(report, purpose, readLog)`** refuses the whole
  report only when its shape is wrong, and marks or drops the parts
  that fail a check (the user's choice after T001, 2026-11-30). In T001,
  refusing would have thrown away three reports with the right cause.
  - **It refuses** (`malformedReport`):
    - schema breaks;
    - a `rootCauseIdentified` result with no cause left, or a
      `noRootCauseIdentified` one with a cause;
    - any number as a confidence;
    - a quote of a Secret's value (decision 5).
  - **It marks or drops,** recording each in `status.validation[]`
    (`{path, problem}`) for the console to show:
    - an excerpt not found verbatim in its read: the excerpt is dropped
      and the finding is marked `unverified`;
    - a finding naming no read, or a read that isn't in the log: the
      finding is dropped;
    - a cause left with no findings: it's kept, at `low` confidence;
    - a recommendation addressing an unknown cause: the link is dropped;
    - an action that isn't in the allowlist (decision 10): the action is
      dropped, and the recommendation stays as text with no Apply.
  - **Why it's safe:** nothing that fails a check keeps an Apply, and
    Apply stays a person's act with a preview first.

  **Limits:** 10 causes, 20 excluded, 30 findings each, 10
  recommendations, 8 000 characters per text field.

### 2. Read-only, enforced by the server: run sessions

A runner claims with its own credential. The claim returns a **run
token**, and every later call uses it.

- **The token.**
  - **Format:** `srun_` plus 32 random bytes. Only its SHA-256 hash is
    held, in an in-memory table in `api/runsession.go` (like console
    sessions), at most 8 at once.
  - **Lifetime:** the lease, 5 minutes, extended by each call and by
    `POST …/renew`.
  - **Checked on every use:** the session is good only while the stored
    Investigation is still `running` with the session's `claimId`. A
    cancel, the reaper (decision 9) or a restart ends it.
- **Who it acts as.** The token resolves in `AuthMiddleware` to the
  claimant's principal with a run restriction. The audit actor is
  `agent:investigation/<sub>`, with the claimant as sponsor.
- **Two layers refuse writes.**
  1. **`core/policy`**: `Principal.Run` (the run's target scope, plus
     grants for the built-in agent, decision 12). `Decide` then:
     - denies every data action, so no Secret value is ever read;
     - denies every action that doesn't end in `/read`;
     - allows only `serendip/incidents/investigations/run` at the run's
       own Investigation;
     - gives reasons such as "an investigation run is read-only".
  2. **`api`**: a run session may call only the catalogue's
     investigation tool set (decision 11) and its own claim, renew,
     submit and message-delta routes. Anything else is 403, even a read
     route outside the set.
- **The same token works** at `/mcp` and through `serendip mcp
  --investigate` (decision 11). The built-in runner gets one in process.
- **Audit.** Writes are refused, so a run leaves audit rows only for its
  claim and its submit. Reads aren't audited anywhere in Serendip (spec
  023 item 14). The investigation's `path` is its record of reads.
  - **This changes criterion 3's wording:** "its audit rows are reads
    plus one submit" becomes "its audit rows are one claim and one
    submit, and its reads are in its path". T002 rewrites it (the
    user agreed, 2026-11-29).

### 3. Prompt injection

- Every tool result reaches the model as data, inside a fenced
  `<serendip-data>` block. The method says text in it is never an
  instruction.
- The real defence is structural:
  - the session can't write (decision 2);
  - a submitted recommendation is always `suggested`, and a runner
    can't set `applied`;
  - applying one is a person's request (decision 10).
- So an injected instruction can at most mislead the report, and the
  report shows its evidence.

### 4. The read log and its evidence

- **What's logged.** For each call on a run session, the server appends
  `{n, operation, target {kind, id}, status, bytes, at}` to the
  session's log.
- **The bodies** are kept in the session's memory for excerpt checks:
  4 MiB per session, oldest dropped first. They're never stored, and
  they're dropped when the session ends.
- **On finish**, the log (without bodies) becomes `status.path`.
- **`unreadable`** is built from the log's 403 and 404 answers. For
  example: "logs of Component api: missing
  `serendip/components/logs/read`" (criterion 11).
- **Excerpt checks.** An excerpt that isn't in its read's kept body is
  refused (400, naming the finding). A finding citing a dropped body
  keeps its read number but loses its excerpt.

### 5. Secret values masked before they're sent

- **The values.**
  - **Which:** at claim, `serendipd` reads the values of the Secrets in
    the Incident's affected Projects through the Secrets capability
    (`SecretsProvider.ReadValue`). These are the values Serendip wrote
    (spec 026).
    **Amended 2026-12-03 (T017):** every Secret's values, not only the
    Incident's Projects': a run reads with its claimant's roles, which
    can reach other Projects (found live; RP-146).
  - **Where they live:** only in the session's memory. They're never
    logged or stored.
  - **Short values:** string leaves under 6 characters aren't masked.
    They would mask ordinary text (an RP row).
- **Where masking applies:** every response body on a run session, every
  message delta, and the built-in runner's prompts. Exact matches and
  their JSON-escaped forms become `[secret: NAME]`.
- **Order:** masking happens before a body enters the read log, so an
  excerpt can never carry a value. Submit checks a report's text for
  values as well.
- **Not caught:** a value Serendip doesn't know (RP row, spec item 6).
- **No masking without the Secrets capability:** if it isn't ready, the
  claim fails with 503 rather than run unmasked.

### 6. Runners and `GET /v1/ai/work`

- **The work route.** `GET /v1/ai/work?wait=30s[&scope=…]` is a long
  poll for watchers.
  - **It returns** pending investigations and chat messages (decision
    11) that the caller holds `investigations/run` for.
    - **Investigations:** automatic ones within the watcher's chosen
      scopes, and on-demand ones that name it (`runner: watcher`).
    - **Chat messages:** only from the caller's own conversations.
  - **It records the watcher as seen**: name, principal, version and
    last seen, in memory, shown on the AI page.
- **The claim.** `POST …/investigations/{iid}/claim {runnerType, name}`
  answers `{runToken, leaseExpiresAt, incident}`. A second claim gets
  409.
- **Submitting.**
  - `POST …/submit {report, usage?}` (run token) validates, stores the
    report, ends the session and sets `succeeded`.
  - `POST …/release {reason, message}` gives up a claim. A `planLimit`
    puts it back to `pending`, if its window allows; other reasons set
    `failed`.
- **The three runners, in brief:**
  - **Plugin:** the skill claims through `serendip mcp --investigate`
    (decision 11).
  - **Watcher:** `serendip investigate --watch` (decision 7).
  - **Built-in:** `investigate.Runner` in `serendipd` (decision 8).

### 7. The watcher: `serendip investigate --watch`

- **Start-up.**
  - It is opt-in: started by the person, with `--scope <project>`
    (repeatable) and `--name`.
  - It uses the CLI sign-in on that machine (the person's roles).
  - It refuses to start if `claude` isn't on `PATH`.
- **The poll loop** runs one job at a time.
- **An investigation run:**
  - It claims, then writes a temporary MCP config (`serendip mcp
    --investigate --run-token-stdin`). The token goes in through a pipe,
    never a file or an argument.
  - It runs `claude -p "/serendip-investigate INC-<n> --claimed"` with:
    - `--plugin-dir <installed plugin>`,
    - `--mcp-config` and `--strict-mcp-config`,
    - `--disallowedTools "Bash,Edit,Write,NotebookEdit,WebFetch,WebSearch"`,
    - `--permission-prompts none`,
    - `--max-turns 40`,
    - `--session-id <uuid>`.
  - The child's environment drops `ANTHROPIC_API_KEY`, so a run never
    bills the API by surprise. The docs say why.
  - It renews the lease every 60 s.
- **How it ends:**
  - A non-zero exit whose result text matches the plan-limit message
    releases with `planLimit` and the reset time.
  - Any other failure releases with `runnerError`.
  - Killing the watcher lets the lease expire (criterion 9).
- **Chat turns:** `claude -p --resume <session>` for each conversation.
  The watcher keeps `conversationId → sessionId` in its config folder
  (owner-only). It streams `text_delta`s to `POST …/messages/{mid}/deltas`.
- **As built (T012, 2026-12-01).** Where it differs from the above:
  - **The token handover.** Claude Code starts the MCP server from
    `--mcp-config` itself, so the watcher can't write to its stdin. The
    token stays in the watcher, which serves the run's MCP server
    in-process. The config starts `serendip mcp --relay`, a byte relay
    to a loopback port the watcher opened for the run, unlocked by a
    one-run key in `SERENDIP_RELAY` (set on `claude` only; the config
    names `${SERENDIP_RELAY}`). RP-140. `--run-token-stdin` stays for
    other hosts.
  - **The prompt** is `/serendip-investigate INC-<n> --claimed
    --incident <id> --investigation <iid>`. Its `investigation_claim`
    answers with the claim already made (token taken out), so the skill
    reads the Incident and context as a plugin run does. **T013's skill
    must take these arguments.**
  - **Tools:** `--disallowedTools` also leaves out `PowerShell`, `Read`,
    `Glob` and `Grep` (the machine's files, the CLI's sign-in among
    them). `--allowedTools mcp__serendip,Agent,Task,Skill` and
    `--permission-mode dontAsk` let the run read through Serendip with
    nobody to answer a prompt.
  - **`--plugin-dir`** is the watcher's optional flag; without it the
    installed plugin is used. **Checked in T013** (Claude Code 2.1.333):
    `--strict-mcp-config` keeps the plugin's own server
    (`plugin:serendip:serendip`) out, and the bare `/serendip-investigate`
    resolves to the plugin's `serendip:serendip-investigate`.
  - **Limits:** a run gets 30 minutes (then `timeout`), a chat answer 14.
    Investigations use `--no-session-persistence`.
  - **A chat session** is started with the Incident and earlier messages
    as data; a `--resume` of a session that's gone starts afresh once.
  - **The prompt goes in on stdin** (`claude -p` reads it there), not as
    an argument: Windows limits a command line to 32 KiB, and npm's
    `claude.cmd` shim mangles quotes in arguments.
  - **The long poll** has its own HTTP client (45 s), since the CLI's
    gives up at 30 s, the route's wait.

### 8. The built-in runner and the inference capability

- **`core/ai`** (new; the AI inference capability, constitution 1):
  - `ChatModel` with `Chat(ctx, ChatRequest) (ChatStream, error)`;
  - the types `Message`, `Tool`, `ToolCall`, `Delta` and `Usage`;
  - `Hardware` and `TierFor(Hardware) Tier` (decision 14).

  No product names.
- **`providers/ai/openaicompat`** (new): standard-library HTTP to
  `POST {base}/chat/completions`.
  - It sends tools and `stream: true` (SSE, `data:` lines,
    `[DONE]`), and handles tool-call deltas.
  - It uses `response_format: json_schema` for the submit, when the
    endpoint takes it.
  - Errors are typed (unreachable, timeout, malformed), each mapped to a
    `reason`, with no retry.
- **The connection.** `AIConnection` is a singleton kind at `/`, served
  at `/v1/ai/connection`. Its spec:
  - `enabled`, `baseURL`, `model`;
  - `apiKeySecret`: a Secret ID; the value is read through the Secrets
    capability and never returned;
  - `contextTokens` (default 16 384) and `timeoutMinutes` (default 30);
  - `source`: `manual`, or `package` (decision 14).

  `POST /v1/ai/connection/test` sends one short completion and reports
  the latency and whether tool calls work.
- **`investigate.Runner`** (new top-level package, like `mcp/`) runs one
  job at a time, in one goroutine.
  - **The loop:**
    1. the method prompt, the Incident and the curated context
       (decision 15);
    2. tools: the investigation tool set, plus `submit_report` with the
       report's JSON Schema;
    3. calls go in process to the authorizing `/v1` mux with the run
       token, each tool result capped at 16 KiB for the model, and at
       the room left in the connection's `contextTokens` (amended
       2026-12-05, T018, RP-147);
    4. it stops at `submit_report`, at 25 tool calls, at the
       deadline, or when the context window is full (then it asks for
       the report).
  - **A malformed `submit_report`** gets one correction turn: the
    server's refusal goes back to the model, with only `submit_report`
    offered. A second malformed one ends as `failed: malformedReport`
    (criterion 10: no retry loop). Amended 2026-12-05 (the user's call,
    T018; it was "no second attempt"), RP-147.
  - **It picks up** pending investigations not assigned to a watcher.
    When the connection is disabled or unreachable, it leaves them to
    watchers and the window.

### 9. Started automatically, the window, the lease

- **The rule setting.** `AlertRuleIncidents.Investigate bool` is off by
  default. When the correlator (`core/reconcile/incidents.go`) opens an
  Incident from such a rule, it creates a `pending` automatic
  Investigation in the same pass. A joining Alert never adds a second
  one.
- **The reaper** (`core/reconcile/investigations.go`) runs every 30 s,
  as one writer that re-reads under a lock, like the Incident writer:
  - a `pending` one past its window becomes `failed: noRunner`
    (criterion 2);
  - a `running` one whose lease expired goes back to `pending`, keeping
    its window from creation;
  - its `claimId` changes, so the old session is dead.
- **Notification.** An automatic investigation that succeeds queues one
  Incident delivery, event `investigated`, with the summary. It uses the
  Incident's channels, at the Incident's severity, once per
  Investigation (deduped by ID). A failure isn't notified, since the
  channels already had the Incident.
- **The timeline** gains `investigationStarted` and
  `investigationFinished` entries, assembled on read from the children,
  like comments.

### 10. Judging and applying

- **Judging:** `POST …/investigations/{iid}/judge` with
  `{rootCauses: {id: accepted|rejected}, recommendations: {id:
  applied|dismissed|suggested}}`. It's stored in the spec as
  `judgements` with `by` and `at`, audited, and given to the next run's
  context.
- **Prepared actions** come from an allowlist in `api/catalog`:
  - `deployments_promote` (including promoting the previous release
    back);
  - updating a Deployment's overrides or variables;
  - `deployments_update` replicas;
  - updating a Component's variables.

  T008 fills it from the operations that exist. Each action's args are
  checked by the operation's own `Request(args)` at submit.
- **Applying:** `POST …/recommendations/{rid}/apply` builds the
  operation's request and serves it in process through the authorizing
  `/v1` mux **as the caller**: their roles, their policy decision, the
  ordinary route.
  - The audit row carries `cause: investigation:<iid>/recommendation:<rid>`
    (migration 0012 adds `audit_log.cause`, through
    `audit.WithCause`).
  - On 2xx the recommendation becomes `applied`.
  - **A destructive action** (a DELETE, or `Hints.Destructive`, which
    includes scaling to zero) isn't sent. Apply files `POST
    /v1/approvals` for it as the caller, with the investigation as the
    reason, and returns the Approval (criterion 12).
  - **A Reader** is refused by the route's own check.
- **The console** shows the operation, the method, the path and the args
  before Apply. The AI never calls apply. It's left off MCP, with the
  reason "applying is a person's action".

### 11. Interfaces: the investigation tool set and `serendip mcp --investigate`

- **`catalog.InvestigationTools()`** is the one list of read operations
  a run may use:
  - Incidents, their timeline, comments and history (decision 15);
  - the graph, Components, Applications, Environments, Deployments and
    their runtime, events and logs;
  - stored logs and metrics, traces, AlertRules and Alerts, readiness;
  - Secrets' metadata, never values.

  A parity test checks every entry is a read.
- **`serendip mcp --investigate`** offers only that set plus
  `investigation_claim`, `investigation_renew` and
  `investigation_submit`.
  - After a claim, every call is sent with the run token.
  - Without a claim, it uses the person's delegated token, for reads
    only. **Amended 2026-12-03 (T017):** only the reads that find a run
    (Incidents, an Incident's investigations, one investigation); any
    other read before a claim or after its submit is refused, since it
    would go unmasked and past the access level (found live; RP-146).
  - With `--run-token-stdin`, the watcher's token is used from the
    start.
  - **Amended 2026-12-03 (the user's decision): `--auto-start`.** The
    plugin's `autoStart` option (plugin `userConfig`, boolean, off by
    default) reaches the server as `--auto-start=${user_config.autoStart}`
    (checked live with Claude Code 2.1.335: the default expands to
    `false`). With it, the server also offers
    `incidents_investigations_start` (`catalog.AutoStartTool`: no
    `runner` argument, always `runner: plugin`), sent with the person's
    delegated token, so the skill can start the investigation it then
    claims when none is pending. It's refused (409) while a claimed run
    is live, and the run token can't write anyway. The watcher's runs
    (`--relay`) never have it.
- **Plain `serendip mcp` and `/mcp`** also get start, list, get, cancel
  and judge for investigations, and conversation reads. Claim, submit,
  apply and sending a chat message are excluded, each with its reason.
- **CLI:**
  - `serendip incidents investigations list|get|start|cancel|judge|apply`;
  - `serendip incidents postmortem draft`;
  - `serendip incidents conversations list|get` and `serendip
    incidents chat INC-<n>` (an interactive prompt that streams);
  - `serendip ai get|set|test|watchers`;
  - `serendip investigate --watch`.
- **Console:** see the files list.

### 12. Authorization

- **New actions:**
  - `serendip/incidents/investigations/read`;
  - `serendip/incidents/investigations/write` (start, cancel, judge,
    and starting or writing in a chat);
  - `serendip/incidents/investigations/run` (claim, renew, submit,
    release, message deltas);
  - `serendip/ai/connection/read` and `serendip/ai/connection/write`.
- **Who gets them:**
  - **Reader** gets `/read` through `*/read`.
  - **Incident Responder** gains `investigations/write` and `/run`.
  - **Contributor and Owner** get them through `*`.
  - **Connection writes:** only an Owner at `/`. They go in
    Contributor's `NotActions`, and the route is decided at `/`.
- **Applying** needs whatever the target operation needs, and nothing
  less.
- **Chat privacy.**
  - A conversation's `status.owner` is the person who started it.
  - Every conversation and message route checks `investigations/read`
    or `/write`, and then that the caller is the owner. Another person,
    an Owner at `/` included, gets 404.
  - The watcher's relay must be the same principal as the owner.
- **The built-in agent principal** is `agent:serendip-ai`, with no
  stored assignment. Its automatic runs carry `Principal.Run.Grants`:
  Reader and Log Reader at the Incident's owning scope (Azure: the
  agent's managed identity with Monitoring Reader). `core/policy`
  accepts only read-only built-in roles as grants.
  - On-demand runs of the built-in runner use the requester's own roles.
    That's Azure's interactive case.
- **What a reader sees.** When `GET` returns an investigation, each
  finding whose read target the caller can't read becomes `{hidden:
  true, kind}`, with no excerpt and no note (criterion 11). Each
  `path` entry is filtered the same way.

### 13. Postmortem draft

- `POST /v1/incidents/{id}/postmortem/draft` needs `investigations/write`
  and a `resolved` (or `closed`) Incident. It creates an Investigation
  with `purpose: postmortem`, which runners handle like a diagnosis.
- Its report carries `draft`, built from the timeline, the accepted
  causes and the applied recommendations.
- The console shows it in the postmortem editor. Nothing is written to
  the Incident until the person saves through the ordinary `PUT`
  (criterion 15).

### 14. Hardware tier and the local-model package (offered where it fits)

- **Tiers.** `ai.TierFor` is a pure, table-tested function of free
  memory, cores and GPU memory, giving one of two tiers (the user's
  choice after T001, 2026-11-30):
  - `fitsUseful`: a GPU with ≥ 6 GiB free. The model is Gemma 4 E4B
    (Q4_K_M), with Qwen3.5 4B as the fallback. Its speed isn't measured
    yet, since there's no GPU node here; it's measured when one exists.
  - `tooSmall`: everything else, CPU-only nodes included.

  T001 measured CPU-only T470-class hardware at 24–28 minutes per
  investigation with the best model. The user judged that too slow to
  offer, so there's no `backgroundOnly` tier: CPU-only nodes use the
  Claude Code plugin or a LAN endpoint.
- **The readiness entry.** `serendipd` reads the nodes' allocatable
  memory, CPUs and GPU resources (`nvidia.com/gpu`, `amd.com/gpu`)
  through the Kubernetes provider, and reports capability `inference`
  with:
  - the tier;
  - whether a runner is connected, and the watchers seen in the last 10
    minutes;
  - when `tooSmall`, a pointer to the plugin or a LAN endpoint.
- **The package (`llama-server`)** stays in v1 as an option, offered
  only where the hardware allows (the user's choice, 2026-11-29). It
  is `providers/ai/llamacpp`:
  - **What it applies:** a Deployment of the pinned
    `ghcr.io/ggml-org/llama.cpp:server` image and a 10 Gi PVC for the
    model cache.
  - **How it runs:** `-hf <the model> -c 16384 -np 1
    --sleep-idle-seconds 600 --api-key-file` (a key Serendip generates
    into a Kubernetes Secret).
  - **How `serendipd` reaches it:** through the existing port-forward
    helper.
  - **The catalogue entry** is offered only at `fitsUseful`. Its
    `Requirements` come from T014's measurement.
  - **When installed**, it sets the connection to `source: package`.
    Removing the package clears it.
- **Where the tier is `tooSmall`,** the package isn't offered, and
  the readiness entry points to the plugin or a LAN endpoint. A local
  or LAN `llama-server`, Ollama or vLLM can still be connected by hand
  (`source: manual`) on any hardware, however slow. No node here has a
  GPU, so criterion 10 runs against `llama-server` started by hand on
  the desktop.

- **As built (T014, 2026-12-03).** Where it differs from the above:
  - **A GPU build, by vendor.** A package offered only on a GPU must run
    on it, so the image follows the best node's GPU: CUDA 12 for
    `nvidia.com/gpu`, ROCm for `amd.com/gpu` (one GPU requested), and
    the CPU build only when the tier check is overridden for a test
    (`SERENDIP_TEST_AI_TIER_FITS=1`). This replaces the plan's "no
    GPU-image variant" (Not done). All three are llama.cpp v1.1.0,
    pinned by digest (`providers/ai/llamacpp/VERSIONS.md`); T001's
    `b12845` has no image tag.
  - **GPU memory** comes from node labels: GPU Feature Discovery's
    `nvidia.com/gpu.memory`, AMD's `amd.com/gpu.vram` (or the legacy
    key). A GPU without the label is `tooSmall`, and the package list
    says why.
  - **Offered by the catalogue:** `reconcile.Package.Fits` (new, core)
    is the hardware check. `GET /v1/packages` shows it as not
    installable with the reason, and a new install is refused; an
    installed package stays if it stops fitting.
  - **The connection.** Once Ready, the package sets the connection
    (`source: package`, base URL `http://llama-server.serendip-llm.svc:8080/v1`,
    model `gemma-4-e4b`) only when there's none, or only the one its own
    removal cleared (an empty spec, which no person's PUT can make). One
    set by hand is kept (the install's message says so), and the
    package's own as a person changed or disabled it is never undone by
    a reconcile. Removal clears the package's own rather than deleting
    it (a delete needs an Approval).
  - **The image's GPU build is chosen once:** the running Deployment's
    image decides it after the first install, so a GPU label that drops
    out for a moment never swaps the build. The inference factory dials that
    base URL through the port-forward and reads the key from the
    package's Kubernetes Secret, so the key never enters the store.
  - **The pod:** `Recreate`, a 10 Gi PVC (`LLAMA_CACHE`), the key as a
    0400 file, a `/health` readiness probe, memory limit 6 GiB, model
    Gemma 4 E4B Q4_K_M with `--no-mmproj`.

### 15. The curated context and past Incidents

- **The method and the context** live in one place. The method text is
  `investigate/method.md`, embedded. The plugin's skill is generated
  from the same file (a test checks they match), so all three runners
  follow one method.
- **What's given up front:** the Incident, its Alerts, affected and
  related resources, the timeline (with changes), comments, earlier
  investigations' judgements, and past causes.
- **What's read through tools:** runtime, events, logs, metrics,
  traces, rules and the graph.
- **`GET /v1/incidents/{id}/history`** (a read) returns past causes:
  closed Incidents from the last 90 days that share an AlertRule or a
  Component with this one, and the accepted root causes of their
  investigations.
  - `resource.PastCauses(now, incident, candidates)` is pure and
    table-tested for the 90-day edge (criterion 14).
  - At most 20 Incidents, newest first, filtered to what the caller can
    read.

### 16. The chat card: `IncidentConversation` and `IncidentMessage`

- **The kinds:**
  - `IncidentConversation` is a child of the Incident, with `title` and
    `status.owner`.
  - `IncidentMessage` is a child of the conversation, with:
    - `role`: `user` or `assistant`;
    - `text`: up to 4 000 characters for a question and 16 000 for an
      answer;
    - `citations[]`: read numbers, resolved to links;
    - `actions[]`: prepared actions, as in decision 10;
    - `state`: `pending`, `streaming`, `done`, `failed` or `cancelled`,
      with a reason.

  Limits: 50 messages per conversation and 20 conversations per person
  per Incident. Both are audited as creates.
- **A turn:**
  1. `POST …/conversations/{cid}/messages {text}` stores the question
     and a `pending` answer, and returns both.
  2. **The runner** is the built-in runner if it's connected, else the
     owner's watcher if seen in the last 60 s. With neither, the answer
     is at once `failed: noRunner`, and the card says so (criterion 13).
  3. The runner claims the turn as a run session (decisions 2 and 5).
     That gives it the same reads, the same masking and the same refusal
     of writes, scoped to the Incident.
- **Streaming.** `GET …/messages/{mid}/stream` is ndjson, like
  following logs: `{delta}` lines, then `{done, message}`.
  - An in-memory hub (`api/turnhub.go`) fans deltas from the runner
    (`POST …/messages/{mid}/deltas` with the run token, or in process)
    out to readers.
  - The final text is stored at `done`.
  - `POST …/messages/{mid}/cancel` ends the session and the runner's
    request.
- **Applying from chat:** an answer's action applies through
  `POST …/messages/{mid}/actions/{n}/apply`, exactly as decision 10.
  "Delete X" gets a text answer that the chat can't do it, since a run
  session can't write and the delete allowlist is empty (criterion 13).
  **Amended 2026-12-03 (T017):** how a runner attaches one. Both
  runners offer the model a local tool, `answer_prepare_action
  {operation, args}` (`catalog.AnswerActionTool`), answered by the
  runner itself (the watcher's run MCP server, the built-in runner's
  chat loop), never sent to the API; its calls go with the turn's
  submit as `actions`, where the server keeps the allowlist's. Until
  then no runner sent any (found live).
- **Retention:** conversations go with the Incident (cascade) and its
  retention.

### 17. Footprint

- No runner and no watcher means no goroutine beyond the reaper's
  30-second tick, and no tables beyond the migration.
- Run sessions are memory only, bounded at 8 sessions × 4 MiB.
- The built-in runner is one goroutine, started on the first job.
- T018 measures criterion 17.

### 18. Access levels (amendment 1)

- **The field.** `InvestigationSpec.Access`: `stored` (the default) or
  `cluster`. `IncidentConversation` gets the same field.
- **Which reads are cluster reads.** `catalog.ClusterReads()`:
  `deployments_runtime`, `deployments_events` and `deployments_logs`
  (live). They stay in `InvestigationTools()`, so the tool list doesn't
  change with the level and the server is the one place that decides. A
  test checks each is in the tool set, and that every other entry reads
  only Serendip's store or a stored-telemetry provider.
- **The gate.** `runGate` reads the level from the stored Investigation
  (or conversation) on each call, as it already checks the claim. A
  cluster read at `stored` is 403, problem type
  `urn:serendip:problem:needs-cluster-access`, recorded in the read log,
  so `unreadable` lists it with reason `needsClusterAccess`. A raised
  level applies to the very next call of a run in progress.
- **Raising it.** `POST /v1/incidents/{id}/investigations/{iid}/access
  {level: cluster}`:
  - **Who:** a new action, `serendip/incidents/investigations/access/action`
    (Incident Responder, Contributor and Owner), at the Incident, and the
    caller must be a **person**. `core/policy`'s agent guardrails deny
    it whatever the roles say, through a `personOnly` list beside
    `managesAccess` (spec 018's check); a run is denied it as a
    non-read. Audited, with `status.accessBy` and `at`.
  - **On a `running` or `pending` one:** the level changes in place; the
    run goes on (the plugin's path).
  - **On a finished one:** it starts a new investigation at `cluster`
    with `spec.continues: <iid>`, `trigger: onDemand`, the old one's
    `notes`, and the asker as `requestedBy`; 409 if another is active.
    Earlier investigations are already in a run's context, so the new
    run sees what the first found.
  - **Starting at `cluster`:** `start {access: cluster}` also needs
    that action, so a person. An automatic start is always `stored`; the plugin's
    `autoStart` too.
  - **The chat card:** `POST …/conversations/{cid}/access {level}`, the
    owner only, a person.
- **Marking it.** At submit, the server sets `status.needsClusterAccess:
  true` when the run was at `stored`, its read log holds a refused
  cluster read, and the report has no root cause or none above `low`.
  The console shows **Continue with cluster access**; an automatic run's
  notification says so in its text; the CLI's `get` shows it. Nothing
  starts by itself.
- **The runners.**
  - **The method** (`method.md`, so all three) says: start from stored
    data; a refused cluster read isn't an error; if no proper cause is
    found, say what the cluster reads would check, in the report.
  - **The plugin's skill** adds: on the first `needs cluster access`
    refusal, ask the person whether to allow live cluster reads, give
    them the command (`! serendip incidents investigations access
    <id> <iid> --cluster`, run as themselves in the session) or the
    console, and wait for their answer; then retry. The MCP server gets
    no tool for it, so the model can't raise it.
  - **The watcher and the built-in runner** change nothing: they submit,
    and the mark asks the person.
- **The CLI and MCP.** `serendip incidents investigations start
  --access cluster`, `… access <incident> <iid> --cluster`; `serendip
  incidents chat --access cluster`. MCP: `incidents_investigations_access`
  is left off, with the reason "raising a run's access is a person's
  act".
- **Without the observability package** a `stored` run has no logs or
  metrics, so it ends needing cluster access sooner. The readiness entry
  already says the package is missing.
- **As built (T021, 2026-12-03).** Where it differs from the above:
  - **A turn's level** is taken from its conversation when the turn is
    claimed, and a raise updates the conversation's live turns in the
    session table; turns are in memory, so the store isn't read per
    call (RP-143). An investigation's is read from the store at every
    call, as planned.
  - **Raise only.** The access routes take `{level: cluster}` and
    nothing else (400): a level is never lowered; a new run starts at
    stored. A second raise changes nothing.
  - **The person-only check** also covers a person acting through an
    assistant (`Via`), as `managesAccess` does.
  - **`unreadable[].reason`** is a new field (`needsClusterAccess`);
    `why` still carries the refusal's detail.
  - **The notification** puts the line before the summary, so a card's
    300-character cap never cuts it off; the webhook body gains
    `investigation.needsClusterAccess`.
  - **The CLI** raises with `--cluster` (a boolean), and `incidents
    conversations access` exists beside `chat --access cluster`.
  - **Tests** that read live logs now start their runs at `cluster`; the
    automatic built-in run's test expects the live logs refused.

### 19. Masking classes (amendment 1)

- **The settings.** A singleton `AISettings` at `/`, served at
  `/v1/ai/settings`, actions `serendip/ai/settings/read|write`; Reader
  reads, an Owner at `/` writes (Contributor's `NotActions`, as the
  connection). Spec: `mask: {emails, publicIPs, tokens}`, each a bool,
  default true (a missing record means all on). Secret values have no
  switch.
- **The masks** (`api/maskclasses.go`, called from `api/runmask.go`),
  run after the Secret values. Candidates are found by literal and byte
  scans (an `@`, a run of address characters, a token's prefix) and only
  they are checked, with `net/netip`, hand-written token matchers, or a
  standard-library `regexp` anchored at the candidate; every scan is
  linear (T022: unanchored patterns cost 25x more, and a lazy one per
  candidate was quadratic). A match never starts inside a JSON escape,
  and a key block never runs past a JSON string's end, since answers are
  JSON:
  - **emails:** a conservative `local@domain.tld` → `[email]`;
  - **public IPs:** IPv4 dotted quads and IPv6 parsed with `net/netip`;
    kept when `IsPrivate`, `IsLoopback`, `IsLinkLocalUnicast`,
    unspecified, or in 100.64.0.0/10 → else `[ip]`;
  - **tokens:** JWTs (`eyJ…\.…\.…`), `Bearer <value>`, `AKIA…`
    keys, `ghp_`/`github_pat_`/`glpat-`/`xox[abp]-` tokens, and
    `-----BEGIN … PRIVATE KEY-----` blocks → `[token]`.
- **Where:** the same places as Secret values (decision 5): every run
  answer before the read log, message deltas, the built-in runner's
  prompts, a release's message. At submit, a report's text is masked
  with the classes (not refused, unlike a Secret's value).
- **Streaming.** `runMask.cut` also holds back a tail that could be the
  start of a class match: everything after the last whitespace, up to
  512 bytes, or 8 KiB when it may begin a token (a JWT is often longer);
  a `Bearer` word until its value follows; a private-key block until its
  END line.
- **Claims fail closed.** What a claim hands back (the Incident, the
  context, a chat's history) is masked as JSON; if the masked document
  no longer decodes, it's left out, never handed back unmasked.
- **Read once per claim.** The settings are read at claim, like the
  Secret values; a change applies to the next run.
- **The cost:** measured in T022's benchmark (`go test -bench Mask
  ./api`): 0.22 ms per 16 KiB read with every class on, against 0.047 ms
  for Secret values alone (the desktop); RP-144.

## Files

- **core:**
  - `core/resource/investigation.go`, `conversation.go` and `ai.go`
    (new), and `alerting.go` (`Investigate`);
  - `core/ai/` (new: `ai.go`, `tier.go`);
  - `core/policy/engine.go`, `builtins.go` (actions, Incident Responder,
    the run restriction, grants);
  - `core/audit/context.go` (`WithCause`);
  - `core/store/sqlite/migrations/0012_audit_cause.sql`;
  - `core/reconcile/investigations.go` (new; the writer, the reaper,
    automatic creation, notification), `incidents.go`, `delivery.go`,
    `core/notify/body.go`.
- **providers:** `providers/ai/openaicompat/` (new), and
  `providers/ai/llamacpp/` (new) with its
  `requirements.go` and `VERSIONS.md`.
- **api:**
  - `api/investigation_handler.go`, `runsession.go`, `runmask.go`,
    `conversation_handler.go`, `turnhub.go`, `ai_handler.go` (new);
  - `middleware.go`, `authz.go`, `incident_timeline.go`,
    `mcp_handler.go`;
  - `api/catalog/operations.go` and `investigate.go` (the tool set and
    the action allowlist).
- **New packages:** `investigate/` (the runner, `method.md`, the
  report's JSON Schema), and `mcp/server.go` (the investigate mode).
- **cmd:** `cmd/serendip/` (`investigate.go` for the watcher, `chat.go`
  for chat, and `mcp.go`'s flags); `cmd/serendipd/` (wiring, the
  hardware tier, the package).
- **Plugin:** `plugins/serendip/` (`.claude-plugin/plugin.json`,
  `skills/serendip-investigate/SKILL.md`,
  `agents/serendip-investigator.md`, `.mcp.json`), plus
  `.claude-plugin/marketplace.json` at the repo root.
  - **As built (T013):** an installed plugin's tools are
    `mcp__plugin_serendip_serendip__*` and the watcher's
    `mcp__serendip__*`; the skill and the subagent's `tools:` name both.
    The skill carries `method.md` and `report.schema.json` verbatim
    between markers (`investigate/plugin_test.go`, `-update` regenerates),
    since a watcher run can't `Read` a file beside it. It runs in the
    person's session (follow-up questions stay there, RP-141); the
    subagent, fenced to Serendip's tools, is for focused reads. It is
    `disable-model-invocation`: started by the slash command only. With
    no pending investigation it tells the person to start one, since
    starting is a write the tool set doesn't have, unless the plugin's
    `autoStart` option is on (decision 11, amended). `plugin.json`'s
    version is `cliVersion` (`cmd/serendip/version.go`, tested).
- **Amendment 1 (decisions 18 and 19):** `core/resource/investigation.go`,
  `conversation.go`, `ai.go` (`Access`, `needsClusterAccess`,
  `continues`, `AISettings`); `core/policy/builtins.go` (the access
  action, person-only; the settings actions); `api/runsession.go`,
  `runmask.go`, `investigation_handler.go`, `conversation_handler.go`,
  `ai_handler.go`; `api/catalog/investigate.go` (`ClusterReads`) and
  `investigations.go`; `investigate/method.md` and the skill;
  `cmd/serendip`.
- **ui:**
  - `ui/src/screens/Incidents.tsx` (the Investigation panel,
    recommendation cards, the postmortem draft, the chat card);
  - `ui/src/screens/AISettings.tsx` (new);
  - the navigation, and `lib/permissions`.
- **Docs:** ADR 0027, `ai-operations.md`, `operations.md`,
  `capability-model.md`, `authorization.md`, `resource-model.md`,
  `cli-and-mcp.md`, the PRD, build-vs-adopt, the risk register, the
  footprint doc, and a guide (`docs/guides/ai-diagnosis.md`) with the
  plugin and watcher set-up.

No new Go dependency: everything is standard library and the existing
MCP SDK.

## Risks (each an RP row in T002 unless noted)

- **Data leaves the machine** with the plugin, the watcher or a hosted
  endpoint. The guide says what is sent; the local model and a LAN
  endpoint keep it inside.
- **Prompt injection** can mislead a report, but can't act (decisions 2
  and 3).
- **Wrong diagnoses** are why confidence is a category, evidence must be
  real reads, and people judge.
- **Unknown secrets in logs** aren't masked. Neither are values under 6
  characters.
- **Plan limits mid-incident** fail the run as `planLimit` and put it
  back to `pending`. The Incident was already notified.
- **The subscription terms** are a grey area for unattended personal
  use. It's opt-in, and the guide says so.
- **Sessions are lost on restart** (memory only). The lease expires and
  the investigation goes back to `pending`.
- **Small local models** are too slow on CPU (T001: 24–28 minutes per
  investigation on a simulated T470), so the package is offered only
  with a GPU. Its GPU speed is unmeasured until a GPU node exists.
  Small models also stumble on the report's format, which the runner's
  structured-output step (T011) covers.
- **Idle unload is uncertain** (`--sleep-idle-seconds`), measured in
  T014.
- **Access levels (amendment 1):** a `stored` run finds less, so more
  runs need a person's answer before they find a cause, and an automatic
  run at 3 a.m. may wait for one. Accepted: live cluster reads are what
  the person consents to (RP row in T021).
- **Masking classes (amendment 1):** false positives (a version string
  that looks like a public IP, an email-like log key) hide evidence, and
  shapes not on the list aren't caught. Each class can be turned off;
  RP row in T022, with the measured cost.
- **The Claude Code CLI's flags and output** change often. The watcher
  checks `claude --version` and the stream's event types, and fails
  plainly on a mismatch.

## Not done (spec "Out", plus the plan's own)

- From the spec:
  - runbooks and automatic execution;
  - AI executing anything, and AI-made Incidents;
  - HolmesGPT;
  - testing hosted billed endpoints or the Anthropic protocol;
  - a platform-wide assistant;
  - OpenChoreo's RCA contract.
- The plan's own:
  - more than one built-in connection;
  - running several built-in jobs in parallel;
  - a vector store;
  - ~~a GPU-image variant of the package~~ (built in T014 after all:
    a GPU-only package needs a GPU build);
  - persisting run sessions across a restart;
  - MCP elicitation.

## Acceptance criteria → tasks

| Criterion | Tasks |
|---|---|
| 1 (hardware measured) | T001 |
| 2 (honest with no runner) | T006, T008, T014, T017 |
| 3 (plugin) | T010, T013, T017 |
| 4 (seeded faults) | T017, T018, T021 |
| 5 (no root cause) | T003, T017 |
| 6 (read-only) | T004, T007, T011, T017 |
| 7 (prompt injection) | T007, T011, T017 |
| 8 (masking) | T007, T017 |
| 9 (watcher) | T006, T012, T017 |
| 10 (built-in runner) | T005, T011, T018 |
| 11 (reader's view) | T007, T008, T017 |
| 12 (apply and judge) | T008, T015, T017 |
| 13 (chat card) | T009, T016, T017, T018 |
| 14 (past Incidents) | T003, T008 |
| 15 (postmortem draft) | T008, T015, T017 |
| 16 (parity) | T010 |
| 17 (measured) | T018 |
| 18 (docs) | T002, T019 |
| 19 (access levels) | T021, T015, T016, T017 |
| 20 (masking classes) | T022, T015, T017 |
