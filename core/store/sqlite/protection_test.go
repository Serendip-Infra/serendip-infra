package sqlite_test

import (
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Migration 0025: a store that already has an install starts by warning.
func TestProtection_WhereAStoreStarts(t *testing.T) {
	for name, tt := range map[string]struct {
		before string
		want   resource.ProtectionMode
	}{
		"new":                     {``, resource.ProtectionEnforce},
		"waiting for setup":       {`INSERT INTO setup (id, setup, version) VALUES (1, '{"state":"notSetUp"}', 1)`, resource.ProtectionEnforce},
		"installing":              {`INSERT INTO setup (id, setup, version) VALUES (1, '{"state":"installing"}', 2)`, resource.ProtectionReport},
		"set up":                  {`INSERT INTO setup (id, setup, version) VALUES (1, '{"state":"done"}', 4)`, resource.ProtectionReport},
		"from before setup (033)": {`INSERT INTO audit_log (id, actor, interface, kind, resource_id, at) VALUES ('a', 'serendipd', 'bootstrap', 'RoleAssignment', 'r', '2026-10-01T00:00:00Z')`, resource.ProtectionReport},
	} {
		t.Run(name, func(t *testing.T) {
			db := openMigrated(t)
			for _, q := range []string{`DROP TABLE platform_protection`, `DELETE FROM schema_migrations WHERE version >= 25`, tt.before} {
				if q == "" {
					continue
				}
				if _, err := db.Exec(q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			if err := sqlite.Migrate(t.Context(), db); err != nil {
				t.Fatal(err)
			}
			s, err := sqlite.NewProtection(db).GetProtection(t.Context())
			if err != nil || s.Mode != tt.want || s.Generation != 1 {
				t.Errorf("setting = %+v, %v; want %s", s, err, tt.want)
			}
		})
	}
}

func TestProtection_ChangesAndTheirEntries(t *testing.T) {
	db := openMigrated(t)
	p := sqlite.NewProtection(db)
	ctx := audit.WithActor(t.Context(), "person:owner")
	one, stale := int64(1), int64(7)
	if _, err := p.PutProtection(ctx, "off", nil); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("err = %v, want ErrValidation", err)
	}
	if _, err := p.PutProtection(ctx, resource.ProtectionReport, &stale); !errors.Is(err, store.ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
	if s, err := p.PutProtection(ctx, resource.ProtectionEnforce, &one); err != nil || s.Generation != 1 {
		t.Errorf("the stored mode again: %+v, %v", s, err)
	}
	s, err := p.PutProtection(ctx, resource.ProtectionReport, &one)
	if err != nil || s.Generation != 2 || s.UpdatedBy != "person:owner" {
		t.Fatalf("put = %+v, %v", s, err)
	}

	st := resource.ProtectionStatus{ObservedGeneration: 2, InCluster: resource.InClusterReport,
		Conditions: []resource.Condition{{Type: resource.ProtectionProtected, Status: resource.ConditionFalse, Reason: "ReportOnly", LastTransitionTime: time.Now().UTC()}}}
	for range 2 { // the same status again writes nothing
		if err := p.SetProtectionStatus(ctx, st); err != nil {
			t.Fatal(err)
		}
	}
	st.Conditions = []resource.Condition{{Type: resource.ProtectionProtected, Status: resource.ConditionUnknown, Reason: "ClusterUnreachable", LastTransitionTime: time.Now().UTC()}}
	if err := p.SetProtectionStatus(ctx, st); err != nil {
		t.Fatal(err)
	}
	st.InCluster = resource.InClusterMissing
	if err := p.SetProtectionStatus(ctx, st); err != nil {
		t.Fatal(err)
	}
	if err := p.SetProtectionStatus(ctx, resource.ProtectionStatus{ObservedGeneration: 1}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("an older status: %v, want ErrConflict", err)
	}
	if err := p.SetProtectionStatus(ctx, resource.ProtectionStatus{ObservedGeneration: 9}); !errors.Is(err, resource.ErrValidation) {
		t.Errorf("a status from the future: %v, want ErrValidation", err)
	}
	if got, err := p.GetProtection(ctx); err != nil || got.Status.InCluster != resource.InClusterMissing || got.Status.ObservedGeneration != 2 {
		t.Errorf("setting = %+v, %v", got, err)
	}

	rows, err := sqlite.AuditRowsFor(ctx, db, string(resource.KindProtection), "platform", time.Time{}, time.Time{}, 0)
	if err != nil {
		t.Fatal(err)
	}
	// What the cluster holds is an entry; its conditions alone are a status.
	var statusOnly []bool
	for _, r := range rows {
		r.Classify()
		if r.Verb != audit.VerbUpdate {
			t.Errorf("verb = %s, want an update", r.Verb)
		}
		statusOnly = append(statusOnly, r.StatusOnly)
	}
	if len(rows) != 4 || statusOnly[0] || statusOnly[1] || !statusOnly[2] || statusOnly[3] {
		t.Errorf("%d rows, status only %v; want 4: false, false, true, false", len(rows), statusOnly)
	}
}
