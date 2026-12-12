# Verification: Spec 037, disable K3s's bundled Traefik

## T001: POC on a throwaway VM (2026-12-12)

One Google Cloud VM (`small3-1`, e2-standard-2, `asia-southeast1-a`),
K3s v1.36.4+k3s1 with Cilium through `serendip-agent bootstrap --cni
cilium` (spec 031's build). Each step was done by hand, the way the
plan will do it. Deployed 08:50 Sri Lanka time and torn down after the run; only the `default` network is left.

### Case A: Traefik first (the L480's case)

- Traefik up 2 min after the bootstrap. Its chart `traefik-crd
  40.1.4+up40.1.0` installed **Gateway API v1.5.1** (8 CRDs: backendtlspolicies, gatewayclasses, gateways, grpcroutes, httproutes,
  listenersets, referencegrants, tlsroutes). Each was annotated
  `helm.sh/resource-policy: keep`, labelled `managed-by: Helm` and in
  release `traefik-crd`. The chart's own 31 `traefik.io` /
  `hub.traefik.io` CRDs carried no `keep`. The chart installs no
  admission policy.
- Made: a GatewayClass, a Gateway and an HTTPRoute (namespace `poc`).
- Step 2 by hand: the Gateway API CRDs' `meta.helm.sh/release-name`,
  `-namespace` and `managed-by` removed (`keep` stays).
- The drop-in `/etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml`
  (`disable+: [traefik]`), then `systemctl restart k3s`: 13 s. **Every
  Traefik part was gone 32 s later**: both HelmCharts, the Deployment,
  the Service, the ServiceLB pod, the installer pods, both Helm
  releases' Secrets, and the manifest.
- **All 8 Gateway API CRDs kept their UIDs; the GatewayClass, Gateway
  and HTTPRoute kept theirs.** The 31 Traefik CRDs were deleted (as
  expected: no `keep`).
- A second restart: Traefik stays gone. On every start K3s writes
  `traefik.yaml` and then deletes it at once (event
  `DeletingManifest`), so nothing is ever deployed.
- The agent's settings reader (`agent/ops` `serverSettings`, run on
  copies of the VM's drop-in and unit): `disable=traefik
  disable-network-policy=true flannel-backend=none
  secrets-encryption=true`. So `disable+:` is read as the plan assumes.

### Case B: Serendip first (T030's case)

- K3s uninstalled and bootstrapped fresh; Serendip's pinned Gateway API
  v1.6.1 applied as soon as K3s was ready (the manifest's SHA-256
  `24d931f2…` equals `providers/internal/gatewayapi`'s). Both Traefik
  installers then failed and restarted (the `traefik-crd` one on the
  existing CRDs); no `traefik.io` CRD was installed (the chart failed
  as a whole).
- The drop-in and a restart: **the installer pods and jobs were gone 43 s
  later**. The Gateway API CRDs were unchanged (same UID, v1.6.1, no
  Helm ownership).

### Case C: the drop-in before the install (new installs)

- K3s uninstalled; the drop-in written; bootstrapped. 2.5 min later: no
  Traefik HelmChart, Deployment, Service, pod, Job or CRD at any point;
  only Cilium's HelmChart. No Gateway API CRDs (Serendip installs them).

### What this changes

- **No plan amendment.** Every unconfirmed point held: the Gateway API
  definitions and their objects are kept; `disable+:` in a drop-in
  works and the agent reads it; an uninstall where the chart never
  installed ends cleanly (B); the `traefik.io` CRDs go.
- **A correction to plan fact F5:** K3s v1.36.4 ships Gateway API
  **v1.5.1**, not v1.6.1. The L480's CRDs read v1.6.1 because Serendip's
  gateway provider upgraded them in place while Helm still owned them
  (exactly the two-owners problem). After the migration Serendip owns
  them alone, so nothing will change their version back.
- The chart installs no admission policy: step 2 needs only the CRDs
  (the safe-upgrades policy is Serendip's own).

## T008: Live on Google Cloud (2026-12-12)

Three VMs (`small3-1` e2-standard-2 8 GB, `small3-2`/`-3` e2-medium
4 GB, `asia-southeast1-a`), deployed 04:38 and torn down 06:25 UTC; only
the `default` network is left. Builds: this spec's at `fd568c5`, then
with T008's fixes (Amendment 1); the "old build" is spec 031's agent
(no drop-in in its bootstrap). Each machine was wiped (K3s uninstalled,
Serendip's state removed, rebooted) between runs.

**Runs:**

- **Run 1, new install, `serendipd` at once:** new agent bootstrap
  04:40:17–04:41:46, `serendipd` started at once, ready 04:45:04. Then
  `small3-2` joined as a worker and `small3-3` asked to join: HA plan
  (8 steps) Succeeded 04:51:08–04:59:46.
- **Run A, Serendip first, one machine:** old agent bootstrap
  05:06:49–05:07:10, `serendipd` (new) at once, ready 05:11:28. Both
  Traefik installers crash-looped: "CustomResourceDefinition
  backendtlspolicies… exists and cannot be imported into the current
  release" (T030's F15, bug #515).
- **Run B, Traefik first, three members (the L480's case):** old agent
  bootstrap 05:27:17; Traefik Ready 05:29:43 with 8 Gateway API
  definitions v1.5.1 owned by release `traefik-crd`; `serendipd` started
  after (ready 05:32:39) and upgraded them in place to v1.6.1, still
  Helm's. A Project `t008` with `web` from the `web-server` template;
  its route and ThunderID's answered through the external gateway (200,
  302). Then the same joins: HA plan Succeeded 05:38:47–05:47:33.
- **Run C, new install, `serendipd` after a delay:** new agent bootstrap
  06:12:43–06:13:03; checked 5 min later; `serendipd` started 06:18:21,
  ready 06:21:06.

**Criteria:**

| # | Result | Evidence |
|---|---|---|
| 1 | **PASS** | At once (Run 1), at 04:42, 04:46 and 05:00, and after a delay (Run C) at 06:18 (no `serendipd` yet) and 06:21 (ready): the drop-in `60-serendip-bundled-ingress.yaml` (`disable+: [traefik]`); only Cilium's HelmChart; no Traefik Deployment, Service, Job or pod; no `traefik.io` CRD. The 10 Gateway API definitions (v1.6.1, Serendip's) carry no Helm release, `managed-by` or `keep`. |
| 2 | **PASS** | Run 1, after the HA plan: three `control-plane,etcd` members Ready. `small3-2` and `small3-3` show `SettingsDrift` False ("same cluster version and settings as the primary"). `small3-2`'s `k3s.service` runs `server … --disable=traefik …`, copied from the primary's settings (a joined server has no drop-in). No `traefik.yaml` in its manifests. In Run B the members joined with Traefik on, as the primary had it, also without drift; the removal then turned it off on all three (7). |
| 3 | **PASS** | Run A's primary: `BundledIngress` True, "present and Serendip doesn't use it (HelmChart kube-system/traefik, HelmChart kube-system/traefik-crd, Pod …helm-install-traefik-crd-…, Pod …helm-install-traefik-…); the topology plan removeBundledIngress removes it". Run B's also names the Deployment and Service. Run 1's: False, "the cluster has no bundled ingress controller", and no plan. |
| 4 | **PASS (after F2); AI agent by unit test** | The planner files the apply Approval with the plan: Pending, requested by `system:reconciler`, "a plan always waits for a person (spec 031 decision 2)". The preview after F2: "the cluster service restarts on small3-2…, then small3-3…, then small3-1… (the primary), one at a time, each Ready before the next … The bundled ingress controller is uninstalled with its own resource definitions and anything made from them. The 10 gateway definitions and every gateway and route are kept … it takes no copy of them". The plan's steps name each server. Nothing changed before the apply. A Contributor's `plan apply` and `approvals request` were refused (403, "missing serendip/topologyplans/apply/action", Owner-only since spec 031), each audited as a deny. An agent's request waiting for a person: `TestApprovals_DrainByOwnerAndByAgent` (`api/node_handler_test.go:312`). Audit since 05:48: reconciler writes to plans (31), approvals (9) and operations (6); each node's agent 6 operation writes; the Owner's 2 approval decisions; 3 denies. |
| 5 | **PASS (after F3)** | Run B, second plan (06:03:06–06:04:48, 1 min 42 s): 62 objects; "8 gateway definitions changed"; each server "Ready again; its settings: disable=traefik …"; "all 62 objects counted before are present, with the same IDs"; final check "no part of the bundled ingress controller left, the gateway definitions Serendip's alone, every member's settings the primary's". After: no Traefik HelmChart, Deployment, Service, ServiceLB DaemonSet, Job, pod or `traefik.io` CRD; all 10 definitions v1.6.1 with the same UIDs, `keep`, no Helm marks; the Gateway, GatewayClass and both HTTPRoutes with the same UIDs; both routes answered 200/302 in all 65 samples (every 2 s). The first plan stopped on F3 (below) with the same result on the cluster. |
| 6 | **PASS** | Run A (05:13:55–05:15:14, 1 min 19 s): 59 objects; 10 definitions claimed; `small3-1` Ready again in 39 s with `disable=traefik`; all 59 kept; final check passed. After: only Cilium's HelmChart, no installer pod or Job, the definitions' UIDs unchanged (`backendtlspolicies` 42f13041… before and after). Condition False. |
| 7 | **PASS** | Run B: the members restarted one at a time, the primary last (37 s, 36 s, 23 s), each Ready before the next. The API polled on all three every 2 s: one server down in 2 of 65 samples (06:04:04 `small3-3`, 06:04:27 `small3-1`), never all three. The first plan likewise (2 of 56). After: `SettingsDrift` False on both members, the primary the reference. An HA plan approved alongside: the removal stayed Approved while it ran, then was superseded when the membership changed and proposed again for three members (decision 3). |
| 8 | **PASS** | Run A, Traefik put back by hand, then `https-listen-port: notaport` planted in `/etc/rancher/k3s/config.yaml.d/99-t008-break.yaml`: plan Failed at step 3, "disableBundledIngress on small3-1… failed: restart k3s: systemctl: exit status 1 …", with the state "the machines in the steps before have the bundled ingress controller turned off; this one may have it off, its cluster service restarting: check that it's Ready, then apply a new plan … (operations.md, "The bundled ingress controller")". Nothing deleted. With the bad file removed, K3s started with the drop-in already written and Traefik went. Then F1 (below). |
| 9 | **PASS** | After each success no plan was proposed (60 s, Run A; 5 min, Run B). `plan apply` on a Succeeded plan: "conflict: the plan is Succeeded; only a proposed plan is applied". A repeated step changes nothing: the claim on a claimed cluster "0 gateway definitions changed"; the final check calls it again expecting 0. |
| 10 | **PASS (API, CLI); console and MCP in T009** | Everything above through the CLI, which is the API. The console's goal, steps and notice (T006) and the MCP tools need a person signed in through ThunderID: checked on the L480 (T009), as spec 031 did. |
| 11 | **Measured (Google Cloud); the L480 in T009** | Run B, three members. Traefik's pod used 19–24 MiB, its three ServiceLB pods ~0 MiB. Working set (`kubectl top nodes`) before, 06:02: 2192 / 1434 / 1604 MiB. After, 06:10, settled: 2240 / 1281 / 1594 MiB. The machine running Traefik (`small3-2`) dropped 153 MiB, and the others moved within noise after their K3s restarts. Run A's case (installers only) frees only the crash-looping installer pods. The risk register's footprint entry waits for the L480's numbers (T009). |

### Found

| # | Finding | Outcome |
|---|---|---|
| F1 | After a failed removal (criterion 8), Traefik back on: no new plan was proposed (the failed plan had the same inventory version, and decision 3 suppressed it), though the failure says "apply a new plan" and a person can't create one. | Amendment 1 (the user chose "re-propose"): proposed again while present, waiting for a person. Live: a new plan with a Pending approval 25 s after the controller came back (06:01:31). Unit test updated. RP-193 updated. |
| F2 | The apply approval's preview gave the consequence in general terms, not each server nor the count kept (criterion 4). | Amendment 1 (the user chose "name and count"): seen live (4). Unit test. |
| F3 | Run B's first plan Failed at the comparison: "3 of 65 objects are missing after the restarts: DaemonSet kube-system/svclb-traefik-0ee68825, Deployment kube-system/traefik, Service kube-system/traefik". The snapshot counted the controller's own objects (`kube-system` is a platform namespace). Run A didn't show it (Traefik never ran). The cluster itself ended as planned. | Fixed: the provider leaves them out of `ManagedObjects` (the Deployment and Service only with release `traefik`'s mark, the DaemonSet by ServiceLB's labels, both confirmed live), and `BundledIngress` lists the DaemonSet. contract-guardian: pass. To re-check, Run B's cluster was put back as at its start (Helm's marks on the 8 definitions, the drop-ins removed, each member restarted, Traefik Running); the second plan Succeeded (5). |
| F4 | Every key in `SERENDIP_API_KEYS` becomes Owner at `/` when `serendipd` starts ("migrated from unscoped API key", spec 017), so a second key isn't a non-Owner until that assignment is replaced. | By design (spec 017's migration); a test-bed note. The Contributor here got its role through `access assignments`. |

## T009: The L480 (2026-12-12)

The ThinkPad L480 (edge-1, one machine, K3s v1.36.4 with Cilium, up 12
days with Traefik installed first). Build: `spec-037` at `7da8f83`. The
store backed up first (`~/old-serendip-2026-12-12/`, SHA-256 equal to
the live store); the user ran the `sudo` steps (the agent channel's
drop-in `t037-agent.conf`, `SERENDIP_AGENT_ADDR=192.168.1.22:8089`; the
agent's install from an invitation). Raw files and the footprint:
`profiles/edge-1/bench/results/2026-12-12-spec037-l480/`.

**Before (06:36):** HelmCharts `traefik` and `traefik-crd`, the
Deployment, the LoadBalancer Service (192.168.1.22:80/443), DaemonSet
`svclb-traefik-80784fed`, two Completed installer pods; 25 `traefik.io`
CRDs; 10 Gateway API definitions at v1.6.1, 8 of them Helm's (release
`traefik-crd`, `keep`, `managed-by: Helm`), `tcproutes` and `udproutes`
Serendip's; GatewayClass `kgateway`, Gateway `serendip-external`, three
HTTPRoutes.

| # | Result | Evidence |
|---|---|---|
| 3 | **PASS** | Adopted 06:40:50 (Node `Joined`, primary, `SettingsDrift` False "Reference"). `BundledIngress` True, "present and Serendip doesn't use it (DaemonSet kube-system/svclb-traefik-80784fed, Deployment kube-system/traefik, HelmChart kube-system/traefik, HelmChart kube-system/traefik-crd, Pod …helm-install-traefik-4gv8t, Pod …helm-install-traefik-crd-4n52l, Service kube-system/traefik); the topology plan removeBundledIngress removes it". After: False, "the cluster has no bundled ingress controller". |
| 4 | **PASS** | Plan proposed 06:41:17 with its apply Approval: Pending, `system:reconciler`, "a plan always waits for a person". Preview: "the cluster service restarts on serendip-l480 (the primary) … on a cluster with one server, its API is down for about a minute … The 10 gateway definitions and every gateway and route are kept … it takes no copy of them". Nothing changed before the approval (06:50:49, `person:admin`, in the console). |
| 5 | **PASS** | Succeeded 06:50:49–06:51:29 (40 s): "98 objects counted"; "10 gateway definitions changed"; "serendip-l480 is Ready again; its settings: disable=traefik disable-network-policy=true flannel-backend=none secrets-encryption=true" (20 s); "all 98 objects counted before are present, with the same IDs"; final check passed. After: no Traefik HelmChart, Deployment, Service, DaemonSet, Job or pod, no `traefik.io` CRD; the 10 definitions v1.6.1, same UIDs, `keep`, no Helm release or `managed-by`; the GatewayClass, Gateway and three HTTPRoutes with the same UIDs; the drop-in `60-serendip-bundled-ingress.yaml`. Polled every 2 s, 237 samples (06:42–07:03): the API down in 1 (06:51:07); ThunderID's route 200 in all; the app route unanswered in all, before and after alike (F1). Workloads after: 30 pods Running; the only ones not Running are three pods of project 98ca7b752 (ImagePullBackOff, CrashLoopBackOff), failing since 7 days before and the same at 06:42. |
| 9 | **PASS (again here)** | No plan proposed after the success; `approvals_request` (MCP) to apply it again: "409 conflict: the plan is Succeeded; only a proposed plan is applied". |
| 10 | **PASS** | Console: the notice on the primary's node page, the plan's page showing each step live, the approval decided there (`person:admin`). MCP (`serendip mcp`, signed in as admin, driven over stdio): `resources_get` reads the plan (Succeeded, 5 steps) and the Node (`BundledIngress` False); `approvals_get` the approval (Decided by `person:admin`, Executed, Verified); `approvals_request` files the apply (refused here, 9). API and CLI as in T008. |
| 11 | **Measured** | Traefik's pod 36 MiB; working set 4038–4130 MiB before, 3458–3748 MiB after (10 samples over 10 min); `k3s-server` RSS 1707–1731 before, 1084–1174 after. Most of the drop is K3s's own memory after 12 days' uptime, which any restart resets: the removal's share is the pod's 36 MiB and the 25 CRDs' cost on the API server, not separable here. RP-194. |

### Found

| # | Finding | Outcome |
|---|---|---|
| F1 | The external route to the `cmp-be13c5a065` component (project `app-6795d29620`, nginx) times out through the gateway (503 after 5 s), while its Service answers 200 from the host. The gateway pod carries `openchoreo.dev/system-component=gateway`, which OpenChoreo's NetworkPolicy allows; a CiliumNetworkPolicy `serendip-l7-openchoreo-cmp-be13c5a065` also applies. Unchanged by the removal (failing in every sample before and after). | Outside this spec: bug #527. Cause found the same day: Serendip's request-visibility policy (an L7 rule) sends the connection to Cilium's Envoy by TPROXY, and with Tailscale's `src_valid_mark=1` the kernel dropped the redirected SYN as a martian. Proven with `accept_local=1` (200). Fixed in the agent's bootstrap by PR #529 (RP-195); the L480 set by hand; spec 031's joins to follow. |
| F2 | The L480's join report says `networkMbps: 10000`, though its Ethernet link runs at 100 Mb/s. | Outside this spec: bug #528. The agent takes the highest speed of any interface that's up, and Cilium's virtual interfaces report 10000 (the uplink `enp0s31f6` reports 1000). |
| F3 | The MCP tools have no plan- or node-specific tool; the generic `resources_get`/`resources_list` (kinds `topologyplans`, `nodes`) and the approval tools cover them. | By design (generic kinds); noted. |

## T010: Close the spec (2026-12-12)

| # | Result | Evidence |
|---|---|---|
| 1 | **PASS** | T008 (Run 1 at once, Run C after 5 min). |
| 2 | **PASS** | T008 (Run 1; Run B's members after the removal). |
| 3 | **PASS** | T008 (Runs A, B, 1), T009 (the L480). |
| 4 | **PASS** | T008 (after F2; the AI agent's request by unit test), T009. |
| 5 | **PASS** | T008 Run B (after F3), T009 (98 objects, same IDs). |
| 6 | **PASS** | T008 Run A. |
| 7 | **PASS** | T008 Run B (2 of 65 samples one server down, never all three). |
| 8 | **PASS** | T008 Run A (a planted bad setting; then F1, Amendment 1). |
| 9 | **PASS** | T008, T009. |
| 10 | **PASS** | API and CLI (T008); console and MCP (T009). |
| 11 | **PASS** | Measured on Google Cloud (T008) and the L480 (T009); RP-194, `profiles/edge-1/bench/results/2026-12-12-spec037-l480/`. |
| 12 | **PASS** | Criteria 1–9 on Google Cloud in both orders and on three members (T008); 3, 4, 5, 11 on the L480 (T009), before spec 031's T028, which ran on the migrated L480. |
| 13 | **PASS** | ADR 0011's amendment, `bootstrap-agent.md`, `gateway.md`, `operations.md` ("The bundled ingress controller"), `deployment-profiles.md`, `build-vs-adopt.md`, RP-193 and RP-194 (T007, T008, T009); docs-keeper found no mismatch after its two fixes. #515 closed by this spec. |

**Checks on the branch (after `main` with spec 031 merged in):** `go
vet ./...` and `go test ./...` pass; `npx tsc --noEmit` and `npx vitest
run` pass (22 files, 308 tests). `grep -ri traefik core/` found one
test value brought in by spec 031's merge (`core/resource/node_test.go`,
a worker join's settings); changed to a neutral value, so it finds
nothing again.

**Findings settled:** T008's F1 and F2 (Amendment 1) and F3 fixed, F4
by design; T009's F1 and F2 outside the spec (bugs #527 and #528, both
fixed on `main`), F3 by design. Accepted: RP-193, RP-194.
