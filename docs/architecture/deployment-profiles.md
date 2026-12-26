# Deployment profiles

Profiles are data, not code (`profiles/README.md`): a component list, pinned
versions, and a resource budget per tier. The installer and topology planner
consume profile data to decide what runs where. A user never reinstalls
Serendip to move between profiles — the same install grows into the next
tier.

## Profiles

| Profile | Nodes | Topology | Status |
|---|---|---|---|
| `edge-1` | 1 | Single node runs control-plane + workloads | Implemented (`profiles/edge-1/`) |
| `small-3` | 3 | 3 nodes, Kubernetes control-plane HA (embedded etcd, ADR 0001) | Implemented by spec 031 (ADR 0029); `profiles/small-3/` holds its versions, node minimums, ports and the Google Cloud test bed |
| `standard-5` | 5 | 3 control-plane nodes + 2 dedicated workload nodes | Partly: the planner recommends the 4th node on as workers; no placement bias and no `profiles/` directory |
| private-cloud | 6–8+ | Adds a dedicated compute/VM cluster (Rancher + Harvester) alongside the Kubernetes cluster | Design-stage only — not yet a `profiles/` directory |

`private-cloud` and later multi-cluster/hybrid tiers are described in the
founding design discussion as the intended next steps, but are not yet
implemented in this repo. Treat them as roadmap, not shipped.

### edge-1 — what it enables

Single machine (reference: one T470, 16-32GB RAM). Everything on one node:
Serendip control plane, Thunder, OpenBao, cert-manager, kgateway, Cilium,
OpenTelemetry, local-path storage, OpenChoreo, lightweight observability
backend. K3s's bundled Traefik is off (spec 037; about 20–24 MiB at idle
in `profiles/edge-1/bench/002-edge1-footprint.md`): external routes go
through kgateway, and K3s's ServiceLB stays for LoadBalancer Services.
With HTTPS on (spec 034), the gateway's LoadBalancer takes 80 and 443 and
`serendipd` adds its console TLS listener (`:8443`, behind the gateway's
passthrough), for about 11.6 MiB more at idle on the L480 (RP-335). The
console's loopback HTTP stays.

Explicitly **not** available: HA of any kind, distributed storage, VM
infrastructure. The UI reports this honestly (constitution 6) — e.g. a
requested PostgreSQL database is created as "single instance" with backup
enabled and replication reported unavailable.

### small-3 — what it enables

Adds Kubernetes control-plane redundancy (3-member etcd quorum) and room
for workloads on more machines. Built in spec 031: nodes join through
invitations and approvals, and the third one brings the HA plan (below).
None of it is forced on; the topology planner recommends, a person
approves.

What it doesn't add yet (spec 031's Out):
- **Serendip itself stays one instance** (`serendipd` and its SQLite) on
  the **primary**, the node it runs on. If the primary is down, workloads
  on the other nodes keep running and Kubernetes keeps its quorum, but
  nothing can be managed until it's back (RP-171).
- **Platform services** (OpenBao, ThunderID, observability, OpenChoreo's
  control plane) keep one instance each on the primary, where their
  volumes are. New nodes run applications.
- **Volumes are local by default**, tied to one node: a Component with one
  can't move. Since spec 032 a volume can ask for replicated storage instead,
  with the optional `replicatedstorage` package, and its app then starts again
  on another node (`storage.md`). PostgreSQL HA comes later.
- So **no Environment is `ha`**: availability is reported per layer
  (below) and every Environment says `single-instance` with the reason.
- **The platform's names point at the primary** (spec 034): `D` and `*.D`
  are records to one of its addresses, so if it stops, the console,
  sign-in and every app stop answering by name, whatever the other nodes
  run. The HTTPS setting's `SingleNodeEndpoints` condition says so once a
  second node runs (RP-309). Under ServiceLB every node answers on 80 and
  443 too, not only the primary (RP-303); nothing names them.

### standard-5 — what it enables (partly built)

Adds dedicated workload capacity: control-plane nodes are scheduling-biased
toward platform services, workload nodes toward applications (soft
preference, not a hard constraint — if a workload node dies, Kubernetes can
still reschedule onto control-plane nodes). This is also the point at which
Rancher becomes worth enabling, since there is now a real reason to think in
terms of managed clusters rather than one cluster.

Since spec 031 the planner recommends a 4th node and later ones as
workers, so five nodes are three members and two workers. The scheduling
bias isn't built (spec 031 Out 9), and no plan is made for five members.

### private-cloud (design-stage) — intended scope

Splits infrastructure into a Kubernetes cluster (apps, CI/CD) and a
Harvester/KubeVirt cluster (VMs), both under Rancher. Not implemented; see
Open questions.

## Upgrade paths between profiles

Nodes are added one at a time; the topology planner recomputes
recommendations after every addition rather than requiring a fixed jump:

1. **1 node** → `edge-1`. Adding a 2nd node keeps one control-plane
   member: the planner recommends it as a worker and says why (two
   members would stop if either were lost, worse than one).
2. **3rd node arrives** → the planner offers the **HA plan** (the first
   node's datastore converted to embedded etcd, three control-plane
   members) and "worker only" beside it. This is the first real upgrade,
   `edge-1`/2-node → `small-3`, and it's a reviewable plan, never applied
   silently. The two are alternatives: once the plan is approved and
   starts, the machine's own join request is settled (Overtaken), and a
   join approved anyway isn't executed while the plan holds the machine
   (T028 live).
3. **4th node and later** → recommended as workers (three control-plane
   members is the target, not "more is better"): `small-3` →
   `standard-5`.
4. **6th+ node / private-cloud** → design-stage; the intended trigger is
   "sufficient capacity exists to justify a dedicated compute/VM cluster
   rather than growing the existing one," at which point Rancher registers a
   second (Harvester) cluster alongside the first.

Going down works the same way: removing a member that leaves an even
count makes the planner propose `PlanDown` (demote or remove one more),
and a cluster can go back to one node. It stays on etcd then (Out 8).

## Joining a node (spec 031, ADR 0029)

```
Owner (or Node Onboarding) creates an invitation → one-line command on the machine
  → curl checks the agent channel's key against the pin in the command (spec 034)
  → install script fetches serendip-agent from the primary over TLS (SHA-256 checked)
  → agent redeems the code: a Node in Requested, a per-node credential
  → agent reports hardware, environment and preflight results
  → compatibility + recommended role (core/topology)
  → the server files a join Approval; a person decides (always)
  → worker: the primary's agent makes a 30-min join token, the new agent joins
    (or the HA plan, for the 3rd machine)
  → Joined once the cluster shows the node Ready
```

- **Three paths:** *adopt* (a machine already in the cluster, such as
  the first node: no install; the one running `serendipd` becomes the
  **primary**), *join as a worker*, and *join as a control-plane member*
  (only as a plan step).
- **Compatibility** (each a finding with a code and a message): Linux
  with systemd, x86-64 or arm64, memory (2 GB worker, 4 GB member), free
  disk (20 GB), the CNI's minimum kernel, no K3s already present unless
  adopting, the primary's 6443 reachable from the chosen address, and
  the primary's subnet for a member. Blocking findings mean no approval
  is offered. Minimums and ports: `profiles/small-3/README.md`.
- **Settings match the cluster:** a joining server gets the primary's
  K3s version and server flags (network ranges, `--disable*`, secrets
  encryption, the CNI's settings); a worker gets the version. A later
  difference on any node is a `SettingsDrift` condition, not fixed
  automatically.
- **Address:** the person approving confirms the address the node joins
  on (the LAN address is recommended; nodes across a WAN are out).
- **The channel is TLS** (spec 034), from the internal CA whatever the
  HTTPS setting: the command pins the channel's key (RP-304), the script
  carries the CA, and the agent trusts that CA alone. A channel with any
  other certificate is refused before the code is sent (T020 on Google
  Cloud). Agents that joined before move by themselves (RP-305;
  `operations.md`, "Turning on the agent channel").

## Topology planner behavior

The topology planner is a Serendip-native component (see `overview.md`
build list): `core/topology` (pure functions) and the planner reconciler
(`core/reconcile/topology.go`), run on every Node change:

```
Current topology → Desired topology (given policy + hardware) → Migration plan → Apply (with approval)
```

Concrete behavior:
- **Never auto-migrates.** A plan is a `TopologyPlan` with ordered steps
  (each with what it does, its risk and its check), `Proposed` with an
  `apply` Approval that only a person decides. One approval runs the
  whole plan.
- **Classifies new nodes** by their hardware and the cluster's state (the
  rules above); a person may pick the other role, and Serendip refuses
  only an even number of control-plane members as a planned end state.
- **Understands hardware heterogeneity**: it prefers SSD/NVMe and more
  memory for control-plane members, and demotes an unhealthy member, else
  the weakest, in `PlanDown`; never the primary.
- **Supersedes stale plans**: a plan records a digest of the inventory it
  was made from; a change makes a new one, and approving the old one
  fails as stale.
- **The HA plan's steps**, each checked before the next:
  1. snapshot the Kubernetes objects Serendip manages;
  2. back up the primary's datastore on the primary
     (`/var/lib/serendip-agent/backups/<time>-<operation>/`);
  3. convert it to embedded etcd (a restart);
  4. compare with the snapshot (a missing object stops the plan);
  5. refresh what ran through the conversion: the new datastore's
     revisions start below the old one's, so a client that kept running
     watches from a revision not reached yet and misses every change
     (spec 031 Amendment 2). Each other machine's K3s restarts, then
     every workload with a pod from before the conversion rolls out
     again, the system namespace first; a Service created now must
     resolve (RP-192);
  6. join the 3rd machine as a member;
  7. promote the 2nd: drain it, uninstall its worker, delete its node
     record, join it as a member;
  8. final check: three members, all Ready, every Deployment as before.

  Between 6 and 7 the cluster has two members for minutes (RP-186). A
  failed step stops the plan `Failed` with the step, the cluster's state
  and the backup's path; nothing is undone automatically
  (`operations.md`, "Restore after a failed datastore conversion").
- **The bundled ingress controller's removal** (spec 037, goal
  `removeBundledIngress`): proposed when the primary's `BundledIngress`
  condition is True (a cluster set up before spec 037), beside the other
  plans; it doesn't supersede them, and the runner starts one plan at a
  time. Steps: snapshot (the Gateway API definitions counted too),
  `claimDefinitions`, `disableBundledIngress` on each control-plane
  member with the primary last, compare, final check (the uninstall
  finished, the definitions Serendip's alone, every member's settings
  the primary's). `operations.md`, "The bundled ingress controller".
- **Setting machines up for replicated storage** (spec 032, goal
  `prepareReplicatedStorage`): proposed while the `replicatedstorage` package
  is installed and a healthy joined node's agent reports it isn't prepared.
  One step per node, beside the other plans. A node that joins later, or loses
  its setup, gets a new plan; so does a failed one. Nodes never asked before
  go first, then the least recently asked, so one that keeps failing can't
  block the others.
- **Settings a server join copies** are the primary's latest reported
  ones (its adoption, or this plan's step on it), so a member that joins
  after the removal gets `--disable=traefik` too.

## Choosing at setup (spec 033)

The setup wizard (`operations.md`, "Installing") shows the profile before
anything is installed:

- **The profiles are data:** `profiles/catalogue.json` lists `edge-1`,
  `small-3` and `standard-5`, each with `minNodes`, a summary, what it
  `lacks` in plain words (for `edge-1`: high availability, replicated
  storage, virtual machines; constitution 6) and the packages it
  recommends. The wizard recommends the largest profile whose `minNodes`
  the cluster's nodes reach, so a new install is `edge-1`, and a cluster
  that grows is offered the HA plan by the planner as before.
- **The fit** (`core/topology/fit.go`, pure): the nodes' allocatable memory
  added up, less the platform's measured idle use (1981 MiB on the first
  machine, 1731 MiB on each further one), less the ticked packages, must
  leave 1 GiB for apps. A package must also fit on the largest machine.
  Recommended packages start ticked while together they fit; one that
  doesn't fit, isn't measured or needs more nodes can't be ticked and
  says why. It's an estimate from the L480's idle figures (RP-290).
- **Choices made before `serendipd` started** (Kubernetes, the CNI) are
  shown as found, with how to change them: a reinstall.
- **`install.sh`'s floor:** it refuses a machine under 3.5 GiB of memory
  and warns under 7 GiB, before the wizard ever runs.

## Availability per layer

`GET /v1/availability` (CLI `serendip availability`, the Nodes screen,
the MCP tool `availability_get`) answers each layer on its own:

| Layer | Answer |
|---|---|
| Kubernetes control plane | single member, or N members tolerating (N−1)/2 failures (0 at 2) |
| Serendip control plane | single instance on the primary |
| Platform services | per workload: the nodes its ready replicas are on |
| Workloads | how many schedulable nodes can run them; Components tied to one node by a local volume, and those with one replica |
| Storage | always "local, tied to one node": the platform's own volumes are, even with the replicated storage package (RP-270). One app volume's copies are in its own `status.protection` |

A layer that couldn't be read is `unknown`, never guessed. Each
Environment's `availability` is `single-instance`, with the reason in its
`HighlyAvailable` condition. The platform's HTTPS names are reported on
the HTTPS setting instead (`SingleNodeEndpoints`, RP-309).

## Open questions

- `private-cloud` profile: node-count thresholds, exact Harvester
  integration shape, and whether it is one profile or several (private-cloud
  vs. multi-cluster vs. hybrid-cloud) are not decided — only the general
  direction is. Needs its own spec before implementation.
- Whether a `cloud` profile (managed Kubernetes, e.g. EKS/AKS, as the
  substrate instead of bare metal) is in scope at all was raised in the
  source discussion only as a long-term possibility, not committed.
- **Hardware tiers (maybe, to do).** The user recalls offering low,
  medium, high and custom spec installs. That isn't designed anywhere:
  the profiles above are topologies (node counts), not hardware sizes.
  - **One possible shape:** a hardware tier chosen within each topology,
    plus "custom". The tier would pick each package's resource-driven
    options. For example, edge-1 at low spec gets ADR 0021's plain
    Prometheus; a higher tier could get the metrics module as shipped,
    or SigNoz.
  - **Needs its own spec or ADR,** proposed for the user's approval
    before anything depends on it (noted 2026-11-14, spec 023).
