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

Last updated: 2026-12-06 (spec 030: M1–M7 done, T001–T024 done; next
T025 on the L480, then T026 and T027; task issues #477–#479 open)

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
- **Done: T012** `3edfecd` (#464, closed; epic ticked):
  `CostCollector.Retention`, the daily pass in `Tick`
  (`core/reconcile/costretention.go`), `MonthsBefore`, and the test-only
  `SERENDIP_COST_ROLLUP_AFTER`. On kind, the 00:30Z pass on 12-06 rolled
  2026-12-05 up, and the day matches its hours (`verification.md`).
- **Done: T013** `96d3f4d` (#465, closed; epic ticked): delivery
  records opened in the transaction of each person's Deployment write
  (`writeDeployment`, `store.TxUpdater`/`UpdateIn`); the template create
  opens one per Deployment; an undeploy, direct or by cascade,
  supersedes in the sqlite store's `Delete`. RP-155 (**T019 must check
  it**). A `bug` issue tracks `TestMaskClassesLinear`'s flake under a
  full parallel run.
- **Done: T014** `46e4a9c` + fixes `0f1232d`, `9a0db23`, `1d3d4b8`
  (#466, closed): the `DeliveryTracker` and the provider's `rollout.go`.
  Criterion 23 passes on kind (`verification.md`). The kind check found
  that right after a write the platform still shows the previous
  rollout, giving a false failure, an early Ready, and a never-run
  release offered for rollback. The provider now reads a failure only
  once the platform's chain has caught up, and confirms a Ready by the
  workload's rollout (`RolloutPending`); RP-159. Comparing pod times was
  dropped: the kind node's clock ran 13 s ahead of the host's.
- **Done: T015** `2b9e401` (#467, closed): `BuildStatus.committedAt`,
  a deploy's build found by image. On kind a live build of `t014-pub`
  recorded it and its deploy's record got the build and the time;
  RP-157.
- **T016** `6516713` (#468): the audit-log backfill ran at the
  restart (15 deploys, 11 ms) and the rebuilt deploys have no ready
  time. On a copy of the L480's store: 7 ms, 596 audit rows, 6 deploys
  (`~/l480-store/l480-store.db` on the desktop). RP-158. Finished with
  T019 (below).
- **Done: T017** (#469): the M3 and M4 review. contract-guardian PASS,
  no must-fix from go-reviewer, and its cheap findings are fixed (the
  sampler skips an unreadable object, `Advance` won't put a later
  outcome on a superseded record, and the collector logs more). Notes
  in `tasks.md`.
- **Done: T018** `fdc3263` + kind fix (#470, closed; epic ticked):
  `core/cost/analysis.Analyze` (a subpackage: `core/store` imports
  `core/cost`), `GET /v1/costs` (decided at `scope` by `targetCostScope`)
  and `GET /v1/costs/nodes`; catalogue `cost_analysis`/`cost_nodes`
  pulled forward; RP-160. Criterion 17 passes on kind, and criterion 9
  holds through the query (`verification.md`). Kind keys: `t014-reader`
  is Reader at `/`, `t014-contrib` Contributor on t014-builds and t029.
- **Done: T019** (#471): `GET /v1/deliveries` and `GET
  /v1/insights/delivery` (`api/delivery_handler.go`), decided at the
  Application or Project (`targetDeliveryScope`, action
  `serendip/deliveries/read`); `delivery.Affects` and
  `resource.Pipeline.Last` in core; catalogue `delivery_insights` /
  `delivery_records` pulled forward; RP-155 checked, RP-161 logged.
  Notes in `tasks.md`.
- **Done: T016** (#468, closed): "not counted" passed on kind through
  T019's routes (`verification.md`); rebuilt records' outcome now reads
  `unknown`, checked on kind after the 09:32 restart (`serendipd` on
  kind runs the T020 build).
- **Done: T020** (#472): the CLI groups `serendip cost expense …` and
  `serendip budget …` (plan decision 20); "an" before a vowel in every
  kind's summaries; `cmd/serendip/insights_test.go`. Criterion 31's
  CLI and MCP part passes on kind as admin (`verification.md`). The test
  CLI is now `~/.serendip-t018/bin/serendip.exe` (the old scratchpad
  copy was gone); `cli-login.mjs`, `t023-api.sh` and `t023-mcp.py` point
  at it.
- **Done: T021** (#473): the M5 review. contract-guardian PASS;
  go-reviewer found no must-fix, and its findings are fixed:
  - scope leaks in the cost groups and the delivery records, and in
    their 400s;
  - bounded reads (`DeliveryQuery.Limit`, `ResourcesExisting`);
  - a shared `dayPeriod` and `failQuery`.

  RP-161 amended, RP-162 added. Notes in `tasks.md`.
- **Done: T022** `bf05cc6`, fixes `a75d3a7` and `2439268`, write-up
  `9d67317` (#474, closed; epic ticked): the budget evaluator on the
  collector's hook, which now gets the sample's time. Criteria 19 and 32
  pass on kind: one `serendip.budget.v1` send at the 07:00Z crossing,
  none at 08:00Z, recorded as sent on the budget (`verification.md`).
- **Code review over T022–T024** (`c8b382d..a75d3a7`): 9 findings, all
  fixed with tests that fail without them (`2439268` core, `7abe98b`
  console). contract-guardian PASS.
- **Done: T023 and T024** (#475, #476, closed; epic ticked; write-up
  `594bdcc`): the Costs page, a Project's Costs and Insights tabs, the
  Application's cost and Insights cards, `DailyBars`/`BudgetMeter`, the
  JS budget at 176 KiB (RP-164; now 162.8). Checked by eye on kind from
  screenshots (`~/.serendip-t018/t030/t023/shots.mjs`, `links.mjs`):
  the first pass found 8 problems, all fixed (`fadddae`, `a286fda`,
  `ce3bd94`) and seen again. A platform Incident is neither shown to
  nor counted for a reader without access (`t014-contrib`).
- **Next: T025 on the L480. Method proposed 2026-12-06, waiting for the
  user's OK** (the L480 is up; SSH works; it runs the spec-029 build,
  39 pods, 26% CPU and 53% memory requested, limits 114%):
  1. **Back up** `~/.serendip/serendipd.db` and `bin/serendipd` to
     `~/old-serendip-2026-12-06/` (no root needed).
  2. **Idle memory and CPU against `main`:** spec 029's method
     (`profiles/edge-1/bench/results/2026-12-04-spec029-ai/idle-and-rss-scripts.sh`,
     `~/t029/idle.sh` and `env.sh` on the node). The user stops the
     service (`sudo systemctl stop serendipd`). `main` (`4c40516`) and
     spec-030 each run by hand on **their own copy** of the store (the
     spec-030 migration and backfill must not touch `main`'s): 10 min
     idle, then RSS every 15 s for 5 min, plus CPU from `/proc/PID/stat`.
     Collection runs in spec-030, so its cost is in the figure.
  3. **One sample with 50 Deployments:** 50 real ones would be about
     50 more pods on a node with limits at 114%. So a small tool,
     `cmd/bench-cost` (`sample` mode), runs the **real** sampler against
     the L480's cluster (the real read: 39 pods), adds synthetic holders
     to make 50 Deployments over 2 nodes (seeded), and ticks a real
     `CostCollector` into a store copy. It is the only work in its
     process, so `getrusage` gives the sample's CPU, beside wall time.
     12 ticks, median and max.
  4. **Store size on a simulated year:** `bench-cost year` writes
     through the real store functions into a fresh store: 13 months of
     hourly samples (`ApplySample`, 50 Deployments on 2 nodes, used
     filled with `SetUsed`), `Rollup` after 35 days, `Purge` past 13
     months, and delivery records at 20 deploys a day (`OpenIn`,
     `Advance`). Report the file size, the live pages and per-table
     row counts against the plan's 11.5 MB estimate (target < 25 MB).
  5. **Query medians:** a spec-030 `serendipd` on a copy of the
     simulated-year store (its own port, no cluster), 21 calls each
     to a Project's 30-day `GET /v1/costs` and an Application's 90-day
     `GET /v1/insights/delivery`; median against 200 ms. The generator
     also writes the Project, Application, Environment, Component and
     Deployment resources the rows name.
  6. **Install spec-030 as the service** (the user copies the binary
     and restarts it), then re-run criteria 9, 11, 15, 17 and 23 live.
  Results go to `profiles/edge-1/bench/results/2026-12-06-spec030-cost/`
  (summary.md, result.json, scripts). `cmd/bench-cost` is new code
  outside the tasks.md file list: its own small package with a test,
  like `cmd/bench-edge1`.
- **T026 started early, then paused on purpose:** uncommitted edits in
  `operations.md` (a "Cost and delivery insights" section),
  `resource-model.md`, `authorization.md` (the read routes),
  `build-vs-adopt.md` and ADR 0028 (Accepted). Keep them uncommitted
  until T025's measurements are in, then finish T026 with docs-keeper.
- **Kind state for spec 030:** the T022 test data is deleted (budget,
  channel, expense; the receiver stopped). The currency stays EUR, so
  the kind cost screens are units only again. `t030c` is deleted
  (cascade, Approval `01a24a88-aa4b-71de-ac5a-e71fb1df083d`; its pods
  went within a minute), and the deploy deadline is back to its default
  of 15 minutes.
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

**Fix outside a spec:** PR #481 (merged 2026-12-06, `1451a3a`) puts
Serendip's logo on ThunderID's sign-in page. Applied on kind; the L480
gets it from `serendip-identity-redirects` once it runs a build from
`main` (`docs/architecture/identity.md`). `spec-030` picks it up when
it's merged with `main`.
PR #482 (merged 2026-12-06, `4c40516`): stale status text (README,
PRD, GETTING-STARTED, the architecture index) and the CodeRabbit
post-commit hook's path. The hook never produced a review: it gave WSL
a `D:/` path since it was set up, and the CLI is signed out (the user
can run `wsl` then `coderabbit auth login`). `spec-030` still has the
old hook until it merges `main`.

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
