package reconcile

import "testing"

func TestSetupGate(t *testing.T) {
	closed := func(c <-chan struct{}) bool {
		select {
		case <-c:
			return true
		default:
			return false
		}
	}
	if g := NewSetupGate(true); g.Shut() || !closed(g.Opened()) {
		t.Error("an open gate is shut")
	}
	g := NewSetupGate(false)
	if !g.Shut() || closed(g.Opened()) {
		t.Fatal("a shut gate is open")
	}
	g.Open()
	g.Open()
	if g.Shut() || !closed(g.Opened()) {
		t.Error("Open didn't open it")
	}
	var none *SetupGate
	if none.Shut() || !closed(none.Opened()) {
		t.Error("a nil gate is shut")
	}
	none.Open()
}
