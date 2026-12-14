package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// secretsStatusTimeout bounds asking the cluster about encryption at rest.
const secretsStatusTimeout = 10 * time.Second

// secretsStatus is GET /v1/secrets/status's answer (spec 026 plan
// decision 9): whether the Secrets capability is ready, and whether the
// cluster encrypts the copies of values delivered into it at rest. It
// never names a value.
type secretsStatus struct {
	Ready bool `json:"ready"`
	reconcile.EncryptionReport
	// PodAccessRestricted says that pods without a workload identity
	// can't connect to the secrets store at all (spec 036 plan decision
	// 7): the provider's network policy is in place and the network layer
	// enforces policies. False when either isn't so or can't be read.
	PodAccessRestricted bool `json:"podAccessRestricted"`
}

// secretsStatusHandler serves GET /v1/secrets/status. reporter is nil
// without a Secrets capability; it may also be a
// reconcile.PodAccessReporter. facts is the networking capability's
// cached facts, nil without one.
type secretsStatusHandler struct {
	reporter reconcile.EncryptionReporter
	facts    NetworkFactsFunc
}

func (h secretsStatusHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/secrets/status", h.get)
}

func (h secretsStatusHandler) get(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.status(r.Context()))
}

func (h secretsStatusHandler) status(ctx context.Context) secretsStatus {
	if h.reporter == nil {
		return secretsStatus{EncryptionReport: reconcile.EncryptionReport{
			State: reconcile.EncryptionAtRestUnknown, Reason: "NotConfigured",
			Message: "no Secrets capability is configured",
		}}
	}
	ctx, cancel := context.WithTimeout(ctx, secretsStatusTimeout)
	defer cancel()
	rep, err := h.reporter.EncryptionAtRest(ctx)
	switch {
	case errors.Is(err, reconcile.ErrProviderNotReady):
		return secretsStatus{EncryptionReport: reconcile.EncryptionReport{
			State: reconcile.EncryptionAtRestUnknown, Reason: "NotReady",
			Message: "the Secrets capability isn't ready: still being set up, or unavailable",
		}}
	case err != nil:
		// The capability is up and only the cluster question failed, so
		// ready stays true and the state is unknown. The cause can name
		// cluster internals: it's logged, not answered.
		log.Printf("api: read secrets encryption at rest (request %s): %v", audit.RequestIDFrom(ctx), err)
		rep = reconcile.EncryptionReport{
			State: reconcile.EncryptionAtRestUnknown, Reason: "CheckFailed",
			Message: "the cluster couldn't be asked whether it encrypts Secrets at rest; retry later",
		}
	}
	return secretsStatus{Ready: true, EncryptionReport: rep, PodAccessRestricted: h.podAccessRestricted(ctx)}
}

// podAccessRestricted claims the restriction only when both halves are
// known to hold: the provider's policy exists, and the network layer
// enforces policies (constitution 6). A failed read is logged and
// answers false.
func (h secretsStatusHandler) podAccessRestricted(ctx context.Context) bool {
	r, ok := h.reporter.(reconcile.PodAccessReporter)
	if !ok || h.facts == nil {
		return false
	}
	if f, read := h.facts(); !read || f.PolicyEnforcement != reconcile.PolicyEnforced {
		return false
	}
	restricted, err := r.PodAccessRestricted(ctx)
	if err != nil {
		log.Printf("api: read secrets pod access (request %s): %v", audit.RequestIDFrom(ctx), err)
		return false
	}
	return restricted
}
