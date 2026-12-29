package api

import (
	"log"
	"net/http"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// A new install waits for its first setup (spec 033 plan decision 3): until
// it's confirmed, the API answers the setup routes and readiness only, and
// everything else is 409 NotSetUp, here in one place for the API, CLI,
// console and MCP.

// ProblemNotSetUp is the problem type of a request refused because this
// install hasn't been set up yet.
const ProblemNotSetUp = "urn:serendip:problem:not-set-up"

const notSetUpDetail = "This install hasn't been set up yet: open the console to set it up, or use `serendip setup` with the setup code (GET /v1/setup)"

// WithSetupGate gives the API the setup state. Without it the API is
// always set up.
func WithSetupGate(g *reconcile.SetupGate) ServerOption {
	return func(o *serverOptions) { o.setupGate = g }
}

// beforeSetup says whether a route answers while the install isn't set up.
func beforeSetup(pattern string) bool {
	_, path, ok := strings.Cut(pattern, " ")
	return ok && (path == "/v1/setup" || strings.HasPrefix(path, "/v1/setup/") || pattern == "GET /v1/readiness")
}

// setupGateFor refuses every other route while the install isn't set up,
// after the route's authorization, so a caller who may not act is told
// that first. Each refusal is audited; record may be nil.
func setupGateFor(pattern string, ru rule, g *reconcile.SetupGate, record dbForAudit, next http.HandlerFunc) http.HandlerFunc {
	if g == nil || beforeSetup(pattern) {
		return next
	}
	_, path, _ := strings.Cut(pattern, " ")
	kind := routeKind(path, ru)
	return func(w http.ResponseWriter, r *http.Request) {
		if !g.Shut() {
			next(w, r)
			return
		}
		reqID := audit.RequestIDFrom(r.Context())
		if record != nil {
			on, id := refusedOn(kind, ru, r)
			if err := record(r.Context(), on, id, "deny: not set up yet"); err != nil {
				log.Printf("api: audit a refused %s %s (request %s): %v", r.Method, r.URL.Path, reqID, err)
			}
		}
		writeProblemType(w, ProblemNotSetUp, http.StatusConflict, "not set up", notSetUpDetail, reqID)
	}
}
