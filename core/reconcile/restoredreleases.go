package reconcile

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
)

// After a restore from a platform backup, the apps' releases come back
// from the backup, not the cluster: the application platform keeps them
// only in the cluster (spec 038 plan decision 13, RP-278). The restore
// keeps them in the store. After the resume each Component's reconciler
// puts its own back, with their names and content unchanged, and its apps
// wait until it has: a Deployment pinned to a release then runs it again,
// and a rollback finds its history. A pinned release the backup doesn't
// hold leaves its Deployment waiting, with the release named.

// ReleaseKeeper is the optional part of an application platform that
// saves the apps' releases for a platform backup and puts them back after
// a restore.
type ReleaseKeeper interface {
	// SaveReleases answers every release of comps, its content as the
	// platform keeps it.
	SaveReleases(ctx context.Context, comps []resource.Component) ([]resource.SavedRelease, error)
	// PutReleases makes comp's releases exist as saved: the same names,
	// content and creation order. One already there is left as it is.
	PutReleases(ctx context.Context, comp resource.Component, rs []resource.SavedRelease) error
}

// RestoredReleaseStore keeps the releases a restore brought back.
type RestoredReleaseStore interface {
	// RestoredReleases answers them without their content, and when the
	// backup was made: zero for an install never restored.
	RestoredReleases(ctx context.Context) (backupAt time.Time, rs []resource.SavedRelease, err error)
	// ReleasesToPut answers comp's, with their content.
	ReleasesToPut(ctx context.Context, comp string) ([]resource.SavedRelease, error)
	MarkReleasesPut(ctx context.Context, comp string, at time.Time) error
}

// ReasonReleaseNotRestored: a Deployment's pinned release doesn't exist,
// and the platform backup this install was restored from didn't hold it.
const ReasonReleaseNotRestored = "ReleaseNotRestored"

// RestoredReleases is what the Component and Deployment reconcilers know
// of the releases after a restore, read once from the store and kept in
// memory: the names, never the content. mu guards it whoever calls; only
// the Component's reconciler writes.
type RestoredReleases struct {
	store RestoredReleaseStore
	now   func() time.Time
	mu    sync.Mutex
	// backupAt is when the backup was made, zero if never restored.
	backupAt time.Time
	// names are the backup's releases by Component; nil until read.
	names map[string]map[string]bool
	// pending are the Components whose releases aren't back yet.
	pending map[string]bool
}

// NewRestoredReleases reads s when first asked.
func NewRestoredReleases(s RestoredReleaseStore) *RestoredReleases {
	return &RestoredReleases{store: s, now: time.Now}
}

// load reads the store once. Call it holding mu.
func (rr *RestoredReleases) load(ctx context.Context) error {
	if rr.names != nil {
		return nil
	}
	at, all, err := rr.store.RestoredReleases(ctx)
	if err != nil {
		return fmt.Errorf("read the releases a restore brought back: %w", err)
	}
	names, pending := map[string]map[string]bool{}, map[string]bool{}
	for _, r := range all {
		if names[r.Component] == nil {
			names[r.Component] = map[string]bool{}
		}
		names[r.Component][r.Name] = true
		if !r.Put {
			pending[r.Component] = true
		}
	}
	rr.backupAt, rr.names, rr.pending = at, names, pending
	return nil
}

// Held reports whether comp's apps wait for its releases to be put back.
// It reads only memory, once the store was read.
func (rr *RestoredReleases) Held(ctx context.Context, comp string) (string, bool, error) {
	if rr == nil {
		return "", false, nil
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if err := rr.load(ctx); err != nil {
		return "", false, err
	}
	if !rr.pending[comp] {
		return "", false, nil
	}
	return "its releases are being put back from the platform backup", true, nil
}

// notInBackup reports whether this install was restored from a backup
// made after comp, which didn't hold its release. A backup of a format
// before releases holds none.
func (rr *RestoredReleases) notInBackup(ctx context.Context, comp resource.Component, release string) (bool, error) {
	if rr == nil {
		return false, nil
	}
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if err := rr.load(ctx); err != nil {
		return false, err
	}
	return !rr.backupAt.IsZero() && !comp.Metadata.CreatedAt.After(rr.backupAt) && !rr.names[comp.Metadata.ID][release], nil
}

// pendingFor reports whether comp's releases are still to put back.
func (rr *RestoredReleases) pendingFor(ctx context.Context, comp string) (bool, error) {
	rr.mu.Lock()
	defer rr.mu.Unlock()
	if err := rr.load(ctx); err != nil {
		return false, err
	}
	return rr.pending[comp], nil
}

// put puts comp's releases back if they're still to put. The lock isn't
// held across the calls: a second put of the same ones changes nothing.
func (rr *RestoredReleases) put(ctx context.Context, keeper ReleaseKeeper, comp resource.Component) error {
	if rr == nil {
		return nil
	}
	if pending, err := rr.pendingFor(ctx, comp.Metadata.ID); err != nil || !pending {
		return err
	}
	rs, err := rr.store.ReleasesToPut(ctx, comp.Metadata.ID)
	if err != nil {
		return fmt.Errorf("read component %s's releases from the backup: %w", comp.Metadata.ID, err)
	}
	if err := keeper.PutReleases(ctx, comp, rs); err != nil {
		return fmt.Errorf("put component %s's releases back: %w", comp.Metadata.ID, err)
	}
	if err := rr.store.MarkReleasesPut(ctx, comp.Metadata.ID, rr.now()); err != nil {
		return err
	}
	rr.mu.Lock()
	delete(rr.pending, comp.Metadata.ID)
	rr.mu.Unlock()
	return nil
}

// UseRestoredReleases has a Component put back the releases a restore
// brought, before its apps run. rr is shared with the Deployment
// reconciler. Without a ReleaseKeeper for a platform it does nothing.
func (r *ComponentReconciler) UseRestoredReleases(rr *RestoredReleases) *ComponentReconciler {
	r.restoredReleases = rr
	return r
}

// UseRestoredReleases holds a Deployment until its Component's releases
// are back, and names a pinned release the backup didn't hold.
func (r *DeploymentReconciler) UseRestoredReleases(rr *RestoredReleases) *DeploymentReconciler {
	r.restoredReleases = rr
	return r
}

// SaveReleasesOf answers the releases of every Component in comps through
// platform, or none when it keeps no releases. For a platform backup.
func SaveReleasesOf(ctx context.Context, platform any, comps []resource.Component) ([]resource.SavedRelease, error) {
	keeper, ok := platform.(ReleaseKeeper)
	if !ok || len(comps) == 0 {
		return nil, nil
	}
	return keeper.SaveReleases(ctx, comps)
}
