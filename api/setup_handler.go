package api

import (
	"database/sql"
	"net/http"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The setup routes (spec 033). GET /v1/setup answers without sign-in, with
// the state alone, so the console knows whether to show the wizard. The
// rest need the setup code (setupOnly), or, after the install, a role.

// SetupStateView is GET /v1/setup's answer without sign-in: the state, and
// while it's installing, each capability's and package's progress without
// the backends' messages (GET /v1/setup/progress has those, for the code's
// holder).
type SetupStateView struct {
	State    resource.SetupState `json:"state"`
	Progress *SetupProgress      `json:"progress,omitempty"`
}

// SetupSession is GET /v1/setup/session's answer: the code works.
type SetupSession struct {
	State resource.SetupState `json:"state"`
	Actor string              `json:"actor"`
}

func setupRoutes() map[string]rule {
	return map[string]rule{
		"GET /v1/setup/session": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		"GET /v1/setup/options": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		// Review checks a draft and writes nothing.
		"POST /v1/setup/review": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		// Confirm records the choices and starts the install.
		"POST /v1/setup/confirm": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		"GET /v1/setup/progress": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
	}
}

type setupHandler struct {
	codes *setupCodes
	// sources, caps, provs and packages are what options and review read.
	sources  SetupSources
	caps     store.Store[resource.CapabilitySpec, resource.CapabilityStatus]
	provs    store.Store[resource.ProviderSpec, resource.ProviderStatus]
	packages reconcile.Catalogue

	// Confirm's: the store, the gate it opens, the package instances it
	// writes and the first administrator it sets; registry is progress's.
	db         *sql.DB
	gate       *reconcile.SetupGate
	instances  store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus]
	firstAdmin identity.FirstAdmin
	registry   *provider.Registry
	now        func() time.Time
	confirmMu  sync.Mutex
}

// newSetupHandler is the setup handler without its stores, which
// registerAPI gives it.
func newSetupHandler(db *sql.DB, registry *provider.Registry, o serverOptions) *setupHandler {
	return &setupHandler{codes: o.setup, sources: o.setupSources, packages: o.packages, db: db, gate: o.setupGate,
		firstAdmin: o.firstAdmin, registry: registry, now: time.Now}
}

func (h *setupHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/setup/session", h.session)
	mux.HandleFunc("GET /v1/setup/options", h.options)
	mux.HandleFunc("POST /v1/setup/review", h.review)
	mux.HandleFunc("POST /v1/setup/confirm", h.confirm)
	mux.HandleFunc("GET /v1/setup/progress", h.progressDetail)
}

// publicState is GET /v1/setup, mounted outside the authenticated subtree.
func (h *setupHandler) publicState(w http.ResponseWriter, r *http.Request) {
	p, err := h.progress(r.Context(), h.current(), false)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, SetupStateView{State: h.codes.state(), Progress: p})
}

func (h *setupHandler) session(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, SetupSession{State: h.codes.state(), Actor: audit.ActorFrom(r.Context())})
}
