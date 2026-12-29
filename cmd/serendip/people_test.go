package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// fakeDirectory is an identity provider's people and groups, in memory. What
// it doesn't have, no command here calls.
type fakeDirectory struct {
	identity.PeopleManager
	identity.GroupManager
	people  map[string]identity.Person
	groups  map[string]identity.Group
	members map[string][]string
	noLinks bool
	// passwords are the ones people chose for themselves, after their token.
	passwords []string
}

func pageOfAll[T any](all map[string]T, p identity.Page, name func(T) string) identity.Listed[T] {
	var out []T
	for _, x := range all {
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b T) int { return cmp.Compare(name(a), name(b)) })
	from := min(p.Offset, len(out))
	return identity.Listed[T]{Items: out[from:min(from+p.Limit, len(out))], Total: len(out)}
}

func (d *fakeDirectory) ListPeople(_ context.Context, _ string, p identity.Page) (identity.Listed[identity.Person], error) {
	return pageOfAll(d.people, p, func(x identity.Person) string { return x.Username }), nil
}

func (d *fakeDirectory) GetPerson(_ context.Context, id string) (identity.Person, error) {
	if p, ok := d.people[id]; ok {
		return p, nil
	}
	return identity.Person{}, identity.ErrUnknownSubject
}

func (d *fakeDirectory) AddPerson(_ context.Context, n identity.NewPerson) (identity.Person, error) {
	p := identity.Person{ID: "sub-" + n.Username, Username: n.Username, Name: n.Name, Email: n.Email}
	if _, ok := d.people[p.ID]; ok {
		return identity.Person{}, identity.ErrTaken
	}
	d.people[p.ID] = p
	return p, nil
}

func (d *fakeDirectory) PasswordLink(_ context.Context, id string) (identity.PasswordLink, error) {
	if d.noLinks {
		return identity.PasswordLink{}, reconcile.ErrProviderNotReady
	}
	return identity.PasswordLink{URL: "https://idp.test/link?for=" + id, Expires: time.Now().Add(24 * time.Hour)}, nil
}

func (d *fakeDirectory) ListGroups(_ context.Context, _ string, p identity.Page) (identity.Listed[identity.Group], error) {
	return pageOfAll(d.groups, p, func(x identity.Group) string { return x.Name }), nil
}

func (d *fakeDirectory) GetGroup(_ context.Context, id string) (identity.Group, error) {
	if g, ok := d.groups[id]; ok {
		return g, nil
	}
	return identity.Group{}, identity.ErrUnknownGroup
}

func (d *fakeDirectory) GroupsOfPerson(_ context.Context, person string) (out []identity.Group, _ error) {
	for id, in := range d.members {
		if slices.Contains(in, person) {
			out = append(out, d.groups[id])
		}
	}
	return out, nil
}

func (d *fakeDirectory) GroupReach(_ context.Context, id string) ([]string, error) {
	return []string{id}, nil
}

func (d *fakeDirectory) GroupMembers(_ context.Context, id string, _ identity.Page) (identity.Listed[identity.DirectoryEntry], error) {
	var out identity.Listed[identity.DirectoryEntry]
	for _, m := range d.members[id] {
		out.Items = append(out.Items, identity.DirectoryEntry{ID: m, Name: d.people[m].Username})
	}
	out.Total = len(out.Items)
	return out, nil
}

func (d *fakeDirectory) AddGroup(_ context.Context, name, description string) (identity.Group, error) {
	g := identity.Group{ID: "g-" + name, Name: name, Description: description}
	d.groups[g.ID] = g
	return g, nil
}

func (d *fakeDirectory) DescribeGroup(_ context.Context, id, description string) (identity.Group, error) {
	g := d.groups[id]
	g.Description = description
	d.groups[id] = g
	return g, nil
}

func (d *fakeDirectory) AddMember(_ context.Context, group, person string) error {
	d.members[group] = append(d.members[group], person)
	return nil
}

func (d *fakeDirectory) RemoveMember(_ context.Context, group, person string) error {
	d.members[group] = slices.DeleteFunc(d.members[group], func(m string) bool { return m == person })
	return nil
}

// SetOwnPassword takes the caller's own token.
func (d *fakeDirectory) SetOwnPassword(_ context.Context, token string, password []byte) error {
	d.passwords = append(d.passwords, token+" "+string(password))
	return nil
}

func newPeopleCLI(t *testing.T) (*world, *fakeDirectory) {
	t.Helper()
	d := &fakeDirectory{people: map[string]identity.Person{"sub-owner": {ID: "sub-owner", Username: "owner", Email: "owner@example.com"}},
		groups:  map[string]identity.Group{"g-idp": {ID: "g-idp", Name: "Administrators", ProviderManaged: true}},
		members: map[string][]string{}}
	mem := identity.NewMemberships(func(context.Context, string) ([]identity.DirectoryEntry, error) { return nil, nil })
	mem.ByID()
	w := newWorldConfirming(t, nil, fakeProofs{}, api.WithPersonAccess(identity.NewAccess(true)), api.WithMemberships(mem),
		api.WithDirectoryManagers(func() (identity.PeopleManager, identity.GroupManager, error) { return d, d, nil }))
	return w, d
}

var asOwner = map[string]string{"SERENDIP_TOKEN": "at-1"}

// TestPeopleCommands runs every command of spec 040 against the API.
func TestPeopleCommands(t *testing.T) {
	w, d := newPeopleCLI(t)
	for _, tt := range []struct {
		args     string
		code     int
		out, err string // held by each
	}{
		{"groups create --name devs --description Developers", exitOK, `"id": "g-devs"`, ""},
		{"groups update g-devs --description=", exitOK, `"name": "devs"`, ""},
		{"groups update g-devs", exitUsage, "", "description is required"},
		{"groups update g-idp --description x", exitConflict, "", "controls the identity provider"},
		{"people add --username ann --email ann@example.com --group g-devs --role " + policy.ReaderRoleID, exitOK, "https://idp.test/link?for=sub-ann\n", "Added ann (sub-ann)"},
		{"people add --username ann --email ann@example.com", exitConflict, "", "in use already"},
		{"people add --username bob --email bob@example.com --role x@Project", exitUsage, "", "Kind/id"},
		{"people list", exitOK, "ann@example.com", ""},
		{"people list --limit 1", exitOK, "sub-ann", "1 of 2 shown"},
		{"people list --limit 1 --offset 1", exitOK, "sub-owner", ""},
		{"people get sub-ann", exitOK, `"id": "g-devs"`, ""},
		{"people get sub-nobody", exitNotFound, "", "no such person"},
		{"people password-link sub-ann", exitOK, "https://idp.test/link?for=sub-ann\n", "shown only now"},
		{"people block sub-ann", exitOK, `"blocked": true`, ""},
		{"people list", exitOK, "blocked", ""},
		{"people unblock sub-ann", exitOK, `"blocked": false`, ""},
		{"people sign-out sub-ann", exitOK, `"signIns"`, ""},
		{"people block sub-owner", exitDenied, "", ""},
		{"groups list", exitOK, "the identity provider's own", ""},
		{"groups get g-devs", exitOK, `"username": "ann"`, ""},
		{"groups members remove g-devs sub-ann", exitOK, "Done.", "Recorded as approval"},
		{"groups members add g-idp sub-ann", exitConflict, "", ""},
		{"groups delete g-devs", exitOK, "Done.", "Recorded as approval"},
		{"people remove sub-ann", exitOK, "Done.", "Recorded as approval"},
		{"people list", exitOK, "being removed", ""},
		{"signin settings set --privacy-url https://example.com/p", exitOK, "https://example.com/p", ""},
		{"signin settings set --terms-url https://example.com/t", exitOK, "https://example.com/p", ""},
		{"signin settings set --terms-url javascript:alert(1)", exitError, "", "https://"},
		{"signin settings get", exitOK, "https://example.com/t", ""},
		{"account get", exitOK, `"managed": true`, ""},
		{"account sign-out", exitOK, "", "serendip login"},
		{"account get", exitUnauthorized, "", ""},
	} {
		r := w.cli(asOwner, "", strings.Fields(tt.args)...)
		if r.code != tt.code || !strings.Contains(r.stdout, tt.out) || !strings.Contains(r.stderr, tt.err) {
			t.Errorf("%s: exit %d, want %d\nout: %s\nerr: %s", tt.args, r.code, tt.code, r.stdout, r.stderr)
		}
	}
	if len(d.members["g-devs"]) != 0 {
		t.Errorf("g-devs still has %v", d.members["g-devs"])
	}
}

// A person added without everything asked for: the CLI says what's missing, and
// its exit code does too. The link alone goes to standard output.
func TestPeopleAddProblems(t *testing.T) {
	w, d := newPeopleCLI(t)
	r := w.cli(asOwner, "", "people", "add", "--username", "ann", "--email", "ann@example.com")
	if r.stdout != "https://idp.test/link?for=sub-ann\n" {
		t.Errorf("standard output = %q, want the link alone", r.stdout)
	}
	d.noLinks = true
	r = w.cli(asOwner, "", "people", "add", "--username", "bob", "--email", "bob@example.com")
	if r.code != exitError || r.stdout != "" || !strings.Contains(r.stderr, "but not the password link") || !strings.Contains(r.stderr, "people password-link sub-bob") {
		t.Errorf("exit %d\nout: %s\nerr: %s", r.code, r.stdout, r.stderr)
	}
}

// Names are other people's text: none reaches the screen as a control sequence.
func TestPeopleListIsCleaned(t *testing.T) {
	w, d := newPeopleCLI(t)
	d.people["sub-x"] = identity.Person{ID: "sub-x", Username: "x", Name: "a\x1b[2Jb\tc\nd"}
	if r := w.cli(asOwner, "", "people", "list"); !strings.Contains(r.stdout, "a[2Jbcd") {
		t.Errorf("out: %q", r.stdout)
	}
}

// An assistant reads people and groups, and has no tool that changes them.
func TestMCPReadsPeople(t *testing.T) {
	w, d := newPeopleCLI(t)
	for i := range 60 {
		id := fmt.Sprintf("sub-%02d", i)
		d.people[id] = identity.Person{ID: id, Username: id}
	}
	w.signIn(t)
	r, got := w.session(t, nil, nil,
		call(1, "people_list", `{}`),
		call(2, "people_get", `{"id":"sub-owner"}`),
		call(3, "groups_list", `{"limit":10}`),
		call(4, "groups_get", `{"id":"g-idp"}`),
		call(5, "people_list", `{"limit":51}`),
		call(6, "people_block", `{"id":"sub-01"}`),
	)
	if r.code != exitOK {
		t.Fatalf("serendip mcp: %d %s", r.code, r.stderr)
	}
	for id, want := range map[int]string{1: `"total":61`, 2: `"username":"owner"`, 3: `"Administrators"`, 4: `"members"`} {
		if text, isErr := toolText(t, got[id]); isErr || !strings.Contains(strings.ReplaceAll(text, `": `, `":`), want) {
			t.Errorf("call %d: %v %s", id, isErr, text)
		}
	}
	if text, _ := toolText(t, got[1]); strings.Count(text, `"username"`) != 50 {
		t.Errorf("an assistant got %d people, want 50", strings.Count(text, `"username"`))
	}
	if _, isErr := toolText(t, got[5]); !isErr {
		t.Error("an assistant may ask for more than 50 people at once")
	}
	if got[6]["error"] == nil {
		t.Errorf("an assistant has a tool that blocks people: %v", got[6])
	}
}
