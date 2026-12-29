package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// accountHandler serves /v1/account: the caller's own (spec 040 plan decision
// 8). (Azure: My Account.)
type accountHandler struct {
	*directoryAdmin
	console *Console
}

func (h accountHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/account", h.get)
	mux.HandleFunc("POST /v1/account/password", h.setPassword)
	mux.HandleFunc("POST /v1/account/signOut", h.signOut)
}

// accountView is the caller. Managed is false when their identity provider
// manages its people itself: their password is changed there.
type accountView struct {
	personDetail
	Managed bool `json:"managed"`
	// ManagedAt is that provider's address.
	ManagedAt string `json:"managedAt,omitempty"`
	// Roles are what the caller holds, whether or not they may read who has
	// which role.
	Roles []heldRole `json:"roles"`
}

// heldRole is a role of the caller's own. Group is the one it comes through.
type heldRole struct {
	ID    string         `json:"id"` // the assignment's
	Role  string         `json:"role"`
	Scope resource.Scope `json:"scope"`
	Group *groupRef      `json:"group,omitempty"`
}

type groupRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

func (h accountHandler) roles(ctx context.Context, caller policy.Principal, groups []groupView) ([]heldRole, error) {
	all, err := h.az.engine.Assignments(ctx)
	if err != nil {
		return nil, err
	}
	out := []heldRole{}
	for _, a := range all {
		if !policy.AppliesTo(a.Spec, caller) {
			continue
		}
		role, ok, err := h.az.engine.Role(ctx, a.Spec.RoleDefinitionID)
		if err != nil {
			return nil, err
		}
		if !ok {
			continue // it grants nothing
		}
		held := heldRole{ID: a.Metadata.ID, Role: role.RoleName, Scope: a.Spec.Scope}
		if p := a.Spec.Principal; p.Type == resource.PrincipalGroup {
			held.Group = &groupRef{ID: p.ID}
			if i := slices.IndexFunc(groups, func(g groupView) bool { return g.ID == p.ID }); i >= 0 {
				held.Group.Name = groups[i].Name
			}
		}
		out = append(out, held)
	}
	return out, nil
}

// self is the caller, if they're a person. change also refuses an assistant
// and an investigation acting for one: these change who can sign in.
func (h accountHandler) self(w http.ResponseWriter, r *http.Request, change bool) (policy.Principal, bool) {
	caller, ok := callerFrom(r.Context())
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(r.Context()))
		return caller, false
	}
	why := ""
	switch {
	case caller.Type != resource.PrincipalPerson || caller.ID == "":
		why = "only a person has an account"
	case change && (caller.Via != "" || caller.Run != nil):
		why = "only the person themselves changes their account, not an assistant"
	default:
		return caller, true
	}
	if change {
		if err := h.az.recordDenied(r.Context(), resource.KindPerson, caller.ID, "deny: "+why); err != nil {
			log.Printf("api: audit a refused account change (request %s): %v", audit.RequestIDFrom(r.Context()), err)
		}
	}
	WriteProblem(w, http.StatusForbidden, "forbidden", why, audit.RequestIDFrom(r.Context()))
	return caller, false
}

func (h accountHandler) get(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.self(w, r, false)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), directoryTimeout)
	defer cancel()
	d, err := h.detail(ctx, caller.ID)
	if errors.Is(err, identity.ErrUnsupported) {
		known, err := h.seen(ctx)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		p := known[caller.ID]
		d = personDetail{personView: personView{ID: caller.ID, Username: p.DisplayName}, Groups: []groupView{}}
		for _, g := range caller.Groups {
			d.Groups = append(d.Groups, groupView{ID: g, Name: g})
		}
		h.answer(w, r, caller, accountView{personDetail: d, ManagedAt: h.providerAddress()})
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.answer(w, r, caller, accountView{personDetail: d, Managed: true})
}

func (h accountHandler) answer(w http.ResponseWriter, r *http.Request, caller policy.Principal, v accountView) {
	var err error
	if v.Roles, err = h.roles(r.Context(), caller, v.Groups); err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// passwordChanged answers a new password. SignedOut false: earlier sign-ins
// couldn't be ended, so do that by itself.
type passwordChanged struct {
	SignedOut bool `json:"signedOut"`
}

// setPassword sets the caller's own password, within 5 minutes of proving the
// old one: at GET /auth/confirm for the console, in SignInProofHeader for a
// bearer token. Everyone signed in as them signs in again.
func (h accountHandler) setPassword(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.self(w, r, true)
	if !ok {
		return
	}
	reqID := audit.RequestIDFrom(r.Context())
	var body struct {
		Password string `json:"password"`
	}
	if !decodeStrict(w, r, &body) {
		return
	}
	password := []byte(body.Password)
	if err := identity.ValidateAdminPassword(password); err != nil {
		WriteProblem(w, http.StatusBadRequest, "validation failed", strings.TrimPrefix(err.Error(), identity.ErrInvalidFirstAdmin.Error()+": "), reqID)
		return
	}
	// After the password's own mistakes: nobody enters the old one for a new
	// one that can't be used.
	if h.console.refuseUnproved(w, r, "changing your password takes entering the old one", h.az.recordDenied, resource.KindPerson, caller.ID) {
		return
	}
	pm, _, err := h.manage()
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), manageTimeout)
	defer cancel()
	token, ok := bearerToken(r) // the person's own, or self had refused them
	if !ok {
		if token, err = h.console.accessToken(ctx); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	known, err := h.seen(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	name := known[caller.ID].DisplayName
	d := sqlite.DirectoryChange{Kind: resource.KindPerson, ID: caller.ID, Name: name, What: "ownPassword", Spec: resource.PersonEntry{Username: name}}
	err = h.write(ctx, d, func() (string, error) { return "", pm.SetOwnPassword(ctx, token, password) })
	if errors.Is(err, identity.ErrInvalidCredential) {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "the identity provider doesn't take your sign-in any more; sign in again, then try once more", reqID)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// An earlier link would let whoever has it choose another.
	unlock := h.az.engine.LockAssignments()
	defer unlock()
	if _, err := h.cancelLinks(ctx, resource.PrincipalRef{Type: resource.PrincipalPerson, ID: caller.ID}); err != nil {
		log.Printf("api: an earlier password link of person %s may still work (request %s): %v", caller.ID, reqID, err)
	}
	out := passwordChanged{SignedOut: true}
	if _, err := h.writer.SignOut(ctx, caller.ID); err != nil {
		log.Printf("api: person %s changed their password, and their earlier sign-ins couldn't be ended (request %s): %v", caller.ID, reqID, err)
		out.SignedOut = false
	}
	writeJSON(w, http.StatusOK, out)
}

// signOut ends every sign-in the caller has, this one too.
func (h accountHandler) signOut(w http.ResponseWriter, r *http.Request) {
	caller, ok := h.self(w, r, true)
	if !ok {
		return
	}
	c, ok := h.beginAny(w, r)
	if !ok {
		return
	}
	defer c.end()
	pa, err := h.writer.SignOut(c.ctx, caller.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, accessView{ID: caller.ID, Blocked: pa.Spec.Blocked, SignIns: signInsOf(pa)})
}
