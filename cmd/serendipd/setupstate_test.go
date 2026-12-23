package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/serendip-infra/serendip-infra/core/resource"
	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

func setupTestDB(t *testing.T) (context.Context, *sqlite.Store[resource.ProjectSpec, resource.ProjectStatus], func() (*resource.Setup, error), func(clusterHasAdmin) (*resource.Setup, error)) {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	projects := sqlite.NewStore[resource.ProjectSpec, resource.ProjectStatus](db, resource.KindProject)
	read := func() (*resource.Setup, error) { return sqlite.Setup(ctx, db) }
	decide := func(h clusterHasAdmin) (*resource.Setup, error) { return decideSetup(ctx, db, h) }
	return ctx, projects, read, decide
}

func TestDecideSetup(t *testing.T) {
	yes := func(context.Context) (bool, error) { return true, nil }
	no := func(context.Context) (bool, error) { return false, nil }
	broken := func(context.Context) (bool, error) { return false, errors.New("connection refused") }
	tests := []struct {
		name        string
		project     bool
		cluster     clusterHasAdmin
		wantState   resource.SetupState // "" means undecided: no row
		wantAdopted bool
	}{
		{"a new store on a new cluster", false, no, resource.SetupNotSetUp, false},
		{"a store with a Project", true, no, resource.SetupDone, true},
		{"a store with a Project, the cluster unreachable", true, broken, resource.SetupDone, true},
		{"an empty store on a cluster with the administrator", false, yes, resource.SetupDone, true},
		{"an empty store, the cluster unreachable", false, broken, "", false},
		{"an empty store, no cluster", false, nil, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx, projects, read, decide := setupTestDB(t)
			if tt.project {
				if _, err := projects.Create(ctx, resource.Project{Metadata: resource.Metadata{Name: "p"}}); err != nil {
					t.Fatal(err)
				}
			}
			got, err := decide(tt.cluster)
			if err != nil {
				t.Fatal(err)
			}
			stored, _ := read()
			if tt.wantState == "" {
				if got != nil || stored != nil {
					t.Fatalf("undecided, but got %+v (stored %+v)", got, stored)
				}
				return
			}
			if got == nil || got.State != tt.wantState || (got.Adopted != "") != tt.wantAdopted || stored == nil || stored.State != tt.wantState {
				t.Fatalf("got %+v, stored %+v; want %s, adopted %v", got, stored, tt.wantState, tt.wantAdopted)
			}
			if held := setupHeldBack(got); held != (tt.wantState == resource.SetupNotSetUp) {
				t.Errorf("held back = %v", held)
			}
		})
	}
}

// A recorded state is kept: the cluster isn't asked again.
func TestDecideSetup_Recorded(t *testing.T) {
	_, _, _, decide := setupTestDB(t)
	if _, err := decide(func(context.Context) (bool, error) { return false, nil }); err != nil {
		t.Fatal(err)
	}
	asked := false
	got, err := decide(func(context.Context) (bool, error) { asked = true; return true, nil })
	if err != nil || got.State != resource.SetupNotSetUp || asked {
		t.Errorf("second start: %+v, %v, asked %v", got, err, asked)
	}
}

// Spec 033 T010: installing moves to installed once, the code stops
// working and its file goes; anything else is left as it is.
func TestMarkInstalled(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := sqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "s.db.setup-code")
	s, err := sqlite.SaveSetup(ctx, db, resource.Setup{State: resource.SetupNotSetUp, CodeHash: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	view := &setupView{}
	view.set(&s)
	// Not installing yet: nothing moves.
	markInstalled(ctx, db, view, path, time.Now)
	if got, _ := sqlite.Setup(ctx, db); got.State != resource.SetupNotSetUp {
		t.Fatalf("notSetUp moved to %s", got.State)
	}

	now := time.Now().UTC()
	s.State, s.Choices, s.ConfirmedAt, s.ConfirmedBy = resource.SetupInstalling, &resource.SetupChoices{AdminUsername: "ops"}, &now, "setup"
	if s, err = sqlite.SaveSetup(ctx, db, s); err != nil {
		t.Fatal(err)
	}
	// While installing, a restart keeps the code's file.
	if err := os.WriteFile(path, []byte("CODE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code, err := ensureSetupCode(ctx, db, &s, path); err != nil || code != "" {
		t.Fatalf("installing: %q %v", code, err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("installing removed the code's file: %v", err)
	}

	at := now.Add(time.Minute)
	markInstalled(ctx, db, view, path, func() time.Time { return at })
	got, _ := sqlite.Setup(ctx, db)
	if got.State != resource.SetupInstalled || got.CodeHash != "" || got.InstalledAt == nil || !got.InstalledAt.Equal(at) {
		t.Fatalf("after = %+v", got)
	}
	if v := view.get(); v.State != resource.SetupInstalled || v.CodeHash != "" {
		t.Errorf("serendipd's copy = %+v", v)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the code's file is still there: %v", err)
	}
	// Again changes nothing.
	markInstalled(ctx, db, view, path, time.Now)
	if again, _ := sqlite.Setup(ctx, db); again.Version != got.Version {
		t.Error("a second call wrote again")
	}
}
