package api

import (
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The platform's protection setting (spec 035 plan decision 12): whether the
// cluster refuses changes to the platform's objects that aren't Serendip's,
// or only warns. One setting at "/", read by a Reader there and changed by an
// Owner, a person only. A change is stored and answered 202; the protection
// reconciler applies it.

// WithProtectionChanged is called after the setting changed, so its
// reconciler doesn't wait for its next pass.
func WithProtectionChanged(f func()) ServerOption {
	return func(o *serverOptions) { o.protectionChanged = f }
}

// ProtectionPut is PUT /v1/platform/protection's body.
type ProtectionPut struct {
	Mode resource.ProtectionMode `json:"mode"`
	// Generation, when given, must be the stored one (409 otherwise).
	Generation *int64 `json:"generation,omitempty"`
}

// ProtectionView is GET /v1/platform/protection's answer.
type ProtectionView struct {
	Mode       resource.ProtectionMode `json:"mode"`
	Generation int64                   `json:"generation"`
	UpdatedBy  string                  `json:"updatedBy,omitempty"`
	UpdatedAt  *time.Time              `json:"updatedAt,omitempty"`
	// Status is about the setting only while its observedGeneration is
	// Generation.
	Status resource.ProtectionStatus `json:"status"`
}

type protectionHandler struct {
	store   store.ProtectionStore
	changed func()
}

func protectionRoutes() map[string]rule {
	return map[string]rule{
		"GET /v1/platform/protection": {action: policy.Action{Name: policy.ActionProtectionRead}, target: targetRoot, kind: resource.KindProtection},
		"PUT /v1/platform/protection": {action: policy.Action{Name: policy.ActionProtectionWrite}, target: targetRoot, kind: resource.KindProtection},
	}
}

func (h *protectionHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/platform/protection", h.get)
	mux.HandleFunc("PUT /v1/platform/protection", h.put)
}

func (h *protectionHandler) get(w http.ResponseWriter, r *http.Request) {
	s, err := h.store.GetProtection(r.Context())
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, protectionView(s))
}

func (h *protectionHandler) put(w http.ResponseWriter, r *http.Request) {
	var body ProtectionPut
	if !decodeStrict(w, r, &body) {
		return
	}
	s, err := h.store.PutProtection(r.Context(), body.Mode, body.Generation)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if h.changed != nil {
		h.changed()
	}
	writeJSON(w, http.StatusAccepted, protectionView(s))
}

func protectionView(s resource.ProtectionSetting) ProtectionView {
	v := ProtectionView{Mode: s.Mode, Generation: s.Generation, UpdatedBy: s.UpdatedBy, Status: s.Status}
	if !s.UpdatedAt.IsZero() {
		v.UpdatedAt = &s.UpdatedAt
	}
	return v
}
