package sqlite

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serendip-infra/serendip-infra/core/delivery"
	"github.com/serendip-infra/serendip-infra/core/resource"
)

// Spec 030 plan decision 16: deploys from before delivery records were
// kept are rebuilt from the audit log, once, as requestedAt and kind
// only. They never count toward the metrics (spec item 8).

// backfillMigration is the migration that added the delivery table; the
// pass's done mark is a note under it.
const (
	backfillMigration = 13
	backfillNote      = "delivery backfill: "
)

// BackfillDeliveries rebuilds delivery records from the Deployment audit
// rows, once: a later call finds its note in migration_notes and does
// nothing. It reports how many records it added and whether it ran.
//
//   - **A deploy** is a Deployment create, or an update that changes the
//     release asked for or the overrides: what opens a live record
//     (status writes and renames don't).
//   - **Only before live records:** a Deployment's audit rows from its
//     first live record on are already recorded, so they're skipped.
//   - **Kind:** classified in time order, against the release asked for
//     before. A change of overrides alone is a redeploy. "The latest"
//     isn't known by name, so it's never a rollback, and an audit row
//     doesn't say whether a write was a promotion.
//   - **Record IDs** come from the audit row's, so a re-run with the note
//     lost adds nothing either.
//
// It runs in one transaction, at startup before the reconcilers.
func BackfillDeliveries(ctx context.Context, db *sql.DB) (added int, ran bool, err error) {
	var done int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM migration_notes WHERE migration = ? AND note LIKE ?`,
		backfillMigration, backfillNote+"%").Scan(&done); err != nil {
		return 0, false, fmt.Errorf("sqlite: delivery backfill: read its mark: %w", err)
	}
	if done > 0 {
		return 0, false, nil
	}
	firstLive, err := firstLiveRecords(ctx, db)
	if err != nil {
		return 0, false, err
	}
	deploys, skipped, err := auditDeploys(ctx, db, firstLive)
	if err != nil {
		return 0, false, err
	}
	// Every read happens before the transaction: the store has one
	// connection, and the transaction holds it.
	owners := ownerLookup{db: db, cache: map[string]string{}}
	type row struct {
		d            auditDeploy
		kind         delivery.Kind
		app, project string
	}
	var out []row
	type deploymentState struct {
		release string
		history []string
	}
	state := map[string]*deploymentState{}
	ranIn := map[string]bool{} // Component + Environment
	for _, d := range deploys {
		st := state[d.deployment]
		place := d.component + "/" + d.environment
		var kind delivery.Kind
		switch {
		case st != nil && d.release == st.release:
			kind = delivery.KindRedeploy
		case st != nil:
			kind = delivery.Classify("", d.release, st.release, st.history, true)
		default:
			kind = delivery.Classify("", d.release, "", nil, ranIn[place])
			st = &deploymentState{}
			state[d.deployment] = st
		}
		if st.release != "" && !slices.Contains(st.history, st.release) {
			st.history = append(st.history, st.release)
		}
		st.release = d.release
		ranIn[place] = true

		app, err := owners.of(ctx, d.component, resource.KindApplication)
		if err != nil {
			return 0, false, err
		}
		project, err := owners.of(ctx, d.environment, resource.KindProject)
		if err != nil {
			return 0, false, err
		}
		out = append(out, row{d: d, kind: kind, app: app, project: project})
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, fmt.Errorf("sqlite: delivery backfill: %w", err)
	}
	defer tx.Rollback()
	ins, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO delivery (id, deployment_id, component_id, environment_id,
		application_id, project_id, via, source, kind, requested_release, requested_at)
		VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?)`)
	if err != nil {
		return 0, false, fmt.Errorf("sqlite: delivery backfill: %w", err)
	}
	defer ins.Close()
	for _, r := range out {
		res, err := ins.ExecContext(ctx, "audit-"+r.d.auditID, r.d.deployment, r.d.component, r.d.environment, r.app, r.project,
			string(delivery.SourceAudit), string(r.kind), r.d.release, r.d.at.UnixMilli())
		if err != nil {
			return 0, false, fmt.Errorf("sqlite: delivery backfill: write %s: %w", r.d.auditID, err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return 0, false, fmt.Errorf("sqlite: delivery backfill: write %s: %w", r.d.auditID, err)
		}
		added += int(n)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO migration_notes (migration, note, created_at) VALUES (?, ?, ?)`,
		backfillMigration, fmt.Sprintf("%s%d earlier deploys rebuilt from the audit log; %d unreadable rows skipped", backfillNote, added, skipped),
		time.Now().UTC().Format(timeLayout)); err != nil {
		return 0, false, fmt.Errorf("sqlite: delivery backfill: write its mark: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, false, fmt.Errorf("sqlite: delivery backfill: %w", err)
	}
	return added, true, nil
}

// firstLiveRecords is each Deployment's first live record's time.
func firstLiveRecords(ctx context.Context, db *sql.DB) (map[string]time.Time, error) {
	rows, err := db.QueryContext(ctx, `SELECT deployment_id, MIN(requested_at) FROM delivery WHERE source = 'live' GROUP BY deployment_id`)
	if err != nil {
		return nil, fmt.Errorf("sqlite: delivery backfill: read live records: %w", err)
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at int64
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("sqlite: delivery backfill: read live records: %w", err)
		}
		out[id] = time.UnixMilli(at).UTC()
	}
	return out, rows.Err()
}

// auditDeploy is one deploy the audit log shows; seq is the row's
// insertion order, which breaks ties in at.
type auditDeploy struct {
	auditID, deployment, component, environment, release string
	at                                                   time.Time
	seq                                                  int64
}

// auditDeployment is the part of a Deployment's audited JSON a deploy is
// read from.
type auditDeployment struct {
	Metadata struct {
		OwnerRefs []resource.OwnerRef `json:"ownerRefs"`
	} `json:"metadata"`
	Spec struct {
		Component string                       `json:"component"`
		Release   string                       `json:"release"`
		Overrides resource.DeploymentOverrides `json:"overrides"`
	} `json:"spec"`
}

// auditDeploys reads the deploys in the Deployment audit rows, oldest
// first, and how many rows it couldn't read. Rows whose spec didn't
// change (status writes, the bulk of them) are dropped in SQL before any
// JSON is decoded.
//
// The cutoff compares milliseconds: a live record's requestedAt is its
// write's UpdatedAt, which is the audit row's at, cut to milliseconds.
func auditDeploys(ctx context.Context, db *sql.DB, firstLive map[string]time.Time) ([]auditDeploy, int, error) {
	rows, err := db.QueryContext(ctx, `SELECT rowid, id, resource_id, before, after, at FROM audit_log
		WHERE kind = ? AND after IS NOT NULL
		  AND (before IS NULL OR json_extract(before, '$.spec') IS NOT json_extract(after, '$.spec'))`,
		string(resource.KindDeployment))
	if err != nil {
		return nil, 0, fmt.Errorf("sqlite: delivery backfill: read the audit log: %w", err)
	}
	defer rows.Close()
	var out []auditDeploy
	skipped := 0
	for rows.Next() {
		var seq int64
		var auditID, deployment, after, at string
		var before sql.NullString
		if err := rows.Scan(&seq, &auditID, &deployment, &before, &after, &at); err != nil {
			return nil, 0, fmt.Errorf("sqlite: delivery backfill: read the audit log: %w", err)
		}
		when, err := time.Parse(timeLayout, at)
		var a auditDeployment
		if err != nil || json.Unmarshal([]byte(after), &a) != nil {
			skipped++
			continue
		}
		if first, ok := firstLive[deployment]; ok && when.UnixMilli() >= first.UnixMilli() {
			continue
		}
		// An earlier version that can't be read counts as a change: a
		// deploy is kept rather than lost.
		var b auditDeployment
		if before.Valid && json.Unmarshal([]byte(before.String), &b) == nil &&
			b.Spec.Release == a.Spec.Release && sameOverrides(b.Spec.Overrides, a.Spec.Overrides) {
			continue // a rename or another field: not a deploy
		}
		env := ""
		for _, o := range a.Metadata.OwnerRefs {
			if o.Kind == resource.KindEnvironment {
				env = o.ID
			}
		}
		if a.Spec.Component == "" || env == "" {
			skipped++
			continue
		}
		out = append(out, auditDeploy{auditID: auditID, deployment: deployment, component: a.Spec.Component,
			environment: env, release: a.Spec.Release, at: when.UTC(), seq: seq})
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("sqlite: delivery backfill: read the audit log: %w", err)
	}
	slices.SortFunc(out, func(x, y auditDeploy) int {
		if c := x.at.Compare(y.at); c != 0 {
			return c
		}
		return cmp.Compare(x.seq, y.seq)
	})
	return out, skipped, nil
}

// sameOverrides compares two overrides by their encoding after decoding,
// so an older row that spelled an empty value differently isn't a
// change.
func sameOverrides(a, b resource.DeploymentOverrides) bool {
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

// ownerLookup finds a resource's owner of a kind in the resources table,
// as it stands now (a resource since deleted gives ""), cached.
type ownerLookup struct {
	db    *sql.DB
	cache map[string]string
}

func (o ownerLookup) of(ctx context.Context, id string, kind resource.Kind) (string, error) {
	key := id + "/" + string(kind)
	if v, ok := o.cache[key]; ok {
		return v, nil
	}
	var refs string
	err := o.db.QueryRowContext(ctx, `SELECT owner_refs FROM resources WHERE id = ?`, id).Scan(&refs)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("sqlite: delivery backfill: read %s's owner: %w", id, err)
	}
	owner := ""
	var list []resource.OwnerRef
	if err == nil && json.Unmarshal([]byte(refs), &list) == nil {
		for _, r := range list {
			if r.Kind == kind {
				owner = r.ID
			}
		}
	}
	o.cache[key] = owner
	return owner, nil
}
