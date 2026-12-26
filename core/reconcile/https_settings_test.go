package reconcile_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeMaterial records what was stored; err fails every call.
type fakeMaterial struct {
	creds   map[string]map[string][]byte
	pairs   map[string][2][]byte
	removed []string
	err     error
}

func (f *fakeMaterial) PutKeyPair(_ context.Context, name string, cert, key []byte) error {
	if f.err != nil {
		return f.err
	}
	f.pairs[name] = [2][]byte{cert, key}
	return nil
}

func (f *fakeMaterial) PutDNSCredentials(_ context.Context, name string, v map[string][]byte, keepOthers bool) error {
	if f.err != nil {
		return f.err
	}
	// As the provider: the whole Secret is applied, so without keepOthers
	// a key left out is gone.
	if stored, ok := f.creds[name]; ok && keepOthers {
		merged := map[string][]byte{}
		for k, x := range stored {
			merged[k] = x
		}
		for k, x := range v {
			merged[k] = x
		}
		v = merged
	}
	f.creds[name] = v
	return nil
}

func (f *fakeMaterial) RemoveSecret(_ context.Context, name string) error {
	f.removed = append(f.removed, name)
	if f.err == nil {
		delete(f.creds, name)
		delete(f.pairs, name)
	}
	return f.err
}

func (f *fakeMaterial) HasMaterial(_ context.Context, name string) (bool, error) {
	if f.err != nil {
		return false, f.err
	}
	_, cred := f.creds[name]
	_, pair := f.pairs[name]
	return cred || pair, nil
}

type fakeDNSProviders struct{}

func (fakeDNSProviders) DNSProviders() []reconcile.DNSProviderInfo {
	return []reconcile.DNSProviderInfo{
		{Name: "cloudflare", Fields: []reconcile.DNSField{{Name: "apiToken", Secret: true, Required: true}}},
		{Name: "rfc2136", Fields: []reconcile.DNSField{{Name: "nameserver", Required: true}, {Name: "tsigKeyName"},
			{Name: "tsigSecret", Secret: true, With: "tsigKeyName"}}},
		{Name: "digitalocean", Fields: []reconcile.DNSField{{Name: "token", Secret: true, Required: true}}},
		{Name: "route53", Fields: []reconcile.DNSField{{Name: "region"}, {Name: "accessKeyID", Secret: true, Required: true},
			{Name: "secretAccessKey", Secret: true, Required: true}}},
	}
}

func (fakeDNSProviders) CheckDNSCredentials(context.Context, resource.ACMEDNS, map[string][]byte, string) error {
	return nil
}

func newSettings(t *testing.T) (*reconcile.HTTPSSettings, *fakeMaterial, store.HTTPSStore) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "https.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	st := sqlite.NewHTTPS(db)
	m := &fakeMaterial{creds: map[string]map[string][]byte{}, pairs: map[string][2][]byte{}}
	return reconcile.NewHTTPSSettings(reconcile.HTTPSSettingsOptions{Store: st, Material: m, DNS: fakeDNSProviders{}}), m, st
}

func cloudflare(domain string) resource.HTTPSSpec {
	return resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: domain, CertificateSource: resource.CertificateACME,
		ACME: &resource.ACMESettings{Directory: "https://acme-staging-v02.api.letsencrypt.org/directory", DNS: resource.ACMEDNS{Provider: "cloudflare"}}}
}

func gen(n int64) *int64 { return &n }

func TestHTTPSSettings_Put(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:admin")
	h, m, _ := newSettings(t)

	// Credentials go to their Secret, trimmed; the spec names it. The spec
	// it replaced is answered: the default, HTTPS off.
	s, before, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("Lab.Example.com."), Credentials: map[string][]byte{"apiToken": []byte("tok-1\n")}})
	if err != nil {
		t.Fatal(err)
	}
	if before.On() {
		t.Errorf("the spec replaced = %+v, want the default (off)", before)
	}
	if s.Generation != 1 || s.Spec.Domain != "lab.example.com" || s.Spec.ACME.DNS.CredentialsSecret != resource.CertificateDNSCredentials {
		t.Fatalf("stored %+v", s)
	}
	if got := string(m.creds[resource.CertificateDNSCredentials]["apiToken"]); got != "tok-1" {
		t.Fatalf("stored token %q", got)
	}
	if v := h.CredentialsView(s.Spec); !reflect.DeepEqual(v, map[string]string{"apiToken": resource.SecretSet}) {
		t.Errorf("view = %v", v)
	}

	// Sent back as "<set>", the stored token stays and nothing changes.
	m.creds = map[string]map[string][]byte{}
	s, before, err = h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte(resource.SecretSet)}, Generation: gen(1)})
	if err != nil || s.Generation != 1 || len(m.creds) != 0 || s.Spec.ACME.DNS.CredentialsSecret != resource.CertificateDNSCredentials {
		t.Fatalf("round trip = %+v, %v (creds %v)", s, err, m.creds)
	}
	if before.Domain != "lab.example.com" {
		t.Errorf("the spec replaced = %+v, want the one stored first", before)
	}

	refused := []struct {
		name string
		c    reconcile.HTTPSChange
		want error
	}{
		{"a stale generation", reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("tok-2")}, Generation: gen(0)}, store.ErrConflict},
		{"a Secret the client names", reconcile.HTTPSChange{Spec: func() resource.HTTPSSpec {
			s := cloudflare("lab.example.com")
			s.ACME.DNS.CredentialsSecret = "kube-root-ca"
			return s
		}()}, resource.ErrValidation},
		{"another provider without its credentials", reconcile.HTTPSChange{Spec: func() resource.HTTPSSpec {
			s := cloudflare("lab.example.com")
			s.ACME.DNS.Provider = "digitalocean"
			return s
		}()}, resource.ErrValidation},
		{"a credential the provider doesn't take", reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiKey": []byte("k")}}, resource.ErrValidation},
		{"an empty credential", reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte(" \n")}}, resource.ErrValidation},
		{"credentials without ACME", reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com",
			CertificateSource: resource.CertificateInternalCA}, Credentials: map[string][]byte{"apiToken": []byte("t")}}, resource.ErrValidation},
		{"an address name with ACME", reconcile.HTTPSChange{Spec: func() resource.HTTPSSpec {
			s := cloudflare("192-168-1-22.sslip.io")
			s.DomainSource = resource.DomainAddressName
			return s
		}()}, resource.ErrValidation},
		{"a TSIG key's name without its secret", reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com",
			CertificateSource: resource.CertificateACME, ACME: &resource.ACMESettings{Directory: "https://pebble:14000/dir",
				DNS: resource.ACMEDNS{Provider: "rfc2136", Settings: map[string]string{"nameserver": "10.0.0.53:53", "tsigKeyName": "t034"}}}}}, resource.ErrValidation},
	}
	for _, tt := range refused {
		if _, _, err := h.Put(ctx, tt.c); !errors.Is(err, tt.want) {
			t.Errorf("%s: %v, want %v", tt.name, err, tt.want)
		}
	}
	if len(m.creds) != 0 {
		t.Errorf("a refused change stored credentials: %v", m.creds)
	}

	// RFC2136 with a TSIG key: its secret shows as set; without the key's
	// name, it isn't read.
	s, _, err = h.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com",
		CertificateSource: resource.CertificateACME, ACME: &resource.ACMESettings{Directory: "https://pebble:14000/dir",
			DNS: resource.ACMEDNS{Provider: "rfc2136", Settings: map[string]string{"nameserver": "10.0.0.53:53", "tsigKeyName": "t034"}}}},
		Credentials: map[string][]byte{"tsigSecret": []byte("c2VjcmV0")}})
	if err != nil {
		t.Fatal(err)
	}
	if v := h.CredentialsView(s.Spec); !reflect.DeepEqual(v, map[string]string{"tsigSecret": resource.SecretSet}) {
		t.Errorf("rfc2136 view = %v", v)
	}
	noKey := s.Spec
	noKey.ACME = &resource.ACMESettings{Directory: noKey.ACME.Directory, DNS: resource.ACMEDNS{Provider: "rfc2136",
		CredentialsSecret: resource.CertificateDNSCredentials, Settings: map[string]string{"nameserver": "10.0.0.53:53"}}}
	if v := h.CredentialsView(noKey); len(v) != 0 {
		t.Errorf("rfc2136 without a key's name = %v", v)
	}
}

func TestHTTPSSettings_PutWithoutTheProvider(t *testing.T) {
	ctx := context.Background()
	h, m, st := newSettings(t)
	m.err = errors.New("the cluster is away")
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("t")}}); err == nil || !strings.Contains(err.Error(), m.err.Error()) {
		t.Fatalf("a failed Secret write = %v", err)
	}
	// A provider's refusal never answers as a validation error: its text
	// might quote what it was given.
	m.err = fmt.Errorf("%w: the cluster refused value tok-quoted", resource.ErrValidation)
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("tok-quoted")}}); err == nil || errors.Is(err, resource.ErrValidation) {
		t.Fatalf("a refused Secret write = %v, want an opaque error", err)
	}
	// A Secret of that name that Serendip didn't store: refused in core's
	// words (which Secret, and what to do), not the provider's.
	m.err = fmt.Errorf("provider: %w (no label)", &reconcile.ForeignMaterialError{Secret: reconcile.SecretRef{Namespace: "ns-x", Name: "serendip-acme-dns"}})
	_, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("t")}})
	if !errors.Is(err, reconcile.ErrForeignMaterial) || !strings.Contains(err.Error(), "a Secret ns-x/serendip-acme-dns") ||
		!strings.Contains(err.Error(), "remove it, then send the change again") || strings.Contains(err.Error(), "provider:") {
		t.Fatalf("a Secret in the way = %v", err)
	}
	m.err = reconcile.ErrProviderNotReady
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("t")}}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Fatalf("a provider not ready = %v", err)
	}
	if s, _ := st.GetHTTPS(ctx); s.Generation != 0 {
		t.Fatalf("stored after a failed Secret write: %+v", s)
	}
	none := reconcile.NewHTTPSSettings(reconcile.HTTPSSettingsOptions{Store: st})
	if _, _, err := none.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("t")}}); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Fatalf("without a provider = %v, want ErrProviderNotReady", err)
	}
	// What needs no provider is stored without one.
	if s, _, err := none.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainAddressName, Domain: "192-168-1-22.sslip.io",
		CertificateSource: resource.CertificateInternalCA}}); err != nil || s.Generation != 1 {
		t.Fatalf("address name = %+v, %v", s, err)
	}
}

// A process that couldn't serve HTTPS refuses a change that turns it on,
// before anything is written (spec 034 plan decision 11), and still takes
// localhost.
func TestHTTPSSettings_CanServe(t *testing.T) {
	ctx := context.Background()
	_, m, st := newSettings(t)
	why := errors.New("SERENDIP_ADDR=:8080 isn't a loopback address")
	h := reconcile.NewHTTPSSettings(reconcile.HTTPSSettingsOptions{Store: st, Material: m, DNS: fakeDNSProviders{},
		CanServe: func() error { return why }})
	on := resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com", CertificateSource: resource.CertificateInternalCA}
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: on}); !errors.Is(err, resource.ErrValidation) || !strings.Contains(err.Error(), why.Error()) {
		t.Fatalf("on = %v, want a validation error naming why", err)
	}
	if _, err := h.Prepare(reconcile.HTTPSChange{Spec: on}, resource.DefaultHTTPS()); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("setup's prepare = %v, want the same refusal", err)
	}
	if s, _ := st.GetHTTPS(ctx); s.Generation != 0 {
		t.Fatalf("stored after the refusal: %+v", s)
	}
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: resource.DefaultHTTPS().Spec}); err != nil {
		t.Fatalf("localhost = %v, want it taken", err)
	}
}

// selfSigned is a PEM certificate and key for names, valid for days.
func selfSigned(t *testing.T, days int, names ...string) ([]byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names,
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Duration(days) * 24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	k, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: k})
}

func TestHTTPSSettings_ImportAndRemove(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:admin")
	h, m, _ := newSettings(t)
	cert, key := selfSigned(t, 90, "lab.example.com", "*.lab.example.com")
	s, err := h.Import(ctx, cert, key, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.Imported == nil || s.Imported.ImportedBy != "person:admin" || s.Imported.SecretName != resource.CertificateImportedKeyPair ||
		string(m.pairs[resource.CertificateImportedKeyPair][0]) != string(cert) {
		t.Fatalf("imported %+v", s.Imported)
	}
	if s, _, err = h.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com",
		CertificateSource: resource.CertificateImported}}); err != nil {
		t.Fatal(err)
	}
	// While it's served, one that doesn't cover the domain is refused
	// before the key pair is touched.
	other, otherKey := selfSigned(t, 90, "lab.example.com")
	if _, err := h.Import(ctx, other, otherKey, nil); !errors.Is(err, resource.ErrValidation) {
		t.Fatalf("a non-covering upload = %v", err)
	}
	if string(m.pairs[resource.CertificateImportedKeyPair][0]) != string(cert) {
		t.Fatal("the served key pair was replaced")
	}
	expired, expiredKey := selfSigned(t, 3, "lab.example.com", "*.lab.example.com")
	if _, err := h.Import(ctx, expired, expiredKey, nil); !errors.Is(err, resource.ErrValidation) {
		t.Fatalf("a certificate ending in 3 days = %v", err)
	}
	if _, err := h.Import(ctx, cert, otherKey, nil); !errors.Is(err, resource.ErrValidation) {
		t.Fatalf("a key that doesn't match = %v", err)
	}

	approved := store.WithApproval(ctx, store.ApprovalIntent{Approval: resource.Approval{
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete,
			Target: resource.Scope{Kind: resource.KindImportedCertificate, ID: s.Imported.SHA256}}},
		Status: resource.ApprovalStatus{Phase: resource.ApprovalApproved, Decision: &resource.ApprovalDecision{ByPolicy: true}},
	}})
	if _, err := h.RemoveImported(approved); !errors.Is(err, store.ErrInUse) {
		t.Fatalf("remove in use = %v", err)
	}
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}}); err != nil {
		t.Fatal(err)
	}
	// A key pair that won't go is logged: the record is what counts.
	m.err = errors.New("the cluster is away")
	if s, err = h.RemoveImported(approved); err != nil || s.Imported != nil {
		t.Fatalf("remove = %+v, %v", s, err)
	}
	if len(m.removed) != 1 || m.removed[0] != resource.CertificateImportedKeyPair {
		t.Fatalf("removed %v", m.removed)
	}
}

func TestHTTPSSettings_Staged(t *testing.T) {
	ctx := context.Background()
	h, m, _ := newSettings(t)
	if wrote, err := h.WriteStaged(ctx); wrote || err != nil {
		t.Fatalf("nothing staged: %v, %v", wrote, err)
	}

	// A failed write stays staged; the next pass writes it.
	cert, key := selfSigned(t, 90, "lab.example.com", "*.lab.example.com")
	h.Stage(reconcile.StagedMaterial{DNSCredentials: map[string][]byte{"apiToken": []byte("wizard")}, CertPEM: cert, KeyPEM: key})
	m.err = errors.New("the cluster is away")
	if _, err := h.WriteStaged(ctx); !errors.Is(err, m.err) {
		t.Fatalf("a failed write = %v", err)
	}
	m.err = nil
	if wrote, err := h.WriteStaged(ctx); !wrote || err != nil {
		t.Fatalf("the next pass = %v, %v", wrote, err)
	}
	if string(m.creds[resource.CertificateDNSCredentials]["apiToken"]) != "wizard" || string(m.pairs[resource.CertificateImportedKeyPair][1]) != string(key) {
		t.Fatalf("written %v %v", m.creds, m.pairs)
	}
	if _, ok := h.TakeStaged(); ok {
		t.Fatal("still staged after it was written")
	}

	// A change's newer token isn't overwritten with the wizard's.
	m.creds = map[string]map[string][]byte{}
	h.Stage(reconcile.StagedMaterial{DNSCredentials: map[string][]byte{"apiToken": []byte("wizard")}})
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("newer")}}); err != nil {
		t.Fatal(err)
	}
	if wrote, err := h.WriteStaged(ctx); wrote || err != nil {
		t.Fatalf("after a newer change = %v, %v", wrote, err)
	}
	if got := string(m.creds[resource.CertificateDNSCredentials]["apiToken"]); got != "newer" {
		t.Fatalf("the token is %q, want the change's", got)
	}
}

// A change that keeps the DNS provider and its settings replaces only the
// credentials it sends; a change of the settings needs every credential
// again, so the stored ones never go to a server a setting newly names
// (T022's review).
func TestHTTPSSettings_StoredCredentials(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:admin")
	h, m, _ := newSettings(t)
	route53 := func(region string) resource.HTTPSSpec {
		s := cloudflare("lab.example.com")
		s.ACME.DNS = resource.ACMEDNS{Provider: "route53", Settings: map[string]string{"region": region}}
		return s
	}
	creds := func() map[string]string {
		out := map[string]string{}
		for k, v := range m.creds[resource.CertificateDNSCredentials] {
			out[k] = string(v)
		}
		return out
	}
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: route53("us-east-1"),
		Credentials: map[string][]byte{"accessKeyID": []byte("AKIA1"), "secretAccessKey": []byte("s1")}}); err != nil {
		t.Fatal(err)
	}
	// One rotated, the other sent back as stored: both are there after.
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: route53("us-east-1"),
		Credentials: map[string][]byte{"accessKeyID": []byte(resource.SecretSet), "secretAccessKey": []byte("s2")}}); err != nil {
		t.Fatal(err)
	}
	if got := creds(); !reflect.DeepEqual(got, map[string]string{"accessKeyID": "AKIA1", "secretAccessKey": "s2"}) {
		t.Fatalf("after rotating one: %v", got)
	}
	// The settings change: nothing stored is kept.
	for name, c := range map[string]map[string][]byte{
		"one sent back as stored": {"accessKeyID": []byte(resource.SecretSet), "secretAccessKey": []byte("s3")},
		"none sent":               nil,
	} {
		if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: route53("eu-west-1"), Credentials: c}); !errors.Is(err, resource.ErrValidation) {
			t.Errorf("settings changed, %s: %v, want a validation error", name, err)
		}
	}
	if got := creds(); got["secretAccessKey"] != "s2" {
		t.Fatalf("a refused change wrote %v", got)
	}
	// With every credential again, the Secret holds those alone.
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: route53("eu-west-1"),
		Credentials: map[string][]byte{"accessKeyID": []byte("AKIA2"), "secretAccessKey": []byte("s4")}}); err != nil {
		t.Fatal(err)
	}
	if got := creds(); !reflect.DeepEqual(got, map[string]string{"accessKeyID": "AKIA2", "secretAccessKey": "s4"}) {
		t.Fatalf("after the settings changed: %v", got)
	}
	// Another provider: its own credentials alone.
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("cf")}}); err != nil {
		t.Fatal(err)
	}
	if got := creds(); !reflect.DeepEqual(got, map[string]string{"apiToken": "cf"}) {
		t.Fatalf("after another provider: %v", got)
	}
}

// A change that keeps "stored" credentials keeps ones that exist: setup's
// staged ones not written yet go with it, and with neither staged nor a
// Secret it needs every credential (T022's contract review).
func TestHTTPSSettings_KeptCredentialsExist(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:admin")
	h, m, _ := newSettings(t)
	spec := cloudflare("lab.example.com")
	spec.ACME.DNS = resource.ACMEDNS{Provider: "route53", Settings: map[string]string{"region": "us-east-1"}}
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: spec,
		Credentials: map[string][]byte{"accessKeyID": []byte("AKIA1"), "secretAccessKey": []byte("s1")}}); err != nil {
		t.Fatal(err)
	}
	one := map[string][]byte{"accessKeyID": []byte(resource.SecretSet), "secretAccessKey": []byte("s2")}

	// Staged by setup, not written yet: they go with the change.
	delete(m.creds, resource.CertificateDNSCredentials)
	h.Stage(reconcile.StagedMaterial{DNSCredentials: map[string][]byte{"accessKeyID": []byte("AKIA0"), "secretAccessKey": []byte("s0")}})
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: spec, Credentials: one}); err != nil {
		t.Fatal(err)
	}
	got := m.creds[resource.CertificateDNSCredentials]
	if string(got["accessKeyID"]) != "AKIA0" || string(got["secretAccessKey"]) != "s2" {
		t.Fatalf("with staged credentials: %q", got)
	}
	if staged, ok := h.TakeStaged(); ok && len(staged.DNSCredentials) > 0 {
		t.Errorf("staged credentials stay after the change wrote them")
	}

	// Neither staged nor in their Secret: one alone is refused.
	delete(m.creds, resource.CertificateDNSCredentials)
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: spec, Credentials: one}); !errors.Is(err, resource.ErrValidation) ||
		!strings.Contains(err.Error(), "give every credential again") {
		t.Fatalf("nothing stored, one sent: %v", err)
	}
	if _, ok := m.creds[resource.CertificateDNSCredentials]; ok {
		t.Fatal("a refused change wrote the Secret")
	}
	// Every credential again is taken.
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: spec,
		Credentials: map[string][]byte{"accessKeyID": []byte("AKIA3"), "secretAccessKey": []byte("s3")}}); err != nil {
		t.Fatal(err)
	}
}

// Setup's staged material that the stored setting doesn't read is dropped
// with the change, so a write that keeps failing can't hold every step
// back (T022's review).
func TestHTTPSSettings_AChangeDropsStagedMaterialItDoesntRead(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:admin")
	h, m, st := newSettings(t)
	cert, key := selfSigned(t, 90, "lab.example.com", "*.lab.example.com")
	// As setup's confirm leaves it: the upload's record stored, its key
	// pair staged.
	rec, err := resource.ParseImportedCertificate(cert, key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	rec.SecretName = resource.CertificateImportedKeyPair
	if _, err := st.SetImportedCertificate(ctx, rec, 0); err != nil {
		t.Fatal(err)
	}
	h.Stage(reconcile.StagedMaterial{DNSCredentials: map[string][]byte{"apiToken": []byte("wizard")}, CertPEM: cert, KeyPEM: key})
	m.err = fmt.Errorf("provider: %w", &reconcile.ForeignMaterialError{Secret: reconcile.SecretRef{Namespace: "ns-x", Name: "serendip-acme-dns"}})
	if _, err := h.WriteStaged(ctx); err == nil {
		t.Fatal("the write should fail")
	}
	m.err = nil
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainOwn, Domain: "lab.example.com",
		CertificateSource: resource.CertificateImported}}); err != nil {
		t.Fatal(err)
	}
	got, ok := h.TakeStaged()
	if !ok || len(got.DNSCredentials) != 0 || len(got.CertPEM) == 0 {
		t.Fatalf("after a change to the uploaded certificate: staged %v (creds %v, cert %d bytes), want the key pair alone", ok, got.DNSCredentials, len(got.CertPEM))
	}
	h.Stage(got)
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}}); err != nil {
		t.Fatal(err)
	}
	if got, ok := h.TakeStaged(); ok {
		t.Fatalf("after HTTPS off: still staged %+v", got)
	}
}

// failingStore fails the writes after the Secret is written.
type failingStore struct{ store.HTTPSStore }

var errDisk = errors.New("disk I/O error")

func (failingStore) PutHTTPS(context.Context, resource.HTTPSSpec, int64, []string) (resource.HTTPSSetting, error) {
	return resource.HTTPSSetting{}, errDisk
}

func (failingStore) SetImportedCertificate(context.Context, resource.ImportedCertificate, int64) (resource.HTTPSSetting, error) {
	return resource.HTTPSSetting{}, errDisk
}

// A store failure after the Secret is written says so (RP-315).
func TestHTTPSSettings_StoreFailsAfterTheSecret(t *testing.T) {
	ctx := context.Background()
	_, m, st := newSettings(t)
	h := reconcile.NewHTTPSSettings(reconcile.HTTPSSettingsOptions{Store: failingStore{st}, Material: m, DNS: fakeDNSProviders{}})
	_, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: cloudflare("lab.example.com"), Credentials: map[string][]byte{"apiToken": []byte("t")}})
	if !errors.Is(err, errDisk) || !strings.Contains(err.Error(), "credentials are written") {
		t.Errorf("put = %v", err)
	}
	cert, key := selfSigned(t, 90, "lab.example.com")
	if _, err := h.Import(ctx, cert, key, nil); !errors.Is(err, errDisk) || !strings.Contains(err.Error(), "key pair is written") {
		t.Errorf("import = %v", err)
	}
	// Without credentials, the store's error is as it was.
	if _, _, err := h.Put(ctx, reconcile.HTTPSChange{Spec: resource.HTTPSSpec{DomainSource: resource.DomainLocalhost}}); !errors.Is(err, errDisk) || strings.Contains(err.Error(), "written") {
		t.Errorf("put without credentials = %v", err)
	}
}
