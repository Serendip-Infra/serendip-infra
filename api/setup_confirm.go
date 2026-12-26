package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"

	"github.com/serendip-infra/serendip-infra/buildinfo"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/identity"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Confirm and progress (spec 033 plan decision 9). Confirm runs review's
// checks again, stores the first administrator's password where the
// Identity provider's install reads it, then records the choices, the
// capabilities' defaults and the chosen packages in one transaction, and
// opens the setup gate: the held-back platform installs. GET /v1/setup then
// shows each required capability's readiness and each chosen package's,
// until every capability is ready and serendipd moves the state to
// installed.

// WithFirstAdmin gives setup's confirm the Identity provider's first
// administrator. Without it confirm answers 503.
func WithFirstAdmin(f identity.FirstAdmin) ServerOption {
	return func(o *serverOptions) { o.firstAdmin = f }
}

// SetupConfirmed is POST /v1/setup/confirm's answer. Password is set only
// when it was generated: this is the one time it's shown.
type SetupConfirmed struct {
	State    resource.SetupState   `json:"state"`
	Choices  resource.SetupChoices `json:"choices"`
	Password string                `json:"password,omitempty"`
}

// SetupProgressItem is one capability's or package's progress. Message is
// given only to the setup code's holder: it can carry a backend's words.
type SetupProgressItem struct {
	Name    string `json:"name"`
	Ready   bool   `json:"ready"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// SetupProgress is the install's progress, while it's installing.
type SetupProgress struct {
	Capabilities []SetupProgressItem `json:"capabilities"`
	Packages     []SetupProgressItem `json:"packages"`
}

// errSetupNotConfirmable is a confirm in a state other than notSetUp.
var errSetupNotConfirmable = errors.New("not confirmable")

func (h *setupHandler) confirm(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	reqID := audit.RequestIDFrom(ctx)
	var d SetupDraft
	if !decodeBody(w, r, &d) {
		return
	}
	// One confirm at a time: the second sees the first's state.
	h.mu.Lock()
	defer h.mu.Unlock()
	cur, err := sqlite.Setup(ctx, h.db)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if cur == nil || cur.State != resource.SetupNotSetUp {
		st := resource.SetupState("")
		if cur != nil {
			st = cur.State
		}
		conflict(w, r, fmt.Sprintf("setup is %s: it's confirmed once, while the install isn't set up", st))
		return
	}
	if h.firstAdmin == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "first administrator unavailable",
			"the sign-in service can't take the first administrator here: is a cluster configured?", reqID)
		return
	}
	f, err := h.facts(ctx)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	rv := review(f, d)
	if !rv.OK {
		errs := make(resource.FieldErrors, 0, len(rv.Failures))
		for _, x := range rv.Failures {
			errs = append(errs, resource.FieldError{Field: x.Field, Detail: x.Reason})
		}
		writeFieldErrors(w, errs, reqID)
		return
	}
	// Read before the transaction: inside it, only tx may touch the store.
	caps, err := h.caps.List(ctx, store.ListOptions{})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}

	password := []byte(d.Admin.Password)
	if d.Admin.Generate {
		if password, err = identity.GeneratePassword(); err != nil {
			log.Printf("api: setup: generate a password (request %s): %v", reqID, err)
			writeStoreErr(w, r, err)
			return
		}
	}
	defer clear(password)
	// Before the transaction: it may be repeated until the provider is
	// installed, and nothing installs it until the gate opens below.
	if err := h.firstAdmin.SetFirstAdmin(ctx, rv.Choices.AdminUsername, password); err != nil {
		if errors.Is(err, identity.ErrFirstAdminExists) {
			conflict(w, r, "the sign-in service is already installed with its administrator, so this install can't be set up afresh: "+
				"a fresh setup needs a new cluster (uninstall and install again, operations.md \"Installing\")")
			return
		}
		log.Printf("api: setup: store the first administrator (request %s): %v", reqID, err)
		WriteProblem(w, http.StatusServiceUnavailable, "first administrator not stored",
			"the first administrator's password couldn't be stored for the sign-in service; nothing was changed, try again", reqID)
		return
	}

	// The HTTPS choice's secrets, as review checked it (spec 034).
	var httpsChoice *preparedSetupHTTPS
	if d.HTTPS != nil && rv.Choices.HTTPS != nil {
		p, err := prepareSetupHTTPS(h.https.o.Settings, d.HTTPS, h.now().UTC())
		if err != nil {
			writeStoreErr(w, r, err)
			return
		}
		p.Spec = *rv.Choices.HTTPS
		if p.imported != nil {
			p.imported.ImportedBy = audit.ActorFrom(ctx)
		}
		httpsChoice = &p
	}

	now := h.now().UTC()
	next := *cur
	next.State = resource.SetupInstalling
	next.Choices = &rv.Choices
	next.ConfirmedAt = &now
	next.ConfirmedBy = audit.ActorFrom(ctx)
	var staged *reconcile.StagedMaterial
	saved, err := sqlite.ConfirmSetup(ctx, h.db, next, rv.Password, func(tx store.Tx) error {
		if err := h.writeChoices(ctx, tx, caps, rv.Choices); err != nil {
			return err
		}
		if httpsChoice == nil {
			return nil
		}
		var err error
		staged, err = h.writeHTTPSChoice(ctx, tx, *httpsChoice)
		return err
	})
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	if h.codes != nil && h.codes.access.Saved != nil {
		h.codes.access.Saved(saved)
	}
	// Before the gate opens: the HTTPS reconciler's first pass writes them.
	if staged != nil {
		h.https.o.Settings.Stage(*staged)
	}
	h.gate.Open()
	out := SetupConfirmed{State: saved.State, Choices: *saved.Choices}
	if d.Admin.Generate {
		out.Password = string(password)
	}
	writeJSON(w, http.StatusAccepted, out)
}

// writeChoices writes, in tx, each capability's chosen provider as its
// default (one chosen at bootstrap is what was found, and stays as it is)
// and a package instance for each chosen package, as installing one through
// the API does.
func (h *setupHandler) writeChoices(ctx context.Context, tx store.Tx, caps []resource.Capability, c resource.SetupChoices) error {
	capsIn, ok := h.caps.(store.TxUpdater[resource.CapabilitySpec, resource.CapabilityStatus])
	if !ok {
		return errors.New("setup: the capability store can't write in a transaction")
	}
	for _, cp := range caps {
		chosen, set := c.Providers[cp.Metadata.Name]
		if !cp.Spec.Required || !set || cp.Spec.ChosenAt == resource.ChosenAtBootstrap || cp.Spec.Default == chosen {
			continue
		}
		cp.Spec.Default = chosen
		if _, err := capsIn.UpdateIn(ctx, tx, cp); err != nil {
			return err
		}
	}
	if len(c.Packages) == 0 {
		return nil
	}
	instIn, ok := h.instances.(store.TxCreator[resource.ProviderInstanceSpec, resource.ProviderInstanceStatus])
	if !ok {
		return errors.New("setup: the package store can't write in a transaction")
	}
	for _, name := range c.Packages {
		p, ok := h.packages[name]
		if !ok {
			return fmt.Errorf("%w: there's no package %q", resource.ErrValidation, name)
		}
		spec := resource.ProviderInstanceSpec{CapabilityID: p.Capability, ProviderID: p.Provider}
		if err := h.packages.Validate(spec); err != nil {
			return err
		}
		if _, err := instIn.CreateIn(ctx, tx, resource.ProviderInstance{Metadata: resource.Metadata{Name: name}, Spec: spec}); err != nil {
			return err
		}
	}
	return nil
}

// progress is the install's progress while it's installing: every required
// capability's readiness, then each chosen package's Ready condition. With
// detail, messages too.
func (h *setupHandler) progress(ctx context.Context, s *resource.Setup, detail bool) (*SetupProgress, error) {
	if s == nil || s.State != resource.SetupInstalling || h.registry == nil {
		return nil, nil
	}
	caps, err := h.caps.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	rd := h.registry.Readiness()
	out := &SetupProgress{Capabilities: []SetupProgressItem{}, Packages: []SetupProgressItem{}}
	for _, c := range caps {
		r, ok := rd[c.Metadata.Name]
		if !c.Spec.Required || !ok {
			continue
		}
		it := SetupProgressItem{Name: c.Metadata.Name, Ready: r.Ready, Reason: r.Reason}
		if detail {
			it.Message = r.Message
		}
		out.Capabilities = append(out.Capabilities, it)
	}
	slices.SortFunc(out.Capabilities, func(a, b SetupProgressItem) int { return strings.Compare(a.Name, b.Name) })
	if s.Choices == nil || len(s.Choices.Packages) == 0 || h.instances == nil {
		return out, nil
	}
	insts, err := h.instances.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, name := range s.Choices.Packages {
		it := SetupProgressItem{Name: name, Reason: "Pending"}
		if p, ok := h.packages[name]; ok {
			for _, in := range insts {
				// Confirm names each instance after its package.
				if in.Metadata.Name != name || in.Spec.ProviderID != p.Provider {
					continue
				}
				for _, cond := range in.Status.Conditions {
					if cond.Type == "Ready" {
						it.Ready, it.Reason = cond.Status == resource.ConditionTrue, cond.Reason
						if detail {
							it.Message = cond.Message
						}
					}
				}
			}
		}
		out.Packages = append(out.Packages, it)
	}
	return out, nil
}

// progressDetail is GET /v1/setup/progress: the progress with each
// backend's message, for the setup code's holder.
func (h *setupHandler) progressDetail(w http.ResponseWriter, r *http.Request) {
	p, err := h.progress(r.Context(), h.current(), true)
	if err != nil {
		writeStoreErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, SetupStateView{State: h.codes.state(), Progress: p, Version: buildinfo.Version()})
}

// current is the setup as serendipd holds it, or nil.
func (h *setupHandler) current() *resource.Setup {
	if h.codes == nil || h.codes.access.Setup == nil {
		return nil
	}
	return h.codes.access.Setup()
}
