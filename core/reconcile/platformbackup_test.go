package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeService is a Secrets or Identity service.
type fakeService struct {
	w       *platformWorld
	mu      sync.Mutex
	stopped bool
	stops   int
	// failStarts is how many requests to start it fail.
	failStarts int
}

func (s *fakeService) StateVolumes() []reconcile.StateVolume {
	return []reconcile.StateVolume{{Name: "data", Partition: "p", Claim: "c"}}
}
func (s *fakeService) StateVersion() string { return "1.2.3" }

func (s *fakeService) set(stopped bool) error {
	return s.w.do(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if stopped {
			s.stops++
		}
		if !stopped && s.failStarts > 0 {
			s.failStarts--
			return errors.New("the API server is busy")
		}
		s.stopped = stopped
		return nil
	})
}
func (s *fakeService) StopState(context.Context) error  { return s.set(true) }
func (s *fakeService) StartState(context.Context) error { return s.set(false) }
func (s *fakeService) State(context.Context) (reconcile.StateService, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return reconcile.StateService{Stopped: s.stopped, Serving: !s.stopped}, nil
}

// fakePlatformRunner keeps the vault's snapshots as "<backup>/<part>".
type fakePlatformRunner struct {
	w       *platformWorld
	mu      sync.Mutex
	jobs    map[string]bool // backup ID
	vault   map[string]bool
	mark    string
	uploads map[resource.PlatformPart]bool
	about   reconcile.PlatformAbout
	sent    []string
	// releases is the releases file sent.
	releases []byte
	bad      map[resource.PlatformPart]string // reason an upload fails with
	copyErr  error
	onCopy   func()
	onSend   func()
	busy     bool
	unready  bool
	checks   int // the vault's checks: each writes a test object
}

func (f *fakePlatformRunner) CheckVault(context.Context, reconcile.BackupAccess) error {
	f.checks++
	return nil
}
func (f *fakePlatformRunner) ReadVaultMark(context.Context, reconcile.BackupAccess) (string, error) {
	return f.mark, nil
}
func (f *fakePlatformRunner) WriteVaultMark(_ context.Context, _ reconcile.BackupAccess, install string) error {
	f.mark = install
	return nil
}

func (f *fakePlatformRunner) PreparePlatform(_ context.Context, _ reconcile.BackupAccess, run reconcile.PlatformRun) error {
	if f.busy {
		return reconcile.ErrVolumeBusy
	}
	return f.w.do(func() error {
		f.mu.Lock()
		defer f.mu.Unlock()
		if !f.jobs[run.ID] {
			f.jobs[run.ID], f.uploads = true, map[resource.PlatformPart]bool{}
		}
		return nil
	})
}

func (f *fakePlatformRunner) ObservePlatformPart(_ context.Context, run reconcile.PlatformRun, part resource.PlatformPart) (o reconcile.PlatformObservation, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	o.Found, o.Begun = f.jobs[run.ID], f.jobs[run.ID]
	if !f.uploads[part] {
		o.Ready = o.Found && !f.unready
		return o, nil
	}
	o.Done, o.Reason, o.Message = true, f.bad[part], f.bad[part]
	if o.Reason == "" {
		o.Snapshot, o.SizeBytes, o.AddedBytes = "s-"+string(part), 10, 3
	}
	return o, nil
}

func (f *fakePlatformRunner) CopyPlatformPart(_ context.Context, _ reconcile.PlatformRun, part resource.PlatformPart) (reconcile.PlatformFiles, error) {
	if f.onCopy != nil {
		f.onCopy()
	}
	for _, s := range f.w.services {
		if st, _ := s.State(context.Background()); !st.Stopped {
			f.w.t.Error("it copied while a service ran")
		}
	}
	return reconcile.PlatformFiles{"data/" + string(part): "sum"}, f.copyErr
}

func (f *fakePlatformRunner) SendPlatformHost(_ context.Context, _ reconcile.PlatformRun, about reconcile.PlatformAbout, files []reconcile.PlatformFile) error {
	if f.onSend != nil {
		f.onSend()
	}
	return f.w.do(func() error {
		f.about, f.sent = about, nil
		for _, file := range files {
			f.sent = append(f.sent, fmt.Sprintf("%s %v", file.Name, file.Private))
			if file.Name == reconcile.ReleasesFile {
				rc, err := file.Open()
				if err != nil {
					return err
				}
				f.releases, err = io.ReadAll(rc)
				rc.Close()
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}

func (f *fakePlatformRunner) UploadPlatformPart(_ context.Context, run reconcile.PlatformRun, part resource.PlatformPart) error {
	return f.w.do(func() error {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.uploads[part] = true
		if f.bad[part] == "" {
			f.vault[run.ID+"/"+string(part)] = true
		}
		return nil
	})
}

func (f *fakePlatformRunner) RemovePlatform(_ context.Context, id string) (bool, error) {
	return true, f.w.do(func() error { f.mu.Lock(); defer f.mu.Unlock(); delete(f.jobs, id); return nil })
}

func (f *fakePlatformRunner) ForgetPlatform(_ context.Context, _ reconcile.BackupAccess, _, id string) (bool, error) {
	return true, f.w.do(func() error {
		for k := range f.vault {
			if strings.HasPrefix(k, id+"/") {
				delete(f.vault, k)
			}
		}
		return nil
	})
}

// platformWorld is an install with a vault and a saved recovery kit.
type platformWorld struct {
	*backupWorld
	t        *testing.T
	fmu      sync.Mutex
	f        *fuse
	points   *sqlite.Store[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]
	policies *sqlite.Store[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus]
	policy   resource.PlatformBackupPolicy
	services map[resource.PlatformPart]*fakeService
	run      *fakePlatformRunner
	copies   map[string]bool // copies of the store on this machine
	ready    bool            // the services are set up
	// slowStore holds the copy of the store until it's closed.
	slowStore          chan struct{}
	storeErr, filesErr error
	// releases are what the application platform answers, or releasesErr.
	releases    []resource.SavedRelease
	releasesErr error
	r           *reconcile.PlatformRecoveryPointReconciler
}

// do is fuse.do, for calls from more than one goroutine.
func (w *platformWorld) do(op func() error) error {
	w.fmu.Lock()
	defer w.fmu.Unlock()
	return w.f.do(op)
}

func (w *platformWorld) PrivateFiles(context.Context) (map[string][]byte, error) {
	return map[string][]byte{"keys.json": []byte("k")}, w.filesErr
}

func (w *platformWorld) CopyStore(_ context.Context, id string) (reconcile.StoreCopy, error) {
	if w.slowStore != nil {
		<-w.slowStore
	}
	err := w.do(func() error { w.copies[id] = true; return nil })
	if err == nil {
		err = w.storeErr
	}
	return reconcile.StoreCopy{Schema: 16, File: reconcile.PlatformFile{SHA256: "sum", Open: func() (io.ReadCloser, error) { return nil, nil }}}, err
}

func (w *platformWorld) RemoveStoreCopy(id string) error { delete(w.copies, id); return nil }

type platformPoints struct {
	*sqlite.Store[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus]
	w *platformWorld
}

func (s platformPoints) Update(ctx context.Context, p resource.PlatformRecoveryPoint) (out resource.PlatformRecoveryPoint, err error) {
	err = s.w.do(func() error { out, err = s.Store.Update(ctx, p); return err })
	return out, err
}

type platformAtomic struct {
	store.Atomic
	w *platformWorld
}

func (a platformAtomic) Atomically(ctx context.Context, fn func(store.Tx) error) error {
	return a.w.do(func() error { return a.Atomic.Atomically(ctx, fn) })
}

func newPlatformWorld(t *testing.T) *platformWorld {
	t.Helper()
	w := &platformWorld{backupWorld: newBackupWorld(t), t: t, copies: map[string]bool{}, services: map[resource.PlatformPart]*fakeService{}}
	w.points = sqlite.NewStore[resource.PlatformRecoveryPointSpec, resource.PlatformRecoveryPointStatus](w.db, resource.KindPlatformRecoveryPoint)
	w.policies = sqlite.NewStore[resource.PlatformBackupPolicySpec, resource.PlatformBackupPolicyStatus](w.db, resource.KindPlatformBackupPolicy)
	w.services[resource.PartSecrets], w.services[resource.PartIdentity] = &fakeService{w: w}, &fakeService{w: w}
	w.run = &fakePlatformRunner{w: w, jobs: map[string]bool{}, vault: map[string]bool{}, bad: map[resource.PlatformPart]string{}}
	w.policy = must[resource.PlatformBackupPolicy](t)(w.policies.Create(context.Background(), resource.PlatformBackupPolicy{
		Metadata: resource.Metadata{Name: "platform"}, Spec: resource.PlatformBackupPolicySpec{Vault: w.vault.Metadata.ID},
		Status: resource.PlatformBackupPolicyStatus{Kit: &resource.RecoveryKit{From: resource.KitSources{Vault: w.vault.Metadata.ID}}}}))
	w.start(&fuse{})
	return w
}

// start is a new serendipd: f ends it at one step.
func (w *platformWorld) start(f *fuse) {
	if w.r != nil {
		w.r.Close()
	}
	w.fmu.Lock()
	w.f, w.ready = f, true
	w.fmu.Unlock()
	w.r = reconcile.NewPlatformRecoveryPointReconciler(reconcile.PlatformBackupDeps{
		Points: platformPoints{w.points, w}, Policies: w.policies, Approvals: w.approvals, Atomic: platformAtomic{sqlite.NewDB(w.db), w},
		Vaults: reconcile.VaultAccess{Vaults: w.vaults, Secrets: w.secrets, Read: func(context.Context, string) (string, error) { return "value", nil }},
		Marks:  sqlite.VaultMarks{DB: w.db}, Provider: w.run, Host: w,
		Keepers: func() (map[resource.PlatformPart]reconcile.StateKeeper, error) {
			if !w.ready {
				return nil, reconcile.ErrProviderNotReady
			}
			out := map[resource.PlatformPart]reconcile.StateKeeper{}
			for part, s := range w.services {
				out[part] = s
			}
			return out, nil
		},
		Releases: func(context.Context) ([]resource.SavedRelease, error) { return w.releases, w.releasesErr },
		Enqueue:  func(graph.ResourceRef) {}, Now: func() time.Time { return w.now },
	})
}

func (w *platformWorld) ask() string {
	w.t.Helper()
	p := resource.NewPlatformRecoveryPoint(w.vault.Metadata.ID, "", false, w.now)
	p.Metadata.ID = id.New()
	p.Metadata.Name += "-" + p.Metadata.ID[len(p.Metadata.ID)-6:]
	p.Status.RequestedBy, p.Status.StopDecision = &resource.ApprovalActor{Actor: "dana"}, "allowed"
	return must[resource.PlatformRecoveryPoint](w.t)(w.points.Create(context.Background(), p)).Metadata.ID
}

func (w *platformWorld) get(id string) resource.PlatformRecoveryPoint {
	w.t.Helper()
	return must[resource.PlatformRecoveryPoint](w.t)(w.points.Get(context.Background(), id))
}

func (w *platformWorld) pass(id string) error {
	return w.r.Reconcile(context.Background(), graph.ResourceRef{Kind: resource.KindPlatformRecoveryPoint, ID: id})
}

// settled reconciles until nothing of the backup is left.
func (w *platformWorld) settled(id string) resource.PlatformRecoveryPoint {
	w.t.Helper()
	for range 4000 {
		_ = w.pass(id)
		if p := w.get(id); p.Status.Settled {
			return p
		}
		time.Sleep(time.Millisecond)
	}
	p := w.get(id)
	w.t.Fatalf("it never settled: %+v", p.Status)
	return p
}

func (w *platformWorld) reason(p resource.PlatformRecoveryPoint) string {
	i := slices.IndexFunc(p.Status.Conditions, func(c resource.Condition) bool { return c.Type == "Ready" })
	if i < 0 {
		return ""
	}
	return p.Status.Conditions[i].Reason
}

// clean checks that a backup that ended left nothing behind, and that the
// vault never holds one that looks good and isn't.
func (w *platformWorld) clean(p resource.PlatformRecoveryPoint) {
	w.t.Helper()
	for part, s := range w.services {
		if st, _ := s.State(context.Background()); !st.Serving {
			w.t.Errorf("%s is still stopped", part)
		}
	}
	if len(w.copies) != 0 || len(w.run.jobs) != 0 {
		w.t.Errorf("left behind: store copies %v, Jobs %v", w.copies, w.run.jobs)
	}
	n := 0
	for k := range w.run.vault {
		if strings.HasPrefix(k, p.Metadata.ID+"/") {
			n++
		}
	}
	good := p.Status.Phase == resource.PlatformBackupSucceeded
	if good != (n == 3) || !good && n != 0 {
		w.t.Errorf("it %s with %d parts in the vault", p.Status.Phase, n)
	}
	if good != (p.Status.Whole() == nil) {
		w.t.Errorf("it %s, and whole says %v", p.Status.Phase, p.Status.Whole())
	}
	if s := p.Status.Stop; s != nil {
		if s.StartedAgainAt == nil {
			w.t.Error("when the services were started again isn't recorded")
		}
		a, err := w.approvals.Get(context.Background(), s.Approval)
		if err != nil || a.Spec.Action.Verb != resource.ApprovalVerbStop || !a.Status.Decision.ByPolicy {
			w.t.Errorf("the stop's Approval = %+v, %v", a.Status, err)
		}
	}
}

func TestPlatformBackup_Good(t *testing.T) {
	w := newPlatformWorld(t)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	w.releases = []resource.SavedRelease{
		{Component: "c2", Name: "cmp-b-1", Created: at, Content: json.RawMessage(`{"owner":"b"}`)},
		{Component: "c1", Name: "cmp-a-2", Created: at.Add(time.Hour), Content: json.RawMessage(`{"owner":"a"}`)},
		{Component: "c1", Name: "cmp-a-1", Created: at, Content: json.RawMessage(`{"owner":"a"}`)},
	}
	p := w.settled(w.ask())
	w.clean(p)
	var got []resource.SavedRelease
	if err := json.Unmarshal(w.run.releases, &got); err != nil {
		t.Fatalf("the releases file %q: %v", w.run.releases, err)
	}
	if names := []string{got[0].Name, got[1].Name, got[2].Name}; len(got) != 3 || !slices.Equal(names, []string{"cmp-a-1", "cmp-a-2", "cmp-b-1"}) ||
		!got[1].Created.Equal(at.Add(time.Hour)) || string(got[2].Content) != `{"owner":"b"}` {
		t.Errorf("releases sent = %s", w.run.releases)
	}
	if p.Status.Versions.Format != reconcile.PlatformFormat || reconcile.PlatformFormat != 3 {
		t.Errorf("format = %d", p.Status.Versions.Format)
	}
	if p.Status.Phase != resource.PlatformBackupSucceeded || p.Status.AddedBytes != 9 || p.Status.Versions.StoreSchema != 16 || p.Status.Versions.Secrets != "1.2.3" {
		t.Errorf("status = %+v", p.Status)
	}
	slices.Sort(w.run.sent)
	if want := []string{"keys.json true", "manifest.json true", "releases.json true", "store.db false"}; !slices.Equal(w.run.sent, want) {
		t.Errorf("sent %v, want %v", w.run.sent, want)
	}
	if w.run.about.Parts[resource.PartIdentity] != "s-identity" || w.run.mark != p.Status.Install || p.Status.Install == "" {
		t.Errorf("about = %+v, mark %q of install %q", w.run.about, w.run.mark, p.Status.Install)
	}
	loc := w.vault.Spec.Location()
	if m, err := sqlite.VaultMark(context.Background(), w.db, w.vault.Metadata.ID, loc); err != nil || m == nil {
		t.Errorf("the mark isn't remembered: %v, %v", m, err)
	}
}

// serendipd is killed before and after each thing it writes or asks. The
// next one leaves both services up, and no partial backup.
func TestPlatformBackup_KilledAtEachStep(t *testing.T) {
	for _, before := range []bool{true, false} {
		good, at := 0, 1
		for ; ; at++ {
			if at > 100 {
				t.Fatal("it never got through")
			}
			w := newPlatformWorld(t)
			id := w.ask()
			f := &fuse{at: at, before: before}
			w.start(f)
			dead := func() bool { w.fmu.Lock(); defer w.fmu.Unlock(); return f.dead }
			for range 4000 {
				_ = w.pass(id)
				if dead() || w.get(id).Status.Settled {
					break
				}
				time.Sleep(time.Millisecond)
			}
			if !dead() {
				w.r.Close()
				break
			}
			w.start(&fuse{})
			p := w.settled(id)
			w.clean(p)
			if p.Status.Phase == resource.PlatformBackupSucceeded {
				good++
			}
			if t.Failed() {
				t.Fatalf("killed at %d (before: %v): %s, %s", at, before, p.Status.Phase, w.reason(p))
			}
		}
		t.Logf("before %v: %d steps, %d still ended well", before, at-1, good)
		if at < 10 {
			t.Errorf("only %d steps: the kills don't reach the work", at-1)
		}
	}
}

func TestPlatformBackup_Fails(t *testing.T) {
	for name, c := range map[string]struct {
		set    func(w *platformWorld)
		reason string
		part   resource.PlatformPart // named in the result
		stops  int
	}{
		"no recovery kit":           {func(w *platformWorld) { w.policy.Status.Kit = nil; w.save() }, reconcile.ReasonKitNotSaved, "", 0},
		"another vault's":           {func(w *platformWorld) { w.policy.Status.Kit.From.Vault = "other"; w.save() }, reconcile.ReasonKitNotSaved, "", 0},
		"another's vault":           {func(w *platformWorld) { w.run.mark = "other" }, reconcile.ReasonVaultHeldByAnother, "", 0},
		"no such part":              {func(w *platformWorld) { delete(w.services, resource.PartIdentity) }, reconcile.ReasonPartUnsupported, "", 0},
		"the copy fails":            {func(w *platformWorld) { w.run.copyErr = errors.New("disk") }, reconcile.ReasonBackupFailed, resource.PartSecrets, 1},
		"the store can't be copied": {func(w *platformWorld) { w.storeErr = errors.New("full") }, reconcile.ReasonBackupFailed, resource.PartHost, 1},
		"no keys to read":           {func(w *platformWorld) { w.filesErr = errors.New("gone") }, reconcile.ReasonBackupFailed, resource.PartHost, 0},
		"no releases to read":       {func(w *platformWorld) { w.releasesErr = errors.New("platform down") }, reconcile.ReasonBackupFailed, resource.PartHost, 0},
		"an upload fails":           {func(w *platformWorld) { w.run.bad[resource.PartIdentity] = reconcile.ReasonUnreachable }, reconcile.ReasonUnreachable, resource.PartIdentity, 1},
		"the last one fails":        {func(w *platformWorld) { w.run.bad[resource.PartHost] = reconcile.ReasonOutOfMemory }, reconcile.ReasonOutOfMemory, resource.PartHost, 1},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPlatformWorld(t)
			c.set(w)
			p := w.settled(w.ask())
			w.clean(p)
			if got := w.reason(p); got != c.reason || p.Status.Phase != resource.PlatformBackupFailed {
				t.Errorf("%s, %s; want %s", p.Status.Phase, got, c.reason)
			}
			named := slices.ContainsFunc(p.Status.Parts, func(r resource.PlatformPartResult) bool { return r.Part == c.part && r.Error != "" })
			if named != (c.part != "") {
				t.Errorf("parts = %+v", p.Status.Parts)
			}
			if got := w.services[resource.PartSecrets].stops; got != c.stops {
				t.Errorf("stopped %d times, want %d", got, c.stops)
			}
		})
	}
}

func (w *platformWorld) save() {
	w.policy = must[resource.PlatformBackupPolicy](w.t)(w.policies.Update(context.Background(), w.policy))
}

// The services aren't left down for the length of the upload because one
// request failed.
func TestPlatformBackup_StartIsTriedAgain(t *testing.T) {
	w := newPlatformWorld(t)
	w.services[resource.PartIdentity].failStarts = 2
	w.run.onSend = func() {
		for part, s := range w.services {
			if st, _ := s.State(context.Background()); !st.Serving {
				t.Errorf("%s is still stopped during the upload", part)
			}
		}
	}
	p := w.settled(w.ask())
	w.clean(p)
	if p.Status.Phase != resource.PlatformBackupSucceeded {
		t.Errorf("%+v", p.Status)
	}
}

// If they can't be started at all, nothing is uploaded meanwhile, and the
// backup isn't settled until they are.
func TestPlatformBackup_NoUploadWhileNotStarted(t *testing.T) {
	defer reconcile.SetServingWait(time.Second)()
	w := newPlatformWorld(t)
	w.services[resource.PartIdentity].failStarts = 8
	w.run.onSend = func() { t.Error("uploaded with a service still stopped") }
	p := w.settled(w.ask())
	w.clean(p)
	if p.Status.Phase != resource.PlatformBackupFailed || w.reason(p) != reconcile.ReasonServicesNotStarted {
		t.Errorf("%+v", p.Status)
	}
}

// Setting a service up again starts it. What was copied then can't be
// trusted.
func TestPlatformBackup_ServiceStartedDuringTheCopy(t *testing.T) {
	w := newPlatformWorld(t)
	copies := 0
	var mu sync.Mutex
	started := make(chan struct{})
	w.run.onCopy = func() {
		mu.Lock()
		defer mu.Unlock()
		if copies++; copies == 2 {
			go func() {
				time.Sleep(20 * time.Millisecond)
				_ = w.services[resource.PartSecrets].StartState(context.Background())
				close(started)
			}()
		}
	}
	w.slowStore = started
	p := w.settled(w.ask())
	w.clean(p)
	if p.Status.Phase != resource.PlatformBackupFailed {
		t.Errorf("phase = %s", p.Status.Phase)
	}
}

// Once restored elsewhere, the old install writes nothing more.
func TestPlatformBackup_TakenOver(t *testing.T) {
	w := newPlatformWorld(t)
	if p := w.settled(w.ask()); p.Status.Phase != resource.PlatformBackupSucceeded {
		t.Fatal(p.Status)
	}
	w.run.mark = "the-restored-one"
	checks := w.run.checks
	p := w.settled(w.ask())
	if got := w.reason(p); got != reconcile.ReasonTakenOver || w.run.mark != "the-restored-one" || w.run.checks != checks {
		t.Errorf("%s, mark %s, %d checks", got, w.run.mark, w.run.checks-checks)
	}
	m, err := sqlite.VaultMark(context.Background(), w.db, w.vault.Metadata.ID, w.vault.Spec.Location())
	if err != nil || m.TakenBy != "the-restored-one" || m.TakenAt == nil {
		t.Errorf("remembered: %+v, %v", m, err)
	}
}

func TestPlatformBackup_OneAtATime(t *testing.T) {
	w := newPlatformWorld(t)
	first := w.ask()
	w.now = w.now.Add(time.Second)
	second := w.ask()
	_ = w.pass(second)
	if p := w.get(second); w.reason(p) != reconcile.ReasonWaitingForBackup {
		t.Errorf("the second: %+v", p.Status)
	}
	w.clean(w.settled(first))
	w.clean(w.settled(second))
	w.run.busy = true
	third := w.ask()
	_ = w.pass(third)
	if p := w.get(third); w.reason(p) != reconcile.ReasonWaitingForBackup || p.Status.StartedAt != nil {
		t.Errorf("while one is deleted: %+v", p.Status)
	}
}

// Nothing was stopped, so a platform that can't run the Jobs ends only the
// backup.
func TestPlatformBackup_NeverReady(t *testing.T) {
	w := newPlatformWorld(t)
	id := w.ask()
	_ = w.pass(id)
	w.run.mu.Lock()
	w.run.jobs = map[string]bool{}
	w.run.mu.Unlock()
	w.run.unready = true
	_ = w.pass(id)
	if p := w.get(id); p.Status.Phase != resource.PlatformBackupPreparing {
		t.Fatalf("phase = %s", p.Status.Phase)
	}
	w.now = w.now.Add(6 * time.Minute)
	p := w.settled(id)
	w.clean(p)
	if w.reason(p) != reconcile.ReasonBackupNotStarted || w.services[resource.PartSecrets].stops != 0 {
		t.Errorf("%+v", p.Status)
	}
}

// A normal stop of serendipd during the outage starts the services before
// it ends.
func TestPlatformBackup_CloseStartsTheServices(t *testing.T) {
	w := newPlatformWorld(t)
	copying, once := make(chan struct{}), sync.Once{}
	block := make(chan struct{})
	w.slowStore = block
	w.run.onCopy = func() { once.Do(func() { close(copying) }) }
	id := w.ask()
	_ = w.pass(id)
	_ = w.pass(id)
	<-copying
	go func() { time.Sleep(20 * time.Millisecond); close(block) }()
	w.r.Close()
	for part, s := range w.services {
		if st, _ := s.State(context.Background()); !st.Serving {
			t.Errorf("%s is stopped after serendipd ended", part)
		}
	}
	if p := w.get(id); p.Status.Phase.Done() {
		t.Errorf("phase = %s", p.Status.Phase)
	}
	w.slowStore = nil
	w.start(&fuse{})
	p := w.settled(id)
	w.clean(p)
	if w.reason(p) != reconcile.ReasonInterrupted {
		t.Errorf("reason = %s", w.reason(p))
	}
}
