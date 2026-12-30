package main

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/terminal"
)

// lazy holds a capability provider that background setup stores once it
// succeeds. Until then get returns reconcile.ErrProviderNotReady, which
// reconcilers report as an honest "still being set up" Condition. This is
// what lets reconcilers (and the API) be wired at startup, before any
// cluster-facing setup has finished (specs/014-reconciliation-hardening
// plan.md decision 4). Lives in the composition root so neither core/ nor
// providers/ change shape.
type lazy[T any] struct {
	p atomic.Pointer[T]
}

func (l *lazy[T]) set(v T) { l.p.Store(&v) }

// clear makes get report ErrProviderNotReady again.
func (l *lazy[T]) clear() { l.p.Store(nil) }

func (l *lazy[T]) get() (T, error) {
	p := l.p.Load()
	if p == nil {
		var zero T
		return zero, reconcile.ErrProviderNotReady
	}
	return *p, nil
}

// lazyGatewayHTTPS answers reconcile.ErrProviderNotReady until the
// gateway's setup has finished, so the HTTPS reconciler never changes a
// gateway that isn't there yet (spec 034).
type lazyGatewayHTTPS struct {
	lazy[reconcile.GatewayHTTPS]
}

var _ reconcile.GatewayHTTPS = (*lazyGatewayHTTPS)(nil)

func (l *lazyGatewayHTTPS) EnsureHTTPS(ctx context.Context, tls reconcile.GatewayTLS) (bool, string, string, error) {
	g, err := l.get()
	if err != nil {
		return false, "", "", err
	}
	return g.EnsureHTTPS(ctx, tls)
}

// lazyAuthenticator answers reconcile.ErrProviderNotReady until identity
// setup has handed it a verifier, which the API reports as 503 for bearer
// tokens it can't check yet (specs/015-identity-foundation plan.md
// decision 11). API keys never reach it.
type lazyAuthenticator struct {
	lazy[identity.Authenticator]
}

var _ identity.Authenticator = (*lazyAuthenticator)(nil)

func (l *lazyAuthenticator) Authenticate(ctx context.Context, token string) (identity.Principal, error) {
	a, err := l.get()
	if err != nil {
		return identity.Principal{}, err
	}
	return a.Authenticate(ctx, token)
}

// lazyDirectory answers reconcile.ErrProviderNotReady until identity setup
// has handed it the provider's directory, so callers fall back to the
// principals they have seen sign in (specs/018-agent-manager-poc plan.md
// decision 5).
type lazyDirectory struct {
	lazy[identity.Directory]
}

var _ identity.Directory = (*lazyDirectory)(nil)

func (l *lazyDirectory) People(ctx context.Context, query string) (identity.DirectoryResult, error) {
	d, err := l.get()
	if err != nil {
		return identity.DirectoryResult{}, err
	}
	return d.People(ctx, query)
}

func (l *lazyDirectory) Groups(ctx context.Context, query string) (identity.DirectoryResult, error) {
	d, err := l.get()
	if err != nil {
		return identity.DirectoryResult{}, err
	}
	return d.Groups(ctx, query)
}

func (l *lazyDirectory) GroupsOf(ctx context.Context, subject string) ([]identity.DirectoryEntry, error) {
	d, err := l.get()
	if err != nil {
		return nil, err
	}
	return d.GroupsOf(ctx, subject)
}

// GetGroup reads one group by ID, or answers identity.ErrUnsupported when the
// provider's groups are managed elsewhere (spec 040).
func (l *lazyDirectory) GetGroup(ctx context.Context, id string) (identity.Group, error) {
	d, err := l.get()
	if err != nil {
		return identity.Group{}, err
	}
	gm, ok := d.(identity.GroupManager)
	if !ok {
		return identity.Group{}, identity.ErrUnsupported
	}
	return gm.GetGroup(ctx, id)
}

// people is the provider's PeopleManager, or identity.ErrUnsupported when its
// people are managed elsewhere (spec 040).
func (l *lazyDirectory) people() (identity.PeopleManager, error) {
	d, err := l.get()
	if err != nil {
		return nil, err
	}
	pm, ok := d.(identity.PeopleManager)
	if !ok {
		return nil, identity.ErrUnsupported
	}
	return pm, nil
}

// managers are the provider's managers of people and groups (spec 040), or
// identity.ErrUnsupported unless it has both.
func (l *lazyDirectory) managers() (identity.PeopleManager, identity.GroupManager, error) {
	d, err := l.get()
	if err != nil {
		return nil, nil, err
	}
	pm, ok := d.(identity.PeopleManager)
	gm, both := d.(identity.GroupManager)
	if !ok || !both {
		return nil, nil, identity.ErrUnsupported
	}
	return pm, gm, nil
}

var _ reconcile.SignInEnder = (*lazyDirectory)(nil)

func (l *lazyDirectory) EndSignIns(ctx context.Context, person string) error {
	pm, err := l.people()
	if err != nil {
		return err
	}
	return pm.EndSignIns(ctx, person)
}

func (l *lazyDirectory) StampSignIns(ctx context.Context, person, stamp string) (bool, error) {
	pm, err := l.people()
	if err != nil {
		return false, err
	}
	return pm.StampSignIns(ctx, person, stamp)
}

type lazyStorage struct {
	lazy[reconcile.StorageProvider]
	// replicated is set while the replicated storage package is ready.
	replicated lazy[claimMaker]
}

// claimMaker makes apps' volumes on one kind of storage. Deleting them is
// the same for every kind.
type claimMaker interface {
	EnsureClaim(ctx context.Context, c reconcile.Claim, create bool) (reconcile.ClaimState, error)
}

var _ reconcile.StorageProvider = (*lazyStorage)(nil)

func (l *lazyStorage) Ensure(ctx context.Context, vol resource.Volume) (bool, string, string, error) {
	p, err := l.get()
	if err != nil {
		return false, "", "", err
	}
	return p.Ensure(ctx, vol)
}

func (l *lazyStorage) Delete(ctx context.Context, vol resource.Volume) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.Delete(ctx, vol)
}

var _ reconcile.ClaimProvider = (*lazyStorage)(nil)

func (l *lazyStorage) claims() (reconcile.ClaimProvider, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	c, ok := p.(reconcile.ClaimProvider)
	if !ok {
		return nil, reconcile.ErrClaimsUnsupported
	}
	return c, nil
}

func (l *lazyStorage) EnsureClaim(ctx context.Context, c reconcile.Claim, create bool) (reconcile.ClaimState, error) {
	if c.Storage.Replicated() {
		p, err := l.replicated.get()
		if err != nil {
			return reconcile.ClaimState{}, reconcile.ErrReplicatedNotReady
		}
		return p.EnsureClaim(ctx, c, create)
	}
	p, err := l.claims()
	if err != nil {
		return reconcile.ClaimState{}, err
	}
	return p.EnsureClaim(ctx, c, create)
}

func (l *lazyStorage) DeleteClaims(ctx context.Context, volumeID string) (bool, error) {
	p, err := l.claims()
	if err != nil {
		return false, err
	}
	return p.DeleteClaims(ctx, volumeID)
}

func (l *lazyStorage) DeleteClaim(ctx context.Context, volumeID, name string) (bool, error) {
	p, err := l.claims()
	if err != nil {
		return false, err
	}
	return p.DeleteClaim(ctx, volumeID, name)
}

type lazySecrets struct {
	lazy[reconcile.SecretsProvider]
}

var _ reconcile.SecretsProvider = (*lazySecrets)(nil)

func (l *lazySecrets) Exists(ctx context.Context, sec resource.Secret) (bool, error) {
	p, err := l.get()
	if err != nil {
		return false, err
	}
	return p.Exists(ctx, sec)
}

func (l *lazySecrets) WriteValue(ctx context.Context, sec resource.Secret, value map[string]any) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.WriteValue(ctx, sec, value)
}

func (l *lazySecrets) ReadValue(ctx context.Context, sec resource.Secret) (map[string]any, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.ReadValue(ctx, sec)
}

func (l *lazySecrets) Delete(ctx context.Context, sec resource.Secret) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.Delete(ctx, sec)
}

var _ reconcile.SecretValueVersioner = (*lazySecrets)(nil)

// ValueVersion forwards to the provider's value versions (spec 036), or
// answers ErrValueVersionsUnsupported, so the reconciler checks with
// Exists instead.
func (l *lazySecrets) ValueVersion(ctx context.Context, sec resource.Secret) (int64, error) {
	p, err := l.get()
	if err != nil {
		return 0, err
	}
	vv, ok := p.(reconcile.SecretValueVersioner)
	if !ok {
		return 0, reconcile.ErrValueVersionsUnsupported
	}
	return vv.ValueVersion(ctx, sec)
}

// WriteValueVersioned forwards to the provider's versioned write, or
// writes plainly with the version unknown (0).
func (l *lazySecrets) WriteValueVersioned(ctx context.Context, sec resource.Secret, value map[string]any) (int64, error) {
	p, err := l.get()
	if err != nil {
		return 0, err
	}
	if vv, ok := p.(reconcile.SecretValueVersioner); ok {
		return vv.WriteValueVersioned(ctx, sec, value)
	}
	return 0, p.WriteValue(ctx, sec, value)
}

var _ reconcile.SecretLocator = (*lazySecrets)(nil)

// ProviderPath forwards to the provider's locator (spec 036), and is ""
// while the provider isn't set up or has none.
func (l *lazySecrets) ProviderPath(sec resource.Secret) string {
	p, err := l.get()
	if err != nil {
		return ""
	}
	if loc, ok := p.(reconcile.SecretLocator); ok {
		return loc.ProviderPath(sec)
	}
	return ""
}

var _ reconcile.EncryptionReporter = (*lazySecrets)(nil)

// EncryptionAtRest forwards to the provider's optional report (spec 026),
// and is unknown for a provider that has none.
func (l *lazySecrets) EncryptionAtRest(ctx context.Context) (reconcile.EncryptionReport, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.EncryptionReport{}, err
	}
	if r, ok := p.(reconcile.EncryptionReporter); ok {
		return r.EncryptionAtRest(ctx)
	}
	return reconcile.EncryptionNotReported(), nil
}

var _ reconcile.PodAccessReporter = (*lazySecrets)(nil)

// PodAccessRestricted forwards the optional report (spec 036 plan
// decision 7), and answers false for a provider that has none.
func (l *lazySecrets) PodAccessRestricted(ctx context.Context) (bool, error) {
	p, err := l.get()
	if err != nil {
		return false, err
	}
	if r, ok := p.(reconcile.PodAccessReporter); ok {
		return r.PodAccessRestricted(ctx)
	}
	return false, nil
}

var _ reconcile.WorkloadAccessProvider = (*lazySecrets)(nil)

// workloadAccess is the provider's workload access (spec 036), or
// ErrIdentityUnsupported for a provider without it.
func (l *lazySecrets) workloadAccess() (reconcile.WorkloadAccessProvider, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	wa, ok := p.(reconcile.WorkloadAccessProvider)
	if !ok {
		return nil, reconcile.ErrIdentityUnsupported
	}
	return wa, nil
}

func (l *lazySecrets) EnsureWorkloadAccess(ctx context.Context, a reconcile.WorkloadAccess) error {
	wa, err := l.workloadAccess()
	if err != nil {
		return err
	}
	return wa.EnsureWorkloadAccess(ctx, a)
}

func (l *lazySecrets) DeleteWorkloadAccess(ctx context.Context, principalID string) error {
	wa, err := l.workloadAccess()
	if err != nil {
		return err
	}
	return wa.DeleteWorkloadAccess(ctx, principalID)
}

func (l *lazySecrets) SignIn(ctx context.Context, a reconcile.WorkloadAccess) (reconcile.SignIn, error) {
	wa, err := l.workloadAccess()
	if err != nil {
		return reconcile.SignIn{}, err
	}
	return wa.SignIn(ctx, a)
}

var (
	_ reconcile.WorkloadAuditor     = (*lazySecrets)(nil)
	_ reconcile.SecretWriterAuditor = (*lazySecrets)(nil)
	_ reconcile.SecretAuditReader   = (*lazySecrets)(nil)
)

// SetWorkloadAudit forwards to the provider's audit (spec 036), or
// answers ErrWorkloadAuditUnsupported for a provider without one.
func (l *lazySecrets) SetWorkloadAudit(ctx context.Context, on bool) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	a, ok := p.(reconcile.WorkloadAuditor)
	if !ok {
		return reconcile.ErrWorkloadAuditUnsupported
	}
	return a.SetWorkloadAudit(ctx, on)
}

// AuditedWriter forwards to the provider's audit (spec 036); a provider
// without one finds nothing.
func (l *lazySecrets) AuditedWriter(ctx context.Context, sec resource.Secret, version int64) (reconcile.AuditedWriter, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.AuditedWriter{}, err
	}
	a, ok := p.(reconcile.SecretWriterAuditor)
	if !ok {
		return reconcile.AuditedWriter{}, nil
	}
	return a.AuditedWriter(ctx, sec, version)
}

// errNoSecretsAudit answers a Secrets provider that keeps no audit.
var errNoSecretsAudit = fmt.Errorf("%w: %w", reconcile.ErrNotCollected, reconcile.ErrWorkloadAuditUnsupported)

// AuditLogSource forwards to the provider's audit (spec 036), or answers
// ErrNotCollected.
func (l *lazySecrets) AuditLogSource(sec resource.Secret) (reconcile.PlatformLogSource, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.PlatformLogSource{}, err
	}
	a, ok := p.(reconcile.SecretAuditReader)
	if !ok {
		return reconcile.PlatformLogSource{}, errNoSecretsAudit
	}
	return a.AuditLogSource(sec)
}

// AuditEntry forwards to the provider's audit (spec 036); without one, no
// line is an entry.
func (l *lazySecrets) AuditEntry(sec resource.Secret, line string) (reconcile.SecretAccessEntry, bool) {
	p, err := l.get()
	if err != nil {
		return reconcile.SecretAccessEntry{}, false
	}
	a, ok := p.(reconcile.SecretAuditReader)
	if !ok {
		return reconcile.SecretAccessEntry{}, false
	}
	return a.AuditEntry(sec, line)
}

var _ reconcile.SecretFilesSourcer = (*lazySecrets)(nil)

// SecretFilesSource forwards to the provider's secret-files source (spec
// 036), or answers ErrIdentityUnsupported for a provider without one.
func (l *lazySecrets) SecretFilesSource(ctx context.Context, a reconcile.WorkloadAccess, files []reconcile.SecretFileRef) (reconcile.MountSource, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.MountSource{}, err
	}
	fs, ok := p.(reconcile.SecretFilesSourcer)
	if !ok {
		return reconcile.MountSource{}, reconcile.ErrIdentityUnsupported
	}
	return fs.SecretFilesSource(ctx, a, files)
}

type lazyPlatform struct {
	lazy[reconcile.ApplicationPlatformProvider]
}

var _ reconcile.ApplicationPlatformProvider = (*lazyPlatform)(nil)

func (l *lazyPlatform) EnsureApplication(ctx context.Context, app resource.Application) (bool, string, string, error) {
	p, err := l.get()
	if err != nil {
		return false, "", "", err
	}
	return p.EnsureApplication(ctx, app)
}

func (l *lazyPlatform) DeleteApplication(ctx context.Context, app resource.Application) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.DeleteApplication(ctx, app)
}

func (l *lazyPlatform) EnsureComponent(ctx context.Context, app resource.Application, comp resource.Component) (reconcile.ComponentObservation, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.ComponentObservation{}, err
	}
	return p.EnsureComponent(ctx, app, comp)
}

func (l *lazyPlatform) DeleteComponent(ctx context.Context, comp resource.Component) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.DeleteComponent(ctx, comp)
}

var _ reconcile.ReleaseKeeper = (*lazyPlatform)(nil)

// SaveReleases answers none for a platform that keeps no releases.
func (l *lazyPlatform) SaveReleases(ctx context.Context, comps []resource.Component) ([]resource.SavedRelease, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return reconcile.SaveReleasesOf(ctx, p, comps)
}

// PutReleases refuses releases a platform can't keep, rather than drop
// them: the backup was made on one that could.
func (l *lazyPlatform) PutReleases(ctx context.Context, comp resource.Component, rs []resource.SavedRelease) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	if k, ok := p.(reconcile.ReleaseKeeper); ok {
		return k.PutReleases(ctx, comp, rs)
	}
	if len(rs) > 0 {
		return fmt.Errorf("the application platform can't keep the %d releases the backup holds", len(rs))
	}
	return nil
}

// lazyLogin holds the console's login client once identity setup has made
// sure the provider accepts the console's redirect URIs. Until then the
// console reports the identity provider as unavailable rather than sending
// people to a login that would reject them.
type lazyLogin struct{ lazy[identity.LoginClient] }

// client returns the login client, or nil while it isn't ready.
func (l *lazyLogin) client() identity.LoginClient {
	lc, err := l.get()
	if err != nil {
		return nil
	}
	return lc
}

// lazyDeployments is the platform's DeploymentProvider (spec 020), set
// with lazyPlatform when the platform is ready.
type lazyDeployments struct {
	lazy[reconcile.DeploymentProvider]
}

var _ reconcile.DeploymentProvider = (*lazyDeployments)(nil)
var _ reconcile.AppStopper = (*lazyDeployments)(nil)

// VolumePlace forwards to a platform that mounts volumes (spec 032).
func (l *lazyDeployments) VolumePlace(ctx context.Context, comp resource.Component, env resource.Environment) (string, error) {
	p, err := l.get()
	if err != nil {
		return "", err
	}
	v, ok := p.(reconcile.VolumePlacer)
	if !ok {
		return "", reconcile.ErrClaimsUnsupported
	}
	return v.VolumePlace(ctx, comp, env)
}

// ReleaseVolumePlaces forwards like VolumePlace.
func (l *lazyDeployments) ReleaseVolumePlaces(ctx context.Context, environmentID string) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	v, ok := p.(reconcile.VolumePlacer)
	if !ok {
		return reconcile.ErrClaimsUnsupported
	}
	return v.ReleaseVolumePlaces(ctx, environmentID)
}

// appStopper is a platform that stops apps for a backup (spec 032).
func (l *lazyDeployments) appStopper() (reconcile.AppStopper, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	s, ok := p.(reconcile.AppStopper)
	if !ok {
		return nil, reconcile.ErrBackupsUnsupported
	}
	return s, nil
}

func (l *lazyDeployments) StopApp(ctx context.Context, comp resource.Component, env resource.Environment) error {
	s, err := l.appStopper()
	if err != nil {
		return err
	}
	return s.StopApp(ctx, comp, env)
}

func (l *lazyDeployments) StartApp(ctx context.Context, comp resource.Component, env resource.Environment) error {
	s, err := l.appStopper()
	if err != nil {
		return err
	}
	return s.StartApp(ctx, comp, env)
}

func (l *lazyDeployments) AppState(ctx context.Context, comp resource.Component, env resource.Environment) (reconcile.AppState, error) {
	s, err := l.appStopper()
	if err != nil {
		return reconcile.AppState{}, err
	}
	return s.AppState(ctx, comp, env)
}

func (l *lazyDeployments) EnsureEnvironment(ctx context.Context, env resource.Environment) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.EnsureEnvironment(ctx, env)
}

func (l *lazyDeployments) DeleteEnvironment(ctx context.Context, env resource.Environment) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.DeleteEnvironment(ctx, env)
}

func (l *lazyDeployments) EnsurePipeline(ctx context.Context, project resource.Project) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.EnsurePipeline(ctx, project)
}

func (l *lazyDeployments) DeletePipeline(ctx context.Context, projectID string) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.DeletePipeline(ctx, projectID)
}

func (l *lazyDeployments) Releases(ctx context.Context, comp resource.Component) ([]reconcile.Release, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.Releases(ctx, comp)
}

func (l *lazyDeployments) CreateRelease(ctx context.Context, comp resource.Component) (reconcile.Release, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.Release{}, err
	}
	return p.CreateRelease(ctx, comp)
}

func (l *lazyDeployments) Deploy(ctx context.Context, app resource.Application, comp resource.Component, env resource.Environment, d resource.Deployment, extras reconcile.DeployExtras) (reconcile.DeploymentObservation, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.DeploymentObservation{}, err
	}
	return p.Deploy(ctx, app, comp, env, d, extras)
}

// SecretEnvVersion and WriteSecretEnv forward to the platform's secret
// variables (spec 026), when it has them.
func (l *lazyDeployments) SecretEnvVersion(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment) (string, error) {
	p, err := l.get()
	if err != nil {
		return "", err
	}
	sp, ok := p.(reconcile.SecretEnvProvider)
	if !ok {
		return "", reconcile.ErrSecretEnvUnsupported
	}
	return sp.SecretEnvVersion(ctx, comp, env, d)
}

func (l *lazyDeployments) WriteSecretEnv(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, vars map[string]string, version string) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	sp, ok := p.(reconcile.SecretEnvProvider)
	if !ok {
		return reconcile.ErrSecretEnvUnsupported
	}
	return sp.WriteSecretEnv(ctx, comp, env, d, vars, version)
}

func (l *lazyDeployments) Undeploy(ctx context.Context, d resource.Deployment) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.Undeploy(ctx, d)
}

var _ reconcile.IdentityProvider = (*lazyDeployments)(nil)

// identity is the platform's pod identity (spec 036), or
// ErrIdentityUnsupported for a platform without it.
func (l *lazyDeployments) identity() (reconcile.IdentityProvider, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	ip, ok := p.(reconcile.IdentityProvider)
	if !ok {
		return nil, reconcile.ErrIdentityUnsupported
	}
	return ip, nil
}

func (l *lazyDeployments) EnsureIdentity(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, caCert string) (reconcile.PlatformIdentity, error) {
	ip, err := l.identity()
	if err != nil {
		return reconcile.PlatformIdentity{}, err
	}
	return ip.EnsureIdentity(ctx, comp, env, d, caCert)
}

func (l *lazyDeployments) DeleteIdentity(ctx context.Context, comp resource.Component, d resource.Deployment) error {
	ip, err := l.identity()
	if err != nil {
		return err
	}
	return ip.DeleteIdentity(ctx, comp, d)
}

func (l *lazyDeployments) EnsureSecretFiles(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, files *reconcile.PodSecretFiles) error {
	ip, err := l.identity()
	if err != nil {
		return err
	}
	return ip.EnsureSecretFiles(ctx, comp, env, d, files)
}

// lazyRuntime is the platform's RuntimeProvider (spec 020), set with
// lazyPlatform when the platform is ready.
type lazyRuntime struct {
	lazy[reconcile.RuntimeProvider]
}

var _ reconcile.RuntimeProvider = (*lazyRuntime)(nil)

func (l *lazyRuntime) RuntimeObjects(ctx context.Context, d resource.Deployment, env resource.Environment) ([]reconcile.RuntimeObject, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.RuntimeObjects(ctx, d, env)
}

func (l *lazyRuntime) Events(ctx context.Context, d resource.Deployment, env resource.Environment, since time.Time) ([]reconcile.RuntimeEvent, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.Events(ctx, d, env, since)
}

func (l *lazyRuntime) Logs(ctx context.Context, d resource.Deployment, env resource.Environment, opts reconcile.LogOptions) (reconcile.LogStream, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.Logs(ctx, d, env, opts)
}

// lazyTerminals is the platform's terminal.Opener (spec 035), set with
// lazyPlatform when the platform is ready.
type lazyTerminals struct {
	lazy[terminal.Opener]
}

var _ terminal.Opener = (*lazyTerminals)(nil)

func (l *lazyTerminals) TerminalInstances(ctx context.Context, d resource.Deployment, env resource.Environment) ([]terminal.Instance, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.TerminalInstances(ctx, d, env)
}

func (l *lazyTerminals) OpenTerminal(ctx context.Context, d resource.Deployment, env resource.Environment, at terminal.Place, mark string, size terminal.Size) (terminal.Conn, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.OpenTerminal(ctx, d, env, at, mark, size)
}

func (l *lazyTerminals) EndMarked(ctx context.Context, d resource.Deployment, env resource.Environment, at terminal.Place, mark string) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.EndMarked(ctx, d, env, at, mark)
}

// lazySchemas is the platform's ConfigSchemaProvider (spec 020), set with
// lazyPlatform when the platform is ready.
type lazySchemas struct {
	lazy[reconcile.ConfigSchemaProvider]
}

var _ reconcile.ConfigSchemaProvider = (*lazySchemas)(nil)

func (l *lazySchemas) ConfigSchemas(ctx context.Context, comp resource.Component) (reconcile.ConfigSchemas, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.ConfigSchemas{}, err
	}
	return p.ConfigSchemas(ctx, comp)
}

// lazyPlatformView is the platform's PlatformViewProvider (spec 020), set
// with lazyPlatform when the platform is ready.
type lazyPlatformView struct {
	lazy[reconcile.PlatformViewProvider]
}

var _ reconcile.PlatformViewProvider = (*lazyPlatformView)(nil)

func (l *lazyPlatformView) Platform(ctx context.Context) (reconcile.PlatformView, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.PlatformView{}, err
	}
	return p.Platform(ctx)
}

// lazyBuilds is the build capability (spec 022), set while the builds
// package reports Ready and cleared when it stops, so builds wait with
// ErrProviderNotReady rather than reach a plane that isn't there.
type lazyBuilds struct {
	lazy[reconcile.BuildProvider]
}

var _ reconcile.BuildProvider = (*lazyBuilds)(nil)

func (l *lazyBuilds) StartBuild(ctx context.Context, app resource.Application, comp resource.Component, b resource.Build, cred map[string]any) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.StartBuild(ctx, app, comp, b, cred)
}

func (l *lazyBuilds) ObserveBuild(ctx context.Context, b resource.Build) (reconcile.BuildObservation, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.BuildObservation{}, err
	}
	return p.ObserveBuild(ctx, b)
}

func (l *lazyBuilds) CancelBuild(ctx context.Context, b resource.Build) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.CancelBuild(ctx, b)
}

func (l *lazyBuilds) RemoveBuild(ctx context.Context, b resource.Build) error {
	p, err := l.get()
	if err != nil {
		return err
	}
	return p.RemoveBuild(ctx, b)
}

func (l *lazyBuilds) BuildLogs(ctx context.Context, b resource.Build, opts reconcile.LogOptions) (reconcile.LogStream, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.BuildLogs(ctx, b, opts)
}

func (l *lazyBuilds) BuildEvents(ctx context.Context, b resource.Build, since time.Time) ([]reconcile.RuntimeEvent, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	return p.BuildEvents(ctx, b, since)
}

func (l *lazyBuilds) HeadCommit(ctx context.Context, src resource.ComponentSource, cred map[string]any) (string, error) {
	p, err := l.get()
	if err != nil {
		return "", err
	}
	return p.HeadCommit(ctx, src, cred)
}

var _ reconcile.ImageChecker = (*lazyBuilds)(nil)

// ImageExists asks the build package; one that can't say takes every
// image as gone, so it's built again (spec 038).
func (l *lazyBuilds) ImageExists(ctx context.Context, image string) (bool, error) {
	p, err := l.get()
	if err != nil {
		return false, err
	}
	if c, ok := p.(reconcile.ImageChecker); ok {
		return c.ImageExists(ctx, image)
	}
	return false, nil
}

// lazyObservability is the observability capability (spec 023), set while
// the observability package reports Ready and cleared when it stops, so
// reads answer ErrProviderNotReady rather than reach a plane that isn't
// there.
type lazyObservability struct {
	lazy[reconcile.ObservabilityProvider]
}

var _ reconcile.ObservabilityProvider = (*lazyObservability)(nil)

func (l *lazyObservability) SearchLogs(ctx context.Context, targets []reconcile.LogTarget, q reconcile.LogQuery) (reconcile.LogPage, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.LogPage{}, err
	}
	return p.SearchLogs(ctx, targets, q)
}

func (l *lazyObservability) BuildLogs(ctx context.Context, b resource.Build, q reconcile.LogQuery) (reconcile.LogPage, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.LogPage{}, err
	}
	return p.BuildLogs(ctx, b, q)
}

func (l *lazyObservability) EvaluateCondition(ctx context.Context, t reconcile.LogTarget, c resource.AlertCondition, window time.Duration) (reconcile.ConditionValue, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.ConditionValue{}, err
	}
	return p.EvaluateCondition(ctx, t, c, window)
}

func (l *lazyObservability) Metrics(ctx context.Context, t reconcile.LogTarget, q reconcile.MetricsQuery) (reconcile.Metrics, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.Metrics{}, err
	}
	return p.Metrics(ctx, t, q)
}

var (
	_ reconcile.FlowReader    = (*lazyObservability)(nil)
	_ reconcile.TrafficReader = (*lazyObservability)(nil)
	_ reconcile.UsageReader   = (*lazyObservability)(nil)
)

// errNoFlows and errNoTraffic answer an observability package that keeps
// neither.
var (
	errNoFlows   = fmt.Errorf("%w: the observability package doesn't keep connection records", reconcile.ErrNotCollected)
	errNoTraffic = fmt.Errorf("%w: the observability package doesn't keep request metrics", reconcile.ErrNotCollected)
	errNoUsage   = fmt.Errorf("%w: the observability package doesn't keep the pods' use", reconcile.ErrNotCollected)
)

func (l *lazyObservability) Flows(ctx context.Context, targets []reconcile.LogTarget, q reconcile.FlowQuery) (reconcile.FlowPage, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.FlowPage{}, err
	}
	fr, ok := p.(reconcile.FlowReader)
	if !ok {
		return reconcile.FlowPage{}, errNoFlows
	}
	return fr.Flows(ctx, targets, q)
}

func (l *lazyObservability) Traffic(ctx context.Context, targets []reconcile.LogTarget, from, to time.Time) ([]reconcile.TrafficEdge, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	tr, ok := p.(reconcile.TrafficReader)
	if !ok {
		return nil, errNoTraffic
	}
	return tr.Traffic(ctx, targets, from, to)
}

var _ reconcile.PlatformLogSearcher = (*lazyObservability)(nil)

// errNoPlatformLogs answers an observability package that can't read the
// platform's own logs.
var errNoPlatformLogs = fmt.Errorf("%w: the observability package doesn't read the platform's own logs", reconcile.ErrNotCollected)

func (l *lazyObservability) SearchPlatformLogs(ctx context.Context, src reconcile.PlatformLogSource, q reconcile.LogQuery) (reconcile.LogPage, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.LogPage{}, err
	}
	s, ok := p.(reconcile.PlatformLogSearcher)
	if !ok {
		return reconcile.LogPage{}, errNoPlatformLogs
	}
	return s.SearchPlatformLogs(ctx, src, q)
}

func (l *lazyObservability) UsageByWorkload(ctx context.Context, keys []reconcile.WorkloadKey, from, to time.Time) (map[reconcile.WorkloadKey]cost.Quantities, error) {
	p, err := l.get()
	if err != nil {
		return nil, err
	}
	ur, ok := p.(reconcile.UsageReader)
	if !ok {
		return nil, errNoUsage
	}
	return ur.UsageByWorkload(ctx, keys, from, to)
}

// lazyTracing is the tracing capability (spec 025), set while the tracing
// package reports Ready and cleared when it stops.
type lazyTracing struct {
	lazy[reconcile.TracingProvider]
}

var _ reconcile.TracingProvider = (*lazyTracing)(nil)

func (l *lazyTracing) SearchTraces(ctx context.Context, targets []reconcile.LogTarget, q reconcile.TraceQuery) (reconcile.TracePage, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.TracePage{}, err
	}
	return p.SearchTraces(ctx, targets, q)
}

func (l *lazyTracing) Trace(ctx context.Context, targets []reconcile.LogTarget, traceID string) (reconcile.Trace, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.Trace{}, err
	}
	return p.Trace(ctx, targets, traceID)
}

func (l *lazyTracing) EvaluateCondition(ctx context.Context, t reconcile.LogTarget, c resource.AlertCondition, window time.Duration) (reconcile.ConditionValue, error) {
	p, err := l.get()
	if err != nil {
		return reconcile.ConditionValue{}, err
	}
	return p.EvaluateCondition(ctx, t, c, window)
}
