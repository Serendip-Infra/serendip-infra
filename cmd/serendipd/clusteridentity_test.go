package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/providers/kubernetes"
)

// writeTestKubeconfig writes a kubeconfig for srv with a certificate in name.
func writeTestKubeconfig(t *testing.T, path string, srv *httptest.Server, name string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	b := func(kind string, der []byte) string {
		return base64.StdEncoding.EncodeToString(pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}))
	}
	doc := fmt.Sprintf(`{"apiVersion":"v1","kind":"Config","current-context":"c","clusters":[{"name":"c","cluster":{"server":%q,"certificate-authority-data":%q}}],
"contexts":[{"name":"c","context":{"cluster":"c","user":"u"}}],"users":[{"name":"u","user":{"client-certificate-data":%q,"client-key-data":%q}}]}`,
		srv.URL, b("CERTIFICATE", srv.Certificate().Raw), b("CERTIFICATE", der), b("PRIVATE KEY", keyDER))
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClusterIdentityWithoutAnAnswer(t *testing.T) {
	old := clusterRetry
	clusterRetry = 10 * time.Millisecond
	defer func() { clusterRetry = old }()
	for _, tc := range []struct {
		name string
		// have is whose certificate serendipd's kubeconfig holds, "" for none.
		have   string
		answer int // 0: the cluster is down
		want   string
	}{
		{name: "a good identity is kept while the cluster is down", have: kubernetes.ClusterUser},
		{name: "or answers that it can't", have: kubernetes.ClusterUser, answer: http.StatusServiceUnavailable},
		{name: "none yet", want: "after 300ms"},
		{name: "the administrator's copy isn't good enough", have: "admin", want: "after 300ms"},
		{name: "a cluster that refuses isn't one that's down", have: kubernetes.ClusterUser, answer: http.StatusForbidden, want: "403"},
		{name: "an answer that won't change", have: kubernetes.ClusterUser, answer: http.StatusUnprocessableEntity, want: "422"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.answer) }))
			defer srv.Close()
			dir := t.TempDir()
			admin, path := filepath.Join(dir, "admin"), filepath.Join(dir, "own")
			writeTestKubeconfig(t, admin, srv, "admin")
			if tc.have != "" {
				writeTestKubeconfig(t, path, srv, tc.have)
			}
			before, _ := os.ReadFile(path)
			if tc.answer == 0 {
				srv.Close()
			}
			var out, errOut bytes.Buffer
			err := runClusterIdentity(t.Context(), []string{"ensure", "--admin-kubeconfig", admin, "--kubeconfig", path, "--wait", "300ms"}, &out, &errOut)
			if tc.want == "" && (err != nil || !strings.Contains(errOut.String(), "stays as it is")) {
				t.Errorf("err = %v, said %q", err, errOut.String())
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Errorf("err = %v, want one with %q", err, tc.want)
			}
			if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
				t.Error("the file changed")
			}
		})
	}
}

func TestClusterIdentityArguments(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	admin := filepath.Join(t.TempDir(), "admin")
	writeTestKubeconfig(t, admin, srv, "admin")
	for _, args := range [][]string{
		{}, {"show"}, {"ensure"}, {"ensure", "--kubeconfig", "x"},
		{"ensure", "--admin-kubeconfig", admin, "--kubeconfig", admin},
		{"ensure", "--admin-kubeconfig", admin, "--kubeconfig", admin + "2", "--lifetime", "1m"},
		{"ensure", "--admin-kubeconfig", admin, "--kubeconfig", admin + "2", "--owner", "no-such-user-here"},
		{"ensure", "--admin-kubeconfig", admin + "-missing", "--kubeconfig", admin + "2"},
	} {
		var out bytes.Buffer
		if err := runClusterIdentity(t.Context(), args, &out, &out); err == nil {
			t.Errorf("%v: no error", args)
		}
	}
}

func TestNoteForeignKubeconfig(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	path := filepath.Join(t.TempDir(), "kubeconfig")
	for name, noted := range map[string]bool{"admin": true, kubernetes.ClusterUser: false} {
		writeTestKubeconfig(t, path, srv, name)
		var out bytes.Buffer
		noteForeignKubeconfig(&out, path)
		if got := strings.Contains(out.String(), "cluster-identity ensure"); got != noted {
			t.Errorf("%s: said %q", name, out.String())
		}
	}
	var out bytes.Buffer
	if noteForeignKubeconfig(&out, path+"-missing"); out.Len() != 0 {
		t.Errorf("a missing one: said %q", out.String())
	}
}
