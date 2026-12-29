package api_test

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
)

func TestResourceMetadata(t *testing.T) {
	var issuer atomic.Value
	issuer.Store("")
	srv := api.NewServer(newTestDB(t), event.NewInProcessBus(), nil, nil, nil, nil, nil, api.WithResourceMetadata(api.ResourceMetadata{
		Issuer: func() string { return issuer.Load().(string) }, CLIClient: "cli", AssistantClient: "assistant", ConfirmClient: "again",
	}))
	get := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "http://serendip.example/.well-known/oauth-protected-resource", nil))
		return rec
	}
	if rec := get(); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
		t.Errorf("before identity is ready: %d", rec.Code)
	}
	issuer.Store("https://idp.example")
	rec := get()
	var doc map[string]any
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
		t.Fatalf("ready: %d %s", rec.Code, rec.Body)
	}
	if doc["resource"] != "http://serendip.example" || doc["serendip_cli_client_id"] != "cli" || doc["serendip_assistant_client_id"] != "assistant" || doc["serendip_confirm_client_id"] != "again" {
		t.Errorf("document = %v", doc)
	}
	if as, _ := doc["authorization_servers"].([]any); len(as) != 1 || as[0] != "https://idp.example" {
		t.Errorf("authorization_servers = %v", doc["authorization_servers"])
	}

	plain := api.NewServer(newTestDB(t), event.NewInProcessBus(), nil, nil, nil, nil, nil)
	rec = httptest.NewRecorder()
	plain.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/.well-known/oauth-protected-resource", nil))
	if rec.Code != http.StatusNotFound {
		t.Errorf("without the option: %d, want 404", rec.Code)
	}
}

// Over the console's TLS listener the document and /mcp's challenge name
// https://D, the resource the client reached, and over the plain one the
// plain origin (spec 034 T015: the CLI refuses a document describing
// another server).
func TestResourceMetadata_FollowsTheListenersOrigin(t *testing.T) {
	origin, err := api.ParseOrigin("http://127.0.0.1:8088", false)
	if err != nil {
		t.Fatal(err)
	}
	c := &api.Console{Handler: http.NotFoundHandler(), Origin: origin, Sessions: api.NewSessions(api.SessionConfig{})}
	srv := api.NewServer(newTestDB(t), event.NewInProcessBus(), nil, nil, nil, nil, c, api.WithMCP(),
		api.WithResourceMetadata(api.ResourceMetadata{Issuer: func() string { return "https://identity.console.test" }, CLIClient: "cli"}))
	resource := func(r *http.Request) (string, string) {
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, r)
		var doc map[string]any
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
			t.Fatalf("%s: %d %s", r.URL, rec.Code, rec.Body)
		}
		s, _ := doc["resource"].(string)
		return s, rec.Header().Get("Cache-Control")
	}
	challenge := func(r *http.Request) string {
		rec := httptest.NewRecorder()
		srv.Handler.ServeHTTP(rec, r)
		return rec.Header().Get("WWW-Authenticate")
	}
	plain := func(path string) *http.Request {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host, r.RemoteAddr = "127.0.0.1:8088", "127.0.0.1:50000"
		return r
	}
	overTLS := func(path string) *http.Request {
		r := plain(path)
		r.Host, r.TLS = "console.test", &tls.ConnectionState{ServerName: "console.test"}
		return r
	}
	mcpPost := func(r *http.Request) *http.Request {
		r.Method = http.MethodPost
		return r
	}

	// Before the TLS origin is set, a TLS request gets the address it used,
	// never cached.
	if got, cc := resource(overTLS("/.well-known/oauth-protected-resource")); got != "https://console.test" || cc != "no-store" {
		t.Errorf("over TLS without an origin: %q %q", got, cc)
	}
	if err := c.SetTLSOrigin("console.test"); err != nil {
		t.Fatal(err)
	}
	if got, _ := resource(plain("/.well-known/oauth-protected-resource")); got != "http://127.0.0.1:8088" {
		t.Errorf("plain: resource = %q", got)
	}
	if got, cc := resource(overTLS("/.well-known/oauth-protected-resource")); got != "https://console.test" || cc != "max-age=60" {
		t.Errorf("over TLS: resource = %q %q", got, cc)
	}
	if got := challenge(mcpPost(plain("/mcp"))); !strings.Contains(got, `resource_metadata="http://127.0.0.1:8088/.well-known/oauth-protected-resource"`) {
		t.Errorf("plain /mcp challenge = %q", got)
	}
	if got := challenge(mcpPost(overTLS("/mcp"))); !strings.Contains(got, `resource_metadata="https://console.test/.well-known/oauth-protected-resource"`) {
		t.Errorf("TLS /mcp challenge = %q", got)
	}
}
