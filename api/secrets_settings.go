package api

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// secretsSettingsHandler serves the Secrets capability's settings (spec
// 036 plan decision 15): a singleton at "/", like the insights settings,
// with defaults (the workload audit off) while nobody has set it. Reading
// it needs read at "/"; writing it is Owner-only (secretsRoutes), and the
// store audits each write. The Secrets reconciler turns the provider's
// audit on or off from it.
type secretsSettingsHandler struct {
	settings store.Store[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus]
	// mu serialises writes, so two first PUTs can't both create it.
	mu *sync.Mutex
}

func (h *secretsSettingsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/secrets/settings", h.get)
	mux.HandleFunc("PUT /v1/secrets/settings", h.put)
}

// workloadAuditApplied is the Condition the Secrets reconciler sets on the
// settings (core/reconcile.SecretsSettingsReconciler): whether the secrets
// store's audit is as they ask.
const workloadAuditApplied = "WorkloadAuditApplied"

// withAuditPending replaces the WorkloadAuditApplied Condition with
// Pending, for a write that changes the setting. Without it, the last
// pass's Applied would describe the old setting until the reconciler's
// next pass, a few seconds: the console would call the audit on while
// the store's audit is off, and the access log would say it records since
// a time it didn't (constitution 6). The reconciler's next pass replaces
// it.
func withAuditPending(conds []resource.Condition, on bool) []resource.Condition {
	state := "off"
	if on {
		state = "on"
	}
	pending := resource.Condition{
		Type: workloadAuditApplied, Status: resource.ConditionUnknown, Reason: "Pending",
		Message: "turning the secrets store's audit " + state, LastTransitionTime: time.Now(),
	}
	out := make([]resource.Condition, 0, len(conds)+1)
	for _, c := range conds {
		if c.Type != workloadAuditApplied {
			out = append(out, c)
		}
	}
	return append(out, pending)
}

// secretsSettings is the stored settings, or the defaults with no ID.
func secretsSettings(ctx context.Context, st store.Store[resource.SecretsSettingsSpec, resource.SecretsSettingsStatus]) (resource.SecretsSettings, bool, error) {
	list, err := st.List(ctx, store.ListOptions{})
	if err != nil || len(list) == 0 {
		return resource.SecretsSettings{Metadata: resource.Metadata{Kind: resource.KindSecretsSettings}}, false, err
	}
	return list[0], true, nil
}

func (h *secretsSettingsHandler) get(w http.ResponseWriter, r *http.Request) {
	s, _, err := secretsSettings(r.Context(), h.settings)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// put replaces the settings; a field left out is its default (off).
func (h *secretsSettingsHandler) put(w http.ResponseWriter, r *http.Request) {
	var body resource.SecretsSettings
	if !decodeResourceBody(w, r, &body) {
		return
	}
	ctx := r.Context()
	if err := resource.ValidateSecretsSettings(body.Metadata); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, exists, err := secretsSettings(ctx, h.settings)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if !exists {
		first := resource.SecretsSettings{Metadata: resource.Metadata{Name: "secrets", Labels: body.Metadata.Labels}, Spec: body.Spec}
		if body.Spec.WorkloadAudit {
			// Off needs nothing: no record already meant off.
			first.Status.Conditions = withAuditPending(nil, true)
		}
		created, err := h.settings.Create(ctx, first)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, created)
		return
	}
	if body.Metadata.ResourceVersion != 0 && body.Metadata.ResourceVersion != cur.Metadata.ResourceVersion {
		writeStoreErr(w, r, store.ErrConflict)
		return
	}
	if cur.Spec.WorkloadAudit != body.Spec.WorkloadAudit {
		cur.Status.Conditions = withAuditPending(cur.Status.Conditions, body.Spec.WorkloadAudit)
	}
	cur.Spec, cur.Metadata.Labels = body.Spec, body.Metadata.Labels
	got, err := h.settings.Update(ctx, cur)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}
