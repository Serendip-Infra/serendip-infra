package sqlite_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 034 T014: plain HTTP on the agent channel closes for good once
// every Node with a live credential has used TLS.
func TestClosePlainAgentChannel_OnceEveryLiveCredentialUsedTLS(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "node:worker-2")
	db := openMigrated(t)
	s := sqlite.NewNodeStores(db, nil)
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)

	setStatus := func(id string, change func(*resource.NodeStatus)) {
		t.Helper()
		n, err := s.Nodes.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		change(&n.Status)
		if _, err := s.Nodes.Update(ctx, n); err != nil {
			t.Fatal(err)
		}
	}
	withCredential := func(name string) string {
		t.Helper()
		id := newNode(t, s, name)
		if _, err := sqlite.IssueNodeCredential(ctx, db, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	wantOpen := func(want ...string) {
		t.Helper()
		at, left, err := sqlite.ClosePlainAgentChannel(ctx, db, now)
		if err != nil || !at.IsZero() || !slices.Equal(left, want) {
			t.Fatalf("Close = %v, %v, %v; want open for %v", at, left, err, want)
		}
		if at, err := sqlite.PlainAgentChannelClosed(ctx, db); err != nil || !at.IsZero() {
			t.Fatalf("Closed = %v, %v; want open", at, err)
		}
	}

	w1, w2 := withCredential("worker-1"), withCredential("worker-2")
	// A Node without a credential, a revoked one, and a removed or
	// rejected Node reach nothing: they don't keep plain HTTP open.
	newNode(t, s, "no-agent")
	revoked := withCredential("revoked")
	if _, err := sqlite.RevokeNodeCredential(ctx, db, revoked); err != nil {
		t.Fatal(err)
	}
	removed, rejected := withCredential("removed"), withCredential("rejected")
	setStatus(removed, func(st *resource.NodeStatus) { st.Phase = resource.NodeRemoved })
	setStatus(rejected, func(st *resource.NodeStatus) { st.Phase = resource.NodeRejected })
	wantOpen("worker-1", "worker-2")

	// It stays open while one hasn't used TLS.
	setStatus(w1, func(st *resource.NodeStatus) { st.AgentTLSSince = now.Add(-time.Hour) })
	wantOpen("worker-2")

	setStatus(w2, func(st *resource.NodeStatus) { st.AgentTLSSince = now })
	at, left, err := sqlite.ClosePlainAgentChannel(ctx, db, now)
	if err != nil || !at.Equal(now) || left != nil {
		t.Fatalf("Close = %v, %v, %v; want closed at %v", at, left, err, now)
	}
	// For good: a Node on plain HTTP later (a restored copy, say) doesn't
	// reopen it, and the first time is kept.
	withCredential("worker-3")
	if again, left, err := sqlite.ClosePlainAgentChannel(ctx, db, now.Add(time.Hour)); err != nil || !again.Equal(now) || left != nil {
		t.Fatalf("Close again = %v, %v, %v; want the first close, %v", again, left, err, now)
	}
	if got, err := sqlite.PlainAgentChannelClosed(ctx, db); err != nil || !got.Equal(now) {
		t.Fatalf("Closed = %v, %v; want %v", got, err, now)
	}

	// One audit row, the caller's, with the decision.
	var n int
	var actor, decision, after string
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*), MAX(actor), MAX(policy_decision), MAX(after) FROM audit_log WHERE kind = 'AgentChannel'`).
		Scan(&n, &actor, &decision, &after); err != nil {
		t.Fatal(err)
	}
	if n != 1 || actor != "node:worker-2" || decision == "" || after == "" {
		t.Errorf("audit: %d rows, actor %q, decision %q, after %q; want one, node:worker-2's", n, actor, decision, after)
	}
}
