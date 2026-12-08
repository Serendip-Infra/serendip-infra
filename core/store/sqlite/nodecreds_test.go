package sqlite_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func newNode(t *testing.T, s sqlite.NodeStores, name string) string {
	t.Helper()
	n, err := s.Nodes.Create(context.Background(), resource.Node{Metadata: resource.Metadata{Name: name},
		Status: resource.NodeStatus{Phase: resource.NodeRequested}})
	if err != nil {
		t.Fatal(err)
	}
	return n.Metadata.ID
}

func TestNodeCredential_ResolvesUntilRevoked(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	node := newNode(t, s, "worker-1")

	token, err := sqlite.IssueNodeCredential(ctx, db, node)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, sqlite.NodeTokenPrefix) || len(token) != len(sqlite.NodeTokenPrefix)+43 {
		t.Fatalf("token %q: want snode_ and 32 base64url bytes", token)
	}
	for range 2 { // no state changes on resolve
		got, err := sqlite.ResolveNodeCredential(ctx, db, token)
		if err != nil || got != node {
			t.Fatalf("Resolve = %q, %v; want %q", got, err, node)
		}
	}

	revoked, err := sqlite.RevokeNodeCredential(ctx, db, node)
	if err != nil || !revoked {
		t.Fatalf("Revoke = %v, %v; want true", revoked, err)
	}
	if _, err := sqlite.ResolveNodeCredential(ctx, db, token); !errors.Is(err, sqlite.ErrNoNodeCredential) {
		t.Fatalf("Resolve after revoke = %v, want ErrNoNodeCredential", err)
	}
	if revoked, err := sqlite.RevokeNodeCredential(ctx, db, node); err != nil || revoked {
		t.Fatalf("second Revoke = %v, %v; want a no-op", revoked, err)
	}
	// A new credential doesn't bring the old one back.
	fresh, err := sqlite.IssueNodeCredential(ctx, db, node)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ResolveNodeCredential(ctx, db, token); !errors.Is(err, sqlite.ErrNoNodeCredential) {
		t.Fatalf("revoked token after a re-issue = %v, want ErrNoNodeCredential", err)
	}
	if got, err := sqlite.ResolveNodeCredential(ctx, db, fresh); err != nil || got != node {
		t.Fatalf("fresh token = %q, %v", got, err)
	}
}

func TestNodeCredential_ReissueRevokesTheOld(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	node := newNode(t, s, "worker-1")
	first, err := sqlite.IssueNodeCredential(ctx, db, node)
	if err != nil {
		t.Fatal(err)
	}
	second, err := sqlite.IssueNodeCredential(ctx, db, node)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ResolveNodeCredential(ctx, db, first); !errors.Is(err, sqlite.ErrNoNodeCredential) {
		t.Fatalf("first token after re-issue = %v, want refused", err)
	}
	if _, err := sqlite.ResolveNodeCredential(ctx, db, second); err != nil {
		t.Fatal(err)
	}
	var live int
	if err := db.QueryRow(`SELECT COUNT(*) FROM node_credentials WHERE node_id = ? AND revoked_at IS NULL`, node).Scan(&live); err != nil || live != 1 {
		t.Fatalf("live credentials = %d, %v; want 1", live, err)
	}
	// The table refuses a second live row whatever the caller does.
	if _, err := db.Exec(`INSERT INTO node_credentials (token_hash, node_id, issued_at) VALUES ('x', ?, '2026-12-07T00:00:00Z')`, node); err == nil {
		t.Fatal("a second live credential was accepted")
	}
}

func TestNodeCredential_Refused(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	node := newNode(t, s, "worker-1")
	token, err := sqlite.IssueNodeCredential(ctx, db, node)
	if err != nil {
		t.Fatal(err)
	}

	for _, bad := range []string{"", "snode_", "srun_" + strings.TrimPrefix(token, "snode_"), token + "x", strings.TrimPrefix(token, "snode_")} {
		if _, err := sqlite.ResolveNodeCredential(ctx, db, bad); !errors.Is(err, sqlite.ErrNoNodeCredential) {
			t.Errorf("Resolve(%q) = %v, want ErrNoNodeCredential", bad, err)
		}
	}
	if _, err := sqlite.IssueNodeCredential(ctx, db, "no-such-node"); !errors.Is(err, sqlite.ErrNodeNotFound) {
		t.Errorf("Issue for a missing node = %v, want ErrNodeNotFound", err)
	}
	// A Rejected or Removed Node's unrevoked credential resolves to
	// nothing; any other phase still resolves.
	setPhase := func(p resource.NodePhase) {
		t.Helper()
		n, err := s.Nodes.Get(ctx, node)
		if err != nil {
			t.Fatal(err)
		}
		n.Status.Phase = p
		if _, err := s.Nodes.Update(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []resource.NodePhase{resource.NodeRejected, resource.NodeRemoved} {
		setPhase(p)
		if _, err := sqlite.ResolveNodeCredential(ctx, db, token); !errors.Is(err, sqlite.ErrNoNodeCredential) {
			t.Errorf("Resolve for a %s node = %v, want ErrNoNodeCredential", p, err)
		}
	}
	setPhase(resource.NodeDraining)
	if got, err := sqlite.ResolveNodeCredential(ctx, db, token); err != nil || got != node {
		t.Errorf("Resolve for a Draining node = %q, %v; want it to resolve", got, err)
	}
	// A credential whose Node is gone resolves to nothing, revoked or not.
	if _, err := db.Exec(`DELETE FROM resources WHERE id = ?`, node); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ResolveNodeCredential(ctx, db, token); !errors.Is(err, sqlite.ErrNoNodeCredential) {
		t.Errorf("Resolve for a deleted node = %v, want ErrNoNodeCredential", err)
	}
}

// TestNodeCredential_OnlyTheHashIsStored reads the table and the audit log:
// neither holds the token, and the audit log doesn't hold its hash either.
func TestNodeCredential_OnlyTheHashIsStored(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	node := newNode(t, s, "worker-1")
	token, err := sqlite.IssueNodeCredential(ctx, db, node)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.RevokeNodeCredential(ctx, db, node); err != nil {
		t.Fatal(err)
	}

	var hash, nodeID, issued string
	var revoked sql.NullString
	if err := db.QueryRow(`SELECT token_hash, node_id, issued_at, revoked_at FROM node_credentials`).Scan(&hash, &nodeID, &issued, &revoked); err != nil {
		t.Fatal(err)
	}
	if hash != sqlite.NodeTokenHash(token) || len(hash) != 64 || nodeID != node || !revoked.Valid {
		t.Fatalf("row = %q %q %q %v; want the token's SHA-256, the node, revoked", hash, nodeID, issued, revoked)
	}
	secret := strings.TrimPrefix(token, sqlite.NodeTokenPrefix)
	dump := dumpTables(t, db)
	for table, rows := range dump {
		for _, r := range rows {
			if strings.Contains(r, secret) {
				t.Errorf("table %s holds the token: %s", table, r)
			}
			if table == "audit_log" && strings.Contains(r, hash) {
				t.Errorf("audit_log holds the token's hash: %s", r)
			}
		}
	}
	var audits int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE kind = 'NodeCredential' AND resource_id = ?`, node).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("credential audit rows = %d, %v; want issue and revoke", audits, err)
	}
}

// TestNodeCredential_InATransaction: a credential issued inside a
// transaction that fails is never written.
func TestNodeCredential_InATransaction(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	atomic := sqlite.NewDB(db)
	boom := errors.New("boom")

	var token string
	err := atomic.Atomically(ctx, func(tx store.Tx) error {
		n, err := s.Nodes.CreateIn(ctx, tx, resource.Node{Metadata: resource.Metadata{Name: "worker-1"}})
		if err != nil {
			return err
		}
		token, err = sqlite.IssueNodeCredentialIn(ctx, tx, db, n.Metadata.ID)
		if err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) || token == "" {
		t.Fatalf("Atomically = %v (token %q)", err, token)
	}
	if _, err := sqlite.ResolveNodeCredential(ctx, db, token); !errors.Is(err, sqlite.ErrNoNodeCredential) {
		t.Fatalf("token from a rolled-back transaction = %v, want refused", err)
	}
	var rows int
	if err := db.QueryRow(`SELECT COUNT(*) FROM node_credentials`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("node_credentials rows = %d, %v; want 0", rows, err)
	}

	err = atomic.Atomically(ctx, func(tx store.Tx) error {
		n, err := s.Nodes.CreateIn(ctx, tx, resource.Node{Metadata: resource.Metadata{Name: "worker-2"}})
		if err != nil {
			return err
		}
		token, err = sqlite.IssueNodeCredentialIn(ctx, tx, db, n.Metadata.ID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ResolveNodeCredential(ctx, db, token); err != nil {
		t.Fatalf("committed token = %v", err)
	}
	if _, err := sqlite.IssueNodeCredentialIn(ctx, nil, db, "x"); !errors.Is(err, sqlite.ErrForeignTx) {
		t.Fatalf("IssueNodeCredentialIn(nil tx) = %v, want ErrForeignTx", err)
	}
}

func TestNodeStores_InvitationCodeIsUnique(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	inv := func(hash string) error {
		_, err := s.Invitations.Create(ctx, resource.JoinInvitation{Metadata: resource.Metadata{Name: "inv"},
			Spec:   resource.JoinInvitationSpec{ExpiresAt: time.Now().Add(time.Hour)},
			Status: resource.JoinInvitationStatus{Phase: resource.InvitationActive, CodeHash: hash}})
		return err
	}
	if err := inv("aaaa"); err != nil {
		t.Fatal(err)
	}
	if err := inv("bbbb"); err != nil {
		t.Fatal(err)
	}
	if err := inv("aaaa"); !errors.Is(err, store.ErrDuplicate) {
		t.Fatalf("second invitation with the same code = %v, want ErrDuplicate", err)
	}
	// Never stored without a code's hash (T007 review finding 3), on
	// create or update.
	if err := inv(""); !errors.Is(err, resource.ErrValidation) {
		t.Fatalf("invitation without a code hash = %v, want ErrValidation", err)
	}
	got, err := s.Invitations.GetByKey(ctx, "bbbb")
	if err != nil {
		t.Fatal(err)
	}
	got.Status.CodeHash = ""
	if _, err := s.Invitations.Update(ctx, got); !errors.Is(err, resource.ErrValidation) {
		t.Fatalf("update dropping the code hash = %v, want ErrValidation", err)
	}
}

func TestNodeOperationsFor(t *testing.T) {
	ctx := context.Background()
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	a, b := newNode(t, s, "a"), newNode(t, s, "b")
	mk := func(node string, phase resource.NodeOperationPhase) string {
		t.Helper()
		op, err := s.Operations.Create(ctx, resource.NodeOperation{
			Metadata: resource.Metadata{Name: "op", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindNode, ID: node}}},
			Spec:     resource.NodeOperationSpec{Type: resource.OpAdopt, ApprovalID: "ap"},
			Status:   resource.NodeOperationStatus{Phase: phase}})
		if err != nil {
			t.Fatal(err)
		}
		return op.Metadata.ID
	}
	p1 := mk(a, resource.OpPending)
	done := mk(a, resource.OpSucceeded)
	mk(b, resource.OpPending)
	p2 := mk(a, resource.OpPending)
	claimed := mk(a, resource.OpClaimed)

	ids := func(ops []resource.NodeOperation, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, o := range ops {
			out = append(out, o.Metadata.ID)
		}
		return out
	}
	if got := ids(sqlite.NodeOperationsFor(ctx, db, a, resource.OpPending)); !slices.Equal(got, []string{p1, p2}) {
		t.Errorf("a's pending = %v, want %v (oldest first)", got, []string{p1, p2})
	}
	if got := ids(sqlite.NodeOperationsFor(ctx, db, a, resource.OpPending, resource.OpClaimed)); !slices.Equal(got, []string{p1, p2, claimed}) {
		t.Errorf("a's pending and claimed = %v", got)
	}
	if got := ids(sqlite.NodeOperationsFor(ctx, db, a)); !slices.Equal(got, []string{p1, done, p2, claimed}) {
		t.Errorf("a's operations = %v", got)
	}
	if got := ids(sqlite.NodeOperationsFor(ctx, db, "nobody", resource.OpPending)); len(got) != 0 {
		t.Errorf("unknown node's operations = %v", got)
	}

	// The poll is served by the index, whatever the phases asked.
	for _, phases := range [][]resource.NodeOperationPhase{nil, {resource.OpPending}, {resource.OpPending, resource.OpClaimed}} {
		query, args := sqlite.NodeOperationsSQL(a, phases)
		plan := queryPlan(t, db, query, args...)
		if !strings.Contains(plan, "INDEX idx_node_operations_node_phase") {
			t.Errorf("phases %v: plan %q, want idx_node_operations_node_phase", phases, plan)
		}
		if len(phases) == 1 && strings.Contains(plan, "TEMP B-TREE") {
			t.Errorf("one phase: plan %q sorts; the index's order should serve it", plan)
		}
	}
}

func queryPlan(t *testing.T, db *sql.DB, query string, args ...any) string {
	t.Helper()
	rows, err := db.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	return strings.Join(plan, " | ")
}

// dumpTables returns every row of every table, each as one string, in a
// stable order: what a migration must leave unchanged.
func dumpTables(t *testing.T, db *sql.DB) map[string][]string {
	t.Helper()
	tables, err := db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for tables.Next() {
		var n string
		if err := tables.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	tables.Close()
	out := map[string][]string{}
	for _, n := range names {
		rows, err := db.Query(`SELECT * FROM "` + n + `"`)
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
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			for i, v := range vals {
				if bs, ok := v.([]byte); ok {
					v = string(bs)
				}
				fmt.Fprintf(&b, "%s=%v;", cols[i], v)
			}
			out[n] = append(out[n], b.String())
		}
		rows.Close()
		slices.Sort(out[n])
	}
	return out
}
