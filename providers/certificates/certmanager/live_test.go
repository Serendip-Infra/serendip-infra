package certmanager

import (
	"crypto/x509"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The provider against a real cluster with cert-manager and spec 036's
// internal CA (spec 034's kind bed, T007): the objects it renders pass
// cert-manager's webhook, the agent channel's certificate is issued by IP
// and chains to the CA, a second apply changes nothing, and material
// Secrets come and go. It writes serendip-agent-channel and the Secret
// t007-live-dns in serendip-system and removes both.
//
//	SERENDIP_CERTS_LIVE=1 SERENDIP_KUBECONFIG=... go test ./providers/certificates/certmanager -run Live -v
//
// With SERENDIP_CERTS_LIVE_ACME=<test CA PEM file>,<directory>,<nameserver>,<TSIG secret file>
// it also applies the ACME Issuer (RFC2136, key name t034-key) and waits
// for its account; that replaces the Issuer serendip-acme and then removes
// it, so re-apply the bed's own afterwards.
func TestProvider_Live(t *testing.T) {
	if os.Getenv("SERENDIP_CERTS_LIVE") == "" {
		t.Skip("SERENDIP_CERTS_LIVE isn't set")
	}
	cfg, err := kubernetes.LoadConfig(os.Getenv("SERENDIP_KUBECONFIG"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := kubernetes.NewClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := NewProvider(client)

	caPEM, err := p.CACertificate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("CACertificate() isn't PEM")
	}
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateInternalCA}); err != nil {
		t.Fatal(err)
	}

	agent := reconcile.CertificateSpec{Name: resource.CertificateAgentChannel, IPAddresses: []string{"192.168.65.254"}, Issuer: reconcile.IssuerInternalCA}
	t.Cleanup(func() {
		if err := p.RemoveCertificate(ctx, agent.Name); err != nil {
			t.Errorf("RemoveCertificate() = %v", err)
		}
	})
	if err := p.EnsureCertificate(ctx, agent); err != nil {
		t.Fatal(err)
	}
	var obs reconcile.CertificateObservation
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(2 * time.Second) {
		if obs, err = p.Certificate(ctx, agent.Name); err != nil {
			t.Fatal(err)
		}
		if obs.Ready || time.Now().After(deadline) {
			break
		}
	}
	t.Logf("agent channel: %+v", obs)
	if !obs.Ready || obs.SHA256 == "" || len(obs.IPAddresses) != 1 || obs.IPAddresses[0] != "192.168.65.254" || obs.RenewalTime == nil {
		t.Fatalf("observation = %+v, want ready for 192.168.65.254 with a renewal time", obs)
	}
	leaf, invalid, err := p.leaf(ctx, agent.Name)
	if err != nil || leaf == nil {
		t.Fatalf("leaf() = %v, %q, %v", leaf, invalid, err)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
		t.Errorf("the agent channel's certificate doesn't chain to CACertificate(): %v", err)
	}
	before, _ := client.Get(ctx, certificatePath(agent.Name))
	if err := p.EnsureCertificate(ctx, agent); err != nil {
		t.Fatal(err)
	}
	after, _ := client.Get(ctx, certificatePath(agent.Name))
	if before.Metadata.ResourceVersion != after.Metadata.ResourceVersion {
		t.Errorf("a second EnsureCertificate() changed the object (%s -> %s)", before.Metadata.ResourceVersion, after.Metadata.ResourceVersion)
	}

	const credentials = "t007-live-dns"
	t.Cleanup(func() {
		if err := p.RemoveSecret(ctx, credentials); err != nil {
			t.Errorf("RemoveSecret() = %v", err)
		}
	})
	if err := p.PutDNSCredentials(ctx, credentials, map[string][]byte{"tsigSecret": []byte("placeholder")}, false); err != nil {
		t.Fatal(err)
	}
	if err := p.RemoveSecret(ctx, "openbao-tls"); err == nil {
		t.Fatal("RemoveSecret(openbao-tls) = nil; it must refuse a Secret it didn't store")
	}

	acme := strings.Split(os.Getenv("SERENDIP_CERTS_LIVE_ACME"), ",")
	if len(acme) != 4 {
		t.Log("SERENDIP_CERTS_LIVE_ACME isn't set: the ACME Issuer isn't tried")
		return
	}
	testCA, err := os.ReadFile(acme[0])
	if err != nil {
		t.Fatal(err)
	}
	tsig, err := os.ReadFile(acme[3])
	if err != nil {
		t.Fatal(err)
	}
	if err := p.PutDNSCredentials(ctx, credentials, map[string][]byte{"tsigSecret": []byte(strings.TrimSpace(string(tsig)))}, false); err != nil {
		t.Fatal(err)
	}
	p.WithACMECABundle(testCA)
	settings := &resource.ACMESettings{Directory: acme[1], Email: "t007@t034.test", DNS: resource.ACMEDNS{
		Provider: "rfc2136", CredentialsSecret: credentials,
		Settings: map[string]string{"nameserver": acme[2], "tsigKeyName": "t034-key", "tsigAlgorithm": "HMACSHA256"},
	}}
	t.Cleanup(func() {
		if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateInternalCA}); err != nil {
			t.Errorf("EnsureIssuer(internalCA) = %v", err)
		}
	})
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(2 * time.Second) {
		if err = p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: settings}); err != nil {
			t.Fatalf("EnsureIssuer(acme) = %v", err)
		}
		obj, gerr := client.Get(ctx, issuerPath(ACMEIssuer(settings.Directory)))
		if gerr != nil {
			t.Fatal(gerr)
		}
		if err = issuerReady(obj, true); err == nil || time.Now().After(deadline) {
			break
		}
	}
	if err != nil {
		t.Fatalf("the ACME Issuer's account: %v", err)
	}
	issuer, err := p.issuerFor(reconcile.IssuerPlatform)
	if err != nil || issuer != ACMEIssuer(settings.Directory) {
		t.Errorf("IssuerPlatform = %q, %v", issuer, err)
	}
	// A wrong directory is reported with cert-manager's reason, for a new
	// Issuer. A registered one keeps its account when only the directory's
	// path changes on the same host (cert-manager 1.21.2, T007), so the
	// Issuer goes first.
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateInternalCA}); err != nil {
		t.Fatal(err)
	}
	bad := *settings
	bad.Directory = "https://pebble:14000/no-such-dir"
	var last error
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(2 * time.Second) {
		if last = p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &bad}); last != nil {
			break
		}
	}
	t.Logf("a wrong directory: %v", last)
	if last == nil || errors.Is(last, resource.ErrValidation) {
		t.Errorf("EnsureIssuer() with a wrong directory = %v, want cert-manager's refusal", last)
	}
}
