package api

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Restore through the wizard (spec 033 plan decision 10, spec Part C). The
// setup code's holder gives the recovery kit: look shows the platform
// backups and whether the chosen one can be restored here, writing nothing;
// restore starts it, and GET /v1/setup/restore shows its steps. serendipd
// runs it (SetupRestorer), with the same checks and refusals as `serendipd
// restore`. The kit is kept in memory for the restore only: it's never
// logged, never answered, and refused in a query string.

// SetupRestoreRequest is the body of look and restore.
type SetupRestoreRequest struct {
	// Kit is the recovery kit's text, as the platform backup's policy gave
	// it.
	Kit string `json:"kit"`
	// Backup is the platform backup to restore; "" for the newest.
	Backup string `json:"backup,omitempty"`
	// Confirm is the word "restore", on POST /v1/setup/restore only.
	Confirm string `json:"confirm,omitempty"`
}

// SetupRestoreBackup is one platform backup the kit's vault holds.
type SetupRestoreBackup struct {
	ID     string    `json:"id"`
	MadeAt time.Time `json:"madeAt"`
	// The rest is given for the chosen one only.
	Versions *resource.PlatformVersions `json:"versions,omitempty"`
	Parts    []resource.PlatformPart    `json:"parts,omitempty"`
	Counts   map[string]int             `json:"counts,omitempty"`
}

// SetupRestoreLook is POST /v1/setup/restore/look's answer: what `serendipd
// restore` shows before it asks.
type SetupRestoreLook struct {
	// Install is the install the backups were made by: the kit's.
	Install string `json:"install"`
	// Vault is where the kit says the backups are, without its keys.
	Vault string `json:"vault"`
	// Backups are the platform backups found, newest first, at most ten.
	Backups []SetupRestoreBackup `json:"backups"`
	// More counts the older ones not listed.
	More   int                 `json:"more,omitempty"`
	Chosen *SetupRestoreBackup `json:"chosen,omitempty"`
	// CanRestore says the chosen backup can be restored here; Refusals say
	// why not, as the command does.
	CanRestore bool     `json:"canRestore"`
	Refusals   []string `json:"refusals,omitempty"`
	// Unfinished names a restore cut short here, which a restore goes on
	// with.
	Unfinished *SetupRestoreUnfinished `json:"unfinished,omitempty"`
}

// SetupRestoreUnfinished is a restore here that was cut short.
type SetupRestoreUnfinished struct {
	Backup    string    `json:"backup"`
	StartedAt time.Time `json:"startedAt"`
}

// The states of a restore's progress.
const (
	// RestoreNone: no restore runs or was cut short here.
	RestoreNone = "none"
	// RestoreRunning: it runs.
	RestoreRunning = "running"
	// RestoreFailed: it stopped at a step; given the kit again, it goes on.
	RestoreFailed = "failed"
	// RestoreCutShort: one was cut short before serendipd started (it
	// stopped, or the machine did); given the kit, it goes on.
	RestoreCutShort = "cutShort"
	// RestoreDone: the store is in place; serendipd starts again with it.
	RestoreDone = "restored"
)

// SetupRestoreStep is one of the restore's six steps.
type SetupRestoreStep struct {
	// Number is the step's number in spec 038's plan: 4, 5, 6, 7, 8a, 8b.
	Number string `json:"number"`
	Name   string `json:"name"`
	Title  string `json:"title"`
	// Status is pending, running, done, doneBefore or failed.
	Status string     `json:"status"`
	At     *time.Time `json:"at,omitempty"`
	// Lines are what the step said, as the command prints them.
	Lines []string `json:"lines,omitempty"`
}

// SetupRestoreProgress is GET /v1/setup/restore's answer, and
// POST /v1/setup/restore's.
type SetupRestoreProgress struct {
	Status    string     `json:"status"`
	Backup    string     `json:"backup,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	// Look are the lines of the look and the checks, before the steps.
	Look  []string           `json:"look,omitempty"`
	Steps []SetupRestoreStep `json:"steps,omitempty"`
	// Error is why it stopped, never holding the kit's keys.
	Error string `json:"error,omitempty"`
	// Next says what the person does now.
	Next string `json:"next,omitempty"`
}

// SetupRestorer runs restores for the wizard: serendipd's. Look writes
// nothing. Start checks as look does, then starts the steps in the
// background and answers at once; its error wraps ErrRestoreRefused for a
// refusal and ErrRestoreBusy while one runs. Both errors never hold the
// kit's keys.
type SetupRestorer interface {
	Look(ctx context.Context, kit resource.RecoveryKitText, backup string) (SetupRestoreLook, error)
	Start(ctx context.Context, kit resource.RecoveryKitText, backup string) (SetupRestoreProgress, error)
	Progress(ctx context.Context) (SetupRestoreProgress, error)
}

var (
	// ErrRestoreRefused: the restore can't be done here; nothing was
	// written.
	ErrRestoreRefused = errors.New("restore refused")
	// ErrRestoreBusy: a restore runs already.
	ErrRestoreBusy = errors.New("a restore runs already")
)

// WithSetupRestorer gives the wizard its restore. Without it the restore
// routes answer 503.
func WithSetupRestorer(r SetupRestorer) ServerOption {
	return func(o *serverOptions) { o.setupRestorer = r }
}

func setupRestoreRoutes() map[string]rule {
	return map[string]rule{
		"POST /v1/setup/restore/look": {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		"POST /v1/setup/restore":      {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
		"GET /v1/setup/restore":       {setupOnly: true, target: targetRoot, kind: resource.KindSetup},
	}
}

// restoreReady answers the restore routes' common refusals: no restorer, a
// state other than notSetUp or restoring, a kit in the query string. It
// answers false once it wrote the response.
func (h *setupHandler) restoreReady(w http.ResponseWriter, r *http.Request) bool {
	reqID := audit.RequestIDFrom(r.Context())
	if r.URL.RawQuery != "" {
		// The query string can end up in logs and a browser's history: the
		// kit, and anything else here, comes in the body.
		WriteProblem(w, http.StatusBadRequest, "query string refused", "the restore routes take no query string: the recovery kit goes in the body", reqID)
		return false
	}
	if st := h.codes.state(); st != resource.SetupNotSetUp && st != resource.SetupRestoring {
		conflict(w, r, fmt.Sprintf("setup is %s: a restore goes onto an install that isn't set up", st))
		return false
	}
	if h.restorer == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "restore unavailable",
			"this serendipd can't restore through the wizard: is a cluster configured? `serendipd restore` works with serendipd stopped", reqID)
		return false
	}
	return true
}

// restoreKit decodes a restore body and its kit. It answers false once it
// wrote the response; the kit's own error names lines and fields, never a
// value.
func restoreKit(w http.ResponseWriter, r *http.Request) (SetupRestoreRequest, resource.RecoveryKitText, bool) {
	var req SetupRestoreRequest
	if !decodeBody(w, r, &req) {
		return req, resource.RecoveryKitText{}, false
	}
	reqID := audit.RequestIDFrom(r.Context())
	if req.Kit == "" {
		writeFieldErrors(w, resource.FieldErrors{{Field: "kit", Detail: "the recovery kit is required"}}, reqID)
		return req, resource.RecoveryKitText{}, false
	}
	kit, err := resource.ParseRecoveryKit(req.Kit)
	if err != nil {
		writeFieldErrors(w, resource.FieldErrors{{Field: "kit", Detail: err.Error()}}, reqID)
		return req, resource.RecoveryKitText{}, false
	}
	return req, kit, true
}

// restoreLook is POST /v1/setup/restore/look. It writes nothing.
func (h *setupHandler) restoreLook(w http.ResponseWriter, r *http.Request) {
	if !h.restoreReady(w, r) {
		return
	}
	req, kit, ok := restoreKit(w, r)
	if !ok {
		return
	}
	look, err := h.restorer.Look(r.Context(), kit, req.Backup)
	if err != nil {
		h.restoreFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, look)
}

// restoreStart is POST /v1/setup/restore: the word "restore", then the
// restore starts and the state is restoring.
func (h *setupHandler) restoreStart(w http.ResponseWriter, r *http.Request) {
	if !h.restoreReady(w, r) {
		return
	}
	req, kit, ok := restoreKit(w, r)
	if !ok {
		return
	}
	if req.Confirm != "restore" {
		writeFieldErrors(w, resource.FieldErrors{{Field: "confirm",
			Detail: `type the word "restore": this replaces Serendip's Secrets, sign-in data and internal CA on this cluster, and its store on this machine`}},
			audit.RequestIDFrom(r.Context()))
		return
	}
	// One start at a time against confirm and finish: each sees the
	// other's state, since each sets the view (Saved) before unlocking.
	// The restore's own later moves (restoring back to notSetUp) run
	// outside h.mu, safely: they're versioned saves, and confirm needs
	// notSetUp.
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.restoreReady(w, r) {
		return
	}
	p, err := h.restorer.Start(r.Context(), kit, req.Backup)
	if err != nil {
		h.restoreFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, p)
}

// restoreProgress is GET /v1/setup/restore.
func (h *setupHandler) restoreProgress(w http.ResponseWriter, r *http.Request) {
	if h.restorer == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "restore unavailable", "this serendipd can't restore through the wizard", audit.RequestIDFrom(r.Context()))
		return
	}
	p, err := h.restorer.Progress(r.Context())
	if err != nil {
		h.restoreFailed(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// restoreFailed answers a restorer's error. Its text never holds the kit's
// keys: the restorer redacts them.
func (h *setupHandler) restoreFailed(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrRestoreRefused), errors.Is(err, ErrRestoreBusy):
		conflict(w, r, err.Error())
	default:
		reqID := audit.RequestIDFrom(r.Context())
		log.Printf("api: setup restore (request %s): %v", reqID, err)
		// The error can name the cluster's address or a path: the log has
		// it, the answer doesn't (a 5xx never carries internal text).
		WriteProblem(w, http.StatusBadGateway, "restore failed",
			"the restore couldn't go on; serendipd's log has why, under this request's ID", reqID)
	}
}
