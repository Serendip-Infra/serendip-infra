package api

import (
	"context"
	"log"
	"net/http"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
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
	// platformBackup is how Serendip's own backups are doing (spec 038);
	// nil leaves it out.
	platformBackup func(context.Context) (reconcile.PlatformBackupHealth, error)
}

// WithPlatformBackupHealth says how the platform's backups are doing, in
// GET /v1/availability (spec 038 plan decision 12).
func WithPlatformBackupHealth(f func(context.Context) (reconcile.PlatformBackupHealth, error)) ServerOption {
	return func(o *serverOptions) { o.platformBackupHealth = f }
}

func (h *AvailabilityHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/availability", h.get)
}

// availabilityAnswer is the report, plus what couldn't be read for it.
type availabilityAnswer struct {
	topology.AvailabilityReport
	// PlatformBackup is how Serendip's own backups are doing: "never
	// backed up" until the first good one.
	PlatformBackup *reconcile.PlatformBackupHealth `json:"platformBackup,omitempty"`
	Unknown        []string                        `json:"unknown,omitempty"`
}

func (h *AvailabilityHandler) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	nodes, err := h.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	in := topology.AvailabilityInput{Nodes: reconcile.AvailabilityNodes(nodes)}
	var unknown []string
	reqID := audit.RequestIDFrom(ctx)
	if f := h.cluster.PlatformWorkloads; f == nil {
		unknown = append(unknown, topology.LayerPlatformServices)
	} else if placements, err := f(ctx); err != nil {
		log.Printf("api: availability: platform services (request %s): %v", reqID, err)
		unknown = append(unknown, topology.LayerPlatformServices)
	} else {
		in.Services = reconcile.ServiceViews(placements, nodes)
	}
	if f := h.cluster.Workloads; f == nil {
		unknown = append(unknown, topology.LayerWorkloads)
	} else if in.LocalVolumeComponents, in.SingleReplicaComponents, err = f(ctx); err != nil {
		log.Printf("api: availability: workloads (request %s): %v", reqID, err)
		in.LocalVolumeComponents, in.SingleReplicaComponents = 0, 0
		unknown = append(unknown, topology.LayerWorkloads)
	}
	in.ComponentsUnknown = slices.Contains(unknown, topology.LayerWorkloads)
	answer := availabilityAnswer{AvailabilityReport: topology.Availability(in)}
	if h.platformBackup != nil {
		if b, err := h.platformBackup(ctx); err != nil {
			log.Printf("api: availability: platform backup (request %s): %v", reqID, err)
			unknown = append(unknown, "platformBackup")
		} else {
			answer.PlatformBackup = &b
		}
	}
	answer.Unknown = unknown
	writeJSON(w, http.StatusOK, answer)
}
