# Spec 030: Cost and delivery insights

Status: Draft 2, 2026-12-05. Waiting for the user's review.

Epic #71. Spec 020 left both features out ("Cost analysis and delivery
insights (DORA)"). The PRD's Phase 6 is "application platform depth".
`operations.md` lists Cost/FinOps under "later", not designed yet.

This spec answers two questions a team asks about its own platform:
- **What does it cost to run?** That covers the whole platform
  (hardware, electricity, internet, upkeep) and each Project's share of
  it: Deployments, Components, Applications and Environments.
- **How well do we deliver?** The DORA metrics per Application or
  Project, for one Environment.

## Revisions

- **Draft 2 (2026-12-05),** after a critical review. The user's
  decision: **self-hosted only, no SaaS for now.**
  - **The cost model has three layers:**
    - resource units (measured);
    - expenses (entered);
    - money (derived).

    Draft 1's single price sheet is replaced by **expense records**:
    hardware (amortized), electricity, internet, maintenance and other
    costs. Each is linked to a node or shared.
  - **Accounting reconciles on requests, per resource.** Measured use is
    shown beside the requests, never charged. This removes Draft 1's
    contradiction between "the larger of request and use" and "the
    lines add up to capacity".
  - **Shared costs stay at `/`.** They're never spread to Projects.
  - **Every number is labelled measured, entered, estimated or
    unavailable.** Partly priced reports are allowed and say so.
  - **History is kept by ID,** with name snapshots, so deletes and
    renames don't rewrite it.
  - **Collection is defined:** UTC hours, idempotent, with gaps counted.
  - **Budgets have a data-quality state.**
  - **The DORA metrics are redefined precisely.**
    - Deploy failures and Incidents are separated: an Incident during
      a release is context, not a failure.
    - Recovery is two metrics.
    - Lead time uses the commit time only.
    - A small delivery record is added, because Serendip doesn't keep
      when a deploy became Ready.
- **Draft 1 (2026-12-05):** first draft.

## The references (checked 2026-12-05)

- **Azure Cost Management:**
  - cost analysis at a scope, grouped by resource or tag, over a
    period;
  - **budgets** with actual and forecast thresholds sent to action
    groups;
  - a month-end forecast.

  Serendip mirrors this. The plan checks the details against
  learn.microsoft.com.
- **OpenCost (CNCF):**
  - It prices on-prem nodes from a custom price sheet.
  - It reports idle cost as its own line.
  - **Not adopted:** it requires Prometheus, which Serendip only has
    inside the optional observability package. Cost has to work
    without that package.
  - **Taken from it:** idle as its own line, and pricing per node-hour.
- **OpenChoreo 1.3:** its docs list "delivery and cost insights" as
  swappable, but the open-source repo has no cost or DORA plugin, API or
  data source. There's nothing to integrate.
- **DORA** (dora.dev):
  - change lead time (commit to production);
  - deployment frequency;
  - failed deployment recovery time;
  - change fail rate;
  - deployment rework rate (2024).

  Since 2024, DORA uses performance clusters, not fixed bands.

## Problem

- **What an install costs isn't visible.**
  - A self-hosted Serendip costs money: hardware bought and wearing
    out, electricity, an internet subscription, repairs.
  - On one 8–16 GB node, a Project that requests 3 GiB it never uses
    blocks the next install. Nothing shows who holds what.
  - The packages page states each package's cost (spec 022) for
    packages only. Nothing does this for workloads.
- **The delivery data is there, but nobody adds it up.**
  - Builds record their commits (spec 022).
  - Deploys, promotions and rollbacks are in the audit log.
  - Incidents have open and resolve times (spec 028).
  - What's missing: when a deploy became Ready, and the commit's time.

## The model

Three layers, never mixed:

1. **Resource units: measured.** For each UTC hour and each node,
   per resource (CPU cores, memory GiB, storage GiB):
   - **Capacity:** the node's physical resources.
   - **Reserved:** capacity minus Kubernetes' allocatable, the part
     held back for the OS and kubelet.
   - **Requested,** split by holder:
     - each **Deployment** (its pods' requests);
     - **platform** (Serendip's namespaces and installed packages);
     - **unattributed** (any other pod).
   - **Idle:** allocatable minus everything requested.
   - The scheduler never places requests beyond allocatable, so idle is
     never negative. For CPU and memory, the lines add up exactly to
     capacity:

     ```
     capacity = reserved + Σ Deployments + platform + unattributed + idle
     ```

     If a pod placed around the scheduler ever pushes requests past
     allocatable, that hour is flagged as overcommitted and its idle
     reads 0 with the excess stated. The excess is never silently
     absorbed into idle.

   - **Used** (only with the observability package): each Deployment's
     average measured use. It's shown beside the request, **never
     charged**. Use above the request is shown as overcommit.
   - **Storage:** each holder's claimed volume sizes. The node's disk
     capacity is shown as a fact but isn't reconciled, because
     local-path doesn't enforce claims (spec 032's Longhorn reports
     usable capacity and can revisit this). Storage isn't priced
     separately in v1: the disk is part of the node's hardware cost.
2. **Expenses: entered by an Owner, platform-wide.** Each record has a
   name, a category, a class and an amount:
   - **Categories:** compute hardware, network equipment, power
     equipment, internet, electricity, maintenance, other.
   - **Class:** CAPEX or OPEX.
   - **Amount, one of:**
     - **one-time:** a purchase price, a date, a lifetime in months
       and an optional salvage value. It's **amortized straight-line**
       over the lifetime, starting the month it was bought. Reports use
       only the amortization, never the purchase price as well, so it's
       never double-counted. After its lifetime it adds nothing and is
       shown as fully depreciated.
     - **recurring:** a monthly amount, from a date and optionally
       until one. This covers an internet subscription, a data package
       or a support contract.
   - **Optionally linked to a node** (by its Kubernetes node name).
     Linked compute hardware is that node's cost. Anything not linked is
     **shared infrastructure**: a switch, a UPS, the internet, repairs
     not tied to a node.
   - **Electricity, per node:** the person enters the node's average
     draw in watts (an **estimate**, labelled as one), and the settings
     hold a price per kWh. A node's electricity per hour is watts ÷ 1000
     × price. Measured power is out of v1.
   - **A currency** (an ISO 4217 code; shown, never converted).
3. **Money: derived at query time** from the units and the expenses:
   - **A month's amount per hour** is that month's amount ÷ the hours in
     that UTC month.
   - **A node's cost per hour** is its linked hardware's amortization
     plus its electricity.
   - **That cost is split between CPU and memory** by a weight in the
     settings (default 50/50, shown wherever money is). Each resource's
     share is divided over every line in proportion to its share of
     capacity: reserved and platform go to the platform line, idle to
     idle.
   - **Shared infrastructure** is its own line. It's **never spread**
     to Projects in v1, and it's shown only at `/`.
   - **Total platform operating cost** = Σ node costs + shared
     infrastructure. Every hour's lines add up to it exactly. Amounts
     are kept in integer millionths of the currency and rounded to two
     places only for display. Any rounding remainder goes to idle and is
     stated.
   - **Prices come from the expenses as they are now.** Expenses carry
     their own dates, so correcting one re-prices its months, and the
     edit is audited. Nothing stores a separate price list.
   - **Labels:** units are *measured*, expense amounts *entered*,
     electricity and forecasts *estimated*. Anything without the data it
     needs is *unavailable*, never zero:
     - a node with no linked hardware is unpriced;
     - electricity is unavailable with no watts or no kWh price;
     - a category with no records shows "none recorded".

     A report that is partly priced says what share of its hours have
     prices.

## Scope

### In

1. **Collection** in `serendipd`, with no new component and no new
   database:
   - **Sampling:** every 5 minutes, read pods' requests, volume claims,
     and node capacity and allocatable.
   - **Hourly rows:** at each UTC hour's end, write one row per node and
     holder in **one transaction**. The unique key is (hour, node,
     holder), so writing a window twice changes nothing.
   - **Coverage:** each hour records how many samples it had (for
     example 12 of 12). An hour lost to a restart is partly covered or
     missing, never filled in.
   - **Use:** one query an hour, only when the observability package
     is installed.
   - **Rollup and retention:** hourly rows are kept 35 days, then rolled
     up into daily rows (the same unique-key rule), which are kept 13
     months (Azure's span).
2. **Stable history.** Each row stores the holder's **IDs**: Deployment,
   Component, Application, Environment, Project. It also stores their
   **names as they were that hour**.
   - Reports group by ID.
   - A deleted or renamed holder keeps its history, shown with its last
     name and a "deleted" mark.
   - Current metadata never rewrites past rows.
3. **Cost settings and expenses** (the model, layers 2 and 3).
   - **Cost settings** are a singleton at `/`: currency, price per kWh,
     the CPU/memory weight, each node's watts.
   - **Expenses** are a kind at `/`.
   - **Writes** are Owner at `/`. **Deletes** go through an Approval, as
     every delete does.
4. **Cost analysis** (Azure: cost analysis). It takes a scope (`/`, a
   Project, an Application, an Environment) and a period (a month, the
   last N days, or two dates), and gives:
   - totals, a breakdown and daily points;
   - units always, and money where it's priced;
   - each number's label;
   - coverage (hours observed, hours priced).
   - **At `/`:**
     - every line: Deployments by Project, platform, unattributed,
       idle, shared infrastructure, total;
     - the expenses behind the money;
     - each node's capacity and use.
   - **Below `/`:** only the scope's own Deployments' units and money.
5. **Requested vs used**, per Deployment, where use is measured. Shown
   as a fact (and overcommit as a fact), with no resizing advice.
6. **Forecast,** labelled an estimate. It's this month's observed cost
   per observed hour, times the month's hours. It's shown only when the
   data-quality state allows (item 7).
7. **Budgets** (Azure: budgets).
   - **Owned by** a Project (its Deployments' cost), or set at `/` (the
     total platform operating cost).
   - **Settings:** a monthly amount in the settings' currency;
     thresholds in percent, each on actual or forecast; notification
     channels (spec 024's channels are Azure's action groups).
   - **Data-quality state:**
     - **complete:** at least 95% of the month's hours so far observed
       and priced;
     - **partial:** below 95%. The actual is shown "at least …", and a
       forecast still runs, labelled partial;
     - **insufficient:** fewer than 24 observed hours this month, or
       nothing priced. There's no forecast, and forecast thresholds
       don't fire.
   - **Notifying:**
     - An actual threshold fires on the observed actual (a lower bound,
       so the crossing is real).
     - Each threshold notifies once a month, recorded on the budget.
     - A budget never stops or scales anything.
8. **A delivery record.** The Deployment reconciler writes one per
   deploy:
   - Deployment, Environment, Component, release, and the build and
     commit when there is one;
   - its **kind**:
     - `initial`: the first release in that Environment for that
       Component;
     - `newRelease`: a release new to the Environment;
     - `promotion`: through `…/promote`, new to the Environment;
     - `rollback`: a release that ran there before;
     - `redeploy`: the same release, such as an override-only edit;
   - `requestedAt`, then one of:
     - `readyAt`: all replicas available on the new release;
     - `failedAt`: not Ready within the deadline (default 15 min);
     - `supersededAt`: replaced before Ready.
   - It's kept 13 months, like daily cost rows.
   - **Earlier deploys** are rebuilt from the audit log where it has
     them, as `requestedAt` and kind only. Without a ready time they
     don't count toward the metrics, and the answer says from when the
     metrics are complete.
9. **The commit's time.** A build records the built commit's
   **committer date**, normalized to UTC. Builds made before this spec,
   and image Components, have none.
10. **Delivery insights (DORA).** Per Application or Project, for one
    Environment and a period:
    - **Which Environment:** the person picks one. By default it's the
      last Environment in the Project's pipeline, or the only one.
    - **Counted deploys:** `initial`, `newRelease` and `promotion`.
      Rollbacks and redeploys are shown beside them, not counted.
    - **Deployment frequency:** counted deploys that reached
      `readyAt` in the period, per day and per week.
    - **Change lead time:**
      - For each counted deploy that became Ready, the time from its
        commit's committer date to `readyAt`.
      - A promotion carries its release's commit, so each Environment
        has its own lead time.
      - Deploys with no commit time are excluded and counted as
        "without a commit time"; no other time stands in for one.
      - Shown as the median and the 90th percentile (nearest rank). With
        fewer than 5 values, the values are listed instead.
    - **Change fail rate:**
      - **Failed:** a counted deploy that hit `failedAt` or
        `supersededAt`, or that became Ready and was then rolled back (a
        `rollback` in the same Environment and Component before the next
        counted deploy).
      - **The rate** is failed ÷ (counted deploys that finished in the
        period: Ready, failed or superseded).
      - Hotfixes can't be told apart from ordinary releases, so they
        aren't detected (Out).
    - **Failed deployment recovery time:** for each failed deploy, from
      its `requestedAt` to the next deploy of that Component in that
      Environment to reach `readyAt` (any kind, a rollback included).
      Median.
    - **Incident resolution time, a separate metric:** for Incidents
      that affect the scope's Components in that Environment, from
      `openedAt` to `resolvedAt`. Median. Incidents still open are
      counted as open.
    - **Context, not a metric:** for each counted deploy, the Incidents
      opened while its release ran there. It's labelled "during, not
      caused by", and it never changes the fail rate.
    - **Evidence:** every number lists and links its delivery records,
      Builds and Incidents. Only records the reader may read are counted
      or listed, so two readers can see different numbers. That's
      stated, and nothing says what was left out.
11. **Permissions** (Azure RBAC, ADR 0014; no new built-in roles):
    - reading cost and insights at a scope needs read on the scope;
    - cost settings and expenses: Owner at `/` to write, read at `/` to
      read;
    - budgets: Contributor or Owner on their scope.
12. **Interface parity** (constitution 7):
    - **API:** routes for cost settings, expenses, cost analysis,
      budgets, delivery records and insights.
    - **CLI:** `serendip cost …` and `serendip insights …`.
    - **MCP:** read tools for cost and insights, so spec 029's runners
      can cite them.
    - **Console:**
      - a **Costs page at `/`:** lines, nodes, expenses, the CPU/memory
        weight and its effect, platform budgets;
      - a **Costs tab on a Project**, with its budgets;
      - cost cards on Application, Environment and Deployment pages;
      - an **Insights card** on Application and Project pages.

      Every screen shows its API equivalent.
13. **Measured on the L480** (targets in criterion 25).

### Out

- **SaaS** (the user, 2026-12-05: no SaaS for now). Nothing here
  assumes one.
  - Shared and infrastructure costs exist only at `/`. Below `/`, a
    reader sees their scope's own Deployments.
  - If a hosted offering is ever planned, it needs its own PRD change
    and ADR (deployment model, tenancy, metering, billing). A provider's
    view would then be `/`, and this boundary holds.
- **OpenCost, Prometheus as a requirement, any new in-cluster
  component or database.**
- **Cloud billing imports, currency conversion, invoices, chargeback
  exports, an asset register** beyond expense records, and **replacement
  planning.**
- **Measured power** (smart plugs, RAPL). Electricity is an estimate
  from entered watts.
- **Per-workload network or data cost.** Nothing measures it per
  workload, so internet and data packages are recurring shared expenses.
- **Spreading shared costs over Projects.**
  - Any rule for it is arbitrary.
  - It would let a Project infer the platform's total cost.
  - It can come later as an opt-in allocation rule.
- **Pricing storage separately.** The disk's cost is in the node's
  hardware cost. Revisit with Longhorn (spec 032).
- **Rightsizing advice and FinOps agents.**
- **DORA performance bands, deployment rework rate, hotfix detection,
  and lead time from a change's first commit.** Lead time for image
  Components needs a commit time Serendip doesn't have.
- **Audit-log retention** (RP-003, its own spec).

### Who sees what

| What | Owner at `/` | Reader at `/` | Contributor on a Project | Reader on a Project |
|---|---|---|---|---|
| Expenses and cost settings | read, write | read | no | no |
| Platform, unattributed, idle, shared lines; node capacity | read | read | no | no |
| Total platform operating cost | read | read | no | no |
| Every Project's Deployment costs | read | read | own Project | own Project |
| Requested vs used | read | read | own Project | own Project |
| Budgets at `/` | read, write | read | no | no |
| Budgets on a Project | read, write | read | read, write | read |
| Delivery insights and records | read | read | own Project | own Project |

A Project reader sees the per-unit rates their cost was priced at, so
the cost can be explained. Rates show neither the expenses nor any other
Project's use.

## Affected resources and capabilities

- **New kinds** (`core/resource`), audited like every write:
  - `CostSettings` (a singleton at `/`);
  - `Expense` (platform-wide);
  - `Budget` (owned by a Project, or platform-wide).
- **New store tables:** cost rows (hourly and daily) and delivery
  records. They're written only by `serendipd`, are read through their
  own routes, and have no generic write route.
- **New core logic, with no product names:**
  - sampling and rollup;
  - amortization and pricing;
  - the cost query;
  - the budget evaluator (reusing spec 024's delivery);
  - delivery classification and the DORA computation.
- **Providers:**
  - Kubernetes reads pods, claims, and node capacity and allocatable;
  - the observability provider adds a use query (when installed);
  - the build provider records the committer date;
  - the Deployment reconciler writes delivery records.
- **Docs:**
  - `operations.md` (a Cost and delivery section, replacing "later");
  - `resource-model.md`;
  - `authorization.md`;
  - `cli-and-mcp.md`;
  - an ADR;
  - `build-vs-adopt.md` (OpenCost rejected);
  - the risk register.

## Acceptance criteria

Run on kind, then the L480, unless a unit test is named. The unit tests
are table-driven.

**Expenses and pricing**
1. **Amortization** (unit test). A purchase of 600 over 24 months with
   no salvage adds 25 a month. With 120 salvage it adds 20 a month. It
   adds nothing before its date and nothing after its lifetime. A report
   never adds the purchase price as well.
2. **Electricity** (unit test). 15 W at 0.20 a kWh is 0.003 an hour.
   It's labelled estimated. With no watts or no kWh price it's
   unavailable, not zero.
3. **Recurring expenses** (unit test). An internet subscription of 30 a
   month is 30 ÷ that UTC month's hours an hour. It appears on the
   shared line at `/` and in no Project. A data package or an overage
   entered as an expense does the same.
4. **The split and the total** (unit test). For a priced hour, the
   lines add up to the node costs plus shared infrastructure exactly, in
   millionths. Changing the CPU/memory weight moves money between
   Deployments but never changes the total.
5. **Partial and missing.**
   - With no expenses, every report is units only and says why.
   - With one of two nodes priced, the report shows money for that
     node's hours, units for the other's, and the share of hours priced.
   - A category with no records reads "none recorded".

**Accounting**
6. **Capacity reconciles** (kind). For a sampled hour, per resource,
   reserved + Deployments + platform + unattributed + idle = capacity,
   and idle ≥ 0.
7. **Requests are charged, use is shown** (kind, with observability). A
   Deployment using more CPU than it requests is charged its request.
   The analysis shows its use and marks the overcommit.
8. **Attribution** (kind). A Deployment with known requests and
   replicas, running 3 full hours, has exactly requests × 3 hours.
9. **History survives** (kind). Delete a Deployment, rename its
   Application, then delete its Project (through Approvals). The earlier
   days still show the same units and money, grouped under the old IDs,
   with their last names and marked deleted.
10. **No double counting** (unit test and kind).
    - Writing an hour's window twice leaves one row.
    - Killing `serendipd` mid-hour and restarting it gives a partly
      covered hour (its sample count shown) and no duplicate.
    - An hour with `serendipd` stopped is missing and shown as missing.
11. **Rollup** (unit test). Rolling up hourly rows into daily rows
    keeps the units and coverage exactly. Re-running it changes nothing.

**Scope and permission**
12. **Project isolation.** A Project reader sees their Deployments'
    units, money and rates. They see none of another Project's, nothing
    at `/` (platform, idle, unattributed, shared lines, node capacity,
    expenses), and no total. Each is checked as a 403 or as an absence
    from the answer.
13. **Writes.** A non-Owner writing cost settings or an expense gets
    403. An expense delete goes through an Approval.

**Budgets**
14. **Notifies once.** An 80% actual threshold notifies through its
    channel once when crossed, and not again that month.
15. **Data quality** (unit test, then kind).
    - With 20 observed hours there's no forecast, and a forecast
      threshold doesn't fire (insufficient).
    - With 60% of hours observed, the actual reads "at least" and the
      forecast is labelled partial.
    - With full coverage the state is complete.
    - Missing hours never count as zero in the forecast.

**Delivery**
16. **Classification** (unit test over seeded records, then kind). A
    first deploy, a new release, a promotion, a rollback and an
    override-only edit are classified `initial`, `newRelease`,
    `promotion`, `rollback` and `redeploy`. Only the first three count
    toward frequency.
17. **Outcomes** (kind):
    - a good image reaches `readyAt`;
    - a bad image reaches `failedAt` after the deadline;
    - a deploy replaced before Ready reaches `supersededAt`.
18. **Lead time** (unit test, then one live build on kind).
    - A built release counts from its committer date in UTC; a commit
      with a +05:30 offset gives the same result as its UTC time.
    - An image Component's deploy is listed as "without a commit time"
      and is not in the median.
    - The median and the 90th percentile use the nearest rank, with the
      values listed below 5.
19. **Change fail rate** (unit test).
    - A rolled-back deploy and a deploy that never became Ready are
      failed.
    - A deploy with an Incident during its release, and no rollback, is
      not failed; its Incident shows as context.
    - The denominator counts only deploys that finished in the period.
20. **Two recovery metrics** (unit test). Deployment recovery runs from
    the failed deploy's `requestedAt` to the next Ready deploy.
    Incident resolution runs from `openedAt` to `resolvedAt`. They're
    reported separately, and an open Incident is counted as open.
21. **Evidence and permission.** Each number links its delivery
    records, Builds and Incidents. A reader who can't read a platform
    Incident doesn't see it, and it isn't counted for them.
22. **Earlier deploys.** Deploys rebuilt from the audit log appear with
    no ready time, aren't counted, and the answer states from when the
    metrics are complete.

**Parity, audit, cost of the feature**
23. **Parity.** Every read and write above works through the API and
    the CLI. Reads also work through MCP. The console shows each with its
    API equivalent.
24. **Audited.** Writes to cost settings, expenses and budgets are in
    the audit log with who, what, when and through which interface.
    Budget notifications are recorded on the budget.
25. **Light enough** (on the L480, against `main`):
    - **Memory:** idle memory with collection on is within noise of
      `main`, or the difference is measured and accepted as an RP.
      Spec 029's +1.4 MiB is the yardstick.
    - **Sampling:** a 5-minute sample costs under 50 ms of CPU. The
      hourly write takes under 100 ms. Both are measured with 50
      Deployments.
    - **Store size:** 13 months of daily rows plus 35 days of hourly
      rows for 50 Deployments on 2 nodes is under 25 MB. It's measured
      on a simulated year, with the estimate in plan.md.
    - **Query time:** a Project's 30-day cost analysis, and its
      insights over 90 days, each answer in under 200 ms (median) on
      the L480.
