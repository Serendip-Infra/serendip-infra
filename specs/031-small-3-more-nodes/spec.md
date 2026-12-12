# Spec 031: small-3: more nodes joining

Status: Approved by the user, 2026-12-07 ("spec approved, write the plan").

Epic #72. The PRD's Phase 4, "the 3-node story": an install that started
on one machine grows to three (and more) **without a reinstall**
(`deployment-profiles.md`, "Upgrade paths"). The design exists in
`deployment-profiles.md` and `bootstrap-agent.md` ("Enrollment flow"),
but almost none of it is built.

## Problem

- **A second machine can't be added.** `serendip-agent` can discover
  hardware, `register` a Node record and `bootstrap` a first K3s server
  (specs 004, 005, 025, 026). Nothing joins a machine to an existing
  cluster. Today that means hand-running K3s's installer with a token
  copied off node 1, which Serendip doesn't know about, doesn't check
  (CNI, secrets encryption and version must match) and doesn't audit.
- **One node is one failure away from losing everything.** Every
  workload, the Kubernetes control plane and Serendip itself are on the
  L480. A second and third machine are the cheapest way to get
  Kubernetes control-plane redundancy and room for workloads.
- **The first node can't become highly available in place.** A
  first server bootstrapped by the agent keeps Kubernetes state in SQLite.
  HA needs embedded etcd (ADR 0001) and three control-plane members.
  K3s documents an in-place conversion (restart with `--cluster-init`),
  but its documentation doesn't say that data is kept. Serendip has to
  make the conversion safe (backup first, check after), not just possible.
- **The Node resource is an empty shell.** `Node` has hardware fields
  and no spec. There's no role, no join state, no health, no link to the
  Kubernetes node, and the topology planner the design describes
  ("Current → Desired → Migration plan → Apply (with approval)") doesn't
  exist.
- **Nothing can take a node away safely.** Draining and removing a node
  are destructive (constitution 5), and the two test machines for this
  spec are on loan, so they must leave cleanly at the end, leaving the
  L480 healthy on its own.
- **Availability isn't reported per layer.** `EnvironmentStatus.
  availability` exists but nothing sets it. Once there are three
  nodes, "is this HA?" has several honest answers at once: the
  Kubernetes control plane can be; Serendip's own control plane
  (`serendipd` + SQLite) and the platform services pinned to node 1 are
  not; volumes on local storage are tied to one node (Longhorn is spec
  032).
- **The docs overclaim.** `deployment-profiles.md` lists `small-3` and
  `standard-5` as "Implemented (`profiles/small-3/`)". Neither directory
  exists.

## Decisions in this draft (for approval)

Made per the "decide, then confirm" rule. Each names the Azure analogue
(ADR 0014's convention).

1. **Join starts from an invitation, not from a token copied off a
   node.** An Owner (or a holder of a new **Node Onboarding** role)
   creates a *join invitation* in Serendip. It gives a one-line command
   to run on the new machine. The invitation is short-lived (default one
   hour), single-use and revocable. *Azure:* Azure Arc's "Add a server"
   onboarding script, run with a service principal holding the
   **Azure Connected Machine Onboarding** role.
2. **Every join is approved by a person**, even when the invitation's
   creator is an Owner. The new machine's agent reports its hardware and
   environment first; Serendip answers with compatibility and a
   recommended role; the join waits as an Approval (the existing kind,
   with a new verb `join`). Approval is the exception elsewhere, but here
   the user asked that it always stays (zero-touch note, 2026-11-28).
3. **A resident agent.** `serendip-agent` gains a long-running mode
   (a systemd service on every node, node 1 included). It sends a
   heartbeat with health, and pulls the *approved* host operations meant
   for its node (join, convert, promote, leave), runs them, and reports
   the outcome. The control plane never reaches into a host itself (the
   safety hierarchy in `bootstrap-agent.md`). Each agent authenticates with
   its own per-node credential, revocable, under a narrow **Node Agent**
   role that can only act on its own Node. *Azure:* the Connected
   Machine agent (`azcmagent`), which pulls its work from Azure and holds
   a per-machine managed identity.
4. **Two roles for a node: control plane or worker.** The topology
   planner follows `deployment-profiles.md`:
   - **2nd node:** recommended as a worker; the cluster stays
     single-control-plane. Two control-plane members are never planned:
     with embedded etcd, losing either of two loses quorum (worse than
     one).
   - **3rd node:** the planner recommends the **HA plan**: convert node
     1's datastore to embedded etcd, then make all three control-plane
     members (the 2nd node becomes one in its turn). The plan is one
     reviewable list of ordered steps, approved once, each step verified
     before the next. A failed step stops the plan and says what state
     the cluster is in; it never carries on.
   - **4th node and later:** recommended as workers (three control-plane
     members is the target, `small-3` → `standard-5`).
   - The user can reject a recommendation and pick the other role.
     Serendip refuses only what's unsafe (an even number of control-plane
     members as a *planned* end state) and explains why.
   *Azure:* AKS **system** and **user** node pools.
5. **The first node's conversion is guarded.** Before node 1's datastore
   is converted, the agent backs it up on the node, and afterwards
   Serendip checks that every Serendip-managed object is still there. A
   mismatch stops the plan with the backup's location and the restore
   steps (`operations.md`).
6. **Joined nodes match the cluster.** A joining machine gets the
   cluster's K3s version and the same server flags (CNI, secrets
   encryption, network ranges) from the cluster, not from its own
   defaults. A machine that can't (kernel too old for Cilium, a
   Kubernetes install already on it, too little memory, no route to the
   other nodes) is reported incompatible, with the reason, before any
   approval is asked.
7. **Workers never hold a control-plane credential.** A worker joins with
   a credential that can join workers only; the credential that can join
   a control-plane member reaches a machine only after its control-plane
   role was approved. Neither is ever shown to a person.
8. **Control-plane members share one LAN.** Embedded etcd isn't
   supported across a WAN (K3s docs). Every node is joined on an
   address the user confirms (the LAN address is recommended; the
   Tailscale address is shown but not recommended). Workers over a WAN
   are out (Out 4).
9. **Nodes leave by drain and remove, both approved.** Draining (cordon,
   then evict) and removing (leave Kubernetes and the etcd membership,
   then uninstall K3s on the machine through its agent) each need an
   Approval (constitution 5). Serendip refuses to remove:
   - the node that runs `serendipd` (the **primary**);
   - a node whose removal would leave a pod with a local volume with
     nowhere to run, unless the user acknowledges the loss of that
     volume by name.
   Removing a control-plane member that would leave an even number shows
   the consequence (no fault tolerance with two) and the planner then
   recommends either adding a node or removing one more. Going back
   down to one node is supported: that's how the test machines leave.
10. **Platform services stay where they are.** OpenBao, ThunderID, the
    observability package, OpenChoreo's control plane and `serendipd`
    keep one instance each, on the primary, where their volumes are.
    New nodes run applications. HA for those services, and for Serendip
    itself, is out (Out 2, 3); the console says so.
11. **Availability is reported per layer**, everywhere (API, CLI,
    console, MCP), and `EnvironmentStatus.availability` gets set:
    - Kubernetes control plane: single member / *N* members, tolerates
      *k* failures;
    - Serendip control plane: single instance, on the primary;
    - platform services: single instance, on the primary;
    - workloads: how many nodes can run them; replicas of one Component
      spread across nodes by Kubernetes's default spreading, a
      Component with a local volume can't move;
    - storage: local, tied to one node (Longhorn: spec 032).
    An Environment is `ha` only if every layer it depends on is.
    With today's single-instance platform services, none is (honest
    by construction, constitution 6).
12. **Install by a one-line command; the USB installer is spec 033.**
    The invitation's command downloads the agent from the control plane
    (checksum checked) and starts the join. The zero-touch idea (a
    formatted machine installs itself from a Serendip installer USB, an
    Ubuntu `autoinstall`) is proposed for the setup wizard, spec 033,
    because it's the same first-run work for node 1. The join approval
    stays there too.

## Scope

### In

1. **Node model.** `Node` gains:
   - a spec: the role (control plane / worker), the address to join on,
     and whether it's schedulable;
   - a status: join phase, the agent's last heartbeat and version, the
     Kubernetes node it maps to and its Ready condition, K3s version,
     environment facts (OS, kernel, addresses; spec 004's breadcrumb),
     and conditions.
   Nodes are scoped to the platform (root `/`), like spec 030's
   expenses.
2. **Join invitations:** create (with an expiry and an optional expected
   role), list, revoke; the one-line command; single use; expired or
   revoked invitations are refused, audited, with a clear message on the
   machine.
3. **Join requests:** the agent's report (hardware, environment,
   preflight results), Serendip's compatibility answer and recommended
   role with the reasons, and the Approval that releases the join.
   Rejecting it leaves the machine untouched.
4. **The resident agent:** install as a systemd service, heartbeat,
   pull and run approved operations, report outcomes (progress and the
   final result, which also closes `bootstrap-agent.md`'s "no audit
   record for host actions" gap for these operations). Works with the
   cluster down; it keeps trying, and acts only on what was approved.
5. **Join as a worker** and **join as a control-plane member.**
6. **The topology planner:** recommendations on every inventory change
   (decision 4), the HA plan as ordered, verified steps, approved once.
7. **Node 1's conversion** to embedded etcd, guarded (decision 5).
8. **Promote** a worker to control plane (as an HA plan step) and
   **demote** a control-plane member to worker (as the counterpart, so
   the planner can recommend its way back to an odd count).
9. **Cordon / uncordon** (reversible, no approval; *Azure:* `kubectl
   cordon` on an AKS node), **drain** and **remove** (approved, decision
   9).
10. **Node health:** a Node that stops sending heartbeats, or whose
    Kubernetes node isn't Ready, gets a condition and an event; spec
    024's alert rules can notify on it; the console shows it.
11. **Availability per layer** (decision 11).
12. **Interfaces (constitution 7):** API for all of it; CLI (`serendip
    node ...`, `serendip node invite ...`); console screens for nodes,
    invitations, join requests and the HA plan; MCP read tools (nodes,
    join requests, plans, availability) and the same approval flow as
    everything else for the mutating ones.
13. **Roles (`authorization.md`):** Node Onboarding (create and revoke
    invitations, read nodes), Node Agent (only its own Node and its
    operations), and node actions under the existing Owner/Contributor/
    Reader at `/`. Each with its Azure analogue.
14. **Audit:** invitations, join requests, approvals, plan steps, agent
    operation outcomes, cordon/drain/remove.
15. **Spec 030 keeps working:** new nodes show up in the cost sampler and
    electricity estimate the way the L480 does; a removed node's
    estimate stops (spec 030's rule).
16. **Docs:** `deployment-profiles.md` corrected (what's implemented, the
    real join and HA flows); `bootstrap-agent.md`; `operations.md`
    (joining, leaving, the conversion's restore steps, the firewall
    ports, what node 1's loss means); a `profiles/small-3/` with its
    pinned versions and budget, or the doc stops pointing at one;
    `risk-register.md`; `build-vs-adopt.md`.
17. **Live verification, in two places:**
    - **Development: a 3-VM cluster on Google Cloud** (the free trial),
      one zone, one private network, no external IPs, reached over
      Tailscale or IAP SSH: `node-1` e2-standard-2 (8 GB), two
      e2-medium (4 GB), 50 GB disks, stopped nightly by a schedule
      (about $15 a week). It runs the whole flow from a fresh node 1.
    - **Final: the L480 as node 1, plus the user's new machines** on
      the home LAN, when they arrive. Join a worker, reach three, run
      the HA plan, lose a control-plane member and keep working.
    - If the new machines aren't there when the rest is done, the final
      run uses two temporary VMs at home (bridged Ubuntu 24.04 on the
      desktop and the Zenbook), which then leave, so the L480 ends
      healthy and single-node.

### Out

1. **Longhorn and replicated storage:** spec 032. Volumes stay local and
   are reported as tied to their node.
2. **HA of Serendip itself.** `serendipd` stays one process with SQLite
   on the primary (the modular-monolith decision). If the primary dies,
   workloads on other nodes keep running and Kubernetes keeps its
   quorum, but Serendip can't manage anything until the primary is back.
   That's reported plainly, and in the risk register.
3. **HA of platform services** (OpenBao, ThunderID, observability,
   OpenChoreo's control plane) and **database HA** (CloudNativePG).
   Later, after storage that can move with them.
4. **Nodes across a WAN**, Tailscale-only workers, multiple sites and
   multiple clusters (private-cloud, design-stage).
5. **The installer USB and PXE** (decision 12): proposed for spec 033.
6. **HTTPS between agents and the control plane:** spec 034. Until then
   the join exchange crosses the LAN over HTTP; the exposure is limited
   by single-use invitations, per-node credentials and decision 7, and
   recorded in the risk register.
7. **K3s and OS upgrades** through the agent (`bootstrap-agent.md`
   responsibility 7), and replacing a failed primary.
8. **Moving back from etcd to SQLite.** A cluster that went to etcd
   stays there, also at one node.
9. **Dedicated-workload scheduling bias** (`standard-5`'s soft
   preference): the planner recommends workers for the 4th node on, but
   placement preferences aren't added.
10. **Hardware tiers** (`deployment-profiles.md`, open question).

## Affected resources and capabilities

- **Resources:** `Node` (spec and status extended); new kinds for the
  join invitation, the join request and the topology plan (names in the
  plan); `Approval` (new verbs: `join`, `drain`, `remove`, and the plan);
  `Cluster` (its control-plane membership and datastore); `Environment`
  (`availability` set).
- **Capabilities:** Compute (the Kubernetes provider: node membership,
  cordon, drain, etcd membership), through the provider registry; no
  product names in `core/` (constitution 1). Storage is read only
  (which volumes are tied to a node).
- **Components:** `serendip-agent` (resident mode, join, convert,
  promote, demote, leave), `serendipd` (planner, API, authz, audit),
  the CLI, the console, the MCP tools.
- **Constitution 4:** the resident agent stays under 50 MB RSS idle;
  `serendipd`'s idle cost with three nodes, and etcd's cost against
  SQLite's on the L480, are measured and recorded.

## Acceptance criteria

Unless a criterion says "unit", it's checked live: first on the Google
Cloud cluster, then on the L480 with the new (or temporary) machines
(In 17). Criterion 22 runs where nodes leave: on Google Cloud, and at
home if temporary VMs were used.

**Join**
1. An Owner creates an invitation; the command it gives, run on a fresh
   Ubuntu machine, installs the agent and produces a join request with
   the machine's hardware, environment and preflight results. No
   Kubernetes change happens before approval.
2. A used, expired or revoked invitation is refused on the machine with
   a message saying which, and the attempt is audited.
3. A machine that's incompatible (unit: each reason; live: one) is
   reported with the reason, and no approval is offered.
4. Rejecting a join request leaves the machine without K3s.
5. Approving the 2nd node's join as a worker gives a Ready Kubernetes
   node with the cluster's K3s version, CNI and settings; the Node
   resource shows role worker, joined, healthy, and maps to it.
6. The worker's machine holds no credential that can join a
   control-plane member (checked on disk).
7. Pods of a Component with two or more replicas run on both nodes;
   pods with local volumes stay on node 1.

**Topology planner and HA**
8. With two nodes, the planner recommends nothing about HA and says why
   (two members would be worse than one). (unit + live)
9. When the 3rd machine asks to join, the planner offers the HA plan: an
   ordered list of steps with what each does, its risk, and how it's
   checked. Choosing "worker only" instead is also offered.
10. Approving the plan runs it step by step: node 1 backed up and
    converted to etcd with every Serendip-managed object still present,
    node 3 joined as a control-plane member, node 2 promoted, each step
    verified before the next. The cluster ends with three etcd members.
11. A step that fails (unit: injected at each step; live: one) stops the
    plan, says which step and what state the cluster is in, and points
    at the restore steps where they apply.
12. A 4th node (unit) is recommended as a worker.
13. Planning an even number of control-plane members as an end state
    is refused with the reason. (unit)

**Health and availability**
14. With three control-plane members, powering off one temporary node:
    the Kubernetes API keeps answering, workloads on the remaining nodes
    keep running, the Node goes unhealthy within the stated time, an
    event is recorded and an alert rule on it notifies.
15. Powering it back on returns it to healthy without anyone acting.
16. Availability reads, per layer, true at each stage (1, 2, 3 nodes,
    one down): Kubernetes control plane, Serendip control plane, platform
    services, workloads, storage. No Environment reports `ha`. The API,
    CLI, console and MCP give the same answer.
17. Stopping `serendipd` doesn't stop the agents or the cluster; when it
    returns, heartbeats and Node health catch up.

**Leaving**
18. Cordon and uncordon work without approval and are audited.
19. Drain and remove each create an Approval; nothing happens until it's
    approved.
20. Removing the primary is refused. Removing a node that holds a local
    volume is refused unless the user acknowledges that volume by name.
21. Removing one of three control-plane members states the consequence;
    after it, the planner recommends adding a node or going to one.
22. Both temporary nodes removed: they leave Kubernetes and the etcd
    membership, K3s is uninstalled on them, their Nodes show removed,
    and the L480 runs alone with a one-member etcd, every workload and
    platform service healthy.

**Security, audit and parity**
23. The Node Agent credential of one node can't read or change another
    Node or anything else (unit + one live check). A revoked agent
    credential is refused at once.
24. Node Onboarding can create and revoke invitations and read nodes,
    and nothing else. (unit)
25. Every action in this spec has an audit record with who, what, when,
    through which interface and the policy decision (constitution 8);
    agent operations are recorded with their outcome.
26. Every operation is available through the API and CLI, and shown in
    the console; MCP has the read tools, and its mutations go through
    the same approvals (constitution 7).

**Lightweight**
27. The resident agent idles under 50 MB RSS on the L480.
28. `serendipd`'s idle memory and CPU with three nodes, and K3s's
    memory with etcd against SQLite on the L480, are measured and in
    the risk register.

**Docs**
29. `deployment-profiles.md`, `bootstrap-agent.md`, `operations.md`,
    `risk-register.md` and `build-vs-adopt.md` say what was built and
    what wasn't; nothing claims a `profiles/` directory that doesn't
    exist.

## Open questions for the plan

- K3s's documentation doesn't confirm that converting SQLite to etcd
  keeps the data, or that deleting a node removes its etcd member. The
  plan starts with a proof of concept on a disposable VM for both.
- Can the 2nd node be promoted in place, or must K3s be reinstalled on
  it as a server (draining it first)? Decision 4 assumes a reinstall
  on that node is acceptable; the plan says which.
- Whether a K3s bootstrap token (`k3s token create --ttl`) can join a
  control-plane member, or only workers (decision 7's mechanism).
- How agents reach `serendipd`, which listens on 127.0.0.1 on the L480
  today: which address, and which routes are exposed to the LAN.
- The heartbeat interval and the unhealthy threshold, against the idle
  CPU budget.
- Whether bridged VirtualBox networking works over the desktop's and
  the Zenbook's Wi-Fi (checked before the live tasks).
