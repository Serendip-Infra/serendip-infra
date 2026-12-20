package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeClaims is a storage provider that makes apps' volumes.
type fakeClaims struct {
	fakeStorageProvider
	state   reconcile.ClaimState
	err     error
	asked   reconcile.Claim
	create  []bool
	deleted []string
	gone    bool
}

func (f *fakeClaims) EnsureClaim(_ context.Context, c reconcile.Claim, create bool) (reconcile.ClaimState, error) {
	f.asked, f.create = c, append(f.create, create)
	return f.state, f.err
}

func (f *fakeClaims) DeleteClaims(_ context.Context, id string) (bool, error) {
	f.deleted = append(f.deleted, id)
	return f.gone, f.err
}

func (f *fakeClaims) DeleteClaim(_ context.Context, _, name string) (bool, error) {
	f.deleted = append(f.deleted, name)
	return f.gone, f.err
}

type fakePlacer struct {
	place    string
	err      error
	released []string
}

func (f *fakePlacer) ReleaseVolumePlaces(_ context.Context, env string) error {
	f.released = append(f.released, env)
	return f.err
}

func (f *fakePlacer) VolumePlace(context.Context, resource.Component, resource.Environment) (string, error) {
	return f.place, f.err
}

type claimWorld struct {
	volumes *sqlite.Store[resource.VolumeSpec, resource.VolumeStatus]
	claims  *fakeClaims
	placer  *fakePlacer
	r       *reconcile.VolumeReconciler
	id      string
}

func newClaimWorld(t *testing.T) *claimWorld {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	comps := sqlite.NewStore[resource.ComponentSpec, resource.ComponentStatus](db, resource.KindComponent)
	envs := sqlite.NewStore[resource.EnvironmentSpec, resource.EnvironmentStatus](db, resource.KindEnvironment)
	w := &claimWorld{volumes: sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](db, resource.KindVolume),
		claims: &fakeClaims{}, placer: &fakePlacer{place: "ns-dev"}}
	c, err := comps.Create(ctx, resource.Component{Metadata: resource.Metadata{Name: "web"}, Spec: resource.ComponentSpec{Image: "nginx"}})
	if err != nil {
		t.Fatal(err)
	}
	e, err := envs.Create(ctx, resource.Environment{Metadata: resource.Metadata{Name: "dev"}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := w.volumes.Create(ctx, resource.NewComponentVolume(c.Metadata, e.Metadata.ID, resource.ComponentVolume{Name: "data", MountPath: "/data", SizeBytes: 1 << 30}))
	if err != nil {
		t.Fatal(err)
	}
	w.id = v.Metadata.ID
	w.r = reconcile.NewVolumeReconciler(w.volumes, w.claims).UseApps(comps, envs, w.placer)
	return w
}

func (w *claimWorld) reconcile() error {
	return w.r.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindVolume, ID: w.id})
}

func (w *claimWorld) get(t *testing.T) resource.Volume {
	t.Helper()
	v, err := w.volumes.Get(context.Background(), w.id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func (w *claimWorld) attach(t *testing.T) {
	t.Helper()
	v := w.get(t)
	v.Status.AttachedTo = "d1"
	if _, err := w.volumes.Update(context.Background(), v); err != nil {
		t.Fatal(err)
	}
}

func wantBound(t *testing.T, v resource.Volume, status resource.ConditionStatus, reason string) {
	t.Helper()
	if len(v.Status.Conditions) != 1 || v.Status.Conditions[0].Type != "Bound" || v.Status.Conditions[0].Status != status || v.Status.Conditions[0].Reason != reason {
		t.Fatalf("conditions = %+v, want Bound %s %s", v.Status.Conditions, status, reason)
	}
}

var (
	waitingClaim = reconcile.ClaimState{Exists: true, Reason: reconcile.ReasonWaitingForFirstUse, Copies: 1}
	boundClaim   = reconcile.ClaimState{Exists: true, Bound: true, Copies: 1, Nodes: []string{"n1"}}
)

func TestVolumeReconciler_AppVolume(t *testing.T) {
	w := newClaimWorld(t)
	w.claims.state = waitingClaim
	if err := w.reconcile(); err != nil {
		t.Fatalf("waiting and unattached = %v, want no early retry", err)
	}
	v := w.get(t)
	wantBound(t, v, resource.ConditionFalse, reconcile.ReasonWaitingForFirstUse)
	want := reconcile.Claim{VolumeID: w.id, Name: "vol-" + w.id + "-0", Place: "ns-dev", SizeBytes: 1 << 30, Storage: resource.StorageLocal}
	if w.claims.asked != want || v.Status.Claim != want.Name || v.Status.Protection != nil || v.Status.SizeEnforced == nil || *v.Status.SizeEnforced {
		t.Fatalf("asked %+v, status %+v", w.claims.asked, v.Status)
	}

	// Attached, it's about to bind: looked at again soon.
	w.attach(t)
	if _, ok := errors.AsType[reconcile.RequeueAfter](w.reconcile()); !ok {
		t.Error("waiting and attached: want an early retry")
	}
	w.claims.state = boundClaim
	if err := w.reconcile(); err != nil {
		t.Fatal(err)
	}
	v = w.get(t)
	wantBound(t, v, resource.ConditionTrue, "Bound")
	if !slices.Equal(v.Status.Nodes, []string{"n1"}) || v.Status.Protection == nil || v.Status.Protection.Copies != 1 || v.Status.AttachedTo != "d1" {
		t.Fatalf("status = %+v", v.Status)
	}

	// No drift, no write.
	if err := w.reconcile(); err != nil {
		t.Fatal(err)
	}
	if got := w.get(t).Metadata.ResourceVersion; got != v.Metadata.ResourceVersion {
		t.Errorf("a second pass wrote the Volume (v%d -> v%d)", v.Metadata.ResourceVersion, got)
	}
	if w.claims.ensureCalls != 0 {
		t.Error("spec 007's Ensure ran for an app's Volume")
	}
}

// While nothing can count a volume's copies, the last count isn't shown as
// if it still held.
func TestVolumeReconciler_ProtectionIsUnknownWhileTheStorageIsnt(t *testing.T) {
	w := newClaimWorld(t)
	w.claims.state = reconcile.ClaimState{Exists: true, Bound: true, Nodes: []string{"n1", "n2"}, Copies: 2, Wanted: 2}
	if err := w.reconcile(); err != nil {
		t.Fatal(err)
	}
	if p := w.get(t).Status.Protection; p == nil || p.Copies != 2 || p.Wanted != 2 {
		t.Fatalf("protection = %+v", p)
	}
	w.claims.err = reconcile.ErrReplicatedNotReady
	if _, ok := errors.AsType[reconcile.RequeueAfter](w.reconcile()); !ok {
		t.Error("want a retry")
	}
	v := w.get(t)
	wantBound(t, v, resource.ConditionFalse, reconcile.ReasonStorageNotInstalled)
	if v.Status.Protection != nil || len(v.Status.Nodes) != 2 {
		t.Errorf("status = %+v", v.Status)
	}
}

// Storage that was made and is gone is reported, and never made again
// empty, however often it's looked at. It's last seen waiting here: an app
// can write before it's ever seen bound.
func TestVolumeReconciler_MissingDataIsNotReplaced(t *testing.T) {
	w := newClaimWorld(t)
	// Making it failed at first: that doesn't count as made.
	w.claims.err = errors.New("no class")
	if _, ok := errors.AsType[reconcile.RequeueAfter](w.reconcile()); !ok || w.get(t).Status.Claim != "" {
		t.Fatalf("after a failure, claim = %q; want none recorded and a retry", w.get(t).Status.Claim)
	}
	w.claims.err, w.claims.state = nil, waitingClaim
	if err := w.reconcile(); err != nil {
		t.Fatal(err)
	}
	w.claims.state = reconcile.ClaimState{}
	for range 2 {
		if err := w.reconcile(); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(w.claims.create, []bool{true, true, false, false}) {
		t.Fatalf("create = %v, want never again once it was made", w.claims.create)
	}
	v := w.get(t)
	wantBound(t, v, resource.ConditionFalse, reconcile.ReasonDataMissing)
	if v.Status.Protection == nil || v.Status.Protection.Copies != 0 {
		t.Errorf("protection = %+v, want 0 copies", v.Status.Protection)
	}
}

func TestVolumeReconciler_AppVolumeWaitsAndFails(t *testing.T) {
	tests := []struct {
		name    string
		set     func(*claimWorld)
		reason  string
		requeue bool
	}{
		{"no place yet", func(w *claimWorld) { w.placer.place = "" }, reconcile.ReasonPending, true},
		{"platform not ready", func(w *claimWorld) { w.placer.err = reconcile.ErrProviderNotReady }, reconcile.ReasonProviderNotReady, true},
		{"storage fails", func(w *claimWorld) { w.claims.err = errors.New("no class") }, "EnsureFailed", true},
		{"storage can't", func(w *claimWorld) { w.claims.err = reconcile.ErrClaimsUnsupported }, reconcile.ReasonVolumesUnsupported, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := newClaimWorld(t)
			w.attach(t)
			tc.set(w)
			err := w.reconcile()
			if _, ok := errors.AsType[reconcile.RequeueAfter](err); ok != tc.requeue || (err != nil && !ok) {
				t.Errorf("Reconcile = %v, want an early retry: %v", err, tc.requeue)
			}
			wantBound(t, w.get(t), resource.ConditionFalse, tc.reason)
		})
	}
	// A provider that only makes spec 007's Volumes.
	w := newClaimWorld(t)
	if err := reconcile.NewVolumeReconciler(w.volumes, &fakeStorageProvider{}).Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindVolume, ID: w.id}); err != nil {
		t.Fatal(err)
	}
	wantBound(t, w.get(t), resource.ConditionFalse, reconcile.ReasonVolumesUnsupported)
}

func TestVolumeCleanup(t *testing.T) {
	ref := func(spec string) resource.ApprovalRef {
		return resource.ApprovalRef{Kind: resource.KindVolume, ID: "v1", LastSpec: json.RawMessage(spec)}
	}
	app := ref(`{"sizeBytes":1,"component":"c","environment":"e","name":"data"}`)
	f := &fakeClaims{}
	clean := reconcile.VolumeCleanup(f, nil)
	if err := clean(context.Background(), ref(`{"sizeBytes":1}`)); err != nil || len(f.deleted) != 0 {
		t.Errorf("a Volume made directly: %v, deleted %v; want its own reconciler to remove it", err, f.deleted)
	}
	if err := clean(context.Background(), app); err == nil || !strings.Contains(err.Error(), "still being removed") {
		t.Errorf("not gone yet = %v, want an error so it's retried", err)
	}
	f.gone = true
	for _, r := range []resource.ApprovalRef{app, ref(`{damaged`)} {
		if err := clean(context.Background(), r); err != nil {
			t.Errorf("gone = %v", err)
		}
	}
	if len(f.deleted) != 3 {
		t.Errorf("deleted %v, want three calls for v1", f.deleted)
	}
}

// Spec 032 criterion 5: the server stops after a cascade removed an app's
// Volume and before its data is gone. The next one finishes from what the
// Approval kept, and Verified waits for the data.
func TestVolumeCleanup_CrashBetweenDeleteAndCleanUp(t *testing.T) {
	f := newApprovalFixture(t)
	ctx := context.Background()
	volumes := sqlite.NewStore[resource.VolumeSpec, resource.VolumeStatus](f.db, resource.KindVolume)
	v := resource.NewComponentVolume(resource.Metadata{ID: f.project.Metadata.ID, Name: "web"}, f.project.Metadata.ID, resource.ComponentVolume{Name: "data", SizeBytes: 1})
	v.Metadata.OwnerRefs = []resource.OwnerRef{{Kind: resource.KindProject, ID: f.project.Metadata.ID}}
	v.Metadata.Relationships = nil
	v, err := volumes.Create(ctx, v)
	if err != nil {
		t.Fatal(err)
	}
	a := f.create(resource.ApprovalApproved, []resource.ApprovalRef{
		{Kind: resource.KindOrganization, ID: f.org.Metadata.ID, Name: "acme"}, {Kind: resource.KindProject, ID: f.project.Metadata.ID, Name: "web"},
		{Kind: resource.KindSecret, ID: f.s1.Metadata.ID, Name: "db"}, {Kind: resource.KindSecret, ID: f.s2.Metadata.ID, Name: "api"},
		{Kind: resource.KindVolume, ID: v.Metadata.ID, Name: v.Metadata.Name},
	}, time.Time{})
	storage := &fakeClaims{}
	// server is a new process: nothing in memory survives from the last.
	server := func() *reconcile.ApprovalReconciler {
		return reconcile.NewApprovalReconciler(f.approvals,
			func(ctx context.Context, kind resource.Kind, id string, cascade bool) error {
				return sqlite.NewStore[json.RawMessage, json.RawMessage](f.db, kind).Delete(ctx, id, cascade)
			},
			map[resource.Kind]reconcile.CleanupFunc{resource.KindVolume: reconcile.VolumeCleanup(storage, nil)},
			func(ctx context.Context, kind resource.Kind, id string) (bool, error) {
				return sqlite.ResourceExists(ctx, f.db, kind, id)
			}, func() time.Time { return f.now })
	}
	run := func() { _ = server().Reconcile(ctx, graph.ResourceRef{Kind: resource.KindApproval, ID: a.Metadata.ID}) }

	run() // deletes the records, and stops before any clean-up
	if f.exists(resource.KindVolume, v.Metadata.ID) || len(storage.deleted) != 0 {
		t.Fatalf("after the delete: exists %t, storage asked %v", f.exists(resource.KindVolume, v.Metadata.ID), storage.deleted)
	}
	run() // the next server asks for the data to go; a pod still has it
	got := f.get(a)
	if len(storage.deleted) != 1 {
		t.Fatalf("storage asked %v, want once", storage.deleted)
	}
	named := slices.ContainsFunc(got.Status.BlastRadius, func(r resource.ApprovalRef) bool {
		return r.Kind == resource.KindVolume && r.Name == "web-data" && !r.CleanedUp
	})
	if !named || got.Status.Settled || condition(got, resource.ApprovalConditionVerified).Status == resource.ConditionTrue {
		t.Fatalf("with the data still there: %+v", got.Status)
	}
	storage.gone = true
	run()
	if got = f.get(a); !got.Status.Settled || condition(got, resource.ApprovalConditionVerified).Status != resource.ConditionTrue {
		t.Errorf("once it's gone: %+v", got.Status)
	}
}
