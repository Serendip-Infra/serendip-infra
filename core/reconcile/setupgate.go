package reconcile

import "sync"

// SetupGate is whether a new install still waits for its first setup
// (spec 033 plan decision 3). The store keeps the setup state; the gate is
// this process's view of it, read on every API request, so it's never a
// store read.
//
// While it's shut, nothing installs or acts: the platform services' setup,
// the engine, the ops loops, the runner and the agent channel wait on
// Opened, as they wait on Pause.Resumed after a restore. The API answers
// only setup and readiness. Opening is one way.
type SetupGate struct {
	mu     sync.Mutex
	open   bool
	opened chan struct{}
}

// NewSetupGate starts open or shut. An open one has Opened closed.
func NewSetupGate(open bool) *SetupGate {
	g := &SetupGate{open: open, opened: make(chan struct{})}
	if open {
		close(g.opened)
	}
	return g
}

// Shut reports whether setup is still awaited. A nil gate never is.
func (g *SetupGate) Shut() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.open
}

// Opened closes once setup is confirmed: at once for an install that was
// set up already.
func (g *SetupGate) Opened() <-chan struct{} {
	if g == nil {
		c := make(chan struct{})
		close(c)
		return c
	}
	return g.opened
}

// Open lets everything start. Call it only once the store records the
// confirm. Doing it again changes nothing.
func (g *SetupGate) Open() {
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.open {
		return
	}
	g.open = true
	close(g.opened)
}
