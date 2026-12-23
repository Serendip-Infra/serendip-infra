package api

import (
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The setup routes (spec 033). GET /v1/setup answers without sign-in, with
// the state alone, so the console knows whether to show the wizard. The
// rest need the setup code (setupOnly), or, after the install, a role.

// SetupStateView is GET /v1/setup's answer without sign-in.
type SetupStateView struct {
	State resource.SetupState `json:"state"`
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
	}
}

type setupHandler struct {
	codes *setupCodes
	// sources, caps, provs and packages are what options and review read.
	sources  SetupSources
	caps     store.Store[resource.CapabilitySpec, resource.CapabilityStatus]
	provs    store.Store[resource.ProviderSpec, resource.ProviderStatus]
	packages reconcile.Catalogue
}

func (h *setupHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/setup/session", h.session)
	mux.HandleFunc("GET /v1/setup/options", h.options)
	mux.HandleFunc("POST /v1/setup/review", h.review)
}

// publicState is GET /v1/setup, mounted outside the authenticated subtree.
func (h *setupHandler) publicState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, SetupStateView{State: h.codes.state()})
}

func (h *setupHandler) session(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, SetupSession{State: h.codes.state(), Actor: audit.ActorFrom(r.Context())})
}
