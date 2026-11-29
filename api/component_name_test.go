package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/template"
)

// Bug #399: a Component's name is unique within its Application, by hand
// and through a template, and the refusal names the Component that has
// it. Another Application may use the name.
func TestComponentNames_UniqueInApplication(t *testing.T) {
	w := newWorld026(t)
	comp := func(app, name string) map[string]any {
		return map[string]any{
			"metadata": map[string]any{"name": name, "ownerRefs": []any{map[string]any{"kind": "Application", "id": app}}},
			"spec":     map[string]any{"image": "nginx"}}
	}

	// The world's Application already has "web".
	got := w.do("tok-devops", http.MethodPost, "/v1/components", comp(w.app, "web"))
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), w.web) {
		t.Fatalf("a second web: %d %s, want 409 naming %s", got.Code, got.Body.String(), w.web)
	}
	if n := w.count(t, `SELECT COUNT(*) FROM resources WHERE kind = 'Component' AND name = 'web' AND owner_refs LIKE ?`, "%"+w.app+"%"); n != 1 {
		t.Errorf("Components named web in the Application = %d, want 1", n)
	}

	// Renaming another Component onto it is refused too.
	var api resource.Component
	json.Unmarshal(w.call(t, "tok-devops", http.MethodPost, "/v1/components", comp(w.app, "api"), http.StatusCreated), &api)
	rename := comp(w.app, "web")
	rename["metadata"].(map[string]any)["resourceVersion"] = api.Metadata.ResourceVersion
	if got := w.do("tok-devops", http.MethodPut, "/v1/components/"+api.Metadata.ID, rename); got.Code != http.StatusConflict {
		t.Errorf("renaming api to web: %d %s, want 409", got.Code, got.Body.String())
	}

	// A template into the Application: its first create is fine, the same
	// names again are refused and nothing more is made.
	into := map[string]any{"application": w.app, "prefix": "dup-"}
	w.use(t, "tok-devops", template.WebServerID, "create", into, http.StatusCreated)
	before := w.count(t, `SELECT COUNT(*) FROM resources WHERE kind IN ('Component', 'Deployment')`)
	body, _ := w.use(t, "tok-devops", template.WebServerID, "create", into, http.StatusConflict)
	if !strings.Contains(string(body), "already named") {
		t.Errorf("template refusal = %s, want it to name the clash", body)
	}
	if after := w.count(t, `SELECT COUNT(*) FROM resources WHERE kind IN ('Component', 'Deployment')`); after != before {
		t.Errorf("Components and Deployments %d → %d after a refused create", before, after)
	}
	// Preview says the same, before anything is written.
	w.use(t, "tok-devops", template.WebServerID, "preview", into, http.StatusConflict)
}
