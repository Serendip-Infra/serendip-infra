# kgateway provider — version assumptions

ADR 0011 records why these versions were chosen.

| What | Pinned | Where |
|---|---|---|
| kgateway CRDs chart | `oci://cr.kgateway.dev/kgateway-dev/charts/kgateway-crds` `v2.4.6` | `deploy.go` |
| kgateway chart | `oci://cr.kgateway.dev/kgateway-dev/charts/kgateway` `v2.4.6` | `deploy.go` |
| Gateway API (standard channel) | `v1.6.1` | `providers/internal/gatewayapi` |
| GatewayParameters API | `gateway.kgateway.dev/v1alpha1` | `gateway.go` |
| Gateway API Gateway | `gateway.networking.k8s.io/v1` | `gateway.go` |

## Facts confirmed against the v2.4.6 charts

- `controller.extraEnv` is the chart values key for controller env vars.
  Rendering the chart with
  `KGW_ENABLE_EXPERIMENTAL_GATEWAY_API_FEATURES=false` sets that env var on
  the controller Deployment.
- The chart does **not** render a GatewayClass. The controller manages the
  default classes (`kgateway`, `kgateway-waypoint`) itself. Waypoint is off
  by default.
- The `kgateway-crds` chart holds kgateway's own CRDs only (GatewayParameters,
  TrafficPolicy, HTTPListenerPolicy, ...), not Gateway API's.
- GatewayParameters `spec.kube.service.type` accepts `NodePort`, and
  `spec.kube.service.ports[]` takes `{port, nodePort}`.

## HTTPS (spec 034 T001 and T010, checked live on kind and K3s, 2026-12-24)

- Gateway API v1.6.1's standard channel serves TLSRoute and ReferenceGrant
  at `gateway.networking.k8s.io/v1`; `https.go` applies both at v1.
- An HTTPS listener (`*.D`, Terminate) and a TLS Passthrough listener
  (`D`) share port 443: both Accepted and Programmed, `Conflicted=False`
  (T001). A route from another namespace pinned to the `http` listener
  under `from: Same` is refused with `NoMatchingParent`.
- kgateway 2.4.6 reports `observedGeneration` on the Gateway's, each
  listener's and each route parent's conditions. The readiness checks
  treat a condition without it as not current.
- A change to GatewayParameters' Service ports or type rolls kgateway's
  Envoy Deployment: a few seconds of 503s on each HTTPS switch (risk
  register RP-317). On the way back to plain HTTP, the Service drops 443
  only as the proxy rolls.
- With `spec.kube.service.type: LoadBalancer`, kgateway reports the
  Gateway Programmed before the Service has an address. K3s's ServiceLB
  gives it the node's address once its pods start (the first time on K3s,
  port 80 refused connections for 1m24s after Programmed). `EnsureHTTPS`
  also waits for `status.loadBalancer.ingress` (`testdata/t010-k3s.txt`).
  The Gateway's `status.addresses` then lists the address.
- `spec.kube.serviceOverlay` (v2.4.6's GatewayParameters; its `spec` takes a
  partial ServiceSpec, strategic-merged into the Service kgateway makes)
  carries the gateway's own addresses as the Service's `externalIPs` (spec
  034 T019, RP-332): on K3s with Cilium and no kube-proxy replacement,
  ServiceLB's host ports don't work. The field was confirmed with `kubectl
  explain` on the L480; that kgateway carries the list onto the Service, and
  takes it away again when the overlay goes, is checked live in T019
  (`specs/034-https/testdata/t019-*`).
- Re-check on an upgrade: the 443 listeners' coexistence, the conditions'
  `observedGeneration`, the proxy's roll on a port change, and the Service
  overlay's merge.

## Measured footprint (spec 012 T009, kind, dev machine; not the T470 benchmark)

Controller about 50 MB, Envoy proxy about 19 MB, about 70 MB and about 1% CPU
idle in total. See ADR 0011.

## Compatibility

kgateway 2.4.x is tested on Kubernetes 1.32–1.36 with Gateway API 1.4–1.6.
Each kgateway minor narrows its Gateway API range, so bump kgateway and the
Gateway API pin together.
