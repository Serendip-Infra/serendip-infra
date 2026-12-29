package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"

	"github.com/serendip-infra/serendip-infra/core/audit"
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

// links are what everyone signed in may see of the settings. None when they
// can't be read: no reason to fail what asks.
func (h *signInSettingsHandler) links(ctx context.Context) resource.SignInSettingsSpec {
	s, _, err := h.current(ctx)
	if err != nil {
		log.Printf("api: the privacy and terms links can't be read (request %s): %v", audit.RequestIDFrom(ctx), err)
	}
	return s.Spec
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
	saved, status, err := h.replace(r.Context(), body)
	// Without a version of the caller's, a conflict is the reconciler's
	// status, written in between.
	for try := 1; try < 5 && body.Metadata.ResourceVersion == 0 && errors.Is(err, store.ErrConflict); try++ {
		saved, status, err = h.replace(r.Context(), body)
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, status, saved)
}

func (h *signInSettingsHandler) replace(ctx context.Context, body resource.SignInSettings) (resource.SignInSettings, int, error) {
	cur, exists, err := h.current(ctx)
	if err != nil {
		return cur, 0, err
	}
	if exists && body.Metadata.ResourceVersion != 0 && body.Metadata.ResourceVersion != cur.Metadata.ResourceVersion {
		return cur, 0, store.ErrConflict
	}
	cur.Spec, cur.Metadata.Labels = body.Spec, body.Metadata.Labels
	if !exists {
		cur.Metadata.Name = "signin"
		saved, err := h.settings.Create(ctx, cur)
		return saved, http.StatusCreated, err
	}
	saved, err := h.settings.Update(ctx, cur)
	return saved, http.StatusOK, err
}
