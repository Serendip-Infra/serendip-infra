package reconcile

import (
	"testing"
	"time"
)

func TestNodeHeartbeats(t *testing.T) {
	h := NewNodeHeartbeats()
	if _, ok := h.Last("n"); ok {
		t.Fatal("a heartbeat before any")
	}
	t0 := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)
	h.Seen("n", t0)
	h.Seen("n", t0.Add(-time.Minute)) // late arrival: kept out
	if got, ok := h.Last("n"); !ok || !got.Equal(t0) {
		t.Errorf("Last = %v %v, want %v", got, ok, t0)
	}
	h.Forget("n")
	if _, ok := h.Last("n"); ok {
		t.Error("forgotten Node still has a heartbeat")
	}
}
