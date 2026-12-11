package reconcile

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// AvailabilityNodes are the joined machines (a drain doesn't take one
// out) as the availability report sees them (spec 031 plan decision 14),
// named by their Node names. A machine that isn't Healthy (Unknown
// included) counts for nothing.
func AvailabilityNodes(nodes []resource.Node) []topology.NodeView {
	var out []topology.NodeView
	for _, n := range nodes {
		if n.Status.Phase != resource.NodeJoined && n.Status.Phase != resource.NodeDraining {
			continue
		}
		out = append(out, topology.NodeView{
			ID:          n.Metadata.Name,
			Role:        n.Spec.Role,
			Primary:     n.Status.Primary,
			Healthy:     conditionIs(n.Status.Conditions, resource.NodeConditionHealthy, resource.ConditionTrue),
			Cordoned:    !n.Spec.IsSchedulable() || n.Status.Phase == resource.NodeDraining,
			MemoryBytes: n.Status.MemoryBytes,
			DiskType:    n.Status.DiskType,
		})
	}
	return out
}

// EnvironmentReconciler sets every Environment's status.availability and
// its HighlyAvailable condition (spec 031 plan decision 14,
// topology.EnvironmentAvailability), from the Node store alone: no
// cluster read, so the engine's resync costs one Node list per
// Environment. It writes only when the answer changes.
type EnvironmentReconciler struct {
	envs  store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	nodes store.Store[resource.NodeSpec, resource.NodeStatus]
	now   func() time.Time
}

// NewEnvironmentReconciler returns the Environment reconciler.
func NewEnvironmentReconciler(envs store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus],
	nodes store.Store[resource.NodeSpec, resource.NodeStatus]) *EnvironmentReconciler {
	return &EnvironmentReconciler{envs: envs, nodes: nodes, now: time.Now}
}

var _ Reconciler = (*EnvironmentReconciler)(nil)

func (r *EnvironmentReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	env, err := r.envs.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil // deleted through its approval
	}
	if err != nil {
		return fmt.Errorf("environment %s: %w", ref.ID, err)
	}
	nodes, err := r.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return fmt.Errorf("environment %s: list nodes: %w", ref.ID, err)
	}
	level, reason, message := topology.EnvironmentAvailability(AvailabilityNodes(nodes))
	status := resource.ConditionFalse
	if level == resource.AvailabilityHA {
		status = resource.ConditionTrue
	}
	// A copy: setCondition replaces a condition in place, and the stored
	// ones are what it's compared with.
	conds := setCondition(slices.Clone(env.Status.Conditions), resource.EnvironmentConditionHighlyAvailable, status, reason, message, r.now())
	if env.Status.Availability == level && conditionsEqual(env.Status.Conditions, conds) {
		return nil
	}
	env.Status.Availability, env.Status.Conditions = level, conds
	if _, err := r.envs.Update(ctx, env); err != nil {
		return fmt.Errorf("environment %s: %w", ref.ID, err)
	}
	return nil
}

// conditionsEqual compares conditions with their transition times.
func conditionsEqual(a, b []resource.Condition) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		x, y := a[i], b[i]
		if x.Type != y.Type || x.Status != y.Status || x.Reason != y.Reason || x.Message != y.Message || !x.LastTransitionTime.Equal(y.LastTransitionTime) {
			return false
		}
	}
	return true
}

// ServiceViews are the platform workloads as the availability report
// takes them: one view per workload, never merged per package (RP-183),
// each replica's machine named by its Node's name where a Node has that
// cluster name. A machine with none keeps the cluster's name (a Node not
// yet given its cluster name is still matched by its own name), unless
// that's another Node's name: then it's marked, so it's never counted on
// that Node.
func ServiceViews(placements []WorkloadPlacement, nodes []resource.Node) []topology.ServiceView {
	names, taken := map[string]string{}, map[string]bool{}
	for _, n := range nodes {
		// Only joined machines, as in the report: a removed or failed
		// Node's old cluster name names nothing now.
		if n.Status.ClusterName != "" && (n.Status.Phase == resource.NodeJoined || n.Status.Phase == resource.NodeDraining) {
			names[n.Status.ClusterName] = n.Metadata.Name
			if n.Status.ClusterName != n.Metadata.Name {
				taken[n.Metadata.Name] = true
			}
		}
	}
	out := make([]topology.ServiceView, 0, len(placements))
	for _, p := range placements {
		v := topology.ServiceView{Package: strings.Join(p.Packages, ", "), Workload: p.Workload}
		for _, m := range p.Nodes {
			if name, ok := names[m]; ok {
				m = name
			} else if taken[m] {
				m += " (not a Node)"
			}
			v.Nodes = append(v.Nodes, m)
		}
		out = append(out, v)
	}
	return out
}
