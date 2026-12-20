package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

// NodeHeartbeatTimeout is how long a Node's agent may go without a
// heartbeat before the Node is called unhealthy (spec 031 plan decision
// 13): three missed 30 s heartbeats.
const NodeHeartbeatTimeout = 90 * time.Second

// NodeStartGrace is how long a fresh serendipd waits before it calls a
// Node's agent disconnected on the stored heartbeat alone: the in-memory
// record (NodeHeartbeats) starts empty and the stored time may be up to
// HeartbeatPersistEvery old (RP-178). One heartbeat timeout is enough for
// every live agent to call in.
const NodeStartGrace = NodeHeartbeatTimeout

// ClaimedOperationTimeout is how long a Claimed operation may go with
// neither progress nor a heartbeat from its agent before it's failed (M1
// go-review finding 8). A working agent keeps sending heartbeats on its
// own goroutine, so only an agent that stopped (a machine off, a crash it
// didn't come back from) reaches it.
const ClaimedOperationTimeout = 10 * time.Minute

// agentStoppedText begins the error of an operation failed because its
// agent went silent (the leave flow reads it).
const agentStoppedText = "the agent stopped reporting"

// ClaimedOperationLimit is how long a Claimed operation may go without
// progress even while its agent keeps sending heartbeats: an agent stuck
// in a step (a hung install) still calls in. The slowest step, a
// datastore backup or a member's join, reports progress well within it.
const ClaimedOperationLimit = time.Hour

// Reasons for the Node reconciler's conditions.
const (
	ReasonHealthy  = "Healthy"
	ReasonNotReady = "NotReady"
	// ReasonAddressChanged: not Ready, and none of the addresses the
	// agent reports is one the cluster knows the machine by (DHCP gave it
	// a new one; a control-plane member can't start on it).
	ReasonAddressChanged   = "AddressChanged"
	ReasonNotInCluster     = "NotInCluster"
	ReasonHeartbeatMissing = "HeartbeatMissing"
	ReasonHeartbeatRecent  = "HeartbeatRecent"
	ReasonClusterUnread    = "ClusterUnreadable"
	ReasonCordoned         = "Cordoned"
	ReasonSchedulable      = "Schedulable"
	ReasonSettingsMatch    = "Matching"
	ReasonSettingsDiffer   = "Differing"
	ReasonSettingsSource   = "Reference"
	ReasonNoReference      = "NoReference"
)

// Node health events (plan decision 13), logged once per change of the
// Healthy condition; the condition's transition is the Node's audited
// record of it.
const (
	EventNodeUnhealthy = "NodeUnhealthy"
	EventNodeRecovered = "NodeRecovered"
)

// NodeOperationsFunc lists a Node's operations in the given phases,
// oldest first (store/sqlite.NodeOperationsFor over the server's
// database).
type NodeOperationsFunc func(ctx context.Context, nodeID string, phases ...resource.NodeOperationPhase) ([]resource.NodeOperation, error)

// NodeReconciler keeps a Node's view of its machine current (spec 031
// plan decision 13): the cluster's own record of it, its health, its
// cordon, and drift from the cluster's settings. It also fails a Claimed
// operation whose agent stopped reporting. The engine's resync brings a
// Node back every 30 s; nothing else announces a missed heartbeat.
//
// The cordon is set only here, under the engine's audit identity: the
// API writes spec.schedulable, and the change the cluster then shows is
// recorded in the Schedulable condition.
type NodeReconciler struct {
	nodes      store.Store[resource.NodeSpec, resource.NodeStatus]
	operations store.Store[resource.NodeOperationSpec, resource.NodeOperationStatus]
	opsFor     NodeOperationsFunc
	cluster    NodeCluster
	heartbeats *NodeHeartbeats
	join       *NodeJoin
	now        func() time.Time
	started    time.Time
	logf       func(format string, args ...any)
}

// NewNodeReconciler returns a NodeReconciler. cluster may be nil (no
// cluster wired): what the cluster would say is then Unknown. heartbeats
// is the record the agent channel writes to.
func NewNodeReconciler(nodes store.Store[resource.NodeSpec, resource.NodeStatus],
	operations store.Store[resource.NodeOperationSpec, resource.NodeOperationStatus],
	opsFor NodeOperationsFunc, cluster NodeCluster, heartbeats *NodeHeartbeats,
) *NodeReconciler {
	if heartbeats == nil {
		heartbeats = NewNodeHeartbeats()
	}
	return &NodeReconciler{nodes: nodes, operations: operations, opsFor: opsFor, cluster: cluster,
		heartbeats: heartbeats, now: time.Now, started: time.Now(), logf: log.Printf}
}

// WithClock replaces the clock and the process start time, for tests.
func (r *NodeReconciler) WithClock(now func() time.Time, started time.Time) *NodeReconciler {
	r.now, r.started = now, started
	return r
}

// WithLogf replaces where events and notes are logged, for tests.
func (r *NodeReconciler) WithLogf(logf func(format string, args ...any)) *NodeReconciler {
	r.logf = logf
	return r
}

var _ Reconciler = (*NodeReconciler)(nil)

// healthPhases are the phases in which a machine is a cluster member and
// its health is judged.
var healthPhases = []resource.NodePhase{resource.NodeJoined, resource.NodeDraining, resource.NodeRemoving, resource.NodeFailed}

func (r *NodeReconciler) Reconcile(ctx context.Context, ref graph.ResourceRef) error {
	n, err := r.nodes.Get(ctx, ref.ID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	phase := n.Status.Phase
	if phase == resource.NodeRejected || phase == resource.NodeRemoved {
		return r.settleRejected(ctx, n)
	}
	// A Node from before spec 031 (hardware only).
	if phase == "" {
		return nil
	}
	now := r.now().UTC()

	opErr := r.timeOutOperations(ctx, n, now)

	// The agent channel writes the same Node's status on heartbeats: a
	// write that loses to one re-reads the Node and applies this pass's
	// observations again, reading the cluster only once.
	pass := &nodePass{}
	for try := 1; ; try++ {
		before, spec := cloneNodeStatus(n.Status), n.Spec
		obsErr := r.observe(ctx, &n, now, pass)
		joinErr := r.joinStep(ctx, &n, now, pass)
		leaveErr := r.leaveStep(ctx, &n, now, pass)
		if n.Status.Phase == resource.NodeRejected || n.Status.Phase == resource.NodeRemoved {
			n.Status.Conditions = withoutWatchConditions(n.Status.Conditions)
		}
		switch n.Status.Phase {
		case resource.NodeJoined, resource.NodeDraining, resource.NodeRemoving, resource.NodeRemoved:
			// The join-time recommendation answered "what should it be"
			// for a cluster that has since changed (T028 F8).
			n.Status.Recommendation = nil
		}
		if reflect.DeepEqual(before, n.Status) && reflect.DeepEqual(spec, n.Spec) {
			return firstErr(obsErr, opErr, joinErr, leaveErr)
		}
		_, err := r.nodes.Update(ctx, n)
		if errors.Is(err, store.ErrConflict) {
			if try == maxNodeWriteTries {
				return RequeueAfter{}
			}
			if n, err = r.nodes.Get(ctx, ref.ID); err != nil {
				return ignoreNotFound(err)
			}
			continue
		}
		if err != nil {
			return err
		}
		r.logHealthChange(n, before)
		if n.Status.Phase == resource.NodeRejected {
			if err := r.settleRejected(ctx, n); err != nil {
				return err
			}
		}
		return firstErr(obsErr, opErr, joinErr, leaveErr)
	}
}

// maxNodeWriteTries bounds the re-reads after a write lost to another
// writer of the Node.
const maxNodeWriteTries = 3

// nodePass is what one Reconcile read from the cluster, kept across its
// write retries.
type nodePass struct {
	read     bool
	machines []ClusterNode
	err      error
	// evicted holds this pass's eviction answer: a write retried after a
	// lost one doesn't ask the cluster again.
	evicted   bool
	remaining []PodRef
	evictErr  error
	// move is this pass's answer on the machine's volume copies.
	moved   bool
	move    CopyMove
	moveErr error
	// The bundled ingress controller, read once for the primary.
	bundledRead bool
	bundled     BundledIngress
	bundledErr  error
}

// firstErr is the first real error; failing that, the soonest requeue
// (a zero delay, the engine's backoff, counts as the latest), so a
// requeue never hides an error.
func firstErr(errs ...error) error {
	var requeue *RequeueAfter
	for _, err := range errs {
		if err == nil {
			continue
		}
		rq, ok := errors.AsType[RequeueAfter](err)
		if !ok {
			return err
		}
		if requeue == nil || (rq.Delay > 0 && (requeue.Delay == 0 || rq.Delay < requeue.Delay)) {
			requeue = &rq
		}
	}
	if requeue != nil {
		return *requeue
	}
	return nil
}

func ignoreNotFound(err error) error {
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// observe sets everything the reconciler owns in n's status: the agent's
// connection and, for a cluster member, the cluster's view.
func (r *NodeReconciler) observe(ctx context.Context, n *resource.Node, now time.Time, pass *nodePass) error {
	phase, st := n.Status.Phase, &n.Status
	if phase == "" || phase == resource.NodeRejected || phase == resource.NodeRemoved {
		return nil
	}
	agentKnown, connected := r.agent(*n, now)
	if agentKnown {
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionAgentConnected, condStatus(connected),
			agentReason(connected), agentMessage(*n, connected), now)
	}
	if phase == resource.NodeJoining || (slices.Contains(healthPhases, phase) && (phase != resource.NodeFailed || st.ClusterName != "")) {
		return r.observeCluster(ctx, n, now, agentKnown, connected, pass)
	}
	return nil
}

// agent reports whether the agent's heartbeat is recent, from the later
// of the stored and in-memory times. known is false while a fresh
// process can't tell yet (NodeStartGrace).
func (r *NodeReconciler) agent(n resource.Node, now time.Time) (known, connected bool) {
	last := n.Status.LastHeartbeat
	mem, inMemory := r.heartbeats.Last(n.Metadata.ID)
	if mem.After(last) {
		last = mem
	}
	connected = !last.IsZero() && now.Sub(last) <= NodeHeartbeatTimeout
	if !connected && !inMemory && now.Sub(r.started) < NodeStartGrace {
		return false, false
	}
	return true, connected
}

// observeCluster reads the cluster's record of the machine, sets the
// cluster fields, Healthy, the cordon and SettingsDrift. The error is
// the cluster's (the status is still written).
func (r *NodeReconciler) observeCluster(ctx context.Context, n *resource.Node, now time.Time, agentKnown, connected bool, pass *nodePass) error {
	st := &n.Status
	judge := n.Status.Phase != resource.NodeJoining
	if r.cluster == nil {
		if judge {
			healthUnknown(st, ReasonProviderNotReady, providerNotReadyMessage("compute"), now)
		}
		return nil
	}
	if !pass.read {
		pass.machines, pass.err = r.cluster.Nodes(ctx)
		pass.read = true
	}
	if err := pass.err; err != nil {
		if judge {
			reason, msg := ReasonClusterUnread, "the cluster's machines couldn't be read; health is unknown until they can"
			if errors.Is(err, ErrProviderNotReady) {
				reason, msg = ReasonProviderNotReady, providerNotReadyMessage("compute")
			}
			healthUnknown(st, reason, msg, now)
		}
		if errors.Is(err, ErrProviderNotReady) {
			return RequeueAfter{}
		}
		return fmt.Errorf("reading the cluster's machines: %w", err)
	}
	m, found := findMachine(*n, pass.machines)
	if found {
		st.ClusterName, st.ClusterUID = m.Name, m.UID
		st.Ready = string(condStatus(m.Ready))
		st.ClusterVersion = m.Version
		if m.ControlPlane || st.Membership != nil {
			if st.Membership == nil {
				st.Membership = &resource.NodeMembership{}
			}
			st.Membership.Member = m.DatastoreMember
		}
	} else {
		if st.ClusterName != "" {
			st.Ready = string(resource.ConditionUnknown)
		}
		// Only the cluster's flag; the agent's peers are its own report.
		if st.Membership != nil {
			st.Membership.Member = false
		}
	}
	if !found && st.Phase == resource.NodeRemoving {
		// Its record was deleted on purpose: it isn't unhealthy.
		judge = false
	}
	if !judge {
		return nil
	}

	r.setHealthy(n, now, found, m, agentKnown, connected)
	if !found {
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionSchedulable, resource.ConditionUnknown,
			ReasonNotInCluster, "the cluster has no machine for it", now)
	} else if err := r.cordon(ctx, n, pass, m, now); err != nil {
		return err
	}
	driftErr := r.settingsDrift(ctx, n, now)
	if !st.Primary {
		return driftErr
	}
	return firstErr(driftErr, r.observeBundled(ctx, n, now, pass))
}

// healthUnknown marks Healthy Unknown when the cluster can't be read,
// except that a Node already unhealthy stays so: nothing shows it
// recovered, and its recovery is then reported when it's seen.
func healthUnknown(st *resource.NodeStatus, reason, msg string, now time.Time) {
	if c := findCondition(st.Conditions, resource.NodeConditionHealthy); c != nil && c.Status == resource.ConditionFalse {
		return
	}
	st.Conditions = setCondition(st.Conditions, resource.NodeConditionHealthy, resource.ConditionUnknown, reason, msg, now)
}

// setHealthy sets Healthy: a recent heartbeat and the cluster's Ready.
// With the agent's state unknown (a fresh process), only the cluster's
// NotReady can change it.
func (r *NodeReconciler) setHealthy(n *resource.Node, now time.Time, found bool, m ClusterNode, agentKnown, connected bool) {
	st := &n.Status
	var causes []string
	reason := ""
	if !found {
		reason = ReasonNotInCluster
		causes = append(causes, "the cluster has no machine for it")
	} else if !m.Ready {
		reason = ReasonNotReady
		causes = append(causes, "the cluster reports it not Ready")
		if agentKnown && connected {
			if old, cur, ok := addressChanged(st.Report, m); ok {
				reason = ReasonAddressChanged
				causes = append(causes, fmt.Sprintf("its address changed: the cluster knows it as %s, its agent now reports %s; "+
					"give the machine its old address back (a DHCP reservation or a static address), a control-plane member can't start on a new one", old, cur))
			}
		}
	}
	if agentKnown && !connected {
		if reason == "" {
			reason = ReasonHeartbeatMissing
		}
		causes = append(causes, fmt.Sprintf("its agent sent no heartbeat for over %s", NodeHeartbeatTimeout))
	}
	switch {
	case len(causes) > 0:
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionHealthy, resource.ConditionFalse,
			reason, strings.Join(causes, "; "), now)
	case agentKnown:
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionHealthy, resource.ConditionTrue,
			ReasonHealthy, "the cluster reports it Ready and its agent is connected", now)
	}
}

// cordon makes the cluster's schedulable flag match the spec: false while
// cordoned, draining or being removed.
func (r *NodeReconciler) cordon(ctx context.Context, n *resource.Node, pass *nodePass, m ClusterNode, now time.Time) error {
	if n.Status.Phase == resource.NodeFailed {
		return nil
	}
	want := n.Spec.IsSchedulable() && !n.Spec.Drain && !n.Spec.Remove
	if m.Unschedulable == !want {
		r.setSchedulable(n, want, now)
		return nil
	}
	if want && r.join != nil && r.join.Copies != nil {
		// It may hold volumes' copies again. The package also undoes it by
		// itself, so a failure doesn't keep the machine cordoned.
		if err := r.join.Copies.KeepCopies(ctx, m.Name); err != nil {
			r.logf("serendipd: node %s (%s): letting it hold volumes' copies again: %v", n.Metadata.Name, n.Metadata.ID, err)
		}
	}
	if err := r.cluster.SetSchedulable(ctx, m.Name, want); err != nil {
		return fmt.Errorf("setting %s schedulable=%t: %w", n.Metadata.Name, want, err)
	}
	// A retried write of this pass mustn't set it again.
	for i := range pass.machines {
		if pass.machines[i].Name == m.Name {
			pass.machines[i].Unschedulable = !want
		}
	}
	r.setSchedulable(n, want, now)
	return nil
}

func (r *NodeReconciler) setSchedulable(n *resource.Node, on bool, now time.Time) {
	if on {
		n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionSchedulable, resource.ConditionTrue,
			ReasonSchedulable, "new pods may be placed on it", now)
		return
	}
	n.Status.Conditions = setCondition(n.Status.Conditions, resource.NodeConditionSchedulable, resource.ConditionFalse,
		ReasonCordoned, "cordoned: no new pods are placed on it", now)
}

// settingsDrift compares the machine's cluster version, and a control
// plane member's reported settings, with the primary's (plan decision
// 10). A difference is reported, never fixed.
func (r *NodeReconciler) settingsDrift(ctx context.Context, n *resource.Node, now time.Time) error {
	st := &n.Status
	if st.Primary {
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionSettingsDrift, resource.ConditionFalse,
			ReasonSettingsSource, "the cluster's settings are read from this machine (the primary)", now)
		return nil
	}
	primary, ok, err := r.primary(ctx)
	if err != nil {
		return err
	}
	if !ok || primary.Status.ClusterVersion == "" || st.ClusterVersion == "" {
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionSettingsDrift, resource.ConditionUnknown,
			ReasonNoReference, "the primary's or this machine's cluster version isn't known yet", now)
		return nil
	}
	var diffs []string
	if st.ClusterVersion != primary.Status.ClusterVersion {
		diffs = append(diffs, fmt.Sprintf("it runs %s, the primary %s", st.ClusterVersion, primary.Status.ClusterVersion))
	}
	if n.Spec.Role == resource.NodeRoleControlPlane {
		mine, err := reportedSettings(ctx, r.opsFor, n.Metadata.ID)
		if err != nil {
			return err
		}
		theirs, err := reportedSettings(ctx, r.opsFor, primary.Metadata.ID)
		if err != nil {
			return err
		}
		if mine != "" && theirs != "" {
			if names := differingSettings(mine, theirs); len(names) > 0 {
				diffs = append(diffs, "settings differ from the primary's: "+strings.Join(names, ", "))
			}
		}
	}
	if len(diffs) > 0 {
		st.Conditions = setCondition(st.Conditions, resource.NodeConditionSettingsDrift, resource.ConditionTrue,
			ReasonSettingsDiffer, strings.Join(diffs, "; ")+" (not changed automatically)", now)
		return nil
	}
	st.Conditions = setCondition(st.Conditions, resource.NodeConditionSettingsDrift, resource.ConditionFalse,
		ReasonSettingsMatch, "same cluster version and settings as the primary", now)
	return nil
}

// primary is the Node that runs Serendip's control plane, if one is known.
func (r *NodeReconciler) primary(ctx context.Context) (resource.Node, bool, error) {
	all, err := r.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return resource.Node{}, false, err
	}
	for _, p := range all {
		if p.Status.Primary {
			return p, true, nil
		}
	}
	return resource.Node{}, false, nil
}

// differingSettings names the settings two "name=value" lines don't
// share, sorted.
func differingSettings(a, b string) []string {
	parse := func(line string) map[string]string {
		out := map[string]string{}
		for kv := range strings.FieldsSeq(line) {
			k, v, _ := strings.Cut(kv, "=")
			out[k] = v
		}
		return out
	}
	am, bm := parse(a), parse(b)
	var names []string
	for k, v := range am {
		if w, ok := bm[k]; !ok || w != v {
			names = append(names, k)
		}
	}
	for k := range bm {
		if _, ok := am[k]; !ok {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	return names
}

// timeOutOperations fails the Node's Claimed operations whose agent has
// sent neither progress nor a heartbeat for ClaimedOperationTimeout, or
// no progress for ClaimedOperationLimit. A fresh process counts from its
// own start, since it lost the in-memory heartbeats. The Node's phase is
// left to whoever waits on the operation (the join and removal flows).
func (r *NodeReconciler) timeOutOperations(ctx context.Context, n resource.Node, now time.Time) error {
	if r.opsFor == nil || r.operations == nil {
		return nil
	}
	ops, err := r.opsFor(ctx, n.Metadata.ID, resource.OpClaimed)
	if err != nil {
		return err
	}
	lastHeard := n.Status.LastHeartbeat
	if mem, ok := r.heartbeats.Last(n.Metadata.ID); ok && mem.After(lastHeard) {
		lastHeard = mem
	}
	if r.started.After(lastHeard) {
		lastHeard = r.started
	}
	var errs []error
	for _, op := range ops {
		moved := op.Status.ClaimedAt
		for _, p := range op.Status.Progress {
			if p.At.After(moved) {
				moved = p.At
			}
		}
		if r.started.After(moved) {
			moved = r.started
		}
		last := moved
		if lastHeard.After(last) {
			last = lastHeard
		}
		var why string
		switch {
		case now.Sub(last) > ClaimedOperationTimeout:
			why = fmt.Sprintf(agentStoppedText+": no progress or heartbeat since %s (over %s)",
				last.UTC().Format(time.RFC3339), ClaimedOperationTimeout)
		case now.Sub(moved) > ClaimedOperationLimit:
			why = fmt.Sprintf("the agent reported no progress since %s (over %s) though it still calls in",
				moved.UTC().Format(time.RFC3339), ClaimedOperationLimit)
		default:
			continue
		}
		if err := resource.NodeOperationTransition(op.Status.Phase, resource.OpFailed); err != nil {
			errs = append(errs, err)
			continue
		}
		op.Status.Phase = resource.OpFailed
		op.Status.FinishedAt = now
		op.Status.Error = why + "; the step may be half done, so check the machine before trying again"
		if _, err := r.operations.Update(ctx, op); err != nil {
			errs = append(errs, fmt.Errorf("failing operation %s: %w", op.Metadata.ID, err))
			continue
		}
		r.logf("serendipd: node %s's %s operation %s failed: %s", n.Metadata.Name, op.Spec.Type, op.Metadata.ID, op.Status.Error)
	}
	return errors.Join(errs...)
}

// logHealthChange logs NodeUnhealthy or NodeRecovered once, when the
// stored Healthy condition changed.
func (r *NodeReconciler) logHealthChange(n resource.Node, before resource.NodeStatus) {
	was, now := findCondition(before.Conditions, resource.NodeConditionHealthy), findCondition(n.Status.Conditions, resource.NodeConditionHealthy)
	if now == nil || (was != nil && was.Status == now.Status) {
		return
	}
	switch {
	case now.Status == resource.ConditionFalse:
		r.logf("serendipd: %s: node %s (%s): %s", EventNodeUnhealthy, n.Metadata.Name, n.Metadata.ID, now.Message)
	case now.Status == resource.ConditionTrue && was != nil && was.Status == resource.ConditionFalse:
		r.logf("serendipd: %s: node %s (%s)", EventNodeRecovered, n.Metadata.Name, n.Metadata.ID)
	}
}

// addressChanged reports whether the agent's latest report holds none of
// the addresses the cluster knows machine m by, and if so names the
// cluster's first one and the agent's on the same subnet (else all of
// them). Unparseable or missing data never counts as a change.
func addressChanged(rep *resource.NodeReport, m ClusterNode) (old, now string, changed bool) {
	if rep == nil || len(rep.Addresses) == 0 {
		return "", "", false
	}
	var known []netip.Addr
	for _, s := range m.Addresses {
		if a, err := netip.ParseAddr(s); err == nil {
			known = append(known, a.Unmap())
		}
	}
	if len(known) == 0 {
		return "", "", false
	}
	var mine []netip.Prefix
	for _, s := range rep.Addresses {
		if p, err := topology.ParseAddress(s); err == nil {
			if slices.Contains(known, p.Addr()) {
				return "", "", false
			}
			mine = append(mine, p)
		}
	}
	if len(mine) == 0 {
		return "", "", false
	}
	var same, all []string
	for _, p := range mine {
		all = append(all, p.Addr().String())
		if p.Contains(known[0]) {
			same = append(same, p.Addr().String())
		}
	}
	if len(same) == 0 {
		same = all
	}
	return known[0].String(), strings.Join(same, ", "), true
}

// findMachine is the cluster's machine for n: by the name the cluster
// gave it, or, before that's known, by the one machine with its address.
func findMachine(n resource.Node, machines []ClusterNode) (ClusterNode, bool) {
	if n.Status.ClusterName != "" {
		for _, m := range machines {
			if m.Name == n.Status.ClusterName {
				return m, true
			}
		}
		return ClusterNode{}, false
	}
	if n.Spec.Address == "" {
		return ClusterNode{}, false
	}
	var match []ClusterNode
	for _, m := range machines {
		if slices.Contains(m.Addresses, n.Spec.Address) {
			match = append(match, m)
		}
	}
	if len(match) != 1 {
		return ClusterNode{}, false
	}
	return match[0], true
}

func condStatus(ok bool) resource.ConditionStatus {
	if ok {
		return resource.ConditionTrue
	}
	return resource.ConditionFalse
}

func agentReason(connected bool) string {
	if connected {
		return ReasonHeartbeatRecent
	}
	return ReasonHeartbeatMissing
}

func agentMessage(n resource.Node, connected bool) string {
	if connected {
		return "the agent sent a heartbeat in the last " + NodeHeartbeatTimeout.String()
	}
	if n.Status.LastHeartbeat.IsZero() {
		return "no heartbeat from the agent yet"
	}
	return fmt.Sprintf("no heartbeat from the agent for over %s", NodeHeartbeatTimeout)
}

// cloneNodeStatus copies what the reconciler changes in place, so the
// copy can be compared after.
func cloneNodeStatus(s resource.NodeStatus) resource.NodeStatus {
	s.Conditions = slices.Clone(s.Conditions)
	s.Compatibility = slices.Clone(s.Compatibility)
	if s.Recommendation != nil {
		rec := *s.Recommendation
		rec.Reasons = slices.Clone(rec.Reasons)
		s.Recommendation = &rec
	}
	if s.Membership != nil {
		m := *s.Membership
		s.Membership = &m
	}
	return s
}
