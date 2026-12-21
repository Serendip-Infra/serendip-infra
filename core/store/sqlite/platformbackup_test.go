package sqlite_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
	"github.com/serendip-infra/serendip-infra/core/store/storetest"
)

// A store from spec 032 (its latest migration is 0015) keeps every row, and
// has never been restored.
func TestMigration0016_KeepsASpec032Store(t *testing.T) {
	ctx := context.Background()
	db := spec030Store(t)
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	install, err := sqlite.InstanceID(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`DROP TABLE vault_marks`, `DROP TABLE platform_restore`, `DELETE FROM schema_migrations WHERE version = 16`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	before := dumpTables(t, db)
	for range 2 { // the second is a no-op
		if err := sqlite.Migrate(ctx, db); err != nil {
			t.Fatal(err)
		}
	}
	after := dumpTables(t, db)
	for table, rows := range before {
		if table != "schema_migrations" && !slices.Equal(rows, after[table]) {
			t.Errorf("table %s changed:\nbefore %v\nafter  %v", table, rows, after[table])
		}
	}
	for _, table := range []string{"vault_marks", "platform_restore"} {
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s has %d rows, %v, want a new, empty table", table, n, err)
		}
	}
	if r, err := sqlite.PlatformRestore(ctx, db); err != nil || r.Paused() {
		t.Errorf("an install that never was restored: %+v, %v", r, err)
	}
	if got, err := sqlite.InstanceID(ctx, db); err != nil || got != install {
		t.Errorf("install = %q, %v, want %q", got, err, install)
	}
}

func TestPlatformBackupPolicy_OnlyOne(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	policies := sqlite.NewStore[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus](db, resource.KindPlatformBackupPolicy).
		SetUniqueKey(resource.PlatformBackupPolicyKey)
	if _, err := policies.Create(ctx, resource.PlatformBackupPolicy{Metadata: resource.Metadata{Name: "platform"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := policies.Create(ctx, resource.PlatformBackupPolicy{Metadata: resource.Metadata{Name: "another"}}); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("a second policy = %v, want ErrDuplicate", err)
	}
}

// A vault stays while the platform's policy or its backups need it.
func TestBackupVaultDeleteGuard_Platform(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	v, err := sqlite.NewStore[resource.BackupVaultSpec, resource.BackupVaultStatus](db, resource.KindBackupVault).
		Create(ctx, resource.BackupVault{Metadata: resource.Metadata{Name: "nas"}})
	if err != nil {
		t.Fatal(err)
	}
	policies := sqlite.NewStore[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus](db, resource.KindPlatformBackupPolicy)
	points := sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](db, resource.KindPlatformRecoveryPoint)
	guard := func() error { return sqlite.BackupVaultDeleteGuard(ctx, db, v.Metadata.ID, nil) }

	pol, err := policies.Create(ctx, resource.PlatformBackupPolicy{Metadata: resource.Metadata{Name: "platform"}, Spec: resource.PlatformBackupPolicySpec{Vault: v.Metadata.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if err := guard(); !errors.Is(err, store.ErrInUse) {
		t.Errorf("a vault the platform's policy uses = %v, want ErrInUse", err)
	}
	pol.Spec.Vault = "another"
	if _, err := policies.Update(ctx, pol); err != nil {
		t.Fatal(err)
	}
	if err := guard(); err != nil {
		t.Errorf("a vault nothing uses = %v", err)
	}
	p, err := points.Create(ctx, resource.NewPlatformRecoveryPoint(v.Metadata.ID, "", false, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	for phase, want := range map[resource.PlatformBackupPhase]error{
		resource.PlatformBackupQueued: store.ErrInUse, resource.PlatformBackupSucceeded: store.ErrInUse, resource.PlatformBackupFailed: nil} {
		p.Status.Phase = phase
		if p, err = points.Update(ctx, p); err != nil {
			t.Fatal(err)
		}
		if err := guard(); !errors.Is(err, want) {
			t.Errorf("a vault with a %s platform backup = %v, want %v", phase, err, want)
		}
	}
}

func TestPlatformRecoveryPointDeleteGuard(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	points := sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](db, resource.KindPlatformRecoveryPoint)
	p, err := points.Create(ctx, resource.NewPlatformRecoveryPoint("v", "", false, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	del := func() error {
		return sqlite.NewStore[json.RawMessage, json.RawMessage](db, resource.KindPlatformRecoveryPoint).SetDeleteGuard(sqlite.PlatformRecoveryPointDeleteGuard).
			Delete(storetest.Approved(ctx, resource.KindPlatformRecoveryPoint, p.Metadata.ID, false), p.Metadata.ID, false)
	}
	if err := del(); !errors.Is(err, store.ErrInUse) {
		t.Errorf("delete of a backup being made = %v, want ErrInUse", err)
	}
	p.Status.Phase, p.Status.Settled = resource.PlatformBackupSucceeded, true
	if _, err := points.Update(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := del(); err != nil {
		t.Errorf("delete of a finished backup = %v", err)
	}
}

func TestVaultMark(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	here := resource.BackupVaultSpec{Endpoint: "https://s3/", Bucket: "b", Prefix: "p"}.Location()
	if m, err := sqlite.VaultMark(ctx, db, "v", here); m != nil || err != nil {
		t.Fatalf("a mark never held = %+v, %v", m, err)
	}
	now := time.Now().UTC()
	for _, m := range []resource.VaultMark{{Location: here, HeldSince: now}, {Location: here, HeldSince: now, TakenBy: "other", TakenAt: &now}} {
		if err := sqlite.SaveVaultMark(ctx, db, "v", m); err != nil {
			t.Fatal(err)
		}
		got, err := sqlite.VaultMark(ctx, db, "v", here)
		if err != nil || got == nil || got.TakenBy != m.TakenBy || !got.HeldSince.Equal(now) {
			t.Errorf("mark = %+v, %v, want %+v", got, err, m)
		}
	}
	// The vault was pointed somewhere else: this install never held it there.
	if m, err := sqlite.VaultMark(ctx, db, "v", "https://s3/b/q"); m != nil || err != nil {
		t.Errorf("the mark of another place = %+v, %v", m, err)
	}
}

func TestPlatformRestore_Versions(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	first, err := sqlite.SavePlatformRestore(ctx, db, resource.PlatformRestore{RecoveryPoint: "r", FromInstall: "old"})
	if err != nil || first.Version != 1 {
		t.Fatalf("first save = %+v, %v", first, err)
	}
	if r, err := sqlite.PlatformRestore(ctx, db); err != nil || !r.Paused() || r.RecoveryPoint != "r" || r.Version != 1 {
		t.Fatalf("read back = %+v, %v", r, err)
	}
	if _, err := sqlite.SavePlatformRestore(ctx, db, resource.PlatformRestore{}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a second restore over it = %v, want ErrConflict", err)
	}
	now := time.Now()
	resumed := first
	resumed.ResumedAt = &now
	if _, err := sqlite.SavePlatformRestore(ctx, db, resumed); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.SavePlatformRestore(ctx, db, first); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a save on an old review = %v, want ErrConflict", err)
	}
	if r, err := sqlite.PlatformRestore(ctx, db); err != nil || r.Paused() || r.Version != 2 {
		t.Errorf("after the resume = %+v, %v", r, err)
	}
	// A row that can't be read is an error, never "not paused".
	if _, err := db.Exec(`UPDATE platform_restore SET restore = 'x'`); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.PlatformRestore(ctx, db); err == nil || !strings.Contains(err.Error(), "platform restore") {
		t.Errorf("a broken row = %v, want an error", err)
	}
}

// The resume is written only on the reviewed version of a paused restore,
// and audited with it; a touch moves the version on while paused only.
func TestResumePlatformRestore(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:owner")
	_, db := newTestStoreAndDB(t)
	now := time.Now().UTC()
	resumed := func(r resource.PlatformRestore) resource.PlatformRestore {
		r.ResumedAt, r.ResumedBy = &now, "person:owner"
		r.Volumes = []resource.RestoreVolumeChoice{{Volume: "v", Choice: resource.VolumeStartEmpty}}
		return r
	}
	if _, err := sqlite.ResumePlatformRestore(ctx, db, resumed(resource.PlatformRestore{Version: 1}), nil); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a resume with no restore = %v, want ErrConflict", err)
	}
	if _, err := sqlite.TouchPlatformRestore(ctx, db); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a touch with no restore = %v, want ErrConflict", err)
	}
	first, err := sqlite.SavePlatformRestore(ctx, db, resource.PlatformRestore{RecoveryPoint: "r", FromInstall: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sqlite.ResumePlatformRestore(ctx, db, first, nil); err == nil {
		t.Fatal("a resume saying nobody resumed was written")
	}
	if v, err := sqlite.TouchPlatformRestore(ctx, db); err != nil || v != 2 {
		t.Fatalf("touch = %d, %v", v, err)
	}
	if _, err := sqlite.ResumePlatformRestore(ctx, db, resumed(first), nil); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("a resume on an old review = %v, want ErrConflict", err)
	}
	r, err := sqlite.PlatformRestore(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	// What the resume decides is written with it, or the resume isn't.
	vols := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume)
	vol, err := vols.Create(ctx, resource.Volume{Metadata: resource.Metadata{Name: "data", Kind: resource.KindVolume}, Spec: resource.VolumeSpec{SizeBytes: 1 << 20}})
	if err != nil {
		t.Fatal(err)
	}
	vol.Status.Claim = "after"
	boom := errors.New("boom")
	if _, err := sqlite.ResumePlatformRestore(ctx, db, resumed(*r), func(tx store.Tx) error {
		if _, err := vols.UpdateIn(ctx, tx, vol); err != nil {
			return err
		}
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("a resume whose own writes failed = %v, want boom", err)
	}
	if r, err := sqlite.PlatformRestore(ctx, db); err != nil || !r.Paused() || r.Version != 2 {
		t.Fatalf("after a failed resume = %+v, %v; want still paused at 2", r, err)
	}
	if v, err := vols.Get(ctx, vol.Metadata.ID); err != nil || v.Status.Claim != "" {
		t.Fatalf("the failed resume's volume write = %q, %v; want undone", v.Status.Claim, err)
	}
	got, err := sqlite.ResumePlatformRestore(ctx, db, resumed(*r), func(tx store.Tx) error {
		_, err := vols.UpdateIn(ctx, tx, vol)
		return err
	})
	if err != nil || got.Version != 3 {
		t.Fatalf("resume = %+v, %v", got, err)
	}
	if v, err := vols.Get(ctx, vol.Metadata.ID); err != nil || v.Status.Claim != "after" {
		t.Fatalf("the resume's volume write = %q, %v", v.Status.Claim, err)
	}
	if r, err := sqlite.PlatformRestore(ctx, db); err != nil || r.Paused() || r.ResumedBy != "person:owner" || len(r.Volumes) != 1 {
		t.Fatalf("read back = %+v, %v", r, err)
	}
	var rows int
	if err := db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'PlatformRecoveryPoint' AND resource_id = 'r' AND actor = 'person:owner'
		AND json_extract(before, '$.platformRestore.resumedAt') IS NULL AND json_extract(after, '$.platformRestore.resumedBy') = 'person:owner'`).Scan(&rows); err != nil || rows != 1 {
		t.Fatalf("audit rows = %d, %v", rows, err)
	}
	if _, err := sqlite.ResumePlatformRestore(ctx, db, resumed(got), nil); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a second resume = %v, want ErrConflict", err)
	}
	if _, err := sqlite.TouchPlatformRestore(ctx, db); !errors.Is(err, store.ErrConflict) {
		t.Errorf("a touch after the resume = %v, want ErrConflict", err)
	}
}

// The images of a resumed restore are read and saved one by one; before
// the resume there are none.
func TestRestoredImages(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "person:owner")
	_, db := newTestStoreAndDB(t)
	images := sqlite.RestoredImages{DB: db}
	if got, err := images.RestoredImages(ctx); err != nil || got != nil {
		t.Fatalf("never restored = %v, %v", got, err)
	}
	r, err := sqlite.SavePlatformRestore(ctx, db, resource.PlatformRestore{RecoveryPoint: "r", FromInstall: "old"})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := images.RestoredImages(ctx); err != nil || got != nil {
		t.Fatalf("paused = %v, %v", got, err)
	}
	if err := images.SaveRestoredImage(ctx, resource.RestoreImage{Component: "a"}); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("a save while paused = %v, want ErrNotFound", err)
	}
	now := time.Now().UTC()
	r.ResumedAt, r.ResumedBy = &now, "person:owner"
	r.Images = []resource.RestoreImage{{Component: "a", Image: "i:1", State: resource.ImageChecking}, {Component: "b", Image: "j:1", State: resource.ImageChecking}}
	if _, err := sqlite.ResumePlatformRestore(ctx, db, r, nil); err != nil {
		t.Fatal(err)
	}
	if err := images.SaveRestoredImage(ctx, resource.RestoreImage{Component: "b", Image: "j:1", State: resource.ImageRebuilding, Build: "x"}); err != nil {
		t.Fatal(err)
	}
	got, err := images.RestoredImages(ctx)
	if err != nil || len(got) != 2 || got[0].State != resource.ImageChecking || got[1].Build != "x" {
		t.Fatalf("read back = %+v, %v", got, err)
	}
	if err := images.SaveRestoredImage(ctx, resource.RestoreImage{Component: "c"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown component = %v, want ErrNotFound", err)
	}
}
