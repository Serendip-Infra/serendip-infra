package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The wizard's "Domain and certificates" page (spec 034 plan decision 14):
// its options, its check (with the setup code, before the install is set
// up), and the choice that review checks and confirm stores in its
// transaction. The secrets that come with the choice (the DNS provider's
// credentials, an uploaded key pair) can't be written by setup: confirm
// stages them in memory for the HTTPS reconciler's first pass
// (reconcile.StagedMaterial), never in the store.

// SetupHTTPS is the wizard's choice. Leaving it out keeps localhost.
type SetupHTTPS struct {
	HTTPSSpecBody
	// Certificate is the upload, with the imported source only.
	Certificate *CertificateUpload `json:"certificate,omitempty"`
}

// SetupHTTPSOptions are the page's choices.
type SetupHTTPSOptions struct {
	HTTPSFormOptions
	// Recommended starts selected: an address name on the internal CA,
	// which works now and asks each client to trust the CA once.
	// RecommendedWithDomain is the choice for a person with a domain of
	// their own: ACME on the default directory (spec open question 2).
	Recommended           HTTPSSpecBody `json:"recommended"`
	RecommendedWithDomain HTTPSSpecBody `json:"recommendedWithDomain"`
}

// setupHTTPSOptions are the page's choices for this machine.
func (h *setupHandler) httpsOptions(r *http.Request) SetupHTTPSOptions {
	addrs, from := h.https.addresses(r.Context())
	out := SetupHTTPSOptions{HTTPSFormOptions: formOptions(h.https.o, addrs, from), Recommended: HTTPSSpecBody{DomainSource: resource.DomainLocalhost}}
	if len(out.AddressNames) > 0 {
		out.Recommended = HTTPSSpecBody{DomainSource: resource.DomainAddressName, Domain: out.AddressNames[0], CertificateSource: resource.CertificateInternalCA}
	}
	out.RecommendedWithDomain = HTTPSSpecBody{DomainSource: resource.DomainOwn, CertificateSource: resource.CertificateACME}
	if len(out.ACMEDirectories) > 0 {
		out.RecommendedWithDomain.ACME = &ACMEBody{Directory: out.ACMEDirectories[0].URL}
	}
	return out
}

// preparedSetupHTTPS is a wizard's choice made ready: the spec and new
// credentials, and the upload's record and key pair.
type preparedSetupHTTPS struct {
	reconcile.PreparedHTTPS
	imported        *resource.ImportedCertificate
	certPEM, keyPEM []byte
}

// prepareSetupHTTPS checks the wizard's choice as a change to a fresh
// install's localhost default, and its upload as an import would be.
func prepareSetupHTTPS(settings *reconcile.HTTPSSettings, d *SetupHTTPS, now time.Time) (preparedSetupHTTPS, error) {
	var out preparedSetupHTTPS
	p, err := settings.Prepare(changeOf(HTTPSPut{HTTPSSpecBody: d.HTTPSSpecBody}), resource.DefaultHTTPS())
	if err != nil {
		return out, err
	}
	out.PreparedHTTPS = p
	imported := p.Spec.CertificateSource == resource.CertificateImported
	switch {
	case d.Certificate == nil && imported:
		return out, uploadError{fmt.Errorf("%w: certificate: the %s source needs the certificate and its key", resource.ErrValidation, resource.CertificateImported)}
	case d.Certificate == nil:
		return out, nil
	case !imported:
		return out, uploadError{fmt.Errorf("%w: certificate: an uploaded certificate goes with the %s source only", resource.ErrValidation, resource.CertificateImported)}
	}
	rec, err := resource.ParseImportedCertificate([]byte(d.Certificate.Certificate), []byte(d.Certificate.Key), now)
	if err != nil {
		return out, uploadError{err}
	}
	if err := rec.Covers(p.Spec.Domain); err != nil {
		return out, uploadError{err}
	}
	rec.SecretName, rec.ImportedAt = resource.CertificateImportedKeyPair, now
	out.imported, out.certPEM, out.keyPEM = &rec, []byte(d.Certificate.Certificate), []byte(d.Certificate.Key)
	return out, nil
}

// uploadError is a refusal of the wizard's upload, as against its choice:
// review names its field https.certificate.
type uploadError struct{ error }

func (e uploadError) Unwrap() error { return e.error }

// httpsCheck is POST /v1/setup/https/check: the wizard's check, for the
// setup code's holder.
func (h *setupHandler) httpsCheck(w http.ResponseWriter, r *http.Request) {
	var d SetupHTTPS
	if !decodeStrict(w, r, &d) {
		return
	}
	cur := resource.DefaultHTTPS()
	if d.Certificate != nil {
		p, err := prepareSetupHTTPS(h.https.o.Settings, &d, h.now().UTC())
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		cur.Imported = p.imported
	}
	h.https.writeCheck(w, r, cur, changeOf(HTTPSPut{HTTPSSpecBody: d.HTTPSSpecBody}))
}

// reviewHTTPS adds the wizard's choice to a review: its spec in the
// choices, or the reason it's refused.
func reviewHTTPS(f setupFacts, d *SetupHTTPS, out *SetupReview) {
	if d == nil {
		return
	}
	p, err := prepareSetupHTTPS(f.https, d, f.now)
	if err != nil {
		field := "https"
		if errors.As(err, new(uploadError)) {
			field = "https.certificate"
		}
		out.Failures = append(out.Failures, SetupFailure{Field: field, Reason: validationText(err)})
		return
	}
	if p.Spec.On() {
		spec := p.Spec
		out.Choices.HTTPS = &spec
	}
}

// writeHTTPSChoice stores the wizard's choice in confirm's transaction:
// the upload's record first, then the spec, with the new credentials'
// names for the audit. It answers what to stage for the HTTPS reconciler.
func (h *setupHandler) writeHTTPSChoice(ctx context.Context, tx store.Tx, p preparedSetupHTTPS) (*reconcile.StagedMaterial, error) {
	st := sqlite.NewHTTPS(h.db)
	gen := int64(0)
	if p.imported != nil {
		s, err := st.SetImportedCertificateIn(ctx, tx, *p.imported, gen)
		if err != nil {
			return nil, err
		}
		gen = s.Generation
	}
	if _, err := st.PutHTTPSIn(ctx, tx, p.Spec, gen, p.CredentialNames()); err != nil {
		return nil, err
	}
	if len(p.Credentials) == 0 && p.imported == nil {
		return nil, nil
	}
	return &reconcile.StagedMaterial{DNSCredentials: p.Credentials, CertPEM: p.certPEM, KeyPEM: p.keyPEM}, nil
}

// fromLoopback says whether r came from this machine itself: through the
// loopback listener, or an SSH tunnel to it (RP-294). A proxy's headers
// aren't believed, and nothing on the console's TLS listener is: the
// gateway passes other machines through to it, and a local port proxy (as
// on Docker Desktop) can make them look like loopback (spec 034 T011).
func fromLoopback(r *http.Request) bool {
	if overTLS(r) {
		return false
	}
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	return err == nil && ap.Addr().Unmap().IsLoopback()
}
