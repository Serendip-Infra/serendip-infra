# Tasks: Spec 034, HTTPS

Status: Approved, 2026-12-24, with `plan.md`.

- **[P]** means the task can run in parallel with the task before it.
- **[A]** means a subagent can do it.
- Run `contract-guardian` before each commit that touches `core/` or
  `providers/`.
- Spikes and destructive live checks use the throwaway kind cluster
  `serendip-t034` or Google Cloud VMs, never `serendip-t018` or the L480.
- Each task's commit closes its issue (`Closes #N`) and is pushed to
  `spec-034`.

## T001: Spike: the gateway's 443 and 80, and curl's key pin

- **Do:** on `serendip-t034` (new, ports 80/443 mapped), by hand: on the
  existing Gateway, an HTTPS listener `*.t034.test` (a cert-manager
  self-signed wildcard) and a TLS Passthrough listener `t034.test` on 443,
  with kgateway's experimental flag still false; a TLSRoute to a
  selector-less Service and EndpointSlice pointing at a TLS server on the
  Windows host (find the address the node reaches it on); an HTTP listener
  on 80 with `allowedRoutes: Same`, a redirect HTTPRoute, and an app-like
  HTTPRoute from another namespace that must **not** attach to 80. Then
  check `curl --insecure --pinnedpubkey` refuses a wrong key before any
  bytes are read (curl 8.x, as on Ubuntu 24.04).
- **Files:** `specs/034-https/testdata/t001-*`, `plan.md` (decisions 7 and
  9 if they change).
- **Verify:** testdata shows both 443 listeners `Accepted` and not
  `Conflicted`, the console name answered by the host's server (its
  certificate, not the wildcard), an app name by Envoy, `http://` → 301,
  the foreign route refused on 80, and curl's refusal with a wrong pin. If
  passthrough conflicts, test the BackendTLSPolicy fallback; if that fails
  too, stop and report before T010.

**Done as** (2026-12-24, on the throwaway cluster `serendip-t034`: Gateway
API v1.6.1 standard, kgateway v2.4.6 with its experimental flag false,
cert-manager 1.21.2; evidence in `testdata/t001-*`): every point held, so
plan decisions 7 and 9 stand and the BackendTLSPolicy fallback wasn't
needed.
- The HTTPS listener `*.t034.test` and the TLS Passthrough listener
  `t034.test` share port 443: both `Accepted`, `Conflicted=False`
  (`NoConflicts`), `Programmed`. TLSRoute is `v1` in the standard channel.
- `t034.test` reached the stand-in server on the Windows host (Docker's
  host gateway `192.168.65.254` in the EndpointSlice) with its own
  certificate (SAN `t034.test`); the app name got the wildcard from Envoy.
- Port 80: both names answered 301 to `https://…`; the app namespace's
  route pinned to the `http` listener was refused (`Accepted=False`,
  reason `NoMatchingParent`, not `NotAllowedByListeners`).
- curl 8.5.0 (Ubuntu 24.04, OpenSSL 3.0.13) with `--insecure
  --pinnedpubkey`: the right pin got 200; a wrong one exited 90 ("public
  key does not match pinned public key") and the server never logged the
  request; the console key's pin against the wildcard name was refused
  too.
- Not covered here: the LoadBalancer Service under K3s's ServiceLB (kind
  has none), left to T010 on K3s.

## T002: Spike: OpenChoreo's https ingress [P]

- **Do:** on the same cluster with the platform installed, set the
  DataPlane's `gateway.ingress.external.https` (`listenerName: https`,
  443, `t034.test`) and drop `http`; deploy an exposed Component.
- **Files:** `specs/034-https/testdata/t002-*`, `plan.md` (decision 8).
- **Verify:** testdata shows the HTTPRoute attached to the `https`
  listener only, what `ReleaseBinding.status.endpoints[]` reports
  (`externalURLs.https` or not), and the app answering over HTTPS.

**Done as** (2026-12-24, on `serendip-t034` with the platform installed;
`serendipd` run with `SERENDIP_REENSURE_INTERVAL=24h` so its foundations
pass didn't undo the hand changes; script and evidence in
`testdata/t002-*`): an nginx Component with port 80 exposed, then by hand
the gateway's 443 (NodePort 30443, HTTPS `*.t034.test` on T001's test
wildcard) and the DataPlane's `https` block in place of `http`.
- `ReleaseBinding.status.endpoints[]` reports `externalURLs.https`
  (`https`, `env-…-openchoreo-control-plane.t034.test`, 443, the path);
  the route's hostname moved to the domain. Serendip's Deployment then
  showed "waiting for the external URL" (the provider reads only `http`).
- **The route has no `sectionName`**: `listenerName` isn't used for
  parentRefs, so the route attached to both listeners and the app
  answered 200 on port 80 too. With port 80 on `from: Same` (plan decision
  7) the route stays `Accepted` through `https` alone (`https` 1 attached,
  `http` 0): 200 over HTTPS, verified against the test CA, and 404 on 80.
- Plan decision 8 updated. The app, the DataPlane's https block and port
  80's `Same` were undone afterwards; the gateway's 443 stays for T004.

## T003: Spike: cert-manager's ACME through DNS [P]

- **Do:** on the same cluster: Pebble and BIND 9 (TSIG) as test-only
  deployments; an ACME Issuer with the RFC2136 solver and Pebble's CA in
  `caBundle`; a wildcard plus apex Certificate. Then break the TSIG key and
  force a renewal. Read cert-manager 1.21.2's Cloudflare solver docs for
  the Issuer shape and the token permissions.
- **Files:** `specs/034-https/testdata/t003-*` (the manifests kept for
  T018), `plan.md` (decisions 2 and 5).
- **Verify:** testdata shows the issued certificate's names and dates, the
  Certificate's `notAfter`/`renewalTime`, the exact conditions and reasons
  after the failed renewal, and the confirmed Cloudflare Issuer shape.

**Done as** (2026-12-24, on `serendip-t034`: Pebble (digest pinned in the
manifests) and BIND 9.20 as test-only deployments in `cert-manager` and
`t034-dns`; cert-manager's self-check pointed at BIND with
`--dns01-recursive-nameservers-only`; evidence in `testdata/t003-*`, the TSIG
secret scrubbed):
- An ACME Issuer (RFC2136, Pebble's CA in `caBundle`) issued
  `*.t034.test` and `t034.test` as two Certificates, each with only its own
  name; `renewalTime` sits at two thirds of the life.
- **A wrong DNS credential doesn't fail anything:** the forced renewal
  stayed `Issuing=True`, its Challenge `pending` with the reason "DNS update
  failed: dns: bad authentication", retried without end. With the key
  back, the same renewal finished on its own (revision 2).
- **A refused order** (`rejectedIdentifier`): `Issuing=False`, reason
  `Failed`, `lastFailureTime`, `failedIssuanceAttempts: 1`, and
  `Ready=False DoesNotExist` with no earlier certificate.
- The installed CRD lists the built-in solvers (ACME-DNS was missing from
  the plan). Cloudflare, from the docs (researcher): `apiTokenSecretRef`,
  no `email`, Zone - DNS - Edit and Zone - Zone - Read; Let's Encrypt's
  limits (5 duplicates a week, 5 failed validations an hour) make staging
  the first step.
- Plan decisions 2 and 5 updated with these.

## T004: Spike: ThunderID's issuer over HTTPS [P]

- **Do:** on the same cluster: change ThunderID's public URL to
  `https://identity.t034.test` through the chart values; find the keys for
  the sign-in page's scheme; sign in through Envoy's HTTPS; try an old
  token; find what else checks `iss` (OpenChoreo's API, the CLI).
- **Files:** `specs/034-https/testdata/t004-*`, `plan.md` (decision 10),
  `providers/identity/thunderid/VERSIONS.md`.
- **Verify:** testdata shows the values used, a sign-in with `iss` =
  the https URL, the old token's refusal, and the list of `iss` checkers.

**Done as** (2026-12-24, on `serendip-t034`; script and evidence in
`testdata/t004-*`, tokens kept out of them): a hand HTTPRoute for
`identity.t034.test` on the `https` listener, then `helm upgrade
--reuse-values` with only `configuration.server.publicUrl` changed; then
`serendipd` restarted with `SERENDIP_IDENTITY_ISSUER` set to it, and back.
- One value moved `iss`, discovery, the sign-in page's scheme
  (`gate_client` defaults to the public URL) and the console's resource
  identifier; the pod restarted by itself. A sign-in through Envoy's HTTPS
  gave `iss` = `https://identity.t034.test`.
- The old token: ThunderID's userinfo 401, its token exchange refused (the
  issuer isn't trusted), and `serendipd` refused it once it took the https
  issuer (401; the new token 200). A refresh token minted under the https
  issuer was `invalid_grant` back under the old one.
- **Found:** the `CONSOLE` client's redirect stays the install-time
  `…/console`, so the management sign-in with `<new issuer>/console` is
  refused and the directory fell back to signed-in principals. Plan
  decision 10 now has the identity step add the new URI before it
  switches; T012 does it.
- The `iss` checkers are listed in plan decision 10; OpenChoreo's API
  isn't one (`security.enabled: false`). `VERSIONS.md` has the facts;
  RP-306 is in the register.

## T005: Docs first: ADR 0034 and build-vs-adopt

- **Do:** ADR 0034 (plan "ADR"), with T001–T004's findings. Add to
  `docs/build-vs-adopt.md`: cert-manager's ACME and DNS-01 (adopted),
  sslip.io (adopted, optional), Pebble and BIND (test-only), Tailscale
  certificates and external-dns (considered, not adopted).
- **Files:** `docs/decisions/0034-*.md`, `docs/build-vs-adopt.md`,
  `specs/034-https/plan.md`.
- **Verify:** the ADR names every rejected option in the plan and cites
  the spikes' testdata.

**Done as** (2026-12-24): `docs/decisions/0034-https-naming-and-certificates.md`.
It names the plan's eight rejected options, plus three from the spikes and
decisions (BackendTLSPolicy re-encryption, webhook DNS solvers, trusting
both issuers for a while), and cites ten testdata files from T001–T004,
each checked to exist. `docs/build-vs-adopt.md`: adopted cert-manager's
ACME with DNS-01, sslip.io (optional), Gateway API TLS passthrough on
kgateway, and Pebble with BIND (test-only); rejected Tailscale's
certificates, external-dns, a DNS server for the LAN, HTTP-01 and webhook
solvers. The plan's ADR section points at the file.

## T006: Core: types, interfaces, store

- **Do:** `core/resource/https.go` (types, validation of the valid
  combinations and domain syntax), `core/reconcile/certificates.go`,
  `GatewayTLS` and `EnsureHTTPS` on the gateway interface, migration
  `0019_https.sql` and the store methods. Table-driven tests.
- **Files:** `core/resource/https*.go`, `core/reconcile/certificates.go`,
  `core/reconcile/gateway.go`, `core/store/**`,
  `core/store/sqlite/migrations/0019_https.sql`.
- **Verify:** `go test ./core/...` passes; `check-imports.sh` clean;
  `contract-guardian` has no blocking finding.

**Done as** (2026-12-24): `go test ./core/...` passes (the store's HTTPS
tests also with `-race`), `go vet` and `check-imports.sh` are clean, and
`contract-guardian` passed with no blocking finding.
- `core/resource/https.go`: the setting (`HTTPSSpec`, `HTTPSStatus`,
  `HTTPSSetting`, `ImportedCertificate`, `CertificateStatus`), the
  conditions with `AppsReady` added for step 4, the valid combinations,
  domain syntax (at most 189 characters, so an app's 63-character label
  fits under D), address names, and an upload's checks (the key matches,
  not a CA, server use and key usage, 7 days left; `Covers` for D and
  `*.D`).
- `core/reconcile/certificates.go`: `CertificateProvider`,
  `CertificateMaterial`, `DNSValidator`, `ValidateDNSProvider`.
  `core/reconcile/gateway.go`: `GatewayTLS` and `EnsureHTTPS`. kgateway
  answers `NotSupported` for HTTPS until T010.
- `core/store/https.go` and `core/store/sqlite/https.go`, migration
  `0019_https.sql`. Writes use the generation as a version check: a stale
  one is a conflict. Each change commits with its audit row, and a write
  that changes nothing changes nothing. A status can't go back a
  generation.
- The plan's interface changed in three places (decision 6, "As built in
  T006"): `Certificate` answers an observation, so core sets the
  conditions; secrets go through `CertificateMaterial`; DNS providers and
  the address name's zone aren't named in core.
- From the reviews: `go-reviewer`'s points were fixed, among them
  `PutHTTPSIn` for setup's confirm transaction, UTC times on an upload,
  and the key-usage check. Two were left as they are, by design. The chain
  after the leaf isn't checked, because only clients know their roots.
  Status changes are audited like any other write. **For T009:** keep
  `LastTransitionTime` unchanged when nothing changed, so a pass with no
  change writes no status and no audit row, and test it.

## T007: The Certificates provider (cert-manager)

- **Do:** `providers/certificates/certmanager`: the three issuer kinds,
  the three Certificates, the imported Secret, status into
  `CertificateStatus`, `CACertificate`, `CheckDNSCredentials`
  (Cloudflare's token check), registry registration, `VERSIONS.md`.
- **Files:** `providers/certificates/certmanager/**`,
  `cmd/serendipd/wiring.go`.
- **Verify:** unit tests over the rendered objects and status mapping
  (T003's real objects as fixtures) pass; deleting the package leaves
  `go build ./core/... ./api/...` working.

**Done as** (2026-12-24): `go test -race ./providers/certificates/...` and
`./cmd/serendipd` pass; with the package moved away, `go build ./core/...
./api/...` passes; `check-imports.sh` is clean; `contract-guardian` passed
with no blocking finding.
- `providers/certificates/certmanager`: `provider.go` (`SecretRef`,
  `CACertificate`, which decodes only `tls.crt`), `issuers.go` (the eight
  built-in DNS-01 solvers, field names read from the installed Issuer CRD;
  Cloudflare and RFC2136 marked tested), `certificates.go`, `material.go`
  (the key pair and DNS credentials; only Secrets labelled
  `serendip.dev/certificate-material` are replaced, removed or read for a
  check), `dnscheck.go`, `VERSIONS.md`. Registered under
  `reconcile.CapabilityCertificates` in `wiring.go`; the test-only
  `SERENDIP_ACME_CA_FILE` gives the ACME Issuer Pebble's CA.
- **Fixtures** (`testdata/`) are real objects from `serendip-t034`: T003's
  issued console certificate and ACME Issuer, plus three made for T007 (a
  pending challenge with its Order, an order the CA refused, an IP
  certificate from the internal CA); keys replaced. T003's own testdata
  held summaries only.
- **Live** (`live_test.go`, `SERENDIP_CERTS_LIVE=1`): on `serendip-t034`
  the rendered objects passed cert-manager's webhook, the agent channel's
  certificate was issued for `192.168.65.254` and chains to
  `CACertificate()`, a second apply kept the `resourceVersion`, the ACME
  Issuer registered with Pebble, and a wrong directory came back as
  `ErrRegisterACMEAccount`. The bed's `serendip-acme` Issuer was re-applied
  afterwards and the test objects removed.
- **Found:** a registered ACME Issuer keeps its account when only the
  directory's path changes on the same host (staging → production changes
  the host, so it's unaffected); a Challenge has no annotations, so its
  Certificate is found through its Order's; cert-manager leaves a
  Certificate's Secret behind; **the platform's Helm upgrade of cert-manager
  dropped T003's test-only `extraArgs`** (RP-302).
- **Decided:** the Cloudflare check reads only (the zone, as cert-manager
  finds it, then its TXT records), so it can't tell a token that may only
  read (RP-311). RP-301 and RP-302 are in the register.
- From the reviews (`go-reviewer`, `contract-guardian`), fixed: failing to
  list challenges, or an unreadable `tls.crt`, degrades the observation
  (no reason; `SecretInvalid`) instead of failing it; challenges are listed
  only for an ACME issue; a stale `Issuing` condition is ignored; a failed
  `EnsureIssuer` leaves no platform issuer, so certificates aren't pointed
  at the source being left; stored credentials are trimmed, as the check
  trims them; `per_page=5` on the records list (the docs say 1 is allowed,
  the review recalled 5). Tests inject API failures. Left as they are: the
  apply on every pass (server-side apply stores nothing unchanged), errors
  that start with a product's name (the repo's style; no staticcheck in CI).
- **For T008:** the check's copy must not say the token can write
  (RP-311); `CheckDNSCredentials` with no credentials checks the stored
  ones; `DNSProviders()` gives the form's fields.
- **For T009:** `EnsureIssuer` must run before the certificates on every
  pass (the platform's issuer is held in memory); an observation's names
  are the requested ones until the first issue.
- **For T018:** don't rely on cert-manager's `extraArgs` (the platform
  resets them); make `t034.test` resolve through the cluster's DNS (a
  CoreDNS forward to BIND), and start `serendipd` with
  `SERENDIP_ACME_CA_FILE=D:\t034\t007\pebble-ca.pem`.

## T008: API, RBAC, audit, the check [P]

- **Do:** the routes in plan decision 13, the new actions in the
  catalogue, the check (decision 1: resolve against every primary Node
  address; the ACME directory; the DNS credentials; CAA records, plan
  "Network safety"), the CA route,
  secrets as `"<set>"` in answers and audit diffs, RP-294's fix.
- **Files:** `api/https_handler.go`, `api/certificates_handler.go`,
  `api/server.go`, the role catalogue, `api/setup*.go`.
- **Verify:** API tests: each role's allow/deny, a 400 per invalid
  combination, an audit row per write with no secret in it, the check's
  answers for a missing record, a wrong address and a missing or
  disallowing CAA record, `version` absent off
  loopback.

**Done as** (2026-12-24): `go test ./core/... ./api/... ./cmd/...
./providers/certificates/...` passes (the new tests also under `-race`, three
runs); `go vet` and `check-imports.sh` are clean; `contract-guardian` and
`go-reviewer` ran, and their findings are fixed or left below with a reason.
- **Verify, by test:** `api/spec034_https_test.go`: each role on every route
  (Reader reads only, Contributor and Owner write, `nobody` and a
  Contributor below `/` are refused naming the action, an Owner's agent may
  change the setting but gets a plain 403 on the delete and can't request an
  approval for it); a 400 for each of 19 invalid combinations on PUT and on
  the check (unknown fields and trailing data too), with nothing audited; one
  audit row per write (two settings, an upload, a removal), none holding the
  token or a key, the first naming `"credentials":{"apiToken":"<set>"}`; the
  check's answers for a missing record (Failed, with the A and CAA records to
  make), a wrong address (Failed, naming the Node's), no CAA record
  (Warning), another CA's (Failed), all well, a wrong token, and that it
  wrote nothing. `api/spec033_confirm_test.go`: `version` only from
  `127.0.0.1`, `::1` and a mapped loopback, never from `10.0.0.5` or with a
  forwarded header. `api/spec034_setup_test.go`: the wizard's options, check
  (with the code only), review's failures by field, and confirm storing the
  choice in its transaction while the token and key pair are staged, never in
  an audit row.
- **Built:** routes and rules (`api/https_handler.go`,
  `api/certificates_handler.go`, `httpsRoutes()`); actions in
  `core/policy/builtins.go`, the delete person-only; `api/setup_https.go`
  (options, the check, review, confirm); `core/reconcile/https_settings.go`
  (Prepare, Put, Import, RemoveImported, CredentialsView, Stage,
  WriteStaged); `core/httpscheck` (the check, `SystemResolver`'s CAA client);
  `api/catalog/https.go` and `docs/cli-and-mcp.md` (the routes' operations,
  for the parity test); `cmd/serendipd/https.go` (wiring, Let's Encrypt
  production and staging offered, sslip.io as the address names' zone).
- **Decided (plan decision 13's "As built in T008"):** the removal records an
  Approval (constitution 5 wins over the plan); lower-case action names and a
  `check/action`; the wizard's secrets staged in memory (RP-314); RP-294
  fixed; RP-312, RP-313, RP-315 logged.
- From the reviews, fixed: the directory fetch refuses loopback, link-local,
  unspecified and multicast addresses as it dials, through no proxy, and
  answers a failure by category (RP-312); at most two checks at once (429);
  the CA's public answer is kept a minute (one cluster read, not one a
  request); `decodeStrict` reads the body once and refuses trailing data; a
  store failure after a Secret write says so (RP-315), and a provider's
  error never becomes a 400's body; staged material has its own lock, a
  change drops what it supersedes, and `WriteStaged` takes, writes and puts
  back under the change lock, so the wizard's token never overwrites a newer
  one; a DNS provider's error is answered without the credentials it was
  given; review picks the upload's field by type; the CAA client skips a
  stray datagram and wraps both errors; a nil `ACME` in `Run` is a failure,
  not a panic; the resolver test's shared port retries (Windows reserves
  ranges). Left as they are: `Put` keeps the Secret first (RP-315 says why);
  the store's own target check before `checkIntent` (it answers a race with
  a new upload as 409 stale, where `checkIntent` would be a 500); listing
  every Node to find the primary (tens of Nodes, one query); no EDNS-less
  retry after FORMERR (such a resolver answers `Unknown`, never `Passed`).
- **For T009:** call `HTTPSSettings.WriteStaged` first on each pass until it
  answers nothing staged, and zero nothing it hands back; it holds the change
  lock. Remove the `serendip-imported` key pair when there's no record
  (`RemoveImported` only logs a failed removal), and the DNS credentials
  Secret when the source isn't `acme`. Compare the served key pair's
  fingerprint with the record's SHA-256 and report a difference (RP-315).
  `EnsureIssuer` first (T007's note); a pass with nothing changed writes no
  status. Missing credentials or a missing key pair (RP-314) is a condition
  that sends the person to Settings.
- **For T015:** the operations exist (`api/catalog/https.go`); add login
  trust, `https ca [--out]`, and MCP's import from a path on the CLI's
  machine (`certificate_import` is CLI-only until then). `https_set` is an
  MCP tool, so a DNS token could pass through a model: decide whether MCP's
  `https_set` refuses credential values other than `"<set>"`, as the key is
  kept off MCP.
- **For T016:** the wizard posts `https` in its draft (`api.SetupHTTPS`, with
  `certificate` for an upload) and checks with `POST /v1/setup/https/check`;
  the options' `https.recommended` starts selected.

## T009: The HTTPS reconciler, conditions and events

- **Do:** `core/reconcile/https.go` (plan decision 5) with fakes; the
  certificate conditions and their events; wiring in `serendipd`.
- **Files:** `core/reconcile/https*.go`, `cmd/serendipd/wiring.go`,
  `core/event` (reasons).
- **Verify:** table-driven tests: a second pass with nothing changed
  applies nothing; a failed step stops the later ones and sets its
  condition; each condition change emits one event; going back to
  `localhost` removes what was made.

**Done as** (2026-12-24): `go test ./core/... ./api/... ./cmd/...
./providers/certificates/...` passes (the new tests also under `-race`, three
runs); `go vet` and `check-imports.sh` are clean.
- **Verify, by test** (`core/reconcile/https_test.go`, fakes for every step
  over the real SQLite store): a second pass with nothing changed calls no
  provider and writes no status (`TestHTTPSReconciler_Localhost`, `_TurnOn`),
  and the re-ensure after 5 minutes applies with no change and no write; a
  failed step stops the later ones and sets its condition, with `Ready`
  naming it (`_FailedStepStops`, eight cases from the issuer to identity);
  each condition change emits one event, a pass with none emits none
  (`_CertificateEvents`: a renewal, the CA refusing, a DNS challenge failing
  past 10 minutes and not before, Expiring under 21 days, Expired, renewing
  near the end isn't Expiring); going back to `localhost` asks each step to
  undo, then removes D's certificates, the ACME issuer and the DNS
  credentials (`_BackToLocalhost`). Also: staged material written first and
  its failure stopping the pass, missing credentials, an uploaded key pair
  missing or not the record's, orphaned Secrets removed, the agent channel's
  certificate with HTTPS off (and its apply failing), `NotSupported` and an
  unknown console backend, an unreadable certificate keeping its status, a
  lost certificate applied at once, a failed clean-up retried alone, an
  invalid setting, the issuer kept over a failed status write, an upload
  kept when leaving it for ACME, an ended certificate not Ready and a
  short-lived one not Expiring before its renewal is due;
  `certificateHealth` fires and resolves (`TestCertificateHealthAlert`).
- **Built:** `core/reconcile/https.go` (the reconciler, the step interfaces
  `GatewayHTTPS`, `ApplicationHTTPS`, `IdentityHTTPS`, `ConsoleTLS`, the
  events and reasons); `HTTPSSettings.OnChange` and `RemoveOrphans`;
  `CertificateMaterial.HasMaterial` (and the provider's); the alert
  condition `certificateHealth` (`core/resource/alerting.go`,
  `core/reconcile/alerts.go`, `cmd/serendipd/alerts.go`);
  `cmd/serendipd/https.go`'s `registerHTTPS`, and a lazy gateway handle set
  once the gateway's setup is done.
- **Decided** (plan decision 5, "As built in T009"): the reconciler runs on
  the engine, applies on a new generation, an unfinished pass and every
  re-ensure, and only reads the certificates between (RP-316); the console
  listener is a step, after the certificates; leftovers go once every step
  is ready. **The events aren't on `core/event`** (the task's file list):
  that bus carries only the store's lifecycle events and alert rules don't
  match reasons, so, as spec 031 did, they're logged once per change, and
  the alert is a new condition type, `certificateHealth`.
- From the reviews (`contract-guardian`: pass, no blocking finding;
  `go-reviewer`: no blocker), fixed: the agent channel certificate's apply
  failure shows in its status (`ApplyFailed`) instead of a log line each
  pass; a failed removal of leftovers is retried alone (not with every
  step), logged when its error changes; the identity issuer is kept in
  memory over a failed status write; the provider refusing the setting is
  `InvalidSetting`; `Expiring` needs the renewal due (a short-lived
  certificate isn't Expiring before it); an ended certificate isn't Ready;
  a renewal event needs the same names; with no Certificates provider and
  HTTPS off the later steps still undo; the change hook is atomic and may
  not call back; a nil Node store leaves `SingleNodeEndpoints` out; the
  store read's error is wrapped. Tests added for each. Left as they are:
  while a first certificate is issued every pass applies again (an initial
  issue only, bounded by the engine's back-off; a server-side apply with no
  change stores nothing); the gateway handle is never cleared (the gateway
  isn't torn down); the hook is a setter, not an option (the settings
  service is built before the engine's registration).
- **For T010:** implement `EnsureHTTPS` within the engine's 10 s bound (no
  long wait for Programmed: answer not ready, the reconciler checks again);
  wire `HTTPSReconcilerOptions.ConsoleBackend` (the address the gateway
  reaches `serendipd` at and T011's TLS port) and `Apps`
  (`ApplicationHTTPS.EnsureAppsHTTPS`, kept so the foundations loop's
  `EnsureDataPlane` doesn't undo it, as `EnsureHTTPS` is for `EnsureGateway`).
- **For T011:** implement `reconcile.ConsoleTLS` and wire it as `Console`;
  it gets `SecretRef` of `serendip-console`, or of `serendip-imported` with
  the imported source.
- **For T012:** implement `IdentityHTTPS`: `previous` is `Status.Issuer`
  (empty until the step has run once, meaning the install's issuer); answer
  the issuer current now; a Helm upgrade runs in the background and answers
  not ready until done (the 10 s bound).
- **For T013:** wire `AgentChannel` from `SERENDIP_AGENT_ADDR`'s host (an IP
  gives an IP SAN, a name a DNS SAN); the certificate is then ensured and
  observed on every pass, HTTPS off included.
- **For T016:** the alert rule form needs `certificateHealth` (`{}`,
  platform-wide, like `platformBackupHealth`); the setting's conditions are
  `Ready`, the five steps', `SingleNodeEndpoints`, `PublicDNSName`, and each
  certificate's are `Ready`, `Renewing`, `RenewalFailed`, `Expiring`,
  `Expired`.

## T010: Gateway listeners, the console's route, apps over HTTPS

- **Do:** `EnsureHTTPS` in the kgateway provider (plan decision 7, as T001
  left it), the Service type setting, the redirect, HSTS; the DataPlane's
  https block and https URLs (decision 8, as T002 left it).
- **Files:** `providers/gateway/kgateway/**`,
  `providers/application/openchoreo/dataplane.go`, `provider.go`,
  `VERSIONS.md` files.
- **Verify:** unit tests over the rendered Gateway, routes and DataPlane;
  on `serendip-t034`, an exposed Component answers at its https URL and
  `http://` gets 301 (testdata).

**Done as** (2026-12-24). Checks:
- `go test ./core/... ./api/... ./cmd/... ./providers/...`, `go vet`,
  gofmt and `check-imports.sh` all pass.
- `-race` passes on `core/reconcile`, both providers and `cmd/serendipd`.
- New unit tests: the exact JSON of the parameters, grant, Service,
  TLSRoute and redirect; NodePort and IPv6; on, off and on; the grant
  following the key pair; readiness, including stale and missing
  generations; a failure at each apply; the slice's family changing; both
  locks under concurrent calls; the restart rule; and the console
  backend's lookup.

Live on `serendip-t034`, with `testdata/t010-live.py` driving the providers
through `TestHTTPSGatewayAndApps_Live` (evidence in `testdata/t010-*`; run
once, then again on the final code):
- **With HTTPS on:**
  - The gateway and the DataPlane were ready in 2 s.
  - The nginx Component answered 200 at
    `https://env-…-openchoreo-control-plane.t034.test/…` with the wildcard
    certificate, trusted through the internal CA alone.
  - `https://t034.test/` reached a stand-in console TLS listener, through
    passthrough, with the console's own certificate.
  - `http://` for the app and for `D` both answered 301 to `https://`, with
    the path and query kept.
  - Serendip reported the https URL 10–20 s later.
- **Across a serendipd restart**, the Gateway and GatewayParameters kept
  their resourceVersions and the DataPlane kept its generation.
  OpenChoreo's heartbeat moves the DataPlane's resourceVersion. `check`
  passed afterwards.
- **With HTTPS off,** the app answered 200 on http, 443 closed, and
  Serendip reported the http URL 12–22 s later.

On a throwaway K3s v1.36.4 (ServiceLB on, Traefik off),
`TestHTTPSLoadBalancer_Live` checked the default LoadBalancer exposure
that kind can't (`testdata/t010-k3s.txt`):
- The first run found kgateway reporting Programmed while the Service had
  no address yet. Port 80 refused connections for 1m24s.
- So `EnsureHTTPS` now also waits for the LoadBalancer's address. On the
  rerun it was ready in 3 s, and 80 and 443 answered at once.

What was built is in plan decisions 7 and 8 ("As built in T010"):
- The console backend is a lookup, not a setting.
- HSTS isn't the gateway's (below).
- After a restart, a gateway or DataPlane already serving HTTPS is left
  alone until the HTTPS reconciler reaches its step (RP-318).

Also done:
- Risk register: RP-317 (each switch rolls every app and the proxy),
  RP-318, and RP-319 (fields another manager also owns survive an apply,
  found when the spikes' and T002's `kubectl patch` ownership kept old
  listeners and the http block).
- Both `VERSIONS.md` files, `gateway.md` (a short HTTPS section for T021
  to complete), and `build-vs-adopt.md`.

Reviews:
- **contract-guardian:** passed with no blockers.
- **go-reviewer:** no blockers. Fixed:
  - the console EndpointSlice is removed and remade when its address
    changes family (`addressType` can't change);
  - a condition without an observed generation no longer counts as
    current, here and in `waitProgrammed` (kgateway 2.4.6 sets it);
  - both providers' apply locks now honour the caller's context, and
    `EnsureHTTPS` holds its lock across all its applies;
  - turning off removes once a process, not on every re-ensure;
  - the DataPlane's readiness notes OpenChoreo's version;
  - added tests: concurrency and a failure at each apply.
- **Left as they are:**
  - a pass with HTTPS on costs five no-op applies, a list and three reads:
    the reconciler applies only on a new generation, an unfinished pass,
    or each re-ensure (5 min);
  - the shape is kept when its apply fails, because the reconciler asked
    for it only after the steps before it were ready;
  - the restart rule's gap is RP-318;
  - the grants' cluster-wide list needs cluster-wide ReferenceGrant list
    and delete permission, which serendipd has today; the code notes it.

- **For T011:**
  - HSTS on the console is `serendipd`'s: set
    `Strict-Transport-Security: max-age=31536000` on the TLS listener's
    answers.
  - `SERENDIP_TLS_ADDR` is already parsed (`consoleTLSPort`, default
    `:8443`), and the gateway's backend uses its port.
  - Wire `Console` and implement `reconcile.ConsoleTLS`.
  - The listener binds every interface so the gateway can reach it, which
    puts the console's TLS port on the LAN: add a risk entry for it.
  - On the bed, serendipd runs with
    `SERENDIP_CONSOLE_BACKEND_ADDR=192.168.65.254` and
    `SERENDIP_GATEWAY_SERVICE=NodePort`. The HTTPS setting is on
    (`t034.test`, internal CA) and stops at the console's step.
  - Once T011 lands, the gateway step runs and port 80 closes to sign-in's
    route until T012.
- **For T012:**
  - Identity's route (`serendip-identity`) must move to the `https`
    listener with the issuer, with a ResponseHeaderModifier adding HSTS.
  - Until it does, with HTTPS on, `http://identity.D` gets 404, because
    port 80 is `from: Same`. Sign-in on the bed then needs
    `t010-live.py`'s `signin` before `on`, or `signin-forwarded`.
- **For T016:** the wizard should say each switch restarts every app and
  the gateway's proxy once (RP-317).
- **For T018 and T019:**
  - Time the switch with real apps.
  - On K3s, check the Gateway's `status.addresses` (the node's address
    with ServiceLB).
  - Check 443 from another machine.

## T011: `serendipd`'s console over TLS

- **Do:** the TLS listener, the key-pair watcher, both origins, the
  `__Host-` cookie and `Secure`, the loopback rule at startup (plan
  decision 11).
- **Files:** `cmd/serendipd/https.go`, `main.go`, `api/console.go`.
- **Verify:** tests: a replaced key pair is served without a restart and
  an existing session keeps working; the Origin check takes exactly the two
  origins; startup refuses a non-loopback `SERENDIP_ADDR` with TLS on.

**Done as** (2026-12-25). What was built is in plan decision 11, "As
built in T011". The listener is `cmd/serendipd/consoletls.go`.

Checks:
- `go test ./core/... ./api/... ./cmd/... ./providers/...`, `go vet`,
  gofmt and `check-imports.sh` pass. `-race` passes on `core/reconcile`,
  `api` and `cmd/serendipd` (`core/reconcile` needs `-timeout 30m` under
  `-race` here: it ran 12 min).
- The verify's three tests:
  - `TestConsoleListener_ReplacedKeyPairKeepsSessions`: a browser signs in
    over the TLS listener, cert-manager's Secret gets a new key pair, new
    connections get it on the same bound address, and the session still
    answers 200.
  - `TestConsoleTLS_OriginCheckTakesExactlyTheTwoOrigins`: the loopback
    origin on the plain listener and `https://D` on the TLS one, nothing
    else (`http://D`, `:8443`, a sibling name, a lookalike).
  - `TestCheckPlainListener` and `TestConsoleListener_RefusesAPlainListenerOnTheNetwork`.
- Also tested:
  - `__Host-` cookies, and each listener reading only its own names;
  - the redirect to `D`, and 503 while closing;
  - HSTS over TLS only, and no build stamp over TLS from loopback;
  - off and on, and reopening after Serve dies (by the watcher and by a
    pass);
  - no origin when it can't listen;
  - a problem with the key pair leaving the served one;
  - the bring-up at startup standing back;
  - the lock honouring the context;
  - `HTTPSSettingsOptions.CanServe` (core).

Live on `serendip-t034`, with T011's build (`D:\t034\serendipd-t011.exe`,
`SERENDIP_TLS_ADDR=127.0.0.1:8443`) and `testdata/t011-live.py`:
- **Startup** with `SERENDIP_ADDR=0.0.0.0:8098` and the setting on exited
  1 with the reason (`t011-startup.txt`).
- **Status** (`t011-status.txt`): CertificatesReady, ConsoleListening,
  GatewayReady and AppsReady are True. IdentityReady is NotSupported until
  T012.
- **Traffic** through the host's 443 (`t011-traffic.txt`):
  - `/healthz` answered 200 over TLS 1.3 with `serendip-console`'s own
    certificate and HSTS.
  - Another Host got 307 to `https://t034.test/...`.
  - `GET /v1/setup` over TLS had no `version`; on loopback it did.
  - A bearer token worked over TLS.
  - `http://t034.test/...` answered 301 to https.
  - netstat showed the gateway's connections arriving from 127.0.0.1
    (Docker Desktop), which is why `fromLoopback` now refuses TLS.
- **Renewal** (`t011-renew.txt`): cert-manager renewed `serendip-console`
  (an Issuing condition, as `cmctl renew` sets). The new pair was served
  13.2 s after the Secret changed, with no restart.
- **Restart** (`t011-restart.txt`): stopped, 443 closed each handshake.
  Started again, it served the renewed pair about 1 s later.

Beyond the task's list (cheap, found on the way):
- A change that turns HTTPS on is refused while `SERENDIP_ADDR` isn't
  loopback (`HTTPSSettingsOptions.CanServe`, setup's confirm included),
  rather than failing at the next start.
- The pre-login cookie is `__Host-` over TLS too.
- Notification links follow the console to `https://D`
  (`DeliveryOptions.ConsoleURL` is a function).

Hardening backlog:
- **H1** is decided as RP-321: kgateway 2.4.6 can send PROXY v2 through a
  `BackendConfigPolicy`, but behind K3s's ServiceLB (klipper-lb
  MASQUERADEs) or a NodePort, Envoy sees only the node's address.
- **H2 and H3** are done.

Risk register: RP-307 (confirmed and as built), RP-320 (the TLS port on
the LAN), RP-321 (the shared sign-in bucket), RP-322 (the 30 s read), and
a T011 note on RP-294. `build-vs-adopt.md` has the listener (built) and
PROXY v2 (deferred).

Reviews:
- **contract-guardian:** passed, no blockers. Its nits were taken: a
  comment on `Close`'s wait that can't be cancelled, and RP-307 and RP-320
  now in the register.
- **go-reviewer:** no blockers. Fixed:
  - the TLS origin is set only while something listens;
  - a dead listener is reopened by the watcher within 30 s;
  - closing honours the caller's context;
  - the unused `run.err` is gone;
  - the startup rule runs only with a cluster, and a change is refused up
    front (above).
  - Left as it is: its "startup refusal bricks" point. The plan says
    startup refuses, and the fix is an environment change that the message
    names, not a store edit.

- **For T012:**
  - Sign-in through `https://D` needs the login's redirect URI from the
    request's origin. Today the login client has one fixed redirect URI
    (`consoleURIs`, the loopback callback), so `/auth/login` over TLS
    sends the browser back to loopback. Its pre-login cookie wouldn't be
    there.
  - On the bed, the setting is on and the console, gateway and apps steps
    are ready, so port 80 is closed to sign-in's route: use
    `t010-live.py`'s `signin-forwarded`.
- **For T015:** MCP's protected-resource metadata
  (`resourceMetadataURL(origin)`) names the loopback origin. Over
  `https://D` it should name `D`.
- **For T016:** the console can show `ConsoleListening`'s reasons
  (`PlainListenerNotLoopback`, `KeyPairInvalid`, `ListenFailed`).
- **For T019:**
  - Read the client address Envoy sees in its access log (RP-321).
  - Consider binding `SERENDIP_TLS_ADDR` to the Node's address (RP-320).
  - Run H2's `openssl -groups X25519MLKEM768` check.

## T012: Identity over HTTPS

- **Do:** the https issuer, the chart values (T004), redirect URIs
  registered by `serendipd` (the `CONSOLE` client's `<new issuer>/console`
  added before the chart switches, T004), the verifier's switch (plan
  decision 10).
- **Files:** `providers/identity/thunderid/route.go`, `values.go`,
  `clients.go`, `cmd/serendipd/wiring.go`, `restore_wiring.go`.
- **Verify:** unit tests; on `serendip-t034`, the console signs in through
  `https://t034.test` with no manual step, an old token is refused, and the
  directory still answers from ThunderID after the switch and after going
  back to `localhost` (testdata).

**Done as** (2026-12-25). What was built is in plan decision 10, "As
built in T012". The switch is `providers/identity/thunderid/https.go`.

Checks:
- `go test ./core/... ./api/... ./cmd/... ./providers/...`, `go vet`,
  gofmt and `check-imports.sh` pass. `-race` passes on `api`,
  `cmd/serendipd` and `providers/identity/...`.
- Unit tests (`https_test.go`, against a fake ThunderID whose `CONSOLE`
  client refuses unregistered redirects as 1.0.1 does, a fake helm and a
  fake cluster):
  - a switch registers both clients' URIs, then upgrades, then moves the
    route and `serendipd`, in that order;
  - going back to `localhost`, and a new domain, remove the old domain's
    URIs and keep the install's and loopback's;
  - after a restart nothing moves (no upgrade, no write);
  - with the override only the console's URIs follow;
  - the management sign-in falls back to the previous issuer, and with
    neither registered nothing changes;
  - a failure is reported, retried after a minute, and one after the
    upgrade doesn't upgrade again;
  - a change mid-switch waits for it; an agent issuer is refused before
    anything changes;
  - removals that failed are retried while the step stays ready, and a
    switch asked for during that removal waits for it;
  - Foundations follow the current issuer.
- `TestConsoleTLS_EachListenerSignsInThroughItsOwnClient`: each listener
  signs in and out through its own client; over TLS without one, sign-in
  isn't offered there while loopback's works.

Before the code, a probe on `serendip-t034` confirmed that ThunderID's
`CONSOLE` application takes a PUT with an added redirect, and that a
management sign-in with it works before the chart moves (the probe put it
back).

Live on `serendip-t034` with T012's build (`D:\t034\serendipd-t012.exe`) and
`testdata/t012-live.py` (`t012-status.txt`, `-facts.txt`, `-tokens.txt`,
`-console.txt`, `-log.txt`):
- **Switch:** sign-in moved to `https://identity.t034.test` 8 s after the
  step started it; `IdentityReady` was True at the next resync. `CONSOLE`
  got `https://identity.t034.test/console` and `serendip` got
  `https://t034.test/auth/callback` and `https://t034.test/` before the
  upgrade.
- **The verify's three:**
  - The console signed in through `https://t034.test` as a browser does
    (login, ThunderID's page at `https://identity.t034.test`, the callback,
    `/v1/session` as `person:admin` with the `__Host-` cookie), with no
    manual step.
  - Token A, from the old issuer, got 401. Token B, from the new one, got
    200.
  - The directory answered `live` after the switch, and again after going
    back to `localhost`.
- **Refresh:** a refresh token minted under the old issuer was
  `invalid_grant` at the new one (RP-306: both directions now).
- **Off:** back in 7 s. The chart and route were the install's again,
  `t034.test`'s URIs were removed from both clients, token B got 401, and a
  sign-in through port 80 worked.
- **On again:** 25 s, the certificates issued again; the console signed in.
- **Restart:** the first try showed `Switching` for about 30 s while only the
  console's login over TLS was added back. Fixed: setup keeps the https
  issuer's domain too. Then `IdentityReady` was True at the first pass, the
  login over TLS was back 17 s after start, and ThunderID kept its pod.
  Every start still adds a helm revision, as before T012: setup's
  `helm upgrade` is idempotent, and with the same values the pod stays.

Reviews:
- contract-guardian: pass, no blockers. Two notes taken: why removing
  URIs isn't destructive under constitution rule 5 (now in RP-323), and
  the tidy racing a switch (below).
- go-reviewer, three fixed:
  - The removal of leftovers ran beside a new switch, and both PUT whole
    client documents. Now a switch waits for it (`tidying`; new test).
  - `useIssuer` could fail after moving the verifier (the relying party
    over TLS was built last). Now everything that can fail comes first,
    so a failure changes nothing and the switch is tried again whole.
  - Registering the plain console's URIs, when it failed, retried a
    management sign-in on every foundations pass. Now at most once a
    minute.
- The `SetUp` note (called once, before the first pass) is now a comment.
- The cmd test world's console gained a TLS login: over TLS, sign-in now
  needs its own relying party.
- Re-run on the bed with these fixes, behind a marker line in each
  evidence file: a restart, off and on again. The same results as above.

Beyond the task's list (cheap, found on the way):
- The previous HTTPS domain's redirects are removed once sign-in has moved
  (the plan said "only adds"), so a given-up domain can't receive sign-in
  codes (RP-323).
- The plain console's URIs are registered by `serendipd` when missing,
  which replaces identity.md's manual step (updated).
- Setup keeps an https issuer the release already has, so a restart
  doesn't flip ThunderID back to http and sign everyone out twice.

Risk register: RP-306 (as built), RP-323 (`serendipd` edits ThunderID's
clients as the administrator), RP-324 (the restart fails a platform backup
copying then).
Build vs adopt: the switch is a Built row; trusting both issuers for a
while is a Rejected one.

## T013: The agent channel over TLS

- **Do:** the channel's certificate, TLS on the listener with first-byte
  sniffing, plain HTTP limited to node routes with a credential, the
  pinned command, the CA in the install script, the agent's pinned
  transport (plan decision 9).
- **Files:** `api/agent_channel.go`, `api/node_handler.go`,
  `agent/client/**`, `agent/install/**`, `cmd/serendip-agent/**`,
  `cmd/serendipd/main.go`.
- **Verify:** tests: the install script, downloads and redemption are
  refused over plain HTTP; a client with the wrong pin or CA is refused
  before sending anything; the printed command carries the current key's
  pin.

**Done as** (2026-12-25). What was built is in plan decision 9, "As built in
T013". The listener's TLS is `cmd/serendipd/agenttls.go`.

Checks:
- `go test ./core/... ./api/... ./cmd/... ./agent/... ./providers/...`,
  `go vet`, gofmt and `check-imports.sh` pass. `-race` passes on
  `agent/client`, `agent/run`, `cmd/serendip-agent`, `cmd/serendipd` and
  `api`.
- **Refused over plain HTTP**
  (`TestAgentChannel_PlainHTTPServesOnlyNodeRoutesWithACredential`): the
  install script, a download, a redemption and its status are each a 403,
  with or without a node credential, and through `..`, `%2e%2e` and `//`
  paths. The code isn't spent and no Node is made. A lower-case `bearer`
  and an API key are refused too, and a made-up `snode_` token gets the
  middleware's 401. A joined agent's own node routes are served. The same
  holds through the real listener (`TestAgentChannel_TLSAndPlainOnOnePort`:
  TLS and plain HTTP on one port; a silent client, one that hangs up, and a
  stalled handshake hold no one up and are closed).
- **Wrong pin or CA refused before anything is sent:**
  - `TestJoinCommand_PinIsCheckedBeforeAnythingIsSent` runs the printed
    command's curl (8.14.1, Schannel, here). With another key's pin curl
    fails and the server sees no request; with the served pin it gets the
    script.
  - `TestAgent_TLSTrustsTheChannelsCAAlone`: another CA, a certificate that
    doesn't name the address, or a server outside the CA fails in the
    handshake with no request reaching the server; https without a CA is
    refused.
  - `TestJoin_TrustsOnlyTheCAItWasHanded`: another CA, a CA whose SHA-256
    isn't the one named, a plain `http://` server or a file that isn't a CA
    sends nothing and keeps no state.
  - `TestAgentChannel_TLSAndPlainOnOnePort`: the real agent client trusting
    another CA gets a verification error, and its invitation stays active.
- **The current key's pin** (`TestJoinCommand_CarriesTheCurrentPin`,
  `TestInvitations_JoinCommand`): the command carries the served key's pin,
  a renewal prints the new one only, and with no key served, no host, or an
  unchecked address or pin, there's no command and a note says why.
- Also: `TestAgentTLS_ServesOnlyAKeyPairForItsHostFromTheCA` (another host,
  another CA, a key that isn't the certificate's, the CA unreadable, a
  renewal, a read failing after serving), `TestAgentTLS_EndsBundlesAndVersions`,
  the install script's tests (the CA in a quoted heredoc, re-encoded; the
  download through `--cacert`; join given the CA; the order), the state's
  `ca.pem`, and `SERENDIP_AGENT_ADDR`'s rule.
- Not live: T013's Verify is tests. T007 issued `serendip-agent-channel`
  for an IP on `serendip-t034` and found it chains to `CACertificate()`;
  a machine joining through the printed command is criterion 9, at T019.
- From the review (`go-reviewer`: no blocker), fixed: the leaf is verified
  against the one CA certificate handed out (not the whole Secret's PEM);
  an ended certificate isn't ready and prints no pin; a Secret without a
  resourceVersion isn't served anew each read; `CloseWrite` passes through
  the sniffed connection; without a cluster the port closes at once; the
  agent uses no proxy; tests for the path tricks, the bundle, the expiry and
  the stalled connections. Left as it is: sniffing isn't bounded in number
  (each connection holds a goroutine for up to 10 s, as `http.Server`'s
  own; the port is on the LAN, RP-170).

## T014: Moving joined agents to TLS

- **Do:** `GET /agent/v1/ca`, the agent's switch, each Node's first TLS
  use recorded, plain HTTP closed once all have, the event, `tls`/`plain`
  in `serendip node list`.
- **Files:** `api/agent_channel.go`, `agent/**`, `core/store/**` (a
  column on nodes), `cmd/serendip/commands.go`.
- **Verify:** tests: an agent on `http://` switches and keeps its
  credential; plain HTTP is refused once every Node has used TLS, and
  stays open while one hasn't.

**Done as** (2026-12-25). What was built is in plan decision 9, "As built in
T014": the CA is the node route `GET /v1/agent/nodes/{id}/ca`, each Node's
first TLS use is `status.agentTlsSince`, the closing is the `agent_channel`
table (migration 0020), and the agent's move is `cmd/serendip-agent/move.go`.

Checks:
- `go test ./core/... ./api/... ./cmd/... ./agent/... ./providers/...
  ./mcp/...`, `go vet`, gofmt and `check-imports.sh` pass. `-race` passes on
  `cmd/serendip-agent`, `cmd/serendipd`, `agent/client` and the agent
  channel's `api` tests.
- **An agent on `http://` switches and keeps its credential:**
  `TestMove_AnAgentOnHTTPMovesToTLSAndKeepsItsCredential` (a plain server
  and a TLS one: the CA asked with the credential, one check over TLS, the
  state saved with the TLS address, `ca.pem` and the same credential, then
  every call over TLS), `TestJoin_RunAgainMovesAnAgentOnPlainHTTP` (the
  install script run again moves it with the script's CA and redeems
  nothing; a refused credential joins again; an unreachable TLS side keeps
  the state), and through the real one-port listener,
  `TestAgentChannel_JoinedAgentsMoveToTLSAndPlainCloses` (the real client
  asks for the CA over plain HTTP and heartbeats over TLS).
- **Refused once every Node has used TLS, open while one hasn't:**
  `TestAgentChannel_PlainHTTPClosesOnceEveryNodeUsedTLS` (open while b
  hasn't moved; a plain Node removed is noticed within a minute; then 403,
  one audit row; a restarted channel refuses at once; a later plain Node
  doesn't reopen it), `TestClosePlainAgentChannel_OnceEveryLiveCredentialUsedTLS`
  (a Node without a credential, a revoked credential and a Rejected or
  Removed Node don't hold it open; the first closing time is kept),
  `TestAgentChannel_AgentsMovingAtOnceClosePlainHTTPOnce` (six at once
  close it at once, audited once; with the old `TryLock` for a first use it
  failed 24 runs in 30), and the real-listener test above.
- Also: `TestAgentChannel_EachNodeRecordsItsFirstTLSUse`,
  `TestAgentChannel_CAForAnAgentMovingToTLS` (only the Node's own
  credential; 503 without a host or a certificate; the console's listener
  404s), `TestMove_StaysOnPlainHTTPUnlessTLSWorks` (404, 503, another CA, a
  plain or absent server, a wrong SHA-256, no CA: nothing saved, nothing
  else over TLS), `TestMove_RunTriesAgainAndLogsEachReasonOnce`,
  `TestMove_TakesTheStateJoinMoved`, `TestMove_PlainHTTPClosedSaysWhatToRun`,
  `TestDescribeNodeShowsItsAgentChannel`.
- Not live: T014's Verify is tests. Criterion 10 (an agent joined over HTTP
  moves on the L480) is T019's.
- From the reviews (`contract-guardian`: pass; `go-reviewer`: no blocker),
  fixed: the closing isn't cancelled by an agent hanging up; a first TLS use
  waits for a check in progress instead of skipping it (the closing could
  slip a minute); `run` takes a state `join` moved rather than replacing
  its pinned CA; a 403 once plain HTTP is closed says to run a new
  invitation's command; the Nodes keeping plain HTTP open are logged when
  the list changes and daily (a machine switched off and never removed
  holds it open, RP-305); `run` waits for the mover on shutdown. Left as
  is: the closed flag isn't re-read after a platform restore, since
  `serendipd` exits 75 and starts again once the store is in place; the
  closing's read-then-write transaction can't contend in-process (one
  connection, `busy_timeout` 5 s).
- For T016: the console's Nodes screen can show the channel from
  `status.agentTlsSince` (`tls`/`plain`, as the CLI does).

## T015: CLI and MCP

- **Do:** `serendip https …`, `serendip certificates …`, login trust by
  fingerprint and `--reset-trust`, the MCP tools (plan decisions 12, 13).
- **Files:** `cmd/serendip/**`.
- **Verify:** CLI tests: the first login stores the root after the yes, a
  different root later is refused naming both fingerprints, there's no
  flag that skips verification, and MCP's import never takes key material
  as an argument.

**Done as** (2026-12-25). What was built is in plan decisions 12 and 13,
"As built in T015". The trust is `cmd/serendip/trust.go`; `https ca` and
MCP's import from files are `cmd/serendip/https.go`.

Checks:
- `go test ./cmd/... ./api/... ./mcp/...`, `go vet`, gofmt pass. `-race`
  passes on `cmd/serendip`, `mcp` and `api/catalog`.
- The verify's four (`cmd/serendip/trust_test.go`, against the CLI's test
  world served over TLS as `https://serendip.localhost`, with sign-in at
  `https://identity.serendip.localhost`, both from a CA of the test's own
  that the world's `GET /v1/platform/https/ca` names):
  - **The first login keeps the root after the yes**
    (`TestLogin_KeepsThePlatformsRootAfterTheYes`): a no keeps nothing and
    signs nobody in. The yes shows the CA's name and SHA-256, keeps the root
    in `trusted-roots.json`, and signs in through the issuer under the host.
    A command, a renewal at the issuer, a second login (no question) and
    `serendip mcp` then verify with it.
  - **A different root later is refused naming both**
    (`TestLogin_ADifferentRootLaterIsRefusedNamingBoth`): a command signed
    in, one with an API key, login and login with the new root's
    `--ca-sha256` all fail. Each names both SHA-256s and `serendip login
    --reset-trust`, and the kept root doesn't change. `serendip mcp` refuses
    at start, naming them too. `--reset-trust` forgets the root and asks
    again.
  - **No flag skips verification** (`TestNoFlagSkipsVerification`):
    `--insecure` over TLS still refuses, curl's and kubectl's skip flags
    are unknown to login, and no non-test file in the package says
    `InsecureSkipVerify`.
  - **MCP's import never takes key material**
    (`TestMCP_CertificateImportTakesPathsNeverTheKey`): the tool's arguments
    are the two paths and `generation`, and the files' contents are what
    reached the API. A key that doesn't match, a file that isn't PEM, a
    missing file, a `key` argument and the CLI's own arguments are each
    refused, and only the matching pair is sent. No answer carries a file's
    contents, and `serendipd`'s `/mcp` has no import.
- Also: `TestLogin_CASHA256ForScripts` (`--yes` alone refuses, naming the
  SHA-256 to give; another SHA-256 is refused naming both; a malformed one
  is a usage error; colons and upper case are accepted; both flags are
  refused for an http server), `TestTrust_RootHoldsOnlyForTheServersNames`
  (the host and `identity.` under it verify; `other.localhost` and
  `evilserendip.localhost`, from the same CA, don't), `TestTrust_DamagedRootIsRefused`
  (a SHA-256 that isn't the certificate's, or an unreadable file, refuses
  every command; `--reset-trust` clears it),
  `TestTrust_ANameUnderTheServerFromAnotherRootIsRefused` (sign-in from
  another root is refused naming the kept root; the server's CA route is
  asked over TLS), `TestHTTPSCA` (prints, `--out`, `--json`, the API's
  503 reason) and `TestResourceMetadata_FollowsTheListenersOrigin` (api:
  the document and `/mcp`'s challenge name `https://D` over TLS and the
  plain origin on loopback).
- A mutation check: with the host rule accepting any name,
  `TestTrust_RootHoldsOnlyForTheServersNames` fails.
- From the review: `TestImportFromFiles_SendsOnlyThePair` (junk around the
  blocks, a key in the cert file, a combined file given twice, a block's
  headers: only the certificates and the one key are sent; a relative path,
  a directory, a file too large, a missing file and a key alone are
  refused), `TestFetchCA_ChecksTheAnswer` (a SHA-256 that isn't the
  certificate's, an answer that isn't PEM, a refusal's reason),
  `TestPresentedRoot_TakesOnlyACAThatVerifies` (a self-signed root that
  isn't a CA, a CA that didn't sign, the leaf alone, another name) and
  `TestTrust_RepeatedFailureAsksTheServerOnce`.
- Not live: T015's Verify is tests. On the bed the console sends its leaf
  alone and `GET /v1/platform/https/ca` answers the internal CA (checked
  with openssl and curl), which is the path the tests take. Criterion 15
  live is T018's. Running the CLI there needs `t034.test` and
  `identity.t034.test` to resolve to 127.0.0.1 on the desktop (the hosts
  file: an administrator's edit).

Beyond the task's list (cheap, found on the way):
- RFC 9728's document and `/mcp`'s `WWW-Authenticate` name the listener's
  origin (T011's note for T015). Without it, `serendip login --server
  https://D` refused the document as describing another server.
- RP-325 was missing from the register's summary table; it's there now.

Reviews:
- **go-reviewer:** no blockers. Fixed:
  - MCP's import sent the files whole once they held a matching pair:
    other blocks, a block's headers, and text around them went too (a
    combined file given as both sent the key in the certificate field). It
    now sends the parsed certificates and the one key, encoded anew. The
    tool's description asks the model to ask the person first, and it's
    marked destructive.
  - The files must be absolute paths to regular files (a pipe could hold
    the read open; `serendip mcp`'s working directory is its client's). An
    open's reason is read with `errors.As`, never `errors.Unwrap` alone.
  - A failure repeated by every call (`serendip mcp`, the watcher) asked
    the server's CA route each time; the presented root is now kept 5
    minutes per name and certificate.
  - `trustingTransport` passes `CloseIdleConnections` through. Writes of
    `trusted-roots.json` hold the CLI's lock and are synced before the
    rename.
  - The fallback when `SystemCertPool` fails is explained in a comment: a
    machine with no roots verifies nothing by default either.
  - Left as it is: trust is per host, not per port (documented: a
    certificate names hosts, not ports).
- `contract-guardian` isn't needed: nothing under `core/` or `providers/`
  changed.
- `docs/cli-and-mcp.md` describes the trust, the HTTPS and certificates
  commands, and MCP's import.

Risk register: RP-326 (the first yes is trust on first use), RP-327 (the
CLI on the node over loopback can't verify an https issuer from the
internal CA). Build vs adopt: the trust is a Built row; a skip-verify flag
and the machine's trust store are a Rejected one.

- **For T016:** the CA page could offer a copyable `serendip login --server
  https://D --ca-sha256 <sha256>` beside the download (RP-326's revisit).
  Show the SHA-256 as the API gives it (lower-case hex), as the CLI does.
- **For T021:** operations.md: `serendip login` against `https://D` (the
  question, `--ca-sha256`, `--reset-trust`), `serendip https ca` on the
  node, and RP-327's way round.
- **For T016 and T021** (found after the commit, on the bed through the
  desktop's hosts entries): Windows' own curl (Schannel) refuses the
  internal CA's certificates even with `--cacert`, because the CA publishes
  no revocation list (`CERT_TRUST_REVOCATION_STATUS_UNKNOWN`). With
  `--ssl-no-revoke`, both `https://t034.test/healthz` and
  `https://identity.t034.test/` answered 200. The CLI (Go) doesn't check
  revocation. The CA page's Windows steps should say so.

## T016: Console and the wizard page [P] [A]

- **Do:** the wizard's "Domain and certificates" page (with the check and
  the review), Settings › Domain and certificates, the certificates table,
  the banner, the CA download with per-OS steps (plan decision 14);
  `install.sh`'s port checks and last lines.
- **Files:** `ui/src/**`, `scripts/install.sh`.
- **Verify:** `vitest run` and `tsc` pass; testdata screenshots of each
  page on `serendip-t034`.

**Done as** (2026-12-25). What was built is in plan decision 14, "As built
in T016". The installer is `install/install.sh.tmpl` (there is no
`scripts/install.sh`).

Checks:
- `corepack pnpm typecheck` and `corepack pnpm test` pass: 31 files, 490
  tests. 28 are new: 11 in `ui/src/lib/https.test.ts`, 14 in
  `ui/src/screens/https.test.tsx`, and 3 in `nodes.test.tsx` (the platform
  rules and the agent channel).
  `corepack pnpm build` passes: first load 171.4 KiB gz of the 176 budget
  (170.4 before). The HTTPS screens load on demand: the settings page 4.3,
  the shared form 6.2, its rules 2.9 KiB gz. The banner's rules
  (`lib/certificateBanner.ts`) are the only first-load part.
- `go test ./install/...` passes. The rendered `install.sh` passes `sh -n`.
  Its port check, run against seven sets of ports in use: 80, 443 or 8443
  in use give a warning and an ok; 6443, the API's port or 10250 still
  refuse.
- Live on `serendip-t034` (`testdata/t016-walk.mjs`, headless Chrome,
  `t016-NN-*-{light,dark}.png`, each page's text in `t016-text/`, the logs
  `t016-walk-{settings,wizard}.log`; all checks pass):
  - **Settings › Domain and certificates** (01 to 11), on T016's
    `serendipd` against the bed's store. The setting, its five steps, the
    two certificates, and the CA with its SHA-256 as `GET
    /v1/platform/https/ca` gives it, plus the copyable `serendip login
    --server https://t034.test --ca-sha256 …`. Each system's steps, with
    Windows' `--ssl-no-revoke`. A check of the stored setting. The form on
    ACME (staging, Cloudflare) with the token shown as `(hidden)`.
  - **An upload of a test certificate** valid 8 days, for `t034.test` and
    `*.t034.test`, from a throwaway CA: its form (the key `(hidden)`), then
    the record, not in use. Then a `certificateHealth` rule, the switch to
    the upload (4 s), and the certificate `Expiring`. The banner showed on
    the overview and the alert fired within 20 s. The switch back to the
    internal CA took 7 s, and removing the upload went through its
    approval. Sign-in stayed at `https://identity.t034.test` throughout (no
    move in the log). The banner went, and the walk's rule went with its
    Alert (`?cascade=true`). The bed ends on the internal CA, generation
    and observed generation equal, every step `Applied`.
  - **The wizard** (21 to 24) can't be shown on the bed, which is set up.
    It ran on a fresh store against a new, empty kind cluster
    `serendip-t016w`: the Domain page with the address name recommended,
    its check passing for the machine's sslip.io name, own domain on ACME
    with the token `(hidden)`, and the review listing "https://lab.example.com/,
    a public CA, by ACME". It was never confirmed, and the cluster was
    deleted after. The installed page's CA section is covered by
    `https.test.tsx` (the bed's CA section is in 01).
  - Nothing secret in any screenshot or page text: before each shot, the
    walk empties password and key fields and checks that the page holds
    neither the admin password, the setup code, the test key nor the typed
    token. This machine's own addresses (LAN, Tailscale) are masked as
    documentation addresses (192.0.2.x, 2001:db8::x, so in sslip.io names),
    and each shot checks that none is left. The repo is public.
  - The Nodes screen's channel column isn't in the shots: kind has no
    agent, so the bed has no Node records. `nodes.test.tsx` covers it.
  - Headless Chrome ran with `--ignore-certificate-errors` on a throwaway
    profile. Pinning the CA's SPKI doesn't take, because the console sends
    its leaf alone (as T015 found).
- **A mistake on the way, and what it showed.** The first wizard run used
  a fresh store against the bed's own cluster. Spec 033's `decideSetup`
  saw the cluster's sign-in administrator and recorded the install as set
  up before spec 033 (`done`), so it started its platform setup: an OpenBao
  bootstrap, which refused (already initialized, no credentials), and
  `helm upgrade --install kgateway-crds`, which failed fetching the chart.
  It was stopped after about 8 s. The bed was checked after: its
  Certificates, Secrets, Gateway, helm revisions (17 is the bed's own
  restart), identity and console were all as before. `t016-bed.sh`'s
  wizard mode now refuses any cluster but `serendip-t016w`.
- Review (code-review, high): four findings, all fixed. (1) The change
  form saved against the generation polled last, not the one it opened
  on, so a change saved meanwhile was overwritten silently. It now keeps
  the spec and generation it opened with, and so does the upload form;
  a test shows the 409. (2) A check that answered after the form changed
  showed the old domain's report. `useCheck` now aborts and drops an answer
  for a form that has changed; tested. (3) The banner gave every troubled
  certificate the worst one's state: it now names each under its own.
  (4) The installer refused a machine with 80, 443 or 8443 in use, though
  plain HTTP uses none of them: now a warning that says to keep plain HTTP
  until they're free. The two new tests fail on the old code.
- Also fixed after looking at the shots: a certificate-only change said
  it restarts every app and moves sign-in. It restarts nothing, because
  the DataPlane takes only the domain (`EnsureAppsHTTPS`) and the gateway's
  ports stay the same, so the notice now says so (RP-317). The wizard says
  where sign-in will be, and that a later change of domain restarts the
  apps once. The ACME form now asks for the DNS account's guards (plan,
  network safety): two-factor sign-in, a one-zone token and a CAA record.
- Decisions: the CA downloads as DER (`.cer`), so `certutil -hashfile` and
  `shasum -a 256` print the API's fingerprint, with PEM (`.crt`) for Linux.
  The banner polls `GET /v1/platform/certificates` once a minute: one store
  row, no cluster call. It says nothing to someone who can't read it. The
  alert form offers `platformBackupHealth` beside `certificateHealth`,
  since both are platform-wide. Finish links to the new page. RP-317 and
  RP-326 have T016 notes.

## T017: Backup and restore

- **Do:** `https-secrets.json` in the platform backup's host part, written
  back before the reconciler's first pass on restore (plan decision 15).
- **Files:** `providers/backup/restic/platform.go`, `platformrestore.go`,
  `cmd/serendipd/restore_wiring.go`.
- **Verify:** tests; on `serendip-t034`, a backup, then a restore onto a
  fresh throwaway cluster serves a certificate from the same CA (same
  root SHA-256 in testdata).

**Done as** (2026-12-25). What was built is in plan decision 15, "As
built in T017". The files differ from the list: the restic provider needed
no change (its host files are any plain name), and the save and the
write-back are the Certificates provider's
(`providers/certificates/certmanager/backup.go`), called by
`cmd/serendipd/platformbackup.go` (the host file) and
`cmd/serendipd/restore_wiring.go` (the restore's Secrets step).

Checks:
- `go test ./core/store/sqlite/ ./core/reconcile/ ./cmd/serendipd/
  ./providers/certificates/... ./api/`, `go vet`, gofmt and
  `check-imports.sh` pass.
- Unit tests (`backup_test.go`, against the fake API with generated CAs):
  what's saved (the four Secrets, cert-manager's metadata kept, server
  fields and others' labels dropped, an unlabelled DNS or key pair Secret
  left out, a broken CA failing the save); a restore on a new cluster, and
  again with nothing written; replacing another install's CA (its
  Certificate, then its Secret, then the restored one; what it signed
  removed, what the restored CA or another issuer signed kept, a missing
  `ca.crt` counted as another's); a run failing at the account's write or
  at the old CA's removal, then run again to the same end; the same data
  with cert-manager's annotations missing written again; a type change;
  refusals (format, twice, another Secret, not a CA, no account key,
  another type, a DNS Secret Serendip didn't store) with nothing written or
  removed and no key in the error. `TestRestore_HTTPSSecretsFileNeeded`
  (format 3 without the file refused, format 2 restored),
  `TestRestoreCertificates` (what the step says), and the store
  preparation's `https` subtest.

Live on kind (`testdata/t017-live.py`, `t017-live.txt`), twice:
- **Round 1:** T017's build on the bed: the internal CA
  `b548fdb4…14656387`, OpenBao's certificate from it, `https://t034.test`
  and `https://identity.t034.test` verified with that CA alone. A vault on
  Garage, then a platform backup: format 3, the host part 7 files (6
  before). The bed stopped (memory), a new kind cluster `serendip-t034r` on
  the same ports, wired to the registry caches. `serendipd restore`: "the
  certificates' Secrets are back: serendip-internal-ca,
  serendip-acme-account" (T003's hand-made DNS Secret has no Serendip label,
  so it wasn't saved), and the new cluster's CA was the source's, with the
  same key, before `serendipd` ran there. Started paused: OpenBao's new
  certificate from the restored CA; the CA's Certificate Ready with no
  CertificateRequest and the same SHA-256. After the resume, both names
  served new leaves that a client holding only the source's CA verified
  (Python's `ssl` and `curl --cacert`); without it curl refused (exit 60).
- **Found in round 1, fixed:** the restored HTTPS setting said Ready on the
  new cluster through the whole paused review and for ~20 s after the
  resume: the old cluster's status, restored with the store (the script's
  first check ran early because of it). The restore's store preparation now
  makes every condition Unknown (`RestoredFrom`), as it does a Deployment's
  Ready (`core/store/sqlite/restoreprep.go`, `httpsNotApplied`).
- **Round 2,** with the fixed build: as operations.md says after a resume,
  a new kit and a platform backup of the restored install, restored onto
  another new cluster: the same CA through two restores; while paused every
  HTTPS condition read Unknown/`RestoredFrom`; Ready 25 s after the resume;
  every check of round 1 again PASS.
- Cleaned up: both target clusters, Garage and the registry caches are
  gone; the bed runs `D:\t034\serendipd-t017b.exe` again. The bed's store
  keeps the test vault `t017-eacbcc` (it lists the backup made into it, and
  its S3 store is gone); its policy is removed, so nothing is scheduled.

Reviews:
- **contract-guardian:** pass, no blockers. Taken: the restore's question
  now says the internal CA is replaced too (CLI and wizard); a broken
  certificate Secret failing every backup is RP-329. Left as is: a
  Certificate removed and the write then failing can't let cert-manager
  issue a new CA, since `serendipd` refuses to start while a restore is
  unfinished.
- **go-reviewer:** no blockers. Fixed: the "already there" check also
  compares the saved labels and annotations (cert-manager's adoption rests
  on them); a replaced CA's old Secret is removed before the write, so no
  owner reference or stale metadata stays; the step prints what it wrote
  even when a later write fails; comments on the JSON error without its
  cause (it could quote keys) and on the one-page list. New tests for each.
  Left as is: a `ca.crt` that can't be read counts as another CA's (the
  Secret is cert-manager's and is issued again; now in the doc comment).
- **contract-guardian, again** (the store preparation's change and the
  fixes above): pass, no blockers. Its notes were already covered: the
  preparation can't run twice on one store (a rerun for the same backup
  stops at `AlreadyDone` before anything is written), and the "audited"
  subtest counts the HTTPS row. Left as is: a CA Secret with the same data
  but other metadata is applied over, keeping any owner reference
  (cert-manager adds none by default).
- **oss-researcher:** cert-manager's trigger checks, read from its
  `release-1.21` source, back the replacement order (`VERSIONS.md`).

Risk register: RP-328 (the restore relies on cert-manager taking the
restored CA as issued), RP-329 (a broken certificate Secret fails every
platform backup); RP-281, RP-285 and RP-287 updated. Build vs adopt: the
save and write-back are a Built row; Velero or a `kubectl` dump a Rejected
one. `VERSIONS.md` has what cert-manager did.

## T018: Live check on kind

- **Do:** on `serendip-t034`, with Pebble and BIND: criteria 2 (on the
  test CA), 3, 4, 6, 7 (a short lifetime), 8, 11 (an install from before
  this spec, upgraded), 12, 13, 15, 16.
- **Files:** `specs/034-https/verification.md`, `testdata/t018-*`.
- **Verify:** each criterion PASS with its evidence in `verification.md`,
  or a finding fixed in the same task.

**Done as** (2026-12-26). Criteria 2 (on Pebble), 3, 4, 6, 7, 8, 11, 12,
13, 15 and 16 are PASS in `verification.md`, each with its evidence in
`testdata/t018-*`. The live script is staged (`t018-live.py <work> <stage>…`,
its log `t018-live.txt`); the console walks are `t018-walk.mjs`; criterion
11 ran on its own cluster through `t018-upgrade.py` (main's `c0478da`
installed, then this branch on the same store). The log keeps the FAIL lines
of the test's own wrong expectations, each corrected and run again
(`verification.md` names them).

Findings fixed in this task:
- An unlabelled Secret in the way of the DNS credentials or an uploaded
  pair answered 500. Now `reconcile.ErrForeignMaterial` (a
  `ForeignMaterialError` naming the Secret) → 409, worded in core: which
  Secret, and remove it.
- A certificate's status had no issuer: `CertificateStatus.issuer`, from
  the leaf, shown by the API, CLI, MCP and the console ("From").
- Nothing listed what clients must update after a change: `PUT
  /v1/platform/https` answers `clientUpdates`
  (`core/reconcile/https_clients.go`), shown by the CLI, MCP and the
  console ("What clients must update").
- The CLI showed `<`, `>`, `&` as `\u003c`…: `indentJSON` in its output.
- The console's changes were audited as `http`: a session-cookie request
  is now `console` (`api.ConsoleInterface`).
- `https.test.tsx` read the certificates table before its own request had
  answered, failing now and then under a full run; it waits for it.

Accepted, in the register: RP-330 (fixed DNS credentials wait for
cert-manager's next challenge retry, 732 s here) and RP-331 (an app's
reported URL can trail the setting's Ready by one 30 s resync).

Checks: `go test ./core/... ./providers/certificates/... ./api/...
./cmd/...` (29 packages), `go vet`, gofmt, `check-imports.sh`, `tsc
--noEmit` and `vitest run` (491 tests) pass; `contract-guardian` PASS twice
(its four first findings fixed: the JSON-escaped placeholders, the
clientUpdates logic moved from `api/` to core, the setting before a change
read under the lock, the CLI's wording; then the Secret's namespace in the
refusal and a comment).

## T019: Live check on the L480 (`lab.serendipinfra.com`)

- **Do:** with the user's DNS records and token: the setting through the
  console, Let's Encrypt staging, then production; the desktop as the
  other machine; the L480's agent moving to TLS; idle footprint before and
  after (criteria 1, 2, 5, 10, 17, 18).
- **Files:** `verification.md`, `testdata/t019-*`,
  `docs/risk-register.md` (footprint), `profiles/edge-1/bench/results/`.
- **Verify:** each criterion PASS with evidence; footprint recorded, an RP
  entry if over 10 MiB or 1% CPU.

**Done as** (2026-12-26). Criteria 1, 2 (Let's Encrypt staging, then
production), 5, 10, 17's address-name half and 18 are PASS on the L480 in
`verification.md`, with evidence in `testdata/t019-*` (`t019-live.py
<work> <stage>…`, its log `t019-live.txt`) and the footprint in
`profiles/edge-1/bench/results/2026-12-26-spec034-l480/`.
- **Part A** (`~/t034/root.sh`, root, by the person): the idle footprint,
  then the L480 upgraded from spec 033's preview release to this branch;
  its agent moved to the TLS channel and plain HTTP closed (criterion 10).
- **The setting** through the API to the Tailscale address's name with the
  internal CA (17), then through the console to `lab.serendipinfra.com` on
  Let's Encrypt staging with the person's Cloudflare token, then production
  through the API with the stored token (2), sign-in, the CLI and MCP over
  the https issuer (5). The `clients` stage ran again once the person had
  removed the internal CA from the desktop.
- **Criterion 1:** the L480 reinstalled from scratch (the person's choice):
  `t019-reinstall.sh` (teardown and a reboot, then `install.sh` from a
  preview built from this branch, served on the L480's loopback), the
  wizard in the desktop's browser with the LAN address's name and the
  internal CA, the CA trusted by its fingerprint, the console at
  `https://<name>/` with no tunnel and no warning.
- **Fixed in this task** (each verified live after the person swapped the
  build in): `4c4a1ff`, the gateway takes connections on the addresses
  `D`'s records name (`externalIPs`; Cilium without KPR serves no
  hostPort; RP-332, to replace before Kubernetes 1.40); `0dabcd3`, the ACME
  Issuer named after its directory, so staging→production issues again
  (RP-333); `2e8fff9`, the check's records leave out pod-network and public
  addresses (RP-334).
- **The "For T019" notes:** Envoy sees the node's own address, so RP-321
  stands; `SERENDIP_TLS_ADDR` stays on `*:8443` (RP-320 as accepted); H2:
  `serendipd` agrees `X25519MLKEM768`, kgateway 2.4.6's Envoy doesn't offer
  it.
- **Footprint:** HTTPS on adds about 11.6 MiB and 0.5% of a core (RP-335);
  spec 034's build with HTTPS off +0.95 MiB.

The L480 is now a fresh install of `preview-20261226-7cb8224` (the four
optional packages the wizard ticked, HTTPS on the LAN address's name with
the internal CA, no Projects); the old store, OpenBao's keys and units are
in `~/old-serendip-2026-12-26-t034-reinstall`, the agent's state in
`/root/t034-agent-backup-reinstall`.

## T020: Live check on Google Cloud: joining over TLS

- **Do:** a primary and two VMs: join one with the printed command, show a
  channel with another certificate refused before any code is sent, and
  the `SingleNodeEndpoints` condition (criteria 9, 17). Delete the VMs.
- **Files:** `verification.md`, `testdata/t020-*`.
- **Verify:** criteria 9 and 17 PASS with evidence; no VM left running.

**Done as** (2026-12-26). Criteria 9 and 17's more-than-one-Node half are
PASS in `verification.md`; the VMs are gone (`testdata/t020-vms-gone.txt`: no
instance, disk or address in the project).

- **The bed:** four VMs in the trial project (asia-southeast1-b, Ubuntu
  24.04.5, over IAP): `t020-vms.sh`, `t020-tunnel.sh`, SSH through
  `D:\t034\t020\ssh_config`. `t034-p` was installed by `install.sh` from
  `preview-20261226-e8c6c42`, built from this branch's HEAD in the release
  worktree (`D:\t033\wt`, now at `e8c6c42`) with `--base-url
  http://127.0.0.1:8099` and served on the VM's loopback. Set up through the
  release's Windows CLI with the setup code (`setup options`, `https check`,
  `review`, `confirm` with setup's recommended HTTPS choice, then `finish`
  signed in); the agent channel turned on as `operations.md` says.
- **Harness:** `t020-live.py` by stage (`serve install setup setup-after
  channel adopt join impostor refusal report walk leaks`, log
  `t020-live.txt`), `t020-impostor.py` (the impostor, on the VM being
  tested), `t020-walk.mjs` (the console, through `ssh -D` on `t034-p`, its
  Chrome accepting only the console's and the wildcard's keys with
  `--ignore-certificate-errors-spki-list`: no blanket
  `--ignore-certificate-errors`). Sign-in for the API is ThunderID's flow
  through an SSH forward to its Service, as in T019. Work files and test
  values are in `D:\t034\t020\work`.
- **Times:** install.sh 96 s; installed 172 s after confirm; the setting
  Ready 55 s later; the channel serving 31 s after the restart; the primary
  adopted in 37 s; n2 and n3 Joined 110 s and 121 s after their approvals;
  `SingleNodeEndpoints` True 16 s after n2 joined (the setting resyncs every
  30 s).
- **The impostor ran twice.** First on n3, which then joined with the same
  command. Three of that run's checks failed on the harness itself (its own
  `echo | openssl s_client` look sent a newline, logged as a request; its
  look-alike check compared the SAN's `critical` flag and missed a
  lower-case label). So it ran again on a fourth VM, `t034-n4` (e2-small,
  never joined), with the looks sending nothing (`</dev/null`), the SAN
  critical like the real one, each try in its own section of the impostor's
  log: every check passed (`t020-refusal.txt`). The invitation was revoked
  after.
- **Harness bugs fixed on the way (not the product's):** scp read a
  one-letter host (`p:`) as a Windows drive (now `ubuntu@p:`); a script sent
  to bash through Python's text-mode stdin arrived with CRLF line endings
  (now bytes), which stopped the first `channel` try at its first line with
  nothing changed; an unprivileged glob couldn't list the agent's 0700
  folder (the `kept` check reads `node.json` with sudo, re-run as its own
  stage).
- **Fixed:** the console's one-machine notice repeated the condition's
  message in its second sentence; it now says the console, sign-in and every
  app are reached through that machine alone
  (`ui/src/screens/HTTPSSettings.tsx`, `https.test.tsx`: 20 tests pass,
  typecheck clean).
- **Logged:** RP-336, the setting not Ready for about a minute after a
  restart while the capabilities re-check (RP-036's case).

## T021: Docs [A]

- **Do:** `gateway.md`, `identity.md`, `operations.md` (turning HTTPS on,
  DNS records, rebinding protection, the CA per OS, recovery over
  loopback, the agent channel), `secrets.md`, `deployment-profiles.md`,
  `capability-model.md`; the RP entries in plan "Risks"; RP-170/179 closed,
  RP-175/208/294 updated.
- **Files:** `docs/architecture/*.md`, `docs/risk-register.md`.
- **Verify:** every RP in the plan is in the register; no doc still says
  "HTTP only" or "until spec 034".

**Done as** (2026-12-26). Every RP that `plan.md`, `tasks.md` and
`verification.md` name (45) has an index row and an entry in
`docs/risk-register.md`; no doc says "HTTP only" or "until spec 034" but as
history (ADR 0034's context, RP-170's closed title, ADR 0029's note).

- **Register:** RP-303, RP-308, RP-309 and RP-310 written (the four were
  in the plan only); RP-304 and RP-305 had entries but no index rows.
  RP-170 and RP-179 closed; RP-175 and RP-208 updated (RP-208: the same CA
  now signs a certificate for `D`, and is in the backup); RP-294 was
  already fixed (T008). RP-303 is the plan's "ServiceLB holds 80 and 443
  on every node", rewritten for what T019 found: every Node answers through
  kube-proxy, not ServiceLB's pods; not measured with more than one Node.
- **`gateway.md`:** the HTTPS section completed from plan decisions 7 and
  8 as built (listeners, the console's backend, the Service and
  `externalIPs`, every Node answering, HSTS, apps' URLs, order, readiness,
  restarts, cost); the NodePort section and "Not done" brought up to date.
- **`identity.md`:** the issuer with HTTPS, `__Host-` cookies, the Origin
  per listener, the switch in the background, the route and its HSTS, the
  two relying parties, the CLI on the node (RP-327).
- **`operations.md`:** a new "HTTPS" section: choosing a domain and
  certificates, the check, what a change does, the DNS records (CAA,
  no-mail records, the DNS account as trust anchor), DNS-rebinding
  protection (dnsmasq, OpenWrt, Unbound), trusting the internal CA per
  system (the console's steps), certificates and renewal, recovery over
  loopback with an API key, the agent channel, where to use it.
- **Also:** `secrets.md` (the internal CA for the platform's names;
  platform credentials as Kubernetes Secrets, not OpenBao; the
  certificates in the platform backup), `deployment-profiles.md` (the names
  point at the primary, TLS joins, edge-1's cost), `capability-model.md`
  (the Certificates row), ADRs 0011 and 0029 (done notes),
  `profiles/small-3/README.md` (ports 80/443 and 8443),
  `GETTING-STARTED.md` (the wizard's HTTPS page; the console's URIs are
  registered by `serendipd` now).
- **Found and fixed (`bfdce48`):** sign-in at `identity.D` sent no HSTS.
  Plan decision 7 had it from a ResponseHeaderModifier on identity's route,
  T010 left a note for T012, and T012 moved the route to https without it,
  so a browser could click past a certificate warning at sign-in.
  `providers/identity/thunderid/route.go` adds `max-age=31536000` when the
  issuer is https; a unit test and a live test (`SERENDIP_IDENTITY_LIVE`).
  Applied to `serendip-t034` through the provider and checked with curl and
  the bed's CA (`testdata/t021-hsts.txt`): sign-in now answers with it, as
  the console does. The bed's `serendipd` still runs T018's build, which
  puts the old route back at its next re-ensure (24 h); T022's build
  carries the fix. contract-guardian: pass (its notes fixed: the task
  attributions in `gateway.md`, `build-vs-adopt.md`,
  `hardening-backlog.md` H3 and `plan.md`; the live test asserts the
  filter).

## T022: Close: reviews and verification

- **Do:** `go-reviewer`, `contract-guardian` and `/security-review` over
  the branch; fix what they find (or record why not); `verification.md`
  complete; PROGRESS.md; the epic's body.
- **Files:** any, `specs/034-https/verification.md`, `docs/PROGRESS.md`.
- **Verify:** every criterion PASS in `verification.md`; `go test ./...`,
  `go vet`, `vitest run` pass; every task issue closed.
- **Done as:** the reviews over the whole branch (`go-reviewer` in three
  parts, `contract-guardian`, `/security-review` in three slices with a
  false-positive check per finding); every finding fixed with a test, or
  recorded (`verification.md`, "T022's reviews"). Three blockers (a partial
  DNS credential change removed the others; a silent resolver used up the
  reconcile; a revert after a failed sign-in switch reported Ready), two
  security issues (stored DNS credentials followed a changed `acmeDNS`
  host; a Contributor choosing the domain could reach an Owner's sign-in,
  so changing the setting and the certificates is now an Owner's: plan
  decision 13 "As built in T022"), and the smaller ones listed there.
  RP-301, RP-312 and RP-323 notes; RP-337 to RP-339; hardening S13.
  `contract-guardian`'s second pass, over the fixes, blocked once: a
  person-only rule would have left two MCP tools answering only 403
  (dropped); its three smaller findings were fixed.
