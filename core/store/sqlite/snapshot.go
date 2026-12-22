package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// ErrDiskFull is a copy that didn't fit on the disk.
var ErrDiskFull = errors.New("sqlite: no space left on the disk")

// SnapshotInfo describes a copy of the store.
type SnapshotInfo struct {
	// SHA256 is the copy's checksum, in hex.
	SHA256    string
	SizeBytes int64
	// Schema is the latest migration applied to it.
	Schema int
}

// Snapshot copies the store at path to dest, which must not exist, while
// the store is in use (spec 038). The copy is the store at one moment, in
// one file only its owner can read. It's made on a connection of its own,
// so the store's own one isn't held up. A copy that fails, or that doesn't
// pass SQLite's integrity check, is removed.
func Snapshot(ctx context.Context, path, dest string) (info SnapshotInfo, err error) {
	// The driver reads these as a URL, and would open another file.
	for _, p := range []string{path, dest} {
		if strings.Contains(p, "?") || strings.HasPrefix(p, "file:") {
			return info, fmt.Errorf("sqlite: copy the store: %q can't be used as a path", p)
		}
	}
	// Opening a store that isn't there would make an empty one.
	if _, err := os.Stat(path); err != nil {
		return info, fmt.Errorf("sqlite: copy the store: %w", err)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return info, fmt.Errorf("sqlite: copy the store: %w", err)
	}
	f.Close()
	defer func() {
		if err != nil {
			for _, suffix := range []string{"", "-journal", "-wal", "-shm"} {
				os.Remove(dest + suffix)
			}
			info, err = SnapshotInfo{}, fmt.Errorf("sqlite: copy the store: %w", diskFull(err))
		}
	}()
	if err := withOwnConn(ctx, path, func(db *sql.DB) error {
		_, err := db.ExecContext(ctx, `VACUUM INTO ?`, dest)
		return err
	}); err != nil {
		return info, err
	}
	if err := withOwnConn(ctx, dest, func(db *sql.DB) error {
		var result string
		if err := db.QueryRowContext(ctx, `PRAGMA integrity_check(1)`).Scan(&result); err != nil {
			return fmt.Errorf("check the copy: %w", err)
		}
		if result != "ok" {
			return fmt.Errorf("the copy is damaged: %s", result)
		}
		return db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&info.Schema)
	}); err != nil {
		return info, err
	}
	info.SHA256, info.SizeBytes, err = checksum(dest)
	return info, err
}

// withOwnConn runs fn on one new connection to the database at path.
func withOwnConn(ctx context.Context, path string, fn func(*sql.DB) error) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, "PRAGMA busy_timeout=5000"); err != nil {
		return err
	}
	return fn(db)
}

func checksum(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// diskFull wraps SQLite's own "database or disk is full" in ErrDiskFull.
func diskFull(err error) error {
	var e *sqlite.Error
	if errors.As(err, &e) && e.Code()&0xff == sqlite3.SQLITE_FULL {
		return fmt.Errorf("%w: %w", ErrDiskFull, err)
	}
	return err
}
