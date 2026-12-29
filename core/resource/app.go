package resource

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
)

const (
	KindApplication Kind = "Application"
	KindComponent   Kind = "Component"
)

// ApplicationSpec is the grouping a developer thinks in terms of
// (resource-model.md); its Components (owned via OwnerRefs) carry the
// actual deployable detail.
type ApplicationSpec struct {
	// CreatedFrom is set by the server when the Application was made from
	// a template (spec 027); clients can't set or change it.
	CreatedFrom *TemplateOrigin `json:"createdFrom,omitempty"`
}

type ApplicationStatus struct {
	Status
}

type Application = Resource[ApplicationSpec, ApplicationStatus]

// ComponentSpec describes one container image as a deployable workload.
// It has exactly one of Image, already pullable, and Source, which is
// built into an image (spec 022; ValidateComponentSource). A Component's
// runs-on and depends-on
// relationships (resource-model.md "Relationships") are declared through
// Metadata.Relationships on the envelope, not through Spec fields
// (specs/001-resource-model/plan.md).
type ComponentSpec struct {
	Image string `json:"image"`
	// Source is where the image is built from, when there's no Image.
	Source *ComponentSource  `json:"source,omitempty"`
	Ports  []ComponentPort   `json:"ports,omitempty"`
	Env    map[string]string `json:"env,omitempty"`
	// Dependencies are the other Components this one calls (spec 020).
	// Each becomes a depends-on edge, and the platform puts the target's
	// address in an environment variable.
	Dependencies []ComponentDependency `json:"dependencies,omitempty"`
	// SecretEnv sets variables from Secrets' values (spec 026). Each named
	// Secret becomes a depends-on edge. Unlike Env, it isn't part of a
	// release: every Deployment uses the current list.
	SecretEnv []ComponentSecretEnv `json:"secretEnv,omitempty"`
	// SecretFiles mounts Secrets' keys as files (spec 036), read through
	// each Deployment's own identity. Like SecretEnv it isn't part of a
	// release, and each named Secret becomes a depends-on edge.
	SecretFiles *SecretFiles `json:"secretFiles,omitempty"`
	// Volumes is the storage the Component keeps files in (spec 032), one
	// Volume for each Environment it's deployed to. Like SecretFiles it
	// isn't part of a release. With one, it runs a single replica.
	Volumes []ComponentVolume `json:"volumes,omitempty"`
	// CreatedFrom is set by the server when the Component was made from a
	// template (spec 027); clients can't set or change it. The provider
	// doesn't map it, so it never changes a release.
	CreatedFrom *TemplateOrigin `json:"createdFrom,omitempty"`
}

// ComponentKey is a Component's unique key in the store: its
// Application and its name, so two Components of one Application can't
// share a name (bug #399). A Component without an Application has no key.
func ComponentKey(c Resource[ComponentSpec, ComponentStatus]) string {
	for _, o := range c.Metadata.OwnerRefs {
		if o.Kind == KindApplication && o.ID != "" && c.Metadata.Name != "" {
			return o.ID + "/" + c.Metadata.Name
		}
	}
	return ""
}

// ComponentDependency is one call to another Component's port: Env names
// the variable that receives its address.
type ComponentDependency struct {
	Component string `json:"component"`
	Port      string `json:"port"`
	Env       string `json:"env"`
}

// MaxComponentDependencies is the platform's limit on one workload's
// dependencies.
const MaxComponentDependencies = 50

// ValidateComponentDependencies checks a Component's dependencies on
// their own: whether each target exists, shares the Application and has
// the port is decided where Components are known. self is the Component's
// own ID ("" on create).
func ValidateComponentDependencies(self string, s ComponentSpec) error {
	if len(s.Dependencies) > MaxComponentDependencies {
		return fmt.Errorf("%w: dependencies: at most %d", ErrValidation, MaxComponentDependencies)
	}
	envs := map[string]bool{}
	calls := map[[2]string]bool{}
	for i, d := range s.Dependencies {
		at := fmt.Sprintf("dependencies[%d]", i)
		switch {
		case d.Component == "" || !idRE.MatchString(d.Component) || d.Component == "." || d.Component == "..":
			return fmt.Errorf("%w: %s.component: a Component ID is required", ErrValidation, at)
		case self != "" && d.Component == self:
			return fmt.Errorf("%w: %s.component: a Component can't depend on itself", ErrValidation, at)
		case len(d.Port) > 63 || !dnsLabelRE.MatchString(d.Port):
			return fmt.Errorf("%w: %s.port: the name of one of the target's ports", ErrValidation, at)
		case !envNameRE.MatchString(d.Env):
			return fmt.Errorf("%w: %s.env: %q isn't a variable name", ErrValidation, at, d.Env)
		case envs[d.Env]:
			return fmt.Errorf("%w: %s.env: %s is already used by another dependency", ErrValidation, at, d.Env)
		case calls[[2]string{d.Component, d.Port}]:
			return fmt.Errorf("%w: %s: this port is already a dependency", ErrValidation, at)
		}
		if _, clash := s.Env[d.Env]; clash {
			return fmt.Errorf("%w: %s.env: %s is also set in env", ErrValidation, at, d.Env)
		}
		envs[d.Env], calls[[2]string{d.Component, d.Port}] = true, true
	}
	return nil
}

// ComponentRelationships replaces rels' depends-on edges to Components
// with the ones s's dependencies declare, and its edges to Secrets with
// the ones s's secret variables name, keeping any others: the server owns
// those edges.
func ComponentRelationships(rels []Relationship, s ComponentSpec) []Relationship {
	var out []Relationship
	for _, r := range rels {
		if r.Type != EdgeDependsOn || r.TargetKind != KindComponent {
			out = append(out, r)
		}
	}
	seen := map[string]bool{}
	for _, d := range s.Dependencies {
		if !seen[d.Component] {
			seen[d.Component] = true
			out = append(out, Relationship{Type: EdgeDependsOn, TargetKind: KindComponent, TargetID: d.Component})
		}
	}
	return secretEdges(out, s.SecretEnv, s.SecretFiles)
}

// ComponentPort is one port the Component's container listens on. Name
// is a DNS label identifying the port within its Component. Expose makes
// the port reachable from outside the cluster through the platform's
// shared gateway, served as HTTP. Port 0, on one port of a Component built
// from source, is the port the built image says it listens on (spec 035
// T041).
type ComponentPort struct {
	Name   string `json:"name"`
	Port   int32  `json:"port"`
	Expose bool   `json:"expose,omitempty"`
}

// ComponentStatus.Endpoints lists the external address of each exposed
// port, populated only once that address is actually serving.
type ComponentStatus struct {
	Status
	Endpoints []ComponentEndpointStatus `json:"endpoints,omitempty"`
	// Image is the built image a source Component runs: its newest
	// successful build of its current source (spec 022). Empty for an
	// image Component, and until the first build succeeds.
	Image string `json:"image,omitempty"`
	// ImagePort is the port that image says it listens on (its EXPOSE); 0
	// when it doesn't say, or was built before that was read.
	ImagePort int32 `json:"imagePort,omitempty"`
}

// DefaultImagePort is what a port of 0 means for an image that doesn't say
// where it listens, the usual one for web apps in containers.
const DefaultImagePort = 8080

// RunPorts are c's ports with their numbers: a port of 0 takes the built
// image's.
func RunPorts(c Component) []ComponentPort {
	out := slices.Clone(c.Spec.Ports)
	for i := range out {
		if out[i].Port == 0 {
			out[i].Port = cmp.Or(c.Status.ImagePort, DefaultImagePort)
		}
	}
	return out
}

// ComponentEndpointStatus is where one exposed port can be reached from
// outside the cluster. Name matches the ComponentPort's Name.
type ComponentEndpointStatus struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type Component = Resource[ComponentSpec, ComponentStatus]

// imageRE is an image reference's character set (registry, with a
// bracketed IPv6 host, path, tag and digest, whose algorithm may use
// '+'): no spaces, quotes or control characters.
var imageRE = regexp.MustCompile(`^[A-Za-z0-9\[][A-Za-z0-9._/:@+\[\]-]*$`)

const maxImageLen = 512

// ValidateComponentImage checks an image reference's form; whether it
// can be pulled is the platform's to find out. An empty image is
// ValidateComponentSource's concern.
func ValidateComponentImage(s ComponentSpec) error {
	if s.Image == "" {
		return nil
	}
	if len(s.Image) > maxImageLen || !imageRE.MatchString(s.Image) {
		return fmt.Errorf("%w: image: %q isn't an image reference (letters, digits and . _ / : @ + - [ ], at most %d)", ErrValidation, s.Image, maxImageLen)
	}
	return nil
}

// ValidateComponentPorts checks a Component's ports on their own: each
// name a DNS label used once, each number 1 to 65535. One port of a
// Component built from source may be 0: the image's own.
func ValidateComponentPorts(s ComponentSpec) error {
	seen := make(map[string]bool, len(s.Ports))
	fromImage := false
	for i, p := range s.Ports {
		if p.Port == 0 && s.Source != nil && !fromImage {
			fromImage = true
			p.Port = DefaultImagePort // the name is still checked
		}
		switch {
		case len(p.Name) > 63 || !dnsLabelRE.MatchString(p.Name):
			return fmt.Errorf("%w: ports[%d].name %q must be a DNS label (lower-case letters, digits and '-', at most 63)", ErrValidation, i, p.Name)
		case p.Port < 1 || p.Port > 65535:
			return fmt.Errorf("%w: ports[%d].port %d must be between 1 and 65535", ErrValidation, i, p.Port)
		case seen[p.Name]:
			return fmt.Errorf("%w: ports[%d].name %q is used twice", ErrValidation, i, p.Name)
		}
		seen[p.Name] = true
	}
	return nil
}
