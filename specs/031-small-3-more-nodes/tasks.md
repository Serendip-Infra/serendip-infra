# Tasks: Spec 031, small-3: more nodes joining

Status: Approved by the user, 2026-12-07, with `plan.md`. Task issues are
opened as one paced batch, sub-issues of epic #72.

- **[P]** can run beside the task before it.
- **[A]** can be handed to a subagent (tests, docs).
- **Order:** milestones in sequence, except M4 (agent) can run beside M3
  (API) once M2 is done, and M6 (console) beside M5.
- **Before a commit:** contract-guardian before every commit under
  `core/` or `providers/`; go-reviewer at the end of M1, M3, M4 and M5.
- **Each task:** one commit that closes its issue, pushed to `spec-031`.
- **"Criterion N"** is spec.md's acceptance criterion N; **"decision N"**
  is plan.md's.
- **You (the user)** are marked where a step needs you.

## M0: Proof of concept

### T001: K3s POC on disposable VMs

- **Do:** by hand, on three Ubuntu 24.04 VMs (Oracle Arm, or Google
  Cloud), with K3s at the L480's version and `--flannel-backend=none
  --disable-network-policy --secrets-encryption` + Cilium as the agent
  installs it:
  - a single server with some objects (namespaces, Secrets, a
    Deployment); stop, copy `state.db*`, convert with `cluster-init`;
    check every object is still there (U1);
  - measure K3s's RSS before and after the conversion;
  - `k3s token create --ttl 30m`: join a worker with it; try a server
    with it (U2);
  - join a 2nd and 3rd server with the server token; check members
    through etcd's API on 2379 with the client certs, JSON gateway or
    not (U8);
  - delete a server's Kubernetes Node: is its member removed (U3)?
  - agent → server: in place, and by uninstall + delete + reinstall
    (U4, the `node-passwd` issue);
  - stop K3s on a server: do pods keep serving (U9)?
- **You:** create the VMs (SSH key only, no public serendipd) and give
  me their addresses.
- **Files:** `specs/031-small-3-more-nodes/verification.md` (POC
  section); a plan amendment if any answer is "no".
- **Verify:** every U1–U9 row in `plan.md` has a result with the
  commands and output in `verification.md`, and each "no" has its
  fallback chosen and approved by the user.
- **Done as (2026-12-07):** on Google Cloud (three e2-medium VMs,
  Oracle had no Arm capacity), K3s installed by this branch's
  `serendip-agent bootstrap`. U1, U2, U3, U9 yes; U4 by the reinstall
  path; U8 no and not needed. New: an empty token on a server join
  silently makes a second cluster. Plan Amendment 1 approved by the
  user (no etcd operations; joins verified from the cluster's side). VMs
  and network deleted.

### T002 [A]: `profiles/small-3`: README and Google Cloud scripts

- **Do:** `profiles/small-3/README.md` (K3s and Cilium versions as
  pinned for edge-1, the node minimums from decision 9, the ports
  (U7), the budget). `gcp/`: `quota.sh`, `deploy.sh` (3 VMs in one
  zone, own VPC, firewall between them only, no external IPs, 50 GB
  pd-balanced, nightly stop schedule), `toggle.sh start|stop`,
  `teardown.sh` (VMs, disks, schedule, firewall, VPC).
- **Files:** `profiles/small-3/README.md`, `profiles/small-3/gcp/*.sh`.
- **Verify:** `bash -n` and `shellcheck` (if present) clean on each
  script; `deploy.sh --dry-run` prints the gcloud commands with no
  `--address`/external IP and one zone.
- **Done as (2026-12-07):** `common.sh` (settings, overridable), plus
  `quota.sh`, `deploy.sh`, `toggle.sh`, `teardown.sh` and a `tunnel.sh`
  (IAP tunnels; outbound port 22 was blocked during T001). No VM gets an
  external IP: Cloud NAT gives them downloads, IAP gives SSH. `bash -n`
  clean on all six (`shellcheck` isn't installed on the desktop);
  `quota.sh` ran against the project; `deploy.sh --dry-run` creates 3
  VMs, all in `asia-southeast1-a`, each with `--no-address`, and no
  external-IP flag.

## M1: Pure core

### T003: Resource types

- **Do:** `NodeSpec`/`NodeStatus` (decision 2), `JoinInvitation`,
  `NodeOperation` (types, phases, params without secrets),
  `TopologyPlan`; `PrincipalNode`; approval verbs `join`, `drain`,
  `remove`, `apply` with per-verb validation (target kind, `role`,
  `address`, `acknowledgeVolumes`); `ConditionTypeNodeHealth`.
  Validation functions for each kind.
- **Files:** `core/resource/infra.go`, `joininvitation.go`,
  `nodeoperation.go`, `topologyplan.go`, `approval.go`,
  `authorization.go`, `alerting.go`, tests.
- **Verify:** `go test ./core/resource/...` passes, with table cases for
  each verb's valid and invalid bodies, each kind's validation, and the
  JSON shape of each (golden strings, as the approval tests do).

- **Done as (2026-12-07):** the four kinds and validators in
  `core/resource` (`infra.go`, `joininvitation.go`, `nodeoperation.go`,
  `topologyplan.go`); `ApprovalAction` gained `role`, `address`,
  `acknowledgeVolumes` and an `Equal` (the API compared actions with
  `==`); `CompatibilityFinding` (investigations already have a
  `Finding`). contract-guardian PASS; its findings fixed here: each
  operation parameter is checked by what it is (a bare `https://host:port`
  server URL, an IP, a version, a path), results are limited to each
  type's keys and the token operations report none; `codeHash` redaction
  moved to T011's Verify. Until T008, the approval reconciler fails any
  verb but delete, so a new-verb request can't act.

### T004: `core/topology`: compatibility, recommendation, plans

- **Do:** `Compatibility` (decision 9's findings), `Recommend`, `PlanHA`,
  `PlanDown`, `CheckEndState` (decision 11).
- **Files:** `core/topology/doc.go`, `compatibility.go`, `recommend.go`,
  `plan.go`, tests.
- **Verify:** `go test ./core/topology/...` with cases for: each
  incompatibility (criterion 3, unit); 1 → 2 nodes is worker with the
  reason (criterion 8); the 3rd node yields the HA plan's 7 steps in
  order plus "worker only" (criterion 9); a 4th node is a worker
  (criterion 12); an even end state refused (criterion 13); removing
  one of three proposes `PlanDown` (criterion 21, unit); a
  control-plane member on another subnet refused.

- **Done as (2026-12-07):** `core/topology` (`doc.go`,
  `compatibility.go`, `recommend.go`, `plan.go`, one test file, 90.8%
  coverage). Beyond the plan's list: `PlanAdd` (a machine that makes an
  even count odd), `Consequence` (the remove approval's preview text),
  `FaultTolerance`, and a typed `Refusal` matching `ErrRefused`. The
  kernel minimum is passed in by the profile (`Requirements`), so core
  names no network layer; `NodeReport` gained `initSystem` for the
  systemd check. `Recommend` answers machines in the order they asked,
  each assuming the ones before are taken. `PlanDown` doesn't require
  every machine healthy (shrinking is how a lost member is recovered
  from), and demotes an unhealthy member first. contract-guardian PASS;
  its nit (a map's order deciding which refusal is reported) fixed.

### T005 [P]: `core/topology`: availability

- **Do:** `Availability` (decision 14), pure.
- **Files:** `core/topology/availability.go`, test.
- **Verify:** `go test ./core/topology/...` with cases for 1, 2, 3
  nodes and 3 with one down: each layer's text and fault tolerance
  (0 at 2 members, 1 at 3), and no input gives an Environment `ha`
  while any layer is single (criterion 16, unit).
- **Done as (2026-12-07):** `availability.go` and its test (93.5%
  coverage for the package). Five layers with stable codes
  (`clusterControlPlane`, `serendipControlPlane`, `platformServices`,
  `workloads`, `storage`; no product names in core), each with a level,
  the failures it survives now, a summary and per-package details. The
  cluster control plane counts healthy members above a majority ("3
  members, 1 down, tolerates 0 more failures"; under a majority, "the
  cluster's API is down"). Beyond the plan: `NodeView.Cordoned`
  (cordoned machines don't count for workloads); storage takes copies
  per volume, not a flag; workloads take `SingleReplicaComponents` and
  stay single-instance while any Component has one replica or a local
  volume (contract-guardian finding 1, fixed); packages not running are
  reported as such (finding 2, fixed). contract-guardian PASS. A test
  sweeps node sets, services, tied Components and copies: no Environment
  is ever `ha`, and a layer is `ha` exactly when it tolerates a failure.

### T006 [P]: Roles

- **Do:** Node Agent (assignable only at a Node scope) and Node
  Onboarding built-ins; Contributor's NotActions gain the node and
  plan actions; Reader reads nodes, invitations and plans (decisions 3,
  4).
- **Files:** `core/policy/builtins.go`, tests.
- **Verify:** `go test ./core/policy/...` with cases: Node Onboarding
  may write invitations and read nodes and nothing else (criterion
  24); Contributor can't cordon, drain, remove or apply; Node Agent at
  Node A allows `nodes/agent/*` at A only (criterion 23, unit).
- **Done as (2026-12-07):** the node, invitation and plan action
  constants and the two roles in `builtins.go` (Azure analogues named).
  Contributor's NotActions gain node write and delete, every
  `serendip/nodes/*/action`, `serendip/nodes/agent/*` (so a person
  can't speak as a machine) and plan write, delete and actions; it
  still reads them and writes invitations, as the plan has it. Beyond
  the plan, in `CheckAssign`: Node Agent only to a node, at its own Node
  (same ID), and a node holds no other role (contract-guardian and
  go-reviewer findings). An AI agent may hold Node Onboarding (Azure:
  service principals onboard machines); joins still wait for a person.
  `TestNodeRoles`; built-in count 11. contract-guardian PASS.

**M1 go-review (2026-12-07), over T003–T006:** 18 findings.
- **Fixed:**
  - In T006: 1, 2 and 18.
  - In one review-fix commit:
    - 3: required operation parameters.
    - 4: plan steps name their Node, or none for cluster-wide actions.
    - 6: `ValidateNodeReport`, which bounds the counts and lengths in an
      agent's report.
    - 7: plain backup paths. The address must be one a machine can be
      reached on. The server's host must be a name or such an address.
    - 5: a platform package counts only healthy machines.
    - 10: PlanDown says when no member would be left.
    - 11: CheckEndState refuses an ID that is both joined and pending,
      and its doc says why it doesn't judge health.
    - 12, 13: addresses in IPv6 form compare as IPv4, and the message
      says when the agent didn't check from an address.
    - 14: Recommend's doc says to ask again after each decision.
    - 15: a cordoned worker isn't promoted.
    - 16, 17: idioms.
- **Carried:**
  - 6: the endpoints call `ValidateNodeReport`. In T010's Verify.
  - 8: a claimed operation times out. In T018's Verify.
  - 9: adopt's settings come from an allowlist. In T014's Verify.
- **Left as is:**
  - 10's second half: PlanDown doesn't call CheckEndState. Demoting a
    member only lowers an even count to an odd one and adds no member.
  - 5's capacity part: workloads count machines, not free capacity. The
    doc says so, and no Environment can be `ha` in v1.

## M2: Store and approvals

### T007: Store: kinds, credentials, migration

- **Do:** register the new kinds' stores; migration for
  `node_credentials` (hash, node ID, issued, revoked) and indexes for
  operations by node and phase; `IssueNodeCredential`,
  `ResolveNodeCredential`, `RevokeNodeCredential`.
- **Files:** `core/store/sqlite/` (migration, `nodecreds.go`), tests.
- **Verify:** `go test ./core/store/...`: a credential resolves until
  revoked and never after; only the hash is stored (the test reads the
  table); the migration applies to a copy of the L480's store shape
  (the spec-030 test fixture) without loss.
- **Done as (2026-12-07):** migration `0014_nodes.sql`:
  `node_credentials` (hash, node, issued, revoked; a partial unique index
  allows one live credential per node) and
  `idx_node_operations_node_phase`. `nodecreds.go`: `IssueNodeCredential`
  (and `…In` a transaction, for T011's redeem), `ResolveNodeCredential`
  (no cache; refuses unknown, malformed, revoked, or a deleted Node's),
  `RevokeNodeCredential` (and `…In`). Issuing revokes the node's old
  credential. Issue and revoke are audited as `NodeCredential` under the
  Node's ID, with times only. `nodes.go`: `NewNodeStores` (invitations
  keyed by `codeHash` through `resource.JoinInvitationKey`, so redeem
  finds a code by index and two can't share one) and `NodeOperationsFor`
  (oldest first, `INDEXED BY`; the test pins the plan). RP-177: operations
  and revoked credentials are kept for ever, for now.
  - Verified: `go test ./core/store/...` and `./core/...` pass. The
    fixture test (`migration0014_test.go`) builds a spec-030 store
    (hardware-only Node, assignment, principal, cost hours, snapshot,
    delivery), takes 0014 out, re-applies it: every row of every table is
    unchanged. Also run once on a real copy of the L480's store (SQLite
    backup API, read-only; copy deleted from the node): schema 13 → 14,
    12 tables and 5,701 rows unchanged.
  - contract-guardian: PASS, four low findings or nits.
    - Fixed: 1. A Rejected or Removed Node's credential is refused even
      if nobody revoked it (tested).
    - Carried: 3. An invitation with no `codeHash` has no unique key.
      In T011's Verify.
    - Left as is: 2. A Node row deleted directly keeps its credential
      row live. It resolves to nothing (the join on the Node), and a
      Node is removed through its phases, which revoke. 4. `INDEXED BY`
      errors without 0014: deliberate, fail-closed.

### T008: Approvals: executors by verb

- **Do:** the approval reconciler runs an executor per verb (decision
  5); `delete` unchanged; `join`/`drain`/`remove` write the Node's spec
  (or phase), `apply` the plan's phase; "Verified" when the target
  reaches its end phase. The `remove` request is refused (409) for the
  primary and for unacknowledged local volumes (via an injected check).
  An expired `join` sets the Node `Rejected`.
- **Files:** `core/reconcile/approval.go`, `approval_test.go`.
- **Verify:** `go test ./core/reconcile/...`: each verb's execution
  writes only desired state; a re-run is a no-op; `delete` tests still
  pass unchanged; the 409 cases (criterion 20, unit).
- **Done as (2026-12-07):** `core/reconcile/approval_nodes.go` (and
  hooks in `approval.go`): `WithNodeVerbs(NodeVerbs)` turns the node
  verbs on; without it they fail (`NotExecuted`), as before. Each
  executor reads its target, then writes it and the approval's move to
  `Executed` (reason `DesiredStateWritten`) in one transaction, the
  target's write carrying the approval as its decision. `join`: phase
  `Requested` → `Joining`, with the role and address; `drain`:
  `spec.drain`; `remove`: `spec.remove` (from Joined, Draining,
  Removing or Failed); `apply`: plan `Proposed` → `Approved`. A Node's
  version moves with each heartbeat, so its phase and spec are checked
  instead; a plan's version is compared with the one reviewed.
  `CheckRemove` (for T011's 409 too) refuses the primary, an
  unacknowledged local volume (named), and any remove without a volume
  reader (fail closed). Verified: `Reached`, or `NotReached` and
  settled (failed, superseded, gone), else `Waiting`, checked every
  30 s. An expired join rejects its Node in the same transaction. Added
  `resource.NodeConditionDrained`. Not wired into `serendipd` yet: T019.
  - Verified: `go test ./core/...` passes; 12 new tests (each verb,
    re-runs write nothing, refusals, a volume read error retried, expiry,
    fail-closed). The `delete` tests are unchanged and pass.
  - contract-guardian: FAIL on one bug, then fixed.
    - Fixed: 1. A remove of a Failed Node settled at once as not reached
      (Failed now ends only a join or a drain; tested). 2. A `Drained`
      left from an earlier drain verified a new one (it must be set at
      or after execution; tested). 5. The expired join's Node write
      records the approval as its decision.
    - Carried: 4. The volume check runs before the transaction, so T021
      re-checks before removing. 6. T019 wires `WithNodeVerbs` before a
      join approval can exist.
    - Left as is: 3. A join isn't bound to a Node version: a Node is
      created per redemption, and `Rejected` never goes back to
      `Requested`, so an old approval can't join a different machine.
      7. No Node phase transition table exists. The executors write
      only `Requested` → `Joining` and `Requested` → `Rejected`.

## M3: API

### T009: Node credential, middleware and the gate

- **Do:** `snode_` tokens in `AuthMiddleware`; `nodeGate` (decision 3);
  the Node Agent assignment written with the credential.
- **Files:** `api/middleware.go`, `api/nodegate.go`, `api/authz.go`,
  tests.
- **Verify:** `go test ./api/...`: a node token reaches only its own
  `/v1/agent/nodes/{id}/…` (403 for another Node's, for `/v1/nodes`,
  for anything else); revoked → 401 on the next request (criterion
  23, unit); the route table test passes with the new routes.
- **Done as (2026-12-07):** `api/nodegate.go`. The middleware resolves an
  `snode_` token after the API keys, on every request
  (`ResolveNodeCredential`, then the Node for its name): a `node`
  principal, audited as `node:<name>` with the Node's ID as subject;
  unknown or revoked → the generic 401, a store error → 503; a node
  token never reaches the identity provider. `nodeGate` wraps every
  route outside `runGate`: a node only on its own Node's six
  `/v1/agent/nodes/{id}/…` routes, 403 elsewhere (the catch-all and
  `/v1/session` included), a refused mutation audited. Their rules
  (`agentRouteRules`, actions under `serendip/nodes/agent/`, decided at
  the Node) are in the route table and registered with a 501
  placeholder until T010 writes the handlers; the catalogue excludes
  them from the CLI and MCP. `issueNodeAgent` writes the Node Agent
  assignment (the node, at its own Node) and the credential in the
  caller's transaction, for T010's redemption.
  - **Beyond the plan:** the agent routes refuse everyone but a node,
    an Owner at `/` included (its `*` covers `serendip/nodes/agent/*`),
    so a person can't speak as a machine.
  - Verified: `go test ./api/...` passes; 5 new tests (own routes
    through, another Node's and non-agent routes 403, Owner refused on
    agent routes, revoked/unknown/empty token 401, the policy alone
    refuses another Node), `TestEveryRouteHasARule` and the catalogue
    parity tests pass with the new routes. `./cmd/...` and
    `./core/policy/...` pass.

### T010: The agent channel

- **Do:** `--agent-listen` and `--agent-binaries` in `serendipd`; the
  listener serving only `/agent/install.sh`, `/agent/download/{arch}`,
  `POST /agent/join`, `/agent/join/status` and `/v1/agent/*`
  (decision 6); redemption (single use, expiry, revoked, rate limit,
  audit); heartbeat, report, operations, claim (with the in-memory
  token hand-off, decision 7), progress, result; the healthz instance
  ID.
- **Files:** `api/agent_channel.go`, `api/agent_tokens.go`,
  `cmd/serendipd/main.go`, `wiring.go`, tests.
- **Verify:** `go test ./api/... ./cmd/serendipd/...`: heartbeats and
  reports pass `resource.ValidateNodeReport` (M1 go-review finding 6); a
  used, expired
  and revoked code each get the generic 401 on the wire and their own
  reason via status and audit (criterion 2, unit); the 127.0.0.1
  listener doesn't serve `/agent/*` and the agent listener doesn't
  serve the console or other `/v1` routes; a join token is in a claim
  answer once and in no store row, log line or audit row (test greps
  them); a second redemption of a code fails.
- **Done as (2026-12-07):** `api/agent_channel.go`: `AgentChannel` /
  `WithAgentChannel` give `serendipd` the listener's handler: `/agent/*`
  and `/v1/agent/*` only, audited on interface `agent`; the console's
  listener 404s both (no shell either). `POST /agent/join` redeems in one
  transaction (invitation by `codeHash` through the unique key,
  `GetByKeyIn`; name check `NodeNameTakenIn`; Node `Requested` with report
  and hardware; `issueNodeAgent`; invitation `Used`); refused codes get
  one 401, their reason in the audit row and `POST /agent/join/status`;
  10 a minute per address. Heartbeat, report, operations (Pending and
  Claimed), claim, progress (latest 50), result (idempotent when
  repeated). `api/agent_tokens.go`: join tokens in memory, keyed by the
  joining Node and the join type, 30 min, handed over in the claim once
  (a claim is refused 409 until held; dropped for a Node that can't
  join; a result quoting its token is refused). `/healthz` answers the
  instance ID (`sqlite.InstanceID`, migration `0015_instance.sql`).
  `/agent/install.sh` is 501 until T016. `core/reconcile.NodeHeartbeats`
  keeps every heartbeat; the Node is written on change or every 5 min
  (RP-178). `resource.NodeHardware`, `ValidateNodeHardware`,
  `ValidNodeName`, `InvitationCodeHash`.
  - **Beyond the plan** (confirmed by the user "for now", 2026-12-07):
    environment variables `SERENDIP_AGENT_ADDR` and
    `SERENDIP_AGENT_BINARIES` instead of flags (serendipd reads only the
    environment); bound at startup, shut down first. The console's
    listener doesn't serve `/v1/agent/*` either. Node names follow the
    cluster's node-name rule; a live name is 409 without spending the
    code.
  - Reviews: contract-guardian PASS (findings 2, 3, 5 fixed; 1 carried
    to T018; 4 is RP-179). go-reviewer's 15: fixed 2, 3, 4, 7, 8, 9, 10,
    11, 13, 15 and the concurrent-redeem test (6: transactions are
    serialized on one connection, so the check holds); 1, 5, 14 are
    RP-179; agent-side halves carried to T013 and T021; 12's string
    check stays (the early bind now names a clash at startup). RP-170
    written.
  - Verified: `go test ./api/... ./cmd/... ./core/...` pass; 14 new
    tests in `agent_channel_internal_test.go` (redemption, the four
    refusals with one wire answer and their own reasons, rate limit,
    both listeners' routes, the instance ID, downloads, heartbeat
    validation and persistence, reports, the operation lifecycle, the
    join token once and in no table column or log line, idempotent and
    echo-checked results), store/resource/reconcile tests;
    `check-imports.sh` clean.

### T011: Node, invitation, plan and availability routes

- **Do:** `POST /v1/joininvitations` (code once), `…/revoke`;
  `POST /v1/nodes/{id}/cordon|uncordon|revokeCredential`; generic reads
  for nodes, invitations and plans, server-written fields refused on
  write; `GET /v1/availability`; approval requests with the new verbs,
  their previews (blast radius: pods to evict, volumes, the member count
  after).
- **Files:** `api/node_handler.go`, `api/availability_handler.go`,
  `api/authz.go`, `api/approval_handler.go`, tests.
- **Verify:** `go test ./api/...`: Owner-only writes (Contributor 403);
  Node Onboarding as criterion 24; cordon audited without an approval
  (criterion 18, unit); a `drain` asked by an agent waits for a person,
  by an Owner is decided by policy (criterion 19, unit); `deleteactions_test`
  and the route-table test pass; no answer about an invitation carries
  its `codeHash` (T003 review finding 2); an invitation is never
  stored without a `codeHash` (T007 review finding 3).
- **Done as (2026-12-08):**
  - `api/node_handler.go`:
    - Nodes: generic reads; POST and PUT through `nodeServerFields`. A
      client never sets the spec. An update with no spec keeps the
      stored one, which is edge-1's enrolment. Status beyond the
      hardware is kept, and the hardware too once the Node has a phase.
      A Node that joined keeps its name.
    - DELETE only for a Node with no phase, or one Rejected or Removed
      (409 otherwise).
    - `cordon`/`uncordon`: joined Nodes only, no approval, audited as a
      store write, retried when a heartbeat's write intervenes.
    - `revokeCredential`.
  - Invitations: create (`sjoin_` plus 32 random bytes, answered once,
    default one hour); list and get through a view with no `codeHash`
    (expired shown once past its time); `revoke`.
  - Plans: reads only.
  - `api/availability_handler.go`: `GET /v1/availability` over the
    joined Nodes. The layers the cluster's view didn't give are named in
    `unknown`.
  - `api/approval_nodes.go`: `POST /v1/approvals` for
    join/drain/remove/apply checks the target's phase (409), runs
    `reconcile.CheckRemove` (409), and writes `status.preview`: pods,
    volumes, the consequence, the control-plane members and fault
    tolerance after, the plan's steps, and what was `unknown`.
    Approvals are named `<verb> <Kind>/<name>`.
  - `api/authz.go`: each verb's action is checked at the target, both
    when it's asked and when it's decided. Invitations and plans are in
    `resourcePaths`, without generic updates or deletes. Node and
    invitation creates are decided at `/`.
  - **Beyond the plan:**
    - `api.NodeCluster` (`WithNodeCluster`): optional funcs for local
      volumes, pods, platform services and workload counts, which
      T015/T019 fill. Until then a remove is refused, as
      `CheckRemove` has it.
    - `core/policy`: `ActionNodeJoin`, `ActionJoinInvitationRevoke` and
      `ActionAvailabilityRead`. An agent's join, drain, remove or apply
      is `NeedsApproval`, like its deletes, and `revokeCredential` is
      person-only (review finding 1).
    - `core/resource.ApprovalPreview`.
    - `sqlite.Store.SetKeyRequired`, set on invitations.
    - The catalogue gained `Verbs` per kind and the node operations
      (`nodes cordon|uncordon|revoke-credential`, `node invite
      create|list|get|revoke`, `plan list|get`, `availability`), so
      the parity tests pass, and `docs/cli-and-mcp.md` lists them.
      **T012 still has to do:**
      - settle `nodes` vs `node` as the CLI group;
      - the drain/remove/approve-join/reject-join/apply shortcuts;
      - the invite command line;
      - the verbs in `approvals_request`.
  - Reviews: contract-guardian PASS.
    - Fixed: 1. Revoking a credential is a person's.
      3. A remove's preview names `controlPlane` unknown when the
      Node isn't in the joined inventory. 6. A Node with an agent keeps
      its hardware.
    - Left as is:
      - 2. The create's audit row holds the invitation's `codeHash`.
        It's the hash of 256 random bits, and no route reads audit
        diffs. An audit-read route must strip it.
      - 4. A Node's phase can change between the delete's check and
        the delete. The executor fails on a gone Node, and a join
        approval names the Node's ID.
      - 5, 7: nits, as intended.
  - Verified: `go test ./api/... ./core/... ./cmd/... ./agent/...`
    pass; `go vet`; `check-imports.sh` clean. New tests:
    - `api/node_handler_test.go`:
      - Owner-only writes (Contributor, Reader, Onboarding and a
        Project Contributor get 403);
      - cordon audited twice with no Approval (criterion 18);
      - server fields refused;
      - delete only once out;
      - Onboarding creates, reads and revokes, and nothing else
        (criterion 24);
      - no answer carries the code or its hash;
      - an Owner's drain decided by policy, an agent's waiting for a
        person, approved by an Owner (criterion 19);
      - the 409s and the previews;
      - availability per layer.
    - `TestNodeVerbsNeedAPersonForAgents`.
    - `TestNodeStores_InvitationCodeIsUnique` (no hash on create or
      update: refused).

### T012 [A]: CLI and MCP through the catalogue

- **Do:** catalogue entries for every route in T011 (decision 16): the
  CLI commands, the MCP read tools, approval requests; `serendip node
  invite create` prints the one-line command; no MCP tool returns an
  invitation code.
- **Files:** `api/catalog/operations.go`, `cmd/serendip/commands.go`,
  tests.
- **Verify:** `go test ./api/catalog/... ./cmd/serendip/...`, including
  `catalog_parity_test` (criterion 26, unit).
- **Done as (2026-12-08):**
  - The CLI group is `node`, as the plan names it (like `node invite`,
    `plan` and `cost expense`): `node list|get|create|update|delete`,
    `cordon`, `uncordon`, `revoke-credential`.
  - Approval shortcuts, CLI-only, each a `POST /v1/approvals`: `node
    drain <id>`, `node remove <id> [--acknowledgeVolumes …]`, `node
    approve-join <id> --role --address`, `plan apply <id>`. A new
    `catalog.Param.Positional` takes a body field by position, like a
    path parameter.
  - `approvals_request` (CLI and MCP) gains `verb` (delete, drain,
    remove, apply; a join isn't an assistant's to choose) and
    `acknowledgeVolumes`.
  - `node invite create` takes `--name --role --note --expiresAt`
    instead of a JSON document. The API's answer gains `command`
    (`curl -fsSL http://<agent addr>/agent/install.sh | sudo sh -s --
    <code>`, from the new `api.AgentChannel.Addr`) or `commandNote` when
    the channel is off or listens on every address. The CLI prints the
    command; T016's script takes the code as its first argument.
  - **Beyond the plan:**
    - `POST /v1/nodes/{id}/rejectJoin` (`node reject-join <id>
      [--comment]`). Nothing could turn a join request down before
      T019 makes join approvals, and a Requested Node without one never
      expires. It moves the Node to `Rejected` and rejects its pending
      join approvals in the same transaction, with the decision recorded.
      A Rejected Node answers unchanged; any other phase is 409.
    - Its action, `serendip/nodes/rejectJoin/action`, is under Owner's
      node-actions wildcard and person-only: deciding a join, either
      way, is a person's. Off MCP, like the other node actions.
  - Reviews: contract-guardian PASS, three low findings.
    - Fixed: 1. The command's code in shell history, added to RP-170.
      3. The reference doc names the `node` group throughout.
    - Left as is: 2. A decision landing between `rejectJoin`'s read and
      its write: the store's version check makes it a conflict, retried.
  - Verified: `go test ./api/... ./core/... ./cmd/... ./agent/...` pass;
    `go vet`; `check-imports.sh` clean. New tests:
    - `api`: `TestNodes_RejectJoin` (Owner only, an agent refused,
      the pending join approval rejected with the comment, 409 on a
      joined Node, idempotent, a join refused afterwards);
      `TestInvitations_JoinCommand` (an address, every address, off).
    - `api/catalog`: request bodies of each shortcut, `verb`, and a
      join refused by `approvals_request`.
    - `cmd/serendip`: `TestNodeCommands` (the printed command, drain,
      approve-join, reject-join, `--help` naming `<id>`),
      `TestNodeToolsOnMCP` (no MCP tool creates an invitation or is a
      node shortcut), and parse cases.
    - `core/policy`: rejectJoin denied through an assistant, allowed
      to the Owner; Contributor refused.

## M4: The agent

### T013: Resident mode and the client

- **Do:** `serendip-agent run`: the state directory, the credential
  file (0600), heartbeat every 30 s, operation polling (10 s busy, 30 s
  idle), one operation at a time, progress and result, stop on 401;
  crash recovery by verification (decision 8). `join`: redeem an
  invitation (from the install script), show why a code was refused.
  `agent/CLAUDE.md`: the consent rule in `run` mode.
- **Files:** `agent/run/`, `agent/client/client.go`,
  `cmd/serendip-agent/main.go`, `agent/CLAUDE.md`, tests.
- **Verify:** `go test ./agent/...` against an `httptest` control plane:
  heartbeats sent; an operation claimed, run (fake), reported; a 401
  stops the loop; an operation claimed before a crash is verified, not
  re-run. `CGO_ENABLED=0 go build` for linux/amd64 and linux/arm64,
  binary < 30 MB. From T010's go-review: a Claimed join operation
  without its token (the claim answer was lost) is reported Failed,
  never run (RP-179); a heartbeat carries a report only when it changed,
  so an idle heartbeat writes nothing (RP-178); a 409 on a repeated
  result is read as "already recorded"; no progress line, result or
  error ever quotes a token.

- **Done as (2026-12-08):**
  - `agent/client/agent.go`: `client.Agent`, the agent channel's client
    (`Join`, `JoinStatus` by the code's hash, `Heartbeat`, `SendReport`,
    `Operations`, `Claim`, `Progress`, `Finish`), with its own wire
    types; 401 is `ErrUnauthorized`, 409 a `ConflictError` (the
    redemption's is `ErrNameInUse`), other answers a `StatusError`. No
    request body is ever in an error.
  - `agent/run/`: `State` in `/var/lib/serendip-agent` (`node.json` and
    `credential`, 0600 in a 0700 directory, written through a rename);
    `Run`, the loop: the report (and hardware) at start, a heartbeat
    every 30 s carrying the report only when it changed (free disk
    rounded to 1 GiB, so an idle heartbeat writes nothing, RP-178);
    operations polled every 10 s while any is listed, 30 s otherwise,
    one at a time, oldest first; a claim's 409 (token not held yet) moves
    on to the next. A Claimed operation found in the list is verified
    (`Executor.Verify`), never run: `ErrNotDone` reports it Failed, and a
    join without its token says the token was lost (RP-179). `Session`
    blanks every secret (`Secret`) in progress, results and errors, keeps
    them on one line within the server's 1024-byte bound, and spaces
    progress 1 s apart. `Ops` is the executor by type; T014/T015 fill it
    (empty until then: every operation fails "can't run").
    `Machine.Report` reads cheap local facts only.
  - `cmd/serendip-agent`: `join <code> --server <url> [--name]` (the
    code first, as the install script passes it; joined already → a
    message, exit 0; a refused code → why, from `/agent/join/status`);
    `run` (exit 3 on revocation); `version` (`-X main.version`).
  - `agent/CLAUDE.md`: the consent rule in `run` mode (the executed
    Approval is the consent; fixed operation types only), the state
    files, verification after a crash, no secrets out, exit 3.
  - Review: go-reviewer's 15.
    - Fixed: 1 (text clipped to 1000 bytes on a character boundary; a
      refused result is replaced by a short Failed one, then left), 2
      (an unmeasured machine sends a heartbeat, not a zero hardware
      report; measuring has a 1 min limit), 3 (three 401s in a row, not
      one), 4 (a stop gives the running operation 60 s; a revocation
      cuts it at once), 6 (result retries end after 10 min), 7 (progress
      spaced 1 s), 8 (secrets under 8 characters ignored; encoded forms
      are the operation's to mark), 11 (401 wrapped with the call;
      bodies drained), 13 (`Load` checks the server URL; the directory
      synced after a rename), 14, 15 (rune-safe truncation).
    - Left as is: 5 (a join verified done after a crash succeeds: it
      ran before the crash, plan decision 8; never run again, pinned by
      a test), 9 and 10 (as intended), 12 (RP-170). 3, 4, 6 and 8 are
      RP-180.
  - Verified: `go test -race ./agent/... ./cmd/serendip-agent/` pass, and
    `./cmd/... ./api/...`; `go vet`; `check-imports.sh` clean.
    `CGO_ENABLED=0` builds for linux/amd64 (9.8 MB) and linux/arm64
    (9.1 MB), not stripped. Tests against an `httptest` control plane:
    heartbeats (report only on change; none without hardware), an
    operation claimed, run, reported; a failure on one line; 401s stop
    the loop (also mid-operation, with no result), one 401 doesn't; a
    Claimed operation verified, not re-run; a Claimed join without its
    token Failed, never run; a join verified done succeeds; no token in
    any request body but the hand-over, nor in the log; a 409 on the
    result not retried; a 503 retried; a not-ready claim doesn't block
    the next; unknown types fail; a stop lets the operation finish, or
    leaves it Claimed past the grace; long text clipped; a refused
    result replaced. State files and modes; the machine report; `join`
    (state saved, idempotent, each refusal's reason without the code,
    argument checks); the client's answers.

### T014: Operations: adopt, join token, worker, leave

- **Do:** `adopt` (report the cluster settings, decision 10, and the
  local `serendipd` instance ID), `issueJoinToken`, `joinWorker`
  (version-pinned install, `--node-ip`, verify Ready and no server
  token on disk), `leave` (the right uninstall script plus Cilium's
  leftovers), each behind the command-runner seam.
- **Files:** `agent/ops/*.go`, `agent/bootstrap/` (shared install
  pieces), tests.
- **Verify:** `go test ./agent/...`: each operation's commands and
  environment against a fake runner (golden lists), idempotent re-runs,
  the settings parser against sample `ExecStart`/`config.yaml` files
  from T001; `adopt`'s `settings` result is built from an allowlist of
  setting names, so a token or other secret flag never reaches it (M1
  go-review finding 9). From T013: each operation is a `run.Ops` entry
  with a `Verify` that checks without repeating the work (`ErrNotDone`
  when it isn't done), and marks every token it reads or makes with
  `Session.Secret` (T015 likewise).

- **Done as (2026-12-08):**
  - `agent/ops/`: `Host` (root, the `Runner` seam, the install script,
    host name, local instance) and `Ops(h)`, the four `run.Ops` entries.
    `ExecRunner`: no shell; the agent's own `K3S_*`/`INSTALL_K3S_*`
    variables dropped; `WaitDelay` 10 s; stdout capped at 8 MB; a
    failure's stderr tail with the command's `Secrets` blanked before the
    cut, on a line or character boundary.
    - `adopt`: the version (`k3s --version`); on a server, the datastore
      (`embedded`/`replicated` by `server/db/etcd`) and `settings` (one
      line, `name=value` sorted). Read-only, so `Verify` runs it again.
      The settings come through an allowlist only (U5's CIDRs, DNS,
      domain, `disable` and every `disable-*`, `flannel-backend`,
      `secrets-encryption`, plus `cni=cilium` from the agent's
      HelmChart): config.yaml, then config.yaml.d, then `ExecStart`, a
      later source replacing and `+` appending; the CIDRs keep their
      order (dual-stack); a switch that's off counts as unset; a drop-in
      that replaces `ExecStart` fails `adopt`.
    - `issueJoinToken`: `k3s token create --ttl 30m --description
      serendip-<forNode>` on a server only; the token and its parts
      marked secret, handed over in `Outcome.JoinToken` only. `Verify`:
      `ErrNotDone` (a lost token can't be handed over; it expires).
    - `joinWorker`: refuses an empty token before anything runs; refuses
      on a machine with a server or incomplete install; an existing
      worker that checks out isn't installed again. Install:
      `INSTALL_K3S_VERSION`, `K3S_URL`, `K3S_TOKEN`, `INSTALL_K3S_EXEC=agent
      --node-ip=<address>` piped into `sh -s -`. Check (and `Verify`): no
      server token file, joined to this `server` (`K3S_URL` in the
      installer's env file), `k3s-agent` active, the version as asked,
      the Node Ready through the kubelet's kubeconfig; waits up to 5 min.
      Results `clusterVersion`, `clusterName`.
    - `leave`: refuses where `serendipd` answers or its unit exists, and
      when the install isn't the role asked; runs K3s's matching
      uninstaller, then clears Cilium's CNI files, links (a veth pair's
      second end, gone with the first, isn't an error; an LXC host's own
      `lxcbr0` is left) and iptables chains (an `iptables-restore
      --noflush -w` delta: the jumps deleted, the chains flushed and
      deleted). Result `leftovers` (`none`, or what a reboot clears).
      Re-run: only what's left. `Verify`: done when K3s is gone.
  - `agent/bootstrap`: `InstallScript` (bounded, shared with `Install`),
    `UninstallScriptPath`/`AgentUninstallScriptPath`.
  - `agent/run`: `Machine.Instance`/`LocalInstance` put the local
    `serendipd`'s instance ID (`/healthz`, 1 s, no proxy, no keep-alive)
    in the report's `controlPlaneInstance`, the adopt path's primary
    mark (decision 9): there's no adopt result key for it, and the join's
    first report needs it anyway. `NewSession` for operations outside
    the loop. `serendip-agent run` wires `ops.Ops(ops.NewHost())`.
  - **For T015:** `joinServer`'s params (`version`, `server`, `address`)
    have no place for the settings it must match (decision 10): T015
    adds one (a core change, contract-guardian), reusing `Settings`.
  - Review: go-reviewer's 17.
    - Fixed: 1 (the veth pair), 2 (the second guard), 3 (scrub before
      the cut), 4 (the worker's cluster checked), 5, 6, 7 (the settings
      merge, switches off, drop-ins), 8 (`WaitDelay`, capped output), 9
      (the `--noflush` delta; "not installed" told from other errors), 10
      (`lxc` + hex only), 11 (leftovers say what wasn't checked, and
      iptables remnants), 12 (no keep-alive), 13 (env filtered), 14
      (block scalars, `token+`), 15, 16 (a comment), 17 (the tests below).
    - Left as is: none. 2, 5, 7 and 9's accepted parts are RP-181.
  - Verified: `go test -race ./agent/... ./cmd/serendip-agent/` pass;
    `go vet`; `check-imports.sh` clean; `CGO_ENABLED=0` builds for
    linux/amd64 (10.0 MB) and linux/arm64 (9.3 MB). Golden command lists
    against a fake runner for each operation (the worker's install
    environment, the token command, the uninstallers, link deletes,
    the iptables delta); re-runs (a joined worker not reinstalled; a
    second leave clears nothing); verifications (done, not done, a lost
    token, another cluster's worker, no token in the session); refusals
    (empty token, a server joining as a worker, bad params, the
    control plane's machine by answer and by unit, a role mismatch, a
    missing uninstaller; failures of the uninstaller, a link delete,
    `iptables-save`, `iptables-restore`); no token part in progress,
    errors or a cut stderr; the settings parser on T001's unit, a unit
    with `--token`/`--datastore-endpoint`/`--agent-token` and other
    secrets, config files with a token, block scalars and `token+`
    (none reaches the settings), dual-stack lists, switches off, a
    drop-in. A mutation check: without the veth tolerance, `TestLeave`
    fails.

### T015: Operations: server join, backup, conversion, etcd

- **Do:** `readServerToken`, `joinServer`, `backupDatastore`,
  `convertDatastore`, `restartK3s`, each with its check; the heartbeat's
  local etcd read (active peers, has leader, from
  `http://127.0.0.1:2381/metrics`) on control-plane nodes; joins refuse
  an empty token (plan Amendment 1: no etcd operations).
- **Files:** `agent/ops/*.go`, `agent/run/`, tests.
- **Verify:** `go test ./agent/...`: commands and files against a fake
  runner and a temp root; the conversion refuses to run without a
  backup from the same plan; an empty token is refused before anything
  runs; the metrics read against T001's sample output.

- **Done as (2026-12-08):**
  - `core/resource`: `joinServer` takes an optional `settings` param
    (decision 10): `name=value` pairs, one blank between, each name
    once, values without blanks or quotes, ≤ 1000 characters. Which
    names count is the agent's allowlist. A cluster with no settings
    omits the param (an empty value is refused).
  - `agent/ops` (all nine `run.Ops` types now; the core type is
    `restartCluster`, not `restartK3s`):
    - `readServerToken`: reads `server/token` on a server only; the
      token and its parts (`K10…::server:<secret>`, `server:<secret>`,
      the secret) marked secret, handed over in `Outcome.JoinToken`
      only. `Verify`: `ErrNotDone`, the step asks again.
    - `joinServer`: refuses an empty token before anything runs; the
      settings parsed through the allowlist (`cni` isn't a flag) and
      passed as flags in `INSTALL_K3S_EXEC=server --node-ip=… …`; a
      worker or incomplete install refused (the plan has it leave
      first); a server not joined to this `server` refused; a running
      member of this cluster that doesn't check out refused, a stopped
      one installed again. Check (and `Verify`): `K3S_URL` in
      `k3s.service.env`, active, the version, the replicated datastore
      and **no `state.db`** (T001's empty-token cluster), the settings
      equal the cluster's, a leader and ≥ 1 other active peer, the Node
      Ready. The cluster's side is T019's.
    - `backupDatastore`: a server on SQLite only; refuses without the
      database's size + 256 MiB free; removes manifest-less leftovers;
      `systemctl stop k3s`, copy `state.db{,-wal,-shm}` (0600, synced,
      SHA-256), always start again (on an uncancelled context);
      manifest (operation, plan, files) written last. Re-run and
      `Verify` find the operation's backup; `Verify` starts a K3s left
      stopped. Results `backup`, `bytes`.
    - `convertDatastore`: refuses, before anything is written or run,
      without a plan, outside `/var/lib/serendip-agent/backups/`, with
      another plan's backup, or a backup missing a file, of another
      size or another hash; writes
      `config.yaml.d/50-serendip-cluster-init.yaml`, restarts, checks
      the etcd directory, active, a leader, Ready. A failure says
      nothing was undone and where the backup is. `Verify` checks only.
    - `restartCluster`: the machine's unit, then active and Ready.
      `Verify`: always `ErrNotDone` (a restart can't be told after the
      fact; asked again).
    - `Host.Membership`: on a server with the etcd directory, etcd's
      `127.0.0.1:2381/metrics` (2 s, no proxy, no keep-alive, 4 MB cap):
      active peers = `etcd_network_active_peers` series at ≥ 1, leader =
      `etcd_server_has_leader`; nil otherwise. Wired as the heartbeat's
      `Membership` in `serendip-agent run`.
    - Refactors: `nodeReady` and `joinedServer(envFile)` shared with
      the worker; `run.FreeBytes` exported.
  - Reviews: contract-guardian PASS (notes: an empty `settings` is
    refused, so it's omitted; the param stays optional). go-reviewer's
    10: fixed 1 (start on an uncancelled context; the stop failure's
    start joined into the error), 2 (hashes checked on the conversion;
    exactly `state.db`), 3 (free space before the stop; leftovers
    removed), 4 (restart never verified done), 5 (the read error
    wrapped), 6 (the reason in progress; a running member not
    reinstalled), 7 (the partial conversion named; directory synced), 9
    (a prefix check before parsing; a 4 KB buffer). 8 is RP-182; left
    as is: 10 (etcd's labels hold no `}`).
  - Verified: `go test -race ./agent/... ./cmd/serendip-agent/` pass, and
    `./core/... ./api/... ./cmd/...`; `go vet`; `gofmt`;
    `check-imports.sh` clean; `CGO_ENABLED=0` builds for linux/amd64
    (10.1 MB) and linux/arm64 (9.4 MB). Against a fake runner and a temp
    root: the server install's command line (golden) and the checks
    after it; re-runs (no second install, backup or restart); refusals
    with no command run (empty token, a setting off the list, a worker,
    a first server, another cluster's server, every bad backup); the
    empty-token cluster (Ready on SQLite) fails; no leader, no peer,
    metrics down, settings differing all fail; the backup's commands,
    files, manifest, a failed stop or copy starting K3s again, a
    cancelled one too, no space, leftovers; the conversion's drop-in
    (not a setting a member must match), its failure naming the backup;
    no token part in progress or a scrubbed line. The metrics read
    against `testdata/etcd-metrics.txt`: rebuilt from etcd's series
    names, as T001 didn't keep the page (RP-182). A mutation check:
    without the same-plan check, `TestConvertDatastoreRefusals` fails.

### T016 [A]: The install script and the unit

- **Do:** the `install.sh` template (detect arch, download, check
  SHA-256, install the unit, run `join` with the code); the systemd
  unit. The code is the script's first argument (`sh -s -- <code>`, the
  command T012's invitation answer prints).
- **Files:** `agent/install/install.sh.tmpl`, `serendip-agent.service`,
  `api/agent_channel.go` (rendering), tests.
- **Verify:** `go test ./api/...` renders it with the address and
  hashes; `bash -n` and `shellcheck` on the rendered script; a wrong
  hash stops it (test with a fake download). From T013: the unit has
  `RestartPreventExitStatus=3` (`run.ExitRevoked`, a revoked credential)
  and `TimeoutStopSec` above `run.StopGrace` (60 s, RP-180), and the script runs `serendip-agent join <code> --server <addr>`
  before it enables the unit.
- **Done as (2026-12-08):** `agent/install`: `install.sh.tmpl` and
  `serendip-agent.service` embedded, `Render` (the server must match
  http(s)://host[:port] with a port 1–65535, hashes 64 lowercase hex or
  empty). `GET /agent/install.sh` renders it with the channel's address
  when that names a host, else the request's `Host`, and each served
  binary's SHA-256 (cached by size and time, empty for one not served:
  the script stops on that architecture). The script: everything in
  `main`, called last (a cut-off download runs nothing); root, Linux,
  systemd as init (`systemctl show-environment`); arch; curl or wget;
  checksum (a mismatch installs nothing); `install`; `join <code>
  --server`; then the unit, `enable`, `restart` (a re-run takes the new
  binary; `join` says it joined already). Children get `</dev/null`, so
  none can eat the piped script. The unit: `Restart=always`,
  `RestartPreventExitStatus=3`, `KillMode=mixed` (SIGTERM to the agent
  only), `TimeoutStopSec=90`.
  - Reviews: go-reviewer's 11, no injection path found. Fixed 1 (stdin),
    2 (`main`), 3 (trap: `EXIT`, and `exit 1` on INT/TERM), 5 (a code
    starting with `-` refused; codes start `sjoin_`), 6 (the configured
    address first), 7 (early returns), 8 (the cache keys on the open
    file's stat), 9 (tests for every-address and empty addresses), 10
    (systemd as init checked; a re-run's join already passes), and its
    table cases (port range, zone, newline, `_`). 4 and 11 added to
    RP-170 (sudo's log; the hashes ride the same plain HTTP). Left as
    is: 6's proxy scheme (no TLS proxy before spec 034), 8's lock held
    while hashing (once per new binary).
  - Verified: `go test ./api/... ./agent/... ./cmd/serendip-agent/`;
    `go vet`; `check-imports.sh` clean. `TestInstallScript_Rendered…`
    (address rules, hashes, a replaced binary, a bad `Host` never in the
    script). `agent/install`: render and refusals; the unit's
    `RestartPreventExitStatus=3` and `TimeoutStopSec` > `StopGrace`
    against `agent/run`'s constants; the script under `sh` with stub
    commands: a wrong hash installs nothing and runs no `systemctl`; the
    right one installs and a failed join enables no unit; no code
    refused; `sh -n`. On Ubuntu's `dash` (WSL): the same tests
    (linux/amd64 build), `dash -n`, a cut-off script runs nothing;
    `shellcheck -s sh` (koalaman/shellcheck:stable) clean;
    `systemd-analyze verify` on the unit clean.

## M5: Provider and reconcilers

### T017: The Compute provider

- **Do:** `NodeCluster` interface in `core/reconcile`;
  `providers/compute/kubernetes` implementing it (decision 15);
  registered as Compute's default.
- **Files:** `core/reconcile/nodecluster.go`,
  `providers/compute/kubernetes/*.go`, `cmd/serendipd/wiring.go`,
  tests.
- **Verify:** `go test ./providers/compute/... ./core/...` against the
  fake API server: nodes read, cordon patch, evictions (PDB 429
  retried, DaemonSets skipped), node delete, local volumes by node
  affinity; `check-imports.sh` passes; deleting the package keeps
  `go build ./core/... ./api/...` working (constitution 2).

- **Done as (2026-12-08):** `core/reconcile/nodecluster.go`: the
  `NodeCluster` interface, `ClusterNode`, `PodRef` with its reasons,
  `VolumeRef`, `Snapshot` (`Missing`, `Counts`), `WorkloadPlacement`,
  `ErrNotInCluster`. `providers/compute/kubernetes` implements it over
  `providers/kubernetes`'s client (VERSIONS.md); `serendipd` registers
  it as `compute` at once (`newCompute`; it installs nothing) and keeps
  it in `kubeWiring.compute` for T018–T021. `platformPackages` (namespace
  → packages) replaces the cost sampler's list, which it now derives,
  sorted. `openchoreo.ManagedLabel` exported; `OwnerReference` gained
  `Controller`. RP-183; build-vs-adopt row.
  - Beyond the plan's sketch: `Evict`'s list is `acknowledged`; roles
    are `ControlPlane`/`DatastoreMember`; placements are per workload,
    with their packages. **`acknowledgeVolumes` now names volumes (PVs),
    not claims** (contract review finding 1: claim names repeat across
    namespaces); the catalogue's and `ApprovalAction`'s wording says so.
  - Reviews: contract-guardian PASS with fixes; go-reviewer 14 items.
    Fixed: acknowledgement by volume; Ready pods only in placements;
    uncontrolled pods stay (`Unmanaged`); a pod asked to leave is still
    reported (`Terminating`), so an empty answer means drained; an error
    keeps what the pass saw; 429 pods retried as one batch (10 s a pass
    at most); `time.NewTimer`; ReplicaSet → Deployment only by the hash
    suffix and the controlling owner; sorted answers; sorted cost
    namespaces; packages as a list; ephemeral volumes' claims;
    `Missing` on the whole reference; addresses IPs only;
    `strings.CutPrefix`; `newCompute` returns the struct. Carried: the
    mutations from reconcile paths, audited (T018, T021); the label's
    reach (T020); per-workload `ServiceView` (T023); `api.NodeCluster`
    wiring (T019). Left as is: no readiness entry for `compute` (nothing
    to set up; the API server's reach shows in every other capability),
    and a 404 on the eviction read as "gone" (policy/v1 is on every
    supported version).
  - Verified: `go test ./providers/... ./core/... ./api/... ./cmd/...
    ./mcp/...` pass; fake API server cases: nodes read (roles, Ready,
    addresses), cordon patch body and 404 → `ErrNotInCluster`, node
    delete (404 fine), evictions (201 still reported, PDB 429 retried
    then reported, 404 gone, 500 refused, DaemonSet/static/finished
    skipped, uncontrolled kept, a cancelled wait keeps what it saw),
    local volumes by affinity (hostname label, multiple terms, unbound,
    another namespace's same-named claim), snapshot and `Missing`,
    placements (not-Ready, hash-less ReplicaSet, shared namespace);
    `check-imports.sh` clean; with `providers/compute` moved away, `go
    build ./core/... ./api/...` passes (constitution 2).

### T018: The Node reconciler: health, cordon, events

- **Do:** decision 13: Kubernetes mapping, `Healthy` and
  `AgentConnected`, `SettingsDrift`, events, schedulable → cordon,
  requeue every 30 s for joined nodes.
- **Files:** `core/reconcile/node.go`, tests.
- **Verify:** `go test ./core/reconcile/...` with a fake clock and
  cluster: unhealthy after 90 s without heartbeat or after NotReady,
  recovered without action (criteria 14, 15, unit); no store write
  when nothing changed; one event per change; a `Claimed` operation
  whose agent stops reporting fails after a stated timeout, with the
  reason (M1 go-review finding 8); health reads the later of the
  stored `lastHeartbeat` and `reconcile.NodeHeartbeats` (shared with
  the agent channel in `serendipd`), and a fresh process waits a grace
  period before calling a Node unhealthy (RP-178, from T010); the
  cordon (`NodeCluster.SetSchedulable`) is called only from the
  reconcile path, under the engine's audit identity (T017 contract
  review finding 4).

- **Done as (2026-12-08):** `core/reconcile/node.go`: `NodeReconciler`
  (registered in `serendipd` by `registerNodes`, over
  `kubeWiring.compute`; it shares `NodeHeartbeats` with the agent
  channel). The engine's 30 s resync brings each Node back.
  - **Cluster view:** the machine is found by `status.clusterName`, or,
    before that is set, by the one machine with `spec.address` (two
    sharing it: none is guessed). It sets `clusterName`/`clusterUid`,
    `ready`, `clusterVersion` and `membership.member` (false once the
    machine is gone; the agent's peers are kept).
  - **Health:** `AgentConnected` (heartbeat within 90 s, the later of
    the stored and in-memory times), `Healthy` (that and Ready;
    `NotInCluster`, `NotReady`, `HeartbeatMissing`). A 90 s grace after
    a restart, as RP-178 asked. `Joining` maps the machine without
    judging it; a `Failed` Node is judged only once it has a cluster
    name.
  - **Events:** `NodeUnhealthy`/`NodeRecovered` are logged once per
    change. The audited record is the condition's transition. There is
    no activity feed yet (RP-184).
  - **Cordon:** wanted unschedulable while `spec.schedulable` is false or
    `drain`/`remove` is set. `SetSchedulable` is called only here, then
    recorded in a new `Schedulable` condition
    (`resource.NodeConditionSchedulable`; Unknown when the machine is
    gone).
  - **SettingsDrift:** the version against the primary's; for a
    control-plane member, the settings each one's latest `adopt`
    reported. False on the primary (`Reference`); Unknown without a
    reference.
  - **Stuck operations:** a `Claimed` operation fails after 10 min with
    no progress or heartbeat, or 1 h without progress
    (`ClaimedOperationLimit`, go-review 3), counted from the process
    start after a restart. The reason is in `status.error`. The move
    goes through `NodeOperationTransition` (contract review 1).
  - **Writes:** only on drift. A write that loses to a heartbeat
    re-reads the Node and applies the pass again (3 tries, then a
    requeue), reading the cluster once. A cordon already made isn't
    repeated (go-review 1, 2).
  - RP-184.
  - **Reviews:**
    - contract-guardian: PASS. Fixed 1. 2 (cordon before the record)
      and 3 (events logged, not published) are in RP-184. 4 was already
      tested.
    - go-reviewer, 10 items. Fixed 1, 2, 3, 6 (a False Healthy stays
      False while the cluster is unreadable, so recovery is reported
      once), 7 and the test gaps in 10.
    - Left as is: 4 (the Node's phase belongs to T019/T021; the doc
      says so); 5 (a zero `RequeueAfter` takes the engine's backoff);
      8 (reads per pass: RP-184, measured in T024/T027); 9
      (`newCompute` never returns nil).
  - Verified: `go test ./core/reconcile/...` passes, including 16
    `TestNodeReconciler*` cases with a fake clock and cluster:
    - unhealthy at 90 s + 1 s without a heartbeat, and at once on
      NotReady or when the cluster doesn't list the machine;
    - recovered with no action (criteria 14 and 15, unit);
    - one event each way, including through an unreadable cluster;
    - no write on an unchanged pass;
    - the restart grace;
    - cordon, drain and uncordon, each called once as
      `system:reconciler`, and a failed cordon;
    - a lost write race;
    - Claimed timeouts (10 min silent, 1 h hung, after a restart);
    - drift by version and by settings.

    `go test ./core/... ./api/... ./cmd/... ./providers/... ./mcp/...
    ./agent/...` passes, and `check-imports.sh` is clean. A grep shows
    `SetSchedulable` is called outside `providers/` only in
    `core/reconcile/node.go`.

### T019: Joining end to end

- **Do:** a redeemed invitation → Node `Requested` with compatibility
  and recommendation; a `join` approval → operations in order (adopt;
  or `issueJoinToken` then `joinWorker`) → `Joined`; reject or expiry →
  `Rejected`, credential revoked, nothing installed.
- **Files:** `core/reconcile/node.go`, `core/reconcile/nodejoin.go`,
  tests; an `api` integration test.
- **Verify:** `go test ./core/... ./api/...`: the whole flow with a fake
  agent and cluster (criteria 1, 4, 5 at unit level); the token in the
  claim answer only; `serendipd` wires `WithNodeVerbs` (T008 review
  finding 6) and `api.NodeCluster` from the Compute provider (T017):
  `LocalVolumes` by the Node's `kubernetesName`, answering
  `VolumeRef.Volume` names (what `acknowledgeVolumes` holds now).

- **Done as (2026-12-09):** `core/reconcile/nodejoin.go`, run in the
  Node reconciler's pass (`joinStep`, `WithJoin(NodeJoin)`).
  - **Requested:** compatibility (`topology.Compatibility`) and the
    recommendation (`topology.Recommend`), with the join address (one
    the agent found reaches the primary, on its subnet first). A
    machine already in the cluster (its address matches one cluster
    machine nobody else maps to) is adopted in the role the cluster
    gives it. When nothing blocks it, a Pending join Approval is filed
    for it, once. An incompatible machine is offered none, and neither
    is one before the primary is adopted. A rejected approval makes the
    Node `Rejected` (an expired one already did, T008).
  - **Joining:** adopt (one `adopt`; `Primary` when the reported
    instance ID is this `serendipd`'s, `Datastore` from the result), or
    worker (`issueJoinToken` on the primary for this Node, then
    `joinWorker` with the primary's version, `https://<primary>:6443`
    and the approved address). `Joined` only when the cluster lists the
    machine Ready in the role and version asked (Amendment 1), within
    10 min of the operation's success; otherwise, or on a failed
    operation, `Failed`, with its Pending operations (the primary's
    token one included) failed. A new `Joined` condition says where the
    join is. A lost token (restart, TTL) is asked for again, 3 times
    at most. Rechecked every 5 s while it runs (15 s while installing).
  - **Rejected:** the credential is revoked and the heartbeat forgotten
    (T021's `Forget` for removed Nodes is still to do).
  - **`CheckJoin`**, at request (`api/approval_nodes.go`) and execution:
    compatibility known and not blocking; a control-plane member only by
    adoption in its own role (a new one joins through a plan, T020).
    `JoinPreview` is shared by both.
  - **Wiring (`serendipd`):** `WithNodeVerbs` (T008 finding 6);
    `WithJoin` (instance ID, approvals by target, credential revocation,
    the minimum kernel 5.10, the cluster API's port, the channel's
    `JoinTokenHeld`); `api.WithNodeCluster{LocalVolumes}` from the
    Compute provider by the Node's cluster name, answering volume names
    (an error refuses the remove, never hides volumes). Pods, platform
    services and workload counts stay `unknown` (T023).
  - **Beyond the plan:** the server files the join approval (requested
    by `system:reconciler`, no principal, `requestDecision` naming the
    machine; `approvals.md` "Filed by the server"), not the agent.
    `NodeRecommendation` gains `address` and `adopt`. A token is held in
    memory only for a `Joining` Node, and one being claimed counts as
    held. RP-185.
  - **Carried to T020:** a Node moved to `Joining` by a plan step has no
    executed join approval; `joining` fails such a Node today, so T020
    must route plan joins around it.
  - **Reviews:**
    - contract-guardian: PASS. Fixed 1 (the approval named the node as
      its requester while the reconciler filed it: now the reconciler,
      documented), 2 (the API port moved out of `core` into the
      wiring), 4 (comment on expiry). 3 confirmed (operations carry
      `approvalId`). 5 left as is: an agent's error text is already in
      its operation's record, and the channel refuses a result quoting
      its token. 6, 7 pass.
    - go-reviewer, 11 items. Fixed 1 (the primary's Pending token
      operation failed with the join; tokens held only for a Joining
      Node), 2 (a claim in flight counts as held), 3 (a failed join
      leaves no primary), 4 (a requeue never hides an error), 6
      (comment: resync), 7 (no `targetVersion` on a join), 8 (slower
      recheck while installing), 9 (zero finish time), 11 (comment).
      5 checked: the executor writes the Node and the approval in one
      transaction. 10: the steady-state no-write is now tested while a
      join waits. Not added: a store-conflict injection test (each pass
      re-reads approvals and operations before creating; reviewed).
  - Verified: `go test ./core/... ./api/... ./cmd/... ./providers/...
    ./mcp/... ./agent/...` pass; `go vet`; `check-imports.sh` clean.
    New tests:
    - `core/reconcile/nodejoin_test.go`, through the real executor and
      reconciler with a fake agent and cluster:
      - the whole flow: the primary adopted, then a worker joined, with
        its operations in order and nothing before approval (criteria 1
        and 5, unit);
      - an incompatible machine offered no approval and refused when
        asked anyway (criterion 3);
      - rejection and expiry: `Rejected`, credential revoked, no
        operation (criterion 4);
      - a failed operation; lost tokens asked for again, then failure;
      - verification from the cluster (absent, not Ready, another
        version, another role);
      - waiting for the primary; failed adoptions; the primary's token
        operation failed with the join; `CheckJoin`'s table.
    - `api`: the token held until claimed and seen by `JoinTokenHeld`,
      held only for a joining Node, and the preview's 409s.
    - `cmd/serendipd`: `localVolumes` by cluster name answering volume
      names.
    - The token in the claim answer only: T010's
      `TestJoinToken_HandedOverOnceAndNeverStoredOrLogged`, still
      passing.

### T020: The planner and the plan runner

- **Do:** `TopologyReconciler` (propose, supersede) and the runner
  (decision 11): one step at a time, each checked, stop on failure with
  the state and restore pointer; the before/after object comparison.
- **Files:** `core/reconcile/topology.go`, tests.
- **Verify:** `go test ./core/reconcile/...`: the HA plan succeeds
  against fakes; a failure injected at each of the 7 steps stops there
  with its message (criterion 11, unit); a missing object after the
  conversion stops at step 4; a superseded plan can't be applied. On
  kind: `ManagedObjects` holds a Component's Deployment, claim and
  namespace (the platform's component label reaches them, or the
  label set grows; T017 contract review finding 7, RP-183).
- **Done as:**
  - **The planner** (`PlannerRef`, brought back by the resync with the
    unfinished plans): the inventory from the Nodes (joined ones, and
    compatible ones waiting to join, oldest first), a digest of it,
    `topology.Recommend`, one Proposed plan per machine whose
    recommendation needs one, step Node names turned into Node IDs. The
    waiting Node's recommendation carries the plan's ID. A Proposed or
    Approved plan from an older inventory is Superseded. Each plan's
    `apply` approval is filed by the planner (`system:reconciler`,
    Pending, the plan's version as `targetVersion`), like a join's.
    `PlanDown` isn't proposed yet: its demote step is T021's.
  - **The runner:** `start` supersedes a stale Approved plan, else
    Running at step 1 (a baseline first if there's no snapshot step).
    Each pass works on the current step and records its message; a pass
    with nothing new writes nothing. Steps: the snapshot (`baseline`),
    the backup (`backup` path recorded), the conversion (the cluster
    shows one Ready member; the primary's datastore `replicated`), the
    comparison, the control-plane join (the waiting Node taken to
    `Joining` with `planId`, `readServerToken` then `joinServer` with the
    cluster's settings, verified from the cluster: Ready, a member, the
    member count, the primary's peers), the promotion (cordon, drain,
    `leave`, delete the old record, then the join), the final check
    (members odd and matching, every machine Ready, Deployments as
    before). A failed step stops the plan `Failed` with its message, a
    `clusterState` (with the backup's path and the restore heading
    T025 writes), an `Applied=False` condition, and the Node it took
    handed back `Failed`. Nothing is undone.
  - **The Node reconciler** leaves a `Joining` Node with a `planId` to
    the plan.
  - **The snapshot, on kind:** a Component's Deployments carry the
    platform's component label; its namespace only the project label;
    claims may carry neither. The label set grows by the project label,
    and the Compute provider counts everything in a namespace it
    counts. RP-186.
  - **Reviews:**
    - contract-guardian: PASS. Fixed 2 (an `Applied` condition), 4
      (health and cordons out of the digest), 7 (the backup's message
      says the agent reports it), 9 (an expired apply is asked again; a
      rejected one isn't). 3: approving a superseded plan already fails
      as stale (tested); its Pending approval stays to expiry (RP-186).
      Left as is, with reasons in RP-186: 1 (evictions and the record's
      deletion are named in the step and the log, like the Node
      reconciler's cordon), 5 (the namespace-wide count; a false stop
      at step 4 is re-run), 6 (`Deployment` is the provider's kind
      string, not a product). 8: a zero requeue is the engine's
      backoff.
    - go-reviewer, 9 items. Fixed 1 (a pass after a lost plan write
      finds the member joined: done, tested), 2 (the Node handed back
      `Failed`, tested), 3 (errors timed from the first one), 4
      (operations no agent takes time out; Claimed ones are the Node
      reconciler's), 5 (as contract 4), 6 (a failed plan isn't
      proposed again, tested), 7 (no primary in a promotion), 8 (the
      promotion's `clusterState`). 9 needs nothing: conflicts requeue.
  - Verified: `go test ./core/... ./api/... ./cmd/... ./providers/...
    ./mcp/... ./agent/...` pass; `go vet`; `check-imports.sh` clean.
    `core/reconcile/topology_test.go`, through the real approval
    executor and Node reconciler with a fake agent and cluster: the HA
    plan proposed (steps, approval, no second write) and run to three
    members; a failure at each of the 7 steps (criterion 11, unit),
    step 4 by a missing object; superseded plans (Proposed by the
    planner, then approval fails as stale; Approved by the runner);
    no plan with two machines; a lost write after the join. On kind
    (`serendip-t018`): `ManagedObjects` held a Component's 2
    Deployments, its namespace and an unlabelled claim made in it.

### T021: Drain, remove, demote

- **Do:** decision 12 on the reconciler side: drain with eviction and
  its timeout report; remove (member removal, Kubernetes delete,
  `leave`, revoke, `Removed`); `PlanDown`'s demote.
- **Files:** `core/reconcile/node.go`, `nodeleave.go`, tests.
- **Verify:** `go test ./core/reconcile/...`: the order of calls for a
  worker and for a control-plane member; a pod that won't leave is
  named; removal leaves the record `Removed` with its credential
  revoked (criterion 22, unit); `CheckRemove` runs again before the
  drain starts (T008 review finding 4); a removal that fails is
  recorded on the Node, so its approval stops waiting; a removed or
  rejected Node is dropped from `reconcile.NodeHeartbeats` (`Forget`,
  T010 reviews); `Evict` and `DeleteNode` are called only from the
  reconcile path, under the engine's audit identity, with passes
  repeated until none is left or 10 minutes pass (T017, RP-183).
- **Done as (2026-12-11):** `core/reconcile/nodeleave.go`.
  - **Drain** (the Node reconciler): `Joined` → `Draining`, cordoned,
    one eviction pass every 10 s (with the approval's acknowledged
    volumes), for up to 10 minutes; then `Joined` again and still
    cordoned (`spec.schedulable` false: uncordon is the person's), with
    `Drained` True, or False `PodsRemain` naming up to five pods (or the
    cluster's refusal).
  - **Remove:** `CheckRemove` again when it starts (refused →
    `Removed=False RemoveRefused`, nothing touched); `Removing`; drained
    unless the cluster shows it not Ready; then, for a worker, `leave`
    and its cluster record deleted; for a control-plane member, its
    record deleted first (its datastore member goes, U3), the members
    shown at most the other control-plane Nodes, then `leave` and the
    record again if listed; then the credential revoked, heartbeats
    `Forget`ed, `Removed`, `Removed=True`. A silent agent's `leave` is
    skipped and the condition says to uninstall by hand. Stopped in the
    drain: `Joined`, cordoned; later: `Failed`. Either way
    `Removed=False RemoveFailed`, and pending operations are failed. A
    whole removal has 30 minutes. A `Removed` Node is settled like a
    `Rejected` one (revoke and `Forget`, no write).
  - **Approvals:** a drain settles on `PodsRemain`, a remove on
    `RemoveRefused`/`RemoveFailed`, only when recorded since it
    executed; a drain asked while one runs fails as stale.
  - **The runner:** `demote` (drain, record and member deleted, `leave`
    as a member, `issueJoinToken` → `joinWorker`, checked as a worker
    from the cluster's side) and `remove` (hands the Node to its
    removal, with the plan's apply approval as the authority and no
    volumes acknowledged). `planDrain` is shared with the promotion and
    `tokenThenJoin` with the control-plane join. The planner proposes
    `PlanDown` when the count is even, no machine waits to make it odd,
    and nothing is changing (a plan running, a Node joining or being
    removed, a `Failed` Node the cluster knows).
  - `serendipd` passes `LocalVolumes` to the Node reconciler too.
  - **Beyond the plan:** a worker uninstalls before its record is
    deleted (deleted first, its kubelet registers it again); a
    control-plane member keeps the plan's order. RP-187.
  - **Reviews:**
    - contract-guardian: PASS. Fixed 1 (no credential revoker refuses
      the removal up front) and 2 (one member count, `membersBut`).
      Left as is: 3 (a restart restarts the bound: RP-187), 4 (an
      agent's state is unknown only for the 90 s start grace, not 30
      minutes), 5 (the reconciler clears the request fields by design,
      as T020's promotion sets `spec.schedulable`), 6 (cluster-side
      calls are named in the log and conditions, as RP-186).
    - go-reviewer, 12 items. Fixed 1 (a drain with failing evictions
      ends at 10 minutes; "never cordoned" worded apart), 2 (both
      drain bounds from the later of the start and the process start),
      3 (the member wait is an upper bound, counting joining, failed and
      removing members), 4 (a skipped `leave` stays skipped; a default
      for other phases), 5 (reads failing before a removal starts refuse
      it after 5 minutes), 6 (a second drain while one runs fails as
      stale), 7 (one eviction call per pass, kept across a write retry),
      9 (one operations read in `demote`), 10 (the transition-time rule
      commented at `restartCondition`), 11 (a plan's removal takes no
      acknowledged volumes), 12 (tests below). 8 needs nothing:
      operations are read before they're created.
  - Verified: `go test ./core/... ./api/... ./cmd/... ./providers/...
    ./mcp/... ./agent/...` pass; `go vet`; `check-imports.sh` clean.
    `core/reconcile/nodeleave_test.go` (12 tests, through the real
    approval executor, Node reconciler and plan runner with a fake
    agent and cluster): a drain to its end and to its timeout; failing
    evictions; a second drain; a worker removed in order (evict, `leave`,
    record, revoke, `Forget`, no write after); `CheckRemove` again
    before the drain, then with the volume acknowledged; a failed
    uninstall; a dead machine; the drain timing out inside a removal,
    with a restart not counted; a skipped uninstall kept; an old refusal
    not settling a new approval; a member removed (record before
    `leave`), then `PlanDown` proposed and run to one member; a plan's
    remove step. Evictions and deletions are made as the engine.

### T022 [P]: `nodeHealth` alert condition

- **Do:** the evaluator reads the Node store for `nodeHealth`
  conditions (one Node or any, for a duration).
- **Files:** `core/reconcile/alerts.go`, `core/resource/alerting.go`,
  tests; the rule form's condition in the console (with T024).
- **Verify:** `go test ./core/reconcile/...`: fires after the duration,
  resolves on recovery, works with observability off.
- **Done as (2026-12-11):** `nodeHealth` rules are evaluated in the
  evaluator's tick, in process (no query, no worker), from one Node list
  a tick, read only when a node rule is due. They keep running with the
  observability package removed; its removal resolves only the rules
  that read it.
  - **What it watches:** the named Node, or with none every Node in the
    cluster (`Joined` or `Draining`), one Alert each. The value is the
    whole minutes `Healthy` has been False (0 while True); it fires at
    `forMinutes` (`>=`, not `>`), resolves `clear` on recovery, and
    `nodeGone` when the Node is removed or leaving. Unknown (or not set
    yet) is `NoData` and never resolves a firing Alert (contract review).
    Nothing to watch: `NodeGone` (no record, `Removing`, `Removed`,
    `Rejected`) or `NotJoined` (`Requested`, `Joining`, `Failed`, or no
    Node at all). No Node store: `ConditionRefused`.
  - **Beyond the plan:** an Alert carries `spec.nodeId` (no Component or
    Environment) under the fingerprint `rule|node/<id>|`, checked by
    `ValidateAlert`. An Incident's copy carries it too. A notification's
    detail reads "Node n1: Unhealthy for 3 min (alerts after 3 min)",
    then "Node n1: Healthy again after 4 min".
  - The console's `nodeId` types and the `nodeGone` words went in now.
    The rule form is T024's.
  - Tests: `alerts_nodes_test.go` (6), `TestValidateNodeAlert`.
  - contract-guardian: PASS; its four non-blocking items fixed (Unknown
    as no data, a Node gone from the store named by its ID, a stats
    comment, the doc's wrap).

### T023 [P]: Availability and Environments

- **Do:** `GET /v1/availability` from `core/topology.Availability` and
  the provider; Environments' `availability` set with its reason.
- **Files:** `core/reconcile/node.go` (or `availability.go`),
  `api/availability_handler.go`, tests.
- **Verify:** `go test ./core/... ./api/...`: the report for 1, 2 and 3
  nodes from fakes; every Environment `single-instance` with the reason;
  platform services from `PlatformWorkloads`, one `ServiceView` per
  workload (never merged per package, RP-183).
- **Done as (2026-12-11):** `GET /v1/availability` now reads the
  cluster through the Compute provider; every Environment's availability
  is set by a new Environment reconciler.
  - **Platform services:** `api.NodeCluster.PlatformWorkloads` (was
    `PlatformServices`) from `PlatformWorkloads`; `reconcile.ServiceViews`
    makes one `ServiceView` per workload (a new `Workload` field; details
    read "identity (identity/web): 2 instances on box-1, box-2", the
    summary counts workloads), each machine named by its joined Node
    (cluster name mapped; a cluster name that is another Node's name is
    marked "(not a Node)").
  - **Workloads:** `ComponentWorkloads` on the Compute provider (outside
    `reconcile.NodeCluster`, asserted at compile time in `serendipd`):
    Components per namespace, from Deployment and StatefulSet templates,
    tied when a claim is bound to a volume pinned to one machine (exact
    claim shapes), one replica when a workload asks for one. Counts
    that can't be read set `ComponentsUnknown`: never ha (it could read
    ha before).
  - **Environments:** `EnvironmentReconciler` (`core/reconcile/
    availability.go`) sets `status.availability` `single-instance` and
    a `HighlyAvailable` condition (False, `SerendipSingleInstance`,
    naming the primary) from the Node store alone, writing only on a
    change. `topology.EnvironmentAvailability` never answers ha.
    Environments' status is now the server's (`WithServerStatus`).
  - **A drain preview's pods:** `PodsOn` on the Compute provider (read
    only, `Evict`'s filter shared as `drainable`), wired as
    `api.NodeCluster.Pods` by the Node's cluster name; a joined Node
    whose cluster name isn't recorded is unknown, not "none"
    (contract-guardian's note, second pass: PASS).
  - `AvailabilityNodes` moved from `api` to `core/reconcile`.
    RP-188.
  - **Reviews:**
    - contract-guardian: PASS. Fixed 1 (a cluster name another Node
      has). 2 (a primary change shows at the next resync) and 3 (what
      the counts don't read) in RP-188; 4 (a provider without the counts
      is unknown) by design, plus the compile-time check; 5 this record.
    - go-reviewer, 10 items. Fixed 1 (blocker: `setCondition` replaced
      the stored condition in place, so a changed message was never
      written; a test moves the primary and failed before the fix), 2
      (errors wrapped), 3 (exact claim shapes; StatefulSet scaled to zero
      tied), 7 (compile-time check), 8 (platform read error test), 9
      (only joined Nodes' cluster names). 4, 5 and 6 in RP-188 (an
      autoscaler's over-count, unread pins, no cache). 10: the
      direct `EnvironmentAvailability` test and zero-Node case exist.
  - Verified: `go test ./core/... ./api/... ./cmd/... ./providers/...
    ./mcp/... ./agent/...` pass; `go vet`; `check-imports.sh` clean.
    Tests: `TestEnvironmentReconciler_SingleInstanceWithReason` (1, 2, 3
    Nodes, no write when unchanged, primary moved), `TestServiceViews_
    NamesByNode`, `TestPlatformServices_PerWorkload`, `TestWorkloads_
    UnknownNeverHA`, `TestEnvironmentAvailability`,
    `TestAvailability_FromTheCluster`, `TestEnvironments_Availability
    IsTheServers`, `TestComponentWorkloads`, `TestPodsOn`,
    `TestNodeClusterView_PodsByClusterName`.

## M6: Console

### T024: Nodes, join requests, invitations, plans, availability

- **Do:** decision 16's console screens; the alert rule form's
  `nodeHealth`.
- **Files:** `ui/src/screens/Nodes.tsx` (and parts),
  `ui/src/components/Availability.tsx`, `ui/src/screens/Alerts.tsx`,
  tests.
- **Verify:** `npm test` and `npm run build` in `ui/` pass; tests for
  approving a join as a worker, approving a plan, refusing removal of
  the primary, the invitation's command shown once.
- **Done as (2026-12-11):** `ui/src/screens/Nodes.tsx` (`/nodes`,
  `/nodes/{id}`, `/nodes/plans/{id}`; "Nodes" in the rail after
  Platform), `ui/src/lib/nodes.ts`, `LayerAvailability` in
  `ui/src/components/Availability.tsx`; node verbs in `Approvals.tsx`;
  the `nodeHealth` rule in `Alerts.tsx`.
  - **Join requests:** each Requested Node with its hardware, report,
    compatibility (a blocking finding disables approving, with its
    words) and recommendation. Choices: adopt in the cluster's role;
    otherwise "Approve as worker", plus "Approve the plan" when the
    recommendation names one. A new control-plane member is never
    offered outside a plan. Approving **decides the approval the
    server filed** (`POST /v1/approvals/{id}/approve`, found by
    `?phase=Pending&targetKind=`) when it asks for the same role and
    address, or the plan's own apply approval; otherwise it sends the
    CLI's request (`POST /v1/approvals`, verb join or apply). The
    buttons wait for those lists, so an early click can't file a
    duplicate. Reject sends `rejectJoin` with an optional comment.
  - **A Node's page:** cordon and uncordon (direct), drain and remove
    (approval requests, with a reason; remove takes the volumes whose
    loss is acknowledged); remove is disabled for the primary with the
    reason. A 409 shows the server's own refusal (`ActionConfirm`'s new
    `refusals`), not the stale-edit message.
  - **Invitations:** create (name, 1–24 hours, note; validated before
    sending, `ActionConfirm`'s new `disabled`), the command (or the
    code with `commandNote`) shown once with Copy, held only in that
    component's state; revoke an active one.
  - **Plans:** a list, and a plan's steps with each one's state,
    times and message, polled every 3 s; a failed plan shows the step it
    stopped at, `clusterState`, the backup's path and "Restore after a
    failed datastore conversion" (T025's heading); "Approve the plan"
    while Proposed.
  - **Availability:** each layer's level, tolerance, summary and
    details; an `unknown` layer reads "Not read", and "Highly available"
    appears only when the server says ha. Read on open, on "Read again"
    and every 10 min at most (no server cache, RP-188).
  - **Approvals:** "Join node n3 as worker", "Drain node …", "Remove
    node …", "Apply topology plan …"; deciding is checked against the
    verb's action at `/`; a "What it does" section shows the preview
    (consequence, members after and their tolerance, pods, volumes,
    steps, what couldn't be read) instead of a blast radius.
  - **Alerts:** a "Node health" section on the Alerts page lists
    `nodeHealth` rules and creates one with no owner and no Environment
    (any joined Node, or one), "Unhealthy for, minutes"; conditions
    name the Node; an Alert's "Where" names its Node; `NodeGone` and
    `NotJoined` have words.
  - **Beyond the plan:** the top banner and the Overview count only
    machines in the cluster (`isMember`), not requests or removed
    records; the many-nodes sentence points at Nodes instead of "doesn't
    verify high availability yet". The Platform page shows each
    Environment's `HighlyAvailable` reason.
  - **Verified:** `corepack pnpm typecheck`, `test` (305, 23 new in
    `screens/nodes.test.tsx` and `lib/nodes.test.ts`: approving a join
    as a worker by deciding the filed approval, and by a request when
    none matches; approving a plan from a join request and from its
    page; removal of the primary refused with the reason; a remove's
    acknowledged volumes and a 409's reason; the invitation's command
    shown once, then gone; a blocked join; a Reader offered nothing; a
    failed plan's state; the node rule form) and `build` pass. The
    bundle is 171.8 of 176 KiB, +8.8 KiB (RP-189). Not run live: T026
    and T027 use these screens on real machines.

## M7: Docs and live runs

### T025 [A]: ADR and docs

- **Do:** ADR 0029; `bootstrap-agent.md`, `deployment-profiles.md`
  (what's implemented, flows), `operations.md` (join, leave, ports,
  conversion restore under the heading "Restore after a failed datastore
  conversion", which a failed plan's `clusterState` names (T020), losing
  the primary), `authorization.md`,
  `approvals.md`, `resource-model.md`, `risk-register.md` (RP-170 on),
  `build-vs-adopt.md`.
- **Files:** those docs.
- **Verify:** criterion 29: no doc claims a `profiles/` directory that
  doesn't exist (`grep`); docs-keeper review finds no mismatch with the
  code.
- **Done as (2026-12-11):** ADR 0029 (enrolment, the node credential,
  approvals' verbs, the agent channel, the resident agent, tokens in
  memory, joins checked from the cluster's side, the planner and HA
  plan, the Compute provider, availability per layer).
  - `deployment-profiles.md`: the table corrected (small-3 built by spec
    031; standard-5 partly, no directory); what small-3 doesn't add;
    joining, the planner, the HA plan's steps, availability per layer.
  - `bootstrap-agent.md`: responsibilities' status, the real enrolment
    flow, "Spec 031: the resident agent", spec 004's breadcrumb and the
    audit gap resolved for operations.
  - `operations.md`, "Nodes (spec 031)": the agent channel and ports,
    adopting, joining, the HA plan, "Restore after a failed datastore
    conversion", finishing a promotion or demotion by hand, leaving,
    uninstalling by hand after a silent agent, health and alerts, losing
    the primary. The restore isn't run live yet (T026).
  - `authorization.md`: the `node` principal, Node Agent and Node
    Onboarding, Contributor's NotActions, a "Nodes (spec 031)" route
    table. `approvals.md`: the verbs, their fields, the preview, the
    route checks. `resource-model.md`: Node, JoinInvitation,
    NodeOperation, TopologyPlan.
  - `risk-register.md`: RP-171 to RP-176 written (the plan's, never
    added; 173 and 176 Open until T027), index rows RP-170 to RP-189.
    `build-vs-adopt.md`: 3 built, 1 adopted, 6 rejected rows.
    `profiles/README.md` says standard-5 has no directory;
    `profiles/small-3/README.md` names `SERENDIP_AGENT_ADDR`.
  - **docs-keeper:** 7 findings. Fixed 1 (`approvals.md` still said
    "the only verb is `delete`"; its route table), 3 (the rate limit is
    the two `/agent/join` routes only), 4 (an Owner's own join or apply
    request is decided at once; the server-filed ones wait), 5 (a
    backup directory is `<time>-<operation>`). 2: Contributor can make
    and revoke invitations, as the plan's NotActions left it (a join
    still waits for an Owner), now said in `authorization.md` and the
    ADR. 6 and 7 needed nothing (the restore's paths match; the etcd
    move is now guarded for a conversion that never started).
  - Verified: criterion 29's `grep` finds no `profiles/` directory
    claimed but `edge-1/` and `small-3/` (`profiles/installer` in the
    constitution is a phrase); docs-keeper's mismatches fixed.

### T026: Live run on Google Cloud

- **Do:** deploy with T002's scripts; bootstrap `node-1` and run
  `serendipd` there with `--agent-listen`; adopt it; join `node-2` as a
  worker; ask with `node-3`, approve the HA plan; power off a
  control-plane VM and back on; remove both nodes back to one.
- **You:** sign up for the trial and run `quota.sh` and `deploy.sh`
  (or let me, once `gcloud` is signed in).
- **Files:** `verification.md`.
- **Verify:** criteria 1–26 checked live, each with its evidence in
  `verification.md`; `teardown.sh` leaves nothing billable (`gcloud
  compute instances list`, `disks list` empty).
- **Done as (2026-12-12):** two sessions on `asia-southeast1-a` (1
  e2-standard-2, 2 e2-medium). Criteria 1–11, 14, 15, 17–23, 25 PASS
  live; 16 and 26 PASS for API and CLI, their console and MCP parts
  moved to T028 (the user); 12, 13, 24 unit-only. Thirteen findings
  (F1–F13 in `verification.md`), fixed live: `146e661`, `d0413f3`,
  `7447270`, `3c42ef2` (a revoked credential no longer blocks a new
  join), `445ed65` (no plan proposed while one runs; overtaken
  approvals settled), `58e7b7f` (a redemption's audit decision). F11
  (watches stale after the datastore conversion) carried to a plan
  amendment. `teardown.sh`: nothing left but the `default` network.

### T030: Refresh what ran through the conversion (Amendment 2)

- **Do:** the `refreshWatchers` plan action and HA-plan step after
  `compareObjects`; `NodeCluster.RefreshWatchers` and its Kubernetes
  implementation (system namespace first, a template annotation per
  conversion, `OnDelete` workloads by eviction, unmanaged pods named,
  a canary Service resolved through the cluster's DNS); the runner's
  step (`restartCluster` on every other joined machine first,
  `RefreshTimeout`, the cluster state on failure); the console's label;
  RP-192; `operations.md` and `deployment-profiles.md`.
- **Files:** `core/resource/topologyplan.go`, `core/topology/plan.go`,
  `core/reconcile/{nodecluster,topology}.go`,
  `providers/compute/kubernetes/refresh.go`, `ui/src/…`, docs.
- **Verify:** `go test ./core/... ./providers/compute/...` pass: the
  HA plan has 8 steps; the refresh restarts the system first, asks each
  workload once, evicts an `OnDelete` one's old pods, names an unmanaged
  pod, removes its canary; a failure at step 5 stops the plan with the
  by-hand note; DNS not resolving waits, then fails after
  `RefreshTimeout`; unreachable passes. Live in T028.
- **Done as (2026-12-12):** as described; `go test ./...`, `go vet`
  and the UI's type check and tests pass. contract-guardian PASS, eight
  notes: seven fixed (pod age from its creation time, the API's clock,
  not a worker's; a known name asked first, so only a DNS that can't be
  reached skips the check; the restarted workloads named in the step;
  an eviction's refusal shown; 3 DNS tries a pass, not 10; paused or
  partitioned workloads named, not waited for; the contract spelled
  out), one accepted: a stopped step isn't retried by a later plan
  (RP-192, by hand in `operations.md`). The agent's `restartCluster`
  already waits for the Node to be Ready.
  **Live on Google Cloud** (the same day, `verification.md` "T030"):
  the plan Succeeded with 8 steps; step 5 took 2 min 39 s (20
  workloads, one worker's K3s); afterwards a new Service resolved from
  the primary and both other machines, and a new volume was Bound. F14
  (Job pods named) fixed; F15 (Traefik's chart vs. the Gateway API
  CRDs) carried as a bug (#515).

### T027: Measurements

- **Do:** the agent's idle RSS/CPU on `node-1` and the L480;
  `serendipd` idle with 3 nodes against 1; K3s's memory with etcd
  against SQLite on the L480 (before and after its conversion in T028).
- **Files:** `profiles/small-3/bench/results/…`, `risk-register.md`.
- **Verify:** criteria 27 and 28: the numbers recorded, the agent
  under 50 MB.
- **Done as (2026-12-12):** read on the L480 and both VMs during T028
  (SQLite with a worker, etcd with three members) and once more with
  the L480 alone on a one-member etcd; spec 037's T009 is the SQLite
  one-machine baseline. Results in
  `profiles/small-3/bench/results/2026-12-12-l480/` (Google Cloud's
  `node-1` was gone; the VMs stand in for a second agent). Agent 11–14
  MiB, ~0.07% of a core (criterion 27 PASS); `serendipd` 38.7–43 MiB
  and 0.6% of a core with one node, 43.4 MiB and 1.0% with three;
  `k3s-server` 1.06–1.15 GiB on SQLite alone, 1.33 GiB on one etcd
  member, 1.84 GiB with three (criterion 28 PASS). RP-173 and RP-176
  Accepted with the numbers.

### T028: Final run on the L480

- **Do:** install `main`'s build plus this spec's on the L480 (backup
  first, as before); adopt it; join the new machines (or the fallback
  VMs); the HA plan; one machine off; if temporary, remove them back to
  the L480 alone.
- **You:** the `sudo` steps on the L480 and the new machines; be at
  home (same LAN).
- **Files:** `verification.md`, `docs/PROGRESS.md`.
- **Verify:** criteria 5, 10, 14, 16, 22 rechecked on the L480 with
  evidence (16 and 26's console and MCP parts too, moved from T026);
  T030's step on the L480 (checked on Google Cloud already): after the
  conversion, a new Service resolves and no pod from before it remains; the L480's workloads and platform services
  healthy at the end.
- **Done as (2026-12-12):** see `verification.md` "T028". Done
  live: criteria 5, 6, 8, 9, 10 (two plans), 14, 15, 16 (every stage,
  all four interfaces), 26's console and MCP parts, T030's step (a new
  Service resolved), a worker's removal. Fixes: `f3d2589`, `42e2312`,
  `f425e67`, `3bf7be8` (F1–F3, F5, F6). Measurements (T027), the L480:
  K3s server RSS 1.44 GiB on SQLite (2 nodes) → 1.84 GiB on etcd (3
  members), ~30% of a core idle; `serendipd` 41 MB (1 node) → 43.4 MB (3
  nodes), ~1% CPU; agents 11–14 MB on all three. Criteria 21 and 22
  PASS (2026-12-12 afternoon): vm1 removed (3 → 2 members), the
  planner's demotion of vm2 (failed through a power loss on the L480,
  F10), vm2 removed; the L480 alone, one etcd member, every workload
  healthy. F11 fixed (`4544d9e`), F10 fixed (`27aa602`, RP-196), F9
  fixed (`0f30c7d`, RP-197), F8 fixed (`bfa8d52`); F7 left to the Node
  pools spec (the user), its workaround in `operations.md`, RP-198
  (`0047834`). F9 and F10 unit-tested, not repeated live. The L480
  still runs `4899e81` (none of F7–F11's fixes) until the spec closes.

### T029: Close the spec

- **Do:** `verification.md` complete (every criterion PASS or a stated
  reason); epic #72 body rewritten; PR from `spec-031`.
- **Files:** `verification.md`, `docs/PROGRESS.md`.
- **Verify:** every task issue closed; `go test ./...`, `go vet ./...`
  and the UI tests pass on the branch.
- **Done as (2026-12-12):** `verification.md` "Summary (T029)": all 29
  criteria PASS, each with its unit tests or live run. #484–#511 closed;
  `go vet` and `go test ./...` pass (53 packages), UI 306 tests pass.
  Epic #72's body rewritten; the PR from `spec-031` merges before
  spec 037's. Done
