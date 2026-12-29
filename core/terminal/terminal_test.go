package terminal

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeConn is a shell that shows what's typed, as a terminal does.
type fakeConn struct {
	out    chan []byte
	fails  chan error
	closed chan struct{}
	once   sync.Once
	size   Size
}

func (c *fakeConn) Read(p []byte) (int, error) {
	select {
	case b := <-c.out:
		return copy(p, b), nil
	default:
	}
	select {
	case b := <-c.out:
		return copy(p, b), nil
	case err := <-c.fails:
		return 0, err
	case <-c.closed:
		return 0, errors.New("closed")
	}
}

func (c *fakeConn) Write(p []byte) (int, error) {
	select {
	case c.out <- bytes.Clone(p):
		return len(p), nil
	case <-c.closed:
		return 0, errors.New("closed")
	}
}
func (c *fakeConn) Resize(s Size) error { c.size = s; return nil }
func (c *fakeConn) Close() error        { c.once.Do(func() { close(c.closed) }); return nil }

type fakeStore struct {
	mu      sync.Mutex
	open    map[string]store.TerminalSession
	ends    map[string]store.TerminalEnd
	fails   error
	failEnd error // an end that can't be recorded
}

func (f *fakeStore) StartTerminal(_ context.Context, s store.TerminalSession) (store.TerminalSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fails != nil {
		return s, f.fails
	}
	f.open[s.ID] = s
	return s, nil
}

func (f *fakeStore) EndTerminal(_ context.Context, id string, end store.TerminalEnd) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.open[id]; !ok {
		return store.ErrNotFound
	}
	if f.failEnd != nil {
		return f.failEnd
	}
	delete(f.open, id)
	f.ends[id] = end
	return nil
}

func (f *fakeStore) OpenTerminals(context.Context) (out []store.TerminalSession, _ error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.open {
		out = append(out, s)
	}
	return out, nil
}

// world is one Deployment, "d" in "e", with an instance "web-1".
type world struct {
	mu        sync.Mutex
	m         *Manager
	store     *fakeStore
	terminals bool
	permitted bool
	signedIn  bool
	deployed  bool
	person    string
	instances []Instance
	listErr   error
	openErr   error
	endErr    error
	conns     []*fakeConn
	swept     []string

	endsOpening bool // the sign-in ends after it was checked, before the session exists
}

func (w *world) TerminalInstances(context.Context, resource.Deployment, resource.Environment) ([]Instance, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.endsOpening {
		w.signedIn, w.endsOpening = false, false
		w.m.Recheck(w.person)
	}
	return w.instances, w.listErr
}

func (w *world) OpenTerminal(context.Context, resource.Deployment, resource.Environment, Place, string, Size) (Conn, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.openErr != nil {
		return nil, w.openErr
	}
	c := &fakeConn{out: make(chan []byte, 64), fails: make(chan error, 1), closed: make(chan struct{})}
	w.conns = append(w.conns, c)
	return c, nil
}

func (w *world) EndMarked(_ context.Context, _ resource.Deployment, _ resource.Environment, _ Place, mark string) error {
	time.Sleep(2 * time.Second) // as the real one, about
	w.mu.Lock()
	defer w.mu.Unlock()
	w.swept = append(w.swept, mark)
	return w.endErr
}

func (w *world) set(change func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change()
}

func (w *world) caller(context.Context) (policy.Principal, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return policy.Principal{Type: resource.PrincipalPerson, ID: w.person}, w.signedIn, nil
}

func newWorld() *world {
	w := &world{store: &fakeStore{open: map[string]store.TerminalSession{}, ends: map[string]store.TerminalEnd{}},
		terminals: true, permitted: true, signedIn: true, deployed: true, person: "alex", instances: []Instance{{"web-1", []string{"main", "helper"}}}}
	w.m = NewManager(Config{Opener: w, Store: w.store,
		Deployments: func(_ context.Context, id string) (d resource.Deployment, err error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if id != "d" || !w.deployed {
				return d, store.ErrNotFound
			}
			d.Metadata = resource.Metadata{ID: id, OwnerRefs: []resource.OwnerRef{{Kind: resource.KindEnvironment, ID: "e"}}}
			return d, nil
		},
		Environments: func(_ context.Context, id string) (e resource.Environment, err error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			e.Metadata.ID, e.Spec.Terminals = id, w.terminals
			return e, nil
		},
		Decide: func(_ context.Context, _ policy.Principal, a policy.Action, at resource.Scope) (policy.Decision, error) {
			w.mu.Lock()
			defer w.mu.Unlock()
			if a.Name != policy.ActionDeploymentTerminal || at != (resource.Scope{Kind: resource.KindDeployment, ID: "d"}) || !w.permitted {
				return policy.Decision{Effect: policy.Deny}, nil
			}
			return policy.Decision{Effect: policy.Allow, Evidence: &policy.Evidence{AssignmentID: "as-1", RoleName: "Owner"}}, nil
		}})
	return w
}

// counted is how many sessions the server's limit counts.
func (w *world) counted() int {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	return len(w.m.open)
}

// recorded is a session's end, and how many are open in the store.
func (w *world) recorded(id string) (store.TerminalEnd, int) {
	w.store.mu.Lock()
	defer w.store.mu.Unlock()
	return w.store.ends[id], len(w.store.open)
}

func (w *world) sweeps() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.swept...)
}

func (w *world) request() Request {
	return Request{Deployment: "d", Size: Size{80, 24}, Caller: w.caller}
}

func (w *world) open(t *testing.T) (*Session, *fakeConn) {
	t.Helper()
	s, err := w.m.Open(t.Context(), w.request())
	if err != nil {
		t.Fatal(err)
	}
	return s, w.conns[len(w.conns)-1]
}

// Every way a session ends (criterion 17): with its reason, within a minute
// where something changed, its processes ended and its end recorded.
func TestSession_Ends(t *testing.T) {
	const minute = time.Minute
	for name, tt := range map[string]struct {
		do     func(w *world, s *Session, c *fakeConn)
		want   Reason
		within time.Duration
		after  time.Duration // not before
	}{
		"idle":              {func(*world, *Session, *fakeConn) {}, Idle, IdleLimit, IdleLimit},
		"idle, with output": {func(_ *world, _ *Session, c *fakeConn) { go chatter(c) }, Idle, IdleLimit, IdleLimit},
		"too long": {func(_ *world, s *Session, _ *fakeConn) {
			go func() {
				for {
					s.Type([]byte("x"))
					select {
					case <-time.After(5 * time.Minute):
					case <-s.Done():
						return
					}
				}
			}()
		}, TooLong, TotalLimit, TotalLimit},
		"signed out":       {func(w *world, _ *Session, _ *fakeConn) { w.set(func() { w.signedIn = false }) }, SignedOut, minute, 0},
		"someone else now": {func(w *world, _ *Session, _ *fakeConn) { w.set(func() { w.person = "sam" }) }, SignedOut, minute, 0},
		"permission taken": {func(w *world, _ *Session, _ *fakeConn) { w.set(func() { w.permitted = false }) }, NotPermitted, minute, 0},
		"switched off":     {func(w *world, _ *Session, _ *fakeConn) { w.set(func() { w.terminals = false }) }, NotAllowedHere, minute, 0},
		"instance gone":    {func(w *world, _ *Session, _ *fakeConn) { w.set(func() { w.instances = nil }) }, InstanceGone, minute, 0},
		"container gone": {func(w *world, _ *Session, _ *fakeConn) {
			w.set(func() { w.instances[0].Containers = []string{"helper"} })
		}, InstanceGone, minute, 0},
		"app deleted":      {func(w *world, _ *Session, _ *fakeConn) { w.set(func() { w.deployed = false }) }, InstanceGone, minute, 0},
		"can't be checked": {func(w *world, _ *Session, _ *fakeConn) { w.set(func() { w.listErr = errors.New("no answer") }) }, CheckFailed, 2 * checkEvery, 2 * checkEvery},
		"exit":             {func(_ *world, _ *Session, c *fakeConn) { c.fails <- io.EOF }, Exited, 0, 0},
		"no shell":         {func(_ *world, _ *Session, c *fakeConn) { c.fails <- ErrNoShell }, NoShell, 0, 0},
		"cut":              {func(_ *world, _ *Session, c *fakeConn) { c.fails <- errors.New("reset") }, ConnectionLost, 0, 0},
		"stopped with its shell": {func(w *world, _ *Session, c *fakeConn) {
			w.set(func() { w.instances = nil })
			c.fails <- io.EOF
		}, InstanceGone, 0, 0},
		"exit after signing out": {func(w *world, _ *Session, c *fakeConn) {
			w.set(func() { w.signedIn = false })
			c.fails <- io.EOF
		}, SignedOut, 0, 0},
		"idle, though nothing keeps coming": {func(_ *world, s *Session, _ *fakeConn) {
			go func() {
				for s.Reason() == "" {
					s.Type(nil)
					select {
					case <-time.After(time.Minute):
					case <-s.Done():
					}
				}
			}()
		}, Idle, IdleLimit, IdleLimit},
		"idle, though its screen keeps answering": {func(_ *world, s *Session, _ *fakeConn) {
			go func() {
				for s.Reason() == "" {
					s.Answer([]byte("\x1b[1;1R"))
					select {
					case <-time.After(time.Minute):
					case <-s.Done():
					}
				}
			}()
		}, Idle, IdleLimit, IdleLimit},
		"closed":         {func(_ *world, s *Session, _ *fakeConn) { s.Close() }, Closed, 0, 0},
		"server stopped": {func(w *world, _ *Session, _ *fakeConn) { go w.m.Stop(context.Background()) }, ServerStopped, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				s, c := w.open(t)
				start := time.Now()
				told := make(chan Reason, 1)
				go func() {
					r, _ := s.Stream(context.Background(), func([]byte) error { return nil })
					told <- r
				}()
				tt.do(w, s, c)
				r := <-told
				if took := time.Since(start); r != tt.want || took > tt.within || took < tt.after {
					t.Errorf("ended %q after %s, want %q within %s", r, took, tt.want, tt.within)
				}
				if r.Text() == "" {
					t.Errorf("%q has no words", r)
				}
				<-s.Done()
				if end, _ := w.recorded(s.ID()); end != (store.TerminalEnd{Because: string(tt.want)}) {
					t.Errorf("recorded %+v", end)
				}
				sweeps := w.sweeps()
				if swept := len(sweeps) == 1 && sweeps[0] == s.ID(); swept != (tt.want != NoShell && name != "app deleted") {
					t.Errorf("swept %v", sweeps)
				}
				<-s.Gone()
				if _, err := w.m.Session(s.ID(), "alex"); !errors.Is(err, ErrNotFound) {
					t.Errorf("still there: %v", err)
				}
				var ended *ErrEnded
				if err := s.Type([]byte("x")); !errors.As(err, &ended) || ended.Reason != tt.want {
					t.Errorf("typing after the end: %v", err)
				}
			})
		})
	}
}

func chatter(c *fakeConn) {
	for {
		select {
		case c.out <- []byte("tick"):
		case <-c.closed:
			return
		}
		select {
		case <-time.After(time.Second):
		case <-c.closed:
			return
		}
	}
}

// One failed check isn't an end, and typing keeps a session open.
func TestSession_StaysOpen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		s, _ := w.open(t)
		go s.Stream(context.Background(), func([]byte) error { return nil })
		for i := range 6 {
			time.Sleep(IdleLimit - time.Minute)
			w.set(func() { w.listErr = errors.New("no answer") })
			time.Sleep(checkEvery - time.Second) // so at most one check fails
			w.set(func() { w.listErr = nil })
			if err := s.Type([]byte("x")); err != nil {
				t.Fatalf("round %d: %v", i, err)
			}
		}
		s.Close()
		<-s.Done()
	})
}

// A session nobody reads ends, and so does one whose reader goes away.
func TestSession_Reader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		s, _ := w.open(t)
		start := time.Now()
		<-s.Done()
		if s.Reason() != Disconnected || time.Since(start) > time.Minute {
			t.Errorf("unread: %q after %s", s.Reason(), time.Since(start))
		}
		s, _ = w.open(t)
		ctx, cancel := context.WithCancel(t.Context())
		first := make(chan Reason, 1)
		go func() { r, _ := s.Stream(ctx, func([]byte) error { return nil }); first <- r }()
		synctest.Wait()
		if _, err := s.Stream(t.Context(), func([]byte) error { return nil }); !errors.Is(err, ErrAttached) {
			t.Errorf("a second reader: %v", err)
		}
		cancel()
		if r := <-first; r != Disconnected {
			t.Errorf("reader left: %q", r)
		}
		s, c := w.open(t)
		c.out <- []byte("x")
		if r, _ := s.Stream(t.Context(), func([]byte) error { return errors.New("gone") }); r != Disconnected {
			t.Errorf("reader failed: %q", r)
		}
		<-s.Done()
	})
}

// Output nobody takes is bounded: the container waits, and nothing is lost.
func TestSession_OutputIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		s, c := w.open(t)
		const chunk, chunks = 32 << 10, 100
		var sent atomic.Int64
		go func() {
			for range chunks {
				c.out <- make([]byte, chunk)
				sent.Add(chunk)
			}
			c.fails <- io.EOF
		}()
		synctest.Wait()
		s.out.mu.Lock()
		held := len(s.out.waiting)
		s.out.mu.Unlock()
		if held > maxOutput || held < maxOutput-chunk {
			t.Errorf("%d bytes wait, want about %d", held, maxOutput)
		}
		if sent.Load() == chunk*chunks {
			t.Error("the container wasn't held up")
		}
		got := 0
		if r, _ := s.Stream(t.Context(), func(p []byte) error { got += len(p); return nil }); r != Exited || got != chunk*chunks {
			t.Errorf("%q after %d bytes, want all %d", r, got, chunk*chunks)
		}
		<-s.Done()
	})
}

// Whoever may no longer see it isn't shown what waited.
func TestSession_NoOutputAfterPermissionEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		s, c := w.open(t)
		c.out <- []byte("late")
		synctest.Wait()
		s.end(NotPermitted)
		if r, _ := s.Stream(t.Context(), func(p []byte) error {
			if p != nil {
				t.Errorf("shown %q", p)
			}
			return nil
		}); r != NotPermitted {
			t.Errorf("reason %q", r)
		}
		<-s.Done()
	})
}

// A sign-in that ended closes its person's terminals at once, and only theirs.
func TestRecheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		s, _ := w.open(t)
		go s.Stream(t.Context(), func([]byte) error { return nil })
		began := time.Now()
		w.m.Recheck("alex") // still signed in
		synctest.Wait()
		w.set(func() { w.signedIn = false })
		w.m.Recheck("sam")
		synctest.Wait()
		if r := s.Reason(); r != "" {
			t.Fatalf("ended: %q", r)
		}
		w.m.Recheck("alex")
		w.m.Recheck("alex")
		synctest.Wait()
		if r := s.Reason(); r != SignedOut || time.Since(began) != 0 {
			t.Errorf("%q after %s", r, time.Since(began))
		}
		<-s.Done()
	})
}

// A sign-in that ends while the terminal is being opened closes it too.
func TestRecheck_WhileOpening(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		began := time.Now()
		w.set(func() { w.endsOpening = true })
		s, _ := w.open(t)
		go s.Stream(t.Context(), func([]byte) error { return nil })
		synctest.Wait()
		if r := s.Reason(); r != SignedOut || time.Since(began) != 0 {
			t.Errorf("%q after %s", r, time.Since(began))
		}
		<-s.Done()
	})
}

func isRefused(err error, r Reason) bool {
	var refused *Refused
	return errors.As(err, &refused) && refused.Reason == r
}

func TestOpen_Refused(t *testing.T) {
	for name, tt := range map[string]struct {
		change func(w *world)
		want   Reason
	}{
		"signed out":   {func(w *world) { w.signedIn = false }, SignedOut},
		"no role":      {func(w *world) { w.permitted, w.terminals = false, false }, NotPermitted},
		"switched off": {func(w *world) { w.terminals = false }, NotAllowedHere},
		"stopped":      {func(w *world) { w.instances = nil }, InstanceGone},
		"deleted":      {func(w *world) { w.deployed = false }, InstanceGone},
	} {
		w := newWorld()
		tt.change(w)
		if _, err := w.m.Open(t.Context(), w.request()); !isRefused(err, tt.want) {
			t.Errorf("%s: %v, want %q", name, err, tt.want)
		}
		if len(w.conns)+len(w.store.open)+len(w.store.ends) != 0 {
			t.Errorf("%s: something was opened or recorded", name)
		}
	}
	// Whom no role helps is told so.
	for name, p := range map[string]policy.Principal{"API key": {Type: resource.PrincipalAPIKey, ID: "ci"},
		"agent": {Type: resource.PrincipalAgent, ID: "a"}, "assistant": {Type: resource.PrincipalPerson, ID: "alex", Via: "mcp"}} {
		w := newWorld()
		w.permitted = false
		r := w.request()
		r.Caller = func(context.Context) (policy.Principal, bool, error) { return p, true, nil }
		if _, err := w.m.Open(t.Context(), r); !isRefused(err, NotAPerson) {
			t.Errorf("%s: %v", name, err)
		}
	}
	w := newWorld()
	for _, tt := range []struct {
		change func(r *Request)
		want   error
	}{
		{func(r *Request) { r.Size = Size{0, 24} }, ErrSize},
		{func(r *Request) { r.Size = Size{80, 1001} }, ErrSize},
		{func(r *Request) { r.Instance = "other-app-1" }, ErrPlace},
		{func(r *Request) { r.Container = "nope" }, ErrPlace},
	} {
		r := w.request()
		tt.change(&r)
		if _, err := w.m.Open(t.Context(), r); !errors.Is(err, tt.want) || !errors.Is(err, resource.ErrValidation) {
			t.Errorf("%+v: %v, want %v", r, err, tt.want)
		}
	}
	// What can't be recorded isn't opened, and doesn't count.
	w.store.fails = errors.New("disk full")
	for range MaxPerPerson + 1 {
		if _, err := w.m.Open(t.Context(), w.request()); !errors.Is(err, w.store.fails) || len(w.conns) != 0 {
			t.Errorf("not recorded: %v, %d opened", err, len(w.conns))
		}
	}
}

func TestOpen_Limits(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		first, _ := w.open(t)
		w.open(t)
		if _, err := w.m.Open(t.Context(), w.request()); !errors.Is(err, ErrTooManyYours) {
			t.Errorf("a third: %v", err)
		}
		// Closing one makes room at once for its person, though it's still
		// being tidied up, which counts for the server.
		first.Close()
		w.open(t)
		if n := w.counted(); n != 3 {
			t.Errorf("%d counted, want 3", n)
		}
		<-first.Done()
		as := func(who string) Request {
			r := w.request()
			r.Caller = func(context.Context) (policy.Principal, bool, error) {
				return policy.Principal{Type: resource.PrincipalPerson, ID: who}, true, nil
			}
			return r
		}
		for i := range MaxOpen - 2 {
			if _, err := w.m.Open(t.Context(), as(string(rune('a'+i/2)))); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := w.m.Open(t.Context(), as("z")); !errors.Is(err, ErrTooMany) {
			t.Errorf("one more than the server's: %v", err)
		}
		err := w.m.Stop(t.Context())
		if _, open := w.recorded(""); err != nil || open != 0 {
			t.Errorf("Stop = %v, %d still open", err, open)
		}
		if _, err := w.m.Open(t.Context(), as("z")); !errors.Is(err, ErrStopping) {
			t.Errorf("after Stop: %v", err)
		}
	})
}

// A shell that may have started is ended though it was never used, and
// another person's session is as if it weren't there.
func TestOpen_FailsAndOthers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.openErr, w.endErr = errors.New("timed out"), errors.New("no answer")
		if _, err := w.m.Open(t.Context(), w.request()); !errors.Is(err, w.openErr) {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		sweeps := w.sweeps()
		if len(sweeps) != 1 || w.counted() != 0 {
			t.Fatalf("swept %v, %d counted", sweeps, w.counted())
		}
		if end, _ := w.recorded(sweeps[0]); end != (store.TerminalEnd{Because: string(NotOpened), ProcessesMayRemain: true}) {
			t.Errorf("recorded %+v", end)
		}
		w.set(func() { w.openErr = nil })
		s, c := w.open(t)
		if s.Place() != (Place{"web-1", "main"}) {
			t.Errorf("opened in %+v, want the app's own container", s.Place())
		}
		for _, who := range []string{"sam", ""} {
			if _, err := w.m.Session(s.ID(), who); !errors.Is(err, ErrNotFound) {
				t.Errorf("%q finds it: %v", who, err)
			}
		}
		if got, err := w.m.Session(s.ID(), "alex"); err != nil || got != s {
			t.Errorf("its person: %v", err)
		}
		if err := s.Resize(Size{120, 40}); err != nil || c.size != (Size{120, 40}) {
			t.Errorf("resize: %v, %v", err, c.size)
		}
		s.Close()
		<-s.Done()
	})
}

// A machine that slept wakes with its timers where they were: the limits go
// by the clock.
func TestOverdue(t *testing.T) {
	opened := wallNow()
	for name, tt := range map[string]struct {
		now, typed time.Duration
		want       Reason
	}{
		"in use":           {TotalLimit - time.Second, TotalLimit - time.Minute, ""},
		"slept while idle": {IdleLimit + time.Minute, 0, Idle},
		"slept for hours":  {8 * time.Hour, 0, TooLong},
	} {
		s := &Session{opened: opened, lastTyped: opened.Add(tt.typed)}
		if got := s.overdue(opened.Add(tt.now)); got != tt.want {
			t.Errorf("%s: %q, want %q", name, got, tt.want)
		}
	}
}

// The first key after a long sleep ends an idle session; the shell never
// sees it.
func TestType_AfterASleep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		s, _ := w.open(t)
		go s.Stream(context.Background(), func([]byte) error { return nil })
		synctest.Wait()
		s.mu.Lock()
		s.lastTyped = s.lastTyped.Add(-IdleLimit)
		s.mu.Unlock()
		var ended *ErrEnded
		if err := s.Type([]byte("rm\r")); !errors.As(err, &ended) || ended.Reason != Idle {
			t.Errorf("typing: %v, want ended as idle", err)
		}
		<-s.Done()
	})
}

// One end that can't be recorded doesn't leave the others running.
func TestRecover_GoesOnAfterAFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		for _, id := range []string{"a", "b", "c"} {
			w.store.open[id] = store.TerminalSession{ID: id, Deployment: "d", Environment: "e", Instance: "web-1", Container: "main"}
		}
		w.store.failEnd = errors.New("disk full")
		if err := w.m.Recover(t.Context()); err == nil {
			t.Error("said nothing of an end that wasn't recorded")
		}
		if got := len(w.sweeps()); got != 3 {
			t.Errorf("ended the processes of %d sessions, want all 3", got)
		}
	})
}

// The next start ends what a crash left open, once the platform answers.
func TestRecover(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.store.open["old"] = store.TerminalSession{ID: "old", Deployment: "d", Environment: "e", Instance: "web-1", Container: "main"}
		w.store.open["gone"] = store.TerminalSession{ID: "gone", Deployment: "deleted", Environment: "e", Instance: "x", Container: "main"}
		live, _ := w.open(t)
		go live.Stream(context.Background(), func([]byte) error { return nil })
		w.set(func() { w.endErr = errors.New("not ready") })
		time.AfterFunc(2*time.Minute, func() { w.set(func() { w.endErr = nil }) })
		if err := w.m.Recover(t.Context()); err != nil {
			t.Fatal(err)
		}
		want := store.TerminalEnd{Because: string(ServerStopped)}
		old, open := w.recorded("old")
		if gone, _ := w.recorded("gone"); old != want || gone != want || open != 1 || live.Reason() != "" {
			t.Errorf("ends %+v and %+v, %d open", old, gone, open)
		}
		live.Close()
		<-live.Done()
		// The platform never answers: said, not kept for ever.
		w.store.open["old2"] = store.TerminalSession{ID: "old2", Deployment: "d", Environment: "e", Instance: "web-1", Container: "main"}
		w.set(func() { w.endErr = errors.New("not ready") })
		if err := w.m.Recover(t.Context()); err != nil || !w.store.ends["old2"].ProcessesMayRemain {
			t.Errorf("never reachable: %v, %+v", err, w.store.ends["old2"])
		}
	})
}

// A secret typed and shown is in no log and nowhere in the store's files
// (criterion 16).
func TestNothingTypedIsKept(t *testing.T) {
	const secret = "hunter2-planted-secret"
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	dir := t.TempDir()
	db, err := sqlite.Open(t.Context(), filepath.Join(dir, "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := sqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	w := newWorld()
	w.m.cfg.Store = sqlite.NewTerminals(db)
	w.endErr = errors.New("no answer") // so that something is logged
	ctx := audit.WithActor(t.Context(), "person:alex")
	s, err := w.m.Open(ctx, w.request())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Type([]byte("export TOKEN=" + secret + "\n")); err != nil {
		t.Fatal(err)
	}
	var shown strings.Builder
	r, _ := s.Stream(ctx, func(p []byte) error {
		shown.Write(p)
		w.conns[0].fails <- errors.New("reset")
		return nil
	})
	<-s.Done()
	if !strings.Contains(shown.String(), secret) || r != ConnectionLost {
		t.Fatalf("shown %q, ended %q", shown.String(), r)
	}
	if !strings.Contains(logged.String(), s.ID()) || strings.Contains(logged.String(), secret) {
		t.Errorf("logged %q", logged.String())
	}
	var entries int
	if err := db.QueryRow(`SELECT count(*) FROM audit_log WHERE verb = 'session' AND actor = 'person:alex'`).Scan(&entries); err != nil || entries != 2 {
		t.Errorf("%d entries, %v; want 2", entries, err)
	}
	// Though the request's context carried no decision.
	if err := db.QueryRow(`SELECT count(*) FROM audit_log WHERE verb = 'session' AND policy_decision LIKE 'allow: Owner (as-1)%'`).Scan(&entries); err != nil || entries != 1 {
		t.Errorf("%d entries say what allowed it, %v; want the start", entries, err)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	read := 0
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue // the lock, on Windows
		}
		read += len(b)
		if bytes.Contains(b, []byte(secret)) {
			t.Errorf("%s holds the secret", filepath.Base(f))
		}
	}
	if read == 0 {
		t.Error("no file of the store was read")
	}
	if err := db.Close(); err != nil {
		t.Error(err)
	}
}

// A session that ended before its reader came still says why, and only so
// long; meanwhile it takes nobody's place.
func TestSession_EndsBeforeItsReader(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		s, c := w.open(t)
		c.fails <- ErrNoShell
		<-s.Done()
		found, err := w.m.Session(s.ID(), s.person)
		if err != nil {
			t.Fatal(err)
		}
		if r, err := found.Stream(t.Context(), func([]byte) error { return nil }); r != NoShell || err != nil {
			t.Errorf("ended because %q, %v", r, err)
		}
		<-s.Gone()

		for range MaxOpen + 1 { // unread, all at once
			s, c = w.open(t)
			c.fails <- ErrNoShell
			<-s.Done()
		}
		synctest.Wait()
		if n := w.counted(); n != MaxOpen {
			t.Errorf("%d wait for a reader, want %d", n, MaxOpen)
		}
		time.Sleep(attachWithin + time.Second)
		if n := w.counted(); n != 0 {
			t.Errorf("%d are still kept", n)
		}
		if _, err := w.m.Session(s.ID(), s.person); !errors.Is(err, ErrNotFound) {
			t.Errorf("still there: %v", err)
		}
	})
}
