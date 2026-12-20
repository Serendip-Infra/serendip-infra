package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/policy"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Finding the backups that are already in a vault (spec 032 plan decision
// 8): after a lost cluster, or a Project deleted by mistake, Serendip has no
// record of them. The answer is on the vault, as status.search.

type searchVaultBody struct {
	// Project gets a RecoveryPoint for each backup that has none. Without
	// it the search only looks.
	Project string `json:"project,omitempty"`
	// Volumes limits it to these, by the ID their backups are under.
	Volumes []string `json:"volumes,omitempty"`
}

// search asks for a search. Who may isn't told by a role at a Project: the
// vault has every Project's backups, and their names are in the answer.
func (h *backupVaultsHandler) search(w http.ResponseWriter, r *http.Request) {
	var body searchVaultBody
	if !decodeOptionalBody(w, r, &body) {
		return
	}
	if err := resource.ValidateSearchVolumes(body.Volumes); err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	ctx := r.Context()
	if body.Project != "" {
		var err error
		if ctx, err = h.mayRecord(ctx, body.Project); err != nil {
			if rf, ok := errors.AsType[*deployRefusal](err); ok {
				auditRefusal(r, rf, resource.KindBackupVault, h.recordDenied)
			}
			h.writeStoreError(w, r, err)
			return
		}
	}
	caller, _ := callerFrom(ctx)
	by := requesterOf(ctx, caller)
	v, err := h.change(ctx, r.PathValue("id"), func(v *resource.BackupVault) error {
		if !v.Status.KeyConfirmed {
			return deployRefuse(http.StatusConflict, "conflict", "the vault's encryption key isn't confirmed, and reading backups takes it: name the Secret holding the key you saved, then confirm it")
		}
		if s := v.Status.Search; s != nil && !s.Settled {
			return deployRefuse(http.StatusConflict, "conflict", "a search of this vault hasn't ended; wait for it")
		}
		v.Status.Search = &resource.VaultSearch{ID: id.New(), Project: body.Project, Volumes: body.Volumes,
			RequestedBy: &by, RequestedAt: h.now().UTC(), Phase: resource.VaultSearchQueued}
		return nil
	})
	if err != nil {
		h.writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, v)
}

// mayRecord: a backup's record lets the Project's people restore it, so
// making one there takes what asking for a backup does.
func (h *backupVaultsHandler) mayRecord(ctx context.Context, project string) (context.Context, error) {
	at := resource.Scope{Kind: resource.KindProject, ID: project}
	write := action(resource.KindRecoveryPoint, "write")
	ctx, ok, err := allowedNoted(ctx, write, at)
	if err != nil {
		return ctx, err
	}
	if !ok {
		return ctx, deployRefuse(http.StatusForbidden, "forbidden", "missing %s at %s: the backups found are recorded there", write.Name, at)
	}
	if _, err := h.projects.Get(ctx, project); errors.Is(err, store.ErrNotFound) {
		return ctx, deployRefuse(http.StatusBadRequest, "validation failed", "project: Project %s not found", project)
	} else if err != nil {
		return ctx, err
	}
	return ctx, nil
}

// vaultView hides the last search from who may not search: it names apps of
// every Project, and reading a vault can be granted at the vault alone.
func vaultView(ctx context.Context, v resource.BackupVault) (any, error) {
	if v.Status.Search == nil {
		return v, nil
	}
	ok, err := allowedAt(ctx, policy.Action{Name: policy.ActionBackupVaultSearch}, resource.Scope{Kind: resource.KindBackupVault, ID: v.Metadata.ID})
	if err != nil {
		return nil, err
	}
	if !ok {
		v.Status.Search = nil
	}
	return v, nil
}
