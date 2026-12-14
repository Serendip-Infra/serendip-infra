# Tasks: Spec 036, Workload identity

Status: Approved, 2026-12-13 (Draft 2: TLS, workload writes, the
opt-in audit and the refresh settings).

- **[P]** means the task can run in parallel with the task before it.
- **[A]** means a subagent can do it.
- Run `contract-guardian` before each commit that touches `core/` or
  `providers/`.

## T001: Live checks of the research ✅

**Done as** (2026-12-13):
- **Where it ran.** Docker's 8 GB couldn't hold a second
  full-platform kind cluster beside `serendip-t018`. So it ran:
  - on `serendip-t018` itself, with a scratch TLS-only OpenBao in
    namespace `t036`;
  - with a probe copy of the component type (`t036-service`), plus a
    Component, two releases and a binding in `app-5a9fba377b`;
  - in a `rancher/k3s:v1.36.4-k3s1` container with Cilium 1.20.5.

  The dev OpenBao wasn't touched. Every item has a `testdata/t001-*`
  file, and both test beds were cleaned up.
- **Changed** (`plan.md`, "Checked live in T001"):
  - the certificate's IP SAN;
  - renewal and audit by `SIGHUP`;
  - the audit declared in config (its API refuses);
  - `serviceAccountName` rendered as `"default"` when the identity is
    off;
  - the file refresh bound (about 90 s floor, and a 60 s minimum);
  - the CSI charts' providers directory;
  - the Secrets setup waiting for cert-manager;
  - the self-asserted label.
- **Pinned:** CSI driver 1.6.2 and `openbao-csi-provider` 2.0.3 (OpenBao
  chart 0.30.8). The facts are in
  `providers/secrets/openbao/VERSIONS.md` (new) and
  `providers/application/openchoreo/VERSIONS.md`.
- **Left for later tasks:**
  - the fresh-install order (T005);
  - the end-to-end OpenObserve query of audit entries (T011);
  - the L480 figures (T014).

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
     ServiceAccount, the token, the variables, the label, the CA and
     the CSI volume. Check also:
     - whether changing the type re-renders a pinned release or rolls
       its pods (plan decision 12);
     - whether a pre-036 release ignores the property.
  3. **The Secrets Store CSI driver and `openbao-csi-provider`.**
     - Pin their versions.
     - Check that a mount works over TLS with `baoCACertPath`, on kind
       and on K3s.
     - Find the token audience the driver requests.
     - Check that rotation updates the file at 2 m and at a changed
       interval, and that with rotation off it doesn't.
     - Check that `syncSecret` is off and that no cluster Secret
       appears.
     - Take a first RSS reading.
  4. **The CiliumNetworkPolicy of plan decision 7 on K3s.** Check:
     - that `serendipd`'s service-proxy reads still work;
     - that a pod with the identity label connects;
     - that a pod without it is refused;
     - that the CSI provider connects.
  5. **TLS** (plan decision 13):
     - cert-manager's CA and certificate;
     - an OpenBao listener with TLS only;
     - the service proxy with `https:openbao:8200`;
     - a plain-HTTP request being refused;
     - whether OpenBao 2.7 reloads a renewed certificate by itself, on
       `SIGHUP`, or only on a restart (force a renewal with `cmctl
       renew`);
     - on a fresh install, whether cert-manager is ready before the
       Secrets setup runs.
  6. **Workload writes** (plan decision 14). Check:
     - a policy with `create` and `update` but no `delete`: a write
       works, and a delete and a destroy are refused;
     - that `metadata/`'s `current_version` moves on a write;
     - what the version's metadata says about who wrote it.
  7. **The audit device** (plan decision 15). Check:
     - that `file` to `stdout` works;
     - that KV v2 read and write entries hold HMACs, not values (search
       for the value);
     - which field names the role, and so the Deployment;
     - that the logs package collects the entries.
- **Files:** `specs/036-workload-identity/testdata/t001-*`,
  `providers/application/openchoreo/VERSIONS.md`,
  `providers/secrets/openbao/VERSIONS.md` (new), and `plan.md`
  (a "Checked live in T001" section and any changed decision).
- **Verify:** every item has a recorded answer in `testdata/t001-*`.
  Any decision T001 changed is amended in `plan.md`, and the user is
  told before T002. The scratch cluster and container are deleted.

## T002: Core types and validation ✅

**Done as** (2026-12-13):
- **Identity and secret files.**
  - `DeploymentSpec.Identity` (`SystemAssigned` or `None`, with
    `IdentityOn`).
  - `DeploymentStatus.Identity` `{principalId, platformIdentity,
    accessVersion}` and `SecretFiles {valueChangedAt}`.
  - `SecretFiles {mountPath, files[{name, secret, key}]}` on the
    Component and the overrides, in a new `core/resource/secretfiles.go`:
    validation, the merge by name, and depends-on edges through
    `secretEdges`. `ValidateComponentSecretEnv` checks files too, so the
    API and templates both cover them.
- **Secrets.**
  - `SecretStatus` gains `providerPath`, `valueVersion` and
    `lastWrittenBy`. The structural guard test is now an exact list of
    fields and types.
  - The new `SecretsSettings` singleton holds `workloadAudit`.
- **Authorization and the graph.**
  - The `workload` principal type.
  - `policy.WorkloadAssignableRoles` (Secrets User and Secrets
    Officer), checked in `CheckAssign`.
  - The edge type `has-access-to`.
- **`core/reconcile/identity.go`.**
  - The grant and access types and their version hash.
  - The optional provider interfaces: `WorkloadAccessProvider`,
    `SecretFilesSourcer`, `SecretValueVersioner`, `SecretLocator`,
    `WorkloadAuditor` and `IdentityProvider`.
  - The file mount's parameters pass from the Secrets provider to the
    platform as an opaque `MountSource`, so neither provider sees the
    other.
- **Beyond the plan.**
  - `Deploy` now takes `DeployExtras` (the secret variables' version
    and the pod identity) instead of a bare version string. All six
    implementations and every caller were updated.
- **The `contract-guardian` review passed.** Its three findings were
  fixed:
  - Kubernetes-shaped names in core became `Partition`, `Subject` and
    `platformIdentity`;
  - a driver name left a behaviour comment;
  - two test parameters were renamed.


- **Do:**
  - **Identity and secret files on the Deployment.** Add
    `DeploymentSpec.Identity`, `DeploymentStatus.Identity`
    `{principalId, platformIdentity, accessVersion}`,
    `DeploymentStatus.SecretFiles` `{valueChangedAt}`, and
    `DeploymentOverrides.SecretFiles`.
  - **Secret files on the Component.** Add `ComponentSpec.SecretFiles`,
    with validation (mount path, names, at most 32 files, no
    duplicates), a merge by name, and `depends-on` edges.
  - **Secret status.** Add `SecretStatus.ProviderPath` and
    `LastWrittenBy`.
  - **Secrets settings.** Add `workloadAudit`.
  - **The `workload` principal type.**
  - **The role list.** Add `policy.WorkloadAssignableRoles` (Secrets
    User and Secrets Officer), and add the `workload` rule in
    `Engine.CheckAssign`.
  - **The edge type.** Add `EdgeHasAccessTo`.
  - **Interfaces.** Add `WorkloadAccessProvider`, `WorkloadGrant`
    (`read` or `readWrite`), the write-noticing and audit methods on the
    Secrets provider (optional interfaces), and the identity and
    secret-file methods on the application provider.
- **Files:** `core/resource/deployment.go`, `app.go`, a new
  `secretfiles.go`, `authorization.go`, `envelope.go`, `secret*.go`;
  `core/policy/builtins.go`, `engine.go`; `core/reconcile/platform.go`,
  `secrets.go`; and their tests.
- **Verify:**
  - `go test ./core/...` passes, with table-driven cases for:
    - secret-file validation and merge;
    - `workload` principal validation;
    - `CheckAssign`: Secrets User and Secrets Officer allowed, every
      other built-in role refused for a workload, nodes unchanged.
  - `go build ./core/... ./api/...` builds without the provider
    packages.
  - `bash .claude/scripts/check-imports.sh` and `contract-guardian` are
    clean.

## T003: API: identity, secret files, workload assignments, settings ✅

**Done as** (2026-12-13):
- **The identity.** `identityStatus` (`api/deployment_handler.go`) makes
  a new principal ID when a create or update turns the identity on, so
  it's in that write's answer. Turning it off keeps the ID for the
  clean-up. **Beyond the plan:** turning it on again before the clean-up
  has cleared `status.identity` is 409, naming the old principal
  (RP-201); a new ID then would orphan the old one's objects. An
  identity change opens a delivery record, like an overrides change.
- **Secret files.** `secretFilesChecker` (`api/secretfiles_check.go`)
  checks newly named Secrets for existence and reach (422), with no 403,
  on Components (`admit`) and Deployments (`coherent`), so templates get
  it too. RP-200 records what its 422 tells a writer.
- **Workload assignments.** After `CheckAssign` (400 for another role,
  403 audited without User Access Administrator), `workloadReach` gives
  422 for a principal that isn't a Deployment's live identity and for a
  scope out of reach (RP-199).
- **The `has-access-to` edge.**
  - The generic store keeps it in the assignment's own transaction
    (`syncAccess` in `core/store/sqlite/store.go`, for role assignments
    only).
  - It redraws the Deployment's edges from the principal's
    assignments, so two roles at one scope are one edge and deleting
    one keeps it. "/" has no edge.
  - `graph.SyncEdges` now leaves these edges alone, and
    `graph.SyncAccessEdges` keeps them.
- **The clean-up.** `sqlite.DeleteAssignmentsToPrincipal` removes a
  principal's assignments in one transaction. It records one Approval
  decided by policy, like Alert retention, and audits each removal
  (RP-202). T006's reconciler calls it.
- **The directory.** `GET /v1/authorization/principals?type=workload`
  (and with no type) lists the Deployments whose identity is on, as
  "<component> in <environment>" with `deployment`, filtered to those
  the caller may read (`sqlite.ListWorkloadPrincipals`).
- **The settings.**
  - `GET` and `PUT /v1/secrets/settings` (`api/secrets_settings.go`):
    a singleton at "/" like the insights settings, audited by the store.
  - The new actions `serendip/secretssettings/read|write` sit outside
    `serendip/secrets/*`, so Secrets Officer doesn't reach them. The
    write is in Contributor's NotActions, so only an Owner at "/" holds
    it.
- **The catalog.**
  - The `workload` principal type.
  - `--secret-file`, `--remove-secret-file` and `--secret-files-path` on
    components and deployments, and `--identity` on deployments. All
    are CLI-only like `--secret-env`, through one `workloadEdit`.
  - `secrets settings get|set` with `--workload-audit`. Its PUT isn't on
    MCP (an Owner at "/" changes it).
  - Two rows in `docs/cli-and-mcp.md`'s reference (the rest is T015).
- **Tests:**
  - `api/spec036_api_test.go`: the principal ID, off/409/on with a new
    ID, 400/422/403 for assignments, edges written and removed,
    secret files without a Secrets role, the directory, the settings.
  - `core/graph` `TestSyncAccessEdges`.
  - `core/store/sqlite` `TestWorkloadPrincipals`.
  - `api/catalog/secretfiles_test.go`.
  - The policy table test.
- **Verified:** `go test ./api/... ./core/... ./cmd/...` passes. The
  import check is clean. `serendip deployments update --help` shows
  `--identity`, `--secret-file`, `--remove-secret-file` and
  `--secret-files-path`. The `contract-guardian` review passed, with no
  changes needed.

- **Do:**
  - **Deployment create and update.** Make a new principal ID when the
    identity turns on, and return it in the same answer.
  - **Secret files.** Check reach (422), with no 403 for files.
  - **Workload role assignments.** The principal must be live (422),
    and the scope must be in reach (422). Write the `has-access-to`
    edge in the same transaction.
  - **The principals directory.** `type=workload`.
  - **`PUT /v1/secrets/settings`** with `workloadAudit`: Owner at `/`,
    audited.
  - **The catalog, CLI and MCP.** Add the `workload` principal type,
    `--identity`, `--secret-file`, `--remove-secret-file`,
    `--secret-files-path`, and the secrets settings command.
- **Files:** `api/deployment_handler.go`, `api/topology_handler.go`, a
  new `api/secretfiles_check.go`, `api/authorization_handler.go`,
  `api/secret_handler.go`, `core/store/sqlite/principals.go`,
  `store.go` (the edge and `DeleteAssignmentsToPrincipal`),
  `api/catalog/operations.go`, a new `api/catalog/secretfiles.go`, and
  tests.
- **Verify:**
  - `go test ./api/... ./core/... ./cmd/...` passes, with handler
    tests for:
    - the principal ID in the answer;
    - a new ID after turning the identity off and on;
    - 400 for a disallowed role, 422 for a dead principal and for
      out-of-reach scopes, and 403 (audited) without User Access
      Administrator;
    - secret files without a Secrets role;
    - the edge written and removed;
    - the settings write: 403 without Owner, audited.
  - `serendip deployment update --help` shows the new flags.

## T004: OpenBao: Kubernetes auth and workload access ✅

**Done as** (2026-12-13):
- **The deployer** (`deploy.go`).
  - It adds the `openbao` ServiceAccount, which the StatefulSet now runs
    as, and the `serendip-openbao-tokenreview` ClusterRoleBinding to
    `system:auth-delegator`.
  - `providers/kubernetes` gained `ApplyRaw`, because a binding's
    `roleRef` and `subjects` don't fit `Object`. T007's ServiceAccount
    (`automountServiceAccountToken`) uses it too.
  - **Beyond the plan:** the readiness wait now waits for the rollout
    (`observedGeneration`, `updatedReplicas`, `readyReplicas`). Before
    this, a changed template let setup talk to the old pod as it
    stopped.
- **Setup.** `Bootstrap` calls `EnsureKubernetesAuth` (`kubeauth.go`)
  after the KV mount, on every start. It turns the method on if it's off,
  and writes the config (only `kubernetes_host`) when the read-back
  differs. The comparison includes the CA, the reviewer JWT and the PEM
  keys, so a hand edit is undone.
- **`WorkloadAccessProvider`** (`workload.go`).
  - One JSON ACL policy and one role per identity, named
    `serendip-wl-<principalId>`. Each is read back and written only on a
    difference, policy first. Delete removes the role, then the policy,
    and missing objects count as done.
  - A read grant is `read`; a read-write grant is `read`, `create`,
    `update`. A grant never gives `delete`, `destroy` or `metadata/`.
  - The role binds one ServiceAccount in one namespace, with audience
    `serendip-secrets`, its own policy only, and tokens of 15 m (1 h at
    most). Every other role field is pinned, because a role write keeps
    the fields it leaves out.
  - The "version" of the task's Do line is core's
    `WorkloadAccessVersion` (T002). The provider has no version method.
- **Beyond the plan** (`contract-guardian` findings, fixed):
  - `SignIn` answers `ErrProviderNotReady` until it has OpenBao's CA, so
    no pod gets an `https:` address before T005 serves TLS.
  - A grant whose Secret path holds `{{` is refused (RP-204). OpenBao
    reads it as a policy template that never matches the literal value,
    as checked live.
- **`ProviderPath`** (`provider.go`, `SecretLocator`):
  `secret/data/<storageKey>`, the same path the policy grants.
- **Facts** are in `VERSIONS.md` and `testdata/t004-api-shapes.txt`.
  RP-203 (the one-time roll on the upgrade) and RP-204 are registered.
- **Verified:**
  - `go test ./providers/secrets/... ./providers/kubernetes/` passes, as
    do `./cmd/...` and `./core/...`.
  - Live on `serendip-t018` (`testdata/t004-live.txt`):
    - OpenBao rolled once, about 11 s from stop to unsealed, and setup
      passed on its first attempt.
    - `bao auth list` shows `kubernetes/`, and OpenBao is unsealed.
    - The real Provider's second `EnsureWorkloadAccess` wrote nothing.
    - Real ServiceAccount tokens: the bound account reads and writes
      only as granted (no delete, destroy or metadata delete), and
      another account, another audience and an ungranted path are
      refused.
    - After the delete, an issued token reaches nothing and a new
      sign-in fails.
  - `contract-guardian` passed (six low findings: four fixed, one by
    design, one informational).

- **Do:**
  - **The deployer.** Add the `openbao` ServiceAccount and the
    `serendip-openbao-tokenreview` ClusterRoleBinding.
  - **Setup.** Turn on `auth/kubernetes` and write its config, both
    idempotently.
  - **`WorkloadAccessProvider`.** Policies with `read`, or `read`,
    `create`, `update`, and never `delete` or `destroy`. Roles,
    read-back and write on a difference, delete, and version.
  - **`ProviderPath`** for a Secret.
- **Files:** `providers/secrets/openbao/deploy.go`, a new `kubeauth.go`,
  a new `workload.go`, `client.go`, `provider.go`, and tests with the
  fake OpenBao server.
- **Verify:**
  - `go test ./providers/secrets/...` passes, with cases for:
    - exact paths and capabilities for read and read-write grants;
    - no `delete` capability ever;
    - the role bound to one ServiceAccount, namespace and audience;
    - no write on an unchanged `Ensure`;
    - a hand edit being restored;
    - delete of missing objects.
  - Live on `serendip-t018`: `bao auth list` shows `kubernetes/`, and
    OpenBao comes back unsealed after its roll.
  - `contract-guardian` is clean.

## T005: OpenBao on TLS only ✅

**Done as** (2026-12-13):
- **The certificate** (`providers/secrets/openbao/tls.go`). The deployer
  applies, after the namespace:
  - a self-signed Issuer;
  - the CA Certificate `serendip-internal-ca` and its Issuer;
  - `openbao-tls`, with the four DNS names and `127.0.0.1`.

  It then waits for the issued Secret before the StatefulSet mounts it.
  **Beyond the plan:** the CA keeps its key when it renews
  (`rotationPolicy: Never`), so what it signed still chains.
- **The listener** is TLS only. The StatefulSet mounts `openbao-tls`
  read-only at `/openbao/tls` and sets `BAO_ADDR` and `BAO_CACERT` for
  in-pod commands.
- **The proxy URL.** `serendipd` uses the new
  `kubernetes.HTTPSProxyURL` (`services/https:openbao:8200`). The
  provider's CA is set from the Secret, so `SignIn` now answers.
- **Waiting for cert-manager.** The self-signed Issuer's apply doubles as
  the check: a 404 (no API yet) or a 5xx (webhook down) is reported as
  "waiting for cert-manager: …", every 5 s, through
  `Deployer.WithWaiting`. `serendipd` shows that as the capability's
  `SettingUp` message (`setupPlan.secrets` takes the callback). Any
  other answer is an error.
- **Renewal** (`CertReloader`, run by the new `setupPlan.secretsWatch`
  once setup succeeds). Once a minute it compares the issued certificate
  with the one OpenBao serves, via a TLS handshake through a
  port-forward. When they differ and the mounted file holds the new one,
  it runs `kill -HUP 1` through the new `kubernetes.Client.Exec`
  (`pods/exec` over WebSocket). It also hands a changed CA to the
  provider.
- **The CA ConfigMap for the CSI provider.** `Deployer.EnsureCAConfigMap`
  applies `serendip-secrets-ca` in a namespace, checked live in a
  scratch namespace. T008's installer calls it for its own namespace.
- **Risks.** RP-205 (the proxy hop isn't checked), RP-206 (renewal by
  `SIGHUP`), RP-207 (needs cert-manager) and RP-208 (the CA key is a
  Secret). RP-203 notes the second roll.
- **Docs.** `docs/architecture/secrets.md` (deployment and a TLS
  section) and both `VERSIONS.md` files.
- **Verified:**
  - `go test ./providers/secrets/... ./providers/kubernetes/ ./cmd/...`
    passes.
  - Live on `serendip-t018` (`testdata/t005-live.txt`):
    - OpenBao rolled once, and Secrets were back about 11 s after the old
      pod stopped, with setup passing on its first attempt.
    - From a pod, plain HTTP gets 400 with no data. HTTPS with the
      Serendip CA works with the certificate checked. Another CA, or the
      system CAs, fail (curl exit 60). `bao status` works inside
      OpenBao's pod.
    - `serendipd` wrote and read a value over TLS.
    - `payments-api`'s spec 026 variable kept its version, and its pod
      wasn't rolled.
    - A forced renewal (an `Issuing` condition, as `cmctl renew`):
      issued in 1 s, and the kubelet updated the file 41 s later.
      `serendipd`'s check sent `SIGHUP` at the next minute, and pods saw
      the new certificate a second after. In 72 probes, no request
      failed and OpenBao stayed unsealed: no outage.
    - With cert-manager's webhook scaled to 0, the real `Ensure`
      reported waiting every 5 s and went on 3 s after the webhook was
      back, without rolling OpenBao.
  - **Not live:** cert-manager's API missing (404) on a fresh install is
    a unit test only. No second full-platform cluster fits beside
    `serendip-t018` (T001).
  - `contract-guardian` passed. Its findings:
    - **Fixed:** a failing certificate check showed only in the log. It
      now keeps the `secrets` capability ready with reason
      `CheckFailing` and the error (`tracker.checked`,
      `CertReloader.WithReport`). `Exec`'s doc warns that standard error
      is quoted in its error.
    - **By design:**
      - the ADR for the cert-manager dependency is T015's ADR 0030;
      - the `SIGHUP` changes no Serendip resource, so it's logged like
        the re-unseal, not audited (RP-206);
      - readiness messages name products, as other providers' do.
    - **For T008:** the CA ConfigMap follows a CA change only once T008
      also calls `EnsureCAConfigMap` from the CA callback.

- **Do:** following plan decision 13 as amended by T001:
  - the cert-manager CA `Issuer`, `Certificate` and CA chain;
  - the TLS listener;
  - the CA ConfigMap for the CSI provider;
  - the proxy URL as `https:`;
  - the renewal handling T001 settled on;
  - setup waiting for cert-manager, and the Secrets capability not
    ready (with a reason) without it.
- **Files:** `providers/secrets/openbao/deploy.go`, a new `tls.go`,
  `cmd/serendipd/wiring.go` (the proxy URL), and tests.
- **Verify:**
  - `go test ./providers/secrets/... ./cmd/...` passes.
  - Live on `serendip-t018`:
    - a plain-HTTP request from a pod is refused;
    - `serendipd` reads and writes values;
    - spec 026's variables still reach pods;
    - a forced renewal (`cmctl renew`) keeps everything working, with
      any outage measured.

    Evidence goes to `testdata/t005-*`.
  - `contract-guardian` is clean.

## T006: The reconciler: identity, grants, events, clean-up ✅

**Done as** (2026-12-13):
- **The identity on each pass** (`core/reconcile/deploymentidentity.go`,
  `DeploymentReconciler.UseIdentity`).
  - It runs once the Component, Application and Environment are read,
    before anything can make the pass wait. So a removed assignment
    reaches the Secrets capability even while a release waits.
  - The order is `SignIn` (for the CA), the platform's
    `EnsureIdentity`, the grants, then `EnsureWorkloadAccess`. Deploy
    then gets `PodIdentity`.
  - The status records `{principalId, platformIdentity
    ("partition/subject"), accessVersion}` and `IdentityReady`. Ready
    needs it while the identity is on.
- **The grants.** An identity with no assignment reads no Secret
  (`HasAssignment`). Otherwise every Secret in reach of the Project is
  checked: in the Project, or on its path, `/` included. The policy
  engine decides value read, then value write, for each.
- **When something isn't ready.**
  - A provider that isn't ready, can't give identities, or fails: no
    Deploy. The pods and the identity's status stay as they were. The
    reason is `ProviderNotReady`, `Unsupported` or `Failed`. A `Failed`
    message names the step only; the provider's error goes to the log.
  - `ErrIdentityPending` deploys without the identity (`Pending`, not
    Ready), and the next pass gives it.
  - A release from before the identity gives `NeedsNewRelease`.
- **Removing a turned-off identity** (runs after Deploy).
  - The access and the assignments go on every pass until that works
    (`IdentityRevoker`: `DeleteWorkloadAccess`, then
    `sqlite.DeleteAssignmentsToPrincipal`).
  - The platform identity (`DeleteIdentity`) goes only on a pass whose
    Deploy ran. This came from `contract-guardian`'s F1: the first
    version deleted it, and cleared the status, while a Component that
    wasn't Ready kept the pods on it.
  - Then `status.identity` and the condition are cleared.
- **Beyond the plan:**
  - **The clean-up for a deleted Deployment.** Its principal lived in
    status, which is gone by clean-up time. So `ApprovalRef` gains
    `principalId`, which the store fills from the deleted row's status,
    in direct and cascaded deletes. `approvalView` strips it like
    `lastSpec`.
    - `UndeployCleanup(provider, revoke)` then calls `Undeploy`, the
      revoke and `DeleteIdentity`. The Component is passed by its ID
      from the last spec. Each step runs even when another fails.
  - **The wake-up.** `WatchAccess` wakes **every** Deployment with an
    identity on a role assignment event (any type), and on a Secret
    created or deleted. The plan woke only the named principal's
    Deployment, but an event carries only an ID, and a removed
    assignment can't be read (RP-209). On assignment events it calls
    the policy engine's `Invalidate` first. The list of who has an
    identity is kept by the reconciler's own passes.
  - **One policy engine.** `serendipd` makes one with
    `api.NewPolicyEngine` and shares it with the API
    (`api.WithPolicyEngine`), so grants and API decisions see the same
    assignments, with no second index or goroutine.
  - **The lazy handles** forward `WorkloadAccessProvider` and
    `IdentityProvider`. A provider without them answers the new
    `ErrIdentityUnsupported`, which the clean-up counts as done. Until
    T007, the OpenChoreo provider answers it, so an identity shows
    `Unsupported`.
- **Risks:** RP-209 (waking every identity), RP-210 (listing the Secrets
  per pass), RP-211 (no deploy while an identity can't be set up, and
  the removal's order).
- **Verified:**
  - `go test ./core/... ./api/... ./cmd/...` passes. The new tests in
    `core/reconcile/deploymentidentity_test.go`:
    - grants at a Secret, the Project (the Application's Secret too) and
      `/`, cut to reach;
    - Officer giving read-write;
    - no grant for another Project's Secret;
    - wake-ups on assignment and Secret events, and none on updates or
      once the identity is gone;
    - no provider write and no store write on unchanged passes;
    - each provider not ready or unsupported, with no change;
    - a failure naming the step;
    - pending, and `NeedsNewRelease`;
    - the removal's order, once, its retry, and the platform identity
      kept until a pass deploys;
    - `UndeployCleanup` and `IdentityRevoker`.
  - Also tested: the store's `principalId` (`TestDelete_RecordsTheHeldPrincipal`)
    and `approvalView` hiding it.
  - Mutation checks: turning off the reach cut, or the "only after a
    Deploy" guard, fails the tests.
  - `check-imports.sh` is clean. `contract-guardian` passed: F1 fixed
    with a test, F2 (provider reads each pass, writes only on a
    difference) covered by the idempotence test and RP-209/RP-210, F3
    (the process-lifetime subscription) needs nothing.

- **Do:** in `DeploymentReconciler`:
  - work out the grants (Secrets in reach × engine decisions for
    `value/read` and `value/write`);
  - call the application provider and the Secrets provider;
  - set `IdentityReady` and `accessVersion`;
  - include the identity in Ready.
- **Events:** subscribe to `RoleAssignment` events and to Secret create
  and delete.
- **Clean-up:** on identity off and in `UndeployCleanup`, delete the
  access, the ServiceAccount, the SecretProviderClass and the
  assignments, then clear the status.
- **Files:** `core/reconcile/deployment.go`, a new
  `core/reconcile/identity.go`, `secrets.go`,
  `cmd/serendipd/wiring.go`, and tests.
- **Verify:**
  - `go test ./core/reconcile/...` passes, with table-driven cases for:
    - grants at a Secret, the Project and `/` (cut to reach);
    - Officer giving read-write;
    - no grant for another Project's Secret;
    - enqueue on events;
    - no provider write on an unchanged pass;
    - the provider down giving `ProviderNotReady` with no change;
    - clean-up order and idempotence.
  - `contract-guardian` is clean.

## T007: OpenChoreo: ServiceAccount, the component type, the pod side ✅

**Done as** (2026-12-13):
- **The platform identity** (`providers/application/openchoreo/identity.go`).
  - `EnsureIdentity` applies `<component>-identity` (no API-server
    token mounted), then `serendip-secrets-ca` with the CA, in the
    Deployment's data-plane namespace. The answer is `{namespace,
    ServiceAccount}`. `ErrIdentityPending` comes back until the
    namespace exists.
  - `EnsureSecretFiles` applies or deletes `<component>-secret-files`
    (a SecretProviderClass, never `syncSecret`). Only unit-tested here:
    the reconciler calls it from T009.
  - `DeleteIdentity` finds the ServiceAccount and the class by the
    Deployment's ID label, in any namespace. It then sweeps each CA
    whose namespace has no identity ServiceAccount left. `Undeploy`
    does the same after the binding goes, so pods are never left
    running without their identity. RP-213.
- **The component type.**
  - A reserved `serendipIdentity` property
    `{serviceAccount, audience, caConfigMap, labels, env, files}`. The
    variables and labels are values, so the type names no Secrets
    product.
  - The pod fields are all `oc_omit()` or no-ops when unset.
  - `releaseTooOld` checks secret variables, then the identity, with
    `releaseTakesIdentity`.
- **Beyond the plan:**
  - **Both ServiceAccount fields, never `"default"`** (RP-212). A
    server-side-apply probe before going live showed that T001's
    `"default"` would have rolled every existing Deployment: no live
    template sets the field. Setting `serviceAccountName` and its
    deprecated twin together, and omitting both, clears both.
  - **`SignIn` gains `CACertFileEnv` and `PodLabels`**, so OpenBao's
    `BAO_CACERT` and its network-policy label reach the pods without
    the platform naming OpenBao.
  - **`DeploymentObservation.ReleaseLacksOnlyIdentity`.** Without it, a
    release too old for an identity set `SecretEnvDelivered` to
    `NeedsNewRelease` even with no secret variables, or ones delivered.
    The core now sets it only when that Deploy was giving secret
    variables, and the release lacks them.
  - `contract-guardian`'s findings, all fixed:
    - the identity goes after the binding in `Undeploy`;
    - selector labels win in the merge;
    - two comments.
- **Risks:** RP-212 to RP-214 (RP-214: a copied token still worked about
  1 s after its pod was deleted, and was refused from 5 s on).
- **Verified:**
  - `go test ./core/... ./api/... ./cmd/... ./providers/...`, vet,
    gofmt and `check-imports.sh` are clean. The new tests:
    - `TestComponentType_IdentityUnsetRendersTodaysPod`, against a golden
      copy of the pre-036 pod template
      (`providers/application/openchoreo/testdata/deployment-template-pre036.json`);
    - the pod fields;
    - `EnsureIdentity` (pending, objects, no write on an unchanged pass,
      a renewed CA);
    - `identityEnv`;
    - the binding with and without the identity;
    - releases before identities;
    - `EnsureSecretFiles`;
    - `DeleteIdentity` and its CA sweep;
    - `Undeploy` and its retry;
    - core `TestSecretEnv_ReleaseLacksOnlyIdentity`, and no
      `SecretEnvDelivered` for an identity alone.
  - Mutation checks fail the tests: an un-omitted field, the env
    unguarded, the sweep always deleting, and the core guard dropped.
  - Live on `serendip-t018` (scratch Project `t036`, deleted after).
    The evidence is `testdata/t007-*`, and the in-pod probe is
    `t007-probe.sh`.
    - **Upgrade:** the type went from generation 6 to 7 and 9 bindings
      moved to new releases, but no Deployment's generation changed.
    - **Criterion 1:**
      - each create's answer holds the principal ID;
      - the pods have both ServiceAccount fields, the token, the CA,
        the label and the seven variables;
      - each OpenBao role binds one ServiceAccount, namespace and
        audience.
      - Turned off, the status cleared in 4 s. The ServiceAccount, role,
        policy and assignment are gone, and the template holds neither
        field (the pod is on `default`). The last identity's CA was
        swept.
    - **Criterion 2:** A is read over HTTPS with the CA, and B is 403.
      Assigning B gave read in 2 s, and removing it refused in 1 s.
    - **Criterion 3:** each of these is refused:
      - another Deployment's pod (403 on A; its token as web@dev's role:
        "service account name not authorized");
      - the same Component in another Environment ("namespace not
        authorized");
      - a pod without an identity ("invalid audience");
      - a copied token, 5 s after its pod was deleted.
    - **Criterion 11:** across 75 s (two resyncs), no ServiceAccount,
      ConfigMap, Deployment, binding, OpenBao role or policy, or
      Serendip record changed.
    - **Criterion 9, the identity's part:** deleting the Project with
      `--cascade` while web@stage had an identity left nothing:
      - no namespaces;
      - no identity ServiceAccounts or CAs;
      - no OpenBao roles or policies;
      - no workload assignments.
  - `contract-guardian` passed: no blockers, and its four should-fix
    items are fixed.

- **Do:**
  - **The ServiceAccount.** Server-side apply `<component>-identity`.
  - **The CA ConfigMap.** Apply `serendip-secrets-ca` in data-plane
    namespaces with identity Deployments.
  - **The component type.** Add `serendipIdentity` and the pod fields
    (service account, projected token, variables, CA mount, label, CSI
    volume), all `oc_omit()` when unset.
  - **`releaseTakesIdentity`.**
  - **The SecretProviderClass.** Apply and delete it.
  - **`Undeploy`** deletes the objects.
- **Files:** `providers/application/openchoreo/defaults.go`, a new
  `identity.go`, `deployments.go`, `secretenv.go`, and tests.
- **Verify:**
  - `go test ./providers/application/...` passes, including a
    golden-render test showing that, with the property unset, the type
    renders today's pod template.
  - Live on `serendip-t018`, from inside pods:
    - criterion 1: identity on and off, with no debris;
    - criterion 2: reading A over HTTPS with the CA works, B is
      refused, and assigning B then removing it is followed within one
      resync;
    - criterion 3: no borrowing.

    Evidence goes to `testdata/t007-*`.
  - `contract-guardian` is clean.

## T008: The `secretfiles` package and its settings ✅

- **Do:**
  - **The installer.** Helm, at T001's pinned versions, in
    `serendip-secretfiles`, with `syncSecret=false`, the CA ConfigMap
    mounted, and rotation on at 2 m. Apply the ConfigMap with T005's
    `Deployer.EnsureCAConfigMap`, and again when the CA changes (the
    `CertReloader` callback, a `contract-guardian` finding in T005).
  - **The catalogue entry**, with first-cut `Requirements`.
  - **`platformPackages`.**
  - **Users** in `GET /v1/packages`, and removal refused (409) while
    users exist.
  - **Settings.** `rotation {enabled, pollInterval}` (30 s–1 h) through
    `PUT /v1/packages/secretfiles`. A change reapplies the chart.
- **Files:** `providers/secrets/openbao/csi.go` (or another place, as
  provider-model rules decide), `cmd/serendipd/packages.go`,
  `wiring.go`, `api/package_handler.go`,
  `core/reconcile/providerinstance.go`, the package resource if it has
  no settings yet, and tests.
- **Verify:**
  - Tests pass, with cases for removal refused with users and for
    settings validation.
  - Live on `serendip-t018`:
    - install through the API: the DaemonSets are Ready and `users` is
      shown;
    - removal with a user is 409;
    - changing the interval reapplies the chart, and mounts keep
      working;
    - remove and install again.
  - `contract-guardian` is clean.

**Done as** (2026-12-13):
- **The installer** (`providers/secrets/openbao/csi.go`,
  `FilesInstaller`).
  - Two Helm releases in `serendip-secretfiles`: the Secrets Store CSI
    driver 1.6.2 (`syncSecret` off, the `serendip-secrets` token
    audience, rotation from the settings), then OpenBao's chart 0.30.8
    with only its CSI provider on and the CA ConfigMap mounted at
    `/serendip/ca`.
  - Each pass reads OpenBao's certificate first (not issued yet is
    `ErrProviderNotReady`), applies the namespace and the CA, and runs
    the charts only when the settings' fingerprint changed or a
    DaemonSet is missing. A release left locked mid-operation is
    recovered first (`helm.RecoverPending`).
  - Ready once both DaemonSets run their latest spec somewhere; fewer
    nodes than desired is said in the message.
  - The removal refuses while any pod still mounts a secret-files
    volume, naming up to five (T001: one left behind sticks in
    Terminating). Then both releases go, then the namespace.
  - `CAChanged` re-applies the CA ConfigMap when `CertReloader` sees a
    new CA, while the package is installed (T005's finding).
- **The catalogue entry** `secretfiles` (provider and capability), with
  `openbao.FilesRequirements`, its removal text and its users.
  `platformPackages` counts `serendip-secretfiles` as the platform's.
- **Users and the removal guard.**
  - A package may name its users: here `sqlite.SecretFileUsers`, every
    Deployment whose merged secret files hold a file, whether or not
    its identity is on. `GET /v1/packages` and the new
    `GET /v1/packages/{name}` show them.
  - `Catalogue.RemovalGuard` refuses the delete with `ErrInUse` (409)
    naming them. It runs inside the delete's own transaction through a
    new `sqlite.Store.SetDeleteGuard`, set on the API's ProviderInstance
    store and on the approval executor's raw store, so a person-approved
    removal is held too. No Approval is recorded for a refused delete.
    RP-218.
- **Settings.** `ProviderInstanceSpec.Settings` (JSON), validated by the
  installer's `Settings()` (the optional `reconcile.PackageSettings`);
  a package that takes none refuses any.
  - `PUT /v1/packages/{name}` `{settings}` (`{}` restores the
    defaults): 400 for a bad one, 409 before install, written through
    the store (audited) only when it changed. The CLI's
    `packages update` has `--rotation` and `--rotation-poll-interval`;
    not on MCP.
  - `pollInterval` is 60 s to 1 h, as plan decision 6 says. This task's
    "30 s" was a slip: below about 90 s the kubelet's republish bounds
    the refresh anyway.
- **Beyond the plan:**
  - **Helm kept off the host's repositories** (`helm.RepoChart`). The
    first live install failed: Helm, given `--repo`, loads the cached
    index of every repository the host's user added, and this
    desktop's had been cleaned. The other packages pull OCI charts and
    never took that path. The empty list's path is in a private
    per-process directory, so the fingerprint covers the charts and
    their values, not the command.
  - **The provider chart's cluster-wide token grant is deleted on every
    pass,** found by the release's label, and after a failed apply too.
    Its ClusterRole allows creating any ServiceAccount's token, and no
    value leaves it out. Live, with the binding gone, a new pod mounted
    and two pods' files refreshed: the driver passes each pod's own
    token. RP-219.
  - **Review findings fixed** (`contract-guardian`, second pass): the
    grant found by label rather than name, dropped after a failed
    apply, the private repository-list directory, and the driver's
    requests (70 millicores, 140 MiB) named in the cost note. These
    four ran in unit tests only; the live run used deletion by name.
    The changed fingerprint makes the next `serendipd` start reapply
    the charts once.
  - `server.serviceAccount.create=false` and
    `server.authDelegator.enabled=false`, or the chart renders an unused
    ServiceAccount bound to `system:auth-delegator`.
- **Live** (`testdata/t008-live.txt`, `serendip-t018`):
  - Installed through the API, Ready in 19 s on the reinstall; `users`
    named the test Deployment.
  - A hand-made SecretProviderClass (T009 writes the real one) mounted
    the value through the Deployment's own identity; no cluster Secret.
  - Removal with a user: 409, no Approval, nothing touched.
  - 2 m to 1 m: both charts reapplied, the driver's pod rolled in 13 s,
    the mounts kept their files and refreshed in 27 s and 74 s.
  - Removal with no user waited for the two mounting pods, then
    finished 13 s after they went. The driver's two CRDs stay (Helm
    never deletes CRDs).
  - Cost on kind (`FilesRequirements`, a first cut until T014,
    RP-215): 21 to 24 MiB and under 2 millicores idle; up to 31 MiB and
    4 millicores with two pods refreshing every minute; about 30
    millicores while starting.
- **Risks:** RP-215 to RP-219.

## T009: Secret files delivered, and their status ✅

**Done as** (2026-12-13):
- **`SecretFilesDelivered`** (`core/reconcile/secretfiles.go`):
  - It's checked in plan decision 5's order: the identity, the package,
    the grants, the Secrets, their values and keys, then the source.
    Plan decision 5 holds the amendments.
  - **The key check** reads values in memory only when the references
    or a named Secret's `lastSyncedAt` change. A cache per Deployment
    remembers the last check, so after a restart each Deployment's
    values are read once more.
  - **Ready** needs the condition True while files are named.
  - **`valueChangedAt`** is the newest `lastSyncedAt` of the named
    Secrets. The wake-up `OnValueWritten` already runs gets it there,
    through the files' `depends-on` edges.
- **The source goes to the platform only when Deploy runs**
  (`applySecretFiles`), so held pods keep what they mount. It's removed
  only after a Deploy ran without the files.
- **The OpenBao source** (`providers/secrets/openbao/files.go`):
  - `SecretFilesSource` sets `roleName`, `baoAddress`, `baoCACertPath`,
    `audience` and `objects`. `objects` is JSON, which the provider
    reads as YAML; it was checked live.
  - `FileRefresh` gives the condition's refresh text from the package's
    settings.
- **`MountFailed`** (`providers/application/openchoreo/rollout.go`):
  - It's a `FailedMount` event naming the `serendip-secret-files` volume,
    on a still-creating pod of the newest ReplicaSet. Only the reason is
    kept, never the message.
  - It outranks the platform's `DeployFailed`.
  - It sets `DeploymentObservation.SecretFilesMountFailed`.
- **Wiring:**
  - `UseSecretFiles(secretFilesSupport)` reads the package's
    ProviderInstance (`cmd/serendipd/packages.go`).
  - `lazySecrets` forwards `SecretFilesSourcer`.
- **Found live, fixed here:**
  - **`MountFailed` never showed.** The platform reports a pod stuck on
    its mount as `DeployFailed`, after a 3.5 min lag, and
    `rolloutFailure` returned that without reading the pods.
  - **Every `--remove-secret-file` was refused.** The CLI's
    empty-document pre-check stripped only `--remove-secret-env` (a T003
    gap).
  - **`--rotation false` was refused.** A bare boolean flag meant true,
    so the following `false` was read as a stray argument. Every
    boolean flag now takes a following `true` or `false`, as their help
    says.
- **Risks:**
  - RP-220: the pods roll without the files when the identity is off,
    and on a first deploy.
  - RP-221: a brief `FailedMount`, and the platform's lag.
  - RP-222: a changed reference reaches pods by refresh, not a roll.
- **Verified:**
  - `go test ./core/... ./providers/... ./api/... ./cmd/...`, vet, gofmt
    and `check-imports.sh` are clean. The new tests are in
    `core/reconcile/secretfiles_test.go`:
    - delivered, with overrides;
    - each cause with its fix, in a table;
    - `NotFound`, `IdentityOff`, held by secret variables;
    - reads only on a change;
    - removal after a Deploy, and its retry.

    Also new: `TestRolloutFailure_SecretFilesMount`, with
    `DeployFailed`; `TestSecretFilesSource`; `TestFileRefresh`;
    `TestSecretFilesSupport`; `TestLazySecrets_SecretFilesSource`;
    `TestParseArgs`; and `TestSecretEnvFlags` (files).
  - **Mutation checks** fail the tests for each of these:
    - no Ready override;
    - no read cache;
    - removing the source before a Deploy;
    - applying it before the holds;
    - the CLI pre-check.
  - **Live on `serendip-t018`** (`testdata/t009-live.txt`):
    - **Criterion 4:** the file held the value 15 s after the role.
    - **Criterion 6:** the new value reached the same pod in 121 s at
      2m. With refresh off, the old value stayed 245 s, until a
      restart. At 1m it took 54 s.
    - **Criterion 7:** each cause cleared with only its fix:
      - package not installed, then not ready;
      - `NotAuthorized` (added, removed, a second Secret);
      - `SecretHasNoValue`, `KeyNotFound`;
      - Secrets capability down (OpenBao at 0);
      - `MountFailed`, after the fix;
      - `IdentityOff`.

      `NotFound` and `NeedsNewRelease` are unit tests only: the delete
      guard keeps a named Secret, and a new Component has no older
      release.
    - **Criterion 5:** 0 hits for 8 values in 26 to 28 dumps, with a
      positive control.
    - **Criterion 11:** the mount objects didn't change in 77 s.
    - **Clean-up:** deleting the Project with `--cascade` left no
      debris.
  - **`contract-guardian`:** two passes, no blockers.
    - The first pass's findings are fixed or registered. The fix is the
      removal-retry test. RP-220 and RP-221 are registered. Platform
      errors in the log are left as is, like the identity's.
    - The second pass covered the `DeployFailed` change. Its findings
      are fixed:
      - `DeployFailed` is kept only when the pods were read;
      - RP-221 notes the extra reads and the kubelet wording.

- **Do:**
  - **`SecretFilesDelivered`**, with plan decision 5's reasons and
    order.
  - **Ready** includes it.
  - **`OnValueWritten`** sets `valueChangedAt`.
- **Files:** a new `core/reconcile/secretfiles.go`, `deployment.go`,
  `secrets.go`, `providers/application/openchoreo/identity.go`, and
  tests.
- **Verify:**
  - `go test ./core/... ./providers/...` passes.
  - Live on `serendip-t018` with the package:
    - criterion 4: the file holds the value;
    - criterion 6: rotation within the interval with no roll; with
      rotation off, no change until a restart;
    - criterion 7: each failure reason, fixed with no other edit;
    - criterion 5: the value search finds nothing.

    Evidence goes to `testdata/t009-*`.
  - `contract-guardian` is clean.

## T010: Writes by workloads are noticed ✅

**Done as** (2026-12-13):
- **Changed from the plan** (decision 14, amended): every Secret, not
  only writable ones, is checked by its value's version.
  - Each pass reads the version (KV v2 metadata, no value) **in place
    of** the existence read: one GET either way, and no value reaches
    `serendipd`.
  - Any version Serendip didn't record is a write it didn't make. Then
    `lastSyncedAt` moves and `OnValueWritten` wakes the users. That also
    covers an operator writing straight to OpenBao, and a Serendip write
    whose status update was lost.
  - Writability only labels it: `lastWrittenBy` is `workload` on a
    Secret some identity may write, and unknown otherwise (RP-223).
- **Core** (`core/reconcile/secrets.go`, `identity.go`):
  - `SecretValueVersioner` gains `WriteValueVersioned`, and
    `ErrValueVersionsUnsupported` makes `Reconcile` fall back to
    `Exists`.
  - `WriteValue` records the version and `lastWrittenBy: serendip`. An
    answer without a version reads it once.
  - **The upgrade:** a value Serendip wrote before versions were
    recorded is a baseline, recorded with no wake-up. Without a value,
    the recorded version stays. The rest is in RP-224.
  - `status.providerPath` is set here from `SecretLocator`. No task
    named it, and it's kept when the provider answers "".
- **Which Secrets a workload may write** is in memory
  (`deploymentidentity.go`: `writerIndex`, `WorkloadMayWrite`):
  - it holds the read-write grants the Secrets capability accepted, by
    Deployment;
  - an entry goes when the identity is turned off or the Deployment is
    gone;
  - after a restart it fills within one resync;
  - `serendipd` wires it with `UseWorkloadWriters`.
- **OpenBao** (`client.go`, `provider.go`):
  - `WriteSecret` returns the version;
  - `ReadSecretMetadata` with `LiveVersion`, where a deleted or
    destroyed current version is no value;
  - `Provider.ValueVersion` and `WriteValueVersioned`.

  `lazySecrets` forwards both, and `ProviderPath`.
- **RP-014 fixed** (closed): `WriteValue` retries a lost status update
  from a fresh read, up to 3 times. After that, the 409 says the value
  was written.
- **Risks:** RP-223 (the writer is inferred), RP-224 (every unrecorded
  version counts, and the upgrade's baseline). The table's missing rows
  for RP-215 to RP-222 are added.
- **Verified:**
  - `go test ./core/... ./providers/... ./api/... ./cmd/...`, vet, gofmt
    and `check-imports.sh` are clean.
  - The new tests are in `core/reconcile/secretwrites_test.go`:
    - the version replacing `Exists`, and the path;
    - Serendip's own write, and an unchanged version, writing nothing;
    - a moved version waking the users, labelled `workload` only when
      writable;
    - a first value by a workload;
    - the upgrade baseline;
    - no value;
    - the fallback, a failed read, the retry, the lost recording, an
      answer without a version;
    - `WorkloadMayWrite` following the access.

    Also new: `TestClient_ReadSecretMetadata`,
    `TestProvider_ValueVersion`,
    `TestProvider_WriteValueVersioned_AnswersTheVersion` and
    `TestLazySecrets_VersionsAndPath`.
  - **Mutation checks:** each of these fails the tests:
    - no baseline;
    - no label;
    - a write on every pass;
    - no wake-up;
    - no retry;
    - no version read;
    - the index never noted, or never forgotten;
    - a deleted version counted live.
  - **Live on `serendip-t018`** (`testdata/t010-live.txt`):
    - **The upgrade:** each Secret got one status write (version and
      path), `lastSyncedAt` kept. Nothing rolled, `payments-api`'s
      variables included.
    - **Criterion 15:** W (Officer) wrote through OpenBao's API, and it
      was noticed 7 s later (`workload`). The value route returns it.
      V (a spec 026 variable) had it in a new pod 12 s after the write.
      W's delete, metadata delete and destroy were each refused with
      403. V (User) can't write (403). A's status then stayed unchanged
      across a resync.
    - **Beyond the criterion:** a write through Serendip afterwards
      reads as `serendip`, and isn't noticed twice. A root-token write
      on a Secret no identity may write is noticed, with its writer
      unknown.
  - **`contract-guardian`:** PASS, no blockers. Its four findings are
    fixed:
    - `WriterWorkload`'s doc says it's inferred;
    - an answer without a version reads it;
    - the baseline gap is in RP-224;
    - the lost-recording 409 says the value was written.

- **Do:**
  - `SecretReconciler` reads `current_version` each resync for each
    Secret some workload may write.
  - When it moves: set `lastSyncedAt` and `lastWrittenBy`, and call
    `OnValueWritten`.
  - The OpenBao provider's metadata read.
- **Files:** `core/reconcile/secrets.go`,
  `providers/secrets/openbao/client.go`, `provider.go`, and tests.
- **Verify:**
  - `go test ./core/reconcile/... ./providers/secrets/...` passes, with
    cases for:
    - only writable Secrets polled;
    - an unchanged version making no write;
    - a moved version enqueueing the users.
  - Live, criterion 15:
    - an Officer pod's write is returned by the value route;
    - a variable Deployment rolls within one resync;
    - the status shows the change;
    - the pod's delete is refused;
    - a User pod's write is refused.

    Evidence goes to `testdata/t010-*`.
  - `contract-guardian` is clean.

## T011: The opt-in audit ✅

- **Do:**
  - The Secrets provider turns OpenBao's `stdout` audit device on and
    off from `workloadAudit`, reconciled idempotently.
  - `lastWrittenBy` reads the writer from the entries when it's on.
  - The Secret page's link to the logs filter.
- **Files:** `providers/secrets/openbao/` (a new `audit.go`),
  `core/reconcile/secrets.go`, `api/secret_handler.go`, and tests.
- **Verify:**
  - Tests pass.
  - Live, criterion 16:
    - off by default, with no entries;
    - on: one entry per read and per write, naming the Deployment, with
      no value (searched);
    - found in OpenObserve by a Log Reader;
    - off stops the entries;
    - 403 without Owner.

    Evidence goes to `testdata/t011-*`.
  - `contract-guardian` is clean.

**Done as** (2026-12-13):
- **Changed from the plan** (decision 15, amended; the user chose both,
  2026-12-13):
  - **A Secret's access log** replaces "the Secret page's link to the
    logs filter". Serendip's log search covers only Deployments and
    Applications, so a filter had nothing to point at.
    `GET /v1/secrets/{id}/accesslog` (CLI `secrets access-log`, MCP
    `secrets_access_log`) answers the entries, newest first, paged like a
    log search. Each entry has a time, an operation, an outcome, and
    who: a workload with its principal and, for a caller who may read
    it, its Deployment; Serendip; or other. It needs the logs action at
    the Secret (Log Reader), as Key Vault's diagnostic logs need Log
    Analytics Reader. The console's half is T013.
  - **Every caller is audited.** OpenBao 2.7 has no audit filter, so
    Serendip's own calls are logged too (RP-225). The access log reads
    only the value path, so its 30 s metadata checks stay out.
- **The switch** (`core/reconcile/secretaudit.go`):
  `SecretsSettingsReconciler` asks the provider each pass, sets
  `WorkloadAuditApplied` (`Applied`, `Pending`, `ProviderNotReady`,
  `Unsupported`, `Failed`), writes only on a change, and rechecks soon
  while pending.
- **OpenBao** (`providers/secrets/openbao/audit.go`):
  - The device is its own `audit.hcl` in OpenBao's ConfigMap, under its
    own field manager (`serendip-openbao-audit`). The deployer's
    `server.hcl` apply never removes it, and turning it off removes
    only it.
  - The steps: apply, wait for the mounted file, `SIGHUP`, then check
    `GET sys/audit` (`Client.AuditDevices`). Once confirmed, a pass costs
    one ConfigMap GET.
  - `AuditedWriter` finds a noticed version's write in OpenBao's log of
    the last 10 minutes (RP-226). `AuditLogSource` and `AuditEntry`
    name and read the access log's lines. Phrases use the Secret's ID,
    and the full path is checked when read.
- **Who wrote a value** (`SecretReconciler.attributeWrite`): with the
  audit on, a noticed write's writer comes from the audit. A
  workload's names its principal, and any other caller clears the
  inferred `workload`. RP-223 is narrowed.
- **The logs side** (`providers/observability/openchoreo/platformlogs.go`):
  `SearchPlatformLogs` runs SQL on OpenObserve's container stream by
  namespace, pod and container, with one `str_match` per phrase. Names
  must be DNS names, and a phrase can't hold a quote, a backslash or a
  control character.
- **Core interfaces** (`identity.go`, `observability.go`):
  `SecretWriterAuditor`, `SecretAuditReader`, `PlatformLogSearcher`, the
  access entry types, and `ErrWorkloadAuditPending` and
  `ErrWorkloadAuditUnsupported`. `lazySecrets` and `lazyObservability`
  forward them.
- **`contract-guardian`:** PASS, no blockers. Its findings, fixed:
  - a `Failed` condition's message is fixed text, and the cause goes to
    the log once per change, since it can name cluster internals;
  - the access log's answer carries `audit.state` (`on` with `since`,
    `off`, `unknown`), so an empty list isn't taken for "nobody";
  - a cursor claiming more than 2,000 lines at one time is refused, so
    it can't ask the store for them all;
  - a root-token caller shows as `serendip`, noted in RP-228.

  Left as is: after a restart, until the switch's first pass, a noticed
  write reads OpenBao's log even if the audit is off. That's one read,
  and it finds nothing.
- **Risks:** RP-225 (every caller; 50 lines/min on kind, 94% Serendip's),
  RP-226 (the writer found only in the recent log), RP-227 (OpenBao
  blocks requests if it can't log), RP-228 (the access log is the value
  path only, for the logs package's retention). `build-vs-adopt.md`:
  the access log (built), and filtering the audit (rejected).
- **Verified:**
  - `go test ./core/... ./providers/... ./api/... ./cmd/...`, vet, gofmt
    and `check-imports.sh` are clean.
  - The new tests:
    - `core/reconcile/secretaudit_test.go`: the switch's reasons, no
      write without drift, the audit naming the writer (and not), and
      the access log and its refusals;
    - `providers/secrets/openbao/audit_test.go`: the switch's steps, off,
      drift, a reload not taken, `AuditEntry` over crafted lines and
      over three real 2.7.1 lines (`testdata/audit-2.7.1.jsonl`,
      redacted), `AuditedWriter`, and `scanLines`;
    - `platformlogs_test.go`: the SQL, refusals, paging with ties, and
      the store's answers;
    - `api/secret_accesslog_*_test.go`: the rule; Reader 403 and Log
      Reader through the real authorizing mux; the answers; and
      Deployments named only for a reader who may see them;
    - the lazy handles' forwarding.
  - **Live, criterion 16** (`testdata/t011-live.txt`, on
    `serendip-t018`):
    - Off by default: no audit line in 24 h, and no settings record.
    - On: `Applied` after 53 s, and OpenBao added the device on `SIGHUP`.
    - W wrote a known value, and V read it and was refused a write. Each
      call gave one answer entry naming its role (so its Deployment). No
      line in OpenBao's log, the access log or OpenObserve held the
      value.
    - A's `lastWrittenBy` named W's principal, from the audit.
    - A Log Reader on the Project read the 4 entries from OpenObserve,
      with each workload's Deployment named. Reader at `/`, and Log
      Reader on another Project, got 403.
    - A Contributor and a Reader got 403 on the settings, each with an
      audit row (`deny: missing serendip/secretssettings/write at /`).
    - Off: `Applied` in 5 s. A write and a read then gave no entry, and
      `lastWrittenBy` went back to the inferred `workload`.
    - The cost per read on the L480 is T014's.
    - This run predates the review fixes (the fixed `Failed` text, the
      `audit` field, the cursor bound), which unit tests cover. The
      console (T013) shows `audit.state` against a rebuilt `serendipd`.

## T012: Who may reach OpenBao ✅

- **Do:**
  - On Cilium, the OpenBao deployer applies the plan decision 7
    CiliumNetworkPolicy.
  - `GET /v1/secrets/status` reports `podAccessRestricted`.
- **Files:** `providers/secrets/openbao/deploy.go`, a new `netpol.go`,
  `api/secrets_status.go` (not `secret_handler.go`), and tests.
- **Verify:**
  - Tests pass.
  - Live in a K3s and Cilium container:
    - `serendipd` reads and writes;
    - an identity pod reads;
    - a pod without one can't connect;
    - CSI mounts work.
  - On kind it reports `false`.
  - `contract-guardian` is clean.

**Done as** (2026-12-13):
- **The policy** (`providers/secrets/openbao/netpol.go`):
  `Deployer.WithCiliumPolicy(on)`. On Cilium, `Ensure` applies
  `serendip-openbao-ingress` before the StatefulSet, so OpenBao never
  runs without it. Port 8200 is let in only from:
  - the `kube-apiserver`, `host` and `remote-node` entities;
  - the `serendip-secretfiles` namespace;
  - `serendip.dev/identity: "true"` in any namespace (a namespace
    `Exists` term, or the selector matches `serendip-system` only).

  Elsewhere `Ensure` deletes a leftover policy (404 is nothing to do),
  so the policy exists only where Cilium enforces it. The Service and
  the policy select the pod by one `openBaoPodLabels()`.
- **Detection:** `serendipd`'s Secrets setup calls `cilium.Detect` once
  (one GET), since the networking loop's cache may not be read yet. A
  failed lookup fails the setup step, which is retried like the others.
- **The report:** `reconcile.PodAccessReporter` (optional, forwarded by
  `lazySecrets`). The provider claims the restriction only when the
  stored policy has the applied spec (a hand edit doesn't count) and
  Cilium's `Valid` condition is True (a `contract-guardian` finding).
  `GET /v1/secrets/status`'s `podAccessRestricted` also needs the
  networking facts to say policies are enforced. It's false when
  anything isn't so or can't be read; a read error is logged, not
  answered. The MCP and CLI summary names it. The console doesn't show
  it yet.
- **Live on K3s 1.36 + Cilium 1.20.5** (`testdata/t012-live.txt`), by
  `serendipd`'s own setup code in a harness:
  - `serendipd` bootstrapped, wrote and read through the API server's
    proxy under the policy;
  - a labelled pod signed in and read;
  - an unlabelled pod timed out;
  - a CSI mount worked;
  - the report was `true`.
  - **Controls:** with the policy deleted, the unlabelled pod (the
    bound ServiceAccount) signed in, which shows the role is the gate
    (RP-229). With a rule added by hand the report was `false`, and
    `Ensure` restored the policy whole.
- **On kind** (`serendip-t018`, the dev `serendipd` restarted with this
  build): `podAccessRestricted: false`. kindnet enforces policies, but
  there's no Cilium policy. The setup's delete answered 404 and the
  setup went on.
- **Found live:** Cilium in a K3s container needs a shared bpffs inside
  the container (`mount --make-shared`). This is a fact about the test
  bed, not about Serendip.
- `contract-guardian` passed. Its findings are fixed: the report now
  checks the spec and the condition, RP-229, VERSIONS.md, and this Files
  line. A transient lookup failure is retried, as designed.
- RP-229 (the label is self-asserted; host-network pods count as the
  host) and RP-230 (applied at `serendipd`'s start, not repaired in
  between; the report turns `false` at once).
- `TestMaskClassesLinear` failed once in the full parallel run (timing
  under load, the known flake with its own `bug` issue) and passed 3 of
  3 alone.

## T013: Console ✅

- **Do:**
  - **The Deployment configure form.** Add an Identity switch, the
    principal ID, an Access link, and a secret-files editor.
  - **The stage view.** Show both new conditions.
  - **The Access screen.** Add the Workload principal type.
  - **The Secret page.** Show `providerPath`, `lastWrittenBy` and the
    audit-log link.
  - **Secrets settings.** Add the workload audit switch.
  - **The packages page.** Show `users` and the refresh settings.
- **Files:** `ui/src/api/types.ts`, `ui/src/screens/Deploy.tsx`, a new
  `SecretFiles.tsx`, `Access.tsx`, `Platform.tsx`, the Secret page and
  settings, `ui/src/lib/`, and tests.
- **Verify:**
  - `npm --prefix ui run build` and `npm --prefix ui test` pass.
  - In the browser against `serendip-t018`: criterion 10's console half,
    the audit switch and the package settings. No value is shown.
    Screenshots go to `testdata/t013-*`.

**Done as** (2026-12-13):
- **The Deployment configure form** (`Deploy.tsx`):
  - an Identity switch;
  - with the identity on: the principal ID, `IdentityReady` in words,
    and "Assign it a role in the Project". The link opens the Project's
    access page with the add form filled in for the workload
    (`/access?scope=Project/…&principalType=workload&principal=…`);
  - turning it off warns first: the identity, its role assignments and
    what it made go, the pods roll once, and turning it on again makes a
    new ID;
  - the secret-files editor (`SecretFiles.tsx`) beside the secret
    variables: file, Secret, key, and the directory. Changing a file is
    removing it and adding it again, as for variables.
  - The form sends `identity: {type: "None"}` only when it turns one
    off; one never set stays unset.
- **The Component form and page** have the same editor and a read-only
  table, since the CLI takes `--secret-file` on components too (parity).
- **The stage view:** an Identity line, and "N secret files, delivered /
  waiting / not delivered: reason" for the merged list, with the last
  value change. A ready condition's message is shown too ("reaches 1
  Secret(s), 1 of them read-write").
- **The Access screen:** a Workload principal type. Its roles come from
  a new `assignableToWorkloads` on role definitions
  (`api/authorization_handler.go`, from `policy.WorkloadAssignableRoles`;
  a custom role never is), so the console doesn't restate the rule.
  Workloads show as "<component> in <environment>". Project and Secret
  access pages name their resource. T015 adds the field to
  `authorization.md`.
- **The Secret page:** the path in the secrets store, when the value
  last changed, and who wrote it ("a workload (inferred …)" without the
  audit). **Changed from the task's list:** the audit-log link became
  the access log itself (`SecretAccessLog.tsx`), as T011 decided. It has
  a time range, Refresh, and older pages, and says whether the audit
  records now, so an empty list isn't read as "nobody". It's offered
  only with Log Reader there. A Project owner is named.
- **Settings › Secrets** (a new tab, `SecretsSettings.tsx`): the
  workload audit switch, confirmed with its request and Owner-only, its
  state in words, and whether pods without an identity can connect
  (`podAccessRestricted`).
- **The packages page:** "Used by" and the file refresh, with a form
  for it (`PUT /v1/packages/{name}`). A small package's idle CPU no
  longer rounds to "0 CPU cores".
- **The JS budget** (RP-164, RP-189): T013 took the single bundle from
  172.0 to 179.2 KiB of 176. As RP-164's revisit says, rarely opened
  screens now load on demand (costs, insights, the AI page, Nodes,
  Topology; `ui/src/lib/lazy.ts`), and `check-size.mjs` holds the first
  load to the budget: 162.1 KiB. All JS is 187.2 KiB. RP-189 is fixed.
- **Found live and fixed:**
  - Right after the audit switch, the settings still carried the last
    pass's `Applied` for the old setting until the reconciler's next
    pass (6 s on kind). The page said "On", "the secrets store's audit
    is off" and "recording since 2 hr. ago" at once, and the access log's
    `audit.state` would have said "on" since then. A PUT that changes
    `workloadAudit` now marks the condition Pending in the same write
    (`api/secrets_settings.go`, tested).
  - Saving a Deployment's form 3 s after its last save answered 409
    "Someone changed this since you opened it", though nobody had: the
    store has one `resourceVersion` for spec and status, and the rollout's
    status writes moved it. The Deployment and Component forms now write
    through `putSpec` (`ui/src/lib/specWrite.ts`): on a 409 they read
    again, and send the same change on the fresh version when the stored
    spec is still the one they opened. A changed spec keeps the 409.
    RP-231 (a spec generation is the fuller fix; revisit with the
    Terraform provider).
  - Wording: "Last value change: now"; the Project owner by name.
- **Seen, by design:** "1 secret file, delivered" while the Deployment
  was still rolling. `Delivered` means the source is made and checked.
  Ready shows the roll. Noted under RP-222.
- **In the browser** (`testdata/t013-live.txt`, screenshots
  `t013-01` to `t013-24`): headless Chrome, signed in as `admin` on
  `serendip-t018` with this build, on T010's bed.
  - Identity: V's identity turned off (a warning first) and on (a new
    principal).
  - Roles: one assigned from the Access link (the form filled in, only
    the two Secrets roles offered) and removed.
  - Files: a.pw added and delivered, changed to app.pw, removed.
  - The Secret page; the audit turned on ("Turning on", then "On,
    recording since now", "Audit on" in the access log) and off; the
    refresh set to 3m and back.
  - **No value:** 24 page texts and 522 requests hold no trace of a
    marker value written before the run, and no request reached a
    `/value` route.
- **Checks:** `corepack pnpm typecheck`, `test` (373 tests, 25 files)
  and `build` pass; `go test ./api/` passes.
- **Left as is:** a role assignment at a deleted scope stays (seen when
  the bed was deleted: T011's Log Reader assignment on t036h). It
  predates this spec (spec 017) and grants nothing, since IDs aren't
  reused. It's raised with the user.
- RP-231 is new; RP-164 is updated, RP-189 fixed, and RP-222 notes the
  first file's roll. The bed is deleted (`--cascade`, approval
  `01a27053-7d97-…`).

## T014: On the L480, and the measurements ✅

- **Do:**
  - Rebuild the L480's `serendipd` from `spec-036` (the user runs the
    `sudo` steps).
  - **Criterion 13.** The upgrade, including the switch to TLS.
  - **Criteria 4, 14, 15 and 16 on K3s.**
  - **Measure** the package (CPU, memory, pods), the audit's cost per
    read, and `serendipd`'s idle RSS (criterion 12).
  - Repeat T012's checks.
- **Files:** the package's `requirements.go`,
  `profiles/edge-1/bench/results/2026-12-xx-l480-secretfiles/`, and
  `specs/036-workload-identity/testdata/t014-*`.
- **Verify:**
  - Criteria 4, 12, 13, 14, 15 and 16 have evidence in
    `testdata/t014-*`.
  - `GET /v1/packages` shows the measured figures.
  - `go test ./...` passes.

**Done as** (2026-12-13), on the L480 (`testdata/t014-live.txt`; the
samples in `profiles/edge-1/bench/results/2026-12-13-l480-secretfiles/`):
- **The bed came first, on spec 037's build.** The L480 had no Secret,
  so Project `t036l` got Secret A and Component V, which takes A as a
  spec 026 variable. The verifier key, Owner at `/`, needed Secrets
  Officer on the Project to write a value: Owner has no data actions,
  as in Azure.
- **Criterion 13, the upgrade:**
  - The user ran `update.sh` (`sudo`) at 18:04:53.
  - One roll: OpenBao's, for its own ServiceAccount and TLS. It was
    deleted at 18:04:55, and the Secrets provider was active at
    18:05:06, so about 11 s without Secrets.
  - Nothing else changed. Both data-plane Deployments kept their
    generation, pods and ReplicaSets. Their ReleaseBindings moved to
    new releases (the new component type), as on kind.
  - V kept its pod and `secretEnvVersion`, and `APP_A` still matched.
  - A's existing value became the baseline (`valueVersion` 1), not a
    write.
- **Criterion 12, lightweight:**
  - Idle RSS: 40.8 MiB on spec 037 (up 27 h), 38.4 MiB on spec 036
    (up 1–13 min) with the same resources, and 40.3 MiB an hour later.
  - Without the package, no new pods (31 and 31).
  - The package's cost replaces T008's kind cut: 35 MiB and 5m idle, 40
    MiB and 10m in use. That's the four containers (21–24 MiB idle,
    28–30 in use) plus each pod's containerd shim (about 5 MiB of its
    own, from `RssAnon`).
  - **Found:** the node's working set drifted ±100 MiB over the hour.
    Install read +83 MiB, and removal read no drop. So the API server's
    share can't be told apart, and RP-215 is rewritten to say so.
  - The peak is the in-use figure, as for every package. The one-time
    start (+320m for some 15 s while 123 MiB of images unpack) is in the
    Note (`contract-guardian`'s finding, answered in the comment).
  - The install took 51 s through the API, 41 s of it pulling images
    over the L480's 100 Mb/s link. Removal took 11 s.
  - **Shown before install:** after a second `sudo` step
    (`update2.sh`, no OpenBao roll), `GET /v1/packages` and
    `GET /v1/packages/secretfiles` on the L480 show 35 MiB and 5m idle,
    40 MiB and 10m in use, the L480's `measuredOn` and the results
    folder.
- **Criterion 4:** W and F, each with an identity (Secrets Officer and
  Secrets User on A), mount A's `password`. Both files match, and the
  namespace's only Secret is V's spec 026 variable.
- **Criterion 14:**
  - Plain HTTP gets OpenBao's 400 ("Client sent an HTTP request to an
    HTTPS server").
  - The system CAs fail (curl exit 60), and Serendip's CA verifies.
  - A forced renewal (`cmctl renew`'s Issuing condition) reached the
    pods in 19 s: the kubelet's file update within 17 s, then
    `SIGHUP`. All 76 probes passed (the pod, `serendipd`, the mount),
    and OpenBao didn't restart.
- **Criterion 15:**
  - W's write appeared in `GET /v1/secrets/A/value` at once.
  - Serendip noticed it in 21 s (`lastWrittenBy` workload, inferred), V
    rolled to the new value, and F's file had it in 36 s (1 m refresh).
  - W's delete, metadata delete and destroy were 403, and F's write
    was 403.
- **Criterion 16:**
  - It's off by default (no `audit.hcl`, no audit line since OpenBao's
    start).
  - Without Owner at `/`, both PUTs were 403 with `audit_log` rows. The
    CLI stops at its GET first, which isn't audited, so the PUTs went by
    curl.
  - The Owner turned it on, applied in 15 s. W's write, F's read and F's
    denied write each gave one request/response pair naming the role,
    with the value as an HMAC.
  - A Log Reader on `t036l` read them from the logs package with the
    Deployments named.
  - Off stops them, applied in 81 s (RP-232, new).
  - **Cost per read** (3 × 500 reads each way): +0.50 ms of OpenBao CPU
    (5.29 to 5.79 ms), +2.2 ms of latency (21.6 to 23.8 ms), and 3.87 KB
    of log. The rounds spread as much as the time difference, so the
    log volume is the sure cost.
- **T012 again, with `serendipd` itself:** `podAccessRestricted` true,
  the policy Valid before OpenBao's new pod, W in, V (no label) timed
  out, and the CSI provider got through.
- **Clean-up:** the people's two assignments on `t036l` were deleted
  first (spec 017's leftover otherwise). Then `--cascade` removed 10
  resources, and the workloads' assignments went by their own
  approvals: no labelled object, no namespace, no Secret left. The
  package was removed, with its two CRDs left (Helm).
- **No value anywhere:** the evidence, the results and `serendipd`'s
  journal since 17:50 hold none of the test values (searched on the
  L480).
- `go test ./...` passes. RP-215 is rewritten and RP-232 is new.
  `VERSIONS.md` has a T014 section.

## T015 [A] [P]: Docs ✅

**Done as** (2026-12-14):
- **ADR 0030** (`docs/decisions/0030-workload-identity.md`): the
  identity as a Deployment field, the `workload` principal and its role
  list, the pod's projected token, OpenBao's Kubernetes auth with one
  role and policy per identity, secret files from the optional package,
  fetches by the application, noticed writes, the opt-in audit and the
  Cilium policy. It names the Secrets capability's dependency on
  cert-manager, the internal CA and the one OpenBao roll on upgrade
  (about 11 s). ADR 0024's revisit says "done in spec 036", and ADR
  0009 has an amendment (TLS, Kubernetes auth, its own ServiceAccount).
- **The architecture docs:**
  - `identity.md` section 3 describes what's built, and the rest of the
    table is marked as the direction. "What's built (spec 015)" no
    longer says workload identity isn't built.
  - `secrets.md` has a "Workload identity (spec 036)" section:
    Kubernetes auth, per-identity access, where an application finds a
    Secret (with a tested `curl` sign-in), noticed writes, the audit and
    access log, the network policy, secret files and the costs. The
    status fields, the deferred list and RP-014 are updated.
  - `authorization.md`: the `workload` principal, a "Workload identities
    (spec 036)" section, Contributor's new notAction, the routes'
    actions, secret files' rule, and the console's picker. It includes
    T013's `assignableToWorkloads`.
  - `application-platform.md`: "Workload identity and secret files
    (spec 036)", with both conditions' tables checked against the code,
    the `secretfiles` package, and the upgrade.
  - `operations.md`: a runbook (giving access, files, TLS, the audit,
    the upgrade, the network policy).
  - `resource-model.md`: the new fields and the `has-access-to` edge.
  - The architecture README's index is updated.
- **`docs/cli-and-mcp.md`:** a section for the flags, and the reference
  rows for components, deployments, principals and secrets now match the
  catalog.
- **`docs/build-vs-adopt.md`:**
  - Built: 5 rows;
  - Adopted: Kubernetes auth with projected tokens, the audit device, and
    cert-manager's wider use;
  - Rejected: 7 rows;
  - the spec 026 row points to its revisit, and the Open row is marked
    decided.
- **`docs/risk-register.md`:**
  - RP-096 is narrowed to secret variables (spec 036's criterion 5);
  - RP-098 notes files refresh without a roll;
  - RP-225 gets the L480's cost per read.
  - **New:** RP-233 (anyone who can change what a Deployment runs reads
    what its identity reads) and RP-234 (workloads' access isn't in
    Serendip's audit log). The plan listed both risks, but neither had
    an entry.
- **Verified:**
  - Each doc names what was built. A search of `docs/` for workload
    identity, Kubernetes auth, secret files, TLS and the audit still
    called unbuilt finds only historical rows, each of which now points
    to spec 036.
  - Index rows and sections exist for RP-199 to RP-234.
  - `go test ./api/catalog/` passes (the doc lists every route).
  - **`docs-keeper` review:** its findings are fixed:
    - the `IdentityNotReady` status is copied from `IdentityReady`;
    - `Unsupported`'s place in the order;
    - all five reserved mount roots;
    - the stale spec 026 row;
    - the cited plan section;
    - the cert-manager wording;
    - two optional pointers.

    The rest it checked is correct: the role IDs, variables, paths,
    routes, actions, limits and RP numbers.

- **Do:**
  - Write ADR 0030 (workload identity, secret files, TLS to OpenBao;
    it amends ADR 0024's revisit). It names the Secrets capability's
    dependency on cert-manager, the internal CA, and the TLS switch's
    one roll on upgrade (`contract-guardian`, T005).
  - Update `identity.md` section 3, `secrets.md`, `authorization.md`,
    `application-platform.md`, `operations.md` and `cli-and-mcp.md`.
  - Update `docs/build-vs-adopt.md`.
  - Update `docs/risk-register.md`: RP-199 onward, and RP-096
    narrowed.
- **Files:** `docs/decisions/0030-workload-identity.md` and the files
  above.
- **Verify:**
  - Each doc names what was built, with no stale "not built" line.
  - The risk entries are listed.
  - `docs-keeper` review is clean.

## T016: Close the spec ✅

**Done as** (2026-12-14):
- **`verification.md`** points criteria 1–16 to their evidence. All
  PASS.
- **A live run filled the gaps** (`testdata/t016-live.txt`, on
  `serendip-t018`, Projects `t036z` and `t036y`, deleted after). These
  criteria had no live evidence until now:
  - **Criterion 1:** turning on an existing Deployment's identity rolled
    its pods once (generation 1 to 2, one new ReplicaSet), and nothing
    more across two resyncs.
  - **Criterion 8:**
    - 400 for Contributor;
    - 422 for a Secret and a Project in another Project, an unknown
      principal, a Deployment's own ID, and a turned-off identity;
    - 403 for a Reader at `/` and a Contributor elsewhere, each with an
      `audit_log` row.
  - **Criterion 9:**
    - deleting a Secret a file names was 409, naming the Component;
    - deleting a Deployment, a Component and an Application, each with
      an identity, left no identity object, OpenBao role or policy, or
      assignment.
  - **Criterion 10, MCP:**
    - a file reference added, changed and removed (`components_update`);
    - the identity turned off and on (`deployments_update`);
    - the status and assignments read.

    MCP writes no role assignment, for any principal (spec 018).
  - The test value was in no store, WAL or log.
- **Found and fixed: the file refresh bound.** A changed reference took
  about 177 s at 2 m, past the documented "longer of the interval and
  about 90 s". T001's 134 s at 2 m was already past it.
  - The driver reads again only on a kubelet republish once the
    interval has passed, so the bound is the sum: 3m30s at 2 m.
  - The condition's message (`refresh()`, a new `formatBound`), the
    interval's validation error and the console's hint now give the
    sum.
  - So do `application-platform.md`, `operations.md`, ADR 0030, RP-098,
    RP-216, `VERSIONS.md` and `plan.md` (amended).
  - `contract-guardian` passed. Its one finding, the validation error's
    old wording, is fixed.
- **The suite:**
  - `go vet ./...` is clean, and `go test ./...` passes (53 packages);
  - `check-imports.sh` is clean;
  - the UI's typecheck, 373 tests and build pass, with a first load of
    162.2 of 176 KiB.

- **Do:**
  - Point every criterion (1–16) to its evidence in `verification.md`.
  - Run the full test suite.
  - Update `docs/PROGRESS.md`.
  - Rewrite the epic body.
  - Ask the user before opening and merging the PR.
- **Files:** `specs/036-workload-identity/verification.md` and
  `docs/PROGRESS.md`.
- **Verify:**
  - `go test ./...` and the UI tests pass.
  - Every criterion is PASS with evidence.
  - All task issues are closed before `Closes #382`.
