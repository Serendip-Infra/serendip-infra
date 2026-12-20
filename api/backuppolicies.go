package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Backup policies (spec 032 plan decisions 8 and 10): the generic reads and
// delete, and a create and update of their own, which note who saved the
// policy and that they may stop the app. Every scheduled backup rests on
// that note.
type backupPoliciesHandler struct {
	*ResourceHandler[resource.BackupPolicySpec, resource.BackupPolicyStatus]
	policies store.Store[resource.BackupPolicySpec, resource.BackupPolicyStatus]
	backups  *recoveryPointsHandler
	now      func() time.Time
}

func (h *backupPoliciesHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/backuppolicies", h.save)
	mux.HandleFunc("GET /v1/backuppolicies", h.List)
	mux.HandleFunc("GET /v1/backuppolicies/{id}", h.Get)
	mux.HandleFunc("PUT /v1/backuppolicies/{id}", h.save)
	mux.HandleFunc("DELETE /v1/backuppolicies/{id}", h.Delete)
}

// save creates a policy, or replaces the one the path names.
func (h *backupPoliciesHandler) save(w http.ResponseWriter, r *http.Request) {
	var p resource.BackupPolicy
	if !decodeResourceBody(w, r, &p) {
		return
	}
	ctx := r.Context()
	p.Status = resource.BackupPolicyStatus{}
	var current *resource.BackupPolicy
	if id := r.PathValue("id"); id != "" {
		got, err := h.policies.Get(ctx, id)
		if err != nil {
			h.writeStoreError(w, r, err)
			return
		}
		current = &got
		p.Metadata.ID, p.Status = id, got.Status
		if len(p.Metadata.OwnerRefs) == 0 {
			p.Metadata.OwnerRefs = got.Metadata.OwnerRefs
		}
	}
	if err := resource.ValidateBackupPolicy(p.Metadata, p.Spec); err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	volumeID := resource.BackupPolicyVolume(p)
	// Writing was decided at the Volume that owns it now.
	if current != nil && volumeID != resource.BackupPolicyVolume(*current) {
		h.writeStoreError(w, r, deployRefuse(http.StatusConflict, "conflict", "a backup policy stays with its Volume; create one for the other Volume instead"))
		return
	}
	vol, err := h.backups.volumes.Get(ctx, volumeID)
	if errors.Is(err, store.ErrNotFound) {
		err = deployRefuse(http.StatusBadRequest, "validation failed", "metadata.ownerRefs: Volume %s not found", volumeID)
	} else if err == nil && !vol.Spec.ForComponent() {
		err = deployRefuse(http.StatusConflict, "conflict", "only an app's volume can be backed up")
	}
	// Sending data to a vault is checked when it's chosen, so a policy can
	// still be changed, or turned off, while its vault is down.
	if err == nil && (current == nil || current.Spec.Vault != p.Spec.Vault) {
		ctx, err = h.backups.mayUseVault(ctx, p.Spec.Vault)
	}
	if err == nil && (current == nil || p.Spec.Keep < current.Spec.Keep) {
		ctx, err = h.mayExpire(ctx, p, volumeID)
	}
	caller, _ := callerFrom(ctx)
	p.Status.StopDecision = ""
	if err == nil && p.Spec.IsEnabled() && p.Spec.Consistency == resource.BackupStop {
		if ctx, err = mayStop(ctx, caller, vol); err == nil {
			if d := audit.PolicyDecisionFrom(ctx); d != nil {
				p.Status.StopDecision = *d
			}
		}
	}
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	by := requesterOf(ctx, caller)
	p.Status.SavedBy = &by
	if current == nil || current.Spec.Schedule != p.Spec.Schedule || (p.Spec.IsEnabled() && !current.Spec.IsEnabled()) {
		p.Status.Since = h.now().UTC()
	}
	if p.Metadata.Name == "" {
		p.Metadata.Name = vol.Spec.Name + "-backups"
	}
	p.Metadata.Relationships = resource.BackupPolicyRelationships(p.Spec)
	status, write := http.StatusCreated, h.policies.Create
	if current != nil {
		status, write = http.StatusOK, h.policies.Update
	}
	saved, err := write(ctx, p)
	if errors.Is(err, store.ErrDuplicate) {
		err = deployRefuse(http.StatusConflict, "conflict", "the volume already has a backup policy; change that one")
	}
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	writeJSON(w, status, saved)
}

// mayExpire: keeping fewer than the Volume has now deletes backups, so it
// needs the right to. Otherwise a role without it could still empty a vault.
func (h *backupPoliciesHandler) mayExpire(ctx context.Context, p resource.BackupPolicy, volumeID string) (context.Context, error) {
	points, err := h.backups.points.List(ctx, store.ListOptions{})
	if err != nil {
		return ctx, err
	}
	have := 0
	for _, o := range points {
		if o.Spec.Volume == volumeID && o.Spec.Policy != "" && o.Status.Phase == resource.RecoveryPointSucceeded {
			have++
		}
	}
	if have <= p.Spec.Keep {
		return ctx, nil
	}
	del, at := action(resource.KindRecoveryPoint, "delete"), resource.Scope{Kind: resource.KindVolume, ID: volumeID}
	ctx, ok, err := allowedNoted(ctx, del, at)
	if err == nil && !ok {
		err = deployRefuse(http.StatusForbidden, "forbidden", "missing %s at %s: the volume has %d scheduled backups, so keeping %d deletes the oldest", del.Name, at, have, p.Spec.Keep)
	}
	return ctx, err
}
