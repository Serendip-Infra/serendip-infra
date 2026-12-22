package api

import (
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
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
	}
}

type setupHandler struct{ codes *setupCodes }

func (h *setupHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/setup/session", h.session)
}

// publicState is GET /v1/setup, mounted outside the authenticated subtree.
func (h *setupHandler) publicState(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, SetupStateView{State: h.codes.state()})
}

func (h *setupHandler) session(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, SetupSession{State: h.codes.state(), Actor: audit.ActorFrom(r.Context())})
}
