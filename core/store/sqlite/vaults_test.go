package sqlite_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// The guard runs for a delete approved later too, which goes through a raw
// store, and lets go once the vault holds no good one.
func TestBackupVaultDeleteGuard_ApprovedLater(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	vaults := sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault)
	points := sqlite.NewStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus](db, resource.KindRecoveryPoint)
	proj, err := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject).Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := vaults.Create(ctx, resource.BackupVault{Metadata: resource.Metadata{Name: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := points.Create(ctx, resource.NewRecoveryPoint(resource.Volume{Metadata: resource.Metadata{ID: "vol", Name: "data"}}, proj.Metadata.ID, v.Metadata.ID, resource.BackupLive, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	id := v.Metadata.ID
	del := func() error {
		return sqlite.NewStore[json.RawMessage, json.RawMessage](db, resource.KindBackupVault).SetDeleteGuard(sqlite.BackupVaultDeleteGuard).
			Delete(storetest.Approved(ctx, resource.KindBackupVault, id, false), id, false)
	}
	if err := del(); !errors.Is(err, store.ErrInUse) {
		t.Fatalf("delete of a vault with a backup = %v, want ErrInUse", err)
	}
	p.Status.Phase = resource.RecoveryPointFailed
	if _, err = points.Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	// A search's run has the vault's credentials on the cluster. A day later
	// it no longer counts.
	for _, tc := range []struct {
		asked time.Time
		want  error
	}{{time.Now(), store.ErrInUse}, {time.Now().Add(-25 * time.Hour), nil}} {
		v.Status.Search = &resource.VaultSearch{ID: "s", Phase: resource.VaultSearchRunning, RequestedAt: tc.asked}
		if v, err = vaults.Update(ctx, v); err != nil {
			t.Fatal(err)
		}
		if tc.want != nil {
			if err := del(); !errors.Is(err, tc.want) {
				t.Fatalf("delete of a vault being searched = %v, want ErrInUse", err)
			}
		}
	}
	if err := del(); err != nil {
		t.Fatalf("delete of an empty vault = %v", err)
	}
}
