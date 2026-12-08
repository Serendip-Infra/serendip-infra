package run

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/serendip-infra/serendip-infra/agent/client"
)

// ErrRevoked is the control plane refusing the node's credential (401)
// RevokedAfter times in a row: the agent stops (plan decision 8). The
// command exits with ExitRevoked so its service manager doesn't restart
// it.
var ErrRevoked = errors.New("run: the control plane refused this node's credential (revoked); stopping")

// ExitRevoked is the exit status for ErrRevoked. The unit (T016) lists it
// in RestartPreventExitStatus.
const ExitRevoked = 3

// RevokedAfter is how many 401s in a row stop the agent. One could be a
// proxy's or a passing fault; a revoked credential answers 401 to every
// call, so three come within about 30 s.
const RevokedAfter = 3

// ErrNotDone is a verification's answer when an interrupted operation
// didn't finish: it's reported Failed, never run again (plan decision 8).
var ErrNotDone = errors.New("run: the operation was interrupted before it finished")

// The intervals of plan decision 8, and how the loop paces the rest.
const (
	HeartbeatEvery = 30 * time.Second
	BusyPoll       = 10 * time.Second
	IdlePoll       = 30 * time.Second
	// ProgressEvery spaces progress lines: each is a store write.
	ProgressEvery = time.Second
	// StopGrace is how long a stop (SIGTERM) lets a running operation
	// finish: a host change cut half way is worse than a slow stop. The
	// unit's TimeoutStopSec is longer (T016).
	StopGrace = 60 * time.Second
	// FinishFor bounds the retries of a result the server doesn't take;
	// past it the operation is left Claimed, verified at the next start.
	FinishFor = 10 * time.Minute
)

// maxOpText is the longest progress line, error or result value sent: the
// server's bound is 1024 (core/resource.MaxOperationTextLen).
const maxOpText = 1000

// minSecretLen: a shorter "secret" would blank common words.
const minSecretLen = 8

// API is the part of the agent channel the loop uses (*client.Agent).
type API interface {
	Heartbeat(ctx context.Context, nodeID string, hb client.Heartbeat) error
	SendReport(ctx context.Context, nodeID string, rep client.Report, hw client.Hardware) error
	Operations(ctx context.Context, nodeID string) ([]client.Operation, error)
	Claim(ctx context.Context, nodeID, opID string) (client.Claimed, error)
	Progress(ctx context.Context, nodeID, opID, message string) error
	Finish(ctx context.Context, nodeID, opID string, r client.Result) error
}

// Outcome is what a finished operation found. JoinToken is a token
// operation's hand-over (issueJoinToken, readServerToken): it goes to the
// server's memory only, never into the record.
type Outcome struct {
	Result    map[string]string
	JoinToken string
}

// Executor runs operations. The consent for each is the executed Approval
// that created it (agent/CLAUDE.md); the agent never makes one up.
type Executor interface {
	// Run does op. A join operation's token is in s.JoinToken.
	Run(ctx context.Context, op client.Operation, s *Session) (Outcome, error)
	// Verify finds out what an operation claimed before a crash (or whose
	// claim answer was lost) left behind. It never repeats the work: it
	// checks, and answers the Outcome if the work is done, ErrNotDone if
	// it isn't. A join verified done is a success: it ran before the crash.
	Verify(ctx context.Context, op client.Operation, s *Session) (Outcome, error)
}

// Session is one operation's link back to the control plane: progress
// lines, and the secrets that must never be in what's sent.
type Session struct {
	// JoinToken is a join operation's token from its claim; empty when
	// the claim answer was lost.
	JoinToken string

	mu       sync.Mutex
	secrets  []string
	progress func(string)
}

// NewSession is a session outside the loop (an operation's tests, a
// manual run): progress lines go to progress, and joinToken is marked
// secret.
func NewSession(joinToken string, progress func(string)) *Session {
	s := &Session{JoinToken: joinToken, progress: progress}
	s.Secret(joinToken)
	return s
}

// Secret marks a value (a token the operation read or made) as one that
// no progress line, result or error may quote. Only the literal value is
// matched: an operation that encodes a secret marks the encoded form too.
func (s *Session) Secret(v string) {
	if len(v) < minSecretLen {
		return
	}
	s.mu.Lock()
	s.secrets = append(s.secrets, v)
	s.mu.Unlock()
}

// Progress sends one line, with any secret blanked, on one line and
// within the server's bound.
func (s *Session) Progress(msg string) {
	msg = clip(oneLine(s.Scrub(msg)))
	if msg != "" && s.progress != nil {
		s.progress(msg)
	}
}

// Scrub blanks every secret the session knows in v.
func (s *Session) Scrub(v string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sec := range s.secrets {
		v = strings.ReplaceAll(v, sec, "[redacted]")
	}
	return v
}

// Config is a resident agent's setup.
type Config struct {
	NodeID   string
	API      API
	Executor Executor
	// Version is the agent's, sent in every heartbeat.
	Version string
	// Machine reads the report sent when it changes.
	Machine func(ctx context.Context) client.Report
	// Hardware is measured once, at start, and sent with the first
	// report. Nil when it couldn't be measured: what the server holds is
	// kept.
	Hardware *client.Hardware
	// Membership is a control-plane member's datastore view (T015); nil
	// elsewhere.
	Membership func(ctx context.Context) *client.Membership

	HeartbeatEvery, BusyPoll, IdlePoll  time.Duration
	ProgressEvery, StopGrace, FinishFor time.Duration
	// Logf logs locally (the journal). Nothing secret is passed to it.
	Logf func(format string, args ...any)
}

// Run is `serendip-agent run`'s loop: heartbeats on one goroutine,
// operations one at a time on another, until ctx ends (nil) or the
// credential is refused (ErrRevoked). An operation running when ctx ends
// gets StopGrace to finish and report.
func Run(ctx context.Context, cfg Config) error {
	if cfg.NodeID == "" || cfg.API == nil || cfg.Executor == nil || cfg.Machine == nil {
		return errors.New("run: node ID, API, executor and machine are required")
	}
	for _, d := range []struct {
		v   *time.Duration
		def time.Duration
	}{{&cfg.HeartbeatEvery, HeartbeatEvery}, {&cfg.BusyPoll, BusyPoll}, {&cfg.IdlePoll, IdlePoll},
		{&cfg.ProgressEvery, ProgressEvery}, {&cfg.StopGrace, StopGrace}, {&cfg.FinishFor, FinishFor}} {
		if *d.v <= 0 {
			*d.v = d.def
		}
	}
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	l := &loop{Config: cfg, cancel: cancel, given: map[string]bool{}}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); l.heartbeats(ctx) }()
	go func() { defer wg.Done(); l.operations(ctx) }()
	wg.Wait()
	if errors.Is(context.Cause(ctx), ErrRevoked) {
		return ErrRevoked
	}
	return nil
}

type loop struct {
	Config
	cancel context.CancelCauseFunc
	// refusals counts 401s in a row, across every call.
	refusals atomic.Int32
	// given are operations whose result couldn't be recorded: not tried
	// again in this run (verified at the next start; T018 times them out).
	given map[string]bool
}

// unauthorized notes a call's answer: a 401 counts toward ErrRevoked,
// which stops the agent; a success resets the count. It reports whether
// err was a 401.
func (l *loop) unauthorized(err error) bool {
	if err == nil {
		l.refusals.Store(0)
		return false
	}
	if !errors.Is(err, client.ErrUnauthorized) {
		return false
	}
	if l.refusals.Add(1) >= RevokedAfter {
		l.cancel(ErrRevoked)
	}
	return true
}

// heartbeats sends the report once at start, then a heartbeat every
// interval, carrying the report only when it changed since the last one
// the server took (RP-178).
func (l *loop) heartbeats(ctx context.Context) {
	var sent *client.Report
	failing := false
	beat := func() {
		rep := l.Machine(ctx)
		rep.AgentVersion = l.Version
		var err error
		if sent == nil && l.Hardware != nil {
			err = l.API.SendReport(ctx, l.NodeID, rep, *l.Hardware)
		} else {
			hb := client.Heartbeat{AgentVersion: l.Version}
			if sent == nil || !reflect.DeepEqual(rep, *sent) {
				hb.Report = &rep
			}
			if l.Membership != nil {
				hb.Membership = l.Membership(ctx)
			}
			err = l.API.Heartbeat(ctx, l.NodeID, hb)
		}
		switch {
		case err == nil:
			l.unauthorized(nil)
			sent = &rep
			if failing {
				l.Logf("serendip-agent: the control plane answers again")
			}
			failing = false
		case ctx.Err() != nil:
		case !failing:
			l.unauthorized(err)
			// Logged once, not every 30 s while the control plane is away.
			l.Logf("serendip-agent: heartbeat: %v (retrying every %s)", err, l.HeartbeatEvery)
			failing = true
		default:
			l.unauthorized(err)
		}
	}
	beat()
	t := time.NewTicker(l.HeartbeatEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			beat()
		}
	}
}

// operations polls for operations: every BusyPoll while one is pending or
// running, else every IdlePoll.
func (l *loop) operations(ctx context.Context) {
	failing := false
	for {
		wait := l.IdlePoll
		ops, err := l.API.Operations(ctx, l.NodeID)
		l.unauthorized(err)
		switch {
		case err == nil:
			failing = false
			if l.next(ctx, ops) {
				wait = 0 // one finished: look again at once
			} else if len(ops) > 0 {
				wait = l.BusyPoll
			}
		case ctx.Err() != nil:
			return
		case !failing:
			l.Logf("serendip-agent: list operations: %v", err)
			failing = true
		}
		if ctx.Err() != nil {
			return
		}
		if wait > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}
}

// next handles the first operation it can, oldest first: a Claimed one is
// verified (the agent claimed it before a restart, or lost the claim's
// answer), a Pending one claimed and run. It reports whether it finished
// one.
func (l *loop) next(ctx context.Context, ops []client.Operation) bool {
	for _, op := range ops {
		if l.given[op.Metadata.ID] {
			continue
		}
		switch op.Status.Phase {
		case client.PhaseClaimed:
			l.Logf("serendip-agent: operation %s (%s) was claimed before; verifying, not re-running", op.Metadata.ID, op.Spec.Type)
			l.execute(ctx, op, "", true)
			return true
		case client.PhasePending:
			claimed, err := l.API.Claim(ctx, l.NodeID, op.Metadata.ID)
			l.unauthorized(err)
			if _, ok := errors.AsType[*client.ConflictError](err); ok {
				// Not ready (its join token isn't made yet) or changed:
				// try the next, and this one again at the next poll.
				continue
			}
			if err != nil {
				if ctx.Err() == nil {
					l.Logf("serendip-agent: claim operation %s: %v", op.Metadata.ID, err)
				}
				return false
			}
			l.execute(ctx, claimed.Operation, claimed.JoinToken, false)
			return true
		}
	}
	return false
}

// opContext is an operation's context: a stop (ctx ending) gives it
// StopGrace to finish; a revoked credential ends it at once.
func (l *loop) opContext(ctx context.Context, id string) (context.Context, func()) {
	opCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	done := make(chan struct{})
	go func() {
		select {
		case <-done:
			return
		case <-ctx.Done():
		}
		if !errors.Is(context.Cause(ctx), ErrRevoked) {
			l.Logf("serendip-agent: stopping: operation %s gets %s to finish", id, l.StopGrace)
			select {
			case <-done:
				return
			case <-time.After(l.StopGrace):
			}
		}
		cancel()
	}()
	return opCtx, func() { close(done); cancel() }
}

// execute runs (or verifies) one claimed operation and reports how it
// ended.
func (l *loop) execute(ctx context.Context, op client.Operation, joinToken string, verify bool) {
	id := op.Metadata.ID
	opCtx, done := l.opContext(ctx, id)
	defer done()

	s := &Session{JoinToken: joinToken}
	s.Secret(joinToken)
	var last time.Time
	s.progress = func(msg string) {
		if wait := l.ProgressEvery - time.Since(last); !last.IsZero() && wait > 0 {
			select {
			case <-opCtx.Done():
				return
			case <-time.After(wait):
			}
		}
		last = time.Now()
		err := l.API.Progress(opCtx, l.NodeID, id, msg)
		l.unauthorized(err)
		if err != nil && opCtx.Err() == nil {
			l.Logf("serendip-agent: progress on %s: %v", id, err)
		}
	}

	var out Outcome
	var err error
	if verify {
		out, err = l.Executor.Verify(opCtx, op, s)
	} else {
		l.Logf("serendip-agent: running operation %s (%s)", id, op.Spec.Type)
		out, err = l.Executor.Run(opCtx, op, s)
	}
	s.Secret(out.JoinToken)
	if opCtx.Err() != nil {
		// Cut short (revoked, or a stop's grace ran out): it stays
		// Claimed, and the next start verifies it.
		l.Logf("serendip-agent: operation %s was cut short; the next start verifies it", id)
		return
	}

	res := client.Result{Phase: client.PhaseSucceeded, Result: out.Result, JoinToken: out.JoinToken}
	if err != nil {
		msg := err.Error()
		if errors.Is(err, ErrNotDone) && verify {
			msg = "interrupted before it finished, and not re-run: " + msg
			if needsJoinToken(op.Spec.Type) && joinToken == "" {
				// Its token was handed over once, in a claim answer that
				// was lost (RP-179): asking again needs a new approval.
				msg += " (its join token was lost with the claim's answer)"
			}
		}
		res = client.Result{Phase: client.PhaseFailed, Error: clip(oneLine(s.Scrub(msg)))}
	}
	res.Result = scrubResult(s, res.Result)
	l.finish(opCtx, op, res)
}

// refusedResult is the last result sent when the server refuses the
// agent's own: short and plain, so it lands.
const refusedResult = "the control plane refused the agent's result; see the node's journal"

// finish posts a result until the server takes it, for up to FinishFor. A
// 409 is a result already recorded (the answer to an earlier post was
// lost); a result refused as invalid is replaced by a failure that says
// so.
func (l *loop) finish(ctx context.Context, op client.Operation, res client.Result) {
	id := op.Metadata.ID
	backoff, until := time.Second, time.Now().Add(l.FinishFor)
	for {
		err := l.API.Finish(ctx, l.NodeID, id, res)
		l.unauthorized(err)
		if err == nil {
			l.Logf("serendip-agent: operation %s (%s) %s", id, op.Spec.Type, strings.ToLower(res.Phase))
			return
		}
		if _, ok := errors.AsType[*client.ConflictError](err); ok {
			l.Logf("serendip-agent: operation %s: its result was already recorded", id)
			return
		}
		if ctx.Err() != nil {
			return
		}
		if se, ok := errors.AsType[*client.StatusError](err); ok && se.Code >= 400 && se.Code < 500 && se.Code != 429 {
			l.Logf("serendip-agent: operation %s: the control plane refused its result: %v", id, err)
			switch res.Error {
			case refusedResult:
				l.given[id] = true
				return
			default:
				res = client.Result{Phase: client.PhaseFailed, Error: refusedResult}
				continue
			}
		}
		// No answer, a 5xx or 429, or a 401 not yet taken as revoked.
		if time.Now().After(until) {
			l.Logf("serendip-agent: operation %s: its result wasn't recorded in %s; the next start verifies it", id, l.FinishFor)
			l.given[id] = true
			return
		}
		l.Logf("serendip-agent: report operation %s: %v (retrying)", id, err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, l.IdlePoll)
	}
}

func needsJoinToken(t string) bool { return t == "joinWorker" || t == "joinServer" }

func scrubResult(s *Session, r map[string]string) map[string]string {
	if r == nil {
		return nil
	}
	out := make(map[string]string, len(r))
	for k, v := range r {
		out[clip(oneLine(s.Scrub(k)))] = clip(oneLine(s.Scrub(v)))
	}
	return out
}

// oneLine joins lines and drops tabs: the server takes one line.
func oneLine(s string) string {
	s = strings.NewReplacer("\r\n", " | ", "\n", " | ", "\r", " ", "\t", " ").Replace(s)
	return strings.TrimSpace(s)
}

// clip keeps s within maxOpText bytes, cut on a character boundary.
func clip(s string) string { return truncate(s, maxOpText) }

// truncate cuts s to at most n bytes of valid UTF-8.
func truncate(s string, n int) string {
	s = strings.ToValidUTF8(s, "?")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// Ops is an Executor by operation type. A type it doesn't hold fails
// with a reason; T014 and T015 register the real ones.
type Ops map[string]Op

// Op is one operation type's run and verification.
type Op struct {
	Run    func(ctx context.Context, op client.Operation, s *Session) (Outcome, error)
	Verify func(ctx context.Context, op client.Operation, s *Session) (Outcome, error)
}

func (o Ops) find(t string) (Op, error) {
	op, ok := o[t]
	if !ok || op.Run == nil {
		return Op{}, fmt.Errorf("this agent can't run %q operations (upgrade it)", t)
	}
	return op, nil
}

// Run runs op's type.
func (o Ops) Run(ctx context.Context, op client.Operation, s *Session) (Outcome, error) {
	h, err := o.find(op.Spec.Type)
	if err != nil {
		return Outcome{}, err
	}
	return h.Run(ctx, op, s)
}

// Verify verifies op's type; a type without a verification can't tell, so
// it's not done.
func (o Ops) Verify(ctx context.Context, op client.Operation, s *Session) (Outcome, error) {
	h, err := o.find(op.Spec.Type)
	if err != nil {
		return Outcome{}, err
	}
	if h.Verify == nil {
		return Outcome{}, fmt.Errorf("%w (%s can't be checked)", ErrNotDone, op.Spec.Type)
	}
	return h.Verify(ctx, op, s)
}
