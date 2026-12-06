# Spec 030: Cost and delivery insights

Status: Draft 2.2, 2026-12-05. Approved by the user on these terms ("Once these points are addressed, I approve moving to plan.md").

Epic #71. Spec 020 left both features out ("Cost analysis and delivery
insights (DORA)"). The PRD's Phase 6 is "application platform depth".
`operations.md` lists Cost/FinOps under "later", not designed yet.

This spec answers two questions a team asks about its own platform:
- **What does it cost to run?** That covers the whole platform
  (hardware, electricity, internet, upkeep) and each Project's share of
  it: Deployments, Components, Applications and Environments.
- **How well do we deliver?** Delivery insights aligned with DORA's
  metrics, per Application, for one Environment. They're
  aligned with DORA, not a complete DORA measurement (In 10 says what's
  missing).

## Revisions

- **Plan-review amendment (2026-12-05),** the user's decisions on
  plan.md. Spec behaviour is otherwise unchanged.
  - **The currency is fixed once any Expense or Budget exists.** A
    change is then refused (409), because conversion is out of scope.
  - **Node links are effective-dated:** an Expense's `nodeLinks` is a
    list of periods (name, UID, from, until).
    - A relink ends the open period and starts a new one.
    - Periods can't overlap.
    - A past period's node can't be changed.

    So history stays priced to the node it was linked to then.
  - **Estimated electricity stops when a node disappears.**
    - A node's watts estimate accrues only between the first and last
      time its UID was seen. Gaps where `serendipd` was down count,
      if the node was seen again after.
    - After its last sighting, there's no estimate.
    - Entered amounts (bills, recurring, one-off) and asset
      amortization continue until the Owner ends them.
  - New criteria 34–36 below.
- **Draft 2.2 (2026-12-05),** narrowly scoped, after the user's review
  of 2.1. Every earlier decision is kept.
  - **Forecast:** observed + estimated gaps (elapsed hours not
    observed, at the 28-day rate) + projected. A "future only" figure is
    given too.
  - **Expense types:**
    - asset (CAPEX, amortized), one-off, recurring and bill (all OPEX,
      never amortized);
    - the type decides the class;
    - only equipment can be an asset;
    - overlapping bills are refused.
  - **Kubernetes terms:** capacity, allocatable and non-allocatable.
    Overcommitment is its own quantity. Money follows **reconciled
    shares**, so allocated cost never exceeds a node's cost.
  - **Two failure measures:** the rollout failure rate
    (platform-observed, self-recovery included) and the change fail rate
    (DORA-aligned, interventions only).
  - **Application deployment frequency is counted in deployment days,**
    so many Components can't inflate it. Per-Component counts are shown
    beside it.
  - **A claim is counted once,** by its owner, not per mount.
  - **A node going away doesn't end its expenses.** They go to "hardware
    with no running node" until the Owner relinks or ends them.
    Unobserved hours keep their cost on their own line.
- **Draft 2.1 (2026-12-05),** after the user's review of Draft 2:
  - **Deployment model:** Serendip is meant to run both as **Serendip
    Cloud** (SaaS, operated by Serendip) and **self-hosted**. Self-hosted
    is the priority, and SaaS is outside this spec's implementation. Its
    future requirements, and the boundary this spec keeps for it, are in
    "Serendip Cloud: future requirements".
  - **Sampling is time-weighted.** Each hour builds up in durable
    rows in the store, so a restart loses only the time it was down.
  - **Electricity is counted once:** an entered bill replaces the
    estimate for its month, never adds to it.
  - **A node link stores the node's Kubernetes UID,** so a replacement
    node with the same name doesn't inherit expenses. The move to
    stable Node identity in spec 031 is spelled out.
  - **Deploy outcomes:** ready, late-ready, failed, timed out and
    superseded. A superseded deploy isn't a failure in itself.
  - **Recovery starts at the failure event,** not at the request.
  - **"DORA-aligned", with its limitations stated.**
  - **The thresholds and the CPU/memory weight** are settings, with
    their reasoning. The weight is labelled an allocation policy.
  - **Storage:** units are reported, and the console says plainly that
    storage gets no cost of its own.
  - **Azure Cost Management and DORA** were checked against their
    official docs (see "The references").
- **Draft 2 (2026-12-05),** after a critical review. SaaS was left out
  of its scope (Draft 2.1 restates this as deferred, not ruled out).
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

- **Azure Cost Management** (checked against learn.microsoft.com,
  2026-12-05):
  - **Cost analysis** works at a scope (management group, subscription,
    resource group), grouped by resource, resource group, tag and so
    on, daily or monthly, with an accumulated view.
  - **The portal shows the last 13 months.** Serendip keeps 13 months.
  - **Forecast:** a time-series linear regression over a lookback of
    28 days (longer for longer forecasts). Azure recommends 90 days of
    history for a yearly forecast. Serendip uses a simpler straight line
    over the same 28-day lookback (In 6).
  - **Budgets:**
    - monthly, quarterly or yearly;
    - one to five thresholds of 0.01–1000%, actual or forecast;
    - email or action groups;
    - evaluated every 24 hours;
    - "resources aren't affected".
  - **Serendip's budgets:** monthly only, evaluated hourly (its data is
    hourly). Notifying once per threshold per month is Serendip's own
    rule, because Azure's page doesn't say.
  - **Plain Reader can read cost and budgets.** Cost Management Reader
    and Contributor exist for cost-only access. Serendip needs no new
    roles (In 11).
  - **Azure's open month is "estimated only"** and can change after it
    ends. Serendip's equivalents are coverage and the labels.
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
- **DORA** (dora.dev/guides/dora-metrics, checked 2026-12-05):
  - **Change lead time:** "from committed to version control to
    deployed in production".
  - **Deployment frequency:** "the number of deployments over a given
    period or the time between deployments".
  - **Change fail rate:** "the ratio of deployments that require
    immediate intervention following a deployment". No denominator is
    stated, and rollbacks and hotfixes aren't named.
  - **Failed deployment recovery time:** "the time it takes to recover
    from a deployment that fails and requires immediate intervention".
    No start or end event is given.
  - **Deployment rework rate:** "deployments that are unplanned but
    happen as a result of an incident in production".
  - **What this means for Serendip:**
    - The start and end events, and the denominator, are Serendip's own
      choices (In 10), stated as such.
    - DORA measures **one application or service at a time**, and
      warns against blending teams or comparing different applications.
      So Serendip's insights are per Application, and a Project shows
      its Applications side by side, never blended.
    - DORA's guide publishes no fixed bands. It says the metrics are for
      improving over time, not competing. Serendip shows numbers and
      trends only.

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
   per resource (CPU cores, memory GiB, storage GiB). Each is a
   **time-weighted** amount: a value observed at one sample holds until
   the next sample, and is integrated over that interval, clipped at
   the hour's edges. For example, 2 cores for 30 minutes and then 4 cores
   for 30 minutes is 3 core-hours. A change between two samples is seen
   at the next sample, so the resolution is the sampling interval (5
   minutes, so at most 5 minutes off per change). Time no sample
   covers is uncovered, never filled in.
   - **Capacity:** the node's `status.capacity`, what the kubelet
     reports the machine has: CPU cores and memory as the OS sees them.
     It isn't the installed hardware's nameplate (firmware-reserved
     memory, for example, isn't in it). Serendip calls it capacity,
     never "physical".
   - **Allocatable:** the node's `status.allocatable`. It's capacity
     minus kube-reserved, minus system-reserved, minus the hard eviction
     threshold. The scheduler places pods against this.
   - **Non-allocatable:** capacity minus allocatable, what Kubernetes
     holds back for the OS, the kubelet and eviction. (Draft 2.1 called
     it "reserved".)
   - **Requested,** split by holder:
     - each **Deployment** (its pods' requests);
     - **platform** (Serendip's namespaces and installed packages);
     - **unattributed** (any other pod).
   - **Idle:** allocatable minus everything requested, never below 0.
   - **Overcommitment,** a separate quantity outside the reconciliation:
     max(0, Σ requested − allocatable).
     - It's normally 0, because the scheduler admits pods only within
       allocatable.
     - It can only come from pods placed around the scheduler (a pod
       with `nodeName` set, or a static pod), or from allocatable
       shrinking under running pods.
     - When it's above 0, the hour is flagged, and every holder's request
       is shown as it was, alongside its **reconciled share**:
       request × allocatable ÷ Σ requested. Idle is 0. The scaling is
       stated, never silent.
   - **The reconciliation,** for CPU and memory, adds up exactly:

     ```
     capacity = non-allocatable + Σ reconciled shares (Deployments, platform, unattributed) + idle
     ```

     Reconciled shares equal requests whenever overcommitment is 0.

   - **Used** (only with the observability package): each Deployment's
     average measured use. It's shown beside the request, **never
     charged**. Use above the request is shown as "use above request".
     That's a different thing from overcommitment, and it's never part
     of the reconciliation.
   - **Storage:** claimed volume sizes, in GiB-hours. The node's disk
     capacity is shown as a fact but isn't reconciled, because
     local-path doesn't enforce claims (spec 032's Longhorn reports
     usable capacity and can revisit this).
     - **Each claim is counted once per hour,** whatever mounts it, at
       its requested size.
     - **It's attributed by the claim's own ownership** (its namespace
       and the platform's labels on it), not by which pods mount it.
       Several pods or Deployments mounting one claim never multiply it.
     - A claim whose owner can't be told is **unattributed** (or
       **platform**, in platform namespaces).
     - It's counted on the node its volume is bound to. A claim with no
       bound volume is listed with no node.
     - **Storage gets no cost of its own in v1.** The disk's price is
       part of the node's hardware cost, which is split over CPU and
       memory only.
     - Wherever storage units appear, the API and the console say so,
       so nobody reads "no storage cost" as "storage is free".
2. **Expenses: entered by an Owner, platform-wide.** Each record has a
   name, a category and one of four **types**. The type decides the
   class (CAPEX or OPEX) and how the amount spreads over time. The class
   is never chosen separately, so the two can't disagree:

   | Type | Class | Fields | Spread over |
   |---|---|---|---|
   | **asset** | CAPEX | purchase price, purchase date, lifetime in months, optional salvage, optional disposal date | **amortized** straight-line: (price − salvage) ÷ lifetime a month, from the purchase month, for the lifetime or until disposal. Reports use only the amortization, never the price as well. After its lifetime, nothing, shown as fully depreciated. At disposal, the rest is shown as not amortized, and isn't added in v1. |
   | **one-off** | OPEX | amount, date | counted once, in full, spread over the hours of the month it falls in, **never amortized**: a repair, a replacement fan, a data top-up |
   | **recurring** | OPEX | monthly amount, from, optional until | the same amount each month: an internet plan, a support contract |
   | **bill** | OPEX | amount, period start, period end | an actual bill for its own period, spread evenly over that period's hours. A variable electricity bill or an internet bill with overage is one bill record per period, each with its own amount. |

   - **Categories:** compute hardware, network equipment, power
     equipment, internet, electricity, maintenance, other.
     - Only the three equipment categories can be **assets**.
     - Electricity, internet and maintenance can be one-off, recurring
       or bill, never an asset.

     So a repair or an electricity bill can't be amortized by mistake.
     A part that extends a machine's life can be entered as an asset in
     compute hardware, which is the Owner's choice.
   - **Bills for overlapping periods in the same category and node** are
     refused (409), so a bill can't be counted twice.
   - **Optionally linked to a node.** Linked compute hardware is that
     node's cost. Anything not linked is **shared infrastructure**: a
     switch, a UPS, the internet, repairs not tied to a node.
     - **Interim node identity** (Node resources arrive with spec 031):
       a link stores the Kubernetes node **name** and its **UID**, read
       when the link is made, plus the name as a snapshot.
     - **Cost attaches only to a node with that UID.** A rebuilt node
       that reuses the name has a new UID, and nothing reattaches
       silently.
     - **A node going away doesn't end its expenses.** When the linked
       UID is no longer in the cluster (deleted, rebuilt, broken), the
       expense keeps adding its amortization (and any recurring or bill
       amounts) to the total platform operating cost. It goes on a
       **"hardware with no running node"** line at `/`, marked, until an
       Owner relinks it or ends it. Ending it means setting an `until`,
       or a disposal date on an asset. Only the Owner ends a cost.
     - **Hourly cost rows** carry the node's name and UID too.
     - **When spec 031 adds Node resources,** a migration maps each
       (name, UID) to its Node ID, in links and in history. A link whose
       UID matches no Node stays as it is, shown as gone. Spec 031's plan
       must include this migration. This spec records the dependency on
       epic #72.
   - **Electricity: two sources, never both for the same node and
     month:**
     - **An entered amount:** an electricity expense (a bill, recurring
       or one-off) covering that hour. It can be linked to a node (that
       node's bill) or not (the platform's share of a bill, which the
       person decides).
     - **The estimate:** each node's average draw in watts (entered,
       labelled estimated) × hours × the price per kWh in the settings.
     - **Precedence, per node per month:**
       1. the node's own linked bill;
       2. otherwise, a share of the month's unlinked bills, split over
          the nodes without their own bill in proportion to their watts
          (equally if no watts are entered);
       3. otherwise, the estimate;
       4. otherwise, unavailable.
     - When a bill applies, the estimate for that node and month is
       shown for comparison, labelled, and **never added**. Monthly
       totals count only the source that applied.
     - An unlinked bill also covers equipment that isn't a node (a
       switch, a UPS). The estimate doesn't, which is stated.
     - Measured power is out of v1.
   - **A currency** (an ISO 4217 code; shown, never converted).
3. **Money: derived at query time** from the units and the expenses:
   - **A month's amount per hour** is that month's amount ÷ the hours in
     that UTC month.
   - **A node's cost per hour** is its linked hardware's amortization
     plus its electricity, with the electricity's source given by the
     precedence above.
   - **That cost is split between CPU and memory** by a weight in the
     settings: default 50/50, changeable by an Owner.
     - It's an **allocation policy**, not a claim about what the CPU or
       the memory cost to buy. Every screen and answer showing money
       says so and names the weight.
     - Each resource's share is divided over the reconciliation's lines
       in proportion to their **reconciled shares** of capacity:
       non-allocatable and platform go to the platform line, idle to
       idle. The reconciled shares add up to capacity, so **a node's
       allocated money never exceeds its cost**, even when overcommitted
       (layer 1).
   - **Shared infrastructure** is its own line. It's **never spread**
     to Projects in v1, and it's shown only at `/`.
   - **Two more lines at `/`, so no cost disappears:**
     - **Unobserved hours:** a node's cost for hours with no samples.
       Its expenses accrue whether or not `serendipd` was watching, but
       nothing can say who held the node then.
     - **Hardware with no running node** (layer 2).
   - **Total platform operating cost** = Σ node costs (all hours) +
     shared infrastructure + hardware with no running node. The lines
     add up to it exactly:
     - Deployments, platform, unattributed and idle for observed hours;
     - unobserved hours;
     - shared;
     - no running node.

     Amounts are kept in integer millionths of the currency and rounded
     to two places only for display. Any rounding remainder goes to idle
     and is stated.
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
   - **Durable building up, no in-memory hour.** Each sample adds its
     interval straight into that hour's rows in the store, in **one
     transaction**:
     - **The rows:** one per (UTC hour, node UID, holder), holding the
       time-weighted amounts so far.
     - **The checkpoint:** a per-hour record of the covered seconds and
       the end of the last interval applied.
     - **Applying an interval:** from the previous sample's time to this
       one's, split at hour boundaries, valued at the previous sample's
       amounts (layer 1).
     - **No double counting:** an interval that starts before the
       checkpoint's end isn't applied again. So a retried or replayed
       sample changes nothing, and the unique key stops duplicate rows.
     - **After a restart,** the first sample starts a new interval. The
       time between the last applied interval and that sample stays
       uncovered, never filled in. Nothing collected before the crash is
       lost, because it's already in the store.
     - **The checkpoint is the store itself,** with no extra file or
       service. The cost is one small write transaction every 5
       minutes, measured in criterion 33.
   - **An hour is closed** once its end has passed and the first sample
     after it is applied. A closed hour isn't changed again. Its
     coverage is covered seconds ÷ 3600, for example "100%" or "62%
     (restart)".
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
3. **Insights settings and expenses** (the model, layers 2 and 3).
   - **Insights settings** are a singleton at `/`, Owner to write. Each
     threshold has a default and the reason for it:
     - **Currency**, a **price per kWh**, and each node's **watts**
       (keyed by node UID).
     - **The CPU/memory weight:** 50/50 by default, the even split when
       nothing else is known.
     - **Complete coverage:** 95% by default. That allows about a day
       and a half of missing hours in a month (updates, restarts) before
       a budget calls its data partial.
     - **Minimum hours before a forecast:** 24 by default, one full
       daily cycle. Fewer hours over-weight whatever part of the day was
       seen.
     - **Deploy readiness deadline:** 15 minutes by default. It's longer
       than Kubernetes' default progress deadline (10 minutes) and than
       anything seen on the L480 (nginx Ready in 35 s; a cold image pull
       on its 100 Mb/s link takes minutes). It's a platform default with
       no per-Deployment value in v1.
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
6. **Forecast,** labelled a straight-line estimate.
   - **The rate:** the average cost per observed and priced hour over
     the last 28 days (Azure's lookback), for the scope.
   - **The month-end forecast** has three parts, each shown separately:
     - **observed:** this month's actual, over hours observed and priced
       (*measured* units, priced);
     - **estimated gaps:** the rate × this month's **elapsed hours that
       weren't observed or priced** (*estimated*);
     - **projected:** the rate × the month's **remaining hours**
       (*estimated*).
   - **Forecast = observed + estimated gaps + projected.** So a month
     with missing hours is neither undercounted (gaps as zero) nor
     double-counted.
   - The answer also gives the **projection alone** (observed +
     projected, gaps left out), labelled "future only", for comparison.
   - At `/`, the unobserved-hours line holds the gaps' known expense
     cost. The forecast's estimated gaps replace that line, and are never
     added to it.
   - It's shown only when the data-quality state allows (item 7).
7. **Budgets** (Azure: budgets).
   - **Owned by** a Project (its Deployments' cost), or set at `/` (the
     total platform operating cost).
   - **Settings:**
     - a monthly amount in the settings' currency;
     - one to five thresholds in percent (0.01–1000, as Azure allows),
       each on actual or forecast;
     - notification channels (spec 024's channels are Azure's action
       groups).
   - **Evaluated after each hour closes.**
   - **Data-quality state:**
     - **complete:** at least the complete-coverage setting (95%) of the
       month's hours so far, observed and priced;
     - **partial:** below that. The actual is shown "at least …", and a
       forecast still runs, labelled partial, with its estimated gaps
       shown;
     - **insufficient:** fewer observed and priced hours in the 28-day
       lookback than the forecast minimum (24), or nothing priced this
       month. There's no forecast, and forecast thresholds don't fire.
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
   - `requestedAt`, and an **outcome** with its time. The outcome can
     change while the deploy is current, and each change keeps its time:
     - **`ready`** (`readyAt`): all replicas available on the new
       release within the deadline.
     - **`timedOut`** (`deadlineAt`): the deadline passed, not Ready, and
       the platform reports no failure. It can still become `lateReady`.
     - **`lateReady`** (`deadlineAt`, `readyAt`): Ready after the
       deadline. It's delivered, and flagged late.
     - **`failed`** (`failedAt`): the platform reports the rollout
       failed, such as an image that can't be pulled, a crash loop, or
       a pod that can't be scheduled. `failedAt` is when Serendip first
       saw it. It can still become `ready` if it recovers by itself, and
       it then stays marked as having failed.
     - **`superseded`** (`supersededAt`): a newer deploy replaced it
       before any other outcome. This is **intentional, not a failure**,
       because a person deployed again. A deploy already `timedOut` or
       `failed` when it's replaced keeps that outcome, and also records
       `supersededAt`.
   - It's kept 13 months, like daily cost rows.
   - **Earlier deploys** are rebuilt from the audit log where it has
     them, as `requestedAt` and kind only. Without a ready time they
     don't count toward the metrics, and the answer says from when the
     metrics are complete.
9. **The commit's time.** A build records the built commit's
   **committer date**, normalized to UTC. Builds made before this spec,
   and image Components, have none.
10. **Delivery insights, DORA-aligned.** Per Application, for
    one Environment and a period. These follow DORA's definitions as far
    as Serendip's records allow. They're **not a complete DORA
    measurement**, and every answer and screen lists what's missing:
    - **The Environment may not be production.** Serendip has no
      production marker, so the answer names the Environment and says
      whether it was chosen or defaulted.
    - **No hotfix detection, and no deployment rework rate.**
    - **Change fail rate counts only interventions Serendip sees:** a
      rollback, or a new deploy replacing a failed or timed-out one. A bad
      release that ran Ready and was fixed by an ordinary new release
      (not a rollback) isn't seen.
    - **No lead time without a commit time** (image Components, and
      builds before this spec).
    - **Deploys before this spec** aren't counted (item 8).
    - **Each metric is for one Environment and one Application.**
      No rating and no comparison between teams.
    - **Which Environment:** the person picks one. By default it's the
      last Environment in the Project's pipeline, or the only one.
    - **Counted deploys:** `initial`, `newRelease` and `promotion`.
      Rollbacks and redeploys are shown beside them, not counted.
    - **Deployment frequency.** Delivery records are per Component.
      Serendip has no Application-wide release that would group them,
      and grouping by time would be a guess. So:
      - **The Application's figure is deployment days:** the days (UTC)
        on which at least one counted deploy of its Components reached
        `readyAt` in that Environment (`ready` or `lateReady`). Given
        per week, with the median time between deployment days (DORA's
        "time between deployments").
      - **Many Components deployed on one day are one deployment day,**
        so an Application with many Components doesn't inflate the
        figure.
      - **Per-Component counts** are shown beside it, labelled per
        Component, and never added into the Application's figure.
      - **Lead time and the fail rates** stay per Component deploy,
        because each is one change, and a ratio isn't inflated by
        counting more of them.
    - **Change lead time:**
      - For each counted deploy that became Ready (`ready` or
        `lateReady`), the time from its commit's committer date to
        `readyAt`.
      - A promotion carries its release's commit, so each Environment
        has its own lead time.
      - Deploys with no commit time are excluded and counted as
        "without a commit time"; no other time stands in for one.
      - Shown as the median and the 90th percentile (nearest rank). With
        fewer than 5 values, the values are listed instead.
    - **Two failure measures, never presented as the same thing.**
      Outcomes are read as of the query time. A settled deploy has
      reached one of the end states below. Superseded deploys with no
      earlier failure are listed and **left out of both sides of both
      rates**, since they never ran long enough to judge.
      - **Rollout failure rate (platform-observed, not a DORA
        metric):**
        - **Counted:** a counted deploy that reached `failed` at any
          point, including one that later **recovered by itself**
          (`ready` or `lateReady` with no new deploy), or that reached
          `timedOut` and never became Ready. A deploy that was only late
          to Ready is `lateReady`: delivered and flagged late, not a
          rollout failure (criterion 26, deploy 2). *(Wording aligned
          with criterion 26 in T004.)*
        - **The rate:** those ÷ settled counted deploys.
        - It describes how rollouts behave. Each failure lists how long
          it took to become Ready, if it did.
      - **Change fail rate (DORA-aligned, interventions Serendip
        sees):**
        - **A failed change** is a counted deploy that needed a person
          to act:
          - it became Ready and was then rolled back (a `rollback` in the
            same Environment and Component before the next counted
            deploy); or
          - it was `failed` or `timedOut` and was ended by a new deploy
            (superseded, or rolled back) rather than recovering by
            itself.
        - **Not a failed change:**
          - `ready`;
          - `lateReady`;
          - a failure that recovered by itself (it's in the rollout
            failure rate only);
          - a deploy within its deadline.
        - **Unresolved:** `failed` or `timedOut`, still current, not
          Ready, not replaced. Listed and counted as unresolved, and in
          neither side until it settles.
        - **The rate:** failed changes ÷ settled counted deploys
          (`ready`, `lateReady`, self-recovered, failed changes).
        - **Labelled:** "DORA-aligned: counts only interventions
          Serendip can see".
    - **Failed deployment recovery time** (for failed changes only):
      from the **failure event** to the first time that Component is
      Ready again in that Environment through the intervention, a later
      deploy (a rollback included) reaching `readyAt`. Median. The
      failure event is:
      - `failedAt` for a failed rollout;
      - `deadlineAt` for a timeout;
      - for a deploy that was Ready and then rolled back, its `readyAt`,
        when the bad release went live. Serendip doesn't see when people
        noticed, so this is the earliest the failure could have started,
        and the answer says so.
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
    - insights settings and expenses: Owner at `/` to write, read at `/` to
      read;
    - budgets: Contributor or Owner on their scope.
12. **Interface parity** (constitution 7):
    - **API:** routes for insights settings, expenses, cost analysis,
      budgets, delivery records and insights.
    - **CLI:** `serendip cost …` and `serendip insights …`.
    - **MCP:** read tools for cost and insights, so spec 029's runners
      can cite them.
    - **Console:**
      - a **Costs page at `/`:** lines, nodes, expenses, the CPU/memory
        weight and its effect, platform budgets;
      - a **Costs tab on a Project**, with its budgets;
      - cost cards on Application, Environment and Deployment pages;
      - an **Insights card** on an Application page, and on a Project page a
        table of its Applications' numbers side by side, never blended into
        one Project figure (DORA measures one application at a time).

      Every screen shows its API equivalent.
13. **Measured on the L480** (targets in criterion 33).

### Out

- **Serendip Cloud (SaaS):** deferred, not ruled out. Its requirements,
  and the boundary this spec keeps for it, are in "Serendip Cloud:
  future requirements" below. Nothing in this spec is SaaS-only, and
  nothing in it is built for SaaS.
- **OpenCost, Prometheus as a requirement, any new in-cluster
  component or database.**
- **Cloud billing imports, currency conversion, invoices, chargeback
  exports, an asset register** beyond expense records, and **replacement
  planning.**
- **Measured power** (smart plugs, RAPL). Electricity is an entered bill
  or an estimate from entered watts.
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
| Expenses and insights settings | read, write | read | no | no |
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

## Serendip Cloud: future requirements

The intended direction (the user, 2026-12-05): Serendip runs in two
operating models.
- **Serendip Cloud:** SaaS, operated by Serendip.
- **Self-hosted:** operated by the customer, on hardware they own or
  any cloud they rent.

The model describes **how Serendip itself is run**, not where customers'
workloads go. Self-hosted is the priority. Nothing below is built in
this spec.

**What a later spec needs, recorded so nothing here blocks it:**
- **A first-class choice made once,** at provisioning (an installer
  option) or at signup (Serendip Cloud's onboarding). It's not a
  setting. Changing the model of a running install is a documented
  migration, never a switch.
- **A PRD change and an ADR** for the deployment model and tenancy,
  before any SaaS spec. Today `Organization` is an empty placeholder,
  and there's no tenant isolation, signup, metering or billing.
- **Tenant isolation strong enough for strangers sharing nodes.**
  Scope-based RBAC is necessary but not enough.
- **Two different cost views:**
  - customers see their **charges** (plan, allowances, usage), defined
    by a pricing model that doesn't exist yet;
  - the operator sees **infrastructure cost and per-tenant use**.

  A customer never sees the operator's expenses, or another tenant's
  use.

**The boundary this spec keeps, so the self-hosted product carries
nothing for SaaS:**
- **Expenses, settings, shared lines, node capacity and the total exist
  only at `/`.** In a self-hosted install `/` is the Owner's. In
  Serendip Cloud `/` would be the operator's view. Nothing below `/`
  ever reads them (Who sees what).
- **A Project's cost is its own Deployments' resource units, priced
  with rates.** Serendip Cloud could price the same units with its
  customer-facing rates instead of expense-derived ones. The units, the
  collection and the history stay the same.
- **No billing, metering export, external accounting, or extra service**
  is added to the self-hosted install.

## Affected resources and capabilities

- **New kinds** (`core/resource`), audited like every write:
  - `InsightsSettings` (a singleton at `/`);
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
1. **Amortization** (unit test).
   - An asset of 600 over 24 months with no salvage adds 25 a month.
     With 120 salvage it adds 20 a month.
   - It adds nothing before its purchase month, and nothing after its
     lifetime (shown as fully depreciated).
   - It stops at a disposal date, and the rest is shown as not
     amortized.
   - A report never adds the purchase price as well.
2. **Types decide the class** (unit test).
   - These are refused (422):
     - an electricity, internet or maintenance expense of type asset;
     - an asset outside the three equipment categories.
   - A one-off repair of 90 in March adds 90 to March, spread over
     March's hours, and nothing to any other month. It's OPEX.
   - Two electricity bills, 41.20 for 1–31 March and 37.85 for
     1–30 April, give each month its own amount.
   - A bill overlapping another of the same category and node is
     refused (409).
3. **Electricity, counted once** (unit test).
   - The estimate: 15 W at 0.20 a kWh is 0.003 an hour, labelled
     estimated. With no watts or no kWh price, it's unavailable, not
     zero.
   - A node's own bill for a month replaces its estimate for that month.
     The estimate is shown for comparison, and the month's total
     includes the bill only.
   - An unlinked bill of 10 split over two nodes of 15 W and 45 W gives
     2.50 and 7.50, and neither node's estimate is added.
   - A node with its own bill takes no share of the unlinked bill.
4. **Recurring expenses** (unit test). An internet subscription of 30 a
   month is 30 ÷ that UTC month's hours, an hour. It appears on the
   shared line at `/` and in no Project.
5. **The split and the total** (unit test).
   - For a priced hour, the lines add up exactly, in millionths, to the
     total platform operating cost.
   - Changing the CPU/memory weight moves money between Deployments but
     never changes the total.
   - The answer names the weight and calls it an allocation policy.
6. **Partial and missing.**
   - With no expenses, every report is units only and says why.
   - With one of two nodes priced, the report shows money for that
     node's hours, units for the other's, and the share of hours priced.
   - A category with no records reads "none recorded".
   - Storage units are shown with the statement that storage has no
     cost of its own.
7. **Node identity** (kind).
   - An expense linked to a node attaches to that node's UID.
   - Delete the node's object and re-register a node with the same
     name, so it has a new UID. Then:
     - the expense **keeps adding its amortization** to the total, on
       the "hardware with no running node" line;
     - it adds nothing to the new node;
     - it stops only when an Owner relinks it or ends it.
   - Hourly rows carry the name and UID.
8. **Unobserved hours keep their cost** (unit test). A priced node with
   10 hours of `serendipd` stopped puts those hours' node cost on the
   unobserved-hours line. The month's total still equals the
   expenses' total for the month.

**Accounting**
9. **Capacity reconciles** (kind). For a sampled hour, per resource (CPU,
   memory), non-allocatable + Σ reconciled shares + idle = capacity,
   with idle ≥ 0 and overcommitment 0.
10. **Overcommitment** (unit test).
    - Allocatable 4 cores, and requests of 3 + 2 cores (one pod placed
      around the scheduler). Then:
      - overcommitment is 1 core;
      - idle is 0;
      - the reconciled shares are 2.4 and 1.6;
      - both raw requests are shown;
      - the hour is flagged.
    - The money allocated on that node for that hour equals the node's
      cost exactly, never more.
11. **Time-weighted** (unit test, then kind).
    - A Deployment requesting 2 cores for 30 minutes, then 4 cores for 30
      minutes, gets 3 core-hours for that hour.
    - Intervals crossing an hour boundary are split at it.
    - On kind, a Deployment with known requests and replicas, running 3
      full hours, gets exactly requests × 3 hours.
12. **Requests are charged, use is shown** (kind, with observability).
    A Deployment using more CPU than it requests is charged its request.
    The analysis shows its use, marked "use above request", and its
    overcommitment stays 0.
13. **A shared claim counts once** (kind). One 5 GiB claim mounted by two
    pods of one Deployment, and by a pod of another Deployment, adds 5
    GiB-hours an hour, attributed to its owning Deployment. A claim with
    no owner that can be told is unattributed.
14. **History survives** (kind).
    - Delete a Deployment, rename its Application, then delete its
      Project (through Approvals).
    - The earlier days still show the same units and money, grouped
      under the old IDs, with their last names and marked deleted.
15. **Durable, no double counting** (unit test and kind).
    - Applying the same sample interval twice changes nothing.
    - Kill `serendipd` 40 minutes into an hour and restart it 10 minutes
      later. The hour keeps the 40 minutes collected before the crash,
      shows about 83% coverage (the 10 minutes uncovered), and has no
      duplicate rows.
    - An hour with `serendipd` stopped throughout is missing, and shown
      as missing.
16. **Rollup** (unit test). Rolling hourly rows up into daily rows keeps
    the units and coverage exactly. Re-running it changes nothing.

**Scope and permission**
17. **Project isolation.**
    - A Project reader sees their own Deployments' units, money and
      rates.
    - They see none of another Project's, nothing at `/` (platform,
      idle, unattributed, shared, unobserved and no-running-node lines,
      node capacity, expenses, settings), and no total.
    - Each is checked as a 403, or as an absence from the answer.
18. **Writes.** A non-Owner writing insights settings or an expense gets
    403. An expense delete goes through an Approval.

**Budgets and forecast**
19. **Notifies once.** An 80% actual threshold notifies through its
    channel once when crossed, and not again that month. A sixth
    threshold, or one outside 0.01–1000%, is refused.
20. **Forecast with gaps** (unit test).
    - A 30-day month, on day 15 (360 elapsed hours), with 300 hours
      observed costing 300 and a 28-day rate of 1 an hour, gives:
      - observed 300;
      - estimated gaps 60;
      - projected 360;
      - forecast 720;
      - future only 660.
    - Each part is labelled.
21. **Data quality** (unit test, then kind).
    - With 20 observed hours in the lookback there's no forecast, and a
      forecast threshold doesn't fire (insufficient).
    - With 60% of the month's hours observed, the actual reads "at
      least", and the forecast is labelled partial with its gaps shown.
    - With full coverage the state is complete.
    - Changing the 95% and 24-hour settings changes these states
      accordingly.

**Delivery**
22. **Classification** (unit test over seeded records, then kind). A
    first deploy, a new release, a promotion, a rollback and an
    override-only edit are classified `initial`, `newRelease`,
    `promotion`, `rollback` and `redeploy`. Only the first three count.
23. **Outcomes** (kind, with a short deadline set for the test):
    - a good image becomes `ready`;
    - an image that can't be pulled becomes `failed`, at the time
      Serendip first sees the pull error, before the deadline;
    - a slow-starting image passes the deadline (`timedOut`) and then
      becomes `lateReady`, keeping both times;
    - a deploy replaced while still progressing becomes `superseded`;
    - a `failed` deploy that is then replaced stays `failed`, with
      `supersededAt` recorded.
24. **Deployment days** (unit test).
    - One Application, three Components all deployed Ready on Monday,
      and one deployed on Wednesday, gives 2 deployment days that week.
    - The per-Component counts are 2, 1 and 1, shown separately and not
      summed into the Application's figure.
25. **Lead time** (unit test, then one live build on kind).
    - A built release counts from its committer date in UTC. A commit
      with a +05:30 offset gives the same result as its UTC time.
    - A `lateReady` deploy counts to its `readyAt`.
    - An image Component's deploy is listed as "without a commit time"
      and isn't in the median.
    - The median and the 90th percentile use the nearest rank, with the
      values listed when there are fewer than 5.
26. **Two failure measures** (unit test). Seed eight counted deploys:
    1. a `ready` deploy;
    2. a `lateReady` deploy;
    3. a `failed` deploy that recovers by itself;
    4. a `failed` deploy replaced by a new release;
    5. a `timedOut` deploy that's rolled back;
    6. a Ready deploy later rolled back;
    7. a deploy superseded while progressing;
    8. a `failed` deploy that's still current.

    Then:
    - **Rollout failure rate:** 3 ÷ 6. That's deploys 3, 4 and 5, out
      of 1–6.
    - **Change fail rate:** 3 ÷ 6. That's deploys 4, 5 and 6, labelled
      DORA-aligned.
    - Deploy 3 is in the rollout failure rate only.
    - Deploy 7 is in neither rate.
    - Deploy 8 is listed as unresolved, in neither rate.
    - A deploy with an Incident during its release and no rollback is
      in neither failure count. Its Incident shows as context.
27. **Two recovery metrics** (unit test).
    - Deployment recovery covers failed changes only. It starts at the
      failure event (`failedAt`, `deadlineAt`, or the rolled-back
      release's `readyAt`) and ends at the next deploy reaching
      `readyAt`.
    - A self-recovered failure shows its own time to Ready in the
      rollout failure list, not in this metric.
    - Incident resolution runs from `openedAt` to `resolvedAt`, reported
      separately, and an open Incident is counted as open.
28. **Limitations shown.** Every insights answer and screen lists:
    - the Environment, and whether it was chosen or defaulted;
    - that it may not be production;
    - no hotfix detection or rework rate;
    - that the change fail rate counts only interventions Serendip sees;
    - the count without a commit time;
    - from when the metrics are complete.
    A Project's view shows its Applications separately, with no blended
    figure.
29. **Evidence and permission.** Each number links its delivery
    records, Builds and Incidents. A reader who can't read a platform
    Incident doesn't see it, and it isn't counted for them.
30. **Earlier deploys.** Deploys rebuilt from the audit log appear with
    no ready time and aren't counted.

**Parity, audit, cost of the feature**
31. **Parity.** Every read and write above works through the API and
    the CLI, and reads also through MCP. The console shows each with its
    API equivalent.
32. **Audited.** Writes to insights settings, expenses and budgets are
    in the audit log with who, what, when and through which interface.
    Budget notifications are recorded on the budget.
33. **Light enough** (on the L480, against `main`):
    - **Memory:** idle memory with collection on is within noise of
      `main`, or the difference is measured and accepted as an RP.
      Spec 029's +1.4 MiB is the yardstick.
    - **Sampling:** each 5-minute sample, read and write together, takes
      under 50 ms of CPU and under 100 ms wall time, measured with 50
      Deployments.
      *Amended 2026-12-06 (T025, the user): measured on the L480 at 73
      ms CPU median and 90 ms wall median. The wall time is met; the CPU
      is accepted over target as RP-165, to be optimised later.*
    - **Store size:** 13 months of daily rows, plus 35 days of hourly
      rows and delivery records, for 50 Deployments on 2 nodes, is under
      25 MB. It's measured on a simulated year, with the estimate in
      plan.md.
    - **Query time:** a Project's 30-day cost analysis, and an
      Application's insights over 90 days, each answer in under 200 ms
      (median) on the L480.

**Plan-review amendment**
34. **The currency is fixed** (unit test). Changing the currency with
    no Expense or Budget works. With one, it's refused (409), and the
    answer says why.
35. **Effective-dated links** (unit test).
    - An asset linked to node A from 1 March, relinked to node B on 15
      March, prices 1–14 March to A and 15 March onward to B.
    - Changing the 1–14 March period's node is refused (422).
    - Overlapping periods are refused.
36. **Electricity when a node disappears** (unit test). A node with a
    15 W estimate is seen until 10 March 12:00, then never again.
    - Its estimate accrues to that hour and stops.
    - A gap of 3 hours on 5 March, with the node seen before and after,
      still accrues.
    - Its asset amortization and an entered electricity bill linked to
      it continue on the "hardware with no running node" line.
