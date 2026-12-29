package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/terminal"
)

// Asking whether a console session is still signed in doesn't keep it alive,
// where a request of the person's does.
func TestSignIn_AskingIsNotActivity(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	c := &Console{Sessions: NewSessions(SessionConfig{Now: func() time.Time { return now }}), Now: func() time.Time { return now }}
	id, err := c.Sessions.create(identity.Principal{Subject: "alex"}, identity.Tokens{Expiry: now.Add(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	s := c.signInOf(context.WithValue(t.Context(), sessionContextKey{}, c.Sessions.lookup(id)))
	asked := func(want bool) {
		t.Helper()
		if p, ok, err := s.still(t.Context()); ok != want || err != nil || (ok && p.Subject != "alex") {
			t.Fatalf("signed in: %v %v %v, want %v", p, ok, err, want)
		}
	}
	for range 5 {
		asked(true)
		now = now.Add(5 * time.Minute)
	}
	c.Sessions.lookup(id) // the person did something
	now = now.Add(25 * time.Minute)
	asked(true)
	now = now.Add(6 * time.Minute)
	asked(false)
	if s := c.signInOf(t.Context()); s == nil {
		t.Fatal("no sign-in")
	} else if _, ok, _ := s.still(t.Context()); ok {
		t.Error("a request without a session is signed in")
	}
}

// What an open terminal asks by itself doesn't keep its person signed in; what
// they type, and any other request, does.
func TestSignIn_TerminalUpkeepIsNotActivity(t *testing.T) {
	const session = "/v1/deployments/d1/terminals/s1"
	for path, itself := range map[string]bool{session + "/size": true, session + "/output": true, session + "/input": true, session + "/close": false,
		"/v1/deployments/d1/terminals": false, "/v1/deployments/d1/logs": false, "/v1/projects": false} {
		now := time.Unix(1_800_000_000, 0)
		c := &Console{Sessions: NewSessions(SessionConfig{Now: func() time.Time { return now }}), Now: func() time.Time { return now }}
		id, err := c.Sessions.create(identity.Principal{Subject: "alex"}, identity.Tokens{Expiry: now.Add(24 * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		var ctx context.Context
		ask := func() bool {
			r := httptest.NewRequest(http.MethodGet, path, nil)
			r.Header.Set(CSRFHeader, "1")
			var ok bool
			_, ctx, ok = c.authenticateCookie(httptest.NewRecorder(), r, id)
			return ok
		}
		now = now.Add(20 * time.Minute)
		if !ask() {
			t.Fatalf("%s: signed out too early", path)
		}
		if itself {
			c.signInOf(ctx).active() // typed
			now = now.Add(15 * time.Minute)
			if !ask() {
				t.Errorf("%s: signed out though they typed", path)
			}
			now = now.Add(16 * time.Minute)
		} else {
			now = now.Add(15 * time.Minute)
		}
		if got := ask(); got == itself {
			t.Errorf("%s: still signed in = %v", path, got)
		}
	}
}

// Input waits for the piece before it only so long, and only so much waits;
// what failed can be sent again.
func TestInputOrder_Limits(t *testing.T) {
	var o inputOrder
	ctx, cancel := context.WithCancel(t.Context())
	results := make(chan error)
	for i := range maxInputWaiting {
		go func() {
			results <- o.do(ctx, int64(i+2), func() error { t.Error("typed out of turn"); return nil })
		}()
	}
	for waiting := 0; waiting < maxInputWaiting; time.Sleep(time.Millisecond) {
		o.mu.Lock()
		waiting = o.waiting
		o.mu.Unlock()
	}
	if err := o.do(ctx, 99, nil); !errors.Is(err, errInputWaiting) {
		t.Errorf("one more = %v", err)
	}
	cancel()
	for range maxInputWaiting {
		if err := <-results; !errors.Is(err, errInputMissing) {
			t.Errorf("waited too long = %v", err)
		}
	}
	broke := errors.New("broke")
	if err := o.do(t.Context(), 1, func() error { return broke }); !errors.Is(err, broke) {
		t.Error(err)
	}
	typed := 0
	for range 2 {
		if err := o.do(t.Context(), 1, func() error { typed++; return nil }); err != nil || typed != 1 {
			t.Errorf("again: typed %d times, %v", typed, err)
		}
	}
}

// stuckShell takes no size until it's let go.
type stuckShell struct {
	free  chan struct{}
	asked chan struct{}
	sizes []terminal.Size
}

func (s *stuckShell) Resize(z terminal.Size) error {
	s.asked <- struct{}{}
	<-s.free
	s.sizes = append(s.sizes, z)
	return nil
}

// While the shell takes nothing, only the first size waits, and then the
// newest one reaches it.
func TestSetSize_OnlyOneWaits(t *testing.T) {
	shell := &stuckShell{free: make(chan struct{}), asked: make(chan struct{}, 9)}
	open := &openTerminal{resize: shell.Resize}
	first := make(chan error)
	go func() { first <- open.setSize(1, terminal.Size{Cols: 1, Rows: 1}) }()
	<-shell.asked
	for seq := int64(2); seq < 5; seq++ {
		if err := open.setSize(seq, terminal.Size{Cols: uint16(seq), Rows: 1}); err != nil {
			t.Error(err)
		}
	}
	close(shell.free)
	if err := <-first; err != nil || len(shell.sizes) != 2 || shell.sizes[1].Cols != 4 {
		t.Errorf("%v, sizes %v", err, shell.sizes)
	}
}
