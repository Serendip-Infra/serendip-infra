package reconcile_test

import (
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func TestPause(t *testing.T) {
	if p := reconcile.NewPause(false); p.Paused() || !closed(p.Resumed()) {
		t.Fatal("an install that isn't paused waits")
	}
	var none *reconcile.Pause
	if none.Paused() || !closed(none.Resumed()) {
		t.Fatal("a nil Pause waits")
	}
	none.Resume()

	p := reconcile.NewPause(true)
	if !p.Paused() || closed(p.Resumed()) {
		t.Fatal("a paused install runs")
	}
	p.Resume()
	p.Resume() // twice changes nothing
	if p.Paused() || !closed(p.Resumed()) {
		t.Fatal("still paused after the resume")
	}
}

// The step before the resume runs once, before writes are let through.
func TestPause_BeforeResume(t *testing.T) {
	p := reconcile.NewPause(true)
	runs := 0
	p.BeforeResume(func() {
		runs++
		if closed(p.Resumed()) {
			t.Error("resumed before the step ended")
		}
	})
	p.Resume()
	p.Resume()
	if runs != 1 || p.Paused() || !closed(p.Resumed()) {
		t.Fatalf("runs = %d, paused = %v", runs, p.Paused())
	}
}
