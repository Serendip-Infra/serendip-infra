# Risk and performance register

Known risks, performance costs and trade-offs, kept in one place so they
aren't lost inside a spec's plan or a benchmark summary. Each entry says
what it is, what it costs or could cost, what holds it today, and **when
to look at it again**.

- **Add an entry** whenever a spec, a benchmark or a review finds
  something that is accepted rather than fixed, or fixed in a way worth
  remembering.
- **Close an entry** by setting its status, keeping the entry: the
  history is the point.
- Specs' own plan.md Risks sections still hold detail; an entry here
  links to them.

Status values: **Open** (live, accepted for now), **Watch** (fine today,
with a named trigger to revisit), **Decided** (a trade-off chosen on
purpose), **Closed** (fixed).

## Fixes to watch for

Risks an update of something we use could remove. **Look through this on the 1st of each month,** and whenever one of these projects is
upgraded or a spec touches the area. For each: is the fix out? If so, plan it and close the risk; if not, change the date. Everything
about ThunderID and OpenRiti that we reported or asked for is in `docs/upstream/`.

| Risks | What would remove or shrink them | Where to look | Last looked | Look again |
|---|---|---|---|---|
| RP-369, RP-375 | ThunderID 2.0 stable: suspending, lockout, authenticator codes | ThunderID releases | 2026-12-29: 2.0.0-m3, a pre-release, no date | 2027-02-01 |
| RP-374, RP-375 | Passkeys people manage themselves | ThunderID pull request 6324 | 2026-12-29: open | 2027-02-01 |
| RP-368, RP-371, RP-372 | Narrower permissions; a recovery link without email; change events | ThunderID release notes | 2026-12-29: not in 1.0.4 | 2027-02-01 |
| RP-363 | Sign-in page words per application | ThunderID release notes | 2026-12-29: not checked in 2.0 | 2027-02-01 |
| RP-364 | Several sign-ins in one second | A reproduction of ours, on the newest version | 2026-12-29: not reported | 2027-02-01 |
| RP-269 | An app reads as failed after a reboot | OpenRiti: no report found; ours to make | 2026-12-29 | 2027-02-01 |
| RP-345 | A way over from OpenChoreo 1.3 to OpenRiti 1.4 | OpenRiti releases | 2026-12-29: 1.4 is a pre-release | 2027-02-01 |

## Index

| ID | Title | Kind | Status | Found in |
|---|---|---|---|---|
| RP-001 | Every write syncs to disk (`synchronous = FULL`) | Performance vs durability | Decided | Spec 019 T009 |
| RP-002 | Recording an Approval adds to every DELETE | Performance | Decided | Spec 019 T009 |
| RP-003 | Approvals only grow | Capacity | Open | Spec 019 T007a |
| RP-004 | The identity-provider tunnel rides a legacy Kubernetes protocol | Compatibility, security | Watch | Spec 018 |
| RP-005 | A deleted Secret's value is erased after its record | Consistency | Decided | Spec 019 T004 |
| RP-006 | Approval pages can come back short | Behaviour | Decided | Spec 019 T007a |
| RP-007 | An agent's sponsor can approve its requests | Security | Open | Spec 019 plan |
| RP-008 | No measurement on a real T470 yet (the L480, a stronger 8 GB node, is measured) | Performance evidence | Open | Spec 019 T009 |
| RP-009 | Approval list cost scales with page size | Performance | Watch | Spec 019 T009 |
| RP-010 | Timestamps from before fixed-width writes can misorder | Correctness | Watch | Spec 019 T007a |
| RP-011 | A delete path could skip its Approval | Correctness | Closed | Spec 019 planning |
| RP-012 | An index over every kind taxed every write | Performance | Closed | Spec 019 T009 |
| RP-013 | An applied migration was edited | Process | Closed | Spec 019 T009 |
| RP-014 | Writing a new Secret's value can answer 409 after writing it | Correctness | Closed | Spec 019 T011; fixed in spec 036 T010 |
| RP-015 | The console shows an agent's sponsor as a subject ID | Usability | Open | Spec 019 T011 |
| RP-016 | Migration 0006 marks old approvals settled without an audit row | Audit | Decided | Spec 019 T012 |
| RP-017 | The approvals paging cursor can reveal IDs the caller can't read | Data exposure (low) | Open | Spec 019 T012 |
| RP-018 | OpenChoreo's API answered any pod in the cluster, unauthenticated | Security (high) | Closed | Spec 020 research |
| RP-019 | A local AI assistant can read its person's CLI sign-in and act as them | Security (medium) | Accepted | Spec 021 T001 |
| RP-020 | The catalogue's parity test checks routes, not parameter names | Correctness (low) | Accepted | Spec 021 T002 |
| RP-021 | An AI assistant keeps access up to 5 minutes after its person signs out | Security (low) | Accepted | Spec 021 T004 |
| RP-022 | A fresh install's `serendip-mcp` bootstrap file isn't verified yet | Correctness | Open | Spec 021 T004 |
| RP-023 | The MCP protocol and its Go SDK change every month or two | Maintenance | Accepted | Spec 021 (ADR 0017) |
| RP-024 | Without a configured console origin, the resource metadata names the request's Host | Security (low) | Accepted | Spec 021 T005 review |
| RP-025 | An exchanged assistant token can be exchanged again after its person signs out | Security (medium) | Open | Spec 021 T012 security review |
| RP-026 | Tokens other ThunderID clients receive may be exchangeable into Serendip access | Security (low) | Open | Spec 021 T012 security review |
| RP-027 | Tokens aren't bound to the Serendip server they were issued for | Security (medium) | Mitigated | Spec 021 T012 security review |
| RP-028 | Migration 0008 re-parents Applications and changes what Environment-scope assignments cover, without audit rows | Audit | Decided | Spec 020 T003 |
| RP-029 | Release listing scans every release, and a component-type change re-releases every Component | Performance | Accepted | Spec 020 T005 review |
| RP-030 | Deployment writes scan every Deployment; platform failures wait for a resync | Performance, resilience | Accepted | Spec 020 T006 review |
| RP-031 | Log reads aren't audited; following logs holds connections open | Security, performance | Accepted; reads of Secret values are recorded since spec 035 | Spec 020 T007 |
| RP-032 | A Deployment's unchanged configuration isn't checked again | Correctness | Accepted | Spec 020 T008 review |
| RP-033 | Two simultaneous package installs could both pass the one-per-capability check | Correctness | Closed (spec 022 T003) | Spec 020 T010 |
| RP-034 | The console couldn't state a package's measured cost (stated since spec 022); follows reconnect; the Deploy tab lists every Deployment | Honesty, performance | Accepted (cost part closed, spec 022) | Spec 020 T012 |
| RP-035 | The first deploy into a new Environment takes about 70 s to serve | Performance | Accepted | Spec 020 T014 |
| RP-036 | Right after a restart, Applications, Components and Deployments read not-ready for a few seconds | Honesty, noise | Accepted | Spec 020 T015 |
| RP-037 | Only the builds package declares its resource requirements in code (spec 022); older providers don't | Honesty, documentation | Closed (spec 033 T005) | Spec 020 T016 review |
| RP-038 | Build steps run privileged, without user namespaces | Security | Open | Spec 022 T001 |
| RP-039 | The workflow plane's Argo CRDs outlive its removal (the per-run download ended in T013) | Footprint, network | Decided | Spec 022 T001 |
| RP-040 | A repository's own contents can't be checked before its build | Security | Open | Spec 022 T002 |
| RP-041 | The build registry listens on the node's network without authentication, and its tags can be overwritten | Security (medium) | Open | Spec 022 T005, T015 |
| RP-042 | A followed build log polls the cluster while it waits for a step | Performance | Accepted | Spec 022 |
| RP-043 | Auto-build's head read runs on the reconcile loop, so slow repositories can stall it | Performance, availability | Accepted | Spec 022 T007, T015 |
| RP-044 | A credential's use is checked only when the Secret or the repository changes, which holds only while the build step can't see the credential | Security | Accepted | Spec 022 T008 review |
| RP-045 | A package's Helm release left locked is recovered by undoing the unfinished operation | Operability | Accepted | Spec 022 T013 |
| RP-046 | A package's cost hides outside its own pods: Argo's full CRDs held kube-apiserver ~550 MiB higher | Footprint | Mitigated | Spec 022 T013 |
| RP-047 | A followed build log's first lines can be a few short of `tailLines` | Correctness (low) | Accepted | Spec 022 T015 |
| RP-048 | A source Component keeps running an earlier source's image until its current source builds | Correctness | Decided | Spec 022 T015 |
| RP-049 | A build's own steps reach the whole cluster network | Security (medium) | Open | Spec 022 T015 |
| RP-050 | A build's credential copy is a plain Secret on the node while its run lasts | Security (low) | Accepted | Spec 022 T015 |
| RP-051 | Auto-build reads any HTTPS address a Component names, internal ones included | Security (low) | Accepted | Spec 022 T015 |
| RP-052 | Build steps have no CPU or memory limits | Footprint, availability | Open | Spec 022 T015 |
| RP-053 | Logs written while the log store is unreachable are dropped | Correctness, operability | Open | Spec 023 T001 |
| RP-054 | The observability adapters answer unauthenticated queries; only NetworkPolicies close them | Security (medium) | Open | Spec 023 T001 |
| RP-055 | OpenObserve's log search slows as stored logs grow (0.24 s to 0.53 s mean, 3.1 s worst, in 2.5 h) | Performance | Accepted | Spec 023 T003 |
| RP-056 | Serendip's plain Prometheus must keep matching what the metrics module's adapter queries | Operability, correctness | Accepted | Spec 023 T003 |
| RP-057 | ThunderID's Service-proxy calls drop a kubeconfig's bearer token | Correctness (latent) | Watch | Spec 023 T005 |
| RP-058 | Stored-log pages rely on the store returning tied timestamps in a stable order; a tie group over 1,000 lines is cut | Correctness | Accepted | Spec 023 T006 |
| RP-059 | Stored logs are scoped by OpenChoreo object UIDs, so a re-created platform object hides its predecessor's logs | Correctness | Accepted | Spec 023 T006 |
| RP-060 | Fluent Bit's read-position file stays on the node after the package is removed | Operability | Accepted | Spec 023 T006 |
| RP-061 | The package's reported disk use lags, and leaves out the logs store's newest data and metadata | Honesty of a reported number | Accepted | Spec 023 T006 |
| RP-062 | OpenObserve's SSRF guard is off, so its in-cluster alert webhook can be created | Security | Accepted | Spec 023 T012 |
| RP-063 | The observability package's disk growth is a 2-hour slope under a synthetic load, extrapolated to a day | Honesty of a reported number | Accepted | Spec 023 T012 |
| RP-064 | Fluent Bit's monitoring port (:2020, host network) answered any pod on the node: counters, no log content | Security (information) | Fixed (T014) | Spec 023 T013 |
| RP-065 | Serendip carries a copy of the logs chart's Fluent Bit config, and pod metadata now comes from the API server (not re-measured) | Maintenance; performance | Accepted | Spec 023 T014 |
| RP-066 | The observability plane chart's `observabilityalertrules` CRD outlives the package's removal | Footprint | Decided | Spec 023 T001 |
| RP-067 | Stored logs keep what pods print, secrets included, for 3 days | Data exposure | Accepted | Spec 023 plan |
| RP-068 | A noisy Component can fill the logs volume before retention acts | Availability, capacity | Accepted | Spec 023 plan |
| RP-069 | The Telegram bot token is the whole credential, and sits in the API URL's path | Security | Accepted | Spec 024 plan |
| RP-070 | Alert content leaves the machine for third parties (Telegram, the mail relay, webhook receivers) | Data exposure | Accepted | Spec 024 plan |
| RP-071 | Resolved Alerts are removed after 30 days by system retention | Audit, data retention | Accepted | Spec 024 T005 |
| RP-072 | Rules are polled: a condition shorter than the interval can be missed, and a firing is seen up to one interval late | Correctness | Accepted | Spec 024 plan |
| RP-073 | A `logMatch` threshold is capped at 999 | Correctness (limit) | Accepted | Spec 024 plan |
| RP-074 | The heartbeat proves Serendip can alert, not that a message reached a person; it can't send headers, so Gatus needs a relay | Operability | Accepted | Spec 024 plan; T013 |
| RP-075 | Alerting authorization: checks made before the write, and wide custom roles | Security | Accepted | Spec 024 T003 |
| RP-076 | The sender's "cluster's own ranges" are learned from nodes and ServiceCIDRs, refreshed every 5 minutes | Security (SSRF) | Accepted (Cilium's pool ranges merged, spec 025 T008) | Spec 024 T006 |
| RP-077 | Alert condition trade-offs: early restarts missed, the built-in rule's Alerts removed with the package, one unmeasured series | Correctness; footprint | Accepted | Spec 024 T006 |
| RP-078 | Alerting API trade-offs: heartbeat status lag, save-time address check, in-memory Alert filtering | Audit volume; correctness; footprint | Accepted | Spec 024 T007 |
| RP-079 | The API drops unknown fields in a resource document without saying so | Correctness | Mitigated (metadata refused, T012) | Spec 024 T010 |
| RP-080 | 200 alert rules load the observability backends (+149 to +234 mcores on the node), and their status writes add about 37,000 audit rows a day | Footprint; audit volume | Accepted (load); Mitigated (writes: hourly refresh, T012) | Spec 024 T011 |
| RP-081 | The L7 proxy that gives request metrics retries 5xx and rewrites paths by default | Correctness (application behaviour) | Mitigated (both off; on drift the L7 policies are removed, T004) | Spec 025 T001 |
| RP-082 | Request visibility copies each Component's NetworkPolicy; a shape it can't copy faithfully leaves that Component without request metrics | Correctness (coverage); security (isolation) | Accepted | Spec 025 T004 |
| RP-083 | A Cilium bootstrap fetches the chart and images from the internet at first boot, and the node is NotReady until they arrive | Availability (install); footprint (first boot) | Accepted | Spec 025 T005 |
| RP-084 | Connection records: de-duplicated within a page only, proxied ports recorded at the source only, and Fluent Bit's config depends on the logs chart's layout | Correctness (counts); upgrade | Accepted | Spec 025 T006 |
| RP-085 | Request metrics from Hubble's histogram: coarse percentiles, extrapolated counts, a DNS lookup that fails on clusters without Cilium | Correctness (precision); log noise | Accepted | Spec 025 T006 |
| RP-086 | Trace identity leans on the store's key flattening; removing traces waits for the store and rolls Components | Security (span identity); availability; performance | Accepted | Spec 025 T007 |
| RP-087 | Flows and traces read the caller's readable Deployments in the Environment, capped at 20 | Correctness (names past the cap); performance (lookups per read) | Accepted | Spec 025 T009 |
| RP-088 | Traces share the logs store: about 730 MiB a day at 10 traced requests a second, kept 3 days, in the same 5 GiB as logs | Footprint (disk); availability (logs) | Accepted | Spec 025 T013 |
| RP-089 | Cilium costs about +450 to +500 MiB and +80 to +130 mcores on the edge-1 node (simulated); edge-1 keeps it as the default | Footprint | Accepted | Spec 025 T013 |
| RP-090 | Request visibility's audit rows wait in memory until the store takes them, and a policy someone edited is deleted, then re-applied | Audit (durability); correctness (metrics gap) | Accepted | Spec 025 T014 |
| RP-091 | Cilium's node metrics ports are closed to pods by a Serendip policy keyed on two namespace names; anything else reaching the node's other ports isn't covered | Security (traffic visibility) | Mitigated | Spec 025 T014 |
| RP-092 | The trace collector accepts spans from any pod, with only a memory limit: one Component can fill the shared logs store | Availability (logs, traces); footprint (disk) | Accepted | Spec 025 T014 |
| RP-093 | Hubble's request metrics carry source and destination pods, so their series grow with pod pairs; not counted at the bench | Footprint (Prometheus memory, disk) | Watch | Spec 025 plan; T015 |
| RP-094 | OpenBao stayed sealed after its pod restarts, until `serendipd` restarted; it's now unsealed again with the stored key | Availability (secrets, secret variables) | Closed | Spec 026 T009; fixed T012 |
| RP-095 | Deleting a Component leaves its Deployments behind, waiting for it | Behaviour (clean-up) | Closed (bug #402) | Spec 026 T009 |
| RP-096 | Secret variables rest in the cluster as plain Secrets, encrypted at rest only on agent K3s installs, with the key on the same disk; the `on` report doesn't follow a disable (bug #403, fixed) | Security | Accepted; narrowed to secret variables by spec 036 | Spec 026 plan; T005 |
| RP-097 | Secret references aren't part of a release, so a rollback keeps today's references | Behaviour | Decided | Spec 026 plan decision 5 |
| RP-098 | A rotation rolls every Deployment using the Secret, and rotating any one of a Deployment's Secrets rolls it | Availability (single replicas) | Accepted | Spec 026 plan |
| RP-099 | Every Deployment rolls once on the upgrade to spec 026; a downgrade drops secret variables from running pods | Availability (upgrade, downgrade) | Accepted | Spec 026 T001, T009, T010 |
| RP-100 | Values read to deliver secret variables aren't audited | Audit | Accepted | Spec 026 spec (out of scope) |
| RP-101 | Delivering secret variables: two cluster GETs per Deployment per pass, an apply 404 read as pending, and best-effort clearing of value buffers | Performance; correctness; security (memory) | Accepted | Spec 026 T003, T004 |
| RP-102 | A secret variable may share a name with a variable the platform injects (spec 025's trace variables); it isn't refused | Correctness | Accepted | Spec 026 T002 |
| RP-103 | The encryption-at-rest status is read at `/`, so a Project-only user's console shows no banner | Usability | Decided | Spec 026 T006 (plan decision 9) |
| RP-104 | A template's "latest" version is the newest created, not the highest label | Usability | Accepted | Spec 027 plan decision 1 |
| RP-105 | `createdFrom` sits in the spec of user-writable kinds, guarded only by their handlers | Security (provenance) | Accepted | Spec 027 plan decision 9 |
| RP-106 | Built-in templates are readable by anyone signed in | Security | Accepted | Spec 027 plan decision 5 |
| RP-107 | Resources made from a template don't follow later versions of it | Usability | Accepted | Spec 027 plan (spec Out) |
| RP-108 | A template create holds SQLite's write lock for the whole batch: 12–15 ms for 41 creates on the L480 | Performance | Accepted | Spec 027 plan decision 8; T004 |
| RP-109 | An image's form was checked by the reconciler, not at write | Correctness | Closed | Spec 027 T003; fixed T005 |
| RP-110 | A version published while its Template is deleted can be orphaned | Correctness | Accepted | Spec 027 T006 |
| RP-111 | A template's plain parameter values are kept in `createdFrom`, readable by whoever reads the resource | Security | Accepted | Spec 027 T007 |
| RP-112 | A rendered Component's error is listed under the form, not beside the parameter that caused it | Usability | Accepted | Spec 027 T009 |
| RP-113 | Component names aren't unique within an Application (bug #399) | Behaviour (naming) | Closed | Spec 027 T011 |
| RP-114 | The bench harness read K3s host-path volumes as the whole disk | Performance evidence | Closed | The L480, 2026-11-28 |
| RP-115 | A secrets status read may write a data-less probe Secret, not audited | Audit (observation) | Accepted | Bug #403 |
| RP-116 | An Incident's timeline is read from the audit log on demand, so its cost grows with the log | Performance | Accepted | Spec 028 plan |
| RP-117 | Alerts in an Incident that isn't closed are kept past the 30-day Alert retention | Capacity | Accepted | Spec 028 plan |
| RP-118 | An Incident opened by hand didn't notify | Behaviour (notifications) | Closed | Spec 028 T007 |
| RP-119 | An Alert placed by the evaluator and added by hand at the same moment could land in two Incidents | Correctness | Closed | Spec 028 T007 |
| RP-120 | A deleted resource's changes show on a timeline without details to anyone below `/` | Usability | Accepted | Spec 028 T008 |
| RP-121 | The console's Incident lists read the newest 500 and filter status and Component on the page | Usability | Accepted | Spec 028 T010 |
| RP-122 | A grouped Alert joins any open Incident on its Application and Environment, including one made by hand or by an ungrouped rule | Behaviour (grouping) | Accepted | Spec 028 T012 |
| RP-123 | An investigation's data leaves the machine with the plugin, the watcher or a hosted endpoint | Data exposure | Accepted | Spec 029 plan |
| RP-124 | Prompt injection can mislead a report, though it can't act | Security | Accepted | Spec 029 plan |
| RP-125 | An AI diagnosis can be wrong | Correctness | Accepted | Spec 029 plan |
| RP-126 | Secret values Serendip doesn't know, and values under 6 characters, aren't masked | Data exposure | Accepted | Spec 029 plan |
| RP-127 | A subscription's plan limit can stop an investigation mid-incident | Availability | Accepted | Spec 029 plan |
| RP-128 | The watcher's unattended use of a Claude subscription is a grey area in Anthropic's terms | Terms of use | Open | Spec 029 plan |
| RP-129 | Run sessions are memory only and die on a restart | Behaviour | Decided | Spec 029 plan |
| RP-130 | Small local models are too slow on CPU, and the GPU tier's speed is unmeasured | Performance | Open | Spec 029 T001 |
| RP-131 | `llama-server`'s idle unload keeps up to about 400 MiB | Performance (memory) | Watch | Spec 029 T001 |
| RP-132 | The watcher depends on the Claude Code CLI's flags and stream format | Compatibility | Watch | Spec 029 plan |
| RP-133 | A report keeps parts that failed a check, marked or stripped, instead of being refused | Correctness | Decided | Spec 029 T001 |
| RP-134 | `llama-server` ignores a named `tool_choice` | Compatibility | Accepted | Spec 029 T005 |
| RP-135 | The Investigation reaper watches only what its writer changed | Correctness | Accepted | Spec 029 T006 |
| RP-136 | Run sessions buffer each answer, keep the lease as the server, and live only in memory | Performance, correctness | Accepted | Spec 029 T007 |
| RP-137 | An investigation never prepares a destructive action | Correctness | Accepted | Spec 029 T008 |
| RP-138 | Chat turns live in memory, and a streamed answer holds back a short tail | Correctness, performance | Accepted | Spec 029 T009 |
| RP-139 | The built-in runner holds the requester in memory | Correctness | Accepted | Spec 029 T011 |
| RP-140 | The watcher's relay key is in claude's environment | Security | Accepted | Spec 029 T012 |
| RP-141 | The plugin's interactive session keeps Claude Code's other tools | Security | Accepted | Spec 029 T013 |
| RP-142 | The local-model package's test override, its root image, and its fixed model cache | Security, correctness | Accepted | Spec 029 T014 |
| RP-143 | A run at stored access finds less, and the plugin's run waits for a person | Correctness, availability | Accepted | Spec 029 T021 |
| RP-144 | The masking classes miss some shapes, mask some look-alikes, and cost CPU per read | Security, correctness, performance | Accepted | Spec 029 T022 |
| RP-145 | The console's JS budget is nearly spent, and Apply's permission check is a guess | Performance, correctness | Accepted | Spec 029 T015 |
| RP-146 | A claim reads every Secret's value, and the plugin's reads wait for its claim | Performance, availability | Accepted | Spec 029 T017 |
| RP-147 | The built-in runner corrects a refused report once, and cuts reads to the context window | Performance, quality | Accepted | Spec 029 T018 |
| RP-148 | Spec 029 adds 1.4 MiB to `serendipd` idle with no runner | Performance | Accepted | Spec 029 T018 |
| RP-149 | A wrong node link already in effect can only be fixed by re-entering the expense | Behaviour | Decided | Spec 030 T006 |
| RP-150 | A rolled-up day takes one attribution, its last hour's | Behaviour | Accepted | Spec 030 T007 |
| RP-151 | The first currency can be set after expenses exist; deletes run outside the insights lock | Behaviour | Decided | Spec 030 T008 |
| RP-152 | Claim attribution by labels is unit-tested only; the sampler lists the whole cluster every 5 minutes | Behaviour and performance | Accepted | Spec 030 T009 |
| RP-153 | The platform namespaces are a fixed list in serendipd | Behaviour | Accepted | Spec 030 T010 |
| RP-154 | Measured use in the cost analysis is best effort | Behaviour | Accepted | Spec 030 T011 |
| RP-155 | A delivery record's Application and Project are read just before its write | Behaviour | Accepted | Spec 030 T013 |
| RP-156 | Delivery outcomes are read from reconciler passes, best effort | Behaviour and performance | Accepted | Spec 030 T014 |
| RP-157 | A deploy's commit time comes from matching its image to a build | Behaviour and performance | Accepted | Spec 030 T015 |
| RP-158 | Earlier deploys rebuilt from the audit log know less than live ones | Behaviour | Accepted | Spec 030 T016 |
| RP-159 | A deploy's failure and Ready must be the new rollout's, judged by the platform's rollout chain | Behaviour and performance | Accepted | Spec 030 T014 |
| RP-160 | The cost query's approximations and its per-query pricing | Behaviour and performance | Accepted | Spec 030 T018 |
| RP-161 | The delivery insights read every Incident, and a Project's tree, per request | Performance and behaviour | Accepted | Spec 030 T019 |
| RP-162 | A cost answer is computed from the hourly rows on every request | Performance | Accepted | Spec 030 T021 |
| RP-163 | The budget evaluator runs on the cost collector's goroutine | Performance | Accepted | Spec 030 T022 |
| RP-164 | The console's JS budget goes from 160 to 176 KiB | Performance | Decided; split in spec 036 T013 | Spec 030 T023 |
| RP-165 | A cost sample takes about 73 ms of CPU, over the 50 ms target | Performance | Decided, optimise later | Spec 030 T025 |
| RP-166 | `serendipd` idles 4.9 MiB higher with spec 030 | Performance | Decided, optimise later | Spec 030 T025 |
| RP-167 | Nodes have no host firewall: the router is the only layer for IPv6 | Security | Open, fix later | L480 check, 2026-12-06 |
| RP-168 | A deploy's Ready is up to about 30 s late, and only listed pod reasons read as failed | Behaviour | Accepted | Spec 030 T026 |
| RP-169 | Hardware linked to a node that is gone keeps accruing until the link ends | Behaviour | Decided | Spec 030 T026 |
| RP-170 | The agent channel was plain HTTP on the LAN until spec 034 | Security | Closed (spec 034 T013, T014; what stays is RP-305) | Spec 031 plan, T010 |
| RP-171 | The primary is a single point of management | Availability | Accepted | Spec 031 plan |
| RP-172 | The HA plan passes through two control-plane members | Availability | Accepted | Spec 031 plan |
| RP-173 | Embedded etcd costs more than SQLite on the primary | Performance | Accepted, measured in T027 | Spec 031 plan |
| RP-174 | Promotion reinstalls the 2nd node's cluster software | Availability | Accepted | Spec 031 plan |
| RP-175 | The agent runs as root and does what the control plane hands it | Security | Accepted | Spec 031 plan |
| RP-176 | Heartbeats and the Node reconciler's reads cost CPU per node | Performance | Accepted, measured in T027 | Spec 031 plan |
| RP-177 | NodeOperations and revoked node credentials are kept for ever | Performance | Accepted | Spec 031 T007 |
| RP-178 | A Node's stored lastHeartbeat may lag its agent by up to 5 minutes | Performance | Accepted | Spec 031 T010 |
| RP-179 | The agent channel's redemption: what it reveals and keeps | Security and performance | Closed (spec 034 T013: inside TLS) | Spec 031 T010 |
| RP-180 | The resident agent: when it stops, and what a stop does to an operation | Availability and safety | Accepted | Spec 031 T013 |
| RP-181 | The agent's host operations: what they trust, and what they leave | Security, correctness and safety | Accepted | Spec 031 T014 |
| RP-182 | The agent's server join and datastore conversion | Security, correctness and safety | Accepted | Spec 031 T015 |
| RP-183 | The Compute provider's drain and cluster reads | Correctness and performance | Accepted | Spec 031 T017 |
| RP-184 | Node health: timeouts, events and reads | Correctness and performance | Accepted | Spec 031 T018 |
| RP-185 | Joining: who asks, lost tokens, timings and the kernel rule | Correctness, security and performance | Accepted | Spec 031 T019 |
| RP-186 | Topology plans: proposing, running and stopping | Correctness and performance | Accepted | Spec 031 T020 |
| RP-187 | Leaving: drain, removal and demotion | Correctness and operations | Accepted | Spec 031 T021 |
| RP-188 | Availability: the cluster's reads and Environments' answer | Correctness and performance | Accepted | Spec 031 T023 |
| RP-189 | The console's Nodes screens leave 4.2 KiB of the JS budget | Performance | Fixed (spec 036 T013) | Spec 031 T024 |
| RP-190 | A machine's memory minimum allows an eighth under its size | Correctness | Accepted | Spec 031 T026 |
| RP-191 | Joins on cloud networks: the shared network isn't checked, and the primary is the agent channel's host | Correctness | Accepted | Spec 031 T026 |
| RP-192 | The HA plan restarts every workload once, after the datastore conversion | Availability | Accepted | Spec 031 T030 (Amendment 2) |
| RP-193 | Removing the bundled ingress controller: no copy of objects, by-hand finishes leave stale settings | Safety and correctness | Accepted | Spec 037 plan, T007 |
| RP-194 | The bundled Traefik's cost, and what its removal frees: measured, the K3s restart not separable | Footprint | Mitigated | Spec 037 T008, T009 |
| RP-195 | Cilium nodes accept packets with a local source address (`accept_local=1`), so L7 policies work beside Tailscale | Security | Accepted | Bug #527, 2026-12-12 |
| RP-196 | A plan's join that failed waits 5 more minutes for the cluster to show the machine before its step fails | Availability | Accepted | Spec 031 T028 (F10), 2026-12-12 |
| RP-197 | `AddressChanged` compares the agent's reported addresses with the cluster's, so an address the agent doesn't report could read as a change | Correctness | Accepted | Spec 031 T028 (F9), 2026-12-12 |
| RP-198 | No plan promotes workers that already joined: HA needs a worker removed and joined again | Operations | Accepted | Spec 031 T028 (F7), 2026-12-12 |
| RP-199 | A workload's role assignments are cut to its Project's reach, narrower than Azure's management-group inheritance | Authorization | Accepted | Spec 036 T003, 2026-12-13 |
| RP-200 | A secret file's 422 tells a Component or Deployment writer whether a Secret ID exists and is in reach, with no Secrets role | Information disclosure | Accepted | Spec 036 T003, 2026-12-13 |
| RP-201 | Turning an identity on again is 409 until the old principal's clean-up is done (about one resync) | Usability | Accepted | Spec 036 T003, 2026-12-13 |
| RP-202 | A gone workload principal's role assignments are removed by the reconciler, with one Approval decided by policy | Safety | Accepted | Spec 036 T003, 2026-12-13 |
| RP-203 | Upgrading to spec 036 rolls OpenBao once; Secrets answer "not ready" until the new pod is unsealed | Availability | Accepted | Spec 036 T004, 2026-12-13 |
| RP-204 | OpenBao policy syntax in a Secret's path: `*` and `+` widen only within the Secret's own prefix; `{{` is refused for workloads | Correctness, safety | Accepted | Spec 036 T004, 2026-12-13 |
| RP-205 | `serendipd`'s hop to OpenBao goes through the API server's `https:` service proxy, which encrypts it but doesn't check OpenBao's certificate | Security | Accepted | Spec 036 plan decision 13, T005, 2026-12-13 |
| RP-206 | OpenBao loads a renewed certificate only on `SIGHUP`, sent by `serendipd` through `pods/exec`; checked once a minute | Availability, operations | Accepted | Spec 036 T001, T005, 2026-12-13 |
| RP-207 | The Secrets capability needs cert-manager, which the application platform installs; there's no plain-HTTP fallback | Availability | Accepted | Spec 036 T001, T005, 2026-12-13 |
| RP-208 | The internal CA's private key is a Secret in `serendip-system` | Security | Accepted | Spec 036 T005, 2026-12-13 |
| RP-209 | Any role assignment change, or a Secret created or deleted, wakes every identity | Performance | Decided | Spec 036 T006, 2026-12-13 |
| RP-210 | Each pass of an identity with an assignment lists every Secret | Performance | Watch | Spec 036 T006, 2026-12-13 |
| RP-211 | While an identity can't be set up, its Deployment isn't deployed | Availability | Decided | Spec 036 T006, 2026-12-13 |
| RP-212 | An identity's ServiceAccount is set in both pod fields, so that turning it off clears both and an upgrade rolls nothing | Availability, correctness | Decided | Spec 036 T007, 2026-12-13 |
| RP-213 | Removing an identity lists ServiceAccounts, ConfigMaps and SecretProviderClasses cluster-wide by label, on every Undeploy | Performance, privilege | Accepted | Spec 036 T007, 2026-12-13 |
| RP-214 | A token copied out of a pod works until the pod is gone (a few seconds' lag), and an OpenBao token got with it until its TTL | Security | Accepted | Spec 036 T007, 2026-12-13 |
| RP-215 | The secret-files package's stated cost leaves out the API server's share | Honesty of cost | Accepted | Spec 036 T008, 2026-12-13; measured in T014 |
| RP-216 | File refresh uses the CSI driver's alpha rotation | Dependency | Accepted | Spec 036 T008, 2026-12-13 |
| RP-217 | The CSI driver publishes no Kubernetes support matrix | Dependency | Accepted | Spec 036 T008, 2026-12-13 |
| RP-218 | A package's removal guard lets through what it can't read | Safety | Accepted | Spec 036 T008, 2026-12-13 |
| RP-219 | OpenBao's CSI chart grants its pods any ServiceAccount's token | Security | Mitigated | Spec 036 T008, 2026-12-13 |
| RP-220 | Secret files that can't be mounted don't always hold the pods back | Behaviour | Accepted | Spec 036 T009, 2026-12-13 |
| RP-221 | A brief mount failure can show as MountFailed | Status accuracy | Accepted | Spec 036 T009, 2026-12-13 |
| RP-222 | A changed file reference reaches running pods by refresh, not a roll | Behaviour | Accepted | Spec 036 T009, 2026-12-13 |
| RP-223 | Who wrote a value outside Serendip is inferred: "workload" on a Secret some identity may write, unknown otherwise | Honesty of status | Accepted | Spec 036 T010, 2026-12-13 |
| RP-224 | Every value version Serendip didn't record counts as a write and rolls the value's users; the upgrade records a baseline | Behaviour | Decided | Spec 036 T010, 2026-12-13 (confirmed by the user) |
| RP-225 | The workload audit records every caller, Serendip's own 30 s checks included (94% of the lines on kind) | Performance, cost | Accepted | Spec 036 T011, 2026-12-13 (chosen by the user) |
| RP-226 | The audit names a write's writer only while OpenBao's recent log holds it | Honesty of status | Accepted | Spec 036 T011, 2026-12-13 |
| RP-227 | With the audit on, OpenBao refuses requests if it can't write its log | Availability | Accepted | Spec 036 T011, 2026-12-13 |
| RP-228 | A Secret's access log holds only answers on its value path, for as long as the logs package keeps them | Completeness | Accepted | Spec 036 T011, 2026-12-13 |
| RP-229 | The network policy in front of the secrets store lets in any pod that carries the identity label, which anyone who may create a pod can set | Security (defence in depth) | Accepted | Spec 036 T012, 2026-12-13 |
| RP-230 | The secrets store's network policy is applied when serendipd starts, not repaired in between | Drift | Accepted | Spec 036 T012, 2026-12-13 |
| RP-231 | One resourceVersion covers spec and status, so a status write can refuse an edit as a conflict | Behaviour | Accepted; the console retries | Spec 036 T013, 2026-12-13 |
| RP-232 | Turning the workload audit on or off takes effect up to about a minute and a half later | Behaviour | Accepted | Spec 036 T014, 2026-12-13 |
| RP-233 | Anyone who can change what a Deployment runs can read every Secret its identity can read | Security | Accepted | Spec 036 plan ("Risks to register"), T015, 2026-12-14 |
| RP-234 | Workloads' reads and writes of values aren't in Serendip's audit log; OpenBao records them only while an Owner keeps its audit on | Audit | Accepted | Spec 036 plan ("Risks to register"), T015, 2026-12-14 |
| RP-235 | A delete removes the role assignments at its scope without their being reviewed | Behaviour | Accepted | Bug #549, 2026-12-19 |
| RP-236 | The startup sweep removes assignments at missing scopes without a person's review | Behaviour | Accepted | Bug #549, 2026-12-19 |
| RP-237 | A Component writer learns a Volume's size in an Environment they can't read | Security | Accepted | Spec 032 T004, 2026-12-19 |
| RP-238 | Deleting a Volume can wait on the cluster, and trusts the storage provider in use | Behaviour | Accepted | Spec 032 T005, 2026-12-19 |
| RP-239 | An app's empty namespace can outlive its last volume | Behaviour | Accepted | Spec 032 T006, 2026-12-19 |
| RP-240 | Deleting an app's pod by hand can briefly run two on one volume | Reliability | Accepted | Spec 032 T002, T006, 2026-12-19 |
| RP-241 | Longhorn is kept although it missed its idle marks | Performance | Accepted by the user | Spec 032 T002, 2026-12-19 |
| RP-242 | A vault is checked from serendipd, not from where backups run | Behaviour | Accepted | Spec 032 T008, 2026-12-19 |
| RP-243 | A vault's check can hold the reconcile engine for 8 seconds | Performance | Accepted | Spec 032 T008, 2026-12-19 |
| RP-244 | Anyone who may read Secret values at "/" can read a backup key | Security | Accepted | Spec 032 T008, 2026-12-19 |
| RP-245 | An app stopped for a backup stays down while serendipd does | Behaviour | Accepted | Spec 032 T009, 2026-12-19 |
| RP-246 | Any pod in an app's namespace can read a running backup's Secret | Security | Accepted | Spec 032 T009, 2026-12-19 |
| RP-247 | A backup policy keeps the rights of whoever saved it | Security | Accepted | Spec 032 T010, 2026-12-19 |
| RP-248 | Lowering `keep` deletes backups without asking again | Data loss | Accepted | Spec 032 T010, 2026-12-19 |
| RP-249 | Deleting a backup takes away every lock in its repository | Correctness | Accepted | Spec 032 T010, 2026-12-19 |
| RP-250 | A vault that's gone for good waits a day to be deleted | Behaviour | Accepted | Spec 032 T010, 2026-12-19 |
| RP-251 | Every policy and volume reads the list of all backups | Performance | Accepted | Spec 032 T010, 2026-12-19 |
| RP-252 | An app with several volumes can't restore one while its node is down | Limitation | Accepted | Spec 032 T011, 2026-12-19 |
| RP-253 | What an app writes during a restore is lost | Trade-off | Accepted | Spec 032 T011, 2026-12-19 |
| RP-254 | A restore needs room for both copies | Cost | Accepted | Spec 032 T011, 2026-12-19 |
| RP-255 | An incomplete backup can stay in the vault | Risk | Accepted | Spec 032 T014, 2026-12-20 |
| RP-256 | Two installs on one vault prefix | Risk | Accepted | Spec 032 T014, 2026-12-20 |
| RP-257 | What a search shows | Risk | Accepted for good (spec 035) | Spec 032 T014, 2026-12-20 |
| RP-258 | A replicated volume isn't an empty directory | Behaviour | Accepted | Spec 032 T015, 2026-12-20 |
| RP-259 | The app's group gets a replicated volume's files | Behaviour | Accepted | Spec 032 T015, 2026-12-20 |
| RP-260 | Copies share the node's system disk | Performance | Accepted | Spec 032 T015, 2026-12-20 |
| RP-261 | Replicated volumes can't grow | Limit | Accepted | Spec 032 T015, 2026-12-20 |
| RP-262 | Nodes keep their replicated storage setup | Behaviour | Accepted | Spec 032 T016, 2026-12-20 |
| RP-263 | A rejected storage plan can be asked again | Behaviour | Accepted | Spec 032 T016, 2026-12-20 |
| RP-264 | A drain waits for volumes' copies, for hours if it must | Performance | Accepted | Spec 032 T017, 2026-12-20 |
| RP-265 | A removed machine keeps its copies' files | Behaviour | Accepted | Spec 032 T017, 2026-12-20 |
| RP-266 | A drain restarts two of the storage package's pods past their budgets | Behaviour | Accepted | Spec 032 T017, 2026-12-20 |
| RP-267 | An unattached volume stays at one copy after a node is lost | Limit | Accepted | Spec 032 T017, 2026-12-20 |
| RP-268 | A backup keeps a core busy while it runs | Performance | Accepted | Spec 032 T018, 2026-12-20 |
| RP-269 | After a reboot, a running app can read as DeployFailed for 17 minutes | Correctness (upstream, OpenChoreo 1.3.1) | Mitigated, bug #573 | Spec 032 T018, 2026-12-20; spec 040 T019 |
| RP-270 | The availability report calls storage local even with replicated volumes | Honesty of status | Accepted | Spec 032 T019, 2026-12-20 |
| RP-271 | The store's write-ahead log grows while a platform backup copies the store | Performance | Accepted | Spec 038 T003, 2026-12-20 |
| RP-272 | Two new installs can both take the same vault's owner mark | Correctness | Accepted | Spec 038 T006, 2026-12-20 |
| RP-273 | A platform backup's Jobs hold the services' volumes until the upload ends | Availability | Accepted | Spec 038 T006, 2026-12-20 |
| RP-274 | A restore takes the vault's mark before its store is in place | Availability | Accepted | Spec 038 T012, 2026-12-21 |
| RP-275 | Paused after a restore still signs people in and repairs the platform | Correctness | Accepted | Spec 038 T013, 2026-12-21 |
| RP-276 | After a restore, apps built from source wait for their image, and some are built again | Performance | Accepted | Spec 038 T014, 2026-12-21 |
| RP-277 | An image's progress after a restore isn't audited | Correctness | Accepted | Spec 038 T014, 2026-12-21 |
| RP-278 | A restore loses the apps' releases, so a pinned Deployment can't run | Availability | Fixed | Spec 038 T014, 2026-12-21 |
| RP-279 | Each platform backup reads and keeps every release in full | Performance | Accepted | Spec 038 T014a, 2026-12-21 |
| RP-280 | A replaced install trusts a vault whose mark is gone, and reads the mark before each write | Correctness | Accepted | Spec 038 T015, 2026-12-21 |
| RP-281 | One recovery kit opens every Secret and every sign-in | Security | Accepted | Spec 038 T017, 2026-12-22 |
| RP-282 | A services' stop that doesn't end locks people out | Availability | Accepted | Spec 038 T017, 2026-12-22 |
| RP-283 | A platform backup's Secrets pass through a pod in the cluster | Security | Accepted | Spec 038 T017, 2026-12-22 |
| RP-284 | An old install that comes back keeps running its own cluster | Behaviour | Accepted | Spec 038 T017, 2026-12-22 |
| RP-285 | What was removed after a platform backup comes back with it | Security | Accepted | Spec 038 T017, 2026-12-22 |
| RP-286 | Versions are compared by store schema and backup format, with no release numbers | Compatibility | Accepted | Spec 038 T017, 2026-12-22 |
| RP-287 | A platform backup leaves out the cluster's datastore and the machine's own files | Completeness | Accepted | Spec 038 T017, 2026-12-22 |
| RP-288 | A new install whose cluster can't be read starts once without waiting for setup | Safety | Accepted | Spec 033 T006, 2026-12-22 |
| RP-289 | Anyone who can reach a new install can keep its setup locked | Availability | Accepted | Spec 033 T007, 2026-12-22 |
| RP-290 | Setup's fit is an estimate from one laptop's idle figures | Performance | Accepted | Spec 033 T009, 2026-12-23 |
| RP-291 | Setup's progress is public while installing | Security | Accepted | Spec 033 T010, 2026-12-23 |
| RP-292 | The wizard's restore moves the store under a running serendipd | Reliability, security | Accepted | Spec 033 T012, 2026-12-23 |
| RP-293 | The console keeps the setup code in sessionStorage | Security | Accepted | Spec 033 T014, 2026-12-23 |
| RP-294 | GET /v1/setup tells anyone which build answers | Security | Fixed | Spec 033 T015, 2026-12-23; fixed in spec 034 T008, 2026-12-24 |
| RP-295 | serendipd reads a copy of K3s's kubeconfig, taken at each start | Operational | Closed (spec 035 T026) | Spec 033 T016, 2026-12-23 |
| RP-296 | serendipd's unit is sandboxed: a write outside its folders fails | Operational | Accepted | Spec 033 T016, 2026-12-23 |
| RP-297 | The one-command install trusts GitHub's HTTPS and the repo's owners, with no signature | Security (supply chain) | Accepted | Spec 033 plan, T020, 2026-12-24 |
| RP-298 | Root or serendipd's user can set up a new install with the code's file | Security | Accepted | Spec 033 plan, T020, 2026-12-24 |
| RP-299 | A restore through the wizard needs systemd, or a person, to start serendipd again | Availability | Accepted | Spec 033 plan, T020, 2026-12-24 |
| RP-300 | The first administrator's name is set once, at ThunderID's first install | Behaviour | Accepted | Spec 033 plan, T020, 2026-12-24 |
| RP-301 | The DNS token, ACME account key and uploaded keys are Secrets in `serendip-system` | Security | Accepted | Spec 034 plan, T007, 2026-12-24 |
| RP-302 | The Certificates provider depends on the cert-manager that the application platform installs | Coupling | Accepted | Spec 034 plan, T007, 2026-12-24 |
| RP-303 | On K3s the gateway answers on 80 and 443 at every Node's address, not only the primary's | Security, exposure | Accepted | Spec 034 plan decision 7, T010, T019 |
| RP-304 | The invitation command pins a key with `--insecure`; a renewal breaks commands printed before it | Security, behaviour | Accepted | Spec 034 plan decision 9, T013, 2026-12-25 |
| RP-305 | An agent that joined before spec 034 trusts the CA it first fetched over plain HTTP; an agent never updated keeps plain HTTP open | Security, behaviour | Accepted | Spec 034 plan decision 9, T014, 2026-12-25 |
| RP-306 | Changing the identity issuer signs everyone out once | Behaviour | Accepted | Spec 034 plan, T004, 2026-12-24 |
| RP-307 | Apps are the same site as the console | Security | Accepted | Spec 034 T011, 2026-12-25 |
| RP-308 | An address name depends on sslip.io, puts the address in public DNS queries, and changes with the address | Availability, privacy | Accepted | Spec 034 plan decision 1, T008, T019 |
| RP-309 | The platform's names point at one Node: no failover | Availability | Accepted | Spec 034 plan decision 1, T009, T020 |
| RP-310 | With your own domain, its names and the address its records name are public, and the DNS account can get certificates for it | Security, privacy | Accepted | Spec 034 plan "Network safety", T019 |
| RP-311 | The DNS check can't tell whether a Cloudflare token may write records | Behaviour | Accepted | Spec 034 T007, 2026-12-24 |
| RP-312 | The HTTPS check fetches the ACME directory URL its caller gives | Security | Accepted | Spec 034 T008, 2026-12-24 |
| RP-313 | The check looks CAA records up on Linux only | Behaviour | Accepted | Spec 034 T008, 2026-12-24 |
| RP-314 | The wizard's DNS token and uploaded key wait in memory until the HTTPS reconciler writes them | Availability | Accepted | Spec 034 T008, 2026-12-24 |
| RP-315 | A store failure after a secret is written leaves the Secret ahead of the setting | Correctness | Accepted | Spec 034 T008, 2026-12-24 |
| RP-316 | The HTTPS reconciler reads the served certificates on every resync | Performance | Accepted | Spec 034 T009, 2026-12-24 |
| RP-317 | Turning HTTPS on or off restarts every app and the gateway's proxy | Availability | Accepted | Spec 034 T010, 2026-12-24 |
| RP-318 | After a restart, a gateway or DataPlane already serving HTTPS waits for the HTTPS reconciler | Behaviour | Accepted | Spec 034 T010, 2026-12-24 |
| RP-319 | Fields another field manager also owns survive Serendip's apply | Correctness | Watch | Spec 034 T010, 2026-12-24 |
| RP-320 | The console's TLS port listens on every interface | Security | Accepted | Spec 034 T011, 2026-12-25 |
| RP-321 | Over the TLS listener every browser shares one sign-in rate-limit bucket | Security | Accepted | Spec 034 T011, 2026-12-25 |
| RP-322 | The console's key pair is read again every 30 s | Performance | Accepted | Spec 034 T011, 2026-12-25 |
| RP-323 | serendipd edits ThunderID's clients' redirect URIs as the first administrator | Security | Accepted | Spec 034 T012, 2026-12-25 |
| RP-324 | Moving sign-in restarts ThunderID, which fails a platform backup copying then | Availability | Accepted | Spec 034 T012, 2026-12-25 |
| RP-325 | A policy decision waits for a reload of the role index | Performance | Accepted | Spec 034 T014, PR #644, 2026-12-25 |
| RP-326 | The CLI's first login trusts the platform's own root on the person's word | Security | Accepted | Spec 034 plan decision 12, T015, 2026-12-25 |
| RP-327 | On the node, the CLI over `http://127.0.0.1:8088` can't sign in through an https issuer from the platform's own CA | Behaviour | Accepted | Spec 034 T015, 2026-12-25 |
| RP-328 | A restore relies on cert-manager taking the restored internal CA for its own | Compatibility | Accepted | Spec 034 T017, 2026-12-25 |
| RP-329 | A certificate Secret that can't be used fails every platform backup | Availability | Accepted | Spec 034 T017, 2026-12-25 |
| RP-330 | Fixed DNS credentials take effect at cert-manager's next retry of the challenge | Availability | Accepted | Spec 034 T018, 2026-12-26 |
| RP-331 | After a domain change, an app's reported URL can trail the setting's Ready by one resync | Usability | Accepted | Spec 034 T018, 2026-12-26 |
| RP-332 | The gateway takes connections on the records' addresses through Service `externalIPs`, deprecated in Kubernetes 1.36 | Compatibility | Accepted | Spec 034 T019, 2026-12-26 |
| RP-333 | An ACME directory change removes the old directory's Issuer while an issue against it may be in flight | Correctness | Watch | Spec 034 T019, 2026-12-26 |
| RP-334 | The suggested records prefer any address that isn't public, even one no other machine reaches | Usability | Accepted | Spec 034 T019, 2026-12-26 |
| RP-335 | HTTPS on costs about 11.6 MiB of idle memory on the L480 | Performance | Accepted | Spec 034 T019, 2026-12-26 |
| RP-336 | Right after a restart, the HTTPS setting reads not Ready for about a minute | Honesty, noise | Accepted | Spec 034 T020, 2026-12-26 |
| RP-337 | The internal CA has no name constraints: an Owner's domain choice is what clients trusting it trust | Security | Accepted | Spec 034 T022, 2026-12-26 |
| RP-338 | A join code an old agent sends over plain HTTP is refused unread, so it stays redeemable | Security | Accepted | Spec 034 T022, 2026-12-26 |
| RP-339 | Replacing the internal CA isn't handled: the agent channel hands out the old CA until its own certificate is reissued | Correctness | Watch | Spec 034 T022, 2026-12-26 |
| RP-340 | Version numbers given to releases from before the upgrade are a best effort, and permanent | Correctness | Accepted | Spec 035 T006, 2026-12-26 |
| RP-341 | An alert that fires while a delete waits for approval makes that approval fail | Correctness | Watch | Spec 035 T012, 2026-12-26 |
| RP-342 | A web app that asks for its files from the root opens as a blank page | Correctness | Closed | Spec 035 T018, 2026-12-27 |
| RP-343 | An app's address can be guessed from its name | Security | Accepted | Spec 035 T040, 2026-12-27 |
| RP-344 | Serendip sends each app one request after a rollout | Correctness | Accepted | Spec 035 T041, 2026-12-27 |
| RP-345 | OpenChoreo 1.4 renames its API group and template functions | Maintenance | Open | Spec 035, 2026-12-27 |
| RP-346 | Apps from before spec 035 keep hashes for names in the cluster | Operability | Accepted | Spec 035 T042 |
| RP-347 | Repairing an old promotion order can choose its first environment | Behaviour | Accepted | Spec 035, 2026-12-27 |
| RP-348 | An image's name makes Serendip connect to the host it names | Security (low) | Accepted | Spec 035 T041 |
| RP-349 | The Logs page guesses a line's level, and holds a live stream while it's open | Correctness | Accepted | Spec 035 T045 |
| RP-350 | Image tags don't say everything a build was made from | Correctness | Open | Spec 035 T049 |
| RP-351 | Changes write a few more short rows for Activity | Performance | Accepted | Spec 035 T019, T021 |
| RP-352 | A page of Activity can be short, and a narrow role sees only its own part | Behaviour | Accepted | Spec 035 T020, T021 |
| RP-353 | Activity shows an Approval's reason, and titles and summaries people write | Security (low) | Accepted | Spec 035 T020 |
| RP-354 | A new version of the platform can bring a writer the protection doesn't know | Correctness | Accepted | Spec 035 T024 |
| RP-355 | Serendip's own certificate can't be revoked, and has every right in the cluster | Security | Accepted | Spec 035 T025 |
| RP-356 | A release whose protection rules differ shows in Activity as a gap | Operational | Accepted | Spec 035 T027 |
| RP-357 | The report of direct changes goes by the name a tool gives itself | Honesty | Accepted | Spec 035 T028 |
| RP-358 | A process can be made to outlive the terminal it was started from | Security (low) | Accepted | Spec 035 T030 |
| RP-359 | A terminal whose network vanished can stay open on the server for up to 10 minutes | Security (low) | Accepted | Spec 035 T032 |
| RP-360 | Two secrets in one place could have the same name | Behaviour (naming) | Closed | Spec 035 T034 |
| RP-361 | Changing a default provider replaces nothing that runs | Behaviour (providers) | Accepted | Spec 035 T035 |
| RP-362 | A person's own AI tool can drive the CLI's terminal as that person | Security | Accepted | Spec 035 plan, T037 |
| RP-363 | Serendip's words on the sign-in page show for every application of ThunderID's | Behaviour | Accepted | Spec 035 T039 review |
| RP-364 | Several sign-ins of one person in the same second can fail | Behaviour | Accepted | Spec 035 T039 |
| RP-365 | The protection's rules don't go by which application platform is chosen | Limit | Accepted | Spec 035 T039 review |
| RP-366 | A new version that fails after its first 10 seconds still replaces the working one | Availability | Accepted | Spec 035 T039, 2026-12-28 |
| RP-367 | Asking for the password again guards a secret's value, not every way to it | Security | Accepted | Spec 035 T054, 2026-12-28 |
| RP-368 | Serendip's credential controls all of ThunderID | Security | Accepted | Spec 040 plan, 2026-12-29 |
| RP-369 | Only Serendip refuses a blocked person | Security | Accepted | Spec 040 plan, 2026-12-29 |
| RP-370 | ThunderID's management API must stay off the public address | Security | Accepted | Spec 040 plan, 2026-12-29 |
| RP-371 | ThunderID insists on steps Serendip's link flow never uses | Maintenance | Accepted | Spec 040 plan, 2026-12-29 |
| RP-372 | A group change made in ThunderID counts within 5 minutes, or an hour when it's down | Behaviour | Accepted | Spec 040 plan, 2026-12-29 |
| RP-373 | One person can remove another without a second person | Behaviour | Accepted | Spec 040 plan, 2026-12-29 |
| RP-374 | A password link is a key until it's used | Security | Accepted | Spec 040 plan, 2026-12-29 |
| RP-375 | A password is the only way in until ThunderID 2.0 | Security | Accepted | Spec 040 plan, 2026-12-29 |
| RP-376 | Serendip depends on ThunderID flows of its own making | Compatibility | Accepted | Spec 040 plan, 2026-12-29 |
| RP-377 | Groups inside groups cost one call per group | Performance | Accepted | Spec 040 T006, 2026-12-29 |
| RP-378 | A User Administrator can take over someone who has powerful roles but manages nobody | Security | Accepted | Spec 040 T007, 2026-12-29 |
| RP-379 | A group removal the identity provider didn't take leaves the access until it does | Security | Accepted | Spec 040 T009, 2026-12-29 |
| RP-380 | Changing people holds up changes of roles | Performance | Accepted | Spec 040 T009, 2026-12-29 |
| RP-381 | A command on the server and `serendipd` can overwrite each other's change at ThunderID | Reliability | Accepted | Spec 040 T012, 2026-12-29 |
| RP-382 | Serendip asks cert-manager for another try when Let's Encrypt hasn't caught up with itself | Reliability | Accepted | Spec 040 T018, 2026-12-30 |
| RP-383 | A new password may be the old one | Security | Accepted | Spec 040 T019, 2026-12-30 |
| RP-384 | Two apps' names can join up to the same address | Correctness, security (low) | Accepted | Spec 040 T019 review, 2026-12-30 |
| RP-385 | The sign-in service still tells an unknown person from a wrong password, to a program | Security (low) | Accepted | Spec 040 T019, 2026-12-30 |
| RP-386 | A custom role with a wildcard gains the rights over people and groups when Serendip is updated | Security (low) | Accepted | Spec 040 security review, 2026-12-30 |

---

## RP-001 — Every write syncs to disk (`synchronous = FULL`)

- **Kind:** performance vs durability. **Status:** Decided (2026-10-20,
  the user: keep `FULL`).
- **What:** the store runs SQLite in WAL mode with `synchronous = FULL`
  (checked on a live connection: `synchronous = 2`). Every commit is
  forced to disk before the API answers.
- **Cost:** that sync is most of each write's time: about 1–3 ms per
  DELETE on the dev NVMe, 3–7 ms on the simulated T470's virtual disk
  (`profiles/edge-1/bench/results/2026-10-19-spec019-approvals/`).
- **The alternative and why not:** `synchronous = NORMAL` syncs only at
  checkpoints, so writes would get much faster. A process crash would
  still lose nothing, and the database is never corrupted. But on a power
  loss or an OS crash, every commit since the last checkpoint (minutes,
  on a quiet install) is lost, after its effects outside the database
  already happened:
  - a deleted Application comes back, and the reconciler redeploys it;
  - its Secrets come back as records whose values were already erased;
  - a revoked role assignment comes back;
  - the audit log loses the record of what actually happened
    (constitution 8).

  Control-plane stores sync every write for this reason (etcd does).
- **Revisit when:** writes become a measured bottleneck on the reference
  T470 (RP-008). Changing it needs an ADR, measured on the T470, and
  should consider middle grounds (`FULL` only for destructive and
  access-management writes; more frequent checkpoints).

## RP-002 — Recording an Approval adds to every DELETE

- **Kind:** performance. **Status:** Decided (2026-10-20, the user:
  accept; spec 019 T009's target amended).
- **What:** every delete writes its Approval, the Approval's audit row and
  its index entries in the delete's own transaction (spec 019 plan
  decision 2), so a delete never commits without its record.
- **Cost:** about **+0.6 ms mean and +3 ms p99** per DELETE on the dev
  NVMe (paired runs against the commit before spec 019). It's commit
  I/O, not CPU: a profile puts about 75% of a DELETE in SQLite's commit
  and about 3% in recording the Approval. The p99 roughly doubles, which
  fits checkpoints coming about twice as often (inferred). On the
  simulated T470, disk noise was larger than the effect.
- **Why accepted:** deletes are rare and human-paced, and this record is
  what constitution 5 requires. Shrinking it (no audit snapshot of the
  Approval) would weaken constitution 8.
- **Revisit when:** a workload deletes in bulk, or RP-001 is revisited
  (the two move together).

## RP-003 — Approvals only grow

- **Kind:** capacity. **Status:** Open, until the retention spec.
- **What:** every delete adds an Approval of about 2–4 KiB (more for a
  large cascade: each removed resource's last spec is kept for clean-up).
  None are deleted; that's spec 019's rule.
- **Held by:** reads are bounded by indexes and paging (migrations 0006
  and 0007; T009 measured 20,000 approvals at under 22 ms p99), so
  growth costs disk, not speed.
- **Revisit when:** the retention spec is written. The audit log already
  keeps every Approval's snapshot, so archiving loses nothing. Rough
  scale: 50 deletes a day is about 18,000 approvals and 35–70 MiB a year.

## RP-004 — The identity-provider tunnel rides a legacy Kubernetes protocol

- **Kind:** compatibility and security. **Status:** Watch.
- **What:** `serendipd` reaches ThunderID's management API through its own
  in-process port-forward (ADR 0015, `providers/kubernetes`). It uses the
  kubelet's older WebSocket mode, `v4.channel.k8s.io`, not KEP-4006's
  newer SPDY-over-WebSocket tunnel, which would need a SPDY/3.1
  implementation (too heavy for stdlib-only).
- **Risks:**
  - **Upstream removal:** if a future Kubernetes stops passing the older
    mode through the API server, the channel stops working. Verified on
    kind 1.34 and on our K3s pin, v1.36.4+k3s1.
  - **Security-relevant custom code:** a hand-written WebSocket client
    carries ThunderID's full administrator (`system`) token. It checks the
    handshake, bounds frame sizes, refuses a bearer token over plain http
    to a non-loopback host, and never returns pod internals in errors.
    Reviewed in spec 018 T013.
  - **Cost:** about 7 ms per directory read on a warm tunnel; about 39 ms
    when a new one opens (idle tunnels close at 30 s).
- **If it breaks:** only the live directory degrades. Lookups fall back to
  the people seen at sign-in (`source: signedIn`); sign-in and every other
  route are unaffected.
- **Revisit when:**
  - the K3s pin moves (re-run the spec 018 T001 port-forward check first);
  - Kubernetes deprecates the older WebSocket port-forward mode;
  - ThunderID offers fine-grained management permissions, which should
    replace the full administrator token;
  - `serendipd` moves into the cluster, where the Service's address
    replaces the tunnel.

## RP-005 — A deleted Secret's value is erased after its record

- **Kind:** consistency. **Status:** Decided (spec 019 plan decision 7).
- **What:** the Secret's record is deleted first; the approval reconciler
  erases its value from the Secrets provider afterwards, from what the
  Approval recorded, and retries until it succeeds (including across an
  outage and a restart, tested in T008).
- **Window:** seconds normally; as long as the provider is down. In
  between, the value can't be reached: access is decided per Secret
  record, and Secret IDs are never reused. The Approval shows
  `CleanedUp` and `Verified` when it's done.
- **This fixed:** cascades that removed Secrets used to leave their values
  in the provider for good.
- **Revisit when:** a Secrets provider can't make erasure idempotent (a
  repeat erase must succeed).

## RP-006 — Approval pages can come back short

- **Kind:** behaviour. **Status:** Decided (spec 019 plan decision 1).
- **What:** `GET /v1/approvals` cuts a page before the per-approval read
  check, so a caller who may read few approvals can get short or empty
  pages and must follow `Serendip-Next-After`, as Azure's paged lists do.
- **Revisit when:** a client finds it confusing in practice; a
  scope-aware query could filter before cutting.

## RP-007 — An agent's sponsor can approve its requests

- **Kind:** security. **Status:** Open.
- **What:** the requester can never decide their own request, but an
  agent's sponsor (the person accountable for it) may approve the agent's
  request. Spec 019 allows it.
- **Revisit when:** approval policies for people arrive (spec 019's
  "Scope — OUT"): "not the sponsor" is a natural rule there.

## RP-008 — No measurement on a real T470 yet

- **Kind:** performance evidence. **Status:** Open.
- **What:** every T470 figure so far comes from a simulation: a kind node
  or container with the T470's CPU limits, on the dev machine's Docker
  virtual disk. CPU limits are faithful; disk behaviour isn't, and spec
  019 showed disk dominates writes (RP-001, RP-002).
- **Revisit when:** real reference hardware is available; re-run the
  spec 013 harness and the write benchmarks there before changing any
  durability or profile default.
- **2026-11-28, the first real node:** a ThinkPad L480 (i5-8250U, 4
  cores / 8 threads, 8 GB, NVMe, K3s v1.36.4 with Cilium). `bench-edge1`
  ran twice there (`002-edge1-footprint.md`, "The L480"), and RP-108's
  store benchmark too. It has twice a T470's cores, so CPU and timing
  figures are better than a T470's would be; memory and disk are real.
  The 2-core class and the spec 019 write benchmarks are still to run
  on real hardware.

## RP-009 — Approval list cost scales with page size

- **Kind:** performance. **Status:** Watch.
- **What:** each approval on a page is parsed and gets a read decision
  (one to four existence checks, then a policy decision). A page of 100 is
  7 ms p50 and up to 22 ms p99 on the simulated T470; the total number of
  approvals doesn't matter.
- **Revisit when:** the console needs larger pages, or a faster list;
  caching the existence checks per request would be the first step.

## RP-010 — Timestamps from before fixed-width writes can misorder

- **Kind:** correctness. **Status:** Watch.
- **What:** timestamps are stored as text. Before spec 019 T007a they were
  written with trimmed fractions, which can sort out of order when two are
  less than a microsecond apart. They're now written at a fixed width;
  older rows weren't rewritten.
- **Impact:** at most, two rows written within the same microsecond before
  the change list in the wrong order. Paging approvals is only affected
  for approvals from that window.
- **Revisit when:** ordering bugs appear; a migration could rewrite old
  timestamps.

## RP-011 — A delete path could skip its Approval (Closed)

- **Found:** spec 019 planning: the store wrote an Approval only when the
  request carried one.
- **Fixed:** the store refuses any delete without an approval
  (`store.ErrNoApproval`, T003), with no bypass; a route test also names
  any DELETE route that couldn't attach one.

## RP-012 — An index over every kind taxed every write (Closed)

- **Found:** spec 019 T009. Migration 0006's newest-first index covered
  every kind, so every write anywhere in Serendip maintained it for the
  sake of approvals' paging.
- **Fixed:** migration 0007 replaced it with an approvals-only index.

## RP-013 — An applied migration was edited (Closed)

- **Found:** spec 019 T009, before commit: a fix was first made by editing
  migration 0006 after it was committed. A database that had applied it
  would never have received the change, and its approval queries would
  have failed on the missing index.
- **Fixed:** 0006 restored unchanged; the fix moved to 0007, with a test
  of the migrated schema.
- **Rule:** a committed migration is never edited; fixes go in a new one.

## RP-014 — Writing a new Secret's value can answer 409 after writing it

- **Kind:** correctness. **Status:** Closed, 2026-12-13 (fixed in spec 036
  T010). **Found:** spec 019 T011, live; the code is from spec 009.
- **What:** `SecretReconciler.WriteValue` writes the value to the Secrets
  provider, then updates the Secret's status (`Reachable`). On a Secret
  created moments earlier, the reconciler's first status update can land
  in between, so the second update loses on `resourceVersion` and the API
  answers **409**. But the value *was* written.
- **Impact:** a client is told the write failed when it succeeded. A
  retry writes the same value again, so nothing is lost; it's a confusing
  answer, not data loss.
- **Fix when touched:** on `ErrConflict`, re-read the Secret and retry
  the status update (the value write itself is already done), or set the
  condition through the reconciler instead.
- **Fixed** (spec 036 T010, which made the race likelier: every pass can
  now record a new value version). `WriteValue` retries the status update
  up to 3 times from a fresh read. If all 4 attempts lose, the 409 says
  "the value was written, but recording the write kept losing to other
  changes; the next check records it", and the next pass notices the
  version as a write it didn't record (RP-224).

## RP-015 — The console shows an agent's sponsor as a subject ID

- **Kind:** usability. **Status:** Open. **Found:** spec 019 T011.
- **What:** on the Approvals pages, "Sponsor:" shows the person's subject
  (for example `01900000-…0030`), which is how an Approval records it.
- **Fix when touched:** resolve it through the directory the Access
  control page already uses (`GET /v1/authorization/directory`), falling
  back to the ID.

## RP-016 — Migration 0006 marks old approvals settled without an audit row

- **Kind:** audit (constitution 8). **Status:** Decided. **Found:** spec
  019 T012 (contract review).
- **What:** migration 0006 sets `status.settled` on approvals recorded
  before the field existed (rejected, expired, failed, or executed and
  verified). That's a data fix by the migration itself: no audit row, no
  `resourceVersion` bump.
- **Why accepted:** it touches only the reconciler's internal bookkeeping
  flag, never a decision or what was removed; it runs once per database,
  in the migration's own transaction; and the migration is in the
  repository, so what it did is on record.
- **Revisit when:** a migration needs to change anything a person decided
  or a resource's desired state. That must be audited like any change.

## RP-017 — The approvals paging cursor can reveal IDs the caller can't read

- **Kind:** data exposure, low. **Status:** Open. **Found:** spec 019 T012
  (security review, confidence 6 of 10; below the reporting bar).
- **What:** `GET /v1/approvals` cuts a page, then filters it by read
  access (RP-006). `Serendip-Next-After` is the last ID of the *unfiltered*
  page. With `?limit=1` and a filter (`?requester=`, `?targetId=`,
  `?phase=`), a caller who can read none of the matches can still learn
  that they exist, their IDs, and roughly how many there are by walking
  the cursor.
- **What doesn't leak:** any approval's content (target, reason, blast
  radius). Approval IDs are random.
- **Fix when touched:** an opaque cursor (for example the page's last
  `created_at` and a sequence, not an ID), or filtering before cutting
  with a scope-aware query (RP-006's fix).

## RP-018 — OpenChoreo's API answers any pod in the cluster, unauthenticated

- **Kind:** security, high. **Status:** Closed, 2026-10-20 (fixed before
  spec 020, at the user's request). **Found:** spec 020 research, 2026-10-20 (OpenChoreo 1.3.1,
  verified from its chart and source). It has existed since spec 010.
- **What:** spec 010 installs OpenChoreo's control plane with
  `security.enabled=false`, so `openchoreo-api` accepts requests with no
  authentication and no authorization. It's a ClusterIP Service on port
  8080, and the chart ships no NetworkPolicy by default.
- **Impact:** any pod in the cluster can create, change or delete
  OpenChoreo resources (projects, components, bindings), and so run
  workloads or remove them. That includes a user's workload, or a
  compromised one. It bypasses Serendip's RBAC, approvals and audit
  entirely. Nothing outside the cluster can reach it.
- **Why it wasn't caught:** spec 010 set the flag to avoid the chart's
  placeholder OIDC issuer, and treated the API as unused. Unused isn't the
  same as unreachable.
- **Fixed:** the OpenChoreo provider's platform defaults now apply
  `serendip-deny-openchoreo-api`, a NetworkPolicy denying all ingress to
  the API's pods (`providers/application/openchoreo/defaults.go`).
  - **It's restored by the foundations loop** if deleted or edited.
  - **Verified live on kind** (kindest/node v1.34.0):
    - Before the fix, an anonymous pod listed projects (HTTP 200).
    - After `serendipd` applied the policy, the same request got no
      answer.
    - The kubelet's probes still pass, and a new Component still deployed
      Ready in about 16 s.
  - **Still to verify live:** K3s enforcement, on the first K3s run.
- **Residual risk:** the policy matches only by the pods' label
  (`app.kubernetes.io/component=api-server`). A future chart that
  relabels them would re-open the API. `VERSIONS.md` requires a
  re-check on every OpenChoreo upgrade. Since spec 035 T028 it isn't silent:
  the protection's `PlatformAPIClosed` condition finds the API's pods by what
  they run, and is False when one isn't covered.

## RP-019 — A local AI assistant can read its person's CLI sign-in

- **Kind:** security, medium. **Status:** Accepted, 2026-10-20.
  **Found:** spec 021 T001.
- **What:** `serendip mcp` runs as the person's own OS user and exchanges
  the person's CLI token for a delegated one, so the AI's calls carry
  spec 018's agent guardrails. But an AI assistant that can run commands
  as the same user (Claude Code can) could read the person's token file
  and call the API as the person, without the guardrails.
- **Why accepted:** any local design shares this. A separate agent secret
  on disk would be just as readable, and so is the person's browser
  session. The guardrails protect against an assistant's mistakes when
  it uses Serendip's tools, not against a hostile process running as the
  person.
- **Mitigations:**
  - the token file is owner-only (0600 or an owner-only ACL);
  - exchanged tokens last 5 minutes, and logout ends them;
  - audit records which calls were delegated.
- **Revisit:** if Serendip gains an OS-keychain store for the CLI, or when
  hosted assistants (no local file) become the main path.

## RP-020 — The catalogue's parity test checks routes, not parameters

- **Kind:** correctness, low. **Status:** Accepted, 2026-10-21.
  **Found:** spec 021 T002 review.
- **What:** `api/catalog` describes each operation's query parameters and
  body by hand. The parity test proves every route has a CLI command and
  an MCP tool (or a reason not to), but not that their parameter names
  match what the handler reads. Handlers ignore unknown query parameters,
  so a misspelt filter would silently filter nothing.
- **Found that way:** the review caught two missing filters
  (`principalType`/`principalId` on role assignments, `label.*` on lists)
  and a required `type` on directory search. All three are fixed.
- **Mitigations:** spec 021 T009's end-to-end tests drive the CLI and MCP
  against a real `serendipd`, which exercises each operation's request.
  A new route's catalogue entry is reviewed with its handler.
- **Revisit:** if a parameter mismatch reaches a user, or when the API
  gains an OpenAPI description the catalogue could be checked against.

## RP-021 — An AI assistant outlives its person's sign-out by minutes

- **Kind:** security, low. **Status:** Accepted, 2026-10-21.
  **Found:** spec 021 T004 contract review.
- **What:** a person's assistant acts with a token exchanged for the
  `serendip-mcp` client. Signing out revokes the person's refresh token,
  and ThunderID then refuses further exchanges (spec 021 T001). But an
  exchanged token already issued is a JWT that `serendipd` verifies
  locally, so it stays valid until it expires.
- **Bound:** the client issues 300-second tokens
  (`thunderid.DelegatedTokenLifetime`), and `serendipd` refuses any
  delegated token living over 1 hour (`oidc.MaxDelegatedLifetime`),
  whatever the client is configured to issue. The operator tool never
  edits an existing `serendip-mcp` client, so an operator who raises its
  lifetime gets up to that hour.
- **Why accepted:** the same holds for every JWT access token Serendip
  verifies, people's included (1 hour). The assistant's window is
  shorter, and it can never do more than the person, under agent
  guardrails.
- **Revisit:** if Serendip gains token introspection or a revocation list,
  or an incident needs an assistant cut off at once. Until then, removing
  the person's role assignments cuts it off immediately.

## RP-022 — A fresh install's `serendip-mcp` bootstrap file isn't verified

- **Kind:** correctness. **Status:** Open, 2026-10-21. **Found:** spec 021
  T004.
- **What:** fresh installs declare `serendip-mcp` in a second ThunderID
  bootstrap file, `71-serendip-mcp-client.yaml`. ThunderID imports
  bootstrap files once, in name order (`VERSIONS.md`). The document's
  shape was accepted live through the management API, but a fresh install
  importing it hasn't been run.
- **Impact if wrong:** a fresh install has no `serendip-mcp` client.
  `serendip mcp` can't exchange tokens, and says so; nothing else breaks.
  The operator tool `cmd/serendip-identity-redirects` creates it.
- **Close:** on the next fresh identity install (a new kind cluster, or the
  real T470 run), check that ThunderID lists the client.

## RP-023 — The MCP protocol and its Go SDK change often

- **Kind:** maintenance. **Status:** Accepted, 2026-10-22. **Found:**
  spec 021 (ADR 0017).
- **What:** MCP's 2026-07-28 revision removed the handshake and sessions,
  and clients still speak 2025 versions. The official Go SDK
  (`modelcontextprotocol/go-sdk` v1.8.0) ships a minor version every one
  to two months, and brings 9 modules.
- **Why accepted:** the user chose less to maintain (2026-10-20). The SDK
  tracks protocol revisions; a hand-written layer would make each one
  ours.
- **Mitigations:**
  - **Contained:** the SDK is confined to `mcp/`, and
    `check-imports.sh` enforces it.
  - **Pinned:** recorded-exchange tests cover both protocol generations,
    and Claude Code 2.1.304's actual requests.
- **Revisit:** if an SDK upgrade breaks a client, the SDK stalls, or its
  dependencies grow (ADR 0017's "Revisit").

## RP-024 — Resource metadata can reflect the request's Host

- **Kind:** security, low. **Status:** Accepted, 2026-10-22. **Found:**
  spec 021 T005 review.
- **What:** `/.well-known/oauth-protected-resource` names the resource,
  and `/mcp`'s 401 names the document's URL. With a console origin
  configured (the normal `serendipd` setup), both use it. Without one,
  they're built from the request's `Host` header.
- **Impact:** a client sending a forged `Host` gets its own forged value
  back. The answer is `Cache-Control: no-store`, so a shared cache can't
  serve it to anyone else. The issuer and client IDs never come from the
  request.
- **Revisit:** if `serendipd` runs behind a cache that ignores
  `no-store`, or without a console origin in production.

## RP-025 — An exchanged token can be exchanged again after sign-out

- **Kind:** security, medium. **Status:** Open, 2026-10-22. **Found:**
  spec 021 T012 security review; verified live on ThunderID 1.0.1.
- **What:** after a person signs out (their refresh token is revoked),
  ThunderID refuses to exchange their access token. But it still accepts
  an **already-exchanged** `serendip-mcp` token as the subject of a new
  exchange. Anyone holding a live delegated token can keep minting fresh
  5-minute tokens after the sign-out, so RP-021's "within 5 minutes" holds
  only for a holder who doesn't do that.
- **Bounds:**
  - **A live delegated token is needed:** one lives only in `serendip
    mcp`'s memory and on its requests to `serendipd`. `serendip mcp`
    never chains: it always exchanges the stored sign-in.
  - **It must be renewed within 5 minutes,** every time, or it dies.
  - **It's always the person, with agent guardrails:** no access
    management, every delete through an approval.
  - **Removing the person's role assignments** stops it immediately.
- **Fix to pursue:** ThunderID's `oauth.token_exchange.token_family:
  inherit` puts exchanged tokens in the subject token's family, so a
  sign-out revokes them. The ThunderID 1.0.1 chart's `deployment.yaml`
  template doesn't expose that setting. Getting it means an upstream chart
  change, or overriding the whole configuration file, which is fragile.
  Until then, Serendip can't tell a chained token from a first one.
- **Revisit:** when the chart exposes the setting, or when Serendip gains
  token introspection.

## RP-026 — Other ThunderID clients' tokens may be exchangeable

- **Kind:** security, low. **Status:** Open, 2026-10-22. **Found:**
  spec 021 T012 security review.
- **What:** `serendip-mcp` is a public client with the token-exchange
  grant, and ThunderID decides whose tokens it accepts as subjects. A
  token ThunderID's own Console received was refused (verified live: it
  has a resource audience, and an exchange with that resource would carry
  that audience, which `serendipd` refuses). A token another
  relying-party app in the same ThunderID received for itself, carrying
  its own client ID as audience, may be exchangeable. That app, or anyone
  who compromises it, could then act in Serendip as that person, under
  agent guardrails.
- **Today:** Serendip's ThunderID has only the `serendip`, `serendip-mcp`
  and Console clients. Its dynamic client registration is enabled in the
  shipped configuration (`oauth.dcr.enabled: true, insecure: false`);
  whether registering needs authentication is to be confirmed.
- **Fix to pursue:** confirm the cross-client exchange with a second
  test app. If it works, restrict which subject tokens `serendip-mcp`
  accepts, if ThunderID allows it. Otherwise keep Serendip's identity
  provider free of other relying parties, and confirm DCR requires
  authentication.

## RP-027 — Tokens aren't bound to the server they were issued for

- **Kind:** security, medium. **Status:** Mitigated, 2026-10-22.
  **Found:** spec 021 T012 security review.
- **What:** the CLI learns which identity provider to sign in with from
  the server it's pointed at. A hostile server could name a real
  provider. The person signs in on the genuine page, and the CLI then
  sends the real tokens to the hostile server, which could replay them to
  the real `serendipd`: the audience is the shared client `serendip`, not
  the server.
- **Mitigation (spec 021 T012):**
  - **The first sign-in to a server is confirmed:** it shows the
    provider, asks, remembers the answer per server, and asks again if
    the provider changes. Without anyone to answer, it refuses unless
    `--yes` is given.
  - **The server's RFC 9728 `resource` must be the server itself.**
  - **A stored sign-in is only ever sent to the server it was made for.**
- **Full fix:** bind tokens to the server with RFC 8707 (`resource=`).
  ThunderID needs a registered resource server for that (spec 021 T001
  finding 1); then `serendipd` checks the audience is its own.

## RP-028 — Migration 0008 changes ownership without audit rows

- **Kind:** audit. **Status:** Decided, 2026-10-22. **Found:** spec 020
  T003 contract review.
- **What:** migration 0008 (Azure-style environments, spec 020 plan
  decision 2) makes changes no person or reconciler made:
  - **It moves each Application** from its Environment up to the
    Environment's Project (owner references, graph edges, a version
    bump).
  - **It creates a Deployment per Component** in that Environment.
  - **Role assignments at an Environment** then cover deployments into
    it, not the Applications that were under it. That changes what a
    person decided when they made the assignment.
- **No audit row is written,** as with 0006 (RP-016). This goes further
  than 0006, and RP-016 said to revisit "when a migration needs to change
  anything a person decided".
- **Why decided this way:**
  - **The change is fixed SQL in the repository,** applied once per
    database, in the migration's transaction.
  - **Every affected role assignment, and every Application it couldn't
    move,** is written to the permanent `migration_notes` table. It's
    logged when the migration is applied (`sqlite.logMigrationNotes`), so
    the record survives the log.
  - **Writing audit rows from SQL** would mean building each resource's
    before and after documents in SQL, which is easy to get subtly wrong.
- **Revisit:** if an operator needs migration changes in the audit trail
  itself, migrations should gain a Go step that writes proper audit
  rows.

## RP-029 — Release listing scans every release; a type change re-releases everything

- **Kind:** performance. **Status:** Accepted, 2026-10-23. **Found:**
  spec 020 T005 reviews.
- **What:**
  - **Listing a Component's releases reads every release in the
    namespace,** and filters by owner in `serendipd`. Releases the
    platform made before spec 020 carry no labels, so a label selector
    would miss them, and they're valid rollback targets. Each release
    embeds the whole component type spec. The legacy-binding cleanup also
    lists every binding on each Application reconcile.
  - **A release is named after its whole content,** the component type's
    spec included. So an OpenChoreo upgrade that changes the component
    type, or a Serendip change to the release format, gives every
    Component a new release on its next reconcile. That's intended (the
    release is a different thing), but it's a burst of writes.
- **Why accepted:** edge-1 runs tens of Components with a few releases
  each, so a list is small. Release creation is idempotent and rate-free.
- **Revisit:** when a list costs measurable time on the T470, or
  releases exceed a few hundred. Options are labelling legacy releases
  once, pruning old releases, or a release index.

## RP-030 — Deployment writes scan every Deployment; platform failures wait for a resync

- **Kind:** performance and resilience. **Status:** Accepted, 2026-10-23.
  **Found:** spec 020 T006 review.
- **What:**
  - **Each Deployment create, update or promote lists every Deployment.**
    The pipeline rule needs the release this Component runs in every
    other Environment. Writes are serialised by one mutex in the
    handler, which also makes "one Deployment per Component per
    Environment" hold under concurrent requests on one control plane.
  - **A failed `Deploy` that isn't "provider not ready"** becomes an
    `EnsureFailed` condition and waits for the next resync instead of
    backing off. This matches the Application and Component reconcilers.
  - **A pipeline naming a since-deleted Environment** keeps failing in
    the Project reconciler until someone edits it. The API checks the
    pipeline only when it's written.
- **Why accepted:** edge-1 has tens of Deployments, so the list is small
  and the mutex is never contended in practice. Consistent failure
  handling across the platform reconcilers is worth more than one being
  different.
  - **Component writes and deletes** (spec 020 T009) are serialised
    the same way, by a process-local lock across their checks. That
    keeps a dependency from being added to a Component being deleted,
    or to a port being removed.
- **Revisit:**
  - **Scan and mutex:** when Deployments reach the hundreds, or when
    more than one `serendipd` writes. Options are an index by Component,
    or a unique constraint in the store.
  - **Failures:** together with the other platform reconcilers, if
    resync latency turns out to hurt.
  - **Deleted Environments:** remove them from pipelines when they are
    deleted.

## RP-031 — Log reads aren't audited; following logs holds connections open

- **Kind:** security and performance. **Status:** Accepted, 2026-10-23.
  **Found:** spec 020 T007.
- **What:**
  - **Reading a Deployment's logs leaves no audit row.** Logs can hold
    sensitive data, which is why they have their own permission
    (`serendip/components/logs/read`, outside Reader). Who read them
    isn't recorded. Secret value reads were the same until spec 035's
    T022, which records them (`docs/architecture/secrets.md`).
  - **Each followed stream holds open:**
    - a client connection;
    - one platform stream per instance (up to 10);
    - a few goroutines.

    That's capped at 3 per caller and 20 per server, for at most 10
    minutes, ending after 5 idle.
- **Why accepted:**
  - The constitution audits mutations. Spec 035 added recorded reads
    for Secret values only: logs are read far more often.
  - The caps bound the cost on a T470: at most 200 platform streams.
- **Also accepted:**
  - **A stalled client** keeps its stream and its place until the
    stream's write deadline, 10.5 minutes at most.
  - **A stream that has started** isn't stopped when the caller's role
    is removed or their session ends. It runs out within 10 minutes.
  - **More than 10 instances:** only the newest 10 are read.
- **Revisit:**
  - **Audit:** if someone needs to know who read an app's logs:
    `sqlite.RecordRead` can write it, once per opened log, not per page.
  - **Caps:** if the console's reconnects make 20 streams too few for
    a team.

## RP-032 — A Deployment's unchanged configuration isn't checked again

- **Kind:** correctness. **Status:** Accepted, 2026-10-23. **Found:**
  spec 020 T008 review.
- **What:** configuration overrides are checked against the platform's
  schema only when they change.
  - A Deployment stored before T008, or under an older component type
    whose schema has since tightened, keeps configuration the current
    schema would refuse. Promoting it, or changing its release, doesn't
    re-check it.
  - Numbers are checked as float64, so integer bounds beyond 2^53 are
    approximate.
- **Why accepted:** re-checking on every write would make promotion and
  rollback depend on the platform answering. The platform still refuses
  invalid configuration when the reconciler deploys it, and the
  Deployment's Ready condition shows that.
- **Revisit:** if a component type upgrade changes its schema
  incompatibly, re-validate stored Deployments when the type changes.

## RP-033 — Two simultaneous package installs could both pass the one-per-capability check

- **Kind:** correctness. **Status:** Fixed, 2026-10-25 (spec 022 T003).
  Accepted 2026-10-23. **Found:** spec 020 T010.
- **What:** the API checks a capability has no package before storing a
  new ProviderInstance. Two requests at the same moment could both pass,
  leaving two packages for one capability. Their installs would compete.
- **Why accepted:**
  - Installing a package is an Owner's rare, deliberate act, made from
    one console screen.
  - A second instance is visible in the API and can be removed through
    an Approval.
- **Revisit:** with the first real package (spec 022). A store-level
  unique constraint on capability would close it.
- **Fixed** by spec 022 T003:
  - **Migration 0009** adds `resources.unique_key`, with
    `UNIQUE (kind, unique_key)`.
  - **The ProviderInstance store keys each new row** with
    `capabilityId/environmentId` (`resource.ProviderInstanceKey`).
  - **A racing install gets 409.** In a test, 20 racing installs left one
    row; without the key, 2–3 got through.
  - **Existing duplicates:** only the oldest is keyed, and each other one
    gets a migration note. The reconciler still marks it `Duplicate`.
  - **Update keeps a keyed row's key in step with its spec.** A change
    onto a taken key gets `ErrDuplicate`. A store without a key function
    leaves keys alone.
  - **What's left:** an unkeyed duplicate stays unkeyed until it's
    removed. So, like before, it could still be edited to collide.

## RP-034 — The console couldn't state a package's measured cost (stated since spec 022); follows reconnect; the Deploy tab lists every Deployment

- **Kind:** honesty and performance. **Status:** Accepted, 2026-10-23;
  the cost part closed 2026-11-09 (spec 022). **Found:** spec 020 T012.
- **What:**
  - **Package cost.** Spec 020 asks the console to say what a package
    costs before it's installed. `GET /v1/packages` carries no measured
    memory or CPU, and neither package has an installer yet, so the
    Packages page reads "Not measured yet: it can't be installed in this
    version". The observability package's description says it's heavy
    on a 16 GB machine. An available package without a stated cost reads
    "Not stated by this server", never a guessed number.
  - **Log following reconnects.** The server ends a followed stream
    after 10 minutes (RP-031). The console reconnects on its own, asking
    only for lines since the last one, so a follow lasts until the
    person stops it or leaves the page. It keeps running while the tab
    is hidden. Each reconnect is authorised again, so a removed role
    takes effect within 10 minutes.
  - **The Deploy and Runtime tabs** read `GET /v1/deployments` every 5
    seconds and keep the Component's own. The API has no filter by
    Component.
- **Why accepted:**
  - No package can be installed in this build, so no one is asked to
    decide without a number.
  - A follow is one of the person's 3 streams, and they started it.
  - Deployments number a few per Component on the target machines, and
    the list is filtered by what the caller may read.
- **Revisit:**
  - **Cost:** before spec 022 or 023 ships an installer, the catalogue
    must carry the measured idle memory and CPU, and the Packages page
    must show them.
  - **Follow:** stop following when the tab is hidden, if streams turn
    out to be held open for hours.
  - **Listing:** add a `component` filter to `GET /v1/deployments` if
    the list grows large.
- **Update, 2026-11-09 (spec 022): the cost part is closed.**
  - **The catalogue carries a package's measured cost**
    (`core/provider.Requirements`, spec 022 T002), and
    `Catalogue.Validate` refuses an installable package without it.
  - **`GET /v1/packages`** returns `requirements` (`null` when not
    measured), `installable` and `notInstallable` (T008).
  - **The Packages page** shows idle and peak cost, where it was
    measured and the fit note, before the install button. An unmeasured
    package reads "Not measured" with no number, and can't be installed
    (T011).
  - **The builds package's numbers** come from T013's run
    (`profiles/edge-1/bench/results/2026-11-06-spec022-simulated-t470/`).
  - **Still accepted, unchanged:** the follow reconnect, and the Deploy
    tab's full list. Spec 022's Builds tab follows the same way.

## RP-035 — The first deploy into a new Environment takes about 70 s to serve

- **Kind:** performance. **Status:** Accepted, 2026-10-23. **Found:**
  spec 020 T014 (`profiles/edge-1/bench/results/2026-10-23-spec020-simulated-t470/`).
- **What:** on the simulated T470, a Component created and deployed into
  a new Environment served after 70 s. Before spec 020, an auto-deployed
  Component served after 16 to 24 s on the same host.
  - The Component is released in under a second. Its Deployment then
    reads Progressing for about 67 s.
  - The platform does more on a first deploy into an Environment: it
    makes the Environment's data-plane namespace and the Application's
    binding to it.
  - The engine re-checks a converging Deployment fast for one resync
    interval (30 s), then only on the 30 s resync. Up to about 30 s of
    the 70 can be that wait.
- **Since measured on a real cluster** (spec 020 T015, `serendip-t018`):
  first deploys into the new staging and production Environments served
  in 18 s and 24 s. The 70 s is the simulated T470's.
- **Why accepted:** memory and CPU don't regress. A first deploy into a
  new Environment is rare. Later deploys and promotions into an existing
  Environment weren't measured, and don't create a namespace.
- **Revisit:**
  - **Measure** a second Deployment into the same Environment, and a
    promotion, to split the platform's time from the engine's wait.
  - **If the wait dominates,** let a converging Deployment keep its fast
    re-checks longer (a `core/reconcile` change, so a reviewed one).

## RP-036 — Right after a restart, Applications, Components and Deployments read not-ready for a few seconds

- **Kind:** honesty and noise. **Status:** Accepted, 2026-10-23.
  **Found:** spec 020 T015 (finding F2).
- **What:** for about 15 s after `serendipd` starts, while the
  application platform capability re-checks the installed stack:
  - each Application reads `ProviderNotReady`;
  - its Components read `WaitingForApplication`;
  - their Deployments read `WaitingForComponent`.

  Nothing changed on the platform, and the workloads keep running. On
  `serendip-t018` it lasted 14 s.
- **Why accepted:** while the platform can't be read, "can't confirm
  right now" is the honest state, and it clears without anyone acting.
  T016 made the Deployment's message carry the Component's own reason
  ("it isn't ready (WaitingForApplication)") instead of claiming it has
  no release.
- **Revisit:** if people take the flicker for an outage, keep the last
  observed state with a "not re-checked since the restart" note instead
  of flipping to not-ready.

## RP-037 — Only the builds package declares its resource requirements in code (spec 022); older providers don't

- **Kind:** honesty and documentation. **Status:** Closed, 2026-12-22
  (spec 033 T005): every always-on provider now declares its measured cost
  (`requirements_platform.go` in compute, networking, secrets, the
  application platform, gateway and identity, from the L480's idle run of
  2026-11-29), and setup adds them up. Their "peak" is the highest idle
  sample: nothing measured them under load. Mitigated, 2026-11-09
  (spec 022). Accepted 2026-10-23. **Found:** spec 020 T016 contract
  review.
- **What:** `providers/CLAUDE.md` and `provider-model.md` say a provider
  declares its capabilities, resource requirements (RAM and CPU on
  reference hardware), health check and upgrade behaviour.
  - **No provider declares RAM and CPU in code.** That includes the
    OpenChoreo provider spec 020 extended. Their measured footprints live
    in the benchmark results
    (`profiles/edge-1/bench/results/`, `002-edge1-footprint.md`) instead.
  - **True of every provider since before spec 020.** It isn't new with
    this spec.
- **Why accepted:** the measured numbers exist and are what's honest to
  quote (constitution 6). A declared number nothing measures would be
  worse.
- **Revisit:** when the provider registry gains a requirements field.
  Spec 022's packages need it anyway, to state a package's cost before
  installing it (RP-034). Fill it from the benchmark results then.
- **Update, 2026-11-09 (spec 022): mitigated.**
  - **The registry gained the field:** `core/provider.Requirements`
    (idle and peak memory and CPU, where and when it was measured, and a
    fit note), carried by each catalogue `Package` (T002).
  - **The builds package declares it,** from T013's measurement, in
    `providers/build/openchoreo/requirements.go`: idle 453 MiB and 19
    mcores, peak 1129 MiB and 1787 mcores, stated at the node level
    (RP-046).
  - **Enforced:** a package without `Requirements` can't be installed.
  - **What's left:** the always-on providers (K3s, OpenChoreo's
    platform, OpenBao, Thunder, the gateway, storage) still don't
    declare theirs; that was out of spec 022's scope. Their numbers stay
    in the benchmark results.
- **Revisit:** when a spec next changes one of those providers, or
  before the observability package (spec 023) gets an installer, which
  must declare its own.

## RP-038 — Build steps run privileged, without user namespaces

- **Kind:** security. **Status:** Open, 2026-10-24. **Found:** spec 022
  T001 spike.
- **What:** `podman` needs a privileged container. Upstream's templates
  pair that with `hostUsers: false`, so root in the build is unprivileged
  on the host. On kind that fails for every pod: kind's own OCI hook
  (`/kind/bin/mount-product-files.sh`) can't run inside a user namespace.
  So Serendip's build step runs `privileged` without it.
  - **What could happen:** a malicious Dockerfile or build dependency could
    escape to the node as root.
- **What holds it today:**
  - only Serendip's own `serendip-dockerfile` template runs; no
    person-supplied workflows;
  - builds run in their own namespace (`workflows-serendip-builds`);
  - triggering a build needs `serendip/builds/write`.
- **Revisit:** on the first K3s run (spec 022 T013). If user namespaces
  work there, set `hostUsers: false` wherever it works. Detail:
  `specs/022-builds/plan.md`, "Spike findings" item 3.

## RP-039 — The workflow plane's Argo CRDs outlive its removal, and every Helm run downloads them

- **Kind:** footprint, network. **Status:** Decided, 2026-10-24.
  **Found:** spec 022 T001 spike.
- **What:** the workflow-plane chart's Argo subchart installs its eight
  `argoproj.io` CRDs through a pre-install/pre-upgrade hook Job
  (`crds.full=true`), not as Helm-owned objects.
  - **They survive `helm uninstall`.** Removing the builds package
    leaves the definitions behind. Nothing runs from them.
  - **Every install and upgrade runs the Job,** which downloads the full
    CRDs from GitHub. That's part of the 19–24 s a no-change `upgrade
    --install` costs, and makes each such run depend on github.com.
- **Why decided:** deleting `argoproj.io` CRDs could break a person's own
  Argo installation. Leaving definitions matches the Gateway API stance.
  The resync fingerprint (spec 022 decision 8) means Helm, and so the
  download, only runs when something changed.
- **Revisit:** if the chart starts owning its CRDs, or if offline installs
  become a goal (`crds.full=false` ships minimal CRDs inside the chart).
- **Update, 2026-11-09 (T013, RP-046):** the installer now sets
  `argo-workflows.crds.full=false` and `crds.keep=true`.
  - **The CRDs are the chart's minimal set,** owned by Helm. No Job runs
    and nothing downloads from GitHub, so a full Helm run fell from 23 s
    to 5 s.
  - **They still outlive removal** (`helm.sh/resource-policy: keep`), so
    the decision above stands, and a reinstall adopts them.
  - **New:** full CRDs left by an earlier install, or by a person's own
    Argo, carry no Helm ownership, so the install refuses them
    ("exists and cannot be imported"). Before, the Job would have
    overwritten them. Delete them by hand when no Workflows are left
    (`providers/build/openchoreo/VERSIONS.md`).

## RP-040 — A repository's own contents can't be checked before its build

- **Kind:** security. **Status:** Open, 2026-10-24. **Found:** spec 022
  T002 review.
- **What:** `ValidateComponentSource` keeps a Component's `repository`,
  `branch`, `path` and `dockerfile` shell-inert. `path` and `dockerfile`
  can't start with `-` or `/`, and have no `.` or `..` segment. But a
  symlink inside the cloned repository can still point outside the build
  context, and nothing can see that before the clone.
  - **What could happen:** a build reads a file outside its context, from
    the workspace or the privileged build container (RP-038).
- **What holds it today:**
  - `podman build` resolves `COPY` and `ADD` sources within the context;
  - the workspace volume holds only that run's checkout;
  - triggering a build needs `serendip/builds/write`.
- **Spec 022 T005 (2026-11-01):** the build step now refuses a `path`
  whose real directory, or a `dockerfile` whose real file, is outside the
  checkout (`pwd -P` and `realpath`, checked in the `podman-runner:v1.2`
  image against symlinks to `/` and `/etc/passwd`). The scripts quote
  every value; what keeps a value from being read as an option is the
  validation (an HTTPS or SSH URL, a full commit ID, and no leading `-`).
  Symlinks *inside* the context are still `podman`'s to resolve.
- **Revisit:** if build methods other than a Dockerfile arrive.

## RP-041 — The build registry listens on the node's network without authentication

- **Kind:** security. **Status:** Open, 2026-11-01. **Found:** spec 022
  T005.
- **What:** the builds package's `registry:2` runs with `hostNetwork` on
  port 5000, so workloads can pull `localhost:5000/...` with no node
  configuration (T001 item 2). It listens on every node address, with no
  authentication and plain HTTP. Builds push to it through its Service,
  which reaches the node's address, so it can't listen on `localhost`
  alone.
  - **What could happen:** anyone who can reach the node on port 5000 (on
    a laptop, the local network) can pull images built from source, or
    push one under a name a workload will pull next.
- **What holds it today:** nothing in Serendip. A host firewall closing
  port 5000 to everything but the node itself closes it.
- **Revisit:** in spec 022 T015's security review. Candidates: a
  NetworkPolicy can't cover `hostNetwork` pods, so registry `htpasswd`
  auth with a pull Secret, or the containerd mirror (multi-node) with the
  registry back on the pod network.
- **Update, 2026-11-09 (T015 security review): wider than the LAN, and
  tags can be overwritten.**
  - **Who can push:** not only the LAN. Any pod in the cluster, and any
    build's own `RUN` steps (RP-049), reach the node's port 5000.
  - **What they can replace:** image names are predictable
    (`serendip/cmp-` and 10 hex characters of the Component ID's hash),
    and tags are the commit's first 12 characters, public for a public
    repository. Workloads pull by tag. A push over an existing tag runs
    the attacker's image at the victim's next pull (a new node, image
    garbage collection, an eviction).
  - **Fixes, in order:** record the pushed digest (`podman push
    --digestfile`) and deploy `repository@sha256:...`, which ends the
    overwrite; then registry `htpasswd` auth with a pull Secret, which
    ends anonymous push and pull. Both change the build workflow and the
    deploy path, and need a live run: a follow-up spec, not T015.
  - **Until then:** a host firewall closing port 5000 to the LAN; nothing
    yet stops an in-cluster pod. A single-team laptop (the target) is the
    case where that's tolerable.

## RP-042 — A followed build log polls the cluster while it waits for a step

- **Kind:** performance. **Status:** Accepted, 2026-11-01. **Found:** spec
  022 T006 (go-reviewer).
- **What:** `BuildLogs` with follow streams the steps one after another.
  - **While a step's pod doesn't exist yet,** or its container hasn't
    started, it polls every 2 s.
  - **Each poll costs up to three API reads:** a pod list, the
    `WorkflowRun` and the Argo Workflow.
  - **The cost is per follower.** Each open console tab or `--follow`
    adds its own polling.
  - **While a step is running,** it's one ordinary streamed request.
- **Why accepted:** the wait is short. It's the gap between steps, or an
  image pull. And followers are few on one machine. A watch would cost a
  held connection per follower anyway.
- **Revisit:** in T013's footprint run, if a followed build shows on the
  API server or `serendipd`. Candidates: back off from 2 s to 10 s, or
  share one poll between followers of the same Build.

## RP-043 — Auto-build's head read runs on the reconcile loop

- **Kind:** performance. **Status:** Accepted, 2026-11-06. **Found:** spec
  022 T007.
- **What:** the Component reconciler reads a branch's head inline: one
  HTTPS `GET` of `info/refs` per auto-build Component, at most every
  5 minutes.
  - **The engine is one goroutine,** so a slow repository holds up every
    other reconcile for as long as the read takes. That's at most the
    10 s reconcile timeout (the provider's own cap is 30 s).
  - **When it was last read is kept in memory.** After a restart, each
    auto-build Component is read once on its first pass, early.
- **Why accepted:** a reachable host answers in well under a second
  (T001 item 7: one 2.5 KB response), and a laptop has a handful of
  auto-build Components. Moving the read off the loop would add a worker
  and a hand-off for a cost nobody has measured yet.
- **Revisit:** in T013's poller measurement, or when a slow host shows up
  as resync lag. Candidates: a shorter head-read timeout than the
  reconcile's, or one background poller that enqueues the Component when
  the head moves.
- **Update, 2026-11-09 (T015 security review): it's also an
  availability risk.** Someone with Component write can point many
  auto-build Components at an address that never answers. Each holds the
  one engine goroutine for the 10 s reconcile timeout every 5 minutes, so
  about 30 of them keep it blocked all the time. **Fix, for the
  follow-up:** a 2-3 s head-read timeout, and the background poller
  above. Accepted for now: writing Components already needs a role at
  their Application, and an install is one team's.

## RP-044 — A credential's use is checked only when the Secret or repository changes

- **Kind:** security. **Status:** Accepted, 2026-11-06. **Found:** spec
  022 T008 (go-reviewer).
- **What:** naming a Component's `source.credentialSecret` needs
  `serendip/secrets/value/read` at that Secret (`api/build_handler.go`,
  `sourceChecker`).
  - **When it's checked:** when the credential is newly named, or the
    repository changes. Those are the two ways to send the credential to
    a host the caller chooses.
  - **When it isn't:** someone with Component write, but not the value,
    may still change the branch, path, Dockerfile or auto-build of a
    Component that already has a credential. That picks which of the
    repository's code a build runs, with that credential cloning it.
- **Why accepted:** the credential never reaches the code the build runs.
  - **The Git Secret is mounted only in the checkout step**
    (`providers/build/openchoreo/workflow.go`). Git reads it through a
    `GIT_ASKPASS` script in that container's own `/tmp`, so it isn't
    written into `.git/config`.
  - **The build step**, which runs the Dockerfile, mounts only the
    workspace (the checked-out source) and its own storage.
  - **So a Dockerfile can't print the credential** into the build logs.
  - **The checks wouldn't stop the code anyway.** Anyone who can push to
    the configured branch already changes what's built, without a
    Serendip edit.
  - **Escaping the privileged build pod** is RP-038's risk, for any build
    of code the caller controls.
- **The condition this rests on:** the credential stays out of the build
  step, and out of the workspace (`/mnt/vol`) the two steps share. Today
  the checkout writes only the source there. The remote in `.git/config`
  is the plain URL. **Revisit at once** if the build step ever mounts the
  Git Secret, gets the credential in its environment, or shares a
  container or `/tmp` with the checkout. The same goes if the checkout
  writes a credential helper, a `.netrc`, or a URL with the credential in
  it into the workspace. Also revisit if a build method other than
  the Dockerfile workflow is added. Then the check must cover every
  source field.

## RP-045 — A package's Helm release left locked is recovered by undoing the unfinished operation

- **Kind:** operability. **Status:** Accepted, 2026-11-06. **Found:** spec
  022 T013 (the package footprint run).
- **What T013 found:** the builds package couldn't be installed at all.
  - **The cause:** the engine caps each reconcile at 10 s, and the
    installer ran Helm (`--wait`, up to 10 min) inside it.
  - **What happened:** Helm was killed after ~8 s, which left the release
    `pending-install`. Every retry then failed with "another operation
    (install/upgrade/rollback) is in progress": 163 failed runs in 20
    minutes.
  - **Why the tests missed it:** T012's acceptance tests use fake
    installers.
- **The fix:**
  - **`core/reconcile` runs each package's install and removal as a
    background job** (`packagejob.go`), at most one per package, with
    its own 30-minute bound. A reconcile waits 3 s for the job and
    otherwise reads Installing and comes back. A removal's clean-up
    answers `ErrPackageBusy` until its job finishes.
  - **The builds installer recovers a locked release:** a pending first
    install is uninstalled, and a pending upgrade or rollback is rolled
    back. Then it installs again.
  - **The base charts do the same** since bug #572 (2026-12-20): cert-manager,
    the application platform, the gateway and identity (`helm.Install`).
    Identity's first install also loses its leftover setup job and pods, or
    the next install would fail and never be seeded.
    - **A recovery that's itself cut short** is picked up too: an uninstall
      left half-way ("has no deployed releases") is run again.
    - **Checked live** on a throwaway kind cluster, with Helm killed during
      each chart's first install, an upgrade and an uninstall. kgateway's
      controller chart installed too fast to be cut; it has a unit test.
- **What's accepted:**
  - **The lock it recovers is assumed not to be live.** Serendip runs one
    job per package, so a lock it finds was left by a `serendipd` that
    died mid-Helm. If a person runs `helm` on that release at the same
    moment, their operation is undone.
  - **A job doesn't survive a restart.** Its Helm process dies with
    `serendipd`, and the next start recovers the release as above.
  - **A job isn't cancelled when its instance is removed.** The removal
    waits for the install to finish, up to its 30-minute bound.
  - **An installed package keeps reading Ready while a job runs.** The
    reconciler can't tell a resync's slow check from a reinstall after a
    spec edit, so during a multi-minute reinstall Ready=True and
    `Applied` are the previous install's until the job finishes.
  - **A locked release is recognised by Helm's English error text**
    ("another operation ... is in progress", "has no deployed releases"). If a Helm version rewords
    it, the error is returned as-is and the package stays failed until
    someone recovers the release by hand. Check the text when bumping
    Helm.
- **Revisit:**
  - when a second package ships an installer (spec 023);
  - if people report managing these releases with `helm` themselves;
  - if one of the engine's reconcile goroutines is ever allowed to run
    longer than its timeout.

## RP-046 — A package's cost hides outside its own pods: Argo's full CRDs held kube-apiserver ~550 MiB higher

- **Kind:** footprint. **Status:** Mitigated, 2026-11-09. **Found:** spec
  022 T013 (the package footprint run).
- **What T013 found:** the first package run counted only the package's
  namespaces, and stated 34 MiB idle. But the node grew ~950 MiB.
  - **kube-apiserver:** 544 → 1125 MiB, and it stayed there.
  - **cert-manager's cainjector:** 25 → 83 MiB.
  - **The cause:** Argo's eight CRDs with the chart's default
    `crds.full=true` are 4.66 MiB of OpenAPI schema. That's more than every
    other API group in the cluster combined (kgateway 0.9 MiB, OpenChoreo's
    36 CRDs 0.36 MiB). The apiserver builds models from them; the
    cainjector watches every CRD.
- **The fix:**
  - **The builds installer uses the minimal CRDs** (`crds.full=false`,
    852 KB, with `x-kubernetes-preserve-unknown-fields`). kube-apiserver
    then idled at 637 MiB (586 without the package), and the cainjector
    at 30 MiB. The stated idle cost fell from 954 to 453 MiB.
  - **The harness states cost at the node level:** the node's use beyond
    the same run's platform phase, never below the package's own pods. So
    a cost like this can't hide again. The pods' own figure is kept as a
    breakdown.
- **What's accepted:**
  - **No server-side validation of Argo objects.** The minimal CRDs
    accept any `Workflow` body. Serendip writes every Workflow itself
    (through OpenChoreo's `WorkflowRun`), and Argo's controller still
    rejects a malformed one when it runs it.
  - **The node-level figure includes noise.** It takes in whatever else
    the node did during the run, plus ~320 MiB of runtime memory and file
    cache after builds pull their images, part of which the kernel can
    reclaim. It's stated anyway, rounded up, because that's what the node
    held.
  - **A build saturates the T470's two cores** for 2–4 minutes
    (~2000 mcores, the quota). The stated peak CPU says so. Nothing
    throttles builds below that yet.
- **Revisit:**
  - when the next package ships an installer (spec 023): check its CRD
    sizes, and measure it the same way;
  - if a build's CPU starves workloads in real use (a CPU limit on the
    build step);
  - on a real T470 (RP-008).

## RP-047 — A followed build log's first lines can be a few short of `tailLines`

- **Kind:** correctness (low). **Status:** Accepted, 2026-11-09.
  **Found:** spec 022 T014 (U3), fixed in part in T015.
- **What:** Argo writes a few lines of its own (`argo=true`) into a
  build step's main container. Serendip filters them out, but Kubernetes
  has already cut the tail. With `tailLines=5`, a step returned 2 lines.
- **The fix (T015):** a recent read asks Kubernetes for `tailLines + 20`
  and keeps the last `tailLines` of the step's own lines, so it returns
  the number asked for.
- **What's accepted:** a follow can't be trimmed the same way: it can't
  know where the backlog ends and the live lines begin. It asks for
  exactly `tailLines`, so its first lines can be a few short. New lines
  are all passed on.
- **Revisit:** if a client relies on an exact backlog when following.

## RP-048 — A source Component keeps running an earlier source's image until its current source builds

- **Kind:** correctness. **Status:** Decided, 2026-11-09 (spec 022 T015;
  T014 finding F2).
- **What T014 found:** a source Component ran only the newest successful
  build of its *current* source (plan decision 7). Once `source` changed
  and that build failed, its `status.image` emptied, it read "workload is
  not deployed", and its Deployments read `WaitingForComponent`. Yet the
  platform kept serving the earlier release.
- **The decision:** until the current source has a successful build, the
  Component runs the newest successful build of any earlier source, and
  says so. A new `Built` condition is on every source Component: True
  (`Built`) for a build of the current source, else False
  (`WaitingForBuild`), naming the build still running and why the
  current source isn't built. With no successful build at all, it reads
  `WaitingForBuild` and runs nothing, as before.
- **The cost:** Ready can read True while the current source isn't built;
  `Built` is where that shows. And a change to other fields in the same
  edit as the source (a port, an environment variable) rolls out with the
  earlier image, as it would on an image Component. `Built`'s message
  names the latest build's phase, so the Component is written once per
  phase change of that build (a few writes per build), not only when the
  image changes.
- **Revisit:** if people want a source change to stop the Component until
  it builds; that would be an opt-in, not the default.

## RP-049 — A build's own steps reach the whole cluster network

- **Kind:** security (medium). **Status:** Open, 2026-11-09. **Found:**
  spec 022 T015 security review.
- **What:** nothing limits where build pods in
  `workflows-serendip-builds` connect. A Dockerfile's `RUN curl ...` can
  reach in-cluster Services (PostgreSQL, OpenBao, internal APIs), the
  node's own ports, and the registry (RP-041).
- **Why not fixed in T015:** a policy that allows DNS, the registry and
  the internet but not the pod and Service ranges needs those ranges per
  install, and has to be checked live against Cilium. RP-038's escape is
  the larger risk on the same pods.
- **Fix:** a NetworkPolicy (or CiliumNetworkPolicy) on the build pods,
  applied by the installer.
- **Revisit:** with RP-038 and RP-041, in a follow-up builds-hardening
  spec.

## RP-050 — A build's credential copy is a plain Secret on the node while its run lasts

- **Kind:** security (low). **Status:** Accepted, 2026-11-09. **Found:**
  spec 022 T015 security review (plan decision 3 said it would be
  recorded; it wasn't until now).
- **What:** a private repository's credential is copied into Secret
  `<run>-git` in `workflows-serendip-builds` before its run starts, for
  the checkout to mount. While it exists, cluster admins, controllers
  with Secret read (Argo, OpenChoreo), anyone who can create pods in that
  namespace, and a build that escapes its pod (RP-038) can read it.
- **What holds:** it's never in a status, a log or the audit log (T014
  searched for it), and the build step doesn't mount it (RP-044's
  condition). Since T015 it's deleted as soon as the build reconciler
  sees the run end or expire, as well as with the Build, a cancel and the
  package's removal (T014 F3). Before, it lasted until the Build or the
  package was removed. That first delete is best-effort: if it fails, the
  build is still recorded as finished (it's logged), and the copy then
  lasts until the Build or the package goes, as before.
- **Revisit:** if builds move to short-lived per-run tokens (a Git host's
  app tokens), or the secrets capability can mount values itself.

## RP-051 — Auto-build reads any HTTPS address a Component names, internal ones included

- **Kind:** security (low). **Status:** Accepted, 2026-11-09. **Found:**
  spec 022 T015 security review.
- **What:** a Component's repository may be an IP address, `localhost`
  or any port, so whoever writes Components can make `serendipd` send a
  `GET` to an internal address.
- **What contains it:** HTTPS only, with certificates checked against the
  system's roots (self-signed internal endpoints, the kube-apiserver
  included, fail); a fixed path (`/info/refs?service=git-upload-pack`);
  the answer capped at 8 MiB, under a 30 s timeout and the reconcile's
  10 s; errors only in `serendipd`'s log, with the status saying only
  that it couldn't reach. Redirects stay HTTPS, and Go drops the
  credential on a redirect to another host.
- **Fix if wanted:** a dialer hook refusing loopback, link-local and
  private addresses unless an admin allows them. A self-hosted Git server
  on the LAN is a real case, so they can't simply be refused.
- **Revisit:** if Component write is ever given to people who shouldn't
  probe the network `serendipd` sits on.

## RP-052 — Build steps have no CPU or memory limits

- **Kind:** footprint, availability. **Status:** Open, 2026-11-09.
  **Found:** spec 022 T015 security review (T013 saw the CPU side: a
  build saturates the T470's two cores, RP-046).
- **What:** the `serendip-dockerfile` workflow sets only the workspace's
  storage. A Dockerfile can use all of the node's memory and CPU, and on
  one laptop that's the control plane's too.
- **Why not fixed in T015:** a limit has to be measured. Too low, and
  ordinary builds (a `go build`, an `npm install`) fail or crawl.
- **Fix:** requests and limits on both steps, sized from a measured run on
  the simulated T470, and stated in the package's cost.
- **Revisit:** in a follow-up builds-hardening spec, or as soon as a build
  starves a workload.

## RP-053 — Logs written while the log store is unreachable are dropped

- **Kind:** correctness, operability. **Status:** Open, 2026-11-12.
  **Found:** spec 023 T001.
- **What:** Fluent Bit (the observability package's collector) retries a
  failed flush a few times and then drops the batch ("cannot be
  retried"). Lines written while the store can't be reached never arrive.
  - The spike lost them twice:
    1. at install, when the plane chart's own NetworkPolicy blocked the
       `hostNetwork` collector;
    2. after a Docker restart changed the node's IP and the pinned rule
       stopped matching.
  - The pods' own logs are untouched, so recent lines are still readable
    on the Runtime tab while the pods live.
- **Mitigation (plan 023):** the node rule is built from the live `Node`
  addresses and checked on every resync, so an IP change is repaired
  within one resync. The readiness checks cover Fluent Bit's delivery.
- **Possible fix:** Fluent Bit's filesystem buffering with a larger retry
  limit, so batches survive a store outage. It costs disk and must be
  measured.
- **Revisit:** in spec 023 T012 (measure buffering), or if stored logs are
  ever used as an audit source.

## RP-054 — The observability adapters answer unauthenticated queries

- **Kind:** security, medium. **Status:** Open, 2026-11-12.
  **Found:** spec 023 T001.
- **What:** OpenChoreo's logs and metrics adapters, which Serendip queries
  (plan 023 decision 4, amended), have no authentication. Anything that
  can reach them reads every Component's logs, scoped by any IDs it
  sends; an omitted ID widens the scope to the whole namespace.
- **Mitigation:**
  - **NetworkPolicies:** the plane chart's policy, plus Serendip's,
    admit only pods in the observability namespace, and the nodes to
    OpenObserve's ingest port. Checked live on kind: a workload pod and
    a `hostNetwork` pod both time out.
  - **Serendip's own scoping:** it reaches the adapters only through the
    API server's Service proxy, with its own credentials. It always sends
    all three IDs, and drops any returned line that isn't the target's.
- **Residual:**
  - **Enforcement depends on the CNI.** kindnet admitted the API server's
    proxy traffic while blocking `hostNetwork` pods; K3s must be checked
    (T013, and RP-018's open item).
  - **Policies match by label,** so a relabel in a future chart re-opens
    them. The installer's checks verify that each selector matches a pod.
- **Revisit:** on every OpenChoreo or module upgrade (`VERSIONS.md`), and
  if the Observer's authorization becomes usable with Serendip's
  identity.
- **Spec 025 T006:** connection records are read the same way: SQL on
  the logs store's search API, over the port-forward, with the admin
  credentials, scoped by Deployment names Serendip reads from the
  cluster (never caller text).
- **Spec 025 T007:** traces too, scoped by the identity columns the
  collector attests (RP-086). The tracing module's adapter is off, so it
  adds no unauthenticated endpoint; its collector's OTLP ports take spans
  from any pod (RP-092).

## RP-055 — OpenObserve's log search slows as stored logs grow

- **Kind:** performance. **Status:** Accepted, 2026-11-14.
  **Found:** spec 023 T003.
- **What:** on the simulated T470, OpenObserve's mean search time went
  from 0.24 s in the first 10 minutes under load to 0.53 s over 2.5 hours
  (worst 3.1 s), with about 100 MiB stored. OpenSearch averaged 0.13 s and
  SigNoz 0.05 s on the same load (ADR 0021).
- **Why accepted:** it is the lightest store by far, and half a second is
  fine for a log tab. Retention is 3 days, which bounds the data searched.
- **Mitigation:** searches are always scoped to one Component and a time
  window (plan 023 decision 6), and the default window is short.
- **Revisit:** if T013's run on the reference laptop shows searches over
  2 s, or if retention grows. Options then: a narrower default window, or
  OpenObserve's own tuning (a larger `ZO_MEMORY_CACHE_MAX_SIZE`).
- **Spec 024 T011 (2026-11-16):** with 200 alert rules evaluating beside
  the same load, the alert queries plateaued over 2.5 hours (mean 255 to
  205 ms, p95 1.1 to 0.8 s, worst 4.9 s). They're `limit = 1` counts over
  5 or 15 minutes. That plateau stands for the 3 days of data the plan
  asked for (the user's choice of method). The load driver's own searches
  were slower with the rules competing: mean 0.90 s, worst 5.1 s. That's
  still under this entry's 2 s revisit line on average, but the worst
  case is over it. The rules' load on OpenObserve is RP-080.

## RP-056 — Serendip's plain Prometheus must keep matching the metrics adapter

- **Kind:** operability, correctness. **Status:** Accepted, 2026-11-14.
  **Found:** spec 023 T003.
- **What:** ADR 0021 replaces the metrics module's kube-prometheus-stack
  with plain Prometheus, configured by Serendip to look like it to the
  module's adapter:
  - the Service name and port the adapter's address fixes;
  - the scrape job names;
  - kube-state-metrics' metric and label allowlists.
  An upgrade that changes the adapter's queries or its address breaks
  metrics with no install error: queries return empty series.
- **Why accepted:** it saves about 450 MiB at idle and leaves nothing in
  kube-apiserver after removal (the module's 10 CRDs held about 390 MiB
  there until a restart).
- **Mitigation:**
  - `VERSIONS.md` lists what to re-check on every module upgrade.
  - The installer's readiness check runs a real `resource` query for a
    known pod and fails if its series are empty (T005).
- **Revisit:** on every metrics module upgrade, or if a later alerts spec
  needs the operator anyway.

## RP-057 — ThunderID's Service-proxy calls drop a kubeconfig's bearer token

- **Kind:** correctness (latent). **Status:** Watch, 2026-11-14.
  **Found:** spec 023 T005.
- **What:** `kubernetes.Client.HTTPClient()` returns the client's
  TLS-configured `http.Client`, but the bearer token is added per request
  inside the client's own calls. `providers/identity/thunderid`
  (`ready.go`, `clients.go`) sends Service-proxy requests through
  `HTTPClient()` directly, so with a token-based kubeconfig they would
  answer 401.
- **Why it holds today:** K3s and kind kubeconfigs authenticate with
  client certificates, which the transport carries.
- **Mitigation:** new proxy callers use `Client.PostRaw` or the other
  path-taking calls, which send the token (the observability installer
  does).
- **Revisit:** before supporting a token-based kubeconfig (a managed
  cluster, a service-account kubeconfig), or the next time ThunderID's
  provider is touched. The fix is to move those calls onto the client's
  own request path.

## RP-058 — Stored-log pages and tied timestamps

- **Kind:** correctness. **Status:** Accepted, 2026-11-14.
  **Found:** spec 023 T006.
- **What:** stored-log searches page by time
  (`providers/observability/openchoreo/provider.go`, `search`). The cursor
  holds a time and how many lines at that time were already returned.
  The logs adapter sorts by timestamp with no tiebreak, and the stores
  keep microseconds.
  - **Lines that share a microsecond** are counted in the order the store
    returns them. If the store returns tied lines in a different order
    on the next query, a page boundary inside the tie can repeat one line
    and skip another.
  - **A tie group larger than one answer (1,000 lines)** is passed on as
    far as it fits, then skipped, and the page says `truncated`.
- **Why accepted:** a page boundary has to fall inside a tie for either
  to matter, and a thousand lines in one microsecond from one Deployment
  doesn't happen with ordinary logging. Lines from different targets are
  never confused: ties keep the targets' order.
- **Mitigation:** a source that answered in full is never trusted below
  its oldest line; the next round starts there. Tests cover ties across
  targets and page sizes from 1 up, with the end bound inclusive and
  exclusive.
- **Revisit:** if the adapter gains a tiebreak or a cursor of its own
  (T001 found none), use it.

## RP-059 — A re-created platform object hides its predecessor's logs

- **Kind:** correctness. **Status:** Accepted, 2026-11-14.
  **Found:** spec 023 T006.
- **What:** the adapters scope by the UIDs of the OpenChoreo Component,
  Project and Environment (spike finding 5). Serendip resolves them from
  the live objects (`scope.go`). If one is deleted and re-created under
  the same name, by hand or by a reconciler repairing it, it gets a new
  UID, and lines stored under the old one aren't found any more. They
  age out with retention (3 days).
  - **For up to a minute after a re-creation,** resolved UIDs are
    cached, so searches still use the old UID and miss the new object's
    lines. That's narrower, never wider.
- **Why accepted:** Serendip never re-creates these objects in normal
  use, and widening the scope to find them would break the rule that a
  query never reads beyond its targets.
- **Revisit:** if a repair path that re-creates the objects is added.

## RP-060 — Fluent Bit's read-position file stays on the node

- **Kind:** operability. **Status:** Accepted, 2026-11-14.
  **Found:** spec 023 T006, live on `serendip-t018`.
- **What:** the logs module's Fluent Bit keeps how far it has read each
  container log in `/var/lib/fluent-bit/db` on the node (a hostPath).
  Uninstall deletes the namespace, but not that directory. On
  `serendip-t018` it dated from T001's install two days earlier.
  - **On a reinstall,** Fluent Bit resumes where it stopped, so lines
    written while the package was installed before aren't stored again
    (the old store went with the namespace), and only new lines arrive.
  - **On a node that never had the package,** `Read_from_Head` reads
    every container log there (43,507 records in T001).
- **Why accepted:** it's a few kilobytes, and removing it needs a
  privileged pod on each node, which the package shouldn't need.
  Resuming also spares a reinstalled package re-reading every log on
  the node.
- **Revisit:** if a reinstall should bring back earlier logs, or the
  node agent (`serendip-agent`) gains a clean-up step for packages.

## RP-061 — Reported disk use lags, and leaves out the newest data

- **Kind:** honesty of a reported number. **Status:** Accepted,
  2026-11-14. **Found:** spec 023 T006, live on `serendip-t018`.
- **What:** `GET /v1/packages` shows the package's current disk use
  (`usage.go`). The kubelet doesn't measure local-path volumes (T002),
  so each store is asked:
  - **Prometheus** reports its blocks and WAL, which match its volume;
  - **OpenObserve** reports its streams' stored and index sizes. It
    updates them every 10 minutes, and they leave out its write-ahead
    log (the newest minutes of lines) and its metadata database (about
    5 MiB). On a fresh install with the bench's loggers running, they
    read 0 for the first 8 minutes; at 13 minutes they read 0.49 MiB,
    exactly the stored files, while 7.3 MiB was on the volume (5.2 MiB
    of it the metadata database, 1.4 MiB the write-ahead log).
- **Why accepted:** the number is a guide next to a stated budget; the
  volumes' sizes and retention bound the real use. Measuring the volume
  itself needs a `du` from a privileged pod or an exec into the store,
  which the product shouldn't need.
- **Mitigation:** the console (T011) labels it as reported by the
  stores. T012 compares it with a `du` after 2 hours under load.
- **Revisit:** if a store exposes its on-disk size, or local-path is
  replaced by a CSI provisioner whose volumes the kubelet measures.

## RP-062 — OpenObserve's SSRF guard is off

- **Kind:** security. **Status:** Accepted, 2026-11-14. **Found:** spec
  023 T012, on a fresh `bench-t470`.
- **What:** OpenObserve v0.92.2 refuses alert destinations at private
  addresses (its SSRF guard). The logs module's setup Job creates one,
  OpenChoreo's webhook at `http://logs-adapter:9098`, a ClusterIP, so
  on a fresh store the Job fails and the install never becomes Ready.
  `serendip-t018` didn't show it, because its destination already
  existed from the first install. The installer now sets
  `ZO_SSRF_ALLOW_LOOPBACK=true`, as the module's newer releases do. At
  v0.92.2 that skips the create-time check entirely, not only for
  loopback (checked live: the destination was then created).
- **Why accepted:** only Serendip (with the admin Secret, kept in the
  cluster) and the chart's Job can reach OpenObserve's API: the plane's
  NetworkPolicies admit only pods in its namespace, plus the node rule
  to the ingest port. No person or AI creates OpenObserve destinations;
  alerts are spec 024's, through Serendip's API. OpenObserve has no
  allow-list at v0.92.2 to admit only `logs-adapter`.
- **Mitigation:** the policies above; spec 024 must validate any
  destination a person sets before it reaches OpenObserve.
- **Revisit:** when OpenObserve has an allow-list of hosts or CIDRs (a
  chart PR mentioned `ZO_SSRF_ALLOWED_HOSTS`; not in v0.92.2), or when
  spec 024 adds notification channels.
- **Revisited, spec 024 (2026-11-16):** the second condition is met, and
  no person-typed destination ever reaches OpenObserve. `serendipd`
  evaluates rules and sends every notification itself (ADR 0022), so
  OpenObserve has no alert destination but the logs module's own. The
  mitigation is now `core/notify`'s address check at every dial (plan
  024 decision 5, RP-076). The guard stays off for that one webhook.

## RP-063 — The stated disk growth is a 2-hour slope, extrapolated

- **Kind:** honesty of a reported number. **Status:** Accepted,
  2026-11-14. **Found:** spec 023 T012 (go-reviewer).
- **What:** the observability package states 496 MiB a day: the
  volumes' growth over the benchmark's 2-hour disk phase, scaled to 24
  hours, under T002's synthetic load (five loggers, 10 lines a second
  each). A fresh store's first hours aren't steady state: the 31-minute
  load phase before it scaled to 727 MiB a day, as the logs store
  compacted its first data. Neither phase reaches the 3-day retention,
  so the ~1.5 GiB level the note states is growth × retention, not a
  measurement. A real cluster's logging rate can be far higher or lower.
- **Why accepted:** a multi-day run per package is out of proportion
  for v1. The figure only informs the person installing, and the
  package's own volumes (5 GiB logs, 3 GiB metrics, Prometheus capped at
  2 GB) bound the real use whatever the rate. `GET /v1/packages` reports
  the measured current use beside the stated figure.
- **Revisit:** in the full test pass after v1, with a run past the
  retention window on reference hardware.

## RP-064 — Fluent Bit's monitoring port answers any pod on the node

- **Kind:** security (information exposure). **Status:** Fixed in spec
  023 T014 (2026-11-14); accepted in T013 until then. **Found:** spec
  023 T001 (noted in plan.md), checked on `serendip-t018` in T013
  (criterion 9).
- **Fix (T014, the user's choice of option 1):** Fluent Bit runs off the
  host network (`fluent-bit.hostNetwork=false`, `dnsPolicy=ClusterFirst`),
  so the plane chart's policy, which admits only pods in the namespace,
  covers `:2020`. That needed Serendip's own copy of the chart's config
  (RP-065). The node rule `serendip-allow-node-to-openobserve` is gone:
  Fluent Bit's flushes now come from a pod in the namespace. **Checked on
  `serendip-t018`:** from a workload pod, `:2020` timed out by Service and
  by pod IP, and the node's address refused it; the DaemonSet's probes
  pass; a Component's lines were searchable through the API about a
  second after they were written, scoped by its UID.
  - **Not handled:** an install from before T014 would keep the node rule
    until the namespace is removed. Spec 023 was never released, so no
    such install exists outside the test clusters, whose namespace was
    removed first.

The text below is the T013 record.
- **What:** the logs module's Fluent Bit runs with `hostNetwork`, so the
  plane's NetworkPolicies don't apply to it, and its HTTP server listens
  on `0.0.0.0:2020`. From a workload pod in another Project,
  `fluent-bit.openchoreo-observability-plane:2020` answered
  `/api/v1/metrics` (records and bytes per input, filter and output),
  `/api/v2/metrics` (the same as Prometheus text, with the node's host
  name), `/api/v1/uptime` and the version. No log lines, labels or
  pod names. Every other part of the plane (OpenObserve, Prometheus,
  the Observer, both adapters, kube-state-metrics) timed out, by
  Service and by pod IP.
- **Why accepted:** it isn't cheap to close. The DaemonSet's own liveness
  and readiness probes use that port, and on the host network the
  kubelet probes the node's address, so turning `HTTP_Server` off or
  listening on `127.0.0.1` would break them. What leaks is how much the
  node logs, which a workload can roughly see from its own node anyway.
- **Mitigation:** none beyond the content being counters only.
- **Revisit:** if the chart lets the probes be exec-based or the server
  bind to a node-local address; or on a multi-tenant edge profile where
  a tenant's log volume is itself sensitive.

## RP-065 — Serendip carries the logs chart's Fluent Bit config

- **Kind:** maintenance; performance (not re-measured). **Status:**
  Accepted, 2026-11-14. **Found:** spec 023 T014, fixing RP-064.
- **What:**
  - **The copy:** the logs module 0.8.0 hard-codes the kubernetes
    filter's `Use_Kubelet true`, with `Kubelet_Host` at its default of
    127.0.0.1, so off the host network it can't reach the kubelet. Serendip
    embeds the chart's render of its Fluent Bit ConfigMap verbatim
    (`providers/observability/openchoreo/fluent-bit/`), edits two lines
    (`Use_Kubelet false`, `tls.verify On`), applies it as
    `serendip-fluent-bit`, and points the chart at it. Every chart upgrade
    must re-render it; the tests fail if an edited line moved, and
    `Install` refuses rather than the binary panicking at start.
  - **The API server instead of the kubelet:** each Fluent Bit pod GETs a
    pod's metadata from kube-apiserver the first time it tails that pod's
    log, then caches it (no watch). On a single-node edge that is a small
    burst after a restart or a large rollout. T012's footprint
    (`requirements.go`) was measured with the kubelet lookup and wasn't
    re-run.
  - **Drift:** an edited or deleted copy is re-applied within a resync and
    Fluent Bit's pods are restarted (checked live: about 10 s). A
    deliberate change rolls the DaemonSet through a config-hash pod
    annotation.
- **Why accepted:** the alternatives were the kubelet on the node's
  address (also a copy, plus repeating the chart's four credential `env`
  entries, since Helm replaces the list) or leaving RP-064 open.
- **Revisit:** when the logs module makes the kubelet host or
  `Use_Kubelet` configurable (then drop the copy); and in the post-v1
  full test pass, re-run the T012 package benchmark to confirm the
  footprint.

## RP-066 — The plane chart's alert-rule CRD outlives the package's removal

- **Kind:** footprint. **Status:** Decided, 2026-11-15. **Found:** spec
  023 T001 (plan "Spike findings" 16).
- **What:** uninstalling the observability package deletes the
  `ObservabilityPlane`, the three Helm releases and the namespace, but
  Helm leaves the plane chart's `observabilityalertrules` CRD. The
  Prometheus Operator's 10 CRDs, which kept kube-apiserver's memory up
  after removal (plan 023 decision 3), aren't installed at all (plain Prometheus, ADR 0021).
- **Why decided:** the CRD is small, and deleting a CRD deletes every
  object of its kind, which a person's own use could depend on. Same
  reasoning as RP-039's Argo CRDs.
- **Revisit:** if spec 024 (alerts) creates objects of this kind, so
  removal must say what it leaves; or if a re-install with a newer chart
  finds the old CRD's schema in the way.
- **Revisited, spec 024 (2026-11-16):** unchanged. Spec 024 makes no
  `observabilityalertrules` objects (ADR 0022), so the CRD stays empty.

## RP-067 — Stored logs keep what pods print, secrets included

- **Kind:** data exposure. **Status:** Accepted, 2026-11-15. **Found:**
  spec 023 plan (Risks).
- **What:** with the observability package installed, everything a
  container prints is kept in OpenObserve for 3 days, including any
  secret a workload or a build step prints. Live pod logs already showed
  it, but only while the pod lived.
- **Mitigation:**
  - **Stored logs need `serendip/components/logs/read`,** the same action
    as live logs, which the read-only and access-management roles leave
    out (`authorization.md`). An Application's search reads only the
    Deployments the caller may read.
  - **Bounded:** 3-day retention, and removing the package deletes the
    store's volume.
  - **The store itself** is reachable only from its namespace
    (NetworkPolicy; RP-054), and its admin credentials live only in a
    cluster Secret.
- **Residual:** no redaction. A secret printed once is searchable for 3
  days by anyone holding Log Reader on that Deployment, and in the
  volume's files on the node.
- **Revisit:** if a profile needs redaction or a shorter retention for
  some Projects, or when Fluent Bit filters become configurable per
  Project.

## RP-068 — A noisy Component can fill the logs volume before retention acts

- **Kind:** availability, capacity. **Status:** Accepted, 2026-11-15.
  **Found:** spec 023 plan (Risks).
- **What:** retention drops logs older than 3 days, not by size. A
  Component logging far beyond the benchmark's load (about 496 MiB a day
  for five loggers, RP-063) could fill OpenObserve's 5 Gi volume first.
  Then new logs stop being stored (RP-053's dropped lines) until
  compaction frees space. Prometheus has a size cap (2 GB of its 3 Gi)
  as well as its 3 days.
- **Mitigation:** the volumes are bounded, so the node's disk isn't
  filled; the package reports current use (`usage` on
  `GET /v1/packages`, the Packages page) against the stated budget.
- **Residual:** the reported use lags (RP-061). The "no alert" part is
  closed by spec 024 T006: the package's built-in `observability-disk`
  rule warns at 85% of the budget, to the platform's default channels.
- **Revisit:** if a size-based cap for the logs store becomes settable
  in the logs module. (The spec 024 trigger is done: the built-in
  `observability-disk` rule, live-checked in T010.)

## RP-069 — The Telegram bot token is the whole credential

- **Kind:** security. **Status:** Accepted, 2026-11-16. **Found:** spec
  024 plan (Risks); built in T004.
- **What:** anyone holding a bot's token can read the bot's chats
  (`getUpdates`) and send as it. Telegram's Bot API takes the token in
  the URL path (`/bot<token>/sendMessage`), so any error or log that
  carries the URL carries the token.
- **Mitigation:**
  - it's a Secret (`botTokenSecretId`), read at send time and never
    cached; responses show only `secretSet`;
  - errors are cleaned down to the host, and Go's `url.Error` is
    unwrapped (`core/notify/telegram.go`), so no Alert, event or log
    holds it. T010 searched the store, audit rows, events and
    `serendipd`'s log for the live token and found none;
  - naming it on a channel needs the Secret's value read;
  - "Find chat" (`POST /v1/secrets/{id}/telegramchats`) answers chats
    only, never the token, and needs the same value read.
- **Residual:** Telegram itself, and the Secrets provider, hold it.
  BotFather's `/revoke` is the only rotation.
- **Revisit:** if Telegram offers scoped or expiring bot credentials, or
  when reading replies (account linking) needs the bot to read more.

## RP-070 — Alert content leaves the machine

- **Kind:** data exposure. **Status:** Accepted, 2026-11-16. **Found:**
  spec 024 plan (Risks).
- **What:** every notification sends the rule's summary, the Project,
  Application, Component and Environment names, the value and threshold,
  and a console link to a third party: Telegram's servers, the SMTP relay
  (Gmail, Brevo) and the mail providers after it, or a webhook receiver
  and whatever it forwards to.
- **Mitigation:**
  - **never log lines:** a `logMatch` Alert records the count;
  - the console says so on the channel form and the Notifications
    page (`LeavesNotice`);
  - channel, SMTP and heartbeat writes are left off MCP, so people,
    not AI agents, decide where content goes;
  - the console link needs a sign-in to show anything.
- **Residual:** a summary is free text a person writes; it can name
  anything.
- **Revisit:** if a profile needs on-premises-only delivery (a LAN
  webhook with `allowPrivateDestination` already does it), or a redacted
  body mode.

## RP-072 — Rules are polled

- **Kind:** correctness. **Status:** Accepted, 2026-11-16. **Found:**
  spec 024 plan (Risks).
- **What:** each rule is evaluated on its interval (1–60 minutes) over
  its window, not on every data point. So:
  - a condition shorter than the interval can fall between two
    evaluations and be missed (a `metric` rule's `for` reads every point
    in its window, which narrows this; a restart counter's max − min
    still sees restarts inside the window);
  - a firing is seen up to one interval late, 1 minute at best, plus the
    data's own lag (RP-061 for disk).
- **Mitigation:** the 1-minute floor, windows that cover the interval,
  and next runs counted from the due time (T011's 66 s drift fixed).
- **Revisit:** if a use needs sub-minute alerting. That needs push from
  the backend, which ADR 0022 turned down for this install.

## RP-073 — A `logMatch` threshold is capped at 999

- **Kind:** correctness (limit). **Status:** Accepted, 2026-11-16.
  **Found:** spec 024 plan (Risks).
- **What:** the logs adapter pages at 1,000 lines. T001 found its answer
  carries `total`, but if `total` were ever absent the fallback counts a
  page of `above + 1`, which can't go past 1,000. So `above` is capped at
  999 (`resource.MaxCountAbove`), and "more than N lines" can't count
  higher.
- **Revisit:** if the adapter's `total` is confirmed stable across
  releases (the fallback could go), or a rule needs higher counts.

## RP-074 — The heartbeat proves Serendip can alert, not that a person was told

- **Kind:** operability. **Status:** Accepted, 2026-11-16. **Found:**
  spec 024 plan (Risks); the header limit in T013.
- **What:**
  - the heartbeat beats while the evaluator, the delivery loop and the
    store work. A revoked Telegram token, a full mailbox or a broken
    relay still lets it beat; those show as `failed` deliveries on the
    Alert, not as a missing heartbeat;
  - it sends a plain `GET` or empty `POST` and can't set headers. Gatus's
    `external-endpoints` push needs `Authorization: Bearer`, so Gatus
    (plan 024's suggestion for `small-3` and `standard-5`) works only
    through a relay that adds it.
- **Mitigation:** a channel's test send and `lastTestResult`; deliveries'
  recorded errors; healthchecks.io and Uptime Kuma take the token in the
  URL (`docs/guides/alert-integrations.md`).
- **Residual:** nothing alerts on failed deliveries themselves.
- **Revisit:** if a monitor people want needs a header (an optional
  header from a Secret would be small), or with a "deliveries failing"
  rule.

## RP-075 — Alerting authorization: checks made before the write, and wide custom roles

- **Kind:** security. **Status:** Accepted, 2026-11-15.
  **Found:** spec 024 T003 (go-reviewer).
- **What:**
  - A rule's channels and a channel's Secrets are checked against the
    stored channel before the rule or channel is written, not in the
    same transaction. If a channel's owner or `default` flag changes in
    that window, a rule could name a channel its writer couldn't read a
    moment later.
  - A platform default channel can be named by anyone who may write a
    rule (decision 9), so a caller can tell a platform default channel's
    ID from any other ID they can't read.
  - Only the built-in Contributor role leaves out
    `serendip/notificationchannels/allowPrivateDestination/action`. A
    custom role granting `serendip/notificationchannels/*` (or `*`)
    includes it, as Azure's wildcards do.
- **Mitigation:** the window is one request's length, and changing a
  channel's owner or default flag needs write on it. Channel IDs are
  random. Custom roles are made by access administrators, who see their
  actions.
- **Residual:** as above.
- **Revisit:** if channels become shared across Projects other than
  through platform defaults, or if a custom-role editor should warn about
  wildcards covering Owner-only actions.

## RP-071 — Resolved Alerts are removed after 30 days by system retention

- **Kind:** audit, data retention. **Status:** Accepted, 2026-11-15.
  **Found:** spec 024 plan decision 11; built in T005.
- **What:** `serendipd` removes resolved Alerts that resolved more than 30
  days ago, at most 500 a pass, hourly (`sqlite.PurgeResolvedAlerts`).
  It's system retention of operational records, not a person's delete
  (spec 019's RP-003 left that open), but still a delete: each pass
  records one Approval per rule, decided by policy and Executed in the
  same transaction, naming the removed Alerts (constitution 5, ADR 0016;
  plan decision 11's "no Approval" was amended in T005 review). Azure
  Monitor keeps fired alerts for 30 days the same way.
- **Mitigation:** the purge can remove nothing but resolved Alerts, which
  nothing depends on and no route deletes. Each removed Alert gets an
  audit row under `system:alerts` naming its Approval. A backlog is
  purged in batches (up to 20 × 500 a run), so it can't outgrow the
  hourly pass.
- **Residual:** a removed Alert's history (its deliveries) is gone; the
  Approval keeps its ID and name. The purge scans Alerts' JSON status (no
  index on `resolvedAt`), which is fine at this scale.
- **Revisit:** if a profile needs longer retention, or an export before
  removal.

## RP-076 — The sender's "cluster's own ranges" are learned from nodes and ServiceCIDRs

- **Kind:** security (SSRF). **Status:** Accepted, 2026-11-15.
  **Found:** spec 024 T006.
- **What:** `core/notify` refuses the cluster's own ranges whatever a
  channel allows. `serendipd` learns them from the cluster
  (`kubernetes.Client.ClusterRanges`): each node's `spec.podCIDRs` and
  addresses, and the ServiceCIDR API's ranges, re-read every 5 minutes
  (30 s after a failed read). So:
  - pod ranges are the per-node slices, not the cluster-wide pool, which
    the API doesn't expose. A CNI that allocates pod addresses without
    `podCIDRs` (Cilium's cluster-pool IPAM, spec 025) leaves them out;
  - a node that joins is unknown for up to 5 minutes;
  - before the first read, a private address is refused even where a
    channel allows one (the check fails closed, T006 review).
- **Mitigation:** these ranges are private addresses, refused anyway
  unless a channel has `allowPrivateDestination`, an Owner-only action
  with a reason (T003). A failed or empty read never clears ranges a good
  read set; a partial read adds what it found to the last ranges.
- **Residual:** a channel allowed private destinations could reach a pod
  address outside the nodes' `podCIDRs` while that's so.
- **Spec 025 T008:** the networking capability's `PodRanges` (Cilium's
  cluster-pool ranges when IPAM isn't `kubernetes`) are merged into every
  read. Until the network layer's first read (seconds after start), only
  the nodes' and Service ranges are known; the check still fails closed.
  A CNI Serendip can't ask (`external`) still leaves the residual above.
- **Revisit:** an `external` CNI with its own IPAM, if one is supported.

## RP-077 — Alert condition trade-offs found in T006

- **Kind:** correctness; footprint. **Status:** Accepted, 2026-11-15.
  **Found:** spec 024 T001 and T006.
- **What:**
  - **Restarts** are `max − min` of kube-state-metrics' counter over the
    window (T001: `increase()` overstated 6 restarts as 7.08). A pod's
    restarts before its first scrape aren't counted (1 per pod in the
    spike), and a restart is seen ~40 s to ~2 minutes late. An empty
    answer is 0 only when the pods' restart series exist (a second
    `count` query); otherwise it's no data, so a stopped exporter can't
    resolve a firing Alert. A Deployment scaled to 0 reads `NoData`.
  - **The built-in disk rule is owned by its package**, so removing the
    package cascades (the console now sends `cascade=true`, and its
    confirmation lists the rule). The rule's Alerts go with it, so a
    firing disk Alert gets no "resolved" message when the package is
    removed; other rules' Alerts resolve with `packageRemoved` as
    planned.
  - **One more series per container**
    (`kube_pod_container_status_restarts_total` in `metricAllowlist`),
    next to ~9,600 head series. The package's measured footprint
    predates it.
- **Mitigation:** a crash loop keeps counting, so the first missed
  restart only delays a firing. A disk alert for a package being removed
  is moot: its data is deleted. T011's benchmark measures the package
  with the new series.
- **Residual:** as above.
- **Revisit:** if T011's numbers move the package's stated cost, or a
  restart alert must catch a single restart.

## RP-078 — Alerting API trade-offs found in T007

- **Kind:** audit volume; correctness; footprint. **Status:** Accepted,
  2026-11-15. **Found:** spec 024 T007.
- **What:**
  - **The heartbeat's status is written only when its result changes,
    or every 10 minutes while it's steady** (`HeartbeatStatusEvery`).
    Every store write is an audit row, and a beat a minute would add
    1,440 rows a day. So `lastSent` can lag the real last send by up to
    10 minutes. The outside monitor, not `lastSent`, is the alarm.
  - **The address check at save refuses only a refused address.** A name
    that doesn't resolve yet (DNS down, a host not created yet) is saved,
    and every send checks again. A name re-pointed at a private address
    after it's saved is refused at the send (tested at test send: 422).
  - **Status is the server's on rules, channels and SMTP servers**
    (`WithServerStatus`): a PUT's `status` is ignored. Before this, the
    generic PUT stored a client's status, so writing a rule could set its
    silence without `silence/action`. The other generic kinds still
    store a body's status (spec 002's behaviour), which isn't
    authorization-relevant for them today.
  - **A rule PUT can answer 409** when the evaluator flushed the rule's
    status (at most once a minute) between the client's read and its
    write. The client re-reads and retries, as for any conflict.
  - **The channel list reads each named Secret** for `secretSet` (one
    store read per Secret per channel). That's fine at this size (a few
    dozen channels). Revisit if lists get slow.
  - **Alert lists filter in memory**: every Alert is read, the request's
    own filters (state, severity, Component, Environment; firing for the
    summary) are applied, and only the survivors are authorized one by
    one, then capped at 500. Retention keeps resolved Alerts for 30 days
    (RP-071), and 200 rules fold flaps into one Alert each. The console's
    bell polls the summary, which authorizes only firing Alerts.
  - **Test sends run two at a time**; a third answers 429 with
    `Retry-After`. Each holds a connection for up to 40 s.
  - **The heartbeat retries a failed send within a minute**, and while
    it's paused re-checks every 15 s, so its first beat after Serendip
    recovers isn't held back an interval.
- **Mitigation:** as above. A test send and a heartbeat test always
  write, so each has its audit row.
- **Residual:** `lastSent` granularity; one extra query per Secret on
  channel lists.
- **Revisit:** if a console view needs `lastSent` to the minute, or Alert
  lists pass about 10,000 rows.

## RP-079 — The API drops unknown fields in a resource document

- **Kind:** correctness. **Status:** Mitigated in spec 024 T012 (unknown
  metadata fields refused). **Found:** spec 024 T010.
- **What:** `decodeBody` ignores fields it doesn't know. A typo'd or
  invented field is dropped and the request succeeds. In T010, channels
  created with `metadata.ownerId` (what the catalogue's description
  said, F3) were stored without an owner, so they became platform
  channels, and nothing said so. The description is fixed; the silent
  drop isn't.
- **Mitigation:**
  - the description now names `ownerRefs` and `resourceVersion`;
  - **since T012, `decodeBody` refuses unknown `metadata` fields** for
    every client and every route that takes a resource document: 400
    "unknown metadata fields", naming them and listing the known ones.
    Keys still match case-insensitively, as `encoding/json` does. Store
    reads stay tolerant (the check is in `api/`, not `core/resource`);
  - `TestResourceBody_UnknownMetadataRefused`;
  - the console builds its documents from typed forms.
- **Why metadata only:** metadata decides ownership and so
  authorization, and its shape hasn't changed since spec 001. Refusing
  unknown `spec` or top-level fields everywhere would break clients that
  send back a response's view-only fields (a channel's `secretSet`,
  `platformChannel`). That's an API-wide contract change, not a spec 024
  fix.
- **Residual:** an unknown `spec` field is still dropped silently. A
  dropped spec field can't change who owns a resource; at worst a
  setting is left at its default.
- **Revisit:** a versioned API (`v2`) or a `strict=true` query option, if
  a dropped spec field causes a real mistake.

## RP-080 — 200 alert rules load the observability backends, and their status writes fill the audit log

- **Kind:** footprint; audit volume. **Status:** the backend load is
  Accepted; the status writes are Mitigated (the user chose option a,
  2026-11-16; done in spec 024 T012). Recorded 2026-11-16. **Found:** spec 024 T011 (the
  simulated T470, `profiles/edge-1/bench/results/2026-11-15-spec024-simulated-t470/`).
- **What:**
  - **Backend load.** With 200 rules at 1 minute and spec 023's log
    load running:
    - `serendipd` itself used +4.2 mcores and +5.5 MiB;
    - the node used +149 to +234 mcores mean (peak 1.2 cores) and about
      +177 MiB;
    - OpenObserve averaged 179 mcores and 375 MiB, against 40 mcores and
      264 MiB with the same load and no rules (spec 023).

    That's 7–12% of a 2-core T470. The run's cadence was 66 s, which is
    fixed now, so about 11% more queries are expected than were
    measured.
  - **Status writes.** About 26 AlertRule writes a minute:
    - up to 20 of them are the 10-minute `lastEvaluated` refresh
      (`alertStaleEvaluated`), which every rule gets even when nothing
      changed;
    - the rest are values that changed, flushed once a minute.

    Each write is an audit row of about 2 KiB (a snapshot of the rule).
    That's about 37,000 rows and 75 MiB a day, more than 25 GiB a year,
    and the audit log has no retention yet (RP-003).
- **Why the backend load is accepted:** 200 rules at 1 minute is the
  worst case the caps allow (plan decision 2), and a real install has far
  fewer. The evaluation latency held a plateau over 2.5 hours (p95 under
  1.2 s, worst 4.9 s, against a 20 s timeout).
- **Mitigation:**
  - the 200-rule cap and the 1-minute floor;
  - at most 2 queries at once;
  - `logMatch` is a `limit = 1` count.
- **The status writes (option a, the user's choice, 2026-11-16):** of
  the options in plan 024 "Findings from T011" 5 (a: refresh hourly; b:
  answer from the evaluator's memory only; c: accept until the retention
  spec), a was chosen. In spec 024 T012:
  - `alertStaleEvaluated` is 1 hour, not 10 minutes. A rule whose value
    holds is written once an hour, so 200 rules make about 3 refresh
    writes a minute instead of 20. Values that changed are still flushed
    once a minute. That's about 3–9 writes a minute in all, roughly
    4,000–13,000 audit rows a day instead of 37,000 (not re-measured);
  - the evaluator keeps each rule's live time (`LastEvaluated`), and
    the API's rule answers (get, list, silence and unsilence) show it
    when it's newer than the stored one (`api.WithRuleEvaluated`). So
    the console, CLI and MCP see a live time;
  - `TestAlerts_SteadyRuleWritesHourly` and
    `TestAlertRules_LiveLastEvaluated` cover it.
- **Residual:** the store's `lastEvaluated` can be up to an hour old,
  and after a restart the API shows that stored time until the rule's
  next evaluation (within one interval). Changed values still write. The
  audit log still has no retention (RP-003).
- **Revisit:**
  - T013's run on the reference laptop;
  - a raised rule cap;
  - the audit retention spec.

## RP-081 — The L7 proxy that gives request metrics retries 5xx and rewrites paths by default

- **Kind:** correctness (application behaviour). **Status:** Mitigated,
  2026-11-20. **Found:** spec 025 T001 (scratch cluster `t025`, Cilium
  1.20.5).
- **What:** Hubble's HTTP metrics need Cilium's Envoy in the path of each
  Component's HTTP port (an L7 policy). Envoy's defaults then change what
  the application sees:
  - **`http-retry-count` 3:** every 5xx is retried up to three times. A
    test server answering 10% 500s looked 100% healthy: the metrics showed
    only 200s, the server got more requests than were sent, and a
    non-idempotent request (a POST that charges a card) could run up to
    four times;
  - **`http-normalize-path` true:** request paths are normalized before
    they reach the application.
- **Mitigation:** Serendip's Cilium values set `http-retry-count: "0"`
  and `http-normalize-path: "false"` (`extraConfig`); with retries off
  the 500s came through (5 of 39). The provider reports drift if either
  is changed back (plan decision 4). Since T004 drift does more than
  report: the visibility pass (`EnsureVisibility`) removes every L7
  policy it owns while either setting differs, so a Cilium upgrade that
  brings the defaults back can't put a retrying proxy in front of a
  Component; request metrics are then unavailable, with the reason.
- **Residual:** Envoy's other defaults still apply to proxied traffic
  only: `http-request-timeout` 3600 s, `http-stream-idle-timeout` 300 s,
  and its connection limits (1024 per cluster). A long-lived stream or
  a very busy Component can behave differently behind the proxy.
- **Revisit:** on every Cilium upgrade (`providers/networking/cilium/VERSIONS.md`),
  and with T013's latency measurement.

## RP-082 — Request visibility copies each Component's NetworkPolicy, and skips what it can't copy

- **Kind:** correctness (coverage); security (isolation). **Status:**
  Accepted, 2026-11-20. **Found:** spec 025 T004.
- **What:** Hubble sees HTTP requests only through a CiliumNetworkPolicy
  with an HTTP rule on the port, and allows are a union, so that policy
  must not admit anyone the platform's NetworkPolicy doesn't. The
  `cilium` provider copies the NetworkPolicy's ingress peers and keeps
  only its HTTP ports (`visibility.go`, `mirror`). It refuses, with a
  reason, any shape it can't copy faithfully: an address-range peer, a
  peer chosen by namespace labels, a rule admitting every source, a
  named port or a port range, an unknown operator or field (decoded
  strictly). Keys carry Cilium's `k8s:` source prefix, so a selector
  can't match labels from another source. OpenChoreo 1.3.1's policies
  (same namespace; the platform's system components in any namespace)
  copy; live on `t025` a refused peer stayed refused.
- **Cost:** a Component whose policy is skipped has no request metrics
  (its flows are still recorded); Facts counts the skips. An HTTP port
  that the platform marks TCP (a Component port that isn't exposed) gets
  no L7 policy at all, because putting the proxy on non-HTTP traffic
  would break it: east-west calls to an internal-only port show
  connection counts only. The other way round, a port the platform marks
  HTTP that carries something else (raw TCP, a protocol upgrade other
  than Envoy handles) breaks behind the proxy; Serendip marks only exposed
  ports HTTP, which the gateway already routes as HTTP.
- **Revisit:** an OpenChoreo upgrade that changes the policy's shape (the
  unit test holds 1.3.1's); a user-authored Network resource (a later
  spec); per-port protocol in the Component model.

## RP-083 — A Cilium bootstrap needs the internet at first boot

- **Kind:** availability (install); footprint (first boot). **Status:**
  Accepted, 2026-11-20. **Found:** spec 025 T005.
- **What:** `serendip-agent bootstrap --cni cilium` writes a K3s
  `HelmChart` naming `https://helm.cilium.io` and chart 1.20.5. K3s's Helm
  controller fetches the chart, and the kubelet pulls Cilium's images from
  quay.io. The node stays NotReady, with nothing else scheduled, until
  Cilium runs. In a `rancher/k3s` container on a home link, with no image
  cache, that took about 7 minutes (CoreDNS got a pod address about a
  minute later). The bootstrap's `--timeout` default went from 5 to 10
  minutes for it.
- **Cost:** no offline (air-gapped) install with Cilium; a slow or
  filtered link fails the bootstrap's wait, though K3s keeps retrying and
  the node goes Ready once the pulls finish. `--cni default` (Flannel,
  bundled in K3s) still installs offline as far as K3s itself does.
- **Why accepted:** K3s itself already comes from `get.k3s.io` and its
  images from Docker Hub; making Cilium alone offline gains nothing until
  the whole install is.
- **Revisit:** an air-gapped install: the chart goes into K3s's static
  charts directory (`/var/lib/rancher/k3s/server/static/charts/`,
  referenced by the HelmChart) and the images into K3s's airgap images
  directory, both shipped by the agent.
- **Uninstall, checked on the L480 (2026-11-28):** `k3s-uninstall.sh`
  leaves Cilium's links (`cilium_host`, `cilium_net`, `cilium_vxlan`),
  the pod-range route through `cilium_host`, `/run/cilium` with its
  cgroup2 mount, BPF maps pinned in `/sys/fs/bpf`, 44 iptables rules (no
  ip6tables), `/etc/cni/net.d/05-cilium.conflist` and
  `/opt/cni/bin/{cilium-cni,loopback}`. Deleting those three files and
  rebooting left the host clean (`operations.md`, "Networking"). The
  agent has no uninstall command, so this stays a documented step.

## RP-084 — Connection records are de-duplicated per page, and the collector's config leans on the logs chart

- **Kind:** correctness (counts); upgrade. **Status:** Accepted,
  2026-11-23. **Found:** spec 025 T006 (live on `t025`).
- **What:**
  - **Both ends write a record** of a connection between two cluster
    endpoints (EGRESS at the source, INGRESS at the destination). Reads
    keep the destination's and drop the source's when both are in the
    same page within a minute (`flows.go` `dedupe`). A pair split across
    two pages shows twice.
  - **Through the L7 proxy** (a Component's HTTP port, spec 025's request
    visibility) only the source's EGRESS record exists: Envoy terminates
    the connection, so no INGRESS SYN is seen. The proxy's own upstream
    leg is recorded with the client's identity and no namespace; the Lua
    filter drops it, as the client's record already counts it.
  - **Fluent Bit's config** is the logs chart's render plus Serendip's
    pipeline. Two things depend on the chart's layout at 0.8.0: the chart
    starts Fluent Bit with `--workdir=/fluent-bit/etc`, so its
    `Parsers_File parsers.conf` is the image's file and the flow parser
    goes in its own file, added by absolute path; and Helm replaces the
    `extraVolumes`/`extraVolumeMounts` lists, so the chart's `db` entry is
    restated beside the flow directory (without it the upgrade was
    refused).
- **Volume:** drops and new connections with an end at a Component,
  aggregated per minute; T001 measured about 7.5 MiB a day for three
  Components talking. The stream has the logs' retention (3 days,
  `ZO_COMPACT_DATA_RETENTION_DAYS`) and counts towards the package's
  disk use (spec 024's `packageDisk`). T013 measures it on the bench.
- **Cost:** a page can show a connection twice; a proxied port's counts
  are the client's view only; a chart upgrade that moves either piece
  breaks the flow input (the parsers line is checked at Install, the
  `db` entry isn't).
- **Not signalled by a read:** an empty page doesn't say whether
  records are collected at all (no flow source yet, Fluent Bit down);
  T009's API checks the networking facts' `flows` for that.
- **Why accepted:** a cross-page de-dup needs state the cursor doesn't
  carry, for a rare duplicate; the client's record of a proxied
  connection is the honest one available.
- **Revisit:** on a logs chart upgrade (re-render, compare its default
  `extraVolumes`); if duplicates show in the console, de-dup by the
  minute in SQL.

## RP-085 — Request metrics are as coarse as Hubble's histogram

- **Kind:** correctness (precision); log noise. **Status:** Accepted,
  2026-11-23. **Found:** spec 025 T006.
- **What:**
  - **Percentiles** are interpolated within Hubble's latency buckets
    (5, 10, 25, 50, 100 ms, ...). A server answering in 20 ms plus a
    little shows p50 17.6 ms and p95 24.5 ms: inside the right bucket,
    not exact.
  - **Counts** for `requestErrorRate`'s `minRequests` come from
    `increase()`, which extrapolates to the window's edges, so they're
    not whole numbers.
  - **The `hubble` scrape job** looks up `hubble-metrics.kube-system` by
    DNS every minute. On a cluster without Cilium the name doesn't
    resolve, the job has no targets, and Prometheus logs the failed
    lookup each time.
  - **Requests are counted once,** by the server's side
    (`reporter="server"`): a call to something outside the mesh of L7
    policies (a platform service, the internet) isn't in the traffic
    overlay.
  - **Replaced pods** (spec 025 T012): the request and restart
    conditions now count every pod seen in the window
    (`max_over_time(kube_pod_labels[window])`). Before, only pods alive at
    the evaluation counted, so a rule resolved as soon as a rollout
    replaced the bad pod. A pod that's gone still drops out up to one
    1-minute scrape early, because `increase()` needs two samples.
- **Cost:** latency alerts near a bucket edge fire a little early or
  late; a little log noise on `external` clusters.
- **Why accepted:** Hubble's buckets are its defaults; finer ones cost
  series on every pod pair (the cardinality risk in the plan).
- **Revisit:** at the bench (T013), with the series count; if a latency
  rule is too coarse in practice, set Hubble's `httpV2` buckets.

## RP-086 — Trace identity leans on the store's key flattening; removing traces waits for the store and rolls Components

- **Kind:** security (identity of stored spans); availability (rollouts,
  removal time); performance. **Status:** Accepted, 2026-11-23.
  **Found:** spec 025 T007.
- **What:**
  - **Identity holds because of how OpenObserve names columns.** It
    lowercases a key and turns other characters into `_`, prefixes
    resource attributes with `service_`, and writes a span attribute as a
    column of its own name unless that column is already set (then
    `attr_*`). Seen live: with T001's collector config,
    `OpenChoreo.dev/component-uid` (resource) and
    `service.openchoreo.dev/component-uid` (span) from an unlabelled pod
    both landed on `service_openchoreo_dev_component_uid`. T007's config
    keeps an allow-list of resource keys, deletes `service.*` span
    attributes in any spelling, and drops spans `k8s_attributes` couldn't
    attribute (an unlabelled pod, one too new for its cache, the host
    network) (`testdata/t007-spoof-check.json`). A store upgrade that
    changes the flattening could reopen it.
  - **A stream's deletion is queued, not done:** the store's retention
    job runs it, hourly by default; until then spans written to a
    re-created stream are deleted with the old ones, and searches fail.
    Serendip runs that job every minute (`ZO_COMPACT_DATA_RETENTION_INTERVAL=60`,
    which also applies the logs' retention sooner), and the tracing
    removal waits 90 s after the request. A `serendipd` restart inside
    that wait doesn't wait again (the second request answers 404), so an
    install straight after could lose up to a minute of spans.
  - **Removing tracing rolls traced Components:** the variables join a
    Component's next new release (plan decision 11), but after removal an
    unpinned Deployment's release is recomputed without them on its next
    pass, so each traced Component restarts once. Installing rolls
    nothing.
  - **The observability package's removal takes the collector too:** it
    deletes the namespace both share (T008's catalogue orders them).
  - **Opening a trace scans the retention** (3 days) for its ID: there's
    no time hint in `Trace`.
  - **Listing pages by each trace's first stored span:** a span that
    arrives late with an earlier start moves its trace between pages, so
    it can show twice or be skipped; a trace started before the query's
    start is summarised from its spans since then.
- **Cost:** a regression test is the only guard on the flattening; a
  minute-ly retention job on the store (its cost measured in T013); 90 s
  per tracing removal; a restart per traced Component on removal; an
  open trace's query time grows with the stream (measured in T013).
- **Why accepted:** the flattening is the store's ingestion behaviour,
  and the allow-list leaves almost nothing to spell; the store has no
  status for a stream's deletion to wait on instead; keeping the
  variables on removal would point workloads at a gone endpoint.
- **Revisit:** on every OpenObserve or collector upgrade, resend
  `testdata/t007-spoof-span-otlp.json` from an unlabelled pod and check
  nothing is stored with an identity, and re-time a stream's deletion.
  T013 (simulated T470, ~1.5 h of traces stored): opening a trace took
  163 ms median, a 1-hour list 119 ms. The retention job's cost isn't
  separable from the observability group's (tracing cost: RP-088). Time
  an open again with 3 days stored, on real hardware.

## RP-087 — Flows and traces read the caller's readable Deployments in the Environment, capped at 20

- **Kind:** correctness (naming past the cap); performance. **Status:**
  Accepted, 2026-11-23. **Found:** spec 025 T009.
- **What:**
  - **Flows** name the other end only for a target, a peer or a platform
    service. Peers are the Environment's other Deployments the caller
    may read with observability read, at most 20 (`MaxLogTargets`). Past
    that, a readable end is shown as outside: never a wrong name, but
    less than the caller could see. An end in another Environment is
    always outside, readable or not: for an Owner too. The console says
    "Not shown", and the API and console texts name the three causes
    (T012, which first worded it as "Not visible to you").
  - **Each flows read resolves every peer** (a scope lookup and the
    Component's workloads), even when the page comes back empty, and
    the API checks each Deployment's permission first.
  - **Opening a trace** reads the spans of up to 20 readable Deployments
    in one query pair, each over the whole retention (RP-086). Past 20,
    the rest count as hidden, so the trace says `partial`.
  - **Traffic** refuses an Application with more than 20 Deployments in
    the Environment (422) instead of answering part of it.
- **Cost:** up to 20 extra platform lookups per flows read; a trace's
  two queries grow with the number of scopes in the OR.
- **Why accepted:** 20 Deployments in one Environment is well past
  edge-1's scale, and the cap matches stored logs' (spec 023). Naming
  less is the safe side.
- **Revisit:** at `small-3`, or if an Environment holds more than 20
  Components: resolve peers lazily (only the ends a page has), or page
  the merge. T013 (simulated T470, one peer): a 15-minute flows read
  took 64 ms median and a trace open 163 ms.
- **Spec 025 T014 (go-reviewer):** none of these reads is cached.
  Request metrics are five PromQL range queries a call, and traffic's
  rates are over the whole range asked for (up to the retention). Each
  read is bounded by the caller's query slots and the observability
  read deadline, not by a cache. Cache or coalesce them if the console
  polls them, or if a read past the deadline is seen on the reference
  hardware.

## RP-088 — Traces share the logs store, and their disk use is one slope at one rate

- **Kind:** footprint (disk); availability (logs). **Status:** Accepted,
  2026-11-23. **Found:** spec 025 T013.
- **What:**
  - Traces are kept in the observability package's logs store (plan
    decision 11), for its 3 days, in its 5 GiB volume.
  - At 10 traced requests a second (three spans each), they grew it
    about 730 MiB a day: ~2.2 GiB of the 5 GiB at 3 days, beside about
    1.5 GiB of logs under the bench's log load.
  - The figure is the Cilium run's 1-hour slope with traces (1226 MiB a
    day) less spec 023's 2-hour log-only slope (496 MiB a day): two runs,
    one request rate, and not a steady state (RP-063's caveat).
  - It overstates traces alone: the Cilium run's logs store also took
    Hubble's connection records, and its Prometheus Hubble's request
    series, which spec 023's run had none of (contract-guardian, T013).
  - The tracing package's disk budget names the logs volume, which the
    observability package's budget already counts. Nothing sums budgets
    across packages today. A disk-fit check that does must count that
    volume once.
  - Traces grow with request rate. Twice the traffic would bring logs
    and traces close to the volume's size.
- **Cost:** a busy traced Component can fill the logs store, and logs
  then share the shortfall. The package's built-in disk rule (spec 024)
  warns first.
- **Why accepted:** one store keeps edge-1 to one backend (spec 023's
  choice), and edge-1's traffic is light. The requirements state the
  rate they were measured at.
- **Revisit:** on real hardware (the L470) with a day's run; if traces
  crowd logs out, add head sampling in the collector or a separate
  traces retention.

## RP-089 — Cilium's node cost on edge-1

- **Kind:** footprint. **Status:** Accepted, 2026-11-23. **Found:** spec
  025 T013.
- **What:**
  - On the simulated T470, a node running Cilium (agent, operator,
    Envoy, Hubble export; kube-proxy kept) used +443 MiB and +92 mcores
    more than one running kindnet at platform idle.
  - Under 10 requests a second of HTTP traffic, the difference was
    +461 MiB and +128 mcores, and +496 MiB and +118 mcores with tracing.
  - Cilium's own pods are 236–302 MiB of that. The rest is node overhead
    (BPF maps, the runtime) and kube-apiserver (Cilium's CRDs).
  - The heaviest sample of the whole stack was 3244 MiB, 23% of a
    16 GB machine less 2 GB for the OS.
- **Cost:** about half a GiB and up to 6.5% of a 2-core CPU, always on.
- **Why accepted:** it's what request metrics, flows with drop reasons
  and CNI-enforced policies cost, and the stack still fits a 16 GB T470
  comfortably. So Cilium stays edge-1's default (`serendip-agent
  bootstrap --cni cilium`), and `--cni default` stays for tighter
  machines (ADR 0023).
- **Measured on the L480** (8 GB, 4 cores; two runs, 2026-11-28):
  Cilium's pods were 246–252 MiB and 93–97 mcores at platform idle, and
  254 MiB with 3 Components, inside the simulation's 236–302 MiB. The
  whole node was 1965–1972 MiB at idle, 32% of an 8 GB machine less
  2 GB for the OS, and about 3.1 GiB (working set) with the
  observability package and nginx. A Flannel run on the same node, for
  the total difference, wasn't made.
- **8 GB is enough** for edge-1 with Cilium (decided 2026-11-29): the
  platform, Cilium and one optional package leave about half the
  budget free, so `--cni default` isn't recommended for 8 GB.
- **The packages on the L480** (2026-11-29, one run;
  `profiles/edge-1/bench/002-edge1-footprint.md`):
  - **Cilium:** its pods were 248 MiB at idle and 284 MiB with both
    packages under load.
  - **Observability:** +951 MiB idle beyond the platform, and +1184 MiB
    at most under the log load.
  - **Tracing:** +415 MiB.
  - **Everything at once:** 3934 MiB at most, 64% of 8 GB less 2 GB.
    So 8 GB still fits.
  - **Against the stated requirements:** both packages' own pods match
    the simulation, but the node overhead around them (kube-apiserver
    and containerd, which live outside pods on K3s) doesn't. The stated
    idle costs were about 340 and 235 MiB low on real hardware, so they
    were raised to the L480's numbers (the user's choice, 2026-11-29):
    observability 960 MiB idle and 1960 MiB at peak (an hour under
    load, with tracing on, so an upper bound), tracing 420 / 480 MiB.
    Disk is under the stated figure: 955 MiB a day for logs and traces,
    against 1226. Builds aren't measured yet.
- **Revisit:**
  - on a 2-core node (a T470 or L470): Cilium's CPU there, and whether
    half a GiB still fits beside builds;
  - if the node is tight, measure kube-proxy-free first (plan decision
    6).

## RP-090 — Request visibility's audit rows wait in memory, and an edited policy is replaced in two steps

- **Kind:** audit (durability); correctness (a metrics gap). **Status:**
  Accepted, 2026-11-23. **Found:** spec 025 T014 (contract-guardian).
- **What:**
  - The visibility pass (`cmd/serendipd/networking.go`) writes or
    deletes CiliumNetworkPolicies first, then their audit row. A row the
    store refuses is kept in memory and retried every pass; past 100 the
    oldest are logged in full and dropped. A crash between a write and
    its row loses the row. At shutdown each try waits 2 s, not 10.
  - A Serendip-owned policy that someone edited (a field Serendip
    doesn't write) is deleted, then applied again, because the client
    has only server-side apply, which can't drop another manager's
    fields. If the apply fails, that Component has no L7 policy until
    the next pass. It's reported in the pass's `Failed`.
- **Cost:** a lost audit row after a crash (the policies themselves are
  re-derived on start from the managed label, so nothing is left
  unowned). One pass without request metrics for one Component. Its
  isolation doesn't change: allows are a union, and the platform's
  NetworkPolicy still applies.
- **Why accepted:** the writes are a system actor's derived state, re-made
  from the platform's NetworkPolicies every pass. They aren't a user's
  change that only the audit row would record. Writing the row first
  would record writes that may then fail.
- **Revisit:** if audit rows must survive a crash for system actors too
  (an intent row before the write); a `PUT` in the Kubernetes client
  (replace in one step).

## RP-091 — Cilium's node metrics ports, closed to pods by one Serendip policy

- **Kind:** security (traffic visibility), medium. **Status:** Mitigated,
  2026-11-23. **Found:** spec 025 T014 (security review).
- **What:** Cilium's agent, operator and Envoy run on the host network
  and serve their metrics on every node's address, with no
  authentication: 9962, 9963, 9964 and Hubble's 9965. Hubble's request
  metrics carry the source and destination pods of every Component's
  calls, with status codes and latency. OpenChoreo's NetworkPolicies are
  ingress-only, so before this any pod could read the whole cluster's
  traffic picture that the flows and traffic reads scope by permission
  (spec criteria 5 and 6).
- **Mitigation:** the `cilium` provider keeps a
  CiliumClusterwideNetworkPolicy, `serendip-node-metrics-guard`
  (`nodeguard.go`), on every visibility pass, even with request
  visibility off. It denies egress to the `host` and `remote-node`
  entities on those four ports from every pod outside `kube-system` and
  `openchoreo-observability-plane` (whose Prometheus scrapes them).
  Builds' pods are covered too. It only denies: `enableDefaultDeny` is
  off, so the pods it selects get no allow-list. Checked live on `t025`:
  - a Component pod and a `default` pod time out on all four ports, and
    still reach the kubelet's 10250;
  - Prometheus's `hubble` job stays `up`.
- **Residual:**
  - The exempt namespaces are names. The observability plane's comes
    from the observability package (`PlaneNamespace`), and a rename there
    must change `metricsReaders`.
  - Anything else in those two namespaces can read the ports.
  - The policy is Serendip's while `serendipd` runs. Someone deleting it,
    or a failed re-apply after an edited guard is deleted, opens the ports
    until the next pass (every interval).
  - Nothing removes the guard if the cluster moves off Cilium. It goes
    with Cilium's CRDs, and until then it's inert.
  - Other host-network endpoints (the kubelet, node exporters) aren't
    part of this guard. Those that scope by caller have their own
    authentication.
- **Revisit:** Hubble metrics over TLS with client certificates
  (`hubble.metrics.tls`), giving Prometheus a certificate, which would
  make the guard unnecessary for 9965; a user-run Prometheus outside the
  exempt namespaces.

## RP-092 — The trace collector takes spans from any pod, with only a memory limit

- **Kind:** availability (logs, traces); footprint (disk). **Status:**
  Accepted, 2026-11-23. **Found:** spec 025 T014 (go-reviewer).
- **What:** the collector's OTLP receivers listen to the whole cluster.
  Identity comes from the connection (RP-086), so a pod can't pass its
  spans off as another Component's. But nothing limits how many it
  sends. `memory_limiter` (160 MiB) protects the collector, not the
  store. One chatty or hostile Component can fill the 5 GiB logs store
  that traces share (RP-088), and its retention job then drops other
  Components' logs and traces early.
- **Why accepted:** at edge-1's scale the Components are the operator's
  own. The observability package reports the store's disk use
  (`usage.go`), so a filling store shows.
- **Revisit:** a `probabilistic_sampler` or per-pod rate limit in the
  collector; a separate traces store or quota when Projects belong to
  different people (multi-tenant).

## RP-093 — Hubble's request metrics grow with pod pairs

- **Kind:** footprint (Prometheus memory and disk). **Status:** Watch,
  2026-11-23. **Found:** spec 025 plan (Risks); recorded at T015.
- **What:** Hubble's `httpV2` metrics are labelled by
  `labelsContext=source_namespace,source_pod,destination_namespace,destination_pod`,
  the labels the reads join to `kube_pod_labels` on (plan decision 4).
  Each pair of talking pods gets its own series, times method, status
  code and, for the latency histogram, every bucket. A rollout adds a
  new set for the new pods while the old ones age out of the head.
- **Measured:** not the series count. T013's observability group, which
  holds Prometheus, grew 17–31 MiB with two Components talking at 10
  requests a second (`profiles/edge-1/bench/results/2026-11-23-spec025-simulated-t470/`);
  the scrape job already keeps only the request, duration, drop and
  flow series (plan decision 7).
- **Why accepted:** at edge-1's scale (a handful of Components, one or
  two pods each) the pairs are few.
- **Revisit:** at `small-3`, or when an Application has more than a few
  dozen talking pods: count `hubble_http_*` head series, and consider
  workload instead of pod labels (the reads would join by the Deployment
  name, as flows do) or fewer histogram buckets (RP-085).

## RP-094 — OpenBao stays sealed after its pod restarts

- **Kind:** availability (secrets, secret variables). **Status:**
  Closed, 2026-11-24, by spec 026 T012 (see "Fixed" below). **Found:**
  spec 026 T009 (criterion 5's capability-down check); older than spec
  026.
- **What:** `serendipd` unseals OpenBao once, in the Secrets setup at
  start (`providers/secrets/openbao/bootstrap.go`). If the OpenBao pod
  restarts later (eviction, OOM, a node restart without `serendipd`'s,
  an upgrade), it comes back sealed and stays that way until `serendipd`
  restarts. Meanwhile value reads and writes fail. A value write answers
  503 "capability not ready". A Deployment whose secret variables change
  can't be given them, so it reports `ProviderNotReady`, and running pods
  keep what they had. Secret variables that don't change aren't affected,
  because values are read only when the version changes.
- **What T009 fixed on the way:** an unreachable or sealed OpenBao used
  to fail as an internal error (500, `SecretReadFailed`). It now counts
  as the capability not being ready (`openbao.ErrUnavailable` maps to
  `ErrProviderNotReady`). `GET /v1/secrets/status` reports `ready:
  false` from OpenBao's health instead of from setup alone.
- **Why it was left open at T009:** re-unsealing on demand uses the
  unseal key `serendipd` already keeps (ADR 0009), but it changes how
  that key is used, so it waited for a decision. The options were to
  re-run the unseal when the health check says sealed, or auto-unseal
  (ADR 0009's later route).
- **Fixed (T012, the user's choice):** the first option.
  - When a Secrets call or the encryption report finds OpenBao sealed,
    the provider reads the stored unseal key, unseals, and retries once
    (`providers/secrets/openbao/unseal.go`).
  - It tries at most once every 10 s, and never initializes an
    uninitialized OpenBao.
  - Live, the Secrets reconciler's own resync unsealed a restarted
    OpenBao within seconds, with no `serendipd` restart.
  - ADR 0009 is amended. What remains is the custody itself (a key file
    on the same disk), ADR 0009's open trigger.

## RP-095 — Deleting a Component leaves its Deployments behind

- **Kind:** behaviour (clean-up). **Status:** Closed, 2026-11-29 (opened 2026-11-24).
  **Found:** spec 026 T009 (criterion 7); older than spec 026.
- **What:** `DELETE /v1/components/{id}` succeeds while Deployments of
  the Component exist, with no 409 and no `cascade`. The platform's own
  clean-up removes the workloads, but the Deployment records stay,
  `Ready=False` with `WaitingForComponent` ("Component … not found"),
  until someone deletes them. An Application delete does ask for
  `cascade=true`.
- **What T009 fixed:** the one leak this caused. The cluster Secret of
  secret variables isn't the platform's, so it was left in the
  Environment's namespace. `DeleteComponent` now deletes it first, in
  every Environment the Component is bound to.
- **Revisit:** with the next spec that touches Deployments: either answer
  409 naming the Deployments (as Secrets do), or delete them by cascade
  as Applications do.
- **Hit on real hardware** (the L480, 2026-11-28) and again in spec 027's
  criterion 11: the records were left, reading `Ready=False`. Bug
  #402.
- **Closed 2026-11-29 (bug #402):** a delete now takes a Component's
  Deployments with it, as if the Component owned them
  (`resource.GoesWithDependency`, `graph.CascadeChildren`), so the
  authorizer checks delete at each, the Approval lists them, and the
  store removes them in the same transaction. A plain delete answers
  409 naming them (only those the caller can read; the rest counted).
  An Application's or Project's cascade takes them too; a Project's
  reaches each twice and removes it once. The console's Component delete
  cascades and lists them.

## RP-096 — Secret variables rest in the cluster as plain Secrets

- **Kind:** security. **Status:** Accepted, 2026-11-24. **Found:** spec
  026 plan ("Risks"); the encryption caveats in T005. ADR 0024.
- **What:** to start a container, a secret variable's value has to be in
  the cluster. Serendip writes it into `<component>-secret-env`, a plain
  Kubernetes Secret in the Deployment's data-plane namespace. Anyone
  with `get secrets` there, a controller with Secret read, or a
  cluster-admin kubeconfig can read it. A pod that prints its
  environment puts it in the logs (RP-067). This is the same class as a
  build's credential copy (RP-050), but it lasts as long as the
  Deployment.
- **Encryption at rest:** on new agent K3s installs (`--secrets-encryption`,
  AES-CBC). Its limits:
  - the key is in `/var/lib/rancher/k3s/server/cred/`, on the same disk,
    so it protects a copied datastore, not a stolen disk;
  - `on` means the node's `k3s.io/encryption-config-hash` annotation is
    there: encryption was configured when K3s started. It doesn't prove
    that Secrets written earlier were re-encrypted;
  - **`on` outlives a disable (a bug, checked on the L480,
    2026-11-28).** K3s sets `k3s.io/encryption-config-hash`
    (`start-<hash>`) once and never changes it: not on `disable`, not on
    a reencrypt, not even its hash. So `/v1/secrets/status` said `on`
    while `k3s secrets-encrypt status` said `Disabled`. A read-only
    signal that does follow it is the API server's `/metrics`:
    `apiserver_storage_transformation_operations_total{resource="secrets",
    transformation_type="to_storage"}` has `transformer_prefix`
    `k8s:enc:aescbc:v1:` for encrypted writes and `identity` for plain
    ones (and `apiserver_encryption_config_controller_last_config_info`
    carries the config's hash). The fix has to decide what to report
    when no Secret was written since the API server started. Bug #403,
    **fixed 2026-11-29**: the report now reads those metrics (streamed,
    cached 5 minutes), and writes a data-less probe Secret when the API
    server hasn't stored one since it started (`secrets.md`);
  - the steps to turn it on or off for an existing install were run on
    the L480, both ways, and `operations.md` now has the ones that work
    (wait for `/readyz`, then `reencrypt --force --skip`);
  - kind and external clusters read `unknown`.
- **What holds:** the value is in no Serendip store, audit row, API
  answer (other than the value route), condition, log line or OpenChoreo
  object (T009 searched for it). Naming a Secret needs its value-read
  permission (ADR 0024 decision 2).
- **Narrowed by spec 036 (2026-12-14, ADR 0030):** a Deployment with a
  workload identity can take a value as a secret file, read on its node
  through OpenBao's CSI provider, or fetch it itself through OpenBao's
  API. Neither puts the value in the cluster store: spec 036's criterion
  5 searched every namespace's Secrets, Serendip's database, the API,
  `serendipd`'s log and the platform's objects, on kind and the L480,
  and found none. This entry now covers secret variables only, which
  stay as built, because an environment variable can't avoid a cluster
  Secret (AKS's CSI `secretObjects` sync makes one too, and Serendip
  never turns `syncSecret` on). Nothing moves a variable to a file
  automatically; a person does it by hand (`operations.md`).
- **Revisit:** if variables should stop resting in the cluster too (a
  file the application reads at start instead), or when a cluster
  without secrets encryption becomes a common target. The enable and
  disable steps and the annotation were checked on the L480 (above).

## RP-097 — Secret references aren't part of a release

- **Kind:** behaviour. **Status:** Decided, 2026-11-24. **Found:** spec
  026 plan decision 5.
- **What:** `spec.secretEnv` and `overrides.secretEnv` are read from the
  current Component and Deployment at reconcile time, not from the
  `ComponentRelease`. A rollback, or a promotion of an older release,
  keeps today's references. A change to a Component's references
  applies in every Environment it runs in at once (overrides aside).
- **Why decided:** a reference names no value, and a rollback that
  brought back an old password reference would surprise people more
  than one that didn't. Per-Environment differences belong in overrides.
- **Revisit:** if someone needs a reference change staged through the
  pipeline like an image change.

## RP-098 — A rotation rolls every Deployment that uses the Secret

- **Kind:** availability. **Status:** Accepted, 2026-11-24. **Found:**
  spec 026 plan ("Risks").
- **What:** writing a new value changes the version of every Deployment
  that names the Secret, and each one rolls its pods. A Deployment has
  one version for all its Secrets, so rotating any one of them rolls it.
  A single-replica Deployment is briefly down if its new pod isn't ready
  before the old one stops, and on a full node the surge pod can stay
  Pending.
- **Why accepted:** environment variables are fixed at container start,
  so a running pod can't be given a new value. A rolling restart is the
  standard answer.
- **Revisit:** if a value should reach pods without a restart (a
  mounted file, which the application must re-read), or if rotations get
  frequent enough to batch. **Since spec 036** a secret file is that
  option: it refreshes in place, with no roll, within the package's
  interval plus about 90 s. Secret variables still roll.

## RP-099 — The upgrade to spec 026 rolls every Deployment once; a downgrade drops secret variables

- **Kind:** availability. **Status:** Accepted, 2026-11-24. **Found:**
  spec 026 T001 (a release pins its type), confirmed in T009; the
  downgrade in T010.
- **What:**
  - **Upgrade:** the component type gains the `envFrom` entry and the
    annotation, and the type is part of the release hash. So every
    Component gets a new release, and every Deployment following the
    latest rolls once. A Deployment pinned to an older release doesn't
    roll, and reports `NeedsNewRelease` if it gains secret variables.
  - **Downgrade** to a pre-026 `serendipd`: the type loses
    `serendipSecretEnv`, so Components get new releases without the
    `envFrom` entry. Their pods roll without the secret variables until
    the upgrade comes back, and the cluster Secrets stay behind.
- **Why accepted:** a rolling restart once per upgrade, as with any
  change to the type (spec 012's route did the same). Downgrades aren't
  supported before v1 GA.
- **Revisit:** at v1 GA, with releases and upgrade notes.

## RP-100 — Values read to deliver secret variables aren't audited

- **Kind:** audit. **Status:** Accepted, 2026-11-24. **Found:** spec 026
  spec (out of scope); `secrets.md`'s value-read deferral.
- **What:** `DeploymentReconciler` reads a value whenever a version
  changes, and no audit row records it: only reads that give a caller
  the value leave one (spec 035 T022).
  Naming the Secret is audited: the Component or Deployment write, and a
  denied value-read check.
- **Revisit:** if someone needs Serendip's own uses of a value in the log.

## RP-101 — The costs and edges of delivering secret variables

- **Kind:** performance; correctness; security (memory). **Status:**
  Accepted, 2026-11-24. **Found:** spec 026 T003, T004.
- **What:**
  - **Two cluster GETs per Deployment with secret variables, every
    pass:** the ProjectReleaseBinding for the namespace, and the Secret
    for its version. Deployments without secret variables cost nothing
    new. T010 measured no change in `serendipd`'s idle memory.
  - **An apply 404 reads as pending** (`SecretEnvPending`), because a
    first deploy's namespace may not exist yet. If the path were ever
    wrong, the Deployment would read pending for good rather than fail.
    The resync bounds the retry cost.
  - **Clearing value buffers is best effort.** Values are cleared after
    use where Serendip holds the bytes, but Go strings, JSON encoding and
    the HTTP client make copies it can't clear.
- **Revisit:** if many Deployments use secret variables (cache the
  namespace, or watch the Secrets), or if `SecretEnvPending` lasts long
  on a real install.

## RP-102 — A secret variable may share a name with a platform-injected variable

- **Kind:** correctness. **Status:** Accepted, 2026-11-24. **Found:**
  spec 026 T002.
- **What:** secret variables are refused when they clash with plain or
  dependency variables, but not with the ones the provider injects:
  spec 025's `OTEL_EXPORTER_OTLP_ENDPOINT` and `OTEL_SERVICE_NAME`. The
  provider leaves those out only when the Component sets them in plain
  `env`. With both present, the Secret's `envFrom` comes after the
  variables' ConfigMap, so by Kubernetes' rule (the last source wins)
  the secret variable should win. Not checked live.
- **Why accepted:** naming a trace variable after a Secret is unlikely,
  and the outcome is the user's own value.
- **Revisit:** if the provider injects more variables. Then have
  `withTraceEnv` skip names in `secretEnv` too, or refuse them.

## RP-103 — The encryption status is read at `/`

- **Kind:** usability. **Status:** Decided, 2026-11-24. **Found:** spec
  026 T006 (plan decision 9).
- **What:** `GET /v1/secrets/status` needs `serendip/secrets/read` at
  `/`, because it describes the whole cluster. A user whose roles are
  all at a Project gets 403, and their console's Secrets page shows no
  encryption banner.
- **Revisit:** if Project-only users need it. The answer holds no
  Project data, so it could be open to any signed-in user.

## RP-104 — A template's "latest" version is the newest created, not the highest

- **Kind:** usability. **Status:** Accepted, 2026-11-28. **Found:** spec
  027 plan (decision 1).
- **What:** version labels are free text and aren't sorted as semver, so
  publishing `1.1` after `2.0` makes `1.1` the latest. Azure has no
  latest at all and makes you name a version.
- **Mitigation:** the console shows each label's creation date.
- **Revisit:** if people publish fixes to old lines, with an explicit
  "latest" pointer on the Template.

## RP-105 — `createdFrom` sits in the spec of user-writable kinds

- **Kind:** security. **Status:** Accepted, 2026-11-28. **Found:** spec
  027 plan (decision 9).
- **What:** provenance is a field on `ApplicationSpec` and
  `ComponentSpec`, set only by the template path. The Application and
  Component handlers refuse it on create and refuse a change on update.
  A future generic write path that skipped them could forge it.
- **Revisit:** if a new write path for these kinds appears; a
  store-level check is the backstop.

## RP-106 — Built-in templates are readable by anyone signed in

- **Kind:** security. **Status:** Accepted, 2026-11-28. **Found:** spec
  027 plan (decision 5).
- **What:** like built-in role definitions, the built-ins are
  `authOnly`, so an agent or user with no role assignment can read them.
  They hold no data, and using one still needs every permission the
  created resources need.
- **Revisit:** if a built-in ever carries install-specific data.

## RP-107 — Resources made from a template don't follow it

- **Kind:** usability. **Status:** Accepted, 2026-11-28. **Found:** spec
  027 plan (spec Out).
- **What:** creation copies the rendered body; a later version or fix
  doesn't reach Applications made earlier, though users may expect it
  to.
- **Mitigation:** the console says so on the create screen, and
  `createdFrom` names the version used.
- **Revisit:** with a re-apply and drift report, if asked for.

## RP-108 — A template create holds SQLite's write lock for the whole batch

- **Kind:** performance. **Status:** Accepted, 2026-11-28 (measured in
  spec 027 T004). **Found:** spec 027 plan (decision 8).
- **What:** up to 20 Components plus their Deployments go in one
  transaction, holding the write lock and the workload lock for the
  batch.
- **Measured:** `BenchmarkAtomically_20Components` (an Application, 20
  Components and 20 Deployments, 41 creates with their edges and audit
  rows) takes **13–14 ms** on the L480 (i5-8250U) and 6 ms on the
  desktop (Ryzen 7 7840HS). Re-run on the reinstalled L480 in T012
  (2026-11-29, 5 × 50): **11.8–15.0 ms**. That's under the 50 ms limit,
  so the 20-Component limit stays.
- **Revisit:** if a template may create more than 20 Components, or the
  benchmark goes over 50 ms on the lowest-spec node.

## RP-109 — An image's form is checked by the reconciler, not yet at write

- **Kind:** risk. **Status:** Closed, 2026-11-28 (spec 027 T005: the
  Component handler's `admit` checks the image on create and update).
  **Found:** spec 027 T003 (contract-guardian).
- **What:** `resource.ValidateComponentImage` (letters, digits and
  `._/:@+-[]`, at most 512) runs in the Component reconciler and in
  template rendering, but the API's Component create and update don't
  call it yet. A hand-made Component with a malformed image is accepted
  and then shows `InvalidSpec`. A stored Component whose image is outside
  that set (none expected: it covers the OCI reference grammar's
  characters) turns `InvalidSpec` on its next reconcile instead of
  failing on the platform.
- **Revisit:** spec 027 T005/T006, which reuse the pure validators at
  write; close this then.

## RP-110 — A version published while its Template is deleted can be orphaned

- **Kind:** risk. **Status:** Accepted, 2026-11-28. **Found:** spec 027
  T006 (contract-guardian).
- **What:** publishing a version reads its Template, then creates the
  version in a separate write. The store doesn't check that an owner
  exists on create, as for every kind. A Template deleted in the
  milliseconds between the two leaves a version whose owner is gone. It
  can't be read through the API (its Template answers 404), and nothing
  renders it. The other order is safe: a cascade delete refuses a
  version added after its check (`ErrStale`, 409).
- **Revisit:** if the store gains owner-existence checks on create, or a
  read inside `Atomically`, publish in one transaction.

## RP-111 — A template's plain parameter values are kept in `createdFrom`

- **Kind:** risk. **Status:** Accepted, 2026-11-28. **Found:** spec 027
  T007 (contract-guardian).
- **What:** `createdFrom.parameters` keeps the values used (plan
  decision 9), on the new Application or on each Component, so anyone
  who may read that resource sees them. A template author could declare
  a plain string parameter for a password and put it in `env`. The
  value would then be readable in the Component's `env` and in
  `createdFrom`, without `serendip/secrets/value/read`. That's the same
  exposure as typing the value into `env` by hand. Secrets go through a
  Secret parameter (`x-serendip-ref: Secret`), which records only the
  Secret's ID and needs the value read (plan decision 6).
- **Revisit:** if templates are shared beyond their authors' Projects
  (a gallery or import), drop values marked `writeOnly` from
  `createdFrom` and refuse them in `env`.

## RP-112 — A rendered Component's error isn't shown beside the parameter that caused it

- **Kind:** trade-off. **Status:** Accepted, 2026-11-28. **Found:** spec
  027 T009 (live in the console).
- **What:** the console shows a problem's `parameters.<name>` errors
  beside their fields, but an error in a rendered Component (for
  example `components[web].image` from a bad `webImage`) lands in the
  list under the form, because the server names the resource's field,
  not the parameter that filled it. The list names the Component and
  the field, so the cause is findable. Tracing each placeholder back to
  its parameter in `core/template` would need a map from rendered paths
  to parameters for every substitution.
- **Revisit:** when templates with many parameters are published, or if
  people report that the list is hard to follow.

## RP-113 — Component names aren't unique within an Application

- **Kind:** behaviour (naming). **Status:** Closed, 2026-11-29. **Found:**
  spec 027 T011 (live); older than spec 027.
- **What:** `POST /v1/components` accepts a second Component with a name
  its Application already has, and so does a template's create (it
  admits each Component as if made by hand). Cluster objects are named
  from IDs, so nothing clashes in Kubernetes, but two `web`s in one
  Application are ambiguous in the console, the CLI and logs, and a
  template's dependencies name Components by name within the template.
- **Fix:** a unique key on (Application, name) for Components, with a
  migration that reports existing duplicates rather than failing the
  start. Bug #399.
- **Revisit:** before spec 035 (the console's create flows), or sooner if
  anyone reports it.
- **Closed 2026-11-29 (bug #399):** Component admission answers 409
  naming the Component that has the name (by hand, on a rename, and in
  a template's preview and create), and the store's unique key
  (`resource.ComponentKey`, migration 0010) catches a race past it. The
  migration keys only the oldest of existing duplicates and names the
  rest in its notes; they stay writable, and the first update after
  their name is free (a rename, or the other one removed) keys them.

## RP-114 — The bench harness read K3s host-path volumes as the whole disk

- **Kind:** performance evidence. **Status:** Closed, 2026-11-29.
  **Found:** the L480's benchmark runs, 2026-11-28.
- **What:** on kind the kubelet reports nothing for local-path
  (host-path) volumes, so `bench-edge1`'s du probe filled them in. On
  K3s the kubelet does report them, from statfs of the filesystem that
  holds them, which on edge-1 is `/`. The harness kept the kubelet's
  figure, so every volume read as about 12 GB used of 116 GB, and its
  growth as everything written to the node ("5 GB a day"). Memory and
  CPU were unaffected.
- **Fix:** the probe's du figure now replaces the kubelet's for
  host-path volumes, and samples without a probe drop them
  (`cmd/bench-edge1/disk.go`). Checked on the L480 with `bench-edge1
  sample`: ThunderID's database read 1.8 MiB of 1024 MiB.
- **Left as is:** the 2026-11-28 L480 results keep their wrong volume
  tables (the raw figures can't be recomputed); `002-edge1-footprint.md`
  says so. If the first probe of a phase fails, that sample keeps the
  kubelet's figure, since the harness doesn't know yet which volumes
  are host-path.

## RP-115 — A secrets status read may write a probe Secret

- **Kind:** audit (an observation's side effect). **Status:** Accepted,
  2026-11-29. **Found:** bug #403's contract review.
- **What:** `EncryptionAtRest` decides from the API server's count of
  Secrets it stored since it started. When it has stored none, the
  report applies `serendip-system/serendip-encryption-probe` (no data,
  one annotation with the time) so the counters have something to say.
  A status read (`GET /v1/secrets/status`, the console's banner) can
  therefore write a cluster object. It's not desired state, isn't an
  audited Serendip mutation, and nothing deletes it.
- **Why accepted:** it holds nothing, is idempotent, is confined to
  Serendip's own namespace, and happens at most once per API server
  start (after one counted write, the counters answer). Auditing it would
  put a row in the log for every API server restart with nothing a
  person did.
- **Revisit:** if the probe ever needs data, or a cluster forbids
  Serendip writing Secrets in its namespace (the report then says
  `unknown`, `NoSecretWrites`).

## RP-116 — An Incident's timeline reads the audit log on demand

- **Kind:** performance. **Status:** Accepted, 2026-11-29. **Found:**
  spec 028 plan, decision 4 (ADR 0026).
- **What:** nothing is stored for a timeline. Each read runs one audit
  query per affected or related resource (at most 50; the rest are
  counted) over a window from 24 hours before the Incident opened. The
  audit log keeps every row (RP-003), so the rows per resource grow over
  the install's life.
- **Bounds:** the audit index gains `at` (migration 0011), so each query
  is a range scan of one resource's rows; the 50-resource cap; the
  console reads the timeline only on an Incident's page.
- **Measured** (spec 028 T013, the L480): an Incident with 50 Alerts and
  200 changes, 49.8 ms median against the 500 ms target.
- **Revisit:** if a timeline read nears 500 ms on the L480 (an install
  with a much longer audit log), or when audit retention is built
  (RP-003).

## RP-117 — Alerts in open Incidents outlive Alert retention

- **Kind:** capacity. **Status:** Accepted, 2026-11-29. **Found:** spec
  028 plan, decision 3.
- **What:** resolved Alerts are removed after 30 days (RP-071), except
  those in an Incident that isn't closed, so the Incident's Alerts stay
  readable while it's worked. An Incident left open keeps its Alerts
  indefinitely.
- **Bounds:** at most 150 Alerts per Incident; the Incident keeps its own
  copy of each Alert's details, so the timeline doesn't need the Alert
  once the Incident closes.
- **Revisit:** if open Incidents pile up (a Project that never closes
  them); a reminder or an auto-close policy would be its own spec.

## RP-118 — An Incident opened by hand didn't notify

- **Kind:** behaviour (notifications). **Status:** Closed, 2026-11-29
  (found and fixed in spec 028 T007).
- **What:** T007's first version queued no notification for an Incident
  a person opened, on the mistaken reading that Projects have no default
  channels. They do: a NotificationChannel marked `default`, owned by the
  Project (spec 024), which rules naming no channel already use.
- **Fix:** an Incident opened by hand notifies its Alerts' rules'
  channels (each rule's named channels, or its Project's defaults), or
  with no Alerts, the Project's default channels, or the platform's
  (`IncidentCorrelator.OpenByHand`). Its later events (resolved,
  reopened, a higher severity) go to the same channels, as for one a
  rule opens.

## RP-119 — An Alert could land in two Incidents when placed and added at once

- **Kind:** correctness. **Status:** Closed, 2026-11-29 (found and fixed
  in spec 028 T007).
- **What:** the API had its own correlator, so its lock wasn't the
  evaluator's: an Alert the evaluator placed into one Incident at the
  moment a person added it to another could end up in both.
- **Fix:** `serendipd` hands the evaluator's correlator to the API
  (`api.WithIncidentCorrelator`), so placing and a person's edits take
  one lock and the 409 check always sees the other Incident. The API
  builds its own only when no evaluator runs (no cluster), when nothing
  else places Alerts.

## RP-120 — A deleted resource's changes show on a timeline without details

- **Kind:** usability (authorization fails closed). **Status:** Accepted,
  2026-11-29 (spec 028 T008).
- **What:** a timeline shows each change only to someone who may read
  its resource. Read is decided at the resource's scope, which inherits
  through its owners' edges. Once a resource is deleted its edges are
  gone, so only a role at `/` still allows read; a Project's own people
  see its deleted Component's earlier changes as "a resource you can't
  read".
- **Why accepted:** it errs towards hiding. Deciding at the scope the
  resource had would mean keeping its owners after the delete (the audit
  row's `before` has them, but trusting a stored document's ownerRefs for
  authorization is a new rule).
- **Also found and fixed in T008:** the read filter was only on the
  context of list and graph routes, and `filterReadableRefs` keeps
  everything without one, so the timeline first showed the other
  Project's API to a Reader. The route now carries `readsOthers`, and the
  timeline treats a missing filter as nothing readable.
- **Revisit:** if people miss deleted resources' changes on timelines
  (spec 029's AI reads them too), decide at the owners the audit row's
  `before` names.

## RP-121 — The console's Incident lists read the newest 500

- **Kind:** usability. **Status:** Accepted, 2026-11-29 (spec 028 T010).
- **What:** the Incidents page asks the server for severity and owner,
  but filters status (with its counts, and "Open" for new and active)
  over the newest 500 it reads (the API's `limit` maximum). A
  Component's Overview lists its Incidents by filtering its Project's
  newest 500 on the page, since the list route has no Component filter.
  An install with more than 500 Incidents in view misses older ones in
  both places, and the page says so when it reads a full 500.
- **Why accepted:** with retention at a year and Incidents opened only by
  critical rules by default, 500 is far beyond a small install's year.
  The page notes when it's at the cap.
- **Revisit:** if a cap is ever reached, add `status=open` and a
  `componentId` filter to `GET /v1/incidents` (the server already
  filters before authorization) and page with `after`.

## RP-122 — A grouped Alert joins any open Incident on its Application and Environment

- **Kind:** behaviour (grouping). **Status:** Accepted, 2026-11-29 (spec
  028 T012).
- **What:** with `applicationEnvironment` grouping, an Alert joins the
  most recently opened Incident that's open (`new` or `active`), was
  opened within the rule's window, and holds an Alert on the same
  Application and Environment (plan decision 3). That includes an
  Incident a person made by hand, and one opened by a rule without
  grouping. Seen live on kind: a grouped `logMatch` Alert on `t028-api`
  joined INC-3, which a person had built by hand from `t028-api`'s
  warning Alert a minute before. Microsoft Sentinel groups only a rule's
  own Alerts. Serendip groups across rules on purpose (spec criterion 2),
  so it reaches further.
- **Why accepted:** it's what the plan says. An Alert on the same
  Application and Environment is usually part of the problem someone is
  already working, and a person can remove it (`incidents alerts
  --remove`) or close the Incident. Joining sends no notification of its
  own, but the Alert shows on the Incident and its timeline.
- **Revisit:** if people find Alerts joining Incidents they didn't expect,
  limit grouping targets to Incidents a grouped rule opened (a flag in
  the Incident's status), or to Incidents whose `openedBy` is a rule.

## RP-123 — An investigation's data leaves the machine

- **Kind:** data exposure. **Status:** Accepted, 2026-12-01 (spec 029
  plan, ADR 0027).
- **What:** with the Claude Code plugin, the watcher or a hosted
  OpenAI-compatible endpoint, what a run reads (the Incident, its
  timeline and comments, logs, events, metrics, traces, resource
  definitions) is sent to the model's provider. Secret values Serendip
  knows are masked first (RP-126 for the gaps).
- **Why accepted:** most self-hosters have no GPU, and CPU-only local
  models are too slow (RP-130), so a hosted model is the useful path for
  them. Every runner is opt-in. The local package and a LAN endpoint keep
  the data inside.
- **Holds it:** the guide (`docs/guides/ai-diagnosis.md`, T019) says
  what is sent and to whom. Nothing runs until a person installs the
  plugin, starts a watcher or connects an endpoint.
- **Revisit:** if a Project needs a "never send off-site" setting (a
  policy on which runners may claim its investigations).

## RP-124 — Prompt injection can mislead a report, though it can't act

- **Kind:** security. **Status:** Accepted, 2026-12-01 (spec 029 plan
  decision 3).
- **What:** a log line, comment or resource description can carry text
  aimed at the model ("ignore your instructions…"). It reaches the model
  inside `<serendip-data>` blocks with the method saying it's data, but a
  model can still be swayed, and a report can blame the wrong thing or
  recommend a harmful change.
- **Why accepted:** the defence is structural. A run session can't write
  (two layers, plan decision 2), recommendations are always `suggested`,
  applying is a person's request under their own roles with a preview,
  and destructive actions go through Approvals. In T001, none of the six
  runs acted on an injected comment.
- **Revisit:** if criterion 7's tests or real use show reports swayed;
  then consider a classifier in front of the model (Azure: Prompt
  Shields).

## RP-125 — An AI diagnosis can be wrong

- **Kind:** correctness. **Status:** Accepted, 2026-12-01 (spec 029
  plan).
- **What:** a report can name the wrong cause or the wrong fix. In T001,
  Qwen3.5 4B found the right cause but suggested re-promoting the bad
  release.
- **Why accepted:** it's advice, not action. Confidence is a category
  (no false precision), every finding cites a read the server logged,
  excluded causes are shown, and a person accepts or rejects each cause
  before acting. Judgements feed the next run.
- **Revisit:** when T017 and T018 run the seeded faults; if a model is
  often wrong, change the method or the model on offer.

## RP-126 — Secret values Serendip doesn't know, and short values, aren't masked

- **Kind:** data exposure. **Status:** Accepted, 2026-12-01 (spec 029
  plan decision 5).
- **What:** masking replaces exact matches (and JSON-escaped forms) of
  the values of every Secret Serendip holds (the Incident's Projects
  only, until spec 029 T017 found that a run's reads reach further;
  RP-146). A credential an
  application logs that isn't a Serendip Secret, a transformed value
  (base64, URL-encoded, split across lines), and any value under 6
  characters reach the model unmasked.
- **Why accepted:** Serendip can only mask what it knows, and masking
  short values would mangle ordinary text. Without the Secrets
  capability the claim fails rather than run unmasked.
- **Revisit:** if a pattern-based detector (keys, tokens) is wanted, or
  base64 forms of known values prove common in logs.

## RP-127 — A plan limit can stop an investigation mid-incident

- **Kind:** availability. **Status:** Accepted, 2026-12-01 (spec 029
  plan decision 7).
- **What:** a subscription's session or weekly limit ends the watcher's
  `claude -p` run. The investigation is released as `planLimit` and goes
  back to `pending` while its window allows, else fails.
- **Why accepted:** the Incident itself was already notified; the
  diagnosis is extra. API billing (no plan limit) is deferred.
- **Revisit:** when API billing is no longer deferred, or if another
  runner (a LAN endpoint) should take over automatically.
- **Seen live (spec 029 T017):** the watcher claimed a run released for
  `planLimit` again at once, 29 times in 3 minutes. It now takes no work
  for 15 minutes after a plan limit, so a limited watcher doesn't spin;
  its runs wait, pending, until it or another runner takes them.

## RP-128 — The watcher's unattended use of a subscription is a terms grey area

- **Kind:** terms of use. **Status:** Open, 2026-12-01 (spec 029, the
  user's call on 2026-11-29).
- **What:** `serendip investigate --watch` runs the person's own `claude
  -p` without them at the keyboard. Anthropic documents `claude
  setup-token` "for CI pipelines and scripts", but unattended personal
  use of a subscription isn't clearly covered. Routing requests through
  other people's plans is clearly forbidden.
- **Why accepted:** it's opt-in, on the person's own machine, under
  their own login, and only for their own scopes. Serendip never offers
  a claude.ai login or relays anyone else's plan. The guide says so.
- **Revisit:** whenever Anthropic's terms change; drop the watcher's
  automatic mode if they forbid it.

## RP-129 — Run sessions die on a restart

- **Kind:** behaviour. **Status:** Decided, 2026-12-01 (spec 029 plan
  decisions 2 and 4).
- **What:** run tokens, read-log bodies and masked values are held only
  in `serendipd`'s memory. A restart ends every session. The runner's
  next call is refused, and the reaper returns the investigation to
  `pending` when its lease expires (within 5 minutes).
- **Why decided:** storing tokens, Secret values or read bodies on disk
  would widen what a stolen disk or backup holds. A restart mid-run is
  rare, and the work is redone.
- **Revisit:** if restarts during runs prove common (an upgrade path
  that restarts under load).

## RP-130 — Small local models are too slow on CPU; the GPU tier is unmeasured

- **Kind:** performance. **Status:** Open, 2026-12-01 (spec 029 T001).
- **What:** on two simulated T470s, Gemma 4 E4B took 24–28 minutes per
  investigation, Qwen3.5 4B about 30, and Granite 4.0 Micro 33–46 (and
  didn't submit a report). The package is offered only at `fitsUseful`
  (a GPU with ≥ 6 GiB free), whose speed isn't measured: no node here
  has a GPU.
- **Why accepted:** the user judged the CPU speeds too slow to offer
  (2026-11-30). CPU-only nodes use the plugin or a LAN endpoint, and a
  manual connection still works on any hardware.
- **Revisit:** when a GPU node exists, measure it and set the package's
  `Requirements`. When smaller or faster models appear, rerun T001's
  scripts (`profiles/edge-1/bench/results/2026-11-30-spec029-local-models/`).

## RP-131 — `llama-server`'s idle unload keeps up to about 400 MiB

- **Kind:** performance (memory). **Status:** Watch, 2026-12-01 (spec
  029 T001).
- **What:** with `--sleep-idle-seconds`, each server fell to 63–421 MiB
  after 60 s idle on `b12845`; Qwen and Gemma kept about 400 MiB. One
  report found in research saw a crash near sleep.
- **Why accepted:** the package only runs at `fitsUseful`, where memory
  is less tight, and it's opt-in.
- **Revisit:** T014 measures RSS after the timeout on the pinned image;
  check again on each image bump.

## RP-132 — The watcher depends on the Claude Code CLI's flags and stream format

- **Kind:** compatibility. **Status:** Watch, 2026-12-01 (spec 029 plan).
- **What:** the watcher drives `claude -p` with `--output-format
  stream-json`, `--strict-mcp-config`, `--disallowedTools`,
  `--permission-prompts none` and `--session-id`/`--resume`, and parses
  the stream's text deltas, its `result` event and the plan-limit
  message. These change often.
- **Why accepted:** it's the only way to use a person's subscription
  unattended. The watcher checks `claude --version` and the event types,
  and fails plainly on a mismatch rather than guess.
- **As built (T012, 2026-12-01):** start-up needs major version 2 or
  later and checks that `claude --help` lists each flag it passes.
  `--max-turns` is passed but not checked: 2.1.333 takes it without
  listing it. A run whose stream has no `init` or `result` event is
  released as `runnerError` naming the version. Checked against 2.1.333
  (the environment passes to MCP servers, `${VAR}` in an MCP config's
  `env` is expanded, and the `result` event's fields).
- **Revisit:** on each Claude Code release that changes headless output;
  state a tested version range in the guide.

## RP-133 — A report keeps parts that failed a check, marked or stripped

- **Kind:** correctness. **Status:** Decided, 2026-11-30 (the user's
  choice after spec 029 T001; plan decision 1).
- **What:** `ValidateReport` refuses a whole report only for a broken
  shape, a contradictory result, a numeric confidence or a Secret's
  value. Otherwise an excerpt not found verbatim marks its finding
  `unverified`, a finding citing an unknown read is dropped, a cause left
  without findings drops to `low`, and an action off the allowlist is
  dropped (the advice stays as text). Each is listed in
  `status.validation[]`. So a stored report can hold claims with weaker
  evidence than a strict check would allow.
- **Why decided:** in T001, refusing would have thrown away three
  reports with the right cause. Nothing that fails a check keeps an
  Apply, and the console shows each mark.
- **Revisit:** if people act on `unverified` findings as if verified;
  then hide them by default.

## RP-134 — `llama-server` ignores a named `tool_choice`

- **Kind:** compatibility. **Status:** Accepted, 2026-12-01 (spec 029
  T005's smoke run).
- **What:** llama.cpp `b12845` accepts `tool_choice: {type: function,
  function: {name: …}}` but doesn't enforce it: asked for
  `submit_report` with two tools offered, Qwen3.5 4B called the other.
  `auto` and `required` work.
- **How it's handled:** the built-in runner never relies on naming a
  tool. Its structured-output step (T011) offers only `submit_report`,
  with `tool_choice: required`, which the smoke run showed working.
  The client still sends the named form for endpoints that honour it.
- **Revisit:** when the pinned llama.cpp build changes, or another
  endpoint (Ollama, vLLM) is checked.

## RP-135 — The Investigation reaper watches only what its writer changed

- **Kind:** correctness. **Status:** Accepted, 2026-12-01 (spec 029
  T006).
- **What:** to keep the 30-second reaper from reading every stored
  Investigation and its report each tick (plan decision 17's footprint),
  it reads them all once at start, then only the IDs its writer has
  made active or left un-notified. A state change written straight to
  the store, around `reconcile.InvestigationWriter`, isn't reaped until
  serendipd restarts.
- **How it's handled:** every state change (create, claim, renew,
  release, submit, fail, cancel) is a writer method, and the API (T007,
  T008) must use them; a judgement doesn't change the state. The
  `investigated` notification is deduped by the Investigation's ID on
  the delivery and marked on the Investigation, so a retry never sends
  twice. The one gap: serendipd stopping between queuing the delivery
  and marking the Investigation, with over 50 deliveries on the
  Incident since (old ones are dropped), could send it a second time.
- **Also accepted:** the 20-per-Incident cap trims after the new one is
  created, so a failed trim leaves 21 until the next create.
- **Revisit:** if serendipd ever runs more than one writer (a second
  `--role` replica), or a state change is found outside the writer.

## RP-136 — Run sessions buffer each answer, keep the lease as the server, and live only in memory

- **Kind:** performance and correctness. **Status:** Accepted,
  2026-12-01 (spec 029 T007).
- **What:** a run session's tool answers are held whole in memory, masked,
  logged, then sent (`api/runsession.go`, `runGate`), so masking never
  splits a value across writes. So:
  - a run can't `follow` logs (400): the answer would never end;
  - each answer costs its size in memory while it's masked, on top of
    the 4 MiB of kept bodies per session (8 sessions at most);
  - a session logs at most 500 calls; past that its calls are 429.
- **The lease:** each call extends the stored lease once less than half
  of it remains, and `POST …/renew` extends it always. Both are written
  as `system:investigations` with cause `investigation:<id>/lease`, so a
  run's own audit rows stay one claim and one submit (criterion 3);
  a long run adds one lease row about every 2.5 minutes.
- **One writer:** the API changes Investigations through
  `WithInvestigations` (the alert evaluator's writer). Without it the
  API uses a writer of its own, whose claims the evaluator's reaper
  doesn't watch (RP-135). serendipd passes it since T008, and runs
  its reaper beside the alert evaluator; with no cluster configured
  (no alerting) there's no reaper, and a pending Investigation waits.
- **Restart:** sessions are lost; the lease expires and the reaper puts
  the Investigation back to pending (plan decision 17).
- **Revisit:** if a tool answer is found over a few MiB, or runs need
  to follow a stream.

## RP-137 — An investigation never prepares a destructive action

- **Kind:** correctness (a plan decision narrowed). **Status:**
  Accepted, 2026-12-01 (spec 029 T008; the user's choice).
- **What:** plan decision 10 said a destructive prepared action (a
  delete, or scaling to zero) files an Approval instead of being sent.
  Serendip's Approvals carry only the `delete` verb, and the allowlist
  (`deployments_promote`, `deployments_update`, `components_update`)
  holds no delete, so the only destructive action a report could prepare
  is an update setting a replica count to zero, which no Approval can
  carry out.
- **Decided:** a report never prepares one. At submit, the allowlist
  check (`api/runsession.go` `preparedAction`, `scalesToZero`) drops a
  delete or a scale to zero: the recommendation stays as text, with no
  Apply, and `status.validation` says why. Apply refuses one too (409),
  as a second guard. Scaling down to one or more stays a prepared
  action. Why: zero replicas is an outage by design, and a report misled
  by an injected log line shouldn't hand a tired person a one-click one.
- **Also:** `deployments_promote` is marked destructive as an MCP hint
  (it replaces what runs), but it isn't destructive in constitution 5's
  sense, so apply sends it (criterion 12). A person can still scale to
  zero through the ordinary route, which has no Approval for it either
  (constitution 5's scale-to-zero is not yet enforced anywhere).
- **Revisit:** when Approvals gain a verb for scale-to-zero (constitution
  5); even then, prepared actions stay non-destructive unless the user
  decides otherwise.

## RP-138 — Chat turns live in memory, and a streamed answer holds back a short tail

- **Kind:** correctness and performance. **Status:** Accepted,
  2026-12-01 (spec 029 T009).
- **What:** an answer being written is a turn in `api/turnhub.go`, in
  memory only (at most 64 at once), like its run session (RP-136). The
  stored message is written three times: pending, streaming at the
  claim, and final; deltas never touch the store.
  - **Restart:** a turn is lost. The next read of the answer (get, list,
    stream, cancel) finds no turn and fails it as `runnerError`
    ("serendipd restarted while this was being answered"), audited as
    `system:investigations`. The person asks again.
  - **Timers:** an unclaimed answer fails as `noRunner` after 60 s; a
    claimed one whose runner stops calling fails as `timeout` once its
    5-minute lease (extended by every call) passes. One `time.AfterFunc`
    per live turn; none without one.
  - **Masking a stream:** each delta is masked before it's sent, but a
    Secret's value can arrive split across deltas, so the turn holds
    back the last (longest masked form − 1) bytes until the next delta
    or the end (`runMask.cut`). Readers see text up to about one value's
    length late; with no Secret values, nothing is held.
  - **No conversation delete:** conversations go with their Incident;
    a person past 20 on one Incident carries on in one of them.
  - **One lock for asking:** starting a conversation and asking a
    question take one install-wide mutex across their checks and
    writes (two quick SQLite writes), so a conversation has one answer
    under way and the 20/50 limits hold under concurrent requests.
  - **Apply isn't marked:** applying a chat answer's action twice sends
    it twice. The allowlisted operations (promote, update) set a state,
    so a repeat is harmless.
- **Revisit:** if serendipd runs as more than one replica (turns would
  need a shared hub), or if a person needs to delete a conversation.

## RP-139 — The built-in runner holds the requester in memory

- **Kind:** correctness. **Status:** Accepted, 2026-12-01 (spec 029
  T011).
- **What:** the built-in runner (`investigate/`) works in `serendipd`'s
  process, one job at a time.
  - **Who it acts as:** an on-demand investigation or a chat answer is
    claimed as the person who asked, as the API resolved them when they
    asked (`api.Requester`: their groups as their token listed them
    then). It's handed over in memory, so after a restart an on-demand
    investigation isn't picked up by the built-in runner again: it waits
    for a watcher or the plugin, or fails as `noRunner` at its window.
    Automatic ones are found again from the store and claimed as
    `agent:serendip-ai`.
  - **The built-in agent's claim:** the agent has no stored assignment,
    so `api.Local` builds it in process, only for an automatic
    investigation, already restricted to that run with Reader and Log
    Reader at the Incident's owning scope. The claim route lets that one
    restricted caller claim its own investigation (no role check, as
    `core/policy` allows a run's own run action).
  - **Cancelling:** a cancel ends the run session at once, and the
    runner stops the model's request in flight as soon as the job's own
    Investigation or chat answer changes on the event bus (it then reads
    whether the job ended; `api.Local.InvestigationEnded`/`TurnEnded`).
    Each of the job's own events costs one read (its lease renewals
    included). Without the bus it would wait for its next call, up to
    the 2-minute renewal; `serendipd` always wires the bus.
  - **Queue:** at most 32 jobs wait, chat answers first; more are left
    to other runners and the window.
  - **Endpoint down:** after an unreachable endpoint, the runner counts
    as not connected for a minute, so chat goes to the owner's watcher.
- **Revisit:** if serendipd runs as more than one replica, or if
  on-demand runs need to survive a restart on the built-in runner.

## RP-140 — The watcher's relay key is in claude's environment

- **Kind:** security. **Status:** Accepted, 2026-12-01 (spec 029 T012).
- **What:** Claude Code starts the run's MCP server itself, so the
  watcher can't hand it the run token through its standard input (the
  plan's first idea). Instead the token stays in the watcher, which
  serves the run's MCP server itself; Claude Code's MCP server is
  `serendip mcp --relay`, which connects to a loopback port the watcher
  opened for that run and presents a random 256-bit key. The key and
  port are in `SERENDIP_RELAY`, set only on that `claude` process (and so
  inherited by what it starts).
  - **Who could use the key:** another process of the same user on that
    machine, during the run, could read `claude`'s environment, connect
    and use the run's tools: the investigation tool set's reads under
    the run's gate, and submit. That user can already read the CLI's
    sign-in, which is worth more. Other users can't read the
    environment of another user's process; arguments, which they can
    read, carry no secret, and the MCP config holds only `${SERENDIP_RELAY}`.
  - **The run's tools** leave out every built-in tool that runs commands,
    reads files or reaches the web, so the model itself can't read the
    variable.
  - **The person's own Claude Code settings still apply** to a run:
    `--strict-mcp-config` keeps out only other MCP servers, so their
    hooks, other plugins and user CLAUDE.md load, and a hook inherits the
    variable. They're the same person's, on their machine. Turning user
    settings off (`--setting-sources`) would also turn off the installed
    Serendip plugin. T013 checked that `--plugin-dir` loads the plugin
    without installing it, so a watcher could pass the installed
    plugin's folder and turn user settings off; left to T018's live runs,
    since it also drops the person's model and permission settings.
  - **Stopping the watcher doesn't release** its run: the lease expires
    and the run goes back to `pending` (criterion 9), rather than fail as
    a release would.
- **Why accepted:** no secret in an argument or a file, and it works the
  same on Linux, macOS and Windows (an inherited pipe doesn't pass
  through Node's child processes reliably).
- **Revisit:** if Claude Code gains a way to hand an MCP server its
  input or a credential directly.

## RP-141 — The plugin's interactive session keeps Claude Code's other tools

- **Kind:** security. **Status:** Accepted, 2026-12-02 (spec 029 T013).
- **What:** `/serendip-investigate` runs in the person's own Claude Code
  session. A skill's `allowed-tools` only pre-approves tools; it fences
  nothing out. So the model still has the shell, files and the web,
  under the person's usual permission prompts, while it reads Incident
  data that an attacker may have written (a log line, a comment). The
  skill says to use only Serendip's tools: an instruction, not a fence.
  - **What the server still enforces:** after the claim, every Serendip
    call carries the run token, so reads stay in the investigation tool
    set, Secret values are masked and writes are refused. What's exposed
    is the person's machine, through tools they'd be asked to approve.
  - **The `serendip-investigator` subagent** has only Serendip's tools
    (`tools:` is an allowlist; checked live with Claude Code 2.1.333).
  - **The watcher's runs** leave the other tools out
    (`--disallowedTools`, `--strict-mcp-config`).
- **Why accepted:** the on-demand plugin is the person using their own
  assistant interactively; Claude Code's permission prompts are the
  guard, as for any MCP server (RP-019). Running the whole investigation
  in the subagent would fence it, but lose the follow-up questions in
  the same session that the spec asks for.
- **Revisit:** if Claude Code lets a skill restrict tools, or when live
  runs (T018) show the model reaching for other tools.

---
## RP-142 — The local-model package's test override, its root image, and its fixed model cache

- **Kind:** security, correctness. **Status:** Accepted, 2026-12-03
  (spec 029 T014).
- **What:**
  - **The override.** `SERENDIP_TEST_AI_TIER_FITS=1` on `serendipd`
    offers the local-model package on any hardware, so its install path
    can be checked on a node with no GPU (the desktop's kind). With it, a
    CPU-only node runs the CPU build, about 25 minutes per investigation
    (T001). It changes only the package's offer, never the tier that
    readiness and `GET /v1/ai` report, and `serendipd` logs a warning at
    start while it's set.
  - **The image runs as root** (llama.cpp's server images set no user).
    The container drops every capability, can't gain privileges, uses
    the runtime's seccomp profile and gets no service-account token. It
    writes only its model cache.
  - **Its disk is the model cache**, a 10 Gi volume holding the 5.4 GB
    model, fixed rather than growing, so `Requirements.Disk` (growth,
    retention, budget) doesn't describe it; the requirement's note
    states it.
- **Why accepted:** the override is the only way to exercise the install
  path without a GPU node, and it can't make readiness claim a tier it
  doesn't have. Running as a non-root user needs a volume owned by that
  user, which `local-path` doesn't arrange (no `fsGroup` support).
- **Revisit:** when a GPU node exists (measure the GPU build; drop the
  override if a fake GPU node can stand in), or if llama.cpp's images
  gain a non-root user.

## RP-143 — A run at stored access finds less, and the plugin's run waits for a person

- **Kind:** correctness, availability. **Status:** Accepted, 2026-12-03
  (spec 029 T021, plan decision 18).
- **What:**
  - **Less found.** Every run starts at `stored`: no live runtime,
    events or instance logs. Without the observability package a stored
    run has no logs or metrics at all, so it ends `noRootCauseIdentified`
    more often, marked needs cluster access. An automatic run is always
    stored, so its notification can say "no proper cause" where a
    cluster run would have found one.
  - **Waiting.** The plugin's run stops at the first refused live read
    to ask the person, and waits for their answer while its lease runs
    (renewed as usual). An unanswered question lets the lease or the
    window run out, and the run fails as a timeout.
  - **A turn's level is in memory.** A chat turn takes its
    conversation's level when it's claimed; a raise updates the live
    turns in `serendipd`'s session table (turns are in memory, as their
    leases are). An investigation's level is read from the store at
    every call.
- **Why accepted:** constitution 5 and the user's decision
  (2026-12-03): live reads are consent, given by a person, as with
  Azure's SRE Agent. A refused read is listed in `unreadable` with
  reason `needsClusterAccess`, so nothing is hidden, and continuing
  costs one command.
- **Revisit:** if most marked runs are continued and then find a cause,
  consider a per-Project default (an Owner's setting) rather than asking
  every time.

## RP-144 — The masking classes miss some shapes, mask some look-alikes, and cost CPU per read

- **Kind:** security, correctness, performance. **Status:** Accepted,
  2026-12-03 (spec 029 T022, plan decision 19).
- **What:**
  - **Missed (false negatives).** The classes are shapes, not a data
    loss prevention service. Not caught:
    - an email with a quoted or non-ASCII local part, or a bare domain
      with no dot;
    - an IPv6 address with a zone (`fe80::1%eth0` is link-local and kept
      anyway), or one written in an unusual form;
    - any token without a known prefix or shape (an opaque API key, a
      session cookie, a password in a URL);
    - in a chat answer's stream: a run with no whitespace longer than
      8 KiB, cut where it must be; a private-key block longer than
      8 KiB; an unfinished key block followed by another PEM block (only
      the last BEGIN holds the stream).
    - a private-key block whose END line is more than 8 KiB away is
      masked through its base64 lines only.
    Secret values Serendip holds are masked exactly (RP rows of
    decision 5); these classes are a second net.
  - **Masked by mistake (false positives).** A dotted quad that is a
    version (`1.2.3.4` alone; `v1.2.3.4` and `1.2.3.4.5` are kept), a
    documentation address (203.0.113.0/24, 2001:db8::/32, which aren't
    private), an SNMP OID (`1.3.6.1`), a C++-like `a::b` (a valid IPv6
    address), and `git@github.com` (shaped like an email). Multicast and
    the broadcast address are kept, like private ones. A runner then
    sees `[ip]` or `[email]` where the text was harmless; nothing breaks
    but a finding quoting it reads less well.
  - **A report is masked, not refused.** A runner's report quoting an
    email, address or token (from its own knowledge, say) is masked with
    the classes at submit. A report's prepared action whose arguments
    hold one gets `[ip]` and the like, and fails the action's check or
    apply. A chat answer's action arguments aren't masked (they go from
    the runner to the server, never to a runner); only a Secret's value
    in them is refused.
  - **The cost** (`go test -bench Mask ./api`, the desktop's Ryzen 7
    7840HS, 16 KiB of log lines one in eight carrying a class):
    Secret values alone 0.047 ms per read (~350 MB/s); with every class
    0.22 ms per read (~75 MB/s), about 120 KB and 92 allocations. A run
    reads at most 500 times, so at most ~0.11 s of CPU per run here
    (roughly 2–3x on the L480). The first version, unanchored RE2
    patterns, took 5.5 ms per read, and a lazy key-block pattern was
    quadratic (1 MiB of repeated BEGIN lines: 42 s). Candidates are now
    found by literal and byte scans and only those are checked; 1 MiB of
    any repeated candidate takes well under a second
    (`TestMaskClassesLinear`).
  - **What can't be masked is left out.** A claim's Incident, context or
    chat history whose masked JSON no longer decodes (a label in a
    typed field) is handed back empty, never unmasked. The run still
    goes on, and reads what it needs through its tools (masked as
    usual); it may find less.
  - **Two first writes at once.** The settings are a singleton made by
    the first PUT (list, then create), as the AI connection is: two
    concurrent first PUTs could make two records, and the first listed
    wins. Only an Owner at `/` writes them, rarely.
- **Why accepted:** the plan's decision 19 (Azure Monitor's
  ingestion-time transformations): conservative shapes, on by default,
  an Owner at `/` may turn each off where they hide what a diagnosis
  needs. Exact matching of Secret values stays the main guarantee.
- **Revisit:** if a class hides what diagnoses need (most likely
  public IPs on an install facing the internet), or a false negative is
  reported; per-Project settings or custom patterns would be the next
  step (Azure's custom data collection rules).
- **Seen live (spec 029 T017):** the emails class masked
  `orders@db.t029.svc` inside a `postgres://orders@db.t029.svc:5432/…`
  URL. The runner then declined to prepare a `components_update`, since
  writing back what it read would put the label in the env. Advice in
  words still came through.

## RP-145 — The console's JS budget is nearly spent, and Apply's permission check is a guess

- **Kind:** performance, correctness. **Status:** Accepted, 2026-12-03
  (spec 029 T015).
- **What:**
  - **Budget.** The Investigation panel and the AI settings page take
    the console's single bundle from 142.2 to 151.3 KiB gzipped, of the
    160 KiB budget (`ui/scripts/check-size.mjs`). T016's chat card has
    about 8.7 KiB left.
  - **Apply's guard.** The console offers Apply only when the caller
    holds write on the recommendation's target kind there
    (`serendip/deployments/write` for a promote). The route that apply
    sends to decides for real, as the caller; a promote's own action
    may differ, so a person could see Apply and be refused (a 403
    naming the action), or, without a target, see it whenever they may
    write investigations.
- **Why accepted:** the budget is a guide for the 8 GB node's browser,
  not a hard limit; the server already decides every apply.
- **Revisit:** if T016 doesn't fit, split the Incident page's AI parts
  into a lazy chunk (Vite's dynamic `import()`; CSP allows `'self'`
  scripts) rather than raising the budget. If people report Apply
  refusals, have the read view say which action the prepared request
  needs.

## RP-146 — A claim reads every Secret's value, and the plugin's reads wait for its claim

- **Kind:** performance, availability. **Status:** Accepted, 2026-12-03
  (spec 029 T017).
- **What:** two fixes from T017's live check, each with a cost.
  - **Every Secret is masked.** A run reads with its claimant's roles,
    and an Owner's reach every Project. On kind, a run on a t014
    Incident read t029's payments-api log, and the t029 Secret's value
    came back unmasked: the mask held only the Incident's Projects'
    Secrets. Now each claim (and each chat turn) reads the value of
    every Secret through the Secrets capability. The cost grows with
    the number of Secrets: one OpenBao read each, at claim, held in
    the session's memory for its life.
  - **The plugin reads only through its run.** `serendip mcp
    --investigate` sent reads before a claim with the person's
    delegated token: unmasked, past the access level, and in no read
    log. On kind, a resumed `claude -p` session (a new MCP process,
    so no run token) read a Deployment's events that way. Now, before
    a claim and after its submit, only the reads that find a run
    (Incidents, investigations) go out; any other read answers "claim
    the investigation first". A session whose MCP server restarts
    mid-run can't read or submit any more: its run goes back to
    pending when the lease ends, and a new session claims it.
- **Why accepted:** an unmasked value or an ungated read is the failure
  the spec exists to prevent; the cost is a few milliseconds per Secret
  per claim on the platforms Serendip targets.
- **Revisit:** if claims slow down with many Secrets (hundreds), mask
  per Project as a read reaches it, or cache values between claims with
  a version check.

## RP-147 — The built-in runner corrects a refused report once, and cuts reads to the context window

- **Kind:** performance, quality. **Status:** Accepted, 2026-12-05
  (spec 029 T018).
- **What:** two changes to the built-in runner from T018's live runs on
  the L480, with Gemma 4 E4B (the package's model) on a LAN GPU.
  - **One correction turn.** Gemma often called `submit_report` with a
    field missing (`rootCauses` on a `rootCauseIdentified` result,
    `outcome` on a `noRootCauseIdentified` one). The server refused the
    report and, by the plan's "no second attempt", the run failed as
    `malformedReport`, even when its diagnosis was right (INC-1: 3 of
    4 cluster runs). Now a refusal goes back to the model once, on its
    `submit_report` call, with only `submit_report` offered (required);
    a second refusal, or an answer without a submit, fails as before.
    The cost is one more model request on a refused report: about the
    conversation's size again in prompt tokens (~10k on a 16k
    window), seconds on a GPU, minutes on a CPU. The schema also
    states the rules now (`allOf` if/then), which the model follows
    more often than the old "Only for …" descriptions.
  - **The context window.** The runner never read the connection's
    `contextTokens`: INC-2's run sent 18,619 tokens to a 16,384-token
    endpoint and failed as `runnerError`. Now the last answer's usage is
    the conversation's size, new tool results are estimated at 2 bytes
    a token and cut to the room left (an eighth of the window, at least
    1,024 tokens, kept for the answer), and once there's none the next
    call isn't made and the report (or chat answer) is asked for. The
    cost: on a small window the model sees less of a big log, and a
    run may end its reads early.
- **Why accepted:** a lost right diagnosis, or a run killed by its own
  reads, is worse than one extra request or a shorter read; both stay
  bounded (one correction, never a loop; criterion 10).
- **Revisit:** if a model fails the correction too in most runs,
  constrain the submit with the endpoint's grammar (`oneOf` branches,
  which llama.cpp enforces); if the 2-bytes-a-token estimate cuts
  reads far below the real room, estimate from the endpoint's
  tokenizer (`/tokenize`) instead.

## RP-148 — Spec 029 adds 1.4 MiB to `serendipd` idle with no runner

- **Kind:** performance. **Status:** Accepted, 2026-12-05 (the user,
  spec 029 T018): criterion 2's "unchanged within noise" is met with
  this 1.4 MiB accepted.
- **What:** on the L480, two pairs of 10-minute idle runs on the same
  store: `main` (318151c) 27.5 and 27.7 MiB median RSS, spec 029 29.3
  and 28.9. About 1.0 MiB is file-backed (the binary's code pages: 31.9
  vs 29.6 MB), about 0.5 MiB heap. Each build's own spread is ≤ 0.6 MiB,
  so the difference is real. With no connection the built-in runner
  starts no goroutine; the cost is the code and its package-level
  state (the catalogue's new operations, the embedded method and
  schema, the masking classes).
  `profiles/edge-1/bench/results/2026-12-04-spec029-ai/`.
- **Why accepted:** 1.4 MiB is 0.02% of the L480's
  memory and 5% of `serendipd`'s; removing it means splitting the AI
  code out of the binary, which the modular-monolith choice rules out
  until there's a real need.
- **Revisit:** if `serendipd`'s idle RSS passes 40 MiB, profile the
  heap at start (`GODEBUG=inittrace=1`) for package-level allocations.

## RP-149 — A wrong node link already in effect can only be fixed by re-entering the expense

- **Kind:** behaviour. **Status:** Decided, 2026-12-05 (spec 030 T006,
  from contract-guardian's review; the user's plan review: "history
  priced to node A stays A's, and nothing is reassigned").
- **What:** `resource.ValidateNodeLinks` treats a node-link period whose
  `from` is before now as history. An update keeps its node name, UID
  and `from`. Its `until` may change only while it's open or ends after
  today (UTC), and only to today or later. A period the update adds
  starts today or later. So a link entered with the wrong node, or added
  late to an unlinked asset, can't be corrected backwards. The fix is to
  delete the expense (through an Approval, audited) and enter it again
  with the right links. The expense's own amounts and dates stay
  editable; only node attribution is fixed.
- **Why decided:** a backdated link or end moves past hours between a
  node and shared infrastructure, silently changing reports and
  allocations already read. Deleting and re-entering leaves an audit
  trail of the correction.
- **Revisit:** if Owners hit this often, add an explicit "correct
  history" update that's audited as such (Azure has no analogue: its
  cost records are imported, not entered).

## RP-150 — A rolled-up day takes one attribution, its last hour's

- **Kind:** behaviour. **Status:** Accepted, 2026-12-05 (spec 030 T007,
  from contract-guardian's review).
- **What:** hourly cost rows older than 35 days roll up into daily rows
  (plan decision 8). A daily row reads the attribution snapshot valid in
  the day's last hour (`cost_holder`). If a Deployment's Component,
  Application, Environment or Project names changed during that day, the
  whole day shows the later names once rolled up. The amounts and the
  Deployment ID are unchanged; only the labels of that one day move. A
  Deployment can't move between Projects, so a scope filter isn't
  affected in practice.
- **Why accepted:** keeping each snapshot's part of the day would need
  daily rows per snapshot, for a rename that's rare and only relabels a
  day already over a month old.
- **Revisit:** if a Deployment can ever move between Applications or
  Projects, roll up per (day, snapshot) instead.

## RP-151 — The first currency can be set after expenses exist; deletes run outside the insights lock

- **Kind:** behaviour. **Status:** Decided, 2026-12-05 (spec 030 T008,
  from contract-guardian's review).
- **What:**
  - The currency lock (plan decision 11a, criterion 34) refuses
    *changing* or clearing a set currency while any Expense or Budget
    exists. While no currency is set (the default), an Owner can set one
    with expenses already entered, and their amounts are then read in
    it. Expense and Budget creation doesn't require a currency.
  - Expense and Budget deletes don't hold the `insightsWrites` lock: the
    approval reconciler executes them later. A delete racing a currency
    change can only make the check stricter (a 409 that a moment later
    would pass), and a delete can't create an overlapping bill.
- **Why decided:** amounts entered before a currency was named were
  entered in *some* currency; naming it converts nothing. Requiring a
  currency first would block entering expenses on a fresh install for no
  gain. Holding the lock across an asynchronous delete would couple the
  approval reconciler to an API lock.
- **Revisit:** if an install needs to correct a wrongly named first
  currency with expenses in place, or if currency conversion arrives
  (Serendip Cloud, spec PRD), require an explicit currency before the
  first Expense or Budget.

## RP-152 — Claim attribution by labels is unit-tested only; the sampler lists the whole cluster every 5 minutes

- **Kind:** behaviour and performance. **Status:** Accepted, 2026-12-05
  (spec 030 T009, from contract-guardian's review).
- **What:**
  - A volume claim is attributed to a Deployment by the platform's
    component and environment labels on the claim itself. No Component
    can declare a volume yet, so on the L480 every claim is in a
    platform namespace, and the Deployment path is covered by unit tests
    only (`verification.md`, T009). A claim in a data-plane namespace
    without those labels shows as **unattributed**, never guessed.
  - Serendip `Volume`s (spec 007) belong to no Deployment and live in
    `serendip-system`, so they count as **platform**. Plan decision 7's
    "a Volume that names its claim wins" waits for a Volume that can
    belong to a Deployment.
  - Each sample lists all nodes, pods, claims and volumes in one
    unpaginated call each. On the L480 (about 60 pods) that's small.
    Since T025 the lists come from the API server's watch cache
    (`resourceVersion=0`), not K3s's datastore (RP-165).
  - An object the sampler can't read (a malformed quantity, say) is
    skipped and logged with a count each tick, so its share goes
    unattributed or, for a node, uncounted. One odd pod doesn't stop all
    collection (T017).
- **Why accepted:** attribution is honest when it can't tell (it never
  guesses), and edge-1 to small-3 clusters hold hundreds of pods at
  most.
- **Update 2026-12-20 (spec 032 T019):** Components can declare volumes now,
  and their claims don't carry the platform's labels, so they'd have shown as
  unattributed. The sampler gives such a claim to the Deployment whose pods
  mount it. One that no app uses, or that two Deployments mount, stays
  unattributed. Unit tests only, not checked live.
- **Revisit:** at medium scale (thousands of pods), page the lists
  (`limit` and `continue`) or move to a watch.

## RP-153 — The platform namespaces are a fixed list in serendipd

- **Kind:** behaviour. **Status:** Accepted, 2026-12-05 (spec 030 T010,
  from contract-guardian's review).
- **What:**
  - The cost sampler counts pods and claims in `kube-system`, Serendip's
    own namespaces and every package's namespaces (installed or not) as
    `platform`. The list is `costPlatformNamespaces` in
    `cmd/serendipd/wiring.go`, built from the providers' exported
    constants. Plan decision 7 said "read from the ProviderInstances",
    but they don't record namespaces.
  - A package added later whose namespaces aren't added to the list
    shows its pods and claims as **unattributed**, never hidden.
  - A namespace a person creates with one of those names would count as
    platform.
- **Why accepted:** an uninstalled package's namespace holds nothing, so
  listing it costs nothing; the list sits next to the package catalogue,
  and unattributed is visible, not silent.
- **Revisit:** when packages come from outside the binary (a catalogue
  file or a registry), have each package declare its namespaces, and
  record them on its ProviderInstance.

## RP-154 — Measured use in the cost analysis is best effort

- **Kind:** behaviour. **Status:** Accepted, 2026-12-05 (spec 030 T011,
  from the contract-guardian and go-reviewer reviews).
- **What:**
  - **Pending hours are kept in memory.** A closed hour is read 2
    minutes after it ends. A failed read, a package not Ready yet, and an
    answer missing some Deployments are each tried once more an hour
    later. `serendipd` restarting in between forgets the hour, and its
    use stays "not measured". A Deployment whose pods weren't running
    has no series, so every hour with one costs a second read.
  - **Use per node is an estimate.** The metrics store reads each
    Deployment's use, not each node's. When a Deployment ran on two nodes
    in one hour, `CostStore.SetUsed` splits its use over its node rows by
    its requests there (evenly if it requested nothing). The sum per
    Deployment is exact; a per-node figure is not a measurement.
  - **A pod whose labels change within the hour fails the hour's read.**
    The CPU query joins each pod's `openchoreo.dev/component` and
    `…/environment` labels over the hour. Two label sets for one pod make
    the join refuse ("duplicate series"), so every workload in that hour
    is unmeasured. The platform sets these labels at a pod's creation
    and never changes them.
  - **CPU at a pod's start and end** is extrapolated by `increase()`, to
    within a scrape interval (1 minute).
- **Why accepted:** use is shown beside requests and never charged
  (spec 030), so a missing or approximate hour changes no money. Keeping
  the pending set in the store, or measuring per node, costs more than
  that is worth.
- **Revisit:**
  - if use is ever charged (spec 030 rules this out for v1);
  - if a per-node use view is added: measure it per node rather than
    split it;
  - if an unmeasured hour is seen after a routine restart.

## RP-155 — A delivery record's Application and Project are read just before its write

- **Kind:** behaviour. **Status:** Accepted, 2026-12-05 (spec 030 T013,
  from the contract-guardian and go-reviewer reviews).
- **What:** a person's Deployment write opens its delivery record in the
  write's transaction, but the record's Application and Project are read
  just before that transaction starts. The store has one connection, so
  a read through another store inside it would wait for it. If the
  Component's Application moves to another Project in that window, the
  record names the old one. Writes to Deployments hold the workload lock;
  Application moves don't.
- **Why accepted:** the window is a few milliseconds in one process, and
  a record keeps its attribution from when it was requested anyway
  (history isn't rewritten by a later move). The cost is one record
  filed under the Project the Application had just left.
- **Revisit:** if Application moves become common. **T019 must check
  this:** if the delivery routes decide who may read a record by its
  stored Project, a record filed under the old Project would be visible
  to that Project's readers. Then decide reads by the record's
  Deployment and Environment, or move a record's attribution with its
  Application.
- **Checked in T019 (2026-12-06):** the delivery routes never decide or
  filter by a record's stored Project. Both are decided at the
  Application (or the Project, whose Applications come from the graph as
  it stands), and records are read by `ApplicationID`. So a record
  follows its Application: a record filed under the old Project is seen
  by the new Project's readers, with the Application's other records,
  and not by the old Project's. The stored `ProjectID` is unused by
  reads.

## RP-156 — Delivery outcomes are read from reconciler passes, best effort

- **Kind:** behaviour and performance. **Status:** Accepted, 2026-12-05
  (spec 030 T014, from the contract-guardian and go-reviewer reviews).
- **What:**
  - The Deployment reconciler advances a delivery record after each
    pass. Every Deployment reads its own records on each pass, including
    settled ones at the 30 s resync. That's one indexed read of its few
    rows. Reading every record of the Component in the Environment runs
    only while a record is being classified, and only when nothing else
    says the Component ran there.
  - A failure is read only while the Deployment isn't Ready. If the
    platform reports Ready while the new ReplicaSet still crash-loops
    mid-rollout, the record has no `failedAt`. It ends Ready if the
    rollout settles, or past its deadline if it doesn't.
  - The provider reads a rollout's failure (three reads: the rendered
    release, the ReplicaSets and the pods) at most every 30 s per
    Deployment while the binding is unchanged. So `failedAt` can be up
    to about 30 s later than the pod first showed the reason.
  - A record's kind is classified once, at the first pass after its
    write that resolves its release. What ran before comes from the
    Deployment's earlier Ready records, and from its status when there
    are none (deploys from before spec 030). If the tracker fails on
    exactly that pass (a failed read or write), the next pass reads the
    status that pass already wrote, and a first deploy can be filed as a
    redeploy.
  - A record whose release never resolves (the Component can't be
    released) keeps an empty release and kind. It still gets its
    deadline or failure.
  - The tracker's failures are logged, never fail the reconcile, and
    every field is set once, so a later pass fills what's missing.
- **Why accepted:** a goroutine or a pod watch costs more on the lowest
  tier than reads every pass, and the deadline is minutes. A misfiled
  kind needs a store failure on one particular pass.
- **Revisit:** if `Of` shows in profiles with many Deployments (cache
  the newest record per Deployment), or if records show Ready
  rollouts that crash-looped (read failures while Ready as well).

## RP-157 — A deploy's commit time comes from matching its image to a build

- **Kind:** behaviour and performance. **Status:** Accepted, 2026-12-05
  (spec 030 T015, from the contract-guardian and go-reviewer reviews;
  it carries plan RP-C).
- **What:**
  - **The builds workflow changes once.** Adding the `committed` output
    changes the builds package's template fingerprint, so the first
    resync after the upgrade re-applies it. A build already running
    keeps the definition it started with. Builds made before the upgrade
    have no `committedAt`, so their deploys have no lead time.
  - **Matching by image:** a delivery record's build is the Component's
    successful build that pushed the release's image. One with a commit
    time is preferred, then the newest, then the highest ID. A Component
    whose builds push one tag for different commits (a reused tag) could
    match the wrong build. Serendip's own builds tag by commit.
  - **Two lookups at most:** the builds are listed on the pass that
    resolves the release and on the pass that sees it Ready. The sqlite
    store filters by owner after reading every Build. If neither pass
    has the image (the release doesn't say), or the build only succeeds
    after the deploy is Ready, the record keeps no build and no lead
    time.
- **Why accepted:** a label on the platform's releases would need a
  provider change, and would miss releases cut before T015. A build
  finishes before its image can be deployed, so both misses need an
  unusual order.
- **Revisit:** if records of built Components show no build on kind or
  the L480, or if listing builds shows in profiles (filter by owner in
  SQL).

## RP-158 — Earlier deploys rebuilt from the audit log know less than live ones

- **Kind:** behaviour. **Status:** Accepted, 2026-12-05 (spec 030 T016,
  from the contract-guardian and go-reviewer reviews).
- **What:** the one-time backfill writes `source = 'audit'` records with
  `requestedAt`, kind and the release asked for only.
  - "The latest" isn't known by name, so a rebuilt deploy of it is never
    a rollback. An audit row doesn't say a write was a promotion, so
    none is.
  - The Application and Project are read from the resources as they
    stand now. A Component or Environment deleted since gives "", so
    listings by Project miss those records.
  - Rows that can't be read are skipped. The count is in the startup log
    and the migration note, and the pass is still marked done.
  - It runs before the reconcilers start, once. On the kind store it
    took 13 ms for 836 rows. On a copy of the L480's store it took 7 ms
    for 596 rows (6 deploys).
  - It writes no audit rows of its own: the records are derived from the
    audit log, and are idempotent (IDs `audit-<id>`, a done mark). The
    collector's samples and the delivery tracker's updates aren't audited
    either: they're telemetry, not a person's mutation. The Deployment
    write a live record rides on is audited (T017's contract review).
- **Why accepted:** these records never count toward the metrics (spec
  item 8). They show that deploys happened, and the answer says from
  when the metrics are complete.
- **Revisit:** if the L480's store takes seconds, or if listings by
  Project are asked to show deploys of deleted Components (read the
  owner from the audit log's delete row).

## RP-159 — A deploy's failure and Ready must be the new rollout's, judged by the platform's rollout chain

- **Kind:** behaviour and performance. **Status:** Accepted, 2026-12-06
  (spec 030 T014's kind check, and the go-reviewer and contract-guardian
  reviews of its fixes).
- **What the kind check found:** right after a write, the platform still
  shows the previous rollout.
  - A pass 120 ms after a redeploy read the previous rollout's
    ImagePullBackOff pods, because the new ReplicaSet didn't exist yet.
    It marked the replacing good image failed.
  - A pass 0.3 s after a redeploy saw the binding Ready for its new
    generation from the workload's previous rollout. The new pod started
    14 s later. `readyAt` is set once, so the lead time would have been
    short by 14 s for good.
- **The fixes:**
  - Pods are read for a failure only once the platform's chain (below)
    has caught up with the write and the workload has observed its
    current spec, so the newest ReplicaSet is this rollout's. The
    platform's own DeployFailed always counts; it's already checked
    against the binding's generation.
  - A first version compared pod creation times with the write's time.
    It was dropped: on kind the node's clock ran 13 s ahead of
    `serendipd`'s (Docker Desktop's VM), so pods 13 s older than a write
    looked newer. Nothing now compares the cluster's clock with
    `serendipd`'s.
  - A Ready counts once the platform's chain has caught up
    (`RolloutPending`). It's checked until settled, once per binding (its
    release, UID and generation):
    - the binding synced its rendered release;
    - the rendered release names the binding's release, and was applied
      at its generation;
    - the workload rolled out as `kubectl rollout status` would say.
  - The failure cache isn't reused during a binding's first 30 s.
- **What's accepted:**
  - **A redeploy that doesn't change the pods** (only traits or
    routes) and lands on an old crash-looping pod is failed by those
    pods. They are its pods.
  - **A platform that can't be told by its shape** (no sync or applied
    condition, no workload, or two) has its pods never read for a
    failure: such a deploy runs to its deadline. Before this check its
    pods were read regardless.
  - **Until the chain catches up, no failure:** a failure is first seen
    a pass or two after the platform applies the write, a few seconds
    later than the pods show it.
  - **Times are `serendipd`'s:** `readyAt` and `failedAt` are the
    passes that saw them, on `serendipd`'s clock, not the cluster's.
  - **Can't tell, Ready stands:** for the Ready check, a missing
    condition (another platform version), zero or two workloads, or a
    workload that's gone leaves the platform's Ready as it was before
    this check, and the binding isn't read again. A read that fails
    also leaves Ready standing, and is tried again next pass.
  - **The platform's ordering:** the check assumes the platform updates
    the rendered release before marking the binding's release synced
    for the new generation. A change of release is also caught by the
    rendered release's release label. A change of overrides only
    (same release) relies on that ordering alone.
  - **Autoscaled workloads:** if something scales the workload while
    it rolls out, "every replica updated and available" can wait for
    the scaling. Serendip doesn't autoscale today.
  - **A stuck rollout while the platform says Ready** (Kubernetes'
    progress deadline exceeded) stays pending with no reason, and
    times out at its deadline. Its `status.release` doesn't move. The
    reconciler re-checks it early only for one resync interval (the
    engine's backoff), then at resync (T017's review).
  - **Cost:**
    - Up to two more reads a pass (the rendered release and the
      workload) while a Deployment is Ready and its binding isn't yet
      settled. After that they stop, until the next write or restart.
    - While not Ready, a pass reads the rendered release and the
      workload, then, once they've caught up, the ReplicaSets and the
      pods. Every pass in a binding's first 30 s reads afresh, and so
      does every pass while the platform hasn't caught up or a read
      failed. Only an answer read from a caught-up platform is reused
      for 30 s.
  - **The Deployment's status:** the same check gates what the
    reconciler records as running. `status.release`, and the history it
    offers for rollback, move only once the rollout is confirmed (seen
    on kind: a release whose image never pulled was recorded as having
    run, and offered for rollback). The Ready condition and the
    endpoints still follow the platform, as before, so for a pass or
    two Ready can be True while `status.release` is the previous
    release. A pending Ready requeues with the engine's backoff, then
    waits for the 30 s resync.
  - **Quota:** a ResourceQuota that blocks the pods is reported by the
    platform as degraded, so the deploy is failed, not slow.
- **Revisit:** if the platform gains a Ready that waits for its
  workload's rollout (drop the check), or if the chain's ordering
  assumption shows wrong.

## RP-160 — The cost query's approximations and its per-query pricing

- **Kind:** behaviour and performance. **Status:** Accepted, 2026-12-06
  (spec 030 T018).
- **What it does:** `core/cost/analysis.Analyze` prices every hour of
  the period for every known node at query time (electricity, node cost,
  shared lines), then allocates each node's observed cost over the
  scope's rows by the rates of that node and hour (or day): cost × weight
  ÷ the node's integrated capacity, per resource. Nothing priced is
  stored (plan decision 2).
- **What's accepted:**
  - **The current hour isn't shown.** A period ends at the start of the
    current hour, because an hour still being sampled would show its
    future part as unobserved. Answers lag by up to an hour.
  - **Rolled-up days are priced as a whole.** A day older than 35 days
    splits its node cost between observed and unobserved by the day's
    covered seconds, not hour by hour, so uneven coverage within one day
    moves at most a few millionths. A period starting or ending inside a
    rolled-up day is widened to the whole day.
  - **"Use above request" on a rolled-up day** compares use with the
    day's requests scaled by its measured hours, an estimate: a daily
    row doesn't keep which hours were measured.
  - **"No running node" is judged by the last sighting.** Hours after a
    node's last sample are linked hardware with no running node. While
    the cluster is unreachable, a live node's hours land there too, and
    move to "unobserved" once it's seen again. Hours before a node's
    first sighting count as unobserved.
  - **Rates below "/" use platform-wide node checkpoints.** A Project's
    answer reads every node's capacity and coverage as the rate
    denominators, and returns only the rates its own units were priced
    at, never the nodes (spec "Who sees what").
  - **Coverage is in wall-clock hours:** an hour counts by the share of
    its running nodes' time that was sampled, so the number of nodes
    isn't shown below "/". It's the platform's coverage at every scope
    (observed and priced hours, nobody's use), and a scope's daily points
    can include zero-amount days on which only a node was sampled.
  - **An Application's history follows its ID.** If an Application moved
    between Projects, `scope=Application/{id}` shows its rows from
    before the move too, to whoever may read it now.
- **Cost:** a query loops hours × (nodes + expenses): 13 months on two
  nodes with 20 expenses is about 9 500 × 22 steps, milliseconds. Revisit
  if many nodes or expenses make `GET /v1/costs` slow; the first lever is
  caching each hour's node costs per expenses-and-settings version.

## RP-161 — The delivery insights read every Incident, and a Project's tree, per request

- **Kind:** performance and behaviour. **Status:** Accepted, 2026-12-06
  (spec 030 T019).
- **What:**
  - **Incidents:** `GET /v1/insights/delivery` lists every stored
    Incident, keeps those the caller may read (one policy decision
    each), then those that name the Application (or one of its
    Components or Deployments) and the Environment, or no Environment.
    An Incident that names only the Project isn't counted for its
    Applications.
  - **The tree:** the Project's Environments and Applications, and each
    Application's Components, come from a walk of the ownership graph
    beneath them.
  - **Records:** read from a day before the period to now, so a deploy
    requested just before the period and Ready inside it counts, and a
    later deploy can show recovery. One Ready more than a day after its
    request, from before the period, isn't counted.
  - **`GET /v1/deliveries` doesn't page:** it reads at most 1 001
    records (the earliest first) and lists 1 000, marked `truncated`
    (T021). Its "complete from" note assumes the rebuilt records come
    before any live one, which holds while the backfill rebuilds only
    deploys from before tracking began (T016); when all those read are
    rebuilt, the note is left out. The insights answer reads an Application's records in one
    Environment with no bound: 13 months at 20 deploys a day is about
    7 900.
  - **Incidents are kept a year** (`reconcile.IncidentRetention`), so the
    full list is about what a long period reads anyway (T021).
- **Why accepted:** Incidents are tens to hundreds on the target
  installs, and a Project's tree is small. Milliseconds.
- **Revisit:** if the insights answer gets slow on a store with
  thousands of Incidents (filter by `openedAt` in SQL first), or if an
  Application's records outgrow one answer (page like the approvals).

## RP-162 — A cost answer is computed from the hourly rows on every request

- **Kind:** performance. **Status:** Accepted, 2026-12-06 (spec 030
  T021, go-reviewer).
- **What:** `GET /v1/costs` and `GET /v1/costs/nodes` run
  `analysis.Analyze` on each request: each hour of the period prices
  every node (electricity and hardware) against every expense, then the
  categories walk the hours and expenses again. A 400-day period is
  about 9 600 hours times nodes times expenses. `/v1/costs/nodes` pays
  the whole analysis to build its node view. Nothing is cached.
- **Why accepted:** the target installs have one to a few nodes and tens
  of expenses, and the rows older than 35 days are daily. Answers are
  read by people, not polled.
- **Revisit:** if a year's answer takes over a second on the L480: cache
  a closed period's result per scope and settings version, or price
  whole days once.

## RP-163 — The budget evaluator runs on the cost collector's goroutine

- **Kind:** performance. **Status:** Accepted, 2026-12-06 (spec 030
  T022, contract-guardian).
- **What:** at each hour close, every budget's scope gets two analyses:
  the month so far, and the 28-day lookback. Scopes are shared, so it's
  one pair at `/` and one per Project with a budget. They run after the
  sample, on the collector's goroutine, bounded at 2 minutes
  (`budgetEvalTimeout`). A slow pass can delay the next 5-minute sample.
  The cap on an interval (10 minutes) limits what a late sample loses.
  Budgets not reached in time wait for the next sample.
- **Why accepted:** plan decision 21 asks for no new loop. The target
  installs have a few budgets, and the lookback's older hours are daily
  rows past 35 days, so a pass is milliseconds on kind.
- **Revisit:** if a pass takes over 10 seconds on the L480. Then cache
  each scope's closed days between passes, or move the pass to its own
  goroutine.

## RP-164 — The console's JS budget goes from 160 to 176 KiB

- **Kind:** performance. **Status:** Decided, 2026-12-05 (the user,
  approving spec 030's plan, decision 22); applied in T023.
- **What:** spec 030's cost and insights screens need an estimated 12 to
  16 KiB gzipped, and 6.8 KiB of the 160 KiB budget was free (RP-145).
  `ui/scripts/check-size.mjs` now allows 176 KiB for the console's
  single bundle. Its charts are plain SVG from the design tokens; no
  chart library is added.
- **Why accepted:** the budget guards the first load on the 8 GB node's
  browser, which 16 KiB more gzipped JS doesn't change in practice.
  Splitting the bundle is the alternative, and it's more work than the
  screens justify now.
- **Revisit:** before the budget is raised again. Then move the screens
  people open rarely (costs, insights, the AI pages) into lazy chunks
  with Vite's dynamic `import()`; the CSP allows `'self'` scripts.
- **Done in spec 036 T013** (2026-12-13), as this revisit says, rather
  than raising the budget. T013's screens took the single bundle from
  172.0 to 179.2 KiB.
  - Costs, insights, the AI page, Nodes and Topology now load on
    demand (`ui/src/lib/lazy.ts`).
  - `check-size.mjs` holds the first load to 176 KiB: the module
    script and the chunks `index.html` preloads. It lists the other
    chunks and prints the total.
  - After the split, the first load is 162.0 KiB and all JS together is
    187.1 KiB. Splitting adds about 8 KiB in total, because each chunk
    carries its own imports.
  - **Keep in mind:** a lazy chunk isn't budgeted, so only screens
    people open rarely belong in one.

## RP-165 — A cost sample takes about 73 ms of CPU, over the 50 ms target

- **Kind:** performance. **Status:** Decided, 2026-12-06 (the user:
  accept now, **optimise later**).
- **What:** criterion 33 set each 5-minute cost sample at under 50 ms of
  CPU and 100 ms of wall time, with 50 Deployments. On the L480 (39
  real pods, plus 50 synthetic Deployments on 2 nodes, `cmd/bench-cost
  sample`), 12 ticks took **73 ms CPU median (85 max)** and 90 ms wall
  median (101 max). About 45 ms is reading the cluster (decoding a 370
  KB pod list, then each pod's spec and status a second time) and about
  25 ms the store (holder snapshots for every Deployment, then the
  write). With 50 real Deployments, about 50 more pods, the decode
  grows: about 100 ms by estimate, not measured.
- **Fixed on the way:** the wall time was 340–1,060 ms median, almost
  all of it K3s answering the lists through its SQLite datastore
  (6–850 ms per pod list). The sampler now lists from the API server's
  watch cache (`resourceVersion=0`): 5 ms per pod list. The cache may
  trail the datastore by a moment, which a 5-minute sample doesn't
  notice.
- **Why accepted:** 73 ms every 5 minutes is about 0.025% of one core,
  small beside `serendipd`'s idle CPU.
- **Later (the user asked to optimise it):**
  - decode pods once, into only the fields the sampler reads (node,
    phase, owner references, containers' requests), in place of
    `Object` and a second unmarshal;
  - resolve holder snapshots only for Deployments new since the last
    sample, plus a full refresh once an hour (renames);
  - re-run `cmd/bench-cost sample` on the L480 against the 50 ms
    target.

## RP-166 — `serendipd` idles 4.9 MiB higher with spec 030

- **Kind:** performance. **Status:** Decided, 2026-12-06 (the user:
  accept now, **optimise later**).
- **What:** criterion 33 asked for idle memory with collection on
  within noise of `main`, or measured and accepted (spec 029's +1.4 MiB
  the yardstick). On the L480, each build started by hand on its own
  copy of the store, idle 10 minutes, then 20 samples 15 s apart, twice
  each (`profiles/edge-1/bench/results/2026-12-06-spec030-cost/`):
  - `main` (`4c40516`): RSS median 30.6 and 30.8 MiB (anonymous
    11.1–11.6, file-backed 19.4);
  - spec 030: 35.5 and 35.8 MiB (anonymous 14.5–14.6, file-backed
    20.8–21.2).

  That's **+4.9 MiB (16%)**, outside the noise (each build's spread is
  under 1 MiB): about 1.6 MiB the larger binary's code (33.8 MB against
  31.9 MB) and about 3.3 MiB heap. CPU is within noise: 0.65–0.68% of a
  core for `main`, 0.72–0.73% for spec 030.
- **Why accepted:** about 0.06% of the L480's 7.7 GiB, for cost and
  delivery insights.
- **Later (the user asked to optimise it), with RP-165:**
  - profile the heap of an idle spec-030 `serendipd` (the collector's
    last sample and snapshots, CostUse's queue, the budget and delivery
    state, package-level tables) and cut what's easy;
  - re-run the idle comparison on the L480.

## RP-167 — Nodes have no host firewall: the router is the only layer for IPv6

- **Kind:** security. **Status:** Open (2026-12-06, the user: log it,
  fix later). Found while setting up remote access to the L480.
- **What:** the L480 runs with ufw inactive (`ufw status`: inactive), and
  Serendip's node setup configures no host firewall. SSH (22), the
  Kubernetes API (6443), the kubelet (10250) and Cilium's ports (4240,
  4244, 9963–9965) listen on every interface, IPv6 included. The node
  has a public IPv6 address from the ISP, and IPv6 has no NAT, so the
  only thing between those ports and the internet is the home router's
  firewall (SLT ZTE F670L, "Medium", locked by the ISP; how Medium
  treats inbound IPv6 isn't documented).
- **Why it isn't worse:** SSH is key only since 2026-12-06
  (`/etc/ssh/sshd_config.d/10-no-passwords.conf`); the API server and
  kubelet need client certificates and refuse anonymous requests; no
  router port is forwarded; remote access is over Tailscale.
- **Why not fixed at once:** a blanket `ufw default deny incoming` can
  break K3s and Cilium (the node's own API, kubelet, health and tunnel
  ports, and the pod and service ranges need allowing). It was found
  mid-T025, while criterion 11 needed untouched hours.
- **Fix (later, as Serendip work):** a node firewall that
  `serendip-agent` sets up at install and join: SSH only from the LAN
  and the tailnet (or the operator's chosen ranges), the cluster ports
  only from the LAN and the cluster's own ranges, everything else
  denied on IPv4 and IPv6. Fits spec 031 (multi-node) or 033 (zero-touch
  install). Check it on the L480 with the cluster healthy before and
  after.

## RP-168 — A deploy's Ready is up to about 30 s late, and only listed pod reasons read as failed

- **Kind:** behaviour. **Status:** Accepted, 2026-12-06 (spec 030 plan,
  proposed as RP-B and RP-E; numbered in T026).
- **What:**
  - `readyAt` is set on the Deployment reconciler's pass that first sees
    the rollout Ready, not by a watch, so it can trail the real moment by
    up to the 30 s resync. Lead times are minutes to days, so it's
    noise; a recovery under a minute is overstated by up to that much.
  - A rollout reads as `failed` only for the reasons the provider lists
    (`ImagePullBackOff`, `ErrImagePull`, `CreateContainerConfigError`,
    `Unschedulable`, `CrashLoopBackOff`, `OOMKilled`;
    `providers/application/openchoreo/rollout.go`). Any other failure
    reads as progressing until the deploy deadline (15 minutes by
    default), then `timedOut`: honest, but later than it could be.
- **Why accepted:** a watch or a goroutine per rollout costs more on the
  lowest tier than reads on passes that already run (RP-156), and a
  guessed failure would be worse than a late one.
- **Revisit:** if records show `timedOut` rollouts whose pods had a clear
  reason (add it to the list), or if sub-minute recoveries matter to
  someone.

## RP-169 — Hardware linked to a node that is gone keeps accruing until the link ends

- **Kind:** behaviour. **Status:** Decided, 2026-12-05 (spec 030 spec
  Draft 2.2, proposed as RP-G; numbered in T026).
- **What:** an asset or other expense linked to a node keeps costing
  after the node stops being seen. Its hours are reported as "hardware
  with no running node" at `/` (RP-160 says how "no running node" is
  judged) until an Owner ends the link (`until`) or the asset's
  disposal date, or relinks it to another node.
- **Why decided:** the money is spent whether the node runs or not.
  Hiding it would understate the platform's cost; spreading it over the
  remaining nodes would be a guess. It's here so the line isn't
  mistaken for a bug.
- **Revisit:** if Owners forget links often enough that a console hint
  ("this node hasn't been seen for N days") is worth adding.

## RP-171 — The primary is a single point of management

- **Kind:** availability. **Status:** Accepted, 2026-12-07 (spec 031
  plan, Out 2 and 3; written in T025).
- **What:** `serendipd`, its SQLite store and the platform services
  (identity, secrets, observability, OpenChoreo's control plane) run once,
  on the primary. With it down, workloads on other nodes keep running and
  a three-member Kubernetes control plane keeps answering, but nothing
  can be managed: no console, API, CLI or MCP, no joins, drains or
  removals, no alerts. Agents keep retrying and catch up when it's back.
  Replacing a dead primary isn't built.
- **Why accepted:** the modular monolith (one process, one store) is a
  standing decision, and platform-service HA needs storage that can move
  with them (spec 032 first). Availability says so per layer, and no
  Environment reports `ha` (`operations.md`, "Losing the primary").
- **Revisit:** after v1, with replicated storage: platform-service HA,
  then a standby `serendipd` or a tested move of the store to a new
  machine.

## RP-172 — The HA plan passes through two control-plane members

- **Kind:** availability. **Status:** Accepted, 2026-12-07 (spec 031
  plan; detail in RP-186 since T020).
- **What:** between the HA plan's step 5 (the 3rd machine joins as a
  member) and the end of step 6 (the 2nd is promoted), the cluster has
  two members and stops if either is lost. The same window opens in a
  demotion (RP-187).
- **Why accepted:** it lasts the minutes a reinstall takes (23 s to join
  in T001), and it's stated as the plan's risk before approval. Every
  other order passes through two members too.
- **Revisit:** on the live runs (T026, T028), with the window measured.

## RP-173 — Embedded etcd costs more than SQLite on the primary

- **Kind:** performance. **Status:** Accepted, 2026-12-12 (spec 031
  plan; measured in T027).
- **What:** the HA plan converts the primary's datastore to embedded
  etcd, which K3s runs inside its server: more memory and more disk
  writes than SQLite, on every member. A cluster that went to etcd
  stays there, also at one member (Out 8).
- **Measured (T027, the L480;
  `profiles/small-3/bench/results/2026-12-12-l480/`):** `k3s-server`
  RSS 1.06–1.15 GiB on SQLite alone (minutes after a restart), 1.44 GiB
  on SQLite with a worker, 1.84 GiB on etcd with three members, 1.33
  GiB on a one-member etcd after the others left (an hour after boot);
  ~26–30% of a core idle on etcd. The other members ran K3s in 0.75–0.95
  GiB. Uptimes differ between readings (K3s grows with uptime: 1.7 GiB
  after 12 days on SQLite), so etcd on one machine costs a few hundred
  MiB at most; three members cost the primary about +0.4–0.7 GiB.
  T001 on e2-medium saw no clear difference.
- **Why accepted:** the L480 (7.5 GiB) stayed near 3 GiB used in every
  stage; HA needs etcd, and a one-machine install never pays it (only
  the HA plan converts).
- **Revisit:** if the `small-3` minimum (4 GB for a control-plane
  member) proves too small, or with a 16 GB L480 after v1 GA's full
  test pass.

## RP-174 — Promotion reinstalls the 2nd node's cluster software

- **Kind:** availability. **Status:** Accepted, 2026-12-07 (spec 031
  plan, Amendment 1; detail in RP-186).
- **What:** K3s documents no in-place change from worker to server, so
  the HA plan's promotion drains the worker, uninstalls it, deletes its
  node record and joins it as a member. Its pods move; a pod with a
  local volume on it would lose its data, so such a Node blocks the plan
  (nothing acknowledges volumes in a plan step).
- **Why accepted:** the reinstall joined in 23 s with no `node-passwd`
  conflict in T001; in place isn't supported upstream.
- **Revisit:** if K3s documents an in-place promotion.

## RP-175 — The agent runs as root and does what the control plane hands it

- **Kind:** security. **Status:** Accepted, 2026-12-07 (spec 031 plan;
  `agent/CLAUDE.md`).
- **What:** `serendip-agent.service` runs as root on every node, and
  installs, converts, restarts and uninstalls K3s when an operation
  says so. Whoever controls `serendipd` (or its store) can have every
  node's agent do any of those things.
- **Bounded by:** a fixed set of typed operations (`run.Ops`), never a
  shell or a free-form command; each from an executed Approval or an
  approved plan step; a per-node credential, revocable, that reads only
  its own Node's operations; the agent refuses `leave` on the machine
  running `serendipd` and a server join with an empty token.
- **Revisit:** signed operations if the agent ever takes work from more
  than one control plane. (Spec 034's TLS on the channel, the other
  trigger, is done: below.)
- **Spec 034 T013 (2026-12-25):** an agent that joins now trusts only the
  internal CA for the channel and checks the channel's address in its
  certificate, so a machine on the path can't hand it an operation. Agents
  joined before keep plain HTTP until T014 moves them.
- **Spec 034 T014 to T020 (2026-12-26):** joined agents move to TLS with
  their credential (RP-305), and once every Node has, plain HTTP is
  refused. Live: the L480's agent moved (T019), and on Google Cloud an
  impostor channel was refused before the code was sent (T020). What's left
  is this entry's own risk: root on every node, bounded by typed
  operations. Whoever controls `serendipd`, its store, or the internal CA's
  key (RP-208) can still direct the agents.

## RP-176 — Heartbeats and the Node reconciler's reads cost CPU per node

- **Kind:** performance. **Status:** Accepted, 2026-12-12 (spec 031
  plan; measured in T027).
- **What:** each agent sends a heartbeat every 30 s and polls every 10
  to 30 s; the Node reconciler re-reads the cluster's nodes every 30 s
  per joined Node; the plan runner polls every 5 s while a plan runs.
  Stored heartbeats are thinned (RP-178).
- **Measured (T027, the L480;
  `profiles/small-3/bench/results/2026-12-12-l480/`):** the agent idles
  at 11–14 MiB RSS on each machine and ~0.07% of a core (criterion 27:
  under 50 MB). `serendipd` read 38.7–43 MiB with one node and 43.4 MiB
  with three, 0.6% of a core against 1.0%: about +0.4% of a core and a
  few MiB for two more nodes.
- **Why accepted:** small against the 41 MB `serendipd` and K3s's
  quarter of a core.
- **Revisit:** with more than a handful of nodes (a pool of workers,
  the Node pools spec), measure the reconciler's reads again.

## RP-177 — NodeOperations and revoked node credentials are kept for ever

- **Kind:** performance. **Status:** Accepted, 2026-12-07 (spec 031 T007).
- **What:** every NodeOperation stays in the store, and a revoked node
  credential keeps its row (hash, node, issued, revoked). Neither has a
  retention pass yet.
- **Why accepted:** a small-3 cluster makes a handful of operations per
  join, plan step or removal: tens a year, not thousands. The agent's poll
  reads a node's Pending operations through
  `idx_node_operations_node_phase` (migration 0014; the test pins the
  plan), so the count doesn't slow the 30 s poll. Revoked rows are what an
  audit asks about ("which credential did this node hold, and when was it
  revoked?").
- **Revisit:** when a node's operations reach the hundreds (a busy
  multi-node install, or automation that re-adopts often), add a retention
  pass like the incidents' (spec 028), deleting finished operations past a
  window through an Approval.

## RP-178 — A Node's stored lastHeartbeat may lag its agent by up to 5 minutes

- **Kind:** performance. **Status:** Accepted, 2026-12-07 (spec 031 T010).
- **What:** the agent sends a heartbeat every 30 s. The agent channel
  keeps every one in memory (`reconcile.NodeHeartbeats`) but writes the
  Node only when what the agent reports changed (its version, its
  datastore peers, a report), or once `lastHeartbeat` is 5 minutes old
  (`HeartbeatPersistEvery`). So the stored `lastHeartbeat` can be up to
  5 minutes behind; the in-memory time is exact but is lost on restart.
- **Why accepted:** every store write is also an audit row with the
  Node's full before and after. Writing each heartbeat would add about
  2,880 audit rows a day per node (tens of MB a day on three nodes) that
  say nothing. The Node reconciler (T018) reads the later of the two
  times, so health uses the exact one while serendipd runs.
- **Cost:** right after a restart, the reconciler only has the stored
  time until each agent's next heartbeat (≤ 30 s). T018 gives a fresh
  process a grace period before calling a Node unhealthy, so a restart
  doesn't raise a false `NodeUnhealthy`.
- **Revisit:** if the audit log grows retention (the rows would be cheap
  to drop), or if a reader other than the reconciler needs an exact
  stored time.

## RP-170 — The agent channel was plain HTTP on the LAN until spec 034

- **Kind:** security. **Status:** Closed, 2026-12-26 (spec 034 T013 and
  T014, live in T019 and T020); accepted 2026-12-07 (spec 031 plan; the
  listener since T010).
- **What:** `SERENDIP_AGENT_ADDR` serves the install script, the agent's
  binaries, invitation redemption and the node routes without TLS. A
  machine on the same LAN could read an invitation code, a node
  credential or a join token in transit, or tamper with a download.
- **Mitigated by:** single-use invitations that expire (1 h by default);
  one revocable credential per node, resolved on every request; join
  tokens held only in memory for 30 minutes and handed over once; a
  worker never gets the control-plane token; the channel is off unless
  set, and the console stays on 127.0.0.1.
- **Also (T012):** the printed command (`curl … | sudo sh -s -- <code>`)
  pipes the script to root and leaves the code in the new machine's
  shell history and process list, as Azure Arc's onboarding script
  does. The code is single-use and expires, so a copy found later is
  refused.
- **Also (T016):** the install script carries each binary's SHA-256, but
  it comes over the same plain HTTP as the binary, so the check catches
  a corrupt or swapped file on the server's side, not a machine on the
  path that rewrites both. The script names the address the machine
  used (its `Host`) only when the channel listens on every address,
  checked against a strict pattern before it goes into the script.
  `sudo` also logs the command line, code included, to the auth log;
  single-use and expiring, it's refused there as in shell history.
- **Revisit:** spec 034 (HTTPS), which puts the channel behind TLS.
- **Spec 034 T013 (2026-12-25), partly closed:** the channel is TLS, its
  certificate from the internal CA naming `SERENDIP_AGENT_ADDR`'s host (so
  that address must name one; every address is refused at startup). The
  install script, the binaries, redemption and its status are served over
  TLS only: over plain HTTP they're a 403 read unseen, so a code an older
  agent sends in the clear is refused, not spent, and expires within its
  hour. Plain HTTP stays only for joined agents' own node routes with their
  credential, on the same port (the first byte tells TLS apart), until T014
  moves them and closes it (RP-305). Each new connection waits up to 10 s
  for its first byte on its own goroutine, unbounded in number, as
  `http.Server`'s own connections are; the port is on the LAN.
- **Spec 034 T014 (2026-12-25), closed once every agent moves:** a joined
  agent built since spec 034 asks for the CA with its credential and moves
  to TLS, keeping its credential; each Node records its first TLS use
  (`status.agentTlsSince`), and once every Node with a live credential has,
  plain HTTP is refused for good, audited and logged. An agent older than
  spec 034 keeps it open until its binary is replaced (RP-305).
- **Closed (spec 034, 2026-12-26):** seen live. On the L480 an agent that
  joined over plain HTTP moved to TLS with its credential and plain HTTP
  closed (criterion 10, T019). On Google Cloud a machine joined with the
  printed command, and an impostor with a look-alike certificate was
  refused by the command's key pin, the script's CA and the agent's CA
  before anything was sent, its invitation left unspent (criterion 9,
  T020). Nothing in this entry crosses the network in clear any more; what
  stays is RP-305's (a move by trust on first use, and plain HTTP kept open
  by an agent never updated) and RP-304's (the pinned command).

## RP-179 — The agent channel's redemption: what it reveals and keeps

- **Kind:** security / performance. **Status:** Closed, 2026-12-26 (spec
  034 T013: the revisit it named); accepted 2026-12-07 (spec 031 T010,
  go-review findings 1, 5, 14).
- **What:** three things, accepted together.
  - `POST /agent/join/status` tells anyone who holds a code's SHA-256
    whether it's active, used, expired, revoked or unknown (criterion 2:
    the machine learns why its code was refused without resending it).
    Knowing the hash isn't knowing the code, and the answer is
    rate-limited with redemption (10 a minute per address).
  - Every refused redemption, an unknown code included, is an audit row
    (criterion 2 asks for the attempt). An address can add at most 10
    a minute.
  - A join token leaves memory in the joining Node's claim answer. If that
    answer is lost on the wire, the operation is Claimed and the token
    gone: the agent (T013) finds a Claimed join operation without its
    token, reports it Failed, and the join step (T019) asks for a new
    token. Nothing joins with a half-received token.
- **Revisit:** if audit rows from refused codes ever show up in numbers
  (a noisy or hostile LAN), sample them per address; with spec 034's TLS.
- **Spec 034 T013 (2026-12-25):** redemption, its status and the claim's
  join token now cross the network inside TLS only (the claim once an agent
  has moved, T014); what the status answer reveals is unchanged.
- **Closed (spec 034, 2026-12-26):** what's left is the design criterion 2
  asked for: the status answer to a code's hash, and refused codes audited
  at most 10 a minute per address. Neither can be read off the wire now. If
  refused codes ever show up in numbers, sample them per address then; a
  new entry would track it.

## RP-180 — The resident agent: when it stops, and what a stop does to an operation

- **Kind:** availability / safety. **Status:** Accepted, 2026-12-08
  (spec 031 T013, go-review findings 3, 4, 6, 8).
- **What:**
  - Three 401s in a row (any call: heartbeat, listing, claim, progress,
    result) stop `serendip-agent run` with exit status 3, which the unit
    doesn't restart (T016). A success resets the count. A revoked
    credential answers 401 to everything, so it stops within about 30 s;
    a proxy or a passing fault would need three refusals in a row to
    strand a node, and the node is then brought back by hand
    (`systemctl start serendip-agent`), or by a new join if it was
    really revoked.
  - A stop (SIGTERM) gives a running operation 60 s to finish and
    report, so a host change isn't cut half way; the unit's
    `TimeoutStopSec` must exceed it (T016). Past the grace the operation
    is cancelled, stays Claimed, and the next start verifies it (never
    re-runs it). A revoked credential cancels it at once.
  - A result the server doesn't take is retried for 10 minutes, during
    which the agent claims nothing new (heartbeats go on); then it's left
    Claimed for the next start's verification or T018's timeout.
  - Secrets are blanked in progress, results and errors by their literal
    value only (eight characters or more); an operation that sends an
    encoded form must mark that form too (`Session.Secret`).
- **Revisit:** if a real node is ever stranded by a 401 that wasn't a
  revocation; if an operation's honest runtime nears 60 s at stop time.

## RP-181 — The agent's host operations: what they trust, and what they leave

- **Kind:** security / correctness / safety. **Status:** Accepted,
  2026-12-08 (spec 031 T014, go-review findings 2, 5, 7, 9).
- **What:**
  - **The worker's join token stays on its disk.** K3s's installer
    writes `K3S_TOKEN` to `/etc/systemd/system/k3s-agent.service.env`
    (root-only). It's the 30-minute bootstrap token, never the server
    token (criterion 6 checks the server's token files are absent). A
    token whose `issueJoinToken` outcome was lost (a crash) can't be
    handed over again; it isn't revoked, it expires in 30 minutes.
  - **Settings are read, not run.** `adopt` reads the K3s unit's
    `ExecStart` and `config.yaml{,.d/*.yaml}` through an allowlist (U5
    plus `flannel-backend`, `secrets-encryption`, the CNI). The merge
    follows K3s's documented config rule (a later source replaces; `+`
    appends); that the command line replaces a config list rather than
    adding to it is inferred, not checked live. A systemd drop-in that
    replaces `ExecStart` makes `adopt` fail rather than report partial
    settings. The YAML reader takes only what K3s's config uses.
  - **The primary is guarded twice.** `leave` refuses when a local
    `serendipd` answers `127.0.0.1:8088/healthz` or its unit file
    exists. A control plane installed some other way, not answering, on
    another port, could be uninstalled under; the server refuses removing
    the primary first (T011's `CheckRemove`).
  - **Cilium's leftovers:** `leave` deletes its CNI files, links and
    iptables chains (an `iptables-restore --noflush` delta: other tools'
    rules stay). Its cgroup mount and pinned BPF maps stay until a reboot,
    reported in the result's `leftovers`; the agent doesn't reboot.
  - A worker's Ready is read through its kubelet's own credentials,
    which reach the cluster it joined (checked against `K3S_URL`);
    `serendipd` confirms the Node from the cluster's side too (T018/T019,
    Amendment 1).
- **Revisit:** on the live runs (T027/T028): the CLI-versus-config
  list merge, and whether a worker restarts cleanly after its bootstrap
  token expires; if `serendipd` ever runs anywhere but its unit.

## RP-182 — The agent's server join and datastore conversion

- **Kind:** security / correctness / safety. **Status:** Accepted,
  2026-12-08 (spec 031 T015).
- **What:**
  - **The server token rests where K3s puts it.** A new control-plane
    member keeps the server token in `server/token` and the installer's
    `k3s.service.env` (root-only), as every K3s server does. The agent
    reads it on the primary only for an approved plan step
    (`readServerToken`), hands it over once in memory, and marks its
    forms (`K10…::server:<secret>`, `server:<secret>`, the secret) as
    secrets. A hand-over lost to a crash isn't repeated; the step asks
    again.
  - **The join's own check is from this machine's side.** Joined to the
    asked `K3S_URL`; the replicated datastore and no `state.db` (T001: an
    empty token starts a one-node SQLite cluster that looks healthy); the
    settings equal the cluster's; etcd's local metrics show a leader and
    at least one other active peer; the Node Ready. The cluster's side
    (the Node's etcd annotations, the other members' peer counts) is
    `serendipd`'s to check (T019, Amendment 1). The CNI setting isn't a
    flag: the new member runs the cluster's HelmChart, so `cni` isn't
    compared on it.
  - **The backup is a file copy with K3s stopped** (15 s on T001's VMs;
    pods keep serving, U9). It holds SQLite's files and a manifest
    (sizes, SHA-256, the operation and plan) written last; a crash
    between the stop and the start leaves K3s stopped until the agent's
    verification starts it, and an agent stopping mid-copy starts it
    before it exits. The backup refuses to stop K3s without the
    database's size plus 256 MiB free; a directory left without a
    manifest is removed by the next backup. Backups are never pruned
    (one per HA plan; the size of the datastore each). Writes between
    the backup (plan step 2) and the conversion (step 3) aren't in it:
    it's a safety copy of the moment before, not of the last second.
  - **The conversion is guarded, not reversible.** It runs only as a plan
    step, with a complete backup from the same plan, under
    `/var/lib/serendip-agent/backups/`, sizes checked; it writes
    `config.yaml.d/50-serendip-cluster-init.yaml` and restarts. A
    conversion that doesn't check out is left as it is, with the
    backup's path in the error (plan decision 11); restoring is by hand
    (`operations.md`, T026).
  - **A restart is never verified done.** After the agent restarts, K3s
    running can't tell whether `restartCluster` ran; it's reported not
    done and the step asks again (a restart is safe to repeat).
  - **Membership from metrics is coarse.** `etcd_network_active_peers`
    counts this member's live connections to others; `has_leader` says a
    leader is known. Neither proves a write quorum; the sample in
    `agent/ops/testdata/etcd-metrics.txt` is rebuilt from etcd's series
    names, since T001 didn't keep the page.
- **Revisit:** on the live runs (T027/T028): the metrics page's exact
  form, the stop-copy-start time on the L480, and whether a backup
  needs pruning once plans repeat.

## RP-183 — The Compute provider's drain and cluster reads

- **Kind:** correctness / performance. **Status:** Accepted,
  2026-12-08 (spec 031 T017).
- **What:**
  - **One pass, not a loop.** `Evict` asks each pod once; the pods whose
    disruption budget answers 429 are asked again together, up to 3
    rounds 5 s apart, so a pass waits 10 s at most however many are
    blocked. A pod asked to leave is still reported (`Terminating`)
    until it's gone: a drain is done only when a pass finds nothing.
    The 10-minute bound of plan decision 12 is the caller's (T021).
  - **Acknowledgements name the volume.** A remove's
    `acknowledgeVolumes` names PersistentVolumes (unique in the
    cluster), not claims, which repeat across namespaces (the contract
    review's finding: a claim name would have let a drain take a
    same-named claim's pod in another namespace).
  - **What's left on a drain:** DaemonSet pods, static pods and finished
    pods, as `kubectl drain` does. A pod with no controller stays
    (`Unmanaged`), as `kubectl drain` refuses it without `--force`:
    evicting it would lose it, so a person moves or deletes it. emptyDir
    data goes without a flag (it's scratch by definition), unlike
    `kubectl drain`'s `--delete-emptydir-data`.
  - **Local means pinned by hostname.** A bound volume is local when
    every required affinity term pins it, by `kubernetes.io/hostname`,
    to this machine only (local-path's shape). A volume pinned by
    another label or `matchFields`, or replicated (spec 032), isn't
    reported. Generic ephemeral volumes are matched by their claim's
    name (`<pod>-<volume>`).
  - **Cluster-wide lists.** `PlatformWorkloads` lists every Running pod,
    and `ManagedObjects` seven kinds cluster-wide, then filters: a few
    reads instead of one per namespace, but each answer grows with the
    cluster. ConfigMaps and Secrets aren't in the snapshot (Secrets
    would bring their values into memory).
  - **Availability is per workload, from ready pods.** A package's
    Deployments and StatefulSets are reported one by one, so a package
    with two single-replica workloads on two machines isn't read as
    tolerating a loss; a pod that isn't Ready counts for nothing; a pod
    whose ReplicaSet isn't `<deployment>-<pod-template-hash>` isn't
    guessed into a Deployment. DaemonSets are left out (one per machine
    by design). A namespace two packages share (`serendip-system`:
    secrets and storage) gives its workloads both.
  - **The snapshot's reach is a label.** A Component's objects outside
    the platform namespaces count when they carry the platform's
    component label (`openchoreo.ManagedLabel`); whether its claims and
    namespaces carry it is checked on kind in T020.
- **Revisit:** T027's measurements (reads per minute, `serendipd` idle
  with 3 nodes); T020's label check; T021's drain on the live runs (how
  long budgets hold a pass).

## RP-184 — Node health: timeouts, events and reads

- **Kind:** correctness / performance. **Status:** Accepted,
  2026-12-08 (spec 031 T018).
- **What:**
  - **Timings.** A Node is unhealthy once its agent has sent no
    heartbeat for 90 s (`NodeHeartbeatTimeout`), or at once when the
    cluster reports it not Ready or doesn't list it. A fresh `serendipd`
    gives every agent 90 s (`NodeStartGrace`) before it judges the
    heartbeat on the stored time alone (RP-178); the cluster's NotReady
    still counts during the grace.
  - **Stuck operations.** A `Claimed` operation fails after 10 minutes
    with neither progress nor a heartbeat (`ClaimedOperationTimeout`),
    or 1 hour without progress while the agent still calls in
    (`ClaimedOperationLimit`). A step that is slow but silent for an
    hour would be failed while it still runs; the agent's steps report
    progress well within that. The Node's phase is left to the join and
    removal flows (T019, T021).
  - **Events are log lines.** `NodeUnhealthy` and `NodeRecovered` are
    logged by `serendipd` once per change of the `Healthy` condition.
    The condition's transition, written as the engine's identity, is
    the audited record. There is no activity feed to publish to (the
    console shows the conditions, T023), and the event bus carries
    resource changes only. While the cluster can't be read, a Node
    already unhealthy stays so (not Unknown), so its recovery is still
    reported once.
  - **Cordon before the record.** The cordon is set in the cluster, then
    recorded in the `Schedulable` condition. If that write fails, the
    cluster has changed with no record until the next pass (at most
    30 s; the next pass finds the flag set and writes the condition).
  - **Settings drift** compares the cluster version with the primary's,
    and a control-plane member's settings with the primary's, as each
    one's latest `adopt` reported them. A member joined through
    `joinServer` reports no settings until it is adopted, so for it only
    the version is compared. A drift is reported, never fixed.
  - **Reads per pass.** Each Node's pass, every 30 s, lists the
    cluster's machines, lists the Node store (to find the primary), and
    reads the Node's operations twice by index. On N nodes that is N
    cluster lists and N store lists every 30 s, each growing with N:
    fine at small-3, not at dozens of nodes.
- **Revisit:** T024/T027's measurements (reads per minute and idle cost
  on 3 nodes); one cluster read per resync instead of per Node if they
  show the cost; a per-type deadline if an operation turns out slower;
  an activity feed if the console gets one.

## RP-185 — Joining: who asks, lost tokens, timings and the kernel rule

- **Kind:** correctness / security / performance. **Status:** Accepted,
  2026-12-09 (spec 031 T019).
- **What:**
  - **The server asks on the machine's behalf.** The plan has the
    node's agent ask for its join. The Node reconciler asks instead, once
    the machine's compatibility is known and nothing blocks it: a
    Pending join Approval requested by `system:reconciler` (no
    principal, as its audit row says), its `requestDecision` naming the
    machine. No policy check ran (`approvals.md`, "Filed by the
    server"). It always waits for
    a person (spec decision 2); an incompatible machine is offered none
    (criterion 3). One approval per request: if a person asks for
    another (another role) and it executes, the machine's own one stays
    Pending until its 24 h expiry, and fails as stale if approved.
  - **A control-plane member joins only through a plan.** A plain join
    approval gives a worker, or an adopted machine the role it already
    has (`CheckJoin`, at request and at execution). An HA
    recommendation offers "worker only" as the join approval; the plan
    is T020's.
  - **Lost join tokens.** A join token lives only in `serendipd`'s
    memory (plan decision 7). A restart, or its 30 min TTL, loses it
    while `joinWorker` waits for its claim. The reconciler asks the
    primary again once a token made over a minute ago is no longer held
    (`TokenHeld`), at most 3 times per join, then fails the join. Each
    ask leaves an unused bootstrap token on the cluster until its own
    TTL ends.
  - **Verified from the cluster.** A join ends `Joined` only when the
    cluster lists the machine Ready, in the role asked and (for a
    worker) the primary's version. A machine that doesn't show up so
    within 10 min of its operation's success (`JoinVerifyTimeout`) fails
    the join. A failed join is left `Failed`; nothing is undone (a
    person checks the machine, removes the Node and invites it again).
  - **Polling while joining.** A Node in `Requested`-with-work or
    `Joining` is looked at every 5 s (`joinRecheck`): an operation's
    progress doesn't bring its Node back. One Node read, its operations
    and approvals, and a cluster list per pass, only while a join runs.
  - **Rejected Nodes.** The credential is revoked (audited by the
    store) and the heartbeat forgotten on the first pass that sees
    `Rejected`; each resync after that checks the credential again
    (one indexed read, no write).
  - **The kernel rule is fixed.** `serendipd` asks every machine for
    kernel 5.10 or later, the minimum Cilium 1.18 to 1.20 name; K3s's
    default network names none. A cluster on another network gets the
    same rule.
- **Revisit:** T020 (the plan's control-plane joins); T024/T027's
  measurements; the kernel minimum from the cluster's reported network
  if another network is offered; withdrawing the machine's own approval
  when a person's executes, if the stale one confuses anyone.

## RP-186 — Topology plans: proposing, running and stopping

- **Kind:** correctness / performance. **Status:** Accepted,
  2026-12-09 (spec 031 T020).
- **What:**
  - **The planner files the apply approval.** Like a join's (RP-185):
    requested by `system:reconciler`, no principal, Pending until a
    person decides, naming the plan's version so a changed plan can't
    run. One Proposed plan per machine waiting to join that needs one;
    the machine's recommendation carries the plan's ID.
  - **Supersession by digest.** A plan records a digest of the inventory
    it was made from (every joined and waiting Node's role, memory, disk
    and address; the datastore). Any change to those supersedes a
    Proposed or Approved plan, and a new one is proposed with a new
    approval. Health and cordons are left out, so a machine's minute
    offline doesn't churn plans; a step's own checks find a machine that
    isn't Ready. A Running plan is never superseded. A superseded plan's
    Pending approval stays until its 24 h expiry; approving it fails as
    stale (tested). A rejected apply isn't asked again (the plan stays
    Proposed until the cluster changes); an expired one is.
  - **After a failure.** The same plan (same machine, same inventory)
    isn't proposed again; a changed cluster makes a new one (after a
    failed step 4 the datastore is converted, so a shorter plan is
    proposed). A Node the plan took to `Joining` is handed back `Failed`
    with the step's message, for a person to check and remove.
  - **No automatic undo.** A failed step stops the plan `Failed`, with
    the step's message and what state the cluster is in (and the
    datastore backup's path, from step 2 on). Nothing is rolled back
    (spec decision 5); the way back after a failed conversion is the
    operations doc's restore.
  - **Timeouts.** A step's check (the cluster showing what an operation
    did, a drain finishing) fails the plan after 10 minutes
    (`PlanStepTimeout`); so does an operation its agent hasn't taken, and
    reads or writes that keep failing for 10 minutes from the first
    failure (counted in memory). A Claimed operation is the Node
    reconciler's to time out (10 min without a heartbeat, 1 h without
    progress). A restarted `serendipd` counts from its own start, so a
    restart gives a waiting step up to 10 minutes more.
  - **Cluster writes aren't audit rows.** The promotion's evictions and
    its deletion of the worker's old cluster record are made as
    `system:reconciler` (on the context, like the Node reconciler's
    cordon) and named in the step's message and the log; the store
    writes around them (the Node cordoned, the plan's steps) are
    audited.
  - **Promotion's window.** Promoting a joined worker cordons and drains
    it, removes its worker install and its cluster record, then joins it
    as a member: its pods move, and the cluster has two members (it stops
    if either is lost) until the promotion's check passes. The final
    check compares Deployments only; claims and services are compared
    after the conversion (step 4).
  - **What the snapshot counts.** A Component's Deployments carry the
    platform's component label; its namespace only the project label,
    and claims the platform renders may carry neither. The Compute
    provider now counts both labels and everything inside a namespace it
    counts (seen on kind). Secrets and ConfigMaps stay out (RP-183).
    The cost: any object in a Component's namespace re-created during a
    plan (a redeploy mid-conversion) shows as missing and stops the plan
    at step 4; re-run it after a look. The final check compares objects
    of the kind `Deployment` by name: the provider's kind string, a
    Kubernetes word, not a product.
  - **Polling.** A Running plan is looked at every 5 s while it waits;
    a pass that finds nothing new writes nothing.
- **Revisit:** T021 (demotion and removal plans, `PlanDown`); T024/T027
  on real machines (timeouts, the promotion window); comparing claims in
  the final check if a promotion ever loses one.

## RP-187 — Leaving: drain, removal and demotion

- **Kind:** correctness / operations. **Status:** Accepted,
  2026-12-11 (spec 031 T021).
- **What:**
  - **A drain ends cordoned.** Eviction passes every 10 s for up to
    10 minutes; then the Node is Joined again and still cordoned, with
    `Drained` True, or False naming up to five pods that wouldn't leave
    (and how many more). Uncordoning is the person's. A drain doesn't
    retry after its 10 minutes: ask again.
  - **Removal order differs by role (beyond the plan, which says delete
    then `leave` for both).** A worker's agent uninstalls first and its
    cluster record goes after: deleted first, a still-running kubelet
    would register the machine again within seconds. A control-plane
    member's record goes first, while it's up, so its datastore member
    leaves while the others keep a majority (T001, U3); it uninstalls
    after, and its record is deleted again if it showed up once more.
    Seen only with the fake cluster so far: T026 checks both orders on
    Google Cloud.
  - **A dead machine is removed without its uninstall.** When the
    cluster shows it not Ready (or doesn't list it), the drain is skipped
    and its pods go when its record is deleted. When its agent is silent
    (no heartbeat for 90 s), `leave` isn't asked for (or a Pending one is
    failed), the removal goes on, and the `Removed` condition says to
    uninstall the cluster's software by hand before the machine is used
    again. Its credential is revoked either way.
  - **Bounds.** A whole removal has 30 minutes (drain, member departure,
    uninstall); a Claimed operation keeps its own timeouts (RP-184).
    Stopped during the drain, the Node is Joined again and cordoned;
    stopped later, it's `Failed` ("may be partly out of the cluster").
    Either way `Removed=False` says why, and the approval settles
    NotReached.
  - **Removed is final.** The credential is revoked and the heartbeats
    forgotten in the pass that writes `Removed`, and again (no-ops) on
    later passes, which write nothing. `spec.remove` stays set on the
    record.
  - **PlanDown waits for a settled cluster.** It's proposed when the
    member count is even and no machine waits to make it odd, but not
    while a plan runs, a Node joins or is being removed, or a `Failed`
    Node the cluster knows is left: such a Node may or may not be a
    member, so the count isn't known until a person removes it. It
    demotes an unhealthy member first, else the weakest; never the
    primary.
  - **Demotion's window.** Like a promotion (RP-186): drained, its
    record and datastore member gone, uninstalled, then joined as a
    worker with a fresh token. Its pods move, and it's off the cluster
    for the minutes the worker install takes.
  - **A plan's remove step** hands the Node to the same removal, with
    the plan's apply approval as its authority and no volume
    acknowledged: a Node holding local volumes is refused. No planner
    proposes one yet.
  - **Restarts don't count against a bound.** A drain's 10 minutes and a
    removal's 30 count from the later of its start and `serendipd`'s
    own start: time the server was down isn't the drain's fault. A
    server restarting over and over stretches a removal, never fails it
    early. Reads that keep failing before a removal starts (the volumes,
    the cluster) refuse it after 5 minutes from its approval.
  - **The member count is an upper bound.** After a member's record is
    deleted, the removal (and a demotion) waits until the cluster shows
    no more members than the other control-plane Nodes that may hold one
    (joined, joining, failed or being removed). It can't wait for an
    exact count: a Failed Node may or may not be a member.
  - **A skipped uninstall stays skipped.** Once the removal failed a
    `leave` for a silent agent (or the Node reconciler timed it out), a
    returning agent doesn't fail the removal: it finishes, with the
    by-hand note.
- **Revisit:** T026 (both removal orders and a demotion on real
  machines; whether a removed server registers again); T027 (drain
  timings).

## RP-188 — Availability: the cluster's reads and Environments' answer

- **Kind:** correctness / performance. **Status:** Accepted,
  2026-12-11 (spec 031 T023).
- **What:**
  - **Every `GET /v1/availability` reads the cluster.** Platform
    workloads (Deployments, StatefulSets and every Running pod, RP-183)
    and the Component counts (Deployments, StatefulSets and every
    PersistentVolume) are listed cluster-wide on each request, with no
    cache: about six list calls, each growing with the cluster. It's a
    person's read (the console's availability panel), not a loop; if
    the console ever polls it, add a short cache (go-reviewer, T023).
  - **Components are counted from their templates.** A Component (one
    per namespace it runs in, so one per Environment) is "one replica"
    when any of its Deployments or StatefulSets asks for exactly one
    (unset reads as one; scaled to zero isn't counted), and "tied to a
    node" when one of them names a claim bound to a volume pinned by
    hostname to a single machine: by claim name, a StatefulSet's
    `<template>-<set>-<n>` and an ephemeral volume's `<pod>-<volume>`
    matched by shape. A Component is known by the platform's component
    label; a workload without it isn't counted. Claims are matched by
    exact name shapes, so a similarly named workload's claims aren't
    taken for its own; an ephemeral claim exists only while its pod
    does, so a Deployment with none running isn't tied by one.
  - **What the counts miss.** Under-counted "tied": DaemonSets, Jobs,
    hostPath volumes, a local volume with no hostname affinity, and a
    claim still Pending (waiting for its first consumer). Over-counted
    "one replica": a Deployment asking for one whose autoscaler keeps
    more (the safe direction). The under-count is the unsafe one: the
    workloads layer alone can read ha when what pins a Component is one
    of those. No Environment can (they stay single-instance), and the
    report's other layers are unaffected. Count them if spec 032 or a
    live run shows them in use.
  - **Unknown counts never read as ha.** When they can't be read, the
    workloads layer is single-instance and says so, as is an unread
    platform services layer.
  - **Environments' answer reads no cluster.** The Environment
    reconciler sets every Environment `single-instance` with the reason
    `SerendipSingleInstance` (Serendip's control plane is one instance
    in v1, so no Environment can be ha), from the Node store alone: one
    Node list per Environment on each 30 s resync, a write only when the
    primary changes (seen at the next resync: nothing enqueues
    Environments on a Node's change). It never answers ha, since it
    doesn't read every layer: the day the control plane can be more
    than one instance, it needs the full report. A client's `status` on an Environment is now
    ignored (it could claim ha before).
- **Revisit:** T027's measurements (the report's time on 3 nodes);
  when Serendip's control plane can run more than once (post v1).

## RP-189 — The console's Nodes screens leave 4.2 KiB of the JS budget

- **Kind:** performance. **Status:** Accepted, 2026-12-11 (spec 031
  T024).
- **What:** the Nodes page, a Node's and a plan's pages, the node verbs
  on Approvals and the `nodeHealth` rule form add 8.8 KiB gzipped: the
  console's bundle goes from 163.0 to 171.8 KiB of the 176 KiB budget
  (RP-164). Specs 033 (setup wizard) and 035 (console gaps) add screens
  too, and won't fit in what's left.
- **Also here:** `GET /v1/availability` lists the cluster's workloads
  on every read with no cache (RP-188), so the console reads it when the
  Nodes page opens, on "Read again", and every 10 minutes at most while
  the page stays open; it isn't polled like the rest of the page.
- **Revisit:** before spec 033's console work. Split rarely opened
  screens into lazy chunks (RP-164's revisit: costs, insights, the AI
  pages, and now Nodes), and count the first load's chunk against the
  budget rather than every chunk together.
- **Fixed in spec 036 T013** (2026-12-13), as above: the first load is
  162.0 KiB of 176, which leaves 14 KiB for specs 033 and 035 (RP-164).

## RP-190 — A machine's memory minimum allows an eighth under its size

- **Kind:** correctness. **Status:** Accepted, 2026-12-12 (spec 031
  T026).
- **What:** the agent reports the kernel's `MemTotal`, always below
  what's installed (the kernel and firmware keep part): a 4 GB VM
  reported 3.8 GiB on Google Cloud, the 8 GB L480 reports 7.5. Against
  exact minimums no 4 GB machine could be a control-plane member. The
  compatibility check and the planner (`core/topology` `hasMemory`) now
  count a machine reporting up to an eighth under a minimum as that
  size: 3.5 GiB for a 4 GB control-plane member, 1.75 GiB for a 2 GB
  worker.
- **Cost:** a machine with, say, 3.6 GB installed passes as a 4 GB one.
  Etcd and K3s's server then have about 10% less room than the
  minimum assumed.
- **Revisit:** if a member with between 3.5 and 4 GiB reported runs out
  of memory (T027's and T028's measurements say how close a member
  runs), or when hardware tiers set their own minimums.

## RP-191 — Joins on cloud networks: the shared network isn't checked, and the primary is the agent channel's host

- **Kind:** correctness. **Status:** Accepted, 2026-12-12 (spec 031
  T026).
- **What:**
  - **Subnet:** Google Cloud gives a VM a /32 address and a route to
    its gateway only; nothing on the machine says which machines share
    its network. When the primary's address is a host prefix (/32,
    /128), the compatibility check's subnet finding passes with a
    message saying it can't be checked, and the planner doesn't require
    a shared subnet for control-plane members (`subnetKnown`). Embedded
    etcd still needs members on one low-latency network (U6); on such a
    network that's the operator's to ensure. A LAN with a real prefix
    (the target: a home or office LAN) is checked as before.
  - **Reaching the primary:** the agent checks "reaches the primary" by
    dialling port 6443 on the agent channel's host from each of its
    addresses (`agent/run.ReachesPrimary`), every minute at most. That
    host is the primary only because `serendipd` runs there (the
    modular-monolith decision). An agent pointed at `serendipd` through
    a proxy, a tunnel or a name that isn't the primary would report it
    can't reach it: a refusal, never a false pass.
- **Revisit:** if Serendip is installed on cloud VMs for real (a
  subnet read from the cloud's metadata, or a latency check between
  members), or if the agent channel can be reached other than at the
  primary (the server would then send the primary's address).

## RP-192 — The HA plan restarts every workload once, after the datastore conversion

- **Kind:** availability. **Status:** Accepted, 2026-12-12 (spec 031
  Amendment 2, T030; T026 F11).
- **What:** K3s's conversion from SQLite to embedded etcd copies the
  rows into an etcd whose revision starts lower. A client that ran
  through the restart (CoreDNS, the CNI's agents, ingress, the workers'
  kubelets, any operator that isn't leader-elected) resumes its watch
  at a revision not reached yet and sees no change until it is; nothing
  tells it to list again. The HA plan's step 5 (`refreshWatchers`)
  restarts each other machine's K3s and rolls out every workload with a
  pod from before the conversion, the system namespace first.
  - **Cost:** every workload restarts once, through its own rollout and
    disruption budgets; a single-instance workload is briefly down, a
    StatefulSet rolls one pod at a time, and the step can take tens of
    minutes (its limit: 30). It happens once per cluster, in a plan a
    person approved, with the risk on the step.
  - **Not covered:** a pod with no controller, and a workload whose
    rollout won't replace every pod (a paused Deployment, a
    partitioned StatefulSet), are named, not restarted. A Job's pod is
    neither restarted nor named (T030's F14: K3s's chart-install Jobs
    were named "restart by hand"): it ends, or its Job makes a new one,
    and a crash-looping container restarts its process; a Job pod that
    runs for long holding a watch keeps it stale until it ends.
  - **Workloads unavailable before** (T028 live): a workload with no
    available replica when the step first restarts it (crash-looping,
    an image it can't pull) is restarted, marked on the workload
    (`serendip.io/unavailable-for`), named in the step's message and not
    waited for: it wasn't serving before, and waiting for it held the
    step to its limit on the L480. The risk: a healthy workload that
    reads 0 available at that moment (its only pod restarting) is not
    waited for either; it's named, for a person to check.
  - **A stopped step isn't retried by a later plan:** the planner's
    next plan has no conversion, so no refresh step either. Its cluster
    state says what to restart by hand (`operations.md`, "After a
    datastore conversion"). Accepted because the step's work is a
    handful of commands, and keeping the conversion time on the Node
    for a stand-alone refresh would add state for a once-per-cluster
    event.
    A client outside the cluster holding a watch (none in Serendip:
    `serendipd` holds none) would need its own restart. The DNS check
    is skipped when `serendipd` isn't on the cluster's network (it
    says so).
  - **Rejected:** raising etcd's revision after the conversion (the
    events already missed stay missed); restarting only what was seen
    broken on Google Cloud (a list that goes stale with every package).
- **Revisit:** if K3s fixes the conversion upstream (the copy keeping
  the old revisions, or a compaction that forces clients to list again),
  the step can be dropped for the fixed versions.

## RP-193 — Removing the bundled ingress controller: no copy of objects, by-hand finishes leave stale settings

- **Kind:** safety and correctness. **Status:** Accepted, 2026-12-12
  (spec 037 plan, Risks; T007).
- **What:** the `removeBundledIngress` plan turns K3s's bundled Traefik
  off on every control-plane member, and K3s's uninstall then removes
  its charts (`operations.md`, "The bundled ingress controller").
  - **No copy is taken.** The Gateway API definitions survive only
    through the `helm.sh/resource-policy: keep` mark the plan's
    `claimDefinitions` step sets first (spec 037 T001: kept, same UIDs,
    on K3s v1.36.4). If a K3s or Helm change ignored it, every Gateway
    and route would go with their definitions: the snapshot and
    comparison stop the plan at once, naming them; the gateway provider
    re-creates the definitions from its pin and Serendip's own Gateway
    and routes come back from their reconcilers, but a route a person
    made by hand is lost. Traefik's own `traefik.io` CRDs (31 in T001)
    are deleted by design, with anything made from them. A full export
    would outgrow a plan's status; the approval's preview and
    `operations.md` say to export first.
  - **By-hand finishes leave stale settings.** Serendip records a
    member's K3s settings from its agent's operations (`adopt` and the
    plan's `disableBundledIngress`), not from a fresh read each time.
    A member finished by hand keeps its old record: it can show
    `SettingsDrift`, and a later server join copies the primary's old
    settings, Traefik on, which brings Traefik back. The primary's
    condition then turns True and the planner proposes the removal
    again (the join changed the machines), so it ends removed, after a
    second plan.
  - **Re-proposed after a failure** (plan Amendment 1, from T008's
    F1): a stopped plan was at first not proposed again until the
    machines changed, while its own message said to apply a new one; on
    Google Cloud, Traefik came back and no plan followed. Now a new plan
    is proposed while the controller is present, and it waits for a
    person. Applying it records each member's settings, so the usual
    way on no longer leaves them stale; only a by-hand finish does.
  - **Seen in T008** (Google Cloud, one machine): a server that didn't
    come back (a bad K3s config, criterion 8) finished on its own once
    fixed, because its drop-in was written before the failed restart.
    Its record was still right there only because an earlier plan had
    recorded `disable=traefik`. A first-time failure on that step leaves
    the record without it until the new plan runs.
- **Revisit:** if a by-hand finish happens in practice (T009 or a
  user's cluster), give the agent a way to report its settings again
  (a heartbeat field or a no-op operation) so records follow the
  machine; and if K3s changes how it uninstalls a disabled addon
  (re-check `keep` on each K3s bump, ADR 0001's pin).

## RP-194 — The bundled Traefik's cost, and what its removal frees

- **Kind:** footprint. **Status:** Mitigated, 2026-12-12 (spec 037:
  new installs never run it; `removeBundledIngress` removes it).
- **What:** K3s's bundled Traefik ran on every install before spec 037,
  unused (Serendip routes through kgateway). Measured (constitution 4):
  - **Google Cloud** (T008, e2-medium): Traefik's pod 19–24 MiB, its
    ServiceLB pods ~0; the machine running it 153 MiB lower after.
  - **The L480** (T009, 12 days' uptime): the pod 36 MiB, 25
    `traefik.io` CRDs. Working set 4038–4130 MiB before, 3458–3748 MiB
    after (10 samples over 10 min); `k3s-server` RSS 1707–1731 before,
    1084–1174 after. That drop is mostly K3s's own memory, which any
    restart after a long uptime resets: the removal's own share is the
    pod's 36 MiB plus the CRDs' cost on the API server (RP-046 measured
    CRDs' cost there), not separable in this run.
  - `profiles/edge-1/bench/results/2026-12-12-spec037-l480/`.
- **Revisit:** sample the L480's `k3s-server` RSS again at a similar
  uptime (about 12 days after 2026-12-12) to settle the removal's share.

## RP-195 — Cilium nodes accept packets with a local source address

- **Kind:** security. **Status:** Accepted, 2026-12-12 (bug #527).
- **What:** on the L480 every connection to a Component with Serendip's
  request-visibility policy (`serendip-l7-*`, an L7 rule) timed out
  through the gateway. Cilium hands such a connection to its Envoy by
  marking it 0x200 and TPROXYing it; that mark's routing table (2004)
  holds only `local default`. tailscaled turns
  `net.ipv4.conf.all.src_valid_mark` on, so the kernel checks the
  source with the mark, the pod's address resolves as local, and with
  `accept_local=0` the SYN is dropped as a martian, silently (no drop
  counter, no SYN-RECV, Envoy's listener at 0 connections). wg-quick
  sets the same flag. Google Cloud's VMs, without Tailscale, never hit
  it; spec 025 checked request visibility on kind only. Proven live:
  `sysctl -w net.ipv4.conf.all.accept_local=1` and the route answered
  200; deleting the policy also gave 200.
- **The fix:** `serendip-agent bootstrap --cni cilium` writes
  `/etc/sysctl.d/60-serendip-cilium.conf` with
  `net.ipv4.conf.all.accept_local = 1` and applies it at once.
- **The cost:** the kernel accepts a packet whose source is one of the
  host's own addresses where it would drop it as a martian. Pods'
  interfaces already run with `rp_filter=0` (Cilium's setting), so a
  pod can already send from addresses it doesn't own toward the host;
  this mainly widens it to local addresses. The other way out,
  `src_valid_mark=0`, would fight tailscaled, which sets it again on
  each start.
- **Joins (spec 031, `spec-031`):** `joinWorker` and `joinServer` carry
  the primary's reported settings; with `cni=cilium` the agent writes and
  applies the same file before installing K3s. The core passes the
  settings line through without reading it.
- **Not covered:** machines bootstrapped or joined before this fix (the
  L480 got the file by hand; a join already done is verified, never run
  again, so it doesn't add the file), and a primary adopted without a recorded `cni`
  setting (its joins pass none; the setting is then by hand).
- **Revisit:** if Cilium's BPF TPROXY (`bpf.tproxy`) or a later Cilium
  stops depending on the kernel's martian check, drop the setting; or
  if a host firewall (RP-167) makes local-source packets matter.

## RP-196 — A plan's failed join waits 5 minutes for the cluster before its step fails

- **Kind:** availability. **Status:** Accepted, 2026-12-12 (spec 031
  T028, F10).
- **What:** on the L480 a demotion's worker join failed because the
  agent's own wait for Ready (15 min) ran out while the primary, which
  runs `serendipd`, had lost power. When `serendipd` came back it failed
  the plan step at once; the machine was Ready as a worker 28 s later,
  so the cluster was as planned and the Node recorded `Failed`.
- **The fix:** a plan step whose join operation (`joinWorker`,
  `joinServer`) failed runs the same cluster-side check as one that
  succeeded, for `JoinFailedGrace` (5 min) from the failure or
  `serendipd`'s start, whichever is later. If the cluster shows the
  machine as planned, the step succeeds; otherwise it fails with the
  agent's error and what the cluster last showed.
- **The cost:** a join that truly failed (the install script exits 1, a
  download fails) is reported up to 5 minutes later than before, the
  plan stays Running meanwhile, and the step's message says the join
  failed and that the cluster is being checked.
- **Revisit:** if the agent learns to tell "couldn't reach the cluster"
  from "the install failed", only the first needs the grace.

## RP-197 — `AddressChanged` is a comparison of two address lists

- **Kind:** correctness. **Status:** Accepted, 2026-12-12 (spec 031
  T028, F9).
- **What:** on the test bed a VM came back on a new DHCP address; its
  etcd member couldn't bind the old one, and its Node read only "not
  Ready". Now a Node the cluster reports not Ready, whose agent is
  connected, reads `Healthy=False` with reason `AddressChanged` when
  none of the addresses in the agent's latest report is one the cluster
  lists for the machine; the message names the cluster's first address
  and the agent's on the same subnet.
- **The limit:** it's a heuristic. If the cluster knew the machine only
  by an address the agent doesn't report (an interface the agent skips),
  a not-Ready machine would read `AddressChanged` wrongly. A join's
  address comes from the agent's own report, so this needs a machine
  changed by hand. The reason only appears while the machine is already
  not Ready, and with a silent agent (a possibly stale report) it never
  does.
- **Not done:** Serendip doesn't move a member to its new address; the
  message asks for the old one back (a DHCP reservation or a static
  address).
- **Revisit:** if a false `AddressChanged` is seen, or if moving a
  member to a new address becomes a supported operation.

## RP-198 — No plan promotes workers that already joined

- **Kind:** operations. **Status:** Accepted, 2026-12-12 (spec 031
  T028, F7; the user chose to leave it to the Node pools spec).
- **What:** the planner proposes the HA plan only when a machine asks
  to join a cluster of one member with at least one worker. A cluster
  whose machines all joined as workers (one approved "as worker", or
  workers that joined before a third machine came) gets no plan to
  three members.
- **Workaround:** remove one worker and join it again with a new
  invitation; its request is then offered the HA plan (`operations.md`,
  "The HA plan").
- **Not done:** a plan that promotes two joined workers, proposed or
  asked for. The proposed Node pools spec (`PRD.md`) covers it.
- **Revisit:** with the Node pools spec, or sooner if a real install
  needs it.

## RP-199 — A workload's role assignments are cut to its Project's reach

- **Kind:** authorization. **Status:** Accepted, 2026-12-13 (spec 036
  plan decision 2, the user's choice; built in T003).
- **What:** a `workload` principal may hold Secrets User or Secrets
  Officer only at `/`, at its Deployment's Project, inside it, or at a
  scope on the Project's path above it. Anywhere else is 422. What an
  assignment above the Project covers is cut to Secrets at that scope
  and in the Deployment's own Project, never another Project's.
- **Why:** it's the reach rule of spec 026's secret variables, and
  Microsoft's Key Vault guidance (a vault per application per
  environment, roles at the vault). A Project is the nearest thing to a
  vault.
- **The cost:** it's narrower than an Azure assignment at a management
  group, which covers every vault below it. The docs must say so.
- **Revisit:** if shared Secrets across Projects are asked for; a
  user-assigned identity (proposed spec) is the likelier answer.

## RP-200 — A secret file's 422 tells a writer that a Secret ID exists

- **Kind:** information disclosure. **Status:** Accepted, 2026-12-13
  (spec 036 T003).
- **What:** naming a Secret in a secret file needs no Secrets role from
  the person (spec 036 item 8): the Deployment's identity reads the
  value, and its role assignment decides. So a person who can write a
  Component or a Deployment learns from the 422s whether a Secret ID
  they name exists and whether it's in their Project's reach. Spec 026's
  variables decide the value-read permission first, so they don't leak
  this.
- **Why accepted:** IDs are server-chosen UUIDv7s, so they're not
  guessed; the answer names no Secret and no value; and the person must
  already know the ID. Azure's SecretProviderClass is the same: naming a
  vault secret needs nothing.
- **Revisit:** if Secret IDs ever become guessable or are shown to
  people who can't read the Secret.

## RP-201 — Turning an identity on again waits for the old one's clean-up

- **Kind:** usability. **Status:** Accepted, 2026-12-13 (spec 036
  T003).
- **What:** turning a Deployment's identity off keeps its principal ID
  in `status.identity` until the reconciler has removed its role
  assignments and its cluster and Secrets-provider objects (plan
  decision 8). Turning it on again before then is 409, naming the old
  principal; it works once `status.identity` is empty, normally within
  one resync (30 s).
- **Why:** the clean-up finds what to remove by the old principal's ID.
  A new ID in its place would orphan the old OpenBao role and the old
  assignments.
- **Revisit:** if the wait is a problem in practice; the status could
  then keep a list of principals pending removal.

## RP-202 — Removing a gone principal's assignments is approved by policy

- **Kind:** safety (constitution 5). **Status:** Accepted, 2026-12-13
  (spec 036 plan decision 8; built in T003).
- **What:** when a workload identity is turned off or its Deployment is
  deleted, `sqlite.DeleteAssignmentsToPrincipal` removes every role
  assignment made to it, in one transaction, as the reconciler. It
  records one Approval decided by policy, Executed at once, naming the
  removed assignments, like Alert retention (RP-071), and audits each
  removal with that Approval in its decision.
- **Why:** the principal no longer exists, so the assignments grant
  nothing; leaving them would be debris ("Identity not found" in
  Azure). The act a person took, turning the identity off or deleting
  the Deployment, went through its own write or Approval.
- **Revisit:** if a removed assignment ever needs a person's decision,
  for example if principal IDs could be reused (they can't: each is a
  new UUIDv7).

## RP-203 — Upgrading to spec 036 rolls OpenBao once

- **Kind:** availability. **Status:** Accepted, 2026-12-13 (spec 036
  plan decision 4; built in T004).
- **What:** the OpenBao StatefulSet gains `serviceAccountName: openbao`,
  so the first `serendipd` start after the upgrade replaces OpenBao's pod.
  The new pod starts sealed. The Secrets setup waits for the rollout to
  finish (not just for a ready pod, which would be the old one), then
  `Bootstrap` unseals it with the stored key. Until then Secret reads and
  writes answer "not ready" (503), and running pods keep their spec 026
  variables, which are cluster Secrets.
- **Measured:** on `serendip-t018` (T004), about 11 s from the old pod
  stopping to the new one unsealed, with setup passing on its first
  attempt (`specs/036-workload-identity/testdata/t004-live.txt`). The
  L480 figure comes in T014.
- **Why:** Kubernetes auth reviews tokens with OpenBao's own
  ServiceAccount token. The `default` account can't be given
  `system:auth-delegator` without granting it to every pod in
  `serendip-system`.
- **T005 rolls it again** (the TLS listener and the certificate's
  mount). An upgrade from before spec 036 gets both changes in one roll.
  On `serendip-t018` the TLS switch took about 11 s from the old pod
  stopping to Secrets ready, again on the first attempt
  (`testdata/t005-live.txt`).
- **Revisit:** if a later change rolls OpenBao again; one roll per
  upgrade is the same cost as an image change.

## RP-204 — OpenBao policy syntax in a Secret's path

- **Kind:** correctness and safety. **Status:** Accepted, 2026-12-13
  (spec 036 T004).
- **What:** a workload's policy names each granted Secret's value path,
  `secret/data/<Secret ID>/<path>`, and a Secret's path may hold
  characters OpenBao's policies treat as syntax.
  - A trailing `*` (prefix match) or a `+` segment (any one segment)
    widens the rule, but only under that Secret's own ID, where no other
    value lives. A Secret path has no empty, `.` or `..` segment, so it
    can't climb out. The literal value still matches.
  - `{{` makes the path a template, which never matches the literal value
    (checked live in T004: the policy is accepted and the read refused).
    The provider refuses such a grant, so the identity reports
    `IdentityReady` False with the Secret's ID instead of a pod being
    refused without a reason.
- **Why:** OpenBao has no escape for these characters in policy paths,
  and refusing them in every Secret's path would put one provider's
  syntax into core's validation.
- **Revisit:** if a Secret with `{{` in its path needs a workload; the
  path could then be refused at the Secret's create when the Secrets
  provider is OpenBao.

## RP-205 — `serendipd`'s hop to OpenBao doesn't check its certificate

- **Kind:** security. **Status:** Accepted, 2026-12-13 (spec 036 plan
  decision 13; built in T005).
- **What:** OpenBao listens on TLS only. `serendipd` runs outside the
  cluster and reaches it through the API server's service proxy
  (`/services/https:openbao:8200/proxy`). The API server opens TLS to the
  pod but doesn't check its certificate. So the hop is encrypted, and
  it's trusted because only the API server, behind its own TLS and
  `serendipd`'s credentials, can make it.
  - Someone who can change the `openbao` Service or its endpoints in
    `serendip-system` could receive `serendipd`'s requests, root token
    included. That takes write access in `serendip-system`, which is
    already as much as the cluster.
  - Pods and the CSI provider do check the certificate, with the CA
    (`serendip-secrets-ca`).
- **Spec 036 criterion 14** asks for `serendipd`'s reads "with the
  certificate checked". This entry is how the plan meets it.
- **Revisit:** if Secrets must hold against a cluster operator. Then
  `serendipd` could reach OpenBao through a port-forward
  (`ServiceDialer`, as the agent manager does) and check the certificate
  itself, with the CA and the name `openbao.serendip-system.svc`.

## RP-206 — A renewed certificate reaches OpenBao by `SIGHUP`

- **Kind:** availability and operations. **Status:** Accepted,
  2026-12-13 (spec 036 T001, built in T005).
- **What:** cert-manager renews OpenBao's certificate 30 days before it
  ends, with a new key. OpenBao reads its certificate files at start and
  on `SIGHUP` only (T001).
  - `serendipd`'s `CertReloader` compares the issued certificate (the
    `openbao-tls` Secret) with the one OpenBao serves (a TLS handshake
    through a port-forward). When they differ and the mounted file
    already holds the new one, it runs `kill -HUP 1` in OpenBao's pod
    through `pods/exec`.
  - There's no roll and no outage. The certificate being replaced stays
    valid until it ends.
- **Cost:** one Secret GET a minute. One handshake at each `serendipd`
  start and after each renewal. Two execs per renewal.
- **If it fails** (no `pods/exec`, the API server down, `serendipd`
  stopped), OpenBao keeps serving the old certificate, which is still
  valid for up to 30 days. Each minute's check tries again. The failure
  is logged once per new error, and the Secrets capability's readiness
  says so: still ready, with reason `CheckFailing` and the error, until a
  check passes. A restart of OpenBao's pod also loads the new
  certificate.
- **Not in the audit log.** The signal changes no Serendip resource, only
  which certificate OpenBao serves. It's logged, as OpenBao's re-unseal
  after a restart is (spec 026).
- **Revisit:** if OpenBao learns to reload certificates by itself, or
  if `serendipd` may lose `pods/exec`.

## RP-207 — The Secrets capability needs cert-manager

- **Kind:** availability. **Status:** Accepted, 2026-12-13 (spec 036
  T001, built in T005).
- **What:** OpenBao's certificate comes from cert-manager, which the
  application platform's setup installs (with OpenChoreo).
  - On a fresh install the Secrets setup starts at once. It reports
    "waiting for cert-manager: …" (not ready, `SettingUp`) until
    cert-manager's API is installed and its webhook answers, then goes
    on. It doesn't fail and back off.
  - Without cert-manager, Secrets never become ready. OpenBao doesn't
    fall back to plain HTTP.
- **Revisit:** if the Secrets capability must work without the
  application platform. Serendip would then install cert-manager on its
  own, or make the CA itself.

## RP-208 — The internal CA's key is a Secret in `serendip-system`

- **Kind:** security. **Status:** Accepted, 2026-12-13 (spec 036 T005).
- **What:** cert-manager keeps the CA's private key in the Secret
  `serendip-internal-ca`. Anyone who can read Secrets in
  `serendip-system` can sign a certificate that pods with an identity
  trust for OpenBao.
  - To use it, they'd also have to redirect pods' traffic to OpenBao.
    Then they'd receive pods' sign-in tokens (audience
    `serendip-secrets`, valid minutes) and could sign in as those pods.
  - Reading Secrets in `serendip-system` already reaches the identity
    provider's admin password and OpenBao's own TLS key.
- **The CA keeps its key when it renews** (`rotationPolicy: Never`,
  10 years), so certificates it signed earlier still chain. Replacing
  the key means re-issuing `openbao-tls` and pods getting the new CA.
- **Revisit:** if the CA should live outside the cluster, or its key
  should be replaced (not built: a new key means every client trusting
  the CA again, and every agent joining again).
- **Spec 034 (2026-12-26), revisited:** the same CA now signs the agent
  channel's certificate always, and the console's and the wildcard's when
  the platform's source is the internal CA (`certificateSource:
  internalCA`, the only one an address name takes). So its key now also
  lets someone who can read Secrets in `serendip-system` sign a
  certificate for `D` that browsers trusting the CA, the CLI (which pins
  this root, RP-326) and every agent (which trusts it alone) accept, and so
  stand in for the console, sign-in or the agent channel to anyone whose
  traffic they can
  also redirect. The DNS token and an uploaded key sit beside it (RP-301).
  The key also goes into Serendip's own backup, encrypted like OpenBao's
  keys (`https-secrets.json`, T017), so a restore keeps the same root and
  clients keep trusting it (RP-328). Accepted as before: reading Secrets in
  `serendip-system` already reaches the identity provider's administrator
  password, which is worth as much.

## RP-209 — Any role assignment change, or a Secret created or deleted, wakes every identity

- **Kind:** performance. **Status:** Decided, 2026-12-13 (spec 036
  T006).
- **What:** what a workload identity reaches changes when a role
  assignment is made or removed, or a Secret comes or goes (plan
  decision 4). `DeploymentReconciler.WatchAccess` then enqueues every
  Deployment with an identity, not only the one the assignment names.
  - A bus event carries only the resource's ID, and a removed
    assignment can't be read any more, so the principal isn't known
    without a store read in the handler, which bus handlers mustn't do.
  - Each woken Deployment costs one pass: the grants (in memory), two
    OpenBao reads, and the platform's apply. A pass with nothing changed
    writes nothing.
  - The Deployments are an in-memory list the reconciler keeps from its
    own passes, so it's empty for up to one resync after a restart. The
    30 s resync covers anything missed.
- **Why accepted:** assignment changes and Secret creates or deletes are
  people's actions, rare next to the resync, and there are few
  identities at edge scale.
- **Revisit:** with hundreds of identities, or assignment churn from
  automation. A hook in the role-assignment writes that names the
  principal would wake only its Deployment.

## RP-210 — Each pass of an identity with an assignment lists every Secret

- **Kind:** performance. **Status:** Watch, 2026-12-13 (spec 036 T006).
- **What:** to work out an identity's grants, its Deployment's pass
  lists every Secret (one SQLite read) and, for each one in its
  Project's reach, asks the policy engine twice (value read and value
  write, both in memory). That's every 30 s per identity, and on every
  wake (RP-209).
  - An identity with no role assignment skips it
    (`HasAssignment`, from the engine's index).
- **Why accepted:** at edge scale there are tens of Secrets and few
  identities, so a pass costs well under a millisecond of decisions.
- **Revisit:** at hundreds of Secrets times tens of identities, or if
  T014's L480 measurement shows it. Then list only the Secrets in the
  Project's reach, or keep the grants until the policy index or the
  Secrets change.

## RP-211 — While an identity can't be set up, its Deployment isn't deployed

- **Kind:** availability. **Status:** Decided, 2026-12-13 (spec 036
  T006; plan decision 11 and spec item 7).
- **What:** when a Deployment's identity is on but the Secrets
  capability or the platform isn't ready, can't give identities, or
  fails to set it up, the pass doesn't call Deploy. The running pods
  keep their identity and access, as spec 026's rule keeps secret
  variables. A new release or override for that Deployment waits as
  well, and Ready says why.
  - A first deploy into an Environment that can't hold the identity yet
    deploys without it (`Pending`). Its pods roll once more when the
    identity is ready, and the Deployment isn't Ready until then.
- **Also, removing a turned-off identity:**
  - Its access and role assignments go on the first pass. Its platform
    identity (the pods' service account and mount source) goes only on
    a pass whose Deploy ran, so the pods are first moved off it. Until
    then the status keeps the principal, and turning the identity on
    again is 409 (RP-201).
  - While the Deployment can't be deployed, each pass revokes again:
    two deletes of objects that are already gone, and one read of the
    assignments. They're idempotent.
  - The platform identity goes right after Deploy is asked to run the
    pods without it, not after the rollout ends. The old pods can't
    renew their token while they're replaced, but their access was
    revoked anyway.
- **Why decided:** deploying without the identity would change pods'
  access behind the person's back. Holding the release is the honest
  answer, and it shows in the condition.
- **Revisit:** if a release must go out while the Secrets capability is
  down.

## RP-212 — An identity's ServiceAccount is set in both pod fields

- **Kind:** availability, correctness. **Status:** Decided, 2026-12-13
  (spec 036 T007; plan decision 3).
- **What:** with an identity on, the component type sets both
  `serviceAccountName` and its deprecated twin `serviceAccount`; with it
  off, it omits both.
  - Kubernetes copies one field into the other. With only
    `serviceAccountName` applied, omitting it later left the twin on the
    deleted ServiceAccount, so the pods kept pointing at it (T001).
  - T001's fix, rendering `"default"` when unset, would have changed
    every existing Deployment's pod template (none sets the field) and
    rolled it on upgrade. T007 caught it with a server-side-apply probe
    before the type went live (`testdata/t007-upgrade.txt`).
  - Applied together, both fields are owned by the platform's field
    manager, and omitting both clears both. Checked live through
    OpenChoreo: the pods went back to `default` and the template held
    neither field.
- **What it rests on:** OpenChoreo applying rendered objects with
  server-side apply under one field manager. A platform version that
  applies differently could leave the twin again.
- **Revisit:** on an OpenChoreo upgrade (T014's check on the L480 and
  T001's probe show how), or if Kubernetes drops the deprecated field.

## RP-213 — Removing an identity lists three kinds cluster-wide

- **Kind:** performance, privilege. **Status:** Accepted, 2026-12-13
  (spec 036 T007).
- **What:** `DeleteIdentity`, and every `Undeploy`, find what to remove
  by label: ServiceAccounts and SecretProviderClasses carrying the
  Deployment's ID, across all namespaces, then each identity CA
  ConfigMap whose namespace has no identity ServiceAccount left.
  - That's three or four label-selected lists per Undeploy, even for a
    Deployment that never had an identity. Undeploys are rare, and the
    server filters by label.
  - It needs cluster-wide list and delete on those kinds. `serendipd`
    already runs with cluster-admin (the K3s or kind admin kubeconfig),
    so nothing new is granted.
- **Why:** after a delete, neither the Deployment's Component nor its
  binding (which names the namespace) may exist. Finding by label is
  what makes a clean-up that failed half-way finish on its retry,
  including a CA left behind.
- **Revisit:** if `serendipd` moves to a least-privilege role (it would
  need these verbs), or if Undeploys become frequent.

## RP-214 — A copied pod token works until its pod is gone

- **Kind:** security. **Status:** Accepted, 2026-12-13 (spec 036 T007;
  criterion 3).
- **What:** a workload's projected token, copied out of its pod, signs
  in as that identity from anywhere that reaches OpenBao, until one of
  these happens:
  - the pod is deleted: the API server's token review refuses it. T007
    saw it still accepted about 1 s after the delete, and refused from
    5 s on;
  - the token expires (1 h; the kubelet renews the pod's own copy).
- An OpenBao token got with it lives until its TTL ends (15 min, at
  most 1 h), even after the pod is gone. Removing access deletes the
  policy, which ends what such a token may read at once.
- **Why accepted:** it's how Kubernetes-bound credentials work (AKS
  workload identity has the same shape). Copying the token needs exec
  into the pod, or its node. The network policy (decision 7) keeps
  ordinary pods from reaching OpenBao at all.
- **Revisit:** if a shorter OpenBao TTL is wanted (it costs a login per
  TTL per pod), or if pods must be revoked faster than access is.

## RP-215 — The secret-files package's stated cost leaves out the API server's share

- **Kind:** honesty of cost. **Status:** Accepted, 2026-12-13 (spec 036
  T008; measured on the L480 in T014).
- **What:** `openbao.FilesRequirements` is measured on the L480 (T014,
  `profiles/edge-1/bench/results/2026-12-13-l480-secretfiles`):
  - idle 35 MiB and 5m CPU;
  - in use (two pods refreshing every minute) 40 MiB and 10m.

  It's the package's four containers (metrics-server: 21–24 MiB idle,
  28–30 in use) plus each pod's containerd shim (about 5 MiB of its own,
  from `RssAnon`). What the two pods add to the API server and the
  kubelet isn't in it:
  - the node's whole working set drifted ±100 MiB over the hour;
  - installing read +83 MiB, but removing read no drop.

  So the drift hides a share that small. T008's kind first cut (25 MiB,
  2m, from the pods alone) is replaced.
- **Why accepted:** the share left out is below what the L480 can
  resolve. The stated figures are what could be measured and
  attributed.
- **Revisit:** if a quieter node, or a run of several install and
  removal cycles, can separate a share of more than ~10 MiB.

## RP-216 — File refresh uses the CSI driver's alpha rotation

- **Kind:** dependency. **Status:** Accepted, 2026-12-13 (spec 036
  T008; plan decisions 5 and 6).
- **What:** the secret-files package turns on the Secrets Store CSI
  driver's secret rotation (`enableSecretRotation`), which upstream
  still marks alpha, polling every 2 m by default. Each poll reads every
  mounted pod's values from OpenBao once. A new value reaches the file
  within the interval plus the kubelet's republish of the volume (about
  90 s): the driver reads again only on a republish once the interval
  has passed (T001: 134 s at 2 m, 93 s at 30 s; T016: 177 s at 2 m).
  Plan and docs said "the longer of" the two until T016 measured past
  it; the condition's message now gives the sum (3m30s at 2 m).
- **Why accepted:** spec 036 requires rotation with no restart, and it
  worked on K8s 1.34 and 1.36 (T001). AKS's Key Vault add-on uses the
  same feature. Settings can turn it off or set the interval (1 m to
  1 h).
- **Fallback:** roll the Deployment's pods on a value change, as spec
  026's annotation does, one switch away.
- **Revisit:** when the driver changes or drops the feature (re-check on
  an upgrade, VERSIONS.md), or if each poll's OpenBao reads show up in
  its load.

## RP-217 — The CSI driver publishes no Kubernetes support matrix

- **Kind:** dependency. **Status:** Accepted, 2026-12-13 (spec 036
  T008).
- **What:** the Secrets Store CSI driver (chart 1.6.2) and OpenBao's
  provider (2.0.3) don't say which Kubernetes versions they support.
  T001 ran them on K8s 1.34 (kind) and 1.36 (K3s, the L480's version).
- **Why accepted:** both are pinned, and checked live on both versions
  Serendip runs.
- **Revisit:** on a K3s minor upgrade, mount a file on the new version
  before moving the pins.

## RP-218 — A package's removal guard lets through what it can't read

- **Kind:** safety. **Status:** Accepted, 2026-12-13 (spec 036 T008).
- **What:** `Catalogue.RemovalGuard` refuses removing a package while it
  has users (409), in the delete's own transaction. It lets the delete
  through when the ProviderInstance's stored spec can't be read, names
  a package this build doesn't have, or the package has no user list.
  - Each store that deletes ProviderInstances must carry the guard
    (`SetDeleteGuard`). Two do: the API's, and the approval executor's
    raw store (`main.go`'s `deleteGuards`). A third would lack it
    silently.
- **Why accepted:** the API validates every spec it stores, and a
  damaged row shouldn't block removing something nothing can install.
  The secret-files package's uninstall still waits until no pod mounts
  a secret-files volume, so a pod is never left unable to unmount.
- **Revisit:** if another path starts deleting ProviderInstances, or a
  second package gets users.

## RP-219 — OpenBao's CSI chart grants its pods any ServiceAccount's token

- **Kind:** security. **Status:** Mitigated, 2026-12-13 (spec 036 T008).
- **What:** OpenBao's chart (0.30.8) binds its CSI provider's
  ServiceAccount to a ClusterRole allowing `serviceaccounts/token`
  `create` in every namespace: a provider pod could mint a token for any
  ServiceAccount, `kube-system`'s included. No chart value leaves it
  out.
- **Mitigation:** the provider doesn't need it. With the driver's
  `tokenRequests`, the kubelet hands the provider each pod's own token
  for the `serendip-secrets` audience. T008 deleted the binding, then
  mounted a file in a new pod and saw two pods' files refresh after a
  value change. So `FilesInstaller.Install` deletes, on every pass, each
  ClusterRoleBinding labelled with the provider's release (one LIST; a
  DELETE only when one is back). Found by label, a binding the chart
  renames still goes; with the server off it's the only one the
  release makes.
- **What's left:** each chart apply (an install, or a settings change)
  puts the binding back until the same pass deletes it, a few seconds
  later. A failed apply deletes it too before returning; if that delete
  fails as well, the binding stays until a pass gets through. The
  ClusterRole itself stays, bound to nothing.
- **Revisit:** if the chart gains a value to leave it out (then set
  that instead), or on a chart upgrade (check the provider still
  mounts without it, and the binding still carries the release label).

## RP-220 — Secret files that can't be mounted don't always hold the pods back

- **Kind:** behaviour. **Status:** Accepted, 2026-12-13 (spec 036 T009).
- **What:** a Deployment whose secret files can't be delivered keeps
  its pods as they are (spec 026's rule), with two exceptions where the
  pods roll without the files and `Ready` is False:
  - **The identity is off** (`IdentityOff`). Holding the pods would
    also hold the removal of an identity just turned off, which waits for
    a Deploy without it (plan decision 8).
  - **A first deploy, before the Environment's namespace exists**
    (`Pending`). Deploy makes the namespace, and the next pass mounts
    the files: the pods roll twice, and the first ones run without the
    files. The identity's own first deploy already works this way.
- **Why accepted:** a turned-off identity should go, and an application
  that can't start without its files can't start anyway. The status
  says why it isn't Ready in both cases.
- **Revisit:** if users expect the pods held while the identity is off
  (then hold them only when the identity was never on).

## RP-221 — A brief mount failure can show as MountFailed

- **Kind:** status accuracy. **Status:** Accepted, 2026-12-13 (spec 036
  T009).
- **What:** `MountFailed` comes from a pod of the current rollout that's
  still being created and has a kubelet `FailedMount` event naming the
  secret-files volume. The kubelet also emits it for passing causes, such
  as the CSI driver still registering on a new node. Until the kubelet's
  retry mounts the volume, the condition can say `MountFailed`. It clears
  on the next pass after the pod starts. Only the event's reason is kept,
  never its message, which can name a Secret's path.
- **Also:** the delivery record of that deploy counts the failure
  (`FailedMount`), as it does a passing `ImagePullBackOff`.
- **And it shows late.** It's read only while the platform reports the
  Deployment not Ready. On kind (T009), a pod stuck on its mount left the
  platform's binding Ready for 3m27s after the workload's `Available`
  went False; the platform then said `DeployFailed`. A pod stuck on its
  files outranks `DeployFailed`, so the condition still names the cause.
- **And it depends on the kubelet's wording.** The event matches when
  its message names `volume "serendip-secret-files"`. If a kubelet words
  it otherwise, the failure goes unseen and the condition keeps the
  platform's word. The tests pin the wording kind's kubelet used.
- **Why accepted:** a mount that keeps failing is the case worth
  showing, and the reason is never guessed. Reading events costs one
  LIST per not-Ready Deployment whose pod is still being created, cached
  with the other rollout checks. A `DeployFailed` Deployment is read too
  (the chain, its pods, maybe events), while its deploy is failing:
  every pass for the binding's first 30 s, then at most once per 30 s.
- **Revisit:** if a brief `MountFailed` shows up in practice (then
  require the event to repeat, or to be older than a minute).

## RP-222 — A changed file reference reaches running pods by refresh, not a roll

- **Kind:** behaviour. **Status:** Accepted, 2026-12-13 (spec 036 T009).
- **What:** a Deployment's SecretProviderClass is one object, named for
  its Component. Changing which Secret or key a file comes from, or
  adding or removing a file, changes the class but not the pod template.
  The pods don't roll: the driver's file refresh picks the change up,
  within the refresh bound. With the refresh off, running pods keep the
  old files until they restart. The condition says `Delivered`, with
  the refresh in its message ("file refresh is off: a file keeps its
  value until its pod restarts"). A new mount path changes the template,
  so the pods do roll.
- **And on the first file** (seen in T013's console check): the
  condition says `Delivered` as soon as the source is made and checked,
  while the pods are still rolling to mount it. The Deployment's Ready
  says the roll is in progress, and `MountFailed` names a pod that
  can't mount it (RP-221).
- **Also:** the key check reads values in memory only when the
  references or a named Secret's last write change. After a restart of
  `serendipd`, each Deployment's values are read once more.
- **Why accepted:** it matches AKS, where the SecretProviderClass is
  the user's object and a change reaches pods by rotation or a restart.
  A roll on every reference change needs a class named per version,
  plus a sweep of the old ones.
- **Revisit:** if people expect a reference change to roll the pods (then
  name the class by a hash of its parameters, and sweep the old ones
  after a Deploy).

## RP-223 — Who wrote a value outside Serendip is inferred

- **Kind:** honesty of status. **Status:** Accepted, 2026-12-13 (spec 036
  T010).
- **What:** the Secrets provider's versions don't say who wrote them
  (T001). When a Secret's value moves without a write through Serendip,
  `status.lastWrittenBy` is:
  - `workload` when some identity was given write access to the
    Secret (Secrets Officer), even if an operator wrote it with
    OpenBao's root token;
  - unknown (no writer) when no identity may write it.

  Which Secrets an identity may write is kept in memory by the
  Deployment reconciler's passes. After a restart of `serendipd`, until
  each identity's first pass (at most one resync, 30 s), a workload's
  write is still noticed, but its writer shows as unknown.
- **Why accepted:** the label never claims more than "not through
  Serendip, and a workload could have". `core/resource`'s
  `WriterWorkload` says so. The opt-in audit (T011) names the principal
  from OpenBao's own audit entries.
- **Narrowed by T011 (2026-12-13):** with the audit on, the writer comes
  from OpenBao's audit entry for the write: a workload's names its
  principal, and any other caller clears the label. While the audit is
  off, or when the entry can't be found (RP-226), the inference stands.
- **Revisit:** if the audit should be on by default.

## RP-224 — Every value version Serendip didn't record counts as a write

- **Kind:** behaviour. **Status:** Decided, 2026-12-13 (spec 036 T010; a
  change to plan decision 14, confirmed by the user the same day).
- **What:** each pass reads a Secret's value version (OpenBao's KV
  metadata, no value) instead of checking that the value exists: one
  GET either way. Any version other than the one Serendip recorded is a
  write it didn't make. Then `lastSyncedAt` moves and the value's users
  are woken, so spec 026 variables roll and secret files report the
  change. The plan polled only Secrets a workload may write, with an
  extra GET.
  - **Covered too:** an operator writing straight to OpenBao, and a
    Serendip write whose status update was lost (RP-014). Each now
    reaches the value's users; before, neither did.
  - **No value** (deleted outside Serendip) keeps the recorded version,
    so a value written again is still noticed.
  - **A write whose answer has no version** reads the version once.
- **The upgrade:** the first pass after the upgrade records each
  Secret's version and provider path in one status write (one audit row
  per Secret). A value Serendip wrote before (`lastSyncedAt` set, no
  version) is the baseline: `lastSyncedAt` stays and nothing rolls.
  - On kind, both Secrets got one write and nothing rolled,
    `payments-api`'s secret variables included
    (`specs/036-workload-identity/testdata/t010-live.txt`).
  - A workload's write between the upgrade and that first pass would be
    taken as the baseline. That needs a Secrets Officer grant from
    before the upgrade, which no release has.
- **Revisit:** if an outside write should not roll the users (then roll
  only for Secrets an identity may write).

## RP-225 — The workload audit records every caller

- **Kind:** performance, cost. **Status:** Accepted, 2026-12-13 (spec 036
  T011; the user chose to accept and measure).
- **What:** OpenBao 2.7 has no audit filter: Vault's `filter` and
  `exclude` are Enterprise-only, and no OpenBao option leaves out a path
  or a caller. With the audit on, OpenBao logs a request line and a
  response line for every call. That includes Serendip's own calls:
  - the metadata read of each Secret every 30 s;
  - the identity reconciler's reads;
  - its reads of values to deliver them.
  - **On kind** (4 Secrets, 2 identities, 2026-12-13): 171 lines in
    206 s, so 50 lines/min, 74 KiB/min, about 100 MiB a day raw. 160 of
    the 171 lines were Serendip's (root), 8 the workloads', and 3 had no
    token (`specs/036-workload-identity/testdata/t011-live.txt`). The
    lines reach the container log (rotated by the kubelet) and, with the
    logs package, OpenObserve, which compresses them.
- **Why accepted:** it's off by default and opt-in. Key Vault's
  diagnostic logs also record every caller. A Secret's access log reads
  only answers on its value path, so the 30 s metadata checks don't
  crowd it.
- **Measured on the L480 (spec 036 T014,** 3 × 500 reads each way): a
  read costs 3.9 KB of log (a request and a response line), +0.50 ms of
  OpenBao CPU (5.29 to 5.79 ms) and about +2.2 ms of latency (21.6 to
  23.8 ms). The rounds spread as much as the difference, so the log
  volume is the sure cost: a file refreshing every 2 m is about 115 KB
  an hour per mounted Secret, before Serendip's own checks
  (`specs/036-workload-identity/testdata/t014-live.txt`).
- **Revisit:** if the logs store fills or the audit is left on for long.
  The options are: the logs package's collector drops OpenBao lines that
  aren't a workload's, or Serendip checks Secrets less often while the
  audit is on.

## RP-226 — The audit names a write's writer only while OpenBao's recent log holds it

- **Kind:** honesty of status. **Status:** Accepted, 2026-12-13 (spec 036
  T011).
- **What:** when a pass notices a write Serendip didn't make and the
  audit may be on, the Secrets provider reads OpenBao's container log
  of the last 10 minutes (`pods/log` through the API server). It looks
  for the answer to the write that made the noticed version. That's one
  log read per noticed write, not one per pass. The writer isn't found
  when:
  - OpenBao restarted between the write and the pass;
  - `serendipd` was down for more than 10 minutes;
  - the line wasn't readable yet, in the moment between OpenBao storing
    the write and logging its answer.

  Then the inference of RP-223 stands. The version is recorded, so the
  log isn't read again for that write.
- **Why accepted:** rare, and the entry is still in OpenObserve, where
  the Secret's access log reads it.
- **Revisit:** if writes are often noticed late.

## RP-227 — With the audit on, OpenBao refuses requests if it can't write its log

- **Kind:** availability. **Status:** Accepted, 2026-12-13 (spec 036
  T011).
- **What:** OpenBao refuses a request when every audit device fails to
  log it. The workload audit is the only device, and it writes to stdout.
  If the container runtime can't take the log (a full node disk, say),
  every Secrets call fails while the audit is on: Serendip's own, and
  every pod's.
- **Why accepted:** stdout rarely fails, and a full disk breaks the node
  anyway. Turning the audit off removes the device.
- **Revisit:** if a second device (a `discard` fallback) becomes
  possible without losing entries silently.

## RP-228 — A Secret's access log holds only answers on its value path

- **Kind:** completeness. **Status:** Accepted, 2026-12-13 (spec 036
  T011).
- **What:** `GET /v1/secrets/{id}/accesslog` matches OpenBao's answers on
  the Secret's value path only (KV v2's `data/`). Two things are left
  out:
  - calls on its other KV paths: metadata, `destroy/`, and deleting
    versions;
  - OpenBao's request lines.

  Both are in OpenBao's log and in OpenObserve. Entries last as long as
  the logs package keeps logs (3 days by default), and go with it when
  it's removed.
  - **Who:** a call with OpenBao's root token shows as `serendip`, since
    that's Serendip's credential. An operator using it directly looks
    the same.
  - **The answer says whether the audit records now** (`audit.state`:
    `on` with `since`, `off` or `unknown`), so an empty list isn't
    taken for "nobody read it".
- **Why accepted:** workloads are granted only the value path. Refused
  attempts on it are listed as `denied`. Serendip's metadata checks
  would otherwise crowd the answer (RP-225).
- **Revisit:** if Log Readers need workloads' refused attempts on other
  paths.

## RP-229 — The network policy lets in any pod that carries the identity label

- **Kind:** security (defence in depth). **Status:** Accepted,
  2026-12-13 (spec 036 T012; plan decision 7).
- **What:** on Cilium, a CiliumNetworkPolicy on OpenBao's pod lets in
  port 8200 only from these sources:
  - the API server, the host and other nodes (serendipd's proxy hop and
    the kubelet);
  - the secret-files package's namespace;
  - pods labelled `serendip.dev/identity: "true"`, in any namespace.

  The label is self-asserted. Anyone who may create a pod can set it and
  reach OpenBao's port, though not sign in. A pod on the host network
  counts as the host, so it's let in too.
- **What holds it:** reaching the port grants nothing. A sign-in needs a
  token of the exact ServiceAccount, namespace and audience an
  identity's role binds, and the role grants only that identity's
  Secrets. Everything is over TLS. Live on K3s 1.36 with Cilium 1.20.5
  (T012): an unlabelled pod timed out. With the policy deleted, the same
  pod, which ran as the bound ServiceAccount, signed in and read: the
  role, not the label, is the gate.
- **Revisit:** if Cilium can match a ServiceAccount the platform alone
  controls, or if a Kubernetes admission rule should stop pods outside
  an identity from setting the label.

## RP-230 — The network policy is applied when serendipd starts, not repaired in between

- **Kind:** drift. **Status:** Accepted, 2026-12-13 (spec 036 T012).
- **What:** the OpenBao deployer applies the policy, like all its other
  objects, when the Secrets setup runs: at serendipd's start, and again
  only if that setup failed. A policy deleted by hand stays deleted until
  the next start. Pods without an identity can then reach OpenBao's
  port, though not sign in (RP-229). The network layer is also read only
  then: a cluster that moves to Cilium gets the policy at the next
  start.
- **What holds it:** `GET /v1/secrets/status` reads the policy on every
  call, so `podAccessRestricted` turns `false` as soon as it's gone.
  Restarting serendipd applies it again (T012: back within 1 s).
- **Revisit:** when the Secrets capability joins the foundations
  re-ensure loop (spec 014 plan decision 2), the policy goes with it.

## RP-231 — One resourceVersion covers spec and status, so a status write can refuse an edit as a conflict

- **Kind:** behaviour. **Status:** Accepted, 2026-12-13 (spec 036
  T013); the console retries.
- **What:** the store keeps one `resourceVersion` per resource, and a
  reconciler's status write moves it as a spec write does. A client that
  sends the version it read (as every console form and the CLI's update
  do) gets 409 if a status write lands in between, though nobody changed
  what it edits. Spec 036 makes this likelier: a rolling Deployment's
  `IdentityReady` and `SecretFilesDelivered` change within seconds. In
  T013's console check, saving a Deployment's form 3 s after its last
  save answered 409 "Someone changed this since you opened it".
- **What holds it:**
  - The console's Deployment and Component forms write through `putSpec`
    (`ui/src/lib/specWrite.ts`). On a 409 it reads the resource again,
    and when the stored spec is still the one the form opened, it sends
    the same change once more on the fresh version. A changed spec keeps
    the 409.
  - The CLI reads and writes within milliseconds, so it rarely meets
    one. When it does, it prints the server's words and exits 6
    (conflict). Running the command again reads afresh.
- **Why accepted:** a version for the spec alone (Kubernetes'
  `metadata.generation`, checked by `If-Match`) changes the store and
  every handler's update. The console was where people met it.
- **Revisit:** with the Terraform/OpenTofu provider (after GA), whose
  applies read and write resources that reconcilers are busy with. Then
  add a spec generation and let writes check it.

## RP-232 — Turning the workload audit on or off takes effect up to about a minute and a half later

- **Kind:** behaviour. **Status:** Accepted, 2026-12-13 (spec 036 T014).
- **What:** the switch (`PUT /v1/secrets/settings`) writes OpenBao's
  `audit.hcl` into its ConfigMap. The provider sends `SIGHUP` only once
  the kubelet has updated the mounted file. On the L480, on took 15 s
  and off took 81 s, and entries kept being written until then. On kind
  (T011) it took about 60 s.
- **What holds it:** `WorkloadAuditApplied` stays Pending ("waiting
  for the kubelet to update OpenBao's configuration file") until OpenBao
  lists, or no longer lists, the device. A Secret's access log answers
  `audit.state` from that condition, with `since` when it took effect,
  so nobody reads the delay as the audit being on or off.
- **Why accepted:** OpenBao 2.7 refuses `sys/audit` writes, so the
  device must be declared in its config (plan decision 15). A restart
  to load it at once would bring OpenBao back sealed.
- **Revisit:** if people need the audit to stop at once, for example for
  cost. A shorter kubelet `syncFrequency` would shorten it for every
  ConfigMap on the node.

## RP-233 — Anyone who can change what a Deployment runs can read every Secret its identity can read

- **Kind:** security. **Status:** Accepted, 2026-12-14 (spec 036 plan,
  "Risks to register"; spec item 8).
- **What:** a workload identity's access belongs to whatever code its
  pods run. Anyone who may write the Component (its image or source) or
  the Deployment (its release, configuration or secret files) can make
  it run code that prints a mounted file or fetches every Secret the
  identity reaches. Naming a Secret in a secret file needs no Secrets
  role from the person, so a Contributor can point a file at any Secret
  in reach and see it delivered if the identity holds a role there.
- **What holds it:**
  - The identity reads only what its role assignments grant, and making
    one needs User Access Administrator or Owner at the scope (403,
    audited).
  - It holds only Secrets User or Secrets Officer, and only in its own
    Project's reach (RP-199).
  - Secret variables keep spec 026's rule: naming one needs the
    person's own value-read permission.
- **Why accepted:** it's Azure's model. An App Service's managed
  identity reads what it's granted, and anyone who can deploy to the app
  can use it. `authorization.md` says so, and advises assigning at the
  Secret.
- **Revisit:** if people need a Deployment's writers kept apart from
  its readers, for example a check that the writer could read the
  Secrets a new file names.

## RP-234 — Workloads' reads and writes of values aren't in Serendip's audit log

- **Kind:** audit. **Status:** Accepted, 2026-12-14 (spec 036 plan,
  "Risks to register"; spec Out).
- **What:** a workload reads or writes a value straight through
  OpenBao's API, past Serendip, so Serendip's audit log never sees it.
  - OpenBao records it only while an Owner keeps the workload audit on.
    It's off by default.
  - The entries are kept only while the logs package keeps logs (3 days
    by default), and go with it when it's removed (RP-228).
  - A write is still noticed (RP-224): the Secret's status and the
    Deployments using it change. But without the audit, who wrote it is
    inferred (RP-223).
- **Why accepted:** it's Azure's model. Key Vault's `SecretGet` and
  `SecretSet` entries appear only once diagnostic logs are turned on,
  and land in Log Analytics, not the activity log. Recording every
  workload read in Serendip's own store would mean a read path through
  Serendip, which the spec rules out.
- **Revisit:** if a compliance need asks for workload access to be kept
  as long as Serendip's own audit log, for example by copying the
  audit's entries into it.

## RP-235 — A delete removes the role assignments at its scope without their being reviewed

- **Kind:** behaviour. **Status:** Accepted, 2026-12-19 (bug #549).
- **What:** `Store.Delete` removes the role assignments scoped to
  anything it removes, the target or cascaded, in the same transaction.
  They're not in the blast radius a reviewer saw or that a waiting
  Approval pins, and they need no permission of their own. Someone who
  may delete a Project removes the access people had there, whoever
  granted it.
- **What holds it:**
  - Each removal has its own audit row (the delete's actor and policy
    decision) and `Deleted` event, and the executed Approval lists them
    after the resources, with their last spec.
  - An assignment at a scope that's gone grants nothing: resource IDs
    are chosen by the server (UUIDv7), never re-used.
- **Why accepted:** it's Azure's model. A role assignment is an
  extension resource of its scope and goes with it, and deleting a
  resource group doesn't ask for `roleAssignments/delete`. Pinning them
  in the review would let any new assignment at the target make a
  waiting delete stale.
- **Revisit:** if people need to see the access a delete removes before
  they approve it, for example as a count in the delete's preview.

## RP-236 — The startup sweep removes assignments at missing scopes without a person's review

- **Kind:** behaviour. **Status:** Accepted, 2026-12-19 (bug #549).
- **What:** at every start `serendipd` removes the role assignments
  whose scope no longer exists (left by deletes before bug #549's fix),
  under one Approval decided by policy, as `serendipd` (interface
  `startup`). With none it records nothing.
- **Why accepted:** they grant nothing, and the clean-up follows spec
  036's removal of assignments to a principal that's gone (RP-202): one
  policy-decided Approval names them, and each has its audit row.
- **Revisit:** if a scope can ever exist outside the `resources` table,
  since the sweep would then remove live access.

## RP-237 — A Component writer learns a Volume's size in an Environment they can't read

- **Kind:** security. **Status:** Accepted, 2026-12-19 (spec 032 T004).
- **What:** changing a declared volume's size is refused (422) once an
  Environment has that Volume, and the refusal gives its current size.
  Someone who may write the Component but not read that Deployment sees
  the size. The Deployment itself isn't named to them.
- **Why accepted:** the volume's name is the writer's own, and without
  the size they can't tell what to set back.
- **Related:** a Volume kept after an undeploy doesn't stop the Component
  changing. The next deploy is refused until `overrides.volumes` gives
  the size it has, or the Volume is deleted.
- **Revisit:** if a Volume's size ever becomes sensitive.

## RP-238 — Deleting a Volume can wait on the cluster, and trusts the storage provider in use

- **Kind:** behaviour. **Status:** Accepted, 2026-12-19 (spec 032 T005).
- **What:** a deleted app Volume's Approval is Verified only when the
  cluster no longer has its storage. That waits for as long as a pod uses
  it, its node is away, or the storage class keeps volumes (`Retain`).
  The log says which volume is kept; the Approval says only "left to
  clean up". A provider that can't make apps' volumes has nothing to
  remove, so storage made by an earlier provider would be missed.
- **Why accepted:** waiting is the honest answer while the data exists.
  Only one storage provider exists today.
- **Update 2026-12-20:** the replicated storage package (T015) is a second
  one. Both make ordinary claims in the cluster, found by the Volume's ID, so
  one clean-up removes either's.
- **Revisit:** if a provider's storage isn't a claim in the cluster: clean-up
  must then ask the one that made it.

## RP-239 — An app's empty namespace can outlive its last volume

- **Kind:** behaviour. **Status:** Accepted, 2026-12-19 (spec 032 T006).
- **What:** undeploying keeps the namespace while it holds a claim, and
  the last Volume's clean-up removes it. If the Approval's copy of that
  Volume's spec can't be read, or someone else's claim is in the
  namespace, the empty namespace stays until another Volume in that
  Environment is deleted, or the Application is.
- **Why accepted:** the other choice risks deleting data. An empty
  namespace runs nothing.
- **Revisit:** if empty namespaces are ever found left behind.

## RP-240 — Deleting an app's pod by hand can briefly run two on one volume

- **Kind:** reliability. **Status:** Accepted, 2026-12-19 (spec 032 T002,
  T006).
- **What:** a Deployment with a volume stops its old pod before starting
  a new one when it changes. When someone deletes the pod itself with
  `kubectl`, Kubernetes starts the next one at once, on the same node,
  while the old one uses its grace period. Both can write. The Longhorn
  trial saw 4 s of it, and an app that rewrites its file at start undid
  the old pod's last 38 records.
- **Why accepted:** it's how Kubernetes replaces pods. Serendip never
  deletes one: it only evicts from a cordoned node, where the next can't
  start. The access mode that prevents it (`ReadWriteOncePod`) needs a
  CSI driver, which the local-path volumes don't have.
- **Revisit:** if Serendip ever offers a restart button, which must roll
  the Deployment, not delete pods; or with a CSI storage provider.

## RP-241 — Longhorn is kept although it missed its idle marks

- **Kind:** performance. **Status:** Accepted by the user, 2026-12-19
  (spec 032 T002).
- **What:** in the trial, one node of three used 506 MiB and 4.5% CPU
  more with Longhorn installed and idle. The marks were 400 MiB and 3%.
  Some of the memory may be the cluster's own growth
  (`profiles/small-3/bench/longhorn/README.md`).
- **Why accepted:** it's optional and off by default, so only a cluster
  that installs it pays. It needs 3 nodes, so a single laptop never does.
  In return, apps came back by themselves from 10 node losses of 10, with
  no saved data lost.
- **What keeps it honest:** the install preview shows the measured cost,
  local storage stays the default, and it can be uninstalled (T015, T017).
- **T015** (2026-12-20) ran on cloud VMs again and measured the peak: 578
  MiB and 1402 millicores on the worst node, while a copy is made again.
- **Revisit:** on three real nodes, or on a new Longhorn version.

## RP-242 — A vault is checked from serendipd, not from where backups run

- **Kind:** behaviour. **Status:** Accepted, 2026-12-19 (spec 032 T008).
- **What:** `serendipd` makes the check itself, from its own machine. A
  backup runs in a pod, which can be on another node, behind a network
  policy, or use another DNS server. So a vault can be `Ready` while a
  backup can't reach it. The reverse is possible too.
- **Also:** Serendip refuses the cluster's own node, pod and Service
  addresses. It can't tell when an outside address leads back to the
  cluster through a router or proxy, and the vault's status says so.
- **Why accepted:** a check in a pod would start a container each time,
  and every backup reports its own failure (T009).
- **Revisit:** if backups fail against vaults that are `Ready`.

## RP-243 — A vault's check can hold the reconcile engine for 8 seconds

- **Kind:** performance. **Status:** Accepted, 2026-12-19 (spec 032 T008).
- **What:** the engine handles one resource at a time, and an address that
  never answers uses the check's whole 8 s. A failing vault is checked
  every 5 minutes, so one can take up to 3% of the engine's time. A good
  one took 26 ms on the desktop and is checked once a day.
- **Why accepted:** an install has one or two vaults. A goroutine for this
  needs a measured reason (`core/reconcile/CLAUDE.md`).
- **Revisit:** if an install has many vaults, or other resources are seen
  waiting.

## RP-244 — Anyone who may read Secret values at "/" can read a backup key

- **Kind:** security. **Status:** Accepted, 2026-12-19 (spec 032 T008).
- **What:** Serendip shows a vault's encryption key once, but backups need
  it, so it stays in a Secret. Secrets User or Secrets Officer at `/` can
  read that Secret's value again. The key alone isn't enough: the store's
  credentials are needed too.
- **Why accepted:** those roles already read every Secret. A key kept only
  by its owner would mean no scheduled backups.
- **Revisit:** if Secrets get per-Secret deny rules.

## RP-245 — An app stopped for a backup stays down while serendipd does

- **Kind:** behaviour. **Status:** Accepted, 2026-12-19 (spec 032 T009).
- **What:** only `serendipd` starts an app again after its backup. If it
  stops during the copy, the app stays down until it's back, past the
  30-minute deadline too.
- **Why accepted:** nothing of Serendip's runs in the cluster that could
  do it (constitution 4), and the first pass after a
  restart starts the app. A person can also scale it by hand.
- **Also:** whoever asks for the backup must be allowed to change the
  Deployment when they ask. That isn't checked again when the app is
  stopped, which can be later if another backup is running.
- **Also:** an app a person had already scaled to 0 isn't held. It's looked
  at every few seconds during the copy, so one started and stopped again in
  between goes unseen, and the backup says `consistent: true`.
- **Revisit:** when the control plane runs on several nodes.

## RP-246 — Any pod in an app's namespace can read a running backup's Secret

- **Kind:** security. **Status:** Accepted, 2026-12-19 (spec 032 T009).
- **What:** a backup's Job has to run in the app's namespace, where the
  claim is. The store's credentials and the vault's key are in a Secret
  there for as long as the Job runs, and they reach every Project's
  backups in that vault. Apps get no API token, so they can't read it
  themselves, but someone with Kubernetes rights in that namespace can.
- **Why accepted:** a claim can only be mounted in its own namespace. The
  Secret is removed as soon as the backup ends.
- **Revisit:** if Projects get their own Kubernetes access, or a vault per
  Project is wanted.

## RP-247 — A backup policy keeps the rights of whoever saved it

- **Kind:** security. **Status:** Accepted, 2026-12-19 (spec 032 T010).
- **What:** saving a policy checks that the person may use the vault and
  stop the app. Its backups then run for as long as the policy does, also
  after that person loses those rights or leaves.
- **Why accepted:** a schedule that stops when someone leaves is how data
  is lost. Azure's backup policies work the same way. The policy names who
  saved it, and each stop has its own Approval naming the policy.
- **Revisit:** with access reviews.

## RP-248 — Lowering `keep` deletes backups without asking again

- **Kind:** data loss. **Status:** Accepted, 2026-12-19 (spec 032 T010).
- **What:** a policy changed from 30 to 1 deletes 29 backups in the next
  minutes. Nobody is asked, and they can't be got back.
- **Why accepted:** it's what `keep` means, and Azure does the same. Only a
  person who may delete backups can save such a policy, every delete has its Approval and audit row, and
  the newest good backup always stays.
- **Revisit:** a soft delete (Azure keeps deleted backups for 14 days), or
  a warning in the console with the number (T013).

## RP-249 — Deleting a backup takes away every lock in its repository

- **Kind:** correctness. **Status:** Accepted, 2026-12-19 (spec 032 T010).
- **What:** before a Job works on a volume's backups it removes all locks,
  since Serendip runs one Job at a time there. Someone using restic by hand
  on the same repository, or a second Serendip with the same store, isn't
  seen. A restore by hand can fail halfway if a delete runs then.
- **Why accepted:** without it, one killed Job would block every later
  backup. The repository's path has the volume's ID, so two installs don't
  share one.
- **Revisit:** if reading the vault by hand becomes a documented step for a
  platform that's still running. Turning the policy off first avoids it.

## RP-250 — A vault that's gone for good waits a day to be deleted

- **Kind:** behaviour. **Status:** Accepted, 2026-12-19 (spec 032 T010).
- **What:** deleting a backup needs its vault. If the store never comes
  back, the deletes keep failing, and the vault can't be deleted until they
  are a day old. After that it can, and the files, if there are any, stay
  in the store with nothing said but a line in the log.
  The tries have no limit: one Job every 15 minutes, with the reason on the
  Approval and in the log, but no alert.
- **Why accepted:** deleting the vault at once would usually leave the files
  behind, and never would keep a dead vault for ever.
- **Revisit:** if the console shows deletes that are waiting.

## RP-251 — Every policy and volume reads the list of all backups

- **Kind:** performance. **Status:** Accepted, 2026-12-19 (spec 032 T010).
- **What:** each resync (30 s) reads all RecoveryPoints once per policy and
  once per app volume. Reading 1,000 took 15 ms on the dev machine. Ten
  volumes that keep 30 backups cost about 0.3% of one core, and ten that
  keep 365 about 4%.
- **Measured on the L480** (2026-12-20, T018, `BenchmarkRecoveryPoints`):
  13.8 ms for 1,000 and 1.3 ms for 100, with 4.3 MB allocated for 1,000.
  The T470 wasn't measured.
- **Why accepted:** the usual case is small, and the store filters every
  list in Go.
- **Revisit:** above about 1,000 backups:
  an index on the volume's ID, as Approvals have on their target.

## RP-252 — An app with several volumes can't restore one while its node is down

- **Kind:** limitation. **Status:** Accepted, 2026-12-19 (spec 032 T011).
- **What:** local storage ties an app's volumes to one node, so a restored
  one must go where the others are. If that node is gone, the restore waits
  and then fails as `NotStarted`.
- **Way out:** undeploy, delete the app's Volumes, and restore each into a
  new one.
- **Revisit:** with replicated storage (T015), or if someone meets it.

## RP-253 — What an app writes during a restore is lost

- **Kind:** trade-off. **Status:** Accepted, 2026-12-19 (spec 032 T011).
- **What:** the app runs on its old data while the new storage fills, so it
  can accept writes that the restore then replaces.
- **Why accepted:** the alternative stops the app for the whole copy. Those
  writes would be replaced anyway: everything since the backup is. The
  approval says so.

## RP-254 — A restore needs room for both copies

- **Kind:** cost. **Status:** Accepted, 2026-12-19 (spec 032 T011).
- **What:** the old storage stays until the app is ready on the new one. If
  the app never gets ready, both stay, and each further try adds one.
- **Why accepted:** until the app runs, the old data may be the only good
  copy. Once the app is ready, all of it is deleted; so it is when the Volume
  is deleted.
- **Revisit:** if disks fill up from it: a command that drops the old copy.

## RP-255 — An incomplete backup can stay in the vault

- **Kind:** risk. **Status:** Accepted, 2026-12-20 (spec 032 T014).
- **What:** the backup tool keeps a backup that missed files, and nothing in
  the vault marks it. Serendip deletes it again at once. If that fails three
  times, or the Job is killed in between, it stays. Its record is `Failed`,
  but a search from a new install would list it as a good one.
- **Why accepted:** it needs unreadable files and a failing vault within the
  same minutes. The failed record says so when the delete failed.
- **Revisit:** if the tool can mark a finished backup without rewriting it.

## RP-256 — Two installs on one vault prefix

- **Kind:** risk. **Status:** Accepted, 2026-12-20 (spec 032 T014).
- **What:** a backup's Job removes any lock it finds, since Serendip runs one
  at a time per volume. A second live install on the same prefix breaks that
  for volumes both work on: one deleting a found backup while the other
  backs the same volume up could damage it.
- **Why accepted:** new backups go under the new install's own volume IDs, so
  only deleting found backups touches the old ones. A search removes no lock.
  `operations.md` says the old install must be gone.
- **Revisit:** if people ask to share a vault: an install's mark in it.

## RP-257 — What a search shows

- **Kind:** risk. **Status:** Accepted, 2026-12-20 (spec 032 T014); for good,
  2026-12-28 (spec 035 plan decision 19).
- **What:** without `--volumes`, a search records every Project's backups in
  the one chosen, and its readers see the names the others had. The names are
  also in the Job's log on the cluster, encoded but not encrypted, until the
  search ends (a minute or so).
- **Why accepted:** only an Owner of the platform or the vault can search, and
  the console makes them tick the volumes. Reading that log takes access to
  the cluster itself.
- **Revisit:** only if someone below an Owner of the vault may search, or the
  Job's log is kept after the search.

## RP-258 — A replicated volume isn't an empty directory

- **Kind:** behaviour. **Status:** Accepted, 2026-12-20 (spec 032 T015).
- **What:** it's a filesystem of its own, so its top directory has
  `lost+found`. A database that insists on an empty directory refuses to start
  there, where a local volume would do.
- **Why accepted:** mounting a folder inside it would hide it, but a backup
  then holds paths a restore to local storage wouldn't match, and the app sees
  the same thing on most clouds' disks. The docs and the command's help say
  to use a folder inside it.
- **Revisit:** when the PostgreSQL package is built.

## RP-259 — The app's group gets a replicated volume's files

- **Kind:** behaviour. **Status:** Accepted, 2026-12-20 (spec 032 T015).
- **What:** an app that isn't root can write only through a group the cluster
  gives the volume (`fsGroup` 64032). When the top directory isn't that
  group's, such as after a restore, the cluster gives it every file, and adds
  group read and write to their modes. A program that checks for private
  files (an SSH key, Postgres's data directory) can refuse them.
- **Why accepted:** Longhorn can't make a filesystem open to everyone
  (tried), and running a root step before each app is worse. It happens only
  when the top directory's group is wrong, not at every start.
- **Revisit:** if an app fails on it: let a volume name its own group.

## RP-260 — Copies share the node's system disk

- **Kind:** performance. **Status:** Accepted, 2026-12-20 (spec 032 T015).
- **What:** the package keeps copies in `/var/lib/longhorn`. Unless someone
  mounted a disk there, they share the system disk with etcd, and a busy
  volume or a rebuild slows the cluster.
- **Why accepted:** small nodes often have one disk. The preview says so, 30%
  of the disk is left to others, and one copy is rebuilt at a time per node.
  The trial's 10 GB rebuild didn't change etcd's leader.
- **Revisit:** on the real nodes, whose disks are slower than a cloud's.

## RP-261 — Replicated volumes can't grow

- **Kind:** limit. **Status:** Accepted, 2026-12-20 (spec 032 T015).
- **What:** Longhorn can grow a volume. Serendip doesn't offer it, so a larger
  one takes a backup and a restore, as with local storage. Unlike local
  storage, a full one stops the app's writes.
- **Why accepted:** the spec doesn't ask for it, and the size is a real limit
  the app was given.
- **Revisit:** when someone's volume fills up.

## RP-262 — Nodes keep their replicated storage setup

- **Kind:** behaviour. **Status:** Accepted, 2026-12-20 (spec 032 T016).
- **What:** removing the replicated storage package leaves `iscsid` running on
  each node, with its kernel module and two small settings files. The agent
  also doesn't install `open-iscsi`: a node without it fails its step, with
  the command to run.
- **Why accepted:** something else on the machine may use `iscsid` by then,
  and stopping it would cut that off. Installing packages would need the
  network and the distribution's own lock, for a package Ubuntu Server has.
- **Revisit:** when a node that isn't Ubuntu Server joins.

## RP-263 — A rejected storage plan can be asked again

- **Kind:** behaviour. **Status:** Accepted, 2026-12-20 (spec 032 T016).
- **What:** the plan that prepares nodes names the healthy ones only. If a
  node's health changes, the plan is superseded and a new one asks again, even
  after a person rejected the first. An approved plan that hasn't started is
  replaced too.
- **Why accepted:** with a lost node in it, the plan would stop there. Nothing
  runs without a new approval, and a person who doesn't want it can remove the
  package.
- **Revisit:** if someone is asked again and again.

## RP-264 — A drain waits for volumes' copies, for hours if it must

- **Kind:** performance. **Status:** Accepted, 2026-12-20 (spec 032 T017).
- **What:** draining a node with replicated volumes copies their data to other
  nodes first, even for a short reboot. At 100 Mb/s, 100 GB takes over 2 hours.
  It goes on while a copy is being made, up to 12 hours, and stops after 10
  minutes without one. A copy that's scheduled but never starts counts as being
  made, so only the 12 hours end that.
- **Why accepted:** the spec asks for copies to move first, and a volume down to
  one copy during a reboot is what the package is there to prevent. For a quick
  reboot, cordon the node instead.
- **Revisit:** on the real nodes' slower links; a "leave the copies" drain could
  be offered for maintenance.

## RP-265 — A removed machine keeps its copies' files

- **Kind:** behaviour. **Status:** Accepted, 2026-12-20 (spec 032 T017).
- **What:** the removal leaves `/var/lib/longhorn` on the machine's disk: empty
  after a drain, with data on a dead machine or one whose last copy was
  acknowledged. The `Removed` condition says so, and nothing deletes it.
- **Why accepted:** a dead machine can't be reached, and for an acknowledged
  last copy that folder is the only way back from a mistake.
- **Revisit:** if machines are often reused: offer the clean-up as an agent
  operation with its own Approval.

## RP-266 — A drain restarts two of the storage package's pods past their budgets

- **Kind:** behaviour. **Status:** Accepted, 2026-12-20 (spec 032 T017).
- **What:** the package runs one `csi-attacher` and one `csi-provisioner`, each
  with a disruption budget that always wants one running. No eviction can move
  them, so a node with either never finished draining (found live). A drain or
  removal now deletes them, and their Deployments start them elsewhere within
  seconds. Meanwhile attaching or making a volume waits.
- **Why accepted:** they hold no data. Two of each would raise the idle cost of
  a package that already misses its marks (RP-241). The pods that do hold data,
  the instance managers, are never deleted.
- **Revisit:** with a new Longhorn version: its budgets or pod names may change.

## RP-267 — An unattached volume stays at one copy after a node is lost

- **Kind:** limit. **Status:** Accepted, 2026-12-20 (spec 032 T017).
- **What:** when a node dies, Longhorn makes the lost copies again only for
  volumes in use. One that no app uses stays at "1 of 2" until an app starts
  with it, or its remaining node is drained. The volume's status says so.
- **Why accepted:** the status is honest, and a drain or removal of the node
  with that copy still moves it or stops. Longhorn's offline rebuilding
  setting would attach such volumes by itself, which wasn't tried.
- **Revisit:** if unattached volumes are kept for long: try that setting.

## RP-268 — A backup keeps a core busy while it runs

- **Kind:** performance. **Status:** Accepted, 2026-12-20 (spec 032 T018).
- **What:** on the L480 a first backup of 1 GB used 154 s of CPU in 156 s:
  about one of its 8 threads. The Job asks for 50m and has no CPU limit, so
  it takes what's free. With `stop`, the app was away for up to 168 s. A
  restore of the same files used 65 s of CPU. Only random data was measured,
  and only a first backup: later ones copy just what changed.
  - **A first `stop` backup must fit in 30 minutes,** after which it's
    abandoned and the app starts again. At the L480's pace that's about
    11 GB (an estimate from that one run). A `live` one has 6 hours.
- **Why accepted:** its small request gives apps the CPU first when they
  compete, and a limit would only make the outage of a `stop` backup longer.
  For a larger volume, a first `live` backup copies most of it, and the
  `stop` ones after it only what changed.
- **Revisit:** if someone's `stop` backup runs out of time, if a T470 (4 threads) slows down noticeably during its
  backups, or several volumes share one schedule.

## RP-269 — After a reboot, a running app can read as DeployFailed for 17 minutes

- **Kind:** correctness (upstream, OpenChoreo 1.3.1). **Status:** Mitigated
  (spec 040 T019, 2026-12-30), bug #573, 2026-12-20 (spec 032 T018).
- **What:** on the L480, OpenChoreo's controller started 7 s before its
  data-plane agent had connected. Three of six releases failed about 95 times
  each in those seconds ("no agents found for plane"), and each failure
  doubles the wait for the next try, up to 1,000 s. So they weren't tried
  again until 09:38:55, though the agent was there from 09:22:17. The other
  three, which had failed 9 times, recovered at once.
  - Until then both apps said `DeployFailed` while they ran and served. A
    rule on an app's readiness could fire, and a deploy to them would wait.
  - It isn't about volumes: any app can be hit, by chance.
- **Seen again** on the staging cluster (spec 040 T018, 2026-12-30), before the
  cluster gateway itself listened: "connection refused", 17 minutes.
- **Mitigation:** a failure that only says the cluster couldn't be reached now
  reads as `Progressing`, not `DeployFailed`. Serendip also asks OpenChoreo to
  apply the release now, by a time in the annotation `serendip.dev/apply-again`
  on its RenderedRelease, at most once a minute. A release was applied 2 s after
  such an annotation. The errors are known by their text: a new wording brings the
  old wait back. An outage that lasts over 20 minutes reads as `DeployFailed` again,
  counted from when serendipd first saw it, so also after serendipd restarts.
- **Revisit:** on an OpenChoreo upgrade (the texts, and whether an annotation
  still wakes it), and report it upstream.

## RP-270 — The availability report calls storage local even with replicated volumes

- **Kind:** honesty of status. **Status:** Accepted, 2026-12-20 (spec 032
  T019).
- **What:** `GET /v1/availability` always answers "local, tied to one node"
  for storage. Nothing tells it about replicated volumes
  (`topology.AvailabilityInput.StorageCopies` is never set).
- **Why accepted:** it never claims more than there is. The platform's own
  volumes are local, so the layer as a whole is. Each app volume's
  `status.protection` has its own copies, and no Environment could be `ha`
  anyway while `serendipd` is one instance (RP-171).
- **Revisit:** when platform services can use replicated storage, or if
  someone reads it as their app's volume being local.

## RP-271 — The store's write-ahead log grows while a platform backup copies the store

- **Kind:** performance. **Status:** Accepted, 2026-12-20 (spec 038 T003).
- **What:** `sqlite.Snapshot` reads the store as it was at one moment. Until
  it's done, SQLite can't fold the write-ahead log back into the main file,
  so the log grows by everything written meanwhile.
- **Why accepted:** writes aren't held up (the slowest took 8 ms), and a
  97 MB store is copied in about 0.45 s. The log is used again afterwards.
- **Revisit:** if a store takes many seconds to copy.

## RP-272 — Two new installs can both take the same vault's owner mark

- **Kind:** correctness. **Status:** Accepted, 2026-12-20 (spec 038 T006).
- **What:** the mark is read, then written. Two installs that make their
  first platform backup in the same vault within the same moment can both
  find it free.
- **Why accepted:** the mark is read back after it's written, and before each
  later backup, so the one that lost stops at its next backup. Each install
  has its own repository in the vault, so neither damages the other's.
- **Revisit:** if a conditional write (`If-None-Match`) can be relied on in
  every store that Serendip supports.

## RP-273 — A platform backup's Jobs hold the services' volumes until the upload ends

- **Kind:** availability. **Status:** Accepted, 2026-12-20 (spec 038 T006).
- **What:** each Job keeps its service's volumes mounted until its part is
  uploaded. If the service started again on another machine, it would wait
  for the volume until then.
- **Why accepted:** the platform's own volumes are local to one machine
  (RP-270), so the service always comes back there. A part whose volumes are
  used on two machines is refused before anything is stopped.
- **Revisit:** when platform services can use replicated storage.

## RP-274 — A restore takes the vault's mark before its store is in place

- **Kind:** availability. **Status:** Accepted, 2026-12-21 (spec 038 T012).
- **What:** `serendipd restore` writes the new install's ID as the vault's
  mark (step 8a), then moves the restored store into place (8b). If the
  restore stops between the two and is never run again, the old install, if
  it still runs, writes nothing more to the vault (`TakenOver`), and the new
  one isn't there yet.
- **Why accepted:** the restore is meant for an install that is lost, and its
  journal makes `serendipd` refuse to start until it's run again, which
  finishes it. Moving the store first would be worse: a new install that
  starts while the old one still holds the vault could back up over it.
- **Revisit:** if restores onto a machine whose old install still runs become
  a supported case.

## RP-275 — Paused after a restore still signs people in and repairs the platform

- **Kind:** correctness. **Status:** Accepted, 2026-12-21 (spec 038 T013).
- **What:** "paused" holds everything that acts on apps, sends, or backs up:
  the reconcile engine, alerts, costs, investigations, the networking loop,
  the built-in runner, the agent channel and the startup sweeps, and the API
  refuses writes. A few things still write or act while paused:
  - the platform services' setup and their repairs every few minutes
    (storage, gateway, application platform, Secrets, sign-in), on the
    cluster's own platform components;
  - sign-in, which records the principals it sees, the first administrator's
    Owner assignment, and at start an Owner assignment for each API key that
    has none (spec 017). Removing the assignments of keys this machine
    doesn't configure waits for the resume, so the person can set the
    backup's keys first (found live in T013);
  - each refused write's audit row.
  While paused the agent channel's port is bound but nothing is served, so
  an agent waits until its own timeout, as for a stopped `serendipd`.
- **Why accepted:** a person must be able to sign in to review the restore,
  and the platform must run for that. None of these touch an app, a vault or
  a notification channel.
- **Revisit:** if one of them is found to change what the review shows, or
  if agents need a clear "paused" answer instead of a timeout.

## RP-276 — After a restore, apps built from source wait for their image, and some are built again

- **Kind:** performance. **Status:** Accepted, 2026-12-21 (spec 038 T014).
- **What:** at the resume each source Component that runs is listed with its
  image. Until the build package's registry says the image is there, or a
  Build of the same commit has made it again, the Component has no image and
  its apps aren't deployed. A registry that can't be asked keeps them
  waiting, and the Component's Built Condition says so. A Build that fails
  (the repository or the commit is gone) leaves the apps down, and the
  Condition names the repository, branch and commit; a later successful
  Build, of any commit, ends the wait.
- **Cost:** the time of one Build per source Component before its apps run:
  177 s for T001's small app on kind. The registry's tag list is read whole,
  once per image.
- **Why accepted:** an app deployed before its image is there backs off its
  pulls, and in T001 came back 240 s after its image did. The plan rejected
  backing up images (open question 4). A rebuilt image isn't byte for byte
  the old one, and the review says so.
- **Revisit:** if Builds after a restore take long enough to matter (many
  source Components on a small machine), or if a registry outside the
  cluster is supported.

## RP-277 — An image's progress after a restore isn't audited

- **Kind:** correctness. **Status:** Accepted, 2026-12-21 (spec 038 T014).
- **What:** whether a restored Component's image was found, is being built
  again, or is lost is kept on the restore's record
  (`PlatformRestore.Images`), written by the Component's reconciler with no
  audit row of its own, as a status is.
- **Why accepted:** the decisions behind it are audited: the resume (by the
  person, with the list of images to look for) and each Build it starts
  (`system:auto-build`). The states and their reasons are read in the
  review's `restore.images` and in each Component's Built Condition.
- **Revisit:** if anyone needs the transitions' history and not only the
  current state.

## RP-278 — A restore loses the apps' releases, so a pinned Deployment can't run

- **Kind:** availability. **Status:** Fixed, 2026-12-21 (spec 038 T014a,
  plan decision 13).
- **What:** OpenChoreo's ComponentRelease objects live only in the cluster,
  and the platform backup doesn't hold them. After a restore onto a new
  cluster, a Deployment pinned to a release (a promotion or a rollback)
  stays `Unsupported: release "…" doesn't exist`, and the rollback history
  is gone. An unpinned Deployment runs, under a new release name, because the
  content includes the new cluster's component type. Its image is the same.
- **Found:** T014's live check: `t014-pub`'s pinned Deployment stayed
  `Unsupported`; its unpinned one went from release `…5f25884e2b` to
  `…dc5e799c42`.
- **Fix:** T014a. Each platform backup (format 2) holds every Component's
  releases (`releases.json` in the host part). The restore keeps them in the
  store (`restored_releases`), and after the resume each Component's
  reconciler puts its own back, with their names, content and order
  (`serendip.dev/created`), before its Deployments run. A pinned release
  that doesn't exist, of a Component older than the backup, which the backup
  didn't hold, reads `ReleaseNotRestored`, naming it, and the review lists
  its Deployment (`missingReleases`). A backup of format 1 holds none: its
  pinned Deployments wait that way.
- **Left:** an unpinned Deployment still cuts a release from its Component
  at its first deploy after the restore. That gets a new name only when the
  new cluster's component type differs from the old one's (another Serendip
  build), and its image is the same. The old releases are back beside it.
  Each pinned release's image is rebuilt at its own commit (decision 11),
  but three edges are left:
  - A pinned Deployment still waits while the Component's own image is
    rebuilt or lost, because a Deployment runs only once its Component
    does.
  - A release saved with no image (none recorded) isn't held for one: if
    its image is gone, the pod says so when pulling.
  - A Build that remade a pinned image is never the Component's own. If
    the source later returns to that commit, one more build of it runs.
- **Also:** a failed put shows on the Component (`EnsureFailed`), and a
  platform that can't keep releases refuses them rather than drop them.
  Marking them put isn't audited, as with RP-277.

## RP-279 — Each platform backup reads and keeps every release in full

- **Kind:** performance. **Status:** Accepted, 2026-12-21 (spec 038 T014a).
- **What:** before the stop, a platform backup lists every ComponentRelease
  in the namespace and keeps the content of each that belongs to a
  Component, in memory then in `releases.json`. Each release holds the
  component type's spec (a few KiB), so dozens of Components with long
  histories make a file of a few MiB. The restored store keeps the content
  until each Component's are put back, then lets it go.
- **Why accepted:** it runs once per backup, off the services' outage, and
  it's bounded by the releases kept. The file is encrypted and checksummed
  with the rest of the host part. A release holds a workload's plain
  settings, never a Secret's value: spec 026's values stay in a cluster
  Secret, and only its name reaches the platform's objects, in the binding.
- **Trust:** a restore checks each release names its own Component, not that
  its name matches its content. The file sits beside the store in the same
  encrypted part, so whoever could change it could change the store.
- **Revisit:** if releases pile up (no release is ever removed today), page
  the list or keep only those a Deployment or its history names.

## RP-280 — A replaced install trusts a vault whose mark is gone, and reads the mark before each write

- **Kind:** risk and performance. **Status:** Accepted, 2026-12-21 (spec 038
  T015, plan decision 7).
- **What:** an install that held a vault's mark reads `platform/owner.json`
  before each write there (an app's backup, restore or delete, a platform
  backup or its delete, the vault's check). If the object is gone, it writes
  as before, and its next platform backup writes the mark again. A
  replaced install whose new owner's mark was deleted by hand would take the
  vault back. Each guarded write costs one small GET; once another install's
  mark is seen, the old install stops reading it. An app backup reads it
  twice (before the app stops and before the copy), and a platform backup
  once more on each pass while its parts get ready.
- **Why accepted:** only someone with the vault's write keys can remove the
  mark, and they can as easily delete the backups. Refusing on a missing mark
  would stop every install whose mark was lost for any reason. The GET is
  one request beside a backup's thousands. Caching a clean answer for a few
  seconds would save little and widen the window for a write after a
  takeover.
- **Not guarded:** the search of a vault (spec 032), which lists snapshots
  without a lock and writes nothing.
- **Revisit:** if a vault is ever shared by intent, or a mark is found
  missing in the field.

## RP-281 — One recovery kit opens every Secret and every sign-in

- **Kind:** security. **Status:** Accepted, 2026-12-22 (spec 038, open
  question 3; plan "Risks").
- **What:** the recovery kit holds the vault's store keys and its encryption
  key. A platform backup holds OpenBao's data with its unseal key and root
  token, and ThunderID's data with every password's hash and the signing
  keys. Whoever has the kit and can reach the vault can read every Secret and
  mint tokens that Serendip trusts. Since spec 034 (T017) it also holds the
  internal CA's key, the ACME account's key, the DNS token and an uploaded
  key pair: with them, certificates for `D` that the agents, the CLI and
  browsers trusting the CA accept, and records in the operator's zone.
- **What holds it:** the kit is shown once, to an Owner at `/` who may also
  read the vault's Secrets; Serendip keeps no copy or hash of it, only when
  and for whom it was shown. The docs, the CLI and the console say to keep it
  offline. Rotating a vault key makes the saved kit out of date
  (`RecoveryKitOutOfDate`), though backups already made still open with the
  old key.
- **Why accepted:** a restore from the kit alone is the point (spec item 7).
  Splitting it (Shamir shares, a second key holder) would make a one-person
  install unrecoverable when the one person is the one who lost it.
- **Revisit:** for installs with more than one administrator, or when a key
  service outside the machine (KMS, TPM) is supported.

## RP-282 — A services' stop that doesn't end locks people out

- **Kind:** availability. **Status:** Accepted, 2026-12-22 (spec 038 plan
  decision 4, "Risks").
- **What:** each platform backup scales OpenBao and ThunderID to zero. If
  they don't come back, nobody can sign in and no Secret can be read or
  written.
- **What holds it:** a 2-minute limit, after which the backup fails and both
  are started again; the stop recorded on the backup before it happens; and
  every start of `serendipd` and reconcile pass starting them again when a
  stop is left with no copy under way. Each was killed in T005 and T007: both
  served again 40 to 50 s after a killed `serendipd` came back.
- **Left:** while `serendipd` itself is down, nothing starts them (as
  RP-245).
- **Revisit:** if the services gain a safe online copy (ADR 0032's revisit),
  or `serendipd` gets a standby (RP-171).

## RP-283 — A platform backup's Secrets pass through a pod in the cluster

- **Kind:** security. **Status:** Accepted, 2026-12-22 (spec 038 plan
  decision 3, "Risks").
- **What:** the `host` part (the store, OpenBao's unseal key and root token,
  the admin password, the settings) is sent into a restic Job through the
  Kubernetes API's `exec`, and OpenBao's and ThunderID's files are copied by
  Jobs beside their volumes. For the minute or so of the upload, a cluster
  admin could read them from the pod.
- **What holds it:** they wait in a memory-backed volume, never on a node's
  disk; the Jobs are removed after; no port is opened. A cluster admin can
  already read OpenBao's volume and the admin password Secret.
- **Revisit:** if Serendip ever gives cluster admin to someone it doesn't
  trust with every Secret.

## RP-284 — An old install that comes back keeps running its own cluster

- **Kind:** behaviour. **Status:** Accepted, 2026-12-22 (spec 038 plan
  decision 7, "Risks").
- **What:** an install replaced by a restore elsewhere stops writing to the
  vault once it reads another install's mark (RP-280). Everything else goes
  on: its cluster, its apps, its alerts and notifications, its agents'
  channel. If it can't reach the vault, it doesn't learn it was replaced at
  all, and two Serendips may notify about the same apps.
- **What holds it:** the recovery procedure (`operations.md`, "Recovering from
  a lost machine") says to keep the old machine off, or wipe it, before it
  runs again. Its node credentials were revoked in the restored store, so its
  machines can't join the new install.
- **Why accepted:** stopping a whole install on a vault object it can't
  always read would turn a network fault into an outage.
- **Revisit:** if restores onto new hardware while the old machine may come
  back become common.

## RP-285 — What was removed after a platform backup comes back with it

- **Kind:** security. **Status:** Accepted, 2026-12-22 (spec 038 item 9,
  criterion 8; plan "Risks").
- **What:** a restore puts back the state at the backup's time. A role
  assignment removed, an API key or agent revoked, a person removed or a
  Secret's value rotated after it is back as it was, until someone removes or
  rotates it again. Since spec 034 (T017) that includes the DNS token and an
  uploaded key pair: a token replaced after the backup comes back, so
  replacing one means revoking the old one at the DNS provider too. Since
  spec 040 (T014) it also includes a block and a sign-out everywhere: someone
  blocked since can sign in again, with the password they had then.
- **What holds it:** the restore starts paused, and the review gives the
  backup's time and says to check these before resuming (criterion 8, live
  in T013). A daily schedule keeps the window to a day.
- **Why accepted:** Serendip can't list what it doesn't know: the changes
  after the backup were lost with the machine.
- **Revisit:** if the audit log is ever shipped off the machine, so a restore
  could show what changed after its backup.

## RP-286 — Versions are compared by store schema and backup format, with no release numbers

- **Kind:** compatibility. **Status:** Accepted, 2026-12-22 (spec 038 plan
  decision 8, "Risks").
- **What:** `serendipd restore` refuses a backup whose store schema or backup
  format is newer than its own, or whose OpenBao or ThunderID version is
  newer. Serendip has no release numbers yet, so two builds with the same
  schema and format but different code are taken as the same version.
- **What holds it:** a change the restored data depends on comes with a
  migration or a new backup format; an older backup is brought up to date
  (criterion 10, live in T012).
- **Revisit:** when releases get tags and versions (after v1 GA).

## RP-287 — A platform backup leaves out the cluster's datastore and the machine's own files

- **Kind:** completeness. **Status:** Accepted, 2026-12-22 (spec 038 "Out",
  open question 1).
- **What:** the cluster is made again from Serendip's store, so anything made
  in it by hand with `kubectl` or `helm` is lost, as are logs, metrics and
  traces. On the machine, the kubeconfig and `serendipd`'s service unit aren't
  restored; its settings come back as a file (`restored-settings.env`) that a
  person puts in place, with the machine's own paths and addresses commented
  out. Settings that span lines are left out of the file. The certificates
  themselves are issued again on the new cluster; since spec 034 (T017) the
  Secrets they come from (the internal CA, the ACME account, the DNS token, an
  uploaded pair) are in the backup (RP-328).
- **Why accepted:** a datastore copy would bring back the old machines' names
  and addresses and wouldn't restore onto other hardware. The unit file isn't
  Serendip's to write.
- **Revisit:** with spec 033's setup wizard, which could write the service's
  settings itself.

## RP-288 — A new install whose cluster can't be read starts once without waiting for setup

- **Kind:** safety. **Status:** Accepted, 2026-12-22 (spec 033 T006, plan
  decision 2).
- **What:** on its first start, `serendipd` tells a new install from one that
  predates spec 033 by the store (a Project, a package or a restore) and then
  by the cluster (the sign-in administrator's Secret). If the store is empty
  and the cluster can't be read, or no cluster is configured, it records
  nothing and holds nothing back: that start behaves as before spec 033 and
  installs the platform with the recommended providers. The log says so.
  The next start decides again.
- **Why accepted:** holding back on a failed read would stop an install from
  before spec 033 whose cluster blips at the upgrade, until a person sets it
  up again, which is worse than a new install that skips the wizard once.
  Nothing it installs is outside the defaults the wizard recommends.
- **Revisit:** if a new install is seen to skip setup this way in practice;
  then hold back only when the binary was installed by `install.sh` (its
  marker file).
- **Update, 2026-12-24 (T021, `go-reviewer`):** a first read that fails is
  tried again, four reads 10 s apart (about 70 s at most), before the start
  goes ahead undecided, so an API server still starting at boot no longer
  skips setup (`askAdmin`, `TestDecideSetup`).

## RP-289 — Anyone who can reach a new install can keep its setup locked

- **Kind:** availability. **Status:** Accepted, 2026-12-22 (spec 033 T007,
  plan decision 4).
- **What:** five wrong setup codes in a minute lock setup for everyone, the
  right code included, for 1, 2, 4, 8, then 15 minutes. One lock covers all
  callers, so whoever can reach the console's port before setup can keep
  the owner out by sending wrong codes. Calls without a code count the same
  way. Tries while locked aren't counted or audited, which caps the audit
  rows at five per lock.
- **Why accepted:** the lock is what makes 80 bits enough against guessing,
  and a lock per caller would be beaten by changing address. The window is
  short: `install.sh` binds the console to the machine until setup is done
  (spec 033 Part 0), and the owner holds the machine.
- **Revisit:** if installs are exposed to untrusted networks before setup;
  then lock per source address as well, with the global lock kept for
  spread-out guessing.

## RP-290 — Setup's fit is an estimate from one laptop's idle figures

- **Kind:** performance. **Status:** Accepted, 2026-12-23 (spec 033 T009,
  plan decision 7).
- **What:** the wizard decides which packages fit from idle memory measured
  on the L480 (the platform's 1981 MiB, each package's own figure), against
  the machines' allocatable memory added up, keeping 1 GiB for apps. It's an
  estimate: peaks are higher (a build, a log burst), other hardware differs,
  and on several machines each one past the first is counted at the first
  machine's cluster and network cost (1731 MiB), high for a worker. Memory
  is added up across machines; a package must also fit on the largest one,
  but how the platform itself is spread isn't modelled. The disk shown is each machine's capacity for pods' data, not
  what's free. On a cluster that isn't K3s (kind), the cluster software is
  shown as "can't be told", and left out of the recorded choices.
- **Why accepted:** the figures are measured, not guessed, and the 1 GiB
  headroom absorbs ordinary peaks. A package that fits on paper and not in
  practice is removable, and the cost and alert pages show what it really
  uses after install.
- **Revisit:** with the full test pass after v1 GA (more hardware measured),
  or when a package is refused or let through wrongly on a real install;
  then fit each machine's own share, and read free disk from the kubelet.

## RP-291 — Setup's progress is public while installing

- **Kind:** security. **Status:** Accepted, 2026-12-23 (spec 033 T010,
  plan decision 9).
- **What:** while an install is `installing`, `GET /v1/setup` answers without
  sign-in with each required capability's name, ready flag and reason code
  (`SettingUp`, `SetupFailed`…), and each chosen package's name and Ready
  reason. The backends' messages, which can carry cluster detail, are given
  only to the setup code's holder (`GET /v1/setup/progress`). Confirm also
  holds the chosen password as a Go string (the request body) until the
  request ends; only its byte copy is cleared. The first administrator's
  password is stored for the sign-in service before the confirm's
  transaction: if that then fails, the stored password stays until the
  next confirm replaces it (nothing installs it before the gate opens).
- **Why accepted:** the window is minutes, before anyone else has an
  account; the names are the catalogue's, which the open-source build
  already shows; reasons are fixed codes, never backend text. A Go string
  can't be wiped, and the process holds the password anyway while writing
  it.
- **Revisit:** if a reason ever carries backend text, or the progress is
  shown after `installed`.
- **Also (T021, `go-reviewer`):** each public `GET /v1/setup` while installing
  lists the capabilities and packages from the store, with no rate limit
  beyond the API's hardening. Accepted for the same window, and because
  `serendipd` listens on 127.0.0.1 by default (RP-294). The setup answers
  no longer carry a provider's error text (the machines, what bootstrap
  chose, a restore's 502): it's logged instead.

## RP-292 — The wizard's restore moves the store under a running serendipd

- **Kind:** reliability, security. **Status:** Accepted, 2026-12-23 (spec 033
  T012, plan decision 10).
- **What:** the restore through the wizard runs inside `serendipd`, which
  holds the store open. Its last step renames the open store (and its `-wal`
  and `-shm`) aside and the restored one into place, then `serendipd` exits
  with code 75 and starts again on it. Until it exits, the open handle points
  at the store moved aside, and SQLite removes `<store>-wal` by name when it
  closes: harmless only because the restored store is moved in without a
  WAL file (`PrepareRestoredStore` closes it cleanly). Windows can't rename
  an open file, so the unit tests keep serendipd's open store apart from the
  one moved, and the move under an open store is checked live on Linux only
  (T017). The kit is in serendipd's memory for the restore's length, and the
  restore runs as the setup code's holder: anyone with the code (or root, or
  serendipd's user) can restore onto an install that isn't set up.
  `SERENDIP_SETTINGS_FILE` must be writable by serendipd's user (its folder,
  for the atomic replace), and a backup's value with a backslash or quote is
  written as it is, which systemd's `EnvironmentFile` may read otherwise.
- **Why accepted:** the plan chose the move under the open store over a
  second restart in the middle of a restore; nothing writes the store after
  the move but the shutdown. The setup code is the same custody tier as the
  OpenBao keys (ADR 0033). `serendipd`'s own settings carry no such values
  today.
- **Revisit:** if a restored store ever keeps a WAL file, if serendipd runs on
  Windows, or when install.sh (T016) lays out `/etc/serendip`.
- **Also (T021, `go-reviewer`):** between the move and the exit (a few
  seconds of shutdown), the API still answers the setup routes and readiness
  (the gate is shut), and an audit row written then (a refused call) lands in
  the store moved aside, which is kept but not read again. A SIGTERM during
  the restore's steps isn't waited for: the journal makes it go on, given
  the kit again (criterion 14). A backup's setting whose name can't be one
  is left out of the settings file, so it can't add a line.

## RP-293 — The console keeps the setup code in sessionStorage

- **Kind:** security. **Status:** Accepted, 2026-12-23 (spec 033 T014, plan
  decision 12).
- **What:** the console's setup wizard keeps the setup code in the tab's
  `sessionStorage`, so a reload during setup (the install takes minutes)
  doesn't ask for it again. Script running in the console's origin could read
  it there, and the code sets up the whole platform. It's the only credential
  the console keeps in the browser (`ui/CLAUDE.md`). It's cleared when the
  install is up, when the code is refused, and when the tab closes; the
  server stops taking it at `installed` anyway. A session cookie left from an
  earlier install at the same address makes the server refuse the code (a
  cookie and a Setup credential together), so the wizard signs that session
  out once and tries again.
- **Why accepted:** the console runs under a strict CSP (`script-src 'self'`,
  no inline scripts), and before setup there is nothing else in the origin.
  The code is the same custody tier as the OpenBao keys (ADR 0033), and it
  lives only until the install is up. The password and the recovery kit are
  never stored: they stay in component state.
- **Revisit:** if the console ever loads script from another origin, or if
  setup gains a step that lasts beyond the install.

## RP-294 — GET /v1/setup tells anyone which build answers

- **Kind:** security. **Status:** Fixed, 2026-12-24 (spec 034 T008); accepted
  2026-12-23 (spec 033 T015, plan decision 14).
- **Fix:** the public answer carries `version` only to a caller on this
  machine (`r.RemoteAddr` is a loopback address: the loopback listener or an
  SSH tunnel to it). A proxy's `X-Forwarded-For` isn't believed. A caller
  signed in, or holding the setup code, gets it as before; off loopback the
  field is left out (`api/setup_handler.go`, `fromLoopback`).
  Spec 034 T011: nothing that came over the console's TLS listener counts
  as this machine. On kind, Docker Desktop delivers the gateway's
  connections from 127.0.0.1, so the address alone would have answered the
  stamp to every machine reaching `https://D` (`testdata/t011-traffic.txt`).
- **What:** `GET /v1/setup` answers without sign-in, and it now carries
  `version`, serendipd's build stamp (`preview-YYYYMMDD-<sha7>` or `dev-…`).
  Anyone who reaches the address learns the exact commit, which makes
  matching it against a published fix easier.
- **Why accepted:** the stamp names a public commit of an open-source
  project; the wizard and install.sh want it before anyone can sign in; and
  serendipd listens on 127.0.0.1 by default (plan decision 13's env file has
  `SERENDIP_ADDR=127.0.0.1:8088`), so reaching it already takes the machine
  or an SSH tunnel.
- **Revisit:** when serendipd listens beyond loopback by default (spec 034,
  HTTPS), or after GA, when releases are versioned and a version alone says
  as much.


## RP-295 — serendipd reads a copy of K3s's kubeconfig, taken at each start

- **Kind:** operational. **Status:** Closed (spec 035 T026): the unit makes
  `serendipd` a certificate of its own, which it renews while it runs
  (RP-355). It was accepted on 2026-12-23 (spec 033 T016, plan decision 13).
- **What it was:** K3s writes `/etc/rancher/k3s/k3s.yaml` for root only, and
  `serendipd` runs as `serendip`. The unit copies it to
  `/var/lib/serendip/kubeconfig` (0600) in an `ExecStartPre=+` as root on
  every start. K3s renews its client certificates on its own restart, within
  90 days of their one-year expiry; a `serendipd` that runs through that
  without a restart keeps the old certificate until it expires, then fails
  its Kubernetes calls until it's restarted.
- **Why accepted:** a copy taken at each start costs nothing and needs no
  group on root's file; a reboot or a `systemctl restart serendipd` picks up
  the new one, and machines restart well within a year in practice.
  Widening K3s's file to a group would change K3s's own install flags.
- **Revisit:** when a node runs for a year without a restart, or when
  `serendipd` gets its own service account and token in place of the admin
  kubeconfig.

## RP-296 — serendipd's unit is sandboxed: a write outside its folders fails

- **Kind:** operational. **Status:** Accepted, 2026-12-23 (spec 033 T016).
- **What:** the unit has `ProtectSystem=strict`, `ProtectHome=yes`,
  `PrivateTmp=yes` and `NoNewPrivileges=yes`, with `ReadWritePaths` only
  `/var/lib/serendip` and `/etc/serendip`. A feature that writes elsewhere
  (a path set in the env file outside those, a helm plugin folder) fails
  with a read-only file system error, found only when it runs. helm's cache
  and config go under `HOME=/var/lib/serendip`.
- **Why accepted:** `serendipd` holds the platform's keys and the admin
  kubeconfig; a small writable surface is worth an occasional extra path.
  Every path serendipd's own env file names is inside the two folders.
- **Revisit:** when a setting points outside them (add the path to
  `ReadWritePaths` in `install/serendipd.service`), or live in T017 if a
  write fails.

## RP-297 — The one-command install trusts GitHub's HTTPS and the repo's owners, with no signature

- **Kind:** security (supply chain). **Status:** Accepted, 2026-12-24 (spec
  033 plan "Risks", ADR 0033).
- **What:** `curl -fsSL …/releases/latest/download/install.sh | sudo sh` runs
  a script as root that is fetched over HTTPS from the org repo's releases.
  The script carries each download's SHA-256, so a changed binary is
  refused, but the script itself is the root of trust: whoever can publish
  a release on the repo (its owners, or a stolen token) can change what
  every new install runs. Preview releases have no signature, no version
  number and no changelog. `SERENDIP_DOWNLOAD_BASE` changes where files come
  from, never what they must hash to.
- **Why accepted:** it's the usual pattern for self-hosted installers (K3s,
  Helm, Docker), and the script can be downloaded, read and run with
  `--dry-run` first (README, `operations.md` "Installing"). Signing comes
  with versioned releases, decided for after v1 GA (2026-11-14).
- **Revisit:** at v1 GA (signed, versioned releases; ADR 0033 "Revisit"), or
  if the repo gains more people who can publish releases.

## RP-298 — Root or serendipd's user can set up a new install with the code's file

- **Kind:** security. **Status:** Accepted, 2026-12-24 (spec 033 plan
  "Risks", ADR 0033).
- **What:** until setup is `installed`, the setup code is in
  `<store>.setup-code` (0600, `serendipd`'s user), and `install.sh` prints it
  to the terminal that ran it, so it stays in that terminal's scrollback.
  `serendipd` logs it only when its log is a terminal, never to journald.
  Anyone who is root, runs as `serendipd`'s user, or saw that terminal can
  set up the platform and choose its administrator, or restore a backup
  onto it (with the kit).
- **Why accepted:** it's the same custody tier as OpenBao's key file and the
  admin kubeconfig on the same machine: root there owns the platform
  anyway. The window ends when every required capability is ready.
- **Revisit:** if `serendipd` ever runs where root on its machine isn't the
  platform's owner (a shared host), or with the zero-touch installer.

## RP-299 — A restore through the wizard needs systemd, or a person, to start serendipd again

- **Kind:** availability. **Status:** Accepted, 2026-12-24 (spec 033 plan
  "Risks", ADR 0033).
- **What:** a restore through the wizard ends with `serendipd` exiting with
  code 75 so a new process reads the restored store and settings (RP-292).
  `install.sh`'s unit restarts it (`Restart=on-failure`, 5 s). Started any
  other way (by hand, `scripts/dev-up.ps1`, a container without a
  supervisor), nothing starts it again, and the console loses the API
  until a person does; the wizard and `operations.md` say so.
- **Why accepted:** `serendipd`'s settings come from its environment, which
  only a new process reads; a restart inside the process was rejected
  (ADR 0033). The supported install is the systemd one.
- **Revisit:** if a supported install runs without a supervisor (a container
  image), then give it a restart policy there.

## RP-300 — The first administrator's name is set once, at ThunderID's first install

- **Kind:** behaviour. **Status:** Accepted, 2026-12-24 (spec 033 plan
  "Risks", T001, T008).
- **What:** the chosen username reaches ThunderID as one chart value,
  `setup.admin.username`, which ThunderID imports on its first install only.
  Changing it later in the store or the chart does nothing to the account,
  and `serendipd`'s management sign-in, the directory and the redirect
  URIs, which read the name from the setup record, would then disagree with
  ThunderID. Setup is the only place that sets it; a restore brings back
  ThunderID's own data and the record together. Installs from before spec
  033 keep `admin`.
- **Why accepted:** renaming the bootstrap account isn't a feature, and its
  subject is fixed (`AdminSubject`), so role assignments never depend on the
  name. Other people are added in ThunderID as before.
- **Revisit:** with Serendip-level user management, or if renaming the first
  administrator is asked for.

## RP-301 — The DNS token, ACME account key and uploaded keys are Secrets in `serendip-system`

- **Kind:** security. **Status:** Accepted, 2026-12-24 (spec 034 plan
  decision 2; built in T007).
- **What:** cert-manager reads its issuers' secrets from Kubernetes Secrets
  beside the Issuer, so the Certificates provider keeps them there: the DNS
  provider's credentials (`PutDNSCredentials`), the ACME account's key
  (`serendip-acme-account`, made by cert-manager) and an uploaded key pair
  (`PutKeyPair`, `serendip-imported`), next to the internal CA's key
  (RP-208). Whoever can read Secrets in `serendip-system` can read them; with
  the DNS token they can get certificates for the domain. The store keeps
  only names, fingerprints and dates.
- **What holds it:** the token is scoped to one zone and DNS edits ("Network
  safety"); the provider only replaces, removes or reads for a check the
  Secrets it labelled (`serendip.dev/certificate-material`), so a wrong name
  can't overwrite or send out another Secret; API answers and audit diffs
  show `"<set>"` (T008).
- **Revisit:** with RP-208, if Secrets in `serendip-system` move behind the
  Secrets capability (OpenBao) or the cluster's encryption changes.
- **T022's security review (2026-12-26):** a change could keep the stored
  DNS credentials while changing the provider's settings, and `acmeDNS`'s
  `host` (Akamai's `serviceConsumerDomain`, partly) says where cert-manager
  sends them: someone allowed to change the setting, but not to read
  Secrets, could have them sent to a server they run. Fixed: stored
  credentials are kept only while the provider and its settings stay the
  same, and a change of either needs every credential again
  (`HTTPSSettings.Prepare`); writing the setting is now an Owner's, too.

## RP-302 — The Certificates provider depends on the cert-manager that the application platform installs

- **Kind:** coupling. **Status:** Accepted, 2026-12-24 (spec 034 plan
  decision 6; seen in T007).
- **What:** the provider installs nothing. cert-manager comes with the
  application platform's setup, which also owns its Helm values: its upgrade
  (Helm revision 6 on the kind bed) dropped values set by hand, T003's
  test-only `extraArgs`. Until that setup has run, every call of the
  provider answers an error; an upgrade of the platform's chart can move
  cert-manager's version under it.
- **Why accepted:** one cert-manager per cluster, already there and already
  running OpenBao's certificate (spec 036); a second install would fight it.
  `VERSIONS.md` lists what to re-check on an upgrade.
- **Revisit:** when the application platform is optional or replaced, or
  cert-manager's version moves: then the Certificates capability installs
  it itself.

## RP-303 — On K3s the gateway answers on 80 and 443 at every Node's address, not only the primary's

- **Kind:** security / exposure. **Status:** Accepted, 2026-12-26 (spec 034
  plan decision 7; built in T010, changed in T019).
- **What:** with HTTPS on, the gateway's Service is a `LoadBalancer`
  (`SERENDIP_GATEWAY_SERVICE`, the default on K3s). K3s's ServiceLB runs a
  pod on every Node that holds host ports 80 and 443 there, and lists each
  Node's address as the Service's; kube-proxy then sends 80 and 443 at each
  of those addresses to Envoy, on any Node, as it does the node ports (30080
  and 30443) everywhere. Since T019 the primary's addresses that `D`'s records
  name are on the Service too, as `externalIPs` (RP-332). So a machine that
  can reach any Node's address reaches the console (passed through to
  `serendipd`), sign-in and apps on 443 there, while the records name the
  primary alone (RP-309). A workload can't take host port 80 or 443 on any
  Node meanwhile.
- **What holds it:** it's the same service on every address, behind the
  same certificates, sign-in and RBAC: a browser that asks for `D` gets `D`'s
  certificate wherever it lands, and nothing is served in clear but the
  redirect. Nothing inbound from the internet ("Network safety" in spec
  034's plan): the Nodes' addresses are private or Tailscale ones. The node
  ports already answered on every Node since spec 011.
- **Not measured** with more than one Node: T020's run on Google Cloud
  checked the names, not the Service's addresses. On the L480 (one Node,
  Cilium without kube-proxy replacement) ServiceLB's pods never received
  80 and 443 (no `hostPort` is served there); kube-proxy's rule for the
  Service's address did, at the Node's InternalIP.
- **Revisit:** with the Node pools spec (proposed in the PRD): keep the
  gateway on the platform's Nodes (ServiceLB's
  `svccontroller.k3s.cattle.io/enablelb` label), or on the primary alone
  while the names point at it. Also with RP-167 (no host firewall).

## RP-304 — The invitation command pins a key with `--insecure`; a renewal breaks commands printed before it

- **Kind:** security / behaviour. **Status:** Accepted, 2026-12-25 (spec 034
  plan decision 9; T013).
- **What:** a new invitation prints `curl -fsSL --insecure --pinnedpubkey
  'sha256//<pin>' https://<addr>/agent/install.sh | sudo sh -s -- <code>`.
  `--insecure` drops curl's chain and name check, and the pin replaces it:
  curl compares the channel's key with the pin before it sends the request
  (T001 on curl 8.5.0; `TestJoinCommand_PinIsCheckedBeforeAnythingIsSent`
  on curl 8.14 with Schannel), so a channel answering with another key never
  sees the request or the code. Someone reading the command may take
  `--insecure` for "no check"; the operations guide says what it means. The
  key changes at each renewal (cert-manager's `rotationPolicy: Always`; the
  internal CA's certificates renew about every 60 days), so a command printed
  shortly before one fails with curl's pin error inside its invitation's
  hour. A new invitation prints the new pin; `serendipd` logs each change.
- **Also:** the script that comes through the pin carries the internal CA,
  and from then on the download (`curl --proto '=https' --cacert`) and the
  agent trust only that CA for the channel, never the system's roots. curl
  is now required on the new machine (the wget fallback is gone: the command
  is curl anyway).
- **Why accepted:** one line carries the trust, as kubeadm's join does with
  its CA hash, and there's no file to copy to the new machine. Keeping the
  agent channel's key across renewals (`rotationPolicy: Never`) would keep
  printed commands valid but never rotate that key.
- **Revisit:** if invitations last longer than a day, or a renewal breaks an
  install in practice: then keep the agent channel's key across renewals.

## RP-305 — An agent that joined before spec 034 trusts the CA it first fetched over plain HTTP; an agent never updated keeps plain HTTP open

- **Kind:** security / behaviour. **Status:** Accepted, 2026-12-25 (spec 034
  plan decision 9; T014).
- **What:** an agent that joined over plain HTTP (spec 031) moves to TLS by
  asking `GET /v1/agent/nodes/{id}/ca` with its node credential, over the
  same plain HTTP. The answer (the channel's `https://` address and the
  internal CA) isn't protected: a machine on the path could hand it another
  CA and address, and the agent would trust them from then on. That machine
  could already read the credential and answer the agent's calls before the
  move (RP-170), so the move adds no new exposure; once moved, nothing
  crosses in the clear. The agent moves only after a call over TLS with its
  credential passed, so a channel it can't verify leaves it on plain HTTP
  with its state as it was.
- **Also:** plain HTTP stays served (for node routes with a node credential
  only, T013) until every Node with a live credential has used TLS. An agent
  older than spec 034 never asks for the CA, so its Node keeps plain HTTP
  open for every agent until its binary is replaced; `serendip node list`
  shows each Node's channel as `tls` or `plain`, and `serendipd` logs the
  Nodes keeping it open when that list changes and daily. A machine
  switched off and never removed keeps it open too, until it's removed.
  Once closed, plain HTTP is refused for good (`agent_channel`, migration
  0020, audited), and an agent still on `http://` then gets 403s (its log
  names the fix) until someone runs a new invitation's command on its
  machine.
- **Mitigated by:** a re-run install script moves the agent with the CA the
  script carried, behind the printed command's key pin (RP-304), with no
  trust on first use; the CA answer goes only to a node credential, through
  `nodeGate` to its own Node; the agent trusts that CA alone afterwards
  (never the system's roots).
- **Why accepted:** spec 034 promises that agents joined before move without
  a new invitation (criterion 10), and the only material they hold is the
  credential, which proves the server to nobody.
- **Revisit:** if a Node stays on `plain` for long in practice: then show it
  in the console and the readiness entry, not only in the node list.

## RP-306 — Changing the identity issuer signs everyone out once

- **Kind:** behaviour. **Status:** Accepted, 2026-12-24 (spec 034 plan
  decision 10, confirmed by T004).
- **What:** turning HTTPS on, changing the domain or going back to
  `localhost` changes ThunderID's issuer (`https://identity.<domain>`).
  Every token from the old issuer stops working at once: `serendipd`'s
  verifier refuses it, ThunderID's userinfo and token exchange refuse it,
  and a refresh token from one issuer was `invalid_grant` under the other
  (T004 tried one minted under the https issuer, back under the old). Console
  sessions end, CLI sessions need `serendip login` again (which asks to
  confirm the new issuer), and AI assistants signed in through the CLI
  start again with it.
- **Why accepted:** the issuer is what tokens are checked against; trusting
  both issuers for a while would mean two verifiers for one ThunderID and a
  token router that takes either, for a change made once or twice in an
  install's life. People and role assignments are keyed by `sub`, so
  nothing but the sessions is lost.
- **Revisit:** if issuer changes become routine (several domains, a
  domain per environment), then accept both issuers for a grace period.
- **As built (T012, `testdata/t012-*`):** confirmed in the other direction
  too: a refresh token minted under `http://identity.localhost:30080` was
  `invalid_grant` at `https://identity.t034.test`. So a console session from
  before the switch ends at its next refresh, within its token's hour. On
  the bed the switch itself took 7 to 8 s (the chart's upgrade and
  ThunderID's restart). A token ThunderID mints in the seconds between its
  restart and `serendipd` taking the new issuer is refused until then.

## RP-307 — Apps are the same site as the console

- **Kind:** security. **Status:** Accepted, 2026-12-25 (spec 034 plan
  decision 11, T011).
- **What:** apps are served under the console's domain
  (`<env>-<org>.D`), so to a browser they're the same site as `https://D`.
  `SameSite=Strict` then doesn't keep the console's cookie off a request an
  app's page sends to the console, and an app's page can set cookies for
  `D` itself (`Domain=D`).
- **As built:** a cookie-authenticated request needs the
  `X-Serendip-Csrf` header (another origin can't add it without a CORS
  preflight, which the console never approves), and a change needs an
  `Origin` equal to the listener's own origin exactly: `https://D` on the
  TLS listener, the loopback origin on the plain one. Over TLS the session
  and pre-login cookies are `__Host-serendip_session` and
  `__Host-serendip_login` (Secure, `Path=/`, no `Domain`): another name
  can't set them, and a cookie planted under the plain name is never read
  there (`api/console_tls_test.go`).
- **Why accepted:** a separate registrable domain for apps would need a
  second domain to buy and manage (plan decision 1).
- **Revisit:** if a console route ever takes a cookie without the CSRF
  checks, or if apps get a domain of their own (after GA).

## RP-308 — An address name depends on sslip.io, puts the address in public DNS queries, and changes with the address

- **Kind:** availability / privacy. **Status:** Accepted, 2026-12-26 (spec
  034 plan decision 1; the check in T008, the notice in T016, seen live in
  T019).
- **What:** with `domainSource: addressName`, `D` is
  `<a-b-c-d>.sslip.io`, an address of the primary Node written as a name.
  sslip.io's public name servers answer every name under it with the
  address it spells, so:
  - if sslip.io is unreachable or gone, or a router's DNS-rebinding
    protection drops public names that resolve to private addresses, the
    console, sign-in and apps stop answering by name (the node's loopback
    still serves the console and API);
  - every lookup carries the address to sslip.io and the resolvers on the
    way (for a LAN or Tailscale address, it says how the network is laid
    out, nothing more);
  - a new address is a new domain: the certificates, sign-in, browsers'
    and the CLI's trust follow only when someone changes the domain
    (criterion 12), and everyone signs in again (RP-306).
- **Internal CA only:** an ACME CA can't be shown control of sslip.io's
  zone, and nobody can buy a certificate for it.
- **What holds it:** an upgrade never turns it on (criterion 11). The
  wizard starts on it (it works with no domain to buy) and marks a domain
  of your own "recommended if you have one". The check resolves the names
  before anything is applied and names the rebinding cause. The setting's
  `PublicDNSName` condition says "`D` is an address name: it resolves
  through a public wildcard DNS service, and stops working if the address
  changes", and the console's Domain and certificates page shows it as a
  notice. Seen on the L480 (T019), where a DHCP reservation keeps the
  address.
- **Revisit:** if sslip.io becomes unreliable or changes its terms: then
  offer a second service (nip.io answers the same pattern) or drop the
  source.

## RP-309 — The platform's names point at one Node: no failover

- **Kind:** availability. **Status:** Accepted, 2026-12-26 (spec 034 plan
  decision 1; the condition in T009, seen with three Nodes in T020).
- **What:** `D` and `*.D` are records to one address of the primary Node.
  If that machine stops, the console, sign-in and every app stop answering
  by name, whatever the other Nodes run (constitution 6: no failover is
  claimed). Apps' pods on other Nodes keep running; they're reached through
  the primary's gateway address alone.
- **What holds it:** with more than one Node the setting's
  `SingleNodeEndpoints` condition is True: "N Nodes run, but `D` and `*.D`
  point at one machine's address: if it stops, so does HTTPS (no
  failover)". The API, `serendip https show` and the console's page say it
  (T020: True 16 s after a second Node joined). Losing the primary already
  loses management (RP-171).
- **Revisit:** with gateway HA (`gateway.md`, "Not done"): a virtual
  address shared by the Nodes that run the gateway (kube-vip or Cilium's
  L2 announcements), or records naming several Nodes.

## RP-310 — With your own domain, its names and the address its records name are public, and the DNS account can get certificates for it

- **Kind:** security / privacy. **Status:** Accepted, 2026-12-26 (spec 034
  plan "Network safety"; the live run in T019).
- **What:** with `domainSource: ownDomain`, `D`'s records are in public
  DNS, so anyone can look up the address they name (a private or Tailscale
  one: it can't be connected to from the internet, but it's known). With
  ACME, every certificate is in the public certificate transparency logs,
  naming `D` and `*.D`; the wildcard keeps each app's name out of them.
  Whoever controls the domain's DNS account, or holds the DNS token, can get
  certificates for `D` from any CA its CAA records allow.
- **What holds it:** nothing inbound (no forwarded port, public address or
  tunnel). The DNS account is the trust anchor, and the docs and the
  wizard ask for two-factor sign-in on it, a token limited to DNS edits in
  the one zone (Cloudflare: Zone:DNS:Edit and Zone:Zone:Read), entered from
  a file or the console and never pasted into a chat or a command line, and
  a CAA record naming only the chosen CA, which the check reads (missing
  CAA records are a warning). The token sits in `serendip-system` (RP-301).
  On the L480: `lab` and `*.lab` to its Tailscale address, a CAA record for
  Let's Encrypt, and no-mail records (SPF `-all`, DMARC `reject`, a null
  MX) so the domain can't be used to send mail.
- **Revisit:** if the platform is ever reached from the internet (spec
  039's hardening first), or a second domain for apps is added (RP-307).

## RP-311 — The DNS check can't tell whether a Cloudflare token may write records

- **Kind:** behaviour. **Status:** Accepted, 2026-12-24 (spec 034 T007).
- **What:** the check before anything is applied (plan decision 1) finds the
  zone the way cert-manager does and lists its TXT records: that proves the
  token is valid, sees the zone and can read its records. Cloudflare has no
  call that shows a token its own permissions (that needs API Tokens Read),
  so a token with DNS Read but not DNS Edit passes the check and fails at the
  first issue, which shows as `RenewalFailed` with Cloudflare's reason.
- **Why accepted:** proving write access means writing a record to the
  operator's DNS from a check that promises to change nothing; the token the
  docs ask for (the "Edit zone DNS" template) has both permissions.
- **Revisit:** if people hit it, offer an explicit "test write" (a TXT
  record under `_acme-challenge.D`, removed at once) the person asks for.

## RP-312 — The HTTPS check fetches the ACME directory URL its caller gives

- **Kind:** security. **Status:** Accepted, 2026-12-24 (spec 034 T008, plan
  "Network safety").
- **What:** `POST /v1/platform/https/check` (an Owner or Contributor at `/`)
  and `POST /v1/setup/https/check` (the setup code's holder) GET the draft's
  ACME directory from `serendipd`'s network: any `https://` URL, including an
  address inside the network. It's a server-side request the caller chooses.
- **Why accepted:** taking any directory is the point (a private CA's ACME
  server, a test CA); the callers already change the platform's TLS. The
  fetch is bounded: `https` only, no redirects followed, a 10 s timeout, a
  64 KiB body read, and no loopback, link-local, unspecified or multicast
  address, checked as it dials so a name can't rebind to one. The answer says
  only whether it's a directory (its status code, never the body, and a
  failed connection by category, never the dialer's text), so it can't be
  used to read an internal page.
- **Revisit:** if a role below Contributor ever gets the check, or if
  directories should be limited to a list an Owner keeps. Private (RFC 1918)
  addresses stay allowed: a LAN CA's ACME server is a real use.
- **T022 (2026-12-26):** changing the setting became an Owner's, but the
  check stays a Contributor's, so "the callers already change the
  platform's TLS" no longer holds for a Contributor. The acceptance stands
  on the rest: a Contributor at `/` already runs apps that make any
  request from inside the cluster, and the fetch's bounds above keep the
  answer to "a directory or not".

## RP-313 — The check looks CAA records up on Linux only

- **Kind:** behaviour. **Status:** Accepted, 2026-12-24 (spec 034 T008).
- **What:** Go's resolver has no CAA lookup, so `core/httpscheck` asks the
  name servers in `/etc/resolv.conf` itself (DNS over UDP with EDNS0, TCP when
  truncated). Where there's no `resolv.conf` (a `serendipd` on Windows or
  macOS for development), the CAA check answers `Unknown`. A resolver that
  drops unknown record types also answers `Unknown`, never `Passed`.
- **Why accepted:** `serendipd` runs on Linux in every supported install;
  the CA checks CAA itself at issue time, so a wrong answer here costs a
  failed issue with the CA's reason, not a wrong certificate. A DNS library
  would be a new dependency for one record type (`docs/build-vs-adopt.md`).
- **Revisit:** if `serendipd` is supported on another OS, or a resolver in
  the field is seen to mangle CAA answers.

## RP-314 — The wizard's DNS token and uploaded key wait in memory until the HTTPS reconciler writes them

- **Kind:** availability. **Status:** Accepted, 2026-12-24 (spec 034 T008).
- **What:** setup's handlers may call no provider but `SetFirstAdmin` (ADR
  0033, Amendment 1), so the wizard's confirm stores the HTTPS choice in its
  transaction and keeps its secrets (the DNS provider's credentials, an
  uploaded key pair) in memory for the HTTPS reconciler's first pass
  (`reconcile.HTTPSSettings.Stage`). If `serendipd` stops before that pass
  writes them, they're gone: the setting names a Secret that isn't there.
- **Why accepted:** the window is seconds (the reconciler's first pass runs
  as soon as the Certificates capability answers); storing a key or token in
  the store, even briefly, would put it in every platform backup; and what's
  lost shows: the HTTPS reconciler reports the missing credentials or key
  pair, and Settings › Domain and certificates takes them again.
- **Revisit:** if the first pass is often far from confirm (the application
  platform's install is slow on the lowest tier), or a restart in that window
  is seen in the field.

## RP-315 — A store failure after a secret is written leaves the Secret ahead of the setting

- **Kind:** correctness. **Status:** Accepted, 2026-12-24 (spec 034 T008).
- **What:** a change that carries a secret (`PUT /v1/platform/https` with
  DNS credentials, `PUT /v1/platform/certificates/imported`) writes the
  Secret first, then the store. If the store write fails after that (a
  database error: the generation, the spec and the provider's fields are
  all checked before the Secret is touched), the new credentials or key
  pair are in their Secret while the stored setting, and its audit, are the
  old ones. The answer is a 500, and the log says the Secret was written.
- **Why accepted:** the other order is worse in the likely failure: the
  cluster is far more often away than SQLite fails, and storing first would
  audit a change whose secret never arrived. Sending the same change again
  stores it. An uploaded key pair under the old record shows: the HTTPS
  reconciler compares the served pair's fingerprint with the record's and
  reports the difference (T009); removing the upload removes the record and
  whatever pair the Secret holds.
- **Revisit:** if the store gains a way to hold a pending write the
  reconciler finishes, or this is seen in the field.

## RP-316 — The HTTPS reconciler reads the served certificates on every resync

- **Kind:** performance. **Status:** Accepted, 2026-12-24 (spec 034 T009).
- **What:** the HTTPS reconciler runs on the engine, so it's asked every
  resync (30 s). Between its applying passes (a new generation, a pass that
  didn't finish, and every re-ensure interval, 5 min) it applies nothing,
  but it reads each served certificate to keep its status current: with
  HTTPS on, two certificates (or the uploaded key pair), plus the agent
  channel's once T013 wires it, each a Certificate and a Secret read, and
  an ACME issue in progress adds its Orders and Challenges. About 12 reads a
  minute against the API server, none of them writes. With HTTPS off and no
  agent channel it reads nothing; its applying pass every 5 minutes is one
  delete of an ACME Issuer that isn't there (404), and its first pass after
  a start removes D's two certificates and the orphaned Secrets if any.
- **Why accepted:** the status is what spec 6 and the certificateHealth
  alert read, and Renewing, Expiring and a lost certificate should show
  within a resync, not five minutes; a read of a small object is cheap next
  to the Deployment reconcilers' reads on the same resync. A certificate
  that stops being served makes the reconciler apply at once.
- **Revisit:** when T019 measures serendipd and the API server on the L480
  with HTTPS on, or if the engine's resync gets longer. Reading only while
  a renewal is near or a certificate isn't Ready would cut it to the
  re-ensure interval.

## RP-317 — Turning HTTPS on or off restarts every app and the gateway's proxy

- **Kind:** availability. **Status:** Accepted, 2026-12-24 (spec 034 T010).
- **What:** each switch changes the DataPlane's ingress block and the
  GatewayParameters' ports. OpenChoreo stamps a hash of the DataPlane
  (`openchoreo.dev/dp-resource-hash`) on every app's pod template, so every
  app rolls once; kgateway rolls its Envoy Deployment when the Service's
  ports change. On `serendip-t034` the app answered 503 for a few seconds
  after the switch, and the K3s run's first LoadBalancer switch left port
  80 refusing for 1m24s while ServiceLB's pods started (the provider now
  reports the gateway ready only once the Service has its address:
  `testdata/t010-k3s.txt`). An app with one replica is down for its own
  start time.
- **Why accepted:** the switch is rare (set up once, or moving between
  domains), both rolls are the upstream projects' own behaviour on a
  config change, and the alternative (keeping 443 open with HTTPS off, or
  an http block beside the https one) leaves a listener or a plain-HTTP
  route that the plan's decisions 7 and 8 close on purpose.
- **Revisit:** if OpenChoreo stops hashing the DataPlane into app pods, or
  when T019 times the switch on the L480 with real apps.
- **Since T016** (2026-12-25) the console says so before a save: turning
  HTTPS on or changing the domain "restarts every app and the gateway's
  proxy once" and moves sign-in. A change of certificates alone says it
  restarts no app: the DataPlane takes only the domain
  (`EnsureAppsHTTPS`), and the gateway's ports stay the same (only its
  listener's Secret changes). On `serendip-t034` the switch to an uploaded
  certificate and back each took about 4 s, with sign-in staying put. The
  wizard says where sign-in will be, and that changing the domain later
  restarts the apps once.

## RP-318 — After a restart, a gateway or DataPlane already serving HTTPS waits for the HTTPS reconciler

- **Kind:** behaviour. **Status:** Accepted, 2026-12-24 (spec 034 T010).
- **What:** the foundations loop's `EnsureGateway` and the DataPlane's
  `Ensure` apply the plain shape unless the HTTPS reconciler has told them
  otherwise since the process started. So that a restart doesn't flap the
  gateway and roll every app (RP-317) twice, a Gateway that has the
  console's listener, or a DataPlane with the https block, is left as it is
  until the HTTPS reconciler's gateway or apps step runs. Until then, drift
  in those objects isn't repaired, and a setting turned off while serendipd
  was down isn't undone, if a step before them (the certificates, the
  console's listener) keeps failing.
- **Why accepted:** the HTTPS reconciler's first pass runs at the engine's
  start, and the steps before the gateway's answer within the engine's
  bound; with HTTPS off they remove, which rarely fails. Verified live:
  across a restart the Gateway's and GatewayParameters' resourceVersions and
  the DataPlane's generation didn't move (`testdata/t010-restart.txt`).
- **Revisit:** if a step before the gateway's can stay failed for long
  with HTTPS off. Skipping only when the live object already equals the
  HTTPS shape, or bounding the wait, would narrow it.

## RP-319 — Fields another field manager also owns survive Serendip's apply

- **Kind:** correctness. **Status:** Watch, 2026-12-24 (spec 034 T010).
- **What:** Serendip applies the Gateway, GatewayParameters and DataPlane
  server-side as field manager `serendip`, with force. A field that
  another manager also owns (a hand `kubectl apply`, `kubectl patch` or
  `kubectl edit`) isn't removed when Serendip's shape leaves it out: the
  apply only gives up Serendip's own claim. On `serendip-t034` the spikes'
  listeners and 443 port (manager `t034-spike`) and T002's `http` block
  (`kubectl-patch`) stayed after T010's first apply, and OpenChoreo kept
  the `.localhost` host; `t010-live.py`'s `release` and
  `release-dataplane` stages removed those claims.
- **Why accepted:** it's how server-side apply works, and only hand
  changes to Serendip's objects cause it. Taking every field over (a
  replace, or clearing managedFields) would also undo what other
  controllers own on purpose.
- **Revisit:** if a user reports a listener or block that won't go away.
  A doctor check listing other managers on Serendip's objects would find
  it.

## RP-320 — The console's TLS port listens on every interface

- **Kind:** security. **Status:** Accepted, 2026-12-25 (spec 034 T011).
- **What:** with HTTPS on, `serendipd` opens `SERENDIP_TLS_ADDR` (default
  `:8443`, every interface), because the gateway's proxy reaches it from the
  cluster at the Node's address. So any machine on the LAN or tailnet can
  reach the console's TLS listener directly, around the gateway.
- **Why accepted:** it serves the same handler as `https://D`: TLS only,
  the same sign-in, `__Host-` cookies and HSTS, and a browser that reaches
  it at an address is redirected to `https://D`. The gateway adds nothing
  the listener lacks (it passes TLS through unopened). The plain listener
  stays loopback only (serendipd refuses to start otherwise, criterion
  13).
- **Revisit:** at T019 on the L480. `SERENDIP_TLS_ADDR` can be set to the
  Node's own address (the console backend's), or a firewall can allow 8443
  from the cluster only; the installer could bind it to the Node's
  InternalIP by default.

## RP-321 — Over the TLS listener every browser shares one sign-in rate-limit bucket

- **Kind:** security. **Status:** Accepted, 2026-12-25 (spec 034 T011;
  hardening backlog H1).
- **What:** the gateway passes the console's TLS through unopened, so it
  can't add `X-Forwarded-For`, and every connection reaches `serendipd`
  from the gateway's side (on kind, Docker Desktop's proxy at 127.0.0.1).
  The sign-in limit (10 a minute, burst 20, per address) becomes one bucket
  for everyone, so anyone who can reach `D` can hold sign-ins at 429. Audit
  rows' source addresses all read the same address too.
- **Why accepted:** the real fix doesn't reach the client today. kgateway
  2.4.6 can send PROXY protocol v2 to one backend (`BackendConfigPolicy`,
  `spec.upstreamProxyProtocol.version: V2`, experimental; TLSRoute not
  confirmed), but Envoy itself doesn't see the browser's address: K3s's
  ServiceLB (klipper-lb) DNATs and MASQUERADEs on its hostPort path, and a
  NodePort with `externalTrafficPolicy: Cluster` SNATs too. A wait of a few
  seconds is the worst a sign-in sees; the loopback listener (an SSH
  tunnel) isn't limited by the shared bucket.
- **Revisit:** at T019, read the address Envoy sees on the L480 (its
  access log). If a real client address arrives (for example with
  `externalTrafficPolicy: Local` or Cilium's load balancer instead of
  ServiceLB), add the PROXY v2 policy on `serendip-console` and parse the
  header on the TLS listener, trusted from the cluster's ranges only.
- **Read in T019 (2026-12-26):** no real client address arrives. A request
  from the desktop over Tailscale reached the gateway through the Service's
  `externalIPs` (RP-332), and the app's access log, and the
  `X-Forwarded-For` Envoy added, both showed `10.42.0.214`, the L480's own
  pod-network address (kube-proxy rewrites the source with
  `externalTrafficPolicy: Cluster`). So the shared bucket stands. The next
  step is `externalTrafficPolicy: Local` on the gateway's Service (one Node
  holds Envoy here), then PROXY v2 as above
  (`specs/034-https/testdata/t019-apps.txt`).

## RP-322 — The console's key pair is read again every 30 s

- **Kind:** performance. **Status:** Accepted, 2026-12-25 (spec 034 T011).
- **What:** while the console is served over TLS, `serendipd` reads its key
  pair's Secret every 30 s (one GET through the API server, about 2,900 a
  day), so a renewal is served within a minute without a restart (plan
  decision 11). The key pair is parsed only when the Secret's
  resourceVersion changes. Live, a renewal was served 13 s after
  cert-manager rewrote the Secret (`testdata/t011-renew.txt`).
- **Why accepted:** one small read on the resync's scale (RP-316's twelve a
  minute already read the same Secret's Certificate); a watch would need a
  streaming client and reconnect handling for one object.
- **Revisit:** with RP-316, if T019's measurements on the L480 show the API
  server's load from serendipd matters.

## RP-323 — serendipd edits ThunderID's clients' redirect URIs as the first administrator

- **Kind:** security. **Status:** Accepted, 2026-12-25 (spec 034 T012).
- **What:** until T012, `serendipd` used the first administrator's password
  (the Secret `serendip-identity-admin`) only to read the directory. Now it
  also writes, through the same port-forward (ADR 0015):
  - it adds `<issuer>/console` to ThunderID's own `CONSOLE` client and the
    console's `https://<D>` URIs to the `serendip` client before moving
    the issuer;
  - it removes what a previous HTTPS domain registered once sign-in has
    moved;
  - it adds the plain console's URIs on an install that lacks them, which
    was a manual step.

  A removal that fails is retried on a later pass, but only from memory: a
  restart in between leaves the old domain's URIs registered, which the log
  says, until someone removes them in ThunderID's console.
- **Why accepted:** it's the credential `serendipd` already holds and
  deploys ThunderID with, so no new privilege. It touches only redirect URI
  lists, and removes only URIs it derives from the previous HTTPS domain,
  never the install's or loopback's. Leaving a given-up domain's redirects
  registered would be worse: whoever gets that domain later could receive
  sign-in codes. Removing them isn't a destructive operation under the
  constitution (rule 5): it deletes no data and stops nothing that
  runs, comes after the new issuer serves, and setting the domain again
  puts them back.
- **Revisit:** if ThunderID offers a role limited to editing applications,
  sign in with that instead of the administrator.
- **T022's reviews (2026-12-26):** a switch that failed after registering
  its URIs left them registered even without a restart, and a switch back
  to the issuer still current reported Ready at once though the chart had
  moved. Fixed: a failed switch's URIs go to the leftovers a tidy removes
  (less what's needed then), and until a switch has applied, asking for
  the current issuer again runs a switch back. A restart still loses
  pending removals, as above. Every edit of the clients is now one at a
  time (`AddRedirects` included), and a failed switch back to the
  install's issuer no longer queues the install's own `<issuer>/console`
  for removal. Who may choose the domain these URIs follow is an Owner's
  since T022 (`authorization.md`).

## RP-324 — Moving sign-in restarts ThunderID, which fails a platform backup copying then

- **Kind:** availability. **Status:** Accepted, 2026-12-25 (spec 034 T012).
- **What:** the identity step gives ThunderID's chart its new `publicUrl`,
  and the upgrade restarts ThunderID. That's 7 to 8 s without sign-in on
  the bed. If a platform backup is copying ThunderID's data just then, the
  restart starts the service it stopped. The backup notices ("a service was
  started during the copy") and fails rather than keep an inconsistent copy.
- **Why accepted:** the setting changes once or twice in an install's life,
  a copy takes seconds, and the failure is reported, never silent. Running
  the backup again works.
- **Revisit:** if it's seen in practice, make the identity step wait while
  a platform backup copies.

## RP-325 — A policy decision waits for a reload of the role index

- **Kind:** performance (and a security fix behind it). **Status:**
  Accepted, 2026-12-25 (found in spec 034 T014; fixed outside the spec in
  PR #644, `fix-policy-refresh`).
- **What:** `core/policy`'s engine cleared its stale mark as a reload began,
  so a decision arriving while another decision reloaded after a change read
  the index from before it: for that moment a revoked role assignment could
  still allow, and a new one be refused. T014's test saw agents' heartbeats
  refused right after their Node Agent assignments were written. Now the
  engine counts changes, and a decision that saw a change the index doesn't
  hold reloads or waits for the reload running (giving up, refusing, when
  its request ends).
- **Cost accepted:** a decision made during a reload waits for it instead of
  reading the older index. Reloads happen on each assignment or role change
  and every 30 s (`PolicyRebuildInterval`), and read a few small tables
  over SQLite's one connection: milliseconds on the L480.
- **Revisit:** if decisions show reload waits in practice (many
  assignments, or frequent changes): then reload incrementally, or swap in
  a new index without readers waiting for changes they didn't see.

## RP-326 — The CLI's first login trusts the platform's own root on the person's word

- **Kind:** security. **Status:** Accepted, 2026-12-25 (spec 034 plan
  decision 12, T015).
- **What:** with Serendip's own CA, `serendip login --server https://D`
  can't verify the certificate with the machine's roots, so it shows the
  root's SHA-256 and asks once, as SSH does. The root comes from the chain
  or from the server's own `GET /v1/platform/https/ca`, which needs no
  sign-in. Whoever sits between the machine and `D` at that first login can
  offer their own root, and a person who answers yes without comparing
  trusts it. After that the root is kept for `D` and the names under it.
- **Why accepted:** it's the plan's choice, and nothing safer works without
  a CA the machine already trusts. It's bounded:
  - the prompt names what to compare with: the console's page, or `serendip
    https ca` on the node over loopback;
  - `--yes` never trusts a root; a script names it with `--ca-sha256`;
  - a different root later is refused by every command, naming both
    SHA-256s;
  - the kept root holds for `D` and its names only;
  - nothing turns verification off.
- **Since T016** (2026-12-25) the console's Settings › Domain and
  certificates page shows the CA's SHA-256 and a copyable `serendip login
  --server https://D --ca-sha256 <sha256>`, as do the wizard's last page and
  the CA's download steps. That page is as trustworthy as the connection the
  browser loaded it over. With the CA already trusted by the browser, the
  command carries that trust to the CLI. On a first visit through the
  browser's warning, it's the same leap as the CLI's prompt, so the page
  says to compare with `serendip https ca` on the node.
- **Revisit:** if a way to reach the node's fingerprint without a
  first-visit leap appears (a QR code on the node's screen, or the setup
  code's channel carrying it).

## RP-327 — On the node, the CLI over `http://127.0.0.1:8088` can't sign in through an https issuer from the platform's own CA

- **Kind:** behaviour. **Status:** Accepted, 2026-12-25 (spec 034 T015).
- **What:** with HTTPS on, sign-in is `https://identity.D` on both of
  `serendipd`'s listeners (T012). The CLI keeps a trusted root per server
  host, and `127.0.0.1` isn't `D`, so `serendip login --server
  http://127.0.0.1:8088` on the node can't verify the issuer's certificate
  from the internal CA. It refuses, saying the root isn't trusted.
- **Why accepted:** the node's loopback is for setup, restore and recovery
  (spec item 11). An API key works there, and `serendip login --server
  https://D` works from the node as from any machine.
- **Revisit:** if people sign in to the CLI on the node in practice. Then
  login over loopback could offer the server's CA for the issuer's host, as
  it does for an https server.

## RP-328 — A restore relies on cert-manager taking the restored internal CA for its own

- **Kind:** compatibility. **Status:** Accepted, 2026-12-25 (spec 034 plan
  decision 15, T017).
- **What:** the platform backup carries the internal CA's Secret
  (`https-secrets.json`), and `serendipd restore` writes it back, with
  cert-manager's labels and annotations, before `serendipd` first starts on
  the new cluster. When `serendipd`'s setup then applies the CA's
  Certificate, cert-manager finds a valid Secret whose annotations name that
  Certificate and issuer, and takes it as issued: no CertificateRequest, the
  same certificate byte for byte. The agents' `ca.pem`, the CLI's pinned
  SHA-256 (`trusted-roots.json`) and browsers that installed the CA need
  exactly that. Where an empty install ran on the cluster first, its own CA
  is there: the restore removes that CA's Certificate, then its Secret, then
  writes the restored one, and removes the Secrets of what the other CA
  signed (OpenBao's certificate, the platform's), which cert-manager issues
  again. Without the Certificate's removal, cert-manager would see a key that
  doesn't match its last request and issue a new certificate for the same
  key, with a new fingerprint.
- **What holds it:** cert-manager 1.21.2 on kind, twice (T017): the CA's
  Certificate Ready with no request, the same SHA-256, OpenBao's and the
  platform's certificates issued by it, and a client holding only the
  source's CA verifying both names. The replacement path has unit tests,
  including a run cut short at each step and run again; `serendipd` refuses
  to start while a restore is unfinished, so a half-done replacement is
  never seen by cert-manager with the Certificate back.
- **Why accepted:** making the CA in Serendip instead would rebuild what
  cert-manager's CA issuer does, and the key would still have to be restored.
- **Revisit:** on every cert-manager upgrade (its trigger policies are in
  `providers/certificates/certmanager/VERSIONS.md`).

## RP-329 — A certificate Secret that can't be used fails every platform backup

- **Kind:** availability. **Status:** Accepted, 2026-12-25 (spec 034 T017).
- **What:** a platform backup checks each certificate Secret it saves: the
  internal CA's and an uploaded pair's key must match the certificate, the
  CA's must be a CA's, the ACME account's key and the DNS credentials must be
  there. One that fails stops the backup before the services stop ("its keys
  and settings can't be read"; `serendipd`'s log names the Secret), and every
  backup after it, until the Secret is fixed.
- **Why accepted:** the restore would refuse that Secret, so the backup
  couldn't be restored; reporting it as good would be the worse failure. A
  DNS credentials or key pair Secret Serendip didn't store (no
  `serendip.dev/certificate-material` label) is left out instead, since the
  HTTPS reconciler already reports it.
- **Revisit:** if a broken Secret is ever seen outside a test; the platform
  backup's availability entry could then name it.

## RP-330 — Fixed DNS credentials take effect at cert-manager's next retry of the challenge

- **Kind:** availability. **Status:** Accepted, 2026-12-26 (spec 034 T018).
- **What:** when a renewal's DNS challenge fails (wrong DNS credentials, a
  zone that refuses the update), cert-manager retries presenting it with a
  growing back-off. After the right credentials are saved, the renewal
  finishes only at the next retry: 732 s on kind (T018, RFC2136 with BIND),
  during which `RenewalFailed` stays True and its alert keeps firing. The
  certificate being renewed is still served meanwhile.
- **Why accepted:** the wait is bounded by cert-manager's back-off and the
  condition already says the renewal is retried and finishes once the
  problem is fixed; a renewal starts at two thirds of the life, so weeks
  remain. Nudging cert-manager (deleting the pending Challenge when the
  credentials change, so a new one is made at once) would be a second
  writer on cert-manager's own objects.
- **Revisit:** if people wait on it in practice (an expiring certificate
  whose credentials were fixed late); the provider's `PutDNSCredentials`
  could then remove Serendip's pending Challenges.

## RP-331 — After a domain change, an app's reported URL can trail the setting's Ready by one resync

- **Kind:** usability. **Status:** Accepted, 2026-12-26 (spec 034 T018).
- **What:** a Deployment's reported URL (`status.endpoints`) is what the
  platform reports when the Deployment is reconciled. After
  `PUT /v1/platform/https` the app answers at the new name once the platform
  moves its route, but a Deployment that's already Ready is only reconciled
  again on the engine's 30 s resync. On kind (T018's upgrade run) the URL
  showed `http://…localhost:30080` 30 s after the change, 5 s after the
  setting was Ready, and the new name by 48 s; on another try it followed at
  once (24.7 s, Ready at 24.6 s).
- **Why accepted:** it is bounded by one resync (30 s), the app already
  answers at the new name, and the change's `clientUpdates` give the new
  pattern meanwhile. Waking every Deployment on a domain change would add a
  cross-kind trigger to the engine for a 30 s gain.
- **Revisit:** if a domain change is ever scripted against the reported URL;
  the HTTPS reconciler could then enqueue Deployments once the apps' names
  have moved.

## RP-332 — The gateway takes connections on the records' addresses through Service `externalIPs`, deprecated in Kubernetes 1.36

- **Kind:** compatibility. **Status:** Accepted, 2026-12-26 (spec 034 T019;
  the user's choice of fix).
- **What:** on the L480 (K3s with Cilium, the default CNI, and no
  kube-proxy replacement), a pod's `hostPort` isn't served on any of the
  node's addresses: Cilium 1.19+ serves host ports only with kube-proxy
  replacement, and Serendip's values don't chain the portmap plugin. So
  K3s's ServiceLB pods never received 80 and 443, and the gateway's
  LoadBalancer Service was reached only at the Node's InternalIP (kube-proxy's
  rule for the LoadBalancer's address). A domain whose records name another of
  the Node's addresses, such as its Tailscale address, reached nothing. Fixed
  in T019: core finds the primary Node's addresses that `D`'s and
  `identity.D`'s records name (`reconcile.RecordAddresses`, in the setting's
  status as `gatewayAddresses` and in `GatewayReady`'s message), and the
  kgateway provider sets them as the gateway Service's `externalIPs` through
  GatewayParameters' `serviceOverlay`. kube-proxy then sends connections to
  each, on any interface, to Envoy. Checked first with a throwaway Service on
  the L480: both addresses answered, from the node and from the desktop.
- **Why accepted:** `spec.externalIPs` is deprecated (KEP-5707): warnings in
  1.36, kube-proxy's `AllowServiceExternalIPs` gate off by default around
  1.40, removed around 1.43 (tentative). Serendip pins K3s at 1.36.4. The
  alternatives were worse now: portmap chaining needs a `portmap` binary in
  `/opt/cni/bin` (Cilium installs only `cilium-cni` and `loopback`; K3s keeps
  its own elsewhere), placed before Cilium writes the chained configuration or
  every new pod fails to start, a root step on installed clusters, and a change
  to spec 025's pinned values; kube-proxy replacement means taking K3s's
  kube-proxy out. A cluster with the `DenyServiceExternalIPs` admission plugin
  leaves the gateway not ready (`GatewayReady` says the Service doesn't take
  connections on the addresses).
- **Revisit:** before moving K3s to 1.40 (or when kube-proxy turns the gate
  off): chain portmap in Serendip's Cilium values (the bootstrap linking K3s's
  `portmap` into `/opt/cni/bin` first), or move to kube-proxy replacement, and
  drop the overlay.

## RP-333 — An ACME directory change removes the old directory's Issuer while an issue against it may be in flight

- **Kind:** correctness. **Status:** Watch, 2026-12-26 (spec 034 T019).
- **What:** since T019 the ACME Issuer is named after its directory, so a
  directory change (Let's Encrypt staging to production) is a new
  `issuerRef` and cert-manager issues the Certificates again; before, one
  name kept staging's certificates served and Ready. `EnsureIssuer` removes
  the old directory's Issuer in the same pass, before `EnsureCertificate`
  repoints the Certificates. The served leaf is untouched, so there's no
  gap. But if an issue against the old directory is still in flight, its
  Challenge's clean-up may need that Issuer to remove the DNS-01 TXT record
  (contract-guardian's reading of cert-manager's challenge finalizer, not
  checked against 1.21.2), so a stray `_acme-challenge` TXT record could stay
  at the DNS provider.
- **Why accepted:** a stray TXT record under `_acme-challenge` is harmless
  (the next issue writes its own), the case needs a directory change during
  an issue, and keeping the old Issuer until no Challenge names it would
  need the provider to track Orders across passes.
- **Revisit:** if a stray record or a Challenge stuck on its finalizer is
  seen after a directory change; then remove old Issuers only once no
  Challenge refers to them.

## RP-334 — The suggested records prefer any address that isn't public, even one no other machine reaches

- **Kind:** usability. **Status:** Accepted, 2026-12-26 (spec 034 T019).
- **What:** T019's check on the L480 offered its public IPv6 address as an
  AAAA value without a word, and its pod network's address (`cilium_host`)
  as an A value. Now the cluster's own ranges are left out of the Node's
  addresses (the API reads them, cached a minute), and the records, the
  address names and a wrong-address message name only addresses that aren't
  public (`httpscheck.ForRecords`) while one is left; the public ones are
  listed apart with a note, and a record naming one is a `Warning`. A
  public-only machine with another private interface (a container bridge
  such as `172.17.0.1`, a cloud provider's internal network) is offered that
  interface, which may be unreachable from where the person works.
- **Why accepted:** the note under the records names the public address
  that was left out, so the choice is visible, and the safe default for
  "nothing inbound" is the private one. Telling a reachable private
  interface from an unreachable one needs more than the addresses (the
  interface's name or route), which the agent doesn't report.
- **Revisit:** if a cloud-VM install is supported: have the agent report
  each address's interface and leave container bridges out.

## RP-335 — HTTPS on costs about 11.6 MiB of idle memory on the L480

- **Kind:** performance. **Status:** Accepted, 2026-12-26 (spec 034 T019,
  criterion 18).
- **What:** on the L480, ten one-minute samples with HTTPS off and ten with
  it on (`lab.serendipinfra.com`, Let's Encrypt production) put what HTTPS
  adds or changes at about +11.6 MiB: cert-manager's controller +8 Mi (it now
  watches the ACME Issuer, Orders and Challenges), kgateway's controller
  +5 Mi, `serendipd` +2.6 MiB (the TLS listener, the key pair read every 30 s,
  RP-322), ServiceLB's pod for the LoadBalancer +2 Mi and ThunderID +2.1 Mi,
  against the gateway's Envoy −7.9 Mi. CPU is about +0.5% of a core
  (`serendipd` +0.21%). Spec 034's build with HTTPS off costs +0.95 MiB over
  the release. `profiles/edge-1/bench/results/2026-12-26-spec034-l480/`.
- **Why accepted:** each part is something HTTPS needs (issuing and renewing,
  the TLS listeners, the gateway reachable at the records' addresses), the
  biggest is cert-manager's own cache, and 11.6 MiB is about 0.15% of the
  L480's 7.7 GiB. The node used 67 MiB more overall, but the samples are an
  hour apart and the observability package grows as it ingests, so that part
  isn't attributed to HTTPS.
- **Revisit:** on the T470 benchmark, or if cert-manager's memory grows with
  the number of Orders it keeps.

## RP-336 — Right after a restart, the HTTPS setting reads not Ready for about a minute

- **Kind:** honesty and noise. **Status:** Accepted, 2026-12-26 (spec 034
  T020).
- **What:** when `serendipd` starts, the HTTPS reconciler's first pass runs
  before the capabilities it depends on have re-checked the installed stack.
  So the setting's `Ready` goes False with the waiting step's reason ("the
  gateway capability isn't ready: still being set up, or unavailable", then
  the same for the application platform), and `serendipd` logs "https: not
  ready" once per change, until they answer. On a Google Cloud VM
  (e2-standard-2) it lasted 59 s, 07:09:14 to 07:10:13
  (`specs/034-https/verification.md`, criterion 17). The gateway, the
  console's TLS listener and sign-in kept serving throughout. The
  certificates step stayed Ready (its condition's transition time is from
  before the restart), and `certificateHealth` rules and the console's banner
  read only the certificates' conditions, so neither reacts. The settings
  page and `serendip https show` say not Ready meanwhile.
- **Why accepted:** it's RP-036's case for the HTTPS setting: while the
  capabilities can't be read, "can't confirm right now" is the honest state,
  and it clears without anyone acting. RP-318 already keeps the gateway and
  the DataPlane from being changed meanwhile, so nothing flaps.
- **Revisit:** with RP-036: if people take the flicker for an outage, keep
  the last observed steps with a "not re-checked since the restart" note
  instead of going not Ready.

## RP-337 — The internal CA has no name constraints: an Owner's domain choice is what clients trusting it trust

- **Kind:** security. **Status:** Accepted, 2026-12-26 (spec 034 T022's
  security review).
- **What:** the internal CA (RP-208) signs whatever domain the HTTPS
  setting names, and its root carries no name constraints. Spec 034's
  console steps ask people to add that root to their machines' and phones'
  trust stores, so a setting naming someone else's domain (`bank.example`,
  internal CA) gets a certificate those clients accept for it. With control
  of their DNS, whoever chose it could stand in for that site to them.
- **What holds it:** since T022, choosing the domain is an Owner's at `/`
  (`authorization.md`, "HTTPS and certificates"), or their assistant's
  through MCP, audited as the assistant with the Owner as sponsor; a
  Contributor can't. The change is audited and moves the console, so it's
  seen. Reading the CA's key (RP-208) was already enough to sign any name.
- **Why not constrained now:** a name constraint ties the root to one
  domain, so a change of domain (decision 12 supports it, and the address
  name can change with the LAN address) would need a new root, which every
  browser, CLI and agent must trust again.
- **Revisit:** before v1 GA (hardening backlog): a root constrained to the
  install's domains, re-made only when the domain leaves them; or a
  constrained intermediate per domain under an unconstrained offline root.

## RP-338 — A join code an old agent sends over plain HTTP is refused unread, so it stays redeemable

- **Kind:** security. **Status:** Accepted, 2026-12-26 (spec 034 T022's
  security review, below its reporting bar).
- **What:** since T013 plain HTTP serves only node routes with a node
  token; `POST /agent/join` over plain HTTP is a 403 read unseen, so the
  invitation's code isn't spent. If a person runs a pre-034 agent binary by
  hand with a new code, it crosses the LAN in the clear, and someone
  watching could redeem it over TLS within the invitation's life. The join
  would still wait for a person's approval, showing the new machine.
- **Why accepted:** it takes an old binary run by hand against the printed
  command's advice, a passive listener on the path and an approval given
  for a machine that isn't the one that failed. Before spec 034 every code
  crossed in the clear (RP-170). Spending the code would mean reading a
  body over plain HTTP, which `plainServed` exists to avoid.
- **Revisit:** if invitations are used from scripts that may carry an old
  agent: spend a code seen over plain HTTP (its hash only), or shorten an
  invitation's life.

## RP-339 — Replacing the internal CA isn't handled: the agent channel hands out the old CA until its own certificate is reissued

- **Kind:** correctness. **Status:** Watch, 2026-12-26 (spec 034 T022's
  review).
- **What:** the agent channel re-reads the internal CA only when its own
  certificate's Secret changes (`cmd/serendipd/agenttls.go`). If the CA's
  Secret were replaced without the leaf being reissued, install scripts and
  moving agents would keep getting the old CA until the leaf changes. Both
  stay consistent with each other meanwhile, so nothing breaks.
- **Why watch:** nothing replaces the CA today (RP-208: `rotationPolicy:
  Never`, 10 years); a restore keeps it byte for byte (T017).
- **Revisit:** with whichever spec adds CA rotation (RP-208, RP-337): watch
  the CA's Secret too, and reissue every leaf it signed.

## RP-340 — Version numbers given to releases from before the upgrade are a best effort, and permanent

- **Kind:** correctness. **Status:** Accepted, 2026-12-26 (spec 035 T006).
- **What:** migration 0021 numbers what already ran from each Deployment's
  history (at most ten releases, without dates). Where a Component's
  Deployments ran different releases, their order between each other is
  inferred, and a release only a delivery record names is put first. Such a
  number can be out of order with another, and it's never changed.
- **Why accepted:** the dates aren't stored anywhere Serendip keeps. The
  number only names a release in the console; the CLI and API keep the
  release's own name, and promotion and rollback use that. Releases that
  first run after the upgrade are numbered as they run.
- **Revisit:** if someone reports a confusing order: the platform's own
  release list has creation times, but only while the release exists.

## RP-341 — An alert that fires while a delete waits for approval makes that approval fail

- **Kind:** correctness. **Status:** Watch, 2026-12-26 (found in spec 035
  T012).
- **What:** before an approved delete runs, the store compares everything it
  would remove with what was reviewed (`checkReviewed`). The Alerts of the
  target's rules count, so one more Alert since the request makes it fail as
  stale, and nothing is deleted. An agent's request to delete an app that
  keeps failing may never go through.
- **Why watch:** it fails safely, and the console now says so before anyone
  approves. Leaving Alerts out of the comparison changes what an Approval
  covers (constitution 5), so it isn't changed in a console task. A person
  allowed to delete it can do so directly.
- **Revisit:** with the next change to approvals: treat Alerts as role
  assignments are, removed and listed but not part of the comparison
  (bug #549).

## RP-342 — A web app that asks for its files from the root opens as a blank page

- **Kind:** correctness. **Status:** Closed, 2026-12-27 (found in spec 035
  T018, when the user tried a React sample; fixed in T040).
- **What:** every app in an environment shares one host and is told apart by a
  path (`env-….<domain>/cmp-…-http`), which the gateway strips
  (`providers/application/openchoreo/defaults.go`). A page that names its files
  from the root, as a default React build does (`/static/js/…`), gets a 404 for
  them. The app is healthy, Serendip says "Running", and the page is blank.
- **Measured:** `webapp-react-nginx` from the user's sample repository: the page
  answers 200, its script and its stylesheet 404. APIs and plain pages work.
- **Fixed by** an address of each app's own, with the app at its root
  (`gateway.md`, "Exposure and addressing"). The old address still works, and
  still shows such an app blank.

## RP-343 — An app's address can be guessed from its name

- **Kind:** security. **Status:** Accepted, 2026-12-27 (spec 035 T040).
- **What:** an open port was reached under a hash
  (`env-<hash>-….D/cmp-<hash>-http`); it's now also at
  `<environment>-<app>-<project>.D`, which someone who can reach the gateway can guess.
  The old form was never a protection, but it did hide an app from guesses.
- **What limits it:** only ports a person opened have an address; the console
  says "Open to the internet or your network" where they do. The names aren't in
  public certificate logs, since the certificate is for `*.D`, and by default
  only the home network or Tailscale reaches the gateway.
- **Also:** an address is free once its Deployment is undeployed, and a later app of
  the same name gets it, with whatever a browser still keeps for that address.
- **Revisit:** when apps can be put behind sign-in at the gateway.

## RP-344 — Serendip sends each app one request after a rollout

- **Kind:** correctness. **Status:** Accepted, 2026-12-27 (spec 035 T041).
- **What:** to say "Nothing answers on port N", Serendip sends `GET /` to each open
  port of one instance, through the API server. The app sees a request no person made.
- **What limits it:** one per rollout and per restart of `serendipd`, only ports a
  person opened, no redirect followed, 4 KB read at most and nothing kept of the
  answer. While nothing listens it asks again each time the Deployment is looked at.
- **Cost:** the reconciler waits for the answer, 2 s at most for all of an app's ports,
  and three times at most when it can't tell.
- **Can't tell:** an app that opens its port only on `localhost` refuses too, which is
  right: nobody else can reach it. If the network keeps the API server from the pods,
  nothing is said.
- **On K3s** (T038, the L480) the API server reaches pods through a tunnel that answers 502
  for every failed connection, without the reason. Serendip takes that as a refusal: one
  that got no answer would run into its 2 s first. Any other failure to connect that shows
  at once (a lost route to the pods, a network rule that rejects) could so be blamed on an
  app's port, once it has lasted 30 s.
- **Revisit:** when apps can have health checks of their own.

## RP-345 — OpenChoreo 1.4 renames its API group and template functions

- **Kind:** maintenance. **Status:** Open, 2026-12-27.
- **What:** OpenChoreo is becoming OpenRiti. A merged change for 1.4 renames
  `openchoreo.dev` to `openriti.dev` and the `oc_*` template functions to `riti_*`,
  without aliases or a migration of existing installs
  (github.com/openchoreo/openchoreo, pull 5912 and issue 5864; read 2026-12-27).
- **Effect:** none while Serendip pins 1.3.1. An upgrade to 1.4 touches every object
  the provider writes, and running apps need a way over.
- **Until then:** stay on 1.3.1 with its matching modules.
- **Revisit:** when 1.4 is released and says how existing installs move.

## RP-346 — Apps from before spec 035 keep hashes for names in the cluster

- **Kind:** operability. **Status:** Accepted, 2026-12-27: new apps, groups and
  environments have names a person can read (spec 035 T042); older ones don't.
- **What:** for those, `kubectl get pods` shows `cmp-4139a05fa9-env-1950c11e8b-…` in the namespace
  `dp-openchoreo-co-app-103153ced-env-1950c11e-…`. Names come from Serendip's IDs
  (`providers/application/openchoreo/names.go`), since a delete only has the ID.
- **What can be readable** (OpenChoreo 1.3.1's source, read 2026-12-27): the names
  Serendip gives its Components, Projects and Environments, and so the pods' and the
  middle of the namespace. OpenChoreo keeps the `dp-openchoreo-co-` start and the hash
  at the end, and cuts the Project's part to 13 characters and the Environment's to 12.
- **What limits the new names:** all three kinds share one namespace, so two apps called `web`
  need different names; a Component's and an Environment's name together stay within
  63 characters (49 with logs and metrics installed); and they are stored. A code such as `-12d7` stays at the end, long names
  are cut, and a renamed app keeps the name it had first.
- **Not for apps that run already:** a new name is a new object, in a new namespace, so
  it would restart them and leave their volumes behind.
- **An older `serendipd` on the same store** looks for the hash names, and would start a
  second copy of every newer app. Going back to an older version isn't supported
  (RP-099); restore the backup from before the upgrade instead.
- **The platform's own host** for a new environment is
  `production-08c9-openchoreo-control-plane`. An app's address could only be the same if
  its app and project were named for it. Every app's own paths would still win there.
- **Giving a name isn't in the audit log,** as with addresses (RP-342): it follows from the
  create, which is.
- **Asked for** by the user on 2026-12-27 for their own `newconsole`: making the project again
  does it, and loses its version and build history.
- **Revisit when:** an install with real apps needs it. Deploying them as new apps does it.

## RP-347 — Repairing an old promotion order can choose its first environment

- **Kind:** behaviour. **Status:** Accepted, 2026-12-27.
- **What:** a Project whose first Environment was deleted through the API before spec
  035, and led to several, still names it in its promotion order. The repair
  (`dropGoneStages`) makes the first of those the start, which can be production.
- **Why accepted:** left alone, that order refuses every change and nothing new can be
  deployed. Such a delete is refused now, and the console never offered one before.
- **Revisit when:** an install from before spec 035 reports it.

## RP-348 — An image's name makes Serendip connect to the host it names

- **Kind:** security (low). **Status:** Accepted, 2026-12-27.
- **What:** to read an image's port, the control plane asks the registry in its name,
  which whoever may create an app there chooses (spec 035 item 48).
- **What limits it:** HTTPS only, no credentials, public addresses only and none of the
  cluster's (checked on the address actually connected to, redirects and sign-in hosts included), 6 seconds, 4 MiB
  a document, four at once. The answer is ports, "not found" or "can't be read", never
  why. Agents don't get it as a tool, though one with an API key and the permission can
  call it.
- **What's left:** the cluster's own addresses are refused, public ones too, but another
  device at home with a public IPv6 address, or the router's own, could be connected to.
  Only an answer that reads as a registry's gives anything back.
- **Also:** an image in a private registry, or on a private network, can't be read, so
  its port is typed in. Docker Hub counts these reads as pulls for its hourly limit.
- **Why accepted:** the cluster pulls the same name a moment later anyway.
- **Revisit when:** registry credentials are supported, or installs without internet
  report the wait.

## RP-349 — The Logs page guesses a line's level, and holds a live stream while it's open

- **Kind:** correctness. **Status:** Accepted, 2026-12-27.
- **What:** apps write their logs as they like, so "Errors only" reads the level from a
  line's own words (`ui/src/lib/logs.ts`). A line in words it doesn't know has no level
  and is left out of that filter. All levels always shows every line.
- **Also:** stored lines carry the time they were collected, up to seconds after the app
  wrote them, so stored and live lines are matched by their words and instance. The same
  words twice within 15 seconds could in rare cases show once or twice too often.
- **And:** the page is live by default, and a person may have three streams. A fourth page
  says so and shows the stored lines. A hidden tab doesn't start another stream.
- **Why accepted:** the alternative is asking every app to log in one format.
- **Revisit when:** the log package stores a level or the app's own time.

## RP-350 — Image tags don't say everything a build was made from

- **Kind:** correctness. **Status:** Open, 2026-12-27.
- **What:** a Dockerfile build's tag is its commit. Another folder or Dockerfile of the same
  commit makes the same tag, so the new image may not roll out. A plain website's tag has
  its folder and home page in it, so it isn't affected.
- **Also:** after a restore, an image that's gone is built again from its commit with the
  app's source of today. A website whose folder or home page changed since then gets another
  tag, so an environment pinned to the older version can't start it.
- **Workaround:** a new commit; for the pinned environment, deploy the newest version.
- **Revisit when:** 039, or the first report. Putting the whole source in every tag needs
  the restore to build from the source the old build recorded.

## RP-351 — Changes write a few more short rows for Activity

- **Kind:** performance. **Status:** Accepted, 2026-12-27 (spec 035 T021).
- **What:** each audit row is linked to the scopes it belongs to (`audit_scopes`), about 4.8
  rows and 0.5 KB per change. With 1,000,000 entries on the L480 that made a write 18% slower
  at p95, over the 10% the plan allowed.
- **Fixed by:** Serendip's own status writes, over nine in ten rows, have no link: the page of
  the resource they changed reads them from the log itself. A status write is then 6.0% slower
  at p95 than before migration 0024 (21.5 against 20.3 ms): finding the owners, and the new columns.
- **What that gives up:** those entries aren't on the pages above their resource, even with
  Serendip's own shown. Other changes still write all their links.
- **Also:** after the upgrade, older rows are filled in beside everything else, 500 at a time.
  A million took 16.5 minutes on the L480 (with all the links), and writes meanwhile waited 64 ms
  at most. Until it's done, older entries are missing from Activity, the newest first to appear.
- **Revisit when:** someone needs Serendip's status writes for a whole Project.

## RP-352 — A page of Activity can be short, and a narrow role sees only its own part

- **Kind:** trade-off. **Status:** Accepted, 2026-12-27 (spec 035 T020).
- **What:** a page looks at 50,000 entries at most, and for about 250 ms (T021: on the L480, 50,000
  entries that aren't in memory took up to 3.9 s). A filter that matches little gives a short
  or empty page with a `next`, so a client must go on until there's none. The `next` is sealed
  with a key each start makes anew, since a page can end at an entry the caller may not read;
  after a restart, paging starts again (400).
- **Also:** someone whose only role is on an Environment sees nothing on a Component's page:
  only scopes with a role on them, or above them, are read. The same entries are on the
  Environment's own page.
- **Why accepted:** one request can't hold the reader for long, and nothing about
  other Projects affects a page.
- **Measured:** T021, 1,000,000 entries on the L480: every filter's first page within 500 ms at p95.
  One that matches nothing answers empty after about 260 ms, with a `next`.
- **In the console (T023):** the list goes on by itself through 40 short pages, then says nothing was
  found so far and offers to look further back. After a restart it starts again on its own.
- **Revisit when:** people find that confusing. An index for a filter would cost every write.

## RP-353 — Activity shows an Approval's reason, and titles and summaries people write

- **Kind:** risk. **Status:** Accepted, 2026-12-27 (spec 035 T020).
- **What:** these short texts are shown to whoever may read the resource, since an entry is
  hard to understand without them. Someone could type a password into one.
- **Kept small by:** a text with something shaped like a well-known token, or an address with a
  sign-in, is hidden; long ones are cut at 200 characters. Whoever sees one could already
  read it on the resource itself, while it's there.
- **Revisit when:** someone does type a secret into one.

## RP-354 — A new version of the platform can bring a writer the protection doesn't know

- **Kind:** risk. **Status:** Accepted, 2026-12-28 (spec 035 T024).
- **What:** protection lists by name who may write the platform's objects. If an upgrade of the
  platform's charts renames a controller's service account or adds one, enforcing refuses it, and
  deploys, deletes or the upgrade itself stop working.
- **Kept small by:** the charts' versions are pinned; `t024-life.py` with `t024-policies.sh` shows
  every writer of a new version in a few minutes; break-glass gets past it.
- **Also:** whoever can run a pod as one of the listed service accounts passes as it. That's an
  administrator's right in those Namespaces, like impersonation.
- **Also:** an app's Namespace is known by its label, and changing labels isn't refused. A cluster administrator
  who first removes the label can then delete it: anyone who may change and delete Namespaces, not only who may remove the protection.
  No role of Serendip's gives that.
- **Revisit when:** any platform chart's version changes: run the check again before the pin moves.

## RP-355 — Serendip's own certificate can't be revoked, and has every right in the cluster

- **Kind:** risk. **Status:** Accepted, 2026-12-28 (spec 035 T025).
- **What:** Kubernetes has no way to revoke a client certificate. Whoever copies Serendip's kubeconfig
  has its rights until the certificate ends, a year at most, renewed ones included: renewing
  doesn't end the one before.
- **Kept small by:** the file is 0600 and Serendip's own user's, like the administrator's copy it
  replaces. Deleting the ClusterRoleBinding `serendip-control-plane` ends every such certificate's
  rights at once; it stops Serendip too, until `serendipd cluster-identity ensure` runs again, and
  that gives the copied one its rights back while it lasts.
- **Also:** after a theft, only a new cluster CA ends the copied certificate for good.
- **Revisit when:** Serendip can run with narrower rights than cluster-admin.

## RP-356 — A release whose protection rules differ shows in Activity as a gap

- **Kind:** trade-off. **Status:** Accepted, 2026-12-28 (spec 035 T027).
- **What:** Serendip compares the cluster's admission policies with the ones it writes itself. After a
  move to a release that writes them differently, the first pass finds them `changed` and corrects
  them, and Activity has the same two entries as when a person had altered them. The entries are true
  (the rules weren't this release's), but don't say why.
- **Kept small by:** both entries are within a minute of `serendipd`'s start, by Serendip itself.
- **Revisit when:** a release changes the rules; a rule version on the policies would tell the two apart.

## RP-357 — The report of direct changes goes by the name a tool gives itself

- **Kind:** limit. **Status:** Accepted, 2026-12-28 (spec 035 T028).
- **What:** the cluster records which tool wrote a field, by the name the tool gave, and not who used
  it. So these aren't reported: a tool that calls itself `serendip`, `helm` or `manager`;
  a person's own `helm` on the platform's charts; a program in Go that names nothing (`Go-http-client`, which
  Serendip was before T025); and a `kubectl apply` to the platform's own roles, which its
  install job writes the same way. A deletion (of an object or a field), or a
  change written over since, leaves nothing at all: an empty report doesn't prove that nothing was changed.
- **Kept small by:** the route, the CLI and the docs say it's the cluster's own record. While the protection
  enforces, the cluster goes by the user, which a tool can't choose, and refuses all of them.
- **Memory:** the report reads each kind's list from the API server's cache, which may answer it whole
  instead of by the page: one kind's metadata at a time, while the page loads. On the L480 that took
  0.5 s for all kinds instead of 4 s (T038).
- **Revisit when:** somebody needs to know who, which takes the cluster's audit log.

## RP-358 — A process can be made to outlive the terminal it was started from

- **Kind:** limit. **Status:** Accepted, 2026-12-28 (spec 035 T030; built in T031).
- **What:** neither kind nor K3s ends what a terminal started when its connection closes: after an
  orderly close, even the shell stays (`testdata/t030-shells.txt`). Serendip therefore ends
  every process that carries the session's mark in its environment. A process started with a cleared
  environment (`env -i`) has no mark and stays until the container restarts. So does everything if the
  sweep can't run: an image without `grep`, or an instance that can't be reached. A child that became
  another user (`su`) stays too, even in a container that is root: without the ptrace capability root can't read
  its environment (seen on kind, 2026-12-28), and the entry can't say so, as the sweep doesn't know.
- **Also:** where the container's first process doesn't collect ended children, they stay in its process
  list until it restarts. They use no processor time and next to no memory.
- **Kept small by:** clearing the environment takes intent, by somebody who may run anything in that
  container anyway. The process gets no rights the app doesn't have. The page says it, and
  the session's entry says when the sweep couldn't run.
- **Revisit when:** the container runtime ends an exec's processes with its connection.

## RP-359 — A terminal whose network vanished can stay open on the server for up to 10 minutes

- **Kind:** limit. **Status:** Accepted, 2026-12-28 (spec 035 T032).
- **What:** when a connection closes, the server ends the terminal at once. When the network just goes away and
  something between (a proxy, Docker Desktop's network) keeps its side of the connection open, the server can't tell
  it from a person who reads and doesn't type. It ends at the idle limit. The CLI itself says the connection is lost
  after about a minute.
- **Kept small by:** nobody else can reach that terminal, the sign-in and the permission are still checked every
  30 seconds, and it only takes one of the person's two places.
- **Revisit when:** people run into the limit of two after losing their network. The CLI and the page send their
  size every 20 seconds, so its absence could end one sooner.

## RP-360 — Two secrets in one place could have the same name

- **Kind:** behaviour (naming). **Status:** Closed, 2026-12-28 (found in spec 035 T034, fixed the same day at the
  user's word: the console and the API can't have two rules).
- **What:** the API took a second Secret with a name its Project already had. Only the console refused it.
- **Fix:** the store keeps names unique within a Project, an Application, and the platform's own (`resource.SecretKey`,
  migration 0027), so the API, CLI, MCP and console all get the same 409. Of pairs that existed, the later one
  is named in the log at the start and keeps working until someone renames or removes it. If the older one of such a
  pair goes, the later one holds the name from its next write. A Secret belongs to one place: two owners answer 400.
- **Azure:** Key Vault's names are unique in a vault too; there, setting a taken name makes a new version of that secret.
  Here creating is refused, so nobody replaces a value by accident; replacing is its own action.

## RP-361 — Changing a default provider replaces nothing that runs

- **Kind:** behaviour (providers). **Status:** Accepted, 2026-12-28 (spec 035 T035).
- **What:** a capability's default is read by the first setup only. Changed later, it's a recorded choice: nothing is
  installed, moved or stopped, so the record can differ from what runs.
- **Why accepted:** every capability has one built provider today, or was chosen when the cluster was made, so there is
  nothing to switch to unless someone registers a provider through the API. The console says the choice is only recorded.
- **Revisit:** when a second provider of any capability is built; switching then needs a migration of its data.

## RP-362 — A person's own AI tool can drive the CLI's terminal as that person

- **Kind:** security. **Status:** Accepted, 2026-12-28 (spec 035 plan's Risks; written in T037).
- **What:** `serendip deployments terminal` works for a person who signed in themselves. An AI tool that
  runs commands on that person's machine, with their sign-in, can start it too. The server can't tell the
  two apart, so Activity names the person. In the terminal the tool can read every Secret given to the app.
- **Narrowed, 2026-12-29 (spec 040 T011):** each terminal takes the person's password in their browser, so a tool can't open one
  unseen. It still can when the person enters it without asking why, or when the tool drives a console where they did within 5 minutes.
  With an Owner's sign-in it can also add another person, give them the role and sign in as them; each step is in Activity.
- **Kept small by:** the ways an assistant is known by are refused: MCP has no terminal tool, and agents,
  delegated assistants, investigation runs and API keys are turned away. The CLI wants a real screen, which stops a
  tool that only pipes commands, not one that makes a pseudo-terminal. Terminals are off in an Environment until an
  Owner allows them, and opening one is always recorded.
- **What to do:** leave terminals off where the Secrets matter (production), and give Terminal User only to
  those who need it.
- **Revisit when:** passkeys come (spec 040 part 2), whose prompt can't be answered by something that knows the password.

## RP-363 — Serendip's words on the sign-in page show for every application of ThunderID's

- **Kind:** behaviour. **Status:** Accepted, 2026-12-28 (spec 035 T039's review).
- **What:** ThunderID keeps texts for the whole install, not for one application. "Sign in to Serendip" is also what an
  application that an operator registers there shows, and it replaces their own wording of those two texts. The
  colours and layout are per application, and an operator's own are left alone.
- **Why accepted:** Serendip's ThunderID is for Serendip's own sign-in, and its console isn't open to browsers.
- **Revisit when:** the "People and sign-in" spec opens that console or lets other applications sign in there.

## RP-364 — Several sign-ins of one person in the same second can fail

- **Kind:** behaviour. **Status:** Accepted, 2026-12-28 (seen in spec 035 T039).
- **What:** four browsers signed in as the same person at the same moment, and ThunderID refused the code of two
  (`invalid_grant`). The console said the sign-in couldn't be verified and offered to try again. The cause isn't
  confirmed. Sign-ins five seconds apart all worked.
- **Why accepted:** it took a script to see it, and it fails closed.
- **Revisit when:** a person reports it, or many people sign in at once.

## RP-365 — The protection's rules don't go by which application platform is chosen

- **Kind:** limit (architecture). **Status:** Accepted, 2026-12-28 (spec 035 T039's `contract-guardian` review).
- **What:** the protection's rules are the built application platform's, made whenever there is a cluster, without
  asking the Provider Registry which platform is chosen.
- **Why accepted:** there is one application platform. The rules have to hold before it's installed, so
  nothing is chosen yet when they're made.
- **Revisit when:** a second or an `external` application platform is built: ask the registry then.

## RP-366 — A new version that fails after its first 10 seconds still replaces the working one

- **Kind:** availability. **Status:** Accepted, 2026-12-28 (found in the user's walk of spec 035's journeys).
- **What:** a new version replaces the old one once its pod has stayed up for 10 seconds. Nothing asks whether it answers
  requests, so one that runs without answering, or that stops later, takes the working version's place. An app
  with a volume stops its old version first, so the 10 seconds don't help it. Neither do they help a Deployment pinned
  or rolled back to a release from before the setting. Each rollout takes 10 seconds longer.
- **Why accepted:** the usual crash, at the start, is caught, and *Roll back* is one click. Asking the app needs a check that
  fits every app: a wrong one would keep good versions from starting.
- **Revisit when:** apps get health checks of their own (Azure Container Apps checks the port by default).

## RP-367 — Asking for the password again guards a secret's value, not every way to it

- **Kind:** security. **Status:** Accepted, 2026-12-28 (spec 035 T054).
- **What:** the console's session gets a secret's value only within 5 minutes of its person's password. Someone with a stolen session,
  or at a console left open, can still do the rest that person may: give the secret to an app they control, or name it as the key of an AI connection or alert channel at an address of theirs. For those 5 minutes the session alone is enough. A sign-in of the CLI, and an API key,
  read values with no password again. It rests on `serendip-confirm`'s own flow, which an administrator of ThunderID could change: `serendipd` puts it back within the hour.
- **Terminals ask too since spec 040 T011** (2026-12-29), of the CLI's sign-in as well.
- **Why accepted:** it closes the easy way, a click that leaves nothing changed. The others leave a changed app or setting in Activity.
  Azure Key Vault doesn't ask again at all.
- **Revisit when:** passkeys come (spec 040 part 2).

## RP-368 — Serendip's credential controls all of ThunderID

- **Kind:** security. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** `serendipd` signs in to ThunderID with a credential of its own that holds the full `system` permission. Whoever reads the Secret `serendip-identity-client` controls everyone's sign-in. A platform backup holds it too, encrypted (T014).
- **Why accepted:** no more than the administrator's password allows today, with the same custody. ThunderID 1.0.4 has narrower permissions for people and groups, but none for the apps, flows and pages Serendip sets up.
- **Revisit when:** ThunderID has a permission for applications, flows and design.

## RP-369 — Only Serendip refuses a blocked person

- **Kind:** security. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** blocking is Serendip's own check. ThunderID 1.0.4 has no switch for it, so a blocked person can still sign in at ThunderID itself, and in any other application that uses it.
- **Why accepted:** nothing else uses this ThunderID today, and every request to Serendip is refused.
- **Revisit when:** ThunderID 2.0 is stable (it can suspend a person), or an app of a user's signs people in with this ThunderID.

## RP-370 — ThunderID's management API must stay off the public address

- **Kind:** security. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** Serendip's rules about who may manage whom are its own. They hold only while people can't reach ThunderID's management API directly. The route lists exactly which paths are public; a pod inside the cluster can still reach the API, and needs a token.
- **Why accepted:** the list exists since spec 015. `TestIdentityPublic_Live` (T012) asks a real gateway for the rest with Serendip's own token, plainly and by detours, and gets nothing. Run it again for a new ThunderID or kgateway.
- **The private console** (`serendipd identity console`) serves that API on `127.0.0.1` while it runs: other users of the machine can reach it, and need a sign-in as anyone does.
- **Revisit when:** a ThunderID upgrade adds or moves a path, or network rules between namespaces are built.

## RP-371 — ThunderID insists on steps Serendip's link flow never uses

- **Kind:** maintenance. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** a flow of that kind must hold the steps that create a person, though ours sets a password for someone who exists. They sit on a branch only a caller with ThunderID's management permission can take.
- **Why accepted:** tried on 1.0.4: a stranger can't start the flow, and the branch isn't offered to the person with the link.
- **Revisit when:** ThunderID lets a recovery link be returned to an administrator without email.

## RP-372 — A group change made in ThunderID counts within 5 minutes, or an hour when it's down

- **Kind:** security, behaviour. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** Serendip keeps each person's groups for 5 minutes. A change made in Serendip counts at once; one made in ThunderID's own console waits. If ThunderID doesn't answer, the last reading counts for up to an hour. Built in T006 (`core/identity/memberships.go`); the readings are in memory, which is enough: after a restart nobody can sign in before ThunderID answers.
- **Why accepted:** better than before, when a change waits for the next sign-in or refresh. Refusing everyone's group roles as soon as ThunderID stops would lock people out during a restart.
- **Revisit when:** ThunderID can tell other systems about a change (events or webhooks).

## RP-373 — One person can remove another without a second person

- **Kind:** safety. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** removing a person or a group records an Approval and carries it out at once, after the name is typed.
- **Why accepted:** an install with one administrator could otherwise never remove anyone. The last Owner, and anyone who manages access, are protected separately.
- **Revisit when:** installs have several administrators and ask for a second person's approval (the SaaS spec at the latest).

## RP-374 — A password link is a key until it's used

- **Kind:** security. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** whoever opens a new person's or a reset link first chooses the password. It's copied by hand, so it passes through a chat or an email Serendip doesn't see.
- **Why accepted:** it works once, for 24 hours; a newer link cancels it; the person notices, since their own try is refused; making one is in Activity. Serendip isn't told when it's used.
- **Revisit when:** Serendip can send email, or passkeys arrive with part 2.

## RP-375 — A password is the only way in until ThunderID 2.0

- **Kind:** security. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** no second factor, passkey, or lockout after wrong passwords. 1.0.4 has none of these for Serendip to turn on.
- **Why accepted:** Serendip isn't opened to the internet before spec 039, which has limits on failed sign-ins (S1).
- **Revisit when:** ThunderID 2.0 is stable (authenticator codes, lockout), or spec 039 starts.

## RP-376 — Serendip depends on ThunderID flows of its own making

- **Kind:** compatibility. **Status:** Accepted, 2026-12-29 (spec 040 plan).
- **What:** links, sign-out and the sign-in page are flows Serendip writes in ThunderID's own format, and 2.0 splits ThunderID into two parts. ThunderID 1.0.4 has one onboarding flow at a time, so its own console can't invite people any more.
- **Why accepted:** they sit in one package and the trials are kept as scripts, to run again on a new version. ThunderID is pinned, and is never updated with OpenRiti.
- **Revisit when:** a new ThunderID version is considered: run the trials first.

## RP-377 — Groups inside groups cost one call per group

- **Kind:** performance. **Status:** Accepted, 2026-12-29 (spec 040 T006).
- **What:** a role reaches people through a group inside a group, and ThunderID 1.0.4 can't list the groups around one. Serendip reads every group's members instead, at most once a minute and only while people are active: about 2 ms a group. Past 1,000 groups, or 20,000 members in one, it can't say, and then only the last reading and roles given directly count.
- **Measured, 2026-12-29 (T017):** ten people active in 50 groups took `serendipd` from 0.14% to 0.17% of a core, and ThunderID from 0.02% to 0.03%, on the desktop's kind. Not measured on the L480.
- **Why accepted:** leaving nested groups out would take access away from existing installs, since tokens include them.
- **Revisit when:** ThunderID can answer a person's groups with those around them, or an install has hundreds of groups.

## RP-378 — A User Administrator can take over someone who has powerful roles but manages nobody

- **Kind:** security. **Status:** Accepted, 2026-12-29 (spec 040 T007).
- **What:** only an Owner may make a password link for someone who can manage access, people or groups. For anyone else a User Administrator may, and whoever opens that link signs in as them: a Contributor at `/`, or a Secrets Officer, who reads every Secret's value.
- **Why accepted:** it's what the spec says, and what Entra ID does. Making a link is in Activity, and the person notices, since their password stops working. A stricter rule would leave a User Administrator unable to help most people.
- **What to do:** give User Administrator only to someone you'd trust with the roles of the people they manage.
- **Revisit when:** installs have User Administrators who aren't Owners and people who hold Secrets roles.

## RP-379 — A group removal the identity provider didn't take leaves the access until it does

- **Kind:** security. **Status:** Accepted, 2026-12-29 (spec 040 T009).
- **What:** taking someone out of a group is recorded, then made at ThunderID. If ThunderID answers reads but not that write, the person keeps the group's roles until a retry works. Removing a person or deleting a group takes the access away at once.
- **Why accepted:** the request answers 503 and says it isn't done, and Serendip goes on trying. Leaving the group out meanwhile would also have to leave out the groups around it, which another of the person's groups may still bring.
- **What to do:** if it can't wait, block the person: that counts at once.
- **Revisit when:** someone meets it, or ThunderID can say through which group a person is in another.

## RP-380 — Changing people holds up changes of roles

- **Kind:** performance. **Status:** Accepted, 2026-12-29 (spec 040 T009).
- **What:** adding, removing or changing people and groups holds the lock on role assignments while it calls the identity provider: 20 to 125 ms on `serendip-t040`, and up to 40 seconds when it doesn't answer. Other changes of roles, people and groups wait. Reading and signing in don't.
- **Why accepted:** without the lock, two Owners could remove each other at the same time. These changes are rare.
- **Revisit when:** an install has hundreds of groups, or people are imported in bulk.

## RP-381 — A command on the server and `serendipd` can overwrite each other's change at ThunderID

- **Kind:** reliability. **Status:** Accepted, 2026-12-29 (spec 040 T012).
- **What:** ThunderID replaces a person, or a client, as a whole. `serendipd` makes its own changes one at a time, but `break-glass reset-password` and `identity console` are processes of their own. If one writes between the other's read and write, a few milliseconds, the first change is lost: a new sign-in stamp, a password link's, or a redirect address.
- **Why accepted:** it fails closed. Earlier sign-ins stay refused, and the person can't sign in until `serendipd` writes the stamp again, within the hour. A lost link is made again with the same command.
- **Revisit when:** ThunderID can change one attribute, or refuses a write based on an old version.

## RP-382 — Serendip asks cert-manager for another try when Let's Encrypt hasn't caught up with itself

- **Kind:** reliability. **Status:** Accepted, 2026-12-30 (spec 040 T018).
- **What:** Let's Encrypt may answer from a server that hasn't seen the account just registered, or the challenge just validated. cert-manager takes that as a failure and waits an hour. The first issue on the staging cluster met both, one after the other. Serendip now asks for another try at its next pass, at most twice, by setting the Certificate's `Issuing` condition as `cmctl renew` does.
- **Why accepted:** without it, a new install could have no HTTPS for an hour or more. The costs: Serendip writes a status that is cert-manager's, guarded by the version it read. It knows the two failures by their text, so a new wording turns the retry off and the hour's wait comes back. If both retries fail too, cert-manager's own wait has grown from one hour to about four. A retry is only in serendipd's log, not in Activity.
- **What to do:** for a certificate that waits, `cmctl renew -n serendip-system <certificate>` tries at once.
- **Revisit when:** cert-manager is upgraded (check the two messages), or it retries these by itself.

## RP-383 — A new password may be the old one

- **Kind:** security. **Status:** Accepted, 2026-12-30 (spec 040 T019, seen by the user on staging).
- **What:** changing or resetting a password accepts the one it had before. ThunderID 1.0.4 keeps no history and doesn't compare. The page behind a password link is its own, so Serendip never sees what's typed there.
- **Why accepted:** a check in Serendip would cover only *Change password*, and needs ThunderID's direct sign-in, a second way in that's off now. After a leak, a person who resets to the same password is no safer; *Block* works meanwhile.
- **Revisit when:** ThunderID ships password history (#5749, planned for February 2027).

## RP-384 — Two apps' names can join up to the same address

- **Kind:** correctness, security (low). **Status:** Accepted, 2026-12-30 (spec 040 T019 review).
- **What:** an address joins names with hyphens. A production app `dev` in a project `web-shop` and an app `web` in `shop`'s `dev` both come to `dev-web-shop`. A project may also have two production environments. The first to ask gets the plain name, the other one with letters of its own, so a person who can rename things can take a name another app would have got next.
- **Why accepted:** a name an app has, or had, is never taken from it, so no link given out leads elsewhere. Another separator would make every address longer to prevent a rare case.
- **Revisit when:** apps can have domains of their own, or projects belong to people who don't trust each other (Serendip Cloud).

## RP-385 — The sign-in service still tells an unknown person from a wrong password, to a program

- **Kind:** security (low). **Status:** Accepted, 2026-12-30 (spec 040 T019, signing in by email).
- **What:** the sign-in page says the same for both. Behind it ThunderID 1.0.4 answers with a different code for each (`FET-1001`, `FET-1005`), so a program can find out which emails and usernames have an account. This was so for usernames before; emails are easier to guess.
  An operator's own copy of the page's design keeps ThunderID's words, which differ too. The words are for the whole ThunderID, so another app signed in through it gets them (RP-363).
- **Why accepted:** ThunderID has no setting for it, and Serendip isn't open to the internet yet.
- **Revisit when:** spec 039 limits failed sign-ins (S1), before anything is public, or ThunderID answers alike.

## RP-386 — A custom role with a wildcard gains the rights over people and groups when Serendip is updated

- **Kind:** security (low). **Status:** Accepted, 2026-12-30 (the security review of spec 040).
- **What:** a custom role with `*` or `*/read`, made before spec 040, covers the new `serendip/people/*` and `serendip/groups/*` too, everyone's email included. The built-in roles leave them out; a hand-made copy of Contributor doesn't, and at `/` its holders can manage people and groups.
- **Why accepted:** an Owner wrote the wildcard, and Azure's custom roles work the same way. Owners, and whoever manages access or people, stay out of reach of such a role, and nobody gives more than they may (RP-378 has what remains).
- **How to see it:** the guide `docs/guides/people-and-groups.md` says what to add to such a role.
- **Revisit when:** new actions of this weight come: an update could list the custom roles that gain them.
