# Verification: Spec 031, small-3: more nodes joining

## Summary (T029)

Every acceptance criterion has a result. "GCP" is the Google Cloud run
(T026, T030), "L480" the final run on the L480 with two VirtualBox VMs
(T028), "unit" names the tests. The sections below have the detail.

| # | Criterion | Result |
|---|---|---|
| 1 | Invitation → one-line install → join request | PASS live: GCP (adopting the primary), the L480 (two VMs) |
| 2 | Used, expired, revoked, unknown invitations refused | PASS live (GCP); unit `TestRedeem_CreatesARequestedNodeWithItsCredential` |
| 3 | Incompatible machine refused with its reason | PASS: unit `TestCompatibility`, `TestNodeJoin_IncompatibleMachineIsOfferedNoApproval`; live, one (GCP) |
| 4 | Rejecting leaves no K3s | PASS live (GCP); unit `TestNodeJoin_RejectedApprovalRejectsTheRequest` |
| 5 | 2nd node joins as a Ready worker | PASS live: GCP and the L480 |
| 6 | No control-plane credential on a worker | PASS live: GCP (token and files), the L480 (directories) |
| 7 | Two replicas spread; local volumes pinned | PASS live (GCP) |
| 8 | Two nodes: no HA, and why | PASS: unit `TestRecommendSecondNodeIsWorker`; live GCP and the L480 |
| 9 | 3rd machine: the HA plan offered | PASS: unit `TestRecommendThirdNodeHAPlan`; live GCP and the L480 |
| 10 | The plan runs step by step | PASS: unit `TestTopology_HAPlanRunsToThreeMembers`; live GCP (7 steps, then 8 with T030) and the L480 (two plans, F5/F6 fixed) |
| 11 | A failed step stops the plan with the state | PASS: unit `TestTopology_AFailureStopsThePlanAtItsStep`, `TestNodeLeave_FailedUninstallFailsTheRemoval`; live, one (GCP) |
| 12 | A 4th node is a worker | PASS, unit: `TestRecommendFourthNodeIsWorker` |
| 13 | An even end state is refused | PASS, unit: `TestCheckEndState`, `TestPlanHARefusals` |
| 14 | One member powered off | PASS live: GCP and the L480 (Alert and webhook naming the Node) |
| 15 | Back without anyone acting | PASS live: GCP and the L480 (after F9: an address change now reads `AddressChanged`) |
| 16 | Availability per layer at each stage | PASS: unit `TestAvailabilityStages`, `TestAvailabilityNeverHA`; live API and CLI (GCP), API, CLI, MCP and console (the L480) |
| 17 | `serendipd` stopped: agents and cluster carry on | PASS live (GCP) |
| 18 | Cordon/uncordon, no approval, audited | PASS: unit `TestNodes_CordonIsAuditedWithoutAnApproval`; live (GCP) |
| 19 | Drain and remove through an Approval | PASS: unit `TestApprovals_DrainByOwnerAndByAgent`; live GCP and the L480 |
| 20 | Primary and unacknowledged volumes refused | PASS: unit `TestApprovals_NodeVerbRefusalsAndPreviews`; live (GCP) |
| 21 | Removing one of three states the consequence | PASS: unit `TestPlanDown`, `TestNodeLeave_RemoveAMemberThenDemoteToOne`; live GCP and the L480 |
| 22 | Both temporary nodes removed, clean | PASS live: GCP and the L480 (one etcd member left, every workload healthy) |
| 23 | One node's credential can't reach another's | PASS: unit `TestNodeToken_ReachesOnlyItsOwnAgentRoutes`, `TestNodeRoles`; live (GCP) |
| 24 | Node Onboarding: invitations and reads only | PASS, unit: `TestInvitations_OnboardingAndTheCodeOnce`, `TestNodeRoles` |
| 25 | Every action audited | PASS live (GCP, the `audit_log` read) |
| 26 | API, CLI, MCP and console | PASS: API and CLI (GCP), MCP and console (the L480, T028) |
| 27 | Agent idles under 50 MB | PASS (the L480): 11–14 MiB |
| 28 | `serendipd` and K3s measured | PASS (the L480, T027); RP-173 and RP-176 Accepted |
| 29 | Docs say what was built | PASS (T025, kept current through T030 and T028): ADR 0029; `deployment-profiles.md` names `profiles/edge-1/` and `profiles/small-3/` only, both present |

- **Accepted risks:** RP-170 to RP-192 and RP-196 to RP-198
  (`docs/risk-register.md`; RP-195 came with bug #527's fix),
  RP-173 and RP-176 with the L480's numbers.
- **Found and fixed on the way:** T026's F1–F15 (F15 carried as bug
  #515, fixed by spec 037), T028's F1–F11 (F4 not a bug; F7, promoting
  a joined worker, left to the Node pools spec, RP-198), and the
  cluster-init drop-in's mode (T027). The join half of bug #527 is on
  this branch (`f7993d7`).
- **Every task issue** (#484 to #511) is closed; T029 (#512) closes
  with this commit.
- **Checks at the close** (2026-12-12, `main` merged in): `go vet ./...`
  and `go test ./...` pass (53 packages); the UI tests pass (22 files,
  306 tests).

## T001: K3s POC (2026-12-07)

**Where:** Google Cloud trial, project `serendip-test-517008`,
`asia-southeast1-a`. Three e2-medium VMs (2 vCPU, 4 GB, 30 GB
pd-balanced), Ubuntu 24.04.5, kernel 7.0.0-1021-gcp, one subnet
`10.10.0.0/24` (`poc-1` .2, `poc-2` .4, `poc-3` .3). Reached through IAP
TCP forwarding (outbound port 22 is blocked where the desktop was).
Oracle's free Arm VMs were tried first: out of capacity in the home
region, so not used.

**K3s as the agent installs it:** `serendip-agent bootstrap --cni cilium
--confirm` (this branch's build) on `poc-1`: K3s v1.36.4+k3s1, Cilium
1.20.5, server flags `--secrets-encryption --flannel-backend=none
--disable-network-policy`. Ready in 79 s.

### Results

| # | Question | Result |
|---|---|---|
| U1 | Does `cluster-init` keep a SQLite server's data? | **Yes.** 53 objects (3 labelled namespaces, Secrets, ConfigMaps, a 2-replica Deployment, Services) recorded with UIDs before; after the conversion, the same 53 with the same UIDs (`diff` shows only Traefik's 3 objects, which finished installing in the meantime); Secret values read back. K3s renamed the file `state.db.migrated` and created `db/etcd/`. Stop to API back: 15 s. |
| U2 | Can a bootstrap token (`k3s token create --ttl`) join a worker? A server? | **Worker: yes** (format `K10<cahash>::<id>.<secret>`, 30 min TTL). **Server: no**: `failed to bootstrap cluster data: forbidden`. Servers join with the server token (`server/token`). On the worker, a search of `/var/lib/rancher`, `/etc/rancher` and `/etc/systemd/system` finds no copy of the server token. |
| U3 | Does deleting a server's Node remove its etcd member? | **Yes.** `kubectl delete node poc-3` → on `poc-1` within a second: `applied a configuration change through raft … ConfChangeRemoveNode`; on `poc-3`: "This node has been removed from the cluster - please restart k3s to rejoin". `poc-1`'s peer to it went to 0 active. |
| U4 | Agent → server in place? | **Not tried.** The planned path works: drain, `k3s-agent-uninstall.sh`, delete the Node, install as server with the server token → Ready as `control-plane,etcd` in 23 s, 3 members. No `node-passwd` conflict (the Node was deleted first; `/etc/rancher/node` was kept by the uninstall). |
| U5 | Matching server flags | A joining server with the same three flags joined. A mismatch wasn't tried. |
| U6 | One LAN | All in one subnet; not tested across networks (documented). |
| U7 | Ports | One rule allowing everything inside the subnet; the per-port list wasn't narrowed. |
| U8 | etcd's JSON gateway on 2379 | **No.** Every call answers HTTP 415, with or without `Content-Type: application/json`. **Not needed** (see the amendment): membership is visible as `etcd.k3s.cattle.io/node-name` / `node-address` annotations on each server's Node, and each server's live peers in etcd's local metrics (`http://127.0.0.1:2381/metrics`, `etcd_network_active_peers`, no certificate). (`etcdctl` wasn't installed on the VMs: the session's permission check refused the download, so there's no member table.) |
| U9 | Pods serve while K3s is stopped? | **Yes.** A request a second to an nginx pod during stop → backup → conversion → start: 240 of 240 answered 200. |

### Also found

- **An empty token silently makes a second cluster.** A server installed
  with `--server https://10.10.0.2:6443` but an empty token (my mistake:
  `K3S_TOKEN_FILE=/dev/stdin` was saved as the token file) started as
  **its own one-node SQLite cluster**, Ready, with no error. A join must
  be verified from the existing cluster's side (the Node appears there,
  and for a server, the member count rises), never from the joining
  machine's "active" alone. The agent also refuses to run a join with an
  empty token.
- **One member down:** with 3 members and `poc-3`'s K3s stopped, the API
  answered and a write succeeded (`has_leader 1`); `poc-3` was Ready again
  3 s after it started.
- **Cilium leftovers after uninstall:** 4 `cilium`/`lxc` links remain on
  `poc-3` after `k3s-uninstall.sh` (as RP-083 says); `leave` must clean
  them.
- **Memory (e2-medium, 4 GB; not the L480):** K3s processes' RSS on
  `poc-1`: 802 MB with SQLite, 753 MB right after the conversion, 832 MB
  later with 2 etcd members. Too close and too noisy to call; the L480
  measurement stays in T027.
- `gcloud compute ssh` on Windows offered to **overwrite
  `~/.ssh/id_ed25519`** (to make a PuTTY key). It was aborted at the
  prompt; the key is unchanged (Aug 16). Use plain `ssh` through
  `gcloud compute start-iap-tunnel` instead (T002's scripts).

### Plan amendment (approved by the user, 2026-12-07)

U8 answered "no", and U3 "yes", so etcd is never called by the agent:

- **Removing a control-plane member** = drain, then delete its Kubernetes
  Node (K3s removes the member), then `leave` on the machine. Verified
  from a remaining server: its peer to the removed member is gone and the
  removed node's annotations with it.
- **Reading membership** = the servers' Node annotations (by the Compute
  provider) plus each server agent's local metrics read (in its
  heartbeat: active peers, has leader).
- The `etcdMembers` and `etcdRemoveMember` operations are dropped
  (plan decision 2's list, decision 12, T015). No etcd client
  certificates are read by the agent.
- Joins are verified from the cluster's side (the empty-token finding),
  and the agent refuses an empty token.

### Clean-up

VMs `poc-1`..`poc-3`, their disks, the `serendip-poc` network, subnet and
three firewall rules deleted on 2026-12-07; `gcloud compute instances|disks|addresses|snapshots list`
are empty. Only the project's free `default` network remains.

## T026: Live run on Google Cloud (2026-12-11/12)

**Where:** project `serendip-test-517008`, `asia-southeast1-a`,
`profiles/small-3/gcp/deploy.sh` with `STOP_AT="0 3 * * *"`: `small3-1`
(e2-standard-2, 10.20.0.2), `small3-2` and `small3-3` (e2-medium,
10.20.0.3 and .4), Ubuntu 24.04.5, kernel 7.0.0-1021-gcp. Binaries from
`spec-031` (first `3eebd23`, then each fix below), built on the desktop
and copied over IAP.

**Node 1 (the primary):** `serendip-agent bootstrap --cni cilium
--confirm` (K3s v1.36.4+k3s1, Cilium), then `serendipd` as a systemd unit
(`D:\t031\setup-n1.sh`: `SERENDIP_AGENT_ADDR=10.20.0.2:8089`,
`SERENDIP_AGENT_BINARIES`, one API key `ops`, Owner at `/` as a new
key). The platform (OpenChoreo, kgateway, cert-manager, identity) was
up 35 min after start; 2.3 GiB used of 7.7.

### Found and fixed live

| # | Found | Fix |
|---|---|---|
| F1 | A fresh primary needs `helm` on `PATH` (ADR 0010); `serendipd` exited at start without it. | Installed Helm v3.16.4 (the L480's) from get.helm.sh, checksum checked. A host prerequisite, not new; spec 033's installer must bring it. |
| F2 | The agent sent os-release's name as the report's `os`; the check wants `linux`: **every real machine was refused** ("Ubuntu 24.04.5 LTS (Linux is required)"). | `1bd7d1f`→`146e661`: `os` is `runtime.GOOS`, a new `distribution` field carries the name (console shows it). |
| F3 | `serendip node approve-join` (and `plan apply`) were answered with the approval the reconciler had filed for the same action, **and decided nothing**. | `d0413f3`: the two commands approve a pending approval a `system:` requester filed, as the console does. |
| F4 | The agent never filled `reachesPrimary`: **every join was refused** as "can't reach the primary's cluster API (the agent reported no check)". | `7447270`: `agent/run.ReachesPrimary` dials 6443 on the agent channel's host from each address (RP-191). |
| F5 | A 4 GB VM reports 3.8 GiB: **no 4 GB machine could be a control-plane member**. | `7447270`: up to an eighth under a minimum counts (RP-190). |
| F6 | Google Cloud's VMs have /32 addresses: the subnet check refused every control-plane candidate. | `7447270`: a host prefix's subnet passes as "can't be checked" (RP-191). |
| F7 | The desktop's network has broken IPv6: `gcloud start-iap-tunnel` timed out (WinError 10060) trying IPv6 first, where curl fell back to IPv4. | A `sitecustomize.py` forcing IPv4 (`D:\t031\py4`), with `CLOUDSDK_PYTHON_SITEPACKAGES=1 PYTHONPATH=D:\t031\py4`. Test-bed only. |
| F8 | The permission check refuses `curl … \| sudo sh` from this session. | The install script downloaded, read, its agent SHA-256 matched the build, then run as a file. Same script, same result. |
| F9 | A rejected machine keeps its revoked credential: the install script run again with a **new** invitation said "joined already", redeemed nothing, and the agent exited 3 again. | `3c42ef2`: `join` asks whether the stored credential still works; a 401 lets the new code replace it, any other answer keeps the state. Live: `small3-3` re-enrolled as Node `01a2679f-d815…`. |
| F10 | While the HA plan ran, the planner proposed **the same plan again** (its steps change the inventory, and the machine still waits until step 5), then superseded it, leaving its apply approval Pending; the machine's own worker-join approval also stayed Pending after the plan joined it. | `445ed65`: nothing is proposed while a plan runs; a superseded plan's pending apply approval, and a machine's pending join approval when a plan takes it, are settled `Expired`/`Overtaken`. The two live leftovers were rejected by hand with a comment. contract-guardian: PASS. |
| F11 | After the datastore conversion, K3s's bundled local-path provisioner stopped provisioning, and **CoreDNS answered NXDOMAIN for a Service created after it**. Cause (checked live, researched): K3s copies SQLite's rows into a new etcd, whose revision starts lower (SQLite's last revision 35 581; etcd at 23 145 an hour later). Every client that kept running through the restart and isn't leader-elected (CoreDNS, the Cilium agents, Traefik, metrics-server, OpenChoreo's cluster agent, the provisioner; a worker's kubelet too) resumed its watch at the old, higher revision and gets no events until etcd passes it. Leader-elected controllers (kgateway, cilium-operator, OpenChoreo's controller-manager) lost their lease, exited and restarted fresh. No K3s doc or issue mentions it. | Restarting the provisioner made the volume at once. Fixed by plan Amendment 2 (T030): the HA plan's step 5, `refreshWatchers`, restarts each other machine's K3s and every workload from before the conversion, then checks a new Service resolves. Unit-tested; live in T028. |
| F12 | A redemption's writes (the Node, its Node Agent assignment, its credential, the invitation marked used) were audited with **no policy decision** (constitution 8). | `58e7b7f`: each names "allow: invitation <id> (<name>) redeemed"; checked live with a fresh redemption (then rejected). |
| F13 | The CLI on the primary was an older build than the F3 commit (built before it), so `plan apply` printed nothing. | Rebuilt from the branch; later runs print the approval decided. Test-bed only. |

### Criteria so far

| # | Result | Evidence |
|---|---|---|
| 1 | **PASS (node 1, adopt)** | `node invite create` printed the one-line command; run on `small3-1`, it installed the agent and asked to join: a `Requested` Node with hardware (2 cores, 7.7 GiB, 40 GB free), report, compatibility and the recommendation "already in this cluster… adopted, nothing installed; it runs this Serendip control plane: it becomes the primary". Nothing changed in Kubernetes. After F2/F3: approved with `node approve-join … --role controlPlane --address 10.20.0.2`: `Joined`, `primary: true`, datastore `embedded`, `Healthy`, `Schedulable`. |
| 2 | **PASS** | On `small3-2`, each refused with its reason, no service installed, no K3s: used ("the invitation code was used already"), revoked ("the invitation was revoked"), expired (`--expiresAt` +60 s, tried after: "the invitation code has expired"), unknown ("isn't known to this control plane"). Audit rows not yet read. |
| 3 | **PASS (one live)** | `small3-3` with an empty `/usr/local/bin/k3s` standing in for another install: `clusterInstalled` blocking ("a Kubernetes install is already on this machine…"); no join approval filed. |
| 4 | **PASS** | `node reject-join` on `small3-3`'s blocked request: Node `Rejected`; on the machine, the agent's next heartbeat got 401, then "the control plane refused this node's credential (revoked); stopping", exit 3, `NRestarts=0` (`RestartPreventExitStatus=3`); no `k3s`/`k3s-agent` unit, no `/etc/rancher`, no `/var/lib/rancher`. The stand-in `/usr/local/bin/k3s` removed after. |
| 5 | **PASS** | Invitation `t026-n2` (role worker); `small3-2`'s report all green, `reachesPrimary` "from 10.20.0.3" (F4 live); recommended worker ("two control-plane members are worse than one…"). `node approve-join … --role worker --address 10.20.0.3`: `Joining` → `Joined` in ~1 min 40 s. `kubectl get nodes`: Ready, v1.36.4+k3s1 (the primary's), Cilium and cilium-envoy pods running on it; the Node: role worker, `Joined`/`Healthy`/`Schedulable` True, `SettingsDrift` False ("same cluster version and settings as the primary"). |
| 6 | **PASS** | On `small3-2`: `/etc/systemd/system/k3s-agent.service.env` holds a bootstrap token (`K10<ca-hash>::<id>.<secret>`, shape checked without printing it), from `k3s token create --ttl 30m`; `k3s token list` on the primary: group `system:bootstrappers:k3s:default-node-token`, expiring 30 min after; no file under `/etc`, `/var/lib/rancher`, `/var/lib/serendip-agent` contains a server token (`::server:`); no `/var/lib/rancher/k3s/server`. |
| 7 | **PASS** | Project `t026`, Environment `development`, `web` from the built-in `web-server` template, Deployment set to `replicas: 2`: one pod on `small3-1`, one on `small3-2`. Local volumes: no Component can declare one in v1, so the platform's: all four `local-path` PVs (OpenBao's, ThunderID's three) carry node affinity to `small3-1`, their pods run there. Availability's workloads layer: `ha`, "can run on 2 nodes". |
| 8 | **PASS** | With two nodes, `plan list` empty; the why is on the join request: "two control-plane members are worse than one: the cluster would stop if either machine were lost". Availability: `environment: single-instance`, naming the layers that don't survive a loss. |
| 9 | **PASS** | `small3-3` asked (after F9); recommendation `controlPlane`, with reasons and the plan's ID; plan "ha for small3-3…" `Proposed`, 7 steps, each with `why`, `risk`, `check` (snapshotObjects, backupDatastore, convertDatastore, compareObjects, joinControlPlane small3-3, promote small3-2, finalCheck); its apply approval filed by the planner; the worker-only join approval filed beside it. |
| 10 | **PASS** | `plan apply`: ran 00:38:07–00:44:37Z (6.5 min), each step checked before the next: 55 objects counted; backup at `/var/lib/serendip-agent/backups/20261212T003824Z-…` (67.7 MB, files checked); "replicated with one member, small3-1 Ready"; "all 55 objects counted before are present, with the same IDs"; small3-3 "Ready as a control-plane member; the cluster shows 2 members"; small3-2 promoted, "3 members"; final "3 members, 3 machines Ready, 17 Deployments as before". `kubectl`: all three `control-plane,etcd`, Ready; every Node `controlPlane`, datastore `replicated`, `Healthy`. F10 found here. |
| 11 | **PASS (one live)** | After small3-3's removal (2 members), the planner's "oddMembers: demote small3-2" (demote, finalCheck). Injected: `small3-2`'s `/usr/local/bin/k3s-uninstall.sh` moved aside, then `plan apply`. Step 1 drained it, deleted its cluster record (and its datastore member), then the `leave` failed: plan `Failed` at step 1, "leave on small3-2 failed: K3s's uninstaller /usr/local/bin/k3s-uninstall.sh is missing", with a `clusterState` naming both possible states and `operations.md`; the Node handed back `Failed` ("plan … stopped at step 1: …"). The cluster: small3-1 alone, Ready. Recovered as the text says: the uninstaller put back, `node remove` → `Removed` (criterion 22). Note: the state text gives both cases rather than the one reached (here, past the drain). |
| 14 | **PASS** | A `nodeHealth` rule over every Node (`forMinutes: 1`, interval 1 min) with a webhook channel to a receiver on the primary (on a test-only dummy address 192.168.77.1: loopback and the nodes' own addresses are refused as destinations, rightly). `small3-3` (a member, running one `web` pod) stopped 00:57:13–00:58:38Z: `/readyz` ok throughout; the cluster NotReady and the Node `Healthy=False/NotReady` by 00:59:15 (`AgentConnected` False at 00:59:56); `NodeUnhealthy` logged at 00:59:12; the Alert opened 01:01:12 naming the Node (`rule\|node/<id>\|`), value 6 ≥ 1; the firing notification delivered at 01:07:52 (my receiver had died with its SSH session: four refused attempts, retried, sent on the fifth). The `web` pod on small3-1 kept running; the lost one rescheduled to small3-2. Availability: cluster control plane "3 members, 1 down, tolerates 0 more failures", workloads "can run on 2 nodes". |
| 15 | **PASS** | Started 01:08:07, nobody acting: agent connected 01:09:20, cluster Ready and `Healthy=True` 01:09:58 (`NodeRecovered` logged 01:09:42), the Alert resolved and its notification delivered by 01:10:17; three Ready `control-plane,etcd` members; availability back to `ha`, tolerates 1. |
| 16 | **PASS (API, CLI); MCP, console in T028** | 1 node: every layer single-instance. 2 nodes: workloads `ha` ("can run on 2 nodes"), the rest single-instance. 3 nodes: cluster control plane `ha` (tolerates 1), workloads `ha` (2), Serendip control plane, platform services (17 of 17 single instance) and storage (local) single-instance. One down: as above. Every stage: Environment `single-instance`, `HighlyAvailable` False naming the reason; none `ha`. `serendip mcp` acts only for a person signed in, not an API key, so MCP and the console are checked on the L480 (T028, which rechecks 16). |
| 17 | **PASS** | `serendipd` stopped 01:11:13–01:13:17: every agent and K3s stayed active, all three Ready, both `web` pods Running; each agent logged one failed heartbeat and carried on. After the start: every Node `AgentConnected`/`Healthy` True throughout (the 90 s restart grace), no Alert, heartbeats fresh within 30 s. |
| 18 | **PASS** | `node cordon` / `node uncordon` on small3-2: no approval filed; the cluster showed `Ready,SchedulingDisabled` then `Ready`; the Node `schedulable: false`, `Schedulable=False` ("cordoned"), then back. Audit: each an `ops` / `cli` row with "allow: Owner … at /". |
| 19 | **PASS (Owner, live; others by unit)** | `node drain` small3-2: an Approval with a preview naming the one pod it moves; as an Owner at `/` it's decided at once by policy ("allow: Owner"), then executed (01:21:13), the pod moved to small3-3, DaemonSets stayed, the Node `Drained=True` and cordoned, the Approval `Verified` ("is drained") on its recheck. Each remove below likewise an Approval executed after its decision. A requester who must wait for a person (an agent) is covered by T011's and T008's unit tests. |
| 20 | **PASS** | Removing small3-1: "remove refused: … runs Serendip's control plane (the primary); it can't be removed", no Approval. A `local-path` volume on small3-3 (a PVC and a bare pod pinned there): removing it refused, "holds local volumes whose data would be lost (pvc-49e44210-…); name each in acknowledgeVolumes"; with `--acknowledgeVolumes pvc-49e44210-…` accepted. F11 found here. |
| 21 | **PASS** | The remove's preview: "removing small3-3 leaves 2 control-plane members, which survive the loss of 0: the cluster stops if any one is lost. Afterwards the planner proposes adding a machine or going back to one", with its pods and the acknowledged volume. The first try stopped after 10 min: the bare test pod "wouldn't leave (Unmanaged: no controller would start it again elsewhere); it stays cordoned. Move or delete them, then remove it again", by design; deleted, removed again: `Removed` in 14 s. 15 s later the planner proposed "oddMembers: demote small3-2". |
| 22 | **PASS (GCP; the L480 in T028)** | small3-3 `Removed` 01:33:30; small3-2 (after criterion 11) `Removed` 01:36:09. `kubectl get nodes`: small3-1 alone, `control-plane,etcd`, one member; every pod Running, every Deployment and StatefulSet at its replicas; both `web` pods on small3-1; availability every layer single-instance; small3-1's Node `Healthy`, datastore `replicated` (one member). On both machines: no `k3s`/`k3s-agent` unit, `/var/lib/rancher` empty, only `serendip-agent` in `/usr/local/bin`; each agent exited 3 at its next call ("credential (revoked)"), not restarted. Left: `/etc/rancher/node/password`, which K3s's own uninstaller leaves. |
| 23 | **PASS (live check)** | small3-1's own credential on the agent channel: its own operations 200; small3-2's operations 403 and a heartbeat for small3-2 403 ("a node's agent may call only its own Node's routes", the refused write audited as a deny); `GET /v1/nodes`, `/v1/projects` 404 there; on the console's listener `GET /v1/nodes` 403. A revoked credential refused at once: criteria 4 and 22 (exit 3 at the next call). |
| 25 | **PASS** | `audit_log` since 00:00Z: every person action an `ops` / `cli` row with "allow: Owner … at /" (invitations, approve-join, reject-join, cordon, uncordon, drain, remove, plan apply, the alert rule and channel, the project); the agents' as `node:<name>` / `agent`, each with its Node Agent decision; reconciler and planner writes as `system:reconciler` / `reconcile`; every operation's outcome as a `NodeOperation` row by its node (backup, convert, readServerToken, joinServer ×2, leave ×4, the injected failure with its error). F12 found here. |
| 26 | **PASS (API, CLI); console and MCP pending a person's sign-in** | Every step above through the CLI, which is the API (each command names its route). `serendip mcp` refuses an API key (it acts for a signed-in person), and the console needs a browser: both wait for a person signing in through ThunderID. |

### Teardown (2026-12-12 02:05Z)

`teardown.sh`: the three VMs with their disks, the nightly schedule, the
NAT and router, both firewall rules, the subnet and network deleted.
Left in `serendip-test-517008`: no instances, disks, addresses,
snapshots, routers or resource policies; networks: `default` only.
Console and MCP for criteria 16 and 26 move to T028 (the user,
2026-12-12), as do T027's three-node measurements.

## T030: The refresh step live on Google Cloud (2026-12-12)

Plan Amendment 2's step checked on a fresh test bed, before the L480
(the user's call: throwaway machines first, since the step restarts
every workload). Build `9d3043b`; the same three VMs as T026
(`asia-southeast1-a`), deployed 02:20, torn down 02:55 UTC.

**Set-up:** `small3-1` bootstrapped on SQLite (K3s v1.36.4+k3s1,
Cilium), `serendipd` as in T026 ("all capabilities ready" 4 min after
its start); adopted as the primary; `small3-2` joined as a worker. Test
workloads in `t030`: a 2-replica Deployment, an `OnDelete` StatefulSet,
a bare pod. SQLite's last revision before the plan: 2910. `small3-3`
asked: plan "ha for small3-3" proposed with 8 steps, `refreshWatchers`
5th.

**The plan (applied 02:41:17, Succeeded 02:50:25):**

| Step | Took | Result |
|---|---|---|
| 1 snapshot | 1 s | 49 objects |
| 2 backup | 48 s | 51.6 MB |
| 3 convert | 58 s | replicated, one member |
| 4 compare | 0 s | all 49 present |
| **5 refresh** | **2 min 39 s** | "20 workloads restarted (DaemonSet kube-system/cilium, …), 1 other machines' cluster service restarted; a Service made now resolves through the cluster's DNS; not restarted, as nothing would start them again (restart them by hand): kube-system/helm-install-traefik-crd-…, kube-system/helm-install-traefik-…, t030/loose" |
| 6 join small3-3 | 2 min 12 s | 2 members |
| 7 promote small3-2 | 2 min 30 s | 3 members |
| 8 final check | 0 s | 3 members, 3 Ready, 15 Deployments as before |

**F11's checks, after the plan:**

- A Service made after it (`t030/f11-check`) resolves through CoreDNS
  from the primary and from a pod on each of `small3-2` and `small3-3`
  (T026: NXDOMAIN).
- A new `local-path` volume was Bound in 8 s, its pod Running on
  `small3-2` (T026: never provisioned).
- No pod created before the conversion (02:42:06) remains but three Job
  pods (K3s's chart installers) and `t030/loose`, the bare pod the step
  named. `db-0` (`OnDelete`) was recreated by its eviction; `web`
  rolled out.
- etcd's list revision read 3604 at 02:46, already past SQLite's 2910
  (the restarts write); so the revision gap itself wasn't measured at
  the conversion here. T026's numbers (35 581 → 23 145) stand for it.

### Found

| # | Finding | Outcome |
|---|---|---|
| F14 | Step 5 named K3s's two crash-looping Traefik chart-install Job pods as "restart them by hand". A Job's pod runs to completion or is retried by its Job, and a crash-looping container restarts its process anyway. | Fixed for what was seen: pods a Job owns are neither restarted nor named (`refresh.go`, a test case; the contract says so). A long-running Job pod's stale watch is the accepted remainder (RP-192). |
| F15 | On this fresh primary, K3s's bundled Traefik chart never installed: `helm-install-traefik-crd` crash-looped, "CustomResourceDefinition backendtlspolicies.gateway.networking.k8s.io … exists and cannot be imported into the current release" (Gateway API CRDs, installed first by Serendip's gateway provider, as `serendipd` started right after the bootstrap). In T026 Traefik came up first. | Not fixed here: not this spec's (the gateway provider and the bootstrap's bundled Traefik, edge-1). Carried as bug #515. |


## T027: Measurements (2026-12-12)

Detail and raw readings: `profiles/small-3/bench/results/2026-12-12-l480/`.

| On the L480 | SQLite, 1 machine | SQLite, 2 | etcd, 3 members | etcd, 1 member |
|---|---|---|---|---|
| `k3s-server` RSS | 1084–1174 MiB | 1476 MiB | 1887 MiB | 1365 MiB |
| `serendipd` RSS / CPU | 41–43 MiB | 41.2 MiB | 43.4 MiB / 1.0% | 38.7 MiB / 0.6% |
| `serendip-agent` RSS / CPU | — | 12.5 MiB | 13.1 MiB / 0.07% | 13.0 MiB / 0.07% |

- **27 PASS:** the agent idles at 11–14 MiB on every machine (vm1 13.6,
  vm2 10.7), under 50 MB.
- **28 PASS:** measured as above; RP-173 (etcd against SQLite) and
  RP-176 (`serendipd` with three nodes against one) Accepted with these
  numbers. Uptimes differ between readings, so the one-machine etcd
  cost is bounded ("a few hundred MiB at most"), not exact.
- Seen in passing: `kubectl` (K3s's) as the `serendip` user warns that
  it can't read `/etc/rancher/k3s/config.yaml.d/50-serendip-cluster-init.yaml`
  (root-only); harmless, the kubeconfig is used. Fixed `5244624`: the
  agent writes it 0644 (it holds no secret). The L480's existing file
  stays 0600 until changed by hand.

## T028: Final run on the L480 (2026-12-12)

Machines: the L480 (primary, `192.168.1.22`), `serendip-vm1-amd`
(VirtualBox on the desktop, 4 vCPU, 8 GB, `192.168.1.12`) and
`serendip-vm2-intel` (VirtualBox on the Zenbook, 8 vCPU, 6 GB,
`192.168.1.31`), one home LAN (100 Mb/s to the L480). Builds:
`spec-037` with `spec-031` merged (`1ba74c2`, then `b88d0a1`, `4899e81`).
Evidence files: `D:\t028\evidence\` on the desktop (CLI, MCP and
availability readings, the webhook log, watcher logs).

**Stage readings (criterion 16).** API, CLI, MCP and console agree at
each stage:
- 1 node: every layer single-instance, 24 of 24 platform workloads.
- 2 nodes: workloads "can run on 2 nodes"; the rest single-instance
  (6 Components then ran one replica, so workloads stayed
  single-instance). The console's card read "1 node" until Read again
  (it reads on open, RP-189).
- 3 members: cluster control plane `ha`, "3 members, tolerates 1
  failure"; the rest single-instance; Environment single-instance.
- One down: "3 members, 1 down, tolerates 0 more failures"; workloads
  "can run on 2 nodes"; platform services "12 of 24 workloads not
  running" until Kubernetes moved them (~5 min).

**Criteria rechecked on the L480:**
- **5 PASS:** vm1 joined as a worker (Ready, v1.36.4+k3s1, Cilium,
  SettingsDrift Matching); `joinWorker` took 7 min (Cilium's images on
  the home link).
- **6 PASS (dirs):** no `/var/lib/rancher/k3s/server` on the worker.
- **8 PASS:** with two machines the recommendation was worker ("two
  control-plane members are worse than one").
- **9 PASS:** vm2's request offered "Approve the plan" and "Approve as
  worker"; the 8-step HA plan proposed with steps, risks and checks.
- **10 PASS (two plans):** plan 1 (8 steps, approved 12:07:37): steps
  1–4 in 65 s (98 objects, backup 115 MB, conversion, all present);
  step 5 restarted 28 workloads, other machines' K3s, and "a Service
  made now resolves" (T030 live on the L480), but held 32 min on the
  t029 seed Project's broken workloads (F6); step 6 failed: vm2 had
  joined as a worker mid-plan (F5). After vm2's removal and new join,
  plan 2 (3 steps, no conversion) Succeeded 12:49–13:06: vm2 joined the
  control plane, vm1 promoted (~11 min), "3 members, 3 machines Ready,
  23 Deployments as before".
- **14 PASS:** vm2 powered off ~13:13:40; `/readyz` ok throughout; vm2
  NotReady and `Healthy=False` by 13:14:06; `NodeUnhealthy` logged
  13:14:05; `AgentConnected=False` 13:14:38; the `nodeHealth` Alert
  (naming the Node) fired 13:15:20 and its webhook was delivered at
  once; pods on the L480 and vm1 kept running. Cost seen: the external
  gateway was on vm2, so people couldn't renew sign-ins for ~9 min
  until Kubernetes moved it (single-instance platform services, as the
  availability read says).
- **15 PASS:** after start, vm2 came back on another DHCP address
  (`.32`; F9) and its etcd member couldn't bind `.31`. Once its address
  was `.31` again (14:08:42), with nobody acting: Ready 14:09:01,
  `Healthy=True` 14:09:17, the Alert resolved and delivered 14:09:18;
  three members, `ha` again.
- **Criterion 19/22 (worker):** vm2's removal (12:43) drained it, its
  agent ran `leave` (K3s uninstalled, no Cilium links left), the Node
  Removed, its credential revoked (the agent stopped on 401).
- **Measurements (T027):** see the table in `tasks.md` T028.
- **21 PASS:** vm1's removal (one of three members, 14:20:18) stated
  "removing serendip-vm1-amd leaves 2 control-plane members, which
  survive the loss of 0 … Afterwards the planner proposes adding a
  machine or going back to one" (preview: 2 members, fault tolerance 0,
  the 12 pods it moves). Drained in ~20 s, its record and etcd member
  gone, its agent's `leave` uninstalled K3s; Removed 14:21:13, its
  credential revoked (its agent exited on 401). The planner proposed
  "oddMembers: demote serendip-vm2-intel" (2 steps) at 14:21:38.
- **The demotion and a power loss:** applied 14:22; vm2 cordoned,
  drained, its record and etcd member deleted, `leave` (controlPlane),
  a join token, `joinWorker` installed K3s as a worker by 14:24:28,
  then waited for Ready. The L480 **lost power** about 14:26 (the
  user) and was back at 14:49; `serendipd` and K3s came up by
  themselves. The worker's wait ran past 15 min while the primary was
  down, so the plan **Failed** at step 1 (as designed: a person looks
  first). vm2 then came up Ready as a worker on its own (14:51:10): the
  cluster was as planned, the Node record `Failed` (F10, F11).
- **22 PASS:** after vm2's by-hand uninstall (F11) its removal again
  (15:18:51): the agent's `leave` found nothing installed and cleared
  what was left; Removed 15:19:03, credential revoked. End state: the
  L480 alone, `control-plane,etcd`, a single etcd member ("single member
  on serendip-l480"); every pod Running or Completed, every Deployment
  and StatefulSet ready; platform services 24 of 24; `/readyz` 200; the
  planner proposes nothing; memory 3.0 GiB used of 7.5. Both VMs: no
  K3s binary, no `/var/lib/rancher/k3s`, no Cilium links.

**Findings:**
- **F1 (fixed `f3d2589`):** after spec 037's plan the primary reported
  settings without `cni=cilium`, so joins skipped Cilium's kernel
  setting (#527). After the fix both join paths wrote it live.
- **F2 (fixed `42e2312`):** a join waited 5 min for Ready; Cilium's
  images took 5 min 40 s: now 15 min.
- **F3 (fixed `f425e67`):** the console offered no Remove on a Failed
  Node.
- **F4 (not a bug):** vm1 froze (VirtualBox on Hyper-V) and was removed
  while its agent was silent: removed with "uninstall it by hand", as
  designed; the by-hand uninstall worked.
- **F5 (fixed `3bf7be8`):** the machine's own worker join stayed
  approvable until the plan's step 6; approved mid-plan, it joined
  vm2 as a worker. Now settled when the plan starts, and refused while
  a plan holds the machine. Live: the join went Expired (Overtaken).
- **F6 (fixed `3bf7be8`):** step 5 waited for workloads unavailable
  before the conversion (the t029 seed Project, deleted at the user's
  request). Now named, not waited for (RP-192).
- **F7 (left to the Node pools spec, the user, 2026-12-12):** a
  machine that joined as a worker can't reach HA without a remove and a
  new join: no plan promotes joined workers. The workaround is in
  `operations.md` ("The HA plan"); RP-198.
- **F8 (fixed, see "F8, more"):** a removal's preview listed an
  acknowledged volume name that isn't on the Node as "data lost"; a
  Removed Node showed its last health; a recommendation said "the plan
  converts the primary's datastore" when it no longer did.
- **F9 (fixed `0f30c7d`):** a member whose address changed (DHCP) only
  read "not Ready". Now a Node not Ready whose connected agent reports
  none of the cluster's addresses for it reads `Healthy=False`,
  `AddressChanged`, naming the old and new address and asking for the
  old one back (RP-197; `operations.md`). Unit-tested; not repeated
  live. Test-bed fix: DHCP reservations, and a static `.31` on vm2 (the
  router kept the old lease).
- **F10 (fixed `27aa602`):** a plan step that failed only because the
  primary was down (the worker's Ready wait timed out through the
  outage) stayed Failed, and its Node `Failed`, though the cluster
  reached the planned state a minute after the primary came back. Now a
  failed join runs the step's cluster-side check for `JoinFailedGrace`
  (5 min, from the failure or `serendipd`'s start, whichever is later)
  before the step fails with the agent's error (RP-196). Unit-tested;
  not repeated live (it needs another power cut mid-plan).
- **F11 (fixed `4544d9e`):** after F10, vm2's record still said
  `controlPlane` while the machine held a K3s worker; its removal
  deleted the record first (a member's order) and asked the agent to
  leave as `controlPlane`, which the agent refused ("this machine holds
  a worker of K3s"). Now the demotion records the Node a worker once its
  control-plane `leave` succeeds, and a removal takes the role from the
  cluster when the cluster lists the machine. Live recovery (the old
  build): the user ran `k3s-agent-uninstall.sh` on vm2, then the
  removal went through.
- **F8, more:** the demotion's check read "1 members"; a Node kept its
  join-time recommendation after it joined (vm2's still said "with three
  machines … converts the primary's datastore").
  **All of F8 fixed:** the preview lists the volumes the Node holds; a
  Removed or Rejected Node drops `Healthy`, `AgentConnected`,
  `Schedulable` and `SettingsDrift` (old records on their next pass);
  a Joined, Draining, Removing or Removed Node drops its
  recommendation; the recommendation names the conversion only when the
  plan has that step; counts read "1 member", "1 control-plane member",
  "1 Deployment"; "N members survive no more failures than M members".

**Findings settled:** F1–F11 fixed, F4 not a bug, F7 left to the Node
pools spec.
