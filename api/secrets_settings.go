package api

import (
	"context"
	"net/http"
	"sync"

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
		created, err := h.settings.Create(ctx, resource.SecretsSettings{
			Metadata: resource.Metadata{Name: "secrets", Labels: body.Metadata.Labels}, Spec: body.Spec,
		})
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
	cur.Spec, cur.Metadata.Labels = body.Spec, body.Metadata.Labels
	got, err := h.settings.Update(ctx, cur)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}
