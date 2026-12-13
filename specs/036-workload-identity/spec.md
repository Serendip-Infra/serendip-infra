# Spec 036: Workload identity

Status: Approved, 2026-12-13 (Draft 2, which adds "Fit with the
after-GA plan"). Amended the same day, as the user chose:
- TLS to the Secrets provider, workloads writing values (Secrets
  Officer), an opt-in audit of workload reads and rotation settings
  join this spec (items 2, 6, 12 and 13).
- User-assigned identities, federated identity credentials and workload
  calls to Serendip's API go to a proposed spec of their own (Out).

Epic #382. `identity.md` section 3 has described workload identity since
the start, and it's still unbuilt: "platform and workload identity are
not built yet". Spec 026 (ADR 0024) gives a running Component a secret
in only one way. Serendip reads the value and writes it into a plain
cluster Secret, which pods read as environment variables. As a result,
the value rests in the cluster's store (RP-096). Pods can't reach the
Secrets capability themselves, and a value can't be a file. ADR 0024's
revisit trigger names this spec: a file mount, and fetches by the
application itself, added beside the environment variables. Both are
Azure patterns, and both need the workload to have an identity of its
own.

## Problem

- **A workload has no identity.** Only people, groups, API keys, AI
  agents and nodes can hold a role. A running Component can't be given
  access to anything, so Serendip has to read on the Component's behalf
  and copy the value into the cluster.
- **Every delivered value rests in the cluster store.** Anyone with
  `get secrets` in the data-plane namespace, or a cluster-admin
  kubeconfig, can read every secret variable (RP-096). The store
  encrypts it at rest only on the agent's K3s installs, and the key is
  on the same disk.
- **Some software needs files, not variables.** TLS keys, service
  account JSON and config files with credentials in them don't fit
  in an environment variable. Today the only option is a variable that
  the application writes to disk itself.
- **An application can't read a secret when it needs it.** It gets
  values only at container start. A rotation restarts its pods
  (RP-098), and it can't read a Secret it didn't name ahead of time.
- **Who may read what isn't visible in one place.** A Component's
  access to Secrets is implied by the references that people added,
  not shown as role assignments the way Azure shows a managed
  identity's access.

## Scope

### In

1. **A Deployment can have its own identity** (Azure: a system-assigned
   managed identity, which each App Service and each deployment slot
   gets separately). It's off by default and is turned on per
   Deployment, and so per Component in each Environment. Development
   and production therefore never share access. Turning it on creates a
   new principal type, `workload`, that role assignments can name. The
   Deployment shows the principal's ID, which is already in the answer
   to the write that turns the identity on (Azure answers with
   `principalId` the same way). Turning it off, or deleting the
   Deployment, Component, Application or Project, removes the identity,
   its role assignments and everything it created in the cluster and in
   the Secrets provider.
2. **Workload identities hold Secrets roles only.** A `workload`
   principal can hold Secrets User (reading values) or Secrets Officer
   (reading and writing values) at a Secret, or at a scope that
   contains Secrets, but only in its own Project or above it. This is
   the same reach rule that spec 026 uses for references, and it
   matches Microsoft's advice of a vault per application per
   environment, with roles at the vault. Every other role is refused
   (400), as for `node` principals.
   - The roles a `workload` principal may hold are kept as one list,
     not as a rule in the code. Later capabilities add their data roles
     to it ("Fit with the after-GA plan").
   - A workload never deletes a value. A delete stays a Serendip
     operation behind an approval (constitution 5).
   - A value that a workload writes is noticed like one written through
     Serendip. Deployments that take it as a spec 026 variable roll, and
     the Secret's status shows the change.
   - Making or removing these assignments uses the existing
     authorization rules (User Access Administrator or Owner at the
     scope), the same role-assignment API, and the same audit trail.
   - Azure analogue: assigning *Key Vault Secrets User* or *Key Vault
     Secrets Officer* to an app's managed identity.
3. **The identity works in the cluster.** An identity that is turned on
   gives the Deployment's pods credentials that the Secrets provider
   accepts. They are short-lived, bound to the pod and renewed by the
   platform, not stored keys. The provider lets them read exactly the
   Secrets that the workload's role assignments cover. Adding an
   assignment or removing one reaches the provider within one resync,
   reconciled like everything else (constitution 3). A pod of another
   Deployment, or of another Environment, can't use these credentials.
4. **Secrets as files** (Azure: the AKS Key Vault CSI driver). A
   Component, or a Deployment's overrides, can mount Secret keys as
   files at a path in the container. The value is read by the pod's
   node through the workload's identity at pod start. It **never
   enters the cluster store**, Serendip's store, the audit log or the
   platform's objects, which closes RP-096 for these values. This needs
   an **optional package** (`secretfiles`, or a name chosen in the
   plan). It is installable only with its cost measured on the L480,
   like `build` and `tracing`. Without the package, file references are
   refused (422) or reported as not delivered.
5. **Fetches by the application itself** (Azure: workload identity with
   the Key Vault SDK). A pod with an identity is told where the Secrets
   provider is and how to sign in with its pod credentials, through
   documented environment variables. It can then read, at any time, any
   Secret it holds a role on, through the provider's own API and client
   libraries. Serendip adds no client library or SDK of its own.
6. **Rotation.** A new value reaches a mounted file without a manual
   restart, and the Deployment's status says how it got there and when:
   a file refresh or a rolling restart, whichever the plan chooses. An
   application that fetches its own values sees the new one on its next
   read.
   - The package's file refresh can be turned off and its interval set,
     as the AKS add-on's `--enable-secret-rotation` and
     `--rotation-poll-interval` allow.
   - Unlike AKS, it's on by default, because this spec requires
     rotation.
7. **Honest status.** A Deployment reports as conditions whether its
   identity is ready and whether its secret files are delivered. When
   they aren't, the reason names the Secret and key, never a value:
   the identity is off, the workload has no role on the Secret, there's
   no value or no such key, the package isn't installed, or the Secrets
   capability isn't ready. A Deployment whose files can't be mounted
   isn't Ready.
8. **Authorization for file references.** Naming a Secret in a file
   mount needs no Secrets role from the person, unlike spec 026's
   variables: the workload's own role assignment decides it, as in
   Azure. Without that assignment the mount isn't delivered (item 7).
   The spec 026 variables keep their rule unchanged. The docs say
   plainly that anyone who can change what a Deployment runs can read
   every Secret its identity can read, as in Azure.
9. **Graph and deletes.** A file reference `depends-on` its Secret, and
   the Secret delete guard (409, naming the users) covers it. A
   workload's role assignment appears in the graph from the Deployment
   to the scope that it covers.
10. **Interface parity** (constitution 7): API, CLI, MCP and the console
    can turn an identity on or off and show it. They can assign roles to
    it and remove them, using the existing role-assignment screens with
    the new principal type. They can add, change and remove file
    references, and show the new conditions. Nothing shows a value.
11. **Docs:** an ADR on workload identity and secret files (it amends
    ADR 0024's revisit), `identity.md` section 3, `secrets.md`,
    `authorization.md` (the `workload` principal),
    `application-platform.md`, `operations.md`, `cli-and-mcp.md`,
    `docs/build-vs-adopt.md` and `docs/risk-register.md` (RP-096
    narrowed, plus new entries).
12. **TLS to the Secrets provider** (Azure: Key Vault answers HTTPS
    only). The Secrets provider listens only on TLS, with a certificate
    from a cluster-internal CA that renews itself.
    - `serendipd`, the secret-files package and pods with an identity
      all reach it over TLS and check its certificate.
    - Pods get the CA as a file named by an environment variable.
    - Nothing reaches the provider in plain HTTP afterwards. This is
      separate from spec 034, which covers certificates for the console
      and apps.
13. **An opt-in audit of workload access** (Azure: Key Vault diagnostic
    logs, whose `SecretGet` entries appear only once logging is turned
    on). An Owner can turn on the Secrets provider's own audit log,
    and it's off by default.
    - Each entry says which workload (by Deployment) read or wrote which
      Secret, and when. It never holds a value.
    - The entries reach the logs package when it's installed, and are
      kept for as long as it keeps logs. People with Log Reader read
      them.
    - Its cost is measured on the L480.

### Out

- **OpenBao's agent injector** and any per-pod sidecar. It adds a
  container to every pod, and AKS has no equivalent (epic #382).
- **User-assigned identities, federated identity credentials, and
  workloads calling Serendip's API with their identity.** These are a
  proposed spec of their own (the user, 2026-12-13), placed in the PRD
  before the Terraform provider. Each Deployment here has only its own
  system-assigned identity.
- **Any role beyond Secrets User and Secrets Officer**, and workloads
  deleting values.
- **Service-to-service identity** between Components (`identity.md`,
  "Service-to-service"), SPIFFE, and mTLS.
- **Federation to clouds** (an Entra ID app, AWS IAM roles) and OIDC
  login clients for Components ("Human login (frontend)").
- **Moving existing secret variables to files** automatically.
  Variables stay as they are, and a person changes a variable to a file
  by hand.
- **Workload reads in Serendip's own audit log.** They go to the
  provider's opt-in audit log instead (item 13). Serendip's audit log
  keeps recording only changes made through Serendip, as in RP-100.
- **Dynamic credentials, PKI and secret versions pinned per release.**
- **Clusters other than the one Serendip runs its data plane on.**
- **An Azure Key Vault-compatible API.** Apps read through the
  provider's own API and standard clients (item 5). The user decided on
  2026-12-13 that this holds for every capability
  (`docs/roadmap-after-ga.md`, decision 1).

## Fit with the after-GA plan

`docs/roadmap-after-ga.md` (agreed 2026-12-13) builds on this spec.
Later capabilities (a database, object storage, a cache, messaging) give
workloads access through this identity, and a Terraform/OpenTofu
provider maps its shapes. Nothing below widens this spec's scope. It
keeps that later work an addition rather than a rework.

1. **The roles a workload may hold are a list** (item 2). It holds only
   Secrets User here. Each later capability adds its own data roles to
   it, with no new rule in the code.
2. **The principal ID is in the answer to the write that turns the
   identity on** (item 1). One `terraform apply` can then turn an
   identity on and assign it a role. This leans open question 5 toward
   a field on the Deployment, which matches `azurerm`'s
   `identity { type = "SystemAssigned" }` block and its `principal_id`.
3. **A role reaches the provider through paths that the role carries**
   (open question 2). A later role, such as one whose path issues a
   short-lived database user from OpenBao (roadmap item 3), then adds
   paths, not a new mechanism.
4. **The pod's sign-in can be reused** (open question 1). A later
   capability's workload gets its own credentials from the Secrets
   provider through the same sign-in. An engine that accepts the pod's
   token directly gets a token with its own audience, never this one.
5. **The secret-files package has dependents** (item 4). Pods mount files
   from it, so the after-GA on-demand mode (roadmap item 2) must never
   stop it while any Deployment uses it. The plan makes its users
   listable, which removing it needs anyway.

## Affected resources and capabilities

- **Resources:** `Deployment` gains an identity setting, the identity's
  principal ID in its status, file references in its overrides, and the
  identity and file conditions. `Component` gains file references.
  `RoleAssignment` gains the `workload` principal type and its rules.
  `Secret` keeps its shape and gains `depends-on` edges from file
  references.
- **Secrets settings** gain the opt-in workload audit (Owner at `/`),
  and the secret-files package gains its refresh settings.
- **Capabilities:** Secrets (accepts workload credentials and keeps
  access in step with role assignments, listens on TLS only, and
  notices values that workloads write), Application Platform (gives
  pods their identity, mounts files and sets the fetch variables),
  Authorization (the new principal type), and Packages (the optional
  secret-files package).
- **Interfaces:** `/v1/deployments`, `/v1/components`,
  `/v1/authorization/roleAssignments`, `/v1/packages`, the CLI, MCP
  tools and the console.

## Acceptance criteria

These run on a real cluster (kind, and the L480 for 4, 12 and 13)
unless a unit test is named.

1. **Identity on and off.** Turning on a Deployment's identity shows its
   `workload` principal ID, in the answer to that write. The cluster
   and the Secrets provider then hold its identity objects, and its
   pods are rolled once. Turning it off removes those objects and the
   principal's role assignments, leaving no debris (each one is
   searched for).
2. **Access follows role assignments.** A pod with an identity and
   Secrets User on Secret A reads A's value through the provider's API
   with its pod credentials, and is refused for Secret B. Assigning B
   lets it read B within one resync. Removing an assignment refuses the
   pod again within one resync. All are checked from inside the pod.
3. **No borrowing.** A pod of another Deployment, a pod of the same
   Component in another Environment, and a pod without an identity
   can't read A with their own credentials. A credential copied out of
   the pod stops working when it expires.
4. **Secret files.** With the package installed, a Component with a
   file reference to a key of A, deployed with an identity holding
   Secrets User on A, has the file at the path with the value. This is
   checked on kind and on the L480.
5. **No value in the cluster store or Serendip.** After 4 and 6, the
   file's value appears in none of these: the cluster's Secrets
   (searched in every namespace), Serendip's database (including
   `audit_log` and events), any API response other than
   `GET /v1/secrets/{id}/value`, `serendipd`'s log, or the platform's
   objects. A search for the value checks each one.
6. **Rotation.** Writing a new value to A makes the mounted file show
   it within the documented bound, with no edit to the Component or
   Deployment, and the status shows when. A pod that fetches A sees the
   new value on its next read. With the package's file refresh turned
   off, the file keeps the old value until the pod restarts. With a
   different interval set, the new interval is the bound.
7. **Honest status.** A file reference where the workload has no role
   on the Secret, the Secret has no value, the key doesn't exist, the
   identity is off, or the package isn't installed leaves the
   Deployment not Ready. Its condition names the cause and the Secret
   and key, never a value, and fixing the cause clears it with no other
   edit. When the Secrets capability isn't ready, the condition says so
   and running pods are left as they are.
8. **Role rules.** Assigning any role other than Secrets User or
   Secrets Officer to a `workload` principal, assigning one outside its Project's reach, or
   naming a Deployment that doesn't exist or has no identity is refused
   with 400 or 422. Assigning without User Access Administrator or
   Owner at the scope is 403 and audited. These are unit-tested, and the
   live cases are checked as well.
9. **Delete and clean-up.** Deleting a Secret that a file reference
   names is 409 and names the users. Deleting the Deployment, the
   Component, the Application or the Project removes the identity, its
   role assignments and its cluster and provider objects.
10. **Parity.** Each of these works through the API, CLI, MCP and the
    console: turning an identity on and off, assigning a role to it and
    removing one, adding, changing and removing a file reference, and
    viewing the status. The console never shows a value.
11. **Idempotent.** With nothing changed, a reconcile pass writes
    nothing to the cluster's identity or mount objects, the platform's
    objects or the provider's access configuration. This is checked by
    resource versions and the provider's state across several passes.
12. **Lightweight** (constitution 4). `serendipd`'s idle RSS stays within
    a few MiB of spec 037's on the same host. Without the package, the
    feature adds no pods. The package's CPU, memory and pod count are
    measured on the L480 and shown by `GET /v1/packages` before install.
13. **Existing installs.** Upgrading a cluster that runs spec 026 secret
    variables (the L480) keeps them working unchanged, and no
    Deployment without an identity changes. Any one-time roll is
    measured and recorded.
14. **TLS only.** After setup:
    - a plain-HTTP request to the Secrets provider from inside the
      cluster is refused;
    - `serendipd`, a mount and a pod's own read all work over TLS with
      the certificate checked;
    - a pod that trusts a different CA fails to connect;
    - when the certificate renews (forced in the test), everything
      keeps working with no manual step, and any brief outage is
      measured and recorded.

    This is checked on kind and on the L480.
15. **Workloads writing values.** A pod whose identity holds Secrets
    Officer on A writes a new value through the provider's API. Then:
    - `GET /v1/secrets/{id}/value` returns it;
    - a Deployment that takes A as a spec 026 variable rolls within one
      resync, and A's status shows the change;
    - the same pod can't delete A's value;
    - a Secrets User pod can't write.
16. **Opt-in audit.** It's off by default, and the provider writes no
    audit entries. After an Owner turns it on:
    - a pod's read and write of A each give one entry naming the
      Deployment and the Secret, holding no value (a search for the
      value finds nothing);
    - with the logs package, the entries are found in the logs by a Log
      Reader;
    - turning it off stops the entries;
    - turning it on or off without Owner at `/` is 403 and audited.

    The cost per read is measured on the L480.

## Open questions (for the plan)

1. **The pod credential.** Most likely it's a projected ServiceAccount
   token with its own audience and a short lifetime. Who creates the
   ServiceAccount: the component type, or the application provider
   directly? Can OpenChoreo 1.3.x's component type set
   `serviceAccountName` and a projected volume without changing the
   release hash of Deployments that have no identity?
2. **The provider side.** How OpenBao's Kubernetes auth is turned on
   and configured (the API server address, token review rights, and the
   reviewer's own credentials). Whether there is one auth role and
   policy per Deployment, or a templated policy. How role assignments
   at a Project or Application scope become policy paths, with the
   paths carried by the role ("Fit with the after-GA plan", 3). Check
   this with the `oss-researcher`.
3. **The file package.** The Secrets Store CSI driver plus OpenBao's
   CSI provider is the default candidate (the AKS analogue): its two
   DaemonSets, versions and cost. Whether its rotation reconciler is
   used or Serendip rolls the pods. Its "sync to cluster Secret" option
   stays off, because it would bring RP-096 back.
4. **Reachability from pods.** OpenBao's Service is internal to
   `serendip-system`. The plan must cover what network policy (spec
   025) allows pods with an identity to reach it, and whether pods
   without an identity are kept out. **Superseded (the user,
   2026-12-13):** plain HTTP is no longer accepted. Item 12 puts TLS
   on the provider in this spec.
5. **Where the identity lives in the model.** It could be a field on
   the Deployment (closest to a system-assigned identity) or a resource
   of its own. The principal ID could be the Deployment's ID or a new
   ID. Either way, the ID is known when the write is answered ("Fit
   with the after-GA plan", 2).
6. **Assignments at Project or Application scope** cover Secrets that
   are created later. The plan must say how a new Secret reaches the
   provider's policy, and how long that takes.
