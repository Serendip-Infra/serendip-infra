# Progress / session state

**Read this file first in every new session**, before touching code or
docs. It's the single source of truth for what's done, what's in
flight and what's next. It's overwritten each session, not appended to.
Keep it short: per-task notes go in the open spec's `tasks.md` ("Done
as") and `verification.md`. When a spec closes, its notes here shrink to
one line. Git history has the detail if you need archaeology.

Companion docs: `docs/PRD.md` (why/what/roadmap, changes rarely),
`docs/constitution.md` (non-negotiable rules, changes almost never),
`docs/risk-register.md` (known risks, performance costs and trade-offs,
with when to revisit each), `docs/build-vs-adopt.md` (what Serendip
builds, adopts or rejected, and why).

Last updated: 2026-12-12 night (spec 031's T028: every finding settled, F9/F8 fixed, F7 left to Node pools; next T027's write-up, T029, 037 T010)

## Current phase

**Spec 031 small-3 (epic #72), in progress.** Branch `spec-031` (from
`main` `db3ec40`), pushed. Spec, plan and tasks approved 2026-12-07;
plan **Amendment 1** (after T001) approved too: the agent never calls
etcd, joins are verified from the cluster's side.
- **Done:** T001 (`e39e04b`, K3s POC), T002 (`d85a4f9`,
  `profiles/small-3/`), T003 (`2de5b85`, the Node, JoinInvitation,
  NodeOperation and TopologyPlan kinds, approval verbs, node principal,
  nodeHealth), T004 (`16e06c3`, `core/topology`), T005 (`9e90718`,
  availability per layer), T006 (`181367f`, Node Agent and Node
  Onboarding roles; node actions Owner-only), T007 (`fa8d699`, node
  credentials, `NewNodeStores`, migration 0014, RP-177), T008
  (`e2d9270`, approval executors for join/drain/remove/apply,
  `CheckRemove`; not wired into `serendipd` until T019), T009
  (`910e363`, `snode_` tokens in the middleware, `nodeGate`, the six
  agent route rules, `issueNodeAgent`), T010 (`cd7963a`, the agent
  channel: `SERENDIP_AGENT_ADDR`/`SERENDIP_AGENT_BINARIES` listener,
  redemption, the six agent routes, in-memory join tokens, `/healthz`
  instance ID with migration 0015; RP-170, RP-178, RP-179), T011
  (`dc56dec`, node/invitation/plan/availability routes, approval
  requests for the node verbs with previews; `api.NodeCluster` optional
  until T015/T019; an agent's node verbs wait for a person;
  revokeCredential is person-only), T012 (CLI group `node`; approval
  shortcuts `node drain|remove|approve-join`, `plan apply`;
  `approvals_request` gains `verb`; `node invite create` prints the
  one-line command; beyond the plan, `POST /v1/nodes/{id}/rejectJoin`
  (`node reject-join`), person-only), T013 (`6c5cc1a`, `serendip-agent
  join` and `run`: `agent/client.Agent`, `agent/run` loop, state in
  `/var/lib/serendip-agent`, crash recovery by `Verify`, exit 3 after
  three 401s, a stop gives an operation 60 s; RP-180), T014
  (`c2d6732`, `agent/ops`: adopt, issueJoinToken, joinWorker, leave
  behind a `Runner` seam; the report carries the local `serendipd`'s
  instance ID; RP-181), T015 (`6b6a6d6`, readServerToken, joinServer
  with a new optional `settings` param in core, backupDatastore,
  convertDatastore, restartCluster, the heartbeat's etcd metrics read;
  RP-182), T016 (`a818cda`, `agent/install`: the install script and
  `serendip-agent.service`, served at `/agent/install.sh` with the
  binaries' SHA-256; RP-170 extended), T017 (`f9e5970`, the
  `NodeCluster` interface in `core/reconcile` and
  `providers/compute/kubernetes`, registered as `compute`; kept in
  `kubeWiring.compute`; `acknowledgeVolumes` now names volumes, not
  claims; RP-183), T018 (the Node reconciler, `core/reconcile/node.go`:
  the cluster view, `Healthy`/`AgentConnected` with a 90 s restart grace,
  cordon from the reconcile path into a `Schedulable` condition,
  `SettingsDrift`, Claimed operations failed after 10 min silent or 1 h
  hung, `NodeUnhealthy`/`NodeRecovered` as log lines; `registerNodes`
  shares `NodeHeartbeats`; RP-184), T019 (`fb38864`, joining end to
  end, `core/reconcile/nodejoin.go`: compatibility and recommendation
  for a Requested Node, a Pending join Approval filed by the reconciler
  (always a person's to decide), adopt or `issueJoinToken` →
  `joinWorker`, `Joined` only when the cluster shows it, `Failed` with a
  `Joined` condition; rejected → credential revoked; `CheckJoin` (a new
  control-plane member only through a plan); `serendipd` wires
  `WithNodeVerbs`, the join flow and `LocalVolumes`; RP-185), T020
  (`e11de6e`, `core/reconcile/topology.go`: the planner proposes the
  HA plan and files its apply approval, supersedes stale plans; the
  runner runs the 7 steps one checked step at a time, stopping with a
  `clusterState`, the backup's path and the Node handed back `Failed`;
  the snapshot now counts a Component's namespace and claims, seen on
  kind; RP-186), T021 (`c892438`, `core/reconcile/nodeleave.go`:
  drain ends Joined and cordoned with `Drained`; removal re-runs
  `CheckRemove`, drains, a worker uninstalls before its record goes, a
  member's record goes first; credential revoked, heartbeats
  forgotten, `Removed`; a new `Removed` condition settles the approval;
  the runner's `demote` and `remove`; the planner proposes `PlanDown`;
  `serendipd` passes `LocalVolumes` to the Node reconciler; RP-187),
  T022 (`b2fdfcd`, `nodeHealth` rules evaluated in process from the
  Node store, also with observability off; Alerts carry `spec.nodeId`
  under `rule|node/<id>|`, Incidents' copies too; `nodeGone`,
  `NodeGone`/`NotJoined`; Healthy Unknown is `NoData`), T023
  (`a8b073c`, `GET /v1/availability` reads the cluster: one platform
  `ServiceView` per workload named by Node, `ComponentWorkloads` counts
  tied and single-replica Components, unread counts never ha; a new
  Environment reconciler sets every Environment `single-instance` with a
  `HighlyAvailable` condition from the Node store; Environments' status
  is the server's; a drain preview's pods through `PodsOn`; RP-188),
  T024 (the console: `/nodes` with join requests, machines,
  availability per layer, invitations and plans; `/nodes/{id}`,
  `/nodes/plans/{id}`; approving decides the approval the server filed
  when it matches, else sends the CLI's request; node verbs on
  Approvals with their preview; the `nodeHealth` rule form on Alerts;
  availability read on open, not polled; bundle 171.8/176 KiB, RP-189),
  T025 (ADR 0029; `deployment-profiles.md`, `bootstrap-agent.md`,
  `operations.md` "Nodes (spec 031)", `authorization.md`,
  `approvals.md`, `resource-model.md`; RP-171–176 written, the index
  to RP-189; `build-vs-adopt.md`; Contributor may make invitations, as
  the plan left it).
  **M1 closed:** go-reviewer
  found 18 items; fixed in T006 and `3ddc054`, three carried, two left
  as is (the list is under M1 in `tasks.md`). Each task's "Done as" is in
  `tasks.md`.
- **T026 done** (live run on Google Cloud, 2026-12-11/12; see its
  "Done as" and `verification.md` "T026"): criteria 1–11, 14, 15,
  17–23, 25 PASS live; console and MCP for 16 and 26 moved to T028 (the
  user); T027's three-node measurements later too. Fixes this session:
  `3c42ef2`, `445ed65`, `58e7b7f`. `teardown.sh` done, the project holds
  only the `default` network.
- **T030 done** (plan Amendment 2, approved 2026-12-12, for T026's
  F11: after `convertDatastore` the etcd revision starts below SQLite's
  last, so whatever ran through the restart watches from a future
  revision and sees nothing). The HA plan has 8 steps: step 5
  `refreshWatchers` restarts each other machine's K3s, rolls out every
  workload with a pod from before the conversion (system first), then
  checks a new Service resolves (`NodeCluster.RefreshWatchers`,
  `providers/compute/kubernetes/refresh.go`; RP-192; `operations.md`
  "After a datastore conversion"). Live on Google Cloud the same day
  (`verification.md` "T030"): the plan Succeeded, step 5 in 2 min 39 s,
  then a new Service resolved and a new volume was Bound. F14 fixed (Job
  pods not named); F15 (K3s's Traefik chart vs. the Gateway API CRDs on
  a fresh primary) carried as bug #515. Test bed torn down.
- **Next: spec 037 first** (epic #516, branch `spec-037` from
  `spec-031`; approved 2026-12-12): K3s's bundled Traefik disabled, new
  installs and a one-time migration plan (bug #515). Its T009 migrates
  the L480; **then spec 031's T028** runs on it (console and MCP for 16
  and 26, T030 on the real machine), T027 (three-node measurements
  deferred), T029. Spec 031's PR merges before 037's.
  - **Spec 037 so far (2026-12-12):** T001 POC (`e39e051`), T002 types
    (`9f43fb3`), T003 provider (`a4c3378`: `BundledIngress`,
    `ClaimGatewayDefinitions`, snapshot counts Gateway API CRDs only),
    T004 agent (`cc6625c`: op `disableBundledIngress`, bootstrap
    drop-in), T005 planner + runner (`f2896ff`:
    `core/reconcile/bundledingress.go`; the primary's condition, the
    plan proposed from it, one plan at a time, the final check counts
    control-plane machines, not datastore members) T006 console (`6f6cf34`: goal,
    actions, a notice on the primary's page from its condition; bundle
    172.0/176 KiB), T007 docs (`dd6aee2`: ADR 0011 amendment,
    `operations.md` "The bundled ingress controller", RP-193) all done,
    issues #517–#523 closed and ticked on #516.
    T008 live on Google Cloud (2026-12-12, `verification.md` "T008"):
    criteria 1–9 PASS, 10 via API/CLI (console and MCP in T009), 11
    measured on GCP (Traefik's pod 19–24 MiB; the L480 in T009). Plan
    **Amendment 1** (the user chose F1 and F2): a failed removal is
    proposed again; the preview names each server and counts the
    definitions kept; F3 fixed (the snapshot no longer counts Traefik's
    own Deployment, Service, ServiceLB DaemonSet). Test bed torn down.
    **T009 done** (#525, the L480, 2026-12-12, `verification.md`
    "T009"): adopted as the primary, the plan approved in the console,
    Succeeded in 40 s; criteria 3, 4, 5, 9, 10 (console and MCP) PASS,
    11 measured (RP-194, bench results `2026-12-12-spec037-l480`).
    Found outside the spec: F1 = bug #527 (an L7-policy route timing out
    beside Tailscale: `src_valid_mark` makes the proxy redirect a
    martian; PR #529 **merged** into `main` (`80004c3`): the agent's
    bootstrap writes `/etc/sysctl.d/60-serendip-cilium.conf`,
    `accept_local=1`, RP-195; the L480 has the file (the user, by hand).
    **Still open on #527: the same call in spec 031's join operations,
    on `spec-031` after it takes `main`**). F2 = bug #528: PR #530
    (`fix-node-link-speed`: the default route's interface, else the
    fastest physical one; live on the L480 1000, was 10000), merged into `main` (`fb7ad2e`), #528 closed.
    **Spec 031's T028 is in progress** (below).
- **T028 in progress (2026-12-12 evening).** `verification.md` "T028"
  and `tasks.md` T028 (on `spec-031`) hold the detail. Machines: the
  L480 (primary, `.22`), `serendip-vm1-amd` (VirtualBox on the desktop,
  `.12`, user `serendipamd`), `serendip-vm2-intel` (VirtualBox on the
  Zenbook, `.31` static, user `serendipintel`); DHCP reservations for
  all three in the router (ZTE F670L). Now: **the L480 alone again**
  (one etcd member, every workload healthy); both VMs removed, K3s gone
  from them (VMs can be powered off). Done live: criteria 5, 6, 8, 9, 10, 14, 15, 16 (all
  four interfaces, every stage), 21, 22, 26 (console, MCP), a worker's removal,
  T030's step, T027's numbers. Fixed during the run (on `spec-031`,
  merged into `spec-037`; the L480 runs `4899e81`): `f3d2589` (cni in
  disableBundledIngress's settings), `42e2312` (15-min join wait),
  `f425e67` (console: Remove on a Failed Node), `3bf7be8` (a plan
  settles its machine's worker join; step 5 skips workloads unavailable
  before), `4544d9e` (F11: a stopped demotion leaves a worker record;
  removal takes the role from the cluster; the L480 doesn't run it yet).
  The L480 lost power mid-demotion (14:26–14:49): the plan Failed though
  the cluster reached the planned state (F10, fixed after: a failed join
  looks for the machine for 5 min, RP-196). #527's join half: `f7993d7` (Closes #527 when 031 merges).
  Deleted at the user's request: the t029 seed Project.
  **Findings settled (2026-12-12 night):** F9 fixed `0f30c7d` (a Node
  not Ready on a changed address reads `Healthy=False`,
  `AddressChanged`, RP-197); F8 fixed `bfa8d52` (remove preview lists
  only the Node's volumes; Removed/Rejected Nodes drop watch
  conditions, joined ones their recommendation; "1 member" wording);
  F7 left to the Node pools spec (the user), workaround in
  `operations.md`, RP-198 (`0047834`). All on `spec-031`, merged into
  `spec-037` (`aff0b0a`), both pushed. The L480 runs none of F7–F11's
  fixes yet (it runs `4899e81`).
  **Next:** close T028 (#511: tick #72), then T027's write-up (risk
  register), T029, 037's T010.
  **Node pools** (platform and application workers, F7's promotion of
  joined workers): added to the PRD as a proposed spec (the user,
  2026-12-12); its place in the order is undecided.
  Test-bed notes: a webhook receiver (`python -I D:/t028/hook/recv.py
  D:/t028/evidence/webhook.log`, port 8765) for the `t028-node-health`
  rule and the `t028-webhook` channel; the desktop CLI signs in through
  the console tunnel (`ssh -N -L 8088:localhost:8088 -L
  30080:localhost:30080 serendip@serendip-l480`); `~/t037/cli.sh` on the
  L480 runs the CLI with an API key; `D:\t028\mcp_call.py` calls MCP
  tools; `D:\t028\update*.sh` are the sudo scripts used. VirtualBox VMs
  froze twice (Hyper-V underneath), and a VM's DHCP lease can move.
- **Decided beyond the plan (T010; the user confirmed "for now", 2026-12-07):** env
  vars instead of `--agent-listen`/`--agent-binaries`; the console's
  listener serves no `/v1/agent/*`; heartbeats kept in memory, written
  on change or every 5 min; node names follow the cluster's rule, a
  live name is 409. Earlier: the agent routes refuse
  everyone but a node, an Owner at `/` included (T009); a cordoned worker isn't
  promoted in the HA plan; a node principal holds only Node Agent, at
  its own Node; an AI agent may hold Node Onboarding (joins still wait
  for a person).
- **GitHub:** the 29 task issues exist (#484 = T001 … #512 = T029),
  sub-issues of #72. #484–#502 closed by hand (the branch isn't
  merged); epic #72's body is in epic #1's layout, ticked per task.
  Per task from now on: commit with `Closes #N`, push, close the issue,
  tick the epic, one write a minute.
- **PR #513** (flaky `TestBackfillDeliveries` fix) merged into `main`
  as `df851f7`. `spec-031` doesn't have it yet, so that test can still
  fail here about 1 run in 5 until the branch takes `main`.
  `gh`'s active account is serendipinfra: switch to Yasindu007 only to
  open a PR (`gh auth switch -u Yasindu007`), then back.
- **Test beds:** Google Cloud trial, project `serendip-test-517008`
  (account `serendipinfra@gmail.com`, $10 budget alert excluding
  credits; never upgrade; delete VMs after each use; nothing is running
  now). Call gcloud by its full path
  (`/c/Users/malit/AppData/Local/Google/Cloud SDK/google-cloud-sdk/bin/gcloud`).
  Outbound port 22 may be blocked where the user is: reach VMs through
  `gcloud compute start-iap-tunnel <vm> 22 --local-host-port=localhost:222N`
  and plain `ssh -p 222N`; never `gcloud compute ssh` (it offered to
  overwrite `~/.ssh/id_ed25519`). The user will buy 2+ real nodes for the
  final run with the L480 (T028); desktop/Zenbook VMs are the fallback.
  Oracle: no Arm capacity, abandoned.
- **L480 state (2026-12-12):** runs `spec-037`'s build (`7da8f83`);
  spec 030's binary kept as `~/.serendip/bin/serendipd.spec030`, the
  store backup in `~/old-serendip-2026-12-12/`. Agent channel on
  (`/etc/systemd/system/serendipd.service.d/t037-agent.conf`,
  `192.168.1.22:8089`, binaries in `~/.serendip/agent-bin`);
  `serendip-agent` installed and the L480 adopted as the primary Node
  (`01a268fb-47d7-…`); Traefik removed. `~/t037/cli.sh` runs the CLI as
  `t030-verifier`. On the desktop: the kind dev `serendipd.exe` and the
  `serendip-t018` container were stopped for the console tunnel, and
  the local CLI is signed in to the L480 (`localhost:8088`).
  Before that: spec 030 (`6af361b`) was its service. The spec-029
  binary and the store backup are in `~/old-serendip-2026-12-06/`. A
  systemd drop-in `/etc/systemd/system/serendipd.service.d/t030-keys.conf`
  loads `~/t030/service-keys.env` (`t030-verifier`, Owner at `/`;
  `t030-reader`, Reader on t029); it can go once nothing needs the keys
  (the user runs it: `sudo`). A run by hand needs a new key actor name
  (`EverAssigned`). No expenses or currency are set. It runs `main`'s
  console fixes and ThunderID logo only after a rebuild from `main`.
- **Kind state:** the currency is EUR, with no expenses or budgets.
- **Drive D: went RAW on 2026-12-05** (fsync and in-page I/O errors),
  and came back after a restart. If it happens again, stop writing to D:
  at once and copy work to C:. Consider checking the drive's health.

**Planned order** (the user, 2026-11-24/28): 031 small-3
(#72), 036 Workload identity (#382), 032 Longhorn (#73), 033 Setup
wizard (#74), 034 HTTPS (#75), 035 Hardening and console gaps (#76).
Spec 036 runs after 031 but keeps the next free number, so the other
epics keep theirs.

**Fixes outside a spec, merged 2026-12-06:** PR #481 (Serendip's logo on
ThunderID's sign-in page; the L480 gets it once it runs a build from
`main`) and PR #482 (stale status text, the CodeRabbit hook's path; the
CodeRabbit CLI is signed out: the user can run `wsl` then `coderabbit
auth login`).

## Done specs (one line each; detail in `specs/NNN-*/verification.md`)

- **030 Cost and delivery insights** (#71): PR #483 merged 2026-12-07 by
  `serendipinfra` (`db3ec40`, merge commit). Criteria 1–36 PASS (13 by
  unit tests only: no Component can declare a volume in v1). ADR 0028;
  RP-149 to RP-169. **Optimise later:** RP-165 (sample CPU 73 ms on the
  L480) and RP-166 (idle +4.9 MiB). CI caught a console crash on
  malformed answers, fixed with `apiDocument` (`ui/src/api/client.ts`).
- **029 AI diagnosis** (#70): PR #452 merged 2026-12-05 by
  `serendipinfra` (`6c7d8ea`, merge commit). Criteria 1–20 PASS.
  RP-147 and RP-148 accepted (RP-148: +1.4 MiB idle). ADR 0027.
  Open for later (not v1): mapping the autonomy matrix's SEV1–SEV4 to
  the built severities ("Autonomy beyond Review").
- **028 Incidents** (#69): PR #425, `a7e6462`, 2026-11-29.
- **027 Templates and a scaffolder** (#68), **026 Secrets into
  Components** (#67, PR #381), **025 Networking** (#66, PR #368), **024
  Alert rules and notification channels** (#65): merged.
- **001–023:** merged; every epic is DONE with its checklist and
  `verification.md`.

## The L480 (the first real node, since 2026-11-28)

- **Hardware:** ThinkPad L480, i5-8250U (4c/8t), 7.5 GiB usable (two
  SO-DIMM slots, so 16 GB is one stick away), 128 GB NVMe. Ethernet runs
  at 100 Mb/s only (the cable or the port). Battery charge limit 75–80%.
- **OS:** Ubuntu Server 24.04.5 at **192.168.1.22** (a DHCP reservation).
- **Reach it as `serendip-l480`** (Tailscale, 100.80.135.53; since
  2026-12-06), from home or the office. No router port is forwarded.
  SSH is key only (`/etc/ssh/sshd_config.d/10-no-passwords.conf`).
  `192.168.1.22` works only at home.
  User `serendip`, key login from the desktop's `~/.ssh/id_ed25519`. Lid
  and sleep disabled, 4 GB swap. `sudo` needs the user's password, so
  **the user runs every root step**.
- **K3s** v1.36.4+k3s1 with Cilium 1.20.5 (`serendip-agent bootstrap --cni
  cilium`). Secrets encryption is on. Kubeconfig: `~/.kube/config`.
- **`serendipd`:** the systemd service `serendipd.service`, running as
  `serendip`, with its state in `~/.serendip/`. The binary
  `~/.serendip/bin/serendipd` is the **spec-029 final build**. It listens
  on 127.0.0.1:8088. Logs: `journalctl -u serendipd`. Backup of the store
  and the earlier `main` binary: `~/old-serendip-2026-12-04/`.
  - The AI connection is **disabled**, because its endpoint was a desktop
    tunnel. The desktop's llama-server, proxy and tunnels are stopped.
    The CUDA build and the model are kept in `D:\t029`.
- **On it:** the observability package; `demo` / `development` / `web`
  / nginx (IDs in `~/.serendip-l480/ids.txt` on the desktop); the seeded
  t029 Project.
- **From the desktop:** `ssh -N -L 8088:localhost:8088 -L
  30080:localhost:30080 serendip@serendip-l480`, then http://localhost:8088
  (sign in as `admin`; the password is in the Secret
  `serendip-identity/serendip-identity-admin`, read on the node). The kind
  `serendip-t018` must be stopped first, because it holds port 30080.
- **Measured costs:** RP-089 and the footprint doc
  (`profiles/edge-1/bench/results/2026-11-29-l480-packages/`).
- **Anytime (the user):** a better Ethernet cable, optionally a second
  8 GB stick, and a check that the battery limit survives a reboot.

## Test beds (desktop)

- **`serendip-t018`** (kind, kindnet): the main dev cluster, kubectl
  default context `kind-serendip-t018` (the repo's kube-context guard
  reads it). The spec 029 state is left on it: seed Project t029, INC-7
  resolved, extra role assignments on t029. CPU requests are near full,
  so a rolling update's surge pod can stay Pending. Start it with `docker
  start serendip-t018-control-plane`.
- `serendip-t025` and `t025` are stopped (`docker start
  <name>-control-plane`).
- `kind load` fails here: use docker save + ctr import into the node.
- **Orphan platform objects** (a Component or Project gone from the store
  but still running): on kind, test debris, deleted. 2026-12-05: spec 014's
  projects `app-2c9fee5557` and `app-b591c724ce` (4 Components, 5 pods),
  found by the cost sampler as unattributed. If it happens on the L480 or
  right after a delete through Serendip, treat it as a possible clean-up
  bug instead.
- The CLI needs `serendip login` again after Thunder restarts.
- **The user does these** (the permission classifier refuses them):
  starting Docker Desktop, editing `.claude/settings*.json`, and
  `dev-up.ps1 -Restart` (the user types `!` first, with no space).
- **Disk:** C: runs full. If `go test` fails for space, set `GOTMPDIR`
  and `GOCACHE` under `D:\gotmp`.

## GitHub

- Org repo `Serendip-Infra/serendip-infra` (remote `upstream`); fork
  `Yasindu007/serendip-infra` (remote `origin`). The fork's `main` is
  stale and not used. Branch from `upstream/main`.
- `gh` has two accounts. **`serendipinfra` is active**: it merges PRs,
  writes issues and epics. Open a spec PR as Yasindu007 (`gh auth switch -u
  Yasindu007`, then switch back), with `--no-maintainer-edit` (the fork's
  collaborator grant is refused).
- The token lacks the `project` and `workflow` scopes. Add them with `gh
  auth refresh -h github.com -s project,workflow` only when they're
  needed. If pasting a PAT fails, use the browser device flow.
- **Deferred cleanup (the user, 2026-11-16, "later but keep in mind"):**
  #283 duplicates #284 and should be closed. About 245 backfilled task
  issues lack an assignee and a milestone, and 59 have overlong titles.
  The fix is one paced PATCH per task, about 13 h, as a background run.

## Open, not scheduled

- **On hold since 2026-10-20:** RP-014 (a Secret write can answer 409
  after writing), RP-015 (show an agent's sponsor by name), RP-017 (an
  opaque paging cursor); approval retention (RP-003); approval policies
  for people (RP-007); other destructive verbs once the API has them; a
  real T470 run (RP-008).
- **Hardware tiers:** how low/medium/high/custom installs fit with the
  topology profiles (`deployment-profiles.md`, open questions).
- **Serendip's own logging** (the user, 2026-12-07: "will look into
  logging separately"): `serendipd` runs on the host, so its logs reach
  journald only, never OpenObserve; heartbeats leave no log line
  (RP-178). Don't add per-heartbeat logging in spec 031.
- **No public domain yet**, for email with DKIM. Not decided.
- **After v1 GA:** the full test pass on real hardware; releases (tags,
  semver, changelog) and branch protection on `main`; Runbooks and a
  HolmesGPT POC (PRD "After v1 GA").

## Standing instructions

- Setup wizard: every required capability shows a recommended default
  (clearly labelled) plus alternatives. See `docs/PRD.md`, "Setup wizard
  philosophy".
- Run `contract-guardian` before every commit touching `core/` or
  `providers/`.
- Keep this file current at natural checkpoints, and short. Rewrite
  stale sections, don't append.
