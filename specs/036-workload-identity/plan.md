# Plan: Spec 036, Workload identity

Status: Approved, 2026-12-13 (Draft 2).
- Decisions 13–15 are new: TLS, workload writes and the opt-in
  audit.
- Decision 6 gains the refresh settings.
- The Azure notes now cite Microsoft's docs, read 2026-12-13.

Spec: `spec.md` (approved 2026-12-13). Epic #382.

## Research (2026-12-13, oss-researcher; T001 checks it live)

**OpenBao 2.7.x Kubernetes auth.**
- It is turned on with `sys/auth/kubernetes`.
- With OpenBao in the cluster, the config needs only
  `kubernetes_host=https://kubernetes.default.svc`. OpenBao then reviews
  tokens with its own pod's ServiceAccount token and CA, which it
  re-reads. That ServiceAccount needs a ClusterRoleBinding to
  `system:auth-delegator`.
- A role (`auth/kubernetes/role/<name>`) binds exact ServiceAccount
  names and namespaces. It also takes an `audience` (the `aud` claim
  must match), `token_policies` and `token_ttl`.
- The issuer isn't checked by default (`disable_iss_validation` is true
  on new mounts).
- A token of a deleted pod fails TokenReview. An OpenBao token already
  issued lives until its TTL ends.

**Policies.** One explicit ACL policy per role, listing
`<mount>/data/<path>` with `read`, is the simplest and the easiest to
audit. Templated policies would need entity metadata and would widen
the blast radius of a mistake. No limit on the number of roles or
policies is documented.

**Secrets Store CSI driver plus `openbao-csi-provider`.**
- The provider is v2.0.3 (2026-07-29), maintained, with releases about
  every quarter.
- Its SecretProviderClass (`provider: openbao`) takes `roleName`,
  `baoAddress` (renamed from `vaultAddress` in 2.0.0) and `objects`
  (`objectName`, `secretPath`, `secretKey`).
- It signs in as the pod's own ServiceAccount.
- The driver runs one DaemonSet (three containers per node), and the
  provider runs another (one container).
- Rotation (`enableSecretRotation`, poll every 2 m by default) is off
  by default and marked alpha. Each cycle makes one OpenBao read per
  mounted pod.
- `syncSecret` is off by default.
- Not documented, so T001 checks them: compatibility with K8s 1.36,
  RSS, the token audience the driver requests, whether plain HTTP works
  for `baoAddress`, and K3s's kubelet path.

**OpenChoreo 1.3.1.**
- A component type can render any kind, and there is no allow-list.
  Pod fields can be made conditional with `${cond ? x : oc_omit()}`.
  An absent key renders nothing, so the output can stay byte-identical
  when a feature is off.
- The release hash includes the whole component type spec, so any
  change to the type makes new releases. A release pins its type
  snapshot, which is why spec 026 needed `releaseTakesSecretEnv`.
- The data-plane cluster agent may write ServiceAccounts but not
  `secretproviderclasses`.
- A rendered object whose kind isn't in the controller's known list can
  be orphaned if a status update fails.
- OpenChoreo has nothing built in for workload identity or CSI mounts.
  Its `files` with `secretKeyRef` need External Secrets Operator, which
  Serendip doesn't install.

**This repo** (code map, 2026-12-13):
- Nothing reconciles when a role assignment changes. The policy engine
  only drops its cache.
- Deleting a resource leaves the role assignments scoped to it, or made
  to it, in place; they then grant nothing.
- No network policy covers `serendip-system`.
- `serendipd` uses OpenBao's root token for everything, through the API
  server's service proxy.
- Packages have no list of their users.

## Checked live in T001 (2026-12-13)

Run on `serendip-t018` (kind, K8s 1.34, OpenChoreo 1.3.1,
cert-manager 1.21.2) with a scratch TLS-only OpenBao 2.7.1 in its own
namespace and a probe copy of the component type. Also run in a
`rancher/k3s:v1.36.4-k3s1` container with Cilium 1.20.5. The answers
are in `testdata/t001-*`, and everything was deleted afterwards.

**Held as planned:**
- **Kubernetes auth needs only `kubernetes_host`.**
  - The right pod reads A and is refused B.
  - Logins with the wrong ServiceAccount, namespace or audience, and
    with a deleted pod's token, are refused.
- **The identity on the component type.**
  - The ServiceAccount, token, CA, file mount, label and seven
    variables all work.
  - A pre-036 release silently ignores the property.
  - Moving to the new type with the identity unset renders a
    byte-identical Deployment and rolls nothing.
- **Secret files over TLS.**
  - They work on 1.34 and 1.36, with no value in any cluster Secret.
  - Rotation takes 134 s at 2 m, and rotation off keeps the old file.
  - The package takes about 29 MB per node.
- **Workload writes.** `create` and `update` work, and delete, destroy
  and metadata delete are refused.
- **The Cilium policy.**
  - It keeps `serendipd`'s proxy path, the node and the CSI namespace
    working, and keeps unlabelled pods out.
  - Plain HTTP to the TLS listener gets 400 and no data.

**Changed** (decisions amended below):
- **The certificate needs the IP address `127.0.0.1`** (decision 13).
- **Renewal is a `SIGHUP`, not a roll** (decision 13). OpenBao doesn't
  reload on its own.
- **The audit device can't be turned on through the API**
  (decision 15). It's declared in `server.hcl` and reloaded with
  `SIGHUP`.
- **`serviceAccountName` renders `"default"` when the identity is off**
  (decision 3). Omitting it left the deprecated twin field pointing at
  the old ServiceAccount. **T007 replaced this:** `"default"` would have
  rolled every existing Deployment, so both fields are set together and
  omitted together (decision 3).
- **The file refresh bound is the longer of the interval and about
  90 s** (decisions 5 and 6). The interval's minimum becomes 60 s.
  **T016 corrected this:** it's the interval plus about 90 s (177 s at
  2 m live), since the driver reads again only on a republish once the
  interval has passed.
- **The CSI charts need the same providers directory.** The provider's
  agent sidecar is off (decision 6).
- **The Secrets setup waits for cert-manager** rather than failing and
  retrying (decision 13).
- **The network policy's label is self-asserted** (decision 7): a risk
  entry.

## Decisions

### 1. The identity is a field on the Deployment (spec open question 5)

- `DeploymentSpec.Identity` is `{type: "SystemAssigned" | "None"}`. It
  is absent or `None` by default.
- `DeploymentStatus.Identity` is `{principalId, platformIdentity, accessVersion}`.
  - Azure analogue: `identity { type = "SystemAssigned" }` and
    `principal_id`.
- **The principal ID is a new UUIDv7, made by the handler** when a
  create or update turns the identity on. The handler writes it into
  the status of the same write, so it's in that write's answer (spec
  "Fit" 2).
- Turning the identity off and on again gives a new ID, so an old
  assignment can never come back to life.
  - This is Serendip's choice.
  - Microsoft's docs say only that turning a system-assigned identity
    off deletes it from Entra ID, which implies the same.
- The principal is `{type: "workload", id: <principalId>}`.
  - A workload never calls Serendip's API, so it never authenticates
    to Serendip and has no audit actor of its own.
  - It exists only to be named in role assignments.
- **Why a field, not a resource:** a resource would need its own
  lifecycle, delete approval and graph node, for something that lives
  and dies with one Deployment. A user-assigned identity (spec: out)
  would be the resource kind, later.

### 2. Which roles a workload may hold, and where

- `core/policy` gets `WorkloadAssignableRoles`, a list holding Secrets
  User and Secrets Officer (spec "Fit" 1).
- `Engine.CheckAssign` refuses any other role for a `workload`
  principal with 400 (`ErrNotAssignable`), the way the node rule does.
- The handler then checks the following:
  - **The principal must be live:** a Deployment whose status holds
    this `principalId` with the identity on. Otherwise the answer is
    422.
  - **The scope must be in reach:** the Deployment's Project, a scope
    inside it, or a scope on the Project's path above it. Otherwise the
    answer is 422. This reuses `inProject`'s ancestor walk.
- **What an assignment covers is cut to reach.** An assignment at `/`
  covers the Secrets at `/` and in the Deployment's own Project, never
  another Project's.
  - The reconciler only checks candidate Secrets in reach (decision 4),
    so this needs no extra rule.
  - The docs say plainly that this is narrower than an Azure
    assignment at a management group.
  - The user confirmed the rule on 2026-12-13. It matches Microsoft's
    Key Vault RBAC guide: "a vault per application per environment,
    with roles assigned at the key vault scope". A Project is the
    nearest thing Serendip has to a vault.
- Making an assignment still needs User Access Administrator or Owner
  at the scope (403, audited), unchanged.

### 3. The pod's credential (spec open question 1)

- **One ServiceAccount per Deployment with an identity:**
  `<component>-identity`, in the data-plane namespace that the
  ProjectReleaseBinding reports.
  - It sets `automountServiceAccountToken: false`.
  - The application provider server-side applies it directly, as it
    does `<component>-secret-env`, not through the component type. That
    needs no RBAC change for OpenChoreo, and Serendip owns its clean-up.
- **The component type gains one `environmentConfigs` property,
  `serendipIdentity {serviceAccount, audience, caConfigMap, labels, env,
  files}`** (T007: the variables and labels are sent as values, so the
  type names no Secrets product and needn't change when one does). When
  `serviceAccount` is set, the pod gets the following:
  - `serviceAccountName` and its deprecated twin `serviceAccount`.
  - The labels the Secrets provider asks for (`SignIn.PodLabels`:
    `serendip.dev/identity: "true"`, decision 7), merged under the
    selector labels so they can't unmatch the pods.
  - A projected token volume: audience `serendip-secrets`, 1 h expiry,
    at `/var/run/secrets/serendip/identity/token`.
  - Environment variables:

    | Variable | Value |
    |---|---|
    | `SERENDIP_IDENTITY_TOKEN_FILE` | the token path |
    | `SERENDIP_SECRETS_ADDR` | `https://openbao.serendip-system.svc:8200` |
    | `SERENDIP_SECRETS_CACERT` and `BAO_CACERT` | the CA file (decision 13); `BAO_CACERT` comes from `SignIn.CACertFileEnv` (T007) |
    | `SERENDIP_SECRETS_AUTH_PATH` | `auth/kubernetes/login` |
    | `SERENDIP_SECRETS_ROLE` | the role name |
    | `BAO_ADDR` | the same address, so OpenBao's and Vault's standard clients work unchanged |

  - When it's unset, **every one of these is `oc_omit()`**, both
    ServiceAccount fields included (amended by T001, then by T007).
    - Omitting `serviceAccountName` alone isn't enough. Server-side
      apply drops the field, but Kubernetes's deprecated twin
      `serviceAccount` keeps the old name, so turning an identity off
      would leave pods pointing at a deleted ServiceAccount (T001).
    - T001's fix, rendering `"default"` when unset, was checked only on
      a Deployment already on `default`. **T007 found that no live
      template sets the field**, and that adding `"default"` gives a
      Deployment a new generation: every existing Deployment would have
      rolled on upgrade.
    - So the type sets both fields while the identity is on. Applied
      together, they're both owned by the platform's field manager, and
      omitting both clears both (T007, `testdata/t007-upgrade.txt`).
    - With the property unset, the pod template is the one rendered
      before, byte for byte (the golden test). On `serendip-t018` the
      type update moved 9 bindings to new releases and changed no
      Deployment's generation (T007).
- **No pod gets a mounted API-server token that it didn't have
  before.** The projected token's audience is `serendip-secrets`, so it
  can't be used against the Kubernetes API.
- **A release from before this spec ignores the property** (as in spec
  026). The provider checks the release's type snapshot
  (`releaseTakesIdentity`). It reports `IdentityReady=False`
  `NeedsNewRelease` and applies nothing that depends on the property.
- **Future capabilities reuse this sign-in** (spec "Fit" 4). Their
  roles add paths to the same OpenBao role's policy (decision 4). An
  engine that wants the pod's token directly gets a second projected
  token with its own audience, never this one.

### 4. Access in the Secrets provider (spec open questions 2 and 6)

- **At setup, the OpenBao deployer:**
  - adds ServiceAccount `openbao`, which the StatefulSet uses (this
    rolls OpenBao once, and spec 026's re-unseal covers it);
  - adds the ClusterRoleBinding `serendip-openbao-tokenreview` to
    `system:auth-delegator`;
  - turns on the Kubernetes auth method at `auth/kubernetes`, if it's
    missing;
  - writes its config: only `kubernetes_host`. Every step is
    idempotent.
- **Per Deployment with an identity:**
  - an ACL policy `serendip-wl-<principalId>`;
  - a role `serendip-wl-<principalId>`:
    - bound to exactly the ServiceAccount and namespace;
    - `audience=serendip-secrets`;
    - `token_policies` = the policy;
    - `token_ttl` 15 m, `token_max_ttl` 1 h.
- **Core works out grants, and the provider works out paths** (spec
  "Fit" 3).
  - `DeploymentReconciler` lists the Secrets in reach. For each, it asks
    the policy engine whether the workload principal holds
    `serendip/secrets/value/read` there.
  - It also asks about `serendip/secrets/value/write` (Secrets
    Officer).
  - The result is a sorted `[]WorkloadGrant{Capability: "secrets",
    ResourceID, Access: "read" | "readWrite"}`.
  - The OpenBao policy gives `read` for a read grant, and `read`,
    `create`, `update` for a read-write grant. It never gives `delete`
    or `destroy`, and gives no `metadata/` delete (decision 14).
  - A new optional interface on the Secrets provider,
    `WorkloadAccessProvider`, takes it: `EnsureWorkloadAccess(ctx,
    WorkloadAccess{Name, Namespace, ServiceAccount, Audience, Grants})`,
    `DeleteWorkloadAccess` and `WorkloadAccessVersion`.
  - The OpenBao provider maps each grant to
    `secret/data/<storageKey>` and writes the policy and role.
  - A later capability adds its own grant kinds and paths, not a new
    mechanism.
- **Idempotent** (criterion 11). The reconciler hashes the grants and
  the binding into `status.identity.accessVersion`. Each resync, the
  provider reads the policy and the role back (two OpenBao GETs) and
  writes only on a difference. That also repairs a hand edit or a
  rebuilt OpenBao.
- **When a change arrives** (spec open question 6):
  - The engine's bus subscription for `RoleAssignment` events also
    enqueues the Deployment whose `principalId` the assignment names.
  - Creating or deleting a Secret enqueues the identity Deployments
    that the Secret is in reach of.
  - Both reach OpenBao within one pass, and the 30 s resync is the
    backstop.
- **Where an application finds a Secret.** `SecretStatus` gains
  `providerPath`, set by `SecretReconciler` (for OpenBao,
  `secret/data/<storageKey>`). The API, CLI and console show it, so an
  application knows what to read (spec item 5). It names a location,
  never a value.

### 5. Secret files (spec items 4 and 6–8)

- **Shape:**
  - `ComponentSpec.SecretFiles` is `{mountPath, files[{name, secret,
    key}]}`.
  - `DeploymentOverrides.SecretFiles` replaces or adds files by `name`.
    Spec 020's rule holds: promotion never carries overrides.
  - `mountPath` is absolute. It defaults to `/etc/serendip/secrets` and
    can't be under `/var/run/secrets`.
  - A `name` is a file name (`[A-Za-z0-9._-]`, no `..`). There are at
    most 32 files.
- **The reach rule (422) applies, with no Secrets role needed from the
  person** (spec item 8). The 403 check in `secretEnvChecker` is for
  variables only.
- **Delivery:**
  - The application provider applies one SecretProviderClass,
    `<component>-secret-files`, in the data-plane namespace.
    - `provider: openbao`, the role, `baoAddress` (HTTPS) and
      `baoCACertPath` (decision 13).
    - Each object is `{objectName: name, secretPath, secretKey: key}`.
    - `syncSecret` is never set.
  - `serendipIdentity.files` puts a CSI inline volume (driver
    `secrets-store.csi.k8s.io`, read-only) on the pod at `mountPath`.
  - Serendip applies the SecretProviderClass, not OpenChoreo: no RBAC
    change and no orphan risk.
- **Status and Ready.** `SecretFilesDelivered` is checked in this
  order:

  | Reason | Meaning |
  |---|---|
  | `IdentityOff` | the identity isn't on |
  | `PackageNotInstalled` | the secret-files package isn't installed |
  | `NotAuthorized` | the workload has no grant on the Secret; the condition names it |
  | `NotFound` | the Secret doesn't exist |
  | `SecretHasNoValue` | the Secret has no value |
  | `KeyNotFound` | the key isn't in the value |
  | `ProviderNotReady` | the Secrets capability isn't ready |
  | `NeedsNewRelease` | the running release predates this spec |
  | `MountFailed` | the pod's `FailedMount` event; the condition carries the event's reason, never its message, which could echo a path |
  | `Delivered` | the files are in place |

  - The key checks reuse spec 026's in-memory read. The value is read
    only when the references or the Secret's `lastSyncedAt` change, and
    it is dropped at once.
  - A Deployment with file references isn't Ready unless the condition
    is True.
  - **Amended by T009:**
    - **Beside the table:**
      - `IdentityNotReady` mirrors an identity that's on but not ready.
        A Secrets provider that isn't ready keeps its own reason.
      - The package installed but not ready is `ProviderNotReady`.
      - `SecretReadFailed` (spec 026's) covers a failed read.
      - `Failed` covers a source that can't be made.
      - `Pending` means Deploy hasn't run with the files yet.
    - **Order:** a missing Secret is `NotFound`, never `NotAuthorized`.
      The grant check skips Secrets it can't find.
    - **Holds:** every reason holds the pods as they are, as spec 026
      does. The exceptions are `IdentityOff` and a first deploy's
      `Pending`, where the pods roll without the files (RP-220).
    - **The source** goes to the platform only on a pass whose Deploy
      runs. It's removed only after a Deploy ran without it.
    - **`valueChangedAt`** is the newest `lastSyncedAt` of the named
      Secrets. `OnValueWritten`'s existing wake-up gets it there.
    - **`MountFailed` outranks the platform's `DeployFailed`.** On kind
      the platform called a pod stuck on its mount degraded, after a
      3.5 min lag (RP-221).
    - **A changed reference reaches running pods by refresh, not a
      roll** (RP-222).
- **Rotation (spec item 6).** The package turns on the driver's
  rotation with a 2 m poll by default. The package's settings can turn
  it off or change the interval (decision 6).
  - A new value reaches the file with no roll. The bound is the poll
    interval plus the kubelet's republish of the volume, about 90 s
    (T001: 134 s at 2 m, 93 s at 30 s; T016: 177 s at 2 m). **Amended in
    T016**, which measured past "the longer of" the two.
  - `status.secretFiles.valueChangedAt` records when a named Secret's
    value last changed (from `OnValueWritten`). The condition message
    gives that bound ("files refresh within about 3m30s of a
    change").
  - With rotation off, the file keeps its value until the pod restarts
    (T001).
  - This uses the driver's alpha feature (risk below). The fallback,
    rolling the pods like spec 026's annotation, stays one switch away.

### 6. The `secretfiles` package (spec item 4, "Fit" 5)

- **What it installs** (pinned in T001):
  - the Secrets Store CSI driver chart 1.6.2;
  - the OpenBao chart 0.30.8 with only its CSI part on, giving
    `openbao-csi-provider` 2.0.3.
  - Both go into namespace `serendip-secretfiles`.
  - **Driver values:** `syncSecret.enabled=false`,
    `enableSecretRotation=true`, `rotationPollInterval=2m`, and
    `tokenRequests: [{audience: serendip-secrets}]`.
  - **Provider values:** `server.enabled=false`,
    `injector.enabled=false`, `csi.agent.enabled=false` (no agent
    sidecar), and `csi.daemonSet.providersDir` set to the driver's
    `/var/run/secrets-store-csi-providers`. The two charts' defaults
    differ, and no mount works until they match.
  - **The CA:** the `serendip-secrets-ca` ConfigMap is mounted at
    `/serendip/ca`, and SecretProviderClasses use `baoCACertPath:
    /serendip/ca/ca.crt` and `audience: serendip-secrets`.
  - T001 checked this on K8s 1.34 (kind) and 1.36 (K3s). It took
    about 29 MB per node on kind.
- **Refresh settings** (spec item 6). `PUT /v1/packages/secretfiles`
  takes `settings: {rotation: {enabled, pollInterval}}`.
  - `pollInterval` is 60 s to 1 h. Below the kubelet's ~90 s republish,
    a shorter interval buys little (T001).
  - A change reapplies the driver's chart. That restarts its DaemonSet
    but no workload pod, and mounts already in place keep working
    (T001).
  - Owner at `/`, as for every package write.
  - AKS analogue: `--enable-secret-rotation` and
    `--rotation-poll-interval`. AKS ships rotation off, and Serendip
    ships it on because the spec requires rotation.
  - T007 checks whether packages already take settings. If not, the
    field is added to the package resource in this task.
  - They are installed with Helm, through the existing shell-out (ADR
    0010).
- **Declaration:** in `packageCatalogue`, with `Requirements` measured
  on the L480 in T011. Its namespace joins `platformPackages`.
- **Users are listable.** `GET /v1/packages` gains `users` for this
  package: the Deployments with secret files.
  - Removal is refused (409, naming them) while any exist.
  - This is the first package with dependents. The after-GA on-demand
    mode reads the same list.

### 7. Who may reach OpenBao (spec open question 4)

- **On Cilium** (the agent's default CNI), the OpenBao deployer applies
  a CiliumNetworkPolicy on the OpenBao pod. It allows port 8200 only
  from:
  - the API server, the host and remote nodes (`serendipd`'s service
    proxy);
  - the CSI provider's namespace;
  - pods labelled `serendip.dev/identity: "true"`, which the component
    type adds with the identity.
- **Every other pod is refused.** A pod without an identity can't even
  try a login.
- **On kindnet, and on clusters where Serendip doesn't know the CNI,**
  there's no policy, and `GET /v1/secrets/status` says
  `podAccessRestricted: false`.
- The policy is defence in depth on top of TLS (decision 13), not
  instead of it.
- **Checked on K3s 1.36 with Cilium 1.20.5 (T001):**
  - the API server's service proxy, the node and the CSI provider's
    namespace still reach OpenBao;
  - a labelled pod reaches it;
  - an unlabelled pod times out.
- **The label is self-asserted.** Anyone who can create a pod can set
  it. So the policy keeps out ordinary pods, while the Kubernetes
  sign-in and the OpenBao role remain the gate (a risk entry).

### 8. Clean-up (spec item 1, criterion 9)

- **When the identity is turned off**, `status.identity.principalId`
  stays until the reconciler has removed four things:
  - the OpenBao role and policy;
  - the ServiceAccount;
  - the SecretProviderClass;
  - every role assignment made to that principal.

  Then it clears the status.
- **Deleting a Deployment does the same in `UndeployCleanup`**, and a
  Component, Application or Project delete reaches it through the
  existing cascade.
- **Assignments are removed by the store in one transaction**
  (`DeleteAssignmentsToPrincipal`).
  - They are audited as `system:reconciler`, with the Deployment's ID
    in the reason.
  - Azure leaves such assignments as "Identity not found", and
    Serendip removes them, because the spec asks for no debris.
- Assignments *scoped to* deleted resources stay as they are today
  (dangling, granting nothing). They are out of scope here.
- **Not found counts as done** for every object.

### 9. Graph (spec item 9)

- A file reference adds a `depends-on` edge from its Component or
  Deployment to its Secret, through `secretEdges`. The Secret delete
  guard (409) then covers it unchanged.
- **A workload's assignment adds an edge** from the Deployment to the
  assignment's scope.
  - Its edge type is new, `has-access-to`, so blast-radius and
    dependents queries can tell access from dependency.
  - The edge type is set on the assignment's create and removed on its
    delete, in the same transaction.
  - It's read only by the graph endpoints, and it never blocks a
    delete.

### 10. Interfaces (spec item 10)

- **API:**
  - `PUT` and `POST /v1/deployments` take `spec.identity` and
    `overrides.secretFiles`.
  - `/v1/components` takes `spec.secretFiles`.
  - `/v1/authorization/roleAssignments` takes `principalType:
    "workload"`.
  - `GET /v1/authorization/principals?type=workload` lists the
    Deployments with an identity, by Component and Environment.
  - `GET /v1/packages` gains `users`, and `GET /v1/secrets/{id}` gains
    `providerPath`.
- **CLI** (from the catalog):
  - `--identity system-assigned|none` on deployment create and update;
  - `--secret-file name=<secret>:<key>`, `--remove-secret-file name`
    and `--secret-files-path`, on components and deployments;
  - `principalType workload` on `access assignments create`.
- **MCP:** the same catalog operations. The read-only investigation
  tools gain nothing new.
- **Console:**
  - The Deployment configure form gets an Identity switch. It shows the
    principal ID, an "Access" link that opens the role-assignment form
    with the principal filled in, and the secret-files editor, beside
    spec 026's variables.
  - The stage view shows both new conditions.
  - The Access screen's principal picker gains Workload.
  - The Secret page shows `providerPath`.
- **Nothing shows a value.**

### 11. Conditions and Ready

- **`IdentityReady`:**

  | Reason | Meaning |
  |---|---|
  | `Ready` | the identity works |
  | `Pending` | it's being set up |
  | `ProviderNotReady` | the Secrets provider isn't ready |
  | `NeedsNewRelease` | the running release predates this spec |
  | `Failed` | something failed; the message holds IDs only |

- **`SecretFilesDelivered`:** the reasons in decision 5.
- **Ready** requires `IdentityReady` when the identity is on, and
  `SecretFilesDelivered` when files are named.
- When a provider is down, nothing is changed in the cluster or in
  OpenBao, and running pods keep their mounts and tokens (spec 026's
  rule).

### 12. Upgrade (criterion 13)

- **The component type changes, so new releases carry a new hash.**
  Existing ReleaseBindings keep their pinned release.
- **T001:** moving a Deployment from a release of today's type to one
  of the new type, with the identity unset, rendered a byte-identical
  Deployment and didn't change its generation. Pinned releases aren't
  re-rendered. So nothing without an identity rolls, and T014 confirms
  it on the L480.
- Spec 026's secret variables are untouched: no shape change and no
  new check.

### 13. TLS to OpenBao (spec item 12)

- **The certificate comes from cert-manager,** which OpenChoreo's
  deployer already installs (1.21.2). Serendip adopts it rather than
  writing its own CA code.
- **The OpenBao deployer applies:**
  - a self-signed `Issuer` that makes a CA `Certificate`
    (`serendip-internal-ca`, ECDSA P-256, 10 years);
  - a CA `Issuer` from it;
  - the `openbao-tls` `Certificate`: DNS names `openbao`,
    `openbao.serendip-system`, `openbao.serendip-system.svc` and
    `….svc.cluster.local`, **plus the IP address `127.0.0.1`**; 1 year,
    renewed 30 days before it ends, with private-key rotation `Always`.
    - The IP address was added after T001. Without it, in-pod commands
      and probes at `https://127.0.0.1:8200` fail certificate checks.
- **The OpenBao listener** gets `tls_cert_file` and `tls_key_file`
  from the mounted Secret, and `tls_disable` goes.
  - The switch-over rolls OpenBao once, and the existing re-unseal
    brings it back.
- **Renewal (T001).** OpenBao 2.7 doesn't pick up a renewed
  certificate on its own: it still served the old one 30 s after the
  mounted file changed. On `SIGHUP` it served the new one at once, still
  unsealed.
  - So when the `openbao-tls` Secret changes, the deployer waits until
    the mounted file matches (the kubelet took about 40 s), then sends
    `SIGHUP` to OpenBao's PID 1 through `pods/exec`.
  - There's no roll and no outage. Criterion 14 measures it.
- **Order (T001, read from code).** The Secrets setup starts at once,
  but cert-manager comes later with the application platform. Today a
  failed setup retries with backoff (5 s to 2 min), which would work
  but is noisy and late.
  - So the Secrets setup reports "waiting for cert-manager" until its
    CRDs and webhook answer, then goes on.
  - Without cert-manager, the Secrets capability reports not ready,
    with the reason, rather than falling back to HTTP.
  - T005 checks this on a fresh install.
- **Who checks the certificate:**
  - **`serendipd`** reaches OpenBao through the API server's service
    proxy (`https:openbao:8200`). The API server doesn't check a
    backend's certificate. So that hop is encrypted, and it's trusted
    because the API server and its own TLS stand in front of it (a
    risk entry).
  - **The CSI provider** gets the CA through `baoCACertPath`, from a
    ConfigMap mounted into its DaemonSet.
  - **Pods** get the CA in a file. Serendip applies a ConfigMap,
    `serendip-secrets-ca`, in each data-plane namespace that has an
    identity Deployment, and the component type mounts it. The public
    CA certificate isn't secret.
- **Upgrade.** The first `serendipd` start on this spec switches
  OpenBao to TLS. Spec 026's variables keep working, because
  `serendipd` reads through the proxy.

### 14. Workloads writing values (spec item 2)

- **A read-write grant** gives `create` and `update` on the Secret's
  `data/` path (decision 4).
- **Serendip notices the write.** `SecretReconciler` reads KV v2's
  `current_version` from the Secret's `metadata/` path each resync, for
  every Secret (amended by T010 and confirmed by the user, 2026-12-13:
  the plan said only those some workload may write).
  - The read replaces the existence check, so it adds no GET, and no
    value reaches `serendipd`. Writability decides only the writer's
    label.
  - When the version moves, it sets `lastSyncedAt` and calls
    `OnValueWritten`. Spec 026's variables then roll, and the secret
    files' `valueChangedAt` moves. An operator's direct write, or a
    Serendip write whose status update was lost, now reaches the users
    too (RP-224).
  - On the upgrade, a value Serendip wrote before is the baseline: its
    version is recorded, and nothing rolls.
  - `status.lastWrittenBy` says `workload` when the version isn't one
    Serendip's own write made. Serendip records the versions its writes
    create.
    - T001 found that KV v2's version metadata doesn't say who wrote
      it.
    - With the audit on, the writer's principal comes from the audit
      entry's role (decision 15). Otherwise it reads `workload
      (unknown)`.
    - It's `workload` only on a Secret some identity may write; it's
      inferred, not observed. Any other unrecorded write has no writer
      (RP-223).
- **A workload's write isn't in Serendip's audit log**, because it
  didn't pass through Serendip. The opt-in audit (decision 15) records
  it. This is a risk entry.
- **A workload can't delete a value.** Deleting a Secret stays a
  Serendip operation, behind its approval (constitution 5).

### 15. The opt-in audit (spec item 13)

- **`PUT /v1/secrets/settings`** with `{workloadAudit: true}`, Owner at
  `/`, audited.
- **The device is declared in OpenBao's config, not turned on through
  its API** (amended by T001, then by T011). OpenBao 2.7.1 refuses
  `sys/audit` writes: "use declarative, config-based audit device
  management".
  - **T011:** the device is its own file, `audit.hcl`, in OpenBao's
    ConfigMap: `audit "file" "workload" { options { file_path =
    "stdout" } }`. It's applied under its own field manager
    (`serendip-openbao-audit`), so the deployer's apply of `server.hcl`
    never removes it, and turning the audit off removes only it. OpenBao
    reads every file in its config directory.
  - `SecretsSettingsReconciler` asks the provider for the setting each
    pass. The provider applies the file, waits until the mounted file
    shows it (53 s on kind, T011), sends `SIGHUP`, and checks that
    `GET sys/audit` lists the device (or doesn't). That's the same reload
    as decision 13. Once it's in effect, a pass costs one ConfigMap GET.
  - The settings report `WorkloadAuditApplied`: `Applied`, `Pending`
    (rechecked soon), `ProviderNotReady`, `Unsupported` or `Failed`.
  - Turning the audit on or off needs no restart and no reseal (T001,
    T011).
  - The entries go to OpenBao's container log.
  - When the logs package is installed, they're collected like every
    pod's logs, kept for its retention, and read by Log Reader. That's
    the Key Vault diagnostic-logs analogue: logs into Log Analytics.
  - Without the package, they stay in the container log, and the access
    log answers 503 naming the package.
- **Values never appear (T001, T011).**
  - KV v2 request and response data, and the login JWT, are
    `hmac-sha256:…`. Searches for a written value in OpenBao's log and
    in OpenObserve found nothing (T011).
  - Each entry carries `auth.metadata.role` (`serendip-wl-<principalId>`,
    so the Deployment), plus `service_account_name` and
    `service_account_namespace`. Numbers, such as a write's version, are
    in the clear.
  - Refused calls carry "permission denied".
  - The logs package's Fluent Bit tails every container log except
    kube-system's, so the entries reach OpenObserve.
- **Every caller is audited** (T011; the user chose this, 2026-12-13).
  OpenBao has no audit filter (Vault's is Enterprise-only), so
  Serendip's own calls are logged too, its 30 s check of each Secret
  included: 94% of the lines on kind (RP-225).
- **Turning it off** disables the device.
- **One risk:** OpenBao refuses requests when every audit device fails
  to write. Stdout rarely fails (RP-227).
- **A Secret's access log** (T011, replacing "the Secret's page links to
  the logs filter"; the user chose this, 2026-12-13). Serendip's log
  search covers only Deployments and Applications, so a filter had
  nothing to point at.
  - `GET /v1/secrets/{id}/accesslog` (CLI `secrets access-log`, MCP
    `secrets_access_log`) answers the Secret's entries, newest first,
    paged like a log search. Each entry has a time, an operation (`read`,
    `write`, `delete`, `other`), an outcome (`allowed`, `denied`,
    `failed`), and who: `workload` with its principal and, for a caller
    who may read it, its Deployment; `serendip`; or `other`. It never
    holds a value. The answer's `audit.state` says whether the audit
    records now (`on` with `since`, `off`, or `unknown`), so an empty
    list isn't taken for "nobody read it" (`contract-guardian`, T011).
  - It needs the logs action at the Secret (Log Reader; Reader is
    refused), as Key Vault's diagnostic logs need Log Analytics Reader.
  - The Secrets provider names where its entries are logged and reads
    them (`SecretAuditReader`). The observability provider reads the
    platform's own logs (`PlatformLogSearcher`, SQL on OpenObserve's
    container stream). Only answers on the Secret's value path count, so
    Serendip's metadata checks stay out.
  - The console's Secret page shows it (T013).
- **The writer in `lastWrittenBy`** (decision 14). With the audit on, a
  noticed write's writer comes from OpenBao's own log of the last
  10 minutes: the answer to the write that made the noticed version. A
  workload's names its principal. Any other caller clears the inferred
  `workload`. When it can't be found, the inference stands (RP-226).
- Its cost per read is measured on the L480 (criterion 16, T014).

## What it costs

- **`serendipd`:**
  - Per Deployment with an identity, each resync costs two OpenBao GETs
    and one cluster GET.
  - Each assignment or Secret change triggers one policy-engine
    decision per candidate Secret.
  - It adds no goroutines. Target: idle RSS within 2 MiB of spec 037's
    on the same host (criterion 12).
- **OpenBao:**
  - one role and one policy per identity;
  - a login every ≤ 15 m per pod that fetches;
  - one read per mounted pod every 2 m.
- **Cluster, without the package:**
  - one ServiceAccount per identity;
  - no new pods.
- **Cluster, with the package:** two DaemonSets, measured on the L480
  and shown before install.

## Risks to register (RP-199 onward)

- **The API server doesn't check OpenBao's certificate** on
  `serendipd`'s proxy hop. That hop is encrypted, and it's trusted
  through the API server.
- **Certificate renewal and audit changes reach OpenBao by `SIGHUP`
  through `pods/exec`** (decisions 13 and 15). A missed signal leaves
  the old certificate served until the next resync sends it again.
- **The network policy's identity label is self-asserted** (decision
  7). It's defence in depth, not a gate.
- **Writes by workloads aren't in Serendip's audit log.** They are in
  OpenBao's when the opt-in audit is on.
- **Noticing writes by workloads costs no extra OpenBao GET** (amended by
  T010): the version read replaces the existence check. Every
  unrecorded version counts as a write (RP-224).
- **OpenBao blocks requests if its audit device can't write** (stdout).
- **Anyone who can change what a Deployment runs can read every Secret
  its identity holds**, as in Azure. Granting the role is the guard.
- **Rotation uses the CSI driver's alpha feature.** The fallback is a
  roll.
- **Workload reads are audited only when an Owner opts in,** as in
  Azure. They are kept only while the logs package keeps them.
- **An issued OpenBao token outlives its pod** by up to 15 m.
- **Assignments in reach are cut to the Deployment's Project**, which
  is narrower than Azure's management-group inheritance.
- **The OpenBao ServiceAccount change rolls OpenBao once** on upgrade.
  It comes back sealed and is re-unsealed within 10 s.
- **The CSI driver's support for K8s 1.36 isn't published.** It worked
  on 1.34 and 1.36 in T001, and is pinned at 1.6.2.
- **Each identity costs two OpenBao GETs per resync.**

## Build vs adopt

- **Builds:**
  - the `workload` principal and its rules;
  - the grant computation;
  - the OpenBao role and policy writer;
  - the ServiceAccount and SecretProviderClass apply.
- **Adopts:**
  - OpenBao's Kubernetes auth;
  - the Secrets Store CSI driver;
  - `openbao-csi-provider`;
  - Kubernetes projected tokens;
  - cert-manager, already installed, for OpenBao's certificate;
  - OpenBao's audit device.
- **Rejects:**
  - OpenBao's agent injector (a sidecar per pod);
  - templated OpenBao policies;
  - OpenChoreo `files` with External Secrets Operator;
  - rendering the ServiceAccount or SecretProviderClass through the
    component type (it needs RBAC, risks an orphan, and only moves the
    clean-up);
  - an Azure Key Vault-compatible API (the user, 2026-12-13).

## Not done (from the spec's Out)

- user-assigned identities, federated identity credentials and
  workload calls to Serendip's API (a proposed spec of their own, in
  the PRD);
- workloads deleting values;
- service-to-service identity;
- federation to clouds;
- moving existing variables to files;
- certificates for the console and apps (spec 034);
- workload access in Serendip's own audit log;
- dynamic credentials;
- other clusters;
- removing assignments scoped to deleted resources (decision 8).

## Tasks

See `tasks.md`.
