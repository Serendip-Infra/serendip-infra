package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func snapshotSource(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "serendip.db")
	db, err := Open(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := Migrate(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return db, path
}

// Every write puts the same number in two tables at once. A copy that
// caught half of one would have a number in only one of them.
func TestSnapshot_DuringWrites(t *testing.T) {
	ctx := context.Background()
	db, path := snapshotSource(t)
	if _, err := db.Exec(`CREATE TABLE a (n INTEGER, pad TEXT); CREATE TABLE b (n INTEGER, pad TEXT)`); err != nil {
		t.Fatal(err)
	}
	var written atomic.Int64
	stop, done := make(chan struct{}), make(chan error, 1)
	go func() {
		pad := strings.Repeat("x", 2000)
		for n := int64(1); ; n++ {
			select {
			case <-stop:
				done <- nil
				return
			default:
			}
			tx, err := db.Begin()
			for _, table := range []string{"a", "b"} {
				if err == nil {
					_, err = tx.Exec(`INSERT INTO `+table+` VALUES (?, ?)`, n, pad)
				}
			}
			if err == nil {
				err = tx.Commit()
			}
			if err != nil {
				done <- err
				return
			}
			written.Store(n)
		}
	}()
	want, err := latestMigration()
	if err != nil {
		t.Fatal(err)
	}
	var last int64
	for i := range 10 {
		for written.Load() <= last { // something new to catch
			select {
			case err := <-done:
				t.Fatalf("the writer stopped: %v", err)
			default:
			}
		}
		before := written.Load()
		dest := filepath.Join(t.TempDir(), "copy.db")
		info, err := Snapshot(ctx, path, dest)
		if err != nil {
			t.Fatal(err)
		}
		if sum, size, err := checksum(dest); err != nil || info.SHA256 != sum || info.SizeBytes != size || info.Schema != want {
			t.Errorf("copy %d: %+v, want checksum %s, %d bytes, schema %d (%v)", i, info, sum, size, want, err)
		}
		if err := withOwnConn(ctx, dest, func(c *sql.DB) error {
			var a, b, torn int64
			if err := c.QueryRow(`SELECT (SELECT max(n) FROM a), (SELECT max(n) FROM b), (SELECT count(*) FROM (SELECT n FROM a EXCEPT SELECT n FROM b))`).Scan(&a, &b, &torn); err != nil {
				return err
			}
			if a != b || torn != 0 || a < before {
				return fmt.Errorf("up to %d and %d, %d torn; %d were written before it", a, b, torn, before)
			}
			last = a
			return nil
		}); err != nil {
			t.Errorf("copy %d: %v", i, err)
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Errorf("a write failed during the copies: %v", err)
	}
}

func latestMigration() (int, error) {
	names, err := migrationFilenames()
	if err != nil {
		return 0, err
	}
	return migrationVersion(names[len(names)-1])
}

func TestSnapshot_FailedLeavesNothing(t *testing.T) {
	_, path := snapshotSource(t)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	damaged := filepath.Join(t.TempDir(), "damaged.db")
	if err := os.WriteFile(damaged, []byte(strings.Repeat("not a database ", 500)), 0o600); err != nil {
		t.Fatal(err)
	}
	notAStore := filepath.Join(t.TempDir(), "other.db")
	if err := withOwnConn(context.Background(), notAStore, func(db *sql.DB) error { _, err := db.Exec(`CREATE TABLE t (n)`); return err }); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "gone.db")
	for name, tc := range map[string]struct {
		ctx    context.Context
		source string
	}{
		"cut short":      {cancelled, path},
		"no store there": {context.Background(), gone},
		"damaged store":  {context.Background(), damaged},
		"not a store":    {context.Background(), notAStore},
	} {
		dir := t.TempDir()
		if info, err := Snapshot(tc.ctx, tc.source, filepath.Join(dir, "copy.db")); err == nil || info != (SnapshotInfo{}) {
			t.Errorf("%s: %+v, %v, want an error", name, info, err)
		}
		if left, err := os.ReadDir(dir); err != nil || len(left) != 0 {
			t.Errorf("%s left %v (%v)", name, left, err)
		}
	}
	if _, err := os.Stat(gone); !errors.Is(err, fs.ErrNotExist) {
		t.Error("looking for a store that's gone made an empty one")
	}
}

func TestSnapshot_NeverOverwrites(t *testing.T) {
	_, path := snapshotSource(t)
	dest := filepath.Join(t.TempDir(), "copy.db")
	if err := os.WriteFile(dest, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Snapshot(context.Background(), path, dest); !errors.Is(err, fs.ErrExist) {
		t.Errorf("a copy onto a file = %v, want ErrExist", err)
	}
	if b, err := os.ReadFile(dest); err != nil || string(b) != "mine" {
		t.Errorf("the file is now %q, %v", b, err)
	}
}

func TestSnapshot_RefusesURLs(t *testing.T) {
	_, path := snapshotSource(t)
	for _, p := range [][2]string{{path, filepath.Join(t.TempDir(), "b?x")}, {path, "file:copy.db"}, {path + "?mode=ro", filepath.Join(t.TempDir(), "c")}} {
		if _, err := Snapshot(context.Background(), p[0], p[1]); err == nil || !strings.Contains(err.Error(), "can't be used as a path") {
			t.Errorf("copy %q to %q = %v", p[0], p[1], err)
		}
	}
}

// SQLite answers a full disk and a full database with the same code.
func TestDiskFull(t *testing.T) {
	db, _ := snapshotSource(t)
	if _, err := db.Exec(`PRAGMA max_page_count = 1`); err != nil {
		t.Fatal(err)
	}
	_, full := db.Exec(`CREATE TABLE big AS SELECT randomblob(10000000) AS b`)
	if err := diskFull(full); !errors.Is(err, ErrDiskFull) {
		t.Errorf("%v isn't ErrDiskFull", err)
	}
	if err := diskFull(fs.ErrPermission); errors.Is(err, ErrDiskFull) {
		t.Error("another error became ErrDiskFull")
	}
}
