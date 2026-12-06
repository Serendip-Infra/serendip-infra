# ADR 0028: Cost and delivery insights are computed by Serendip

Status: Accepted
Date: 2026-12-05 (accepted 2026-12-06, spec 030 T026)

## Context

OpenChoreo's portal offers cost analysis and DORA metrics; spec 020 left
both out. Spec 030 brings them back, for a platform that runs on one old
laptop and has no cloud bill to read.

The constraints:
- **There's no bill to read.** On-premises hardware, electricity and
  internet are costs the Owner knows and Serendip doesn't. They have to
  be entered, and anything measured has to be kept apart from them.
- **Cost must work without the observability package.** That package
  (and its Prometheus) is optional, so cost can't depend on it.
- **The node is small.** No new component, database or in-cluster
  service; one new ops goroutine at most.
- **A restart must lose nothing** that was already measured.
- **Serendip Cloud is deferred, not ruled out** (the PRD). Nothing
  self-hosted may carry SaaS weight, but nothing may block it either.

The references (spec 030 "The references"): Azure Cost Management's cost
analysis, budgets and forecast; DORA's metric definitions; OpenCost.

## Decision

1. **Three layers, never mixed.**
   - **Resource units,** measured: CPU in millicore-seconds, memory and
     storage in byte-seconds, as int64.
   - **Expenses,** entered by an Owner: asset (amortized), one-off,
     recurring and bill. The kind decides the class (CAPEX or OPEX) and
     how the amount spreads over hours, exactly in millionths.
   - **Money,** derived at query time in micro-units (int64), never
     stored. Every figure is labelled measured, entered, estimated or
     unavailable.

   The pricing and the delivery metrics are pure functions in
   `core/cost` and `core/delivery`: no I/O, no clock.
2. **Two kinds of storage, by who writes them.**
   - **Resources** (audited, RBAC'd, generic CRUD) for what people
     write: `InsightsSettings` (a singleton at `/`), `Expense`, `Budget`.
   - **Plain tables** (migration 0013, written only by `serendipd`, not
     audited per row, like `audit_log` and `sequences`) for what Serendip
     measures: hourly and daily cost rows, attribution snapshots,
     delivery records. They're high-volume, never edited by a person,
     and a resource each would cost an audit row each.
3. **Durable sampling.** One collector goroutine samples every 5
   minutes, UTC-aligned. Each sample's unapplied interval is applied in
   one transaction with the per-node progress, so a crash re-applies the
   same span and a replay applies nothing. Gaps are counted as uncovered,
   never filled.
4. **Reconciled shares, per interval.** Accounting is on requests (the
   scheduler's effective request), never on use. In each interval a
   node's holders get their request × min(1, allocatable ÷ requested);
   idle, overcommitment and non-allocatable are their own lines. So the
   lines add up to the node's capacity, and an overcommitted 10 minutes
   scales only those 10 minutes. Measured use is shown beside requests,
   never charged.
5. **Shared costs stay at `/`.** Expenses not linked to a node are
   shared infrastructure, a line of its own, never spread over Projects.
   Expenses, settings, shared lines and node capacity exist only at `/`;
   a Project's cost is its own Deployments' units, priced. That keeps
   the Serendip Cloud boundary: there `/` would be the operator's view,
   and a customer's units could be priced with customer-facing rates
   instead, with the same units, collection and history.
6. **Delivery records, opened by the API and advanced by the
   reconciler.** A person's write that changes a Deployment's release or
   overrides opens a record in the same transaction. The reconciler,
   already passing by, classifies it (`initial`, `newRelease`,
   `promotion`, `rollback`, `redeploy`) and records its outcome times
   (`readyAt`, `deadlineAt`, `failedAt`, `supersededAt`,
   `rolledBackBy`). No watch, no new goroutine.
7. **"DORA-aligned", with two failure measures.** Insights are per
   Application and Environment: deployment days, change lead time
   (nearest-rank median and P90), deployment recovery and Incident
   resolution. They're never called a complete DORA measurement, and
   every answer lists what's missing. Two failure measures are never
   presented as the same thing:
   - the **rollout failure rate** (platform-observed, not DORA):
     deploys the platform reported failed, or that timed out and never
     became Ready;
   - the **change fail rate** (DORA-aligned): deploys that needed a
     person, a rollback after Ready or a new deploy ending a failure,
     labelled "counts only interventions Serendip can see".

   An Incident during a release is context, never a failure.

## Alternatives

- **OpenCost (CNCF).** It prices on-premises nodes from a price sheet
  and reports idle as its own line, both taken from it. Rejected
  because Prometheus is a hard dependency, and cost must work without
  the optional observability package; it's also heavier than a few
  hundred lines of arithmetic over data Serendip already reads.
- **A resource per measured row.** Rejected: an audit row per sample
  and per hour, for data no person writes.
- **Charging the larger of request and use.** Rejected: the lines
  would no longer add up to capacity. Use is shown, not charged.
- **Spreading shared costs over Projects.** Rejected: any key would be
  a guess, and it would put the operator's expenses below `/`.
- **Grouping Component deploys into Application releases by time.**
  Rejected as a guess; deployment days are counted instead, with
  per-Component counts beside them.

## Consequences

- One write transaction every 5 minutes (measured in M8; a risk-register
  entry).
- `readyAt` is set on a reconciler pass, up to about 30 s late.
- The builds workflow gains a commit-time output, so its template is
  re-applied once.
- Deploys before the spec are rebuilt from the audit log without ready
  times; metrics say from when they're complete.
- The currency is fixed once used; there's no conversion in v1.
- Budgets are evaluated hourly on the collector's goroutine and notify
  through spec 024's delivery loop as `serendip.budget.v1` (RP-163).
- The console's JS budget rose from 160 to 176 KiB for the cost and
  insights screens, drawn as plain SVG (RP-164).
- Measured on the L480 (spec 030 T025): a 5-minute sample with 50
  Deployments takes 73 ms of CPU, over the 50 ms target (RP-165), and
  `serendipd` idles 4.9 MiB higher (RP-166). Both are accepted, to be
  optimised later. A simulated year's store is 10.8 MB, and the cost and
  insights queries answer in 151 ms and 21 ms (median).
