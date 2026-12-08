package api

import (
	"log"
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// AvailabilityHandler serves GET /v1/availability (spec 031 plan decision
// 14): each layer's availability, from the Nodes and the cluster's view.
// What it couldn't read is named in unknown, and the layer that needs it
// answers as it would with nothing reported: never better than it is
// (constitution 6).
type AvailabilityHandler struct {
	nodes   store.Store[resource.NodeSpec, resource.NodeStatus]
	cluster NodeCluster
}

func (h *AvailabilityHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/availability", h.get)
}

// availabilityAnswer is the report, plus what couldn't be read for it.
type availabilityAnswer struct {
	topology.AvailabilityReport
	Unknown []string `json:"unknown,omitempty"`
}

func (h *AvailabilityHandler) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	nodes, err := h.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	in := topology.AvailabilityInput{Nodes: availabilityNodes(nodes)}
	var unknown []string
	reqID := audit.RequestIDFrom(ctx)
	if f := h.cluster.PlatformServices; f == nil {
		unknown = append(unknown, topology.LayerPlatformServices)
	} else if in.Services, err = f(ctx); err != nil {
		log.Printf("api: availability: platform services (request %s): %v", reqID, err)
		in.Services, unknown = nil, append(unknown, topology.LayerPlatformServices)
	}
	if f := h.cluster.Workloads; f == nil {
		unknown = append(unknown, topology.LayerWorkloads)
	} else if in.LocalVolumeComponents, in.SingleReplicaComponents, err = f(ctx); err != nil {
		log.Printf("api: availability: workloads (request %s): %v", reqID, err)
		unknown = append(unknown, topology.LayerWorkloads)
	}
	writeJSON(w, http.StatusOK, availabilityAnswer{AvailabilityReport: topology.Availability(in), Unknown: unknown})
}

// availabilityNodes are the joined machines (a drain doesn't take one
// out), named as the cluster names them, so the platform services'
// placements match.
func availabilityNodes(nodes []resource.Node) []topology.NodeView {
	var out []topology.NodeView
	for _, n := range nodes {
		if n.Status.Phase != resource.NodeJoined && n.Status.Phase != resource.NodeDraining {
			continue
		}
		out = append(out, topology.NodeView{
			ID:          n.Metadata.Name,
			Role:        n.Spec.Role,
			Primary:     n.Status.Primary,
			Healthy:     conditionTrue(n.Status.Conditions, resource.NodeConditionHealthy),
			Cordoned:    !n.Spec.IsSchedulable() || n.Status.Phase == resource.NodeDraining,
			MemoryBytes: n.Status.MemoryBytes,
			DiskType:    n.Status.DiskType,
		})
	}
	return out
}

func conditionTrue(cs []resource.Condition, typ string) bool {
	for _, c := range cs {
		if c.Type == typ {
			return c.Status == resource.ConditionTrue
		}
	}
	return false
}
