# ADR 0030: Workload identity, secret files, and TLS to the secrets store

Status: Accepted
Date: 2026-12-14 (spec 036 T015; the plan approved 2026-12-13)

Amends ADR 0024's revisit and ADR 0009's "Auth methods" note.

## Context

Spec 026 (ADR 0024) gives a running Component a secret in one way only.
Serendip reads the value and writes it into a plain cluster Secret, and
the pods read it as environment variables. So every delivered value
rests in the cluster's store (RP-096). Pods can't reach the Secrets
capability themselves, and a value can't be a file. ADR 0024's revisit
named this decision: a file mount, and fetches by the application
itself, beside the variables. Both need the workload to have an
identity of its own, which `identity.md` section 3 described from the
start but nobody had built.

The constraints:
- **Azure is the model** (ADR 0014). A system-assigned managed identity
  per App Service or slot, *Key Vault Secrets User* and *Secrets
  Officer* assigned to it, the AKS Key Vault CSI driver, workload
  identity with the Key Vault SDK, and Key Vault's diagnostic logs.
- **Lightweight** (constitution 4). Nothing new runs unless a person
  installs it, and `serendipd` stays within a few MiB.
- **Reconciled** (constitution 3). An assignment made or removed reaches
  the secrets store within one resync, and a hand edit is undone.
- **No product names in `core/`** (constitution 1), and no new Go
  dependency.
- **A workload never deletes a value.** A delete stays a Serendip
  operation behind an approval (constitution 5).
- **The secrets store took plain HTTP.** Once pods can call it, that's
  no longer acceptable (the user, 2026-12-13).

## Decision

### 1. A Deployment can have its own identity

- **A field, not a resource:** `spec.identity.type` is
  `SystemAssigned` or `None` (absent means `None`). A resource would need
  its own lifecycle, delete approval and graph node for something that
  lives and dies with one Deployment. A user-assigned identity would be
  the resource kind, later.
- **The principal ID is a new UUIDv7,** made by the handler when a write
  turns the identity on. It's in that write's answer
  (`status.identity.principalId`), as Azure answers with `principalId`.
  So one `terraform apply` can turn an identity on and assign it a
  role.
- **Turning it off and on gives a new ID,** so an old assignment can
  never come back to life. Turning it on again before the old one's
  clean-up has finished is 409 (RP-201).
- **The principal is `{type: "workload", id}`.** It never signs in to
  Serendip and has no audit actor. It exists to be named in role
  assignments.
- One identity per Deployment, so each Environment's copy of a
  Component has its own, and development and production never share
  access.

### 2. A workload holds Secrets roles only, in its Project's reach

- **The roles are a list,** `policy.WorkloadAssignableRoles`: Secrets
  User and Secrets Officer. Any other role is 400, as for a `node`
  principal. Later capabilities add their data roles to the list, with
  no new rule in the code. Role definitions carry
  `assignableToWorkloads`, so clients offer only these.
- **The principal must be live** (a Deployment whose identity is on and
  holds that ID), and **the scope must be in reach**: the Deployment's
  Project, a scope inside it, or a scope on the Project's path up to
  `/`. Both are 422.
- **What an assignment covers is cut to reach.** An assignment at `/`
  covers the Secrets at `/` and in the Deployment's own Project, never
  another Project's (RP-199). This is narrower than an Azure assignment
  at a management group. It matches Microsoft's Key Vault advice: a
  vault per application per environment, with roles at the vault.
- **Who may assign is unchanged:** User Access Administrator or Owner at
  the scope (403, audited), through the same role-assignment API.
- **The graph gets `has-access-to`** from the Deployment to each scope
  its assignments name, written in the assignment's own transaction. It
  never blocks a delete.
- **A gone principal's assignments are removed** by the reconciler in
  one transaction, with one Approval decided by policy (RP-202). Azure
  leaves them as "Identity not found"; the spec asked for no debris.

### 3. The pod's credential is a projected ServiceAccount token

- **One ServiceAccount per identity,** `<component>-identity`, in the
  Deployment's data-plane namespace, with no API-server token mounted.
  The application provider applies it directly, as it applies
  `<component>-secret-env`, so Serendip owns its clean-up and OpenChoreo
  needs no new RBAC.
- **The component type's reserved `serendipIdentity` property** gives
  the pod the ServiceAccount, a projected token (audience
  `serendip-secrets`, 1 h, at
  `/var/run/secrets/serendip/identity/token`), the CA, the network
  label, and the variables that say where the store is and how to sign
  in (`application-platform.md`). The variables and labels are sent as
  values, so the type names no secrets product.
- **Unset, it renders today's pod byte for byte** (a golden test), so
  the type's change rolls nothing. The ServiceAccount is set in both pod
  fields, `serviceAccountName` and its deprecated twin, and omitted from
  both, so turning an identity off clears both (RP-212).
- **A release from before this spec** reports `NeedsNewRelease` and gets
  nothing that needs the property.
- **The token's audience isn't the API server's,** so it can't be used
  against Kubernetes. A later engine that wants the pod's token gets a
  second projected token with its own audience, never this one.

### 4. The secrets store lets each identity in through its own role

- **OpenBao's Kubernetes auth method,** configured with only
  `kubernetes_host`. OpenBao reviews tokens with its own ServiceAccount
  (`openbao`, bound to `system:auth-delegator`).
- **One ACL policy and one role per identity,** both named
  `serendip-wl-<principalId>`. The role binds exactly one ServiceAccount
  in one namespace, with the audience, its own policy only, and tokens
  of 15 minutes (1 hour at most).
- **Core works out grants, and the provider works out paths.** The
  Deployment reconciler asks the policy engine, for each Secret in
  reach, whether the principal holds value read and value write. The
  answer is a list of `WorkloadGrant{capability, resourceID, access}`,
  `read` or `readWrite`. The OpenBao provider maps each to the Secret's
  `data/` path: `read` for one, `read`, `create`, `update` for the
  other. A grant never gives `delete`, `destroy` or `metadata/`.
- **Idempotent and self-repairing.** Each pass reads the policy and the
  role back (two OpenBao GETs) and writes only on a difference, which
  also undoes a hand edit or refills a rebuilt store.
- **Changes arrive by event.** A role-assignment change, or a Secret
  created or deleted, wakes every identity (RP-209), and the 30 s
  resync is the backstop. Checked live: an assignment reached the pod
  in 2 s, a removal in 1 s.

### 5. Secret files come from an optional package

- **The `secretfiles` package** installs the Secrets Store CSI driver
  (chart 1.6.2) and OpenBao's CSI provider (`openbao-csi-provider`
  2.0.3, from the OpenBao chart 0.30.8 with only its CSI part on), by
  Helm (ADR 0010), in `serendip-secretfiles`. It is the AKS Key Vault
  CSI driver's analogue.
- **The shape:** `spec.secretFiles {mountPath, files[{name, secret,
  key}]}` on a Component, with `overrides.secretFiles` on a Deployment
  replacing or adding files by name.
- **The file is read on the pod's node with the Deployment's own
  identity.** Serendip applies one SecretProviderClass per Deployment
  (`<component>-secret-files`), never with `syncSecret`. The value
  never enters the cluster's store, Serendip's store, the audit log or
  the platform's objects (spec 036 criterion 5, searched on kind and the
  L480).
- **Naming a Secret in a file needs no Secrets role from the person,**
  unlike a secret variable: the workload's own assignment decides, as
  in Azure. The reach rule (422) still applies. The flip side is stated
  plainly: anyone who can change what a Deployment runs can read every
  Secret its identity can read (RP-233).
- **Files refresh in place.** The driver's rotation is on by default,
  polling every 2 minutes, and the package's settings turn it off or set
  the interval (60 s to 1 h), like AKS's `--enable-secret-rotation` and
  `--rotation-poll-interval`. The bound is the interval plus the
  kubelet's republish, about 90 s (3m30s at the default; corrected in
  T016, which measured 177 s at 2 m). It's the driver's alpha
  feature (RP-216). Rolling the pods, as spec 026 does, stays the
  fallback.
- **The package names its users,** the Deployments with secret files,
  and its removal is 409 while any exist. It's the first package with
  dependents; the after-GA on-demand mode reads the same list.
- **Its cost was measured on the L480:** 35 MiB and 5 millicores idle,
  40 MiB and 10 millicores in use, shown by `GET /v1/packages` before
  install.

### 6. An application can fetch its own values

A pod with an identity reads, at any time, any Secret it holds a role
on, through OpenBao's own API and client libraries. `BAO_ADDR` and
`BAO_CACERT` make the standard clients work unchanged, and each Secret
shows its `providerPath`. Serendip ships no client library or SDK, and
offers no Key Vault-compatible API (`docs/roadmap-after-ga.md`,
decision 1).

### 7. The secrets store serves TLS only

- **cert-manager issues the certificate.** The application platform's
  setup already installs it (1.21.2), so Serendip adopts it rather than
  writing CA code. The OpenBao deployer applies a self-signed Issuer,
  an internal CA (`serendip-internal-ca`: ECDSA P-256, 10 years, its
  key kept when it renews), a CA Issuer, and `openbao-tls` (the
  Service's DNS names and `127.0.0.1`; 1 year, renewed 30 days before
  it ends).
- **The Secrets capability now depends on cert-manager.** Its setup
  waits ("waiting for cert-manager: …", every 5 s) until cert-manager's
  API and webhook answer. Without cert-manager, Secrets aren't ready;
  there's no plain-HTTP fallback (RP-207).
- **Renewal is a `SIGHUP`, not a roll.** OpenBao 2.7 reads its
  certificate only at start and on `SIGHUP`. `CertReloader` compares the
  issued certificate with the one served once a minute and, once the
  mounted file holds the new one, signals OpenBao through `pods/exec`
  (RP-206). Forced renewals ran with no failed request on kind and on
  the L480.
- **Who checks the certificate:** pods (the CA comes as the
  `serendip-secrets-ca` ConfigMap, a file named by `BAO_CACERT`) and the
  CSI provider do. `serendipd`'s hop goes through the API server's
  `https:` service proxy, which encrypts it but doesn't check it
  (RP-205). The internal CA's key is a Secret in `serendip-system`
  (RP-208).
- **The switch rolls OpenBao once on upgrade,** together with its new
  ServiceAccount: one roll, about 11 s without Secrets on kind and on
  the L480, and re-unsealed by spec 026's path (RP-203). No workload
  rolls, and spec 026's variables keep working.

### 8. Writes by workloads are noticed

A Secrets Officer workload writes through OpenBao's API, past
Serendip. Each pass reads the value's version (KV v2's metadata, no
value) in place of the old existence check, so it costs no extra GET.
A version Serendip didn't record is a write it didn't make: the
Secret's `lastSyncedAt` moves, spec 026's variables roll, and secret
files' `valueChangedAt` moves (RP-224). `lastWrittenBy` says
`serendip` or `workload`. Without the audit, `workload` is inferred
(RP-223).

### 9. Workloads' access is audited when an Owner opts in

- **`PUT /v1/secrets/settings {workloadAudit}`,** Owner at `/` only,
  audited. It's off by default, as Key Vault's diagnostic logs are.
- **The device is OpenBao's own file audit device,** writing to stdout,
  declared in its own `audit.hcl` in OpenBao's config. OpenBao 2.7
  refuses `sys/audit` writes, so the file is applied and OpenBao takes
  it on `SIGHUP`. The settings report `WorkloadAuditApplied`.
- **Values are HMACs.** Each entry names the role, and so the
  Deployment.
- **Every caller is audited,** since OpenBao has no audit filter
  (RP-225). On the L480 a read costs 3.9 KB of log while it's on.
- **The logs package keeps the entries,** and
  `GET /v1/secrets/{id}/accesslog` reads one Secret's for a Log Reader,
  as Key Vault's logs land in Log Analytics. Serendip's own audit log
  still records only changes made through Serendip (RP-234).

### 10. On Cilium, only the right callers reach the store

The OpenBao deployer applies `serendip-openbao-ingress`, which lets port
8200 in only from the API server, the nodes, the CSI provider's
namespace and pods labelled `serendip.dev/identity: "true"`. The label
is self-asserted, so it keeps ordinary pods out while the sign-in and
the role stay the gate (RP-229). `GET /v1/secrets/status` says
`podAccessRestricted`. Without Cilium there's no policy, and it says
`false`.

## Alternatives rejected

- **OpenBao's agent injector,** or any sidecar per pod. It adds a
  container to every pod, and AKS has no equivalent.
- **OpenChoreo's `files` with `secretKeyRef`.** It needs External
  Secrets Operator, which ADRs 0020 and 0024 turned down, and ends in a
  cluster Secret.
- **The driver's `syncSecret`.** It would copy the value into a cluster
  Secret and bring RP-096 back.
- **Templated OpenBao policies.** They need entity metadata, and a
  mistake would widen every identity at once.
- **Rendering the ServiceAccount and SecretProviderClass through the
  component type.** OpenChoreo's agent may not write
  SecretProviderClasses, an unknown kind can be orphaned, and it only
  moves the clean-up.
- **Rendering `serviceAccountName: default` when the identity is off**
  (T001's first fix). No live template set the field, so adding it would
  have rolled every Deployment on upgrade (RP-212).
- **An identity resource kind** for a system-assigned identity (decision
  1).
- **Rolling pods on every rotation** for files. Refresh in place does it
  without a restart; rolling stays the fallback.
- **Keeping plain HTTP beside TLS,** or Serendip's own CA code instead
  of cert-manager.
- **Filtering the audit** to workloads' calls: OpenBao has no filter
  (Vault's is Enterprise-only), and dropping lines in the logs
  collector would put OpenBao's format into the logs package.
- **A Key Vault-compatible API** for applications.

## Consequences

- **Values delivered as files, or fetched by the application, never
  rest in the cluster store.** RP-096 is narrowed to secret variables,
  which stay as built: an environment variable can't avoid a cluster
  Secret. A person moves a variable to a file by hand.
- **The Secrets capability depends on cert-manager,** which the
  application platform installs. Its setup waits for it.
- **The upgrade rolls OpenBao once** (about 11 s without Secrets) and
  nothing else; the component type's change moved bindings to new
  releases without changing any Deployment (T007, T014).
- **Costs:** per identity, two OpenBao GETs and one cluster GET per
  resync, one OpenBao role and policy, and one ServiceAccount. No new
  pods without the package. `serendipd`'s idle RSS on the L480 was 38.4
  MiB on spec 036 against 40.8 MiB on spec 037 (40.3 MiB an hour later).
- **Workload writes and reads aren't in Serendip's audit log;** they're
  in OpenBao's while the opt-in audit is on (RP-234).
- Risks: RP-199 to RP-234. Detail: `secrets.md`, `authorization.md`,
  `application-platform.md`, `identity.md` section 3, and
  `specs/036-workload-identity/`.

## Revisit

- **User-assigned identities, federated identity credentials, and
  workloads calling Serendip's API** with their identity: a proposed
  spec of their own in the PRD, before the Terraform provider.
- **When a later capability gives workloads access** (a database, object
  storage): its data roles join `WorkloadAssignableRoles` and its grants
  add paths to the same OpenBao role.
- **When OpenBao gains an audit filter** (RP-225), reloads certificates
  by itself (RP-206), or when the CSI driver's rotation leaves alpha or
  changes (RP-216).
- **When `serendipd` runs inside the cluster** and can check OpenBao's
  certificate itself (RP-205).
