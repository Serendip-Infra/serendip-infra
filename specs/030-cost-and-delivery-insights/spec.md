# Spec 030: Cost and delivery insights

Status: Draft 1, 2026-12-05. Waiting for the user's review.

Epic #71. Spec 020 left both features out ("Cost analysis and delivery
insights (DORA)"). The PRD's Phase 6 is "application platform depth".
`operations.md` lists Cost/FinOps under "later", not designed yet.

This spec answers two questions a team asks about its own platform:
- **What does each thing cost to run?** Per Deployment, Component,
  Application, Project and Environment, plus the platform's own share
  and what sits idle.
- **How well do we deliver?** The DORA metrics per Application and
  Environment.

## The references (checked 2026-12-05)

- **Azure Cost Management:**
  - Cost analysis at a scope (subscription, resource group), grouped by
    resource, resource group or tag, over a chosen period, with
    daily/monthly granularity.
  - **Budgets:** at a scope, with threshold alerts (actual and
    forecast) sent to action groups.
  - A month-end forecast.
  - Roles: Cost Management Reader and Cost Management Contributor.
  - Serendip mirrors all of this: a Project is the scope, and
    notification channels are the action groups.
  - Not yet checked against learn.microsoft.com; the plan does that.
- **OpenCost (CNCF):** allocates container cost per hour as the larger
  of the request and the usage, prices on-prem nodes from a
  custom price sheet (CPU core-hour, RAM GB-hour, storage GB-hour), and
  reports idle cost as its own `__idle__` line.
  - **Not adopted:** it **requires Prometheus**. Serendip only has
    Prometheus inside the optional observability package, and its
    footprint isn't published. Cost has to work without that package.
  - **Taken from it:** the price sheet, the allocation rule, and idle as
    its own line.
- **OpenChoreo 1.3:** its docs list "delivery and cost insights" as a
  swappable capability. No cost or DORA plugin, API or data source was
  found in the open-source repo. So there's nothing to integrate, and
  Serendip builds its own.
- **WSO2 Choreo (the commercial product) Delivery Insights:**
  - It shows deployment frequency and lead time by default.
  - MTTR and change failure rate need incident data.
  - Serendip already has incident data (spec 028).
- **DORA** (dora.dev, checked):
  - change lead time (commit to production);
  - deployment frequency;
  - failed deployment recovery time;
  - change fail rate;
  - deployment rework rate (added in 2024).
  - Since 2024, DORA groups teams into performance clusters, not fixed
    bands, so the thresholds vary from year to year.

## Problem

- **Cost:** a person running Serendip can't see what their workloads
  cost, even though it's their own hardware.
  - On one 8–16 GB node, a heavy Component crowds out the others. A
    Project that requests 3 GiB it never uses blocks the next install.
  - The packages page states each package's cost (spec 022) for
    packages only. Nothing does this for workloads.
  - In a small business the hardware, power and time have a price.
    "Which Project costs what" is the first question when someone pays
    for it.
- **Delivery:** the data to measure delivery is already there, but
  nobody adds it up:
  - deploys, promotions and rollbacks are in the audit log, which has no
    retention yet, so it keeps everything;
  - builds with their commits (spec 022);
  - Incidents with open and resolve times, and their affected resources
    (spec 028).

## Scope

### In

1. **A price sheet** (OpenCost's custom pricing; Azure: the rates a
   cost analysis applies). This is a singleton at `/`, written by an
   Owner:
   - a currency (an ISO 4217 code; shown, never converted);
   - a price per CPU core-hour, per GiB-hour of memory and per
     GiB-month of persistent storage.
   - **A helper derives the prices from the hardware.** The person
     enters a purchase price, a lifetime in months, the power draw and
     an electricity price. Serendip shows the prices that follow and
     how it got them, and stores the prices only.
   - **With no price sheet,** everything shows in resource units
     (core-hours, GiB-hours), not money. Nothing is guessed.
2. **Allocated cost, per hour, per Deployment.** For each hour, take
   the CPU and memory requests of its running pods. Where the
   observability package is installed, take the larger of the request
   and the measured use, as OpenCost does. Add the persistent volumes it
   claims, at their claimed size.
   - **Three more lines** make the total match the node:
     - **platform:** Serendip's own namespaces and the installed
       packages;
     - **idle:** the node's capacity that nothing requested;
     - **unattributed:** pods outside both, such as things installed by
       hand.

     The lines add up to the node's capacity times the hours (constitution
     6: nothing is hidden).
   - **Gaps are shown.** Hours when `serendipd` wasn't running are
     counted as missing, never filled in.
3. **Stored history:** a daily row per Deployment and per line, kept
   for 13 months (Azure Cost Management's span), in the existing SQLite
   store.
   - Today's hours stay in memory, rolled up as they finish.
   - This is a fixed, small table, not a time-series store
     (constitution 10). The plan sizes it.
4. **Cost analysis** (Azure: cost analysis). For a scope (the platform,
   a Project, an Application, an Environment) and a period (a month, the
   last N days, or two dates):
   - totals;
   - a breakdown by Project, Application, Component, Environment or
     line;
   - daily points;
   - **requested vs used** per Deployment where the observability
     package gives use. This is a fact, not a recommendation to resize.
   - **A month-end forecast:** a straight line from the month so far,
     labelled as one.
   - The answer always says which hours are missing and whether the
     cost is money or units.
5. **Budgets** (Azure: budgets). A budget is owned by a Project (or set
   at the platform), with:
   - a monthly amount;
   - thresholds in percent, each on the actual cost or the forecast;
   - notification channels (spec 024's channels are Azure's action
     groups).

   Crossing a threshold notifies once per threshold per month, and the
   budget's status shows its current spend. A budget never stops or
   scales anything.
6. **Delivery insights (DORA),** per Application or Project, for one
   Environment and a period. All four come from records Serendip
   already has:
   - **Deployment frequency:** successful deploys of a new release into
     the Environment (first deploys, promotions, rollbacks; changes
     that only edit overrides aren't counted), per day or week.
   - **Change lead time:** for each release that reached the
     Environment, from its change to running there:
     - **Built from source:** the change is the commit's time.
       Spec 022's Build records the commit, so the build records the
       commit's time too.
     - **An image:** no commit is known, so the change is the
       release's creation, labelled as such.

     Shown as the median and the 90th percentile.
   - **Change fail rate:** the share of deploys that failed. A deploy
     **failed** if either:
     - it was rolled back from, or it never became Ready before the
       next deploy replaced it;
     - an Incident affecting that Component in that Environment opened
       while that release ran (spec 028's affected resources).
   - **Failed deployment recovery time:** for each failed deploy, from
     the failure (the deploy, or the Incident opening) to the next
     deploy that ran Ready, or to the Incident's resolve. Median.
   - **Which Environment:** the person picks one. By default it's the
     last Environment in the Project's pipeline, or the only one.
   - Every number links to the records it was counted from (the deploys
     and Incidents), as spec 029's reports cite theirs.
7. **Permissions** (Azure RBAC, ADR 0014):
   - **Read:** reading cost and insights at a scope needs read on that
     scope. Azure's Reader can read cost too.
   - **Write:**
     - the price sheet: Owner at `/`;
     - budgets: Contributor or Owner on the budget's scope.
   - **A Project's reader sees** its own lines only. The platform, idle
     and unattributed lines are shown at `/` only.
   - **Built-in Cost Management Reader and Contributor roles,**
     mirroring Azure, only if the plan finds a scope that needs cost
     without the rest of Reader. The plan decides.
8. **Interface parity** (constitution 7):
   - **API:** routes for the price sheet, cost analysis, budgets and
     insights.
   - **CLI:** `serendip cost …` and `serendip insights …`.
   - **MCP:** read tools for cost and insights, so spec 029's runners
     can cite them.
   - **Console:**
     - a Costs page (platform and Project), with the price-sheet helper
       for Owners and budgets;
     - an Insights card on Application and Project pages;
     - a cost line on a Deployment's page.

   Every screen shows its API equivalent, as the console does today.
9. **Measured:** `serendipd`'s idle memory and CPU with the hourly
   collection on, the daily table's size after a year of a busy
   Project (simulated), and a cost analysis's response time on the L480.

### Out

- **OpenCost or any new in-cluster component.** The collection runs in
  `serendipd`.
- **Cloud billing, currency conversion, invoices, chargeback exports**
  (CSV may come later), and **per-node prices** (one price sheet for the
  whole platform in v1).
- **Rightsizing recommendations and FinOps agents** (Azure Advisor).
  Requested vs used is shown, and acting on it is the person's call. A
  later spec can make them spec 029 recommendations.
- **DORA performance bands or clusters.** DORA no longer publishes fixed
  thresholds. Serendip shows the numbers and their trend, never a rating.
- **Deployment rework rate.** It needs a deploy to be marked as planned
  or unplanned, which nobody records today.
- **Lead time from the first commit of a change** (a pull request's
  first commit). v1 uses the built commit's time.
- **Egress and network cost.**
- **Retention of the audit log** (RP-003, its own spec). Insights read
  what it keeps.

## Affected resources and capabilities

- **New kinds** (`core/resource`):
  - `PriceSheet` (a singleton at `/`);
  - `Budget` (owned by a Project, or platform-wide).
  Both are audited like every write.
- **New core logic**, with no product names:
  - the hourly allocation and the daily rollup;
  - the cost query;
  - the budget evaluator, which reuses spec 024's delivery;
  - the DORA computation over audit rows, Deployments, Builds and
    Incidents.
- **Providers:**
  - the Kubernetes side reads pods' requests, volumes and node capacity;
  - the observability provider adds a use query, but only when the
    package is installed;
  - the build provider records the commit's time.
- **The store:** the daily cost table, and a migration.
- **Authorization:** new actions for the price sheet, budgets, and
  cost reads; possibly the two built-in roles (In 7).
- **The API, CLI, MCP and console** (In 8).
- **Docs:**
  - `operations.md` (a Cost and delivery section, replacing the "later"
    line);
  - `resource-model.md`;
  - `authorization.md`;
  - `cli-and-mcp.md`;
  - an ADR;
  - `build-vs-adopt.md` (OpenCost rejected);
  - the risk register.

## Acceptance criteria

Run on a real cluster (kind, then the L480) unless a unit test is named.

1. **Units with no price sheet.** With no price sheet, a Project's cost
   analysis shows core-hours and GiB-hours and says it has no prices.
   With one, it shows money in the sheet's currency.
2. **The helper's arithmetic.** It turns a purchase price, lifetime,
   power draw and electricity price into the three prices, and shows the
   working (unit test, table-driven).
3. **Allocation matches requests.** A Deployment with known requests and
   replicas, run for 3 hours, is allocated exactly requests × hours,
   within one collection's rounding (kind).
4. **Use counts when higher.** With the observability package, a
   Deployment that uses more CPU than it requests is allocated its use
   for those hours, and the analysis shows requested vs used.
5. **The lines add up.** For a day, the sum of the Deployments,
   platform, idle and unattributed lines equals the node's capacity ×
   the hours collected (unit test, and on kind).
6. **Gaps are honest.** With `serendipd` stopped for an hour, that hour
   is reported missing in the analysis, and nothing is filled in.
7. **Scope and permission.** A Project reader sees their Project's cost
   and none of another's. The platform, idle and unattributed lines are
   refused below `/`. Writing the price sheet as a non-Owner is refused
   (403).
8. **The forecast is labelled.** A month-end forecast exists from the
   second day of the month and is labelled as a straight-line estimate.
9. **Budgets notify once.** A budget with an 80% actual threshold
   notifies through its channel once when crossed, not again that
   month. A forecast threshold notifies when the forecast crosses it.
   Its status shows spend.
10. **Deployment frequency.** Seeded deploys, a promotion and a
    rollback (plus an override-only edit that isn't counted) give the
    expected count per day for the chosen Environment (unit test over
    seeded records, then live on kind).
11. **Lead time.**
    - A built Component's release counts from its commit's time.
    - An image Component's release counts from its release's creation,
      labelled as such.
    - The median and the 90th percentile are right (unit test, then one
      live build on kind).
12. **Change fail rate and recovery time.**
    - A rollback marks a deploy failed.
    - So does an Incident on that Component and Environment while its
      release ran.
    - An unrelated Incident doesn't.
    - Recovery time runs to the next Ready deploy or the Incident's
      resolve (unit test, then live on kind).
13. **Every number cites its records.** Each insight's deploys and
    Incidents are listed and linked. The reader sees only what they may
    read.
14. **Parity.** Every read and write in criteria 1–13 works through the
    API, the CLI and (reads) MCP, and the console shows it with its API
    equivalent.
15. **Light enough.** `serendipd`'s idle memory and CPU on the L480 with
    collection on are within noise of `main`, or the difference is an
    accepted RP. A year of daily rows for 50 Deployments stays under a
    stated size. A Project's 30-day analysis answers in under a stated
    time on the L480. The plan sets both numbers.
16. **Audited.** Price sheet and budget writes are in the audit log with
    who, what, when and through which interface. Budget notifications
    are recorded on the budget.
