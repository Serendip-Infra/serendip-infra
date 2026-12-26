# ADR 0011: kgateway as the default Gateway provider

Status: Accepted; amended 2026-12-12 (spec 037: K3s's bundled Traefik
disabled, see "Amendment" below)
Date: 2026-10-11

## Context

`capability-model.md` lists Gateway/ingress as a required capability with
kgateway as its default, but no ADR ever examined that choice. Spec 012
makes it real: Components deployed through the Application Platform
(spec 011) must be reachable from outside the cluster.

Constraints:

- OpenChoreo (ADR 0005) renders HTTPRoutes itself, from Workload endpoint
  visibility. It targets a Gateway API `Gateway` named in
  `DataPlane.spec.gateway`, and its charts and sample component types
  assume the `kgateway` GatewayClass. Whatever we pick must be a
  conformant Gateway API implementation.
- edge-1 runs on a T470-class laptop (constitution rule 4). Every new
  always-on component counts.
- K3s (ADR 0001, pinned v1.36.4) ships Traefik plus ServiceLB, which hold
  node ports 80/443 (spec 005 deliberately left them enabled).
- Spec 011 installs Gateway API **v1.3.0** standard-channel CRDs as an
  OpenChoreo prerequisite.

Facts below come from an oss-researcher pass on 2026-10-11 (kgateway
docs, versions matrix, release notes, CNCF page, K3s and kind docs).
Items marked *(unconfirmed)* could not be verified from reachable
sources.

## Governance and maturity

- **CNCF Sandbox**, accepted 2025-03-04. It is the open-source
  continuation of Solo.io's Gloo Gateway. No incubation application was
  found.
- **License:** Apache-2.0 *(unconfirmed in this pass; consistent with CNCF
  Sandbox requirements)*.
- **Releases:** a new minor roughly every 2–3 months, patches every 1–3
  weeks, and two minors patched in parallel. As of 2026-10-11 the latest
  stable is v2.4.6 (2026-10-06); v2.3.10 was released the same day, and
  v2.5.0-beta.1 is tagged.
- **Vendor concentration:** Solo.io originated the project and very likely
  still dominates maintainership *(unconfirmed: MAINTAINERS.md was
  unreachable)*. The same watch item ADR 0005 records for WSO2/OpenChoreo.
- **Architecture:** Go control plane, Envoy data plane, a straightforward
  fit for the stack. No JVM, no database.

## Decision

1. **kgateway v2.4.6** is the default Gateway provider.
2. **Bump the pinned Gateway API CRDs from v1.3.0 to v1.6.1**
   (standard channel), forced by the versions matrix:

   | kgateway | Kubernetes (tested) | Gateway API |
   |---|---|---|
   | 2.4.x | 1.32–1.36 | 1.4–1.6 |
   | 2.3.x | 1.31–1.35 | 1.3–1.5 |

   - 2.3.x would keep spec 011's v1.3.0 CRDs. But it is untested on our
     real K3s pin (1.36) and leaves patch support once 2.5 goes GA.
   - 2.4.x matches the Kubernetes target, so the CRD bump is the cheaper
     long-term choice.
   - Spec 011's CRD installer becomes upgrade-only: older bundle versions
     are upgraded, newer ones never downgraded. That keeps clusters set up
     under spec 011 working.
3. **Install via kgateway's first-party OCI Helm charts** (`kgateway-crds`,
   then `kgateway`, namespace `kgateway-system`), through the same `helm`
   shellout as ADR 0010.
   - This rests on kgateway's own merits, not on ADR 0010 setting a
     precedent. Helm is the project's documented install path, the chart
     owns the CRDs, RBAC, controller, and GatewayClass, and `helm upgrade
     --install --wait` gives tested idempotency and readiness.
   - Hand-building that object graph would repeat the risk ADR 0010
     rejected for OpenChoreo.
   - Storage and Secrets stay direct-object (ADR 0002/0009). This is still
     a per-capability call.
4. **Experimental Gateway API features off.** kgateway ≥2.2 enables
   them by default (`KGW_ENABLE_EXPERIMENTAL_GATEWAY_API_FEATURES`), but
   only standard-channel CRDs are installed. Starting the controller
   against experimental kinds that don't exist is avoidable risk.
5. **One shared Gateway, exposed as a NodePort (default 30080)** via
   kgateway's `GatewayParameters`.
   - It is not a LoadBalancer on port 80. That would contend with K3s's
     Traefik/ServiceLB for 80/443: a second LoadBalancer Service on port
     80 stays Pending.
   - A NodePort never touches ServiceLB. So no `agent/bootstrap` change,
     no migration for existing clusters, and the same mechanism on kind
     (via `extraPortMappings`) and on K3s.
   - Serving on 80/443 by disabling Traefik is a deliberate later step,
     with its own migration story. (Spec 037 disabled Traefik, for other
     reasons; serving on 80/443 is still spec 034's. See "Amendment".
     Done in spec 034, ADR 0034: with HTTPS on, the Service becomes a
     LoadBalancer on 80 and 443; with it off, it stays this NodePort.)

## Consequences

- External URLs carry the NodePort (`…:30080`).
- ~~Traefik keeps running unused on K3s installs, a known footprint cost
  to weigh in the T470 benchmark.~~ Since spec 037 it doesn't run (see
  "Amendment").
- Every kgateway minor narrows its supported Gateway API range, so
  upgrading kgateway can force another CRD bump. Pin both together and
  bump them in the same change.
- One more always-on controller plus one Envoy Deployment on edge-1.
- **Footprint:** the docs publish no idle numbers, and the chart sets no
  controller resource requests. The real figure is measured during spec
  012's real-cluster verification and appended below.

## Fallback conditions

Revisit this default if any of these become true:

- kgateway stalls in Sandbox, or loses multi-vendor maintainership in a
  way that threatens patch support.
- Its idle footprint (controller plus proxy) is disproportionate for
  edge-1 once measured on reference hardware.
- Gateway API compatibility churn forces CRD bumps faster than other
  installed consumers (OpenChoreo) can follow.

Fallbacks:

- **Envoy Gateway** (CNCF, Envoy data plane, Gateway API conformant).
- **Cilium's Gateway API implementation**, once a Cilium networking
  provider exists. It would avoid a separate data plane entirely.

OpenChoreo only needs a conformant Gateway it can reference by name. A
swap means changing this provider and the component types' expectations
of the class name, not the Application Platform design.

## Amendment (spec 037, 2026-12-12): K3s's bundled Traefik disabled

**Why.** Two owners of the Gateway API definitions (bug #515, found in
spec 031's T030). K3s v1.36's `traefik-crd` chart installs the Gateway
API CRDs too, and whichever goes first wins:
- **Serendip first** (a fresh primary): K3s's Helm install refuses CRDs
  it didn't create, and Traefik's two installer pods crash-loop in
  `kube-system` for the cluster's life.
- **Traefik first** (the L480): the definitions kgateway depends on
  belong to a Helm release Serendip doesn't control, and a K3s upgrade
  with a new chart could move their version out of kgateway's narrow
  range.
Traefik also serves nothing here (routes go through the Gateway
capability's NodePort) and costs memory on every primary
(constitution 4). Which case an install lands in was down to timing.

**Decided:**
1. **Traefik is off on every Serendip server.** One K3s config drop-in,
   `/etc/rancher/k3s/config.yaml.d/60-serendip-bundled-ingress.yaml`
   (`disable+: [traefik]`), written by `serendip-agent bootstrap` before
   K3s installs. A machine that joins as a control-plane member copies
   the primary's settings, so it gets `--disable=traefik` too.
2. **Existing clusters migrate once, through a topology plan** with the
   goal `removeBundledIngress`, which a person approves
   (`deployment-profiles.md`, `operations.md` "The bundled ingress
   controller"). It first marks the Gateway API CRDs
   `helm.sh/resource-policy: keep` and removes K3s's chart's Helm
   ownership from them, then turns Traefik off on each control-plane
   member (the primary last), so K3s's uninstall keeps the definitions
   and every object made from them.
3. **Serendip is the Gateway API definitions' only owner.** The install
   rules above are unchanged (create what's missing, upgrade an older
   bundle, never downgrade a newer one). Another release's definitions
   (not K3s's chart) are left alone.
4. **The primary Node reports a cluster that still runs it** (condition
   `BundledIngress`), read from the cluster, so clusters set up before
   spec 037 are found.

**Unchanged:** the Gateway stays a NodePort (30080). ServiceLB stays
enabled for other LoadBalancer Services. Serving on 80/443 is spec 034's
(HTTPS; done, ADR 0034 and `gateway.md`, "HTTPS"). Serendip doesn't install or manage Traefik; someone who wants
it back re-enables it by hand, outside Serendip's support
(`operations.md`). Checked live in spec 037's T001 on K3s v1.36.4: the
uninstall kept the 8 Gateway API CRDs and the GatewayClass, Gateway and
HTTPRoute with their UIDs, and deleted Traefik's own 31 `traefik.io`
CRDs (RP-193). The footprint saved, measured in spec 037's T008 and
T009: Traefik's pod 19–24 MiB (Google Cloud) and 36 MiB (the L480), plus
its CRDs' cost on the API server (RP-194,
`profiles/edge-1/bench/results/2026-12-12-spec037-l480/`).

## Measured footprint

**Superseded by the systematic benchmark:** `profiles/edge-1/bench/002-edge1-footprint.md`
(spec 013, simulated T470, two runs). kgateway measured **about 52 MiB**
(controller plus proxy) at idle on a throttled node, about 4% of the node,
so the "disproportionate footprint" fallback is not triggered. The one-off
reading below was taken with `docker stats`, which counts page cache. The
benchmark uses the kubelet's working set, which is why its numbers are
lower.

Spec 012 T009, measured 2026-10-11 on a kind cluster (Kubernetes 1.34,
dev machine, Docker Desktop, 8 GB). This is not the T470 benchmark.

| Component | Memory (idle) | CPU (idle) |
|---|---|---|
| kgateway controller | ~50 MB | ~0.2% |
| Envoy proxy (one Gateway) | ~19 MB | ~0.8% |
| **Gateway capability total** | **~70 MB** | **~1%** |

For context: the whole kind node idled at about 1.67 GiB with the full
stack running (OpenBao, cert-manager, OpenChoreo control and data planes,
kgateway). `serendipd` itself used about 21 MB.

## Real-cluster findings (spec 012 T009)

- **Confirmed:**
  - The controller creates GatewayClass `kgateway` at runtime; the chart
    doesn't render it.
  - `spec.infrastructure.parametersRef` links a Gateway to its
    GatewayParameters.
  - `Programmed` becomes True with a NodePort Service.
  - The Gateway API CRD upgrade from v1.3.0 to v1.6.1 by merge patch works
    in place, including upstream's `safe-upgrades` ValidatingAdmissionPolicy
    (now installed alongside the CRDs).
- **The application platform locks workloads down.** OpenChoreo gives every
  Component a NetworkPolicy that admits traffic on exposed ports only from
  same-namespace pods, or from pods labeled
  `openchoreo.dev/system-component`. Without that label on the proxy pods,
  routes were Accepted and Programmed but every request timed out (503).
  - The kgateway provider now takes proxy pod labels from the composition
    root and sets `spec.infrastructure.labels`. The OpenChoreo provider
    supplies the label it requires, so neither provider names the other.
  - Any future gateway provider, including the fallbacks above, must support
    labeling its proxy pods the same way.
