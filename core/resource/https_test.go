package resource

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func acme() *ACMESettings {
	return &ACMESettings{
		Directory: "https://acme-staging.ca.example/directory",
		Email:     "ops@example.com",
		DNS:       ACMEDNS{Provider: "tokenDNS", CredentialsSecret: "serendip-acme-dns", Settings: map[string]string{"zone": "example.com"}},
	}
}

func TestHTTPSSpec_Validate(t *testing.T) {
	withACME := func(f func(*ACMESettings)) *ACMESettings {
		a := acme()
		f(a)
		return a
	}
	tests := []struct {
		name string
		spec HTTPSSpec
		want string // "" is valid
	}{
		{"localhost", HTTPSSpec{DomainSource: DomainLocalhost}, ""},
		{"localhost with a domain", HTTPSSpec{DomainSource: DomainLocalhost, Domain: "lab.example.com"}, "localhost takes no domain"},
		{"localhost with a source", HTTPSSpec{DomainSource: DomainLocalhost, CertificateSource: CertificateInternalCA}, "localhost takes no certificate source"},
		{"unknown domain source", HTTPSSpec{DomainSource: "dhcp"}, "domainSource"},
		{"empty domain source", HTTPSSpec{}, "domainSource"},
		{"address name, internal CA", HTTPSSpec{DomainSource: DomainAddressName, Domain: "100-80-135-53.names.example", CertificateSource: CertificateInternalCA}, ""},
		{"address name, ACME", HTTPSSpec{DomainSource: DomainAddressName, Domain: "100-80-135-53.names.example", CertificateSource: CertificateACME, ACME: acme()}, "address name takes internalCA only"},
		{"address name, imported", HTTPSSpec{DomainSource: DomainAddressName, Domain: "100-80-135-53.names.example", CertificateSource: CertificateImported}, "address name takes internalCA only"},
		{"address name, no address", HTTPSSpec{DomainSource: DomainAddressName, Domain: "lab.names.example", CertificateSource: CertificateInternalCA}, "starts with the address"},
		{"address name, bad address", HTTPSSpec{DomainSource: DomainAddressName, Domain: "300-1-1-1.names.example", CertificateSource: CertificateInternalCA}, "starts with the address"},
		{"own domain, internal CA", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.net", CertificateSource: CertificateInternalCA}, ""},
		{"own domain, ACME", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.net", CertificateSource: CertificateACME, ACME: acme()}, ""},
		{"own domain, imported", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.net", CertificateSource: CertificateImported}, ""},
		{"own domain, no source", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.net"}, "certificateSource"},
		{"own domain, no domain", HTTPSSpec{DomainSource: DomainOwn, CertificateSource: CertificateInternalCA}, "domain: required"},
		{"ACME without settings", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME}, "needs its settings"},
		{"settings without ACME", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateInternalCA, ACME: acme()}, "only the acme source"},
		{"ACME, no email", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.Email = "" })}, ""},
		{"ACME, no directory", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.Directory = "" })}, "directory URL is required"},
		{"ACME, http directory", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.Directory = "http://ca.example/dir" })}, "must be an https URL"},
		{"ACME, directory with a user", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.Directory = "https://u:p@ca.example/dir" })}, "must be an https URL"},
		{"ACME, bad email", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.Email = "Ops <ops@example.com>" })}, "isn't an email address"},
		{"ACME, no DNS provider", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.DNS.Provider = "" })}, "acme.dns.provider"},
		{"ACME, bad secret name", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.DNS.CredentialsSecret = "Bad_Name" })}, "credentialsSecret"},
		{"ACME, bad setting name", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.DNS.Settings = map[string]string{"zone-id": "x"} })}, "setting's name"},
		{"ACME, setting on two lines", HTTPSSpec{DomainSource: DomainOwn, Domain: "lab.example.com", CertificateSource: CertificateACME, ACME: withACME(func(a *ACMESettings) { a.DNS.Settings = map[string]string{"zone": "a\nb"} })}, "on one line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.spec.Validate()
			if tt.want == "" {
				if err != nil {
					t.Fatalf("Validate() = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Validate() = %v, want a validation error with %q", err, tt.want)
			}
		})
	}
}

func TestValidateDomain(t *testing.T) {
	tests := []struct {
		domain string
		want   string
	}{
		{"lab.example.net", ""},
		{"t034.test", ""},
		{"xn--bcher-kva.example", ""},
		{"a.b", ""},
		{strings.Repeat("a", 63) + ".com", ""},
		{"", "required"},
		{"lab", "at least two labels"},
		{"Lab.example.com", "lower-case"},
		{"lab.example.com.", "isn't a DNS label"},
		{"*.example.com", "isn't a DNS label"},
		{"-lab.example.com", "isn't a DNS label"},
		{"lab-.example.com", "isn't a DNS label"},
		{"lab..example.com", "isn't a DNS label"},
		{"lab_x.example.com", "isn't a DNS label"},
		{strings.Repeat("a", 64) + ".com", "isn't a DNS label"},
		{strings.Repeat("a.", 95) + "com", "longer than"},
		{"192.168.1.22", "is an address"},
		{"node.localhost", "doesn't resolve"},
		{"printer.local", "doesn't resolve"},
		{"x.invalid", "doesn't resolve"},
	}
	for _, tt := range tests {
		t.Run(tt.domain, func(t *testing.T) {
			err := ValidateDomain(tt.domain)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("ValidateDomain(%q) = %v, want nil", tt.domain, err)
				}
				return
			}
			if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ValidateDomain(%q) = %v, want %q", tt.domain, err, tt.want)
			}
		})
	}
	if got := NormalizeDomain("  Lab.Example.COM. "); got != "lab.example.com" {
		t.Errorf("NormalizeDomain = %q", got)
	}
	// D leaves room for an app's 63-character label under it.
	longest := strings.Repeat("a", 61) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63)
	if len(longest) != MaxDomainLength || ValidateDomain(longest) != nil {
		t.Fatalf("a %d-character domain should pass", len(longest))
	}
	if app := strings.Repeat("e", 63) + "." + longest; len(app) > 253 {
		t.Errorf("an app's name under the longest D is %d characters, over DNS's 253", len(app))
	}
}

func TestAddressName(t *testing.T) {
	tests := []struct {
		addr, suffix, want, wantErr string
	}{
		{"100.80.135.53", "names.example", "100-80-135-53.names.example", ""},
		{"192.168.1.22", "Names.Example.", "192-168-1-22.names.example", ""},
		{"10.0.0.1", "", "", "zone is required"},
		{"10.0.0.1", "example", "10-0-0-1.example", ""},
		{"fd00::1", "names.example", "", "IPv4 only"},
	}
	for _, tt := range tests {
		got, err := AddressName(netip.MustParseAddr(tt.addr), tt.suffix)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("AddressName(%s, %q) = %q, %v, want %q", tt.addr, tt.suffix, got, err, tt.wantErr)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("AddressName(%s, %q) = %q, %v, want %q", tt.addr, tt.suffix, got, err, tt.want)
			continue
		}
		if back, ok := AddressInName(got); !ok || back.String() != tt.addr {
			t.Errorf("AddressInName(%q) = %v, %v, want %s", got, back, ok, tt.addr)
		}
	}
	for _, d := range []string{"lab.example.com", "1-2-3.example.com", "01-2-3-4.example.com", "1-2-3-4", "1-2-3-4.", "1.2.3.4.example.com"} {
		if a, ok := AddressInName(d); ok {
			t.Errorf("AddressInName(%q) = %v, want none", d, a)
		}
	}
}

func TestImportedCertificate_Covers(t *testing.T) {
	c := ImportedCertificate{Names: []string{"lab.example.com", "*.lab.example.com"}}
	if err := c.Covers("lab.example.com"); err != nil {
		t.Errorf("Covers = %v, want nil", err)
	}
	upper := ImportedCertificate{Names: []string{"LAB.example.com", "*.Lab.Example.com"}}
	if err := upper.Covers("lab.example.com"); err != nil {
		t.Errorf("Covers ignoring case = %v, want nil", err)
	}
	tests := []struct {
		names []string
		want  string
	}{
		{[]string{"*.lab.example.com"}, "doesn't name lab.example.com"},
		{[]string{"lab.example.com"}, "doesn't name *.lab.example.com"},
		{[]string{"identity.lab.example.com", "lab.example.com"}, "doesn't name *.lab.example.com"},
		{[]string{"*.example.com"}, "doesn't name lab.example.com or *.lab.example.com"},
	}
	for _, tt := range tests {
		err := ImportedCertificate{Names: tt.names}.Covers("lab.example.com")
		if !errors.Is(err, ErrValidation) || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("Covers(%v) = %v, want %q", tt.names, err, tt.want)
		}
	}
}

type testCert struct {
	certPEM, keyPEM []byte
	cert            *x509.Certificate
	key             *ecdsa.PrivateKey
}

func newTestCert(t *testing.T, tmpl x509.Certificate, parent *testCert) testCert {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl.SerialNumber = big.NewInt(time.Now().UnixNano())
	if tmpl.Subject.CommonName == "" {
		tmpl.Subject = pkix.Name{CommonName: "test"}
	}
	signer, signerCert := key, &tmpl
	if parent != nil {
		signer, signerCert = parent.key, parent.cert
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, signerCert, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return testCert{
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		cert:    cert, key: key,
	}
}

func TestParseImportedCertificate(t *testing.T) {
	now := time.Now().UTC()
	names := []string{"lab.example.com", "*.lab.example.com"}
	server := func(f func(*x509.Certificate)) x509.Certificate {
		c := x509.Certificate{
			DNSNames: names, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(90 * 24 * time.Hour),
			KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		if f != nil {
			f(&c)
		}
		return c
	}
	ca := newTestCert(t, x509.Certificate{
		Subject: pkix.Name{CommonName: "Test CA"}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(365 * 24 * time.Hour),
	}, nil)
	good := newTestCert(t, server(nil), &ca)
	other := newTestCert(t, server(nil), &ca)

	t.Run("a leaf and its CA", func(t *testing.T) {
		got, err := ParseImportedCertificate(append(append([]byte{}, good.certPEM...), ca.certPEM...), good.keyPEM, now)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.SHA256) != 64 || strings.Join(got.Names, ",") != strings.Join(names, ",") ||
			!got.NotAfter.Equal(good.cert.NotAfter) || !strings.Contains(got.Issuer, "Test CA") {
			t.Fatalf("got %+v", got)
		}
		if err := got.Covers("lab.example.com"); err != nil {
			t.Errorf("Covers = %v", err)
		}
		got.SecretName, got.ImportedAt = "serendip-imported", now
		if err := got.Validate(); err != nil {
			t.Errorf("Validate = %v", err)
		}
	})

	noNames := newTestCert(t, server(func(c *x509.Certificate) { c.DNSNames = nil }), &ca)
	signOnly := newTestCert(t, server(func(c *x509.Certificate) { c.KeyUsage = x509.KeyUsageCertSign }), &ca)
	clientOnly := newTestCert(t, server(func(c *x509.Certificate) { c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} }), &ca)
	tests := []struct {
		name         string
		certPEM, key []byte
		at           time.Time
		want         string
	}{
		{"the wrong key", good.certPEM, other.keyPEM, now, "don't load as a pair"},
		{"no PEM", []byte("not a certificate"), good.keyPEM, now, "don't load as a pair"},
		{"the CA first", append(append([]byte{}, ca.certPEM...), good.certPEM...), ca.keyPEM, now, "is a CA's"},
		{"no DNS names", noNames.certPEM, noNames.keyPEM, now, "names no DNS names"},
		{"client only", clientOnly.certPEM, clientOnly.keyPEM, now, "isn't for servers"},
		{"no usable key usage", signOnly.certPEM, signOnly.keyPEM, now, "neither digitalSignature nor keyEncipherment"},
		{"not yet valid", good.certPEM, good.keyPEM, now.Add(-2 * time.Hour), "isn't valid until"},
		{"six days left", good.certPEM, good.keyPEM, good.cert.NotAfter.Add(-6 * 24 * time.Hour), "at least 7 more days"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseImportedCertificate(tt.certPEM, tt.key, tt.at)
			if !errors.Is(err, ErrValidation) || !errors.Is(err, ErrImportedCertificate) || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ParseImportedCertificate = %v, want %q", err, tt.want)
			}
		})
	}
	// Seven days and a minute left is enough.
	if _, err := ParseImportedCertificate(good.certPEM, good.keyPEM, good.cert.NotAfter.Add(-MinImportedValidity-time.Minute)); err != nil {
		t.Errorf("seven days left = %v, want nil", err)
	}
}
