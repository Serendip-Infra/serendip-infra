package api_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// Spec 033 T006: before setup, every route but setup and readiness is 409
// NotSetUp, reads included, for an Owner at "/"; each refusal is audited;
// once the gate opens they're let through again.
func TestSpec033_NotSetUpRefusesEverything(t *testing.T) {
	gate := reconcile.NewSetupGate(false)
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-owner", policy.SecretsOfficerRoleID, "/")
	}, api.WithSetupGate(gate))
	bodies := map[string]any{
		"POST /v1/approvals": map[string]any{"action": map[string]any{"verb": "delete",
			"target": map[string]any{"kind": "Component", "id": w.id["web"]}}, "reason": "test"},
	}
	refused := 0
	for _, p := range api.AllPatterns() {
		method, path, ok := strings.Cut(p, " ")
		if !ok {
			continue // a method-less pattern (the MCP endpoint): its tools call these routes
		}
		path = pathParam.ReplaceAllString(strings.ReplaceAll(path, "{kind}", "Component"), w.id["web"])
		var body any
		if method != http.MethodGet && method != http.MethodHead {
			body = map[string]any{}
			if b, ok := bodies[p]; ok {
				body = b
			}
		}
		got := w.do("tok-owner", method, path, body)
		notSetUp := got.Code == http.StatusConflict && strings.Contains(got.Body.String(), api.ProblemNotSetUp)
		switch {
		case strings.HasPrefix(path, "/v1/agent/"):
			if got.Code != http.StatusNotFound {
				t.Errorf("%s: %d, want 404 on the API's listener", p, got.Code)
			}
		case api.BeforeSetup(p):
			if notSetUp {
				t.Errorf("%s answers before setup, and was refused", p)
			}
		case !notSetUp:
			t.Errorf("%s before setup: %d %s, want 409 NotSetUp", p, got.Code, strings.TrimSpace(got.Body.String()))
		default:
			refused++
		}
	}
	if refused < 200 {
		t.Fatalf("only %d routes refused; the route table lost them?", refused)
	}
	var rows int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE policy_decision = 'deny: not set up yet' AND actor = 'person:owner'`).Scan(&rows); err != nil || rows != refused {
		t.Errorf("audited refusals = %d (%v), want %d", rows, err, refused)
	}
	w.expect("tok-owner", http.MethodGet, "/v1/readiness", nil, http.StatusOK)
	w.expect("tok-owner", http.MethodGet, "/v1/projects", nil, http.StatusConflict)
	gate.Open()
	w.expect("tok-owner", http.MethodGet, "/v1/projects", nil, http.StatusOK)
}

// A caller who may not act is told that first, not that setup is awaited.
func TestSpec033_NotSetUpAfterAuthorization(t *testing.T) {
	w := newAuthzWorld(t, func(w *authzWorld) { w.grant("tok-reader", policy.ReaderRoleID, "/") }, api.WithSetupGate(reconcile.NewSetupGate(false)))
	w.expect("tok-reader", http.MethodPost, "/v1/organizations", map[string]any{"metadata": map[string]any{"name": "x"}}, http.StatusForbidden)
}
