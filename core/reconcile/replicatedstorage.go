package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// Machines set up for the replicated storage package (spec 032 T016): once
// it's installed, the planner proposes a plan for the machines whose agents
// report they aren't, and a person applies it. A machine that joins later,
// or loses its setup, gets a new plan.

// replicatedStorageConsequence is that plan's preview.
const replicatedStorageConsequence = "each machine named starts a storage service, now and at every boot, loads its kernel module, " +
	"and, where it manages disks with several paths, leaves the replicated volumes' disks out of that. " +
	"No app and no cluster service restarts. Removing the package leaves this setup on the machines"

// wantReplicatedStorage adds the plan to desired when it's needed, and not
// while the cluster is changing.
func (r *TopologyReconciler) wantReplicatedStorage(ctx context.Context, all []resource.Node, plans []resource.TopologyPlan,
	pi planInventory, desired map[string]resource.TopologyPlanSpec) error {
	if r.c.ReplicatedStorage == nil || changing(all, plans) {
		return nil
	}
	unprepared := slices.DeleteFunc(slices.Clone(all), func(n resource.Node) bool {
		return n.Status.Phase != resource.NodeJoined || n.Status.Report == nil ||
			n.Status.Report.ReplicatedStorage != resource.ReplicatedStorageNotPrepared
	})
	if len(unprepared) == 0 {
		return nil
	}
	installed, err := r.c.ReplicatedStorage(ctx)
	if err != nil {
		return fmt.Errorf("reading whether replicated storage is installed: %w", err)
	}
	if !installed {
		return nil
	}
	if pi.inv.UnpreparedStorage, err = r.leastTriedFirst(ctx, unprepared); err != nil {
		return err
	}
	spec, err := topology.PlanReplicatedStorage(pi.inv)
	if errors.Is(err, topology.ErrNothingToPlan) {
		return nil
	}
	if err != nil {
		return err
	}
	if spec, err = pi.withIDs(spec); err != nil {
		return err
	}
	desired[planKey(spec)] = spec
	return nil
}

// leastTriedFirst names the machines in the order to prepare them: those
// never asked before, by name, then the least recently asked. A plan stops
// at its first failure, so a machine that keeps failing goes last in the
// next one and never keeps the others from being prepared.
func (r *TopologyReconciler) leastTriedFirst(ctx context.Context, nodes []resource.Node) ([]string, error) {
	tried := map[string]time.Time{}
	names := make([]string, 0, len(nodes))
	for _, n := range nodes {
		name := n.Metadata.Name
		names = append(names, name)
		ops, err := r.c.OpsFor(ctx, n.Metadata.ID)
		if err != nil {
			return nil, err
		}
		if op, ok := lastOf(ops, resource.OpPrepareReplicatedStorage); ok {
			tried[name] = op.Metadata.CreatedAt
		}
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(tried[a].Compare(tried[b]), strings.Compare(a, b))
	})
	return names, nil
}

// prepareReplicatedStorage is one machine's step: its agent sets it up, and
// then reports it prepared in a heartbeat. Waiting for that report keeps
// the planner from proposing the machine again from the old one.
func (r *TopologyReconciler) prepareReplicatedStorage(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep) (stepOutcome, error) {
	n, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the Node is gone"), err
	}
	if n.Status.Phase != resource.NodeJoined {
		return stepFailed("%s is %s, not joined", n.Metadata.Name, phaseText(n.Status.Phase)), nil
	}
	op, out, ok, err := r.oneOp(ctx, *p, s.N, n, resource.OpPrepareReplicatedStorage, nil)
	if err != nil || !ok {
		return out, err
	}
	if n.Status.Report == nil || n.Status.Report.ReplicatedStorage != resource.ReplicatedStoragePrepared {
		return r.waitFor(op.Status.FinishedAt, "%s's agent hasn't reported it prepared", n.Metadata.Name), nil
	}
	return stepDone("%s is prepared; changed: %s", n.Metadata.Name, op.Status.Result["changed"]), nil
}
