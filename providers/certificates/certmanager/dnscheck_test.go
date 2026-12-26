package certmanager

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const goodToken = "cf-token-good"

// fakeCloudflare answers as Cloudflare's API does (success in the body,
// errors as code and message; T007's research): goodToken sees the zone
// example.com; readOnlyZone sees it but not its records.
type fakeCloudflare struct {
	mu      sync.Mutex
	queries []string
	tokens  []string
	// noRecords makes the DNS records list refuse goodToken.
	noRecords bool
}

func (f *fakeCloudflare) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, r.URL.Path+"?"+r.URL.RawQuery)
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.tokens = append(f.tokens, token)
	w.Header().Set("Content-Type", "application/json")
	answer := func(status int, v map[string]any) {
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	refuse := func(status, code int, msg string) {
		answer(status, map[string]any{"success": false, "errors": []any{map[string]any{"code": code, "message": msg}}, "messages": []any{}, "result": nil})
	}
	if token != goodToken {
		refuse(http.StatusBadRequest, 6003, "Invalid request headers")
		return
	}
	switch {
	case r.URL.Path == "/zones":
		result := []any{}
		if r.URL.Query().Get("name") == "example.com" {
			result = append(result, map[string]any{"id": "zone-1", "name": "example.com", "status": "active"})
		}
		answer(http.StatusOK, map[string]any{"success": true, "errors": []any{}, "result": result})
	case r.URL.Path == "/zones/zone-1/dns_records":
		if f.noRecords {
			refuse(http.StatusForbidden, 10000, "Authentication error")
			return
		}
		answer(http.StatusOK, map[string]any{"success": true, "errors": []any{}, "result": []any{}})
	default:
		refuse(http.StatusNotFound, 7003, "Could not route to "+r.URL.Path)
	}
}

func newCheckProvider(t *testing.T, cf http.Handler) (*Provider, *fakeAPI) {
	t.Helper()
	p, api := newTestProvider(t)
	srv := httptest.NewServer(cf)
	t.Cleanup(srv.Close)
	p.cloudflare, p.dnsHTTP = srv.URL, srv.Client()
	return p, api
}

var cloudflareDNS = resource.ACMEDNS{Provider: "cloudflare", CredentialsSecret: "serendip-acme-dns"}

func TestCheckDNSCredentialsCloudflare(t *testing.T) {
	tests := []struct {
		name      string
		token     string
		domain    string
		noRecords bool
		wantErr   string
	}{
		{name: "good", token: goodToken, domain: "lab.example.com"},
		{name: "the zone itself", token: goodToken, domain: "example.com"},
		{name: "a token Cloudflare refuses", token: "cf-token-revoked", domain: "lab.example.com", wantErr: "6003 Invalid request headers"},
		{name: "no zone for the domain", token: goodToken, domain: "lab.other.org", wantErr: "sees no Cloudflare zone that holds lab.other.org"},
		{name: "zone but no DNS records", token: goodToken, domain: "lab.example.com", noRecords: true, wantErr: "can see the zone example.com but not its DNS records"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cf := &fakeCloudflare{noRecords: tt.noRecords}
			p, api := newCheckProvider(t, cf)
			err := p.CheckDNSCredentials(ctx, cloudflareDNS, map[string][]byte{"apiToken": []byte(tt.token + "\n")}, tt.domain)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("CheckDNSCredentials() = %v", err)
				}
			} else {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("CheckDNSCredentials() = %v, want %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), tt.token) {
					t.Errorf("the error quotes the token: %v", err)
				}
			}
			// The longest suffix first, as cert-manager's solver looks.
			if tt.domain == "lab.example.com" && !tt.noRecords && tt.wantErr == "" {
				want := []string{"/zones?name=lab.example.com", "/zones?name=example.com", "/zones/zone-1/dns_records?type=TXT&per_page=5"}
				if !slices.Equal(cf.queries, want) {
					t.Errorf("queries = %v, want %v", cf.queries, want)
				}
			}
			// The check reads, never writes: Cloudflare got GETs only, the cluster nothing.
			if n := api.count(""); n != 0 {
				t.Errorf("the check called the cluster %d times with a token given", n)
			}
		})
	}
}

func TestCheckDNSCredentialsStored(t *testing.T) {
	stored := func(labelled bool, token string) map[string]any {
		labels := map[string]any{}
		if labelled {
			labels[materialLabel] = "true"
		}
		return map[string]any{"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
			"metadata": map[string]any{"name": "serendip-acme-dns", "labels": labels},
			"data":     map[string]any{"apiToken": encode(token)}}
	}
	t.Run("the stored token is checked", func(t *testing.T) {
		cf := &fakeCloudflare{}
		p, api := newCheckProvider(t, cf)
		api.put(secretPath("serendip-acme-dns"), stored(true, goodToken))
		if err := p.CheckDNSCredentials(ctx, cloudflareDNS, nil, "lab.example.com"); err != nil {
			t.Fatal(err)
		}
		if cf.tokens[0] != goodToken {
			t.Errorf("Cloudflare got token %q", cf.tokens[0])
		}
	})
	t.Run("a Secret not stored for certificates isn't read out", func(t *testing.T) {
		cf := &fakeCloudflare{}
		p, api := newCheckProvider(t, cf)
		api.put(secretPath("serendip-acme-dns"), stored(false, goodToken))
		if err := p.CheckDNSCredentials(ctx, cloudflareDNS, nil, "lab.example.com"); err == nil {
			t.Fatal("CheckDNSCredentials() = nil")
		}
		if len(cf.queries) != 0 {
			t.Error("a token from a Secret that isn't material went to Cloudflare")
		}
	})
	t.Run("none given or stored", func(t *testing.T) {
		p, _ := newCheckProvider(t, &fakeCloudflare{})
		if err := p.CheckDNSCredentials(ctx, cloudflareDNS, nil, "lab.example.com"); !errors.Is(err, resource.ErrValidation) {
			t.Fatalf("CheckDNSCredentials() = %v, want a validation error", err)
		}
	})
}

func TestCheckDNSCredentialsOthers(t *testing.T) {
	p, _ := newCheckProvider(t, &fakeCloudflare{})
	rfc := resource.ACMEDNS{Provider: "rfc2136", Settings: map[string]string{"nameserver": "192.0.2.53:53"}}
	if err := p.CheckDNSCredentials(ctx, rfc, nil, "lab.example.com"); !errors.Is(err, reconcile.ErrDNSCheckUnsupported) {
		t.Errorf("rfc2136: %v, want ErrDNSCheckUnsupported", err)
	}
	for name, c := range map[string]struct {
		dns   resource.ACMEDNS
		creds map[string][]byte
	}{
		"unknown provider":   {dns: resource.ACMEDNS{Provider: "gandi"}},
		"unknown credential": {dns: cloudflareDNS, creds: map[string][]byte{"apiKey": []byte("k")}},
	} {
		if err := p.CheckDNSCredentials(ctx, c.dns, c.creds, "lab.example.com"); !errors.Is(err, resource.ErrValidation) {
			t.Errorf("%s: %v, want a validation error", name, err)
		}
	}
}

func TestCloudflareAnswers(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		wantErr string
	}{
		{name: "not JSON", handler: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			w.Write([]byte("<html>bad gateway</html>"))
		}, wantErr: "HTTP 502 with no API answer"},
		{name: "failure without errors", handler: func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`{"success":false,"errors":[],"result":null}`))
		}, wantErr: "HTTP 403"},
		{name: "too large", handler: func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"success":true,"result":"` + strings.Repeat("x", maxDNSAnswer) + `"}`))
		}, wantErr: "over"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, _ := newCheckProvider(t, tt.handler)
			err := p.CheckDNSCredentials(ctx, cloudflareDNS, map[string][]byte{"apiToken": []byte(goodToken)}, "lab.example.com")
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("CheckDNSCredentials() = %v, want %q", err, tt.wantErr)
			}
		})
	}
	t.Run("unreachable", func(t *testing.T) {
		p, _ := newCheckProvider(t, &fakeCloudflare{})
		srv := httptest.NewServer(http.NotFoundHandler())
		srv.Close()
		p.cloudflare = srv.URL
		err := p.CheckDNSCredentials(ctx, cloudflareDNS, map[string][]byte{"apiToken": []byte(goodToken)}, "lab.example.com")
		if err == nil || !strings.Contains(err.Error(), "didn't answer") {
			t.Fatalf("CheckDNSCredentials() = %v", err)
		}
	})
}

func TestZoneCandidates(t *testing.T) {
	for domain, want := range map[string][]string{
		"lab.serendipinfra.com": {"lab.serendipinfra.com", "serendipinfra.com"},
		"example.com":           {"example.com"},
		"a.b.example.co.uk":     {"a.b.example.co.uk", "b.example.co.uk", "example.co.uk", "co.uk"},
	} {
		if got := zoneCandidates(domain); !slices.Equal(got, want) {
			t.Errorf("zoneCandidates(%s) = %v, want %v", domain, got, want)
		}
	}
}

func encode(s string) string {
	b, _ := json.Marshal([]byte(s))
	return strings.Trim(string(b), `"`)
}
