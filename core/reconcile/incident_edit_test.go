package reconcile_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// A deleted Incident's Alerts stay and stop naming it; an Alert that has
// moved to another Incident since is left as it is. Running it again
// changes nothing (a CleanupFunc must be idempotent).
func TestIncidentAlertsCleanup(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "cleanup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	alerts := sqlite.NewStore[resource.AlertSpec, resource.AlertStatus](db, resource.KindAlert)
	mk := func(name, incident string) string {
		a, err := alerts.Create(ctx, resource.Alert{
			Metadata: resource.Metadata{Name: name},
			Spec:     resource.AlertSpec{RuleID: "r", Severity: resource.SeverityWarning, Summary: name, Fingerprint: name},
			Status:   resource.AlertStatus{State: resource.AlertFiring, StartedAt: time.Now().UTC(), IncidentID: incident},
		})
		if err != nil {
			t.Fatal(err)
		}
		return a.Metadata.ID
	}
	gone, kept := mk("in-gone", "inc-gone"), mk("in-other", "inc-other")
	clean := reconcile.IncidentAlertsCleanup(alerts)
	for range 2 {
		if err := clean(ctx, resource.ApprovalRef{Kind: resource.KindIncident, ID: "inc-gone"}); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{gone: "", kept: "inc-other"} {
		a, err := alerts.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if a.Status.IncidentID != want {
			t.Errorf("Alert %s names %q, want %q", a.Metadata.Name, a.Status.IncidentID, want)
		}
	}
}
