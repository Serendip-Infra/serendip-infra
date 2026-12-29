package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Workload identity (spec 036): the types the Deployment reconciler, the
// application platform and the Secrets capability exchange. Core works out
// what an identity may reach (grants); the Secrets provider turns grants
// into its own access rules and tells the platform how a pod signs in;
// the platform gives pods that sign-in. Neither provider sees the other.

// DeployExtras is what a Deploy carries besides the Deployment itself.
type DeployExtras struct {
	// SecretEnvVersion names the secret variables the workload is given
	// (SecretEnvProvider), "" for none; a changed version makes the
	// workload pick them up again (spec 026).
	SecretEnvVersion string
	// Identity is how the Deployment's pods sign in to the Secrets
	// capability, and the files they mount; nil without an identity.
	Identity *PodIdentity
	// Volumes are what the pods mount (spec 032). With any, the platform
	// stops the old pod before it starts the new one.
	Volumes []PodVolume
	// DetachClaims are claims the pods mounted and no longer should; the
	// observation says which of them are free (DetachedClaims).
	DetachClaims []string
	// Addresses are the names the open ports are reached at (spec 035
	// T040); a port without one keeps the platform's own address.
	Addresses []AppAddress
}

// PodIdentity is what the platform puts in a Deployment's pods.
type PodIdentity struct {
	// Subject is the platform's name for who the pods run as, made by
	// IdentityProvider.EnsureIdentity. Opaque to core.
	Subject string
	SignIn  SignIn
	// Files is the merged secret files and where they come from; nil
	// without files.
	Files *PodSecretFiles
}

// SignIn is how a pod signs in to the Secrets capability with its
// platform token: the provider's answer, opaque to the platform beyond
// these fields.
type SignIn struct {
	// Address is the capability's URL, reachable from pods (TLS only).
	Address string
	// AuthPath is the login path under Address's API.
	AuthPath string
	// Role names the identity's access at the capability.
	Role string
	// Audience is the audience the pod's projected token must carry.
	Audience string
	// CACert is the PEM CA that Address's certificate chains to. Public.
	CACert string
	// Env is extra variables the provider's own clients read (for
	// example its standard address variable), by name.
	Env map[string]string
	// CACertFileEnv names variables the provider's own clients read for
	// the CA file's path: only the platform knows where it puts CACert,
	// so it sets each of them to that path.
	CACertFileEnv []string
	// PodLabels are labels the pods carry, so the capability's network
	// rules let them reach Address. Self-asserted: the sign-in, not the
	// label, is what grants access.
	PodLabels map[string]string
}

// PodSecretFiles is a Deployment's merged secret files with their source.
type PodSecretFiles struct {
	MountPath string
	// Source is the mount driver's parameters, from
	// SecretFilesSourcer.SecretFilesSource.
	Source MountSource
}

// MountSource is how the platform's secret-mount driver fetches files: a
// provider name and its parameters, opaque to core and the platform.
type MountSource struct {
	Provider   string
	Parameters map[string]string
}

// GrantAccess is what a grant allows.
type GrantAccess string

const (
	AccessRead      GrantAccess = "read"
	AccessReadWrite GrantAccess = "readWrite"
)

// CapabilitySecrets is the capability a Secret grant belongs to. Later
// capabilities add their own grant kinds (spec 036 "Fit" 3).
const CapabilitySecrets = "secrets"

// WorkloadGrant is one thing an identity may reach.
type WorkloadGrant struct {
	Capability string
	// Resource is the Secret (for CapabilitySecrets); providers map it to
	// their own location.
	Resource resource.Secret
	Access   GrantAccess
}

// WorkloadAccess is everything one identity may reach, and who it is on
// the platform. Partition and Subject are opaque names the application
// platform makes (PlatformIdentity) and the Secrets provider binds its
// access to; core never interprets them.
type WorkloadAccess struct {
	PrincipalID string
	Partition   string
	Subject     string
	Grants      []WorkloadGrant
}

// WorkloadAccessVersion is a hash of a's binding and grants: metadata
// only. The grants must be sorted (SortGrants).
func WorkloadAccessVersion(a WorkloadAccess) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s\n", a.PrincipalID, a.Partition, a.Subject)
	for _, g := range a.Grants {
		fmt.Fprintf(h, "%s|%s|%s\n", g.Capability, g.Resource.Metadata.ID, g.Access)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// SortGrants orders grants by capability then resource ID.
func SortGrants(gs []WorkloadGrant) {
	slices.SortFunc(gs, func(a, b WorkloadGrant) int {
		if c := strings.Compare(a.Capability, b.Capability); c != 0 {
			return c
		}
		return strings.Compare(a.Resource.Metadata.ID, b.Resource.Metadata.ID)
	})
}

// WorkloadAccessProvider is the part of a SecretsProvider that gives
// identities access (spec 036). Optional: without it a Deployment with an
// identity reports IdentityReady False, Unsupported.
type WorkloadAccessProvider interface {
	// EnsureWorkloadAccess makes the provider's access rules for a.
	// It reads them back and writes only on a difference, so an unchanged
	// call writes nothing and a hand edit is restored.
	EnsureWorkloadAccess(ctx context.Context, a WorkloadAccess) error
	// DeleteWorkloadAccess removes them. Not found counts as done.
	DeleteWorkloadAccess(ctx context.Context, principalID string) error
	// SignIn is how a pod of a signs in.
	SignIn(ctx context.Context, a WorkloadAccess) (SignIn, error)
}

// SecretFilesSourcer is the part of a SecretsProvider that serves secret
// files to the platform's mount driver. Optional.
type SecretFilesSourcer interface {
	SecretFilesSource(ctx context.Context, a WorkloadAccess, files []SecretFileRef) (MountSource, error)
}

// SecretFileRef is one file and the Secret it comes from.
type SecretFileRef struct {
	Name   string
	Secret resource.Secret
	Key    string
}

// SecretValueVersioner is the part of a SecretsProvider that numbers a
// value's versions, so a write Serendip didn't make (a workload's) is
// noticed (spec 036 plan decision 14). Optional: without it, Reconcile
// uses Exists and notices no such write.
type SecretValueVersioner interface {
	// ValueVersion is the current version of sec's value, 0 when there's
	// no value. It replaces Exists in Reconcile, so it reads no value.
	// ErrValueVersionsUnsupported when the provider numbers none.
	ValueVersion(ctx context.Context, sec resource.Secret) (int64, error)
	// WriteValueVersioned is WriteValue, answering the version the write
	// made (0 when unknown), so Serendip's own write isn't noticed as
	// someone else's.
	WriteValueVersioned(ctx context.Context, sec resource.Secret, value map[string]any) (int64, error)
}

// ErrValueVersionsUnsupported is the answer of a provider handle whose
// provider doesn't number values: Reconcile falls back to Exists.
var ErrValueVersionsUnsupported = errors.New("secrets: this provider doesn't number value versions")

// SecretLocator is the part of a SecretsProvider that names where a
// value lives, for applications that read it themselves. Optional.
type SecretLocator interface {
	ProviderPath(sec resource.Secret) string
}

// WorkloadAuditor is the part of a SecretsProvider that turns its own
// audit of access to values on or off (spec 036 item 13; Azure: Key
// Vault's diagnostic logs). Optional.
type WorkloadAuditor interface {
	// SetWorkloadAudit makes the audit on or off. It's idempotent and
	// quick: a change that takes a while to reach the provider answers
	// ErrWorkloadAuditPending, and a later call finishes it.
	// ErrWorkloadAuditUnsupported when the provider keeps no audit.
	SetWorkloadAudit(ctx context.Context, on bool) error
}

var (
	// ErrWorkloadAuditPending is an audit change on its way to the
	// provider: call again shortly.
	ErrWorkloadAuditPending = errors.New("secrets: the audit change hasn't reached the secrets store yet")
	// ErrWorkloadAuditUnsupported is the answer of a provider handle whose
	// provider keeps no audit of its own.
	ErrWorkloadAuditUnsupported = errors.New("secrets: this provider keeps no audit of its own")
)

// SecretWriterAuditor is the part of a SecretsProvider whose audit says
// who wrote a value (spec 036 plan decision 14). Optional: without it, a
// write Serendip didn't make is only inferred to be a workload's.
type SecretWriterAuditor interface {
	// AuditedWriter reads the provider's audit for the write that made
	// version of sec's value.
	AuditedWriter(ctx context.Context, sec resource.Secret, version int64) (AuditedWriter, error)
}

// AuditedWriter is what an audit says about one write. Found false: the
// audit is off, or no longer holds the write. Found with no PrincipalID:
// it wasn't a workload's write.
type AuditedWriter struct {
	Found       bool
	PrincipalID string
}

// SecretAuditReader is the part of a SecretsProvider that says where its
// audit entries are logged and how to read them, so the observability
// capability can find them (spec 036 plan decision 15). Optional.
type SecretAuditReader interface {
	// AuditLogSource is where the entries about access to sec's value
	// are logged. ErrNotCollected when the provider keeps no audit.
	AuditLogSource(sec resource.Secret) (PlatformLogSource, error)
	// AuditEntry reads one logged line as an access to sec's value;
	// false when it isn't one.
	AuditEntry(sec resource.Secret, line string) (SecretAccessEntry, bool)
}

// PodAccessReporter is the part of a SecretsProvider that says whether
// pods without a workload identity are kept from connecting to it at all
// (spec 036 plan decision 7). It's defence in depth: the sign-in and the
// role stay the gate. An error means the cluster couldn't be asked.
// Optional; without it the answer is false.
type PodAccessReporter interface {
	PodAccessRestricted(ctx context.Context) (bool, error)
}

// SecretOperation is what an access did to a value.
type SecretOperation string

const (
	SecretOperationRead   SecretOperation = "read"
	SecretOperationWrite  SecretOperation = "write"
	SecretOperationDelete SecretOperation = "delete"
	// SecretOperationOther is anything else the provider was asked.
	SecretOperationOther SecretOperation = "other"
)

// AccessOutcome is how an access ended.
type AccessOutcome string

const (
	AccessAllowed AccessOutcome = "allowed"
	// AccessDenied is a caller without the permission.
	AccessDenied AccessOutcome = "denied"
	// AccessFailed is an allowed call that failed (nothing there, say).
	AccessFailed AccessOutcome = "failed"
)

// AccessorType is who made an access.
type AccessorType string

const (
	// AccessorSerendip is Serendip's own credentials. The provider can't
	// tell an operator using the same credentials from Serendip (RP-228).
	AccessorSerendip AccessorType = "serendip"
	AccessorWorkload AccessorType = "workload"
	// AccessorOther is anyone else the provider let in, such as an
	// operator with a token of their own.
	AccessorOther AccessorType = "other"
)

// SecretAccessEntry is one audited access to a Secret's value. It never
// holds a value.
type SecretAccessEntry struct {
	Time      time.Time       `json:"time"`
	Operation SecretOperation `json:"operation"`
	Outcome   AccessOutcome   `json:"outcome"`
	By        Accessor        `json:"by"`
}

// Accessor is who made an access: PrincipalID is a workload's principal,
// and Deployment its Deployment, filled in by the API for a caller who may
// read it.
type Accessor struct {
	Type        AccessorType `json:"type"`
	PrincipalID string       `json:"principalId,omitempty"`
	Deployment  string       `json:"deployment,omitempty"`
}

// IdentityProvider is the part of a DeploymentProvider that gives a
// Deployment's pods an identity (spec 036). Optional: without it a
// Deployment with an identity reports IdentityReady False, Unsupported.
type IdentityProvider interface {
	// EnsureIdentity makes d's platform identity (and the CA its pods
	// trust) exist, and says what it is. ErrIdentityPending before d's
	// Environment can hold it.
	EnsureIdentity(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, caCert string) (PlatformIdentity, error)
	// DeleteIdentity removes it, and d's secret-files source. Not found
	// counts as done. Only d's ID and spec are needed: after a delete, comp
	// carries only its ID and d only its ID, name and last spec.
	DeleteIdentity(ctx context.Context, comp resource.Component, d resource.Deployment) error
	// EnsureSecretFiles makes d's secret-files source exist (nil removes
	// it).
	EnsureSecretFiles(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, files *PodSecretFiles) error
}

// PlatformIdentity is who a Deployment's pods are on the platform: the
// partition they run in and the subject they run as. Opaque to core.
type PlatformIdentity struct {
	Partition string
	Subject   string
}

// ErrIdentityPending is an identity whose Environment can't hold it yet.
var ErrIdentityPending = errors.New("identity: the Environment isn't ready for it yet")

// ErrIdentityUnsupported is the answer of a provider handle whose provider
// can't give workloads an identity (it lacks IdentityProvider or
// WorkloadAccessProvider). Clean-up counts it as done: nothing was made.
var ErrIdentityUnsupported = errors.New("identity: this platform can't give workloads an identity")

// WorkloadAuthorizer is what the Deployment reconciler asks to work out an
// identity's grants: the policy engine.
type WorkloadAuthorizer interface {
	// HasAssignment says whether any role assignment names p.
	HasAssignment(ctx context.Context, p resource.PrincipalRef) (bool, error)
	// Decide says whether p may perform a at target.
	Decide(ctx context.Context, p policy.Principal, a policy.Action, target resource.Scope) (policy.Decision, error)
	// Ancestors are ref's owners, transitively.
	Ancestors(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
}

// RevokeIdentityFunc removes what a workload identity was given: its
// access in the Secrets capability and every role assignment made to it
// (spec 036 plan decision 8). reason says why, for the audit trail. Both
// count missing as done, so it can be retried.
type RevokeIdentityFunc func(ctx context.Context, principalID, reason string) error

// IdentityRevoker is the RevokeIdentityFunc over secrets (its
// WorkloadAccessProvider part, when it has one) and removeAssignments,
// which deletes every role assignment made to the workload principal
// (the store's, audited as the context's actor). Both steps run even when
// one fails.
func IdentityRevoker(secrets SecretsProvider, removeAssignments func(ctx context.Context, principalID, reason string) (int, error)) RevokeIdentityFunc {
	return func(ctx context.Context, principalID, reason string) error {
		var errs []error
		if wa, ok := secrets.(WorkloadAccessProvider); ok {
			if err := wa.DeleteWorkloadAccess(ctx, principalID); err != nil && !errors.Is(err, ErrIdentityUnsupported) {
				errs = append(errs, fmt.Errorf("remove workload %s's access: %w", principalID, err))
			}
		}
		if _, err := removeAssignments(ctx, principalID, reason); err != nil {
			errs = append(errs, fmt.Errorf("remove workload %s's role assignments: %w", principalID, err))
		}
		return errors.Join(errs...)
	}
}
