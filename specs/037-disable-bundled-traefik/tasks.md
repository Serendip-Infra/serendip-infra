# Tasks: Spec 037, disable K3s's bundled Traefik

Status: Approved with `plan.md`, 2026-12-12 ("approve").

[P] parallel-safe with the task before; [A] subagent-eligible (tests,
docs). Every task's Verify line runs before it's marked done.

### T001: POC on a throwaway VM

- **Do:** one Google Cloud VM (T002 of spec 031's scripts, `small3-1`
  only). Case A, Traefik first: bootstrap K3s v1.36.4 as today, wait for
  Traefik, install the Gateway API objects Serendip makes (a Gateway, an
  HTTPRoute), then by hand what the plan will do: `keep` and the Helm
  ownership removed on the Gateway API CRDs, the drop-in
  (`disable+: [traefik]`), K3s restarted. Case B, Serendip first: a
  fresh K3s, the Gateway API CRDs applied before Traefik's chart runs
  (its installer crash-loops), then the drop-in and a restart. Case C:
  a new K3s with the drop-in written before the install.
- **Files:** `verification.md`.
- **Verify:** recorded for each case: the Gateway API CRDs and objects
  kept with the same UIDs (A); the `traefik.io` CRDs' fate; Traefik's
  HelmCharts, Deployment, Service, ServiceLB pods and installer pods
  gone, and how long the uninstall took (A, B); no Traefik ever (C);
  the agent's settings reader (`agent/ops` settings, run on the VM)
  showing `disable=traefik`. Teardown leaves nothing billable. A
  surprise changes `plan.md` (an amendment) before T002.
- **Done as (2026-12-12):** all three cases as planned
  (`verification.md` "T001"). A: every Traefik part gone 32 s after a
  13 s restart; the 8 Gateway API CRDs and the GatewayClass, Gateway
  and HTTPRoute kept their UIDs; the 31 Traefik CRDs deleted. B:
  installers gone 43 s after the restart, the CRDs untouched. C: no
  Traefik ever. The agent's reader shows `disable=traefik`. No
  amendment; F5 corrected (K3s ships v1.5.1; the L480's v1.6.1 is
  Serendip's in-place upgrade). Teardown: only `default` left.

### T002: Resource types

- **Do:** `PlanGoalRemoveBundledIngress`; actions `claimDefinitions`
  (cluster-wide) and `disableBundledIngress` (per Node), in the
  validator's lists; `OpDisableBundledIngress` (no params);
  `NodeConditionBundledIngress`.
- **Files:** `core/resource/topologyplan.go`, `nodeoperation.go`, the
  Node condition's file, tests.
- **Verify:** `go test ./core/resource/` passes, with cases for the new
  goal, both actions' Node rules, and the operation's validation.

### T003 [P]: The Compute provider

- **Do:** `NodeCluster.BundledIngress` and `ClaimGatewayDefinitions`
  in core's interface; their Kubernetes implementation
  (`providers/compute/kubernetes/ingress.go`): the parts read from the
  cluster (HelmCharts `traefik`, `traefik-crd`, the Deployment and
  Service, installer pods); the claim as merge patches (`keep` added,
  Helm's annotations and label removed), on the Gateway API CRDs
  (the chart installs no admission policy, T001), idempotent. `managedKinds` gains the
  Gateway API CRDs and objects (any namespace; an absent CRD skipped).
- **Files:** `core/reconcile/nodecluster.go`,
  `providers/compute/kubernetes/ingress.go`, `provider.go`, tests; the
  core test fake.
- **Verify:** `go test ./providers/compute/... ./core/reconcile/`
  passes: present / absent / installer-only; the claim's patches, and a
  second claim changing nothing; the snapshot with and without the
  Gateway API.
- **Done as (2026-12-12):** as described, except the snapshot counts the
  Gateway API **definitions only** (by UID), not their objects:
  contract-guardian found that counting people's routes would fail spec
  031's HA comparison whenever a route is re-created, and an uninstall
  can lose a route only through its definition (plan decision 7
  updated). The claim takes over only K3s's chart's ownership; another
  release's definitions are left. Tests: present / installers only /
  gone / no HelmChart kind (404); the claim's patch, another release's
  CRD skipped, an undecodable CRD of another group skipped, a second
  claim changing nothing; the snapshot's definitions.

### T004 [P]: The agent: the operation and the bootstrap

- **Do:** the `disableBundledIngress` handler (refused on a worker;
  writes the drop-in; restarts K3s unless already in effect; waits for
  the unit and Node Ready; returns `settings`); its verify. The
  bootstrap writes the same drop-in before installing K3s.
- **Files:** `agent/ops/`, `agent/bootstrap/`, tests.
- **Verify:** `go test ./agent/...` passes: the file's content; a
  worker refused; no restart when already in effect; the result's
  settings include `disable=traefik`; the bootstrap writes the file
  before the install runs.
- **Done as (2026-12-12):** as described. "Already in effect" means the
  unit's current run started after the drop-in was written, read as
  Unix seconds (`systemctl show --timestamp=unix`: a zone abbreviation
  such as `+0530` wouldn't parse); unknown means restart, which is safe
  to repeat. A later config that replaces the `disable` list fails the
  operation with the settings it read. The bootstrap's pre-install
  writes are one `prepare(root, opts)`, tested; `--dry-run` prints the
  drop-in.

### T005: The plan and the planner

- **Do:** `core/topology.PlanRemoveBundledIngress` (steps as decision
  4, members in order, the primary last); the inventory's
  `BundledIngress`; the planner proposing it (decision 3); the runner's
  steps (`claimDefinitions`, `disableBundledIngress`, `finalCheck` by
  goal) and their `clusterState`; the one-plan-at-a-time guard in
  `start`; `reportedSettings` following the latest report; the primary
  Node's `BundledIngress` condition (the Node reconciler).
- **Files:** `core/topology/`, `core/reconcile/topology.go`, `node.go`,
  tests.
- **Verify:** `go test ./core/...` passes: one machine and three
  members (each a step, the primary last); a failure at each step stops
  the plan with its state; the final check waits for the uninstall,
  then fails after the timeout; not proposed when absent, nor again
  after a failure; a second approved plan waits for the first; a server
  join after the migration carries `disable=traefik`; the condition on
  the primary only; the runner refuses to create the operation for a
  Node that isn't a control-plane member.
- **Done as (2026-12-12):** as described. The planner reads the
  primary's `BundledIngress` condition (the Node reconciler reads the
  cluster, once per pass), not the cluster itself; the inventory's flag
  stays out of its version, so the removal doesn't supersede an HA plan.
  Not proposed while the cluster is changing; an unhealthy member
  refuses it. The step's check: the machine Ready and the agent's
  settings carrying a `disable` value (core can't name the product). The
  final check, for this goal, counts control-plane machines, not
  datastore members (an embedded datastore has none: the one-machine
  unit test found it), allows an even count it started from, calls the
  idempotent claim again (0 changed is the check), compares each
  member's settings with the primary's, then sets the primary's
  condition False itself so the planner can't re-propose from a stale
  one. The apply approval's preview carries a `consequence` (restarts,
  the controller's own definitions deleted, no copy taken).

### T006 [P]: The console

- **Do:** the goal, both actions and the condition in the console's
  types and labels; the plan page shows the new steps.
- **Files:** `ui/src/api/types.ts`, `ui/src/lib/nodes.ts`, tests.
- **Verify:** `npx tsc --noEmit` and `npx vitest run` pass; the bundle
  size check passes.
- **Done as (2026-12-12):** as described: the goal and both actions in
  `types.ts`, their words in `nodes.ts` (the plan page and list were
  already generic, so they show the new steps). Beyond the list: the
  primary's node page shows a notice from the server's `BundledIngress`
  condition (`bundledIngressNote`, primary and True only), pointing at
  the plans. Typecheck, 307 tests and the build pass; bundle 172.0/176
  KiB gz (was 171.8).

### T007 [A]: Docs

- **Do:** ADR 0011 amended; `bootstrap-agent.md`, `gateway.md`,
  `deployment-profiles.md`, `operations.md` ("The bundled ingress
  controller": the plan, by hand if it stops, re-enabling Traefik),
  `build-vs-adopt.md`; RP-193 (no object backup) and the footprint's
  entry once measured.
- **Files:** those docs.
- **Verify:** docs-keeper finds no mismatch with the code;
  `grep -ri traefik core/` finds nothing.
- **Done as (2026-12-12):** as described. ADR 0011 gains an
  "Amendment" section; `operations.md` "The bundled ingress controller
  (spec 037)": the plan, a by-hand finish (the claim loop skips another
  release's definitions, as the code does), putting Traefik back;
  `deployment-profiles.md` (edge-1, the plan, settings a join copies);
  `build-vs-adopt.md` (one built row, two rejected); RP-193. Found while
  writing it: a by-hand finish leaves the members' recorded settings
  stale (they come only from agent operations), so a later server join
  copies Traefik back on, and a second plan removes it; written into
  RP-193 with a revisit trigger. The footprint's entry waits for T008
  and T009's measurements. docs-keeper: one mismatch (that loop) and a
  stale line in the footprint doc, both fixed. `grep -ri traefik core/`
  finds nothing.

### T008: Live on Google Cloud

- **Do:** three VMs with this spec's build. A primary bootstrapped
  fresh, `serendipd` started at once (criterion 1, then once more after
  a delay); a cluster bootstrapped with the old build (Traefik first) so
  the plan has work, run on one machine, then on three members
  (criteria 2–9, 7 with the API polled through the restarts); the
  footprint on the VM.
- **Files:** `verification.md`.
- **Verify:** criteria 1–11 checked live with their evidence;
  teardown leaves only the `default` network.
- **Done as (2026-12-12):** four runs (`verification.md` "T008"):
  new install with `serendipd` at once and after 5 min (1); joins and
  an HA plan (2); Serendip first on one machine (3, 6, 8, 9); Traefik
  first on three members, the L480's case (3, 4, 5, 7, 9, 11). Criteria
  1–9 PASS live; 10 through the API and CLI, the console and MCP in
  T009; 11 measured here, the L480 in T009. Found and fixed under plan
  **Amendment 1** (the user chose F1 and F2): F1, the removal is
  proposed again after a failure; F2, the preview names each server and
  counts the definitions kept; F3, the snapshot counted Traefik's own
  Deployment, Service and ServiceLB DaemonSet, so the comparison failed
  on what the plan removes (the provider now leaves them out;
  `BundledIngress` lists the DaemonSet). All three were re-checked live.
  contract-guardian: pass, its three notes folded in. `go vet ./...`
  and `go test ./...` pass. `operations.md` and RP-193 updated.
  Teardown: only `default` left.

### T009: The L480

- **Do:** `spec-037`'s build on the L480 (backup first); the primary's
  condition and the proposed plan; approve; the footprint before and
  after.
- **You:** the `sudo` steps (installing the build).
- **Files:** `verification.md`, `profiles/edge-1/bench/results/…`,
  the risk register.
- **Verify:** criteria 3, 4, 5 and 11 on the L480 with evidence; its
  routes answer and its workloads are healthy after; spec 031's T028
  can then start.
- **Done as (2026-12-12):** as described (`verification.md` "T009").
  The store backed up, `spec-037`'s build installed, the agent channel
  on (the user's `sudo` steps), the L480 adopted as the primary; the
  condition named every Traefik part, the plan was proposed with its
  approval, and the user approved it in the console. Succeeded in 40 s
  (K3s's restart 20 s): 98 objects kept with their IDs, the 10 Gateway
  API definitions Serendip's, no Traefik part or `traefik.io` CRD left.
  The API down in 1 of 237 samples; ThunderID's route answered
  throughout. Criteria 3, 4, 5, 9, 10 (console and MCP too) PASS, 11
  measured (pod 36 MiB; the K3s restart's own reset not separable,
  RP-194). Found outside the spec: an app route already timing out (F1)
  and the join report's link speed (F2), reported to the user.

### T010: Close the spec

- **Do:** `verification.md` complete; epic body rewritten; #515 closed;
  the PR from `spec-037` after spec 031's merges (decision 11).
- **Files:** `verification.md`, `docs/PROGRESS.md`.
- **Verify:** every task issue closed; `go test ./...`, `go vet ./...`
  and the UI's tests pass on the branch.
- **Done as (2026-12-12):** `verification.md` "T010": criteria 1–13
  PASS. Issues #517–#525 closed; `go vet ./...`, `go test ./...`, `npx
  tsc --noEmit` and `npx vitest run` (308 tests) pass on the branch
  with `main` (spec 031) merged in. Found: spec 031's merge brought a
  `disable=traefik` test value into `core/resource/node_test.go`;
  changed to a neutral value (contract-guardian: pass). The epic body
  rewritten; the PR closes #516 and #515.
