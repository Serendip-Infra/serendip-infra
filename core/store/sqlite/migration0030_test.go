package sqlite_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/serendip-infra/serendip-infra/core/store/sqlite"
)

// The names given before stay, and the plain one is told from a port's own.
func TestMigration0030_KeepsTheNamesGiven(t *testing.T) {
	db := openMigrated(t)
	ctx := context.Background()
	script, err := os.ReadFile("migrations/0030_app_address_former.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DROP TABLE app_address;
		CREATE TABLE app_address (label TEXT NOT NULL PRIMARY KEY, deployment_id TEXT NOT NULL, port TEXT NOT NULL, UNIQUE (deployment_id, port)) WITHOUT ROWID;
		INSERT INTO app_address VALUES
			('development-shop-1a2b3c4d', 'd1', 'http'), ('development-shop-ui', 'd1', 'ui'),
			('dev-http-shop', 'd2', 'http')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, string(script)); err != nil {
		t.Fatal(err)
	}
	book := sqlite.NewAppAddresses(db)
	for id, want := range map[string][]string{"d1": {"http=development-shop-1a2b3c4d", "ui=development-shop-ui+port"}, "d2": {"http=dev-http-shop"}} {
		has, err := book.Of(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for port, at := range has {
			s := port + "=" + at.Label
			if at.WithPort {
				s += "+port"
			}
			got = append(got, s)
		}
		slices.Sort(got)
		if !slices.Equal(got, want) {
			t.Errorf("%s has %v, want %v", id, got, want)
		}
	}
}
