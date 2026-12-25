package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 031 T010: the agent channel (plan decisions 6 and 7; criterion 2,
// unit).

type channelWorld struct {
	db         *sql.DB
	stores     sqlite.NodeStores
	console    http.Handler // the 127.0.0.1 listener, with the web console
	agent      http.Handler // the agent listener, over TLS
	agentPlain http.Handler // the agent listener, over plain HTTP
	heartbeats *reconcile.NodeHeartbeats
	binaries   string
	clock      time.Time
	ch         *agentChannel
	public     *AgentChannel
	// trust is what the channel's TLS serves; nil serves nothing.
	trust *channelCA
}

func newChannelWorld(t *testing.T) *channelWorld {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "channel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	w := &channelWorld{db: db, stores: sqlite.NewNodeStores(db, bus), heartbeats: reconcile.NewNodeHeartbeats(),
		binaries: t.TempDir(), clock: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	origin, _ := url.Parse("http://localhost:8088")
	shell := http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) { rw.Write([]byte("<html>console</html>")) })
	console := &Console{Handler: shell, Origin: origin, Sessions: NewSessions(SessionConfig{})}
	ca := newChannelCA(t, "192.168.1.22")
	w.trust = &ca
	c := &AgentChannel{Binaries: w.binaries, Heartbeats: w.heartbeats, Trust: func() (AgentTrust, bool) {
		if w.trust == nil {
			return AgentTrust{}, false
		}
		return w.trust.trust()
	}}
	srv := NewServer(db, bus, map[string]string{"key-owner": "owner"}, nil, nil, nil, console, WithAgentChannel(c))
	w.console, w.agent, w.agentPlain = srv.Handler, viaTLS(c.Handler()), c.Handler()
	// The channel's clock, for expiry and the heartbeat's persistence.
	w.ch, w.public = c.ch, c
	w.ch.now = func() time.Time { return w.clock }
	return w
}

// invite stores an invitation with code, in phase, expiring in ttl.
func (w *channelWorld) invite(t *testing.T, code string, phase resource.InvitationPhase, ttl time.Duration) resource.JoinInvitation {
	t.Helper()
	ctx := audit.WithActor(context.Background(), "person:owner")
	inv, err := w.stores.Invitations.Create(ctx, resource.JoinInvitation{Metadata: resource.Metadata{Name: "inv"},
		Spec:   resource.JoinInvitationSpec{ExpiresAt: w.clock.Add(ttl)},
		Status: resource.JoinInvitationStatus{Phase: phase, CodeHash: resource.InvitationCodeHash(code)}})
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// sendPlain sends to the agent listener over plain HTTP.
func (w *channelWorld) sendPlain(t *testing.T, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return w.send(t, w.agentPlain, token, method, path, body)
}

// write puts a binary in the channel's binaries directory.
func (w *channelWorld) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.binaries, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// storeAll lists everything.
var storeAll = store.ListOptions{}

func (w *channelWorld) send(t *testing.T, h http.Handler, token, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var b []byte
	switch v := body.(type) {
	case nil:
	case string:
		b = []byte(v)
	default:
		b, _ = json.Marshal(v)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(b))
	req.RemoteAddr = "192.168.1.50:40000"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

var goodReport = resource.NodeReport{OS: "Ubuntu 24.04", Kernel: "6.8.0", Arch: "amd64", InitSystem: "systemd",
	Hostname: "Worker-1", Addresses: []string{"192.168.1.50/24"}, AgentVersion: "0.31.0"}

// join redeems code as name and returns the answer.
func (w *channelWorld) join(t *testing.T, code, name string) (joinAnswer, *httptest.ResponseRecorder) {
	t.Helper()
	rec := w.send(t, w.agent, "", http.MethodPost, "/agent/join", joinRequest{Code: code, Name: name, Report: goodReport,
		Hardware: resource.NodeHardware{CPUCores: 4, MemoryBytes: 8 << 30, DiskType: "nvme", DiskBytes: 128 << 30}})
	var a joinAnswer
	_ = json.Unmarshal(rec.Body.Bytes(), &a)
	return a, rec
}

func TestRedeem_CreatesARequestedNodeWithItsCredential(t *testing.T) {
	w := newChannelWorld(t)
	inv := w.invite(t, "code-1", resource.InvitationActive, time.Hour)
	a, rec := w.join(t, "code-1", "")
	if rec.Code != http.StatusCreated {
		t.Fatalf("join = %d: %s", rec.Code, rec.Body)
	}
	if a.Name != "worker-1" || !strings.HasPrefix(a.Credential, sqlite.NodeTokenPrefix) {
		t.Fatalf("answer = %+v, want the host name lower-cased and a node credential", a)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Error("the answer with the credential may be cached")
	}
	n, err := w.stores.Nodes.Get(context.Background(), a.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	if n.Status.Phase != resource.NodeRequested || n.Status.InvitationID != inv.Metadata.ID || n.Status.MemoryBytes != 8<<30 ||
		n.Status.Report == nil || n.Status.AgentVersion != "0.31.0" || n.Spec.Role != "" {
		t.Errorf("node = %+v, want Requested with the report and hardware, no role", n)
	}
	got, _ := w.stores.Invitations.Get(context.Background(), inv.Metadata.ID)
	if got.Status.Phase != resource.InvitationUsed || got.Status.UsedBy != a.NodeID {
		t.Errorf("invitation = %+v, want Used by the Node", got.Status)
	}
	// The credential works on the node's own routes, through the agent
	// listener.
	if rec := w.send(t, w.agent, a.Credential, http.MethodGet, "/v1/agent/nodes/"+a.NodeID+"/operations", nil); rec.Code != http.StatusOK {
		t.Errorf("operations with the new credential = %d: %s", rec.Code, rec.Body)
	}
	// The Node is audited as the machine, on the agent interface.
	var actor, iface string
	if err := w.db.QueryRow(`SELECT actor, interface FROM audit_log WHERE kind = 'Node' AND resource_id = ?`, a.NodeID).Scan(&actor, &iface); err != nil || actor != "node:worker-1" || iface != AgentInterfaceName {
		t.Errorf("Node's audit = %q via %q (%v), want node:worker-1 via agent", actor, iface, err)
	}
	// Each of the redemption's writes names the invitation as its decision
	// (constitution 8; T026 found none).
	rows, err := w.db.Query(`SELECT kind, COALESCE(policy_decision, '') FROM audit_log WHERE actor = 'node:worker-1' AND kind IN ('Node', 'RoleAssignment', 'NodeCredential', 'JoinInvitation')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	kinds := map[string]bool{}
	for rows.Next() {
		var kind, decision string
		if err := rows.Scan(&kind, &decision); err != nil {
			t.Fatal(err)
		}
		kinds[kind] = true
		if !strings.HasPrefix(decision, "allow: invitation ") || !strings.HasSuffix(decision, " redeemed") {
			t.Errorf("%s's audit decision = %q, want the invitation", kind, decision)
		}
	}
	if len(kinds) != 4 {
		t.Errorf("audited kinds = %v, want Node, RoleAssignment, NodeCredential and JoinInvitation", kinds)
	}
}

func TestRedeem_SpentCodesGetOneAnswerAndTheirOwnReason(t *testing.T) {
	w := newChannelWorld(t)
	w.invite(t, "used", resource.InvitationActive, time.Hour)
	if _, rec := w.join(t, "used", "first"); rec.Code != http.StatusCreated {
		t.Fatalf("first redemption = %d: %s", rec.Code, rec.Body)
	}
	w.invite(t, "expired", resource.InvitationActive, time.Minute)
	w.invite(t, "revoked", resource.InvitationRevoked, time.Hour)
	w.invite(t, "active", resource.InvitationActive, time.Hour)
	w.clock = w.clock.Add(2 * time.Minute)

	cases := []struct{ code, reason string }{{"used", "used"}, {"expired", "expired"}, {"revoked", "revoked"}, {"wrong", "unknown"}}
	var bodies []string
	for _, c := range cases {
		_, rec := w.join(t, c.code, "again-"+c.reason)
		var p struct{ Title, Detail string }
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s code = %d, want 401: %s", c.code, rec.Code, rec.Body)
		}
		bodies = append(bodies, p.Title+"|"+p.Detail)
		// The audit row says which.
		var n int
		if err := w.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'JoinInvitation' AND policy_decision = ?`,
			"deny: redeem refused: "+c.reason).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: %d audit rows with its reason (%v), want 1", c.code, n, err)
		}
		// And so does the status check, by the code's hash.
		rec = w.send(t, w.agent, "", http.MethodPost, "/agent/join/status", joinStatusRequest{CodeHash: resource.InvitationCodeHash(c.code)})
		var st map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &st)
		if st["state"] != c.reason {
			t.Errorf("status of %s = %v, want %s", c.code, st, c.reason)
		}
	}
	for _, b := range bodies[1:] {
		if b != bodies[0] {
			t.Errorf("refusals differ on the wire: %q vs %q", b, bodies[0])
		}
	}
	rec := w.send(t, w.agent, "", http.MethodPost, "/agent/join/status", joinStatusRequest{CodeHash: resource.InvitationCodeHash("active")})
	if !strings.Contains(rec.Body.String(), `"active"`) {
		t.Errorf("status of a live code = %s", rec.Body)
	}
	// No Node was made by any refused code.
	nodes, _ := w.stores.Nodes.List(context.Background(), store.ListOptions{})
	if len(nodes) != 1 {
		t.Errorf("%d Nodes, want only the first redemption's", len(nodes))
	}
}

func TestRedeem_RefusesATakenNameAndBadReportsWithoutSpendingTheCode(t *testing.T) {
	w := newChannelWorld(t)
	w.invite(t, "a", resource.InvitationActive, time.Hour)
	w.invite(t, "b", resource.InvitationActive, time.Hour)
	if _, rec := w.join(t, "a", "box"); rec.Code != http.StatusCreated {
		t.Fatalf("first = %d", rec.Code)
	}
	if _, rec := w.join(t, "b", "box"); rec.Code != http.StatusConflict {
		t.Errorf("same name = %d, want 409: %s", rec.Code, rec.Body)
	}
	bad := goodReport
	bad.Addresses = []string{"not-an-address"}
	rec := w.send(t, w.agent, "", http.MethodPost, "/agent/join", joinRequest{Code: "b", Name: "box-2", Report: bad})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad report = %d, want 400", rec.Code)
	}
	rec = w.send(t, w.agent, "", http.MethodPost, "/agent/join", joinRequest{Code: "b", Name: "Bad Name!", Report: goodReport})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad name = %d, want 400", rec.Code)
	}
	// Code b is still good.
	if _, rec := w.join(t, "b", "box-2"); rec.Code != http.StatusCreated {
		t.Errorf("b after refusals = %d, want 201: %s", rec.Code, rec.Body)
	}
}

func TestRedeem_IsRateLimitedPerAddress(t *testing.T) {
	w := newChannelWorld(t)
	var last int
	for range redeemBurst + 1 {
		_, rec := w.join(t, "nothing", "x")
		last = rec.Code
	}
	if last != http.StatusTooManyRequests {
		t.Errorf("attempt %d = %d, want 429", redeemBurst+1, last)
	}
	w.clock = w.clock.Add(time.Minute)
	if _, rec := w.join(t, "nothing", "x"); rec.Code != http.StatusUnauthorized {
		t.Errorf("a minute later = %d, want 401", rec.Code)
	}
}

func TestListeners_ServeOnlyTheirOwnRoutes(t *testing.T) {
	w := newChannelWorld(t)
	w.invite(t, "c", resource.InvitationActive, time.Hour)
	a, _ := w.join(t, "c", "n1")
	// The console's listener serves no /agent/* and no /v1/agent/*, not
	// even as the console's shell.
	for _, p := range []string{"/agent/install.sh", "/agent/download/linux-amd64", "/agent/join"} {
		for _, m := range []string{http.MethodGet, http.MethodPost} {
			rec := w.send(t, w.console, "", m, p, "{}")
			if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "console") {
				t.Errorf("console listener %s %s = %d %q, want 404", m, p, rec.Code, rec.Body)
			}
		}
	}
	rec := w.send(t, w.console, a.Credential, http.MethodGet, "/v1/agent/nodes/"+a.NodeID+"/operations", nil)
	if rec.Code != http.StatusNotFound {
		t.Errorf("console listener's agent route = %d, want 404", rec.Code)
	}
	// The agent listener serves no console and no other /v1 route.
	for _, p := range []string{"/", "/index.html", "/auth/login", "/healthz", "/v1/nodes", "/v1/session", "/v1/readiness"} {
		rec := w.send(t, w.agent, "key-owner", http.MethodGet, p, nil)
		if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "console") {
			t.Errorf("agent listener GET %s = %d %q, want 404", p, rec.Code, rec.Body)
		}
	}
}

func TestHealthz_AnswersAStableInstanceID(t *testing.T) {
	w := newChannelWorld(t)
	read := func(h http.Handler) string {
		rec := w.send(t, h, "", http.MethodGet, "/healthz", nil)
		var v map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		if rec.Code != http.StatusOK || len(v["instance"]) != 32 {
			t.Fatalf("healthz = %d %s", rec.Code, rec.Body)
		}
		return v["instance"]
	}
	first := read(w.console)
	again := NewServer(w.db, event.NewInProcessBus(), nil, nil, nil, nil, nil).Handler
	if read(again) != first {
		t.Error("the instance ID changed with a new server on the same store")
	}
}

func TestDownload_ServesOnlyTheKnownBinaries(t *testing.T) {
	w := newChannelWorld(t)
	if err := os.WriteFile(filepath.Join(w.binaries, "serendip-agent-linux-arm64"), []byte("ELF-arm64"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.binaries, "secret.txt"), []byte("no"), 0o644); err != nil {
		t.Fatal(err)
	}
	if rec := w.send(t, w.agent, "", http.MethodGet, "/agent/download/linux-arm64", nil); rec.Code != http.StatusOK || rec.Body.String() != "ELF-arm64" {
		t.Errorf("arm64 = %d %q", rec.Code, rec.Body)
	}
	for _, arch := range []string{"linux-amd64", "secret.txt", "..%2fsecret.txt", "windows-amd64"} {
		if rec := w.send(t, w.agent, "", http.MethodGet, "/agent/download/"+arch, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", arch, rec.Code)
		}
	}
}

// joined redeems a fresh code as name and returns its answer.
// setPhase moves a Node to phase, as the reconcilers would.
func (w *channelWorld) setPhase(t *testing.T, id string, phase resource.NodePhase) {
	t.Helper()
	n, err := w.stores.Nodes.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	n.Status.Phase = phase
	if _, err := w.stores.Nodes.Update(context.Background(), n); err != nil {
		t.Fatal(err)
	}
}

func (w *channelWorld) joined(t *testing.T, name string) joinAnswer {
	t.Helper()
	w.invite(t, "code-"+name, resource.InvitationActive, time.Hour)
	a, rec := w.join(t, "code-"+name, name)
	if rec.Code != http.StatusCreated {
		t.Fatalf("join %s = %d: %s", name, rec.Code, rec.Body)
	}
	return a
}

func TestHeartbeat_ValidatedAndWrittenOnlyWhenSomethingChanged(t *testing.T) {
	w := newChannelWorld(t)
	a := w.joined(t, "n1")
	path := "/v1/agent/nodes/" + a.NodeID + "/heartbeat"
	versionOf := func() (int64, resource.NodeStatus) {
		n, err := w.stores.Nodes.Get(context.Background(), a.NodeID)
		if err != nil {
			t.Fatal(err)
		}
		return n.Metadata.ResourceVersion, n.Status
	}
	v0, _ := versionOf()

	// Reports in a heartbeat pass ValidateNodeReport (M1 finding 6).
	for _, body := range []string{
		`{"agentVersion":"bad\nversion"}`,
		`{"agentVersion":"1","report":{"addresses":["10.0.0.1"]}}`,
		`{"agentVersion":"1","report":{"dnsServers":["fe80::1%eth0"]}}`,
		`{"agentVersion":"1","membership":{"activePeers":-1}}`,
	} {
		if rec := w.send(t, w.agent, a.Credential, http.MethodPost, path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("heartbeat %s = %d, want 400", body, rec.Code)
		}
	}
	// The same agent version a minute later: remembered, not written.
	w.clock = w.clock.Add(time.Minute)
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, path, `{"agentVersion":"0.31.0"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("heartbeat = %d: %s", rec.Code, rec.Body)
	}
	if v, _ := versionOf(); v != v0 {
		t.Errorf("an unchanged heartbeat wrote the Node (version %d → %d)", v0, v)
	}
	if last, ok := w.heartbeats.Last(a.NodeID); !ok || !last.Equal(w.clock) {
		t.Errorf("heartbeat in memory = %v %v, want %v", last, ok, w.clock)
	}
	// A change is written at once, with the time.
	w.send(t, w.agent, a.Credential, http.MethodPost, path, `{"agentVersion":"0.31.1","membership":{"activePeers":3,"hasLeader":true}}`)
	v1, st := versionOf()
	if v1 == v0 || st.AgentVersion != "0.31.1" || st.Membership == nil || st.Membership.ActivePeers != 3 || st.Membership.Member || !st.LastHeartbeat.Equal(w.clock) {
		t.Errorf("after a change: version %d, status %+v", v1, st)
	}
	// Nothing changed, but the stored time is stale: written.
	w.clock = w.clock.Add(reconcile.HeartbeatPersistEvery)
	w.send(t, w.agent, a.Credential, http.MethodPost, path, `{"agentVersion":"0.31.1","membership":{"activePeers":3,"hasLeader":true}}`)
	if v2, st := versionOf(); v2 == v1 || !st.LastHeartbeat.Equal(w.clock) {
		t.Errorf("a stale lastHeartbeat wasn't refreshed (version %d, %v)", v2, st.LastHeartbeat)
	}
}

func TestReport_ValidatedAndStored(t *testing.T) {
	w := newChannelWorld(t)
	a := w.joined(t, "n1")
	path := "/v1/agent/nodes/" + a.NodeID + "/report"
	bad := goodReport
	bad.ReachesPrimary = map[string]bool{"10.0.0.1/24": true}
	for _, body := range []any{agentReport{}, agentReport{Report: &bad}, agentReport{Report: &goodReport, Hardware: resource.NodeHardware{CPUCores: -1}}} {
		if rec := w.send(t, w.agent, a.Credential, http.MethodPost, path, body); rec.Code != http.StatusBadRequest {
			t.Errorf("report %+v = %d, want 400", body, rec.Code)
		}
	}
	good := goodReport
	good.FreeDiskBytes = 42
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, path, agentReport{Report: &good, Hardware: resource.NodeHardware{CPUCores: 8}}); rec.Code != http.StatusNoContent {
		t.Fatalf("report = %d: %s", rec.Code, rec.Body)
	}
	n, _ := w.stores.Nodes.Get(context.Background(), a.NodeID)
	if n.Status.Report.FreeDiskBytes != 42 || n.Status.CPUCores != 8 {
		t.Errorf("stored %+v", n.Status)
	}
}

// operation stores an operation of type typ for node.
func (w *channelWorld) operation(t *testing.T, node string, typ resource.NodeOperationType, params map[string]string) resource.NodeOperation {
	t.Helper()
	ctx := audit.WithActor(context.Background(), "system:test")
	op, err := w.stores.Operations.Create(ctx, resource.NodeOperation{
		Metadata: resource.Metadata{Name: string(typ), OwnerRefs: []resource.OwnerRef{{Kind: resource.KindNode, ID: node}}},
		Spec:     resource.NodeOperationSpec{Type: typ, Params: params, ApprovalID: "approval-1"},
		Status:   resource.NodeOperationStatus{Phase: resource.OpPending}})
	if err != nil {
		t.Fatal(err)
	}
	return op
}

func TestOperations_ClaimProgressResult(t *testing.T) {
	w := newChannelWorld(t)
	a, b := w.joined(t, "n1"), w.joined(t, "n2")
	op := w.operation(t, a.NodeID, resource.OpAdopt, nil)
	base := "/v1/agent/nodes/" + a.NodeID + "/operations/"

	rec := w.send(t, w.agent, a.Credential, http.MethodGet, "/v1/agent/nodes/"+a.NodeID+"/operations", nil)
	var list []resource.NodeOperation
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 1 || list[0].Metadata.ID != op.Metadata.ID {
		t.Fatalf("operations = %s", rec.Body)
	}
	// Another Node's agent can't see or touch it, even on its own path.
	if rec := w.send(t, w.agent, b.Credential, http.MethodPost, "/v1/agent/nodes/"+b.NodeID+"/operations/"+op.Metadata.ID+"/claim", nil); rec.Code != http.StatusNotFound {
		t.Errorf("another node's claim = %d, want 404", rec.Code)
	}
	// Progress and a result need a claim first.
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/progress", operationProgress{Message: "early"}); rec.Code != http.StatusConflict {
		t.Errorf("progress before claim = %d, want 409", rec.Code)
	}
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/claim", nil); rec.Code != http.StatusOK {
		t.Fatalf("claim = %d: %s", rec.Code, rec.Body)
	}
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/claim", nil); rec.Code != http.StatusConflict {
		t.Errorf("second claim = %d, want 409", rec.Code)
	}
	for i := range resource.MaxOperationProgress + 2 {
		if rec := w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/progress", operationProgress{Message: "step " + string(rune('a'+i%26))}); rec.Code != http.StatusNoContent {
			t.Fatalf("progress = %d: %s", rec.Code, rec.Body)
		}
	}
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/progress", `{"message":"two\nlines"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("two-line progress = %d, want 400", rec.Code)
	}
	for _, bad := range []operationResult{
		{Phase: resource.OpClaimed},
		{Phase: resource.OpFailed},
		{Phase: resource.OpSucceeded, Result: map[string]string{"notAResult": "x"}},
		{Phase: resource.OpSucceeded, JoinToken: "K10abc"},
	} {
		if rec := w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/result", bad); rec.Code != http.StatusBadRequest {
			t.Errorf("result %+v = %d, want 400: %s", bad, rec.Code, rec.Body)
		}
	}
	rec = w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/result",
		operationResult{Phase: resource.OpSucceeded, Result: map[string]string{"clusterVersion": "v1.36.4+k3s1"}})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("result = %d: %s", rec.Code, rec.Body)
	}
	got, _ := w.stores.Operations.Get(context.Background(), op.Metadata.ID)
	if got.Status.Phase != resource.OpSucceeded || got.Status.Result["clusterVersion"] != "v1.36.4+k3s1" ||
		len(got.Status.Progress) != resource.MaxOperationProgress || got.Status.Progress[0].Message != "step c" {
		t.Errorf("operation = %+v", got.Status)
	}
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, base+op.Metadata.ID+"/result", operationResult{Phase: resource.OpFailed, Error: "late"}); rec.Code != http.StatusConflict {
		t.Errorf("second result = %d, want 409", rec.Code)
	}
	// A finished operation is no longer listed.
	rec = w.send(t, w.agent, a.Credential, http.MethodGet, "/v1/agent/nodes/"+a.NodeID+"/operations", nil)
	if strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("operations after the result = %s, want []", rec.Body)
	}
}

func TestJoinToken_HandedOverOnceAndNeverStoredOrLogged(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	w := newChannelWorld(t)
	primary, joining := w.joined(t, "primary"), w.joined(t, "joining")
	w.setPhase(t, joining.NodeID, resource.NodeJoining) // its join was approved
	const token = "K10deadbeef::server:0123456789abcdef-join-token"
	issue := w.operation(t, primary.NodeID, resource.OpIssueJoinToken, map[string]string{"forNode": joining.NodeID})
	join := w.operation(t, joining.NodeID, resource.OpJoinWorker, map[string]string{"version": "v1.36.4+k3s1", "server": "https://192.168.1.22:6443"})
	joinPath := "/v1/agent/nodes/" + joining.NodeID + "/operations/" + join.Metadata.ID + "/claim"

	// Before the token exists, the join stays Pending.
	if rec := w.send(t, w.agent, joining.Credential, http.MethodPost, joinPath, nil); rec.Code != http.StatusConflict {
		t.Fatalf("claim before the token = %d, want 409", rec.Code)
	}
	issuePath := "/v1/agent/nodes/" + primary.NodeID + "/operations/" + issue.Metadata.ID + "/"
	if rec := w.send(t, w.agent, primary.Credential, http.MethodPost, issuePath+"claim", nil); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "joinToken") {
		t.Fatalf("issue claim = %d: %s", rec.Code, rec.Body)
	}
	// A token operation succeeds only with its token; a result key is refused.
	if rec := w.send(t, w.agent, primary.Credential, http.MethodPost, issuePath+"result", operationResult{Phase: resource.OpSucceeded}); rec.Code != http.StatusBadRequest {
		t.Errorf("token op without token = %d, want 400", rec.Code)
	}
	if rec := w.send(t, w.agent, primary.Credential, http.MethodPost, issuePath+"result", operationResult{Phase: resource.OpSucceeded, JoinToken: "has space"}); rec.Code != http.StatusBadRequest {
		t.Errorf("token with a space = %d, want 400", rec.Code)
	}
	if w.public.JoinTokenHeld(joining.NodeID, resource.OpJoinWorker) {
		t.Error("JoinTokenHeld before the token was made")
	}
	if rec := w.send(t, w.agent, primary.Credential, http.MethodPost, issuePath+"result", operationResult{Phase: resource.OpSucceeded, JoinToken: token}); rec.Code != http.StatusNoContent {
		t.Fatalf("issue result = %d: %s", rec.Code, rec.Body)
	}
	// The Node reconciler sees it waiting (T019), for this Node's worker
	// join only.
	if !w.public.JoinTokenHeld(joining.NodeID, resource.OpJoinWorker) || w.public.JoinTokenHeld(joining.NodeID, resource.OpJoinServer) ||
		w.public.JoinTokenHeld(primary.NodeID, resource.OpJoinWorker) {
		t.Error("JoinTokenHeld after the token was made: want it held for the joining Node's worker join only")
	}
	// Another node's join (or a server join) can't take it.
	other := w.joined(t, "other")
	otherJoin := w.operation(t, other.NodeID, resource.OpJoinWorker, map[string]string{"version": "v1.36.4+k3s1", "server": "https://192.168.1.22:6443"})
	if rec := w.send(t, w.agent, other.Credential, http.MethodPost, "/v1/agent/nodes/"+other.NodeID+"/operations/"+otherJoin.Metadata.ID+"/claim", nil); rec.Code != http.StatusConflict {
		t.Errorf("another node's join claim = %d, want 409", rec.Code)
	}
	// The joining node's claim carries it, once.
	rec := w.send(t, w.agent, joining.Credential, http.MethodPost, joinPath, nil)
	var ans claimAnswer
	_ = json.Unmarshal(rec.Body.Bytes(), &ans)
	if rec.Code != http.StatusOK || ans.JoinToken != token || ans.Operation.Status.Phase != resource.OpClaimed {
		t.Fatalf("join claim = %d: %s", rec.Code, rec.Body)
	}
	if _, ok := w.ch.tokens.take(joining.NodeID, resource.OpJoinWorker); ok || w.public.JoinTokenHeld(joining.NodeID, resource.OpJoinWorker) {
		t.Error("the token is still held after it was handed over")
	}
	if (*AgentChannel)(nil).JoinTokenHeld(joining.NodeID, resource.OpJoinWorker) || (&AgentChannel{}).JoinTokenHeld(joining.NodeID, resource.OpJoinWorker) {
		t.Error("JoinTokenHeld without a running channel")
	}

	// Nowhere in the store: every table's every text column, the logs.
	if strings.Contains(logs.String(), "deadbeef") {
		t.Error("the join token is in a log line")
	}
	tables, err := w.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tables.Next() {
		var n string
		tables.Scan(&n)
		names = append(names, n)
	}
	tables.Close()
	for _, table := range names {
		rows, err := w.db.Query(`SELECT * FROM "` + table + `"`)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			rows.Scan(ptrs...)
			for i, v := range vals {
				var s string
				switch x := v.(type) {
				case string:
					s = x
				case []byte:
					s = string(x)
				}
				if strings.Contains(s, "deadbeef") {
					t.Errorf("the join token is in %s.%s", table, cols[i])
				}
				for _, cred := range []string{primary.Credential, joining.Credential} {
					if strings.Contains(s, cred) {
						t.Errorf("a node credential is in %s.%s", table, cols[i])
					}
				}
			}
		}
		rows.Close()
	}
}

func TestJoinTokens_ExpireAndRestore(t *testing.T) {
	now := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	j := newJoinTokens(func() time.Time { return now })
	j.put("n", resource.OpJoinWorker, "t1")
	if _, ok := j.take("n", resource.OpJoinServer); ok {
		t.Error("a worker token served a server join")
	}
	held, ok := j.take("n", resource.OpJoinWorker)
	if !ok {
		t.Fatal("not held")
	}
	j.restore("n", resource.OpJoinWorker, held)
	now = now.Add(joinTokenTTL)
	if _, ok := j.take("n", resource.OpJoinWorker); ok {
		t.Error("a token outlived its TTL")
	}
}

func TestRedeem_TwoCodesOneNameAtOnce(t *testing.T) {
	w := newChannelWorld(t)
	w.invite(t, "x1", resource.InvitationActive, time.Hour)
	w.invite(t, "x2", resource.InvitationActive, time.Hour)
	codes := make(chan int, 2)
	for _, c := range []string{"x1", "x2"} {
		go func() {
			req := httptest.NewRequest(http.MethodPost, "/agent/join", strings.NewReader(`{"code":"`+c+`","name":"same","report":{}}`))
			req.RemoteAddr = "192.168.1." + c[1:] + ":1"
			rec := httptest.NewRecorder()
			w.agent.ServeHTTP(rec, req)
			codes <- rec.Code
		}()
	}
	got := map[int]int{<-codes: 1}
	got[<-codes]++
	if got[http.StatusCreated] != 1 || got[http.StatusConflict] != 1 {
		t.Errorf("answers %v, want one 201 and one 409", got)
	}
}

func TestResult_RepeatIsIdempotentAndATokenIsNeverEchoed(t *testing.T) {
	w := newChannelWorld(t)
	a := w.joined(t, "n1")
	adopt := w.operation(t, a.NodeID, resource.OpAdopt, nil)
	p := "/v1/agent/nodes/" + a.NodeID + "/operations/" + adopt.Metadata.ID + "/"
	w.send(t, w.agent, a.Credential, http.MethodPost, p+"claim", nil)
	res := operationResult{Phase: resource.OpSucceeded, Result: map[string]string{"datastore": "embedded"}}
	for i := range 2 {
		if rec := w.send(t, w.agent, a.Credential, http.MethodPost, p+"result", res); rec.Code != http.StatusNoContent {
			t.Errorf("result %d = %d, want 204: %s", i+1, rec.Code, rec.Body)
		}
	}
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, p+"result", operationResult{Phase: resource.OpFailed, Error: "other"}); rec.Code != http.StatusConflict {
		t.Errorf("a different result = %d, want 409", rec.Code)
	}

	// A token operation can't quote its token in the record; one for a
	// Node that can't join is recorded but not held.
	ghost := w.operation(t, a.NodeID, resource.OpIssueJoinToken, map[string]string{"forNode": "no-such-node"})
	gp := "/v1/agent/nodes/" + a.NodeID + "/operations/" + ghost.Metadata.ID + "/"
	w.send(t, w.agent, a.Credential, http.MethodPost, gp+"claim", nil)
	const token = "K10cafe::server:secret"
	rec := w.send(t, w.agent, a.Credential, http.MethodPost, gp+"result", operationResult{Phase: resource.OpFailed, Error: "made " + token, JoinToken: token})
	if rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "cafe") {
		t.Errorf("echoed token = %d %s, want 400 without the token", rec.Code, rec.Body)
	}
	if rec := w.send(t, w.agent, a.Credential, http.MethodPost, gp+"result", operationResult{Phase: resource.OpSucceeded, JoinToken: token}); rec.Code != http.StatusNoContent {
		t.Fatalf("result = %d: %s", rec.Code, rec.Body)
	}
	if _, ok := w.ch.tokens.take("no-such-node", resource.OpJoinWorker); ok {
		t.Error("a token is held for a Node that doesn't exist")
	}
}

// Spec 031 T016: the install script names the channel's address and the
// SHA-256 of each binary served; since spec 034 T013 over https, with the
// channel's CA.
func TestInstallScript_RenderedWithTheAddressHashesAndCA(t *testing.T) {
	w := newChannelWorld(t)
	w.ch.addr = "192.168.1.22:8089"
	get := func(host string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/agent/install.sh", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		w.agent.ServeHTTP(rec, req)
		return rec
	}
	// No binaries yet: both hashes empty, so the script stops on any
	// machine with its own message.
	rec := get("192.168.1.22:8089")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SHA256_AMD64=''") ||
		!strings.Contains(rec.Body.String(), "SERVER='https://192.168.1.22:8089'") {
		t.Fatalf("no binaries = %d %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/x-shellscript") {
		t.Errorf("Content-Type %q", ct)
	}
	// The channel's CA, and its SHA-256 for the agent to check.
	block, _ := pem.Decode(w.trust.caPEM)
	caSum := sha256.Sum256(block.Bytes)
	if body := rec.Body.String(); !strings.Contains(body, string(w.trust.caPEM)+"SERENDIP_CA\n") ||
		!strings.Contains(body, "CA_SHA256='"+hex.EncodeToString(caSum[:])+"'") {
		t.Errorf("the script lacks the channel's CA: %s", body)
	}
	w.write(t, "serendip-agent-linux-amd64", "ELF-amd64")
	// A configured host wins over the Host header, as in the join command.
	rec = get("10.0.0.5:8089")
	amd64 := "SHA256_AMD64='" + hexSum("ELF-amd64") + "'"
	if body := rec.Body.String(); !strings.Contains(body, amd64) || !strings.Contains(body, "SHA256_ARM64=''") ||
		!strings.Contains(body, "SERVER='https://192.168.1.22:8089'") {
		t.Fatalf("amd64 served = %s", body)
	}
	if body := get("evil';id;'").Body.String(); !strings.Contains(body, "SERVER='https://192.168.1.22:8089'") || strings.Contains(body, "evil") {
		t.Errorf("bad host = %s", body)
	}
	// No address known: the Host the machine used, and a Host that can't
	// go into the script is a 500.
	for _, addr := range []string{"0.0.0.0:8089", ":8089", "[::]:8089", ""} {
		w.ch.addr = addr
		if body := get("10.0.0.5:8089").Body.String(); !strings.Contains(body, "SERVER='https://10.0.0.5:8089'") {
			t.Errorf("addr %q: script = %s", addr, body)
		}
		if rec := get("evil';id;'"); rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "evil") {
			t.Errorf("addr %q, bad host = %d %s", addr, rec.Code, rec.Body)
		}
	}
	w.ch.addr = "192.168.1.22:8089"
	// A replaced binary gets its new hash (the cache keys on size and time).
	w.write(t, "serendip-agent-linux-amd64", "ELF-amd64, a newer build")
	future := time.Now().Add(time.Hour)
	_ = os.Chtimes(filepath.Join(w.binaries, "serendip-agent-linux-amd64"), future, future)
	if body := get("192.168.1.22:8089").Body.String(); !strings.Contains(body, hexSum("ELF-amd64, a newer build")) {
		t.Errorf("stale hash after a new binary: %s", body)
	}
}

func hexSum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// A token is held only for a Node that is joining: one made for a Node
// whose join failed (or that waits for approval) is dropped, though the
// operation's result stands. A claim in flight still counts as held.
func TestJoinToken_HeldOnlyForAJoiningNode(t *testing.T) {
	w := newChannelWorld(t)
	primary, failed := w.joined(t, "primary"), w.joined(t, "failed")
	w.setPhase(t, failed.NodeID, resource.NodeFailed)
	issue := w.operation(t, primary.NodeID, resource.OpIssueJoinToken, map[string]string{"forNode": failed.NodeID})
	p := "/v1/agent/nodes/" + primary.NodeID + "/operations/" + issue.Metadata.ID + "/"
	w.send(t, w.agent, primary.Credential, http.MethodPost, p+"claim", nil)
	if rec := w.send(t, w.agent, primary.Credential, http.MethodPost, p+"result", operationResult{Phase: resource.OpSucceeded, JoinToken: "K10abc"}); rec.Code != http.StatusNoContent {
		t.Fatalf("result = %d: %s", rec.Code, rec.Body)
	}
	if w.public.JoinTokenHeld(failed.NodeID, resource.OpJoinWorker) {
		t.Error("a token is held for a failed Node")
	}

	j := newJoinTokens(time.Now)
	j.put("n", resource.OpJoinWorker, "t")
	held, _ := j.take("n", resource.OpJoinWorker)
	if !j.holds("n", resource.OpJoinWorker) {
		t.Error("a token being claimed isn't reported held")
	}
	j.restore("n", resource.OpJoinWorker, held) // the claim's write failed
	if !j.holds("n", resource.OpJoinWorker) {
		t.Error("a restored token isn't held")
	}
	j.take("n", resource.OpJoinWorker)
	j.claimed("n", resource.OpJoinWorker)
	if j.holds("n", resource.OpJoinWorker) {
		t.Error("a claimed token is still reported held")
	}
}
