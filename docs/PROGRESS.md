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

Last updated: 2026-12-05 (spec 030: M1, M2 done, T009–T011 and T013
done, T012, T014, T015 and T016 code done; task issues #464 and #466–#479 open)

## Current phase

**Spec 030: Cost and delivery insights (epic #71, milestone "v1 GA").**
Branch `spec-030`, from `main` `6c7d8ea`.
- **spec.md Draft 2.2: approved by the user** on 2026-12-05, after
  three review rounds. It covers:
  - expenses (asset, one-off, recurring, bill);
  - request-based reconciliation with reconciled shares;
  - durable 5-minute sampling;
  - DORA-aligned insights with two failure measures;
  - Serendip Cloud deferred, not ruled out (also in the PRD).
- **plan.md: approved 2026-12-05,** with the user's corrections:
  - reconciled shares per interval;
  - one atomic transaction per sample, applying only the unapplied
    part;
  - the currency is fixed once used;
  - node links are effective-dated;
  - estimated electricity stops after a node's last sighting;
  - effective requests (overhead, sidecars, pod-level resources);
  - a pod `Failure` field (current-release pods only);
  - console budget 160 → 176 KiB (RP and spec 016 note in T023).

  spec.md gained the plan-review amendment (criteria 34–36). The epic
  #72 comment is posted.
- **tasks.md: approved 2026-12-05** (T001–T027, M1–M8).
- **Done: M1 (pure core), T001–T005,** all pushed to `spec-030`. The
  notes are in `tasks.md`.
  - T001 `12e65dd` (#453) and T002 `7e5d1a8` (#454): `core/cost`
    expenses, electricity, reconciliation and allocation.
  - T003 `2c1c79e` (#455): forecast, data quality, `Label`.
  - T004 `ab34488` (#456): `core/delivery`. spec.md item 10's
    rollout-failure wording was aligned with criterion 26 (a deploy
    only late to Ready isn't a rollout failure).
  - T005 `ce8ba11` (#457): go-reviewer's fixes, and ADR 0028 drafted
    as Proposed (accepted in M8). T006 gained "amounts are never
    negative".
- **GitHub:**
  - The task issues are #453 (T001) to #479 (T027), in order,
    sub-issues of #71. The map is `state.json` in
    `C:\Users\malit\AppData\Local\Temp\claude\s\876260874388\scratchpad\`.
  - A paced script closed #453–#456 with commit comments and rewrote
    epic #71 (IN PROGRESS, with the checklist). It's `followup.py` in
    `C:\Users\malit\AppData\Local\Temp\claude\s\498379921540\scratchpad\`.
  - A second pass of the same script closes #457 and ticks T005.
  - From T006 on, per task: commit with `Closes #N`, push, then close
    the issue and tick the epic (about one write a minute).
- **Done: T006** `dff24bc` (#458, closed; epic ticked): the three kinds
  in `core/resource`, which now imports the pure `core/cost`. Node
  links in effect are history (RP-149). Amounts are JSON numbers
  rounded to millionths, and dates are `YYYY-MM-DD`.
- **Done: T007** `399080b` (#459, closed; epic ticked): migration 0013,
  `store.CostStore` / `sqlite.Costs` (`ApplySample`, `Rows`,
  `NodeRows`, `Nodes`, `Rollup`, `Purge`) and `store.DeliveryStore` /
  `sqlite.Deliveries` (`OpenIn`, `SupersedeIn` in the caller's `Tx`,
  set-once `Advance`, `Of`, `List`, `Purge`). RP-150 logged. The
  Deployment store has no `UpdateIn` yet: T013 needs one to open a
  record in the same transaction as a `PUT`.
- **Done: T008** `a517542` (#460, closed; epic ticked):
  `/v1/insights/settings` (singleton), `/v1/expenses` (Owner at `/`
  only: Contributor's NotActions), `/v1/budgets`. One `insightsWrites`
  lock (`lockedStore`) holds the currency lock (409) and the
  overlapping-bill check (409). The first currency can be set with
  expenses present (RP-151). Catalogue entries pulled forward for
  parity (`serendip expenses|budgets …`, `serendip cost settings
  get|set`); T020 may regroup them.
- **Done: T009** `ab394b4` (#461, closed; epic ticked):
  `reconcile.ResourceSampler` and `openchoreo.Sampler` (pods and claims
  to Deployments by the `openchoreo.dev/component` and `…/environment`
  labels; `effectiveRequest`). Checked on the L480 (6 of 6 Deployments)
  and on kind (10 of 10; 5 orphaned spec-014 pods unattributed, as
  they should be). RP-152 logged.
- **Done: T010** `c8ab55b`, kind check `049e8cc` (#462, closed; epic
  ticked): `reconcile.CostCollector`, `store.CostNoNode` for claims with
  no node, and a fixed platform-namespace list in `wiring.go` (RP-153,
  plan decision 7 amended). On kind, criteria 9, 11, 14, 15 and 7 pass
  (`verification.md`); 14's Approvals step wasn't exercised.
- **Done: T011** `bd5bfba` + `2f14742` (#463, closed; epic ticked):
  `reconcile.UsageReader` and `CostUse` (a read 2 minutes after an hour
  closes, one retry an hour later for a failure, not Ready, or a partial
  answer), `CostStore.SetUsed` with the exact `cost.Split`, and the
  openchoreo provider's two grouped PromQL queries. Both reviews' findings
  were fixed. On kind, criterion 12 passes (`verification.md`). The "use
  above request" mark is query-time, carried to T018. RP-154.
- `t030b` is deleted (cascade, 2026-12-05; its pod went in a minute).
- **T012 code done** `3edfecd` (Refs #464; the issue stays open until
  the kind check): `CostCollector.Retention`, the daily pass in `Tick`
  (`core/reconcile/costretention.go`), `MonthsBefore`, and the test-only
  `SERENDIP_COST_ROLLUP_AFTER`. Both reviews' findings are fixed. The
  "Done as" notes in `tasks.md` aren't written yet.
- **Done: T013** `96d3f4d` (#465, closed; epic ticked): delivery
  records opened in the transaction of each person's Deployment write
  (`writeDeployment`, `store.TxUpdater`/`UpdateIn`); the template create
  opens one per Deployment; an undeploy, direct or by cascade,
  supersedes in the sqlite store's `Delete`. RP-155 (**T019 must check
  it**). A `bug` issue tracks `TestMaskClassesLinear`'s flake under a
  full parallel run.
- **T014 code done** `46e4a9c` (Refs #466; the spike is `6d27858`):
  `core/reconcile/deliverytrack.go` (`DeliveryTracker`, wired in
  `serendipd`) and the provider's `rollout.go` (the newest ReplicaSet's
  pods, cached 30 s). Both reviews' findings are fixed; RP-156.
- **T015 code done** `2b9e401` (Refs #467): the build's commit time
  (`BuildStatus.committedAt`). A deploy's build is found by image (plan
  decision 15, amended). Both reviews' findings are fixed; RP-157. Its
  kind check: one live build records `committedAt`, its deploy's record
  gets the build and the time (criterion 25), and the builds package
  re-applies once. It goes with T014's on the same `serendipd` rebuild.
- **T016 code done** `6516713` (Refs #468): a one-time backfill of
  earlier deploys from the audit log at `serendipd` startup (13 ms on a
  copy of the kind store). Both reviews are done; RP-158. Still to do:
  - criterion 30 on kind: it runs at the next `serendipd` restart, and
    the rebuilt deploys show with no ready time and aren't counted
    (the metrics part needs T018/T019's routes);
  - its time on a copy of the L480's store.
- **Next: T014's kind check (criterion 23)**, after T012's check. It
  needs `serendipd` rebuilt (the running one is T012's build), a short
  deploy deadline in the insights settings, and these cases:
  - a good image → ready;
  - a bad image → failed before the deadline;
  - a slow start → timedOut, then lateReady;
  - replaced while progressing → superseded;
  - failed, then replaced → stays failed, with supersededAt.

  Also confirm that the ReplicaSets carry the component and environment
  labels the provider selects by. On PASS: the "Done as" note says so,
  `verification.md`, `Closes #466`. Then T015. Any `serendipd` restart
  before 06:10 local on 12-06 must keep `SERENDIP_COST_ROLLUP_AFTER=30m`.
- **T012's kind check, overnight:**
  - The dev store has only 2026-12-05's hours, and Rollup only takes
    whole days before the cutoff's day. So `serendipd` runs T012's
    build with `SERENDIP_COST_ROLLUP_AFTER=30m`, and the 00:30Z pass on
    12-06 rolls up 12-05.
  - A background job snapshots 12-05's hours at 00:26Z and compares
    them with the daily rows at 00:36Z. The result goes to
    `C:/Users/malit/t012-check/result.txt` (script `rollupcheck.py`
    there). The store's backup from before is
    `~/.serendip-t018/t023-before-t012.db`.
  - On PASS: write T012's "Done as" and `verification.md`, commit with
    `Closes #464`, close the issue, tick the epic, and restart
    `serendipd` without the setting (on the newest build).
  - If the job was reaped, or the machine slept: the snapshot is
    missing. Rerun the check the next night (`rollupcheck.py snapshot`
    before 00:30Z, `compare` after).
- **Drive D: went RAW on 2026-12-05** (fsync and in-page I/O errors),
  and came back after a restart. `git fsck` was clean, and the
  uncommitted work was redone from a copy on C:. If it happens again,
  stop writing to D: at once and copy work to C:. Consider checking the
  drive's health.

**Planned order after 030** (the user, 2026-11-24/28): 031 small-3
(#72), 036 Workload identity (#382), 032 Longhorn (#73), 033 Setup
wizard (#74), 034 HTTPS (#75), 035 Hardening and console gaps (#76).
Spec 036 runs after 031 but keeps the next free number, so the other
epics keep theirs.

## Done specs (one line each; detail in `specs/NNN-*/verification.md`)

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
  30080:localhost:30080 serendip@192.168.1.22`, then http://localhost:8088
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
