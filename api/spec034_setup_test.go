package api_test

import (
	"context"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/httpscheck"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// newHTTPSSetupWorld is the confirm world with the HTTPS page's parts.
// Setup stores its choice in the server's database itself; the settings
// here only prepare the choice and hold what confirm stages.
func newHTTPSSetupWorld(t *testing.T) (*setupWorld, *reconcile.HTTPSSettings) {
	t.Helper()
	settings := reconcile.NewHTTPSSettings(reconcile.HTTPSSettingsOptions{Store: sqlite.NewHTTPS(newTestDB(t)), DNS: dns034{}})
	resolver := resolver034{addrs: map[string][]netip.Addr{}, caa: map[string][]httpscheck.CAA{}}
	w := newConfirmWorld(t, &fakeFirstAdmin{}, api.WithHTTPS(api.HTTPSOptions{
		Settings:        settings,
		Checker:         httpscheck.Checker{Resolver: resolver, DNS: dns034{}},
		AddressNameZone: "sslip.io",
		ACMEDirectories: []api.ACMEDirectoryOption{{Name: "Let's Encrypt", URL: "https://acme-v02.api.letsencrypt.org/directory"}},
		LocalAddresses:  func() ([]netip.Addr, error) { return []netip.Addr{node034}, nil },
	}))
	return w, settings
}

func acmeChoice(token string) *api.SetupHTTPS {
	return &api.SetupHTTPS{HTTPSSpecBody: api.HTTPSSpecBody{DomainSource: resource.DomainOwn, Domain: "lab.example.com",
		CertificateSource: resource.CertificateACME, ACME: &api.ACMEBody{Directory: "https://acme-staging-v02.api.letsencrypt.org/directory",
			DNS: api.ACMEDNSBody{Provider: "cloudflare", Credentials: map[string]string{"apiToken": token}}}}}
}

// The page's options, its check with the setup code, review's refusals,
// and confirm: the choice stored in its transaction, its secrets staged
// and never stored.
func TestSpec034_SetupHTTPS(t *testing.T) {
	w, settings := newHTTPSSetupWorld(t)

	opts := decodeAs[api.SetupOptions](t, w.setupCall(http.MethodGet, "/v1/setup/options", nil))
	if opts.HTTPS.Recommended.DomainSource != resource.DomainAddressName || opts.HTTPS.Recommended.Domain != "192-168-1-22.sslip.io" ||
		opts.HTTPS.RecommendedWithDomain.CertificateSource != resource.CertificateACME || len(opts.HTTPS.DNSProviders) != 1 {
		t.Errorf("options' https = %+v", opts.HTTPS)
	}

	// The check: with the code only, and a refusal for a bad choice.
	check := w.setupCall(http.MethodPost, "/v1/setup/https/check", acmeChoice(dnsToken))
	r := decodeAs[api.HTTPSCheckView](t, check)
	if r.OK || len(r.Records) == 0 || r.AddressesFrom != "thisMachine" {
		t.Errorf("check = %+v", r)
	}
	if strings.Contains(check.Body.String(), dnsToken) {
		t.Error("the check echoed the token")
	}
	if rec := w.withCode("", http.MethodPost, "/v1/setup/https/check"); rec.Code != http.StatusUnauthorized {
		t.Errorf("the check without the code = %d", rec.Code)
	}
	if rec := w.setupCall(http.MethodPost, "/v1/setup/https/check", map[string]any{"domainSource": "addressName", "certificateSource": "acme"}); rec.Code != http.StatusBadRequest {
		t.Errorf("a bad choice's check = %d %s", rec.Code, rec.Body)
	}

	// Review: each wrong choice is a failure on its field.
	cert, key := selfSigned034(t, 90, "lab.example.com", "*.lab.example.com")
	other, otherKey := selfSigned034(t, 90, "other.example.com")
	for name, tc := range map[string]struct {
		https *api.SetupHTTPS
		field string
	}{
		"ACME without the token": {acmeChoice(""), "https"},
		"imported without one":   {&api.SetupHTTPS{HTTPSSpecBody: api.HTTPSSpecBody{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateImported}}, "https.certificate"},
		"one for another name": {&api.SetupHTTPS{HTTPSSpecBody: api.HTTPSSpecBody{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateImported},
			Certificate: &api.CertificateUpload{Certificate: string(other), Key: string(otherKey)}}, "https.certificate"},
		"an upload with ACME": {func() *api.SetupHTTPS {
			c := acmeChoice(dnsToken)
			c.Certificate = &api.CertificateUpload{Certificate: string(cert), Key: string(key)}
			return c
		}(), "https.certificate"},
	} {
		d := goodDraft()
		d.HTTPS = tc.https
		rv := decodeAs[api.SetupReview](t, w.setupCall(http.MethodPost, "/v1/setup/review", d))
		found := false
		for _, f := range rv.Failures {
			found = found || f.Field == tc.field
		}
		if rv.OK || !found {
			t.Errorf("%s: review = %+v, want a failure on %s", name, rv, tc.field)
		}
	}
	d := goodDraft()
	d.HTTPS = acmeChoice(dnsToken)
	rv := decodeAs[api.SetupReview](t, w.setupCall(http.MethodPost, "/v1/setup/review", d))
	if !rv.OK || rv.Choices.HTTPS == nil || rv.Choices.HTTPS.ACME == nil || rv.Choices.HTTPS.ACME.DNS.CredentialsSecret != resource.CertificateDNSCredentials {
		t.Fatalf("a good review = %+v", rv)
	}

	rec := w.setupCall(http.MethodPost, "/v1/setup/confirm", d)
	if rec.Code != http.StatusAccepted || strings.Contains(rec.Body.String(), dnsToken) {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body)
	}
	s, err := sqlite.NewHTTPS(w.db).GetHTTPS(context.Background())
	if err != nil || s.Generation != 1 || s.Spec.CertificateSource != resource.CertificateACME || s.UpdatedBy != "setup" {
		t.Fatalf("stored = %+v, %v", s, err)
	}
	staged, ok := settings.TakeStaged()
	if !ok || string(staged.DNSCredentials["apiToken"]) != dnsToken {
		t.Errorf("staged = %+v, %v", staged, ok)
	}
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE COALESCE(after, '') || COALESCE(before, '') LIKE ?`, "%"+dnsToken+"%").Scan(&n); err != nil || n != 0 {
		t.Errorf("the token is in %d audit rows (%v)", n, err)
	}
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'PlatformHTTPS' AND actor = 'setup'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d HTTPS audit rows by setup (%v), want 1", n, err)
	}
	if st := w.storedSetup(); st.Choices == nil || st.Choices.HTTPS == nil || st.Choices.HTTPS.Domain != "lab.example.com" {
		t.Errorf("the setup record's choices = %+v", st.Choices)
	}
}

// An uploaded certificate at setup: its record stored, the key pair staged.
func TestSpec034_SetupImported(t *testing.T) {
	w, settings := newHTTPSSetupWorld(t)
	cert, key := selfSigned034(t, 90, "lab.example.com", "*.lab.example.com")
	d := goodDraft()
	d.HTTPS = &api.SetupHTTPS{HTTPSSpecBody: api.HTTPSSpecBody{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateImported},
		Certificate: &api.CertificateUpload{Certificate: string(cert), Key: string(key)}}
	if rec := w.setupCall(http.MethodPost, "/v1/setup/confirm", d); rec.Code != http.StatusAccepted || strings.Contains(rec.Body.String(), "PRIVATE KEY") {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body)
	}
	s, err := sqlite.NewHTTPS(w.db).GetHTTPS(context.Background())
	if err != nil || s.Imported == nil || s.Imported.ImportedBy != "setup" || s.Spec.CertificateSource != resource.CertificateImported {
		t.Fatalf("stored = %+v, %v", s, err)
	}
	staged, ok := settings.TakeStaged()
	if !ok || string(staged.KeyPEM) != string(key) || string(staged.CertPEM) != string(cert) {
		t.Errorf("staged = %v", ok)
	}
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE COALESCE(after, '') || COALESCE(before, '') LIKE '%PRIVATE KEY%'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("the key is in %d audit rows (%v)", n, err)
	}
}
