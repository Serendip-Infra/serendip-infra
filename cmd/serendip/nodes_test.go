package main

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/api/catalog"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 031 T012: the node commands through the catalogue (plan decision
// 16). A new invitation prints its one-line command; the shortcuts file
// approval requests; reject-join turns a request down.
func TestNodeCommands(t *testing.T) {
	pin := base64.StdEncoding.EncodeToString(make([]byte, 32))
	w := newWorldWith(t, nil, api.WithAgentChannel(&api.AgentChannel{Addr: "192.168.1.22:8089",
		Trust: func() (api.AgentTrust, bool) { return api.AgentTrust{Pin: pin}, true }}))
	owner := map[string]string{"SERENDIP_TOKEN": "at-1"}
	ctx := context.Background()
	nodes := sqlite.NewNodeStores(w.db, nil).Nodes
	mk := func(name string, spec resource.NodeSpec, phase resource.NodePhase) string {
		t.Helper()
		n, err := nodes.Create(ctx, resource.Node{Metadata: resource.Metadata{Name: name}, Spec: spec, Status: resource.NodeStatus{Phase: phase,
			Compatibility: []resource.CompatibilityFinding{{Code: "os", OK: true, Message: "operating system: linux"}}, Recommendation: &resource.NodeRecommendation{Role: resource.NodeRoleWorker}}})
		if err != nil {
			t.Fatal(err)
		}
		return n.Metadata.ID
	}
	joined := mk("box-2", resource.NodeSpec{Role: resource.NodeRoleWorker, Address: "192.168.1.23"}, resource.NodeJoined)
	asking := mk("box-3", resource.NodeSpec{}, resource.NodeRequested)
	other := mk("box-4", resource.NodeSpec{}, resource.NodeRequested)

	r := w.cli(owner, "", "node", "invite", "create")
	if r.code != exitOK || !strings.Contains(r.stdout, "\n  curl -fsSL --insecure --pinnedpubkey 'sha256//"+pin+"' https://192.168.1.22:8089/agent/install.sh | sudo sh -s -- sjoin_") {
		t.Errorf("node invite create: %d %q %s", r.code, r.stdout, r.stderr)
	}
	if r := w.cli(owner, "", "node", "list"); r.code != exitOK || !strings.Contains(r.stdout, "box-3") {
		t.Errorf("node list: %d %q %s", r.code, r.stdout, r.stderr)
	}
	r = w.cli(owner, "", "node", "drain", joined, "--json")
	if r.code != exitOK || !strings.Contains(r.stdout, `"verb": "drain"`) || !strings.Contains(r.stdout, `"phase": "Approved"`) {
		t.Errorf("node drain: %d %q %s", r.code, r.stdout, r.stderr)
	}
	r = w.cli(owner, "", "node", "approve-join", other, "--role", "worker", "--address", "192.168.1.25", "--json")
	if r.code != exitOK || !strings.Contains(r.stdout, `"verb": "join"`) || !strings.Contains(r.stdout, `"role": "worker"`) {
		t.Errorf("node approve-join: %d %q %s", r.code, r.stdout, r.stderr)
	}
	if r := w.cli(owner, "", "node", "reject-join", asking, "--comment", "not ours"); r.code != exitOK {
		t.Errorf("node reject-join: %d %s", r.code, r.stderr)
	}
	if n, _ := nodes.Get(ctx, asking); n.Status.Phase != resource.NodeRejected {
		t.Errorf("after reject-join: %s, want Rejected", n.Status.Phase)
	}
	if r := w.cli(owner, "", "node", "reject-join", joined); r.code != exitConflict {
		t.Errorf("reject-join of a joined Node: %d %s, want a conflict", r.code, r.stderr)
	}
	// The help names the Node by position, like a path parameter.
	if r := w.cli(nil, "", "node", "remove", "--help"); !strings.Contains(r.stdout, "serendip node remove <id>") ||
		!strings.Contains(r.stdout, "--acknowledgeVolumes VALUE (repeatable)") {
		t.Errorf("node remove --help: %q", r.stdout)
	}
}

// No MCP tool creates an invitation (its answer is a credential), and the
// node shortcuts stay on the CLI: an assistant asks through
// approvals_request, which offers no join.
func TestNodeToolsOnMCP(t *testing.T) {
	for _, op := range catalog.Operations() {
		if !op.MCP {
			continue
		}
		if op.Method == "POST" && op.Path == "/v1/joininvitations" {
			t.Errorf("%s creates an invitation on MCP", op.Name)
		}
		if strings.HasPrefix(op.Name, "nodes_") || op.Name == "topologyplans_apply" {
			t.Errorf("%s is an MCP tool", op.Name)
		}
	}
	req, _ := catalog.Lookup("approvals_request")
	if _, err := req.Request(map[string]any{"verb": "join", "kind": "Node", "id": "n1"}); err == nil {
		t.Error("approvals_request asked for a join")
	}
	for _, verb := range []string{"drain", "remove", "apply"} {
		if _, err := req.Request(map[string]any{"verb": verb, "kind": "Node", "id": "n1"}); err != nil {
			t.Errorf("approvals_request --verb %s: %v", verb, err)
		}
	}
}
