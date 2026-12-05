package resource_test

import (
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

func TestValidateAIConnection(t *testing.T) {
	ok := resource.AIConnectionSpec{Enabled: true, BaseURL: "http://192.168.1.20:8080/v1", Model: "gemma-4-e4b"}
	tests := []struct {
		name  string
		owner []resource.OwnerRef
		edit  func(s *resource.AIConnectionSpec)
		field string
	}{
		{"valid", nil, func(*resource.AIConnectionSpec) {}, ""},
		{"disabled and empty", nil, func(s *resource.AIConnectionSpec) { *s = resource.AIConnectionSpec{} }, ""},
		{"owned", []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}, func(*resource.AIConnectionSpec) {}, "metadata.ownerRefs"},
		{"enabled with no URL", nil, func(s *resource.AIConnectionSpec) { s.BaseURL = "" }, "baseURL"},
		{"not http", nil, func(s *resource.AIConnectionSpec) { s.BaseURL = "file:///etc/passwd" }, "baseURL"},
		{"relative", nil, func(s *resource.AIConnectionSpec) { s.BaseURL = "/v1" }, "baseURL"},
		{"credentials in the URL", nil, func(s *resource.AIConnectionSpec) { s.BaseURL = "https://u:p@example.test/v1" }, "baseURL"},
		{"query", nil, func(s *resource.AIConnectionSpec) { s.BaseURL = "https://example.test/v1?key=x" }, "baseURL"},
		{"enabled with no model", nil, func(s *resource.AIConnectionSpec) { s.Model = "" }, "model"},
		{"bad secret ID", nil, func(s *resource.AIConnectionSpec) { s.APIKeySecret = "a/b" }, "apiKeySecret"},
		{"context too small", nil, func(s *resource.AIConnectionSpec) { s.ContextTokens = 1024 }, "contextTokens"},
		{"timeout over", nil, func(s *resource.AIConnectionSpec) { s.TimeoutMinutes = resource.MaxAITimeoutMinutes + 1 }, "timeoutMinutes"},
		{"package source", nil, func(s *resource.AIConnectionSpec) { s.Source = resource.AISourcePackage }, ""},
		{"unknown source", nil, func(s *resource.AIConnectionSpec) { s.Source = "cloud" }, "source"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ok
			tt.edit(&s)
			checkField(t, resource.ValidateAIConnection(resource.Metadata{OwnerRefs: tt.owner}, s), tt.field)
		})
	}
	var d resource.AIConnectionSpec
	if d.Context() != resource.DefaultAIContextTokens || d.Timeout() != 30*time.Minute {
		t.Errorf("defaults: %d, %v", d.Context(), d.Timeout())
	}
}

func TestAISettings(t *testing.T) {
	if got := resource.DefaultAISettingsSpec().Mask; got != (resource.AIMaskClasses{Emails: true, PublicIPs: true, Tokens: true}) {
		t.Errorf("default mask = %+v, want every class on", got)
	}
	if err := resource.ValidateAISettings(resource.Metadata{}, resource.AISettingsSpec{}); err != nil {
		t.Errorf("every class off: %v, want valid", err)
	}
	owned := resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}}
	if err := resource.ValidateAISettings(owned, resource.DefaultAISettingsSpec()); err == nil {
		t.Error("owned settings: valid, want refused")
	}
}
