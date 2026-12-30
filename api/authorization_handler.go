package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// AuthorizationHandler serves /v1/authorization (specs/017-authorization
// T006): role definitions, role assignments, the caller's effective
// permissions, and the principals that can be assigned. The authorizing
// mux has already decided the caller may act at the scopes involved; this
// handler adds Azure's other rules: constrained delegation, assignable
// scopes, the last Owner at "/", and no deleting a role still assigned.
type AuthorizationHandler struct {
	engine      *policy.Engine
	assignments store.Store[resource.RoleAssignmentSpec, resource.RoleAssignmentStatus]
	definitions store.Store[resource.RoleDefinitionSpec, resource.RoleDefinitionStatus]
	principals  *sqlite.PrincipalRegistry
	// directory, when set, answers who can be granted a role and a
	// person's current groups live; nil means sign-ins are the only source.
	directory    identity.Directory
	members      *identity.Memberships
	exists       func(ctx context.Context, kind resource.Kind, id string) (bool, error)
	recordDenied dbForAudit
	// cancelLinks ends the unused password links of whoever is about to get a
	// role, and ownersRemain refuses a loss that leaves no person as Owner
	// (directoryAdmin; spec 040). Both may be nil.
	cancelLinks  func(ctx context.Context, to ...resource.PrincipalRef) (int, error)
	ownersRemain func(ctx context.Context, loss policy.Loss) error
	// blocked says whether a person is blocked; may be nil.
	blocked func(person string) bool
	// removing says whether any of these is being removed; may be nil.
	removing func(ctx context.Context, any ...resource.Scope) (bool, error)
	// workload finds the Deployment holding a workload principal ID
	// (store.ErrNotFound when none), workloads lists those whose identity
	// is on, and ancestors walks the ownership graph up: a workload's
	// assignments are checked against its Project's reach (spec 036).
	workload  func(ctx context.Context, principalID string) (sqlite.WorkloadPrincipal, error)
	workloads func(ctx context.Context) ([]sqlite.WorkloadPrincipal, error)
	ancestors func(ctx context.Context, ref graph.ResourceRef) ([]graph.ResourceRef, error)
}

func (h *AuthorizationHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/authorization/roleDefinitions", h.listDefinitions)
	mux.HandleFunc("GET /v1/authorization/roleDefinitions/{id}", h.getDefinition)
	mux.HandleFunc("POST /v1/authorization/roleDefinitions", h.createDefinition)
	mux.HandleFunc("PUT /v1/authorization/roleDefinitions/{id}", h.updateDefinition)
	mux.HandleFunc("DELETE /v1/authorization/roleDefinitions/{id}", h.deleteDefinition)
	mux.HandleFunc("GET /v1/authorization/actions", h.listActions)
	mux.HandleFunc("GET /v1/authorization/roleAssignments", h.listAssignments)
	mux.HandleFunc("GET /v1/authorization/roleAssignments/{id}", h.getAssignment)
	mux.HandleFunc("POST /v1/authorization/roleAssignments", h.createAssignment)
	mux.HandleFunc("DELETE /v1/authorization/roleAssignments/{id}", h.deleteAssignment)
	mux.HandleFunc("GET /v1/authorization/permissions", h.permissions)
	mux.HandleFunc("GET /v1/authorization/principals", h.listPrincipals)
	mux.HandleFunc("GET /v1/authorization/principals/person/{id}/groups", h.personGroups)
	mux.HandleFunc("GET /v1/authorization/directory", h.searchDirectory)
}

// roleDefinitionView is a role definition as the API shows it: built-in
// roles are marked, and can't be changed or deleted. AssignableToAgents is
// policy.AgentMayHold's answer, so clients offer agents only the roles the
// server will accept, without restating the rule (spec 018).
// AssignableToWorkloads is the same for workload principals: whether the
// role is in policy.WorkloadAssignableRoles (spec 036). A custom role never
// is. AssignableToPeople and WholePlatformOnly (given only at "/") are the
// same for a person's or a group's role (spec 040).
type roleDefinitionView struct {
	resource.RoleDefinition
	BuiltIn               bool `json:"builtIn"`
	AssignableToAgents    bool `json:"assignableToAgents"`
	AssignableToWorkloads bool `json:"assignableToWorkloads"`
	AssignableToPeople    bool `json:"assignableToPeople"`
	WholePlatformOnly     bool `json:"wholePlatformOnly,omitempty"`
}

func builtInView(id string, spec resource.RoleDefinitionSpec) roleDefinitionView {
	return roleDefinitionView{
		RoleDefinition:        resource.RoleDefinition{Metadata: resource.Metadata{ID: id, Name: spec.RoleName, Kind: resource.KindRoleDefinition}, Spec: spec},
		BuiltIn:               true,
		AssignableToAgents:    policy.AgentMayHold(spec),
		AssignableToWorkloads: slices.Contains(policy.WorkloadAssignableRoles, id),
		AssignableToPeople:    policy.PersonMayHold(id),
		WholePlatformOnly:     policy.RootOnly(id),
	}
}

func customView(d resource.RoleDefinition) roleDefinitionView {
	return roleDefinitionView{RoleDefinition: d, AssignableToAgents: policy.AgentMayHold(d.Spec), AssignableToPeople: true}
}

func (h *AuthorizationHandler) listDefinitions(w http.ResponseWriter, r *http.Request) {
	out := []roleDefinitionView{}
	for id, spec := range policy.BuiltInRoles() {
		out = append(out, builtInView(id, spec))
	}
	slices.SortFunc(out, func(a, b roleDefinitionView) int { return strings.Compare(a.Spec.RoleName, b.Spec.RoleName) })
	custom, err := h.definitions.List(r.Context(), store.ListOptions{})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	for _, d := range custom {
		out = append(out, customView(d))
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *AuthorizationHandler) getDefinition(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if spec, ok := policy.BuiltInRoles()[id]; ok {
		writeJSON(w, http.StatusOK, builtInView(id, spec))
		return
	}
	d, err := h.definitions.Get(r.Context(), id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, customView(d))
}

func (h *AuthorizationHandler) createDefinition(w http.ResponseWriter, r *http.Request) {
	var d resource.RoleDefinition
	if !decodeResourceBody(w, r, &d) {
		return
	}
	if err := resource.ValidateRoleDefinition(d.Spec, true); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// Under the lock, so nothing changes between these checks and the write.
	unlock := h.engine.LockAssignments()
	defer unlock()
	for _, s := range d.Spec.AssignableScopes {
		if !h.scopeExists(w, r, s) {
			return
		}
	}
	if !h.roleNameFree(w, r, "", d.Spec.RoleName) {
		return
	}
	if d.Metadata.Name == "" {
		d.Metadata.Name = d.Spec.RoleName
	}
	// The server names it: a client-chosen ID could shadow a built-in's.
	d.Metadata.ID, d.Metadata.OwnerRefs, d.Metadata.Relationships = "", nil, nil
	created, err := h.definitions.Create(r.Context(), d)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, customView(created))
}

// roleNameFree answers 409 when another role than id has the name. Role
// names are unique, built-in ones included, compared without case.
func (h *AuthorizationHandler) roleNameFree(w http.ResponseWriter, r *http.Request, id, name string) bool {
	for _, b := range policy.BuiltInRoles() {
		if strings.EqualFold(b.RoleName, name) {
			conflict(w, r, fmt.Sprintf("a built-in role is named %q", b.RoleName))
			return false
		}
	}
	custom, err := h.definitions.List(r.Context(), store.ListOptions{})
	if err != nil {
		writeStoreErr(w, r, err)
		return false
	}
	for _, c := range custom {
		if c.Metadata.ID != id && strings.EqualFold(c.Spec.RoleName, name) {
			conflict(w, r, fmt.Sprintf("role %s is already named %q", c.Metadata.ID, c.Spec.RoleName))
			return false
		}
	}
	return true
}

// updateDefinition changes a custom role (specs/035 T035; Azure: Role
// Definitions - Create Or Update, az role definition update). Everyone who
// holds it gets the change at once, so a change to what it grants or where
// is checked against its assignments (policy.CheckRedefine).
func (h *AuthorizationHandler) updateDefinition(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(ctx))
		return
	}
	if policy.IsBuiltIn(id) {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "built-in roles can't be changed", audit.RequestIDFrom(ctx))
		return
	}
	var d resource.RoleDefinition
	if !decodeResourceBody(w, r, &d) {
		return
	}
	if err := resource.ValidateRoleDefinition(d.Spec, true); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	unlock := h.engine.LockAssignments()
	defer unlock()
	current, err := h.definitions.Get(ctx, id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if !h.stillMayAt(w, r, "write", current) {
		return
	}
	// One it already has may be gone since: that doesn't hold the rest back.
	for _, s := range d.Spec.AssignableScopes {
		if !slices.Contains(current.Spec.AssignableScopes, s) && !h.scopeExists(w, r, s) {
			return
		}
	}
	if !h.roleNameFree(w, r, id, d.Spec.RoleName) {
		return
	}
	// Its name counts too: people hand a role out by what it's called.
	if d.Spec.RoleName != current.Spec.RoleName || !reflect.DeepEqual(d.Spec.Permissions, current.Spec.Permissions) || !slices.Equal(d.Spec.AssignableScopes, current.Spec.AssignableScopes) {
		if err := h.engine.CheckRedefine(ctx, caller, id, d.Spec); err != nil {
			h.refuse(w, r, resource.KindRoleDefinition, id, err)
			return
		}
	}
	if h.cancelLinks != nil && d.Metadata.ResourceVersion == current.Metadata.ResourceVersion && !reflect.DeepEqual(d.Spec.Permissions, current.Spec.Permissions) {
		// Whoever has the role may be about to get more access, as when
		// they're given one.
		all, err := h.engine.Assignments(ctx)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		var holders []resource.PrincipalRef
		for _, a := range all {
			if a.Spec.RoleDefinitionID == id {
				holders = append(holders, a.Spec.Principal)
			}
		}
		if _, err := h.cancelLinks(ctx, holders...); err != nil {
			writeStoreErr(w, r, fmt.Errorf("cancel password links: %w", err))
			return
		}
	}
	next := current
	next.Metadata.ResourceVersion = d.Metadata.ResourceVersion
	if current.Metadata.Name == current.Spec.RoleName {
		next.Metadata.Name = d.Spec.RoleName
	}
	next.Spec = d.Spec
	updated, err := h.definitions.Update(ctx, next)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, customView(updated))
}

// stillMayAt checks the caller's right to the role again, at the scopes it
// has now: the authorizer checked before the lock, and a change in between
// may have made it assignable somewhere the caller has no say.
func (h *AuthorizationHandler) stillMayAt(w http.ResponseWriter, r *http.Request, verb string, role resource.RoleDefinition) bool {
	need := authzAction("roleDefinitions", verb)
	for _, s := range role.Spec.AssignableScopes {
		ok, err := allowedAt(r.Context(), need, s)
		if err != nil {
			writeStoreErr(w, r, err)
			return false
		}
		if !ok {
			h.refuse(w, r, resource.KindRoleDefinition, role.Metadata.ID, fmt.Errorf("%w: missing %s at %s", policy.ErrForbidden, need.Name, s))
			return false
		}
	}
	return true
}

func (h *AuthorizationHandler) deleteDefinition(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if policy.IsBuiltIn(id) {
		WriteProblem(w, http.StatusBadRequest, "validation failed", "built-in roles can't be deleted", audit.RequestIDFrom(r.Context()))
		return
	}
	unlock := h.engine.LockAssignments()
	defer unlock()
	current, err := h.definitions.Get(r.Context(), id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if !h.stillMayAt(w, r, "delete", current) {
		return
	}
	inUse, err := h.engine.RoleInUse(r.Context(), id)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if inUse {
		conflict(w, r, "the role is still assigned; remove its assignments first")
		return
	}
	if err := h.definitions.Delete(r.Context(), id, false); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// assignmentView marks an assignment listed at a scope but made at one of
// its ancestors (Azure's "inherited").
type assignmentView struct {
	resource.RoleAssignment
	Inherited bool `json:"inherited,omitempty"`
}

// listAssignments lists role assignments, filtered by ?principalType= and
// ?principalId=. With ?scope=, it lists those that apply at the scope:
// made there or inherited from above, which needs read at that scope.
// Without it, each assignment is shown only to callers who may read
// assignments at its own scope.
func (h *AuthorizationHandler) listAssignments(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	read := authzAction("roleAssignments", "read")
	all, err := h.engine.Assignments(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	var chain []resource.Scope
	if q.Has("scope") {
		at, err := parseScope(q.Get("scope"))
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		ok, err := allowedAt(ctx, read, at)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if !ok {
			WriteProblem(w, http.StatusForbidden, "forbidden", fmt.Sprintf("missing %s at %s", read.Name, at), audit.RequestIDFrom(ctx))
			return
		}
		if chain, err = h.engine.ScopeChain(ctx, at); err != nil {
			writeStoreErr(w, r, err)
			return
		}
	}
	out := []assignmentView{}
	readable := map[resource.Scope]bool{} // one decision per distinct scope
	for _, a := range all {
		p := a.Spec.Principal
		if (q.Has("principalType") && string(p.Type) != q.Get("principalType")) || (q.Has("principalId") && p.ID != q.Get("principalId")) {
			continue
		}
		if chain != nil {
			i := slices.Index(chain, a.Spec.Scope)
			if i < 0 {
				continue
			}
			out = append(out, assignmentView{RoleAssignment: a, Inherited: i > 0})
			continue
		}
		ok, seen := readable[a.Spec.Scope]
		if !seen {
			var err error
			if ok, err = allowedAt(ctx, read, a.Spec.Scope); err != nil {
				writeStoreErr(w, r, err)
				return
			}
			readable[a.Spec.Scope] = ok
		}
		if ok {
			out = append(out, assignmentView{RoleAssignment: a})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *AuthorizationHandler) getAssignment(w http.ResponseWriter, r *http.Request) {
	a, err := h.assignments.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (h *AuthorizationHandler) createAssignment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(ctx))
		return
	}
	var a resource.RoleAssignment
	if !decodeResourceBody(w, r, &a) {
		return
	}
	if err := resource.ValidateRoleAssignment(a.Spec); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	// Read before the lock, which a slow directory mustn't hold; answered
	// after the decision, as for a workload below.
	var groupName string
	var groupErr error
	if a.Spec.Principal.Type == resource.PrincipalGroup {
		groupName, groupErr = h.assignedGroup(ctx, a.Spec.Principal.ID)
	}
	unlock := h.engine.LockAssignments()
	defer unlock()
	if !h.scopeExists(w, r, a.Spec.Scope) {
		return
	}
	all, err := h.engine.Assignments(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	for _, x := range all {
		if x.Spec.Principal.Type == a.Spec.Principal.Type && x.Spec.Principal.ID == a.Spec.Principal.ID &&
			x.Spec.RoleDefinitionID == a.Spec.RoleDefinitionID && x.Spec.Scope == a.Spec.Scope {
			conflict(w, r, fmt.Sprintf("assignment %s already grants this role to this principal at %s", x.Metadata.ID, a.Spec.Scope))
			return
		}
	}
	if err := h.engine.CheckAssign(ctx, caller, a.Spec); err != nil {
		h.refuse(w, r, resource.KindRoleAssignment, "", err)
		return
	}
	// Until groups go by ID (the one-time move hasn't succeeded yet), neither
	// a name nor an ID would be right to keep.
	if a.Spec.Principal.Type == resource.PrincipalGroup && h.members != nil && !h.members.IsByID() {
		WriteProblem(w, http.StatusServiceUnavailable, "not ready", "roles can't be given to groups until the identity provider's groups have been read; retry later", audit.RequestIDFrom(ctx))
		return
	}
	if groupErr != nil {
		writeStoreErr(w, r, groupErr)
		return
	}
	// Decided first (CheckAssign), so only a caller who may assign here
	// learns whether the workload exists.
	if a.Spec.Principal.Type == resource.PrincipalWorkload {
		problem, err := h.workloadReach(ctx, a.Spec)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if problem != "" {
			WriteProblem(w, http.StatusUnprocessableEntity, "unprocessable", problem, audit.RequestIDFrom(ctx))
			return
		}
	}
	if h.removing != nil {
		gone, err := h.removing(ctx, directoryScopes(a.Spec.Principal)...)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if gone {
			conflict(w, r, "the person or group is being removed, so it can't be given a role")
			return
		}
	}
	// Before the role is given, or whoever has the link could use it.
	cancelled := 0
	if h.cancelLinks != nil {
		if cancelled, err = h.cancelLinks(ctx, a.Spec.Principal); err != nil {
			writeStoreErr(w, r, fmt.Errorf("cancel password links: %w", err))
			return
		}
	}
	if a.Metadata.Name == "" {
		a.Metadata.Name = string(a.Spec.Principal.Type) + "-" + a.Spec.Principal.ID
	}
	a.Metadata.ID, a.Metadata.OwnerRefs, a.Metadata.Relationships = "", nil, nil
	created, err := h.assignments.Create(ctx, a)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if groupName != "" { // its name, for lists, before any member signs in
		recordSeen(ctx, h.principals, sqlite.KnownPrincipal{Type: resource.PrincipalGroup, ID: a.Spec.Principal.ID, DisplayName: groupName})
	}
	writeJSON(w, http.StatusCreated, createdAssignment{RoleAssignment: created, PasswordLinksCancelled: cancelled})
}

// directoryScopes are the person or group that p is, and its sponsor.
func directoryScopes(p resource.PrincipalRef) (out []resource.Scope) {
	switch p.Type {
	case resource.PrincipalPerson:
		out = append(out, resource.Scope{Kind: resource.KindPerson, ID: p.ID})
	case resource.PrincipalGroup:
		out = append(out, resource.Scope{Kind: resource.KindGroup, ID: p.ID})
	}
	if p.Sponsor != nil {
		out = append(out, directoryScopes(*p.Sponsor)...)
	}
	return out
}

// createdAssignment is a new assignment. PasswordLinksCancelled counts the
// links to set a password that stopped working because of it, of people who
// weren't active since theirs was made: whoever made one could have got the
// role with it. Make a new one.
type createdAssignment struct {
	resource.RoleAssignment
	PasswordLinksCancelled int `json:"passwordLinksCancelled,omitempty"`
}

// workloadReach checks an assignment to a workload principal (specs/036
// plan decision 2): the principal is a Deployment's identity that's on,
// and the scope is in its reach: "/", its Project, a scope inside it, or
// one on the Project's path above it. It returns why not, or "". The
// store draws the assignment's "has-access-to" edge in the create's
// transaction.
func (h *AuthorizationHandler) workloadReach(ctx context.Context, a resource.RoleAssignmentSpec) (string, error) {
	if h.workload == nil || h.ancestors == nil {
		return "", errors.New("api: workload principals aren't wired")
	}
	wp, err := h.workload(ctx, a.Principal.ID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && !wp.IdentityOn) {
		return fmt.Sprintf("spec.principal.id: no Deployment has a workload identity %s that's turned on", a.Principal.ID), nil
	}
	if err != nil {
		return "", err
	}
	if a.Scope.IsRoot() {
		return "", nil
	}
	outOfReach := "spec.scope: a workload's roles are assigned in its Deployment's own Project, inside it, or at a scope above it"
	if wp.ProjectID == "" {
		return outOfReach, nil
	}
	project := graph.ResourceRef{Kind: resource.KindProject, ID: wp.ProjectID}
	at := graph.ResourceRef{Kind: a.Scope.Kind, ID: a.Scope.ID}
	if at == project {
		return "", nil
	}
	up, err := h.ancestors(ctx, at)
	if err != nil {
		return "", err
	}
	if slices.Contains(up, project) {
		return "", nil
	}
	path, err := h.ancestors(ctx, project)
	if err != nil {
		return "", err
	}
	if slices.Contains(path, at) {
		return "", nil
	}
	return outOfReach, nil
}

func (h *AuthorizationHandler) deleteAssignment(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(ctx))
		return
	}
	id := r.PathValue("id")
	unlock := h.engine.LockAssignments()
	defer unlock()
	if err := h.engine.CheckUnassign(ctx, caller, id); err != nil {
		h.refuse(w, r, resource.KindRoleAssignment, id, err)
		return
	}
	if h.ownersRemain != nil {
		if err := h.ownersRemain(ctx, policy.Loss{Assignment: id}); err != nil {
			h.refuse(w, r, resource.KindRoleAssignment, id, err)
			return
		}
	}
	if err := h.assignments.Delete(ctx, id, false); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// permissionsView is the caller's effective permissions at a scope, Azure's
// permissions API: the permission blocks of every role that applies there.
type permissionsView struct {
	Scope       string                `json:"scope"`
	Permissions []resource.Permission `json:"permissions"`
}

func (h *AuthorizationHandler) permissions(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(ctx))
		return
	}
	at := resource.RootScope
	if q := r.URL.Query(); q.Has("scope") {
		var err error
		if at, err = parseScope(q.Get("scope")); err != nil {
			writeStoreErr(w, r, err)
			return
		}
	}
	perms, err := h.engine.EffectivePermissions(ctx, caller, at)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if perms == nil {
		perms = []resource.Permission{}
	}
	writeJSON(w, http.StatusOK, permissionsView{Scope: at.String(), Permissions: perms})
}

// listPrincipals lists the known principals, for picking whom to assign a
// role to. It's a directory of people and groups, so only callers who can
// assign roles somewhere may read it.
func (h *AuthorizationHandler) listPrincipals(w http.ResponseWriter, r *http.Request) {
	if !h.mayListPrincipals(w, r) {
		return
	}
	t := resource.PrincipalType(r.URL.Query().Get("type"))
	if t != "" && !resource.ValidPrincipalType(t) {
		writeStoreErr(w, r, fmt.Errorf("%w: unknown principal type %q", resource.ErrValidation, t))
		return
	}
	out := []principalView{}
	if t != resource.PrincipalWorkload {
		list, err := h.principals.List(r.Context(), t)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		// Whoever may only give roles somewhere isn't told who is blocked.
		seesPeople, err := allowedAt(r.Context(), policy.Action{Name: policy.ActionPeopleRead}, resource.RootScope)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		for _, p := range list {
			out = append(out, principalView{KnownPrincipal: p, Blocked: seesPeople && h.blocked != nil && p.Type == resource.PrincipalPerson && h.blocked(p.ID)})
		}
	}
	if t == "" || t == resource.PrincipalWorkload {
		wl, err := h.readableWorkloads(r.Context())
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		out = append(out, wl...)
	}
	writeJSON(w, http.StatusOK, out)
}

// principalView is a principal as the directory lists it. A workload
// (spec 036) names its Deployment, and is shown by its Component and
// Environment; its first and last seen are the Deployment's created and
// updated times, as a workload never signs in to Serendip.
type principalView struct {
	sqlite.KnownPrincipal
	Deployment string `json:"deployment,omitempty"`
	// Blocked: a person Serendip refuses (spec 040). Said here too, since
	// GET /v1/people has nobody while another provider manages them; only to
	// those who may read people.
	Blocked bool `json:"blocked,omitempty"`
}

// readableWorkloads lists the workload principals whose Deployment the
// caller may read: the directory names a Deployment, so it's filtered
// like a list of them.
func (h *AuthorizationHandler) readableWorkloads(ctx context.Context) ([]principalView, error) {
	if h.workloads == nil {
		return nil, nil
	}
	list, err := h.workloads(ctx)
	if err != nil {
		return nil, err
	}
	read := action(resource.KindDeployment, "read")
	var out []principalView
	for _, wp := range list {
		ok, err := allowedAt(ctx, read, resource.Scope{Kind: resource.KindDeployment, ID: wp.DeploymentID})
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		out = append(out, principalView{
			KnownPrincipal: sqlite.KnownPrincipal{
				Type: resource.PrincipalWorkload, ID: wp.PrincipalID,
				DisplayName: cmpOr(wp.ComponentName, wp.DeploymentName) + " in " + cmpOr(wp.EnvironmentName, wp.EnvironmentID),
				FirstSeen:   wp.CreatedAt, LastSeen: wp.UpdatedAt,
			},
			Deployment: wp.DeploymentID,
		})
	}
	return out, nil
}

// mayListPrincipals is the gate on directory data (people, groups, and
// who belongs to what): only callers who can assign roles somewhere may
// read it. It answers the refusal itself.
func (h *AuthorizationHandler) mayListPrincipals(w http.ResponseWriter, r *http.Request) bool {
	ctx := r.Context()
	caller, ok := callerFrom(ctx)
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(ctx))
		return false
	}
	write := authzAction("roleAssignments", "write")
	can, err := h.engine.GrantedAnywhere(ctx, caller, write)
	if err != nil {
		writeStoreErr(w, r, err)
		return false
	}
	if !can {
		WriteProblem(w, http.StatusForbidden, "forbidden", "missing "+write.Name+" at any scope", audit.RequestIDFrom(ctx))
		return false
	}
	return true
}

// parseScope reads "/" or "Kind/id" as a scope of a kind the API serves.
func parseScope(s string) (resource.Scope, error) {
	if s == "/" {
		return resource.RootScope, nil
	}
	kind, id, ok := strings.Cut(s, "/")
	if !ok || id == "" || strings.Contains(id, "/") {
		return resource.Scope{}, fmt.Errorf("%w: scope %q: want \"/\" or \"Kind/id\"", resource.ErrValidation, s)
	}
	if _, served := resourcePaths[resource.Kind(kind)]; !served {
		return resource.Scope{}, fmt.Errorf("%w: scope %q: unknown kind %q", resource.ErrValidation, s, kind)
	}
	return resource.Scope{Kind: resource.Kind(kind), ID: id}, nil
}

// scopeExists answers 400 unless s is "/" or an existing resource of a kind
// the API serves, so nothing is granted on a typo.
func (h *AuthorizationHandler) scopeExists(w http.ResponseWriter, r *http.Request, s resource.Scope) bool {
	if s.IsRoot() {
		return true
	}
	if _, served := resourcePaths[s.Kind]; !served {
		writeStoreErr(w, r, fmt.Errorf("%w: scope %s: unknown kind %q", resource.ErrValidation, s, s.Kind))
		return false
	}
	ok, err := h.exists(r.Context(), s.Kind, s.ID)
	if err != nil {
		writeStoreErr(w, r, err)
		return false
	}
	if !ok {
		writeStoreErr(w, r, fmt.Errorf("%w: scope %s doesn't exist", resource.ErrValidation, s))
		return false
	}
	return true
}

// refuse answers a failed assignment check: 409 for the last Owner (the
// caller may, the state forbids it), 403 for a delegation or permission
// refusal, which is audited as a refused mutation, and the store mapping
// for the rest.
func (h *AuthorizationHandler) refuse(w http.ResponseWriter, r *http.Request, kind resource.Kind, id string, err error) {
	ctx := r.Context()
	switch {
	case errors.Is(err, policy.ErrLastOwner):
		// A state refusal, not a missing permission, but an attempt to
		// remove the last Owner is worth a row all the same.
		if aerr := h.recordDenied(ctx, kind, id, "deny: "+err.Error()); aerr != nil {
			log.Printf("api: audit a refused access change (request %s): %v", audit.RequestIDFrom(ctx), aerr)
		}
		conflict(w, r, err.Error())
	case errors.Is(err, policy.ErrForbidden):
		if aerr := h.recordDenied(ctx, kind, id, "deny: "+err.Error()); aerr != nil {
			log.Printf("api: audit a refused access change (request %s): %v", audit.RequestIDFrom(ctx), aerr)
		}
		WriteProblem(w, http.StatusForbidden, "forbidden", strings.TrimPrefix(err.Error(), policy.ErrForbidden.Error()+": "), audit.RequestIDFrom(ctx))
	default:
		writeStoreErr(w, r, err)
	}
}

func conflict(w http.ResponseWriter, r *http.Request, detail string) {
	WriteProblem(w, http.StatusConflict, "conflict", detail, audit.RequestIDFrom(r.Context()))
}

// writeStoreErr maps an error to its problem response. A server-side
// failure is logged and answered generically: its text can carry store or
// policy internals.
func writeStoreErr(w http.ResponseWriter, r *http.Request, err error) {
	status, title := MapStoreError(err)
	reqID := audit.RequestIDFrom(r.Context())
	if status >= http.StatusInternalServerError {
		log.Printf("api: %s %s failed (request %s): %v", r.Method, r.URL.Path, reqID, err)
		WriteProblem(w, status, title, "the request couldn't be completed; retry later, quoting the request ID", reqID)
		return
	}
	var fe resource.FieldErrors
	if status == http.StatusBadRequest && errors.As(err, &fe) {
		writeFieldErrors(w, fe, reqID)
		return
	}
	WriteProblem(w, status, title, err.Error(), reqID)
}
