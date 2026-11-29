package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Closed Incidents past retention go, with their comments, through one
// Executed Approval each; resolved and recent ones stay (spec 028 T006).
func TestPurgeClosedIncidents(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	incidents := sqlite.NewStore[resource.IncidentSpec, resource.IncidentStatus](db, resource.KindIncident)
	comments := sqlite.NewStore[resource.IncidentCommentSpec, resource.IncidentCommentStatus](db, resource.KindIncidentComment)
	approvals := sqlite.NewStore[resource.ApprovalSpec, resource.ApprovalStatus](db, resource.KindApproval)
	now := time.Now().UTC()
	mk := func(name string, st resource.IncidentState, closedAgo time.Duration) resource.Incident {
		t.Helper()
		i := resource.Incident{Metadata: resource.Metadata{Name: name},
			Spec: resource.IncidentSpec{Title: name, Severity: resource.IncidentLow, Status: st}}
		if st == resource.IncidentClosed {
			at := now.Add(-closedAgo)
			i.Status.ClosedAt = &at
		}
		got, err := incidents.Create(ctx, i)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	old := mk("INC-1", resource.IncidentClosed, 400*24*time.Hour)
	for _, text := range []string{"rolled back", "fixed the pool"} {
		if _, err := comments.Create(ctx, resource.IncidentComment{
			Metadata: resource.Metadata{Name: "comment", OwnerRefs: []resource.OwnerRef{{Kind: resource.KindIncident, ID: old.Metadata.ID}}},
			Spec:     resource.IncidentCommentSpec{Text: text}}); err != nil {
			t.Fatal(err)
		}
	}
	resolved := mk("INC-2", resource.IncidentResolved, 0)
	recent := mk("INC-3", resource.IncidentClosed, 10*24*time.Hour)

	cutoff := now.Add(-365 * 24 * time.Hour)
	n, err := sqlite.PurgeClosedIncidents(ctx, db, nil, cutoff, 500)
	if err != nil || n != 1 {
		t.Fatalf("PurgeClosedIncidents() = %d, %v; want 1", n, err)
	}
	for id, want := range map[string]bool{old.Metadata.ID: false, resolved.Metadata.ID: true, recent.Metadata.ID: true} {
		if ok, _ := sqlite.ResourceExists(ctx, db, resource.KindIncident, id); ok != want {
			t.Errorf("Incident %s exists = %v, want %v", id, ok, want)
		}
	}
	if left, _ := comments.List(ctx, store.ListOptions{}); len(left) != 0 {
		t.Errorf("comments left = %d, want 0", len(left))
	}
	all, err := approvals.List(ctx, store.ListOptions{Kind: resource.KindApproval})
	if err != nil || len(all) != 1 {
		t.Fatalf("approvals = %d, %v; want 1", len(all), err)
	}
	a := all[0]
	if a.Status.Phase != resource.ApprovalExecuted || !a.Spec.Action.Cascade || a.Spec.Action.Target.ID != old.Metadata.ID || len(a.Status.BlastRadius) != 3 {
		t.Errorf("approval = %+v / %+v, want Executed, a cascade of the Incident and its 2 comments", a.Spec.Action, a.Status)
	}
	if n, err := sqlite.PurgeClosedIncidents(ctx, db, nil, cutoff, 500); err != nil || n != 0 {
		t.Errorf("a second pass = %d, %v; want 0", n, err)
	}
}
