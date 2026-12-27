package api

import (
	"net/http/httptest"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// A refusal's audit row names one resource: a kind with its own ID (spec 035
// T019), also on nested routes and for approval requests.
func TestRefusedOn(t *testing.T) {
	tests := []struct {
		name     string
		kind     resource.Kind
		target   targetKind
		wantKind resource.Kind
		wantID   string
	}{
		{"plain", resource.KindComponent, targetResource, resource.KindComponent, "outer"},
		{"comment", resource.KindIncidentComment, targetIncidentComment, resource.KindIncidentComment, "comment"},
		{"investigation", resource.KindInvestigation, targetInvestigation, resource.KindInvestigation, "inv"},
		{"conversation", resource.KindIncidentConversation, targetConversation, resource.KindIncidentConversation, "conv"},
		{"message", resource.KindIncidentMessage, targetMessage, resource.KindIncidentMessage, "msg"},
		{"template version", resource.KindTemplateVersion, targetTemplateVersion, resource.KindTemplate, "outer"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest("POST", "/", nil)
		for k, v := range map[string]string{"id": "outer", "commentId": "comment", "iid": "inv", "cid": "conv", "mid": "msg"} {
			r.SetPathValue(k, v)
		}
		if kind, id := refusedOn(tt.kind, rule{target: tt.target}, r); kind != tt.wantKind || id != tt.wantID {
			t.Errorf("%s: %s/%s, want %s/%s", tt.name, kind, id, tt.wantKind, tt.wantID)
		}
	}
}

func TestRefusedCheck(t *testing.T) {
	volume := check{scope: resource.Scope{Kind: resource.KindVolume, ID: "v"}}
	point := check{scope: resource.Scope{Kind: resource.KindRecoveryPoint, ID: "rp"}}
	all := []check{volume, point}
	tests := []struct {
		name string
		kind resource.Kind
		id   string
		want resource.Scope
	}{
		{"an approval request, refused for what it takes along", "", "v", volume.scope},
		{"a rule with a kind", resource.KindBuild, "b", resource.Scope{Kind: resource.KindBuild, ID: "b"}},
		{"no ID", "", "", point.scope},
		{"an ID no check has", "", "x", point.scope},
	}
	for _, tt := range tests {
		if kind, id := refusedCheck(tt.kind, tt.id, point, all); (resource.Scope{Kind: kind, ID: id}) != tt.want {
			t.Errorf("%s: %s/%s, want %s", tt.name, kind, id, tt.want)
		}
	}
}
