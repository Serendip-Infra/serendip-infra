package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const testSetupCode = "ABCD-EFGH-JKLM-NPQR"

type setupWorld struct {
	*authzWorld
	hash  atomic.Value // string
	state atomic.Value // resource.SetupState
	// setup is what confirm saved; gate the server's setup gate.
	setup atomic.Pointer[resource.Setup]
	gate  *reconcile.SetupGate
}

func newSetupWorld(t *testing.T, opts ...api.ServerOption) *setupWorld {
	t.Helper()
	sw := &setupWorld{}
	sw.hash.Store(api.SetupCodeHash(testSetupCode))
	sw.state.Store(resource.SetupNotSetUp)
	access := api.SetupAccess{
		State:    func() resource.SetupState { return sw.state.Load().(resource.SetupState) },
		CodeHash: func() string { return sw.hash.Load().(string) },
		Setup:    sw.setup.Load,
		Saved: func(s resource.Setup) {
			sw.setup.Store(&s)
			sw.state.Store(s.State)
			sw.hash.Store(s.CodeHash)
		},
	}
	sw.gate = reconcile.NewSetupGate(false)
	sw.authzWorld = newAuthzWorld(t, func(w *authzWorld) {
		w.registry = provider.NewRegistry()
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-contrib", policy.ContributorRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "/")
	}, append([]api.ServerOption{api.WithSetupGate(sw.gate), api.WithSetup(access)}, opts...)...)
	return sw
}

func (w *setupWorld) withCode(code, method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	if code != "" {
		req.Header.Set("Authorization", "Setup "+code)
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	return rec
}

func (w *setupWorld) audited(decision string) int {
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE policy_decision = ?`, decision).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// Spec 033 T007: the setup code opens the setup routes and nothing else.
func TestSpec033_SetupCode(t *testing.T) {
	w := newSetupWorld(t)
	// The state answers without sign-in.
	if got := w.withCode("", http.MethodGet, "/v1/setup"); got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"notSetUp"`) {
		t.Errorf("GET /v1/setup without sign-in: %d %s", got.Code, got.Body.String())
	}
	// No credential, an API key, a wrong code: refused.
	if got := w.withCode("", http.MethodGet, "/v1/setup/session"); got.Code != http.StatusUnauthorized {
		t.Errorf("no code: %d", got.Code)
	}
	if n := w.audited("deny: no setup code"); n != 1 {
		t.Errorf("a call without a code audited = %d, want 1", n)
	}
	w.expect("tok-owner", http.MethodGet, "/v1/setup/session", nil, http.StatusForbidden)
	if got := w.withCode("WRONG-CODE-0000-0000", http.MethodGet, "/v1/setup/session"); got.Code != http.StatusUnauthorized {
		t.Errorf("a wrong code: %d", got.Code)
	}
	if n := w.audited("deny: wrong setup code"); n != 1 {
		t.Errorf("wrong codes audited = %d, want 1", n)
	}
	// The right code, typed any way.
	for _, code := range []string{testSetupCode, "abcd efgh jklm npqr", "ABCDEFGHJKLMNPQR"} {
		got := w.withCode(code, http.MethodGet, "/v1/setup/session")
		var s api.SetupSession
		_ = json.Unmarshal(got.Body.Bytes(), &s)
		if got.Code != http.StatusOK || s.Actor != "setup" || s.State != resource.SetupNotSetUp {
			t.Errorf("code %q: %d %+v", code, got.Code, s)
		}
	}
	// It opens nothing else, reads included.
	for _, p := range [][2]string{{http.MethodGet, "/v1/projects"}, {http.MethodPost, "/v1/organizations"}, {http.MethodGet, "/v1/readiness"}} {
		if got := w.withCode(testSetupCode, p[0], p[1]); got.Code != http.StatusForbidden {
			t.Errorf("the code on %s %s: %d, want 403", p[0], p[1], got.Code)
		}
	}
	// After installed the code is dead: refused, saying setup is past it.
	w.hash.Store("")
	w.state.Store(resource.SetupInstalled)
	if got := w.withCode(testSetupCode, http.MethodGet, "/v1/setup/session"); got.Code != http.StatusUnauthorized || !strings.Contains(got.Body.String(), "setup is installed") {
		t.Errorf("a code after installed: %d %s", got.Code, got.Body.String())
	}
	if n := w.audited("deny: the setup code no longer works"); n != 1 {
		t.Errorf("dead code audited = %d", n)
	}
}

// Five wrong codes in a minute lock setup, the right code included.
func TestSpec033_SetupCodeLockout(t *testing.T) {
	w := newSetupWorld(t)
	for i := 0; i < 5; i++ {
		if got := w.withCode("WRONG-CODE-0000-000"+string(rune('0'+i)), http.MethodGet, "/v1/setup/session"); got.Code != http.StatusUnauthorized {
			t.Fatalf("wrong code %d: %d", i, got.Code)
		}
	}
	got := w.withCode(testSetupCode, http.MethodGet, "/v1/setup/session")
	if got.Code != http.StatusTooManyRequests || got.Header().Get("Retry-After") == "" {
		t.Errorf("the right code while locked: %d, Retry-After %q", got.Code, got.Header().Get("Retry-After"))
	}
	// The try that locked it says so; tries while locked aren't recorded.
	if n := w.audited("deny: wrong setup code; setup locked for 1m0s"); n != 1 {
		t.Errorf("the locking try audited = %d", n)
	}
	for i := 0; i < 20; i++ {
		w.withCode("", http.MethodGet, "/v1/setup/session")
	}
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Setup'`).Scan(&n); err != nil || n != 5 {
		t.Errorf("audit rows after 20 more tries while locked = %d (%v), want 5", n, err)
	}
}

// Spec 033 T021 (/code-review): once the code no longer works, calls with a
// code or none are bounded the same way: five rows, then a lock.
func TestSpec033_SetupCodeAfterSetupIsBounded(t *testing.T) {
	w := newSetupWorld(t)
	w.state.Store(resource.SetupInstalled)
	w.hash.Store("")
	for i := 0; i < 50; i++ {
		code := testSetupCode
		if i%2 == 1 {
			code = ""
		}
		w.withCode(code, http.MethodGet, "/v1/setup/options")
	}
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Setup'`).Scan(&n); err != nil || n != 5 {
		t.Errorf("audit rows after 50 calls with a dead code = %d (%v), want 5", n, err)
	}
}
