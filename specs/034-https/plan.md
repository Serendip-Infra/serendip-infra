# Plan: spec 034, HTTPS

Status: Approved, 2026-12-24, with "Network safety" and the Tailscale
address for the L480's records added at the user's request.

Spec: `spec.md` (approved 2026-12-24; the user bought `serendipinfra.com`
for the live run). Read with `docs/constitution.md`, `gateway.md`,
`identity.md` ("Console sessions"), `secrets.md` ("TLS"), `operations.md`
("Turning on the agent channel"), ADR 0011, ADR 0013, ADR 0015, ADR 0029 and
ADR 0032.

## Approach in one paragraph

An administrator (or the setup wizard) stores **one HTTPS setting**: the
platform domain `D`, where it came from, and the certificate source. A new
**HTTPS reconciler** turns it into cert-manager objects through a new
**Certificates provider** (the capability's first Go interface in `core/`),
then into **gateway listeners on 80 and 443**, OpenChoreo's `https` ingress,
the identity provider's **https issuer** and redirect URIs, and a **TLS
listener of `serendipd`** for the console. The console lives at the bare
domain `https://D/` and is passed through by SNI to `serendipd`, which holds
its own certificate; sign-in (`identity.D`) and apps (`<env>-<org>.D`) are
terminated by Envoy under one wildcard `*.D`. The **agent channel is always
TLS** on Serendip's internal CA, pinned by the invitation. Certificate status
becomes conditions and events. Loopback `http://127.0.0.1:8088` stays as the
way back in. Spikes first, because three upstream facts are unconfirmed
(passthrough beside a wildcard on one port, OpenChoreo's https URLs,
ThunderID's issuer change).

## Decisions

### 1. Names (spec 1–3)

- From `D`: the console and API at `D` itself, sign-in at `identity.D`,
  apps at `<env>-<org>.D`. **Changed from the draft** (console at
  `console.D`): a TLS passthrough listener for `console.D` overlaps the
  HTTPS listener's `*.D` on the same port, which Gateway API reports as
  `Conflicted` (research, 2026-12-24); `*.D` doesn't cover `D`, so the two
  listeners don't overlap. Confirmed on kgateway 2.4.6 in T001.
- **Domain sources** (`domainSource`):
  - `localhost`: today's behaviour, HTTP on 30080, nothing changes. The
    value for every install until someone chooses.
  - `addressName`: `D = <a-b-c-d>.sslip.io` from an address of the
    primary Node chosen by the person (LAN or Tailscale). Internal CA only
    (ACME through DNS can't prove a name in sslip.io's zone).
  - `ownDomain`: any name the operator controls; for the live run
    `lab.serendipinfra.com`.
- **DNS records the operator makes** (shown by the API and wizard): `D` and
  `*.D` as A (or AAAA) records to one of the primary Node's addresses.
- **The check** (`POST /v1/platform/https/check`, no change made) resolves
  `D`, `identity.D` and a sample app name with `serendipd`'s resolver and
  compares the answers with **every address of the primary Node**
  (Tailscale's included, so a tailnet-only record passes). A name that
  doesn't resolve, or resolves elsewhere, is reported with the likely
  cause (the record is missing; the router's DNS-rebinding protection drops
  public names that resolve to private addresses).

### 2. Certificate sources (spec 4)

`certificateSource`, applied by the Certificates provider (decision 6):

- `internalCA`: spec 036's `serendip-internal-ca` CA Issuer in
  `serendip-system`, unchanged (RP-208 stays).
- `acme`: an ACME Issuer `serendip-acme-<hash of the directory>` (one name
  until T019, which found a directory change didn't reissue) with a DNS-01
  solver. Fields: the
  directory URL (default Let's Encrypt production; staging offered), the
  account email, the DNS provider and its credentials. Providers offered:
  cert-manager 1.21.2's built-in DNS-01 solvers (Cloudflare, Route 53,
  Cloud DNS, Azure DNS, DigitalOcean, Akamai, RFC2136, ACME-DNS; read from
  the installed CRD in T003); **Cloudflare is the one tested live**, the
  others are labelled "supported, not tested here". RFC2136 is also how
  the kind test bed runs. No webhook solvers (each is a new deployment to
  run).
  - **Cloudflare** (T003, cert-manager's docs): `dns01.cloudflare.
    apiTokenSecretRef {name, key}`, no `email` (that's for the legacy API
    key, not offered). The token needs Zone - DNS - Edit and Zone - Zone -
    Read; the docs show "All zones", Serendip asks for the one zone. The
    Secret sits beside the Issuer in `serendip-system`.
  - **Staging first:** the directory list offers Let's Encrypt's staging
    (`https://acme-staging-v02.api.letsencrypt.org/directory`) beside
    production. Production allows 5 certificates for the same names a week
    and 5 failed validations an hour per name, so a person tries staging,
    then switches (the switch re-issues both certificates once).
  - Renewal runs at two thirds of a certificate's life (cert-manager's
    default; 60 days into Let's Encrypt's 90).
- `imported`: a certificate and key the operator uploads, kept as a TLS
  Secret. It must cover `D` and `*.D` (one wildcard with both names, or
  refused with the missing name), match its key, and be valid for at least
  7 more days. Serendip doesn't renew it; it raises `Expiring` like the
  others.
- **Secrets stay out of the store.** The DNS token, the ACME account key
  and an uploaded key are Kubernetes Secrets in `serendip-system`, where
  cert-manager reads them (RP-301). The store keeps names, fingerprints and
  dates. API answers, logs and audit diffs show `"<set>"` for a secret
  field, never its value.

### 3. Certificates the platform serves

From one issuer, three Certificates in `serendip-system`:

| Certificate | Names | Served by |
|---|---|---|
| `serendip-wildcard` | `*.D` | Envoy (sign-in, apps) |
| `serendip-console` | `D` | `serendipd`'s TLS listener (decision 7) |
| `serendip-agent-channel` | the agent address's IP | `serendipd`'s agent channel (decision 9); always the internal CA |

Two certificates rather than one wildcard (a change from the draft) so the
key the console holds isn't the one in Envoy, which apps' traffic passes
through. With `imported`, the one uploaded certificate serves both.

### 4. The setting and its status (constitution 3)

- Migration `0019_https.sql`: one row, `platform_https`: `domain`,
  `domain_source`, `certificate_source`, the ACME fields (directory,
  email, DNS provider, credentials Secret name), an imported
  certificate's fingerprint, names and `not_after`, `generation`,
  `observed_generation`, `conditions` (JSON), `updated_by`, `updated_at`.
- `PUT /v1/platform/https` validates and stores the desired state, bumps
  `generation`, writes the audit record and returns 202. It applies
  nothing. The HTTPS reconciler (decision 5) applies it.
- Conditions on the setting: `Ready` (everything below is serving),
  `CertificatesReady`, `GatewayReady`, `AppsReady` (step 4, the
  DataPlane; added in T006), `IdentityReady`, `ConsoleListening`; each
  with a reason and message. Plus
  `SingleNodeEndpoints` (spec 16: more than one Node, names point at one)
  and `PublicDNSName` (spec 2: the address name depends on sslip.io and
  the address), both informational.
- **Valid combinations:** `localhost` with no source; `addressName` with
  `internalCA`; `ownDomain` with any of the three. Anything else is a 400
  naming the rule.
- Going back to `localhost` is allowed. The certificates and listeners are
  removed, and the issuer goes back to the http one.

### 5. The HTTPS reconciler (`core/reconcile/https.go`)

On a change of generation, and every re-ensure interval:

1. Issuer for the source (decision 2).
2. The three Certificates (decision 3); waits for `Ready`.
3. Gateway listeners and routes (decision 7).
4. OpenChoreo's DataPlane `gateway.ingress.external.https` (decision 8).
5. Identity: issuer and redirect URIs (decision 10).
6. Writes conditions and `observed_generation`. A step that fails sets its
   condition and the loop retries; nothing later runs on a failed step.

Idempotent: a pass with nothing changed applies nothing (server-side
apply with no drift stores nothing, as `EnsureGateway` already does).

**Certificate status** (spec 6): each pass reads the three Certificates'
`notBefore`, `notAfter`, `renewalTime` and conditions (and the imported
one's dates) into `CertificateStatus`. Conditions: `Ready`, `Renewing`,
`RenewalFailed`, `Expiring` (under 21 days and not renewing), `Expired`.
A change of condition emits one event (`CertificateRenewed`,
`CertificateRenewalFailed`, `CertificateExpiring`, `CertificateExpired`) on
the existing event bus, which spec 024's alert rules match by reason.

**How a failure shows in cert-manager 1.21.2** (T003), so `RenewalFailed`
reads two shapes:
- **The CA refuses** (an order or a validation fails): the Certificate has
  `Issuing=False`, reason `Failed`, `lastFailureTime` and
  `failedIssuanceAttempts`; cert-manager retries with back-off.
- **The DNS provider refuses** (a wrong or revoked token): nothing fails.
  The Certificate stays `Issuing=True` while its Challenge stays `pending`
  with `status.reason` (`DNS update failed: dns: bad authentication`), and
  retries without end. `RenewalFailed` is set when issuance has run over
  10 minutes and a Challenge carries a reason; the message is that reason.
  Fixing the credential lets the same renewal finish with no one acting
  (T003: about a minute).

**As built in T009** (`core/reconcile/https.go`):
- **On the engine**, one ref (`reconcile.HTTPSRef`). A change through the
  API or setup wakes it (`HTTPSSettings.OnChange`), and so does the
  engine's start. It **applies** on a new generation, after a pass that
  didn't finish, and every re-ensure interval (`SERENDIP_REENSURE_INTERVAL`,
  5 min); on the resyncs between (30 s) it **only reads** the certificates
  (RP-316), so a pass with nothing changed calls no provider's apply and
  writes no status. A certificate the steps need that stops being served
  makes that pass apply at once.
- **Order:** what setup staged (`WriteStaged`), then the issuer, the
  certificates, **the console's TLS listener** (a step the list above left
  out: it needs the console's key pair, and nothing reaches it before the
  gateway passes D through), the gateway, apps, identity. A step that
  isn't ready sets its condition; the later ones are `Unknown`, reason
  `Waiting`; `Ready` names the first step that isn't (its reason is that
  step's condition type).
- **Leftovers go last**, once every step is ready, once per generation: D's
  certificates when HTTPS is off or the key pair is uploaded,
  `HTTPSSettings.RemoveOrphans` (the uploaded key pair with no record, the
  DNS credentials when the source doesn't read them; under the change
  lock, never what's staged). So going back to `localhost` asks each step
  to undo (the gateway gets the zero `GatewayTLS`, apps and identity `""`)
  before anything is deleted.
- **The later steps are small interfaces in core:** `GatewayHTTPS`
  (`GatewayProvider.EnsureHTTPS`), `ApplicationHTTPS`, `IdentityHTTPS`
  (answers the issuer now current, kept as `Status.Issuer`), `ConsoleTLS`.
  `serendipd` wires the gateway (a lazy handle, `ProviderNotReady` until
  the gateway's setup) and the Certificates provider; apps, identity and
  the console listener are nil until T010–T012, which with HTTPS on is
  `NotSupported`, and with it off has nothing to undo. Each answers within
  the engine's 10 s bound: a long rollout runs in the background and
  answers not ready. The gateway needs the console's backend
  (`ConsoleBackend`; `ConsoleBackendUnknown` without it), wired with T010.
- **The agent channel's certificate** is in the reconciler
  (`AgentChannel`: an IP or a name; the internal CA whatever the setting,
  HTTPS off included). It doesn't hold the other steps up. T013 wires the
  address.
- **Missing material (RP-314):** ACME credentials named but not stored
  (`CertificateMaterial.HasMaterial`, added) stop the step with
  `CredentialsMissing` before the issuer is applied; an uploaded key pair
  missing is `KeyPairMissing`, and one whose fingerprint isn't the record's
  is `KeyPairNotOnRecord` (RP-315). Both messages send the person to
  Settings › Domain and certificates.
- **Events aren't on `core/event`'s bus**, which carries only the store's
  created/updated/deleted events, and alert rules match condition types,
  not event reasons. As spec 031 did for `NodeUnhealthy`: the four events
  are logged once per change (a renewal is a new fingerprint where one was
  served; the others a condition turning True), the status write that
  carries the change is the audited record, and **a new platform-wide alert
  condition, `certificateHealth`**, fires while any served certificate has
  `RenewalFailed`, `Expiring` or `Expired` True (spec criterion 8). The
  console's rule form gets it in T016.
- `Expiring` is under 21 days left, not renewing, **and the renewal due**
  (its renewal time passed, or it has none, as an upload): a short-lived
  certificate has under 21 days left well before it's due. An ended
  certificate is `Ready` False whatever the provider says. A renewal event
  needs the same names: a certificate issued again for a new domain isn't
  one. `SingleNodeEndpoints` counts joined and draining Nodes;
  `PublicDNSName` is True for an address name.
- The identity issuer the step answers is also kept in memory, so a status
  write that failed after a switch never hands identity a stale `previous`.

### 6. The Certificates capability in core (constitution 1, 2)

- `core/reconcile/certificates.go`:
  ```go
  type CertificateProvider interface {
      EnsureIssuer(ctx context.Context, spec IssuerSpec) error
      EnsureCertificate(ctx context.Context, spec CertificateSpec) error
      RemoveCertificate(ctx context.Context, name string) error
      Certificate(ctx context.Context, name string) (resource.CertificateStatus, error)
      SecretRef(name string) SecretRef // where the served key pair is
      CACertificate(ctx context.Context) ([]byte, error)
  }
  ```
  `IssuerSpec` names the source with neutral fields (`ACME{Directory,
  Email, DNS{Provider, CredentialsSecret, Extra map[string]string}}`,
  `Imported{SecretName}`). No product name in `core/`.
- **As built in T006** (`core/reconcile/certificates.go`):
  - `Certificate` answers a `CertificateObservation` (dates, fingerprint,
    `Ready`, `Issuing` and since when, the CA's last failure, a pending
    challenge's reason), not `resource.CertificateStatus`: the HTTPS
    reconciler turns it into the status and its conditions, so the rules
    (decision 5) live in core.
  - Two more interfaces: `CertificateMaterial` (`PutKeyPair`,
    `PutDNSCredentials`, `RemoveSecret`: the only way secrets reach their
    Secrets) and `DNSValidator` (`DNSProviders`, `CheckDNSCredentials`,
    with `ErrDNSCheckUnsupported`). DNS providers are opaque names in core:
    the provider lists them with their fields (`DNSProviderInfo`), and
    `ValidateDNSProvider` checks a setting against that list. The
    settings' `Extra` is `Settings`.
  - The address name's zone isn't named in core: `resource.AddressName`
    takes it as an argument (IPv4 only, since an IPv6 name's dashes can
    start a label).
  - The imported source has no Certificate objects: the uploaded key pair
    (`resource.CertificateImportedKeyPair`) serves both names, and its
    status comes from the stored record.
- `providers/certificates/certmanager/`: the implementation, registered in
  the provider registry for the Certificates capability, with
  `VERSIONS.md` (cert-manager 1.21.2, the CRD versions) and
  `requirements` (none beyond cert-manager, which the application
  platform already installs; RP-302 notes the coupling). The Cloudflare
  token check (decision 1's check) lives here too, behind a neutral
  `CheckDNSCredentials`.
- Spec 036's `providers/secrets/openbao/tls.go` keeps applying its own CA
  objects; the new provider reads that CA, it doesn't re-own it.

### 7. Gateway: 80, 443 and the console's passthrough (spec 7, 9)

In `providers/gateway/kgateway`, `EnsureHTTPS(ctx, GatewayTLS)` (a new
method on the gateway interface in `core/reconcile/gateway.go`):

- **Listeners** on the existing Gateway:
  - `https`: HTTPS, port 443, hostname `*.D`, Terminate,
    `certificateRefs` to `serendip-wildcard` (a ReferenceGrant if the
    Gateway's namespace differs), `allowedRoutes` as today.
  - `console`: TLS, port 443, hostname `D`, Passthrough, routes from the
    gateway's own namespace only.
  - `http`: HTTP, port 80, `allowedRoutes.namespaces.from: Same`, so only
    Serendip's redirect HTTPRoute (`/` → `https`, 301) attaches. **Apps'
    routes can't attach to port 80**, so no app is served in clear (an app
    route's longer path would otherwise win over the redirect).
  - The old `http` listener on 30080 stays only in `localhost` mode.
- **The console's backend:** a TLSRoute for `D` to a Service without a
  selector, `serendip-console`, and an EndpointSlice with the primary
  Node's address and `serendipd`'s TLS port (`SERENDIP_TLS_ADDR`, default
  `:8443`). On kind the address is Docker's host gateway,
  `192.168.65.254` (T001).
- **Service type:** `LoadBalancer` on K3s (ServiceLB, ports 80 and 443 on
  every node, RP-303); `NodePort` with 80→30080 and 443→30443 on kind
  (`SERENDIP_GATEWAY_SERVICE=NodePort`), the kind cluster mapping host 80
  and 443 to them.
- **HSTS:** `Strict-Transport-Security: max-age=31536000` on `identity.D`
  and the console, without `includeSubDomains` or preload.
- **Fallback if T001 finds passthrough doesn't work beside the wildcard:**
  Envoy terminates `D` too, with `serendip-console`, and re-encrypts to
  `serendipd` (BackendTLSPolicy, Standard in Gateway API 1.6.1, kgateway
  support unconfirmed). If neither works, the plan comes back to the user
  before T010: the console would need its own port (a spec change).

**As built in T010** (`providers/gateway/kgateway/https.go`,
`cmd/serendipd/https.go`; evidence in `testdata/t010-*`):
- **The console's backend is found, not configured.** Core's option
  became a lookup, `ConsoleBackend func(ctx) (ConsoleBackend, error)`,
  asked on each applying pass. serendipd answers with
  `SERENDIP_CONSOLE_BACKEND_ADDR` (an IP) if it's set. Otherwise it uses
  the cluster Node that has one of this machine's addresses (InternalIP
  first), on the port of `SERENDIP_TLS_ADDR`. If neither gives an answer,
  the step is `ConsoleBackendUnknown` and the message says why. kind needs
  the override, `192.168.65.254`: its node is a container, not this
  machine.
- **Service type:** `SERENDIP_GATEWAY_SERVICE`, `LoadBalancer` by default
  or `NodePort`. 443's node port is `SERENDIP_GATEWAY_TLS_NODE_PORT`
  (default 30443; it must differ from 80's). With HTTPS off the Service
  stays as it was before spec 034: a NodePort with 80 alone. With a
  LoadBalancer, the gateway counts as ready only once the Service has an
  address. On K3s, kgateway reported Programmed while ServiceLB's pods were
  still starting, and port 80 refused connections for 1m24s
  (`testdata/t010-k3s.txt`).
- **The redirect** is an HTTPRoute on the `http` listener for `D` and
  `*.D` alone (301 to https, the path and query kept). Any other name on 80
  gets 404.
- **The ReferenceGrant** lives in the wildcard key pair's namespace. It is
  labelled `gateway.serendip.dev/grant` and found by that label, so it
  follows the key pair and goes when HTTPS goes off.
- **The order:**
  - When turning on: the grant, the console's Service, EndpointSlice and
    TLSRoute, the redirect, then the listeners.
  - When turning off: the listeners first, then the removals. The
    removals run once a process, not on every re-ensure.
- An EndpointSlice's `addressType` can't change, so the slice is removed
  and made again when the console's address changes between IPv4 and
  IPv6.
- **`EnsureHTTPS` doesn't wait.** It is ready when, for the current
  generation:
  - the Gateway is Programmed;
  - each listener is Accepted, ResolvedRefs and Programmed, and not
    Conflicted;
  - with HTTPS on, the TLSRoute and the redirect are Accepted and
    ResolvedRefs, plus the LoadBalancer's address.
- **`EnsureGateway` keeps the shape `EnsureHTTPS` last set.** Both take
  one apply lock, and a wait for it honours the caller's context. After a
  restart, a Gateway that already has the console's listener is left as it
  is until the HTTPS reconciler reaches its gateway step (RP-318).
  Verified live: the Gateway's resourceVersion didn't move across a
  restart.
- **HSTS isn't the gateway's.** Envoy can't add a header to passthrough
  TLS, because it never sees the HTTP inside. So the console's HSTS comes
  from serendipd's TLS listener (T011). Identity's route belongs to the
  identity provider, so `identity.D` gets HSTS from a
  ResponseHeaderModifier on that route when it moves to `https` (T012).
  Apps get none, as planned. (T012 left it out; T021 added it, found
  while writing `gateway.md`: `testdata/t021-hsts.txt`.)
- **Each switch rolls the Envoy proxy** (Service ports): a few seconds of
  503s (RP-317).

### 8. Apps (spec 9)

`EnsureDataPlane` gains `https: {listenerName: https, port: 443, host: D}`
and drops `http` once HTTPS is on (the route's hostnames are built from
both, and the port-80 listener refuses app routes anyway). Reported URLs
become `https://<env>-<org>.D/<component>-<port>`.

**What T002 found** (OpenChoreo 1.3.1, `testdata/t002-*`):
- **`externalURLs.https` is reported** (`scheme: https`, `host:
  <env>-<org>.D`, `port: 443`, the path) once the DataPlane has only the
  https block, and the route's hostname moves to `<env>-<org>.D`. The
  provider reads only `externalURLs.http` today, so with https on a
  Deployment stays "waiting for the external URL" (seen); T010 reads
  `https` first, then `http`.
- **`listenerName` doesn't reach the route:** the HTTPRoute's parentRef
  has no `sectionName`, so the route attaches to every listener that
  admits it. With port 80 as today (`from: All`) the app answered **200 in
  clear on port 80** beside 200 over HTTPS. With decision 7's port 80
  (`from: Same`) the same route is `Accepted` through `https` only, port 80
  has no app route attached and answers 404 for it. So `from: Same` on
  port 80 is what keeps apps off plain HTTP, not just the redirect's
  order; T010 tests it.
- Identity's HTTPRoute (`serendip-identity`) is on port 80 today and loses
  it under `from: Same`: it moves to the `https` listener with the issuer
  (decision 10), and `http://identity.D` gets the redirect.

**As built in T010** (`providers/application/openchoreo/dataplane.go`,
`provider.go`):
- **`EnsureDataPlane` became `openchoreo.DataPlane`.** `Ensure` is the
  foundations loop's call, with the gateway's endpoint. `EnsureAppsHTTPS`
  is the HTTPS reconciler's (`reconcile.ApplicationHTTPS`). With a domain,
  the DataPlane has the https block alone (`{listenerName: https, port:
  443, host: D}`); without one, the http block as before. It's ready once
  the DataPlane's `status.observedGeneration` reaches its generation.
- **The same keep-and-restart rule as the gateway's** (RP-318): `Ensure`
  keeps the domain last set, and after a restart it leaves a DataPlane
  with the https block alone until it's told. Verified live: the
  generation held across a restart.
- **URLs:** the provider reads `invokeURL`, then `externalURLs.https` with
  a host, then `externalURLs.http`. On `serendip-t034`, the app answered
  200 at `https://<env>-<org>.t034.test/…` and `http://` got 301. Serendip
  reported the https URL 10–20 s after the switch, and the http one 12–22 s
  after switching back.
- **Each switch rolls every app once.** OpenChoreo hashes the DataPlane
  into app pod templates (RP-317).

### 9. The agent channel (spec 10; RP-170, RP-175, RP-179)

- **Always TLS**, whatever the domain, from the internal CA:
  `serendip-agent-channel` names the IP in `SERENDIP_AGENT_ADDR`. Until
  the certificate exists (a fresh install before setup), the channel
  doesn't listen and `GET /v1/readiness` says why.
- **The printed command pins the server's key:**
  `curl -fsSL --insecure --pinnedpubkey 'sha256//<base64 SPKI>'
  https://<addr>/agent/install.sh | sudo sh -s -- <code>`. curl checks the
  pin even with `--insecure` (confirmed in T001 on curl 8.5.0), so nothing is
  read before the key matches. `--insecure` only drops the chain check the
  pin replaces; docs say so (RP-304).
- **The install script carries the CA** (embedded, and its SHA-256), the
  agent stores it as its trust root for the channel and never trusts the
  system roots for it. Every later call verifies the chain and the IP.
- **Agents joined before** (spec 10): the channel sniffs the first byte
  of each connection (`0x16` is TLS) and keeps answering plain HTTP **only
  for the node routes with a node credential**, never the install script,
  downloads or redemption. A new agent build talking plain HTTP asks
  `GET /agent/v1/ca` with its credential, stores the CA and switches to
  `https://`. Each Node records when it first used TLS; once every Node
  has, plain HTTP is refused on the channel for good and an event says so.
  The one CA fetch over plain HTTP is a trust-on-first-use (RP-305).
- The agent binary itself is replaced as now (the operator, or a re-run of
  the install script); `serendip node list` shows each Node's channel as
  `tls` or `plain`.

**As built in T013** (`cmd/serendipd/agenttls.go`, `api/agent_channel.go`,
`api/node_handler.go`, `agent/install/`, `agent/client/agent.go`,
`agent/run/state.go`, `cmd/serendip-agent/resident.go`):
- **`SERENDIP_AGENT_ADDR` must name a host.** The certificate names it (an
  IP SAN, or a DNS SAN for a name), so `0.0.0.0`, `::`, `:8089` and a zoned
  address stop `serendipd` at startup; before, they printed a command with a
  placeholder. The HTTPS reconciler gets the host as `AgentChannel`.
- **The listener** is bound at startup, as before, and serves only once it
  has resumed and read a key pair: `serendipd` reads `serendip-agent-channel`
  every 30 s (as the console's, RP-322), checks it names the host and
  verifies against the first certificate in the internal CA's Secret, and
  serves it. A pair that later can't be read stays served; an ended one stays
  served but isn't ready and prints no pin. Without a cluster the port is
  closed at once. The readiness is a new `agentChannel` entry in `GET
  /v1/readiness` (`Starting`, `NoCluster`, `CertificateNotIssued`,
  `KeyPairInvalid`, `ReadFailed`, `CertificateExpired`, `Serving`).
- **One port:** each connection's first byte, read on its own goroutine
  within 10 s, picks TLS (`0x16`) or plain HTTP; TLS 1.2 and up, HTTP/1.1
  only. Over plain HTTP the API serves only `/v1/agent/nodes/…` with a
  `Bearer snode_…` token (the cleaned path); everything else is a 403 "TLS
  required" read unseen, so a code an older agent sends in the clear isn't
  spent.
- **The printed command** is built only from checked parts (the address
  through `install.CheckServer`, the pin as base64 of 32 bytes); without a
  served key pair there's no command, and the note sends the person to the
  readiness entry.
- **The install script** re-encodes the CA from its parsed certificate into
  a quoted heredoc, downloads with `curl --proto '=https' --cacert` (curl is
  required; the wget fallback is gone), and runs `serendip-agent join …
  --ca-file … --ca-sha256 …`. `join` takes https only and checks the CA's
  SHA-256 (of its DER, as `GET /v1/platform/https/ca` gives it) before it
  sends anything. The agent keeps the CA in `ca.pem` (0600) and trusts it
  alone, without a proxy or redirects.
- **Not done here:** `GET /agent/v1/ca`, the switch of agents joined before,
  and closing plain HTTP are T014.

**As built in T014** (`api/agent_channel_plain.go`,
`core/store/sqlite/agentchannel.go`, migration `0020_agent_channel.sql`,
`cmd/serendip-agent/move.go`):
- **The CA is a node route, `GET /v1/agent/nodes/{id}/ca`**, not the plan's
  `/agent/v1/ca`: under `/v1/agent/nodes/` it goes through the middleware,
  the authorizing mux (`serendip/nodes/agent/ca/read`, which Node Agent
  holds) and `nodeGate`, so only the Node's own credential reads it, and
  `plainServed` needs no exception. It answers `{server, ca, caSha256}`:
  the `https://` address from `SERENDIP_AGENT_ADDR` (the name the
  certificate holds, which may differ from the address an older agent
  stored) and the internal CA; 503 without a certificate or a host.
- **Each Node's first TLS use is `status.agentTlsSince`**, not a SQL column:
  a heartbeat or report over TLS sets it inside its own Node write (audited
  like the rest of the status; the write happens even within the
  heartbeat's 5-minute quiet window), and a redemption sets it, since it's
  TLS only. Reading the CA records nothing.
- **Closing:** `sqlite.ClosePlainAgentChannel` checks, in one transaction,
  that no live credential (not revoked, its Node neither Rejected nor
  Removed) belongs to a Node without `agentTlsSince`, then writes the
  one-row `agent_channel` table and an `AgentChannel` audit row as the call
  that found nothing left. It runs at a Node's first TLS use (which waits
  for a check in progress) and at most once a minute on other TLS
  heartbeats, so a plain Node removed meanwhile is noticed. Closed is read
  at startup and kept; plain HTTP is then a 403 naming the fix (a new
  invitation's command). The "event" is `serendipd`'s log line with the
  audit row, as T009's are; while open, the log names the Nodes keeping it
  open when that list changes and daily.
- **The agent's move** lives in `cmd/serendip-agent` (agent/install's tests
  import agent/run, so agent/run can't use install's checks). `run` on an
  `http://` state wraps the client (`moving`): it asks for the CA, checks
  the address (`install.CheckServer`) and the CA (`install.CACertificate`),
  makes one call over TLS with the credential trusting that CA alone,
  saves the state, then swaps the client; it retries every 5 minutes,
  logging a failure once per reason. `join`, run again by the install
  script on an `http://` state, moves with the script's CA instead of
  redeeming (no trust on first use); a 401 there joins again with the code.
  `run` never replaces a state `join` already moved.
- **`serendip node list`** shows `<phase>, channel tls|plain`; a Rejected or
  Removed Node shows its phase only.

### 10. Identity over HTTPS (spec 5, 8)

- The issuer becomes `https://identity.D` (`thunderid.Issuer` gains the
  scheme and drops the port at 443); `SERENDIP_IDENTITY_ISSUER` still
  overrides. ThunderID's `publicUrl` and its sign-in page's scheme follow
  through the chart values, then a rollout. T004 finds the exact keys and
  what else checks `iss` (OpenChoreo's API, the CLI's stored issuer).
- **Redirect URIs registered by `serendipd`** with the existing
  `UpdateClient` (ADR 0015's channel): `https://D/auth/callback` and the
  logout URI, beside the loopback ones. Replaces the manual step in
  `identity.md`.
- `serendipd`'s verifier switches its expected issuer when the identity
  step is done; tokens with the old `iss` are refused, so people sign in
  again once (RP-306). JWKS keeps coming through the port-forward
  (`JWKSProxyURL`), so `serendipd` never depends on resolving `D`.

**What T004 found** (ThunderID 1.0.1 on `serendip-t034`, `testdata/t004-*`):
- **One chart value is enough:** `configuration.server.publicUrl`. It sets
  `iss`, every discovery endpoint, the sign-in page's scheme and host
  (`gate_client` defaults them from the public URL, and `gate-config.js`
  follows), and the admin console's resource identifier. `jwt.issuer`
  stays empty, `httpOnly: true` stays (Envoy terminates TLS), and `helm
  upgrade` restarts the pod by itself (a config checksum). authorize
  redirects to `https://identity.D:443/gate/signin` (an explicit default
  port, same origin). ThunderID sends no HSTS: decision 7's gateway header
  is needed.
- **The `CONSOLE` client keeps its install-time redirect URI**
  (`<public URL at install>/console`; the shipped bootstrap is imported
  once, and an upgrade with a restart left it unchanged). `serendipd`'s management sign-in sends `<issuer>/console`, so
  after the switch ThunderID refuses it ("Invalid redirect URI") while the
  old URI keeps working. Seen live: the directory fell back to signed-in
  principals, and `UpdateClient` would fail the same way. **So the identity
  step, before it changes `publicUrl`,** signs in with the redirect under
  the current issuer and adds `<new issuer>/console` to `CONSOLE` (and
  `https://D/auth/callback` to `serendip`) through `UpdateClient`; then it
  switches the chart; the management sign-in tries `<issuer>/console`
  first, then the previous issuer's (known from the stored setting).
  Going back to `localhost` works the same way in reverse. T012 tests both.
- **Tokens under the old issuer stop working everywhere:** ThunderID's
  userinfo answers 401 `invalid_token`, its token exchange refuses the
  subject token ("issuer is not registered as a trusted token exchange
  issuer"), and a refresh token minted under the https issuer was
  `invalid_grant` back under the old one (the other direction wasn't
  tried; T012's live check does it). So console sessions and CLI sessions don't carry over:
  everyone signs in once (RP-306, confirmed).
- **What checks `iss`:** `serendipd`'s verifier (exact match; live: before
  the switch the new token got 401, after `serendipd` took the https issuer
  the old one did), the console's relying party (discovery's issuer and
  the ID token, through the back channel), the token router with
  `SERENDIP_AGENT_ISSUERS` (an agent issuer may not equal the people's),
  ThunderID itself (above), and the CLI (discovery's issuer must equal the
  one `serendipd` names, endpoints on its origin; `confirmIssuer` asks again
  for a changed issuer, `--yes` skips it). **OpenChoreo's API doesn't:**
  its chart runs with `security.enabled: false` and Serendip talks to the
  Kubernetes API; only the deferred occ escape hatch would set its
  `security.oidc.issuer`. People are keyed by `sub`, so role assignments
  don't depend on the issuer; agents use their issuer's alias.
- `SERENDIP_IDENTITY_ISSUER` already moves the chart value and serendipd's
  own HTTPRoute hostname; that route has no `sectionName`, which decision
  7's port 80 (`from: Same`) handles as for apps (T002).

**As built in T012** (`providers/identity/thunderid/https.go`,
`cmd/serendipd/wiring.go`, `api/console.go`; evidence in `testdata/t012-*`):
- **`thunderid.HTTPS` is the identity step.** It answers at once. A switch
  runs in the background, in four steps:
  1. Sign in to the management API under the issuer served now (then the
     previous one, then the new one), and add `<new issuer>/console` to
     `CONSOLE` and `https://D/auth/callback` and `https://D/` to `serendip`.
  2. Give the chart the new `publicUrl` (skipped if the release has it).
  3. Move the route's hostname, and `serendipd`'s verifier (with the
     registry and the authenticator), both console logins and the
     directory (`Use`).
  4. Remove what the previous HTTPS domain registered.

  While it runs the step answers `Switching` with the phase. A failure is
  `SwitchFailed` with its message, tried again after a minute. A change of
  setting mid-switch waits for it.
- **The probe:** ThunderID's `CONSOLE` application takes a PUT with an added
  redirect, in the `serendip` client's shape, and a management sign-in with
  it works before the chart moves.
- `thunderid.Issuer(ep, override, domain)`. With the override set the
  issuer never moves, and only the console's URIs follow the domain.
- **Removal, beyond "only adds":** once sign-in has moved, the previous
  domain's `https://identity.<old>/console`, `https://<old>/auth/callback`
  and `https://<old>/` are removed, so whoever gets a given-up domain later
  can't receive sign-in codes. The install's URIs and loopback's are never
  removed. A removal that fails is retried on a later pass (RP-323).
- **At start,** identity's setup reads the release's `publicUrl` (`helm
  get values`). An https one is kept, with its domain, since only a switch
  moves it: a restart doesn't restart ThunderID or sign anyone out, and the
  console's login over TLS is back at setup. Live: the same pod, and the
  login over TLS 17 s after start.
- **The console's login over TLS** is a second relying party
  (`Console.TLSLogin`: callback `https://D/auth/callback`, post-logout
  `https://D/`), picked by the connection, as cookies are. A refresh uses
  either.
- **The foundations loop** re-ensures the route under the current issuer,
  under the lock the switch's step 3 holds, so it never puts the old
  hostname back.
- **The plain console's URIs** are added by `serendipd` when the check
  finds them missing, which replaces identity.md's manual step.
- **The restore** installs the install's issuer, as before; the HTTPS
  reconciler moves sign-in once the store is back.
- **Live on `serendip-t034`:**
  - **On:** sign-in moved in 8 s; the step reported it at the next resync.
  - **Tokens:** token A (the old issuer) was refused, token B taken, and a
    refresh token from the old issuer was `invalid_grant` at the new one
    (RP-306, both directions now).
  - **Directory and console:** the directory answered `live`, and the
    console signed in through `https://t034.test` as a browser does.
  - **Off:** back in 7 s. `t034.test`'s URIs were removed, sign-in through
    port 80 worked again, and the directory answered `live`.
  - **On again:** 25 s, with the certificates issued again.
  - **Restart:** the same ThunderID pod.

### 11. `serendipd`'s console listener (spec 7, 11)

- A second listener on `SERENDIP_TLS_ADDR` (default `:8443`), opened only
  when the setting isn't `localhost`, serving the same handler with
  `serendip-console`'s key pair. `GetCertificate` returns the current pair;
  a watcher reloads it within a minute of the Secret changing (as
  `secretfiles` does for OpenBao), so renewal needs no restart and keeps
  sessions (spec 5).
- **Origins:** the console accepts both `http://127.0.0.1:8088` (loopback)
  and `https://D`; the CSRF Origin check matches either exactly.
- **The session cookie** on the TLS listener is `__Host-serendip_session`:
  `Secure`, host-only, `Path=/`. The prefix stops an app on `<env>-<org>.D`
  (same site as `D`) from planting a cookie that shadows it (RP-307).
  Loopback keeps `serendip_session` without `Secure`.
- **Loopback stays plain HTTP and is never offered to other machines**
  (criterion 13). `SERENDIP_ADDR` must stay a loopback address while the
  TLS listener is on; startup refuses otherwise.
- **RP-294:** once the TLS listener is on, `GET /v1/setup` answers
  `version` on loopback only.

**As built in T011** (`cmd/serendipd/consoletls.go`, `api/console.go`;
evidence in `testdata/t011-*`):
- **One handler, two listeners.** The console tells them apart by the
  connection (`r.TLS != nil`): the plain listener never serves TLS.
  - Each listener takes its own origin: `Origin` on the plain one,
    `https://D` on the TLS one (`Console.SetTLSOrigin`). So together the
    Origin check takes exactly the two.
  - A request over TLS with another `Host` (the address, `:8443`) is
    redirected to `https://D`. While the listener closes (no TLS origin),
    browser routes answer 503.
- **Cookies:** over TLS, `__Host-serendip_session` and also
  `__Host-serendip_login` (its path becomes `/`, which the prefix needs),
  so a planted pre-login cookie can't log a browser into someone else's
  account either. Each listener reads only its own names (RP-307).
- **The key pair** is read from its Secret at the reconciler's `SecretRef`
  (`reconcile.HTTPSKeyPair`), checked to name `D`, and served through
  `GetCertificate`.
  - It's read again every 30 s and parsed only on a new resourceVersion
    (RP-322). A missing or wrong pair leaves the served one in place,
    logged once.
  - Live, a renewal was served 13 s after cert-manager rewrote the Secret,
    with no restart.
  - A listener whose Serve ends on its own is opened again by that watcher,
    or by the reconciler's next pass.
- **HSTS** (`max-age=31536000`) on every answer over TLS, from the API's
  top handler. The listener also has a TLS 1.2 minimum and no curve
  preferences (hardening backlog H2), and offers HTTP/2.
- **At startup** the stored setting is served before the engine's first
  pass, so a restore's review or a slow start doesn't take the console off
  `D`. It retries with backoff, and stands back once the reconciler has
  asked. Live: served about 1 s after a restart.
- **The loopback rule is checked three times:**
  - A change that turns HTTPS on is refused (400) while `SERENDIP_ADDR`
    isn't loopback. This is `HTTPSSettingsOptions.CanServe`, so it covers
    setup's confirm too. Turning HTTPS off is always taken.
  - With a cluster wired, startup refuses with the stored setting on.
  - The console step answers `PlainListenerNotLoopback`.
- **RP-294:** nothing that came over TLS counts as this machine. On kind,
  Docker Desktop delivers the gateway's connections from 127.0.0.1.
- **The TLS port binds every interface by default** (RP-320). The test bed
  sets `SERENDIP_TLS_ADDR=127.0.0.1:8443`.
- **The sign-in limit is one shared bucket over TLS** (RP-321): PROXY
  protocol v2 is deferred until T019 shows Envoy sees real client
  addresses.
- **Notification links** follow the console to `https://D`
  (`DeliveryOptions.ConsoleURL` is now a function).
- **Not here:**
  - Signing in through `https://D` is T012's. The console's login still
    sends the loopback callback as its redirect URI, so the login client
    needs the request's origin.
  - MCP's resource metadata still names the loopback origin (T015).

### 12. Trust for the CLI, MCP and browsers (spec 12; criteria 1, 15)

- `GET /v1/platform/https/ca` (no sign-in, both listeners) returns the CA
  certificate (PEM) and its SHA-256 for `internalCA`.
- **`serendip login --server https://D`:** if the chain doesn't verify with
  the system roots, the CLI shows the root's SHA-256 and asks once
  (`--ca-sha256` for scripts); the CA is stored beside the CLI config and
  used as the only extra root for that server. A different root later is
  refused, naming both fingerprints and `serendip login --reset-trust`.
  No flag turns verification off. MCP (`serendip mcp`) uses the same
  config.
- **Browsers:** the console's settings page and the wizard's last page
  offer the CA download with steps for Windows, macOS, Linux (Firefox
  separately), Android and iOS, and the fingerprint to compare.
- **As built in T015** (`cmd/serendip/trust.go`):
  - **Finding the root.** It's the chain's last certificate when that's a
    self-signed CA. Otherwise it's the server's `GET /v1/platform/https/ca`,
    asked over a connection whose only root is the leaf just seen. Either
    must verify the chain for the name on its own. The console sends its
    leaf alone (seen on the bed), so in practice it's the CA route. No code
    in the CLI sets `InsecureSkipVerify`, and a test reads its sources to
    keep it so.
  - **Keeping it.** The root goes in `trusted-roots.json` beside
    `credentials.json` (owner-only), keyed by host (any port). It verifies the
    server's host and the names under it only, so sign-in at `identity.D`
    is covered. A `VerifyConnection` refuses a chain to it for any other
    name. Every command, `serendip mcp` and the watcher's long poll use it.
  - **Flags.** `--yes` never trusts a root. `--ca-sha256` trusts it
    without asking (colons and either case accepted) and refuses any other.
    Both it and `--reset-trust` are refused for an http server.
  - **A different root later** is refused by every command, by MCP and by
    login, naming both SHA-256s and `serendip login --reset-trust`. For a
    name under the server, the server's CA route is asked through the
    certificate the server presents. When the new root can't be found, the
    message names the kept root and the certificate's issuer.
  - **`serendip https ca [--out FILE] [--json]`** is the CLI's own command,
    not a catalogue operation, since its route is outside `/v1`'s route
    table. It works out the SHA-256 itself.
  - **The RFC 9728 document and `/mcp`'s challenge** name the listener's
    origin (`https://D` over TLS; T011's note), so login to `https://D`
    accepts the document.
  - **Not done:** on the node, the CLI over `http://127.0.0.1:8088` can't
    verify an https issuer from the internal CA (RP-327). Use `--server
    https://D` or an API key there. The first yes is trust on first use
    (RP-326).

### 13. API, RBAC, audit, MCP (spec 16; constitution 7, 8)

| Route | Who |
|---|---|
| `GET /v1/platform/https` | Reader at `/` |
| `PUT /v1/platform/https` | Owner or Contributor at `/` |
| `POST /v1/platform/https/check` | Owner or Contributor at `/` |
| `GET /v1/platform/https/ca` | anyone |
| `GET /v1/platform/certificates` | Reader at `/` |
| `PUT /v1/platform/certificates/imported` | Owner or Contributor at `/` |
| `DELETE /v1/platform/certificates/imported` | Owner or Contributor at `/`; refused while the source is `imported` |

- New actions in the built-in catalogue:
  `Serendip/platform/https/read`, `/write`;
  `Serendip/platform/certificates/read`, `/write` (Azure analogue: App
  Service's `Microsoft.Web/certificates/*` and
  `Microsoft.Web/sites/hostNameBindings/*`).
- Every PUT and DELETE writes an audit record (actor, interface, diff with
  secrets as `"<set>"`). No approval: none of these is in constitution 5's
  destructive list.
- **CLI:** `serendip https show | set | check | ca [--out FILE]`,
  `serendip certificates list | import --cert F --key F | remove`.
- **MCP:** `https_show`, `https_check`, `certificates_list` (read);
  `https_set`, `certificate_import`, `certificate_remove` (writes, under the
  agent guardrails like other MCP writes). A key file is read by the CLI
  locally and sent in the request body; it's never an MCP argument (the key
  would sit in the model's context), so MCP's import takes a path on the
  CLI's machine.
- **As built in T008:**
  - **Removing the uploaded certificate needs an Approval** after all:
    constitution 5 and the API's rule (every DELETE route records one) win
    over "No approval" above. The authorizer decides it by policy and the
    store records it, Executed, in the delete's transaction, naming the
    certificate by its SHA-256. It's a person's only (`personOnly`): an
    agent gets a plain 403 and can't ask for an approval.
  - Action names are lower-case like the rest of the catalogue
    (`serendip/platform/https/read`, `/write`; `…/certificates/read`,
    `/write`, `/delete`), plus `serendip/platform/https/check/action`: the
    check makes serendipd look names up and fetch the directory, so a
    Reader doesn't get it.
  - Secrets reach their Secrets through `reconcile.HTTPSSettings` (the
    `SecretReconciler.WriteValue` precedent), not the handlers. The client
    never names the credentials Secret (`serendip-acme-dns`, the server's);
    a credential sent back as `"<set>"` keeps the stored one. Audit rows
    name the fields written, as `"<set>"`, and a write of new credentials
    with an unchanged spec is still a change, audited.
  - The wizard's choice is checked by review and stored by confirm in its
    transaction (`SetupChoices.HTTPS`). Its secrets can't be written by a
    setup handler (ADR 0033, Amendment 1), so confirm stages them in memory
    for the HTTPS reconciler (RP-314).
  - The check is `core/httpscheck` (stdlib only; a CAA client of its own,
    RP-313; a guarded directory fetch, RP-312). The CLI and MCP operations
    are in `api/catalog` already (the parity test needs every route);
    T015 adds login trust, `https ca` and MCP's import from a path.
- **As built in T022 (the close's security review):** changing the
  setting and uploading or removing a certificate are an **Owner's at
  `/`** (Contributor's NotActions), not "Owner or Contributor" as the table
  above says. The domain also says where sign-in sends its codes (decision
  10 registers `https://D`'s callback on the public `serendip` client and
  moves the issuer to `https://identity.D`), so a Contributor choosing a
  domain they control could receive an Owner's sign-in. The Azure analogue
  above holds for the gateway, not for sign-in: Entra's app registrations
  take their owner or an Application Administrator. The check stays a
  Contributor's. Changes and uploads stay open to an Owner's assistant
  through MCP (criterion 16), as the AI connection's are; making them a
  person's alone (`personOnly`) was tried and dropped, since it would
  have left `https_set` and `certificate_import` answering only 403.
  Removal stays a person's (T008). Stored DNS credentials are kept only while the provider
  and its settings stay the same (`acmeDNS`'s `host` would otherwise send
  them to a server the changer names); a change of either needs every
  credential again, and one that keeps them replaces only the credentials
  it sends (the provider merges them into the Secret).
- **As built in T015:**
  - **MCP's import** is `serendip mcp`'s own tool, `certificate_import`
    (`catalog.CertificateImportTool`, given through `mcp.Options.Extra`,
    which now applies outside investigate mode). Its arguments are
    `certificateFile`, `keyFile` (absolute paths to regular files) and
    `generation`. `serendip mcp` reads the files, and only if
    `tls.X509KeyPair` takes them as a pair does it send the certificate
    file's certificates and the key file's private key, encoded anew. Text
    around them, headers and any other block stay on the machine. A refusal
    never carries the files' contents. The tool's description asks the
    model to ask the person first, and it's marked destructive (it replaces
    the uploaded pair). `serendipd`'s `/mcp` has no import, and its
    exclusion says why.
  - **`certificate_remove` stays off MCP.** T008 made removal a person's
    (`personOnly`), so an assistant would only ever get a 403. Criterion
    16's "through MCP" holds for changes and uploads, not for removal
    (T022's verification says so).
  - **The CLI's flags** stay as T008's catalogue has them: `certificates
    import --certificate F --key F`, not the plan's `--cert`.

### 14. Setup wizard and console (spec 13)

- **A wizard page "Domain and certificates"** after the packages page: the
  three domain sources and three certificate sources with the recommended
  one labelled (`ownDomain` + `acme` if the person has a domain, otherwise
  `addressName` + `internalCA`), the DNS records to make, **Check** (decision
  1), then the review page lists it. On confirm it's stored like any other
  setting; the reconciler applies it once cert-manager is up. The last page
  shows the new address, the CA download and its fingerprint.
- **`localhost`** is offered as "decide later". The setup code and the
  tunnel work as in spec 033.
- **Console: Settings › Domain and certificates**: the same form, the
  certificates table with conditions, a banner while a certificate is
  `Expiring`, `RenewalFailed` or `Expired`, and the two informational
  conditions.
- **`install.sh`** checks that ports 80, 443 and 8443 are free and its last
  lines mention that HTTPS is set in the wizard.
- **As built in T016:**
  - The wizard page (`ui/src/screens/Setup.tsx`'s `DomainPage`) and the
    settings page (`HTTPSSettings.tsx`) share one form (`HTTPSForm.tsx`).
    The rules are in `lib/https.ts`; only the banner's
    (`lib/certificateBanner.ts`) are in the first load.
  - The settings page shows the setting, its five steps with each reason
    explained, the informational conditions as notices, the DNS records,
    the certificates table (each with its SHA-256 and conditions), the
    uploaded certificate (upload, replace, and remove through its
    approval, refused while it's the source), and the CA with its steps.
  - The form says what a save restarts. A new domain or HTTPS turned on
    restarts every app and the gateway's proxy once and moves sign-in
    (RP-317); certificates alone restart nothing. It saves against the
    generation it opened on, so a change made meanwhile is a 409.
  - The CA downloads as DER (`.cer`), whose file hash is the fingerprint,
    and as PEM (`.crt`) for Linux. Steps for Windows, macOS, Linux, Firefox,
    Android, iPhone and iPad, and the copyable `serendip login --ca-sha256`
    (RP-326). The wizard's last page shows it when the choice is the
    internal CA.
  - The banner: every signed-in page polls `GET /v1/platform/certificates`
    once a minute and names each certificate under its own state.
  - `install.sh` warns, without refusing, when 80, 443 or 8443 are in use.
    Plain HTTP uses none of them, and the warning says to keep it until
    they're free. Its last lines say HTTPS is chosen in the wizard or
    under Settings.

### 15. Backup and restore (spec 15)

- The platform backup's host part (spec 038) gains `https-secrets.json`:
  the internal CA's key pair, the ACME account key, the DNS credentials and
  an uploaded key pair, as they are in their Secrets. It's encrypted with
  the rest of the backup.
- A restore writes those Secrets back **before** the reconciler's first
  pass, so the same CA signs the new machine's certificates and clients'
  trust holds (criterion 14). The setting comes back with the store; if the
  new machine's addresses differ, `PublicDNSName`/the check say the
  records need updating.
- **As built in T017:**
  - `https-secrets.json` is `certmanager.Provider.SaveSecrets`: the four
    Secrets with their type, data and cert-manager's and Serendip's labels
    and annotations (server fields left out). A DNS credentials or key pair
    Secret without Serendip's material label is left out; one that can't be
    used (a CA whose key doesn't match) fails the backup (RP-329). The
    platform backup's format is 3, and a restore requires the file from
    format 3 on (an older Serendip refuses the backup rather than restore
    it without its CA).
  - The restore writes them back in its Secrets step, after OpenBao is
    stopped (`RestoreSecrets`): each by server-side apply unless it's there
    as saved. cert-manager then takes the CA's Secret as issued when
    `serendipd`'s setup applies its Certificate: the certificate stays the
    same byte for byte (RP-328). Where an empty install's own CA is there,
    its Certificate and Secret are removed first, and the Secrets of what it
    signed after, for cert-manager to issue again.
  - The restore's store preparation makes the HTTPS setting's conditions
    Unknown (`RestoredFrom`) until its reconciler's first pass after the
    resume (found live: they said Ready, about the old cluster).
  - Live on kind twice: the same CA through two restores, both names
    verified by a client holding only the source's CA.

## Network safety (the user, 2026-12-24)

- **Nothing inbound.** No router port forwarding, no public IP, no
  tunnel: the records point at a private or Tailscale address, which the
  internet can't connect to. DNS-01 needs only outbound calls (cert-manager
  to the DNS provider's API; the ACME CA reads public DNS). The docs say
  so, and say that exposing the platform to the internet is out of scope
  until spec 035's hardening.
- **Serendip is never a DNS server, router or proxy for anyone else.**
  Records under the platform domain change only names under it.
- **Spoofing on the network:** someone who answers for `D` on the LAN has
  no certificate key for it; the browser refuses, and HSTS (decision 7)
  stops a click-through.
- **The DNS account is the trust anchor** (who controls `D`'s DNS can get
  certificates for it). The docs and the wizard ask for, and the live run
  uses:
  - two-factor sign-in on the DNS provider's account;
  - a token limited to editing DNS in that one zone (Cloudflare:
    Zone:DNS:Edit and Zone:Zone:Read on `serendipinfra.com` only), entered
    into Serendip from a file or the console, never pasted into a chat or
    a command line;
  - a **CAA record** on the domain allowing only the chosen ACME CA
    (`0 issue "letsencrypt.org"`). The check (decision 1) reads `D`'s CAA
    records and warns when there are none, or when they don't allow the
    chosen CA (then issuance would fail).
- **What becomes public, and is accepted (RP-308, RP-310):** the domain's
  names in DNS and certificate transparency logs (the wildcard hides each
  app's name) and the address the records point at.

## Interfaces and types

- `core/resource/https.go`: `HTTPSSettings`, `DomainSource`,
  `CertificateSource`, `ACMESettings`, `ImportedCertificate`,
  `CertificateStatus`, condition and reason constants, `Validate()`.
- `core/reconcile/certificates.go`: `CertificateProvider`, `IssuerSpec`,
  `CertificateSpec`, `SecretRef`.
- `core/reconcile/gateway.go`: `GatewayTLS`, `EnsureHTTPS` on the gateway
  interface.
- `core/reconcile/https.go`: `HTTPSReconciler`.
- `core/store`: `HTTPSStore` with `GetHTTPS`, `PutHTTPS` (and
  `PutHTTPSIn`, for setup's confirm transaction),
  `SetImportedCertificate`, `SetHTTPSStatus`; migration 0019 (the spec's
  fields as columns, the uploaded certificate's record and the status as
  JSON).
- `api/https_handler.go`, `api/certificates_handler.go`.
- `providers/certificates/certmanager/`: `provider.go`, `issuers.go`,
  `certificates.go`, `material.go` (added in T007), `dnscheck.go`,
  `VERSIONS.md`.
- `cmd/serendipd/https.go`: the TLS listener, the key-pair watcher,
  wiring.
- `agent/client`: a pinned-CA transport; `api/agent_channel.go`: TLS,
  the sniffing listener, `GET /agent/v1/ca`.

## Files touched (beyond the new ones above)

`cmd/serendipd/main.go`, `wiring.go`, `restore_wiring.go`;
`providers/gateway/kgateway/gateway.go`;
`providers/application/openchoreo/dataplane.go`, `provider.go`;
`providers/identity/thunderid/route.go`, `values.go`, `clients.go`;
`providers/backup/restic/platform.go`, `platformrestore.go`;
`api/console.go`, `server.go`, `agent_channel.go`, `setup*.go`;
`agent/client/agent.go`, `agent/install/install.go`, `cmd/serendip-agent`;
`cmd/serendip/login.go`, `client.go`, `commands.go`, `mcp.go`;
`ui/src/` (the wizard page, the settings page);
`scripts/install.sh`; the role catalogue.

## ADR

**ADR 0034, the naming and certificate model:** one platform domain, three
domain sources and three certificate sources; the console at the bare
domain by passthrough and everything else under a wildcard; the agent
channel always on the internal CA with a pinned key; the setting
reconciled, secrets in Secrets. Rejected: one wildcard for everything
(the console's key in Envoy); `console.D` (overlaps the wildcard);
`serendipd` on 443 itself (ServiceLB holds it); ACME over HTTP (needs the
internet to reach the node); Tailscale certificates (no wildcard); writing
DNS records (external-dns: another controller, and the operator's DNS);
running a DNS server (constitution 10); a CLI flag to skip verification.

**Written in T005** as `docs/decisions/0034-https-naming-and-certificates.md`,
with T001–T004's findings and their testdata. It also records three
rejections that came out of the spikes and decisions: Envoy
re-encrypting to `serendipd` (BackendTLSPolicy, not needed after T001),
cert-manager's webhook DNS solvers (decision 2), and trusting both issuers
for a while (RP-306, T004).

## Risks (go to `risk-register.md` as they're confirmed)

- **RP-301** The DNS token, ACME account key and uploaded keys are
  Secrets in `serendip-system` (as RP-208): reading Secrets there reaches
  them.
- **RP-302** The Certificates provider depends on cert-manager that the
  application platform's setup installs.
- **RP-303** ServiceLB holds 80 and 443 on every node, not only the
  primary.
- **RP-304** The invitation command uses `--insecure` with a key pin; a
  certificate renewed within an invitation's hour breaks that invitation
  (make a new one).
- **RP-305** A joined agent's first CA fetch runs over plain HTTP,
  authenticated by its node credential (trust on first use).
- **RP-306** Changing the issuer (turning HTTPS on, changing the domain)
  signs everyone out once and needs `serendip login` again.
- **RP-307** Apps are the same site as the console; CSRF needs the header
  and Origin checks, not SameSite alone, and the `__Host-` cookie.
- **RP-308** The address name depends on sslip.io (public DNS), puts the
  LAN address in public queries, and changes with the address.
- **RP-309** The names point at one node: no failover (constitution 6),
  reported by `SingleNodeEndpoints`.
- **RP-310** With `ownDomain`, the domain's names and the address its
  records point at are public (DNS, certificate transparency); whoever
  controls the DNS account can get certificates for it ("Network safety").
- RP-170 and RP-179 close (TLS on the channel); RP-175 and RP-208 are
  revisited; RP-294 is fixed (decision 11).

## Explicitly not done

- Custom domains per Component; certificates for workloads; mTLS and
  in-cluster encryption; writing DNS records; a DNS server; ACME over
  HTTP; reaching the platform from the internet; Tailscale certificates;
  replacing the internal CA's key; revocation; HSTS preload; endpoint
  failover across nodes; Serendip Cloud (spec "Out").
- Webhook DNS solvers for cert-manager (each is another deployment).
- Re-joining agents automatically after a CA change; the CA doesn't change
  in this spec.
- HTTPS on loopback.

## Test beds

- **Kind `serendip-t034`** (new, throwaway, deleted at the end): host ports
  80 and 443 mapped to node ports 30080 and 30443. Pebble (ACME test
  server) and BIND 9 with a TSIG key (RFC2136) as **test-only** deployments,
  for the domain `t034.test`; cert-manager points its DNS-01 self-check at
  that BIND (`--dns01-recursive-nameservers`, test values only). The
  desktop resolves names with `curl --resolve` or a hosts entry. Never on
  `serendip-t018` or the L480.
- **The L480** with `lab.serendipinfra.com`: A records `lab` and `*.lab`
  to the L480's **Tailscale address `100.80.135.53`** (the user's choice,
  2026-12-24): only devices on the user's tailnet can reach it, the same at
  home and at the office. Decision 1's check accepts it; a LAN address
  (`192.168.1.22`) stays possible for other installs. Let's Encrypt
  staging, then production. The user makes the records and the token and
  runs every `sudo` step (see "Network safety").
- **No domain on the Google Cloud VMs.** They join through the agent
  channel by IP and pinned key (T020); nothing in DNS points at them.
- **Google Cloud VMs** (as spec 031) for joining over TLS and the
  more-than-one-node condition; deleted after use.
