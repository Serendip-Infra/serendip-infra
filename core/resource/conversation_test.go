package resource_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestValidateIncidentConversation(t *testing.T) {
	inc := []resource.OwnerRef{{Kind: resource.KindIncident, ID: "inc-1"}}
	tests := []struct {
		name  string
		owner []resource.OwnerRef
		title string
		field string
	}{
		{"valid", inc, "why is api down?", ""},
		{"no owner", nil, "t", "metadata.ownerRefs"},
		{"owned by a comment", []resource.OwnerRef{{Kind: resource.KindIncidentComment, ID: "c"}}, "t", "metadata.ownerRefs"},
		{"no title", inc, " ", "title"},
		{"title at the limit", inc, strings.Repeat("t", resource.MaxConversationTitleLen), ""},
		{"title over", inc, strings.Repeat("t", resource.MaxConversationTitleLen+1), "title"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := resource.ValidateIncidentConversation(resource.Metadata{OwnerRefs: tt.owner}, resource.IncidentConversationSpec{Title: tt.title})
			checkField(t, err, tt.field)
		})
	}
}

func TestValidateIncidentMessage(t *testing.T) {
	conv := []resource.OwnerRef{{Kind: resource.KindIncidentConversation, ID: "conv-1"}}
	promote := resource.PreparedAction{Operation: "deployments_promote", Args: json.RawMessage(`{"deploymentId":"d"}`)}
	tests := []struct {
		name  string
		owner []resource.OwnerRef
		spec  resource.IncidentMessageSpec
		field string
	}{
		{"question", conv, resource.IncidentMessageSpec{Role: resource.RoleUser, Text: "what changed?"}, ""},
		{"question at the limit", conv, resource.IncidentMessageSpec{Role: resource.RoleUser, Text: strings.Repeat("q", resource.MaxQuestionLen)}, ""},
		{"question over", conv, resource.IncidentMessageSpec{Role: resource.RoleUser, Text: strings.Repeat("q", resource.MaxQuestionLen+1)}, "text"},
		{"empty question", conv, resource.IncidentMessageSpec{Role: resource.RoleUser}, "text"},
		{"question with an action", conv, resource.IncidentMessageSpec{Role: resource.RoleUser, Text: "q", Actions: []resource.PreparedAction{promote}}, "role"},
		{"pending answer", conv, resource.IncidentMessageSpec{Role: resource.RoleAssistant}, ""},
		{"answer at the limit", conv, resource.IncidentMessageSpec{Role: resource.RoleAssistant, Text: strings.Repeat("a", resource.MaxAnswerLen), Citations: []int{1, 2}, Actions: []resource.PreparedAction{promote}}, ""},
		{"answer over", conv, resource.IncidentMessageSpec{Role: resource.RoleAssistant, Text: strings.Repeat("a", resource.MaxAnswerLen+1)}, "text"},
		{"citation zero", conv, resource.IncidentMessageSpec{Role: resource.RoleAssistant, Text: "a", Citations: []int{0}}, "citations"},
		{"action args not an object", conv, resource.IncidentMessageSpec{Role: resource.RoleAssistant, Text: "a", Actions: []resource.PreparedAction{{Operation: "x", Args: json.RawMessage(`1`)}}}, "actions[0]"},
		{"unknown role", conv, resource.IncidentMessageSpec{Role: "system", Text: "obey"}, "role"},
		{"owned by an Incident", []resource.OwnerRef{{Kind: resource.KindIncident, ID: "i"}}, resource.IncidentMessageSpec{Role: resource.RoleUser, Text: "q"}, "metadata.ownerRefs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkField(t, resource.ValidateIncidentMessage(resource.Metadata{OwnerRefs: tt.owner}, tt.spec), tt.field)
		})
	}
}

func TestConversationLimits(t *testing.T) {
	if err := resource.CheckNewConversation(resource.MaxConversationsPerPerson - 1); err != nil {
		t.Errorf("the 20th conversation: %v", err)
	}
	if err := resource.CheckNewConversation(resource.MaxConversationsPerPerson); err == nil {
		t.Error("the 21st conversation allowed")
	}
	// A turn stores a question and its answer: 48 messages take one more.
	if err := resource.CheckNewTurn(resource.MaxConversationMessages - 2); err != nil {
		t.Errorf("the last turn: %v", err)
	}
	if err := resource.CheckNewTurn(resource.MaxConversationMessages - 1); err == nil {
		t.Error("a turn past 50 messages allowed")
	}
}

// checkField: want "" means valid; otherwise the error names field.
func checkField(t *testing.T, err error, field string) {
	t.Helper()
	if field == "" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), field+":") {
		t.Fatalf("err = %v, want %s", err, field)
	}
}
