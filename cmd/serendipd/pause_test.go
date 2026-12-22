package main

import (
	"context"
	"testing"
	"time"
)

// A held loop starts only once running closes, and one never started
// still closes its done when ctx ends, so shutdown doesn't wait on it.
func TestHeld(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	running := make(chan struct{})
	ran := make(chan struct{})
	done := held(ctx, running, func() { close(ran) })
	select {
	case <-ran:
		t.Fatal("ran while paused")
	case <-time.After(20 * time.Millisecond):
	}
	close(running)
	<-done
	select {
	case <-ran:
	default:
		t.Fatal("didn't run after the resume")
	}

	never := held(ctx, make(chan struct{}), func() { t.Error("ran without a resume") })
	cancel()
	select {
	case <-never:
	case <-time.After(time.Second):
		t.Fatal("a held loop never started kept shutdown waiting")
	}
	if afterResume(ctx, make(chan struct{})) {
		t.Fatal("afterResume said running after ctx ended")
	}
}

// With both ready, a select picks either: afterResume never says running
// once ctx has ended.
func TestAfterResume_BothReady(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	running := make(chan struct{})
	close(running)
	for range 200 {
		if afterResume(ctx, running) {
			t.Fatal("running after ctx ended")
		}
	}
}
