// Package investigate is the built-in investigation runner (specs/
// 029-ai-diagnosis plan decision 8): it runs one job at a time (an
// investigation, a postmortem draft or a chat answer) against the AI
// connection's model, calling the API in process with the job's run
// token, so the server's run session keeps it read-only, masked and
// logged exactly as for any other runner.
//
// It holds no goroutine while idle: one is started for the first job and
// ends when the queue is empty. With no connection, it starts none.
package investigate

import (
	"context"
	_ "embed"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/ai"
	"github.com/serendip-infra/serendip-infra/core/event"
)

// Method is the investigation method, which every runner follows (the
// plugin's skill is generated from it).
//
//go:embed method.md
var Method string

// ReportSchema is the report's JSON Schema: submit_report's parameters.
//
//go:embed report.schema.json
var ReportSchema []byte

// Limits (plan decision 8).
const (
	// MaxToolCalls bounds one job's tool calls.
	MaxToolCalls = 25
	// MaxToolResult caps one tool result as the model sees it.
	MaxToolResult = 16 << 10
	// maxQueue bounds the jobs waiting; more are left to the window and
	// other runners.
	maxQueue = 32
	// downFor is how long an unreachable endpoint counts as not
	// connected, so chat turns go to the owner's watcher meanwhile.
	downFor = time.Minute
	// renewEvery renews a claim's lease while the model thinks; leases
	// are 5 minutes.
	renewEvery = 2 * time.Minute
)

// API is the in-process API the runner uses (api.Local).
type API interface {
	Enabled(ctx context.Context) bool
	Connection(ctx context.Context) (api.LocalConnection, error)
	Pending(ctx context.Context) ([]api.InvestigationJob, error)
	ClaimInvestigation(ctx context.Context, job api.InvestigationJob) api.LocalResponse
	ClaimTurn(ctx context.Context, job api.TurnJob) api.LocalResponse
	Call(ctx context.Context, runToken, method, path string, body []byte) api.LocalResponse
	// InvestigationEnded and TurnEnded say whether a claimed job has
	// stopped running (cancelled, finished, reaped). They only read.
	InvestigationEnded(ctx context.Context, iid string) (bool, error)
	TurnEnded(ctx context.Context, mid string) (bool, error)
}

// ModelFactory builds the chat model for a connection.
type ModelFactory func(baseURL, apiKey string) ai.ChatModel

// Config configures a Runner.
type Config struct {
	API    API
	Models ModelFactory
	// Logf logs; nil is log.Printf. Never given a token, a key or a
	// model's text.
	Logf func(format string, args ...any)
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// RenewEvery overrides renewEvery (tests).
	RenewEvery time.Duration
	// Bus, when set, stops a job's model as soon as its Investigation
	// or chat answer changes to ended (a cancel), instead of at the
	// runner's next call to the API.
	Bus event.Bus
}

// job is one unit of work: an investigation or a chat turn.
type job struct {
	inv  *api.InvestigationJob
	turn *api.TurnJob
}

func (j job) id() string {
	if j.turn != nil {
		return j.turn.MessageID
	}
	return j.inv.InvestigationID
}

// Runner is the built-in runner. It implements api.BuiltInRunner.
type Runner struct {
	cfg Config

	mu      sync.Mutex
	base    context.Context
	queue   []job
	queued  map[string]bool
	scan    bool
	running bool
	enabled bool
	down    time.Time
	idle    chan struct{}
}

var _ api.BuiltInRunner = (*Runner)(nil)

// New returns a stopped Runner; Start lets it run jobs.
func New(cfg Config) *Runner {
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.RenewEvery <= 0 {
		cfg.RenewEvery = renewEvery
	}
	return &Runner{cfg: cfg, queued: map[string]bool{}}
}

// Start lets the runner work until ctx ends, and looks for automatic
// investigations already waiting. It starts no goroutine unless the
// connection is enabled and there's work.
func (r *Runner) Start(ctx context.Context) {
	enabled := r.cfg.API.Enabled(ctx)
	r.mu.Lock()
	r.base, r.enabled, r.scan = ctx, enabled, true
	r.mu.Unlock()
	r.wake()
}

// ConnectionChanged re-reads whether the connection is enabled (on a
// change to it), and looks for waiting automatic investigations.
func (r *Runner) ConnectionChanged() {
	r.mu.Lock()
	base := r.base
	r.mu.Unlock()
	if base == nil {
		return
	}
	go func() {
		enabled := r.cfg.API.Enabled(base)
		r.mu.Lock()
		r.enabled, r.down, r.scan = enabled, time.Time{}, true
		r.mu.Unlock()
		r.wake()
	}()
}

// Kick looks for waiting automatic investigations (on a change to one).
// It's cheap and never blocks: the event bus calls it.
func (r *Runner) Kick() {
	r.mu.Lock()
	r.scan = true
	r.mu.Unlock()
	r.wake()
}

// Connected says whether the runner can take work: the connection is
// enabled, and its endpoint hasn't just been unreachable.
func (r *Runner) Connected(ctx context.Context) bool {
	r.mu.Lock()
	started, down := r.base != nil, r.cfg.Now().Before(r.down)
	r.mu.Unlock()
	return started && !down && r.cfg.API.Enabled(ctx)
}

// Answer queues a chat answer.
func (r *Runner) Answer(t api.TurnJob) {
	r.enqueue(job{turn: &t}, true)
}

// Investigate queues an on-demand investigation.
func (r *Runner) Investigate(j api.InvestigationJob) {
	r.enqueue(job{inv: &j}, false)
}

// Active says whether a worker goroutine is running.
func (r *Runner) Active() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

// Idle waits until no worker is running, or ctx ends.
func (r *Runner) Idle(ctx context.Context) error {
	for {
		r.mu.Lock()
		if !r.running {
			r.mu.Unlock()
			return nil
		}
		if r.idle == nil {
			r.idle = make(chan struct{})
		}
		ch := r.idle
		r.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// enqueue adds j, a chat answer ahead of investigations (a person is
// waiting on it), unless it's queued already or the queue is full.
func (r *Runner) enqueue(j job, front bool) {
	r.mu.Lock()
	switch {
	case r.queued[j.id()]:
	case len(r.queue) >= maxQueue:
		r.cfg.Logf("investigate: queue full; %s is left to other runners", j.id())
	case front:
		r.queued[j.id()] = true
		r.queue = append([]job{j}, r.queue...)
	default:
		r.queued[j.id()] = true
		r.queue = append(r.queue, j)
	}
	// A job handed over means the connection was enabled when asked.
	r.enabled = true
	r.mu.Unlock()
	r.wake()
}

// wake starts the worker if there's work and none is running.
func (r *Runner) wake() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running || r.base == nil || r.base.Err() != nil || !r.enabled {
		return
	}
	if len(r.queue) == 0 && !r.scan {
		return
	}
	r.running = true
	go r.work()
}

// work runs jobs one at a time until there are none.
func (r *Runner) work() {
	for {
		j, ok := r.next()
		if !ok {
			return
		}
		r.run(j)
		r.mu.Lock()
		delete(r.queued, j.id())
		r.mu.Unlock()
	}
}

// next pops the next job, scanning for automatic investigations when
// asked to. With none, the worker stops.
func (r *Runner) next() (job, bool) {
	for {
		r.mu.Lock()
		base := r.base
		if base.Err() != nil || !r.enabled {
			r.stop()
			return job{}, false
		}
		if len(r.queue) > 0 {
			j := r.queue[0]
			r.queue = r.queue[1:]
			r.mu.Unlock()
			return j, true
		}
		if !r.scan {
			r.stop()
			return job{}, false
		}
		r.scan = false
		r.mu.Unlock()
		pending, err := r.cfg.API.Pending(base)
		if err != nil {
			r.cfg.Logf("investigate: pending investigations unread: %v", err)
			continue
		}
		if len(pending) > 0 && !r.cfg.API.Enabled(base) {
			r.mu.Lock()
			r.enabled = false
			r.mu.Unlock()
			continue
		}
		r.mu.Lock()
		for i := range pending {
			p := pending[i]
			if !r.queued[p.InvestigationID] && len(r.queue) < maxQueue {
				r.queued[p.InvestigationID] = true
				r.queue = append(r.queue, job{inv: &p})
			}
		}
		r.mu.Unlock()
	}
}

// stop marks the worker stopped; r.mu is held and is released.
func (r *Runner) stop() {
	r.running = false
	if r.idle != nil {
		close(r.idle)
		r.idle = nil
	}
	r.mu.Unlock()
}

// markDown records an unreachable endpoint.
func (r *Runner) markDown() {
	r.mu.Lock()
	r.down = r.cfg.Now().Add(downFor)
	r.mu.Unlock()
}

// run runs one job, logging (never returning) its failure.
func (r *Runner) run(j job) {
	r.mu.Lock()
	base := r.base
	r.mu.Unlock()
	conn, err := r.cfg.API.Connection(base)
	if err != nil {
		if !errors.Is(err, api.ErrNoConnection) {
			r.cfg.Logf("investigate: %s left to other runners: %v", j.id(), err)
		}
		return
	}
	model := r.cfg.Models(conn.Spec.BaseURL, conn.APIKey)
	if j.turn != nil {
		r.answer(base, conn, model, *j.turn)
		return
	}
	r.investigate(base, conn, model, *j.inv)
}
