package certmanager

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// putPending puts the captured pending issue in place as the console's,
// from the ACME Issuer, with its Order and Challenge.
func putPending(t *testing.T, api *fakeAPI) {
	t.Helper()
	api.put(certificatePath(resource.CertificateConsole), fromACME(renamed(t, fixture(t, "certificate-pending"), "t007-pending", resource.CertificateConsole)))
	api.putList(t, acmePath("orders"), renamed(t, fixture(t, "orders"), "t007-pending", resource.CertificateConsole))
	api.putList(t, acmePath("challenges"), renamed(t, fixture(t, "challenges"), "t007-pending", resource.CertificateConsole))
}

// Failing to read the challenges leaves only the reason out.
func TestCertificateChallengesUnreadable(t *testing.T) {
	for _, fail := range []string{"GET " + acmePath("orders"), "GET " + acmePath("challenges")} {
		t.Run(fail, func(t *testing.T) {
			p, api := newTestProvider(t)
			putPending(t, api)
			api.fail = map[string]int{fail: http.StatusForbidden}
			o, err := p.Certificate(ctx, resource.CertificateConsole)
			if err != nil {
				t.Fatalf("Certificate() = %v, want the observation without the reason", err)
			}
			if !o.Found || !o.Issuing || o.ReadyReason != "DoesNotExist" || o.ChallengeReason != "" {
				t.Errorf("observation = %+v", o)
			}
		})
	}
}

// An issue from the internal CA has no challenges, so none are listed.
func TestCertificateInternalCAListsNoChallenges(t *testing.T) {
	p, api := newTestProvider(t)
	c := renamed(t, fixture(t, "certificate-pending"), "t007-pending", resource.CertificateAgentChannel)
	c["spec"].(map[string]any)["issuerRef"] = map[string]any{"name": InternalCAIssuer, "kind": "Issuer"}
	api.put(certificatePath(resource.CertificateAgentChannel), c)
	o, err := p.Certificate(ctx, resource.CertificateAgentChannel)
	if err != nil || !o.Issuing {
		t.Fatalf("Certificate() = %+v, %v", o, err)
	}
	if n := api.count("GET " + acmePath("")); n != 0 {
		t.Errorf("listed ACME objects %d times for an internal CA issue", n)
	}
}

// A Secret whose certificate can't be read is an observation, not an error.
func TestCertificateSecretInvalid(t *testing.T) {
	for name, data := range map[string]any{
		"not a certificate": map[string]any{"tls.crt": encode("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n")},
		"no PEM":            map[string]any{"tls.crt": encode("hello")},
		"bad base64":        map[string]any{"tls.crt": "%%%"},
	} {
		t.Run(name, func(t *testing.T) {
			p, api := newTestProvider(t)
			api.put(certificatePath(resource.CertificateConsole), fixture(t, "certificate-issued"))
			s := fixture(t, "secret-issued")
			s["data"] = data
			api.put(secretPath(resource.CertificateConsole), s)
			o, err := p.Certificate(ctx, resource.CertificateConsole)
			if err != nil {
				t.Fatalf("Certificate() = %v", err)
			}
			if o.Ready || o.ReadyReason != "SecretInvalid" || o.SHA256 != "" {
				t.Errorf("Ready, reason, sha = %v, %q, %q, want SecretInvalid", o.Ready, o.ReadyReason, o.SHA256)
			}
			// The uploaded key pair too: found, not ready.
			api.put(secretPath(resource.CertificateImportedKeyPair), s)
			o, err = p.Certificate(ctx, resource.CertificateImportedKeyPair)
			if err != nil || !o.Found || o.Ready || o.ReadyReason != "SecretInvalid" {
				t.Errorf("Certificate(imported) = %+v, %v, want found and SecretInvalid", o, err)
			}
		})
	}
}

// A refusal about an older generation isn't shown as the current one's.
func TestCertificateStaleIssuingFailure(t *testing.T) {
	p, api := newTestProvider(t)
	c := renamed(t, fixture(t, "certificate-refused"), "t007-refused", resource.CertificateConsole)
	meta(c)["generation"] = 2.0 // the names changed; cert-manager hasn't looked yet
	api.put(certificatePath(resource.CertificateConsole), c)
	o, err := p.Certificate(ctx, resource.CertificateConsole)
	if err != nil {
		t.Fatal(err)
	}
	if o.FailureMessage != "" || o.Issuing || o.ReadyReason != "Pending" {
		t.Errorf("FailureMessage, Issuing, reason = %q, %v, %q, want none, false, Pending", o.FailureMessage, o.Issuing, o.ReadyReason)
	}
}

// The API's failures come back as errors, with nothing half done hidden.
func TestAPIFailures(t *testing.T) {
	agent := reconcile.CertificateSpec{Name: resource.CertificateAgentChannel, IPAddresses: []string{"192.0.2.1"}, Issuer: reconcile.IssuerInternalCA}
	tests := []struct {
		name string
		fail string
		call func(p *Provider) error
	}{
		{name: "apply a Certificate", fail: "PATCH " + certificatePath(""), call: func(p *Provider) error { return p.EnsureCertificate(ctx, agent) }},
		{name: "remove a Certificate", fail: "DELETE " + certificatePath(""), call: func(p *Provider) error { return p.RemoveCertificate(ctx, agent.Name) }},
		{name: "remove its Secret", fail: "DELETE " + secretPath(""), call: func(p *Provider) error { return p.RemoveCertificate(ctx, agent.Name) }},
		{name: "read a Certificate", fail: "GET " + certificatePath(""), call: func(p *Provider) error { _, err := p.Certificate(ctx, agent.Name); return err }},
		{name: "read its Secret", fail: "GET " + secretPath(""), call: func(p *Provider) error { _, err := p.Certificate(ctx, agent.Name); return err }},
		{name: "apply the ACME Issuer", fail: "PATCH " + issuerPath(""), call: func(p *Provider) error {
			s := acmeSettings
			return p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &s})
		}},
		{name: "remove the ACME Issuer", fail: "DELETE " + issuerPath(""), call: func(p *Provider) error {
			return p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateImported})
		}},
		{name: "store credentials", fail: "PATCH " + secretPath(""), call: func(p *Provider) error {
			return p.PutDNSCredentials(ctx, "serendip-acme-dns", map[string][]byte{"apiToken": []byte("t")}, false)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, api := newTestProvider(t)
			api.put(certificatePath(agent.Name), renamed(t, fixture(t, "certificate-ip"), "t007-ip", agent.Name))
			api.put(secretPath(agent.Name), renamed(t, fixture(t, "secret-ip"), "t007-ip", agent.Name))
			iss := fixture(t, "issuer-acme") // the name from before T019, which EnsureIssuer removes
			meta(iss)["labels"] = map[string]any{managedBy: kubernetes.FieldManager}
			api.put(issuerPath(legacyACMEIssuer), iss)
			api.fail = map[string]int{tt.fail: http.StatusInternalServerError}
			if err := tt.call(p); err == nil || !strings.Contains(err.Error(), "cert-manager:") {
				t.Errorf("err = %v, want the failure, from this provider", err)
			}
		})
	}
}

// A switch whose new issuer fails leaves no issuer to point certificates
// at, not the one being left.
func TestEnsureIssuerFailedSwitch(t *testing.T) {
	p, api := newTestProvider(t)
	api.put(issuerPath(InternalCAIssuer), fixture(t, "issuer-internal-ca"))
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateInternalCA}); err != nil {
		t.Fatal(err)
	}
	api.fail = map[string]int{"PATCH " + issuerPath(ACMEIssuer(acmeSettings.Directory)): http.StatusInternalServerError}
	s := acmeSettings
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &s}); err == nil {
		t.Fatal("EnsureIssuer(acme) = nil with the apply failing")
	}
	wildcard := reconcile.CertificateSpec{Name: resource.CertificateWildcard, DNSNames: []string{"*.lab.example.com"}, Issuer: reconcile.IssuerPlatform}
	if err := p.EnsureCertificate(ctx, wildcard); err == nil || !strings.Contains(err.Error(), "isn't known yet") {
		t.Errorf("EnsureCertificate() after a failed switch = %v, want the issuer unknown", err)
	}
}

func TestPutDNSCredentialsTrims(t *testing.T) {
	p, api := newTestProvider(t)
	if err := p.PutDNSCredentials(ctx, "serendip-acme-dns", map[string][]byte{"apiToken": []byte("  cf-token\r\n")}, false); err != nil {
		t.Fatal(err)
	}
	s, _ := api.get(secretPath("serendip-acme-dns"))
	if got := s["data"].(map[string]any)["apiToken"]; got != encode("cf-token") {
		t.Errorf("stored %v, want the token without its whitespace", got)
	}
	if err := p.PutDNSCredentials(ctx, "serendip-acme-dns", map[string][]byte{"apiToken": []byte(" \n")}, false); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("PutDNSCredentials() with an empty value = %v, want a validation error", err)
	}
}
