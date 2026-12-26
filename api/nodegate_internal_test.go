package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 031 T009: the node credential, the middleware and nodeGate
// (plan decision 3; criterion 23, unit).

type nodeWorld struct {
	// h is the console's listener, agent the agent channel's.
	h, agent http.Handler
	stores   sqlite.NodeStores
	db       *sql.DB
	// tokens and ids by node name.
	token, id map[string]string
}

func newNodeWorld(t *testing.T, names ...string) *nodeWorld {
	t.Helper()
	ctx := audit.WithActor(context.Background(), "person:owner")
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	w := &nodeWorld{db: db, stores: sqlite.NewNodeStores(db, bus), token: map[string]string{}, id: map[string]string{}}
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus)
	for _, name := range names {
		err := sqlite.NewDB(db).Atomically(ctx, func(tx store.Tx) error {
			n, err := w.stores.Nodes.CreateIn(ctx, tx, resource.Node{Metadata: resource.Metadata{Name: name},
				Status: resource.NodeStatus{Phase: resource.NodeRequested}})
			if err != nil {
				return err
			}
			tok, err := issueNodeAgent(ctx, tx, db, assignments, n)
			w.token[name], w.id[name] = tok, n.Metadata.ID
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	ch := &AgentChannel{}
	w.h = NewServer(db, bus, map[string]string{"key-owner": "owner"}, nil, nil, nil, nil, WithAgentChannel(ch)).Handler
	w.agent = viaTLS(ch.Handler())
	return w
}

func (w *nodeWorld) do(t *testing.T, token, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	w.listenerFor(path).ServeHTTP(rec, req)
	return rec
}

// listenerFor is the listener a path is served on: the agent channel's
// for the agent's paths, the console's for everything else.
func (w *nodeWorld) listenerFor(path string) http.Handler {
	if strings.HasPrefix(path, "/v1/agent/") || strings.HasPrefix(path, "/agent/") {
		return w.agent
	}
	return w.h
}

func TestNodeToken_ReachesOnlyItsOwnAgentRoutes(t *testing.T) {
	w := newNodeWorld(t, "worker-1", "worker-2")
	tok, own, other := w.token["worker-1"], w.id["worker-1"], w.id["worker-2"]

	// Its own Node's agent routes pass the gate and the policy, to their
	// handlers (an unknown operation is the handler's 404).
	for pattern := range agentRouteRules() {
		method, path, _ := strings.Cut(pattern, " ")
		path = strings.ReplaceAll(strings.ReplaceAll(path, "{id}", own), "{opId}", "op-1")
		if rec := w.do(t, tok, method, path); rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden || rec.Code == http.StatusMethodNotAllowed {
			t.Errorf("own %s %s = %d, want it through to the handler: %s", method, path, rec.Code, rec.Body)
		}
	}
	refused := []struct{ method, path string }{
		{http.MethodPost, "/v1/agent/nodes/" + other + "/heartbeat"},
		{http.MethodGet, "/v1/agent/nodes/" + other + "/operations"},
		{http.MethodGet, "/v1/nodes"},
		{http.MethodGet, "/v1/nodes/" + own},
		{http.MethodPut, "/v1/nodes/" + own},
		{http.MethodGet, "/v1/session"},
		{http.MethodGet, "/v1/authorization/permissions"},
		{http.MethodPost, "/v1/approvals"},
		{http.MethodGet, "/v1/no-such-route"},
	}
	for _, c := range refused {
		if rec := w.do(t, tok, c.method, c.path); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s = %d, want 403: %s", c.method, c.path, rec.Code, rec.Body)
		}
	}
	// A refused mutation is audited under the node's actor.
	var n int
	if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE actor = 'node:worker-1' AND policy_decision LIKE 'deny:%'`).Scan(&n); err != nil || n == 0 {
		t.Errorf("refused node writes audited %d times (%v), want some", n, err)
	}
}

func TestAgentRoutes_RefuseEveryoneButTheNode(t *testing.T) {
	w := newNodeWorld(t, "worker-1")
	// An Owner at "/" holds "*", so only the gate keeps a person from
	// speaking as a machine.
	rec := w.do(t, "key-owner", http.MethodPost, "/v1/agent/nodes/"+w.id["worker-1"]+"/heartbeat")
	if rec.Code != http.StatusForbidden {
		t.Errorf("Owner heartbeat = %d, want 403: %s", rec.Code, rec.Body)
	}
	if rec := w.do(t, "key-owner", http.MethodGet, "/v1/nodes/"+w.id["worker-1"]); rec.Code != http.StatusOK {
		t.Errorf("Owner reads the Node = %d, want 200: %s", rec.Code, rec.Body)
	}
}

func TestNodeToken_RevokedIsRefusedOnItsNextRequest(t *testing.T) {
	w := newNodeWorld(t, "worker-1")
	path := "/v1/agent/nodes/" + w.id["worker-1"] + "/heartbeat"
	if rec := w.do(t, w.token["worker-1"], http.MethodPost, path); rec.Code != http.StatusNoContent {
		t.Fatalf("before revoke = %d: %s", rec.Code, rec.Body)
	}
	if _, err := sqlite.RevokeNodeCredential(context.Background(), w.db, w.id["worker-1"]); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{w.token["worker-1"], sqlite.NodeTokenPrefix + "unknown", sqlite.NodeTokenPrefix} {
		rec := w.do(t, tok, http.MethodPost, path)
		var p struct{ Detail string }
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		if rec.Code != http.StatusUnauthorized || p.Detail != "missing or invalid bearer token" {
			t.Errorf("token %.10s… = %d %q, want 401 with the generic detail", tok, rec.Code, p.Detail)
		}
	}
}

func TestNodeAgentAssignment_IsTheNodesOwnAtItsNode(t *testing.T) {
	w := newNodeWorld(t, "worker-1", "worker-2")
	db := w.db
	engine, stop := NewPolicyEngine(db, event.NewInProcessBus())
	defer stop()
	ctx := context.Background()
	me := policy.Principal{Type: resource.PrincipalNode, ID: w.id["worker-1"]}
	act := nodeAgentAction("heartbeat/action")
	cases := []struct {
		name string
		act  policy.Action
		at   resource.Scope
		want bool
	}{
		{"own heartbeat", act, resource.Scope{Kind: resource.KindNode, ID: w.id["worker-1"]}, true},
		{"another Node's heartbeat", act, resource.Scope{Kind: resource.KindNode, ID: w.id["worker-2"]}, false},
		{"read its Node", policy.Action{Name: policy.ActionNodesRead}, resource.Scope{Kind: resource.KindNode, ID: w.id["worker-1"]}, false},
		{"anything at /", policy.Action{Name: "serendip/nodes/read"}, resource.RootScope, false},
	}
	for _, c := range cases {
		d, err := engine.Decide(ctx, me, c.act, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Effect == policy.Allow; got != c.want {
			t.Errorf("%s: allowed %t, want %t", c.name, got, c.want)
		}
	}
	// The assignment is valid by the engine's own rule for Node Agent.
	a := nodeAgentAssignment(w.id["worker-1"], "worker-1")
	if a.Spec.Scope.ID != a.Spec.Principal.ID || a.Spec.RoleDefinitionID != policy.NodeAgentRoleID {
		t.Errorf("assignment %+v isn't the node's own at its Node", a.Spec)
	}
}

func TestIsAgentRoute(t *testing.T) {
	for pattern := range agentRouteRules() {
		if !isAgentRoute(pattern) {
			t.Errorf("%s isn't an agent route", pattern)
		}
	}
	for _, p := range []string{"GET /v1/nodes/{id}", "POST /v1/nodes", "/", "GET /v1/agent"} {
		if isAgentRoute(p) {
			t.Errorf("%s is an agent route", p)
		}
	}
}
