package resource

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// KindHTTPS names the platform's HTTPS setting in the audit log (spec 034
// plan decision 4). It isn't a resource kind: the store keeps one setting,
// changed only through the HTTPS and certificates routes.
const KindHTTPS Kind = "PlatformHTTPS"

// KindImportedCertificate names an uploaded certificate where an Approval
// does: removing one is a delete, recorded with an Approval naming the
// certificate by its fingerprint (constitution 5). Like KindHTTPS, it isn't
// a stored resource kind.
const KindImportedCertificate Kind = "ImportedCertificate"

// SecretSet stands for a secret's value in API answers and audit diffs
// (plan decision 2): it says a value is set, never what it is. Sent back in
// a request, it keeps the stored value.
const SecretSet = "<set>"

// CertificateDNSCredentials is the Secret that holds the ACME source's DNS
// provider credentials. Serendip names it; a client can't.
const CertificateDNSCredentials = "serendip-acme-dns"

// DomainSource is where the platform domain D comes from (plan decision 1).
type DomainSource string

const (
	// DomainLocalhost is today's behaviour: plain HTTP on the gateway's node
	// port, no domain, no certificates. Every install starts here.
	DomainLocalhost DomainSource = "localhost"
	// DomainAddressName is a name that encodes an address of the primary
	// Node, from a public wildcard DNS service that answers each such name
	// with the address it encodes. Internal CA only: an ACME CA can't be
	// shown control of a zone nobody here owns.
	DomainAddressName DomainSource = "addressName"
	// DomainOwn is a name the operator controls and makes records for.
	DomainOwn DomainSource = "ownDomain"
)

// CertificateSource is where the platform's certificates come from (plan
// decision 2).
type CertificateSource string

const (
	// CertificateNone goes only with DomainLocalhost.
	CertificateNone CertificateSource = ""
	// CertificateInternalCA is Serendip's own CA, which clients trust by
	// its fingerprint.
	CertificateInternalCA CertificateSource = "internalCA"
	// CertificateACME is a public (or test) ACME CA, proven by DNS records
	// written through the operator's DNS provider.
	CertificateACME CertificateSource = "acme"
	// CertificateImported is a certificate and key the operator uploads.
	// Serendip doesn't renew it.
	CertificateImported CertificateSource = "imported"
)

// The certificates the platform serves (plan decision 3). The names are
// Serendip's; the Certificates provider decides where each key pair lives.
const (
	// CertificateWildcard covers *.D: sign-in and apps, served by the
	// gateway.
	CertificateWildcard = "serendip-wildcard"
	// CertificateConsole covers D: the console and API, served by
	// serendipd itself, so its key never sits in the gateway.
	CertificateConsole = "serendip-console"
	// CertificateAgentChannel covers the agent channel's address. It's
	// always from the internal CA, whatever the platform's source.
	CertificateAgentChannel = "serendip-agent-channel"
	// CertificateImportedKeyPair is the uploaded key pair, which serves
	// both D and *.D when the source is CertificateImported.
	CertificateImportedKeyPair = "serendip-imported"
)

// Conditions on the HTTPS setting (plan decision 4). Each reconciler step
// sets its own; Ready is True when every step's is.
const (
	HTTPSReady             = "Ready"
	HTTPSCertificatesReady = "CertificatesReady"
	HTTPSGatewayReady      = "GatewayReady"
	// HTTPSAppsReady is the application platform's step: apps' routes
	// and reported URLs on https.
	HTTPSAppsReady        = "AppsReady"
	HTTPSIdentityReady    = "IdentityReady"
	HTTPSConsoleListening = "ConsoleListening"
	// HTTPSSingleNodeEndpoints (informational) is True when there's more
	// than one Node but the names point at one: no failover (RP-309).
	HTTPSSingleNodeEndpoints = "SingleNodeEndpoints"
	// HTTPSPublicDNSName (informational) is True when D is an address
	// name, which depends on a public DNS service and the address (RP-308).
	HTTPSPublicDNSName = "PublicDNSName"
)

// Conditions on one certificate (plan decision 5).
const (
	CertificateReady         = "Ready"
	CertificateRenewing      = "Renewing"
	CertificateRenewalFailed = "RenewalFailed"
	CertificateExpiring      = "Expiring"
	CertificateExpired       = "Expired"
)

const (
	// CertificateExpiringWithin is how close to its end a certificate that
	// isn't renewing raises Expiring.
	CertificateExpiringWithin = 21 * 24 * time.Hour
	// CertificateRenewalFailedAfter is how long issuance may run, while a
	// challenge carries a reason, before RenewalFailed is set: a DNS
	// provider's refusal never fails the issuance itself (T003).
	CertificateRenewalFailedAfter = 10 * time.Minute
	// MinImportedValidity is how long an uploaded certificate must still
	// be valid when it's imported.
	MinImportedValidity = 7 * 24 * time.Hour
)

const (
	// MaxDomainLength leaves room under DNS's 253 for an app's name, a
	// 63-character label and a dot in front of D.
	MaxDomainLength = 253 - 64
	maxEmailLength  = 254
	maxURLLength    = 2048
	maxDNSSettings  = 16
	maxSettingValue = 1024
	// maxSecretName is the longest name a credentials Secret may have.
	maxSecretName = 253
)

var (
	dnsProviderRE = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,31}$`)
	settingKeyRE  = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9]{0,63}$`)
	secretNameRE  = regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
	allDigitsRE   = regexp.MustCompile(`^[0-9]+$`)
)

// HTTPSSpec is the platform's desired HTTPS setting: the domain, where it
// came from and where the certificates come from. Secrets (a DNS token, a
// key) never sit here: only the names of the Secrets that hold them.
type HTTPSSpec struct {
	DomainSource DomainSource `json:"domainSource"`
	// Domain is D: the console at D, sign-in at identity.D, apps at
	// <env>-<org>.D. Empty with DomainLocalhost.
	Domain            string            `json:"domain,omitempty"`
	CertificateSource CertificateSource `json:"certificateSource,omitempty"`
	// ACME is set with CertificateACME, and only then.
	ACME *ACMESettings `json:"acme,omitempty"`
}

// ACMESettings is an ACME CA and how to prove control of D to it.
type ACMESettings struct {
	// Directory is the CA's ACME directory URL (https).
	Directory string `json:"directory"`
	// Email is the ACME account's contact; optional.
	Email string  `json:"email,omitempty"`
	DNS   ACMEDNS `json:"dns"`
}

// ACMEDNS is the DNS provider that writes the challenge records. Which
// providers there are, and which settings each takes, is the Certificates
// provider's to say (reconcile.DNSProviderInfo).
type ACMEDNS struct {
	Provider string `json:"provider"`
	// CredentialsSecret names the Secret holding the provider's
	// credentials; empty when it takes none. Serendip names it.
	CredentialsSecret string `json:"credentialsSecret,omitempty"`
	// Settings are the provider's settings that aren't secret, such as a
	// zone or a name server.
	Settings map[string]string `json:"settings,omitempty"`
}

// HTTPSStatus is what the HTTPS reconciler last observed.
type HTTPSStatus struct {
	Status
	// ObservedGeneration is the generation these conditions are about.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
	// Certificates are the served certificates, by name.
	Certificates []CertificateStatus `json:"certificates,omitempty"`
	// Issuer is the identity issuer the identity step last made current;
	// empty until it has run (the issuer from install). A switch reads it
	// to sign in to the identity provider under the old issuer (plan
	// decision 10).
	Issuer string `json:"issuer,omitempty"`
	// GatewayAddresses are the addresses the gateway takes connections on
	// itself: the primary Node's that GatewayDomain's records name, as
	// the gateway step last found them (spec 034 T019). Kept across a
	// restart, so a failed look then doesn't take them off the gateway.
	GatewayAddresses []string `json:"gatewayAddresses,omitempty"`
	// GatewayDomain is the domain GatewayAddresses were found for.
	GatewayDomain string `json:"gatewayDomain,omitempty"`
}

// CertificateStatus is one served certificate as last observed.
type CertificateStatus struct {
	Name        string   `json:"name"`
	DNSNames    []string `json:"dnsNames,omitempty"`
	IPAddresses []string `json:"ipAddresses,omitempty"`
	// Source is where it came from: a CertificateSource.
	Source CertificateSource `json:"source,omitempty"`
	SHA256 string            `json:"sha256,omitempty"`
	// Issuer is the served leaf's issuer, a distinguished name: the CA
	// that signed it (a staging CA says so in its name).
	Issuer      string     `json:"issuer,omitempty"`
	NotBefore   *time.Time `json:"notBefore,omitempty"`
	NotAfter    *time.Time `json:"notAfter,omitempty"`
	RenewalTime *time.Time `json:"renewalTime,omitempty"`
	Status
}

// ImportedCertificate is what's kept of an uploaded certificate: names,
// fingerprint and dates. The key pair is in a Secret.
type ImportedCertificate struct {
	// SecretName is where the key pair is; Serendip names it.
	SecretName string `json:"secretName"`
	// SHA256 is the leaf's fingerprint, lower-case hex of its DER.
	SHA256 string `json:"sha256"`
	// Names are the leaf's DNS names.
	Names      []string  `json:"names"`
	Issuer     string    `json:"issuer,omitempty"`
	NotBefore  time.Time `json:"notBefore"`
	NotAfter   time.Time `json:"notAfter"`
	ImportedBy string    `json:"importedBy,omitempty"`
	ImportedAt time.Time `json:"importedAt"`
}

// HTTPSSetting is the stored setting: the desired spec, the uploaded
// certificate if any, and the reconciler's status.
type HTTPSSetting struct {
	Spec     HTTPSSpec            `json:"spec"`
	Imported *ImportedCertificate `json:"imported,omitempty"`
	Status   HTTPSStatus          `json:"status"`
	// Generation goes up with every change to Spec or Imported. Zero
	// means nothing was ever stored: the localhost default.
	Generation int64     `json:"generation"`
	UpdatedBy  string    `json:"updatedBy,omitempty"`
	UpdatedAt  time.Time `json:"updatedAt,omitzero"`
}

// DefaultHTTPS is the setting of an install that never chose: localhost.
func DefaultHTTPS() HTTPSSetting {
	return HTTPSSetting{Spec: HTTPSSpec{DomainSource: DomainLocalhost}}
}

// HTTPSCombinations are the valid combinations (plan decision 4): each
// domain source and the certificate sources it takes. Validate holds to
// them.
func HTTPSCombinations() map[DomainSource][]CertificateSource {
	return map[DomainSource][]CertificateSource{
		DomainLocalhost:   {CertificateNone},
		DomainAddressName: {CertificateInternalCA},
		DomainOwn:         {CertificateInternalCA, CertificateACME, CertificateImported},
	}
}

// On says whether HTTPS is on: any domain source but localhost.
func (s HTTPSSpec) On() bool { return s.DomainSource != DomainLocalhost }

// Validate checks s on its own: a known domain source with a domain of
// the right shape, and one of the valid combinations (plan decision 4):
// localhost with no certificate source; an address name with the
// internal CA; an own domain with any of the three. ACME settings go with
// the ACME source only. Whether an imported certificate covers D is
// checked against the stored one (ImportedCertificate.Covers).
func (s HTTPSSpec) Validate() error {
	switch s.DomainSource {
	case DomainLocalhost:
		if s.Domain != "" {
			return validationf("domain: localhost takes no domain")
		}
		if s.CertificateSource != CertificateNone {
			return validationf("certificateSource: localhost takes no certificate source")
		}
	case DomainAddressName:
		if err := ValidateDomain(s.Domain); err != nil {
			return err
		}
		if _, ok := AddressInName(s.Domain); !ok {
			return validationf("domain: an address name starts with the address, its dots as dashes (such as 192-168-1-22.example.io), not %q", s.Domain)
		}
		if s.CertificateSource != CertificateInternalCA {
			return validationf("certificateSource: an address name takes %s only, not %q: an ACME CA can't be shown control of its zone, and an uploaded certificate for it can't be had", CertificateInternalCA, s.CertificateSource)
		}
	case DomainOwn:
		if err := ValidateDomain(s.Domain); err != nil {
			return err
		}
		switch s.CertificateSource {
		case CertificateInternalCA, CertificateACME, CertificateImported:
		default:
			return validationf("certificateSource: %q isn't %s, %s or %s", s.CertificateSource, CertificateInternalCA, CertificateACME, CertificateImported)
		}
	default:
		return validationf("domainSource: %q isn't %s, %s or %s", s.DomainSource, DomainLocalhost, DomainAddressName, DomainOwn)
	}
	if (s.ACME != nil) != (s.CertificateSource == CertificateACME) {
		if s.ACME == nil {
			return validationf("acme: the %s source needs its settings", CertificateACME)
		}
		return validationf("acme: only the %s source takes ACME settings", CertificateACME)
	}
	if s.ACME != nil {
		return s.ACME.Validate()
	}
	return nil
}

// Validate checks the ACME settings' shapes. Whether the DNS provider is
// known and has its settings is the Certificates provider's to say.
func (a ACMESettings) Validate() error {
	u, err := url.Parse(a.Directory)
	switch {
	case a.Directory == "":
		return validationf("acme.directory: the CA's directory URL is required")
	case len(a.Directory) > maxURLLength || err != nil:
		return validationf("acme.directory: %q isn't a URL of at most %d characters", a.Directory, maxURLLength)
	case u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "":
		return validationf("acme.directory: %q must be an https URL with a host, and no user, query or fragment", a.Directory)
	}
	if a.Email != "" {
		addr, err := mail.ParseAddress(a.Email)
		if len(a.Email) > maxEmailLength || err != nil || addr.Address != a.Email || addr.Name != "" {
			return validationf("acme.email: %q isn't an email address", a.Email)
		}
	}
	return a.DNS.Validate()
}

// Validate checks the DNS provider's name, its credentials Secret's name
// and its settings' shapes.
func (d ACMEDNS) Validate() error {
	if !dnsProviderRE.MatchString(d.Provider) {
		return validationf("acme.dns.provider: %q isn't a DNS provider's name (a letter, then letters and digits, at most 32)", d.Provider)
	}
	if d.CredentialsSecret != "" && (len(d.CredentialsSecret) > maxSecretName || !secretNameRE.MatchString(d.CredentialsSecret)) {
		return validationf("acme.dns.credentialsSecret: %q isn't a Secret's name (lower-case letters, digits, '-' and '.', at most %d)", d.CredentialsSecret, maxSecretName)
	}
	if len(d.Settings) > maxDNSSettings {
		return validationf("acme.dns.settings: at most %d", maxDNSSettings)
	}
	for k, v := range d.Settings {
		if !settingKeyRE.MatchString(k) {
			return validationf("acme.dns.settings: %q isn't a setting's name (a letter, then letters and digits, at most 64)", k)
		}
		if len(v) > maxSettingValue || strings.ContainsAny(v, "\r\n\x00") {
			return validationf("acme.dns.settings.%s: at most %d characters on one line", k, maxSettingValue)
		}
	}
	return nil
}

// ValidateCredentialNames checks the names of DNS credentials written with
// a change: each a field's name (the shape of a setting's), and once.
func ValidateCredentialNames(names []string) error {
	if len(names) > maxDNSSettings {
		return validationf("acme.dns.credentials: at most %d", maxDNSSettings)
	}
	for i, n := range names {
		if !settingKeyRE.MatchString(n) {
			return validationf("acme.dns.credentials: %q isn't a credential's name (a letter, then letters and digits, at most 64)", n)
		}
		if slices.Contains(names[:i], n) {
			return validationf("acme.dns.credentials: %q is named twice", n)
		}
	}
	return nil
}

// ValidateDomain checks D's syntax: lower-case, at least two labels, each
// a DNS label, a last label that isn't all digits (so not an address), at
// most MaxDomainLength, with no wildcard or trailing dot. Names that never
// resolve through DNS (localhost, .local, .invalid) are refused.
func ValidateDomain(d string) error {
	if d == "" {
		return validationf("domain: required")
	}
	if len(d) > MaxDomainLength {
		return validationf("domain: %q is longer than %d characters, which leaves no room for an app's name under it", d, MaxDomainLength)
	}
	if d != strings.ToLower(d) {
		return validationf("domain: %q must be lower-case", d)
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return validationf("domain: %q needs at least two labels, such as lab.example.com", d)
	}
	for _, l := range labels {
		if len(l) > 63 || !dnsLabelRE.MatchString(l) {
			return validationf("domain: %q has a label %q that isn't a DNS label (lower-case letters, digits and '-', at most 63, no '-' at either end)", d, l)
		}
	}
	last := labels[len(labels)-1]
	switch {
	case allDigitsRE.MatchString(last):
		return validationf("domain: %q is an address, not a name", d)
	case last == "localhost", last == "local", last == "invalid":
		return validationf("domain: %q is under .%s, which DNS doesn't resolve", d, last)
	}
	return nil
}

// NormalizeDomain is d as Validate wants it: trimmed, lower-case, without
// a trailing dot. It doesn't validate.
func NormalizeDomain(d string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
}

// AddressName is the address name for addr under suffix (a wildcard DNS
// service's zone): addr's dots as dashes, then suffix. IPv4 only: an IPv6
// address's dashes can start a label, which isn't a DNS label.
func AddressName(addr netip.Addr, suffix string) (string, error) {
	if !addr.Is4() {
		return "", validationf("address: %s isn't an IPv4 address; an address name takes IPv4 only", addr)
	}
	suffix = NormalizeDomain(suffix)
	if suffix == "" {
		return "", validationf("address name: the wildcard DNS service's zone is required")
	}
	d := strings.ReplaceAll(addr.String(), ".", "-") + "." + suffix
	if err := ValidateDomain(d); err != nil {
		return "", err
	}
	return d, nil
}

// AddressInName is the IPv4 address an address name's first label
// encodes, and whether it encodes one.
func AddressInName(d string) (netip.Addr, bool) {
	first, rest, ok := strings.Cut(d, ".")
	if !ok || rest == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(strings.ReplaceAll(first, "-", "."))
	if err != nil || !addr.Is4() || strings.ReplaceAll(addr.String(), ".", "-") != first {
		return netip.Addr{}, false
	}
	return addr, true
}

// PlatformNames are the names served under D: the console at D, sign-in
// at identity.D, apps under the wildcard.
func PlatformNames(d string) (console, identity, wildcard string) {
	return d, "identity." + d, "*." + d
}

// Covers says whether c serves both D and *.D, naming what's missing.
func (c ImportedCertificate) Covers(d string) error {
	var missing []string
	for _, want := range []string{d, "*." + d} {
		if !slices.ContainsFunc(c.Names, func(n string) bool { return strings.EqualFold(n, want) }) {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		return validationf("imported certificate: it doesn't name %s; it must name both %s and *.%s", strings.Join(missing, " or "), d, d)
	}
	return nil
}

// ErrImportedCertificate wraps why an upload was refused.
var ErrImportedCertificate = errors.New("imported certificate refused")

// ParseImportedCertificate checks an upload (plan decision 2): PEM, a
// leaf that isn't a CA, with DNS names, for server use, its key matching,
// valid from now for at least MinImportedValidity. Intermediates may
// follow the leaf; their chain isn't checked here, because only clients
// know the roots they trust. It answers what's kept of it; SecretName, ImportedBy
// and ImportedAt are the caller's. Whether it covers D is Covers.
func ParseImportedCertificate(certPEM, keyPEM []byte, now time.Time) (ImportedCertificate, error) {
	refuse := func(format string, a ...any) (ImportedCertificate, error) {
		return ImportedCertificate{}, fmt.Errorf("%w: %w: %s", ErrValidation, ErrImportedCertificate, fmt.Sprintf(format, a...))
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return refuse("the certificate and key don't load as a pair: %v", err)
	}
	leaf := pair.Leaf
	if leaf == nil {
		if leaf, err = x509.ParseCertificate(pair.Certificate[0]); err != nil {
			return refuse("the certificate doesn't parse: %v", err)
		}
	}
	switch {
	case leaf.IsCA:
		return refuse("the first certificate is a CA's; put the server's certificate first, then its intermediates")
	case len(leaf.DNSNames) == 0:
		return refuse("the certificate names no DNS names")
	case len(leaf.ExtKeyUsage) > 0 && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(leaf.ExtKeyUsage, x509.ExtKeyUsageAny):
		return refuse("the certificate isn't for servers (no serverAuth in its extended key usage)")
	case leaf.KeyUsage != 0 && leaf.KeyUsage&(x509.KeyUsageDigitalSignature|x509.KeyUsageKeyEncipherment) == 0:
		return refuse("the certificate's key usage allows neither digitalSignature nor keyEncipherment, so TLS can't use it")
	case now.Before(leaf.NotBefore):
		return refuse("the certificate isn't valid until %s", leaf.NotBefore.UTC().Format(time.RFC3339))
	case leaf.NotAfter.Sub(now) < MinImportedValidity:
		return refuse("the certificate ends %s; it must be valid for at least %d more days", leaf.NotAfter.UTC().Format(time.RFC3339), int(MinImportedValidity/(24*time.Hour)))
	}
	sum := sha256.Sum256(leaf.Raw)
	names := make([]string, len(leaf.DNSNames))
	for i, n := range leaf.DNSNames {
		names[i] = strings.ToLower(n)
	}
	return ImportedCertificate{
		SHA256:    hex.EncodeToString(sum[:]),
		Names:     names,
		Issuer:    leaf.Issuer.String(),
		NotBefore: leaf.NotBefore.UTC(),
		NotAfter:  leaf.NotAfter.UTC(),
	}, nil
}

// Validate checks the stored record's own fields.
func (c ImportedCertificate) Validate() error {
	switch {
	case c.SecretName == "" || len(c.SecretName) > maxSecretName || !secretNameRE.MatchString(c.SecretName):
		return validationf("imported certificate: secretName %q isn't a Secret's name", c.SecretName)
	case len(c.SHA256) != 64 || strings.Trim(c.SHA256, "0123456789abcdef") != "":
		return validationf("imported certificate: sha256 must be 64 lower-case hex digits")
	case len(c.Names) == 0:
		return validationf("imported certificate: names are required")
	case !c.NotAfter.After(c.NotBefore):
		return validationf("imported certificate: notAfter must be after notBefore")
	}
	return nil
}

func validationf(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrValidation}, a...)...)
}
