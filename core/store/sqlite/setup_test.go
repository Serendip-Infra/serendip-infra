package sqlite_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func TestSetup_Lifecycle(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	if s, err := sqlite.Setup(ctx, db); s != nil || err != nil {
		t.Fatalf("a new store's setup = %+v, %v, want none", s, err)
	}
	now := time.Now().UTC()
	choices := &resource.SetupChoices{AdminUsername: "owner1", Providers: map[string]string{"identity": "x"}, Packages: []string{"observability"}}
	s, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: resource.SetupNotSetUp, CodeHash: "abc"})
	if err != nil || s.Version != 1 {
		t.Fatalf("first save = %+v, %v", s, err)
	}
	steps := []func(*resource.Setup){
		func(s *resource.Setup) {
			s.State, s.Choices, s.ConfirmedAt, s.ConfirmedBy = resource.SetupInstalling, choices, &now, "setup"
		},
		func(s *resource.Setup) { s.State, s.InstalledAt, s.CodeHash = resource.SetupInstalled, &now, "" },
		func(s *resource.Setup) { s.State, s.FinishedAt, s.FinishedBy = resource.SetupDone, &now, "admin" },
	}
	for i, step := range steps {
		step(&s)
		if s, err = sqlite.SaveSetup(ctx, db, s); err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
	}
	got, err := sqlite.Setup(ctx, db)
	if err != nil || got.State != resource.SetupDone || got.Version != 4 || got.Choices.AdminUsername != "owner1" || got.CodeHash != "" {
		t.Fatalf("after setup = %+v, %v", got, err)
	}
	// Done is final.
	again := *got
	again.State, again.CodeHash = resource.SetupNotSetUp, "new"
	if _, err := sqlite.SaveSetup(ctx, db, again); !errors.Is(err, sqlite.ErrSetupMove) {
		t.Errorf("done back to notSetUp = %v, want ErrSetupMove", err)
	}
}

func TestSaveSetup_Refuses(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	tests := []struct {
		name  string
		first *resource.Setup
		save  resource.Setup
		want  error
	}{
		{"a new store starting at installing", nil,
			resource.Setup{State: resource.SetupInstalling, Choices: &resource.SetupChoices{}, ConfirmedAt: &now, ConfirmedBy: "setup"}, sqlite.ErrSetupMove},
		{"a version for a store with none", nil, resource.Setup{State: resource.SetupNotSetUp, Version: 3}, store.ErrConflict},
		{"a stale version", &resource.Setup{State: resource.SetupNotSetUp}, resource.Setup{State: resource.SetupRestoring, Version: 0}, store.ErrConflict},
		{"notSetUp straight to done", &resource.Setup{State: resource.SetupNotSetUp},
			resource.Setup{State: resource.SetupDone, Choices: &resource.SetupChoices{}, FinishedAt: &now, FinishedBy: "x", Version: 1}, sqlite.ErrSetupMove},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, db := newTestStoreAndDB(t)
			if tt.first != nil {
				if _, err := sqlite.SaveSetup(ctx, db, *tt.first); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := sqlite.SaveSetup(ctx, db, tt.save); !errors.Is(err, tt.want) {
				t.Errorf("SaveSetup = %v, want %v", err, tt.want)
			}
		})
	}
	// Invalid documents are refused before the store is read.
	_, db := newTestStoreAndDB(t)
	if _, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: "later"}); err == nil {
		t.Error("an unknown state was saved")
	}
}

func TestSaveSetup_AdoptsAnOldStore(t *testing.T) {
	ctx := context.Background()
	_, db := newTestStoreAndDB(t)
	s, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: resource.SetupDone, Adopted: "the store holds Projects"})
	if err != nil || s.Version != 1 {
		t.Fatalf("adopt = %+v, %v", s, err)
	}
	// Adopting is for done only.
	_, db = newTestStoreAndDB(t)
	now := time.Now().UTC()
	if _, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: resource.SetupInstalling, Adopted: "old",
		Choices: &resource.SetupChoices{}, ConfirmedAt: &now, ConfirmedBy: "x"}); err == nil {
		t.Error("an adopted install was saved as installing")
	}
}

func TestSaveSetup_Audited(t *testing.T) {
	ctx := audit.WithInterface(audit.WithActor(context.Background(), "setup"), "console")
	_, db := newTestStoreAndDB(t)
	if _, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: resource.SetupNotSetUp, CodeHash: "deadbeef"}); err != nil {
		t.Fatal(err)
	}
	rows, err := sqlite.AuditRowsFor(ctx, db, string(resource.KindSetup), "setup", time.Time{}, time.Now().Add(time.Minute), 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("audit rows = %d, %v", len(rows), err)
	}
	r := rows[0]
	if r.Actor != "setup" || r.Interface != "console" || strings.Contains(string(r.After), "deadbeef") || !strings.Contains(string(r.After), "(set)") {
		t.Errorf("audit row = %s %s %s", r.Actor, r.Interface, r.After)
	}
}

// Spec 033 T010: a confirm is one transaction with what it writes beside
// it, and audits the first administrator without the password.
func TestConfirmSetup(t *testing.T) {
	ctx := audit.WithActor(context.Background(), "setup")
	_, db := newTestStoreAndDB(t)
	s, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: resource.SetupNotSetUp, CodeHash: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	next := s
	next.State, next.ConfirmedAt, next.ConfirmedBy = resource.SetupInstalling, &now, "setup"
	next.Choices = &resource.SetupChoices{AdminUsername: "ops"}
	countAudit := func() (n int) {
		if err := db.QueryRow(`SELECT count(*) FROM audit_log WHERE kind = 'Setup'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := countAudit()

	// What's beside it fails: nothing is kept.
	boom := errors.New("boom")
	if _, err := sqlite.ConfirmSetup(ctx, db, next, "chosen", func(store.Tx) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("failing confirm = %v", err)
	}
	if got, _ := sqlite.Setup(ctx, db); got.State != resource.SetupNotSetUp || countAudit() != before {
		t.Fatalf("after a failed confirm: %s, %d audit rows (was %d)", got.State, countAudit(), before)
	}
	// Not a confirm.
	bad := next
	bad.State = resource.SetupDone
	if _, err := sqlite.ConfirmSetup(ctx, db, bad, "chosen", nil); err == nil {
		t.Error("a confirm to done went through")
	}

	called := false
	saved, err := sqlite.ConfirmSetup(ctx, db, next, "generated", func(store.Tx) error { called = true; return nil })
	if err != nil || !called || saved.Version != 2 || saved.State != resource.SetupInstalling {
		t.Fatalf("confirm = %+v, %v (also called %v)", saved, err, called)
	}
	var after string
	if err := db.QueryRow(`SELECT after FROM audit_log WHERE resource_id = 'first-administrator' AND actor = 'setup'`).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(after, `"username":"ops"`) || !strings.Contains(after, `"passwordSource":"generated"`) {
		t.Errorf("first administrator audited as %s", after)
	}
	// A second confirm: the state has moved.
	if _, err := sqlite.ConfirmSetup(ctx, db, next, "chosen", nil); !errors.Is(err, store.ErrConflict) {
		t.Errorf("second confirm = %v, want ErrConflict", err)
	}
}
