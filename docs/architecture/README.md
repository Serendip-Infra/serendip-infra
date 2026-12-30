# Architecture Documentation

Source of truth for Serendip Infra design. Each file should be readable
standalone in under ~5 minutes and contain decisions, not exploration.

## Files

| File | Contents | Status |
|------|----------|--------|
| `overview.md` | What Serendip is, positioning, the planes, build-vs-adopt table | Done |
| `resource-model.md` | Org → Team → Project, which owns Applications (→ Component → Build, spec 022) and Environments (→ Deployment, spec 020, ADR 0019); Site/Cluster/Node; Network/Database/Storage; Incident/Alert, and spec 024's AlertRule, Alert, NotificationChannel, SMTPServer and Heartbeat; spec 027's Template and TemplateVersion; spec 028's Incident and IncidentComment; spec 029's Investigation, IncidentConversation, IncidentMessage, AIConnection and AISettings. Fields, relationships, status conventions | Done |
| `capability-model.md` | Capability list, capability spec format, default providers per capability | Done |
| `provider-model.md` | Provider interface contracts (Go), registration, lifecycle, replacement, "bring your own capability"; the catalogue and its seeding, chosen at setup (spec 033) | Done |
| `deployment-profiles.md` | edge-1 / small-3 / standard-5 / private-cloud; what each enables; upgrade paths between them; topology planner behavior; choosing a profile and the fit at setup (spec 033) | Done |
| `networking.md` | The Networking capability (spec 025, ADR 0023): the CNI observed not installed, network facts, request visibility and the node guard, request metrics and traffic, connection records, traces and the `tracing` package, the three alert conditions | Done |
| `reconciliation.md` | Reconcile engine model: events, resync, failed-retry, early re-check (`RequeueAfter`), foundations re-ensure loop, degraded startup, readiness API | Done |
| `storage.md` | Apps' volumes, local or replicated, and what their status says; backup vaults, backups, schedules, retention, restores and finding a vault's backups (spec 032, ADRs 0002 and 0031); what isn't built | Done |
| `bootstrap-agent.md` | serendip-agent design: lives outside Kubernetes; hardware discovery, enrollment, bootstrap, emergency diagnostics; what `install.sh` runs (spec 033) | Done |
| `operations.md` | Installing: the one-command `install.sh`, the setup code and the setup wizard (spec 033, ADR 0033); protection of the platform's objects and break-glass (spec 035, ADR 0035); Alert → Incident → Diagnosis → Recommendation → Approval → Action → Verification → Postmortem lifecycle; alert rules, Alerts, channels, the webhook body and signature, the heartbeat (spec 024, ADR 0022; set-up guide in `../guides/alert-integrations.md`); Incidents, the correlator, the timeline and `serendip.incident.v1` (spec 028, ADR 0026); AI diagnosis (spec 029, ADR 0027); networking operations (CNI reinstall, flows, traces; spec 025); secrets encryption at rest and running secret variables (spec 026); workload identities, secret files, TLS to OpenBao and the workload audit (spec 036, ADR 0030); SLO/error budgets; change intelligence | Done |
| `ai-operations.md` | Severity-based autonomy matrix, approval engine, what context AI receives, MCP surface (the `serendip` CLI, `serendip mcp`, `/mcp`; spec 021, ADRs 0017 and 0018; reference in `../cli-and-mcp.md`); AI diagnosis: Investigations, run sessions, the built-in runner, chat and the postmortem draft (spec 029, ADR 0027; set-up guide in `../guides/ai-diagnosis.md`) | Done |
| `identity.md` | Three identities (human, platform, workload); workload identity abstraction over Entra/Keycloak/Thunder/ServiceAccount, and the system-assigned identity built in spec 036 (ADR 0030); subjects and groups for authorization; agent identities; CLI sign-in and delegated AI assistants (`Via`); the first administrator chosen at setup (spec 033); people and groups managed from Serendip, blocking and signing out everywhere, Serendip's own credential and ThunderID's private console (spec 040, ADR 0037; guide in `../guides/people-and-groups.md`) | Done |
| `application-platform.md` | The Application Platform capability on OpenChoreo: object mapping, conditions, exposure, and spec 020's environments, Deployments, promotion, runtime view, schemas, dependencies, platform view and packages, spec 026's secret variables, spec 036's workload identity, secret files and the `secretfiles` package, spec 032's volumes, and spec 035's protection of its objects (ADRs 0005, 0010, 0019, 0024, 0030, 0035) | Done |
| `templates.md` | Templates and their versions (spec 027, ADR 0025): parameters as JSON Schema, the body and its placeholders, checks at publish, preview and all-or-nothing create, `createdFrom`, the built-ins | Done |
| `approvals.md` | The `Approval` kind: a record for every destructive action, decided by policy unless it needs a person; phases, conditions, routes, who may decide, execution with stale checks, clean-up and verification, audit, the console (ADR 0016) | Done |
| `authorization.md` | Azure-RBAC model (ADR 0014): roles at scopes, inheritance, data actions, constrained delegation; enforcement in `api/authz.go`; evaluation; the `workload` principal and its rules (spec 036); bootstrap and break-glass; the setup code's `setup` actor and Finish (spec 033); the console's Access control (IAM); who may manage whom (spec 040) | Done |
| `secrets.md` | The Secrets capability on OpenBao (ADR 0009): init, unseal and re-unseal, credential custody, the `Secret` kind and value routes, deletes, audit; secret variables reaching workloads and the cluster's encryption at rest (spec 026, ADR 0024); TLS, Kubernetes auth and per-identity access, noticed workload writes, the opt-in workload audit and the access log, the network policy (spec 036, ADR 0030) | Done |

Extracted from the founding design discussions (`docs/raw/nexus.md`,
`docs/raw/other.md` — retained as historical source; the project was called
"Nexus" during those conversations and was renamed to Serendip Infra
afterward, so the raw files still say "Nexus" throughout). Each doc above
states decisions as decisions; unresolved items are called out in that
file's "Open questions" section rather than guessed at. A handful of
foundational default-provider choices (see `overview.md` and
`capability-model.md` Open questions) are flagged as candidates for their
own ADRs rather than assumed settled by this extraction.
