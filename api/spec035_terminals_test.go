package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Only an Owner, in person, lets an Environment have terminals; whoever may
// change it may turn them off, also by leaving the field out (spec 035 plan
// decision 15).
func TestSpec035_EnvironmentTerminals(t *testing.T) {
	people["tok-owner-ai"] = identity.Principal{Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"}
	t.Cleanup(func() { delete(people, "tok-owner-ai") })
	w := newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "projA")
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
		w.grant("tok-contrib", policy.ContributorRoleID, "projB")
	})
	body := func(name, project string, terminals any) map[string]any {
		spec := map[string]any{}
		if terminals != nil {
			spec["terminals"] = terminals
		}
		return map[string]any{"metadata": map[string]any{"name": name, "ownerRefs": []map[string]any{{"kind": "Project", "id": w.id[project]}}}, "spec": spec}
	}
	const path = "/v1/environments"
	for _, tok := range []string{"tok-contrib", "tok-owner-ai"} {
		if got := w.do(tok, http.MethodPost, path, body("nope", "projA", true)); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), policy.ActionEnvironmentAllowTerminals) {
			t.Errorf("%s creates one with terminals: %d %s", tok, got.Code, got.Body)
		}
	}
	made := w.do("tok-contrib", http.MethodPost, path, body("shell-dev", "projA", nil))
	var env resource.Environment
	if made.Code != http.StatusCreated || json.Unmarshal(made.Body.Bytes(), &env) != nil || env.Spec.Terminals {
		t.Fatalf("create = %d %s", made.Code, made.Body)
	}
	put := func(tok, project string, terminals any, want int) {
		t.Helper()
		b := body("shell-dev", project, terminals)
		b["metadata"].(map[string]any)["resourceVersion"] = env.Metadata.ResourceVersion
		got := w.do(tok, http.MethodPut, path+"/"+env.Metadata.ID, b)
		if got.Code != want {
			t.Fatalf("%s's PUT, terminals %v in %s = %d %s, want %d", tok, terminals, project, got.Code, got.Body, want)
		}
		if want == http.StatusOK {
			env = resource.Environment{}
			if err := json.Unmarshal(got.Body.Bytes(), &env); err != nil {
				t.Fatal(err)
			}
		}
	}
	put("tok-contrib", "projA", true, http.StatusForbidden)
	put("tok-owner-ai", "projA", true, http.StatusForbidden)
	put("tok-owner", "projA", true, http.StatusOK)
	// Naming the version that turning them off would make isn't "as it is".
	env.Metadata.ResourceVersion++
	put("tok-contrib", "projA", true, http.StatusConflict)
	env.Metadata.ResourceVersion--
	put("tok-contrib", "projA", true, http.StatusOK)        // as it is
	put("tok-contrib", "projB", true, http.StatusForbidden) // projB's Owner never agreed
	put("tok-contrib", "projA", nil, http.StatusOK)         // left out is off
	if env.Spec.Terminals {
		t.Error("leaving terminals out left them on")
	}
	put("tok-contrib", "projA", true, http.StatusForbidden)
	var refused int
	if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Environment' AND result = 'refused' AND resource_id = ?`, env.Metadata.ID).Scan(&refused); err != nil || refused != 4 {
		t.Errorf("%d refusals recorded, %v; want 4", refused, err)
	}
}
