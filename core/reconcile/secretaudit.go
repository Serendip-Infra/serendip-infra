package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The opt-in audit of access to Secret values (spec 036 item 13, plan
// decision 15). Azure: Key Vault's diagnostic logs, off until someone
// turns them on, kept in Log Analytics and read with Log Analytics Reader.
// Here an Owner at "/" turns the Secrets provider's own audit on, its
// entries reach the observability capability's logs, and Log Reader reads
// a Secret's with ReadAccessLog.

// conditionWorkloadAuditApplied is the one Condition.Type
// SecretsSettingsReconciler sets: whether the provider's audit is as the
// settings ask.
const conditionWorkloadAuditApplied = "WorkloadAuditApplied"

// SecretsSettingsReconciler makes the Secrets provider's audit match
// SecretsSettings.spec.workloadAudit. A missing record changes nothing:
// the audit is off until someone turns it on.
type SecretsSettingsReconciler struct {
	settings store.Store[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus]
	provider SecretsProvider
}

// NewSecretsSettingsReconciler builds the reconciler over provider, whose
// WorkloadAuditor part it drives.
func NewSecretsSettingsReconciler(settings store.Store[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus], provider SecretsProvider) *SecretsSettingsReconciler {
	return &SecretsSettingsReconciler{settings: settings, provider: provider}
}

var _ Reconciler = (*SecretsSettingsReconciler)(nil)

// Reconcile asks the provider for the audit the settings name, each pass,
// so a provider that lost it (a reinstall) gets it back. The provider
// answers quickly once it's in effect. A change still on its way is
// checked again soon.
func (r *SecretsSettingsReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	s, err := r.settings.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	status, reason, message, converging, cause := r.apply(ctx, s.Spec.WorkloadAudit)
	changed, err := r.setCondition(ctx, s, status, reason, message)
	if changed && cause != nil {
		// Its text can name the cluster's internals, so it's logged for
		// the operator, once per change, and kept out of the status.
		log.Printf("reconcile: secrets settings: the secrets store's audit couldn't be changed: %v", cause)
	}
	return requeueWhen(err, converging)
}

// apply turns the audit on or off, and says how that went. A failure's
// message is fixed, and cause is the failure, for the log.
func (r *SecretsSettingsReconciler) apply(ctx context.Context, on bool) (status resource.ConditionStatus, reason, message string, converging bool, cause error) {
	a, ok := r.provider.(WorkloadAuditor)
	if !ok {
		return resource.ConditionFalse, "Unsupported", ErrWorkloadAuditUnsupported.Error(), false, nil
	}
	err := a.SetWorkloadAudit(ctx, on)
	switch {
	case err == nil:
		state := "off"
		if on {
			state = "on"
		}
		return resource.ConditionTrue, "Applied", "the secrets store's audit is " + state, false, nil
	case errors.Is(err, ErrWorkloadAuditUnsupported):
		return resource.ConditionFalse, "Unsupported", ErrWorkloadAuditUnsupported.Error(), false, nil
	case errors.Is(err, ErrWorkloadAuditPending):
		// Its steps are the provider's own words, without internals.
		return resource.ConditionUnknown, "Pending", err.Error(), true, nil
	case errors.Is(err, ErrProviderNotReady):
		return resource.ConditionUnknown, ReasonProviderNotReady, providerNotReadyMessage("secrets"), true, nil
	default:
		return resource.ConditionFalse, "Failed", "the secrets store's audit couldn't be changed; the server's log says why, and the next check tries again", false, err
	}
}

// setCondition writes the Condition only when its status, reason or
// message changed: a pass with no drift makes no store call. It says
// whether it wrote.
func (r *SecretsSettingsReconciler) setCondition(ctx context.Context, s resource.SecretsSettings, status resource.ConditionStatus, reason, message string) (bool, error) {
	if c := findCondition(s.Status.Conditions, conditionWorkloadAuditApplied); c != nil &&
		c.Status == status && c.Reason == reason && c.Message == message {
		return false, nil
	}
	s.Status.Conditions = upsertCondition(s.Status.Conditions, resource.Condition{
		Type: conditionWorkloadAuditApplied, Status: status, Reason: reason, Message: message,
		LastTransitionTime: time.Now(),
	})
	// A lost race is retried at the next pass, from a fresh read.
	_, err := r.settings.Update(ctx, s)
	return err == nil, err
}

// attributeWrite names the writer of a write Reconcile noticed from the
// provider's audit, when it says: what the audit saw replaces what
// noticeWrite inferred. Without an audit, or when it no longer holds the
// write, or can't be read, the inference stands.
func (r *SecretReconciler) attributeWrite(ctx context.Context, sec resource.Secret, next *resource.SecretStatus, version int64) {
	a, ok := r.provider.(SecretWriterAuditor)
	if !ok {
		return
	}
	w, err := a.AuditedWriter(ctx, sec, version)
	if err != nil || !w.Found {
		return
	}
	if w.PrincipalID == "" {
		// Not a workload: someone with the provider's own credentials.
		next.LastWrittenBy = nil
		return
	}
	next.LastWrittenBy = &resource.ValueWriter{Type: resource.WriterWorkload, PrincipalID: w.PrincipalID}
}

// SecretAccessPage is one page of a Secret's audited accesses, newest
// first, paged as a log search is: only an empty Next ends it.
type SecretAccessPage struct {
	Entries   []SecretAccessEntry `json:"entries"`
	Next      string              `json:"next,omitempty"`
	Truncated bool                `json:"truncated,omitempty"`
}

// errNoAuditSearch answers an observability provider that can't read the
// platform's own logs.
var errNoAuditSearch = fmt.Errorf("%w: the observability package can't read the secrets store's audit", ErrNotCollected)

// ReadAccessLog reads one page of id's audited accesses from logs: the
// lines the Secrets provider's AuditLogSource names, read with its
// AuditEntry. q.Text is ignored. ErrNotCollected when either side can't
// take part. The caller has checked who may read them.
func (r *SecretReconciler) ReadAccessLog(ctx context.Context, id string, logs ObservabilityProvider, q LogQuery) (SecretAccessPage, error) {
	sec, err := r.secrets.Get(ctx, id)
	if err != nil {
		return SecretAccessPage{}, err
	}
	reader, ok := r.provider.(SecretAuditReader)
	if !ok {
		return SecretAccessPage{}, fmt.Errorf("%w: %w", ErrNotCollected, ErrWorkloadAuditUnsupported)
	}
	searcher, ok := logs.(PlatformLogSearcher)
	if !ok {
		return SecretAccessPage{}, errNoAuditSearch
	}
	src, err := reader.AuditLogSource(sec)
	if err != nil {
		return SecretAccessPage{}, err
	}
	q.Text = ""
	page, err := searcher.SearchPlatformLogs(ctx, src, q)
	if err != nil {
		return SecretAccessPage{}, err
	}
	out := SecretAccessPage{Entries: []SecretAccessEntry{}, Next: page.Next, Truncated: page.Truncated}
	for _, l := range page.Lines {
		if e, ok := reader.AuditEntry(sec, l.Line); ok {
			out.Entries = append(out.Entries, e)
		}
	}
	return out, nil
}
