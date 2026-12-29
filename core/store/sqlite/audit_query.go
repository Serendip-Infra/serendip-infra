package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/audit"
)

// MaxAuditRows bounds one AuditRowsFor answer.
const MaxAuditRows = 1000

// AuditRowsFor reads one resource's audit rows from from (inclusive) to
// to (exclusive; zero means no end), oldest first, at most limit
// (capped at MaxAuditRows). It's the timeline's read (spec 028 plan
// decision 4): a range scan of idx_audit_log_resource_at. Recorded reads
// (RecordRead) and terminal sessions are left out: they changed no resource,
// and many of them would push a change past the limit.
func AuditRowsFor(ctx context.Context, db *sql.DB, kind, id string, from, to time.Time, limit int) ([]audit.Record, error) {
	if limit <= 0 || limit > MaxAuditRows {
		limit = MaxAuditRows
	}
	q := `SELECT id, actor, interface, kind, resource_id, before, after, at, policy_decision,
		       request_id, actor_subject, actor_sponsor, cause
		FROM audit_log WHERE kind = ? AND resource_id = ? AND at >= ? AND coalesce(verb, '') NOT IN ('read', 'session')`
	args := []any{kind, id, from.UTC().Format(timeLayout)}
	if !to.IsZero() {
		q += ` AND at < ?`
		args = append(args, to.UTC().Format(timeLayout))
	}
	q += ` ORDER BY at, id LIMIT ?`
	args = append(args, limit)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: audit rows for %s %s: %w", kind, id, err)
	}
	defer rows.Close()
	var out []audit.Record
	for rows.Next() {
		var r audit.Record
		var before, after, policy, reqID, subject, sponsor, cause sql.NullString
		var at string
		if err := rows.Scan(&r.ID, &r.Actor, &r.Interface, &r.Kind, &r.ResourceID, &before, &after, &at, &policy,
			&reqID, &subject, &sponsor, &cause); err != nil {
			return nil, fmt.Errorf("sqlite: audit rows for %s %s: %w", kind, id, err)
		}
		if before.Valid {
			r.Before = []byte(before.String)
		}
		if after.Valid {
			r.After = []byte(after.String)
		}
		if policy.Valid {
			p := policy.String
			r.PolicyDecision = &p
		}
		r.RequestID, r.ActorSubject, r.ActorSponsor, r.Cause = reqID.String, subject.String, sponsor.String, cause.String
		t, err := time.Parse(timeLayout, strings.TrimSpace(at))
		if err != nil {
			// Rows from before fixed-width timestamps (RP-010).
			t, err = time.Parse(time.RFC3339Nano, at)
			if err != nil {
				return nil, fmt.Errorf("sqlite: audit row %s: time %q: %w", r.ID, at, err)
			}
		}
		r.At = t
		out = append(out, r)
	}
	return out, rows.Err()
}
