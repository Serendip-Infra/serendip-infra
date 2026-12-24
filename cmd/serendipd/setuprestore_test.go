package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/api"
	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// wizardBed is a restore bed with serendipd's own store, waiting for setup.
// The store serendipd holds open is another file than the one a restore
// moves into place: Windows can't rename an open file, and the move under
// an open store is checked live on Linux (T017).
type wizardBed struct {
	*restoreBed
	w    *wizardRestore
	logs *lockedBuffer
}

// lockedBuffer is a log's output, read while a restore still logs.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func newWizardBed(t *testing.T, state resource.SetupState) *wizardBed {
	t.Helper()
	e := newRestoreBed(t)
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "open.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	s, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: state})
	if err != nil {
		t.Fatal(err)
	}
	view := &setupView{}
	view.set(&s)
	schema, _ := sqlite.LatestSchema()
	r := e.restorer("")
	w := &wizardRestore{
		base: ctx, db: db, view: view, dbPath: e.dbPath, credentialsPath: e.credentials,
		wire: func(context.Context, io.Writer) (restoreDeps, error) {
			return restoreDeps{vault: e.vault, services: r.services}, nil
		},
		hereSchema: schema, now: time.Now, stoppedWait: time.Second, poll: time.Millisecond, restored: make(chan struct{}),
	}
	logs := &lockedBuffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &wizardBed{restoreBed: e, w: w, logs: logs}
}

func setupCtx() context.Context {
	return audit.WithInterface(audit.WithActor(context.Background(), "setup"), "console")
}

func (b *wizardBed) state(t *testing.T) resource.SetupState {
	t.Helper()
	s, err := sqlite.Setup(context.Background(), b.w.db)
	if err != nil || s == nil {
		t.Fatalf("setup: %v, %v", s, err)
	}
	if v := b.w.view.get(); v == nil || v.State != s.State {
		t.Errorf("serendipd's copy is %v, the store's %s", v, s.State)
	}
	return s.State
}

func (b *wizardBed) wait(t *testing.T) api.SetupRestoreProgress {
	t.Helper()
	var p api.SetupRestoreProgress
	waitFor(t, func() bool {
		p, _ = b.w.Progress(context.Background())
		return p.Status != api.RestoreRunning
	})
	return p
}

func (b *wizardBed) noKitInLogs(t *testing.T) {
	t.Helper()
	for _, secret := range []string{b.kit.AccessKey, b.kit.SecretKey, b.kit.EncryptionKey} {
		if strings.Contains(b.logs.String(), secret) {
			t.Errorf("the log holds the kit's %q:\n%s", secret, b.logs)
		}
	}
}

// Criterion 12: the wizard's restore, whole: look, start, the six steps,
// the store in place and serendipd told to start again.
func TestWizardRestore_Whole(t *testing.T) {
	b := newWizardBed(t, resource.SetupNotSetUp)
	b.kit.AccessKey, b.kit.SecretKey, b.kit.EncryptionKey = "wizard-access-key", "wizard-secret-key", "wizard-encryption-key"
	emptyStore(t, b.dbPath)
	before := b.files(t)

	look, err := b.w.Look(setupCtx(), b.kit, "")
	if err != nil || !look.CanRestore || look.Chosen == nil || look.Chosen.ID != b.backup.ID || len(look.Backups) != 1 ||
		look.Chosen.Counts["Project"] != 1 || len(look.Chosen.Parts) != 2 || look.Unfinished != nil {
		t.Fatalf("look = %+v, %v", look, err)
	}
	if after := b.files(t); len(after) != len(before) {
		t.Fatalf("the look wrote files: %v", after)
	}
	if b.state(t) != resource.SetupNotSetUp {
		t.Fatal("the look changed the state")
	}

	p, err := b.w.Start(setupCtx(), b.kit, "")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if p.Backup != b.backup.ID || len(p.Steps) != len(restoreSteps) {
		t.Fatalf("started: %+v", p)
	}
	p = b.wait(t)
	if p.Status != api.RestoreDone || p.Error != "" {
		t.Fatalf("progress = %+v", p)
	}
	for _, s := range p.Steps {
		if s.Status != stepDone || s.At == nil {
			t.Errorf("step %s: %s", s.Name, s.Status)
		}
	}
	if len(p.Look) == 0 || !strings.Contains(strings.Join(p.Look, "\n"), "It can.") {
		t.Errorf("look lines = %q", p.Look)
	}
	if fetch := p.Steps[0]; len(fetch.Lines) == 0 || !strings.Contains(fetch.Lines[0], "matching the manifest") {
		t.Errorf("fetch lines = %q", fetch.Lines)
	}
	select {
	case <-b.w.restored:
	case <-time.After(5 * time.Second):
		t.Fatal("serendipd wasn't told to start again")
	}
	// The store moved in has no WAL file: the serendipd still running on the
	// one moved aside removes <store>-wal by name when it closes (RP-292).
	if fileExists(b.dbPath + "-wal") {
		t.Error("the restored store was moved in with a WAL file")
	}
	if install, paused := b.storeInPlace(t); !paused || install == b.kit.Install {
		t.Errorf("store in place: %q, %v", install, paused)
	}
	if b.state(t) != resource.SetupRestoring {
		t.Error("the old store's state isn't restoring")
	}
	// Audited as the setup code's holder, in the restored store.
	db, err := sqlite.Open(context.Background(), b.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	err = db.QueryRowContext(context.Background(), "SELECT COUNT(*) FROM audit_log WHERE actor = 'setup'").Scan(&n)
	db.Close()
	if err != nil || n == 0 {
		t.Errorf("the restored store's audit rows by the setup code's holder: %d, %v", n, err)
	}
	b.noKitInLogs(t)
	if strings.Contains(strings.Join(p.Look, ""), b.kit.SecretKey) {
		t.Error("the progress holds the kit's key")
	}
}

// Criterion 13 through the API: the same refusals, nothing written, the
// state unchanged.
func TestWizardRestore_Refusals(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*wizardBed)
		reason string
	}{
		{"no backup", func(b *wizardBed) { b.vault.found = nil }, "no whole platform backup"},
		{"a Project here", func(b *wizardBed) {
			if err := os.WriteFile(b.dbPath, b.vault.host["store.db"], 0o600); err != nil {
				t.Fatal(err)
			}
		}, "holds 1 Project(s)"},
		{"newer schema", func(b *wizardBed) { b.setVersions(func(v *resource.PlatformVersions) { v.StoreSchema++ }) }, "schema"},
		{"taken over", func(b *wizardBed) { b.vault.mark = strings.Repeat("e", 32) }, "has the vault's mark now"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := newWizardBed(t, resource.SetupNotSetUp)
			c.setup(b)
			before := b.files(t)
			look, err := b.w.Look(setupCtx(), b.kit, "")
			if err != nil || look.CanRestore || !strings.Contains(strings.Join(look.Refusals, "\n"), c.reason) {
				t.Errorf("look = %+v, %v", look, err)
			}
			_, err = b.w.Start(setupCtx(), b.kit, "")
			if !errors.Is(err, api.ErrRestoreRefused) || !strings.Contains(err.Error(), c.reason) {
				t.Fatalf("start: %v, want refused with %q", err, c.reason)
			}
			if after := b.files(t); len(after) != len(before) {
				t.Errorf("files changed: %v", after)
			}
			if b.state(t) != resource.SetupNotSetUp {
				t.Error("a refused restore changed the state")
			}
			if p, _ := b.w.Progress(context.Background()); p.Status != api.RestoreNone {
				t.Errorf("progress after a refusal: %+v", p)
			}
		})
	}
}

// Criterion 14: a restore cut short leaves the state restoring; serendipd
// starts on it, shows the steps done, and the kit given again finishes it.
func TestWizardRestore_CutShort(t *testing.T) {
	b := newWizardBed(t, resource.SetupNotSetUp)
	killed := errors.New("killed")
	b.w.afterStep = func(s string) error {
		if s == stepIdentity {
			return killed
		}
		return nil
	}
	if _, err := b.w.Start(setupCtx(), b.kit, ""); err != nil {
		t.Fatal(err)
	}
	p := b.wait(t)
	if p.Status != api.RestoreFailed || !strings.Contains(p.Error, "killed") || p.Steps[0].Status != stepDone || p.Steps[2].Status != stepFailed {
		t.Fatalf("progress = %+v", p)
	}
	if b.state(t) != resource.SetupRestoring {
		t.Fatal("a restore cut short isn't restoring")
	}

	// serendipd starts again: it isn't stopped by the journal, and says
	// where the restore stopped.
	s, err := sqlite.Setup(context.Background(), b.w.db)
	if err != nil {
		t.Fatal(err)
	}
	s, err = restoreAtStart(context.Background(), b.w.db, s, b.dbPath, true)
	if err != nil || s.State != resource.SetupRestoring {
		t.Fatalf("at start: %v, %v", s, err)
	}
	again := &wizardRestore{base: b.w.base, db: b.w.db, view: b.w.view, dbPath: b.w.dbPath, credentialsPath: b.w.credentialsPath,
		wire: b.w.wire, hereSchema: b.w.hereSchema, now: time.Now, stoppedWait: time.Second, poll: time.Millisecond, restored: make(chan struct{})}
	p, err = again.Progress(context.Background())
	if err != nil || p.Status != api.RestoreCutShort || p.Steps[0].Status != stepDone || p.Steps[1].Status != stepDone || p.Steps[2].Status != "pending" {
		t.Fatalf("progress after a start = %+v, %v", p, err)
	}
	look, err := again.Look(setupCtx(), b.kit, "")
	if err != nil || look.Unfinished == nil || look.Unfinished.Backup != b.backup.ID {
		t.Errorf("look = %+v, %v", look, err)
	}
	if _, err := again.Start(setupCtx(), b.kit, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { p, _ = again.Progress(context.Background()); return p.Status != api.RestoreRunning })
	if p.Status != api.RestoreDone || p.Steps[0].Status != stepDoneBefore || p.Steps[2].Status != stepDone {
		t.Fatalf("second run = %+v", p)
	}
	b.noKitInLogs(t)
}

// One restore at a time.
func TestWizardRestore_Busy(t *testing.T) {
	b := newWizardBed(t, resource.SetupNotSetUp)
	release := make(chan struct{})
	b.w.afterStep = func(string) error { <-release; return nil }
	if _, err := b.w.Start(setupCtx(), b.kit, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.w.Start(setupCtx(), b.kit, ""); !errors.Is(err, api.ErrRestoreBusy) {
		t.Errorf("a second start: %v", err)
	}
	close(release)
	b.wait(t)
}

func TestRestoreAtStart(t *testing.T) {
	ctx := context.Background()
	journal := func(t *testing.T, dbPath string, finished bool) {
		j := &restoreJournal{Backup: "b1", Install: strings.Repeat("a", 32), StartedAt: time.Now(), Done: map[string]time.Time{stepFetch: time.Now()}}
		if finished {
			at := time.Now()
			j.FinishedAt = &at
		}
		if err := (&restorer{dbPath: dbPath}).saveJournal(j); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name       string
		state      resource.SetupState
		journal    string // "", "unfinished", "finished"
		restorable bool
		want       resource.SetupState
		wantErr    bool
	}{
		{"nothing", resource.SetupNotSetUp, "", true, resource.SetupNotSetUp, false},
		{"cut short", resource.SetupNotSetUp, "unfinished", true, resource.SetupRestoring, false},
		{"cut short again", resource.SetupRestoring, "unfinished", true, resource.SetupRestoring, false},
		{"restoring, no journal", resource.SetupRestoring, "", true, resource.SetupNotSetUp, false},
		{"finished before", resource.SetupDone, "finished", true, resource.SetupDone, false},
		{"cut short on a set-up install", resource.SetupDone, "unfinished", true, "", true},
		{"cut short, no cluster", resource.SetupNotSetUp, "unfinished", false, "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dbPath := filepath.Join(t.TempDir(), "serendip.db")
			db, err := sqlite.Open(ctx, dbPath)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if err := sqlite.Migrate(ctx, db); err != nil {
				t.Fatal(err)
			}
			first := resource.Setup{State: resource.SetupNotSetUp}
			if c.state == resource.SetupDone {
				first = resource.Setup{State: resource.SetupDone, Adopted: "an install from before"}
			}
			s, err := sqlite.SaveSetup(ctx, db, first)
			if err != nil {
				t.Fatal(err)
			}
			if c.state == resource.SetupRestoring {
				next := s
				next.State = resource.SetupRestoring
				if s, err = sqlite.SaveSetup(ctx, db, next); err != nil {
					t.Fatal(err)
				}
			}
			if c.journal != "" {
				journal(t, dbPath, c.journal == "finished")
			}
			got, err := restoreAtStart(ctx, db, &s, dbPath, c.restorable)
			if c.wantErr {
				if err == nil || !strings.Contains(err.Error(), "serendipd restore") {
					t.Errorf("err = %v, want the command's message", err)
				}
				return
			}
			if err != nil || got.State != c.want {
				t.Fatalf("got %v, %v; want %s", got, err, c.want)
			}
			if stored, _ := sqlite.Setup(ctx, db); stored.State != c.want {
				t.Errorf("stored %s, want %s", stored.State, c.want)
			}
		})
	}
}

// A restore stopped between moving the old store aside and the restored one
// in leaves no store: serendipd refuses to start rather than make an empty
// one there; with a store in place, or no restore, it starts.
func TestCheckNoStoreMidMove(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "serendipd.db")
	if err := checkNoStoreMidMove(dbPath); err != nil {
		t.Fatalf("no journal, no store: %v", err)
	}
	r := &restorer{dbPath: dbPath}
	j := &restoreJournal{Backup: "b1", Install: "i1", StartedAt: time.Now().UTC()}
	if err := r.saveJournal(j); err != nil {
		t.Fatal(err)
	}
	err := checkNoStoreMidMove(dbPath)
	if err == nil || !strings.Contains(err.Error(), "serendipd restore") || !strings.Contains(err.Error(), "b1") {
		t.Fatalf("an unfinished restore with no store: %v", err)
	}
	if _, statErr := os.Stat(dbPath); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("a store was made: %v", statErr)
	}
	if err := os.WriteFile(dbPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkNoStoreMidMove(dbPath); err != nil {
		t.Fatalf("a store in place: %v", err)
	}
	if err := os.Remove(dbPath); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	j.FinishedAt = &at
	if err := r.saveJournal(j); err != nil {
		t.Fatal(err)
	}
	if err := checkNoStoreMidMove(dbPath); err != nil {
		t.Fatalf("a finished restore: %v", err)
	}
}
