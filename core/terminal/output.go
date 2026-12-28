package terminal

import (
	"context"
	"sync"
)

// maxOutput is how much output may wait for its reader. Beyond it nothing
// more is taken from the container, whose own writes then wait.
const maxOutput = 1 << 20

// output is what the container showed and the reader hasn't taken.
type output struct {
	mu      sync.Mutex
	waiting []byte
	// more says there may be something to take, room that there may be room.
	more, room chan struct{}
}

func newOutput() *output {
	return &output{more: make(chan struct{}, 1), room: make(chan struct{}, 1)}
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// put adds p, waiting for room until stop closes.
func (o *output) put(p []byte, stop <-chan struct{}) {
	for {
		o.mu.Lock()
		if len(o.waiting)+len(p) <= maxOutput {
			o.waiting = append(o.waiting, p...)
			o.mu.Unlock()
			signal(o.more)
			return
		}
		o.mu.Unlock()
		select {
		case <-o.room:
		case <-stop:
			return
		}
	}
}

// take gives all that waits, or waits for some. nil means ctx or stop ended
// the wait.
func (o *output) take(ctx context.Context, stop <-chan struct{}) []byte {
	for {
		if p := o.takeNow(); p != nil {
			return p
		}
		select {
		case <-o.more:
		case <-stop:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// takeNow gives all that waits, nil for nothing.
func (o *output) takeNow() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	p := o.waiting
	o.waiting = nil
	if p != nil {
		signal(o.room)
	}
	return p
}
