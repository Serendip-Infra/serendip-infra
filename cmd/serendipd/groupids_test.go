package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeGroupDirectory is a directory of groups, listed perPage at a time.
type fakeGroupDirectory struct {
	identity.Directory
	identity.GroupManager
	groups  []identity.Group
	in      map[string][]identity.DirectoryEntry
	perPage int
	total   int // when it isn't len(groups)
	err     error
}

func (f *fakeGroupDirectory) ListGroups(_ context.Context, _ string, p identity.Page) (identity.Listed[identity.Group], error) {
	from := min(p.Offset, len(f.groups))
	to := min(from+min(p.Limit, f.perPage), len(f.groups))
	return identity.Listed[identity.Group]{Items: f.groups[from:to], Total: max(f.total, len(f.groups))}, f.err
}

func (f *fakeGroupDirectory) GroupsOf(_ context.Context, person string) ([]identity.DirectoryEntry, error) {
	return f.in[person], f.err
}

func TestAllGroups(t *testing.T) {
	three := []identity.Group{{ID: "1"}, {ID: "2"}, {ID: "3"}}
	for _, tt := range []struct {
		name string
		dir  fakeGroupDirectory
		ok   bool
	}{
		{"over pages", fakeGroupDirectory{groups: three, perPage: 2}, true},
		{"fewer than it says", fakeGroupDirectory{groups: three, perPage: 2, total: 4}, false},
		{"one twice", fakeGroupDirectory{groups: []identity.Group{{ID: "1"}, {ID: "1"}}, perPage: 1}, false},
		{"none", fakeGroupDirectory{perPage: 2}, false},
		{"down", fakeGroupDirectory{groups: three, perPage: 2, err: errors.New("down")}, false},
	} {
		got, err := allGroups(t.Context(), &tt.dir)
		if (err == nil) != tt.ok || tt.ok && !reflect.DeepEqual(got, three) {
			t.Errorf("%s: %v, %v", tt.name, got, err)
		}
	}
}

func TestFindGroup(t *testing.T) {
	find := findGroup([]identity.Group{{ID: "g-1", Name: "eng"}, {ID: "g-2", Name: "R & D"}, {ID: "g-3", Name: "twice"}, {ID: "g-4", Name: "twice"},
		{ID: "g-5", Name: "g-1"}, {ID: "g-6", Name: "A &amp; B"}, {ID: "g-7", Name: "A & B"}})
	for in, want := range map[string]string{
		"eng": "g-1", "ENG": "", "none": "",
		"R &amp; D": "g-2", "R & D": "g-2", // as in a token, and as typed
		"twice": "",    // which of the two isn't known
		"g-1":   "g-1", // an ID goes before a group of that name
		// What tokens called "A &amp; B" is the group named "A & B".
		"A &amp; B": "g-7", "A &amp;amp; B": "g-6",
	} {
		if got, _, ok := find(in); got != want || ok != (want != "") {
			t.Errorf("find(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}

// TestGroupIDs_SamePermissions moves a store to groups by ID and compares what
// everyone may do at every scope, before and after (spec 040 T006). With
// SERENDIP_GROUP_IDS_STORE it does so on that store: a COPY of a real one,
// which it changes. The directory there is made up from the names the store
// has seen in tokens.
func TestGroupIDs_SamePermissions(t *testing.T) {
	ctx := t.Context()
	var db *sql.DB
	if path := os.Getenv("SERENDIP_GROUP_IDS_STORE"); path != "" {
		var err error
		if db, err = sqlite.Open(ctx, path); err != nil {
			t.Fatal(err)
		}
	} else {
		var err error
		if db, err = sqlite.Open(ctx, filepath.Join(t.TempDir(), "s.db")); err != nil {
			t.Fatal(err)
		}
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	bus := event.NewInProcessBus()
	assignments := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment).SetBus(bus)
	give := func(group, role string, at resource.Scope) {
		t.Helper()
		if _, err := assignments.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: "test"},
			Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalGroup, ID: group}, RoleDefinitionID: role, Scope: at}}); err != nil {
			t.Fatal(err)
		}
	}
	// Groups of every kind, whatever the store has itself.
	give("test-eng", policy.ContributorRoleID, resource.RootScope)
	give("test-R &amp; D", policy.ReaderRoleID, resource.RootScope)
	give("test-gone", policy.OwnerRoleID, resource.RootScope)

	seen := sqlite.NewPrincipalRegistry(db)
	for id, groups := range map[string][]string{"test-ann": {"test-eng"}, "test-bob": {"test-R &amp; D"}, "test-carol": nil, "test-dan": {"test-eng", "test-R &amp; D"}} {
		if err := seen.Seen(ctx, sqlite.KnownPrincipal{Type: resource.PrincipalPerson, ID: id, DisplayName: id, Groups: groups}); err != nil {
			t.Fatal(err)
		}
	}
	people, err := seen.List(ctx, resource.PrincipalPerson)
	if err != nil {
		t.Fatal(err)
	}
	dir := &fakeGroupDirectory{perPage: 100, in: map[string][]identity.DirectoryEntry{}}
	callers := make([]identity.Principal, 0, len(people))
	for _, p := range people {
		callers = append(callers, identity.Principal{Subject: p.ID, Name: p.DisplayName, Groups: p.Groups})
		for _, name := range p.Groups {
			id := "id-of-" + name
			plain := map[string]string{"test-R &amp; D": "test-R & D"}[name]
			if plain == "" {
				plain = name
			}
			if !slices.ContainsFunc(dir.groups, func(g identity.Group) bool { return g.ID == id }) {
				dir.groups = append(dir.groups, identity.Group{ID: id, Name: plain})
			}
			dir.in[p.ID] = append(dir.in[p.ID], identity.DirectoryEntry{ID: id, Name: plain})
		}
	}

	scopes := []resource.Scope{resource.RootScope}
	all, err := assignments.List(ctx, store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range all {
		if !slices.Contains(scopes, a.Spec.Scope) {
			scopes = append(scopes, a.Spec.Scope)
		}
	}
	engine, stop := api.NewPolicyEngine(db, bus)
	defer stop()
	members := identity.NewMemberships(dir.GroupsOf)
	allowed := func() map[string]string {
		t.Helper()
		out := map[string]string{}
		for _, p := range callers {
			groups, _ := members.Of(ctx, p)
			who := policy.Principal{Type: resource.PrincipalPerson, ID: p.Subject}
			for _, g := range groups {
				who.Groups = append(who.Groups, g.ID)
			}
			for _, at := range scopes {
				perms, err := engine.EffectivePermissions(ctx, who, at)
				if err != nil {
					t.Fatal(err)
				}
				out[p.Subject+" at "+at.String()] = fmt.Sprintf("%+v", perms)
			}
		}
		return out
	}

	before := allowed()
	if before["test-ann at /"] == before["test-carol at /"] {
		t.Fatal("the group's role doesn't count before the move: nothing is compared")
	}
	g := &groupIDs{db: db, bus: bus, members: members, directory: func() (identity.Directory, error) { return dir, nil }}
	dir.err = errors.New("no ready pod")
	g.ensure(ctx)
	if members.IsByID() || !reflect.DeepEqual(allowed(), before) {
		t.Error("with the directory down, names in tokens must go on counting")
	}
	dir.err = nil
	g.ensure(ctx)
	if !members.IsByID() {
		t.Fatal("not by ID after the move")
	}
	after := allowed()
	if !reflect.DeepEqual(after, before) {
		for k := range before {
			if before[k] != after[k] {
				t.Errorf("%s:\n before %s\n after  %s", k, before[k], after[k])
			}
		}
	}
	t.Logf("%d people and %d scopes compared: the same", len(callers), len(scopes))

	// The deleted group's name, used again by a new group, gives nothing.
	dir.groups = append(dir.groups, identity.Group{ID: "id-new", Name: "test-gone"})
	dir.in["test-carol"] = []identity.DirectoryEntry{{ID: "id-new", Name: "test-gone"}}
	members.Forget("test-carol")
	again := identity.NewMemberships(dir.GroupsOf) // as after a restart
	(&groupIDs{db: db, bus: bus, members: again, directory: g.directory}).ensure(ctx)
	if !again.IsByID() || !reflect.DeepEqual(allowed(), before) {
		t.Error("a new group with a deleted one's name brought access")
	}
}
