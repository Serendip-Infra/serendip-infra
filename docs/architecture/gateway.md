# Gateway

This document describes the Gateway capability (`capability-model.md`) as it
exists after spec 012: one shared external gateway (kgateway) that
Components deployed through the Application Platform are exposed on. ADR 0011
is the authoritative record for *why kgateway*, the version pin, the install
mechanism and the fallbacks.

Code: `core/reconcile/gateway.go` (interface), `providers/gateway/kgateway/`
(provider), `providers/internal/gatewayapi/` (Gateway API definitions),
`providers/application/openchoreo/` (route rendering side), `cmd/serendipd`
`wiring.go`/`setup.go` (wiring and background setup). Pins: `providers/gateway/kgateway/VERSIONS.md`.

## Capability split

OpenChoreo renders apps' HTTPRoutes from Workload endpoint visibility, and
Serendip adds one beside each, the app's own address ("Exposure and
addressing"). So the Gateway capability's job is narrow: install the
gateway, own the one shared Gateway, and say where it is.

```go
type GatewayEndpoint struct {
    Name, Namespace string // the gateway object routes attach to
    Host            string // base host external routes are published under
    Port            int32  // port clients connect to
}
type GatewayProvider interface {
    EnsureGateway(ctx) (ep GatewayEndpoint, ready bool, reason, message string, err error)
    EnsureHTTPS(ctx, tls GatewayTLS) (ready bool, reason, message string, err error) // spec 034, "HTTPS" below
}
```

Composition happens only in `cmd/serendipd`. The gateway's background setup
step (spec 014) installs kgateway and calls `EnsureGateway`; a gateway that is
not programmed within the provider's wait is a failed attempt, retried with
backoff and reported by `GET /v1/readiness`, not a startup failure. On
success it registers the provider under `"gateway"`, and the resulting
`GatewayEndpoint` is handed to the application platform's setup step, which
applies it as `DataPlane/default.spec.gateway.ingress.external = {name,
namespace, http:{port, host}}` (`openchoreo.DataPlane.Ensure`; since spec 034
the same object also carries the https block, `EnsureAppsHTTPS`) and passes it to
`openchoreo.NewProvider`. OpenChoreo then renders each external endpoint's
HTTPRoute with that Gateway as `parentRef`. Neither provider imports the
other. The Gateway is configured on the DataPlane, not the Environment,
because OpenChoreo's release controller watches DataPlanes and re-renders on
change.

There is no `Gateway` resource kind. The gateway is ensured at setup and then
re-ensured on the foundations interval (Gateway API CRDs, then
`EnsureGateway`; `SERENDIP_REENSURE_INTERVAL`, default 5m; see
`reconciliation.md`), so a deleted or edited Gateway is restored without a
restart. Its health also surfaces on each exposed Component's `Reachable`
Condition.

## Install

`kgateway.Deployer.Ensure` runs, in order: `gatewayapi.EnsureCRDs`, then
`helm upgrade --install` of `kgateway-crds` and `kgateway` (both **v2.4.6**,
namespace `kgateway-system`, `--wait`, via `providers/internal/helm`). The
controller runs with `KGW_ENABLE_EXPERIMENTAL_GATEWAY_API_FEATURES=false`
because only standard-channel CRDs are installed. The chart does not render a
GatewayClass; the controller creates `kgateway` at runtime.

`EnsureGateway` then server-side-applies (field manager `serendip`;
`provider-model.md`):

- `GatewayParameters/serendip-external` (`gateway.kgateway.dev/v1alpha1`):
  Service type `NodePort`, `ports: [{port: 80, nodePort}]`.
- `Gateway/serendip-external` in `kgateway-system`: class `kgateway`, one HTTP
  listener on 80 with `allowedRoutes.namespaces.from: All` (routes live in
  per-Application namespaces), `spec.infrastructure.parametersRef` to the
  GatewayParameters, and `spec.infrastructure.labels` (see proxy labels).

It polls (2s interval, 2 min bound) for `Programmed=True` on the current
generation. Timeout is reported as not-ready with upstream's reason, which the
setup step turns into a retried failure whose message names
`SERENDIP_GATEWAY_NODE_PORT` (a port already in use is the usual cause).

### Gateway API pin (v1.6.1, upgrade-only)

kgateway 2.4.x supports Gateway API 1.4-1.6, so the pin moved from spec 011's
v1.3.0 to **v1.6.1** (standard channel). It lives in
`providers/internal/gatewayapi`, because both the gateway provider and
OpenChoreo (whose controller lists Gateway API kinds even with its own
gateway disabled) need the definitions. Each provider calls `EnsureCRDs`
itself (Go's `internal/` rule keeps `cmd/serendipd` from importing it); the
first to run does the work, the other is a handful of GETs.

Semantics are **upgrade-only**: for each pinned object, the
`gateway.networking.k8s.io/bundle-version` annotation decides. Missing is
created; older than the pin is merge-patched to the pinned definition (labels,
annotations, `spec`); equal or newer is left alone, never downgraded. The
download (sha256-verified, from github.com) is skipped when everything
already exists at the pin or newer. Pinned objects are the 10 CRDs plus
upstream's `safe-upgrades` ValidatingAdmissionPolicy and Binding.

**The in-place upgrade is intentional and cluster-wide.** Gateway API CRDs are
shared by every consumer in the cluster. A cluster set up under spec 011
(v1.3.0) gets upgraded to v1.6.1 on the next `serendipd` start, and the
safe-upgrades policy is installed alongside.

**Serendip is their only owner (spec 037).** K3s v1.36's bundled Traefik
installs the same definitions through its `traefik-crd` Helm chart. If it
ran first, Helm owned them (a K3s upgrade could change their version); if
Serendip ran first, K3s's chart crash-looped (bug #515). So:
- New installs turn Traefik off before K3s installs (`bootstrap-agent.md`).
- An existing cluster that still has it shows a `BundledIngress` condition
  on its primary Node, and the topology plan `removeBundledIngress` (a
  person approves it) takes it away. Its `claimDefinitions` step
  (`ClaimGatewayDefinitions` in the Compute provider) adds
  `helm.sh/resource-policy: keep` to every `gateway.networking.k8s.io` CRD
  K3s's chart owns, or that nobody owns, and removes the chart's Helm
  ownership marks (`meta.helm.sh/release-name`, `-namespace`,
  `app.kubernetes.io/managed-by`); another release's definitions are left
  alone. Then K3s's uninstall of Traefik keeps them and every Gateway and
  route made from them (`operations.md`, "The bundled ingress controller").
- `EnsureCRDs`' rules above don't change. A bundle newer than kgateway
  supports is left as it is.

## Exposure and addressing

The Gateway's Envoy Service is a **NodePort, default 30080**
(`SERENDIP_GATEWAY_NODE_PORT`, must be in 30000-32767; invalid values fail
startup). K3s's ServiceLB holds node ports 80/443 for LoadBalancer Services
(spec 005); a NodePort never touches it. (K3s's bundled Traefik used them too
until spec 037 turned it off; below.) So the port overlap is resolved by not contending:
**no `agent/bootstrap` change and no migration. Already-bootstrapped clusters
need nothing.** The same mechanism works on kind (via `extraPortMappings` of
the nodePort) and on K3s.

**Each app's own address** (spec 035 T040) is what Serendip reports:
`http://<environment>-<app>-<project>.<SERENDIP_GATEWAY_HOST>:<nodePort>/`, for example
`http://development-web-shop.localhost:30080/`, or `https://development-web-shop.D/`.
The app is at the root, so a web app that asks for `/static/…` finds it.

- **The name** is the Environment, the app and its Project (once, if the two
  are named alike), with letters of its own if that's taken. An Environment
  marked production isn't named: `web-shop.D`. A second open port adds its name
  (`development-web-admin-shop`), and a renamed port keeps the one it had. A
  name always has a hyphen (`app-shop` for an app `shop` of a Project `shop` in
  production), so no app can have a name the platform uses, or may come to.
- **A rename is followed** (spec 040 T019): rename the Environment, app or
  Project, or change its production mark, and the address changes within a
  resync (30 s). The newest nine addresses before it are on the same
  route and keep working. All of them stay that Deployment's, so nobody else can take
  over a link given out (`app_address`, `core/reconcile/address.go`). All are
  free again once the Deployment's clean-up has undeployed it.
- **The route** is `<component>-<port name>-address`, applied by the
  application provider (`providers/application/openchoreo/address.go`) in
  the app's namespace. Its gateway and backend are copied from OpenChoreo's
  route, which owns it, so the garbage collector removes both together.
- **Scheme, domain and port** come from the URL OpenChoreo reports, so an
  HTTPS or domain change carries over.
- **Until the gateway takes the route,** or if it refuses it, OpenChoreo's
  address is reported: that one works all along.

**The platform's address underneath** still works, and is what every install
used before. It has the form
`http://<env>-<org namespace>.<SERENDIP_GATEWAY_HOST>:<nodePort>/<component>-<port name>`,
for example
`http://development-openchoreo-control-plane.localhost:30080/cmp-<hash>-http`.

- `SERENDIP_GATEWAY_HOST` defaults to `localhost`. `*.localhost` resolves to
  loopback, so the URL works **only on the node itself**. For other machines,
  set `<node-ip>.nip.io` or a name under a real wildcard DNS record.
- Plain HTTP while the HTTPS setting is `localhost`. With a domain, `D`
  replaces `SERENDIP_GATEWAY_HOST` and everything moves to 443 ("HTTPS",
  below).
- The provider reads the URL OpenChoreo itself publishes in
  `ReleaseBinding.status.endpoints[]`. OpenChoreo 1.3.1 fills
  `externalURLs.http {scheme, host, port, path}` rather than `invokeURL`, so
  the provider assembles the URL from those reported parts (default ports
  omitted); `invokeURL` is used if present.

### HTTPS (spec 034, ADR 0034)

With a domain chosen (`operations.md`, "HTTPS"), the HTTPS reconciler calls
the gateway's `EnsureHTTPS` (`providers/gateway/kgateway/https.go`) and the
application platform's `EnsureAppsHTTPS`
(`providers/application/openchoreo/dataplane.go`). The names: the console
and API at `D`, sign-in at `identity.D`, apps at `<environment>-<app>-<project>.D`
(and, underneath, `<env>-<org>.D`). The
detail is in spec 034's plan, decisions 7 and 8 ("As built in T010").

- **Listeners on the one Gateway:**
  - `https`: HTTPS on 443 for `*.D`, terminated with the wildcard key pair
    (`serendip-wildcard`, or the uploaded `serendip-imported`). A
    ReferenceGrant in the key pair's namespace lets the Gateway read it;
    it's labelled `gateway.serendip.dev/grant`, follows the key pair and
    goes when HTTPS goes off.
  - `console`: TLS on 443 for `D`, passed through unopened to
    `serendipd`'s TLS listener by a TLSRoute to the selector-less Service
    `serendip-console` and its EndpointSlice, so the console's key never
    sits in the gateway. `*.D` doesn't cover `D`, so the two listeners
    share 443 without a conflict (T001, kgateway 2.4.6).
  - `http`: port 80 takes routes from the gateway's own namespace only
    (`from: Same`). Serendip's redirect is the only one: a 301 to https for
    `D` and `*.D`, path and query kept; any other name gets 404.
    OpenChoreo's app routes name no `sectionName`, so this, not the
    redirect's order, keeps apps off plain HTTP (T002).
- **The console's backend is found, not configured:**
  `SERENDIP_CONSOLE_BACKEND_ADDR` (an IP) if set, otherwise the cluster
  Node that has one of this machine's addresses (InternalIP first), on the
  port of `SERENDIP_TLS_ADDR` (default `:8443`). Without either,
  `GatewayReady` is False with `ConsoleBackendUnknown`. kind needs the
  override, Docker's host gateway `192.168.65.254`: its Node is a
  container. When the address changes between IPv4 and IPv6, the
  EndpointSlice is made again (its `addressType` can't change).
- **The Service:** `SERENDIP_GATEWAY_SERVICE` is `LoadBalancer` (the
  default: K3s's ServiceLB) or `NodePort` (kind, whose cluster maps host
  80 and 443 to the node ports). 443's node port is
  `SERENDIP_GATEWAY_TLS_NODE_PORT` (default 30443; it must differ from
  80's). With a LoadBalancer the gateway counts as ready only once the
  Service has an address: on K3s, kgateway said Programmed while
  ServiceLB's pods were still starting, and port 80 refused connections
  for 1m24s.
- **The records' addresses (T019):** core finds the primary Node's
  addresses that `D`'s and `identity.D`'s records name
  (`reconcile.RecordAddresses`; the setting's status keeps them as
  `gatewayAddresses`), and the provider puts them on the Service as
  `externalIPs` through GatewayParameters' `serviceOverlay`, so kube-proxy
  takes 80 and 443 on each to Envoy. Without it, on K3s with Cilium (no
  pod `hostPort` is served), the gateway answered only at the Node's
  InternalIP, and a record naming its Tailscale address reached nothing.
  `externalIPs` is deprecated in Kubernetes 1.36: replace it before K3s
  1.40 (RP-332). A cluster with the `DenyServiceExternalIPs` admission
  plugin leaves the gateway not ready, and `GatewayReady` says why.
- **Every Node answers** on 80 and 443 under ServiceLB, not only the
  primary (RP-303). The names point at the primary alone, and the setting's
  `SingleNodeEndpoints` condition says so once there's a second Node
  (RP-309).
- **HSTS isn't the gateway's.** Envoy never sees the HTTP inside a
  passthrough, so `serendipd`'s TLS listener sets
  `Strict-Transport-Security: max-age=31536000` for the console, and
  identity's route sets it for `identity.D` (a ResponseHeaderModifier; planned
  for T012, built in T021).
  Apps get none. No `includeSubDomains`, no preload.
- **Apps' URLs** become `https://<environment>-<app>-<project>.D/`, from
  OpenChoreo's `https://<env>-<org>.D/<component>-<port name>`.
  The DataPlane gets the https block alone (`{listenerName: https, port:
  443, host: D}`; ready once its `status.observedGeneration` catches up),
  and the provider reads `invokeURL`, then `externalURLs.https` with a
  host, then `externalURLs.http`. After a domain change the reported URL
  can trail the setting's Ready by one resync (RP-331).
- **The order:** turning on, the grant, the console's Service,
  EndpointSlice and TLSRoute, the redirect, then the listeners. Turning
  off, the listeners first, then the removals (once a process, not on
  every re-ensure).
- **Ready** when, for the current generation, the Gateway is Programmed;
  each listener is Accepted, ResolvedRefs and Programmed, and not
  Conflicted; and with HTTPS on, the TLSRoute and the redirect are Accepted
  and ResolvedRefs and the LoadBalancer has its address. `EnsureHTTPS`
  doesn't wait: the reconciler looks again on its next pass.
- **Restarts don't flap it.** `EnsureGateway` (the foundations loop) keeps
  the shape `EnsureHTTPS` last set, under one apply lock. After a restart a
  Gateway with the console's listener, and a DataPlane with the https block,
  are left as they are until the HTTPS reconciler reaches them (RP-318).
  Fields another field manager also owns survive Serendip's apply (RP-319).
- **Each switch restarts every app and the proxy once** (RP-317): the
  Service's ports roll Envoy (a few seconds of 503s), and OpenChoreo hashes
  the DataPlane into apps' pod templates.
- **With HTTPS off** (`localhost`, every install until someone chooses),
  nothing differs from before spec 034: the NodePort with 80 alone and
  `SERENDIP_GATEWAY_HOST` for names.
- **Cost:** HTTPS on adds about 11.6 MiB idle on the L480, kgateway's
  controller +5 Mi and ServiceLB's pod +2 Mi of it, with the Envoy proxy
  7.9 Mi lower (RP-335).

### The identity provider's route (specs 015 and 018)

The identity provider's login endpoints share the Gateway under their own
hostname (`identity.<SERENDIP_GATEWAY_HOST>`). The HTTPRoute
`serendip-identity` (`providers/identity/thunderid/route.go`) is an
**allowlist**:

- **Exact paths:**
  - under `/oauth2`: `authorize`, `token`, `jwks`, `userinfo`, `revoke`,
    `auth/callback` (the sign-in page posts to it), `logout` and
    `logout/callback`;
  - `/flow/execute`, `/flow/meta` and `/design/resolve`.
- **Prefixes:** `/.well-known` (discovery) and `/gate` (the sign-in page).

Spec 018 T001 found that an `/oauth2` prefix had also exposed
`/oauth2/introspect`, `/oauth2/dcr/register` and `/oauth2/par`, so the
route matches exact paths since T003. The management API (`/users`,
`/groups`, `/applications`, …) and ThunderID's admin console were never
routed, and still aren't. `TestIdentityPublic_Live` asks the gateway for them
with a token that may do everything, also by detours such as
`/.well-known/..%2fusers`. The console has a private way in (`identity.md`,
"ThunderID's own console").

- **An existing install's route is replaced** on the next foundations
  pass, because server-side apply owns the rule list.
- **`serendipd` doesn't use this route** for its own management calls.
  It uses a port-forward (ADR 0015).

## Exposing a Component port

`ComponentPort.Expose bool` (default false, so spec 011 Components are
unchanged). Mapping in the OpenChoreo provider:

| `expose` | Workload endpoint |
|---|---|
| true | `{type: HTTP, port, visibility: [external]}` |
| false | `{type: TCP, port}`, no visibility (spec 011 behavior) |

`serendip-service` renders an HTTPRoute (`httproute-external`) only for
endpoints that are HTTP and have `external` visibility, so only the exposed
port gets a route. Un-expose works because the Workload is server-side
applied without the visibility key, and the API server removes a field the
`serendip` manager no longer applies (spec 012 had to send an explicit null in
a merge patch); the route disappears and status follows. Toggling only changes the
Workload; `EnsureComponent` cuts a new release (since spec 020, auto-deploy is
off), and each Deployment rolls onto it when it runs the latest.

## Reachability since spec 020: per Deployment

A Component runs nowhere by itself since spec 020 (ADR 0019), so it no longer
reports reachability once released. `Deploy` checks each exposed port's routes
in the Deployment's data-plane namespace, with the rules below, and publishes
`DeploymentStatus.Endpoints` only while its binding is Ready and every route is
serving. Otherwise the Deployment stays `Deployed` with an empty `endpoints`
and a message saying why ("endpoints not reachable yet: …"). The console shows
each Environment's endpoints on the app's Overview and Deployments pages.

The `Reachable` Condition below is spec 012's, kept by the Component
reconciler for providers that report it on Components. With the OpenChoreo
provider a Component shows it only as `Pending` ("workload is not deployed")
before it's released, and not at all after.

## The `Reachable` Condition (spec 012)

Written only when at least one port is exposed. `EnsureComponent` returns a
`ComponentObservation` (`Ready`, `Reachable *Reachability`); a nil
`Reachable` means nothing is exposed.

| Reason | Status | Meaning |
|---|---|---|
| `Serving` | True | Workload Deployed; for every exposed port the HTTPRoute has a status entry for our Gateway with `Accepted` and `ResolvedRefs` True, and OpenChoreo has reported its URL |
| `Pending` | False | Workload not Deployed, route not rendered/attached yet, a condition Unknown or from an older route generation, URL not reported, or the routes could not be observed this pass |
| `RouteRejected` | False | The gateway reported `Accepted` or `ResolvedRefs` False; upstream reason and message go in `Message` |

`ComponentStatus.Endpoints` (`{name, url}`) is published **only at
`Serving`**. Un-exposing every port removes both the Condition and the
endpoints. Honesty rules enforced in the reconciler and provider:

- A transient route-observation error keeps `Ready` and reports
  `Reachable=Pending`; the Component does not flap to failed.
- `Reachable=True` from a provider is downgraded to `Pending` if the workload
  is not Ready.
- A parentRef without a namespace does not match the gateway (a route's
  implicit namespace is never the gateway's).
- `LastTransitionTime` is preserved when a Condition's status is unchanged.
- The write happens only when a Condition's `{Status, Reason}` or the
  endpoint list changes, so an unchanged exposed Component produces no
  `Update`, audit row, or `ResourceVersion` bump.

Route acceptance is an upstream state change, not a Serendip event, so while
`Reachable=Pending` the reconciler asks for early re-checks (2s doubling,
spec 014; `reconciliation.md`) instead of waiting for the 30s resync. There
is no HTTP probe from `serendipd`.

### Proxy labels (NetworkPolicy finding)

OpenChoreo gives every Component a NetworkPolicy admitting traffic on exposed
ports only from same-namespace pods or pods labeled
`openchoreo.dev/system-component`. Without that label on the gateway's Envoy
pods, routes were Accepted and Programmed but every request failed with 503
(upstream connect timeout). `cmd/serendipd` passes
`openchoreo.GatewayProxyLabels()` into `kgateway.NewProvider`, which sets them
as `Gateway.spec.infrastructure.labels`; neither provider names the other. Any
future gateway provider must support labeling its proxy pods.

## Real-cluster verification (spec 012, kind, Kubernetes 1.34)

Cluster pre-seeded with Gateway API v1.3.0 CRDs.

- `serendipd` upgraded the CRDs in place to v1.6.1 and installed the
  safe-upgrades policy. `Gateway/serendip-external` Programmed with a NodePort
  Service 80:30080 (Programmed works with NodePort).
- Component with exposed `http` and internal `metrics`: `Reachable` Pending to
  Serving in about 28s. `curl` from the Windows host to the reported URL
  returned 200 from nginx. Only the exposed port got an HTTPRoute.
- Idempotent across 2 resyncs (`ResourceVersion`, audit rows, Workload
  generation unchanged).
- Un-expose: route gone in about 3s, curl 404, Condition and endpoints
  removed, pod kept running. Re-expose: 200. Delete: route gone.
- A Component with nothing exposed deploys exactly as in spec 011.
- Restart (about 37s): Gateway patched once (proxy labels added); nothing else
  changed.

## Real-cluster verification (spec 014, kind, Kubernetes 1.34)

- After the server-side apply conversion the spec 012 flow passed again
  (expose, curl 200, un-expose with route removed and curl 404, re-expose).
- Exposed Component create to `Serving` with a cached image: 14.2s (4 of 4
  runs), `Serving` 0.2-0.3s after `Deployed` (was about 28s in spec 012).
- A `Gateway` deleted by hand was recreated by the foundations loop
  (`SERENDIP_REENSURE_INTERVAL=30s`); the Component returned to `Serving` and
  curl returned 200, with no restart.
- Idle: Gateway and GatewayParameters generation and `serendip` apply time
  unchanged across 75s of re-ensure passes.

## Footprint

The systematic numbers are in `profiles/edge-1/bench/002-edge1-footprint.md`
(spec 013, simulated T470, still not the reference-hardware gate): kgateway
is **about 52 MiB** at idle on a throttled node. The earlier one-off reading
below was taken with `docker stats`, which counts page cache, so it runs
higher.

Earlier one-off reading (dev machine, Docker Desktop, 8 GB): kgateway
controller about 50 MB, Envoy proxy about 19 MB, about 70 MB and about 1% CPU
idle in total. The whole kind node idled at about 1.67 GiB with the full
stack; `serendipd` about 21 MB. Details in ADR 0011. Since spec 037 K3s's
bundled Traefik no longer runs: its pod used 19–24 MiB on Google Cloud
and 36 MiB on the L480, plus its 25–31 `traefik.io` CRDs on the API
server (spec 037 T008, T009; RP-194).

## Not done / deferred

- Custom domains and per-Component friendly paths or hostnames. (HTTPS on
  the platform's domain: spec 034, above.)
- `internal`/`namespace` visibility (`expose` is a bool; an enum can be added
  additively).
- API management (auth, rate limiting, analytics); multiple Gateways,
  per-Application or per-Environment gateways; a bring-your-own (`external`)
  gateway provider; non-HTTP (TCP/UDP) exposure; gateway HA.
- ~~Serving on 80/443 through a LoadBalancer Service~~: done in spec 034
  (HTTPS, above). Traefik, which held them, is off since spec 037;
  ServiceLB serves them.
- A `Gateway` resource kind. (~~Live repair~~: since spec 014 the
  foundations loop restores a deleted or edited Gateway within the re-ensure
  interval.)
- An HTTP reachability probe from `serendipd`.
- ~~Removing a proxy label~~: fixed in spec 014. The Gateway is server-side
  applied, so a label dropped from the configured set is removed. Clusters
  created before spec 014 keep a dropped label once (see the migration note in
  `provider-model.md`).

## Open questions

- Footprint is unmeasured on T470-class hardware (ADR 0005 benchmark gate).
- CNCF Sandbox maturity and Solo.io concentration: standing watch item, ADR
  0011 fallbacks (Envoy Gateway, Cilium Gateway API).
- Air-gapped Gateway API manifest source (embed vs mirror), shared with
  `application-platform.md`.
