# Plan: Spec 031, small-3: more nodes joining

Status: Approved by the user, 2026-12-07 ("plan approved, create the VMs").
Amended after T001, approved 2026-12-07 ("approve the plan change"): see
"Amendment 1". Amended after T026, approved 2026-12-12 ("yes do the need
full"): see "Amendment 2".

## Amendment 2 (after T026, 2026-12-12)

T026's finding F11 (`verification.md`): after the conversion, a Service
created later didn't resolve. K3s copies the SQLite datastore's rows into
a new embedded etcd whose revision starts lower (live: the old
datastore's highest row 35581, etcd's list revision 23145 an hour
later). A client that ran through the restart resumes its watch at a
revision etcd hasn't reached, and hears no event until it does; no
`410 Gone` makes it list again. Leader-elected controllers lost their
lease and restarted, so they were fine; CoreDNS, the Cilium agents,
Traefik, metrics-server, OpenChoreo's cluster-agent and the workers'
kubelets weren't. No upstream document or issue covers it (oss-researcher,
2026-12-12). Raising etcd's revision after the fact doesn't bring back
the missed events. Changes:

- **A new HA-plan step, `refreshWatchers`, after `compareObjects`** (8
  steps, was 7). It runs only in a plan that converts the datastore.
  - First, `restartCluster` on every other joined machine, through its
    agent (an existing operation): each worker's kubelet and proxy then
    list again.
  - Then, through a new Compute method (`NodeCluster.RefreshWatchers`),
    every Deployment, DaemonSet and StatefulSet (and ReplicaSet without
    a Deployment) with a pod started before the conversion restarts.
    The cluster's system namespace goes first; the rest restarts only
    once those are back. A restart is a pod-template annotation
    (`serendip.io/restarted-for: <the conversion's start>`), as
    `kubectl rollout restart` does: each workload's own rollout rules
    and disruption budgets apply, and the annotation makes the request
    once per conversion. A workload that only rolls on delete
    (`OnDelete`) has its old pods evicted. A pod nothing would start
    again is named in the step's message, not deleted.
  - The check: no pod from before the conversion left, every workload
    at its ready count, and a Service created now resolves through the
    cluster's DNS (asked from `serendipd`'s machine; skipped, saying so,
    when that isn't on the cluster's network).
  - A 30-minute limit (`RefreshTimeout`), longer than other steps',
    since every workload rolls. A failure stops the plan with what to
    restart by hand (`operations.md`, "After a datastore conversion").
- **The risk is stated in the step:** every workload restarts once; a
  single-instance one is briefly down. RP-192 records it.
- **`serendipd` itself needs nothing:** it holds no watch, and its one
  versioned read uses `resourceVersion=0`.
- **Verified:** unit tests (provider and runner), and live at the
  L480's conversion in T028, with a new Service resolving at the end.
  Task T030 carries it.

## Amendment 1 (after T001, 2026-12-07)

T001's results are in `verification.md`. Changes:

- **The agent never calls etcd.** K3s's etcd serves no JSON gateway
  (U8: HTTP 415), and deleting a control-plane member's Kubernetes Node
  removes its etcd member (U3). The `etcdMembers` and
  `etcdRemoveMember` operations are dropped; no etcd certificate is read.
- **Membership is read from what K3s already shows:** each server's
  `etcd.k3s.cattle.io/node-name` / `node-address` annotations (the
  Compute provider), and each server agent's read of etcd's local metrics
  (`http://127.0.0.1:2381/metrics`: active peers, has leader), sent in its
  heartbeat.
- **Joins are verified from the cluster's side.** A server join with an
  empty token silently starts a second one-node cluster that reports
  healthy. A join succeeds only when the existing cluster shows the new
  Node Ready (and, for a control-plane member, a new member in the
  annotations and the peers' metrics). The agent refuses to run a join
  with an empty token.
- **Promotion is the reinstall path** (U4 in place wasn't needed: the
  reinstall joined in 23 s, with no `node-passwd` conflict when the Node
  is deleted first).

Spec: `spec.md` (approved 2026-12-07). Epic #72. ADR to write: 0029
(node enrollment and the agent channel). No new Go dependency.

## Upstream facts this plan rests on

From two oss-researcher passes (2026-12-07; docs.k3s.io, K3s Slack
archive). **Unconfirmed** items are checked by T001 (the POC) before any
code depends on them.

| # | Fact | Confirmed? |
|---|---|---|
| U1 | A SQLite server converts to embedded etcd by restarting with `cluster-init: true`. | **T001: yes** (53 objects, same UIDs) |
| U2 | `k3s token create --ttl` makes short-lived bootstrap tokens, documented as *agent* tokens; servers join with the server token (`server/token`). | **T001: workers yes, servers no** (`forbidden`) |
| U3 | Deleting a server's Node object makes K3s remove its etcd member (a controller keyed on node deletion). | **T001: yes** (`ConfChangeRemoveNode`) |
| U4 | No documented in-place agent → server change. Safe path: drain, `k3s-agent-uninstall.sh`, delete the Node, reinstall as server. A stale `node-passwd` entry can refuse a re-join under the same name. | **T001: the reinstall path works** (23 s, no conflict) |
| U5 | Flags that must match on every server: `cluster-cidr`, `service-cidr`, `cluster-dns`, `cluster-domain`, every `--disable*`, `secrets-encryption`; and (inference) `flannel-backend=none`. | Documented, except the last |
| U6 | Embedded etcd isn't supported across a WAN; an odd number of servers; slow disks hurt it. | Documented |
| U7 | Ports: 6443 (to servers), 2379–2380 (between servers), 10250 (all), Cilium VXLAN 8472/udp, health 4240. | Documented |
| U8 | etcd's members are listed and removed through its API on `https://127.0.0.1:2379` with the client certs under `server/tls/etcd/`. Whether K3s's etcd serves the JSON gateway (`/v3/cluster/member/*`) is **unconfirmed**. | **T001: no gateway** (HTTP 415); not needed (Amendment 1) |
| U9 | Stopping the `k3s` service leaves running containers running (pods keep serving while the API is down). | **T001: yes** (240/240 requests served) |

## Approach in one paragraph

The control plane never touches a host. `serendip-agent` becomes a
resident service on every node. It holds a per-node credential and pulls
**NodeOperations** that only exist once a person (or the policy behind an
approval) allowed them. `serendipd` does the Kubernetes side (cordon,
evict, delete a Node object, read nodes, pods and volumes) through a new
**Compute** provider. A pure **topology planner** in `core/` turns the
inventory into recommendations; the HA plan is a **TopologyPlan**
resource whose steps a reconciler runs one at a time, each verified
before the next. Approvals gain verbs (`join`, `drain`, `remove`,
`apply`) beside `delete`.

## Decisions

### 1. POC first, on disposable machines (T001)

Before code, a hand-run POC checks U1, U2, U3, U4, U8 and U9 on three
disposable Ubuntu 24.04 VMs (Oracle's free Arm VMs if they can be had;
otherwise the Google Cloud trial, In 17). It also measures etcd's memory
against SQLite on the same VM. Each result goes in `verification.md`,
and any "no" changes the matching decision here (written back as a plan
amendment for the user) before its task starts. The fallbacks are named
below with each decision.

### 2. Resources

| Kind | What | Azure analogue |
|---|---|---|
| `Node` (extended) | One machine, from invitation to removal. Owner-less (at `/`). | An Arc-enabled server (`Microsoft.HybridCompute/machines`) |
| `JoinInvitation` (new) | A one-time, expiring code to enrol one machine. | Arc's onboarding script with its onboarding service principal |
| `NodeOperation` (new, owned by its Node) | One approved host action for one node's agent. | Arc's machine *run command* / extension operation |
| `TopologyPlan` (new) | A recommended change of roles: ordered steps, approved once. | An Azure Advisor recommendation, applied as an ARM deployment after a *what-if* |

A **join request** is a Node in phase `Requested` (no separate kind): its
status holds the agent's report, the compatibility answer and the
recommendation, and its `join` Approval targets it.

```go
// core/resource/infra.go
type NodeRole string // "controlPlane", "worker"

type NodeSpec struct {
    Role        NodeRole `json:"role,omitempty"`        // set by the join approval or a plan
    Address     string   `json:"address,omitempty"`     // the IP K3s uses (node-ip), confirmed at join
    Schedulable *bool    `json:"schedulable,omitempty"` // cordon/uncordon; nil = true
    Remove      bool     `json:"remove,omitempty"`      // set only by an executed remove Approval
}

type NodePhase string // Requested, Rejected, Joining, Joined, Draining, Removing, Removed, Failed

type NodeStatus struct {
    Status
    // the hardware fields that exist today, kept as they are
    Phase          NodePhase
    Primary        bool         // runs serendipd (decision 9)
    Report         *NodeReport  // OS, kernel, addresses, preflight results, agent version
    Compatibility  []Finding    // each: code, ok/blocking, message
    Recommendation *NodeRecommendation // role + reasons
    KubernetesName string       // the Kubernetes Node it maps to
    KubernetesUID  string
    Ready          string       // True/False/Unknown, from Kubernetes
    Datastore      string       // "sqlite" | "etcd" (servers only)
    K3sVersion     string
    LastHeartbeat  time.Time
    AgentVersion   string
}
```

`JoinInvitation`: spec `{expiresAt, role (optional hint), note}`; status
`{phase: Active|Used|Expired|Revoked, usedBy: nodeID, codeHash}`. The
code is 32 random bytes, shown once in the create answer (like a new API
key), stored as SHA-256 only.

`NodeOperation`: spec `{type, params, planStep?, approvalId}`; status
`{phase: Pending|Claimed|Succeeded|Failed, claimedAt, progress[],
result, error}`. Types: `adopt`, `joinWorker`, `joinServer`,
`backupDatastore`, `convertDatastore`, `issueJoinToken`,
`readServerToken`, `leave`
(uninstall K3s), `restartK3s`. Params never hold a secret (decision 7).

`TopologyPlan`: spec `{goal: "ha"|"singleControlPlane", steps:
[{n, action, node, why, risk, check}]}`; status `{phase:
Proposed|Approved|Running|Succeeded|Failed|Superseded, current,
stepResults[]}`. A plan built from an inventory that has since changed
is `Superseded` and can't be approved.

### 3. The node credential and the `Node Agent` role

- A new principal type `node` (`resource.PrincipalNode`), actor
  `node:<name>`. Its token (`snode_` + 32 random bytes) is issued when an
  invitation is redeemed and stored as SHA-256 in a `node_credentials`
  table (migration), with `revokedAt`. `AuthMiddleware` resolves it after
  the API keys, as it does `srun_` tokens.
- A built-in **Node Agent** role (ID `…000a`): actions
  `serendip/nodes/agent/*`, assignable only at a Node scope. The server
  writes the assignment at `{Node, id}` when the credential is issued.
  *Azure:* an Arc machine's system-assigned managed identity, with its
  role at the machine.
- A `nodeGate` (like spec 029's `runGate`) lets a `node` caller reach only
  `/v1/agent/nodes/{id}/…` with its own `{id}`; 403 elsewhere. Policy and
  the gate both refuse, so neither is the only guard.
- Revoked on reject, on removal and by an Owner (`POST
  /v1/nodes/{id}/revokeCredential`). A revoked token is refused on its
  next request (no cache).

### 4. Roles for people

- **Node Onboarding** (built-in, ID `…000b`): `serendip/joininvitations/*`,
  `serendip/nodes/read`. *Azure:* Azure Connected Machine Onboarding.
- Node writes and node actions (`join`, `cordon`, `drain`, `remove`,
  plans) are **Owner at `/`**: Contributor's NotActions gain
  `serendip/nodes/write`, `serendip/nodes/*/action` and
  `serendip/topologyplans/*`, as spec 030 did for expenses. Reader reads
  nodes and plans. *Azure:* Contributor can't manage Arc machines'
  onboarding; it's Azure Connected Machine Resource Administrator.

### 5. Approvals gain verbs

`ApprovalVerb` adds `join` (target a Node; carries `role`, `address`),
`drain` and `remove` (target a Node; `remove` carries
`acknowledgeVolumes []string`), and `apply` (target a TopologyPlan).

- The approval reconciler's execution becomes a map of executors by
  verb. `delete` stays as it is. The new executors only **write desired
  state** (the Node's spec, the plan's phase); reconcilers act on it
  (constitution 3). "Executed" means the desired state was written;
  "Verified" is set when the node or plan reaches its end phase.
- **Who decides:** as for deletes (`approvals.md`). `drain` and
  `remove` asked by an Owner are decided by policy at once and leave the
  record; asked by an agent or through an AI assistant, they wait for a
  person. `join` is asked by the node itself (its agent), and `apply` by
  `system:topology`, neither of which holds the action, so **both always
  wait for a person** (spec decision 2). Criterion 19 is read this way:
  "nothing happens until approved", by policy or by a person, as with
  every delete today.
- Pending `join` approvals expire after the usual 24 h; the Node goes to
  `Rejected` (its credential revoked), and the machine is untouched.

### 6. The agent channel: a second listener

`serendipd` listens on 127.0.0.1 today and the console must stay there.
A new optional `--agent-listen` (e.g. `192.168.1.22:8089`) serves **only**:

- `GET /agent/install.sh` and `GET /agent/download/{linux-amd64|linux-arm64}`
  (the agent binaries from `--agent-binaries`, a directory beside
  `serendipd`; SHA-256 in the script);
- `POST /agent/join` (no credential; the invitation code in the body):
  redeems the invitation, creates the Node in `Requested`, and answers
  the node's ID and credential. Rate-limited per remote address (10 a
  minute), audited, the same generic 401 for wrong, used, expired or
  revoked codes on the wire, while the audit row and the agent's local
  message say which (criterion 2: the agent asks
  `/agent/join/status` with the code's hash to learn which, without the
  code);
- `/v1/agent/nodes/{id}/…` through the same `AuthMiddleware` and
  authorizing mux: `POST heartbeat`, `POST report`, `GET operations`,
  `POST operations/{opId}/claim`, `POST operations/{opId}/progress`,
  `POST operations/{opId}/result`.

Plain HTTP until spec 034 (RP-170). Off unless `--agent-listen` is set;
the console's 127.0.0.1 listener is unchanged and doesn't serve
`/agent/*`.

### 7. Secrets never rest in Serendip's store

- **Worker joins** use a K3s bootstrap token (`k3s token create --ttl 30m
  --description serendip-<nodeID>`), made by the primary's agent through
  an `issueJoinToken` operation. Its result goes to `serendipd`'s memory
  only (a map keyed by the waiting operation, cleared on use or after 30
  minutes) and is handed to the joining agent **in its claim answer**,
  once. Never written to the store, logs or audit.
- **Server joins** need the server token (U2). The primary's agent reads
  it (`readServerToken`) only when an approved plan step needs it, and it
  takes the same in-memory path.
- If `serendipd` restarts in between, the step re-asks for it.
- Fallback if T001 finds that a bootstrap token can't be made or doesn't
  work: set `agent-token` on the primary once (a plan step with a
  restart), and hand that out the same way. Workers still never see
  the server token (spec decision 7).

### 8. The resident agent

- `serendip-agent run` (systemd unit `serendip-agent.service`, root,
  `Restart=always`), state in `/var/lib/serendip-agent/` (credential
  file 0600, node ID).
- Every 30 s: a heartbeat (load, memory, disk, K3s service state, agent
  version). Every 10 s while an operation is pending or running, else
  every 30 s: fetch operations. One operation at a time; progress lines
  as it goes; a result at the end. Answers 401 → stop and log "revoked".
- **Confirm rule (`agent/CLAUDE.md`):** host mutations still happen only
  on an explicit consent. In `run` mode that consent is the executed
  Approval that created the operation; the agent never invents one. The
  manual subcommands keep `--confirm`. `agent/CLAUDE.md` says so.
- Works with the cluster down: nothing in `run` reads the Kubernetes API
  except an operation's own verification (local `kubectl`-free checks:
  the systemd unit, the node's Ready through K3s's own kubeconfig with
  stdlib HTTP).
- An operation is idempotent where it can be (re-running a join that
  already happened verifies and succeeds). A crash mid-operation leaves
  it `Claimed`; after restart, the agent re-runs its verification and
  reports what it finds; it never re-runs a datastore conversion
  blindly.
- Budget: < 50 MB RSS idle, < 1% CPU (criterion 27).

### 9. Joining: the three paths

1. **Adopt (the primary, or any node already in the cluster).** The
   invitation command on a host that already runs K3s and is already a
   Kubernetes node: compatibility answers "already a member"; the
   approval is `join` with no install. The agent reports `serendipd`'s
   **instance ID** read from `127.0.0.1:8088/healthz` (a new field); if
   it's this `serendipd`'s own, the Node is `Primary`. The L480 is
   adopted this way, first.
2. **Join as a worker.** `issueJoinToken` on the primary, then
   `joinWorker` on the new node: the install script with
   `INSTALL_K3S_VERSION` = the cluster's, `K3S_URL`, the token, and
   `--node-ip` = the approved address. Verified: the Kubernetes Node is
   Ready, its version and CNI match, and no server token is on its disk
   (criterion 6).
3. **Join as a control-plane member** (only as a plan step):
   `readServerToken`, then `joinServer` with the cluster's server flags
   (decision 10), `--server https://<primary>:6443`, `--node-ip`.
   Verified from the cluster's side (Amendment 1): the existing cluster
   shows the Node Ready with the `control-plane,etcd` roles and its etcd
   annotations, and the primary's agent reports one more active peer.
   The agent refuses an empty token.

**Compatibility** (pure, `core/topology`, table-tested): Linux with
systemd; x86-64 or arm64; memory ≥ 2 GB for a worker, ≥ 4 GB for a
control-plane member; disk ≥ 20 GB free; the kernel's minimum for the
cluster's CNI; no K3s present (unless adopting); the chosen address
reaches the primary's 6443 (the agent's preflight dials it); same
subnet as the primary for a control-plane member (U6). Each is a
`Finding` with a stable code and a plain message.

### 10. The cluster's settings, read once from the primary

The primary's agent reports its K3s version and its server flags (from
`/etc/systemd/system/k3s.service`'s `ExecStart` and
`/etc/rancher/k3s/config.yaml{,.d/*}`), normalized to the U5 set plus
`flannel-backend`, `secrets-encryption` and the CNI's HelmChart (the
agent's own `cilium-values.yaml`). A joining server gets exactly that
set; a worker gets the version. A difference reported afterwards on any
node is a `SettingsDrift` condition (not fixed automatically).

### 11. The topology planner

`core/topology` (pure, no I/O):

```go
type Inventory struct {
    Nodes   []NodeView // role, phase, health, memory, disk type, subnet, primary
    Pending []NodeView // nodes in Requested
    Datastore string
}
func Recommend(inv Inventory) Recommendation        // role for each pending node, with reasons
func PlanHA(inv Inventory, newNode string) (Plan, error)
func PlanDown(inv Inventory, removing string) (Plan, error) // back to an odd count
func CheckEndState(inv Inventory, roles map[string]NodeRole) error // refuses an even planned count
```

Rules (spec decision 4): 1 → 2 nodes: worker, with the reason; 2 nodes
+ a 3rd asking: the HA plan, plus "worker only"; 3 control-plane
members: worker; never plan 2 (or 4) control-plane members as an end
state; prefer SSD/NVMe and more memory for control-plane roles.

`TopologyReconciler` runs on Node changes: it writes a `Proposed` plan
when a recommendation needs one, and supersedes a stale one. It
never applies anything.

**The HA plan's steps** (each with why, risk and check):

1. Snapshot Serendip-managed objects (counts and UIDs of the Kubernetes
   objects Serendip owns, by label and platform namespace).
2. `backupDatastore` on the primary (stop K3s, copy
   `server/db/state.db*` to `/var/lib/serendip-agent/backups/<time>/`,
   start K3s). Check: files present, sizes match.
3. `convertDatastore` on the primary (`config.yaml.d/50-serendip-cluster-init.yaml`
   with `cluster-init: true`; restart). Check: `server/db/etcd` exists,
   one member, the node is Ready.
4. Compare with step 1. A missing object stops the plan with the
   backup's path and `operations.md`'s restore steps (spec decision 5).
5. Join the 3rd machine as a control-plane member. Check: Ready, 2
   members.
6. Promote the 2nd node: drain it, `leave` (agent uninstall), delete
   its Kubernetes Node, then `joinServer`. Check: Ready, 3 members.
   (T001: this path joined in 23 s; the in-place change isn't used.)
7. Final check: 3 members, all Ready, every Component Deployment as
   before.

Between 5 and 6 the cluster briefly has 2 members (the transient state
U6 warns about). It lasts minutes and is stated as the plan's risk.
A failed step stops the plan in `Failed` with which step, what state
the cluster is in, and what to do; nothing is undone automatically.

### 12. Leaving: cordon, drain, remove, demote

- **Cordon/uncordon:** `POST /v1/nodes/{id}/cordon|uncordon` sets
  `spec.schedulable`; the Node reconciler patches the Kubernetes Node.
  No approval (reversible); audited.
- **Drain:** `drain` Approval → cordon, then evict each pod through the
  Eviction API (respects PodDisruptionBudgets; DaemonSet pods left;
  retried for up to 10 minutes, then the Node reports which pods
  wouldn't leave). A pod with a local volume blocks drain unless the
  approval acknowledges its claim.
- **Remove:** `remove` Approval. Refused at request time (409, with the
  reason) for the primary; for a node holding bound local volumes not
  named in `acknowledgeVolumes`. Then: drain; delete the Kubernetes Node
  (for a control-plane member, K3s removes its etcd member, U3; checked
  by a remaining server's peers and the annotations); `leave`
  on the node (the matching K3s uninstall script, then the Cilium
  leftovers' clean-up from `operations.md`); revoke its credential;
  phase `Removed`. The record stays (cost history, audit); deleting it
  afterwards is an ordinary delete.
- **Counts:** removing a control-plane member that leaves an even count
  shows the consequence in the approval request's preview, and the
  planner then proposes `PlanDown` (remove or demote one more, or add
  one). Going from 2 members to 1 is a remove like any other, done while
  both are up.
- **Demote:** a `PlanDown` step: drain, delete the Kubernetes Node (the
  member goes with it), `leave`, `joinWorker`.

### 13. Health

- `NodeReconciler` (engine, requeue every 30 s for joined nodes) reads
  the Kubernetes Nodes through the Compute provider and sets `Ready`,
  `KubernetesName/UID`, `K3sVersion`, and the conditions `Healthy`
  (heartbeat within 90 s **and** Kubernetes Ready) and `AgentConnected`.
- A change of `Healthy` publishes an event (`NodeUnhealthy`,
  `NodeRecovered`), shown in the console's activity.
- **Alerts:** a new alert condition type `nodeHealth` (spec 024's
  evaluator) fires while a chosen Node (or any) is unhealthy for a
  given duration. It reads the Node store, not the observability
  backend, so it works with observability off.
- Requeue at 30 s on, say, 5 nodes is ~10 reads a minute: measured in
  T024.

### 14. Availability, per layer

`core/topology.Availability(in AvailabilityInput) Report`, pure:

| Layer | Source | Answer |
|---|---|---|
| Kubernetes control plane | control-plane members, healthy count | "single member" or "N members, tolerates k failures" (k = (N−1)/2; 0 at 2) |
| Serendip control plane | always one `serendipd` | "single instance on <primary>" |
| Platform services | the Compute provider: replicas and nodes of the platform namespaces' workloads | per package: "single instance on <node>" |
| Workloads | schedulable joined nodes; Components with local volumes | "can run on N nodes; K Components tied to one node by their volumes" |
| Storage | the storage provider's volumes | "local, tied to one node" |

`GET /v1/availability` (platform read). The Node reconciler sets every
Environment's `status.availability` to `ha` only when every layer it
depends on is (none can be in v1: always `single-instance`, with the
reason in a condition). The console's existing `Availability.tsx`
shows the report.

### 15. The Compute provider

`core/reconcile` gets the interface; `providers/compute/kubernetes`
implements it with `providers/kubernetes`'s client (no new dependency),
registered as the Compute capability's default provider.

```go
type NodeCluster interface {
    Nodes(ctx) ([]ClusterNode, error)              // name, uid, ready, roles, version, addresses, unschedulable
    SetSchedulable(ctx, name string, on bool) error
    Evict(ctx, name string, keepClaims []string) (remaining []PodRef, err error)
    DeleteNode(ctx, name string) error
    LocalVolumes(ctx, name string) ([]VolumeRef, error) // bound PVs whose node affinity is this node
    ManagedObjects(ctx) (Snapshot, error)          // for the HA plan's before/after
    PlatformWorkloads(ctx) ([]WorkloadPlacement, error)
}
```

No product name in `core/` (constitution 1): "control plane member",
"datastore", "join token". K3s, etcd and Cilium appear only in `agent/`,
`providers/` and docs.

### 16. Interfaces (constitution 7)

- **API:** the generic routes for `nodes`, `joininvitations`,
  `topologyplans` (reads; writes limited as below), plus
  `POST /v1/joininvitations` (answers the code once),
  `POST /v1/joininvitations/{id}/revoke`, `POST /v1/nodes/{id}/cordon`,
  `/uncordon`, `/revokeCredential`, `GET /v1/availability`, and joins,
  drains, removes and plan applies through `POST /v1/approvals`.
  Generic `PUT` on nodes and plans is refused (server-written).
- **CLI** (through the operations catalogue, like everything else):
  `serendip node list|get|cordon|uncordon|drain|remove|approve-join|reject-join`,
  `serendip node invite create|list|revoke`, `serendip plan list|get|apply`,
  `serendip availability`.
- **MCP:** read tools (nodes, invitations without codes, plans,
  availability); requests for drain, remove and apply go through the
  same approvals (an agent's always wait for a person); creating an
  invitation isn't an MCP tool, since its answer is a credential (a
  documented exception, like Secret values).
- **Console:** a **Nodes** screen under Platform (list, health, role,
  hardware, cordon, drain, remove), **join requests** with
  compatibility and the recommendation (approve as worker or approve
  the plan, or reject), **invitations** (create, copy the command once,
  revoke), the **plan** view (steps, live progress, failure state), and
  availability per layer.

### 17. Audit

Every write above goes through the store (audited as usual); the
agent's calls are audited as `node:<name>` via `agent`; reconciler and
plan actions as `system:topology` / the engine's identity; operation
outcomes as `NodeOperation` status updates with their result.
Redemption attempts are audited on both success and failure. Join
tokens and credentials never appear in audit diffs (`LastSpec`-style
exclusion; tested).

### 18. Spec 030

The cost sampler reads Kubernetes Nodes already, so joined nodes appear
with their UID. `Node.status.kubernetesUID` lets the console link a
Node to its expenses. A removed node's electricity estimate stops by
spec 030's existing rule. Checked by criterion 15's test.

### 19. Test beds and measurements

- **Unit/integration:** table tests for `core/topology`, approvals'
  verbs, the gate, the credential; the agent's operations against a fake
  host (command runner seam, as `bootstrap.Install` has); the Compute
  provider against a fake API server (`providers/kubernetes`'s test
  server).
- **Live, development:** Google Cloud, three VMs (In 17), with
  `serendipd` on `node-1`. Scripts in `profiles/small-3/gcp/` (deploy,
  start/stop, teardown, quota check), no external IPs, Tailscale or
  IAP.
- **Live, final:** the L480 (adopted) and the new machines, or the
  fallback VMs.
- **Measured (criteria 27, 28):** the agent's idle RSS/CPU; `serendipd`
  idle with 3 nodes against 1; K3s with etcd against SQLite on the L480
  (before and after the conversion), recorded as RPs.

## Files touched (by area)

- `core/resource`: `infra.go` (Node), `joininvitation.go`,
  `nodeoperation.go`, `topologyplan.go`, `approval.go` (verbs,
  per-verb validation), `authorization.go` (`PrincipalNode`),
  `alerting.go` (`nodeHealth`).
- `core/topology` (new): `compatibility.go`, `recommend.go`, `plan.go`,
  `availability.go`, tests.
- `core/policy`: `builtins.go` (Node Agent, Node Onboarding;
  Contributor's NotActions).
- `core/reconcile`: `approval.go` (executors by verb), `node.go`,
  `topology.go` (planner + plan runner), `alerts.go` (nodeHealth), the
  `NodeCluster` interface.
- `core/store/sqlite`: migration (`node_credentials`, indexes for
  operations by node and phase).
- `providers/compute/kubernetes` (new).
- `api`: `node_handler.go`, `agent_channel.go` (listener, redemption,
  install/download, `/v1/agent/*`), `nodegate.go`, `authz.go` (routes),
  `middleware.go` (node tokens), `availability_handler.go`,
  `api/catalog` (operations, MCP tools).
- `cmd/serendipd`: `--agent-listen`, `--agent-binaries`, wiring, the
  healthz instance ID.
- `cmd/serendip`: catalogue-driven commands; `invite create` printing
  the command.
- `agent/`: `run` mode, `client` (credential, heartbeat, operations),
  `ops/` (one file per operation type, a command-runner seam), install
  script template, `CLAUDE.md`.
- `ui/src/screens`: `Nodes.tsx` (+ join requests, invitations, plan),
  tests; `Availability.tsx` extended.
- `profiles/small-3/`: `README.md` (versions, budget, ports),
  `gcp/` scripts.
- Docs: ADR 0029; `bootstrap-agent.md`, `deployment-profiles.md`,
  `operations.md` (join, leave, ports, restore after a failed
  conversion, what losing the primary means), `authorization.md`,
  `approvals.md`, `resource-model.md`, `risk-register.md`,
  `build-vs-adopt.md`.

## Risks (to the risk register as RP-170 onward)

- **RP-170:** the agent channel is plain HTTP on the LAN until spec 034.
  Mitigated: single-use 1 h invitations, per-node revocable credentials,
  join tokens only in memory with 30 min TTL, workers never get the
  server token. Revisit: spec 034.
- **RP-171:** the primary is a single point of management (Out 2).
  Revisit: after v1.
- **RP-172:** the HA plan passes through two members for minutes.
- **RP-173:** etcd's cost against SQLite on the L480 (measured in T001
  and T026).
- **RP-174:** promotion reinstalls K3s on the 2nd node (its pods move;
  local volumes on it block the plan unless acknowledged).
- **RP-175:** the agent runs as root and executes what the control plane
  hands it. Bounded: a fixed set of typed operations, no shell or
  arbitrary command, each from an executed Approval; the credential is
  per node.
- **RP-176:** the 30 s heartbeat and requeue cost (measured).
- Any T001 "no" becomes its own RP with its fallback.

## Not done (beyond the spec's Out)

- No `serendip-agent` self-update; a new agent is installed by re-running
  the install command (the credential is kept).
- No automatic undo of a failed plan step.
- No HA plan for 5+ nodes; the planner only recommends workers there.
- No per-node labels or taints for placement.
- No join of a machine already in *another* Kubernetes cluster
  (refused as incompatible).
- No Windows or macOS nodes; Linux x86-64 and arm64 only.
