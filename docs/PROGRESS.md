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
builds, adopts or rejected, and why), `docs/roadmap-after-ga.md` (the
ordered plan after v1 GA).

Last updated: 2026-12-14 (spec 036 T001–T015 done, T016 next)

## Current phase

**Spec 031 small-3 merged** (PR #531, `3e72b6f`, 2026-12-12; epic #72
and bug #527 closed). F7 (promoting a joined worker) is left to the
**Node pools** spec, a proposed spec in the PRD (the user, 2026-12-12),
its place in the order undecided.

**Spec 037 merged** (PR #532, `6905506`, 2026-12-12; epic #516 and bug
#515 closed).

**Now:** spec 036 Workload identity (#382), branch `spec-036` (pushed to
the fork). The spec, plan and 16 tasks are approved (2026-12-13), with
TLS to OpenBao, workload writes (Secrets Officer), an opt-in audit and
file-refresh settings.
- User-assigned identities and federated credentials went to a proposed
  spec in the PRD.
- Task issues #533–#548 are sub-issues of #382, and the epic body is
  current.
- **T001 is done** (`b51bc7f`, #533 closed): `plan.md` "Checked live in
  T001".
- **T002 is done** (`6c0efb7`, #534 closed): the core types and the
  provider interfaces in `core/reconcile/identity.go`. `Deploy` now takes
  `DeployExtras`.
- **T003 is done** (`e0f52b8`, #535 closed): the API's part. Turning an
  identity on again before its clean-up is 409 (RP-201). The store keeps
  `has-access-to` edges with each assignment.
  `sqlite.DeleteAssignmentsToPrincipal` is waiting for T006's reconciler.
  RP-199 to RP-202 are registered.
- **T004 is done** (`7e389b2`, #536 closed): OpenBao's own
  ServiceAccount, Kubernetes auth, one policy and one role per identity.
  RP-203, RP-204.
- **T005 is done** (`5de5d0e`, #537 closed): OpenBao serves TLS only.
  - cert-manager issues an internal CA and `openbao-tls`.
  - `serendipd` uses the `https:` service proxy.
  - The Secrets setup waits for cert-manager.
  - `CertReloader` sends `SIGHUP` through the new
    `kubernetes.Client.Exec` after a renewal. A failing check shows as
    reason `CheckFailing`.
  - `Deployer.EnsureCAConfigMap` is for T008.
  - RP-205 to RP-208 are registered. Evidence:
    `testdata/t005-live.txt`.
- **T006 is done** (`e61c4eb`, #538 closed): the Deployment reconciler
  works out grants, gives access and the pod sign-in, sets
  `IdentityReady`, and removes a turned-off or deleted identity.
  - A deleted Deployment's principal reaches `UndeployCleanup` through
    the new `ApprovalRef.principalId`.
  - `serendipd` shares one policy engine between the API and the
    reconciler (`api.WithPolicyEngine`).
  - RP-209 to RP-211 are registered.
- **T007 is done** (`d477234`, #539 closed): the pod side in the
  OpenChoreo provider: the identity ServiceAccount, the CA, the component
  type's `serendipIdentity`, the SecretProviderClass (wired in T009),
  clean-up by label. Both ServiceAccount fields are set and omitted
  together (RP-212). RP-212 to RP-214; `testdata/t007-*`.
- **T008 is done** (`17cedf7`, #540 closed): the optional `secretfiles`
  package (the CSI driver and OpenBao's CSI provider by Helm).
  - Packages take settings (`ProviderInstanceSpec.Settings`,
    `PUT /v1/packages/{name}`) and name users (`GET /v1/packages`).
    Removal is 409 while users exist, through a delete guard in the
    store's transaction (`SetDeleteGuard`), on both delete paths.
  - Found live: Helm's `--repo` read the host's repository list
    (`helm.RepoChart` keeps it off), and the provider chart's
    cluster-wide token grant isn't needed, so every pass deletes it
    (RP-219).
  - RP-215 to RP-219; `testdata/t008-live.txt`. Requirements are a kind
    first cut until T014.
- **T009 is done** (#541 closed): `SecretFilesDelivered`.
  - The causes are checked in plan decision 5's order, as amended by
    T009. Ready needs the condition. `valueChangedAt` comes from the
    named Secrets' `lastSyncedAt`.
  - The source goes to the platform only when Deploy runs, and
    `MountFailed` outranks the platform's `DeployFailed`.
  - Found live and fixed:
    - `MountFailed` was hidden by `DeployFailed`;
    - every `--remove-secret-file` was refused (a T003 gap);
    - `--rotation false` was refused (every boolean flag now takes a
      following `true` or `false`).
  - RP-220 to RP-222. Evidence: `testdata/t009-live.txt`.
- **T010 is done** (`79667a0`, #542 closed): writes by workloads are
  noticed.
  - Each pass reads a Secret's value version in place of the existence
    check, so there's no extra GET. Every unrecorded version counts as a
    write: this changes plan decision 14, which is amended (RP-224).
  - `lastWrittenBy` is `workload` only on a Secret some identity may
    write; it's inferred (RP-223).
  - `status.providerPath` is set. RP-014 is fixed and closed.
  - Criterion 15 passed live. Evidence: `testdata/t010-live.txt`.
- **T011 is done** (`9d2a419`, #543 closed): the opt-in audit.
  - The switch is `PUT /v1/secrets/settings` (Owner at `/`).
    `SecretsSettingsReconciler` reports `WorkloadAuditApplied`. The
    device is its own `audit.hcl` in OpenBao's ConfigMap, under its own
    field manager, reloaded by `SIGHUP`.
  - With the audit on, a noticed write's writer comes from OpenBao's
    recent log (RP-223 narrowed, RP-226).
  - **Changed from plan decision 15** (the user chose both):
    - a Secret's access log, `GET /v1/secrets/{id}/accesslog` (Log
      Reader; CLI `secrets access-log`), replaces the logs-filter link;
    - every caller is audited, since OpenBao has no filter (RP-225: 50
      lines/min on kind, 94% Serendip's).
  - `contract-guardian` passed; its findings are fixed (the `audit`
    field in the answer among them). RP-225 to RP-228. Evidence:
    `testdata/t011-live.txt`.
- **T012 is done** (`2f27c4f`, #544 closed): on Cilium the OpenBao
  deployer applies `serendip-openbao-ingress` before the StatefulSet,
  and deletes it elsewhere. `GET /v1/secrets/status` answers
  `podAccessRestricted`: true only for the policy as applied, Valid, on
  a network that enforces policies.
  - Live on K3s 1.36 + Cilium 1.20.5, by serendipd's setup code in a
    harness, now deleted with its container. On kind the answer is
    `false`.
  - Cilium in a K3s container needs a shared bpffs inside it (recipe:
    `D:\t036\t012\k3s-up.sh`).
  - RP-229, RP-230. Evidence: `testdata/t012-live.txt`.
- **T013 is done** (#545 closed): the console, walked through in
  headless Chrome on `serendip-t018` (`testdata/t013-live.txt`,
  `t013-01` to `t013-24`). No page or request held a marker value.
  - The parts: identity on/off and the Access link, secret files (on
    Components too), both conditions, the Workload type, the Secret
    page's path, writer and access log, Settings › Secrets, and the
    package's users and refresh.
  - The API gained `assignableToWorkloads` on role definitions. T015
    adds it to `authorization.md`.
  - **JS budget:** rarely opened screens load on demand, and only the
    first load is budgeted: 162.2 of 176 KiB (RP-164 updated, RP-189
    fixed).
  - **Found live and fixed:** a stale `WorkloadAuditApplied` right after
    the switch (a changing PUT now marks it Pending), and a 409 on saving
    a rolling Deployment's form (`putSpec` retries past a status-only
    change; RP-231).
  - **Raised, not fixed:** a role assignment at a deleted scope stays
    (spec 017). T011's Log Reader assignment on the deleted t036h is
    still there and grants nothing. Filed as bug #549 (2026-12-14), not
    part of spec 036; fixed next, right after spec 036 merges (below).
  - T010's bed (Project t036h) is deleted. The dev `serendipd` (PID
    22092) runs T013's build. The audit is off on `serendip-t018`, and
    the package's refresh is 2m.
- **T014 is done** (`8594ea1`, #546 closed): spec 036 on the L480
  (`testdata/t014-live.txt`). Criteria 4, 12–16 and T012's checks PASS.
  - The upgrade from spec 037's build rolled only OpenBao (~11 s).
  - The package's measured cost replaces T008's kind cut: 35 MiB/5m
    idle, 40 MiB/10m in use. `GET /v1/packages` shows it. Samples:
    `profiles/edge-1/bench/results/2026-12-13-l480-secretfiles/`.
  - RP-215 is rewritten (the API server's share is lost in the node's
    drift) and RP-232 is new (the audit switch applies in 15–81 s).
- **T015 is done** (#547 closed): ADR 0030, and the six docs, the
  build-vs-adopt table and the register are updated. RP-096 is narrowed
  to secret variables. RP-233 and RP-234 are new (two plan risks that
  had no entry). The `docs-keeper` review's findings are fixed.
- **T016 (close the spec) is next:**
  - point criteria 1–16 to their evidence in `verification.md`;
  - run `go test ./...` and the UI tests;
  - rewrite epic #382's body (through a checked file on D:);
  - **ask the user** before opening the PR (as Yasindu007) and before
    merging it.

  The current CLI is `D:\t036\t009\serendip-new.exe`.
- **Epic #382 was blanked for about 2 minutes** on 2026-12-13 by a
  pipe into `gh issue edit`. It was restored from GraphQL
  `userContentEdits`, with only T005's changes. The memory now says to
  build and check the body in a file on D: first.
- The scratch test beds are deleted (T008's Project `t036f` too).
  `serendip-t018` is its spec-029 state, plus T004's Kubernetes auth,
  T005's TLS, and T008's package with the driver's two CRDs.

**After GA** (the user, 2026-12-13, after a review of floci-az):
`docs/roadmap-after-ga.md` and the PRD's "After v1 GA" section give the
order:
1. Terraform/OpenTofu provider
2. on-demand packages
3. PostgreSQL
4. object storage (S3)
5. cache and messaging
6. Azure Policy, ported from floci-az
7. optional floci-az dev/test package

Apps use standard drivers, not the Azure SDKs. There's no ARM
compatibility.

Test-bed notes (T028): a webhook receiver (`python -I
D:/t028/hook/recv.py D:/t028/evidence/webhook.log`, port 8765) for the
`t028-node-health` rule and the `t028-webhook` channel; `~/t037/cli.sh`
on the L480 runs the CLI with an API key; `D:\t028\mcp_call.py` calls
MCP tools; `D:\t028\update*.sh` are the sudo scripts used. The two
VirtualBox VMs (`serendip-vm1-amd` `.12`, `serendip-vm2-intel` `.31`,
DHCP reservations) froze twice (Hyper-V underneath). The L480 now runs
spec 036's build, which has T028's F7–F11 fixes; its cluster-init drop-in stays 0600 until `sudo chmod
644 /etc/rancher/k3s/config.yaml.d/50-serendip-cluster-init.yaml`.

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
- **L480 state (2026-12-14):** runs `spec-036`'s build (16aac6b plus
  T014's figures, sha256 `c237ced3…`, since 2026-12-13 22:23 UTC), alone
  on a one-member etcd. OpenBao serves TLS; the workload audit is off;
  the `secretfiles` package is removed (its two CRDs stay); T014's bed
  (Project t036l) is deleted. Backups: spec 037's binary and the store in
  `~/old-serendip-2026-12-13-t036/`, earlier ones in
  `~/old-serendip-2026-12-12/`. T014's scripts and the new CLI are in
  `~/t036` (`cli.sh` runs it as `t030-verifier`; no test value is left).
  The agent channel is on (`t037-agent.conf`, `192.168.1.22:8089`), the
  L480 is the primary Node (`01a268fb-47d7-…`), Traefik is removed. The
  drop-in `t030-keys.conf` loads `~/t030/service-keys.env`
  (`t030-verifier`, Owner at `/`; `t030-reader`, Reader on t029); it
  can go once nothing needs the
  keys (the user runs it: `sudo`). A run by hand needs a new key actor
  name (`EverAssigned`). It runs `main`'s console fixes only after a
  rebuild from `main`.
- **Kind state:** the currency is EUR, with no expenses or budgets.
- **Drive D: went RAW on 2026-12-05** (fsync and in-page I/O errors),
  and came back after a restart. If it happens again, stop writing to D:
  at once and copy work to C:. Consider checking the drive's health.

**Next after spec 036 merges** (the user, 2026-12-14): fix bug #549 on a
`fix-*` branch from `upstream/main`, with a PR, before spec 032 starts.
About a day.
- **The fix:** `sqlite.Store.Delete` also removes the role assignments
  scoped to anything the delete removes, cascades included, in the same
  transaction. Each is audited, listed in the delete's Approval, and
  sends its event. Share the loop with `DeleteAssignmentsToPrincipal`
  (`core/store/sqlite/workload.go`).
- **Design, as in Azure** (the user agreed, 2026-12-14):
  - no extra permission check: the assignments go with their scope;
  - they're not part of a waiting approval's pinned blast radius, so a
    new assignment can't make the delete stale.
- **Also:**
  - a one-time startup sweep of assignments whose scope is already gone,
    with one Approval: the one on `serendip-t018`, and any on the L480;
  - store tests (direct, cascade, the Approval's list, audit, events);
  - drop "Re-created resources" from `authorization.md`'s known limits,
    and add a note to `approvals.md`;
  - `contract-guardian`;
  - a live check on kind.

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

- **037 Disable the bundled Traefik** (#516): PR #532 merged
  2026-12-12 by `serendipinfra` (`6905506`, merge commit). Criteria 1–13 PASS (Google Cloud in both orders and on three
  members; the L480 migrated in 40 s). Amendment 1 (re-propose after a
  failure; the preview names servers and counts). RP-193, RP-194.
- **031 small-3, more nodes joining** (#72): PR #531 merged 2026-12-12
  by `serendipinfra` (`3e72b6f`, merge commit). Criteria 1–29 PASS (live
  on Google Cloud and the L480 with two VMs; 12, 13, 24 by unit tests).
  ADR 0029; RP-170 to RP-192, RP-196 to RP-198. Decisions beyond the
  plan: env vars for the agent channel; heartbeats in memory, written on
  change or every 5 min; an AI agent may hold Node Onboarding.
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
  `~/.serendip/bin/serendipd`. It listens
  on 127.0.0.1:8088. Logs: `journalctl -u serendipd`. See "L480 state"
  above for the build it runs and the backups.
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
