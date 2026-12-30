package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Managing people and groups at the identity provider (spec 040, ADR 0037).
// These handlers are the one place that writes to it from a request: each
// write is checked by core/policy under the lock on role assignments, recorded
// before it's made, and read back by the provider. A removal goes through its
// Approval instead.

const (
	// manageTimeout bounds one change, which finishes even when whoever asked
	// for it goes away: half of one is worse.
	manageTimeout = 40 * time.Second
	// directoryPage and maxDirectoryPage are a list's entries.
	directoryPage, maxDirectoryPage = 50, 100
	// PasswordLinkLife is how long a password link may work, with an hour for
	// clocks that differ, until the provider says.
	PasswordLinkLife = 25 * time.Hour
)

// ProblemManagedElsewhere is the problem type of a request to manage people or
// groups that the identity provider doesn't let Serendip manage.
const ProblemManagedElsewhere = "urn:serendip:problem:people-managed-elsewhere"

// directoryAdmin is what the people, groups and account handlers share.
type directoryAdmin struct {
	az *AuthorizationHandler
	// managers is nil without an identity provider.
	managers reconcile.DirectoryManagers
	access   *identity.Access
	accesses reconcile.PersonAccessStore
	writer   *reconcile.PersonAccessWriter
	atomic   store.Atomic
	records  *sqlite.DirectoryRecords
	// issuer names the identity provider for people it manages itself; may
	// be nil.
	issuer func() string
	now    func() time.Time
}

func (h *directoryAdmin) manage() (identity.PeopleManager, identity.GroupManager, error) {
	if h.managers == nil {
		return nil, nil, identity.ErrUnsupported
	}
	pm, gm, err := h.managers()
	if err != nil {
		return nil, nil, err
	}
	if h.az.members != nil {
		gm = h.az.members.Managing(gm) // so a change counts at the next request
	}
	return pm, gm, nil
}

// change is one change under way: it holds the lock on role assignments.
type change struct {
	ctx    context.Context
	caller policy.Principal
	pm     identity.PeopleManager
	gm     identity.GroupManager
	end    func()
}

// begin starts a change, or answers why it can't be. end must be called.
func (h *directoryAdmin) begin(w http.ResponseWriter, r *http.Request) (*change, bool) {
	c, ok := h.beginAny(w, r)
	if !ok {
		return nil, false
	}
	var err error
	if c.pm, c.gm, err = h.manage(); err == nil && h.az.members != nil && !h.az.members.IsByID() {
		// Role assignments may still name groups: the checks would miss them.
		err = fmt.Errorf("groups still go by name: %w", reconcile.ErrProviderNotReady)
	}
	if err != nil {
		c.end()
		h.fail(w, r, err)
		return nil, false
	}
	return c, true
}

// beginAny is begin for what Serendip does by itself, whoever manages the
// people: pm and gm aren't set.
func (h *directoryAdmin) beginAny(w http.ResponseWriter, r *http.Request) (*change, bool) {
	caller, ok := callerFrom(r.Context())
	if !ok {
		WriteProblem(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", audit.RequestIDFrom(r.Context()))
		return nil, false
	}
	unlock := h.az.engine.LockAssignments()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), manageTimeout)
	return &change{ctx: ctx, caller: caller, end: func() { cancel(); unlock() }}, true
}

// write makes one change at the provider: recorded before, and after with how
// it went. id is what it was made on, for one that had none before.
func (h *directoryAdmin) write(ctx context.Context, d sqlite.DirectoryChange, do func() (id string, err error)) error {
	if err := h.records.Record(ctx, d, sqlite.ChangeStarted); err != nil {
		return err // no record, no write
	}
	id, err := do()
	d.ID = cmp.Or(id, d.ID)
	state := sqlite.ChangeDone
	if err != nil { // with an ID too: made, but not as asked
		state = sqlite.ChangeFailed
	}
	if rerr := h.records.Record(ctx, d, state); rerr != nil {
		log.Printf("api: how %s of %s %s went isn't recorded, its start is (request %s): %v", d.What, d.Kind, d.ID, audit.RequestIDFrom(ctx), rerr)
	}
	return err
}

// providerAddress is the identity provider's, "" when unknown.
func (h *directoryAdmin) providerAddress() string {
	if h.issuer == nil {
		return ""
	}
	return h.issuer()
}

// explain is an error as it's answered. Nothing in a 5xx comes from err.
func (h *directoryAdmin) explain(err error) Problem {
	switch {
	case errors.Is(err, identity.ErrUnknownSubject):
		return Problem{Status: http.StatusNotFound, Title: "not found", Detail: "the identity provider has no such person"}
	case errors.Is(err, identity.ErrUnknownGroup):
		return Problem{Status: http.StatusNotFound, Title: "not found", Detail: "the identity provider has no such group"}
	case errors.Is(err, identity.ErrTaken):
		return Problem{Status: http.StatusConflict, Title: "conflict", Detail: "the username, email or name is in use already. If you just tried this and got no answer, it may have worked: look in the list"}
	case errors.Is(err, identity.ErrInvalidEntry):
		return Problem{Status: http.StatusBadRequest, Title: "validation failed", Detail: "the identity provider doesn't take these values"}
	case errors.Is(err, identity.ErrProviderManaged):
		return Problem{Status: http.StatusConflict, Title: "conflict", Detail: "this group controls the identity provider itself, so it can't be changed here"}
	case errors.Is(err, identity.ErrUnsupported):
		where := "your identity provider"
		if at := h.providerAddress(); at != "" {
			where += " (" + at + ")"
		}
		return Problem{Type: ProblemManagedElsewhere, Status: http.StatusNotImplemented, Title: "managed elsewhere", Detail: "people and groups are managed in " + where + ", not here"}
	case errors.Is(err, reconcile.ErrProviderNotReady), errors.Is(err, context.DeadlineExceeded):
		return Problem{Status: http.StatusServiceUnavailable, Title: "identity provider not ready",
			Detail: "the identity provider didn't answer as it should. If this was a change, it may have been made: look before you try again"}
	case errors.Is(err, policy.ErrForbidden):
		return Problem{Status: http.StatusForbidden, Title: "forbidden", Detail: strings.TrimPrefix(err.Error(), policy.ErrForbidden.Error()+": ")}
	}
	status, title := MapStoreError(err)
	p := Problem{Status: status, Title: title, Detail: err.Error()}
	if status >= http.StatusInternalServerError {
		p.Detail = "the request couldn't be completed; retry later, quoting the request ID"
	}
	return p
}

func (h *directoryAdmin) fail(w http.ResponseWriter, r *http.Request, err error) {
	p := h.explain(err)
	p.Instance = audit.RequestIDFrom(r.Context())
	if p.Status >= http.StatusInternalServerError && !errors.Is(err, identity.ErrUnsupported) {
		log.Printf("api: %s %s failed (request %s): %v", r.Method, r.URL.Path, p.Instance, err)
	}
	writeProblem(w, p)
}

// refuse answers a check that failed: recorded when it's a refusal.
func (h *directoryAdmin) refuse(w http.ResponseWriter, r *http.Request, kind resource.Kind, id string, err error) {
	if errors.Is(err, policy.ErrLastOwner) || errors.Is(err, policy.ErrForbidden) {
		h.az.refuse(w, r, kind, id, err)
		return
	}
	h.fail(w, r, err)
}

// target reads the person and everything the checks ask of them, now.
func (h *directoryAdmin) target(ctx context.Context, c *change, id string) (identity.Person, []identity.Group, policy.Target, error) {
	t := policy.Target{ID: id}
	p, err := c.pm.GetPerson(ctx, id)
	if err != nil {
		return p, nil, t, err
	}
	t.ProviderManaged = p.ProviderManaged
	groups, err := c.gm.GroupsOfPerson(ctx, id)
	for _, g := range groups {
		if err != nil {
			break
		}
		t.ProviderManaged = t.ProviderManaged || g.ProviderManaged
		var reach []string
		if reach, err = c.gm.GroupReach(ctx, g.ID); err == nil {
			t.Groups = append(t.Groups, reach...)
		}
	}
	if err != nil {
		log.Printf("api: the groups of person %s can't be read, so they count as protected (request %s): %v", id, audit.RequestIDFrom(ctx), err)
		t.GroupsUnknown = true
	}
	slices.Sort(t.Groups)
	t.Groups = slices.Compact(t.Groups)
	return p, groups, t, nil
}

// seen is when each person last signed in to Serendip, and as what.
func (h *directoryAdmin) seen(ctx context.Context) (map[string]sqlite.KnownPrincipal, error) {
	list, err := h.az.principals.List(ctx, resource.PrincipalPerson)
	if err != nil {
		return nil, err
	}
	out := make(map[string]sqlite.KnownPrincipal, len(list))
	for _, p := range list {
		out[p.ID] = p
	}
	return out, nil
}

// ownerPeople answers policy.CheckOwnersRemain, for one change.
type ownerPeople struct {
	h        *directoryAdmin
	signedIn map[string]sqlite.KnownPrincipal
	removing map[resource.Scope]bool
}

var _ policy.OwnerPeople = (*ownerPeople)(nil)

func (o *ownerPeople) load(ctx context.Context) (err error) {
	if o.signedIn == nil {
		if o.removing, err = o.h.records.Removing(ctx); err == nil {
			o.signedIn, err = o.h.seen(ctx)
		}
	}
	return err
}

// DirectMembers leaves out who is being taken out. An identity provider whose
// groups can't be listed is asked nothing: whoever had the group at their last
// sign-in counts.
func (o *ownerPeople) DirectMembers(ctx context.Context, group string) ([]string, error) {
	if err := o.load(ctx); err != nil {
		return nil, err
	}
	var out []string
	_, gm, err := o.h.manage()
	if errors.Is(err, identity.ErrUnsupported) {
		for id, p := range o.signedIn {
			if slices.Contains(p.Groups, group) {
				out = append(out, id)
			}
		}
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	for offset := 0; ; {
		page, err := gm.GroupMembers(ctx, group, identity.Page{Offset: offset, Limit: maxDirectoryPage})
		if errors.Is(err, identity.ErrUnknownGroup) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if page.Truncated {
			return nil, fmt.Errorf("group %s has more members than can be read", group)
		}
		for _, m := range page.Items {
			if !o.removing[resource.Scope{Kind: resource.KindGroupMembership, ID: resource.MembershipID(group, m.ID)}] {
				out = append(out, m.ID)
			}
		}
		if offset += len(page.Items); len(page.Items) == 0 || offset >= page.Total {
			return out, nil
		}
	}
}

func (o *ownerPeople) CanSignIn(ctx context.Context, person string) (bool, error) {
	if o.h.access.Blocked(person) {
		return false, nil
	}
	if err := o.load(ctx); err != nil {
		return false, err
	}
	if _, ok := o.signedIn[person]; !ok {
		return false, nil
	}
	pm, _, err := o.h.manage()
	if errors.Is(err, identity.ErrUnsupported) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := pm.GetPerson(ctx, person); errors.Is(err, identity.ErrUnknownSubject) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

// ownersRemain refuses a loss that leaves no person as Owner. The caller holds
// the lock.
func (h *directoryAdmin) ownersRemain(ctx context.Context, loss policy.Loss) error {
	return h.az.engine.CheckOwnersRemain(ctx, loss, &ownerPeople{h: h})
}

// removing says whether the removal of any of these isn't finished.
func (h *directoryAdmin) removing(ctx context.Context, any ...resource.Scope) (bool, error) {
	open, err := h.records.Removing(ctx)
	return slices.ContainsFunc(any, func(s resource.Scope) bool { return open[s] }), err
}

// beingRemoved answers 409 while the removal of any of these isn't finished.
func (h *directoryAdmin) beingRemoved(w http.ResponseWriter, r *http.Request, any ...resource.Scope) bool {
	open, err := h.removing(r.Context(), any...)
	switch {
	case err != nil:
		h.fail(w, r, err)
	case open:
		conflict(w, r, "this is still being removed; try again in a moment. Serendip keeps trying until it's done")
	}
	return open || err != nil
}

// sponsored are the agents that p sponsors: they'd act for nobody.
func (h *directoryAdmin) sponsored(ctx context.Context, p resource.PrincipalRef) ([]string, error) {
	all, err := h.az.engine.Assignments(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range all {
		if s := a.Spec.Principal.Sponsor; s != nil && s.Type == p.Type && s.ID == p.ID && !slices.Contains(out, a.Spec.Principal.ID) {
			out = append(out, a.Spec.Principal.ID)
		}
	}
	slices.Sort(out)
	return out, nil
}

// sponsors answers 409 when p still sponsors agents.
func (h *directoryAdmin) sponsors(w http.ResponseWriter, r *http.Request, p resource.PrincipalRef) bool {
	agents, err := h.sponsored(r.Context(), p)
	if err != nil {
		h.fail(w, r, err)
		return true
	}
	if len(agents) > 0 {
		conflict(w, r, "still the sponsor of these agents, so give each another sponsor first: "+strings.Join(agents, ", "))
		return true
	}
	return false
}

// decided is ctx with the decision that lets the caller do a at the scope, for
// the entry of a write that its route's rule isn't about.
func (h *directoryAdmin) decided(ctx context.Context, caller policy.Principal, a string, at resource.Scope) context.Context {
	d, err := h.az.engine.Decide(ctx, caller, policy.Action{Name: a}, at)
	if err != nil {
		return ctx
	}
	return audit.WithPolicyDecision(ctx, d.Describe(policy.Action{Name: a}, at))
}

// cancelLinks ends the password links of whoever is about to get more access:
// whoever made one could still use it, and have that access. to are people, and
// groups for everyone in them. It answers how many of them to make again: those of
// people who weren't active since theirs was made. Serendip isn't told when a
// link is used, and whoever is active can sign in without one.
func (h *directoryAdmin) cancelLinks(ctx context.Context, to ...resource.PrincipalRef) (int, error) {
	people, groups := map[string]bool{}, map[string]bool{}
	for _, p := range to {
		switch p.Type {
		case resource.PrincipalPerson:
			people[p.ID] = true
		case resource.PrincipalGroup:
			groups[p.ID] = true
		}
	}
	live, err := h.records.PasswordLinks(ctx, h.now())
	if err != nil {
		return 0, err
	}
	if len(groups) == 0 {
		maps.DeleteFunc(live, func(id string, _ time.Time) bool { return !people[id] })
	}
	if len(live) == 0 {
		return 0, nil
	}
	known, err := h.seen(ctx)
	if err != nil {
		return 0, err
	}
	pm, gm, err := h.manage()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), manageTimeout)
	defer cancel()
	c := &change{pm: pm, gm: &reachOnce{GroupManager: gm, known: map[string][]string{}}}
	n := 0
	for _, id := range slices.Sorted(maps.Keys(live)) {
		person, _, t, err := h.target(ctx, c, id)
		if errors.Is(err, identity.ErrUnknownSubject) {
			continue
		}
		if err != nil {
			return n, err
		}
		if !people[id] && !t.GroupsUnknown && !slices.ContainsFunc(t.Groups, func(g string) bool { return groups[g] }) {
			continue
		}
		// A new link, which nobody is given, is what ends the old one.
		if err := h.write(ctx, personChange(person, "cancelPasswordLink"), func() (string, error) {
			_, err := pm.PasswordLink(ctx, id)
			return "", err
		}); err != nil {
			return n, err
		}
		if err := h.records.PasswordLinkGone(ctx, id); err != nil {
			return n, err
		}
		if !known[id].LastSeen.After(live[id].Add(-PasswordLinkLife)) {
			n++
		}
	}
	return n, nil
}

// reachOnce asks for each group's reach once: the provider reads every group
// for it. It's for one call under the lock on role assignments.
type reachOnce struct {
	identity.GroupManager
	known map[string][]string
}

func (o *reachOnce) GroupReach(ctx context.Context, id string) ([]string, error) {
	if reach, ok := o.known[id]; ok {
		return reach, nil
	}
	reach, err := o.GroupManager.GroupReach(ctx, id)
	if err == nil {
		o.known[id] = reach
	}
	return reach, err
}

// hasRoles says whether any of the groups has a role.
func (h *directoryAdmin) hasRoles(ctx context.Context, groups []string) (bool, error) {
	all, err := h.az.engine.Assignments(ctx)
	return slices.ContainsFunc(all, func(a resource.RoleAssignment) bool {
		return a.Spec.Principal.Type == resource.PrincipalGroup && slices.Contains(groups, a.Spec.Principal.ID)
	}), err
}

func personChange(p identity.Person, what string) sqlite.DirectoryChange {
	return sqlite.DirectoryChange{Kind: resource.KindPerson, ID: p.ID, Name: p.Username, What: what, Spec: resource.PersonEntry{Username: p.Username, Name: p.Name}}
}

// listView is one page of a list from the identity provider.
type listView[T any] struct {
	Items []T `json:"items"`
	Total int `json:"total"`
	// Truncated: there are more than could be searched.
	Truncated bool `json:"truncated"`
}

// pageOf reads ?q=, ?offset= and ?limit=.
func pageOf(w http.ResponseWriter, r *http.Request) (query string, page identity.Page, ok bool) {
	q := r.URL.Query()
	query = strings.TrimSpace(q.Get("q"))
	page.Limit = directoryPage
	if len(query) > maxDirectoryQuery {
		writeStoreErr(w, r, fmt.Errorf("%w: q: at most %d bytes", resource.ErrValidation, maxDirectoryQuery))
		return "", page, false
	}
	for _, f := range []struct {
		name        string
		into        *int
		least, most int
	}{{"offset", &page.Offset, 0, 1_000_000}, {"limit", &page.Limit, 1, maxDirectoryPage}} {
		if s := q.Get(f.name); s != "" {
			n, err := strconv.Atoi(s)
			if err != nil || n < f.least || n > f.most {
				writeStoreErr(w, r, fmt.Errorf("%w: %s: a whole number from %d to %d", resource.ErrValidation, f.name, f.least, f.most))
				return "", page, false
			}
			*f.into = n
		}
	}
	return query, page, true
}

// directoryID reads an ID from the path; one that can't be anyone's is a 404.
func (h *directoryAdmin) directoryID(w http.ResponseWriter, r *http.Request, name string, unknown error) (string, bool) {
	id := r.PathValue(name)
	if !resource.ValidDirectoryID(id) {
		h.fail(w, r, unknown)
		return "", false
	}
	return id, true
}
