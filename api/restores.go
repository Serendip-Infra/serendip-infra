package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Restoring a backup into a new Volume (spec 032 plan decision 9). Over a
// Volume that exists it's a restore Approval instead (approvalNodes), since
// that replaces data.

type restoreHandler struct {
	*recoveryPointsHandler
	newVolumes   store.Store[resource.VolumeSpec, resource.VolumeStatus]
	components   store.Store[resource.ComponentSpec, resource.ComponentStatus]
	applications store.Store[resource.ApplicationSpec, resource.ApplicationStatus]
}

const restoreVerb = "restore/action"

func (h *restoreHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/recoverypoints/{id}/restore", h.restore)
}

// restoreBody is where the new Volume goes. What's left out is the
// backup's own.
type restoreBody struct {
	Component   string `json:"component,omitempty"`
	Environment string `json:"environment,omitempty"`
	Name        string `json:"name,omitempty"`
}

func (h *restoreHandler) restore(w http.ResponseWriter, r *http.Request) {
	var body restoreBody
	if !decodeOptionalBody(w, r, &body) {
		return
	}
	ctx := r.Context()
	caller, _ := callerFrom(ctx)
	if caller.Guarded() {
		h.fail(w, r, deployRefuse(http.StatusForbidden, "forbidden", "restoring copies an app's files somewhere new, so a person asks for it; an AI agent may ask for a restore over a volume that exists, with POST /v1/approvals"))
		return
	}
	point, err := h.points.Get(ctx, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if body.Component == "" || body.Environment == "" || body.Name == "" {
		// Only who may read the backup learns where it came from.
		if ok, err := allowedAt(ctx, action(resource.KindRecoveryPoint, "read"), resource.Scope{Kind: resource.KindRecoveryPoint, ID: point.Metadata.ID}); err != nil {
			h.fail(w, r, err)
			return
		} else if !ok {
			h.fail(w, r, deployRefuse(http.StatusForbidden, "forbidden", "you may not read this backup, so name the component, environment and name to restore to"))
			return
		}
	}
	for _, f := range []struct {
		to   *string
		from string
	}{{&body.Component, point.Spec.Component}, {&body.Environment, point.Spec.Environment}, {&body.Name, point.Spec.VolumeName}} {
		if *f.to == "" {
			*f.to = f.from
		}
	}
	vol, err := h.newVolume(&ctx, body)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := reconcile.CheckRestore(vol, point); err != nil {
		h.fail(w, r, deployRefuse(http.StatusConflict, "conflict", "%s", err.Error()))
		return
	}
	reconcile.BeginRestore(&vol, point, "", requesterOf(ctx, caller), h.now())
	created, err := h.newVolumes.Create(ctx, vol)
	if errors.Is(err, store.ErrDuplicate) {
		err = deployRefuse(http.StatusConflict, "conflict", "the app has this volume already; restoring over it needs an Approval")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// newVolume is the Volume to make: one the Component declares and doesn't
// have yet in the Environment. Permissions are decided before existence.
func (h *restoreHandler) newVolume(ctx *context.Context, to restoreBody) (vol resource.Volume, err error) {
	envAt := resource.Scope{Kind: resource.KindEnvironment, ID: to.Environment}
	compAt := resource.Scope{Kind: resource.KindComponent, ID: to.Component}
	restore, read := action(resource.KindRecoveryPoint, restoreVerb), action(resource.KindComponent, "read")
	next, ok, err := allowedNoted(*ctx, restore, envAt)
	if err != nil {
		return vol, err
	}
	if !ok {
		return vol, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at %s: the backup's files go there", restore.Name, envAt)
	}
	if next, ok, err = allowedNoted(next, read, compAt); err != nil {
		return vol, err
	} else if !ok {
		return vol, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at %s", read.Name, compAt)
	}
	*ctx = next
	missing := func(field string, kind resource.Kind, id string) error {
		return deployRefuse(http.StatusBadRequest, "validation failed", "%s: %s %s not found; if the backup's own is gone, name another", field, kind, id)
	}
	env, err := h.environments.Get(*ctx, to.Environment)
	if errors.Is(err, store.ErrNotFound) {
		return vol, missing("environment", resource.KindEnvironment, to.Environment)
	}
	if err != nil {
		return vol, err
	}
	comp, err := h.components.Get(*ctx, to.Component)
	if errors.Is(err, store.ErrNotFound) {
		return vol, missing("component", resource.KindComponent, to.Component)
	}
	if err != nil {
		return vol, err
	}
	app, err := h.applications.Get(*ctx, owner(comp.Metadata, resource.KindApplication))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return vol, err
	}
	if p := owner(env.Metadata, resource.KindProject); p == "" || p != owner(app.Metadata, resource.KindProject) {
		return vol, deployRefuse(http.StatusBadRequest, "validation failed", "environment: the Component's Application and the Environment must belong to the same Project")
	}
	i := slices.IndexFunc(comp.Spec.Volumes, func(v resource.ComponentVolume) bool { return v.Name == to.Name })
	if i < 0 {
		return vol, deployRefuse(http.StatusConflict, "conflict", "the Component declares no volume %q; declare it first, so the app uses what's restored", to.Name)
	}
	inEnv, err := h.volumes.List(*ctx, store.ListOptions{OwnerID: env.Metadata.ID})
	if err != nil {
		return vol, err
	}
	for _, v := range inEnv {
		if v.Spec.Component != comp.Metadata.ID || v.Spec.Name != to.Name {
			continue
		}
		which := "which you may not read"
		if ok, err := allowedAt(*ctx, action(resource.KindVolume, "read"), resource.Scope{Kind: resource.KindVolume, ID: v.Metadata.ID}); err != nil {
			return vol, err
		} else if ok {
			which = "Volume " + v.Metadata.ID
		}
		return vol, deployRefuse(http.StatusConflict, "conflict", "the app has this volume already (%s); restoring over it replaces its data, so it needs an Approval: serendip volumes restore", which)
	}
	vol = resource.NewComponentVolume(comp.Metadata, env.Metadata.ID, comp.Spec.Volumes[i])
	return vol, resource.ValidateVolumeSpec(vol.Spec)
}

// restorePreview checks a restore over a Volume and says what it would do.
func (a *approvalNodes) restorePreview(ctx context.Context, act resource.ApprovalAction) (*resource.ApprovalPreview, error) {
	vol, err := a.volumes.Get(ctx, act.Target.ID)
	if err != nil {
		return nil, err
	}
	p, err := a.points.Get(ctx, act.RecoveryPoint)
	if errors.Is(err, store.ErrNotFound) {
		return nil, deployRefuse(http.StatusBadRequest, "validation failed", "action.recoveryPoint: RecoveryPoint %s not found", act.RecoveryPoint)
	}
	if err != nil {
		return nil, err
	}
	if err := reconcile.CheckRestore(vol, p); err != nil {
		return nil, refuseVerb("%s", err.Error())
	}
	return &resource.ApprovalPreview{Restore: &resource.ApprovalRestore{
		RecoveryPoint: resource.ApprovalVolRef{ID: p.Metadata.ID, Name: p.Metadata.Name}, TakenAt: p.Status.StartedAt,
		SizeBytes: p.Status.SizeBytes, Files: p.Status.Files, Consistent: p.Status.Consistent,
		OtherVolume: p.Spec.Volume != vol.Metadata.ID, RestartsApp: vol.Status.AttachedTo != "", LastBackup: vol.Status.LastBackup,
	}}, nil
}

// visibleRestore is r as the caller may see it: of a backup they may not
// read, only its ID, which the action names too.
func visibleRestore(ctx context.Context, r resource.ApprovalRestore) *resource.ApprovalRestore {
	ok, err := allowedAt(ctx, action(resource.KindRecoveryPoint, "read"), resource.Scope{Kind: resource.KindRecoveryPoint, ID: r.RecoveryPoint.ID})
	if err != nil {
		log.Printf("api: who may read backup %s (request %s): %v", r.RecoveryPoint.ID, audit.RequestIDFrom(ctx), err)
	}
	if err == nil && ok {
		return &r
	}
	return &resource.ApprovalRestore{RecoveryPoint: resource.ApprovalVolRef{ID: r.RecoveryPoint.ID}, RestartsApp: r.RestartsApp, LastBackup: r.LastBackup}
}
