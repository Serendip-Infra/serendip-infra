# api/ — HTTP API over core

- net/http + stdlib routing (Go 1.22 patterns). No web framework without an ADR.
- Handlers are thin: decode -> core/store call -> encode. No business
  logic, no direct provider calls. Calling `core/store.Store[S,St]`
  directly from a handler *is* the core call (spec 002) — there's no
  separate domain-logic layer between them yet.
- Authorization (spec 017, `authz.go`): every `/v1` route is registered
  through `NewServer`'s authorizing mux, which panics at startup for a
  route missing from `routeTable()`. Adding a route means adding its rule
  (action, and how its target scope is found). Handlers take the `Mux`
  interface, never `*http.ServeMux` directly. List handlers must pass
  their results through `filterReadable`, and graph handlers through
  `filterReadableRefs`. A refusal is 403 naming the missing action and
  scope. A refused mutation gets an audit row; the decision that allowed
  a mutation lands in `policy_decision` via `audit.WithPolicyDecision`.
  - A route whose target comes from the body must read it through
    `bodyDoc` (the same decoder as `decodeBody`); an unreadable body is
    refused, never passed on.
  - `/v1/authorization/*` (`authorization_handler.go`): every role
    assignment or definition change holds `Engine.LockAssignments` across
    its checks and its write, and uses `CheckAssign`/`CheckUnassign`
    (delegation, assignable scopes, the last Owner at `/`).
  - The server chooses IDs for role definitions, assignments and Secrets;
    a client-supplied `metadata.id` is dropped.
  - A 5xx answer never carries internal error text (`writeStoreErr`).
  - The model: `docs/architecture/authorization.md`, ADR 0014.
  - A kind served only beneath its owner (a Build, spec 022) goes in
    `nestedPaths`, not `resourcePaths`: it gets its own action namespace
    (`serendip/builds/*`) without generic CRUD routes. Use `actionPath`
    wherever a kind's actions are looked up.
  - Naming a Secret that the system will read for the caller (a build's
    `source.credentialSecret`) needs the value's data action at that
    Secret, checked by the handler (`sourceChecker`).
  - Component and Deployment admission (`ComponentHandler.admit`,
    `DeploymentHandler.admit`) reads a `workloadView`
    (`workload_view.go`, spec 027), never the stores directly: the
    handlers pass `storedView`, and a template's create a `pendingView`
    over its unstored batch. Decide a permission at `v.scope(at)`, so a
    pending resource is decided at its nearest stored owner.
  - Templates (spec 027, `template_handler.go`): built-in templates have
    fixed IDs and aren't stored. Reads of one are let through for anyone
    signed in by the rule's `builtInPublic`; changing one is 400. A
    version is addressed by its Template and label, so its DELETE uses
    `targetTemplateVersion` (the Approval names the version's ID), and
    `approvableNested` lets an approval request name it.
  - Using a template (`template_create.go`): preview and create share
    one path. It holds `workloadWrites`, admits each resource through a
    `pendingView` with its own permission check first, and writes the
    batch through `store.Atomic` with each resource's own context, so
    its audit row names its decisions. Never add a created kind without
    its route's write check. Field problems answer one 400 with the
    problem's `errors` list (`writeFieldErrors`).
  - Server-set spec fields (`createdFrom`) are refused on a client's
    create and kept or refused on update (`keepCreatedFrom`;
    `WithServerFields` on a generic handler).
  - Body-dependent checks on a generic `ResourceHandler` go in
    `WithAuthorize` (spec 024, `alerting_authz.go`): a rule's newly named
    channels need read on each, and a channel's allowances need the
    Owner-only `allowPrivateDestination/action`. Decide before checking
    existence, so a 404/400 never tells an unauthorized caller a resource
    exists.
  - Insights settings, expenses and budgets (spec 030,
    `insights_handler.go`, `expense_authz.go`): the settings PUT, every
    Expense and Budget create and update hold one `insightsWrites` lock
    (`lockedStore`), so the currency lock (409 while any Expense or
    Budget exists) and the overlapping-bill check (409) see writes in
    order. A check under the lock refuses with a `*deployRefusal`, which
    `ResourceHandler.writeStoreError` answers with its own status.
  - Cost and delivery reads (spec 030, `costs_handler.go`,
    `delivery_handler.go`): below a Project, name only what is beneath
    the scope or what `mayRead` allows (`costVisibility`). That covers
    400 messages too. Parse periods with `dayPeriod` and answer with
    `failQuery`. Never read a list without a bound when the answer is cut
    (`DeliveryQuery.Limit`).
  - A Project's overview (spec 035, `project_overview.go`): a `list` route,
    so it's unchecked and its handler filters every part (`visibleIn`,
    `filterReadable`). Never add a field about something the caller may not
    read, nor a count of it; a caller who can read nothing gets the same 403
    for a Project that doesn't exist. Each kind is read once.
  - Activity (spec 035, `activity_handler.go`): an entry's values come only
    from `audit.Changes`, whose allow-list per kind is `core/audit/shown.go`;
    never return a row's `before` or `after`. Each entry is decided on its own,
    at its `Place` with its `ReadAs` kind (`activityReads` for kinds without
    routes), never by the page it's on; what it names is checked too
    (`visibleChanges`, `visibleDecision`, `visibleCause`), and `next` is sealed. Someone who can't read a scope or an
    entry gets what they'd get if it didn't exist: an empty page, or 404. Never
    add a count. The log is read on its own read-only connection.
  - Terminals (spec 035, `terminal_handler.go`): the rules are
    `core/terminal`'s; the handler orders input and keeps each session's
    newest sign-in (`signin.go`). Every route finds the session by its ID,
    its person and its Deployment, and answers 404 otherwise. Never log or
    put in an error what's typed or shown. `signIn.still` must not count as
    activity. Write deadlines are per write and cleared after: over HTTP/2
    one that passes ends an idle stream.
  - Blocked and signed-out people (spec 040, `core/identity.Access`): the
    guard is around the `Authenticator`, so never authenticate a person past
    it. An answer that goes on for long runs under `whileSignedIn`, and a run
    session made for a person checks `signedOutSince` once it's added.
  - People, groups and the account (spec 040, ADR 0037, `directory_admin.go`):
    the one place that writes to the identity provider from a request. Every
    change starts with `begin` (the lock on role assignments, 503 while groups
    go by name), asks `core/policy/people.go`, and goes through `write`, which
    records it first: no record, no write. A removal goes through
    `records.RemoveIn` and its Approval. Whatever gives someone more access
    calls `cancelLinks` first. A password link is answered only by `makeLink`'s
    callers; never log, record or put in an error a link, password or token.
    `targetDirectory` decides at `/`. The console's token leaves its session
    only through `Console.accessToken`, for one's own password.
  - Nodes, invitations and plans (spec 031, `node_handler.go`): a
    Node's spec and its non-hardware status are the server's
    (`nodeServerFields`). Joins, drains, removes and plan applies are
    approval requests checked and previewed by `approvalNodes`, never
    direct writes. An invitation's `codeHash` never leaves the store
    (`InvitationHandler.view`). Cluster reads go through the optional
    `NodeCluster`; what's missing is named `unknown`, never guessed.
  - A singleton kind (the heartbeat) has no `{id}`: its DELETE uses
    `targetSingleton`, which looks up the one resource so the Approval
    names it. List it in `singletonKinds` so approval requests can name it.
  - Paused after a restore (spec 038, `platformrestore.go`): `pauseGate`,
    inside the authorization in `authzMux.HandleFunc`, answers every
    route but a GET 409 `ProblemPaused`. A new route that reads by POST
    goes in `pausedReads`; nothing else does, and the review's own routes
    are the only writes there. Each refusal is audited. Sign-in still
    records principals seen (`recordSeen`) while paused: people must sign
    in to review, and it acts on no app. The resume writes each Volume's
    choice (noted only, `reconcile.NoteResumeChoice`) and the images to look
    for in its own transaction (`sqlite.ResumePlatformRestore`'s `also`).
  - Not set up yet (spec 033, `setupgate.go`): `setupGateFor`, inside the
    authorization and before `pauseGate`, answers every route but
    `/v1/setup*` and `GET /v1/readiness` 409 `ProblemNotSetUp`, reads
    included, while the `SetupGate` is shut. Each refusal is audited. A
    route that must answer before setup goes in `beforeSetup`; nothing else
    does. `GET /v1/setup` is served twice: on the outer mux without sign-in
    (the state only), and through `/v1` for a bearer token or a live session
    cookie with its CSRF header (`stateHandler`), where a Reader at "/" also
    gets the record. Never put the record, the code's hash or a backend's
    message in the public answer.
    `setup_confirm.go`'s `SetFirstAdmin` is a bounded exception to
    constitution 3 (ADR 0033, Amendment 1): the only provider call in the
    setup handlers, before the gate opens. Don't add others.
  - Unsilencing and similar undo actions are POSTs, never DELETE routes:
    every DELETE is a delete with an Approval.
  - Agents (spec 018): `core/policy` denies them access management and
    answers `NeedsApproval` for their deletes. `deny()` turns that into a
    403 with `ProblemNeedsApproval`, and every DELETE route must check an
    action ending in `/delete` (`deleteactions_test.go`).
  - **No destructive operation without an Approval** (constitution 5,
    spec 019, ADR 0016, `docs/architecture/approvals.md`):
    - The authorizer's `wrap` attaches an approval intent
      (`store.WithApproval`) to the context of **every DELETE route**,
      after its checks pass, and adds `Serendip-Approval-Id` to a 2xx
      answer. A new delete path must carry an intent too: the store
      fails closed (`store.ErrNoApproval`, a 500 if it ever reaches
      the API) and has no bypass. `deleteactions_test.go` names a route
      that doesn't leave one `Executed` Approval.
    - Approval routes (`approval_handler.go`) record requests and
      decisions only. Execution belongs to the approval reconciler, never
      a handler. `POST /v1/approvals` is the one route that lets
      `NeedsApproval` through (`allowNeedsApproval`).
    - Approvals are not in `resourcePaths`: no generic `PUT` or `DELETE`.
      Status is built by the server, never taken from a client.
    - A blast-radius ref's `LastSpec` is clean-up input and is never
      returned (`approvalView`). Lists page with `limit`/`after` and
      `Serendip-Next-After`, through `sqlite.ListApprovals`; never list
      all approvals.
  - Stored logs and metrics (`observability_handler.go`, spec 023): scope
    before the provider is asked; a provider reads only the targets it's
    given. A search across several Deployments checks
    `serendip/components/logs/read` on each with `allowedAt`, passes only
    the allowed ones, and counts the rest in `omitted` without naming
    them. Never widen a target, and never send a query broader than the
    caller's Deployments.
  - Directory reads (`directory.go`) are gated like `/principals`
    (`mayListPrincipals`). They read the optional `identity.Directory`
    (`WithDirectory`) under a 10 s deadline, then fall back to the
    principal registry with `source: signedIn`. Never put a directory
    error in a response: it can name pod internals.
- Actor resolution happens in `AuthMiddleware` (`middleware.go`, spec 015):
  - the static `SERENDIP_API_KEYS` token->actor map first;
  - then the Identity capability's `core/identity.Authenticator`, which
    yields a `person:<name>` actor, or, from a trusted agent issuer
    (spec 018), an `agent:<alias>/<sub>` actor with its sponsor in the
    audit context (`audit.WithSponsor`; 503 if the sponsor can't be
    read);
  - a run token (`srun_…`, spec 029, `runsession.go`) resolves to its
    session: the claimant with `policy.Run`, audited as
    `agent:investigation/<sub>` with the claimant as sponsor. It's
    good only while the stored Investigation runs under its claim.
    `runGate` (wired in `authzMux.HandleFunc`) lets a run call only
    `catalog.InvestigationTools()` and its own run routes (403
    otherwise), and masks every tool answer for Secret values
    (`runmask.go`), then the masking classes switched on in
    `AISettings` (`maskclasses.go`: emails, public IPs, tokens; a
    singleton at `/` like `AIConnection`, Owner-only writes), before
    it's sent or logged. A secrets check (a report, an action's
    arguments) uses `runMask.quotesSecret`, never `apply`, or a class
    match would be refused as a Secret. Whatever a claim hands back goes
    through `maskJSON`, which leaves out what won't decode masked. A new
    route a run should read goes in the catalogue's tool set, never
    around the gate.
  - Investigations for people (`investigation_handler.go`, spec 029
    T008): every state change goes through the Investigation writer.
    Apply serves a prepared action (`catalog.PreparedRequest`'s
    allowlist) through the authorizing mux without the middleware
    (`serverOptions.inner`) **as the caller**, with `audit.WithCause`;
    never call a store or provider for it directly. A destructive action
    (a delete, or scaling to zero) is never prepared: dropped at submit
    by `preparedAction`, and refused at apply (RP-137). An investigation is always returned through
    `readView` (findings and reads the caller couldn't make are
    `{hidden, kind}`), never as the stored document.
  - The chat card (`conversation_handler.go`, `turnhub.go`, spec 029
    T009): a conversation is its owner's alone. Every route checks
    `investigations/read|write`, then `ownConversation`/`ownMessage`
    (404 for anyone else, an Owner at `/` included); never answer a
    conversation or message without it. `privateKinds` keeps them out
    of the graph routes. A turn is claimed as a run session with
    `policy.Run.Turn` (its own answer is the only place it may run).
    Deltas go through `turn.append`, which masks and holds back a tail
    that could begin a Secret value (`runMask.cut`); the stored text is
    what readers were sent. Apply from chat uses `sendPrepared`, as a
    recommendation does.
  - The built-in runner (`builtin.go`, spec 029 T011, `investigate/`)
    reaches the API only through `Local`: it claims through the
    authorizing mux as the job's `Requester` (the person who asked, as
    resolved when they asked; opaque, made only by `requesterFrom`), and
    makes every later call with the run token through the full `/v1`
    middleware, so the gate, masking and read log apply as to any runner.
    The built-in agent (`agent:serendip-ai`) is built in process only
    by `Local.agent`, only for an automatic investigation, already
    carrying `policy.Run{Investigation, Grants}` (Reader and Log Reader
    at the Incident's owning scope); the run claim accepts that one
    restricted caller and keeps its grants. Never build a `policy.Run`
    caller anywhere else, and never hand the runner a store or provider.

  - a node token (`snode_…`, spec 031, `nodegate.go`), after the API
    keys, resolves on every request (no cache) to a `node` principal,
    audited as `node:<name>`; a revoked one is 401 at once. `nodeGate`
    (outermost in `authzMux.HandleFunc`) lets a node reach only its own
    Node's `/v1/agent/nodes/{id}/…` routes, and lets no one else reach
    those routes (an Owner's `*` included): 403 either way, a refused
    mutation audited. A node's credential is issued only with its Node
    Agent assignment, in one transaction (`issueNodeAgent`).
  - The agent channel (`agent_channel.go`, spec 031 T010) is its own
    listener (`AgentChannel`, `WithAgentChannel`): `/agent/*` and
    `/v1/agent/*` only; the console's listener 404s both. Redemption
    (`POST /agent/join`) answers one generic 401 for every refused code
    and puts the reason only in the audit row and `/agent/join/status`.
    A join token lives only in `joinTokens` (memory, 30 min) and leaves
    only in the joining Node's claim answer, once: never log a request
    body there, never put a token in a status, result or error.
    Since spec 034 T013 the channel is TLS (`AgentChannel.Trust`: the
    key's pin and the CA). Over plain HTTP (`r.TLS == nil`) `plainServed`
    lets through only `/v1/agent/nodes/…` with a node token; everything
    else is a 403 read unseen. Never add a route reachable over plain HTTP
    that takes a code, a script or a binary. The printed command pins the
    key (`joinCommand`); its parts are checked (`install.CheckServer`,
    `validPin`) before they reach the shell line.
    Since T014 (`agent_channel_plain.go`) an agent that joined before
    moves: `GET /v1/agent/nodes/{id}/ca` (a node route, so `nodeGate` and
    the credential hold it) answers the channel's `https://` address and
    CA. A heartbeat or report over TLS records `status.agentTlsSince`
    inside its own Node write (`noteTLS`); a redemption sets it. Then
    `closePlainOnceDone` asks `sqlite.ClosePlainAgentChannel`, which closes
    plain HTTP for good (audited) once every Node with a live credential
    has it; `plainHTTP.closed` is read at startup. Never reopen it, and
    never record TLS use outside a Node write that's audited.

  Outcomes: an invalid token gets 401 with a generic message, and
  `reconcile.ErrProviderNotReady` gets 503. A nil authenticator means API
  keys only. Keep `api/` provider-neutral: it sees only the interface,
  never a product. Everything downstream reads only the resolved actor
  from context (`core/audit.ActorFrom`), never how it got there.
- With the web console wired (`*Console`, spec 016, ADR 0013), the
  session cookie `serendip_session` is a third credential, resolved in
  the same middleware to the same `person:` actor:
  - Cookie requests must carry `X-Serendip-Csrf: 1`, and unsafe methods
    an exact `Origin`; never add CORS headers.
  - Bearer + cookie together is a 400.
  - Tokens live only in `session.go`'s in-memory table; nothing in `api/`
    may log, return or persist a token or a raw session ID.
  - Refresh is serialised per session (`ensureFresh`); keep it that way
    (rotated refresh tokens are single-use).
  - A secret's value goes to a session only within 5 minutes of its person
    entering their password again (`confirm.go`, spec 035 T054): a new route
    that answers with a value calls `refuseUnconfirmed` first. The proof
    comes from `identity.Confirmer`, never from a sign-in.
  - A terminal and one's own new password need it of a bearer token too (spec
    040): call `refuseUnproved`, which takes `SignInProofHeader`. Never log,
    keep or answer with a proof.
  - Login routes (`/auth/*`) live on the outer mux beside the console's
    static files, outside `AuthMiddleware`.
- Hardening applies to every client (`hardening.go`): server timeouts,
  a 1 MiB body limit (use `decodeBody`, which answers 413), and
  `Cache-Control: no-store` on `/v1`.
- Routes needing no auth (e.g. `GET /healthz`) are registered on a
  separate outer `http.ServeMux`, with the authenticated `/v1/` subtree
  mounted as a single `AuthMiddleware`-wrapped handler (`server.go`) —
  not a per-route bypass flag. Follow this pattern for any future
  no-auth route rather than special-casing inside `AuthMiddleware`.
- Every mutating endpoint creates desired state; reconcilers do the work.
- Errors: RFC 7807 problem+json. Every response includes request ID.
- Interface parity (constitution 7): UI/CLI/MCP consume THIS API only.
