package certmanager

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

var ctx = context.Background()

// The DNS-01 solvers cert-manager 1.21.2's Issuer CRD lists, without the
// webhook (read from the installed CRD in T007).
var crdSolvers = []string{"acmeDNS", "akamai", "azureDNS", "cloudDNS", "cloudflare", "digitalocean", "rfc2136", "route53"}

func TestDNSProviders(t *testing.T) {
	p, _ := newTestProvider(t)
	list := p.DNSProviders()
	var names, tested []string
	for _, d := range list {
		names = append(names, d.Name)
		if d.Tested {
			tested = append(tested, d.Name)
		}
		// Core's shape rules hold for each name and setting.
		settings := map[string]string{}
		for _, f := range d.Fields {
			if f.Description == "" {
				t.Errorf("%s.%s has no description", d.Name, f.Name)
			}
			if !f.Secret {
				settings[f.Name] = "x"
			}
		}
		if err := (resource.ACMEDNS{Provider: d.Name, CredentialsSecret: "serendip-acme-dns", Settings: settings}).Validate(); err != nil {
			t.Errorf("%s: %v", d.Name, err)
		}
		if d.Title == "" {
			t.Errorf("%s has no title", d.Name)
		}
	}
	slices.Sort(names)
	if !slices.Equal(names, crdSolvers) {
		t.Errorf("providers = %v, want the CRD's solvers %v", names, crdSolvers)
	}
	if want := []string{"cloudflare", "rfc2136"}; !slices.Equal(tested, want) {
		t.Errorf("tested = %v, want %v", tested, want)
	}
	// The answer is the caller's: changing it changes nothing here.
	list[0].Fields[0].Name = "changed"
	if p.DNSProviders()[0].Fields[0].Name == "changed" {
		t.Error("DNSProviders shares its table with callers")
	}
}

func TestSolver(t *testing.T) {
	ref := func(key string) map[string]any { return map[string]any{"name": "serendip-acme-dns", "key": key} }
	tests := []struct {
		name    string
		dns     resource.ACMEDNS
		want    map[string]any
		wantErr bool
	}{
		{name: "cloudflare", dns: resource.ACMEDNS{Provider: "cloudflare", CredentialsSecret: "serendip-acme-dns"},
			want: map[string]any{"cloudflare": map[string]any{"apiTokenSecretRef": ref("apiToken")}}},
		{name: "rfc2136 signed", dns: resource.ACMEDNS{Provider: "rfc2136", CredentialsSecret: "serendip-acme-dns",
			Settings: map[string]string{"nameserver": "10.96.201.39:53", "tsigKeyName": "t034-key", "tsigAlgorithm": "HMACSHA256"}},
			want: map[string]any{"rfc2136": map[string]any{"nameserver": "10.96.201.39:53", "tsigKeyName": "t034-key",
				"tsigAlgorithm": "HMACSHA256", "tsigSecretSecretRef": ref("tsigSecret")}}},
		{name: "rfc2136 unsigned has no secret", dns: resource.ACMEDNS{Provider: "rfc2136", Settings: map[string]string{"nameserver": "192.0.2.53:53"}},
			want: map[string]any{"rfc2136": map[string]any{"nameserver": "192.0.2.53:53"}}},
		{name: "route53 optional settings only when set", dns: resource.ACMEDNS{Provider: "route53", CredentialsSecret: "serendip-acme-dns",
			Settings: map[string]string{"region": "eu-west-1"}},
			want: map[string]any{"route53": map[string]any{"region": "eu-west-1",
				"accessKeyIDSecretRef": ref("accessKeyID"), "secretAccessKeySecretRef": ref("secretAccessKey")}}},
		{name: "cloudDNS", dns: resource.ACMEDNS{Provider: "cloudDNS", CredentialsSecret: "serendip-acme-dns", Settings: map[string]string{"project": "p1"}},
			want: map[string]any{"cloudDNS": map[string]any{"project": "p1", "serviceAccountSecretRef": ref("serviceAccountKey")}}},
		{name: "a required credential needs the Secret", dns: resource.ACMEDNS{Provider: "cloudflare"}, wantErr: true},
		{name: "unknown provider", dns: resource.ACMEDNS{Provider: "gandi"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := solver(tt.dns)
			if tt.wantErr {
				if !errors.Is(err, resource.ErrValidation) {
					t.Fatalf("solver() = %v, want a validation error", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(roundTrip(t, got), map[string]any{"dns01": roundTrip(t, tt.want)}) {
				t.Errorf("solver() = %v, want dns01: %v", roundTrip(t, got), tt.want)
			}
		})
	}
}

// T003's real Issuer: the solver rendered for the same settings has the
// fields cert-manager accepted there.
func TestSolverMatchesT003Issuer(t *testing.T) {
	real := fixture(t, "issuer-acme")
	realSolver := real["spec"].(map[string]any)["acme"].(map[string]any)["solvers"].([]any)[0].(map[string]any)["dns01"].(map[string]any)["rfc2136"].(map[string]any)
	got, err := solver(resource.ACMEDNS{Provider: "rfc2136", CredentialsSecret: "serendip-acme-dns",
		Settings: map[string]string{"nameserver": "10.96.201.39:53", "tsigKeyName": "t034-key", "tsigAlgorithm": "HMACSHA256"}})
	if err != nil {
		t.Fatal(err)
	}
	ours := roundTrip(t, got)["dns01"].(map[string]any)["rfc2136"].(map[string]any)
	if keys(ours) != keys(realSolver) {
		t.Errorf("rendered rfc2136 fields %s, T003's Issuer had %s", keys(ours), keys(realSolver))
	}
	for _, k := range []string{"nameserver", "tsigKeyName", "tsigAlgorithm"} {
		if ours[k] != realSolver[k] {
			t.Errorf("%s = %v, T003 had %v", k, ours[k], realSolver[k])
		}
	}
}

func keys(m map[string]any) string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return strings.Join(ks, ",")
}

func roundTrip(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	json.Unmarshal(b, &out)
	return out
}

var acmeSettings = resource.ACMESettings{
	Directory: "https://acme-staging-v02.api.letsencrypt.org/directory",
	Email:     "ops@example.com",
	DNS:       resource.ACMEDNS{Provider: "cloudflare", CredentialsSecret: "serendip-acme-dns"},
}

func TestEnsureIssuerACME(t *testing.T) {
	p, api := newTestProvider(t)
	caPEM := []byte("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")
	p.WithACMECABundle(caPEM)
	settings := acmeSettings
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &settings}); err != nil {
		t.Fatalf("EnsureIssuer() = %v", err)
	}
	obj, ok := api.get(issuerPath(ACMEIssuer(acmeSettings.Directory)))
	if !ok {
		t.Fatal("no ACME Issuer applied")
	}
	acme := obj["spec"].(map[string]any)["acme"].(map[string]any)
	if acme["server"] != settings.Directory || acme["email"] != settings.Email {
		t.Errorf("server, email = %v, %v", acme["server"], acme["email"])
	}
	if ref := acme["privateKeySecretRef"].(map[string]any); ref["name"] != ACMEAccountSecret {
		t.Errorf("privateKeySecretRef = %v", ref)
	}
	if acme["caBundle"] != base64.StdEncoding.EncodeToString(caPEM) {
		t.Errorf("caBundle = %v, want the test CA, base64", acme["caBundle"])
	}
	if meta(obj)["labels"].(map[string]any)[managedBy] != "serendip" {
		t.Errorf("labels = %v", meta(obj)["labels"])
	}

	// Nothing changed: nothing written.
	writes := api.writes
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &settings}); err != nil {
		t.Fatal(err)
	}
	if api.writes != writes {
		t.Errorf("a second EnsureIssuer with no change wrote %d times", api.writes-writes)
	}

	// cert-manager's verdict on the current generation counts; an older one doesn't.
	setReady := func(status string, gen float64) {
		obj, _ := api.get(issuerPath(ACMEIssuer(acmeSettings.Directory)))
		obj["status"] = map[string]any{"conditions": []any{map[string]any{"type": "Ready", "status": status,
			"reason": "ErrRegisterACMEAccount", "message": "Failed to register ACME account: connection refused", "observedGeneration": gen}}}
		api.put(issuerPath(ACMEIssuer(acmeSettings.Directory)), obj)
	}
	setReady("False", 1)
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &settings}); err == nil || !strings.Contains(err.Error(), "ErrRegisterACMEAccount") {
		t.Errorf("EnsureIssuer() with Ready=False = %v, want cert-manager's reason", err)
	}
	settings.Email = "other@example.com" // generation 2; the condition is about 1
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &settings}); err != nil {
		t.Errorf("EnsureIssuer() with a condition about an older generation = %v, want nil", err)
	}
	setReady("True", 2)
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &settings}); err != nil {
		t.Errorf("EnsureIssuer() with Ready=True = %v", err)
	}
	// T003's real Issuer status reads as ready.
	if err := issuerReady(objectOf(t, fixture(t, "issuer-acme")), true); err != nil {
		t.Errorf("T003's ACME Issuer: %v", err)
	}
}

func TestEnsureIssuerRefusesBadACME(t *testing.T) {
	p, api := newTestProvider(t)
	for name, spec := range map[string]reconcile.IssuerSpec{
		"no settings":       {Source: resource.CertificateACME},
		"unknown provider":  {Source: resource.CertificateACME, ACME: &resource.ACMESettings{Directory: "https://x/dir", DNS: resource.ACMEDNS{Provider: "gandi"}}},
		"missing setting":   {Source: resource.CertificateACME, ACME: &resource.ACMESettings{Directory: "https://x/dir", DNS: resource.ACMEDNS{Provider: "rfc2136"}}},
		"no credentials":    {Source: resource.CertificateACME, ACME: &resource.ACMESettings{Directory: "https://x/dir", DNS: resource.ACMEDNS{Provider: "cloudflare"}}},
		"unknown source":    {Source: "selfSigned"},
		"secret as setting": {Source: resource.CertificateACME, ACME: &resource.ACMESettings{Directory: "https://x/dir", DNS: resource.ACMEDNS{Provider: "cloudflare", CredentialsSecret: "s", Settings: map[string]string{"apiToken": "t"}}}},
	} {
		if err := p.EnsureIssuer(ctx, spec); !errors.Is(err, resource.ErrValidation) {
			t.Errorf("%s: EnsureIssuer() = %v, want a validation error", name, err)
		}
	}
	if n := api.count("PATCH"); n != 0 {
		t.Errorf("refused issuers applied %d objects", n)
	}
}

func TestEnsureIssuerOtherSources(t *testing.T) {
	tests := []struct {
		name     string
		source   resource.CertificateSource
		caIssuer map[string]any // nil: not there
		wantErr  string
		// wantIssuer is what IssuerPlatform resolves to after; "" for none.
		wantIssuer string
	}{
		{name: "internal CA ready", source: resource.CertificateInternalCA, caIssuer: map[string]any{"status": "True", "gen": 1.0}, wantIssuer: InternalCAIssuer},
		{name: "internal CA missing", source: resource.CertificateInternalCA, wantErr: "isn't there yet"},
		{name: "internal CA not ready", source: resource.CertificateInternalCA, caIssuer: map[string]any{"status": "False", "gen": 1.0}, wantErr: "isn't ready"},
		{name: "internal CA no status yet", source: resource.CertificateInternalCA, caIssuer: map[string]any{}, wantErr: "isn't ready yet"},
		{name: "imported", source: resource.CertificateImported},
		{name: "none", source: resource.CertificateNone},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, api := newTestProvider(t)
			settings := acmeSettings
			if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &settings}); err != nil {
				t.Fatal(err)
			}
			if tt.caIssuer != nil {
				ca := fixture(t, "issuer-internal-ca")
				if s, ok := tt.caIssuer["status"]; ok {
					cond := ca["status"].(map[string]any)["conditions"].([]any)[0].(map[string]any)
					cond["status"], cond["observedGeneration"] = s, tt.caIssuer["gen"]
				} else {
					delete(ca, "status")
				}
				api.put(issuerPath(InternalCAIssuer), ca)
			}
			err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: tt.source})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("EnsureIssuer() = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := api.get(issuerPath(ACMEIssuer(acmeSettings.Directory))); ok {
				t.Error("the ACME Issuer stayed")
			}
			if n := api.count("PATCH " + issuerPath(InternalCAIssuer)); n != 0 {
				t.Error("the internal CA's Issuer was written; it's only read")
			}
			issuer, err := p.issuerFor(reconcile.IssuerPlatform)
			if tt.wantIssuer == "" {
				if err == nil {
					t.Errorf("IssuerPlatform = %q, want an error (no issuer for %s)", issuer, tt.source)
				}
			} else if issuer != tt.wantIssuer {
				t.Errorf("IssuerPlatform = %q, %v, want %q", issuer, err, tt.wantIssuer)
			}
			// Again: the ACME Issuer is already gone, which is fine.
			if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: tt.source}); err != nil {
				t.Errorf("second EnsureIssuer() = %v", err)
			}
		})
	}
}

// A new directory is a new Issuer, so the Certificates' issuerRef changes
// and cert-manager issues them again; the old directory's Issuer, and the
// one from before T019, go. Others Serendip didn't name for ACME stay.
func TestEnsureIssuerDirectoryChange(t *testing.T) {
	p, api := newTestProvider(t)
	labelled := func(name string) map[string]any {
		return map[string]any{"apiVersion": certManagerAPI, "kind": "Issuer",
			"metadata": map[string]any{"name": name, "namespace": Namespace, "labels": map[string]any{managedBy: kubernetes.FieldManager}, "generation": 1.0}}
	}
	api.put(issuerPath(legacyACMEIssuer), labelled(legacyACMEIssuer))
	api.put(issuerPath("serendip-other"), labelled("serendip-other"))

	staging, production := acmeSettings, acmeSettings
	staging.Directory = "https://acme-staging-v02.api.letsencrypt.org/directory"
	production.Directory = "https://acme-v02.api.letsencrypt.org/directory"
	first, second := ACMEIssuer(staging.Directory), ACMEIssuer(production.Directory)
	if first == second || !isACMEIssuer(first) || !isACMEIssuer(second) || len(first) != len(acmeIssuerPrefix)+acmeIssuerHash {
		t.Fatalf("ACMEIssuer: %q, %q", first, second)
	}
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &staging}); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.get(issuerPath(legacyACMEIssuer)); ok {
		t.Error("the Issuer named before T019 stayed")
	}
	wildcard := reconcile.CertificateSpec{Name: resource.CertificateWildcard, DNSNames: []string{"*.lab.example.com"}, Issuer: reconcile.IssuerPlatform}
	if err := p.EnsureCertificate(ctx, wildcard); err != nil {
		t.Fatal(err)
	}

	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &production}); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.get(issuerPath(first)); ok {
		t.Error("the staging directory's Issuer stayed")
	}
	obj, ok := api.get(issuerPath(second))
	if !ok || obj["spec"].(map[string]any)["acme"].(map[string]any)["server"] != production.Directory {
		t.Fatalf("production's Issuer: %v, %v", ok, obj)
	}
	if ref := obj["spec"].(map[string]any)["acme"].(map[string]any)["privateKeySecretRef"].(map[string]any); ref["name"] != ACMEAccountSecret {
		t.Errorf("privateKeySecretRef = %v, want the one account key", ref)
	}
	if err := p.EnsureCertificate(ctx, wildcard); err != nil {
		t.Fatal(err)
	}
	cert, _ := api.get(certificatePath(resource.CertificateWildcard))
	if ref := cert["spec"].(map[string]any)["issuerRef"].(map[string]any); ref["name"] != second {
		t.Errorf("after the directory change, issuerRef = %v, want %s (a changed issuerRef is what makes cert-manager issue again)", ref, second)
	}
	if _, ok := api.get(issuerPath("serendip-other")); !ok {
		t.Error("an Issuer not named for ACME was removed")
	}

	// Another source: no ACME Issuer stays.
	api.put(issuerPath(InternalCAIssuer), fixture(t, "issuer-internal-ca"))
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateInternalCA}); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.get(issuerPath(second)); ok {
		t.Error("the ACME Issuer stayed after a change to the internal CA")
	}
}

// Without cert-manager's Issuer kind (mid-install), there's no ACME Issuer
// to remove, so a source with none still succeeds; another failure counts.
func TestEnsureIssuerNoIssuerKind(t *testing.T) {
	p, api := newTestProvider(t)
	api.fail = map[string]int{"GET /apis/cert-manager.io/v1/namespaces/" + Namespace + "/issuers": http.StatusNotFound}
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateNone}); err != nil {
		t.Errorf("EnsureIssuer(none) with no Issuer kind = %v, want nil", err)
	}
	api.fail = map[string]int{"GET /apis/cert-manager.io/v1/namespaces/" + Namespace + "/issuers": http.StatusForbidden}
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateNone}); err == nil || !strings.Contains(err.Error(), "list Issuers") {
		t.Errorf("EnsureIssuer(none) with the list refused = %v, want the failure", err)
	}
}

func TestIsACMEIssuer(t *testing.T) {
	for name, want := range map[string]bool{
		"serendip-acme":             true,
		"serendip-acme-0123456789":  true,
		"serendip-acme-account":     false,
		"serendip-acme-dns":         false,
		"serendip-acme-0123456789a": false,
		"serendip-acme-012345678g":  false,
		"serendip-internal-ca":      false,
	} {
		if got := isACMEIssuer(name); got != want {
			t.Errorf("isACMEIssuer(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestEnsureCertificate(t *testing.T) {
	p, api := newTestProvider(t)
	wildcard := reconcile.CertificateSpec{Name: resource.CertificateWildcard, DNSNames: []string{"*.lab.example.com"}, Issuer: reconcile.IssuerPlatform}
	if err := p.EnsureCertificate(ctx, wildcard); err == nil || !strings.Contains(err.Error(), "EnsureIssuer runs first") {
		t.Errorf("EnsureCertificate() before EnsureIssuer = %v", err)
	}
	// The agent channel's needs no platform issuer.
	agent := reconcile.CertificateSpec{Name: resource.CertificateAgentChannel, IPAddresses: []string{"192.168.1.22"}, Issuer: reconcile.IssuerInternalCA}
	if err := p.EnsureCertificate(ctx, agent); err != nil {
		t.Fatal(err)
	}
	obj, _ := api.get(certificatePath(resource.CertificateAgentChannel))
	spec := obj["spec"].(map[string]any)
	want := map[string]any{
		"secretName":  resource.CertificateAgentChannel,
		"ipAddresses": []any{"192.168.1.22"},
		"issuerRef":   map[string]any{"name": InternalCAIssuer, "kind": "Issuer", "group": "cert-manager.io"},
		"privateKey":  map[string]any{"algorithm": "ECDSA", "size": 256.0, "rotationPolicy": "Always"},
	}
	if !reflect.DeepEqual(spec, want) {
		t.Errorf("agent channel spec = %v, want %v", spec, want)
	}

	settings := acmeSettings
	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateACME, ACME: &settings}); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureCertificate(ctx, wildcard); err != nil {
		t.Fatal(err)
	}
	obj, _ = api.get(certificatePath(resource.CertificateWildcard))
	if ref := obj["spec"].(map[string]any)["issuerRef"].(map[string]any); ref["name"] != ACMEIssuer(acmeSettings.Directory) {
		t.Errorf("wildcard issuerRef = %v, want %s", ref, ACMEIssuer(acmeSettings.Directory))
	}
	if names := obj["spec"].(map[string]any)["dnsNames"]; !reflect.DeepEqual(names, []any{"*.lab.example.com"}) {
		t.Errorf("dnsNames = %v", names)
	}
	writes := api.writes
	if err := p.EnsureCertificate(ctx, wildcard); err != nil || api.writes != writes {
		t.Errorf("a second EnsureCertificate() = %v, wrote %d", err, api.writes-writes)
	}

	if err := p.EnsureIssuer(ctx, reconcile.IssuerSpec{Source: resource.CertificateImported}); err != nil {
		t.Fatal(err)
	}
	if err := p.EnsureCertificate(ctx, wildcard); err == nil {
		t.Error("EnsureCertificate() from the platform's issuer with the imported source = nil, want an error")
	}
	for name, spec := range map[string]reconcile.CertificateSpec{
		"not the platform's": {Name: "openbao-tls", DNSNames: []string{"openbao"}, Issuer: reconcile.IssuerInternalCA},
		"names nothing":      {Name: resource.CertificateConsole, Issuer: reconcile.IssuerInternalCA},
		"unknown issuer":     {Name: resource.CertificateConsole, DNSNames: []string{"x.example.com"}, Issuer: "other"},
	} {
		if err := p.EnsureCertificate(ctx, spec); err == nil {
			t.Errorf("%s: EnsureCertificate() = nil", name)
		}
	}
}

func TestRemoveCertificate(t *testing.T) {
	p, api := newTestProvider(t)
	api.put(certificatePath(resource.CertificateConsole), fixture(t, "certificate-issued"))
	api.put(secretPath(resource.CertificateConsole), fixture(t, "secret-issued"))
	if err := p.RemoveCertificate(ctx, resource.CertificateConsole); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{certificatePath(resource.CertificateConsole), secretPath(resource.CertificateConsole)} {
		if _, ok := api.get(path); ok {
			t.Errorf("%s is still there", path)
		}
	}
	if err := p.RemoveCertificate(ctx, resource.CertificateConsole); err != nil {
		t.Errorf("RemoveCertificate() of one already gone = %v", err)
	}
	if err := p.RemoveCertificate(ctx, "openbao-tls"); err == nil {
		t.Error("RemoveCertificate(openbao-tls) = nil, want a refusal")
	}
}

func TestCertificateObservation(t *testing.T) {
	at := func(s string) *time.Time {
		v, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return &v
	}
	issuedLeaf := leafOf(t, fixture(t, "secret-issued"))
	ipLeaf := leafOf(t, fixture(t, "secret-ip"))
	tests := []struct {
		name string
		// setup puts the fixtures in place for resource.CertificateConsole
		// (or, for the agent channel, CertificateAgentChannel).
		setup func(t *testing.T, api *fakeAPI)
		cert  string
		check func(t *testing.T, o reconcile.CertificateObservation)
	}{
		{name: "issued by ACME", cert: resource.CertificateConsole, setup: func(t *testing.T, api *fakeAPI) {
			api.put(certificatePath(resource.CertificateConsole), fixture(t, "certificate-issued"))
			api.put(secretPath(resource.CertificateConsole), fixture(t, "secret-issued"))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			want := reconcile.CertificateObservation{Found: true, DNSNames: []string{"t034.test"}, IPAddresses: []string{},
				SHA256: fingerprint(issuedLeaf), Issuer: "CN=Pebble Intermediate CA 58c325", NotBefore: at("2026-12-24T02:14:48Z"), NotAfter: at("2027-03-24T02:14:47Z"),
				RenewalTime: at("2027-02-22T02:14:47Z"), Ready: true, ReadyReason: "Ready", ReadyMessage: "Certificate is up to date and has not expired"}
			if !reflect.DeepEqual(o, want) {
				t.Errorf("observation =\n%+v\nwant\n%+v", o, want)
			}
		}},
		{name: "pending challenge", cert: resource.CertificateConsole, setup: func(t *testing.T, api *fakeAPI) {
			api.put(certificatePath(resource.CertificateConsole), fromACME(renamed(t, fixture(t, "certificate-pending"), "t007-pending", resource.CertificateConsole)))
			api.putList(t, acmePath("orders"), renamed(t, fixture(t, "orders"), "t007-pending", resource.CertificateConsole))
			api.putList(t, acmePath("challenges"), renamed(t, fixture(t, "challenges"), "t007-pending", resource.CertificateConsole))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			if !o.Found || o.Ready || o.ReadyReason != "DoesNotExist" || !o.Issuing || !o.IssuingSince.Equal(*at("2026-12-24T05:38:29Z")) {
				t.Errorf("observation = %+v, want issuing since 05:38:29 and not ready", o)
			}
			if !strings.Contains(o.ChallengeReason, "got 'SERVFAIL'") {
				t.Errorf("ChallengeReason = %q, want the Challenge's reason", o.ChallengeReason)
			}
			if o.LastFailure != nil || o.FailureMessage != "" || o.SHA256 != "" {
				t.Errorf("observation = %+v, want no failure and no leaf", o)
			}
		}},
		{name: "a challenge of another revision doesn't count", cert: resource.CertificateConsole, setup: func(t *testing.T, api *fakeAPI) {
			c := fromACME(renamed(t, fixture(t, "certificate-pending"), "t007-pending", resource.CertificateConsole))
			c["status"].(map[string]any)["revision"] = 1.0 // so the issue running is revision 2
			api.put(certificatePath(resource.CertificateConsole), c)
			api.putList(t, acmePath("orders"), renamed(t, fixture(t, "orders"), "t007-pending", resource.CertificateConsole))
			api.putList(t, acmePath("challenges"), renamed(t, fixture(t, "challenges"), "t007-pending", resource.CertificateConsole))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			if !o.Issuing || o.ChallengeReason != "" {
				t.Errorf("Issuing, ChallengeReason = %v, %q, want true and none", o.Issuing, o.ChallengeReason)
			}
		}},
		{name: "refused by the CA", cert: resource.CertificateConsole, setup: func(t *testing.T, api *fakeAPI) {
			api.put(certificatePath(resource.CertificateConsole), renamed(t, fixture(t, "certificate-refused"), "t007-refused", resource.CertificateConsole))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			if o.Ready || o.Issuing || o.FailedAttempts != 1 || o.LastFailure == nil || !o.LastFailure.Equal(*at("2026-12-24T05:38:29Z")) {
				t.Errorf("observation = %+v, want one failed attempt at 05:38:29", o)
			}
			if !strings.Contains(o.FailureMessage, "rejectedIdentifier") {
				t.Errorf("FailureMessage = %q", o.FailureMessage)
			}
		}},
		{name: "agent channel by IP from the internal CA", cert: resource.CertificateAgentChannel, setup: func(t *testing.T, api *fakeAPI) {
			api.put(certificatePath(resource.CertificateAgentChannel), renamed(t, fixture(t, "certificate-ip"), "t007-ip", resource.CertificateAgentChannel))
			api.put(secretPath(resource.CertificateAgentChannel), renamed(t, fixture(t, "secret-ip"), "t007-ip", resource.CertificateAgentChannel))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			if !o.Ready || !slices.Equal(o.IPAddresses, []string{"192.168.65.254"}) || len(o.DNSNames) != 0 || o.SHA256 != fingerprint(ipLeaf) || o.Issuer != "CN=Serendip internal CA" {
				t.Errorf("observation = %+v, want ready for 192.168.65.254", o)
			}
		}},
		{name: "not there", cert: resource.CertificateConsole, setup: func(*testing.T, *fakeAPI) {},
			check: func(t *testing.T, o reconcile.CertificateObservation) {
				if !reflect.DeepEqual(o, reconcile.CertificateObservation{}) {
					t.Errorf("observation = %+v, want not found", o)
				}
			}},
		{name: "a change cert-manager hasn't seen", cert: resource.CertificateConsole, setup: func(t *testing.T, api *fakeAPI) {
			c := fixture(t, "certificate-issued")
			meta(c)["generation"] = 2.0
			api.put(certificatePath(resource.CertificateConsole), c)
			api.put(secretPath(resource.CertificateConsole), fixture(t, "secret-issued"))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			if o.Ready || o.ReadyReason != "Pending" {
				t.Errorf("Ready, reason = %v, %q, want Pending", o.Ready, o.ReadyReason)
			}
		}},
		{name: "a name the served leaf lacks", cert: resource.CertificateConsole, setup: func(t *testing.T, api *fakeAPI) {
			c := fixture(t, "certificate-issued")
			c["spec"].(map[string]any)["dnsNames"] = []any{"other.t034.test"}
			api.put(certificatePath(resource.CertificateConsole), c)
			api.put(secretPath(resource.CertificateConsole), fixture(t, "secret-issued"))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			if o.Ready || o.ReadyReason != "NamesPending" || !strings.Contains(o.ReadyMessage, "other.t034.test") {
				t.Errorf("Ready, reason, message = %v, %q, %q", o.Ready, o.ReadyReason, o.ReadyMessage)
			}
			if !slices.Equal(o.DNSNames, []string{"t034.test"}) {
				t.Errorf("DNSNames = %v, want the served leaf's", o.DNSNames)
			}
		}},
		{name: "ready but its Secret is gone", cert: resource.CertificateConsole, setup: func(t *testing.T, api *fakeAPI) {
			api.put(certificatePath(resource.CertificateConsole), fixture(t, "certificate-issued"))
		}, check: func(t *testing.T, o reconcile.CertificateObservation) {
			if o.Ready || o.ReadyReason != "SecretMissing" {
				t.Errorf("Ready, reason = %v, %q, want SecretMissing", o.Ready, o.ReadyReason)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, api := newTestProvider(t)
			tt.setup(t, api)
			o, err := p.Certificate(ctx, tt.cert)
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, o)
		})
	}
	p, _ := newTestProvider(t)
	if _, err := p.Certificate(ctx, "openbao-tls"); err == nil {
		t.Error("Certificate(openbao-tls) = nil error, want a refusal")
	}
}

// Orders aren't listed unless an issue is running.
func TestCertificateListsOrdersOnlyWhileIssuing(t *testing.T) {
	p, api := newTestProvider(t)
	api.put(certificatePath(resource.CertificateConsole), fixture(t, "certificate-issued"))
	api.put(secretPath(resource.CertificateConsole), fixture(t, "secret-issued"))
	if _, err := p.Certificate(ctx, resource.CertificateConsole); err != nil {
		t.Fatal(err)
	}
	if n := api.count("GET " + acmePath("")); n != 0 {
		t.Errorf("listed ACME objects %d times for a certificate that isn't issuing", n)
	}
}

func TestMaterial(t *testing.T) {
	certPEM, keyPEM := selfSigned(t, false, time.Now().Add(-time.Hour), time.Now().Add(90*24*time.Hour), "lab.example.com", "*.lab.example.com")
	_, otherKey := selfSigned(t, false, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), "x.example.com")

	p, api := newTestProvider(t)
	if err := p.PutKeyPair(ctx, resource.CertificateImportedKeyPair, certPEM, otherKey); err == nil {
		t.Error("PutKeyPair() with a key that isn't the certificate's = nil")
	}
	if err := p.PutKeyPair(ctx, resource.CertificateImportedKeyPair, certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	s, _ := api.get(secretPath(resource.CertificateImportedKeyPair))
	if s["type"] != secretTypeTLS || meta(s)["labels"].(map[string]any)[materialLabel] != "true" {
		t.Errorf("Secret = type %v, labels %v", s["type"], meta(s)["labels"])
	}
	if d := s["data"].(map[string]any); d["tls.crt"] != base64.StdEncoding.EncodeToString(certPEM) || d["tls.key"] != base64.StdEncoding.EncodeToString(keyPEM) {
		t.Error("the Secret doesn't hold the pair")
	}
	o, err := p.Certificate(ctx, resource.CertificateImportedKeyPair)
	if err != nil || !o.Found || !o.Ready || !slices.Equal(o.DNSNames, []string{"lab.example.com", "*.lab.example.com"}) {
		t.Errorf("Certificate(imported) = %+v, %v", o, err)
	}

	// DNS credentials replace what was stored before.
	if err := p.PutDNSCredentials(ctx, "serendip-acme-dns", map[string][]byte{"accessKeyID": []byte("a"), "secretAccessKey": []byte("b")}, false); err != nil {
		t.Fatal(err)
	}
	if err := p.PutDNSCredentials(ctx, "serendip-acme-dns", map[string][]byte{"apiToken": []byte("t")}, false); err != nil {
		t.Fatal(err)
	}
	s, _ = api.get(secretPath("serendip-acme-dns"))
	if d := s["data"].(map[string]any); len(d) != 1 || d["apiToken"] != base64.StdEncoding.EncodeToString([]byte("t")) || s["type"] != secretTypeOpaque {
		t.Errorf("credentials Secret = %v", s)
	}
	// keepOthers: a key sent replaces its own, and the rest stay (the
	// whole Secret is applied, so they must be sent with it).
	if err := p.PutDNSCredentials(ctx, "serendip-acme-dns", map[string][]byte{"accessKeyID": []byte("a"), "secretAccessKey": []byte("b")}, false); err != nil {
		t.Fatal(err)
	}
	if err := p.PutDNSCredentials(ctx, "serendip-acme-dns", map[string][]byte{"secretAccessKey": []byte(" b2\n")}, true); err != nil {
		t.Fatal(err)
	}
	s, _ = api.get(secretPath("serendip-acme-dns"))
	if d := s["data"].(map[string]any); len(d) != 2 || d["accessKeyID"] != base64.StdEncoding.EncodeToString([]byte("a")) ||
		d["secretAccessKey"] != base64.StdEncoding.EncodeToString([]byte("b2")) {
		t.Errorf("credentials Secret after keepOthers = %v", d)
	}
	if err := p.PutDNSCredentials(ctx, "serendip-acme-dns", nil, false); err == nil {
		t.Error("PutDNSCredentials() with nothing = nil")
	}
	// A Secret of another type under the same name isn't replaced.
	if err := p.PutKeyPair(ctx, "serendip-acme-dns", certPEM, keyPEM); err == nil || !strings.Contains(err.Error(), "of type Opaque") {
		t.Errorf("PutKeyPair() over Opaque material = %v", err)
	}

	// Secrets this package didn't store are left alone.
	api.put(secretPath("openbao-tls"), map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "openbao-tls"}, "type": secretTypeTLS})
	var fm *reconcile.ForeignMaterialError
	if err := p.PutKeyPair(ctx, "openbao-tls", certPEM, keyPEM); !errors.As(err, &fm) || fm.Secret != (reconcile.SecretRef{Namespace: Namespace, Name: "openbao-tls"}) {
		t.Errorf("PutKeyPair() over another Secret = %v, want a ForeignMaterialError naming it", err)
	}
	if err := p.PutDNSCredentials(ctx, "openbao-tls", map[string][]byte{"apiToken": []byte("t")}, false); !errors.Is(err, reconcile.ErrForeignMaterial) {
		t.Errorf("PutDNSCredentials() over another Secret = %v, want ErrForeignMaterial", err)
	}
	if err := p.RemoveSecret(ctx, "openbao-tls"); err == nil {
		t.Error("RemoveSecret() of another Secret = nil")
	}
	if _, ok := api.get(secretPath("openbao-tls")); !ok {
		t.Fatal("another Secret was removed")
	}
	if n := api.count("PATCH " + secretPath("openbao-tls")); n != 0 {
		t.Error("another Secret was written")
	}

	if has, err := p.HasMaterial(ctx, "serendip-acme-dns"); err != nil || !has {
		t.Errorf("HasMaterial(stored) = %v, %v", has, err)
	}
	if _, err := p.HasMaterial(ctx, "openbao-tls"); err == nil {
		t.Error("HasMaterial() of another Secret = nil error")
	}
	if err := p.RemoveSecret(ctx, "serendip-acme-dns"); err != nil {
		t.Fatal(err)
	}
	if _, ok := api.get(secretPath("serendip-acme-dns")); ok {
		t.Error("RemoveSecret() left the Secret")
	}
	if has, err := p.HasMaterial(ctx, "serendip-acme-dns"); err != nil || has {
		t.Errorf("HasMaterial(removed) = %v, %v", has, err)
	}
	if err := p.RemoveSecret(ctx, "serendip-acme-dns"); err != nil {
		t.Errorf("RemoveSecret() of one gone = %v", err)
	}
}

func TestImportedKeyPairDates(t *testing.T) {
	now := time.Now()
	tests := []struct {
		name       string
		from, to   time.Time
		wantReady  bool
		wantReason string
	}{
		{name: "valid", from: now.Add(-time.Hour), to: now.Add(30 * 24 * time.Hour), wantReady: true, wantReason: "Ready"},
		{name: "ended", from: now.Add(-48 * time.Hour), to: now.Add(-time.Hour), wantReason: "Expired"},
		{name: "not yet", from: now.Add(time.Hour), to: now.Add(48 * time.Hour), wantReason: "NotYetValid"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, api := newTestProvider(t)
			certPEM, _ := selfSigned(t, false, tt.from, tt.to, "lab.example.com")
			api.put(secretPath(resource.CertificateImportedKeyPair), map[string]any{"apiVersion": "v1", "kind": "Secret",
				"metadata": map[string]any{"name": resource.CertificateImportedKeyPair}, "data": map[string]any{"tls.crt": base64.StdEncoding.EncodeToString(certPEM)}})
			o, err := p.Certificate(ctx, resource.CertificateImportedKeyPair)
			if err != nil {
				t.Fatal(err)
			}
			if o.Ready != tt.wantReady || o.ReadyReason != tt.wantReason || o.NotAfter == nil {
				t.Errorf("Ready, reason, notAfter = %v, %q, %v, want %v, %q", o.Ready, o.ReadyReason, o.NotAfter, tt.wantReady, tt.wantReason)
			}
		})
	}
	p, _ := newTestProvider(t)
	if o, err := p.Certificate(ctx, resource.CertificateImportedKeyPair); err != nil || o.Found {
		t.Errorf("Certificate(imported) with none = %+v, %v, want not found", o, err)
	}
}

func TestCACertificate(t *testing.T) {
	caPEM, caKey := selfSigned(t, true, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), "")
	leafPEM, _ := selfSigned(t, false, time.Now().Add(-time.Hour), time.Now().Add(time.Hour), "x.example.com")
	secret := func(cert, key []byte) map[string]any {
		return map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": InternalCAIssuer},
			"data": map[string]any{"tls.crt": base64.StdEncoding.EncodeToString(cert), "tls.key": base64.StdEncoding.EncodeToString(key), "ca.crt": base64.StdEncoding.EncodeToString(cert)}}
	}

	p, api := newTestProvider(t)
	if _, err := p.CACertificate(ctx); err == nil || !strings.Contains(err.Error(), "isn't issued yet") {
		t.Errorf("CACertificate() with no CA = %v", err)
	}
	api.put(secretPath(InternalCAIssuer), secret(caPEM, caKey))
	got, err := p.CACertificate(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(got), "PRIVATE KEY") || strings.TrimSpace(string(got)) != strings.TrimSpace(string(caPEM)) {
		t.Errorf("CACertificate() = %s, want the CA's certificate alone", got)
	}
	api.put(secretPath(InternalCAIssuer), secret(leafPEM, caKey))
	if _, err := p.CACertificate(ctx); err == nil || !strings.Contains(err.Error(), "isn't a CA's") {
		t.Errorf("CACertificate() of a leaf = %v", err)
	}
}

func TestClip(t *testing.T) {
	if clip("short") != "short" {
		t.Error("clip changed a short message")
	}
	long := strings.Repeat("é", maxMessage) // two bytes each
	got := clip(long)
	if len(got) > maxMessage+3 || !strings.HasSuffix(got, "...") || !strings.HasPrefix(long, strings.TrimSuffix(got, "...")) {
		t.Errorf("clip() = %d bytes, cut mid-rune or not marked", len(got))
	}
}

// selfSigned is a self-signed ECDSA certificate and key, PEM.
func selfSigned(t *testing.T, isCA bool, from, to time.Time, names ...string) (certPEM, keyPEM []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "test"},
		NotBefore: from, NotAfter: to, IsCA: isCA, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
	}
	for _, n := range names {
		if n != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, n)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	kder, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})
}

func leafOf(t *testing.T, secret map[string]any) *x509.Certificate {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(secret["data"].(map[string]any)["tls.crt"].(string))
	if err != nil {
		t.Fatal(err)
	}
	c, err := firstCertificate(b)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func fingerprint(c *x509.Certificate) string {
	sum := sha256.Sum256(c.Raw)
	return hex.EncodeToString(sum[:])
}
