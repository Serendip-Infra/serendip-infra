package reconcile

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Finding the backups that are already in a vault (spec 032 plan decision 8,
// criterion 12): after a lost cluster, a new Serendip knows none of them. A
// search is asked for by a person and runs once. It only reads the vault.

const (
	// ReasonProjectGone: the Project the backups were to go to was deleted.
	ReasonProjectGone = "ProjectGone"
	// ReasonSearchFailed: the search's run failed.
	ReasonSearchFailed = "SearchFailed"
	// ReasonFoundInVault is a found backup's Ready reason.
	ReasonFoundInVault = "FoundInVault"
)

// FoundBackup is one good backup in a vault. ID is the RecoveryPoint it was
// made as, and Volume what its files are kept under.
type FoundBackup struct {
	ID, Volume, Snapshot string
	StartedAt, EndedAt   time.Time
	SizeBytes, Files     int64
	About                resource.BackupAbout
}

// SearchObservation is how a search's run is doing. With Done, an empty
// Reason is the only success.
type SearchObservation struct {
	BackupObservation
	Backups []FoundBackup
	// Unread are volumes whose backups couldn't be read, with the reason.
	Unread []resource.FoundVolume
}

// BackupSearcher is the part of a BackupProvider that lists what a vault
// holds.
type BackupSearcher interface {
	// StartSearch starts the search id of the volumes named, or of all the
	// vault has. It behaves like StartBackup. skipped is how many volumes
	// it leaves out, the ones made longest ago. A vault that can't be
	// listed is a *VaultError.
	StartSearch(ctx context.Context, a BackupAccess, id string, volumes []string) (skipped int, err error)
	ObserveSearch(ctx context.Context, id string) (SearchObservation, error)
	// RemoveSearch removes what the search left on the platform.
	RemoveSearch(ctx context.Context, id string) (gone bool, err error)
}

// SearchStores are what a search reads and writes besides its vault.
type SearchStores struct {
	Points   store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	Projects store.Store[resource.ProjectSpec, resource.ProjectStatus]
	// Unsettled lists the Approvals that haven't settled.
	Unsettled func(ctx context.Context) ([]resource.Approval, error)
}

// UseSearch lets the reconciler search vaults.
func (r *BackupVaultReconciler) UseSearch(s SearchStores) *BackupVaultReconciler {
	r.search = &s
	return r
}

// searchStep takes the vault's search one step on.
func (r *BackupVaultReconciler) searchStep(ctx context.Context, vaultID string) error {
	v, err := r.vaults.Get(ctx, vaultID)
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	if err != nil || v.Status.Search == nil || v.Status.Search.Settled {
		return err
	}
	s := v.Status.Search.Clone()
	v.Status.Search = s
	searcher, ok := r.provider.(BackupSearcher)
	if !ok || r.search == nil {
		s.Settled = true // nothing was started that needs removing
		return r.endSearch(ctx, v, ReasonVolumesUnsupported, "this install can't search a vault")
	}
	switch s.Phase {
	case resource.VaultSearchRunning:
		return r.searchRunning(ctx, v, searcher)
	case resource.VaultSearchSucceeded, resource.VaultSearchFailed:
		gone, err := searcher.RemoveSearch(ctx, s.ID)
		if err != nil || !gone {
			return requeueWhen(err, true)
		}
		s.Settled = true
		_, err = r.vaults.Update(ctx, v)
		return err
	}
	// read, not write: a search lists snapshots without a lock and writes
	// nothing, so an install that was replaced may still search (RP-280).
	a, reason, message, err := VaultAccess{Vaults: r.vaults, Secrets: r.secrets, Read: r.read}.read(ctx, vaultID)
	if errors.Is(err, ErrProviderNotReady) {
		return RequeueAfter{}
	}
	if err != nil {
		return err
	}
	if reason != "" {
		return r.endSearch(ctx, v, reason, message)
	}
	cctx, cancel := context.WithTimeout(ctx, vaultCheckTimeout)
	defer cancel()
	skipped, err := searcher.StartSearch(cctx, a, s.ID, s.Volumes)
	if ctx.Err() != nil {
		return ctx.Err() // serendipd is stopping
	}
	if ve, refused := errors.AsType[*VaultError](err); refused {
		return r.endSearch(ctx, v, ve.Reason, ve.Message)
	}
	if errors.Is(err, ErrBackupsUnsupported) {
		s.Settled = true
		return r.endSearch(ctx, v, ReasonVolumesUnsupported, "this install can't search a vault")
	}
	if errors.Is(err, ErrBackupRefused) {
		log.Printf("reconcile: search of backup vault %s: %v", vaultID, err)
		return r.endSearch(ctx, v, ReasonBackupNotStarted, "the platform refused to run the search")
	}
	if err != nil {
		return err
	}
	now := r.now().UTC()
	s.Phase, s.StartedAt, s.Skipped = resource.VaultSearchRunning, &now, skipped
	if _, err := r.vaults.Update(ctx, v); err != nil {
		return err
	}
	return RequeueAfter{}
}

// endSearch writes how the search ended: well, when reason is empty.
func (r *BackupVaultReconciler) endSearch(ctx context.Context, v resource.BackupVault, reason, message string) error {
	now, s := r.now().UTC(), v.Status.Search
	s.Phase, s.FinishedAt, s.Reason, s.Message = resource.VaultSearchSucceeded, &now, reason, message
	if reason != "" {
		s.Phase = resource.VaultSearchFailed
	}
	if _, err := r.vaults.Update(ctx, v); err != nil {
		return err
	}
	return requeueWhen(nil, !s.Settled)
}

func (r *BackupVaultReconciler) searchRunning(ctx context.Context, v resource.BackupVault, searcher BackupSearcher) error {
	s := v.Status.Search
	obs, err := searcher.ObserveSearch(ctx, s.ID)
	if err != nil {
		return err
	}
	switch {
	case !obs.Found:
		return r.endSearch(ctx, v, ReasonBackupLost, "the search's run is gone from the cluster, so what it found isn't known; search again")
	case !obs.Done && !obs.Begun && r.now().Sub(*s.StartedAt) > beginWait:
		return r.endSearch(ctx, v, ReasonBackupNotStarted, "the platform didn't get the search running in time")
	case !obs.Done:
		return RequeueAfter{}
	case obs.Reason != "":
		return r.endSearch(ctx, v, obs.Reason, obs.Message)
	}
	if s.Project != "" {
		if _, err := r.search.Projects.Get(ctx, s.Project); errors.Is(err, store.ErrNotFound) {
			return r.endSearch(ctx, v, ReasonProjectGone, "the Project the backups were to go to is gone")
		} else if err != nil {
			return err
		}
	}
	if s.Found, err = r.record(ctx, v, obs); err != nil {
		return err
	}
	return r.endSearch(ctx, v, "", "")
}

// record makes the RecoveryPoints that are missing, when the search has a
// Project for them, and sums up what was found. Cut short, the next pass
// makes the rest: a backup's record always has the backup's own ID.
func (r *BackupVaultReconciler) record(ctx context.Context, v resource.BackupVault, obs SearchObservation) ([]resource.FoundVolume, error) {
	known := map[string]bool{}
	all, err := r.search.Points.List(ctx, store.ListOptions{})
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		known[p.Metadata.ID] = true
	}
	// One whose record was deleted may still be on its way out of the vault.
	leaving := map[string]bool{}
	approvals, err := r.search.Unsettled(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range approvals {
		if t := a.Spec.Action; t.Verb == resource.ApprovalVerbDelete && t.Target.Kind == resource.KindRecoveryPoint && !a.Status.Settled {
			leaving[t.Target.ID] = true
		}
	}
	backups := slices.Clone(obs.Backups)
	slices.SortFunc(backups, func(a, b FoundBackup) int { return a.StartedAt.Compare(b.StartedAt) })
	found := map[string]*resource.FoundVolume{}
	s := v.Status.Search
	for _, b := range backups {
		if leaving[b.ID] && !known[b.ID] {
			continue
		}
		p := resource.NewFoundPoint(b.ID, s.Project, v.Metadata.ID, b.Volume, b.About)
		if s.Project != "" && !known[b.ID] {
			err := r.recordOne(ctx, p, b, s)
			if errors.Is(err, resource.ErrValidation) {
				// Trying again won't change it, and the others are good.
				log.Printf("reconcile: backup %s, found in vault %s, can't be recorded: %v", b.ID, v.Metadata.ID, err)
			} else if err != nil {
				return nil, fmt.Errorf("record backup %s, found in vault %s: %w", b.ID, v.Metadata.ID, err)
			}
			known[b.ID] = err == nil
		}
		f := found[b.Volume]
		if f == nil {
			f = &resource.FoundVolume{Volume: b.Volume, Oldest: &b.StartedAt}
			found[b.Volume] = f
		}
		f.Backups++
		f.Newest, f.Source = &b.StartedAt, cmp.Or(p.Status.Source, f.Source)
		if known[b.ID] {
			f.Recorded++
		}
	}
	out := slices.Clone(obs.Unread)
	for _, f := range found {
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b resource.FoundVolume) int { return cmp.Compare(a.Volume, b.Volume) })
	return out, nil
}

func (r *BackupVaultReconciler) recordOne(ctx context.Context, p resource.RecoveryPoint, b FoundBackup, s *resource.VaultSearch) error {
	now := r.now().UTC()
	st := &p.Status
	st.Phase, st.Settled, st.FoundAt, st.RequestedBy = resource.RecoveryPointSucceeded, true, &now, s.RequestedBy
	st.StartedAt, st.FinishedAt = &b.StartedAt, &b.EndedAt
	st.Snapshot, st.SizeBytes, st.Files = b.Snapshot, b.SizeBytes, b.Files
	message := "found in the vault. Whether the app could write during the copy isn't recorded there, so it may be inconsistent"
	switch b.About.Consistency {
	case resource.BackupStop:
		message = "found in the vault. It was asked to stop the app first, but whether the app stayed stopped isn't recorded there"
	case resource.BackupLive:
		st.Consistent = new(bool)
		message = "found in the vault. The app could write during the copy, so the backup may be inconsistent"
	}
	st.Conditions = []resource.Condition{{Type: conditionReady, Status: resource.ConditionTrue, Reason: ReasonFoundInVault, Message: message, LastTransitionTime: now}}
	if err := resource.ValidateRecoveryPoint(p.Metadata, p.Spec); err != nil {
		return err
	}
	_, err := r.search.Points.Create(ctx, p)
	return err
}
