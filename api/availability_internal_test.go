package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 038 criterion 12: the availability answer says how the platform's
// own backups are doing, "never backed up" on a new install.
func TestAvailability_PlatformBackup(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	answer := func(f func(context.Context) (reconcile.PlatformBackupHealth, error)) map[string]json.RawMessage {
		h := &AvailabilityHandler{nodes: sqlite.NewNodeStores(db, nil).Nodes, platformBackup: f}
		rec := httptest.NewRecorder()
		h.get(rec, httptest.NewRequest(http.MethodGet, "/v1/availability", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d: %s", rec.Code, rec.Body)
		}
		var out map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	never := answer(func(context.Context) (reconcile.PlatformBackupHealth, error) {
		return reconcile.PlatformBackupHealth{Status: resource.ConditionUnknown, Reason: reconcile.ReasonNeverBackedUp, Message: "never backed up"}, nil
	})
	var b reconcile.PlatformBackupHealth
	if err := json.Unmarshal(never["platformBackup"], &b); err != nil || b.Message != "never backed up" || b.Status != resource.ConditionUnknown {
		t.Errorf("platformBackup = %s, %v", never["platformBackup"], err)
	}
	failed := answer(func(context.Context) (reconcile.PlatformBackupHealth, error) {
		return reconcile.PlatformBackupHealth{}, errors.New("disk")
	})
	if _, ok := failed["platformBackup"]; ok || string(failed["unknown"]) == "" || !json.Valid(failed["unknown"]) {
		t.Errorf("unreadable: %v", failed)
	}
	var unknown []string
	_ = json.Unmarshal(failed["unknown"], &unknown)
	if len(unknown) == 0 || unknown[len(unknown)-1] != "platformBackup" {
		t.Errorf("unknown = %v", unknown)
	}
}
