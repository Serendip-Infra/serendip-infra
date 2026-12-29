package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

const (
	activityBatch = 500
	// activityRest lets waiting writes through between batches: the store
	// has one connection, and a batch holds it.
	activityRest = 200 * time.Millisecond
)

// FillActivity gives audit rows from before spec 035 what newer ones are
// written with (writeAudit): verb, result, actor type, owners and scopes. It
// goes through them newest first, 500 at a time, resting in between, and
// reports how many it filled.
//
// Each batch is one transaction, and a filled row has a verb, so stopping it
// anywhere loses nothing: the next call goes on with what's left. That
// includes rows an older Serendip wrote if it ran again since. With nothing
// left it's one look at an empty index.
func FillActivity(ctx context.Context, db *sql.DB) (int, error) {
	return fillActivity(ctx, db, activityBatch, activityRest)
}

func fillActivity(ctx context.Context, db *sql.DB, batch int, rest time.Duration) (int, error) {
	filled := 0
	for {
		n, err := fillActivityBatch(ctx, db, batch)
		filled += n
		if err != nil {
			return filled, fmt.Errorf("sqlite: fill the activity log: %w", err)
		}
		if n < batch {
			return filled, nil
		}
		select {
		case <-ctx.Done():
			return filled, ctx.Err()
		case <-time.After(rest):
		}
	}
}

func fillActivityBatch(ctx context.Context, db *sql.DB, batch int) (int, error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	rows, err := unfilledRows(ctx, tx, batch)
	if err != nil {
		return 0, err
	}
	resolver := newScopeResolver(tx)
	// Many rows are about few resources. Not kept for the next batch: they
	// may be moved in between.
	resolver.cache = map[resource.Scope]above{}
	for _, u := range rows {
		u.rec.Classify()
		at, err := resolver.placesOf(ctx, u.rec)
		if err != nil {
			return 0, err
		}
		path, err := at.pathJSON()
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE audit_log SET verb = ?, result = ?, actor_type = ?, status_only = ?, owner_path = ? WHERE id = ?`,
			string(u.rec.Verb), string(u.rec.Result), string(u.rec.ActorType), u.rec.StatusOnly, path, u.rec.ID); err != nil {
			return 0, err
		}
		if err := linkScopes(ctx, tx, u.rec, u.at, at.scopes); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return len(rows), nil
}

// unfilledRow is an audit row without a verb. at is its time exactly as
// stored, which its scopes repeat.
type unfilledRow struct {
	rec audit.Record
	at  string
}

func unfilledRows(ctx context.Context, tx *sql.Tx, limit int) ([]unfilledRow, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id, actor, kind, resource_id, before, after, at, policy_decision
		FROM audit_log WHERE verb IS NULL ORDER BY at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []unfilledRow
	for rows.Next() {
		var u unfilledRow
		var before, after, decision sql.NullString
		if err := rows.Scan(&u.rec.ID, &u.rec.Actor, &u.rec.Kind, &u.rec.ResourceID, &before, &after, &u.at, &decision); err != nil {
			return nil, err
		}
		if before.Valid {
			u.rec.Before = []byte(before.String)
		}
		if after.Valid {
			u.rec.After = []byte(after.String)
		}
		if decision.Valid {
			u.rec.PolicyDecision = &decision.String
		}
		out = append(out, u)
	}
	return out, rows.Err()
}
