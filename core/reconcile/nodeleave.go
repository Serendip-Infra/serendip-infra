package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The leave flows (spec 031 plan decision 12), run by the Node reconciler
// on what an executed drain or remove Approval wrote:
//
//   - Copies first, in a drain and a removal alike (spec 032 T017,
//     nodecopies.go): where a storage package keeps copies of volumes on
//     the machine, they're made on others before any pod is asked to
//     leave, and a volume's only copy stops it there.
//   - Drain (spec.drain): the Node goes Draining, cordoned, and each pass
//     asks the cluster to evict what's left on it, for up to
//     NodeDrainTimeout. It ends Joined and still cordoned (uncordon is
//     the person's), with Drained True, or False naming the pods that
//     wouldn't leave.
//   - Remove (spec.remove): CheckRemove again (the volumes may have
//     changed since the request), then Removing: drained (unless the
//     cluster shows it not Ready: then its pods are moved when its record
//     goes), then out of the cluster, then its credential revoked and its
//     heartbeats forgotten, and Removed. A worker leaves (the agent's
//     uninstall) before its record is deleted, so its kubelet can't
//     register it again; a control-plane member's record is deleted
//     first, while it's still up, so its datastore member leaves while the
//     others keep a majority (T001, U3), and it leaves after. A machine
//     whose agent stopped answering is removed without its uninstall,
//     and the Removed condition says so.
//
// Evict and DeleteNode run only here and in the plan runner, so only
// under the engine's audit identity. A removal that's refused or stops is
// recorded in the Removed condition, which ends its approval's wait.

// Leave timings.
const (
	// NodeDrainTimeout bounds a drain's eviction passes (plan decision
	// 12: 10 minutes).
	NodeDrainTimeout = 10 * time.Minute
	// NodeRemoveTimeout bounds a whole removal: the drain, the record's
	// deletion and the member's departure, and the agent's uninstall. A
	// Claimed operation is bounded by its own timeouts as well.
	NodeRemoveTimeout = 30 * time.Minute
	// removeStartTimeout bounds how long reads may keep failing before a
	// removal starts (the volumes, the cluster's machines).
	removeStartTimeout = 5 * time.Minute
	// leaveRecheck is how often a drain or removal in progress is looked
	// at: evictions and the cluster's changes don't bring the Node back.
	leaveRecheck = 10 * time.Second
)

// writeReserve is the part of a pass kept back from a long call to the
// cluster to write its result: without it a slow cluster would leave a
// drain that never ends.
const writeReserve = 3 * time.Second

// reserveWrite is ctx, ending writeReserve sooner.
func reserveWrite(ctx context.Context) (context.Context, context.CancelFunc) {
	if d, ok := ctx.Deadline(); ok {
		return context.WithDeadline(ctx, d.Add(-writeReserve))
	}
	return context.WithCancel(ctx)
}

// Reasons for the Drained and Removed conditions.
const (
	ReasonLeaveInProgress = "InProgress"
	ReasonDrained         = "Drained"
	ReasonPodsRemain      = "PodsRemain"
	// ReasonNotDrained: a removal skipped the drain, the machine not
	// being Ready (or not in the cluster).
	ReasonNotDrained    = "NotDrained"
	ReasonRemoveRefused = "RemoveRefused"
	ReasonRemoveFailed  = "RemoveFailed"
	ReasonRemoved       = "Removed"
)

// leaveStep moves a Node being drained or removed along. Like joinStep, it
// changes n in place (the caller writes it), and what it creates it reads
// first, so a pass repeated after a lost write does nothing twice.
func (r *NodeReconciler) leaveStep(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	if r.join == nil {
		return nil
	}
	st := &n.Status
	switch {
	case n.Spec.Remove && (st.Phase == resource.NodeJoined || st.Phase == resource.NodeDraining || st.Phase == resource.NodeFailed):
		return r.startRemoval(ctx, n, now, pass)
	case st.Phase == resource.NodeRemoving:
		return r.removing(ctx, n, now, pass)
	case n.Spec.Drain && st.Phase == resource.NodeJoined:
		st.Phase = resource.NodeDraining
		reason, msg := r.drainStart("draining: ")
		st.Conditions = restartCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, reason, msg, now)
		r.logf("serendipd: node %s (%s) is being drained", n.Metadata.Name, n.Metadata.ID)
		return RequeueAfter{}
	case st.Phase == resource.NodeDraining:
		return r.draining(ctx, n, now, pass)
	}
	return nil
}

// restartCondition sets a condition as new: its transition time is now
// even when its status is the same as before, so the time says when this
// drain or removal started. setCondition keeps that time while the status
// stays False, so a drain's or removal's end (PodsRemain, RemoveFailed)
// carries its start: the approvals and the plan's remove step compare it
// with when they were executed or started.
func restartCondition(cs []resource.Condition, typ string, status resource.ConditionStatus, reason, msg string, now time.Time) []resource.Condition {
	return setCondition(removeCondition(cs, typ), typ, status, reason, msg, now)
}

// boundStart is when a drain's or removal's bound counts from: its start,
// or this process's start if later. Time serendipd was down isn't the
// drain's fault, like the join's and the plan's waits.
func (r *NodeReconciler) boundStart(started time.Time) time.Time {
	if r.started.After(started) {
		return r.started
	}
	return started
}

// executedFor is the newest executed approval of verb on target, if any.
func (r *NodeReconciler) executedFor(ctx context.Context, targetID string, verb resource.ApprovalVerb) (resource.Approval, error) {
	if r.join.ApprovalsFor == nil {
		return resource.Approval{}, errors.New("the Node's approvals can't be read")
	}
	all, err := r.join.ApprovalsFor(ctx, targetID)
	if err != nil {
		return resource.Approval{}, err
	}
	for _, a := range all {
		if a.Spec.Action.Verb == verb && a.Status.Phase == resource.ApprovalExecuted {
			return a, nil
		}
	}
	return resource.Approval{}, nil
}

// removeAuthority is what allowed the removal: the Node's newest executed
// remove approval, or, for a plan's remove step, the plan's apply
// approval. Its ID tags the removal's operations.
func (r *NodeReconciler) removeAuthority(ctx context.Context, n resource.Node) (resource.Approval, error) {
	if n.Status.PlanID != "" {
		a, err := r.executedFor(ctx, n.Status.PlanID, resource.ApprovalVerbApply)
		a.Spec.Action.AcknowledgeVolumes = nil // a plan acknowledges no volume
		return a, err
	}
	return r.executedFor(ctx, n.Metadata.ID, resource.ApprovalVerbRemove)
}

// evictPass makes one eviction pass over n's machine: done when nothing is
// left. found is false when the cluster has no machine for it.
func (r *NodeReconciler) evictPass(ctx context.Context, n resource.Node, acknowledged []string, pass *nodePass) (remaining []PodRef, found, done bool, err error) {
	machines, err := r.machines(ctx, pass)
	if err != nil {
		return nil, false, false, clusterErr(err)
	}
	m, found := findMachine(n, machines)
	if !found {
		return nil, false, true, nil
	}
	if !m.Unschedulable {
		// The cordon is set by this pass's observe; a machine not yet
		// cordoned would take new pods as fast as they leave.
		return nil, true, false, nil
	}
	if !pass.evicted {
		ectx, cancel := reserveWrite(ctx)
		pass.remaining, pass.evictErr = r.cluster.Evict(ectx, m.Name, acknowledged)
		if pass.evictErr == nil {
			pass.evictErr = moveHelpers(ectx, r.join.Copies, m.Name, pass.remaining)
		}
		cancel()
		pass.evicted = true
	}
	if err := pass.evictErr; err != nil {
		return pass.remaining, true, false, clusterErr(fmt.Errorf("evicting %s's pods: %w", n.Metadata.Name, err))
	}
	return pass.remaining, true, len(pass.remaining) == 0, nil
}

// podList names up to five pods, with why each is still there.
func podList(pods []PodRef) string {
	const show = 5
	var parts []string
	for i, p := range pods {
		if i == show {
			parts = append(parts, fmt.Sprintf("and %d more", len(pods)-show))
			break
		}
		why := p.Reason
		if p.Message != "" {
			why += ": " + p.Message
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", p, why))
	}
	return strings.Join(parts, ", ")
}

// draining runs a drain's eviction passes and ends it: Joined, cordoned,
// Drained True, or False naming the pods still there after
// NodeDrainTimeout.
func (r *NodeReconciler) draining(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	st := &n.Status
	c := findCondition(st.Conditions, resource.NodeConditionDrained)
	if c == nil || (c.Reason != ReasonLeaveInProgress && c.Reason != ReasonMovingCopies) {
		reason, msg := r.drainStart("draining: ")
		st.Conditions = restartCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, reason, msg, now)
		return RequeueAfter{}
	}
	a, err := r.executedFor(ctx, n.Metadata.ID, resource.ApprovalVerbDrain)
	if err != nil {
		return err
	}
	end := func(status resource.ConditionStatus, reason, msg string) error {
		n.Spec.Drain, n.Spec.Schedulable = false, new(false)
		st.Phase = resource.NodeJoined
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionDrained, status, reason, msg, now)
		r.logf("serendipd: node %s (%s): drain ended: %s", n.Metadata.Name, n.Metadata.ID, msg)
		return nil
	}
	ready, stop, err := r.copiesStep(ctx, n, a, "draining: ", now, pass)
	switch {
	case err != nil:
		return err
	case stop != "":
		return end(resource.ConditionFalse, ReasonCopiesRemain, stop+". No pod was moved. It stays cordoned; drain again once that's settled")
	case !ready:
		return RequeueAfter{Delay: leaveRecheck}
	}
	c = findCondition(st.Conditions, resource.NodeConditionDrained)
	expired := now.Sub(r.boundStart(c.LastTransitionTime)) > NodeDrainTimeout
	remaining, found, done, evictErr := r.evictPass(ctx, *n, a.Spec.Action.AcknowledgeVolumes, pass)
	switch {
	case evictErr != nil && expired:
		return end(resource.ConditionFalse, ReasonPodsRemain, fmt.Sprintf("after %s the cluster still refused the evictions (%v). "+
			"It stays cordoned; drain again once the cluster answers", NodeDrainTimeout, evictErr))
	case evictErr != nil:
		return evictErr
	case !found:
		return end(resource.ConditionTrue, ReasonDrained, "the cluster has no machine for it, so nothing runs there; it stays cordoned until uncordoned")
	case done:
		return end(resource.ConditionTrue, ReasonDrained, "every pod that could leave has left; it stays cordoned until uncordoned"+r.fewerCopies(ctx, *n))
	case expired:
		if text, data := stuckText(ctx, r.join.Copies, st.ClusterName, remaining); data {
			return end(resource.ConditionFalse, ReasonCopiesRemain, fmt.Sprintf("after %s %s. It stays cordoned; drain again once another machine has a copy", NodeDrainTimeout, text))
		}
		return end(resource.ConditionFalse, ReasonPodsRemain, drainStuck(remaining)+". It stays cordoned; "+
			"move or delete them, then drain again")
	case len(remaining) > 0:
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, ReasonLeaveInProgress,
			fmt.Sprintf("draining: %d pods still on it: %s", len(remaining), podList(remaining)), now)
	}
	return RequeueAfter{Delay: leaveRecheck}
}

// startRemoval checks the remove again (criterion 20, T008 review finding
// 4) and, when it passes, starts it. A refused one changes nothing but the
// spec's request and the Removed condition.
func (r *NodeReconciler) startRemoval(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	st := &n.Status
	refuse := func(why string) error {
		n.Spec.Remove, st.PlanID = false, ""
		st.Conditions = restartCondition(st.Conditions, resource.NodeConditionRemoved, resource.ConditionFalse, ReasonRemoveRefused,
			"not removed: "+why, now)
		r.logf("serendipd: node %s (%s): the removal was refused: %s", n.Metadata.Name, n.Metadata.ID, why)
		return nil
	}
	a, err := r.removeAuthority(ctx, *n)
	if err != nil {
		return err
	}
	if a.Metadata.ID == "" {
		return refuse("no executed remove approval (or applied plan) names this Node")
	}
	if r.join.RevokeCredential == nil {
		return refuse("this server can't revoke the machine's credential, so it can't finish a removal")
	}
	// A read that keeps failing before the removal starts is bounded too:
	// a remove approval's from its execution (a plan's step has its own).
	readFailed := func(err error) error {
		if st.PlanID == "" && now.Sub(r.boundStart(a.Status.ExecutedAt)) > removeStartTimeout {
			return refuse(fmt.Sprintf("for %s the removal couldn't start: %v", removeStartTimeout, err))
		}
		return err
	}
	if err := CheckRemove(ctx, *n, a.Spec.Action.AcknowledgeVolumes, r.join.LocalVolumes); err != nil {
		if errors.Is(err, ErrRemoveRefused) {
			return refuse(strings.TrimPrefix(err.Error(), ErrRemoveRefused.Error()+": "))
		}
		return readFailed(err) // reading the volumes failed: tried again
	}
	machines, err := r.machines(ctx, pass)
	if err != nil {
		if errors.Is(err, ErrProviderNotReady) {
			return readFailed(clusterErr(err))
		}
		return readFailed(err)
	}
	m, found := findMachine(*n, machines)
	n.Spec.Drain = false
	st.Phase = resource.NodeRemoving
	st.Conditions = restartCondition(st.Conditions, resource.NodeConditionRemoved, resource.ConditionFalse, ReasonLeaveInProgress,
		"removing: its pods are moved off first", now)
	if found && m.Ready {
		reason, msg := r.drainStart(removalDrainText)
		st.Conditions = restartCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, reason, msg, now)
	} else {
		if found && r.join.Copies != nil {
			// Its copies can't move off it, but the package then knows it's
			// leaving, and forgets it by itself if the removal can't wait.
			if _, err := r.join.Copies.MoveCopies(ctx, m.Name); err != nil {
				r.logf("serendipd: node %s (%s): telling the storage package it leaves: %v", n.Metadata.Name, n.Metadata.ID, err)
			}
		}
		st.Conditions = restartCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, ReasonNotDrained,
			"not drained: the cluster shows it not Ready (or has no machine for it), so its pods are moved when its record is deleted", now)
	}
	r.logf("serendipd: node %s (%s) is being removed (approval %s)", n.Metadata.Name, n.Metadata.ID, a.Metadata.ID)
	return RequeueAfter{}
}

// removing takes a started removal one stage further per pass: drained,
// out of the cluster (in the order its role needs), then Removed.
func (r *NodeReconciler) removing(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	st := &n.Status
	rc := findCondition(st.Conditions, resource.NodeConditionRemoved)
	started := r.started
	if rc != nil && rc.Reason == ReasonLeaveInProgress {
		started = r.boundStart(rc.LastTransitionTime)
	}
	a, err := r.removeAuthority(ctx, *n)
	if err != nil {
		return err
	}
	if a.Metadata.ID == "" {
		return r.failRemoval(ctx, n, nil, true, "no executed remove approval (or applied plan) names this Node any more", now)
	}
	ops, err := r.opsOf(ctx, n.Metadata.ID, a.Metadata.ID)
	if err != nil {
		return err
	}
	movingCopies := func() bool {
		c := findCondition(st.Conditions, resource.NodeConditionDrained)
		return c != nil && c.Reason == ReasonMovingCopies
	}
	// Moving copies has its own bounds.
	if now.Sub(started) > NodeRemoveTimeout && !movingCopies() {
		return r.failRemoval(ctx, n, ops, true, fmt.Sprintf("it didn't finish within %s", NodeRemoveTimeout), now)
	}
	progress := func(msg string) error {
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionRemoved, resource.ConditionFalse, ReasonLeaveInProgress,
			"removing: "+msg, now)
		return RequeueAfter{Delay: leaveRecheck}
	}

	// 1. The drain, unless the removal skipped it: the volumes' copies,
	// then the pods.
	if movingCopies() {
		ready, stop, err := r.copiesStep(ctx, n, a, removalDrainText, now, pass)
		switch {
		case err != nil:
			return err
		case stop != "":
			st.Conditions = setCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, ReasonCopiesRemain, stop, now)
			return r.failRemoval(ctx, n, ops, false, stop+"; nothing else was done, and it stays cordoned. "+
				"Remove it again once that's settled, or name each volume in acknowledgeVolumes to remove it without waiting for its copies", now)
		case !ready:
			return progress(strings.TrimPrefix(findCondition(st.Conditions, resource.NodeConditionDrained).Message, removalDrainText))
		}
		// The rest of the removal has its whole time from here.
		started = now
		st.Conditions = restartCondition(st.Conditions, resource.NodeConditionRemoved, resource.ConditionFalse, ReasonLeaveInProgress,
			"removing: its pods are moved off", now)
	}
	if dc := findCondition(st.Conditions, resource.NodeConditionDrained); dc != nil && dc.Reason == ReasonLeaveInProgress {
		remaining, _, done, err := r.evictPass(ctx, *n, a.Spec.Action.AcknowledgeVolumes, pass)
		expired := now.Sub(r.boundStart(dc.LastTransitionTime)) > NodeDrainTimeout
		if err == nil && len(remaining) > 0 {
			remaining, err = r.withoutCopyHolders(ctx, st.ClusterName, remaining, a.Spec.Action.AcknowledgeVolumes)
			done = err == nil && len(remaining) == 0
		}
		if err != nil && !expired {
			return err
		}
		if !done {
			if expired {
				why := drainStuck(remaining)
				if text, data := stuckText(ctx, r.join.Copies, st.ClusterName, remaining); data {
					why = fmt.Sprintf("after %s %s", NodeDrainTimeout, text)
					st.Conditions = setCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, ReasonCopiesRemain, why, now)
					return r.failRemoval(ctx, n, ops, false, why+"; it stays cordoned. Remove it again once another machine has a copy, "+
						"or name each in acknowledgeVolumes to lose that data", now)
				}
				if err != nil {
					why = fmt.Sprintf("after %s the cluster still didn't let it be drained (%v)", NodeDrainTimeout, err)
				}
				st.Conditions = setCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, ReasonPodsRemain, why, now)
				return r.failRemoval(ctx, n, ops, false, why+"; it stays cordoned. Move or delete them, then remove it again", now)
			}
			if len(remaining) > 0 {
				return progress(fmt.Sprintf("draining: %d pods still on it: %s", len(remaining), podList(remaining)))
			}
			return progress("draining: waiting for the cluster to cordon it")
		}
		// The last moment the machine can stay: another one may have been
		// lost meanwhile, and with it the copy that made this one's spare.
		if r.join.Copies != nil {
			if err := CheckRemove(ctx, *n, a.Spec.Action.AcknowledgeVolumes, r.join.LocalVolumes); errors.Is(err, ErrRemoveRefused) {
				return r.failRemoval(ctx, n, ops, false, strings.TrimPrefix(err.Error(), ErrRemoveRefused.Error()+": ")+"; it stays cordoned", now)
			} else if err != nil {
				return err
			}
		}
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionTrue, ReasonDrained,
			"every pod that could leave has left"+r.fewerCopies(ctx, *n), now)
	}

	machines, err := r.machines(ctx, pass)
	if err != nil {
		return clusterErr(err)
	}
	m, found := findMachine(*n, machines)
	leave, hasLeave := lastOf(ops, resource.OpLeave)
	known, connected := r.agent(*n, now)
	agentGone := known && !connected
	// The role it leaves as: what the cluster shows when it lists the
	// machine, else the record's (a plan stopped mid-step can leave the
	// two apart, T028's F11).
	role := n.Spec.Role
	if found {
		role = resource.NodeRoleWorker
		if m.ControlPlane {
			role = resource.NodeRoleControlPlane
		}
	}

	// 2. A control-plane member's record goes first, while it's up: its
	// datastore member goes with it (U3), and the members left must
	// show it.
	if role == resource.NodeRoleControlPlane && !hasLeave {
		if found {
			if err := r.cluster.DeleteNode(ctx, m.Name); err != nil {
				return clusterErr(fmt.Errorf("deleting %s's cluster record: %w", n.Metadata.Name, err))
			}
			return progress(fmt.Sprintf("the cluster's record of %s is deleted; its datastore member leaves with it", m.Name))
		}
		most, err := r.otherMembers(ctx, n.Metadata.ID)
		if err != nil {
			return err
		}
		if got := countMembers(machines); got > most {
			return progress(fmt.Sprintf("waiting for the cluster to show at most %s (it shows %d)", controlPlaneCount(most), got))
		}
		if st.Membership != nil {
			st.Membership.Member = false
		}
	}

	// 3. The agent uninstalls the cluster's software, unless the machine
	// stopped answering.
	skipped := false
	switch {
	case !hasLeave && agentGone:
		skipped = true
	case !hasLeave:
		if !known {
			return progress("waiting to hear from its agent before asking it to uninstall")
		}
		if err := r.createOp(ctx, *n, resource.OpLeave, map[string]string{"role": string(role)}, a.Metadata.ID); err != nil {
			return err
		}
		return progress("its agent uninstalls the cluster's software")
	case leave.Status.Phase == resource.OpPending || leave.Status.Phase == resource.OpClaimed:
		if leave.Status.Phase == resource.OpPending && agentGone {
			if err := r.failOps(ctx, []resource.NodeOperation{leave}, leaveSkippedText, now); err != nil {
				return err
			}
			skipped = true
			break
		}
		return progress("its agent uninstalls the cluster's software: " + lastProgress(leave, strings.ToLower(string(leave.Status.Phase))))
	case leave.Status.Phase == resource.OpFailed:
		if !agentGone && !leaveSkipped(leave) {
			return r.failRemoval(ctx, n, ops, true, "leave failed: "+leave.Status.Error, now)
		}
		skipped = true
	case leave.Status.Phase != resource.OpSucceeded:
		return progress(fmt.Sprintf("its uninstall is %s", strings.ToLower(string(leave.Status.Phase))))
	}

	// 4. The record goes (a worker's after its uninstall; a member's again,
	// in case it registered once more before it stopped).
	if found {
		if err := r.cluster.DeleteNode(ctx, m.Name); err != nil {
			return clusterErr(fmt.Errorf("deleting %s's cluster record: %w", n.Metadata.Name, err))
		}
		return progress(fmt.Sprintf("the cluster's record of %s is deleted", m.Name))
	}

	// 5. The storage package forgets it. One that doesn't won't hold the
	// removal up: the package tries again by itself.
	copiesLeft := ""
	if r.join.Copies != nil && st.ClusterName != "" {
		left, done, err := r.join.Copies.ForgetMachine(ctx, st.ClusterName, a.Spec.Action.AcknowledgeVolumes)
		if err != nil || !done {
			if now.Sub(started) <= forgetTimeout {
				if err != nil {
					return clusterErr(fmt.Errorf("the storage package forgetting %s: %w", n.Metadata.Name, err))
				}
				return progress("the storage package is forgetting its copies")
			}
			why := "The storage package still lists it, and goes on trying to forget it"
			if err != nil {
				why += fmt.Sprintf(" (%v)", err)
				r.logf("serendipd: node %s (%s): the storage package forgetting it: %v", n.Metadata.Name, n.Metadata.ID, err)
			}
			left = strings.TrimSuffix(why+". "+left, ". ")
		}
		copiesLeft = left
	}

	// 6. Done: the credential revoked, the heartbeats forgotten.
	if r.join.RevokeCredential == nil {
		return r.failRemoval(ctx, n, ops, true, "this server can't revoke the machine's credential", now)
	}
	if _, err := r.join.RevokeCredential(ctx, n.Metadata.ID); err != nil {
		return fmt.Errorf("revoking %s's credential: %w", n.Metadata.Name, err)
	}
	r.heartbeats.Forget(n.Metadata.ID)
	msg := "it left the cluster; its credential is revoked"
	if skipped {
		msg += ". Its agent didn't answer, so the cluster's software may still be installed on the machine: " +
			"uninstall it by hand before it's used again (operations.md)"
	}
	if copiesLeft != "" {
		msg += ". " + copiesLeft
	}
	st.Phase, st.Primary, st.PlanID = resource.NodeRemoved, false, ""
	st.Ready = ""
	st.Conditions = setCondition(st.Conditions, resource.NodeConditionRemoved, resource.ConditionTrue, ReasonRemoved, msg, now)
	r.logf("serendipd: node %s (%s) was removed: %s", n.Metadata.Name, n.Metadata.ID, msg)
	return nil
}

// otherMembers is the most members the cluster may show once id left.
func (r *NodeReconciler) otherMembers(ctx context.Context, id string) (int, error) {
	all, err := r.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return 0, err
	}
	return membersBut(all, id), nil
}

// membersBut is the most members the cluster may show once id has left:
// every other control-plane Node that may hold a member (joined, or
// joining, failed or being removed: those may or may not be one).
func membersBut(all []resource.Node, id string) int {
	most := 0
	for _, o := range all {
		if o.Metadata.ID == id || o.Spec.Role != resource.NodeRoleControlPlane {
			continue
		}
		switch o.Status.Phase {
		case resource.NodeJoined, resource.NodeDraining, resource.NodeJoining, resource.NodeRemoving, resource.NodeFailed:
			most++
		}
	}
	return most
}

// removalDrainText begins the Drained message of a removal's drain.
const removalDrainText = "draining before the removal: "

// drainStuck says which pods wouldn't leave, or that the machine was
// never cordoned.
func drainStuck(remaining []PodRef) string {
	if len(remaining) == 0 {
		return fmt.Sprintf("after %s the cluster still hadn't cordoned it, so no pod was asked to leave", NodeDrainTimeout)
	}
	return fmt.Sprintf("after %s, %d pods wouldn't leave: %s", NodeDrainTimeout, len(remaining), podList(remaining))
}

// Errors a skipped uninstall leaves on its leave operation: the removal
// failed it, or the Node reconciler timed it out, because the agent went
// silent. Either keeps the skip once the agent is back.
const leaveSkippedText = "not run: the machine's agent stopped answering"

func leaveSkipped(op resource.NodeOperation) bool {
	return strings.HasPrefix(op.Status.Error, leaveSkippedText) || strings.HasPrefix(op.Status.Error, agentStoppedText)
}

// failOps fails operations still Pending, so no agent takes one later.
func (r *NodeReconciler) failOps(ctx context.Context, ops []resource.NodeOperation, why string, now time.Time) error {
	var errs []error
	for _, op := range ops {
		if op.Status.Phase != resource.OpPending || resource.NodeOperationTransition(op.Status.Phase, resource.OpFailed) != nil {
			continue
		}
		op.Status.Phase, op.Status.FinishedAt = resource.OpFailed, now
		op.Status.Error = why
		if len(op.Status.Error) > resource.MaxOperationTextLen {
			op.Status.Error = op.Status.Error[:resource.MaxOperationTextLen-3] + "..."
		}
		if _, err := r.operations.Update(ctx, op); err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, fmt.Errorf("failing operation %s: %w", op.Metadata.ID, err))
		}
	}
	return errors.Join(errs...)
}

// failRemoval stops a removal, with why in the Removed condition, which
// ends its approval's wait. changed says whether the machine may already
// be partly out of the cluster: then it's Failed, for a person to check;
// otherwise (only the drain ran) it's Joined again, still cordoned.
func (r *NodeReconciler) failRemoval(ctx context.Context, n *resource.Node, ops []resource.NodeOperation, changed bool, why string, now time.Time) error {
	if err := r.failOps(ctx, ops, "not run: the removal stopped ("+why+")", now); err != nil {
		return err // the Node is failed on the retry, once its operations are
	}
	st := &n.Status
	n.Spec.Remove, st.PlanID = false, ""
	if changed {
		st.Phase = resource.NodeFailed
		why += ". The machine may be partly out of the cluster: check it, then remove it again"
	} else {
		st.Phase = resource.NodeJoined
		n.Spec.Schedulable = new(false)
	}
	st.Conditions = setCondition(st.Conditions, resource.NodeConditionRemoved, resource.ConditionFalse, ReasonRemoveFailed,
		"the removal stopped: "+why, now)
	r.logf("serendipd: node %s (%s): the removal stopped: %s", n.Metadata.Name, n.Metadata.ID, why)
	return nil
}

// planDrain cordons a joined Node for a plan step, then drains it, each
// pass one eviction pass, bounded by PlanStepTimeout from the step's start
// (plan decision 12). drained is true once no pod is left.
func (r *TopologyReconciler) planDrain(ctx context.Context, w resource.Node, res resource.StepResult) (stepOutcome, bool, error) {
	if w.Spec.IsSchedulable() {
		off := false
		if err := r.changeNode(ctx, w.Metadata.ID, func(n *resource.Node) bool { n.Spec.Schedulable = &off; return true }); err != nil {
			return stepOutcome{}, false, err
		}
		return going("%s is cordoned", w.Metadata.Name), false, nil
	}
	if w.Status.ClusterName == "" {
		return stepFailed("the cluster has no record of %s to drain", w.Metadata.Name), false, nil
	}
	if c := findCondition(w.Status.Conditions, resource.NodeConditionSchedulable); c == nil || c.Status != resource.ConditionFalse {
		return r.waitFor(res.StartedAt, "the cluster hasn't cordoned %s yet", w.Metadata.Name), false, nil
	}
	ectx, cancel := reserveWrite(ctx)
	defer cancel()
	remaining, err := r.c.Cluster.Evict(ectx, w.Status.ClusterName, nil)
	if err == nil {
		err = moveHelpers(ectx, r.c.Copies, w.Status.ClusterName, remaining)
	}
	if err != nil {
		return stepOutcome{}, false, clusterErr(err)
	}
	if len(remaining) > 0 {
		if text, data := stuckText(ectx, r.c.Copies, w.Status.ClusterName, remaining); data {
			return r.waitFor(res.StartedAt, "%s can't be drained: %s", w.Metadata.Name, text), false, nil
		}
		return r.waitFor(res.StartedAt, "%d pods haven't left %s: %s", len(remaining), w.Metadata.Name, podList(remaining)), false, nil
	}
	return stepOutcome{}, true, nil
}

// demote makes a control-plane member a worker (plan decision 12, a
// PlanDown step): drained, its cluster record deleted while it's up (its
// datastore member goes with it, U3), its install removed (leave), then
// joined as a worker. Like a promotion, there is no in-place change.
func (r *TopologyReconciler) demote(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep, res resource.StepResult) (stepOutcome, error) {
	n, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the Node to demote is gone"), err
	}
	mine, err := r.planOps(ctx, n.Metadata.ID, *p, s.N)
	if err != nil {
		return stepOutcome{}, err
	}
	if n.Status.PlanID == "" && n.Status.Phase == resource.NodeJoined && n.Spec.Role == resource.NodeRoleWorker {
		// This step rejoined it on an earlier pass whose plan write was
		// lost.
		if j, ok := lastOf(mine, resource.OpJoinWorker); ok && j.Status.Phase == resource.OpSucceeded {
			return stepDone("%s is a worker", n.Metadata.Name), nil
		}
	}
	leave, hasLeave := lastOf(mine, resource.OpLeave)
	if !hasLeave {
		if n.Status.PlanID != p.Metadata.ID {
			switch {
			case n.Status.Primary:
				return stepFailed("%s is the primary; it stays a control-plane member", n.Metadata.Name), nil
			case n.Status.Phase != resource.NodeJoined || n.Spec.Role != resource.NodeRoleControlPlane:
				return stepFailed("%s is %s as %s, not a joined control-plane member", n.Metadata.Name, phaseText(n.Status.Phase), roleText(n.Spec.Role)), nil
			}
			if out, drained, err := r.planDrain(ctx, n, res); !drained {
				return out, err
			}
			now := r.now().UTC()
			if err := r.changeNode(ctx, n.Metadata.ID, func(n *resource.Node) bool {
				n.Status.Phase, n.Status.PlanID = resource.NodeJoining, p.Metadata.ID
				joinProgress(n, fmt.Sprintf("being demoted to a worker: step %d of plan %s", s.N, p.Metadata.Name), now)
				return true
			}); err != nil {
				return stepOutcome{}, err
			}
			return going("%s is drained; its cluster record is deleted next, and its datastore member with it", n.Metadata.Name), nil
		}
		machines, err := r.c.Cluster.Nodes(ctx)
		if err != nil {
			return stepOutcome{}, clusterErr(err)
		}
		since := res.StartedAt
		if c := findCondition(n.Status.Conditions, resource.NodeConditionJoined); c != nil && c.Reason == ReasonJoinInProgress {
			since = c.LastTransitionTime
		}
		if m, found := findMachine(n, machines); found {
			if err := r.c.Cluster.DeleteNode(ctx, m.Name); err != nil {
				return stepOutcome{}, fmt.Errorf("deleting %s's cluster record: %w", n.Metadata.Name, err)
			}
			// A machine that registers itself again is deleted again, for
			// as long as the step may wait.
			if out := r.waitFor(since, "the cluster still lists %s after its record was deleted", n.Metadata.Name); out.failed {
				return out, nil
			}
			return going("%s's cluster record is deleted; its datastore member leaves with it", n.Metadata.Name), nil
		}
		all, err := r.c.Nodes.List(ctx, store.ListOptions{})
		if err != nil {
			return stepOutcome{}, err
		}
		most := membersBut(all, n.Metadata.ID)
		if got := countMembers(machines); got > most {
			return r.waitFor(since, "the cluster shows %s, want at most %d once %s left", controlPlaneCount(got), most, n.Metadata.Name), nil
		}
		if err := r.createOp(ctx, n, resource.OpLeave, map[string]string{"role": string(resource.NodeRoleControlPlane)}, *p, s.N); err != nil {
			return stepOutcome{}, err
		}
		return going("%s left the control plane; its install is removed next", n.Metadata.Name), nil
	}
	switch leave.Status.Phase {
	case resource.OpFailed:
		return stepFailed("leave on %s failed: %s", n.Metadata.Name, leave.Status.Error), nil
	case resource.OpPending:
		return r.untaken(leave, n), nil
	case resource.OpClaimed:
		return going("leave on %s: %s", n.Metadata.Name, lastProgress(leave, "removing its install")), nil
	}
	if n.Spec.Role != resource.NodeRoleWorker {
		// Its server install is gone: from here the machine holds nothing
		// or a worker, so the record says worker before the rejoin. A plan
		// that stops now leaves a Node whose removal asks the agent to
		// leave as a worker, which also clears a machine with nothing
		// installed (T028's F11: the record said controlPlane, and the
		// removal's leave was refused on the worker).
		if err := r.changeNode(ctx, n.Metadata.ID, func(n *resource.Node) bool {
			if n.Spec.Role == resource.NodeRoleWorker {
				return false
			}
			n.Spec.Role = resource.NodeRoleWorker
			n.Status.Datastore, n.Status.Membership = "", nil
			return true
		}); err != nil {
			return stepOutcome{}, err
		}
		n.Spec.Role = resource.NodeRoleWorker
		n.Status.Datastore, n.Status.Membership = "", nil
	}
	primary, _, err := r.primary(ctx)
	if errors.Is(err, errNoPrimary) {
		return stepFailed("no joined primary to rejoin %s through", n.Metadata.Name), nil
	}
	if err != nil {
		return stepOutcome{}, err
	}
	if r.c.ClusterAPIPort == "" || primary.Spec.Address == "" || primary.Status.ClusterVersion == "" {
		return r.waitFor(leave.Status.FinishedAt, "the cluster API's port, the primary's address and its cluster version must be known"), nil
	}
	join, out, joined, err := r.tokenThenJoin(ctx, p, s, n, primary, resource.OpIssueJoinToken, resource.OpJoinWorker,
		func() (map[string]string, error) { return clusterSettings(ctx, r.c.OpsFor, primary.Metadata.ID) })
	if !joined {
		return out, err
	}
	return r.verifyWorker(ctx, p, n, primary, join)
}

// verifyWorker checks a demoted member's worker join from the cluster's
// side and records the Node Joined as a worker, schedulable again.
func (r *TopologyReconciler) verifyWorker(ctx context.Context, p *resource.TopologyPlan, n, primary resource.Node, join resource.NodeOperation) (stepOutcome, error) {
	machines, err := r.c.Cluster.Nodes(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	look := n
	look.Status.ClusterName = join.Status.Result["clusterName"]
	m, found := findMachine(look, machines)
	if !found {
		look.Status.ClusterName = ""
		m, found = findMachine(look, machines)
	}
	switch {
	case !found:
		return r.joinWait(join, n, "the cluster doesn't list %s on %s", n.Metadata.Name, n.Spec.Address), nil
	case m.ControlPlane:
		return stepFailed("the cluster shows %s as a control-plane member, not a worker%s", m.Name, joinFailedNote(join)), nil
	case m.Version != primary.Status.ClusterVersion:
		return stepFailed("the cluster shows %s running %s, not the cluster's %s%s", m.Name, m.Version, primary.Status.ClusterVersion, joinFailedNote(join)), nil
	case !m.Ready:
		return r.joinWait(join, n, "the cluster shows %s not Ready", m.Name), nil
	}
	now := r.now().UTC()
	if err := r.changeNode(ctx, n.Metadata.ID, func(n *resource.Node) bool {
		n.Spec.Role, n.Spec.Schedulable = resource.NodeRoleWorker, nil
		n.Status.Phase, n.Status.PlanID = resource.NodeJoined, ""
		n.Status.Datastore, n.Status.Membership = "", nil
		n.Status.ClusterName, n.Status.ClusterUID = m.Name, m.UID
		n.Status.Ready, n.Status.ClusterVersion = string(condStatus(m.Ready)), m.Version
		n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionJoined, resource.ConditionTrue, ReasonJoined,
			fmt.Sprintf("the cluster shows %s Ready as a worker (plan %s)", m.Name, p.Metadata.Name), now)
		return true
	}); err != nil {
		return stepOutcome{}, err
	}
	return stepDone("%s is Ready as a worker", m.Name), nil
}

// removeStep is a plan's remove: the Node is handed to its removal flow
// (the Node reconciler's, as for a remove approval, with the plan's apply
// approval as its authority and no volumes acknowledged), and the step
// ends with it.
func (r *TopologyReconciler) removeStep(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep, res resource.StepResult) (stepOutcome, error) {
	n, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the Node to remove is gone"), err
	}
	if n.Status.Phase == resource.NodeRemoved {
		return stepDone("%s left the cluster", n.Metadata.Name), nil
	}
	if c := findCondition(n.Status.Conditions, resource.NodeConditionRemoved); c != nil && !c.LastTransitionTime.Before(res.StartedAt) &&
		c.Status == resource.ConditionFalse && (c.Reason == ReasonRemoveRefused || c.Reason == ReasonRemoveFailed) {
		return stepFailed("%s", c.Message), nil
	}
	if n.Status.PlanID == p.Metadata.ID || n.Status.Phase == resource.NodeRemoving {
		msg := "being removed"
		if c := findCondition(n.Status.Conditions, resource.NodeConditionRemoved); c != nil && c.Reason == ReasonLeaveInProgress {
			msg = c.Message
		}
		return going("%s: %s", n.Metadata.Name, msg), nil
	}
	switch {
	case n.Status.Primary:
		return stepFailed("%s is the primary; it can't be removed", n.Metadata.Name), nil
	case n.Status.Phase != resource.NodeJoined && n.Status.Phase != resource.NodeDraining && n.Status.Phase != resource.NodeFailed:
		return stepFailed("%s is %s; only a joined or failed Node is removed", n.Metadata.Name, phaseText(n.Status.Phase)), nil
	}
	if err := r.changeNode(ctx, n.Metadata.ID, func(n *resource.Node) bool {
		n.Spec.Remove, n.Status.PlanID = true, p.Metadata.ID
		return true
	}); err != nil {
		return stepOutcome{}, err
	}
	return going("%s is handed to its removal", n.Metadata.Name), nil
}

// controlPlaneCount is "1 control-plane member" or "n control-plane members".
func controlPlaneCount(n int) string {
	if n == 1 {
		return "1 control-plane member"
	}
	return fmt.Sprintf("%d control-plane members", n)
}
