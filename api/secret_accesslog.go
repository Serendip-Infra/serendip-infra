package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// A Secret's access log (spec 036 plan decision 15, as amended by T011):
// the Secrets provider's opt-in audit entries about the Secret's value,
// read from the observability capability's logs. Azure: Key Vault's
// diagnostic logs, queried in Log Analytics, which Log Analytics Reader
// reads. Here the route checks the logs data action at the Secret, which
// Log Reader holds and Reader doesn't.

// secretAccessReader reads one page of a Secret's audited accesses
// (reconcile.SecretReconciler.ReadAccessLog).
type secretAccessReader func(ctx context.Context, id string, logs reconcile.ObservabilityProvider, q reconcile.LogQuery) (reconcile.SecretAccessPage, error)

// workloadLookup finds a workload principal's Deployment
// (sqlite.LookupWorkload).
type workloadLookup func(ctx context.Context, principalID string) (sqlite.WorkloadPrincipal, error)

// accessLogAudit says whether the secrets store's audit records entries
// now, so an empty access log isn't taken for "nobody read it" (constitution
// 6): State is "on" (recording since Since), "off", or "unknown" (being
// turned on or off, or it couldn't be; GET /v1/secrets/settings says why).
type accessLogAudit struct {
	State string     `json:"state"`
	Since *time.Time `json:"since,omitempty"`
}

// secretAccessAnswer is a page of a Secret's access log, with the audit's
// state.
type secretAccessAnswer struct {
	reconcile.SecretAccessPage
	Audit accessLogAudit `json:"audit"`
}

// auditStateFrom reads the audit's state from the secrets settings and
// their WorkloadAuditApplied Condition.
func auditStateFrom(settings store.Store[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus]) func(ctx context.Context) (accessLogAudit, error) {
	return func(ctx context.Context) (accessLogAudit, error) {
		s, _, err := secretsSettings(ctx, settings)
		if err != nil {
			return accessLogAudit{}, err
		}
		var applied *resource.Condition
		for i := range s.Status.Conditions {
			if s.Status.Conditions[i].Type == "WorkloadAuditApplied" {
				applied = &s.Status.Conditions[i]
			}
		}
		inEffect := applied != nil && applied.Status == resource.ConditionTrue && applied.Reason == "Applied"
		switch {
		case s.Spec.WorkloadAudit && inEffect:
			since := applied.LastTransitionTime.UTC()
			return accessLogAudit{State: "on", Since: &since}, nil
		case !s.Spec.WorkloadAudit && (inEffect || applied == nil):
			// Never turned on, or turned off and seen off.
			return accessLogAudit{State: "off"}, nil
		default:
			return accessLogAudit{State: "unknown"}, nil
		}
	}
}

// SecretAccessLog answers one page of a Secret's audited accesses, newest
// first: {"entries", "next", "truncated", "audit"}, paged like a log
// search. An entry never holds a value. A workload's Deployment is named
// only to a caller who may read it; its principal ID is always given.
// audit says whether entries are being recorded now: none are while it's
// off, and older ones stay for as long as the logs are kept.
func (h *ObservabilityHandler) SecretAccessLog(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	q, err := h.logQuery(r)
	if err != nil {
		WriteProblem(w, http.StatusBadRequest, "validation failed", err.Error(), reqID)
		return
	}
	q.Text = ""
	if err := h.unavailable(); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.secretAccess == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "service unavailable", "Secrets aren't served by this server", reqID)
		return
	}
	ctx, done, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer done()
	page, err := h.secretAccess(ctx, r.PathValue("id"), h.provider, q)
	switch {
	case errors.Is(err, store.ErrNotFound):
		h.fail(w, r, err)
		return
	case errors.Is(err, reconcile.ErrNotCollected):
		WriteProblem(w, http.StatusConflict, "not available",
			"the secrets store keeps no audit, or the observability package can't read it, on this platform", reqID)
		return
	case err != nil:
		h.readFailed(w, r, ctx, err)
		return
	}
	if err := h.nameDeployments(ctx, page.Entries); err != nil {
		h.fail(w, r, err)
		return
	}
	answer := secretAccessAnswer{SecretAccessPage: page, Audit: accessLogAudit{State: "unknown"}}
	if h.auditState != nil {
		st, err := h.auditState(ctx)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		answer.Audit = st
	}
	writeJSON(w, http.StatusOK, answer)
}

// nameDeployments fills in each workload entry's Deployment, for a caller
// who may read it. A principal whose Deployment is gone keeps only its ID.
func (h *ObservabilityHandler) nameDeployments(ctx context.Context, entries []reconcile.SecretAccessEntry) error {
	if h.workload == nil {
		return nil
	}
	named := map[string]string{}
	read := action(resource.KindDeployment, "read")
	for i := range entries {
		by := &entries[i].By
		if by.Type != reconcile.AccessorWorkload || by.PrincipalID == "" {
			continue
		}
		dep, seen := named[by.PrincipalID]
		if !seen {
			wp, err := h.workload(ctx, by.PrincipalID)
			switch {
			case errors.Is(err, store.ErrNotFound):
			case err != nil:
				return err
			default:
				ok, err := allowedAt(ctx, read, resource.Scope{Kind: resource.KindDeployment, ID: wp.DeploymentID})
				if err != nil {
					return err
				}
				if ok {
					dep = wp.DeploymentID
				}
			}
			named[by.PrincipalID] = dep
		}
		by.Deployment = dep
	}
	return nil
}
