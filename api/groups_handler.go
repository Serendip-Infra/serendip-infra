package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// groupsHandler serves /v1/groups (spec 040). (Azure: Entra ID's Groups.)
type groupsHandler struct{ *directoryAdmin }

func (h groupsHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/groups", h.list)
	mux.HandleFunc("POST /v1/groups", h.add)
	mux.HandleFunc("GET /v1/groups/{id}", h.get)
	mux.HandleFunc("PUT /v1/groups/{id}", h.describe)
	mux.HandleFunc("DELETE /v1/groups/{id}", h.remove)
	mux.HandleFunc("PUT /v1/groups/{id}/members/{person}", h.addMember)
	mux.HandleFunc("DELETE /v1/groups/{id}/members/{person}", h.removeMember)
}

type groupView struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// ProviderManaged: its members control the identity provider itself, so
	// it can't be changed here.
	ProviderManaged bool `json:"providerManaged,omitempty"`
	Removing        bool `json:"removing,omitempty"`
}

func (v *peopleViews) group(g identity.Group) groupView {
	return groupView{ID: g.ID, Name: g.Name, Description: g.Description, ProviderManaged: g.ProviderManaged,
		Removing: v.removing[resource.Scope{Kind: resource.KindGroup, ID: g.ID}]}
}

// groupDetail is a group with one page of its members.
type groupDetail struct {
	groupView
	Members listView[memberView] `json:"members"`
	// NeedsRoles: the caller may change who is in groups, but not in this
	// one: it brings roles that they can't give.
	NeedsRoles bool `json:"needsRoles,omitempty"`
}

type memberView struct {
	ID       string `json:"id"`
	Username string `json:"username"`
	Blocked  bool   `json:"blocked"`
	Removing bool   `json:"removing,omitempty"`
}

func groupChange(g identity.Group, what string) sqlite.DirectoryChange {
	return sqlite.DirectoryChange{Kind: resource.KindGroup, ID: g.ID, Name: g.Name, What: what, Spec: resource.GroupEntry{Description: g.Description}}
}

func memberChange(g identity.Group, p identity.Person, what string) sqlite.DirectoryChange {
	return sqlite.DirectoryChange{Kind: resource.KindGroupMembership, ID: resource.MembershipID(g.ID, p.ID), Name: p.Username + " in " + g.Name,
		What: what, Spec: resource.MembershipEntry{Group: g.ID, Person: p.ID}}
}

func (h groupsHandler) list(w http.ResponseWriter, r *http.Request) {
	query, page, ok := pageOf(w, r)
	if !ok {
		return
	}
	_, gm, err := h.manage()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryTimeout)
	defer cancel()
	got, err := gm.ListGroups(ctx, query, page)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := h.views(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := listView[groupView]{Items: make([]groupView, 0, len(got.Items)), Total: got.Total, Truncated: got.Truncated}
	for _, g := range got.Items {
		out.Items = append(out.Items, v.group(g))
	}
	writeJSON(w, http.StatusOK, out)
}

// get answers a group, with the page of its members that ?offset= and ?limit=
// name.
func (h groupsHandler) get(w http.ResponseWriter, r *http.Request) {
	id, ok := h.directoryID(w, r, "id", identity.ErrUnknownGroup)
	if !ok {
		return
	}
	_, page, ok := pageOf(w, r)
	if !ok {
		return
	}
	_, gm, err := h.manage()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryTimeout)
	defer cancel()
	g, err := gm.GetGroup(ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	members, err := gm.GroupMembers(ctx, id, page)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := h.views(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := groupDetail{groupView: v.group(g), Members: listView[memberView]{Items: make([]memberView, 0, len(members.Items)), Total: members.Total, Truncated: members.Truncated}}
	for _, m := range members.Items {
		out.Members.Items = append(out.Members.Items, memberView{ID: m.ID, Username: m.Name, Blocked: h.access.Blocked(m.ID),
			Removing: v.removing[resource.Scope{Kind: resource.KindGroupMembership, ID: resource.MembershipID(id, m.ID)}]})
	}
	if out.NeedsRoles, err = h.needsRoles(ctx, gm, g); err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// needsRoles says whether the caller may add people to groups, but not to g.
func (h groupsHandler) needsRoles(ctx context.Context, gm identity.GroupManager, g identity.Group) (bool, error) {
	caller, ok := callerFrom(ctx)
	if !ok || g.ProviderManaged {
		return false, nil
	}
	may, err := allowedAt(ctx, policy.Action{Name: policy.ActionGroupMembersWrite}, resource.RootScope)
	if err != nil || !may {
		return false, err
	}
	reach, err := gm.GroupReach(ctx, g.ID)
	if err != nil {
		return false, err
	}
	err = h.az.engine.CheckJoinGroup(ctx, caller, nobody, reach)
	if errors.Is(err, policy.ErrForbidden) {
		return true, nil
	}
	return false, err
}

func (h groupsHandler) add(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	if err := identity.ValidateGroup(body.Name, body.Description); err != nil {
		h.invalid(w, r, err)
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()
	g := identity.Group{Name: body.Name, Description: body.Description}
	d := groupChange(g, "add")
	d.Verb = audit.VerbCreate
	if err := h.write(c.ctx, d, func() (string, error) {
		made, err := c.gm.AddGroup(c.ctx, body.Name, body.Description)
		g.ID = made.ID
		return made.ID, err
	}); err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, groupView{ID: g.ID, Name: g.Name, Description: g.Description})
}

// describe changes a group's description. Groups aren't renamed.
func (h groupsHandler) describe(w http.ResponseWriter, r *http.Request) {
	id, ok := h.directoryID(w, r, "id", identity.ErrUnknownGroup)
	if !ok {
		return
	}
	var body struct {
		Description string `json:"description"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()
	g, err := h.changeable(c, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := identity.ValidateGroup("group", body.Description); err != nil {
		h.invalid(w, r, err)
		return
	}
	if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindGroup, ID: id}) {
		return
	}
	d := groupChange(g, "describe")
	d.Verb, d.Before, d.Spec = audit.VerbUpdate, d.Spec, resource.GroupEntry{Description: body.Description}
	if err := h.write(c.ctx, d, func() (string, error) {
		_, err := c.gm.DescribeGroup(c.ctx, id, body.Description)
		return "", err
	}); err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, groupView{ID: id, Name: g.Name, Description: body.Description})
}

// changeable reads a group that may be changed here.
func (h *directoryAdmin) changeable(c *change, id string) (identity.Group, error) {
	g, err := c.gm.GetGroup(c.ctx, id)
	if err == nil && g.ProviderManaged {
		err = identity.ErrProviderManaged
	}
	return g, err
}

func (h groupsHandler) remove(w http.ResponseWriter, r *http.Request) {
	id, ok := h.directoryID(w, r, "id", identity.ErrUnknownGroup)
	if !ok {
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()
	g, err := h.changeable(c, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	reach, err := c.gm.GroupReach(c.ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.az.engine.CheckDeleteGroup(c.ctx, c.caller, reach); err != nil {
		h.refuse(w, r, resource.KindGroup, id, err)
		return
	}
	if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindGroup, ID: id}) {
		return
	}
	around := slices.DeleteFunc(slices.Clone(reach), func(g string) bool { return g == id })
	if err := h.ownersRemain(c.ctx, policy.Loss{Group: id, Around: around}); err != nil {
		h.refuse(w, r, resource.KindGroup, id, err)
		return
	}
	d := groupChange(g, "remove")
	if err := h.atomic.Atomically(c.ctx, func(tx store.Tx) error {
		return h.records.RemoveIn(c.ctx, tx, d.Kind, d.ID, d.Name, d.Spec)
	}); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// joinable reads a group that the caller may put person in, and the groups
// whose roles that brings.
func (h *directoryAdmin) joinable(c *change, person, id string) (identity.Group, []string, error) {
	g, err := h.changeable(c, id)
	if err != nil {
		return g, nil, err
	}
	reach, err := c.gm.GroupReach(c.ctx, id)
	if err != nil {
		return g, nil, err
	}
	return g, reach, h.az.engine.CheckJoinGroup(c.ctx, c.caller, person, reach)
}

// join puts p in g, once joinable let it.
func (h *directoryAdmin) join(c *change, g identity.Group, p identity.Person) error {
	ctx := h.decided(c.ctx, c.caller, policy.ActionGroupMembersWrite, resource.RootScope)
	d := memberChange(g, p, "addMember")
	d.Verb = audit.VerbCreate
	return h.write(ctx, d, func() (string, error) { return "", c.gm.AddMember(ctx, g.ID, p.ID) })
}

// membersView says what else adding a member did.
type membersView struct {
	Group  string `json:"group"`
	Person string `json:"person"`
	// PasswordLinksCancelled counts the unused links that stopped working,
	// since the group brings roles: make a new one.
	PasswordLinksCancelled int `json:"passwordLinksCancelled,omitempty"`
}

func (h groupsHandler) membership(w http.ResponseWriter, r *http.Request) (group, person string, ok bool) {
	if group, ok = h.directoryID(w, r, "id", identity.ErrUnknownGroup); ok {
		person, ok = h.directoryID(w, r, "person", identity.ErrUnknownSubject)
	}
	return group, person, ok
}

func (h groupsHandler) addMember(w http.ResponseWriter, r *http.Request) {
	id, person, ok := h.membership(w, r)
	if !ok {
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()
	g, reach, err := h.joinable(c, person, id)
	if err != nil {
		h.refuse(w, r, resource.KindGroupMembership, resource.MembershipID(id, person), err)
		return
	}
	p, err := c.pm.GetPerson(c.ctx, person)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindGroup, ID: id}, resource.Scope{Kind: resource.KindPerson, ID: person},
		resource.Scope{Kind: resource.KindGroupMembership, ID: resource.MembershipID(id, person)}) {
		return
	}
	out := membersView{Group: id, Person: person}
	in, err := c.gm.GroupsOfPerson(c.ctx, person)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	brings, err := h.hasRoles(c.ctx, reach)
	// Someone who's in it already gains nothing, so their link stays.
	if err == nil && brings && !slices.ContainsFunc(in, func(g identity.Group) bool { return g.ID == id }) {
		out.PasswordLinksCancelled, err = h.cancelLinks(c.ctx, resource.PrincipalRef{Type: resource.PrincipalPerson, ID: person})
	}
	if err == nil {
		err = h.join(c, g, p)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// removeMember records the Approval and takes the person out while it still
// holds the lock, so that two Owners can't leave at once. If the identity
// provider doesn't answer, the approval reconciler goes on trying.
func (h groupsHandler) removeMember(w http.ResponseWriter, r *http.Request) {
	id, person, ok := h.membership(w, r)
	if !ok {
		return
	}
	c, ok := h.begin(w, r)
	if !ok {
		return
	}
	defer c.end()
	self := resource.MembershipID(id, person)
	g, err := h.changeable(c, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	reach, err := c.gm.GroupReach(c.ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.az.engine.CheckLeaveGroup(c.ctx, c.caller, person, reach); err != nil {
		h.refuse(w, r, resource.KindGroupMembership, self, err)
		return
	}
	p, groups, t, err := h.target(c.ctx, c, person)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !t.GroupsUnknown && !slices.ContainsFunc(groups, func(x identity.Group) bool { return x.ID == id }) {
		WriteProblem(w, http.StatusNotFound, "not found", "the person isn't directly in this group", audit.RequestIDFrom(r.Context()))
		return
	}
	if h.beingRemoved(w, r, resource.Scope{Kind: resource.KindGroupMembership, ID: self}) {
		return
	}
	if err := h.ownersRemain(c.ctx, policy.Loss{Person: &t, Group: id}); err != nil {
		h.refuse(w, r, resource.KindGroupMembership, self, err)
		return
	}
	d := memberChange(g, p, "removeMember")
	if err := h.atomic.Atomically(c.ctx, func(tx store.Tx) error {
		return h.records.RemoveIn(c.ctx, tx, d.Kind, d.ID, d.Name, d.Spec)
	}); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := c.gm.RemoveMember(c.ctx, id, person); err != nil {
		log.Printf("api: person %s isn't out of group %s yet; the approval's clean-up goes on trying (request %s): %v", person, id, audit.RequestIDFrom(c.ctx), err)
		WriteProblem(w, http.StatusServiceUnavailable, "identity provider not ready",
			"the removal is recorded, but the identity provider didn't answer as it should. Serendip keeps trying until it's done", audit.RequestIDFrom(r.Context()))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
