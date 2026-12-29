package api

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// After a restore from a platform backup Serendip is paused (spec 038 plan
// decisions 9 and 11). The API answers reads; every other route is 409
// Paused, here in one place for the API, CLI, console and MCP, which all
// come through these routes. Only the review's own routes are let through:
// reading it, cancelling an approved operation that hasn't run, and the
// resume, which needs an Owner at "/" and the review's version.

// ProblemPaused is the problem type of a write refused while Serendip waits
// for a person to review a restore and resume.
const ProblemPaused = "urn:serendip:problem:paused"

// WithPause gives the API Serendip's paused state. Without it the API is
// never paused.
func WithPause(p *reconcile.Pause) ServerOption {
	return func(o *serverOptions) { o.pause = p }
}

const pausedDetail = "Serendip was restored from a platform backup and is paused: it answers reads, and changes nothing until a person reviews the restore and resumes (GET /v1/platform/restore)"

// pausedReads are the routes that read but aren't GETs: they're let
// through while paused, like the review's own.
var pausedReads = map[string]bool{
	"POST /v1/backupvaults/{id}/search":   true,
	"POST /v1/templates/{id}/preview":     true,
	"POST /v1/secrets/{id}/telegramchats": true,
	// Setup's review checks a draft and writes nothing (spec 033).
	"POST /v1/setup/review": true,
	// The restore's look reads the vault and writes nothing (spec 033).
	"POST /v1/setup/restore/look": true,
	// The HTTPS checks change nothing (spec 034).
	"POST /v1/platform/https/check": true,
	"POST /v1/setup/https/check":    true,
	// The review.
	"POST /v1/platform/restore/approvals/{id}/cancel": true,
	"POST /v1/platform/restore/resume":                true,
}

// pauseGate refuses a write while Serendip is paused, after the route's
// authorization, so a caller who may not write is told that first. Each
// refusal is audited, as the authorizer's are; record may be nil.
func pauseGate(pattern string, ru rule, p *reconcile.Pause, record dbForAudit, next http.HandlerFunc) http.HandlerFunc {
	method, path, ok := strings.Cut(pattern, " ")
	if p == nil || !ok || method == http.MethodGet || method == http.MethodHead || pausedReads[pattern] {
		return next
	}
	kind := routeKind(path, ru)
	return func(w http.ResponseWriter, r *http.Request) {
		if !p.Paused() {
			next(w, r)
			return
		}
		reqID := audit.RequestIDFrom(r.Context())
		if record != nil {
			on, id := refusedOn(kind, ru, r)
			if err := record(r.Context(), on, id, "deny: paused after a restore, until a person resumes"); err != nil {
				log.Printf("api: audit a refused %s %s (request %s): %v", r.Method, r.URL.Path, reqID, err)
			}
		}
		writeProblemType(w, ProblemPaused, http.StatusConflict, "paused", pausedDetail, reqID)
	}
}

// platformRestoreRoutes are the review's rules, all decided at "/".
func platformRestoreRoutes() map[string]rule {
	pt := resource.KindPlatformRecoveryPoint
	return map[string]rule{
		"GET /v1/platform/restore":                        {action: policy.Action{Name: policy.ActionPlatformRestoreRead}, target: targetRoot, kind: pt},
		"POST /v1/platform/restore/approvals/{id}/cancel": {action: policy.Action{Name: policy.ActionPlatformRestoreCancelApproval}, target: targetRoot, kind: pt},
		"POST /v1/platform/restore/resume":                {action: policy.Action{Name: policy.ActionPlatformRestoreResume}, target: targetRoot, kind: pt},
	}
}

type platformRestoreHandler struct {
	db          *sql.DB
	pause       *reconcile.Pause
	approvals   store.Store[resource.ApprovalSpec, resource.ApprovalStatus]
	nodes       store.Store[resource.NodeSpec, resource.NodeStatus]
	volumes     *sqlite.Store[resource.VolumeSpec, resource.VolumeStatus]
	points      store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	components  store.Store[resource.ComponentSpec, resource.ComponentStatus]
	deployments store.Store[resource.DeploymentSpec, resource.DeploymentStatus]
	builds      store.Store[resource.BuildSpec, resource.BuildStatus]
	now         func() time.Time
	// mu is held through each write, so a cancel and a resume don't cross.
	mu sync.Mutex
}

func (h *platformRestoreHandler) Register(mux Mux) {
	mux.HandleFunc("GET /v1/platform/restore", h.get)
	mux.HandleFunc("POST /v1/platform/restore/approvals/{id}/cancel", h.cancel)
	mux.HandleFunc("POST /v1/platform/restore/resume", h.resume)
}

// RestoreReview is what a person reviews before resuming.
type RestoreReview struct {
	Paused bool `json:"paused"`
	// Version is what the resume must name: it moves with every change
	// the review shows.
	Version int64                    `json:"version"`
	Restore resource.PlatformRestore `json:"restore"`
	// CannotKnow is what the backup can't know, with its time.
	CannotKnow string `json:"cannotKnow"`
	// Approvals are those that weren't settled when the backup was made.
	Approvals []ReviewApproval `json:"approvals"`
	// LostNodes were machines of the old cluster.
	LostNodes []ReviewRef `json:"lostNodes"`
	// EndedByRestore are backups and restores under way at the backup,
	// which the restore ended.
	EndedByRestore []ReviewRef `json:"endedByRestore"`
	// Rebuild are the Deployments that run an image built from source:
	// it's built again at the same commit, and may not be byte for byte
	// the old one (its base image may have moved).
	Rebuild []ReviewRebuild `json:"rebuild"`
	// Volumes need a choice each at the resume.
	Volumes []ReviewVolume `json:"volumes"`
	// MissingReleases are the Deployments pinned to a release the backup
	// doesn't hold: each waits, naming it, until it's pinned to another
	// release or to none (spec 038 plan decision 13).
	MissingReleases []ReviewRebuild `json:"missingReleases"`
}

// ReviewRef names one resource.
type ReviewRef struct {
	Kind    resource.Kind `json:"kind"`
	ID      string        `json:"id"`
	Name    string        `json:"name,omitempty"`
	Message string        `json:"message,omitempty"`
}

// ReviewApproval is one Approval left unsettled. Cancellable is set on
// one approved that hasn't run: after the resume it would.
type ReviewApproval struct {
	ID          string                 `json:"id"`
	Verb        resource.ApprovalVerb  `json:"verb"`
	Target      resource.Scope         `json:"target"`
	TargetName  string                 `json:"targetName,omitempty"`
	Phase       resource.ApprovalPhase `json:"phase"`
	RequestedBy string                 `json:"requestedBy"`
	RequestedAt time.Time              `json:"requestedAt"`
	Cancellable bool                   `json:"cancellable"`
}

// ReviewRebuild is one Deployment whose image is built again.
type ReviewRebuild struct {
	Deployment string `json:"deployment"`
	Name       string `json:"name"`
	Component  string `json:"component"`
	Release    string `json:"release,omitempty"`
}

// ReviewVolume is one Volume, its last good backup, and the choice the
// resume takes when none is given: a restore of that backup, or none at
// all when there's no backup ("start empty" is never a default).
type ReviewVolume struct {
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Component   string                `json:"component,omitempty"`
	Environment string                `json:"environment,omitempty"`
	LastBackup  *ReviewBackup         `json:"lastBackup,omitempty"`
	Default     resource.VolumeChoice `json:"default,omitempty"`
}

// ReviewBackup is a Volume's backup.
type ReviewBackup struct {
	ID         string    `json:"id"`
	FinishedAt time.Time `json:"finishedAt"`
}

var errNotRestored = deployRefuse(http.StatusNotFound, "not found", "this install wasn't restored from a platform backup")

// review reads the restore and everything the review lists.
func (h *platformRestoreHandler) review(ctx context.Context) (RestoreReview, error) {
	rs, err := sqlite.PlatformRestore(ctx, h.db)
	if err == nil && rs == nil {
		err = errNotRestored
	}
	if err != nil {
		return RestoreReview{}, err
	}
	v := RestoreReview{Paused: rs.Paused(), Version: rs.Version, Restore: *rs,
		Approvals: []ReviewApproval{}, LostNodes: []ReviewRef{}, EndedByRestore: []ReviewRef{}, Rebuild: []ReviewRebuild{}, Volumes: []ReviewVolume{}, MissingReleases: []ReviewRebuild{}}
	v.CannotKnow = fmt.Sprintf("Everything is as it was at %s, when the backup was made. Access removed, keys revoked and Secrets changed after that are back as they were then: check role assignments, API keys, node credentials and Secret values before resuming. So are people: someone removed or blocked since may be back, with the password they had then. Check People, and once resumed, remove or block them again.",
		rs.BackupAt.UTC().Format("2006-01-02 15:04 UTC"))

	// The unsettled ones only, from their index: never every approval.
	approvals, err := sqlite.ListApprovals(ctx, h.db, sqlite.ApprovalQuery{Unsettled: true})
	if err != nil {
		return v, err
	}
	for _, a := range approvals {
		v.Approvals = append(v.Approvals, ReviewApproval{
			ID: a.Metadata.ID, Verb: a.Spec.Action.Verb, Target: a.Spec.Action.Target, TargetName: a.Status.TargetName,
			Phase: a.Status.Phase, RequestedBy: a.Status.RequestedBy.Actor, RequestedAt: a.Status.RequestedAt,
			Cancellable: cancellable(a),
		})
	}
	nodes, err := h.nodes.List(ctx, store.ListOptions{})
	if err != nil {
		return v, err
	}
	for _, n := range nodes {
		if c := lostInRestore(n.Status.Conditions); c != nil {
			v.LostNodes = append(v.LostNodes, ReviewRef{Kind: resource.KindNode, ID: n.Metadata.ID, Name: n.Metadata.Name, Message: c.Message})
		}
	}
	points, err := h.points.List(ctx, store.ListOptions{})
	if err != nil {
		return v, err
	}
	last := map[string]ReviewBackup{}
	for _, p := range points {
		if c := lostInRestore(p.Status.Conditions); c != nil {
			v.EndedByRestore = append(v.EndedByRestore, ReviewRef{Kind: resource.KindRecoveryPoint, ID: p.Metadata.ID, Name: p.Metadata.Name, Message: c.Message})
		}
		if p.Status.Phase != resource.RecoveryPointSucceeded || p.Status.FinishedAt == nil {
			continue
		}
		if b, ok := last[p.Spec.Volume]; !ok || p.Status.FinishedAt.After(b.FinishedAt) {
			last[p.Spec.Volume] = ReviewBackup{ID: p.Metadata.ID, FinishedAt: *p.Status.FinishedAt}
		}
	}
	volumes, err := h.volumes.List(ctx, store.ListOptions{})
	if err != nil {
		return v, err
	}
	for _, vol := range volumes {
		rv := ReviewVolume{ID: vol.Metadata.ID, Name: vol.Metadata.Name, Component: vol.Spec.Component, Environment: vol.Spec.Environment}
		if b, ok := last[vol.Metadata.ID]; ok {
			rv.LastBackup, rv.Default = &b, resource.VolumeRestoreBackup
		}
		v.Volumes = append(v.Volumes, rv)
	}
	components, err := h.components.List(ctx, store.ListOptions{})
	if err != nil {
		return v, err
	}
	built, beforeBackup := map[string]bool{}, map[string]bool{}
	for _, c := range components {
		if c.Spec.Source != nil {
			built[c.Metadata.ID] = true
		}
		beforeBackup[c.Metadata.ID] = !c.Metadata.CreatedAt.After(rs.BackupAt)
	}
	_, saved, err := sqlite.RestoredReleases{DB: h.db}.RestoredReleases(ctx)
	if err != nil {
		return v, err
	}
	held := map[[2]string]bool{}
	for _, r := range saved {
		held[[2]string{r.Component, r.Name}] = true
	}
	deployments, err := h.deployments.List(ctx, store.ListOptions{})
	if err != nil {
		return v, err
	}
	for _, d := range deployments {
		if built[d.Spec.Component] {
			v.Rebuild = append(v.Rebuild, ReviewRebuild{Deployment: d.Metadata.ID, Name: d.Metadata.Name, Component: d.Spec.Component, Release: d.Status.Release})
		}
		// The rule the Deployment's reconciler follows: a Component made
		// after the backup has no releases in it to miss.
		if d.Spec.Release != "" && beforeBackup[d.Spec.Component] && !held[[2]string{d.Spec.Component, d.Spec.Release}] {
			v.MissingReleases = append(v.MissingReleases, ReviewRebuild{Deployment: d.Metadata.ID, Name: d.Metadata.Name, Component: d.Spec.Component, Release: d.Spec.Release})
		}
	}
	sortReview(&v)
	return v, nil
}

func sortReview(v *RestoreReview) {
	slices.SortFunc(v.Approvals, func(a, b ReviewApproval) int { return a.RequestedAt.Compare(b.RequestedAt) })
	byName := func(a, b ReviewRef) int { return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID)) }
	slices.SortFunc(v.LostNodes, byName)
	slices.SortFunc(v.EndedByRestore, byName)
	byDeployment := func(a, b ReviewRebuild) int {
		return cmp.Or(cmp.Compare(a.Name, b.Name), cmp.Compare(a.Deployment, b.Deployment))
	}
	slices.SortFunc(v.Rebuild, byDeployment)
	slices.SortFunc(v.MissingReleases, byDeployment)
	slices.SortFunc(v.Volumes, func(a, b ReviewVolume) int {
		return cmp.Or(cmp.Compare(a.Component, b.Component), cmp.Compare(a.Name, b.Name), cmp.Compare(a.ID, b.ID))
	})
}

// cancellable: approved, and its action hasn't run.
func cancellable(a resource.Approval) bool {
	return a.Status.Phase == resource.ApprovalApproved && a.Status.ExecutedAt.IsZero()
}

func lostInRestore(cs []resource.Condition) *resource.Condition {
	for i := range cs {
		if cs[i].Reason == resource.ReasonLostInRestore {
			return &cs[i]
		}
	}
	return nil
}

func (h *platformRestoreHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if rf, ok := errors.AsType[*deployRefusal](err); ok {
		WriteProblem(w, rf.status, rf.title, rf.detail, audit.RequestIDFrom(r.Context()))
		return
	}
	if errors.Is(err, resource.ErrValidation) {
		WriteProblem(w, http.StatusBadRequest, "validation failed", validationText(err), audit.RequestIDFrom(r.Context()))
		return
	}
	writeStoreErr(w, r, err)
}

func (h *platformRestoreHandler) get(w http.ResponseWriter, r *http.Request) {
	v, err := h.review(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// ReasonCancelledInReview is an Approval's reason when a person cancelled
// it in a restore's review, before it ran.
const ReasonCancelledInReview = "CancelledInReview"

var errResumed = deployRefuse(http.StatusConflict, "conflict", "Serendip was already resumed after the restore")

// cancel ends an approved operation that hasn't run, as Failed, and moves
// the review's version on.
func (h *platformRestoreHandler) cancel(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength != 0 {
		var body struct{}
		if !decodeBody(w, r, &body) {
			return
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := r.Context()
	rs, err := sqlite.PlatformRestore(ctx, h.db)
	switch {
	case err != nil:
	case rs == nil:
		err = errNotRestored
	case !rs.Paused():
		err = deployRefuse(http.StatusConflict, "conflict", "Serendip was already resumed after the restore; reject or delete through the Approval itself")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	a, err := h.approvals.Get(ctx, r.PathValue("id"))
	if err == nil && !cancellable(a) {
		err = deployRefuse(http.StatusConflict, "conflict", "approval %s is %s: only one approved that hasn't run can be cancelled here", a.Metadata.ID, a.Status.Phase)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// The version first: should the cancel then fail, a resume on the
	// older review is refused for nothing, which is safe. The touch isn't
	// audited: it changes no state, only the number a resume must name,
	// and the Approval's change below is audited by its store.
	if _, err := sqlite.TouchPlatformRestore(ctx, h.db); err != nil {
		h.fail(w, r, err)
		return
	}
	a.Status.Phase, a.Status.Settled = resource.ApprovalFailed, true
	a.Status.Conditions = setReviewCondition(a.Status.Conditions, resource.Condition{
		Type: resource.ApprovalConditionExecuted, Status: resource.ConditionFalse, Reason: ReasonCancelledInReview,
		Message: "cancelled by " + audit.ActorFrom(ctx) + " in the review after the restore, before it ran", LastTransitionTime: h.now().UTC(),
	})
	if _, err := h.approvals.Update(ctx, a); err != nil {
		h.fail(w, r, err)
		return
	}
	v, err := h.review(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func setReviewCondition(cs []resource.Condition, c resource.Condition) []resource.Condition {
	out := slices.DeleteFunc(slices.Clone(cs), func(o resource.Condition) bool { return o.Type == c.Type })
	return append(out, c)
}

// resumeRequest is the resume's body: the review's version, and a choice
// for any Volume, by its ID. A Volume left out takes its default; one with
// no backup has none, so it must be named.
type resumeRequest struct {
	Version int64                   `json:"version"`
	Volumes map[string]volumeChoice `json:"volumes"`
}

type volumeChoice struct {
	Choice        resource.VolumeChoice `json:"choice"`
	RecoveryPoint string                `json:"recoveryPoint,omitempty"`
}

func (h *platformRestoreHandler) resume(w http.ResponseWriter, r *http.Request) {
	var req resumeRequest
	if !decodeBody(w, r, &req) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	ctx := r.Context()
	v, err := h.review(ctx)
	switch {
	case err != nil:
	case !v.Paused:
		err = errResumed
	case req.Version != v.Version:
		err = deployRefuse(http.StatusConflict, "conflict", "the review changed since version %d (it's %d now): read it again before resuming", req.Version, v.Version)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	choices, err := h.volumeChoices(ctx, v.Volumes, req.Volumes)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rs := v.Restore
	at := h.now().UTC()
	vols, err := h.resumeVolumes(ctx, choices, at)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	_, releases, err := sqlite.RestoredReleases{DB: h.db}.RestoredReleases(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	images, err := reconcile.PlanRestoredImages(ctx, at, h.components, h.deployments, h.builds, releases)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rs.ResumedAt, rs.ResumedBy, rs.Volumes, rs.Images = &at, audit.ActorFrom(ctx), choices, images
	// The Volumes change with the resume, or neither does.
	_, err = sqlite.ResumePlatformRestore(ctx, h.db, rs, func(tx store.Tx) error {
		for _, vol := range vols {
			if _, err := h.volumes.UpdateIn(ctx, tx, vol); err != nil {
				if errors.Is(err, store.ErrConflict) {
					err = deployRefuse(http.StatusConflict, "conflict", "volume %s changed meanwhile: read the review again before resuming", vol.Metadata.ID)
				}
				return err
			}
		}
		return nil
	})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// Only once the store says so: everything starts.
	h.pause.Resume()
	// The resume is done: a failed read now doesn't undo it, so the
	// answer is the review as resumed.
	if after, err := h.review(ctx); err == nil {
		v = after
	} else {
		log.Printf("api: read the review after the resume (request %s): %v", audit.RequestIDFrom(ctx), err)
		v.Paused, v.Restore = false, rs
	}
	writeJSON(w, http.StatusOK, v)
}

// volumeChoices checks the request's choices against the review's
// Volumes, and fills in the defaults.
func (h *platformRestoreHandler) volumeChoices(ctx context.Context, vols []ReviewVolume, given map[string]volumeChoice) ([]resource.RestoreVolumeChoice, error) {
	byID := make(map[string]ReviewVolume, len(vols))
	for _, v := range vols {
		byID[v.ID] = v
	}
	// In ID order, so the first problem named is always the same one.
	chosen := make(map[string]resource.RestoreVolumeChoice, len(given))
	for _, volume := range slices.Sorted(maps.Keys(given)) {
		c := resource.RestoreVolumeChoice{Volume: volume, Choice: given[volume].Choice, RecoveryPoint: given[volume].RecoveryPoint}
		if err := c.Validate(); err != nil {
			return nil, err
		}
		v, ok := byID[c.Volume]
		if !ok {
			return nil, fmt.Errorf("%w: volume %s: not one of the review's Volumes", resource.ErrValidation, c.Volume)
		}
		if c.Choice == resource.VolumeRestoreBackup {
			if c.RecoveryPoint == "" {
				if v.LastBackup == nil {
					return nil, fmt.Errorf("%w: volume %s: it has no backup to restore; choose %q or %q", resource.ErrValidation, c.Volume, resource.VolumeStartEmpty, resource.VolumeDecideLater)
				}
				c.RecoveryPoint = v.LastBackup.ID
			} else if err := h.volumeBackup(ctx, c); err != nil {
				return nil, err
			}
		}
		chosen[c.Volume] = c
	}
	var missing []string
	out := make([]resource.RestoreVolumeChoice, 0, len(vols))
	for _, v := range vols {
		c, ok := chosen[v.ID]
		switch {
		case ok:
		case v.LastBackup != nil:
			c = resource.RestoreVolumeChoice{Volume: v.ID, Choice: resource.VolumeRestoreBackup, RecoveryPoint: v.LastBackup.ID}
		default:
			missing = append(missing, v.ID)
			continue
		}
		out = append(out, c)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: volumes %s have no backup: choose %q or %q for each", resource.ErrValidation, strings.Join(missing, ", "), resource.VolumeStartEmpty, resource.VolumeDecideLater)
	}
	return out, nil
}

// resumeVolumes are the Volumes with their choices noted, read before the
// resume's transaction opens: it writes them at these versions. Each
// Volume's reconciler carries its choice out.
func (h *platformRestoreHandler) resumeVolumes(ctx context.Context, choices []resource.RestoreVolumeChoice, at time.Time) ([]resource.Volume, error) {
	caller, _ := callerFrom(ctx)
	by := requesterOf(ctx, caller)
	out := make([]resource.Volume, 0, len(choices))
	for _, c := range choices {
		vol, err := h.volumes.Get(ctx, c.Volume)
		if err != nil {
			return nil, err
		}
		if err := reconcile.NoteResumeChoice(&vol, c, by, at); err != nil {
			return nil, err
		}
		out = append(out, vol)
	}
	return out, nil
}

// volumeBackup checks that c's backup is a good one of c's Volume.
func (h *platformRestoreHandler) volumeBackup(ctx context.Context, c resource.RestoreVolumeChoice) error {
	p, err := h.points.Get(ctx, c.RecoveryPoint)
	if errors.Is(err, store.ErrNotFound) {
		return fmt.Errorf("%w: volume %s: backup %s doesn't exist", resource.ErrValidation, c.Volume, c.RecoveryPoint)
	}
	if err != nil {
		return err
	}
	if p.Spec.Volume != c.Volume || p.Status.Phase != resource.RecoveryPointSucceeded {
		return fmt.Errorf("%w: volume %s: backup %s isn't a good backup of it", resource.ErrValidation, c.Volume, c.RecoveryPoint)
	}
	return nil
}

// routeKind is the resource kind a route's refusals are audited under:
// its rule's, or the one its path's first segment names.
func routeKind(path string, ru rule) resource.Kind {
	if ru.kind != "" {
		return ru.kind
	}
	seg, _, _ := strings.Cut(strings.TrimPrefix(path, "/v1/"), "/")
	for k, s := range resourcePaths {
		if s == seg {
			return k
		}
	}
	return ""
}
