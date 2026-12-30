package sqlite_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func TestMoveGroupAssignments(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "system:group-ids")
	_, db := newTestStoreAndDB(t)
	s := sqlite.NewStore[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus](db, resource.KindRoleAssignment)
	give := func(typ resource.PrincipalType, id string) string {
		t.Helper()
		a, err := s.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: "x"},
			Spec: resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: typ, ID: id}, RoleDefinitionID: "r", Scope: resource.RootScope}})
		if err != nil {
			t.Fatal(err)
		}
		return a.Metadata.ID
	}
	byName, byID, gone, person := give(resource.PrincipalGroup, "eng"), give(resource.PrincipalGroup, "g-2"), give(resource.PrincipalGroup, "old"), give(resource.PrincipalPerson, "eng")
	seen := sqlite.NewPrincipalRegistry(db)
	if err := seen.Seen(ctx, sqlite.KnownPrincipal{Type: resource.PrincipalPerson, ID: "ann", DisplayName: "ann", Groups: []string{"eng", "old"}}); err != nil {
		t.Fatal(err)
	}
	groups := map[string]string{"eng": "g-1", "g-1": "g-1", "ops": "g-2", "g-2": "g-2"}
	names := map[string]string{"g-1": "eng", "g-2": "ops"}
	find := func(n string) (string, string, bool) { id, ok := groups[n]; return id, names[id], ok }

	if done, err := sqlite.GroupIDsMoved(ctx, db); err != nil || done {
		t.Fatalf("moved before it ran: %v, %v", done, err)
	}
	res, err := sqlite.MoveGroupAssignments(ctx, db, nil, find)
	if err != nil || res.Moved != 1 || !reflect.DeepEqual(res.Missing, []string{gone + " (old)"}) {
		t.Fatalf("MoveGroupAssignments = %+v, %v", res, err)
	}
	// The name of the one that was missing is a group again: nothing for it.
	groups["old"] = "g-9"
	if res, err := sqlite.MoveGroupAssignments(ctx, db, nil, find); err != nil || res.Moved != 0 || len(res.Missing) != 0 {
		t.Errorf("a second run = %+v, %v; want nothing", res, err)
	}
	if done, err := sqlite.GroupIDsMoved(ctx, db); err != nil || !done {
		t.Errorf("not marked: %v, %v", done, err)
	}
	for id, want := range map[string]string{byName: "g-1", byID: "g-2", gone: "old", person: "eng"} {
		a, err := s.Get(ctx, id)
		if err != nil || a.Spec.Principal.ID != want {
			t.Errorf("%s names %q, %v; want %q", id, a.Spec.Principal.ID, err, want)
		}
		c := a.Status.Conditions
		if (id == gone) != (len(c) == 1 && c[0].Type == resource.ConditionPrincipalFound && c[0].Status == resource.ConditionFalse && strings.Contains(c[0].Message, `"old"`)) {
			t.Errorf("%s has conditions %+v", id, c)
		}
	}
	var updates int
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE actor = 'system:group-ids' AND before IS NOT NULL`).Scan(&updates); err != nil || updates != 2 {
		t.Errorf("%d audit rows, %v; want one for each of the 2 changed", updates, err)
	}
	people, err := seen.List(ctx, resource.PrincipalPerson)
	if err != nil || len(people) != 1 || !reflect.DeepEqual(people[0].Groups, []string{"g-1"}) {
		t.Errorf("people seen = %+v, %v", people, err)
	}
	known, err := seen.List(ctx, resource.PrincipalGroup)
	got := map[string]string{}
	for _, g := range known {
		got[g.ID] = g.DisplayName
	}
	if err != nil || !reflect.DeepEqual(got, names) {
		t.Errorf("groups seen = %v, %v; want %v", got, err, names)
	}
	if as, err := s.List(ctx, store.ListOptions{}); err != nil || len(as) != 4 {
		t.Errorf("%d assignments, %v", len(as), err)
	}
}
