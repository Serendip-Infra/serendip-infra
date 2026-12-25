package api_test

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeFirstAdmin records what confirm set, or fails with err.
type fakeFirstAdmin struct {
	mu       sync.Mutex
	err      error
	calls    int
	username string
	password string
}

func (f *fakeFirstAdmin) SetFirstAdmin(_ context.Context, username string, password []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return f.err
	}
	f.username, f.password = username, string(password)
	return nil
}

// newConfirmWorld is the options world with a stored, not-set-up setup.
func newConfirmWorld(t *testing.T, fa identity.FirstAdmin, opts ...api.ServerOption) *setupWorld {
	t.Helper()
	if fa != nil {
		opts = append(opts, api.WithFirstAdmin(fa))
	}
	w := newOptionsWorld(t, 1, 8000, opts...)
	s, err := sqlite.SaveSetup(context.Background(), w.db, resource.Setup{State: resource.SetupNotSetUp, CodeHash: api.SetupCodeHash(testSetupCode)})
	if err != nil {
		t.Fatal(err)
	}
	w.setup.Store(&s)
	return w
}

const goodPassword = "correct horse battery"

func goodDraft() api.SetupDraft {
	return api.SetupDraft{Providers: map[string]string{"secrets": "vault-b"}, Packages: []string{"obs"},
		Admin: api.SetupAdmin{Username: "ops-lead", Password: goodPassword}}
}

func (w *setupWorld) storedSetup() *resource.Setup {
	w.t.Helper()
	s, err := sqlite.Setup(context.Background(), w.db)
	if err != nil {
		w.t.Fatal(err)
	}
	return s
}

func (w *setupWorld) instances() []resource.ProviderInstance {
	w.t.Helper()
	all, err := sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](w.db, resource.KindProviderInstance).
		List(context.Background(), store.ListOptions{})
	if err != nil {
		w.t.Fatal(err)
	}
	return all
}

// Spec 033 T010: a confirm records everything at once and opens the gate.
func TestSpec033_Confirm(t *testing.T) {
	fa := &fakeFirstAdmin{}
	w := newConfirmWorld(t, fa)

	rec := w.setupCall(http.MethodPost, "/v1/setup/confirm", goodDraft())
	if rec.Code != http.StatusAccepted {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	var out api.SetupConfirmed
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.State != resource.SetupInstalling || out.Password != "" || out.Choices.AdminUsername != "ops-lead" {
		t.Errorf("answer = %+v: want installing, the name, and no chosen password", out)
	}
	if strings.Contains(rec.Body.String(), goodPassword) {
		t.Error("a chosen password came back")
	}
	if fa.username != "ops-lead" || fa.password != goodPassword {
		t.Errorf("first administrator = %q, password set %v", fa.username, fa.password == goodPassword)
	}

	s := w.storedSetup()
	if s.State != resource.SetupInstalling || s.Choices == nil || s.ConfirmedBy != "setup" || s.ConfirmedAt == nil || s.CodeHash == "" {
		t.Fatalf("stored = %+v: want installing, confirmed by setup, the code still working", s)
	}
	if s.Choices.Providers["secrets"] != "vault-b" || s.Choices.Providers["networking"] != "net-b" || len(s.Choices.Packages) != 1 {
		t.Errorf("choices = %+v", s.Choices)
	}
	if got := w.setup.Load(); got == nil || got.State != resource.SetupInstalling {
		t.Error("serendipd wasn't told of the confirm")
	}
	if w.gate.Shut() {
		t.Error("the setup gate is still shut")
	}

	caps := sqlite.NewStore[resource.CapabilitySpec, resource.CapabilityStatus](w.db, resource.KindCapability)
	all, err := caps.List(context.Background(), store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range all {
		switch c.Metadata.Name {
		case "secrets":
			if c.Spec.Default != "vault-b" {
				t.Errorf("secrets' default = %q, want the chosen vault-b", c.Spec.Default)
			}
		case "networking":
			if c.Spec.Default != "net-a" {
				t.Errorf("networking's default = %q: one chosen at bootstrap isn't rewritten", c.Spec.Default)
			}
		}
	}
	insts := w.instances()
	if len(insts) != 1 || insts[0].Spec.ProviderID != "obs" || insts[0].Spec.CapabilityID != "observability" {
		t.Errorf("package instances = %+v, want obs alone", insts)
	}

	// The audit: the confirm, the first administrator with no password,
	// and the store's writes, all as setup.
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE resource_id = 'first-administrator' AND actor = 'setup' AND after LIKE '%"passwordSource":"chosen"%'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("first administrator audited %d times (%v), want once with the password only said to be chosen", n, err)
	}
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE after LIKE ? OR before LIKE ?`, "%"+goodPassword+"%", "%"+goodPassword+"%").Scan(&n); err != nil || n != 0 {
		t.Errorf("the password is in %d audit rows (%v)", n, err)
	}

	// Once is all.
	if rec := w.setupCall(http.MethodPost, "/v1/setup/confirm", goodDraft()); rec.Code != http.StatusConflict {
		t.Errorf("second confirm: %d %s", rec.Code, rec.Body.String())
	}
	if fa.calls != 1 {
		t.Errorf("the first administrator was set %d times", fa.calls)
	}
}

// A generated password is shown once, in confirm's answer, and audited as
// generated.
func TestSpec033_ConfirmGenerated(t *testing.T) {
	fa := &fakeFirstAdmin{}
	w := newConfirmWorld(t, fa)
	d := goodDraft()
	d.Packages = nil
	d.Admin = api.SetupAdmin{Generate: true}
	rec := w.setupCall(http.MethodPost, "/v1/setup/confirm", d)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	var out api.SetupConfirmed
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Password) != identity.GeneratedPasswordLen || out.Password != fa.password || fa.username != identity.DefaultAdminUsername {
		t.Errorf("generated %q, set %q for %q", out.Password, fa.password, fa.username)
	}
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE after LIKE ?`, "%"+out.Password+"%").Scan(&n); err != nil || n != 0 {
		t.Errorf("the generated password is in %d audit rows (%v)", n, err)
	}
	if len(w.instances()) != 0 {
		t.Error("a package was installed with none chosen")
	}
}

// A confirm that can't go through leaves everything as it was.
func TestSpec033_ConfirmRefused(t *testing.T) {
	bad := goodDraft()
	bad.Packages = []string{"big"} // 5000 MiB: doesn't fit
	bad.Admin.Password = "short"
	cases := []struct {
		name   string
		fa     *fakeFirstAdmin
		noFA   bool
		draft  api.SetupDraft
		status int
		want   string
	}{
		{"failing checks", &fakeFirstAdmin{}, false, bad, http.StatusBadRequest, "packages[0]"},
		{"the provider is already installed", &fakeFirstAdmin{err: fmtErr(identity.ErrFirstAdminExists)}, false, goodDraft(), http.StatusConflict, "already installed"},
		{"the Secret can't be written", &fakeFirstAdmin{err: errors.New("secrets \"x\" is forbidden: pod internals")}, false, goodDraft(), http.StatusServiceUnavailable, "try again"},
		{"no identity provider", nil, true, goodDraft(), http.StatusServiceUnavailable, "cluster"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var fa identity.FirstAdmin
			if !tc.noFA {
				fa = tc.fa
			}
			w := newConfirmWorld(t, fa)
			rec := w.setupCall(http.MethodPost, "/v1/setup/confirm", tc.draft)
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("%d %s: want %d with %q", rec.Code, rec.Body.String(), tc.status, tc.want)
			}
			if strings.Contains(rec.Body.String(), "pod internals") {
				t.Error("the provider's error reached the answer")
			}
			if s := w.storedSetup(); s.State != resource.SetupNotSetUp || s.Choices != nil {
				t.Errorf("stored = %+v, want it unchanged", s)
			}
			if !w.gate.Shut() || len(w.instances()) != 0 {
				t.Error("a refused confirm opened the gate or installed a package")
			}
			if tc.name == "failing checks" && tc.fa.calls != 0 {
				t.Error("the first administrator was set for a draft that fails its checks")
			}
		})
	}
	// Without the code it's 401, like every setup route.
	w := newConfirmWorld(t, &fakeFirstAdmin{})
	if rec := w.withCode("", http.MethodPost, "/v1/setup/confirm"); rec.Code != http.StatusUnauthorized {
		t.Errorf("no code: %d", rec.Code)
	}
}

func fmtErr(err error) error { return errors.Join(errors.New("thunderid"), err) }

// Progress: GET /v1/setup gives each capability and package without the
// backends' words; the code's holder gets them on /v1/setup/progress
// (criterion 11).
func TestSpec033_Progress(t *testing.T) {
	w := newConfirmWorld(t, &fakeFirstAdmin{})
	if rec := w.setupCall(http.MethodPost, "/v1/setup/confirm", goodDraft()); rec.Code != http.StatusAccepted {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body.String())
	}
	w.registry.SetReadiness("secrets", provider.Readiness{Reason: "SetupFailed", Message: "attempt 2 failed: chart repository unreachable"})

	req := httptest.NewRequest(http.MethodGet, "/v1/setup", nil)
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	pub := decodeAs[api.SetupStateView](t, rec)
	if pub.State != resource.SetupInstalling || pub.Progress == nil || len(pub.Progress.Capabilities) != 1 {
		t.Fatalf("public = %+v", pub)
	}
	if c := pub.Progress.Capabilities[0]; c.Name != "secrets" || c.Ready || c.Reason != "SetupFailed" || c.Message != "" {
		t.Errorf("public capability = %+v: want the reason without the message", c)
	}
	if len(pub.Progress.Packages) != 1 || pub.Progress.Packages[0].Name != "obs" || pub.Progress.Packages[0].Ready {
		t.Errorf("public packages = %+v", pub.Progress.Packages)
	}

	full := decodeAs[api.SetupStateView](t, w.setupCall(http.MethodGet, "/v1/setup/progress", nil))
	if full.Progress == nil || !strings.Contains(full.Progress.Capabilities[0].Message, "chart repository") {
		t.Errorf("with the code = %+v: want the message", full.Progress)
	}

	// Once set up, no progress is shown.
	w.state.Store(resource.SetupDone)
	done := w.storedSetup()
	done.State = resource.SetupDone
	w.setup.Store(done)
	rec = httptest.NewRecorder()
	w.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/setup", nil))
	v := decodeAs[api.SetupStateView](t, rec)
	if v.Progress != nil {
		t.Errorf("done shows progress: %+v", v.Progress)
	}
	// The build stamp (spec 033 T015) goes to this machine only (RP-294,
	// spec 034 T008): httptest's caller is 192.0.2.1, a test binary a dev
	// build.
	if v.Version != "" {
		t.Errorf("version %q off loopback, want none", v.Version)
	}
	for _, from := range []string{"127.0.0.1:50000", "[::1]:50000", "[::ffff:127.0.0.1]:50000", "10.0.0.5:50000", "garbage"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/setup", nil)
		req.RemoteAddr = from
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		rec = httptest.NewRecorder()
		w.h.ServeHTTP(rec, req)
		got := decodeAs[api.SetupStateView](t, rec).Version
		if loop := from[0] == '1' && from[1] == '2' || from[0] == '['; loop != strings.HasPrefix(got, "dev") {
			t.Errorf("from %s: version %q", from, got)
		}
		if raw := rec.Body.String(); !strings.HasPrefix(got, "dev") && strings.Contains(raw, `"version"`) {
			t.Errorf("from %s: the answer names a version field: %s", from, raw)
		}
	}
	// Nothing on the console's TLS listener is this machine (spec 034
	// T011): the gateway passes other machines through to it, and a local
	// port proxy (Docker Desktop's) makes them look like loopback.
	req = httptest.NewRequest(http.MethodGet, "/v1/setup", nil)
	req.RemoteAddr, req.TLS = "127.0.0.1:50000", &tls.ConnectionState{ServerName: "console.test"}
	rec = httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	if got := decodeAs[api.SetupStateView](t, rec).Version; got != "" {
		t.Errorf("over TLS from loopback: version %q, want none", got)
	}
}
