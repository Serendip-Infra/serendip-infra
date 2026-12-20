package main

import (
	"context"
	"database/sql"
	"log"
	"slices"
	"sync/atomic"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/providers/ai/llamacpp"
	buildplane "github.com/serendip-infra/serendip-infra/providers/build/openchoreo"
	obsplane "github.com/serendip-infra/serendip-infra/providers/observability/openchoreo"
	"github.com/serendip-infra/serendip-infra/providers/secrets/openbao"
	"github.com/serendip-infra/serendip-infra/providers/storage/longhorn"
)

const (
	capBuild         = "build"
	capObservability = "observability"
	capTracing       = "tracing"
	// capSecretFiles is the secret-files package's capability, and the
	// package's name (spec 036 plan decision 6).
	capSecretFiles = "secretfiles"
	// capReplicatedStorage is the replicated storage package's capability,
	// and its name (spec 032 plan decision 14).
	capReplicatedStorage = "replicatedstorage"
)

// replicatedStorageRemoval is what removing that package loses.
const replicatedStorageRemoval = "It can't be removed while any volume is on replicated storage, unattached ones included: delete those first. " +
	"Volumes on local storage aren't touched. Each node keeps an empty /var/lib/longhorn directory."

// replicatedStoragePackage is the catalogue's entry for it. fits says why
// the cluster can't take it, such as having fewer than three nodes.
func replicatedStoragePackage(installer reconcile.PackageInstaller, fits func(context.Context) error) reconcile.Package {
	return reconcile.Package{
		Provider: capReplicatedStorage, Capability: capReplicatedStorage,
		Description: "Keeps 2 copies of a volume on different nodes (Longhorn), so an app with one can start again on another node when its own is lost. " +
			"Each volume chooses it; local storage stays the default",
		Installer:    installer,
		Requirements: longhorn.Requirements,
		Removal:      replicatedStorageRemoval,
		Fits:         fits,
		Users:        replicatedVolumes,
	}
}

// replicatedVolumes are that package's users: the Volumes on it, named
// "<volume> of <component> in <environment>".
func replicatedVolumes(ctx context.Context, q graph.Queryer) ([]reconcile.PackageUser, error) {
	users, err := sqlite.ReplicatedVolumes(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]reconcile.PackageUser, len(users))
	for i, u := range users {
		out[i] = reconcile.PackageUser{Kind: resource.KindVolume, ID: u.ID, Name: u.Name + " of " + u.ComponentName + " in " + u.EnvironmentName}
	}
	return out, nil
}

// packageInstalled reports whether a package for capability is installed,
// or being installed.
func packageInstalled(insts store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus], capability string) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		list, err := insts.List(ctx, store.ListOptions{})
		if err != nil {
			return false, err
		}
		return slices.ContainsFunc(list, func(i resource.ProviderInstance) bool { return i.Spec.CapabilityID == capability }), nil
	}
}

// linkSpeeds gives the package each machine's network speed, as its agent
// measured it.
func linkSpeeds(nodes store.Store[resource.NodeSpec, resource.NodeStatus]) longhorn.LinkSpeeds {
	return func(ctx context.Context) (map[string]int, error) {
		all, err := nodes.List(ctx, store.ListOptions{})
		if err != nil {
			return nil, err
		}
		out := map[string]int{}
		for _, n := range all {
			if n.Status.ClusterName != "" && n.Status.NetworkMbps > 0 {
				out[n.Status.ClusterName] = n.Status.NetworkMbps
			}
		}
		return out, nil
	}
}

// buildsRemoval is what removing the builds package loses (specs/022-builds
// plan decision 12), shown before the request to remove it.
const buildsRemoval = "Build history stays, but run logs and the stored images built from source are deleted. " +
	"Components running a built image keep running, but can't be rebuilt, or started on a node that doesn't have the image, until the package is back."

// observabilityRemoval is what removing the observability package loses
// (specs/023-observability plan decision 13, and specs/024-alerts spec
// IN 13 for alerting), shown before the request to
// remove it.
const observabilityRemoval = "All stored logs and metrics history are deleted. Recent logs and events on the Runtime tab keep working. " +
	"Finished builds' logs can no longer be read once their pods are gone. " +
	"Alert rules stop being evaluated and show as inactive, open Alerts are resolved as \"package removed\", " +
	"and the built-in disk rule goes with the package. Notification channels stay. " +
	"If the tracing package is installed, its trace collector is removed too and its traces are deleted with the logs; " +
	"it's set up again once this package is back."

// tracingRemoval is what removing the tracing package loses
// (specs/025-networking plan decision 10, RP-086).
const tracingRemoval = "All stored traces are deleted, which takes about a minute and a half. Logs and metrics stay. " +
	"Each Component sending traces restarts once, without the trace settings."

// secretFilesRemoval is what removing the secret-files package loses
// (spec 036 plan decision 6).
const secretFilesRemoval = "It can't be removed while any Deployment has secret files: remove those first. " +
	"It keeps no data. Pods that still mount secret files must stop before its removal finishes, " +
	"or they couldn't unmount them."

// observabilityDiskRule is the observability package's built-in rule
// (specs/024-alerts plan decision 4): stored data at 85% of its disk
// budget, sent to the platform's default channels.
var observabilityDiskRule = reconcile.BuiltInAlertRule{
	Name: "observability-disk",
	Spec: resource.AlertRuleSpec{
		Condition: resource.AlertCondition{Type: resource.ConditionTypePackageDisk, PackageDisk: &resource.PackageDiskCondition{PercentOfBudget: 85}},
		Severity:  resource.SeverityWarning,
		Summary:   "Stored logs and metrics are near the observability package's disk budget",
	},
}

// packageCatalogue is the optional packages this build offers (specs/020
// plan decision 5). builds installs the workflow plane (spec 022),
// observability the observability plane (spec 023) and tracing the trace
// collector (spec 025); each is nil when there's no cluster to install it
// on. The catalogue refuses any package without measured Requirements:
// builds' were measured in spec 022's T013, observability's in spec 023's
// T012, and tracing's in spec 025's T013.
//
// The local-model package (spec 029) is offered only where fits says the
// hardware takes it: a node with a GPU at the fitsUseful tier.
//
// The secret-files package (spec 036) has users: the Deployments with
// secret files, which hold off its removal.
func packageCatalogue(builds, observability, tracing, localModel, secretFiles reconcile.PackageInstaller, fits func(context.Context) error) reconcile.Catalogue {
	return reconcile.Catalogue{
		capSecretFiles: {
			Provider: capSecretFiles, Capability: capSecretFiles,
			Description: "Mounts Secret values as files in a Deployment's pods, read by the pod's node through the Deployment's identity, " +
				"and refreshes them when a value changes (the Secrets Store CSI driver and OpenBao's provider); no value is kept in the cluster",
			Installer:    secretFiles,
			Requirements: openbao.FilesRequirements,
			Removal:      secretFilesRemoval,
			Users:        secretFileUsers,
		},
		"llamacpp": {
			Provider: "llamacpp", Capability: capInference,
			Description:  "A local model (llama.cpp, Gemma 4 E4B) for the built-in AI runner; offered only on a node with a GPU",
			Installer:    localModel,
			Requirements: llamacpp.Requirements,
			Removal:      localModelRemoval,
			Fits:         fits,
		},
		"openchoreo-workflow-plane": {
			Provider: "openchoreo-workflow-plane", Capability: capBuild,
			Description:  "Builds container images from source in the cluster",
			Installer:    builds,
			Requirements: buildplane.Requirements,
			Removal:      buildsRemoval,
		},
		"openchoreo-observability-plane": {
			Provider: "openchoreo-observability-plane", Capability: capObservability,
			Description:  "Stored logs and metrics history; heavy on a 16 GB machine",
			Installer:    observability,
			Requirements: obsplane.Requirements,
			Removal:      observabilityRemoval,
			AlertRules:   []reconcile.BuiltInAlertRule{observabilityDiskRule},
		},
		"openchoreo-tracing": {
			Provider: "openchoreo-tracing", Capability: capTracing,
			Description:  "Traces Components send, kept in the observability package's store; needs that package",
			Installer:    tracing,
			Requirements: obsplane.TracingRequirements,
			Removal:      tracingRemoval,
		},
	}
}

// secretFileUsers are the secret-files package's users: the Deployments
// with secret files, named "<component> in <environment>" as the
// principals directory names them.
func secretFileUsers(ctx context.Context, q graph.Queryer) ([]reconcile.PackageUser, error) {
	users, err := sqlite.SecretFileUsers(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]reconcile.PackageUser, len(users))
	for i, u := range users {
		name := u.ComponentName
		if u.EnvironmentName != "" {
			name += " in " + u.EnvironmentName
		}
		if name == "" {
			name = u.DeploymentID
		}
		out[i] = reconcile.PackageUser{Kind: resource.KindDeployment, ID: u.DeploymentID, Name: name}
	}
	return out, nil
}

// secretFilesSupport is the secret-files package's state for the Deployment
// reconciler (spec 036 plan decision 5): installed while its
// ProviderInstance exists, ready with its Ready condition, and the refresh
// its settings give.
func secretFilesSupport(insts store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus]) reconcile.SecretFilesSupport {
	return func(ctx context.Context) (reconcile.SecretFilesState, error) {
		list, err := insts.List(ctx, store.ListOptions{})
		if err != nil {
			return reconcile.SecretFilesState{}, err
		}
		for _, i := range list {
			if i.Spec.CapabilityID != capSecretFiles {
				continue
			}
			ready := false
			for _, c := range i.Status.Conditions {
				ready = ready || (c.Type == "Ready" && c.Status == resource.ConditionTrue)
			}
			return reconcile.SecretFilesState{Installed: true, Ready: ready, Refresh: openbao.FileRefresh(i.Spec.Settings)}, nil
		}
		return reconcile.SecretFilesState{}, nil
	}
}

// observabilityPackage is the observability package's installer, with
// what cmd/serendipd adds around it (spec 025 T008):
//   - an install or check waits for the network layer's flow source, so
//     the log collector isn't applied without it and again with it;
//   - a removal removes the trace collector first, and holds the tracing
//     package's installs off until this package is installed again: the
//     collector writes to this package's store.
type observabilityPackage struct {
	*obsplane.Installer
	flowSource func(context.Context) error
	// removing is shared with tracingPackage.
	removing *atomic.Bool
	// removeTracing removes the trace collector, leaving the traces (the
	// store goes with this package); nil without one.
	removeTracing func(ctx context.Context) error
	// tracingOps serializes removeTracing with the tracing package's own
	// jobs: core's package jobs are per package, so they'd overlap.
	tracingOps *opLock
}

// opLock is a mutex whose Lock gives up when ctx ends.
type opLock struct{ ch chan struct{} }

func newOpLock() *opLock { return &opLock{ch: make(chan struct{}, 1)} }

func (l *opLock) lock(ctx context.Context) error {
	select {
	case l.ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l *opLock) unlock() { <-l.ch }

func (p *observabilityPackage) Install(ctx context.Context, inst resource.ProviderInstance) (reconcile.PackageState, error) {
	if err := p.flowSource(ctx); err != nil {
		return reconcile.PackageState{}, err
	}
	st, err := p.Installer.Install(ctx, inst)
	if err == nil {
		// Installed again, or on its way: tracing may go ahead, since its
		// own prerequisite waits for the store. One package's install and
		// removal never run at once (core's package jobs). The flag is in
		// memory: after a restart mid-removal it's set again only when the
		// removal is retried.
		p.removing.Store(false)
	}
	return st, err
}

func (p *observabilityPackage) Uninstall(ctx context.Context, instanceID string) error {
	p.removing.Store(true)
	if p.removeTracing != nil {
		// The tracing package's own instance (if any) stays; its install
		// waits while removing is set.
		if err := p.tracingOps.lock(ctx); err != nil {
			return err
		}
		err := p.removeTracing(ctx)
		p.tracingOps.unlock()
		if err != nil {
			return err
		}
	}
	return p.Installer.Uninstall(ctx, instanceID)
}

// tracingPackage is the tracing package's installer, with the trace
// endpoint the application provider gives workloads set while its
// ProviderInstance exists (plan decision 11 as amended in T007): from its
// first install or check, and cleared when it's removed. Not while it
// reads Ready, so a settling collector doesn't roll every traced Component
// twice.
type tracingPackage struct {
	*obsplane.TracingInstaller
	setEndpoint func(string)
	// obsRemoving is set while the observability package is being
	// removed.
	obsRemoving *atomic.Bool
	// ops is observabilityPackage.tracingOps.
	ops *opLock
}

func (p *tracingPackage) Install(ctx context.Context, inst resource.ProviderInstance) (reconcile.PackageState, error) {
	p.setEndpoint(obsplane.OTLPEndpoint)
	if err := p.ops.lock(ctx); err != nil {
		return reconcile.PackageState{}, err
	}
	defer p.ops.unlock()
	// Checked under the lock, so a removal that started first is seen.
	if p.obsRemoving.Load() {
		return reconcile.PackageState{Message: "waiting for the observability package: it's being removed, and traces are kept in its store"}, nil
	}
	return p.TracingInstaller.Install(ctx, inst)
}

func (p *tracingPackage) Uninstall(ctx context.Context, instanceID string) error {
	if err := p.ops.lock(ctx); err != nil {
		return err
	}
	err := p.TracingInstaller.Uninstall(ctx, instanceID)
	p.ops.unlock()
	if err != nil {
		return err
	}
	p.setEndpoint("")
	return nil
}

// onReadiness is called with each capability's readiness as packages
// report it, to hand a package's provider to the handles that use it
// while it's Ready.
type onReadiness map[string]func(ready bool)

// registerPackages wires the ProviderInstance reconciler into engine,
// reports each optional capability not installed until it's reconciled,
// and returns the clean-up that uninstalls a removed package.
func registerPackages(db *sql.DB, bus event.Bus, engine *reconcile.Engine, registry *provider.Registry, c reconcile.Catalogue, handles onReadiness) reconcile.CleanupFunc {
	report := func(capability string, ready bool, reason, message string) {
		registry.SetReadiness(capability, provider.Readiness{Ready: ready, Reason: reason, Message: message})
		if h := handles[capability]; h != nil {
			h(ready)
		}
	}
	instances := sqlite.NewStore[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus](db, resource.KindProviderInstance).SetBus(bus)
	rules := sqlite.NewStore[resource.AlertRuleSpec, resource.AlertRuleStatus](db, resource.KindAlertRule).SetBus(bus)
	r := reconcile.NewProviderInstanceReconciler(instances, c, report).WithAlertRules(rules)
	if err := r.ReportStart(context.Background()); err != nil {
		log.Printf("serendipd: packages: report readiness at start: %v", err)
	}
	engine.Register(resource.KindProviderInstance, r, lister(instances, resource.KindProviderInstance))
	return r.UninstallCleanup()
}

// packageHandle sets l to p while capability's package is Ready, and
// clears it otherwise, registering p each time it becomes Ready. name is
// the provider, for the log. The get-then-set isn't atomic: it relies on
// the reconciler reporting one package's readiness at a time.
func packageHandle[T any](registry *provider.Registry, capability, name string, l *lazy[T], p T) func(ready bool) {
	return func(ready bool) {
		_, err := l.get()
		active := err == nil
		switch {
		case !ready && active:
			l.clear()
			log.Printf("serendipd: kubernetes: %s provider (%s) not ready", capability, name)
		case ready && !active:
			registry.Register(capability, p)
			l.set(p)
			log.Printf("serendipd: kubernetes: %s provider (%s) active", capability, name)
		}
	}
}

// tracingHandle is the tracing package's handle (spec 025).
func tracingHandle(registry *provider.Registry, tr *lazyTracing, p reconcile.TracingProvider) func(ready bool) {
	return packageHandle(registry, capTracing, "openchoreo tracing", &tr.lazy, p)
}

// buildHandle is the build package's handle (spec 022).
func buildHandle(registry *provider.Registry, builds *lazyBuilds, p reconcile.BuildProvider) func(ready bool) {
	return packageHandle(registry, capBuild, "openchoreo workflow plane", &builds.lazy, p)
}

// observabilityHandle is the observability package's handle (spec 023).
func observabilityHandle(registry *provider.Registry, obs *lazyObservability, p reconcile.ObservabilityProvider) func(ready bool) {
	return packageHandle(registry, capObservability, "openchoreo observability plane", &obs.lazy, p)
}

// registerBuilds wires the Build reconciler (spec 022) against the lazy
// build handle, with credentials read through the Secrets capability, and
// lets the Component reconciler run source Components. Must run before
// engine.Run.
func registerBuilds(db *sql.DB, bus event.Bus, engine *reconcile.Engine,
	comps *reconcile.ComponentReconciler,
	components store.Store[resource.ComponentSpec, resource.ComponentStatus],
	apps store.Store[resource.ApplicationSpec, resource.ApplicationStatus],
	builds reconcile.BuildProvider, creds reconcile.CredentialReader,
) {
	buildStore := sqlite.NewStore[resource.BuildSpec, resource.BuildStatus](db, resource.KindBuild).SetBus(bus)
	comps.WithBuilds(buildStore, builds, creds)
	engine.Register(resource.KindBuild, reconcile.NewBuildReconciler(buildStore, components, apps, builds, creds, engine.Enqueue), lister(buildStore, resource.KindBuild))
}
