package reconcile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// conditionReachable is the one Condition.Type SecretReconciler sets, and
// is shared with ComponentReconciler, where it means an exposed port can be
// reached from outside the cluster. For Secrets it's named "Reachable", not "Synced" -- there is no desired value in
// SecretSpec to compare against (resource.SecretSpec's own doc
// comment), only existence to observe. A "Synced" name would wrongly
// imply a value-matching guarantee this Reconciler cannot make
// (constitution rule 6, honest capability reporting).
const conditionReachable = "Reachable"

// SecretsProvider is the capability-shaped interface SecretReconciler
// drives -- capability-shaped interfaces live alongside their
// kind-shaped Reconciler (core/reconcile/CLAUDE.md), same as
// HealthChecker/StorageProvider living next to their own Reconcilers.
// Uses only core/resource types -- no OpenBao/Vault-specific concept
// (a "mount", a Shamir key share, ...) appears here; that knowledge
// belongs entirely to whichever providers/ package implements this
// interface.
//
// Exists, not Ensure: unlike StorageProvider.Ensure (which provisions a
// PV/PVC that didn't exist), there is nothing analogous to provision
// here -- the KV v2 mount this provider writes into already exists,
// set up once by spec 008's Bootstrap. All a reconcile loop can
// honestly do is observe whether a value currently exists at a
// Secret's path and report that (constitution rule 6) -- not silently
// imply a repair action that doesn't exist.
//
// WriteValue/ReadValue are called synchronously by SecretReconciler's own
// WriteValue/ReadValue methods (below), driven directly by api/, not by
// Reconcile or the engine's resync loop -- see those methods' doc
// comments for why. Delete is called by EraseValue, the clean-up an
// executed Approval runs once a Secret's record is gone (spec 019).
//
// Each Secret's value is its own: a provider stores it under the Secret's
// identity (Metadata.ID) as well as its Path, so two Secrets with the same
// Path never share a value. Authorization is decided per Secret resource,
// and a shared value would let one Secret reach another's (spec 017 T011).
type SecretsProvider interface {
	// Exists reports whether a value currently exists at sec's Path.
	Exists(ctx context.Context, sec resource.Secret) (bool, error)
	// WriteValue writes value at sec's Path, replacing any existing
	// value there.
	WriteValue(ctx context.Context, sec resource.Secret, value map[string]any) error
	// ReadValue reads the value currently at sec's Path.
	ReadValue(ctx context.Context, sec resource.Secret) (map[string]any, error)
	// Delete removes the value at sec's Path. A no-op, not an error,
	// if it doesn't exist (already deleted, or never written): erasure is
	// retried until it succeeds, so it must be idempotent.
	Delete(ctx context.Context, sec resource.Secret) error
}

// SecretReconciler drives a SecretsProvider to observe whether a
// Secret's value is currently reachable, writing a "Reachable"
// Condition back. The provider is injected as a concrete value, not
// looked up from core/provider.Registry inside Reconcile -- mirrors
// VolumeReconciler/ClusterReconciler's constructor-injected provider
// exactly (the Lookup + type-assert happens once, in cmd/serendipd's
// composition root).
type SecretReconciler struct {
	secrets  store.Store[resource.SecretSpec, resource.SecretStatus]
	provider SecretsProvider
	// written, when set, is told each Secret whose value was just written
	// (OnValueWritten; spec 026), by Serendip or, noticed, by a workload.
	written func(ctx context.Context, id string)
	// workloadMayWrite, when set, says whether some workload identity may
	// write a Secret's value (UseWorkloadWriters; spec 036).
	workloadMayWrite func(secretID string) bool
}

// UseWorkloadWriters sets f to say whether some workload identity was
// given write access to a Secret's value. A value that moved without a
// write through Serendip is then labelled a workload's write; without f,
// or when f says no, its writer is unknown. Set it once, at wiring time.
func (r *SecretReconciler) UseWorkloadWriters(f func(secretID string) bool) *SecretReconciler {
	r.workloadMayWrite = f
	return r
}

// OnValueWritten sets f to be called after each successful value write,
// with the Secret's ID: how a rotation reaches the Deployments using the
// value without waiting for resync (EnqueueSecretUsers). Their next pass
// rolls the secret variables (spec 026) and moves the secret files'
// valueChangedAt to the write (spec 036), from the Secret's lastSyncedAt.
// f must be quick.
// Set it once, at wiring time, before the reconciler is used.
func (r *SecretReconciler) OnValueWritten(f func(ctx context.Context, id string)) *SecretReconciler {
	r.written = f
	return r
}

func NewSecretReconciler(
	secrets store.Store[resource.SecretSpec, resource.SecretStatus],
	provider SecretsProvider,
) *SecretReconciler {
	return &SecretReconciler{secrets: secrets, provider: provider}
}

var _ Reconciler = (*SecretReconciler)(nil)

// Reconcile's store.ErrNotFound branch is a plain no-op, deliberately
// unlike VolumeReconciler's -- a Secret's Path is gone with its record,
// so this reconciler can't know what to erase. The delete's Approval
// records the removed Secret's spec, and the approval reconciler erases
// the value from that record (EraseValue, below; spec 019).
//
// With a provider that numbers values (SecretValueVersioner), the check is
// the value's version, not the value: one read per pass, as Exists was,
// and a version Serendip didn't record is a write it didn't make. That
// write is handled as WriteValue's is: lastSyncedAt moves and the value's
// users are woken, so secret variables roll and secret files report the
// change (spec 036 plan decision 14).
func (r *SecretReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	sec, err := r.secrets.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}

	next := sec.Status
	if l, ok := r.provider.(SecretLocator); ok {
		// "" is a provider not set up yet: the path recorded stays.
		if path := l.ProviderPath(sec); path != "" {
			next.ProviderPath = path
		}
	}
	exists, version, err := r.observeValue(ctx, sec)
	if errors.Is(err, ErrProviderNotReady) {
		return requeueWhen(r.setStatus(ctx, sec, next, resource.ConditionUnknown, ReasonProviderNotReady,
			providerNotReadyMessage("secrets")), true)
	}
	if err != nil {
		return r.setStatus(ctx, sec, next, resource.ConditionUnknown, "CheckFailed", err.Error())
	}
	written := r.noticeWrite(sec, &next, version)
	if written {
		r.attributeWrite(ctx, sec, &next, version)
	}
	status, reason := resource.ConditionFalse, "NoValueWritten"
	if exists {
		status, reason = resource.ConditionTrue, "ValueExists"
	}
	if err := r.setStatus(ctx, sec, next, status, reason, ""); err != nil {
		return err
	}
	if written && r.written != nil {
		r.written(ctx, sec.Metadata.ID)
	}
	return nil
}

// observeValue says whether sec has a value and, from a provider that
// numbers them, its version (0 otherwise).
func (r *SecretReconciler) observeValue(ctx context.Context, sec resource.Secret) (exists bool, version int64, err error) {
	if vv, ok := r.provider.(SecretValueVersioner); ok {
		version, err := vv.ValueVersion(ctx, sec)
		if !errors.Is(err, ErrValueVersionsUnsupported) {
			return version > 0, version, err
		}
	}
	exists, err = r.provider.Exists(ctx, sec)
	return exists, 0, err
}

// noticeWrite records version in next and says whether it's a write
// Serendip didn't make: a version other than the one recorded. With no
// value (0) the recorded version stays, so a value written again after an
// outside delete is still noticed. A value Serendip wrote before versions
// were recorded (lastSyncedAt but no version) is the baseline, not a
// write, so the upgrade rolls nothing (spec 036 criterion 13).
func (r *SecretReconciler) noticeWrite(sec resource.Secret, next *resource.SecretStatus, version int64) bool {
	if version == 0 || version == sec.Status.ValueVersion {
		return false
	}
	next.ValueVersion = version
	if sec.Status.ValueVersion == 0 && sec.Status.LastSyncedAt != nil {
		return false
	}
	now := time.Now()
	next.LastSyncedAt = &now
	next.LastWrittenBy = nil
	if r.workloadMayWrite != nil && r.workloadMayWrite(sec.Metadata.ID) {
		// Who exactly is known only from the provider's own audit
		// (attributeWrite).
		next.LastWrittenBy = &resource.ValueWriter{Type: resource.WriterWorkload}
	}
	return true
}

// setStatus writes next, with the "Reachable" Condition set to {status,
// reason, message}, back to sec -- but only if the Condition's {Status,
// Reason} or what next records about the value differs from what's
// stored. Same idempotency guarantee as ClusterReconciler/
// VolumeReconciler's setCondition (constitution rule 3): a no-drift
// reconcile makes zero store calls, zero audit rows, no ResourceVersion
// bump. lastSyncedAt and lastWrittenBy change only with the version, so
// comparing the version covers them.
func (r *SecretReconciler) setStatus(ctx context.Context, sec resource.Secret, next resource.SecretStatus, status resource.ConditionStatus, reason, message string) error {
	existing := findCondition(sec.Status.Conditions, conditionReachable)
	condSame := existing != nil && existing.Status == status && existing.Reason == reason
	if condSame && next.ProviderPath == sec.Status.ProviderPath && next.ValueVersion == sec.Status.ValueVersion {
		return nil
	}
	if !condSame {
		next.Conditions = upsertCondition(next.Conditions, resource.Condition{
			Type:               conditionReachable,
			Status:             status,
			Reason:             reason,
			Message:            message,
			LastTransitionTime: time.Now(),
		})
	}
	sec.Status = next

	// A concurrent human/API edit can race this pass (store.ErrConflict).
	// No retry here -- the next resync tick reconciles again from fresh
	// state, same reasoning as ClusterReconciler/VolumeReconciler's
	// setCondition. A noticed write is noticed again then, since its
	// version wasn't recorded.
	_, err := r.secrets.Update(ctx, sec)
	return err
}

// WriteValue writes value through to the provider at id's current
// Path, then persists that fact via an ordinary store.Update -- which
// is also how this write gets audited, with zero core/audit changes:
// Update's Before/After snapshot is the whole Secret (safe, since the
// value never lives in Spec or Status), and every store mutation
// already writes exactly one audit row (core/store/sqlite/store.go).
// Called directly by api/SecretHandler, not by the reconcile engine --
// a human/API-driven write is synchronous by nature (the caller wants
// to know immediately whether it succeeded), not something to defer to
// the next resync tick.
//
// The status records the version the write made, so Reconcile doesn't
// take it for someone else's write (spec 036). Once the value is written,
// a status update that loses a race (a reconcile pass, or another write)
// is retried from a fresh read, so the caller isn't told a written value
// failed (RP-014).
func (r *SecretReconciler) WriteValue(ctx context.Context, id string, value map[string]any) (resource.Secret, error) {
	sec, err := r.secrets.Get(ctx, id)
	if err != nil {
		return resource.Secret{}, err
	}

	version, err := r.writeValue(ctx, sec, value)
	if err != nil {
		return resource.Secret{}, err
	}

	now := time.Now()
	record := func(sec resource.Secret) resource.Secret {
		sec.Status.LastSyncedAt = &now
		if version > 0 {
			sec.Status.ValueVersion = version
		}
		sec.Status.LastWrittenBy = &resource.ValueWriter{Type: resource.WriterSerendip}
		sec.Status.Conditions = upsertCondition(sec.Status.Conditions, resource.Condition{
			Type:               conditionReachable,
			Status:             resource.ConditionTrue,
			Reason:             "ValueExists",
			LastTransitionTime: now,
		})
		return sec
	}
	updated, err := r.secrets.Update(ctx, record(sec))
	for retries := 0; retries < 3 && errors.Is(err, store.ErrConflict); retries++ {
		if sec, err = r.secrets.Get(ctx, id); err != nil {
			break
		}
		updated, err = r.secrets.Update(ctx, record(sec))
	}
	if errors.Is(err, store.ErrConflict) {
		return resource.Secret{}, fmt.Errorf("%w: the value was written, but recording the write kept losing to other changes; "+
			"the next check records it", err)
	}
	if err == nil && r.written != nil {
		r.written(ctx, id)
	}
	return updated, err
}

// writeValue writes through the provider, with the version the write made
// when the provider numbers versions (0 otherwise).
func (r *SecretReconciler) writeValue(ctx context.Context, sec resource.Secret, value map[string]any) (int64, error) {
	vv, ok := r.provider.(SecretValueVersioner)
	if !ok {
		return 0, r.provider.WriteValue(ctx, sec, value)
	}
	version, err := vv.WriteValueVersioned(ctx, sec, value)
	if err == nil && version == 0 {
		// An answer without the version: it's read, so this write isn't
		// taken for someone else's. A failed read leaves it unknown.
		if current, verr := vv.ValueVersion(ctx, sec); verr == nil {
			version = current
		}
	}
	return version, err
}

// ReadValue reads the value currently at id's Path, and records nothing:
// Serendip's own uses of a value leave no audit row (RP-100). Whoever hands
// it to a caller records that first (api's SecretHandler, spec 035).
func (r *SecretReconciler) ReadValue(ctx context.Context, id string) (map[string]any, error) {
	sec, err := r.secrets.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return r.provider.ReadValue(ctx, sec)
}

// SecretString is a Secret's value as one string: its "value" key, or its
// only key. An error names keys, never a value.
func SecretString(data map[string]any) (string, error) {
	if v, ok := data["value"]; ok {
		s, ok := v.(string)
		if !ok {
			return "", errors.New(`the Secret's "value" isn't a string`)
		}
		return s, nil
	}
	if len(data) != 1 {
		return "", fmt.Errorf(`the Secret has keys %v: want one key, or "value"`, slices.Sorted(maps.Keys(data)))
	}
	for _, v := range data {
		if s, ok := v.(string); ok {
			return s, nil
		}
	}
	return "", errors.New("the Secret's value isn't a string")
}

// secretValueAt is the part of a Secret's value a variable gets for key. As
// with SecretString, "value" means the only part when there's just one,
// whatever it's called.
func secretValueAt(data map[string]any, key string) (any, bool) {
	if v, ok := data[key]; ok {
		return v, true
	}
	if key == "value" && len(data) == 1 {
		for _, v := range data {
			return v, true
		}
	}
	return nil, false
}

// EraseValue erases the value of a Secret whose record a delete removed,
// rebuilding what the provider needs (ID and path) from ref, the deleted
// Secret as its Approval recorded it. The order is record first, value
// second: in between, nothing can reach the value, since access is
// decided per Secret record and Secret IDs are never reused. Erasing an
// already-erased value succeeds, so a retry after a crash is safe.
func (r *SecretReconciler) EraseValue(ctx context.Context, ref resource.ApprovalRef) error {
	if ref.Kind != resource.KindSecret {
		return fmt.Errorf("reconcile: erase value: %s %s is not a Secret", ref.Kind, ref.ID)
	}
	var spec resource.SecretSpec
	if err := json.Unmarshal(ref.LastSpec, &spec); err != nil || spec.Path == "" {
		return fmt.Errorf("reconcile: erase value of Secret %s: no recorded path", ref.ID)
	}
	return r.provider.Delete(ctx, resource.Secret{
		Metadata: resource.Metadata{ID: ref.ID, Name: ref.Name, Kind: resource.KindSecret},
		Spec:     spec,
	})
}

// EncryptionAtRest is whether the cluster's own store encrypts the
// Secrets Serendip writes into it (spec 026 item 8): the delivered copies
// of values, which rest there as cluster Secrets.
type EncryptionAtRest string

const (
	EncryptionAtRestOn  EncryptionAtRest = "on"
	EncryptionAtRestOff EncryptionAtRest = "off"
	// EncryptionAtRestUnknown is the honest answer for a cluster that
	// doesn't say (constitution rule 6): never read as off or on.
	EncryptionAtRestUnknown EncryptionAtRest = "unknown"
)

// EncryptionReport is one reading of EncryptionAtRest. Reason is a
// CamelCase word, Message a sentence for people; neither names a
// provider's own concept outside the message.
type EncryptionReport struct {
	State   EncryptionAtRest `json:"encryptionAtRest"`
	Reason  string           `json:"reason"`
	Message string           `json:"message"`
}

// EncryptionNotReported is the report for a cluster, or a provider, that
// doesn't say whether Secrets are encrypted at rest.
func EncryptionNotReported() EncryptionReport {
	return EncryptionReport{
		State:   EncryptionAtRestUnknown,
		Reason:  "NotReported",
		Message: "the cluster doesn't say whether it encrypts Secrets at rest",
	}
}

// EncryptionReporter is optional on a SecretsProvider (like PackageUsage
// on a PackageInstaller): it reads whether the cluster encrypts Secrets
// at rest. An error means the cluster couldn't be asked; a cluster that
// was asked and doesn't say answers EncryptionAtRestUnknown, not an
// error.
type EncryptionReporter interface {
	EncryptionAtRest(ctx context.Context) (EncryptionReport, error)
}
