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

- All **6 Deployments** (`nginx-dev`, `orders-api`, `cart-api`,
  `catalog-api`, `web`, `payments-api`) came back as holders, each with
  its one pod's 100m CPU and 256 MiB.
- **platform:** 1 515m CPU and 2 691 694 592 bytes.
- **unattributed:** none.
- **Claims:** 7, all `platform`, all on the node, 10.9 GiB in all.

The namespace list above is what T010's wiring needs to hand the
sampler. `cilium-secrets` holds no pods, so it doesn't matter here.
