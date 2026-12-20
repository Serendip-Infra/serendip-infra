package reconcile_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
)

const (
	lostVolume = "01a28f77-b97a-70d7-8799-40de4effed38"
	found1     = "01a28f79-0000-7000-8000-000000000001"
	found2     = "01a28f79-0000-7000-8000-000000000002"
)

// searchCluster is a vault with what an earlier install left in it.
type searchCluster struct {
	fakeBackups
	runs     map[string]int // reads left
	started  int
	startErr error
	result   reconcile.SearchObservation
	key      string
}

func (c *searchCluster) StartSearch(_ context.Context, a reconcile.BackupAccess, id string, _ []string) (int, error) {
	if c.startErr != nil {
		return 0, c.startErr
	}
	c.key = a.EncryptionKey
	if _, ok := c.runs[id]; !ok {
		c.runs[id] = 1
		c.started++
	}
	return 0, nil
}

func (c *searchCluster) ObserveSearch(_ context.Context, id string) (reconcile.SearchObservation, error) {
	left, ok := c.runs[id]
	if !ok {
		return reconcile.SearchObservation{}, nil
	}
	if left > 0 {
		c.runs[id]--
		return reconcile.SearchObservation{BackupObservation: reconcile.BackupObservation{Found: true, Begun: true}}, nil
	}
	return c.result, nil
}

func (c *searchCluster) RemoveSearch(_ context.Context, id string) (bool, error) {
	_, there := c.runs[id]
	delete(c.runs, id)
	return !there, nil
}

type (
	pointStore = store.Store[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
	vaultStore = store.Store[resource.BackupVaultSpec, resource.BackupVaultStatus]
)

type searchWorld struct {
	*backupWorld
	cluster *searchCluster
}

func newSearchWorld(t *testing.T) *searchWorld {
	t.Helper()
	w := &searchWorld{backupWorld: newBackupWorld(t)}
	at := w.now.Add(-48 * time.Hour)
	backup := func(id string, c resource.BackupConsistency, after time.Duration) reconcile.FoundBackup {
		return reconcile.FoundBackup{ID: id, Volume: lostVolume, Snapshot: "snap-" + id, StartedAt: at.Add(after), EndedAt: at.Add(after + time.Minute), SizeBytes: 42, Files: 3,
			About: resource.BackupAbout{Name: "web-data-" + id[35:], Consistency: c, ComponentID: "old-c", EnvironmentID: "old-e",
				BackupSource: resource.BackupSource{Project: "lost shop", Component: "web", Volume: "data"}}}
	}
	w.cluster = &searchCluster{runs: map[string]int{}, result: reconcile.SearchObservation{
		BackupObservation: reconcile.BackupObservation{Found: true, Done: true},
		Backups:           []reconcile.FoundBackup{backup(found2, resource.BackupLive, time.Hour), backup(found1, resource.BackupStop, 0)}}}
	return w
}

// searchPass is one pass of a new serendipd.
func (w *searchWorld) searchPass(points pointStore, vaults vaultStore) error {
	r := reconcile.NewBackupVaultReconciler(vaults, w.secrets, func(context.Context, string) (string, error) { return "value", nil }, w.cluster,
		func() time.Time { return w.now }).UseSearch(reconcile.SearchStores{Points: points, Projects: w.projects,
		Unsettled: func(ctx context.Context) ([]resource.Approval, error) {
			return w.approvals.List(ctx, store.ListOptions{})
		}})
	return r.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindBackupVault, ID: w.vault.Metadata.ID})
}

func (w *searchWorld) search(t *testing.T, project string) {
	t.Helper()
	v := must[resource.BackupVault](t)(w.vaults.Get(context.Background(), w.vault.Metadata.ID))
	v.Status.Search = &resource.VaultSearch{ID: "s-" + w.now.Format("150405"), Project: project, Phase: resource.VaultSearchQueued, RequestedAt: w.now,
		RequestedBy: &resource.ApprovalActor{Actor: "person:ann"}}
	must[resource.BackupVault](t)(w.vaults.Update(context.Background(), v))
	w.now = w.now.Add(time.Second)
}

func (w *searchWorld) settled(t *testing.T) resource.VaultSearch {
	t.Helper()
	for range 20 {
		_ = w.searchPass(w.points, w.vaults)
		if s := must[resource.BackupVault](t)(w.vaults.Get(context.Background(), w.vault.Metadata.ID)).Status.Search; s.Settled {
			if len(w.cluster.runs) != 0 {
				t.Error("the search's run is left on the cluster")
			}
			return *s
		}
	}
	t.Fatal("the search didn't settle")
	return resource.VaultSearch{}
}

func (w *searchWorld) recorded(t *testing.T) []resource.RecoveryPoint {
	t.Helper()
	return must[[]resource.RecoveryPoint](t)(w.points.List(context.Background(), store.ListOptions{}))
}

func TestVaultSearch_OnlyLooks(t *testing.T) {
	w := newSearchWorld(t)
	w.search(t, "")
	s := w.settled(t)
	if s.Phase != resource.VaultSearchSucceeded || len(s.Found) != 1 {
		t.Fatalf("search = %+v", s)
	}
	f := s.Found[0]
	if f.Volume != lostVolume || f.Backups != 2 || f.Recorded != 0 || !f.Oldest.Before(*f.Newest) || f.Source == nil || f.Source.Project != "lost shop" {
		t.Errorf("found = %+v", f)
	}
	if got := w.recorded(t); len(got) != 0 {
		t.Errorf("%d records made by a search that only looks", len(got))
	}
	if w.cluster.key == "" {
		t.Error("searched without the key")
	}
}

func checkFound(t *testing.T, w *searchWorld, s resource.VaultSearch) {
	t.Helper()
	if s.Phase != resource.VaultSearchSucceeded || len(s.Found) != 1 || s.Found[0].Recorded != 2 {
		t.Fatalf("search = %+v", s)
	}
	got := w.recorded(t)
	if len(got) != 2 {
		t.Fatalf("%d records, want 2", len(got))
	}
	for _, p := range got {
		st := p.Status
		if p.Metadata.OwnerRefs[0].ID != w.proj || p.Spec.Volume != lostVolume || st.Snapshot != "snap-"+p.Metadata.ID || !st.Settled || st.FoundAt == nil ||
			st.RequestedBy.Actor != "person:ann" || p.Spec.Policy != "" {
			t.Errorf("record = %+v", p)
		}
		// Nobody can say a stop held, so it's never called consistent.
		if st.Consistent != nil && *st.Consistent {
			t.Error("claims to be consistent")
		}
		if err := reconcile.CheckRestore(w.vol, p); err != nil {
			t.Errorf("can't be restored: %v", err)
		}
	}
}

// fusedPoints counts creates too.
type fusedPoints struct {
	fusedStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus]
}

func (s fusedPoints) Create(ctx context.Context, p resource.RecoveryPoint) (out resource.RecoveryPoint, err error) {
	err = s.f.do(func() error { out, err = s.Store.Create(ctx, p); return err })
	return out, err
}

// Criterion 12's record half: serendipd killed at each write, before it and
// after it, and then a second search, which adds nothing.
func TestVaultSearch_RecordsOnceWhateverDies(t *testing.T) {
	run := func(t *testing.T, f *fuse) *searchWorld {
		w := newSearchWorld(t)
		w.search(t, w.proj)
		points := fusedPoints{fusedStore[resource.RecoveryPointSpec, resource.RecoveryPointStatus]{w.points, f}}
		vaults := fusedStore[resource.BackupVaultSpec, resource.BackupVaultStatus]{w.vaults, f}
		for range 10 {
			_ = w.searchPass(points, vaults)
		}
		return w
	}
	count := &fuse{}
	checkFound(t, run(t, count), run(t, &fuse{}).settled(t))
	if count.n < 6 {
		t.Fatalf("only %d writes counted: the fuse misses some", count.n)
	}
	for at := 1; at <= count.n; at++ {
		for _, before := range []bool{true, false} {
			f := &fuse{at: at, before: before}
			w := run(t, f)
			if !f.dead {
				t.Fatalf("the fuse at %d never blew", at)
			}
			checkFound(t, w, w.settled(t))
			if w.cluster.started != 1 {
				t.Errorf("at %d: %d runs started", at, w.cluster.started)
			}
			w.search(t, w.proj)
			checkFound(t, w, w.settled(t))
		}
	}
}

func TestVaultSearch_Failures(t *testing.T) {
	for _, tc := range []struct {
		name, reason, project string
		edit                  func(c *searchCluster)
	}{
		{"the wrong key", reconcile.ReasonWrongKey, "", func(c *searchCluster) { c.result.Reason = reconcile.ReasonWrongKey }},
		{"the store is gone", reconcile.ReasonUnreachable, "", func(c *searchCluster) {
			c.startErr = &reconcile.VaultError{Reason: reconcile.ReasonUnreachable}
		}},
		{"refused", reconcile.ReasonBackupNotStarted, "", func(c *searchCluster) { c.startErr = reconcile.ErrBackupRefused }},
		{"can't run anything", reconcile.ReasonVolumesUnsupported, "", func(c *searchCluster) { c.startErr = reconcile.ErrBackupsUnsupported }},
		{"the Project is gone", reconcile.ReasonProjectGone, "gone", func(*searchCluster) {}},
	} {
		w := newSearchWorld(t)
		project := tc.project
		if project == "" {
			project = w.proj
		}
		w.search(t, project)
		tc.edit(w.cluster)
		if s := w.settled(t); s.Phase != resource.VaultSearchFailed || s.Reason != tc.reason {
			t.Errorf("%s: %+v", tc.name, s)
		}
		if n := len(w.recorded(t)); n != 0 {
			t.Errorf("%s: %d records made", tc.name, n)
		}
	}
	w := newSearchWorld(t)
	w.search(t, "")
	w.cluster.startErr = errors.New("a hiccup")
	if err := w.searchPass(w.points, w.vaults); err == nil {
		t.Error("a passing failure must be tried again")
	}
}

// A backup whose record was just deleted is still in the vault for a while.
func TestVaultSearch_LeavesOutWhatIsBeingDeleted(t *testing.T) {
	w := newSearchWorld(t)
	must[resource.Approval](t)(w.approvals.Create(context.Background(), resource.Approval{Metadata: resource.Metadata{Name: "retention"},
		Spec: resource.ApprovalSpec{Action: resource.ApprovalAction{Verb: resource.ApprovalVerbDelete, Target: resource.Scope{Kind: resource.KindRecoveryPoint, ID: found1}}}}))
	w.search(t, w.proj)
	s := w.settled(t)
	if got := w.recorded(t); len(got) != 1 || got[0].Metadata.ID != found2 || s.Found[0].Backups != 1 {
		t.Errorf("recorded %d, found %+v", len(got), s.Found)
	}
}

// What a backup keeps in the vault names where it came from.
func TestBackup_SaysWhatItIsOf(t *testing.T) {
	w := newBackupWorld(t)
	p := w.settle(t, w.ask(t, resource.BackupLive), time.Second)
	want := resource.BackupSource{Project: "p", Application: "shop", Component: "web", Environment: "dev", Volume: "data", VolumeSizeBytes: 1 << 30}
	about := w.runner.about
	if p.Status.Source == nil || *p.Status.Source != want || about.BackupSource != want || about.Name != p.Metadata.Name || about.Consistency != resource.BackupLive {
		t.Errorf("source = %+v, the vault has %+v", p.Status.Source, about)
	}
}
