package reconcile

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// The topology planner and the plan runner (spec 031 plan decision 11).
//
// The planner proposes: from the Nodes it works out the inventory, asks
// core/topology what each machine waiting to join should be, and keeps
// one Proposed plan per recommendation that needs one (the third
// machine's HA plan, or a member that makes an even count odd). A plan
// made from an inventory that has moved on is Superseded. For each new
// plan it files an apply Approval, which always waits for a person. It
// never applies anything.
//
// The runner runs an Approved plan: one step at a time, each checked
// before the next. A failed step stops the plan there, Failed, with what
// state the cluster is in and what to do; nothing is undone
// automatically (spec decision 5).

// PlannerRef is the reference the planner runs under: the engine's resync
// brings it back with the plans (TopologyLister).
var PlannerRef = graph.ResourceRef{Kind: resource.KindTopologyPlan, ID: "planner"}

// Plan timings.
const (
	// PlanStepTimeout bounds how long a step's check may wait for the
	// cluster to show what the step's operation did, and how long a
	// promotion's drain may take (plan decision 12: 10 minutes).
	PlanStepTimeout = 10 * time.Minute
	// JoinFailedGrace is how long a step whose join operation failed
	// still looks for the machine in the cluster before failing with the
	// agent's error, from the failure or serendipd's start, whichever is
	// later (T028's F10: the agent's Ready wait ran out while the primary
	// was down, and the machine came up Ready after the primary did).
	JoinFailedGrace = 5 * time.Minute
)

// TopologyConfig is what the planner and the runner need.
type TopologyConfig struct {
	Plans      store.Store[resource.TopologyPlanSpec, resource.TopologyPlanStatus]
	Nodes      store.Store[resource.NodeSpec, resource.NodeStatus]
	Operations store.Store[resource.NodeOperationSpec, resource.NodeOperationStatus]
	OpsFor     NodeOperationsFunc
	Approvals  store.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	// ApprovalsFor lists the approvals whose target is the resource.
	ApprovalsFor func(ctx context.Context, targetID string) ([]resource.Approval, error)
	// Cluster may be nil: the planner still proposes, and the runner
	// waits for it.
	Cluster NodeCluster
	// TokenHeld and ClusterAPIPort are as in NodeJoin.
	TokenHeld      func(forNode string, use resource.NodeOperationType) bool
	ClusterAPIPort string
	// ReplicatedStorage reports whether the replicated storage package is
	// installed, so its machines need preparing; nil: never.
	ReplicatedStorage func(ctx context.Context) (bool, error)
	// Copies is as in NodeJoin.
	Copies VolumeCopies
}

// TopologyReconciler is the planner (PlannerRef) and the runner (every
// other TopologyPlan).
type TopologyReconciler struct {
	c TopologyConfig
	// erring is when each plan's current step first failed to read or
	// write, cleared by a pass that doesn't (the one goroutine's).
	erring  map[string]time.Time
	now     func() time.Time
	started time.Time
	logf    func(format string, args ...any)
}

// NewTopologyReconciler returns a TopologyReconciler.
func NewTopologyReconciler(c TopologyConfig) *TopologyReconciler {
	return &TopologyReconciler{c: c, now: time.Now, started: time.Now(), logf: log.Printf, erring: map[string]time.Time{}}
}

// WithClock replaces the clock and the process start time, for tests.
func (r *TopologyReconciler) WithClock(now func() time.Time, started time.Time) *TopologyReconciler {
	r.now, r.started = now, started
	return r
}

// WithLogf replaces where notes are logged, for tests.
func (r *TopologyReconciler) WithLogf(logf func(format string, args ...any)) *TopologyReconciler {
	r.logf = logf
	return r
}

var _ Reconciler = (*TopologyReconciler)(nil)

// TopologyLister is the engine's resync list: the planner, and every plan
// that isn't finished.
func TopologyLister(plans store.Store[resource.TopologyPlanSpec, resource.TopologyPlanStatus]) func(context.Context) ([]graph.ResourceRef, error) {
	return func(ctx context.Context) ([]graph.ResourceRef, error) {
		all, err := plans.List(ctx, store.ListOptions{})
		if err != nil {
			return nil, err
		}
		refs := []graph.ResourceRef{PlannerRef}
		for _, p := range all {
			if !planFinished(p.Status.Phase) {
				refs = append(refs, graph.ResourceRef{Kind: resource.KindTopologyPlan, ID: p.Metadata.ID})
			}
		}
		return refs, nil
	}
}

func planFinished(p resource.PlanPhase) bool {
	return p == resource.PlanSucceeded || p == resource.PlanFailed || p == resource.PlanSuperseded
}

func (r *TopologyReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	if ref == PlannerRef {
		return r.propose(ctx)
	}
	p, err := r.c.Plans.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	switch p.Status.Phase {
	case resource.PlanApproved:
		return r.start(ctx, p)
	case resource.PlanRunning:
		return r.run(ctx, p)
	}
	return nil
}

// planInventory is the cluster as the planner sees it, with the Nodes
// behind each view. Views are named by the Node's name, so the planner's
// reasons read well; a plan's steps name Node IDs.
type planInventory struct {
	inv    topology.Inventory
	byName map[string]resource.Node
}

// inventoryOf builds the inventory: joined Nodes, and the compatible ones
// waiting to join (not adopting), in the order they asked.
func inventoryOf(all []resource.Node) planInventory {
	out := planInventory{byName: map[string]resource.Node{}}
	for _, n := range all {
		out.byName[n.Metadata.Name] = n
	}
	out.inv.Nodes = joinedViews(all)
	primaryNet := netip.Prefix{}
	if p, ok := joinedPrimary(all); ok {
		primaryNet = nodePrefix(p)
	}
	var pending []resource.Node
	for _, n := range all {
		rec := n.Status.Recommendation
		if n.Status.Phase == resource.NodeRequested && rec != nil && !rec.Adopt && rec.Address != "" && topology.Compatible(n.Status.Compatibility) {
			pending = append(pending, n)
		}
	}
	slices.SortStableFunc(pending, func(a, b resource.Node) int {
		return cmp.Or(a.Metadata.CreatedAt.Compare(b.Metadata.CreatedAt), strings.Compare(a.Metadata.Name, b.Metadata.Name))
	})
	for _, n := range pending {
		v := topology.NodeView{ID: n.Metadata.Name, MemoryBytes: n.Status.MemoryBytes, DiskType: n.Status.DiskType}
		if a, err := netip.ParseAddr(n.Status.Recommendation.Address); err == nil {
			v.Address = netip.PrefixFrom(a, a.BitLen())
			if primaryNet.IsValid() && primaryNet.Masked().Contains(a) {
				v.Address = netip.PrefixFrom(a, primaryNet.Bits())
			}
		}
		out.inv.Pending = append(out.inv.Pending, v)
	}
	out.inv.Datastore = primaryDatastore(all)
	out.inv.Version = inventoryVersion(out.inv)
	if p, ok := joinedPrimary(all); ok {
		// The Node reconciler reads the cluster for it (spec 037).
		c := findCondition(p.Status.Conditions, resource.NodeConditionBundledIngress)
		out.inv.BundledIngress = c != nil && c.Status == resource.ConditionTrue
	}
	return out
}

// inventoryVersion is a digest of what a plan is made from: the machines,
// their roles and sizes, and the datastore. Health and cordons are left
// out, so a machine's minute offline doesn't supersede a plan someone is
// about to approve (a step's own checks find a machine that isn't Ready).
func inventoryVersion(inv topology.Inventory) string {
	h := sha256.New()
	line := func(kind string, v topology.NodeView) {
		fmt.Fprintf(h, "%s %s %s %t %d %s %s\n", kind, v.ID, v.Role, v.Primary, v.MemoryBytes, v.DiskType, v.Address)
	}
	nodes := slices.Clone(inv.Nodes)
	slices.SortFunc(nodes, func(a, b topology.NodeView) int { return strings.Compare(a.ID, b.ID) })
	for _, v := range nodes {
		line("joined", v)
	}
	for _, v := range inv.Pending {
		line("pending", v)
	}
	fmt.Fprintf(h, "datastore %s\n", inv.Datastore)
	return hex.EncodeToString(h.Sum(nil))[:32]
}

// withIDs turns a plan's step Node names into Node IDs.
func (pi planInventory) withIDs(spec resource.TopologyPlanSpec) (resource.TopologyPlanSpec, error) {
	spec.Steps = slices.Clone(spec.Steps)
	for i, s := range spec.Steps {
		if s.NodeID == "" {
			continue
		}
		n, ok := pi.byName[s.NodeID]
		if !ok {
			return spec, fmt.Errorf("plan step %d names %s, which isn't a Node", s.N, s.NodeID)
		}
		spec.Steps[i].NodeID = n.Metadata.ID
	}
	return spec, nil
}

// planKey says what a plan is for: the machine it joins to the control
// plane. Plans that join none (PlanDown's demotion) share one key.
func planKey(spec resource.TopologyPlanSpec) string {
	for _, s := range spec.Steps {
		if s.Action == resource.PlanJoinControlPlane {
			return "join:" + s.NodeID
		}
	}
	return string(spec.Goal)
}

// propose keeps the Proposed plans in step with the inventory: one per
// recommendation that needs a plan, each with its apply approval;
// superseded once its inventory has moved on. A Node waiting to join
// carries its plan's ID in its recommendation.
//
// With no machine waiting to join and an even count of members (after a
// removal), it proposes PlanDown's demotion, but not while the cluster is
// changing: a plan running, or a machine joining or being removed.
func (r *TopologyReconciler) propose(ctx context.Context) error {
	all, err := r.c.Nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	pi := inventoryOf(all)
	desired := map[string]resource.TopologyPlanSpec{}
	byNode := map[string]string{} // pending Node ID -> its plan's key
	if _, ok := joinedPrimary(all); ok {
		for _, rec := range topology.Recommend(pi.inv) {
			if rec.Plan == nil {
				continue
			}
			spec, err := pi.withIDs(*rec.Plan)
			if err != nil {
				return err
			}
			key := planKey(spec)
			desired[key] = spec
			byNode[pi.byName[rec.NodeID].Metadata.ID] = key
		}
	}

	plans, err := r.c.Plans.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	for _, p := range plans {
		if p.Status.Phase == resource.PlanRunning {
			// Nothing is proposed while a plan runs: its steps change the
			// inventory, and the machine it joins still waits until its
			// step, so the same plan would be proposed again (T026 live).
			// The next pass after it ends proposes from what it left.
			return nil
		}
	}
	if _, ok := joinedPrimary(all); ok && len(desired) == 0 && !changing(all, plans) {
		// An even count with no machine waiting to make it odd: back down
		// to an odd one (plan decision 12).
		spec, err := topology.PlanDown(pi.inv, "")
		switch {
		case err == nil:
			if spec, err = pi.withIDs(spec); err != nil {
				return err
			}
			desired[planKey(spec)] = spec
		case !errors.Is(err, topology.ErrNothingToPlan) && !errors.Is(err, topology.ErrRefused):
			return err
		}
	}
	if _, ok := joinedPrimary(all); ok && !changing(all, plans) {
		// The bundled ingress controller's removal (spec 037 decision 3),
		// beside the other plans: the runner starts one at a time.
		spec, err := topology.PlanRemoveBundledIngress(pi.inv)
		switch {
		case err == nil:
			if spec, err = pi.withIDs(spec); err != nil {
				return err
			}
			desired[planKey(spec)] = spec
		case !errors.Is(err, topology.ErrNothingToPlan) && !errors.Is(err, topology.ErrRefused):
			return err
		}
	}
	if err := r.wantReplicatedStorage(ctx, all, plans, pi, desired); err != nil {
		return err
	}
	have := map[string]resource.TopologyPlan{}
	var errs []error
	for _, p := range plans {
		// The same plan isn't proposed again after it failed: a person
		// looks first; a changed cluster makes a new one. The bundled
		// ingress controller's removal is an exception (spec 037 plan
		// Amendment 1), and so is preparing for replicated storage: their
		// steps are safe to repeat, and their failure says to apply a new
		// plan; that plan still waits for a person.
		if want, ok := desired[planKey(p.Spec)]; ok && p.Status.Phase == resource.PlanFailed && want.InventoryVersion == p.Spec.InventoryVersion &&
			p.Spec.Goal != resource.PlanGoalRemoveBundledIngress && p.Spec.Goal != resource.PlanGoalReplicatedStorage {
			delete(desired, planKey(p.Spec))
		}
	}
	for _, p := range plans {
		if p.Status.Phase != resource.PlanProposed && p.Status.Phase != resource.PlanApproved {
			continue
		}
		key := planKey(p.Spec)
		if want, ok := desired[key]; ok && reflect.DeepEqual(want, p.Spec) {
			if _, dup := have[key]; !dup {
				have[key] = p
				continue
			}
		}
		if err := r.supersede(ctx, p); err != nil {
			errs = append(errs, err)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(desired)) {
		p, ok := have[key]
		if !ok {
			created, err := r.create(ctx, desired[key], pi)
			if err != nil {
				errs = append(errs, err)
				continue
			}
			p = created
			have[key] = p
		}
		if p.Status.Phase == resource.PlanProposed {
			if err := r.askApply(ctx, p); err != nil {
				errs = append(errs, err)
			}
		}
	}
	for _, n := range all {
		if n.Status.Phase != resource.NodeRequested || n.Status.Recommendation == nil {
			continue
		}
		want := ""
		if key, ok := byNode[n.Metadata.ID]; ok {
			want = have[key].Metadata.ID
		}
		if n.Status.Recommendation.PlanID == want {
			continue
		}
		rec := *n.Status.Recommendation
		rec.PlanID = want
		n.Status.Recommendation = &rec
		if _, err := r.c.Nodes.Update(ctx, n); err != nil && !errors.Is(err, store.ErrConflict) {
			errs = append(errs, err)
		} else if err != nil {
			errs = append(errs, RequeueAfter{}) // a heartbeat's write won: next pass
		}
	}
	return firstErr(errs...)
}

// changing reports whether the cluster is mid-change: a plan running, or
// a Node joining, being removed, or asked to be. An even count then is
// passing (an HA plan's step 5, a removal's member gone before its Node).
// A Failed Node the cluster knows counts too: it may be a member or not,
// so the count isn't known until a person settles it (removes it).
func changing(all []resource.Node, plans []resource.TopologyPlan) bool {
	for _, p := range plans {
		if p.Status.Phase == resource.PlanRunning {
			return true
		}
	}
	for _, n := range all {
		if n.Status.Phase == resource.NodeJoining || n.Status.Phase == resource.NodeRemoving ||
			(n.Spec.Remove && n.Status.Phase != resource.NodeRemoved) ||
			(n.Status.Phase == resource.NodeFailed && n.Status.ClusterName != "") {
			return true
		}
	}
	return false
}

func (r *TopologyReconciler) supersede(ctx context.Context, p resource.TopologyPlan) error {
	if err := resource.PlanTransition(p.Status.Phase, resource.PlanSuperseded); err != nil {
		return err
	}
	// Its pending apply approval goes first: if the plan's write is lost,
	// the next pass supersedes it again, and nothing is left to decide.
	if err := overtake(ctx, r.c.Approvals, r.c.ApprovalsFor, p.Metadata.ID, resource.ApprovalVerbApply,
		"the plan was superseded: the cluster changed since it was made", r.now().UTC()); err != nil {
		return err
	}
	p.Status.Phase = resource.PlanSuperseded
	if _, err := r.c.Plans.Update(ctx, p); err != nil {
		return fmt.Errorf("superseding plan %s: %w", p.Metadata.ID, err)
	}
	r.logf("serendipd: topology plan %s (%s) is superseded: the cluster changed since it was made", p.Metadata.Name, p.Metadata.ID)
	return nil
}

func (r *TopologyReconciler) create(ctx context.Context, spec resource.TopologyPlanSpec, pi planInventory) (resource.TopologyPlan, error) {
	name := string(spec.Goal)
	for _, s := range spec.Steps {
		if s.Action == resource.PlanJoinControlPlane || s.Action == resource.PlanDemote {
			for nm, n := range pi.byName {
				if n.Metadata.ID == s.NodeID {
					name = fmt.Sprintf("%s for %s", spec.Goal, nm)
					if s.Action == resource.PlanDemote {
						name = fmt.Sprintf("%s: demote %s", spec.Goal, nm)
					}
				}
			}
		}
	}
	p := resource.TopologyPlan{Metadata: resource.Metadata{Name: name}, Spec: spec, Status: resource.TopologyPlanStatus{Phase: resource.PlanProposed}}
	if err := resource.ValidateTopologyPlan(p.Metadata, p.Spec); err != nil {
		return p, err
	}
	created, err := r.c.Plans.Create(ctx, p)
	if err != nil {
		return p, fmt.Errorf("proposing a plan: %w", err)
	}
	r.logf("serendipd: topology plan %s (%s) proposed: %d steps, waiting for a person to apply it", created.Metadata.Name, created.Metadata.ID, len(spec.Steps))
	return created, nil
}

// askApply files a plan's apply approval, once. Like a join's, it's filed
// by the reconciler (approvals.md, "Filed by the server") and waits for a
// person; it names the plan's version, so a plan that changed can't run.
func (r *TopologyReconciler) askApply(ctx context.Context, p resource.TopologyPlan) error {
	if r.c.Approvals == nil || r.c.ApprovalsFor == nil {
		return nil
	}
	existing, err := r.c.ApprovalsFor(ctx, p.Metadata.ID)
	if err != nil {
		return err
	}
	for _, a := range existing {
		// One that expired or failed is asked again; a rejected one
		// isn't: the person said no, and the plan stays Proposed until
		// the cluster changes.
		if a.Spec.Action.Verb == resource.ApprovalVerbApply && a.Status.Phase != resource.ApprovalExpired && a.Status.Phase != resource.ApprovalFailed {
			return nil
		}
	}
	now := r.now().UTC()
	var what []string
	for _, s := range p.Spec.Steps {
		what = append(what, fmt.Sprintf("%d. %s", s.N, s.Action))
	}
	reason := fmt.Sprintf("the topology planner proposes %s: %s", p.Metadata.Name, strings.Join(what, ", "))
	if len(reason) > resource.MaxApprovalReasonLen {
		reason = reason[:resource.MaxApprovalReasonLen-3] + "..."
	}
	a := resource.Approval{
		Metadata: resource.Metadata{ID: id.New(), Name: fmt.Sprintf("%s %s/%s", resource.ApprovalVerbApply, resource.KindTopologyPlan, p.Metadata.Name)},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbApply,
			Target: resource.Scope{Kind: resource.KindTopologyPlan, ID: p.Metadata.ID}}, Reason: reason},
		Status: resource.ApprovalStatus{
			Phase:           resource.ApprovalPending,
			RequestedBy:     resource.ApprovalActor{Actor: ActorName},
			RequestedAt:     now,
			ExpiresAt:       now.Add(resource.ApprovalTTL),
			RequestDecision: "needsApproval: filed by the topology planner; a plan always waits for a person (spec 031 decision 2)",
			TargetName:      p.Metadata.Name,
			TargetVersion:   p.Metadata.ResourceVersion,
			BlastRadius:     []resource.ApprovalRef{{Kind: resource.KindTopologyPlan, ID: p.Metadata.ID, Name: p.Metadata.Name}},
			Preview:         &resource.ApprovalPreview{Steps: len(p.Spec.Steps), Consequence: r.planConsequence(ctx, p.Spec)},
		},
	}
	a.Status.Conditions = setCondition(nil, resource.ApprovalConditionDecided, resource.ConditionFalse, "AwaitingDecision",
		"waiting for a person allowed to apply it to approve or reject", now)
	if err := resource.ValidateApprovalSpec(a.Spec); err != nil {
		return err
	}
	if _, err := r.c.Approvals.Create(ctx, a); err != nil {
		return fmt.Errorf("asking to apply plan %s: %w", p.Metadata.ID, err)
	}
	return nil
}

// planConsequence is what an apply's preview says beyond the steps. For
// the bundled ingress controller's removal it names each machine whose
// cluster service restarts, in order, and counts the gateway definitions
// kept (criterion 4), as read when the approval is filed; a Node or a
// count that can't be read is left unnamed or uncounted, not guessed.
func (r *TopologyReconciler) planConsequence(ctx context.Context, spec resource.TopologyPlanSpec) string {
	if spec.Goal == resource.PlanGoalReplicatedStorage {
		return replicatedStorageConsequence
	}
	if spec.Goal != resource.PlanGoalRemoveBundledIngress {
		return ""
	}
	var servers []string
	for _, s := range spec.Steps {
		if s.Action != resource.PlanDisableBundledIngress {
			continue
		}
		name := "node " + s.NodeID
		if n, err := r.c.Nodes.Get(ctx, s.NodeID); err == nil {
			name = n.Metadata.Name
			if n.Status.Primary {
				name += " (the primary)"
			}
		}
		servers = append(servers, name)
	}
	kept := "The gateway definitions"
	if r.c.Cluster != nil {
		if b, err := r.c.Cluster.BundledIngress(ctx); err == nil && b.Definitions > 0 {
			kept = fmt.Sprintf("The %d gateway definitions", b.Definitions)
		}
	}
	restarts := "each control-plane member's cluster service restarts in turn, the primary's last"
	if len(servers) > 0 {
		restarts = "the cluster service restarts on " + strings.Join(servers, ", then ")
	}
	return restarts + ", one at a time, each Ready before the next " +
		"(on a cluster with one server, its API is down for about a minute; workloads keep running). " +
		"The bundled ingress controller is uninstalled with its own resource definitions and anything made from them. " +
		kept + " and every gateway and route are kept, checked by the plan, but it takes no copy of them: " +
		"keep your own copy of any route made by hand (operations.md, \"The bundled ingress controller\")"
}

// overtakeJoins settles the pending join approvals of the machines a
// plan joins to the control plane.
func (r *TopologyReconciler) overtakeJoins(ctx context.Context, p resource.TopologyPlan) error {
	for _, s := range p.Spec.Steps {
		if s.Action != resource.PlanJoinControlPlane || s.NodeID == "" {
			continue
		}
		if err := overtake(ctx, r.c.Approvals, r.c.ApprovalsFor, s.NodeID, resource.ApprovalVerbJoin,
			fmt.Sprintf("plan %s joins it as a control-plane member", p.Metadata.Name), r.now().UTC()); err != nil {
			return err
		}
	}
	return nil
}

// start moves an Approved plan to Running, unless the cluster changed
// since it was made: then it's Superseded, and nothing runs. A plan whose
// steps don't take a snapshot first (the datastore is already replicated)
// takes its baseline now, for the final check.
func (r *TopologyReconciler) start(ctx context.Context, p resource.TopologyPlan) error {
	all, err := r.c.Nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	if inventoryOf(all).inv.Version != p.Spec.InventoryVersion {
		return ignoreConflict(r.supersede(ctx, p))
	}
	if r.c.Cluster == nil {
		return RequeueAfter{}
	}
	plans, err := r.c.Plans.List(ctx, store.ListOptions{})
	if err != nil {
		return err
	}
	for _, o := range plans {
		if o.Status.Phase == resource.PlanRunning && o.Metadata.ID != p.Metadata.ID {
			// One plan at a time (spec 037 decision 3): this one waits,
			// and is superseded if the other changes the inventory.
			return RequeueAfter{Delay: joinRecheck}
		}
	}
	// Preparing machines touches nothing in the cluster: no check uses one.
	if p.Spec.Goal != resource.PlanGoalReplicatedStorage &&
		!slices.ContainsFunc(p.Spec.Steps, func(s resource.PlanStep) bool { return s.Action == resource.PlanSnapshotObjects }) {
		snap, err := r.c.Cluster.ManagedObjects(ctx)
		if err != nil {
			return clusterErr(err)
		}
		p.Status.Baseline = clusterObjects(snap)
	}
	// The machines it joins are the plan's from now on: their join
	// approvals (as a worker, offered beside the plan) are settled before
	// it runs, not at their step (T028 live: one approved during step 3
	// joined the machine as a worker under the running plan).
	if err := r.overtakeJoins(ctx, p); err != nil {
		return err
	}
	if err := resource.PlanTransition(p.Status.Phase, resource.PlanRunning); err != nil {
		return err
	}
	now := r.now().UTC()
	p.Status.Phase, p.Status.Current = resource.PlanRunning, 1
	p.Status.Conditions = setCondition(p.Status.Conditions, PlanConditionApplied, resource.ConditionUnknown, ReasonPlanRunning,
		"running, one step at a time", now)
	p.Status.Steps = []resource.StepResult{{N: 1, Phase: resource.StepRunning, StartedAt: now}}
	if _, err := r.c.Plans.Update(ctx, p); err != nil {
		return ignoreConflict(err)
	}
	r.logf("serendipd: topology plan %s (%s) runs: step 1 of %d", p.Metadata.Name, p.Metadata.ID, len(p.Spec.Steps))
	return RequeueAfter{}
}

func ignoreConflict(err error) error {
	if errors.Is(err, store.ErrConflict) {
		return RequeueAfter{}
	}
	return err
}

// stepOutcome is one pass over the current step: still going (with what
// it waits for), done (with what its check found), or failed (with why).
type stepOutcome struct {
	done     bool
	failed   bool
	progress string
}

func going(format string, args ...any) stepOutcome {
	return stepOutcome{progress: fmt.Sprintf(format, args...)}
}

func stepDone(format string, args ...any) stepOutcome {
	return stepOutcome{done: true, progress: fmt.Sprintf(format, args...)}
}

func stepFailed(format string, args ...any) stepOutcome {
	return stepOutcome{failed: true, progress: fmt.Sprintf(format, args...)}
}

// run takes one pass over a Running plan's current step, and records
// what it found: the next step once it's done, the plan's end after the
// last, or the stop.
func (r *TopologyReconciler) run(ctx context.Context, p resource.TopologyPlan) error {
	i := p.Status.Current
	if i < 1 || i > len(p.Spec.Steps) || len(p.Status.Steps) < i {
		return fmt.Errorf("plan %s is Running at step %d of %d", p.Metadata.ID, i, len(p.Spec.Steps))
	}
	step, res := p.Spec.Steps[i-1], &p.Status.Steps[i-1]
	out, err := r.step(ctx, &p, step, *res)
	if _, requeue := errors.AsType[RequeueAfter](err); err != nil && !requeue {
		// A step whose reads or writes keep failing stops the plan once
		// they have failed for PlanStepTimeout, like a check that never
		// passes.
		first, ok := r.erring[p.Metadata.ID]
		if !ok {
			first = r.now()
			r.erring[p.Metadata.ID] = first
		}
		if r.now().Sub(first) <= PlanStepTimeout {
			return err
		}
		out = stepFailed("reads or writes kept failing for %s: %v", PlanStepTimeout, err)
	} else if err != nil {
		return err
	}
	delete(r.erring, p.Metadata.ID)
	now := r.now().UTC()
	before := p.Status.Steps[i-1]
	res.Message = out.progress
	switch {
	case out.failed:
		if err := r.release(ctx, p, step, out.progress); err != nil {
			return err
		}
		res.Phase, res.FinishedAt = resource.StepFailed, now
		p.Status.Phase = resource.PlanFailed
		p.Status.ClusterState = clusterState(step, p)
		p.Status.Conditions = setCondition(p.Status.Conditions, PlanConditionApplied, resource.ConditionFalse, ReasonPlanStopped,
			fmt.Sprintf("stopped at step %d (%s): %s", i, step.Action, out.progress), now)
		r.logf("serendipd: topology plan %s (%s) stopped at step %d (%s): %s", p.Metadata.Name, p.Metadata.ID, i, step.Action, out.progress)
	case out.done:
		res.Phase, res.FinishedAt = resource.StepSucceeded, now
		if i == len(p.Spec.Steps) {
			p.Status.Phase = resource.PlanSucceeded
			p.Status.Conditions = setCondition(p.Status.Conditions, PlanConditionApplied, resource.ConditionTrue, ReasonPlanSucceeded,
				fmt.Sprintf("all %d steps ran and were checked", len(p.Spec.Steps)), now)
			r.logf("serendipd: topology plan %s (%s) succeeded", p.Metadata.Name, p.Metadata.ID)
		} else {
			p.Status.Current = i + 1
			p.Status.Steps = append(p.Status.Steps, resource.StepResult{N: i + 1, Phase: resource.StepRunning, StartedAt: now})
		}
	default:
		if res.Message == before.Message {
			return RequeueAfter{Delay: joinRecheck} // nothing new to record
		}
	}
	if _, err := r.c.Plans.Update(ctx, p); err != nil {
		return ignoreConflict(err)
	}
	if out.failed || p.Status.Phase == resource.PlanSucceeded {
		return nil
	}
	if out.done {
		return RequeueAfter{}
	}
	return RequeueAfter{Delay: joinRecheck}
}

// The plan's condition, and its reasons.
const (
	PlanConditionApplied = "Applied"
	ReasonPlanRunning    = "Running"
	ReasonPlanSucceeded  = "Succeeded"
	ReasonPlanStopped    = "StepFailed"
)

// release hands a failed step's Node back from the plan: a machine the
// plan took to Joining (to join, or to be promoted) is left Failed, with
// why, for a person to check and remove (nothing is undone). A Node the
// plan never took is left as it is.
func (r *TopologyReconciler) release(ctx context.Context, p resource.TopologyPlan, s resource.PlanStep, why string) error {
	if s.NodeID == "" {
		return nil
	}
	now := r.now().UTC()
	err := r.changeNode(ctx, s.NodeID, func(n *resource.Node) bool {
		if n.Status.PlanID != p.Metadata.ID {
			return false
		}
		n.Status.PlanID = ""
		if n.Status.Phase == resource.NodeJoining {
			n.Status.Phase = resource.NodeFailed
			n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionJoined, resource.ConditionFalse, ReasonJoinFailed,
				fmt.Sprintf("plan %s stopped at step %d: %s", p.Metadata.Name, s.N, why), now)
		}
		return true
	})
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// step runs one pass of a step.
func (r *TopologyReconciler) step(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep, res resource.StepResult) (stepOutcome, error) {
	if r.c.Cluster == nil {
		return going("waiting for the cluster's Compute provider"), nil
	}
	switch s.Action {
	case resource.PlanSnapshotObjects:
		snap, err := r.c.Cluster.ManagedObjects(ctx)
		if err != nil {
			return stepOutcome{}, clusterErr(err)
		}
		p.Status.Baseline = clusterObjects(snap)
		return stepDone("%d objects counted (%s)", len(snap.Objects), countsText(snap.Counts())), nil
	case resource.PlanBackupDatastore:
		return r.backup(ctx, p, s)
	case resource.PlanConvertDatastore:
		return r.convert(ctx, p, s)
	case resource.PlanCompareObjects:
		when := "after the conversion"
		if p.Spec.Goal == resource.PlanGoalRemoveBundledIngress {
			when = "after the restarts"
		}
		return r.compare(ctx, p, when)
	case resource.PlanClaimDefinitions:
		changed, err := r.c.Cluster.ClaimGatewayDefinitions(ctx)
		if err != nil {
			return stepOutcome{}, clusterErr(err)
		}
		return stepDone("%d gateway definitions changed: each is marked to be kept, and only Serendip claims it", changed), nil
	case resource.PlanDisableBundledIngress:
		return r.disableBundled(ctx, p, s)
	case resource.PlanPrepareReplicatedStorage:
		return r.prepareReplicatedStorage(ctx, p, s)
	case resource.PlanRefreshWatchers:
		return r.refresh(ctx, p, s, res)
	case resource.PlanJoinControlPlane:
		return r.joinMember(ctx, p, s, res)
	case resource.PlanPromote:
		return r.promote(ctx, p, s, res)
	case resource.PlanDemote:
		return r.demote(ctx, p, s, res)
	case resource.PlanRemove:
		return r.removeStep(ctx, p, s, res)
	case resource.PlanFinalCheck:
		return r.finalCheck(ctx, p)
	}
	return stepFailed("this server can't run a %s step yet", s.Action), nil
}

// clusterState is what a person reads after a failed step: where the
// cluster is, and what to do.
func clusterState(s resource.PlanStep, p resource.TopologyPlan) string {
	restore := "the primary's datastore backup is at " + cmp.Or(p.Status.Backup, "(not taken)") +
		"; to go back, follow operations.md, \"Restore after a failed datastore conversion\""
	switch s.Action {
	case resource.PlanSnapshotObjects:
		return "nothing changed: the plan stopped before touching the cluster"
	case resource.PlanBackupDatastore:
		return "the datastore is unchanged; the cluster's service on the primary may be stopped mid-copy: check that the primary is Ready"
	case resource.PlanConvertDatastore:
		return "the conversion may be half done; " + restore
	case resource.PlanCompareObjects:
		if p.Spec.Goal == resource.PlanGoalRemoveBundledIngress {
			return "objects are missing after the restarts: Serendip's own gateway and routes come back from their reconcilers, " +
				"and the gateway definitions from the gateway provider; anything else must be made again by hand " +
				"(operations.md, \"The bundled ingress controller\")"
		}
		return "the datastore was converted but objects are missing; " + restore
	case resource.PlanClaimDefinitions:
		return "only the gateway definitions' ownership marks may have changed, some of them; nothing else. Apply a new plan"
	case resource.PlanDisableBundledIngress:
		return "the machines in the steps before have the bundled ingress controller turned off; this one may have it off, its cluster service " +
			"restarting: check that it's Ready, then apply a new plan, which turns it off where it's still on " +
			"(operations.md, \"The bundled ingress controller\")"
	case resource.PlanPrepareReplicatedStorage:
		return "the machines in the steps before are prepared; this one may be in part, which harms nothing. " +
			"Fix what the step says, then apply a new plan, which skips the prepared ones"
	case resource.PlanRefreshWatchers:
		return "the datastore is converted and every object kept; what the step names as waiting may still watch from before the conversion " +
			"and miss changes: restart it by hand, and each other machine's cluster service (operations.md, \"After a datastore conversion\"), " +
			"then apply a new plan"
	case resource.PlanJoinControlPlane:
		return "the new machine may be a member already: check the cluster's members; while there are two the cluster stops if either is lost. " +
			"Remove the new Node to go back to one member, or check the machine and apply a new plan"
	case resource.PlanPromote:
		return "if the drain didn't finish, the worker is still in the cluster, cordoned: make it schedulable again to go back. " +
			"Past the drain, the machine may be out of the cluster, or a member already: check the cluster's members; " +
			"with two members the cluster stops if either is lost, so remove one, or finish the promotion by hand (operations.md)"
	case resource.PlanDemote:
		return "if the drain didn't finish, the member is still in the cluster, cordoned: make it schedulable again to go back. " +
			"Past the drain, the machine may be out of the cluster, or rejoining as a worker: check the cluster's members, " +
			"then remove the Node, or finish the demotion by hand (operations.md)"
	case resource.PlanRemove:
		return "the Node's Removed condition says how far its removal got"
	case resource.PlanFinalCheck:
		return "every step ran; the final check found the cluster not as planned: see the step's message"
	}
	return "see the step's message"
}

func clusterObjects(s Snapshot) []resource.ClusterObject {
	out := make([]resource.ClusterObject, 0, len(s.Objects))
	for _, o := range s.Objects {
		out = append(out, resource.ClusterObject{Kind: o.Kind, Namespace: o.Namespace, Name: o.Name, UID: o.UID})
	}
	return out
}

func snapshotOf(objs []resource.ClusterObject) Snapshot {
	out := Snapshot{Objects: make([]ObjectRef, 0, len(objs))}
	for _, o := range objs {
		out.Objects = append(out.Objects, ObjectRef{Kind: o.Kind, Namespace: o.Namespace, Name: o.Name, UID: o.UID})
	}
	return out
}

func countsText(c map[string]int) string {
	var parts []string
	for _, k := range slices.Sorted(maps.Keys(c)) {
		parts = append(parts, fmt.Sprintf("%d %s", c[k], k))
	}
	return strings.Join(parts, ", ")
}

// stepNode reads the Node a step names.
func (r *TopologyReconciler) stepNode(ctx context.Context, s resource.PlanStep) (resource.Node, bool, error) {
	n, err := r.c.Nodes.Get(ctx, s.NodeID)
	if errors.Is(err, store.ErrNotFound) {
		return n, false, nil
	}
	return n, err == nil, err
}

// planOps are an owner's operations for one step of p, oldest first.
func (r *TopologyReconciler) planOps(ctx context.Context, ownerID string, p resource.TopologyPlan, n int) ([]resource.NodeOperation, error) {
	all, err := r.c.OpsFor(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(all, func(op resource.NodeOperation) bool {
		return op.Spec.PlanID != p.Metadata.ID || op.Spec.PlanStep != n
	}), nil
}

func (r *TopologyReconciler) createOp(ctx context.Context, owner resource.Node, t resource.NodeOperationType, params map[string]string,
	p resource.TopologyPlan, n int) error {
	op := resource.NodeOperation{
		Metadata: resource.Metadata{Name: fmt.Sprintf("%s %s", t, owner.Metadata.Name),
			OwnerRefs: []resource.OwnerRef{{Kind: resource.KindNode, ID: owner.Metadata.ID}}},
		Spec:   resource.NodeOperationSpec{Type: t, Params: params, PlanID: p.Metadata.ID, PlanStep: n},
		Status: resource.NodeOperationStatus{Phase: resource.OpPending},
	}
	if err := resource.ValidateNodeOperation(op.Metadata, op.Spec); err != nil {
		return err
	}
	if _, err := r.c.Operations.Create(ctx, op); err != nil {
		return fmt.Errorf("creating %s's %s operation: %w", owner.Metadata.Name, t, err)
	}
	return nil
}

// oneOp runs a single operation of type t on owner for step n: created
// once, then waited on. ok is true once it succeeded, with the record.
func (r *TopologyReconciler) oneOp(ctx context.Context, p resource.TopologyPlan, n int, owner resource.Node, t resource.NodeOperationType,
	params map[string]string) (resource.NodeOperation, stepOutcome, bool, error) {
	ops, err := r.planOps(ctx, owner.Metadata.ID, p, n)
	if err != nil {
		return resource.NodeOperation{}, stepOutcome{}, false, err
	}
	op, ok := lastOf(ops, t)
	if !ok {
		if err := r.createOp(ctx, owner, t, params, p, n); err != nil {
			return op, stepOutcome{}, false, err
		}
		return op, going("%s asked of %s", t, owner.Metadata.Name), false, nil
	}
	switch op.Status.Phase {
	case resource.OpFailed:
		return op, stepFailed("%s on %s failed: %s", t, owner.Metadata.Name, op.Status.Error), false, nil
	case resource.OpSucceeded:
		return op, stepOutcome{}, true, nil
	case resource.OpPending:
		return op, r.untaken(op, owner), false, nil
	}
	return op, going("%s on %s: %s", t, owner.Metadata.Name, lastProgress(op, strings.ToLower(string(op.Status.Phase)))), false, nil
}

// untaken bounds how long an operation may wait for its agent to take it
// (a Claimed one is the Node reconciler's to time out).
func (r *TopologyReconciler) untaken(op resource.NodeOperation, owner resource.Node) stepOutcome {
	out := r.waitFor(op.Metadata.CreatedAt, "%s's agent hasn't taken its %s operation", owner.Metadata.Name, op.Spec.Type)
	if !out.failed {
		out.progress = fmt.Sprintf("%s asked of %s", op.Spec.Type, owner.Metadata.Name)
	}
	return out
}

func lastProgress(op resource.NodeOperation, fallback string) string {
	if n := len(op.Status.Progress); n > 0 {
		return op.Status.Progress[n-1].Message
	}
	return fallback
}

// waitFor fails a check that hasn't passed PlanStepTimeout after since.
func (r *TopologyReconciler) waitFor(since time.Time, format string, args ...any) stepOutcome {
	if since.IsZero() || since.Before(r.started) {
		since = r.started
	}
	msg := fmt.Sprintf(format, args...)
	if r.now().Sub(since) > PlanStepTimeout {
		return stepFailed("%s, %s later", msg, PlanStepTimeout)
	}
	return going("checking: %s", msg)
}

// joinWait is a join check's wait: PlanStepTimeout after a join that
// succeeded; after one that failed, JoinFailedGrace, then the step fails
// with the agent's error and what the cluster last showed.
func (r *TopologyReconciler) joinWait(join resource.NodeOperation, n resource.Node, format string, args ...any) stepOutcome {
	if join.Status.Phase != resource.OpFailed {
		return r.waitFor(join.Status.FinishedAt, format, args...)
	}
	since := join.Status.FinishedAt
	if since.IsZero() || since.Before(r.started) {
		since = r.started
	}
	msg := fmt.Sprintf(format, args...)
	if r.now().Sub(since) > JoinFailedGrace {
		return stepFailed("%s on %s failed: %s; after %s the cluster still shows: %s", join.Spec.Type, n.Metadata.Name, join.Status.Error, JoinFailedGrace, msg)
	}
	return going("checking: %s on %s failed (%s); looking for it in the cluster: %s", join.Spec.Type, n.Metadata.Name, join.Status.Error, msg)
}

// joinFailedNote is what a failed join adds to a check that fails at once:
// the agent's error, which may be the cause.
func joinFailedNote(join resource.NodeOperation) string {
	if join.Status.Phase != resource.OpFailed {
		return ""
	}
	return fmt.Sprintf(" (%s failed: %s)", join.Spec.Type, join.Status.Error)
}

func (r *TopologyReconciler) primary(ctx context.Context) (resource.Node, []resource.Node, error) {
	all, err := r.c.Nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return resource.Node{}, nil, err
	}
	p, ok := joinedPrimary(all)
	if !ok {
		return p, all, errNoPrimary
	}
	return p, all, nil
}

var errNoPrimary = errors.New("no joined primary")

func (r *TopologyReconciler) backup(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep) (stepOutcome, error) {
	n, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the primary's Node is gone"), err
	}
	op, out, ok, err := r.oneOp(ctx, *p, s.N, n, resource.OpBackupDatastore, nil)
	if err != nil || !ok {
		return out, err
	}
	path := op.Status.Result["backup"]
	if path == "" {
		return stepFailed("the backup reported no path"), nil
	}
	p.Status.Backup = path
	return stepDone("the agent reports the backup written at %s on %s (%s bytes), its files present and their sizes matching", path, n.Metadata.Name,
		cmp.Or(op.Status.Result["bytes"], "?")), nil
}

func (r *TopologyReconciler) convert(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep) (stepOutcome, error) {
	if p.Status.Backup == "" {
		return stepFailed("no backup was recorded; the conversion doesn't run without one"), nil
	}
	n, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the primary's Node is gone"), err
	}
	op, out, ok, err := r.oneOp(ctx, *p, s.N, n, resource.OpConvertDatastore, map[string]string{"backup": p.Status.Backup})
	if err != nil || !ok {
		return out, err
	}
	machines, err := r.c.Cluster.Nodes(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	m, found := findMachine(n, machines)
	members := countMembers(machines)
	switch {
	case !found:
		return r.waitFor(op.Status.FinishedAt, "the cluster doesn't list %s", n.Metadata.Name), nil
	case !m.Ready || !m.DatastoreMember || members != 1:
		return r.waitFor(op.Status.FinishedAt, "%s Ready %t, a datastore member %t, %d members (want Ready, a member, 1)",
			m.Name, m.Ready, m.DatastoreMember, members), nil
	}
	if err := r.changeNode(ctx, n.Metadata.ID, func(n *resource.Node) bool {
		if n.Status.Datastore == resource.DatastoreReplicated {
			return false
		}
		n.Status.Datastore = resource.DatastoreReplicated
		return true
	}); err != nil {
		return stepOutcome{}, err
	}
	return stepDone("the datastore is replicated with one member, and %s is Ready", m.Name), nil
}

// RefreshTimeout bounds the refresh step: every workload's rollout, the
// cluster's system first, takes longer than one check's PlanStepTimeout.
const RefreshTimeout = 30 * time.Minute

// refresh restarts what ran through the conversion (Amendment 2, T026
// F11): each other joined machine's cluster service first, through its
// agent, so new pods can start there; then every workload whose pods
// predate the conversion, through the Compute provider; then a Service
// made now must resolve.
func (r *TopologyReconciler) refresh(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep, res resource.StepResult) (stepOutcome, error) {
	since, ok := conversionStart(*p)
	if !ok {
		return stepFailed("no conversion ran in this plan, so nothing needs refreshing"), nil
	}
	primary, all, err := r.primary(ctx)
	if errors.Is(err, errNoPrimary) {
		return stepFailed("no joined primary"), nil
	}
	if err != nil {
		return stepOutcome{}, err
	}
	machines := 0
	for _, n := range all {
		if n.Metadata.ID == primary.Metadata.ID || n.Status.Phase != resource.NodeJoined {
			continue
		}
		if _, out, ok, err := r.oneOp(ctx, *p, s.N, n, resource.OpRestartCluster, nil); err != nil || !ok {
			return out, err
		}
		machines++
	}
	rctx, cancel := reserveWrite(ctx)
	defer cancel()
	rf, err := r.c.Cluster.RefreshWatchers(rctx, since)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	start := res.StartedAt
	if start.IsZero() || start.Before(r.started) {
		start = r.started
	}
	wait := func(format string, args ...any) stepOutcome {
		msg := fmt.Sprintf(format, args...)
		if r.now().Sub(start) > RefreshTimeout {
			return stepFailed("%s, %s later", msg, RefreshTimeout)
		}
		return going("%s", msg)
	}
	if len(rf.Waiting) > 0 {
		return wait("restarting what ran through the conversion: %d restarted, waiting for %s", len(rf.Restarted), nameList(rf.Waiting)), nil
	}
	if rf.DNS == DNSNotResolved {
		return wait("every workload is back, but %s", rf.DNSMessage), nil
	}
	// The plan's record is the audit trail of these restarts: it names them.
	msg := fmt.Sprintf("%d workloads restarted (%s), %d other machines' cluster service restarted; %s", len(rf.Restarted),
		nameList(rf.Restarted), machines, cmp.Or(rf.DNSMessage, "the DNS check wasn't made"))
	if len(rf.Unmanaged) > 0 {
		msg += fmt.Sprintf("; not restarted, as nothing would start them again (restart them by hand): %s", nameList(rf.Unmanaged))
	}
	if len(rf.Unavailable) > 0 {
		msg += fmt.Sprintf("; restarted but not waited for, as none of their replicas was available before (check them): %s", nameList(rf.Unavailable))
	}
	return stepDone("%s", msg), nil
}

// conversionStart is when the plan's conversion step started: pods
// older than that ran through it.
func conversionStart(p resource.TopologyPlan) (time.Time, bool) {
	for _, st := range p.Spec.Steps {
		if st.Action != resource.PlanConvertDatastore {
			continue
		}
		for _, res := range p.Status.Steps {
			if res.N == st.N && !res.StartedAt.IsZero() {
				return res.StartedAt, true
			}
		}
	}
	return time.Time{}, false
}

func nameList(names []string) string {
	const show = 10
	if len(names) > show {
		return strings.Join(names[:show], ", ") + fmt.Sprintf(" and %d more", len(names)-show)
	}
	return strings.Join(names, ", ")
}

func countMembers(machines []ClusterNode) int {
	c := 0
	for _, m := range machines {
		if m.DatastoreMember {
			c++
		}
	}
	return c
}

// compare checks every baseline object is still there, with its ID.
func (r *TopologyReconciler) compare(ctx context.Context, p *resource.TopologyPlan, when string) (stepOutcome, error) {
	after, err := r.c.Cluster.ManagedObjects(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	missing := snapshotOf(p.Status.Baseline).Missing(after)
	if len(missing) > 0 {
		return stepFailed("%d of %d objects are missing %s: %s", len(missing), len(p.Status.Baseline), when, objectList(missing)), nil
	}
	return stepDone("all %d objects counted before are present, with the same IDs", len(p.Status.Baseline)), nil
}

func objectList(objs []ObjectRef) string {
	const show = 10
	var parts []string
	for i, o := range objs {
		if i == show {
			parts = append(parts, fmt.Sprintf("and %d more", len(objs)-show))
			break
		}
		parts = append(parts, fmt.Sprintf("%s %s/%s", o.Kind, o.Namespace, o.Name))
	}
	return strings.Join(parts, ", ")
}

// changeNode re-reads and changes a Node until its write lands; change
// returns false when there's nothing to write.
func (r *TopologyReconciler) changeNode(ctx context.Context, id string, change func(*resource.Node) bool) error {
	for try := 1; ; try++ {
		n, err := r.c.Nodes.Get(ctx, id)
		if err != nil {
			return err
		}
		if !change(&n) {
			return nil
		}
		_, err = r.c.Nodes.Update(ctx, n)
		if !errors.Is(err, store.ErrConflict) || try == maxNodeWriteTries {
			return err
		}
	}
}

// joinMember joins a machine to the control plane (plan decision 9, path
// 3): the server token read on the primary, then the member's join with
// the cluster's settings. A machine waiting to join is taken to Joining
// by the plan first. Verified from the cluster's side (Amendment 1): the
// machine Ready as a member, the member count up, and the primary's
// agent seeing the peers.
func (r *TopologyReconciler) joinMember(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep, res resource.StepResult) (stepOutcome, error) {
	n, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the Node to join is gone"), err
	}
	if n.Status.PlanID == "" && n.Status.Phase == resource.NodeJoined && n.Spec.Role == resource.NodeRoleControlPlane {
		// This step joined it on an earlier pass whose plan write was
		// lost (a conflict, a restart).
		mine, err := r.planOps(ctx, n.Metadata.ID, *p, s.N)
		if err != nil {
			return stepOutcome{}, err
		}
		if j, ok := lastOf(mine, resource.OpJoinServer); ok && j.Status.Phase == resource.OpSucceeded {
			return stepDone("%s is a control-plane member", n.Metadata.Name), nil
		}
	}
	if n.Status.PlanID != p.Metadata.ID {
		if s.Action != resource.PlanJoinControlPlane || n.Status.Phase != resource.NodeRequested ||
			n.Status.Recommendation == nil || n.Status.Recommendation.Address == "" {
			return stepFailed("%s is %s, not waiting to join", n.Metadata.Name, phaseText(n.Status.Phase)), nil
		}
		now := r.now().UTC()
		// Its join approval (as a worker, the choice offered beside the
		// plan) is settled first, so it can't be approved once the plan
		// has the machine (T026 live: it stayed pending after the join).
		if err := overtake(ctx, r.c.Approvals, r.c.ApprovalsFor, n.Metadata.ID, resource.ApprovalVerbJoin,
			fmt.Sprintf("plan %s joins it as a control-plane member", p.Metadata.Name), now); err != nil {
			return stepOutcome{}, err
		}
		err := r.changeNode(ctx, n.Metadata.ID, func(n *resource.Node) bool {
			n.Spec.Role, n.Spec.Address = resource.NodeRoleControlPlane, n.Status.Recommendation.Address
			n.Status.Phase, n.Status.PlanID = resource.NodeJoining, p.Metadata.ID
			joinProgress(n, fmt.Sprintf("joining the control plane: step %d of plan %s", s.N, p.Metadata.Name), now)
			return true
		})
		if err != nil {
			return stepOutcome{}, err
		}
		return going("%s is joining the control plane", n.Metadata.Name), nil
	}
	primary, all, err := r.primary(ctx)
	if errors.Is(err, errNoPrimary) {
		return stepFailed("no joined primary to join through"), nil
	}
	if err != nil {
		return stepOutcome{}, err
	}
	if r.c.ClusterAPIPort == "" || primary.Spec.Address == "" || primary.Status.ClusterVersion == "" {
		return r.waitFor(res.StartedAt, "the cluster API's port, the primary's address and its cluster version must be known"), nil
	}

	join, out, joined, err := r.tokenThenJoin(ctx, p, s, n, primary, resource.OpReadServerToken, resource.OpJoinServer,
		func() (map[string]string, error) { return clusterSettings(ctx, r.c.OpsFor, primary.Metadata.ID) })
	if !joined {
		return out, err
	}
	return r.verifyMember(ctx, p, n, primary, all, join)
}

// tokenThenJoin runs a join through a plan step: tokenType on the primary
// (the token waits in serendipd's memory), then joinType on n, which
// claims it. joined is true once the join operation ended, succeeded or
// failed; the caller checks it from the cluster's side, a failed one only
// for JoinFailedGrace (joinWait). extra adds parameters to the
// join beyond the version, the server and the address.
func (r *TopologyReconciler) tokenThenJoin(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep, n, primary resource.Node,
	tokenType, joinType resource.NodeOperationType, extra func() (map[string]string, error)) (resource.NodeOperation, stepOutcome, bool, error) {
	var none resource.NodeOperation
	tokens, err := r.planOps(ctx, primary.Metadata.ID, *p, s.N)
	if err != nil {
		return none, stepOutcome{}, false, err
	}
	tokens = slices.DeleteFunc(tokens, func(op resource.NodeOperation) bool {
		return op.Spec.Type != tokenType || op.Spec.Params["forNode"] != n.Metadata.ID
	})
	mine, err := r.planOps(ctx, n.Metadata.ID, *p, s.N)
	if err != nil {
		return none, stepOutcome{}, false, err
	}
	join, hasJoin := lastOf(mine, joinType)
	askToken := func(why string) (resource.NodeOperation, stepOutcome, bool, error) {
		if len(tokens) >= maxJoinTokenAsks {
			return join, stepFailed("%s, and %d %s operations were asked for already", why, len(tokens), tokenType), false, nil
		}
		if err := r.createOp(ctx, primary, tokenType, map[string]string{"forNode": n.Metadata.ID}, *p, s.N); err != nil {
			return join, stepOutcome{}, false, err
		}
		return join, going("the primary makes the join token for %s (%s)", n.Metadata.Name, tokenType), false, nil
	}
	if hasJoin {
		switch join.Status.Phase {
		case resource.OpFailed, resource.OpSucceeded:
			return join, stepOutcome{}, true, nil
		case resource.OpClaimed:
			return join, going("%s on %s: %s", joinType, n.Metadata.Name, lastProgress(join, "installing")), false, nil
		}
	}
	token, hasToken := lastOf(tokens, tokenType)
	switch {
	case !hasToken:
		return askToken("")
	case token.Status.Phase == resource.OpFailed:
		return askToken(fmt.Sprintf("%s failed (%s)", tokenType, token.Status.Error))
	case token.Status.Phase == resource.OpPending:
		return join, r.untaken(token, primary), false, nil
	case token.Status.Phase != resource.OpSucceeded:
		return join, going("the primary makes the join token for %s (%s)", n.Metadata.Name, tokenType), false, nil
	}
	if !hasJoin {
		params := map[string]string{"version": primary.Status.ClusterVersion,
			"server": "https://" + net.JoinHostPort(primary.Spec.Address, r.c.ClusterAPIPort), "address": n.Spec.Address}
		more, err := extra()
		if err != nil {
			return join, stepOutcome{}, false, err
		}
		maps.Copy(params, more)
		if err := r.createOp(ctx, n, joinType, params, *p, s.N); err != nil {
			return join, stepOutcome{}, false, err
		}
		return join, going("%s on %s asked", joinType, n.Metadata.Name), false, nil
	}
	if tokenLost(r.c.TokenHeld, n.Metadata.ID, joinType, token, r.now()) {
		return askToken("the join token was lost before the machine claimed it (serendipd restarted, or it expired)")
	}
	return join, r.untaken(join, n), false, nil
}

// verifyMember checks a member's join from the cluster's side and, once
// it holds, records the Node Joined as a control-plane member.
func (r *TopologyReconciler) verifyMember(ctx context.Context, p *resource.TopologyPlan, n, primary resource.Node, all []resource.Node,
	join resource.NodeOperation) (stepOutcome, error) {
	machines, err := r.c.Cluster.Nodes(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	look := n
	if look.Status.ClusterName == "" {
		look.Status.ClusterName = join.Status.Result["clusterName"]
	}
	m, found := findMachine(look, machines)
	if !found {
		look.Status.ClusterName = ""
		m, found = findMachine(look, machines)
	}
	want := 1 // this one
	for _, o := range all {
		if o.Metadata.ID != n.Metadata.ID && o.Spec.Role == resource.NodeRoleControlPlane &&
			(o.Status.Phase == resource.NodeJoined || o.Status.Phase == resource.NodeDraining) {
			want++
		}
	}
	members := countMembers(machines)
	peers := -1
	if primary.Status.Membership != nil {
		peers = primary.Status.Membership.ActivePeers
	}
	switch {
	case !found:
		return r.joinWait(join, n, "the cluster doesn't list %s on %s", n.Metadata.Name, n.Spec.Address), nil
	case !m.Ready || !m.ControlPlane || !m.DatastoreMember:
		return r.joinWait(join, n, "%s Ready %t, control plane %t, a datastore member %t", m.Name, m.Ready, m.ControlPlane, m.DatastoreMember), nil
	case members != want:
		return r.joinWait(join, n, "the cluster shows %s, want %d", topology.MemberCount(members), want), nil
	case peers < want-1:
		return r.joinWait(join, n, "the primary's agent reports %d active peers, want %d", max(peers, 0), want-1), nil
	}
	now := r.now().UTC()
	if err := r.changeNode(ctx, n.Metadata.ID, func(n *resource.Node) bool {
		n.Spec.Role, n.Spec.Schedulable = resource.NodeRoleControlPlane, nil
		n.Status.Phase, n.Status.PlanID = resource.NodeJoined, ""
		n.Status.Datastore = resource.DatastoreReplicated
		n.Status.ClusterName, n.Status.ClusterUID = m.Name, m.UID
		n.Status.Ready, n.Status.ClusterVersion = string(condStatus(m.Ready)), m.Version
		n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionJoined, resource.ConditionTrue, ReasonJoined,
			fmt.Sprintf("the cluster shows %s Ready as a control-plane member (plan %s)", m.Name, p.Metadata.Name), now)
		return true
	}); err != nil {
		return stepOutcome{}, err
	}
	return stepDone("%s is Ready as a control-plane member; the cluster shows %s", m.Name, topology.MemberCount(members)), nil
}

// promote makes a joined worker a control-plane member (plan decision 11,
// step 6): cordoned and drained, its cluster install removed (leave), its
// cluster record deleted, then joined as a member. There is no in-place
// change (T001).
func (r *TopologyReconciler) promote(ctx context.Context, p *resource.TopologyPlan, s resource.PlanStep, res resource.StepResult) (stepOutcome, error) {
	w, ok, err := r.stepNode(ctx, s)
	if err != nil || !ok {
		return stepFailed("the Node to promote is gone"), err
	}
	mine, err := r.planOps(ctx, w.Metadata.ID, *p, s.N)
	if err != nil {
		return stepOutcome{}, err
	}
	leave, hasLeave := lastOf(mine, resource.OpLeave)
	if !hasLeave {
		if w.Status.PlanID != p.Metadata.ID {
			if w.Status.Phase != resource.NodeJoined || w.Spec.Role != resource.NodeRoleWorker {
				return stepFailed("%s is %s as %s, not a joined worker", w.Metadata.Name, phaseText(w.Status.Phase), roleText(w.Spec.Role)), nil
			}
			if out, drained, err := r.planDrain(ctx, w, res); !drained {
				return out, err
			}
			now := r.now().UTC()
			if err := r.changeNode(ctx, w.Metadata.ID, func(n *resource.Node) bool {
				n.Status.Phase, n.Status.PlanID = resource.NodeJoining, p.Metadata.ID
				joinProgress(n, fmt.Sprintf("being promoted to the control plane: step %d of plan %s", s.N, p.Metadata.Name), now)
				return true
			}); err != nil {
				return stepOutcome{}, err
			}
		}
		if err := r.createOp(ctx, w, resource.OpLeave, map[string]string{"role": string(resource.NodeRoleWorker)}, *p, s.N); err != nil {
			return stepOutcome{}, err
		}
		return going("%s is drained; its worker install is removed next", w.Metadata.Name), nil
	}
	switch leave.Status.Phase {
	case resource.OpFailed:
		return stepFailed("leave on %s failed: %s", w.Metadata.Name, leave.Status.Error), nil
	case resource.OpPending:
		return r.untaken(leave, w), nil
	case resource.OpClaimed:
		return going("leave on %s: %s", w.Metadata.Name, lastProgress(leave, "removing its worker install")), nil
	}
	primary, _, err := r.primary(ctx)
	if errors.Is(err, errNoPrimary) {
		return stepFailed("no joined primary to rejoin %s through", w.Metadata.Name), nil
	}
	if err != nil {
		return stepOutcome{}, err
	}
	asked, err := r.planOps(ctx, primary.Metadata.ID, *p, s.N)
	if err != nil {
		return stepOutcome{}, err
	}
	if !slices.ContainsFunc(asked, func(op resource.NodeOperation) bool { return op.Spec.Type == resource.OpReadServerToken }) && w.Status.ClusterName != "" {
		// Its old record goes before it rejoins, so the cluster doesn't
		// refuse the name (T001). Deleting one that's gone is no error.
		if err := r.c.Cluster.DeleteNode(ctx, w.Status.ClusterName); err != nil {
			return stepOutcome{}, fmt.Errorf("deleting %s's cluster record: %w", w.Metadata.Name, err)
		}
	}
	return r.joinMember(ctx, p, s, res)
}

// finalCheck: every joined machine Ready, the member count matching the
// control-plane Nodes and odd, and every Deployment counted at the start
// still there.
func (r *TopologyReconciler) finalCheck(ctx context.Context, p *resource.TopologyPlan) (stepOutcome, error) {
	all, err := r.c.Nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return stepOutcome{}, err
	}
	machines, err := r.c.Cluster.Nodes(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	var problems []string
	joined, want := 0, 0
	for _, n := range all {
		if n.Status.Phase != resource.NodeJoined {
			continue
		}
		joined++
		if n.Spec.Role == resource.NodeRoleControlPlane {
			want++
		}
		if m, ok := findMachine(n, machines); !ok || !m.Ready {
			problems = append(problems, n.Metadata.Name+" isn't Ready")
		}
	}
	members := countMembers(machines)
	removing := p.Spec.Goal == resource.PlanGoalRemoveBundledIngress
	if removing {
		// The bundled controller's removal changes no roles, and runs on
		// an embedded datastore too, which has no datastore members: it
		// counts the cluster's control-plane machines, and an even count
		// it started from isn't its to fix.
		members = 0
		for _, m := range machines {
			if m.ControlPlane {
				members++
			}
		}
	}
	if members != want || (members%2 == 0 && !removing) {
		problems = append(problems, fmt.Sprintf("the cluster shows %s, with %d control-plane Nodes", topology.MemberCount(members), want))
	}
	after, err := r.c.Cluster.ManagedObjects(ctx)
	if err != nil {
		return stepOutcome{}, clusterErr(err)
	}
	var deployments []resource.ClusterObject
	for _, o := range p.Status.Baseline {
		if o.Kind == "Deployment" {
			deployments = append(deployments, o)
		}
	}
	if missing := snapshotOf(deployments).Missing(after); len(missing) > 0 {
		problems = append(problems, "Deployments gone since the start: "+objectList(missing))
	}
	if len(problems) > 0 {
		return stepFailed("%s", strings.Join(problems, "; ")), nil
	}
	if removing {
		return r.bundledGone(ctx, p, all, fmt.Sprintf("%s, %d machines Ready, %s as before", topology.MemberCount(members), joined, countNoun(len(deployments), "Deployment")))
	}
	return stepDone("%s, %d machines Ready, %s as before", topology.MemberCount(members), joined, countNoun(len(deployments), "Deployment")), nil
}

// clusterSettings is a join operation's settings parameter: the primary's
// reported settings, or nothing when it reported none. A server join takes
// them as flags; a worker join only the host settings its network needs.
func clusterSettings(ctx context.Context, opsFor NodeOperationsFunc, primaryID string) (map[string]string, error) {
	settings, err := reportedSettings(ctx, opsFor, primaryID)
	if err != nil || settings == "" {
		return nil, err
	}
	return map[string]string{"settings": settings}, nil
}

// reportedSettings is the settings line of the Node's latest succeeded
// operation that reports them (adopt, or the bundled ingress
// controller's removal, spec 037 decision 6), or "".
func reportedSettings(ctx context.Context, opsFor NodeOperationsFunc, nodeID string) (string, error) {
	if opsFor == nil {
		return "", nil
	}
	ops, err := opsFor(ctx, nodeID, resource.OpSucceeded)
	if err != nil {
		return "", err
	}
	for _, op := range slices.Backward(ops) {
		if (op.Spec.Type == resource.OpAdopt || op.Spec.Type == resource.OpDisableBundledIngress) && op.Status.Result["settings"] != "" {
			return op.Status.Result["settings"], nil
		}
	}
	return "", nil
}

// tokenLost reports whether the token a succeeded token operation made no
// longer waits for the claim of use.
func tokenLost(held func(string, resource.NodeOperationType) bool, nodeID string, use resource.NodeOperationType,
	token resource.NodeOperation, now time.Time) bool {
	age := now.Sub(token.Status.FinishedAt)
	if age < joinTokenGrace {
		return false
	}
	if held != nil {
		return !held(nodeID, use)
	}
	return age > JoinTokenTTL
}

// countNoun is "1 <noun>" or "n <noun>s".
func countNoun(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}
