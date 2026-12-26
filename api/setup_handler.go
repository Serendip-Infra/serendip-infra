package api

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/buildinfo"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/provider"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The setup routes (spec 033). GET /v1/setup answers without sign-in, with
// the state alone, so the console knows whether to show the wizard. The
// rest need the setup code (setupOnly), or, after the install, a role.

// SetupStateView is GET /v1/setup's answer without sign-in: the state, and
// while it's installing, each capability's and package's progress without
// the backends' messages (GET /v1/setup/progress has those, for the code's
// holder).
type SetupStateView struct {
	State    resource.SetupState `json:"state"`
	Progress *SetupProgress      `json:"progress,omitempty"`
	// Version is serendipd's build stamp (buildinfo), so the wizard and an
	// install script can say which build answers. Without sign-in it's
	// answered on loopback only (RP-294).
	Version string `json:"version,omitempty"`
	// Record is what setup chose, when and by whom: only for a signed-in
	// caller who may read it (Reader at "/"), once it's confirmed.
	Record *SetupRecord `json:"record,omitempty"`
}

// SetupRecord is what an install's setup chose, when and by whom (spec 033
// criterion 17). It never holds the setup code's hash or a password.
type SetupRecord struct {
	Choices     *resource.SetupChoices `json:"choices,omitempty"`
	ConfirmedAt *time.Time             `json:"confirmedAt,omitempty"`
	ConfirmedBy string                 `json:"confirmedBy,omitempty"`
	InstalledAt *time.Time             `json:"installedAt,omitempty"`
	FinishedAt  *time.Time             `json:"finishedAt,omitempty"`
	FinishedBy  string                 `json:"finishedBy,omitempty"`
	// Adopted says why an install from before setup was recorded counts
	// as set up: it has no choices.
	Adopted string `json:"adopted,omitempty"`
}

// recordOf is s's record, or nil before anything was confirmed or adopted.
func recordOf(s *resource.Setup) *SetupRecord {
	if s == nil || (s.ConfirmedAt == nil && s.Adopted == "") {
		return nil
	}
	return &SetupRecord{Choices: s.Choices, ConfirmedAt: s.ConfirmedAt, ConfirmedBy: s.ConfirmedBy, InstalledAt: s.InstalledAt,
		FinishedAt: s.FinishedAt, FinishedBy: s.FinishedBy, Adopted: s.Adopted}
}

// SetupSession is GET /v1/setup/session's answer: the code works.
type SetupSession struct {
	State resource.SetupState `json:"state"`
	Actor string              `json:"actor"`
}

func setupRoutes() map[string]rule {
	return map[string]rule{
		"GET /v1/setup/session": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		"GET /v1/setup/options": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		// Review checks a draft and writes nothing.
		"POST /v1/setup/review": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		// Confirm records the choices and starts the install.
		"POST /v1/setup/confirm": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		"GET /v1/setup/progress": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		// GET /v1/setup with a credential: anyone signed in gets what the
		// public answer has; a Reader at "/" also gets the record, which the
		// handler decides.
		"GET /v1/setup": {authOnly: true, target: targetRoot, kind: resource.KindSetup},
		// Finish ends setup: an Owner at "/".
		"POST /v1/setup/finish": {action: policy.Action{Name: policy.ActionSetupFinish}, target: targetRoot, kind: resource.KindSetup},
		// The wizard's HTTPS check changes nothing (spec 034).
		"POST /v1/setup/https/check": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
	}
}

type setupHandler struct {
	codes *setupCodes
	// sources, caps, provs and packages are what options and review read.
	sources  SetupSources
	caps     store.Store[resource.CapabilitySpec, resource.CapabilityStatus]
	provs    store.Store[resource.ProviderSpec, resource.ProviderStatus]
	packages reconcile.Catalogue

	// Confirm's: the store, the gate it opens, the package instances it
	// writes and the first administrator it sets; registry is progress's.
	db         *sql.DB
	gate       *reconcile.SetupGate
	instances  store.Store[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus]
	firstAdmin identity.FirstAdmin
	registry   *provider.Registry
	// restorer runs the wizard's restore; nil answers 503.
	restorer SetupRestorer
	// https is the HTTPS routes' handler: the page's options, its check
	// and the staging of confirm's secrets (spec 034).
	https *httpsHandler
	now   func() time.Time
	// mu is held through confirm and finish, so each sees the other's state.
	mu sync.Mutex
}

// newSetupHandler is the setup handler without its stores, which
// registerAPI gives it.
func newSetupHandler(db *sql.DB, registry *provider.Registry, o serverOptions) *setupHandler {
	return &setupHandler{codes: o.setup, sources: o.setupSources, packages: o.packages, db: db, gate: o.setupGate,
		firstAdmin: o.firstAdmin, registry: registry, restorer: o.setupRestorer, https: o.httpsH, now: time.Now}
}

func (h *setupHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/setup/session", h.session)
	mux.HandleFunc("GET /v1/setup/options", h.options)
	mux.HandleFunc("POST /v1/setup/review", h.review)
	mux.HandleFunc("POST /v1/setup/confirm", h.confirm)
	mux.HandleFunc("GET /v1/setup/progress", h.progressDetail)
	mux.HandleFunc("GET /v1/setup", h.signedInState)
	mux.HandleFunc("POST /v1/setup/finish", h.finish)
	mux.HandleFunc("POST /v1/setup/https/check", h.httpsCheck)
	mux.HandleFunc("POST /v1/setup/restore/look", h.restoreLook)
	mux.HandleFunc("POST /v1/setup/restore", h.restoreStart)
	mux.HandleFunc("GET /v1/setup/restore", h.restoreProgress)
}

// stateHandler is GET /v1/setup: a request with a bearer token, or the
// console's live session cookie with its CSRF header, goes through sign-in
// (signedIn: the /v1 subtree) for the record; any other is answered
// without sign-in. A wrong bearer token is a 401, as anywhere in /v1. A setup code is the latter: it reads the record from
// nowhere.
func (h *setupHandler) stateHandler(signedIn http.Handler, console *Console) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, bearer := bearerToken(r)
		cookie := false
		if console != nil && r.Header.Get(CSRFHeader) != "" {
			// An ended session gets the public answer, not a 401: the
			// console asks this before it knows whether to sign in.
			if ck, err := r.Cookie(sessionCookieName(r)); err == nil && ck.Value != "" && console.Sessions.lookup(ck.Value) != nil {
				cookie = true
			}
		}
		if bearer || cookie {
			signedIn.ServeHTTP(w, r)
			return
		}
		apiHardening(http.HandlerFunc(h.publicState)).ServeHTTP(w, r)
	})
}

// signedInState is GET /v1/setup for a signed-in caller: the public answer,
// plus the record for one who may read it.
func (h *setupHandler) signedInState(w http.ResponseWriter, r *http.Request) {
	s := h.current()
	p, err := h.progress(r.Context(), s, false)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	out := SetupStateView{State: h.codes.state(), Progress: p, Version: buildinfo.Version()}
	if rec := recordOf(s); rec != nil {
		ok, err := allowedAt(r.Context(), policy.Action{Name: policy.ActionSetupRead}, resource.RootScope)
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		if ok {
			out.Record = rec
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// finish is POST /v1/setup/finish: an installed setup is done (plan
// decision 9). The audit row names who finished it.
func (h *setupHandler) finish(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, err := sqlite.Setup(ctx, h.db)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if cur == nil || cur.State != resource.SetupInstalled {
		st := resource.SetupDone
		if cur != nil {
			st = cur.State
		}
		conflict(w, r, fmt.Sprintf("setup is %s: it's finished once, after every required capability is ready", st))
		return
	}
	now := h.now().UTC()
	next := *cur
	next.State, next.FinishedAt, next.FinishedBy = resource.SetupDone, &now, audit.ActorFrom(ctx)
	saved, err := sqlite.SaveSetup(ctx, h.db, next)
	if err != nil {
		if errors.Is(err, store.ErrConflict) || errors.Is(err, sqlite.ErrSetupMove) {
			// serendipd finished it on its own in between (24 h).
			conflict(w, r, "setup was finished meanwhile")
			return
		}
		writeStoreErr(w, r, err)
		return
	}
	if h.codes != nil && h.codes.access.Saved != nil {
		h.codes.access.Saved(saved)
	}
	writeJSON(w, http.StatusOK, SetupStateView{State: saved.State, Record: recordOf(&saved), Version: buildinfo.Version()})
}

// publicState is GET /v1/setup, mounted outside the authenticated subtree.
// The build stamp goes only to a caller on this machine (RP-294): once the
// console is served over HTTPS to other machines, they'd learn the exact
// commit without signing in.
func (h *setupHandler) publicState(w http.ResponseWriter, r *http.Request) {
	p, err := h.progress(r.Context(), h.current(), false)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	out := SetupStateView{State: h.codes.state(), Progress: p}
	if fromLoopback(r) {
		out.Version = buildinfo.Version()
	}
	writeJSON(w, http.StatusOK, out)
}

func (h *setupHandler) session(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, SetupSession{State: h.codes.state(), Actor: audit.ActorFrom(r.Context())})
}
