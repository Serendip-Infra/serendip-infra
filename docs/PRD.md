# Serendip Infra — Product Requirements Document

Living document. This is the "why are we building this and what does done
look like" anchor — read it first in any new session, alongside
`docs/PROGRESS.md` (current state) and `docs/constitution.md`
(non-negotiable rules). Update this file when scope, sequencing, or defaults
change; don't let it drift from reality the way the founding conversation
docs (`docs/raw/`, local-only) did before extraction.

## One-liner

An open-source, self-hostable platform operating system: one control layer
(resource model, capability/provider registries, reconciliation, AI
operations) over composable OSS infra, running on hardware as small as a
single old laptop and scaling to a multi-node private cloud without
reinstalling. Full framing: `docs/architecture/overview.md`.

## Who this is for

- **Right now**: solo builder (the user), validating the architecture on
  the dev machine and a first real node (a ThinkPad L480, since
  2026-11-28) on the way to v1 GA.
- **Next**: a small team / early customer pilot (per the original roadmap,
  targeted ~month 6-7 for hands-on-keyboard use, ~month 2 onward for visible
  demos) running real workloads on Serendip-managed infrastructure.
- **Eventually**: anyone who wants cloud-provider-shaped operational
  capability (identity, secrets, storage, observability, incidents, AI ops)
  on hardware they own, without adopting a specific vendor's stack.

## Hardware: development machine vs. reference/target hardware

Two different machines, two different jobs — do not conflate them:

| | Development / POC machine | Reference / target hardware |
|---|---|---|
| Spec | RTX 4060, Ryzen 7, 32GB RAM (current, in use now) | ThinkPad T470-class: i5-6th gen, 16-32GB RAM (constitution rule 4) |
| Role | Build and validate the full stack fast, with headroom to spare, before spending money on laptops | What Serendip must actually ship well on — the honesty check |
| Status | Available today | The first node, a ThinkPad L480 (i5-8250U, 8 GB), arrived 2026-11-28 and has run edge-1 since (`profiles/edge-1/bench/results/2026-11-28-l480/`). It is close to, not exactly, the T470 target. More nodes come after it |

This does **not** relax constitution rule 4. Every RSS/CPU budget, every
`profiles/*/bench/` requirement, every "benchmark before this becomes a
default" gate in ADR 0005 (OpenChoreo) and ADR 0006 (Thunder) still targets
T470-class hardware and stays unresolved until measured on one. The dev
machine's abundant headroom is exactly why it's *not* evidence of fitness —
something can run fine on a 4060/32GB box and still be unshippable on a
T470. Its job is to let the full stack (OpenChoreo, Thunder, OpenBao,
Longhorn, CloudNativePG, observability backend, everything) come up
end-to-end and be iterated on quickly, so the T470 purchase is informed by
a working system, not a bet.

**Sequencing implication**: Phase 3 of the original roadmap ("edge-1 on
real iron") is the trigger to buy the first T470 — not before. Until then,
all `profiles/*/bench/` entries stay empty/TODO and no capability's
resource-footprint claim (Thunder's "lighter than Keycloak", OpenChoreo's
RAM need) is to be reported to a user as verified, per constitution rule 6.

## POC scope — what "done, go buy the T470s" looks like

The POC is the Foundation + Bootstrap Agent phases (roadmap Phases 0-2) plus
enough of Phase 3's provider set to prove the architecture end-to-end on the
dev machine, run as a single-node install (`edge-1` topology, just not on
`edge-1`-class hardware yet):

1. `serendipd` control plane running: resource model (Org→Project→
   Environment→Application), capability/provider registries, reconciliation
   engine, audit — spec 001 (+ 002 API, 003 reconciler).
2. `serendip-agent` bootstraps a K3s node (can be a VM on the dev machine)
   — spec 004 (discovery/identity/self-registration) + spec 005 (the
   actual K3s install/uninstall). Originally attributed to spec 004
   alone; corrected once spec 005 planning found spec 004 had
   explicitly deferred the install step itself.
3. At least one real provider live per required capability so the loop is
   genuine, not stubbed: Identity (Thunder, ADR 0006), Secrets (OpenBao),
   Application Platform (OpenChoreo, ADR 0005), Storage (local-path),
   Gateway (kgateway).
4. A demo application deployed end-to-end through the Serendip API, with
   honest capability reporting (constitution rule 6) throughout.
5. The full loop demonstrated at least once: declare desired state → API →
   reconciliation → provider → verification → audit record.

This POC does **not** need to prove hardware fitness — that's what the
T470 phase is for. It needs to prove the *architecture* (capability/
provider abstraction, reconciliation, provider swap without code change,
per `provider-model.md`'s stated acceptance bar).

## Default providers — chosen, not fixed

The defaults below are the author's picks for the POC and initial ship,
each backed by an ADR. They are **defaults, not the only option** — see
"Setup wizard philosophy" below.

| Capability | Default | ADR |
|---|---|---|
| Kubernetes | K3s | 0001 |
| Storage | local-path; Longhorn optional, per volume, from 3 nodes | 0002 |
| Volume backups | restic, to an S3-compatible store | 0031 |
| Control-plane stack | Go + embedded SQLite | 0003 |
| Application Platform | OpenChoreo | 0005 |
| Identity | Thunder (ThunderID, `asgardeo/thunder`) | 0006 |

Full capability catalog (including capabilities without a dedicated ADR
yet — Secrets/OpenBao, Networking/Cilium, Gateway/kgateway, etc.):
`docs/architecture/capability-model.md`.

## Setup wizard philosophy

The installer/setup wizard presents each required capability with a
**recommended default, clearly labeled as a recommendation**, plus the
other registered providers as selectable alternatives — never a forced
single choice. E.g.:

```
Identity provider:
  ● Thunder (recommended) — lightweight, Go-native, fits edge-1 hardware
  ○ Keycloak — mature, heavier (JVM); better fit from small-3 up
  ○ External OIDC — bring your own (Entra ID, existing Keycloak, ...)
```

This is a direct product-level expression of constitution rule 1 ("bring
your own capability") and the registry mechanics in `provider-model.md`
("switching a capability's active provider is a registry configuration
change, not a code change") — the wizard UI/UX must not hardcode assumption
that the recommended default is the only path. This applies to every
required capability in the catalog, not just Identity/Application Platform.

## Non-goals (see constitution rule 10 for the authoritative list)

Serendip does not build a database engine, a Kubernetes distribution, a
secrets engine, a metrics TSDB, a service mesh, a Git server, a CI engine,
an API gateway, or a VM hypervisor.

## Roadmap

See `docs/PROGRESS.md` for current phase and status. Phase structure
(original estimates assumed near-full-time solo dev on real hardware from
day one — now adjusted for dev-machine-first POC sequencing, see Hardware
section above):

0. Setup & architecture freeze
1. Foundation (resource model, registries, reconciliation) — specs 001-003
2. Bootstrap agent — spec 004
3. POC validation on dev machine (this replaces "edge-1 on real iron" as
   the immediate next milestone; the T470 phase happens after POC succeeds)
3b. edge-1 on real iron (first T470 purchased here)
4. Identity/secrets hardening + 3-node story (small-3)
5. Observability + operations (AI diagnosis, incident lifecycle)
6. Application platform depth + customer pilot

### Proposed specs, not yet placed

- **Node pools** (now drafted as `specs/041-node-pools-and-cluster-access/`;
  the user, 2026-12-12, during spec 031's T028): name
  groups of machines and their purpose, such as control-plane members,
  **platform workers** (the platform's own services) and **application
  workers** (Components), and place each kind of workload on its pool
  (labels and taints set by Serendip, scheduling set per package and per
  Component). Example asked for: 3 control-plane members + 2 platform
  workers + 2 application workers. Its plans would also cover T028's F7:
  promoting workers that have already joined, which no plan does today.
  Machines on another network (a cloud) are out of its scope: they need
  a cluster network that reaches every node (Tailscale or a VPN), its own
  decision. Whether it lands before or after v1 GA is undecided.
- **People and sign-in, part 2** (`specs/040-people-and-sign-in/spec.md`):
  Google and GitHub, several accounts per person, company domains and
  passkeys. It waits for a stable ThunderID 2.0, whose date isn't known.
- **Roles for one environment or one app** (the user, 2026-12-30, on the
  staging walk): a role for one environment name across every project, or
  for one app in one environment. It changes the role model, so it's its own
  spec, with a clickable mockup first.
- **The zero-touch installer** (the user, 2026-11-28; proposed in spec 033,
  2026-12-22). A wiped laptop or mini PC sets itself up when it's started
  from a Serendip install USB: an Ubuntu Server `autoinstall` that formats
  the disk, enables SSH and runs spec 033's `install.sh`, which then
  bootstraps a first machine or asks to join an existing one. PXE from the
  first node is the alternative for larger sites; it would suit the private
  cloud profile. A join still waits for a person's approval (constitution
  5). Spec 033 covers everything after the OS is installed. Whether it
  lands before or after v1 GA is undecided.
- **User-assigned identities and federated credentials** (the user,
  2026-12-13, split out of spec 036). Builds on spec 036's
  system-assigned workload identity:
  - **`ManagedIdentity`**, a resource in a Project with its own
    lifecycle (Azure's user-assigned managed identity). It can be
    shared by several Deployments, and its role assignments can be made
    before anything is deployed. A Deployment can hold `SystemAssigned`,
    `UserAssigned` or both.
  - **Federated identity credentials** on it (issuer, subject and
    audience), so a token from GitHub Actions, another cluster or
    another OIDC issuer can act as the identity.
  - **Workloads calling Serendip's API** with their identity (a managed
    identity calling ARM), under the agent guardrails.

  Microsoft recommends user-assigned identities when access must exist
  before deployment and for replicated resources. It comes before the
  after-GA Terraform provider, which needs it. Whether it lands before
  or after v1 GA is undecided.

### After v1 GA (planned epics)

**The order after GA** (the user, 2026-12-13; each item's detail is in
`docs/roadmap-after-ga.md`):

1. A Terraform/OpenTofu provider for Serendip's API. From then on, each
   new capability ships its Terraform resource in its own spec.
2. On-demand packages: Stopped / Running and auto-stop, so an add-on uses
   no memory while it isn't needed.
3. Database: PostgreSQL, shaped like Azure's flexible server, on
   CloudNativePG.
4. Object storage: the S3 protocol, shaped like Azure's storage account.
5. Cache (Valkey) and messaging (NATS or RabbitMQ, chosen in that spec).
6. Azure Policy, with its evaluator ported to Go from floci-az (MIT).
7. Optional: floci-az as a dev/test package, for apps written against the
   Azure SDKs.

**Added by the user on 2026-12-28** (order agreed):
- **Before GA:** platform updates from the console, tested sets only.
- **With item 1:** "Make permanent" (a console change becomes a pull
  request on the Terraform code) and pipeline examples.
- **8** the edge (load balancers, firewall, WAF, DNS), **9** virtual
  networks, **10** virtual machines, **11** SKS (managed Kubernetes
  clusters), **12** resources in other clouds, where Crossplane is
  decided, **13** what an SRE team asks for next.
- **Opening serendipinfra.com** has a list of its own in that file.

**Behind that order** (the same review of floci-az):
- Apps use standard drivers and open protocols, not the Azure SDKs.
- Serendip doesn't emulate Azure's APIs, neither ARM nor the data planes.
- Serendip takes Azure's resource and role shapes, runs mature
  open-source engines, and gives workloads access through spec 036's
  workload identity.

The two epics below aren't placed in that order yet.

- **Runbooks** (the autonomy matrix's SEV2 row, `ai-operations.md`):
  structured, referenceable procedures that recommendations point at,
  and pre-approved execution of them. It includes **read-only diagnostic
  runbooks**: pre-approved scripts (a DNS lookup, a connection check, a
  query plan) that an investigation may ask Serendip to run and read
  the output of. The AI never writes or runs a script of its own
  (constitution 5; the user's decision, 2026-12-03, during spec 029).
  Routine maintenance with a threshold stays a scheduled job, not AI.
- **HolmesGPT** as an external runner: a proof of concept on hardware
  with power to spare (spec 029, Out).

## Open decisions to keep visible (do not silently resolve)

- **Deployment model: Serendip Cloud (SaaS) and self-hosted** (the
  user, 2026-12-05). Both are intended. Self-hosted is the priority, and
  SaaS isn't scheduled. Before any SaaS work, this needs a PRD change and
  an ADR covering:
  - the model, chosen once at provisioning or signup, never a runtime
    switch;
  - tenant isolation;
  - metering and billing.

  Spec 030 keeps the cost boundary for it: operator costs exist only at
  `/`. See "Serendip Cloud: future requirements" in
  `specs/030-cost-and-delivery-insights/spec.md`.
- Observability backend (OpenObserve vs. SigNoz vs. OpenSearch) — pending
  T470 benchmark, per `overview.md` and `capability-model.md`.
- ~~AI inference backend/model~~ — resolved by ADR 0027 (spec 029,
  2026-12): none is bundled. An Investigation is filled in by any agent:
  a person's own Claude Code (the plugin or the watcher) or the built-in
  runner against any OpenAI-compatible endpoint; the local-model package
  is offered only on a GPU with ≥ 6 GiB free. Still open under it: the
  GPU tier's speed (RP-130), and the subscription terms for unattended
  runs (RP-128). See `ai-operations.md`.
- Thunder re-check: hit v1.0.0 on 2026-08-15 (see ADR 0006) — has zero
  field track record as of POC start. Watch for the fallback triggers ADR
  0006 defines before treating it as settled long-term.
- OpenChoreo RAM budget on T470-class hardware — unverified until Phase 3b
  benchmarking (ADR 0005).
- `private-cloud` profile — design-stage only, not scoped, see
  `deployment-profiles.md` Open questions.
