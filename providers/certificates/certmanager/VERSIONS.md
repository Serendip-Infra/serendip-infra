# Certificates provider (cert-manager): versions and facts checked live

cert-manager **1.21.2** (`quay.io/jetstack/cert-manager-controller:v1.21.2`),
installed by the application platform's setup (RP-302). APIs used:
`cert-manager.io/v1` (Issuer, Certificate) and `acme.cert-manager.io/v1`
(Order, Challenge, read only). Spec 036's internal CA (`serendip-internal-ca`,
its Issuer and Secret in `serendip-system`) is read, and written only by
`serendipd restore`, before `serendipd` starts (T017 below).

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

## Spec 034, T017 (2026-12-25)

Checked on kind, twice: a platform backup of `serendip-t034`, restored onto a
new cluster (`specs/034-https/testdata/t017-live.*`).

- **A restored Secret is taken as issued:** with the CA's Secret written back
  (data, type, cert-manager's `cert-manager.io/*` annotations and the
  `controller.cert-manager.io/fao` label) before its Certificate exists, the
  Certificate went Ready ("Certificate is up to date and has not expired")
  with no CertificateRequest and no `status.revision`: the certificate stayed
  the same byte for byte. From the source (`release-1.21`,
  `internal/controller/certificates/policies/checks.go`, read by
  oss-researcher): the certificate-name annotation triggers only when it's
  there and differs (`SecretCertificateNameAnnotationsMismatch`); the
  issuer annotations' check says the same in its doc comment; with no
  request for the current revision, `CurrentCertificateRequestMismatchesSpec`
  falls back to the Secret's names against the spec
  (`FuzzyX509AltNamesMatchSpec`).
- **A replaced key would be issued again:** `SecretPublicKeyDiffersFromCurrentCertificateRequest`
  (in the default trigger chain) issues anew when the Secret's key doesn't
  match the CSR of the Certificate's current request (reason
  `SecretMismatch`). So where another CA is there, the restore removes the
  CA's Certificate before replacing its Secret (from the source and unit
  tests; not seen live).
- **No owner references by default:** the chart's
  `enableCertificateOwnerRef` is `false`, so an issued Secret outlives its
  Certificate's removal, and the restore removes the Secret itself.
- **The secrets list by label:** every Secret cert-manager issues carries
  `controller.cert-manager.io/fao: "true"` and `cert-manager.io/issuer-name`
  / `issuer-kind`; the restore finds what another CA signed by those and
  `ca.crt`.
- **The ACME account's Secret** (`serendip-acme-account`) is Opaque with
  `tls.key` and `app.kubernetes.io/managed-by: cert-manager`; a DNS Secret
  made by hand (T003's, no `serendip.dev/certificate-material` label) is left
  out of the backup.

## Spec 034, T019 (the L480, 2026-12-26)

- cert-manager issues a Certificate again when its `issuerRef` changes,
  not when the Issuer it names changes. With one ACME Issuer name, a change
  from Let's Encrypt staging to production re-registered the account at
  production (`ACMEAccountRegistered`) but kept serving staging's
  certificates, both Ready, so the setting was Ready in 5 s. The Issuer is
  now named after its directory (`ACMEIssuer`: `serendip-acme-` and 10 hex
  digits of its SHA-256), so a new directory is a new `issuerRef`; the
  others Serendip made (the label `app.kubernetes.io/managed-by=serendip`)
  are removed, the name from before T019 too. The account key stays one
  Secret, which registered at both directories.

## Re-check on an upgrade

The solver field names (the CRD), the Order annotations, the two failure
shapes (T003), the account kept on a directory change, a reissue on an
`issuerRef` change only (T019), whether the
platform's chart still installs cert-manager, and that a restored Secret is
still taken as issued (T017: no CertificateRequest for the CA after a
restore; RP-328).
