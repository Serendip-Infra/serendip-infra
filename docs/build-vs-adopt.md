# Built, adopted, rejected

What Serendip builds itself, what it adopts from other projects, and what
it considered and turned down, with the reason and where the decision is
recorded. Constitution rule 10 sets the frame: Serendip builds the control
layer (resource model, registries, reconciliation, policy, audit, the
console, CLI and MCP) and integrates everything else.

- **Add a row** whenever a spec adopts something, rejects an alternative
  worth remembering, or decides to build instead of adopt.
- **A reversal gets a new row,** linking the old one, which stays.
- **Accepted risks and costs** of these choices live in
  `docs/risk-register.md`.

Last updated: 2026-12-11.

## Built (Serendip's own code)

| What | Why built, not adopted | Where |
|---|---|---|
| Resource model, graph, store | The core of the product; nothing off the shelf fits the capability model | Spec 001, ADR 0003 |
| HTTP API | Standard library `net/http`; a framework buys little | Spec 002 |
| Reconciliation engine | Small, single goroutine, sized for edge-1 | Spec 003, spec 014 |
| Bootstrap agent | Node enrolment outside Kubernetes | Spec 004, spec 005 |
| Kubernetes client | A small REST client; `client-go` is too heavy (constitution 4) | Spec 006 |
| Port-forward over WebSocket | Stdlib client for the identity provider's management channel; Service proxy and in-cluster helpers rejected | ADR 0015 |
| OIDC verification | Stdlib JWT and JWKS (RS256, ES256) | Spec 015 |
| Authorization (Azure-style RBAC) | Serendip's own policy engine; the model is Azure's | Spec 017, ADR 0014 |
| Approvals | Every destructive action's record, decided by policy or a person | Spec 019, ADR 0016 |
| Web console | React and Vite, our own design system, two runtime dependencies | Spec 016, ADR 0012 |
| OpenChoreo portal features | Rebuilt in our console instead of Backstage | Spec 020 |
| CLI | `cmd/serendip`, a client of the API | Spec 021 |
| Operation catalogue | `api/catalog`: one list of actions the CLI and MCP both build from, with a route parity test | Spec 021 |
| Benchmark harness | `cmd/bench-edge1` | Spec 013 |
| Pipeline enforcement | The platform doesn't check promotion order, so Serendip does (`resource.AdmitRelease`) on every deploy and promotion | Spec 020, ADR 0019 |
| Releases and bindings | Serendip writes every release and binding with the platform's auto-deploy off: one writer per binding, and Serendip's overrides never compete with it | Spec 020, ADR 0019 |
| Log following | NDJSON over `fetch`, with caps, idle and maximum timers; the console reconnects | Spec 020 plan decision 8 |
| JSON Schema validation | `core/jsonschema`: the platform's schemas use 7 keywords. It's about 300 lines of stdlib, fails closed on anything else, and refuses unknown settings the platform would silently drop | Spec 020 T008 |
| A branch's head commit | `providers/internal/gitremote`: one `GET info/refs` over Git's smart HTTP, parsed as pkt-lines (protocol v0). It's about 200 lines of stdlib, HTTPS only, and it downloads no objects | Spec 022 plan decision 7, T006 |
| The build workflow (`serendip-dockerfile`) | One `ClusterWorkflow` of Serendip's own: check out, `podman build`, push, output the image and commit. Serendip reads the image from the run and releases it itself, so upstream's `generate-workload` step and its ExternalSecrets aren't needed | Spec 022 plan decision 1, ADR 0020 |
| Build runs as a resource kind (`Build`) | A trigger is a store create, so audited and reconciled like any change; history outlives the plane's 1 h runs; an agent's trigger takes the same policy path | Spec 022 plan decision 5, ADR 0020 |
| A Git credential for one run | The build reconciler reads it through the Secrets capability and copies it into a plain Secret for that run only, deleted when the run ends (RP-050) | Spec 022 plan decision 3, T015 |
| Background package jobs | `core/reconcile/packagejob.go`: a package's install or removal runs beside the reconcile loop, one per package, bounded at 30 min, because Helm's `--wait` outlives a 10 s reconcile (RP-045) | Spec 022 T013 |
| Store-level uniqueness | `resources.unique_key` with `UNIQUE (kind, unique_key)`, closing RP-033 | Spec 022 plan decision 9, T003 |
| Alert evaluation (`core/reconcile/alerts.go`) and delivery (`delivery.go`) | OpenChoreo's path needs the Prometheus Operator and Alertmanager ADR 0021 removed, and its Observer would be a second alert store and sender; fixed conditions polled by `serendipd` cost +4.2 mcores for 200 rules (RP-080). Design from WSO2 cs-tools (folding, a separate retrying delivery loop, digests) | Spec 024, ADR 0022 |
| The notification sender (`core/notify`): Telegram, SMTP, the signed `serendip.alert.v1` webhook, the heartbeat | A handful of HTTPS POSTs and one SMTP send, standard library only, through one client that checks every dialed address (SSRF). No library or product does that check for us | Spec 024 plan decision 5, ADR 0022 |
| Request metrics, traffic and connection-record reads (spec 025 T006) | Serendip's own PromQL on Hubble's metrics, joined to the pods by UID, and SQL on OpenObserve for the records. OpenChoreo's `metric=http` has no p95 and doesn't define "unsuccessful" as 5xx, which the alert conditions use, so the chart and the alert would disagree; Hubble relay (gRPC) was rejected in the plan | Spec 025 plan decisions 7–9, T006 |
| Trace reads, and the trace collector's config (spec 025 T007) | SQL on OpenObserve's traces stream, scoped by the identity columns the collector attests; a collector config of Serendip's own that keeps an allow-list of resource attributes, drops `service.*` span attributes and attributes the pod by its connection. The module's adapter can't scope by UIDs or names, and its shipped config trusts what a span says of itself | Spec 025 plan decisions 10 and 12, T001, T007 |
| Request visibility and the node metrics guard (spec 025 T004, T014) | A `CiliumNetworkPolicy` per Component that copies OpenChoreo's NetworkPolicy peers and adds an HTTP rule, so Envoy sees requests without widening isolation; and one deny-only cluster-wide policy closing Cilium's node metrics ports to workloads. Cilium has no observe-only L7 mode since the visibility annotation went | Spec 025 plan decision 4, T004, T014, RP-082, RP-091 |
| Networking facts (`cilium`, `external` providers) | Detection of the running CNI from `kube-system`, its policy enforcement, pod ranges and drift from Serendip's values; nothing upstream reports these in one place | Spec 025 plan decisions 1–3, ADR 0023 |
| Secret variables' delivery (`<component>-secret-env`) | Serendip reads the value from the Secrets capability and server-side applies one plain Secret per Deployment; the component type adds it with `envFrom`, and a metadata-only version annotation rolls the pods. Only the name and version reach OpenChoreo. Nothing new runs in the cluster (spec 026 T010) | Spec 026 plan decision 1, ADR 0024, RP-096 |
| Templates (`Template`, `TemplateVersion`), substitution and the all-or-nothing create | Nothing upstream makes Serendip resources: Backstage's and OpenChoreo's scaffolders call `openchoreo-api`. Reuses `core/jsonschema` and `SchemaForm` for parameters, the handlers' admission over a pending view, and one store transaction (`Atomically`) | Spec 027 plan, ADR 0025 |
| Re-unsealing OpenBao after its pod restarts | The provider unseals with the stored key when a call finds it sealed, at most every 10 s; auto-unseal needs a KMS or transit seal edge-1 doesn't have | Spec 026 T012, ADR 0009 (amended) |
| Incidents (`Incident`, `IncidentComment`), the correlator and the timeline | `capability-model.md` makes Incidents native. Microsoft Sentinel's incident is the model (severity, status, owner, classification, numbers, comments, grouping on the rule, the Responder role), plus a Resolved step and a postmortem. The timeline is read from the audit log Serendip already keeps (RP-116), and notifications reuse spec 024's delivery loop. No ITSM product runs for it | Spec 028, ADR 0026 |
| AI diagnosis (`Investigation`, run sessions, report validation, `IncidentConversation`) | No agent enforces Serendip's RBAC, audit and read-only runs, or knows its Incidents and timeline. Any agent fills in the record through the API; the server keeps the run read-only and checks its evidence. Report shape from OpenChoreo's SRE agent; Azure Monitor's investigation is the model | Spec 029, ADR 0027 |
| The built-in runner (`investigate.Runner`) and the OpenAI-compatible client (`providers/ai/openaicompat`) | A few hundred lines of standard library against `/chat/completions` (streaming, tool calls), so any local, LAN or hosted endpoint works; an SDK would be a dependency for one route | Spec 029 plan decision 8, ADR 0027 |
| Cost insights (`core/cost`, `core/cost/analysis`, the cost collector, `InsightsSettings`, `Expense`, `Budget`) | Entered expenses priced over sampled requests, in integer micro-units, with reconciled shares and labelled figures. On-premises hardware has no bill to read, and cost must work without the optional observability package. Azure Cost Management is the model (cost analysis, budgets, forecast); idle as a line and on-premises node pricing come from OpenCost | Spec 030, ADR 0028 |
| Delivery insights (`core/delivery`, delivery records) | DORA-aligned metrics from records the API opens and the Deployment reconciler advances, with two failure measures kept apart. OpenChoreo's portal had them through Backstage, which spec 020 rejected | Spec 030, ADR 0028 |
| Budget evaluation and its notifications | An hourly pass on the cost collector's goroutine, sent through spec 024's delivery loop as `serendip.budget.v1`; no new loop or sender | Spec 030 plan decision 21, T022, RP-163 |
| The cost charts (`DailyBars`, `BudgetMeter`) | Plain SVG from the design tokens, like `MetricChart` | Spec 030 plan decision 22, RP-164 |
| The agent's host operations (`agent/ops`: adopt, join token, worker join, leave) and its K3s settings reader | Thin steps around K3s's own tools, which are adopted: `get.k3s.io` installs, `k3s token create` makes join tokens, K3s's uninstallers remove it. Built: reading the settings (a unit's `ExecStart` and the few YAML forms K3s's config takes, behind an allowlist; a YAML library would be a dependency for that), and clearing Cilium's leftovers (an `iptables-restore --noflush` delta) | Spec 031 T014, RP-181 |
| The Compute provider's drain (`providers/compute/kubernetes`: cordon, one eviction pass, local volumes, workload placement, a managed-object snapshot) | `kubectl drain` and client-go's `drain` package do the same, but client-go is a dependency (and an ADR) for a few REST calls, and shelling out to `kubectl` needs a binary on the host and reports in text. The Eviction API itself is adopted: it keeps PodDisruptionBudgets | Spec 031 T017, RP-183 |
| Node enrolment and the resident agent (`JoinInvitation`, the node credential and Node Agent role, `NodeOperation`, the agent channel, `serendip-agent join`/`run`) | Azure Arc's model (an onboarding script, a role to onboard, a pulling agent with a per-machine identity) on Serendip's own RBAC, approvals and audit; no off-the-shelf agent knows them. Standard library only | Spec 031, ADR 0029 |
| The topology planner and plan runner (`core/topology`, `TopologyPlan`) | Recommendations, the HA and `PlanDown` plans and availability per layer as pure functions; a plan runs one checked step at a time through the agents. Nothing upstream plans K3s's control-plane membership | Spec 031 plan decisions 11 and 14, RP-186 |
| Removing K3s's bundled Traefik from a running cluster (the `removeBundledIngress` plan, `ClaimGatewayDefinitions`, the agent's `disableBundledIngress`) | K3s's own `--disable` and its addon uninstall are adopted; built: the claim of the Gateway API definitions before the uninstall (Helm's `keep` policy, ownership marks removed), the per-member restart as plan steps, the checks | Spec 037, ADR 0011 amendment, RP-193 |
| The agent's server join, datastore backup and conversion (`agent/ops`) | K3s's own installer and `cluster-init` restart are adopted; built: the stop-copy-start backup with a manifest, and the checks that the join really joined (T001: an empty token starts a second one-node cluster that looks healthy) | Spec 031 T015, RP-182 |

## Adopted (other projects, integrated)

| What | For | Where | Notes |
|---|---|---|---|
| K3s | Compute (Kubernetes) | ADR 0001 | Bootstrap distribution |
| Go, SQLite (`modernc.org/sqlite`) | Language, default store | ADR 0003 | Pure Go, no CGO |
| `google/uuid` | Resource IDs (UUIDv7) | ADR 0007 | |
| `sigs.k8s.io/yaml` | Kubeconfig parsing | ADR 0008 | |
| OpenChoreo (control and data planes) | Application platform | ADR 0005 | Driven through its CRDs directly, not its API (spec 020) |
| `helm` (shelled out) | Installing OpenChoreo | ADR 0010 | Per-capability exception |
| ThunderID | Identity (OIDC) | ADR 0006 | Also the agent issuer in WSO2 Agent Manager (spec 018). Its token exchange (RFC 8693) carries a person's assistant (spec 021) |
| OpenBao | Secrets and PKI | ADR 0009 | |
| kgateway | Gateway | ADR 0011 | |
| local-path provisioner | Storage (edge-1) | ADR 0002 | Longhorn at 3 nodes |
| cert-manager | OpenChoreo dependency | Spec 010 | |
| WSO2 Agent Manager | AI agent identities (POC, beside Serendip) | Spec 018 | Not part of edge-1 |
| OpenChoreo's workflow plane (chart `1.3.1`, with Argo Workflows) | Builds from source (the optional `build` package) | Spec 022, ADR 0020 | Argo is a cluster component the chart brings, not a Go dependency. Installed with the minimal Argo CRDs (RP-046); they outlive removal (RP-039) |
| `registry:2` (CNCF `distribution`) | Storing built images | Spec 022 plan decision 2 | Hand-built Deployment with `hostNetwork`, pulled through `localhost`, so single-node (RP-041) |
| `podman` (upstream's `podman-runner` image) | Building a Dockerfile inside the run | Spec 022 plan decision 1 | Privileged, without user namespaces on kind (RP-038) |
| MCP Go SDK (`modelcontextprotocol/go-sdk` v1.8.0) | MCP protocol (stdio and streamable HTTP) | ADR 0017, spec 021 | Chosen over hand-written, to avoid maintaining protocol churn ourselves. 9 modules, at most +2.4 MB; confined to `mcp/` (its `golang.org/x/sys` is also used directly by the CLI for an owner-only folder ACL on Windows) |
| OpenObserve, via OpenChoreo's logs-openobserve module 0.8.0 | Log store and collector (Fluent Bit) | ADR 0021, spec 023 | Fluent Bit runs off the host network on Serendip's copy of the chart's config (T014, RP-064, RP-065), adopted rather than written: one edit to the chart's render. The lightest of three measured: about 0.4 GB of disk a day at the test load. Telemetry off, 3-day retention; its search slows as data grows (RP-055) |
| Plain Prometheus (`prometheus-community/prometheus` 29.47.2), with the metrics module's adapter only | Metrics store | ADR 0021, spec 023 | In place of the module's kube-prometheus-stack: about 450 MiB less at idle and no CRDs. Serendip's values must keep matching the adapter (RP-056) |
| Telegram's Bot API (`sendMessage`, `getUpdates`) | Alert notifications, as a protocol | Spec 024, ADR 0022 | Free; cards with a URL button, resolutions threaded as replies. The bot token is the whole credential (RP-069) |
| SMTP relays (Gmail app password, Brevo; any STARTTLS or implicit-TLS relay) | Alert email, as a protocol | Spec 024 plan decision 6 | No mail server on the laptop. Content leaves the machine (RP-070) |
| A signed JSON webhook (`serendip.alert.v1`, HMAC-SHA256) | The integration point for every other channel | Spec 024, `operations.md` | Serendip's own format, the GitHub/Stripe-style signature |
| Cilium 1.20.5 (chart `cilium/cilium`), kube-proxy kept | Networking (CNI), edge-1's default (`serendip-agent bootstrap --cni cilium`) | ADR 0023, spec 025 | Installed by the install path, never by `serendipd` (observed). Measured on the simulated T470: +443 MiB, +92 mcores at idle (RP-089). Envoy's retries and path normalization off (RP-081). `--cni default` keeps K3s's Flannel |
| Hubble's metrics (`httpV2`, `drop`, `flow`) and its static flow exporter (a file on the node, tailed by the logs package's Fluent Bit) | Request metrics, traffic and connection records | Spec 025 plan decisions 7 and 9, T001, T006 | Exporter filtered to drops and new connections at Components, masked and aggregated per minute: about 7.5 MiB a day. Relay and UI off |
| OpenChoreo's tracing module (`observability-tracing-openobserve` 0.3.2), its OTel Collector only | Trace collection (the `tracing` package) | Spec 025 plan decision 10, T007 | Writes to the logs package's OpenObserve; its bundled store, its adapter and its tail sampling are off; Serendip's collector config (above) |
| K3s's own secrets encryption (`--secrets-encryption`, AES-CBC) | Encrypting cluster Secrets at rest on agent installs | Spec 026 plan decision 9, ADR 0024 | On by default for new installs, read back from the API server's storage-transformation metrics (bug #403; the node annotation `k3s.io/encryption-config-hash` never changes, so it was dropped). The key is on the same disk (RP-096). Existing installs: `operations.md` |
| healthchecks.io, Uptime Kuma (heartbeat monitors); n8n, Node-RED, Apprise API (webhook relays) | Suggested outside tools, **not dependencies** | `docs/guides/alert-integrations.md` | Nothing installed or bundled. Gatus needs a relay: its push wants a bearer header the heartbeat can't send |
| llama.cpp's `llama-server` (MIT, image pinned by digest) | The local-model package (`providers/ai/llamacpp`), offered only at the `fitsUseful` tier (a GPU with ≥ 6 GiB free) | Spec 029 plan decision 14, ADR 0027 | One binary, OpenAI-compatible, unloads when idle (keeps up to ~400 MiB, RP-131). CPU-only T470-class nodes measured too slow (RP-130). Model: Gemma 4 E4B, Qwen3.5 4B as fallback (both Apache-2.0, checked in T001) |
| Claude Code (the person's own), as a runner | The plugin (`plugins/serendip/`) on demand, and the opt-in watcher (`serendip investigate --watch`) | Spec 029 plan decisions 6 and 7, ADR 0027 | **Not a dependency**: nothing bundled; it runs under the person's own subscription and roles. Data leaves the machine (RP-123); plan limits (RP-127); terms grey area for unattended use (RP-128); CLI churn (RP-132) |
| OpenChoreo's SRE-agent report shape (`agents/sre-agent/openapi.yaml`) | The Investigation report: `high`/`medium`/`low` causes, excluded causes, the path, `noRootCauseIdentified` with an outcome, recommendation states | Spec 029 plan decision 1 | Adopted as design only; the agent itself is rejected (below) |
| K3s's embedded etcd, its SQLite → etcd conversion (`cluster-init`) and its bootstrap tokens (`k3s token create --ttl`) | Control-plane HA at three nodes; worker join tokens | ADR 0001, spec 031 T001 | T001: the conversion kept every object with the same UIDs; deleting a member's Kubernetes Node removes its etcd member; bootstrap tokens join workers only, so a server join reads the server token for an approved plan step (RP-182). Etcd's local metrics (`127.0.0.1:2381`) read for membership |

## Rejected (considered and turned down)

| What | Instead | Why | Where |
|---|---|---|---|
| Backstage (OpenChoreo's portal) | Our own console | Up to 2 GiB and hundreds of Node packages, and it would call OpenChoreo's API directly, bypassing Serendip's RBAC, approvals and audit | Spec 020 |
| OpenChoreo's API (`openchoreo-api`) as Serendip's path | The Kubernetes API, directly | A new admin credential, a second authorization layer, and extra hops; it's closed to all pods (RP-018) | Spec 020 plan decision 3, ADR 0019 |
| OpenChoreo's `occ` CLI and MCP | Serendip's CLI and MCP | They bypass Serendip's RBAC, approvals and audit; an admin-only escape hatch is deferred | Spec 021 |
| `client-go` | Our small REST client | Weight (constitution 4) | Spec 006 |
| `go-git`, or shelling out to `git ls-remote`, for auto-build's head check | `gitremote` | A large dependency, or a host binary, for one read of a ref list | Spec 022 T006 |
| OpenChoreo's sample `ClusterWorkflow`s (`dockerfile-builder`; Paketo, GCP and Ballerina buildpacks) with `generate-workload` | Serendip's own `serendip-dockerfile` | They write a Workload from the run and pull credentials through ExternalSecrets; Serendip releases the image itself. Buildpacks are a later spec | Spec 022 plan decision 1 |
| External Secrets Operator (ESO) for build credentials | A per-run Secret copy from the Secrets capability | A fourth component with its own CRDs and pods to keep current, for a copy ESO would make anyway | Spec 022 plan decision 3, ADR 0020 |
| Webhooks for auto-build | Polling the branch head every 5 min over smart HTTP | A laptop behind NAT has no public URL, and OpenChoreo's webhook endpoint sits behind `openchoreo-api`, which Serendip doesn't use. Revisit with public ingress | Spec 022 plan decision 7 |
| Argo's full CRDs (the chart default) | The chart's minimal CRDs | kube-apiserver idled ~550 MiB higher, and every Helm run downloaded them from GitHub | Spec 022 T013, RP-046 |
| Service proxy, or an in-cluster helper, for the identity provider's management API | In-process port-forward | The proxy strips `Authorization`; a helper is another image to maintain | ADR 0015 |
| SPDY-over-WebSocket port-forward (KEP-4006) | Legacy WebSocket mode | Needs a SPDY implementation (RP-004 watches this) | ADR 0015 |
| A 428 "approval required" on every DELETE | Policy-approved Approvals | An approval for everything is a hassle; roles decide | Spec 019 |
| An Approval record written after the delete | In the same transaction | Not atomic | Spec 019, ADR 0016 |
| SQLite `synchronous = NORMAL` | `FULL` | Power loss could resurrect deletes and revoked access | RP-001 |
| One Application per Environment | Deployments into environments (Azure-style) | Fights OpenChoreo's model; duplicates configuration | Spec 020 plan decision 2, ADR 0019 |
| OpenChoreo's auto-deploy | Serendip creating releases and bindings | Two writers on one binding, and an ambiguous first environment | Spec 020, ADR 0019 |
| `EventSource` (server-sent events) for log following | `fetch` with a `ReadableStream` | It can't send the CSRF header cookie requests need (ADR 0013) | Spec 020 plan decision 8 |
| A hand-written MCP protocol layer | The MCP Go SDK | Two-plus protocol generations to track ourselves | Spec 021 (reversed 2026-10-20) |
| Serendip issuing its own tokens | ThunderID | Building an identity provider | Spec 021 plan decision 1 |
| `mark3labs/mcp-go` | The official MCP Go SDK | Community-maintained, no 2026-07-28 support when checked | ADR 0017 |
| ThunderID's `act` claim (an actor token) to mark an AI | A dedicated exchange-only client, `serendip-mcp` | An actor token needs a confidential client, so a secret on disk | Spec 021 T001 |
| A full JSON Schema library (e.g. `santhosh-tekuri/jsonschema`) | `core/jsonschema`, a small subset | A new dependency and ADR for keywords nothing uses; revisit if installed traits need `oneOf`, `if` or remote `$ref` | Spec 020 T008 |
| OpenSearch and Prometheus as the edge-1 default | Optional package only (spec 023); a lighter backend for edge-1 later | Too heavy for a 16 GB T470 | Spec 020 |
| OpenSearch (logs-opensearch module) for logs | OpenObserve | Measured: twice the memory, about 6.6 GB of disk a day at the test load, and a 1.16 GB image (confirms the row above) | ADR 0021 |
| SigNoz as the edge-1 observability backend | OpenObserve and Prometheus | The heaviest measured (about 2 GB, 3.5× the CPU); no OpenChoreo module; it needs a root user before it ingests anything, and a fixed ClickHouse password. Its search was fastest: reconsider for multi-node installs with memory to spare | ADR 0021 |
| The metrics module's kube-prometheus-stack (Prometheus Operator) | Plain Prometheus | About 450 MiB more at idle; its 10 CRDs left kube-apiserver about 390 MiB higher after removal | ADR 0021, plan 023 decision 3 |
| Unofficial WhatsApp clients (whatsmeow, Baileys) for alerts | Telegram, ntfy, chat webhooks, email | They break WhatsApp's terms and accounts get banned, even at low volume | Spec 024 plan (Channel research) |
| Email-to-SMS gateways and Textbelt's free tier for alerts | ntfy's urgent priority as the free page | Gone at UK carriers; Textbelt free is one message a day | Spec 024 plan (Channel research) |
| OpenChoreo's alerting path (`ObservabilityAlertRule`, the Observer's channels and sender) | `serendipd` evaluates rules and sends notifications | Metric rules need the Prometheus Operator and Alertmanager ADR 0021 removed; the Observer would send to person-typed URLs from inside the cluster (RP-062) and keep credentials outside the Secrets capability | Spec 024 plan |
| WSO2 cs-tools' alert services' code (`sre-alert-ingestion-service`, `sre-alert-core-service`, `csm-notification-service`) | Serendip's own alert and notification code, following their design | Built on PostgreSQL, Kafka and Redis (constitution 4), with libraries each needing an ADR. Adopted as design: one alert shape from the backends' webhooks (their OpenObserve and Prometheus mappings), folding by fingerprint inside a window, resolution as a note, delivery in its own retrying loop | Spec 024 (Prior art) |
| Prometheus' Go API client (`prometheus/client_golang/api`) for the restarts condition | `prometheus.go`, one standard-library instant query through the Service proxy | One fixed query shape and one answer type; the client would be a dependency (and ADR) with its own transport, where the Service proxy needs the cluster client's credentials | Spec 024 T006 |
| Alertmanager (with plain Prometheus) for alert routing | `serendipd`'s evaluator and `core/notify` | Reverses ADR 0021's measured saving, covers metrics only (logs and restarts would still be Serendip's), and keeps receivers' credentials in its own config | Spec 024, ADR 0022 |
| Hubble relay (gRPC) and Hubble UI | The node's flow export file through Fluent Bit, and Serendip's console | A gRPC client is a dependency (and ADR), relay and UI cost memory for what the file gives, and the UI would bypass Serendip's scoping | Spec 025 plan decision 9 |
| Cilium's kube-proxy replacement | kube-proxy kept | Needs the API server's address at install and cgroup v2, can't be undone in place, and saves little on one node; T013 showed Cilium fits without it. First thing to measure if the node is tight | Spec 025 plan decision 6, ADR 0023, RP-089 |
| Installing Cilium as a `serendipd` package | The install path (`--cni`), with `serendipd` observing | The node isn't Ready without a CNI, and a running cluster's CNI can't be swapped safely | Spec 025 plan decision 1, ADR 0023 |
| kindnet/Flannel as edge-1's default, Cilium from `small-3` | Cilium on edge-1 too, `--cni default` kept | Plan decision 16's fallback; T013 measured Cilium inside the budget (23% of 16 GB at the heaviest sample) | ADR 0023 |
| Helm (the binary or its Go SDK) in `serendip-agent` to install Cilium at bootstrap | A K3s `HelmChart` manifest (`bootstrap: true`), installed by K3s's own Helm controller | Helm's SDK would be a heavy dependency (and ADR) in an agent meant to stay small (agent/CLAUDE.md); K3s already ships the controller, and its bootstrap Job runs before any CNI | Spec 025 plan decision 5, T005 |
| The tracing module's adapter (`:9100`) for trace reads | SQL on OpenObserve (`tracing_read.go`) | Its scope by UIDs or names answers nothing (T001); no duration or error filter, no cursor. Off saves 128 MiB | Spec 025 plan decision 10, T001 |
| The tracing module's tail sampling | No sampling; a memory limiter and the retention bound it | About 10 spans a second kept, nearly nothing on a real load, and it holds traces in memory | Spec 025 plan decision 10 |
| External Secrets Operator and OpenChoreo's `SecretReference` for Component secrets | A Secret Serendip writes per Deployment | Its controller, webhook and cert controller are new pods, its `ClusterSecretStore` needs OpenBao's Kubernetes auth, and it ends in the same plain Secret (again, after ADR 0020) | Spec 026 plan decision 1, ADR 0024 |
| Rendering the Secret from the component type | The provider applies it outside the release | The value would sit in plaintext in `RenderedRelease`, readable by anyone who reads releases | Spec 026 plan decision 1 |
| OpenBao's agent injector or CSI provider | A cluster Secret with `envFrom` | New pods, and they need workload identity (not built yet). Revisit with workload identity | Spec 026 plan decision 1, ADR 0024 |
| Reloader (restart pods when a Secret changes) | A version annotation on the pod template | Another controller for what one annotation does | Spec 026 plan ("Build vs adopt") |
| Backstage Software Templates and OpenChoreo's scaffolder actions | Serendip's own templates (spec 027) | Backstage is out (spec 020), and the actions call `openchoreo-api`, bypassing Serendip's RBAC, approvals and audit (ADR 0019) | Spec 027 plan ("Build vs adopt") |
| A template language (Go `text/template`, CEL, Jsonnet) for templates | Whole-value and in-string placeholders on the decoded JSON tree | Text substitution invites injection, and conditionals and loops turn templates into programs | Spec 027 plan decision 3, ADR 0025 |
| Helm charts as templates | `TemplateVersion` bodies of Components | Charts template cluster objects, not Serendip resources, and would bypass the resource model | Spec 027 plan ("Build vs adopt") |
| ARM's parameter format for template parameters | A JSON Schema object | JSON Schema is already validated (`core/jsonschema`) and rendered (`SchemaForm`) here | Spec 027 plan decision 2 |
| OpenChoreo's SRE agent (Python, LangChain) as the runner | Serendip's Investigation, filled in by any agent | Reads through `openchoreo-api` with its own credentials, bypassing Serendip's RBAC and audit (ADR 0019); requests 1 GiB; its remediation agent writes release bindings and is on by default; it sees none of Serendip's Incidents or timeline | Spec 029, ADR 0027 |
| OpenCost (CNCF) | Serendip's own cost model (`core/cost`) | Prometheus is a hard dependency, and cost must work without the optional observability package; it's a service to run for what a few hundred lines of arithmetic over data Serendip already samples give. Its idle line and on-premises price sheet were taken as ideas | Spec 030, ADR 0028 |
| A chart library for the cost screens | Plain SVG components | A runtime dependency (ADR 0012) costing much of the 16 KiB the screens had, for daily bars and one meter | Spec 030 plan decision 22 |
| k8sgpt | Serendip's Investigation and its read-only run sessions | Scans Kubernetes objects with its own cluster credentials, outside Serendip's RBAC and audit, and knows nothing of Incidents, timelines or Serendip's resources; its operator is another pod | Spec 029, ADR 0027 |
| A bundled default model, or a CPU-only (`backgroundOnly`) local-model tier | No default; the package only with a GPU; the plugin or a LAN endpoint elsewhere | T001: 24–28 min per investigation on a simulated T470 with the best model; the user judged it too slow to offer | Spec 029 T001, RP-130 |
| Granite 4.0 Micro as the local model | Gemma 4 E4B (Qwen3.5 4B as fallback) | Slowest in T001 (33–46 min) and answered in Markdown instead of submitting a report | Spec 029 T001 |
| An agent framework (LangChain Go, an MCP client loop) for the built-in runner | `investigate/`: its own loop over `core/ai` and the API in process | The loop is a few hundred lines; a framework is a dependency (and ADR) and would call tools around the API rather than through its run session, gate and masking | Spec 029 T011 |
| Copying K3s's token off node 1 and running its installer by hand | Invitations, a join request, an Approval, tokens passed through memory | Unchecked settings, no audit, and the server token on every worker | Spec 031 decisions 1 and 7, ADR 0029 |
| `serendipd` acting on hosts over SSH, or pushing operations to agents | Agents pull typed operations | The control plane would hold host credentials, and every node would need an inbound port | ADR 0029 |
| Calling etcd's API from the agent (member list and remove) | Kubernetes's node annotations and etcd's local metrics | K3s's etcd serves no JSON gateway (T001, HTTP 415), and deleting a node removes its member anyway | Spec 031 Amendment 1 |
| Promoting a worker to server in place | Drain, uninstall, delete the node record, join as a member | Not documented by K3s; the reinstall joined in 23 s in T001 | Spec 031 T001, RP-174 |
| Rancher's cluster registration for adding nodes | Serendip's own join flow on K3s | A heavy component for one cluster at this size; Rancher stays a `standard-5`-and-later option (`deployment-profiles.md`) | ADR 0029 |
| client-go's `drain` package or `kubectl drain` | The Compute provider's own eviction pass | A dependency or a host binary for a few REST calls (above) | Spec 031 T017 |
| Keeping K3s's bundled Traefik (ADR 0011's original choice), or letting its `traefik-crd` chart own the Gateway API definitions | Traefik off; Serendip the definitions' only owner | Two owners: whichever went first won, so an install was down to timing (bug #515), and a K3s upgrade could move the definitions under kgateway. Traefik also served nothing here, at 20–24 MiB idle | Spec 037, ADR 0011 amendment |
| A new migration mechanism (a one-off job or a dedicated reconciler) for removing it | A topology plan with a new goal | Spec 031's plans already give a person's approval, one checked step at a time, a safe stop and every interface | Spec 037 plan decision 1 |

## Open (decided later)

| Question | Options | Where |
|---|---|---|
| Keeping secret values out of the cluster store (RP-096) | OpenBao's CSI provider as an opt-in file mount (a package, cost measured), and the application fetching with its own workload identity; the agent injector is unlikely (a sidecar per pod) | Spec 036 (workload identity, #382), ADR 0024 |
| HolmesGPT (CNCF sandbox, Apache-2.0) as an external runner | A proof of concept once a GPU can run it; it would fill in the Investigation through the API like any agent | Later (the user's call, 2026-11-29; ADR 0027) |
| Hosted, billed endpoints (and the Anthropic API protocol) for the built-in runner | Any OpenAI-compatible endpoint can be connected by hand today, untested; tested when API billing is no longer deferred | Spec 029 "Out", ADR 0027 |
| An external Ticketing provider, beside native Incidents | cs-tools' entity-service (WSO2's ServiceNow replacement, REST over PostgreSQL), Zammad, GLPI, Jira; Serendip correlates with it rather than replacing Incidents. Not in spec 028 | A later spec (capability-model.md's Ticketing row; spec 028 "Out") |
| SMS, voice calls and WhatsApp as alert channels | Twilio (SMS ~$0.056, voice ~3¢/min in the UK), an Android phone as an SMS gateway, Sri Lankan gateways, WhatsApp Cloud API (paid templates); as opt-in paid channel types | Spec 024 plan (Channel research) |
| OTP for sign-in and approvals | TOTP and passkeys (free, nothing delivered); ThunderID's email OTP over SMTP; ThunderID's Custom SMS sender pointed at `serendipd` (Telegram, Android gateway); Telegram Gateway ($0.01 a code) | A later identity spec |
| Self-service autonomous agents in Serendip's own ThunderID | A small spec after 020 (both identity kinds: exchange for a person's assistant, own identity for autonomous agents) | Spec 021 plan decision 1 |
