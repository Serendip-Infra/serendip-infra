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

Last updated: 2026-12-22 (spec 038: T001 to T019 done, T020 next)

## Current phase

**Spec 036 merged** (PR #550, `8aa3ef4`, 2026-12-14, by `serendipinfra`
with a merge commit; epic #382 and all 16 task issues closed). Specs 031
small-3 (PR #531) and 037 (PR #532) merged on 2026-12-12. F7 (promoting
a joined worker) is left to the **Node pools** spec, a proposed spec in
the PRD, its place in the order undecided.

**Spec 032 merged** (PR #574, `868a210`, 2026-12-20, by `serendipinfra` with a
merge commit; epic #73 and all 20 task issues closed).

**Now: spec 038, Serendip's own backup,** on branch `spec-038` (epic #576,
tasks #577 to #596). The spec, plan and tasks are approved (2026-12-20), with
ADR 0032's exceptions for the restore command. **T001 to T013 are done:** a
platform backup runs end to end, on a schedule with retention, health in
`GET /v1/availability` and a `platformBackupHealth` alert. The API
(`/v1/platformbackup/...`), the recovery kit and the Owner-only actions
are in place, with the catalogue entries, and the CLI prints the kit and the
backups (every `platform-backup` command run on kind). T011 prepares a
restored store (`sqlite.PrepareRestoredStore`, unit tests). T012 is
`serendipd restore --kit <file>`, run live on a throwaway cluster
(`t012-live.py`, all pass: each refusal, killed at every step and run again,
an older backup). `serendipd` now locks its store (`<store>.lock`) and won't
start on an unfinished restore. T013 (`fdda0f4`, #589 closed) makes a
restored store start paused: the API refuses every write (409, audited), the
loops wait, and `GET /v1/platform/restore` is the review; a person resumes
(`serendip platform-restore resume --version N`). Run live (`t013-live.py`,
all pass: 30 minutes paused unchanged; after the resume a held delete, a
missed schedule and retention ran). T014 (#590 closed) carries out each
Volume's choice at the resume (restore, empty or later, only once the
storage is seen gone) and builds a source app's missing image again at the
same commit before its apps run; a source that's gone is named. Run live
(`t014-source.py` then `t014-live.py`, all pass). **It found a gap, now
T014a (approved 2026-12-21):** OpenChoreo's releases live only in the
cluster, so after a restore a pinned Deployment can't run and an unpinned
one gets a new release name (RP-278, plan decision 13). T014a (#597 closed)
backs the releases up (format 2), puts them back after the resume before
each Component's apps, and rebuilds each pinned release's older image at its
own commit. Its first live run found that last gap in T014, and the rerun
passed. T015 (`cae0b35`, #591 closed): an install whose vault mark another
install took (a restore elsewhere) writes nothing more there: app backups,
restores and deletes, platform backups and the vault's check
(`core/reconcile/vaultguard.go`, RP-280). Live (`t015-live.py`): an hour with
every write due, the vault's objects and Garage's request log unchanged.
T016 (`c0b19f0`, #592 closed): the console's platform backup page
(`/platform/backup`), one backup's page, the paused banner and the restore's
review (`/platform/restore`), walked live in light and dark on a copy of the
dev store (`t016-live.txt`, screenshots `t016-NN-*`). The three fixes it found
(the kit's screenshot, the banner's lag, a squeezed notice icon) weren't
walked again. T017 (#593 closed) wrote the docs (`operations.md` "Serendip's own backup"
and "Recovering from a lost machine", RP-281 to RP-287), and T018 verified them.
T018 (`86573d5`, `9be3363`, #594 closed), the disaster test, passed in full:
criterion 4 on kind (a new install's people, Secrets and three apps, the
cluster and all state deleted, restored from the kit alone by following the
procedure), criterion 16 (a backup of the restored install onto K3s on a
throwaway Google Cloud VM, now deleted) and criterion 13 (no test secret in
any log, audit log, API answer or CLI output). Logs: `t018-live.txt`,
`t018-k3s.txt`. **It found one thing, now fixed:** restored Deployments read
Ready True from the backup while paused; the store's prep now sets Ready
Unknown, `RestoredFrom` ("Restored, not running yet" in the console).
T019 (`3be6011`, #595 closed), on the L480:
- **Criterion 15:** one platform backup of its own Serendip to a test vault (the
  desktop's Garage, bucket `t019`, over Tailscale through
  `D:\t019\fwd.py`), the schedule off. It took 51 s, sign-in and Secrets
  stopped for 10 s, and it added 17.4 MiB. The app answered throughout.
- **Criterion 17:** `serendipd` idles 1.5 MiB above `main`.
- **Figures:** `profiles/edge-1/bench/results/2026-12-22-spec038-l480/`.

**Next: T020** (#596) closes the spec. Its first step is clean-up:
1. The clean-up reaches the vault, so check the forwarder runs first. If it
   doesn't, start it: `python -I D:/t019/fwd.py 100.105.72.12 3900 127.0.0.1
   3900`, in the background.
2. Run `python3 ~/t019/t019-live.py clean` on the L480. It removes the backup,
   the policy, the vault, its 3 Secrets, `t030-verifier`'s 3 Secrets Officer
   assignments and the kit.
3. Remove the bucket `t019` in `t038-garage`.
4. Stop the forwarder and the keep-awake.
5. Remove `t038-garage` and the worktree `D:\t019\main` (`git worktree
   remove`).
**Flaky console tests:** under a full `vitest run` here one jsdom test fails
per run, a different one each time (`platformbackup`, `costs`); each passes
alone. Not yet an issue.
Each task's notes for later tasks are in `tasks.md`.

- **Live checks of spec 038:** `specs/038-platform-backup/testdata/`.
  `t007-live.py`, `t008-live.py`, `t010-live.py`, `t012-live.py`, `t013-live.py`, `t014-source.py`, `t015-live.py` and `t016-live.py` run `serendipd` on a copy of the dev store, so stop the dev
  one first (ask the user). `t018-live.py` makes its own install on a throwaway cluster and needs
  `serendip-t018` stopped (memory); `t018-k3s.py` makes a Google Cloud VM, reached through
  `D:\t018\tunnel.sh`. T018's work folder is `D:\t018` (test secrets in `facts.json`, the kits). `t012-live.py` also needs the three builds in
  `D:\t012\live` (made with `go build -overlay`, see its docstring). Its S3 store is the container `t038-garage` (throwaway keys in
  `D:\t038\garage`, reached by pods and this machine at `192.168.56.1:3900`).
  Remove it when the spec closes. `t013-live.py` restores T012's format-1
  backup `01a296d3-02be…` into `D:\t013` on cluster `serendip-t038p`; its
  `unmark` stage gives the vault's mark back to the kit's install first.
- Destructive checks use a throwaway cluster; T001's script is
  `t001-1-comeback.py`. It needs the memory of `serendip-t018`, so that one is
  stopped meanwhile (ask first).

Bug #572 is merged (PR #575). Bug #573 stays open.

The dev build and the L480 don't have T019's fix to cost insights (RP-152),
which has unit tests only. The cloud bed's scripts are in `D:\t017`
(`deploy.sh`, `tunnels` from `D:\t015\vm`, `bed.sh`, `join-all.sh`,
`live.sh`; gcloud needs `D:\t032\env.sh`: IPv4 only).

- The dev `serendipd` runs spec 038's T010 build (restarted 2026-12-22 09:50 after T018's kind runs, PID 44060), and its store
  is at migration 0016 (a copy from before is in
  `~\.serendip-t018\before-0016`). If `scripts/dev-up.ps1` fails right after the kind container
  started, run it again: it stops if the API server doesn't answer yet.
  Its startup sweep removed
  the leftover assignment `01a26fe3…` (Approval `01a28c0e…`). The live
  check (Project t549, cascade) is in `D:\t549`. The CLI in
  `~\.serendip-t018\bin` is old; T012's, signed in, is
  `D:\t012\serendip3.exe`.
- `serendip-t018` is its spec-029 state, plus spec 036's OpenBao
  (Kubernetes auth, TLS) and the `secretfiles` package (refresh 2m).
  The workload audit is off. No spec 036 bed is left. The newest CLI is
  `D:\t036\t009\serendip-new.exe` (spec 036's).
- **Epic bodies** are edited through a checked file on D:, never a pipe
  into `gh issue edit` (epic #382 was blanked for 2 minutes on
  2026-12-13 and restored from GraphQL `userContentEdits`).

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
DHCP reservations) froze twice (Hyper-V underneath). The L480's build
has T028's F7–F11 fixes; its cluster-init drop-in stays 0600 until `sudo chmod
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
- **L480 state (2026-12-22):** runs `spec-038`'s build (`9451b0e`, sha256
  `44121e16…`; agent `50fc7493…` from spec 032), alone on a one-member etcd.
  Its store is at schema 17. The spec-032 build and store from before are in
  `~/old-serendip-2026-12-22-t019/`, and older ones in
  `~/old-serendip-2026-12-20-t018/`. T019's test vault, policy (off) and kit
  are in place until T020 (`~/t019`). T018's bed is gone.
  OpenBao serves TLS; the workload audit is off;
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

**Bug #549:** merged 2026-12-19 (PR #551, `5bf90d7`); RP-235, RP-236.
The L480 has the startup sweep since T018.

**Planned order** (the user, 2026-11-24/28): 031 small-3
(#72), 036 Workload identity (#382), 032 Storage (#73), **038 Serendip's own
backup** (#576), 033 Setup wizard (#74), 034 HTTPS (#75), 035 Hardening and console gaps (#76).
Spec 036 runs after 031 but keeps the next free number, so the other
epics keep theirs.

**Fixes outside a spec, merged 2026-12-06:** PR #481 (Serendip's logo on
ThunderID's sign-in page; the L480 gets it once it runs a build from
`main`) and PR #482 (stale status text, the CodeRabbit hook's path; the
CodeRabbit CLI is signed out: the user can run `wsl` then `coderabbit
auth login`).

## Done specs (one line each; detail in `specs/NNN-*/verification.md`)

- **032 Storage for apps** (#73): PR #574 merged 2026-12-20 by `serendipinfra`
  (`868a210`, merge commit). Criteria 1–21 PASS (kind, the L480, Google Cloud). ADR 0031 (restic in our own Jobs); RP-237
  to RP-270. Longhorn missed its idle marks and stays as an optional package,
  off by default (the user's decision, RP-241).
- **036 Workload identity** (#382): PR #550 merged 2026-12-14 by
  `serendipinfra` (`8aa3ef4`, merge commit). Criteria 1–16 PASS (kind,
  the L480 for 4 and 12–16, K3s + Cilium in a container for T012).
  ADR 0030; RP-199 to RP-234. Beyond the plan: an access log per Secret,
  every OpenBao caller audited when on, the file refresh bound is the
  interval plus ~90 s (T016). The L480 runs its build.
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
