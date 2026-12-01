package investigate

import (
	"context"
	"sync"

	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// watch stops a job's model as soon as the job ends (a cancel, the
// reaper, a timer), rather than at the runner's next call to the API. On
// each event for the job's own resource it checks, off the bus's
// goroutine and only reading, whether the job ended, and cancels it if
// so. Events for its own lease renewals cost one read each. It returns
// the function that stops watching; without a bus it does nothing.
func (r *Runner) watch(ctx context.Context, cancel context.CancelFunc, kind resource.Kind, id string, ended func(context.Context, string) (bool, error)) func() {
	if r.cfg.Bus == nil {
		return func() {}
	}
	var mu sync.Mutex
	checking, again := false, false
	check := func() {
		for {
			if done, err := ended(ctx, id); err == nil && done {
				cancel()
				return
			}
			mu.Lock()
			if !again || ctx.Err() != nil {
				checking = false
				mu.Unlock()
				return
			}
			again = false
			mu.Unlock()
		}
	}
	return r.cfg.Bus.Subscribe(kind, func(e event.Event) {
		if e.ID != id || ctx.Err() != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if checking {
			again = true
			return
		}
		checking = true
		go check()
	})
}
