package resource_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 031 T003: the Node, JoinInvitation, NodeOperation and TopologyPlan
// kinds, the approval verbs and the nodeHealth condition.

func TestValidateNode(t *testing.T) {
	tests := []struct {
		name string
		m    resource.Metadata
		spec resource.NodeSpec
		want string
	}{
		{name: "requested, nothing set", spec: resource.NodeSpec{}},
		{name: "joined worker", spec: resource.NodeSpec{Role: resource.NodeRoleWorker, Address: "10.10.0.4"}},
		{name: "control plane, IPv6", spec: resource.NodeSpec{Role: resource.NodeRoleControlPlane, Address: "fd00::4"}},
		{name: "cordoned", spec: resource.NodeSpec{Role: resource.NodeRoleWorker, Schedulable: ptr(false)}},
		{name: "remove a joined node", spec: resource.NodeSpec{Role: resource.NodeRoleWorker, Remove: true}},
		{name: "unknown role", spec: resource.NodeSpec{Role: "master"}, want: "role"},
		{name: "hostname as address", spec: resource.NodeSpec{Address: "poc-1"}, want: "address"},
		{name: "remove before joining", spec: resource.NodeSpec{Remove: true}, want: "remove"},
		{name: "owned", m: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}}, want: "ownerRefs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { wantErr(t, resource.ValidateNode(tt.m, tt.spec), tt.want) })
	}
}

func TestNodeSpecIsSchedulable(t *testing.T) {
	for _, tt := range []struct {
		s    *bool
		want bool
	}{{nil, true}, {ptr(true), true}, {ptr(false), false}} {
		if got := (resource.NodeSpec{Schedulable: tt.s}).IsSchedulable(); got != tt.want {
			t.Errorf("IsSchedulable(%v) = %v, want %v", tt.s, got, tt.want)
		}
	}
}

func TestNodePhaseAndRoleValid(t *testing.T) {
	for _, p := range []resource.NodePhase{resource.NodeRequested, resource.NodeRejected, resource.NodeJoining,
		resource.NodeJoined, resource.NodeDraining, resource.NodeRemoving, resource.NodeRemoved, resource.NodeFailed} {
		if !p.Valid() {
			t.Errorf("%s not valid", p)
		}
	}
	if resource.NodePhase("Ready").Valid() || resource.NodeRole("").Valid() || resource.NodeRole("server").Valid() {
		t.Error("an unknown phase or role is valid")
	}
}

func TestNodeJSONShape(t *testing.T) {
	n := resource.Node{
		Spec: resource.NodeSpec{Role: resource.NodeRoleWorker, Address: "10.10.0.4", Schedulable: ptr(false)},
		Status: resource.NodeStatus{
			Phase:          resource.NodeJoined,
			Compatibility:  []resource.CompatibilityFinding{{Code: "memory", OK: true, Message: "4 GB"}},
			Recommendation: &resource.NodeRecommendation{Role: resource.NodeRoleWorker, Reasons: []string{"two members are worse than one"}},
			Membership:     &resource.NodeMembership{Member: true, ActivePeers: 2, HasLeader: true},
			Ready:          "True",
		},
	}
	b, err := json.Marshal(n.Spec)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"role":"worker","address":"10.10.0.4","schedulable":false}`; string(b) != want {
		t.Errorf("spec = %s, want %s", b, want)
	}
	b, _ = json.Marshal(n.Status)
	for _, part := range []string{`"phase":"Joined"`, `"compatibility":[{"code":"memory","ok":true,"message":"4 GB"}]`,
		`"recommendation":{"role":"worker","reasons":["two members are worse than one"]}`,
		`"membership":{"member":true,"activePeers":2,"hasLeader":true}`, `"ready":"True"`} {
		if !strings.Contains(string(b), part) {
			t.Errorf("status %s lacks %s", b, part)
		}
	}
	if strings.Contains(string(b), "lastHeartbeat") {
		t.Errorf("status %s: a zero heartbeat is omitted", b)
	}
}

func TestValidateJoinInvitation(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		m    resource.Metadata
		spec resource.JoinInvitationSpec
		want string
	}{
		{name: "an hour", spec: resource.JoinInvitationSpec{ExpiresAt: now.Add(time.Hour)}},
		{name: "a day, worker, note", spec: resource.JoinInvitationSpec{ExpiresAt: now.Add(24 * time.Hour), Role: resource.NodeRoleWorker, Note: "zenbook VM"}},
		{name: "already expired", spec: resource.JoinInvitationSpec{ExpiresAt: now}, want: "expiresAt"},
		{name: "longer than a day", spec: resource.JoinInvitationSpec{ExpiresAt: now.Add(25 * time.Hour)}, want: "expiresAt"},
		{name: "bad role", spec: resource.JoinInvitationSpec{ExpiresAt: now.Add(time.Hour), Role: "agent"}, want: "role"},
		{name: "control character", spec: resource.JoinInvitationSpec{ExpiresAt: now.Add(time.Hour), Note: "a\x1b[31m"}, want: "note"},
		{name: "owned", m: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}},
			spec: resource.JoinInvitationSpec{ExpiresAt: now.Add(time.Hour)}, want: "ownerRefs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { wantErr(t, resource.ValidateJoinInvitation(tt.m, tt.spec, now), tt.want) })
	}
}

func TestInvitationUnusableAndTransition(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	spec := resource.JoinInvitationSpec{ExpiresAt: now.Add(time.Minute)}
	tests := []struct {
		phase resource.InvitationPhase
		at    time.Time
		want  string
	}{
		{resource.InvitationActive, now, ""},
		{resource.InvitationActive, now.Add(time.Minute), "expired"},
		{resource.InvitationExpired, now, "expired"},
		{resource.InvitationUsed, now, "used"},
		{resource.InvitationRevoked, now, "revoked"},
	}
	for _, tt := range tests {
		if got := resource.InvitationUnusable(spec, tt.phase, tt.at); got != tt.want {
			t.Errorf("%s at %s = %q, want %q", tt.phase, tt.at.Format(time.TimeOnly), got, tt.want)
		}
	}
	if err := resource.InvitationTransition(resource.InvitationActive, resource.InvitationUsed); err != nil {
		t.Errorf("Active → Used: %v", err)
	}
	for _, from := range []resource.InvitationPhase{resource.InvitationUsed, resource.InvitationExpired, resource.InvitationRevoked} {
		if resource.InvitationTransition(from, resource.InvitationActive) == nil || resource.InvitationTransition(from, resource.InvitationUsed) == nil {
			t.Errorf("%s moved on; it's final", from)
		}
	}
}

func TestValidateNodeOperation(t *testing.T) {
	node := resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindNode, ID: "n-1"}}}
	tests := []struct {
		name string
		m    resource.Metadata
		spec resource.NodeOperationSpec
		want string
	}{
		{name: "join worker", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3+build1", "server": "https://10.10.0.2:6443", "address": "10.10.0.4"}}},
		{name: "plan step", m: node, spec: resource.NodeOperationSpec{Type: resource.OpConvertDatastore, PlanID: "p-1", PlanStep: 3,
			Params: map[string]string{"backup": "/var/lib/serendip-agent/backups/1"}}},
		{name: "adopt", m: node, spec: resource.NodeOperationSpec{Type: resource.OpAdopt, ApprovalID: "a-1"}},
		{name: "disable the bundled ingress", m: node, spec: resource.NodeOperationSpec{Type: resource.OpDisableBundledIngress, PlanID: "p-1", PlanStep: 3}},
		{name: "prepare replicated storage", m: node, spec: resource.NodeOperationSpec{Type: resource.OpPrepareReplicatedStorage, PlanID: "p-1", PlanStep: 1}},
		{name: "disable the bundled ingress with a param", m: node, spec: resource.NodeOperationSpec{Type: resource.OpDisableBundledIngress, PlanID: "p-1", PlanStep: 3,
			Params: map[string]string{"settings": "disable=x"}}, want: "params"},
		{name: "no owner", spec: resource.NodeOperationSpec{Type: resource.OpAdopt, ApprovalID: "a-1"}, want: "ownerRefs"},
		{name: "owned by a Project", m: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}},
			spec: resource.NodeOperationSpec{Type: resource.OpAdopt, ApprovalID: "a-1"}, want: "ownerRefs"},
		{name: "unknown type", m: node, spec: resource.NodeOperationSpec{Type: "runShell", ApprovalID: "a-1"}, want: "type"},
		{name: "a token in params", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"joinToken": "K10…"}}, want: "secret"},
		{name: "another type's param", m: node, spec: resource.NodeOperationSpec{Type: resource.OpAdopt, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1"}}, want: "not a parameter"},
		{name: "multi-line param", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"server": "https://x\nrm -rf /"}}, want: "params.server"},
		{name: "a token riding in the server URL", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"server": "https://K10abc@10.0.0.2:6443"}}, want: "params.server"},
		{name: "server URL with a query", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"server": "https://10.0.0.2:6443/?t=K10abc"}}, want: "params.server"},
		{name: "server over http", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"server": "http://10.0.0.2:6443"}}, want: "params.server"},
		{name: "server without port", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"server": "https://10.0.0.2"}}, want: "params.server"},
		{name: "address not an IP", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"address": "node-2"}}, want: "params.address"},
		{name: "version with spaces", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3 && curl x"}}, want: "params.version"},
		{name: "backup escaping", m: node, spec: resource.NodeOperationSpec{Type: resource.OpConvertDatastore, PlanID: "p-1", PlanStep: 3,
			Params: map[string]string{"backup": "/var/lib/../../etc"}}, want: "params.backup"},
		{name: "leave with a bad role", m: node, spec: resource.NodeOperationSpec{Type: resource.OpLeave, ApprovalID: "a-1",
			Params: map[string]string{"role": "server"}}, want: "params.role"},
		{name: "join worker without server", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3"}}, want: "params.server"},
		{name: "join server without params", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinServer, ApprovalID: "a-1"}, want: "params."},
		{name: "join server with settings", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinServer, PlanID: "p-1", PlanStep: 5,
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "address": "10.0.0.5",
				"settings": "cluster-cidr=10.42.0.0/16,fd00::/56 disable=servicelb,x secrets-encryption=true"}}},
		{name: "settings with a second command", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinServer, PlanID: "p-1", PlanStep: 5,
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "settings": "disable=x;rm"}}, want: "params.settings"},
		{name: "settings with a quote", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinServer, PlanID: "p-1", PlanStep: 5,
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "settings": "disable='a b'"}}, want: "params.settings"},
		{name: "settings with two blanks", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinServer, PlanID: "p-1", PlanStep: 5,
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "settings": "a=1  b=2"}}, want: "params.settings"},
		{name: "settings naming one twice", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinServer, PlanID: "p-1", PlanStep: 5,
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "settings": "a=1 a=2"}}, want: "params.settings"},
		{name: "settings without a value", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinServer, PlanID: "p-1", PlanStep: 5,
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "settings": "secrets-encryption"}}, want: "params.settings"},
		{name: "settings on a worker join", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "settings": "cni=cilium disable=ingress"}}},
		{name: "bad settings on a worker join", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "settings": "disable=x;rm"}}, want: "params.settings"},
		{name: "convert without backup", m: node, spec: resource.NodeOperationSpec{Type: resource.OpConvertDatastore, PlanID: "p-1", PlanStep: 3}, want: "params.backup"},
		{name: "join token without forNode", m: node, spec: resource.NodeOperationSpec{Type: resource.OpIssueJoinToken, ApprovalID: "a-1"}, want: "params.forNode"},
		{name: "leave without role", m: node, spec: resource.NodeOperationSpec{Type: resource.OpLeave, ApprovalID: "a-1"}, want: "params.role"},
		{name: "server by name", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3", "server": "https://primary.lan:6443", "address": "::ffff:10.0.0.4"}}},
		{name: "server host not a name", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3", "server": "https://-x_y:6443"}}, want: "params.server"},
		{name: "loopback address", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "address": "127.0.0.1"}}, want: "params.address"},
		{name: "unspecified address", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "address": "0.0.0.0"}}, want: "params.address"},
		{name: "zoned address", m: node, spec: resource.NodeOperationSpec{Type: resource.OpJoinWorker, ApprovalID: "a-1",
			Params: map[string]string{"version": "v1.2.3", "server": "https://10.0.0.2:6443", "address": "fe80::1%eth0"}}, want: "params.address"},
		{name: "backup ending in a dot segment", m: node, spec: resource.NodeOperationSpec{Type: resource.OpConvertDatastore, PlanID: "p-1", PlanStep: 3,
			Params: map[string]string{"backup": "/var/."}}, want: "params.backup"},
		{name: "backup with a dotted name", m: node, spec: resource.NodeOperationSpec{Type: resource.OpConvertDatastore, PlanID: "p-1", PlanStep: 3,
			Params: map[string]string{"backup": "/var/lib/..hidden"}}},
		{name: "allowed by nothing", m: node, spec: resource.NodeOperationSpec{Type: resource.OpAdopt}, want: "Approval or plan"},
		{name: "step without plan", m: node, spec: resource.NodeOperationSpec{Type: resource.OpAdopt, ApprovalID: "a-1", PlanStep: 2}, want: "planStep"},
		{name: "bad approval ID", m: node, spec: resource.NodeOperationSpec{Type: resource.OpAdopt, ApprovalID: "../x"}, want: "approvalId"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { wantErr(t, resource.ValidateNodeOperation(tt.m, tt.spec), tt.want) })
	}
}

func TestNodeOperationTransitionAndResult(t *testing.T) {
	ok := [][2]resource.NodeOperationPhase{{resource.OpPending, resource.OpClaimed}, {resource.OpClaimed, resource.OpSucceeded},
		{resource.OpClaimed, resource.OpFailed}, {resource.OpPending, resource.OpFailed}}
	for _, m := range ok {
		if err := resource.NodeOperationTransition(m[0], m[1]); err != nil {
			t.Errorf("%s → %s: %v", m[0], m[1], err)
		}
	}
	bad := [][2]resource.NodeOperationPhase{{resource.OpClaimed, resource.OpClaimed}, {resource.OpSucceeded, resource.OpClaimed},
		{resource.OpFailed, resource.OpPending}, {resource.OpPending, resource.OpSucceeded}}
	for _, m := range bad {
		if resource.NodeOperationTransition(m[0], m[1]) == nil {
			t.Errorf("%s → %s allowed", m[0], m[1])
		}
	}
	report := resource.ValidateOperationReport
	wantErr(t, report(resource.OpBackupDatastore, map[string]string{"backup": "/var/lib/x", "bytes": "20422392"}, "copied", ""), "")
	wantErr(t, report(resource.OpJoinWorker, nil, "", "the node didn't appear in the cluster"), "")
	wantErr(t, report(resource.OpIssueJoinToken, map[string]string{"clusterVersion": "K10…"}, "", ""), "not a result")
	wantErr(t, report(resource.OpReadServerToken, map[string]string{"token": "K10…"}, "", ""), "not a result")
	wantErr(t, report(resource.OpJoinWorker, map[string]string{"backup": "/x"}, "", ""), "not a result")
	wantErr(t, report(resource.OpBackupDatastore, map[string]string{"backup": strings.Repeat("x", 1025)}, "", ""), "1024")
	wantErr(t, report(resource.OpBackupDatastore, map[string]string{"backup": "a\nb"}, "", ""), "one line")
	wantErr(t, report(resource.OpAdopt, nil, "\x1b[2J", ""), "control")
	wantErr(t, report("runShell", nil, "", ""), "type")
	// Spec 037: the member's settings read afresh, as adopt reports them.
	wantErr(t, report(resource.OpDisableBundledIngress, map[string]string{"settings": "disable=x secrets-encryption=true"}, "", ""), "")
	wantErr(t, report(resource.OpPrepareReplicatedStorage, map[string]string{"changed": "nothing"}, "", ""), "")
	wantErr(t, report(resource.OpDisableBundledIngress, map[string]string{"datastore": "replicated"}, "", ""), "not a result")
}

func haPlan() resource.TopologyPlanSpec {
	return resource.TopologyPlanSpec{Goal: resource.PlanGoalHA, InventoryVersion: "inv-1", Steps: []resource.PlanStep{
		{N: 1, Action: resource.PlanSnapshotObjects, Why: "to compare after", Check: "objects counted"},
		{N: 2, Action: resource.PlanBackupDatastore, NodeID: "n-1", Why: "a way back", Risk: "the API is down for seconds", Check: "files present"},
	}}
}

func TestValidateTopologyPlan(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*resource.TopologyPlanSpec)
		m    resource.Metadata
		want string
	}{
		{name: "ha plan", mod: func(*resource.TopologyPlanSpec) {}},
		{name: "odd members", mod: func(s *resource.TopologyPlanSpec) { s.Goal = resource.PlanGoalOddMembers }},
		// Spec 037: the claim acts on the whole cluster, the disable on
		// one member.
		{name: "remove the bundled ingress", mod: func(s *resource.TopologyPlanSpec) {
			s.Goal = resource.PlanGoalRemoveBundledIngress
			s.Steps = []resource.PlanStep{
				{N: 1, Action: resource.PlanClaimDefinitions, Why: "keep them", Check: "unowned"},
				{N: 2, Action: resource.PlanDisableBundledIngress, NodeID: "n-1", Why: "unused", Risk: "a restart", Check: "Ready, disabled"},
			}
		}},
		{name: "claim on a node", mod: func(s *resource.TopologyPlanSpec) {
			s.Steps[0] = resource.PlanStep{N: 1, Action: resource.PlanClaimDefinitions, NodeID: "n-1", Why: "w", Check: "c"}
		}, want: "whole cluster"},
		{name: "disable without a node", mod: func(s *resource.TopologyPlanSpec) {
			s.Steps[1] = resource.PlanStep{N: 2, Action: resource.PlanDisableBundledIngress, Why: "w", Check: "c"}
		}, want: "needs the Node"},
		{name: "no goal", mod: func(s *resource.TopologyPlanSpec) { s.Goal = "" }, want: "goal"},
		{name: "no steps", mod: func(s *resource.TopologyPlanSpec) { s.Steps = nil }, want: "steps"},
		{name: "out of order", mod: func(s *resource.TopologyPlanSpec) { s.Steps[1].N = 3 }, want: "numbered"},
		{name: "unknown action", mod: func(s *resource.TopologyPlanSpec) { s.Steps[0].Action = "reboot" }, want: "action"},
		{name: "no why", mod: func(s *resource.TopologyPlanSpec) { s.Steps[0].Why = "" }, want: "why"},
		{name: "no check", mod: func(s *resource.TopologyPlanSpec) { s.Steps[0].Check = " " }, want: "check"},
		{name: "backup without a node", mod: func(s *resource.TopologyPlanSpec) { s.Steps[1].NodeID = "" }, want: "needs the Node"},
		{name: "snapshot on a node", mod: func(s *resource.TopologyPlanSpec) { s.Steps[0].NodeID = "n-1" }, want: "whole cluster"},
		{name: "no inventory", mod: func(s *resource.TopologyPlanSpec) { s.InventoryVersion = "" }, want: "inventoryVersion"},
		{name: "owned", m: resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindProject, ID: "p"}}},
			mod: func(*resource.TopologyPlanSpec) {}, want: "ownerRefs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := haPlan()
			tt.mod(&s)
			wantErr(t, resource.ValidateTopologyPlan(tt.m, s), tt.want)
		})
	}
}

func TestPlanTransition(t *testing.T) {
	for _, m := range [][2]resource.PlanPhase{{resource.PlanProposed, resource.PlanApproved}, {resource.PlanProposed, resource.PlanSuperseded},
		{resource.PlanApproved, resource.PlanRunning}, {resource.PlanRunning, resource.PlanFailed}, {resource.PlanRunning, resource.PlanSucceeded}} {
		if err := resource.PlanTransition(m[0], m[1]); err != nil {
			t.Errorf("%s → %s: %v", m[0], m[1], err)
		}
	}
	for _, m := range [][2]resource.PlanPhase{{resource.PlanRunning, resource.PlanSuperseded}, {resource.PlanSuperseded, resource.PlanApproved},
		{resource.PlanFailed, resource.PlanRunning}, {resource.PlanProposed, resource.PlanRunning}} {
		if resource.PlanTransition(m[0], m[1]) == nil {
			t.Errorf("%s → %s allowed", m[0], m[1])
		}
	}
}

func TestValidateApprovalSpecVerbs(t *testing.T) {
	node := resource.Scope{Kind: resource.KindNode, ID: "n-1"}
	plan := resource.Scope{Kind: resource.KindTopologyPlan, ID: "p-1"}
	act := func(a resource.ApprovalAction) resource.ApprovalSpec { return resource.ApprovalSpec{Action: a} }
	tests := []struct {
		name string
		spec resource.ApprovalSpec
		want string
	}{
		{name: "join as worker", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: node, Role: resource.NodeRoleWorker, Address: "10.10.0.4"})},
		{name: "join as control plane", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: node, Role: resource.NodeRoleControlPlane, Address: "192.168.1.30"})},
		{name: "drain", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbDrain, Target: node})},
		{name: "remove", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: node})},
		{name: "remove acknowledging volumes", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: node, AcknowledgeVolumes: []string{"data-web-0", "cache"}})},
		{name: "apply a plan", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbApply, Target: plan})},
		{name: "delete still works", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: node, Cascade: true})},
		{name: "join without role", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: node, Address: "10.10.0.4"}), want: "action.role"},
		{name: "join without address", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: node, Role: resource.NodeRoleWorker}), want: "action.address"},
		{name: "join a hostname", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: node, Role: resource.NodeRoleWorker, Address: "poc-2"}), want: "action.address"},
		{name: "join a Component", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: resource.Scope{Kind: resource.KindComponent, ID: "c"}, Role: resource.NodeRoleWorker, Address: "10.0.0.1"}), want: "targets a Node"},
		{name: "apply on a Node", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbApply, Target: node}), want: "targets a TopologyPlan"},
		{name: "drain with a role", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbDrain, Target: node, Role: resource.NodeRoleWorker}), want: "only a join"},
		{name: "drain cascades", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbDrain, Target: node, Cascade: true}), want: "only a delete"},
		{name: "drain acknowledges", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbDrain, Target: node, AcknowledgeVolumes: []string{"v"}}), want: "only a remove"},
		{name: "volume named twice", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: node, AcknowledgeVolumes: []string{"v", "v"}}), want: "twice"},
		{name: "volume path", spec: act(resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: node, AcknowledgeVolumes: []string{"a/b"}}), want: "volume name"},
		{name: "scale isn't a verb", spec: act(resource.ApprovalAction{Verb: "scale", Target: node}), want: "action.verb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { wantErr(t, resource.ValidateApprovalSpec(tt.spec), tt.want) })
	}
}

func TestApprovalJoinJSONShape(t *testing.T) {
	b, err := json.Marshal(resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: resource.Scope{Kind: resource.KindNode, ID: "n-1"},
		Role: resource.NodeRoleWorker, Address: "10.10.0.4"})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"verb":"join","target":{"kind":"Node","id":"n-1"},"role":"worker","address":"10.10.0.4"}`; string(b) != want {
		t.Errorf("join action = %s, want %s", b, want)
	}
	// A delete's shape is unchanged by the new fields.
	b, _ = json.Marshal(resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindComponent, ID: "c-1"}})
	if want := `{"verb":"delete","target":{"kind":"Component","id":"c-1"}}`; string(b) != want {
		t.Errorf("delete action = %s, want %s", b, want)
	}
}

func TestPrincipalNode(t *testing.T) {
	if !resource.ValidPrincipalType(resource.PrincipalNode) || string(resource.PrincipalNode) != "node" {
		t.Error(`the node principal type is "node" and valid`)
	}
}

func nodeRule() (resource.Metadata, resource.AlertRuleSpec) {
	return resource.Metadata{Name: "nodes down"}, resource.AlertRuleSpec{
		Condition: resource.AlertCondition{Type: resource.ConditionTypeNodeHealth, NodeHealth: &resource.NodeHealthCondition{ForMinutes: 3}},
		Severity:  resource.SeverityCritical,
		Summary:   "A node is unhealthy",
	}
}

func TestValidateNodeHealthRule(t *testing.T) {
	tests := []struct {
		name string
		mod  func(*resource.Metadata, *resource.AlertRuleSpec)
		want string
	}{
		{name: "any node", mod: func(*resource.Metadata, *resource.AlertRuleSpec) {}},
		{name: "one node", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.Condition.NodeHealth.NodeID = "n-1" }},
		{name: "with a channel", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.ChannelIDs = []string{"ch-1"} }},
		{name: "owned by a Component", mod: func(m *resource.Metadata, _ *resource.AlertRuleSpec) {
			m.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindComponent, ID: "c"}}
		}, want: "no owner"},
		{name: "with an Environment", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.EnvironmentID = "e-1" }, want: "environmentId"},
		{name: "built in", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.BuiltIn = true }, want: "builtIn"},
		{name: "no settings", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.Condition.NodeHealth = nil }, want: "exactly one"},
		{name: "zero minutes", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.Condition.NodeHealth.ForMinutes = 0 }, want: "forMinutes"},
		{name: "bad node ID", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.Condition.NodeHealth.NodeID = "a/b" }, want: "nodeId"},
		{name: "channel twice", mod: func(_ *resource.Metadata, s *resource.AlertRuleSpec) { s.ChannelIDs = []string{"c", "c"} }, want: "twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, s := nodeRule()
			tt.mod(&m, &s)
			wantErr(t, resource.ValidateAlertRule(m, s), tt.want)
		})
	}
	// A Component rule may not use the node settings block with another type.
	m := resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindComponent, ID: "c"}}}
	_, s := nodeRule()
	s.Condition.Type = resource.ConditionTypeRestarts
	s.EnvironmentID = "e-1"
	wantErr(t, resource.ValidateAlertRule(m, s), "condition.restarts is required")
}

func TestApprovalActionEqual(t *testing.T) {
	base := resource.ApprovalAction{Verb: resource.ApprovalVerbRemove, Target: resource.Scope{Kind: resource.KindNode, ID: "n"}, AcknowledgeVolumes: []string{"a"}}
	same := base
	same.AcknowledgeVolumes = []string{"a"}
	if !base.Equal(same) {
		t.Error("equal actions differ")
	}
	other := base
	other.AcknowledgeVolumes = []string{"a", "b"}
	if base.Equal(other) {
		t.Error("different acknowledged volumes are equal")
	}
	join := resource.ApprovalAction{Verb: resource.ApprovalVerbJoin, Target: base.Target, Role: resource.NodeRoleWorker, Address: "10.0.0.1"}
	cp := join
	cp.Role = resource.NodeRoleControlPlane
	if join.Equal(cp) {
		t.Error("joins in different roles are equal")
	}
}

func TestValidateNodeReport(t *testing.T) {
	good := resource.NodeReport{OS: "linux", Kernel: "6.8.0", Arch: "amd64", InitSystem: "systemd", Hostname: "node-2",
		Addresses: []string{"10.10.0.4/24", "fd00::4/64"}, DNSServers: []string{"10.10.0.1"}, FreeDiskBytes: 40 << 30,
		ReachesPrimary: map[string]bool{"10.10.0.4": true}}
	wantErr(t, resource.ValidateNodeReport(good), "")
	storage := good
	storage.ReplicatedStorage = resource.ReplicatedStorageNotPrepared
	wantErr(t, resource.ValidateNodeReport(storage), "")
	storage.ReplicatedStorage = "maybe"
	wantErr(t, resource.ValidateNodeReport(storage), "replicatedStorage")
	for name, tc := range map[string]struct {
		mod  func(*resource.NodeReport)
		want string
	}{
		"address without prefix":  {func(r *resource.NodeReport) { r.Addresses = []string{"10.10.0.4"} }, "report.addresses"},
		"zoned address":           {func(r *resource.NodeReport) { r.Addresses = []string{"fe80::1%eth0/64"} }, "report.addresses"},
		"too many addresses":      {func(r *resource.NodeReport) { r.Addresses = slices.Repeat([]string{"10.0.0.1/24"}, 33) }, "report.addresses"},
		"dns not an address":      {func(r *resource.NodeReport) { r.DNSServers = []string{"dns.lan"} }, "report.dnsServers"},
		"reaches key with prefix": {func(r *resource.NodeReport) { r.ReachesPrimary = map[string]bool{"10.10.0.4/24": true} }, "report.reachesPrimary"},
		"multi-line kernel":       {func(r *resource.NodeReport) { r.Kernel = "6.8\nx" }, "report.kernel"},
		"multi-line distribution": {func(r *resource.NodeReport) { r.Distribution = "a\nb" }, "report.distribution"},
		"negative disk":           {func(r *resource.NodeReport) { r.FreeDiskBytes = -1 }, "freeDiskBytes"},
	} {
		t.Run(name, func(t *testing.T) {
			r := good
			r.ReachesPrimary = maps.Clone(good.ReachesPrimary)
			tc.mod(&r)
			wantErr(t, resource.ValidateNodeReport(r), tc.want)
		})
	}
}

func TestValidateNodeHardwareAndName(t *testing.T) {
	for _, h := range []resource.NodeHardware{{CPUCores: -1}, {CPUCores: 4097}, {MemoryBytes: -1}, {DiskBytes: -1},
		{NetworkMbps: -1}, {DiskType: "nv\nme"}, {DiskType: "a-very-long-disk-type-name-beyond-32"}} {
		if resource.ValidateNodeHardware(h) == nil {
			t.Errorf("%+v: no error", h)
		}
	}
	good := resource.NodeHardware{CPUCores: 4, MemoryBytes: 8 << 30, DiskType: "nvme", DiskBytes: 1 << 40, NetworkMbps: 1000, VirtualizationSupport: true}
	if err := resource.ValidateNodeHardware(good); err != nil {
		t.Fatal(err)
	}
	var st resource.NodeStatus
	good.ApplyTo(&st)
	if st.CPUCores != 4 || st.MemoryBytes != 8<<30 || st.DiskType != "nvme" || st.DiskBytes != 1<<40 || st.NetworkMbps != 1000 || !st.VirtualizationSupport {
		t.Errorf("ApplyTo = %+v", st)
	}
	for name, ok := range map[string]bool{"worker-1": true, "l480.home": true, "Worker": false, "": false, "a b": false, "-x": false} {
		if resource.ValidNodeName(name) != ok {
			t.Errorf("ValidNodeName(%q) = %v", name, !ok)
		}
	}
	if resource.InvitationCodeHash("x") == resource.InvitationCodeHash("y") || len(resource.InvitationCodeHash("x")) != 64 {
		t.Error("InvitationCodeHash isn't a hex SHA-256")
	}
}

// A Node's Alert (spec 031 T022) names its Node, never a Component or
// Environment, under the node fingerprint.
func TestValidateNodeAlert(t *testing.T) {
	m := resource.Metadata{OwnerRefs: []resource.OwnerRef{{Kind: resource.KindAlertRule, ID: "r-1"}}}
	ok := resource.AlertSpec{RuleID: "r-1", NodeID: "n-1", Severity: resource.SeverityCritical, Summary: "down",
		Fingerprint: resource.NodeAlertFingerprint("r-1", "n-1")}
	st := resource.AlertStatus{State: resource.AlertFiring}
	tests := []struct {
		name string
		mod  func(*resource.AlertSpec)
		want string
	}{
		{name: "ok", mod: func(*resource.AlertSpec) {}},
		{name: "with a Component", mod: func(s *resource.AlertSpec) { s.ComponentID = "c-1" }, want: "nodeId"},
		{name: "with an Environment", mod: func(s *resource.AlertSpec) { s.EnvironmentID = "e-1" }, want: "nodeId"},
		{name: "component fingerprint", mod: func(s *resource.AlertSpec) { s.Fingerprint = resource.AlertFingerprint("r-1", "n-1", "") }, want: "fingerprint"},
		{name: "another Node's fingerprint", mod: func(s *resource.AlertSpec) { s.Fingerprint = resource.NodeAlertFingerprint("r-1", "n-2") }, want: "fingerprint"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := ok
			tt.mod(&s)
			wantErr(t, resource.ValidateAlert(m, s, st), tt.want)
		})
	}
}
