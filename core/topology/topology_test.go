package topology_test

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/topology"
)

const gib = int64(1) << 30

var primaryNet = netip.MustParsePrefix("10.10.0.2/24")

func goodCandidate() topology.Candidate {
	return topology.Candidate{
		Report: resource.NodeReport{OS: "linux", InitSystem: "systemd", Arch: "amd64", Kernel: "6.8.0-1015-gcp",
			Addresses: []string{"10.10.0.4/24"}, FreeDiskBytes: 40 * gib, ReachesPrimary: map[string]bool{"10.10.0.4": true}},
		MemoryBytes: 8 * gib,
	}
}

var req = topology.Requirements{MinKernel: "5.10"}

func blocking(fs []resource.CompatibilityFinding) []string {
	var out []string
	for _, f := range fs {
		if f.Blocking {
			out = append(out, f.Code)
		}
	}
	return out
}

func TestCompatibility(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*topology.Candidate)
		want []string // blocking codes
	}{
		{name: "compatible", mod: func(*topology.Candidate) {}},
		{name: "arm64 by uname", mod: func(c *topology.Candidate) { c.Report.Arch = "aarch64" }},
		{name: "not Linux", mod: func(c *topology.Candidate) { c.Report.OS = "windows" }, want: []string{topology.CodeOS}},
		{name: "no systemd", mod: func(c *topology.Candidate) { c.Report.InitSystem = "openrc" }, want: []string{topology.CodeInitSystem}},
		{name: "32-bit", mod: func(c *topology.Candidate) { c.Report.Arch = "i686" }, want: []string{topology.CodeArch}},
		{name: "too little memory", mod: func(c *topology.Candidate) { c.MemoryBytes = gib }, want: []string{topology.CodeMemory}},
		{name: "worker memory asked as control plane", mod: func(c *topology.Candidate) {
			c.MemoryBytes = 3 * gib
			c.Role = resource.NodeRoleControlPlane
		}, want: []string{topology.CodeMemory}},
		{name: "worker memory, role undecided", mod: func(c *topology.Candidate) { c.MemoryBytes = 3 * gib }},
		// A 4 GB machine's kernel reports about 3.8 GiB (T026, e2-medium).
		{name: "a 4 GB machine as control plane", mod: func(c *topology.Candidate) {
			c.MemoryBytes = 3900 << 20
			c.Role = resource.NodeRoleControlPlane
		}},
		{name: "under a 4 GB machine as control plane", mod: func(c *topology.Candidate) {
			c.MemoryBytes = 3584<<20 - 1 // an eighth under 4 GiB, less a byte
			c.Role = resource.NodeRoleControlPlane
		}, want: []string{topology.CodeMemory}},
		{name: "exactly an eighth under 4 GiB as control plane", mod: func(c *topology.Candidate) {
			c.MemoryBytes = 3584 << 20
			c.Role = resource.NodeRoleControlPlane
		}},
		{name: "a 2 GB machine as a worker", mod: func(c *topology.Candidate) { c.MemoryBytes = 1900 << 20 }},
		{name: "small disk", mod: func(c *topology.Candidate) { c.Report.FreeDiskBytes = 10 * gib }, want: []string{topology.CodeDisk}},
		{name: "old kernel", mod: func(c *topology.Candidate) { c.Report.Kernel = "5.4.0-150-generic" }, want: []string{topology.CodeKernel}},
		{name: "unreadable kernel", mod: func(c *topology.Candidate) { c.Report.Kernel = "" }, want: []string{topology.CodeKernel}},
		{name: "already runs a cluster", mod: func(c *topology.Candidate) { c.Report.ClusterInstalled = true }, want: []string{topology.CodeClusterInstalled}},
		{name: "can't reach the primary", mod: func(c *topology.Candidate) { c.Report.ReachesPrimary = map[string]bool{"10.10.0.4": false} },
			want: []string{topology.CodeReachesPrimary}},
		{name: "chosen address unreachable", mod: func(c *topology.Candidate) {
			c.Report.ReachesPrimary = map[string]bool{"10.10.0.4": true, "192.168.9.4": false}
			c.Address = netip.MustParseAddr("192.168.9.4")
		}, want: []string{topology.CodeReachesPrimary}},
		{name: "chosen address in IPv6 form", mod: func(c *topology.Candidate) {
			c.Address = netip.MustParseAddr("::ffff:10.10.0.4")
		}},
		{name: "chosen address never checked", mod: func(c *topology.Candidate) {
			c.Address = netip.MustParseAddr("10.10.0.7")
		}, want: []string{topology.CodeReachesPrimary}},
		{name: "control plane on another subnet", mod: func(c *topology.Candidate) {
			c.Report.Addresses = []string{"192.168.9.4/24"}
			c.Report.ReachesPrimary = map[string]bool{"192.168.9.4": true}
			c.Role = resource.NodeRoleControlPlane
		}, want: []string{topology.CodeSubnet}},
		{name: "worker on another subnet", mod: func(c *topology.Candidate) {
			c.Report.Addresses = []string{"192.168.9.4/24"}
			c.Report.ReachesPrimary = map[string]bool{"192.168.9.4": true}
		}},
		{name: "adopting a member", mod: func(c *topology.Candidate) {
			c.Report.ClusterInstalled = true
			c.Report.FreeDiskBytes = gib
			c.Report.ReachesPrimary = nil
			c.Adopting = true
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := goodCandidate()
			tt.mod(&c)
			fs := topology.Compatibility(c, primaryNet, req)
			if got := blocking(fs); !slices.Equal(got, tt.want) {
				t.Errorf("blocking = %v, want %v\n%+v", got, tt.want, fs)
			}
			if topology.Compatible(fs) != (len(tt.want) == 0) {
				t.Errorf("Compatible = %v", topology.Compatible(fs))
			}
			for _, f := range fs {
				if f.Message == "" || f.Code == "" {
					t.Errorf("finding %+v lacks a code or message", f)
				}
			}
		})
	}
}

func TestCompatibilityNotes(t *testing.T) {
	c := goodCandidate()
	c.MemoryBytes = 3 * gib
	c.Report.Addresses = []string{"192.168.9.4/24"}
	for _, f := range topology.Compatibility(c, primaryNet, req) {
		switch f.Code {
		case topology.CodeMemory:
			if !f.OK || !strings.Contains(f.Message, "enough for a worker") {
				t.Errorf("memory note %+v", f)
			}
		case topology.CodeSubnet:
			if f.OK || f.Blocking || !strings.Contains(f.Message, "worker only") {
				t.Errorf("subnet note %+v", f)
			}
		}
	}
}

func TestParseAddress(t *testing.T) {
	p, err := topology.ParseAddress("10.10.0.4/24")
	if err != nil || p.Bits() != 24 {
		t.Errorf("prefix = %v, %v", p, err)
	}
	p, err = topology.ParseAddress("fd00::4")
	if err != nil || p.Bits() != 128 {
		t.Errorf("bare v6 = %v, %v", p, err)
	}
	p, err = topology.ParseAddress("::ffff:10.10.0.4/120")
	if err != nil || p != netip.MustParsePrefix("10.10.0.4/24") {
		t.Errorf("4in6 = %v, %v; want 10.10.0.4/24", p, err)
	}
	p, err = topology.ParseAddress("::ffff:10.10.0.4")
	if err != nil || p != netip.MustParsePrefix("10.10.0.4/32") {
		t.Errorf("bare 4in6 = %v, %v; want 10.10.0.4/32", p, err)
	}
	if _, err := topology.ParseAddress("node-2"); err == nil {
		t.Error("a hostname parsed")
	}
}

func node(id string, role resource.NodeRole, addr string, memGB int64, disk string) topology.NodeView {
	return topology.NodeView{ID: id, Role: role, Healthy: true, MemoryBytes: memGB * gib, DiskType: disk, Address: netip.MustParsePrefix(addr)}
}

func primaryNode() topology.NodeView {
	n := node("l480", resource.NodeRoleControlPlane, "10.10.0.2/24", 8, "ssd")
	n.Primary = true
	return n
}

func oneNode() topology.Inventory {
	return topology.Inventory{Nodes: []topology.NodeView{primaryNode()}, Datastore: resource.DatastoreEmbedded, Version: "inv-1"}
}

func twoNodes() topology.Inventory {
	inv := oneNode()
	inv.Nodes = append(inv.Nodes, node("n2", resource.NodeRoleWorker, "10.10.0.3/24", 8, "nvme"))
	return inv
}

func threeMembers() topology.Inventory {
	inv := oneNode()
	inv.Datastore = resource.DatastoreReplicated
	inv.Nodes = append(inv.Nodes,
		node("n2", resource.NodeRoleControlPlane, "10.10.0.3/24", 8, "nvme"),
		node("n3", resource.NodeRoleControlPlane, "10.10.0.4/24", 4, "hdd"))
	return inv
}

func TestRecommendSecondNodeIsWorker(t *testing.T) { // criterion 8
	inv := oneNode()
	inv.Pending = []topology.NodeView{node("n2", "", "10.10.0.3/24", 8, "ssd")}
	recs := topology.Recommend(inv)
	if len(recs) != 1 || recs[0].Role != resource.NodeRoleWorker || recs[0].Plan != nil {
		t.Fatalf("recommendation = %+v", recs)
	}
	if !strings.Contains(strings.Join(recs[0].Reasons, " "), "two control-plane members are worse than one") {
		t.Errorf("reasons %q don't say why", recs[0].Reasons)
	}
}

func TestRecommendThirdNodeHAPlan(t *testing.T) { // criterion 9
	inv := twoNodes()
	inv.Pending = []topology.NodeView{node("n3", "", "10.10.0.4/24", 4, "ssd")}
	recs := topology.Recommend(inv)
	if len(recs) != 1 {
		t.Fatalf("recommendations = %+v", recs)
	}
	r := recs[0]
	if r.Role != resource.NodeRoleControlPlane || r.Alternative != resource.NodeRoleWorker || r.Plan == nil {
		t.Fatalf("recommendation = %+v: want control plane, the HA plan, and worker only offered", r)
	}
	want := []resource.PlanAction{resource.PlanSnapshotObjects, resource.PlanBackupDatastore, resource.PlanConvertDatastore,
		resource.PlanCompareObjects, resource.PlanRefreshWatchers, resource.PlanJoinControlPlane, resource.PlanPromote, resource.PlanFinalCheck}
	var got []resource.PlanAction
	for i, s := range r.Plan.Steps {
		got = append(got, s.Action)
		if s.N != i+1 || s.Why == "" || s.Risk == "" || s.Check == "" {
			t.Errorf("step %+v lacks its number, why, risk or check", s)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("steps %v, want %v", got, want)
	}
	s := r.Plan.Steps
	if s[1].NodeID != "l480" || s[2].NodeID != "l480" || s[4].NodeID != "" || s[5].NodeID != "n3" || s[6].NodeID != "n2" {
		t.Errorf("steps on the wrong machines: %+v", s)
	}
	if r.Plan.Goal != resource.PlanGoalHA || r.Plan.InventoryVersion != "inv-1" {
		t.Errorf("plan %+v", r.Plan)
	}
	if err := resource.ValidateTopologyPlan(resource.Metadata{}, *r.Plan); err != nil {
		t.Errorf("the plan doesn't validate: %v", err)
	}
}

func TestPlanHAPromotesTheStrongestWorker(t *testing.T) {
	inv := twoNodes()
	inv.Nodes = append(inv.Nodes, node("n0", resource.NodeRoleWorker, "10.10.0.9/24", 16, "hdd"),
		node("nx", resource.NodeRoleWorker, "192.168.9.9/24", 32, "nvme"))
	inv.Pending = []topology.NodeView{node("n4", "", "10.10.0.4/24", 4, "ssd")}
	plan, err := topology.PlanHA(inv, "n4")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range plan.Steps {
		if s.Action == resource.PlanPromote && s.NodeID != "n2" {
			t.Errorf("promoted %s, want n2 (NVMe on the primary's subnet; nx is on another)", s.NodeID)
		}
	}
}

func TestPlanHAOnAReplicatedDatastore(t *testing.T) {
	inv := twoNodes()
	inv.Datastore = resource.DatastoreReplicated
	inv.Pending = []topology.NodeView{node("n3", "", "10.10.0.4/24", 4, "ssd")}
	plan, err := topology.PlanHA(inv, "n3")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Steps) != 3 || plan.Steps[0].Action != resource.PlanJoinControlPlane || plan.Steps[0].N != 1 {
		t.Errorf("steps %+v: no backup or conversion on a replicated datastore", plan.Steps)
	}
}

func TestPlanHARefusals(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*topology.Inventory)
		want string
	}{
		{name: "new machine on another subnet", mod: func(inv *topology.Inventory) { inv.Pending[0].Address = netip.MustParsePrefix("192.168.9.4/24") },
			want: "subnet"},
		{name: "new machine too small", mod: func(inv *topology.Inventory) { inv.Pending[0].MemoryBytes = 2 * gib }, want: "memory"},
		{name: "worker on another subnet", mod: func(inv *topology.Inventory) { inv.Nodes[1].Address = netip.MustParsePrefix("192.168.9.3/24") },
			want: "no joined worker can become the third member"},
		{name: "a machine unhealthy", mod: func(inv *topology.Inventory) { inv.Nodes[1].Healthy = false }, want: "unhealthy"},
		{name: "not asking", mod: func(inv *topology.Inventory) { inv.Pending = nil }, want: "isn't asking"},
		{name: "the only worker cordoned", mod: func(inv *topology.Inventory) { inv.Nodes[1].Cordoned = true }, want: "cordoned"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inv := twoNodes()
			inv.Pending = []topology.NodeView{node("n3", "", "10.10.0.4/24", 4, "ssd")}
			tt.mod(&inv)
			_, err := topology.PlanHA(inv, "n3")
			if !errors.Is(err, topology.ErrRefused) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want a refusal about %q", err, tt.want)
			}
		})
	}
}

// T028 F8: once the datastore is replicated the plan has no conversion,
// and the recommendation doesn't promise one.
func TestRecommendThirdNodeReplicatedSaysNoConversion(t *testing.T) {
	inv := twoNodes()
	inv.Pending = []topology.NodeView{node("n3", "", "10.10.0.4/24", 4, "ssd")}
	why := strings.Join(topology.Recommend(inv)[0].Reasons, " ")
	if !strings.Contains(why, "converts the primary's datastore") {
		t.Fatalf("embedded: %q", why)
	}
	inv.Datastore = resource.DatastoreReplicated
	recs := topology.Recommend(inv)
	if len(recs) != 1 || recs[0].Plan == nil {
		t.Fatalf("recommendations = %+v", recs)
	}
	if why := strings.Join(recs[0].Reasons, " "); strings.Contains(why, "converts") || !strings.Contains(why, "joins this machine") {
		t.Errorf("replicated: %q", why)
	}
	if topology.MemberCount(1) != "1 member" || topology.MemberCount(3) != "3 members" {
		t.Error("MemberCount")
	}
}

func TestRecommendThirdNodeWorkerWhenHACantBePlanned(t *testing.T) {
	inv := twoNodes()
	inv.Pending = []topology.NodeView{node("n3", "", "192.168.9.4/24", 8, "ssd")}
	r := topology.Recommend(inv)[0]
	if r.Role != resource.NodeRoleWorker || r.Plan != nil || !strings.Contains(strings.Join(r.Reasons, " "), "subnet") {
		t.Errorf("recommendation = %+v", r)
	}
}

func TestRecommendFourthNodeIsWorker(t *testing.T) { // criterion 12
	inv := threeMembers()
	inv.Pending = []topology.NodeView{node("n4", "", "10.10.0.5/24", 16, "nvme")}
	r := topology.Recommend(inv)[0]
	if r.Role != resource.NodeRoleWorker || r.Plan != nil || !strings.Contains(r.Reasons[0], "already has 3 members") {
		t.Errorf("recommendation = %+v", r)
	}
}

func TestRecommendInOrder(t *testing.T) {
	// The 3rd machine gets the HA plan; the 4th is then answered as for
	// three members.
	inv := twoNodes()
	inv.Pending = []topology.NodeView{node("n3", "", "10.10.0.4/24", 4, "ssd"), node("n4", "", "10.10.0.5/24", 8, "ssd")}
	recs := topology.Recommend(inv)
	if len(recs) != 2 || recs[0].Role != resource.NodeRoleControlPlane || recs[1].Role != resource.NodeRoleWorker {
		t.Fatalf("recommendations = %+v", recs)
	}
}

func TestRecommendEvenCountGetsAMember(t *testing.T) {
	inv := threeMembers()
	inv.Nodes = inv.Nodes[:2] // n3 was removed: two members
	inv.Pending = []topology.NodeView{node("n4", "", "10.10.0.5/24", 8, "ssd")}
	r := topology.Recommend(inv)[0]
	if r.Role != resource.NodeRoleControlPlane || r.Plan == nil || r.Plan.Goal != resource.PlanGoalOddMembers {
		t.Fatalf("recommendation = %+v", r)
	}
	if r.Plan.Steps[0].Action != resource.PlanJoinControlPlane || r.Plan.Steps[0].NodeID != "n4" {
		t.Errorf("steps %+v", r.Plan.Steps)
	}
}

func TestCheckEndState(t *testing.T) { // criterion 13
	cp, w := resource.NodeRoleControlPlane, resource.NodeRoleWorker
	tests := []struct {
		name  string
		inv   topology.Inventory
		roles map[string]resource.NodeRole
		want  string
	}{
		{name: "one member", inv: twoNodes()},
		{name: "three members", inv: threeMembers()},
		{name: "two members", inv: twoNodes(), roles: map[string]resource.NodeRole{"n2": cp}, want: "2 control-plane members"},
		{name: "four members", inv: func() topology.Inventory {
			i := threeMembers()
			i.Pending = []topology.NodeView{node("n4", "", "10.10.0.5/24", 8, "ssd")}
			return i
		}(), roles: map[string]resource.NodeRole{"n4": cp}, want: "4 control-plane members"},
		{name: "primary demoted", inv: threeMembers(), roles: map[string]resource.NodeRole{"l480": w, "n3": w}, want: "primary"},
		{name: "member on another subnet", inv: func() topology.Inventory {
			i := twoNodes()
			i.Pending = []topology.NodeView{node("n3", "", "192.168.9.4/24", 8, "ssd")}
			return i
		}(), roles: map[string]resource.NodeRole{"n2": cp, "n3": cp}, want: "subnet"},
		{name: "unknown machine", inv: twoNodes(), roles: map[string]resource.NodeRole{"zz": cp}, want: "isn't a machine"},
		{name: "joined and pending", inv: func() topology.Inventory {
			i := twoNodes()
			i.Pending = []topology.NodeView{node("n2", "", "10.10.0.3/24", 8, "ssd")}
			return i
		}(), roles: map[string]resource.NodeRole{"n2": cp}, want: "both joined and asking"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := topology.CheckEndState(tt.inv, tt.roles)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if !errors.Is(err, topology.ErrRefused) || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want a refusal about %q", err, tt.want)
			}
		})
	}
}

func TestPlanDown(t *testing.T) { // criterion 21
	inv := threeMembers()
	if c := topology.Consequence(inv, "n2"); !strings.Contains(c, "leaves 2 control-plane members") || !strings.Contains(c, "going back to one") {
		t.Errorf("consequence %q", c)
	}
	plan, err := topology.PlanDown(inv, "n2")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Goal != resource.PlanGoalOddMembers || len(plan.Steps) != 2 || plan.Steps[0].Action != resource.PlanDemote || plan.Steps[0].NodeID != "n3" {
		t.Errorf("plan %+v: want n3 demoted", plan)
	}
	if err := resource.ValidateTopologyPlan(resource.Metadata{}, plan); err != nil {
		t.Errorf("the plan doesn't validate: %v", err)
	}
	// Four members: an unhealthy one is demoted first, however strong.
	inv.Nodes[1].Healthy = false
	inv.Nodes = append(inv.Nodes, node("n4", resource.NodeRoleControlPlane, "10.10.0.5/24", 4, "hdd"))
	plan, err = topology.PlanDown(inv, "")
	if err != nil || plan.Steps[0].NodeID != "n2" {
		t.Errorf("plan %+v, %v: want the unhealthy n2 demoted", plan.Steps, err)
	}
}

func TestPlanDownRefusals(t *testing.T) {
	if _, err := topology.PlanDown(threeMembers(), "l480"); !errors.Is(err, topology.ErrRefused) || !strings.Contains(err.Error(), "primary") {
		t.Errorf("removing the primary: %v", err)
	}
	if _, err := topology.PlanDown(threeMembers(), ""); !errors.Is(err, topology.ErrNothingToPlan) {
		t.Errorf("three members: %v, want nothing to plan", err)
	}
	inv := twoNodes()
	if _, err := topology.PlanDown(inv, "n2"); !errors.Is(err, topology.ErrNothingToPlan) {
		t.Errorf("removing a worker: %v, want nothing to plan", err)
	}
	if c := topology.Consequence(inv, "n2"); !strings.Contains(c, "worker") {
		t.Errorf("consequence %q", c)
	}
	// A primary that isn't a member (an inconsistent inventory): nothing
	// would be left, and the refusal says so.
	inv = twoNodes()
	inv.Nodes[0].Role = resource.NodeRoleWorker
	if _, err := topology.PlanDown(inv, ""); !errors.Is(err, topology.ErrRefused) || !strings.Contains(err.Error(), "no control-plane member would be left") {
		t.Errorf("no members: %v", err)
	}
}

func TestFaultTolerance(t *testing.T) {
	for members, want := range map[int]int{0: 0, 1: 0, 2: 0, 3: 1, 4: 1, 5: 2} {
		if got := topology.FaultTolerance(members); got != want {
			t.Errorf("FaultTolerance(%d) = %d, want %d", members, got, want)
		}
	}
}

// TestHostPrefixesOnCloudNetworks: a cloud VM's address is a /32 that
// says nothing about its subnet (spec 031 T026, Google Cloud). The
// subnet check can't be made, so it doesn't block, and says why; the
// HA plan is still offered.
func TestHostPrefixesOnCloudNetworks(t *testing.T) {
	host := netip.MustParsePrefix("10.20.0.2/32")
	c := goodCandidate()
	c.Report.Addresses = []string{"10.20.0.4/32"}
	c.Report.ReachesPrimary = map[string]bool{"10.20.0.4": true}
	c.Role = resource.NodeRoleControlPlane
	fs := topology.Compatibility(c, host, req)
	if !topology.Compatible(fs) {
		t.Fatalf("blocked on a /32 primary: %+v", fs)
	}
	found := false
	for _, f := range fs {
		if f.Code == topology.CodeSubnet {
			found = f.OK && strings.Contains(f.Message, "can't be checked")
		}
	}
	if !found {
		t.Errorf("no subnet finding saying it can't be checked: %+v", fs)
	}

	inv := oneNode()
	inv.Nodes[0].Address = host
	inv.Nodes = append(inv.Nodes, node("n2", resource.NodeRoleWorker, "10.20.0.3/32", 4, "ssd"))
	inv.Pending = []topology.NodeView{node("n3", "", "10.20.0.4/32", 4, "ssd")}
	if _, err := topology.PlanHA(inv, "n3"); err != nil {
		t.Errorf("PlanHA on /32 addresses: %v", err)
	}
}

func stepList(spec resource.TopologyPlanSpec) string {
	var out []string
	for _, s := range spec.Steps {
		out = append(out, strings.TrimSpace(string(s.Action)+" "+s.NodeID))
	}
	return strings.Join(out, ", ")
}

// Spec 037: one step per control-plane member, the primary last; workers
// have no step.
func TestPlanRemoveBundledIngress(t *testing.T) {
	tests := []struct {
		name string
		inv  topology.Inventory
		want string
	}{
		{name: "one machine", inv: oneNode(),
			want: "snapshotObjects, claimDefinitions, disableBundledIngress l480, compareObjects, finalCheck"},
		{name: "a worker has no step", inv: twoNodes(),
			want: "snapshotObjects, claimDefinitions, disableBundledIngress l480, compareObjects, finalCheck"},
		{name: "three members, the primary last", inv: func() topology.Inventory {
			inv := threeMembers()
			inv.Nodes = append(inv.Nodes, node("a-worker", resource.NodeRoleWorker, "10.10.0.5/24", 8, "ssd"))
			// The primary listed in the middle: order is by role, then ID.
			inv.Nodes[0], inv.Nodes[1] = inv.Nodes[1], inv.Nodes[0]
			return inv
		}(),
			want: "snapshotObjects, claimDefinitions, disableBundledIngress n2, disableBundledIngress n3, disableBundledIngress l480, compareObjects, finalCheck"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.inv.BundledIngress = true
			spec, err := topology.PlanRemoveBundledIngress(tt.inv)
			if err != nil {
				t.Fatal(err)
			}
			if got := stepList(spec); got != tt.want {
				t.Errorf("steps\n got %s\nwant %s", got, tt.want)
			}
			if spec.Goal != resource.PlanGoalRemoveBundledIngress || spec.InventoryVersion != tt.inv.Version {
				t.Errorf("goal %s, version %s", spec.Goal, spec.InventoryVersion)
			}
			if err := resource.ValidateTopologyPlan(resource.Metadata{Name: "p"}, spec); err != nil {
				t.Errorf("invalid: %v", err)
			}
		})
	}
}

func TestPlanRemoveBundledIngressRefusals(t *testing.T) {
	if _, err := topology.PlanRemoveBundledIngress(oneNode()); !errors.Is(err, topology.ErrNothingToPlan) {
		t.Errorf("absent: %v", err)
	}
	inv := threeMembers()
	inv.BundledIngress = true
	inv.Nodes[2].Healthy = false
	if _, err := topology.PlanRemoveBundledIngress(inv); !errors.Is(err, topology.ErrRefused) || !strings.Contains(err.Error(), "n3") {
		t.Errorf("an unhealthy member: %v", err)
	}
	// An unhealthy worker doesn't matter: it has no step.
	inv = twoNodes()
	inv.BundledIngress = true
	inv.Nodes[1].Healthy = false
	if _, err := topology.PlanRemoveBundledIngress(inv); err != nil {
		t.Errorf("an unhealthy worker: %v", err)
	}
	inv = topology.Inventory{Nodes: []topology.NodeView{node("n2", resource.NodeRoleControlPlane, "10.10.0.3/24", 8, "ssd")}, BundledIngress: true}
	if _, err := topology.PlanRemoveBundledIngress(inv); !errors.Is(err, topology.ErrRefused) {
		t.Errorf("no primary: %v", err)
	}
}

// Spec 032 T016: one step per healthy machine that isn't prepared, in the
// order given.
func TestPlanReplicatedStorage(t *testing.T) {
	inv := threeMembers()
	if _, err := topology.PlanReplicatedStorage(inv); !errors.Is(err, topology.ErrNothingToPlan) {
		t.Errorf("every machine prepared: %v", err)
	}
	inv.UnpreparedStorage = []string{"n3", "l480"}
	spec, err := topology.PlanReplicatedStorage(inv)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := stepList(spec), "prepareReplicatedStorage n3, prepareReplicatedStorage l480"; got != want {
		t.Errorf("steps\n got %s\nwant %s", got, want)
	}
	if err := resource.ValidateTopologyPlan(resource.Metadata{Name: "p"}, spec); err != nil {
		t.Errorf("invalid: %v", err)
	}
	// A lost machine would stop the plan for the others: it waits.
	inv.Nodes[2].Healthy = false
	if spec, err = topology.PlanReplicatedStorage(inv); err != nil || stepList(spec) != "prepareReplicatedStorage l480" {
		t.Errorf("with n3 unhealthy: %s, %v", stepList(spec), err)
	}
	// More machines than a plan has steps: the next plan has the rest.
	inv = topology.Inventory{Version: "v"}
	for i := range resource.MaxPlanSteps + 5 {
		n := node(fmt.Sprintf("w%02d", i), resource.NodeRoleWorker, "10.10.0.9/24", 8, "ssd")
		inv.Nodes, inv.UnpreparedStorage = append(inv.Nodes, n), append(inv.UnpreparedStorage, n.ID)
	}
	if spec, err = topology.PlanReplicatedStorage(inv); err != nil || len(spec.Steps) != resource.MaxPlanSteps {
		t.Errorf("%d steps, %v", len(spec.Steps), err)
	}
}
