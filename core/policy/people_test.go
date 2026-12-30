package policy_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

var personActions = []string{policy.ActionPeopleDelete, policy.ActionPeoplePasswordLink, policy.ActionPeopleBlock, policy.ActionPeopleUnblock, policy.ActionPeopleSignOut}

// peopleChanges is every change to people and groups.
var peopleChanges = slices.Concat(personActions, []string{policy.ActionPeopleWrite,
	policy.ActionGroupsWrite, policy.ActionGroupsDelete, policy.ActionGroupMembersWrite, policy.ActionGroupMembersDelete})

func someone(id string, groups ...string) policy.Principal {
	return policy.Principal{Type: resource.PrincipalPerson, ID: id, Groups: groups}
}

// peopleWorld has one holder of each role at "/", and two groups with roles.
func peopleWorld(t *testing.T) *world {
	w := newWorld(t)
	for id, role := range map[string]string{
		"owner": policy.OwnerRoleID, "users": policy.UserAdministratorRoleID, "groups": policy.GroupsAdministratorRoleID,
		"contributor": policy.ContributorRoleID, "reader": policy.ReaderRoleID, "logs": policy.LogReaderRoleID,
		"access": policy.UserAccessAdministratorRoleID, "rbac": policy.RBACAdministratorRoleID,
	} {
		w.grant(someone(id), role, resource.RootScope, nil)
	}
	w.grantGroup("g-owners", policy.OwnerRoleID, resource.RootScope)
	w.grantGroup("g-devs", policy.ContributorRoleID, projA)
	return w
}

func TestWhoManagesPeopleAndGroups(t *testing.T) {
	w := peopleWorld(t)
	people := []string{policy.ActionPeopleRead, policy.ActionPeopleWrite, policy.ActionPeopleDelete, policy.ActionPeoplePasswordLink,
		policy.ActionPeopleBlock, policy.ActionPeopleUnblock, policy.ActionPeopleSignOut}
	groups := []string{policy.ActionGroupsRead, policy.ActionGroupsWrite, policy.ActionGroupsDelete, policy.ActionGroupMembersWrite, policy.ActionGroupMembersDelete}
	reads := []string{policy.ActionPeopleRead, policy.ActionGroupsRead}
	for id, may := range map[string][]string{
		"owner":  slices.Concat(people, groups),
		"users":  append(slices.Clone(people), policy.ActionGroupsRead),
		"groups": append(slices.Clone(groups), policy.ActionPeopleRead),
		// They choose whom to give roles to from the same directory.
		"access": reads, "rbac": reads,
		"contributor": nil, "reader": nil, "logs": nil, "nobody": nil,
	} {
		for _, a := range slices.Concat(people, groups) {
			w.expect(check{someone(id), a, false, resource.RootScope, slices.Contains(may, a)})
		}
	}
	// Neither role gives roles, or touches anything else.
	for _, id := range []string{"users", "groups"} {
		w.expect(check{someone(id), policy.ActionRoleAssignmentsWrite, false, resource.RootScope, false},
			check{someone(id), "serendip/projects/read", false, projA, false})
	}
}

// Criterion 11: whatever their roles, an agent, an assistant and an
// investigation change nothing here. Reading stays theirs.
func TestPeopleAndGroupsArePersonOnly(t *testing.T) {
	w := peopleWorld(t)
	w.grantAgent(agent.ID, "owner", policy.OwnerRoleID, resource.RootScope)
	assistant := someone("owner")
	assistant.Via = "serendip-mcp"
	run := someone("owner")
	run.Run = &policy.Run{Investigation: "i"}
	for name, p := range map[string]policy.Principal{"an agent": agent, "an assistant": assistant, "an investigation": run} {
		perms, err := w.engine.EffectivePermissions(w.ctx, p, resource.RootScope)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range peopleChanges {
			if w.allowed(p, a, false, resource.RootScope) || policy.Allows(perms, policy.Action{Name: a}) {
				t.Errorf("%s may %s", name, a)
			}
		}
		if !w.allowed(p, policy.ActionPeopleRead, false, resource.RootScope) {
			t.Errorf("%s with Owner can't read people", name)
		}
		for _, a := range personActions {
			if err := w.engine.CheckManagePerson(w.ctx, p, a, policy.Target{ID: "nobody"}); !errors.Is(err, policy.ErrForbidden) {
				t.Errorf("%s, %s: %v, want ErrForbidden", name, a, err)
			}
		}
		if err := w.engine.CheckJoinGroup(w.ctx, p, "nobody", []string{"g-empty"}); !errors.Is(err, policy.ErrForbidden) {
			t.Errorf("%s adds to a group: %v, want ErrForbidden", name, err)
		}
	}
}

func TestPeopleRolesOnlyAtRoot(t *testing.T) {
	w := peopleWorld(t)
	for _, role := range []string{policy.UserAdministratorRoleID, policy.GroupsAdministratorRoleID} {
		spec := resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: "nobody"}, RoleDefinitionID: role, Scope: resource.RootScope}
		if err := w.engine.CheckAssign(w.ctx, someone("owner"), spec); err != nil {
			t.Errorf("at /: %v", err)
		}
		spec.Scope = projA
		if err := w.engine.CheckAssign(w.ctx, someone("owner"), spec); !errors.Is(err, policy.ErrNotAssignable) {
			t.Errorf("at a Project: %v, want ErrNotAssignable", err)
		}
	}
}

// Criterion 9, the first half.
func TestCheckManagePerson(t *testing.T) {
	w := peopleWorld(t)
	w.grant(someone("proj-owner"), policy.OwnerRoleID, projB, nil)
	w.grant(someone("delegate"), policy.RBACAdministratorRoleID, projA, &resource.Delegation{
		RoleDefinitionIDs: []string{policy.ReaderRoleID}, PrincipalTypes: []resource.PrincipalType{resource.PrincipalPerson}})
	w.grant(someone("custom"), w.customRole(resource.RoleDefinitionSpec{RoleName: "adds members", AssignableScopes: []resource.Scope{resource.RootScope},
		Permissions: []resource.Permission{{Actions: []string{policy.ActionGroupMembersWrite}}}}), resource.RootScope, nil)

	for name, tt := range map[string]struct {
		target    policy.Target
		protected bool
	}{
		"someone with no role":               {policy.Target{ID: "nobody"}, false},
		"a Reader":                           {policy.Target{ID: "reader"}, false},
		"a Contributor":                      {policy.Target{ID: "contributor"}, false},
		"a Contributor through a group":      {policy.Target{ID: "dev", Groups: []string{"g-devs"}}, false},
		"an Owner":                           {policy.Target{ID: "owner"}, true},
		"an Owner through a group":           {policy.Target{ID: "quiet", Groups: []string{"g-devs", "g-owners"}}, true},
		"an Owner of one Project":            {policy.Target{ID: "proj-owner"}, true},
		"a User Access Administrator":        {policy.Target{ID: "access"}, true},
		"someone who gives roles, limited":   {policy.Target{ID: "delegate"}, true},
		"a Groups Administrator":             {policy.Target{ID: "groups"}, true},
		"a custom role that adds members":    {policy.Target{ID: "custom"}, true},
		"someone whose groups can't be read": {policy.Target{ID: "nobody", GroupsUnknown: true}, true},
		"someone who controls the provider":  {policy.Target{ID: "nobody", ProviderManaged: true}, true},
	} {
		for _, action := range personActions {
			for caller, want := range map[string]bool{"users": !tt.protected, "boss": true, "groups": false, "access": false, "contributor": false, "nobody-2": false} {
				p := someone(caller)
				if caller == "boss" {
					p.Groups = []string{"g-owners"} // an Owner through a group is one
				}
				err := w.engine.CheckManagePerson(w.ctx, p, action, tt.target)
				if want && err != nil || !want && !errors.Is(err, policy.ErrForbidden) {
					t.Errorf("%s, %s, %s: %v, want allowed=%v", caller, action, name, err, want)
				}
			}
		}
	}

	// Nobody blocks, removes or makes a password link for themselves, an Owner included.
	for _, a := range personActions {
		err := w.engine.CheckManagePerson(w.ctx, someone("owner"), a, policy.Target{ID: "owner"})
		self := a == policy.ActionPeopleBlock || a == policy.ActionPeopleDelete || a == policy.ActionPeoplePasswordLink
		if self != errors.Is(err, policy.ErrForbidden) || !self && err != nil {
			t.Errorf("an Owner, %s, themselves: %v", a, err)
		}
	}
	// A caller whose own groups can't be read isn't taken for an Owner.
	lost := someone("users")
	lost.GroupsUnknown = true
	if err := w.engine.CheckManagePerson(w.ctx, lost, policy.ActionPeopleBlock, policy.Target{ID: "owner"}); !errors.Is(err, policy.ErrForbidden) {
		t.Errorf("a caller with unknown groups: %v", err)
	}
	if err := w.engine.CheckManagePerson(w.ctx, someone("owner"), policy.ActionPeopleRead, policy.Target{ID: "nobody"}); err == nil {
		t.Error("an action that isn't done to a person passed")
	}
}

// Criterion 9, the second half.
func TestCheckJoinGroup(t *testing.T) {
	w := peopleWorld(t)
	// Groups Administrators who may also give some roles.
	limited := &resource.Delegation{RoleDefinitionIDs: []string{policy.ContributorRoleID}, PrincipalTypes: []resource.PrincipalType{resource.PrincipalPerson}}
	w.grant(someone("limited"), policy.GroupsAdministratorRoleID, resource.RootScope, nil)
	w.grant(someone("limited"), policy.RBACAdministratorRoleID, projA, limited)
	w.grant(someone("full"), policy.GroupsAdministratorRoleID, resource.RootScope, nil)
	w.grant(someone("full"), policy.UserAccessAdministratorRoleID, resource.RootScope, nil)
	w.grantGroup("g-mixed", policy.ContributorRoleID, projA)
	w.grantGroup("g-mixed", policy.ReaderRoleID, projB)
	w.grantGroup("g-dangling", "0190d1c0-9999-7000-8000-000000000001", resource.RootScope)

	for _, tt := range []struct {
		name, caller, person string
		reaches              []string
		want                 bool
	}{
		{"a group with no roles", "groups", "nobody", []string{"g-empty"}, true},
		{"themselves, to a group with no roles", "groups", "groups", []string{"g-empty"}, true},
		{"a role that's gone", "groups", "nobody", []string{"g-dangling"}, true},
		{"a group with a role", "groups", "nobody", []string{"g-devs"}, false},
		{"themselves, to the Owners", "groups", "groups", []string{"g-owners"}, false},
		{"a group inside the Owners", "groups", "nobody", []string{"g-empty", "g-owners"}, false},
		{"a role they may give", "limited", "nobody", []string{"g-devs"}, true},
		{"themselves, through a delegation", "limited", "limited", []string{"g-devs"}, false},
		{"one role they may give and one not", "limited", "nobody", []string{"g-mixed"}, false},
		{"anyone, by who gives any role", "full", "nobody", []string{"g-owners"}, true},
		{"anyone, by an Owner", "owner", "nobody", []string{"g-owners", "g-mixed"}, true},
		{"by who gives roles and doesn't manage groups", "access", "nobody", []string{"g-empty"}, false},
		{"by a User Administrator", "users", "nobody", []string{"g-empty"}, false},
	} {
		err := w.engine.CheckJoinGroup(w.ctx, someone(tt.caller), tt.person, tt.reaches)
		if tt.want && err != nil || !tt.want && !errors.Is(err, policy.ErrForbidden) {
			t.Errorf("%s: %v, want allowed=%v", tt.name, err, tt.want)
		}
	}
	err := w.engine.CheckJoinGroup(w.ctx, someone("groups"), "nobody", []string{"g-owners"})
	if err == nil || !strings.Contains(err.Error(), "brings Owner at /") {
		t.Errorf("the refusal doesn't name the role: %v", err)
	}
	if err := w.engine.CheckJoinGroup(w.ctx, someone("owner"), "nobody", nil); err == nil {
		t.Error("joining no group passed")
	}
}

// Leaving or deleting a group takes what removing its roles would.
func TestCheckLeaveAndDeleteGroup(t *testing.T) {
	w := peopleWorld(t)
	for id, types := range map[string][]resource.PrincipalType{"for-people": {resource.PrincipalPerson}, "for-groups": {resource.PrincipalGroup}} {
		w.grant(someone(id), policy.GroupsAdministratorRoleID, resource.RootScope, nil)
		w.grant(someone(id), policy.RBACAdministratorRoleID, projA, &resource.Delegation{RoleDefinitionIDs: []string{policy.ContributorRoleID}, PrincipalTypes: types})
	}
	assistant := someone("owner")
	assistant.Via = "serendip-mcp"
	for _, tt := range []struct {
		name          string
		caller        policy.Principal
		reaches       []string
		leave, remove bool
	}{
		{"a group with no roles", someone("groups"), []string{"g-empty"}, true, true},
		{"the Owners", someone("groups"), []string{"g-owners"}, false, false},
		{"a group inside the Owners", someone("groups"), []string{"g-empty", "g-owners"}, false, false},
		{"by an Owner", someone("owner"), []string{"g-owners"}, true, true},
		{"by an Owner's assistant", assistant, []string{"g-empty"}, false, false},
		{"by who removes roles and doesn't manage groups", someone("access"), []string{"g-empty"}, false, false},
		{"by who may remove it from people", someone("for-people"), []string{"g-devs"}, true, false},
		{"by who may remove it from groups", someone("for-groups"), []string{"g-devs"}, false, true},
	} {
		if err := w.engine.CheckLeaveGroup(w.ctx, tt.caller, "ann", tt.reaches); tt.leave && err != nil || !tt.leave && !errors.Is(err, policy.ErrForbidden) {
			t.Errorf("leaving, %s: %v, want allowed=%v", tt.name, err, tt.leave)
		}
		if err := w.engine.CheckDeleteGroup(w.ctx, tt.caller, tt.reaches); tt.remove && err != nil || !tt.remove && !errors.Is(err, policy.ErrForbidden) {
			t.Errorf("deleting, %s: %v, want allowed=%v", tt.name, err, tt.remove)
		}
	}
}

// directory is a fake OwnerPeople.
type directory struct {
	members map[string][]string
	out     []string // blocked, or gone
	down    bool
}

var errDown = errors.New("the directory doesn't answer")

func (d directory) DirectMembers(_ context.Context, group string) ([]string, error) {
	if d.down {
		return nil, errDown
	}
	return d.members[group], nil
}

func (d directory) CanSignIn(_ context.Context, person string) (bool, error) {
	return !slices.Contains(d.out, person), nil
}

// Criterion 10.
func TestCheckOwnersRemain(t *testing.T) {
	ann := policy.Target{ID: "ann"}
	annIn := func(groups ...string) *policy.Target { return &policy.Target{ID: "ann", Groups: groups} }
	for _, tt := range []struct {
		name    string
		people  []string // Owners themselves
		groups  []string // groups with Owner
		key     bool     // an API key with Owner too
		dir     directory
		loss    policy.Loss
		of      string // the principal whose assignment is lost
		wantErr error
	}{
		{name: "the only Owner blocked", people: []string{"ann"}, loss: policy.Loss{Person: &ann}, wantErr: policy.ErrLastOwner},
		{name: "one of two", people: []string{"ann", "bob"}, loss: policy.Loss{Person: &ann}},
		{name: "the other is blocked", people: []string{"ann", "bob"}, dir: directory{out: []string{"bob"}}, loss: policy.Loss{Person: &ann}, wantErr: policy.ErrLastOwner},
		{name: "an API key isn't a person", people: []string{"ann"}, key: true, loss: policy.Loss{Person: &ann}, wantErr: policy.ErrLastOwner},
		{name: "an empty group is nobody", people: []string{"ann"}, groups: []string{"g"}, loss: policy.Loss{Person: &ann}, wantErr: policy.ErrLastOwner},
		{name: "a group with only them", people: []string{"ann"}, groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"ann"}}},
			loss: policy.Loss{Person: annIn("g")}, wantErr: policy.ErrLastOwner},
		{name: "a group with another", people: []string{"ann"}, groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"ann", "bob"}}}, loss: policy.Loss{Person: &ann}},
		{name: "a group with a blocked one", people: []string{"ann"}, groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"bob"}}, out: []string{"bob"}},
			loss: policy.Loss{Person: &ann}, wantErr: policy.ErrLastOwner},
		{name: "someone who's no Owner", people: []string{"bob"}, dir: directory{out: []string{"bob"}}, loss: policy.Loss{Person: &ann}},
		{name: "no person is Owner to begin with", key: true, loss: policy.Loss{Person: &ann}},

		{name: "the last in the group leaves", groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"ann"}}},
			loss: policy.Loss{Person: annIn("g"), Group: "g"}, wantErr: policy.ErrLastOwner},
		{name: "leaves a group inside the Owners", groups: []string{"g"}, loss: policy.Loss{Person: annIn("in", "g"), Group: "in"}, wantErr: policy.ErrLastOwner},
		{name: "one of two leaves", groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"ann", "bob"}}}, loss: policy.Loss{Person: annIn("g"), Group: "g"}},
		{name: "leaves, and is Owner themselves", people: []string{"ann"}, groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"ann"}}},
			loss: policy.Loss{Person: annIn("g"), Group: "g"}},
		{name: "leaves one of two Owner groups", groups: []string{"g", "h"}, dir: directory{members: map[string][]string{"g": {"ann"}, "h": {"ann"}}},
			loss: policy.Loss{Person: annIn("g", "h"), Group: "g"}},
		{name: "leaves another group", groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"ann"}}}, loss: policy.Loss{Person: annIn("g", "devs"), Group: "devs"}},

		{name: "the Owners' group deleted", groups: []string{"g"}, dir: directory{members: map[string][]string{"g": {"ann"}}}, loss: policy.Loss{Group: "g"}, wantErr: policy.ErrLastOwner},
		{name: "a group inside it deleted", groups: []string{"g"}, loss: policy.Loss{Group: "in", Around: []string{"g"}}, wantErr: policy.ErrLastOwner},
		{name: "another group deleted", groups: []string{"g"}, loss: policy.Loss{Group: "devs"}},
		{name: "deleted beside an Owner", people: []string{"bob"}, groups: []string{"g"}, loss: policy.Loss{Group: "g"}},

		{name: "the assignment, beside an empty group", people: []string{"ann"}, groups: []string{"g"}, of: "ann", wantErr: policy.ErrLastOwner},
		{name: "the assignment, beside a person", people: []string{"ann", "bob"}, of: "ann"},
		{name: "the empty group's assignment", people: []string{"ann"}, groups: []string{"g"}, of: "g"},

		{name: "the directory is down", people: []string{"ann"}, groups: []string{"g"}, dir: directory{down: true}, loss: policy.Loss{Person: &ann}, wantErr: errDown},
		{name: "down, and not needed", people: []string{"ann", "bob"}, groups: []string{"g"}, dir: directory{down: true}, loss: policy.Loss{Person: &ann}},
		{name: "their groups can't be read", groups: []string{"g"}, loss: policy.Loss{Person: &policy.Target{ID: "ann", GroupsUnknown: true}}, wantErr: policy.ErrLastOwner},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			ids := map[string]string{}
			for _, p := range tt.people {
				ids[p] = w.grant(someone(p), policy.OwnerRoleID, resource.RootScope, nil)
			}
			for _, g := range tt.groups {
				ids[g] = w.grant(policy.Principal{Type: resource.PrincipalGroup, ID: g}, policy.OwnerRoleID, resource.RootScope, nil)
			}
			if tt.key {
				w.grant(policy.Principal{Type: resource.PrincipalAPIKey, ID: "ci"}, policy.OwnerRoleID, resource.RootScope, nil)
			}
			// Neither an Owner elsewhere nor another role at "/" is one.
			w.grant(someone("carl"), policy.OwnerRoleID, projA, nil)
			w.grant(someone("carl"), policy.ContributorRoleID, resource.RootScope, nil)
			if tt.of != "" {
				tt.loss.Assignment = ids[tt.of]
			}
			if err := w.engine.CheckOwnersRemain(w.ctx, tt.loss, tt.dir); !errors.Is(err, tt.wantErr) || tt.wantErr == nil && err != nil {
				t.Errorf("%v, want %v", err, tt.wantErr)
			}
		})
	}
	w := newWorld(t)
	for _, l := range []policy.Loss{{}, {Person: &ann, Assignment: "x"}, {Group: "g", Assignment: "x"}} {
		if err := w.engine.CheckOwnersRemain(w.ctx, l, directory{}); err == nil {
			t.Errorf("%+v passed", l)
		}
	}
}
