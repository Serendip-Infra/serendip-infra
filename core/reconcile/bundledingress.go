package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// The cluster's bundled ingress controller, which Serendip doesn't use
// (spec 037): the primary Node's condition, read from the cluster by the
// Node reconciler, and the removal plan's own steps, run by the topology
// runner.

// The BundledIngress condition's reasons.
const (
	ReasonBundledIngressPresent = "Present"
	ReasonBundledIngressAbsent  = "Absent"
)

// bundledAbsentMessage is the condition's False message, written by the
// Node reconciler and by the plan that removes the controller alike, so
// neither rewrites the other's.
const bundledAbsentMessage = "the cluster has no bundled ingress controller"

// observeBundled sets the primary's BundledIngress condition from the
// cluster. A read that fails leaves the condition as it was.
func (r *NodeReconciler) observeBundled(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	if !pass.bundledRead {
		pass.bundled, pass.bundledErr = r.cluster.BundledIngress(ctx)
		pass.bundledRead = true
	}
	if err := pass.bundledErr; err != nil {
		if errors.Is(err, ErrProviderNotReady) {
			return RequeueAfter{}
		}
		return fmt.Errorf("reading the cluster's bundled ingress controller: %w", err)
	}
	st := &n.Status
	if !pass.bundled.Present {
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionBundledIngress, resource.ConditionFalse,
			ReasonBundledIngressAbsent, bundledAbsentMessage, now)
		return nil
	}
	st.Conditions = setCondition(st.Conditions, resource.NodeConditionBundledIngress, resource.ConditionTrue, ReasonBundledIngressPresent,
		fmt.Sprintf("the cluster's bundled ingress controller is present and Serendip doesn't use it (%s); "+
			"the topology plan %s removes it: it's proposed for a person to apply, and after a failure not again until the cluster changes", nameList(pass.bundled.Parts), resource.PlanGoalRemoveBundledIngress), now)
	return nil
}

// disableBundled is one member's step: the agent turns the controller
// off and restarts the machine's cluster service; checked from the
// cluster's side (the machine Ready) and from the agent's report (its
// settings turn something off).
func (r *TopologyReconciler) disableBundled(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep) (stepOutcome, error) {
	n, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the Node is gone"), err
	}
	// Only a member's cluster service takes the setting; the plan names
	// members only, and the role is checked again before asking.
	if n.Spec.Role != resource.NodeRoleControlPlane || n.Status.Phase != resource.NodeJoined {
		return stepFailed("%s is %s as %s, not a joined control-plane member", n.Metadata.Name, phaseText(n.Status.Phase), roleText(n.Spec.Role)), nil
	}
	op, out, ok, err := r.oneOp(ctx, *p, s.N, n, resource.OpDisableBundledIngress, nil)
	if err != nil || !ok {
		return out, err
	}
	settings := op.Status.Result["settings"]
	if !hasSetting(settings, "disable") {
		return stepFailed("%s's agent reports settings that turn nothing off: %q", n.Metadata.Name, settings), nil
	}
	machines, err := r.c.Cluster.Nodes(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	if m, found := findMachine(n, machines); !found || !m.Ready {
		return r.waitFor(op.Status.FinishedAt, "%s Ready again (the cluster lists it: %t)", n.Metadata.Name, found), nil
	}
	return stepDone("%s is Ready again; its settings: %s", n.Metadata.Name, settings), nil
}

// hasSetting reports whether a "name=value …" settings line sets name.
func hasSetting(line, name string) bool {
	for kv := range strings.FieldsSeq(line) {
		if k, v, _ := strings.Cut(kv, "="); k == name && v != "" {
			return true
		}
	}
	return false
}

// bundledGone is the removal plan's final check beyond the machines and
// Deployments (decision 4, step 5): no part of the controller left (its
// uninstall runs after the primary's restart, so this waits, within
// PlanStepTimeout), the gateway definitions claimed by Serendip alone
// (claimed again if another install took them back, then checked on the
// next pass), and every member's settings the primary's. Once it holds,
// the primary's condition says the controller is gone, so the planner
// doesn't propose the plan again from a condition not yet re-read.
func (r *TopologyReconciler) bundledGone(ctx context.Context, p *resource.TopologyPlan, all []resource.Node, summary string) (stepOutcome, error) {
	since := time.Time{}
	if i := p.Status.Current; i >= 1 && i <= len(p.Status.Steps) {
		since = p.Status.Steps[i-1].StartedAt
	}
	b, err := r.c.Cluster.BundledIngress(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	if b.Present {
		return r.waitFor(since, "the bundled ingress controller's uninstall hasn't finished: %s left", nameList(b.Parts)), nil
	}
	changed, err := r.c.Cluster.ClaimGatewayDefinitions(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	if changed > 0 {
		// The step's message is replaced on the next pass: the log keeps it.
		r.logf("serendipd: topology plan %s (%s): %d gateway definitions were claimed by another install again and were claimed back",
			p.Metadata.Name, p.Metadata.ID, changed)
		return r.waitFor(since, "%d gateway definitions were claimed by another install again and were claimed back", changed), nil
	}
	var primary resource.Node
	for _, n := range all {
		if n.Status.Primary {
			primary = n
		}
	}
	if primary.Metadata.ID == "" {
		return stepFailed("no primary"), nil
	}
	theirs, err := reportedSettings(ctx, r.c.OpsFor, primary.Metadata.ID)
	if err != nil {
		return stepOutcome{}, err
	}
	var problems []string
	for _, n := range all {
		if n.Status.Phase != resource.NodeJoined || n.Spec.Role != resource.NodeRoleControlPlane || n.Metadata.ID == primary.Metadata.ID {
			continue
		}
		mine, err := reportedSettings(ctx, r.c.OpsFor, n.Metadata.ID)
		if err != nil {
			return stepOutcome{}, err
		}
		if names := differingSettings(mine, theirs); len(names) > 0 {
			problems = append(problems, fmt.Sprintf("%s's settings differ from the primary's: %s", n.Metadata.Name, strings.Join(names, ", ")))
		}
	}
	if len(problems) > 0 {
		return stepFailed("%s", strings.Join(problems, "; ")), nil
	}
	now := r.now().UTC()
	if err := r.changeNode(ctx, primary.Metadata.ID, func(n *resource.Node) bool {
		before := findCondition(n.Status.Conditions, resource.NodeConditionBundledIngress)
		if before != nil && before.Status == resource.ConditionFalse && before.Message == bundledAbsentMessage {
			return false
		}
		n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionBundledIngress, resource.ConditionFalse,
			ReasonBundledIngressAbsent, bundledAbsentMessage, now)
		return true
	}); err != nil {
		return stepOutcome{}, err
	}
	return stepDone("%s; no part of the bundled ingress controller left, the gateway definitions Serendip's alone, every member's settings the primary's",
		summary), nil
}
