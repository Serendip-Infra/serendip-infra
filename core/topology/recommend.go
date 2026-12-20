package topology

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// ErrRefused matches every Refusal: a plan or an end state the planner
// won't make.
var ErrRefused = errors.New("topology: refused")

// Refusal is a refused plan or end state, with the reason for a person.
type Refusal struct{ Reason string }

func (r *Refusal) Error() string        { return "topology: refused: " + r.Reason }
func (r *Refusal) Is(target error) bool { return target == ErrRefused }

func refuse(format string, args ...any) error {
	return &Refusal{Reason: fmt.Sprintf(format, args...)}
}

// ErrNothingToPlan is returned when the cluster is already as it should
// be.
var ErrNothingToPlan = errors.New("topology: nothing to plan")

// NodeView is what the planner knows about one machine.
type NodeView struct {
	ID string
	// Role is a joined machine's role; for a machine asking to join, the
	// role asked for (empty when undecided).
	Role    resource.NodeRole
	Primary bool
	// Healthy is the machine's last health; a machine asking to join
	// isn't yet judged.
	Healthy bool
	// Cordoned machines take no new workloads.
	Cordoned    bool
	MemoryBytes int64
	// DiskType is the reported kind of disk ("nvme", "ssd", "hdd").
	DiskType string
	// Address is the machine's address with its prefix length.
	Address netip.Prefix
}

// Inventory is the cluster as the planner sees it.
type Inventory struct {
	Nodes   []NodeView // joined
	Pending []NodeView // asking to join, in the order they asked
	// Datastore is resource.DatastoreEmbedded or DatastoreReplicated.
	Datastore string
	// Version identifies the inventory a plan was made from, so a plan
	// made from an older one is seen as stale.
	Version string
	// BundledIngress is whether the cluster's bundled ingress controller,
	// which Serendip doesn't use, is present (spec 037). It isn't part of
	// Version: its removal shouldn't supersede the other plans.
	BundledIngress bool
	// UnpreparedStorage are the joined machines that aren't set up for the
	// replicated storage package, while it's installed (spec 032 T016), in
	// the order to prepare them. Not part of Version, as above.
	UnpreparedStorage []string
}

// Recommendation is the planner's answer for one machine asking to join.
type Recommendation struct {
	NodeID  string
	Role    resource.NodeRole
	Reasons []string
	// Plan is the plan the recommended role needs (the third machine's HA
	// plan, or one that makes an even count odd again); nil for a plain
	// worker join.
	Plan *resource.TopologyPlanSpec
	// Alternative is the other choice offered with a plan: worker only.
	Alternative resource.NodeRole
}

// FaultTolerance is how many control-plane members can be lost while the
// cluster keeps running: a majority must remain.
func FaultTolerance(members int) int {
	if members < 1 {
		return 0
	}
	return (members - 1) / 2
}

// Recommend answers each machine asking to join, in the order they asked
// (spec decision 4). Each answer assumes the ones before it are taken:
// a machine after the third's HA plan is answered as for three members.
// It doesn't model a person choosing an answer's alternative instead
// (worker only): callers ask again after each decision, from the new
// inventory.
func Recommend(inv Inventory) []Recommendation {
	state := inv
	state.Nodes = slices.Clone(inv.Nodes)
	var out []Recommendation
	for _, p := range inv.Pending {
		state.Pending = []NodeView{p}
		rec := recommendOne(state, p)
		out = append(out, rec)
		joined := p
		joined.Role = rec.Role
		joined.Healthy = true
		if rec.Plan != nil && rec.Plan.Goal == resource.PlanGoalHA {
			for _, s := range rec.Plan.Steps {
				if s.Action == resource.PlanPromote {
					for i := range state.Nodes {
						if state.Nodes[i].ID == s.NodeID {
							state.Nodes[i].Role = resource.NodeRoleControlPlane
						}
					}
				}
			}
			state.Datastore = resource.DatastoreReplicated
		}
		state.Nodes = append(state.Nodes, joined)
	}
	return out
}

func recommendOne(inv Inventory, p NodeView) Recommendation {
	worker := func(reasons ...string) Recommendation {
		return Recommendation{NodeID: p.ID, Role: resource.NodeRoleWorker, Reasons: reasons}
	}
	members := controlPlane(inv.Nodes)
	switch {
	case len(members) == 0:
		return worker("no control-plane member has joined yet: adopt the primary first")
	case len(members)%2 == 0:
		plan, err := PlanAdd(inv, p.ID)
		if err != nil {
			return worker(fmt.Sprintf("the control plane has %d members, an even count; this machine can't be the one that makes it odd: %s",
				len(members), reason(err)), "remove or demote a member to make the count odd")
		}
		return Recommendation{NodeID: p.ID, Role: resource.NodeRoleControlPlane, Plan: &plan, Alternative: resource.NodeRoleWorker,
			Reasons: []string{fmt.Sprintf("the control plane has %d members, which survive no more failures than %s; a member here makes %d, which survive the loss of %d",
				len(members), MemberCount(len(members)-1), len(members)+1, FaultTolerance(len(members)+1))}}
	case len(members) >= 3:
		return worker(fmt.Sprintf("the control plane already has %d members and survives the loss of %d; more members add load, not availability",
			len(members), FaultTolerance(len(members))))
	case len(inv.Nodes) == 1:
		return worker("two control-plane members are worse than one: the cluster would stop if either machine were lost",
			"with a third machine, three members keep the cluster running when any one is lost")
	}
	plan, err := PlanHA(inv, p.ID)
	if err != nil {
		return worker("high availability needs three control-plane members, and it can't be planned now: " + reason(err))
	}
	does := "the plan joins this machine to the control plane and promotes a worker"
	if slices.ContainsFunc(plan.Steps, func(s resource.PlanStep) bool { return s.Action == resource.PlanConvertDatastore }) {
		// Only the first HA plan converts it; once replicated, it stays so
		// (T028 F8).
		does = "the plan converts the primary's datastore, joins this machine to the control plane and promotes a worker"
	}
	return Recommendation{NodeID: p.ID, Role: resource.NodeRoleControlPlane, Plan: &plan, Alternative: resource.NodeRoleWorker,
		Reasons: []string{"with three machines, three control-plane members keep the cluster running when any one is lost",
			does + "; choosing worker only keeps one member"}}
}

// MemberCount is "1 member" or "n members".
func MemberCount(n int) string {
	if n == 1 {
		return "1 member"
	}
	return fmt.Sprintf("%d members", n)
}

// reason is a refusal's reason, without the package's prefix.
func reason(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Reason
	}
	return err.Error()
}

func controlPlane(ns []NodeView) []NodeView {
	var out []NodeView
	for _, n := range ns {
		if n.Role == resource.NodeRoleControlPlane {
			out = append(out, n)
		}
	}
	return out
}

func primaryOf(ns []NodeView) (NodeView, bool) {
	for _, n := range ns {
		if n.Primary {
			return n, true
		}
	}
	return NodeView{}, false
}

// canLead says why a machine can't be a control-plane member, or "".
func canLead(n NodeView, primary netip.Prefix) string {
	switch {
	case !hasMemory(n.MemoryBytes, MinControlPlaneMemory):
		return fmt.Sprintf("%s has %s of memory; a control-plane member needs a %s machine", n.ID, gb(n.MemoryBytes), gb(MinControlPlaneMemory))
	case !primary.IsValid():
		return "the primary's subnet isn't known"
	case subnetKnown(primary) && (!n.Address.IsValid() || !primary.Masked().Contains(n.Address.Addr())):
		return fmt.Sprintf("%s isn't on the primary's subnet (%s); control-plane members must share one network", n.ID, primary.Masked())
	}
	return ""
}

func diskRank(t string) int {
	switch strings.ToLower(t) {
	case "nvme":
		return 3
	case "ssd":
		return 2
	case "hdd":
		return 1
	}
	return 0
}

// byStrength orders machines best first for a control-plane role: faster
// disk, then more memory, then ID, so the answer is always the same.
func byStrength(a, b NodeView) int {
	if c := cmp.Compare(diskRank(b.DiskType), diskRank(a.DiskType)); c != 0 {
		return c
	}
	if c := cmp.Compare(b.MemoryBytes, a.MemoryBytes); c != 0 {
		return c
	}
	return cmp.Compare(a.ID, b.ID)
}
