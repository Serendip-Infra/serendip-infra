# Tasks: Spec 036, Workload identity

Status: Draft, 2026-12-13. Waiting for the user's approval with
`plan.md`.

- **[P]** means the task can run in parallel with the task before it.
- **[A]** means a subagent can do it.
- Run `contract-guardian` before each commit that touches `core/` or
  `providers/`.

## T001: Live checks of the research

- **Do:** on a scratch kind cluster `t036` with Serendip's platform
  installed, and in a `rancher/k3s:v1.36.4-k3s1` container with
  Cilium, check by hand what the plan relies on:
  1. **OpenBao Kubernetes auth with only `kubernetes_host`** (plan
     decision 4). Check:
     - the `system:auth-delegator` binding;
     - that a login from a pod with a projected token
       (`aud=serendip-secrets`) works;
     - that a login is refused with a token of another ServiceAccount,
       another namespace, another audience, and a deleted pod's token.
  2. **The component type with `serendipIdentity`** (plan decisions 3
     and 5). With the property unset, the RenderedRelease is
     byte-identical to today's. With it set, the pod gets the
     ServiceAccount, the token, the variables, the label and the CSI
     volume. Check also:
     - whether changing the type re-renders a pinned release or rolls
       its pods (plan decision 12);
     - whether a pre-036 release ignores the property.
  3. **The Secrets Store CSI driver and `openbao-csi-provider`.**
     - Pin their versions.
     - Check that a mount works over plain HTTP on kind and on K3s.
     - Find the token audience the driver requests, and set the
       driver's `tokenRequests` to `serendip-secrets` if needed.
     - Check that rotation at 2 m updates the file.
     - Check that `syncSecret` is off and that no cluster Secret
       appears.
     - Take a first RSS reading.
  4. **The CiliumNetworkPolicy of plan decision 7 on K3s.** Check:
     - that `serendipd`'s service-proxy reads still work;
     - that a pod with the identity label connects;
     - that a pod without it is refused;
     - that the CSI provider connects.
- **Files:** `specs/036-workload-identity/testdata/t001-*`,
  `providers/application/openchoreo/VERSIONS.md`,
  `providers/secrets/openbao/VERSIONS.md` (new), and `plan.md`
  (a "Checked live in T001" section and any changed decision).
- **Verify:** every item has a recorded answer in `testdata/t001-*`.
  Any decision T001 changed is amended in `plan.md`, and the user is
  told before T002. The scratch cluster and container are deleted.

## T002: Core types and validation

- **Do:**
  - **Identity and secret files on the Deployment.** Add
    `DeploymentSpec.Identity`, `DeploymentStatus.Identity`
    `{principalId, serviceAccount, accessVersion}`,
    `DeploymentStatus.SecretFiles` `{valueChangedAt}`, and
    `DeploymentOverrides.SecretFiles`.
  - **Secret files on the Component.** Add `ComponentSpec.SecretFiles`,
    with validation (mount path, names, at most 32 files, no
    duplicates), a merge by name, and `depends-on` edges through
    `secretEdges`.
  - **Secret status.** Add `SecretStatus.ProviderPath`.
  - **The `workload` principal type.** Add it in `ValidPrincipalType`
    and `validatePrincipal`.
  - **The role list.** Add `policy.WorkloadAssignableRoles` (Secrets
    User), and add the `workload` rule in `Engine.CheckAssign` (400 for
    any other role).
  - **The edge type.** Add `EdgeHasAccessTo`.
  - **Interfaces.** Add the `WorkloadAccessProvider` and
    `WorkloadGrant` types in `core/reconcile`, plus the optional
    identity and secret-file methods on the application provider's
    interface.
- **Files:** `core/resource/deployment.go`, `app.go`, `secretenv.go`
  (or a new `secretfiles.go`), `authorization.go`, `envelope.go`,
  `secret*.go`; `core/policy/builtins.go`, `engine.go`;
  `core/reconcile/platform.go`, `secrets.go`; and their `_test.go`
  files.
- **Verify:**
  - `go test ./core/...` passes, with new table-driven cases for:
    - secret-file validation and merge;
    - `workload` principal validation;
    - `CheckAssign`: Secrets User allowed, each other built-in role
      refused for a workload, nodes unchanged.
  - `go build ./core/... ./api/...` builds without the provider
    packages.
  - `bash .claude/scripts/check-imports.sh` and `contract-guardian` are
    clean.

## T003: API: identity, secret files, workload assignments

- **Do:**
  - **Deployment create and update.** Make a new principal ID when the
    identity turns on, and return it in the same answer. Clear nothing
    on off (the reconciler does).
  - **Secret files on Components and Deployments.** Check reach (422),
    with no 403 for files.
  - **Workload role assignments.** The principal must be live (422),
    and the scope must be in reach (422). Write the `has-access-to`
    edge in the same transaction.
  - **The principals directory.** `type=workload` lists the
    Deployments with an identity.
  - **The catalog.** Add the `workload` principal type, `--identity`,
    `--secret-file`, `--remove-secret-file` and `--secret-files-path`.
    The CLI and MCP get these from the catalog.
- **Files:** `api/deployment_handler.go`, `api/topology_handler.go`,
  `api/secretenv_check.go` (or a new `secretfiles_check.go`),
  `api/authorization_handler.go`, `core/store/sqlite/principals.go`,
  `core/store/sqlite/store.go` (edge, `DeleteAssignmentsToPrincipal`),
  `api/catalog/operations.go`, `api/catalog/secretfiles.go`, and tests.
- **Verify:**
  - `go test ./api/... ./core/... ./cmd/...` passes, with handler
    tests for:
    - the principal ID in the create and update answer;
    - a new ID after turning the identity off and on;
    - 400 for a disallowed role, 422 for a dead principal and for
      out-of-reach scopes, and 403 (audited) without User Access
      Administrator;
    - secret files without a Secrets role;
    - the edge written and removed.
  - `serendip deployment update --help` shows the new flags.

## T004: OpenBao: Kubernetes auth and workload access

- **Do:**
  - **The deployer.** Add the `openbao` ServiceAccount on the
    StatefulSet and the `serendip-openbao-tokenreview`
    ClusterRoleBinding.
  - **Setup.** Turn on `auth/kubernetes` and write its config, both
    idempotently.
  - **`WorkloadAccessProvider`** (plan decision 4):
    - `EnsureWorkloadAccess` reads the policy and role back and writes
      them only on a difference;
    - `DeleteWorkloadAccess` (not found counts as done);
    - `WorkloadAccessVersion`.
  - **`ProviderPath`** for a Secret.
- **Files:** `providers/secrets/openbao/deploy.go`, `bootstrap.go` (or
  a new `kubeauth.go`), a new `workload.go`, `client.go`,
  `provider.go`, and tests with the fake OpenBao server.
- **Verify:**
  - `go test ./providers/secrets/...` passes, with cases for:
    - a policy listing exactly the grants' paths;
    - a role bound to exactly one ServiceAccount, namespace and
      audience;
    - a second `Ensure` with no change making no write;
    - a hand-edited policy being restored;
    - delete of a missing role or policy.
  - Live on `serendip-t018`: after a `serendipd` restart, `bao auth
    list` shows `kubernetes/`, and OpenBao comes back unsealed after
    its one roll.
  - `contract-guardian` is clean.

## T005: The reconciler: identity, grants, events, clean-up

- **Do:** in `DeploymentReconciler`:
  - work out the grants (Secrets in reach × an engine decision for
    `value/read`);
  - call the application provider (ServiceAccount, binding config) and
    the Secrets provider (access);
  - set `IdentityReady` and `status.identity.accessVersion`;
  - include the identity in Ready.
- **Events:** subscribe to `RoleAssignment` events (enqueue the
  Deployment the principal names) and to Secret create and delete
  (enqueue the identity Deployments in reach).
- **Clean-up:** on identity off and in `UndeployCleanup`, delete the
  access, the ServiceAccount, the SecretProviderClass and the
  assignments to the principal, then clear the status. Not found counts
  as done.
- **Files:** `core/reconcile/deployment.go`, a new
  `core/reconcile/identity.go`, `secrets.go`,
  `cmd/serendipd/wiring.go`, and tests.
- **Verify:**
  - `go test ./core/reconcile/...` passes, with table-driven cases for:
    - grants from an assignment at a Secret, at the Project and at `/`
      (cut to reach);
    - no grant for another Project's Secret;
    - enqueue on assignment and Secret events;
    - an unchanged pass making no provider write;
    - the provider being down: no change, condition
      `ProviderNotReady`;
    - clean-up order and idempotence.
  - `contract-guardian` is clean.

## T006: OpenChoreo: ServiceAccount, the component type, the pod side

- **Do:**
  - **The ServiceAccount.** Server-side apply `<component>-identity`
    (`automountServiceAccountToken: false`) in the data-plane
    namespace.
  - **The component type.** Add the `serendipIdentity` schema property
    and the pod fields from plan decisions 3, 5 and 7 (service account,
    projected token, variables, label, CSI volume), all `oc_omit()`
    when unset.
  - **`releaseTakesIdentity`**, giving `NeedsNewRelease`.
  - **`bindingConfig`** carries the property.
  - **The SecretProviderClass.** Apply and delete
    `<component>-secret-files`.
  - **`Undeploy`** deletes both objects.
- **Files:** `providers/application/openchoreo/defaults.go`, a new
  `identity.go`, `deployments.go`, `secretenv.go`, and tests.
- **Verify:**
  - `go test ./providers/application/...` passes, including a
    golden-render test showing that the type with the property unset
    renders today's pod template.
  - Live on `serendip-t018`, from inside a pod with an identity
    holding Secrets User on Secret A:
    - criterion 1: identity on and off, with no debris;
    - criterion 2: reading A with `curl` against
      `$SERENDIP_SECRETS_ADDR` works, B is refused, and assigning B
      then removing it is followed within one resync;
    - criterion 3: no borrowing, from another Deployment, another
      Environment and a pod without an identity.

    Evidence goes to `testdata/t006-*`.
  - `contract-guardian` is clean.

## T007: The `secretfiles` package

- **Do:**
  - **The installer.** Helm, with the driver and the provider at T001's
    pinned versions, in `serendip-secretfiles`, with `syncSecret=false`
    and rotation every 2 m.
  - **The catalogue entry.** Add it with first-cut `Requirements` from
    T001 (T011 replaces them).
  - **`platformPackages`.** Add the package's namespace.
  - **Users.** Add `users` to `GET /v1/packages`, and refuse removal
    (409) while users exist.
- **Files:** a new `providers/secrets/openbao/csi.go` (or
  `providers/secretfiles/...`, decided by provider-model rules),
  `cmd/serendipd/packages.go`, `wiring.go`, `api/package_handler.go`,
  `core/reconcile/providerinstance.go`, and tests.
- **Verify:**
  - `go test ./...` for the touched packages passes, with a test of
    removal refused with users.
  - Live on `serendip-t018`: install through the API. The two
    DaemonSets are Ready, `GET /v1/packages` shows the package and its
    `users`, and removal with a user is 409. Remove it and install it
    again.
  - `contract-guardian` is clean.

## T008: Secret files delivered, and their status

- **Do:**
  - **`SecretFilesDelivered`**, with the reasons and order of plan
    decision 5. The key checks reuse spec 026's in-memory read, and
    `MountFailed` comes from the pod's events (reason only).
  - **Ready** includes it.
  - **`OnValueWritten`** sets `status.secretFiles.valueChangedAt`.
- **Files:** a new `core/reconcile/secretfiles.go`, `deployment.go`,
  `secrets.go`, `providers/application/openchoreo/identity.go`, and
  tests.
- **Verify:**
  - `go test ./core/... ./providers/...` passes.
  - Live on `serendip-t018` with the package:
    - criterion 4: the file holds the value;
    - criterion 6: a rotation reaches the file within 2 m plus a
      kubelet sync, with no roll, and `valueChangedAt` set;
    - criterion 7: each failure reason, fixed with no other edit;
    - criterion 5: a value search over every cluster Secret, the
      database, the API answers, the log and the platform objects finds
      nothing.

    Evidence goes to `testdata/t008-*`.
  - `contract-guardian` is clean.

## T009: Who may reach OpenBao

- **Do:**
  - On Cilium, the OpenBao deployer applies the plan decision 7
    CiliumNetworkPolicy. It doesn't apply it on other CNIs.
  - `GET /v1/secrets/status` reports `podAccessRestricted`.
- **Files:** `providers/secrets/openbao/deploy.go`, a new
  `netpol.go`, `api/secret_handler.go` (status), `ui/src/...` (the
  status line), and tests.
- **Verify:**
  - `go test ./providers/secrets/... ./api/...` passes.
  - Live in a K3s and Cilium container (and on the L480 in T011):
    - `serendipd` reads and writes values;
    - a pod with an identity reads A;
    - a pod without one can't connect;
    - CSI mounts still work.
  - On kind it reports `false`.
  - `contract-guardian` is clean.

## T010: Console

- **Do:**
  - **The Deployment configure form.** Add an Identity switch, the
    principal ID, an Access link to the role-assignment form filled in,
    and a secret-files editor beside the variables.
  - **The stage view.** Show `IdentityReady` and
    `SecretFilesDelivered`.
  - **The Access screen.** Add the Workload principal type and picker.
  - **The Secret page.** Show `providerPath`.
  - **The packages page.** Show `users`.
- **Files:** `ui/src/api/types.ts`, `ui/src/screens/Deploy.tsx`,
  `SecretEnv.tsx` (or a new `SecretFiles.tsx`), `Access.tsx`,
  `Platform.tsx`, the Secret page, `ui/src/lib/`, and their tests.
- **Verify:**
  - `npm --prefix ui run build` and `npm --prefix ui test` pass.
  - In the browser against `serendip-t018`, criterion 10's console
    half: turn an identity on and off, assign a role and remove it, add,
    change and remove a file, and view the conditions. No value is
    shown. Screenshots go to `testdata/t010-*`.

## T011: On the L480, and the measurements

- **Do:**
  - Rebuild the L480's `serendipd` from `spec-036` (the user runs the
    `sudo` steps).
  - **Criterion 13.** Upgrade with spec 026's variables in use: they
    keep working, and record any roll and nothing changing without an
    identity.
  - **Criterion 4 on K3s.**
  - **Measure the package** on the L480 (CPU, memory, pods) and put the
    figures in `Requirements`.
  - **Criterion 12.** `serendipd`'s idle RSS against spec 037's on the
    same host.
  - Repeat T009's checks.
- **Files:** `providers/.../requirements.go` (the package's figures),
  `profiles/edge-1/bench/results/2026-12-xx-l480-secretfiles/`, and
  `specs/036-workload-identity/testdata/t011-*`.
- **Verify:**
  - Criteria 4, 12 and 13 have evidence in `testdata/t011-*`.
  - `GET /v1/packages` on the L480 shows the measured figures.
  - `go test ./...` passes after the figures change.

## T012 [A] [P]: Docs

- **Do:**
  - Write ADR 0030 (workload identity and secret files; it amends ADR
    0024's revisit).
  - Update `identity.md` section 3 ("What's built").
  - Update `secrets.md`, `authorization.md` (the `workload` principal
    and its rules), `application-platform.md`, `operations.md` and
    `cli-and-mcp.md`.
  - Update `docs/build-vs-adopt.md`.
  - Update `docs/risk-register.md`: RP-199 onward from the plan, and
    RP-096 narrowed.
- **Files:** `docs/decisions/0030-workload-identity.md` and the files
  above.
- **Verify:**
  - Each doc names what T002–T011 built, with no stale "not built"
    line.
  - `grep -n "RP-19[9]\|RP-2[0-9][0-9]" docs/risk-register.md` lists
    the new entries.
  - `docs-keeper` review is clean.

## T013: Close the spec

- **Do:**
  - Run every criterion (1–13) again, or point to its evidence, in
    `verification.md`.
  - Run the full test suite.
  - Update `docs/PROGRESS.md`.
  - Rewrite the epic body (DONE).
  - Ask the user before opening and merging the PR.
- **Files:** `specs/036-workload-identity/verification.md` and
  `docs/PROGRESS.md`.
- **Verify:**
  - `go test ./...` and the UI tests pass.
  - Every criterion has PASS with evidence in `verification.md`.
  - All task issues are closed before the PR's `Closes #382`.
