package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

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
	// What the apps' volumes on a Node are (spec 032 plan decision 12).
	volumes      store.Store[resource.VolumeSpec, resource.VolumeStatus]
	components   store.Store[resource.ComponentSpec, resource.ComponentStatus]
	environments store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	// points are the backups a restore names (spec 032 plan decision 9).
	points store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
}

// What a preview's unknown names.
const (
	unknownPods         = "pods"
	unknownControlPlane = "controlPlane"
	unknownVolumes      = "volumes"
)

func refuseVerb(format string, args ...any) error {
	return deployRefuse(http.StatusConflict, "conflict", format, args...)
}

// preview answers act's preview, or a *deployRefusal (409) for a target
// that can't take it: a Node in another phase, a plan no longer
// proposed, a remove the rules refuse (reconcile.CheckRemove).
func (a *approvalNodes) preview(ctx context.Context, act resource.ApprovalAction) (*resource.ApprovalPreview, error) {
	if act.Verb == resource.ApprovalVerbRestore {
		return a.restorePreview(ctx, act)
	}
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
		a.drainVolumes(ctx, n, out)
		return out, nil

	case resource.ApprovalVerbRemove:
		switch phase {
		case resource.NodeJoined, resource.NodeDraining, resource.NodeRemoving, resource.NodeFailed:
		default:
			return nil, refuseVerb("%s is %s; only a joined or failed Node is removed (a join request is rejected instead)", name, lowerPhase(phase))
		}
		if err := reconcile.CheckRemove(ctx, n, act.AcknowledgeVolumes, a.cluster.LocalVolumes); err != nil {
			if errors.Is(err, reconcile.ErrRemoveRefused) {
				return nil, refuseVerb("%s%s", err.Error(), a.whose(ctx, n, act.AcknowledgeVolumes))
			}
			return nil, err
		}
		// CheckRemove passed, so every volume on the Node is acknowledged;
		// list those it holds, not every name the requester gave (T028 F8).
		bound, err := a.cluster.LocalVolumes(ctx, n.Metadata.ID)
		if err != nil {
			return nil, fmt.Errorf("reading %s's local volumes: %w", name, err)
		}
		for _, v := range bound {
			out.Volumes = append(out.Volumes, v.Volume)
		}
		slices.Sort(out.Volumes)
		if out.AppVolumes, err = a.appVolumes(ctx, bound); err != nil {
			return nil, err
		}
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

// drainVolumes fills the apps' volumes that stay on a drained Node, or
// names them unknown.
func (a *approvalNodes) drainVolumes(ctx context.Context, n resource.Node, out *resource.ApprovalPreview) {
	if a.cluster.LocalVolumes == nil {
		out.Unknown = append(out.Unknown, unknownVolumes)
		return
	}
	bound, err := a.cluster.LocalVolumes(ctx, n.Metadata.ID)
	if err != nil {
		log.Printf("api: approval preview: volumes on %s (request %s): %v", n.Metadata.Name, audit.RequestIDFrom(ctx), err)
		out.Unknown = append(out.Unknown, unknownVolumes)
		return
	}
	if out.AppVolumes, err = a.appVolumes(ctx, bound); err != nil {
		log.Printf("api: approval preview: apps' volumes on %s (request %s): %v", n.Metadata.Name, audit.RequestIDFrom(ctx), err)
		out.Unknown = append(out.Unknown, unknownVolumes)
	}
}

// appVolumes are those of bound that are apps' volumes, matched by claim,
// sorted by the cluster's name.
func (a *approvalNodes) appVolumes(ctx context.Context, bound []reconcile.VolumeRef) ([]resource.ApprovalVolume, error) {
	if len(bound) == 0 {
		return nil, nil
	}
	all, err := a.volumes.List(ctx, store.ListOptions{Kind: resource.KindVolume})
	if err != nil {
		return nil, err
	}
	byClaim := map[string]resource.Volume{}
	for _, v := range all {
		if v.Spec.ForComponent() && v.Status.Claim != "" {
			byClaim[v.Status.Claim] = v
		}
	}
	var out []resource.ApprovalVolume
	for _, b := range bound {
		v, ok := byClaim[b.Claim]
		if !ok {
			continue
		}
		av := resource.ApprovalVolume{ID: v.Metadata.ID, Volume: b.Volume, Name: v.Spec.Name, LastBackup: v.Status.LastBackup,
			Component: resource.ApprovalVolRef{ID: v.Spec.Component}, Environment: resource.ApprovalVolRef{ID: v.Spec.Environment}}
		if c, err := a.components.Get(ctx, v.Spec.Component); err == nil {
			av.Component.Name = c.Metadata.Name
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if e, err := a.environments.Get(ctx, v.Spec.Environment); err == nil {
			av.Environment.Name = e.Metadata.Name
		} else if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		out = append(out, av)
	}
	slices.SortFunc(out, func(x, y resource.ApprovalVolume) int { return strings.Compare(x.Volume, y.Volume) })
	return out, nil
}

// whose says which apps the volumes a remove was refused for belong to, so
// whoever asked needn't look the names up, as far as they may read them.
// Empty when none does, or when that can't be read: the refusal stands
// without it.
func (a *approvalNodes) whose(ctx context.Context, n resource.Node, acknowledged []string) string {
	if n.Status.Primary || a.cluster.LocalVolumes == nil {
		return ""
	}
	bound, err := a.cluster.LocalVolumes(ctx, n.Metadata.ID)
	if err != nil {
		return ""
	}
	bound = slices.DeleteFunc(slices.Clone(bound), func(v reconcile.VolumeRef) bool { return slices.Contains(acknowledged, v.Volume) })
	vs, err := a.appVolumes(ctx, bound)
	if err != nil {
		log.Printf("api: approval preview: whose volumes are on %s (request %s): %v", n.Metadata.Name, audit.RequestIDFrom(ctx), err)
		return ""
	}
	var b strings.Builder
	for _, v := range visibleVolumes(ctx, vs) {
		if v.ID != "" {
			b.WriteString("; " + v.String())
		}
	}
	return b.String()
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
