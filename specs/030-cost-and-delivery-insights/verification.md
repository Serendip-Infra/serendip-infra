# Spec 030 verification

Times are local (UTC+05:30) unless they end in `Z`. The L480's own
clock is UTC.

## T009: the holder labels (RP-D spike)

Checked on the **L480** (OpenChoreo 1.3.1, K3s v1.36.4) on
2026-12-05 07:50Z, read-only, instead of kind: Docker Desktop wasn't
running, and the L480 runs the same platform version with six real
Deployments in two Projects.

- **Pods → Deployment:** every data-plane pod of a Component carries
  `openchoreo.dev/component=cmp-<hash(component ID)>` and
  `openchoreo.dev/environment=env-<hash(environment ID)>`. These are the
  object names Serendip derives from its own IDs (`componentName`,
  `environmentObjectName`), so the sampler indexes Deployments by
  (component, owning Environment) and needs no platform UIDs. The pods
  also carry `…/project`, `…/component-uid`, `…/environment-uid` and
  `…/project-uid`, which aren't used.
- **Claims → owner:** no Component on the L480 has a claim. Every claim
  (7) is in a platform namespace (`openchoreo-observability-plane`,
  `serendip-identity`, `serendip-system`), labelled by Helm, so they're
  `platform`. A claim in a data-plane namespace is attributed by the same
  two labels; one without them is `unattributed`. This path is covered
  by the unit tests only, until a Component can declare a volume.
- **Serendip `Volume`s (spec 007)** have no link to a Deployment, and
  their claims (`vol-<ID>`) live in `serendip-system`, so they're
  `platform` by the namespace rule. The plan's "a Volume that names its
  claim wins" has nothing to win with until a Volume can belong to a
  Deployment.
- **The claim's node:** local-path volumes pin one host through
  `nodeAffinity` (`kubernetes.io/hostname In [host]`); all 7 resolved to
  the L480's node UID. Failing that, the claim's
  `volume.kubernetes.io/selected-node` annotation is used; otherwise the
  claim has no node.
- **Non-allocatable is 0 on K3s's defaults:** the L480's allocatable
  equals its capacity (8 CPUs, 8 082 001 920 bytes), because K3s sets no
  kube-reserved or system-reserved. Every byte the OS uses therefore
  shows inside allocatable (idle, or held by nothing). Noted for T025 and
  the docs.

### The sampler against the L480

A throwaway probe (built for linux, run on the node, then deleted)
opened the store read-only, listed the Deployments and ran
`Sampler.Sample` with the platform namespaces `kube-system`,
`serendip-system`, `serendip-identity`, `openchoreo-control-plane`,
`openchoreo-data-plane`, `openchoreo-observability-plane`,
`openchoreo-build-plane`, `cert-manager` and `kgateway-system`.
(The builds package's namespace is really `openchoreo-workflow-plane`;
it isn't installed on the L480, so the wrong name changed nothing.)

- All **6 Deployments** (`nginx-dev`, `orders-api`, `cart-api`,
  `catalog-api`, `web`, `payments-api`) came back as holders, each with
  its one pod's 100m CPU and 256 MiB.
- **platform:** 1 515m CPU and 2 691 694 592 bytes.
- **unattributed:** none.
- **Claims:** 7, all `platform`, all on the node, 10.9 GiB in all.

That list covers the L480's packages only; kind showed it must also
include each installed package's namespaces (below). `cilium-secrets`
holds no pods, so it doesn't matter.

### The sampler against kind (`serendip-t018`)

Run the same way on 2026-12-05 once Docker Desktop was up: read-only,
against the dev store (`t023.db`) and the kind cluster (Kubernetes
v1.34.0, one node, 4 CPUs).

- **All 10 Deployments in the store** came back as holders, each with its
  pod's 100m CPU and 256 MiB (one `web` pod was `Pending`, and still
  counts, as for the scheduler).
- **The L480's namespace list wasn't enough here.** The builds package
  (`openchoreo-workflow-plane`, `serendip-builds`,
  `workflows-serendip-builds`) and the AI package (`serendip-llm`) are
  installed on kind, not on the L480. With the L480's list, their pods
  (210m, 736 MiB) and two 10 GiB claims (the registry and the models)
  came back **unattributed**. With those four namespaces added, every
  claim is attributed (platform) and platform is 2 375m and 3 443 MiB.
  **T010 must include each package's own namespaces**, because
  ProviderInstances don't record them (plan decision 7 said "read from
  the ProviderInstances"). T010 lists every package's, installed or not
  (`costPlatformNamespaces`; plan decision 7 amended, RP-153).
- **5 pods stay unattributed (500m, 1 280 MiB), correctly.** Their
  Components are gone from the store, but the platform still runs them
  (left over from spec 014's tests, in `t014-dev` and `t014-prod`). The
  sampler counts "any other pod" as unattributed, as the spec says,
  rather than guessing. That they still run is a separate question
  (a clean-up that didn't happen), not T009's.
- **Non-allocatable is 0 on kind too:** allocatable equals capacity.
