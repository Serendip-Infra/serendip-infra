package reconcile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// CapabilityCertificates is the Certificates capability (spec 034 plan
// decision 6): issuing, renewing and storing the platform's own
// certificates.
const CapabilityCertificates = "certificates"

// SecretRef is where a served key pair is kept, for whatever serves it
// (the gateway, serendipd's console listener).
type SecretRef struct {
	Namespace string
	Name      string
}

// IssuerSpec is the issuer the platform's certificates come from, by
// source. Imported needs no issuer: the uploaded key pair is served as it
// is.
type IssuerSpec struct {
	Source resource.CertificateSource
	// ACME is set with resource.CertificateACME.
	ACME *resource.ACMESettings
}

// CertificateIssuer is which issuer a certificate comes from.
type CertificateIssuer string

const (
	// IssuerPlatform is the one EnsureIssuer made for the platform's
	// source (the internal CA or ACME).
	IssuerPlatform CertificateIssuer = "platform"
	// IssuerInternalCA is always the internal CA, whatever the platform's
	// source (the agent channel's certificate).
	IssuerInternalCA CertificateIssuer = "internalCA"
)

// CertificateSpec is one certificate to keep issued and renewed.
type CertificateSpec struct {
	// Name is one of resource.CertificateWildcard, CertificateConsole or
	// CertificateAgentChannel.
	Name        string
	DNSNames    []string
	IPAddresses []string
	Issuer      CertificateIssuer
}

// CertificateObservation is what the provider sees of one certificate.
// The HTTPS reconciler turns it into resource.CertificateStatus and its
// conditions (plan decision 5), so the rules live in core.
type CertificateObservation struct {
	// Found is false when no such certificate exists (yet).
	Found       bool
	DNSNames    []string
	IPAddresses []string
	// SHA256 is the served leaf's fingerprint, lower-case hex; empty
	// before the first issue.
	SHA256 string
	// Issuer is the served leaf's issuer, its distinguished name (as
	// crypto/x509 writes it): which CA, so a staging CA shows as one.
	Issuer      string
	NotBefore   *time.Time
	NotAfter    *time.Time
	RenewalTime *time.Time
	// Ready is whether a valid key pair is served; ReadyReason and
	// ReadyMessage say why not.
	Ready        bool
	ReadyReason  string
	ReadyMessage string
	// Issuing is whether an issue or renewal runs, and since when.
	Issuing      bool
	IssuingSince *time.Time
	// LastFailure, FailedAttempts and FailureMessage are the CA's last
	// refusal (an order or a validation failed).
	LastFailure    *time.Time
	FailedAttempts int
	FailureMessage string
	// ChallengeReason is a pending challenge's last error, such as a DNS
	// provider refusing the record. That never fails the issuance itself,
	// which retries without end (T003).
	ChallengeReason string
}

// CertificateProvider is the Certificates capability's interface: an
// issuer per source, the platform's certificates from it, and where their
// key pairs are.
type CertificateProvider interface {
	// EnsureIssuer makes the issuer for spec's source exist as described.
	// The internal CA's issuer is the Secrets capability's and is only
	// read; imported needs none.
	EnsureIssuer(ctx context.Context, spec IssuerSpec) error
	// EnsureCertificate makes spec's certificate exist as described; the
	// provider issues and renews it.
	EnsureCertificate(ctx context.Context, spec CertificateSpec) error
	// RemoveCertificate removes a certificate and its key pair. A no-op
	// when it doesn't exist.
	RemoveCertificate(ctx context.Context, name string) error
	// Certificate observes one certificate.
	Certificate(ctx context.Context, name string) (CertificateObservation, error)
	// SecretRef is where name's key pair is (a certificate, or an
	// uploaded key pair).
	SecretRef(name string) SecretRef
	// CACertificate is the internal CA's certificate, PEM.
	CACertificate(ctx context.Context) ([]byte, error)
}

// CertificateMaterial keeps the secrets the issuers read: an uploaded key
// pair and a DNS provider's credentials. They never pass through the
// store (plan decision 2, RP-301).
type CertificateMaterial interface {
	// PutKeyPair stores an uploaded key pair as name, replacing any.
	PutKeyPair(ctx context.Context, name string, certPEM, keyPEM []byte) error
	// PutDNSCredentials stores a DNS provider's credentials as name. With
	// keepOthers the stored ones values doesn't name stay (a change that
	// keeps the DNS provider and its settings replaces only what it
	// sends); without it name holds values alone.
	PutDNSCredentials(ctx context.Context, name string, values map[string][]byte, keepOthers bool) error
	// RemoveSecret removes what PutKeyPair or PutDNSCredentials stored. A
	// no-op when it doesn't exist; a Secret by that name that they didn't
	// store is left alone and refused (ErrForeignMaterial).
	RemoveSecret(ctx context.Context, name string) error
	// HasMaterial says whether PutKeyPair or PutDNSCredentials stored
	// name: the HTTPS reconciler sees that the DNS credentials are there
	// before it applies the issuer that reads them (RP-314).
	HasMaterial(ctx context.Context, name string) (bool, error)
}

// ErrForeignMaterial is a Certificates provider's answer when the object it
// would keep certificate material in (the DNS credentials, an uploaded key
// pair) is there already and it didn't store it: that object is left as it
// is, and the change waits until someone removes it. The API answers 409:
// sending the change again can't help.
var ErrForeignMaterial = errors.New("Serendip didn't store it, so it's left as it is")

// ForeignMaterialError is ErrForeignMaterial with where the object is, so
// the refusal can say which one to remove.
type ForeignMaterialError struct{ Secret SecretRef }

func (e *ForeignMaterialError) Error() string {
	return fmt.Sprintf("Secret %s/%s: %v", e.Secret.Namespace, e.Secret.Name, ErrForeignMaterial)
}

func (e *ForeignMaterialError) Unwrap() error { return ErrForeignMaterial }

// ErrDNSCheckUnsupported is CheckDNSCredentials' answer for a DNS provider
// whose credentials it can't check without issuing.
var ErrDNSCheckUnsupported = errors.New("this DNS provider's credentials can't be checked before issuing")

// DNSField is one setting or credential a DNS provider takes.
type DNSField struct {
	Name string
	// Secret fields go to the credentials Secret, never the store.
	Secret   bool
	Required bool
	// With names a setting that makes this field needed: an optional
	// credential that's used only when that setting is set (a TSIG
	// secret with its key's name).
	With string
	// Description says what to enter, for people.
	Description string
}

// Needed says whether f must be given for settings: it's required, or the
// setting it goes with is set.
func (f DNSField) Needed(settings map[string]string) bool {
	return f.Required || (f.With != "" && settings[f.With] != "")
}

// DNSProviderInfo is one DNS provider the ACME source can write challenge
// records through.
type DNSProviderInfo struct {
	// Name is the value of resource.ACMEDNS.Provider.
	Name  string
	Title string
	// Tested says Serendip has run it live; others are supported by the
	// issuer but not tested here (plan decision 2).
	Tested bool
	Fields []DNSField
}

// DNSValidator lists the DNS providers and checks their credentials
// (plan decision 1's check).
type DNSValidator interface {
	DNSProviders() []DNSProviderInfo
	// CheckDNSCredentials checks that credentials can write records for
	// domain through dns's provider, without issuing anything. With no
	// credentials given, the stored ones in dns.CredentialsSecret are
	// checked. nil is a pass; ErrDNSCheckUnsupported says it can't tell;
	// any other error says what's wrong.
	CheckDNSCredentials(ctx context.Context, dns resource.ACMEDNS, credentials map[string][]byte, domain string) error
}

// ValidateDNSProvider checks dns against the providers on offer: a known
// provider, every needed setting and credential present (DNSField.Needed),
// no setting it doesn't take, and no secret field among the settings. credentials are the secret
// fields given with it (their names only are checked); hasStored says a
// credentials Secret is already stored, so required secret fields may be
// left out.
func ValidateDNSProvider(providers []DNSProviderInfo, dns resource.ACMEDNS, credentials []string, hasStored bool) error {
	i := slices.IndexFunc(providers, func(p DNSProviderInfo) bool { return p.Name == dns.Provider })
	if i < 0 {
		names := make([]string, len(providers))
		for j, p := range providers {
			names[j] = p.Name
		}
		return fmt.Errorf("%w: acme.dns.provider: %q isn't one of %v", resource.ErrValidation, dns.Provider, names)
	}
	fields := providers[i].Fields
	field := func(name string) (DNSField, bool) {
		j := slices.IndexFunc(fields, func(f DNSField) bool { return f.Name == name })
		if j < 0 {
			return DNSField{}, false
		}
		return fields[j], true
	}
	for k := range dns.Settings {
		f, ok := field(k)
		switch {
		case !ok:
			return fmt.Errorf("%w: acme.dns.settings: %s doesn't take %q", resource.ErrValidation, dns.Provider, k)
		case f.Secret:
			return fmt.Errorf("%w: acme.dns.settings: %q is a secret; send it as a credential", resource.ErrValidation, k)
		}
	}
	for _, k := range credentials {
		if f, ok := field(k); !ok || !f.Secret {
			return fmt.Errorf("%w: acme.dns.credentials: %s takes no credential %q", resource.ErrValidation, dns.Provider, k)
		}
	}
	for _, f := range fields {
		if !f.Needed(dns.Settings) {
			continue
		}
		if f.Secret && !hasStored && !slices.Contains(credentials, f.Name) {
			return fmt.Errorf("%w: acme.dns.credentials: %s needs %q", resource.ErrValidation, dns.Provider, f.Name)
		}
		if !f.Secret && dns.Settings[f.Name] == "" {
			return fmt.Errorf("%w: acme.dns.settings: %s needs %q", resource.ErrValidation, dns.Provider, f.Name)
		}
	}
	return nil
}
