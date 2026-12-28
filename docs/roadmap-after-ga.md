# After v1 GA: the plan

Status: direction agreed by the user on 2026-12-13, after a review of
floci-az. This file gives the order and the shape of each item. Each item
still becomes a spec of its own, with its own epic, when its turn comes,
and goes through the usual spec → plan → tasks approval. Nothing here is
approved for implementation yet.

The road to GA, for context (`docs/PROGRESS.md`): specs 036 Workload
identity, 032 Storage for apps (volumes, backups, optional Longhorn), 033 Setup wizard, 034 HTTPS and 035 Hardening and
console gaps; then a code clean-up and spec 039, the pre-GA tightening
(its list: `docs/hardening-backlog.md`); then v1 GA.

**Added by the user on 2026-12-28:** platform updates (before GA, just
below), "Make permanent" and pipelines (in item 1), and the
infrastructure items 8 to 13. The order of 8 to 13 is proposed, not
decided, and so are the tools named in them.

## Before GA: platform updates

**What.** An **Updates** page (and API, CLI and MCP) that moves Serendip
and what it installs (ThunderID, OpenChoreo, OpenBao, kgateway, Cilium,
K3s, the packages) to newer versions. Azure analogue: AKS cluster
upgrades and planned maintenance. Before GA because people who run
Serendip themselves need security updates they can apply safely. It gets
its own spec.

- **Only tested sets.** Each Serendip release names the versions tested
  together. The page never offers whatever upstream released last. A
  security fix in a component is a new Serendip release, soon.
- **The order of an update:** what changes and what it interrupts, a
  person's approval, a platform backup, the update one component at a
  time, health checks after each. A failed check stops it and says so.
- **The way back is the backup** (spec 038). A Helm rollback isn't
  promised: a component's database may have moved on.
- **Settings survive** when they were made through Serendip, because
  they are desired state and applied again. Edits made around it
  (`kubectl`, Helm) aren't promised; ADR 0035 refuses most of them.
- **Tests, for every release:** a fresh install; an upgrade from each
  supported version with real data and changed settings; an update cut
  short; a restore. They lower the risk of a breaking change and don't
  remove it.
- **Several nodes:** one at a time, drained first, control plane first.
- It depends on signed, versioned releases, which are planned for after
  GA today: its spec has to pull that part forward.

## Decisions (the user, 2026-12-13)

1. **Apps use standard drivers and open protocols**: S3, PostgreSQL,
   Redis, AMQP or NATS, OIDC. They don't use the Azure SDKs. An app
   built for Serendip therefore runs on AWS, Azure or GCP's managed
   services with only a connection change, and back again. Serendip
   offers **no Azure data-plane compatibility**: no Blob API, no Key
   Vault API, no Service Bus API.
2. **No Azure Resource Manager (ARM) compatibility.** `azurerm`, `az` and
   Bicep don't target Serendip. Serendip gets its own Terraform/OpenTofu
   provider instead (item 1).
3. **The sweet spot.** Familiar, tried and tested comes from three
   places, and Serendip builds only the layer that joins them:

   | Layer | Comes from | Serendip's approach |
   |---|---|---|
   | What people see: resources, roles, lifecycle | Azure | Mirror Azure and name the analogue, as since spec 017 (a storage account shape with Storage Blob Data roles, a flexible server shape for PostgreSQL) |
   | The engine underneath | Years in production elsewhere | Adopt mature open-source engines through their operators (constitution 10) |
   | What the app's code talks to | The engine's own protocol | Open standards. For object storage that's AWS's S3 API, because every mature engine speaks it and only emulators speak Azure's Blob API |
   | How a workload gets access | Azure managed identity | Spec 036's workload identity plus role assignments, never shared connection strings |

4. **floci's code isn't ported**, except its Azure Policy evaluator
   (item 6). See "floci-az's code" below.

## The pattern every new capability follows

Items 3 to 5 each add a capability. Each one's spec covers:

- **The Azure analogue**, named, with the resource's shape and lifecycle
  taken from it. Departures from it are stated with the reason.
- **An adopted engine**, installed as a package through its operator,
  with its cost measured on the L480 before it's offered (constitution 4).
  A capability whose engine doesn't fit edge-1 says so and isn't offered
  there.
- **An `external` provider** for a managed service the user already pays
  for, such as Azure Database for PostgreSQL or Amazon RDS (constitution
  1, "bring your own").
- **Data roles for people and for workloads**, named after Azure's
  (Storage Blob Data Reader, for example). A workload's access comes from
  a role assignment on its spec 036 identity. Each capability adds its
  roles to the list a `workload` principal may hold.
- **Credentials that don't rest in the cluster store** where the engine
  allows it, so RP-096 doesn't return. The candidate for databases and
  caches is OpenBao's database secrets engine: short-lived users created
  on request, read by the workload through its spec 036 sign-in. This is
  HashiCorp Vault's established pattern. Confirm that OpenBao still
  ships the plugin needed, in that capability's spec.
- **Honest status** (constitution 6): single instance or replicated;
  backup shown as its own thing; and on one node, no store on the same
  cluster counted as a backup.
- **Every interface** (constitution 7): API, CLI, MCP, the console, and
  from item 1 on, a Terraform resource.
- **The on-demand mode** (item 2) where it's safe, and the reasons where
  it isn't.

## The order

### 1. Terraform/OpenTofu provider

**What.** `terraform-provider-serendip`, a Go program built on HashiCorp's
official plugin framework. It calls Serendip's REST API the way the CLI
does, so RBAC, approvals and audit apply unchanged. It's published to the
Terraform and OpenTofu registries.

**Why first.** It's how teams expect to manage infrastructure, and it
needs a stable API, which GA brings. Once it exists, every later
capability ships its Terraform resource inside its own spec, instead of
in a backlog.

**Scope, first version.** Projects, Environments, Applications,
Components, Deployments (with spec 036's identity), Secrets (metadata
only, plus a write-only value), role assignments, alert rules and
notification channels. Data sources for the platform and the packages.
Each resource's docs name its `azurerm` analogue, where there is one.

**A provider and modules aren't the same thing.**
- A **provider** teaches Terraform one API. This is the part Serendip
  builds, once.
- A **module** is a reusable bundle of resources written in HCL, such as
  "a web app with a database and a secret". Users write their own. The
  provider repo ships three to five examples, laid out after Microsoft's
  Azure Verified Modules conventions.

**Design points for its spec:**
- **Destructive operations need approval** (constitution 5). Either
  `terraform destroy` waits for the Approval, up to a timeout, or it stops
  with a clear "waiting for approval APR-…" message. The spec chooses
  which.
- **Asynchronous resources.** `apply` waits on the resource's conditions
  (Ready, or a named failure) and reports a failure in the condition's
  own words.
- **`terraform import`** for everything that already exists. IDs are
  Serendip's UUIDv7 IDs (ADR 0007).
- **Secrets.** A value is write-only and never read back into state.
  The docs warn that Terraform state can still hold any value the user
  passes in.
- **Audit.** Calls are recorded with the interface `terraform`. The
  provider sends `X-Serendip-Client: terraform`, and the API adds it to
  `declaredInterfaces` (`api/mcp_handler.go`), the list that holds `cli`
  and `mcp` today. As with those two, the label is declared and never a
  security boundary (spec 021 plan decision 7).
- **Where it lives.** Its own repository: the registry requires the
  `terraform-provider-<name>` naming. The plugin framework is a
  dependency of that repository only. An ADR records it, but
  `serendipd`'s footprint doesn't change.
- **Testing.** Acceptance tests against a kind cluster running
  `serendipd`, in CI.
- **Versioning.** Semver from the first release, which matches when
  Serendip's own releases start (after GA).

**"Make permanent"** (the user, 2026-12-28; a second step, once the
provider is out). Someone changes or creates a resource in the console
and wants the code to keep it.
- **What Terraform sees without it:** a change to a resource it manages
  shows as a diff, and the next `apply` undoes it. A resource made only
  in the console shows nothing at all until it's imported.
- **What it does:** writes the HCL, with an `import` block for a new
  resource, and opens a **pull request** on the Project's connected
  repository. It never pushes to the main branch: the team that owns the
  code reviews and merges. Its own permission, so an SRE team can hold it.
- **Hard part:** changing code people wrote (modules, variables, loops).
  First version: new resources in files of their own, and simple literal
  values. Anything else gets the diff to apply by hand, and says so.
- **Until it's merged** the resource is marked "not in code".

**Pipelines.** Examples for GitHub Actions and GitLab: `plan` on a pull
request, `apply` after the merge, a nightly drift check. Serendip builds
no pipeline engine (constitution 10). They sign in with federated
credentials (`docs/PRD.md`, "User-assigned identities"), not a stored key.

**Open for its spec:** whether to write an OpenAPI description of
Serendip's API first (none exists today) and generate part of the
provider from it, or to write the provider by hand. HashiCorp's OpenAPI
code generator was a tech preview; check its state then.

### 2. On-demand packages

**What.** A mode any package can use, so an add-on costs no memory while
it isn't needed. Its states are Not installed → Stopped → Running.
**Stopped** keeps the images and volumes on disk and uses no RAM. Azure
analogue: Container Apps scaling to zero (`minReplicas: 0`), and Start
and Stop on AKS and Container Apps.

**Step 1, with no new always-on component.** Start and stop from the API,
CLI, MCP, the console and Terraform, plus an optional auto-stop after N
idle minutes. It's desired state reconciled to 0 or 1 replicas
(constitution 3), recorded in the audit like any change. The builds
package could already sleep between builds.

**Step 2, only if step 1 isn't enough: wake on the first request.** This
needs a component in the request path that holds the request while the
package starts. Candidates: KEDA's HTTP add-on, and Sablier. Knative
Serving is too heavy for edge-1. The component's own always-on memory has
to cost less than it saves, so it's measured on the L480 first. Serendip
doesn't write its own: a component in the data path is an API gateway
(constitution 10).

**Rules:**
- **Never stop a package that something depends on.** Observability
  feeds alerts. Spec 036's secret-files package serves every pod that
  mounts files. The package reports who depends on it, and stopping is
  refused while anything does.
- **Databases and brokers get manual or scheduled stops,** not wake on
  request.
- **Cold-start times are measured and shown.** The status says "Stopped,
  starts in about N s", with N measured, not guessed (constitution 6).
- **Stopped isn't free.** The disk use stays and is shown.

### 3. Database: PostgreSQL

- **Azure analogue:** Azure Database for PostgreSQL flexible server: a
  server; its databases; firewall rules (here, network policy, spec 025);
  configurations (server parameters); high availability as an option;
  backups.
- **Engine:** CloudNativePG, already the catalogue's default
  (`capability-model.md`). It hasn't been built yet.
- **Access:** a workload identity with a database role gets a short-lived
  user, using the pattern described above. People get their own roles.
- **Honest status:** one node means one instance. Backups go to an
  object store off the node, which means an external S3 target until
  item 4 exists, and even then only if that store isn't on the same
  machine.
- **`external` provider:** a managed PostgreSQL (Azure, RDS).
- **Later:** MySQL, through an operator chosen in its own spec.

### 4. Object storage

- **Azure analogue:** a storage account with blob containers, and the
  roles Storage Blob Data Reader, Contributor and Owner.
- **Protocol:** S3. This is the one place where AWS's design is the
  better pick (decision 3).
- **Engine candidates:** Garage and SeaweedFS, measured on the L480.
  MinIO is AGPL, and its community edition's current state needs
  checking before it's considered.
- **Access:** per-workload keys, or S3's web-identity sign-in with the
  pod's token, depending on what the engine supports. Its spec decides.
- **Honest status:** a store on the same cluster isn't that cluster's
  backup (constitution 6).

### 5. Cache and messaging

- **Cache.** Azure analogue: Azure Cache for Redis, with its data access
  roles. Engine: Valkey (BSD, the Redis protocol).
- **Messaging.** Azure analogues: Service Bus (queues, topics and
  subscriptions) and Event Hubs (streams).
  - The candidates are NATS JetStream (light, written in Go, also speaks
    MQTT) and RabbitMQ (AMQP, very mature, heavier).
  - The protocol decides which client libraries apps use, so the spec
    chooses after measuring both on the L480.
  - Event Grid-style event routing waits until there's a need.

### 6. Azure Policy, ported from floci-az

**What.** Rules about what a resource may look like, as opposed to RBAC,
which decides who may act. Examples: deny images from outside our
registry, require a cost-centre tag, refuse public endpoints in
production. Azure analogue: Azure Policy (definitions, initiatives,
assignments at a scope, exemptions) and Policy Insights (compliance
states). Policy is on the constitution's "build" list (rule 10).

**The port.** floci-az's evaluator, about 3,000 lines of Java that use
only JSON parsing and the framework:
- `ArmExpressions.java` (1,120 lines)
- `PolicyEngine.java` (824)
- `PolicyRuleEvaluator.java` (440)
- `PolicyEvaluationRule.java` (395)
- `ResourceFields.java` (246)

These are under `services/policy/evaluation/`. It evaluates the `if`
condition's operators, `count`, and the effects `deny`, `audit`, `append`
and `disabled`. It ports to Go nearly line for line, with table-driven
tests taken from Azure's documented examples.
- **Licence.** floci-az is MIT. Ported files keep its copyright notice,
  and the provenance is recorded here and in `docs/build-vs-adopt.md`.
- **Serendip's own part:** the aliases, meaning which fields of each
  Serendip kind a rule can name. Also where evaluation runs: on every
  write, after authorization and before the store, with every effect
  that fires recorded in the audit.

### 7. Optional: floci as a dev/test package

For an app written against the Azure SDKs that has to run its dev or CI
Environment on Serendip anyway. This doesn't contradict decision 1,
because it never serves production.
- **Capability:** "cloud API emulation", named neutrally. floci-az is its
  provider, and floci (AWS) and floci-gcp could become more providers of
  the same capability.
- **Placement:** one instance per non-production Environment, reachable
  only inside the cluster (network policy).
- **Services:** only the ones floci runs in-process. There's no Docker
  socket on K3s, and Docker-in-Docker would need privileges. kubedock
  might bring the container-backed services later, after a POC.
- **Storage:** `hybrid` or `wal`, on a volume, always. floci's default
  `memory` mode would lose everything at each stop.
- **Status:** says plainly "emulator: no authentication, dev/test only".
  The package uses item 2's on-demand mode.

## Infrastructure: items 8 to 13 (added 2026-12-28, order proposed)

The aim (the user): what an SRE team expects from a cloud. The resource
and role shapes come from Azure, with floci-az's lists of properties and
OpenStack's services (Neutron, Octavia, Nova, Magnum) as references.
OpenStack itself isn't adopted: it's a second platform with its own
identity, database and message queue, far over Serendip's size.

These need more than one small laptop. Each spec measures its engine,
says which profiles can have it, and doesn't offer it elsewhere
(constitution 4 and 6). They follow "The pattern every new capability
follows" above.

### 8. The edge: load balancers and firewall

- **Azure analogues:** Load Balancer, Public IP, Application Gateway with
  WAF, Azure Firewall, DDoS protection, DNS zones.
- **Load balancer and public IPs.** Candidates: Cilium's own (address
  pools with L2 announcements or BGP; Cilium is already here), MetalLB,
  and a cloud's load balancer on rented machines.
- **Firewall.** Three layers: the machine (RP-167), the cluster (network
  policy, spec 025), and what leaves it (rules by name and address).
- **WAF and rate limits** at the gateway. Candidate: Coraza with the
  OWASP rules, or a CDN's (Cloudflare) as the `external` provider.
- **DNS records** written by Serendip. Candidate: external-dns.
- **DDoS:** Serendip can't absorb a large one. That needs a provider in
  front, and the docs say so.

### 9. Virtual networks

- **Azure analogues:** Virtual Network, subnets, network security groups,
  route tables, peering, NAT Gateway, Private Link, VPN Gateway, Bastion,
  Network Watcher.
- Projects are isolated already (spec 025). This adds networks people
  define, needed once there are VMs and clusters to put in them.
- **Candidates:** Kube-OVN (VPCs and subnets, near to Neutron's model)
  against Cilium plus Multus; WireGuard for the VPN. Running Kube-OVN
  means settling how it lives with Cilium, so a proof of concept is first.
- `resource-model.md` keeps the Network resource open for this spec.

### 10. Virtual machines

- **Azure analogue:** Virtual Machines, disks, images, snapshots, scale
  sets.
- **Engine:** KubeVirt. Harvester, the design docs' choice, is a whole
  operating system for a cluster of its own; KubeVirt alone can run on
  the machines there are. The spec compares them again. Serendip builds
  no hypervisor (PRD, non-goals).
- **Needs** hardware virtualization on the machines, and replicated
  storage for a VM to move between them.

### 11. SKS: managed Kubernetes clusters

- **Azure analogue:** AKS: a cluster, its node pools, versions and
  upgrades, and a kubeconfig that follows Serendip's roles.
- **Candidates:** Cluster API over item 10's VMs (clusters with machines
  of their own); Kamaji (control planes as pods); vCluster (light, shares
  the machines, weaker isolation, so for dev and test).
- **Needs** items 8, 9 and 10.

### 12. Resources in other clouds, and Crossplane

- **What:** a database, a bucket or a VM in AWS, Azure or GCP, made and
  seen in Serendip like a local one.
- **Crossplane or OpenTofu is decided here,** by a proof of concept that
  measures both. `capability-model.md` names Crossplane as the default,
  but no ADR decides it and it was never measured. For Serendip's own
  resources it isn't needed: Serendip's reconciler already does that job.
- Crossplane keeps reconciling and brings many clouds' APIs, for its
  controllers' memory. OpenTofu runs only when asked, and needs its state
  stored and its drift checked.

### 13. What an SRE team asks for next

Each is placed when its need is clear: autoscaling (Components, then
nodes), SLOs with error budgets, maintenance windows, runbooks (PRD),
on-call schedules, a second site and disaster recovery, quotas and
budgets, single sign-on from a company's directory, audit export to a
SIEM, shared images and a registry.

## Opening Serendip to the internet (serendipinfra.com)

Nothing is opened to the public before this list is done. Hosting other
people's workloads is Serendip Cloud: that also needs the PRD change and
the ADR on tenant isolation, metering and billing first (PRD, "Open
decisions").

- **Before it's reachable:** spec 039 done, above all the threat model
  (S11), limits on failed sign-ins (S1) and the exposure check (S9); a
  machine firewall (RP-167); the updates above; MFA for administrators.
- **At the edge:** a load balancer or CDN with a WAF and DDoS protection;
  only 443 open (80 to redirect); the Kubernetes API, SSH and ThunderID's
  console on a private network only.
- **Running it:** backups off the machines with a restore tried, alerts
  that reach a person, a status page, someone on call.
- **For the public:** privacy policy, terms, a security contact
  (`security.txt`), and an outside penetration test.
- **First step:** the private staging cluster in Google Cloud, with the
  real domain and test data only.

## Later, not placed in this order

- **Resource Graph-style queries:** floci-az's KQL subset is about 2,600
  lines (`services/resourcegraph/kql/`). Maybe, if Serendip's own queries
  turn out to need it.
- **Federation to clouds** for workload identity (spec 036, Out). This
  matters more now that apps can run on any cloud.
- **User-assigned identities** (spec 036, Out).
- **Runbooks and the HolmesGPT POC** (`docs/PRD.md`, "After v1 GA"). They
  aren't placed in this order yet.
- **Node pools** (`docs/PRD.md`, "Proposed specs"). Undecided whether it
  comes before or after GA.

## floci-az's code (reviewed 2026-12-13, commit `9385766`)

floci-az is a local Azure emulator for development, tests and CI. It's
Java on Quarkus, compiled to a native image, and serves about 35 Azure
APIs on one port. It's young: the AWS emulator (floci) started in
February 2026 and floci-az in April, and the whole family is Java. What's
mature is the Azure design that floci copies, not floci's code. Its main
sources are about 146,000 lines in 531 files, in three parts:

| Part | Lines (about) | What it is | Use for Serendip |
|---|---|---|---|
| Azure APIs over home-made engines: Search 19.9k, Blob 8.3k, Cosmos 7.6k, Service Bus 7.5k, IoT Hub 7.0k, Key Vault 4.3k, Monitor 3.8k, Table 2.6k, API Management 2.4k, Event Grid 1.9k, App Configuration 1.3k, Queue 1.2k, others | 70,000 | Stores in memory or on files, written for tests | None. Porting them would mean owning a database engine (constitution 10) |
| Resource shapes plus Docker container management around real engines: App Service 3.8k, SQL 3.0k, Event Hubs 2.7k, PostgreSQL 2.3k, MySQL 2.0k, Container Registry 2.0k, networking, MariaDB, Container Apps, VMs, Container Instances, Functions, AKS, Redis, `core/docker` 3.3k | 34,000 | `postgres`, `valkey`, `registry:2` and others, started through the Docker socket | A reference only: which properties Azure exposes for each resource. Serendip runs the engines through operators |
| Governance logic: ARM templates 7.1k, Policy 4.9k, Entra ID 4.1k, Resource Graph 3.5k, Graph 1.5k, Management Groups, Managed Identity, RBAC, Policy Insights, `core/arm` 3.2k | 30,000 | Pure logic | The Policy evaluator is ported (item 6), and KQL maybe later. Serendip already has identity (ThunderID), RBAC (spec 017), audit, and workload identity (spec 036) |

Reference data worth reading when a spec designs roles or resources:
`src/main/resources/azure/role-definitions.json` (Azure's built-in roles,
with their actions and data actions) and `providers.json`.

## Rejected

- **OpenStack as an engine.** See items 8 to 13: a reference only.
- **Porting floci's engines to Go.** That's a database engine of our own
  (constitution 10), and immature.
- **ARM compatibility.** It would mean tracking a large, changing API
  forever. floci needed a whole test suite just to keep `azurerm`
  working.
- **Azure data-plane APIs over mature engines** (a Blob API over an S3
  store, a Key Vault API over OpenBao). Decision 1 makes them
  unnecessary.
- **Knative Serving for scale to zero on edge-1.** Too heavy.
- **Docker-in-Docker for floci's container-backed services.** It needs
  privileged pods, right after the security tightening.
