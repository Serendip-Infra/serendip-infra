package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// peopleHandler serves /v1/people (spec 040). (Azure: Entra ID's Users.)
type peopleHandler struct{ *directoryAdmin }

func (h peopleHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/people", h.list)
	mux.HandleFunc("POST /v1/people", h.add)
	mux.HandleFunc("GET /v1/people/{id}", h.get)
	mux.HandleFunc("DELETE /v1/people/{id}", h.remove)
	mux.HandleFunc("POST /v1/people/{id}/passwordLink", h.passwordLink)
	mux.HandleFunc("POST /v1/people/{id}/block", h.setAccess(policy.ActionPeopleBlock, (*reconcile.PersonAccessWriter).Block))
	mux.HandleFunc("POST /v1/people/{id}/unblock", h.setAccess(policy.ActionPeopleUnblock, (*reconcile.PersonAccessWriter).Unblock))
	mux.HandleFunc("POST /v1/people/{id}/signOut", h.setAccess(policy.ActionPeopleSignOut, (*reconcile.PersonAccessWriter).SignOut))
}

// peopleRoutes are the rules of people, groups, the account and the sign-in
// settings, all at "/". Whom and which group is core/policy/people.go's, asked
// by the handlers under the lock.
func peopleRoutes() map[string]rule {
	on := func(kind resource.Kind, a string) rule {
		return rule{action: policy.Action{Name: a}, target: targetDirectory, kind: kind}
	}
	person, group, member := resource.KindPerson, resource.KindGroup, resource.KindGroupMembership
	return map[string]rule{
		"GET /v1/people":                    on(person, policy.ActionPeopleRead),
		"POST /v1/people":                   on(person, policy.ActionPeopleWrite),
		"GET /v1/people/{id}":               on(person, policy.ActionPeopleRead),
		"DELETE /v1/people/{id}":            on(person, policy.ActionPeopleDelete),
		"POST /v1/people/{id}/passwordLink": on(person, policy.ActionPeoplePasswordLink),
		"POST /v1/people/{id}/block":        on(person, policy.ActionPeopleBlock),
		"POST /v1/people/{id}/unblock":      on(person, policy.ActionPeopleUnblock),
		"POST /v1/people/{id}/signOut":      on(person, policy.ActionPeopleSignOut),

		"GET /v1/groups":                          on(group, policy.ActionGroupsRead),
		"POST /v1/groups":                         on(group, policy.ActionGroupsWrite),
		"GET /v1/groups/{id}":                     on(group, policy.ActionGroupsRead),
		"PUT /v1/groups/{id}":                     on(group, policy.ActionGroupsWrite),
		"DELETE /v1/groups/{id}":                  on(group, policy.ActionGroupsDelete),
		"PUT /v1/groups/{id}/members/{person}":    on(member, policy.ActionGroupMembersWrite),
		"DELETE /v1/groups/{id}/members/{person}": on(member, policy.ActionGroupMembersDelete),

		// One's own: no role gives or takes it. The handler lets in only a
		// person acting themselves.
		"GET /v1/account":           {authOnly: true},
		"POST /v1/account/password": {authOnly: true},
		"POST /v1/account/signOut":  {authOnly: true},

		"GET /v1/signin/settings": {action: policy.Action{Name: policy.ActionSignInSettingsRead}, target: targetRoot},
		"PUT /v1/signin/settings": {action: policy.Action{Name: policy.ActionSignInSettingsWrite}, target: targetRoot, kind: resource.KindSignInSettings},
	}
}

// personView is a person as the identity provider has them, with what Serendip
// knows of their sign-ins. Their roles are at
// GET /v1/authorization/roleAssignments.
type personView struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Name     string `json:"name,omitempty"`
	Email    string `json:"email,omitempty"`
	// ProviderManaged: they were given control of the identity provider.
	ProviderManaged bool `json:"providerManaged,omitempty"`
	Blocked         bool `json:"blocked"`
	// Removing: their removal is recorded, and Serendip is carrying it out.
	Removing bool `json:"removing,omitempty"`
	// LastSeen is their last request to Serendip, none for someone who never
	// signed in here.
	LastSeen *time.Time `json:"lastSeen,omitempty"`
}

// personDetail is one person's own answer.
type personDetail struct {
	personView
	// Groups are those they're directly in.
	Groups []groupView `json:"groups"`
	// GroupsUnknown: they couldn't be read now.
	GroupsUnknown bool `json:"groupsUnknown,omitempty"`
	// SignIns is how far ending their earlier sign-ins got, for someone who
	// was blocked or signed out everywhere.
	SignIns *signInsView `json:"signIns,omitempty"`
	// Agents are those they sponsor, for who may remove them.
	Agents []string `json:"agents,omitempty"`
	// NeedsOwner: the caller may manage people, but only an Owner this one.
	NeedsOwner bool `json:"needsOwner,omitempty"`
}

// signInsView: until Ended, new sign-ins of the person wait too.
type signInsView struct {
	Ended   bool   `json:"ended"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

func signInsOf(pa resource.PersonAccess) *signInsView {
	if pa.Spec.SignInStamp == "" {
		return nil
	}
	if pa.Status.ObservedStamp == pa.Spec.SignInStamp {
		for _, c := range pa.Status.Conditions {
			if c.Type == resource.PersonAccessSignInsEnded {
				return &signInsView{Ended: c.Status == resource.ConditionTrue, Reason: c.Reason, Message: c.Message}
			}
		}
	}
	return &signInsView{Reason: "Pending", Message: "earlier sign-ins are refused already; the identity provider is being told"}
}

// peopleViews is what every view of a person needs from Serendip's store.
type peopleViews struct {
	h        *directoryAdmin
	seen     map[string]time.Time
	removing map[resource.Scope]bool
}

func (h *directoryAdmin) views(ctx context.Context) (*peopleViews, error) {
	known, err := h.seen(ctx)
	if err != nil {
		return nil, err
	}
	v := &peopleViews{h: h, seen: make(map[string]time.Time, len(known))}
	for id, p := range known {
		v.seen[id] = p.LastSeen
	}
	v.removing, err = h.records.Removing(ctx)
	return v, err
}

func (v *peopleViews) of(p identity.Person) personView {
	out := personView{ID: p.ID, Username: p.Username, Name: p.Name, Email: p.Email, ProviderManaged: p.ProviderManaged,
		Blocked: v.h.access.Blocked(p.ID), Removing: v.removing[resource.Scope{Kind: resource.KindPerson, ID: p.ID}]}
	if at, ok := v.seen[p.ID]; ok {
		out.LastSeen = &at
	}
	return out
}

func (h peopleHandler) list(w http.ResponseWriter, r *http.Request) {
	query, page, ok := pageOf(w, r)
	if !ok {
		return
	}
	pm, _, err := h.manage()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryTimeout)
	defer cancel()
	got, err := pm.ListPeople(ctx, query, page)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := h.views(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := listView[personView]{Items: make([]personView, 0, len(got.Items)), Total: got.Total, Truncated: got.Truncated}
	for _, p := range got.Items {
		out.Items = append(out.Items, v.of(p))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h peopleHandler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := h.directoryID(w, r, "id", identity.ErrUnknownSubject)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryTimeout)
	defer cancel()
	d, err := h.detail(ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if may, err := allowedAt(ctx, policy.Action{Name: policy.ActionPeopleDelete}, resource.RootScope); err == nil && may {
		if d.Agents, err = h.sponsored(ctx, resource.PrincipalRef{Type: resource.PrincipalPerson, ID: id}); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if d.NeedsOwner, err = h.needsOwner(ctx, id); err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// needsOwner says whether the caller may sign people out, but not this one.
// Blocking and the others ask the same of the person.
func (h *directoryAdmin) needsOwner(ctx context.Context, id string) (bool, error) {
	caller, ok := callerFrom(ctx)
	if !ok {
		return false, nil
	}
	may, err := allowedAt(ctx, policy.Action{Name: policy.ActionPeopleSignOut}, resource.RootScope)
	if err != nil || !may {
		return false, err
	}
	if owner, err := h.az.engine.IsRootOwner(ctx, caller); err != nil || owner {
		return false, err // spares the reading below
	}
	pm, gm, err := h.manage()
	if err != nil {
		return false, err
	}
	_, _, t, err := h.target(ctx, &change{pm: pm, gm: gm}, id)
	if err != nil {
		return false, err
	}
	err = h.az.engine.CheckManagePerson(ctx, caller, policy.ActionPeopleSignOut, t)
	if errors.Is(err, policy.ErrForbidden) {
		return true, nil
	}
	return false, err
}

func (h *directoryAdmin) detail(ctx context.Context, id string) (personDetail, error) {
	pm, gm, err := h.manage()
	if err != nil {
		return personDetail{}, err
	}
	p, err := pm.GetPerson(ctx, id)
	if err != nil {
		return personDetail{}, err
	}
	v, err := h.views(ctx)
	if err != nil {
		return personDetail{}, err
	}
	d := personDetail{personView: v.of(p), Groups: []groupView{}}
	groups, err := gm.GroupsOfPerson(ctx, id)
	if err != nil {
		log.Printf("api: the groups of person %s can't be read (request %s): %v", id, audit.RequestIDFrom(ctx), err)
		d.GroupsUnknown = true
	}
	for _, g := range groups {
		d.Groups = append(d.Groups, v.group(g))
	}
	pa, err := h.accesses.Get(ctx, id)
	if err == nil {
		d.SignIns = signInsOf(pa)
	} else if !errors.Is(err, store.ErrNotFound) {
		return personDetail{}, err
	}
	return d, nil
}

// nobody stands for a person who isn't there yet. It's nobody's ID, ever:
// ValidDirectoryID refuses it.
const nobody = "new:person"

// maxGiven bounds the roles, and the groups, given with a new person.
const maxGiven = 20

// newPersonBody is a person to add, with the roles and groups to give them.
type newPersonBody struct {
	Username string   `json:"username"`
	Name     string   `json:"name"`
	Email    string   `json:"email"`
	Groups   []string `json:"groups"`
	Roles    []struct {
		RoleDefinitionID string               `json:"roleDefinitionId"`
		Scope            resource.Scope       `json:"scope"`
		Delegation       *resource.Delegation `json:"delegation"`
	} `json:"roles"`
}

// addedView is a person who was added. Problems are the steps after that which
// failed: each can be done again on the person.
type addedView struct {
	Person personView `json:"person"`
	// PasswordLink is shown this once, and never again.
	PasswordLink *linkView    `json:"passwordLink,omitempty"`
	Problems     []addProblem `json:"problems,omitempty"`
}

type linkView struct {
	URL     string    `json:"url"`
	Expires time.Time `json:"expires"`
}

type addProblem struct {
	// Step is role, group or passwordLink; ID the role's or group's.
	Step   string `json:"step"`
	ID     string `json:"id,omitempty"`
	Detail string `json:"detail"`
}

// add adds a person, gives them the roles and groups asked for, and only then
// makes their password link: one made earlier would end with the first role.
// Everything that can be refused is, before anyone is added.
func (h peopleHandler) add(w http.ResponseWriter, r *http.Request) {
	var body newPersonBody
	if !decodeStrict(w, r, &body) {
		return
	}
	np := identity.NewPerson{Username: body.Username, Name: body.Name, Email: body.Email}
	if err := np.Validate(); err != nil {
		h.invalid(w, r, err)
		return
	}
	if len(body.Roles) > maxGiven || len(body.Groups) > maxGiven {
		writeStoreErr(w, r, fmt.Errorf("%w: at most %d roles and %d groups", resource.ErrValidation, maxGiven, maxGiven))
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()

	var roles []resource.RoleAssignmentSpec
	for i, given := range body.Roles {
		spec := resource.RoleAssignmentSpec{Principal: resource.PrincipalRef{Type: resource.PrincipalPerson, ID: nobody},
			RoleDefinitionID: given.RoleDefinitionID, Scope: given.Scope, Delegation: given.Delegation}
		if slices.ContainsFunc(roles, func(s resource.RoleAssignmentSpec) bool {
			return s.RoleDefinitionID == spec.RoleDefinitionID && s.Scope == spec.Scope
		}) {
			writeStoreErr(w, r, fmt.Errorf("%w: roles[%d]: named twice", resource.ErrValidation, i))
			return
		}
		if err := resource.ValidateRoleAssignment(spec); err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if err := h.az.engine.CheckAssign(c.ctx, c.caller, spec); err != nil {
			h.refuse(w, r, resource.KindRoleAssignment, "", err)
			return
		}
		if !h.az.scopeExists(w, r, spec.Scope) {
			return
		}
		roles = append(roles, spec)
	}
	var groups []identity.Group
	for i, id := range body.Groups {
		if !resource.ValidDirectoryID(id) || slices.Contains(body.Groups[:i], id) {
			writeStoreErr(w, r, fmt.Errorf("%w: groups[%d]: not a group's ID, or named twice", resource.ErrValidation, i))
			return
		}
		g, _, err := h.joinable(c, nobody, id)
		if err != nil {
			h.refuse(w, r, resource.KindGroupMembership, "", err)
			return
		}
		if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindGroup, ID: id}) {
			return
		}
		groups = append(groups, g)
	}

	person := identity.Person{Username: np.Username, Name: np.Name, Email: np.Email}
	d := personChange(person, "add")
	d.Verb = audit.VerbCreate
	if err := h.write(c.ctx, d, func() (string, error) {
		made, err := c.pm.AddPerson(c.ctx, np)
		person.ID = made.ID
		return made.ID, err
	}); err != nil {
		h.fail(w, r, err)
		return
	}

	out := addedView{Person: personView{ID: person.ID, Username: person.Username, Name: person.Name, Email: person.Email}}
	problem := func(step, id string, err error) {
		p := h.explain(err)
		log.Printf("api: person %s was added without a %s %s (request %s): %v", person.ID, step, id, audit.RequestIDFrom(c.ctx), err)
		out.Problems = append(out.Problems, addProblem{Step: step, ID: id, Detail: p.Detail})
	}
	for _, spec := range roles {
		spec.Principal.ID = person.ID
		ctx := h.decided(c.ctx, c.caller, policy.ActionRoleAssignmentsWrite, spec.Scope)
		if _, err := h.az.assignments.Create(ctx, resource.RoleAssignment{Metadata: resource.Metadata{Name: "person-" + person.ID}, Spec: spec}); err != nil {
			problem("role", spec.RoleDefinitionID, err)
		}
	}
	for _, g := range groups {
		if err := h.join(c, g, person); err != nil {
			problem("group", g.ID, err)
		}
	}
	// As they are now: someone given a manager's role takes an Owner.
	if _, _, t, err := h.target(c.ctx, c, person.ID); err != nil {
		problem("passwordLink", "", err)
	} else if err := h.az.engine.CheckManagePerson(c.ctx, c.caller, policy.ActionPeoplePasswordLink, t); err != nil {
		problem("passwordLink", "", err)
	} else if link, err := h.makeLink(c, person); err != nil {
		problem("passwordLink", "", err)
	} else {
		out.PasswordLink = link
	}
	writeJSON(w, http.StatusCreated, out)
}

// invalid answers what this server itself found wrong with the values.
func (h *directoryAdmin) invalid(w http.ResponseWriter, r *http.Request, err error) {
	WriteProblem(w, http.StatusBadRequest, "validation failed", strings.TrimPrefix(err.Error(), identity.ErrInvalidEntry.Error()+": "), audit.RequestIDFrom(r.Context()))
}

// makeLink makes a password link, the only place one is ever answered from.
func (h *directoryAdmin) makeLink(c *change, p identity.Person) (*linkView, error) {
	// Noted first: the link may exist though its answer never came.
	if err := h.records.PasswordLinkMade(c.ctx, p.ID, h.now().Add(PasswordLinkLife)); err != nil {
		return nil, err
	}
	var link identity.PasswordLink
	err := h.write(c.ctx, personChange(p, "passwordLink"), func() (_ string, err error) {
		link, err = c.pm.PasswordLink(c.ctx, p.ID)
		return "", err
	})
	if err != nil {
		return nil, err
	}
	return &linkView{URL: link.URL, Expires: link.Expires}, nil
}

func (h peopleHandler) passwordLink(w http.ResponseWriter, r *http.Request) {
	id, ok := h.directoryID(w, r, "id", identity.ErrUnknownSubject)
	if !ok {
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()
	p, _, t, err := h.target(c.ctx, c, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.az.engine.CheckManagePerson(c.ctx, c.caller, policy.ActionPeoplePasswordLink, t); err != nil {
		h.refuse(w, r, resource.KindPerson, id, err)
		return
	}
	if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindPerson, ID: id}) {
		return
	}
	link, err := h.makeLink(c, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, link)
}

// accessView answers a block, an unblock or a sign-out.
type accessView struct {
	ID      string       `json:"id"`
	Blocked bool         `json:"blocked"`
	SignIns *signInsView `json:"signIns,omitempty"`
}

// setAccess is one of the three things Serendip does by itself. So they work
// while the identity provider doesn't answer, or manages its people itself:
// then only an Owner may, since the person's groups aren't known.
func (h peopleHandler) setAccess(act string, set func(*reconcile.PersonAccessWriter, context.Context, string) (resource.PersonAccess, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.directoryID(w, r, "id", identity.ErrUnknownSubject)
		if !ok {
			return
		}
		c, ok := h.beginAny(w, r)
		if !ok {
			return
		}
		defer c.end()
		t, err := h.accessTarget(c, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if err := h.az.engine.CheckManagePerson(c.ctx, c.caller, act, t); err != nil {
			h.refuse(w, r, resource.KindPerson, id, err)
			return
		}
		if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindPerson, ID: id}) {
			return
		}
		if act == policy.ActionPeopleBlock {
			err := h.ownersRemain(c.ctx, policy.Loss{Person: &t})
			if err != nil && !errors.Is(err, policy.ErrLastOwner) && h.callerRemains(c, id) {
				err = nil // the provider can't say, and needn't
			}
			if err != nil {
				h.refuse(w, r, resource.KindPerson, id, err)
				return
			}
		}
		pa, err := set(h.writer, c.ctx, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, accessView{ID: id, Blocked: pa.Spec.Blocked, SignIns: signInsOf(pa)})
	}
}

// callerRemains says whether the caller is themselves an Owner who can sign in
// after id is blocked: they just did. The lock keeps two from blocking each
// other.
func (h *directoryAdmin) callerRemains(c *change, id string) bool {
	if c.caller.Type != resource.PrincipalPerson || c.caller.ID == id || h.access.Blocked(c.caller.ID) {
		return false
	}
	owner, err := h.az.engine.IsRootOwner(c.ctx, c.caller)
	return err == nil && owner
}

// accessTarget is target, or someone Serendip knows when the provider can't
// say: their groups are then unknown.
func (h *directoryAdmin) accessTarget(c *change, id string) (policy.Target, error) {
	ctx, cancel := context.WithTimeout(c.ctx, directoryTimeout)
	defer cancel()
	var err error
	if c.pm, c.gm, err = h.manage(); err == nil {
		var t policy.Target
		_, _, t, err = h.target(ctx, c, id)
		if err == nil && h.az.members != nil && !h.az.members.IsByID() {
			t.GroupsUnknown = true // role assignments may name their groups
		}
		if err == nil || errors.Is(err, identity.ErrUnknownSubject) {
			return t, err
		}
	}
	if !errors.Is(err, identity.ErrUnsupported) {
		log.Printf("api: person %s can't be read at the identity provider, so only an Owner may change their access (request %s): %v", id, audit.RequestIDFrom(ctx), err)
	}
	known, err := h.seen(c.ctx)
	if err != nil {
		return policy.Target{}, err
	}
	if _, ok := known[id]; !ok {
		return policy.Target{}, identity.ErrUnknownSubject
	}
	return policy.Target{ID: id, GroupsUnknown: true}, nil
}

func (h peopleHandler) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := h.directoryID(w, r, "id", identity.ErrUnknownSubject)
	if !ok {
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()
	p, _, t, err := h.target(c.ctx, c, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.az.engine.CheckManagePerson(c.ctx, c.caller, policy.ActionPeopleDelete, t); err != nil {
		h.refuse(w, r, resource.KindPerson, id, err)
		return
	}
	if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindPerson, ID: id}) ||
		h.sponsors(w, r, resource.PrincipalRef{Type: resource.PrincipalPerson, ID: id}) {
		return
	}
	if err := h.ownersRemain(c.ctx, policy.Loss{Person: &t}); err != nil {
		h.refuse(w, r, resource.KindPerson, id, err)
		return
	}
	d := personChange(p, "remove")
	if err := h.writer.Remove(c.ctx, h.atomic, id, func(ctx context.Context, tx store.Tx) error {
		return h.records.RemoveIn(ctx, tx, d.Kind, d.ID, d.Name, d.Spec)
	}); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.az.members != nil {
		h.az.members.Forget(id)
	}
	w.WriteHeader(http.StatusNoContent)
}
