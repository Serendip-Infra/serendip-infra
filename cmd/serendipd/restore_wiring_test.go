package main

import (
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/providers/certificates/certmanager"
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
