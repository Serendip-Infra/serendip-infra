package resource

import "encoding/json"

const (
	KindCapability       Kind = "Capability"
	KindProvider         Kind = "Provider"
	KindProviderInstance Kind = "ProviderInstance"
)

// CapabilitySpec is the capability declaration described in
// docs/architecture/capability-model.md's "Capability spec format":
// what capability this is, whether a fresh install can run without it,
// which providers are registered for it, and which one is the default.
type CapabilitySpec struct {
	Required  bool     `json:"required"`
	Providers []string `json:"providers,omitempty"` // registered provider names for this capability
	Default   string   `json:"default,omitempty"`   // provider name a fresh install picks absent user choice
	// Title is the capability's name for people, such as "Sign-in".
	Title string `json:"title,omitempty"`
	// Recommendation says why Default is recommended, shown beside it in
	// setup (spec 033).
	Recommendation string `json:"recommendation,omitempty"`
	// ChosenAt is when the provider is chosen: ChosenAtSetup, or
	// ChosenAtBootstrap when it's fixed before Serendip starts (the
	// cluster and its network), so setup shows what it finds.
	ChosenAt string `json:"chosenAt,omitempty"`
}

// When a capability's provider is chosen (CapabilitySpec.ChosenAt).
const (
	ChosenAtSetup     = "setup"
	ChosenAtBootstrap = "bootstrap"
)

// A provider's availability (ProviderSpec.Availability). Empty means
// built: a provider registered through the API has code behind it.
const (
	AvailabilityBuilt    = "built"
	AvailabilityPlanned  = "planned"
	AvailabilityRejected = "rejected"
)

type CapabilityStatus struct {
	Status
}

type Capability = Resource[CapabilitySpec, CapabilityStatus]

// ResourceRequirements is a provider's declared resource footprint on
// reference hardware, used by the topology planner and installer
// (docs/architecture/provider-model.md "Registration"). Nothing verifies
// these numbers in spec 001 -- that's a benchmark/reconciliation concern.
type ResourceRequirements struct {
	RSSBytes      int64 `json:"rssBytes,omitempty"`
	CPUMilliCores int64 `json:"cpuMilliCores,omitempty"`
}

// HealthCheckContract describes how the reconciliation engine (spec 003)
// should check whether this provider is alive. Stored as data only in
// spec 001 -- nothing executes it yet (provider-model.md "Lifecycle").
type HealthCheckContract struct {
	Kind   string            `json:"kind,omitempty"` // interpreted by the reconciliation engine, not here
	Config map[string]string `json:"config,omitempty"`
}

// ProviderSpec is a provider's registration descriptor
// (docs/architecture/provider-model.md "Registration"): which
// capabilities it implements, its resource requirements, and its health
// check contract.
type ProviderSpec struct {
	Capabilities         []string             `json:"capabilities,omitempty"`
	ResourceRequirements ResourceRequirements `json:"resourceRequirements,omitzero"`
	HealthCheck          HealthCheckContract  `json:"healthCheck,omitzero"`
	// Summary is one line for people: what the provider is.
	Summary string `json:"summary,omitempty"`
	// Availability is AvailabilityBuilt (or empty), AvailabilityPlanned
	// (shown, can't be chosen yet) or AvailabilityRejected (shown with
	// Reason, never chosen).
	Availability string `json:"availability,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// Choosable says whether the provider can be a capability's default.
func (p ProviderSpec) Choosable() bool {
	return p.Availability == "" || p.Availability == AvailabilityBuilt
}

type ProviderStatus struct {
	Status
}

type Provider = Resource[ProviderSpec, ProviderStatus]

// ProviderInstanceSpec binds a registered Provider to a specific
// Capability within a specific Environment -- "this Environment uses this
// Provider for this Capability" (capability-model.md, resource-model.md).
type ProviderInstanceSpec struct {
	CapabilityID  string            `json:"capabilityId,omitempty"`
	ProviderID    string            `json:"providerId,omitempty"`
	EnvironmentID string            `json:"environmentId,omitempty"`
	Config        map[string]string `json:"config,omitempty"`
	// Settings are a package's own settings (spec 036 plan decision 6:
	// the secret-files package's refresh), a JSON object whose shape the
	// package defines and checks. Empty means its defaults. A package that
	// takes none refuses any.
	Settings json.RawMessage `json:"settings,omitempty"`
}

// ProviderInstanceKey is what makes a ProviderInstance unique: one per
// capability per Environment (one per capability for packages, which have
// none). The store enforces it on Create (specs/022-builds plan decision
// 9); "" means no key. Migration 0009 computes the same key.
func ProviderInstanceKey(s ProviderInstanceSpec) string {
	if s.CapabilityID == "" {
		return ""
	}
	return s.CapabilityID + "/" + s.EnvironmentID
}

type ProviderInstanceStatus struct {
	Status
	// Applied fingerprints what the package's last full install applied,
	// so a resync with nothing changed can skip it (specs/022-builds plan
	// decision 8). Written with the Ready condition.
	Applied string `json:"applied,omitempty"`
}

type ProviderInstance = Resource[ProviderInstanceSpec, ProviderInstanceStatus]
