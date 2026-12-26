package api

import (
	"context"
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/provider"
)

// ReadinessHandler serves GET /v1/readiness: each capability's live setup
// state as the composition root reports it (core/provider.Readiness). Read
// only, in-memory, so no store call and nothing to audit. Distinct from
// GET /healthz, which stays pure process liveness for supervisors.
type ReadinessHandler struct {
	registry *provider.Registry
	// inference, when set, adds the AI inference entry (spec 029 plan
	// decision 14): the tier and whether a runner is connected.
	inference func(ctx context.Context) provider.Readiness
	// agentChannel, when set, adds the agent channel's entry (spec 034
	// plan decision 9): whether it serves TLS, and why not.
	agentChannel func(ctx context.Context) provider.Readiness
}

// NewReadinessHandler returns a handler over registry. A nil registry
// reports no capabilities (an empty object), not an error.
func NewReadinessHandler(registry *provider.Registry) *ReadinessHandler {
	return &ReadinessHandler{registry: registry}
}

func (h *ReadinessHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/readiness", h.Get)
}

// Get writes {capability: {ready, reason, message, since}}. encoding/json
// sorts map keys, so the output order is stable.
func (h *ReadinessHandler) Get(w http.ResponseWriter, r *http.Request) {
	out := map[string]provider.Readiness{}
	if h.registry != nil {
		out = h.registry.Readiness()
	}
	if h.inference != nil {
		out[inferenceCapability] = h.inference(r.Context())
	}
	if h.agentChannel != nil {
		out[AgentChannelCapability] = h.agentChannel(r.Context())
	}
	writeJSON(w, http.StatusOK, out)
}
