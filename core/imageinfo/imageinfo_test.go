package imageinfo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/notify"
)

func TestParse(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	for in, want := range map[string]reference{
		"nginx":                          {defaultHost, "library/nginx", "latest"},
		" nginx:1.27 ":                   {defaultHost, "library/nginx", "1.27"},
		"docker.io/grafana/grafana:11.0": {defaultHost, "grafana/grafana", "11.0"},
		"ghcr.io/org/app:v1@" + digest:   {"ghcr.io", "org/app", digest},
		"reg.test:5000/a/b/c":            {"reg.test:5000", "a/b/c", "latest"},
	} {
		if got, err := parse(in); err != nil || got != want {
			t.Errorf("%q: %+v %v, want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "Nginx", "nginx:", "a b", "nginx@sha256:short", "https://ghcr.io/a", "ghcr.io/a/../../x", "a/b?x=1", "user@host.test/a", "reg.test:1:2/a", "ghcr.io/"} {
		if got, err := parse(in); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q: %+v %v, want ErrInvalid", in, got, err)
		}
	}
}

func digestOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// registry is one that hands out anonymous tokens, with an image for two platforms.
func registry(t *testing.T, config string) (*Reader, string, *int) {
	t.Helper()
	calls := 0
	manifest := fmt.Sprintf(`{"config":{"digest":%q}}`, digestOf(config))
	index := fmt.Sprintf(`{"manifests":[{"digest":%q,"platform":{"os":"unknown","architecture":"unknown"}},{"digest":%q,"platform":{"os":"linux","architecture":"amd64"}}]}`, digestOf("x"), digestOf(manifest))
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if strings.HasPrefix(r.URL.Path, "/v2/") && r.Header.Get("Authorization") != "Bearer nobody" {
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="https://%s/token",service="reg"`, r.Host))
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("scope") == "repository:org/private:pull" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		fmt.Fprint(w, `{"token":"nobody"}`)
	})
	mux.HandleFunc("/v2/org/app/manifests/v1", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, index) })
	mux.HandleFunc("/v2/org/app/manifests/"+digestOf(manifest), func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, manifest) })
	mux.HandleFunc("/v2/org/app/blobs/"+digestOf(config), func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, config) })
	mux.HandleFunc("/v2/org/forged/manifests/v1", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, manifest) })
	mux.HandleFunc("/v2/org/forged/blobs/"+digestOf(config), func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"config":{}}`) })
	mux.HandleFunc("/v2/org/plain/manifests/v1", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://"+strings.TrimPrefix(srv.URL, "https://")+"/x")
		w.WriteHeader(http.StatusFound)
	})
	return newReader(srv.Client().Transport), strings.TrimPrefix(srv.URL, "https://"), &calls
}

func TestPorts(t *testing.T) {
	ctx := context.Background()
	r, host, calls := registry(t, `{"config":{"ExposedPorts":{"8443/tcp":{},"80/tcp":{},"53/udp":{},"x/tcp":{}}}}`)
	for range 2 {
		if got, err := r.Ports(ctx, host+"/org/app:v1"); err != nil || !slices.Equal(got, []int32{80, 8443}) {
			t.Fatalf("ports %v, %v", got, err)
		}
	}
	if *calls != 5 { // refused once, the token, the index, the manifest, the configuration; then remembered
		t.Errorf("%d requests, want 5", *calls)
	}
	r.now = func() time.Time { return time.Now().Add(cacheFor) }
	if _, err := r.Ports(ctx, host+"/org/app:v1"); err != nil || *calls != 10 {
		t.Errorf("after a while: %v, %d requests, want 10", err, *calls)
	}
	for image, want := range map[string]error{"org/app:v2": ErrNotFound, "org/private:v1": ErrUnreadable, "org/forged:v1": ErrUnreadable, "org/plain:v1": ErrUnreadable} {
		if _, err := r.Ports(ctx, host+"/"+image); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", image, err, want)
		}
	}
	r, host, _ = registry(t, `{"config":{}}`)
	if got, err := r.Ports(ctx, host+"/org/app:v1"); err != nil || got == nil || len(got) != 0 {
		t.Errorf("an image that doesn't say: %v, %v", got, err)
	}
}

// The machine, private networks and the cluster's own addresses, public
// ones too, are never connected to; nothing is until those are known.
func TestPorts_RefusesPrivateAddresses(t *testing.T) {
	reached := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer srv.Close()
	check := &notify.Checker{}
	if _, err := New(check).Ports(context.Background(), "8.8.4.4:9/a:v1"); err == nil || !strings.Contains(err.Error(), "aren't known yet") {
		t.Errorf("before the cluster's addresses are known: %v", err)
	}
	check.SetClusterRanges([]netip.Prefix{netip.MustParsePrefix("8.8.8.8/32")})
	if _, err := New(check).Ports(context.Background(), "8.8.8.8:9/a:v1"); !errors.Is(err, notify.ErrClusterAddress) {
		t.Errorf("a machine's public address: %v", err)
	}
	for _, host := range []string{strings.TrimPrefix(srv.URL, "https://"), "localhost:" + srv.URL[strings.LastIndexByte(srv.URL, ':')+1:], "10.0.0.1:5000", "169.254.169.254:80"} {
		start := time.Now()
		if _, err := New(check).Ports(context.Background(), host+"/a:v1"); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", host, err)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s: refused only after %v", host, took)
		}
	}
	if reached {
		t.Error("a loopback server was reached")
	}
}
