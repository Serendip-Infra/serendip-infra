package api

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The platform's protection setting (spec 035 plan decision 12): whether the
// cluster refuses changes to the platform's objects that aren't Serendip's,
// or only warns. One setting at "/", read by a Reader there and changed by an
// Owner, never by an agent or an assistant. A change is stored and answered 202; the protection
// reconciler applies it.

// WithProtectionChanged is called after the setting changed, so its
// reconciler doesn't wait for its next pass.
func WithProtectionChanged(f func()) ServerOption {
	return func(o *serverOptions) { o.protectionChanged = f }
}

// WithDirectChanges gives GET /v1/platform/protection/changes the cluster's
// record. Without it the route answers 503.
func WithDirectChanges(read func(context.Context) ([]resource.DirectChange, error)) ServerOption {
	return func(o *serverOptions) { o.directChanges = read }
}

// directChangesTimeout bounds reading every object of the platform's.
const directChangesTimeout = 30 * time.Second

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

// DirectChangeList is GET /v1/platform/protection/changes' answer, newest
// first.
type DirectChangeList struct {
	Changes []resource.DirectChange `json:"changes"`
}

type protectionHandler struct {
	store   store.ProtectionStore
	changed func()
	direct  func(context.Context) ([]resource.DirectChange, error)
	// existing are the ids stored as kind.
	existing func(ctx context.Context, kind resource.Kind, ids []string) (map[string]bool, error)
}

func newProtectionHandler(db *sql.DB, opts serverOptions) *protectionHandler {
	return &protectionHandler{store: sqlite.NewProtection(db), changed: opts.protectionChanged, direct: opts.directChanges,
		existing: func(ctx context.Context, kind resource.Kind, ids []string) (map[string]bool, error) {
			return sqlite.ResourcesExisting(ctx, db, kind, ids)
		}}
}

func protectionRoutes() map[string]rule {
	return map[string]rule{
		"GET /v1/platform/protection":         {action: policy.Action{Name: policy.ActionProtectionRead}, target: targetRoot, kind: resource.KindProtection},
		"PUT /v1/platform/protection":         {action: policy.Action{Name: policy.ActionProtectionWrite}, target: targetRoot, kind: resource.KindProtection},
		"GET /v1/platform/protection/changes": {action: policy.Action{Name: policy.ActionProtectionRead}, target: targetRoot, kind: resource.KindProtection},
	}
}

func (h *protectionHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/platform/protection", h.get)
	mux.HandleFunc("PUT /v1/platform/protection", h.put)
	mux.HandleFunc("GET /v1/platform/protection/changes", h.changes)
}

// changes reads the cluster when asked, and keeps nothing.
func (h *protectionHandler) changes(w http.ResponseWriter, r *http.Request) {
	reqID := audit.RequestIDFrom(r.Context())
	if h.direct == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "service unavailable", "Serendip runs without a cluster", reqID)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directChangesTimeout)
	defer cancel()
	found, err := h.direct(ctx)
	if err != nil {
		log.Printf("api: %s %s: direct changes (request %s): %v", r.Method, r.URL.Path, reqID, err)
		WriteProblem(w, http.StatusBadGateway, "bad gateway", "the cluster's record of changes couldn't be read; retry later, quoting the request ID", reqID)
		return
	}
	ids := map[resource.Kind][]string{}
	for _, c := range found {
		if c.Resource != nil {
			ids[c.Resource.Kind] = append(ids[c.Resource.Kind], c.Resource.ID)
		}
	}
	existing := map[resource.Kind]map[string]bool{}
	for kind, of := range ids {
		if existing[kind], err = h.existing(ctx, kind, of); err != nil {
			writeStoreErr(w, r, err)
			return
		}
	}
	for _, c := range found {
		if c.Resource != nil {
			c.Resource.Exists = existing[c.Resource.Kind][c.Resource.ID]
		}
	}
	if found == nil {
		found = []resource.DirectChange{}
	}
	writeJSON(w, http.StatusOK, DirectChangeList{Changes: found})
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
