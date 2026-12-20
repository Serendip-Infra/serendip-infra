package api

import (
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// A removed resource's last spec and held principal are clean-up input,
// never returned (spec 019 plan decision 9; spec 036).
func TestApprovalView_HidesCleanupInput(t *testing.T) {
	stored := resource.Approval{Status: resource.ApprovalStatus{BlastRadius: []resource.ApprovalRef{
		{Kind: resource.KindDeployment, ID: "d1", Name: "web", LastSpec: []byte(`{"component":"c1"}`), PrincipalID: "p1"},
	}}}
	view := approvalView(t.Context(), stored)
	if r := view.Status.BlastRadius[0]; r.LastSpec != nil || r.PrincipalID != "" || r.ID != "d1" || r.Name != "web" {
		t.Errorf("view ref %+v", r)
	}
	if r := stored.Status.BlastRadius[0]; r.PrincipalID != "p1" || r.LastSpec == nil {
		t.Errorf("the stored approval changed: %+v", r)
	}
}
