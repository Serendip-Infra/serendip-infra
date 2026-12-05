package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// Spec 030 T013 (plan decision 13): each person's Deployment write that
// asks for a deploy opens exactly one delivery record, in the write's
// transaction; a status-only write by the reconciler opens none, and a
// failed write leaves none.

// records reads a Deployment's delivery records, oldest first.
func (d *deployWorld) records(t *testing.T, id string) []store.DeliveryRecord {
	t.Helper()
	rs, err := sqlite.NewDeliveries(d.db).Of(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return rs
}

func TestDeployments_OpenDeliveryRecords(t *testing.T) {
	d := newDeployWorld(t)

	// Create opens one, via a write, for "the latest", at version 1.
	got := d.do("tok-devops", http.MethodPost, "/v1/deployments", d.deployment(d.dev, ""))
	if got.Code != http.StatusCreated {
		t.Fatalf("deploy to dev: %d %s", got.Code, got.Body)
	}
	dev := decodeDeployment(t, got.Body.Bytes())
	rs := d.records(t, dev.Metadata.ID)
	if len(rs) != 1 {
		t.Fatalf("%d records after the create, want 1", len(rs))
	}
	r := rs[0]
	if r.Via != delivery.ViaWrite || r.RequestedRelease != "" || r.DeploymentVersion != 1 || r.Component != d.web ||
		r.Environment != d.dev || r.ApplicationID != d.app || r.ProjectID != d.proj || !r.RequestedAt.Equal(dev.Metadata.UpdatedAt.Truncate(1e6)) {
		t.Errorf("the create's record = %+v", r)
	}

	// A refused create (a second Deployment in dev) opens none.
	if got := d.do("tok-devops", http.MethodPost, "/v1/deployments", d.deployment(d.dev, "")); got.Code != http.StatusConflict {
		t.Fatalf("a second Deployment in dev: %d %s", got.Code, got.Body)
	}

	// The reconciler's status write opens none.
	d.running(t, dev.Metadata.ID, "cmp-web-r1")
	if n := len(d.records(t, dev.Metadata.ID)); n != 1 {
		t.Errorf("%d records after a status write, want 1", n)
	}

	// A label change asks for no deploy: none.
	dev = decodeDeployment(t, d.do("tok-devops", http.MethodGet, "/v1/deployments/"+dev.Metadata.ID, nil).Body.Bytes())
	dev.Metadata.Labels = map[string]string{"team": "shop"}
	if got := d.do("tok-devops", http.MethodPut, "/v1/deployments/"+dev.Metadata.ID, dev); got.Code != http.StatusOK {
		t.Fatalf("label: %d %s", got.Code, got.Body)
	}
	if n := len(d.records(t, dev.Metadata.ID)); n != 1 {
		t.Errorf("%d records after a label change, want 1", n)
	}

	// New overrides do: one more, at the write's version, superseding the
	// first (not Ready).
	dev = decodeDeployment(t, d.do("tok-devops", http.MethodGet, "/v1/deployments/"+dev.Metadata.ID, nil).Body.Bytes())
	dev.Spec.Overrides = resource.DeploymentOverrides{Env: map[string]string{"TIER": "dev"}}
	got = d.do("tok-devops", http.MethodPut, "/v1/deployments/"+dev.Metadata.ID, dev)
	if got.Code != http.StatusOK {
		t.Fatalf("overrides: %d %s", got.Code, got.Body)
	}
	updated := decodeDeployment(t, got.Body.Bytes())
	rs = d.records(t, dev.Metadata.ID)
	if len(rs) != 2 || rs[1].Via != delivery.ViaWrite || rs[1].DeploymentVersion != updated.Metadata.ResourceVersion {
		t.Fatalf("records after the overrides = %+v", rs)
	}
	if rs[0].SupersededAt.IsZero() || rs[0].SupersedeCause != "" {
		t.Errorf("the first record = %+v, want superseded by the write", rs[0])
	}

	// A stale write fails and opens none.
	if got := d.do("tok-devops", http.MethodPut, "/v1/deployments/"+dev.Metadata.ID, dev); got.Code != http.StatusConflict {
		t.Fatalf("a stale write: %d %s", got.Code, got.Body)
	}
	if n := len(d.records(t, dev.Metadata.ID)); n != 2 {
		t.Errorf("%d records after a failed write, want 2", n)
	}

	// Promote creates staging's Deployment with one record via promote,
	// for the release dev runs; promoting the same release again writes
	// nothing and opens none.
	got = d.do("tok-devops", http.MethodPost, "/v1/deployments/"+dev.Metadata.ID+"/promote", map[string]any{"to": d.staging})
	if got.Code != http.StatusCreated {
		t.Fatalf("promote to staging: %d %s", got.Code, got.Body)
	}
	staging := decodeDeployment(t, got.Body.Bytes())
	if rs := d.records(t, staging.Metadata.ID); len(rs) != 1 || rs[0].Via != delivery.ViaPromote || rs[0].RequestedRelease != "cmp-web-r1" {
		t.Errorf("staging's records after the promote = %+v", rs)
	}
	if got := d.do("tok-devops", http.MethodPost, "/v1/deployments/"+dev.Metadata.ID+"/promote", map[string]any{"to": d.staging}); got.Code != http.StatusOK {
		t.Fatalf("promote again: %d %s", got.Code, got.Body)
	}
	if n := len(d.records(t, staging.Metadata.ID)); n != 1 {
		t.Errorf("%d records after promoting the same release, want 1", n)
	}
	// A new release promoted updates staging, with one more record.
	d.running(t, staging.Metadata.ID, "cmp-web-r1")
	d.running(t, dev.Metadata.ID, "cmp-web-r2")
	if got := d.do("tok-devops", http.MethodPost, "/v1/deployments/"+dev.Metadata.ID+"/promote", map[string]any{"to": d.staging}); got.Code != http.StatusOK {
		t.Fatalf("promote r2: %d %s", got.Code, got.Body)
	}
	if rs := d.records(t, staging.Metadata.ID); len(rs) != 2 || rs[1].Via != delivery.ViaPromote || rs[1].RequestedRelease != "cmp-web-r2" {
		t.Errorf("staging's records after promoting r2 = %+v", rs)
	}
}

// A PUT opens a record only when it asks for a deploy: a release change
// either way does, empty overrides where there were none don't.
func TestDeployments_WhichPutsOpenARecord(t *testing.T) {
	d := newDeployWorld(t)
	got := d.do("tok-devops", http.MethodPost, "/v1/deployments", d.deployment(d.dev, ""))
	if got.Code != http.StatusCreated {
		t.Fatalf("deploy to dev: %d %s", got.Code, got.Body)
	}
	id := decodeDeployment(t, got.Body.Bytes()).Metadata.ID
	d.running(t, id, "cmp-web-r1")
	put := func(change func(*resource.Deployment)) {
		t.Helper()
		dep := decodeDeployment(t, d.do("tok-devops", http.MethodGet, "/v1/deployments/"+id, nil).Body.Bytes())
		change(&dep)
		if got := d.do("tok-devops", http.MethodPut, "/v1/deployments/"+id, dep); got.Code != http.StatusOK {
			t.Fatalf("PUT: %d %s", got.Code, got.Body)
		}
	}
	for _, step := range []struct {
		name   string
		change func(*resource.Deployment)
		want   int
	}{
		{"empty overrides where there were none", func(dep *resource.Deployment) {
			dep.Spec.Overrides = resource.DeploymentOverrides{Env: map[string]string{}, Config: map[string]any{}}
		}, 1},
		{"the latest to a release", func(dep *resource.Deployment) { dep.Spec.Release = "cmp-web-r1" }, 2},
		{"the same release again, with a label", func(dep *resource.Deployment) { dep.Metadata.Labels = map[string]string{"a": "b"} }, 2},
		{"a release back to the latest", func(dep *resource.Deployment) { dep.Spec.Release = "" }, 3},
	} {
		put(step.change)
		if n := len(d.records(t, id)); n != step.want {
			t.Errorf("%s: %d records, want %d", step.name, n, step.want)
		}
	}
}

// A record that can't be written fails the whole write: the Deployment
// is as it was, with no audit row for it.
func TestDeployments_AFailedRecordFailsTheWrite(t *testing.T) {
	d := newDeployWorld(t)
	got := d.do("tok-devops", http.MethodPost, "/v1/deployments", d.deployment(d.dev, ""))
	if got.Code != http.StatusCreated {
		t.Fatalf("deploy to dev: %d %s", got.Code, got.Body)
	}
	dev := decodeDeployment(t, got.Body.Bytes())
	if _, err := d.db.Exec(`CREATE TRIGGER fail_delivery BEFORE INSERT ON delivery BEGIN SELECT RAISE(ABORT, 'injected'); END`); err != nil {
		t.Fatal(err)
	}
	audits := func() int {
		var n int
		if err := d.db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE resource_id = ?`, dev.Metadata.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := audits()
	dev.Spec.Overrides = resource.DeploymentOverrides{Env: map[string]string{"TIER": "dev"}}
	got = d.do("tok-devops", http.MethodPut, "/v1/deployments/"+dev.Metadata.ID, dev)
	if got.Code != http.StatusInternalServerError {
		t.Fatalf("PUT with a failing record: %d %s", got.Code, got.Body)
	}
	stored := decodeDeployment(t, d.do("tok-devops", http.MethodGet, "/v1/deployments/"+dev.Metadata.ID, nil).Body.Bytes())
	if stored.Metadata.ResourceVersion != dev.Metadata.ResourceVersion || len(stored.Spec.Overrides.Env) != 0 {
		t.Errorf("after the failed write: version %d overrides %v, want %d and none", stored.Metadata.ResourceVersion, stored.Spec.Overrides.Env, dev.Metadata.ResourceVersion)
	}
	if n := audits(); n != before {
		t.Errorf("the failed write left %d audit rows", n-before)
	}
	// A create fails whole too: promoting into staging, which has no
	// Deployment yet, makes none.
	d.running(t, dev.Metadata.ID, "cmp-web-r1")
	if got := d.do("tok-devops", http.MethodPost, "/v1/deployments/"+dev.Metadata.ID+"/promote", map[string]any{"to": d.staging}); got.Code != http.StatusInternalServerError {
		t.Fatalf("promote with a failing record: %d %s", got.Code, got.Body)
	}
	var n int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM resources WHERE kind = 'Deployment' AND owner_refs LIKE ?`, "%"+d.staging+"%").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("a failed promote left %d Deployments in staging", n)
	}
}
