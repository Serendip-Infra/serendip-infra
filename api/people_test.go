package api_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/event"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakePeopleDirectory is an identity provider's people and groups, in memory.
type fakePeopleDirectory struct {
	mu      sync.Mutex
	people  map[string]identity.Person
	groups  map[string]identity.Group
	members map[string][]string // group to people
	around  map[string][]string // group to the groups it's in
	links   []string            // everyone a link was made for, in order
	tokens  []string            // what SetOwnPassword was given
	calls   []string            // every write
	err     error               // every call's answer, when set
	failOn  string              // or only this write's
	oddly   bool                // AddPerson reads back something else
	onWrite func(what string)
}

const linkSecret = "l1nk-s3cret"

func newFakePeopleDirectory() *fakePeopleDirectory {
	d := &fakePeopleDirectory{people: map[string]identity.Person{}, groups: map[string]identity.Group{}, members: map[string][]string{}, around: map[string][]string{}}
	for _, id := range []string{"sub-owner", "sub-users", "sub-groups", "sub-ann", "sub-bob", "sub-1"} {
		name := strings.TrimPrefix(id, "sub-")
		d.people[id] = identity.Person{ID: id, Username: name, Name: strings.ToUpper(name), Email: name + "@example.com"}
	}
	for _, id := range []string{"g-devs", "g-plain", "g-owners", "g-outer"} {
		d.groups[id] = identity.Group{ID: id, Name: strings.TrimPrefix(id, "g-")}
	}
	d.groups["g-idp"] = identity.Group{ID: "g-idp", Name: "Administrators", ProviderManaged: true}
	return d
}

func (d *fakePeopleDirectory) write(what string) error {
	if d.onWrite != nil {
		d.onWrite(what)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return d.err
	}
	if d.failOn == what {
		return reconcile.ErrProviderNotReady
	}
	d.calls = append(d.calls, what)
	return nil
}

func (d *fakePeopleDirectory) wrote(what string) (n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, c := range d.calls {
		if c == what {
			n++
		}
	}
	return n
}

func page[T any](all []T, p identity.Page) identity.Listed[T] {
	from := min(p.Offset, len(all))
	return identity.Listed[T]{Items: all[from:min(from+min(cmp.Or(p.Limit, 2), 2), len(all))], Total: len(all)}
}

func (d *fakePeopleDirectory) ListPeople(_ context.Context, q string, p identity.Page) (identity.Listed[identity.Person], error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var all []identity.Person
	for _, x := range d.people {
		if strings.Contains(x.Username, q) {
			all = append(all, x)
		}
	}
	slices.SortFunc(all, func(a, b identity.Person) int { return strings.Compare(a.ID, b.ID) })
	return page(all, p), d.err
}

func (d *fakePeopleDirectory) GetPerson(_ context.Context, id string) (identity.Person, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return identity.Person{}, d.err
	}
	p, ok := d.people[id]
	if !ok {
		return p, identity.ErrUnknownSubject
	}
	return p, nil
}

func (d *fakePeopleDirectory) AddPerson(_ context.Context, n identity.NewPerson) (identity.Person, error) {
	if err := d.write("AddPerson"); err != nil {
		return identity.Person{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range d.people {
		if p.Username == n.Username {
			return identity.Person{}, identity.ErrTaken
		}
	}
	p := identity.Person{ID: "sub-new-" + n.Username, Username: n.Username, Name: n.Name, Email: n.Email}
	d.people[p.ID] = p
	if d.oddly {
		return p, fmt.Errorf("%w: the person added isn't as asked", reconcile.ErrProviderNotReady)
	}
	return p, nil
}

func (d *fakePeopleDirectory) PasswordLink(_ context.Context, id string) (identity.PasswordLink, error) {
	if err := d.write("PasswordLink"); err != nil {
		return identity.PasswordLink{}, err
	}
	d.links = append(d.links, id)
	return identity.PasswordLink{URL: "https://idp.test/link?t=" + linkSecret, Expires: time.Now().Add(24 * time.Hour)}, nil
}

func (d *fakePeopleDirectory) EndSignIns(context.Context, string) error { return nil }
func (d *fakePeopleDirectory) StampSignIns(context.Context, string, string) (bool, error) {
	return true, nil
}

func (d *fakePeopleDirectory) RemovePerson(_ context.Context, id string) error {
	if err := d.write("RemovePerson"); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.people, id)
	return nil
}

func (d *fakePeopleDirectory) SetOwnPassword(_ context.Context, token string, _ []byte) error {
	d.tokens = append(d.tokens, token)
	return d.write("SetOwnPassword")
}

func (d *fakePeopleDirectory) ListGroups(_ context.Context, q string, p identity.Page) (identity.Listed[identity.Group], error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var all []identity.Group
	for _, x := range d.groups {
		if strings.Contains(x.Name, q) {
			all = append(all, x)
		}
	}
	slices.SortFunc(all, func(a, b identity.Group) int { return strings.Compare(a.ID, b.ID) })
	return page(all, p), d.err
}

func (d *fakePeopleDirectory) GetGroup(_ context.Context, id string) (identity.Group, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return identity.Group{}, d.err
	}
	g, ok := d.groups[id]
	if !ok {
		return g, identity.ErrUnknownGroup
	}
	return g, nil
}

func (d *fakePeopleDirectory) GroupsOfPerson(_ context.Context, person string) (out []identity.Group, _ error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, in := range d.members {
		if slices.Contains(in, person) {
			out = append(out, d.groups[id])
		}
	}
	return out, d.err
}

func (d *fakePeopleDirectory) GroupReach(_ context.Context, id string) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string{id}, d.around[id]...), d.err
}

func (d *fakePeopleDirectory) GroupMembers(_ context.Context, id string, p identity.Page) (identity.Listed[identity.DirectoryEntry], error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var all []identity.DirectoryEntry
	for _, m := range d.members[id] {
		all = append(all, identity.DirectoryEntry{ID: m, Name: d.people[m].Username})
	}
	return page(all, p), d.err
}

func (d *fakePeopleDirectory) AddGroup(_ context.Context, name, description string) (identity.Group, error) {
	if err := d.write("AddGroup"); err != nil {
		return identity.Group{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	g := identity.Group{ID: "g-new-" + name, Name: name, Description: description}
	d.groups[g.ID] = g
	return g, nil
}

func (d *fakePeopleDirectory) DescribeGroup(_ context.Context, id, description string) (identity.Group, error) {
	if err := d.write("DescribeGroup"); err != nil {
		return identity.Group{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	g := d.groups[id]
	g.Description = description
	d.groups[id] = g
	return g, nil
}

func (d *fakePeopleDirectory) RemoveGroup(_ context.Context, id string) error {
	if err := d.write("RemoveGroup"); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.groups, id)
	delete(d.members, id)
	return nil
}

func (d *fakePeopleDirectory) AddMember(_ context.Context, group, person string) error {
	if err := d.write("AddMember"); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !slices.Contains(d.members[group], person) {
		d.members[group] = append(d.members[group], person)
	}
	return nil
}

func (d *fakePeopleDirectory) RemoveMember(_ context.Context, group, person string) error {
	if err := d.write("RemoveMember"); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.members[group] = slices.DeleteFunc(d.members[group], func(m string) bool { return m == person })
	return nil
}

func (d *fakePeopleDirectory) groupsOf(ctx context.Context, person string) ([]identity.DirectoryEntry, error) {
	groups, err := d.GroupsOfPerson(ctx, person)
	var out []identity.DirectoryEntry
	for _, g := range groups {
		out = append(out, identity.DirectoryEntry{ID: g.ID, Name: g.Name})
		for _, a := range d.around[g.ID] {
			out = append(out, identity.DirectoryEntry{ID: a, Name: a})
		}
	}
	return out, err
}

type peopleWorld struct {
	*authzWorld
	dir    *fakePeopleDirectory
	access *identity.Access
	unsup  bool
	mem    *identity.Memberships
}

// newPeopleWorld has an Owner, a User Administrator and a Groups Administrator
// at "/"; g-devs is Contributor of projA, and g-owners Owner at "/".
func newPeopleWorld(t *testing.T) *peopleWorld {
	t.Helper()
	extra := map[string]identity.Principal{
		"tok-users": {Subject: "sub-users", Name: "users"}, "tok-groups": {Subject: "sub-groups", Name: "groups"},
		"tok-ann": {Subject: "sub-ann", Name: "ann"}, "tok-bob": {Subject: "sub-bob", Name: "bob"},
		"tok-ai": {Subject: "sub-owner", Name: "owner", Via: "serendip-mcp"},
	}
	for tok, p := range extra {
		people[tok] = p
	}
	t.Cleanup(func() {
		for tok := range extra {
			delete(people, tok)
		}
	})
	w := &peopleWorld{dir: newFakePeopleDirectory(), access: identity.NewAccess(true)}
	w.mem = identity.NewMemberships(w.dir.groupsOf)
	w.mem.ByID()
	w.authzWorld = newAuthzWorld(t, func(a *authzWorld) {
		a.grant("tok-owner", policy.OwnerRoleID, "/")
		a.grant("tok-users", policy.UserAdministratorRoleID, "/")
		a.grant("tok-groups", policy.GroupsAdministratorRoleID, "/")
		a.grant("tok-reader", policy.ReaderRoleID, "/")
		a.grant("tok-contrib", policy.ContributorRoleID, "/")
		grant(t, a.db, resource.PrincipalGroup, "g-devs", policy.ContributorRoleID, a.scope("projA"))
		grant(t, a.db, resource.PrincipalGroup, "g-owners", policy.OwnerRoleID, resource.RootScope)
	}, api.WithPersonAccess(w.access), api.WithMemberships(w.mem), api.WithDirectoryManagers(w.managers))
	w.expect("tok-owner", http.MethodGet, "/v1/session", nil, http.StatusOK) // has signed in
	return w
}

func (w *peopleWorld) managers() (identity.PeopleManager, identity.GroupManager, error) {
	if w.unsup {
		return nil, nil, identity.ErrUnsupported
	}
	return w.dir, w.dir, nil
}

// settle runs the approval reconciler once over every open approval.
func (w *peopleWorld) settle() {
	w.t.Helper()
	st := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](w.db, resource.KindApproval)
	r := reconcile.NewApprovalReconciler(st, nil, reconcile.DirectoryCleanups(w.managers),
		func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
			return sqlite.ResourceExists(ctx, w.db, kind, id)
		}, time.Now)
	open, err := sqlite.ListApprovals(w.t.Context(), w.db, sqlite.ApprovalQuery{Unsettled: true})
	if err != nil {
		w.t.Fatal(err)
	}
	for _, a := range open {
		_ = r.Reconcile(w.t.Context(), graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID})
	}
}

func (w *peopleWorld) assignments(kind resource.PrincipalType, id string) int {
	w.t.Helper()
	var n int
	if err := w.db.QueryRow(`SELECT count(*) FROM resources WHERE kind = 'RoleAssignment' AND json_extract(spec, '$.principal.type') = ? AND json_extract(spec, '$.principal.id') = ?`, string(kind), id).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func readAnswer[T any](t *testing.T, body *bytes.Buffer) (v T) {
	t.Helper()
	if err := json.Unmarshal(body.Bytes(), &v); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return v
}

type addedPerson struct {
	Person       struct{ ID string }
	PasswordLink *struct{ URL string }
	Problems     []struct{ Step, ID, Detail string }
}

func newPerson(username string, more map[string]any) map[string]any {
	out := map[string]any{"username": username, "name": "Some One", "email": username + "@example.com"}
	for k, v := range more {
		out[k] = v
	}
	return out
}

func role(id string, at resource.Scope) map[string]any {
	return map[string]any{"roleDefinitionId": id, "scope": at}
}

// Who gets through each route. Every one of spec 040's is here.
func TestPeople_Routes(t *testing.T) {
	const ann, devs, plain = "/v1/people/sub-ann", "/v1/groups/g-devs", "/v1/groups/g-plain"
	settings := map[string]any{"spec": map[string]any{"privacyUrl": "https://example.com/privacy"}}
	for _, tt := range []struct {
		method, path string
		body         any
		ok           int
		may          string // of owner, users, groups
	}{
		{"GET", "/v1/people", nil, 200, "owner users groups"},
		{"GET", ann, nil, 200, "owner users groups"},
		{"POST", "/v1/people", newPerson("cat", nil), 201, "owner users"},
		{"POST", ann + "/passwordLink", nil, 200, "owner users"},
		{"POST", ann + "/block", nil, 200, "owner users"},
		{"POST", ann + "/unblock", nil, 200, "owner users"},
		{"POST", ann + "/signOut", nil, 200, "owner users"},
		{"DELETE", ann, nil, 204, "owner users"},
		{"GET", "/v1/groups", nil, 200, "owner users groups"},
		{"GET", devs, nil, 200, "owner users groups"},
		{"POST", "/v1/groups", map[string]any{"name": "ops"}, 201, "owner groups"},
		{"PUT", plain, map[string]any{"description": "d"}, 200, "owner groups"},
		{"PUT", plain + "/members/sub-ann", nil, 200, "owner groups"},
		{"DELETE", plain + "/members/sub-bob", nil, 204, "owner groups"},
		{"DELETE", plain, nil, 204, "owner groups"},
		{"PUT", "/v1/signin/settings", settings, 201, "owner"},
	} {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			for _, who := range []string{"owner", "users", "groups", "contrib", "reader", "ai"} {
				w := newPeopleWorld(t)
				w.dir.members["g-plain"] = []string{"sub-bob"}
				want := http.StatusForbidden
				if slices.Contains(strings.Fields(tt.may), who) || who == "ai" && tt.method == "GET" {
					want = tt.ok
				}
				got := w.do("tok-"+who, tt.method, tt.path, tt.body)
				if got.Code != want {
					t.Errorf("%s: %d, want %d (%s)", who, got.Code, want, got.Body)
				}
				if want == http.StatusForbidden && len(w.dir.calls) > 0 {
					t.Errorf("%s was refused, and %v was written", who, w.dir.calls)
				}
			}
		})
	}
	// Their own account, and what the sign-in page links to, is anyone's to read.
	w := newPeopleWorld(t)
	w.expect("tok-reader", "GET", "/v1/signin/settings", nil, 200)
	w.expect("tok-ann", "GET", "/v1/account", nil, 200)
	w.expect("tok-ann", "POST", "/v1/account/signOut", nil, 200)
	w.expect("tok-ann", "GET", "/v1/account", nil, 401)
	w.expect("tok-ai", "GET", "/v1/account", nil, 200)
	w.expect("tok-ai", "POST", "/v1/account/signOut", nil, 403)
	w.expect("tok-ai", "POST", "/v1/account/password", map[string]any{"password": "a long password"}, 403)
	w.expect("key-ci", "GET", "/v1/account", nil, 403)
	w.expect("tok-bob", "POST", "/v1/account/password", map[string]any{"password": "a long password"}, 403) // a token isn't the old password
	if w.dir.wrote("SetOwnPassword") != 0 {
		t.Error("a password was set")
	}
}

func TestPeople_ListAndSee(t *testing.T) {
	w := newPeopleWorld(t)
	w.dir.members["g-devs"] = []string{"sub-ann", "sub-bob", "sub-users"}
	type list struct {
		Items []struct {
			ID       string
			LastSeen *time.Time
		}
		Total int
	}
	got := readAnswer[list](t, w.do("tok-owner", "GET", "/v1/people?offset=2&limit=2", nil).Body)
	if len(got.Items) != 2 || got.Total != 6 || got.Items[0].ID != "sub-bob" {
		t.Errorf("the second page: %+v", got)
	}
	if got := readAnswer[list](t, w.do("tok-owner", "GET", "/v1/people?q=owner", nil).Body); len(got.Items) != 1 || got.Items[0].LastSeen == nil {
		t.Errorf("who signed in: %+v", got)
	}
	for _, q := range []string{"limit=0", "limit=101", "offset=-1", "offset=x", "q=" + strings.Repeat("a", 101)} {
		w.expect("tok-owner", "GET", "/v1/people?"+q, nil, 400)
	}
	person := readAnswer[struct{ Groups []struct{ ID, Name string } }](t, w.do("tok-users", "GET", "/v1/people/sub-ann", nil).Body)
	if len(person.Groups) != 1 || person.Groups[0].Name != "devs" {
		t.Errorf("ann's groups: %+v", person)
	}
	group := readAnswer[struct {
		Members struct {
			Items []struct{ ID, Username string }
			Total int
		}
	}](t, w.do("tok-users", "GET", "/v1/groups/g-devs?limit=2", nil).Body)
	if len(group.Members.Items) != 2 || group.Members.Total != 3 || group.Members.Items[0].Username != "ann" {
		t.Errorf("devs: %+v", group)
	}
	w.expect("tok-owner", "GET", "/v1/people/nobody", nil, 404)
	w.expect("tok-owner", "GET", "/v1/groups/nothing", nil, 404)
}

func TestPeople_Add(t *testing.T) {
	w := newPeopleWorld(t)
	got := w.do("tok-owner", "POST", "/v1/people", newPerson("cat", map[string]any{
		"roles": []any{role(policy.ReaderRoleID, w.scope("projB"))}, "groups": []string{"g-devs"}}))
	made := readAnswer[addedPerson](t, got.Body)
	if got.Code != 201 || made.PasswordLink == nil || !strings.Contains(made.PasswordLink.URL, linkSecret) || len(made.Problems) > 0 {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	if want := []string{"AddPerson", "AddMember", "PasswordLink"}; !slices.Equal(w.dir.calls, want) {
		t.Errorf("written: %v, want %v", w.dir.calls, want)
	}
	if w.assignments(resource.PrincipalPerson, made.Person.ID) != 1 {
		t.Error("the role wasn't given")
	}
	w.expect("tok-owner", "POST", "/v1/people", newPerson("cat", nil), 409)

	// Refused before anyone is added.
	calls := len(w.dir.calls)
	for name, tt := range map[string]struct {
		token string
		more  map[string]any
		want  int
	}{
		"a role they can't give":      {"tok-users", map[string]any{"roles": []any{role(policy.ReaderRoleID, w.scope("projA"))}}, 403},
		"a group they can't fill":     {"tok-users", map[string]any{"groups": []string{"g-plain"}}, 403},
		"the provider's own group":    {"tok-owner", map[string]any{"groups": []string{"g-idp"}}, 409},
		"a group that isn't there":    {"tok-owner", map[string]any{"groups": []string{"g-none"}}, 404},
		"a role that isn't there":     {"tok-owner", map[string]any{"roles": []any{role("none", resource.RootScope)}}, 400},
		"a scope that isn't there":    {"tok-owner", map[string]any{"roles": []any{role(policy.ReaderRoleID, resource.Scope{Kind: resource.KindProject, ID: "none"})}}, 400},
		"a group named twice":         {"tok-owner", map[string]any{"groups": []string{"g-devs", "g-devs"}}, 400},
		"a username that can't be":    {"tok-owner", map[string]any{"username": "No"}, 400},
		"an email that isn't one":     {"tok-owner", map[string]any{"email": "x"}, 400},
		"a password, which it hasn't": {"tok-owner", map[string]any{"password": "x"}, 400},
	} {
		if got := w.do(tt.token, "POST", "/v1/people", newPerson("dan", tt.more)); got.Code != tt.want {
			t.Errorf("%s: %d, want %d (%s)", name, got.Code, tt.want, got.Body)
		}
	}
	if len(w.dir.calls) != calls {
		t.Errorf("written though refused: %v", w.dir.calls[calls:])
	}

	// Made, but not as asked: nothing more is given, and Activity names them.
	w.dir.oddly = true
	w.expect("tok-owner", "POST", "/v1/people", newPerson("odd", map[string]any{"groups": []string{"g-devs"}}), 503)
	w.dir.oddly = false
	if len(w.dir.members["g-devs"]) != 1 || slices.Contains(w.dir.links, "sub-new-odd") {
		t.Errorf("given to someone who isn't as asked: %v, %v", w.dir.members, w.dir.links)
	}

	// A step that fails is named, and the rest goes on.
	w.dir.failOn = "AddMember"
	got = w.do("tok-owner", "POST", "/v1/people", newPerson("eve", map[string]any{"groups": []string{"g-devs"}}))
	if made := readAnswer[addedPerson](t, got.Body); got.Code != 201 || made.PasswordLink == nil || len(made.Problems) != 1 || made.Problems[0].Step != "group" || made.Problems[0].ID != "g-devs" {
		t.Errorf("a failed group: %d %s", got.Code, got.Body)
	}
}

// Who can manage access is an Owner's to manage, and a link to someone with
// new access stops working.
func TestPeople_NoWayToGainAccess(t *testing.T) {
	w := newPeopleWorld(t)
	for _, p := range []string{"/v1/people/sub-owner/passwordLink", "/v1/people/sub-groups/block", "/v1/people/sub-owner/signOut"} {
		w.expect("tok-users", "POST", p, nil, 403)
	}
	w.dir.members["g-idp"] = []string{"sub-bob"}
	w.expect("tok-users", "POST", "/v1/people/sub-bob/passwordLink", nil, 403)
	w.expect("tok-groups", "PUT", "/v1/groups/g-devs/members/sub-groups", nil, 403)
	w.expect("tok-groups", "DELETE", "/v1/groups/g-devs", nil, 403)
	w.dir.around["g-plain"] = []string{"g-owners"}
	w.expect("tok-groups", "PUT", "/v1/groups/g-plain/members/sub-ann", nil, 403)
	w.expect("tok-owner", "PUT", "/v1/groups/g-idp/members/sub-ann", nil, 409)
	w.expect("tok-owner", "DELETE", "/v1/groups/g-idp", nil, 409)

	cancelled := func(got interface{ String() string }, want int) {
		t.Helper()
		var v struct{ PasswordLinksCancelled int }
		if err := json.Unmarshal([]byte(got.String()), &v); err != nil || v.PasswordLinksCancelled != want {
			t.Errorf("%s, want %d cancelled", got, want)
		}
	}
	assign := func(kind, id string) map[string]any {
		return map[string]any{"spec": map[string]any{"principal": map[string]any{"type": kind, "id": id}, "roleDefinitionId": policy.SecretsOfficerRoleID, "scope": resource.RootScope}}
	}
	w.expect("tok-users", "POST", "/v1/people/sub-ann/passwordLink", nil, 200)
	cancelled(w.do("tok-owner", "POST", "/v1/authorization/roleAssignments", assign("person", "sub-bob")).Body, 0)
	cancelled(w.do("tok-owner", "POST", "/v1/authorization/roleAssignments", assign("person", "sub-ann")).Body, 1)
	if !slices.Equal(w.dir.links, []string{"sub-ann", "sub-ann"}) {
		t.Errorf("links: %v", w.dir.links)
	}
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/passwordLink", nil, 200)
	cancelled(w.do("tok-owner", "PUT", "/v1/groups/g-devs/members/sub-ann", nil).Body, 1)
	// In it already, she gains nothing, so a new link stays.
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/passwordLink", nil, 200)
	cancelled(w.do("tok-owner", "PUT", "/v1/groups/g-devs/members/sub-ann", nil).Body, 0)
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/passwordLink", nil, 200)
	cancelled(w.do("tok-owner", "POST", "/v1/authorization/roleAssignments", assign("group", "g-devs")).Body, 1)

	// One who has signed in since used theirs: it ends too, and isn't counted.
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/passwordLink", nil, 200)
	w.expect("tok-ann", "GET", "/v1/session", nil, 200)
	links := w.dir.wrote("PasswordLink")
	cancelled(w.do("tok-owner", "POST", "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{"principal": map[string]any{"type": "person", "id": "sub-ann"}, "roleDefinitionId": policy.ReaderRoleID, "scope": resource.RootScope}}).Body, 0)
	if w.dir.wrote("PasswordLink") != links+1 {
		t.Error("the used link wasn't ended")
	}

	// So does one to someone whose role comes to allow more.
	perms := func(actions ...string) map[string]any {
		return map[string]any{"spec": map[string]any{"roleName": "Helper", "permissions": []any{map[string]any{"actions": actions}}, "assignableScopes": []any{w.scope("projA")}}}
	}
	made := w.do("tok-owner", "POST", "/v1/authorization/roleDefinitions", perms("serendip/projects/read"))
	if made.Code != 201 {
		t.Fatalf("a custom role: %d %s", made.Code, made.Body)
	}
	role := readAnswer[struct{ Metadata resource.Metadata }](t, made.Body).Metadata
	helper := role.ID
	body := assign("person", "sub-bob")
	body["spec"].(map[string]any)["roleDefinitionId"] = helper
	body["spec"].(map[string]any)["scope"] = w.scope("projA")
	w.expect("tok-owner", "POST", "/v1/authorization/roleAssignments", body, 201)
	w.expect("tok-owner", "POST", "/v1/people/sub-bob/passwordLink", nil, 200)
	n := w.dir.wrote("PasswordLink")
	wider := perms("serendip/projects/read", "serendip/projects/write")
	w.expect("tok-owner", "PUT", "/v1/authorization/roleDefinitions/"+helper, wider, 409)
	if w.dir.wrote("PasswordLink") != n {
		t.Error("a change that wasn't made cancelled a link")
	}
	wider["metadata"] = map[string]any{"resourceVersion": role.ResourceVersion}
	w.expect("tok-owner", "PUT", "/v1/authorization/roleDefinitions/"+helper, wider, 200)
	if got := w.dir.wrote("PasswordLink") - n; got != 1 {
		t.Errorf("a wider role cancelled %d links, want bob's", got)
	}

	// If it can't be cancelled, the role isn't given.
	w.expect("tok-owner", "POST", "/v1/people/sub-bob/passwordLink", nil, 200)
	w.dir.failOn = "PasswordLink"
	n = w.assignments(resource.PrincipalPerson, "sub-bob")
	body = assign("person", "sub-bob")
	body["spec"].(map[string]any)["roleDefinitionId"] = policy.ReaderRoleID
	w.expect("tok-owner", "POST", "/v1/authorization/roleAssignments", body, 503)
	if w.assignments(resource.PrincipalPerson, "sub-bob") != n {
		t.Error("the role was given while the old link still worked")
	}
}

// Someone who can sign in stays Owner, whichever way another goes.
func TestPeople_AnOwnerRemains(t *testing.T) {
	w := newPeopleWorld(t)
	w.expect("tok-owner", "POST", "/v1/people/sub-owner/block", nil, 403)        // nobody blocks themselves
	w.expect("tok-owner", "POST", "/v1/people/sub-owner/passwordLink", nil, 403) // or a stolen sign-in would be a password
	w.expect("tok-owner", "DELETE", "/v1/people/sub-owner", nil, 403)
	w.expect("key-ci", "POST", "/v1/people/sub-owner/block", nil, 409) // g-owners is empty
	w.dir.members["g-owners"] = []string{"sub-ann"}
	w.expect("key-ci", "DELETE", "/v1/people/sub-owner", nil, 409) // ann never signed in
	w.expect("tok-ann", "GET", "/v1/session", nil, 200)
	var owner string
	if err := w.db.QueryRow(`SELECT id FROM resources WHERE kind = 'RoleAssignment' AND json_extract(spec, '$.principal.id') = 'sub-owner'`).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	w.expect("tok-ann", "DELETE", "/v1/authorization/roleAssignments/"+owner, nil, 204)
	// Now ann is the last one, through her group.
	w.expect("key-ci", "DELETE", "/v1/groups/g-owners/members/sub-ann", nil, 409)
	w.expect("key-ci", "DELETE", "/v1/groups/g-owners", nil, 409)
	w.expect("key-ci", "POST", "/v1/people/sub-ann/block", nil, 409)
	var group string
	if err := w.db.QueryRow(`SELECT id FROM resources WHERE kind = 'RoleAssignment' AND json_extract(spec, '$.principal.id') = 'g-owners'`).Scan(&group); err != nil {
		t.Fatal(err)
	}
	w.expect("key-ci", "DELETE", "/v1/authorization/roleAssignments/"+group, nil, 409)

	// Two of them can't leave at once.
	w.dir.members["g-owners"] = []string{"sub-ann", "sub-bob"}
	w.expect("tok-bob", "GET", "/v1/session", nil, 200)
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, p := range []string{"sub-ann", "sub-bob"} {
		wg.Go(func() { codes[i] = w.do("key-ci", "DELETE", "/v1/groups/g-owners/members/"+p, nil).Code })
	}
	wg.Wait()
	slices.Sort(codes)
	if !slices.Equal(codes, []int{204, 409}) {
		t.Errorf("both leaving: %v", codes)
	}
}

func TestPeople_Remove(t *testing.T) {
	w := newPeopleWorld(t)
	w.expect("tok-ann", "GET", "/v1/session", nil, 200)
	w.grant("tok-ann", policy.ReaderRoleID, "projA")
	agent := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](w.db, resource.KindRoleAssignment)
	a, err := agent.Create(t.Context(), resource.RoleAssignment{Metadata: resource.Metadata{Name: "agent"}, Spec: resource.RoleAssignmentSpec{
		Principal:        resource.PrincipalRef{Type: resource.PrincipalAgent, ID: "am/bot", Sponsor: &resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "sub-ann"}},
		RoleDefinitionID: policy.ReaderRoleID, Scope: w.scope("projA")}})
	if err != nil {
		t.Fatal(err)
	}
	if got := w.do("tok-owner", "DELETE", "/v1/people/sub-ann", nil); got.Code != 409 || !strings.Contains(got.Body.String(), "am/bot") {
		t.Fatalf("a sponsor: %d %s", got.Code, got.Body)
	}
	w.expect("tok-owner", "DELETE", "/v1/authorization/roleAssignments/"+a.Metadata.ID, nil, 204)

	// The provider is down for the removal itself: it's recorded and goes on.
	w.dir.failOn = "RemovePerson"
	got := w.do("tok-owner", "DELETE", "/v1/people/sub-ann?cascade=true", nil) // which means nothing here
	if got.Code != 204 || w.assignments(resource.PrincipalPerson, "sub-ann") != 0 {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	target := resource.Scope{Kind: resource.KindPerson, ID: "sub-ann"}
	approval := func() resource.Approval {
		list := approvalsOf(t, w.authzWorld, target)
		if len(list) != 1 || list[0].Metadata.ID != got.Header().Get("Serendip-Approval-Id") || list[0].Status.TargetName != "ann" {
			t.Fatalf("approvals: %+v", list)
		}
		return list[0]
	}
	if a := approval(); a.Status.Phase != resource.ApprovalExecuted || len(a.Status.BlastRadius) != 2 {
		t.Errorf("approval: %+v", a.Status)
	}
	w.expect("tok-ann", "GET", "/v1/session", nil, 401)
	w.settle()
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/unblock", nil, 409)
	w.expect("tok-owner", "PUT", "/v1/groups/g-plain/members/sub-ann", nil, 409)
	for _, p := range []map[string]any{{"type": "person", "id": "sub-ann"}, {"type": "agent", "id": "am/bot", "sponsor": map[string]any{"type": "person", "id": "sub-ann"}}} {
		w.expect("tok-owner", "POST", "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{"principal": p, "roleDefinitionId": policy.ReaderRoleID, "scope": w.scope("projB")}}, 409)
	}
	if got := readAnswer[struct{ Removing, Blocked bool }](t, w.do("tok-owner", "GET", "/v1/people/sub-ann", nil).Body); !got.Removing || !got.Blocked {
		t.Errorf("while it's removed: %+v", got)
	}
	w.dir.failOn = ""
	w.settle()
	if a := approval(); !slices.ContainsFunc(a.Status.Conditions, func(c resource.Condition) bool {
		return c.Type == resource.ApprovalConditionVerified && c.Status == resource.ConditionTrue
	}) || w.dir.wrote("RemovePerson") != 1 {
		t.Errorf("after: %+v", a.Status)
	}
	w.expect("tok-owner", "GET", "/v1/people/sub-ann", nil, 404)
	w.expect("tok-owner", "DELETE", "/v1/people/sub-ann", nil, 404)
	w.expect("tok-ann", "GET", "/v1/session", nil, 401)
}

func TestGroups_RemoveAndLeave(t *testing.T) {
	w := newPeopleWorld(t)
	w.dir.members["g-devs"] = []string{"sub-ann"}
	web := "/v1/components/" + w.id["web"]
	w.expect("tok-ann", "GET", web, nil, 200)
	got := w.do("tok-owner", "DELETE", "/v1/groups/g-devs/members/sub-ann", nil)
	if got.Code != 204 || len(approvalsOf(t, w.authzWorld, resource.Scope{Kind: resource.KindGroupMembership, ID: "g-devs:sub-ann"})) != 1 {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
	w.expect("tok-ann", "GET", web, nil, 403) // from the next request
	w.settle()
	w.expect("tok-owner", "DELETE", "/v1/groups/g-devs/members/sub-ann", nil, 404)
	w.expect("tok-owner", "PUT", "/v1/groups/g-devs/members/sub-ann", nil, 200)
	w.expect("tok-ann", "GET", web, nil, 200)
	w.settle()
	w.expect("tok-ann", "GET", web, nil, 200) // the settled removal doesn't come back

	// One that didn't answer: tried again, and nobody's put back meanwhile.
	w.dir.failOn = "RemoveMember"
	w.expect("tok-owner", "DELETE", "/v1/groups/g-devs/members/sub-ann", nil, 503)
	w.expect("tok-owner", "PUT", "/v1/groups/g-devs/members/sub-ann", nil, 409)
	w.dir.failOn = ""
	w.settle()
	if len(w.dir.members["g-devs"]) != 0 {
		t.Error("still in the group")
	}

	w.expect("tok-owner", "PUT", "/v1/groups/g-devs/members/sub-ann", nil, 200)
	w.expect("tok-owner", "DELETE", "/v1/groups/g-devs", nil, 204)
	if w.assignments(resource.PrincipalGroup, "g-devs") != 0 {
		t.Error("the group's roles stayed")
	}
	w.expect("tok-ann", "GET", web, nil, 403)
	w.settle()
	w.expect("tok-owner", "GET", "/v1/groups/g-devs", nil, 404)
}

func TestPeople_ProviderAwayOrElsewhere(t *testing.T) {
	w := newPeopleWorld(t)
	w.expect("tok-ann", "GET", "/v1/session", nil, 200)
	w.dir.err = errors.Join(reconcile.ErrProviderNotReady, errors.New("pod-10.0.0.7 internals"))
	for _, tt := range []struct{ method, path string }{{"GET", "/v1/people"}, {"GET", "/v1/groups"}, {"DELETE", "/v1/people/sub-ann"}, {"POST", "/v1/people/sub-ann/passwordLink"}} {
		if got := w.do("tok-owner", tt.method, tt.path, nil); got.Code != 503 || strings.Contains(got.Body.String(), "10.0.0.7") {
			t.Errorf("%s %s: %d %s", tt.method, tt.path, got.Code, got.Body)
		}
	}
	// Signing out works all the same, for an Owner.
	w.expect("tok-users", "POST", "/v1/people/sub-ann/signOut", nil, 403)
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/signOut", nil, 200)
	w.expect("tok-owner", "POST", "/v1/people/sub-nobody/signOut", nil, 404)

	// So does blocking, though who else is an Owner can't be asked: the one
	// who blocks is. An API key isn't a person, so it can't say that.
	w.expect("key-ci", "POST", "/v1/people/sub-ann/block", nil, 503)
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/block", nil, 200)
	w.expect("tok-ann", "GET", "/v1/session", nil, 401)
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/unblock", nil, 200)

	w.dir.err, w.unsup = nil, true
	got := w.do("tok-owner", "GET", "/v1/people", nil)
	if got.Code != 501 || !strings.Contains(got.Body.String(), api.ProblemManagedElsewhere) {
		t.Errorf("elsewhere: %d %s", got.Code, got.Body)
	}
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/block", nil, 200)
	w.expect("tok-ann", "GET", "/v1/session", nil, 401)
	blocked := map[string]bool{}
	for _, p := range readAnswer[[]struct {
		ID      string
		Blocked bool
	}](t, w.do("tok-owner", "GET", "/v1/authorization/principals?type=person", nil).Body) {
		blocked[p.ID] = p.Blocked
	}
	if own, ok := blocked["sub-owner"]; !ok || own || !blocked["sub-ann"] {
		t.Errorf("who is blocked, elsewhere: %v", blocked)
	}
	// Who may only give roles in one project isn't told.
	w.expect("tok-owner", "POST", "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{"principal": map[string]any{"type": "person", "id": "sub-bob"},
		"roleDefinitionId": policy.UserAccessAdministratorRoleID, "scope": w.scope("projA")}}, 201)
	if got := w.do("tok-bob", "GET", "/v1/authorization/principals?type=person", nil); got.Code != 200 || strings.Contains(got.Body.String(), `"blocked"`) {
		t.Errorf("a project's access administrator: %d %s", got.Code, got.Body)
	}
	if got := readAnswer[struct{ Managed bool }](t, w.do("tok-owner", "GET", "/v1/account", nil).Body); got.Managed {
		t.Error("the account says it's managed here")
	}

	// Groups that still go by name: nothing changes until they don't.
	w2 := &peopleWorld{dir: newFakePeopleDirectory(), access: identity.NewAccess(true)}
	w2.authzWorld = newAuthzWorld(t, func(a *authzWorld) { a.grant("tok-owner", policy.OwnerRoleID, "/") },
		api.WithPersonAccess(w2.access), api.WithMemberships(identity.NewMemberships(w2.dir.groupsOf)), api.WithDirectoryManagers(w2.managers))
	w2.expect("tok-owner", "PUT", "/v1/groups/g-devs/members/sub-ann", nil, 503)
	w2.expect("tok-owner", "DELETE", "/v1/people/sub-ann", nil, 503)
}

// Every change is on the record before it's made.
func TestPeople_NoRecordNoWrite(t *testing.T) {
	w := newPeopleWorld(t)
	w.dir.onWrite = func(what string) {
		var n int
		if err := w.db.QueryRow(`SELECT count(*) FROM audit_log WHERE json_extract(after, '$.change.state') = 'started'`).Scan(&n); err != nil || n == 0 {
			t.Errorf("%s isn't recorded yet (%v)", what, err)
		}
	}
	w.expect("tok-owner", "POST", "/v1/groups", map[string]any{"name": "ops"}, 201)
	if _, err := w.db.Exec(`CREATE TRIGGER full BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT, 'full'); END`); err != nil {
		t.Fatal(err)
	}
	calls := len(w.dir.calls)
	w.expect("tok-owner", "POST", "/v1/groups", map[string]any{"name": "ops2"}, 500)
	w.expect("tok-owner", "POST", "/v1/people", newPerson("cat", nil), 500)
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/passwordLink", nil, 500)
	w.expect("tok-owner", "DELETE", "/v1/people/sub-ann", nil, 500)
	if len(w.dir.calls) != calls || w.access.Blocked("sub-ann") {
		t.Errorf("written without a record: %v", w.dir.calls[calls:])
	}
}

func TestSignInSettings(t *testing.T) {
	w := newPeopleWorld(t)
	put := func(privacy string) int {
		return w.do("tok-owner", "PUT", "/v1/signin/settings", map[string]any{"spec": map[string]any{"privacyUrl": privacy}}).Code
	}
	for _, bad := range []string{"javascript:alert(1)", "http://example.com", "example.com/privacy", "https://", "https://u:p@example.com", "https://example.com/a b",
		"https:example.com", `https://example.com/"><script>`, "https://example.com/" + strings.Repeat("a", 2048)} {
		if got := put(bad); got != 400 {
			t.Errorf("%.40q: %d", bad, got)
		}
	}
	if got := []int{put("https://example.com/privacy?lang=en#top"), put("https://example.com/2"), put("")}; !slices.Equal(got, []int{201, 200, 200}) {
		t.Errorf("setting them: %v", got)
	}
}

// Everyone signed in gets the two links, with no role at all (criterion 16).
func TestSession_Links(t *testing.T) {
	w := newPeopleWorld(t)
	type links struct{ PrivacyURL, TermsURL string }
	get := func() links { return readAnswer[links](t, w.do("tok-bob", "GET", "/v1/session", nil).Body) }
	if got := get(); got != (links{}) {
		t.Errorf("none set: %+v", got)
	}
	want := links{"https://example.com/privacy", "https://example.com/terms"}
	w.expect("tok-owner", "PUT", "/v1/signin/settings", map[string]any{"spec": map[string]any{"privacyUrl": want.PrivacyURL, "termsUrl": want.TermsURL}}, 201)
	if got := get(); got != want {
		t.Errorf("set: %+v", got)
	}
	w.expect("tok-bob", "GET", "/v1/signin/settings", nil, 403)
	w.expect("tok-owner", "PUT", "/v1/signin/settings", map[string]any{"spec": map[string]any{}}, 200)
	if got := get(); got != (links{}) {
		t.Errorf("cleared: %+v", got)
	}
}

// What the console's pages show, as the checks behind each change decide it.
func TestPeople_WhatOneMayChange(t *testing.T) {
	w := newPeopleWorld(t)
	w.dir.members["g-owners"] = []string{"sub-bob"}
	needsOwner := func(tok, person string) bool {
		t.Helper()
		got := w.do(tok, "GET", "/v1/people/"+person, nil)
		if got.Code != 200 {
			t.Fatalf("%s reads %s: %d %s", tok, person, got.Code, got.Body)
		}
		return readAnswer[struct{ NeedsOwner bool }](t, got.Body).NeedsOwner
	}
	for _, tt := range []struct {
		tok, person string
		want        bool
	}{
		{"tok-users", "sub-ann", false},
		{"tok-users", "sub-owner", true},
		{"tok-users", "sub-bob", true}, // through a group
		{"tok-users", "sub-groups", true},
		{"tok-owner", "sub-bob", false},
		{"tok-groups", "sub-bob", false}, // may change nobody: their roles say so
	} {
		if got := needsOwner(tt.tok, tt.person); got != tt.want {
			t.Errorf("%s on %s: needsOwner %v", tt.tok, tt.person, got)
		}
		// The page and the refusal agree.
		if code := w.do(tt.tok, "POST", "/v1/people/"+tt.person+"/signOut", nil).Code; tt.tok == "tok-users" && (code == 403) != tt.want {
			t.Errorf("%s signs %s out: %d", tt.tok, tt.person, code)
		}
	}
	for _, tt := range []struct {
		tok, group string
		want       bool
	}{{"tok-groups", "g-plain", false}, {"tok-groups", "g-devs", true}, {"tok-groups", "g-idp", false}, {"tok-owner", "g-devs", false}, {"tok-users", "g-devs", false}} {
		if got := readAnswer[struct{ NeedsRoles bool }](t, w.do(tt.tok, "GET", "/v1/groups/"+tt.group, nil).Body); got.NeedsRoles != tt.want {
			t.Errorf("%s on %s: needsRoles %v", tt.tok, tt.group, got.NeedsRoles)
		}
	}
}

// One's own roles need no right to read who has which role.
func TestAccount_OwnRoles(t *testing.T) {
	w := newPeopleWorld(t)
	w.dir.members["g-devs"] = []string{"sub-ann"}
	type held struct {
		Role  string
		Scope resource.Scope
		Group *struct{ ID, Name string }
	}
	roles := func(tok string) []held {
		t.Helper()
		got := w.do(tok, "GET", "/v1/account", nil)
		if got.Code != 200 || !strings.Contains(got.Body.String(), `"roles":[`) {
			t.Fatalf("%s: %d %s", tok, got.Code, got.Body)
		}
		return readAnswer[struct{ Roles []held }](t, got.Body).Roles
	}
	if got := roles("tok-users"); len(got) != 1 || got[0].Role != "User Administrator" || !got[0].Scope.IsRoot() || got[0].Group != nil {
		t.Errorf("a role of their own: %+v", got)
	}
	if got := roles("tok-ann"); len(got) != 1 || got[0].Role != "Contributor" || got[0].Scope != w.scope("projA") || got[0].Group == nil || got[0].Group.Name != "devs" {
		t.Errorf("through a group: %+v", got)
	}
	if got := roles("tok-bob"); len(got) != 0 {
		t.Errorf("none: %+v", got)
	}
}

// The role definitions say which a person can hold, and where.
func TestRoleDefinitions_ForPeople(t *testing.T) {
	w := newPeopleWorld(t)
	type def struct {
		Metadata                              struct{ ID string }
		AssignableToPeople, WholePlatformOnly bool
	}
	for _, d := range readAnswer[[]def](t, w.do("tok-owner", "GET", "/v1/authorization/roleDefinitions", nil).Body) {
		for _, tt := range []struct {
			at   resource.Scope
			says bool
		}{{resource.RootScope, d.AssignableToPeople}, {w.scope("projA"), d.AssignableToPeople && !d.WholePlatformOnly}} {
			got := w.do("tok-owner", "POST", "/v1/authorization/roleAssignments", map[string]any{"spec": map[string]any{
				"principal": map[string]any{"type": "person", "id": "sub-1"}, "roleDefinitionId": d.Metadata.ID, "scope": tt.at}})
			if (got.Code == 201) != tt.says {
				t.Errorf("%s at %s: said %v, answered %d %s", d.Metadata.ID, tt.at, tt.says, got.Code, got.Body)
			}
		}
	}
}

// Criterion 17: no password, link or token is in Activity, the store, the log
// or an answer, but the one new link, in the answer to who made it.
func TestPeople_NothingSecretIsKept(t *testing.T) {
	const password, access = "correct horse battery", "at-"
	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(was)

	clk := &clock{t: time.Unix(1_800_000_000, 0)}
	origin, _ := api.ParseOrigin(testOrigin, false)
	fl, cf := &fakeLogin{clk: clk}, &fakeConfirmer{subject: "sub-1", at: clk.Now()}
	dir, acc := newFakePeopleDirectory(), identity.NewAccess(false)
	mem := identity.NewMemberships(dir.groupsOf)
	mem.ByID()
	db := newTestDB(t)
	grant(t, db, resource.PrincipalPerson, "sub-1", policy.OwnerRoleID, resource.RootScope)
	c := &api.Console{Handler: http.NotFoundHandler(), Origin: origin, Login: func() identity.LoginClient { return fl }, Confirm: func() identity.Confirmer { return cf },
		Sessions: api.NewSessions(api.SessionConfig{Now: clk.Now}), Now: clk.Now}
	h := api.NewServer(db, event.NewInProcessBus(), nil, consoleAuthn{}, nil, nil, c, api.WithPersonAccess(acc), api.WithMemberships(mem),
		api.WithActivity(sqlite.NewActivity(db)),
		api.WithDirectoryManagers(func() (identity.PeopleManager, identity.GroupManager, error) { return dir, dir, nil })).Handler
	sc := signIn(t, h)
	var answers strings.Builder
	call := func(want int, method, path, body string) string {
		t.Helper()
		got := apiCall(h, method, path, sc, []byte(body))
		if got.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, got.Code, got.Body)
		}
		return got.Body.String()
	}
	keep := func(s string) { answers.WriteString(s) }

	if link := call(201, "POST", "/v1/people", `{"username":"cat","name":"Cat","email":"cat@example.com","groups":["g-plain"]}`); strings.Count(link, linkSecret) != 1 {
		t.Errorf("the link isn't shown once: %s", link)
	}
	call(200, "POST", "/v1/people/sub-ann/passwordLink", "")
	keep(call(200, "PUT", "/v1/groups/g-plain", `{"description":"plain ones"}`))
	keep(call(204, "DELETE", "/v1/groups/g-plain/members/sub-new-cat", ""))
	keep(call(200, "POST", "/v1/people/sub-ann/block", ""))
	keep(call(204, "DELETE", "/v1/people/sub-ann", ""))

	keep(call(403, "POST", "/v1/account/password", `{"password":"`+password+`"}`)) // the old one first
	r := req("GET", "/auth/confirm?return="+url.QueryEscape("/"), nil)
	r.AddCookie(sc)
	started := serve(h, r)
	loc, _ := url.Parse(started.Header().Get("Location"))
	callback(h, loc.Query().Get("state"), "c", cookieFrom(started, "serendip_login"))
	keep(call(400, "POST", "/v1/account/password", `{"password":"short"}`))
	dir.failOn = "SetOwnPassword"
	keep(call(503, "POST", "/v1/account/password", `{"password":"`+password+`"}`))
	dir.failOn = ""
	keep(call(200, "GET", "/v1/account", ""))
	keep(call(200, "GET", "/v1/people", ""))
	keep(call(200, "GET", "/v1/people/sub-new-cat", ""))
	entries := call(200, "GET", "/v1/activity?limit=100", "")
	for _, want := range []string{`"cat"`, "passwordLink", "ownPassword", "plain ones", "failed"} {
		if !strings.Contains(entries, want) {
			t.Errorf("Activity has no %s: %s", want, entries)
		}
	}
	if strings.Contains(entries, "@example.com") {
		t.Error("Activity has someone's email")
	}
	keep(entries)
	keep(call(200, "GET", "/v1/approvals", ""))
	keep(call(200, "POST", "/v1/account/password", `{"password":"`+password+`"}`))
	if n := len(dir.tokens); n != 2 || !strings.HasPrefix(dir.tokens[1], access) {
		t.Errorf("the provider got %d tokens", n)
	}
	if got := apiCall(h, "GET", "/v1/session", sc, nil); got.Code != 401 {
		t.Errorf("still signed in after the password changed: %d", got.Code)
	}

	var stored strings.Builder
	for _, table := range []string{"audit_log", "resources", "principals", "password_links"} {
		rows, err := db.Query(`SELECT * FROM ` + table)
		if err != nil {
			t.Fatal(err)
		}
		cols, _ := rows.Columns()
		for rows.Next() {
			vals := make([]any, len(cols))
			for i := range vals {
				vals[i] = new(any)
			}
			if err := rows.Scan(vals...); err != nil {
				t.Fatal(err)
			}
			for _, v := range vals {
				b, _ := json.Marshal(*v.(*any))
				stored.Write(b)
			}
		}
		rows.Close()
	}
	if !strings.Contains(stored.String(), "sub-new-cat") || !strings.Contains(logged.String(), "confirmed their sign-in") {
		t.Fatal("the search looks at the wrong places")
	}
	for where, text := range map[string]string{"the store": stored.String(), "the log": logged.String(), "an answer": answers.String()} {
		for what, secret := range map[string]string{"the password": password, "the link": linkSecret, "a token": `"at-`, "a token itself": dir.tokens[1]} {
			if strings.Contains(text, secret) {
				t.Errorf("%s has %s", where, what)
			}
		}
	}
}

// Spec 040 T011: the CLI changes its person's password with their own token and
// a proof of the old one.
func TestAccount_PasswordWithAToken(t *testing.T) {
	w := newPeopleWorld(t)
	cf := &fakeConfirmer{at: time.Now()}
	origin, _ := api.ParseOrigin(testOrigin, false)
	console := &api.Console{Handler: http.NotFoundHandler(), Origin: origin, Sessions: api.NewSessions(api.SessionConfig{}),
		Confirm: func() identity.Confirmer { return cf }}
	h := api.NewServer(w.db, w.bus, map[string]string{"key-ci": "ci"}, &fakeAuthn{tokens: people}, nil, nil, console, api.WithPersonAccess(w.access),
		api.WithMemberships(w.mem), api.WithDirectoryManagers(w.managers)).Handler
	for _, tt := range []struct {
		name, token, proof, password string
		code                         int
	}{
		{"too short, said before asking for the old one", "tok-bob", "", "short", 400},
		{"no proof", "tok-bob", "", "a long password", 403},
		{"their token as the proof", "tok-bob", "tok-bob", "a long password", 403},
		{"someone else's proof", "tok-bob", "proof:sub-ann", "a long password", 403},
		{"their assistant", "tok-ai", "proof:sub-owner", "a long password", 403},
		{"an API key", "key-ci", "proof:ci", "a long password", 403},
		{"theirs", "tok-bob", "proof:sub-bob", "a long password", 200},
	} {
		r := req("POST", "/v1/account/password", []byte(`{"password":"`+tt.password+`"}`))
		r.Header.Set("Authorization", "Bearer "+tt.token)
		if tt.proof != "" {
			r.Header.Set(api.SignInProofHeader, tt.proof)
		}
		got := serve(h, r)
		if got.Code != tt.code {
			t.Errorf("%s: %d %s, want %d", tt.name, got.Code, got.Body, tt.code)
		}
		if n := len(w.dir.tokens); (n == 1) != (tt.code == 200) {
			t.Errorf("%s: the provider was asked %d times", tt.name, n)
		}
	}
	if len(w.dir.tokens) != 1 || w.dir.tokens[0] != "tok-bob" {
		t.Errorf("the provider got %v, want their own token", w.dir.tokens)
	}
}

// Names stay among those who may read people: Reader and AI runs see nothing.
func TestPeople_ActivityHidesNames(t *testing.T) {
	w := newPeopleWorld(t)
	h := newActivityServer(t, w)
	w.h = h
	w.dir.members["g-plain"] = []string{"sub-bob"}
	w.expect("tok-owner", "POST", "/v1/people/sub-ann/block", nil, 200)
	w.expect("tok-owner", "DELETE", "/v1/people/sub-ann", nil, 204)
	w.expect("tok-owner", "DELETE", "/v1/groups/g-plain/members/sub-bob", nil, 204)
	for _, path := range []string{"/v1/activity?limit=100", "/v1/approvals"} {
		if got := w.do("tok-owner", "GET", path, nil).Body.String(); !strings.Contains(got, "bob in plain") || !strings.Contains(got, "sub-ann") {
			t.Errorf("an Owner's %s lacks them: %s", path, got)
		}
		for _, who := range []string{"tok-reader", "tok-contrib"} {
			got := w.do(who, "GET", path, nil).Body.String()
			for _, name := range []string{"sub-ann", "sub-bob", "bob in plain", `"ann"`} {
				if strings.Contains(got, name) {
					t.Errorf("%s sees %s in %s", who, name, path)
				}
			}
		}
	}
}

func newActivityServer(t *testing.T, w *peopleWorld) http.Handler {
	t.Helper()
	return api.NewServer(w.db, w.bus, map[string]string{"key-ci": "ci"}, &fakeAuthn{tokens: people}, nil, nil, nil, api.WithPersonAccess(w.access),
		api.WithMemberships(w.mem), api.WithDirectoryManagers(w.managers), api.WithActivity(sqlite.NewActivity(w.db))).Handler
}
