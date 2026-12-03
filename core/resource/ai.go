package resource

import (
	"fmt"
	"net/url"
	"time"
)

// KindAIConnection is the built-in runner's connection to an
// OpenAI-compatible chat endpoint (spec 029, plan decision 8): a singleton
// at "/", served at /v1/ai/connection. Azure's analogue is an Azure OpenAI
// connection on an AI Foundry hub.
const KindAIConnection Kind = "AIConnection"

// Connection sources.
const (
	AISourceManual  = "manual"
	AISourcePackage = "package"
)

// Defaults and bounds.
const (
	DefaultAIContextTokens  = 16384
	MinAIContextTokens      = 2048
	MaxAIContextTokens      = 1 << 20
	DefaultAITimeoutMinutes = 30
	MaxAITimeoutMinutes     = 240
	maxAIModelLen           = 256
	maxAIBaseURLLen         = 2048
)

// AIConnectionSpec is what an Owner at "/" sets.
type AIConnectionSpec struct {
	Enabled bool   `json:"enabled"`
	BaseURL string `json:"baseURL,omitempty"`
	Model   string `json:"model,omitempty"`
	// APIKeySecret is a Secret's ID; its value is read through the
	// Secrets capability and never returned.
	APIKeySecret   string `json:"apiKeySecret,omitempty"`
	ContextTokens  int    `json:"contextTokens,omitempty"`
	TimeoutMinutes int    `json:"timeoutMinutes,omitempty"`
	// Source is manual, or package when the local-model package set it.
	Source string `json:"source,omitempty"`
}

// Context is the context size, defaulted.
func (s AIConnectionSpec) Context() int {
	if s.ContextTokens <= 0 {
		return DefaultAIContextTokens
	}
	return s.ContextTokens
}

// Timeout is one job's deadline, defaulted.
func (s AIConnectionSpec) Timeout() time.Duration {
	m := s.TimeoutMinutes
	if m <= 0 {
		m = DefaultAITimeoutMinutes
	}
	return time.Duration(m) * time.Minute
}

// AIConnectionTest is the last connection test's answer.
type AIConnectionTest struct {
	At        time.Time `json:"at"`
	LatencyMS int64     `json:"latencyMs"`
	ToolCalls bool      `json:"toolCalls"`
	Error     string    `json:"error,omitempty"`
}

// AIConnectionStatus is the server's.
type AIConnectionStatus struct {
	Status
	LastTest *AIConnectionTest `json:"lastTest,omitempty"`
}

type AIConnection = Resource[AIConnectionSpec, AIConnectionStatus]

// ValidateAIConnection checks the connection: owned by nothing (it's at
// "/"); when enabled, an http(s) base URL and a model.
func ValidateAIConnection(m Metadata, s AIConnectionSpec) error {
	var errs FieldErrors
	if len(m.OwnerRefs) != 0 {
		errs = append(errs, FieldError{"metadata.ownerRefs", "the AI connection is at /, owned by nothing"})
	}
	if s.BaseURL != "" || s.Enabled {
		u, err := url.Parse(s.BaseURL)
		switch {
		case s.BaseURL == "":
			errs = append(errs, FieldError{"baseURL", "required when enabled"})
		case len(s.BaseURL) > maxAIBaseURLLen || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
			errs = append(errs, FieldError{"baseURL", "an absolute http or https URL"})
		case u.User != nil:
			errs = append(errs, FieldError{"baseURL", "no credentials in the URL; use apiKeySecret"})
		case u.RawQuery != "" || u.Fragment != "":
			errs = append(errs, FieldError{"baseURL", "no query or fragment"})
		}
	}
	switch {
	case s.Enabled && s.Model == "":
		errs = append(errs, FieldError{"model", "required when enabled"})
	default:
		incidentText("model", s.Model, maxAIModelLen, false, &errs)
	}
	if s.APIKeySecret != "" && !validRefID(s.APIKeySecret) {
		errs = append(errs, FieldError{"apiKeySecret", "a Secret's ID"})
	}
	if s.ContextTokens != 0 && (s.ContextTokens < MinAIContextTokens || s.ContextTokens > MaxAIContextTokens) {
		errs = append(errs, FieldError{"contextTokens", fmt.Sprintf("%d to %d (0 is the default, %d)", MinAIContextTokens, MaxAIContextTokens, DefaultAIContextTokens)})
	}
	if s.TimeoutMinutes < 0 || s.TimeoutMinutes > MaxAITimeoutMinutes {
		errs = append(errs, FieldError{"timeoutMinutes", fmt.Sprintf("1 to %d (0 is the default, %d)", MaxAITimeoutMinutes, DefaultAITimeoutMinutes)})
	}
	switch s.Source {
	case "", AISourceManual, AISourcePackage:
	default:
		errs = append(errs, FieldError{"source", "manual or package"})
	}
	return orNil(errs)
}

// KindAISettings is the install's AI settings (spec 029, plan decision
// 19): a singleton at "/", served at /v1/ai/settings. It holds the
// masking classes applied before anything reaches a runner, besides
// Secret values, which have no switch. Azure's analogue is a data
// collection rule's ingestion-time transformation.
const KindAISettings Kind = "AISettings"

// AIMaskClasses says which classes are masked. Each is on unless an
// Owner at "/" turns it off.
type AIMaskClasses struct {
	Emails    bool `json:"emails"`
	PublicIPs bool `json:"publicIPs"`
	Tokens    bool `json:"tokens"`
}

// AllAIMaskClasses is every class on: the default, and what a missing
// settings record means.
func AllAIMaskClasses() AIMaskClasses {
	return AIMaskClasses{Emails: true, PublicIPs: true, Tokens: true}
}

// AISettingsSpec is what an Owner at "/" sets.
type AISettingsSpec struct {
	Mask AIMaskClasses `json:"mask"`
}

// DefaultAISettingsSpec is the settings before anyone sets them.
func DefaultAISettingsSpec() AISettingsSpec {
	return AISettingsSpec{Mask: AllAIMaskClasses()}
}

// AISettingsStatus is the server's.
type AISettingsStatus struct {
	Status
}

type AISettings = Resource[AISettingsSpec, AISettingsStatus]

// ValidateAISettings checks the settings: owned by nothing (they're at
// "/").
func ValidateAISettings(m Metadata, _ AISettingsSpec) error {
	if len(m.OwnerRefs) != 0 {
		return FieldErrors{{"metadata.ownerRefs", "the AI settings are at /, owned by nothing"}}
	}
	return nil
}
