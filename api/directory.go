package api

import (
	"cmp"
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
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The identity provider's directory, read live (specs/018-agent-manager-poc
// plan.md decision 5): who can be granted a role, and a person's groups as
// they are now. When the directory can't be read, both routes answer from
// the principals seen at sign-in instead, and say so in "source".

const (
	// sourceLive marks an answer read from the identity provider just now.
	sourceLive = "live"
	// sourceSignedIn marks an answer from what principals carried when they
	// last signed in, used when the directory can't be read.
	sourceSignedIn = "signedIn"

	// maxDirectoryQuery bounds the search text.
	maxDirectoryQuery = 100
	// maxDirectoryItems bounds a fallback answer, matching the directory's
	// own bound.
	maxDirectoryItems = 50
	// directoryTimeout bounds one live read (a login and up to ten pages);
	// past it the answer comes from sign-ins instead.
	directoryTimeout = 10 * time.Second
)

// directoryItem is one person or group that can be granted a role; the
// field names match KnownPrincipal's, so clients treat both alike.
type directoryItem struct {
	Type        resource.PrincipalType `json:"type"`
	ID          string                 `json:"id"`
	DisplayName string                 `json:"displayName,omitempty"`
}

type directoryView struct {
	Source    string          `json:"source"`
	Truncated bool            `json:"truncated"`
	Items     []directoryItem `json:"items"`
}

// groupsView is a person's groups. ID is what a role assignment names.
type groupsView struct {
	Source string      `json:"source"`
	Groups []groupItem `json:"groups"`
}

type groupItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func newGroupsView(source string, groups []groupItem) groupsView {
	slices.SortFunc(groups, func(a, b groupItem) int { return cmp.Or(strings.Compare(a.Name, b.Name), strings.Compare(a.ID, b.ID)) })
	return groupsView{Source: source, Groups: nonNil(groups)}
}

// groupReader is a directory that can read one group by its ID.
type groupReader interface {
	GetGroup(ctx context.Context, id string) (identity.Group, error)
}

// assignedGroup looks up the group a new role assignment names, so that one
// naming it by its name, or a group that's gone, is refused rather than kept
// to grant nothing. A directory that can't say doesn't stand in the way: such
// an assignment grants nothing, and shows its ID.
func (h *AuthorizationHandler) assignedGroup(ctx context.Context, id string) (name string, err error) {
	d, ok := h.directory.(groupReader)
	if !ok {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()
	g, err := d.GetGroup(ctx, id)
	switch {
	case errors.Is(err, identity.ErrUnknownGroup):
		return "", fmt.Errorf("%w: principal.id: the identity provider has no group with this ID; a group's name isn't its ID (GET /v1/authorization/directory?type=group finds it)", resource.ErrValidation)
	case err != nil:
		if !errors.Is(err, identity.ErrUnsupported) {
			log.Printf("api: group %s not checked before giving it a role (request %s): %v", id, audit.RequestIDFrom(ctx), err)
		}
		return "", nil
	}
	return g.Name, nil
}

// searchDirectory answers GET /v1/authorization/directory?type=&q=.
func (h *AuthorizationHandler) searchDirectory(w http.ResponseWriter, r *http.Request) {
	if !h.mayListPrincipals(w, r) {
		return
	}
	ctx := r.Context()
	t := resource.PrincipalType(r.URL.Query().Get("type"))
	if t != resource.PrincipalPerson && t != resource.PrincipalGroup {
		writeStoreErr(w, r, fmt.Errorf("%w: type: must be person or group", resource.ErrValidation))
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) > maxDirectoryQuery {
		writeStoreErr(w, r, fmt.Errorf("%w: q: at most %d bytes", resource.ErrValidation, maxDirectoryQuery))
		return
	}
	if h.directory != nil {
		search := h.directory.People
		if t == resource.PrincipalGroup {
			search = h.directory.Groups
		}
		dctx, cancel := context.WithTimeout(ctx, directoryTimeout)
		res, err := search(dctx, q)
		cancel()
		if err == nil {
			view := directoryView{Source: sourceLive, Truncated: res.Truncated, Items: make([]directoryItem, 0, min(len(res.Items), maxDirectoryItems))}
			for _, e := range res.Items {
				if len(view.Items) == maxDirectoryItems {
					view.Truncated = true
					break
				}
				view.Items = append(view.Items, directoryItem{Type: t, ID: e.ID, DisplayName: e.Name})
			}
			writeJSON(w, http.StatusOK, view)
			return
		}
		if ctx.Err() != nil {
			return // the client has gone; nothing to answer
		}
		// The error may name provider internals: log it, answer from what
		// sign-ins recorded.
		log.Printf("api: directory search failed, answering from signed-in principals (request %s): %v", audit.RequestIDFrom(ctx), err)
	}
	known, err := h.principals.List(ctx, t)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	view := directoryView{Source: sourceSignedIn, Items: []directoryItem{}}
	lq := strings.ToLower(q)
	for _, p := range known {
		if lq != "" && !strings.Contains(strings.ToLower(p.ID), lq) && !strings.Contains(strings.ToLower(p.DisplayName), lq) {
			continue
		}
		if len(view.Items) == maxDirectoryItems {
			view.Truncated = true
			break
		}
		view.Items = append(view.Items, directoryItem{Type: p.Type, ID: p.ID, DisplayName: p.DisplayName})
	}
	writeJSON(w, http.StatusOK, view)
}

// personGroups answers GET /v1/authorization/principals/person/{id}/groups:
// the groups a person belongs to now, for checking their access.
func (h *AuthorizationHandler) personGroups(w http.ResponseWriter, r *http.Request) {
	if !h.mayListPrincipals(w, r) {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if h.directory != nil {
		dctx, cancel := context.WithTimeout(ctx, directoryTimeout)
		groups, err := h.directory.GroupsOf(dctx, id)
		cancel()
		switch {
		case err == nil:
			var items []groupItem
			for _, g := range groups {
				items = append(items, groupItem(g))
			}
			writeJSON(w, http.StatusOK, newGroupsView(sourceLive, items))
			return
		case errors.Is(err, identity.ErrUnknownSubject):
			WriteProblem(w, http.StatusNotFound, "not found", "the identity provider has no such person", audit.RequestIDFrom(ctx))
			return
		case ctx.Err() != nil:
			return // the client has gone; nothing to answer
		}
		log.Printf("api: directory groups lookup failed, answering from the last sign-in (request %s): %v", audit.RequestIDFrom(ctx), err)
	}
	known, err := h.principals.List(ctx, resource.PrincipalPerson)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	i := slices.IndexFunc(known, func(p sqlite.KnownPrincipal) bool { return p.ID == id })
	if i < 0 {
		WriteProblem(w, http.StatusNotFound, "not found", "no such person has signed in, and the identity provider can't be asked", audit.RequestIDFrom(ctx))
		return
	}
	seen, err := h.principals.List(ctx, resource.PrincipalGroup)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	var items []groupItem
	for _, id := range known[i].Groups {
		item := groupItem{ID: id, Name: id}
		if j := slices.IndexFunc(seen, func(p sqlite.KnownPrincipal) bool { return p.ID == id && p.DisplayName != "" }); j >= 0 {
			item.Name = seen[j].DisplayName
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, newGroupsView(sourceSignedIn, items))
}
