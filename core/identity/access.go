package identity

import (
	"context"
	"fmt"
	"sync"
)

// AccessState is what Serendip itself says about a person's sign-ins, beside
// what the identity provider says (spec 040 plan decision 4).
type AccessState struct {
	// Blocked refuses everything they send.
	Blocked bool
	// SignInStamp is what tokens must carry since they were last signed out
	// everywhere, "" when they never were: any token counts then.
	SignInStamp string
	// Version is the stored state's: an older one never replaces a newer.
	Version int64
}

var (
	// ErrBlocked is wrapped by the refusal of a blocked person.
	ErrBlocked = fmt.Errorf("%w: the person is blocked", ErrInvalidCredential)
	// ErrSignedOut is wrapped by the refusal of a sign-in from before its
	// person was signed out everywhere.
	ErrSignedOut = fmt.Errorf("%w: the person was signed out everywhere", ErrInvalidCredential)
)

// Access refuses people who are blocked, and sign-ins from before a "sign out
// everywhere", from memory, so it costs a request next to nothing. A nil
// Access refuses nobody. Safe for concurrent use.
type Access struct {
	stamped bool

	mu       sync.RWMutex
	people   map[string]AccessState
	watchers map[*func(string)]struct{}
}

// NewAccess returns an Access that knows of nobody yet: Set everyone who's
// stored before letting anyone in. stamped says that the provider's tokens
// carry the stamp of their sign-in. Without it, signing out everywhere leaves
// tokens alone, and only what watches is told.
func NewAccess(stamped bool) *Access {
	return &Access{stamped: stamped, people: map[string]AccessState{}, watchers: map[*func(string)]struct{}{}}
}

// Set takes over what's stored about a person, unless it's older than what
// is known. It counts from the next request.
func (a *Access) Set(person string, s AccessState) {
	a.mu.Lock()
	was, known := a.people[person]
	if known && was.Version >= s.Version {
		a.mu.Unlock()
		return
	}
	a.people[person] = s
	var tell []func(string)
	if s.Blocked && !was.Blocked || s.SignInStamp != was.SignInStamp {
		for w := range a.watchers {
			tell = append(tell, *w)
		}
	}
	a.mu.Unlock()
	for _, w := range tell {
		w(person)
	}
}

// Watch calls ended with each person whose sign-ins stop counting, once Check
// refuses them, until stop is called. ended must be quick.
func (a *Access) Watch(ended func(person string)) (stop func()) {
	if a == nil {
		return func() {}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.watchers[&ended] = struct{}{}
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.watchers, &ended)
	}
}

// Blocked reports whether the person is blocked.
func (a *Access) Blocked(person string) bool {
	if a == nil {
		return false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.people[person].Blocked
}

// Check refuses p with ErrBlocked or ErrSignedOut. A person acting through
// an assistant is checked as themselves; an agent isn't a person.
func (a *Access) Check(p Principal) error {
	if a == nil || p.Kind != KindPerson {
		return nil
	}
	a.mu.RLock()
	s := a.people[p.Subject]
	a.mu.RUnlock()
	switch {
	case s.Blocked:
		return ErrBlocked
	case a.stamped && s.SignInStamp != "" && p.SignInStamp != s.SignInStamp:
		return ErrSignedOut
	}
	return nil
}

// Guard is next, refusing whom Check refuses.
func (a *Access) Guard(next Authenticator) Authenticator {
	if a == nil || next == nil {
		return next
	}
	return guarded{next, a}
}

type guarded struct {
	next   Authenticator
	access *Access
}

func (g guarded) Authenticate(ctx context.Context, token string) (Principal, error) {
	p, err := g.next.Authenticate(ctx, token)
	if err == nil {
		err = g.access.Check(p)
	}
	if err != nil {
		return Principal{}, err
	}
	return p, nil
}
