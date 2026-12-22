package reconcile

import "sync"

// Pause is whether Serendip waits for a person's review after a restore
// from a platform backup (spec 038 plan decision 9). The store keeps the
// paused state; Pause is this process's view of it, read on every API
// write, so it's never a store read.
//
// While paused, the API answers reads only, and nothing that acts on the
// cluster's apps runs: the loops wait on Resumed. A resume is one way:
// nothing pauses Serendip again but another restore.
type Pause struct {
	mu      sync.Mutex
	paused  bool
	resumed chan struct{}
	before  []func()
}

// NewPause starts paused or not. One that isn't has Resumed closed.
func NewPause(paused bool) *Pause {
	p := &Pause{paused: paused, resumed: make(chan struct{})}
	if !paused {
		close(p.resumed)
	}
	return p
}

// Paused reports whether Serendip still waits for the review. A nil Pause
// never is.
func (p *Pause) Paused() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}

// Resumed closes once Serendip runs: at once when it never was paused.
func (p *Pause) Resumed() <-chan struct{} {
	if p == nil {
		c := make(chan struct{})
		close(c)
		return c
	}
	return p.resumed
}

// BeforeResume adds what Resume does before writes are let through
// again: the startup work a paused start held back. Steps run in the order
// added, under the Pause's lock: a step must never call Paused or Resume.
// Add them before anything can resume.
func (p *Pause) BeforeResume(fn func()) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.before = append(p.before, fn)
}

// Resume runs the BeforeResume steps, then ends the pause: Paused answers
// false and Resumed closes only once they're done. Call it only once
// the store records the resume. Doing it again changes nothing.
func (p *Pause) Resume() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.paused {
		return
	}
	for _, fn := range p.before {
		fn()
	}
	p.paused = false
	close(p.resumed)
}
