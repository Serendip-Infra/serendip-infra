package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const protectionPath = "/v1/platform/protection"

// Criterion 10: an Owner at "/" turns enforcing on and off, a person only,
// and it's audited.
func TestSpec035_Protection(t *testing.T) {
	people["tok-owner-ai"] = identity.Principal{Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"}
	t.Cleanup(func() { delete(people, "tok-owner-ai") })
	changed := 0
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-contrib", policy.ContributorRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "/")
		w.grant("tok-mixed", policy.OwnerRoleID, "projA")
	}, api.WithProtectionChanged(func() { changed++ }))
	view := func(token string) api.ProtectionView {
		t.Helper()
		got := w.do(token, http.MethodGet, protectionPath, nil)
		var v api.ProtectionView
		if got.Code != http.StatusOK || json.Unmarshal(got.Body.Bytes(), &v) != nil {
			t.Fatalf("GET = %d %s", got.Code, got.Body)
		}
		return v
	}
	if v := view("tok-reader"); v.Mode != resource.ProtectionEnforce || v.Generation != 1 || v.UpdatedAt != nil {
		t.Errorf("a new install = %+v, want enforce", v)
	}
	report := map[string]any{"mode": "report", "generation": 1}
	for _, tok := range []string{"tok-reader", "tok-contrib", "tok-mixed"} {
		if got := w.do(tok, http.MethodPut, protectionPath, report); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), policy.ActionProtectionWrite) {
			t.Errorf("%s's PUT = %d %s, want 403 naming the action", tok, got.Code, got.Body)
		}
	}
	// The Owner's assistant reads it and doesn't change it.
	w.expect("tok-owner-ai", http.MethodGet, protectionPath, nil, http.StatusOK)
	w.expect("tok-owner-ai", http.MethodPut, protectionPath, report, http.StatusForbidden)
	w.expect("tok-mixed", http.MethodGet, protectionPath, nil, http.StatusForbidden)
	w.expect("tok-owner", http.MethodPut, protectionPath, map[string]any{"mode": "off"}, http.StatusBadRequest)
	w.expect("tok-owner", http.MethodPut, protectionPath, map[string]any{"mode": "report", "generation": 5}, http.StatusConflict)
	if changed != 0 {
		t.Errorf("the reconciler was woken %d times by refused changes", changed)
	}
	w.expect("tok-owner", http.MethodPut, protectionPath, report, http.StatusAccepted)
	if v := view("tok-owner"); v.Mode != resource.ProtectionReport || v.Generation != 2 || v.UpdatedBy != "person:owner" || changed != 1 {
		t.Errorf("after the change = %+v, woken %d times", v, changed)
	}
	var decision, after string
	if err := w.db.QueryRow(`SELECT policy_decision, after FROM audit_log WHERE kind = 'PlatformProtection' AND actor = 'person:owner'`).Scan(&decision, &after); err != nil ||
		!strings.HasPrefix(decision, "allow:") || after != `{"mode":"report"}` {
		t.Errorf("entry = %q, %q, %v", decision, after, err)
	}
}
