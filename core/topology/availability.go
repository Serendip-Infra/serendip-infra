package topology

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Layer codes: stable, for clients (plan decision 14).
const (
	LayerClusterControlPlane  = "clusterControlPlane"
	LayerSerendipControlPlane = "serendipControlPlane"
	LayerPlatformServices     = "platformServices"
	LayerWorkloads            = "workloads"
	LayerStorage              = "storage"
)

// ServiceView is one platform workload, as the Compute provider sees it:
// one per workload, never merged per package, so a package with two
// single-replica workloads on two machines isn't read as surviving a
// loss (RP-183).
type ServiceView struct {
	// Package names the platform package (or packages, comma-separated,
	// when two share a namespace) the workload belongs to.
	Package string
	// Workload names it within the package (namespace/name), if known.
	Workload string
	// Nodes are the machines its running replicas are on, one entry per
	// replica.
	Nodes []string
}

// name is how a detail line names the workload.
func (s ServiceView) name() string {
	if s.Workload == "" {
		return s.Package
	}
	return s.Package + " (" + s.Workload + ")"
}

// AvailabilityInput is what the availability report is made from.
type AvailabilityInput struct {
	// Nodes are the joined machines, with their health; Cordoned ones
	// take no new workloads.
	Nodes    []NodeView
	Services []ServiceView
	// LocalVolumeComponents counts Components tied to one machine by a
	// local volume.
	LocalVolumeComponents int
	// SingleReplicaComponents counts Components running one replica: a
	// lost machine stops them until they're rescheduled.
	SingleReplicaComponents int
	// ComponentsUnknown: the two counts above couldn't be read. The
	// workloads layer then never answers better than single-instance.
	ComponentsUnknown bool
	// StorageCopies is how many machines hold each volume: 1 for local
	// volumes (v1; replication is spec 032), 0 read as 1.
	StorageCopies int
}

// LayerAvailability is one layer's answer.
type LayerAvailability struct {
	Layer string                     `json:"layer"`
	Level resource.AvailabilityLevel `json:"level"`
	// FaultTolerance is how many more machines the layer survives losing
	// as it stands now.
	FaultTolerance int    `json:"faultTolerance"`
	Summary        string `json:"summary"`
	// Details are per-item lines (one per platform workload).
	Details []string `json:"details,omitempty"`
}

// AvailabilityReport is the availability of the platform, per layer, and
// what that makes of every Environment.
type AvailabilityReport struct {
	Layers []LayerAvailability `json:"layers"`
	// Environment is ha only when every layer is; Reason says which
	// layers aren't.
	Environment resource.AvailabilityLevel `json:"environment"`
	Reason      string                     `json:"reason,omitempty"`
}

// Availability reports each layer's availability (plan decision 14). It
// never upgrades: a layer is ha only when it survives losing a machine
// now, and an Environment only when every layer does. Every Environment
// depends on every layer in v1 (the Serendip control plane is always one
// instance), so none is ever ha: honest by construction.
func Availability(in AvailabilityInput) AvailabilityReport {
	layers := []LayerAvailability{
		clusterControlPlane(in.Nodes),
		serendipControlPlane(in.Nodes),
		platformServices(in.Services, in.Nodes),
		workloads(in.Nodes, in.LocalVolumeComponents, in.SingleReplicaComponents, in.ComponentsUnknown),
		storage(in.StorageCopies),
	}
	r := AvailabilityReport{Layers: layers, Environment: resource.AvailabilityHA}
	var single []string
	for _, l := range layers {
		if l.Level != resource.AvailabilityHA {
			single = append(single, l.Layer)
		}
	}
	if len(single) > 0 {
		r.Environment = resource.AvailabilitySingleInstance
		r.Reason = "not every layer survives losing a machine: " + strings.Join(single, ", ")
	}
	return r
}

func level(tolerance int) resource.AvailabilityLevel {
	if tolerance > 0 {
		return resource.AvailabilityHA
	}
	return resource.AvailabilitySingleInstance
}

// clusterControlPlane: N members tolerate (N-1)/2 failures; with some
// down, what's left above a majority.
func clusterControlPlane(ns []NodeView) LayerAvailability {
	l := LayerAvailability{Layer: LayerClusterControlPlane, Level: resource.AvailabilitySingleInstance}
	members := controlPlane(ns)
	n := len(members)
	healthy := 0
	for _, m := range members {
		if m.Healthy {
			healthy++
		}
	}
	quorum := n/2 + 1
	switch {
	case n == 0:
		l.Summary = "no control-plane member has joined"
		return l
	case healthy < quorum:
		l.Summary = fmt.Sprintf("%s, %d down: under a majority, the cluster's API is down", MemberCount(n), n-healthy)
		return l
	case n == 1:
		l.Summary = "single member on " + members[0].ID + ", tolerates 0 failures"
		return l
	}
	l.FaultTolerance = healthy - quorum
	l.Level = level(l.FaultTolerance)
	if healthy == n {
		l.Summary = fmt.Sprintf("%d members, tolerates %d %s", n, l.FaultTolerance, failures(l.FaultTolerance))
	} else {
		l.Summary = fmt.Sprintf("%d members, %d down, tolerates %d more %s", n, n-healthy, l.FaultTolerance, failures(l.FaultTolerance))
	}
	return l
}

func failures(k int) string {
	if k == 1 {
		return "failure"
	}
	return "failures"
}

// serendipControlPlane: serendipd is always one instance, on the primary.
func serendipControlPlane(ns []NodeView) LayerAvailability {
	l := LayerAvailability{Layer: LayerSerendipControlPlane, Level: resource.AvailabilitySingleInstance}
	p, ok := primaryOf(ns)
	switch {
	case !ok:
		l.Summary = "single instance"
	case !p.Healthy:
		l.Summary = "single instance on " + p.ID + " (down)"
	default:
		l.Summary = "single instance on " + p.ID
	}
	return l
}

// platformServices: a workload survives losing a machine only when its
// replicas are on two or more healthy machines; the layer is the weakest
// workload. A replica on a machine that's down or unknown counts for
// nothing.
func platformServices(svcs []ServiceView, ns []NodeView) LayerAvailability {
	l := LayerAvailability{Layer: LayerPlatformServices, Level: resource.AvailabilitySingleInstance}
	if len(svcs) == 0 {
		l.Summary = "no platform services reported"
		return l
	}
	healthy := map[string]bool{}
	for _, n := range ns {
		healthy[n.ID] = n.Healthy
	}
	sorted := slices.Clone(svcs)
	slices.SortFunc(sorted, func(a, b ServiceView) int {
		if c := strings.Compare(a.Package, b.Package); c != 0 {
			return c
		}
		return strings.Compare(a.Workload, b.Workload)
	})
	minTol, singles, stopped := math.MaxInt, 0, 0
	for _, s := range sorted {
		on := slices.Compact(slices.Sorted(slices.Values(s.Nodes)))
		up := 0
		for _, id := range on {
			if healthy[id] {
				up++
			}
		}
		tol := max(up-1, 0)
		minTol = min(minTol, tol)
		switch {
		case len(s.Nodes) == 0:
			stopped++
			l.Details = append(l.Details, s.name()+": not running")
			continue
		case len(s.Nodes) > 1 && len(on) == 1:
			l.Details = append(l.Details, fmt.Sprintf("%s: %d instances, all on %s", s.name(), len(s.Nodes), on[0]))
		case len(on) == 1:
			l.Details = append(l.Details, s.name()+": single instance on "+on[0])
		default:
			l.Details = append(l.Details, fmt.Sprintf("%s: %d instances on %s", s.name(), len(s.Nodes), strings.Join(on, ", ")))
		}
		if up < len(on) {
			l.Details[len(l.Details)-1] += fmt.Sprintf(" (%d of those machines down)", len(on)-up)
		}
		if tol == 0 {
			singles++
		}
	}
	l.FaultTolerance = minTol
	l.Level = level(minTol)
	var parts []string
	if stopped > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d workloads not running", stopped, len(sorted)))
	}
	if singles > 0 {
		parts = append(parts, fmt.Sprintf("%d of %d workloads single instance", singles, len(sorted)))
	}
	if len(parts) > 0 {
		l.Summary = strings.Join(parts, "; ")
	} else {
		l.Summary = fmt.Sprintf("every workload on 2 or more machines, tolerates %d %s", minTol, failures(minTol))
	}
	return l
}

// workloads: how many machines can take workloads, how many Components
// can't move off theirs, and how many stop with their machine. It's ha
// only when every Component has a second replica and can move. It counts
// machines, not their free capacity: that a lost machine's pods fit on
// the others is Kubernetes's scheduling, not checked here.
func workloads(ns []NodeView, tied, oneReplica int, unknown bool) LayerAvailability {
	l := LayerAvailability{Layer: LayerWorkloads}
	can := 0
	for _, n := range ns {
		if n.Healthy && !n.Cordoned {
			can++
		}
	}
	nodes := "nodes"
	if can == 1 {
		nodes = "node"
	}
	l.Summary = fmt.Sprintf("can run on %d %s", can, nodes)
	if tied > 0 {
		l.Summary += fmt.Sprintf("; %d %s tied to one node by %s volumes", tied, plural(tied, "Component", "Components"), plural(tied, "its", "their"))
	}
	if oneReplica > 0 {
		l.Summary += fmt.Sprintf("; %d %s one replica", oneReplica, plural(oneReplica, "Component runs", "Components run"))
	}
	switch {
	case unknown:
		l.Summary += "; which Components are tied to a node or run one replica is unknown"
	case tied == 0 && oneReplica == 0:
		l.FaultTolerance = max(can-1, 0)
	}
	l.Level = level(l.FaultTolerance)
	return l
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func storage(copies int) LayerAvailability {
	if copies > 1 {
		return LayerAvailability{Layer: LayerStorage, Level: resource.AvailabilityHA, FaultTolerance: copies - 1, Summary: fmt.Sprintf("replicated, %d copies of each volume", copies)}
	}
	return LayerAvailability{Layer: LayerStorage, Level: resource.AvailabilitySingleInstance, Summary: "local, tied to one node"}
}

// EnvironmentReasonSingleInstance is the reason an Environment's
// availability condition gives while Serendip's own control plane is one
// instance (every Environment in v1).
const EnvironmentReasonSingleInstance = "SerendipSingleInstance"

// EnvironmentAvailability is what every Environment's status says (plan
// decision 14), from the joined machines alone, with no cluster read: an
// Environment depends on every layer, and Serendip's control plane is
// always one instance in v1, so it's single-instance whatever else is.
// The message names the primary but not its health, so it changes only
// when the primary does; each layer's state is the availability report's.
// It never answers ha: that needs every layer read, which this doesn't.
func EnvironmentAvailability(nodes []NodeView) (level resource.AvailabilityLevel, reason, message string) {
	message = "Serendip's control plane runs as a single instance"
	if p, ok := primaryOf(nodes); ok {
		message += " on " + p.ID
	}
	return resource.AvailabilitySingleInstance, EnvironmentReasonSingleInstance,
		message + "; an Environment is highly available only when every layer is (GET /v1/availability)"
}
