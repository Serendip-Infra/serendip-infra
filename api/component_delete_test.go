package api_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Bug #402 (RP-095): deleting a Component with Deployments is refused
// with them named, and with cascade=true they go with it, listed in the
// Approval. Before, the Component went and its Deployments stayed,
// waiting for it.
func TestComponentDelete_TakesItsDeployments(t *testing.T) {
	d := newWorld026(t)
	dep := decodeDeployment(t, d.call(t, "tok-devops", http.MethodPost, "/v1/deployments", d.deployment(d.dev, ""), http.StatusCreated))

	got := d.do("tok-owner", http.MethodDelete, "/v1/components/"+d.web, nil)
	if got.Code != http.StatusConflict || !strings.Contains(got.Body.String(), dep.Metadata.ID) || !strings.Contains(got.Body.String(), "cascade=true") {
		t.Fatalf("delete without cascade: %d %s, want 409 naming %s", got.Code, got.Body.String(), dep.Metadata.ID)
	}
	if got.Header().Get("Serendip-Approval-Id") != "" {
		t.Error("a refused delete named an approval")
	}

	got = d.do("tok-owner", http.MethodDelete, "/v1/components/"+d.web+"?cascade=true", nil)
	if got.Code != http.StatusNoContent {
		t.Fatalf("delete with cascade: %d %s", got.Code, got.Body.String())
	}
	if c := d.do("tok-owner", http.MethodGet, "/v1/deployments/"+dep.Metadata.ID, nil).Code; c != http.StatusNotFound {
		t.Errorf("the Deployment after the cascade: %d, want 404", c)
	}
	approvalID := got.Header().Get("Serendip-Approval-Id")
	var a resource.Approval
	json.Unmarshal(d.call(t, "tok-owner", http.MethodGet, "/v1/approvals/"+approvalID, nil, http.StatusOK), &a)
	listed := false
	for _, r := range a.Status.BlastRadius {
		listed = listed || (r.Kind == resource.KindDeployment && r.ID == dep.Metadata.ID)
	}
	if a.Status.Phase != resource.ApprovalExecuted || !listed {
		t.Errorf("approval = %s with %+v, want Executed listing the Deployment", a.Status.Phase, a.Status.BlastRadius)
	}
}
