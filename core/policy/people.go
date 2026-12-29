package policy

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Managing people is no way to gain access (specs/040 plan decision 6). A
// role says who may manage people and groups; the checks here say whom, and
// into which groups. Each is made under LockAssignments, held until the write
// is done, so nobody's roles change in between.
//
// They compare group IDs with role assignments. While assignments may still
// name groups (identity.Memberships' IsByID is false on an install with a
// directory), they'd miss every group's roles: callers refuse all changes to
// people and groups until then.

// Target is the person something is done to, as the identity provider has
// them now.
type Target struct {
	ID string
	// Groups are the IDs of all the groups whose roles reach them, those
	// around their own groups included: GroupReach of each of GroupsOfPerson,
	// since GroupsOf may be a minute old.
	Groups []string
	// GroupsUnknown is set when the provider couldn't say.
	GroupsUnknown bool
	// ProviderManaged is set when they, or a group of theirs, control the
	// identity provider itself.
	ProviderManaged bool
}

func (t Target) principal() Principal {
	return Principal{Type: resource.PrincipalPerson, ID: t.ID, Groups: t.Groups, GroupsUnknown: t.GroupsUnknown}
}

// managePersonActions are what CheckManagePerson decides.
var managePersonActions = []string{ActionPeopleDelete, ActionPeoplePasswordLink, ActionPeopleBlock, ActionPeopleUnblock, ActionPeopleSignOut}

// managingActions are what makes someone a manager of access or of people.
var managingActions = slices.Concat(accessManagementActions,
	[]string{ActionPeopleWrite, ActionGroupsWrite, ActionGroupsDelete, ActionGroupMembersWrite, ActionGroupMembersDelete},
	managePersonActions)

// CheckManagePerson decides whether caller may do action to target: they need
// the action at "/", and must be an Owner there if target can manage access
// or people anywhere, or controls the identity provider. What can't be known
// counts as if they did. Nobody blocks or removes themselves, nor makes
// themselves a password link: whoever held only their sign-in could then choose
// a password, and with it pass for them wherever it's asked for again. For a
// block or a removal, CheckOwnersRemain comes next.
func (e *Engine) CheckManagePerson(ctx context.Context, caller Principal, action string, target Target) error {
	if !slices.Contains(managePersonActions, action) {
		return fmt.Errorf("policy: %s isn't something done to a person", action)
	}
	if err := e.require(ctx, caller, action); err != nil {
		return err
	}
	if caller.Type == resource.PrincipalPerson && caller.ID == target.ID {
		switch action {
		case ActionPeopleBlock, ActionPeopleDelete:
			return fmt.Errorf("%w: you can't block or remove yourself", ErrForbidden)
		case ActionPeoplePasswordLink:
			return fmt.Errorf("%w: you can't make yourself a password link; change your password on your account's page, or with serendip account password", ErrForbidden)
		}
	}
	protected := target.ProviderManaged || target.GroupsUnknown
	for _, a := range managingActions {
		if protected {
			break
		}
		var err error
		if protected, err = e.GrantedAnywhere(ctx, target.principal(), Action{Name: a}); err != nil {
			return err
		}
	}
	if !protected {
		return nil
	}
	owner, err := e.IsRootOwner(ctx, caller)
	if err != nil || owner {
		return err
	}
	if target.GroupsUnknown {
		return fmt.Errorf("%w: this person's groups can't be read now, so only an Owner at \"/\" can do this", ErrForbidden)
	}
	return fmt.Errorf("%w: this person can manage access or people, so only an Owner at \"/\" can do this", ErrForbidden)
}

// CheckJoinGroup decides whether caller may put person in a group. reaches
// names the group and every group around it (identity.GroupManager's
// GroupReach): joining brings the roles of them all, so the caller must be
// able to give each one to that person. A group that controls the identity
// provider is refused by the provider's GroupManager, whoever asks.
func (e *Engine) CheckJoinGroup(ctx context.Context, caller Principal, person string, reaches []string) error {
	return e.checkGroupChange(ctx, caller, ActionGroupMembersWrite, person, reaches)
}

// CheckLeaveGroup decides whether caller may take person out of a group:
// that takes the same roles away, so the caller must be able to remove each.
// Otherwise a Groups Administrator could take an Owner's role, and a User
// Administrator then reset their password. CheckOwnersRemain comes next.
func (e *Engine) CheckLeaveGroup(ctx context.Context, caller Principal, person string, reaches []string) error {
	return e.checkGroupChange(ctx, caller, ActionGroupMembersDelete, person, reaches)
}

// CheckDeleteGroup is CheckLeaveGroup for everyone in the group at once. Its
// own role assignments go with it.
func (e *Engine) CheckDeleteGroup(ctx context.Context, caller Principal, reaches []string) error {
	return e.checkGroupChange(ctx, caller, ActionGroupsDelete, "", reaches)
}

func (e *Engine) checkGroupChange(ctx context.Context, caller Principal, action, person string, reaches []string) error {
	if len(reaches) == 0 {
		return errors.New("policy: no group to change")
	}
	if err := e.require(ctx, caller, action); err != nil {
		return err
	}
	all, err := e.Assignments(ctx)
	if err != nil {
		return err
	}
	for _, a := range all {
		if a.Spec.Principal.Type != resource.PrincipalGroup || !slices.Contains(reaches, a.Spec.Principal.ID) {
			continue
		}
		role, ok, err := e.Role(ctx, a.Spec.RoleDefinitionID)
		if err != nil {
			return err
		}
		if !ok {
			continue // a dangling assignment grants nothing
		}
		spec := a.Spec
		if person != "" {
			spec.Principal = resource.PrincipalRef{Type: resource.PrincipalPerson, ID: person}
		}
		// Only the authority: that the role fits its scope was checked when
		// the group got it.
		need, newRole, why := ActionRoleAssignmentsDelete, (*resource.RoleDefinitionSpec)(nil), "takes away %s at %s, which you can't remove"
		if action == ActionGroupMembersWrite {
			need, newRole, why = ActionRoleAssignmentsWrite, &role, "brings %s at %s, which you can't give this person"
		}
		if err := e.checkDelegated(ctx, caller, Action{Name: need}, spec, newRole); errors.Is(err, ErrForbidden) {
			return fmt.Errorf("%w: this "+why+": %s", ErrForbidden, role.RoleName, a.Spec.Scope, strings.TrimPrefix(err.Error(), ErrForbidden.Error()+": "))
		} else if err != nil {
			return err
		}
	}
	return nil
}

// Loss is what a change would take away. Exactly one of these:
//   - Person alone: they're blocked or removed.
//   - Person and Group: they leave the group.
//   - Group and Around: the group is deleted. Around are the groups it's in.
//   - Assignment: the role assignment with this ID is deleted.
type Loss struct {
	Person     *Target
	Group      string
	Around     []string
	Assignment string
}

// OwnerPeople is what CheckOwnersRemain asks about people. An error means it
// can't say.
type OwnerPeople interface {
	// DirectMembers are the IDs of the people directly in the group.
	DirectMembers(ctx context.Context, group string) ([]string, error)
	// CanSignIn reports whether the person exists, isn't blocked and has
	// signed in before: someone who never chose a password can't.
	CanSignIn(ctx context.Context, person string) (bool, error)
}

// CheckOwnersRemain refuses, with ErrLastOwner, a loss after which no person
// who can sign in would be Owner at "/". API keys and agents don't count, nor
// does a group with nobody in it. Someone who is Owner only through a group
// inside a group isn't counted either, so it may refuse too much, never too
// little. An API key's own assignment isn't a person's to lose, so deleting it
// always passes: IsLastRootOwner still guards that one. When people can't say and nobody else is known to remain, their
// error is returned.
func (e *Engine) CheckOwnersRemain(ctx context.Context, loss Loss, people OwnerPeople) error {
	leaves := loss.Person != nil && loss.Group != ""
	if (loss.Person != nil || loss.Group != "") == (loss.Assignment != "") {
		return errors.New("policy: a loss is of a person, a group or an assignment")
	}
	all, err := e.Assignments(ctx)
	if err != nil {
		return err
	}
	owners := slices.DeleteFunc(all, func(a resource.RoleAssignment) bool {
		t := a.Spec.Principal.Type
		return !ownsRoot(a) || (t != resource.PrincipalPerson && t != resource.PrincipalGroup)
	})
	if !slices.ContainsFunc(owners, func(a resource.RoleAssignment) bool { return loss.touches(a) }) {
		return nil // no Owner is lost
	}

	var unsure error
	remains := func(id string) bool {
		if loss.Person != nil && !leaves && id == loss.Person.ID {
			return false
		}
		ok, err := people.CanSignIn(ctx, id)
		if err != nil {
			unsure = err
		}
		return err == nil && ok
	}
	// Those named themselves first: they need no reading of groups.
	for _, a := range owners {
		if a.Spec.Principal.Type == resource.PrincipalPerson && a.Metadata.ID != loss.Assignment && remains(a.Spec.Principal.ID) {
			return nil
		}
	}
	for _, a := range owners {
		group := a.Spec.Principal.ID
		if a.Spec.Principal.Type != resource.PrincipalGroup || a.Metadata.ID == loss.Assignment || (loss.Person == nil && group == loss.Group) {
			continue
		}
		members, err := people.DirectMembers(ctx, group)
		if err != nil {
			unsure = err
			continue
		}
		for _, id := range members {
			if leaves && group == loss.Group && id == loss.Person.ID {
				continue
			}
			if remains(id) {
				return nil
			}
		}
	}
	if unsure != nil {
		return fmt.Errorf("policy: can't tell whether another Owner remains: %w", unsure)
	}
	return fmt.Errorf("%w: nobody else who can sign in would be Owner, directly or as a member of a group with that role", ErrLastOwner)
}

// touches reports whether l could take away what the Owner assignment a gives.
func (l Loss) touches(a resource.RoleAssignment) bool {
	p := a.Spec.Principal
	switch {
	case l.Assignment != "":
		return a.Metadata.ID == l.Assignment
	case l.Person == nil:
		return p.Type == resource.PrincipalGroup && (p.ID == l.Group || slices.Contains(l.Around, p.ID))
	case p.Type == resource.PrincipalGroup:
		return l.Person.GroupsUnknown || p.ID == l.Group || slices.Contains(l.Person.Groups, p.ID)
	default: // leaving a group takes nothing given to the person directly
		return l.Group == "" && p.ID == l.Person.ID
	}
}

// require refuses a caller whose roles don't allow action at "/".
func (e *Engine) require(ctx context.Context, caller Principal, action string) error {
	a := Action{Name: action}
	d, err := e.Decide(ctx, caller, a, resource.RootScope)
	if err != nil {
		return err
	}
	if d.Effect != Allow {
		return fmt.Errorf("%w: %s", ErrForbidden, d.Describe(a, resource.RootScope))
	}
	return nil
}

// IsRootOwner reports whether p is Owner at "/", directly or through a group.
func (e *Engine) IsRootOwner(ctx context.Context, p Principal) (bool, error) {
	all, err := e.Assignments(ctx)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(all, func(a resource.RoleAssignment) bool { return ownsRoot(a) && AppliesTo(a.Spec, p) }), nil
}
