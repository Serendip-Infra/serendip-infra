package restic

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/notify"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

const (
	testAccess = "AKTESTACCESSKEY"
	testSecret = "test-secret-key-value"
)

// fakeS3 keeps objects in memory. refuse answers a request itself when it
// returns a status.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string]string
	refuse  func(r *http.Request) (status int, code string)
	corrupt bool
	calls   []string
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.Method)
	if f.refuse != nil {
		if status, code := f.refuse(r); status != 0 {
			w.WriteHeader(status)
			// A real store repeats the access key in its answer.
			fmt.Fprintf(w, "<Error><Code>%s</Code><Message>bad %s</Message><AWSAccessKeyId>%s</AWSAccessKeyId></Error>", code, testAccess, testAccess)
			return
		}
	}
	switch {
	case r.Method == http.MethodPut:
		b, _ := io.ReadAll(r.Body)
		f.objects[r.URL.Path] = string(b)
	case r.Method == http.MethodDelete:
		delete(f.objects, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	case r.URL.Query().Get("list-type") == "2":
		io.WriteString(w, "<ListBucketResult/>")
	default:
		if f.corrupt {
			io.WriteString(w, "other")
			return
		}
		io.WriteString(w, f.objects[r.URL.Path])
	}
}

func plain(roots *x509.CertPool) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig.RootCAs = roots
	return t
}

func testProvider() *Provider {
	return &Provider{transport: plain, located: func() bool { return true }, now: time.Now}
}

func access(endpoint string) reconcile.BackupAccess {
	return reconcile.BackupAccess{VaultID: "v1", Endpoint: endpoint, Bucket: "backups", Prefix: "home", AccessKey: testAccess, SecretKey: testSecret}
}

func wantReason(t *testing.T, err error, reason string) {
	t.Helper()
	ve, ok := errors.AsType[*reconcile.VaultError](err)
	if !ok || ve.Reason != reason {
		t.Fatalf("error = %v, want %s", err, reason)
	}
	if strings.Contains(ve.Message, testAccess) || strings.Contains(ve.Message, testSecret) {
		t.Errorf("the message names a credential: %s", ve.Message)
	}
}

func TestCheckVault(t *testing.T) {
	f := &fakeS3{objects: map[string]string{}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	if err := testProvider().CheckVault(t.Context(), access(srv.URL)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, " "); got != "PUT GET GET DELETE" || len(f.objects) != 0 {
		t.Errorf("calls = %s, left %v", got, f.objects)
	}
}

func TestCheckVaultRefusals(t *testing.T) {
	on := func(method string, status int, code string) func(*http.Request) (int, string) {
		return func(r *http.Request) (int, string) {
			if method == "LIST" && r.URL.Query().Has("list-type") || method == r.Method && !r.URL.Query().Has("list-type") {
				return status, code
			}
			return 0, ""
		}
	}
	for _, tt := range []struct {
		name    string
		refuse  func(*http.Request) (int, string)
		corrupt bool
		reason  string
	}{
		{"wrong key", on("PUT", 403, "SignatureDoesNotMatch"), false, reconcile.ReasonBadCredentials},
		{"unknown key", on("PUT", 403, "InvalidAccessKeyId"), false, reconcile.ReasonBadCredentials},
		{"a store that only says denied", on("PUT", 403, "AccessDenied"), false, reconcile.ReasonBadCredentials},
		{"a code that repeats the key", on("PUT", 403, testAccess), false, reconcile.ReasonBadCredentials},
		{"missing bucket", on("PUT", 404, "NoSuchBucket"), false, reconcile.ReasonNoSuchBucket},
		{"wrong region", on("PUT", 400, "AuthorizationHeaderMalformed"), false, reconcile.ReasonWrongRegion},
		{"moved", on("PUT", 301, "PermanentRedirect"), false, reconcile.ReasonWrongRegion},
		{"clock", on("PUT", 403, "RequestTimeTooSkewed"), false, reconcile.ReasonClockSkew},
		{"overloaded", on("PUT", 503, "SlowDown"), false, reconcile.ReasonUnreachable},
		{"not S3", on("PUT", 405, "<html>"), false, reconcile.ReasonUnexpectedAnswer},
		{"may not read", on("GET", 403, "AccessDenied"), false, reconcile.ReasonMissingPermission},
		{"may not list", on("LIST", 403, "AccessDenied"), false, reconcile.ReasonMissingPermission},
		{"may not delete", on("DELETE", 403, "AccessDenied"), false, reconcile.ReasonMissingPermission},
		{"comes back different", nil, true, reconcile.ReasonUnexpectedAnswer},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeS3{objects: map[string]string{}, refuse: tt.refuse, corrupt: tt.corrupt}
			srv := httptest.NewServer(f)
			defer srv.Close()
			wantReason(t, testProvider().CheckVault(t.Context(), access(srv.URL)), tt.reason)
			if tt.name != "may not delete" && len(f.objects) != 0 {
				t.Errorf("left %v", f.objects)
			}
		})
	}
}

func TestCheckVaultConnections(t *testing.T) {
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	wantReason(t, testProvider().CheckVault(t.Context(), access(gone.URL)), reconcile.ReasonUnreachable)

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	defer slow.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	wantReason(t, testProvider().CheckVault(ctx, access(slow.URL)), reconcile.ReasonUnreachable)

	f := &fakeS3{objects: map[string]string{}}
	tls := httptest.NewTLSServer(f)
	defer tls.Close()
	a := access(tls.URL)
	wantReason(t, testProvider().CheckVault(t.Context(), a), reconcile.ReasonBadCertificate)
	a.CACertificate = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tls.Certificate().Raw}))
	if err := testProvider().CheckVault(t.Context(), a); err != nil {
		t.Errorf("with its certificate: %v", err)
	}
	a.Endpoint = strings.Replace(tls.URL, "127.0.0.1", "localhost", 1)
	wantReason(t, testProvider().CheckVault(t.Context(), a), reconcile.ReasonBadCertificate)
	web := httptest.NewServer(f)
	defer web.Close()
	wantReason(t, testProvider().CheckVault(t.Context(), access(strings.Replace(web.URL, "http:", "https:", 1))), reconcile.ReasonUnreachable)
}

// Through the real address check: nothing is sent to the cluster's own
// addresses, and nothing at all before they're known.
func TestCheckVaultAddresses(t *testing.T) {
	client := notify.NewClient(notify.Options{Lookup: func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.42.0.9")}, nil
	}})
	p := NewProvider(client)
	wantReason(t, p.CheckVault(t.Context(), access("http://10.42.0.9:9000")), reconcile.ReasonLocationUnknown)
	client.Check.SetClusterRanges([]netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")})
	wantReason(t, p.CheckVault(t.Context(), access("http://10.42.0.9:9000")), reconcile.ReasonOnThisCluster)
	wantReason(t, p.CheckVault(t.Context(), access("http://minio.example:9000")), reconcile.ReasonOnThisCluster)
	wantReason(t, p.CheckVault(t.Context(), access("http://127.0.0.1:9000")), reconcile.ReasonAddressRefused)
	wantReason(t, p.CheckVault(t.Context(), access("http://169.254.169.254")), reconcile.ReasonAddressRefused)
}

// AWS's own example ("GET Bucket Lifecycle", Signature Version 4 for S3).
func TestSignMatchesAWSExample(t *testing.T) {
	req, err := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/?lifecycle=", nil)
	if err != nil {
		t.Fatal(err)
	}
	sign(req, nil, reconcile.BackupAccess{AccessKey: "AKIAIOSFODNN7EXAMPLE", SecretKey: "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"},
		time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	const want = "Signature=fea454ca298b7da1c68078a5d1bdbfbbe0d65c699e0f91ac7a200a0136783543"
	if got := req.Header.Get("Authorization"); !strings.HasSuffix(got, want) {
		t.Errorf("Authorization = %s, want %s", got, want)
	}
}
