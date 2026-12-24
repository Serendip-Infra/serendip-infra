package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// SERENDIP_ACME_CA_FILE is test only: unset is a public CA; a file must
// hold a PEM certificate, or startup fails.
func TestNewCertificatesACMECAFile(t *testing.T) {
	dir := t.TempDir()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "pebble test root"},
		NotBefore: time.Now(), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(dir, "ca.pem")
	os.WriteFile(good, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600)
	bad := filepath.Join(dir, "bad.pem")
	os.WriteFile(bad, []byte("not a certificate"), 0o600)

	tests := []struct {
		name, file, wantErr string
	}{
		{name: "unset", file: ""},
		{name: "a PEM root", file: good},
		{name: "missing", file: filepath.Join(dir, "none.pem"), wantErr: "SERENDIP_ACME_CA_FILE"},
		{name: "no certificate", file: bad, wantErr: "no PEM certificate"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := newCertificates(tt.file, nil)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("newCertificates() = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || p == nil {
				t.Fatalf("newCertificates() = %v, %v", p, err)
			}
		})
	}
}
