package identity

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// fakeGroups answers a person's groups, or err, and counts the readings.
type fakeGroups struct {
	GroupManager
	mu    sync.Mutex
	in    []DirectoryEntry
	err   error
	reads int
}

func (f *fakeGroups) read(context.Context, string) ([]DirectoryEntry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.in, f.err
}

func (f *fakeGroups) RemoveMember(context.Context, string, string) error {
	f.in = nil
	return errors.New("the answer was lost")
}

func (f *fakeGroups) AddMember(_ context.Context, group, _ string) error {
	f.in = append(f.in, DirectoryEntry{ID: group})
	return nil
}

func TestMemberships_NamesInTheTokenUntilByID(t *testing.T) {
	f := &fakeGroups{in: []DirectoryEntry{{ID: "g-1", Name: "eng"}}}
	p := Principal{Subject: "ann", Groups: []string{"eng"}}
	m := NewMemberships(f.read)
	for name, m := range map[string]*Memberships{"none": nil, "not yet": m} {
		if got, known := m.Of(t.Context(), p); !known || !reflect.DeepEqual(got, []DirectoryEntry{{ID: "eng", Name: "eng"}}) {
			t.Errorf("%s: %v, %v", name, got, known)
		}
	}
	m.ByID()
	if got, known := m.Of(t.Context(), p); !known || !reflect.DeepEqual(got, f.in) {
		t.Errorf("by ID: %v, %v; the token's names must not count", got, known)
	}
	if got, known := m.Of(t.Context(), Principal{Kind: KindAgent, Subject: "ann", Groups: []string{"eng"}}); !known || got != nil {
		t.Errorf("an agent: %v, %v; want no groups", got, known)
	}
}

func TestMemberships_HowLongAReadingCounts(t *testing.T) {
	down := errors.New("no ready pod")
	eng := []DirectoryEntry{{ID: "g-1", Name: "eng"}}
	for _, tt := range []struct {
		name      string
		after     time.Duration
		in        []DirectoryEntry
		err       error
		want      []DirectoryEntry
		known     bool
		readAgain bool
	}{
		{"kept for a while", groupsFresh - 1, nil, nil, eng, true, false},
		{"then read again", groupsFresh, nil, nil, nil, true, true},
		{"down: the last reading counts", 59 * time.Minute, nil, down, eng, true, true},
		{"down for an hour: no group counts, and it's not known", time.Hour, nil, down, nil, false, true},
		{"the person is gone: an answer", groupsFresh, nil, ErrUnknownSubject, nil, true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeGroups{in: eng}
			m := NewMemberships(f.read)
			m.ByID()
			now := time.Now()
			m.now = func() time.Time { return now }
			p := Principal{Subject: "ann"}
			m.Of(t.Context(), p)
			now = now.Add(tt.after)
			f.in, f.err = tt.in, tt.err
			got, known := m.Of(t.Context(), p)
			if !reflect.DeepEqual(got, tt.want) || known != tt.known || (f.reads == 2) != tt.readAgain {
				t.Errorf("got %v, %v after %d readings", got, known, f.reads)
			}
		})
	}
}

func TestMemberships_RetriesAreSpaced(t *testing.T) {
	f := &fakeGroups{err: errors.New("down")}
	m := NewMemberships(f.read)
	m.ByID()
	now := time.Now()
	m.now = func() time.Time { return now }
	p := Principal{Subject: "ann"}
	for range 3 {
		if _, known := m.Of(t.Context(), p); known {
			t.Fatal("known without a reading")
		}
	}
	if f.reads != 1 {
		t.Errorf("read %d times at once, want 1", f.reads)
	}
	now = now.Add(groupsRetry)
	f.err, f.in = nil, []DirectoryEntry{{ID: "g-1"}}
	if got, known := m.Of(t.Context(), p); !known || len(got) != 1 {
		t.Errorf("back up: %v, %v", got, known)
	}
}

func TestMemberships_AChangeCountsAtOnce(t *testing.T) {
	f := &fakeGroups{}
	m := NewMemberships(f.read)
	m.ByID()
	p := Principal{Subject: "ann"}
	m.Of(t.Context(), p)
	g := m.Managing(f)
	if err := g.AddMember(t.Context(), "g-1", "ann"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Of(t.Context(), p); len(got) != 1 {
		t.Errorf("after adding: %v", got)
	}
	if err := g.RemoveMember(t.Context(), "g-1", "ann"); err == nil {
		t.Fatal("the error was swallowed")
	}
	f.err = errors.New("down")
	if got, known := m.Of(t.Context(), p); len(got) != 0 || known {
		t.Errorf("after a removal, with the directory down: %v, %v; the reading before it must not count", got, known)
	}
}

// A reading that began before a change, and ends after it, isn't kept.
func TestMemberships_AReadingUnderWayIsForgotten(t *testing.T) {
	began, end := make(chan struct{}), make(chan struct{})
	var once sync.Once
	m := NewMemberships(func(context.Context, string) ([]DirectoryEntry, error) {
		first := false
		once.Do(func() { first = true })
		if first {
			close(began)
			<-end
			return []DirectoryEntry{{ID: "g-1"}}, nil
		}
		return nil, nil
	})
	m.ByID()
	p := Principal{Subject: "ann"}
	done := make(chan struct{})
	go func() { defer close(done); m.Of(context.Background(), p) }()
	<-began
	m.Forget("ann")
	if got, known := m.Of(t.Context(), p); !known || len(got) != 0 {
		t.Errorf("during the old reading: %v, %v", got, known)
	}
	close(end)
	<-done
	if got, _ := m.Of(t.Context(), p); len(got) != 0 {
		t.Errorf("the old reading was kept: %v", got)
	}
}

func (f *fakeGroups) RemoveGroup(context.Context, string) error {
	f.in = nil
	return nil
}

func TestMemberships_ARemovedGroupCountsForNobody(t *testing.T) {
	f := &fakeGroups{in: []DirectoryEntry{{ID: "g-1"}}}
	m := NewMemberships(f.read)
	m.ByID()
	for _, p := range []string{"ann", "bob"} {
		if got, _ := m.Of(t.Context(), Principal{Subject: p}); len(got) != 1 {
			t.Fatalf("%s: %v", p, got)
		}
	}
	if err := m.Managing(f).RemoveGroup(t.Context(), "g-1"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"ann", "bob"} {
		if got, known := m.Of(t.Context(), Principal{Subject: p}); len(got) != 0 || !known {
			t.Errorf("%s after: %v, %v", p, got, known)
		}
	}
}
