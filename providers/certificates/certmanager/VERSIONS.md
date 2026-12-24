# Certificates provider (cert-manager): versions and facts checked live

cert-manager **1.21.2** (`quay.io/jetstack/cert-manager-controller:v1.21.2`),
installed by the application platform's setup (RP-302). APIs used:
`cert-manager.io/v1` (Issuer, Certificate) and `acme.cert-manager.io/v1`
(Order, Challenge, read only). Spec 036's internal CA (`serendip-internal-ca`,
its Issuer and Secret in `serendip-system`) is read, never written.

## Spec 034, T003 (2026-12-24)

Detail: `specs/034-https/testdata/t003-*`.

- An ACME Issuer with the RFC2136 solver and a test CA in `caBundle` issues
  a wildcard and an apex Certificate; `renewalTime` is at two thirds of the
  life.
- **A DNS provider refusing the record fails nothing:** the Certificate stays
  `Issuing=True`, its Challenge `pending` with `status.reason` (`DNS update
  failed: dns: bad authentication`), retried without end. Fixing the
  credential lets the same issue finish.
- **The CA refusing an order:** `Issuing=False` reason `Failed` with the
  ACME problem in the message, `lastFailureTime`, `failedIssuanceAttempts`;
  `Ready=False DoesNotExist` with no earlier certificate.

## Spec 034, T007 (2026-12-24)

Checked on the kind bed `serendip-t034`. The fixtures in `testdata/` are
real objects from it (keys replaced by a placeholder, Pebble's CA left out).

- **DNS-01 solvers in the installed Issuer CRD** (webhook left out):
  `acmeDNS` (`host`, `accountSecretRef`), `akamai`
  (`serviceConsumerDomain`, three `…SecretRef`s), `azureDNS`
  (`subscriptionID`, `resourceGroupName` required; `tenantID`, `clientID`,
  `clientSecretSecretRef`, `hostedZoneName`, `environment`,
  `managedIdentity`, `zoneType`), `cloudDNS` (`project` required,
  `hostedZoneName`, `serviceAccountSecretRef`), `cloudflare`
  (`apiTokenSecretRef`; `apiKeySecretRef` and `email` for the legacy key,
  not offered), `digitalocean` (`tokenSecretRef`), `rfc2136` (`nameserver`
  required, `tsigKeyName`, `tsigAlgorithm`, `tsigSecretSecretRef`,
  `protocol` TCP/UDP), `route53` (`region`, `hostedZoneID`, `role`,
  `accessKeyID[SecretRef]`, `secretAccessKeySecretRef`, `auth`). The ACME
  block also has `profile`, `preferredChain`, `externalAccountBinding`,
  `skipTLSVerify` (none used).
- **Linking a challenge to its Certificate:** an Order carries the
  annotations `cert-manager.io/certificate-name` and
  `cert-manager.io/certificate-revision` (the revision it issues: the
  Certificate's `status.revision` + 1, or 1 before the first). A Challenge
  carries no annotation; its owner is the Order. The provider matches
  owners by UID.
- **A condition may lack `lastTransitionTime`** (seen on a Certificate's
  `Ready` after a manual renewal); every time is optional when read.
- **A Certificate's Secret stays after the Certificate is deleted**
  (cert-manager's default, no owner reference), so `RemoveCertificate`
  deletes both.
- **A registered ACME Issuer keeps its account when only the directory's
  path changes on the same host:** generation 3 with a wrong path still
  reported `ACMEAccountRegistered`. A new Issuer with the wrong path gets
  `Ready=False ErrRegisterACMEAccount` ("HTTP 404 … not an RFC 8555
  problem document") within seconds. Let's Encrypt's staging and production
  are different hosts, so that switch registers again.
- **The platform's Helm upgrade of cert-manager replaces hand-set values:**
  T003's test-only `extraArgs` (the DNS-01 self-check on BIND) were gone
  after the platform's install (Helm revision 6), so the self-check asked the
  cluster DNS and a new challenge got `SERVFAIL` on the SOA lookup. Test beds
  make the test zone resolvable through the cluster's DNS instead (T018).
- The live test (`live_test.go`, `SERENDIP_CERTS_LIVE=1`) passed: the
  rendered objects pass cert-manager's webhook, the agent channel's
  certificate is issued for an IP and chains to `CACertificate()`, a second
  apply leaves the `resourceVersion` alone, and the ACME Issuer registers
  with Pebble through RFC2136 settings.

## Cloudflare's API, for the token check (researched 2026-12-24)

From developers.cloudflare.com/api and cert-manager's solver source
(`pkg/issuer/acme/dns/cloudflare`):

- cert-manager finds the zone by `GET /zones?name=<suffix>`, the longest
  suffix of the name first, and takes the first result; it then lists
  `/zones/{id}/dns_records?type=TXT…`, creates the record (TTL 60) and
  deletes it. It decides by the body's `success`, not the HTTP status, and
  never calls `/user/tokens/verify`.
- `/zones?name=` is an exact match; its `per_page` is 5–50, so it isn't
  sent. Listing `/dns_records` needs DNS Read or DNS Edit; its documented
  `per_page` starts at 1, but a review recalled 5, so the check sends 5,
  valid either way (T019 runs it against Cloudflare).
- The error codes for a bad token aren't documented (seen: 6003/6111 for a
  malformed header, 9109 for no access, 10000 "Authentication error"); the
  check quotes whatever comes back.
- No endpoint shows a token its own permissions without API Tokens Read, so
  write access can't be checked without writing (RP-311).

## Requirements and health

- **No `Requirements` value:** the provider installs nothing and runs no
  pod. cert-manager's cost is counted with the application platform that
  installs it (RP-302).
- **No health probe of its own:** the HTTPS reconciler reads the issuer's
  and the certificates' conditions on every pass (spec 034 plan decision 5)
  and reports them as the setting's conditions; a cluster without
  cert-manager answers errors there.
- **The platform's issuer is held in memory:** `EnsureCertificate` for the
  platform's issuer refuses until `EnsureIssuer` has succeeded in this
  process, so the reconciler runs the issuer step first on every pass.

## Re-check on an upgrade

The solver field names (the CRD), the Order annotations, the two failure
shapes (T003), the account kept on a directory change, and whether the
platform's chart still installs cert-manager.
