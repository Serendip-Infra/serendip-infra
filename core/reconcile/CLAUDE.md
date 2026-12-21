# core/reconcile — reconciliation engine

- Reconcilers are idempotent and context-aware (core/CLAUDE.md's hard
  rule, spec 003's whole point): re-running `Reconcile` with no drift must
  not call `store.Update` — check computed vs. stored state before
  writing, don't write unconditionally.
- Single goroutine, sequential dispatch at this scale (edge-1: dozens of
  resources, not thousands). Do not add worker pools/concurrent
  reconciliation speculatively — that's a later-scale concern (Phase 4
  small-3+), revisit only once it's a measured problem.
  - The one measured exception: `packagejob.go` runs a package's
    install/removal in a background goroutine (at most one per package),
    because Helm outlives the 10 s reconcile (spec 022 T013, RP-045).
    Dispatch itself stays sequential; the goroutine only runs the
    installer.
  - The second: the alert evaluator (`alerts.go`, spec 024) runs its
    condition queries 2 at a time (plan decision 2), because 200 rules a
    minute at up to 460 ms each won't fit one at a time. It's an ops loop
    beside the engine, not reconcile dispatch. So are its delivery loop
    (`delivery.go`) and the heartbeat (`heartbeat.go`), each one goroutine.
  - Later ops loops, one goroutine each: the Investigation reaper
    (`investigations.go`, spec 029) and the cost collector
    (`costcollector.go`, spec 030), which samples at each 5-minute mark.
    The budget evaluator (`budgets.go`, spec 030) adds no goroutine: it
    runs on the collector's, through `CostCollector.OnApplied`, after
    each hour closes (RP-163). A new loop needs a measured reason, and a
    hook on an existing one is preferred.
  - A platform backup (`platformbackup.go`, spec 038 plan decision 4) runs
    from the stop to its last upload in one goroutine, one backup at a time.
    The Secrets and sign-in services are down meanwhile, so waiting for the
    next reconcile would lengthen the outage. `Close` ends it, starts the
    services and waits, before the store closes. A backup found in `Copying`
    or `Uploading` with no goroutine was cut short, and fails.
- After a restore Serendip is paused (`pause.go`, spec 038 plan decision 9):
  `serendipd` starts the engine, the ops loops, the networking loop, the
  built-in runner and the agent channel only once `Pause.Resumed` closes.
  The platform services' setup and repairs run while paused (they act on
  the platform's own components, never an app's). A new loop that acts on
  apps, sends, or writes the store waits for the resume too.
  After the resume (T014): a Volume's choice is only noted
  (`Status.Resume`); `resumeStep` carries it out once it has seen the
  storage is gone, and keeps storage that came back. A source Component's
  apps wait on `RestoredImages` until its image is found or built again.
- Reuse `core/graph.ResourceRef` (Kind, ID) as the kind-agnostic resource
  identifier — do not invent a second one.
- No vendor product names in identifiers/comments-as-behavior (constitution
  rule 1 applies here same as everywhere else in `core/`) — this package
  drives providers generically (`HealthCheckContract`), it never mentions
  a specific provider.
- `event.InProcessBus` handlers "run on the publishing goroutine... must
  be fast and non-blocking" (its own doc comment) — the Engine's bus
  subscription must only enqueue (non-blocking channel send), never call
  `Reconcile` directly from the event handler.
- Reconciler-driven mutations get their own audit identity
  (`InterfaceName`/`ActorName` in audit.go) set by the Engine on the
  context passed into `Reconcile` — individual `Reconciler`
  implementations should not set these themselves.
  - The one deliberate exception: builds Serendip starts itself (a
    source Component's first build, and auto-build) are created as
    `system:auto-build` (`AutoBuildActor`), through `audit.WithActor` on
    that one Create (spec 022 T007).
  - Ops loops outside the Engine set their own identity once per pass,
    with `audit.WithActor` and `audit.WithInterface`: `system:alerts`
    (the evaluator, delivery loop and heartbeat), `system:investigations`
    and `system:budgets`.
- No `core/` package imports `providers/` (constitution rule 2) — this
  package is no exception: it reaches providers only through the
  interfaces in `core/provider` (`.claude/scripts/check-imports.sh`).
