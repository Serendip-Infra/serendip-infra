package thunderid

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
)

// fakeThunderPeople keeps people, groups and roles as ThunderID 1.0.4 was
// seen to (spec 040 T005). Requests come one at a time.
type fakeThunderPeople struct {
	people  map[string]personDoc
	groups  map[string]groupDoc
	members map[string][]memberDoc // by group
	roles   map[string][]memberDoc // who has each
	noFlows bool                   // Serendip's flows aren't there
	// ignore has writes answered well and not made; fail answers a path 500.
	ignore bool
	fail   string
	writes []string
	next   int
	links  map[string]string // stamp by execution
}

func newFakePeople() *fakeThunderPeople {
	const adminRole = "role-admin"
	return &fakeThunderPeople{
		people: map[string]personDoc{
			"u-admin": {ID: "u-admin", Type: "Person", OUID: defaultOUID, Attributes: map[string]any{"username": "admin", "email": "admin@example.com", "given_name": "Ad", "family_name": "Min"}},
			"u-ann":   {ID: "u-ann", Type: "Person", OUID: defaultOUID, Attributes: map[string]any{"username": "ann", "email": "ann@example.com", "name": "Ann Lee", "mobile_number": "1"}},
			"u-root":  {ID: "u-root", Type: "Person", OUID: defaultOUID, Attributes: map[string]any{"username": "root2", "email": "root@example.com"}},
		},
		groups: map[string]groupDoc{
			"g-admins": {ID: "g-admins", Name: "Administrators"},
			"g-inner":  {ID: "g-inner", Name: "inner"},
			"g-rd":     {ID: "g-rd", Name: "R &amp; D", Description: "it&#39;s", OUID: "ou-research"},
		},
		members: map[string][]memberDoc{
			"g-admins": {{ID: "u-admin", Type: "user"}, {ID: "g-inner", Type: "group"}},
			"g-inner":  {{ID: "g-admins", Type: "group"}}, // a circle
			"g-rd":     {{ID: "app-1", Type: "app"}, {ID: "u-ann", Type: "user"}, {ID: "u-root", Type: "user"}},
		},
		roles: map[string][]memberDoc{adminRole: {{ID: "g-admins", Type: "group"}, {ID: "u-root", Type: "user"}}},
		links: map[string]string{},
	}
}

func (f *fakeThunderPeople) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	answer := func(code int, v any) {
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(v)
	}
	if f.fail != "" && strings.HasPrefix(r.URL.Path, f.fail) {
		answer(500, nil)
		return
	}
	bearer := r.Header.Get("Authorization")
	if own := r.URL.Path == "/users/me/update-credentials"; own != (bearer != "Bearer tok") {
		answer(401, nil)
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	list := func(key string, n int, at func(int) any) {
		items := []any{}
		for i := offset; i < min(offset+limit, n); i++ {
			items = append(items, at(i))
		}
		answer(200, map[string]any{"totalResults": n, key: items})
	}
	members := func(key string, ms []memberDoc) {
		list(key, len(ms), func(i int) any {
			m := ms[i]
			if p, ok := f.people[m.ID]; ok && r.URL.Query().Get("include") == "display" {
				m.Display = p.attr("username")
			}
			return m
		})
	}
	var body struct {
		personDoc
		Name, Description   string
		Members             []memberDoc
		FlowID, FlowType    string
		ExecutionID, Action string
		Inputs              map[string]string
		ChallengeToken      string
		Verbose             bool
	}
	if r.Method != http.MethodGet {
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != flowPath {
			f.writes = append(f.writes, r.Method+" "+r.URL.Path)
		}
	}
	part := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	id := ""
	if len(part) > 1 {
		id = part[1]
	}
	f.next++
	made := fmt.Sprint("new-", f.next)
	switch route := r.Method + " " + part[0] + "/" + strings.Join(part[min(len(part), 2):], "/"); {
	case r.URL.Path == "/users/me/update-credentials":
		switch bearer {
		case "Bearer ann-token":
			answer(200, nil)
		case "Bearer weak":
			answer(400, nil)
		default:
			answer(401, nil)
		}
	case route == "GET flows/":
		flows := []any{map[string]any{"id": "f-out", "handle": signOutHandle, "flowType": "ADMINISTRATION"}}
		if f.noFlows {
			flows = nil
		}
		answer(200, map[string]any{"flows": flows})
	case r.URL.Path == flowPath:
		f.flow(answer, made, body.FlowID, body.FlowType, body.ExecutionID, body.Action, body.Inputs)
	case route == "GET roles/" && id == "":
		ids := slices.Sorted(maps.Keys(f.roles))
		list("roles", len(ids), func(i int) any { return map[string]any{"id": ids[i]} })
	case route == "GET roles/assignments":
		members("assignments", f.roles[id])
	case part[0] == "users" && id != "" && f.people[id].ID == "":
		answer(404, nil)
	case part[0] == "groups" && id != "" && f.groups[id].ID == "":
		answer(404, nil)
	case route == "GET users/" && id == "":
		ps := slices.SortedFunc(maps.Values(f.people), func(a, b personDoc) int { return cmp.Compare(a.ID, b.ID) })
		list("users", len(ps), func(i int) any { return ps[i] })
	case route == "GET users/":
		answer(200, f.people[id])
	case route == "GET users/groups":
		var in []groupDoc
		for _, g := range slices.Sorted(maps.Keys(f.groups)) {
			if slices.ContainsFunc(f.members[g], func(m memberDoc) bool { return m.ID == id }) {
				in = append(in, f.groups[g])
			}
		}
		list("groups", len(in), func(i int) any { return in[i] })
	case route == "POST users/", route == "PUT users/":
		for other, p := range f.people {
			if other != id && (p.attr("username") == body.attr("username") || p.attr("email") == body.attr("email")) {
				answer(409, nil)
				return
			}
		}
		if id == "" {
			id = made
		}
		p := personDoc{ID: id, Type: body.Type, OUID: body.OUID, Attributes: body.Attributes}
		if f.ignore {
			p.Attributes = map[string]any{"username": "other"}
		}
		f.people[id] = p
		answer(200, p)
	case route == "GET groups/" && id == "":
		gs := slices.SortedFunc(maps.Values(f.groups), func(a, b groupDoc) int { return cmp.Compare(a.ID, b.ID) })
		list("groups", len(gs), func(i int) any { return gs[i] })
	case route == "GET groups/":
		answer(200, f.groups[id])
	case route == "POST groups/", route == "PUT groups/":
		g := groupDoc{ID: cmp.Or(id, made), Name: html.EscapeString(body.Name), Description: html.EscapeString(body.Description), OUID: body.OUID}
		for other, o := range f.groups {
			if other != id && o.Name == g.Name {
				answer(409, nil)
				return
			}
		}
		if f.ignore {
			g.Description = "as before"
		}
		f.groups[g.ID] = g
		answer(200, g)
	case route == "DELETE groups/":
		if !f.ignore {
			delete(f.groups, id)
			delete(f.members, id)
		}
		w.WriteHeader(204)
	case route == "GET groups/members":
		members("members", f.members[id])
	case route == "POST groups/members/add", route == "POST groups/members/remove":
		if !f.ignore {
			f.members[id] = slices.DeleteFunc(f.members[id], func(m memberDoc) bool { return m.ID == body.Members[0].ID })
			if strings.HasSuffix(route, "add") {
				f.members[id] = append(f.members[id], body.Members...)
			}
		}
		answer(200, f.groups[id])
	default:
		answer(404, nil)
	}
}

// flow is what ThunderID does with the flows that people.go runs.
func (f *fakeThunderPeople) flow(answer func(int, any), made, flowID, flowType, execution, action string, inputs map[string]string) {
	subject := inputs["subject"]
	switch {
	case flowType == "USER_ONBOARDING":
		answer(200, map[string]any{"executionId": made, "challengeToken": "c", "flowStatus": "INCOMPLETE"})
	case action == linkMakeAction:
		for _, p := range f.people {
			if p.attr("username") == inputs["username"] && p.attr(linkStamp) == inputs[linkStamp] && inputs[linkStamp] != "" {
				f.links[execution] = inputs[linkStamp]
				answer(200, map[string]any{"flowStatus": "INCOMPLETE", "data": map[string]any{"additionalData": map[string]any{
					"inviteLink": "https://identity.example.com/gate/invite?executionId=" + execution + "&inviteToken=secret"}}})
				return
			}
		}
		answer(200, map[string]any{"flowStatus": "ERROR", "error": map[string]any{"code": "FET-1"}})
	case f.people[subject].ID == "":
		answer(200, map[string]any{"flowStatus": "ERROR", "error": map[string]any{"code": "FET-1084"}})
	case flowID == "f-out", flowID == removeFlowID:
		f.writes = append(f.writes, "flow "+flowID+" "+subject)
		if flowID == removeFlowID && !f.ignore {
			delete(f.people, subject)
			for g := range f.members {
				f.members[g] = slices.DeleteFunc(f.members[g], func(m memberDoc) bool { return m.ID == subject })
			}
		}
		answer(200, map[string]any{"flowStatus": flowComplete})
	default:
		answer(400, nil)
	}
}

func peopleDirectory(t *testing.T, f http.Handler) *Directory {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	addr := srv.Listener.Addr().String()
	return &Directory{
		hc: &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		}}},
		now: time.Now, editing: make(chan struct{}, 1),
		token: "tok", expiry: time.Now().Add(time.Hour),
	}
}

func TestListPeople(t *testing.T) {
	d := peopleDirectory(t, newFakePeople())
	for _, c := range []struct {
		query string
		page  identity.Page
		want  []string
		total int
	}{
		{"", identity.Page{}, []string{"admin", "ann", "root2"}, 3},
		{"", identity.Page{Offset: 1, Limit: 1}, []string{"ann"}, 3},
		{"", identity.Page{Offset: -4, Limit: 9999}, []string{"admin", "ann", "root2"}, 3},
		{" LEE ", identity.Page{}, []string{"ann"}, 1},
		{"ad min", identity.Page{}, []string{"admin"}, 1}, // from the given and family name
		{"example.com", identity.Page{Offset: 2, Limit: 2}, []string{"root2"}, 3},
		{"example.com", identity.Page{Offset: 9}, nil, 3},
		{"nobody", identity.Page{}, nil, 0},
	} {
		got, err := d.ListPeople(t.Context(), c.query, c.page)
		var names []string
		for _, p := range got.Items {
			names = append(names, p.Username)
		}
		if err != nil || !slices.Equal(names, c.want) || got.Total != c.total || got.Truncated {
			t.Errorf("%q %+v: %+v, %v", c.query, c.page, got, err)
		}
	}
}

func TestListPeople_ManyAreTruncatedOnlyWhenSearched(t *testing.T) {
	f := newFakePeople()
	for i := range maxScanned {
		id := fmt.Sprintf("v-%04d", i)
		f.people[id] = personDoc{ID: id, Attributes: map[string]any{"username": id}}
	}
	d := peopleDirectory(t, f)
	if got, err := d.ListPeople(t.Context(), "v-", identity.Page{}); err != nil || !got.Truncated || len(got.Items) != pageSize || got.Total != maxScanned-3 {
		t.Errorf("a search: %d of %d, truncated %v, %v", len(got.Items), got.Total, got.Truncated, err)
	}
	if got, err := d.ListPeople(t.Context(), "", identity.Page{Offset: maxScanned}); err != nil || got.Truncated || len(got.Items) != 3 || got.Total != maxScanned+3 {
		t.Errorf("the last page: %+v, %v", got, err)
	}
}

func TestAddPerson(t *testing.T) {
	for _, c := range []struct {
		name string
		p    identity.NewPerson
		set  func(*fakeThunderPeople)
		want error
	}{
		{"too short a username", identity.NewPerson{Username: "bo", Name: "Bo", Email: "Bo@Example.com"}, nil, identity.ErrInvalidEntry},
		{"added", identity.NewPerson{Username: "bob", Name: "Bob <b>", Email: "Bob@Example.com"}, nil, nil},
		{"no full name", identity.NewPerson{Username: "bob", Email: "bob@example.com"}, nil, nil},
		{"the username is taken", identity.NewPerson{Username: "ann", Email: "x@example.com"}, nil, identity.ErrTaken},
		{"the email is taken", identity.NewPerson{Username: "bob", Email: "ANN@example.com"}, nil, identity.ErrTaken},
		{"kept otherwise", identity.NewPerson{Username: "bob", Email: "bob@example.com"}, func(f *fakeThunderPeople) { f.ignore = true }, reconcile.ErrProviderNotReady},
		{"down", identity.NewPerson{Username: "bob", Email: "bob@example.com"}, func(f *fakeThunderPeople) { f.fail = "/users" }, reconcile.ErrProviderNotReady},
	} {
		f := newFakePeople()
		if c.set != nil {
			c.set(f)
		}
		got, err := peopleDirectory(t, f).AddPerson(t.Context(), c.p)
		if !errors.Is(err, c.want) || (err == nil) != (c.want == nil) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
		if err == nil && !reflect.DeepEqual(got, identity.Person{ID: got.ID, Username: c.p.Username, Name: c.p.Name, Email: strings.ToLower(c.p.Email)}) {
			t.Errorf("%s: %+v", c.name, got)
		}
		if c.name == "kept otherwise" && got.ID == "" {
			t.Error("a person who was made has no ID in the answer")
		}
	}
}

func TestPasswordLink(t *testing.T) {
	f := newFakePeople()
	d := peopleDirectory(t, f)
	before := time.Now()
	l, err := d.PasswordLink(t.Context(), "u-ann")
	if err != nil || !strings.Contains(l.URL, "inviteToken=secret") || l.Expires.Before(before.Add(linkLifetime*time.Second)) || l.Expires.After(time.Now().Add(linkLifetime*time.Second)) {
		t.Fatalf("%v, %v", l.Expires, err)
	}
	first := f.people["u-ann"].attr(linkStamp)
	if _, err := d.PasswordLink(t.Context(), "u-ann"); err != nil {
		t.Fatal(err)
	}
	if p := f.people["u-ann"]; p.attr(linkStamp) == first || p.attr("mobile_number") != "1" || p.attr("name") != "Ann Lee" || p.Type != "Person" {
		t.Errorf("after a second link: %+v", p)
	}
	if _, err := d.PasswordLink(t.Context(), "u-gone"); !errors.Is(err, identity.ErrUnknownSubject) {
		t.Errorf("for nobody: %v", err)
	}
	f.ignore = true // the stamp isn't kept
	if l, err := d.PasswordLink(t.Context(), "u-ann"); !errors.Is(err, reconcile.ErrProviderNotReady) || l.URL != "" {
		t.Errorf("without its stamp: %v", err)
	}
	// Whoever waits for another change gives up with their request.
	d.editing <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := d.PasswordLink(ctx, "u-ann"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestStampSignIns(t *testing.T) {
	f := newFakePeople()
	d := peopleDirectory(t, f)
	for i, changed := range []bool{true, false} {
		if got, err := d.StampSignIns(t.Context(), "u-ann", "s1"); err != nil || got != changed {
			t.Errorf("time %d: %v, %v", i+1, got, err)
		}
	}
	if p := f.people["u-ann"]; p.attr(signInStamp) != "s1" || p.attr("mobile_number") != "1" || p.Type != "Person" || len(f.writes) != 1 {
		t.Errorf("stamped: %+v, writes %q", p, f.writes)
	}
	// A link made since leaves it, and the other way round.
	if _, err := d.PasswordLink(t.Context(), "u-ann"); err != nil || f.people["u-ann"].attr(signInStamp) != "s1" {
		t.Errorf("after a link: %v", err)
	}
	if _, err := d.StampSignIns(t.Context(), "u-gone", "s1"); !errors.Is(err, identity.ErrUnknownSubject) {
		t.Errorf("for nobody: %v", err)
	}
	f.ignore = true
	if _, err := d.StampSignIns(t.Context(), "u-ann", "s2"); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("not kept: %v", err)
	}
}

func TestEndSignInsAndRemovePerson(t *testing.T) {
	f := newFakePeople()
	d := peopleDirectory(t, f)
	if err := d.EndSignIns(t.Context(), "u-ann"); err != nil || !slices.Equal(f.writes, []string{"flow f-out u-ann"}) {
		t.Errorf("end sign-ins: %v, %q", err, f.writes)
	}
	if err := d.EndSignIns(t.Context(), "u-gone"); !errors.Is(err, identity.ErrUnknownSubject) {
		t.Errorf("end nobody's: %v", err)
	}
	f.noFlows = true
	if err := d.EndSignIns(t.Context(), "u-ann"); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("without the flow: %v", err)
	}
	f.ignore = true
	if err := d.RemovePerson(t.Context(), "u-ann"); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("still there: %v", err)
	}
	f.ignore = false
	for range 2 {
		if err := d.RemovePerson(t.Context(), "u-ann"); err != nil {
			t.Errorf("remove: %v", err)
		}
	}
	f.fail = "/users"
	if err := d.RemovePerson(t.Context(), "u-root"); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("down: %v", err)
	}
}

func TestSetOwnPassword(t *testing.T) {
	d := peopleDirectory(t, newFakePeople())
	for token, want := range map[string]error{"ann-token": nil, "weak": identity.ErrInvalidEntry, "old": identity.ErrInvalidCredential, "": identity.ErrInvalidCredential} {
		err := d.SetOwnPassword(t.Context(), token, []byte("Hidden#Password1"))
		if !errors.Is(err, want) || (err == nil) != (want == nil) || err != nil && strings.Contains(err.Error(), "Hidden") {
			t.Errorf("%q: %v, want %v", token, err, want)
		}
	}
}

func TestGroups(t *testing.T) {
	f := newFakePeople()
	d := peopleDirectory(t, f)
	ctx := t.Context()
	rd := identity.Group{ID: "g-rd", Name: "R & D", Description: "it's"}
	if got, err := d.ListGroups(ctx, "& d", identity.Page{}); err != nil || !reflect.DeepEqual(got, identity.Listed[identity.Group]{Items: []identity.Group{rd}, Total: 1}) {
		t.Errorf("search: %+v, %v", got, err)
	}
	if got, err := d.GroupsOfPerson(ctx, "u-ann"); err != nil || !reflect.DeepEqual(got, []identity.Group{rd}) {
		t.Errorf("Ann's: %+v, %v", got, err)
	}
	if _, err := d.GroupsOfPerson(ctx, "u-gone"); !errors.Is(err, identity.ErrUnknownSubject) {
		t.Errorf("nobody's: %v", err)
	}
	got, err := d.GroupMembers(ctx, "g-rd", identity.Page{Limit: 1})
	if want := (identity.Listed[identity.DirectoryEntry]{Items: []identity.DirectoryEntry{{ID: "u-ann", Name: "ann"}}, Total: 2}); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("members: %+v, %v", got, err)
	}

	g, err := d.AddGroup(ctx, "<ops> & co", "it's \"ours\"")
	if err != nil || g.Name != "<ops> & co" || g.Description != "it's \"ours\"" {
		t.Fatalf("add: %+v, %v", g, err)
	}
	if _, err := d.AddGroup(ctx, "<ops> & co", ""); !errors.Is(err, identity.ErrTaken) {
		t.Errorf("the same name: %v", err)
	}
	if _, err := d.AddGroup(ctx, "", ""); !errors.Is(err, identity.ErrInvalidEntry) {
		t.Errorf("no name: %v", err)
	}
	if g, err := d.DescribeGroup(ctx, g.ID, "new"); err != nil || g.Name != "<ops> & co" || g.Description != "new" {
		t.Errorf("describe: %+v, %v", g, err)
	}
	if _, err := d.DescribeGroup(ctx, "g-rd", "new"); err != nil || f.groups["g-rd"].OUID != "ou-research" || f.groups[g.ID].OUID != defaultOUID {
		t.Errorf("a group moved to another unit: %+v, %v", f.groups, err)
	}
	// Each change is made once, however often it's asked for.
	f.writes = nil
	for _, do := range []func(context.Context, string, string) error{d.AddMember, d.AddMember, d.RemoveMember, d.RemoveMember} {
		if err := do(ctx, g.ID, "u-ann"); err != nil {
			t.Error(err)
		}
	}
	if len(f.writes) != 2 {
		t.Errorf("writes = %q", f.writes)
	}
	if err := d.AddMember(ctx, g.ID, "u-gone"); !errors.Is(err, identity.ErrUnknownSubject) {
		t.Errorf("add nobody: %v", err)
	}
	if err := d.AddMember(ctx, "g-gone", "u-ann"); !errors.Is(err, identity.ErrUnknownGroup) {
		t.Errorf("add to no group: %v", err)
	}
	f.ignore = true
	for what, err := range map[string]error{"add": d.AddMember(ctx, g.ID, "u-ann"), "remove": d.RemoveMember(ctx, "g-rd", "u-ann"), "delete": d.RemoveGroup(ctx, g.ID)} {
		if !errors.Is(err, reconcile.ErrProviderNotReady) {
			t.Errorf("%s that changed nothing: %v", what, err)
		}
	}
	f.ignore = false
	for range 2 {
		if err := d.RemoveGroup(ctx, g.ID); err != nil {
			t.Errorf("delete: %v", err)
		}
	}
}

func TestProviderManaged(t *testing.T) {
	f := newFakePeople()
	d := peopleDirectory(t, f)
	ctx := t.Context()
	groups, err := d.ListGroups(ctx, "", identity.Page{})
	marked := map[string]bool{}
	for _, g := range groups.Items {
		marked[g.ID] = g.ProviderManaged
	}
	if want := map[string]bool{"g-admins": true, "g-inner": true, "g-rd": false}; err != nil || !maps.Equal(marked, want) {
		t.Errorf("groups %v, %v, want %v", marked, err, want)
	}
	for id, want := range map[string]bool{"u-root": true, "u-ann": false, "u-admin": false /* seen from their group */} {
		if p, err := d.GetPerson(ctx, id); err != nil || p.ProviderManaged != want {
			t.Errorf("%s: %+v, %v", id, p, err)
		}
	}
	// Given a role a moment ago, a group is refused and a person is marked,
	// whatever was kept.
	f.roles["role-new"] = []memberDoc{{ID: "g-rd", Type: "group"}, {ID: "u-ann", Type: "user"}}
	if p, err := d.GetPerson(ctx, "u-ann"); err != nil || !p.ProviderManaged {
		t.Errorf("Ann with a role: %+v, %v", p, err)
	}
	f.writes = nil
	_, describe := d.DescribeGroup(ctx, "g-admins", "mine")
	for what, err := range map[string]error{
		"add": d.AddMember(ctx, "g-rd", "u-admin"), "remove": d.RemoveMember(ctx, "g-inner", "u-ann"),
		"delete": d.RemoveGroup(ctx, "g-admins"), "describe": describe,
	} {
		if !errors.Is(err, identity.ErrProviderManaged) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Not knowing who controls ThunderID is no answer.
	f.fail = "/roles"
	if err := d.AddMember(ctx, "g-rd", "u-admin"); !errors.Is(err, reconcile.ErrProviderNotReady) {
		t.Errorf("without the roles: %v", err)
	}
	if len(f.writes) != 0 {
		t.Errorf("writes = %q", f.writes)
	}
}
