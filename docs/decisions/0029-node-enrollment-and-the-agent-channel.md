# ADR 0029: Nodes join through invitations, approvals and a resident agent

Status: Accepted
Date: 2026-12-11 (spec 031 T025; the plan approved 2026-12-07, with
Amendment 1 after the POC)

## Context

Spec 031 grows an install that started on one machine (`edge-1`) to
three and more, without a reinstall. Before it, `serendip-agent` could
discover hardware, `register` a Node and bootstrap a first K3s server,
but nothing joined a machine to a cluster: that meant hand-running K3s's
installer with a token copied off node 1, unchecked and unaudited.

The constraints:
- **The control plane never touches a host** (constitution 5, the
  safety hierarchy in `bootstrap-agent.md`). Host changes go through the
  agent, and only after an approval.
- **`serendipd` listens on 127.0.0.1** and the console must stay there.
  Agents on other machines still have to reach it.
- **Secrets never rest in Serendip's store.** K3s's join tokens are
  credentials; a worker must never hold one that can join a
  control-plane member (spec decision 7).
- **The first node's datastore is SQLite.** HA needs embedded etcd and
  three control-plane members; K3s documents an in-place conversion but
  not that it keeps the data.
- **No product names in `core/`** (constitution 1).
- **No new Go dependency.**

The references (spec 031 decisions): Azure Arc's onboarding script and
the Azure Connected Machine Onboarding role; the Connected Machine agent
(`azcmagent`), which pulls its work and holds a per-machine managed
identity; AKS system and user node pools; Azure Advisor recommendations
applied after a what-if.

The POC (T001, on Google Cloud, `specs/031-small-3-more-nodes/
verification.md`) settled the unknowns: the SQLite → etcd conversion
keeps every object with the same UIDs; deleting a server's Kubernetes
Node removes its etcd member; `k3s token create` joins workers only;
K3s's etcd serves no JSON gateway; reinstalling a worker as a server
joins in 23 s; pods keep serving while K3s is stopped.

## Decision

1. **Four kinds** (`resource-model.md`), all at `/`:
   - **`Node`**, extended: a spec the server writes (role, address,
     schedulable, remove) and a status (phase `Requested` → `Joining` →
     `Joined` → `Draining`/`Removing` → `Removed`, or `Rejected`,
     `Failed`; the agent's report, compatibility, recommendation, the
     Kubernetes node it maps to, heartbeat, conditions). A join request
     is a `Requested` Node, not a kind of its own.
   - **`JoinInvitation`**: a one-time code, expiring (1 h by default),
     revocable, stored as SHA-256 and shown once.
   - **`NodeOperation`**, owned by its Node: one typed host action
     (`adopt`, `issueJoinToken`, `readServerToken`, `joinWorker`,
     `joinServer`, `backupDatastore`, `convertDatastore`,
     `restartCluster`, `leave`) for one agent, from an executed
     Approval or a running plan.
   - **`TopologyPlan`**: ordered steps (each with why, risk and check),
     approved once, run one verified step at a time.
2. **A per-node credential under a narrow role.** Redeeming an
   invitation creates the Node and a `node` principal (`node:<name>`)
   with an `snode_` token, stored as SHA-256 (migration 0014), revocable,
   resolved on every request. The built-in **Node Agent** role, assigned
   only at its own Node, holds `serendip/nodes/agent/*`; a `nodeGate`
   also refuses a node caller every route but its own Node's six agent
   routes. People get **Node Onboarding** (invitations and node reads;
   Contributor and Owner can make invitations too, since a join still
   waits for an Owner); every other node write and action is Owner-only
   at `/` (Contributor's NotActions).
3. **Every join, plan apply, drain and removal is an Approval.**
   `ApprovalVerb` gains `join`, `drain`, `remove` and `apply`. Their
   executors only write desired state; the Node reconciler and the plan
   runner act on it. A join's and a plan's approvals are filed by the
   server (`system:reconciler`, no principal), so no policy allows them:
   a person decides, or an Owner asks for the same action themselves. Each carries a preview of what it would do.
4. **A second listener, off by default.** `SERENDIP_AGENT_ADDR` (e.g.
   `192.168.1.22:8089`) serves only the install script, the agent's
   binaries (from `SERENDIP_AGENT_BINARIES`, SHA-256 in the script),
   redemption (`POST /agent/join` and `/agent/join/status`, limited to
   10 a minute per address) and `/v1/agent/nodes/{id}/…` behind the same authentication
   and authorization as `/v1`. The console's listener serves none of it.
   Plain HTTP until spec 034 (RP-170). Since spec 034 it's TLS from the
   internal CA, the invitation's command pinning its key (ADR 0034; its
   plan, decision 9; RP-304, RP-305).
5. **A resident agent pulls its work.** `serendip-agent run`
   (`serendip-agent.service`, root) heartbeats every 30 s, polls every
   10 s while busy and 30 s idle, runs one operation at a time and
   reports progress and a result. Its consent to change the host is the
   executed Approval behind the operation; the manual subcommands keep
   `--confirm`. A fixed set of typed operations, never a shell command
   (RP-175). Three 401s in a row stop it.
6. **Join tokens pass through memory only.** The primary's agent makes a
   worker token (`issueJoinToken`, 30 min TTL) or reads the server token
   (`readServerToken`, only for an approved plan step); `serendipd` keeps
   it in memory and hands it to the joining agent in its claim answer,
   once. It's never in the store, a log or the audit.
7. **Joins are checked from the cluster's side** (Amendment 1). A join
   is `Joined` only when the cluster shows the new Kubernetes node Ready
   (and, for a member, its etcd annotations and one more active peer in
   the members' metrics). The agent never calls etcd; it reads etcd's
   local metrics page and refuses a server join with an empty token.
8. **A pure topology planner** (`core/topology`): compatibility,
   recommendations (2nd node a worker; the 3rd brings the HA plan; the
   4th on are workers), the HA and `PlanDown` plans, availability per
   layer. It refuses an even number of control-plane members as an end
   state. The planner reconciler proposes plans and files their
   approvals; it supersedes a plan whose inventory changed.
9. **The HA plan's seven steps**: snapshot Serendip-managed objects;
   back up the primary's datastore on the primary; convert it to
   embedded etcd; compare with the snapshot; join the 3rd machine as a
   member; promote the 2nd (drain, uninstall, delete its node record,
   join as a member); final check. A failed step stops the plan with the
   step, the cluster's state and the backup's path; nothing is undone
   automatically (`operations.md`, "Restore after a failed datastore
   conversion").
10. **A Compute provider** (`providers/compute/kubernetes`, the
    `NodeCluster` interface in `core/reconcile`): cluster nodes, cordon,
    eviction, node deletion, local volumes, a managed-object snapshot,
    platform workloads, pods on a node. `core/` says "control-plane
    member", "datastore" and "join token", never K3s or etcd.
11. **Availability per layer** (`GET /v1/availability`): the Kubernetes
    control plane, Serendip's control plane, platform services,
    workloads and storage. Every Environment is `single-instance`, with
    the reason in its `HighlyAvailable` condition: Serendip and the
    platform services are single instances on the primary (Out 2, 3).

## Alternatives

- **A token copied off node 1, pasted on the new machine.** Rejected:
  unchecked settings, no audit, and a server token on every worker.
- **`serendipd` reaching into hosts over SSH.** Rejected: the control
  plane would hold host credentials, and a down cluster or `serendipd`
  would leave nothing on the host that can act or report.
- **Pushing operations to the agent.** Rejected: every node would need
  an inbound port; pulling needs only the primary's one.
- **The agent calling etcd's API for membership.** Dropped after the
  POC: K3s's etcd serves no JSON gateway, and deleting a node removes
  its member anyway.
- **Promoting a worker in place.** Not documented by K3s; the reinstall
  path joined in 23 s in the POC.
- **Rancher's cluster registration.** Rejected for v1: a heavier
  component than the cluster it would manage at this size
  (`build-vs-adopt.md`).
- **A join request kind.** A `Requested` Node holds the same facts, and
  the record carries on into the Node's life.

## Consequences

- `serendipd` gains an optional second listener, a Node reconciler, a
  join flow, a planner and runner, a leave flow, an Environment
  reconciler and a `nodeHealth` alert condition evaluated in process.
- Every node runs a root agent with a revocable credential (RP-175).
- The primary is a single point of management: while it's down nothing
  can be joined, drained or removed, though workloads and the
  Kubernetes control plane keep running (RP-171).
- The HA plan passes through two members for minutes, and a promotion
  moves the promoted node's pods (RP-186).
- A cluster that went to etcd stays there (Out 8); restoring after a
  failed conversion is by hand.
- Joins, removals and plan steps are checked live on Google Cloud
  (T026) and on the L480 (T028); the agent's and etcd's costs are
  measured in T027 (RP-173, RP-176).
- Risks: RP-170 to RP-189.
