package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Backups on demand (spec 032 plan decisions 8 and 10). A RecoveryPoint is
// asked for on its Volume and written only by serendipd afterwards, so it
// has no generic create or update.

type recoveryPointsHandler struct {
	points       store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	volumes      store.Store[resource.VolumeSpec, resource.VolumeStatus]
	vaults       store.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
	environments store.Store[resource.EnvironmentSpec, resource.EnvironmentStatus]
	recordDenied dbForAudit
	now          func() time.Time
	// vaultInUse answers store.ErrInUse while a vault has backups.
	vaultInUse func(ctx context.Context, vaultID string) error
}

func (h *recoveryPointsHandler) Register(mux Mux) {
	mux.HandleFunc("POST /v1/volumes/{id}/backups", h.backUp)
	mux.HandleFunc("GET /v1/recoverypoints", h.list)
	mux.HandleFunc("GET /v1/recoverypoints/{id}", h.get)
	mux.HandleFunc("DELETE /v1/recoverypoints/{id}", h.delete)
}

func recoveryPointRoutes() map[string]rule {
	k := resource.KindRecoveryPoint
	return map[string]rule{
		"POST /v1/volumes/{id}/backups":  {action: action(k, "write"), target: targetResource, kind: resource.KindVolume},
		"GET /v1/recoverypoints":         {list: true, action: action(k, "read"), kind: k},
		"GET /v1/recoverypoints/{id}":    {action: action(k, "read"), target: targetResource, kind: k},
		"DELETE /v1/recoverypoints/{id}": {action: action(k, "delete"), target: targetResource, kind: k},
		// The Environment it goes to is checked too, by the handler.
		"POST /v1/recoverypoints/{id}/restore": {action: action(k, restoreVerb), target: targetResource, kind: k},
	}
}

func (h *recoveryPointsHandler) fail(w http.ResponseWriter, r *http.Request, err error) {
	if rf, ok := errors.AsType[*deployRefusal](err); ok {
		auditRefusal(r, rf, resource.KindVolume, h.recordDenied) // only backUp is audited, and it names a Volume
		WriteProblem(w, rf.status, rf.title, rf.detail, audit.RequestIDFrom(r.Context()))
		return
	}
	writeStoreErr(w, r, err)
}

type backUpBody struct {
	Vault       string                     `json:"vault"`
	Consistency resource.BackupConsistency `json:"consistency"`
}

// backUp asks for a backup of the Volume. What it checks here is checked
// again when the backup starts; asking first says so at once.
func (h *recoveryPointsHandler) backUp(w http.ResponseWriter, r *http.Request) {
	var body backUpBody
	if !decodeBody(w, r, &body) {
		return
	}
	if err := resource.ValidateBackupConsistency(body.Consistency); err != nil {
		h.fail(w, r, err)
		return
	}
	ctx := r.Context()
	vol, err := h.volumes.Get(ctx, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !vol.Spec.ForComponent() || vol.Status.Claim == "" {
		h.fail(w, r, deployRefuse(http.StatusConflict, "conflict", "the volume has nothing to back up: only an app's volume, once it has storage, can be"))
		return
	}
	ctx, err = h.mayUseVault(ctx, body.Vault)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	caller, _ := callerFrom(ctx)
	if body.Consistency == resource.BackupStop {
		if ctx, err = mayStop(ctx, caller, vol); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	others, err := h.points.List(ctx, store.ListOptions{})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for _, o := range others {
		if o.Spec.Volume == vol.Metadata.ID && !o.Status.Phase.Done() {
			h.fail(w, r, deployRefuse(http.StatusConflict, "conflict", "a backup of this volume is already %s (%s); wait for it to end", o.Status.Phase, o.Metadata.ID))
			return
		}
	}
	env, err := h.environments.Get(ctx, vol.Spec.Environment)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		h.fail(w, r, err)
		return
	}
	project := owner(env.Metadata, resource.KindProject)
	if project == "" {
		h.fail(w, r, deployRefuse(http.StatusConflict, "conflict", "the volume's Environment or Project is gone"))
		return
	}
	p := resource.NewRecoveryPoint(vol, project, body.Vault, body.Consistency, h.now())
	by := requesterOf(ctx, caller)
	p.Status.RequestedBy = &by
	if body.Consistency == resource.BackupStop {
		if d := audit.PolicyDecisionFrom(ctx); d != nil {
			p.Status.StopDecision = *d
		}
	}
	if err := resource.ValidateRecoveryPoint(p.Metadata, p.Spec); err != nil {
		h.fail(w, r, err)
		return
	}
	created, err := h.points.Create(ctx, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

// mayUseVault: sending data to a vault needs reading it, as naming a
// channel does. That can be granted at the vault alone. It's decided before
// existence, so nobody learns of a vault they can't read.
func (h *recoveryPointsHandler) mayUseVault(ctx context.Context, id string) (context.Context, error) {
	if id == "" {
		return ctx, deployRefuse(http.StatusBadRequest, "validation failed", "vault: the ID of the BackupVault to back up to")
	}
	at := resource.Scope{Kind: resource.KindBackupVault, ID: id}
	read := action(resource.KindBackupVault, "read")
	ctx, ok, err := allowedNoted(ctx, read, at)
	if err != nil {
		return ctx, err
	}
	if !ok {
		return ctx, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at %s: backing up to a vault needs reading it", read.Name, at)
	}
	v, err := h.vaults.Get(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return ctx, deployRefuse(http.StatusBadRequest, "validation failed", "vault: BackupVault %s not found", id)
	}
	if err != nil {
		return ctx, err
	}
	if !v.Status.KeyConfirmed {
		return ctx, deployRefuse(http.StatusConflict, "conflict", "nobody has confirmed they saved the vault's encryption key, and without it a backup can't be restored; confirm it first")
	}
	for _, c := range v.Status.Conditions {
		if c.Type == "Ready" && c.Status == resource.ConditionTrue {
			return ctx, nil
		}
		if c.Type == "Ready" {
			return ctx, deployRefuse(http.StatusConflict, "conflict", "the vault isn't ready (%s): %s", c.Reason, c.Message)
		}
	}
	return ctx, deployRefuse(http.StatusConflict, "conflict", "the vault hasn't been checked yet; try again in a moment")
}

// mayStop: stopping an app is a scale to zero (constitution 5), so it needs
// the right to change the Deployment, and it's never an assistant's call.
func mayStop(ctx context.Context, caller policy.Principal, vol resource.Volume) (context.Context, error) {
	if caller.Guarded() {
		return ctx, deployRefuse(http.StatusForbidden, "forbidden", `consistency "stop" is an outage, so a person asks for it; an AI agent may only ask for "live"`)
	}
	at := resource.Scope{Kind: resource.KindEnvironment, ID: vol.Spec.Environment}
	if vol.Status.AttachedTo != "" {
		at = resource.Scope{Kind: resource.KindDeployment, ID: vol.Status.AttachedTo}
	}
	write := action(resource.KindDeployment, "write")
	ctx, ok, err := allowedNoted(ctx, write, at)
	if err == nil && !ok {
		err = deployRefuse(http.StatusForbidden, "forbidden", `missing %s at %s: consistency "stop" stops the app during the copy`, write.Name, at)
	}
	return ctx, err
}

// list answers the recovery points the caller may read, newest first, of
// one Volume or vault when asked. A Volume that's gone still has its own.
func (h *recoveryPointsHandler) list(w http.ResponseWriter, r *http.Request) {
	all, err := h.points.List(r.Context(), store.ListOptions{})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	volume, vault := r.URL.Query().Get("volume"), r.URL.Query().Get("vault")
	all = slices.DeleteFunc(all, func(p resource.RecoveryPoint) bool {
		return (volume != "" && p.Spec.Volume != volume) || (vault != "" && p.Spec.Vault != vault)
	})
	if all, err = filterReadable(r.Context(), all); err != nil {
		h.fail(w, r, err)
		return
	}
	slices.SortFunc(all, func(a, b resource.RecoveryPoint) int {
		return cmp.Or(b.Metadata.CreatedAt.Compare(a.Metadata.CreatedAt), cmp.Compare(b.Metadata.ID, a.Metadata.ID))
	})
	writeJSON(w, http.StatusOK, nonNil(all))
}

func (h *recoveryPointsHandler) get(w http.ResponseWriter, r *http.Request) {
	p, err := h.points.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// delete removes a backup that has ended. Its Approval's clean-up then
// deletes it from the vault.
func (h *recoveryPointsHandler) delete(w http.ResponseWriter, r *http.Request) {
	if err := h.points.Delete(r.Context(), r.PathValue("id"), false); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// vaultAuthorize is backupVaultSecrets, and keeps a vault where its backups
// are: pointed elsewhere, it would no longer find them.
func (h *recoveryPointsHandler) vaultAuthorize(ctx context.Context, v resource.BackupVault, current *resource.BackupVault) (context.Context, error) {
	if current != nil && (v.Spec.Endpoint != current.Spec.Endpoint || v.Spec.Bucket != current.Spec.Bucket || v.Spec.Prefix != current.Spec.Prefix) {
		if err := h.vaultInUse(ctx, current.Metadata.ID); errors.Is(err, store.ErrInUse) {
			return ctx, deployRefuse(http.StatusConflict, "conflict", "the vault has backups, so its endpoint, bucket and prefix can't change, or they couldn't be found; create another vault instead")
		} else if err != nil {
			return ctx, err
		}
	}
	return backupVaultSecrets(ctx, v, current)
}
