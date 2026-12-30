# Application Platform

This document describes the Application Platform capability
(`capability-model.md:46`) as it exists today:
- spec 010's OpenChoreo deployment foundation;
- spec 011's real capability on top of it (`Application`/`Component`
  resources, `ApplicationPlatformProvider`, two reconcilers);
- spec 012's external exposure through the Gateway capability
  (`gateway.md`);
- spec 020's environments, Deployments, promotion, the runtime view,
  configuration from schemas, declared dependencies and the platform view
  ("Environments and Deployments (spec 020)" below; ADR 0019).
- spec 022's builds from source, as the optional `build` package
  ("Builds (spec 022)" below; ADR 0020).
- spec 027's templates, which make an Application's Components (and
  Deployments) in one request. They're Serendip's own kinds and reach
  this capability only as the Components they make: `templates.md`.
- spec 032's volumes, mounted into an app's pods ("Volumes (spec 032)"
  below). The storage itself and its backups are in `storage.md`.

ADR 0005 is the authoritative record for *why* OpenChoreo;
ADR 0010 for *why the foundation shells out to `helm`* (a per-capability
exception to ADR 0002/0009's direct-object-construction precedent).

Code: `providers/application/openchoreo/` (provider side),
`core/reconcile/application.go` (interface + reconcilers),
`core/resource/app.go` (resource kinds), `cmd/serendipd` `wireKubernetes`
and `setup.go` (wiring and background setup). Pinned versions: `providers/application/openchoreo/VERSIONS.md`.

## The capability (spec 011)

### Object chain

Everything OpenChoreo-side lives in one org namespace,
`openchoreo-control-plane`.

Since spec 020 (ADR 0019):

| Serendip | OpenChoreo | Created by |
|---|---|---|
| `Project` (its `pipeline`) | `DeploymentPipeline` `pl-<h>` | Serendip provider |
| `Environment` | `Environment` on `DataPlane/default` | Serendip provider (on first deploy) |
| `Application` | `Project`, plus a `ProjectReleaseBinding` per Environment it runs in | Serendip provider |
| `Component` | `Component` (`autoDeploy: false`, `componentType: deployment/serendip-service`) + `Workload` + a `ComponentRelease` per spec | Serendip provider |
| `Deployment` | `ReleaseBinding` `<component>-<environment>` with the overrides | Serendip provider |
| (none) | `RenderedRelease`; Deployment, Service, env ConfigMap, HTTPRoute, NetworkPolicy | OpenChoreo, into the (project, environment) data-plane namespace |

Before spec 020, an Application was bound to one `development`
Environment and each Component auto-deployed there.

Mapping is 1:1 Application to Project. Each (Project, Environment) pair gets
its own data-plane "cell" namespace, made by the Application's
`ProjectReleaseBinding` for that Environment (OpenChoreo names it like
`dp-openchoreo-co-shop-12d7-production-0-<hash>`, cutting the Project's part to
13 characters and the Environment's to 12). Applications are isolated from each
other and from their other Environments, and deleting an Application is
deleting one Project. Serendip's own
`Organization`/`Team`/`Project` kinds are not mapped to anything yet.

Provider calls (`Provider`, `provider.go`) only use
`providers/kubernetes.Client`: a server-side apply of each object under field
manager `serendip` (spec 014; `provider-model.md`), never helm. The API
server does the diff, so a no-drift reconcile stores nothing on either side,
and a field Serendip stops setting is removed.
`EnsureComponent` first GETs the Component: its owner is immutable, so if
it differs from the requested Application it returns `Unsupported` before
any apply. It then applies the Component CR, then the Workload. "Did I just
change the Workload?" is read from `metadata.generation` before and after the
apply; a change returns `Progressing` ("rolling out updated workload").
A port becomes a `TCP` endpoint, unless it sets `expose: true` (below).
Workload env is OpenChoreo's
`[{key,value}]` list, sorted by key; OpenChoreo delivers it via the type's
env-config ConfigMap and `envFrom`.

### Corrected upstream facts

Spec 010's earlier version of this doc listed an `Organization` CRD. That
was wrong. OpenChoreo 1.3.1 has **no Organization CRD**: a namespace labeled
`openchoreo.dev/control-plane=true` is the org boundary. Serendip reuses
`openchoreo-control-plane` as that namespace because `DataPlane/default`
already lives there and an Environment resolves its `dataPlaneRef` by name in
its own namespace. Cost: workload *definitions* (not the workloads, which run
in cell namespaces) share a namespace with the control plane's Deployments;
accepted at edge-1, revisit with multi-tenancy.

The control-plane chart seeds none of the Environment, DeploymentPipeline,
ClusterProjectType or ClusterComponentType objects; Serendip creates its own.

### Platform defaults

`EnsurePlatformDefaults` runs at platform setup and then on every foundations
re-ensure pass (`reconciliation.md`; default every 5m), so a default deleted
or edited by hand is restored. Each is server-side applied, except the
namespace label:

- Label on the org namespace (merge-patched only if missing; Helm created the
  namespace, Serendip owns one label).
- `ClusterProjectType/serendip-default`: its template creates the cell
  namespace. Copied from v1.3.1 `samples/getting-started/all.yaml`.
- `ClusterComponentType/serendip-service` (`workloadType: deployment`): a
  trimmed copy of the sample's `service` type that renders a Deployment, a
  ClusterIP Service, an env ConfigMap consumed via `envFrom`, and (spec 012)
  an `httproute-external` for each endpoint that is `HTTP` with `external`
  visibility. The route is the sample's, minus its CORS filter (outside the
  standard-channel Gateway API). Dropped: the sample's visibility validations,
  ExternalSecrets (external-secrets isn't installed; spec 026 delivers
  secrets through a Secret Serendip writes, below), file-mount config, command/args, and the workflow/trait
  allow-lists (nothing uses them). Kept: the "at least one endpoint"
  validation, which is why port-less Components are unsupported (below).
  **Update path:** the type is applied like every other default, so a
  Serendip release that changes it (spec 012 added the route) reaches existing
  clusters on the next setup or re-ensure pass, and a key removed from the
  desired spec is removed from the live type. Existing releases snapshot the
  type, so running Components are untouched until their next Workload change.
- `Environment/development` pointing at `DataPlane/default`.
- `DeploymentPipeline/serendip`, single environment. A pipeline with an empty
  `targetEnvironmentRefs` was confirmed accepted on a real cluster
  (`Available=True`).

The cluster-scoped types are `serendip-` prefixed so they cannot collide with
an operator who also applied OpenChoreo's own getting-started sample.

### Names

Projects, Components and Environments are named after their Serendip resource:
its name, cut to fit, and a code no other has (`web-12d7`; spec 035 item 51,
plan decision 23). The name is given once, before the first write that uses it,
and stored (`platform_name`, `sqlite.PlatformNames`): a delete only has the ID,
and renaming the resource must not make a second object. It's never freed.

What existed before that has no stored name and keeps the one derived from its
ID: `app-<h>` (Project), `cmp-<h>` (Component, Workload) and `env-<h>`, with
`<h>` the first 10 hex chars of `sha256(ID)`. Pipelines are `pl-<h>` always. Code
asks `objectNames` (`names.go`) for a name, never the derived functions directly.
`serendip.dev/id` and `serendip.dev/name` labels are for `kubectl` debugging
only; nothing reads them back.

### Ready conditions

Each kind has one `Ready` Condition with provider-neutral reasons (no product
vocabulary in `core/`; upstream detail goes in `Message`):

| Reason | Set by | Meaning |
|---|---|---|
| `Deployed` | provider | Upstream `Ready=True` (a Deployment's binding: the workload runs; an Application's Project) |
| `Released` | provider | A Component's current spec is a release, ready to deploy (spec 020; it runs nowhere by itself) |
| `Progressing` | provider | Created, not ready yet |
| `DeployFailed` | provider | Upstream reports a failure that won't converge on its own |
| `Unsupported` | provider | Valid spec this provider can't run (no ports; moving a Component to another Application) |
| `InvalidSpec` | reconciler | Empty image, bad/duplicate port name, port outside 1-65535, no or multiple Application owner refs |
| `WaitingForApplication` | reconciler | Owning Application missing or not `Ready=True`; provider not called |
| `WaitingForComponent` | reconciler, provider | A Deployment's Component is missing or not Ready (provider not called), or a Component it calls isn't running in the same Environment, so the platform holds the release (the message names it) |
| `EnsureFailed` | reconciler | Provider returned an error (API call failed) |
| `ProviderNotReady` | reconciler | The platform's background setup has not finished (spec 014); provider not called, resource re-checked early |

Upstream mapping (`mapReady`): since spec 020 a **Deployment** reads its
`ReleaseBinding`'s `Ready` condition and an Application its OpenChoreo
`Project`'s. A Component no longer reads a binding: it's
`Released` once its current spec's `ComponentRelease` exists. `Ready=True`
is `Deployed`. A reason in `failureReasons`
(`ResourceApplyFailed`, `RenderingFailed`, `ResourcesDegraded`,
`NamespaceDegraded`, `EnvironmentNotFound`, `DataPlaneNotFound`,
`DataPlaneNotConfigured`, `ProjectNotFound`, `ComponentNotFound`,
`InvalidReleaseConfiguration`, `ReleaseOwnershipConflict`,
`ReleaseUpdateFailed`, `JobFailed`) is `DeployFailed`. One exception: a
`ResourceApplyFailed` that says only that the cluster couldn't be reached is
`Progressing` for its first 20 minutes, and Serendip sets the annotation
`serendip.dev/apply-again` on the RenderedRelease, OpenChoreo's own object, so
that it's applied now (RP-269). Anything else not-ready,
including `ResourcesProgressing`/`ResourcesNotReady`, is `Progressing`
(`WaitingForComponent` when its connections are what's pending). A `Ready`
condition whose `observedGeneration` is older than the object's
`metadata.generation` is `Progressing`. Since spec 020 that one rule is
enough for a Deployment: Serendip writes the `releaseName` into its binding
itself, so a new release always changes the binding's generation.

Before spec 020, with auto-deploy, a Component read the binding OpenChoreo
had made, and three honesty rules kept an update from looking `Deployed`
before it was:

- A `Ready` condition whose `observedGeneration` is older than the object's
  `metadata.generation` is `Progressing`, because it describes a stale spec.
- Right after an apply changes the Workload's generation, `EnsureComponent`
  returns `Progressing` without reading the ReleaseBinding.
- The ReleaseBinding's `Ready` is only trusted once the `ComponentRelease` it
  points at (`spec.releaseName`) has a `spec.workload` snapshot equal to the
  desired workload. Otherwise the result is `Progressing`.

The third rule is what actually closes the gap: the second rule alone wasn't
enough on a real cluster. The reconciler's own status write publishes an event
that re-runs the reconcile within milliseconds of the apply. OpenChoreo takes
about 80 ms to cut a new release and retarget the binding, so the re-run saw
the old release still `Ready` and briefly reported `Deployed`. Each Component
reconcile therefore makes one extra GET, for the bound ComponentRelease.

Reconcilers write only when `{Status, Reason}` changes, so an unchanged
Component produces no `Update`, audit row, or `ResourceVersion` bump.
`Message` is compared too, but only for reasons Serendip words from its own
state (`WaitingForComponent`, `WaitingForApplication`, `InvalidSpec`,
`Unsupported`): their text is deterministic, and a new one is news (spec 020
T016). Upstream-worded text churns, so it alone is never written.

Convergence is not left to the 30s resync (spec 014). A Component that is
`Progressing`, `WaitingForApplication`, `ProviderNotReady`, or Ready with
`Reachable=Pending` (and an Application that is `Progressing` or
`ProviderNotReady`) makes its reconciler return `RequeueAfter`, after the
status write, and the engine re-checks it on its own 2s-doubling backoff.
Settled and terminal reasons ride the normal resync. See `reconciliation.md`.

Both reconcilers' not-found branches call `Delete*` with an ID-only resource.
Delete issues a DELETE on the Project/Component (404 is success) and returns;
OpenChoreo's finalizers do the teardown asynchronously.

### External exposure (spec 012)

`ComponentPort.Expose` (default false) maps to a Workload endpoint
`{type: HTTP, visibility: [external]}`; other ports stay `TCP` as before.
`openchoreo.DataPlane.Ensure` (in `dataplane.go`; `EnsureDataPlane` before
spec 034) applies `DataPlane/default` including
`spec.gateway.ingress.external`, the `GatewayEndpoint` that `cmd/serendipd`
hands over from the Gateway capability. Since spec 020 this check runs per
Deployment, in `Deploy`, and publishes `DeploymentStatus.Endpoints`
(`gateway.md`, "Reachability since spec 020"). When a port is exposed and the
binding is Ready it finds the rendered HTTPRoutes (by `openchoreo.dev/component` and
`endpoint-visibility=external` labels, in the cell namespace from
`ProjectReleaseBinding.status.namespace`), checks each route's parent status
for the shared Gateway, and reads the URL OpenChoreo reports. Reasons, URL
publication rules, the NetworkPolicy/proxy-label finding and the
`externalURLs` finding are in `gateway.md`; OpenChoreo 1.3.1 reports
`ReleaseBinding.status.endpoints[].externalURLs.http {scheme,host,port,path}`
rather than `invokeURL`, so the provider assembles the URL from those parts.
Since spec 035 T040 it then applies the app's own address, a second route
beside OpenChoreo's, and reports that one (`gateway.md`, "Exposure and
addressing"). It isn't in the component type, because a release keeps its
type's copy and running apps would never get it.
A Deployment of a Component with nothing exposed makes no extra API calls
and has no endpoints.

**Ports** (spec 035 T041). `ComponentPort.Port` 0, on one port of a Component built
from source, is the port the built image exposes (`ComponentStatus.imagePort`, from
the Build), else 8080; providers always get the number. Once a rollout is confirmed,
the provider sends one `GET /` per open port to an instance through the API server.
If the connection is refused for 30 s, the Deployment gets the condition `Answering`,
`False`, `NothingListening`. The condition is absent otherwise, and `Ready` doesn't
change.

### Gateway API CRDs prerequisite (real-cluster finding)

OpenChoreo's RenderedRelease controller lists Gateway and HTTPRoute objects in
the data plane on every reconcile, and fails every reconcile with "not found"
when those CRDs are missing, **even with `gateway.enabled=false` on both
charts**. Result: no release ever reported status and nothing became Ready.

`EnsureGatewayAPICRDs` is a one-line delegate to
`providers/internal/gatewayapi.EnsureCRDs`, shared with the kgateway provider.
It runs as part of the gateway's setup (the kgateway `Deployer`) and the
gateway foundations re-ensure, both of which come before the platform's.
Spec 011 pinned v1.3.0 and never touched existing CRDs; that is **superseded**:
the pin is now **v1.6.1** (forced by kgateway 2.4.x, ADR 0011) with
**upgrade-only** semantics. Older CRDs are upgraded in place by bundle-version
annotation, equal or newer are left alone, and upstream's `safe-upgrades`
admission policy is installed too. Details in `gateway.md`.

**Known limitation:** a fresh install (or an upgrade) needs network access to
github.com; air-gapped installs need the manifest embedded or mirrored later.

### Observed rollout semantics

During an image update the old Pod keeps serving until the new one has stayed up
for 10 seconds (`minReadySeconds`). Without that, a version that crashes as it
starts counted as ready in the instant it ran, and one of its restarts stopped the
working version (spec 035 T039, seen after 20 minutes). An app with a volume is the
exception: its old Pod stops first (`Recreate`), so nothing serves meanwhile.
**Upgrade:** the type is part of a release, so on the first pass each Deployment that
follows the latest gets a new release, with a new version number and the same code.
The setting is outside the pod's template, so that restarts no pod by itself (one released
before tracing does restart, for its trace variables). A pinned Deployment stays without it until it's
moved to a newer release. What still gets through is RP-366. Since spec 020 the update
makes a new release (the Component is `Released` within a second), and each
Deployment that runs the latest moves onto it: it reads `Progressing` until its
binding is `Ready` on the new release, then `Deployed`. A Deployment pinned to
a release stays where it is. (Spec 011's run, under auto-deploy, held
`Progressing` about 29 s, one resync; since spec 014 status is re-checked
early, so it trails the platform by seconds.)

## Environments and Deployments (spec 020)

ADR 0019 records the decisions; this is how they're built. Code:
`core/resource/deployment.go`, `core/reconcile/deployment.go` and
`platform.go`, `api/deployment_handler.go`, `runtime_handler.go`,
`topology_handler.go`, and the provider's `deployments.go`, `runtime.go`,
`schema.go` and `platform.go`.

**In the console** (bug #401): Projects (`/projects`) lists them and
creates one, and a Project's page adds Environments. An Environment can be
promoted from an existing one, which adds that step to the Project's
pipeline (a second write; if it fails the Environment stays and the page
says so). Before, only the CLI and API could, and a first Application made
in the console had no Project to deploy through.

### Deploying, promoting, rolling back

- **A `Deployment`** (owned by its Environment, `depends-on` its Component)
  is reconciled by `DeploymentReconciler`, which calls
  `DeploymentProvider.Deploy`. That one call makes a first deploy, a
  promotion and a rollback:
  - it makes sure the Environment exists on the platform;
  - applies the Application's `ProjectReleaseBinding` for it (the
    data-plane namespace);
  - applies the `ReleaseBinding` with `releaseName` and the overrides:
    `componentTypeEnvironmentConfigs` (configuration),
    `traitEnvironmentConfigs` (traits) and `workloadOverrides` (variables,
    delivered through the type's env ConfigMap and `envFrom`).
- **Releases:** `EnsureComponent` creates a `ComponentRelease`
  `<component>-<content hash>` for each spec, so a Component is `Released`
  in under a second. An empty `release` on a Deployment runs the latest.
- **Status:** the running `release`, `history` (newest first, at most 10:
  what may be rolled back to) and `endpoints` (when exposed and serving).
- **The pipeline** (`resource.AdmitRelease`, checked by the API on every
  write and promotion):
  - **Without a pipeline,** anything goes: each Environment stands alone.
  - **At the first Environment,** any release, including "the latest"
    (an empty `release`).
  - **Elsewhere,** "the latest" is refused (name the release to promote),
    and a release must run now in an Environment that promotes there, or
    be one this Environment ran before (a rollback).
  - **A deleted Environment** leaves the order (`Pipeline.Without`): what
    promoted to it now promotes to what it promoted to. Deleting the first
    is refused while several come right after it
    (`sqlite.EnvironmentDeleteGuard`), so nobody's production becomes the
    first by a guess. The clean-up does it, and the Project reconciler too.
  - **Keeping the release a Deployment already has** is always allowed,
    so editing overrides further along doesn't depend on what earlier
    Environments run now.
- **`POST /v1/deployments/{id}/promote {to}`** runs the source's release in
  the target, creating or updating its Deployment. The target keeps its
  own overrides.
- **Rollback** is a `PUT` naming a release from `history`.
- **Undeploy** is the delete, through an Approval. The clean-up removes
  the binding, and the Application's binding to the Environment with its
  last Deployment there.
- **Configuration is checked against the platform's schemas** before it's
  stored, failing closed. The checker is `core/jsonschema`, a small stdlib
  validator covering `type`, `properties`, `enum`, `minimum`/`maximum`,
  `required` and `$defs`/`$ref`.
  - Unchanged configuration isn't re-checked (RP-032).
  - The check runs outside the handler's lock, bounded to 10 s.
- **Migration 0008** moved existing Applications up to their Project and
  gave each Component a Deployment in its old Environment. A Ready
  Deployment removes the Component's pre-020 `<component>-development`
  binding.

### Dependencies and topology

- **`ComponentSpec.dependencies`** (`component`, `port`, `env`) become the
  Workload's `dependencies.endpoints[]`, with the address in `env`
  (`project` visibility).
  - **Within one Application only:** calls across Applications would open
    endpoints namespace-wide.
- **The platform holds a release until every call resolves**
  (`ConnectionsResolved`), so deploy the called Components first.
  - **The Deployment says so:** `WaitingForComponent`, naming the called
    Components without a Deployment there. Found on a real cluster in
    spec 020 T015.
- **`GET /v1/components/{id}/dependencies`** answers `{calls, calledBy}`,
  and **`GET /v1/applications/{id}/topology`** `{components,
  dependencies}`: declared, not observed traffic.

### The runtime view

Read live through `serendipd`'s own Kubernetes client (ADR 0019):

- **Objects:** `RenderedRelease.status.resources` (kind, name, health),
  then each running Pod.
- **Events:** a raw read, since `kubernetes.Object` drops an Event's
  top-level fields.
- **Logs:** pod logs per instance (at most 10).
  - **Recent lines:** the newest 5000 across instances, oldest first,
    within 4 MiB. Capped at 5 reads per caller and 20 in all.
  - **`?follow=true`** streams NDJSON and ends with `{"end": reason}`
    (`idle` after 5 minutes, `maxDuration` after 10, `ended`, or `error`).
    Capped at 3 per caller and 20 in all (RP-031). The console reconnects
    after `maxDuration` (RP-034).
- **Permissions:** reading runtime state is
  `serendip/components/runtime/read`; logs are their own action,
  `serendip/components/logs/read` (the Log Reader role).

### The platform view and packages

- **`GET /v1/platform`:** where workloads run (`DataPlane` readiness), and
  the component types and traits installed, with their schemas. Read-only.
- **Packages** are `ProviderInstance`s naming an optional capability's
  package (`build`, `observability`, `tracing`, the local model,
  `secretfiles`; `GET /v1/packages`).
  - **Settings and users** (spec 036): a package may take settings
    (`PUT /v1/packages/{name}`; only `secretfiles` does) and name what
    uses it (`users`), and its removal then waits for them.
  - **Platform-wide:** writes are decided at `/`, and no owner is allowed.
  - **Readiness** is in `GET /v1/readiness`.
  - **Removal** goes through an Approval.
  - **Both packages have installers:** builds since spec 022 ("Builds
    (spec 022)" below), observability since spec 023 ("Observability
    (spec 023)" below).
  - **Package readiness reasons** in `GET /v1/readiness`
    (`core/reconcile/providerinstance.go`):
    `NotInstalled`, `Installing`, `Ready`, `InstallFailed`,
    `InvalidSpec`, `Unavailable`, `Duplicate`, and `Removing` (spec 023 T013), set from
    the moment a removal starts so nothing queries a package being torn
    down.

### Verification (spec 020)

- **In process:** `api/spec020_acceptance_test.go` (criteria 1–7, 10 and
  11, on a fake platform).
- **On a real cluster:** `specs/020-openchoreo-console-features/verification.md`
  (`serendip-t018`, OpenChoreo 1.3.1).
  - Promotion across three Environments, with production's own variable
    and replicas checked inside the containers, and rollback.
  - Live log following in the console, and a schema-form change reaching
    the workload.
  - Claude Code promoting through `serendip mcp`, with its undeploy
    waiting for a person.
- **Footprint:** `profiles/edge-1/bench/results/2026-10-23-spec020-simulated-t470/`.
  No regression against a same-day baseline. The first deploy into a new
  Environment served in 70 s on the simulated T470 and in 18–24 s on
  `serendip-t018` (RP-035).

## Builds (spec 022)

The optional `build` capability, installed as a package (the
`openchoreo-workflow-plane` catalogue entry). It builds a Component's
image from a Git repository, and the Component's releases use it. ADR
0020 records why it's built this way. Code: `core/resource/build.go`,
`core/reconcile/build.go`, `componentbuild.go` and `packagejob.go`,
`api/build_handler.go`, `cmd/serendipd/packages.go`, and
`providers/build/openchoreo/` (pinned versions in its `VERSIONS.md`).

### What the package installs

In order, through a background package job (`packagejob.go`), since Helm
outlives a 10 s reconcile (RP-045):

1. **The workflow-plane chart `1.3.1`** (ADR 0010's Helm path), with
   Argo Workflows, in `openchoreo-workflow-plane`. It uses the chart's
   minimal Argo CRDs (`argo-workflows.crds.full=false`,
   `crds.keep=true`). The full ones held kube-apiserver ~550 MiB higher
   (RP-046), and either set outlives removal (RP-039).
2. **The CA trust copy and `ClusterWorkflowPlane/default`,** hand-built
   like `DataPlane`.
3. **A registry:** `registry:2.8.3`, a hand-built Deployment, Service
   and PVC in `serendip-builds`, with `hostNetwork` on port 5000. Builds
   push over its Service; workloads pull `localhost:5000/...`, so it's
   single-node. It's unauthenticated on the node's network (RP-041).
4. **Serendip's own `serendip-dockerfile` `ClusterWorkflow`:** check out,
   `podman build` (privileged, without user namespaces: RP-038), push,
   and output the image and commit. There's no `generate-workload` step
   and no ExternalSecret; Serendip reads the image from the run.

- **A cheap resync:** the installer fingerprints the Helm arguments and
  every hand-built object, and the reconciler keeps it in
  `status.applied`. When it matches, a resync makes about 5 GETs instead
  of a Helm run; a missing object is repaired at once.
- **Measured cost, stated before install** (`requirements.go`, from spec
  022 T013): idle 453 MiB and 19 mcores, peak 1129 MiB and 1787 mcores
  while a build runs, measured as the node's use beyond the platform.
  `provider-model.md` has the rule.
- **Removal** shows the catalogue's removal sentence first, and goes
  through an Approval. Uninstall removes the `ClusterWorkflow`, the runs,
  their Argo Workflows (then the run namespace's pods and PVCs), the
  plane, `cluster-agent-tls`, the chart, and the registry with its PVC.
  Every step is idempotent. Build records stay; their logs read
  "expired". The empty namespaces and the Argo CRDs remain.

### Builds and the image a Component runs

- **A Component has exactly one of `image` or `source`**
  (`repository`, `branch` = `main`, `path` = `.`, `dockerfile` =
  `Dockerfile`, `credentialSecret`, `autoBuild`; or `homePage` in place of
  `dockerfile`: a plain website, whose files are served as they are). Switching is allowed
  both ways. The values reach a build script, so
  `ValidateComponentSource` holds them to a shell-inert grammar.
- **A `Build`** is owned by its Component. Spec: `commit` (empty for the
  branch's head) and `cancel`. Status: phase (`Queued`, `Running`,
  `Succeeded`, `Failed`, `Cancelled`), commit, image, times, steps, and
  the source as it was when the build was first seen.
- **`BuildReconciler`** runs one build at a time per Component. It reads
  the credential through the Secrets capability and copies it into a
  plain Secret for that run only (`<run>-git` in
  `workflows-serendip-builds`), deleted once the run ends (RP-050).
  - **Runs** are standalone `WorkflowRun`s in `serendip-builds`, named
    `build-<16 hex of sha256(ID)>`, kept 1 h after they finish
    (`ttlAfterCompletion`). After that a Build's logs read "expired".
  - **Images** go to `serendip/cmp-<hash>`.
  - **Cancel** sets `spec.cancel`; the reconciler deletes the run, which
    stops it, and keeps its Argo Workflow so the logs up to the cancel
    stay readable.
- **The image** (`ComponentReconciler`, recorded in `status.image`) is
  the newest successful build of the current source. The Component and
  Deployment reconcilers hand the provider a spec with that image, so the
  application provider is unchanged and each successful build is a new
  release.
  - **No successful build yet:** `WaitingForBuild`.
  - **The current source not built yet,** after a source change: the
    Component keeps running the newest successful build of an earlier
    source, and the `Built` condition says so (RP-048).
  - **A failed build changes nothing that's running.**
- **The first build is automatic,** on create or a source change, as
  `system:auto-build`.
- **Auto-build** polls the branch's head every 5 minutes over Git's smart
  HTTP (`providers/internal/gitremote`, HTTPS only), not webhooks. The
  `AutoBuild` condition says why it can't see new commits:
  `SSHUnsupported`, `NeedsCredential`, `RepositoryNotFound`,
  `NoSuchBranch`, `CredentialUnreadable` or `Unreachable`. The read runs
  on the reconcile loop (RP-043), and reaches any HTTPS address a
  Component names (RP-051).
- **Without the package,** `source` is refused with 422, naming it. The
  provider is reached through a lazy `build` handle that's set while the
  package reports Ready.

### Routes

| Route | Action |
|---|---|
| `POST /v1/components/{id}/builds` (`commit`) | `serendip/builds/write` |
| `GET /v1/components/{id}/builds`, `GET /v1/builds/{id}` | `serendip/builds/read` |
| `POST /v1/builds/{id}/cancel` | `serendip/builds/write` |
| `GET /v1/builds/{id}/events` | `serendip/builds/read` |
| `GET /v1/builds/{id}/logs[?follow=true]` | `serendip/components/logs/read` |

- **There are no generic CRUD routes** and no `DELETE`: builds go with
  their Component. `authorization.md` has the credential rule.
- **Logs** share the Deployment logs' caps and NDJSON follow. A build not
  started yet answers 409; an expired run, 410 "logs expired", and one
  that never ran, 410 too; the
  capability not ready, 503 with its readiness.
- **Every route is a CLI command and an MCP tool** (`builds_*`; follow is
  CLI-only). The console has a Builds page on an app, the source fields in
  its Settings › Configuration, and the package's cost on the Packages page.

### Verification (spec 022)

- **In process:** `api/spec022_acceptance_test.go` (criteria 1, 3, 4,
  6–8, 10 and 11).
- **Footprint:** `profiles/edge-1/bench/results/2026-11-06-spec022-simulated-t470/`.
  Without the package, no regression against spec 020's run. Builds of a
  small repository took 2m16s–3m30s at the 2-CPU quota.
- **On a real cluster:** `specs/022-builds/verification.md`
  (`serendip-t018`). Install from the console, public and private builds
  (the credential found in no response, log or audit row), a failure, a
  cancel, auto-build on a pushed commit, a Reader's 403 on logs, Claude
  Code through `serendip mcp` with its removal waiting for a person, and
  a removal that ended clean.
- **Not done** (plan.md): buildpacks, webhooks, external registries,
  registry garbage collection, multi-node pulls, a remote workflow plane,
  signing and scanning, and pruning old Builds. A builds-hardening
  follow-up holds digest deploys and registry auth (RP-041), a build
  NetworkPolicy (RP-049), step limits (RP-052) and user namespaces
  (RP-038).

## Observability (spec 023)

The optional `observability` capability, installed as a package (the
`openchoreo-observability-plane` catalogue entry): stored logs searchable
past a pod's life, CPU and memory history per Deployment, and finished
builds' logs after their pods are gone. ADR 0021 records the backend
choice. Code: `core/reconcile/observability.go` (the interface, no
product names), `api/observability_handler.go`, `cmd/serendipd/lazy.go`
(`lazyObservability`) and `packages.go`, and
`providers/observability/openchoreo/` (pinned versions in its
`VERSIONS.md`).

### What the package installs

In `openchoreo-observability-plane`, through a background package job:

1. **The observability-plane chart `1.3.1`** with `security.enabled=false`
   and `gateway.enabled=false`. Its own `observability-plane-ingress`
   policy admits only pods in the namespace; the installer's checks
   require it.
2. **The logs module `observability-logs-openobserve` 0.8.0:**
   OpenObserve (5 Gi volume, 3-day retention, telemetry off), its logs
   adapter, and Fluent Bit as a DaemonSet.
   - **Fluent Bit runs off the host network** (T014, RP-064) on
     Serendip's copy of the chart's config (`fluent-bit/`,
     `fluentbit.go`), with pod metadata from the API server (RP-065).
     So the namespace's policy covers its `:2020` too.
   - **The admin credentials** are generated once and live only in the
     `openobserve-admin-credentials` Secret, never in Serendip's store,
     API or logs.
   - **`ZO_SSRF_ALLOW_LOOPBACK=true`,** or the chart's in-cluster
     webhook is refused and the install never finishes (RP-062).
3. **Plain Prometheus** (`prometheus-community/prometheus` 29.47.2,
   embedded `prometheus-values.yaml`; 3 Gi, 3 days or 2 GB), then the
   metrics module `observability-metrics-prometheus` 0.9.3 for its
   adapter only. No Prometheus Operator, so no CRDs (ADR 0021, RP-056).
4. **The CA trust copy and `ObservabilityPlane/default`,** hand-built.
   The `DataPlane` isn't edited: an omitted ref resolves to `default`.

- **The query path:** `serendipd` queries the logs and metrics adapters
  (not the Observer, whose API needs a token) through the API server's
  Service proxy with its own credentials. Every query carries the
  target's OpenChoreo UIDs (project, component, environment; or the
  workflow run), and lines that aren't the target's are dropped. The
  adapters have no authentication of their own (RP-054); the scope is
  resolved from the live objects, so a re-created object hides its
  predecessor's logs (RP-059).
- **A cheap resync:** the fingerprint covers the charts and their
  values, the CR and Fluent Bit's config. While it matches, a few GETs
  check the pods, the DaemonSet, the CR and the policy, and repair drift.
- **Measured cost** (`requirements.go`): idle 960 MiB / 120 mcores,
  peak 1960 MiB / 670 mcores over an hour under load, with tracing on (the
  L480, 2026-11-29; the simulated T470 read 608 and 967, RP-089), disk about 496 MiB a day, kept 3 days,
  budget 8192 MiB (RP-063). `GET /v1/packages` adds `usage`, the
  volumes' current use from the kubelet (RP-061).
- **Removal** shows the catalogue's sentence ("All stored logs and
  metrics history are deleted. …"), goes through an Approval, and reads
  `Removing` at once. Uninstall deletes the CR, the four releases in
  reverse, then the namespace (volumes, Secrets, Fluent Bit's config).
  Since spec 024 it needs `cascade=true`, for the built-in alert rule.
  Left behind: the plane chart's `observabilityalertrules` CRD (RP-066)
  and Fluent Bit's read-position file on the node (RP-060). The data
  plane and running Components are untouched, and builds keeps working.

### Routes

| Route | Action |
|---|---|
| `GET /v1/deployments/{id}/logs/search?q=&from=&to=&limit=&before=` | `serendip/components/logs/read` (Deployment) |
| `GET /v1/applications/{id}/logs/search?environment=&...` | `serendip/applications/read`, then logs read per Deployment |
| `GET /v1/deployments/{id}/metrics?from=&to=[&summary=true]` | `serendip/observability/read` (Deployment) |
| `GET /v1/builds/{id}/logs` | unchanged; an expired run's logs come from the store (`"stored": true`) |

- **Scoping happens before the query.** An Application's search reads
  only the Deployments whose logs the caller may read and reports the
  rest as `omitted: n`, unnamed; none allowed is 403. At most 20 targets
  (more is 422), one adapter query each, merged newest first.
- **Paging** is a time cursor (`before`): the oldest line's time and how
  many lines at that time were returned (RP-058). Lines are capped at
  500 a page and cut at 16 KiB.
- **Metrics** are CPU (millicores) and memory (MiB) from cAdvisor, with
  request and limit; HTTP metrics are "not available" (they'd need
  request metrics, not installed). Ranges run from 15 minutes to the
  retention period, at most 300 points a series; `summary=true` adds
  min, average, max and latest per series and keeps 60 points. The MCP
  tool always sends it.
- **Caps:** 3 queries at once per caller and 20 in all, 20 s each.
  **Not ready** is 503 with `Retry-After`, saying not installed,
  installing, removing or not ready. Reads aren't audited.
- **Every route is a CLI command** (`serendip logs search`,
  `logs search-application`, `metrics`) and an MCP tool. The console
  has Metrics and Logs pages on an app, a log search per Environment on an
  app group, and the disk line on the Packages page
  (`ui/src/screens/Platform.tsx`).

### Verification (spec 023)

- **In process:** `api/spec023_acceptance_test.go` (criteria 3, 5–8 and
  11), `cmd/serendip/observability_test.go`, and the provider's tests.
- **Footprint:** `profiles/edge-1/bench/results/2026-11-14-spec023-simulated-t470/`.
  No regression without the package against spec 022.
- **On a real cluster:** `specs/023-observability/verification.md`
  (`serendip-t018`): install from the console, stored-log search, an
  Application search with `omitted`, metrics charts, an expired build's
  stored logs, a Reader's 403 on logs, the adapters timing out from a
  workload pod, Claude Code through `serendip mcp`, and a clean removal.
- **Not done** (spec OUT): traces and HTTP metrics (now spec 025,
  `networking.md`: while the `tracing` package exists, a Component's next
  new release gets `OTEL_EXPORTER_OTLP_ENDPOINT` and `OTEL_SERVICE_NAME`
  unless it sets them itself, `providers/application/openchoreo/tracing.go`),
  alerts (now spec 024, below), a remote observability plane, and Serendip-side
  authentication to the adapters.

## Alerts (spec 024)

Alert rules on Components and Applications, evaluated by `serendipd`
against this package (ADR 0022). The model, conditions, channels and
bodies are in `operations.md` "Alerts"; this section is what touches the
platform.

- **Nothing new is installed.** OpenChoreo's `ObservabilityAlertRule`,
  its notification channel CRs, the `observability-alert-rule` trait and
  the Observer's alert store aren't used, and no `observabilityalertrules`
  objects are made (RP-066 unchanged). No Prometheus Operator or
  Alertmanager.
- **Queries** (`providers/observability/openchoreo/conditions.go`), each
  scoped by the Component's, Environment's and Project's UIDs:
  - `metric`: the metrics adapter, as the charts read it;
  - `logMatch`: one logs-adapter search with `limit = 1`, reading
    `total`;
  - `restarts`: one instant PromQL query to Prometheus through the
    Service proxy (`prometheus.go`), a fixed template over
    kube-state-metrics' `kube_pod_container_status_restarts_total` (now
    in `prometheus-values.yaml`'s `metricAllowlist`) joined to
    `kube_pod_labels`;
  - `packageDisk`: the package's `usage`, no data when older than
    5 minutes.
- **The built-in rule.** The catalogue declares the package's rules
  (`reconcile.Package.AlertRules`); after Ready, the reconciler creates
  `observability-disk` (warning at 85% of the budget) owned by the
  `ProviderInstance`. **Removing the package now needs `cascade=true`**
  (the console sends it), and the Approval's blast radius lists the
  rule and its Alerts.
- **While the package isn't Ready,** rules read `active: false,
  PackageNotReady`. On removal, open Alerts resolve with
  `packageRemoved`, and that resolution is delivered.
- **The cluster's own ranges** (nodes' pod CIDRs and addresses, the
  ServiceCIDRs) reach the sender every 5 minutes, so no channel can
  point inside the cluster (RP-076).
- **Measured** (T011, `profiles/edge-1/bench/results/2026-11-15-spec024-simulated-t470/`):
  200 one-minute rules cost `serendipd` +4.2 mcores and +5.5 MiB, and
  the node +149 to +234 mcores, mostly OpenObserve (RP-080). Query
  latency plateaued over 2.5 h (p95 0.8–1.2 s). With no rules, idle
  memory is within 1 MiB of spec 023.
- **Verification:** `specs/024-alerts/verification.md` (live on
  `serendip-t018`: Telegram, Gmail, outside and LAN webhooks, n8n, the
  heartbeat to healthchecks.io, and the in-cluster refusals).
- **Not done:** trace-based conditions (spec 025), composite conditions,
  person-written queries, and reading replies from Telegram.

## Secret variables (spec 026)

A Component or a Deployment sets environment variables from Secrets
(ADR 0024). Code: `core/resource/secretenv.go`,
`core/reconcile/secretenv.go`, `api/secretenv_check.go` and the
provider's `secretenv.go`.

- **The shape:** `spec.secretEnv` on a Component and
  `spec.overrides.secretEnv` on a Deployment, each a list of `{env,
  secret, key}`: the variable, a Secret's ID and a key of its value. An
  override replaces a Component entry of the same `env`. At most 64 per
  list. A string value is used as is; a number, bool, list or object is
  JSON-encoded.
- **Refused up front:** a duplicate variable, or one that's also a plain
  or dependency variable in either layer (400 or, for a Component edit
  that clashes with a Deployment, 409). So `envFrom` ordering never
  decides a value. Platform-injected trace variables aren't checked
  (RP-102).
- **Naming a Secret** needs `serendip/secrets/value/read` at it (403,
  audited), and the Secret must be in the Component's Project or above
  it (422). See `authorization.md`. Each named Secret is a `depends-on`
  edge, so deleting a Secret in use is 409 naming its users.
- **Not part of a release:** references are read from the current
  Component and Deployment, so a rollback keeps today's references
  (RP-097). Promotion copies no overrides.
- **Delivery** (`DeploymentReconciler`):
  - It merges the two lists and computes a **version**: 16 hex
    characters of sha256 over each entry's variable, Secret ID, key and
    the Secret's `lastSyncedAt`. Metadata only.
  - It reads values only when that version differs from the one the
    platform holds (`status.secretEnvVersion`, and the Secret's
    annotation).
  - The provider applies `<component>-secret-env`, a plain Secret in the
    Deployment's data-plane namespace (from
    `ProjectReleaseBinding.status.namespace`), then sets
    `serendipSecretEnv {name, version}` in the ReleaseBinding's
    `componentTypeEnvironmentConfigs`, in the same binding apply as the
    release. Secret first, so new pods never start against an older one.
  - The type adds `envFrom: secretRef` when `name` isn't empty, and the
    pod annotation `serendip.dev/secret-env-version`, so a new version
    rolls the pods.
  - **The property is reserved:** it's stripped from the schemas the
    provider reports, so the configuration check refuses it in a user's
    `config`, and `Deploy` overwrites it.
- **Rotation:** a value write enqueues every Deployment that uses the
  Secret (directly, or through its Component), and a Component's
  `secretEnv` change enqueues its Deployments. The resync covers
  anything missed. Each user rolls (RP-098).
- **The `SecretEnvDelivered` condition,** present only while the merged
  list isn't empty. A Deployment is Ready only when it's True or absent.

  | Status | Reason | When |
  |---|---|---|
  | True | `Delivered` | the Secret and version are in place |
  | False | `SecretHasNoValue` | a named Secret has never been written |
  | False | `SecretKeyNotFound` | the key isn't in the value. `value` also means the only part of a value that has one |
  | False | `SecretNotFound` | the Secret is gone |
  | False | `SecretEnvTooLarge` | names and values over 64 KiB |
  | False | `NeedsNewRelease` | the running release's type predates secret variables |
  | False | `Unsupported` | the application platform can't deliver secret variables |
  | Unknown | `ProviderNotReady` | Secrets or the platform isn't ready (a sealed OpenBao too) |
  | Unknown | `SecretReadFailed` | the Secrets capability answered a read with an error; retried |
  | Unknown | `SecretEnvPending` | the data-plane namespace isn't there yet |

  Messages name the variable, Secret and key, never a value. While it's
  False, the release change that needs it isn't applied. With
  `ProviderNotReady` or `SecretReadFailed`, nothing in the cluster
  changes. In both cases running pods keep what they had.
  `SecretEnvPending` is different: the deploy goes ahead, so the
  namespace gets made and the version named, and the next pass writes
  the Secret (the new pods wait for it).
- **Clean-up:** `Undeploy`, an emptied list, and a Component delete
  (in every Environment it's bound to) delete the Secret; not-found is
  done. Deleting the namespace removes it too. A Component's Deployments
  go with it on a cascade (bug #402, RP-095 closed).
- **Upgrade:** the type changed, and it's part of the release hash, so
  every Deployment following the latest rolled once. A pinned one
  reports `NeedsNewRelease` if it gains secret variables. A downgrade
  drops the variables from running pods (RP-099).
- **Cost:** two cluster GETs per Deployment with secret variables per
  pass (RP-101). `serendipd`'s idle memory was unchanged on the same
  host (T010: −0.1 and +1.0 MiB), and no pods were added.
- **Where the value rests:** a plain cluster Secret (RP-096), encrypted
  at rest on agent K3s installs (`secrets.md`, "Encryption at rest in
  the cluster"). A secret file (spec 036, below) keeps the value out of
  the cluster store; a person moves a variable to a file by hand.
- **Verification:** `specs/026-secrets-into-components/verification.md`
  (live on `serendip-t018`; criterion 8 also on a `rancher/k3s`
  container with the agent's flags).

## Workload identity and secret files (spec 036)

A Deployment can have its own identity (`identity.md` section 3, ADR
0030), and a Component or Deployment can mount Secret keys as files.
Code: `core/resource/deployment.go`, `secretfiles.go`;
`core/reconcile/deploymentidentity.go`, `secretfiles.go`;
`api/deployment_handler.go`, `secretfiles_check.go`; the provider's
`identity.go` and `rollout.go`; and `providers/secrets/openbao/csi.go`
and `files.go`.

### The identity

- **The shape:** `spec.identity {type: "SystemAssigned" | "None"}` on a
  Deployment; absent is `None`. `status.identity {principalId,
  platformIdentity, accessVersion}`.
  - **`principalId`** is a new UUIDv7, made by the handler on the write
    that turns the identity on, so it's in that write's answer. Turning
    it off keeps the ID until the clean-up is done; turning it on again
    before then is 409 (RP-201). Each turn-on makes a new ID.
  - **`platformIdentity`** is `<namespace>/<ServiceAccount>`.
  - **`accessVersion`** is a hash of the grants and the binding.
- **On each pass** (`DeploymentReconciler.UseIdentity`), once the
  Component, Application and Environment are read and before anything
  can make the pass wait, so a removed assignment reaches the secrets
  store even while a release waits:
  1. the Secrets provider's `SignIn`, for the CA and the sign-in facts;
  2. the platform's `EnsureIdentity`: the ServiceAccount
     `<component>-identity` (no API-server token mounted) and the
     ConfigMap `serendip-secrets-ca` in the data-plane namespace;
  3. the grants (`authorization.md`, "Workload identities");
  4. the Secrets provider's `EnsureWorkloadAccess` (`secrets.md`);
  5. Deploy, with the pod identity in `DeployExtras`.
- **The pod side.** The component type's reserved `environmentConfigs`
  property `serendipIdentity {serviceAccount, audience, caConfigMap,
  labels, env, files}` is set in the ReleaseBinding. When
  `serviceAccount` is set, the pod gets:
  - `serviceAccountName` and its deprecated twin `serviceAccount`;
  - the label `serendip.dev/identity: "true"`, merged under the selector
    labels so it can't unmatch the pods;
  - a projected token, audience `serendip-secrets`, 1 h, at
    `/var/run/secrets/serendip/identity/token`;
  - the CA at `/var/run/secrets/serendip/ca/ca.crt`;
  - these variables:

    | Variable | Value |
    |---|---|
    | `SERENDIP_IDENTITY_TOKEN_FILE` | the token's path |
    | `SERENDIP_SECRETS_ADDR` | `https://openbao.serendip-system.svc:8200` |
    | `SERENDIP_SECRETS_CACERT` | the CA file |
    | `SERENDIP_SECRETS_AUTH_PATH` | `auth/kubernetes/login` |
    | `SERENDIP_SECRETS_ROLE` | the Deployment's OpenBao role, `serendip-wl-<principalId>` |
    | `BAO_ADDR`, `BAO_CACERT` | the same address and CA file, so OpenBao's and Vault's standard clients work unchanged |

  The variables and labels come from the Secrets provider as values, so
  the type names no secrets product. The property is reserved like
  `serendipSecretEnv`: stripped from the reported schemas and
  overwritten by Deploy.
- **Unset, the type renders today's pod byte for byte**
  (`TestComponentType_IdentityUnsetRendersTodaysPod`, against a golden
  copy). Both ServiceAccount fields are set together and omitted
  together, so turning an identity off clears both and an upgrade rolls
  nothing (RP-212).
- **The `IdentityReady` condition,** present while the identity is on.
  A Deployment is Ready only when it's True.

  | Status | Reason | When |
  |---|---|---|
  | True | `Ready` | the identity works; the message says how many Secrets it reaches, and how many read-write |
  | Unknown | `Pending` | the data-plane namespace isn't there yet: the pods deploy without the identity, and the next pass gives it |
  | False | `NeedsNewRelease` | the running release's type predates identities |
  | Unknown | `ProviderNotReady` | the Secrets provider or the platform isn't ready |
  | False | `Unsupported` | a provider can't give identities |
  | False | `Failed` | a step failed; the message names the step only, and the error goes to the log |

  While it isn't `Ready` (other than `Pending`), the Deployment isn't
  deployed: the pods and the status stay as they were (RP-211).
- **Turning it off** (`type: None`): the reconciler removes the OpenBao
  role and policy and every role assignment to the principal on each
  pass until that works, then the ServiceAccount, but only on a pass
  whose Deploy ran, so pods never run on a deleted ServiceAccount. Then
  it clears `status.identity`. The pods roll once.
- **Deleting the Deployment** (or its Component, Application or Project)
  does the same in `UndeployCleanup`. The principal reaches it through
  the delete's Approval (`ApprovalRef.principalId`). `Undeploy` deletes
  the identity's objects by the Deployment's ID label in any namespace,
  after the binding goes, and sweeps each CA ConfigMap whose namespace
  has no identity left (RP-213).

### Secret files

- **The shape:** `spec.secretFiles {mountPath, files[{name, secret,
  key}]}` on a Component, and `spec.overrides.secretFiles` on a
  Deployment, which replaces or adds files by `name`. Promotion copies
  no overrides (spec 020).
  - `mountPath` is absolute, defaults to `/etc/serendip/secrets`, and
    can't be, or be under, `/var/run/secrets`, `/run/secrets`, `/proc`,
    `/sys` or `/dev`.
  - A `name` is a file name (`[A-Za-z0-9._-]`, no `..`), at most 32
    files.
- **Naming a Secret** needs no Secrets role from the person, unlike a
  secret variable: the Deployment's own identity reads it, so its role
  assignment decides. The Secret must exist and be in the Component's
  Project or above it (422, `secretFilesChecker`, on Components and
  Deployments, so templates get it too). Each named Secret is a
  `depends-on` edge, so the Secret delete guard (409) covers it.
- **Delivery needs the `secretfiles` package** (below). Serendip applies
  one SecretProviderClass, `<component>-secret-files`, in the
  data-plane namespace, from the Secrets provider's opaque
  `MountSource`, never with `syncSecret`. `serendipIdentity.files` puts a
  read-only CSI volume (`secrets-store.csi.k8s.io`) at `mountPath`. The
  value never enters the cluster's store, Serendip's store, the audit
  log or the platform's objects (spec 036 criterion 5, searched).
- **The source goes to the platform only on a pass whose Deploy runs,**
  so held pods keep what they mount. It's removed only after a Deploy
  ran without it.
- **The `SecretFilesDelivered` condition,** present while the merged
  list isn't empty. A Deployment is Ready only when it's True. Causes
  are checked in this order (`core/reconcile/secretfiles.go`):

  | Status | Reason | When |
  |---|---|---|
  | False | `IdentityOff` | the identity isn't on: the pods roll without the files (RP-220) |
  | Unknown or False | `IdentityNotReady` | the identity is on but wasn't given to the pods; the status is `IdentityReady`'s, and the message names its reason (`NeedsNewRelease` included). `ProviderNotReady` and `Unsupported` keep their own reason |
  | False | `Unsupported` | the platform can't mount secret files (and, further down, the Secrets capability can't serve them) |
  | False | `PackageNotInstalled` | the `secretfiles` package isn't installed |
  | Unknown | `ProviderNotReady` | the package, the Secrets capability or the platform isn't ready |
  | False | `NotAuthorized` | the workload has no grant on a named Secret; the message names it. A missing Secret is skipped here |
  | False | `NotFound` | a named Secret is gone |
  | False | `SecretHasNoValue` | a named Secret has never been written |
  | False | `KeyNotFound` | the key isn't in the value |
  | Unknown | `SecretReadFailed` | the Secrets capability answered a read with an error; retried |
  | False | `Failed` | the source can't be made; retried |
  | Unknown | `Pending` | Deploy hasn't run with the files yet |
  | False | `NeedsNewRelease` | the running release's type predates identities |
  | False | `MountFailed` | the newest ReplicaSet's still-creating pod has a `FailedMount` event on the files' volume; only the event's reason is kept (RP-221). It outranks the platform's `DeployFailed` |
  | True | `Delivered` | the source is made and checked; Ready shows the roll |

  Messages name the file, Secret and key, never a value. The key checks
  read values in memory only when the references or a named Secret's
  `lastSyncedAt` change. Every reason but `IdentityOff` and a first
  deploy's `Pending` holds the pods as they are, as spec 026 does.
- **Refresh, not a roll.** A new value reaches the file in place, with no
  restart, by the CSI driver's rotation: within the poll interval (2 m
  by default) plus the kubelet's republish (about 90 s), since the driver
  reads again only on a republish once the interval has passed. Live:
  121 s and 177 s at 2 m and 54 s at 1 m on kind, 36 s at 1 m on the
  L480.
  `status.secretFiles.valueChangedAt` is the newest `lastSyncedAt` of
  the named Secrets, and the condition's message gives the bound. With
  refresh off, the file keeps its value until the pod restarts. A
  changed reference reaches running pods by refresh too (RP-222).

### The `secretfiles` package

- **What it installs** (`openbao.FilesInstaller`), by Helm in
  `serendip-secretfiles`:
  - the Secrets Store CSI driver, chart 1.6.2: `syncSecret` off,
    `tokenRequests` for the `serendip-secrets` audience, rotation from
    the settings;
  - OpenBao's chart 0.30.8 with only its CSI provider on
    (`openbao-csi-provider` 2.0.3), no agent sidecar, the providers
    directory matched to the driver's, and the CA ConfigMap mounted at
    `/serendip/ca`.
  - The provider chart's cluster-wide token grant is deleted on every
    pass: the driver passes each pod's own token (RP-219). Helm reads no
    repository list of the host's (`helm.RepoChart`).
- **Settings** (`ProviderInstanceSpec.Settings`, `PUT
  /v1/packages/secretfiles`): `rotation {enabled, pollInterval}`, on at
  2 m by default; the interval is 60 s to 1 h. A change reapplies the
  driver's chart, which restarts its DaemonSet but no workload pod, and
  mounts keep working. AKS analogue: `--enable-secret-rotation` and
  `--rotation-poll-interval`, but AKS ships rotation off.
- **Users:** `GET /v1/packages` and `GET /v1/packages/secretfiles` list
  the Deployments with secret files (`users`). Removal is 409, naming
  them, while any exist, checked inside the delete's own transaction
  (`SetDeleteGuard`, RP-218). The removal also waits until no pod still
  mounts a secret-files volume, naming up to five. The driver's two CRDs
  stay after removal (Helm never deletes CRDs).
- **Cost, measured on the L480:** 35 MiB and 5 millicores idle, 40 MiB
  and 10 millicores in use (its pods plus their shims), shown before
  install (RP-215). Without the package, spec 036 adds no pods.

### Upgrade

- The component type changed, so each Component gets a new release on
  its next pass, but nothing without an identity rolls: the new type
  renders the same pod. On `serendip-t018` 9 bindings moved and no
  Deployment's generation changed; the L480's upgrade rolled only
  OpenBao (T014).
- Spec 026's secret variables are untouched.
- A Deployment pinned to an older release reads `NeedsNewRelease` if it
  turns an identity on or names files.

### Verification

`specs/036-workload-identity/verification.md`: live on `serendip-t018`
(kind) and on the L480 (K3s 1.36 with Cilium).

## Volumes (spec 032)

How a Component's `volumes` reach its pods. `storage.md`, "Volumes for apps",
has what a volume is, what keeps its data and what deletes it. Code:
`core/reconcile/deploymentvolumes.go`, `deploymentstop.go`; the provider's
`volumes.go` and `stop.go`; `api/volumes.go`.

### Declaring them

- **The shape:** `spec.volumes [{name, mountPath, sizeBytes, storage}]` on a
  Component, and `spec.overrides.volumes [{name, sizeBytes, storage}]` on a
  Deployment, which may only name a declared volume.
- **`mountPath`** is absolute. It can't be a system directory, nor overlap
  another volume's or the secret files'.
- **Not part of a release,** like secret files: a change reaches every
  Deployment of the Component, and promotion copies no overrides.
- **Refused:** `config.replicas` above 1 (422), and a size or storage other
  than the one an existing Volume has (422).

### Mounting

- **Order:** the Deployment's reconciler makes each missing Volume and
  attaches it (`status.attachedTo`) before it tells the platform, so none can
  be deleted from under a pod.
- **The platform gets** `serendipVolumes [{name, claimName, mountPath}]` in the
  `ReleaseBinding`'s environment configuration. The claims are in the app's
  data-plane namespace. A replicated volume also sets `serendipVolumeGroup`,
  so an app that isn't root can write to it (RP-259).
- **With no volume nothing changes:** the component type renders the same pod
  as before, byte for byte, so the upgrade rolled no Deployment (kind and the
  L480).
- **Stop before start:** with a volume the workload's strategy is `Recreate`.
  Kubernetes refuses that change through the platform's own apply on a running
  app, so the provider patches the live workload first, and back to
  `RollingUpdate` once its last volume is gone (plan decision 5).
- **Undeploy** keeps the data-plane namespace while it holds any claim, since
  deleting the namespace would delete the data. The last Volume's clean-up
  removes it (RP-239).

### The `VolumesReady` condition

Present while the Component declares a volume, or one is being detached. A
reason that holds the Deployment leaves its running pods as they are.

| Status | Reason | When |
|---|---|---|
| True | `Mounted` | the app runs with every volume |
| False | `VolumesPending` | the storage isn't made yet, another Deployment still uses it, or the app is starting |
| False | `Detaching` | a removed volume is still in a running pod |
| False | `NeedsNewRelease` | the release's component type predates volumes: deploy a newer one |
| False | `DataMissing` | the storage is gone from the cluster |
| False | `RestoreFailed` | a restore into a new volume failed, so the app isn't started on an empty one |
| False | `Unsupported`, `ProviderNotReady` | the storage or the platform can't do it, or isn't ready |

### Stopping an app for a backup

A `stop` backup scales the workload to zero and the Deployment's reconciler
starts it again. The platform reports a stopped app as ready, so Serendip
looks at the pods itself, and `Ready` says `StoppedForBackup`, then
`StartingAfterBackup`. Changes to the Deployment wait meanwhile. `storage.md`,
"Backing up an app's volume", has the steps.

### Verification

`specs/032-storage/tasks.md`, T006 and T009 (kind) and T018 (the L480: files
survived a pod restart, a new release and a reboot).

## Protection of the platform's objects (spec 035 T027)

`providers/application/openchoreo/protection.go` (`reconcile.PlatformProtector`)
and `core/reconcile/protection.go`. The cluster's API server itself refuses a
change to the platform's objects that isn't Serendip's, so it holds while
Serendip is stopped.

- **The setting** is one row (`platform_protection`): `enforce` (a new install) or
  `report` (an install from before the setting, until an Owner changes it).
- **In the cluster** it's two ValidatingAdmissionPolicies, each with a binding of its
  name: `serendip-platform-objects` (the platform's API group with its
  subresources, and the NetworkPolicy that closes its API) and
  `serendip-platform-containers` (deleting its Namespaces, apps' Namespaces and its CRDs).
  `enforce` binds them with `Deny`, `report` with `Warn`; both add `Audit`.
- **Who passes:** `serendip:control-plane`, the platform's own controllers, and
  Kubernetes' clean-up. A package or platform version with a new writer needs a
  line there: run spec 035's `testdata/t024-life.py` with `report` first.
- **The reconciler** reads all four objects on every pass (30 s) and corrects what
  differs, fields that somebody added included. It applies nothing until the cluster
  says Serendip goes by its own name; under another one it only lifts a refusal,
  when the setting is `report`.
- **Status:** `inCluster` is what the cluster holds; `Protected` is True only while it
  refuses; `Identity` says whose name Serendip goes by. A change of `inCluster` is an
  Activity entry, so protection that was removed and put back leaves two.
- **Its own API** (`apiclosed.go`): `PlatformAPIClosed` is True while NetworkPolicies let no other
  pod reach it. The API's pods are found by what they run, not by the label the policy goes by, so
  a relabelled pod, a missing policy, or another one that lets traffic in all turn it False. Whether the
  network plugin enforces policies, and a plugin's own kinds of policy, it can't see.
- **Direct changes** (`directchanges.go`, `GET /v1/platform/protection/changes`): the objects' `managedFields`,
  read when asked, less Serendip's own tools and the platform's (`platformTools`). They
  name a tool, by the name it gave itself, and not a person (RP-357). A platform version with a new
  tool needs a line there: `testdata/t028-live.py`'s `none` finds it.
- **After a restore** the setting is kept and its status is unknown until the resume.
- **In the console:** Settings › Protection (`ui/src/screens/Protection.tsx`). Break-glass and the way back are in
  `operations.md`; why it's built this way is ADR 0035.
- **Not covered:** the Kubernetes objects the platform makes for apps, which it puts back
  itself; and a cluster administrator, who can remove the bindings or act as Serendip.

## Terminals in running apps (spec 035)

`core/terminal` keeps the sessions; `providers/application/openchoreo/terminal.go` is the cluster side
(`terminal.Opener`) and `sqlite.Terminals` the record. `api/terminal_handler.go` has the routes.
- **May it be opened?** The person's permission, then the Environment's `terminals`, then an instance that runs.
  The same check runs again every 30 seconds. One that can't be answered twice in a row ends the session.
- **Limits:** 2 per person, 10 for the server, 10 minutes without typing (output doesn't count), 60 minutes in all.
  A session nobody reads within 30 seconds ends, and so does one whose reader goes away. One that ended by itself
  before its reader came (an image without a shell) can still be asked why for 30 seconds
  (10 such at most).
- **Where:** only in the Deployment's own pods, found by the platform's labels: another pod can't be named. The
  container is the workload's (`main`) unless another is asked for.
- **Ending it:** a closed connection leaves the shell running, so each shell has `SERENDIP_TERMINAL=<session>` in its
  environment, and after every end a second command ends whatever carries it. Limits: RP-358.
- **The record** is two Activity entries on the Deployment, start and end, both the person's. `terminal_sessions`
  (migration 0026) holds only open ones: what's left there at a start is ended then, as "Serendip stopped".
- **What's typed and shown** is in memory only, at most 1 MiB waiting; past that the container's output waits.
- **The routes,** all under `/v1/deployments/{id}/terminals`, all needing the terminal permission:

  | Route | Does |
  |---|---|
  | `GET` | the instances and containers one can be opened in, or why not |
  | `POST` | opens one: `{"instance", "container", "cols", "rows"}`, all optional; answers its `id` |
  | `GET …/{sid}/output` | NDJSON: `{"output": base64}` lines, then `{"end": reason, "message"}`. Without that last line, the connection broke |
  | `POST …/{sid}/input` | `{"seq", "data": base64}`. `seq` counts from 1: overtaking requests are typed in order, one sent twice is typed once. With `"answer": true` the screen answered a program by itself, and it doesn't count as typing |
  | `POST …/{sid}/size` | `{"seq", "cols", "rows"}`: the highest `seq` wins. It isn't typing |
  | `POST …/{sid}/close` | ends it |

- **Still signed in?** A console session is asked without renewing its idle time, and what an open terminal sends by
  itself (its size, answers, reading the output) doesn't renew it either: only what's typed does. A token counts until it expires, and the
  newest one a request brought is what's asked: the CLI sends its size every 20 seconds, so a renewed token arrives in
  time. After `serendip logout` elsewhere the CLI ends its own terminal at the next of these; a token that was only
  revoked still counts until it expires, as everywhere in the API.
- **The console's page** (`ui/src/screens/app/Terminal.tsx`; `lib/shell.ts` has the requests, `lib/shellScreen.ts` the
  screen) says what is recorded and what stays before it opens one, and asks for nothing when the person's roles don't
  allow it. Leaving the page ends the terminal. ADR 0036 has the reasons for all of this.
- **A stop** ends the open ones first (20 seconds at most), since the server waits for their streams.

## Deployment foundation (spec 010)

### Deployment model

Three Helm releases installed in order by `Deployer.Ensure` via the real
`helm` CLI (ADR 0010), each with `--wait` and `--create-namespace`:

1. **cert-manager** (`oci://quay.io/jetstack/charts/cert-manager`, `1.21.2`,
   `--set crds.enabled=true`). A real prerequisite: neither OpenChoreo chart
   bundles a cert-manager controller, only objects that assume one.
2. **OpenChoreo control plane** (`oci://ghcr.io/openchoreo/helm-charts/
   openchoreo-control-plane`, `1.3.1`, ns `openchoreo-control-plane`).
3. **OpenChoreo data plane** (`.../openchoreo-data-plane`, `1.3.1`, ns
   `openchoreo-data-plane`).

Control and data plane are co-located on one cluster (an officially supported
topology). Readiness is Helm's own `--wait`; `helm upgrade --install` is
idempotent so there is no separate GET-then-install. `NewDeployer` fails fast
if `helm` is not on `$PATH`. The Deployments verified ready are
`cluster-gateway`, `controller-manager`, `event-forwarder`, `openchoreo-api`
and the data plane's `cluster-agent-dataplane` (bare names, no release prefix).

### Disabled-by-default feature set

Each disabled flag turns off a dependency deferred rather than removed:

- `security.enabled=false` (control plane). The default hard-fails validation
  on the placeholder issuer `http://thunder.openchoreo.invalid`. Thunder is
  not a prerequisite; real auth is a future Identity spec.
- `backstage.enabled=false` (control plane). Needs credentials and real
  hostnames; the developer-portal UI is deferred (no consumer).
- `gateway.enabled=false` (both charts) plus `gateway.tls.enabled=false` (data
  plane). The data-plane chart's hostname check is gated on `gateway.tls.enabled`
  alone, found on a real cluster. The charts' own gateway stays off because
  Serendip creates the shared Gateway itself (`gateway.md`). (OpenChoreo's
  internal `clusterGateway` is separate and always on.)

### `DataPlane` CR and CA-trust bootstrapping

`openchoreo.DataPlane.Ensure` (`EnsureDataPlane` before spec 034, which added
the https block through `EnsureAppsHTTPS`) applies `DataPlane/default` in `openchoreo-control-plane`
as one object: `spec.clusterAgent.clientCA.secretKeyRef` pointing at
`cluster-agent-tls` / `ca.crt` in `openchoreo-data-plane`, plus the gateway
wiring (spec 012). It is built directly with `providers/kubernetes.Client`
rather than by shelling out to OpenChoreo's `add-default-dataplane.sh`. (Until
spec 014 this was two calls, a create and a gateway merge patch.)

The control-plane chart promises a "CA extractor hook job" to populate the
data plane's trust ConfigMap; no such job exists (the only Job is the unrelated
authz bootstrap), and the ConfigMap it ships holds a permanent placeholder. The
real CA sits in a `cluster-gateway-ca` Secret the chart never reads.
`Deployer.ensureDataPlaneTrustsControlPlane`, run between the two chart
installs, copies it from that Secret into the data plane's
`cluster-gateway-ca` ConfigMap (applied on every setup, so a rotated CA is
carried over). Confirmed: the agent logged "connected to
control plane" and `DataPlane.status.agentConnection` showed
`connected: true, connectedAgents: 1`.

### `CheckReady`

A second confirmation after Helm's `--wait`: GETs each expected Deployment and
requires `readyReplicas >= 1`, retrying 3 times 2s apart (a `go-reviewer`
finding: its error propagates to `os.Exit(1)`, so one informer-cache blip must
not kill the daemon).

### Startup wiring

`wireKubernetes` (skipped entirely when `SERENDIP_KUBECONFIG` is unset)
registers the Application and Component reconcilers with the engine at
startup, against a lazy `ApplicationPlatformProvider` handle that returns
`ErrProviderNotReady` until setup finishes (spec 014; `reconciliation.md`).
The platform's setup step runs in the background once the gateway's has
succeeded, with the gateway's `GatewayEndpoint`: `Deployer.Ensure`, then
`DataPlane.Ensure` and `EnsurePlatformDefaults`, then `CheckReady`. On
success it registers `openchoreo.NewProvider(client, gateway)` under
`"application-platform"` and hands it to the lazy handle; on failure it is
retried (5s doubling to 2m) and reported by `GET /v1/readiness`. The
DataPlane and the defaults are re-ensured afterwards on the foundations
interval.

## Not done / deferred

- **Port-less (worker) Components.** The `serendip-service` type requires an
  endpoint, and `componentType` is immutable upstream, so supporting both would
  need delete-and-recreate. Reported as `Unsupported`.
- **Non-external visibility** (`internal`/`namespace`), TLS, custom domains:
  see `gateway.md`. Only `external` HTTP exposure exists.
- ~~Retrying a failed DELETE after the Serendip record is gone~~: fixed after
  spec 012. The reconcile engine now remembers refs whose `Reconcile`
  failed and retries them on every resync until they succeed, so a teardown
  that fails while the cluster is unreachable completes once it's back.
  Verified on a real cluster with the node stopped during the delete.
- **Mapping Serendip Organization/Project onto OpenChoreo namespaces**
  (multi-tenancy; one fixed org namespace today).
- ~~Secret injection into Components~~: spec 026, "Secret variables"
  (above).
- ~~Workload identity and secret files~~: spec 036 (above). Not done:
  user-assigned identities, federated credentials, and moving variables
  to files automatically.
- ~~Volumes~~: spec 032 (above). Not done: more than one replica with a
  volume, and volumes shared between Components.
- ~~Multi-environment promotion~~: spec 020 (below).
- **A rollout restart** of a Deployment (deferred in spec 020 T006; the
  console shows it "not available yet").
- **Remote data planes** (ADR 0019: they'd need a gateway-backed provider).
- ~~Live reconciliation of platform defaults~~ and ~~status lag of up to
  ~30s~~: fixed in spec 014 (foundations re-ensure loop; early re-checks
  while converging). See `reconciliation.md`.
- **Watching upstream objects** instead of re-checking them: status still
  trails OpenChoreo by up to one early re-check step (about 2s at the
  observed rollout times). Out of scope for edge-1 (spec 014).
- ~~Build Plane~~: spec 022, as the optional builds package (above).
- **Observability Plane, Thunder** (ADR 0005 and prior scope).
  kgateway is deployed by the Gateway capability (`gateway.md`), not here.

## Real-cluster verification (spec 011, kind, Kubernetes 1.34.0)

Before spec 020: a Component deployed itself (auto-deploy) and "Deployed"/"Serving" were its own. Since spec 020 those belong to a Deployment; see "Verification (spec 020)".

- Application `Ready` about 30s after create; Component `Progressing` then
  `Deployed` in about 30s.
- Real nginx Pod 1/1 Running, env var delivered, HTTP served.
- Idempotency held across 2 resyncs: Component `ResourceVersion`, audit rows
  and Workload generation unchanged.
- Image update patched the Workload once and rolled out.
- Component delete removed the Pod, Service, ConfigMap and all OpenChoreo
  objects in about 7s; Application cascade delete removed the Project and
  cell namespace in about 20s.
- Footprint: see `profiles/edge-1/bench/002-edge1-footprint.md` (spec 013,
  simulated T470, two runs). OpenChoreo measured about 55–58 MiB for the
  control plane and about 7 MiB for the data plane, and the whole edge-1
  stack about 1.3 GiB. This is still **not** ADR 0005's reference-hardware
  gate.

## Real-cluster verification (spec 014, kind, Kubernetes 1.34.0)

Before spec 020: a Component deployed itself (auto-deploy) and "Deployed"/"Serving" were its own. Since spec 020 those belong to a Deployment; see "Verification (spec 020)".

- The spec 011/012 flow (deploy, expose, curl 200, image update, un-expose,
  re-expose, delete, cascade) passed after the server-side apply conversion;
  un-exposing left no `visibility` field on the Workload.
- Component create to `Deployed`/`Serving` with a cached image: 14.2s in 4 of
  4 runs, against OpenChoreo's own ReleaseBinding `Ready` at 11-13s (was a
  flat 30s in spec 013).
- Idle over 75s: generation and `serendip` apply time unchanged on all 20
  owned objects, no Component write, no audit rows.
- A force-deleted `Environment` was recreated in 12s by the foundations loop
  (`SERENDIP_REENSURE_INTERVAL=30s`). A plain delete never completes:
  OpenChoreo blocks it while the DeploymentPipeline references it.
- A label applied under manager `serendip` was removed on the next re-ensure;
  a label set by another manager survived.

## Open questions

- ADR 0005's T470 footprint benchmark gate is still unmet (above).
- CNCF Sandbox governance / WSO2 commit concentration: standing watch item
  per ADR 0005.
- Air-gapped Gateway API CRD source (embed vs mirror).
