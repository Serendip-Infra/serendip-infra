package reconcile

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// VolumeCopies is what a drain and a removal need of a storage package that
// keeps copies of a volume on several machines (spec 032 T017). Machines go
// by the cluster's names, as in NodeCluster. With the package not installed
// every method finds nothing and changes nothing.
type VolumeCopies interface {
	// LastCopies are the volumes with data on the machine and no whole copy
	// on another machine that's ready. One whose copies MoveCopies was asked
	// to move doesn't count, so two machines leaving at once never rely on
	// each other.
	LastCopies(ctx context.Context, machine string) ([]VolumeRef, error)
	// MoveCopies asks for the machine's copies to be made on others, and
	// reports those still on it. Repeating it asks for nothing again.
	MoveCopies(ctx context.Context, machine string) (CopyMove, error)
	// KeepCopies undoes MoveCopies: the machine may hold copies again.
	KeepCopies(ctx context.Context, machine string) error
	// ForgetMachine deletes the package's records of a machine whose
	// cluster record is gone, and of the copies it held. done is false
	// while that's still going on. left says what stays on its disk. One
	// that turns out to have a volume's only copy, not in acknowledged,
	// keeps its records, and left says so.
	ForgetMachine(ctx context.Context, machine string, acknowledged []string) (left string, done bool, err error)
	// MoveHelpers restarts elsewhere the package's own pods on a drained
	// machine that hold no data, and that its disruption budgets would keep
	// there for ever, being the only one of their kind.
	MoveHelpers(ctx context.Context, machine string) error
	// Owns reports whether a pod is the package's own. Its disruption
	// budgets hold those back while the machine has a last copy.
	Owns(pod PodRef) bool
}

// CopyMove is how far moving a machine's copies has got.
type CopyMove struct {
	// Left are the volumes with a whole copy still on the machine, sorted.
	Left []CopyLeft
	// Moving: a copy of one of them is being made now.
	Moving bool
}

// CopyLeft is a volume whose copy is still on the machine.
type CopyLeft struct {
	VolumeRef
	// Last: no other machine that's ready and staying has a whole copy.
	Last bool
	// NoPlace: no other machine can take one.
	NoPlace bool
}

const (
	// CopyStallTimeout is how long a drain waits with no copy being made.
	CopyStallTimeout = 10 * time.Minute
	// noPlaceGrace is how long a last copy may have no machine to go to
	// before the drain stops: one may only be restarting.
	noPlaceGrace = time.Minute
	// CopyMoveTimeout bounds moving a machine's copies, from the approval's
	// execution: hundreds of GB take hours on a slow link.
	CopyMoveTimeout = 12 * time.Hour
	// copySeenEvery is how often a move in progress renews its stall time,
	// so it isn't a write on every pass.
	copySeenEvery = 2 * time.Minute
	// forgetTimeout is how long into a removal it still waits for the
	// storage package to forget the machine.
	forgetTimeout = NodeRemoveTimeout - 10*time.Minute
)

const (
	// ReasonMovingCopies: the drain is moving volumes' copies, before it
	// asks any pod to leave. The condition's time is when a copy was last
	// seen being made.
	ReasonMovingCopies = "MovingCopies"
	// ReasonCopiesRemain: the drain stopped, with copies still there.
	ReasonCopiesRemain = "CopiesRemain"
)

const movingCopiesText = "its volumes' copies are made on other machines first"

// volumeList names up to five volumes, with their claims.
func volumeList(vs []VolumeRef) string {
	const show = 5
	var parts []string
	for i, v := range vs {
		if i == show {
			parts = append(parts, fmt.Sprintf("and %d more", len(vs)-show))
			break
		}
		if v.Claim == "" {
			parts = append(parts, v.Volume)
		} else {
			parts = append(parts, fmt.Sprintf("%s (claim %s/%s)", v.Volume, v.ClaimNamespace, v.Claim))
		}
	}
	return strings.Join(parts, ", ")
}

// onlyCopyText says a machine has the only copy of volumes.
func onlyCopyText(vs []VolumeRef) string {
	return "it has the only usable copy of " + volumeList(vs) + ": that data has no other copy"
}

// drainStart is the Drained reason and message a drain begins with.
func (r *NodeReconciler) drainStart(prefix string) (reason, msg string) {
	if r.join.Copies != nil {
		return ReasonMovingCopies, prefix + movingCopiesText
	}
	return ReasonLeaveInProgress, prefix + "cordoned, its pods are asked to leave"
}

// moveCopies makes one pass at moving a draining machine's copies. c is its
// Drained condition (ReasonMovingCopies). It's done once every volume has a
// whole copy on a machine that stays, apart from those acknowledged. A copy
// with no machine to go to is left when the volume has another. stop says
// why the drain can't go on. progress is what to say meanwhile, and moved
// whether the stall time starts again.
func (r *NodeReconciler) moveCopies(ctx context.Context, n resource.Node, c resource.Condition, a resource.Approval, now time.Time, pass *nodePass) (done bool, stop, progress string, moved bool, err error) {
	seen := r.boundStart(c.LastTransitionTime)
	stalled := now.Sub(seen) > CopyStallTimeout
	machines, err := r.machines(ctx, pass)
	if err != nil {
		if stalled {
			return false, fmt.Sprintf("for %s the cluster couldn't be read (%v)", CopyStallTimeout, err), "", false, nil
		}
		return false, "", "", false, clusterErr(err)
	}
	m, found := findMachine(n, machines)
	if !found {
		return true, "", "", false, nil
	}
	if !m.Unschedulable {
		if stalled {
			return false, fmt.Sprintf("after %s the cluster still hadn't cordoned it", CopyStallTimeout), "", false, nil
		}
		return false, "", "waiting for the cluster to cordon it", false, nil
	}
	if !pass.moved {
		mctx, cancel := reserveWrite(ctx)
		pass.move, pass.moveErr = r.join.Copies.MoveCopies(mctx, m.Name)
		cancel()
		pass.moved = true
	}
	move := pass.move
	if err := pass.moveErr; err != nil {
		if stalled {
			return false, fmt.Sprintf("for %s its volumes' copies couldn't be moved (%v)", CopyStallTimeout, err), "", false, nil
		}
		return false, "", "", false, clusterErr(fmt.Errorf("moving %s's copies: %w", n.Metadata.Name, err))
	}
	var last, waiting []VolumeRef
	canMove := false
	for _, v := range move.Left {
		switch {
		case slices.Contains(a.Spec.Action.AcknowledgeVolumes, v.Volume), v.NoPlace && !v.Last:
			continue
		case v.Last:
			last = append(last, v.VolumeRef)
		}
		waiting = append(waiting, v.VolumeRef)
		canMove = canMove || !v.NoPlace
	}
	if len(waiting) == 0 {
		return true, "", "", false, nil
	}
	late := !a.Status.ExecutedAt.IsZero() && now.Sub(a.Status.ExecutedAt) > CopyMoveTimeout
	switch {
	case !canMove && !move.Moving && now.Sub(seen) > noPlaceGrace:
		return false, onlyCopyText(last) + ", and no other machine can take one now. Add or bring back a machine, or back the volume up", "", false, nil
	case late || (stalled && !move.Moving):
		why := fmt.Sprintf("no copy was being made for %s", CopyStallTimeout)
		if late {
			why = fmt.Sprintf("moving its copies took over %s", CopyMoveTimeout)
		}
		if len(last) > 0 {
			return false, why + "; " + onlyCopyText(last) + ". Check that another machine is ready and has room for it", "", false, nil
		}
		return false, why + "; still on it: " + volumeList(waiting) + ". Each has another copy; check that another machine is ready and has room", "", false, nil
	}
	progress = fmt.Sprintf("%d volumes' copies are being made on other machines: %s", len(waiting), volumeList(waiting))
	if !canMove && !move.Moving {
		progress = "no other machine can take a copy now: " + volumeList(waiting)
	}
	return false, "", progress, move.Moving && now.Sub(c.LastTransitionTime) > copySeenEvery, nil
}

// copiesStep runs a drain's first part, setting Drained in st. ready means
// the pods come next, in this same pass. stop ends the drain.
func (r *NodeReconciler) copiesStep(ctx context.Context, n *resource.Node, a resource.Approval, prefix string, now time.Time, pass *nodePass) (ready bool, stop string, err error) {
	st := &n.Status
	c := findCondition(st.Conditions, resource.NodeConditionDrained)
	if c == nil || c.Reason != ReasonMovingCopies {
		return true, "", nil
	}
	done, stop, progress, moved, err := r.moveCopies(ctx, *n, *c, a, now, pass)
	if err != nil || stop != "" {
		return false, stop, err
	}
	if done {
		// The pods' own time starts now.
		st.Conditions = restartCondition(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, ReasonLeaveInProgress,
			prefix+"cordoned, its pods are asked to leave", now)
		return true, "", nil
	}
	set := setCondition
	if moved {
		set = restartCondition
	}
	st.Conditions = set(st.Conditions, resource.NodeConditionDrained, resource.ConditionFalse, ReasonMovingCopies, prefix+progress, now)
	return false, "", nil
}

// fewerCopies says which volumes keep a copy on the drained machine, having
// no other machine to make it on: "" for none. They're down to fewer copies
// than asked for once it's off.
func (r *NodeReconciler) fewerCopies(ctx context.Context, n resource.Node) string {
	if r.join.Copies == nil || n.Status.ClusterName == "" {
		return ""
	}
	move, err := r.join.Copies.MoveCopies(ctx, n.Status.ClusterName)
	if err != nil {
		return ". Whether volumes still have a copy on it couldn't be read"
	}
	var left []VolumeRef
	for _, v := range move.Left {
		left = append(left, v.VolumeRef)
	}
	if len(left) == 0 {
		return ""
	}
	return ". No other machine could take a copy of " + volumeList(left) + ": without this one they have fewer copies than asked for"
}

// moveHelpers asks the storage package to move its helpers off a machine,
// when an eviction pass found its budgets holding some of its pods.
func moveHelpers(ctx context.Context, copies VolumeCopies, machine string, remaining []PodRef) error {
	if copies == nil || !slices.ContainsFunc(remaining, func(p PodRef) bool { return p.Reason == PodDisruptionBudget && copies.Owns(p) }) {
		return nil
	}
	return copies.MoveHelpers(ctx, machine)
}

// onlyCopies are the volumes whose last copy holds back one of the storage
// package's own pods among remaining; none when no such pod is held.
func onlyCopies(ctx context.Context, copies VolumeCopies, machine string, remaining []PodRef) ([]VolumeRef, error) {
	if copies == nil || machine == "" || !slices.ContainsFunc(remaining, func(p PodRef) bool { return p.Reason == PodDisruptionBudget && copies.Owns(p) }) {
		return nil, nil
	}
	return copies.LastCopies(ctx, machine)
}

// withoutCopyHolders is remaining without the storage package's pods held
// back by last copies that were all acknowledged: they go with the machine.
func (r *NodeReconciler) withoutCopyHolders(ctx context.Context, machine string, remaining []PodRef, acknowledged []string) ([]PodRef, error) {
	last, err := onlyCopies(ctx, r.join.Copies, machine, remaining)
	if err != nil || len(last) == 0 {
		return remaining, err
	}
	if slices.ContainsFunc(last, func(v VolumeRef) bool { return !slices.Contains(acknowledged, v.Volume) }) {
		return remaining, nil
	}
	return slices.DeleteFunc(slices.Clone(remaining), func(p PodRef) bool {
		return p.Reason == PodDisruptionBudget && r.join.Copies.Owns(p)
	}), nil
}

// stuckText is why pods are still on a machine: the volumes whose only copy
// it has, where that's what holds them, rather than the storage package's
// pods, which nobody should delete.
func stuckText(ctx context.Context, copies VolumeCopies, machine string, remaining []PodRef) (text string, data bool) {
	last, err := onlyCopies(ctx, copies, machine, remaining)
	if err != nil {
		return fmt.Sprintf("the storage package's pods wouldn't leave, and which volumes have their only copy there couldn't be read (%v)", err), true
	}
	if len(last) == 0 {
		return "", false
	}
	return onlyCopyText(last), true
}
