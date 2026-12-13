package reconcile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// A Deployment's workload identity (spec 036): the reconciler works out
// what the identity may reach from its role assignments, gives that to the
// Secrets capability, gives the pods their sign-in through the platform,
// and removes it all when the identity is turned off. A Deployment that's
// deleted is cleaned up by UndeployCleanup.

// conditionIdentityReady reports whether a Deployment's identity works.
// It's present while the identity is on, and while a turned-off one is
// being removed.
const conditionIdentityReady = "IdentityReady"

// Reasons of the IdentityReady condition (plan decision 11), beside the
// shared ReasonProviderNotReady, ReasonNeedsNewRelease and
// ReasonUnsupported.
const (
	ReasonIdentityReady = "Ready"
	// ReasonIdentityPending: it's being set up (the Environment can't
	// hold it yet); retried.
	ReasonIdentityPending = "Pending"
	// ReasonIdentityFailed: setting it up or removing it failed. The
	// message holds IDs only; the error is in serendipd's log.
	ReasonIdentityFailed = "Failed"
)

// The data actions a grant is made from: reading a Secret's value
// (Secrets User) and writing it (Secrets Officer).
var (
	actionSecretValueRead  = policy.Action{Name: "serendip/secrets/value/read", Data: true}
	actionSecretValueWrite = policy.Action{Name: "serendip/secrets/value/write", Data: true}
)

// identityResult is what one pass decided about a Deployment's identity:
//   - resolved: whether it decided anything (when not, status keeps the
//     identity and its condition as they were);
//   - cond: the IdentityReady condition, nil for none;
//   - status: the identity status to record, nil for none;
//   - pod: what Deploy gives the pods, nil for no identity;
//   - deploy: whether Deploy may run (false keeps the pods as they are);
//   - access: what the identity was given, when it was (pod set);
//   - err: an unexpected failure, returned once the state is written so
//     the engine logs and retries it.
type identityResult struct {
	resolved bool
	cond     *resource.Condition
	status   *resource.DeploymentIdentityStatus
	pod      *PodIdentity
	deploy   bool
	access   WorkloadAccess
	err      error
}

func identityCond(status resource.ConditionStatus, reason, msg string) *resource.Condition {
	return &resource.Condition{Type: conditionIdentityReady, Status: status, Reason: reason, Message: msg, LastTransitionTime: time.Now()}
}

// UseIdentity wires workload identities into the Deployment reconciler:
// authz works out each identity's grants, and revoke removes a turned-off
// identity's access and role assignments. The Secrets capability is the
// one UseSecrets gave. Without it, a Deployment with an identity reports
// IdentityReady False, Unsupported.
func (r *DeploymentReconciler) UseIdentity(authz WorkloadAuthorizer, revoke RevokeIdentityFunc) *DeploymentReconciler {
	r.authz, r.revoke = authz, revoke
	return r
}

// identityProviders are the two halves of an identity: the Secrets
// capability's access and the platform's pod identity. Either nil means
// identities aren't supported.
func (r *DeploymentReconciler) identityProviders() (WorkloadAccessProvider, IdentityProvider) {
	if r.authz == nil || r.revoke == nil || r.values == nil || r.secrets == nil {
		return nil, nil
	}
	wa, _ := r.values.(WorkloadAccessProvider)
	ip, _ := r.provider.(IdentityProvider)
	if wa == nil || ip == nil {
		return nil, nil
	}
	return wa, ip
}

// heldPrincipal is the principal d's status holds, "" for none.
func heldPrincipal(d resource.Deployment) string {
	if d.Status.Identity == nil {
		return ""
	}
	return d.Status.Identity.PrincipalID
}

// resolveIdentity makes d's identity and its access current. It runs on
// every pass that gets as far as the Component and Environment, whether
// or not the workload is deployed on it, so a removed role assignment
// reaches the Secrets capability within one pass even while a release
// waits. A turned-off identity is left to removeIdentity, which runs after
// Deploy.
func (r *DeploymentReconciler) resolveIdentity(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment) (identityResult, error) {
	held := d.Status.Identity
	if !d.Spec.IdentityOn() {
		if heldPrincipal(d) != "" {
			return identityResult{deploy: true}, nil
		}
		return identityResult{resolved: true, deploy: true}, nil
	}
	// keep leaves the pods, and the identity's status, as they were.
	keep := func(cond *resource.Condition, err error) (identityResult, error) {
		return identityResult{resolved: true, cond: cond, status: held, err: err}, nil
	}
	principal := heldPrincipal(d)
	if principal == "" {
		// The API makes the ID in the write that turns the identity on
		// (plan decision 1), so this is a damaged record.
		return keep(identityCond(resource.ConditionFalse, ReasonIdentityFailed, "the identity has no principal ID: turn it off and on again"), nil)
	}
	unsupported := identityCond(resource.ConditionFalse, ReasonUnsupported, "this platform can't give workloads an identity")
	wa, ip := r.identityProviders()
	if wa == nil {
		return keep(unsupported, nil)
	}
	// failed names the step, never the provider's words: they go to the log.
	failed := func(step string, err error) (identityResult, error) {
		return keep(identityCond(resource.ConditionFalse, ReasonIdentityFailed, fmt.Sprintf("%s failed; retrying", step)),
			fmt.Errorf("Deployment %s's identity %s: %s: %w", d.Metadata.ID, principal, step, err))
	}
	secretsNotReady := identityCond(resource.ConditionUnknown, ReasonProviderNotReady, providerNotReadyMessage("secrets"))

	sign, err := wa.SignIn(ctx, WorkloadAccess{PrincipalID: principal})
	switch {
	case errors.Is(err, ErrProviderNotReady):
		return keep(secretsNotReady, nil)
	case errors.Is(err, ErrIdentityUnsupported):
		return keep(unsupported, nil)
	case err != nil:
		return failed("reading how pods sign in to the secrets capability", err)
	}
	pi, err := ip.EnsureIdentity(ctx, comp, env, d, sign.CACert)
	switch {
	case errors.Is(err, ErrProviderNotReady):
		return keep(identityCond(resource.ConditionUnknown, ReasonProviderNotReady, providerNotReadyMessage(applicationPlatformCapability)), nil)
	case errors.Is(err, ErrIdentityPending):
		// A first deploy: Deploy makes the Environment's place, and the
		// next pass gives the pods their identity.
		return identityResult{resolved: true, status: held, deploy: true,
			cond: identityCond(resource.ConditionUnknown, ReasonIdentityPending, "waiting for the environment to be ready for the identity")}, nil
	case errors.Is(err, ErrIdentityUnsupported):
		return keep(unsupported, nil)
	case err != nil:
		return failed("setting up the identity on the platform", err)
	}
	grants, err := r.workloadGrants(ctx, principal, ownerOf(env.Metadata, resource.KindProject))
	if err != nil {
		return identityResult{}, fmt.Errorf("work out Deployment %s's grants: %w", d.Metadata.ID, err)
	}
	access := WorkloadAccess{PrincipalID: principal, Partition: pi.Partition, Subject: pi.Subject, Grants: grants}
	switch err := wa.EnsureWorkloadAccess(ctx, access); {
	case errors.Is(err, ErrProviderNotReady):
		return keep(secretsNotReady, nil)
	case errors.Is(err, ErrIdentityUnsupported):
		return keep(unsupported, nil)
	case err != nil:
		return failed("giving the identity its access", err)
	}
	return identityResult{
		resolved: true,
		cond:     identityCond(resource.ConditionTrue, ReasonIdentityReady, grantsMessage(grants)),
		status: &resource.DeploymentIdentityStatus{PrincipalID: principal,
			PlatformIdentity: pi.Partition + "/" + pi.Subject, AccessVersion: WorkloadAccessVersion(access)},
		pod:    &PodIdentity{Subject: pi.Subject, SignIn: sign},
		deploy: true,
		access: access,
	}, nil
}

// grantsMessage says what the identity reaches: counts only, so it
// changes only when the grants do.
func grantsMessage(grants []WorkloadGrant) string {
	if len(grants) == 0 {
		return "no role assignment gives the identity a Secret yet"
	}
	rw := 0
	for _, g := range grants {
		if g.Access == AccessReadWrite {
			rw++
		}
	}
	return fmt.Sprintf("the identity reaches %d Secret(s), %d of them read-write", len(grants), rw)
}

// workloadGrants are what principal may reach (plan decisions 2 and 4):
// each Secret in reach of projectID (in it, or at a scope on its path
// above it, "/" included) where the principal holds a value's read, or
// its write too. What an assignment covers is cut to that reach, so one
// at "/" never reaches another Project's Secrets. Sorted.
func (r *DeploymentReconciler) workloadGrants(ctx context.Context, principal, projectID string) ([]WorkloadGrant, error) {
	ref := resource.PrincipalRef{Type: resource.PrincipalWorkload, ID: principal}
	// Most identities have no assignment at first: no Secret is read.
	if has, err := r.authz.HasAssignment(ctx, ref); err != nil || !has {
		return nil, err
	}
	project := graph.ResourceRef{Kind: resource.KindProject, ID: projectID}
	path, err := r.authz.Ancestors(ctx, project)
	if err != nil {
		return nil, err
	}
	path = append(path[:len(path):len(path)], project)
	secrets, err := r.secrets.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	p := policy.Principal{Type: ref.Type, ID: ref.ID}
	var grants []WorkloadGrant
	for _, sec := range secrets {
		at := graph.ResourceRef{Kind: resource.KindSecret, ID: sec.Metadata.ID}
		above, err := r.authz.Ancestors(ctx, at)
		if err != nil {
			return nil, err
		}
		if projectID == "" || !inReach(above, project, path) {
			continue
		}
		scope := resource.Scope{Kind: resource.KindSecret, ID: sec.Metadata.ID}
		read, err := r.authz.Decide(ctx, p, actionSecretValueRead, scope)
		if err != nil {
			return nil, err
		}
		if read.Effect != policy.Allow {
			continue
		}
		write, err := r.authz.Decide(ctx, p, actionSecretValueWrite, scope)
		if err != nil {
			return nil, err
		}
		access := AccessRead
		if write.Effect == policy.Allow {
			access = AccessReadWrite
		}
		grants = append(grants, WorkloadGrant{Capability: CapabilitySecrets, Resource: sec, Access: access})
	}
	SortGrants(grants)
	return grants, nil
}

// inReach says whether a Secret whose owners are above sits in project or
// on its path (path: the project's ancestors and the project itself), the
// reach rule of spec 026 that workload assignments share.
func inReach(above []graph.ResourceRef, project graph.ResourceRef, path []graph.ResourceRef) bool {
	if slices.Contains(above, project) {
		return true
	}
	for _, a := range above {
		if !slices.Contains(path, a) {
			return false
		}
	}
	return true
}

// removeIdentity removes a turned-off identity (plan decision 8). Its
// access and role assignments go at once, on every pass until that
// succeeds: revoking is the safe direction. Its platform identity goes
// only on a pass whose Deploy ran (deployed), so the platform has been
// asked to run the pods without it first; until then the status keeps
// the principal. Every step counts missing as done, so it's retried as a
// whole; once all are done, the identity and its condition go.
func (r *DeploymentReconciler) removeIdentity(ctx context.Context, d resource.Deployment, deployed bool) identityResult {
	principal := heldPrincipal(d)
	pending := func(cond *resource.Condition, err error) identityResult {
		return identityResult{resolved: true, cond: cond, status: d.Status.Identity, deploy: true, err: err}
	}
	if r.revoke == nil {
		// Identities were never wired, so none was given anything.
		return identityResult{resolved: true, deploy: true}
	}
	reason := fmt.Sprintf("Deployment %s's identity was turned off", d.Metadata.ID)
	revokeErr := r.revoke(ctx, principal, reason)
	var platformErr error
	if ip, ok := r.provider.(IdentityProvider); ok && deployed {
		comp, err := r.comps.Get(ctx, d.Spec.Component)
		switch {
		case errors.Is(err, store.ErrNotFound):
			// The Deployment goes with its Component: UndeployCleanup
			// removes the platform identity with it.
		case err != nil:
			platformErr = err
		default:
			if err := ip.DeleteIdentity(ctx, comp, d); err != nil && !errors.Is(err, ErrIdentityUnsupported) {
				platformErr = fmt.Errorf("remove Deployment %s's platform identity: %w", d.Metadata.ID, err)
			}
		}
	}
	err := errors.Join(revokeErr, platformErr)
	switch {
	case err == nil && !deployed:
		return pending(identityCond(resource.ConditionUnknown, ReasonIdentityPending,
			"its access is removed; the rest of the turned-off identity goes once the Deployment runs without it"), nil)
	case err == nil:
		return identityResult{resolved: true, deploy: true}
	case onlyNotReady(err):
		return pending(identityCond(resource.ConditionUnknown, ReasonProviderNotReady,
			"removing the turned-off identity waits for the secrets capability and the application platform"), nil)
	default:
		return pending(identityCond(resource.ConditionFalse, ReasonIdentityFailed, "removing the turned-off identity failed; retrying"), err)
	}
}

// onlyNotReady says whether err, and every error it joins, is a provider
// that isn't ready: a wait, not a failure.
func onlyNotReady(err error) bool {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range j.Unwrap() {
			if !onlyNotReady(e) {
				return false
			}
		}
		return true
	}
	return errors.Is(err, ErrProviderNotReady)
}

// identityIndex is the Deployments that have an identity, or are removing
// one: the ones a change in what identities may reach wakes. It's kept by
// the reconciler's own passes, so after a restart it fills within one
// resync, which is also the backstop for anything it misses.
type identityIndex struct {
	mu  sync.Mutex
	ids map[string]struct{}
}

func (x *identityIndex) note(id string, has bool) {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !has {
		delete(x.ids, id)
		return
	}
	if x.ids == nil {
		x.ids = map[string]struct{}{}
	}
	x.ids[id] = struct{}{}
}

func (x *identityIndex) list() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	out := make([]string, 0, len(x.ids))
	for id := range x.ids {
		out = append(out, id)
	}
	return out
}

// writerIndex is the Secrets each Deployment's identity was given write
// access to, by Deployment ID: the Secrets a workload may write, whose
// noticed writes are labelled a workload's (spec 036 plan decision 14).
// Like identityIndex, it's kept by the reconciler's own passes, so after
// a restart it fills within one resync; until then a workload's write is
// still noticed, with its writer unknown.
type writerIndex struct {
	mu      sync.Mutex
	secrets map[string][]string
}

// note records d's read-write Secrets, replacing what it had.
func (x *writerIndex) note(deploymentID string, grants []WorkloadGrant) {
	var ids []string
	for _, g := range grants {
		if g.Capability == CapabilitySecrets && g.Access == AccessReadWrite {
			ids = append(ids, g.Resource.Metadata.ID)
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if len(ids) == 0 {
		delete(x.secrets, deploymentID)
		return
	}
	if x.secrets == nil {
		x.secrets = map[string][]string{}
	}
	x.secrets[deploymentID] = ids
}

func (x *writerIndex) forget(deploymentID string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	delete(x.secrets, deploymentID)
}

func (x *writerIndex) has(secretID string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, ids := range x.secrets {
		if slices.Contains(ids, secretID) {
			return true
		}
	}
	return false
}

// noteWriters keeps writers current after a pass: the access just given
// (id.access, set only when the Secrets capability took it), or none once
// the identity is turned off (its access is revoked at once). A pass that
// gave nothing leaves the last access recorded, as the capability does.
func (r *DeploymentReconciler) noteWriters(d resource.Deployment, id identityResult) {
	switch {
	case !d.Spec.IdentityOn():
		r.writers.forget(d.Metadata.ID)
	case id.access.PrincipalID != "":
		r.writers.note(d.Metadata.ID, id.access.Grants)
	}
}

// WorkloadMayWrite says whether some Deployment's identity was given
// write access to the Secret secretID (Secrets Officer), as this
// reconciler's passes last gave it. For SecretReconciler.UseWorkloadWriters.
func (r *DeploymentReconciler) WorkloadMayWrite(secretID string) bool {
	return r.writers.has(secretID)
}

// WatchAccess wakes every Deployment with an identity when what an
// identity may reach can change: a role assignment made, changed or
// removed, or a Secret created or deleted (plan decision 4). An event
// carries only an ID, and a removed assignment can't be read any more, so
// it wakes them all rather than the one it names; assignment changes are
// rare. On an assignment change, before runs first (the policy engine's
// Invalidate), so a woken pass decides on the new assignments whatever
// order the bus runs its handlers in. It only enqueues, as bus handlers
// must be quick; resync is the backstop.
func (r *DeploymentReconciler) WatchAccess(bus event.Bus, enqueue func(graph.ResourceRef), before func()) (stop func()) {
	wake := func() {
		for _, id := range r.identities.list() {
			enqueue(graph.ResourceRef{Kind: resource.KindDeployment, ID: id})
		}
	}
	stopA := bus.Subscribe(resource.KindRoleAssignment, func(event.Event) {
		if before != nil {
			before()
		}
		wake()
	})
	stopS := bus.Subscribe(resource.KindSecret, func(e event.Event) {
		if e.Type == event.EventCreated || e.Type == event.EventDeleted {
			wake()
		}
	})
	return func() { stopA(); stopS() }
}

// optionalCondUnchanged says whether conditions already hold want for its
// type (nil: none of typ at all). Messages name Serendip's own state, so a
// new one is news.
func optionalCondUnchanged(conditions []resource.Condition, typ string, want *resource.Condition) bool {
	existing := findCondition(conditions, typ)
	if want == nil {
		return existing == nil
	}
	return existing != nil && existing.Status == want.Status && existing.Reason == want.Reason && existing.Message == want.Message
}

// setOptionalCond puts want in conditions, or removes typ for nil.
func setOptionalCond(conditions []resource.Condition, typ string, want *resource.Condition) []resource.Condition {
	if want == nil {
		return removeCondition(conditions, typ)
	}
	return upsertCondition(conditions, keepTransitionTime(conditions, *want))
}

func identityStatusEqual(a, b *resource.DeploymentIdentityStatus) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
