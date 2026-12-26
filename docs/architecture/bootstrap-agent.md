# Bootstrap agent (serendip-agent)

`serendip-agent` is a single static Go binary that lives on the host
**outside Kubernetes**. It is the answer to a specific problem: if the
Serendip control plane itself runs on Kubernetes, and Kubernetes breaks,
nothing running inside the cluster can fix it. Something has to exist below
that layer.

Implementation rules are in `agent/CLAUDE.md`; this document covers the
design rationale and responsibilities.

## Why it must live outside Kubernetes

```
Linux
├── serendip-agent        (outside Kubernetes)
└── Kubernetes
     └── Serendip platform (control plane, providers, ...)
```

The agent assumes only a general-purpose Linux host — this is also why K3s
was chosen over Talos for v1 (ADR 0001): Talos's immutable, API-only model
would remove the general-purpose host the agent needs for diagnostics and
recovery.

## Responsibilities

1. **Hardware discovery** — CPU, RAM, disks (type: NVMe/SSD/HDD, size),
   network interfaces, virtualization support, GPU. Read-only, always safe.
2. **Environment discovery** — OS, IP addresses, DNS, internet connectivity,
   whether a Kubernetes install already exists on the host.
3. **Node identity** — establishes a stable identity for the machine before
   it's part of any cluster.
4. **Bootstrap** — installs and configures K3s (ADR 0001) on a fresh node,
   using hardware/environment discovery to pick a recommended profile
   (`deployment-profiles.md`) rather than assuming one.
5. **Cluster enrollment (join)** — a new node's agent is pointed at an
   existing Serendip control endpoint by an invitation and requests to
   join; the platform reports back hardware compatibility and a
   recommended role (control-plane vs. worker) before a person approves.
   Built in spec 031 (below).
6. **Health reporting** — reports node-level health independent of whether
   the Kubernetes API server on that node is reachable. Built in spec 031:
   a heartbeat every 30 s.
7. **Low-level upgrades** — K3s version upgrades, OS-level changes. Not
   built (spec 031 Out 7).
8. **Emergency diagnostics** — collects logs and state even when the cluster
   control plane is down, so a human (or, later, AI within the safety
   hierarchy below) has something to diagnose with.

## Bootstrap flow (first node)

```
Hardware discovery → Environment discovery → Recommended profile
  → Install K3s → Install Serendip control plane
```

The installer does not blindly apply a fixed set of Helm charts; it
calculates a recommended profile from what it discovers (e.g. a single
16-32GB-RAM machine with one disk recommends `edge-1` with HA, distributed
storage, and VM infrastructure explicitly marked unavailable — constitution
6).

**As built (spec 033):** `install.sh` (`operations.md`, "Installing") runs
the first two arrows' checks itself (OS, architecture, memory, disk, ports),
installs the agent with the other binaries, and runs `serendip-agent
bootstrap` (Cilium by default, `--cni default` for Flannel) to install K3s.
It then installs `serendipd` as a service, which waits for setup. The
recommended profile is the setup wizard's to show, from the nodes
`serendipd` reads (`deployment-profiles.md`, "Choosing at setup"), and
the platform is installed only after a person confirms in the wizard. The
script doesn't adopt the machine as a resident agent or turn on the agent
channel: the wizard links to Nodes for that (spec 031, below).

## Enrollment flow (additional nodes)

```
an invitation's command runs on the new node
  → install script downloads serendip-agent from the primary, checks it
  → serendip-agent join redeems the invitation (a Node, a credential)
  → serendip-agent.service starts `run`, which reports hardware,
    environment and preflight results to the control plane
  → control plane returns compatibility + recommended role
  → a person approves the join (or the HA plan)
  → the agent runs the approved join; the topology planner
    incorporates the node (deployment-profiles.md)
```

Detail in "Spec 031: the resident agent" below and in
`deployment-profiles.md`, "Joining a node".

## Safety hierarchy

The bootstrap agent is the "physical OS" leaf of Serendip's safety hierarchy
(constitution 5):

```
AI / Console → Serendip API → Policy → Controllers → Provider → Kubernetes/Harvester/AWS
                                                    → Bootstrap Agent → Physical OS
```

AI never gets direct host access. All host mutations (installing K3s,
formatting a disk, joining a node) are explicit agent subcommands guarded by
`--confirm`, or, in the resident mode (spec 031), typed operations each
created by an executed Approval or an approved plan step; discovery and
diagnostics are always safe and read-only (`agent/CLAUDE.md`). This mirrors constitution 5's rule that destructive
operations always require an explicit approval object, even from a human via
the API.

## Constraints (from agent/CLAUDE.md)

- Zero heavy dependencies; CGO-free build; runs on a bare Debian/Ubuntu host.
- Must function when the cluster is down — never assumes the API server
  exists.
- Target: <30MB binary, <50MB RSS idle (consistent with constitution 4's
  lightweight-by-default posture).

## Spec 031: the resident agent (ADR 0029)

Subcommands: `discover`, `register`, `bootstrap` (specs 004, 005, 025,
026), and since spec 031 `join` and `run`.

- **Install.** The invitation's one-line command (`curl -fsSL --insecure
  --pinnedpubkey 'sha256//<pin>' https://<primary>:<port>/agent/install.sh
  | sudo sh -s -- <code>`) fetches the script from `serendipd`'s agent
  channel (`SERENDIP_AGENT_ADDR`), over TLS with the channel's key pinned
  (spec 034 plan decision 9, RP-304). The script carries the internal CA.
  It downloads the agent for the machine's architecture trusting that CA
  alone, checks its SHA-256, runs `serendip-agent join` with the code and
  the CA, then installs and starts `serendip-agent.service`
  (`agent/install/`). Re-running the command installs a newer agent and
  keeps the credential; there's no self-update.
- **`join`** checks the CA against the SHA-256 the script names
  (`--ca-file`, `--ca-sha256`), redeems the code (`POST /agent/join`, https
  only) and keeps the node's ID, credential and the CA (`ca.pem`) in
  `/var/lib/serendip-agent/` (0700; files 0600). From then on the CA is the
  channel's only trust root, and the channel's certificate must name its
  address. It changes nothing else on the host. A refused code is explained
  on the machine (used, expired, revoked, unknown) through
  `/agent/join/status`, which takes only the code's hash.
- **`run`** (the unit, as root, `Restart=always`): a heartbeat every 30 s
  (load, memory, disk, K3s's state, and on a control-plane member etcd's
  local metrics from `127.0.0.1:2381`); the first report (hardware,
  environment, preflight, the cluster's settings on the primary, the
  local `serendipd`'s instance ID); operations polled every 10 s while
  busy, 30 s otherwise, one at a time, with progress lines and a result.
  It needs nothing from the Kubernetes API to keep going.
- **Operations** (`agent/ops/`, a fixed set): `adopt`, `issueJoinToken`,
  `readServerToken`, `joinWorker`, `joinServer`, `backupDatastore`,
  `convertDatastore`, `restartCluster`, `leave`, and since spec 037
  `disableBundledIngress`, and since spec 032 `prepareReplicatedStorage`.
  Each is idempotent where it can be; one
  claimed before a crash is verified on the next start, never run again
  blindly. Both joins carry the primary's reported settings
  (`settings`): a server join takes them as flags; either join on a
  Cilium cluster (`cni=cilium`) first writes and applies the same sysctl
  file as `bootstrap --cni cilium` (bug #527, RP-195).
- **`disableBundledIngress`** (spec 037, a step of the
  `removeBundledIngress` plan): on a control-plane member only (refused
  on a worker: `--disable` is a server setting), it writes the same
  drop-in as `bootstrap`, restarts `k3s` unless its current run started
  after the drop-in was written (read as Unix seconds from `systemctl
  show`; unknown means restart), waits for the unit and the node Ready,
  and returns the K3s settings read afresh. A later config file that
  replaces the `disable` list fails it, with the settings it read. The
  Node's reported settings follow the latest `adopt` or
  `disableBundledIngress` result, so drift checks and a later server
  join see `disable=traefik`.
- **`prepareReplicatedStorage`** (spec 032, a step of the plan with the
  same name): sets any node up for the replicated storage package. It loads
  `iscsi_tcp` (now and through `/etc/modules-load.d/60-serendip-storage.conf`),
  starts `iscsid` now and at every boot, and gives `multipathd` an exception in
  `/etc/multipath/conf.d/60-serendip-storage.conf`. The exception names only
  the storage's own devices (vendor `IET`, product `VIRTUAL-DISK`), so a
  machine's real multipath disks keep working. Each part is changed only where
  it isn't as needed: a second run changes nothing, and the result says so. It
  doesn't install packages: without `open-iscsi` it fails before touching
  anything, and names the command. The agent's report says whether the machine
  is prepared (`replicatedStorage`), from a few small files on each heartbeat.
- **Consent.** In `run` the consent for a host change is the executed
  Approval (or approved plan step) that created the operation; the agent
  never invents one and runs no free-form command (RP-175). The manual
  subcommands keep `--confirm`.
- **Secrets.** Join tokens arrive only in an operation's claim answer,
  once, and are blanked from progress, results, errors and logs. A
  worker never holds the server token (checked on disk in T026).
- **Stopping.** Three 401s in a row (a revoked credential) stop `run`
  with exit status 3, which the unit doesn't restart. A stop gives a
  running operation 60 s to finish (`TimeoutStopSec=90`). RP-180.
- **Leaving.** `leave` runs K3s's uninstaller for the node's role, then
  clears Cilium's leftovers (`operations.md`); it refuses on the machine
  that runs `serendipd`.

**The audit gap below is closed for these operations:** each one is a
`NodeOperation` with its approval, progress and result, written through
the store and audited as `node:<name>`. `bootstrap` and the manual
subcommands still leave no audit record.

## Open questions

- None outstanding beyond implementation detail (exact CLI subcommand
  surface, discovery output schema) — those belong in the agent's own spec,
  not this document.

**Breadcrumb from spec 004** (discovery/identity/self-registration
slice, `agent/discover`+`agent/identity`+`agent/client`): environment
discovery (responsibility #2 above — OS, IP addresses, DNS servers,
internet reachability) has real, tested code now, but **nowhere to send
it** — `core/resource.NodeStatus` only ever modeled hardware facts
(CPU/memory/disk/network), not environment facts. The discovered values
are printed by `serendip-agent discover` for a human to see but aren't
sent by `register`, since there's no `NodeStatus` field for them. This
was flagged as a known gap in spec 004's plan.md, not an oversight —
worth resolving whenever `resource-model.md`'s still-unresolved Network
resource gets designed, or by extending `NodeStatus` directly, whichever
turns out to fit better once there's a real consumer for these facts
(e.g. the topology planner, when a future spec builds full enrollment).
**Resolved in spec 031:** `NodeStatus.report` carries the OS, kernel,
addresses and preflight results from the resident agent's report.

**Breadcrumb from spec 005** (the actual K3s install/uninstall,
`agent/bootstrap`): responsibility #4 ("Bootstrap — installs and
configures K3s") is now real, using K3s's own defaults (Traefik,
ServiceLB, local-storage, Flannel all left enabled) rather than
pre-disabling them in favor of Serendip's eventual choices (kgateway,
Cilium, Longhorn/local-path) — those providers don't exist yet, and
disabling their K3s equivalents first would leave a bootstrapped
cluster with no gateway/storage/networking at all in the meantime.
**Real cost worth knowing about**: swapping Flannel for Cilium later
likely means a fresh cluster, not a live migration — K3s's CNI choice
is effectively fixed at install time. Whichever future spec introduces
the Cilium provider should plan for a re-bootstrap, not assume an
in-place network swap is available. Verified end-to-end on a real
(disposable) Linux host: install, `Ready` node, and the official
uninstall script all behave as K3s's own documentation describes — no
Serendip-specific surprises in either direction.
**Since spec 037, Traefik is the exception:** `bootstrap` writes
`/etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml`
(`disable+: [traefik]`) before K3s installs (with the CNI's manifests,
in one `prepare` step; `--dry-run` prints it), so a new primary never
installs it. Its CRD chart claimed the Gateway API definitions Serendip
installs itself (bug #515; ADR 0011, "Amendment"). ServiceLB,
local-storage and the rest keep K3s's defaults.

**Spec 025: the CNI is chosen here** (ADR 0023, `networking.md`).
`serendip-agent bootstrap --cni cilium|default`, `cilium` the default:
- **`cilium`:** K3s gets `--flannel-backend=none
  --disable-network-policy` (in `INSTALL_K3S_EXEC`), and after the
  install script downloads, the agent writes a K3s `HelmChart`
  (`bootstrap: true`, so its Job runs on the host network before any
  CNI) to `/var/lib/rancher/k3s/server/manifests/serendip/cilium.yaml`:
  chart `cilium` 1.20.5 from `helm.cilium.io` with
  `agent/bootstrap/cilium-values.yaml`. K3s's own Helm controller
  installs it; the agent has no Helm. The values are a copy of the
  `cilium` provider's, kept identical by `TestCiliumCopyMatchesProvider`.
  It also writes `/etc/sysctl.d/60-serendip-cilium.conf`
  (`net.ipv4.conf.all.accept_local = 1`) and applies it at once: with
  `src_valid_mark` on (Tailscale, wg-quick), Cilium's L7 proxy
  redirects are otherwise dropped as martians (bug #527, RP-195).
- **`default`:** K3s's Flannel and its policy controller, as before.
- A kernel older than Cilium's documented minimum is a warning, not a
  refusal. `--dry-run` prints the flags, the manifest and the sysctl
  file. `--cni default` removes a sysctl file an earlier run left.
- The node is NotReady until Cilium runs, and first boot fetches the
  chart and images from the internet (about 7 minutes on a home link
  with no cache), so `--timeout` defaults to 10 minutes with `cilium`
  (5 with `default`; RP-083).
- Changing the CNI later is a reinstall (`operations.md`,
  "Networking"). `k3s-uninstall.sh` leaves Cilium's links, BPF maps,
  iptables rules and CNI files behind; the clean-up (delete three files,
  then reboot) is in `operations.md` (RP-083).

**Spec 026: secrets encryption is on.** With either CNI, K3s gets
`--secrets-encryption` (first in `INSTALL_K3S_EXEC`), so Secrets rest
AES-CBC-encrypted in its datastore under a key K3s keeps in
`/var/lib/rancher/k3s/server/cred/`. The key is on the same disk: this
protects a copied datastore, not a stolen disk. The secrets provider
reports it from the API server's storage metrics (`secrets.md`,
"Encryption at rest in the cluster"; bug #403). A running server keeps its flags until the installer
is run again on it; `operations.md` gives the steps to turn encryption on
for an existing one. Why it matters: secret variables (ADR 0024) rest
in the cluster as plain Secrets (RP-096).

**Known gap, not an oversight**: no `core/audit` record exists for a
bootstrap/uninstall action — `core/audit` is wired into `api/`
middleware and `core/reconcile`'s engine (request-scoped, DB-backed),
neither of which is architecturally reachable from a standalone,
pre-cluster host action with no control-plane database in reach yet.
Worth resolving whenever a "report bootstrap outcome to the control
plane" flow is designed (a natural extension of spec 004's `register`,
once there's a control plane to report to at bootstrap time) — not a
gap this spec's `api/`/`core/`-untouched scope could have closed.
