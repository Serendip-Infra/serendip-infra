package identity

import (
	"context"
	"errors"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// groupsFresh is how long a reading of a person's groups is used without
	// asking again. A change made in the provider itself counts within 5
	// minutes: the directory may keep what it knows of groups inside groups
	// for the last of them.
	groupsFresh = 4 * time.Minute
	// groupsUsable is how long the last reading counts while the provider
	// can't answer.
	groupsUsable = time.Hour
	// groupsRetry spaces the attempts while it can't.
	groupsRetry = 30 * time.Second
	// groupsTimeout bounds one reading.
	groupsTimeout = 10 * time.Second
	// groupsKept is how many people are remembered before old ones go.
	groupsKept = 1000
)

// Memberships says which groups a person is in, by ID, as the directory has
// them rather than as their token names them (spec 040 plan decision 5): a
// deleted group's name, used again, brings nothing. Safe for concurrent use.
//
// Until ByID is called, and on a nil Memberships, a person's groups are the
// names in their token, each its own ID: an identity provider without a
// directory keeps it that way, and so does an install whose role assignments
// still name groups.
type Memberships struct {
	read func(ctx context.Context, person string) ([]DirectoryEntry, error)
	now  func() time.Time
	byID atomic.Bool

	mu     sync.Mutex
	people map[string]*membership
}

// membership is what's known of one person. Forget drops the whole of it, so a
// reading under way when a membership changed is never used afterwards.
type membership struct {
	reading chan struct{} // holds one token while someone reads

	mu     sync.Mutex
	groups []DirectoryEntry
	readAt time.Time // when the last good reading began; zero for none
	failed time.Time // when the last attempt failed; zero after a good one
}

// NewMemberships reads through read, a Directory's GroupsOf.
func NewMemberships(read func(ctx context.Context, person string) ([]DirectoryEntry, error)) *Memberships {
	return &Memberships{read: read, now: time.Now, people: map[string]*membership{}}
}

// ByID starts reading groups from the directory. There's no way back.
func (m *Memberships) ByID() { m.byID.Store(true) }

// IsByID reports whether groups come from the directory.
func (m *Memberships) IsByID() bool { return m != nil && m.byID.Load() }

// Of answers the groups p is in. known is false when the directory can't say
// and its last answer is too old to count: no group applies then, and nothing
// may be concluded from p not being in one.
func (m *Memberships) Of(ctx context.Context, p Principal) (groups []DirectoryEntry, known bool) {
	if p.Kind != KindPerson {
		return nil, true
	}
	if !m.IsByID() {
		for _, name := range p.Groups {
			groups = append(groups, DirectoryEntry{ID: name, Name: name})
		}
		return groups, true
	}
	e := m.entry(p.Subject)
	if groups, ok := e.within(m.now(), groupsFresh); ok {
		return groups, true
	}
	select {
	case e.reading <- struct{}{}:
	default:
		// Someone is reading already: only who has nothing to go by waits.
		if groups, ok := e.within(m.now(), groupsUsable); ok {
			return groups, true
		}
		select {
		case e.reading <- struct{}{}:
		case <-ctx.Done():
			return nil, false
		}
	}
	defer func() { <-e.reading }()
	if groups, ok := e.within(m.now(), groupsFresh); ok {
		return groups, true // read while this waited
	}
	if e.mayTry(m.now()) {
		m.readInto(ctx, e, p.Subject)
	}
	return e.within(m.now(), groupsUsable)
}

// Forget has the person's groups read anew at their next request. Whoever
// changes a membership calls it after the write, however that ended.
func (m *Memberships) Forget(person string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.people, person)
	m.mu.Unlock()
}

// ForgetAll has everyone's groups read anew, once a group is gone.
func (m *Memberships) ForgetAll() {
	m.mu.Lock()
	clear(m.people)
	m.mu.Unlock()
}

func (m *Memberships) entry(person string) *membership {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e, ok := m.people[person]; ok {
		return e
	}
	if len(m.people) >= groupsKept {
		for id, e := range m.people {
			if _, ok := e.within(m.now(), groupsUsable); !ok {
				delete(m.people, id)
			}
		}
	}
	e := &membership{reading: make(chan struct{}, 1)}
	m.people[person] = e
	return e
}

func (m *Memberships) readInto(ctx context.Context, e *membership, person string) {
	// Others wait for this reading, so it doesn't end with one request.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), groupsTimeout)
	defer cancel()
	began := m.now()
	groups, err := m.read(ctx, person)
	if errors.Is(err, ErrUnknownSubject) {
		groups, err = nil, nil // an answer: someone who's gone is in no group
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		e.failed = m.now()
		log.Printf("identity: the groups of person %s can't be read; the last reading counts for up to %s: %v", person, groupsUsable, err)
		return
	}
	e.groups, e.readAt, e.failed = groups, began, time.Time{}
}

// within answers the last reading if it's younger than age.
func (e *membership) within(now time.Time, age time.Duration) ([]DirectoryEntry, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.readAt.IsZero() || now.Sub(e.readAt) >= age {
		return nil, false
	}
	return e.groups, true
}

func (e *membership) mayTry(now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.failed.IsZero() || now.Sub(e.failed) >= groupsRetry
}

// Managing is g with every membership it changes forgotten by m, so the change
// counts from the person's next request.
func (m *Memberships) Managing(g GroupManager) GroupManager {
	return forgetting{GroupManager: g, m: m}
}

type forgetting struct {
	GroupManager
	m *Memberships
}

// Forgotten after a failure too: the write may have been made.

func (f forgetting) AddMember(ctx context.Context, group, person string) error {
	defer f.m.Forget(person)
	return f.GroupManager.AddMember(ctx, group, person)
}

func (f forgetting) RemoveMember(ctx context.Context, group, person string) error {
	defer f.m.Forget(person)
	return f.GroupManager.RemoveMember(ctx, group, person)
}

func (f forgetting) RemoveGroup(ctx context.Context, id string) error {
	defer f.m.ForgetAll()
	return f.GroupManager.RemoveGroup(ctx, id)
}
