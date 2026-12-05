# Plan 030: Cost and delivery insights

Status: Draft 1, 2026-12-05. Waiting for the user's review. tasks.md is
written after this plan is approved, and nothing is built before that.

Spec: `spec.md` Draft 2.2. Decisions below are numbered; tasks will cite
them.

## What exists today (checked in the code, 2026-12-05)

- **The store:** SQLite through `core/store` (ADR 0003).
  - Resources live in one `resources` table, plus `edges`, `audit_log`,
    `principals` and `sequences`.
  - Migrations are `core/store/sqlite/migrations/NNNN_*.sql`; the last
    is 0012.
  - Kind-specific tables already exist for things that aren't resources
    (`sequences`, 0011), so cost rows and delivery records follow that
    precedent.
- **Singletons at `/`:** `AIConnection` and `AISettings` (spec 029,
  `api/ai_handler.go`): a stored resource with defaults when absent.
  `InsightsSettings` copies that pattern.
- **Deployments:**
  - `DeploymentReconciler` (`core/reconcile/deployment.go`) calls
    `DeploymentProvider.Deploy` and gets a `DeploymentObservation`
    (`Ready`, `Reason`, `Message`, `Release`).
  - Reasons: `Deployed`, `Progressing`, `DeployFailed` (from the
    platform's `failureReasons`), `WaitingForComponent`, and so on.
  - Status keeps `release` and `history` (at most 10), and no times per
    deploy.
  - Converging Deployments are requeued (about 2, 6, 14, 22, 30 s), then
    resync every 30 s.
  - **A pod that can't pull its image, or crash-loops, today reads as
    `Progressing`,** not `DeployFailed` (open question 1).
- **Builds:** the checkout step writes `git rev-parse HEAD` to
  `/tmp/commit`, which is read back as `status.commit`
  (`providers/build/openchoreo/workflow.go`, `builds.go`). There's no
  commit time.
- **Kubernetes access:** `providers/kubernetes` is Serendip's own
  standard-library REST client (`Get`, `List`, `GetRaw`), not client-go.
  - The application provider maps platform objects to Serendip
    resources by its labels (`serendipLabels`).
  - Observability scopes queries by the platform's project, component
    and environment UIDs.
- **Metrics:** `ObservabilityProvider.Metrics(target, query)` reads one
  Deployment's CPU and memory history. `EvaluateCondition` exists for
  alerts.
- **Notifications:** `core/reconcile/delivery.go`'s `DeliveryLoop`
  delivers Alerts and Incidents to channels (spec 024/028), and it's
  keyed by resource.
- **Authorization:**
  - routes are declared in `api/authz.go`'s `routeTable()`;
  - generic CRUD comes from `ResourceHandler`;
  - nested kinds use `nestedPaths`;
  - Reader is `*/read`.
- **The console:** a 160 KiB gzipped JS budget over **all** chunks
  (`ui/scripts/check-size.mjs`). Spec 029 left 153.2 KiB, so **6.8 KiB
  are free** (decision 14).

## Decisions

### Data and storage

1. **Two kinds of storage, by who writes them.**
   - **Resources** (audited, RBAC'd, generic CRUD) are for what people
     write:
     - `InsightsSettings` (a singleton at `/`);
     - `Expense` (platform-wide, no owner);
     - `Budget` (owned by a Project, or with no owner at `/`).
   - **Plain tables** (migration 0013, written only by `serendipd`, read
     through their own routes, not audited per row, like `audit_log`
     itself) are for what Serendip measures:
     - `cost_hour` and `cost_hour_node`: hourly rows and their
       per-node checkpoint;
     - `cost_day` and `cost_day_node`: daily rollups;
     - `cost_holder`: attribution snapshots;
     - `delivery`: delivery records;
     - `cost_sample_last`: one row, the last sample (decision 8).

     Reasons: they're high-volume, never edited by a person, and a
     resource row each would cost an audit row each.
2. **Units are integers.**
   - CPU is in **millicore-seconds**, memory and storage in
     **byte-seconds** (int64: 64 GiB × 3600 s is 2.5e14, far below the
     limit).
   - Money is in **micro-units** (int64), computed at query time and
     never stored.
   - Floats only appear when rendering.
3. **Attribution by snapshot, not by copy (keeps rows small).**
   - Each hourly row stores only the `deployment_id` (or a line:
     `platform`, `unattributed`, `idle`, `nonallocatable`).
   - **`cost_holder`** stores, per Deployment, a row valid from an hour:
     the Component, Application, Environment and Project IDs and their
     names. A new row is added only when one of them changes (a rename, a
     move).
   - A query joins each hour to the snapshot valid then. Current
     metadata never rewrites the past (spec In 2).
4. **Hourly row shape** (`cost_hour`, `WITHOUT ROWID`):
   - **Key:** primary key `(hour, node_uid, holder)`.
   - **Requests:** `cpu_req`, `mem_req`.
   - **Reconciled shares:** `cpu_rec`, `mem_rec`, equal to the requests
     unless the hour is overcommitted.
   - **Storage:** `sto_claim`.
   - **Use:** `cpu_used`, `mem_used`, nullable.
5. **The checkpoint row** (`cost_hour_node`), primary key
   `(hour, node_uid)`:
   - `node_name`;
   - `capacity_cpu`, `capacity_mem`, `alloc_cpu`, `alloc_mem`
     (time-weighted);
   - `covered_s`;
   - `applied_to` (the end of the last applied interval);
   - `overcommit_cpu`, `overcommit_mem`;
   - `closed`.
6. **Size estimate** (criterion 33: under 25 MB). This assumes 50
   Deployments on 2 nodes, about 56 holders an hour, and IDs as 36-char
   text:

   | Table | Rows | ~bytes/row with index | Size |
   |---|---|---|---|
   | `cost_hour` (35 days) | 56 × 24 × 35 = 47 k | 110 | 5.2 MB |
   | `cost_hour_node` | 2 × 840 = 1.7 k | 120 | 0.2 MB |
   | `cost_day` (13 months) | 56 × 395 = 22 k | 110 | 2.4 MB |
   | `cost_holder` | ~200 | 400 | 0.1 MB |
   | `delivery` (13 months; 20 deploys a day) | 7.9 k | 450 | 3.6 MB |
   | **Total** | | | **~11.5 MB** |

   Half the budget leaves room for busier installs. T-M7 measures it on a
   simulated year. If over, the first lever is storing IDs as 16-byte
   blobs, not text.

### Collection

7. **The sampler interface in core, implemented by the application
   provider** (constitution 1–2, no product names in core).

   ```go
   // core/reconcile/costs.go
   type ResourceSampler interface {
       Sample(ctx context.Context) (ClusterSample, error)
   }
   type ClusterSample struct {
       At     time.Time
       Nodes  []NodeSample
       Claims []ClaimSample
   }
   type NodeSample struct {
       Name, UID             string
       Capacity, Allocatable Quantities // CPU millicores, memory bytes
       Holders               []HolderSample
   }
   type HolderSample struct {
       Holder   string // a Deployment ID, or "platform", "unattributed"
       Requests Quantities
   }
   type ClaimSample struct {
       UID, NodeUID, Holder string
       Bytes                int64
   }
   ```

   - **Implemented in `providers/application/openchoreo/sampler.go`,**
     because it knows how pods map to Serendip Deployments (the
     platform's component and environment labels → Serendip's
     Deployment, as observability scoping already does).
   - **The reads:** it lists `nodes` and all `pods` once (two `List`
     calls) and `persistentvolumeclaims` and `persistentvolumes` once.
   - **Pods counted:** only phases `Pending` (scheduled) and `Running`,
     with init-container requests per Kubernetes' effective-request
     rule.
   - **Platform namespaces:** Serendip's own namespaces, `kube-system`,
     and the namespaces of installed packages (read from the
     ProviderInstances). The provider is handed the list, and doesn't
     guess it.
   - **A claim's holder** comes from the claim's own namespace and labels
     (spec: counted once, by owner), never from mounts. A Serendip
     `Volume` resource (spec 007) that names its claim wins when present.
8. **The collector,** `core/reconcile/costcollector.go`, is one goroutine
   beside the engine (like the alert evaluator and the delivery loop;
   `core/reconcile/CLAUDE.md` allows ops loops).
   - **Every 5 minutes** (aligned to :00, :05 and so on, UTC) it calls
     `Sample`. Then it applies the interval from the previous sample to
     this one, valued at the **previous** sample's amounts and split at
     hour edges, through one `store.Atomic` transaction. That
     transaction holds:
     - an upsert-add into `cost_hour`;
     - the checkpoint update in `cost_hour_node`;
     - a guard: an interval starting before `applied_to` is skipped.
   - **The previous sample is kept in memory, and it's also the last
     sample stored**, as one small JSON row in `cost_sample_last`. So
     after a restart, a sample newer than 10 minutes ago is reused as the
     interval's start, and the downtime is uncovered:
     - a restart within one interval loses nothing;
     - a longer one loses only its own length.

     Spec criterion 15's arithmetic follows from this. The stored sample
     is about 5 KB for 50 Deployments.
   - **Closing an hour:**
     - mark it `closed`;
     - compute the **reconciled shares**: if Σ requests > allocatable,
       scale each share by allocatable ÷ Σ requests, and record the
       overcommitment;
     - write `idle` and `nonallocatable` rows.

     This happens in one transaction once the first interval past the
     hour's end is applied, or, for a node that disappeared, 10 minutes
     after the hour.
   - **Use:** after an hour closes, one batched call (decision 9) fills
     `cpu_used` and `mem_used` for that hour, only when the observability
     package is Ready. A failure leaves them null ("not measured"), with
     no retry storm: it's tried once more at the next close.
   - **Rollup:** daily, at 00:30 UTC, for days older than 35 days:
     `INSERT … SELECT SUM … GROUP BY` into `cost_day`, then delete those
     hours, in one transaction. Idempotent by the day's primary key.
   - **Retention:** daily rows and delivery records older than 13
     months are deleted in the same pass (at most 5 000 rows a pass, like
     the incident purge).
9. **One use query an hour, not one per Deployment:**
   `ObservabilityProvider.UsageByWorkload(ctx, from, to)
   (map[WorkloadKey]Quantities, error)` returns the average CPU and
   memory per (component, environment) over the hour.
   - **Implemented in `providers/observability/openchoreo`** as one
     grouped query to its metrics adapter. If the adapter can't group,
     the fallback is `Metrics` per Deployment, at most 2 at a time, as
     alerts do.
   - It's one new method on an existing interface, and contract-guardian
     reviews it.
10. **Clock:** UTC everywhere, with hours as Unix seconds ÷ 3600. A
    backwards jump of the wall clock is caught by the `applied_to` guard
    (the interval is skipped and logged). A forward jump makes a long
    interval, which is capped at 10 minutes, and the rest is uncovered.

### Money

11. **Pricing is pure functions in `core/cost`** (a new package with no
    I/O, table-driven tests):
    - `Amortize(asset, month)`;
    - `Spread(expense, hour)` for one-off, recurring and bill;
    - `Electricity(nodeUID, hour, settings, expenses)`, applying the
      precedence (node bill → share of unlinked bills by watts → estimate
      → unavailable);
    - `NodeCost(hour)`;
    - `Allocate(nodeCost, weight, reconciledShares)`, which returns the
      lines in micro-units with the remainder on idle;
    - `Forecast(observed, rate, gapHours, remainingHours)`;
    - `DataQuality(...)`.

    **Expense dates are UTC days,** so every price is constant within a
    UTC day, and pricing daily rows equals summing their hours.
12. **The cost query,** `core/cost.Analyze(ctx, reader, scope, period,
    groupBy)`:
    - It reads hourly rows for the last 35 days and daily rows before
      that.
    - Below `/`, it joins `cost_holder` and filters to the scope's
      Deployments **in SQL, before anything is summed.** So a Project
      query never reads another Project's rows, or the platform, idle or
      unattributed lines (spec 5.5 / criterion 17).
    - At `/`, it adds the unobserved-hours and no-running-node lines from
      the expenses.

### Delivery

13. **Delivery records:** opened by the API, advanced by the
    reconciler.
    - **Opening:** every person's write that changes a Deployment's
      release or overrides opens a record in the same transaction as the
      write. That covers create, `PUT`, `…/promote`, and a template's
      create. The record holds:
      - `via` (`write`, `promote`, `template`);
      - `requested_at`;
      - `requested_release`, which may be empty, meaning "the latest";
      - the Deployment's resource version.
    - **Superseding:** the same transaction marks the Deployment's
      previous unsettled record `superseded_at`.
    - **Undeploy:** an open record gets `superseded_at` with
      `cause = undeploy`. It's left out of the rates like any
      intentional supersede.
    - **Classification** is in the reconciler, at the first pass that
      sees the record's release, because "the latest" is resolved only
      then. It's a pure function, `core/delivery.Classify(via, release,
      running, history, envRanBefore)`, returning `initial`,
      `newRelease`, `promotion`, `rollback` or `redeploy`. A rollback is
      a release in `status.history`, or in an earlier record for that
      Deployment.
    - **Outcomes, on reconciler passes (30 s resync, faster while
      converging):**
      - **`readyAt`:** the time the pass first sees Ready on the
        record's release. It's accurate to the pass interval, at most
        about 30 s late (RP-B).
      - **`deadlineAt`:** set to `requested_at + deadline` exactly, on
        the first pass after the deadline.
      - **`failedAt`:** the first pass that sees a failure (decision
        14).
      - **`rolledBackBy`:** set on the earlier record when a `rollback`
        record runs Ready.
    - **No new goroutine:** the reconciler already passes by.
14. **Seeing a failed rollout.** `DeploymentObservation` gains
    `Failure string`, a pod-level reason from a short list. The
    provider fills it **only when not Ready**, from the pods it already
    reads for the runtime view:
    - `ImagePullBackOff` or `ErrImagePull`;
    - `CrashLoopBackOff`;
    - `Unschedulable`;
    - `CreateContainerConfigError`;
    - `OOMKilled` (the last exit).

    The platform's `DeployFailed` counts too. The observation's Ready and
    Reason don't change, so nothing else behaves differently.
15. **Commit time.**
    - The build's checkout step also writes
      `git show -s --format=%cI HEAD` to `/tmp/committed`. The workflow
      gains a second output parameter, and `BuildStatus` gains
      `committedAt`, parsed and normalized to UTC.
    - This changes the builds package's workflow template, so its
      fingerprint changes, and the next resync re-applies it once (RP-C).
    - A release carries its build's ID (the component reconciler already
      knows which build made the image), so a delivery record finds the
      commit and its time.
16. **Backfill from the audit log** (spec In 8). This is a one-time
    pass at startup, marked done in `migration_notes`.
    - It reads Deployment create and update rows and writes `delivery`
      rows with `source = 'audit'`, kind, and `requested_at` only.
    - It reads by `(kind, resource_id, at)` through the existing index.
    - Its cost is measured on the L480's store.
17. **The DORA-aligned computation** is pure functions in
    `core/delivery`, over a slice of records plus the Incidents the
    reader may read:
    - deployment days and the per-Component counts;
    - lead time (nearest-rank median and P90);
    - the rollout failure rate;
    - the change fail rate (with unresolved deploys);
    - deployment recovery;
    - Incident resolution;
    - the limitation list.

    Table-driven tests include criterion 26's eight-deploy case.

### API, permissions and clients

18. **Routes.** Each gets its rule in `routeTable()`.

    | Route | Action | Scope |
    |---|---|---|
    | `GET/PUT /v1/insights/settings` | `serendip/insightssettings/read`, `/write` | `/` |
    | `/v1/expenses` (generic CRUD; delete through an Approval) | `serendip/expenses/*` | `/` |
    | `GET /v1/costs?scope=…&from=…&to=…&groupBy=…` | `serendip/costs/read` | the scope |
    | `GET /v1/costs/nodes` | `serendip/costs/read` | `/` |
    | `/v1/budgets` (generic CRUD, owned by a Project or none) | `serendip/budgets/*` | its owner |
    | `GET /v1/deliveries?application=…&environment=…&from=…&to=…` | `serendip/deliveries/read` | the Application |
    | `GET /v1/insights/delivery?application=…` or `?project=…`, `&environment=…` | `serendip/deliveries/read` | the Application or Project |

    - **The roles:**
      - Reader's `*/read` covers every read.
      - Contributor covers budgets on its scope.
      - Expense and settings writes are checked at `/`, so only an Owner
        at `/` (or a custom role granting them there) can write them.
    - **No new built-in roles** (spec In 11).
    - **A `?project=` insights answer** has one entry per readable
      Application, and no total.
19. **Handlers stay thin** (api/CLAUDE.md): decode → `core/cost` or
    `core/delivery` → encode. Every answer carries:
    - `labels`: measured, entered, estimated, unavailable, per figure;
    - `coverage`: hours observed and priced;
    - `policy`: the weight, named as an allocation policy;
    - `storageNote`;
    - for insights, `limitations`.
20. **CLI and MCP:**
    - **CLI:**
      - `serendip cost show|nodes`;
      - `serendip cost expense list|get|create|update|delete`;
      - `serendip cost settings get|set`;
      - `serendip budget …`;
      - `serendip insights delivery`;
      - `serendip deliveries`.
    - **MCP:** read tools `cost_analysis`, `cost_nodes` (at `/` only),
      `delivery_insights` and `delivery_records`. They go through the
      same API, and the catalog parity test (`api/catalog`) covers them.

### Budgets

21. **The budget evaluator** runs in the collector's goroutine after
    each hour closes (no new loop).
    - For each budget, it runs `Analyze` for its scope and the month,
      then `DataQuality` and `Forecast`.
    - It writes `status`: `spend`, `forecast` with its parts, `quality`,
      and `notified` (the threshold and month pairs already sent). It
      writes only when they change (the reconciler idempotence rule).
    - A crossing is enqueued on the existing `DeliveryLoop` with a
      `budget:` key, beside `incident:`, so channels, retries and the
      delivery record are reused.
    - A notification is recorded on the budget's `status.deliveries`,
      like an Incident's.

### Console

22. **Console:**
    - **Screens:**
      - `Costs.tsx` at `/costs`: lines, nodes, expenses, settings,
        platform budgets;
      - a Project's **Costs** tab;
      - cost cards on Application, Environment and Deployment pages;
      - `Insights.tsx`: the Application card and the Project table.
    - **Charts are plain SVG built from the design tokens,** with no
      chart library: daily bars and a forecast line.
    - **Every figure shows its label, and every screen shows its API
      equivalent.**
    - **The 160 KiB budget can't hold this with 6.8 KiB free.** The
      estimate is 12–16 KiB gz. **Decision for the user (open question
      2):** raise the budget to 176 KiB, with an RP and the 016 plan's
      decision 10 amended, or cut existing screens first. **Recommended:
      raise it.** The console is still React plus our own code, and 176
      KiB is small against any T470 browser.

## Milestones

These are the stages tasks.md will follow. Each ends green and is
pushed.

| # | Milestone | Proves | Depends on |
|---|---|---|---|
| M1 | **Pure core:** `core/cost` (amortization, spreads, electricity precedence, node cost, allocation with reconciled shares, forecast, data quality) and `core/delivery` (classification, every metric). Table-driven tests. | Criteria 1–5, 8, 10–11 (math), 20–22, 24–27 | none |
| M2 | **Kinds and store:** `InsightsSettings`, `Expense`, `Budget` (validation: types decide class, categories, overlapping bills 409, thresholds 1–5 in 0.01–1000), migration 0013, store functions for cost rows and delivery records. | Criteria 2 (validation), 15 (idempotence), 16 | M1 |
| M3 | **Collection:** `ResourceSampler` and the openchoreo implementation, the collector, close, use, rollup, retention. kind check. | Criteria 6–7, 9, 11–15 | M2 |
| M4 | **Delivery:** records opened in handlers, the reconciler advancing them, `Failure` in the observation, commit time in builds, audit backfill. kind check. | Criteria 22–25, 30 | M2 |
| M5 | **API, permissions, CLI, MCP,** including the cost query with scope filtering in SQL. | Criteria 13, 17–18, 28–29, 31–32 | M3, M4 |
| M6 | **Budgets:** the evaluator and delivery. | Criteria 19–21 | M5 |
| M7 | **Console,** after the budget decision. | Criterion 31 (console) | M5, M6 |
| M8 | **The L480 and docs:** measurements (memory, sample cost, store size on a simulated year, query times); ADR 0028; `operations.md`, `resource-model.md`, `authorization.md`, `cli-and-mcp.md`; `build-vs-adopt.md`; the risk register; docs-keeper; verification.md. | Criterion 33 and the live re-runs | all |

M3 and M4 can run in parallel after M2. contract-guardian runs before
every commit under `core/` or `providers/`, and go-reviewer after M1, M3,
M4 and M5.

## The ADR (0028, written in M8, drafted in M1)

"Cost and delivery insights are computed by Serendip". It covers:
- the three layers;
- OpenCost rejected (Prometheus is a hard dependency);
- plain tables for measured data versus resources for entered data;
- durable sampling;
- reconciled shares;
- shared costs kept at `/` (and why that keeps the Serendip Cloud
  boundary);
- delivery records, opened by the API and advanced by the reconciler;
- "DORA-aligned", with its two failure measures.

## Build vs adopt (written in M8)

| Need | Choice | Why |
|---|---|---|
| Cost allocation | **Build** (`core/cost`) | OpenCost needs Prometheus, which the observability package has but cost mustn't require. It's heavier than a few hundred lines of arithmetic over data Serendip already reads. |
| Delivery metrics | **Build** (`core/delivery`) | OpenChoreo 1.3 has no cost or DORA data source, and Serendip owns the deploy and Incident records. |
| Charts | **Build** (plain SVG) | No chart dependency, per ADR 0012. |

## Risks (proposed register entries, numbered when written)

- **RP-A: a write every 5 minutes.** One transaction of about 56 upserts
  each time. Measured in M8 against criterion 33 (under 50 ms CPU).
  - Accepted because it's what lets a restart lose nothing.
  - Revisit if the L480 shows sync stalls.
- **RP-B: `readyAt` is up to about 30 s late,** set on the reconciler's
  pass, not by a watch.
  - Lead times are minutes to days, so it's noise.
  - Recovery times under a minute are overstated by up to that much,
    which the answer states.
- **RP-C: the builds workflow changes once.** Adding the commit-time
  output changes the template's fingerprint, so the package re-applies
  it at the first resync after the upgrade. No running build is
  affected.
- **RP-D: holder mapping depends on the platform's labels.** If a pod
  lacks them, it's unattributed, never guessed. T-M3 checks this on kind.
- **RP-E: `failed` covers only listed reasons.** An unlisted pod failure
  reads as progressing until the deadline, then `timedOut`. That's
  honest, but later than it could be.
- **RP-F: the console budget** (decision 22), if raised.
- **RP-G: a node removed and not relinked keeps accruing** on "hardware
  with no running node" until the Owner ends it. This is by design (spec
  2.2), and it's in the register so it isn't mistaken for a bug.

## Explicitly not done

- **No OpenCost, no required Prometheus, no new component, database or
  goroutine pool.** One new ops goroutine (the collector), as alerts
  have.
- **No watch or informer machinery.** Polling every 5 minutes, and
  reconciler passes for deliveries.
- **No storage pricing, measured power, per-workload network cost, or
  shared-cost spreading** (spec Out).
- **No production marker on Environments, no hotfix detection, no
  rework rate.**
- **Nothing for Serendip Cloud** beyond keeping operator data at `/`.
- **No change to how a Deployment becomes Ready,** or to its status
  shape. Delivery data lives in its own table.

## Open questions for the user

1. **Pod-level failure reasons** (decision 14). Image pull errors and
   crash loops show as `Progressing` today, so without decision 14,
   criterion 23's "failed before the deadline" can't pass. Decision 14
   adds a read-only `Failure` field and changes no behaviour. **I
   recommend it.**
2. **The console budget** (decision 22). Raise 160 KiB to 176 KiB, or
   trim first. **I recommend raising it.**
3. **Spec 031 dependency.** I'll add a short comment to epic #72 when
   this plan is approved (one paced write): "map expense node links (name
   + UID) to Node IDs in a migration".
