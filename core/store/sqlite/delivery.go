package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/id"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Deliveries is the default store.DeliveryStore (specs/030 plan decision
// 13), over migration 0013's delivery table.
type Deliveries struct {
	db *sql.DB
}

// NewDeliveries wraps db, the database every Store shares.
func NewDeliveries(db *sql.DB) *Deliveries { return &Deliveries{db: db} }

var _ store.DeliveryStore = (*Deliveries)(nil)

// unsettled is a live record with no outcome that ends it yet: not Ready
// and not superseded. A failed or timed-out one is still unsettled, and
// keeps its outcome when superseded.
const unsettled = `source = 'live' AND ready_at IS NULL AND superseded_at IS NULL`

// OpenIn writes a new record and supersedes the earlier unsettled ones.
// See store.DeliveryStore.
func (d *Deliveries) OpenIn(ctx context.Context, t store.Tx, r store.DeliveryRecord) (store.DeliveryRecord, error) {
	tx, err := sqliteTx(t, d.db)
	if err != nil {
		return store.DeliveryRecord{}, err
	}
	if r.Deployment == "" || r.Component == "" || r.Environment == "" || r.RequestedAt.IsZero() {
		return store.DeliveryRecord{}, errors.New("sqlite: open delivery: Deployment, Component, Environment and RequestedAt are required")
	}
	if r.ID == "" {
		r.ID = id.New()
	}
	if r.Source == "" {
		r.Source = delivery.SourceLive
	}
	if r.Source == delivery.SourceLive {
		if _, err := supersede(ctx, tx.tx, r.Deployment, r.RequestedAt, ""); err != nil {
			return store.DeliveryRecord{}, err
		}
	}
	if _, err := tx.tx.ExecContext(ctx, `
		INSERT INTO delivery (id, deployment_id, component_id, environment_id, application_id, project_id,
			via, source, kind, requested_release, deployment_version, release, build, requested_at,
			committed_at, ready_at, deadline_at, failed_at, superseded_at, supersede_cause, rolled_back_by)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Deployment, r.Component, r.Environment, r.ApplicationID, r.ProjectID,
		string(r.Via), string(r.Source), string(r.Kind), r.RequestedRelease, r.DeploymentVersion,
		r.Release, r.Build, millis(r.RequestedAt),
		millis(r.CommittedAt), millis(r.ReadyAt), millis(r.DeadlineAt), millis(r.FailedAt),
		millis(r.SupersededAt), r.SupersedeCause, r.RolledBackBy); err != nil {
		return store.DeliveryRecord{}, fmt.Errorf("sqlite: open delivery for %s: %w", r.Deployment, err)
	}
	return r, nil
}

// SupersedeIn supersedes a Deployment's unsettled records. See
// store.DeliveryStore.
func (d *Deliveries) SupersedeIn(ctx context.Context, t store.Tx, deploymentID string, at time.Time, cause string) (int, error) {
	tx, err := sqliteTx(t, d.db)
	if err != nil {
		return 0, err
	}
	if deploymentID == "" || at.IsZero() {
		return 0, errors.New("sqlite: supersede deliveries: a Deployment and a time are required")
	}
	return supersede(ctx, tx.tx, deploymentID, at, cause)
}

func supersede(ctx context.Context, tx *sql.Tx, deploymentID string, at time.Time, cause string) (int, error) {
	res, err := tx.ExecContext(ctx, `
		UPDATE delivery SET superseded_at = ?, supersede_cause = ?
		WHERE deployment_id = ? AND `+unsettled,
		millis(at), cause, deploymentID)
	if err != nil {
		return 0, fmt.Errorf("sqlite: supersede deliveries of %s: %w", deploymentID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("sqlite: supersede deliveries of %s: %w", deploymentID, err)
	}
	return int(n), nil
}

// Advance writes what a reconciler pass learned, each field once. See
// store.DeliveryStore.
func (d *Deliveries) Advance(ctx context.Context, r delivery.Record) error {
	if r.ID == "" {
		return errors.New("sqlite: advance delivery: no ID")
	}
	res, err := d.db.ExecContext(ctx, `
		UPDATE delivery SET
			kind           = CASE WHEN kind = '' THEN ? ELSE kind END,
			release        = CASE WHEN release = '' THEN ? ELSE release END,
			build          = CASE WHEN build = '' THEN ? ELSE build END,
			committed_at   = COALESCE(committed_at, ?),
			ready_at       = CASE WHEN superseded_at IS NULL OR ? <= superseded_at THEN COALESCE(ready_at, ?) ELSE ready_at END,
			deadline_at    = CASE WHEN superseded_at IS NULL OR ? <= superseded_at THEN COALESCE(deadline_at, ?) ELSE deadline_at END,
			failed_at      = CASE WHEN superseded_at IS NULL OR ? <= superseded_at THEN COALESCE(failed_at, ?) ELSE failed_at END,
			rolled_back_by = CASE WHEN rolled_back_by = '' THEN ? ELSE rolled_back_by END
		WHERE id = ?`,
		string(r.Kind), r.Release, r.Build, millis(r.CommittedAt),
		millis(r.ReadyAt), millis(r.ReadyAt), millis(r.DeadlineAt), millis(r.DeadlineAt),
		millis(r.FailedAt), millis(r.FailedAt), r.RolledBackBy, r.ID)
	if err != nil {
		return fmt.Errorf("sqlite: advance delivery %s: %w", r.ID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("sqlite: advance delivery %s: %w", r.ID, err)
	}
	if n == 0 {
		return fmt.Errorf("sqlite: advance delivery %s: %w", r.ID, store.ErrNotFound)
	}
	return nil
}

// Of reads one Deployment's records. See store.DeliveryStore.
func (d *Deliveries) Of(ctx context.Context, deploymentID string) ([]store.DeliveryRecord, error) {
	return d.query(ctx, `deployment_id = ?`, 0, deploymentID)
}

// List reads records in a period and scope. See store.DeliveryStore.
func (d *Deliveries) List(ctx context.Context, q store.DeliveryQuery) ([]store.DeliveryRecord, error) {
	where := []string{"requested_at >= ?"}
	args := []any{q.From.UnixMilli()}
	if !q.To.IsZero() {
		where = append(where, "requested_at < ?")
		args = append(args, q.To.UnixMilli())
	}
	for _, f := range []struct{ col, val string }{
		{"project_id", q.ProjectID}, {"application_id", q.ApplicationID},
		{"component_id", q.ComponentID}, {"environment_id", q.EnvironmentID},
	} {
		if f.val != "" {
			where = append(where, f.col+" = ?")
			args = append(args, f.val)
		}
	}
	return d.query(ctx, strings.Join(where, " AND "), q.Limit, args...)
}

// query reads the records matching where, the earliest first, at most
// limit of them when limit > 0.
func (d *Deliveries) query(ctx context.Context, where string, limit int, args ...any) ([]store.DeliveryRecord, error) {
	tail := ""
	if limit > 0 {
		tail = " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := d.db.QueryContext(ctx, `
		SELECT id, deployment_id, component_id, environment_id, application_id, project_id,
			via, source, kind, requested_release, deployment_version, release, build, requested_at,
			committed_at, ready_at, deadline_at, failed_at, superseded_at, supersede_cause, rolled_back_by
		FROM delivery WHERE `+where+` ORDER BY requested_at, id`+tail, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: read deliveries: %w", err)
	}
	defer rows.Close()
	var out []store.DeliveryRecord
	for rows.Next() {
		var r store.DeliveryRecord
		var via, source, kind string
		var requested int64
		var committed, ready, deadline, failed, superseded sql.NullInt64
		if err := rows.Scan(&r.ID, &r.Deployment, &r.Component, &r.Environment, &r.ApplicationID, &r.ProjectID,
			&via, &source, &kind, &r.RequestedRelease, &r.DeploymentVersion, &r.Release, &r.Build, &requested,
			&committed, &ready, &deadline, &failed, &superseded, &r.SupersedeCause, &r.RolledBackBy); err != nil {
			return nil, fmt.Errorf("sqlite: read deliveries: %w", err)
		}
		r.Via, r.Source, r.Kind = delivery.Via(via), delivery.Source(source), delivery.Kind(kind)
		r.RequestedAt = time.UnixMilli(requested).UTC()
		r.CommittedAt, r.ReadyAt, r.DeadlineAt = fromMillis(committed), fromMillis(ready), fromMillis(deadline)
		r.FailedAt, r.SupersededAt = fromMillis(failed), fromMillis(superseded)
		out = append(out, r)
	}
	return out, rows.Err()
}

// Purge deletes old records. See store.DeliveryStore.
func (d *Deliveries) Purge(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	res, err := d.db.ExecContext(ctx, `
		DELETE FROM delivery WHERE id IN (
			SELECT id FROM delivery WHERE requested_at < ? ORDER BY requested_at LIMIT ?)`,
		before.UnixMilli(), limit)
	if err != nil {
		return 0, fmt.Errorf("sqlite: purge deliveries: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("sqlite: purge deliveries: %w", err)
	}
	return int(n), nil
}

// millis stores a time as Unix milliseconds; a zero time is null ("not
// yet").
func millis(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

func fromMillis(v sql.NullInt64) time.Time {
	if !v.Valid {
		return time.Time{}
	}
	return time.UnixMilli(v.Int64).UTC()
}
