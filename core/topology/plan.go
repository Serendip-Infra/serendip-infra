package topology

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// steps numbers plan steps as they're added.
type steps []resource.PlanStep

func (s *steps) add(a resource.PlanAction, node, why, risk, check string) {
	*s = append(*s, resource.PlanStep{N: len(*s) + 1, Action: a, NodeID: node, Why: why, Risk: risk, Check: check})
}

// PlanHA plans one control-plane member to three, when newNode asks to
// join a cluster of one member and at least one worker (plan decision
// 11): the primary's datastore backed up and converted (unless it's
// already replicated), checked against a snapshot, newNode joined to the
// control plane, and the strongest worker promoted. Between the join and
// the promotion the cluster has two members for minutes: that's step 5's
// stated risk.
func PlanHA(inv Inventory, newNode string) (resource.TopologyPlanSpec, error) {
	n, ok := find(inv.Pending, newNode)
	if !ok {
		return resource.TopologyPlanSpec{}, refuse("%s isn't asking to join", newNode)
	}
	if members := controlPlane(inv.Nodes); len(members) != 1 {
		return resource.TopologyPlanSpec{}, refuse("the HA plan starts from one control-plane member, and the cluster has %d", len(members))
	}
	primary, err := joinedPrimary(inv)
	if err != nil {
		return resource.TopologyPlanSpec{}, err
	}
	if err := allHealthy(inv.Nodes); err != nil {
		return resource.TopologyPlanSpec{}, err
	}
	if why := canLead(n, primary.Address); why != "" {
		return resource.TopologyPlanSpec{}, refuse("%s", why)
	}
	var workers []NodeView
	firstWhy := ""
	for _, w := range inv.Nodes {
		if w.Role == resource.NodeRoleControlPlane {
			continue
		}
		if w.Cordoned {
			// A cordoned machine is usually being drained or retired.
			firstWhy = cmp.Or(firstWhy, w.ID+" is cordoned")
			continue
		}
		if why := canLead(w, primary.Address); why != "" {
			firstWhy = cmp.Or(firstWhy, why)
			continue
		}
		workers = append(workers, w)
	}
	if len(workers) == 0 {
		return resource.TopologyPlanSpec{}, refuse("no joined worker can become the third member: %s", cmp.Or(firstWhy, "no worker has joined"))
	}
	slices.SortFunc(workers, byStrength)
	promote := workers[0]
	if err := CheckEndState(inv, map[string]resource.NodeRole{n.ID: resource.NodeRoleControlPlane, promote.ID: resource.NodeRoleControlPlane}); err != nil {
		return resource.TopologyPlanSpec{}, err
	}

	var s steps
	if inv.Datastore != resource.DatastoreReplicated {
		s.add(resource.PlanSnapshotObjects, "",
			"to prove the conversion keeps every object",
			"none: it only reads",
			"the objects Serendip manages are counted, with their IDs")
		s.add(resource.PlanBackupDatastore, primary.ID,
			"a way back if the conversion fails",
			"the cluster's API is down for the seconds the copy takes; workloads keep running",
			"the backup's files are present and their sizes match")
		s.add(resource.PlanConvertDatastore, primary.ID,
			"a replicated datastore is what lets three members share the cluster's state",
			"the cluster's API restarts; if the conversion fails, the backup restores it (operations.md)",
			"the datastore is replicated with one member, and the machine is Ready")
		s.add(resource.PlanCompareObjects, "",
			"the conversion must keep every object",
			"none: it only reads; a missing object stops the plan here, with the backup's path",
			"every object counted before the conversion is present")
		s.add(resource.PlanRefreshWatchers, "",
			"the new datastore numbers its changes below the old one, so whatever ran through the conversion watches from a number not reached yet and misses every change (a new Service isn't found)",
			"every workload restarts once, the cluster's system first, through its own rollout; a single-instance one is briefly down; each other machine's cluster service restarts (workloads keep running)",
			"each other machine Ready again, every workload back at its replicas with no pod from before the conversion, and a Service made now resolves (checked where this server can ask the cluster's DNS)")
	}
	s.add(resource.PlanJoinControlPlane, n.ID,
		"the second of three members",
		"until the next step finishes, the cluster has two members and stops if either is lost (minutes)",
		"the machine is Ready and the cluster shows two members")
	s.add(resource.PlanPromote, promote.ID,
		fmt.Sprintf("the third member, on the joined worker best suited to it (%s, %s of memory)", orUnknown(promote.DiskType), gb(promote.MemoryBytes)),
		"its pods move to other machines while it rejoins; the cluster has two members until it's back",
		"the machine is Ready again as a control-plane member, and the cluster shows three members")
	s.add(resource.PlanFinalCheck, "",
		"the end state",
		"none: it only reads",
		"three members, every machine Ready, every Component's Deployment as before")
	return resource.TopologyPlanSpec{Goal: resource.PlanGoalHA, Steps: s, InventoryVersion: inv.Version}, nil
}

// PlanAdd plans newNode joining the control plane when the count is
// even, which makes it odd again.
func PlanAdd(inv Inventory, newNode string) (resource.TopologyPlanSpec, error) {
	n, ok := find(inv.Pending, newNode)
	if !ok {
		return resource.TopologyPlanSpec{}, refuse("%s isn't asking to join", newNode)
	}
	members := controlPlane(inv.Nodes)
	if len(members)%2 == 1 {
		return resource.TopologyPlanSpec{}, ErrNothingToPlan
	}
	if err := allHealthy(inv.Nodes); err != nil {
		return resource.TopologyPlanSpec{}, err
	}
	if err := CheckEndState(inv, map[string]resource.NodeRole{n.ID: resource.NodeRoleControlPlane}); err != nil {
		return resource.TopologyPlanSpec{}, err
	}
	var s steps
	s.add(resource.PlanJoinControlPlane, n.ID,
		fmt.Sprintf("%d members survive no more failures than %s; one more makes an odd count", len(members), MemberCount(len(members)-1)),
		"none beyond the join itself: the cluster keeps its members while this one joins",
		fmt.Sprintf("the machine is Ready and the cluster shows %d members", len(members)+1))
	s.add(resource.PlanFinalCheck, "",
		"the end state",
		"none: it only reads",
		fmt.Sprintf("%d members, every machine Ready", len(members)+1))
	return resource.TopologyPlanSpec{Goal: resource.PlanGoalOddMembers, Steps: s, InventoryVersion: inv.Version}, nil
}

// PlanDown plans the cluster back to an odd count after removing leaves
// it even (empty removing: the cluster as it is). It demotes one member,
// an unhealthy one first, else the weakest. The primary is never demoted
// or removed. Unlike the plans that add members, it doesn't require every
// machine healthy: shrinking is how a cluster recovers from a lost one.
func PlanDown(inv Inventory, removing string) (resource.TopologyPlanSpec, error) {
	remaining := inv.Nodes
	if removing != "" {
		n, ok := find(inv.Nodes, removing)
		if !ok {
			return resource.TopologyPlanSpec{}, refuse("%s isn't a joined machine", removing)
		}
		if n.Primary {
			return resource.TopologyPlanSpec{}, refuse("the primary can't be removed: it runs Serendip's control plane")
		}
		remaining = slices.DeleteFunc(slices.Clone(inv.Nodes), func(v NodeView) bool { return v.ID == removing })
	}
	members := controlPlane(remaining)
	if len(members) == 0 {
		return resource.TopologyPlanSpec{}, refuse("no control-plane member would be left")
	}
	if len(members)%2 == 1 {
		return resource.TopologyPlanSpec{}, ErrNothingToPlan
	}
	var candidates []NodeView
	for _, m := range members {
		if !m.Primary {
			candidates = append(candidates, m)
		}
	}
	if len(candidates) == 0 {
		return resource.TopologyPlanSpec{}, refuse("no member but the primary to demote")
	}
	slices.SortFunc(candidates, func(a, b NodeView) int {
		if a.Healthy != b.Healthy {
			if !a.Healthy {
				return -1
			}
			return 1
		}
		return byStrength(b, a)
	})
	d := candidates[0]
	left := len(members) - 1
	var s steps
	s.add(resource.PlanDemote, d.ID,
		fmt.Sprintf("%d members survive no more failures than %s; demoting one makes an odd count", len(members), MemberCount(left)),
		"its pods move to other machines while it rejoins as a worker",
		"the machine is Ready as a worker, and the cluster shows "+MemberCount(left))
	s.add(resource.PlanFinalCheck, "",
		"the end state",
		"none: it only reads",
		MemberCount(left)+", every machine Ready")
	return resource.TopologyPlanSpec{Goal: resource.PlanGoalOddMembers, Steps: s, InventoryVersion: inv.Version}, nil
}

// CheckEndState refuses a planned set of roles the cluster shouldn't end
// in (plan decision 11): an even or zero count of control-plane members,
// a primary that isn't one, or a member that can't lead (memory, or
// another subnet than the primary's). roles overrides the joined
// machines' roles and gives the roles of machines asking to join; one
// asking without a role here isn't counted.
//
// It doesn't judge health: the plans that call it refuse an unhealthy
// cluster themselves (allHealthy), since shrinking is how a lost member
// is recovered from.
func CheckEndState(inv Inventory, roles map[string]resource.NodeRole) error {
	for _, p := range inv.Pending {
		if _, ok := find(inv.Nodes, p.ID); ok {
			return refuse("%s is both joined and asking to join", p.ID)
		}
	}
	all := append(slices.Clone(inv.Nodes), inv.Pending...)
	for _, id := range slices.Sorted(maps.Keys(roles)) {
		r := roles[id]
		if _, ok := find(all, id); !ok {
			return refuse("%s isn't a machine of this cluster", id)
		}
		if !r.Valid() {
			return refuse("%q isn't a role", r)
		}
	}
	primary, err := joinedPrimary(inv)
	if err != nil {
		return err
	}
	var members []NodeView
	for i, n := range all {
		role := n.Role
		if i >= len(inv.Nodes) {
			role = ""
		}
		if r, ok := roles[n.ID]; ok {
			role = r
		}
		if n.Primary && role != resource.NodeRoleControlPlane {
			return refuse("the primary stays a control-plane member")
		}
		if role == resource.NodeRoleControlPlane {
			members = append(members, n)
		}
	}
	if len(members)%2 == 0 {
		return refuse("%d control-plane members survive no more failures than %d, and add a machine whose loss stops the cluster: plan an odd number",
			len(members), len(members)-1)
	}
	for _, m := range members {
		if m.Primary {
			continue
		}
		if why := canLead(m, primary.Address); why != "" {
			return refuse("%s", why)
		}
	}
	return nil
}

// Consequence says, for an approval's preview, what removing a machine
// does to the control plane (criterion 21). Empty for an unknown machine.
func Consequence(inv Inventory, removing string) string {
	n, ok := find(inv.Nodes, removing)
	if !ok {
		return ""
	}
	if n.Role != resource.NodeRoleControlPlane {
		return fmt.Sprintf("%s is a worker: the control plane is unchanged", n.ID)
	}
	left := len(controlPlane(inv.Nodes)) - 1
	if left%2 == 0 {
		return fmt.Sprintf("removing %s leaves %d control-plane members, which survive the loss of %d: the cluster stops if any one is lost. "+
			"Afterwards the planner proposes adding a machine or going back to one", n.ID, left, FaultTolerance(left))
	}
	return fmt.Sprintf("removing %s leaves %d control-plane members, which survive the loss of %d", n.ID, left, FaultTolerance(left))
}

func find(ns []NodeView, id string) (NodeView, bool) {
	for _, n := range ns {
		if n.ID == id {
			return n, true
		}
	}
	return NodeView{}, false
}

func joinedPrimary(inv Inventory) (NodeView, error) {
	p, ok := primaryOf(inv.Nodes)
	if !ok {
		return NodeView{}, refuse("no primary has joined: adopt it first")
	}
	return p, nil
}

func allHealthy(ns []NodeView) error {
	for _, n := range ns {
		if !n.Healthy {
			return refuse("%s is unhealthy: fix it before changing the control plane", n.ID)
		}
	}
	return nil
}

// PlanRemoveBundledIngress plans the cluster's bundled ingress controller
// away (spec 037 plan decision 4): the objects counted, the gateway
// definitions claimed so the controller's uninstall keeps them, the
// controller turned off on each control-plane member in turn (the primary
// last, so its API restarts once the others are back), then the objects
// compared and the uninstall checked. ErrNothingToPlan when it isn't
// present.
func PlanRemoveBundledIngress(inv Inventory) (resource.TopologyPlanSpec, error) {
	if !inv.BundledIngress {
		return resource.TopologyPlanSpec{}, ErrNothingToPlan
	}
	primary, err := joinedPrimary(inv)
	if err != nil {
		return resource.TopologyPlanSpec{}, err
	}
	members := controlPlane(inv.Nodes)
	if err := allHealthy(members); err != nil {
		return resource.TopologyPlanSpec{}, err
	}
	others := slices.DeleteFunc(slices.Clone(members), func(m NodeView) bool { return m.ID == primary.ID })
	slices.SortFunc(others, func(a, b NodeView) int { return cmp.Compare(a.ID, b.ID) })

	var s steps
	s.add(resource.PlanSnapshotObjects, "",
		"to prove the removal keeps every object Serendip manages, the gateway definitions included",
		"none: it only reads",
		"the objects Serendip manages are counted, with their IDs")
	s.add(resource.PlanClaimDefinitions, "",
		"the bundled controller's install also owns the gateway definitions; its uninstall must keep them",
		"none to workloads: it only changes the definitions' ownership marks",
		"every gateway definition is marked to be kept and no longer claimed by the bundled controller's install")
	for _, m := range append(others, primary) {
		risk := "the machine's cluster service restarts (about a minute); its workloads keep running"
		if m.ID == primary.ID {
			risk = "the cluster's API restarts with the primary's service (about a minute); workloads keep running. " +
				"The bundled controller's uninstall starts here: its own resource definitions, and anything made from them, are deleted"
		}
		s.add(resource.PlanDisableBundledIngress, m.ID,
			"the bundled controller is a cluster setting; every member must turn it off",
			risk,
			"the machine is Ready again, and its reported settings turn the bundled controller off")
	}
	s.add(resource.PlanCompareObjects, "",
		"the removal must keep every object, the gateway definitions included",
		"none: it only reads; a missing object stops the plan here, naming it",
		"every object counted before is present, with the same ID")
	s.add(resource.PlanFinalCheck, "",
		"the end state",
		"none: it only reads",
		"no part of the bundled controller left, the gateway definitions Serendip's alone, every member's settings alike, every machine Ready")
	return resource.TopologyPlanSpec{Goal: resource.PlanGoalRemoveBundledIngress, Steps: s, InventoryVersion: inv.Version}, nil
}

// PlanReplicatedStorage plans each machine that isn't set up for the
// installed replicated storage package (spec 032 T016): one step each, in
// UnpreparedStorage's order, the healthy ones only, since a lost machine
// would stop the plan for the others. ErrNothingToPlan when there's none. A cluster with more than
// a plan's steps gets the rest in the next plan.
func PlanReplicatedStorage(inv Inventory) (resource.TopologyPlanSpec, error) {
	ids := slices.DeleteFunc(slices.Clone(inv.UnpreparedStorage), func(id string) bool {
		return !slices.ContainsFunc(inv.Nodes, func(n NodeView) bool { return n.ID == id && n.Healthy })
	})
	if len(ids) == 0 {
		return resource.TopologyPlanSpec{}, ErrNothingToPlan
	}
	var s steps
	for _, id := range ids[:min(len(ids), resource.MaxPlanSteps)] {
		s.add(resource.PlanPrepareReplicatedStorage, id,
			"replicated storage is installed, and can't serve volumes on a machine that isn't set up for it",
			"none to workloads: it starts a storage service, loads its kernel module, writes two settings files, and has the machine's multi-path disk service, where it runs, read its settings again",
			"the machine's agent reports it prepared")
	}
	return resource.TopologyPlanSpec{Goal: resource.PlanGoalReplicatedStorage, Steps: s, InventoryVersion: inv.Version}, nil
}
