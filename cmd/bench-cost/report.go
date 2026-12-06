package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
)

// storeSize is the store's size on disk and what's in it.
type storeSize struct {
	FileBytes     int64 `json:"fileBytes"`
	LiveBytes     int64 `json:"liveBytes"`
	VacuumedBytes int64 `json:"vacuumedBytes"`
	// Tables are row counts of the cost and delivery tables.
	Tables map[string]int64 `json:"tables"`
	// Bytes are those tables' bytes with their indexes, when the driver
	// has dbstat.
	Bytes map[string]int64 `json:"bytes,omitempty"`
}

// measure checkpoints the WAL into the file, then reads the file's size,
// its live pages, a vacuumed copy's size, and the cost and delivery
// tables' rows.
func measure(ctx context.Context, db *sql.DB, path string) (storeSize, error) {
	out := storeSize{Tables: map[string]int64{}}
	if _, err := db.ExecContext(ctx, "PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return out, fmt.Errorf("checkpoint: %w", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		return out, err
	}
	out.FileBytes = fi.Size()
	var pages, free, size int64
	for _, q := range []struct {
		sql string
		v   *int64
	}{{"PRAGMA page_count", &pages}, {"PRAGMA freelist_count", &free}, {"PRAGMA page_size", &size}} {
		if err := db.QueryRowContext(ctx, q.sql).Scan(q.v); err != nil {
			return out, fmt.Errorf("%s: %w", q.sql, err)
		}
	}
	out.LiveBytes = (pages - free) * size

	vac := path + ".vacuumed"
	_ = os.Remove(vac)
	if _, err := db.ExecContext(ctx, "VACUUM INTO ?", vac); err != nil {
		return out, fmt.Errorf("vacuum into a copy: %w", err)
	}
	if fi, err := os.Stat(vac); err == nil {
		out.VacuumedBytes = fi.Size()
	}
	_ = os.Remove(vac)

	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND (name LIKE 'cost%' OR name = 'delivery') ORDER BY name`)
	if err != nil {
		return out, err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return out, err
		}
		names = append(names, n)
	}
	rows.Close()
	for _, n := range names {
		var c int64
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM "`+strings.ReplaceAll(n, `"`, `""`)+`"`).Scan(&c); err != nil {
			return out, err
		}
		out.Tables[n] = c
	}
	out.Bytes = tableBytes(ctx, db, names)
	return out, nil
}

// tableBytes sums each table's pages and its indexes' from dbstat; nil
// when the driver wasn't built with it.
func tableBytes(ctx context.Context, db *sql.DB, tables []string) map[string]int64 {
	rows, err := db.QueryContext(ctx, `SELECT m.tbl_name, SUM(s.pgsize) FROM dbstat s JOIN sqlite_master m ON m.name = s.name GROUP BY m.tbl_name`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	all := map[string]int64{}
	for rows.Next() {
		var n string
		var b int64
		if rows.Scan(&n, &b) == nil {
			all[n] = b
		}
	}
	out := map[string]int64{}
	for _, t := range tables {
		out[t] = all[t]
	}
	return out
}
