package reconcile

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The Application Platform capability beyond running Components in one
// place (specs/020-openchoreo-console-features): Environments and their
// promotion order, releases, Deployments, the runtime view, and
// configuration schemas. Each is its own interface, so a provider offers
// what it can and the API reports the rest as unavailable. They speak in
// Serendip's terms; no platform's names appear here (constitution 1).

// Release is one immutable snapshot of a Component's workload that can be
// deployed. Names are the platform's.
type Release struct {
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	// Image is the container image the release runs, when the platform
	// says.
	Image string `json:"image,omitempty"`
}

// DeploymentObservation is what the platform reports for a Deployment.
type DeploymentObservation struct {
	// Release is the release actually running.
	Release   string
	Ready     bool
	Reason    string
	Message   string
	Endpoints []resource.ComponentEndpointStatus
	// Image is the container image Release runs, when the platform says:
	// the delivery tracker finds the build that made it (spec 030).
	Image string
	// Failure is a pod-level reason the rollout is failing, filled by the
	// provider only when not Ready, and only from the pods of the release
	// being rolled out (specs/030 plan decision 14): ImagePullBackOff,
	// ErrImagePull, CrashLoopBackOff, Unschedulable,
	// CreateContainerConfigError, OOMKilled, or DeployFailed (the
	// platform's). Read only by the delivery tracker: it never changes
	// Ready, Reason or Message.
	Failure string
	// FailureSince is when the newest pod showing Failure was created;
	// zero for a failure that isn't a pod's (DeployFailed, which the
	// platform reports for the binding's current generation). Right after
	// a write, the newest ReplicaSet can still be the previous rollout's,
	// so the tracker counts a pod's failure only from a pod created at or
	// after the deploy it would mark.
	FailureSince time.Time
	// RolloutPending is set by the provider when it reports Ready but the
	// platform hasn't finished rolling out the current spec: right after
	// a write the platform can still report the previous rollout's Ready.
	// Read only by the delivery tracker, which counts a Ready only once
	// it's this rollout's; it never changes Ready, Reason or Message.
	RolloutPending bool

	// Set by the reconciler, not the provider: whether secret variables
	// were resolved on this pass at all (when not, status keeps what it
	// had), the SecretEnvDelivered condition, and the version the platform
	// holds after the pass.
	secretEnvResolved bool
	secretEnv         *resource.Condition
	secretEnvVersion  string
}

// DeploymentProvider runs Components in Environments.
type DeploymentProvider interface {
	// EnsureEnvironment makes env exist on the platform.
	EnsureEnvironment(ctx context.Context, env resource.Environment) error
	// DeleteEnvironment removes it. The API refuses while Deployments
	// remain.
	DeleteEnvironment(ctx context.Context, env resource.Environment) error
	// EnsurePipeline makes project's promotion order exist on the platform
	// (the platform doesn't enforce it; Serendip does).
	EnsurePipeline(ctx context.Context, project resource.Project) error
	// DeletePipeline removes a deleted Project's promotion order.
	DeletePipeline(ctx context.Context, projectID string) error
	// Releases lists comp's releases, newest first.
	Releases(ctx context.Context, comp resource.Component) ([]Release, error)
	// CreateRelease snapshots comp's current workload as a release.
	CreateRelease(ctx context.Context, comp resource.Component) (Release, error)
	// Deploy makes d run: comp, of app, in env, with d's release and
	// overrides. It's the same call for a first deploy, a promotion and a
	// rollback. secretEnvVersion names the secret variables the workload
	// is given (SecretEnvProvider), "" for none; a changed version makes
	// the workload pick them up again (spec 026).
	Deploy(ctx context.Context, app resource.Application, comp resource.Component, env resource.Environment, d resource.Deployment, secretEnvVersion string) (DeploymentObservation, error)
	// Undeploy stops d running. Only its ID and spec are needed, since the
	// Serendip record, and its Environment's, may already be gone.
	Undeploy(ctx context.Context, d resource.Deployment) error
}

// RuntimeObject is one object a Deployment runs as on the platform.
type RuntimeObject struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Health is the platform's summary: Healthy, Progressing, Degraded,
	// Suspended or Unknown.
	Health  string `json:"health"`
	Message string `json:"message,omitempty"`
}

// RuntimeEvent is a recent event about one of those objects.
type RuntimeEvent struct {
	Time       time.Time `json:"time"`
	Type       string    `json:"type"` // Normal or Warning
	Reason     string    `json:"reason"`
	Message    string    `json:"message"`
	ObjectKind string    `json:"objectKind"`
	ObjectName string    `json:"objectName"`
	Count      int       `json:"count,omitempty"`
}

// LogOptions select a Deployment's logs.
type LogOptions struct {
	// Follow keeps the stream open for new lines until ctx ends.
	Follow bool
	// TailLines is how many recent lines to start with; zero means a
	// provider default.
	TailLines int
	// Since limits lines to those newer than now minus Since.
	Since time.Duration
	// Previous reads the previous instance of a restarted container.
	Previous bool
}

// LogLine is one line of a Deployment's logs.
type LogLine struct {
	Time time.Time `json:"time"`
	// Instance is which running copy of the workload wrote it.
	Instance string `json:"instance"`
	Line     string `json:"line"`
}

// LogStream yields log lines until it ends or is closed.
type LogStream interface {
	// Next returns the next line, or io.EOF when the stream ends.
	Next() (LogLine, error)
	io.Closer
}

// RuntimeProvider reads what a Deployment is running.
type RuntimeProvider interface {
	RuntimeObjects(ctx context.Context, d resource.Deployment, env resource.Environment) ([]RuntimeObject, error)
	Events(ctx context.Context, d resource.Deployment, env resource.Environment, since time.Time) ([]RuntimeEvent, error)
	Logs(ctx context.Context, d resource.Deployment, env resource.Environment, opts LogOptions) (LogStream, error)
}

// ConfigSchemas are the JSON Schemas for what can be configured on a
// Component: its per-environment configuration (DeploymentOverrides.Config)
// and each trait's (DeploymentOverrides.Traits), by trait instance name.
type ConfigSchemas struct {
	Environment json.RawMessage            `json:"environment,omitempty"`
	Traits      map[string]json.RawMessage `json:"traits,omitempty"`
}

// ConfigSchemaProvider reports what can be configured on a Component.
type ConfigSchemaProvider interface {
	ConfigSchemas(ctx context.Context, comp resource.Component) (ConfigSchemas, error)
}

// PlatformView is the read-only description of the platform: where
// workloads run, and the kinds of Component and trait available.
type PlatformView struct {
	Runtimes       []PlatformRuntime   `json:"runtimes"`
	ComponentTypes []PlatformComponent `json:"componentTypes"`
	Traits         []PlatformComponent `json:"traits"`
}

// PlatformRuntime is a place workloads run.
type PlatformRuntime struct {
	Name    string `json:"name"`
	Ready   bool   `json:"ready"`
	Message string `json:"message,omitempty"`
}

// PlatformComponent is a component type or trait, with its schemas.
type PlatformComponent struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Environment json.RawMessage `json:"environment,omitempty"`
	// AllowedTraits names the traits a component type lets Components
	// add (component types only).
	AllowedTraits []string `json:"allowedTraits,omitempty"`
}

// PlatformViewProvider describes the platform.
type PlatformViewProvider interface {
	Platform(ctx context.Context) (PlatformView, error)
}
