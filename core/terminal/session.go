package terminal

import (
	"context"
	"errors"
	"io"
	"log"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/store"
)

// Session is one open terminal.
type Session struct {
	m          *Manager
	id         string
	person     string
	deployment string
	at         Place
	caller     Caller
	out        *output

	conn Conn
	// writeMu keeps what's typed in the order it came.
	writeMu sync.Mutex

	mu        sync.Mutex
	opened    time.Time
	lastTyped time.Time
	reason    Reason // "" while open
	ctx       context.Context
	cancel    context.CancelFunc
	reading   bool

	recheck  chan struct{} // asks for a check now
	attached chan struct{} // closed when a reader came
	ending   chan struct{} // closed when the session ends
	done     chan struct{} // closed when its end is recorded
	gone     chan struct{} // closed when it's forgotten
}

// ID names the session, for its person only.
func (s *Session) ID() string { return s.id }

// Deployment is what it's open in.
func (s *Session) Deployment() string { return s.deployment }

// Place is where it's open.
func (s *Session) Place() Place { return s.at }

func (s *Session) started() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn != nil
}

// start begins passing output on and watching the session.
func (s *Session) start(conn Conn) {
	s.mu.Lock()
	s.conn, s.opened, s.lastTyped = conn, wallNow(), wallNow()
	s.ctx, s.cancel = context.WithCancel(context.Background())
	ended := s.reason != "" // Stop came while it was opening
	s.mu.Unlock()
	if ended {
		conn.Close()
		s.cancel()
	}
	go s.pump()
	go s.watch()
}

// end ends the session, for the first reason given. It returns at once:
// finish does the rest.
func (s *Session) end(r Reason) {
	s.mu.Lock()
	first := s.reason == ""
	if first {
		s.reason = r
		close(s.ending)
	}
	conn, cancel := s.conn, s.cancel
	s.mu.Unlock()
	if first && conn != nil {
		cancel()
		conn.Close()
	}
}

// Reason is why the session ended, "" while it's open.
func (s *Session) Reason() Reason {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reason
}

// Close ends the session for its person.
func (s *Session) Close() { s.end(Closed) }

// Done is closed once the session's processes are ended and its end recorded.
func (s *Session) Done() <-chan struct{} { return s.done }

// Gone is closed once the session can't be found any more: when it's done and
// its reader came to learn why, or didn't in time.
func (s *Session) Gone() <-chan struct{} { return s.gone }

// pump passes the shell's output on until it ends.
func (s *Session) pump() {
	p := make([]byte, 32<<10)
	for {
		n, err := s.conn.Read(p)
		if n > 0 {
			s.out.put(p[:n], s.ending)
		}
		if err != nil {
			s.end(s.whyEnded(err))
			return
		}
	}
}

// whyEnded is the reason behind the end of the shell's output. A shell that
// ended with its instance didn't end by itself.
func (s *Session) whyEnded(err error) Reason {
	if errors.Is(err, ErrNoShell) {
		return NoShell
	}
	ctx, cancel := context.WithTimeout(s.ctx, checkTimeout)
	defer cancel()
	// Not allowed any more goes first: what still waits isn't shown then.
	if r, cerr := s.stillAllowed(ctx); cerr == nil && r != "" {
		return r
	}
	if errors.Is(err, io.EOF) {
		return Exited
	}
	return ConnectionLost
}

// watch ends the session when it's idle, open too long, unread or no longer
// allowed, and finishes it.
func (s *Session) watch() {
	defer s.finish()
	total := time.NewTimer(TotalLimit)
	defer total.Stop()
	idle := time.NewTimer(IdleLimit)
	defer idle.Stop()
	unread := time.NewTimer(attachWithin)
	defer unread.Stop()
	check := time.NewTicker(checkEvery)
	defer check.Stop()
	attached := s.attached
	failed := false
	look := func() {
		ctx, cancel := context.WithTimeout(s.ctx, checkTimeout)
		reason, err := s.stillAllowed(ctx)
		cancel()
		switch {
		case reason != "":
			s.end(reason)
		case err == nil:
			failed = false
		case s.Reason() != "": // it ended meanwhile
		default:
			log.Printf("terminal: session %s couldn't be checked: %v", s.id, err)
			if failed {
				s.end(CheckFailed)
			}
			failed = true
		}
	}
	for {
		select {
		case <-s.ending:
			return
		case <-total.C:
			s.end(TooLong)
		case <-idle.C:
			if left := s.idleLeft(); left > 0 {
				idle.Reset(left)
				continue
			}
			s.end(Idle)
		case <-attached:
			unread.Stop()
			attached = nil
		case <-unread.C:
			s.end(Disconnected)
		case <-check.C:
			// The timers stand still while the machine sleeps; the clock doesn't.
			if r := s.overdue(wallNow()); r != "" {
				s.end(r)
				continue
			}
			look()
		case <-s.recheck:
			look()
		}
	}
}

// wallNow is the time by the clock alone: a time from time.Now is compared by
// a counter that stops while the machine sleeps.
func wallNow() time.Time { return time.Now().Round(0) }

// overdue is the limit the session has passed at now, if any.
func (s *Session) overdue(now time.Time) Reason {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case now.Sub(s.opened) >= TotalLimit:
		return TooLong
	case now.Sub(s.lastTyped) >= IdleLimit:
		return Idle
	}
	return ""
}

// idleLeft is how long until the session is idle.
func (s *Session) idleLeft() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return IdleLimit - wallNow().Sub(s.lastTyped)
}

// stillAllowed checks the session as its opening was checked: a reason when
// it must end, an error when that couldn't be found out.
func (s *Session) stillAllowed(ctx context.Context) (Reason, error) {
	p, t, err := s.m.check(ctx, s.deployment, s.caller)
	var refused *Refused
	switch {
	case errors.As(err, &refused):
		return refused.Reason, nil
	case err != nil:
		return "", err
	case p.ID != s.person:
		return SignedOut, nil
	case !t.has(s.at):
		return InstanceGone, nil
	}
	return "", nil
}

// finish ends what the session started, records its end and forgets it. It
// counts against the limits until its end is recorded. One that ended before
// its reader came (an image without a shell) waits for it, to say why.
func (s *Session) finish() {
	ctx := context.Background()
	var err error
	if s.Reason() != NoShell { // without a shell nothing started, and nothing could look
		err = s.m.endMarked(ctx, s.deployment, s.at, s.id)
	}
	if err != nil {
		log.Printf("terminal: session %s: what it started couldn't be ended for certain: %v", s.id, err)
	}
	if err := s.m.record(ctx, s.id, store.TerminalEnd{Because: string(s.Reason()), ProcessesMayRemain: err != nil}); err != nil {
		// It stays among the open ones in the store: the next start ends it.
		log.Printf("terminal: session %s: its end couldn't be recorded: %v", s.id, err)
	}
	close(s.done)
	switch s.Reason() {
	case Closed, Disconnected, ServerStopped, NotOpened: // nobody will ask
	default:
		if !s.m.mayWait() {
			break
		}
		select {
		case <-s.attached:
		case <-time.After(attachWithin):
		}
	}
	s.m.forget(s)
}

// ErrEnded is a session that ended.
type ErrEnded struct{ Reason Reason }

func (e *ErrEnded) Error() string { return e.Reason.Text() }

// Type sends p to the shell, as typed. Nothing isn't typing.
func (s *Session) Type(p []byte) error { return s.send(p, true) }

// Answer sends p, which the screen answered a program by itself (where the
// cursor is, say). It isn't typing: a program that keeps asking would hold an
// abandoned terminal open.
func (s *Session) Answer(p []byte) error { return s.send(p, false) }

func (s *Session) send(p []byte, typed bool) error {
	if len(p) == 0 {
		return nil
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if typed {
		// What's typed just after the machine slept doesn't bring back a
		// session whose time ran out meanwhile.
		if r := s.overdue(wallNow()); r != "" {
			s.end(r)
			return &ErrEnded{s.Reason()}
		}
		s.mu.Lock()
		s.lastTyped = wallNow()
		s.mu.Unlock()
	}
	return s.toShell(func() error { _, err := s.conn.Write(p); return err })
}

// Resize tells the shell the terminal's new size.
func (s *Session) Resize(size Size) error {
	if !size.Valid() {
		return ErrSize
	}
	return s.toShell(func() error { return s.conn.Resize(size) })
}

func (s *Session) toShell(send func() error) error {
	if r := s.Reason(); r != "" {
		return &ErrEnded{r}
	}
	if send() == nil {
		return nil
	}
	// The connection's own error says nothing more, and pump finds out why.
	select {
	case <-s.ending:
	case <-time.After(checkTimeout):
		s.end(ConnectionLost)
	}
	return &ErrEnded{s.Reason()}
}

// Stream gives the terminal's output to show until the session ends, and
// answers why it did. show is called first with nothing, once the session is
// the reader's. A session has one reader: when that goes away, by ctx or by
// an error from show, the session ends too.
func (s *Session) Stream(ctx context.Context, show func([]byte) error) (Reason, error) {
	s.mu.Lock()
	second := s.reading
	s.reading = true
	s.mu.Unlock()
	if second {
		return "", ErrAttached
	}
	close(s.attached)
	if show(nil) != nil {
		s.end(Disconnected)
		return s.Reason(), nil
	}
	for {
		p := s.out.take(ctx, s.ending)
		r := s.Reason()
		if r != "" {
			if r.showsRest() {
				if p == nil {
					p = s.out.takeNow() // the end and the last output came together
				}
				for ; p != nil; p = s.out.takeNow() {
					if show(p) != nil {
						break
					}
				}
			}
			return r, nil
		}
		if ctx.Err() != nil || (p != nil && show(p) != nil) {
			s.end(Disconnected)
			return s.Reason(), nil
		}
	}
}
