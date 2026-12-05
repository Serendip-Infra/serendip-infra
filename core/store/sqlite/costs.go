package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/serendip-infra/serendip-infra/core/cost"
	"github.com/serendip-infra/serendip-infra/core/store"
)

// Costs is the default store.CostStore (specs/030 plan decisions 1-8),
// over migration 0013's cost_* tables.
type Costs struct {
	db *sql.DB
}

// NewCosts wraps db, the database every Store shares.
func NewCosts(db *sql.DB) *Costs { return &Costs{db: db} }

var _ store.CostStore = (*Costs)(nil)

const (
	secondsPerHour = 3600
	hoursPerDay    = 24
	// goneNodeClose is how long after an hour's end a node that's no
	// longer sampled has its hour closed (plan decision 8).
	goneNodeClose = 600
)

// costStepHook, when set by a test, runs between ApplySample's steps; an
// error it returns fails the transaction there (criterion 15's injected
// failure). It's package state: a test that sets it must not run in
// parallel.
var costStepHook func(step string) error

func costStep(step string) error {
	if costStepHook == nil {
		return nil
	}
	return costStepHook(step)
}

// ApplySample applies one sample in one transaction. See
// store.CostStore.
func (c *Costs) ApplySample(ctx context.Context, s store.CostSample) (store.CostApplied, error) {
	if s.At.IsZero() {
		return store.CostApplied{}, errors.New("sqlite: apply sample: no time")
	}
	at := s.At.Unix()
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return store.CostApplied{}, fmt.Errorf("sqlite: apply sample: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	out := store.CostApplied{Seconds: map[string]int64{}}
	if !s.From.IsZero() {
		from := s.From.Unix()
		for _, n := range s.Nodes {
			secs, err := applyNode(ctx, tx, n, from, at)
			if err != nil {
				return store.CostApplied{}, err
			}
			out.Seconds[n.UID] = secs
		}
	}
	if err := costStep("applied"); err != nil {
		return store.CostApplied{}, err
	}
	for _, n := range s.Seen {
		if err := sightNode(ctx, tx, n, at, at, 0); err != nil {
			return store.CostApplied{}, err
		}
	}
	if err := costStep("progress"); err != nil {
		return store.CostApplied{}, err
	}
	if out.Closed, err = closeHours(ctx, tx, s.Seen, at); err != nil {
		return store.CostApplied{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO cost_sample_last (id, at, sample) VALUES (1, ?, ?)
		ON CONFLICT (id) DO UPDATE SET at = excluded.at, sample = excluded.sample`,
		at, string(s.Last)); err != nil {
		return store.CostApplied{}, fmt.Errorf("sqlite: apply sample: last sample: %w", err)
	}
	if err := costStep("last"); err != nil {
		return store.CostApplied{}, err
	}
	for _, h := range s.Holders {
		if err := snapshotHolder(ctx, tx, h, at/secondsPerHour); err != nil {
			return store.CostApplied{}, err
		}
	}
	if err := costStep("holders"); err != nil {
		return store.CostApplied{}, err
	}
	if err := tx.Commit(); err != nil {
		return store.CostApplied{}, fmt.Errorf("sqlite: apply sample: commit: %w", err)
	}
	return out, nil
}

// applyNode adds the part of [from, to) past the node's applied_to into
// its hours, split at hour edges, and advances its progress. It returns
// the seconds applied.
func applyNode(ctx context.Context, tx *sql.Tx, n store.CostNodeInterval, from, to int64) (int64, error) {
	if n.UID == "" {
		return 0, errors.New("sqlite: apply sample: a node with no UID")
	}
	var appliedTo int64
	err := tx.QueryRowContext(ctx, `SELECT applied_to FROM cost_node_progress WHERE node_uid = ?`, n.UID).Scan(&appliedTo)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("sqlite: apply sample: read progress of %s: %w", n.UID, err)
	}
	start := max(from, appliedTo)
	if to <= start {
		return 0, nil
	}
	lines, err := tx.PrepareContext(ctx, `
		INSERT INTO cost_hour (hour, node_uid, holder, cpu_req, mem_req, cpu_rec, mem_rec, sto_claim)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (hour, node_uid, holder) DO UPDATE SET
			cpu_req   = cpu_req   + excluded.cpu_req,
			mem_req   = mem_req   + excluded.mem_req,
			cpu_rec   = cpu_rec   + excluded.cpu_rec,
			mem_rec   = mem_rec   + excluded.mem_rec,
			sto_claim = sto_claim + excluded.sto_claim`)
	if err != nil {
		return 0, fmt.Errorf("sqlite: apply sample: prepare: %w", err)
	}
	defer lines.Close()
	for hour := start / secondsPerHour; hour*secondsPerHour < to; hour++ {
		secs := min(to, (hour+1)*secondsPerHour) - max(start, hour*secondsPerHour)
		for _, l := range n.Lines {
			if l.Requests == (cost.Quantities{}) && l.Shares == (cost.Quantities{}) {
				continue
			}
			if _, err := lines.ExecContext(ctx, hour, n.UID, l.Holder,
				l.Requests.CPUMilli*secs, l.Requests.MemoryBytes*secs,
				l.Shares.CPUMilli*secs, l.Shares.MemoryBytes*secs,
				l.Requests.StorageBytes*secs); err != nil {
				return 0, fmt.Errorf("sqlite: apply sample: %s on %s: %w", l.Holder, n.UID, err)
			}
		}
		if n.UID == store.CostNoNode {
			continue // storage only: no node to checkpoint
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO cost_hour_node (hour, node_uid, node_name, capacity_cpu, capacity_mem, alloc_cpu, alloc_mem,
				overcommit_cpu, overcommit_mem, covered_s)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (hour, node_uid) DO UPDATE SET
				node_name      = excluded.node_name,
				capacity_cpu   = capacity_cpu   + excluded.capacity_cpu,
				capacity_mem   = capacity_mem   + excluded.capacity_mem,
				alloc_cpu      = alloc_cpu      + excluded.alloc_cpu,
				alloc_mem      = alloc_mem      + excluded.alloc_mem,
				overcommit_cpu = overcommit_cpu + excluded.overcommit_cpu,
				overcommit_mem = overcommit_mem + excluded.overcommit_mem,
				covered_s      = covered_s      + excluded.covered_s`,
			hour, n.UID, n.Name,
			n.Capacity.CPUMilli*secs, n.Capacity.MemoryBytes*secs,
			n.Allocatable.CPUMilli*secs, n.Allocatable.MemoryBytes*secs,
			n.Overcommitment.CPUMilli*secs, n.Overcommitment.MemoryBytes*secs, secs); err != nil {
			return 0, fmt.Errorf("sqlite: apply sample: node %s hour %d: %w", n.UID, hour, err)
		}
	}
	// The node was seen at the interval's start; it's applied to its end.
	if err := sightNode(ctx, tx, n.CostNodeRef, from, from, to); err != nil {
		return 0, err
	}
	return to - start, nil
}

// sightNode widens a node's sighting window to [first, last] and moves
// applied_to forward to appliedTo, never back.
func sightNode(ctx context.Context, tx *sql.Tx, n store.CostNodeRef, first, last, appliedTo int64) error {
	if n.UID == "" {
		return errors.New("sqlite: apply sample: a node with no UID")
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO cost_node_progress (node_uid, node_name, applied_to, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (node_uid) DO UPDATE SET
			node_name  = CASE WHEN excluded.node_name <> '' THEN excluded.node_name ELSE node_name END,
			applied_to = MAX(applied_to, excluded.applied_to),
			first_seen = MIN(first_seen, excluded.first_seen),
			last_seen  = MAX(last_seen, excluded.last_seen)`,
		n.UID, n.Name, appliedTo, first, last); err != nil {
		return fmt.Errorf("sqlite: apply sample: progress of %s: %w", n.UID, err)
	}
	return nil
}

// closeHours closes every open hour that's over: at this sample for a
// node it saw, 10 minutes later for one it didn't.
func closeHours(ctx context.Context, tx *sql.Tx, seen []store.CostNodeRef, at int64) ([]store.CostHourKey, error) {
	args := []any{at - goneNodeClose}
	cond := `(hour + 1) * 3600 <= ?`
	if len(seen) > 0 {
		marks := make([]string, len(seen))
		args = append(args, at)
		for i, n := range seen {
			marks[i] = "?"
			args = append(args, n.UID)
		}
		cond = `(` + cond + ` OR ((hour + 1) * 3600 <= ? AND node_uid IN (` + strings.Join(marks, ", ") + `)))`
	}
	rows, err := tx.QueryContext(ctx, `
		UPDATE cost_hour_node SET closed = 1
		WHERE closed = 0 AND `+cond+`
		RETURNING hour, node_uid`, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: apply sample: close hours: %w", err)
	}
	defer rows.Close()
	var closed []store.CostHourKey
	for rows.Next() {
		var k store.CostHourKey
		if err := rows.Scan(&k.Hour, &k.NodeUID); err != nil {
			return nil, fmt.Errorf("sqlite: apply sample: close hours: %w", err)
		}
		closed = append(closed, k)
	}
	return closed, rows.Err()
}

const holderCols = `component_id, component_name, application_id, application_name,
	environment_id, environment_name, project_id, project_name`

// snapshotHolder writes h if it differs from the holder's latest
// snapshot: valid from 0 for the holder's first, else from hour (a second
// change in the same hour replaces the first).
func snapshotHolder(ctx context.Context, tx *sql.Tx, h store.CostHolder, hour int64) error {
	if h.DeploymentID == "" {
		return errors.New("sqlite: apply sample: a holder snapshot with no Deployment")
	}
	var old store.CostHolder
	err := tx.QueryRowContext(ctx, `
		SELECT valid_from, `+holderCols+` FROM cost_holder
		WHERE deployment_id = ? ORDER BY valid_from DESC LIMIT 1`, h.DeploymentID).Scan(
		&old.ValidFrom, &old.ComponentID, &old.ComponentName, &old.ApplicationID, &old.ApplicationName,
		&old.EnvironmentID, &old.EnvironmentName, &old.ProjectID, &old.ProjectName)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		hour = 0
	case err != nil:
		return fmt.Errorf("sqlite: apply sample: read snapshot of %s: %w", h.DeploymentID, err)
	default:
		old.DeploymentID, h.ValidFrom = h.DeploymentID, old.ValidFrom
		if old == h {
			return nil
		}
		hour = max(hour, old.ValidFrom)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO cost_holder (deployment_id, valid_from, `+holderCols+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (deployment_id, valid_from) DO UPDATE SET
			component_id = excluded.component_id, component_name = excluded.component_name,
			application_id = excluded.application_id, application_name = excluded.application_name,
			environment_id = excluded.environment_id, environment_name = excluded.environment_name,
			project_id = excluded.project_id, project_name = excluded.project_name`,
		h.DeploymentID, hour, h.ComponentID, h.ComponentName, h.ApplicationID, h.ApplicationName,
		h.EnvironmentID, h.EnvironmentName, h.ProjectID, h.ProjectName); err != nil {
		return fmt.Errorf("sqlite: apply sample: snapshot of %s: %w", h.DeploymentID, err)
	}
	return nil
}

// LastSample returns the stored last sample. See store.CostStore.
func (c *Costs) LastSample(ctx context.Context) (store.CostLastSample, bool, error) {
	var at int64
	var sample string
	err := c.db.QueryRowContext(ctx, `SELECT at, sample FROM cost_sample_last WHERE id = 1`).Scan(&at, &sample)
	if errors.Is(err, sql.ErrNoRows) {
		return store.CostLastSample{}, false, nil
	}
	if err != nil {
		return store.CostLastSample{}, false, fmt.Errorf("sqlite: last sample: %w", err)
	}
	return store.CostLastSample{At: time.Unix(at, 0).UTC(), Sample: []byte(sample)}, true, nil
}

// Rows reads holder rows with their snapshots. See store.CostStore.
func (c *Costs) Rows(ctx context.Context, q store.CostQuery) ([]store.CostRow, error) {
	// The snapshot valid in a row's hour, or in a day's last hour.
	table, period, usedN, at := "cost_hour", "hour", "(h.cpu_used IS NOT NULL)", "h.hour"
	if q.Daily {
		table, period, usedN, at = "cost_day", "day", "h.used_n", "h.day * 24 + 23"
	}
	where := []string{"h." + period + " >= ?", "h." + period + " < ?"}
	args := []any{q.From, q.To}
	for _, f := range []struct{ col, val string }{
		{"project_id", q.Filter.ProjectID}, {"application_id", q.Filter.ApplicationID},
		{"component_id", q.Filter.ComponentID}, {"environment_id", q.Filter.EnvironmentID},
	} {
		if f.val != "" {
			where = append(where, "s."+f.col+" = ?")
			args = append(args, f.val)
		}
	}
	rows, err := c.db.QueryContext(ctx, `
		SELECT h.`+period+`, h.node_uid, h.holder, h.cpu_req, h.mem_req, h.cpu_rec, h.mem_rec, h.sto_claim,
		       h.cpu_used, h.mem_used, `+usedN+`,
		       s.valid_from, s.component_id, s.component_name, s.application_id, s.application_name,
		       s.environment_id, s.environment_name, s.project_id, s.project_name
		FROM `+table+` h
		LEFT JOIN cost_holder s ON s.deployment_id = h.holder AND s.valid_from = (
			SELECT MAX(x.valid_from) FROM cost_holder x
			WHERE x.deployment_id = h.holder AND x.valid_from <= `+at+`)
		WHERE `+strings.Join(where, " AND ")+`
		ORDER BY h.`+period+`, h.node_uid, h.holder`, args...)
	if err != nil {
		return nil, fmt.Errorf("sqlite: cost rows: %w", err)
	}
	defer rows.Close()
	var out []store.CostRow
	for rows.Next() {
		var r store.CostRow
		var cpuUsed, memUsed, validFrom sql.NullInt64
		var snap [8]sql.NullString
		if err := rows.Scan(&r.Period, &r.NodeUID, &r.Holder,
			&r.Requests.CPUMilli, &r.Requests.MemoryBytes, &r.Shares.CPUMilli, &r.Shares.MemoryBytes,
			&r.Requests.StorageBytes, &cpuUsed, &memUsed, &r.UsedHours,
			&validFrom, &snap[0], &snap[1], &snap[2], &snap[3], &snap[4], &snap[5], &snap[6], &snap[7]); err != nil {
			return nil, fmt.Errorf("sqlite: cost rows: %w", err)
		}
		if cpuUsed.Valid || memUsed.Valid {
			r.Used = &cost.Quantities{CPUMilli: cpuUsed.Int64, MemoryBytes: memUsed.Int64}
		}
		if validFrom.Valid {
			r.Snapshot = &store.CostHolder{
				DeploymentID: r.Holder, ValidFrom: validFrom.Int64,
				ComponentID: snap[0].String, ComponentName: snap[1].String,
				ApplicationID: snap[2].String, ApplicationName: snap[3].String,
				EnvironmentID: snap[4].String, EnvironmentName: snap[5].String,
				ProjectID: snap[6].String, ProjectName: snap[7].String,
			}
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NodeRows reads node checkpoints. See store.CostStore.
func (c *Costs) NodeRows(ctx context.Context, q store.CostQuery) ([]store.CostNodeRow, error) {
	if !q.Filter.Empty() {
		return nil, ErrScopedNodeRows
	}
	table, period, closed := "cost_hour_node", "hour", "closed"
	if q.Daily {
		table, period, closed = "cost_day_node", "day", "1"
	}
	rows, err := c.db.QueryContext(ctx, `
		SELECT `+period+`, node_uid, node_name, capacity_cpu, capacity_mem, alloc_cpu, alloc_mem,
		       overcommit_cpu, overcommit_mem, covered_s, `+closed+`
		FROM `+table+` WHERE `+period+` >= ? AND `+period+` < ?
		ORDER BY `+period+`, node_uid`, q.From, q.To)
	if err != nil {
		return nil, fmt.Errorf("sqlite: cost node rows: %w", err)
	}
	defer rows.Close()
	var out []store.CostNodeRow
	for rows.Next() {
		var r store.CostNodeRow
		if err := rows.Scan(&r.Period, &r.NodeUID, &r.NodeName,
			&r.Capacity.CPUMilli, &r.Capacity.MemoryBytes, &r.Allocatable.CPUMilli, &r.Allocatable.MemoryBytes,
			&r.Overcommitment.CPUMilli, &r.Overcommitment.MemoryBytes, &r.CoveredSeconds, &r.Closed); err != nil {
			return nil, fmt.Errorf("sqlite: cost node rows: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ErrScopedNodeRows is returned by NodeRows given a scope: node rows are
// the platform's, never a scope's (criterion 17), so a scoped caller gets
// nothing rather than a filter that can't apply.
var ErrScopedNodeRows = errors.New("sqlite: node rows have no scope")

// Nodes reads every node's progress. See store.CostStore.
func (c *Costs) Nodes(ctx context.Context) ([]store.CostNodeProgress, error) {
	rows, err := c.db.QueryContext(ctx, `
		SELECT node_uid, node_name, applied_to, first_seen, last_seen
		FROM cost_node_progress WHERE node_uid <> ? ORDER BY node_uid`, store.CostNoNode)
	if err != nil {
		return nil, fmt.Errorf("sqlite: cost nodes: %w", err)
	}
	defer rows.Close()
	var out []store.CostNodeProgress
	for rows.Next() {
		var p store.CostNodeProgress
		var applied, first, last int64
		if err := rows.Scan(&p.UID, &p.Name, &applied, &first, &last); err != nil {
			return nil, fmt.Errorf("sqlite: cost nodes: %w", err)
		}
		if applied > 0 {
			p.AppliedTo = time.Unix(applied, 0).UTC()
		}
		p.FirstSeen, p.LastSeen = time.Unix(first, 0).UTC(), time.Unix(last, 0).UTC()
		out = append(out, p)
	}
	return out, rows.Err()
}

// SetUsed writes an hour's measured use. See store.CostStore.
func (c *Costs) SetUsed(ctx context.Context, hour int64, used map[string]cost.Quantities) error {
	if len(used) == 0 {
		return nil
	}
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("sqlite: set used: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit
	for holder, q := range used {
		rows, err := tx.QueryContext(ctx,
			`SELECT node_uid, cpu_req, mem_req FROM cost_hour WHERE hour = ? AND holder = ? ORDER BY node_uid`,
			hour, holder)
		if err != nil {
			return fmt.Errorf("sqlite: set used: read %s: %w", holder, err)
		}
		var nodes []string
		var cpuReq, memReq []int64
		for rows.Next() {
			var n string
			var cr, mr int64
			if err := rows.Scan(&n, &cr, &mr); err != nil {
				rows.Close()
				return fmt.Errorf("sqlite: set used: read %s: %w", holder, err)
			}
			nodes, cpuReq, memReq = append(nodes, n), append(cpuReq, cr), append(memReq, mr)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return fmt.Errorf("sqlite: set used: read %s: %w", holder, err)
		}
		cpu, mem := splitUsed(q.CPUMilli, cpuReq), splitUsed(q.MemoryBytes, memReq)
		for i, n := range nodes {
			if _, err := tx.ExecContext(ctx,
				`UPDATE cost_hour SET cpu_used = ?, mem_used = ? WHERE hour = ? AND node_uid = ? AND holder = ?`,
				cpu[i], mem[i], hour, n, holder); err != nil {
				return fmt.Errorf("sqlite: set used: write %s: %w", holder, err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("sqlite: set used: commit: %w", err)
	}
	return nil
}

// splitUsed splits total over rows in proportion to weights (evenly when
// they sum to 0); the parts add up to total exactly, the remainder going
// to the last row.
func splitUsed(total int64, weights []int64) []int64 {
	out := make([]int64, len(weights))
	if len(weights) == 0 {
		return out
	}
	var sum int64
	for _, w := range weights {
		sum += w
	}
	var given int64
	for i := range weights[:len(weights)-1] {
		if sum == 0 {
			out[i] = total / int64(len(weights))
		} else {
			// float64: total × weight can overflow int64 (byte-seconds).
			out[i] = int64(float64(total) * float64(weights[i]) / float64(sum))
		}
		given += out[i]
	}
	out[len(out)-1] = total - given
	return out
}

// Rollup sums old hours into days. See store.CostStore.
func (c *Costs) Rollup(ctx context.Context, before time.Time) (int, error) {
	cutoff := before.Unix() / (secondsPerHour * hoursPerDay) * hoursPerDay // the first hour kept
	tx, err := c.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("sqlite: cost rollup: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // no-op after a successful Commit

	var days int
	if err := tx.QueryRowContext(ctx, `
		SELECT COUNT(DISTINCT hour / 24) FROM (
			SELECT hour FROM cost_hour WHERE hour < ?
			UNION SELECT hour FROM cost_hour_node WHERE hour < ?)`, cutoff, cutoff).Scan(&days); err != nil {
		return 0, fmt.Errorf("sqlite: cost rollup: count: %w", err)
	}
	if days == 0 {
		return 0, nil
	}
	// A day already rolled gains what's added, never loses it: these
	// hours are deleted below, in this transaction.
	for _, stmt := range []string{`
		INSERT INTO cost_day (day, node_uid, holder, cpu_req, mem_req, cpu_rec, mem_rec, sto_claim,
			cpu_used, mem_used, used_n)
		SELECT hour / 24, node_uid, holder, SUM(cpu_req), SUM(mem_req), SUM(cpu_rec), SUM(mem_rec),
		       SUM(sto_claim), SUM(cpu_used), SUM(mem_used), COUNT(cpu_used)
		FROM cost_hour WHERE hour < ?
		GROUP BY hour / 24, node_uid, holder
		ON CONFLICT (day, node_uid, holder) DO UPDATE SET
			cpu_req   = cpu_req   + excluded.cpu_req,
			mem_req   = mem_req   + excluded.mem_req,
			cpu_rec   = cpu_rec   + excluded.cpu_rec,
			mem_rec   = mem_rec   + excluded.mem_rec,
			sto_claim = sto_claim + excluded.sto_claim,
			cpu_used  = CASE WHEN cpu_used IS NULL THEN excluded.cpu_used
			                 WHEN excluded.cpu_used IS NULL THEN cpu_used
			                 ELSE cpu_used + excluded.cpu_used END,
			mem_used  = CASE WHEN mem_used IS NULL THEN excluded.mem_used
			                 WHEN excluded.mem_used IS NULL THEN mem_used
			                 ELSE mem_used + excluded.mem_used END,
			used_n    = used_n + excluded.used_n`, `
		INSERT INTO cost_day_node (day, node_uid, node_name, capacity_cpu, capacity_mem, alloc_cpu, alloc_mem,
			overcommit_cpu, overcommit_mem, covered_s)
		SELECT hour / 24, node_uid,
		       (SELECT n.node_name FROM cost_hour_node n WHERE n.node_uid = cost_hour_node.node_uid
		          AND n.hour / 24 = cost_hour_node.hour / 24 ORDER BY n.hour DESC LIMIT 1),
		       SUM(capacity_cpu), SUM(capacity_mem), SUM(alloc_cpu),
		       SUM(alloc_mem), SUM(overcommit_cpu), SUM(overcommit_mem), SUM(covered_s)
		FROM cost_hour_node WHERE hour < ?
		GROUP BY hour / 24, node_uid
		ON CONFLICT (day, node_uid) DO UPDATE SET
			capacity_cpu   = capacity_cpu   + excluded.capacity_cpu,
			capacity_mem   = capacity_mem   + excluded.capacity_mem,
			alloc_cpu      = alloc_cpu      + excluded.alloc_cpu,
			alloc_mem      = alloc_mem      + excluded.alloc_mem,
			overcommit_cpu = overcommit_cpu + excluded.overcommit_cpu,
			overcommit_mem = overcommit_mem + excluded.overcommit_mem,
			covered_s      = covered_s      + excluded.covered_s`,
		`DELETE FROM cost_hour WHERE hour < ?`,
		`DELETE FROM cost_hour_node WHERE hour < ?`,
	} {
		if _, err := tx.ExecContext(ctx, stmt, cutoff); err != nil {
			return 0, fmt.Errorf("sqlite: cost rollup: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("sqlite: cost rollup: commit: %w", err)
	}
	return days, nil
}

// Purge deletes old daily rows. See store.CostStore.
func (c *Costs) Purge(ctx context.Context, before time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	day := before.Unix() / (secondsPerHour * hoursPerDay)
	total := 0
	for _, stmt := range []string{`
		DELETE FROM cost_day WHERE (day, node_uid, holder) IN (
			SELECT day, node_uid, holder FROM cost_day WHERE day < ? ORDER BY day LIMIT ?)`, `
		DELETE FROM cost_day_node WHERE (day, node_uid) IN (
			SELECT day, node_uid FROM cost_day_node WHERE day < ? ORDER BY day LIMIT ?)`,
	} {
		if total >= limit {
			break
		}
		res, err := c.db.ExecContext(ctx, stmt, day, limit-total)
		if err != nil {
			return total, fmt.Errorf("sqlite: cost purge: %w", err)
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, fmt.Errorf("sqlite: cost purge: %w", err)
		}
		total += int(n)
	}
	// What no row needs any more: snapshots of Deployments with no rows
	// left, and nodes last seen before the cutoff with no rows left. A few
	// rows; not counted against limit.
	for _, stmt := range []string{`
		DELETE FROM cost_holder WHERE deployment_id NOT IN (
			SELECT holder FROM cost_hour UNION SELECT holder FROM cost_day)`, `
		DELETE FROM cost_node_progress WHERE last_seen < ? AND node_uid NOT IN (
			SELECT node_uid FROM cost_hour_node UNION SELECT node_uid FROM cost_day_node)`,
	} {
		if _, err := c.db.ExecContext(ctx, stmt, day*secondsPerHour*hoursPerDay); err != nil {
			return total, fmt.Errorf("sqlite: cost purge: %w", err)
		}
	}
	return total, nil
}
