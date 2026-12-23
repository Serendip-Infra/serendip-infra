# Overview

Serendip Infra is an open-source, self-hostable **platform operating system**:
one control layer (resource model, capability/provider registries,
reconciliation, AI operations) over composable OSS infrastructure. It gives a
small team the operational capabilities of a cloud provider — identity,
secrets, networking, storage, observability, incident management, API
management — without cloud-provider scale or cost.

Positioning: *"an open-source, self-hostable platform operating system for
running applications, infrastructure, and DevOps operations on your own
hardware or cloud."* Not "an AWS/Azure clone" — that framing sets the wrong
expectations (billing, regions, IAM parity). The relevant story is **"from
three old laptops to a multi-node private cloud, without reinstalling."**

Reference deployment target and hardware-scaling story live in
`deployment-profiles.md`. This file covers what Serendip *is* and how its
scope is split between what we build and what we adopt.

## Design principle

> Serendip defines capabilities. It chooses a default implementation for
> each. Users can replace any implementation ("bring your own capability").

This is constitution rule 1 (capability first, vendor second) applied at the
product level. See `capability-model.md` and `provider-model.md` for the
mechanics.

## The planes

Serendip is organized into logical planes. Each plane maps loosely to a
`core/`, `api/`, `agent/`, or `providers/` package group — see the repo
`CLAUDE.md` for the literal directory layout.

| Plane | Owns | Serendip-native or adopted |
|---|---|---|
| Experience | Web UI, CLI, API, MCP — one resource model behind all four (constitution 7) | Native |
| Control | Resource model, capability/provider registries, resource graph, reconciliation, policy, RBAC, audit, event bus | Native |
| Identity & Security | Human/platform/workload identity, secrets, PKI, certificates | Adopted providers behind a native abstraction — see `identity.md` |
| Application Platform | Application/component deployment, GitOps, build/registry | Adopted providers behind a native abstraction |
| Infrastructure | Cluster lifecycle, networking, compute/VM, storage provisioning | Adopted providers behind a native abstraction |
| Observability | Logs, metrics, traces, dashboards | Adopted providers, OpenTelemetry as the common collection layer |
| Operations | Incidents, alerts, SLOs, runbooks, postmortems, change intelligence | Native — see `operations.md`. Alerts are built (spec 024, ADR 0022), and Incidents (spec 028, ADR 0026) |
| AI Operations | Diagnosis, recommendation, approval-gated action | Native — see `ai-operations.md`. Diagnosis and recommendation are built (spec 029, ADR 0027): an Investigation any agent fills in, read-only by the server; a person applies |

## Build vs. adopt

Scope discipline (constitution 10) is the filter: build only what is
genuinely Serendip-specific; adopt everything else.

### Build ourselves (Serendip-native)

Resource model · capability registry · provider registry · resource graph ·
reconciliation engine · policy engine · RBAC model · audit model · event bus ·
installer/profile engine · topology planner · bootstrap agent · incident
correlation engine · AI operations engine · AI approval system · unified UI ·
CLI · MCP · unified API.

The installer, as built (spec 033, ADR 0033): a one-command `install.sh`
installs K3s and `serendipd`, and a new `serendipd` waits behind a setup
gate until a person confirms the setup wizard's choices
(`operations.md`, "Installing").

### Adopt (default OSS dependencies, one per capability)

| Capability | Default provider | Notes |
|---|---|---|
| Kubernetes distribution | K3s | ADR 0001 |
| Application platform | OpenChoreo | Application/component deployment, GitOps. ADR 0005 |
| Builds from source (optional package) | OpenChoreo's workflow plane, `registry:2` | Dockerfile builds into a local registry; installable only with its measured cost. Spec 022, ADR 0020 |
| Cluster management (multi-cluster) | Rancher | Enabled once useful (3+ nodes / multi-cluster); not required at edge-1 |
| Infrastructure provisioning | Crossplane | Composition/reconciliation engine for non-K8s infra |
| Identity | Thunder | Go-based, avoids the Java-heavy WSO2 Identity Server / Keycloak footprint. ADR 0006 |
| Secrets / PKI | OpenBao | Secrets, encryption, dynamic credentials, PKI |
| GitOps delivery | Argo (CD/Workflows) | |
| Networking (CNI) | Cilium | |
| Gateway / ingress | kgateway | Gateway API implementation |
| Certificates | cert-manager | |
| Telemetry collection | OpenTelemetry | Common pipe regardless of backend |
| Observability backend | OpenObserve (logs), plain Prometheus (metrics) | Through OpenChoreo's adapters; chosen by measurement (ADR 0021) |
| Primary storage | local-path; Longhorn as an optional package | Local by default at every size, replicated per volume from 3 nodes. ADR 0002, spec 032 |
| Volume backups | restic, to an S3-compatible store | Runs only during a backup or restore. ADR 0031 |
| Database (user workloads) | CloudNativePG (PostgreSQL) | Distinct from the control plane's own SQLite store (ADR 0003) |
| VM/compute (later) | Harvester (KubeVirt) | Not v1 — see `deployment-profiles.md` |
| AI inference (optional package) | None bundled; llama.cpp's `llama-server` offered on a GPU with ≥ 6 GiB free | Any OpenAI-compatible endpoint, or a person's own Claude Code. ADR 0027 |

### Optional integrations (bring-your-own-capability, never required)

WSO2 API Manager (advanced API management), GitHub/GitLab/Jenkins (external
CI), external Kubernetes, AWS/Azure/GCP, ServiceNow/Jira/PagerDuty, Zammad/GLPI
(ticketing/ITSM), an already-running observability stack, an already-running
identity provider.

### Explicitly out of scope (constitution 10)

Serendip does not build a database engine, a Kubernetes distribution, a
secrets engine, a metrics TSDB, a service mesh, a Git server, a CI engine, an
API gateway, or a VM hypervisor. It integrates those.

## Open questions

- ~~Observability backend default~~ — resolved: all three were measured
  on a simulated T470 (spec 023 T003). OpenObserve for logs and plain
  Prometheus for metrics was the lightest by a wide margin (ADR 0021).
- ~~OpenChoreo and Thunder defaults lacked dedicated ADRs~~ — resolved:
  see ADR 0005 (OpenChoreo) and ADR 0006 (Thunder). Both carry explicit
  risk/fallback conditions rather than being unconditional.
- ~~AI inference backend~~ — resolved: ADR 0027 (spec 029) picks none.
  Any agent fills in an Investigation; the built-in runner uses any
  OpenAI-compatible endpoint (`ai-operations.md`).
