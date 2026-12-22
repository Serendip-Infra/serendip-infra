package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Reasons of a BackupVault's Ready Condition (spec 032), besides
// ReasonUnreachable.
const (
	ReasonVaultVerified     = "Verified"
	ReasonBadCredentials    = "BadCredentials"
	ReasonNoSuchBucket      = "NoSuchBucket"
	ReasonOnThisCluster     = "OnThisCluster"
	ReasonAddressRefused    = "AddressRefused"
	ReasonLocationUnknown   = "LocationUnknown"
	ReasonMissingPermission = "MissingPermission"
	ReasonWrongRegion       = "WrongRegion"
	ReasonBadCertificate    = "BadCertificate"
	ReasonClockSkew         = "ClockSkew"
	ReasonUnexpectedAnswer  = "UnexpectedAnswer"
	ReasonSecretUnreadable  = "SecretUnreadable"
)

// How often a vault is checked again when nothing about it changed. A check
// holds the engine for up to vaultCheckTimeout, so failures wait too; a
// change to the vault or one of its Secrets is checked at once.
const (
	vaultCheckTimeout = 8 * time.Second
	vaultRecheckReady = 24 * time.Hour
	vaultRecheckFails = 5 * time.Minute
)

// BackupAccess is what a provider needs to reach a vault. It holds
// credentials: never log it or put it in an error.
type BackupAccess struct {
	VaultID                          string
	Endpoint, Bucket, Prefix, Region string
	CACertificate                    string
	AccessKey, SecretKey             string
	// EncryptionKey is set only for a run, never for a check.
	EncryptionKey string
}

// VaultError is why a vault can't be used: one of the reasons above, and a
// sentence for people that names no credential.
type VaultError struct{ Reason, Message string }

func (e *VaultError) Error() string { return e.Reason + ": " + e.Message }

// BackupProvider is the Storage (backup) capability.
type BackupProvider interface {
	// CheckVault writes, reads, lists and deletes a test object. A vault
	// that can't be used is a *VaultError.
	CheckVault(ctx context.Context, a BackupAccess) error
}

// SecretStrings reads a Secret's value as one string.
type SecretStrings func(ctx context.Context, id string) (string, error)

// BackupVaultReconciler checks that each vault can be used, and drops a key
// confirmation once the key's value has changed.
type BackupVaultReconciler struct {
	vaults   store.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	secrets  store.Store[resource.SecretSpec, resource.SecretStatus]
	read     SecretStrings
	provider BackupProvider
	now      func() time.Time

	mu sync.Mutex
	// checked is each vault's last check in this process. A restart
	// checks once more.
	checked map[string]vaultCheck

	search *SearchStores
	guard  *VaultGuard
}

// UseGuard keeps the check from writing its test object to a vault another
// install has taken over (spec 038 plan decision 7).
func (r *BackupVaultReconciler) UseGuard(g *VaultGuard) *BackupVaultReconciler {
	r.guard = g
	return r
}

type vaultCheck struct {
	input string
	next  time.Time
}

func NewBackupVaultReconciler(
	vaults store.Store[resource.BackupVaultSpec, resource.BackupVaultStatus],
	secrets store.Store[resource.SecretSpec, resource.SecretStatus],
	read SecretStrings, provider BackupProvider, now func() time.Time,
) *BackupVaultReconciler {
	return &BackupVaultReconciler{vaults: vaults, secrets: secrets, read: read, provider: provider, now: now, checked: map[string]vaultCheck{}}
}

var _ Reconciler = (*BackupVaultReconciler)(nil)

// Reconcile checks the vault, then takes a search of it one step on.
func (r *BackupVaultReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	err := r.reconcileCheck(ctx, ref)
	if _, again := errors.AsType[RequeueAfter](err); err != nil && !again {
		return err
	}
	if serr := r.searchStep(ctx, ref.ID); serr != nil {
		return serr
	}
	return err
}

func (r *BackupVaultReconciler) reconcileCheck(ctx context.Context, ref graph.ResourceRef) error {
	v, err := r.vaults.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		r.mu.Lock()
		delete(r.checked, ref.ID)
		r.mu.Unlock()
		return nil
	}
	if err != nil {
		return err
	}
	written, err := r.valuesWritten(ctx, v.Spec)
	if err != nil {
		return err
	}
	next := v.Status
	next.Conditions = slices.Clone(next.Conditions) // upsertCondition edits in place
	if c := next.KeyConfirmation; c != nil && writtenAt(c.ValueWrittenAt) != written[v.Spec.EncryptionKeySecretID] {
		next.KeyConfirmed, next.KeyConfirmation = false, nil
	}
	s := v.Spec
	// A takeover found by a backup is shown at once (spec 038 decision 7).
	taken, err := r.guard.TakenBy(ctx, v.Metadata.ID, s.Location())
	if err != nil {
		return err
	}
	input := fmt.Sprintf("%q", []any{s.Endpoint, s.Bucket, s.Prefix, s.Region, s.CACertificate,
		s.AccessKeySecretID, written[s.AccessKeySecretID], s.SecretKeySecretID, written[s.SecretKeySecretID], taken})
	now := r.now()
	r.mu.Lock()
	last := r.checked[ref.ID]
	r.mu.Unlock()
	if last.input == input && now.Before(last.next) {
		return r.write(ctx, v, next)
	}

	cond, again, err := r.check(ctx, v)
	if err != nil {
		return err
	}
	cond.LastTransitionTime = now
	existing := findCondition(next.Conditions, conditionReady)
	if existing == nil || existing.Status != cond.Status || existing.Reason != cond.Reason || existing.Message != cond.Message {
		next.Conditions = upsertCondition(next.Conditions, keepTransitionTime(next.Conditions, cond))
	}
	wait := vaultRecheckFails
	if cond.Status == resource.ConditionTrue {
		at := now.UTC()
		next.LastVerified, wait = &at, vaultRecheckReady
	}
	if err := r.write(ctx, v, next); err != nil {
		return err
	}
	if !again {
		r.mu.Lock()
		r.checked[ref.ID] = vaultCheck{input: input, next: now.Add(wait)}
		r.mu.Unlock()
	}
	return requeueWhen(nil, again)
}

// valuesWritten is when each of the vault's Secrets last had its value
// written, "" for one that's missing or empty. It moves with every write
// Serendip makes or notices, whether or not the provider numbers values.
func (r *BackupVaultReconciler) valuesWritten(ctx context.Context, s resource.BackupVaultSpec) (map[string]string, error) {
	out := map[string]string{}
	for _, id := range s.SecretIDs() {
		sec, err := r.secrets.Get(ctx, id)
		if errors.Is(err, store.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out[id] = writtenAt(sec.Status.LastSyncedAt)
	}
	return out, nil
}

func writtenAt(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// check asks the provider about v. again is true when the answer waits for
// Serendip's own setup rather than for the store.
func (r *BackupVaultReconciler) check(ctx context.Context, v resource.BackupVault) (cond resource.Condition, again bool, err error) {
	cond = resource.Condition{Type: conditionReady, Status: resource.ConditionFalse}
	s := v.Spec
	a := BackupAccess{VaultID: v.Metadata.ID, Endpoint: s.Endpoint, Bucket: s.Bucket, Prefix: s.Prefix, Region: s.Region, CACertificate: s.CACertificate}
	for _, f := range []struct {
		field, id string
		to        *string
	}{{"accessKeySecretId", s.AccessKeySecretID, &a.AccessKey}, {"secretKeySecretId", s.SecretKeySecretID, &a.SecretKey}} {
		value, rerr := r.read(ctx, f.id)
		if errors.Is(rerr, ErrProviderNotReady) {
			cond.Status, cond.Reason, cond.Message = resource.ConditionUnknown, ReasonProviderNotReady, providerNotReadyMessage("secrets")
			return cond, true, nil
		}
		if rerr != nil || value == "" {
			// The cause may come from the Secrets provider: logged, never
			// shown.
			log.Printf("reconcile: backup vault %s: read %s: %v", v.Metadata.ID, f.field, rerr)
			cond.Reason, cond.Message = ReasonSecretUnreadable, f.field+`: the Secret has no value that can be read; write one under the key "value"`
			return cond, false, nil
		}
		if strings.TrimSpace(value) != value || strings.ContainsFunc(value, unicode.IsControl) {
			cond.Reason, cond.Message = ReasonSecretUnreadable, f.field+": the Secret's value has a space or a line break at an end, or a control character in it; write it again without"
			return cond, false, nil
		}
		*f.to = value
	}
	reason, message, gerr := r.guard.Check(ctx, a)
	if gerr != nil {
		return cond, false, gerr
	}
	if reason != "" {
		cond.Reason, cond.Message = reason, message
		if reason == ReasonLocationUnknown {
			cond.Status, again = resource.ConditionUnknown, true
		}
		return cond, again, nil
	}
	cctx, cancel := context.WithTimeout(ctx, vaultCheckTimeout)
	defer cancel()
	cerr := r.provider.CheckVault(cctx, a)
	if ctx.Err() != nil {
		return cond, false, ctx.Err() // serendipd is stopping
	}
	ve, refused := errors.AsType[*VaultError](cerr)
	switch {
	case cerr == nil:
		cond.Status, cond.Reason = resource.ConditionTrue, ReasonVaultVerified
		cond.Message = "a test object was written, read, listed and deleted. The address isn't one of this cluster's own; Serendip can't tell whether it leads back here another way, such as through a proxy"
	case refused:
		cond.Reason, cond.Message = ve.Reason, ve.Message
		if ve.Reason == ReasonLocationUnknown {
			cond.Status, again = resource.ConditionUnknown, true
		}
	default:
		log.Printf("reconcile: backup vault %s: check: %v", v.Metadata.ID, cerr)
		cond.Reason, cond.Message = "CheckFailed", "the check couldn't run; serendipd's log has the cause"
	}
	return cond, again, nil
}

// write stores next if it differs from what v has.
func (r *BackupVaultReconciler) write(ctx context.Context, v resource.BackupVault, next resource.BackupVaultStatus) error {
	if reflect.DeepEqual(v.Status, next) {
		return nil
	}
	v.Status = next
	_, err := r.vaults.Update(ctx, v)
	return err
}
