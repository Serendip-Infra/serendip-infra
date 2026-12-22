package reconcile_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/graph"
	"github.com/serendip-infra/serendip-infra/core/reconcile"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// fakeMarker is the vault's owner mark.
type fakeMarker struct {
	mark   string
	err    error
	reads  int
	writes int
}

func (f *fakeMarker) ReadVaultMark(context.Context, reconcile.BackupAccess) (string, error) {
	f.reads++
	return f.mark, f.err
}

func (f *fakeMarker) WriteVaultMark(_ context.Context, _ reconcile.BackupAccess, install string) error {
	f.writes++
	f.mark = install
	return nil
}

// guarded is a backup world whose install held the vault's mark, and the
// guard over it.
func guarded(t *testing.T, held bool) (*backupWorld, *fakeMarker, *reconcile.VaultGuard, string) {
	t.Helper()
	w := newBackupWorld(t)
	m, g, install := guard(t, w, held)
	w.pr.UseGuard(g)
	return w, m, g, install
}

// guard is a guard over w's store, and the vault's mark, which this install
// holds if held.
func guard(t *testing.T, w *backupWorld, held bool) (*fakeMarker, *reconcile.VaultGuard, string) {
	t.Helper()
	ctx := context.Background()
	install := must[string](t)(sqlite.InstanceID(ctx, w.db))
	m := &fakeMarker{mark: install}
	if held {
		if err := sqlite.SaveVaultMark(ctx, w.db, w.vault.Metadata.ID, resource.VaultMark{Location: w.vault.Spec.Location(), HeldSince: w.now}); err != nil {
			t.Fatal(err)
		}
	}
	g := &reconcile.VaultGuard{Marks: sqlite.VaultMarks{DB: w.db}, Marker: m, Now: func() time.Time { return w.now }}
	return m, g, install
}

func (w *backupWorld) access() reconcile.BackupAccess {
	s := w.vault.Spec
	return reconcile.BackupAccess{VaultID: w.vault.Metadata.ID, Endpoint: s.Endpoint, Bucket: s.Bucket, Prefix: s.Prefix}
}

func TestVaultGuard(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		held   bool
		mark   string // "self" is this install
		err    error
		reason string
		reads  int
		// wantErr: not a vault's answer, so tried again; cancel: the
		// context is done before the read.
		wantErr, cancel bool
	}{
		{name: "never held: writes as before, unread", mark: "another", reads: 0},
		{name: "held, still its own", held: true, mark: "self", reads: 1},
		{name: "held, mark removed", held: true, mark: "", reads: 1},
		{name: "held, another has it", held: true, mark: "another", reason: reconcile.ReasonTakenOver, reads: 1},
		{name: "held, mark unreadable", held: true, mark: "self", err: &reconcile.VaultError{Reason: reconcile.ReasonUnreachable, Message: "no answer"},
			reason: reconcile.ReasonUnreachable, reads: 1},
		{name: "held, the read fails", held: true, mark: "self", err: errors.New("connection reset"), wantErr: true, reads: 1},
		{name: "held, serendipd stopping", held: true, mark: "another", cancel: true, wantErr: true, reads: 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, m, g, install := guarded(t, tc.held)
			told := 0
			g.Taken = func(string) { told++ }
			if m.mark = tc.mark; tc.mark == "self" {
				m.mark = install
			}
			m.err = tc.err
			cctx, cancel := context.WithCancel(ctx)
			if tc.cancel {
				cancel()
			}
			defer cancel()
			reason, _, err := g.Check(cctx, w.access())
			if (err != nil) != tc.wantErr || reason != tc.reason || m.reads != tc.reads || m.writes != 0 {
				t.Errorf("reason %q, err %v, %d reads, %d writes", reason, err, m.reads, m.writes)
			}
			known := must[*resource.VaultMark](t)(sqlite.VaultMark(ctx, w.db, w.vault.Metadata.ID, w.vault.Spec.Location()))
			taken := tc.reason == reconcile.ReasonTakenOver
			if (known != nil && known.TakenBy != "") != taken || taken && (known.TakenBy != "another" || known.TakenAt == nil || !known.TakenAt.Equal(w.now)) {
				t.Errorf("remembered %+v", known)
			}
			if want := map[bool]int{true: 1}[taken]; told != want {
				t.Errorf("told %d times, want %d", told, want)
			}
		})
	}
	t.Run("nil guard", func(t *testing.T) {
		var g *reconcile.VaultGuard
		if reason, _, err := g.Check(ctx, reconcile.BackupAccess{}); reason != "" || err != nil {
			t.Errorf("%q %v", reason, err)
		}
	})
}

// Once taken over, it never asks the vault again: nothing there is written,
// and it doesn't matter what the mark says later.
func TestVaultGuard_TakenOverStays(t *testing.T) {
	ctx := context.Background()
	w, m, g, install := guarded(t, true)
	m.mark = "another"
	if reason, _, _ := g.Check(ctx, w.access()); reason != reconcile.ReasonTakenOver {
		t.Fatal(reason)
	}
	m.mark = install
	if reason, _, _ := g.Check(ctx, w.access()); reason != reconcile.ReasonTakenOver || m.reads != 1 {
		t.Errorf("%q after %d reads", reason, m.reads)
	}
}

// Spec 038 criterion 11, apps' backups: the backup fails and says why, and
// the vault isn't even checked (the check writes a test object).
func TestBackup_TakenOver(t *testing.T) {
	w, m, _, _ := guarded(t, true)
	m.mark = "another"
	p := w.settle(t, w.ask(t, resource.BackupStop), time.Second)
	c := p.Status.Conditions
	if p.Status.Phase != resource.RecoveryPointFailed || len(c) == 0 || c[len(c)-1].Reason != reconcile.ReasonTakenOver {
		t.Errorf("backup = %+v", p.Status)
	}
	if w.runner.started != 0 || len(w.runner.asked) != 0 || p.Status.StoppedAt != nil {
		t.Errorf("%d runs, %d checks, stopped at %v", w.runner.started, len(w.runner.asked), p.Status.StoppedAt)
	}
	w.running(t)
}

// An install that never held the mark backs up as before (RP-256).
func TestBackup_NeverHeldTheMark(t *testing.T) {
	w, m, _, _ := guarded(t, false)
	m.mark = "another"
	if p := w.settle(t, w.ask(t, resource.BackupLive), time.Second); p.Status.Phase != resource.RecoveryPointSucceeded || m.reads != 0 {
		t.Errorf("backup = %+v, %d reads", p.Status, m.reads)
	}
}

// A deleted backup stays in a vault that's been taken over: it's the other
// install's history now.
func TestBackupForget_TakenOver(t *testing.T) {
	w, m, g, _ := guarded(t, true)
	old := w.settle(t, w.ask(t, resource.BackupLive), time.Second)
	m.mark = "another"
	clean := reconcile.BackupForget(reconcile.VaultAccess{Vaults: w.vaults, Secrets: w.secrets, Guard: g,
		Read: func(context.Context, string) (string, error) { return "value", nil }}, w.points, w.runner)
	spec, _ := json.Marshal(old.Spec)
	err := clean(context.Background(), resource.ApprovalRef{Kind: resource.KindRecoveryPoint, ID: old.Metadata.ID, LastSpec: spec})
	if err != nil || len(w.runner.forgot) != 0 {
		t.Errorf("%v; deleted %v", err, w.runner.forgot)
	}
}

// The vault's own check writes a test object, so it doesn't run either; and
// a takeover a backup found shows on the vault at once, not at its next
// check.
func TestBackupVault_TakenOver(t *testing.T) {
	ctx := context.Background()
	w, m, g, _ := guarded(t, true)
	var told []string
	g.Taken = func(id string) { told = append(told, id) }
	checks := &fakeBackups{}
	r := reconcile.NewBackupVaultReconciler(w.vaults, w.secrets, func(context.Context, string) (string, error) { return "value", nil },
		checks, func() time.Time { return w.now }).UseGuard(g)
	vault := graph.ResourceRef{Kind: resource.KindBackupVault, ID: w.vault.Metadata.ID}
	if err := r.Reconcile(ctx, vault); err != nil {
		t.Fatal(err)
	}
	wantReady(t, must[resource.BackupVault](t)(w.vaults.Get(ctx, vault.ID)), resource.ConditionTrue, reconcile.ReasonVaultVerified)
	m.mark = "another"
	if p := w.settle(t, w.ask(t, resource.BackupLive), time.Second); p.Status.Phase != resource.RecoveryPointFailed || len(told) != 1 || told[0] != vault.ID {
		t.Fatalf("backup %s, told %v", p.Status.Phase, told)
	}
	w.now = w.now.Add(time.Minute) // long before the next check is due
	reads := m.reads
	if err := r.Reconcile(ctx, vault); err != nil {
		t.Fatal(err)
	}
	wantReady(t, must[resource.BackupVault](t)(w.vaults.Get(ctx, vault.ID)), resource.ConditionFalse, reconcile.ReasonTakenOver)
	if len(checks.asked) != 1 || m.reads != reads {
		t.Errorf("%d checks, %d more reads of the mark: the vault was asked", len(checks.asked), m.reads-reads)
	}
}

// A platform backup deleted after the takeover stays in the vault: the
// install restored from it may need it.
func TestPlatformBackupForget_TakenOver(t *testing.T) {
	ctx := context.Background()
	w := newPlatformWorld(t)
	p := w.settled(w.ask())
	w.clean(p)
	files := func() (n int) {
		for k := range w.run.vault {
			if strings.HasPrefix(k, p.Metadata.ID+"/") {
				n++
			}
		}
		return n
	}
	had := files()
	w.run.mark = "the-restored-one"
	g := &reconcile.VaultGuard{Marks: sqlite.VaultMarks{DB: w.db}, Marker: w.run, Now: func() time.Time { return w.now }}
	forget := reconcile.PlatformBackupForget(reconcile.VaultAccess{Vaults: w.vaults, Secrets: w.secrets, Guard: g,
		Read: func(context.Context, string) (string, error) { return "value", nil }}, w.points, w.run)
	spec := p.Spec
	spec.Install = p.Status.Install
	last, _ := json.Marshal(spec)
	if err := forget(ctx, resource.ApprovalRef{Kind: resource.KindPlatformRecoveryPoint, ID: p.Metadata.ID, LastSpec: last}); err != nil || had == 0 || files() != had {
		t.Errorf("%v; %d files, %d left", err, had, files())
	}
}
