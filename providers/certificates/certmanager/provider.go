// Package certmanager is the Certificates capability (spec 034 plan
// decision 6) on cert-manager, which the application platform's setup
// installs (RP-302): an Issuer per certificate source, the platform's three
// Certificates, the Secrets that hold an uploaded key pair and a DNS
// provider's credentials, and a check of those credentials before anything
// is issued.
//
// Everything lives in Namespace, beside the internal CA that the Secrets
// capability's setup makes (spec 036). This package reads that CA and its
// Issuer; it never owns them.
package certmanager

import (
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

const (
	// Name is this provider's name for the Certificates capability.
	Name = "cert-manager"
	// Namespace holds the issuers, the Certificates and their Secrets.
	Namespace = "serendip-system"

	// InternalCAIssuer names the internal CA's Issuer and the Secret with
	// its certificate. The Secrets capability's setup makes both
	// (providers/secrets/openbao/tls.go); here they're only read.
	InternalCAIssuer = "serendip-internal-ca"
	// acmeIssuerPrefix begins the ACME source's Issuer's name, which ends
	// in a hash of its directory (ACMEIssuer). A new directory is a new
	// Issuer, so the Certificates' issuerRef changes and cert-manager issues
	// them again from the new CA: it reissues on an issuerRef change, never
	// on a change to the Issuer it names. With one name, a change from a
	// staging directory to production kept serving staging's certificates,
	// Ready (spec 034 T019). The account key stays one Secret
	// (ACMEAccountSecret): the same key registers at each directory.
	acmeIssuerPrefix = "serendip-acme-"
	// acmeIssuerHash is how many hex digits of the directory's SHA-256
	// end the name.
	acmeIssuerHash = 10
	// legacyACMEIssuer is the ACME Issuer's name before T019; EnsureIssuer
	// removes it where it finds it.
	legacyACMEIssuer = "serendip-acme"
	// ACMEAccountSecret holds the ACME account's key, which cert-manager
	// makes when it first registers. It stays when the source changes, so
	// going back to ACME reuses the account.
	ACMEAccountSecret = "serendip-acme-account"

	certManagerAPI = "cert-manager.io/v1"
	acmeAPI        = "acme.cert-manager.io/v1"

	// materialLabel marks the Secrets PutKeyPair and PutDNSCredentials
	// store. Only those are replaced, removed or read for a check.
	materialLabel = "serendip.dev/certificate-material"
	managedBy     = "app.kubernetes.io/managed-by"

	// cloudflareAPI is Cloudflare's API, for the token check.
	cloudflareAPI = "https://api.cloudflare.com/client/v4"
	// dnsCheckTimeout bounds one call to a DNS provider's API.
	dnsCheckTimeout = 15 * time.Second
	// maxMessage cuts cert-manager's messages, which quote whole ACME
	// problem documents, before they reach the status.
	maxMessage = 1024
)

// Provider is the Certificates capability on cert-manager. It implements
// reconcile.CertificateProvider, reconcile.CertificateMaterial and
// reconcile.DNSValidator. Safe for concurrent use.
type Provider struct {
	client *kubernetes.Client
	// acmeCA is a test ACME CA's root, PEM, given to the ACME Issuer as its
	// caBundle (WithACMECABundle). Empty for a public CA.
	acmeCA []byte
	// cloudflare is Cloudflare's API base URL, and dnsHTTP the client for
	// DNS providers' APIs; tests point them at a fake.
	cloudflare string
	dnsHTTP    *http.Client

	mu sync.Mutex
	// platformIssuer is the Issuer EnsureIssuer last made the platform's:
	// "" for a source with none. issuerKnown is false until EnsureIssuer
	// has run once.
	platformIssuer string
	issuerKnown    bool
}

var (
	_ reconcile.CertificateProvider = (*Provider)(nil)
	_ reconcile.CertificateMaterial = (*Provider)(nil)
	_ reconcile.DNSValidator        = (*Provider)(nil)
)

// NewProvider builds the provider over client. It calls nothing: until
// cert-manager is installed, its methods answer errors.
func NewProvider(client *kubernetes.Client) *Provider {
	return &Provider{
		client:     client,
		cloudflare: cloudflareAPI,
		dnsHTTP:    &http.Client{Timeout: dnsCheckTimeout},
	}
}

// WithACMECABundle makes the ACME Issuer trust caPEM for the ACME
// directory: a test CA (Pebble), never a public one. The caller checks
// that caPEM holds a certificate. Call it before the provider is used: it
// isn't safe beside the other methods.
func (p *Provider) WithACMECABundle(caPEM []byte) *Provider {
	p.acmeCA = append([]byte(nil), caPEM...)
	return p
}

// SecretRef is where name's key pair is: a Certificate's Secret has the
// Certificate's name, and so does an uploaded key pair's.
func (p *Provider) SecretRef(name string) reconcile.SecretRef {
	return reconcile.SecretRef{Namespace: Namespace, Name: name}
}

// CACertificate is the internal CA's certificate, PEM, from its Secret.
// Only tls.crt is decoded; the CA's key in the same Secret isn't kept.
func (p *Provider) CACertificate(ctx context.Context) ([]byte, error) {
	obj, err := p.client.Get(ctx, secretPath(InternalCAIssuer))
	if errors.Is(err, kubernetes.ErrNotFound) {
		return nil, fmt.Errorf("cert-manager: the internal CA (Secret %s/%s) isn't issued yet; the Secrets capability's setup makes it", Namespace, InternalCAIssuer)
	}
	if err != nil {
		return nil, fmt.Errorf("cert-manager: read the internal CA: %w", err)
	}
	var data struct {
		Cert []byte `json:"tls.crt"`
	}
	if len(obj.Data) > 0 {
		if err := json.Unmarshal(obj.Data, &data); err != nil {
			return nil, fmt.Errorf("cert-manager: decode Secret %s: %w", InternalCAIssuer, err)
		}
	}
	cert, err := firstCertificate(data.Cert)
	if err != nil {
		return nil, fmt.Errorf("cert-manager: the internal CA's Secret %s: %w", InternalCAIssuer, err)
	}
	if !cert.IsCA {
		return nil, fmt.Errorf("cert-manager: the internal CA's Secret %s holds a certificate that isn't a CA's", InternalCAIssuer)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw}), nil
}

// firstCertificate parses the first PEM certificate in b.
func firstCertificate(b []byte) (*x509.Certificate, error) {
	for len(b) > 0 {
		var block *pem.Block
		block, b = pem.Decode(b)
		if block == nil {
			break
		}
		if block.Type == "CERTIFICATE" {
			return x509.ParseCertificate(block.Bytes)
		}
	}
	return nil, errors.New("no PEM certificate in tls.crt")
}

func secretPath(name string) string {
	return fmt.Sprintf("/api/v1/namespaces/%s/secrets/%s", Namespace, name)
}

// ACMEIssuer is the ACME source's Issuer for directory.
func ACMEIssuer(directory string) string {
	sum := sha256.Sum256([]byte(directory))
	return acmeIssuerPrefix + hex.EncodeToString(sum[:])[:acmeIssuerHash]
}

// isACMEIssuer says whether name is an ACME source's Issuer: any
// directory's, or the name from before T019.
func isACMEIssuer(name string) bool {
	if name == legacyACMEIssuer {
		return true
	}
	h, ok := strings.CutPrefix(name, acmeIssuerPrefix)
	if !ok || len(h) != acmeIssuerHash {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

func issuerPath(name string) string {
	return fmt.Sprintf("/apis/cert-manager.io/v1/namespaces/%s/issuers/%s", Namespace, name)
}

func certificatePath(name string) string {
	return fmt.Sprintf("/apis/cert-manager.io/v1/namespaces/%s/certificates/%s", Namespace, name)
}

func acmePath(resource string) string {
	return fmt.Sprintf("/apis/acme.cert-manager.io/v1/namespaces/%s/%s", Namespace, resource)
}

// deleteIfThere deletes path; already gone is fine.
func (p *Provider) deleteIfThere(ctx context.Context, path string) error {
	if err := p.client.Delete(ctx, path); err != nil && !errors.Is(err, kubernetes.ErrNotFound) {
		return err
	}
	return nil
}

// condition is a cert-manager condition.
type condition struct {
	Type               string     `json:"type"`
	Status             string     `json:"status"`
	Reason             string     `json:"reason,omitempty"`
	Message            string     `json:"message,omitempty"`
	LastTransitionTime *time.Time `json:"lastTransitionTime,omitempty"`
	ObservedGeneration int64      `json:"observedGeneration,omitempty"`
}

func findCondition(conds []condition, typ string) *condition {
	for i := range conds {
		if conds[i].Type == typ {
			return &conds[i]
		}
	}
	return nil
}

// clip cuts s to maxMessage bytes, on a rune boundary.
func clip(s string) string {
	if len(s) <= maxMessage {
		return s
	}
	cut := maxMessage
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "..."
}
