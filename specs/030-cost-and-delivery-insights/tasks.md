
# Tasks: Spec 030, Cost and delivery insights

Status: Approved by the user, 2026-12-05. Task issues are opened as one
paced batch, sub-issues of epic #71. Plan:
`plan.md` (approved 2026-12-05). Epic #71.

- **[P]** can run beside the task before it.
- **[A]** can be handed to a subagent (tests, docs).
- **Order:** milestones run in sequence, except that M3 and M4 can run
  in parallel after M2.
- **Before a commit:** contract-guardian runs before every commit under
  `core/` or `providers/`. go-reviewer runs at the end of M1, M3, M4 and
  M5.
- **Each task:** one commit that closes its issue, pushed to `spec-030`.
- **"Criterion N"** is spec.md's acceptance criterion N.

## M1: Pure core (no I/O, table-driven)

### T001: `core/cost`: expenses over time

- **Do:**
  - **The package and its types:**
    - `Quantities` (millicores and bytes);
    - micro-unit money;
    - `ExpenseKind` (asset, one-off, recurring, bill);
    - `NodeLink` periods.
  - **The functions:**
    - `Amortize`, including disposal;
    - `Spread` for one-off (its month's hours), recurring and bill (its
      period's hours);
    - **the hour → amount function for any expense,** with UTC month
      and day boundaries;
    - `LinkAt(links, hour)`, effective-dated (decision 11a).
- **Files:** `core/cost/doc.go`, `expense.go`, `expense_test.go`.
- **Verify:** `go test ./core/cost/...` passes, with cases for:
  - criterion 1 (600/24 → 25; with 120 salvage → 20; before purchase,
    after the lifetime, after disposal);
  - criterion 2 (a one-off of 90 in March only; bills of 41.20 and
    37.85 in their own months);
  - criterion 4 (30 a month ÷ the month's hours, for 28-, 30- and 31-day
    months);
  - criterion 35 (a relink on 15 March prices 1–14 March to A).

**Done as** (2026-12-05): `core/cost` with `Micro`, `Quantities`,
`ExpenseKind` (its `Class`), `Category` (its `Equipment`), `NodeLink`
(`Until` exclusive, so a relink's two periods meet on one day),
`Amortize` and `NotAmortized`, `Spread`, and `HourAmount` for any
expense. Every spread splits an amount over N hours as
floor((i+1)·A/N) − floor(i·A/N), so a month's or a bill's hours add up
to it exactly in millionths (30 a month is 30, not 29.999568). An
asset's division remainder goes to its last month. Recurring and bill
`Until` is the last day, inclusive; a disposal date stops amortization
from that day. 7 tests cover criteria 1, 2 (the pricing half), 4 and 35
(the pricing half). contract-guardian PASS. Its notes for later:
- a mid-month purchase amortizes its whole purchase month, as the spec
  says;
- T006 must refuse a disposal date before the purchase date and
  overlapping links (`NotAmortized` returns 0 for the first, and
  `LinkAt` takes the first match on the second).

### T002: `core/cost`: electricity, node cost, reconciliation, allocation [P]

- **Do:**
  - `Electricity(hour, nodes, settings, expenses)` (all nodes for one
    hour; see "Done as") with the
    precedence (node bill → share of unlinked bills by watts → estimate
    inside the sighting window → unavailable), labelled.
  - `NodeCost(hour)`.
  - `ReconcileInterval(sample)` (decision 8), giving reconciled shares,
    idle, overcommitment and non-allocatable for one interval.
  - `Allocate(nodeCost, weight, shares)` in micro-units, with the
    remainder on idle.
- **Files:** `core/cost/electricity.go`, `reconcile.go`, `allocate.go`,
  and their tests.
- **Verify:** `go test ./core/cost/...` passes, with cases for:
  - criterion 3 (15 W at 0.20 → 0.003 an hour; an unlinked bill of 10 →
    2.50 / 7.50; a node bill replaces its estimate);
  - criterion 36 (the estimate stops after the last sighting, a 3-hour
    gap inside the window accrues, the bill and amortization continue);
  - criterion 5 (lines sum exactly; changing the weight never changes
    the total);
  - criterion 10 (allocatable 4, requests 3 + 2 → 2.4 / 1.6, 1 core of
    overcommitment, idle 0, money = node cost);
  - a two-interval hour where only one interval is overcommitted, and
    each holder is scaled for that interval only.

**Done as** (2026-12-05):
- **`Electricity(hour, nodes, settings, expenses)`** prices every node
  for one hour at once, not one node at a time, because the
  unlinked-bill split needs all of them. The precedence:
  - **A node's own bill** is any electricity expense linked to it whose
    time overlaps the month. It shuts out the share and the estimate
    for that whole month, and it continues after the last sighting.
  - **The unlinked electricity** is split over the sighted nodes that
    have no bill of their own:
    - by milliwatts, or equally if none of them has watts;
    - exactly, with each hour's tie-break rotated so no node is
      favoured;
    - with nothing to split it over, it's returned as `Unassigned`,
      for the shared line.
  - **The estimate** applies only inside the sighting window, and it's
    kept for comparison whenever a bill applies.
- **`NodeCost`** sums the expenses linked to the node at that hour and
  leaves electricity to `Electricity`. It's `Priced` only when compute
  hardware is linked.
- **`ReconcileInterval`** splits allocatable exactly when overcommitted.
- **`Allocate`** merges non-allocatable into platform and puts every
  rounding remainder on idle.
- **Products** use a 128-bit `mulDiv`, so byte-seconds × millionths
  can't overflow.
- **contract-guardian: PASS after one must-fix.** Whether a node takes a
  share was decided per hour, so an unlinked bill covering only 1–15
  March let the estimate fill the rest of March. It's per month now,
  like the node's own bill, with a test. The minor notes were fixed too:
  - allocatable counts at most capacity, so the identity always holds;
  - requests are stored clamped at 0;
  - a negative node cost counts as 0.

  Ties in an overcommitted split favour the earlier holder by one
  millicore or byte at most. That's accepted and documented.

### T003: `core/cost`: forecast and data quality [P]

- **Do:** `Forecast(observed, rate, gapHours, remainingHours)` (the
  observed, estimated-gap and projected parts, and "future only"), the
  28-day rate, and `DataQuality(coverage, lookbackHours, settings)`.
- **Files:** `core/cost/forecast.go`, `forecast_test.go`.
- **Verify:** `go test ./core/cost/...` passes, with cases for:
  - criterion 20 (300 / 60 / 360 → 720; future only 660);
  - criterion 21 (20 hours in the lookback → insufficient; 60% → partial
    with gaps; full → complete; changing the settings moves the states).

**Done as** (2026-12-05):
- **Hours are `time.Duration`,** not counts, because an hour can be
  partly observed (coverage is covered seconds ÷ 3600). So the
  signature is `Forecast(observed, rate, gap, remaining time.Duration)`.
- **`Rate(lookbackCost, observed)`** is cost ÷ observed hours, rounded
  down to a millionth; with nothing observed there's no rate.
- **`ForecastParts`** holds observed, estimated gaps, projected,
  forecast and future only, with `Labels()`: observed is *measured*,
  the rest *estimated*. Sums saturate instead of wrapping.
- **`Label`** (measured, entered, estimated, unavailable) is in
  `core/cost/label.go`, for every later answer to reuse.
- contract-guardian PASS. Its notes: `Forecast` doesn't check quality,
  so the budget evaluator (T-later) must gate on `Forecastable()`; the
  "partial" label is the answer's `quality` field, not a forecast
  field (plan decision 21).
- **`DataQuality(coverage, lookback, settings)`:** insufficient when
  nothing is priced this month or the lookback is under the minimum;
  complete at or above the coverage percent; partial below it.
  `DefaultQualitySettings` is 95% and 24 hours. `Quality.Forecastable()`
  gates the forecast and forecast thresholds.
- 3 tests cover criteria 20 and 21 (the unit half), with the boundaries
  (exactly 95%, exactly 24 hours) and each setting moved both ways.

### T004: `core/delivery`: classification and metrics

- **Do:**
  - `Classify(via, release, running, history, ranBefore)`;
  - the outcome transitions (`ready`, `timedOut`, `lateReady`,
    `failed`, `superseded`, `rolledBackBy`) as pure functions over a
    record;
  - the metrics:
    - deployment days and per-Component counts;
    - nearest-rank median and P90 lead time;
    - the rollout failure rate;
    - the change fail rate, with unresolved deploys;
    - deployment recovery;
    - Incident resolution;
  - the limitation list.
- **Files:** `core/delivery/doc.go`, `classify.go`, `metrics.go`, and
  their tests.
- **Verify:** `go test ./core/delivery/...` passes, with cases for:
  - criterion 22 (the five kinds; only three count);
  - criterion 24 (Monday ×3 plus Wednesday → 2 days; counts 2/1/1, not
    summed);
  - criterion 25 (a +05:30 commit equals its UTC time; `lateReady` to
    its `readyAt`; no commit time is excluded and counted; under 5
    values are listed);
  - criterion 26 (the eight-deploy case: 3 ÷ 6 and 3 ÷ 6, deploy 3 in
    the rollout rate only, 7 in neither, 8 unresolved; an Incident is
    context only);
  - criterion 27 (recovery from the failure event, self-recovery not in
    it, open Incidents counted as open).

**Done as** (2026-12-05):
- **`Classify`** checks in this order: redeploy (same as running),
  rollback (in history), initial (nothing ran there before), promotion
  (via promote), new release. The first release promoted into an
  Environment is `initial`: it's the first release there, and both
  kinds count, so the metrics are the same either way.
- **The transitions** are `Observe(record, pass, deadline)`,
  `Supersede(record, at, cause)` and `RolledBack(record, by)`. Each
  reports whether the record changed, so the reconciler writes only on
  a change. `deadlineAt` is `requestedAt + deadline` exactly. A first
  Ready seen after the deadline is `lateReady`. A Ready, superseded,
  rolled-back or audit record doesn't move. `Outcome()` reads the
  state, and `HasFailed()` keeps a self-recovered failure marked.
- **The rollout failure rule follows criterion 26:** `failedAt` at any
  point, or a timeout that never became Ready. A deploy that was only
  late to Ready (deploy 2) isn't a rollout failure. The spec's item 10
  wording said "timedOut at any point", which contradicted the
  criterion, so it's aligned (marked in spec.md).
- **An undeployed failed deploy** (`CauseUndeploy`) is in neither rate,
  like any intentional supersede (plan decision 13).
- **`FailureEvent`:** a Ready deploy that was rolled back uses its
  `readyAt` (`RecoveryNote` says why). Otherwise it's `failedAt`, or
  `deadlineAt` for a timeout (the earlier, if both).
- **The metrics:**
  - `Days`: UTC days, per week, the median time between deployment
    days, and per-Component counts.
  - `Lead`: from instants, so the offset doesn't matter; `Summarize`
    gives the nearest rank, and lists the values below 5.
  - `Measure`: settled, the rollout and change-fail numerators,
    superseded, unresolved and in progress.
  - `Recover`, `Resolve`, `Context` ("during, not caused by"),
    `Limitations` and `CompleteFrom`.

  Every figure carries its record IDs as evidence.
- 9 tests cover criteria 22, 24–27, the transitions behind 23, and the
  list for 28. contract-guardian PASS.

### T005: M1 review and the ADR draft [A]

- **Do:**
  - Draft `docs/decisions/0028-cost-and-delivery-insights.md` from the
    plan's ADR outline.
  - Run go-reviewer and contract-guardian on `core/cost` and
    `core/delivery`, and fix what they find.
- **Files:** `docs/decisions/0028-cost-and-delivery-insights.md`; fixes
  in M1's files.
- **Verify:**
  - contract-guardian PASS (no product names; no imports of
    `providers/`);
  - `bash .claude/scripts/check-imports.sh` passes;
  - go-reviewer's must-fix findings are fixed.

**Done as** (2026-12-05):
- **ADR 0028 drafted** as Proposed, from the plan's outline: the three
  layers, two kinds of storage, durable sampling, reconciled shares,
  shared costs at `/` and the Serendip Cloud boundary, delivery records,
  and "DORA-aligned" with its two failure measures. It's completed and
  accepted in M8.
- **go-reviewer's four must-fix findings, fixed:**
  1. Electricity linked to a node that pricing doesn't know, or to an
     empty UID, vanished. It now goes to `Unassigned`.
  2. A node was "priced" with hardware not in effect (before the
     purchase month, from the disposal day). `Priced` now needs an asset
     that's amortizing or fully depreciated (owned, paid off), or
     another compute-hardware expense adding something that hour.
  3. Exactness with negative or huge amounts:
     - `splitExact` splits a negative total by its negation;
     - a saturated quotient never gives more than the total;
     - `spreadHour` uses 128-bit `mulDiv`, so no amount overflows.

     T006's validation also refuses negative amounts (added to T006).
  4. `CompleteFrom` lost the note when every record came from the
     audit log. It now returns `(from, partial)`, and the limitation
     says "no deploy recorded since tracking began" when there's no
     live record.
- **Nits fixed:**
  - `nextReady` scans one Component's records (an index), not all;
  - every list and its evidence are in requestedAt, then ID, order;
  - `Current()` is renamed `Open()`, documented as not "latest";
  - `Observe` ignores a zero pass time;
  - `Limitation` literals are keyed;
  - `Stats` says to check `N` or `Values`;
  - `Electricity` documents its one-UID-per-node precondition, and a
    test pins a link gap as shared.
- **Left as is, by design:**
  - Zero-watt nodes get no share when other sharers have watts: the
    spec says "by milliwatts, or equally if none of them has watts".
  - Per-call allocations in `Electricity`, `Allocate` and
    `ReconcileInterval`: tens of expenses × 744 hours is tens of
    thousands of steps a month, run hourly. M8 measures the collector's
    CPU against criterion 33 (RP-A).
  - The `map` result of `Electricity`: callers sort the UIDs when they
    need an order.
- 4 new tests (`review_test.go`) and 2 extended. contract-guardian PASS.
  `check-imports.sh` is clean.

## M2: Kinds and store

### T006: `InsightsSettings`, `Expense`, `Budget`

- **Do:** the kinds in `core/resource`, with validation:
  - the type decides the class;
  - only equipment categories can be assets;
  - `ValidateNodeLinks` (no overlap, at most one open period, past
    periods fixed);
  - budget thresholds 1–5 in 0.01–1000;
  - amounts (and salvage) are never negative: there are no credits in
    v1 (T005's review; `core/cost` stays exact either way);
  - an ISO 4217 code;
  - the settings defaults (50/50, 95%, 24 h, 15 min) with their
    reasons in the doc comments.
- **Files:** `core/resource/insights.go`, `expense.go`, `budget.go`,
  and their tests.
- **Verify:** `go test ./core/resource/...` passes, with cases for:
  - criterion 2 (electricity as an asset → refused; an asset outside
    equipment → refused);
  - criterion 35 (an overlap → refused; changing a past period's node →
    refused);
  - criterion 19 (a sixth threshold, or one out of range → refused).

**Done as** (2026-12-05):
- **`core/resource`** gains `insights.go`, `expense.go` and `budget.go`.
  It now imports `core/cost`, which is pure and imports nothing from
  `core`, so the enums (`ExpenseKind`, `Category`) have one definition.
  `core/cost` must never import `core/resource`.
- **The wire format:**
  - amounts are JSON numbers, as Azure's budgets use, rounded to
    millionths by `ToMicro`;
  - dates are `YYYY-MM-DD` UTC days, years 1970–2100;
  - settings numbers use 0 for the default, and the accessors
    (`Pricing`, `Quality`, `DeployReadyDeadline`, `MilliWatts`) return
    the effective values.
- **`InsightsSettings`:**
  - the defaults are 50/50, 95%, 24 h and 15 min, each with its reason
    in the doc comment;
  - `cpuWeightPercent` is 1–99, because 0 or 100 makes a resource free;
  - the currency is checked by its ISO 4217 shape only, because it's
    shown, never converted;
  - watts are 0.001–100 000 per node UID.
- **`Expense`:**
  - the type decides the class, and only the three equipment categories
    can be assets;
  - each type takes only its own fields: a lifetime and salvage only on
    an asset, no `until` on a oneOff, and a bill needs one;
  - amounts and salvage are never negative, and salvage is at most the
    price;
  - a disposal date or a last day can't be before `from`;
  - `Pricing()` converts the expense for `core/cost`.
- **`ValidateNodeLinks(old, links, now)`:**
  - links can't overlap (checked on periods sorted by `from`, a stable
    sort), and at most one can be open;
  - on an update, a period in effect keeps its node name, UID and
    `from`;
  - its `until` can change only while it's open or ends after today, and
    only to today or later;
  - a new period starts today or later (RP-149).
- **`Budget`:**
  - no owner, or one Project;
  - an amount of at least one millionth;
  - 1–5 distinct thresholds of 0.01–1000%, actual or forecast;
  - its channels, with `BudgetRelationships` so a channel in use can't
    be deleted;
  - its status (`spend`, `forecast` parts, `quality`, `notified`,
    `deliveries`) is display-only, ready for M6.
- **contract-guardian:** PASS, with 2 should-fix findings and 5 minor,
  all fixed:
  - a budget amount that rounded to 0;
  - backdated ends and backdated new periods;
  - watts below a milliwatt;
  - a scheduled future end frozen;
  - the date range;
  - `%g` in messages;
  - a display-only note on the status.
- **Tests:** 8 test functions in `insights_test.go`, `expense_test.go`
  and `budget_test.go`, with criteria 2, 19 and 35 (both halves through
  `cost.LinkAt`). Overlapping bills and the currency lock are T008's.

### T007: Migration 0013 and the store functions

- **Do:**
  - Migration `0013_costs_delivery.sql`, with the tables:
    - `cost_hour`, `cost_hour_node`;
    - `cost_day`, `cost_day_node`;
    - `cost_node_progress`;
    - `cost_sample_last`;
    - `cost_holder`;
    - `delivery`.
  - In `core/store/sqlite`:
    - **`ApplySample`:** one transaction that reads `applied_to`,
      applies only the unapplied part split at hour edges, advances the
      progress, writes the last sample and the changed snapshots
      (decision 8);
    - read functions for the cost query and delivery;
    - rollup and retention;
    - opening and updating delivery records.
  - The store interface stays free of product names.
- **Files:**
  - `core/store/sqlite/migrations/0013_costs_delivery.sql`;
  - `core/store/sqlite/costs.go`, `delivery.go`, and their tests;
  - `core/store/store.go` (interfaces).
- **Verify:** `go test ./core/store/...` passes, with cases for:
  - criterion 15 (the same interval twice → no change; a partly
    overlapping interval applies only its new part; a failure injected
    mid-transaction leaves nothing applied, and a retry applies it once);
  - criterion 16 (rollup keeps units and coverage exactly; re-running it
    changes nothing);
  - the migration tests (`migrate_test.go`) are green.

**Done as** (2026-12-05):
- **Migration 0013:** the eight tables. Cost rows are `WITHOUT ROWID`
  with integer units. `cost_day` gains `used_n` (hours with measured
  use), so a rolled day keeps its coverage exactly. Delivery times are
  Unix milliseconds, null for "not yet". `delivery` also carries the
  Application and Project IDs, so scope filtering stays in SQL.
- **`core/store`:** `CostStore` and `DeliveryStore`, in capability
  terms. `core/store` now imports the pure `core/cost` and
  `core/delivery`.
- **`sqlite.Costs`:**
  - `ApplySample` is one transaction. Per node it applies only
    [max(from, `applied_to`), at), split at hour edges, and moves
    `applied_to` forward only. It then widens the sighting window,
    closes hours (a seen node at the first sample past the hour's end; a
    node not seen 10 minutes after it), and writes the last sample and
    the changed snapshots.
  - A holder's first snapshot is valid from 0. A later change is valid
    from its sample's hour, and a second change in the same hour
    replaces the first.
  - `Rows` joins each row to the snapshot valid then (a daily row: the
    day's last hour, RP-150), with the scope filter in SQL. A scoped
    query leaves out the reserved lines. `NodeRows` refuses a scope
    (`ErrScopedNodeRows`).
  - `Rollup` adds the days before the cutoff and deletes those hours in
    one transaction. A day's node name is its latest hour's.
  - `Purge` deletes at most `limit` daily rows, oldest first, then the
    snapshots and node progress no row needs any more.
- **`sqlite.Deliveries`:**
  - `OpenIn` and `SupersedeIn` write inside the caller's `store.Tx`.
    Opening supersedes the Deployment's unsettled live records (not
    Ready, not superseded), so a failed one stays failed.
  - `Advance` sets each field once and never touches `superseded_at`,
    so a stale pass can't undo a racing supersede.
  - `Of`, `List` (period and scope in SQL) and `Purge`.
- **contract-guardian:** PASS, with 2 should-fix findings and 5 minor:
  - fixed: the scoped `NodeRows`, pruning snapshots and progress, the
    hook's no-parallel note, and the latest node name;
  - logged: the daily attribution (RP-150);
  - left as is, by design: purge order (it converges), and the empty
    supersede cause (the metrics treat any cause but `undeploy` as a
    newer deploy).
- **Tests:** 13 test functions in `costs_test.go` and
  `delivery_test.go`:
  - criterion 15: a replay, an overlap, and a failure injected at each
    of the four steps, then a retry applied once;
  - criterion 16: two rolled days match their hours in units, use and
    coverage, and a re-run changes nothing;
  - hour edges, closes, a backwards clock, snapshots and scope, and
    delivery supersede, undeploy, a failed write, set-once, list and
    purge.
  `go test ./core/...` is green, including `migrate_test.go`.

### T008: Currency lock and the settings, expense and budget handlers

- **Do:**
  - The `InsightsSettings` singleton handler (the `AISettings`
    pattern).
  - Generic `ResourceHandler`s for `Expense` (at `/`, Owner-only write,
    delete through an Approval) and `Budget` (owned by a Project or
    none).
  - The currency lock: 409 while any Expense or Budget exists, checked
    and written under one lock.
  - Overlapping bills of the same category and node: 409.
  - Route rules in `routeTable()`.
- **Files:**
  - `api/insights_handler.go`, `api/expense_authz.go`;
  - `api/authz.go`, `api/server.go`;
  - their tests.
- **Verify:** `go test ./api/...` passes, with cases for:
  - criterion 34 (change with nothing → ok; with an Expense → 409 and
    why);
  - criterion 18 (non-Owner writes → 403; a delete makes an Approval);
  - criterion 2 (overlapping bill → 409);
  - criterion 32 (each write's audit row names who, what and the
    interface).

**Done as** (2026-12-05):
- **`core/policy`:** `serendip/insightssettings/read|write` and
  `serendip/expenses/write|delete`. The three writes are in
  Contributor's NotActions, so a Contributor at `/` gets 403 (as for
  the AI settings). Budgets stay plain `serendip/budgets/*`.
- **Routes:** `expenses` and `budgets` in `resourcePaths` (generic CRUD;
  every DELETE leaves an Approval). Expense `POST`/`PUT` are decided at
  `/` whatever the body names, as for SMTP servers. `insightsRoutes()`
  for the settings.
- **`insights_handler.go`:** the settings singleton (the `AISettings`
  pattern), and `registerInsights`. One `insightsWrites` lock is held by
  the settings `PUT`, every Expense create and update, and every Budget
  create (`lockedStore`, a store wrapper), so the currency check and
  the write can't be split by a racing create.
  - **The currency lock:** changing a set currency, or clearing it, is
    409 "currency in use" while any Expense or Budget exists, saying
    how many and that nothing is converted. **Setting it the first
    time is allowed** (it only names the currency already used;
    RP-151, with deletes running outside the lock).
- **`expense_authz.go`:**
  - `prepareExpense` / `prepareBudget` (`ValidateExpense`,
    `ValidateBudget`, `BudgetRelationships`).
  - **Overlapping bills (409):** each bill is split at its links' edges
    into parts priced to one node (by `cost.LinkAt`; unlinked =
    shared), and two bills of the same category overlap when parts on
    the same node share a day. So a relinked bill is compared per
    period, and the bill itself is skipped on update.
  - On update, `ValidateExpenseUpdate` runs against the stored version
    under the lock (a stale version is 409 first).
  - A budget's channels are checked like a rule's (`channelUse.named`,
    shared now).
- **`ResourceHandler.writeStoreError`** answers a `*deployRefusal` with
  its own status, so a refusal decided under the lock keeps its reason.
- **Validation status:** field errors stay 400, the API's convention
  (criterion 35 says 422; its unit half is T006's).
- **Catalogue (pulled forward from T020, for parity):** `Expense` and
  `Budget` as kinds (CLI `serendip expenses|budgets …`, MCP reads
  through `resources_*`, writes excluded with a reason), and
  `serendip cost settings get|set` (`insights_settings_get` on MCP).
  T020 may regroup them under `serendip cost`.
  `docs/cli-and-mcp.md` and `docs/architecture/authorization.md`
  updated.
- **contract-guardian:** PASS, with 2 should-fix findings and 5 minor:
  - fixed: a concurrency test for the lock, and two comments;
  - logged: setting the first currency with expenses, and deletes
    outside the lock (RP-151);
  - left as is, matching `AISettings`: a settings `PUT` without a
    version is last-writer-wins, and a 409 isn't audited (only 403s
    are).
- **Tests:** 8 test functions in `insights_handler_test.go`:
  - criterion 34 (no expense → 200; an Expense or a Project budget →
    409 with the reason; same currency → 200; first set → 201);
  - criterion 18 (Contributor at `/` and in a Project, Reader, nobody →
    403; the delete leaves one Executed Approval named in the answer;
    reads only at `/`);
  - criterion 2 (9 bill cases, shared and per node, across a relink,
    adjacent periods, and an update);
  - criterion 35 through the API (a past link rewritten → 400);
  - criterion 32 (settings, expense, budget and delete rows name the
    actor and `http`, and `cli (declared)`);
  - budgets (Project-only for a Contributor, channels, server status,
    a channel in use can't be deleted).
  - a currency change racing an Expense create, under `-race`: it
    commits before the Expense or is refused, never after.
  `go test ./...` is green.

## M3: Collection (in parallel with M4)

### T009: The sampler and effective requests

- **Do:**
  - `reconcile.ResourceSampler` and its types (decision 7).
  - `effectiveRequest(pod)`: pod-level resources, sidecars (init
    containers with `restartPolicy: Always`), regular init containers,
    app containers, `spec.overhead`, a limit as the request when no
    request is set.
  - In `providers/application/openchoreo/sampler.go`:
    - list nodes, pods, PVCs and PVs;
    - map pods to Deployments by the platform's labels;
    - take the platform namespaces as given;
    - attribute each claim by owner, counted once.
  - **Spike on kind first:**
    - confirm which labels tie a pod to its Component and Environment
      (RP-D);
    - confirm which labels tie a PVC to its owner;
    - record the findings in `verification.md`.
- **Files:**
  - `core/reconcile/costs.go`;
  - `providers/application/openchoreo/sampler.go`, `sampler_test.go`,
    with fixture objects.
- **Verify:**
  - `go test ./providers/application/... ./core/reconcile/...` passes,
    with `effectiveRequest` cases for plain containers, a large init
    container, a sidecar before and after an init container, overhead,
    and pod-level resources;
  - a claim mounted by three pods counts once (criterion 13, unit);
  - on kind, the sampler's holders match the seeded Deployments.

**Done as** (2026-12-05):
- **`core/reconcile/costs.go`:** `ResourceSampler`, `ClusterSample`,
  `NodeSample`, `HolderSample`, `ClaimSample`, as decision 7, with JSON
  tags (T010 stores the last sample as JSON). Amounts are
  `cost.Quantities`; holders use `cost.HolderPlatform` and
  `cost.HolderUnattributed`.
- **`providers/application/openchoreo/sampler.go`:**
  `NewSampler(client, deployments, platformNamespaces)`:
  - four unpaginated `List` calls (nodes, pods, claims, volumes) and one
    Deployment list per sample;
  - Deployments are indexed by (`componentName(component)`,
    `environmentObjectName(owning Environment)`), the values of the
    platform's `openchoreo.dev/component` and `…/environment` labels;
    labels naming no Deployment fall to platform (in a given namespace)
    or unattributed, never guessed;
  - only scheduled `Pending`/`Running` pods on a listed node count;
  - a claim's node comes from its volume's `kubernetes.io/hostname`
    node affinity, else its `selected-node` annotation, else none (`""`;
    **T010 must keep such a claim, with no node**);
  - `effectiveRequest` per decision 7, each resource on its own;
    `parseQuantity` (standard library `math/big`) rounds up, as
    Kubernetes does.
- **The spike, on the L480 instead of kind** (Docker Desktop was off):
  the labels confirmed, all 6 Deployments matched, nothing
  unattributed, 7 platform claims on the node; K3s's defaults make
  non-allocatable 0. Details and the platform namespace list for T010's
  wiring are in `verification.md`.
- **contract-guardian:** PASS, 2 should-fix and 3 minor:
  - fixed: plan decision 7's Volume line amended (Volumes stay on the
    namespace rule); RP-152 logged (claim labels unit-tested only;
    unpaginated lists);
  - carried: T010 keeps a claim with no node;
  - carried (the kind run): T010 builds the platform namespace list
    from each installed package's own namespaces (builds and AI add
    four on kind), since ProviderInstances don't record them;
  - left as is, by design: a pod on an unlisted node is skipped (stated
    in the doc comment).
- **Tests:** `TestEffectiveRequest` (12 cases: plain, limit as request,
  request over limit, large and small init, sidecar before and after an
  init container, sidecars beside the app, overhead, pod-level requests
  and limits), `TestParseQuantity`, `TestSample` (holders on two nodes,
  finished/unscheduled/unknown-node pods, claims on a node, with none,
  in a platform namespace), `TestSample_SharedClaimCountsOnce`
  (criterion 13), `TestSample_ListErrorFails`.

### T010: The collector

- **Do:** `core/reconcile/costcollector.go`, one goroutine started in
  `cmd/serendipd/wiring.go`:
  - samples aligned to 5 minutes, UTC;
  - `ReconcileInterval` per interval;
  - `ApplySample`;
  - restart reuse (a last sample under 10 minutes old);
  - the 10-minute interval cap;
  - hour close, including for gone nodes;
  - holder snapshots.
- **Files:** `core/reconcile/costcollector.go`, its test (fake clock and
  sampler); `cmd/serendipd/wiring.go`.
- **Verify:**
  - Unit tests: criterion 11 (2 cores then 4 → 3 core-hours; split at
    hour edges) and a backwards clock jump that applies nothing.
  - On kind:
    - criterion 9 (the reconciliation adds up, idle ≥ 0);
    - criterion 11 (a Deployment over 3 full hours gets requests × 3
      hours);
    - criterion 14 (delete and rename, and the history keeps its old
      IDs and names);
    - criterion 15 (kill at 40 min, restart 10 min later → about 83%,
      no duplicates; an hour stopped throughout is missing);
    - criterion 7 (a node re-registered under the same name gets a new
      UID, and the expense goes to "no running node").

**Done as** (2026-12-05):
- **`core/reconcile/costcollector.go`:** `CostCollector` (`Run`, `Tick`),
  `CostIntervals`, `StoreCostHolders`.
  - Ticks on the 5-minute marks, UTC. A timer that fires late (a
    suspended laptop) samples at the real mark, and the cap handles the
    gap.
  - Each interval is valued at the previous sample, reconciled per node
    (`cost.ReconcileInterval`), and written in one `ApplySample`.
  - After a restart, the stored last sample is reused only if it's under
    10 minutes old (exactly 10 starts fresh: criterion 15's 83%).
  - An interval over 10 minutes applies its last 10. A clock that went
    back skips the sample and keeps the newer one.
  - A failed sample or apply keeps the previous sample. A failed holder
    lookup only skips the snapshot refresh.
  - Hour close (gone nodes included) is the store's, inside
    `ApplySample`. `OnApplied` passes the closed hours on for T011.
- **A claim with no node (carried from T009):** it's kept on
  `store.CostNoNode` (`"-"`), as are claims on a node that wasn't
  sampled. These are storage lines only, with no node checkpoint. The
  node has a progress row (for replays), and `Nodes` leaves it out.
  Rows and Rollup never join to node rows, so these rows survive both.
- **Platform namespaces (carried from T009):** a fixed list,
  `costPlatformNamespaces` in `cmd/serendipd/wiring.go`, covering every
  package's namespaces, installed or not. Plan decision 7 is amended,
  RP-153 logged, and `openchoreo.CertManagerNamespace` is exported.
- **Wiring:** `wireCostCollector` builds the collector, and `main.go`
  runs it as one goroutine. Shutdown waits for it before the store
  closes.
- **Tests:**
  - `TestCostCollector_TimeWeighted` (criterion 11: 3 core-hours);
  - `…_SplitsAtHourEdges` (two failed samples, capped);
  - `…_ClockJumps`, `…_Restart` (criterion 15: 50 of 60 minutes;
    restart reuse, replay);
  - `…_RestartBoundary` (9:59 reused, 10:00 not);
  - `…_HolderLookupFailureKeepsTheInterval`;
  - `TestCostIntervals_Claims`, `TestStoreCostHolders`;
  - `TestApplySample_ClaimWithNoNode`.
- **Reviews:**
  - contract-guardian: PASS. The namespace-list deviation is recorded
    (plan, `verification.md`, RP-153).
  - go-reviewer: no blockers. All six findings were fixed: the late
    timer, the holder timeout and non-fatal error, the `CostNoNode` doc,
    the skipped backwards tick, the hook outside the lock, and the
    boundary tests.
- **Kind (`verification.md`):** criteria 9, 11, 14, 15 and 7 pass. 14
  passes at the store level; its Approvals step wasn't exercised (the
  `verifier` key's delete needs no approval).

### T011: Use from the observability package [P]

- **Do:**
  - `ObservabilityProvider.UsageByWorkload(from, to)`, implemented as
    one grouped metrics query, falling back to `Metrics` 2 at a time.
  - The collector fills `cpu_used` and `mem_used` after an hour closes,
    only when the package is Ready, with one retry at the next close.
- **Files:**
  - `core/reconcile/observability.go`;
  - `providers/observability/openchoreo/usage.go` and its test;
  - `core/reconcile/costcollector.go`.
- **Verify:** `go test` passes. On kind with the package, criterion 12:
  a Deployment using more CPU than its request is charged its request,
  marked "use above request", with overcommitment 0.

**Done as** (2026-12-05):
- **`core/reconcile/costuse.go`:** `UsageReader` (optional on the
  observability provider, like `FlowReader`) and `CostUse`, the
  collector's `OnApplied` hook.
  - An hour is first read 2 minutes after it ends. One retry comes an
    hour later, for a failed read, a package not Ready yet (quietly, as
    it may not be installed), or an answer missing some Deployments. A
    package that doesn't store use isn't retried.
  - It runs on the collector's goroutine within a 2-minute budget. The
    lock covers the queue, never a read.
  - Two holders sharing a Component and Environment (a Deployment made
    again within the hour) split the key's use by their requests.
- **`CostStore.SetUsed`:** splits a Deployment's use over its node rows
  by its requests there, with `cost.Split` (exact, 128-bit, the
  existing `splitExact`, now exported). It uses one prepared UPDATE.
- **`providers/observability/openchoreo/workloadusage.go`:** two
  grouped PromQL queries (CPU, then memory) by the pods' component and
  environment labels, so deleted Deployments still match. Both readings
  are required; a missing one is never a 0.
- **`cmd/serendipd/lazy.go`:** the lazy handle answers `ErrNotCollected`
  for a package without the reader.
- Plan decision 9 is amended as built, and RP-154 logged.
- **Tests:**
  - `TestCostUse_FillsAClosedHourSplitByRequests`;
  - `…_RetriesOnceAnHourLater`, `…_NotReadyIsTriedOnceMore`,
    `…_NotCollectedMeansUnmeasuredWithNoRetry`;
  - `…_PartialAnswerIsReadOnceMore`, `…_SharedKeySplitsByRequests`,
    `…_CancelledReadStaysPending`;
  - `TestSetUsed_SplitsByRequests`, `TestSplit_ExactAtLargeValues`;
  - the provider's `workloadusage_test.go`, and `lazy_obs_test.go`.
- **Reviews** (run after the code commit `bd5bfba`; the fixes are in
  the closing commit):
  - contract-guardian: PASS, with three notes. Two (the shared key, the
    lock held over a read) were fixed with go-reviewer's findings 4
    and 1. The third (not Ready gave the hour up) is finding 2. The
    fixes passed a second review; its note (a negative weight in the
    exported `Split`) was fixed: it counts as 0.
  - go-reviewer: no blockers. All nine findings were fixed:
    1. the lock is no longer held over a read;
    2. not Ready is retried;
    3. a partial answer is read once more;
    4. holders sharing a key are split;
    5. the split uses exact integer arithmetic;
    6. the UPDATE is prepared once;
    7. the cut-short check comes first;
    8. pruning looks at both maps;
    9. a partial answer logs its counts.
- **Kind (`verification.md`):** criterion 12 passes. The "use above
  request" mark is query-time, carried to T018.

### T012: Rollup and retention [P]

- **Do:** the 00:30 UTC daily pass (rollup of days older than 35 days;
  13-month retention of daily rows and delivery records, at most 5 000
  a pass), in the collector's goroutine.
- **Files:** `core/reconcile/costcollector.go`, the store functions from
  T007.
- **Verify:**
  - `go test` passes with a fake clock across 36 days and 14 months;
  - on kind, with the window shortened by a test-only setting, rolled
    days match their hours.

**Done as** (2026-12-05, kind check 2026-12-06):
- **`core/reconcile/costretention.go`:** the daily pass runs from the
  collector's `Tick` at the first sample at or after 00:30 UTC, and at
  the first sample after a start past that time, so a day missed while
  stopped is caught up. No goroutine of its own.
  - Hourly rows older than 35 days are rolled up into days. Daily rows
    and delivery records older than 13 months are deleted, at most
    5 000 each a pass.
  - A failed pass is tried again an hour later, a cancelled sample
    doesn't run it, and a clock stepped back more than a day resets it.
  - `MonthsBefore` clamps the 13-month cutoff at month ends (31 March
    gives 28 February, not 3 March).
  - The delivery purge is passed in, like the alert evaluator's incident
    purge.
- **`SERENDIP_COST_ROLLUP_AFTER`** (test only, in `serendipd`'s wiring)
  shortens the 35 days for the kind check. Unset, it's 35 days; a bad
  value stops startup.
- **Reviews:** contract-guardian PASS; go-reviewer no blockers, and its
  findings are fixed.
- **Verify:** `go test` passes with a fake clock across 36 days and 14
  months. On kind, 2026-12-05's 16 hours rolled up into 26 daily rows
  and 2 node days that match their hours exactly, and no hourly rows
  were left (`verification.md`).

## M4: Delivery records (in parallel with M3)

### T013: Opening records in the API

- **Do:** open a `delivery` row in the same transaction as each person's
  Deployment write:
  - create, `PUT` (release or overrides), `…/promote`, a template's
    create;
  - mark the previous unsettled record superseded;
  - on undeploy, supersede with `cause = undeploy`.
- **Files:** `api/deployment_handler.go`, `api/template_create.go`,
  `api/approvals.go` (the undeploy clean-up), and their tests.
- **Verify:** `go test ./api/...` passes. Each route opens exactly one
  record, a status-only write by the reconciler opens none, and a failed
  write leaves no record.

**Done as** (2026-12-05):
- **`store.TxUpdater` and `sqlite.Store.UpdateIn`:** `Update` is split
  into `updateTx`, which `Update` and `UpdateIn` share. `UpdateIn`'s
  event is published when the transaction commits, as `CreateIn`'s is.
- **`DeploymentHandler.writeDeployment`:** writes the Deployment
  (`CreateIn` or `UpdateIn`) and `OpenIn`s its record in one
  `store.Atomic` transaction. The record is requested at the stored
  row's `updatedAt`, at its resource version, for its release (empty:
  the latest).
  - It's used by create, promote (both create and update), and a `PUT`
    that changes the release or the overrides (`changesDelivery`, which
    compares them as JSON). A rename or a label opens none.
  - The Component's Application and its Project are read just before
    the transaction: the store has one connection, so a read inside it
    would wait for it. RP-155 logs the window, and T019 must check it.
- **The template create** (`template_create.go`): each Deployment's
  record, via `template`, is opened in the batch's transaction. The
  batch keeps its Application and Project IDs.
- **Undeploy** (deviation from the files listed): `sqlite.Store.Delete`
  supersedes, with cause `undeploy`, the open records of every
  Deployment it removes, target or cascaded, in the delete's
  transaction (`supersedeUndeployed`). `api/approvals.go` has no
  clean-up step, and approval routes only record requests
  (`api/CLAUDE.md`); the store sees every path, an Environment's or
  Project's cascade included.
- **Tests:**
  - `TestDeployments_OpenDeliveryRecords`: create, a refused create, a
    status write, a label, overrides (superseding the first), a stale
    write, promote creating, promote of the same release (none), and
    promote updating;
  - `…_WhichPutsOpenARecord`: empty overrides (none), a release either
    way;
  - `…_AFailedRecordFailsTheWrite`: a failing insert (trigger) rolls
    back a `PUT` (version and audit unchanged) and a promote's create;
  - `TestTemplateCreate_PreviewMatchesCreate` and `…_AllOrNothing`
    (records, and none after a failed write), `…_DeliveryRecords` (an
    existing Application; a failing record undoes the batch);
  - `TestUpdateIn_CommitsAndRollsBackWithItsTransaction`,
    `…_EventsAuditAndRefusals` (event after the commit, audit with the
    transaction, `ErrForeignTx`, `ErrNotFound`);
  - `TestDelete_UndeploySupersedesOpenDeliveries` (direct, and an
    Environment's cascade) and `…_UndeployKeepsReadyAndFailedOutcomes`.
- **Reviews:**
  - contract-guardian: PASS. Its notes: the Component can't change on
    `PUT` (the handler refuses it), so nothing to do; the outside read
    is RP-155; the empty `case` is gone.
  - go-reviewer: no blockers. All eight findings were fixed: the tests
    above (a record failing the write, `UpdateIn`'s event, audit and
    refusals, the existing Application, the `PUT` cases, Ready and
    failed records on undeploy), an early return, a compile-time
    `deploymentTx` check in `server.go`, and RP-155. A "stale promote"
    can't happen: promote reads its target under the workload lock.
- `TestMaskClassesLinear` (spec 029) failed once in a full parallel run
  and passed 5 of 5 alone: timing under load, unrelated; a `bug` issue
  tracks it.

### T014: Advancing records and the `Failure` field

- **Do:**
  - `DeploymentObservation.Failure`, filled by the provider only when
    not Ready, from pods of the **release being reconciled** only
    (decision 14).
  - The Deployment reconciler classifies (`core/delivery.Classify`) and
    advances `readyAt`, `deadlineAt`, `failedAt` and `rolledBackBy`.
  - **Spike on kind first:** which pod labels name the release.
- **Files:**
  - `core/reconcile/platform.go`, `deployment.go`, and its test;
  - `providers/application/openchoreo/deployments.go`, `runtime.go`,
    and their tests.
- **Verify:**
  - Unit test: a pass with a `Failure` writes the same Deployment status
    as one without (Ready and Reason untouched); an old release's
    crash-looping pod doesn't set `Failure` on the new one.
  - On kind, with a short deadline, criterion 23:
    - a good image → `ready`;
    - a bad image → `failed` before the deadline;
    - a slow start → `timedOut` then `lateReady`;
    - replaced while progressing → `superseded`;
    - `failed` then replaced → stays `failed` with `supersededAt`.
- **Done as** (code 2026-12-05, kind check 2026-12-06):
  - `rollout.go` in the provider: the platform's DeployFailed, else the
    first reason (ImagePullBackOff, ErrImagePull,
    CreateContainerConfigError, Unschedulable, CrashLoopBackOff, then
    OOMKilled while the container isn't Ready) shown by the pods of the
    workload's newest ReplicaSet. The answer is cached 30 s per
    Deployment while the binding is unchanged.
  - `core/reconcile/deliverytrack.go`: `DeliveryTracker`, called after
    `setState`, best effort. It classifies against earlier **Ready**
    records only (a failed deploy never ran), and against the status for
    deploys from before records were kept. It retries the rollback mark
    until it's written.
  - Wired in `serendipd` with the insights settings' deadline. Accepted
    costs are in RP-156.
  - **Deviation:** the tracker is its own file rather than more of
    `deployment.go`.
  - **Found by the kind check, and fixed** (`0f1232d`, `9a0db23`,
    `1d3d4b8`; RP-159). Right after a write the platform still shows
    the previous rollout:
    - a pass 120 ms after a redeploy read the previous rollout's
      ImagePullBackOff and marked the replacing good image failed;
    - a pass 0.3 s after a redeploy saw Ready from the old workload,
      before the new pod existed, so `readyAt` was too early;
    - the same stale Ready made the reconciler record a release whose
      image never pulled as running, and offer it for rollback.

    The provider now reads a failure only once the platform's chain has
    caught up (the binding synced, the rendered release is this
    release's and applied, the workload observed its spec). It also
    confirms a Ready (`DeploymentObservation.RolloutPending`) by the
    workload's rollout, as `kubectl rollout status` would. The tracker
    counts a Ready, and the reconciler records the release as running,
    only once it's confirmed. A first fix compared pod creation times
    with the write's time, but the kind node's clock ran 13 s ahead of
    `serendipd`'s, so it was replaced.
  - **Verify:** `go test` passes. On kind, criterion 23 passes with a
    1-minute deadline (`verification.md`). The slow start came from a
    Component that wasn't ready yet, not from the image: a quota that
    holds the pods is reported by the platform as degraded, so it fails
    rather than starts slowly.

### T015: Commit time in builds [P]

- **Do:**
  - The checkout step writes `git show -s --format=%cI HEAD` to
    `/tmp/committed`, and a second output parameter carries it.
  - `BuildStatus.committedAt`, in UTC.
  - Releases carry their build, so a delivery record finds the commit
    and its time.
- **Files:**
  - `providers/build/openchoreo/workflow.go`, `builds.go`, and their
    tests;
  - `core/resource/build.go`;
  - `core/reconcile/componentbuild.go`.
- **Verify:**
  - `go test` passes;
  - on kind, one live build records `committedAt`, and its deploy's
    lead time counts from it (criterion 25, live);
  - the builds package re-applies once after the upgrade, with no
    running build affected (RP-C).
- **Done as** (code 2026-12-05, kind check 2026-12-06):
  - The checkout step writes the committer date to `/tmp/committed`, as
    the `committed` output. The provider parses it (RFC 3339, to UTC),
    and leaves it out if it doesn't parse. The build reconciler keeps it
    in `BuildStatus.committedAt`, and its no-change check compares it.
  - **Deviation (plan decision 15, amended):** a release is matched to
    its build by image. `DeploymentObservation.Image` carries the
    release's image, and the delivery tracker's `builtBy` fills the
    record's build and `committedAt`, set once. It's wired with the
    builds store in `serendipd`. So `componentbuild.go` is unchanged, and
    `core/reconcile/deliverytrack.go`, `platform.go` and the application
    provider's `deployments.go` changed instead.
  - Both reviews' findings are fixed. The blocker was that the
    no-change check ignored `committedAt`. RP-157.
  - **Verify:** `go test` passes. On kind (`verification.md`), a live
    build of `t014-pub` recorded `committedAt`, and the next deploy's
    record got that build and its commit time. At the restart the build
    workflow was re-applied once (generation 2), with no build running.
    The lead time itself is a query (T018).

### T016: Backfill from the audit log [P]

- **Do:**
  - A one-time startup pass, marked in `migration_notes`.
  - It reads Deployment create and update audit rows and writes
    `delivery` rows with `source = 'audit'`, kind and `requested_at`.
- **Files:** `core/store/sqlite/delivery_backfill.go` and its test;
  `cmd/serendipd/wiring.go`.
- **Verify:**
  - `go test` passes: it runs once, and a re-run adds nothing;
  - on kind's store, criterion 30 (rebuilt deploys are listed with no
    ready time and not counted);
  - its time on a copy of the L480's store is recorded.
- **Done as** (code 2026-12-05; on kind 2026-12-06 the backfill ran and
  the rebuilt deploys have no ready time; the L480 timing is recorded;
  "not counted" passed through T019's routes on kind, and rebuilt
  records' outcome now reads `unknown`, `verification.md`):
  - `sqlite.BackfillDeliveries` runs once at `serendipd` startup, right
    after the migrations, and is best effort. A note under migration 13
    marks it done, in the same transaction as the rows.
  - **Deploys:** a create, or an update whose release or overrides
    changed. Status writes are dropped in SQL before any JSON is decoded.
    A Deployment's rows from its first live record on are skipped,
    compared in milliseconds.
  - **Kinds:** classified in time order (ties by insertion). Record IDs
    are `audit-<audit row ID>`, so a re-run adds nothing.
  - On a copy of the kind store, 836 Deployment audit rows gave 15
    deploys in 13 ms.
  - Both reviews' findings are fixed or answered. A Component that ran
    in the Environment through another Deployment's live records is
    covered, because those Deployments' own earlier rows are backfilled
    too. RP-158.

### T017: M3 and M4 review [A]

- **Do:** go-reviewer and contract-guardian over M3 and M4, and fix
  their findings.
- **Files:** as found.
- **Verify:** contract-guardian PASS, `check-imports.sh` passes,
  go-reviewer's must-fix findings are fixed, and `go test ./...` is
  green.
- **Done as** (2026-12-06): over `ec50f6c..4294c98`. contract-guardian
  PASS (and PASS again on the fixes), `check-imports.sh` clean,
  `go test ./...` green. go-reviewer found no must-fix bugs. Its cheap
  findings, and contract-guardian's three, are fixed:
  - **Sampler:** an object it can't read is skipped and counted in one
    log line a tick, not the whole sample failed (RP-152).
  - **`Advance`:** on a superseded record, readyAt, deadlineAt and
    failedAt land only when no later than supersededAt (a pass read
    before the newer write, written after it).
  - **Tracker:** the deadline setting is read only while a record has
    no deadline, and a failed read is logged.
  - **Collector:** a node that got 0 seconds over a real interval is
    logged (a clock that went back across a restart); a repeated mark
    is told apart from a clock going back; `mu` is documented.
  - **Smaller:** the backfill's `RowsAffected` error is returned;
    `writeDeployment` names the missing Component or Application;
    `slices` sorts in `costuse.go`.
  - **Comments:** `Observation.Failure` is an opaque, provider-defined
    reason (no Kubernetes reasons in core); `CostNoNode` relies on
    `ResourceSampler`'s "a node UID is never `-`".
  - **Answered, not changed:** a Ready whose rollout is never confirmed
    is bounded by the engine's backoff (comment, RP-159). The backfill
    and the telemetry writers write no audit rows (RP-158). The
    provider's rollout caches losing an entry only on undeploy is
    bounded and tiny.

## M5: API, CLI and MCP

### T018: The cost query and its routes

- **Do:**
  - `core/cost.Analyze`, with scope filtering in SQL before summing, and
    hourly rows for 35 days, daily rows before that.
  - At `/`: unobserved hours and "no running node" from the expenses.
  - The routes:
    - `GET /v1/costs` (`scope`, `from`, `to`, `groupBy`);
    - `GET /v1/costs/nodes`.
  - The answer carries labels, coverage, the policy note and the
    storage note.
  - A row whose measured use exceeds its request is marked "use above
    request" (spec.md, "Used"; criterion 12). This is carried from T011,
    whose kind check verified the stored numbers.
- **Files:** `core/cost/analysis/analysis.go` (was `core/cost/analyze.go`) and its test; `api/costs_handler.go`
  and its test; `api/authz.go`.
- **Verify:** `go test ./core/cost/... ./api/...` passes, with cases for:
  - criterion 6 (no expenses → units only; one of two nodes priced →
    the share of hours priced; "none recorded"; the storage note);
  - criterion 8 (10 unobserved hours keep their cost; the month equals
    the expenses' total);
  - criterion 17 (a Project reader gets their own rows and nothing of
    another Project's or of `/`: a 403, or absent; checked again on
    kind).
- **Done as** (2026-12-06):
  - **`core/cost/analysis`**, not `core/cost/analyze.go`: the query reads
    the store, and `core/store` imports `core/cost`, so it can't live in
    the pure package. `Analyze(ctx, Source, Query)`, where `Source` is
    `CostStore`'s three reads. `cost.Prorate` is exported for the floor
    share.
    - It reads daily and hourly rows over the whole period: a day is in
      one or the other, and a period inside a rolled-up day is widened to
      it. That's the plan's "hourly for 35 days, daily before", with no
      race against the 00:30 pass.
    - Below `/`, rows are filtered in SQL. Each row is priced at its
      node's rate for that hour (cost × weight ÷ integrated capacity),
      the same floor formula as at `/`, so a Project's amounts equal the
      same rows' at `/`. At `/`, every rounding remainder goes to idle.
    - At `/` only: unobserved hours (a running node's cost in unsampled
      time), shared infrastructure, no running node (after a node's last
      sighting, or a linked UID never seen), the categories with "none
      recorded", and each node's detail. A scope's `Result` has them
      zeroed.
  - **Routes:** `GET /v1/costs` (`scope` = `/`, `Project/{id}`,
    `Application/{id}` or `Environment/{id}`; `from`/`to` as UTC days,
    `to` included, default this month; `groupBy`, default project at `/`
    and deployment below, `node` only at `/`) and `GET /v1/costs/nodes`.
    Both need `serendip/costs/read`. `/v1/costs` is decided at the scope
    (`targetCostScope`); a malformed scope is decided at `/` and answered
    400. A period ends at the start of the current hour.
  - **The answer:**
    - usage in core-hours and GiB-hours: reconciled shares only when they
      differ, and use beside the requests over the measured hours, with
      `useAboveRequest`;
    - cost with its label and `partial`, and the rates;
    - coverage: hours, observed, priced, priced share;
    - the policy note with the weight, the storage note, daily points;
    - a `moneyNote` when it's units only;
    - a group no longer stored is marked `deleted`.
  - **Catalogue:** `cost_analysis` (`serendip cost show`) and `cost_nodes`
    (`serendip cost nodes`) pulled forward for parity, as T008 did. T020
    may regroup them.
  - **Reviews:** contract-guardian PASS; its two cheap findings are fixed
    (a scope's `Result` zeroes every platform line; RP-160 notes coverage
    and days are platform-wide below `/`).
  - **Kind** (`verification.md`): criterion 17 passes (403 at `/`, on
    the nodes and on another Project; own rows only, equal to the same
    Project's at `/`). It found that idle and non-allocatable, which
    request nothing, hid their shares; `reconciled` now shows whenever it
    differs from the request, with `overcommitted` apart. Criterion 9
    holds through the query on the live store.
  - RP-160.

### T019: The delivery routes [P]

- **Do:**
  - `GET /v1/deliveries` and `GET /v1/insights/delivery` (one
    Application, or a Project's Applications side by side).
  - Evidence links, filtered to what the reader may read; limitations
    on every answer.
- **Files:** `api/delivery_handler.go` and its test; `api/authz.go`.
- **Verify:** `go test ./api/...` passes, with cases for:
  - criterion 28 (the limitations, including "may not be production"
    and the defaulted Environment; a Project answer has no total);
  - criterion 29 (an unreadable platform Incident is neither shown nor
    counted for that reader).
- **Done as** (2026-12-06):
  - **Routes:** both need `serendip/deliveries/read` (new
    `policy.ActionDeliveriesRead`; Reader's `*/read` covers it), decided
    at the Application or the Project (`targetDeliveryScope`; neither or
    both is decided at `/` and answered 400). `readsOthers` puts the read
    filter on the context; `mayRead` fails closed without it.
    - `GET /v1/deliveries?application=…[&environment=…&from=…&to=…]`:
      the records requested in the period, each with `counted` or
      `notCounted` (rebuilt from the audit log, a rollback or redeploy,
      not classified yet), its Build linked only if readable. Capped at
      1 000 with `truncated` (RP-161).
    - `GET /v1/insights/delivery?application=…|project=…[&environment=…]`:
      one entry per readable Application, never a Project total. Each
      has deployment days with per-Component counts, lead time, both
      failure rates with their labels, settled/superseded/in progress,
      recovery with its note, Incident resolution, the "during, not
      caused by" context, its evidence records and Incident links, and
      its limitations (criterion 28), plus "counted" and "evidence"
      notes.
    - Period: UTC days, default the last 30, at most 400; a future
      `from` is 400. Records are read from a day before the period to
      now, so one Ready inside the period and later recoveries count.
  - **Default Environment:** `resource.Pipeline.Last` (the last stage
    that promotes nowhere and still exists), else the Project's only
    Environment, else 400 naming why. Its name is shown only with read on
    it; otherwise its ID.
  - **Incidents:** `delivery.Affects` (core, table-tested): an Incident
    that names the Application, one of its Components, or one of their
    Deployments (placed from the Deployment store), and this Environment
    or none. A named Component narrows it (an Alert's Incident always
    names the Application too). Only those opened in the period, then
    relevant, then readable (one cached decision each) are counted.
  - **RP-155 checked:** reads never use a record's stored Project; a
    record filed under the Project its Application had left follows the
    Application (tested). Noted in RP-155. RP-161 logs the per-request
    costs.
  - **T016's "not counted"** is covered by `TestDeliveries_ListMarks…`;
    its kind run waits for a restart on this build.
  - **Catalogue** `delivery_insights` (`serendip insights delivery`) and
    `delivery_records` (`serendip deliveries`) pulled forward, as T018
    did; T020 may regroup them.
  - **Reviews:** contract-guardian PASS. go-reviewer's must-fix (an
    Incident naming a Deployment in another Environment counted here;
    unbounded list; every Incident checked) and its should-fix and cheap
    findings are fixed, with tests (readable and unreadable Builds, the
    lookback, named refusal cases, 404s, another Project's Environment,
    the Environment name). Answered, not changed: a named Component
    narrows an Incident that names the Application (above), and
    `badDeliveryQuery` stays like the cost routes' `badCostQuery`.
  - `go test ./...` green except `TestMaskClassesLinear` once under the
    full parallel run (the known flake, its `bug` issue open); `./api/`
    alone passes.

### T020: CLI and MCP

- **Do:**
  - **CLI:**
    - `serendip cost show|nodes`;
    - `serendip cost expense …`;
    - `serendip cost settings …`;
    - `serendip budget …`;
    - `serendip insights delivery`;
    - `serendip deliveries`.
  - **MCP read tools:** `cost_analysis`, `cost_nodes`,
    `delivery_insights`, `delivery_records`.
  - Catalog entries.
- **Files:** `cmd/serendip/…` (the CLI), `mcp/…`, `api/catalog/…`, and
  their tests.
- **Verify:**
  - `go test ./...` is green;
  - the catalog parity test passes;
  - on kind, criterion 31's CLI and MCP part: each read and write works
    through the CLI, and each read through MCP, as admin.
- **Done as** (2026-12-06; kind check in `verification.md`):
  - Most of the catalogue was pulled forward in T008, T018 and T019.
    T020 regroups the CRUD commands as plan decision 20 names them:
    `serendip cost expense list|get|create|update|delete` and `serendip
    budget …` (a kind's `CLI` group may now be several words). The
    no-expenses note names `serendip cost expense create`.
  - A kind's generated summaries say "an" before a vowel ("Create an
    Expense", "Delete an Application"), for every kind.
  - **MCP:** read tools `cost_analysis`, `cost_nodes`,
    `delivery_insights`, `delivery_records` and `insights_settings_get`;
    expense, budget and settings writes stay off MCP (existing
    exclusions).
  - **Tests:** `cmd/serendip/insights_test.go`: every command's read and
    write through the CLI (an update sends the version it read), the old
    `expenses` group is gone, and the MCP tools are listed and answer
    while the writes aren't listed. `go test ./...` green, the parity
    and reference tests included.

### T021: M5 review [A]

- **Do:** go-reviewer over M5's handlers, and contract-guardian over
  its `core/` changes. Fix their findings.
- **Files:** as found.
- **Verify:** both PASS, and `go test ./...` is green.
- **Done as** (2026-12-06), over `71e0a5e..07b600c`. contract-guardian
  PASS, and PASS again on the fixes; `check-imports.sh` clean.
  go-reviewer found no must-fix in either pass, and its findings are
  fixed. `go test ./...` is green apart from `TestMaskClassesLinear`,
  the timing flake tracked in #480, which passes alone.
  - **Scope leaks (criterion 29):**
    - Cost groups name a Project, Application, Environment or Component
      only where it's beneath the scope or the caller may read it
      (`costVisibility`, and `GET /v1/costs` is now `readsOthers`).
    - A group of a resource the caller can't read keeps its costs under
      a `hidden-N` ID, named `(hidden)`.
    - Delivery records leave out an Environment the caller can't read.
      A Deployment's ID is kept: it places the Application's own
      Component.
    - For a caller who can't read the Project, the Environment 400s say
      neither why no default was chosen nor whether a named one is the
      Project's.
  - **Bounded reads:**
    - `store.DeliveryQuery.Limit`; `GET /v1/deliveries` reads 1 001
      records. Its "complete from" note is left out when every record
      read was rebuilt.
    - `sqlite.ResourcesExisting` gives one "deleted" lookup per answer.
  - **Smaller:**
    - Both handlers share `badQuery`, `failQuery` (`errors.As`) and
      `dayPeriod` (`api/insights_query.go`).
    - A future `from` is now a 400 on the cost routes too; it used to be
      an empty period.
    - Units-only groups order by CPU, then memory shares.
    - Coverage hours are rounded, and `prorateDuration` replaces a bare
      cast.
  - **Answered, not changed:**
    - The insights read every Incident (closed ones are kept a year)
      and an Application's records with no end (RP-161, amended).
    - A cost answer is computed per request (RP-162).
    - `Prorate`'s doc already covers a negative amount.
  - **Tests:**
    - an Application's and an Environment's readers of costs;
    - another Project's Environment or Application refused;
    - a future `from`, and today alone;
    - the records' Environment hidden, and the 400s;
    - truncation, with a rebuilt record first and with every record
      read rebuilt;
    - `ListLimit`, `ResourcesExisting` and `UnitsOnlyOrderByShares` in
      core.

## M6: Budgets

### T022: The budget evaluator

- **Do:**
  - After each hour closes, in the collector's goroutine: `Analyze`
    with `DataQuality` and `Forecast` per budget.
  - Status: spend, forecast parts, quality, notified pairs, written only
    on change.
  - Crossings go to the `DeliveryLoop` under a `budget:` key, recorded
    in the budget's `status.deliveries`.
- **Files:**
  - `core/reconcile/budgets.go` and its test;
  - `core/reconcile/delivery.go`;
  - `core/notify/…` (the bodies);
  - `cmd/serendipd/wiring.go`.
- **Verify:**
  - `go test` passes, with criterion 19 (80% notifies once a month) and
    criterion 21 (insufficient → no forecast threshold fires).
  - On kind, with a test channel (webhook): one notification on a
    crossing, none on the next hour, recorded on the budget (criteria
    19 and 32).
- **Done as** (code 2026-12-05 and 06, kind check 2026-12-06 in
  `verification.md`):
  - `core/reconcile/budgets.go`: `BudgetEvaluator` on the collector's
    hook. Collector hooks now get the sample's time, and a budget is
    evaluated at that hour, never the wall clock's. All budgets are
    evaluated once per closed hour, and a new budget at the next sample.
    The figures are cached per owner Project in each pass, a failed
    Project included. `budgetStatus` is the pure part: spend, the
    forecast's parts, quality, the `Evaluated` condition (reasons
    `Complete`, `Partial`, `InsufficientData`; `AnalysisFailed` on an
    error), notified pairs for this month (an earlier month's kept while
    its send is pending), one delivery per channel, trimmed to 100
    without dropping a pending one. Written only on change.
  - The delivery loop sends `budget/` keys, never folded into a digest,
    at warning severity for a channel's `minSeverity`, and records the
    result on the budget, matched by `Ref`.
  - `core/notify`: `serendip.budget.v1` (webhook), a Telegram card, an
    email subject `[BUDGET]`. Amounts are formatted as the console
    formats them.
  - **Review** (over `c8b382d..a75d3a7`, with T023 and T024): 9
    findings, all fixed in `2439268` and `7abe98b`.
    contract-guardian: PASS.
  - In the risk register: RP-163 (evaluation on the collector's goroutine).

## M7: Console

### T023: Budget raise and the cost screens

- **Do:**
  - **The budget:**
    - `BUDGET` in `ui/scripts/check-size.mjs` goes to 176 KiB;
    - the `ui/CLAUDE.md` line;
    - `specs/016-ui-mvp/plan.md` decision 10 gets its amendment line;
    - RP-F goes in the risk register.
  - **The screens:**
    - `Costs.tsx` at `/costs` (lines, nodes, expenses with the type
      forms, settings with the policy note, platform budgets);
    - a Project's Costs tab;
    - cost cards on Application, Environment and Deployment pages;
    - plain SVG daily bars and a forecast line, from the design tokens.
  - Every figure has its label, and every screen its API equivalent.
- **Files:** `ui/src/screens/Costs.tsx`, `ui/src/screens/…` (the cards),
  `ui/src/components/…` (the SVG chart), `ui/scripts/check-size.mjs`,
  `ui/CLAUDE.md`, `specs/016-ui-mvp/plan.md`, `docs/risk-register.md`.
- **Verify:**
  - `corepack pnpm typecheck`, `test` and `build` all pass, within 176
    KiB (the total recorded);
  - on kind, by eye: units-only, partly priced and priced states,
    "storage has no cost of its own", the overcommitment flag, a
    deleted Deployment's history.
- **Done as** (2026-12-06; kind check in `verification.md`):
  - The budget went to 176 KiB (`check-size.mjs`, `ui/CLAUDE.md`, spec
    016's amendment line, RP-164). Now 162.8 KiB.
  - `Costs.tsx`: `/costs` with Overview, Nodes, Expenses (the type
    decides the fields; Owner at `/` only), Budgets and Settings tabs; a
    Project's Costs tab (group by Environment, Application, Component or
    Deployment, with its budgets); the Application page's cost card by
    Deployment. Environment and Deployment pages don't exist in the
    console, so their costs are the Project tab's groupings and the
    Application card's rows.
  - `CostCharts.tsx`: `DailyBars` and `BudgetMeter`, plain SVG at the
    box's measured width (`useWidth`, shared with `MetricChart`), each
    with words or a table. In `ui/DESIGN.md`.
  - Changing an expense goes through the API or the CLI: the console
    creates and deletes them.
  - The review and the kind check fixed 9 problems here (`7abe98b`,
    `fadddae`, one in the API: an electricity estimate only when one
    exists).

### T024: Insights screens [P]

- **Do:**
  - The Application's Insights card: deployment days, per-Component
    counts, lead time, both failure rates, both recovery metrics, the
    evidence, the limitations.
  - The Project's side-by-side table, with no total.
- **Files:** `ui/src/screens/Insights.tsx` and the Application and
  Project screens; their tests.
- **Verify:**
  - `corepack pnpm typecheck`, `test` and `build` all pass, within 176
    KiB;
  - on kind, by eye: each limitation shown, evidence links open their
    records, and a reader without access sees no hidden Incident.
- **Done as** (2026-12-06; kind check in `verification.md`):
  - `Insights.tsx`: the Application's card (each number with its
    records, Incidents linking their pages, Builds their Component's
    Builds tab, the limitations, an evidence table) and a Project's
    Insights tab (one row per Application, no total, shared limitations
    once and the rest under their Application).
  - Found on kind and fixed: `core/delivery.Limitations` now always
    says from when the metrics are complete (criterion 28, `a286fda`),
    and a record link opens the collapsed evidence itself (`ce3bd94`).
  - A reader without access to a platform Incident neither sees nor
    counts it (checked on kind with `t014-contrib`).

## M8: The L480, docs, close

### T025: L480 measurements and live re-runs

- **Do:**
  - Install the spec-030 build as the L480's service (back up the store
    and binary first, as for spec 029).
  - Measure against `main`:
    - idle memory and CPU, collection on;
    - one sample's CPU and wall time with 50 Deployments (seeded);
    - store size on a simulated year (a generator writes 13 months of
      rows through the real store functions);
    - median times of a Project's 30-day analysis and an Application's
      90-day insights.
  - Re-run criteria 9, 11, 15, 17 and 23 live on the L480.
- **Files:** `profiles/edge-1/bench/results/2026-12-xx-spec030-cost/`
  (`summary.md`, `result.json`, the scripts);
  `specs/030-cost-and-delivery-insights/verification.md`.
- **Verify:**
  - criterion 33's four numbers are recorded against their targets
    (under 50 ms CPU, under 100 ms wall, under 25 MB, under 200 ms);
  - any miss is fixed or accepted as an RP by the user;
  - the live re-runs PASS.
- **Done as** (2026-12-06; `verification.md`, the results in
  `profiles/edge-1/bench/results/2026-12-06-spec030-cost/`):
  - Store 10.8 MB, queries 151 and 21 ms, sample wall 90 ms: met. Sample
    CPU 73 ms (RP-165) and idle memory +4.9 MiB (RP-166): accepted by
    the user, to be optimised later.
  - Fixed on the way: the sampler lists from the watch cache
    (`6af361b`). New: `cmd/bench-cost` (outside the planned files).
  - Criteria 9, 11, 15, 17 and 23 pass live; spec 030 is the L480's
    service.

### T026: Docs [A]

- **Do:**
  - ADR 0028 final.
  - `operations.md`: a Cost and delivery section, replacing "later".
  - `resource-model.md`: the three kinds and the tables.
  - `authorization.md`: the actions.
  - `cli-and-mcp.md`.
  - `build-vs-adopt.md`: cost and delivery built, OpenCost rejected,
    plain SVG charts.
  - The risk register: RP-A to RP-G, numbered (RP-149 is taken by
    T006's node-link rule).
  - docs-keeper, and its findings fixed.
- **Files:** the docs named above; `docs/risk-register.md`.
- **Verify:** docs-keeper reports no drift, and its findings are fixed.
- **Done as** (2026-12-06):
  - ADR 0028 Accepted, with T025's measured figures; `operations.md`'s
    "Cost and delivery insights" section (with the watch-cache note and
    the figures); the three kinds and tables in `resource-model.md`; the
    read routes in `authorization.md`; `build-vs-adopt.md`.
    `cli-and-mcp.md` was already current (T020's catalogue).
  - The plan's RP-A to RP-G: A is RP-165, C RP-157, D RP-152, F RP-164;
    B and E are RP-168, G is RP-169 (new).
  - docs-keeper: no drift. Its one suggestion (RP-152 doesn't mention
    the watch cache) is applied.

### T027: Close the spec

- **Do:**
  - Merge `main` into `spec-030`.
  - Write `verification.md`'s summary: criteria 1–36, each PASS with
    where.
  - Rewrite epic #71 as DONE.
  - Check every task issue is closed.
  - Open the PR (`Closes #71`, as Yasindu007).
  - Ask the user before merging.
- **Files:** `specs/030-cost-and-delivery-insights/verification.md`,
  `docs/PROGRESS.md`.
- **Verify:** every criterion is PASS or accepted by the user, CI is
  green, and the PR is open and waiting for the user's word.
- **Done as** (2026-12-07): `main` (`4c40516`) merged into `spec-030`;
  `verification.md`'s summary has all 36 criteria PASS. Live checks on
  kind filled the last gaps: criterion 7's expense half (an expense on a
  gone node UID, then relinked), promotion and rollback (22), a change
  failure and its recovery (26, 27), and the audit rows (18, 32).
  Criterion 13 (a shared claim) is unit-tested only, because no
  Component can declare a volume in v1. Task issues #453–#478 closed;
  epic #71 rewritten as DONE.
