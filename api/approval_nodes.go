package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// approvalNodes checks a request for a join, drain, remove or plan apply
// against its target as it is now, and previews what it would do (spec
// 031 plan decisions 5 and 12). The executor checks again when it runs;
// this is so a request that can't happen is refused while someone is
// there to read why, and so the approver sees its effect.
type approvalNodes struct {
	nodes   store.Store[resource.NodeSpec, resource.NodeStatus]
	plans   store.Store[resource.TopologyPlanSpec, resource.TopologyPlanStatus]
	cluster NodeCluster
}

// What a preview's unknown names.
const (
	unknownPods         = "pods"
	unknownControlPlane = "controlPlane"
)

func refuseVerb(format string, args ...any) error {
	return deployRefuse(http.StatusConflict, "conflict", format, args...)
}

// preview answers act's preview, or a *deployRefusal (409) for a target
// that can't take it: a Node in another phase, a plan no longer
// proposed, a remove the rules refuse (reconcile.CheckRemove).
func (a *approvalNodes) preview(ctx context.Context, act resource.ApprovalAction) (*resource.ApprovalPreview, error) {
	if act.Verb == resource.ApprovalVerbApply {
		p, err := a.plans.Get(ctx, act.Target.ID)
		if err != nil {
			return nil, err
		}
		if p.Status.Phase != resource.PlanProposed {
			return nil, refuseVerb("the plan is %s; only a proposed plan is applied", p.Status.Phase)
		}
		return &resource.ApprovalPreview{Steps: len(p.Spec.Steps)}, nil
	}

	n, err := a.nodes.Get(ctx, act.Target.ID)
	if err != nil {
		return nil, err
	}
	all, err := a.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	inv := topology.Inventory{Nodes: reconcile.AvailabilityNodes(all)}
	members := 0
	for _, v := range inv.Nodes {
		if v.Role == resource.NodeRoleControlPlane {
			members++
		}
	}
	name, phase := n.Metadata.Name, n.Status.Phase
	out := &resource.ApprovalPreview{}
	switch act.Verb {
	case resource.ApprovalVerbJoin:
		if phase != resource.NodeRequested {
			return nil, refuseVerb("%s is %s, not waiting to join", name, lowerPhase(phase))
		}
		if err := reconcile.CheckJoin(n, act.Role); err != nil {
			return nil, refuseVerb("%s", err.Error())
		}
		return reconcile.JoinPreview(all, name, act.Role), nil

	case resource.ApprovalVerbDrain:
		if phase != resource.NodeJoined && phase != resource.NodeDraining {
			return nil, refuseVerb("%s is %s; only a joined Node is drained", name, lowerPhase(phase))
		}
		a.pods(ctx, n, out)
		return out, nil

	case resource.ApprovalVerbRemove:
		switch phase {
		case resource.NodeJoined, resource.NodeDraining, resource.NodeRemoving, resource.NodeFailed:
		default:
			return nil, refuseVerb("%s is %s; only a joined or failed Node is removed (a join request is rejected instead)", name, lowerPhase(phase))
		}
		if err := reconcile.CheckRemove(ctx, n, act.AcknowledgeVolumes, a.cluster.LocalVolumes); err != nil {
			if errors.Is(err, reconcile.ErrRemoveRefused) {
				return nil, refuseVerb("%s", err.Error())
			}
			return nil, err
		}
		// CheckRemove passed, so every volume on the Node is acknowledged;
		// list those it holds, not every name the requester gave (T028 F8).
		bound, err := a.cluster.LocalVolumes(ctx, n.Metadata.ID)
		if err != nil {
			return nil, fmt.Errorf("reading %s's local volumes: %w", name, err)
		}
		out.Volumes = slices.Sorted(slices.Values(bound))
		a.pods(ctx, n, out)
		out.Consequence = topology.Consequence(inv, name)
		if out.Consequence == "" {
			// A failed or leaving Node isn't in the joined inventory:
			// what it does to the control plane isn't known.
			out.Unknown = append(out.Unknown, unknownControlPlane)
		}
		if n.Spec.Role == resource.NodeRoleControlPlane && (phase == resource.NodeJoined || phase == resource.NodeDraining) {
			members--
		}
		setMembers(out, members)
		return out, nil
	}
	return nil, fmt.Errorf("%w: action.verb: %q has no preview", resource.ErrValidation, act.Verb)
}

// pods fills the pods a drain or remove evicts, or names them unknown.
func (a *approvalNodes) pods(ctx context.Context, n resource.Node, out *resource.ApprovalPreview) {
	if a.cluster.Pods == nil {
		out.Unknown = append(out.Unknown, unknownPods)
		return
	}
	pods, err := a.cluster.Pods(ctx, n.Metadata.ID)
	if err != nil {
		log.Printf("api: approval preview: pods on %s (request %s): %v", n.Metadata.Name, audit.RequestIDFrom(ctx), err)
		out.Unknown = append(out.Unknown, unknownPods)
		return
	}
	out.Pods = pods
}

func setMembers(out *resource.ApprovalPreview, members int) {
	tol := topology.FaultTolerance(members)
	out.ControlPlaneMembers, out.FaultTolerance = &members, &tol
}
