# Spec 030 verification

Times are local (UTC+05:30) unless they end in `Z`. The L480's own
clock is UTC.

## Summary (T027)

Every acceptance criterion has a result. "Unit" names the tests; "kind"
and "L480" are live checks, written up in the sections below.

| # | Criterion | Result |
|---|---|---|
| 1 | Amortization | PASS, unit: `TestAmortize`, `TestAmortizeRemainderInLastMonth` |
| 2 | Types decide the class | PASS, unit: `TestKindDecidesClass`, `TestOneOffAndBills`, `TestValidateExpense` (422), `TestInsights_OverlappingBills` (409) |
| 3 | Electricity, counted once | PASS, unit: `TestElectricity`, `TestLinkedElectricityNeverDisappears`, `TestElectricityLinkGapIsShared`; kind shows no estimate with no watts (T023) |
| 4 | Recurring expenses | PASS, unit: `TestRecurring` |
| 5 | The split and the total | PASS, unit: `TestSplit_ExactAtLargeValues`, `TestWeightKeepsTotal`, `TestAllocate`; the policy note live (kind, T027) |
| 6 | Partial and missing | PASS: unit `TestNoExpensesUnitsOnly`, `TestOneOfTwoNodesPriced`, `TestCosts_UnitsOnlyWithoutExpenses`; kind: units-only answers (T018), "partly priced", "none recorded" and the storage note on screen (T023) |
| 7 | Node identity | PASS live (kind): the new UID (T010); an expense on the gone UID went to "no running node", then a relink moved it (T027) |
| 8 | Unobserved hours keep their cost | PASS, unit: `TestUnobservedHoursKeepCost`; kind: the month's total equals the expense's hours (T027) |
| 9 | Capacity reconciles | PASS live: kind (T010, and through the query, T018) and the L480 (T025) |
| 10 | Overcommitment | PASS, unit: `TestReconcileInterval`, `TestReconcileRoundingAddsUp`, `TestAllocate` (money equals the node's cost) |
| 11 | Time-weighted | PASS: unit `TestCostCollector_TimeWeighted`, `TestTwoIntervalHour`; live, three full hours on kind (T010) and the L480 (T025) |
| 12 | Requests are charged, use is shown | PASS live (kind, T011; the mark through the query, T018) |
| 13 | A shared claim counts once | PASS, unit only: `TestSample_SharedClaimCountsOnce`, `TestCostIntervals_Claims`. **Not run live:** no Component can declare a volume in v1, so no Deployment owns a claim (T009) |
| 14 | History survives | PASS live (kind): the store (T010), the query and the screens, deleted Projects marked (T018, T023) |
| 15 | Durable, no double counting | PASS: unit `TestApplySample_*`, `TestCostCollector_Restart`; live, a stop and restart on kind (T010) and the L480 (T025) |
| 16 | Rollup | PASS: unit `TestRollup_KeepsUnitsAndCoverage`; live, a day rolled up on kind and matching its hours (T012) |
| 17 | Project isolation | PASS live: kind (T018) and the L480 (T025); unit `TestCosts_ProjectIsolation`, `TestProjectIsolation` |
| 18 | Writes | PASS: unit `TestInsights_ExpenseWritesAreOwnerOnly`; kind: expense deletes through an Approval (T020, T027) |
| 19 | Notifies once | PASS live (kind, T022); unit `TestBudgets_NotifyOnceAndForecastWaits`, `TestValidateBudget` (sixth threshold, range) |
| 20 | Forecast with gaps | PASS, unit: `TestForecastWithGaps`, `TestBudgetStatus_ForecastParts` |
| 21 | Data quality | PASS: unit `TestDataQuality`; kind, `insufficient` and a quiet forecast threshold (T022) |
| 22 | Classification | PASS: unit `TestClassify`; live on kind, all five kinds: initial, newRelease, redeploy (T014), promotion and rollback (T027) |
| 23 | Outcomes | PASS live: kind (T014, after three fixes, RP-159) and the L480 (T025) |
| 24 | Deployment days | PASS, unit: `TestDeploymentDays`; per-Component counts on screen (T024) |
| 25 | Lead time | PASS: unit `TestLeadTime`, `TestNearestRank`; live, a build's commit time on its deploy (T015, T027) |
| 26 | Two failure measures | PASS: unit `TestFailureMeasures`; kind, a promotion rolled back counts as a change failure and not a rollout failure (T027) |
| 27 | Two recovery metrics | PASS: unit `TestRecovery`; kind, recovery from the rolled-back release's Ready (T027) |
| 28 | Limitations shown | PASS: unit `TestLimitations`, `TestDeliveryInsights_Limitations`; kind, the API (T016) and the screens (T023) |
| 29 | Evidence and permission | PASS live (kind, T023): evidence links, and a hidden platform Incident neither shown nor counted; unit `TestDeliveryInsights_UnreadableIncidentsAreLeftOut` |
| 30 | Earlier deploys | PASS live (kind, T016; the L480's store on a copy) |
| 31 | Parity | PASS: CLI and MCP on kind (T020), the console with its API requests (T023); unit `TestInsightsCommands`, `TestInsightsMCPTools` |
| 32 | Audited | PASS: unit `TestInsights_WritesAreAudited`; kind, the audit rows (T027) and the budget's sends (T022) |
| 33 | Light enough | PASS with two accepted by the user: sample CPU 73 ms (RP-165, criterion amended) and idle memory +4.9 MiB (RP-166); the rest met (T025) |
| 34 | The currency is fixed | PASS, unit: `TestInsights_CurrencyIsFixedOnceUsed`, `TestInsights_CurrencyRacesAnExpense` |
| 35 | Effective-dated links | PASS: unit `TestLinkAt`, `TestNodeCostFollowsLinks`, `TestValidateNodeLinksUpdate`, `TestInsights_LinkHistoryKept`; kind, a past period refused (T027) |
| 36 | Electricity when a node disappears | PASS, unit: `TestElectricityAfterNodeDisappears` |

- **Accepted risks:** RP-149 to RP-169 (`docs/risk-register.md`). RP-165
  and RP-166 were accepted by the user on 2026-12-06, to be optimised
  later.
- **Found and fixed on the way:** the stale-rollout reads (T014,
  RP-159), the K3s pod list (T025), the cost and delivery scope leaks
  (T021), two budget evaluation bugs (T022's review), and eight screen
  problems (T023). Each has tests and is written up below.
- **Every task issue** (#453 to #478) was closed by its commit. T027
  (#479) closes with this commit.
- **Checks at the close** (2026-12-07, after merging `main`): `go build`,
  `go vet` and `go test ./...` pass; `TestMaskClassesLinear` failed once
  under the full parallel run and passed alone (its known flake, bug
  #480). The console: typecheck, 281 tests, and the build at 162.8 KiB
  of 176.

## T009: the holder labels (RP-D spike)

Checked on the **L480** (OpenChoreo 1.3.1, K3s v1.36.4) on
2026-12-05 07:50Z, read-only, instead of kind: Docker Desktop wasn't
running, and the L480 runs the same platform version with six real
Deployments in two Projects.

- **Pods → Deployment:** every data-plane pod of a Component carries
  `openchoreo.dev/component=cmp-<hash(component ID)>` and
  `openchoreo.dev/environment=env-<hash(environment ID)>`. These are the
  object names Serendip derives from its own IDs (`componentName`,
  `environmentObjectName`), so the sampler indexes Deployments by
  (component, owning Environment) and needs no platform UIDs. The pods
  also carry `…/project`, `…/component-uid`, `…/environment-uid` and
  `…/project-uid`, which aren't used.
- **Claims → owner:** no Component on the L480 has a claim. Every claim
  (7) is in a platform namespace (`openchoreo-observability-plane`,
  `serendip-identity`, `serendip-system`), labelled by Helm, so they're
  `platform`. A claim in a data-plane namespace is attributed by the same
  two labels; one without them is `unattributed`. This path is covered
  by the unit tests only, until a Component can declare a volume.
- **Serendip `Volume`s (spec 007)** have no link to a Deployment, and
  their claims (`vol-<ID>`) live in `serendip-system`, so they're
  `platform` by the namespace rule. The plan's "a Volume that names its
  claim wins" has nothing to win with until a Volume can belong to a
  Deployment.
- **The claim's node:** local-path volumes pin one host through
  `nodeAffinity` (`kubernetes.io/hostname In [host]`); all 7 resolved to
  the L480's node UID. Failing that, the claim's
  `volume.kubernetes.io/selected-node` annotation is used; otherwise the
  claim has no node.
- **Non-allocatable is 0 on K3s's defaults:** the L480's allocatable
  equals its capacity (8 CPUs, 8 082 001 920 bytes), because K3s sets no
  kube-reserved or system-reserved. Every byte the OS uses therefore
  shows inside allocatable (idle, or held by nothing). Noted for T025 and
  the docs.

### The sampler against the L480

A throwaway probe (built for linux, run on the node, then deleted)
opened the store read-only, listed the Deployments and ran
`Sampler.Sample` with the platform namespaces `kube-system`,
`serendip-system`, `serendip-identity`, `openchoreo-control-plane`,
`openchoreo-data-plane`, `openchoreo-observability-plane`,
`openchoreo-build-plane`, `cert-manager` and `kgateway-system`.
(The builds package's namespace is really `openchoreo-workflow-plane`;
it isn't installed on the L480, so the wrong name changed nothing.)

- All **6 Deployments** (`nginx-dev`, `orders-api`, `cart-api`,
  `catalog-api`, `web`, `payments-api`) came back as holders, each with
  its one pod's 100m CPU and 256 MiB.
- **platform:** 1 515m CPU and 2 691 694 592 bytes.
- **unattributed:** none.
- **Claims:** 7, all `platform`, all on the node, 10.9 GiB in all.

That list covers the L480's packages only; kind showed it must also
include each installed package's namespaces (below). `cilium-secrets`
holds no pods, so it doesn't matter.

### The sampler against kind (`serendip-t018`)

Run the same way on 2026-12-05 once Docker Desktop was up: read-only,
against the dev store (`t023.db`) and the kind cluster (Kubernetes
v1.34.0, one node, 4 CPUs).

- **All 10 Deployments in the store** came back as holders, each with its
  pod's 100m CPU and 256 MiB (one `web` pod was `Pending`, and still
  counts, as for the scheduler).
- **The L480's namespace list wasn't enough here.** The builds package
  (`openchoreo-workflow-plane`, `serendip-builds`,
  `workflows-serendip-builds`) and the AI package (`serendip-llm`) are
  installed on kind, not on the L480. With the L480's list, their pods
  (210m, 736 MiB) and two 10 GiB claims (the registry and the models)
  came back **unattributed**. With those four namespaces added, every
  claim is attributed (platform) and platform is 2 375m and 3 443 MiB.
  **T010 must include each package's own namespaces**, because
  ProviderInstances don't record them (plan decision 7 said "read from
  the ProviderInstances"). T010 lists every package's, installed or not
  (`costPlatformNamespaces`; plan decision 7 amended, RP-153).
- **5 pods stay unattributed (500m, 1 280 MiB), correctly.** Their
  Components are gone from the store, but the platform still runs them
  (left over from spec 014's tests, in `t014-dev` and `t014-prod`). The
  sampler counts "any other pod" as unattributed, as the spec says,
  rather than guessing. That they still run is a separate question
  (a clean-up that didn't happen), not T009's.
- **Non-allocatable is 0 on kind too:** allocatable equals capacity.

## T010: the collector on kind (`serendip-t018`)

`serendipd` (commit `c8ab55b`) restarted with the collector at 08:52Z
on 2026-12-05. It runs against the dev store (`t023.db`) and the kind
cluster (one node, 4 CPUs). The checks read the store read-only
(`costcheck.py` in the session scratchpad).

- **First sample (08:55Z):**
  - all 10 Deployments were holders, at 100m and 256 MiB each;
  - platform was 2 375m;
  - unattributed was 0 (spec 014's orphans had been deleted);
  - all 9 claims were platform, on the node;
  - 10 holder snapshots carried Project, Application, Component and
    Environment names.
- **Criterion 9 (reconciliation adds up): PASS.** In every node hour
  so far, the capacity's CPU and memory seconds equal the sum of the
  holder, platform, idle and non-allocatable rows exactly. Idle is
  ≥ 0, and overcommitment is 0. For example, the closed 08:00Z hour
  (300 s) has CPU 1 200 000 = 1 200 000. The closed 09:00Z hour
  (3 000 s) has CPU 12 000 000 = 12 000 000 and memory
  24 987 254 784 000 = 24 987 254 784 000.
- **Criterion 15 (durable, no double counting): PASS.**
  - `serendipd` was stopped at 09:51Z, after the 09:50Z sample (the
    permission classifier refused a scripted stop, so the user ran it).
  - The user started it again at 09:59:19Z (`dev-up.ps1 -NoBuild`).
  - At the 10:00Z sample, the log says "the last sample (09:50:00Z) is
    10m0s old: starting fresh".
  - The 09:00Z hour closed with 3 000 s covered (83.3%), which is 50
    of 60 minutes; the 10 minutes stopped are uncovered.
  - There are no duplicate rows. The `web` Deployment has 300 core-s
    (100m × 3 000 s) in that hour.
  - This is the spec's "kill 40 minutes in, restart 10 minutes later",
    shifted to the hour's last 10 minutes: the arithmetic is the same.
- **Criterion 14 (history survives): PASS at the store level.** The
  steps, at 11:05Z: a throwaway Project `t030` (Application `t030-app`,
  Component `t030-web`, Environment `t030-dev`, one Deployment at 100m
  and 256 MiB) had run since 09:06Z. Then:
  - its Deployment was deleted;
  - its Application was renamed `t030-renamed`;
  - its Project was deleted with `cascade=true`. The `verifier` key's
    policy let this through directly (204) with no approval, so the
    Approvals path wasn't exercised here.

  Afterwards, at the 11:10Z sample:
  - The Deployment's rows stay under its old ID:
    - 09:00Z: 240 core-s (from 09:10Z, the first sample it was in);
    - 10:00Z: 360 core-s (100m × 3 600 s, a full hour);
    - 11:00Z: 60 core-s (to the first sample after the delete).
  - Its one snapshot keeps the names it had while it ran (`t030`,
    `t030-app`, `t030-web`, `t030-dev`). The rename never reached it,
    because no sample saw the Deployment after its delete.
  - The cascade removed its pod: the sample has 10 Deployments, and
    unattributed is 0.
  - "Marked deleted" and the money are query-time work, in T012 and
    after.
- **Criterion 11 (time-weighted, three full hours): PASS.** Read at
  13:01Z, after the 13:00Z sample closed the 12:00Z hour:
  - The 10:00Z, 11:00Z and 12:00Z hours are closed with 3 600 s
    covered each.
  - In each hour, every Deployment running the whole hour has exactly
    100m × 3 600 s = 360 000 millicore-s of CPU requests and
    256 MiB × 3 600 s of memory requests: 11 of 11 holders at 10:00Z
    (with `t030`), 10 of 10 at 12:00Z.
  - At 11:00Z, 10 of 11 are exact. The other is `t030`'s Deployment at
    60 000 millicore-s (10 minutes, to the first sample after its
    delete), as in criterion 14.
  - The unit tests cover the 2-cores-then-4 case (3 core-hours) and
    the split at an hour edge.
- **Criterion 7 (a node re-registered gets a new UID): PASS.**
  - At 13:13Z the node object was deleted
    (`kubectl delete node serendip-t018-control-plane`) and its kubelet
    restarted. It re-registered at once with a new UID: `d01f6f4e…`
    (was `d50afb00…`).
  - The 13:15Z sample saw only the new UID. The old UID's
    `last_seen` stayed at 13:10Z; its 13:10–13:15 interval was applied
    from the previous sample, as designed.
  - Read at 14:10Z, after the old UID's hour closed (10 minutes after
    its end, the rule for a node no longer sampled): the 13:00Z hour is
    closed for both, with 900 s on the old UID and 2 700 s on the new.
    Together that's 3 600 s, with no gap and nothing counted twice.
    Both reconcile exactly (criterion 9's check), and there are no
    duplicate rows.
  - The cluster recovered by itself: the pods weren't recreated (the
    kubelet re-registered before pod garbage collection), 41 were
    running, and `serendipd` stayed healthy. The only pods not running
    were three in an old OpenChoreo app namespace, failing for 2 days
    beforehand (CrashLoopBackOff and ImagePullBackOff).

## T011: measured use on kind (`serendip-t018`)

`serendipd` (commit `bd5bfba`) restarted at 14:14Z on 2026-12-05,
with the observability package Ready. The check reads the store
read-only (`usecheck.py` in the session scratchpad).

- **The workload:** a throwaway Project `t030b` with one Deployment
  running `t030-burn:1` (busybox spinning one loop) with
  `overrides.config.resources` of 50m CPU requested and a 500m limit.
  It started at about 14:06Z and uses about 475m.
- **Criterion 12 (requests are charged, use is shown): PASS.** Read at
  15:05Z, after the 15:00Z sample closed the 14:00Z hour and the use
  read ran 2 minutes later:
  - The hour is closed with 3 600 s covered.
  - The burn Deployment has `cpu_req` = `cpu_rec` = 150 000
    millicore-s (50m × 3 000 s, from 14:10Z, the first sample it was
    in). It's charged its request, nothing more.
  - Its `cpu_used` is 1 531 666 millicore-s, 10.2× the request: about
    473m over the 54 minutes it ran.
  - The node's `overcommit_cpu` for the hour is 0, because use never
    enters the reconciliation.
  - "Use above request" is how the analysis shows `cpu_used >
    cpu_req`. The cost query that shows it is T018. This check confirms
    the stored numbers the mark reads.
- **The other rows in the hour:**
  - 7 more Deployments have use filled (6 idle ones at 0 millicore-s,
    and their memory).
  - The 3 Deployments whose pods weren't running (CrashLoopBackOff and
    ImagePullBackOff, failing for 2 days) have no series, so their use
    stays null ("not measured").
  - The platform and idle lines carry no use, by design. Use is read per
    Deployment (plan decision 9).
- **Hours before the restart** (13:00Z and earlier) have no use, as
  expected. Their first read would have been before T011's code ran.

## T012: rollup on kind (`serendip-t018`)

The store held only 2026-12-05's hours, and the rollup only takes whole
days before the cutoff's day. So `serendipd` ran T012's build (`3edfecd`)
with `SERENDIP_COST_ROLLUP_AFTER=30m`, and the 00:30Z pass on 2026-12-06
rolled up 2026-12-05. A background job read the store read-only
(`rollupcheck.py`, kept outside the repo).

- **00:26Z, before the pass:** a snapshot of 2026-12-05's hours: 16
  hours, 26 node and holder rows, 2 nodes. It took per node and holder
  the sums of every requested, reconciled, claimed and used column, the
  count of measured hours, and per node the capacity, allocatable,
  overcommit and covered seconds.
- **00:30Z, the pass:** `serendipd` logged "daily pass: 1 days rolled
  up, 0 daily rows and 0 delivery records deleted" (nothing is 13
  months old yet).
- **00:36Z, after it:**
  - no hourly rows are left for the day;
  - `cost_day` has 26 rows and `cost_day_node` 2, and every column
    equals the snapshot's sums.
- **Rolled days match their hours: PASS.** Retention's deletes are
  covered by the fake-clock tests only, because the store has nothing
  13 months old.

## T014 spike: which pod labels name the release (kind, `serendip-t018`)

Read on 2026-12-05 from a running Component (`cmp-fe063aa1da` in
`env-b7166194a9`): its pod, its two ReplicaSets and the platform's
Deployment.

- **The pod's labels:** `openchoreo.dev/component`, `…/component-uid`,
  `…/environment`, `…/environment-uid`, `…/project`, `…/project-uid`,
  `…/namespace`, and Kubernetes' `pod-template-hash`. **No release
  name.**
- **The platform's Deployment** adds `openchoreo.dev/managed-by:
  renderedrelease-controller` and `…/rendered-release-name` (the
  binding, `cmp-fe063aa1da-env-b7166194a9`), not the release either.
- **The ReplicaSets:** revision 5 (0 replicas, an earlier rollout) and
  revision 6 (1 replica, the pod above), each with its own
  `pod-template-hash`.
- **So:** the release being reconciled is the newest ReplicaSet (the
  highest `deployment.kubernetes.io/revision`), and its pods match on
  `pod-template-hash`. Plan decision 14 is amended to say so.

## T014, T015, T016: delivery records on kind (`serendip-t018`)

Run on 2026-12-06 against `serendipd` rebuilt from `spec-030`, with the
insights deploy deadline set to 1 minute. A throwaway Project `t030c`
held three image Components (`good`, `bad`, `slow`, nginx or a missing
image) in one Environment. The records were read from the store,
read-only, because the delivery routes are T018's.

**T016, criterion 30 (the listing half): PASS.**
- At the first restart on the new build, `serendipd` logged "delivery
  backfill: 15 earlier deploys rebuilt from the audit log in 11ms", with
  no unreadable rows. The note under migration 13 marks it done.
- The 15 records (12 initial, 2 newRelease, 1 rollback) have
  `source = audit` and no ready, deadline or failure time.
- Later restarts didn't run it again.
- **"Not counted", through T019's routes: PASS** (2026-12-06, `serendipd`
  rebuilt from `spec-030` at `ce34e03`, `dev-up.ps1 -Restart`), on
  `t014-app`, which has 3 rebuilt records and 2 live ones:
  - `GET /v1/deliveries` (as `t014-reader`, 2026-11-07 to 2026-12-06)
    lists all 5. The 3 rebuilt ones (`initial`) have no ready time and
    `counted: false`, "rebuilt from the audit log". The 2 live redeploys
    are Ready and not counted, "shown beside the counted deploys". The
    answer says "complete from 2026-12-06T01:00:00Z", the first live
    record.
  - `GET /v1/insights/delivery`: the Environment defaulted to
    `t014-prod`, the pipeline's last stage (`chosen: false`), with 0
    deployment days, nothing settled, and the rebuilt record listed.
    With `environment=<t014-dev>` (`chosen: true`), the 2 rebuilt
    records and 2 redeploys are listed, none counted. Every limitation
    of criterion 28 is in both.
  - The same Application is readable as `t014-contrib` (Contributor on
    its Project), and its Project's answer has only `applications`, no
    total. `t023-other` gets 403, naming `serendip/deliveries/read` at
    the Application.
  - **Found and fixed:** rebuilt records read `outcome: progressing`, as
    if still rolling out. They now read `unknown`: after a restart on a
    build with the fix (`0ce1192`, 2026-12-06 09:32), `GET
    /v1/deliveries` as `t014-reader` lists t014-app's 3 rebuilt records
    as `unknown`, not counted, "rebuilt from the audit log", and its 2
    redeploys as `ready`, not counted.
  - 2 of the 15 rebuilt records have no Application (it wasn't stored
    when the backfill ran), so no route lists them. They're debris of
    deleted test Applications, aged out with the 13 months.
- **The L480's store** (a snapshot taken 2026-12-06 with SQLite's
  backup, from the spec 029 build; timed on a copy on the desktop):
  - spec 030's migrations took 3.8 ms;
  - the backfill took 7.0 ms for 596 Deployment audit rows, rebuilding
    6 deploys, all initial, with no ready time and every Project known,
    and no unreadable rows;
  - a second run didn't run.

  The L480's CPU is slower than the desktop's, but at this size it's
  milliseconds either way.

**T015, criterion 25 (live): PASS.**
- A build of `t014-pub` (public repo) recorded `committedAt`
  2026-11-09T09:36:18Z, the commit's committer date, beside its image.
- The next deploy of `t014-pub` to dev got a record with that build's
  ID and `committedAt`.
- At the restart, the build workflow was re-applied once with its new
  `committed` output (generation 2), and the builds package stayed
  Ready. No build was running.

**T014, criterion 23: PASS, after three fixes.**

| Case | Record |
|---|---|
| A good image | ready 15 s after its write |
| A missing image | failed 4.4 s, 5.5 s and 13.5 s after its write on three runs, before the 60 s deadline (an earlier 1 s was the stale read below) |
| A slow start | deadline set at exactly write + 60 s, then ready 28 s after it (lateReady), both kept |
| Replaced while progressing | superseded 9 s after its write, with no deadline or failure |
| Failed, then replaced | keeps `failedAt`, gains `supersededAt` |

- **The slow start** came from a Component that wasn't valid yet (its
  port had no name), fixed after the deadline, not from the image. A
  ResourceQuota holding the pods doesn't give a slow start: the platform
  reports the workload degraded, so the deploy fails (seen for `slow`).
- **Kinds:** the first deploy of each is initial. Env-only redeploys are
  redeploys. A missing image after a good one is newRelease. Going back
  to the release still running is a redeploy, because the failed deploy
  never ran.
- **The labels:** the ReplicaSets carry `openchoreo.dev/component` and
  `openchoreo.dev/environment`, the labels the provider selects by.

**Found, and fixed in T014** (`0f1232d`, `9a0db23`, `1d3d4b8`; RP-159).
Right after a write the platform still shows the previous rollout:
1. **A false failure.** A pass 120 ms after a redeploy that replaced the
   missing image read the previous rollout's ImagePullBackOff, before
   the new ReplicaSet existed. It marked the good image failed.
2. **An early Ready.** A pass 0.3 s after redeploying `t014-pub` saw the
   binding Ready for its new generation from the old workload. The new
   pod was created about a second later, and the platform's own Ready
   came 13 s later. `readyAt` is set once, so the lead time would have
   been short.
3. **A release recorded as having run.** The same stale Ready, 180 ms
   after a redeploy to the missing image, made the reconciler write it
   as `status.release`. The next deploy moved it into `status.history`,
   the rollback list. A later deploy back to it was classified as a
   rollback.

- **First fix, replaced:** comparing pod creation times with the
  write's time. The kind node's clock ran 13 s ahead of the host's
  (Docker Desktop's VM). It drifted back within 0.2 s later in the
  session.
- **The fix kept:** the provider reads pods for a failure only once the
  platform's chain has caught up with the binding:
  - the release synced;
  - the rendered release names this release and is applied;
  - the workload has observed its spec.

  It also confirms a Ready by the workload's rollout. The tracker and
  the reconciler's running release wait for that confirmation.
- **Rerun on the fixed build:**
  - A missing image failed before its deadline: 5.5 s, then 4.4 s after
    the write.
  - The good image that replaced it had no failure, and went ready 13 s
    after its pod started.
  - `t014-pub`'s redeploy went ready 26 s after its pod started, where
    it had been ready before the pod existed.
  - The Deployment's status kept the running release, and its history
    stayed empty, through a failed deploy.


## T018: the cost routes on kind (`serendip-t018`)

Run on 2026-12-06 against `serendipd` rebuilt from `spec-030` at
`fdc3263` (`dev-up.ps1 -Restart`), over 2026-12-05 and 2026-12-06 (the
answer ends at 02:00Z, the start of the current hour). No expenses are
entered there, so every answer was units only, with its `moneyNote`.

**Criterion 17 (project isolation): PASS.** As API keys: `t014-reader`
(Reader at `/`) and `t014-contrib` (Contributor on the Projects
t014-builds and t029, nothing at `/`).

| Request | Reader at `/` | Contributor on t014-builds |
|---|---|---|
| `GET /v1/costs` (scope `/`) | 200 | 403 |
| `GET /v1/costs/nodes` | 200 | 403 |
| `scope=Project/<t023-other>` | — | 403 |
| `scope=Project/<t014-builds>` | 200 | 200 |
| `scope=Project/<t029>` | — | 200 |

- The Contributor's answers have no `lines`, `categories` or
  `electricityEstimated`, and only their own Project's Deployments: 3 in
  t014-builds, 6 in t029.
- t014-builds' usage in its own answer (4.95 core-hours, 12.375
  GiB-hours) equals its group's at `/`.
- At `/`, the groups are the six Projects with rows. t030 and t030b are
  marked `deleted` (deleted on 2026-12-05); t030c, still stored, isn't.
- `/v1/costs/nodes` lists two nodes named `serendip-t018-control-plane`
  with different UIDs: the node re-registered with a new UID in T010's
  criterion 7 check. Each keeps its own capacity and coverage.

**Found and fixed:** idle and non-allocatable hold reconciled shares
with no requests, so showing `reconciled` only for overcommitment left
idle at 0 and the `/` total (56.2 core-hours requested) below capacity.
`reconciled` now appears whenever it differs from the request, with
`overcommitted` as its own flag.

**Criterion 9, through the query:** run read-only on the live store
(a throwaway program calling `analysis.Analyze`, deleted after), the
reconciled shares at `/` over the period equal the nodes' capacity
exactly: 237 600 000 millicore-seconds (66 core-hours) and
494 747 644 723 200 byte-seconds (128 GiB-hours, rounded), with idle
≥ 0.

Money (criteria 5, 6, 8) was checked by the unit and API tests; T024's
kind pass enters expenses.

## T020: the CLI and MCP on kind (`serendip-t018`)

**Criterion 31, CLI and MCP part: PASS** (2026-12-06). The CLI was built
from `spec-030` with T020's change, against the running `serendipd`
(the `ce34e03` build: T020 changes no route). Signed in as
`person:admin`.

- **CLI writes:**
  - `cost settings get`, then `cost settings set` with the same
    document (unchanged: no currency, deadline 1 minute);
  - `cost expense create` (a one-off networkEquipment expense, 30),
    `get`, `update` to 35, `list`;
  - `budget create` on `t030c` (50, 80% actual), `update` to 60,
    `list`;
  - `budget delete` and `cost expense delete`: each answered "Done"
    with its Approval's ID, and both lists were empty again.
- **CLI reads:**
  - `cost show` at `/` (with lines and categories) and at `Project/t030c`
    (its own groups, no `/` lines);
  - `cost nodes`: two rows for `serendip-t018-control-plane`, one per
    node UID. The node object was re-created on 2026-12-05 near 13:10Z,
    and the old UID's row reads not running;
  - `deliveries --application t014-app` and `insights delivery
    --application t014-app`.
- **MCP** (`serendip mcp` over stdio, as the signed-in admin):
  - 115 tools listed, among them `cost_analysis`, `cost_nodes`,
    `delivery_insights`, `delivery_records` and `insights_settings_get`;
  - each answered with its route's document;
  - `expenses_create` is an unknown tool.

## T022: budget notifications on kind (`serendip-t018`)

**Criteria 19 and 32: PASS** (2026-12-06). `serendipd` was the T022
build (`bf05cc6`), restarted at 06:20Z. Evidence:
`~/.serendip-t018/t030/t022/` (`evidence.txt`, `recv.jsonl`).

- **Set-up:**
  - currency EUR;
  - an asset Expense of 744 EUR linked to the kind node (1 EUR an hour
    in December);
  - a webhook channel `t022-recv` to a receiver on the host;
  - a platform Budget `t022-platform`: amount 158.125, thresholds 80%
    actual and 1000% forecast, the channel. 80% is 126.5.
- **06:26Z, the first sample:** spend 126 (the unobserved hours since 1
  December priced), quality `insufficient`, `Evaluated` True with reason
  `InsufficientData`. Nothing notified or sent; the forecast threshold
  stayed quiet (criterion 21).
- **07:00Z, the hour closes:** spend 127, crossing 126.5. One
  `notified` entry (80% actual, value 127), and one delivery to the
  channel, `sent` on its first attempt, ref `2026-12/actual/80`
  (criterion 32). The receiver got one `serendip.budget.v1` body: event
  `thresholdCrossed`, value and spend 127, quality `insufficient`, the
  console URL, and the summary "Budget t022-platform reached 80% of
  158.12 EUR in 2026-12: 127.00 EUR spent".
- **08:00Z, the next hour:** spend 128, still above 80%. No new
  `notified` entry, no new delivery, and nothing more at the receiver
  (criterion 19: once a month).
- **Written only on change:** the budget's version went 2 → 4 over the
  07:00Z crossing (the evaluator's write, then the delivery loop's
  record) and 4 → 5 at 08:00Z (spend 127 → 128).
- **Found and fixed:**
  - The summary showed 158.125 as 158.12 while the console showed
    158.13. Amounts now round half up (`a75d3a7`).
  - The code review after the check found two evaluation bugs that kind
    didn't show: a late sample could skip an hour, and a send retried
    after the month turned carried the new month's figures. Both are
    fixed with tests (`2439268`). The notification's console link now
    opens `/costs?tab=budgets`; that, with the new build, is checked by
    eye in T023's console check.

## T023 and T024: the cost and insights screens on kind (`serendip-t018`)

**PASS** (2026-12-06), by eye from screenshots and page text of every
new screen, taken in headless Chrome signed in as `admin`
(`~/.serendip-t018/t030/t023/`: `shots.mjs`, `links.mjs`, the PNGs and
texts; the first pass is in `before/`). `serendipd` and the console were
built from `spec-030` at `a286fda`, then `ce3bd94`.

- **The first pass found eight problems, all fixed and seen again on
  kind** (`fadddae`, `a286fda`):
  - the cost charts' text was scaled about 1.6 times: they now draw at
    their measured width, as `MetricChart` does;
  - "Electricity … 0.00 EUR (estimated)" with no watts or kWh price
    entered: the API now answers an estimate only when one exists;
  - a Deployment row said its Environment twice;
  - the node table's "18.3 (128 priced)" now reads "18.3 (of 128 hours
    with a price)";
  - a budget's sends now name the channel and time ("t022-recv: sent at
    2026-12-06 07:00");
  - rollout failures ran into their label, and "Incidents during a
    release" showed only "during, not caused by": now a count and
    "context only, never counted as a failure";
  - t030c's Insights didn't say from when its metrics are complete
    (criterion 28): every answer now does.
- **Costs page (`/costs`):**
  - the total 128.00 EUR labelled "entered, partly priced", with 28.5 of
    128 hours observed and 22.6 priced (18%);
  - the lines and Projects add up to it exactly (122.18 + 5.82);
  - the storage note ("no cost of its own in v1 … doesn't mean storage
    is free") and the allocation-policy note;
  - deleted Projects `t030` and `t030b` keep their history, marked
    "deleted, kept by ID";
  - the expense categories show "none recorded" where there are none;
  - the Nodes, Expenses, Budgets and Settings tabs each show their data
    and API request.
- **Priced and partly priced:** t030c's figures are "entered" (fully
  priced), the others "entered, partly priced".
- **Not shown on kind, checked otherwise:**
  - Units only: the console has no period control, and this month is
    priced. The API's answer for November (before the expense) has no
    cost, label `unavailable`, and the note "… units only: unpriced,
    not free". The screen's rendering of it is in `costs.test.tsx`.
  - The overcommitment flag: the kind node isn't overcommitted (0 in
    both). Its rendering is in `costs.test.tsx`.
  - A deleted Deployment's history: `t030b-burn` and `t030-web` keep
    their names and figures in `GET /v1/costs?groupBy=deployment` at
    `/`. In the console their deleted Projects show it, and those can't
    be opened.
- **Insights (T024):**
  - t030c-app's card: deployment days with their records, per-Component
    counts, lead time ("no counted deploys with a commit time", 3
    without one), rollout failures 6 of 7 with each failure linked,
    change fails 4 of 7, recovery median 22 s over 4, Incident
    resolution, and the nine limitations, completeness included;
  - the Project tabs: one row per Application, no total, and the shared
    limitations listed once;
  - **evidence links:** clicking a record link in Chrome opened the
    collapsed evidence and showed the row (`links.mjs`). Since
    `ce3bd94` the link also opens it itself, for other browsers;
  - **a hidden Incident:** a platform Incident (INC-18, no owner) was
    opened on a t029-shop Component. `admin` and `t014-reader` (Reader
    at `/`) saw 16 Incidents and 15 open. `t014-contrib` (Contributor
    on t029 only) saw 15 Incidents and 14 open: INC-18 was neither
    listed nor counted. It was deleted afterwards (204).
- **Checks:** typecheck, 281 tests, and the build at 162.8 KiB of 176.

## T025: the L480 (measurements and live re-runs)

**PASS** (2026-12-06), with two measures over target accepted by the
user, to be optimised later. Full detail, scripts and raw output:
`profiles/edge-1/bench/results/2026-12-06-spec030-cost/summary.md`.
Spec 030 (`6af361b`) is now the L480's service; the spec-029 binary and
the store backup are in `~/old-serendip-2026-12-06/`.

- **Criterion 33, against `main` (`4c40516`):**

  | Measure | Target | Result |
  |---|---|---|
  | Idle memory, collection on | within noise | +4.9 MiB: **accepted, RP-166** |
  | A sample with 50 Deployments, CPU | under 50 ms | 73 ms median: **accepted, RP-165** (criterion amended) |
  | The same sample, wall time | under 100 ms | 90 ms median: met |
  | Store after a simulated year | under 25 MB | 10.8 MB: met |
  | A Project's 30-day costs | under 200 ms | 151 ms median: met |
  | An Application's 90-day insights | under 200 ms | 21 ms median: met |

  - **Found and fixed:** K3s answered the sampler's pod list through its
    SQLite datastore in 6–850 ms, so a sample took about a second. The
    sampler now lists from the API server's watch cache
    (`resourceVersion=0`, `6af361b`): 5 ms a list.
  - `cmd/bench-cost` (new): `sample` times the real collector over the
    real sampler with 50 seeded Deployments; `year` drives the real
    collector, `CostUse`, the daily pass and the delivery store through
    13 months on a fake clock.
- **Live re-runs:**
  - **Criterion 9: PASS.** In every hour, capacity equals the sum of the
    lines exactly; idle ≥ 0; overcommitment 0; no duplicates.
  - **Criterion 11: PASS.** 14:00Z–16:00Z, three untouched hours: all
    6 Deployments exactly requests × 3 600 s each.
  - **Criterion 15: PASS.** Stopped at 13:47Z (after the 13:45Z sample),
    started at 13:55Z: "15m0s old: starting fresh", the 13:00Z hour
    2 700 s covered (75%, predicted before the stop), no duplicates.
  - **Criterion 17: PASS.** A Reader on t029 only: 403 at `/`, on the
    nodes, on `demo` and on the settings; its t029 answer is t029's five
    Deployments, no platform lines, identical to the Owner's.
  - **Criterion 23: PASS.** Good ready in 14 s; a missing image failed
    in 15 s, before the 1-minute deadline; a slow start timed out then
    went lateReady with both times; a deploy replaced while progressing
    superseded; a failed deploy replaced keeps `failedAt` and gains
    `supersededAt`. The deadline is back at 15 minutes and `t030l` is
    deleted.
- **Not money:** the L480 has no expenses or currency set, so its answers
  are units only. Money and its visibility were checked on kind (T018,
  T022, T023).


## T027: the last live checks on kind (`serendip-t018`)

Run on 2026-12-06 (17:18Z to 20:44Z) against the running `serendipd`
(the T023 build) as the `verifier` key (Owner at `/`). Evidence:
`~/.serendip-t018/t030/t027/` (the answers as JSON).

**Criterion 7, the expense half: PASS.** The kind node re-registered on
2026-12-05 at 13:13Z (T010), so its old UID `d50afb00…` was last seen at
13:10Z.
- An asset Expense of 744 EUR, one month from 2026-12-01 (1 EUR an
  hour), was linked to the **old** UID from 2026-12-01.
- `GET /v1/costs` at `/` (2026-12-01 to 17:00Z on 12-06, 137 hours):
  - the total is 137, the expense's hours exactly (criterion 8);
  - "no running node" holds 27, the hours from 2026-12-05 14:00Z, the
    hour after the old UID's last one closed;
  - unobserved hours hold 105.83, and the 4.17 hours the old UID was
    seen are priced on its lines.
- `GET /v1/costs/nodes`: the old UID has 137 priced hours; the new UID
  has none. The expense adds nothing to the new node.
- **Relinking** with `until` 2026-12-05 was refused (400, "until can't
  be before today (UTC): the hours before it are history"; criterion
  35). Relinked from 2026-12-06 (the old period ended that day, the new
  UID from it): "no running node" fell to 10 (to the end of 12-05), the
  new UID got 17 priced hours, and the total stayed 137.
- The Expense was then deleted.

**Criteria 18 and 32, on kind: PASS.** The audit log has three rows for
that Expense, each with the actor (`verifier`), the interface (`http`),
the time, the decision (`allow: Owner … at /`) and the document before
and after. The delete's row reads `approved: <Approval> by policy`: it
went through an Approval.

**Criterion 22, promotion and rollback live: PASS.** On `t014-app`
(`t014-pub`, pipeline dev → prod):
- `POST /v1/deployments/<dev>/promote` to `t014-prod` recorded a
  `promotion` (`via: promote`), counted, ready 17 s after the request,
  with its build and `committedAt` (criterion 25).
- A write putting prod back on the release it ran before recorded a
  `rollback`, not counted, ready 16 s after the request. Prod runs its
  earlier release again, as before the check.

**Criteria 26 and 27, the same two deploys: PASS.** `GET
/v1/insights/delivery` for `t014-prod`: the change fail rate is 1 of 1
(the promotion, rolled back), the rollout failure rate 0 of 1 (it
reached Ready), and deployment recovery is 116 s, from the promotion's
`readyAt` to the rollback's.
