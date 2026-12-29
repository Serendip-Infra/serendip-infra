package api

import (
	"context"
	"net/http"
	"sync"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// signInSettingsHandler serves what the sign-in page links to (spec 040 plan
// decision 10): a singleton at "/", with none of either while nobody has set
// it. Writing it is an Owner's, and a person's.
type signInSettingsHandler struct {
	settings store.Store[resource.SignInSettingsSpec, resource.SignInSettingsStatus]
	mu       *sync.Mutex // two first PUTs can't both create it
}

func (h *signInSettingsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/signin/settings", h.get)
	mux.HandleFunc("PUT /v1/signin/settings", h.put)
}

func (h *signInSettingsHandler) current(ctx context.Context) (resource.SignInSettings, bool, error) {
	list, err := h.settings.List(ctx, store.ListOptions{})
	if err != nil || len(list) == 0 {
		return resource.SignInSettings{Metadata: resource.Metadata{Kind: resource.KindSignInSettings}}, false, err
	}
	return list[0], true, nil
}

func (h *signInSettingsHandler) get(w http.ResponseWriter, r *http.Request) {
	s, _, err := h.current(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

// put replaces the settings; an address left out is none.
func (h *signInSettingsHandler) put(w http.ResponseWriter, r *http.Request) {
	var body resource.SignInSettings
	if !decodeResourceBody(w, r, &body) {
		return
	}
	if err := resource.ValidateSignInSettings(body.Metadata, body.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, exists, err := h.current(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if exists && body.Metadata.ResourceVersion != 0 && body.Metadata.ResourceVersion != cur.Metadata.ResourceVersion {
		writeStoreErr(w, r, store.ErrConflict)
		return
	}
	cur.Spec, cur.Metadata.Labels = body.Spec, body.Metadata.Labels
	status, write := http.StatusOK, h.settings.Update
	if !exists {
		cur.Metadata.Name = "signin"
		status, write = http.StatusCreated, h.settings.Create
	}
	saved, err := write(r.Context(), cur)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, status, saved)
}
