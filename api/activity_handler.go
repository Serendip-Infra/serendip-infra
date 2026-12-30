package api

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// The activity log (spec 035 plan decisions 8 and 9; Azure's Activity log):
//
//   - GET /v1/activity is a scope's entries, newest first, with what's under
//     the scope.
//   - GET /v1/activity/{id} is one entry with every change.
//
// Both are unchecked list routes, decided here. A page reads only scopes
// where the caller holds a role, so what happens elsewhere shows in no page,
// not even in its length; then each entry is decided by its kind's read
// permission where the resource is, or was. Reading nothing and there being
// nothing answer the same.

const (
	defaultActivityEntries = 50
	maxActivityEntries     = 200
	// maxListedChanges caps the changes of one entry in a list; the entry
	// itself has up to maxEntryChanges.
	maxListedChanges = 20
	maxEntryChanges  = 500
	// maxDecisionText caps the decision behind an entry: a cascade's names
	// everything it removed.
	maxDecisionText = 1000
)

type activityHandler struct {
	log    store.ActivityReader
	engine *policy.Engine
	seal   cipher.AEAD
}

func newActivityHandler(log store.ActivityReader, engine *policy.Engine) *activityHandler {
	key := make([]byte, 32)
	_, _ = rand.Read(key) // never fails (crypto/rand)
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err) // the key's length, which is fixed
	}
	seal, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}
	return &activityHandler{log: log, engine: engine, seal: seal}
}

// sealCursor is c as a client passes it back. A page can end at an entry the
// caller may not read, so where it ended is sealed. The key is this process's
// own: after a restart, paging starts again.
func (h *activityHandler) sealCursor(c audit.Cursor) string {
	if c.IsZero() {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(h.seal.Seal(nil, nil, []byte(c.String()), nil))
}

func (h *activityHandler) openCursor(s string) (audit.Cursor, error) {
	if s == "" {
		return audit.Cursor{}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return audit.Cursor{}, audit.ErrCursor
	}
	if b, err = h.seal.Open(nil, nil, b, nil); err != nil {
		return audit.Cursor{}, audit.ErrCursor
	}
	return audit.ParseCursor(string(b))
}

func (h *activityHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/activity", h.list)
	mux.HandleFunc("GET /v1/activity/{id}", h.get)
}

func activityRoutes() map[string]rule {
	return map[string]rule{
		"GET /v1/activity":      {list: true},
		"GET /v1/activity/{id}": {list: true},
	}
}

// activityView is an entry as it's answered.
type activityView struct {
	ID        string            `json:"id"`
	At        time.Time         `json:"at"`
	Actor     string            `json:"actor"`
	ActorType audit.ActorType   `json:"actorType"`
	Sponsor   string            `json:"sponsor,omitempty"`
	Interface string            `json:"interface"`
	Verb      audit.Verb        `json:"verb"`
	Result    audit.Result      `json:"result"`
	Resource  *activityResource `json:"resource,omitempty"`
	// StatusOnly: nothing but the resource's status changed.
	StatusOnly bool                `json:"statusOnly,omitempty"`
	Decision   string              `json:"decision,omitempty"`
	Cause      string              `json:"cause,omitempty"`
	RequestID  string              `json:"requestId,omitempty"`
	Changes    []audit.FieldChange `json:"changes,omitempty"`
	// MoreChanges counts the changes left out.
	MoreChanges int `json:"moreChanges,omitempty"`
}

type activityResource struct {
	Kind string `json:"kind"`
	ID   string `json:"id,omitempty"`
	Name string `json:"name,omitempty"`
}

type activityList struct {
	Entries []activityView `json:"entries"`
	// Next is the "after" of the next page; only an empty one ends the log.
	Next string `json:"next,omitempty"`
	// OlderPending: entries from before an upgrade are still being
	// prepared, and are missing until they are.
	OlderPending bool `json:"olderPending,omitempty"`
}

func (h *activityHandler) list(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q, at, err := activityQuery(r)
	if err == nil {
		if q.After, err = h.openCursor(r.URL.Query().Get("after")); err != nil {
			err = badQueryf("after: the next of an earlier answer; if Serendip restarted since, start again without it")
		}
	}
	if err != nil {
		failQuery(w, r, err)
		return
	}
	if q.Scopes, err = h.scopes(ctx, at); err != nil {
		writeStoreErr(w, r, err)
		return
	}
	q.Page = at
	q.Allow = newEntryReads(ctx).allows
	page, err := h.log.Page(ctx, q)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	out := activityList{Entries: make([]activityView, 0, len(page.Entries)), Next: h.sealCursor(page.Next)}
	for _, e := range page.Entries {
		v, err := viewEntry(ctx, e, maxListedChanges)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		out.Entries = append(out.Entries, v)
	}
	if len(q.Scopes) > 0 {
		if out.OlderPending, err = h.log.Pending(ctx); err != nil {
			writeStoreErr(w, r, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *activityHandler) get(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	e, err := h.log.Entry(ctx, r.PathValue("id"))
	if err == nil {
		var ok bool
		if ok, err = newEntryReads(ctx).allows(e); err == nil && !ok {
			// As if there were none.
			err = store.ErrNotFound
		}
	}
	if errors.Is(err, store.ErrNotFound) {
		err = store.ErrNotFound // in the same words for both
	}
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	v, err := viewEntry(ctx, e, maxEntryChanges)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// scopes are the pages to read for at: at itself when the caller holds a role
// there or above it, otherwise the scopes under it where they do. A deleted
// resource is decided where it was.
func (h *activityHandler) scopes(ctx context.Context, at resource.Scope) ([]resource.Scope, error) {
	caller, ok := callerFrom(ctx)
	if !ok {
		return nil, nil
	}
	held, err := h.engine.AssignedScopes(ctx, caller)
	if err != nil || len(held) == 0 {
		return nil, err
	}
	place, err := h.log.PlaceOf(ctx, at)
	if err != nil {
		return nil, err
	}
	chain, err := h.engine.ScopeChain(ctx, place)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(chain, func(s resource.Scope) bool { return slices.Contains(held, s) }) {
		return []resource.Scope{at}, nil
	}
	if at.IsRoot() {
		return held, nil
	}
	var under []resource.Scope
	for _, s := range held {
		up, err := h.engine.Ancestors(ctx, graph.ResourceRef{Kind: s.Kind, ID: s.ID})
		if err != nil {
			return nil, err
		}
		if slices.Contains(up, graph.ResourceRef{Kind: at.Kind, ID: at.ID}) {
			under = append(under, s)
		}
	}
	return under, nil
}

// activityReads are the read permissions of kinds without an action path of
// their own (actionPath). Any other kind falls back to an action only "*" and
// "*/read" hold.
var activityReads = map[resource.Kind]string{
	resource.KindRoleAssignment:   "serendip/authorization/roleAssignments/read",
	resource.KindRoleDefinition:   "serendip/authorization/roleDefinitions/read",
	resource.KindApproval:         "serendip/approvals/read",
	resource.KindPersonAccess:     policy.ActionPeopleRead,
	resource.KindSignInSettings:   policy.ActionSignInSettingsRead,
	resource.KindAIConnection:     policy.ActionAIConnectionRead,
	resource.KindAISettings:       policy.ActionAISettingsRead,
	resource.KindInsightsSettings: policy.ActionInsightsSettingsRead,
	resource.KindSecretsSettings:  policy.ActionSecretsSettingsRead,
	resource.KindSetup:            policy.ActionPlatformRead,
	resource.KindNodeOperation:    policy.ActionNodesRead,
	audit.KindNodeCredential:      policy.ActionNodesRead,
	audit.KindAgentChannel:        policy.ActionPlatformRead,
	audit.KindNetworkVisibility:   policy.ActionPlatformRead,
	audit.KindClusterCredential:   policy.ActionPlatformRead,
	audit.KindSignInPage:          policy.ActionPlatformRead,
	audit.KindIdentityCredential:  policy.ActionPlatformRead,
	audit.KindIdentitySetup:       policy.ActionPlatformRead,
	// A platform-wide route that was refused names no kind.
	"": policy.ActionPlatformRead,
}

func activityRead(kind resource.Kind) policy.Action {
	if _, ok := actionPath(kind); ok {
		return action(kind, "read")
	}
	if a, ok := activityReads[kind]; ok {
		return policy.Action{Name: a}
	}
	return policy.Action{Name: "serendip/" + string(kind) + "/read"}
}

// entryReads decides entries for one answer: many are about few resources.
type entryReads struct {
	ctx  context.Context
	seen map[entryRead]bool
}

type entryRead struct {
	kind resource.Kind
	at   resource.Scope
}

func newEntryReads(ctx context.Context) *entryReads {
	return &entryReads{ctx: ctx, seen: map[entryRead]bool{}}
}

func (d *entryReads) allows(e audit.Entry) (bool, error) {
	if !audit.Listed(e.Kind) {
		return false, nil
	}
	k := entryRead{e.ReadAs, e.Place}
	if ok, hit := d.seen[k]; hit {
		return ok, nil
	}
	ok, err := allowedAt(d.ctx, activityRead(k.kind), k.at)
	if err != nil {
		return false, err
	}
	d.seen[k] = ok
	return ok, nil
}

// viewEntry is e as its reader may see it: what it names that they may not
// read is hidden.
func viewEntry(ctx context.Context, e audit.Entry, most int) (activityView, error) {
	v := activityView{ID: e.ID, At: e.At, Actor: e.Actor, ActorType: e.ActorType, Sponsor: e.ActorSponsor, Interface: e.Interface,
		Verb: e.Verb, Result: e.Result, StatusOnly: e.StatusOnly, RequestID: e.RequestID}
	if e.Kind != "" {
		v.Resource = &activityResource{Kind: e.Kind, ID: e.ResourceID, Name: e.Name}
	}
	var err error
	if v.Cause, err = visibleCause(ctx, e.Cause); err != nil {
		return v, err
	}
	if e.PolicyDecision != nil {
		if v.Decision, err = visibleDecision(ctx, *e.PolicyDecision, e); err != nil {
			return v, err
		}
	}
	// Hidden first, then counted: the count is of what they may see.
	if v.Changes, err = visibleChanges(ctx, audit.Changes(e.Kind, e.Before, e.After)); err != nil {
		return v, err
	}
	if n := len(v.Changes); n > most {
		v.MoreChanges = n - most
		v.Changes = v.Changes[:most]
	}
	return v, nil
}

// visibleCause is what led to an entry: the Investigation whole, for those
// who may read it, and otherwise only what sort of thing it was. A
// conversation is its owner's alone.
func visibleCause(ctx context.Context, cause string) (string, error) {
	sort, rest, _ := strings.Cut(cause, ":")
	if sort != "investigation" {
		return sort, nil
	}
	id, _, _ := strings.Cut(rest, "/")
	ok, err := mayRead(ctx, resource.KindInvestigation, id)
	if err != nil || !ok {
		return sort, err
	}
	return cause, nil
}

// visibleChanges hides the values that name a resource the caller may not
// read, and those with something shaped like a token in them: people write
// reasons and titles. Without the route's read filter no resource may be read.
// What's hidden is one line for each field, so they can't be counted.
func visibleChanges(ctx context.Context, changes []audit.FieldChange) ([]audit.FieldChange, error) {
	out := changes[:0]
	hidden := map[string]bool{}
	for i := range changes {
		if len(tokenSpans(string(changes[i].From))) > 0 || len(tokenSpans(string(changes[i].To))) > 0 {
			changes[i].Hide()
		}
		for _, ref := range []*resource.Scope{changes[i].FromRef, changes[i].ToRef} {
			if ref == nil {
				continue
			}
			ok, err := mayRead(ctx, ref.Kind, ref.ID)
			if err != nil {
				return nil, err
			}
			if !ok {
				changes[i].Hide()
				break
			}
		}
		if changes[i].Hidden {
			if hidden[changes[i].Field] {
				continue
			}
			hidden[changes[i].Field] = true
		}
		out = append(out, changes[i])
	}
	return out, nil
}

// decisionScope matches the scopes a decision names (resource.Scope.String).
var decisionScope = regexp.MustCompile(`\b([A-Z][A-Za-z]*)/([^\s,;:()]+)`)

// visibleDecision is the decision behind e, without the IDs of scopes the
// caller may not read: it can name whatever the request did.
func visibleDecision(ctx context.Context, decision string, e audit.Entry) (string, error) {
	if len(decision) > maxDecisionText {
		decision = strings.ToValidUTF8(decision[:maxDecisionText], "")
		// Not a scope cut in half, which would name nothing it knows.
		decision = decision[:strings.LastIndexByte(decision, ' ')+1] + "…"
	}
	var failed error
	out := decisionScope.ReplaceAllStringFunc(decision, func(m string) string {
		kind, id, _ := strings.Cut(m, "/")
		at := resource.Scope{Kind: resource.Kind(kind), ID: id}
		if at == e.Place || (kind == e.Kind && id == e.ResourceID) {
			return m
		}
		ok, err := mayRead(ctx, at.Kind, at.ID)
		if err != nil {
			failed = err
		}
		if !ok {
			return kind + "/(hidden)"
		}
		return m
	})
	return out, failed
}

var (
	activityActorTypes = []string{string(audit.ActorPerson), string(audit.ActorAgent), string(audit.ActorSerendip), string(audit.ActorOther)}
	activityResults    = []string{string(audit.ResultDone), string(audit.ResultRefused), string(audit.ResultNeedsApproval)}
)

// activityQuery reads the request's scope and filters.
func activityQuery(r *http.Request) (audit.ActivityQuery, resource.Scope, error) {
	p := r.URL.Query()
	q := audit.ActivityQuery{Actor: p.Get("actor"), ActorType: audit.ActorType(p.Get("actorType")), Kind: p.Get("kind"),
		ResourceID: p.Get("resource"), Interface: p.Get("interface"), Result: audit.Result(p.Get("result")), Limit: defaultActivityEntries}
	at := resource.RootScope
	fail := func(format string, args ...any) (audit.ActivityQuery, resource.Scope, error) {
		return q, at, badQueryf(format, args...)
	}
	if s := p.Get("scope"); s != "" && s != "/" {
		kind, id, ok := strings.Cut(s, "/")
		if !ok || kind == "" || id == "" || strings.Contains(id, "/") {
			return fail("scope: / or a resource as Kind/ID")
		}
		at = resource.Scope{Kind: resource.Kind(kind), ID: id}
	}
	var err error
	if q.From, err = activityTime(p.Get("from"), 0); err != nil {
		return fail("from: a date as YYYY-MM-DD (UTC), or an RFC 3339 time")
	}
	if q.To, err = activityTime(p.Get("to"), 1); err != nil {
		return fail("to: a date as YYYY-MM-DD (UTC, included), or an RFC 3339 time")
	}
	if !q.From.IsZero() && !q.To.IsZero() && !q.To.After(q.From) {
		return fail("to: after from")
	}
	if q.ActorType != "" && !slices.Contains(activityActorTypes, string(q.ActorType)) {
		return fail("actorType: one of %s", strings.Join(activityActorTypes, ", "))
	}
	if q.Result != "" && !slices.Contains(activityResults, string(q.Result)) {
		return fail("result: one of %s", strings.Join(activityResults, ", "))
	}
	if v := p.Get("includeSerendip"); v != "" {
		if q.IncludeSerendip, err = strconv.ParseBool(v); err != nil {
			return fail("includeSerendip: true or false")
		}
	}
	// Asking for Serendip's own is asking to see it.
	if q.ActorType == audit.ActorSerendip || (q.Actor != "" && audit.TypeOfActor(q.Actor) == audit.ActorSerendip) {
		q.IncludeSerendip = true
	}
	if v := p.Get("limit"); v != "" {
		if q.Limit, err = strconv.Atoi(v); err != nil || q.Limit < 1 || q.Limit > maxActivityEntries {
			return fail("limit: a number from 1 to %d", maxActivityEntries)
		}
	}
	return q, at, nil
}

// activityTime reads a time, or a UTC day plus days; "" is no bound.
func activityTime(s string, days int) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	if day, err := resource.ParseDay(s); err == nil {
		return day.AddDate(0, 0, days), nil
	}
	return time.Parse(time.RFC3339, s)
}
