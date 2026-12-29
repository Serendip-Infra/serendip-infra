package api_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 031 T011: the node, invitation, plan and availability routes, and
// approval requests with the node verbs (plan decisions 4, 5, 12, 14, 16).

// nodeWorld has an Owner, a Contributor and a Reader at "/", Node
// Onboarding (tok-mixed), and three Nodes: the primary (a joined
// control-plane member), a joined worker and one asking to join; and a
// proposed plan.
type nodeWorld struct {
	*authzWorld
	primary, worker, asking, plan string
}

func newNodeWorld(t *testing.T, opts ...api.ServerOption) *nodeWorld {
	t.Helper()
	withAgentTokens(t)
	w := &nodeWorld{authzWorld: newAuthzWorld(t, func(w *authzWorld) {
		w.grant("tok-owner", policy.OwnerRoleID, "/")
		w.grant("tok-admin", policy.ContributorRoleID, "/")
		w.grant("tok-reader", policy.ReaderRoleID, "/")
		w.grant("tok-mixed", policy.NodeOnboardingRoleID, "/")
		w.grant("tok-contrib", policy.ContributorRoleID, "projA")
		grant(t, w.db, resource.PrincipalAgent, "am-dev/agent-1", policy.OwnerRoleID, resource.RootScope)
	}, opts...)}
	ctx := context.Background()
	s := sqlite.NewNodeStores(w.db, nil)
	healthy := []resource.Condition{{Type: resource.NodeConditionHealthy, Status: resource.ConditionTrue, LastTransitionTime: time.Now()}}
	mk := func(name string, spec resource.NodeSpec, st resource.NodeStatus) string {
		t.Helper()
		n, err := s.Nodes.Create(ctx, resource.Node{Metadata: resource.Metadata{Name: name}, Spec: spec, Status: st})
		if err != nil {
			t.Fatal(err)
		}
		return n.Metadata.ID
	}
	w.primary = mk("box-1", resource.NodeSpec{Role: resource.NodeRoleControlPlane, Address: "192.168.1.22"},
		resource.NodeStatus{Status: resource.Status{Conditions: healthy}, Phase: resource.NodeJoined, Primary: true, MemoryBytes: 8 << 30})
	w.worker = mk("box-2", resource.NodeSpec{Role: resource.NodeRoleWorker, Address: "192.168.1.23"},
		resource.NodeStatus{Status: resource.Status{Conditions: healthy}, Phase: resource.NodeJoined, MemoryBytes: 8 << 30})
	w.asking = mk("box-3", resource.NodeSpec{}, resource.NodeStatus{Phase: resource.NodeRequested,
		Compatibility: []resource.CompatibilityFinding{{Code: "os", OK: true, Message: "operating system: linux"}}, Recommendation: &resource.NodeRecommendation{Role: resource.NodeRoleWorker}})
	p, err := s.Plans.Create(ctx, resource.TopologyPlan{Metadata: resource.Metadata{Name: "ha"},
		Spec: resource.TopologyPlanSpec{Goal: resource.PlanGoalHA, InventoryVersion: "v1",
			Steps: []resource.PlanStep{{N: 1, Action: resource.PlanSnapshotObjects, Why: "a baseline", Check: "objects listed"}}},
		Status: resource.TopologyPlanStatus{Phase: resource.PlanProposed}})
	if err != nil {
		t.Fatal(err)
	}
	w.plan = p.Metadata.ID
	return w
}

func (w *nodeWorld) node(id string) resource.Node {
	w.t.Helper()
	n, err := sqlite.NewNodeStores(w.db, nil).Nodes.Get(context.Background(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}

func nodeVerb(verb resource.ApprovalVerb, kind resource.Kind, id, reason string, ack ...string) map[string]any {
	act := map[string]any{"verb": verb, "target": map[string]any{"kind": kind, "id": id}}
	if len(ack) > 0 {
		act["acknowledgeVolumes"] = ack
	}
	body := map[string]any{"action": act}
	if reason != "" {
		body["reason"] = reason
	}
	return body
}

func (w *nodeWorld) request(token string, body map[string]any, want int) resource.Approval {
	w.t.Helper()
	got := w.do(token, http.MethodPost, "/v1/approvals", body)
	if got.Code != want {
		w.t.Fatalf("%s POST /v1/approvals %v: %d, want %d (%s)", people[token].Name, body["action"], got.Code, want, strings.TrimSpace(got.Body.String()))
	}
	var a resource.Approval
	if want < 300 {
		if err := json.Unmarshal(got.Body.Bytes(), &a); err != nil {
			w.t.Fatal(err)
		}
	}
	return a
}

// Node writes and actions are an Owner's at "/" (plan decision 4); a
// Contributor at "/" reads but can't act.
func TestNodes_WritesAreOwnerOnly(t *testing.T) {
	w := newNodeWorld(t)
	worker := "/v1/nodes/" + w.worker
	for _, tok := range []string{"tok-admin", "tok-reader", "tok-mixed", "tok-contrib"} {
		w.expect(tok, http.MethodPost, worker+"/cordon", nil, http.StatusForbidden)
		w.expect(tok, http.MethodPost, worker+"/uncordon", nil, http.StatusForbidden)
		w.expect(tok, http.MethodPost, worker+"/revokeCredential", nil, http.StatusForbidden)
		w.expect(tok, http.MethodPut, worker, w.current(worker, ""), http.StatusForbidden)
		w.expect(tok, http.MethodDelete, worker, nil, http.StatusForbidden)
		w.request(tok, nodeVerb(resource.ApprovalVerbDrain, resource.KindNode, w.worker, "why"), http.StatusForbidden)
		w.request(tok, nodeVerb(resource.ApprovalVerbApply, resource.KindTopologyPlan, w.plan, "why"), http.StatusForbidden)
	}
	for _, tok := range []string{"tok-admin", "tok-reader", "tok-owner"} {
		w.expect(tok, http.MethodGet, worker, nil, http.StatusOK)
		w.expect(tok, http.MethodGet, "/v1/topologyplans/"+w.plan, nil, http.StatusOK)
		w.expect(tok, http.MethodGet, "/v1/availability", nil, http.StatusOK)
	}
	w.expect("tok-contrib", http.MethodGet, worker, nil, http.StatusForbidden)
	w.expect("tok-nobody", http.MethodGet, "/v1/availability", nil, http.StatusForbidden)
	// Plans have no generic writes.
	w.expect("tok-owner", http.MethodPost, "/v1/topologyplans", map[string]any{"metadata": map[string]any{"name": "x"}}, http.StatusNotFound)
	w.expect("tok-owner", http.MethodDelete, "/v1/topologyplans/"+w.plan, nil, http.StatusNotFound)
}

// Cordon and uncordon need no approval and are audited (criterion 18).
func TestNodes_CordonIsAuditedWithoutAnApproval(t *testing.T) {
	w := newNodeWorld(t)
	path := "/v1/nodes/" + w.worker
	w.expect("tok-owner", http.MethodPost, path+"/cordon", nil, http.StatusOK)
	if n := w.node(w.worker); n.Spec.IsSchedulable() {
		t.Fatalf("after cordon: spec %+v, want unschedulable", n.Spec)
	}
	w.expect("tok-owner", http.MethodPost, path+"/cordon", nil, http.StatusOK) // already: unchanged
	w.expect("tok-owner", http.MethodPost, path+"/uncordon", nil, http.StatusOK)
	if n := w.node(w.worker); !n.Spec.IsSchedulable() || n.Spec.Schedulable != nil {
		t.Fatalf("after uncordon: spec %+v, want schedulable", n.Spec)
	}
	var writes int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'Node' AND resource_id = ? AND actor = 'person:owner'
		AND before IS NOT NULL AND after IS NOT NULL`, w.worker).Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if writes != 2 {
		t.Errorf("audited Node writes by the owner = %d, want 2 (cordon, uncordon; the repeat writes nothing)", writes)
	}
	if got := approvalsOf(t, w.authzWorld, resource.Scope{Kind: resource.KindNode, ID: w.worker}); len(got) != 0 {
		t.Errorf("cordon left approvals %+v, want none", got)
	}
	// Only a joined Node is cordoned.
	w.expect("tok-owner", http.MethodPost, "/v1/nodes/"+w.asking+"/cordon", nil, http.StatusConflict)
}

// A Node's spec and spec-031 status are the server's: a client's write
// can't set them, and edge-1's enrolment (no spec, hardware only) still
// works.
func TestNodes_ServerFieldsRefusedOnWrite(t *testing.T) {
	w := newNodeWorld(t)
	path := "/v1/nodes/" + w.worker
	cur := w.current(path, "")
	cur["spec"].(map[string]any)["remove"] = true
	w.expect("tok-owner", http.MethodPut, path, cur, http.StatusBadRequest)

	// The enrolment's shape: no spec, hardware and a made-up phase.
	cur = w.current(path, "")
	delete(cur, "spec")
	cur["status"] = map[string]any{"cpuCores": 8, "phase": "Removed", "primary": true}
	w.expect("tok-owner", http.MethodPut, path, cur, http.StatusOK)
	n := w.node(w.worker)
	if n.Status.CPUCores != 0 || n.Status.Phase != resource.NodeJoined || n.Status.Primary || n.Spec.Role != resource.NodeRoleWorker ||
		len(n.Status.Conditions) != 1 {
		t.Errorf("after a client's write: spec %+v, status %+v; want all kept (a joined machine's agent reports its hardware)", n.Spec, n.Status)
	}
	// A joined machine keeps its name (the cluster's).
	cur = w.current(path, "")
	cur["metadata"].(map[string]any)["name"] = "renamed"
	w.expect("tok-owner", http.MethodPut, path, cur, http.StatusBadRequest)

	// A create can't set the spec, and its server status is dropped.
	w.expect("tok-owner", http.MethodPost, "/v1/nodes", map[string]any{"metadata": map[string]any{"name": "box-9"},
		"spec": map[string]any{"role": "worker"}}, http.StatusBadRequest)
	got := w.do("tok-owner", http.MethodPost, "/v1/nodes", map[string]any{"metadata": map[string]any{"name": "box-9"},
		"status": map[string]any{"cpuCores": 4, "phase": "Joined", "primary": true}})
	if got.Code != http.StatusCreated {
		t.Fatalf("enrolment create: %d %s", got.Code, got.Body)
	}
	var created resource.Node
	_ = json.Unmarshal(got.Body.Bytes(), &created)
	if created.Status.CPUCores != 4 || created.Status.Phase != "" || created.Status.Primary {
		t.Errorf("created status %+v, want only the hardware", created.Status)
	}
	// The enrolment's update of a Node with no agent takes the hardware.
	enrolled := "/v1/nodes/" + created.Metadata.ID
	cur = w.current(enrolled, "")
	delete(cur, "spec")
	cur["status"] = map[string]any{"cpuCores": 6}
	w.expect("tok-owner", http.MethodPut, enrolled, cur, http.StatusOK)
	if n := w.node(created.Metadata.ID); n.Status.CPUCores != 6 {
		t.Errorf("enrolment update: cpuCores %d, want 6", n.Status.CPUCores)
	}
}

// A Node in the cluster leaves through a remove before its record goes.
func TestNodes_DeleteOnlyOnceOut(t *testing.T) {
	w := newNodeWorld(t)
	w.expect("tok-owner", http.MethodDelete, "/v1/nodes/"+w.worker, nil, http.StatusConflict)
	w.expect("tok-owner", http.MethodDelete, "/v1/nodes/"+w.asking, nil, http.StatusConflict)
	n := w.node(w.asking)
	n.Status.Phase = resource.NodeRejected
	if _, err := sqlite.NewNodeStores(w.db, nil).Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	w.expect("tok-owner", http.MethodDelete, "/v1/nodes/"+w.asking, nil, http.StatusNoContent)
}

// Node Onboarding creates, reads and revokes invitations and reads nodes,
// and nothing else (criterion 24). The code is answered once; no answer
// carries its hash (T003 review finding 2).
func TestInvitations_OnboardingAndTheCodeOnce(t *testing.T) {
	w := newNodeWorld(t)
	got := w.do("tok-mixed", http.MethodPost, "/v1/joininvitations", map[string]any{
		"metadata": map[string]any{"name": "box-4"}, "spec": map[string]any{"role": "worker", "note": "the shelf"}})
	if got.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", got.Code, got.Body)
	}
	var created struct {
		Invitation resource.JoinInvitation `json:"invitation"`
		Code       string                  `json:"code"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	hash := resource.InvitationCodeHash(created.Code)
	id := created.Invitation.Metadata.ID
	if !strings.HasPrefix(created.Code, "sjoin_") || len(created.Code) < 40 || created.Invitation.Status.Phase != resource.InvitationActive {
		t.Fatalf("created %+v", created)
	}
	if d := time.Until(created.Invitation.Spec.ExpiresAt); d < 50*time.Minute || d > time.Hour {
		t.Errorf("default expiry in %v, want an hour", d)
	}
	stored, err := sqlite.NewNodeStores(w.db, nil).Invitations.Get(context.Background(), id)
	if err != nil || stored.Status.CodeHash != hash {
		t.Fatalf("stored %+v (%v), want the code's hash", stored.Status, err)
	}
	// No answer carries the hash or, after the create, the code.
	for _, path := range []string{"/v1/joininvitations", "/v1/joininvitations/" + id} {
		for _, tok := range []string{"tok-mixed", "tok-owner", "tok-reader"} {
			body := w.do(tok, http.MethodGet, path, nil).Body.String()
			if strings.Contains(body, "codeHash") || strings.Contains(body, hash) || strings.Contains(body, created.Code) {
				t.Errorf("%s GET %s carries the code or its hash: %s", tok, path, body)
			}
		}
	}
	if strings.Contains(got.Body.String(), hash) || strings.Contains(got.Body.String(), "codeHash") {
		t.Errorf("the create's answer carries the hash: %s", got.Body)
	}
	// Onboarding reads nodes, and nothing beyond.
	w.expect("tok-mixed", http.MethodGet, "/v1/nodes/"+w.worker, nil, http.StatusOK)
	w.expect("tok-mixed", http.MethodGet, "/v1/topologyplans/"+w.plan, nil, http.StatusForbidden)
	w.expect("tok-mixed", http.MethodGet, "/v1/projects/"+w.id["projA"], nil, http.StatusForbidden)
	w.request("tok-mixed", nodeVerb(resource.ApprovalVerbJoin, resource.KindNode, w.asking, "why"), http.StatusBadRequest) // no role
	join := nodeVerb(resource.ApprovalVerbJoin, resource.KindNode, w.asking, "why")
	join["action"].(map[string]any)["role"], join["action"].(map[string]any)["address"] = "worker", "192.168.1.24"
	w.request("tok-mixed", join, http.StatusForbidden)

	// Readers don't create or revoke; Onboarding revokes, once.
	w.expect("tok-reader", http.MethodPost, "/v1/joininvitations", map[string]any{"spec": map[string]any{}}, http.StatusForbidden)
	w.expect("tok-reader", http.MethodPost, "/v1/joininvitations/"+id+"/revoke", nil, http.StatusForbidden)
	w.expect("tok-mixed", http.MethodPost, "/v1/joininvitations/"+id+"/revoke", nil, http.StatusOK)
	w.expect("tok-mixed", http.MethodPost, "/v1/joininvitations/"+id+"/revoke", nil, http.StatusOK)
	if s, _ := sqlite.NewNodeStores(w.db, nil).Invitations.Get(context.Background(), id); s.Status.Phase != resource.InvitationRevoked || s.Status.CodeHash != hash {
		t.Errorf("after revoke: %+v, want Revoked with its hash kept", s.Status)
	}
	// No generic update or delete.
	w.expect("tok-owner", http.MethodDelete, "/v1/joininvitations/"+id, nil, http.StatusNotFound)
	w.expect("tok-owner", http.MethodPut, "/v1/joininvitations/"+id, map[string]any{"spec": map[string]any{}}, http.StatusNotFound)
	// Bounds: an owner is refused, and so is a far expiry.
	w.expect("tok-mixed", http.MethodPost, "/v1/joininvitations", map[string]any{"metadata": map[string]any{"name": "x",
		"ownerRefs": []resource.OwnerRef{{Kind: resource.KindProject, ID: w.id["projA"]}}}, "spec": map[string]any{}}, http.StatusBadRequest)
	w.expect("tok-mixed", http.MethodPost, "/v1/joininvitations", map[string]any{
		"spec": map[string]any{"expiresAt": time.Now().Add(48 * time.Hour)}}, http.StatusBadRequest)
}

// An invitation past its time reads as expired and can't be revoked.
func TestInvitations_ExpiredReadsExpired(t *testing.T) {
	w := newNodeWorld(t)
	s := sqlite.NewNodeStores(w.db, nil)
	inv, err := s.Invitations.Create(context.Background(), resource.JoinInvitation{Metadata: resource.Metadata{Name: "old"},
		Spec:   resource.JoinInvitationSpec{ExpiresAt: time.Now().Add(-time.Minute)},
		Status: resource.JoinInvitationStatus{Phase: resource.InvitationActive, CodeHash: resource.InvitationCodeHash("old")}})
	if err != nil {
		t.Fatal(err)
	}
	got := w.do("tok-owner", http.MethodGet, "/v1/joininvitations/"+inv.Metadata.ID, nil)
	var shown resource.JoinInvitation
	_ = json.Unmarshal(got.Body.Bytes(), &shown)
	if shown.Status.Phase != resource.InvitationExpired {
		t.Errorf("phase %q, want Expired", shown.Status.Phase)
	}
	w.expect("tok-owner", http.MethodPost, "/v1/joininvitations/"+inv.Metadata.ID+"/revoke", nil, http.StatusConflict)
}

// A drain asked by an Owner is decided by policy at once; by an agent it
// waits for a person, who can approve it (criterion 19, plan decision 5).
func TestApprovals_DrainByOwnerAndByAgent(t *testing.T) {
	w := newNodeWorld(t)
	a := w.request("tok-owner", nodeVerb(resource.ApprovalVerbDrain, resource.KindNode, w.worker, ""), http.StatusCreated)
	if a.Status.Phase != resource.ApprovalApproved || a.Status.Decision == nil || !a.Status.Decision.ByPolicy {
		t.Errorf("owner's drain: %+v, want approved by policy", a.Status)
	}
	if a.Metadata.Name != "drain Node/box-2" || a.Status.Preview == nil || !slices.Equal(a.Status.Preview.Unknown, []string{"pods", "volumes"}) {
		t.Errorf("owner's drain: name %q, preview %+v; want the pods and volumes named unknown without a cluster", a.Metadata.Name, a.Status.Preview)
	}
	// The worker's node is unchanged: the executor writes, not the API.
	if n := w.node(w.worker); n.Spec.Drain {
		t.Error("the request drained the Node itself")
	}

	w.request("tok-agent", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.worker, ""), http.StatusBadRequest) // a reason is required
	d := w.request("tok-agent", nodeVerb(resource.ApprovalVerbDrain, resource.KindNode, w.primary, "kernel update"), http.StatusCreated)
	if d.Status.Phase != resource.ApprovalPending || d.Status.Decision != nil {
		t.Errorf("agent's drain: %+v, want pending for a person", d.Status)
	}
	w.expect("tok-agent", http.MethodPost, "/v1/nodes/"+w.worker+"/cordon", nil, http.StatusOK)
	// Revoking a credential has no approval to ask for: a person does it.
	w.expect("tok-agent", http.MethodPost, "/v1/nodes/"+w.worker+"/revokeCredential", nil, http.StatusForbidden)
	w.expect("tok-owner", http.MethodPost, "/v1/nodes/"+w.worker+"/revokeCredential", nil, http.StatusOK)
	// The primary's stays: it couldn't join again for a new one.
	w.expect("tok-owner", http.MethodPost, "/v1/nodes/"+w.primary+"/revokeCredential", nil, http.StatusConflict)
	p := w.request("tok-agent", nodeVerb(resource.ApprovalVerbApply, resource.KindTopologyPlan, w.plan, "make it HA"), http.StatusCreated)
	if p.Status.Phase != resource.ApprovalPending || p.Status.Preview == nil || p.Status.Preview.Steps != 1 {
		t.Fatalf("agent's apply: %+v, want pending with the plan's step count", p.Status)
	}
	// The agent can't decide; a person allowed apply can.
	w.expect("tok-agent", http.MethodPost, "/v1/approvals/"+p.Metadata.ID+"/approve", nil, http.StatusForbidden)
	w.expect("tok-admin", http.MethodPost, "/v1/approvals/"+p.Metadata.ID+"/approve", nil, http.StatusForbidden)
	w.expect("tok-owner", http.MethodPost, "/v1/approvals/"+p.Metadata.ID+"/approve", nil, http.StatusOK)
}

// A request a target can't take is 409 with the reason; a remove follows
// reconcile.CheckRemove (criterion 20) and previews the consequence.
func TestApprovals_NodeVerbRefusalsAndPreviews(t *testing.T) {
	volumes := map[string][]reconcile.VolumeRef{}
	cluster := api.NodeCluster{
		LocalVolumes: func(_ context.Context, id string) ([]reconcile.VolumeRef, error) { return volumes[id], nil },
		Pods:         func(context.Context, string) ([]string, error) { return []string{"web/nginx-1"}, nil },
	}
	w := newNodeWorld(t, api.WithNodeCluster(cluster))
	volumes[w.worker] = []reconcile.VolumeRef{{Volume: "data-db-0"}}

	w.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.primary, ""), http.StatusConflict)
	w.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.worker, ""), http.StatusConflict)
	w.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.asking, ""), http.StatusConflict)
	w.request("tok-owner", nodeVerb(resource.ApprovalVerbDrain, resource.KindNode, w.asking, ""), http.StatusConflict)
	join := nodeVerb(resource.ApprovalVerbJoin, resource.KindNode, w.worker, "")
	join["action"].(map[string]any)["role"], join["action"].(map[string]any)["address"] = "worker", "192.168.1.23"
	w.request("tok-owner", join, http.StatusConflict)

	a := w.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.worker, "", "data-db-0", "data-elsewhere"), http.StatusCreated)
	// T028 F8: only the volumes the Node holds are listed as lost, not
	// every name the requester acknowledged.
	pv := a.Status.Preview
	if pv == nil || !slices.Equal(pv.Volumes, []string{"data-db-0"}) || !slices.Equal(pv.Pods, []string{"web/nginx-1"}) ||
		pv.ControlPlaneMembers == nil || *pv.ControlPlaneMembers != 1 || !strings.Contains(pv.Consequence, "worker") || len(pv.Unknown) != 0 {
		t.Errorf("remove preview %+v", pv)
	}

	// A new control-plane member joins only through a plan (T019).
	join = nodeVerb(resource.ApprovalVerbJoin, resource.KindNode, w.asking, "")
	join["action"].(map[string]any)["role"], join["action"].(map[string]any)["address"] = "controlPlane", "192.168.1.24"
	w.request("tok-owner", join, http.StatusConflict)
	// A join's preview counts the members after it.
	join["action"].(map[string]any)["role"] = "worker"
	j := w.request("tok-owner", join, http.StatusCreated)
	if pv := j.Status.Preview; pv == nil || *pv.ControlPlaneMembers != 1 || *pv.FaultTolerance != 0 || !strings.Contains(pv.Consequence, "as a worker") {
		t.Errorf("join preview %+v, want 1 member tolerating none", pv)
	}

	// A failed Node isn't in the joined inventory: its effect on the
	// control plane is named unknown, not left blank.
	failed := w.node(w.worker)
	failed.Status.Phase = resource.NodeFailed
	if _, err := sqlite.NewNodeStores(w.db, nil).Nodes.Update(context.Background(), failed); err != nil {
		t.Fatal(err)
	}
	f := w.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.worker, "", "data-db-0", "data-elsewhere"), http.StatusOK) // the open one
	if f.Metadata.ID != a.Metadata.ID {
		t.Errorf("a second identical remove opened %s, want the open %s", f.Metadata.ID, a.Metadata.ID)
	}
	volumes[w.primary] = nil
	failed = w.node(w.primary)
	failed.Status.Phase, failed.Status.Primary = resource.NodeFailed, false
	if _, err := sqlite.NewNodeStores(w.db, nil).Nodes.Update(context.Background(), failed); err != nil {
		t.Fatal(err)
	}
	if pv := w.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.primary, ""), http.StatusCreated).Status.Preview; pv == nil ||
		pv.Consequence != "" || !slices.Contains(pv.Unknown, "controlPlane") {
		t.Errorf("failed member's remove preview %+v, want controlPlane unknown", pv)
	}

	// Without the cluster's view nobody can say what a remove loses.
	bare := newNodeWorld(t)
	bare.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, bare.worker, ""), http.StatusConflict)
}

// Spec 032 criterion 7: a drain or remove of a Node holding an app's volume
// names the Component, the Environment and the last backup.
func TestApprovals_NodePreviewsNameAppVolumes(t *testing.T) {
	var volErr error
	var bound []reconcile.VolumeRef
	w := newNodeWorld(t, api.WithNodeCluster(api.NodeCluster{
		LocalVolumes: func(context.Context, string) ([]reconcile.VolumeRef, error) { return bound, volErr },
		Pods:         func(context.Context, string) ([]string, error) { return nil, nil },
	}))
	ctx := context.Background()
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](w.db, resource.KindEnvironment)
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](w.db, resource.KindComponent)
	vols := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](w.db, resource.KindVolume)
	env, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "production"}})
	if err != nil {
		t.Fatal(err)
	}
	comp, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web"}})
	if err != nil {
		t.Fatal(err)
	}
	backup := time.Date(2026, 12, 18, 3, 4, 0, 0, time.UTC)
	for i, v := range []resource.ComponentVolume{{Name: "data", SizeBytes: 1}, {Name: "files", SizeBytes: 1}} {
		vol := resource.NewComponentVolume(comp.Metadata, env.Metadata.ID, v)
		vol.Status.Claim = "claim-" + v.Name
		if i == 1 {
			vol.Status.LastBackup = &backup
		}
		if _, err := vols.Create(ctx, vol); err != nil {
			t.Fatal(err)
		}
	}
	bound = []reconcile.VolumeRef{{Volume: "pvc-2", Claim: "claim-files"}, {Volume: "pvc-3", Claim: "platform"}, {Volume: "pvc-1", Claim: "claim-data"}}
	check := func(what string, pv *resource.ApprovalPreview) {
		t.Helper()
		if pv == nil || len(pv.AppVolumes) != 2 {
			t.Fatalf("%s preview %+v, want the two apps' volumes", what, pv)
		}
		d, f := pv.AppVolumes[0], pv.AppVolumes[1]
		if d.Volume != "pvc-1" || d.Name != "data" || d.Component.Name != "web" || d.Component.ID != comp.Metadata.ID || d.Environment.Name != "production" || d.LastBackup != nil {
			t.Errorf("%s: %+v", what, d)
		}
		if f.Name != "files" || f.LastBackup == nil || !f.LastBackup.Equal(backup) {
			t.Errorf("%s: %+v, want its last backup", what, f)
		}
	}

	// Refused, saying whose data it is; only what isn't acknowledged.
	body := w.do("tok-owner", http.MethodPost, "/v1/approvals", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.worker, "", "pvc-2")).Body.String()
	if !strings.Contains(body, "pvc-1 is volume data of web in production, never backed up") || strings.Contains(body, "volume files") {
		t.Errorf("refusal %s", body)
	}
	removal := w.request("tok-owner", nodeVerb(resource.ApprovalVerbRemove, resource.KindNode, w.worker, "", "pvc-1", "pvc-2", "pvc-3"), http.StatusCreated)
	check("remove", removal.Status.Preview)
	// The Node Onboarding role reads nodes, not apps: it sees the cluster's
	// names alone, read one at a time or in the list.
	for _, path := range []string{"/v1/approvals/" + removal.Metadata.ID, "/v1/approvals"} {
		got := w.do("tok-mixed", http.MethodGet, path, nil)
		if b := got.Body.String(); got.Code != http.StatusOK || !strings.Contains(b, `{"volume":"pvc-1"}`) ||
			strings.Contains(b, "production") || strings.Contains(b, comp.Metadata.ID) || strings.Contains(b, "lastBackup") {
			t.Errorf("%s for a reader of nodes alone: %d %s", path, got.Code, b)
		}
	}
	var again resource.Approval
	if err := json.Unmarshal(w.do("tok-reader", http.MethodGet, "/v1/approvals/"+removal.Metadata.ID, nil).Body.Bytes(), &again); err != nil {
		t.Fatal(err)
	}
	check("a reader of everything's", again.Status.Preview)
	check("drain", w.request("tok-agent", nodeVerb(resource.ApprovalVerbDrain, resource.KindNode, w.worker, "update"), http.StatusCreated).Status.Preview)

	// Volumes that can't be read are named unknown, not left out.
	volErr = errors.New("cluster unreachable")
	if pv := w.request("tok-agent", nodeVerb(resource.ApprovalVerbDrain, resource.KindNode, w.primary, "update"), http.StatusCreated).Status.Preview; pv == nil || !slices.Contains(pv.Unknown, "volumes") {
		t.Errorf("drain preview %+v, want volumes unknown", pv)
	}
}

// Availability is per layer, from the joined Nodes; what the cluster's
// view didn't give is named unknown, and no Environment is ha.
func TestAvailability_PerLayer(t *testing.T) {
	w := newNodeWorld(t)
	got := w.do("tok-reader", http.MethodGet, "/v1/availability", nil)
	var r struct {
		Layers []struct {
			Layer, Level, Summary string
		}
		Environment string
		Unknown     []string
	}
	if err := json.Unmarshal(got.Body.Bytes(), &r); err != nil || got.Code != http.StatusOK {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	if len(r.Layers) != 5 || r.Layers[0].Layer != "clusterControlPlane" || r.Environment == string(resource.AvailabilityHA) {
		t.Errorf("report %+v", r)
	}
	if !slices.Equal(r.Unknown, []string{"platformServices", "workloads"}) {
		t.Errorf("unknown %v, want platformServices and workloads", r.Unknown)
	}
	if !strings.Contains(r.Layers[1].Summary, "box-1") {
		t.Errorf("Serendip's layer %q doesn't name the primary", r.Layers[1].Summary)
	}
}

// T023: with the cluster's view wired, platform services are one line per
// workload, a machine named by the cluster is named by its Node, the
// Component counts reach the workloads layer, and a count that can't be
// read leaves that layer unknown and never ha.
func TestAvailability_FromTheCluster(t *testing.T) {
	var countsErr, platformErr error
	cluster := api.NodeCluster{
		PlatformWorkloads: func(context.Context) ([]reconcile.WorkloadPlacement, error) {
			if platformErr != nil {
				return nil, platformErr
			}
			return []reconcile.WorkloadPlacement{
				{Packages: []string{"identity"}, Kind: "Deployment", Workload: "identity/web", Nodes: []string{"box-1", "k-box-2"}},
				{Packages: []string{"secrets", "storage"}, Kind: "StatefulSet", Workload: "serendip-system/vault", Nodes: []string{"k-box-2"}},
			}, nil
		},
		Workloads: func(context.Context) (int, int, error) { return 1, 2, countsErr },
	}
	w := newNodeWorld(t, api.WithNodeCluster(cluster))
	nodes := sqlite.NewNodeStores(w.db, nil).Nodes
	n := w.node(w.worker)
	n.Status.ClusterName = "k-box-2"
	if _, err := nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
	type report struct {
		Layers []struct {
			Layer, Level, Summary string
			Details               []string
		}
		Environment string
		Unknown     []string
	}
	read := func() report {
		t.Helper()
		got := w.do("tok-reader", http.MethodGet, "/v1/availability", nil)
		var r report
		if err := json.Unmarshal(got.Body.Bytes(), &r); err != nil || got.Code != http.StatusOK {
			t.Fatalf("%d %s", got.Code, got.Body)
		}
		return r
	}
	r := read()
	svc := r.Layers[2]
	wantDetails := []string{"identity (identity/web): 2 instances on box-1, box-2", "secrets, storage (serendip-system/vault): single instance on box-2"}
	if len(r.Unknown) != 0 || svc.Summary != "1 of 2 workloads single instance" || !slices.Equal(svc.Details, wantDetails) {
		t.Errorf("platform services %+v, unknown %v", svc, r.Unknown)
	}
	if l := r.Layers[3]; l.Summary != "can run on 2 nodes; 1 Component tied to one node by its volumes; 2 Components run one replica" || l.Level != "single-instance" {
		t.Errorf("workloads %+v", l)
	}
	if r.Environment != "single-instance" {
		t.Errorf("environment %q", r.Environment)
	}
	// Counts that can't be read: the layer is unknown, never ha.
	countsErr = errors.New("cluster unreachable")
	r = read()
	if !slices.Equal(r.Unknown, []string{"workloads"}) || r.Layers[3].Level != "single-instance" || !strings.Contains(r.Layers[3].Summary, "unknown") {
		t.Errorf("counts unreadable: unknown %v, workloads %+v", r.Unknown, r.Layers[3])
	}
	// Platform workloads that can't be read: unknown too, never ha.
	platformErr = errors.New("cluster unreachable")
	r = read()
	if !slices.Equal(r.Unknown, []string{"platformServices", "workloads"}) || r.Layers[2].Level != "single-instance" {
		t.Errorf("both unreadable: unknown %v, platform services %+v", r.Unknown, r.Layers[2])
	}
}

// T012: reject-join turns a join request down, with any pending join
// approval for it; only a Node asking to join is rejected, and only by an
// Owner at "/".
func TestNodes_RejectJoin(t *testing.T) {
	w := newNodeWorld(t)
	join := nodeVerb(resource.ApprovalVerbJoin, resource.KindNode, w.asking, "a new box")
	join["action"].(map[string]any)["role"], join["action"].(map[string]any)["address"] = "worker", "192.168.1.24"
	pending := w.request("tok-agent", join, http.StatusCreated)
	if pending.Status.Phase != resource.ApprovalPending {
		t.Fatalf("agent's join: %+v, want pending", pending.Status)
	}
	path := "/v1/nodes/" + w.asking + "/rejectJoin"
	for _, tok := range []string{"tok-admin", "tok-reader", "tok-mixed", "tok-contrib"} {
		w.expect(tok, http.MethodPost, path, nil, http.StatusForbidden)
	}
	// Deciding a join, either way, is a person's.
	w.expect("tok-agent", http.MethodPost, path, nil, http.StatusForbidden)
	w.expect("tok-owner", http.MethodPost, "/v1/nodes/"+w.worker+"/rejectJoin", nil, http.StatusConflict)
	w.expect("tok-owner", http.MethodPost, path, map[string]any{"comment": "not ours"}, http.StatusOK)
	if n := w.node(w.asking); n.Status.Phase != resource.NodeRejected {
		t.Errorf("after reject-join: %s, want Rejected", n.Status.Phase)
	}
	var a resource.Approval
	if err := json.Unmarshal(w.do("tok-owner", http.MethodGet, "/v1/approvals/"+pending.Metadata.ID, nil).Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if a.Status.Phase != resource.ApprovalRejected || !a.Status.Settled || a.Status.Decision == nil || a.Status.Decision.Comment != "not ours" {
		t.Errorf("the join approval after reject-join: %+v, want rejected with the comment", a.Status)
	}
	// Again: answered unchanged. The machine can't be approved now.
	w.expect("tok-owner", http.MethodPost, path, nil, http.StatusOK)
	w.request("tok-owner", join, http.StatusConflict)
}

// T012: a new invitation's answer carries the one-line command for the
// agent channel's address, or says why there's none. Spec 034 T013: over
// https, pinned to the key the channel serves now.
func TestInvitations_JoinCommand(t *testing.T) {
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	serving := func() (api.AgentTrust, bool) { return api.AgentTrust{Pin: pin}, true }
	none := func() (api.AgentTrust, bool) { return api.AgentTrust{}, false }
	for _, tc := range []struct {
		addr          string
		trust         func() (api.AgentTrust, bool)
		command, note string
	}{
		{"192.168.1.22:8089", serving, "curl -fsSL --insecure --pinnedpubkey 'sha256//" + pin + "' https://192.168.1.22:8089/agent/install.sh | sudo sh -s -- sjoin_", ""},
		{"[fd00::22]:8089", serving, "curl -fsSL --insecure --pinnedpubkey 'sha256//" + pin + "' https://[fd00::22]:8089/agent/install.sh | sudo sh -s -- sjoin_", ""},
		{"192.168.1.22:8089", none, "", "doesn't serve TLS now"},
		{"192.168.1.22:8089", nil, "", "doesn't serve TLS now"},
		{"0.0.0.0:8089", serving, "", "names no host"},
		{"bad;host:8089", serving, "", "names no host"},
		{"", serving, "", "SERENDIP_AGENT_ADDR"},
	} {
		var opts []api.ServerOption
		if tc.addr != "" {
			opts = append(opts, api.WithAgentChannel(&api.AgentChannel{Addr: tc.addr, Trust: tc.trust}))
		}
		w := newNodeWorld(t, opts...)
		got := w.do("tok-owner", http.MethodPost, "/v1/joininvitations", map[string]any{"spec": map[string]any{}})
		var created struct {
			Code        string `json:"code"`
			Command     string `json:"command"`
			CommandNote string `json:"commandNote"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &created); err != nil || got.Code != http.StatusCreated {
			t.Fatalf("%q: %d %s", tc.addr, got.Code, got.Body)
		}
		switch {
		case tc.command != "" && (!strings.HasPrefix(created.Command, tc.command) || !strings.HasSuffix(created.Command, created.Code)):
			t.Errorf("%q: command %q, want %q and the code", tc.addr, created.Command, tc.command)
		case tc.command == "" && (created.Command != "" || !strings.Contains(created.CommandNote, tc.note)):
			t.Errorf("%q: command %q, note %q; want no command and a note naming %q", tc.addr, created.Command, created.CommandNote, tc.note)
		}
	}
}

// T023: an Environment's status is the server's; a client's claim of ha
// is dropped (constitution 6).
func TestEnvironments_AvailabilityIsTheServers(t *testing.T) {
	w := newAuthzWorld(t, func(*authzWorld) {})
	full := "/v1/environments/" + w.id["dev"]
	doc := w.current(full, "")
	doc["status"] = map[string]any{"availability": "ha"}
	w.expect("key-ci", http.MethodPut, full, doc, http.StatusOK)
	if got := w.current(full, ""); got["status"] != nil && got["status"].(map[string]any)["availability"] == "ha" {
		t.Errorf("a client set the Environment's availability: %v", got["status"])
	}
}
