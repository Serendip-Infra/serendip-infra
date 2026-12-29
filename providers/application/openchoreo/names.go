package openchoreo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Names keeps the names given to Serendip's resources on the platform, once
// each and for good (spec 035 item 51).
type Names interface {
	// Of is the name given to the resource, "" when it has none.
	Of(id string) string
	// Give names the resource after itself, unless it has a name, is from
	// before names were given, or is gone. word starts a name that can't
	// start by itself, and the name has at most longest characters.
	Give(ctx context.Context, id, word string, longest int) error
}

// How long the names given may be. The platform joins a Component's and an
// Environment's, and that must stay within 49 characters: it adds its own
// ending, and a label holds 63. In the data-plane namespace's name it cuts
// the Project's to 13 and the Environment's to 12.
const (
	longestComponent   = 28
	longestEnvironment = 20
	longestProject     = 24
)

// objectNames are the platform names of Serendip's Applications, Components
// and Environments: the one given, else the one derived from the ID. A
// deleted resource keeps its given name, so a delete, which only has the
// ID, finds what was made. The zero value derives them all.
type objectNames struct{ given Names }

func (n objectNames) or(id, derived string) string {
	if n.given != nil {
		if name := n.given.Of(id); name != "" {
			return name
		}
	}
	return derived
}

func (n objectNames) projectName(appID string) string { return n.or(appID, projectName(appID)) }

func (n objectNames) componentName(compID string) string { return n.or(compID, componentName(compID)) }

func (n objectNames) environmentObjectName(envID string) string {
	return n.or(envID, environmentObjectName(envID))
}

// projectEnvBindingName is the ProjectReleaseBinding giving an
// Application's project its data-plane namespace in one Environment.
func (n objectNames) projectEnvBindingName(project, envID string) string {
	return project + "-" + n.environmentObjectName(envID)
}

// deploymentBindingName is the ReleaseBinding running a Component in one
// Environment: a Serendip Deployment.
func (n objectNames) deploymentBindingName(compID, envID string) string {
	return n.componentName(compID) + "-" + n.environmentObjectName(envID)
}

// releaseObjectName names a release after its content, so creating the
// same release twice is a no-op.
func (n objectNames) releaseObjectName(compID string, content []byte) string {
	return n.componentName(compID) + "-" + shortHash(string(content))
}

// The give functions come before anything that writes an object of that
// name, or one that refers to it: a name given later would make a second.

func (n objectNames) giveProject(ctx context.Context, appID string) error {
	return n.give(ctx, appID, "group", longestProject)
}

func (n objectNames) giveEnvironment(ctx context.Context, envID string) error {
	return n.give(ctx, envID, "env", longestEnvironment)
}

// giveComponent names comp, and the Components it calls.
func (n objectNames) giveComponent(ctx context.Context, comp resource.Component) error {
	if err := n.give(ctx, comp.Metadata.ID, "app", longestComponent); err != nil {
		return err
	}
	for _, d := range comp.Spec.Dependencies {
		if err := n.give(ctx, d.Component, "app", longestComponent); err != nil {
			return err
		}
	}
	return nil
}

func (n objectNames) give(ctx context.Context, id, word string, longest int) error {
	if n.given == nil {
		return nil
	}
	return n.given.Give(ctx, id, word, longest)
}

// UseNames makes the platform's objects carry the names n gives.
func (p *Provider) UseNames(n Names) *Provider {
	p.objectNames = objectNames{given: n}
	return p
}

// The derived names: a short hash of the resource's ID. Everything from
// before names were given has these, and keeps them.
const nameHashLen = 10

// environmentName is the single Environment every Project/Component is
// bound to (specs/011-application-platform-capability/plan.md decision 5).
const environmentName = "development"

func shortHash(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])[:nameHashLen]
}

func projectName(appID string) string { return "app-" + shortHash(appID) }

func componentName(compID string) string { return "cmp-" + shortHash(compID) }

func projectReleaseBindingName(appID string) string {
	return projectName(appID) + "-" + environmentName
}

// releaseBindingName is the name OpenChoreo's Component controller gives
// the ReleaseBinding it creates under autoDeploy: {component}-{env}.
func releaseBindingName(compID string) string {
	return componentName(compID) + "-" + environmentName
}

// Labels identifying which Serendip resource an object realises. Purely
// for operators reading kubectl output; nothing reads them back.
const (
	labelSerendipID   = "serendip.dev/id"
	labelSerendipName = "serendip.dev/name"
)

func serendipLabels(id, name string) map[string]string {
	labels := map[string]string{labelSerendipID: id}
	if name != "" {
		labels[labelSerendipName] = name
	}
	return labels
}

// Names for Environments, pipelines, deployments and releases (spec 020),
// derived from Serendip IDs like the others. OpenChoreo shortens the
// data-plane namespace it derives from project and environment names
// itself (T001 spike), so these only need to be valid object names.

// environmentObjectName is the OpenChoreo Environment for a Serendip
// Environment.
func environmentObjectName(envID string) string { return "env-" + shortHash(envID) }

// pipelineName is the DeploymentPipeline for a Serendip Project.
func pipelineName(projectID string) string { return "pl-" + shortHash(projectID) }
