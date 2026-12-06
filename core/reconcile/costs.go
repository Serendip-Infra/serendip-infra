package reconcile

import (
	"context"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
)

// ResourceSampler reads what the cluster's nodes hold at one instant: each
// node's capacity and allocatable, each holder's effective requests on it,
// and each volume claim (specs/030 plan decision 7). The application
// platform's provider implements it, because it knows how pods map to
// Deployments. The cost collector calls it every 5 minutes. A node's UID
// is provider-assigned, stable for the node's life, and never "-"
// (store.CostNoNode).
type ResourceSampler interface {
	Sample(ctx context.Context) (ClusterSample, error)
}

// ClusterSample is one read of the cluster. It's stored as the last sample
// (JSON), so its shape is part of the store's contents.
type ClusterSample struct {
	At     time.Time     `json:"at"`
	Nodes  []NodeSample  `json:"nodes"`
	Claims []ClaimSample `json:"claims,omitempty"`
}

// NodeSample is one node: CPU in millicores, memory in bytes. Holders are
// sorted by holder, each listed once, with their pods' effective requests
// summed.
type NodeSample struct {
	Name        string          `json:"name"`
	UID         string          `json:"uid"`
	Capacity    cost.Quantities `json:"capacity"`
	Allocatable cost.Quantities `json:"allocatable"`
	Holders     []HolderSample  `json:"holders,omitempty"`
}

// HolderSample is one holder's summed effective requests on a node.
// Holder is a Deployment ID, or cost.HolderPlatform or
// cost.HolderUnattributed.
type HolderSample struct {
	Holder   string          `json:"holder"`
	Requests cost.Quantities `json:"requests"`
}

// ClaimSample is one volume claim, counted once by its owner whatever
// mounts it (spec criterion 13). NodeUID is the node its volume is bound
// to, "" when it isn't bound to one node.
type ClaimSample struct {
	UID     string `json:"uid"`
	NodeUID string `json:"nodeUid,omitempty"`
	Holder  string `json:"holder"`
	Bytes   int64  `json:"bytes"`
}
