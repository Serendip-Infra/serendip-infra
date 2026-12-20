package reconcile

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// The join flow (spec 031 plan decisions 5, 7 and 9), run by the Node
// reconciler:
//
//   - Requested: the machine's compatibility and the recommended role are
//     worked out from its agent's report and the cluster, and, when
//     nothing blocks it, a join Approval is asked for on the machine's
//     behalf (requested by the reconciler, which holds no right to decide
//     it). It waits for a person (spec decision 2). A rejected one leaves
//     the Node Rejected here; an expired one is rejected by the approval
//     reconciler's expiry (expireJoin).
//   - Joining (the approval executed): operations in order. A machine
//     already in the cluster is adopted (one adopt). A worker joins with
//     issueJoinToken on the primary, then joinWorker on the machine.
//     The join ends Joined only once the cluster itself shows the machine
//     Ready, in the role and version asked (Amendment 1); a failed
//     operation, or a cluster that never shows it, ends it Failed.
//   - Rejected: the machine's credential is revoked and its heartbeats
//     forgotten. Nothing was ever installed.
//
// A control-plane member joins only as a step of an applied topology plan
// (decision 9, path 3), never through a plain join approval.

// NodeJoin is what the join and leave flows need beyond the Node
// reconciler's own stores. Without it (WithJoin) the reconciler leaves
// join requests, joins, drains and removals alone.
type NodeJoin struct {
	Approvals store.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	// ApprovalsFor lists the approvals whose target is the resource,
	// newest first.
	ApprovalsFor func(ctx context.Context, targetID string) ([]resource.Approval, error)
	// RevokeCredential revokes a Node's agent credential, reporting
	// whether there was a live one; revoking again is a no-op.
	RevokeCredential func(ctx context.Context, nodeID string) (bool, error)
	// InstanceID is this control plane's instance ID: a machine whose
	// agent reports it runs the primary.
	InstanceID string
	// Requirements are what the cluster's components need of a machine.
	Requirements topology.Requirements
	// TokenHeld reports whether a join token for forNode's use operation
	// still waits in memory for its claim (lost when serendipd restarts).
	// Nil: a lost token is found only once JoinTokenTTL has passed.
	TokenHeld func(forNode string, use resource.NodeOperationType) bool
	// ClusterAPIPort is the port the cluster's API listens on, on each
	// control-plane member: a worker joins through the primary's. Empty:
	// no worker can join (the join waits, saying why).
	ClusterAPIPort string
	// LocalVolumes is checked again when a removal starts (nodeleave.go).
	// Nil refuses every removal, as in NodeVerbs.
	LocalVolumes LocalVolumesFunc
	// Copies is the storage package that keeps volumes' copies on several
	// machines; nil: none.
	Copies VolumeCopies
}

// WithJoin turns the join and leave flows on.
func (r *NodeReconciler) WithJoin(j NodeJoin) *NodeReconciler {
	r.join = &j
	return r
}

const (
	// JoinTokenTTL is how long a join token waits in memory for the
	// joining machine's claim (plan decision 7).
	JoinTokenTTL = 30 * time.Minute
	// JoinVerifyTimeout is how long a machine whose join operation
	// succeeded may take to show Ready, as asked, in the cluster.
	JoinVerifyTimeout = 10 * time.Minute
	// joinTokenGrace is how long after a token operation finished its
	// token may still be on its way into memory.
	joinTokenGrace = time.Minute
	// maxJoinTokenAsks bounds the token operations one join makes.
	maxJoinTokenAsks = 3
	// joinRecheck is how often a join in progress is looked at: an
	// operation's progress doesn't bring its Node back.
	joinRecheck = 5 * time.Second
)

// Reasons for the Joined condition.
const (
	ReasonJoinInProgress = "InProgress"
	ReasonJoinFailed     = "JoinFailed"
	ReasonJoined         = "Joined"
)

// ErrJoinRefused is a join the Node can't take: its compatibility isn't
// known or blocks it, or the role isn't one a plain join gives.
var ErrJoinRefused = errors.New("join refused")

// CheckJoin applies the rules a join approval must pass, when it's asked
// for and when it executes: the machine's compatibility was checked and
// nothing blocks it, and the role is what a plain join can give (a worker,
// or the role an adopted machine already has).
func CheckJoin(n resource.Node, role resource.NodeRole) error {
	name, st := n.Metadata.Name, n.Status
	if len(st.Compatibility) == 0 || st.Recommendation == nil {
		return fmt.Errorf("%w: %s's compatibility hasn't been checked yet; try again shortly", ErrJoinRefused, name)
	}
	if !topology.Compatible(st.Compatibility) {
		var why []string
		for _, f := range st.Compatibility {
			if f.Blocking {
				why = append(why, f.Message)
			}
		}
		return fmt.Errorf("%w: %s can't join: %s", ErrJoinRefused, name, strings.Join(why, "; "))
	}
	rec := st.Recommendation
	switch {
	case rec.Adopt && role != rec.Role:
		return fmt.Errorf("%w: %s is already %s in the cluster; adopting it doesn't change its role", ErrJoinRefused, name, roleText(rec.Role))
	case !rec.Adopt && role == resource.NodeRoleControlPlane:
		return fmt.Errorf("%w: a new control-plane member joins only as a step of a topology plan (apply the plan instead)", ErrJoinRefused)
	}
	return nil
}

// JoinPreview is what a join does to the control plane, from the joined
// Nodes, for the approval's preview.
func JoinPreview(joined []resource.Node, name string, role resource.NodeRole) *resource.ApprovalPreview {
	members := 0
	for _, n := range joined {
		if (n.Status.Phase == resource.NodeJoined || n.Status.Phase == resource.NodeDraining) && n.Spec.Role == resource.NodeRoleControlPlane {
			members++
		}
	}
	out := &resource.ApprovalPreview{}
	if role == resource.NodeRoleControlPlane {
		members++
		out.Consequence = fmt.Sprintf("%s joins the control plane: %s, which survive the loss of %d", name, topology.MemberCount(members), topology.FaultTolerance(members))
	} else {
		out.Consequence = fmt.Sprintf("%s joins as a worker: the control plane is unchanged", name)
	}
	tol := topology.FaultTolerance(members)
	out.ControlPlaneMembers, out.FaultTolerance = &members, &tol
	return out
}

// settleRejected revokes a rejected (or removed) Node's credential and
// forgets its heartbeats. Both are no-ops once done, so a resync writes
// nothing.
func (r *NodeReconciler) settleRejected(ctx context.Context, n resource.Node) error {
	r.heartbeats.Forget(n.Metadata.ID)
	if r.join == nil || r.join.RevokeCredential == nil {
		return r.dropWatchConditions(ctx, n)
	}
	revoked, err := r.join.RevokeCredential(ctx, n.Metadata.ID)
	if err != nil {
		return fmt.Errorf("revoking %s's credential: %w", n.Metadata.Name, err)
	}
	if revoked {
		r.logf("serendipd: node %s (%s) is %s; its credential is revoked", n.Metadata.Name, n.Metadata.ID, phaseText(n.Status.Phase))
	}
	return r.dropWatchConditions(ctx, n)
}

// watchConditions are what the Node reconciler keeps current only while
// it watches a machine.
var watchConditions = []string{resource.NodeConditionHealthy, resource.NodeConditionAgentConnected,
	resource.NodeConditionSchedulable, resource.NodeConditionSettingsDrift}

// withoutWatchConditions is conds less the watch conditions.
func withoutWatchConditions(conds []resource.Condition) []resource.Condition {
	for _, t := range watchConditions {
		conds = removeCondition(conds, t)
	}
	return conds
}

// dropWatchConditions removes a Removed or Rejected Node's watch
// conditions, and a Removed one's join-time recommendation: no one
// watches it any more, so they would only mislead (T028 F8). Nothing is
// written when there's nothing to drop.
func (r *NodeReconciler) dropWatchConditions(ctx context.Context, n resource.Node) error {
	conds := withoutWatchConditions(n.Status.Conditions)
	staleRec := n.Status.Phase == resource.NodeRemoved && n.Status.Recommendation != nil
	if len(conds) == len(n.Status.Conditions) && !staleRec {
		return nil
	}
	n.Status.Conditions = conds
	if staleRec {
		n.Status.Recommendation = nil
	}
	if _, err := r.nodes.Update(ctx, n); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return RequeueAfter{}
		}
		return ignoreNotFound(err)
	}
	return nil
}

// joinStep moves a Requested or Joining Node along. It changes n's status
// in place (the caller writes it) and creates approvals and operations,
// each only once: it reads what exists first, so a pass repeated after a
// lost write creates nothing twice.
func (r *NodeReconciler) joinStep(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	if r.join == nil {
		return nil
	}
	switch n.Status.Phase {
	case resource.NodeRequested:
		return r.joinRequest(ctx, n, now, pass)
	case resource.NodeJoining:
		if n.Status.PlanID != "" {
			return nil // a plan step joins or promotes it (topology.go)
		}
		return r.joining(ctx, n, now, pass)
	}
	return nil
}

// machines reads the cluster's machines once per pass.
func (r *NodeReconciler) machines(ctx context.Context, pass *nodePass) ([]ClusterNode, error) {
	if r.cluster == nil {
		return nil, ErrProviderNotReady
	}
	if !pass.read {
		pass.machines, pass.err = r.cluster.Nodes(ctx)
		pass.read = true
	}
	return pass.machines, pass.err
}

// clusterErr turns a cluster read's error into the pass's answer: a
// provider not ready yet is a requeue, not a failure.
func clusterErr(err error) error {
	if errors.Is(err, ErrProviderNotReady) {
		return RequeueAfter{}
	}
	return fmt.Errorf("reading the cluster's machines: %w", err)
}

// joinRequest works out a Requested Node's compatibility and recommendation,
// asks for its join approval when nothing blocks it, and rejects it once
// its latest join approval was rejected.
func (r *NodeReconciler) joinRequest(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	approvals, err := r.joinApprovals(ctx, n.Metadata.ID)
	if err != nil {
		return err
	}
	if len(approvals) > 0 && approvals[0].Status.Phase == resource.ApprovalRejected {
		// A person turned it down through the approval: the request is
		// over, and nothing was installed (criterion 4).
		n.Status.Phase = resource.NodeRejected
		n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionJoined, resource.ConditionFalse,
			"Rejected", "the join was rejected by "+decider(approvals[0])+"; nothing was installed", now)
		return nil
	}
	if n.Status.Report == nil {
		return nil
	}
	machines, err := r.machines(ctx, pass)
	if err != nil {
		return clusterErr(err)
	}
	all, err := r.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	primary, hasPrimary := joinedPrimary(all)
	var primaryNet netip.Prefix
	if hasPrimary {
		primaryNet = nodePrefix(primary)
	}
	m, adopting := adoptable(*n, machines, all)
	addr := joinAddress(*n.Status.Report, primaryNet, m, adopting)

	cand := topology.Candidate{Report: *n.Status.Report, MemoryBytes: n.Status.MemoryBytes, Address: addr, Adopting: adopting}
	n.Status.Compatibility = topology.Compatibility(cand, primaryNet, r.join.Requirements)
	rec, offer := r.recommendation(*n, all, m, adopting, hasPrimary, primaryNet, addr)
	if old := n.Status.Recommendation; old != nil {
		rec.PlanID = old.PlanID // the planner's to set
	}
	n.Status.Recommendation = &rec

	if len(approvals) > 0 || offer == "" || !addr.IsValid() || !topology.Compatible(n.Status.Compatibility) {
		// One join approval per request: a person may ask for another
		// (another role), but the machine doesn't ask twice. An
		// incompatible machine is offered none (criterion 3). One waiting
		// for the primary is looked at again by the engine's 30 s resync.
		return nil
	}
	return r.askJoin(ctx, *n, all, offer, addr, rec, now)
}

// decider names who rejected an approval.
func decider(a resource.Approval) string {
	if d := a.Status.Decision; d != nil && d.By != nil {
		return d.By.Actor
	}
	return "a person"
}

// joinApprovals are the Node's join approvals, newest first.
func (r *NodeReconciler) joinApprovals(ctx context.Context, nodeID string) ([]resource.Approval, error) {
	if r.join.ApprovalsFor == nil {
		return nil, nil
	}
	all, err := r.join.ApprovalsFor(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	var out []resource.Approval
	for _, a := range all {
		if a.Spec.Action.Verb == resource.ApprovalVerbJoin && a.Spec.Action.Target.Kind == resource.KindNode {
			out = append(out, a)
		}
	}
	return out, nil
}

// joinedPrimary is the joined Node that runs Serendip's control plane.
func joinedPrimary(all []resource.Node) (resource.Node, bool) {
	for _, n := range all {
		if n.Status.Primary && (n.Status.Phase == resource.NodeJoined || n.Status.Phase == resource.NodeDraining) {
			return n, true
		}
	}
	return resource.Node{}, false
}

// nodePrefix is the Node's join address with the prefix length its agent
// reported for it, or a host prefix when it reported none.
func nodePrefix(n resource.Node) netip.Prefix {
	a, err := netip.ParseAddr(n.Spec.Address)
	if err != nil {
		return netip.Prefix{}
	}
	a = a.Unmap()
	if n.Status.Report != nil {
		for _, s := range n.Status.Report.Addresses {
			if p, err := topology.ParseAddress(s); err == nil && p.Addr() == a {
				return p
			}
		}
	}
	return netip.PrefixFrom(a, a.BitLen())
}

// adoptable is the cluster machine a Requested Node already is, if it
// runs the cluster: the one machine sharing one of its addresses that no
// other live Node maps to.
func adoptable(n resource.Node, machines []ClusterNode, all []resource.Node) (ClusterNode, bool) {
	if n.Status.Report == nil || !n.Status.Report.ClusterInstalled {
		return ClusterNode{}, false
	}
	mine := map[netip.Addr]bool{}
	for _, s := range n.Status.Report.Addresses {
		if p, err := topology.ParseAddress(s); err == nil {
			mine[p.Addr()] = true
		}
	}
	var match []ClusterNode
	for _, m := range machines {
		for _, s := range m.Addresses {
			if a, err := netip.ParseAddr(s); err == nil && mine[a.Unmap()] {
				match = append(match, m)
				break
			}
		}
	}
	if len(match) != 1 {
		return ClusterNode{}, false
	}
	for _, o := range all {
		if o.Metadata.ID == n.Metadata.ID || o.Status.Phase == resource.NodeRejected || o.Status.Phase == resource.NodeRemoved {
			continue
		}
		if o.Status.ClusterName == match[0].Name {
			return ClusterNode{}, false
		}
	}
	return match[0], true
}

// joinAddress is the address the machine joins on. Adopted: the cluster's
// own address for it. Otherwise one the agent found reaches the primary,
// preferring the primary's subnet; failing that, one on the subnet (the
// compatibility check then says it can't reach the primary).
func joinAddress(rep resource.NodeReport, primaryNet netip.Prefix, m ClusterNode, adopting bool) netip.Addr {
	var mine []netip.Addr
	for _, s := range rep.Addresses {
		if p, err := topology.ParseAddress(s); err == nil {
			mine = append(mine, p.Addr())
		}
	}
	if adopting {
		for _, s := range m.Addresses {
			if a, err := netip.ParseAddr(s); err == nil && slices.Contains(mine, a.Unmap()) {
				return a.Unmap()
			}
		}
		return netip.Addr{}
	}
	reaches := func(a netip.Addr) bool {
		for k, ok := range rep.ReachesPrimary {
			if b, err := netip.ParseAddr(k); err == nil && ok && b.Unmap() == a {
				return true
			}
		}
		return false
	}
	onSubnet := func(a netip.Addr) bool { return primaryNet.IsValid() && primaryNet.Masked().Contains(a) }
	for _, pick := range []func(netip.Addr) bool{
		func(a netip.Addr) bool { return reaches(a) && onSubnet(a) },
		reaches,
		onSubnet,
	} {
		for _, a := range mine {
			if pick(a) {
				return a
			}
		}
	}
	return netip.Addr{}
}

// recommendation is the role recommended for a Requested Node, and the
// role its join approval offers ("" when none is offered yet). A machine
// already in the cluster keeps its role. A role the planner gives through
// a plan (the third machine's HA plan) is offered as the plan; the join
// approval then offers its alternative, a worker.
func (r *NodeReconciler) recommendation(n resource.Node, all []resource.Node, m ClusterNode, adopting, hasPrimary bool,
	primaryNet netip.Prefix, addr netip.Addr) (resource.NodeRecommendation, resource.NodeRole) {
	rec := resource.NodeRecommendation{}
	if addr.IsValid() {
		rec.Address = addr.String()
	}
	if adopting {
		rec.Adopt, rec.Role = true, resource.NodeRoleWorker
		if m.ControlPlane {
			rec.Role = resource.NodeRoleControlPlane
		}
		rec.Reasons = []string{fmt.Sprintf("already in this cluster as %s (%s): adopted as it is, nothing is installed", roleText(rec.Role), m.Name)}
		if r.join.InstanceID != "" && n.Status.Report.ControlPlaneInstance == r.join.InstanceID {
			rec.Reasons = append(rec.Reasons, "it runs this Serendip control plane: it becomes the primary")
		}
		return rec, rec.Role
	}
	if !hasPrimary {
		rec.Role = resource.NodeRoleWorker
		rec.Reasons = []string{"no primary has joined yet: adopt the machine that runs Serendip first, then this one can join"}
		return rec, ""
	}
	inv := topology.Inventory{Nodes: joinedViews(all)}
	view := topology.NodeView{ID: n.Metadata.Name, MemoryBytes: n.Status.MemoryBytes, DiskType: n.Status.DiskType}
	if addr.IsValid() {
		view.Address = netip.PrefixFrom(addr, addr.BitLen())
		if primaryNet.IsValid() && primaryNet.Masked().Contains(addr) {
			view.Address = netip.PrefixFrom(addr, primaryNet.Bits())
		}
	}
	inv.Pending = []topology.NodeView{view}
	for _, v := range inv.Nodes {
		if v.Primary && v.Role == resource.NodeRoleControlPlane {
			inv.Datastore = primaryDatastore(all)
		}
	}
	recs := topology.Recommend(inv)
	if len(recs) == 0 {
		rec.Role = resource.NodeRoleWorker
		return rec, resource.NodeRoleWorker
	}
	got := recs[0]
	rec.Role, rec.Reasons = got.Role, got.Reasons
	if got.Plan != nil {
		alt := got.Alternative
		if alt == "" {
			alt = resource.NodeRoleWorker
		}
		rec.Reasons = append(slices.Clone(rec.Reasons), "joining as a worker only is offered now; the plan is offered for approval separately")
		return rec, alt
	}
	return rec, got.Role
}

// joinedViews are the joined Nodes as the planner sees them.
func joinedViews(all []resource.Node) []topology.NodeView {
	var out []topology.NodeView
	for _, n := range all {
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
			Address:     nodePrefix(n),
		})
	}
	return out
}

func primaryDatastore(all []resource.Node) string {
	if p, ok := joinedPrimary(all); ok && p.Status.Datastore != "" {
		return p.Status.Datastore
	}
	return resource.DatastoreEmbedded
}

func conditionIs(cs []resource.Condition, typ string, want resource.ConditionStatus) bool {
	c := findCondition(cs, typ)
	return c != nil && c.Status == want
}

// askJoin creates the join approval on the machine's behalf. The record
// says who filed it: the reconciler (as the audit row does), with no
// principal, like other server-side requests; the reason and the request
// decision name the machine. Nobody's role allowed it, so it waits for a
// person (spec decision 2).
func (r *NodeReconciler) askJoin(ctx context.Context, n resource.Node, all []resource.Node, role resource.NodeRole,
	addr netip.Addr, rec resource.NodeRecommendation, now time.Time) error {
	name := n.Metadata.Name
	reason := fmt.Sprintf("%s asks to join as %s on %s. Recommended: %s", name, roleText(role), addr, roleText(rec.Role))
	if len(rec.Reasons) > 0 {
		reason += " (" + strings.Join(rec.Reasons, "; ") + ")"
	}
	if len(reason) > resource.MaxApprovalReasonLen {
		reason = reason[:resource.MaxApprovalReasonLen-3] + "..."
	}
	spec := resource.ApprovalSpec{
		Action: resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: resource.Scope{Kind: resource.KindNode, ID: n.Metadata.ID},
			Role: role, Address: addr.String()},
		Reason: reason,
	}
	if err := resource.ValidateApprovalSpec(spec); err != nil {
		return err
	}
	a := resource.Approval{
		Metadata: resource.Metadata{ID: id.New(), Name: fmt.Sprintf("%s %s/%s", resource.ApprovalVerbJoin, resource.KindNode, name)},
		Spec:     spec,
		Status: resource.ApprovalStatus{
			Phase:           resource.ApprovalPending,
			RequestedBy:     resource.ApprovalActor{Actor: ActorName},
			RequestedAt:     now,
			ExpiresAt:       now.Add(resource.ApprovalTTL),
			RequestDecision: fmt.Sprintf("needsApproval: filed by the reconciler for node:%s after it redeemed its invitation; every join waits for a person (spec 031 decision 2)", name),
			// No TargetVersion: a Node's version moves with every
			// heartbeat, so a join is checked by its phase instead
			// (nodeWrite).
			TargetName:  name,
			BlastRadius: []resource.ApprovalRef{{Kind: resource.KindNode, ID: n.Metadata.ID, Name: name}},
			Preview:     JoinPreview(all, name, role),
		},
	}
	a.Status.Conditions = setCondition(nil, resource.ApprovalConditionDecided, resource.ConditionFalse, "AwaitingDecision",
		"waiting for a person allowed to join it to approve or reject", now)
	if _, err := r.join.Approvals.Create(ctx, a); err != nil {
		return fmt.Errorf("asking for %s's join approval: %w", name, err)
	}
	r.logf("serendipd: node %s (%s) asks to join as %s on %s; approval %s waits for a person", name, n.Metadata.ID, roleText(role), addr, a.Metadata.ID)
	return nil
}

// joining runs an approved join's operations, one at a time, and ends it
// Joined or Failed.
func (r *NodeReconciler) joining(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	approvals, err := r.joinApprovals(ctx, n.Metadata.ID)
	if err != nil {
		return err
	}
	var approval resource.Approval
	for _, a := range approvals {
		if a.Status.Phase == resource.ApprovalExecuted {
			approval = a
			break
		}
	}
	if approval.Metadata.ID == "" {
		return r.failJoin(ctx, n, nil, "no executed join approval names this Node", now)
	}
	ops, err := r.opsOf(ctx, n.Metadata.ID, approval.Metadata.ID)
	if err != nil {
		return err
	}
	if err := CheckJoin(*n, n.Spec.Role); err != nil {
		return r.failJoin(ctx, n, ops, strings.TrimPrefix(err.Error(), ErrJoinRefused.Error()+": "), now)
	}
	if n.Status.Recommendation.Adopt {
		return r.adopting(ctx, n, ops, approval, now, pass)
	}
	return r.joiningWorker(ctx, n, ops, approval, now, pass)
}

// opsOf are the Node's operations an approval allowed, oldest first.
func (r *NodeReconciler) opsOf(ctx context.Context, nodeID, approvalID string) ([]resource.NodeOperation, error) {
	if r.opsFor == nil {
		return nil, errors.New("the Node's operations can't be read")
	}
	all, err := r.opsFor(ctx, nodeID)
	if err != nil {
		return nil, err
	}
	var out []resource.NodeOperation
	for _, op := range all {
		if op.Spec.ApprovalID == approvalID {
			out = append(out, op)
		}
	}
	return out, nil
}

// lastOf is the latest operation of type t.
func lastOf(ops []resource.NodeOperation, t resource.NodeOperationType) (resource.NodeOperation, bool) {
	for _, op := range slices.Backward(ops) {
		if op.Spec.Type == t {
			return op, true
		}
	}
	return resource.NodeOperation{}, false
}

// adopting: one adopt operation, then the cluster's own record of the
// machine, in the role it already has.
func (r *NodeReconciler) adopting(ctx context.Context, n *resource.Node, ops []resource.NodeOperation, approval resource.Approval,
	now time.Time, pass *nodePass) error {
	op, ok := lastOf(ops, resource.OpAdopt)
	if !ok {
		if err := r.createOp(ctx, *n, resource.OpAdopt, nil, approval.Metadata.ID); err != nil {
			return err
		}
		joinProgress(n, "adopting: the machine's agent reads the cluster it runs", now)
		return RequeueAfter{Delay: joinRecheck}
	}
	switch op.Status.Phase {
	case resource.OpFailed:
		return r.failJoin(ctx, n, ops, "adopt failed: "+op.Status.Error, now)
	case resource.OpPending, resource.OpClaimed:
		joinProgress(n, "adopting: the machine's agent reads the cluster it runs", now)
		return RequeueAfter{Delay: joinRecheck}
	}
	if n.Spec.Role == resource.NodeRoleControlPlane {
		n.Status.Datastore = op.Status.Result["datastore"]
	}
	if r.join.InstanceID != "" && n.Status.Report != nil && n.Status.Report.ControlPlaneInstance == r.join.InstanceID {
		all, err := r.nodes.List(ctx, store.ListOptions{})
		if err != nil {
			return err
		}
		for _, o := range all {
			if o.Metadata.ID != n.Metadata.ID && o.Status.Primary && o.Status.Phase != resource.NodeRemoved && o.Status.Phase != resource.NodeRejected {
				return r.failJoin(ctx, n, ops, fmt.Sprintf("it reports running this Serendip control plane, but %s is the primary already", o.Metadata.Name), now)
			}
		}
		n.Status.Primary = true
	}
	return r.verifyJoin(ctx, n, ops, op, "", now, pass)
}

// joiningWorker: a join token made on the primary, then the machine's
// worker join with it, then the cluster's own record of the machine.
func (r *NodeReconciler) joiningWorker(ctx context.Context, n *resource.Node, ops []resource.NodeOperation, approval resource.Approval,
	now time.Time, pass *nodePass) error {
	all, err := r.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	primary, ok := joinedPrimary(all)
	if r.join.ClusterAPIPort == "" {
		joinProgress(n, "waiting: this server doesn't know the cluster API's port, so a worker can't be pointed at the primary", now)
		return RequeueAfter{Delay: joinRecheck}
	}
	if !ok || primary.Spec.Address == "" || primary.Status.ClusterVersion == "" {
		joinProgress(n, "waiting for the primary: it must be joined, with its address and cluster version known", now)
		return RequeueAfter{Delay: joinRecheck}
	}
	version := primary.Status.ClusterVersion
	join, hasJoin := lastOf(ops, resource.OpJoinWorker)
	if hasJoin {
		switch join.Status.Phase {
		case resource.OpFailed:
			return r.failJoin(ctx, n, ops, "joinWorker failed: "+join.Status.Error, now)
		case resource.OpSucceeded:
			return r.verifyJoin(ctx, n, ops, join, version, now, pass)
		case resource.OpClaimed:
			// The install takes minutes; the agent's result is looked at
			// less often than the quick steps.
			joinProgress(n, "joining: the machine installs the cluster's worker", now)
			return RequeueAfter{Delay: 3 * joinRecheck}
		}
	}
	// No join yet, or one waiting for its token: the token's state decides.
	tokens, err := r.opsOf(ctx, primary.Metadata.ID, approval.Metadata.ID)
	if err != nil {
		return err
	}
	tokens = slices.DeleteFunc(tokens, func(op resource.NodeOperation) bool {
		return op.Spec.Type != resource.OpIssueJoinToken || op.Spec.Params["forNode"] != n.Metadata.ID
	})
	token, hasToken := lastOf(tokens, resource.OpIssueJoinToken)
	askToken := func(why string) error {
		if len(tokens) >= maxJoinTokenAsks {
			return r.failJoin(ctx, n, ops, fmt.Sprintf("%s, and %d join tokens were asked for already", why, len(tokens)), now)
		}
		if err := r.createOp(ctx, primary, resource.OpIssueJoinToken, map[string]string{"forNode": n.Metadata.ID}, approval.Metadata.ID); err != nil {
			return err
		}
		joinProgress(n, "joining: the primary makes a join token", now)
		return RequeueAfter{Delay: joinRecheck}
	}
	switch {
	case !hasToken:
		return askToken("")
	case token.Status.Phase == resource.OpFailed:
		return askToken("making a join token failed (" + token.Status.Error + ")")
	case token.Status.Phase != resource.OpSucceeded:
		joinProgress(n, "joining: the primary makes a join token", now)
		return RequeueAfter{Delay: joinRecheck}
	}
	if !hasJoin {
		params := map[string]string{"version": version, "server": "https://" + net.JoinHostPort(primary.Spec.Address, r.join.ClusterAPIPort),
			"address": n.Spec.Address}
		// The cluster's settings, as the primary reported them: a worker
		// takes no server flags from them, but the host settings its
		// network needs (bug #527).
		more, err := clusterSettings(ctx, r.opsFor, primary.Metadata.ID)
		if err != nil {
			return err
		}
		maps.Copy(params, more)
		if err := r.createOp(ctx, *n, resource.OpJoinWorker, params, approval.Metadata.ID); err != nil {
			return err
		}
		joinProgress(n, "joining: the machine installs the cluster's worker", now)
		return RequeueAfter{Delay: joinRecheck}
	}
	// joinWorker is Pending: it's claimable only while its token waits in
	// memory. A restart or the token's expiry loses it: ask again.
	if tokenLost(r.join.TokenHeld, n.Metadata.ID, resource.OpJoinWorker, token, now) {
		return askToken("the join token was lost before the machine claimed it (serendipd restarted, or it expired)")
	}
	joinProgress(n, "joining: waiting for the machine's agent to take its join", now)
	return RequeueAfter{Delay: joinRecheck}
}

// verifyJoin ends a join whose operation succeeded: Joined once the
// cluster shows the machine Ready, in the role and (for a worker) the
// version asked (Amendment 1); Failed when it shows something else, or
// nothing within JoinVerifyTimeout.
func (r *NodeReconciler) verifyJoin(ctx context.Context, n *resource.Node, ops []resource.NodeOperation, op resource.NodeOperation,
	version string, now time.Time, pass *nodePass) error {
	machines, err := r.machines(ctx, pass)
	if err != nil {
		return clusterErr(err)
	}
	if n.Status.ClusterName == "" {
		if name := op.Status.Result["clusterName"]; name != "" && slices.ContainsFunc(machines, func(m ClusterNode) bool { return m.Name == name }) {
			n.Status.ClusterName = name
		}
	}
	m, found := findMachine(*n, machines)
	done := op.Status.FinishedAt
	if done.IsZero() {
		done = r.started // not recorded: counted from this process's start
	}
	wait := func(msg string) error {
		if now.Sub(done) > JoinVerifyTimeout {
			return r.failJoin(ctx, n, ops, fmt.Sprintf("%s, %s after the machine reported it done", msg, JoinVerifyTimeout), now)
		}
		joinProgress(n, "checking: "+msg, now)
		return RequeueAfter{Delay: joinRecheck}
	}
	if !found {
		return wait("the cluster doesn't list the machine on " + n.Spec.Address + " yet")
	}
	n.Status.ClusterName, n.Status.ClusterUID = m.Name, m.UID
	n.Status.Ready, n.Status.ClusterVersion = string(condStatus(m.Ready)), m.Version
	if m.ControlPlane != (n.Spec.Role == resource.NodeRoleControlPlane) {
		return r.failJoin(ctx, n, ops, fmt.Sprintf("the cluster shows %s as %s, not %s", m.Name, roleText(clusterRole(m)), roleText(n.Spec.Role)), now)
	}
	if version != "" && m.Version != version {
		return r.failJoin(ctx, n, ops, fmt.Sprintf("the cluster shows %s running %s, not the cluster's %s", m.Name, m.Version, version), now)
	}
	if !m.Ready {
		return wait("the cluster shows " + m.Name + " not Ready")
	}
	n.Status.Phase = resource.NodeJoined
	n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionJoined, resource.ConditionTrue, ReasonJoined,
		fmt.Sprintf("the cluster shows %s Ready as %s", m.Name, roleText(n.Spec.Role)), now)
	r.logf("serendipd: node %s (%s) joined as %s (%s)", n.Metadata.Name, n.Metadata.ID, roleText(n.Spec.Role), m.Name)
	return nil
}

func clusterRole(m ClusterNode) resource.NodeRole {
	if m.ControlPlane {
		return resource.NodeRoleControlPlane
	}
	return resource.NodeRoleWorker
}

// joinProgress records where a join is.
func joinProgress(n *resource.Node, msg string, now time.Time) {
	n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionJoined, resource.ConditionFalse, ReasonJoinInProgress, msg, now)
}

// failJoin ends a join Failed, with why in the Joined condition. Its
// operations still Pending are failed too, so no agent picks one up
// later: the Node's own, and a token operation on the primary made for
// it. What a claimed one already did (a token already made) is for a
// person to check; such a token is dropped by the agent channel, which
// holds tokens only for a joining Node.
func (r *NodeReconciler) failJoin(ctx context.Context, n *resource.Node, ops []resource.NodeOperation, why string, now time.Time) error {
	tokenOps, err := r.pendingTokenOps(ctx, n.Metadata.ID)
	if err != nil {
		return err
	}
	ops = append(slices.Clone(ops), tokenOps...)
	var errs []error
	for _, op := range ops {
		if op.Status.Phase != resource.OpPending || resource.NodeOperationTransition(op.Status.Phase, resource.OpFailed) != nil {
			continue
		}
		op.Status.Phase, op.Status.FinishedAt = resource.OpFailed, now
		op.Status.Error = "not run: the join stopped (" + why + ")"
		if len(op.Status.Error) > resource.MaxOperationTextLen {
			op.Status.Error = op.Status.Error[:resource.MaxOperationTextLen-3] + "..."
		}
		if _, err := r.operations.Update(ctx, op); err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, fmt.Errorf("failing operation %s: %w", op.Metadata.ID, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err // the Node is failed on the retry, once its operations are
	}
	if n.Status.Phase == resource.NodeJoining {
		// A join that never completed makes no primary.
		n.Status.Primary = false
	}
	n.Status.Phase = resource.NodeFailed
	n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionJoined, resource.ConditionFalse, ReasonJoinFailed,
		"the join stopped: "+why+". Check the machine, then remove this Node and invite it again", now)
	r.logf("serendipd: node %s (%s): the join failed: %s", n.Metadata.Name, n.Metadata.ID, why)
	return nil
}

// pendingTokenOps are the Pending token operations on the primary made
// for nodeID.
func (r *NodeReconciler) pendingTokenOps(ctx context.Context, nodeID string) ([]resource.NodeOperation, error) {
	all, err := r.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	primary, ok := joinedPrimary(all)
	if !ok || primary.Metadata.ID == nodeID || r.opsFor == nil {
		return nil, nil
	}
	ops, err := r.opsFor(ctx, primary.Metadata.ID, resource.OpPending)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(ops, func(op resource.NodeOperation) bool {
		return op.Spec.Type != resource.OpIssueJoinToken || op.Spec.Params["forNode"] != nodeID
	}), nil
}

// createOp creates an operation for owner's agent, allowed by approvalID.
func (r *NodeReconciler) createOp(ctx context.Context, owner resource.Node, t resource.NodeOperationType, params map[string]string, approvalID string) error {
	op := resource.NodeOperation{
		Metadata: resource.Metadata{Name: fmt.Sprintf("%s %s", t, owner.Metadata.Name),
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindNode, ID: owner.Metadata.ID}}},
		Spec:   resource.NodeOperationSpec{Type: t, Params: params, ApprovalID: approvalID},
		Status: resource.NodeOperationStatus{Phase: resource.OpPending},
	}
	if err := resource.ValidateNodeOperation(op.Metadata, op.Spec); err != nil {
		return err
	}
	if _, err := r.operations.Create(ctx, op); err != nil {
		return fmt.Errorf("creating %s's %s operation: %w", owner.Metadata.Name, t, err)
	}
	return nil
}
