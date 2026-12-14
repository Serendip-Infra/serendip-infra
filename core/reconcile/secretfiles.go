package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Secret files (spec 036 plan decision 5): a Deployment's pods mount keys
// of Secrets as files, which the pod's node reads through the Deployment's
// own identity. Serendip never hands the values on: it checks that each
// named key is there (reading a value in memory only when the references
// or a Secret's last write change, and dropping it at once), gives the
// platform the mount's source from the Secrets capability, and reports
// SecretFilesDelivered. Messages name Secrets, files and keys, never a
// value.

// conditionSecretFilesDelivered reports whether a Deployment's secret
// files are in place. It's present while the Deployment names any, and
// until their source is removed after the last one goes.
const conditionSecretFilesDelivered = "SecretFilesDelivered"

// Reasons of the SecretFilesDelivered condition (plan decision 5), in the
// order they're checked, beside the shared ReasonUnsupported,
// ReasonProviderNotReady, ReasonSecretHasNoValue, ReasonSecretReadFailed,
// ReasonNeedsNewRelease, ReasonPending and ReasonIdentityFailed.
const (
	// ReasonIdentityOff: the Deployment's identity is off, so nothing can
	// mount its files. Its pods run without them.
	ReasonIdentityOff = "IdentityOff"
	// ReasonIdentityNotReady: the identity is on but not ready; its own
	// condition says why.
	ReasonIdentityNotReady = "IdentityNotReady"
	// ReasonPackageNotInstalled: the package that mounts secret files
	// isn't installed.
	ReasonPackageNotInstalled = "PackageNotInstalled"
	// ReasonNotAuthorized: the identity holds no role on a named Secret.
	ReasonNotAuthorized = "NotAuthorized"
	// ReasonFileSecretNotFound: a named Secret is gone.
	ReasonFileSecretNotFound = "NotFound"
	// ReasonFileKeyNotFound: a named key isn't in its Secret's value.
	ReasonFileKeyNotFound = "KeyNotFound"
	// ReasonMountFailed: a pod of the current rollout can't mount the
	// files (the platform's mount failure; its own words aren't kept, as
	// they could echo a path).
	ReasonMountFailed = "MountFailed"
	// ReasonSecretFilesDelivered: the platform has the files' source and
	// the pods mount them.
	ReasonSecretFilesDelivered = "Delivered"
)

// SecretFilesState is whether pods can mount secret files now: the
// optional package that mounts them, and how a changed value reaches a
// mounted file.
type SecretFilesState struct {
	// Installed: the package is installed, ready or not.
	Installed bool
	// Ready: pods can mount secret files.
	Ready bool
	// Refresh says how a changed value reaches a mounted file, for people
	// ("files refresh within about 3m30s of a change").
	Refresh string
}

// SecretFilesSupport answers SecretFilesState; cmd/serendipd reads it from
// the package's record.
type SecretFilesSupport func(ctx context.Context) (SecretFilesState, error)

// UseSecretFiles wires the secret-files package's state into the
// Deployment reconciler. Without it, a Deployment with secret files
// reports Unsupported.
func (r *DeploymentReconciler) UseSecretFiles(support SecretFilesSupport) *DeploymentReconciler {
	r.filesSupport = support
	return r
}

// filesResult is what one pass decided about a Deployment's secret files:
//   - resolved: whether it decided anything (when not, status keeps the
//     condition and the files' status as they were);
//   - cond: the SecretFilesDelivered condition, nil for none;
//   - status: the files' status to record, nil for none;
//   - pod: the mount Deploy gives the pods, nil for none;
//   - deploy: whether Deploy may run (false keeps the pods as they are);
//   - remove: the last file went, so the files' source goes once a Deploy
//     has run without it;
//   - err: an unexpected failure, returned once the state is written.
type filesResult struct {
	resolved bool
	cond     *resource.Condition
	status   *resource.SecretFilesStatus
	pod      *PodSecretFiles
	deploy   bool
	remove   bool
	err      error
}

func filesCond(status resource.ConditionStatus, reason, msg string) *resource.Condition {
	return &resource.Condition{Type: conditionSecretFilesDelivered, Status: status, Reason: reason, Message: msg, LastTransitionTime: time.Now()}
}

// notDeployed is f for a pass whose Deploy didn't run with the files: a
// Delivered becomes a wait, since the pods don't have them yet.
func (f filesResult) notDeployed() filesResult {
	if f.cond != nil && f.cond.Status == resource.ConditionTrue {
		f.cond = filesCond(resource.ConditionUnknown, ReasonPending, "waiting for the Deployment to run with its secret files")
	}
	f.pod = nil
	return f
}

// checkSecretFiles decides d's secret files before Deploy, in plan decision
// 5's order: the identity, the package, the identity's grants, the
// Secrets, their values and keys, then the files' source. id is this pass's
// identity. Nothing is written to the platform here: the source is applied
// only when Deploy is about to run (applySecretFiles), so pods held back by
// anything keep what they mount.
func (r *DeploymentReconciler) checkSecretFiles(ctx context.Context, comp resource.Component, d resource.Deployment, id identityResult) (filesResult, error) {
	merged := resource.MergeSecretFiles(comp.Spec.SecretFiles, d.Spec.Overrides.SecretFiles)
	if merged == nil {
		r.fileChecks.forget(d.Metadata.ID)
		if findCondition(d.Status.Conditions, conditionSecretFilesDelivered) == nil && d.Status.SecretFiles == nil {
			return filesResult{resolved: true, deploy: true}, nil
		}
		return filesResult{deploy: true, remove: true}, nil
	}
	secs, missing, status, err := r.fileSecrets(ctx, merged)
	if err != nil {
		return filesResult{}, err
	}
	result := func(deploy bool, c *resource.Condition) (filesResult, error) {
		return filesResult{resolved: true, cond: c, status: status, deploy: deploy}, nil
	}
	if !d.Spec.IdentityOn() {
		// The pods run without the files: holding them back would also hold
		// back the removal of an identity just turned off.
		return result(true, filesCond(resource.ConditionFalse, ReasonIdentityOff,
			"the Deployment's identity is off: turn it on, and give it Secrets User on the Secrets, so its pods can mount secret files"))
	}
	if id.pod == nil {
		return result(id.deploy, filesIdentityCond(id.cond))
	}
	if r.filesSupport == nil {
		return result(false, filesCond(resource.ConditionFalse, ReasonUnsupported, "this platform can't mount secret files"))
	}
	pkg, err := r.filesSupport(ctx)
	if err != nil {
		return filesResult{}, fmt.Errorf("read the secret-files package's state: %w", err)
	}
	switch {
	case !pkg.Installed:
		return result(false, filesCond(resource.ConditionFalse, ReasonPackageNotInstalled,
			"the secret-files package isn't installed: install it so pods can mount secret files"))
	case !pkg.Ready:
		return result(false, filesCond(resource.ConditionUnknown, ReasonProviderNotReady, "waiting for the secret-files package to be ready"))
	}
	for _, sid := range resource.SecretFilesSecretIDs(merged) {
		if _, ok := secs[sid]; ok && !granted(id.access.Grants, sid) {
			return result(false, filesCond(resource.ConditionFalse, ReasonNotAuthorized,
				fmt.Sprintf("the identity has no role on Secret %s (%s): assign it Secrets User there", sid, fileUses(merged, sid))))
		}
	}
	if len(missing) > 0 {
		return result(false, filesCond(resource.ConditionFalse, ReasonFileSecretNotFound,
			fmt.Sprintf("Secret %s not found (%s)", missing[0], fileUses(merged, missing[0]))))
	}
	for _, sid := range resource.SecretFilesSecretIDs(merged) {
		if secs[sid].Status.LastSyncedAt == nil {
			return result(false, filesCond(resource.ConditionFalse, ReasonSecretHasNoValue,
				fmt.Sprintf("Secret %s has no value yet (%s)", sid, fileUses(merged, sid))))
		}
	}
	if c := r.checkFileKeys(ctx, d.Metadata.ID, merged, secs); c != nil {
		return result(false, c)
	}
	sourcer, ok := r.values.(SecretFilesSourcer)
	if !ok {
		return result(false, filesCond(resource.ConditionFalse, ReasonUnsupported, "the secrets capability can't serve secret files"))
	}
	refs := make([]SecretFileRef, len(merged.Files))
	for i, f := range merged.Files {
		refs[i] = SecretFileRef{Name: f.Name, Secret: secs[f.Secret], Key: f.Key}
	}
	src, err := sourcer.SecretFilesSource(ctx, id.access, refs)
	switch {
	case errors.Is(err, ErrProviderNotReady):
		return result(false, filesCond(resource.ConditionUnknown, ReasonProviderNotReady, providerNotReadyMessage("secrets")))
	case errors.Is(err, ErrIdentityUnsupported):
		return result(false, filesCond(resource.ConditionFalse, ReasonUnsupported, "the secrets capability can't serve secret files"))
	case err != nil:
		f, _ := result(false, filesCond(resource.ConditionFalse, ReasonIdentityFailed, "setting up the secret files' source failed; retrying"))
		f.err = fmt.Errorf("Deployment %s's secret files: their source: %w", d.Metadata.ID, err)
		return f, nil
	}
	f, _ := result(true, filesCond(resource.ConditionTrue, ReasonSecretFilesDelivered,
		fmt.Sprintf("%d file(s) in %s; %s", len(merged.Files), merged.MountPath, pkg.Refresh)))
	f.pod = &PodSecretFiles{MountPath: merged.MountPath, Source: src}
	return f, nil
}

// filesIdentityCond is the files' condition while the identity is on but
// wasn't given to the pods on this pass: the identity's own condition says
// why. A provider that isn't ready, or a platform that can't, says so
// here too.
func filesIdentityCond(idCond *resource.Condition) *resource.Condition {
	if idCond == nil {
		return filesCond(resource.ConditionUnknown, ReasonIdentityNotReady, "waiting for the identity")
	}
	switch idCond.Reason {
	case ReasonProviderNotReady, ReasonUnsupported:
		return filesCond(idCond.Status, idCond.Reason, idCond.Message)
	}
	return filesCond(idCond.Status, ReasonIdentityNotReady, fmt.Sprintf("waiting for the identity (IdentityReady: %s)", idCond.Reason))
}

// fileSecrets reads the Secrets merged names: those found, the IDs not
// found, and the files' status (when a named value last changed).
func (r *DeploymentReconciler) fileSecrets(ctx context.Context, merged *resource.SecretFiles) (map[string]resource.Secret, []string, *resource.SecretFilesStatus, error) {
	secs := map[string]resource.Secret{}
	var missing []string
	var changed *time.Time
	for _, sid := range resource.SecretFilesSecretIDs(merged) {
		if r.secrets == nil {
			missing = append(missing, sid)
			continue
		}
		sec, err := r.secrets.Get(ctx, sid)
		if errors.Is(err, store.ErrNotFound) {
			missing = append(missing, sid)
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		secs[sid] = sec
		if w := sec.Status.LastSyncedAt; w != nil && (changed == nil || w.After(*changed)) {
			t := w.UTC()
			changed = &t
		}
	}
	var status *resource.SecretFilesStatus
	if changed != nil {
		status = &resource.SecretFilesStatus{ValueChangedAt: changed}
	}
	return secs, missing, status, nil
}

// granted says whether grants give any access to Secret sid.
func granted(grants []WorkloadGrant, sid string) bool {
	return slices.ContainsFunc(grants, func(g WorkloadGrant) bool {
		return g.Capability == CapabilitySecrets && g.Resource.Metadata.ID == sid
	})
}

// checkFileKeys checks that every named key is in its Secret's value: nil
// when they are, else the condition. Values are read only when the
// references or a Secret's last write differ from the last check that
// read them, and dropped at once.
func (r *DeploymentReconciler) checkFileKeys(ctx context.Context, deploymentID string, merged *resource.SecretFiles, secs map[string]resource.Secret) *resource.Condition {
	version := fileCheckVersion(merged, secs)
	if c, ok := r.fileChecks.get(deploymentID, version); ok {
		return c
	}
	if r.values == nil {
		return filesCond(resource.ConditionFalse, ReasonUnsupported, "this platform can't mount secret files")
	}
	values := map[string]map[string]any{}
	defer func() {
		for _, v := range values {
			clear(v)
		}
	}()
	var found *resource.Condition
	for _, f := range merged.Files {
		v, ok := values[f.Secret]
		if !ok {
			read, err := r.values.ReadValue(ctx, secs[f.Secret])
			if errors.Is(err, ErrProviderNotReady) {
				return filesCond(resource.ConditionUnknown, ReasonProviderNotReady, providerNotReadyMessage("secrets"))
			}
			if err != nil {
				// The provider's words aren't kept: a message here only
				// ever names a Secret, a file and a key.
				return filesCond(resource.ConditionUnknown, ReasonSecretReadFailed, fmt.Sprintf("can't read Secret %s's value; retrying", f.Secret))
			}
			v, values[f.Secret] = read, read
		}
		if _, ok := v[f.Key]; !ok {
			found = filesCond(resource.ConditionFalse, ReasonFileKeyNotFound,
				fmt.Sprintf("Secret %s has no key %q (for file %s)", f.Secret, f.Key, f.Name))
			break
		}
	}
	r.fileChecks.put(deploymentID, version, found)
	return found
}

// fileCheckVersion is a hash of the references and each named Secret's
// last write: metadata only.
func fileCheckVersion(merged *resource.SecretFiles, secs map[string]resource.Secret) string {
	h := sha256.New()
	for _, f := range merged.Files {
		var w int64
		if t := secs[f.Secret].Status.LastSyncedAt; t != nil {
			w = t.UTC().UnixNano()
		}
		fmt.Fprintf(h, "%d:%s|%d:%s|%d:%s|%d\n", len(f.Name), f.Name, len(f.Secret), f.Secret, len(f.Key), f.Key, w)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// fileUses names the files and keys that use one Secret, for a message:
// names only, never a value. For example `for file tls.key, key "key"`.
func fileUses(merged *resource.SecretFiles, sid string) string {
	var uses []string
	for _, f := range merged.Files {
		if f.Secret == sid {
			uses = append(uses, fmt.Sprintf("file %s, key %q", f.Name, f.Key))
		}
	}
	return "for " + strings.Join(uses, "; ")
}

// applySecretFiles gives the platform f's source right before Deploy, and
// returns f as Deploy should see it: with the mount, or without it and why.
// A platform that isn't ready, or a failure, holds Deploy back.
func (r *DeploymentReconciler) applySecretFiles(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, f filesResult) filesResult {
	if f.pod == nil {
		return f
	}
	ip, ok := r.provider.(IdentityProvider)
	if !ok {
		f.pod, f.deploy = nil, false
		f.cond = filesCond(resource.ConditionFalse, ReasonUnsupported, "this platform can't mount secret files")
		return f
	}
	err := ip.EnsureSecretFiles(ctx, comp, env, d, f.pod)
	switch {
	case err == nil:
		return f
	case errors.Is(err, ErrProviderNotReady):
		f.pod, f.deploy = nil, false
		f.cond = filesCond(resource.ConditionUnknown, ReasonProviderNotReady, providerNotReadyMessage(applicationPlatformCapability))
	case errors.Is(err, ErrIdentityPending):
		// A first deploy: Deploy makes the Environment's place, and the
		// next pass mounts the files.
		f.pod = nil
		f.cond = filesCond(resource.ConditionUnknown, ReasonPending, "waiting for the environment to be ready for secret files")
	case errors.Is(err, ErrIdentityUnsupported):
		f.pod, f.deploy = nil, false
		f.cond = filesCond(resource.ConditionFalse, ReasonUnsupported, "this platform can't mount secret files")
	default:
		f.pod, f.deploy = nil, false
		f.cond = filesCond(resource.ConditionFalse, ReasonIdentityFailed, "setting up the secret files on the platform failed; retrying")
		f.err = fmt.Errorf("Deployment %s's secret files: %w", d.Metadata.ID, err)
	}
	return f
}

// removeSecretFiles removes the files' source once the last file went and
// a Deploy has run without them (deployed). Until then, or while it fails,
// status keeps the condition, so it's retried.
func (r *DeploymentReconciler) removeSecretFiles(ctx context.Context, comp resource.Component, env resource.Environment, d resource.Deployment, f filesResult, deployed bool) filesResult {
	if !f.remove || !deployed {
		return f
	}
	if ip, ok := r.provider.(IdentityProvider); ok {
		switch err := ip.EnsureSecretFiles(ctx, comp, env, d, nil); {
		case err == nil, errors.Is(err, ErrIdentityUnsupported):
		case errors.Is(err, ErrProviderNotReady):
			return f
		default:
			f.err = fmt.Errorf("remove Deployment %s's secret files: %w", d.Metadata.ID, err)
			return f
		}
	}
	return filesResult{resolved: true, deploy: true}
}

// afterDeploy is f once Deploy ran with obs: a release too old for
// identities ignores the mount, and a pod that can't mount it says so.
func (f filesResult) afterDeploy(obs DeploymentObservation) filesResult {
	if f.pod == nil || f.cond == nil || f.cond.Status != resource.ConditionTrue {
		return f
	}
	switch {
	case obs.Reason == ReasonNeedsNewRelease:
		f.cond = filesCond(resource.ConditionFalse, ReasonNeedsNewRelease, obs.Message)
	case obs.SecretFilesMountFailed:
		f.cond = filesCond(resource.ConditionFalse, ReasonMountFailed,
			"a pod can't mount the secret files (FailedMount); its events say why")
	}
	return f
}

// fileCheckCache remembers, per Deployment, the last key check that read
// values: for which references and writes (its version), and what it found
// (nil: every key is there). In memory: after a restart each Deployment's
// values are read once more.
type fileCheckCache struct {
	mu sync.Mutex
	m  map[string]fileCheck
}

type fileCheck struct {
	version string
	found   *resource.Condition
}

func (c *fileCheckCache) get(id, version string) (*resource.Condition, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	got, ok := c.m[id]
	if !ok || got.version != version {
		return nil, false
	}
	return got.found, true
}

func (c *fileCheckCache) put(id, version string, found *resource.Condition) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]fileCheck{}
	}
	c.m[id] = fileCheck{version: version, found: found}
}

func (c *fileCheckCache) forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.m, id)
}

func secretFilesStatusEqual(a, b *resource.SecretFilesStatus) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.ValueChangedAt == nil || b.ValueChangedAt == nil {
		return a.ValueChangedAt == b.ValueChangedAt
	}
	return a.ValueChangedAt.Equal(*b.ValueChangedAt)
}
