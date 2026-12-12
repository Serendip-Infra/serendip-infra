# Plan: Spec 037, disable K3s's bundled Traefik

Status: Approved by the user, 2026-12-12 ("approve").

Spec: `spec.md` (approved 2026-12-12, "spec approved, write the plan").
Bug #515 (its research comment of 2026-12-12 is this plan's upstream
source; no further research was needed: T001 checks the rest live). No
new Go dependency, no new ADR: ADR 0011 is amended.

## Facts this plan rests on

| # | Fact | Source |
|---|---|---|
| F1 | K3s uninstalls a disabled addon (deletes its HelmChart; helm-controller runs an uninstall Job) and deletes its manifest. `traefik` and `traefik-crd` share one manifest. | #515 research (docs, helm-controller code) |
| F2 | `traefik-crd`'s CRDs are in `templates/`, so Helm deletes them on uninstall, **except** those annotated `helm.sh/resource-policy: keep`; the Gateway API CRDs carry it. Helm deletes a release's objects by its manifest, not by their labels: the `keep` annotation is the only guard. | #515 research; the L480 (all three Gateway API CRDs checked: `keep`, release `traefik-crd`) |
| F3 | K3s before v1.35.4 deleted the Gateway API CRDs when Traefik was disabled; Serendip pins v1.36.4. | K3s networking docs |
| F4 | `--disable` needn't match across servers (only `servicelb` must), but addon manifests aren't synced: keep every server the same. | K3s server CLI docs |
| F5 | K3s v1.36.4's chart (40.1.4) ships Gateway API **v1.5.1**; the L480's read v1.6.1 because Serendip's gateway provider upgraded them in place while Helm still owned them. Traefik running there. | read-only check and T001, 2026-12-12 |
| F6 | The bootstrap's server flags carry no `--disable` today (`agent/bootstrap/cni.go`); a server join passes the primary's settings as flags (`agent/ops/server.go`). | code |
| F7 | A Node's reported settings come only from its adoption's result (`reportedSettings` reads the last `adopt`). After a migration they'd be stale, and a later server join would copy them, Traefik included. | code (`core/reconcile/topology.go`) |
| F8 | The plan routes, CLI and MCP tools don't depend on a plan's goal or actions (the catalogue is generic); the console's types list them. | code |

**Confirmed by T001** (`verification.md`; no amendment needed), was unconfirmed: that on v1.36.4 the uninstall really keeps the
Gateway API CRDs and their objects; that a `config.yaml.d` drop-in with
`disable+:` adds to the disable list the way the agent's settings reader
assumes; what happens to `traefik.io` CRDs; that an uninstall where the
chart never installed (Serendip went first) ends cleanly.

## Decisions

1. **The migration is a topology plan**, not a new mechanism (the spec's
   unknown 3). A new goal, `removeBundledIngress`, reuses everything
   spec 031 built: the planner proposes it with its apply approval (a
   person decides; an AI agent's request waits), the runner runs its
   steps one checked step at a time, a failure stops it with the
   cluster's state, and the plan routes, CLI, MCP tools and console
   already show it (F8). Core says "the cluster's bundled ingress
   controller", never the product (constitution 1); "traefik" appears
   only in the provider and the agent.
2. **Detection is the Compute provider's**, read from the cluster, so it
   works on clusters adopted before this spec: a new method
   `NodeCluster.BundledIngress(ctx) (BundledIngress, error)` reports
   whether any part is present (its HelmCharts, Deployment, Service,
   installer pods), naming them. The Node reconciler puts a condition
   `BundledIngress` on the **primary** (True: "the cluster's bundled
   ingress controller is present and Serendip doesn't use it; plan …
   removes it"; False: none). Criterion 3.
3. **The planner proposes the plan** when the provider reports one
   present and no plan of this goal is already Proposed, Approved,
   Running, or Failed for the same inventory. It isn't proposed
   automatically again after a failure (as with spec 031's plans;
   **changed by Amendment 1**: it is). It
   is independent of the topology plans: it's proposed beside them,
   and **the runner starts only one plan at a time** (a new guard in
   `start`: another Running plan → wait). A join or promotion changes
   the inventory and supersedes a proposed one, which is then proposed
   again for the new members.
4. **The steps** (`core/topology.PlanRemoveBundledIngress`):
   1. `snapshotObjects` (exists), with the Gateway API definitions and
      objects now counted (decision 7);
   2. `claimDefinitions` (new, cluster-wide): every Gateway API CRD
      that is unowned or owned by K3s's chart (another release's is left
      alone) gets
      `helm.sh/resource-policy: keep` if missing, and loses Helm's
      ownership (`meta.helm.sh/release-name`, `-namespace`,
      `app.kubernetes.io/managed-by: Helm`). The `keep` comes first: it
      is what protects them (F2);
   3. `disableBundledIngress` (new, one step per control-plane member,
      the primary last): the agent's new operation on that machine
      (decision 5); its check: the machine Ready again, and its
      reported settings disabling the bundled ingress;
   4. `compareObjects` (exists): every object counted at step 1 present,
      same IDs;
   5. `finalCheck` (exists, by goal): no part of the bundled ingress
      left (its uninstall is asynchronous, so this waits, within
      `PlanStepTimeout`), no Helm ownership on the definitions, the
      members' settings agree.
5. **The agent's operation, `disableBundledIngress`** (new
   `NodeOperationType`, params none): writes
   `/etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml`
   (`disable+: [traefik]`), restarts K3s (`k3s` or `k3s-agent`'s unit;
   on a worker it's refused: `--disable` is a server flag), waits for
   the unit and its Node Ready (as `restartCluster` does), and returns
   its settings read afresh (the result key `settings`, as `adopt`'s).
   Idempotent: when the file is already there and the running K3s
   started after it, it doesn't restart.
6. **Reported settings follow the latest report** (F7):
   `reportedSettings` reads the last succeeded `adopt` **or**
   `disableBundledIngress` with a `settings` result. Drift checks and
   server joins then see the migrated settings. Criterion 2.
7. **The snapshot counts the Gateway API's definitions**: the
   provider's `ManagedObjects` adds the `gateway.networking.k8s.io`
   CRDs, by UID. An uninstall can lose a route only by deleting its
   definition, so the definitions are what the comparison needs. The
   routes themselves aren't counted: people and their tools delete and
   re-create them, which would fail the HA plan's comparison, an
   unrelated plan (T003's review). The HA plan's comparison gains the
   definitions, which it never touches.
8. **New installs get the same drop-in**: the bootstrap writes the
   decision-5 file before installing K3s, so a new primary never
   installs Traefik, and the agent's settings reader, the drift check
   and the detection see one mechanism. A server join adds
   `--disable=traefik` through the primary's settings (F6). Criterion 1.
9. **The Gateway API stays Serendip's, unchanged:** the gateway provider's
   `EnsureCRDs` keeps its rules (create, upgrade older, never downgrade).
   A cluster whose bundle is newer than kgateway supports is reported by
   the existing gateway health, not changed (spec: out).
10. **Footprint is measured, not assumed** (constitution 4): the primary's
    memory before and after, on a Google Cloud VM and the L480, into
    `profiles/edge-1/bench/results/` and the risk register.
11. **Branching:** this spec's code builds on spec 031's (plans, the
    agent's operations), which isn't merged yet. `spec-037` branches
    from `spec-031`. Spec 031's PR merges first (after its T028 runs on
    the migrated L480 and T029), then 037's PR, rebased on `main`, shows
    only its own commits. The L480 runs `spec-037`'s build for T028.

## Amendment 1 (T008, approved 2026-12-12)

T008's live run on Google Cloud found three things the unit tests
couldn't (`verification.md`, "T008"). The user chose the first two.

- **F1, re-proposed after a failure** (decision 3 changed): a failed
  step's message says "apply a new plan", but the planner didn't
  propose one until the machines changed, and a person can't create a
  plan. Now the removal is proposed again while the controller is
  present, Failed or not; its steps are safe to repeat and the new plan
  waits for a person like the first. Spec 031's plans keep the old rule.
  RP-193 updated.
- **F2, the preview names and counts** (criterion 4's wording): the
  apply approval's consequence names each server in restart order, the
  primary marked, and the number of gateway definitions kept, read when
  the approval is filed (`NodeCluster.BundledIngress` gains
  `Definitions`). An unread count is left out, not guessed.
- **F3, the controller's own objects aren't counted** (a bug, fixed): the
  snapshot (decision 7) counted Traefik's Deployment and Service and K3s
  ServiceLB's DaemonSet for that Service, because `kube-system` is a
  platform namespace; the comparison then failed on exactly what the
  plan removes. The provider's `ManagedObjects` now leaves out the
  bundled controller's objects (the Deployment and Service only with its
  chart release's mark, the DaemonSet by ServiceLB's labels for that
  Service), and `BundledIngress` lists the DaemonSet as a part, so the
  final check waits for it. The HA plan's comparison loses only these
  objects (contract-guardian: not a meaningful weakening).

## Interfaces and types

- `core/resource`: `PlanGoalRemoveBundledIngress`; actions
  `PlanClaimDefinitions` (cluster-wide), `PlanDisableBundledIngress`
  (per Node); `OpDisableBundledIngress` (validation: no params; the
  control-plane-only rule can't be checked there, which sees no role: the
  plan builder emits it only for members, the runner re-checks the Node's
  role before creating it, and the agent refuses on a worker); `NodeConditionBundledIngress`.
- `core/reconcile.NodeCluster`: `BundledIngress(ctx) (BundledIngress,
  error)` (`Present bool`, `Parts []string`);
  `ClaimGatewayDefinitions(ctx) (int, error)` (how many were changed;
  idempotent).
- `core/topology`: `PlanRemoveBundledIngress(inv Inventory) (resource.
  TopologyPlanSpec, error)`; `Inventory.BundledIngress bool`.
- `agent/ops`: the `disableBundledIngress` handler; `agent/bootstrap`:
  the drop-in.

## Files touched

- `core/resource/topologyplan.go`, `nodeoperation.go`, `node*.go`
  (condition), tests.
- `core/topology/plan.go` (+ recommend's inventory), tests.
- `core/reconcile/nodecluster.go`, `topology.go` (proposal, steps,
  `clusterState`, the one-plan guard, `reportedSettings`), `node.go`
  (the condition), tests.
- `providers/compute/kubernetes/ingress.go` (new: `BundledIngress`,
  `ClaimGatewayDefinitions`), `provider.go` (`managedKinds`), tests.
- `agent/ops/` (the operation), `agent/bootstrap/` (the drop-in), tests.
- `ui/src/api/types.ts`, `ui/src/lib/nodes.ts` (goal, actions,
  condition labels), tests.
- Docs: ADR 0011 (amendment), `bootstrap-agent.md`, `gateway.md`,
  `operations.md` ("The bundled ingress controller": the plan, by hand
  if it stops, re-enabling Traefik), `build-vs-adopt.md`,
  `deployment-profiles.md` (edge-1's components), the risk register.

## Risks

- **The uninstall deletes the Gateway API CRDs anyway** (a K3s or Helm
  behaviour the research missed): every Gateway and route would go.
  - Guarded three ways: T001 checks it live before any code; step 2
    sets `keep` before any restart; the snapshot and comparison stop
    the plan at once, naming what's gone.
  - Recovery: the gateway provider re-creates the definitions from its
    pin on its next re-ensure; Serendip's own Gateway and routes come
    back from their reconcilers (the gateway foundations loop, each
    Component's Bindings). A route a person made by hand is gone
    unless they keep a copy: the plan takes no object backup (a full
    export would outgrow a plan's status). The approval's preview and
    `operations.md` say so. Accepted as RP-193.
- **`traefik.io` CRDs are deleted** (F2, not `keep`): nothing in
  Serendip uses them; a person's IngressRoutes would go. The approval's
  preview says so.
- **The primary's API restarts** (a minute): workloads keep running;
  the same as spec 031's conversion. On one machine, unavoidable.
- **A server that doesn't come back** stops the plan with the others
  untouched (one at a time, the primary last).
- **Two plans approved together** would have run at once before; the
  one-plan guard fixes it for every goal.

## Not done

- Serving on 80/443, disabling ServiceLB, v1.37's `gateway-api-crd`
  switch, managing Traefik for anyone, downgrading a newer Gateway API
  bundle (spec: out).
- A backup of the Gateway API objects (Risks; RP-193).
- Re-enabling Traefik through Serendip (by hand only, documented).
