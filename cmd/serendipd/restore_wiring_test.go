package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
	"github.com/serendip-infra/serendip-infra/providers/identity/thunderid"
	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// The certificates' Secrets step says what it found: a backup from before
// HTTPS has none, one without Secrets keeps the cluster's CA, and a file
// that can't be read stops the step. The writes themselves are the
// provider's tests.
func TestRestoreCertificates(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("called: %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	client, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL, CAData: caPEM})
	if err != nil {
		t.Fatal(err)
	}
	certs := certmanager.NewProvider(client)
	for name, tc := range map[string]struct {
		file    []byte
		err     error
		wantOut string
		wantErr string
	}{
		"before HTTPS": {err: fs.ErrNotExist, wantOut: "made before HTTPS"},
		"none saved":   {file: []byte(`{"format":1,"secrets":[]}`), wantOut: "has no certificates' Secrets"},
		"unreadable":   {err: errors.New("disk"), wantErr: "disk"},
		"broken":       {file: []byte(`{`), wantErr: "can't be read"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			host := func(name string) ([]byte, error) {
				if name != httpsSecretsFile {
					t.Errorf("read %s", name)
				}
				return tc.file, tc.err
			}
			err := restoreCertificates(context.Background(), certs, host, &out)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil || !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("err = %v, out = %q", err, out.String())
			}
		})
	}
}

// The restore writes what the backup holds: serendipd's own credential with
// a password that's nobody's, or from an older backup the administrator's
// password alone. Neither is printed.
func TestRestoreIdentityCredential(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		want  map[string]string // by Secret, what it holds; "?" is anything else
	}{
		"its credential": {map[string]string{identityCredentialFile: "backup-credential"},
			map[string]string{thunderid.CredentialSecretName: "backup-credential", thunderid.AdminSecretName: "?"}},
		"an older backup": {map[string]string{adminPasswordFile: "backup-password"},
			map[string]string{thunderid.AdminSecretName: "backup-password"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := map[string]string{}
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				var o struct{ Data map[string][]byte }
				if err := json.Unmarshal(body, &o); err != nil {
					t.Errorf("%s %s: %v", r.Method, r.URL.Path, err)
				}
				for _, v := range o.Data {
					got[path.Base(r.URL.Path)] = string(v)
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write(body)
			}))
			defer srv.Close()
			client, err := kubernetes.NewClient(kubernetes.Config{Host: srv.URL,
				CAData: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})})
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			host := func(name string) ([]byte, error) {
				if v, ok := tc.files[name]; ok {
					return []byte(v), nil
				}
				return nil, fs.ErrNotExist
			}
			if err := restoreIdentityCredential(context.Background(), client, host, &out); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Errorf("wrote %d Secrets, want %d", len(got), len(tc.want))
			}
			for secret, want := range tc.want {
				if v := got[secret]; v == "" || want != "?" && v != want || want == "?" && strings.HasPrefix(v, "backup-") {
					t.Errorf("%s isn't as wanted", secret)
				}
			}
			if strings.Contains(out.String(), "backup-credential") || strings.Contains(out.String(), "backup-password") {
				t.Error("the output holds a secret")
			}
		})
	}
	disk := errors.New("disk")
	if err := restoreIdentityCredential(context.Background(), nil, func(string) ([]byte, error) { return nil, disk }, io.Discard); !errors.Is(err, disk) {
		t.Errorf("err = %v", err)
	}
}
