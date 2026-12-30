# Tasks: spec 041, Node pools and cluster access

Status: Approved by the user, 2026-12-30, with `plan.md`.

- **[P]** can run beside the task before it. **[A]** can be done by a subagent.
- `contract-guardian` runs before each commit under `core/` or `providers/`.
- Trials use throwaway kind clusters. Staging gets a change only after it passed there.
- Each task's commit closes its issue and is pushed to `spec-041`.

## Foundations

### T001: The trials
- **Do:** try, on throwaway clusters: placement by policy and borrowing; going back under steady requests; whether OpenChoreo keeps a readiness check, spreading and a restart; a shell, a port-forward and long watches through a proxy.
- **Files:** `testdata/trials/`, `testdata/t001-results.md`.
- **Verify:** each has a result with numbers. No request fails while an app goes back. A decision that fails is changed and brought to the user before any building.

### T002: Two ADRs [P] [A]
- **Do:** ADR 0038, placement by admission policy; ADR 0039, cluster access through Serendip.
- **Files:** `docs/decisions/0038-*.md`, `0039-*.md`, `docs/build-vs-adopt.md`.
- **Verify:** `contract-guardian` finds no conflict with the constitution.

## Pools

### T003: The model and the API
- **Do:** `NodePool`, a Node's pool, the migration, which pool Serendip recommends at a join and choosing another, changing it with an Approval that lists what moves, and a Component or an Environment asking for a named pool.
- **Files:** `core/resource/`, `core/store/sqlite/`, `core/policy/`, `core/reconcile/approval_nodes.go`, `api/`.
- **Verify:** table tests; an install from the last release comes up with its machines in the right pools; one machine alone has nothing to set.

### T004: Placement
- **Do:** decisions 1 to 3: labels, taints, the policy, borrowing or waiting, named pools, and what waits and why.
- **Files:** `core/reconcile/`, `providers/compute/kubernetes/`.
- **Verify:** on kind with 4 nodes, platform pods, apps and builds land in their pools and none of them on a control-plane machine; an app that asks for a named pool runs only there; with the apps machine off they borrow or wait as set; with the policy removed, pods still start.

### T005: Apps that move without an interruption
- **Do:** decisions 4 and 5.
- **Files:** `core/reconcile/poolreturn.go`, `providers/application/openchoreo/`.
- **Verify:** criterion 19 at 20 requests a second, three times; a new copy that never becomes ready leaves the old one serving; a machine that flaps isn't used.

### T006: Two copies, and saying what a failure does
- **Do:** decisions 6 and 7, in the API, Home's list and the alert.
- **Files:** `core/resource/`, `core/topology/`, `providers/application/openchoreo/`, `core/notify/`.
- **Verify:** table tests for the default and for the text; on kind, either machine is drained and no request to a two-copy app fails; a sudden loss is measured.

### T007: CLI and MCP [P]
- **Do:** pools, copies and what a failure does, in the CLI and to assistants, who may read and propose.
- **Files:** `api/catalog/`, `cmd/serendip/`.
- **Verify:** the parity test; an assistant can't change a pool without an Approval.

## The three-member layout

### T008: Promoting workers
- **Do:** decision 8: the planner proposes it for workers that already joined (closes RP-198), and what to do with a worker that holds a volume.
- **Files:** `core/topology/`, `core/reconcile/topology.go`.
- **Verify:** on a throwaway cluster of 4, one Approval gives three members; a step made to fail stops the plan, says the state, and it can go on.

### T009: Moving the platform services
- **Do:** decision 9, with its two Approvals.
- **Files:** `core/reconcile/`, `providers/identity/`, `providers/secrets/`, `providers/observability/`, `providers/build/`, `providers/application/`.
- **Verify:** people, secret values, apps and images are the same before and after; each interruption is measured; a copy that fails leaves the service where it was; nothing moves, and no old volume goes, without its Approval.

## Cluster access

### T010: The proxy
- **Do:** decisions 10 and 11, with the entries in Activity.
- **Files:** `api/cluster_access.go`, `core/reconcile/`, `providers/compute/kubernetes/`, `core/policy/`.
- **Verify:** criteria 12 to 16, on kind; a test for each refusal, with scaling to zero tried by scale, patch, apply and edit; no write when the record can't be made; reading only while protection is on `report`; a blocked person's open watch ends in the time written down.

### T011: `serendip kubeconfig`
- **Do:** the command and the credential helper, on Windows, macOS and Linux.
- **Files:** `cmd/serendip/`.
- **Verify:** criterion 11 on the user's PC against staging; an existing kubeconfig keeps its other contexts; no token is in the file.

## The console

### T012: The mockup
- **Do:** a clickable mockup of the Nodes page, the pool of a machine, two copies, and the failure texts.
- **Files:** `mockup.html`.
- **Verify:** the user accepts it. T013 waits for that.

### T013: The pages
- **Do:** what the mockup shows, and *Connect with kubectl*.
- **Files:** `ui/src/screens/`.
- **Verify:** the console's checks, and the pages in a browser against a real cluster.

## Closing

### T014: Cost and docs [A]
- **Do:** idle memory and CPU of one machine before and after; the docs the spec names; the risks.
- **Files:** `docs/`.
- **Verify:** criterion 10 with numbers; the docs match the code.

### T015: Staging
- **Do:** a fresh backup; the seven machines into their pools; three members; the services on machine 4; machines 2 and 3 tried at 4 GB; the script and the scaling by use with the new least of three machines.
- **Files:** `scripts/staging.sh`, `scripts/staging-idle.py`, `docs/guides/staging.md`.
- **Verify:** criteria 1 to 9, 19 and 20 on staging, and each state in the spec's table.

### T016: Acceptance
- **Do:** all criteria in `verification.md`; the user's walk; one PR.
- **Verify:** 22 of 22 pass, and the user accepts the pages.
