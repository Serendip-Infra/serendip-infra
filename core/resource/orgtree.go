package resource

const (
	KindOrganization Kind = "Organization"
	KindTeam         Kind = "Team"
	KindProject      Kind = "Project"
	KindEnvironment  Kind = "Environment"
)

// OrganizationSpec has no fields yet -- Organization is purely a top-level
// tenant boundary (docs/architecture/resource-model.md); grouping happens
// via OwnerRefs from child resources, not fields here.
type OrganizationSpec struct{}

type OrganizationStatus struct {
	Status
}

type Organization = Resource[OrganizationSpec, OrganizationStatus]

// TeamSpec has no fields yet. Teams group humans and RBAC bindings per
// resource-model.md, but RBAC enforcement is out of spec 001's scope
// (constitution rule 2 fields are reserved for a future spec, not modeled
// here to avoid inventing an RBAC shape prematurely).
type TeamSpec struct{}

type TeamStatus struct {
	Status
}

type Team = Resource[TeamSpec, TeamStatus]

// ProjectSpec: a Project groups related Applications and Environments,
// through OwnerRefs (resource-model.md; an Azure subscription, plan 020
// decision 2). Pipeline is the order releases move through its
// Environments; empty means a single stage.
type ProjectSpec struct {
	Pipeline Pipeline `json:"pipeline,omitzero"`
}

type ProjectStatus struct {
	Status
}

type Project = Resource[ProjectSpec, ProjectStatus]

// EnvironmentSpec carries the Environment's own capability configuration
// (resource-model.md: "this Environment's Database is HA, that one
// isn't"), keyed by capability name (see core/resource/capability.go),
// valued by the provider name to use for that capability in this
// Environment. An empty/missing entry means "use the capability's
// registry default."
type EnvironmentSpec struct {
	CapabilityOverrides map[string]string `json:"capabilityOverrides,omitempty"`
	// Production says real users depend on it. A person says so: the
	// server never guesses it from the name. It changes what's shown and that
	// its apps' addresses don't name it, not what's allowed.
	Production bool `json:"production,omitempty"`
	// Terminals says that people may open a terminal in what runs here
	// (spec 035). Turning it on takes an Owner, turning it off an ordinary
	// write, so a client that leaves it out turns it off, never on.
	Terminals bool `json:"terminals,omitempty"`
}

// AvailabilityLevel is the honest, never-silently-upgraded description of
// what failure protection an Environment actually has (constitution rule
// 6). The server sets it (spec 031 T023, the Environment reconciler), with
// its reason in the EnvironmentConditionHighlyAvailable condition; a
// client's value is ignored.
type AvailabilityLevel string

// EnvironmentConditionHighlyAvailable says whether the Environment
// survives losing a machine, and why not (spec 031 plan decision 14).
const EnvironmentConditionHighlyAvailable = "HighlyAvailable"

const (
	AvailabilitySingleInstance AvailabilityLevel = "single-instance"
	AvailabilityHA             AvailabilityLevel = "ha"
)

type EnvironmentStatus struct {
	Status
	Availability AvailabilityLevel `json:"availability,omitempty"`
}

type Environment = Resource[EnvironmentSpec, EnvironmentStatus]
